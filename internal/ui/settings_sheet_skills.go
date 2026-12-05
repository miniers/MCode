package mcodeui

import (
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
)

// 技能搜索的文本不在 config.Config 里，由 SettingsState 持有（见 getSkillsSearchText）。
func renderSkillsSearchBox(st *SettingsState, query *string) {
	initial := ""
	if query != nil {
		initial = *query
	}
	querySig := ui.NewSignal(initial)
	mounted := false
	ui.Watch(func() string {
		st.domainSignal(settingsDomainSkills).Get()
		if query != nil {
			return *query
		}
		return ""
	}, func(v, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if querySig.Peek() != v {
			querySig.Set(v)
		}
	})
	SearchField(TextFieldProps{
		Key:         "input-skills-search",
		Value:       querySig,
		Label:       locale.T("setCoreSearchSkillsLabel"),
		Placeholder: locale.T("setCoreSearchSkillsPlaceholder"),
		Grow:        true,
		Clearable:   true,
		ClearLabel:  locale.T("setCoreClearSearch"),
		OnChange: func(v string) {
			if query != nil {
				*query = v
			}
			st.publish(settingsDomainSkills)
		},
	})
}

// 技能开关写入 agentconf 而非 config.Config，失败时保留原值。
func renderSkillToggle(st *SettingsState, key, title string, members []agentconf.Skill) {
	renderSkillToggleIn(st, key, st.agentConfWriteOptions().ProjectDir, title, members)
}

func renderSkillToggleIn(st *SettingsState, key, projectDir, title string, members []agentconf.Skill) {
	allEnabled := len(members) > 0
	for _, sk := range members {
		if !isSkillMemberEnabled(sk) {
			allEnabled = false
			break
		}
	}
	toggleFunc(
		func(*SettingsState) (bool, bool) { return allEnabled, false },
		func(st *SettingsState, on bool) { setSkillsEnabledIn(st, projectDir, members, on) },
	).render(st, setting{ID: key, Title: title})
}
