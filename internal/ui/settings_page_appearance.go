package mcodeui

import (
	"encoding/json"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

type themeControl struct{}

func (themeControl) render(st *SettingsState, s setting) {
	themeControl{}.renderDisabled(st, s, false)
}

func (themeControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if st != nil {
		st.bindUI(ui.Current())
	}
	ids := []string{config.ThemeSystem, config.ThemeLight, config.ThemeDark}
	currentIdx := func() int {
		st.domainSignal(settingsDomainCfg).Get()
		if st == nil {
			return -1
		}
		for i, id := range ids {
			if st.cfg.Appearance.Theme == id || (i == 0 && st.cfg.Appearance.Theme == "") {
				return i
			}
		}
		return -1
	}
	selected := ui.NewSignal(ui.Untrack(currentIdx))
	ui.Watch(currentIdx, func(idx, _ int) {
		selected.Set(idx)
	})
	ui.Column().Key(s.ID+"-choices").Style(style.Gap(Space2), style.Align(style.End)).Children(func() {
		Segmented(s.ID+"-seg", selected, []Segment{
			{Label: locale.T("commonSystem"), Disabled: disabled},
			{Label: locale.T("setCoreThemeLight"), Disabled: disabled},
			{Label: locale.T("setCoreThemeDark"), Disabled: disabled},
		}, func(i int) {
			commitSettingsControl(st, func(cfg *config.Config) { cfg.Appearance.Theme = ids[i] })
		}).Label(locale.T("setCoreRowTheme"))
		if st == nil {
			return
		}
		customThemes := func() []config.ThemeDef {
			st.domainSignal(settingsDomainCfg).Get()
			var out []config.ThemeDef
			for _, theme := range st.cfg.Appearance.Themes {
				if !config.IsBuiltinTheme(theme.ID) {
					out = append(out, theme)
				}
			}
			return out
		}
		ui.Row().Key(s.ID+"-custom").Style(style.Wrap(true), style.Gap(Space2)).Children(func() {
			for _, id := range builtinThemeOrder()[2:] {
				id := id
				Capsule(CapsuleProps{
					Key:  id,
					Text: themeDisplayName(st.cfg.Appearance, id),
					Selected: func() bool {
						st.domainSignal(settingsDomainCfg).Get()
						return st.cfg.Appearance.Theme == id
					},
					Interactive: !disabled,
					OnClick: func() {
						commitSettingsControl(st, func(cfg *config.Config) { cfg.Appearance.Theme = id })
					},
				})
			}
			ui.For(customThemes, func(t config.ThemeDef) string {
				return t.ID + "\x00" + t.Name
			}, func(theme config.ThemeDef) {
				id := theme.ID
				Capsule(CapsuleProps{
					Key:  id,
					Text: themeDisplayName(st.cfg.Appearance, id),
					Selected: func() bool {
						st.domainSignal(settingsDomainCfg).Get()
						return st.cfg.Appearance.Theme == id
					},
					Interactive: !disabled,
					OnClick: func() {
						commitSettingsControl(st, func(cfg *config.Config) { cfg.Appearance.Theme = id })
					},
				})
			})
		})
	})
}

func themeDisplayName(a config.AppearanceConfig, id string) string {
	switch id {
	case config.ThemeLight:
		return locale.T("setCoreThemeLight")
	case config.ThemeDark:
		return locale.T("setCoreThemeDark")
	case config.ThemeColorfulLight:
		return locale.T("setCoreThemeColorfulLight")
	case config.ThemeColorfulDark:
		return locale.T("setCoreThemeColorfulDark")
	default:
		return a.ThemeDisplayName(id)
	}
}

func (themeControl) reset(cfg *config.Config) { cfg.Appearance.Theme = config.ThemeSystem }

// appearanceThemeKey 计算配置对应的运行时主题源与去重键。
func appearanceThemeKey(appearance config.AppearanceConfig) (source, key string) {
	source = appearance.Theme
	if source == "" {
		source = config.ThemeSystem
	}
	if !config.IsBuiltinTheme(source) && source != config.ThemeSystem {
		if theme, ok := appearance.ThemeByID(source); ok {
			source = theme.Base
		} else {
			source = config.ThemeSystem
		}
	}
	content, _ := json.Marshal(struct {
		Theme  string
		Themes []config.ThemeDef
	}{appearance.Theme, appearance.Themes})
	return source, source + string(content)
}

// syncAppearanceTheme 仅在当前设置实例的主题键变化时同步运行时主题。
func syncAppearanceTheme(st *SettingsState) {
	st.cfgMu.Lock()
	appearance := st.cfg.Appearance
	source, key := appearanceThemeKey(appearance)
	if key == st.appliedThemeKey {
		st.cfgMu.Unlock()
		return
	}
	st.appliedThemeKey = key
	st.cfgMu.Unlock()
	// 动效设置在加载或保存配置时发布。同步主题时保留当前动效设置。
	st.applyAppearance(appearance, false)
	applyThemeSource(mygo.ThemeSource(source))
}

type motionControl struct{}

func (motionControl) render(st *SettingsState, s setting) {
	motionControl{}.renderDisabled(st, s, false)
}

func (motionControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	toggleFunc(func(st *SettingsState) (bool, bool) { return !st.cfg.Appearance.ReduceMotion, false },
		func(st *SettingsState, on bool) {
			commitSettingsControl(st, func(cfg *config.Config) { cfg.Appearance.ReduceMotion = !on })
		}).renderDisabled(st, s, disabled)
}

func (motionControl) reset(cfg *config.Config) { cfg.Appearance.ReduceMotion = false }

// appearanceThemeSection 是主题、布局与主题编辑入口。
var appearanceThemeSection = settingsSection{
	ID:       "appearance.theme",
	TitleKey: "setCoreSecAppearanceTheme",
	Rows: []setting{
		{
			ID:       "row-language",
			TitleKey: "settingsLanguageTitle",
			Aliases:  []string{"语言", "界面语言", "Language"},
			Control: choice(
				val(func(c *config.Config) *string { return &c.Appearance.Language }, config.LanguageSystem),
				[]choiceOption{
					{Value: config.LanguageSystem, LabelKey: "commonSystem"},
					{Value: config.LanguageZhHans, Label: i18n.Autonym("zh-Hans")},
					{Value: config.LanguageEn, Label: i18n.Autonym("en")},
				},
			),
		},
		{
			ID:        "row-theme",
			TitleKey:  "setCoreRowTheme",
			AliasKeys: []string{"setCoreAliasDark", "setCoreAliasLight", "setCoreAliasDarkAlt", "setCoreAliasBright", "commonSystem", "setCoreAliasPalette", "setCoreAliasNight"},
			Lock:      "theme",
			Control:   themeControl{},
		},
		{ID: "row-edit-themes", TitleKey: "setCoreRowEditThemes", AliasKeys: []string{"setCoreAliasCustomTheme", "setCoreAliasColor", "setCoreThemeSecFontSize"}, Control: link(func(st *SettingsState) string {
			if st.cfg.Appearance.Theme == "" || st.cfg.Appearance.Theme == config.ThemeSystem {
				return locale.T("commonSystem")
			}
			return themeDisplayName(st.cfg.Appearance, st.cfg.Appearance.Theme)
		}, "themes")},
		{
			ID:        "row-conversation-density",
			TitleKey:  "setCoreRowDensity",
			AliasKeys: []string{"setCoreAliasSpacing", "setCoreAliasMessageSpacing", "setCoreAliasBubble", "setCoreDensityCompact", "setCoreDensityComfortable", "setCoreThemeFontSidebar", "setCoreAliasControls", "setCoreAliasLineHeight", "setCoreAliasFullWindow"},
			Lock:      "conversation-density",
			Control: choice(
				val(func(c *config.Config) *string { return &c.Appearance.ConversationDensity }, config.DensityComfortable),
				[]choiceOption{
					{Value: config.DensityComfortable, LabelKey: "setCoreDensityComfortable"},
					{Value: config.DensityCompact, LabelKey: "setCoreDensityCompact"},
				},
			),
		},
		{
			ID:        "row-content-width",
			TitleKey:  "setCoreRowContentWidth",
			AliasKeys: []string{"setCoreAliasWidth", "setCoreAliasTimelineWidth", "setCoreAliasComposerWidth", "setCoreAliasWidescreen", "setCoreAliasMaxWidth", "setCoreWidthProportional", "setCoreWidthStandard", "setCoreWidthWide"},
			Lock:      "content-width",
			Control: choice(
				val(func(c *config.Config) *string { return &c.Appearance.ContentWidth }, config.ContentWidthStandard),
				[]choiceOption{
					{Value: config.ContentWidthStandard, LabelKey: "setCoreWidthStandard"},
					{Value: config.ContentWidthWide, LabelKey: "setCoreWidthWide"},
					{Value: config.ContentWidthFull, LabelKey: "setCoreWidthProportional"},
				},
			),
		},
		{
			// 只有「按比例」档用得到百分比，其它档位这一行禁用。
			ID:        "row-content-width-percent",
			TitleKey:  "setCoreRowContentWidthPercent",
			AliasKeys: []string{"setCoreRowContentWidth", "setCoreAliasPercentage", "setCoreAliasProportion", "setCoreAliasWindowWidth", "setCoreAliasMaxWidth"},
			Lock:      "content-width",
			Enabled:   func(st *SettingsState) bool { return st.cfg.Appearance.ContentWidth == config.ContentWidthFull },
			Control: number(
				val(func(c *config.Config) *int { return &c.Appearance.ContentWidthPercent }, config.DefaultContentWidthPercent),
				"%", config.MinContentWidthPercent, config.MaxContentWidthPercent,
			),
		},
		{
			ID:        "row-sidebar-compact",
			TitleKey:  "setCoreRowSidebarCompact",
			AliasKeys: []string{"setCoreAliasSidebar", "setCoreDensityCompact", "setCoreAliasLineHeight", "setCoreAliasPadding", "setCoreAliasTruncate", "setCoreAliasSingleLine", "setCoreAliasChatTitle"},
			Lock:      "sidebar-compact",
			Control:   toggle(val(func(c *config.Config) *bool { return &c.Appearance.SidebarCompact }, false)),
		},
		{
			ID:        "row-sidebar-project-icons",
			TitleKey:  "setCoreRowProjectIcons",
			Aliases:   []string{"favicon", "logo"},
			AliasKeys: []string{"setCoreAliasIcon", "setCoreAliasProject", "setCoreAliasSidebar"},
			Control:   toggle(val(func(c *config.Config) *bool { return &c.Appearance.ProjectIcons }, true)),
		},
		{
			ID: "row-motion", TitleKey: "setCoreRowMotion", Aliases: []string{"ReduceMotion"}, AliasKeys: []string{"setCoreAliasAnimation", "setCoreAliasReduceMotion", "setCoreAliasTransition"}, Lock: "motion", Control: motionControl{},
		},
	},
}

// appearanceFontsSection 是代码字体设置。
var appearanceFontsSection = settingsSection{
	ID:       "appearance.fonts",
	TitleKey: "setCoreSecAppearanceFonts",
	Rows: []setting{
		{
			ID:        "row-code-font",
			TitleKey:  "setCoreRowCodeFont",
			Aliases:   []string{"SF Mono", "Menlo", "JetBrains Mono", "monospace"},
			AliasKeys: []string{"setCoreSecAppearanceFonts", "setCoreAliasMonospace", "setCoreAliasCodeBlock", "setCoreAliasInlineCodeAlt", "setCoreAliasToolOutput"},
			Lock:      "code-font",
			Control:   textKey(val(func(c *config.Config) *string { return &c.Appearance.CodeFont }, ""), "setCoreCodeFontPlaceholder"),
		},
	},
}

// pageAppearance 是「外观」页：主题、排版与代码字体。
var pageAppearance = settingsPage{
	ID:       "appearance",
	TitleKey: "setCoreNavAppearance",
	Icon:     IconPalette(),
	Keywords: []string{"主题", "深色", "浅色", "文字大小", "字号", "字体", "缩放", "间距", "宽度", "侧边栏"},
	Sections: []settingsSection{appearanceThemeSection, appearanceFontsSection},
}

func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageAppearance)
}

// renderPageAppearance 渲染外观页；渲染器只认页面树，保留这个入口给既有调用方。
func renderPageAppearance(st *SettingsState) {
	st.bindUI(ui.Current())
	syncAppearanceTheme(st)
	renderSettingsTreePage(st, pageAppearance)
}
