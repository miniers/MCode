package mcodeui

import (
	"testing"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

type swarmTierFlyoutCapture struct {
	options          []mygo.FlyoutOptions
	closes           []func(*mygo.CloseEvent)
	closed           []func()
	anchors          []mygo.Rectangle
	viewport         *ui.Rect
	destroyed        int
	destroyedWindows []*mygo.Window
	focused          int
}

func setupSwarmTierFlyoutTest(t *testing.T) (*SettingsState, *ui.Tester, *swarmTierFlyoutCapture, *mygo.Window) {
	t.Helper()
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.currentPage = "swarm"
	parent := &mygo.Window{}
	capture := &swarmTierFlyoutCapture{}
	oldRun, oldNew, oldDestroy, oldFocus, oldAnchor := flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutFocus, flyoutSetAnchor
	settingsWindowMu.Lock()
	oldEntry, oldInline := settingsWindow, settingsWindowInline
	settingsWindowInline = false
	entry := &settingsWindowEntry{state: st, win: parent}
	settingsWindow = entry
	settingsWindowMu.Unlock()
	flyoutRunOnMain = func(fn func()) { fn() }
	flyoutNew = func(o mygo.FlyoutOptions, close func(*mygo.CloseEvent), closed func()) *mygo.Window {
		capture.options = append(capture.options, o)
		capture.closes = append(capture.closes, close)
		capture.closed = append(capture.closed, closed)
		return &mygo.Window{}
	}
	flyoutDestroy = func(w *mygo.Window) {
		capture.destroyed++
		capture.destroyedWindows = append(capture.destroyedWindows, w)
	}
	flyoutFocus = func(*mygo.Window) { capture.focused++ }
	flyoutSetAnchor = func(_ *mygo.Window, r mygo.Rectangle) { capture.anchors = append(capture.anchors, r) }
	t.Cleanup(func() {
		flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutFocus, flyoutSetAnchor = oldRun, oldNew, oldDestroy, oldFocus, oldAnchor
		settingsWindowMu.Lock()
		settingsWindow, settingsWindowInline = oldEntry, oldInline
		settingsWindowMu.Unlock()
	})
	host := ui.NewTester(func() {
		c := ui.Current()
		settingsWindowMu.Lock()
		// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
		entry.services = c.Services()
		settingsWindowMu.Unlock()
		if capture.viewport != nil {
			setSwarmTierEditorViewport(st, *capture.viewport)
		}
		ui.Column().Style(ui.Style{Width: s.Fill, MaxWidth: s.Px(settingsContentMaxWidth)}).Children(func() { renderSwarmTiersBody(st) })
	}, 1100, 3000)
	host.Frame()
	return st, host, capture, parent
}

func TestSwarmTierModelFlyout(t *testing.T) {
	st, host, capture, _ := setupSwarmTierFlyoutTest(t)
	chat, _ := buildRoot(NewFakeClient())
	chat.providers = []ProviderInfo{{ID: "claude", Name: "Claude", Available: true, Models: []ModelInfo{{
		ID: "sonnet", Name: "Sonnet", Efforts: []string{"low", "high"}, SupportsFast: true,
	}}}}
	st.chat = chat
	if err := host.Click("添加档位"); err != nil {
		t.Fatal(err)
	}
	state := getSwarmTiersUIState(st)
	state.draft.Name = "保留草稿"
	editor := ui.NewTester(state.editor.view, 360, 1200)
	editor.Frame()
	if err := editor.Click("选择档位模型"); err != nil {
		t.Fatal(err)
	}
	editor.Frame()
	if len(capture.options) != 2 {
		t.Fatalf("创建次数: %d", len(capture.options))
	}
	o := capture.options[1]
	if o.Parent != state.editor.window || o.Placement != mygo.PlacementBottomStart || !o.FitContent || !o.Focusable || o.Popover || !o.Shadow || o.MaxHeight != 0 || o.Anchor.Width <= 0 || capture.closes[1] != nil {
		t.Fatalf("子窗口参数: %+v", o)
	}
	model := state.editor.model
	menu := ui.NewTester(model.view, 330, 800)
	menu.Frame()
	if err := menu.Click("Sonnet"); err != nil {
		t.Fatalf("选择模型: %v，内容: %v", err, menu.Texts())
	}
	if state.draft.Model != "sonnet" || state.editor.model != nil {
		t.Fatalf("选择模型后草稿或窗口错误: %+v", state.draft)
	}
	editor.Frame()
	if err := editor.Click("选择档位模型"); err != nil {
		t.Fatal(err)
	}
	editor.Frame()
	model = state.editor.model
	menu = ui.NewTester(model.view, 330, 800)
	menu.Frame()
	clickEffortSlider(t, menu, 1)
	if state.draft.Effort != "high" {
		t.Fatalf("强度: %q", state.draft.Effort)
	}
	for _, want := range []bool{true, false} {
		if err := menu.Click("快速模式"); err != nil {
			t.Fatalf("快速模式: %v，内容: %v", err, menu.Texts())
		}
		menu.Frame()
		if state.draft.FastMode != want || state.editor.model != model {
			t.Fatalf("快速模式草稿或窗口错误: %+v", state.draft)
		}
		if info, ok := menu.Access("快速模式"); !ok || info.Checked != want {
			t.Fatalf("子窗口快速模式未更新: %+v, %v", info, ok)
		}
	}
	picker := modelPickerStateFor("swarm-tier-model-capsule-tier-model-add")
	picker.searchQuery = "stale"
	picker.setListOpen("tier-model-add", ModelPickerSideLead, true)
	setModelPanelProviderMoreOpen("tier-model-add", "lead", "claude", true)
	oldClosed := capture.closed[len(capture.closed)-1]
	oldClosed()
	if state.draft.Name != "保留草稿" || picker.MenuOpen || picker.searchQuery != "" || picker.listOpen("tier-model-add", ModelPickerSideLead) || isModelPanelProviderMoreOpen("tier-model-add", "lead", "claude") {
		t.Fatal("外部关闭未保留草稿或清除状态")
	}
	editor.Frame()
	if err := editor.Click("选择档位模型"); err != nil {
		t.Fatal(err)
	}
	editor.Frame()
	current := state.editor.model
	oldClosed()
	if current == nil || state.editor.model != current {
		t.Fatal("旧窗口回调影响新窗口")
	}
	child, parent := current.window, state.editor.window
	disposeSwarmTierEditor(st)
	disposeSwarmTierEditor(st)
	windows := capture.destroyedWindows
	if len(windows) < 2 || windows[len(windows)-2] != child || windows[len(windows)-1] != parent {
		t.Fatalf("销毁顺序: %v", windows)
	}
}

func TestSwarmTierFlyoutAnchorLeavesViewport(t *testing.T) {
	st, host, capture, _ := setupSwarmTierFlyoutTest(t)
	if err := host.Click("deep"); err != nil {
		t.Fatal(err)
	}
	capture.viewport = &ui.Rect{X: 0, Y: 0, W: 10, H: 10}
	host.Frame()
	if getSwarmTiersUIState(st).editor != nil || capture.destroyed != 1 {
		t.Fatal("锚点离开可见区域后没有清理窗口")
	}
}

func TestSwarmTierFlyoutEntrancesAndLifecycle(t *testing.T) {
	for _, label := range []string{"添加档位", "deep"} {
		t.Run(label, func(t *testing.T) {
			st, host, capture, parent := setupSwarmTierFlyoutTest(t)
			if err := host.Click(label); err != nil {
				t.Fatal(err)
			}
			if len(capture.options) != 1 {
				t.Fatalf("创建次数: %d", len(capture.options))
			}
			o := capture.options[0]
			if o.Parent != parent || o.Placement != mygo.PlacementBottomStart || o.Anchor.Width <= 0 || o.Anchor.Height <= 0 || !o.FitContent || o.MaxHeight != 0 || !o.Focusable || o.Popover || !o.Shadow || o.Width != 360 || o.Content == nil {
				t.Fatalf("FlyoutOptions: %+v", o)
			}
			state := getSwarmTiersUIState(st)
			editor := ui.NewTester(state.editor.view, 360, 1200)
			editor.Frame()
			if !editor.HasText("保存") {
				t.Fatalf("表单缺少保存按钮: %v", editor.Texts())
			}
			state.draft.Name = "保留草稿"
			e := &mygo.CloseEvent{}
			capture.closes[0](e)
			if !e.DefaultPrevented() || state.draft.Name != "保留草稿" {
				t.Fatal("外部关闭没有保留草稿")
			}
			if err := editor.Click("取消"); err != nil {
				t.Fatal(err)
			}
			disposeSwarmTierEditor(st)
			if capture.destroyed != 1 || state.editor != nil || state.openPopoverKey != "" {
				t.Fatalf("清理失败: %d", capture.destroyed)
			}
		})
	}
}

func TestSwarmTierFlyoutAnchor(t *testing.T) {
	r, ok := flyoutAnchor(ui.Rect{X: -10.2, Y: 20.2, W: 30.1, H: 40.1}, 1.3)
	if !ok || r != (mygo.Rectangle{X: -14, Y: 26, Width: 40, Height: 53}) {
		t.Fatalf("锚点 = %+v, %v", r, ok)
	}
	if _, ok := flyoutAnchor(ui.Rect{}, 1); ok {
		t.Fatal("未布局的锚点不可用")
	}
}

func TestSwarmTierFlyoutAnchorTracksZoom(t *testing.T) {
	_, host, capture, _ := setupSwarmTierFlyoutTest(t)
	if err := host.Click("添加档位"); err != nil {
		t.Fatal(err)
	}
	host.SetZoom(1.3)
	host.Frame()
	if len(capture.anchors) == 0 || capture.anchors[len(capture.anchors)-1] == capture.options[0].Anchor {
		t.Fatal("缩放后没有更新锚点")
	}
	count := len(capture.anchors)
	host.Frame()
	if len(capture.anchors) != count {
		t.Fatal("锚点未变化时不应重复定位")
	}
}

func TestSwarmTierFlyoutStaleClosedAndPageSwitch(t *testing.T) {
	st, host, capture, _ := setupSwarmTierFlyoutTest(t)
	if err := host.Click("添加档位"); err != nil {
		t.Fatal(err)
	}
	disposeSwarmTierEditor(st)
	if err := host.Click("添加档位"); err != nil {
		t.Fatal(err)
	}
	if len(capture.closed) != 2 {
		t.Fatalf("创建次数: %d", len(capture.closed))
	}
	current := getSwarmTiersUIState(st).editor
	capture.closed[0]()
	if getSwarmTiersUIState(st).editor != current {
		t.Fatal("旧回调影响新会话")
	}
	st.selectSettingsPage("general")
	st.Close()
	if capture.destroyed != 2 || getSwarmTiersUIState(st).editor != nil {
		t.Fatalf("切页清理失败: %d", capture.destroyed)
	}
}

func TestSwarmTierFlyoutInlineHost(t *testing.T) {
	_, host, _, parent := setupSwarmTierFlyoutTest(t)
	// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	var services ui.Services
	tester := ui.NewTester(func() {
		c := ui.Current()
		// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
		services = c.Services()
		ui.Box().Style(ui.Style{Width: 10, Height: 10})
	}, 20, 20)
	tester.Frame()
	chat := &chatState{}
	chat.setUIServices(services)
	settingsWindowMu.Lock()
	settingsWindowInline = true
	settingsWindow.services = ui.Services{}
	settingsWindowMu.Unlock()
	chatWindowsMu.Lock()
	chatWindows[parent] = chat
	chatWindowsMu.Unlock()
	t.Cleanup(func() { chatWindowsMu.Lock(); delete(chatWindows, parent); chatWindowsMu.Unlock() })
	if got := flyoutHostWindow(services); got != parent {
		t.Fatal("内联宿主解析失败")
	}
	if flyoutHostWindow(ui.Services{}) != nil {
		t.Fatal("空 services 不能匹配")
	}
	_ = host
}
