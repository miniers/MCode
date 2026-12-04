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
	current := initial
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep current in a *ui.Signal and pass it
	sel := ui.Select(&current, stewardQuietClockOptions(current)).Key(key).
		Label(label).Style(ui.Style{Width: s.Px(settingsFieldNarrowWidth)})
	// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
	if !sel.Changed() || current == initial {
		return
	}
	if current == other {
		st.noteError(locale.T("setPageStewardQuietSameErr"))
		return
	}
	commitSettingsControl(st, func(cfg *config.Config) {
		write(cfg, current)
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
			Control:  custom(renderStewardModelControl),
		},
		{
			ID:       "row-steward-task-model",
			TitleKey: "setPageStewardTaskModel",
			Aliases:  []string{"总管", "模型", "子任务", "下发", "编排", "配对", "swarm"},
			Control:  custom(renderStewardTaskModelControl),
		},
	},
}

// renderStewardTaskModelControl 画总管下发任务的模型胶囊：选编排配对即任务走编排，选单个模型即不走编排；
// 选过之后可退回自动。
func renderStewardTaskModelControl(st *SettingsState) {
	catalog := settingsModelPickerCatalog(st)
	sel := stewardTaskModelSelection(st.cfg, catalog)
	pairs := readySwarmPairs(st.cfg, st.cfg.Orchestration.Pairs, catalog.Providers, catalog.Pins)
	pair, hasPair := stewardTaskPair(st.cfg, pairs)
	if hasPair {
		sel = ModelSelection{}
	}
	ui.Row().Key("wrap-steward-task-model").
		Style(ui.Style{Align: s.Center, Gap: Space1}).
		Children(func() {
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
			renderModelPicker(catalog.apply(props))

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hasPair || !swarmEmptySelection(sel) {
				btnClear := ui.ButtonBase().Key("btn-steward-task-model-clear").
					Label(locale.T("setPageAuto")).
					Style(ui.Style{Padding: s.Pad(settingsBadgePadY, Space3), Radius: RadiusSM, Background: s.Transparent, Cursor: s.CursorPointer})
				{
					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					scale := motionPressScale(btnClear, "button-press-scale", btnClear.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					btnClear.Scale(scale, scale)
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if btnClear.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					btnClear.Background(ThemeHover())
				}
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
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				})
			}
		})
}

// renderStewardModelControl 画模型胶囊，以及选过模型后出现的「自动」退回按钮。
func renderStewardModelControl(st *SettingsState) {
	catalog := frontdeskModelPickerCatalog(settingsModelPickerCatalog(st), st.cfg)
	sel := stewardModelSelection(st.cfg, catalog)
	ui.Row().Key("wrap-steward-model").
		Style(ui.Style{Align: s.Center, Gap: Space1}).
		Children(func() {
			renderSwarmModelCapsuleCatalog(st, "steward-model", "steward-model", sel, st.stewardAutoLabel(catalog, sel), locale.T("setPageStewardSelectFrontModel"), func(next ModelSelection) {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.Steward.Provider = next.Provider
					cfg.Orchestration.Steward.Model = next.Model
					cfg.Orchestration.Steward.Effort = next.Effort
				})
			}, catalog, false)

			// 选过模型后可以退回自动选择。
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !swarmEmptySelection(sel) {
				btnClear := ui.ButtonBase().Key("btn-steward-model-clear").
					Label(locale.T("setPageAuto")).
					Style(ui.Style{Padding: s.Pad(settingsBadgePadY, Space3), Radius: RadiusSM, Background: s.Transparent, Cursor: s.CursorPointer})
				{
					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					scale := motionPressScale(btnClear, "button-press-scale", btnClear.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					btnClear.Scale(scale, scale)
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if btnClear.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					btnClear.Background(ThemeHover())
				}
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
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				})
			}
		})
}

// stewardQuietSection 在启用安静时段后显示具体时间范围。
var stewardQuietSection = settingsSection{ID: "sec-steward-quiet", Title: "值守与安静时段", TitleKey: "setPageStewardSecQuiet", Visible: stewardEnabled, Rows: []setting{
	{ID: "row-steward-no-progress", TitleKey: "setPageStewardNoProgress", Aliases: []string{"看门狗", "watchdog", "卡住", "无进展"}, Control: custom(renderStewardNoProgress)},
	{
		ID:       "row-steward-quiet-enabled",
		TitleKey: "setPageStewardQuietEnabled",
		Aliases:  []string{"总管", "免打扰", "提醒"},
		Control: toggleFunc(
			func(st *SettingsState) (bool, bool) { return stewardQuietOn(st), false },
			func(st *SettingsState, on bool) {
				st.mu.Lock()
				st.cfgMu.Lock()
				if on {
					st.cfg.Orchestration.Steward.QuietStart = stewardQuietDefaultStart
					st.cfg.Orchestration.Steward.QuietEnd = stewardQuietDefaultEnd
				} else {
					st.cfg.Orchestration.Steward.QuietStart = ""
					st.cfg.Orchestration.Steward.QuietEnd = ""
				}
				st.cfgMu.Unlock()
				st.mu.Unlock()
				st.save()
			})},
	{ID: "row-steward-quiet-range", TitleKey: "setPageStewardQuietRange",
		Aliases: []string{"总管", "免打扰", "本地时间", "午夜"},
		Visible: func(st *SettingsState) bool { return st == nil || stewardQuietOn(st) },
		Control: custom(renderStewardQuietRange)},
}}

func renderStewardNoProgress(st *SettingsState) {
	minutes := st.cfg.Orchestration.Steward.NoProgressMinutes
	if minutes <= 0 {
		minutes = config.DefaultNoProgressMinutes
	}
	offLabel := locale.T("setPageOff")
	minuteLabel := locale.T("setPageMinutesCount", "count", minutes)
	current := minuteLabel
	if st.cfg.Orchestration.Steward.NoProgressOff {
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
	old := current
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep current in a *ui.Signal and pass it
	pick := ui.Select(&current, options).Key("row-steward-no-progress-select").
		Label(locale.T("setPageStewardNoProgress")).Style(ui.Style{MinWidth: s.Px(settingsFieldNarrowWidth), MaxWidth: 160})
	// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
	if !pick.Changed() && current == old {
		return
	}
	if current == offLabel {
		commitSettingsControl(st, func(cfg *config.Config) {
			cfg.Orchestration.Steward.NoProgressOff = true
		})
	} else {
		var n int
		if _, err := fmt.Sscanf(current, "%d", &n); err == nil && n > 0 {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.Steward.NoProgressOff = false
				cfg.Orchestration.Steward.NoProgressMinutes = n
			})
		}
	}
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
		Style(ui.Style{Gap: Space3, Align: s.Center}).
		Children(func() {
			renderStewardQuietClock(st, "sel-steward-quiet-start", locale.T("setPageStewardQuietStart"), quietStart, quietEnd, func(cfg *config.Config, v string) {
				cfg.Orchestration.Steward.QuietStart = v
			})
			ui.Text(locale.T("setPageStewardQuietTo")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			renderStewardQuietClock(st, "sel-steward-quiet-end", locale.T("setPageStewardQuietEnd"), quietEnd, quietStart, func(cfg *config.Config, v string) {
				cfg.Orchestration.Steward.QuietEnd = v
			})
		})
}

// renderPageSteward 渲染总管页；渲染器只认页面树，保留此入口给既有调用方。
func renderPageSteward(st *SettingsState) {
	renderSettingsTreePage(st, pageSteward)
}
