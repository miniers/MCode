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
		st.domainSignals[d] = ui.NewSignal(uint64(0))
	}
	return st.domainSignals[d]
}

func (st *SettingsState) publish(ds ...settingsDomain) {
	if st == nil {
		return
	}
	for _, d := range ds {
		sig := st.domainSignal(d)
		st.signalsMu.Lock()
		st.domainVersions[d]++
		st.signalsMu.Unlock()
		st.uiContextMu.Lock()
		ctx := st.uiContext
		st.uiContextMu.Unlock()
		set := func() {
			st.signalsMu.Lock()
			next := st.domainVersions[d]
			st.signalsMu.Unlock()
			sig.Set(next)
		}
		if ctx != nil {
			ctx.Post(set)
		} else {
			set()
		}
	}
	st.notifySettingsDependents()
}

func (st *SettingsState) bindUI(c *ui.Context) {
	if st == nil || c == nil {
		return
	}
	st.uiContextMu.Lock()
	st.uiContext = c
	st.uiContextMu.Unlock()
	st.rev.bind(c)
}
