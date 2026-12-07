package mcodeui

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/openartifact"
	"mcode/internal/openartifact/noderuntime"
)

// OpenArtifactClient 提供 open-artifact 的 Node 运行时管理、桥接启停、作品查询打开与主题同步能力。
// 由 internal/app 的 Client 实现；界面通过类型断言获取，未实现时不显示「Artifact」分组。
type OpenArtifactClient interface {
	OpenArtifactNodeStatus(ctx context.Context) noderuntime.Status
	DownloadOpenArtifactNode(ctx context.Context, progress func(done, total int64)) (noderuntime.Status, error)
	SetOpenArtifactEnabled(enabled bool) error
	SetOpenArtifactPrewarm(enabled bool) error
	OpenArtifactVersion() string
	OpenArtifactStarting() bool
	UpdateOpenArtifact(ctx context.Context) (version string, updated bool, err error)
	OpenArtifactState() (ready bool, err error)
	OpenArtifactList(ctx context.Context, cwd string) ([]openartifact.ArtifactSummary, error)
	OpenArtifactOpen(ctx context.Context, threadID, artifactID string) error
	SetOpenArtifactTheme(dark bool, accentHex string)
	OpenArtifactTypes() []openartifact.ArtifactType
	// OpenArtifactEnabled 返回是否启用；只读内存，可在渲染时调用。
	OpenArtifactEnabled() bool
}

var openArtifactUI struct {
	mu sync.Mutex

	owner    *SettingsState
	client   OpenArtifactClient
	lastOpen bool

	nodeLoaded  bool
	nodeLoading bool
	nodeStatus  noderuntime.Status

	downloading    bool
	downloadPct    int
	downloadCancel context.CancelFunc
	downloadErr    string

	toggleBusy  bool
	toggleErr   string
	prewarmBusy bool
	prewarmErr  string
	bridgeReady bool
	bridgeErr   string
	stateLoaded bool
	pollGen     uint64

	version        string
	updating       bool
	updateUpToDate bool
	updateErr      string
}

func resetOpenArtifactUIForTest() {
	openArtifactUI.mu.Lock()
	cancel := openArtifactUI.downloadCancel
	openArtifactUI.owner = nil
	openArtifactUI.client = nil
	openArtifactUI.lastOpen = false
	openArtifactUI.nodeLoaded = false
	openArtifactUI.nodeLoading = false
	openArtifactUI.nodeStatus = noderuntime.Status{}
	openArtifactUI.downloading = false
	openArtifactUI.downloadPct = 0
	openArtifactUI.downloadCancel = nil
	openArtifactUI.downloadErr = ""
	openArtifactUI.toggleBusy = false
	openArtifactUI.toggleErr = ""
	openArtifactUI.prewarmBusy = false
	openArtifactUI.prewarmErr = ""
	openArtifactUI.bridgeReady = false
	openArtifactUI.bridgeErr = ""
	openArtifactUI.stateLoaded = false
	openArtifactUI.pollGen++
	openArtifactUI.version = ""
	openArtifactUI.updating = false
	openArtifactUI.updateUpToDate = false
	openArtifactUI.updateErr = ""
	openArtifactUI.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func openArtifactClient(st *SettingsState) (OpenArtifactClient, bool) {
	c := archiveClient(st)
	if c == nil {
		return nil, false
	}
	oa, ok := c.(OpenArtifactClient)
	return oa, ok
}

func sameOpenArtifactClient(a, b OpenArtifactClient) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if !ta.Comparable() {
		return true
	}
	return a == b
}

func ensureOpenArtifactLoaded(st *SettingsState) {
	if st == nil {
		return
	}
	client, ok := openArtifactClient(st)
	if !ok {
		return
	}

	isOpen := st.IsOpen()
	var oldCancel context.CancelFunc
	needLoad := false

	openArtifactUI.mu.Lock()
	if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
		oldCancel = openArtifactUI.downloadCancel
		openArtifactUI.owner = st
		openArtifactUI.client = client
		openArtifactUI.lastOpen = isOpen
		openArtifactUI.nodeLoaded = false
		openArtifactUI.nodeLoading = false
		openArtifactUI.nodeStatus = noderuntime.Status{}
		openArtifactUI.downloading = false
		openArtifactUI.downloadPct = 0
		openArtifactUI.downloadCancel = nil
		openArtifactUI.downloadErr = ""
		openArtifactUI.toggleBusy = false
		openArtifactUI.toggleErr = ""
		openArtifactUI.prewarmBusy = false
		openArtifactUI.prewarmErr = ""
		openArtifactUI.bridgeReady = false
		openArtifactUI.bridgeErr = ""
		openArtifactUI.stateLoaded = false
		openArtifactUI.pollGen++
		openArtifactUI.version = ""
		openArtifactUI.updating = false
		openArtifactUI.updateUpToDate = false
		openArtifactUI.updateErr = ""
	} else {
		if openArtifactUI.lastOpen && !isOpen && !openArtifactUI.downloading {
			openArtifactUI.nodeLoaded = false
			openArtifactUI.stateLoaded = false
		}
		openArtifactUI.lastOpen = isOpen
	}
	if !openArtifactUI.nodeLoaded && !openArtifactUI.nodeLoading {
		openArtifactUI.nodeLoading = true
		needLoad = true
	}
	openArtifactUI.mu.Unlock()

	if oldCancel != nil {
		oldCancel()
	}
	if needLoad {
		go loadOpenArtifactStatus(st, client)
	}
}

func applyOpenArtifactStateLocked(ready bool, stateErr error) bool {
	errText := ""
	if stateErr != nil {
		errText = stateErr.Error()
	}
	changed := openArtifactUI.bridgeReady != ready || openArtifactUI.bridgeErr != errText
	openArtifactUI.stateLoaded = true
	openArtifactUI.bridgeReady = ready
	openArtifactUI.bridgeErr = errText
	return changed
}

func loadOpenArtifactStatus(st *SettingsState, client OpenArtifactClient) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	status := client.OpenArtifactNodeStatus(ctx)
	ready, stateErr := client.OpenArtifactState()
	version := client.OpenArtifactVersion()

	openArtifactUI.mu.Lock()
	if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
		openArtifactUI.mu.Unlock()
		return
	}
	openArtifactUI.nodeLoaded = true
	openArtifactUI.nodeLoading = false
	openArtifactUI.nodeStatus = status
	openArtifactUI.version = version
	applyOpenArtifactStateLocked(ready, stateErr)
	openArtifactUI.mu.Unlock()

	st.publish(settingsDomainPage)
}

func setOpenArtifactEnabled(st *SettingsState, enabled bool) {
	if st == nil {
		return
	}
	client, ok := openArtifactClient(st)
	if !ok {
		return
	}

	openArtifactUI.mu.Lock()
	if openArtifactUI.toggleBusy {
		openArtifactUI.mu.Unlock()
		return
	}
	openArtifactUI.toggleBusy = true
	openArtifactUI.toggleErr = ""
	openArtifactUI.bridgeErr = ""
	if !enabled {
		openArtifactUI.bridgeReady = false
	}
	openArtifactUI.pollGen++
	pollGen := openArtifactUI.pollGen
	openArtifactUI.mu.Unlock()

	// 同步写入设置草稿和 base，避免开关弹回或在保存其他草稿时把磁盘配置覆盖回去。
	st.mu.Lock()
	st.cfgMu.Lock()
	prev := st.cfg.OpenArtifact.Enabled
	st.cfg.OpenArtifact.Enabled = enabled
	st.base.OpenArtifact.Enabled = enabled
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.publish(settingsDomainPage, settingsDomainCfg)

	go func() {
		if err := client.SetOpenArtifactEnabled(enabled); err != nil {
			st.mu.Lock()
			st.cfgMu.Lock()
			st.cfg.OpenArtifact.Enabled = prev
			st.base.OpenArtifact.Enabled = prev
			st.cfgMu.Unlock()
			st.mu.Unlock()

			openArtifactUI.mu.Lock()
			if openArtifactUI.owner == st && sameOpenArtifactClient(openArtifactUI.client, client) {
				openArtifactUI.toggleBusy = false
				openArtifactUI.toggleErr = err.Error()
			}
			openArtifactUI.mu.Unlock()
			st.publish(settingsDomainPage, settingsDomainCfg)
			return
		}

		ready, stateErr := client.OpenArtifactState()
		openArtifactUI.mu.Lock()
		if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
			openArtifactUI.mu.Unlock()
			return
		}
		openArtifactUI.toggleBusy = false
		applyOpenArtifactStateLocked(ready, stateErr)
		openArtifactUI.mu.Unlock()
		st.publish(settingsDomainPage, settingsDomainCfg)

		if enabled && !ready && stateErr == nil && client.OpenArtifactStarting() {
			pollOpenArtifactState(st, client, pollGen)
		}
	}()
}

func setOpenArtifactPrewarm(st *SettingsState, enabled bool) {
	if st == nil {
		return
	}
	client, ok := openArtifactClient(st)
	if !ok {
		return
	}

	st.cfgMu.Lock()
	featureEnabled := st.cfg.OpenArtifact.Enabled
	st.cfgMu.Unlock()
	if !featureEnabled {
		return
	}

	openArtifactUI.mu.Lock()
	if openArtifactUI.prewarmBusy {
		openArtifactUI.mu.Unlock()
		return
	}
	openArtifactUI.prewarmBusy = true
	openArtifactUI.prewarmErr = ""
	var pollGen uint64
	if enabled {
		openArtifactUI.pollGen++
		pollGen = openArtifactUI.pollGen
	}
	openArtifactUI.mu.Unlock()

	// 同步写入设置草稿和 base，避免开关弹回或在保存其他草稿时把磁盘配置覆盖回去。
	st.mu.Lock()
	st.cfgMu.Lock()
	prev := st.cfg.OpenArtifact.Prewarm
	st.cfg.OpenArtifact.Prewarm = enabled
	st.base.OpenArtifact.Prewarm = enabled
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.publish(settingsDomainPage, settingsDomainCfg)

	go func() {
		if err := client.SetOpenArtifactPrewarm(enabled); err != nil {
			st.mu.Lock()
			st.cfgMu.Lock()
			st.cfg.OpenArtifact.Prewarm = prev
			st.base.OpenArtifact.Prewarm = prev
			st.cfgMu.Unlock()
			st.mu.Unlock()

			openArtifactUI.mu.Lock()
			if openArtifactUI.owner == st && sameOpenArtifactClient(openArtifactUI.client, client) {
				openArtifactUI.prewarmBusy = false
				openArtifactUI.prewarmErr = err.Error()
			}
			openArtifactUI.mu.Unlock()
			st.publish(settingsDomainPage, settingsDomainCfg)
			return
		}

		ready, stateErr := client.OpenArtifactState()
		openArtifactUI.mu.Lock()
		if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
			openArtifactUI.mu.Unlock()
			return
		}
		openArtifactUI.prewarmBusy = false
		applyOpenArtifactStateLocked(ready, stateErr)
		openArtifactUI.mu.Unlock()
		st.publish(settingsDomainPage, settingsDomainCfg)

		if enabled && !ready && stateErr == nil && client.OpenArtifactStarting() {
			pollOpenArtifactState(st, client, pollGen)
		}
	}()
}

func pollOpenArtifactState(st *SettingsState, client OpenArtifactClient, pollGen uint64) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()

	for range 120 {
		<-ticker.C

		openArtifactUI.mu.Lock()
		active := openArtifactUI.owner == st && sameOpenArtifactClient(openArtifactUI.client, client) && openArtifactUI.pollGen == pollGen
		openArtifactUI.mu.Unlock()
		if !active {
			return
		}

		st.cfgMu.Lock()
		enabled := st.cfg.OpenArtifact.Enabled
		st.cfgMu.Unlock()
		if !enabled {
			return
		}

		starting := client.OpenArtifactStarting()
		ready, stateErr := client.OpenArtifactState()

		openArtifactUI.mu.Lock()
		if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) || openArtifactUI.pollGen != pollGen {
			openArtifactUI.mu.Unlock()
			return
		}
		changed := applyOpenArtifactStateLocked(ready, stateErr)
		openArtifactUI.mu.Unlock()

		if changed {
			st.publish(settingsDomainPage)
		}
		if ready || stateErr != nil || !starting {
			return
		}
	}
}

func startOpenArtifactNodeDownload(st *SettingsState) {
	if st == nil {
		return
	}
	client, ok := openArtifactClient(st)
	if !ok {
		return
	}

	ctx, cancel := context.WithCancel(context.Background())

	openArtifactUI.mu.Lock()
	if openArtifactUI.downloading {
		openArtifactUI.mu.Unlock()
		cancel()
		return
	}
	openArtifactUI.downloading = true
	openArtifactUI.downloadPct = 0
	openArtifactUI.downloadCancel = cancel
	openArtifactUI.downloadErr = ""
	openArtifactUI.mu.Unlock()
	st.publish(settingsDomainPage)

	go func() {
		defer cancel()
		lastPct := -1
		status, err := client.DownloadOpenArtifactNode(ctx, func(done, total int64) {
			pct := 0
			if total > 0 {
				pct = int(done * 100 / total)
				if pct < 0 {
					pct = 0
				} else if pct > 100 {
					pct = 100
				}
			}
			if pct == lastPct {
				return
			}
			lastPct = pct

			openArtifactUI.mu.Lock()
			if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) || !openArtifactUI.downloading || openArtifactUI.downloadPct == pct {
				openArtifactUI.mu.Unlock()
				return
			}
			openArtifactUI.downloadPct = pct
			openArtifactUI.mu.Unlock()
			st.publish(settingsDomainPage)
		})

		openArtifactUI.mu.Lock()
		if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
			openArtifactUI.mu.Unlock()
			return
		}
		openArtifactUI.downloading = false
		openArtifactUI.downloadCancel = nil
		openArtifactUI.downloadPct = 0
		if err != nil {
			if !errors.Is(err, context.Canceled) {
				openArtifactUI.downloadErr = err.Error()
			}
			openArtifactUI.mu.Unlock()
			st.publish(settingsDomainPage)
			return
		}
		openArtifactUI.downloadErr = ""
		openArtifactUI.nodeLoaded = true
		openArtifactUI.nodeStatus = status
		openArtifactUI.mu.Unlock()

		st.cfgMu.Lock()
		enabled := st.cfg.OpenArtifact.Enabled
		st.cfgMu.Unlock()

		ready, stateErr := client.OpenArtifactState()
		openArtifactUI.mu.Lock()
		if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
			openArtifactUI.mu.Unlock()
			return
		}
		applyOpenArtifactStateLocked(ready, stateErr)
		openArtifactUI.mu.Unlock()
		st.publish(settingsDomainPage)

		if enabled && !ready {
			if startErr := client.SetOpenArtifactEnabled(true); startErr != nil {
				openArtifactUI.mu.Lock()
				if openArtifactUI.owner == st && sameOpenArtifactClient(openArtifactUI.client, client) {
					openArtifactUI.toggleErr = startErr.Error()
				}
				openArtifactUI.mu.Unlock()
				st.publish(settingsDomainPage)
				return
			}
			ready, stateErr = client.OpenArtifactState()
			openArtifactUI.mu.Lock()
			if openArtifactUI.owner != st || !sameOpenArtifactClient(openArtifactUI.client, client) {
				openArtifactUI.mu.Unlock()
				return
			}
			applyOpenArtifactStateLocked(ready, stateErr)
			openArtifactUI.pollGen++
			pollGen := openArtifactUI.pollGen
			openArtifactUI.mu.Unlock()
			st.publish(settingsDomainPage)

			if !ready && stateErr == nil && client.OpenArtifactStarting() {
				pollOpenArtifactState(st, client, pollGen)
			}
		}
	}()
}

func cancelOpenArtifactNodeDownload() {
	openArtifactUI.mu.Lock()
	cancel := openArtifactUI.downloadCancel
	openArtifactUI.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func checkOpenArtifactUpdate(st *SettingsState) {
	if st == nil {
		return
	}
	client, ok := openArtifactClient(st)
	if !ok {
		return
	}

	openArtifactUI.mu.Lock()
	if openArtifactUI.updating || !openArtifactUI.nodeStatus.OK {
		openArtifactUI.mu.Unlock()
		return
	}
	openArtifactUI.updating = true
	openArtifactUI.updateUpToDate = false
	openArtifactUI.updateErr = ""
	openArtifactUI.mu.Unlock()
	st.publish(settingsDomainPage)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		version, updated, err := client.UpdateOpenArtifact(ctx)
		cancel()

		ready, stateErr := client.OpenArtifactState()
		if strings.TrimSpace(version) == "" {
			version = client.OpenArtifactVersion()
		}

		openArtifactUI.mu.Lock()
		if openArtifactUI.owner == st && sameOpenArtifactClient(openArtifactUI.client, client) {
			openArtifactUI.updating = false
			if strings.TrimSpace(version) != "" {
				openArtifactUI.version = version
			}
			if err != nil {
				openArtifactUI.updateUpToDate = false
				openArtifactUI.updateErr = err.Error()
			} else {
				openArtifactUI.updateErr = ""
				openArtifactUI.updateUpToDate = !updated
			}
			applyOpenArtifactStateLocked(ready, stateErr)
		}
		openArtifactUI.mu.Unlock()
		st.publish(settingsDomainPage)
	}()
}

func renderOpenArtifactErrorText(errFn func() string) {
	ui.Show(func() bool { return errFn() != "" }, func() {
		ui.Text(errFn).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.MinWidth(0)).
			Tooltip(errFn)
	})
}

// openArtifactFeatureEnabled 供设置行判断 OpenArtifact 是否启用，未启用时该行禁用。
func openArtifactFeatureEnabled(st *SettingsState) bool {
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.OpenArtifact.Enabled
}

type openArtifactEnabledControl struct{}

func (openArtifactEnabledControl) render(st *SettingsState, s setting) {
	ensureOpenArtifactLoaded(st)

	readState := func() (enabled, busy bool, errText string) {
		if st != nil {
			st.cfgMu.Lock()
			enabled = st.cfg.OpenArtifact.Enabled
			st.cfgMu.Unlock()
		}
		openArtifactUI.mu.Lock()
		busy = openArtifactUI.toggleBusy
		errText = openArtifactUI.toggleErr
		if errText == "" && enabled && !openArtifactUI.bridgeReady {
			errText = openArtifactUI.bridgeErr
		}
		openArtifactUI.mu.Unlock()
		return enabled, busy, errText
	}

	renderOpenArtifactErrorText(func() string {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, _, errText := readState()
		return errText
	})

	label := locale.T("setExtToggleItem", "title", s.resolved().Title)
	initOn, _, _ := readState()
	valSig := ui.NewSignal(initOn)
	ui.Watch(func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		on, _, _ := readState()
		return on
	}, func(on, _ bool) {
		valSig.Set(on)
	})
	ui.Show(func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, busy, _ := readState()
		return busy
	}, func() {
		SwitchDisabled(s.ID+"-switch", func() bool {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			on, _, _ := readState()
			return on
		}, label)
	}, func() {
		Switch(s.ID+"-switch", valSig, label, func(next bool) {
			cur, _, _ := readState()
			if cur != next {
				setOpenArtifactEnabled(st, next)
			}
		})
	})
}

type openArtifactPrewarmControl struct{}

func (openArtifactPrewarmControl) render(st *SettingsState, s setting) {
	ensureOpenArtifactLoaded(st)

	readState := func() (featureEnabled, prewarm, busy bool, errText string) {
		if st != nil {
			st.cfgMu.Lock()
			featureEnabled = st.cfg.OpenArtifact.Enabled
			prewarm = st.cfg.OpenArtifact.Prewarm
			st.cfgMu.Unlock()
		}
		openArtifactUI.mu.Lock()
		busy = openArtifactUI.prewarmBusy
		errText = openArtifactUI.prewarmErr
		openArtifactUI.mu.Unlock()
		return featureEnabled, prewarm, busy, errText
	}

	renderOpenArtifactErrorText(func() string {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, _, _, errText := readState()
		return errText
	})

	label := locale.T("setExtToggleItem", "title", s.resolved().Title)
	_, initPrewarm, _, _ := readState()
	valSig := ui.NewSignal(initPrewarm)
	ui.Watch(func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, prewarm, _, _ := readState()
		return prewarm
	}, func(on, _ bool) {
		valSig.Set(on)
	})
	ui.Show(func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		fe, _, busy, _ := readState()
		return busy || !fe
	}, func() {
		SwitchDisabled(s.ID+"-switch", func() bool {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			_, prewarm, _, _ := readState()
			return prewarm
		}, label)
	}, func() {
		Switch(s.ID+"-switch", valSig, label, func(next bool) {
			_, cur, _, _ := readState()
			if cur != next {
				setOpenArtifactPrewarm(st, next)
			}
		})
	})
}

type openArtifactNodeControl struct{}

func (openArtifactNodeControl) render(st *SettingsState, s setting) {
	ensureOpenArtifactLoaded(st)

	type nodeViewKey struct {
		mode string
		ver  string
		path string
		err  string
	}
	ui.DynamicOn(func() nodeViewKey {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		openArtifactUI.mu.Lock()
		loaded := openArtifactUI.nodeLoaded
		status := openArtifactUI.nodeStatus
		downloading := openArtifactUI.downloading
		downloadErr := openArtifactUI.downloadErr
		openArtifactUI.mu.Unlock()
		if downloading {
			return nodeViewKey{mode: "downloading"}
		}
		if !loaded {
			return nodeViewKey{mode: "loading"}
		}
		if status.OK {
			return nodeViewKey{mode: "ok", ver: status.Version, path: status.Path}
		}
		return nodeViewKey{mode: "err", ver: status.Version, err: downloadErr}
	}, func(k nodeViewKey) {
		switch k.mode {
		case "downloading":
			ui.Text(func() string {
				st.domainSignal(settingsDomainPage).Get()
				st.domainSignal(settingsDomainCfg).Get()
				openArtifactUI.mu.Lock()
				pct := openArtifactUI.downloadPct
				openArtifactUI.mu.Unlock()
				return locale.T("setExtDownloadingPct", "pct", pct)
			}).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			ui.Column().Key("artifact-node-progress-wrap").Style(style.Width(96)).Children(func() {
				ProgressBar(ProgressBarProps{
					Key:   "artifact-node-progress",
					Label: locale.T("setExtDownloadNode"),
					Ratio: func() float32 {
						st.domainSignal(settingsDomainPage).Get()
						st.domainSignal(settingsDomainCfg).Get()
						openArtifactUI.mu.Lock()
						p := openArtifactUI.downloadPct
						openArtifactUI.mu.Unlock()
						return float32(p) / 100
					},
					Height: Space0,
					Track:  style.Palette.Accent.Alpha(0.22),
					Fill:   style.Palette.Accent,
				})
			})
			Button(ButtonOpts{
				Key:     "btn-artifact-cancel-download",
				Text:    locale.T("commonCancel"),
				Variant: ButtonSecondary,
				OnClick: cancelOpenArtifactNodeDownload,
			})
		case "loading":
			ui.Text(locale.T("setExtDetecting")).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		case "ok":
			verText := locale.T("setExtAvailable")
			if ver := strings.TrimPrefix(strings.TrimSpace(k.ver), "v"); ver != "" {
				verText = "v" + ver
			}
			ui.Text(verText).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			if k.path != "" {
				ui.Text(k.path).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0)).
					Tooltip(k.path)
			}
		default:
			statusText := locale.T("setExtNodeNotFound", "min", noderuntime.MinVersion)
			if ver := strings.TrimPrefix(strings.TrimSpace(k.ver), "v"); ver != "" {
				statusText = locale.T("setExtNodeTooOld", "version", ver, "min", noderuntime.MinVersion)
			}
			ui.Text(statusText).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			if k.err != "" {
				renderOpenArtifactErrorText(func() string { return k.err })
			}
			Button(ButtonOpts{
				Key:     "btn-artifact-download-node",
				Text:    locale.T("setExtDownloadNode"),
				Variant: ButtonSecondary,
				OnClick: func() { startOpenArtifactNodeDownload(st) },
			})
		}
	})
}

type openArtifactVersionControl struct{}

func (openArtifactVersionControl) render(st *SettingsState, s setting) {
	ensureOpenArtifactLoaded(st)

	readVerState := func() (nodeOK bool, version string, updating bool, upToDate bool, updateErr string) {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		openArtifactUI.mu.Lock()
		nodeOK = openArtifactUI.nodeStatus.OK
		version = openArtifactUI.version
		updating = openArtifactUI.updating
		upToDate = openArtifactUI.updateUpToDate
		updateErr = openArtifactUI.updateErr
		openArtifactUI.mu.Unlock()
		return
	}

	ui.Show(func() bool {
		_, version, _, _, _ := readVerState()
		return strings.TrimPrefix(strings.TrimSpace(version), "v") != ""
	}, func() {
		ui.Text(func() string {
			_, version, _, _, _ := readVerState()
			return "v" + strings.TrimPrefix(strings.TrimSpace(version), "v")
		}).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})

	ui.Show(func() bool {
		_, _, updating, upToDate, updateErr := readVerState()
		return upToDate && updateErr == "" && !updating
	}, func() {
		ui.Text(locale.T("setExtLatestShort")).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	})

	ui.Show(func() bool {
		_, _, _, _, updateErr := readVerState()
		return updateErr != ""
	}, func() {
		renderOpenArtifactErrorText(func() string {
			_, _, _, _, updateErr := readVerState()
			return updateErr
		})
	})

	ui.DynamicOn(func() bool {
		_, _, updating, _, _ := readVerState()
		return updating
	}, func(updating bool) {
		label := locale.T("setExtCheckUpdate")
		if updating {
			label = locale.T("setExtChecking")
		}
		Button(ButtonOpts{
			Key:     "btn-artifact-check-update",
			Text:    label,
			Variant: ButtonSecondary,
			Disabled: func() bool {
				nodeOK, _, updatingNow, _, _ := readVerState()
				return !nodeOK || updatingNow
			},
			Loading: func() bool {
				_, _, updatingNow, _, _ := readVerState()
				return updatingNow
			},
			OnClick: func() { checkOpenArtifactUpdate(st) },
		})
	})
}
