package mcodeui

import (
	"image/color"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
)

func builtinPalette(id string) themePalette {
	colors, _ := config.BuiltinThemeColors(id)
	p := paletteFromColors(colors)
	derivePalette(&p)
	return p
}

// customTheme 构造一个自定义主题：base 只表示亮暗，缺省颜色来自对应内置调色板的初始值。
func customTheme(base string, colors map[string]string, fonts map[string]int) config.ThemeDef {
	return config.ThemeDef{ID: "custom", Name: "custom", Base: base, Defaults: mustBuiltinColors(base), Colors: colors, Fonts: fonts}
}

func mustBuiltinColors(id string) map[string]string {
	colors, ok := config.BuiltinThemeColors(id)
	if !ok {
		panic("missing builtin theme " + id)
	}
	return colors
}

func TestSurfaceAndAccentTokens(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	for _, dark := range []bool{false, true} {
		var colors [5]style.Color
		var accent, hover, pressed, subtle, onAccent, hairline style.Color
		tester := ui.NewTesterWith(func() {
			ui.Effect(func() {
				colors = [5]style.Color{ThemeSurfaceCanvas(), ThemeSurfaceMain(), ThemeSurfaceCard(), ThemeSurfaceRaised(), ThemeSurfacePopover()}
				accent, hover, pressed = ThemeAccent(), ThemeAccentHover(), ThemeAccentPressed()
				subtle, onAccent, hairline = ThemeAccentSubtle(), ThemeOnAccent(), ThemeHairline()
			})
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true}})
		tester.Frame()
		want := [5]style.Color{style.Hex("#F5F5F3"), style.Hex("#FAFAF9"), style.Hex("#FFFFFF"), style.Hex("#FFFFFF"), style.Hex("#FFFFFF")}
		text := ColorTextPrimaryLight
		if dark {
			want = [5]style.Color{style.Hex("#141414"), style.Hex("#1C1C1C"), style.Hex("#1F1F1F"), style.Hex("#242424"), style.Hex("#2B2B2B")}
			text = ColorTextPrimaryDark
		}
		if colors != want {
			t.Errorf("dark=%v: surfaces=%v, want %v", dark, colors, want)
		}
		if colors[0] == colors[1] || colors[0] == colors[2] || colors[1] == colors[2] {
			t.Errorf("dark=%v: 窗口、主区和卡片颜色应两两不同", dark)
		}
		if hover != accent.Mix(text, 0.10) || pressed != accent.Mix(text, 0.18) || subtle != accent.Alpha(0.12) || onAccent != style.Hex("#FFFFFF") {
			t.Errorf("dark=%v: accent 派生色不匹配", dark)
		}
		if hairline.A != style.RGBA(0, 0, 0, 0.10).A {
			t.Errorf("dark=%v: hairline=%v", dark, hairline)
		}
	}
}

func TestIdentityAndLegacyColors(t *testing.T) {
	if ThemeIdentity("aria") != ThemeIdentity("aria") || ThemeIdentity("").A == 0 {
		t.Fatal("身份色应稳定且空 key 应返回有效颜色")
	}
	for _, dark := range []bool{false, true} {
		var ok bool
		tester := ui.NewTester(func() {
			ok = ui.Untrack(func() bool {
				return ThemeWindowBg() == ThemeSurfaceCanvas() && ThemeSidebarBg() == ThemeSurfaceCanvas() && ThemeSurface() == ThemeSurfaceCard()
			})
		}, 100, 100)
		tester.SetPreferences(ui.Preferences{ReduceMotion: true})
		tester.SetDark(dark)
		tester.Frame()
		if !ok {
			t.Errorf("dark=%v: 旧表面颜色别名不匹配", dark)
		}
	}
}

func TestNativeTheme(t *testing.T) {
	for _, base := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		base.FontSize = 15.6
		var colors ui.Theme
		tester := ui.NewTester(func() {
			colors = ui.Untrack(nativeThemeColors)
		}, 100, 100)
		tester.SetPreferences(ui.Preferences{ReduceMotion: true})
		tester.SetDark(base.Dark)
		tester.Frame()
		got := nativeTheme(*base, colors, false)
		if got.Accent != colors.Accent || got.AccentHover == base.AccentHover {
			t.Errorf("dark=%v: 强调色或悬停色不正确", base.Dark)
		}
		if got.Background != colors.Background || got.Surface != colors.Surface || got.Selection != colors.Selection ||
			got.Radius != RadiusSM || got.Spacing != Space1 || got.FontSize != base.FontSize {
			t.Errorf("dark=%v: 主题映射或文字缩放不正确", base.Dark)
		}
		if got.MenuHighlight.A != 255 || got.MenuHighlight == got.Accent || got.MenuHighlight == got.Background || got.MenuHighlightText != colors.Text {
			t.Errorf("dark=%v: 菜单高亮应为不透明的中性色，得到 %+v / %+v", base.Dark, got.MenuHighlight, got.MenuHighlightText)
		}
		if nativeTheme(*base, colors, true).Focus.A != 255 {
			t.Errorf("dark=%v: 高对比度焦点应不透明", base.Dark)
		}
	}
}

// TestCodeFontFamilyFallback 验证代码字体在未配置或为默认值时回退至系统等宽字体 monospace，配置后保留指定字体。
func TestCodeFontFamilyFallback(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		expected string
	}{
		{name: "empty string fallback", input: "", expected: "monospace"},
		{name: "spaces only fallback", input: "   ", expected: "monospace"},
		{name: "system default fallback", input: "系统默认", expected: "monospace"},
		{name: "sf mono preset", input: "SF Mono", expected: "SF Mono"},
		{name: "menlo preset", input: "Menlo", expected: "Menlo"},
		{name: "jetbrains mono preset", input: "JetBrains Mono", expected: "JetBrains Mono"},
		{name: "custom font", input: "Fira Code", expected: "Fira Code"},
		{name: "custom font with whitespace", input: "  Cascadia Code  ", expected: "Cascadia Code"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.AppearanceConfig{CodeFont: tc.input}
			got := codeFontFamily(cfg)
			if got != tc.expected {
				t.Errorf("codeFontFamily(%q) = %q, want %q", tc.input, got, tc.expected)
			}
		})
	}
}

// TestCodeFontSizeClamp 验证代码字号在非法值或边界外的正确钳位逻辑。
func TestCodeFontSizeClamp(t *testing.T) {
	resetRuntimeTheme(t)
	tests := []struct {
		name     string
		input    int
		expected float32
	}{
		{name: "zero default", input: 0, expected: float32(config.DefaultCodeFontSize)},
		{name: "negative default", input: -10, expected: float32(config.DefaultCodeFontSize)},
		{name: "below min clamped to 10", input: 5, expected: float32(config.MinCodeFontSize)},
		{name: "nine clamped to 10", input: 9, expected: float32(config.MinCodeFontSize)},
		{name: "exact min 10", input: 10, expected: 10},
		{name: "normal size 14", input: 14, expected: 14},
		{name: "exact max 24", input: 24, expected: 24},
		{name: "above max clamped to 24", input: 25, expected: float32(config.MaxCodeFontSize)},
		{name: "large number clamped to 24", input: 100, expected: float32(config.MaxCodeFontSize)},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, nil, map[string]int{"code": tc.input})}}
			setActiveTheme(cfg)
			got := codeFontSize()
			if got != tc.expected {
				t.Errorf("codeFontSize(%d) = %v, want %v", tc.input, got, tc.expected)
			}
		})
	}
}

func resetThemeGlobals() {
	themeHost.Store(nil)
	activeThemeNow.Store(defaultResolvedTheme)
	appReduceMotionNow.Store(false)
	themeDark.Store(false)
}

func resetRuntimeTheme(t *testing.T) {
	t.Helper()
	resetThemeGlobals()
	t.Cleanup(resetThemeGlobals)
}

func TestAppearanceResetWhileFrameRuns(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeDark, ReduceMotion: true})
	trigger := ui.NewSignal(false)
	started := make(chan struct{})
	finished := make(chan struct{})
	var c *ui.Context
	tester := ui.NewTester(func() {
		c = ui.Current()
		applyAppTheme()
		ui.Watch(trigger.Get, func(run, _ bool) {
			if run {
				close(started)
				for range 256 {
					_ = activeTheme()
					_ = reduceMotion()
				}
				<-finished
			}
		})
	}, 100, 100)
	before := activeThemeSig.Peek()
	if before == nil || !before.fixedDark || !appReduceMotion.Peek() {
		t.Fatal("首次挂载应发布已保存的外观")
	}

	go func() {
		<-started
		resetThemeGlobals()
		close(finished)
	}()
	c.Post(func() { trigger.Set(true) })
	tester.Frame()
	if activeThemePeek().fixed != nil || reduceMotionPeek() {
		t.Fatal("重置应恢复默认外观快照")
	}
	if activeThemeSig.Peek() != before || !appReduceMotion.Peek() {
		t.Fatal("重置不应写入正在使用的响应式图")
	}

	ui.NewTester(applyAppTheme, 100, 100)
	if activeThemeSig.Peek() != activeThemePeek() || appReduceMotion.Peek() {
		t.Fatal("下次挂载应发布重置后的外观")
	}
}

func TestThemeRuntimeDefaultPalette(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	getters := []func() style.Color{
		ThemeSurfaceCanvas, ThemeSurfaceMain, ThemeSurfaceCard, ThemeSurfaceRaised, ThemeSurfacePopover,
		ThemePrimaryText, ThemeSecondaryText, ThemeTertiaryText, ThemeAccent, ThemeDanger, ThemeWarning,
		ThemeSuccess, ThemeCaution, ThemePlan, ThemeBorder, ThemeDivider,
	}
	for _, dark := range []bool{false, true} {
		want := []style.Color{
			style.Hex("#F5F5F3"), style.Hex("#FAFAF9"), style.Hex("#FFFFFF"), style.Hex("#FFFFFF"), style.Hex("#FFFFFF"),
			style.RGBA(0, 0, 0, 0.85), style.RGBA(0, 0, 0, 0.60), style.RGBA(0, 0, 0, 0.58), style.Hex("#0062CC"), style.Hex("#C82333"), style.Hex("#A85500"),
			style.Hex("#167936"), style.Hex("#8A6700"), style.Hex("#8A2BB8"), style.RGBA(0, 0, 0, 0.14), style.RGBA(0, 0, 0, 0.22),
		}
		if dark {
			want = []style.Color{
				style.Hex("#141414"), style.Hex("#1C1C1C"), style.Hex("#1F1F1F"), style.Hex("#242424"), style.Hex("#2B2B2B"),
				style.RGBA(255, 255, 255, 0.85), style.RGBA(255, 255, 255, 0.60), style.RGBA(255, 255, 255, 0.38), style.Hex("#0A84FF"), style.Hex("#FF453A"), style.Hex("#FF9F0A"),
				style.Hex("#30D158"), style.Hex("#E8C15A"), style.Hex("#BF5AF2"), style.RGBA(255, 255, 255, 0.14), style.RGBA(255, 255, 255, 0.22),
			}
		}
		var got []style.Color
		tt := ui.NewTesterWith(func() {
			got = ui.Untrack(func() []style.Color {
				out := make([]style.Color, 0, len(getters))
				for _, get := range getters {
					out = append(out, get())
				}
				return out
			})
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true})
		storeReduceMotion(true)
		tt.Frame()
		for i, color := range got {
			if color != want[i] {
				t.Errorf("dark=%v key=%s: got %v, want %v", dark, config.ThemeColorKeys[i], color, want[i])
			}
		}
	}
}

func TestColorfulBuiltinThemePalette(t *testing.T) {
	light := resolvePalette(config.AppearanceConfig{}, config.ThemeColorfulLight)
	if light.Text != style.Hex("#4D5666D8") {
		t.Fatalf("多彩浅色主文字 = %v，期望 #4D5666D8", light.Text)
	}
	if light.Accent != style.Hex("#0062CC") {
		t.Fatalf("多彩浅色强调色 = %v，期望 #0062CC", light.Accent)
	}
	dark := resolvePalette(config.AppearanceConfig{}, config.ThemeColorfulDark)
	if dark.Accent != style.Hex("#e9c1ff") {
		t.Fatalf("多彩深色强调色 = %v，期望 #e9c1ff", dark.Accent)
	}
	cfg := config.AppearanceConfig{Themes: []config.ThemeDef{{ID: config.ThemeColorfulLight, Base: config.ThemeLight, Colors: map[string]string{"accent": "#123456"}}}}
	overridden := resolvePalette(cfg, config.ThemeColorfulLight)
	if overridden.Accent != style.Hex("#123456") {
		t.Fatalf("用户覆盖多彩浅色强调色未生效: %v", overridden.Accent)
	}
}

func TestBuiltinThemePalettes(t *testing.T) {
	ids := []string{config.ThemeLight, config.ThemeDark, config.ThemeColorfulLight, config.ThemeColorfulDark}
	palettes := make([]themePalette, len(ids))
	for i, id := range ids {
		palettes[i] = resolvePalette(config.AppearanceConfig{}, id)
	}
	// 多彩主题继承同族 base 的表面色，因此只比较各自独特的主体色；浅色族与深色族之间才比表面色。
	for i := range palettes {
		if palettes[i].Canvas.A == 0 || palettes[i].Main.A == 0 || palettes[i].Card.A == 0 || palettes[i].Popover.A == 0 {
			t.Fatalf("内置主题 %s 表面色不透明: canvas=%v main=%v card=%v popover=%v", ids[i], palettes[i].Canvas, palettes[i].Main, palettes[i].Card, palettes[i].Popover)
		}
	}
	if palettes[2].Canvas != palettes[0].Canvas {
		t.Fatalf("多彩浅色 Canvas 未继承浅色: colorful=%v light=%v", palettes[2].Canvas, palettes[0].Canvas)
	}
	if palettes[3].Text != palettes[1].Text {
		t.Fatalf("多彩深色 Text 未继承深色: colorful=%v dark=%v", palettes[3].Text, palettes[1].Text)
	}
	luminance := func(c style.Color) float64 {
		return 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
	}
	if luminance(palettes[0].Canvas) <= luminance(palettes[1].Canvas) {
		t.Fatalf("浅色 Canvas 应比深色更亮: light=%v dark=%v", palettes[0].Canvas, palettes[1].Canvas)
	}
}

func TestBuiltinThemeSwitchingIsFixed(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeColorfulDark})
	want := resolvePalette(config.AppearanceConfig{}, config.ThemeColorfulDark)
	var got themePalette
	tt := ui.NewTester(func() { got = ui.Untrack(paletteOf) }, 100, 100)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		tt.Frame()
		if got != want {
			t.Fatalf("多彩深色固定主题受系统外观影响，dark=%v", dark)
		}
	}
}

func TestThemeRuntimeOverridesAndFixed(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	cfg := config.AppearanceConfig{Theme: config.ThemeSystem, Themes: []config.ThemeDef{
		{ID: config.ThemeLight, Base: config.ThemeLight, Colors: map[string]string{"accent": "#123456"}},
		customTheme(config.ThemeLight, map[string]string{"text": "#345678AA"}, map[string]int{"conversation": 150}),
	}}
	setActiveTheme(cfg)
	storeReduceMotion(true)
	var accent, text, canvas style.Color
	tt := ui.NewTesterWith(func() {
		ui.Effect(func() {
			accent, text, canvas = ThemeAccent(), ThemePrimaryText(), ThemeSurfaceCanvas()
		})
	}, 100, 100, ui.TesterOptions{Dark: false, ReduceMotion: true})
	storeReduceMotion(true)
	tt.Frame()
	if accent != style.Hex("#123456") {
		t.Fatalf("浅色覆盖未生效: %v", accent)
	}
	ttDark := ui.NewTesterWith(func() {
		accent = ui.Untrack(ThemeAccent)
	}, 100, 100, ui.TesterOptions{Dark: true, ReduceMotion: true})
	ttDark.Frame()
	if accent != builtinPalette(config.ThemeDark).Accent {
		t.Fatalf("浅色覆盖影响了深色: %v", accent)
	}
	cfg.Theme = "custom"
	setActiveTheme(cfg)
	storeReduceMotion(true)
	for _, dark := range []bool{false, true} {
		ttCustom := ui.NewTesterWith(func() {
			ui.Effect(func() {
				accent, text, canvas = ThemeAccent(), ThemePrimaryText(), ThemeSurfaceCanvas()
			})
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true})
		ttCustom.Frame()
		if text != style.Hex("#345678AA") || canvas != builtinPalette(config.ThemeLight).Canvas || accent != builtinPalette(config.ThemeLight).Accent {
			t.Fatalf("固定主题应只叠加基底默认值，dark=%v text=%v canvas=%v accent=%v", dark, text, canvas, accent)
		}
		themeDark.Store(dark)
		if chatFont(10) != 15 {
			t.Fatalf("固定主题字号受系统明暗影响")
		}
	}
	// 发布后不保留配置里的可变 map。
	cfg.Themes[1].Colors["text"] = "#FFFFFF"
	cfg.Themes[1].Fonts["conversation"] = 100
	tt.Frame()
	if text != style.Hex("#345678AA") || chatFont(10) != 15 {
		t.Fatal("主题快照被配置后续修改影响")
	}
}

func TestThemeRuntimeSystemAccentAndInvalidColors(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	for _, base := range []string{config.ThemeLight, config.ThemeDark} {
		setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(base, map[string]string{
			"accent": config.ThemeAccentSystem, "canvas": "#oops", "text": "#12345", "divider": "#GGGGGG",
		}, nil)}})
		var accent, canvas, text, border style.Color
		system := style.Hex("#ABCDEF80")
		storeReduceMotion(true)
		tt := ui.NewTesterWith(func() {
			accent, canvas, text, border = ui.Untrack(ThemeAccent), ui.Untrack(ThemeSurfaceCanvas), ui.Untrack(ThemePrimaryText), ui.Untrack(ThemeBorder)
		}, 100, 100, ui.TesterOptions{ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true, Accent: system}})
		tt.Frame()
		if accent != system {
			t.Fatalf("系统强调色未使用: %v", accent)
		}
		ttPlain := ui.NewTesterWith(func() {
			accent, canvas, text, border = ui.Untrack(ThemeAccent), ui.Untrack(ThemeSurfaceCanvas), ui.Untrack(ThemePrimaryText), ui.Untrack(ThemeBorder)
		}, 100, 100, ui.TesterOptions{ReduceMotion: true})
		ttPlain.Frame()
		p := builtinPalette(base)
		if accent != p.Accent || canvas != p.Canvas || text != p.Text || border != p.Border {
			t.Fatalf("非法颜色或空系统强调色未回退 %s", base)
		}
	}
	for _, value := range []string{"", "system", "123456", "#123", "#1234567", "#GGGGGG", "#+12345", "#12_345", "#123456789", " #123456"} {
		if _, ok := parseThemeColor(value); ok {
			t.Errorf("非法颜色被接受: %q", value)
		}
	}
	for _, value := range []string{"#123456", "#abcdef", "#12345678", "#00000000"} {
		color, ok := parseThemeColor(value)
		if !ok || color != style.Hex(value) {
			t.Errorf("颜色解析失败: %q %v %v", value, color, ok)
		}
	}
}

func TestThemeRuntimeRegionalFonts(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Themes: []config.ThemeDef{
		{ID: config.ThemeLight, Base: config.ThemeLight, Fonts: map[string]int{"sidebar": 130}},
		{ID: config.ThemeDark, Base: config.ThemeDark, Fonts: map[string]int{"conversation": 150, "interface": 115, "code": 16, "terminal": 17, "editor": 18}},
	}})
	themeDark.Store(false)
	if sidebarFont(10) != 13 || sidebarScaleFactor() != 1.3 || chatFont(10) != 10 || uiFont(10) != 10 || scaledFont(10) != 10 {
		t.Fatal("侧栏字号影响了其他区域")
	}
	tt := ui.NewTester(func() { applyAppTheme() }, 100, 100)
	tt.SetDark(true)
	tt.Frame()
	if !themeDark.Load() || sidebarFont(10) != 10 || chatFont(10) != 15 || uiFont(10) != 11.5 || codeFontSize() != 16 || terminalFontSize() != 17 || editorFontSize() != 18 {
		t.Fatal("明暗主题区域字号未切换")
	}
	tt.SetDark(false)
	tt.Frame()
	if themeDark.Load() || sidebarFont(10) != 13 || chatFont(10) != 10 {
		t.Fatal("浅色主题区域字号未恢复")
	}
}

func TestThemeRuntimeMarkdownRefresh(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	chat := newChatState(nil)
	tt := ui.NewTesterWith(func() {
		applyAppTheme()
		ui.Effect(func() { ensureChatMarkdown(chat) })
	}, 600, 400, ui.TesterOptions{ReduceMotion: true})
	storeReduceMotion(true)
	tt.Frame()
	for _, key := range []string{"accent", "card", "divider", "text_secondary"} {
		oldChat := chat.mdOpts.Theme
		setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{key: "#123456"}, nil)}})
		storeReduceMotion(true)
		tt.Frame()
		if chat.mdOpts.Theme == oldChat || chat.mdStaticOpts.Theme != chat.mdOpts.Theme {
			t.Fatalf("%s 变化后 Markdown 缓存未重建", key)
		}
		tt.Frame()
		if markdown := chat.mdOpts.Theme; markdown == nil {
			t.Fatal("Markdown 主题为空")
		}
	}
	oldChat := chat.mdOpts.Theme
	tt.Frame()
	if chat.mdOpts.Theme != oldChat {
		t.Fatal("颜色不变时不应重建 Markdown 主题")
	}
}

func TestThemeRuntimeConcurrentSnapshot(t *testing.T) {
	resetRuntimeTheme(t)
	host := ui.NewTester(func() { applyAppTheme() }, 100, 100)
	cfg := config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{"accent": "#123456"}, map[string]int{"sidebar": 130})}}
	setActiveTheme(cfg)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 200 {
				setActiveTheme(cfg)
				snapshot := activeThemePeek()
				if snapshot.fixed == nil || snapshot.fixedFonts == nil || snapshot.fixed.Accent != style.Hex("#123456") || snapshot.fixedFonts.sidebar != 130 {
					t.Error("读到了不完整主题快照")
					return
				}
				if getTerminalFontSize(nil) != config.DefaultTerminalFontSize {
					t.Error("后台未读到主题快照中的终端字号")
					return
				}
			}
		}()
	}
	host.Frame()
	wg.Wait()
	host.Frame()
}

func TestThemeRuntimeExternalConfigRefresh(t *testing.T) {
	resetRuntimeTheme(t)
	dir := settingsTestDir(t)
	st := NewSettingsState(dir, nil, nil)
	cfg := config.Defaults()
	cfg.Appearance.Theme = "custom"
	cfg.Appearance.Themes = []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{"accent": "#123456"}, map[string]int{"sidebar": 130})}
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	st.handleConfigChanged()
	snapshot := activeThemePeek()
	if snapshot.fixed == nil || snapshot.fixed.Accent != style.Hex("#123456") || sidebarFont(10) != 13 {
		t.Fatal("外部配置修改未发布到主题运行时")
	}
	cfg.Appearance.Theme = config.ThemeSystem
	cfg.Appearance.Themes = nil
	if err := config.Save(dir, cfg); err != nil {
		t.Fatal(err)
	}
	st.handleConfigChanged()
	if activeThemePeek().fixed != nil || sidebarFont(10) != 10 {
		t.Fatal("外部配置切回系统主题未恢复默认")
	}
}

func TestThemeRuntimeDerivedColors(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{"text": "#12345640"}, nil)}})
	var overlay, hover, selected style.Color
	tt := ui.NewTester(func() {
		overlay = ui.Untrack(func() style.Color { return ThemeOverlay(0.25) })
		hover = ui.Untrack(ThemeHover)
		selected = ui.Untrack(ThemeSelected)
	}, 100, 100)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	if overlay != style.RGBA(0x12, 0x34, 0x56, 0.25) {
		t.Errorf("遮罩未采用主文字 RGB: %v", overlay)
	}
	if hover != style.RGBA(0x12, 0x34, 0x56, 0.08) {
		t.Errorf("悬停色未采用主文字 RGB: %v", hover)
	}
	if selected != style.RGBA(0x12, 0x34, 0x56, 0.12) {
		t.Errorf("选中色未采用主文字 RGB: %v", selected)
	}
}

func TestThemeCodeLinkFollowsSystemAccent(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)

	system := style.Hex("#ABCDEF80")
	cfg := config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{{
		ID: "custom", Base: config.ThemeDark, Colors: map[string]string{"accent": config.ThemeAccentSystem},
	}}}
	setActiveTheme(cfg)
	var gotLink, gotMDLink style.Color
	tt := ui.NewTesterWith(func() {
		// 只绑定发布队列，保留 Tester 的原生主题和系统强调色。
		themeHost.Store(ui.Current())
		ui.Effect(func() {
			gotLink = ThemeCodeLink()
			gotMDLink = buildMarkdownTheme(13, "", 12).Link
		})
	}, 100, 100, ui.TesterOptions{ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true, Accent: system}})
	storeReduceMotion(true)
	tt.Frame()
	if gotLink != system || gotMDLink != system {
		t.Fatalf("系统强调色下链接色未跟随系统: link=%v md=%v want=%v", gotLink, gotMDLink, system)
	}
	if gotBase := themeColorBases(resolvePalette(cfg, "custom"))["code_link"]; gotBase != builtinPalette(config.ThemeDark).Accent {
		t.Fatalf("系统强调色下设置页链接基准色 = %v，期望 %v", gotBase, builtinPalette(config.ThemeDark).Accent)
	}

	override := style.Hex("#112233")
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{{
		ID: "custom", Base: config.ThemeDark, Colors: map[string]string{
			"accent": config.ThemeAccentSystem, "code_link": "#112233",
		},
	}}})
	storeReduceMotion(true)
	tt.Frame()
	if gotLink != override || gotMDLink != override {
		t.Fatalf("显式覆盖 code_link 未生效: link=%v md=%v want=%v", gotLink, gotMDLink, override)
	}

	staticAccent := style.Hex("#445566")
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{{
		ID: "custom", Base: config.ThemeDark, Colors: map[string]string{"accent": "#445566"},
	}}})
	storeReduceMotion(true)
	tt.Frame()
	if gotLink != staticAccent || gotMDLink != staticAccent {
		t.Fatalf("非系统强调色未设 code_link 时应等于主题强调色: link=%v md=%v want=%v", gotLink, gotMDLink, staticAccent)
	}
}

func TestThemeRuntimeCodeColors(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	for _, dark := range []bool{false, true} {
		setActiveTheme(config.AppearanceConfig{})
		base := builtinPalette(config.ThemeLight)
		if dark {
			base = builtinPalette(config.ThemeDark)
		}
		mdTheme := (*markdown.Theme)(nil)
		tt := ui.NewTesterWith(func() {
			ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true})
		storeReduceMotion(true)
		tt.Frame()
		if mdTheme.Text != base.Text || mdTheme.Code != base.Text || mdTheme.CodeBackground != base.Text.Alpha(0.07) {
			t.Fatalf("dark=%v 默认代码色应跟随主文字: text=%v code=%v bg=%v", dark, mdTheme.Text, mdTheme.Code, mdTheme.CodeBackground)
		}
	}
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"code_text": "#123456", "code_background": "#ABCDEF80",
	}, nil)}})
	storeReduceMotion(true)
	mdTheme := (*markdown.Theme)(nil)
	tt := ui.NewTesterWith(func() {
		ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
	}, 100, 100, ui.TesterOptions{ReduceMotion: true})
	storeReduceMotion(true)
	tt.Frame()
	if mdTheme.Code != style.Hex("#123456") || mdTheme.CodeBackground != style.Hex("#ABCDEF80") {
		t.Fatalf("代码覆盖色未生效: code=%v bg=%v", mdTheme.Code, mdTheme.CodeBackground)
	}
	if mdTheme.Text != builtinPalette(config.ThemeLight).Text {
		t.Fatalf("代码覆盖不应改动主文字: %v", mdTheme.Text)
	}

	// 路由联动：值变的是调色板终值，而不是经过主题过渡的当前色。只设 text 时
	// 代码色必须仍跟随它，否则换主题时行内代码会与正文不同步。
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"text": "#654321",
	}, nil)}})
	storeReduceMotion(true)
	textOnlyTheme := (*markdown.Theme)(nil)
	ui.NewTester(func() {
		ui.Effect(func() { textOnlyTheme = buildMarkdownTheme(13, "", 12) })
	}, 100, 100).Frame()
	if textOnlyTheme.Text != style.Hex("#654321") || textOnlyTheme.Code != style.Hex("#654321") || textOnlyTheme.CodeBackground != style.Hex("#654321").Alpha(0.07) {
		t.Fatalf("只覆盖 text 时代码色应跟随: text=%v code=%v bg=%v", textOnlyTheme.Text, textOnlyTheme.Code, textOnlyTheme.CodeBackground)
	}

	chat := newChatState(nil)
	setActiveTheme(config.AppearanceConfig{})
	storeReduceMotion(true)
	chatTT := ui.NewTesterWith(func() {
		applyAppTheme()
		ui.Effect(func() { ensureChatMarkdown(chat) })
	}, 600, 400, ui.TesterOptions{ReduceMotion: true})
	chatTT.Frame()
	for _, key := range []string{"code_text", "code_background"} {
		oldChat := chat.mdOpts.Theme
		setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{key: "#123456"}, nil)}})
		storeReduceMotion(true)
		chatTT.Frame()
		if chat.mdOpts.Theme == oldChat {
			t.Fatalf("%s 变化后 Markdown 缓存未重建", key)
		}
		// 只覆盖其中一个键时，另一项仍取默认（跟随主文字），不应跟着变成覆盖值。
		defaultText := builtinPalette(config.ThemeDark).Text
		wantCode, wantBG := defaultText, defaultText.Alpha(0.07)
		if key == "code_text" {
			wantCode = style.Hex("#123456")
		} else {
			wantBG = style.Hex("#123456")
		}
		if chat.mdOpts.Theme.Code != wantCode || chat.mdOpts.Theme.CodeBackground != wantBG {
			t.Fatalf("%s 覆盖未进入 Markdown 主题: %v/%v", key, chat.mdOpts.Theme.Code, chat.mdOpts.Theme.CodeBackground)
		}
	}
}

func TestChatMarkdownThemeStableWhileThemeAnimates(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, false)
	chat := newChatState(nil)
	chatTT := ui.NewTester(func() {
		applyAppTheme()
		ui.Effect(func() { ensureChatMarkdown(chat) })
	}, 600, 400)
	chatTT.SetPreferences(ui.Preferences{})
	chatTT.Frame()
	if chat.mdOpts.Theme == nil {
		t.Fatal("Markdown 主题未初始化")
	}

	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"code_text": "#123456", "code_background": "#ABCDEF",
	}, nil)}})
	storeReduceMotion(false)
	chatTT.Frame() // 切主题后允许重建一次
	stable := chat.mdOpts.Theme
	for frame := 1; frame <= 30; frame++ {
		chatTT.Advance(10 * time.Millisecond)
		chatTT.Frame()
		if chat.mdOpts.Theme != stable {
			t.Fatalf("第 %d 帧 Markdown 主题被重建（主题动画中缓存不得逐帧变化）", frame)
		}
	}

	if chat.mdOpts.Theme.Code != style.Hex("#123456") || chat.mdOpts.Theme.CodeBackground != style.Hex("#ABCDEF") {
		t.Fatalf("代码色应为覆盖终值: code=%v bg=%v", chat.mdOpts.Theme.Code, chat.mdOpts.Theme.CodeBackground)
	}
}

func TestThemeScrollbarStyleHoverActive(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	for _, base := range []*ui.Theme{ui.LightTheme(), ui.DarkTheme()} {
		var colors ui.Theme
		tester := ui.NewTesterWith(func() {
			colors = ui.Untrack(nativeThemeColors)
		}, 100, 100, ui.TesterOptions{Dark: base.Dark, ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true}})
		tester.Frame()
		s := nativeTheme(*base, colors, false).ScrollbarStyle
		if s.Thumb != colors.Scrollbar {
			t.Errorf("dark=%v: Thumb=%v, want %v", base.Dark, s.Thumb, colors.Scrollbar)
		}
		if s.Hover.A <= s.Thumb.A || s.Active.A <= s.Thumb.A {
			t.Errorf("dark=%v: Hover(%d) 和 Active(%d) 的 alpha 应大于 Thumb(%d)", base.Dark, s.Hover.A, s.Active.A, s.Thumb.A)
		}
		if s.Active.A < s.Hover.A {
			t.Errorf("dark=%v: Active(%d) 的 alpha 不应小于 Hover(%d)", base.Dark, s.Active.A, s.Hover.A)
		}
		if s.Hover.R != s.Thumb.R || s.Hover.G != s.Thumb.G || s.Hover.B != s.Thumb.B ||
			s.Active.R != s.Thumb.R || s.Active.G != s.Thumb.G || s.Active.B != s.Thumb.B {
			t.Errorf("dark=%v: Hover(%v) 或 Active(%v) 的 RGB 与 Thumb(%v) 不一致", base.Dark, s.Hover, s.Active, s.Thumb)
		}
		if s.TrackWidth != 0 || s.ThumbWidth != 0 || s.Radius != 0 || s.MinLength != 0 || s.Square || s.Flush || s.Track != (style.Color{}) {
			t.Errorf("dark=%v: ScrollbarStyle 其余字段应保持零值: %+v", base.Dark, s)
		}
	}
}

// 默认配置下 Markdown 各角色跟随基色：标题与粗体取主文字，次要标记取次要文字，链接取 accent。
func TestMarkdownRoleColors(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{})
	for _, dark := range []bool{false, true} {
		base := builtinPalette(config.ThemeLight)
		if dark {
			base = builtinPalette(config.ThemeDark)
		}
		storeReduceMotion(true)
		mdTheme := (*markdown.Theme)(nil)
		tt := ui.NewTesterWith(func() {
			ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true})
		tt.Frame()
		if mdTheme.Text != base.Text || mdTheme.Strong != base.Text || mdTheme.Muted != base.TextSecondary || mdTheme.Link != base.Accent {
			t.Fatalf("dark=%v 角色默认色不对: text=%v strong=%v muted=%v link=%v", dark, mdTheme.Text, mdTheme.Strong, mdTheme.Muted, mdTheme.Link)
		}
		for i, h := range mdTheme.Headings {
			if h.Color != base.Text {
				t.Fatalf("dark=%v H%d 标题色应为 %v，实际 %v", dark, i+1, base.Text, h.Color)
			}
		}
	}
}

// 只覆盖 text 时标题与粗体跟随，次要标记与链接保持各自的默认来源。
func TestMarkdownRoleColorOverridesFollowBase(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"text": "#654321",
	}, nil)}})
	storeReduceMotion(true)
	mdTheme := (*markdown.Theme)(nil)
	tt := ui.NewTesterWith(func() {
		ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
	}, 100, 100, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()
	light := builtinPalette(config.ThemeLight)
	if mdTheme.Text != style.Hex("#654321") || mdTheme.Strong != style.Hex("#654321") {
		t.Fatalf("只覆盖 text 时标题与粗体应跟随: text=%v strong=%v", mdTheme.Text, mdTheme.Strong)
	}
	for i, h := range mdTheme.Headings {
		if h.Color != style.Hex("#654321") {
			t.Fatalf("H%d 标题色应跟随 text: %v", i+1, h.Color)
		}
	}
	if mdTheme.Muted != light.TextSecondary || mdTheme.Link != light.Accent {
		t.Fatalf("次要标记与链接不应跟随 text: muted=%v link=%v", mdTheme.Muted, mdTheme.Link)
	}

	// 角色覆盖各自生效且互不影响。
	chat := newChatState(nil)
	setActiveTheme(config.AppearanceConfig{})
	storeReduceMotion(true)
	chatTT := ui.NewTesterWith(func() {
		applyAppTheme()
		ui.Effect(func() { ensureChatMarkdown(chat) })
	}, 600, 400, ui.TesterOptions{ReduceMotion: true})
	chatTT.Frame()
	for _, key := range []string{"code_heading", "code_muted", "code_link", "code_strong"} {
		prev := chat.mdOpts.Theme
		setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{key: "#123456"}, nil)}})
		storeReduceMotion(true)
		chatTT.Frame()
		cur := chat.mdOpts.Theme
		if cur == prev {
			t.Fatalf("%s 变化后 Markdown 缓存未重建", key)
		}
		base := builtinPalette(config.ThemeDark)
		wantHeading, wantMuted, wantLink, wantStrong := base.Text, base.TextSecondary, base.Accent, base.Text
		switch key {
		case "code_heading":
			wantHeading = style.Hex("#123456")
		case "code_muted":
			wantMuted = style.Hex("#123456")
		case "code_link":
			wantLink = style.Hex("#123456")
		case "code_strong":
			wantStrong = style.Hex("#123456")
		}
		for i, h := range cur.Headings {
			if h.Color != wantHeading {
				t.Fatalf("%s: H%d 应为 %v，实际 %v", key, i+1, wantHeading, h.Color)
			}
		}
		if cur.Muted != wantMuted || cur.Link != wantLink || cur.Strong != wantStrong {
			t.Fatalf("%s 角色覆盖互串: muted=%v link=%v strong=%v", key, cur.Muted, cur.Link, cur.Strong)
		}
		if cur.Text != base.Text {
			t.Fatalf("%s 不应改动主文字: %v", key, cur.Text)
		}
	}
}

func TestThemeBorderDividerRestored(t *testing.T) {
	got := resolvePalette(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"border": "#FF0000", "divider": "#00FF00",
	}, nil)}}, "custom")
	if got.Border != style.Hex("#FF0000") || got.Divider != style.Hex("#00FF00") {
		t.Fatalf("border/divider 覆盖未生效：border=%v divider=%v", got.Border, got.Divider)
	}
}

// 引用块文字与左侧竖线各自可覆盖；未设时分别派生为次要文字与默认边框色。
func TestMarkdownQuoteRoleColors(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	for _, dark := range []bool{false, true} {
		base := builtinPalette(config.ThemeLight)
		if dark {
			base = builtinPalette(config.ThemeDark)
		}
		mdTheme := (*markdown.Theme)(nil)
		tt := ui.NewTesterWith(func() {
			ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
		}, 100, 100, ui.TesterOptions{Dark: dark, ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true}})
		tt.Frame()
		if mdTheme.QuoteText != base.TextSecondary || mdTheme.QuoteBar != base.Border {
			t.Fatalf("dark=%v 引用块默认色应派生为次要文字与默认边框: text=%v bar=%v", dark, mdTheme.QuoteText, mdTheme.QuoteBar)
		}
	}

	setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{
		"quote_text": "#123456", "quote_bar": "#654321",
	}, nil)}})
	storeReduceMotion(true)
	mdTheme := (*markdown.Theme)(nil)
	tt := ui.NewTesterWith(func() {
		ui.Effect(func() { mdTheme = buildMarkdownTheme(13, "", 12) })
	}, 100, 100, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()
	if mdTheme.QuoteText != style.Hex("#123456") || mdTheme.QuoteBar != style.Hex("#654321") {
		t.Fatalf("引用块覆盖色未生效: text=%v bar=%v", mdTheme.QuoteText, mdTheme.QuoteBar)
	}
	if mdTheme.Text != builtinPalette(config.ThemeLight).Text {
		t.Fatalf("引用块覆盖不应改动主文字: %v", mdTheme.Text)
	}

	// 只设其一另一项仍取默认；两项变化都必须触发 Markdown 缓存重建。
	chat := newChatState(nil)
	setActiveTheme(config.AppearanceConfig{})
	storeReduceMotion(true)
	chatTT := ui.NewTesterWith(func() {
		applyAppTheme()
		ui.Effect(func() { ensureChatMarkdown(chat) })
	}, 600, 400, ui.TesterOptions{ReduceMotion: true})
	chatTT.Frame()
	base := builtinPalette(config.ThemeDark)
	for _, key := range []string{"quote_text", "quote_bar"} {
		prev := chat.mdOpts.Theme
		setActiveTheme(config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeDark, map[string]string{key: "#123456"}, nil)}})
		storeReduceMotion(true)
		chatTT.Frame()
		cur := chat.mdOpts.Theme
		if cur == prev {
			t.Fatalf("%s 变化后 Markdown 缓存未重建", key)
		}
		wantText, wantBar := base.TextSecondary, base.Border
		if key == "quote_text" {
			wantText = style.Hex("#123456")
		} else {
			wantBar = style.Hex("#123456")
		}
		if cur.QuoteText != wantText || cur.QuoteBar != wantBar {
			t.Fatalf("%s 覆盖未进入 Markdown 主题: text=%v bar=%v", key, cur.QuoteText, cur.QuoteBar)
		}
	}
}

// 用户消息气泡底色：未设置时等于改动前的默认值（卡片色 ThemeSurfaceCard 的终值），
// 设置 user_message_background 后取该色，且不经主题过渡。
func TestUserMessageBackgroundColor(t *testing.T) {
	const key = "user_message_background"
	if !slices.Contains(config.ThemeColorKeys, key) {
		t.Fatalf("%s 未登记到 ThemeColorKeys", key)
	}
	defaultLight := style.Hex("#FFFFFF")
	defaultDark := style.Hex("#1F1F1F")
	for _, want := range []style.Color{defaultLight, defaultDark} {
		id := config.ThemeLight
		if want == defaultDark {
			id = config.ThemeDark
		}
		if got := resolvePalette(config.AppearanceConfig{}, id).UserMessageBackground; got != want {
			t.Fatalf("%s 未设置时气泡底色 = %v，期望默认值 %v", id, got, want)
		}
	}

	resetRuntimeTheme(t)
	cfg := config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{
		customTheme(config.ThemeLight, map[string]string{key: "#123456"}, nil),
	}}
	if _, ok := cfg.ThemeByID("custom"); !ok {
		t.Fatal("主题缺失")
	}
	want := style.RGBA(0x12, 0x34, 0x56, 1)
	if got := resolvePalette(cfg, "custom").UserMessageBackground; got != want {
		t.Fatalf("设置 %s 后气泡底色 = %v，期望 %v", key, got, want)
	}

	// getter 走调色板终值：关掉减少动效时也立即返回目标色，不返回过渡中间色。
	setActiveTheme(cfg)
	setAppReduceMotion(t, false)
	var got style.Color
	tt := ui.NewTester(func() {
		got = ui.Untrack(ThemeUserMessageBackground)
	}, 100, 100)
	tt.Frame()
	if got != want {
		t.Fatalf("关闭减少动效时气泡底色 = %v，期望 %v（不应走过渡）", got, want)
	}
}

func TestThemeAndFontSwitchZeroRebuildPreservesScroll(t *testing.T) {
	resetRuntimeTheme(t)
	dark := config.AppearanceConfig{Theme: config.ThemeDark}
	light := config.AppearanceConfig{Theme: config.ThemeLight}
	setActiveTheme(dark)
	darkBackground := ThemeSidebarBg()
	other := ui.NewSignal(0)
	mounted := ui.NewSignal(true)
	t.Cleanup(func() { mounted.Set(false) })
	var renders [2]int
	var windows [2]*ui.Tester
	var scrolls [2]*ui.ScrollState
	for i := range windows {
		scrolls[i] = ui.NewScrollState()
		windows[i] = ui.NewTester(func() {
			ui.Show(mounted, func() {
				applyAppTheme()
				renders[i]++
				_ = other.Get()
				ui.ScrollView().Key("zero-rebuild-scroll").
					TrackScroll(scrolls[i]).
					Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(ThemeSidebarBg)).
					Children(func() {
						ui.Column().Style(style.Width(style.Fill)).Children(func() {
							ui.Box().Key("scaled-box").Label("scaled-box").Style(style.Width(40), style.Height(uiSizeLen(20)))
							ui.Text("scaled-text").Style(style.FontSize(uiFontBind(14)), style.TextColor(style.Palette.Text))
							ui.Box().Style(style.Width(style.Fill), style.Height(400))
						})
					})
			})
		}, 100, 100)
	}
	check := func(background style.Color, count int) {
		t.Helper()
		want := color.RGBA{R: background.R, G: background.G, B: background.B, A: background.A}
		// 主题发布队列在最后挂载的窗口上。
		for i := len(windows) - 1; i >= 0; i-- {
			windows[i].Frame()
			if got := windows[i].Image().RGBAAt(2, 90); got != want {
				t.Errorf("窗口 %d 背景 = %v，期望 %v", i, got, want)
			}
			if got := renders[i]; got != count {
				t.Errorf("窗口 %d 根视图构建次数 = %d，期望 %d", i, got, count)
			}
		}
	}
	check(darkBackground, 1)
	beforeMade0, beforeMade1 := windows[0].Stats().Made, windows[1].Stats().Made
	scrolls[0].ScrollTo(0, 120)
	windows[0].Frame()

	other.Set(1)
	setActiveTheme(dark)
	check(darkBackground, 1)

	var publish sync.WaitGroup
	publish.Go(func() {
		setActiveTheme(light)
	})
	publish.Wait()
	check(builtinPalette(config.ThemeLight).Canvas, 1)
	if got := scrolls[0].Y(); got != 120 {
		t.Fatalf("切主题后滚动位置 = %v，期望保持 120", got)
	}

	setActiveTheme(config.AppearanceConfig{
		Theme: config.ThemeDark,
		Themes: []config.ThemeDef{
			{ID: config.ThemeDark, Base: config.ThemeDark, Fonts: map[string]int{"interface": 150}},
		},
	})
	check(darkBackground, 1)
	if box, ok := windows[0].Find("scaled-box"); !ok || box.H != 30 {
		t.Fatalf("调整 interface 字号缩放后 scaled-box = %+v (ok=%v)，期望高度 30", box, ok)
	}
	if after0, after1 := windows[0].Stats().Made, windows[1].Stats().Made; after0 != beforeMade0 || after1 != beforeMade1 {
		t.Fatalf("切换主题或字号缩放重建了节点：w0=%d->%d w1=%d->%d", beforeMade0, after0, beforeMade1, after1)
	}
}

func TestSystemDarkFlipZeroRebuild(t *testing.T) {
	resetRuntimeTheme(t)
	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeLight})

	var winCtx *ui.Context
	var builds int
	mounted := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		winCtx = ui.Current()
		ui.Show(mounted, func() {
			applyAppTheme()
			builds++
			ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(ThemeWindowBg))
		})
	}, 100, 100)
	t.Cleanup(func() {
		winCtx.Post(func() { mounted.Set(false) })
		tt.Frame()
	})

	checkBg := func(mode string, bg style.Color) {
		t.Helper()
		want := color.RGBA{R: bg.R, G: bg.G, B: bg.B, A: bg.A}
		if got := tt.Image().RGBAAt(50, 50); got != want {
			t.Errorf("%s: 窗口底色 = %v，期望 %v", mode, got, want)
		}
	}
	light := builtinPalette(config.ThemeLight).Canvas
	tt.Frame()
	checkBg("固定浅色", light)
	beforeMade := tt.Stats().Made

	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeSystem})
	tt.Frame()
	if winCtx.Theme().Dark {
		t.Fatal("切到跟随系统后窗口应先保持浅色")
	}
	checkBg("跟随系统（浅色）", light)

	tt.SetDark(true)
	tt.Frame()
	checkBg("跟随系统（深色）", builtinPalette(config.ThemeDark).Canvas)

	tt.SetDark(false)
	tt.Frame()
	checkBg("跟随系统（切回浅色）", light)
	if builds != 1 || tt.Stats().Made != beforeMade {
		t.Fatalf("系统明暗切换不应重建视图或节点：builds=%d made=%d->%d", builds, beforeMade, tt.Stats().Made)
	}
}

func TestSystemThemeDarkFlipUpdatesSidebarBg(t *testing.T) {
	check := func(t *testing.T, render func()) {
		t.Helper()
		resetRuntimeTheme(t)
		setActiveTheme(config.AppearanceConfig{Theme: config.ThemeLight})

		var winCtx *ui.Context
		var builds int
		mounted := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			winCtx = ui.Current()
			ui.Show(mounted, func() {
				applyAppTheme()
				builds++
				// 用对比色确保采样点取到侧栏底色。
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Hex("#FF00FF"))).Children(render)
			})
		}, 280, 600)
		t.Cleanup(func() {
			winCtx.Post(func() { mounted.Set(false) })
			tt.Frame()
		})

		checkBg := func(mode string, palette themePalette) {
			t.Helper()
			bg := palette.Canvas
			want := color.RGBA{R: bg.R, G: bg.G, B: bg.B, A: bg.A}
			// 左上角留白没有文字、控件或分隔线。
			if got := tt.Image().RGBAAt(2, 2); got != want {
				t.Errorf("%s: 侧栏底色 = %v，期望 %v", mode, got, want)
			}
		}
		light := builtinPalette(config.ThemeLight)
		tt.Frame()
		checkBg("固定浅色", light)

		setActiveTheme(config.AppearanceConfig{Theme: config.ThemeSystem})
		tt.Frame()
		if builds != 1 || winCtx.Theme().Dark {
			t.Fatalf("切到跟随系统应保持浅色且不重建视图：builds=%d dark=%v", builds, winCtx.Theme().Dark)
		}
		checkBg("跟随系统（浅色）", light)

		tt.SetDark(true)
		tt.Frame()
		checkBg("跟随系统（深色）", builtinPalette(config.ThemeDark))
		if builds != 1 {
			t.Fatalf("系统切深色不应重建根视图：builds=%d", builds)
		}
	}

	t.Run("main-sidebar", func(t *testing.T) {
		state := newChatState(NewFakeClient())
		t.Cleanup(state.close)
		check(t, func() { renderSidebar(state) })
	})
	t.Run("settings-nav", func(t *testing.T) {
		settings := NewSettingsState(settingsTestDir(t), nil, nil)
		check(t, func() { renderSettingsNav(settings) })
	})
}

func TestApplyAppThemeReactsToPreferencesAndActiveTheme(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	setActiveTheme(config.AppearanceConfig{
		Theme: config.ThemeSystem,
		Themes: []config.ThemeDef{
			{ID: config.ThemeLight, Base: config.ThemeLight, Colors: map[string]string{"accent": config.ThemeAccentSystem}},
			{ID: config.ThemeDark, Base: config.ThemeDark, Colors: map[string]string{"accent": config.ThemeAccentSystem}},
		},
	})
	var winCtx *ui.Context
	mounted := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		winCtx = ui.Current()
		ui.Show(mounted, applyAppTheme)
	}, 100, 100)
	// Tester 离开作用域后，全局主题信号仍会保留该窗口的订阅。
	t.Cleanup(func() {
		winCtx.Post(func() { mounted.Set(false) })
		tt.Frame()
	})
	tt.Frame()
	if winCtx.Theme() == nil || winCtx.Theme().Dark || winCtx.Theme().Accent != ColorAccentLight {
		t.Fatalf("初始主题不符合浅色默认: %+v", winCtx.Theme())
	}

	tt.SetPreferences(ui.Preferences{ReduceMotion: true, HighContrast: true, Accent: style.Hex("#112233")})
	tt.Frame()
	if winCtx.Theme().Accent != style.Hex("#112233") || winCtx.Theme().Focus.A != 255 {
		t.Fatalf("高对比度或系统强调色未更新: %+v", winCtx.Theme())
	}

	tt.SetDark(true)
	tt.Frame()
	if !winCtx.Theme().Dark || !themeDark.Load() || winCtx.Theme().Accent != style.Hex("#112233") {
		t.Fatalf("系统切深色后未更新主题: dark=%v themeDark=%v accent=%v", winCtx.Theme().Dark, themeDark.Load(), winCtx.Theme().Accent)
	}

	setActiveTheme(config.AppearanceConfig{
		Theme: "custom",
		Themes: []config.ThemeDef{
			{ID: "custom", Base: config.ThemeLight, Colors: map[string]string{"accent": "#445566"}},
		},
	})
	tt.Frame()
	if winCtx.Theme().Dark || themeDark.Load() || winCtx.Theme().Accent != style.Hex("#445566") {
		t.Fatalf("切换固定主题后未更新: dark=%v themeDark=%v accent=%v", winCtx.Theme().Dark, themeDark.Load(), winCtx.Theme().Accent)
	}

	setActiveTheme(config.AppearanceConfig{Theme: config.ThemeSystem})
	tt.Frame()
	tt.SetDark(true)
	tt.Frame()
	if !winCtx.Theme().Dark || !themeDark.Load() || winCtx.Theme().Accent != ColorAccentDark {
		t.Fatalf("切回跟随系统后未能响应深色外观: dark=%v themeDark=%v accent=%v", winCtx.Theme().Dark, themeDark.Load(), winCtx.Theme().Accent)
	}
	tt.SetDark(false)
	tt.Frame()
	if winCtx.Theme().Dark || themeDark.Load() || winCtx.Theme().Accent != ColorAccentLight {
		t.Fatalf("切回跟随系统后未能响应浅色外观: dark=%v themeDark=%v accent=%v", winCtx.Theme().Dark, themeDark.Load(), winCtx.Theme().Accent)
	}
}

func TestIsDarkDefaultsToLightWithoutThemeHost(t *testing.T) {
	resetRuntimeTheme(t)
	if isDark() {
		t.Fatal("themeHost 为空时 isDark() 应默认浅色")
	}
	var got style.Color
	tt := ui.NewTester(func() { got = ui.Untrack(ThemePrimaryText) }, 100, 100)
	tt.Frame()
	if got != ColorTextPrimaryLight {
		t.Fatalf("未调用 applyAppTheme 时 ThemePrimaryText() = %v，期望 %v", got, ColorTextPrimaryLight)
	}
}

func TestSetActiveThemeCoalescesQueuedPublishes(t *testing.T) {
	resetRuntimeTheme(t)
	var changes int
	var got *resolvedTheme
	host := ui.NewTester(func() {
		applyAppTheme()
		ui.Watch(activeTheme, func(cur, _ *resolvedTheme) {
			changes++
			got = cur
		})
	}, 100, 100)
	changes = 0

	cfgA := config.AppearanceConfig{Theme: "custom-a", Themes: []config.ThemeDef{{ID: "custom-a", Base: config.ThemeLight, Colors: map[string]string{"accent": "#111111"}}}}
	cfgB := config.AppearanceConfig{Theme: "custom-b", Themes: []config.ThemeDef{{ID: "custom-b", Base: config.ThemeDark, Colors: map[string]string{"accent": "#222222"}}}}
	for i := range 50 {
		if i%2 == 0 {
			setActiveTheme(cfgA)
		} else {
			setActiveTheme(cfgB)
		}
	}
	host.Frame()
	if changes == 0 || changes > 2 {
		t.Fatalf("队列合并后 activeThemeSig 变化次数 = %d，期望 1..2 次", changes)
	}
	if got != activeThemePeek() || got.fixed == nil || got.fixed.Accent != style.Hex("#222222") {
		t.Fatalf("最终主题未落到最后一次设置: got=%+v peek=%+v", got, activeThemePeek())
	}
}

func TestSetActiveThemeSkipsUnchanged(t *testing.T) {
	resetRuntimeTheme(t)
	var changes int
	host := ui.NewTester(func() {
		applyAppTheme()
		ui.Watch(activeTheme, func(_, _ *resolvedTheme) {
			changes++
		})
	}, 100, 100)

	cfg := config.AppearanceConfig{Theme: "custom", Themes: []config.ThemeDef{customTheme(config.ThemeLight, map[string]string{"accent": "#123456"}, nil)}}
	setActiveTheme(cfg)
	host.Frame()
	before := changes
	if before == 0 {
		t.Fatal("首次设置新主题应触发变化")
	}

	setActiveTheme(cfg)
	host.Frame()
	if changes != before {
		t.Fatalf("重复设置相同主题不应触发变化: before=%d after=%d", before, changes)
	}
}

func TestResolvePalettePartialDefaultsFallBackToBase(t *testing.T) {
	var a config.AppearanceConfig
	theme, err := a.ImportTheme([]byte(`{"name":"x","base":"dark","defaults":{"accent":"#112233"}}`))
	if err != nil {
		t.Fatal(err)
	}
	got := resolvePalette(a, theme.ID)
	dark := builtinPalette(config.ThemeDark)
	if got.Accent != style.Hex("#112233") || got.Canvas != dark.Canvas || got.Text != dark.Text || got.Canvas == (style.Color{}) || got.Text == (style.Color{}) {
		t.Fatalf("缺失的颜色应取 dark 调色板：canvas=%v text=%v accent=%v", got.Canvas, got.Text, got.Accent)
	}
}

func TestPublishActiveAppearanceOutsideWindowNoPanic(t *testing.T) {
	resetRuntimeTheme(t)
	previousTheme, previousMotion := activeThemeSig, appReduceMotion
	activeThemeSig = ui.NewSignal(defaultResolvedTheme)
	appReduceMotion = ui.NewSignal(false)
	t.Cleanup(func() {
		activeThemeSig, appReduceMotion = previousTheme, previousMotion
	})
	setAppReduceMotion(t, false)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	tmpDir := t.TempDir()
	tmpFile := filepath.Join(tmpDir, "changed.go")
	if err := os.WriteFile(tmpFile, []byte("package a\n"), 0o644); err != nil {
		t.Fatalf("写临时文件失败: %v", err)
	}
	quotaGroups := []trayQuotaGroupModel{{
		Title: "Claude",
		Accounts: []trayQuotaAccountModel{{
			Windows: []trayQuotaWindowModel{{ShortLabel: "5h", UsedPercent: 42}},
		}},
	}}

	tt := ui.NewTester(func() {
		applyAppTheme()
		s.bindUIContext(ui.Current())
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
			renderTurnFileRow(s, "t1", tmpDir, "turn-1", turnEditedFile{
				name:    "changed.go",
				abs:     tmpFile,
				status:  "M",
				adds:    12,
				dels:    3,
				hasStat: true,
			}, "row-1", true)
			renderQuotaGroupList("outside-pub-", quotaGroups, quotaGroupListOptions{})
		})
	}, 800, 600)
	t.Cleanup(tt.Close)
	tt.Frame()

	statRect0, ok := tt.Find("+12")
	if !ok {
		t.Fatalf("首帧未找到改动统计 +12: %v", tt.Texts())
	}
	pctRect0, ok := tt.Find("42%")
	if !ok {
		t.Fatalf("首帧未找到配额百分比 42%%: %v", tt.Texts())
	}

	scaledDark := resolveTheme(config.AppearanceConfig{
		Theme: "custom",
		Themes: []config.ThemeDef{{
			ID:    "custom",
			Base:  config.ThemeDark,
			Fonts: map[string]int{"conversation": 160, "interface": 160},
		}},
	})
	activeThemeNow.Store(scaledDark)
	appReduceMotionNow.Store(true)
	// 精确模拟 mygo.App.WhenReady(publishActiveAppearance) 在窗口上下文之外运行并同步 flush 绑定。
	publishActiveAppearance()
	tt.Frame()

	if activeThemeSig.Peek() != scaledDark {
		t.Fatal("窗口外 publishActiveAppearance 未发布新主题")
	}
	if !appReduceMotion.Peek() {
		t.Fatal("窗口外 publishActiveAppearance 未发布减少动效状态")
	}
	statRect1, ok := tt.Find("+12")
	if !ok || statRect1.W <= statRect0.W {
		t.Fatalf("放大字号后统计列宽应增大: before=%v after=%v ok=%v", statRect0.W, statRect1.W, ok)
	}
	pctRect1, ok := tt.Find("42%")
	if !ok || pctRect1.W <= pctRect0.W {
		t.Fatalf("放大字号后配额百分比列宽应增大: before=%v after=%v ok=%v", pctRect0.W, pctRect1.W, ok)
	}

	if got := s.hostUIContext(); got == nil {
		t.Fatal("窗口外调用 hostUIContext 应回退到已绑定的 s.uiCtx")
	}
	if src := cachedMessageMedia(s, "t1", "m1", "media-1", "thumb"); src != nil {
		t.Fatalf("窗口外调用 cachedMessageMedia 应安全返回 nil，实际 %v", src)
	}
	mcpUI := &mcpPageUIState{authURLCopiedAt: map[string]time.Time{"srv": time.Now()}}
	if label := mcpAuthURLCopyLabel(mcpUI, "srv", "copy", "copied"); label != "copied" {
		t.Fatalf("窗口外调用 mcpAuthURLCopyLabel = %q, want %q", label, "copied")
	}
	st := NewSettingsState(t.TempDir(), nil, s)
	modelsPageStateOf(st).loaded = true
	if lib := modelsPageLibrary(st); lib == nil {
		t.Fatal("窗口外调用 modelsPageLibrary 不应返回 nil")
	}

	assertReactiveClean(t, tt, "turn_files_card.go", "quota_groups_view.go")
}
