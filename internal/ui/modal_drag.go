package mcodeui

import (
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 应用内弹窗（ui.DialogBase）按住标题栏可拖动：
//   - 偏移与用户尺寸按弹窗 key 记在信号里，给整块面板套一层位移（Style 的 Pose）；
//   - 拖动累加偏移，并限制面板不拖出窗口可视区域；
//   - 弹窗关闭后偏移清空，下次打开重新居中。
//
// 缩放用法：卡片宽高在 Style 函数里取 modalResizeSize，卡片子元素末尾调用 modalResizeGrips，
// 标题行调用 modalDragHandle 并并入 modalDragHandleStyle，面板调用 modalDragPanel。
//
// 弹窗居中由 mygo 的遮罩（DialogBase）完成，卡片本身不参与定位，
// 所以这里只做视觉位移，不改变弹窗的布局与居中基准。

// modalDragMargin 是面板离窗口边缘至少保留的间距（pt）。
const modalDragMargin float32 = 8

const modalDragCornerSize float32 = 12

// 各弹窗的拖拽 key：同一个弹窗的面板与标题行用同一个 key。
const (
	modalDragScriptsSheet      = "modal-drag-scripts-sheet"
	modalDragArchiveDelete     = "modal-drag-archive-delete"
	modalDragArchiveDeleteAll  = "modal-drag-archive-delete-all"
	modalDragArchiveWorktree   = "modal-drag-archive-worktree"
	modalDragStorageClean      = "modal-drag-storage-clean"
	modalDragRevert            = "modal-drag-revert"
	modalDragRenameThread      = "modal-drag-rename-thread"
	modalDragDeleteThread      = "modal-drag-delete-thread"
	modalDragRemoveProject     = "modal-drag-remove-project"
	modalDragWorktreeManage    = "modal-drag-worktree-manage"
	modalDragWorktreeMove      = "modal-drag-worktree-move"
	modalDragGitHubClone       = "modal-drag-github-clone"
	modalDragRemotePairing     = "modal-drag-remote-pairing"
	modalDragContextCreate     = "modal-drag-context-create"
	modalDragContextDiscard    = "modal-drag-context-discard"
	modalDragContextPanel      = "modal-drag-context-panel"
	modalDragKanbanPlanReview  = "modal-drag-kanban-plan-review"
	modalDragKanbanGoalOutputs = "modal-drag-kanban-goal-outputs"
	modalDragKanbanTaskDetail  = "modal-drag-kanban-task-detail"
	modalDragKanbanNewTask     = "modal-drag-kanban-new-task"
	modalDragKanbanNewGoal     = "modal-drag-kanban-new-goal"
	modalDragTablePopup        = "modal-drag-table-popup"
	modalDragTerminalSessions  = "modal-drag-terminal-sessions"
)

// modalDragState 是一个弹窗的拖拽状态，全是信号：拖拽偏移、用户调整后的尺寸（0 表示没调整过）。
// panel 是当前面板元素，拖动时读它的布局框（不含偏移）来限制范围。
type modalDragState struct {
	dx, dy *ui.Signal[float32]
	rw, rh *ui.Signal[float32]
	panel  ui.Element
}

var (
	modalDragMu     sync.Mutex
	modalDragStates = make(map[string]*modalDragState)
)

// modalDragStateFor 返回 key 对应的状态，没有就新建；状态只增不减，信号常驻。
func modalDragStateFor(key string) *modalDragState {
	modalDragMu.Lock()
	defer modalDragMu.Unlock()
	st := modalDragStates[key]
	if st == nil {
		st = &modalDragState{dx: ui.NewSignal(float32(0)), dy: ui.NewSignal(float32(0)), rw: ui.NewSignal(float32(0)), rh: ui.NewSignal(float32(0))}
		modalDragStates[key] = st
	}
	return st
}

// clamped 返回把面板限制在窗口里的偏移（追踪 dx、dy）；窗口缩小后也要把面板拉回可视区域。
func (st *modalDragState) clamped(win ui.Size) (dx, dy float32) {
	box := st.panel.LayoutBounds()
	// During a resize the style runs before layout. Use the requested size
	// and keep the untransformed panel centered while clamping its offset.
	if w := st.rw.Get(); w > 0 {
		w = min(w, max(0, win.Width-modalDragPanelInset))
		box.X, box.W = (win.Width-w)/2, w
	}
	if h := st.rh.Get(); h > 0 {
		h = min(h, max(0, win.Height-modalDragPanelInset))
		box.Y, box.H = (win.Height-h)/2, h
	}
	return clampModalDrag(st.dx.Get(), box.X, box.W, win.Width), clampModalDrag(st.dy.Get(), box.Y, box.H, win.Height)
}

// modalDragReset 清空弹窗的拖拽偏移与用户尺寸，下次打开回到居中与默认大小。
// modalDragModal 会在弹窗关闭时自动调用；点「复位」之类的场合也可以直接调。
func modalDragReset(key string) {
	if key == "" {
		return
	}
	modalDragMu.Lock()
	st := modalDragStates[key]
	modalDragMu.Unlock()
	if st == nil {
		return
	}
	if st.dx.Peek() != 0 {
		st.dx.Set(0)
	}
	if st.dy.Peek() != 0 {
		st.dy.Set(0)
	}
	if st.rw.Peek() != 0 {
		st.rw.Set(0)
	}
	if st.rh.Peek() != 0 {
		st.rh.Set(0)
	}
}

// modalDragPanelInset 是弹窗面板四周相对窗口边缘保留的留白。
const modalDragPanelInset float32 = 40

// modalDragHandleStyle 是拖拽把手的光标样式，调用方并进标题行自己的 Style：
// modalDragHandle 只接线指针事件，不碰元素样式（再调 .Style 会覆盖调用方的）。
var modalDragHandleStyle = s.Of(s.Cursor(s.CursorGrab), s.Pressed(s.Cursor(s.CursorGrabbing)))

// modalDragModal 渲染弹窗并给整块面板套上按 key 记录的拖拽偏移，弹窗关闭时（open 变 false）自动复位偏移；
// 这里用 DialogBase 而不是 Dialog，因为 Dialog 给面板自带背景与内边距，卡片外会多出一圈黑框，
// 卡片的外观全部由 UI 自己负责。必须在组件挂载时调用一次；fn 只在 open 为 true 时运行。
func modalDragModal(key string, open *ui.Signal[bool], fn func()) {
	if open == nil {
		modalDragReset(key)
		return
	}
	size := ui.Current().Size()
	ui.Watch(open.Get, func(on, _ bool) {
		if !on {
			modalDragReset(key)
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		// DialogBase 的遮罩没有自带外观，居中要自己写。
		backdrop.Style(s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, ScrimOpacity)))
		// 保留 ui.Modal 原本的窗口尺寸限制：只限制面板大小，不额外添加任何外观。
		modalDragPanel(key, panel,
			s.MaxWidth(func() float32 { return max(0, size.Get().Width-modalDragPanelInset) }),
			s.MaxHeight(func() float32 { return max(0, size.Get().Height-modalDragPanelInset) }),
		)
		fn()
	})
}

// modalDragPanel 登记面板并给它套上拖拽偏移（Pose 位移，偏移为零时不动）。
// 用 ui.DialogBase 自己搭遮罩的弹窗直接对 panel 调用，panel 自己的样式从 extra 传入。
func modalDragPanel(key string, panel ui.Element, extra ...s.Attr) {
	if key == "" {
		return
	}
	st := modalDragStateFor(key)
	st.panel = panel
	size := ui.Current().Size()
	if len(extra) > 0 {
		panel.Style(extra...)
	}
	panel.Style(
		s.X(func() float32 { dx, _ := st.clamped(size.Get()); return dx }),
		s.Y(func() float32 { _, dy := st.clamped(size.Get()); return dy }),
	)
}

// modalDragHandle 把弹窗的标题行变成拖拽把手：按住拖动累加偏移，
// 面板始终留在窗口可视区域内。标题行里的按钮（如「取消」）照常响应点击，
// 因为在按钮上按下的指针由按钮自己接管，不会走到把手。
// 光标样式由调用方把 modalDragHandleStyle 并进标题行的 Style。
func modalDragHandle(key string, handle ui.Element) ui.Element {
	st := modalDragStateFor(key)
	size := ui.Current().Size()
	held := false
	var last ui.Point
	return handle.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			held, last = true, ev.Window
		case ui.PointerMove:
			if !held {
				return
			}
			dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
			last = ev.Window
			if dx == 0 && dy == 0 {
				return
			}
			win := size.Peek()
			box := st.panel.LayoutBounds()
			st.dx.Set(clampModalDrag(st.dx.Peek()+dx, box.X, box.W, win.Width))
			st.dy.Set(clampModalDrag(st.dy.Peek()+dy, box.Y, box.H, win.Height))
		case ui.PointerRelease, ui.PointerCancel:
			held = false
		}
	})
}

// modalResizeSize 返回用户尺寸或默认尺寸，并限制在窗口内。
// 读的是信号：放进 .Style(func() ui.Style { ... }) 里调用，用户拖拽缩放时样式才会跟着变。
func modalResizeSize(key string, defW, defH, minW, minH, winW, winH float32) (w, h float32) {
	st := modalDragStateFor(key)
	return modalResizeClamp(defW, defH, st.rw.Get(), st.rh.Get(), minW, minH, winW, winH)
}

// modalResizeSizePeek 在无需追踪订阅的一次性初始化点读取当前尺寸快照。
func modalResizeSizePeek(key string, defW, defH, minW, minH, winW, winH float32) (w, h float32) {
	st := modalDragStateFor(key)
	return modalResizeClamp(defW, defH, st.rw.Peek(), st.rh.Peek(), minW, minH, winW, winH)
}

// modalResizeSheetContentSize converts the Sheet card's outer size to its child's size.
func modalResizeSheetContentSize(key string, defW, defH, minW, minH, winW, winH float32) (w, h float32) {
	w, h = modalResizeSize(key, defW, defH, minW, minH, winW, winH)
	return max(0, w-2*Hairline), max(0, h-2*Hairline)
}

func modalResizeClamp(defW, defH, userW, userH, minW, minH, winW, winH float32) (w, h float32) {
	w, h = defW, defH
	if userW > 0 {
		w = userW
	}
	if userH > 0 {
		h = userH
	}
	maxW := max(0, winW-modalDragPanelInset)
	maxH := max(0, winH-modalDragPanelInset)
	return min(maxW, max(minW, min(w, maxW))), min(maxH, max(minH, min(h, maxH)))
}

// modalResizeUserHeight 判断用户是否手动调整过高度，供随内容取高的面板保留用户尺寸（读信号，规则同 modalResizeSize）。
func modalResizeUserHeight(key string) bool {
	return modalDragStateFor(key).rh.Get() > 0
}

// modalResizeUserHeightPeek 在绘制回调或初始化阶段无追踪读取用户是否手动调整过高度。
func modalResizeUserHeightPeek(key string) bool {
	return modalDragStateFor(key).rh.Peek() > 0
}

// modalResizeApply 按实际尺寸变化补偿位移，保持对边不动。
func modalResizeApply(edge string, dx, dy, w, h, offX, offY, minW, minH, maxW, maxH float32) (float32, float32, float32, float32) {
	oldW, oldH := w, h
	if strings.Contains(edge, "left") {
		w -= dx
	}
	if strings.Contains(edge, "right") {
		w += dx
	}
	if strings.Contains(edge, "top") {
		h -= dy
	}
	if strings.Contains(edge, "bottom") {
		h += dy
	}
	w = max(minW, min(w, maxW))
	h = max(minH, min(h, maxH))
	if strings.Contains(edge, "left") {
		offX -= (w - oldW) / 2
	}
	if strings.Contains(edge, "right") {
		offX += (w - oldW) / 2
	}
	if strings.Contains(edge, "top") {
		offY -= (h - oldH) / 2
	}
	if strings.Contains(edge, "bottom") {
		offY += (h - oldH) / 2
	}
	return w, h, offX, offY
}

// modalResizeGrips 放在卡片子元素末尾，使边角抓手处于最上层。
// w、h 是没被用户调整过时的卡片尺寸，拖动时以它们（或用户已调整的尺寸）为起点。
func modalResizeGrips(key string, w, h float32) {
	modalResizeGripsMin(key, w, h, 360, 240)
}

func modalResizeGripsMin(key string, w, h, minW, minH float32) {
	st := modalDragStateFor(key)
	size := ui.Current().Size()
	// 抓手贴着卡片四边四角用 Top/Right/Bottom/Left 定位，不依赖卡片当前尺寸，缩放时不用重建。
	grips := []struct {
		edge   string
		pos    s.Attr
		cursor s.CursorShape
		corner bool
	}{
		{"left", s.Of(s.Left(0), s.Top(modalDragCornerSize), s.Bottom(modalDragCornerSize), s.Width(Space2)), s.CursorResizeEW, false},
		{"right", s.Of(s.Right(0), s.Top(modalDragCornerSize), s.Bottom(modalDragCornerSize), s.Width(Space2)), s.CursorResizeEW, false},
		{"top", s.Of(s.Top(0), s.Left(modalDragCornerSize), s.Right(modalDragCornerSize), s.Height(Space2)), s.CursorResizeNS, false},
		{"bottom", s.Of(s.Bottom(0), s.Left(modalDragCornerSize), s.Right(modalDragCornerSize), s.Height(Space2)), s.CursorResizeNS, false},
		{"top-left", s.Of(s.Left(0), s.Top(0), s.Width(modalDragCornerSize), s.Height(modalDragCornerSize)), s.CursorResizeNWSE, true},
		{"top-right", s.Of(s.Right(0), s.Top(0), s.Width(modalDragCornerSize), s.Height(modalDragCornerSize)), s.CursorResizeNESW, true},
		{"bottom-left", s.Of(s.Left(0), s.Bottom(0), s.Width(modalDragCornerSize), s.Height(modalDragCornerSize)), s.CursorResizeNESW, true},
		{"bottom-right", s.Of(s.Right(0), s.Bottom(0), s.Width(modalDragCornerSize), s.Height(modalDragCornerSize)), s.CursorResizeNWSE, true},
	}
	for _, g := range grips {
		held := false
		var last ui.Point
		look := s.Of(g.pos, s.Position(s.Absolute), s.Cursor(g.cursor))
		ui.Box().Key(key + "-resize-" + g.edge).Style(look).Label(locale.T("miscResizeDialogLabel")).OnPointer(func(ev ui.PointerEvent) {
			if ev.Button != 0 {
				return
			}
			switch ev.Kind {
			case ui.PointerPress:
				held, last = true, ev.Window
				// 角上双击复位位置与尺寸。
				if g.corner && ev.Clicks == 2 {
					held = false
					modalDragReset(key)
				}
			case ui.PointerMove:
				if !held {
					return
				}
				dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
				last = ev.Window
				if dx == 0 && dy == 0 {
					return
				}
				win := size.Peek()
				curW, curH := w, h
				if v := st.rw.Peek(); v > 0 {
					curW = v
				}
				if v := st.rh.Peek(); v > 0 {
					curH = v
				}
				rw, rh, offX, offY := modalResizeApply(g.edge, dx, dy, curW, curH, st.dx.Peek(), st.dy.Peek(), minW, minH, win.Width-modalDragPanelInset, win.Height-modalDragPanelInset)
				st.rw.Set(rw)
				st.rh.Set(rh)
				st.dx.Set(offX)
				st.dy.Set(offY)
			case ui.PointerRelease, ui.PointerCancel:
				held = false
			}
		})
	}
}

// clampModalDrag 把偏移限制在让面板留出 modalDragMargin 边距的范围内；
// 面板比窗口还大时无法完全放下，就居中摆放。
func clampModalDrag(offset, pos, size, win float32) float32 {
	if size <= 0 || win <= 0 {
		return offset
	}
	lo := modalDragMargin - pos
	hi := win - modalDragMargin - pos - size
	if hi < lo {
		return (lo + hi) / 2
	}
	return max(lo, min(offset, hi))
}
