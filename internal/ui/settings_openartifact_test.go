package mcodeui

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/openartifact"
	"mcode/internal/openartifact/noderuntime"
)

type openArtifactOpenCall struct {
	threadID   string
	artifactID string
}

type openArtifactThemeCall struct {
	dark   bool
	accent string
}

type fakeOpenArtifactClient struct {
	*FakeClient

	mu            sync.Mutex
	nodeStatus    noderuntime.Status
	nodeCalls     atomic.Int32
	downloadFn    func(ctx context.Context, progress func(done, total int64)) (noderuntime.Status, error)
	downloadCalls atomic.Int32
	enabledCalls  []bool
	setEnabledErr error
	onSetEnabled  func(enabled bool)
	prewarmCalls  []bool
	setPrewarmErr error
	onSetPrewarm  func(enabled bool)
	version       string
	starting      bool
	startingFn    func() bool
	updateFn      func(ctx context.Context) (string, bool, error)
	updateCalls   atomic.Int32
	ready         bool
	stateErr      error
	stateCalls    atomic.Int32
	listItems     []openartifact.ArtifactSummary
	listErr       error
	listCalls     atomic.Int32
	openCalls     []openArtifactOpenCall
	openErr       error
	themeCalls    []openArtifactThemeCall
	artifactTypes []openartifact.ArtifactType
	enabled       bool
}

func (f *fakeOpenArtifactClient) OpenArtifactEnabled() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *fakeOpenArtifactClient) OpenArtifactNodeStatus(context.Context) noderuntime.Status {
	f.nodeCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.nodeStatus
}

func (f *fakeOpenArtifactClient) DownloadOpenArtifactNode(ctx context.Context, progress func(done, total int64)) (noderuntime.Status, error) {
	f.downloadCalls.Add(1)
	f.mu.Lock()
	fn := f.downloadFn
	st := f.nodeStatus
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx, progress)
	}
	return st, nil
}

func (f *fakeOpenArtifactClient) SetOpenArtifactEnabled(enabled bool) error {
	f.mu.Lock()
	f.enabledCalls = append(f.enabledCalls, enabled)
	err := f.setEnabledErr
	cb := f.onSetEnabled
	f.mu.Unlock()
	if cb != nil {
		cb(enabled)
	}
	return err
}

func (f *fakeOpenArtifactClient) SetOpenArtifactPrewarm(enabled bool) error {
	f.mu.Lock()
	f.prewarmCalls = append(f.prewarmCalls, enabled)
	err := f.setPrewarmErr
	cb := f.onSetPrewarm
	f.mu.Unlock()
	if cb != nil {
		cb(enabled)
	}
	return err
}

func (f *fakeOpenArtifactClient) OpenArtifactVersion() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.version != "" {
		return f.version
	}
	return openartifact.CLIVersion
}

func (f *fakeOpenArtifactClient) OpenArtifactStarting() bool {
	f.mu.Lock()
	fn := f.startingFn
	starting := f.starting
	f.mu.Unlock()
	if fn != nil {
		return fn()
	}
	return starting
}

func (f *fakeOpenArtifactClient) UpdateOpenArtifact(ctx context.Context) (string, bool, error) {
	f.updateCalls.Add(1)
	f.mu.Lock()
	fn := f.updateFn
	ver := f.version
	f.mu.Unlock()
	if fn != nil {
		return fn(ctx)
	}
	if ver == "" {
		ver = openartifact.CLIVersion
	}
	return ver, false, nil
}

func (f *fakeOpenArtifactClient) OpenArtifactState() (bool, error) {
	f.stateCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.ready, f.stateErr
}

func (f *fakeOpenArtifactClient) OpenArtifactList(context.Context, string) ([]openartifact.ArtifactSummary, error) {
	f.listCalls.Add(1)
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]openartifact.ArtifactSummary(nil), f.listItems...), f.listErr
}

func (f *fakeOpenArtifactClient) OpenArtifactOpen(_ context.Context, threadID, artifactID string) error {
	f.mu.Lock()
	f.openCalls = append(f.openCalls, openArtifactOpenCall{threadID: threadID, artifactID: artifactID})
	err := f.openErr
	f.mu.Unlock()
	return err
}

func (f *fakeOpenArtifactClient) SetOpenArtifactTheme(dark bool, accentHex string) {
	f.mu.Lock()
	f.themeCalls = append(f.themeCalls, openArtifactThemeCall{dark: dark, accent: accentHex})
	f.mu.Unlock()
}

func (f *fakeOpenArtifactClient) recordedOpenCalls() []openArtifactOpenCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]openArtifactOpenCall(nil), f.openCalls...)
}

func (f *fakeOpenArtifactClient) recordedThemeCalls() []openArtifactThemeCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]openArtifactThemeCall(nil), f.themeCalls...)
}

func (f *fakeOpenArtifactClient) OpenArtifactTypes() []openartifact.ArtifactType {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]openartifact.ArtifactType(nil), f.artifactTypes...)
}

func (f *fakeOpenArtifactClient) recordedEnabledCalls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.enabledCalls...)
}

func (f *fakeOpenArtifactClient) recordedPrewarmCalls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.prewarmCalls...)
}

func newOpenArtifactTestState(t *testing.T, client Client) *SettingsState {
	t.Helper()
	resetOpenArtifactUIForTest()
	t.Cleanup(resetOpenArtifactUIForTest)
	return NewSettingsState(settingsTestDir(t), nil, newChatState(client))
}

func TestSettingsOpenArtifact_HiddenWhenClientUnsupported(t *testing.T) {
	st := newOpenArtifactTestState(t, NewFakeClient())
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	tt.Frame()
	if hasText(tt, "Artifact") || hasText(tt, "下载 Node") {
		t.Fatalf("未实现 OpenArtifactClient 时不应渲染 Artifact 分组: %v", tt.Texts())
	}

	items := settingsItems()
	for _, id := range []string{"row-artifact-enabled", "row-artifact-prewarm", "row-artifact-node", "row-artifact-version"} {
		var found bool
		for _, item := range items {
			if item.ID == id {
				found = true
				if settingsItemVisible(st, item) {
					t.Errorf("未实现接口时 %s 应隐藏", id)
				}
			}
		}
		if !found {
			t.Fatalf("搜索索引中缺少 %s", id)
		}
	}

	supported := newOpenArtifactTestState(t, &fakeOpenArtifactClient{FakeClient: NewFakeClient()})
	for _, query := range []string{"artifact", "open-artifact", "prewarm", "预热", "node", "version", "检查更新", "白板", "幻灯片", "交付物"} {
		if hits := matchVisibleSettingsItemsIn(supported, query, items); len(hits) == 0 {
			t.Errorf("实现接口后搜索 %q 应命中 Artifact 分组行", query)
		}
	}
}

func TestSettingsOpenArtifact_NodeOKShowsVersionWithoutDownload(t *testing.T) {
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{
			Path:    "/usr/local/bin/node",
			Version: "22.18.0",
			OK:      true,
		},
	}
	st := newOpenArtifactTestState(t, client)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "v22.18.0") && hasText(tt, "/usr/local/bin/node")
	})
	if hasText(tt, "下载 Node") {
		t.Fatalf("Node 可用时不应显示下载按钮: %v", tt.Texts())
	}

	tt.Frame()
	tt.Frame()
	if got := client.nodeCalls.Load(); got != 1 {
		t.Fatalf("多次渲染应缓存 Node 状态，实际探测次数 = %d", got)
	}
}

func TestSettingsOpenArtifact_NodeMissingAndDownloadFlow(t *testing.T) {
	setAppReduceMotion(t, false)
	release := make(chan struct{})
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{},
		downloadFn: func(ctx context.Context, progress func(done, total int64)) (noderuntime.Status, error) {
			progress(50, 100)
			progress(50, 100)
			<-release
			return noderuntime.Status{
				Path:    "/data/runtimes/node/22.18.0/bin/node",
				Version: "22.18.0",
				Managed: true,
				OK:      true,
			}, nil
		},
	}
	st := newOpenArtifactTestState(t, client)
	st.cfgMu.Lock()
	st.cfg.OpenArtifact.Enabled = true
	st.cfgMu.Unlock()

	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "未找到（需要 >= "+noderuntime.MinVersion+"）") && hasText(tt, "下载 Node")
	})

	if err := tt.Click("下载 Node"); err != nil {
		t.Fatalf("点击下载 Node 失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "下载中 50%") && hasText(tt, "取消")
	})
	tt.Advance(DurBase + time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("进度条到达目标百分比并推进时钟后不应继续请求下一帧")
	}

	close(release)
	waitFor(t, tt, func() bool {
		return hasText(tt, "v22.18.0") && hasText(tt, "/data/runtimes/node/22.18.0/bin/node") && !hasText(tt, "下载 Node")
	})
	if client.downloadCalls.Load() != 1 {
		t.Fatalf("期望调用 1 次 DownloadOpenArtifactNode，实际 %d", client.downloadCalls.Load())
	}
	calls := client.recordedEnabledCalls()
	if len(calls) != 1 || !calls[0] {
		t.Fatalf("开关已开启且桥接未就绪时下载成功后应触发 SetOpenArtifactEnabled(true)，实际 = %v", calls)
	}
}

func TestSettingsOpenArtifact_CancelNodeDownload(t *testing.T) {
	started := make(chan struct{})
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{},
		downloadFn: func(ctx context.Context, progress func(done, total int64)) (noderuntime.Status, error) {
			progress(20, 100)
			close(started)
			<-ctx.Done()
			return noderuntime.Status{}, ctx.Err()
		},
	}
	st := newOpenArtifactTestState(t, client)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "下载 Node") })

	if err := tt.Click("下载 Node"); err != nil {
		t.Fatalf("点击下载 Node 失败: %v", err)
	}
	<-started
	waitFor(t, tt, func() bool { return hasText(tt, "取消") })
	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "下载 Node") && !hasText(tt, "取消") })
	if hasText(tt, "context canceled") {
		t.Fatal("用户取消下载不应显示 context canceled 错误")
	}
}

func TestSettingsOpenArtifact_ToggleSyncsDraftAndShowsBridgeError(t *testing.T) {
	dir := settingsTestDir(t)
	resetOpenArtifactUIForTest()
	t.Cleanup(resetOpenArtifactUIForTest)

	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{Path: "/usr/local/bin/node", Version: "22.18.0", OK: true},
		onSetEnabled: func(enabled bool) {
			_ = config.Update(dir, func(cfg *config.Config) error {
				cfg.OpenArtifact.Enabled = enabled
				return nil
			})
		},
	}
	st := NewSettingsState(dir, nil, newChatState(client))

	// 模拟同页文本项尚在防抖草稿期，防止之后 flushTextSave 把 open_artifact.enabled 覆盖回去。
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.Workbench.BrowserQuickPorts = "3000"
	st.cfgMu.Unlock()
	st.textSavePending = true
	st.textSaveDue = time.Now().Add(time.Minute)
	st.mu.Unlock()

	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "v22.18.0") })

	if err := tt.Click("切换启用"); err != nil {
		t.Fatalf("点击启用开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, "切换启用")
		return len(client.recordedEnabledCalls()) == 1 && ok && !sw.Disabled && sw.Checked
	})
	if calls := client.recordedEnabledCalls(); !calls[0] {
		t.Fatalf("期望调用 SetOpenArtifactEnabled(true)，实际 %v", calls)
	}
	if !st.flushTextSave(true) {
		t.Fatalf("落盘文本草稿失败: %s", st.errorMessage)
	}
	diskCfg, err := config.Load(dir)
	if err != nil {
		t.Fatalf("读取磁盘配置失败: %v", err)
	}
	if !diskCfg.OpenArtifact.Enabled || diskCfg.Workbench.BrowserQuickPorts != "3000" {
		t.Fatalf("草稿落盘覆盖了 open_artifact.enabled 或丢失了文本修改: %+v", diskCfg)
	}

	// 验证开启后桥接启动失败时在本行显示 OpenArtifactState 返回的错误。
	client.mu.Lock()
	client.ready = false
	client.stateErr = errors.New("bridge start failed")
	client.mu.Unlock()
	if err := tt.Click("切换启用"); err != nil {
		t.Fatalf("关闭开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		info, ok := tt.AccessNamed("切换启用")
		return len(client.recordedEnabledCalls()) == 2 && ok && !info.Disabled && !info.Checked
	})
	if err := tt.Click("切换启用"); err != nil {
		t.Fatalf("重新打开开关失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "bridge start failed") })
}

func TestOpenArtifactSettingsNoHomeRow(t *testing.T) {
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{Path: "/usr/local/bin/node", Version: "22.18.0", OK: true},
	}
	st := newOpenArtifactTestState(t, client)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "v22.18.0") })
	if hasText(tt, "主页") || hasText(tt, "打开主页") {
		t.Fatalf("设置页不应再渲染「主页」行: %v", tt.Texts())
	}
	for _, item := range settingsItems() {
		if item.ID == "row-artifact-home" {
			t.Fatal("settingsItems 中不应再包含 row-artifact-home")
		}
	}
}

func TestSettingsOpenArtifact_PrewarmSwitch(t *testing.T) {
	dir := settingsTestDir(t)
	resetOpenArtifactUIForTest()
	t.Cleanup(resetOpenArtifactUIForTest)

	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{Path: "/usr/local/bin/node", Version: "22.18.0", OK: true},
		onSetPrewarm: func(enabled bool) {
			_ = config.Update(dir, func(cfg *config.Config) error {
				cfg.OpenArtifact.Prewarm = enabled
				return nil
			})
		},
	}
	st := NewSettingsState(dir, nil, newChatState(client))

	// 模拟同页文本项尚在防抖草稿期，防止之后 flushTextSave 把 open_artifact.prewarm 覆盖回去。
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.Workbench.BrowserQuickPorts = "3000"
	st.cfgMu.Unlock()
	st.textSavePending = true
	st.textSaveDue = time.Now().Add(time.Minute)
	st.mu.Unlock()

	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "v22.18.0") })

	// 功能未启用时，「后台预热」开关应禁用。
	info, ok := tt.AccessNamed("切换后台预热")
	if !ok || !info.Disabled {
		t.Fatalf("功能未启用时后台预热开关应禁用: info=%+v ok=%v", info, ok)
	}

	// 启用功能后开关可用，切换后调用 SetOpenArtifactPrewarm 并同步草稿（模拟磁盘与内存均已启用）。
	if err := config.Update(dir, func(cfg *config.Config) error {
		cfg.OpenArtifact.Enabled = true
		return nil
	}); err != nil {
		t.Fatalf("写入启用配置失败: %v", err)
	}
	st.cfgMu.Lock()
	st.cfg.OpenArtifact.Enabled = true
	st.base.OpenArtifact.Enabled = true
	st.cfgMu.Unlock()
	st.publish(settingsDomainCfg)
	tt.Frame()

	waitFor(t, tt, func() bool {
		sw, exists := tt.AccessNamed("切换后台预热")
		return exists && !sw.Disabled
	})
	if err := tt.Click("切换后台预热"); err != nil {
		t.Fatalf("点击后台预热开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		sw, exists := tt.AccessNamed("切换后台预热")
		return len(client.recordedPrewarmCalls()) == 1 && exists && !sw.Disabled && sw.Checked
	})
	if calls := client.recordedPrewarmCalls(); !calls[0] {
		t.Fatalf("期望调用 SetOpenArtifactPrewarm(true)，实际 %v", calls)
	}
	if !st.flushTextSave(true) {
		t.Fatalf("落盘文本草稿失败: %s", st.errorMessage)
	}
	diskCfg, err := config.Load(dir)
	if err != nil {
		t.Fatalf("读取磁盘配置失败: %v", err)
	}
	if !diskCfg.OpenArtifact.Prewarm || diskCfg.Workbench.BrowserQuickPorts != "3000" {
		t.Fatalf("草稿落盘覆盖了 open_artifact.prewarm 或丢失了文本修改: %+v", diskCfg)
	}

	// SetOpenArtifactPrewarm 出错时回滚状态并显示错误。
	client.mu.Lock()
	client.setPrewarmErr = errors.New("prewarm save failed")
	client.mu.Unlock()
	if err := tt.Click("切换后台预热"); err != nil {
		t.Fatalf("再次点击后台预热开关失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "prewarm save failed") })
	st.cfgMu.Lock()
	gotPrewarm := st.cfg.OpenArtifact.Prewarm
	gotBasePrewarm := st.base.OpenArtifact.Prewarm
	st.cfgMu.Unlock()
	if !gotPrewarm || !gotBasePrewarm {
		t.Fatalf("出错后应回滚 Prewarm=true，实际 cfg=%v base=%v", gotPrewarm, gotBasePrewarm)
	}
}

func TestSettingsOpenArtifact_VersionAndCheckUpdate(t *testing.T) {
	setAppReduceMotion(t, true)

	// Node 不可用时，检查更新按钮应禁用。
	noNodeClient := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{},
		version:    "0.5.0",
	}
	noNodeState := newOpenArtifactTestState(t, noNodeClient)
	noNodeTT := ui.NewTester(func() { renderPageWorkbench(noNodeState) }, 1000, 4000)
	waitFor(t, noNodeTT, func() bool { return hasText(noNodeTT, "v0.5.0") && hasText(noNodeTT, "下载 Node") })
	btn, ok := noNodeTT.AccessByRole(ui.RoleButton, "检查更新")
	if !ok || !btn.Disabled {
		t.Fatalf("Node 不可用时「检查更新」应禁用: btn=%+v ok=%v", btn, ok)
	}

	// Node 可用时：覆盖检查中防重入、updated=true、updated=false、返回错误。
	release := make(chan struct{})
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{Path: "/usr/local/bin/node", Version: "22.18.0", OK: true},
		version:    "0.5.0",
		updateFn: func(ctx context.Context) (string, bool, error) {
			<-release
			return "0.6.0", true, nil
		},
	}
	st := newOpenArtifactTestState(t, client)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "v0.5.0") && hasText(tt, "检查更新") })

	if err := tt.Click("检查更新"); err != nil {
		t.Fatalf("点击检查更新失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "检查中…") && client.updateCalls.Load() > 0
	})
	// 正在检查时重复点击无效。
	_ = tt.Click("检查中…")
	if got := client.updateCalls.Load(); got != 1 {
		t.Fatalf("检查中重复点击不应再次触发 UpdateOpenArtifact，实际 = %d", got)
	}

	close(release)
	waitFor(t, tt, func() bool { return hasText(tt, "v0.6.0") && hasText(tt, "检查更新") })
	if hasText(tt, "已是最新") {
		t.Fatalf("updated=true 时不应显示已是最新: %v", tt.Texts())
	}

	// updated=false 时显示「已是最新」。
	client.mu.Lock()
	client.version = "0.6.0"
	client.updateFn = func(ctx context.Context) (string, bool, error) {
		return "0.6.0", false, nil
	}
	client.mu.Unlock()
	if err := tt.Click("检查更新"); err != nil {
		t.Fatalf("第二次点击检查更新失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "已是最新") && hasText(tt, "检查更新") })

	// 返回错误时显示错误信息。
	client.mu.Lock()
	client.updateFn = func(ctx context.Context) (string, bool, error) {
		return "0.6.0", false, errors.New("npm registry timeout")
	}
	client.mu.Unlock()
	if err := tt.Click("检查更新"); err != nil {
		t.Fatalf("第三次点击检查更新失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "npm registry timeout") && hasText(tt, "检查更新") })
	if hasText(tt, "已是最新") {
		t.Fatalf("检查失败后不应再显示已是最新: %v", tt.Texts())
	}
}

func TestSettingsOpenArtifact_NoPollingWhenNotStarting(t *testing.T) {
	client := &fakeOpenArtifactClient{
		FakeClient: NewFakeClient(),
		nodeStatus: noderuntime.Status{Path: "/usr/local/bin/node", Version: "22.18.0", OK: true},
		ready:      false,
		starting:   false,
	}
	st := newOpenArtifactTestState(t, client)
	tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "v22.18.0") })

	before := client.stateCalls.Load()
	if err := tt.Click("切换启用"); err != nil {
		t.Fatalf("点击启用开关失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		info, ok := tt.AccessNamed("切换启用")
		return len(client.recordedEnabledCalls()) == 1 && ok && !info.Disabled && info.Checked
	})

	callsAfterEnable := client.stateCalls.Load()
	if callsAfterEnable != before+1 {
		t.Fatalf("启用后只应刷新一次状态，实际新增 = %d", callsAfterEnable-before)
	}
	time.Sleep(350 * time.Millisecond)
	if got := client.stateCalls.Load(); got != callsAfterEnable {
		t.Fatalf("OpenArtifactStarting()=false 时不应轮询 OpenArtifactState，期望 %d 次，实际 %d 次", callsAfterEnable, got)
	}
}
