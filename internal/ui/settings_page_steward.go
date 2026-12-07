package mcodeui

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// 打开安静时段开关时的默认时间。
const (
	stewardQuietDefaultStart = "00:00"
	stewardQuietDefaultEnd   = "06:00"
)

// stewardQuietClockOptions 返回安静时段的可选时刻：一天内的整点与半点。
// current 不在其中时追加，手改配置写入的时刻也能正确显示。
func stewardQuietClockOptions(current string) []string {
	options := make([]string, 0, 49)
	for minutes := 0; minutes < 24*60; minutes += 30 {
		options = append(options, fmt.Sprintf("%02d:%02d", minutes/60, minutes%60))
	}
	if current != "" && !slices.Contains(options, current) {
		options = append(options, current)
		slices.Sort(options)
	}
	return options
}

// renderStewardQuietClock 渲染安静时段的一个时刻选择框；选到与另一端相同的时刻时不保存，
// 配置归一化会把首尾相等的时段清空，界面表现为开关自己关掉。
func renderStewardQuietClock(st *SettingsState, key, label, initial, other string, write func(*config.Config, string)) {
	curSig := ui.NewSignal(initial)
	ui.Select(curSig, func() []string { return stewardQuietClockOptions(curSig.Get()) }).Key(key).
		Label(label).Style(s.Width(settingsFieldNarrowWidth))
	mounted := false
	ui.Watch(curSig.Get, func(next, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if next == initial {
			return
		}
		if next == other {
			st.noteError(locale.T("setPageStewardQuietSameErr"))
			curSig.Set(initial)
			return
		}
		commitSettingsControl(st, func(cfg *config.Config) {
			write(cfg, next)
		})
	})
}

// stewardQuietOn 判断安静时段是否开启：首尾都为空的时段算关闭。
func stewardQuietOn(st *SettingsState) bool {
	return st.cfg.Orchestration.Steward.QuietStart != "" && st.cfg.Orchestration.Steward.QuietEnd != ""
}

func stewardEnabled(st *SettingsState) bool { return st == nil || st.cfg.Orchestration.Steward.Enabled }

var pageSteward = settingsPage{
	ID: "steward", Title: "总管", TitleKey: "setCoreNavSteward", Icon: IconBot(),
	Sections: []settingsSection{stewardMainSection(), stewardModelSection, stewardQuietSection, stewardAdvancedSection},
}

func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageSteward)
}

// stewardMainSection 是第一个分节：总开关、昵称、头像与 CLI 降级。
func stewardMainSection() settingsSection {
	sec := settingsSection{ID: "sec-steward-main", Title: "总管", TitleKey: "setPageStewardSecMain", Rows: []setting{
		{ID: "row-steward-enabled", TitleKey: "setPageStewardEnabled", Aliases: []string{"总管", "默默", "后台", "看板"}, Control: toggleFunc(
			func(st *SettingsState) (bool, bool) { return st.cfg.Orchestration.Steward.Enabled, false },
			func(st *SettingsState, on bool) {
				st.mu.Lock()
				st.cfgMu.Lock()
				st.cfg.Orchestration.Steward.Enabled = on
				st.cfg.Orchestration.Steward.EnabledChoice = true
				st.cfgMu.Unlock()
				st.mu.Unlock()
				st.save()
				st.publish(settingsDomainCfg, settingsDomainPage)
				invalidateStewardEnabledState(st.chat)
			})},
		// 昵称：允许留空，留空时界面各处都显示默认名「总管」。
		{ID: "row-steward-name", TitleKey: "setPageStewardName", Aliases: []string{"总管", "默默", "名字"}, Control: textFunc(
			func(st *SettingsState) (string, bool) { return st.cfg.Orchestration.Steward.Name, false },
			func(st *SettingsState, text string) {
				st.mu.Lock()
				st.cfgMu.Lock()
				st.cfg.Orchestration.Steward.Name = strings.TrimSpace(text)
				st.cfgMu.Unlock()
				st.mu.Unlock()
				st.noteTextEdit()
			}, config.DefaultStewardName)},
		// 头像：填一个 emoji 或一个字，留空时界面用名字的第一个字（没有昵称就是「总」）。
		{ID: "row-steward-avatar", TitleKey: "setPageStewardAvatar", Aliases: []string{"总管", "emoji"}, Control: textFunc(
			func(st *SettingsState) (string, bool) { return st.cfg.Orchestration.Steward.Avatar, false },
			func(st *SettingsState, text string) {
				// 与配置归一一致：只保留前 2 个 rune（组合 emoji 占两个 rune）。
				runes := []rune(strings.TrimSpace(text))
				if len(runes) > 2 {
					runes = runes[:2]
				}
				st.mu.Lock()
				st.cfgMu.Lock()
				st.cfg.Orchestration.Steward.Avatar = string(runes)
				st.cfgMu.Unlock()
				st.mu.Unlock()
				st.noteTextEdit()
			}, "🙂").withWidth(settingsFieldNarrowWidth)},
		{ID: "row-steward-cli-fallback", TitleKey: "setPageStewardCLIFallback", Control: toggle(
			val(func(cfg *config.Config) *bool { return &cfg.Orchestration.Steward.CLIFallback }, false))},
	}}

	return sec
}

// stewardModelSection 包含前台模型。
var stewardModelSection = settingsSection{
	ID:       "sec-steward-model",
	Title:    "模型",
	TitleKey: "setPageStewardSecModel",
	Visible:  stewardEnabled,
	Rows: []setting{
		{
			ID:       "row-steward-model",
			TitleKey: "setPageStewardFrontModel",
			Aliases:  []string{"总管", "模型", "通用设置"},
			Control:  custom(func(st *SettingsState) { renderStewardModelControl(st) }),
		},
		{
			ID:       "row-steward-task-model",
			TitleKey: "setPageStewardTaskModel",
			Aliases:  []string{"总管", "模型", "子任务", "下发", "编排", "配对", "swarm"},
			Control:  custom(func(st *SettingsState) { renderStewardTaskModelControl(st) }),
		},
	},
}

// renderStewardTaskModelControl 画总管下发任务的模型胶囊：选编排配对即任务走编排，选单个模型即不走编排；
// 选过之后可退回自动。
func renderStewardTaskModelControl(st *SettingsState) {
	st.bindUI(ui.Current())
	propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
		st.domainSignal(settingsDomainSwarm).Get()
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		catalog := settingsModelPickerCatalog(st)
		sel := stewardTaskModelSelection(st.cfg, catalog)
		pairs := readySwarmPairs(st.cfg, st.cfg.Orchestration.Pairs, catalog.Providers, catalog.Pins)
		pair, hasPair := stewardTaskPair(st.cfg, pairs)
		if hasPair {
			sel = ModelSelection{}
		}
		props := swarmModelCapsuleProps(st, "steward-task-model", "steward-task-model", sel, locale.T("setPageAuto"), locale.T("setPageStewardSelectTaskModel"), func(next ModelSelection) {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.Steward.TaskProvider = next.Provider
				cfg.Orchestration.Steward.TaskModel = next.Model
				cfg.Orchestration.Steward.TaskEffort = next.Effort
				cfg.Orchestration.Steward.TaskPairID = ""
			})
		}, catalog, false)
		props.Pairs = pairs
		props.OnApplyPair = func(next SwarmPair) {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.Steward.TaskProvider = ""
				cfg.Orchestration.Steward.TaskModel = ""
				cfg.Orchestration.Steward.TaskEffort = ""
				cfg.Orchestration.Steward.TaskPairID = next.ID
			})
		}
		if hasPair {
			props.PairID = pair.ID
			props.CapsuleLabel = swarmPairTitle(pair, catalog.Providers)
			props.Tooltip = swarmPairTooltip(pair, "", catalog.Providers)
		}
		return catalog.apply(props)
	}, nil)

	canClear := func() bool {
		st.domainSignal(settingsDomainSwarm).Get()
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		catalog := settingsModelPickerCatalog(st)
		sel := stewardTaskModelSelection(st.cfg, catalog)
		pairs := readySwarmPairs(st.cfg, st.cfg.Orchestration.Pairs, catalog.Providers, catalog.Pins)
		_, hasPair := stewardTaskPair(st.cfg, pairs)
		return hasPair || !swarmEmptySelection(sel)
	}

	ui.Row().Key("wrap-steward-task-model").
		Style(s.Align(s.Center), s.Gap(Space1)).
		Children(func() {
			renderModelPickerReactive(propsMemo.Peek(), propsMemo)
			ui.Show(canClear, func() {
				btnClear := ui.ButtonBase().Key("btn-steward-task-model-clear").
					Label(locale.T("setPageAuto")).
					Style(
						s.Padding(settingsBadgePadY, Space3),
						s.Radius(RadiusSM),
						s.Background(s.Transparent),
						s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
						s.Pressed(s.Scale(buttonPressScale)),
						s.Cursor(s.CursorPointer), motionPressScale(false),
					)
				focusRing(btnClear)
				btnClear.OnClick(func() {
					commitSettingsControl(st, func(cfg *config.Config) {
						cfg.Orchestration.Steward.TaskProvider = ""
						cfg.Orchestration.Steward.TaskModel = ""
						cfg.Orchestration.Steward.TaskEffort = ""
						cfg.Orchestration.Steward.TaskPairID = ""
					})
				})
				btnClear.Children(func() {
					ui.Text(locale.T("setPageAuto")).
						Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
}

// renderStewardModelControl 画模型胶囊，以及选过模型后出现的「自动」退回按钮。
func renderStewardModelControl(st *SettingsState) {
	st.bindUI(ui.Current())
	propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		catalog := frontdeskModelPickerCatalog(settingsModelPickerCatalog(st), st.cfg)
		sel := stewardModelSelection(st.cfg, catalog)
		props := swarmModelCapsuleProps(st, "steward-model", "steward-model", sel, st.stewardAutoLabel(catalog, sel), locale.T("setPageStewardSelectFrontModel"), func(next ModelSelection) {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.Steward.Provider = next.Provider
				cfg.Orchestration.Steward.Model = next.Model
				cfg.Orchestration.Steward.Effort = next.Effort
			})
		}, catalog, false)
		return catalog.apply(props)
	}, nil)

	canClear := func() bool {
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		catalog := frontdeskModelPickerCatalog(settingsModelPickerCatalog(st), st.cfg)
		sel := stewardModelSelection(st.cfg, catalog)
		return !swarmEmptySelection(sel)
	}

	ui.Row().Key("wrap-steward-model").
		Style(s.Align(s.Center), s.Gap(Space1)).
		Children(func() {
			renderModelPickerReactive(propsMemo.Peek(), propsMemo)
			// 选过模型后可以退回自动选择。
			ui.Show(canClear, func() {
				btnClear := ui.ButtonBase().Key("btn-steward-model-clear").
					Label(locale.T("setPageAuto")).
					Style(
						s.Padding(settingsBadgePadY, Space3),
						s.Radius(RadiusSM),
						s.Background(s.Transparent),
						s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
						s.Pressed(s.Scale(buttonPressScale)),
						s.Cursor(s.CursorPointer), motionPressScale(false),
					)
				focusRing(btnClear)
				btnClear.OnClick(func() {
					commitSettingsControl(st, func(cfg *config.Config) {
						cfg.Orchestration.Steward.Provider = ""
						cfg.Orchestration.Steward.Model = ""
						cfg.Orchestration.Steward.Effort = ""
					})
				})
				btnClear.Children(func() {
					ui.Text(locale.T("setPageAuto")).
						Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
}

// stewardQuietSection 在启用安静时段后显示具体时间范围。
var stewardQuietSection = settingsSection{ID: "sec-steward-quiet", Title: "值守与安静时段", TitleKey: "setPageStewardSecQuiet", Visible: stewardEnabled, Rows: []setting{
	{ID: "row-steward-no-progress", TitleKey: "setPageStewardNoProgress", Aliases: []string{"看门狗", "watchdog", "卡住", "无进展"}, Control: custom(func(st *SettingsState) { renderStewardNoProgress(st) })},
	{
		ID:       "row-steward-quiet-enabled",
		TitleKey: "setPageStewardQuietEnabled",
		Aliases:  []string{"总管", "免打扰", "提醒"},
		Control: toggleFunc(
			func(st *SettingsState) (bool, bool) { return stewardQuietOn(st), false },
			func(st *SettingsState, on bool) {
				commitSettingsControl(st, func(cfg *config.Config) {
					if on {
						cfg.Orchestration.Steward.QuietStart = stewardQuietDefaultStart
						cfg.Orchestration.Steward.QuietEnd = stewardQuietDefaultEnd
					} else {
						cfg.Orchestration.Steward.QuietStart = ""
						cfg.Orchestration.Steward.QuietEnd = ""
					}
				})
			})},
	{ID: "row-steward-quiet-range", TitleKey: "setPageStewardQuietRange",
		Aliases: []string{"总管", "免打扰", "本地时间", "午夜"},
		Visible: func(st *SettingsState) bool { return st == nil || stewardQuietOn(st) },
		Control: custom(func(st *SettingsState) { renderStewardQuietRange(st) })},
}}

func renderStewardNoProgress(st *SettingsState) {
	type progressSetting struct {
		minutes int
		off     bool
	}
	ui.DynamicOn(func() progressSetting {
		st.domainSignal(settingsDomainCfg).Get()
		cfg := st.cfg.Orchestration.Steward
		return progressSetting{cfg.NoProgressMinutes, cfg.NoProgressOff}
	}, func(value progressSetting) {
		renderStewardNoProgressSelect(st, value.minutes, value.off)
	})
}

func renderStewardNoProgressSelect(st *SettingsState, minutes int, off bool) {
	if minutes <= 0 {
		minutes = config.DefaultNoProgressMinutes
	}
	offLabel := locale.T("setPageOff")
	minuteLabel := locale.T("setPageMinutesCount", "count", minutes)
	current := minuteLabel
	if off {
		current = offLabel
	}
	options := []string{
		offLabel,
		locale.T("setPageMinutesCount", "count", 15),
		locale.T("setPageMinutesCount", "count", 30),
		locale.T("setPageMinutesCount", "count", 45),
		locale.T("setPageMinutesCount", "count", 60),
		locale.T("setPageMinutesCount", "count", 120),
	}
	if !slices.Contains(options, minuteLabel) {
		options = append(options, minuteLabel)
	}
	curSig := ui.NewSignal(current)
	ui.Select(curSig, options).Key("row-steward-no-progress-select").
		Label(locale.T("setPageStewardNoProgress")).Style(s.MinWidth(settingsFieldNarrowWidth), s.MaxWidth(160))
	mounted := false
	ui.Watch(curSig.Get, func(next, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if next == current {
			return
		}
		if next == offLabel {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.Steward.NoProgressOff = true
			})
		} else {
			var n int
			if _, err := fmt.Sscanf(next, "%d", &n); err == nil && n > 0 {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.Steward.NoProgressOff = false
					cfg.Orchestration.Steward.NoProgressMinutes = n
				})
			}
		}
	})
}

// renderStewardQuietRange 画安静时段的起止时刻。
func renderStewardQuietRange(st *SettingsState) {
	st.mu.Lock()
	st.cfgMu.Lock()
	quietStart := st.cfg.Orchestration.Steward.QuietStart
	quietEnd := st.cfg.Orchestration.Steward.QuietEnd
	st.cfgMu.Unlock()
	st.mu.Unlock()
	ui.Row().Key("wrap-steward-quiet-range").
		Style(s.Gap(Space3), s.Align(s.Center)).
		Children(func() {
			renderStewardQuietClock(st, "sel-steward-quiet-start", locale.T("setPageStewardQuietStart"), quietStart, quietEnd, func(cfg *config.Config, v string) {
				cfg.Orchestration.Steward.QuietStart = v
			})
			ui.Text(locale.T("setPageStewardQuietTo")).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
			renderStewardQuietClock(st, "sel-steward-quiet-end", locale.T("setPageStewardQuietEnd"), quietEnd, quietStart, func(cfg *config.Config, v string) {
				cfg.Orchestration.Steward.QuietEnd = v
			})
		})
}

// renderPageSteward 渲染总管页；渲染器只认页面树，保留此入口给既有调用方。
func renderPageSteward(st *SettingsState) {
	renderSettingsTreePage(st, pageSteward)
}
