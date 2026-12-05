package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

var advancedOrchestration = settingsSection{
	ID:       "advanced.orchestration",
	Title:    "高级",
	TitleKey: "setPageAdvanced",
	Rows: []setting{
		{
			ID: "row-swarm-max-bees", TitleKey: "setPageSwarmMaxBees", Lock: "swarm-max-bees",
			Aliases: []string{"子代理", "并发", "默认", "自动"},
			Control: number(val(func(c *config.Config) *int { return &c.Orchestration.MaxBees }, 4), "", config.MinSwarmMaxBees, config.MaxSwarmMaxBees),
		},
		{
			ID: "row-swarm-max-rounds", TitleKey: "setPageSwarmMaxRounds",
			Aliases: []string{"子代理", "派发", "默认", "不限"},
			Control: localizedNumberFn(func() numberControl {
				return numberControl{b: val(func(c *config.Config) *int { return &c.Orchestration.MaxRounds }, 10), unit: locale.T("setPageSwarmUnitRounds"), min: config.MinSwarmMaxRounds, max: config.MaxSwarmMaxRounds, display: func(v int) int { return max(0, v) }}
			}),
		},
		{
			ID: "row-swarm-bee-timeout", TitleKey: "setPageSwarmBeeTimeout", Lock: "swarm-bee-timeout",
			Aliases: []string{"子代理", "超时", "默认"},
			Control: localizedNumberFn(func() numberControl {
				return numberControl{b: val(func(c *config.Config) *int { return &c.Orchestration.BeeTimeoutMinutes }, config.DefaultSwarmBeeTimeoutMinutes), unit: locale.T("setPageUnitMinutes"), min: config.MinSwarmBeeTimeoutMinutes, max: config.MaxSwarmBeeTimeoutMinutes, display: func(v int) int {
					if v <= 0 {
						return config.DefaultSwarmBeeTimeoutMinutes
					}
					return min(max(v, config.MinSwarmBeeTimeoutMinutes), config.MaxSwarmBeeTimeoutMinutes)
				}}
			}),
		},
		{
			ID: "row-swarm-request-timeout", TitleKey: "setPageSwarmRequestTimeout", Lock: "swarm-request-timeout",
			Aliases: []string{"子代理", "超时", "默认"},
			Control: localizedNumberFn(func() numberControl {
				return numberControl{b: val(func(c *config.Config) *int { return &c.Orchestration.RequestTimeoutMinutes }, config.DefaultSwarmRequestTimeoutMinutes), unit: locale.T("setPageUnitMinutes"), min: config.MinSwarmRequestTimeoutMinutes, max: config.MaxSwarmRequestTimeoutMinutes, step: 10, display: func(v int) int {
					if v <= 0 {
						return config.DefaultSwarmRequestTimeoutMinutes
					}
					return min(max(v, config.MinSwarmRequestTimeoutMinutes), config.MaxSwarmRequestTimeoutMinutes)
				}}
			}),
		},
		{
			ID: "row-swarm-review-max-lines", TitleKey: "setPageSwarmReviewMaxLines", Lock: "swarm-review-bees",
			Aliases: []string{"审查", "行数", "默认"},
			Control: localizedNumberFn(func() numberControl {
				return numberControl{b: val(func(c *config.Config) *int { return &c.Orchestration.ReviewMaxChangedLines }, config.DefaultReviewMaxChangedLines), unit: locale.T("setPageWbUnitLines"), min: config.MinReviewMaxChangedLines, max: config.MaxReviewMaxChangedLines, display: func(v int) int { return max(0, v) }}
			}),
			Visible: func(st *SettingsState) bool { return st.cfg.Orchestration.ReviewModeValue() == config.ReviewModeAI },
		},
	},
}

var stewardAdvancedSection = settingsSection{
	ID:       "sec-steward-advanced",
	Title:    "高级",
	TitleKey: "setPageAdvanced",
	Rows: []setting{
		{
			ID: "row-steward-home-dir", TitleKey: "setPageStewardHomeDir",
			Aliases: []string{"总管", "存储", "目录", "默认"},
			Control: custom(func(st *SettingsState) {
				ui.Text(func() string {
					st.domainSignal(settingsDomainCfg).Get()
					return st.cfg.Orchestration.Steward.ResolvedHomeDir(st.dataDir)
				}).Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
				}))
			}),
		},
	},
}
