package mcodeui

import (
	"math"
	"sync"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appFlyout 的字段由调用方的锁保护；返回的操作必须在解锁后执行。

// 测试替换此边界，避免创建原生窗口和依赖事件循环。
var flyoutRunOnMain = mygo.RunOnMain
var flyoutNew = func(opts mygo.FlyoutOptions, onClose func(*mygo.CloseEvent), onClosed func()) *mygo.Window {
	w := mygo.NewFlyout(opts)
	if onClose != nil {
		w.OnClose(onClose)
	}
	w.OnClosed(onClosed)
	return w
}
var flyoutDestroy = func(w *mygo.Window) { w.Destroy() }
var flyoutFocus = func(w *mygo.Window) { w.Show(); w.Focus() }
var flyoutSetAnchor = func(w *mygo.Window, r mygo.Rectangle) { w.SetAnchor(r) }

// flyoutHostWindow 返回 host 这个渲染上下文所在的窗口：浮窗自己的窗口优先，其次是设置、会话、bee 与任务窗口。
// 1.0 没有 ui.Services，窗口用它的 *ui.Context（ui.Current()）标识。
func flyoutHostWindow(host *ui.Context) *mygo.Window {
	if host == nil {
		return nil
	}
	appFlyoutPopoverMu.Lock()
	var flyoutWindow *mygo.Window
	for _, entry := range appFlyoutPopovers {
		if entry.host == host && entry.window != nil {
			flyoutWindow = entry.window
			break
		}
	}
	appFlyoutPopoverMu.Unlock()
	if flyoutWindow != nil && !flyoutWindow.IsDestroyed() {
		return flyoutWindow
	}
	settingsWindowMu.Lock()
	var w *mygo.Window
	if settingsWindow != nil && settingsWindow.ctx == host {
		w = settingsWindow.win
	}
	settingsWindowMu.Unlock()
	if w != nil && !w.IsDestroyed() {
		return w
	}
	chatWindowsMu.RLock()
	chats := make(map[*mygo.Window]*chatState, len(chatWindows))
	for win, chat := range chatWindows {
		chats[win] = chat
	}
	chatWindowsMu.RUnlock()
	for win, chat := range chats {
		if win != nil && chat != nil && chat.uiContext() == host && !win.IsDestroyed() {
			return win
		}
	}
	beeWindowsMu.Lock()
	bees := make([]beeWindowEntry, 0, len(beeWindows))
	for _, entry := range beeWindows {
		if entry != nil {
			bees = append(bees, *entry)
		}
	}
	beeWindowsMu.Unlock()
	for _, entry := range bees {
		if entry.win != nil && entry.state != nil && entry.state.uiContext() == host && !entry.win.IsDestroyed() {
			return entry.win
		}
	}
	tasksWindowMu.Lock()
	taskWin, taskState := tasksWindow, tasksWindowState
	tasksWindowMu.Unlock()
	if taskWin != nil && taskState != nil && taskState.uiContext() == host && !taskWin.IsDestroyed() {
		return taskWin
	}
	return nil
}

func flyoutAnchor(bounds ui.Rect, zoom float32) (mygo.Rectangle, bool) {
	if bounds.W <= 0 || bounds.H <= 0 || zoom <= 0 {
		return mygo.Rectangle{}, false
	}
	x := int(math.Floor(float64(bounds.X * zoom)))
	y := int(math.Floor(float64(bounds.Y * zoom)))
	right := int(math.Ceil(float64((bounds.X + bounds.W) * zoom)))
	bottom := int(math.Ceil(float64((bounds.Y + bounds.H) * zoom)))
	return mygo.Rectangle{X: x, Y: y, Width: right - x, Height: bottom - y}, true
}

type appFlyout struct {
	window       *mygo.Window
	closedWindow *mygo.Window
	anchor       mygo.Rectangle
	creating     bool
	host         *ui.Context // 浮窗自己窗口的上下文，浮窗里再开的浮层靠它找到宿主窗口
	generation   uint64
}

// updateLocked 更新锚点，并返回需要在解锁后执行的操作。
func (f *appFlyout) updateLocked(mu *sync.Mutex, anchor mygo.Rectangle, create func()) func() {
	if f.window == nil && !f.creating {
		f.anchor, f.creating = anchor, true
		gen := f.generation
		return func() {
			flyoutRunOnMain(func() {
				mu.Lock()
				valid := f.generation == gen && f.creating
				mu.Unlock()
				if valid {
					create()
				}
			})
		}
	}
	if f.anchor == anchor {
		return nil
	}
	f.anchor = anchor
	w := f.window
	if w == nil {
		return nil
	}
	return func() {
		flyoutRunOnMain(func() {
			mu.Lock()
			valid := f.window == w && f.anchor == anchor
			mu.Unlock()
			if valid {
				flyoutSetAnchor(w, anchor)
			}
		})
	}
}

// create 在主线程执行；调用方先检查会话有效性。
func (f *appFlyout) create(mu *sync.Mutex, opts mygo.FlyoutOptions, onClose func(*mygo.CloseEvent), onClosed func()) {
	mu.Lock()
	if !f.creating {
		mu.Unlock()
		return
	}
	gen, anchor := f.generation, f.anchor
	opts.Anchor = anchor
	mu.Unlock()
	var identity struct {
		window *mygo.Window
		closed bool
	}
	w := flyoutNew(opts, onClose, func() {
		mu.Lock()
		if identity.window == nil {
			identity.closed = true
			mu.Unlock()
			return
		}
		valid := f.generation == gen && f.window == identity.window
		if valid {
			f.closedWindow = f.window
			f.window = nil
			f.host = nil
			f.generation++
		}
		mu.Unlock()
		if valid && onClosed != nil {
			onClosed()
		}
	})
	mu.Lock()
	identity.window = w
	valid := f.generation == gen && f.creating
	closed := identity.closed
	if valid && closed {
		f.creating = false
		f.host = nil
		f.generation++
	} else if valid {
		f.window, f.creating = w, false
	}
	latest := f.anchor
	mu.Unlock()
	if valid && closed && onClosed != nil {
		onClosed()
	} else if !valid && !closed && w != nil {
		flyoutDestroy(w)
	} else if valid && !closed && w != nil && latest != anchor {
		flyoutSetAnchor(w, latest)
	}
}

func (f *appFlyout) destroyLocked() func() {
	w := f.window
	f.window, f.creating, f.host = nil, false, nil
	f.generation++
	if w == nil {
		return nil
	}
	return func() { flyoutRunOnMain(func() { flyoutDestroy(w) }) }
}

func appFlyoutOptions(parent *mygo.Window, anchor mygo.Rectangle, width int) mygo.FlyoutOptions {
	return mygo.FlyoutOptions{Parent: parent, Anchor: anchor, Placement: mygo.PlacementBottomStart, Gap: int(Space1), Width: width, MaxWidth: width, FitContent: true, Focusable: true, Shadow: true, CornerRadius: int(RadiusMD)}
}

type appFlyoutProps struct {
	Width         int
	MaxHeight     int // 0 表示不设额外上限（仍受工作区限制）。
	Placement     mygo.Placement
	Background    *s.Color
	BackgroundFn  func() s.Color
	RiseY         float32 // 入场时内容从下方抬起的距离，0 表示只淡入。
	DisableScroll bool    // 为 true 时外层不包 ui.Scroll，由内容自行管理滚动与固定底栏。
}

type appFlyoutPopoverKey struct {
	host *ui.Context
	key  string
}

type appFlyoutPopoverEntry struct {
	appFlyout
	owner     *byte // 区分同一 key 的新旧挂载，非零大小保证指针不同。
	viewOwner *ui.Signal[*byte]
	parent    *mygo.Window
	open      *ui.Signal[bool]
	onDismiss func()
	view      func()
	props     appFlyoutProps
	render    func()
}

var appFlyoutPopoverMu sync.Mutex
var appFlyoutPopovers = make(map[appFlyoutPopoverKey]*appFlyoutPopoverEntry)
var appFlyoutHeights = make(map[string]int)

// isAppFlyoutServices 报告 host 是不是某个浮窗自己窗口的上下文。
func isAppFlyoutServices(host *ui.Context) bool {
	appFlyoutPopoverMu.Lock()
	defer appFlyoutPopoverMu.Unlock()
	for _, entry := range appFlyoutPopovers {
		if (entry.window != nil || entry.creating) && entry.host == host && host != nil {
			return true
		}
	}
	return false
}

func disposeFlyoutChildrenLocked(parent *mygo.Window) []func() {
	var actions []func()
	for k, child := range appFlyoutPopovers {
		if child.parent == parent {
			if child.window != nil {
				actions = append(actions, disposeFlyoutChildrenLocked(child.window)...)
			}
			delete(appFlyoutPopovers, k)
			if dispose := child.destroyLocked(); dispose != nil {
				actions = append(actions, dispose)
			}
		}
	}
	return actions
}

func closeAppFlyoutPopover(host *ui.Context, key string) {
	closeAppFlyoutPopoverOwned(host, key, nil)
}

func closeAppFlyoutPopoverOwned(host *ui.Context, key string, owner *byte) {
	k := appFlyoutPopoverKey{host: host, key: key}
	appFlyoutPopoverMu.Lock()
	entry := appFlyoutPopovers[k]
	if entry == nil || (owner != nil && entry.owner != owner) {
		appFlyoutPopoverMu.Unlock()
		return
	}
	var actions []func()
	var parent *mygo.Window
	if entry.window != nil {
		parent = entry.parent
		actions = append(actions, disposeFlyoutChildrenLocked(entry.window)...)
	}
	delete(appFlyoutPopovers, k)
	if dispose := entry.destroyLocked(); dispose != nil {
		actions = append(actions, dispose)
	}
	parentIsFlyout := false
	for _, e := range appFlyoutPopovers {
		if e.window == parent && parent != nil {
			parentIsFlyout = true
			break
		}
	}
	appFlyoutPopoverMu.Unlock()
	for _, action := range actions {
		action()
	}
	if parentIsFlyout && !parent.IsDestroyed() {
		flyoutRunOnMain(func() { flyoutFocus(parent) })
	}
}

// appFlyoutPopover 把 open 为真时的 fn 放进锚点旁的原生浮窗；找不到宿主窗口时退回应用内浮层。
// 必须在组件挂载时调用一次：open 变化由 ui.Watch 驱动，锚点位置变化在锚点重绘时同步，
// 宿主卸载时由 ui.OnCleanup 关闭浮窗。浮窗被用户关掉（点外部、失焦）时写回 open=false 并调用 onDismiss。
func appFlyoutPopover(key string, anchor ui.Element, open *ui.Signal[bool], onDismiss func(), props appFlyoutProps, fn func()) {
	c := ui.Current()
	parent := flyoutHostWindow(c)
	if parent == nil {
		appPopover(anchor, open, onDismiss, fn)
		return
	}
	k := appFlyoutPopoverKey{host: c, key: key}
	owner := new(byte)
	syncAnchor := func() {
		r, valid := flyoutAnchor(anchor.Bounds(), c.Zoom())
		if !valid {
			return
		}
		appFlyoutPopoverMu.Lock()
		entry := appFlyoutPopovers[k]
		if entry == nil || entry.owner != owner || entry.closedWindow != nil {
			appFlyoutPopoverMu.Unlock()
			return
		}
		action := entry.updateLocked(&appFlyoutPopoverMu, r, func() {
			createAppFlyoutWindow(c, parent, k, entry, r)
		})
		appFlyoutPopoverMu.Unlock()
		if action != nil {
			action()
		}
	}
	ui.OnCleanup(func() { closeAppFlyoutPopoverOwned(c, key, owner) })
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			closeAppFlyoutPopoverOwned(c, key, owner)
			return
		}
		type siblingDismiss struct {
			open      *ui.Signal[bool]
			onDismiss func()
		}
		var siblingActions []func()
		var siblingDismisses []siblingDismiss
		appFlyoutPopoverMu.Lock()
		for ok, oe := range appFlyoutPopovers {
			if ok.host != c || ok.key == key || oe.parent != parent {
				continue
			}
			if oe.window != nil {
				siblingActions = append(siblingActions, disposeFlyoutChildrenLocked(oe.window)...)
			}
			delete(appFlyoutPopovers, ok)
			if dispose := oe.destroyLocked(); dispose != nil {
				siblingActions = append(siblingActions, dispose)
			}
			// 同一宿主组件切换 key 时会复用同一个 open 信号：旧 key 卸载前不要把它写回 false。
			if oe.open != open {
				siblingDismisses = append(siblingDismisses, siblingDismiss{open: oe.open, onDismiss: oe.onDismiss})
			}
		}
		entry := appFlyoutPopovers[k]
		if entry == nil {
			entry = &appFlyoutPopoverEntry{parent: parent, viewOwner: ui.NewSignal(owner)}
			appFlyoutPopovers[k] = entry
		}
		entry.owner = owner
		entry.open, entry.onDismiss = open, onDismiss
		entry.view, entry.props = fn, props
		appFlyoutPopoverMu.Unlock()
		// 原生窗口只挂载一次，重建宿主时由此更新浮窗内容。
		entry.viewOwner.Set(owner)
		for _, action := range siblingActions {
			action()
		}
		for _, d := range siblingDismisses {
			if d.open != nil && d.open.Peek() {
				d.open.Set(false)
			}
			if d.onDismiss != nil {
				d.onDismiss()
			}
		}
		syncAnchor()
	})
	// 锚点尚未布局或之后移动时，重绘后的位置在这里同步到原生浮窗。
	anchor.DrawOver(func(*ui.Painter, ui.Rect) {
		if open.Peek() {
			syncAnchor()
		}
	})
}

// createAppFlyoutWindow 在 updateLocked 要求创建时建浮窗，并接好浮窗内容与关闭回调；在主线程执行。
func createAppFlyoutWindow(host *ui.Context, parent *mygo.Window, k appFlyoutPopoverKey, entry *appFlyoutPopoverEntry, r mygo.Rectangle) {
	key := k.key
	appFlyoutPopoverMu.Lock()
	p := entry.props
	cachedHeight := appFlyoutHeights[key]
	appFlyoutPopoverMu.Unlock()
	opts := appFlyoutOptions(parent, r, p.Width)
	// 窗口每次新建、首帧在测量前就显示，按上次实测高度创建才不会从默认 200 跳到内容高度。
	// shortcut: 首次打开仍从默认高度适配一次，mygo 支持显示前测量首帧后改用它
	if p.MaxHeight > 0 {
		opts.MaxHeight = p.MaxHeight
	}
	if cachedHeight > 0 {
		if p.MaxHeight > 0 && cachedHeight > p.MaxHeight {
			cachedHeight = p.MaxHeight
		}
		opts.Height = cachedHeight
	}
	if p.Placement != "" {
		opts.Placement = p.Placement
	}
	render := func() {
		fc := ui.Current()
		markFlyoutUIContext(fc)
		appFlyoutPopoverMu.Lock()
		active := appFlyoutPopovers[k] == entry
		p := entry.props
		if active {
			entry.host = fc
		}
		appFlyoutPopoverMu.Unlock()
		if !active {
			return
		}
		size := fc.Size()
		ui.Watch(func() float32 { return size.Get().Height }, func(h, _ float32) {
			height := int(math.Round(float64(h * fc.Zoom())))
			appFlyoutPopoverMu.Lock()
			if appFlyoutPopovers[k] == entry && height > 0 && appFlyoutHeights[key] != height {
				appFlyoutHeights[key] = height
			}
			appFlyoutPopoverMu.Unlock()
		})
		renderAppFlyoutWithScroll(key+"-root", key+"-scroll", float32(p.Width), p.Background, p.BackgroundFn, p.RiseY, p.DisableScroll, func() {
			ui.DynamicOn(entry.viewOwner.Get, func(_ *byte) {
				appFlyoutPopoverMu.Lock()
				view := entry.view
				appFlyoutPopoverMu.Unlock()
				view()
			})
		})
	}
	appFlyoutPopoverMu.Lock()
	entry.render = render
	appFlyoutPopoverMu.Unlock()
	opts.Content = ui.View(render)
	entry.create(&appFlyoutPopoverMu, opts, nil, func() {
		appFlyoutPopoverMu.Lock()
		active := appFlyoutPopovers[k] == entry && entry.window == nil && !entry.creating
		var children []func()
		if active {
			if entry.closedWindow != nil {
				children = disposeFlyoutChildrenLocked(entry.closedWindow)
			}
		}
		appFlyoutPopoverMu.Unlock()
		for _, dispose := range children {
			dispose()
		}
		if active {
			// 浮窗是被用户关掉的：回到主线程写回 open=false 并通知调用方。
			host.Post(func() {
				appFlyoutPopoverMu.Lock()
				if appFlyoutPopovers[k] != entry {
					appFlyoutPopoverMu.Unlock()
					return
				}
				open, onDismiss := entry.open, entry.onDismiss
				appFlyoutPopoverMu.Unlock()
				open.Set(false)
				if onDismiss != nil {
					onDismiss()
				}
			})
			if !parent.IsDestroyed() {
				flyoutFocus(parent)
			}
		}
	})
}

func renderAppFlyout(rootKey, scrollKey string, width float32, background *s.Color, riseY float32, body func()) {
	renderAppFlyoutWithScroll(rootKey, scrollKey, width, background, nil, riseY, false, body)
}

func renderAppFlyoutWithScroll(rootKey, scrollKey string, width float32, background *s.Color, backgroundFn func() s.Color, riseY float32, disableScroll bool, body func()) {
	applyAppTheme()
	// 浮窗是新窗口，根节点随首帧创建，mygo 不对它播 Enter，所以用 Keyframes 的入场进度。
	enter := motionEnter(0)
	root := ui.Column().Key(rootKey).Style(
		s.MaxWidth(width), s.Width(s.Fill), s.Height(s.Fill),
		ui.LiveOpacity(enter),
		s.Y(func() float32 { return riseY * (1 - enter.Get()) }),
	)
	if background != nil {
		root.Style(s.Background(*background), s.Radius(RadiusMD))
	} else if backgroundFn != nil {
		root.Style(s.Background(backgroundFn), s.Radius(RadiusMD))
	}
	if disableScroll {
		root.Children(body)
		return
	}
	root.Children(func() { ui.ScrollView().Key(scrollKey).Style(s.Grow(1), s.Width(s.Fill)).Children(body) })
}
