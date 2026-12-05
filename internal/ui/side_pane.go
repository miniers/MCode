package mcodeui

import (
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 右侧分栏面板的标识，同时用作宽度偏好的键（ui-state.json 的 side_pane_widths）。
const (
	sidePaneFileID    = "file"
	sidePanePreviewID = "preview"
	sidePaneGitID     = "git"
	// sidePaneArtifactsID 是「作品」面板：只在 OpenArtifact 启用时出现在页签栏、菜单和命令面板里。
	sidePaneArtifactsID = "artifacts"
)

// sidePane 只描述目的和旧入口；开关、选择和宽度由 Inspector 拥有。
type sidePane struct {
	id       string
	title    string
	titleKey string
	splitKey string
	render   func(s *chatState)

	// 开关入口的注册信息：快捷键/菜单动作 id（与 shortcuts.go 一致）、菜单与命令面板的
	// 展示文案，以及真正的开关函数。root.go 的快捷键分发、app_menu.go 与 palette.go 的
	// 条目都由这些字段生成，不再各写一遍。
	actionID        string
	toggle          func(s *chatState)
	menuLabel       string
	menuAccel       string
	paletteID       string
	paletteTitle    string
	paletteTitleKey string

	// requiresOpenArtifact 为 true 时，面板只在 OpenArtifact 启用时可见。
	requiresOpenArtifact bool
}

// sidePanes 的顺序就是顶部目的标签顺序。
var sidePanes []sidePane

func init() {
	sidePanes = []sidePane{
		{
			id:       sidePaneFileID,
			title:    "文件",
			titleKey: "miscSidePaneFiles",
			splitKey: "chat-inspector-split",
			render:   renderFileManagerPanel,

			actionID: "toggle-file-manager",
			toggle: func(s *chatState) {
				toggleFileManager(s)
			},
			menuLabel:    "文件管理",
			menuAccel:    "Shift+CmdOrCtrl+F",
			paletteID:    "cmd-toggle-file-manager",
			paletteTitle: "显示/隐藏文件面板",
		},
		{
			id: sidePaneGitID, title: "Git", titleKey: "miscSidePaneGit", splitKey: "chat-inspector-split",
			render: renderGitPane, actionID: "toggle-git-pane", toggle: toggleGitPane,
			menuLabel: "显示/隐藏 Git", menuAccel: "Shift+CmdOrCtrl+G",
			paletteID: "cmd-toggle-git-pane", paletteTitle: "显示/隐藏 Git 面板", paletteTitleKey: "sidePalToggleGitPane",
		},
		{
			id: sidePaneArtifactsID, title: "作品", titleKey: "miscSidePaneArtifacts", splitKey: "chat-inspector-split",
			render: renderArtifactsPane, actionID: "toggle-artifacts", toggle: toggleArtifactsPane,
			menuLabel: "显示/隐藏作品",
			paletteID: "cmd-toggle-artifacts", paletteTitle: "显示/隐藏作品面板",
			requiresOpenArtifact: true,
		},
		{
			id: sidePanePreviewID, title: "浏览器", titleKey: "miscSidePaneBrowser", splitKey: "chat-inspector-split",
			render: renderPreviewPanel, actionID: "toggle-preview", toggle: togglePreview,
			menuLabel: "显示/隐藏网页预览", menuAccel: "Shift+CmdOrCtrl+B",
			paletteID: "cmd-open-preview", paletteTitle: "打开 Web 预览",
		},
	}
}

func (p *sidePane) displayTitle() string {
	if p != nil && p.titleKey != "" {
		return locale.T(p.titleKey)
	}
	if p == nil {
		return ""
	}
	return p.title
}

func (p *sidePane) displayPaletteTitle() string {
	if p != nil && p.paletteTitleKey != "" {
		return locale.T(p.paletteTitleKey)
	}
	if p == nil {
		return ""
	}
	return p.paletteTitle
}

// visibleSidePanes 返回当前应显示的面板（页签栏顺序）：OpenArtifact 未启用时剔除「作品」。
// 启用状态只读内存，渲染时可以调用。
func visibleSidePanes(s *chatState) []*sidePane {
	enabled := s.openArtifactEnabled()
	out := make([]*sidePane, 0, len(sidePanes))
	for i := range sidePanes {
		if p := &sidePanes[i]; enabled || !p.requiresOpenArtifact {
			out = append(out, p)
		}
	}
	return out
}

func findSidePaneByID(id string) *sidePane {
	for i := range sidePanes {
		if sidePanes[i].id == id {
			return &sidePanes[i]
		}
	}
	return nil
}

// sidePaneByAction 按快捷键/菜单动作 id 取注册表中的面板，未知 id 返回 nil。
// root.go 用它把这三条开关动作统一派发到各面板自己的 toggle。
func sidePaneByAction(id string) *sidePane {
	if id == "" {
		return nil
	}
	for i := range sidePanes {
		if sidePanes[i].actionID == id {
			return &sidePanes[i]
		}
	}
	return nil
}

func fileManagerPaneOpen(s *chatState) bool {
	return inspectorPaneOpen(s, sidePaneFileID)
}

func previewPaneOpen(s *chatState) bool {
	return inspectorPaneOpen(s, sidePanePreviewID)
}

// diffPaneOpen 返回 Git 面板当前是否展开（改动面板已合并进 Git Tab）。
func diffPaneOpen(s *chatState) bool {
	return inspectorPaneOpen(s, sidePaneGitID)
}

func closeDiffPanelPane(s *chatState) {
	if inspectorPaneOpen(s, sidePaneGitID) {
		inspectorClose(s)
	}
}

// isOpenNow 在面板自己的锁内读取展开状态。
func (p *sidePane) isOpenNow(s *chatState) bool {
	return inspectorPaneOpen(s, p.id)
}

func (p *sidePane) close(s *chatState) {
	if p.isOpenNow(s) {
		inspectorClose(s)
	}
}

// widthPointer 在面板锁内把宽度夹取到面板最小值并返回字段指针，供分栏直接读写：
// 小于最小值时回落到默认宽度（拖到极窄后回弹）。
// 面板状态不存在时返回 nil，调用方按无侧栏处理。
func (p *sidePane) widthPointer(s *chatState) *float32 {
	ptr := p.rawWidthPointer(s)
	if ptr == nil {
		return nil
	}
	if *ptr < inspectorMinWidth || math.IsNaN(float64(*ptr)) || math.IsInf(float64(*ptr), 0) {
		*ptr = inspectorDefaultWidth
	}
	return ptr
}

// rawWidthPointer 在面板锁内返回宽度字段指针，不做任何夹取：拖动过程中必须允许宽度
// 压到最小宽度以下（松手时才决定收起还是回弹），否则每帧都会被 widthPointer 弹回默认宽度，
// 手柄会一跳一跳地抖。
func (p *sidePane) rawWidthPointer(s *chatState) *float32 {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := inspectorExistingSessionLocked(s, s.selectedThreadID)
	if st == nil {
		return nil
	}
	return &st.Width
}

// activeSidePane 只由当前会话的单一 Active 决定。
func activeSidePane(s *chatState) *sidePane {
	if s == nil {
		return nil
	}
	for i := range sidePanes {
		if sidePanes[i].isOpenNow(s) {
			return &sidePanes[i]
		}
	}
	return nil
}

// 分栏手柄的几何与交互参数。
const (
	// sidePaneHandleWidth 是分栏手柄的命中区宽度（DIP）：比 1 DIP 的分割线宽，指针容易抓住。
	sidePaneHandleWidth float32 = 7
	// sidePaneHandleStep 是手柄获得焦点后，左右方向键每次调整面板宽度的幅度（DIP）。
	sidePaneHandleStep float32 = 8
	// sidePaneHandleInkAlpha 是悬停/拖动时高亮竖线的不透明度。
	sidePaneHandleInkAlpha float32 = 0.5
	// sidePaneHandleLabel 是手柄的无障碍标签。
	sidePaneHandleLabel = "调整面板宽度"
	// sidePaneHandleHighlightLabel 是高亮竖线的无障碍标签：只在亮起时存在，headless 测试靠它确认可见性。
	sidePaneHandleHighlightLabel = "分栏高亮"
	// sidePaneTopDividerLabel 是右栏让出标题栏时顶部横向分割线的标签，headless 测试靠它确认存在。
	sidePaneTopDividerLabel = "右栏顶部分割线"
)

// sidePaneHandleEntry 是一个分栏手柄的跨帧状态。
type sidePaneHandleEntry struct {
	enteredAt time.Time // 指针进入手柄的时刻；零值表示当前没有悬停
	dragging  bool      // 上一帧是否在拖动：拖动中面板宽度不夹取，允许压到最小宽度以下
}

// sidePaneHandleState 按 splitKey 保存每个手柄的悬停进入时刻与拖动状态。
// 终端分隔条与侧栏边缘手柄仍用它记 150ms 悬停延迟；表按窗口 *ui.Context 隔离，换窗口整表清零。
type sidePaneHandleState struct {
	mu    sync.Mutex
	win   *ui.Context
	items map[string]*sidePaneHandleEntry
}

var sidePaneHandles = sidePaneHandleState{items: make(map[string]*sidePaneHandleEntry)}

// entryLocked 取该窗口该手柄的状态；切换窗口时先清空整表。调用方须持锁。
func (st *sidePaneHandleState) entryLocked(key string) *sidePaneHandleEntry {
	win := ui.Current()
	if st.win != win {
		st.win = win
		st.items = make(map[string]*sidePaneHandleEntry)
	}
	e := st.items[key]
	if e == nil {
		e = &sidePaneHandleEntry{}
		st.items[key] = e
	}
	return e
}

// observe 推进悬停状态机：返回指针已停在该手柄上的时长，以及还需等多久高亮才会亮起。
// 调用方拿 wait 调 c.After：悬停未满 motionHoverDelay 时不会有帧，靠它把到点那一帧请出来。
func (st *sidePaneHandleState) observe(key string, now time.Time, hovered bool) (elapsed, wait time.Duration) {
	st.mu.Lock()
	defer st.mu.Unlock()
	e := st.entryLocked(key)
	if !hovered {
		e.enteredAt = time.Time{}
		return 0, 0
	}
	if e.enteredAt.IsZero() {
		e.enteredAt = now
	}
	if elapsed = now.Sub(e.enteredAt); elapsed < motionHoverDelay {
		return elapsed, motionHoverDelay - elapsed
	}
	return elapsed, 0
}

// dragging 报告上一帧该手柄是否在拖动。
func (st *sidePaneHandleState) dragging(key string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.entryLocked(key).dragging
}

// setDragging 记录该手柄这一帧是否在拖动。
func (st *sidePaneHandleState) setDragging(key string, dragging bool) {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.entryLocked(key).dragging = dragging
}

// resetSidePaneHandlesForTest 清空手柄状态，避免测试之间串味。
func resetSidePaneHandlesForTest() {
	sidePaneHandles.mu.Lock()
	sidePaneHandles.win = nil
	sidePaneHandles.items = make(map[string]*sidePaneHandleEntry)
	sidePaneHandles.mu.Unlock()
}

// sidePaneHandleInkTarget 返回高亮竖线的目标不透明度：拖动中一直亮，悬停满 motionHoverDelay 才亮，
// 其余时刻为 0（移开后立即回到 0，真淡出由调用方的 AnimateTo 完成）。
func sidePaneHandleInkTarget(hovered, dragging bool, elapsed time.Duration) float32 {
	if dragging || (hovered && elapsed >= motionHoverDelay) {
		return sidePaneHandleInkAlpha
	}
	return 0
}

// sidePaneDraggedWidth 把一帧的拖动位移换算成面板宽度：分栏左侧是会话主区、右侧是面板，
// 所以手柄往左拖（dx 为负）面板变宽。宽度下限取 0：允许压到最小宽度以下，松手时再决定收起还是回弹。
// （不支持从右到左排版：mcode 用中文界面，手柄位移直接按窗口横轴算。）
func sidePaneDraggedWidth(width, dx float32) float32 {
	return max(0, width-dx)
}

// sidePaneReleasedWidth 决定松手后的宽度：窄于最小宽度的一半就收起面板（collapsed 为真，
// 宽度回到默认值），否则夹取到该面板的 [minWidth, maxWidth] 区间。
// 阈值取一半而不是最小宽度本身，避免「刚好压到 220 就被关掉」的误伤。
func sidePaneReleasedWidth(width, minWidth, defaultWidth, maxWidth float32) (float32, bool) {
	if width < minWidth*0.5 {
		return defaultWidth, true
	}
	return min(max(width, minWidth), maxWidth), false
}

// inspectorTopInset 仅在窗口右上角有系统按钮时将右栏下移让位。
func inspectorTopInset() float32 {
	if titleBarInsetsOf().Trailing > 0 {
		return headerInsetFor(paneMain)
	}
	return 0
}

// renderSidePaneHandle 渲染分栏拖拽手柄：7 DIP 命中区、1 DIP 常驻分割线，以及悬停/拖动时
// 叠加的 2 DIP 高亮竖线。手柄是分栏行的第二列，按需让出系统按钮、一直铺到窗口底部，
// 拖动产生的宽度变化同一帧就作用到右侧面板上。
//
// 为什么手柄必须显式参与纵向拉伸：Row/Column 在交叉轴上按内容自然高度对齐（mygo 的
// flexLayout 只在 alignAuto 时才回退到 Stretch，而 Row() 默认把 align 设成 Center），
// 手柄自己只有两个绝对定位的竖线子元素，不拉伸时盒子高度会塌成 0，命中区面积为 0，
// Hovered 永远为假、pointerDown 也打不到它，悬停高亮和拖动因此完全不生效。
//
// 为什么不用 ui.Split：它的分隔条与手柄是内部节点，既拿不到悬停/拖动状态，也改不了
// 「悬停 150ms 才亮」的延迟和 2 DIP 的线宽；而且它的 *size 是第一个窗格（会话主区）的宽度，
// 与这里的字段名正好相反（见并行的 ui.Split 实现：first 取 Width(*size)）。
func renderSidePaneHandle(s *chatState, splitKey string, preferredWidth, actualWidth func() float32, setWidth func(float32), dragging *ui.Signal[bool], maxWidth func() float32) {
	limit := func() float32 { return max(maxWidth(), inspectorMinWidth) }
	key := splitKey + "/handle"
	hovered := ui.NewSignal(false)
	held := ui.NewSignal(false)
	var lastX float32
	var dragWidth float32
	var resized bool
	handle := ui.Box().Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(sidePaneHandleWidth), style.NoShrink(true), style.Margin(inspectorTopInset(), 0, 0, 0), style.Cursor(style.CursorResizeEW))
		})).Focusable().
		Role(ui.RoleSplitter).
		Label(locale.T("miscSidePaneHandleLabel"))
	handle.OnHover(hovered.Set)
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			lastX = ev.Window.X
			dragWidth = actualWidth()
			resized = false
			held.Set(true)
			dragging.Set(true)
			sidePaneHandles.setDragging(splitKey, true)
		case ui.PointerMove:
			if !held.Peek() {
				return
			}
			dx := ev.Window.X - lastX
			lastX = ev.Window.X
			if dx != 0 {
				resized = true
				// 上限在拖动中也不越：越过的部分直接夹掉，松手时就不会突然被拉回。
				dragWidth = min(sidePaneDraggedWidth(dragWidth, dx), limit())
				setWidth(dragWidth)
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !held.Peek() {
				return
			}
			held.Set(false)
			dragging.Set(false)
			sidePaneHandles.setDragging(splitKey, false)
			if !resized {
				return
			}
			// 松手：压得过窄就收起面板并把宽度复位到默认值，否则夹取到面板自己的范围。
			next, collapsed := sidePaneReleasedWidth(preferredWidth(), inspectorMinWidth, inspectorDefaultWidth, limit())
			setWidth(next)
			if collapsed {
				if p := activeSidePane(s); p != nil {
					p.close(s)
				}
			}
			inspectorRemember(s)
		}
	})

	// 键盘可达：焦点在手柄上时左右各调 sidePaneHandleStep；面板在右侧，所以左箭头加宽。
	// 不做焦点陷阱，不做惯性，与 ui.Split 的方向键行为保持同一套语义（步长不同）。
	handle.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		switch k.Key {
		case ui.KeyLeft:
			setWidth(min(actualWidth()+sidePaneHandleStep, limit()))
		case ui.KeyRight:
			setWidth(max(actualWidth()-sidePaneHandleStep, inspectorMinWidth))
		default:
			return false
		}
		persistUIState(s)
		inspectorRemember(s)
		return true
	})

	renderSplitterHandleLines(handle, key, hovered, held, 0, locale.T("miscSidePaneHighlightLabel"))
}

// renderSplitterHandleLines 渲染垂直分栏手柄的悬停延迟、1 DIP 常驻线与 2 DIP 高亮竖线。
// hovered、held 由调用方的指针事件写入；悬停满 motionHoverDelay 才亮，拖动中一直亮，淡出后不再留节点。
func renderSplitterHandleLines(handle ui.Element, key string, hovered, held *ui.Signal[bool], topInset float32, highlightLabel string) {
	c := ui.Current()
	armed := ui.NewSignal(false)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
			cancel = nil
		}
	}
	ui.OnCleanup(stop)
	type pointerState struct{ hovered, held bool }
	ui.Watch(func() pointerState { return pointerState{hovered.Get(), held.Get()} }, func(now, prev pointerState) {
		stop()
		// 松手后若仍悬停，直接延续拖动高亮，避免延迟计时器再启动一次淡入。
		keepInk := now.hovered && (now.held || prev.held)
		armed.Set(keepInk)
		if now.hovered && !keepInk {
			cancel = c.After(motionHoverDelay, func() {
				cancel = nil
				armed.Set(true)
			})
		}
	})
	ink := motionAnimateTo(func() float32 {
		var elapsed time.Duration
		if armed.Get() {
			elapsed = motionHoverDelay
		}
		return sidePaneHandleInkTarget(hovered.Get(), held.Get(), elapsed)
	}, motionFast, motionEaseStandard)
	handle.Children(func() {
		// 常驻 1 DIP 分割线，垂直居中。
		ui.Box().Key(key+"/line").
			Style(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left((sidePaneHandleWidth-1)/2), style.Width(1), style.Background(ThemeBorder()))
		// 右栏让出标题栏时，顶部横线从竖线接到面板，与面板的顶部分割线连成一体。
		if topInset > 0 {
			ui.Box().Key(key+"/top").
				Style(style.Position(style.Absolute), style.Top(0), style.Left((sidePaneHandleWidth-1)/2), style.Right(0), style.Height(Hairline), style.Background(ThemeBorder()))
		}
		// 高亮竖线：2 DIP，透明度由动画值驱动，淡到 0 后不再建节点。
		ui.Show(func() bool { return ink.Get() > 0 }, func() {
			inkBox := ui.Box().Key(key + "/ink").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Position(style.Absolute), style.Top(0), style.Bottom(0), style.Left((sidePaneHandleWidth-motionHandleLine)/2), style.Width(motionHandleLine), style.Background(ThemeAccent().Alpha(ink.Get())))
				}))
			if highlightLabel != "" {
				inkBox.Label(highlightLabel)
			}
		})
	})
}

// sidePaneHeaderSlot 保存窗口级标题栏右侧工具组的跨层挂载点：
// 右上角存在系统按钮（Windows 非全屏）时，把工具组渲染到分栏外层右上角，
// 保证开关右栏时 key、父路径与屏幕位置稳定。
type sidePaneHeaderSlot struct {
	currentActions   *sidePaneHeaderActions
	actions          *ui.Signal[*sidePaneHeaderActions]
	rightColumnWidth *ui.Signal[float32]
	lastRightWidth   *ui.Signal[float32]
}

type sidePaneHeaderActions struct{ render func() }

var (
	sidePaneHeaderSlotsMu sync.Mutex
	sidePaneHeaderSlots   = make(map[*ui.Context]*sidePaneHeaderSlot)
)

func getSidePaneHeaderSlot() *sidePaneHeaderSlot {
	c := ui.Current()
	if c == nil {
		return nil
	}
	sidePaneHeaderSlotsMu.Lock()
	defer sidePaneHeaderSlotsMu.Unlock()
	return sidePaneHeaderSlots[c]
}

// renderSidePaneSplit 渲染主区与其右侧面板的分栏：没有面板打开时只渲染会话主区，
// 否则按「主区 Grow(1) + 7 DIP 手柄 + 面板 Width(宽度)」排一行；
// 手柄与面板仅在右上角有系统按钮时从标题栏下沿开始，并将头部右侧工具组固定在右上角。
// 拖动结束（含方向键调整）写盘持久化宽度，沿用 persistUIState 的节流落盘。
// 默认占用窗口宽度，和侧栏并排的工作区使用 renderSidePaneSplitInArea。
func renderSidePaneSplit(s *chatState, renderChat func()) {
	win := ui.Current().Size()
	renderSidePaneSplitInArea(s, renderChat, func() float32 { return win.Get().Width })
}

func renderSidePaneSplitInArea(s *chatState, renderChat func(), available func() float32) {
	c := ui.Current()
	if renderChat == nil {
		return
	}
	if s == nil {
		renderChat()
		return
	}
	s.bindUIContext(c)
	inspectorValidateWorkspace(s)
	if st := inspectorSession(s); st != nil {
		inspectorSyncVisibility(st)
	}
	tabsSig, _ := s.inspectorTabsSignal(readInspectorTabsSnapshot(s, nil))
	selectionSig := s.selectionSignal()
	const splitKey = "chat-inspector-split"
	paneID := ui.NewMemo(func() string {
		_ = tabsSig.Get()
		_ = selectionSig.Get()
		if p := activeSidePane(s); p != nil {
			return p.id
		}
		return ""
	})
	widthSig := ui.NewSignal(float32(0))
	paneWidth := ui.NewMemo(func() float32 {
		if paneID.Get() == "" {
			return 0
		}
		_ = tabsSig.Get()
		_ = selectionSig.Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		st := inspectorExistingSessionLocked(s, s.selectedThreadID)
		if st == nil || !st.Open {
			return 0
		}
		w := st.Width
		if !sidePaneHandles.dragging(splitKey) && (w < inspectorMinWidth || math.IsNaN(float64(w)) || math.IsInf(float64(w), 0)) {
			return inspectorDefaultWidth
		}
		return w
	})
	ui.Watch(paneWidth.Get, func(w, _ float32) {
		if w > 0 {
			widthSig.Set(w)
		}
	})
	setWidth := func(w float32) {
		s.mu.Lock()
		if st := inspectorExistingSessionLocked(s, s.selectedThreadID); st != nil && st.Open {
			st.Width = w
		}
		s.mu.Unlock()
		widthSig.Set(w)
		publishInspectorTabs(s)
	}
	dragging := ui.NewSignal(false)
	layout := func() (overlay bool, actual float32) {
		avail, w := available(), widthSig.Get()
		overlay, actual = inspectorLayout(avail, w)
		if dragging.Get() && !overlay {
			actual = min(w, avail-inspectorChatMinWidth-sidePaneHandleWidth)
		}
		return overlay, actual
	}
	overlay := ui.NewMemo(func() bool { o, _ := layout(); return o })
	actualWidth := func() float32 { _, a := layout(); return a }

	slot := &sidePaneHeaderSlot{
		actions:          ui.NewSignal[*sidePaneHeaderActions](nil),
		rightColumnWidth: ui.NewSignal(float32(0)),
		lastRightWidth:   ui.NewSignal(float32(0)),
	}
	sidePaneHeaderSlotsMu.Lock()
	sidePaneHeaderSlots[c] = slot
	sidePaneHeaderSlotsMu.Unlock()
	ui.OnCleanup(func() {
		sidePaneHeaderSlotsMu.Lock()
		if sidePaneHeaderSlots[c] == slot {
			delete(sidePaneHeaderSlots, c)
		}
		sidePaneHeaderSlotsMu.Unlock()
	})
	ui.Watch(func() float32 {
		if paneID.Get() != "" && !overlay.Get() {
			return sidePaneHandleWidth + actualWidth()
		}
		return 0
	}, func(w, _ float32) { slot.rightColumnWidth.Set(w) })

	host := ui.Row().Key("chat-inspector-split").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch))
	host.Children(func() {
		ui.Box().Key("chat-inspector-main").Style(style.Grow(1), style.MinWidth(0)).Children(renderChat)
		ui.Show(func() bool { return paneID.Get() != "" && !overlay.Get() }, func() {
			p := activeSidePane(s)
			if p != nil {
				renderSidePaneHandle(s, splitKey, widthSig.Peek, actualWidth, setWidth, dragging, func() float32 {
					return max(0, available()-inspectorChatMinWidth-sidePaneHandleWidth)
				})
				ui.Column().Key("inspector-shell").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(actualWidth()), style.NoShrink(true), style.Overflow(style.Clip), style.Margin(inspectorTopInset(), 0, 0, 0), motionSidePanel(false))
					})).
					Children(func() {
						renderInspectorBodyAligned(s, actualWidth, func() bool { return inspectorTopInset() == 0 })
					})
				ui.Show(func() bool { return inspectorTopInset() > 0 }, func() {
					ui.Box().Key("inspector-top-drag").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Width(sidePaneHandleWidth+actualWidth()), style.Height(HeaderHeight))
						})).
						DragWindow().
						Children(func() {
							ui.Box().Key("inspector-top-border").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(Hairline), style.Background(ThemeBorder()))
								})).Label(locale.T("miscSidePaneTopDividerLabel"))
						})
				})
			}
		})
		ui.Show(func() bool { return titleBarInsetsFor(c).Trailing > 0 }, func() {
			ui.DynamicOn(slot.actions.Get, func(actions *sidePaneHeaderActions) {
				if actions == nil {
					return
				}
				ui.Row().Key("chat-header-floating-right").
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Position(style.Absolute), style.Top(0), style.Right(0), style.Height(HeaderHeight), style.Padding(Space3, chatHeaderBaseInset+titleBarInsetsFor(c).Trailing, Space3, 0), style.Align(style.Center))
					})).
					DragWindow().Children(actions.render).
					DrawOver(func(_ *ui.Painter, r ui.Rect) {
						if w := r.W; w > 0 && math.Abs(float64(w-slot.lastRightWidth.Peek())) > 0.5 {
							c.Post(func() { slot.lastRightWidth.Set(w) })
						}
					})
			})
		})
	})
	ui.Show(func() bool { return paneID.Get() != "" && overlay.Get() }, func() {
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(on, _ bool) {
			if !on {
				inspectorClose(s)
			}
		})
		ui.DialogBase(open, func(backdrop, panel ui.Element) {
			backdrop.Key("inspector-overlay")
			panel.Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Position(style.Absolute), style.Right(0), style.Top(headerInsetFor(paneMain)), style.Bottom(0), style.Width(actualWidth()))
			}))
			ui.Column().Key("inspector-overlay-card").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(actualWidth()), style.Height(style.Fill), style.Overflow(style.Clip), style.Background(ThemeWindowBg()), motionSidePanel(false))
				})).
				Children(func() { renderInspectorBody(s, actualWidth, false) })
		})
	})
}

// renderInspectorBody 渲染右栏头部与当前面板；width 随右栏宽度变化，写进文件面板的布局宽度。
func renderInspectorBody(s *chatState, width func() float32, topAligned bool) {
	renderInspectorBodyAligned(s, width, func() bool { return topAligned })
}

func renderInspectorBodyAligned(s *chatState, width func() float32, topAligned func() bool) {
	st := inspectorSession(s)
	if st == nil {
		return
	}
	inspectorFallbackHiddenPane(s, st)
	renderInspectorHeaderAligned(s, st, topAligned)
	s.mu.Lock()
	open := st.Open
	s.mu.Unlock()
	if !open {
		return
	}
	tabsSig, _ := s.inspectorTabsSignal(readInspectorTabsSnapshot(s, st))
	selectionSig := s.selectionSignal()
	watchChange(selectionSig.Get, func(_, _ string) {
		if cur := inspectorSession(s); cur != nil {
			inspectorFallbackHiddenPane(s, cur)
		}
	})
	type paneWidthKey struct {
		threadID string
		width    float32
	}
	ui.Watch(func() paneWidthKey {
		return paneWidthKey{selectionSig.Get(), width()}
	}, func(v, _ paneWidthKey) {
		cur := inspectorSession(s)
		if cur == nil {
			return
		}
		fileManagerMu.Lock()
		cur.Files.width = v.width
		wSig := cur.Files.widthSig
		fileManagerMu.Unlock()
		if wSig != nil {
			wSig.Set(v.width)
		}
	})
	type paneKey struct{ threadID, paneID string }
	activePane := ui.NewMemo(func() paneKey {
		_ = tabsSig.Get()
		_ = selectionSig.Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		id := s.selectedThreadID
		if cur := inspectorExistingSessionLocked(s, id); cur != nil && cur.Open && findSidePaneByID(cur.Active) != nil {
			return paneKey{id, cur.Active}
		}
		return paneKey{}
	})
	ui.Box().Key("inspector-body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.For(func() []paneKey {
			key := activePane.Get()
			if key.paneID == "" {
				return nil
			}
			return []paneKey{key}
		}, func(key paneKey) paneKey { return key }, func(key paneKey) {
			findSidePaneByID(key.paneID).render(s)
		})
	})
}

// sidePanePrefs 保存每个窗口从 ui-state.json 恢复的侧栏宽度偏好（面板 ID -> 宽度），
// 独立于面板状态存放：状态可能还没创建（例如预览从未打开），偏好仍要在首次创建状态时生效。
var (
	sidePanePrefsMu sync.Mutex
	sidePanePrefs   = make(map[*chatState]map[string]float32)
)

// setSidePaneWidthPreferences 记录从 ui-state.json 恢复的侧栏宽度偏好；空表表示没有偏好。
func setSidePaneWidthPreferences(s *chatState, widths map[string]float32) {
	if s == nil {
		return
	}
	var cp map[string]float32
	for id, w := range widths {
		if w <= 0 {
			continue
		}
		if cp == nil {
			cp = make(map[string]float32, len(widths))
		}
		cp[id] = w
	}
	sidePanePrefsMu.Lock()
	if cp == nil {
		delete(sidePanePrefs, s)
	} else {
		sidePanePrefs[s] = cp
	}
	sidePanePrefsMu.Unlock()
}

// sidePaneInitialWidth 返回面板首次创建状态时应使用的宽度：把偏好宽度夹取到该面板范围内，
// 没有偏好或偏好过窄（小于最小值）时用默认宽度。
func sidePaneInitialWidth(s *chatState, id string, minWidth, defaultWidth, maxWidth float32) float32 {
	sidePanePrefsMu.Lock()
	w := sidePanePrefs[s][id]
	sidePanePrefsMu.Unlock()
	if w <= 0 || w < minWidth {
		return defaultWidth
	}
	if w > maxWidth {
		return maxWidth
	}
	return w
}

// sidePaneWidthsForPersist 返回写盘用的各面板宽度（在各自面板锁内读取），
// 从未创建过状态的面板不记录（保持 nil，避免把默认宽度固化成偏好）。
func sidePaneWidthsForPersist(s *chatState) map[string]float32 {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := inspectorExistingSessionLocked(s, s.selectedThreadID)
	if st == nil {
		return nil
	}
	widths := make(map[string]float32, len(sidePanes))
	for _, p := range sidePanes {
		widths[p.id] = st.Width
	}
	return widths
}

// releaseSidePanePreferences 在窗口关闭时清掉宽度偏好，避免按 chatState 累积。
func releaseSidePanePreferences(s *chatState) {
	if s == nil {
		return
	}
	sidePanePrefsMu.Lock()
	delete(sidePanePrefs, s)
	sidePanePrefsMu.Unlock()
}

// inspectorFallbackHiddenPane 在当前面板已不可见（OpenArtifact 被关闭，或持久化的偏好停在「作品」）时退回「文件」页签；
// 只改 Active，不改变右栏的开合。
func inspectorFallbackHiddenPane(s *chatState, st *inspectorSessionState) {
	if s.openArtifactEnabled() {
		return
	}
	s.mu.Lock()
	hidden := st.Active == sidePaneArtifactsID
	if hidden {
		st.Active = sidePaneFileID
		st.generation++
	}
	s.mu.Unlock()
	if !hidden {
		return
	}
	inspectorSyncVisibility(st)
	inspectorRemember(s)
	publishInspectorTabs(s)
	publishInspectorFollowTick(s)
	s.invalidate()
}
