package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// colorSections 按显式键列表排列颜色行：每个键只属于一组，换顺序或加槽都不会让区间串位。
// bases/titles 两张 map 必须覆盖这里与 config.ThemeColorKeys 的全部键。
var colorSections = []themeColorSection{
	{"强调", "setCoreThemeSecAccent", []string{"accent"}},
	{"背景", "setCoreThemeSecBackground", []string{"canvas", "main", "card", "raised", "popover", "code_background", "table_header", "composer_background", "user_message_background", "quote_bar"}},
	{"文字", "setCoreThemeSecText", []string{"text", "text_secondary", "text_tertiary", "code_text", "code_heading", "code_muted", "code_link", "code_strong", "quote_text"}},
	{"状态", "setCoreThemeSecStatus", []string{"danger", "warning", "success", "caution", "plan"}},
	{"线条", "setCoreThemeSecLines", []string{"border", "divider"}},
}

// themeColorSection 是颜色行的一个分组；title 用作稳定分段键与测试标识，titleKey 用于展示文案。
type themeColorSection struct {
	title    string
	titleKey string
	keys     []string
}

// themeColorTitles 是颜色行的中文显示标题（供静态比对测试）；界面显示通过 themeColorTitle 取 locale 文案。
var themeColorTitles = map[string]string{
	"canvas": "窗口", "main": "主区域", "card": "卡片", "raised": "浮起", "popover": "浮层", "code_background": "代码底色",
	"composer_background": "输入框", "table_header": "表头", "text": "主文字", "text_secondary": "次要文字",
	"text_tertiary": "辅助文字", "code_text": "代码文字", "accent": "强调色", "danger": "危险", "warning": "警告",
	"success": "成功", "caution": "提醒", "plan": "Plan", "border": "边框", "divider": "分隔线", "code_heading": "标题",
	"code_muted": "次要标记", "code_link": "链接", "code_strong": "粗体", "quote_text": "引用文字", "quote_bar": "引用竖线",
	"user_message_background": "用户消息",
}

var themeColorTitleKeys = map[string]string{
	"canvas": "setCoreThemeColorCanvas", "main": "setCoreThemeColorMain", "card": "setCoreThemeColorCard",
	"raised": "setCoreThemeColorRaised", "popover": "setCoreThemeColorPopover", "code_background": "setCoreThemeColorCodeBackground",
	"composer_background": "setCoreThemeColorComposerBackground", "table_header": "setCoreThemeColorTableHeader",
	"text": "setCoreThemeColorText", "text_secondary": "setCoreThemeColorTextSecondary",
	"text_tertiary": "setCoreThemeColorTextTertiary", "code_text": "setCoreThemeColorCodeText",
	"accent": "setCoreThemeColorAccent", "danger": "setCoreThemeColorDanger", "warning": "setCoreThemeColorWarning",
	"success": "setCoreThemeColorSuccess", "caution": "setCoreThemeColorCaution", "plan": "setCoreThemeColorPlan",
	"border": "setCoreThemeColorBorder", "divider": "setCoreThemeColorDivider", "code_heading": "setCoreThemeColorCodeHeading",
	"code_muted": "setCoreThemeColorCodeMuted", "code_link": "setCoreThemeColorCodeLink", "code_strong": "setCoreThemeColorCodeStrong",
	"quote_text": "setCoreThemeColorQuoteText", "quote_bar": "setCoreThemeColorQuoteBar",
	"user_message_background": "setCoreThemeColorUserMessageBg",
}

func themeColorTitle(key string) string {
	if msgKey, ok := themeColorTitleKeys[key]; ok {
		return locale.T(msgKey)
	}
	return themeColorTitles[key]
}

// themeColorBases 把 palette 按 colorSections 的键摊平，供颜色行显示与拾色面板取基准色。
func themeColorBases(palette themePalette) map[string]s.Color {
	codeLink := palette.CodeLink
	if codeLink == (s.Color{}) {
		codeLink = palette.Accent
	}
	return map[string]s.Color{
		"canvas": palette.Canvas, "main": palette.Main, "card": palette.Card, "raised": palette.Raised, "popover": palette.Popover,
		"code_background": palette.CodeBackground, "table_header": palette.TableHeader, "composer_background": palette.ComposerBackground,
		"user_message_background": palette.UserMessageBackground,
		"text":                    palette.Text, "text_secondary": palette.TextSecondary, "text_tertiary": palette.TextTertiary, "code_text": palette.CodeText,
		"accent": palette.Accent, "danger": palette.Danger, "warning": palette.Warning, "success": palette.Success, "caution": palette.Caution, "plan": palette.Plan,
		"border": palette.Border, "divider": palette.Divider,
		"code_heading": palette.CodeHeading, "code_muted": palette.CodeMuted, "code_link": codeLink, "code_strong": palette.CodeStrong,
		"quote_text": palette.QuoteText, "quote_bar": palette.QuoteBar,
	}
}

// renderColorSectionRows 按索引登记的顺序渲染一组颜色行，行之间用细线分隔。
func renderColorSectionRows(st *SettingsState, page *themesSheetState, id string, section themeColorSection) {
	bases := themeColorBases(resolvePalette(st.cfg.Appearance, id))
	for i, key := range section.keys {
		if i > 0 {
			renderSettingsDivider("theme-divider-" + key)
		}
		title := themeColorTitle(key)
		renderThemeColorRow(themeColorRowPrefix+key, "theme-color-row-"+key, title, func() {
			renderThemeColor(st, page, id, key, title, bases[key])
		})
	}
}

// renderThemeColorRow 渲染一行颜色设置：布局与普通设置行一致（左侧标题、右侧控件），
// 行自身的 key 用索引里登记的 row-theme-color-<key>，让设置搜索能定位到这一行。
func renderThemeColorRow(rowKey, controlKey, title string, body func()) {
	var row ui.Element
	if settingsRowFocus.jumpID != "" || settingsRowFocus.highlightID != "" {
		row = settingRowPartsTall(rowKey, controlKey, title, func(row ui.Element) ui.Element {
			return applySettingsRowFocus(row, rowKey)
		}, body)
	} else {
		row = SettingRowKeyedTall(rowKey, controlKey, title, body)
	}
	// 行写成 Group 角色并以行 key 为无障碍名：搜索定位需要它作为可寻址目标。
	row.Label(rowKey).Role(ui.RoleGroup)
}

// themeColorPickerOpen 只在 UI 线程读取。应用主题会重建窗口，取消取色器的指针操作。
func (st *SettingsState) themeColorPickerOpen() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.openSheet != "themes" || st.themesPage == nil {
		return false
	}
	for _, open := range st.themesPage.colorOpen {
		if *open {
			return true
		}
	}
	return false
}

func renderThemeColor(st *SettingsState, page *themesSheetState, id, key, title string, color s.Color) {
	currentColor := func() (s.Color, bool, bool) {
		t, _ := st.cfg.Appearance.ThemeByID(id)
		cur := themeColorBases(resolvePalette(st.cfg.Appearance, id))[key]
		_, chg := t.Colors[key]
		return cur, t.Colors[key] == config.ThemeAccentSystem, chg
	}
	renderThemeReset("theme-reset-color-"+key, title, func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, _, chg := currentColor()
		return chg
	}, func() { mutateTheme(st, func(a *config.AppearanceConfig) { a.ResetThemeColor(id, key) }) })
	ui.Text(func() string {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		cur, sys, _ := currentColor()
		if sys {
			return locale.T("setCoreThemeColorSystemValue")
		}
		return formatThemeColor(cur)
	}).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
	// 颜色地址必须跨帧保留，供拾色面板持续写入；开关地址同样取自参数求值，
	// 不经过随后就地改写过的局部变量，面板才能跨帧保持打开。
	valueKey := id + "/" + key
	value := page.colors[valueKey]
	if value == nil {
		value = new(s.Color)
		page.colors[valueKey] = value
	}
	*value = color
	open := page.colorOpen[valueKey]
	if open == nil {
		open = new(bool)
		page.colorOpen[valueKey] = open
	}
	openSig := ui.NewSignal(*open)
	colorSig := ui.NewSignal(*value)
	ui.OnCleanup(func() {
		if *open {
			*open = false
			st.publish(settingsDomainSave)
		}
	})
	ui.Watch(openSig.Get, func(v, wasOpen bool) {
		*open = v
		if v {
			cur, _, _ := currentColor()
			*value = cur
			if colorSig.Peek() != cur {
				colorSig.Set(cur)
			}
		} else if wasOpen {
			st.publish(settingsDomainSave)
		}
	})
	isFollows := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		_, sys, _ := currentColor()
		return sys
	}
	// 按钮与色块都取 Space6 并量在色块自身：行高由 SettingRowKeyedTall 的右侧控件决定，按钮始终落在行内。
	trigger := ui.ButtonBase().Key("theme-color-"+id+"-"+key).
		Label(locale.T("setCoreEditLabel", "title", title)).
		Disabled(isFollows).
		Style(
			s.Width(Space6),
			s.Height(Space6),
			s.Radius(RadiusXS),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
			s.Pressed(s.Scale(buttonPressScale)), motionPressScale(false),
		).
		OnClick(func() {
			if isFollows() {
				return
			}
			*open = true
			openSig.Set(true)
		})
	focusRing(trigger)
	trigger.Children(func() {
		ui.Box().Key("theme-color-swatch-" + key).Style(
			s.Width(Space6), s.Height(Space6), s.Radius(RadiusXS),
			s.Background(func() s.Color {
				st.domainSignal(settingsDomainPage).Get()
				st.domainSignal(settingsDomainCfg).Get()
				cur, _, _ := currentColor()
				return cur
			}),
			s.BorderWidth(Hairline), s.BorderColor(s.Palette.Border),
		)
	})
	PopoverCard(trigger, PopoverProps{Key: "theme-color-picker-" + id + "/" + key, Open: openSig}, func() {
		mountedColor := false
		ui.Watch(colorSig.Get, func(nextColor, _ s.Color) {
			if !mountedColor {
				mountedColor = true
				return
			}
			*value = nextColor
			if _, sys, _ := currentColor(); !sys {
				next := formatThemeColor(nextColor)
				mutateTheme(st, func(a *config.AppearanceConfig) { _ = a.SetThemeColor(id, key, next) })
			}
		})
		ui.ColorPicker(colorSig).Key("picker")
	})
}
