package mcodeui

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestModelPickerFlyoutRisesFromBelow(t *testing.T) {
	for _, reduced := range []bool{false, true} {
		t.Run(fmt.Sprintf("reduced=%t", reduced), func(t *testing.T) {
			setAppReduceMotion(t, reduced)
			tester := ui.NewTesterWith(func() {
				renderAppFlyout("root", "scroll", 330, nil, Space4, func() { ui.Text("内容") })
			}, 330, 300, ui.TesterOptions{ReduceMotion: reduced})
			tester.Frame()
			if reduced {
				if tester.FrameRequested() {
					t.Fatal("减少动效时首帧后不应继续请求帧")
				}
				return
			}
			if !tester.FrameRequested() {
				t.Fatal("非减少动效时首帧后应处于入场动画中")
			}
			tester.Advance(300 * time.Millisecond)
			tester.Frame()
			if tester.FrameRequested() {
				t.Fatal("入场动画结束后不应继续请求帧")
			}
		})
	}
}

func TestAppFlyoutLifecycle(t *testing.T) {
	oldRun, oldNew, oldDestroy, oldAnchor := flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutSetAnchor
	t.Cleanup(func() {
		flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutSetAnchor = oldRun, oldNew, oldDestroy, oldAnchor
	})
	var queue []func()
	flyoutRunOnMain = func(fn func()) { queue = append(queue, fn) }
	var callbacks []func()
	var opts []mygo.FlyoutOptions
	flyoutNew = func(o mygo.FlyoutOptions, _ func(*mygo.CloseEvent), closed func()) *mygo.Window {
		opts = append(opts, o)
		callbacks = append(callbacks, closed)
		return &mygo.Window{}
	}
	var destroyed []*mygo.Window
	flyoutDestroy = func(w *mygo.Window) { destroyed = append(destroyed, w) }
	var anchors []mygo.Rectangle
	flyoutSetAnchor = func(_ *mygo.Window, r mygo.Rectangle) { anchors = append(anchors, r) }
	var mu sync.Mutex
	var f appFlyout
	var closed int
	create := func() {
		f.create(&mu, appFlyoutOptions(&mygo.Window{}, mygo.Rectangle{}, 100), nil, func() { closed++ })
	}
	update := func(r mygo.Rectangle) {
		mu.Lock()
		action := f.updateLocked(&mu, r, create)
		mu.Unlock()
		if action != nil {
			action()
		}
	}
	r1, r2 := mygo.Rectangle{X: 1, Width: 10}, mygo.Rectangle{X: 2, Width: 10}
	update(r1)
	update(r1)
	update(r2)
	if len(queue) != 1 {
		t.Fatalf("创建操作数量: %d", len(queue))
	}
	queue[0]()
	queue = nil
	if len(opts) != 1 || opts[0].Anchor != r2 {
		t.Fatalf("创建或待创建时的锚点错误: %+v", opts)
	}
	update(r2)
	if len(queue) != 0 || len(anchors) != 0 {
		t.Fatal("锚点未变化时不应定位")
	}
	update(r1)
	update(r2)
	for _, fn := range queue {
		fn()
	}
	queue = nil
	if len(anchors) != 1 || anchors[0] != r2 {
		t.Fatalf("过期锚点不应覆盖最新锚点: %v", anchors)
	}
	first := f.window
	mu.Lock()
	dispose := f.destroyLocked()
	again := f.destroyLocked()
	mu.Unlock()
	if dispose != nil {
		dispose()
	}
	if again != nil {
		again()
	}
	for _, fn := range queue {
		fn()
	}
	queue = nil
	if len(destroyed) != 1 || destroyed[0] != first {
		t.Fatalf("重复销毁: %v", destroyed)
	}
	update(r1)
	queue[0]()
	queue = nil
	second := f.window
	callbacks[0]()
	if f.window != second || closed != 0 {
		t.Fatal("旧关闭回调影响新窗口")
	}
	callbacks[1]()
	if f.window != nil || closed != 1 {
		t.Fatal("当前窗口关闭未通知")
	}
}

func TestAppFlyoutAnchorAndOptions(t *testing.T) {
	r, ok := flyoutAnchor(ui.Rect{X: -10.2, Y: 20.2, W: 30.1, H: 40.1}, 1.3)
	if !ok || r != (mygo.Rectangle{X: -14, Y: 26, Width: 40, Height: 53}) {
		t.Fatalf("锚点: %+v %v", r, ok)
	}
	if _, ok := flyoutAnchor(ui.Rect{W: 1, H: 1}, 0); ok {
		t.Fatal("零缩放不可用")
	}
	parent := &mygo.Window{}
	o := appFlyoutOptions(parent, r, 123)
	if o.Parent != parent || o.Anchor != r || o.Placement != mygo.PlacementBottomStart || o.Gap != int(Space1) || o.Width != 123 || o.MaxWidth != 123 || !o.FitContent || !o.Focusable || !o.Shadow || o.Popover || o.CornerRadius != int(RadiusMD) {
		t.Fatalf("参数: %+v", o)
	}
}

func TestAppFlyoutCreationCancellationAndMovingAnchor(t *testing.T) {
	oldRun, oldNew, oldDestroy, oldAnchor := flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutSetAnchor
	t.Cleanup(func() {
		flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutSetAnchor = oldRun, oldNew, oldDestroy, oldAnchor
	})
	var queue []func()
	flyoutRunOnMain = func(fn func()) { queue = append(queue, fn) }
	var mu sync.Mutex
	var f appFlyout
	var creations int
	var anchors []mygo.Rectangle
	flyoutSetAnchor = func(_ *mygo.Window, r mygo.Rectangle) { anchors = append(anchors, r) }
	flyoutDestroy = func(*mygo.Window) {}
	newAnchor := mygo.Rectangle{X: 5, Width: 10}
	flyoutNew = func(_ mygo.FlyoutOptions, _ func(*mygo.CloseEvent), _ func()) *mygo.Window {
		creations++
		mu.Lock()
		f.updateLocked(&mu, newAnchor, nil)
		mu.Unlock()
		return &mygo.Window{}
	}
	create := func() { f.create(&mu, appFlyoutOptions(&mygo.Window{}, mygo.Rectangle{}, 100), nil, nil) }
	mu.Lock()
	first := f.updateLocked(&mu, mygo.Rectangle{Width: 10}, create)
	f.destroyLocked()
	second := f.updateLocked(&mu, mygo.Rectangle{Width: 10}, create)
	mu.Unlock()
	first()
	second()
	for _, fn := range queue {
		fn()
	}
	if creations != 1 || len(anchors) != 1 || anchors[0] != newAnchor {
		t.Fatalf("取消或创建期间移动锚点失败: 创建 %d 次，锚点 %v", creations, anchors)
	}
}

func TestFlyoutHostWindow(t *testing.T) {
	var host, other *ui.Context
	ui.NewTester(func() {
		host = ui.Current()
	}, 10, 10).Frame()
	ui.NewTester(func() { other = ui.Current() }, 10, 10).Frame()
	settingsWindowMu.Lock()
	old := settingsWindow
	settings := &mygo.Window{}
	settingsWindow = &settingsWindowEntry{win: settings, ctx: host}
	settingsWindowMu.Unlock()
	t.Cleanup(func() { settingsWindowMu.Lock(); settingsWindow = old; settingsWindowMu.Unlock() })
	if flyoutHostWindow(host) != settings {
		t.Fatal("独立设置窗口未找到")
	}
	if flyoutHostWindow(other) != nil || flyoutHostWindow(nil) != nil {
		t.Fatal("不应匹配其他或空上下文")
	}
	settingsWindowMu.Lock()
	settingsWindow = nil
	settingsWindowMu.Unlock()
	chatWindow := &mygo.Window{}
	chat := &chatState{}
	chat.bindUIContext(host)
	chatWindowsMu.Lock()
	chatWindows[chatWindow] = chat
	chatWindowsMu.Unlock()
	if flyoutHostWindow(host) != chatWindow {
		t.Fatal("聊天窗口未找到")
	}
	chatWindowsMu.Lock()
	delete(chatWindows, chatWindow)
	chatWindowsMu.Unlock()
	beeWindow := &mygo.Window{}
	beeWindowsMu.Lock()
	beeWindows["flyout-test"] = &beeWindowEntry{win: beeWindow, state: chat}
	beeWindowsMu.Unlock()
	t.Cleanup(func() { beeWindowsMu.Lock(); delete(beeWindows, "flyout-test"); beeWindowsMu.Unlock() })
	if flyoutHostWindow(host) != beeWindow {
		t.Fatal("子代理窗口未找到")
	}
	beeWindowsMu.Lock()
	delete(beeWindows, "flyout-test")
	beeWindowsMu.Unlock()
	tasksWindowMu.Lock()
	oldTaskWindow, oldTaskState := tasksWindow, tasksWindowState
	taskWindow := &mygo.Window{}
	tasksWindow, tasksWindowState = taskWindow, chat
	tasksWindowMu.Unlock()
	t.Cleanup(func() {
		tasksWindowMu.Lock()
		tasksWindow, tasksWindowState = oldTaskWindow, oldTaskState
		tasksWindowMu.Unlock()
	})
	if flyoutHostWindow(host) != taskWindow || flyoutHostWindow(other) != nil {
		t.Fatal("任务窗口上下文匹配错误")
	}
}

func setupPopoverFlyoutTest(t *testing.T) (*settingsWindowEntry, *swarmTierFlyoutCapture) {
	t.Helper()
	entry := &settingsWindowEntry{win: &mygo.Window{}}
	capture := &swarmTierFlyoutCapture{}
	settingsWindowMu.Lock()
	old := settingsWindow
	settingsWindow = entry
	settingsWindowMu.Unlock()
	oldRun, oldNew, oldDestroy, oldFocus, oldAnchor := flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutFocus, flyoutSetAnchor
	flyoutRunOnMain = func(fn func()) { fn() }
	flyoutNew = func(o mygo.FlyoutOptions, close func(*mygo.CloseEvent), closed func()) *mygo.Window {
		capture.options = append(capture.options, o)
		capture.closes = append(capture.closes, close)
		capture.closed = append(capture.closed, closed)
		return &mygo.Window{}
	}
	flyoutDestroy = func(w *mygo.Window) { capture.destroyedWindows = append(capture.destroyedWindows, w) }
	flyoutFocus = func(*mygo.Window) { capture.focused++ }
	flyoutSetAnchor = func(_ *mygo.Window, r mygo.Rectangle) { capture.anchors = append(capture.anchors, r) }
	t.Cleanup(func() {
		flyoutRunOnMain, flyoutNew, flyoutDestroy, flyoutFocus, flyoutSetAnchor = oldRun, oldNew, oldDestroy, oldFocus, oldAnchor
		settingsWindowMu.Lock()
		settingsWindow = old
		settingsWindowMu.Unlock()
		appFlyoutPopoverMu.Lock()
		for k := range appFlyoutPopovers {
			if k.host == entry.ctx {
				delete(appFlyoutPopovers, k)
			}
		}
		clear(appFlyoutHeights)
		appFlyoutPopoverMu.Unlock()
	})
	return entry, capture
}

func popoverTestView(t *testing.T, host *ui.Context, key string) func() {
	t.Helper()
	appFlyoutPopoverMu.Lock()
	defer appFlyoutPopoverMu.Unlock()
	entry := appFlyoutPopovers[appFlyoutPopoverKey{host, key}]
	if entry == nil || entry.render == nil {
		t.Fatal("浮层视图不存在")
	}
	return entry.render
}

func TestAppFlyoutPopoverSurvivesRemount(t *testing.T) {
	settings, capture := setupPopoverFlyoutTest(t)
	const key = "remount-popover"
	open := ui.NewSignal(true)
	width := ui.NewSignal(100)
	dismissed := 0
	var anchor ui.Element
	host := ui.NewTester(func() {
		settings.ctx = ui.Current()
		ui.Dynamic(func() {
			w := width.Get()
			anchor = ui.ButtonBase().Style(style.Width(float32(w)), style.Height(30))
			appFlyoutPopover(key, anchor, open, func() { dismissed = w }, appFlyoutProps{Width: 120}, func() {
				ui.Text(fmt.Sprintf("内容 %d", w))
			})
		})
	}, 400, 300)
	host.Frame()
	k := appFlyoutPopoverKey{settings.ctx, key}
	appFlyoutPopoverMu.Lock()
	before := appFlyoutPopovers[k]
	appFlyoutPopoverMu.Unlock()
	if before == nil || before.window == nil || len(capture.options) != 1 {
		t.Fatal("首次挂载未创建原生浮窗")
	}
	window := before.window
	menu := ui.NewTester(popoverTestView(t, settings.ctx, key), 120, 200)
	if !hasText(menu, "内容 100") {
		t.Fatal("浮窗未渲染首次挂载的内容")
	}

	// Dynamic 先挂载新组件，再卸载旧组件。
	width.Set(140)
	host.Frame()
	menu.Frame()
	appFlyoutPopoverMu.Lock()
	after := appFlyoutPopovers[k]
	appFlyoutPopoverMu.Unlock()
	if after != before || after.window != window || len(capture.options) != 1 || len(capture.destroyedWindows) != 0 {
		t.Fatal("同 key 重建后应保留原条目和窗口")
	}
	if !hasText(menu, "内容 140") || hasText(menu, "内容 100") {
		t.Fatal("现有浮窗未更新为新挂载的内容")
	}
	wantAnchor, _ := flyoutAnchor(anchor.Bounds(), settings.ctx.Zoom())
	if n := len(capture.anchors); n == 0 || capture.anchors[n-1] != wantAnchor || wantAnchor == capture.options[0].Anchor {
		t.Fatalf("重建后锚点更新记录: %v，预期最后一个锚点: %+v", capture.anchors, wantAnchor)
	}

	capture.closed[0]()
	host.Frame()
	if open.Peek() || dismissed != 140 {
		t.Fatal("原生窗口关闭时未通知新挂载的组件")
	}
	assertReactiveClean(t, host, "flyout.go", "flyout_test.go")
	assertReactiveClean(t, menu, "flyout.go", "flyout_test.go")
}

func TestAppFlyoutPopoverCleanupClosesOwn(t *testing.T) {
	settings, capture := setupPopoverFlyoutTest(t)
	const key = "cleanup-own-popover"
	show, open := ui.NewSignal(true), ui.NewSignal(true)
	host := ui.NewTester(func() {
		settings.ctx = ui.Current()
		ui.Show(show, func() {
			anchor := ui.ButtonBase().Style(style.Width(100), style.Height(30))
			appFlyoutPopover(key, anchor, open, nil, appFlyoutProps{Width: 120}, func() {})
		})
	}, 400, 300)
	host.Frame()
	k := appFlyoutPopoverKey{settings.ctx, key}
	appFlyoutPopoverMu.Lock()
	entry := appFlyoutPopovers[k]
	appFlyoutPopoverMu.Unlock()
	if entry == nil || entry.window == nil || len(capture.options) != 1 {
		t.Fatal("首次挂载未创建原生浮窗")
	}
	window := entry.window

	show.Set(false)
	host.Frame()
	appFlyoutPopoverMu.Lock()
	_, exists := appFlyoutPopovers[k]
	appFlyoutPopoverMu.Unlock()
	if exists || len(capture.destroyedWindows) != 1 || capture.destroyedWindows[0] != window {
		t.Fatal("卸载后应删除条目并销毁所属窗口一次")
	}
	assertReactiveClean(t, host, "flyout.go", "flyout_test.go")
}

func TestAppFlyoutPopoverIgnoresStaleWatch(t *testing.T) {
	settings, capture := setupPopoverFlyoutTest(t)
	const key = "stale-watch-popover"
	oldOpen, newOpen := ui.NewSignal(true), ui.NewSignal(false)
	host := ui.NewTester(func() {
		settings.ctx = ui.Current()
		oldAnchor := ui.ButtonBase().Style(style.Width(100), style.Height(30))
		appFlyoutPopover(key, oldAnchor, oldOpen, nil, appFlyoutProps{Width: 120}, func() {})
		newAnchor := ui.ButtonBase().Style(style.Width(100), style.Height(30))
		appFlyoutPopover(key, newAnchor, newOpen, nil, appFlyoutProps{Width: 120}, func() {})
	}, 400, 300)
	host.Frame()
	if len(capture.options) != 1 {
		t.Fatal("首次挂载未创建原生浮窗")
	}

	newOpen.Set(true)
	host.Frame()
	oldOpen.Set(false)
	host.Frame()
	appFlyoutPopoverMu.Lock()
	entry := appFlyoutPopovers[appFlyoutPopoverKey{settings.ctx, key}]
	appFlyoutPopoverMu.Unlock()
	if entry == nil || entry.window == nil || len(capture.options) != 1 || len(capture.destroyedWindows) != 0 {
		t.Fatal("旧挂载的关闭信号影响了新挂载的浮窗")
	}
	newOpen.Set(false)
	host.Frame()
	if len(capture.destroyedWindows) != 1 {
		t.Fatal("当前挂载的关闭信号未销毁窗口")
	}
	assertReactiveClean(t, host, "flyout.go", "flyout_test.go")
}

func TestFlyoutComposerKeysAreIndependent(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	mainKey := composerKeyPrefix(&chatState{}, "lead") + "model-popover"
	beeKey := composerKeyPrefix(&chatState{embeddedBee: true}, "bee") + "model-popover"
	mainOpen, beeOpen := ui.NewSignal(true), ui.NewSignal(false)
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		mainAnchor := ui.ButtonBase().Key("main-anchor").Style(style.Width(100), style.Height(30))
		appFlyoutPopover(mainKey, mainAnchor, mainOpen, nil, appFlyoutProps{Width: 120}, func() {})
		beeAnchor := ui.ButtonBase().Key("bee-anchor").Style(style.Width(100), style.Height(30))
		appFlyoutPopover(beeKey, beeAnchor, beeOpen, nil, appFlyoutProps{Width: 120}, func() {})
	}, 400, 300)
	host.Frame()
	host.Frame()
	appFlyoutPopoverMu.Lock()
	openEntry := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, mainKey}]
	appFlyoutPopoverMu.Unlock()
	if openEntry == nil || len(capture.options) != 1 || len(capture.destroyedWindows) != 0 {
		t.Fatal("关闭子代理浮层不应销毁主输入框浮层")
	}
}

func TestFlyoutPopoverLifecycle(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	open := ui.NewSignal(false)
	version := ui.NewSignal(1)
	dismissed, dismissCount := 0, 0
	var trigger ui.Element
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		trigger = ui.ButtonBase().Key("trigger").Label("打开").Style(style.Width(100), style.Height(30)).OnClick(func() { open.Set(true) })
		appFlyoutPopover("test-popover", trigger, open, func() { dismissed = version.Peek(); dismissCount++ }, appFlyoutProps{Width: 120}, func() {
			ui.Dynamic(func() {
				if version.Get() == 1 {
					ui.Text("旧内容")
				} else {
					ui.Text("新内容")
				}
			})
		})
	}, 400, 300)
	host.SetZoom(1.3)
	host.Frame()
	if err := host.Click("打开"); err != nil {
		t.Fatal(err)
	}
	if len(capture.options) != 1 {
		t.Fatalf("窗口数: %d", len(capture.options))
	}
	o := capture.options[0]
	r, _ := flyoutAnchor(trigger.Bounds(), 1.3)
	if o.Parent != entry.win || o.Anchor != r || !o.FitContent || o.Popover || !o.Focusable || capture.closes[0] != nil {
		t.Fatalf("窗口参数: %+v, 锚点: %+v", o, r)
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "test-popover"), 120, 200)
	menu.Frame()
	if len(capture.anchors) != 0 {
		t.Fatalf("锚点异常: %v", capture.anchors)
	}
	menu.Frame()
	if host.FrameRequested() {
		t.Fatal("浮层重绘不应触发宿主重绘")
	}
	open.Set(false)
	host.Frame()
	if len(capture.destroyedWindows) != 1 {
		t.Fatal("关闭时未销毁")
	}
	open.Set(true)
	host.Frame()
	if len(capture.options) != 2 {
		t.Fatal("重新打开失败")
	}
	capture.closed[0]()
	host.Frame()
	if dismissed != 0 || !open.Peek() || len(capture.options) != 2 {
		t.Fatal("旧窗口关闭影响新窗口")
	}
	// 更新版本信号后，关闭事件必须调用最新版本。
	version.Set(2)
	host.Frame()
	menu = ui.NewTester(popoverTestView(t, entry.ctx, "test-popover"), 120, 200)
	if !hasText(menu, "新内容") {
		t.Fatal("浮层未使用最新内容")
	}
	capture.closed[1]()
	if dismissed != 0 || !open.Peek() || capture.focused != 1 || !host.FrameRequested() {
		t.Fatal("关闭回调不应在宿主帧外执行")
	}
	host.Frame()
	host.Frame()
	if dismissed != 2 || dismissCount != 1 || open.Peek() || len(capture.options) != 2 {
		t.Fatal("关闭事件未通知宿主或恢复焦点")
	}
}

func TestFlyoutPopoverClosesWhenHostUnmounts(t *testing.T) {
	t.Run("宿主卸载", func(t *testing.T) {
		entry, capture := setupPopoverFlyoutTest(t)
		show, open := ui.NewSignal(true), ui.NewSignal(false)
		host := ui.NewTester(func() {
			entry.ctx = ui.Current()
			ui.Show(show, func() {
				trigger := ui.ButtonBase().Key("trigger").Label("打开").Style(style.Width(100), style.Height(30)).OnClick(func() { open.Set(true) })
				appFlyoutPopover("test-popover", trigger, open, nil, appFlyoutProps{Width: 120}, func() {})
			})
		}, 400, 300)
		host.Frame()
		if err := host.Click("打开"); err != nil {
			t.Fatal(err)
		}
		if len(capture.options) != 1 {
			t.Fatalf("窗口数: %d", len(capture.options))
		}
		show.Set(false)
		host.Frame()
		host.Frame()
		appFlyoutPopoverMu.Lock()
		_, exists := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "test-popover"}]
		appFlyoutPopoverMu.Unlock()
		if len(capture.destroyedWindows) != 1 || exists {
			t.Fatalf("卸载后销毁窗口数: %d，条目存在: %t", len(capture.destroyedWindows), exists)
		}
	})
	t.Run("切换浮层键", func(t *testing.T) {
		entry, capture := setupPopoverFlyoutTest(t)
		key, open := ui.NewSignal("session-one"), ui.NewSignal(false)
		host := ui.NewTester(func() {
			entry.ctx = ui.Current()
			ui.Dynamic(func() {
				k := key.Get()
				trigger := ui.ButtonBase().Key("trigger").Label("打开").Style(style.Width(100), style.Height(30)).OnClick(func() { open.Set(true) })
				appFlyoutPopover(k, trigger, open, nil, appFlyoutProps{Width: 120}, func() {})
			})
		}, 400, 300)
		host.Frame()
		if err := host.Click("打开"); err != nil {
			t.Fatal(err)
		}
		if len(capture.options) != 1 {
			t.Fatalf("窗口数: %d", len(capture.options))
		}
		key.Set("session-two")
		host.Frame()
		host.Frame()
		appFlyoutPopoverMu.Lock()
		_, oldExists := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "session-one"}]
		newEntry := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "session-two"}]
		appFlyoutPopoverMu.Unlock()
		if len(capture.options) != 2 || len(capture.destroyedWindows) != 1 || oldExists || newEntry == nil || newEntry.window == nil {
			t.Fatalf("切换后创建窗口数: %d，销毁窗口数: %d，旧条目存在: %t，新条目: %v", len(capture.options), len(capture.destroyedWindows), oldExists, newEntry)
		}
	})
}

func TestFlyoutPopoverDismissWithoutCallback(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	open := ui.NewSignal(true)
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		trigger := ui.ButtonBase().Key("trigger").Label("锚点").Style(style.Width(100), style.Height(30))
		appFlyoutPopover("nil-dismiss", trigger, open, nil, appFlyoutProps{Width: 120}, func() { ui.Text("内容") })
	}, 400, 300)
	host.Frame()
	if len(capture.options) != 1 {
		t.Fatal("未创建浮层")
	}
	capture.closed[0]()
	if !open.Peek() || !host.FrameRequested() {
		t.Fatal("关闭应等待宿主帧写回")
	}
	host.Frame()
	host.Frame()
	if open.Peek() || len(capture.options) != 1 {
		t.Fatal("关闭未写回或浮层重新创建")
	}
}

func TestFlyoutPopoverNestedLifecycle(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	parentOpen, childOpen := ui.NewSignal(true), ui.NewSignal(true)
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		anchor := ui.ButtonBase().Key("parent-anchor").Style(style.Width(100), style.Height(30))
		appFlyoutPopover("parent", anchor, parentOpen, nil, appFlyoutProps{Width: 150}, func() {
			anchor := ui.ButtonBase().Key("child-anchor").Style(style.Width(80), style.Height(30))
			appFlyoutPopover("child", anchor, childOpen, nil, appFlyoutProps{Width: 100}, func() { ui.Text("子浮层") })
		})
	}, 300, 300)
	host.Frame()
	parent := ui.NewTester(popoverTestView(t, entry.ctx, "parent"), 150, 200)
	parent.Frame()
	parent.Frame()
	if len(capture.options) != 2 {
		t.Fatalf("浮层数量: %d", len(capture.options))
	}
	appFlyoutPopoverMu.Lock()
	parentWindow := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "parent"}].window
	var childWindow *mygo.Window
	for _, e := range appFlyoutPopovers {
		if e.parent == parentWindow {
			childWindow = e.window
		}
	}
	appFlyoutPopoverMu.Unlock()
	if capture.options[1].Parent != parentWindow || childWindow == nil {
		t.Fatal("子浮层父窗口错误")
	}
	capture.closed[1]()
	parent.Frame()
	if childOpen.Peek() || !parentOpen.Peek() || capture.focused != 1 {
		t.Fatal("子浮层关闭后应恢复父浮层焦点")
	}
	childOpen.Set(true)
	parent.Frame()
	if len(capture.options) != 3 || capture.options[2].Parent != parentWindow {
		t.Fatal("重新打开子浮层后应创建一个新窗口")
	}
	appFlyoutPopoverMu.Lock()
	for _, e := range appFlyoutPopovers {
		if e.parent == parentWindow {
			childWindow = e.window
		}
	}
	appFlyoutPopoverMu.Unlock()
	parentOpen.Set(false)
	host.Frame()
	if len(capture.destroyedWindows) != 2 || capture.destroyedWindows[0] != childWindow || capture.destroyedWindows[1] != parentWindow {
		t.Fatalf("销毁顺序错误: %v", capture.destroyedWindows)
	}
}

func TestFlyoutSessionStats(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	s := &chatState{}
	t.Cleanup(func() { setSessionStatsOpen(s, false) })
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		renderSessionStatsButton(s, "thread", "test")
	}, 400, 300)
	if err := host.Click("会话统计"); err != nil {
		t.Fatal(err)
	}
	if len(capture.options) != 1 || capture.options[0].Content == nil {
		t.Fatal("未创建会话统计窗口")
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "test-stats-popover"), 330, 300)
	if !hasText(menu, "暂无统计数据") {
		t.Fatalf("缺少统计内容: %v", menu.Texts())
	}
}

// TestFlyoutSessionStatsTicksAndStopsNative 验证原生独立窗口里，宿主不出新帧、
// 仅内容窗口自身时钟推进时总用时逐秒增长；主轮完成后冻结且不再续帧；
// 关闭后内容不再渲染也不再调度（用 FrameRequested 观察，不单靠文本不变）。
func TestFlyoutSessionStatsTicksAndStopsNative(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	var s *chatState
	renders := 0
	t.Cleanup(func() { setSessionStatsOpen(s, false) })
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		if s == nil {
			s, _ = newSessionStatsLiveFixture()
		}
		renderSessionStatsButton(s, "t1", "test")
	}, 400, 300)
	if err := host.Click("会话统计"); err != nil {
		t.Fatal(err)
	}
	if len(capture.options) != 1 {
		t.Fatal("未创建会话统计窗口")
	}
	view := popoverTestView(t, entry.ctx, "test-stats-popover")
	anchored := false
	var menuCtx *ui.Context
	menu := ui.NewTester(func() {
		c := ui.Current()
		menuCtx = c
		renders++
		if !anchored {
			anchored = true
			// 内容窗口与宿主是两套时钟：把运行轮起点重新对齐到内容窗口的整秒，避免跨秒边界漂移。
			start := c.Now().Truncate(time.Second).Add(-5 * time.Second).Format(time.RFC3339Nano)
			s.mu.Lock()
			for i := range s.messages {
				if s.messages[i].TurnIndex != 3 {
					continue
				}
				if s.messages[i].CreatedAt != "" {
					s.messages[i].CreatedAt = start
				}
				if s.messages[i].TurnStartedAt != "" {
					s.messages[i].TurnStartedAt = start
				}
			}
			s.mu.Unlock()
		}
		view()
	}, 330, 400)
	if !hasExactText(menu, "1m 05s") {
		t.Fatalf("总用时应含历史累计与当前轮: %v", menu.Texts())
	}
	for secs := 6; secs <= 7; secs++ {
		menu.Advance(time.Second)
		if !hasExactText(menu, fmt.Sprintf("1m %02ds", secs)) {
			t.Fatalf("宿主无新帧时内容窗口应自行读秒到 1m %02ds: %v", secs, menu.Texts())
		}
	}
	// 主轮完成：统计冻结，不再续帧（FrameRequested 不含 After 定时器）。
	s.mu.Lock()
	done := menuCtx.Now().Add(-time.Second)
	s.messages[6].TurnStatus = "completed"
	s.messages[6].TurnCompletedAt = done.Format(time.RFC3339Nano)
	s.mu.Unlock()
	s.publishTimeline()
	menu.Frame()
	if !hasExactText(menu, "1m 06s") {
		t.Fatalf("主轮完成后应冻结在 1m 06s: %v", menu.Texts())
	}
	before := renders
	menu.Advance(2 * time.Second)
	if renders != before || menu.FrameRequested() {
		t.Fatalf("终态不应再续帧: %d -> %d", before, renders)
	}
	if !hasExactText(menu, "1m 06s") {
		t.Fatalf("终态不应再读秒: %v", menu.Texts())
	}
	// 关闭浮层：宿主帧销毁窗口；强制再渲染一帧，内容被 active 守卫拦住，不再调度。
	if err := host.Click("会话统计"); err != nil {
		t.Fatal(err)
	}
	if len(capture.destroyedWindows) != 1 {
		t.Fatalf("关闭后应销毁窗口: %v", capture.destroyedWindows)
	}
	menu.Frame()
	if hasText(menu, "总用时") {
		t.Fatalf("关闭后内容不应再渲染: %v", menu.Texts())
	}
	if menu.FrameRequested() {
		t.Fatal("关闭后不应继续调度")
	}
	before = renders
	menu.Advance(3 * time.Second)
	if renders != before || menu.FrameRequested() {
		t.Fatalf("关闭后仍在渲染或调度: %d -> %d", before, renders)
	}
}

// TestFlyoutSessionStatsFallbackTicksAndStops 验证无原生宿主时 fallback 浮层的
// 打开读秒与关闭停止：起点 0 秒也安排刷新，关闭后内容消失且宿主不再续帧。
// 用减少动效运行：既验证读秒不受 ReduceMotion 影响，也避免浮层升起动画移动 After 相位；
// 正常动效下的读秒由浮层内容测试覆盖。
func TestFlyoutSessionStatsFallbackTicksAndStops(t *testing.T) {
	setAppReduceMotion(t, true)
	var s *chatState
	tt := ui.NewTesterWith(func() {
		c := ui.Current()
		if s == nil {
			s = &chatState{selectedThreadID: "t1", threads: []Thread{{ID: "t1", IsRunning: true}}}
			start := c.Now().Truncate(time.Second).Format(time.RFC3339Nano)
			s.messages = []Message{{Role: "user", TurnIndex: 1, CreatedAt: start}}
		}
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderSessionStatsButton(s, "t1", "fb")
		})
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	t.Cleanup(func() { setSessionStatsOpen(s, false) })
	if err := tt.Click("会话统计"); err != nil {
		t.Fatal(err)
	}
	if !hasExactText(tt, "0s") {
		t.Fatalf("fallback 打开后应从 0s 读秒: %v", tt.Texts())
	}
	tt.Advance(2 * time.Second)
	if !hasExactText(tt, "2s") {
		t.Fatalf("fallback 应从 0s 逐秒读秒: %v", tt.Texts())
	}
	if err := tt.Click("会话统计"); err != nil {
		t.Fatal(err)
	}
	if sessionStatsOpen(s) || hasText(tt, "总用时") {
		t.Fatalf("再次点击应关闭浮层: open=%v %v", sessionStatsOpen(s), tt.Texts())
	}
	tt.Advance(3 * time.Second)
	if tt.FrameRequested() {
		t.Fatal("关闭后宿主不应继续调度")
	}
	if hasText(tt, "总用时") {
		t.Fatalf("关闭后内容不应再出现: %v", tt.Texts())
	}
}

func TestFlyoutAutomationProject(t *testing.T) {
	setAppReduceMotion(t, true)
	t.Setenv("MCODE_DATA", t.TempDir())
	entry, capture := setupPopoverFlyoutTest(t)
	s, view := buildTasksRoot(nil, WithTasksWindowMode("automations"))
	defer s.close()
	s.projects = []Project{{ID: "p1", Name: "项目一"}, {ID: "p2", Name: "项目二"}}
	tasksWindowMu.Lock()
	oldWindow, oldState := tasksWindow, tasksWindowState
	tasksWindow, tasksWindowState = entry.win, s
	tasksWindowMu.Unlock()
	t.Cleanup(func() {
		tasksWindowMu.Lock()
		tasksWindow, tasksWindowState = oldWindow, oldState
		tasksWindowMu.Unlock()
	})
	host := ui.NewTester(view, 1140, 720)
	host.Frame()
	entry.ctx = s.uiContext()
	// 让任务窗口而非测试设置窗口匹配宿主。
	settingsWindowMu.Lock()
	settingsWindow = nil
	settingsWindowMu.Unlock()
	trigger, ok := host.AccessByRole(ui.RoleButton, "新建自动化")
	if !ok || trigger.Bounds.Y >= TasksToolbarHeight {
		t.Fatalf("找不到顶栏新建自动化按钮: %+v", trigger)
	}
	host.ClickAt(trigger.Bounds.Center())
	if len(capture.options) != 1 || capture.options[0].Parent != entry.win || capture.options[0].Content == nil {
		t.Fatal("未创建任务窗口项目浮层")
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "automation-choose-project"), 320, 300)
	if !hasText(menu, "项目二") {
		t.Fatalf("缺少项目: %v", menu.Texts())
	}
	if err := menu.Click("项目二"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	as := getAutomationState(s)
	if as.chooseProjectOpen || !as.editorOpen || as.editorProjectID != "p2" || len(capture.destroyedWindows) != 1 {
		t.Fatal("选择项目后未关闭浮层或打开编辑器")
	}
}

func TestFlyoutPopoverFallback(t *testing.T) {
	open := ui.NewSignal(true)
	host := ui.NewTester(func() {
		trigger := ui.ButtonBase().Key("trigger").Label("锚点").Style(style.Width(100), style.Height(30))
		appFlyoutPopover("fallback", trigger, open, nil, appFlyoutProps{Width: 120}, func() { ui.Text("退回内容") })
	}, 400, 300)
	host.Frame()
	if !hasText(host, "退回内容") {
		t.Fatalf("窗口内浮层不存在: %v", host.Texts())
	}
}

func TestFlyoutDiffTurnMenu(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	s := &chatState{}
	dp := getDiffPanelState(s)
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		renderDiffTurnSelector(s, dp, ThreadDiff{Turns: []DiffTurn{{TurnID: "one", Index: 0, HasChanges: true}}}, "")
	}, 400, 300)
	if err := host.Click("整个会话"); err != nil {
		t.Fatal(err)
	}
	if len(capture.options) != 1 {
		t.Fatalf("窗口数: %d", len(capture.options))
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "diff-turn-popover"), 120, 200)
	if !hasText(menu, "第 1 轮") {
		t.Fatalf("缺少轮次: %v", menu.Texts())
	}
	if err := menu.Click("整个会话"); err != nil {
		t.Fatal(err)
	}
	if len(capture.destroyedWindows) != 1 {
		t.Fatal("选择后未关闭")
	}
}

func TestFlyoutNewThreadProjectMenu(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	entry, capture := setupPopoverFlyoutTest(t)
	s := &chatState{closed: true, projects: []Project{{ID: "p1", Name: "项目Alpha"}, {ID: "p2", Name: "项目Beta"}}, threads: []Thread{{ID: "t1", ProjectID: "p1"}}, threadsByProj: map[string][]Thread{"p2": {{ID: "t2"}}}}
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		renderNewThreadPrompt(s, "t1")
	}, 800, 400)
	if err := host.Click("切换项目"); err != nil {
		t.Fatalf("%v: %v", err, host.Texts())
	}
	if len(capture.options) != 1 {
		t.Fatalf("窗口数: %d", len(capture.options))
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, "chat-new-thread-project-popover"), 320, 300)
	if !hasText(menu, "项目Beta") {
		t.Fatalf("缺少项目: %v", menu.Texts())
	}
	if err := menu.Click("项目Beta"); err != nil {
		t.Fatal(err)
	}
	if len(capture.destroyedWindows) != 1 {
		t.Fatal("选择后未关闭")
	}
}

func TestAppFlyoutReopensAtLastFitHeight(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	const key = "reopen-fit-height-popover"
	t.Cleanup(func() {
		appFlyoutPopoverMu.Lock()
		delete(appFlyoutHeights, key)
		appFlyoutPopoverMu.Unlock()
	})
	open := ui.NewSignal(true)
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		anchor := ui.ButtonBase().Key("anchor").Style(style.Width(100), style.Height(30))
		appFlyoutPopover(key, anchor, open, nil, appFlyoutProps{Width: 120}, func() {
			ui.Text("内容")
		})
	}, 400, 300)
	host.Frame()
	if len(capture.options) != 1 || capture.options[0].Content == nil {
		t.Fatalf("首次打开未创建浮层: %+v", capture.options)
	}
	if capture.options[0].Height != 0 {
		t.Fatalf("首次打开应使用默认高度 0，实际: %d", capture.options[0].Height)
	}
	menu := ui.NewTester(popoverTestView(t, entry.ctx, key), 120, 189)
	menu.Frame()
	open.Set(false)
	host.Frame()
	if len(capture.destroyedWindows) != 1 {
		t.Fatalf("关闭时应销毁窗口，实际: %d", len(capture.destroyedWindows))
	}
	open.Set(true)
	host.Frame()
	if len(capture.options) != 2 {
		t.Fatalf("再次打开未创建浮层，窗口数: %d", len(capture.options))
	}
	if capture.options[1].Height != 189 {
		t.Fatalf("再次打开应沿用上次实测高度 189，实际: %d", capture.options[1].Height)
	}
}

func TestFlyoutSiblingMutualExclusion(t *testing.T) {
	entry, capture := setupPopoverFlyoutTest(t)
	openA := ui.NewSignal(false)
	openB := ui.NewSignal(false)
	dismissA := 0
	host := ui.NewTester(func() {
		entry.ctx = ui.Current()
		anchorA := ui.ButtonBase().Key("anchor-a").Style(style.Width(100), style.Height(30))
		appFlyoutPopover("model-popover", anchorA, openA, func() { dismissA++ }, appFlyoutProps{Width: 120}, func() {
			ui.Text("A")
		})
		anchorB := ui.ButtonBase().Key("anchor-b").Style(style.Width(100), style.Height(30))
		appFlyoutPopover("stats-popover", anchorB, openB, nil, appFlyoutProps{Width: 120}, func() {
			ui.Text("B")
		})
	}, 400, 300)
	host.Frame()

	openA.Set(true)
	host.Frame()
	if len(capture.options) != 1 {
		t.Fatalf("打开第一个浮窗后应创建 1 个窗口，实际: %d", len(capture.options))
	}
	appFlyoutPopoverMu.Lock()
	winA := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "model-popover"}].window
	appFlyoutPopoverMu.Unlock()
	if winA == nil {
		t.Fatal("第一个浮窗窗口句柄为空")
	}

	openB.Set(true)
	host.Frame()
	host.Frame()
	if len(capture.options) != 2 {
		t.Fatalf("打开第二个浮窗后应共创建 2 个窗口，实际: %d", len(capture.options))
	}
	if len(capture.destroyedWindows) != 1 || capture.destroyedWindows[0] != winA {
		t.Fatalf("打开同级新浮窗应销毁旧浮窗: got %v, want [%v]", capture.destroyedWindows, winA)
	}
	if openA.Peek() {
		t.Fatal("打开同级新浮窗后旧浮窗 open 信号应复位为 false")
	}
	if dismissA != 1 {
		t.Fatalf("旧浮窗 onDismiss 应触发 1 次，实际: %d", dismissA)
	}
	if !openB.Peek() {
		t.Fatal("新浮窗 open 信号应保持为 true")
	}
	appFlyoutPopoverMu.Lock()
	_, hasA := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "model-popover"}]
	entryB := appFlyoutPopovers[appFlyoutPopoverKey{entry.ctx, "stats-popover"}]
	appFlyoutPopoverMu.Unlock()
	if hasA || entryB == nil || entryB.window == nil {
		t.Fatalf("appFlyoutPopovers 应仅保留第二个浮窗: hasA=%v entryB=%+v", hasA, entryB)
	}
	assertReactiveClean(t, host, "flyout")
}
