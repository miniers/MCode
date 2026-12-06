package mcodeui

import "github.com/egoist/mygo/ui"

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

func (st *SettingsState) publish(ds ...settingsDomain) {
	if st == nil {
		return
	}
	st.uiContextMu.Lock()
	ctx := st.uiContext
	st.uiContextMu.Unlock()

	st.signalsMu.Lock()
	if st.domainVersions == nil {
		st.domainVersions = make(map[settingsDomain]uint64)
	}
	var pubDomains []settingsDomain
	var sigs []*ui.Signal[uint64]
	for _, d := range ds {
		st.domainVersions[d]++
		if ctx != nil {
			if sig := st.domainSignals[d]; sig != nil {
				pubDomains = append(pubDomains, d)
				sigs = append(sigs, sig)
			}
		}
	}
	st.signalsMu.Unlock()

	if ctx == nil {
		st.notifySettingsDependents()
		return
	}
	ctx.Post(func() {
		for i, d := range pubDomains {
			st.signalsMu.Lock()
			next := st.domainVersions[d]
			st.signalsMu.Unlock()
			sigs[i].Set(next)
		}
		st.notifySettingsDependents()
	})
}

// publishIfBound 只在已绑定 UI 上下文时发布，避免未绑定组件在渲染期同步写信号。
func (st *SettingsState) publishIfBound(ds ...settingsDomain) {
	if st == nil {
		return
	}
	st.uiContextMu.Lock()
	ctx := st.uiContext
	st.uiContextMu.Unlock()
	if ctx != nil {
		st.publish(ds...)
	}
}

func (st *SettingsState) bindUI(c *ui.Context) {
	if st == nil || c == nil {
		return
	}
	st.subscribeSettingsQuota()
	st.uiContextMu.Lock()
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
