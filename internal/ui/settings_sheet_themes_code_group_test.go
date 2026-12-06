package mcodeui

import (
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestThemesSheetCodeColorGroup(t *testing.T) {
	_, tt := newThemesTester(t)
	if _, ok := tt.Find("设置卡片 theme-section-代码"); ok {
		t.Fatal("不应再有独立的 代码 分组")
	}
	if !hasText(tt, "文字") {
		t.Fatal("缺少分组标题 文字")
	}
	for _, title := range []string{"标题", "次要标记", "链接", "粗体"} {
		if _, ok := tt.AccessNamed("编辑" + title); !ok {
			t.Errorf("缺少颜色行 %q", title)
		}
	}
	if _, ok := tt.AccessNamed("编辑输入框"); !ok {
		t.Error("缺少颜色行 \"输入框\"")
	}
}

// 输入卡片底色与卡片色一样走调色板：未设置时回退卡片色，主题设置 composer_background 后改用该色。
func TestComposerCardBackground(t *testing.T) {
	resetRuntimeTheme(t)
	const key = "composer_background"
	if !slicesContains(config.ThemeColorKeys, key) {
		t.Fatalf("%s 未登记到 ThemeColorKeys", key)
	}
	// 阶段一：未设置 composer_background 的干净状态，底色回退内置浅色卡片色。
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	t.Cleanup(st.Close)
	st.cfg.Appearance.Themes = []config.ThemeDef{{ID: "custom", Name: "测试主题", Base: config.ThemeLight}}
	st.cfg.Appearance.Theme = "custom"
	st.cfgMu.Lock()
	base := st.cfg
	st.cfgMu.Unlock()
	cfg := base.Appearance
	cfg.Theme = config.ThemeLight
	palette := resolvePalette(cfg, config.ThemeLight)
	if palette.ComposerBackground != builtinPalette(config.ThemeLight).Card {
		t.Fatalf("未设置 %s 时调色板底色 = %v，期望卡片色 %v", key, palette.ComposerBackground, builtinPalette(config.ThemeLight).Card)
	}
	got := sampleComposerCardBg(t, cfg, config.ThemeLight)
	if expected := rgbOf(builtinPalette(config.ThemeLight).Card); !colorNear(got, expected, 2) {
		t.Fatalf("未设置 %s 时输入卡片底色 = %v，期望卡片色 %v", key, got, expected)
	}

	// 阶段二：写入 composer_background 后改用该色。
	if err := cfg.SetThemeColor(config.ThemeLight, key, "#123456"); err != nil {
		t.Fatalf("SetThemeColor(%s) 失败：%v", key, err)
	}
	snapshot := base
	snapshot.Appearance = cfg
	if err := config.Validate(snapshot); err != nil {
		t.Fatalf("登记后配置校验失败：%v", err)
	}
	palette = resolvePalette(cfg, config.ThemeLight)
	want := style.RGBA(0x12, 0x34, 0x56, 1)
	if palette.ComposerBackground != want {
		t.Fatalf("设置 %s=#123456 后调色板底色 = %v，期望 %v", key, palette.ComposerBackground, want)
	}
	if got := sampleComposerCardBg(t, cfg, config.ThemeLight); !colorNear(got, rgbOf(want), 2) {
		t.Fatalf("设置 %s=#123456 后输入卡片底色 = %v，期望 %v", key, got, want)
	}

	// 阶段三：只覆盖卡片色时，未设置的输入框底色跟随卡片色。
	cardCfg := config.AppearanceConfig{Theme: config.ThemeLight}
	if err := cardCfg.SetThemeColor(config.ThemeLight, "card", "#0A0B0C"); err != nil {
		t.Fatalf("SetThemeColor(card) 失败：%v", err)
	}
	if p := resolvePalette(cardCfg, config.ThemeLight); p.ComposerBackground != p.Card || p.ComposerBackground != style.RGBA(0x0A, 0x0B, 0x0C, 1) {
		t.Fatalf("只设置 card 后输入框底色 = %v，期望跟随卡片色 %v", p.ComposerBackground, p.Card)
	}
}

// 用户路径回归：设置面板的「编辑主题」打开主题页后，输入框与卡片、强调色、Markdown
// 角色各自都能打开拾色器并持续写入该主题的颜色项；标题与主文字同属「文字」组。
func TestSettingsThemesPickerDragInPanel(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	dataDir := settingsTestDir(t)
	cfg := config.Defaults()
	cfg.Appearance.Themes = []config.ThemeDef{{ID: "custom", Name: "测试主题", Base: config.ThemeLight}}
	cfg.Appearance.Theme = "custom"
	cfg.Appearance.ReduceMotion = true
	if err := config.Save(dataDir, cfg); err != nil {
		t.Fatal(err)
	}
	var st *SettingsState
	tt := ui.NewTester(Root(NewFakeClient(), WithSettings(dataDir, nil), func(s *chatState) {
		st = getChatSettings(s)
	}), 1400, 1400)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	waitFor(t, tt, func() bool { return st != nil })
	t.Cleanup(st.Close)
	if err := tt.Click("设置"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return st.open })
	tt.Frame()
	st.selectSettingsPage("appearance")
	waitFor(t, tt, func() bool { return hasText(tt, "编辑主题") })
	if err := tt.Click("编辑主题 测试主题"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return st.openSheet == "themes" })
	tt.Frame()
	if id := getThemesSheetState(st).editingID; id != "custom" {
		t.Fatalf("编辑中的主题 = %q，期望 custom", id)
	}
	for _, key := range []string{"accent", "card", "composer_background", "code_heading"} {
		dragGridColor(t, tt, st, key)
	}
}

func dragGridColor(t *testing.T, tt *ui.Tester, st *SettingsState, key string) {
	t.Helper()
	label := colorRowTitles[key]
	r := scrollColorRowToButton(t, tt, key, label)
	id := getThemesSheetState(st).editingID
	tt.ClickAt(r.Center())
	var square ui.Rect
	waitFor(t, tt, func() bool {
		var ok bool
		square, ok = tt.Find(colorPickerSquare)
		return ok && square.W > 0 && square.H > 0
	})
	color := func() string {
		st.cfgMu.Lock()
		defer st.cfgMu.Unlock()
		theme, _ := st.cfg.Appearance.ThemeByID(id)
		return theme.Colors[key]
	}
	makeSaveDue := func() {
		st.mu.Lock()
		st.textSaveDue = time.Now()
		st.mu.Unlock()
	}
	y := square.Center().Y
	before := color()
	tt.Press(ui.Point{X: square.X + square.W*0.2, Y: y}, 0)
	previous := color()
	if previous == "" || previous == before {
		t.Fatalf("%s: 按下后颜色 = %q，按下前 = %q", key, previous, before)
	}
	// 让保存期限在按住期间到期，复现真实时钟的定时器在两个拖动事件间唤醒界面的情况。
	makeSaveDue()
	st.publish(settingsDomainSave)
	tt.Frame()
	for _, fraction := range []float32{0.4, 0.6, 0.8} {
		tt.MoveTo(ui.Point{X: square.X + square.W*fraction, Y: y})
		next := color()
		if next == "" || next == previous {
			t.Fatalf("%s: 按住拖动到 %.0f%% 后颜色 = %q，拖动前 = %q", key, fraction*100, next, previous)
		}
		previous = next
	}
	tt.Release(ui.Point{X: square.X + square.W*0.8, Y: y})
	makeSaveDue()
	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, open := tt.Find(colorPickerSquare)
		st.mu.Lock()
		defer st.mu.Unlock()
		return !open && !st.textSavePending
	})
	loaded, err := config.Load(st.dataDir)
	if err != nil {
		t.Fatal(err)
	}
	theme, _ := loaded.Appearance.ThemeByID(id)
	if got := theme.Colors[key]; got != previous {
		t.Fatalf("%s: 最后保存的颜色 = %q，期望 %q", key, got, previous)
	}
}

const colorPickerSquare = "饱和度与亮度"

// colorRowTitles 是拖动测试覆盖的颜色键的显示名。
var colorRowTitles = map[string]string{"accent": "强调色", "card": "卡片", "composer_background": "输入框", "code_heading": "标题"}

// scrollColorRowToButton 按行 key 定位，在滚动后读取实际可点击的按钮位置。
func scrollColorRowToButton(t *testing.T, tt *ui.Tester, key, title string) ui.Rect {
	t.Helper()
	panel, ok := tt.Find("设置面板 主题")
	if !ok {
		t.Fatal("缺少主题面板")
	}
	rowKey := themeColorRowPrefix + key
	row, ok := tt.Find(rowKey)
	if !ok {
		t.Fatalf("找不到颜色行 %q", rowKey)
	}
	center := panel.Center()
	tt.Scroll(center, 0, row.Center().Y-center.Y)
	row, ok = tt.Find(rowKey)
	if !ok {
		t.Fatalf("滚动后找不到颜色行 %q", rowKey)
	}
	for _, info := range tt.AccessAll() {
		if info.Name == "编辑"+title && info.Bounds.W > 0 && info.Bounds.H > 0 && row.Contains(info.Bounds.Center()) {
			return info.Bounds
		}
	}
	t.Fatalf("%s: 滚动后找不到颜色行按钮 %q", key, title)
	return ui.Rect{}
}

func slicesContains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

// sampleComposerCardBg 发布主题后用 100x100 画布铺满输入卡片底色并取左上角像素。
func sampleComposerCardBg(t *testing.T, cfg config.AppearanceConfig, id string) [3]int {
	t.Helper()
	cfg.ReduceMotion = true
	setActiveTheme(cfg)
	if _, ok := cfg.ThemeByID(id); !ok {
		t.Fatalf("主题 %q 不存在", id)
	}
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(10), style.Height(10), style.Background(ThemeComposerBackground()))
	}, 100, 100)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Frame()
	return pixelRGB(tt.Image())
}

func pixelRGB(img *image.RGBA) [3]int {
	px := img.RGBAAt(5, 5)
	return [3]int{int(px.R), int(px.G), int(px.B)}
}

func rgbOf(c style.Color) [3]int { return [3]int{int(c.R), int(c.G), int(c.B)} }
