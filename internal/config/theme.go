package config

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"mcode/internal/locale"
)

// ThemeDef 保存主题。内置主题只存覆盖项，还原回到代码里的默认调色板。
// 自定义主题自带一份初始颜色 Defaults：复制时把源主题当时解析出来的颜色冻结进去，
// Colors 只记之后的修改，还原回到这份初始值，不再引用源主题。
type ThemeDef struct {
	ID       string            `json:"id"`
	Name     string            `json:"name,omitempty"`
	Base     string            `json:"base"`
	Defaults map[string]string `json:"defaults,omitempty"`
	Colors   map[string]string `json:"colors,omitempty"`
	Fonts    map[string]int    `json:"fonts,omitempty"`
}

// ThemeColorKeys 按界面顺序列出颜色覆盖项。
var ThemeColorKeys = []string{
	// 用户消息气泡底色，未设置时沿用气泡当前底色（卡片色）。
	"canvas", "main", "card", "raised", "popover", "code_background", "table_header", "composer_background", "user_message_background", "text", "text_secondary", "text_tertiary", "code_text",
	"accent", "danger", "warning", "success", "caution", "plan", "border", "divider",
	// Markdown 渲染角色：标题、次要标记（列表圆点/序号/引用/代码块语言标签）、链接、粗体。
	"code_heading", "code_muted", "code_link", "code_strong",
	// 引用块专用色：引用文字与左侧竖线。
	"quote_text", "quote_bar",
}

const ThemeAccentSystem = "system"

// ThemeFontKeys 按界面顺序列出字号覆盖项。
var ThemeFontKeys = []string{"sidebar", "conversation", "interface", "code", "terminal", "editor"}

func IsThemeScaleFont(key string) bool {
	return key == "sidebar" || key == "conversation" || key == "interface"
}

func ThemeFontRange(key string) (min, max, def int, ok bool) {
	if IsThemeScaleFont(key) {
		return MinTextScale, MaxTextScale, DefaultTextScale, true
	}
	switch key {
	case "code":
		return MinCodeFontSize, MaxCodeFontSize, DefaultCodeFontSize, true
	case "terminal":
		return MinTerminalFontSize, MaxTerminalFontSize, DefaultTerminalFontSize, true
	case "editor":
		return MinEditorFontSize, MaxEditorFontSize, DefaultEditorFontSize, true
	default:
		return 0, 0, 0, false
	}
}

func NormalizeThemeFont(key string, v int) (int, bool) {
	lower, upper, _, ok := ThemeFontRange(key)
	if !ok {
		return 0, false
	}
	v = min(max(v, lower), upper)
	return v, true
}

var themeColorPattern = regexp.MustCompile(`^#([0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

func ValidThemeColor(key, value string) bool {
	return slices.Contains(ThemeColorKeys, key) &&
		((key == "accent" && value == ThemeAccentSystem) || themeColorPattern.MatchString(value))
}

type builtinTheme struct {
	Base   string
	Name   string // locale 键。显示名由 ThemeDisplayName 按当前界面语言取。
	Colors map[string]string
	// Dark 是这个内置主题的亮暗。复制时记到副本的 base 上，之后不再从调色板 ID 推断。
	Dark bool
}

func mergeThemeColors(base, overrides map[string]string) map[string]string {
	colors := maps.Clone(base)
	for key, value := range overrides {
		colors[key] = value
	}
	return colors
}

var builtinThemes = func() map[string]builtinTheme {
	lightColors := map[string]string{
		"canvas": "#F5F5F3", "main": "#FAFAF9", "card": "#FFFFFF", "raised": "#FFFFFF", "popover": "#FFFFFF",
		"text": "#000000D9", "text_secondary": "#00000099", "text_tertiary": "#00000094",
		"accent": "#0062CC", "danger": "#C82333", "warning": "#A85500", "success": "#167936", "caution": "#8A6700", "plan": "#8A2BB8",
		"border": "#00000024", "divider": "#00000038",
	}
	darkColors := map[string]string{
		"canvas": "#141414", "main": "#1C1C1C", "card": "#1F1F1F", "raised": "#242424", "popover": "#2B2B2B",
		"text": "#FFFFFFD9", "text_secondary": "#FFFFFF99", "text_tertiary": "#FFFFFF61",
		"accent": "#0A84FF", "danger": "#FF453A", "warning": "#FF9F0A", "success": "#30D158", "caution": "#E8C15A", "plan": "#BF5AF2",
		"border": "#FFFFFF24", "divider": "#FFFFFF38",
	}
	colorfulLightOverrides := map[string]string{
		"accent": "#0062CC", "code_background": "#CAF8DC00", "code_heading": "#5B8FE6E6", "code_link": "#0062CC", "code_muted": "#EC4899", "code_strong": "#B27551", "code_text": "#D4922B", "composer_background": "#EAF2F1", "danger": "#C8253D", "quote_bar": "#8F6802", "success": "#337E58", "table_header": "#E4EEFF", "text": "#4D5666D8", "text_secondary": "#677176", "text_tertiary": "#879095", "user_message_background": "#DDF0EEDC", "warning": "#8F6802",
	}
	colorfulDarkOverrides := map[string]string{
		"accent": "#e9c1ff", "code_background": "#0a1b00", "code_heading": "#D3B147", "code_link": "#82aaff", "code_muted": "#e9c1ff", "code_strong": "#F4D69F", "code_text": "#e9c1ff", "danger": "#ff8288", "quote_bar": "#F4D69F", "quote_text": "#81b1be", "success": "#b4e88d", "table_header": "#2D4985", "text_secondary": "#81b1be", "text_tertiary": "#5b8c98", "user_message_background": "#043844", "warning": "#f4d69f",
	}
	return map[string]builtinTheme{
		ThemeLight:         {Base: ThemeLight, Name: "setCoreThemeLight", Colors: lightColors},
		ThemeDark:          {Base: ThemeDark, Name: "setCoreThemeDark", Colors: darkColors, Dark: true},
		ThemeColorfulLight: {Base: ThemeLight, Name: "setCoreThemeColorfulLight", Colors: mergeThemeColors(lightColors, colorfulLightOverrides)},
		ThemeColorfulDark:  {Base: ThemeDark, Name: "setCoreThemeColorfulDark", Colors: mergeThemeColors(darkColors, colorfulDarkOverrides), Dark: true},
	}
}()

func IsBuiltinTheme(id string) bool {
	_, ok := builtinThemes[id]
	return ok
}

func (a AppearanceConfig) ThemeByID(id string) (ThemeDef, bool) {
	for _, theme := range a.Themes {
		if theme.ID == id {
			return theme, true
		}
	}
	if theme, ok := builtinThemes[id]; ok {
		return ThemeDef{ID: id, Base: theme.Base}, true
	}
	return ThemeDef{}, false
}

func (a AppearanceConfig) ActiveThemeID(systemDark bool) string {
	if a.Theme != ThemeSystem {
		if _, ok := a.ThemeByID(a.Theme); ok {
			return a.Theme
		}
	}
	if systemDark {
		return ThemeDark
	}
	return ThemeLight
}

func (a AppearanceConfig) ThemeFonts(id string) map[string]int {
	theme, _ := a.ThemeByID(id)
	fonts := make(map[string]int, len(ThemeFontKeys))
	for _, key := range ThemeFontKeys {
		_, _, fonts[key], _ = ThemeFontRange(key)
		if value, ok := theme.Fonts[key]; ok {
			fonts[key] = value
		}
	}
	return fonts
}

// ThemeDisplayName 返回当前界面语言下的显示名。内置主题取 locale 键，自定义主题用落盘的名字。
func (a AppearanceConfig) ThemeDisplayName(id string) string {
	if theme, ok := builtinThemes[id]; ok {
		return locale.T(theme.Name)
	}
	theme, _ := a.ThemeByID(id)
	return theme.Name
}

// BuiltinThemeColors 返回内置主题的默认颜色表副本。
func BuiltinThemeColors(id string) (map[string]string, bool) {
	theme, ok := builtinThemes[id]
	if !ok {
		return nil, false
	}
	return maps.Clone(theme.Colors), true
}

func (a AppearanceConfig) uniqueThemeName(name string) string {
	used := make(map[string]bool, len(a.Themes))
	for _, theme := range a.Themes {
		if !IsBuiltinTheme(theme.ID) {
			used[theme.Name] = true
		}
	}
	candidate := name
	for n := 2; used[candidate]; n++ {
		candidate = fmt.Sprintf("%s %d", name, n)
	}
	return candidate
}

// ThemeDarkAppearance 判断主题是不是深色。内置主题看自己声明的 Dark，
// 自定义主题只看 base 这个亮暗标记。
func ThemeDarkAppearance(id, base string) bool {
	return themeAppearance(id, base) == ThemeDark
}

// themeAppearance 是主题的亮暗：light 或 dark。
func themeAppearance(id, base string) string {
	if builtin, ok := builtinThemes[id]; ok {
		base = id
		if builtin.Dark {
			return ThemeDark
		}
		return ThemeLight
	}
	if base == ThemeLight {
		return ThemeLight
	}
	return ThemeDark
}

// defaultsForBase 是旧主题的初始调色板。旧数据的 base 可以是四个内置主题之一，
// 颜色按相对这个调色板的覆盖项解释。
func defaultsForBase(base string) map[string]string {
	colors, ok := BuiltinThemeColors(base)
	if !ok {
		colors, _ = BuiltinThemeColors(ThemeDark)
	}
	return colors
}

// ResolvedThemeColors 返回主题当前显示的全部颜色。内置主题取自己的调色板，
// 自定义主题的颜色全部在初始值与修改项里，不从 base 取色。
func (a AppearanceConfig) ResolvedThemeColors(id string) map[string]string {
	def, _ := a.ThemeByID(id)
	var colors map[string]string
	if IsBuiltinTheme(id) {
		colors, _ = BuiltinThemeColors(id)
	}
	if colors == nil {
		colors = map[string]string{}
	}
	maps.Copy(colors, def.Defaults)
	maps.Copy(colors, def.Colors)
	return colors
}

// fillThemeDefaults 给没有初始值的自定义主题补上 base 指向的调色板。
// 必须在把 base 折成亮暗之前调用，否则多彩主题会退化成普通深浅色。
func fillThemeDefaults(theme *ThemeDef) bool {
	if IsBuiltinTheme(theme.ID) || len(theme.Defaults) > 0 {
		return false
	}
	theme.Defaults = defaultsForBase(theme.Base)
	return true
}

func (a *AppearanceConfig) AddTheme(sourceID string) (ThemeDef, bool) {
	source, ok := a.ThemeByID(sourceID)
	if !ok {
		return ThemeDef{}, false
	}
	// 复制把源主题当时的颜色冻结成副本的初始值，并把源主题的亮暗记到 base。
	// 之后源主题怎么改都与副本无关，副本上的还原回到这一份初始值。
	theme := ThemeDef{
		ID: uuid.NewString(), Name: a.uniqueThemeName(locale.T("setCoreThemeCopy", "name", a.ThemeDisplayName(sourceID))),
		Base: themeAppearance(sourceID, source.Base), Defaults: a.ResolvedThemeColors(sourceID), Fonts: maps.Clone(source.Fonts),
	}
	a.Themes = append(a.Themes, theme)
	return theme, true
}

func (a *AppearanceConfig) RenameTheme(id, name string) bool {
	name = strings.TrimSpace(name)
	if IsBuiltinTheme(id) || name == "" {
		return false
	}
	for i := range a.Themes {
		if a.Themes[i].ID == id {
			a.Themes[i].Name = name
			return true
		}
	}
	return false
}

func (a *AppearanceConfig) RemoveTheme(id string) bool {
	if IsBuiltinTheme(id) {
		return false
	}
	for i := range a.Themes {
		if a.Themes[i].ID == id {
			a.Themes = slices.Delete(a.Themes, i, i+1)
			if a.Theme == id {
				a.Theme = ThemeSystem
			}
			return true
		}
	}
	return false
}

// storeTheme 清理空覆盖项，内置主题没有覆盖时不落盘。
func (a *AppearanceConfig) storeTheme(theme ThemeDef) {
	if len(theme.Defaults) == 0 {
		theme.Defaults = nil
	}
	if len(theme.Colors) == 0 {
		theme.Colors = nil
	}
	if len(theme.Fonts) == 0 {
		theme.Fonts = nil
	}
	for i := range a.Themes {
		if a.Themes[i].ID == theme.ID {
			if IsBuiltinTheme(theme.ID) && theme.Colors == nil && theme.Fonts == nil {
				a.Themes = slices.Delete(a.Themes, i, i+1)
			} else {
				a.Themes[i] = theme
			}
			return
		}
	}
	if !IsBuiltinTheme(theme.ID) || theme.Colors != nil || theme.Fonts != nil {
		a.Themes = append(a.Themes, theme)
	}
}

func (a *AppearanceConfig) SetThemeColor(id, key, value string) error {
	if !ValidThemeColor(key, value) {
		return fmt.Errorf("主题颜色 %q 的值 %q 非法", key, value)
	}
	theme, ok := a.ThemeByID(id)
	if !ok {
		return fmt.Errorf("主题 %q 不存在", id)
	}
	// 改回初始值就不再算修改。自定义主题的初始值是复制时冻结的那份，内置主题没有这份，回到默认即删除覆盖。
	if !IsBuiltinTheme(id) && theme.Defaults[key] == value {
		delete(theme.Colors, key)
	} else {
		if theme.Colors == nil {
			theme.Colors = make(map[string]string)
		}
		theme.Colors[key] = value
	}
	a.storeTheme(theme)
	return nil
}

func (a *AppearanceConfig) ResetThemeColor(id, key string) {
	if theme, ok := a.ThemeByID(id); ok {
		delete(theme.Colors, key)
		a.storeTheme(theme)
	}
}

func (a *AppearanceConfig) SetThemeFont(id, key string, v int) error {
	v, ok := NormalizeThemeFont(key, v)
	if !ok {
		return fmt.Errorf("主题字号 %q 非法", key)
	}
	theme, ok := a.ThemeByID(id)
	if !ok {
		return fmt.Errorf("主题 %q 不存在", id)
	}
	_, _, def, _ := ThemeFontRange(key)
	if v == def {
		delete(theme.Fonts, key)
	} else {
		if theme.Fonts == nil {
			theme.Fonts = make(map[string]int)
		}
		theme.Fonts[key] = v
	}
	a.storeTheme(theme)
	return nil
}

func (a *AppearanceConfig) ResetThemeFont(id, key string) {
	if theme, ok := a.ThemeByID(id); ok {
		delete(theme.Fonts, key)
		a.storeTheme(theme)
	}
}

func (a *AppearanceConfig) ResetTheme(id string) {
	if theme, ok := a.ThemeByID(id); ok {
		theme.Colors, theme.Fonts = nil, nil
		a.storeTheme(theme)
	}
}

type themeTransfer struct {
	Name     string            `json:"name"`
	Base     string            `json:"base"`
	Defaults map[string]string `json:"defaults,omitempty"`
	Colors   map[string]string `json:"colors,omitempty"`
	Fonts    map[string]int    `json:"fonts,omitempty"`
}

func (a AppearanceConfig) ExportTheme(id string) ([]byte, error) {
	theme, ok := a.ThemeByID(id)
	if !ok {
		return nil, fmt.Errorf("主题 %q 不存在", id)
	}
	// 内置主题没有 defaults。导出时只冻结解析出的颜色，覆盖项不再重复写出。
	defaults, colors := theme.Defaults, theme.Colors
	if IsBuiltinTheme(id) {
		defaults, colors = a.ResolvedThemeColors(id), nil
	}
	return json.MarshalIndent(themeTransfer{a.ThemeDisplayName(id), themeAppearance(id, theme.Base), defaults, colors, theme.Fonts}, "", "  ")
}

// ParseThemeTransfer 只解析 mcode 自有主题格式。pi 主题走 parsePiThemeTransfer。
func ParseThemeTransfer(data []byte) (ThemeDef, error) {
	return parseMcodeThemeTransfer(data)
}

func parseMcodeThemeTransfer(data []byte) (ThemeDef, error) {
	var imported themeTransfer
	if err := json.Unmarshal(data, &imported); err != nil {
		return ThemeDef{}, fmt.Errorf("解析主题失败：%w", err)
	}
	// 旧文件没有 defaults，base 可以是内置调色板 ID。先按原 base 取调色板，再折成亮暗。
	if len(imported.Defaults) == 0 && IsBuiltinTheme(imported.Base) {
		imported.Defaults = defaultsForBase(imported.Base)
	}
	if IsBuiltinTheme(imported.Base) {
		imported.Base = themeAppearance(imported.Base, "")
	}
	if imported.Base != ThemeLight && imported.Base != ThemeDark {
		return ThemeDef{}, fmt.Errorf("主题 base %q 非法", imported.Base)
	}
	for key, value := range imported.Defaults {
		if !slices.Contains(ThemeColorKeys, key) {
			delete(imported.Defaults, key)
		} else if !ValidThemeColor(key, value) {
			return ThemeDef{}, fmt.Errorf("主题初始颜色 %q 的值 %q 非法", key, value)
		}
	}
	for key, value := range imported.Colors {
		if !slices.Contains(ThemeColorKeys, key) {
			delete(imported.Colors, key)
		} else if !ValidThemeColor(key, value) {
			return ThemeDef{}, fmt.Errorf("主题颜色 %q 的值 %q 非法", key, value)
		}
	}
	for key, value := range imported.Fonts {
		value, ok := NormalizeThemeFont(key, value)
		_, _, def, _ := ThemeFontRange(key)
		if !ok || value == def {
			delete(imported.Fonts, key)
		} else {
			imported.Fonts[key] = value
		}
	}
	return ThemeDef{Name: imported.Name, Base: imported.Base, Defaults: imported.Defaults, Colors: imported.Colors, Fonts: imported.Fonts}, nil
}

func (a *AppearanceConfig) ImportTheme(data []byte) (ThemeDef, error) {
	parsed, err := parseMcodeThemeTransfer(data)
	if err != nil {
		return ThemeDef{}, err
	}
	return a.addTransfer(themeTransfer{Name: parsed.Name, Base: parsed.Base, Defaults: parsed.Defaults, Colors: parsed.Colors, Fonts: parsed.Fonts}), nil
}

// AddThemeTransfer 把已解析的导入项加入主题列表。
func (a *AppearanceConfig) AddThemeTransfer(imported ThemeDef) ThemeDef {
	return a.addTransfer(themeTransfer{Name: imported.Name, Base: imported.Base, Defaults: imported.Defaults, Colors: imported.Colors, Fonts: imported.Fonts})
}

// addTransfer 把已校验的导入项加入主题列表，所有导入入口共用这一条路径。
func (a *AppearanceConfig) addTransfer(imported themeTransfer) ThemeDef {
	name := strings.TrimSpace(imported.Name)
	if name == "" {
		name = locale.T("setCoreThemeImported")
	}
	theme := ThemeDef{uuid.NewString(), a.uniqueThemeName(name), imported.Base, imported.Defaults, imported.Colors, imported.Fonts}
	fillThemeDefaults(&theme)
	if len(theme.Colors) == 0 {
		theme.Colors = nil
	}
	if len(theme.Fonts) == 0 {
		theme.Fonts = nil
	}
	a.Themes = append(a.Themes, theme)
	return theme
}

func (a AppearanceConfig) validateThemes() error {
	seen := make(map[string]bool, len(a.Themes))
	for _, theme := range a.Themes {
		if theme.ID == "" || theme.ID == ThemeSystem || seen[theme.ID] {
			return fmt.Errorf("appearance.themes 含非法或重复的 ID %q", theme.ID)
		}
		seen[theme.ID] = true
		if (IsBuiltinTheme(theme.ID) && theme.Base != builtinThemes[theme.ID].Base) ||
			(!IsBuiltinTheme(theme.ID) && theme.Base != ThemeLight && theme.Base != ThemeDark) {
			return fmt.Errorf("appearance.themes[%q].base %q 非法", theme.ID, theme.Base)
		}
		if IsBuiltinTheme(theme.ID) && len(theme.Defaults) > 0 {
			return fmt.Errorf("appearance.themes[%q].defaults 只属于自定义主题", theme.ID)
		}
		if !IsBuiltinTheme(theme.ID) && strings.TrimSpace(theme.Name) == "" {
			return fmt.Errorf("appearance.themes[%q].name 不能为空", theme.ID)
		}
		for _, colors := range []struct {
			name   string
			colors map[string]string
		}{{"defaults", theme.Defaults}, {"colors", theme.Colors}} {
			for key, value := range colors.colors {
				if !ValidThemeColor(key, value) {
					return fmt.Errorf("appearance.themes[%q].%s[%q] %q 非法", theme.ID, colors.name, key, value)
				}
			}
		}
		for key, value := range theme.Fonts {
			if normalized, ok := NormalizeThemeFont(key, value); !ok || normalized != value {
				return fmt.Errorf("appearance.themes[%q].fonts[%q] %d 非法", theme.ID, key, value)
			}
		}
	}
	if a.Theme != ThemeSystem {
		if _, ok := a.ThemeByID(a.Theme); !ok {
			return fmt.Errorf("invalid appearance.theme %q: 主题不存在", a.Theme)
		}
	}
	return nil
}

func (a *AppearanceConfig) repairThemes() []string {
	var warnings []string
	seen := make(map[string]bool, len(a.Themes))
	var themes []ThemeDef
	for _, theme := range a.Themes {
		if theme.ID == "" || theme.ID == ThemeSystem || seen[theme.ID] {
			warnings = append(warnings, fmt.Sprintf("appearance.themes 的 ID %q 为空、保留或重复，已丢弃", theme.ID))
			continue
		}
		seen[theme.ID] = true
		base := theme.Base
		if IsBuiltinTheme(theme.ID) {
			theme.Base = builtinThemes[theme.ID].Base
			if len(theme.Defaults) > 0 {
				theme.Defaults = nil
				warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].defaults 只属于自定义主题，已丢弃", theme.ID))
			}
		} else {
			if fillThemeDefaults(&theme) {
				warnings = append(warnings, fmt.Sprintf("appearance.themes[%q] 缺少初始颜色，已按 base %q 补齐", theme.ID, base))
			}
			if IsBuiltinTheme(theme.Base) {
				theme.Base = themeAppearance(theme.Base, "")
			} else if theme.Base != ThemeLight && theme.Base != ThemeDark {
				theme.Base = ThemeDark
			}
		}
		if base != theme.Base {
			warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].base %q 非法，已重置为 %q", theme.ID, base, theme.Base))
		}
		if !IsBuiltinTheme(theme.ID) && strings.TrimSpace(theme.Name) == "" {
			theme.Name = locale.T("setCoreThemeUnnamed")
			warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].name 为空，已设为 %s", theme.ID, theme.Name))
		}
		for _, colors := range []struct {
			name   string
			colors map[string]string
		}{{"defaults", theme.Defaults}, {"colors", theme.Colors}} {
			for key, value := range colors.colors {
				if !ValidThemeColor(key, value) {
					delete(colors.colors, key)
					warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].%s[%q] %q 非法，已丢弃", theme.ID, colors.name, key, value))
				}
			}
		}
		if len(theme.Defaults) == 0 {
			theme.Defaults = nil
		}
		for key, value := range theme.Fonts {
			normalized, ok := NormalizeThemeFont(key, value)
			if !ok {
				delete(theme.Fonts, key)
				warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].fonts[%q] 未知，已丢弃", theme.ID, key))
				continue
			}
			if normalized != value {
				warnings = append(warnings, fmt.Sprintf("appearance.themes[%q].fonts[%q] %d 非法，已修复为 %d", theme.ID, key, value, normalized))
			}
			_, _, def, _ := ThemeFontRange(key)
			if normalized == def {
				delete(theme.Fonts, key)
			} else {
				theme.Fonts[key] = normalized
			}
		}
		if len(theme.Colors) == 0 {
			theme.Colors = nil
		}
		if len(theme.Fonts) == 0 {
			theme.Fonts = nil
		}
		if !IsBuiltinTheme(theme.ID) || theme.Colors != nil || theme.Fonts != nil {
			themes = append(themes, theme)
		}
	}
	a.Themes = themes
	return warnings
}
