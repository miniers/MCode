package mcodeui

import (
	"context"
	"fmt"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/testenv"
)

func TestModelPickerPanelFollowsLightTheme(t *testing.T) {
	resetRuntimeTheme(t)
	for _, tc := range []struct {
		theme                                    string
		panel, card, divider, primary, secondary style.Color
	}{
		{config.ThemeLight, ColorSurfaceMainLight.Alpha(0.95), ColorSurfacePopoverLight, ColorBorderLight, ColorTextPrimaryLight, ColorTextSecondaryLight},
		{config.ThemeDark, ColorSurfaceMainDark.Alpha(0.95), ColorSurfacePopoverDark, ColorBorderDark, ColorTextPrimaryDark, ColorTextSecondaryDark},
	} {
		setActiveTheme(config.AppearanceConfig{Theme: tc.theme})
		if modelPickerPanelBg() != tc.panel || modelPickerCardBg() != tc.card || modelPickerDivider() != tc.divider || modelPickerTextPrimary() != tc.primary || modelPickerTextSecondary() != tc.secondary {
			t.Errorf("模型面板颜色与主题 %s 不匹配", tc.theme)
		}
	}
}

// clickWhenSettled 等待元素位置稳定后再点击。
func clickWhenSettled(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	waitFor(t, tt, func() bool {
		first, ok := tt.Find(label)
		if !ok {
			return false
		}
		tt.Frame()
		second, ok := tt.Find(label)
		return ok && second == first
	})
	if err := tt.Click(label); err != nil {
		t.Fatalf("点击 %q 失败: %v", label, err)
	}
}

func modelPickerPageTester(t *testing.T, fake *FakeClient, providers []ProviderInfo) *ui.Tester {
	t.Helper()
	fake.SetProviders(providers)
	tt, _ := modelsPageWithProvidersTester(t, fake, providers)
	return tt
}

func TestModelPicker_OnlyAddedModelsListed(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	pin := ModelPin{Provider: "claude", ModelID: "sonnet"}
	if _, err := fake.AddModelToList(context.Background(), pin); err != nil {
		t.Fatal(err)
	}
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{
		{ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"},
	}}}
	tt := modelPickerPageTester(t, fake, providers)
	waitFor(t, tt, func() bool {
		return hasText(tt, "收藏模型") && hasText(tt, "Sonnet") && hasText(tt, "移除收藏 Claude Sonnet")
	})
	if hasText(tt, "Haiku") {
		t.Fatalf("未加入的模型不应出现在页面上: %v", tt.Texts())
	}
	pins, _, err := fake.ModelList(context.Background())
	if err != nil || len(pins) != 1 || pins[0] != pin {
		t.Fatalf("收藏列表不正确: %+v, %v", pins, err)
	}
}

func TestModelPicker_RemoveButtonCallsClient(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	pin := ModelPin{Provider: "claude", ModelID: "sonnet"}
	if _, err := fake.AddModelToList(context.Background(), pin); err != nil {
		t.Fatal(err)
	}
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{{ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"}}}}
	tt := modelPickerPageTester(t, fake, providers)
	clickWhenSettled(t, tt, "移除收藏 Claude Sonnet")
	waitFor(t, tt, func() bool {
		pins, _, err := fake.ModelList(context.Background())
		return err == nil && len(pins) == 0 && hasText(tt, "尚未选择模型") && !hasText(tt, "Sonnet")
	})
}

func TestModelPicker_AddAndSearch(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{{ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"}}}}
	tt := modelPickerPageTester(t, fake, providers)
	clickWhenSettled(t, tt, "添加收藏")
	waitFor(t, tt, func() bool { return hasText(tt, "Sonnet") && hasText(tt, "Haiku") })
	search := "input-provider-models-search-models-add-pin"
	if err := tt.Click(search); err != nil {
		t.Fatal(err)
	}
	tt.Type("sonnet")
	waitFor(t, tt, func() bool { return hasText(tt, "Sonnet") && !hasText(tt, "Haiku") })
	if err := tt.Click("Sonnet"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		pins, _, err := fake.ModelList(context.Background())
		return err == nil && len(pins) == 1 && pins[0].Key() == "claude/sonnet" && hasText(tt, "移除收藏 Claude Sonnet")
	})
	if _, ok := tt.Find(search); !ok {
		t.Fatalf("勾选后浮层应保持打开: %v", tt.Texts())
	}
}

func TestModelPicker_Flyout(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, true)
	entry, capture := setupPopoverFlyoutTest(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	ps := newModelsPageState()
	items := make([]modelPickerItem, 30)
	for i := range items {
		name := fmt.Sprintf("Model %02d", i)
		items[i] = modelPickerItem{Key: name, Name: name, ID: name}
	}
	selected := false
	host := ui.NewTester(func() {
		c := ui.Current()
		entry.ctx = c
		st.bindUI(c)
		anchor := renderModelPickerAddButton(st, &ps, "test-picker", "打开模型")
		renderModelPickerPopover(st, &ps, "test-picker", anchor, func() modelPickerPopoverData {
			st.domainSignal(settingsDomainProviders).Get()
			return modelPickerPopoverData{items: items, onToggle: func(_ modelPickerItem, checked bool) {
				selected = checked
				items[0].Checked = checked
				if !checked {
					ps.openPopoverKey = ""
				}
			}}
		}, "空", modelPickerCustom{})
	}, 600, 300)
	if err := host.Click("打开模型"); err != nil {
		t.Fatal(err)
	}
	if len(capture.options) != 1 || capture.options[0].Width != 420 || !capture.options[0].Focusable || capture.options[0].Content == nil {
		t.Fatalf("浮层参数错误: %+v", capture.options)
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "popover-test-picker"), 420, 3000)
	first, ok := menu.Find("Model 00")
	if !ok {
		t.Fatalf("缺少模型: %v", menu.Texts())
	}
	last, ok := menu.Find("Model 29")
	if !ok || last.Y-first.Y <= 360 {
		t.Fatalf("模型列表未按自然高度展开: 首项 %+v，末项 %+v", first, last)
	}
	if err := menu.Click("input-provider-models-search-test-picker"); err != nil {
		t.Fatal(err)
	}
	menu.Type("Model 00")
	menu.Frame()
	if !hasText(menu, "Model 00") || hasText(menu, "Model 29") {
		t.Fatalf("搜索未过滤模型: %v", menu.Texts())
	}
	if err := menu.Click("Model 00"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	menu.Frame()
	if !selected || ps.openPopoverKey != "test-picker" || len(capture.destroyedWindows) != 0 {
		t.Fatal("勾选模型后状态未更新或浮层未保持打开")
	}
	if info, ok := menu.AccessByRole(ui.RoleCheckBox, "Model 00"); !ok || !info.Checked {
		t.Fatalf("刷新后模型应保持勾选: %+v", info)
	}
	if err := menu.Click("Model 00"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	menu.Frame()
	if selected || ps.openPopoverKey != "test-picker" || len(capture.destroyedWindows) != 0 {
		t.Fatal("取消勾选模型后状态未更新或浮层未保持打开")
	}
	if len(capture.options) != 1 {
		t.Fatalf("搜索与勾选应保留同一个浮层，创建次数 = %d", len(capture.options))
	}
	if info, ok := menu.AccessNamed("input-provider-models-search-test-picker"); !ok || info.Value != "Model 00" {
		t.Fatalf("刷新后搜索词应保持不变: %+v", info)
	}
}

func TestModelPicker_LimitDisablesUnchecked(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	for i := 0; i < 30; i++ {
		if _, err := fake.AddModelToList(context.Background(), ModelPin{Provider: "test", ModelID: fmt.Sprintf("model-%d", i)}); err != nil {
			t.Fatal(err)
		}
	}
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{{ID: "sonnet", Name: "Sonnet"}}}}
	tt := modelPickerPageTester(t, fake, providers)
	clickWhenSettled(t, tt, "添加收藏")
	waitFor(t, tt, func() bool {
		return hasText(tt, "收藏模型已达上限（30 个），先移除一些再添加") && hasText(tt, "Sonnet")
	})
	if err := tt.Click("Sonnet"); err != nil {
		t.Fatal(err)
	}
	if pins, _, err := fake.ModelList(context.Background()); err != nil || len(pins) != 30 {
		t.Fatalf("达到上限后添加改变了列表: %+v, %v", pins, err)
	}
}

func TestModelPicker_GlobalSearchStillListsModels(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{{ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"}}}}
	tt := modelPickerPageTester(t, fake, providers)
	clickWhenSettled(t, tt, "添加收藏")
	search := "input-provider-models-search-models-add-pin"
	clickWhenSettled(t, tt, search)
	tt.Type("sonnet")
	waitFor(t, tt, func() bool { return hasText(tt, "Sonnet") && !hasText(tt, "Haiku") })
	if err := tt.Click("Sonnet"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		pins, _, err := fake.ModelList(context.Background())
		return err == nil && len(pins) == 1 && pins[0].Key() == "claude/sonnet" && hasText(tt, "移除收藏 Claude Sonnet")
	})
}

func TestModelPicker_PopoverClosesOnEscapeAndOutsideClick(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	providers := []ProviderInfo{{ID: "claude", Name: "Claude", Models: []ModelInfo{{ID: "sonnet", Name: "Sonnet"}, {ID: "haiku", Name: "Haiku"}}}}
	tt := modelPickerPageTester(t, fake, providers)
	search := "input-provider-models-search-models-add-pin"
	openPicker := func() {
		clickWhenSettled(t, tt, "添加收藏")
		waitFor(t, tt, func() bool { _, ok := tt.Find(search); return ok && hasText(tt, "Sonnet") })
	}
	closed := func() bool { _, ok := tt.Find(search); return !ok && !hasText(tt, "Sonnet") }
	openPicker()
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitFor(t, tt, closed)
	openPicker()
	if err := tt.Click(search); err != nil {
		t.Fatal(err)
	}
	tt.Type("so")
	waitFor(t, tt, func() bool { return hasText(tt, "Sonnet") && !hasText(tt, "Haiku") })
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	waitFor(t, tt, closed)
	openPicker()
	heading, ok := tt.Find("收藏模型")
	if !ok {
		t.Fatal("找不到收藏模型标题")
	}
	tt.ClickAt(heading.Center())
	waitFor(t, tt, closed)
	openPicker()
	clickWhenSettled(t, tt, "添加收藏")
	waitFor(t, tt, closed)
}

func TestModelPickerPopoverScroll(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, true)
	entry, _ := setupPopoverFlyoutTest(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	ps := newModelsPageState()
	items := make([]modelPickerItem, 40)
	for i := range items {
		name := fmt.Sprintf("Model %02d", i)
		items[i] = modelPickerItem{Key: name, Name: name, ID: name}
	}
	host := ui.NewTesterWith(func() {
		c := ui.Current()
		entry.ctx = c
		st.bindUI(c)
		anchor := renderModelPickerAddButton(st, &ps, "scroll-picker", "打开模型")
		renderModelPickerPopover(st, &ps, "scroll-picker", anchor, func() modelPickerPopoverData {
			st.domainSignal(settingsDomainProviders).Get()
			return modelPickerPopoverData{items: items}
		}, "空", modelPickerCustom{})
	}, 600, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	if err := host.Click("打开模型"); err != nil {
		t.Fatal(err)
	}
	menu := ui.NewTesterWith(popoverTestView(t, entry.ctx, "popover-scroll-picker"), 420, 1200, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	menu.Frame()

	scrollRect, ok := menu.Find("scroll-picker-scroll")
	if !ok {
		t.Fatal("缺少模型选择滚动区 scroll-picker-scroll")
	}
	if scrollRect.H <= 0 || scrollRect.H > 360 {
		t.Fatalf("滚动区高度 = %v，期望在 (0, 360] 内", scrollRect.H)
	}
	searchRect, ok := menu.Find("input-provider-models-search-scroll-picker")
	if !ok || searchRect.H <= 0 || searchRect.Y+searchRect.H > scrollRect.Y {
		t.Fatalf("搜索框应留在滚动区上方且可见: ok=%v search=%+v scroll=%+v", ok, searchRect, scrollRect)
	}

	if err := menu.Click("Model 39"); err == nil {
		t.Fatal("未滚动前最后一个模型不应可直接点击")
	}
	menu.Scroll(ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}, 0, 10000)
	menu.Frame()
	if err := menu.Click("Model 39"); err != nil {
		t.Fatalf("滚动到底后最后一个模型应可点击: %v", err)
	}
	if after, ok := menu.Find("input-provider-models-search-scroll-picker"); !ok || after != searchRect {
		t.Fatalf("滚动模型列表时搜索框应留在原位: %+v → %+v", searchRect, after)
	}
}
