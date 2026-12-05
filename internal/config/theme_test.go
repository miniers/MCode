package config

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"mcode/internal/locale"
)

func TestBuiltinThemes(t *testing.T) {
	for _, id := range []string{ThemeLight, ThemeDark, ThemeColorfulLight, ThemeColorfulDark} {
		if !IsBuiltinTheme(id) {
			t.Errorf("%s 应为内置主题", id)
		}
	}
	for id, base := range map[string]string{ThemeColorfulLight: ThemeLight, ThemeColorfulDark: ThemeDark} {
		theme, ok := (AppearanceConfig{}).ThemeByID(id)
		if !ok || theme.Base != base {
			t.Errorf("主题 %s 的 base = %q，期望 %q", id, theme.Base, base)
		}
	}
	prev := locale.Current()
	t.Cleanup(func() { locale.SetLocaleFunc(func() string { return prev }) })
	for _, tc := range []struct{ locale, light, dark, colorfulLight, colorfulDark string }{
		{"zh-Hans", "浅色", "深色", "多彩浅色", "多彩深色"},
		{"en", "Light", "Dark", "Colorful Light", "Colorful Dark"},
	} {
		locale.SetLocaleFunc(func() string { return tc.locale })
		got := map[string]string{}
		for _, id := range []string{ThemeLight, ThemeDark, ThemeColorfulLight, ThemeColorfulDark} {
			got[id] = (AppearanceConfig{}).ThemeDisplayName(id)
		}
		want := map[string]string{ThemeLight: tc.light, ThemeDark: tc.dark, ThemeColorfulLight: tc.colorfulLight, ThemeColorfulDark: tc.colorfulDark}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("locale=%s 内置显示名 = %v，期望 %v", tc.locale, got, want)
		}
	}
}

func TestColorfulBuiltinTheme(t *testing.T) {
	colors, ok := BuiltinThemeColors(ThemeColorfulLight)
	if !ok || len(colors) < 15 || colors["text"] != "#4D5666D8" {
		t.Fatalf("多彩浅色默认颜色不符：%v, %v", colors, ok)
	}
	if colorsAgain, ok := BuiltinThemeColors("custom"); ok || colorsAgain != nil {
		t.Fatalf("非内置主题应返回 nil、false：%v, %v", colorsAgain, ok)
	}
}

func TestBuiltinThemeColorsComplete(t *testing.T) {
	baseKeys := []string{"canvas", "main", "card", "raised", "popover", "text", "text_secondary", "text_tertiary", "accent", "danger", "warning", "success", "caution", "plan", "border", "divider"}
	for _, id := range []string{ThemeLight, ThemeDark, ThemeColorfulLight, ThemeColorfulDark} {
		colors, ok := BuiltinThemeColors(id)
		if !ok || len(colors) == 0 {
			t.Fatalf("主题 %s 默认颜色为空：%v, %v", id, colors, ok)
		}
		for _, key := range baseKeys {
			if _, ok := colors[key]; !ok {
				t.Fatalf("主题 %s 缺少基础颜色 %s", id, key)
			}
		}
		for key, value := range colors {
			if !ValidThemeColor(key, value) {
				t.Fatalf("主题 %s 颜色 %s=%s 非法", id, key, value)
			}
		}
	}
	light, _ := BuiltinThemeColors(ThemeLight)
	dark, _ := BuiltinThemeColors(ThemeDark)
	colorfulLight, _ := BuiltinThemeColors(ThemeColorfulLight)
	colorfulDark, _ := BuiltinThemeColors(ThemeColorfulDark)
	if light["text"] == dark["text"] {
		t.Fatal("浅色与深色 text 不应相同")
	}
	if colorfulLight["canvas"] != light["canvas"] {
		t.Fatalf("多彩浅色 canvas 未继承浅色：%s", colorfulLight["canvas"])
	}
	if colorfulDark["text"] != dark["text"] {
		t.Fatalf("多彩深色 text 未继承深色：%s", colorfulDark["text"])
	}
}

func TestAddThemeCopiesBuiltinColors(t *testing.T) {
	for _, id := range []string{ThemeLight, ThemeDark, ThemeColorfulLight, ThemeColorfulDark} {
		a := AppearanceConfig{}
		theme, ok := a.AddTheme(id)
		if !ok {
			t.Fatalf("复制内置主题 %s 失败", id)
		}
		want, _ := BuiltinThemeColors(id)
		if !reflect.DeepEqual(theme.Defaults, want) || len(theme.Colors) != 0 {
			t.Fatalf("复制内置主题 %s 应把当时的颜色冻结为初始值且不带修改项：%+v", id, theme)
		}
		if theme.Base != ThemeLight && theme.Base != ThemeDark {
			t.Fatalf("副本 base 应为亮暗族：%+v", theme)
		}
		if err := a.SetThemeColor(theme.ID, "canvas", "#123456"); err != nil {
			t.Fatal(err)
		}
		if after, _ := BuiltinThemeColors(id); after["canvas"] == "#123456" {
			t.Fatalf("修改副本改动了内置主题 %s", id)
		}
		a.ResetThemeColor(theme.ID, "canvas")
		reset, _ := a.ThemeByID(theme.ID)
		if _, changed := reset.Colors["canvas"]; changed || a.ResolvedThemeColors(theme.ID)["canvas"] != want["canvas"] {
			t.Fatalf("还原未回到复制时的颜色：%+v", reset)
		}
	}
}

func TestAddThemeChainsDefaults(t *testing.T) {
	a := AppearanceConfig{}
	first, ok := a.AddTheme(ThemeColorfulLight)
	if !ok {
		t.Fatal("复制多彩浅色失败")
	}
	if err := a.SetThemeColor(first.ID, "canvas", "#123456"); err != nil {
		t.Fatal(err)
	}
	second, ok := a.AddTheme(first.ID)
	if !ok {
		t.Fatal("二级复制失败")
	}
	if second.Defaults["canvas"] != "#123456" || len(second.Colors) != 0 {
		t.Fatalf("二级副本的初始值应是上一级当时的颜色：%+v", second)
	}
	if err := a.SetThemeColor(first.ID, "canvas", "#654321"); err != nil {
		t.Fatal(err)
	}
	if got := a.ResolvedThemeColors(second.ID)["canvas"]; got != "#123456" {
		t.Fatalf("源主题后续修改不应影响副本：%s", got)
	}
	if err := a.SetThemeColor(second.ID, "canvas", "#abcdef"); err != nil {
		t.Fatal(err)
	}
	a.ResetThemeColor(second.ID, "canvas")
	if got := a.ResolvedThemeColors(second.ID)["canvas"]; got != "#123456" {
		t.Fatalf("还原应回到复制时的颜色，而不是内置调色板：%s", got)
	}
}

func TestThemeAddRenameRemove(t *testing.T) {
	a := AppearanceConfig{Theme: ThemeSystem}
	if _, ok := a.AddTheme("missing"); ok {
		t.Fatal("不存在的源主题不应复制")
	}
	if err := a.SetThemeColor(ThemeLight, "text", "#123456"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetThemeFont(ThemeLight, "code", 18); err != nil {
		t.Fatal(err)
	}
	prev := locale.Current()
	t.Cleanup(func() { locale.SetLocaleFunc(func() string { return prev }) })
	locale.SetLocaleFunc(func() string { return "zh-Hans" })
	for _, name := range []string{"浅色 副本", "浅色 副本 2", "浅色 副本 3"} {
		theme, ok := a.AddTheme(ThemeLight)
		if !ok || theme.Name != name || theme.Base != ThemeLight {
			t.Fatalf("复制结果：%+v, %v", theme, ok)
		}
		if _, err := uuid.Parse(theme.ID); err != nil {
			t.Fatal(err)
		}
		if err := a.SetThemeColor(theme.ID, "text", "#abcdef"); err != nil {
			t.Fatal(err)
		}
		if err := a.SetThemeFont(theme.ID, "code", 20); err != nil {
			t.Fatal(err)
		}
		source, _ := a.ThemeByID(ThemeLight)
		if source.Colors["text"] != "#123456" || source.Fonts["code"] != 18 {
			t.Fatal("复制未深拷贝覆盖项")
		}
	}
	id := a.Themes[1].ID
	if a.RenameTheme(ThemeLight, "x") || a.RenameTheme(id, "  ") || a.RenameTheme("missing", "x") {
		t.Fatal("非法重命名被接受")
	}
	if !a.RenameTheme(id, "  自定义  ") || a.ThemeDisplayName(id) != "自定义" {
		t.Fatal("用户主题重命名失败")
	}
	if a.RemoveTheme(ThemeLight) || a.RemoveTheme(ThemeDark) || a.RemoveTheme("missing") {
		t.Fatal("不应删除内置或不存在的主题")
	}
	a.Theme = id
	if !a.RemoveTheme(id) || a.Theme != ThemeSystem {
		t.Fatal("删除当前主题未回退 system")
	}
	if _, ok := a.ThemeByID(id); ok {
		t.Fatal("主题未删除")
	}
}

func TestAddThemeCopyNameFollowsLocale(t *testing.T) {
	prev := locale.Current()
	t.Cleanup(func() { locale.SetLocaleFunc(func() string { return prev }) })
	for _, tc := range []struct {
		locale string
		want   string
	}{
		{"en", "Light Copy"},
		{"zh-Hans", "浅色 副本"},
	} {
		locale.SetLocaleFunc(func() string { return tc.locale })
		a := AppearanceConfig{}
		theme, ok := a.AddTheme(ThemeLight)
		if !ok || theme.Name != tc.want {
			t.Fatalf("locale=%s 复制名 = %q，期望 %q", tc.locale, theme.Name, tc.want)
		}
		again, _ := a.AddTheme(ThemeLight)
		if again.Name != tc.want+" 2" {
			t.Fatalf("locale=%s 重名序号 = %q，期望 %q", tc.locale, again.Name, tc.want+" 2")
		}
		fromCopy, _ := a.AddTheme(theme.ID)
		if fromCopy.Name != locale.T("setCoreThemeCopy", "name", theme.Name) {
			t.Fatalf("locale=%s 自定义主题的副本名 = %q", tc.locale, fromCopy.Name)
		}
	}
}

func TestThemeSetResetSparseOverrides(t *testing.T) {
	var a AppearanceConfig
	if err := a.SetThemeColor(ThemeDark, "accent", ThemeAccentSystem); err != nil {
		t.Fatal(err)
	}
	if err := a.SetThemeFont(ThemeDark, "sidebar", 128); err != nil {
		t.Fatal(err)
	}
	if len(a.Themes) != 1 || a.Themes[0].Base != ThemeDark || a.Themes[0].Fonts["sidebar"] != 128 {
		t.Fatalf("内置覆盖项：%+v", a.Themes)
	}
	a.ResetThemeColor(ThemeDark, "accent")
	if a.Themes[0].Colors != nil {
		t.Fatal("空颜色 map 未置 nil")
	}
	a.ResetThemeFont(ThemeDark, "sidebar")
	if len(a.Themes) != 0 {
		t.Fatal("空内置主题未清除")
	}
	if err := a.SetThemeFont(ThemeDark, "code", DefaultCodeFontSize); err != nil || len(a.Themes) != 0 {
		t.Fatal("默认字号不应落盘")
	}
	if err := a.SetThemeFont(ThemeDark, "code", 18); err != nil {
		t.Fatal(err)
	}
	a.ResetTheme(ThemeDark)
	if len(a.Themes) != 0 {
		t.Fatal("重置未清除内置主题")
	}
	custom, _ := a.AddTheme(ThemeDark)
	if err := a.SetThemeColor(custom.ID, "text", "#123456"); err != nil {
		t.Fatal(err)
	}
	a.ResetTheme(custom.ID)
	if theme, ok := a.ThemeByID(custom.ID); !ok || theme.Colors != nil || theme.Fonts != nil {
		t.Fatal("重置应保留用户主题且清除覆盖项")
	}
	for _, err := range []error{
		a.SetThemeColor(ThemeDark, "text", "red"), a.SetThemeColor("missing", "text", "#123456"),
		a.SetThemeColor(ThemeDark, "future", "#FF0000"),
		a.SetThemeFont(ThemeDark, "missing", 1), a.SetThemeFont("missing", "code", 12),
	} {
		if err == nil {
			t.Fatal("非法设置应报错")
		}
	}
	a.ResetTheme("missing")
	a.ResetThemeColor("missing", "text")
	a.ResetThemeFont("missing", "code")
}

func TestThemeFontsAndActiveID(t *testing.T) {
	a := AppearanceConfig{Theme: ThemeSystem}
	want := map[string]int{"sidebar": 100, "conversation": 100, "interface": 100, "code": 12, "terminal": 13, "editor": 12}
	if got := a.ThemeFonts(ThemeLight); !reflect.DeepEqual(got, want) {
		t.Fatalf("默认字号 = %v", got)
	}
	if err := a.SetThemeFont(ThemeLight, "editor", 16); err != nil {
		t.Fatal(err)
	}
	fonts := a.ThemeFonts(ThemeLight)
	want["editor"] = 16
	if !reflect.DeepEqual(fonts, want) {
		t.Fatalf("字号 = %v", fonts)
	}
	fonts["editor"] = 17
	if a.ThemeFonts(ThemeLight)["editor"] != 16 {
		t.Fatal("字号结果应独立")
	}
	custom, _ := a.AddTheme(ThemeDark)
	for _, tt := range []struct{ selected, light, dark string }{
		{ThemeSystem, ThemeLight, ThemeDark}, {ThemeLight, ThemeLight, ThemeLight},
		{ThemeDark, ThemeDark, ThemeDark}, {custom.ID, custom.ID, custom.ID}, {"missing", ThemeLight, ThemeDark},
	} {
		a.Theme = tt.selected
		if a.ActiveThemeID(false) != tt.light || a.ActiveThemeID(true) != tt.dark {
			t.Errorf("ActiveThemeID(%q) 结果错误", tt.selected)
		}
	}
	if a.ThemeDisplayName(ThemeLight) != locale.T("setCoreThemeLight") || a.ThemeDisplayName(ThemeDark) != locale.T("setCoreThemeDark") {
		t.Fatal("内置显示名错误")
	}
}

func TestNormalizeThemeFont(t *testing.T) {
	for _, tt := range []struct {
		key         string
		value, want int
	}{
		{"sidebar", 107, 107}, {"conversation", 110, 110}, {"interface", 140, 140},
		{"sidebar", 50, 80}, {"sidebar", 250, 200}, {"code", 0, 10},
		{"code", 100, 24}, {"terminal", -10, 9}, {"terminal", 100, 28},
		{"editor", 0, 10}, {"editor", 100, 18},
	} {
		if got, ok := NormalizeThemeFont(tt.key, tt.value); !ok || got != tt.want {
			t.Errorf("NormalizeThemeFont(%q, %d) = %d, %v", tt.key, tt.value, got, ok)
		}
	}
	if _, ok := NormalizeThemeFont("unknown", 12); ok {
		t.Fatal("未知字号应拒绝")
	}
	if _, _, _, ok := ThemeFontRange("unknown"); ok {
		t.Fatal("未知字号不应有范围")
	}
	for _, key := range ThemeFontKeys {
		min, max, def, ok := ThemeFontRange(key)
		if !ok || def < min || def > max {
			t.Errorf("%s 范围错误", key)
		}
	}
}

func TestValidThemeColor(t *testing.T) {
	for _, key := range ThemeColorKeys {
		if !ValidThemeColor(key, "#Ab12Ef") || !ValidThemeColor(key, "#Ab12Ef80") {
			t.Errorf("%s 应接受十六进制颜色", key)
		}
	}
	for _, tt := range []struct{ key, value string }{
		{"unknown", "#123456"}, {"text", "system"}, {"text", "#123"},
		{"text", "#1234567"}, {"text", "#12345g"}, {"text", "123456"}, {"text", " #123456"},
	} {
		if ValidThemeColor(tt.key, tt.value) {
			t.Errorf("不应接受 %+v", tt)
		}
	}
	if !ValidThemeColor("accent", ThemeAccentSystem) {
		t.Fatal("accent 应接受 system")
	}
}

func TestParseThemeTransfer(t *testing.T) {
	a := AppearanceConfig{}
	before := len(a.Themes)
	parsed, err := ParseThemeTransfer([]byte(`{"name":"parsed","base":"light","colors":{"accent":"#123456"}}`))
	if err != nil || parsed.Base != ThemeLight || parsed.Colors["accent"] != "#123456" {
		t.Fatalf("解析主题错误：%+v, %v", parsed, err)
	}
	if len(a.Themes) != before {
		t.Fatalf("解析不应改动主题列表：%d -> %d", before, len(a.Themes))
	}
	if _, err := ParseThemeTransfer([]byte(`{"name":"bad","base":"system"}`)); err == nil {
		t.Fatal("非法 base 应返回错误")
	}
	if _, err := ParseThemeTransfer([]byte(`{"name":"pi","appearance":"dark","colors":{"accent":"#123456"}}`)); err == nil {
		t.Fatal("pi 主题不应由 mcode 主题解析器解析")
	}
}

func TestThemeExportImport(t *testing.T) {
	a := AppearanceConfig{}
	theme, _ := a.AddTheme(ThemeDark)
	if err := a.SetThemeColor(theme.ID, "text", "#abcdef80"); err != nil {
		t.Fatal(err)
	}
	if err := a.SetThemeFont(theme.ID, "code", 18); err != nil {
		t.Fatal(err)
	}
	theme, _ = a.ThemeByID(theme.ID)
	data, err := a.ExportTheme(theme.ID)
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	if _, exists := raw["id"]; exists || !strings.Contains(string(data), "\n  \"name\"") {
		t.Fatal("导出应缩进且不带 ID")
	}
	imported, err := a.ImportTheme(data)
	if err != nil {
		t.Fatal(err)
	}
	if imported.ID == theme.ID || imported.Name != theme.Name+" 2" || imported.Base != theme.Base ||
		!reflect.DeepEqual(imported.Colors, theme.Colors) || !reflect.DeepEqual(imported.Fonts, theme.Fonts) {
		t.Fatalf("往返结果不一致：%+v", imported)
	}
	data, err = a.ExportTheme(ThemeColorfulDark)
	if err != nil || !strings.Contains(string(data), `"name": "`+locale.T("setCoreThemeColorfulDark")+`"`) {
		t.Fatalf("内置导出错误：%s, %v", data, err)
	}
	builtin, err := a.ImportTheme(data)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := BuiltinThemeColors(ThemeColorfulDark)
	if builtin.Base != ThemeDark || !reflect.DeepEqual(builtin.Defaults, want) || len(builtin.Colors) != 0 {
		t.Fatalf("导出内置主题再导入应只带调色板、不带覆盖项：base=%s defaults=%v colors=%v", builtin.Base, builtin.Defaults, builtin.Colors)
	}
	legacy, err := a.ImportTheme([]byte(`{"base":"colorful-dark","name":"旧多彩","colors":{"canvas":"#123456"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if legacy.Base != ThemeDark || !reflect.DeepEqual(legacy.Defaults, want) || legacy.Colors["canvas"] != "#123456" {
		t.Fatalf("旧格式多彩文件应按原调色板导入：base=%s defaults=%v colors=%v", legacy.Base, legacy.Defaults, legacy.Colors)
	}
	if _, err := a.ExportTheme("missing"); err == nil {
		t.Fatal("不存在的主题导出应失败")
	}
	imported, err = a.ImportTheme([]byte(`{"base":"light","name":" ","colors":{"future":"invalid","accent":"system"},"fonts":{"future":1,"sidebar":127,"code":999,"editor":12}}`))
	if err != nil || imported.Name != locale.T("setCoreThemeImported") || !reflect.DeepEqual(imported.Colors, map[string]string{"accent": "system"}) ||
		!reflect.DeepEqual(imported.Fonts, map[string]int{"sidebar": 127, "code": 24}) {
		t.Fatalf("导入归一化错误：%+v, %v", imported, err)
	}
}

var themeNewColorKeys = []string{"code_heading", "code_muted", "code_link", "code_strong"}

func TestThemeNewColorKeys(t *testing.T) {
	cfg := Defaults()
	theme, _ := cfg.Appearance.AddTheme(ThemeDark)
	cfg.Appearance.Theme = theme.ID
	for _, key := range themeNewColorKeys {
		if !slices.Contains(ThemeColorKeys, key) {
			t.Fatalf("缺少颜色键 %s", key)
		}
		if err := cfg.Appearance.SetThemeColor(theme.ID, key, "#13579b"); err != nil {
			t.Fatalf("%s 写入失败：%v", key, err)
		}
		if ValidThemeColor(key, ThemeAccentSystem) {
			t.Fatalf("%s 不应接受 system", key)
		}
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	stored, _ := cfg.Appearance.ThemeByID(theme.ID)
	for _, key := range themeNewColorKeys {
		if stored.Colors[key] != "#13579b" {
			t.Fatalf("%s 未保存：%v", key, stored.Colors)
		}
	}
}

func TestSetTableHeaderColor(t *testing.T) {
	cfg := Defaults()
	theme, _ := cfg.Appearance.AddTheme(ThemeDark)
	for _, key := range []string{"table_header", "composer_background"} {
		if err := cfg.Appearance.SetThemeColor(theme.ID, key, "#123456"); err != nil {
			t.Fatalf("%s 写入失败：%v", key, err)
		}
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	stored, _ := cfg.Appearance.ThemeByID(theme.ID)
	for _, key := range []string{"table_header", "composer_background"} {
		if stored.Colors[key] != "#123456" {
			t.Fatalf("%s 未保存：%v", key, stored.Colors)
		}
	}
}

func TestImportThemeRejectsInvalidHeadingColor(t *testing.T) {
	var a AppearanceConfig
	imported, err := a.ImportTheme([]byte(`{"base":"dark","colors":{"code_heading":"#0a0b0c"}}`))
	if err != nil || imported.Colors["code_heading"] != "#0a0b0c" {
		t.Fatalf("合法标题色导入失败：%+v, %v", imported, err)
	}
	for _, key := range themeNewColorKeys {
		data := `{"base":"dark","colors":{"` + key + `":"red"}}`
		count := len(a.Themes)
		if _, err := a.ImportTheme([]byte(data)); err == nil || len(a.Themes) != count {
			t.Fatalf("%s 非法值未被拒绝，err=%v", key, err)
		}
	}
}

func TestThemeExportImportRoundTripNewKeys(t *testing.T) {
	var a AppearanceConfig
	theme, _ := a.AddTheme(ThemeLight)
	want := map[string]string{
		"code_heading": "#111112", "code_muted": "#22222380", "code_link": "#333334", "code_strong": "#444445",
	}
	for key, value := range want {
		if err := a.SetThemeColor(theme.ID, key, value); err != nil {
			t.Fatal(err)
		}
	}
	data, err := a.ExportTheme(theme.ID)
	if err != nil {
		t.Fatal(err)
	}
	imported, err := a.ImportTheme(data)
	if err != nil {
		t.Fatal(err)
	}
	for key, value := range want {
		if imported.Colors[key] != value {
			t.Fatalf("%s 往返丢失：%v", key, imported.Colors)
		}
	}
}

func TestThemeImportInvalid(t *testing.T) {
	var a AppearanceConfig
	for _, data := range []string{
		`{`, `null`, `[]`, `{}`, `{"base":"system"}`, `{"base":"light","colors":{"text":"red"}}`,
		`{"base":"dark","fonts":{"code":"big"}}`, `{"base":"dark"} {}`,
	} {
		if _, err := a.ImportTheme([]byte(data)); err == nil || len(a.Themes) != 0 {
			t.Errorf("非法导入 %s, err=%v, themes=%v", data, err, a.Themes)
		}
	}
}

func TestValidateThemes(t *testing.T) {
	cfg := Defaults()
	theme, _ := cfg.Appearance.AddTheme(ThemeDark)
	cfg.Appearance.Theme = theme.ID
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*Config){
		func(c *Config) { c.Appearance.Theme = "missing" },
		func(c *Config) { c.Appearance.Themes = append(c.Appearance.Themes, c.Appearance.Themes[0]) },
		func(c *Config) { c.Appearance.Themes[0].ID = "" },
		func(c *Config) { c.Appearance.Themes[0].Base = ThemeSystem },
		func(c *Config) { c.Appearance.Themes[0].Name = " " },
		func(c *Config) { c.Appearance.Themes[0].Colors = map[string]string{"text": "red"} },
		func(c *Config) { c.Appearance.Themes[0].Colors = map[string]string{"future": "#123456"} },
		func(c *Config) { c.Appearance.Themes[0].Fonts = map[string]int{"future": 12} },
		func(c *Config) { c.Appearance.Themes[0].Fonts = map[string]int{"code": 1} },
		func(c *Config) { c.Appearance.Themes[0].Fonts = map[string]int{"sidebar": 201} },
	} {
		bad := cfg
		bad.Appearance.Themes = append([]ThemeDef(nil), cfg.Appearance.Themes...)
		change(&bad)
		if err := Validate(bad); err == nil {
			t.Error("非法主题未被拒绝")
		}
	}
}

func TestBorderDividerColorKeysLoad(t *testing.T) {
	cfg := Defaults()
	cfg.Appearance.Themes = []ThemeDef{{ID: "custom", Base: ThemeLight, Name: "自定义主题", Defaults: map[string]string{"canvas": "#F5F5F3"}, Colors: map[string]string{"border": "#3d8eb3", "divider": "#123456"}}}
	cfg.Appearance.Theme = "custom"
	if err := Validate(cfg); err != nil {
		t.Fatalf("border 与 divider 应通过校验：%v", err)
	}
	warnings := repairInvalidFields(&cfg)
	colors := cfg.Appearance.Themes[0].Colors
	if colors["border"] != "#3d8eb3" || colors["divider"] != "#123456" {
		t.Fatalf("修复后颜色丢失：border=%q divider=%q", colors["border"], colors["divider"])
	}
	if len(warnings) != 0 {
		t.Fatalf("合法颜色键产生警告：%v", warnings)
	}
}

func TestRepairThemes(t *testing.T) {
	cfg := Defaults()
	cfg.Appearance.Theme = "missing"
	cfg.Appearance.Themes = []ThemeDef{
		{ID: "", Base: ThemeDark, Name: "空 ID"},
		{ID: "custom", Base: "bad", Name: " ", Colors: map[string]string{"text": "red", "future": "#123456", "accent": "system"}, Fonts: map[string]int{"sidebar": 127, "code": 100, "editor": 12, "future": 1}},
		{ID: "custom", Base: ThemeLight, Name: "重复"},
		{ID: ThemeLight, Base: ThemeDark, Colors: map[string]string{"text": "red"}},
		{ID: ThemeLight, Base: ThemeLight, Colors: map[string]string{"text": "#123456"}},
		{ID: ThemeDark, Base: "bad", Fonts: map[string]int{"editor": 16}},
	}
	warnings := repairInvalidFields(&cfg)
	if len(warnings) < 10 || cfg.Appearance.Theme != ThemeSystem || len(cfg.Appearance.Themes) != 2 {
		t.Fatalf("修复结果：%+v, warnings=%v", cfg.Appearance, warnings)
	}
	custom, _ := cfg.Appearance.ThemeByID("custom")
	if custom.Base != ThemeDark || custom.Name != locale.T("setCoreThemeUnnamed") || !reflect.DeepEqual(custom.Colors, map[string]string{"accent": "system"}) ||
		!reflect.DeepEqual(custom.Fonts, map[string]int{"sidebar": 127, "code": 24}) || len(custom.Defaults) == 0 {
		t.Fatalf("用户主题未修复：%+v", custom)
	}
	if dark, _ := cfg.Appearance.ThemeByID(ThemeDark); dark.Base != ThemeDark {
		t.Fatal("内置 base 未修复")
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	// 已有初始值但 base 仍是旧内置 ID 的自定义主题，base 也要折成亮暗。
	cfg.Appearance.Themes = []ThemeDef{{ID: "c", Name: "c", Base: ThemeColorfulDark, Defaults: map[string]string{"canvas": "#ffffff"}}}
	if warnings := repairInvalidFields(&cfg); cfg.Appearance.Themes[0].Base != ThemeDark || cfg.Appearance.Themes[0].Defaults["canvas"] != "#ffffff" {
		t.Fatalf("有初始值的旧 base 未被归一化：%+v warnings=%v", cfg.Appearance.Themes[0], warnings)
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	cfg = Defaults()
	theme, _ := cfg.Appearance.AddTheme(ThemeDark)
	cfg.Appearance.Theme = theme.ID
	if warnings := repairInvalidFields(&cfg); len(warnings) != 0 || cfg.Appearance.Theme != theme.ID {
		t.Fatalf("有效用户主题被修复：%v", warnings)
	}
}

func TestRepairLegacyThemeFillsDefaults(t *testing.T) {
	cfg := Defaults()
	cfg.Appearance.Themes = []ThemeDef{
		{ID: "legacy-colorful", Name: "旧多彩", Base: ThemeColorfulDark},
		{ID: "legacy-light", Name: "旧浅色", Base: ThemeLight, Colors: map[string]string{"canvas": "#123456"}},
	}
	warnings := repairInvalidFields(&cfg)
	colorful, _ := cfg.Appearance.ThemeByID("legacy-colorful")
	want, _ := BuiltinThemeColors(ThemeColorfulDark)
	if colorful.Base != ThemeDark || !reflect.DeepEqual(colorful.Defaults, want) {
		t.Fatalf("旧多彩主题应按原调色板补初始值：base=%s defaults=%v", colorful.Base, colorful.Defaults)
	}
	light, _ := cfg.Appearance.ThemeByID("legacy-light")
	if light.Defaults["canvas"] == "#123456" || light.Colors["canvas"] != "#123456" {
		t.Fatalf("旧覆盖项不应写进初始值：%+v", light)
	}
	if len(warnings) == 0 {
		t.Fatal("补初始值应产生警告")
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
}

func TestSetUserMessageBackgroundColor(t *testing.T) {
	cfg := Defaults()
	theme, _ := cfg.Appearance.AddTheme(ThemeDark)
	const key = "user_message_background"
	if err := cfg.Appearance.SetThemeColor(theme.ID, key, "#123456"); err != nil {
		t.Fatalf("%s 写入失败：%v", key, err)
	}
	if err := Validate(cfg); err != nil {
		t.Fatal(err)
	}
	stored, _ := cfg.Appearance.ThemeByID(theme.ID)
	if stored.Colors[key] != "#123456" {
		t.Fatalf("%s 未保存：%v", key, stored.Colors)
	}
}
