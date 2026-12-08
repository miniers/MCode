package mcodeui

import (
	"slices"
	"sync/atomic"

	"github.com/egoist/mygo/ui"
)

type settingsDomain int

const (
	settingsDomainShell settingsDomain = iota
	settingsDomainCfg
	settingsDomainSave
	settingsDomainProviders
	settingsDomainRemote
	settingsDomainMCP
	settingsDomainAgy
	settingsDomainSwarm
	settingsDomainSkills
	settingsDomainPage
)

var settingsAllDomains = []settingsDomain{
	settingsDomainShell, settingsDomainCfg, settingsDomainSave, settingsDomainProviders,
	settingsDomainRemote, settingsDomainMCP, settingsDomainAgy, settingsDomainSwarm,
	settingsDomainSkills, settingsDomainPage,
}

// 过渡期间，旧 invalidate 发布全部领域；迁移完成后再收窄遗留写方。
func (st *SettingsState) domainSignal(d settingsDomain) *ui.Signal[uint64] {
	if st == nil {
		return ui.NewSignal(uint64(0))
	}
	st.signalsMu.Lock()
	defer st.signalsMu.Unlock()
	if st.domainSignals == nil {
		st.domainSignals = make(map[settingsDomain]*ui.Signal[uint64])
	}
	if st.domainVersions == nil {
		st.domainVersions = make(map[settingsDomain]uint64)
	}
	if st.domainSignals[d] == nil {
		st.domainSignals[d] = ui.NewSignal(st.domainVersions[d])
	}
	return st.domainSignals[d]
}

func (st *SettingsState) isFlyoutContext(c *ui.Context) bool {
	if c == nil {
		return false
	}
	if transientUIContextKindOf(c) == transientUIContextFlyout || isAppFlyoutServices(c) {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.swarmTiersPage == nil || st.swarmTiersPage.editor == nil {
		return false
	}
	ed := st.swarmTiersPage.editor
	return ed.ctx == c || (ed.model != nil && ed.model.ctx == c)
}

func (st *SettingsState) publish(ds ...settingsDomain) {
	st.publishWithContext(nil, ds...)
}

func (st *SettingsState) publishWithContext(extra *ui.Context, ds ...settingsDomain) {
	if st == nil {
		return
	}
	st.uiContextMu.Lock()
	hostCtx, flyCtx := st.uiContext, st.flyoutCtx
	st.uiContextMu.Unlock()

	var targets []*ui.Context
	addTarget := func(c *ui.Context) {
		if c != nil && !slices.Contains(targets, c) {
			targets = append(targets, c)
		}
	}
	addTarget(hostCtx)
	addTarget(flyCtx)
	addTarget(extra)

	st.signalsMu.Lock()
	if st.domainVersions == nil {
		st.domainVersions = make(map[settingsDomain]uint64)
	}
	var pubDomains []settingsDomain
	var sigs []*ui.Signal[uint64]
	for _, d := range ds {
		st.domainVersions[d]++
		if len(targets) > 0 {
			if sig := st.domainSignals[d]; sig != nil {
				pubDomains = append(pubDomains, d)
				sigs = append(sigs, sig)
			}
		}
	}
	st.signalsMu.Unlock()

	if len(targets) == 0 {
		st.notifySettingsDependents()
		return
	}
	var notified atomic.Bool
	for _, target := range targets {
		target.Post(func() {
			for i, d := range pubDomains {
				st.signalsMu.Lock()
				next := st.domainVersions[d]
				st.signalsMu.Unlock()
				sigs[i].Set(next)
			}
			if notified.CompareAndSwap(false, true) {
				st.notifySettingsDependents()
			}
		})
	}
}

// publishIfBound 只在已绑定 UI 上下文时发布，避免未绑定组件在渲染期同步写信号。
func (st *SettingsState) publishIfBound(ds ...settingsDomain) {
	if st == nil {
		return
	}
	st.uiContextMu.Lock()
	ctx, flyCtx := st.uiContext, st.flyoutCtx
	st.uiContextMu.Unlock()
	if ctx != nil || flyCtx != nil {
		st.publish(ds...)
	}
}

func (st *SettingsState) bindUI(c *ui.Context) {
	if st == nil || c == nil {
		return
	}
	st.subscribeSettingsQuota()
	// 先在 uiContextMu 外判断是否为浮窗上下文，避免与 st.mu 交叉加锁。
	flyout := st.isFlyoutContext(c)
	st.uiContextMu.Lock()
	if flyout {
		st.flyoutCtx = c
		if st.uiContext != nil {
			st.uiContextMu.Unlock()
			return
		}
	}
	prev := st.uiContext
	st.uiContext = c
	st.uiContextMu.Unlock()
	if prev == c {
		return
	}
	st.signalsMu.Lock()
	var stale []*ui.Signal[uint64]
	var nexts []uint64
	for d, sig := range st.domainSignals {
		ver := st.domainVersions[d]
		if sig.Peek() != ver {
			stale = append(stale, sig)
			nexts = append(nexts, ver)
		}
	}
	st.signalsMu.Unlock()
	if len(stale) > 0 {
		c.Post(func() {
			for i, sig := range stale {
				sig.Set(nexts[i])
			}
		})
	}
}
