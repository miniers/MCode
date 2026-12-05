package mcodeui

import (
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 侧边栏折叠后，窗口左缘保留一条窄热区，向右拖拽即可把侧边栏拉回来。

const (
	// sidebarEdgeHandleWidth 是折叠态下窗口左缘拖拽热区的宽度（pt）。
	sidebarEdgeHandleWidth = 5
	// sidebarEdgeExpandThreshold 是向右拖拽多少 pt 后展开侧边栏。
	sidebarEdgeExpandThreshold = 24
	// sidebarResizeHandleKey 是侧边栏右缘调宽手柄的节点键。
	sidebarResizeHandleKey = "sidebar-resize-handle"
	// sidebarResizeHandleLabel 是侧边栏右缘调宽手柄的无障碍标签。
	sidebarResizeHandleLabel = "调整侧边栏宽度"
)

// edgeDragShouldExpand 判断向右的累计拖拽位移是否达到展开侧边栏的阈值。
func edgeDragShouldExpand(dx float32) bool {
	return dx >= sidebarEdgeExpandThreshold
}

// Dragged 只报每帧增量，累计位移按 chatState 记在侧表里（与 sidebarSearch 同法）。
var (
	sidebarEdgeDragMu  sync.Mutex
	sidebarEdgeDragAcc = make(map[*chatState]float32)
)

// accumulateEdgeDrag 累加本帧拖拽增量并返回累计位移。
func accumulateEdgeDrag(s *chatState, dx float32) float32 {
	sidebarEdgeDragMu.Lock()
	defer sidebarEdgeDragMu.Unlock()
	total := sidebarEdgeDragAcc[s] + dx
	sidebarEdgeDragAcc[s] = total
	return total
}

// resetEdgeDrag 清空该状态的拖拽累计位移。
func resetEdgeDrag(s *chatState) {
	sidebarEdgeDragMu.Lock()
	delete(sidebarEdgeDragAcc, s)
	sidebarEdgeDragMu.Unlock()
}

// renderSidebarEdgeHandle 渲染侧边栏折叠时窗口左缘的拖拽热区：5pt 宽、全高、
// 透明的绝对定位元素，悬停时显示水平双向调整光标；向右拖拽累计超过阈值即展开
// 侧边栏并重置拖拽状态。侧边栏展开时不渲染任何元素，布局与折叠前一致。
func renderSidebarEdgeHandle(s *chatState) ui.Element {
	if s == nil {
		return ui.Element{}
	}
	s.bindUIContext(ui.Current())
	layoutSig := s.sidebarLayoutSignal()
	ui.Show(func() bool {
		_ = layoutSig.Get()
		s.mu.Lock()
		collapsed := s.sidebarCollapsed
		s.mu.Unlock()
		return collapsed
	}, func() {
		var dragging bool
		var lastX float32
		ui.Box().Key("sidebar-edge-handle").
			Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Width(sidebarEdgeHandleWidth), style.Height(style.Fill), style.Cursor(style.CursorResizeEW)).
			Label(locale.T("sideSidebarExpand")).
			Tooltip(locale.T("sideSidebarDragToExpand")).
			OnPointer(func(ev ui.PointerEvent) {
				switch ev.Kind {
				case ui.PointerPress:
					if ev.Button != 0 {
						return
					}
					dragging = true
					lastX = ev.Window.X
					resetEdgeDrag(s)
				case ui.PointerMove:
					if !dragging {
						return
					}
					dx := ev.Window.X - lastX
					lastX = ev.Window.X
					if dx != 0 && edgeDragShouldExpand(accumulateEdgeDrag(s, dx)) {
						// 达到阈值：重置拖拽状态并展开侧边栏（与 ⌘B 一致，写入 UI 状态）；展开后本热区不再渲染。
						dragging = false
						resetEdgeDrag(s)
						toggleSidebarPersisted(s)
					}
				case ui.PointerRelease, ui.PointerCancel:
					if !dragging {
						return
					}
					dragging = false
					resetEdgeDrag(s)
				}
			})
	})
	return ui.Element{}
}

// renderSidebarResizeHandle 渲染展开态侧边栏右缘的分栏调宽手柄：
// 7 DIP 命中区内含 1 DIP 常驻分割线，悬停或拖动时叠加 2 DIP 高亮竖线；
// 支持指针拖拽与焦点状态下的左右方向键调宽，并在拖动结束及按键调宽时持久化宽度。
func renderSidebarResizeHandle(s *chatState) {
	c := ui.Current()
	hovered := ui.NewSignal(false)
	held := ui.NewSignal(false)
	var lastX float32

	handle := ui.Box().Key(sidebarResizeHandleKey).
		Style(style.Width(sidePaneHandleWidth), style.Height(style.Fill), style.NoShrink(true), style.Cursor(style.CursorResizeEW)).Focusable().
		Role(ui.RoleSplitter).
		Label(locale.T("sideSidebarResizeHandle"))

	handle.OnHover(hovered.Set)
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			lastX = ev.Window.X
			handle.Focus(ui.FocusOptions{PreventScroll: true})
			held.Set(true)
			sidePaneHandles.setDragging(sidebarResizeHandleKey, true)
		case ui.PointerMove:
			if !held.Peek() {
				return
			}
			dx := ev.Window.X - lastX
			lastX = ev.Window.X
			if dx != 0 {
				winW := c.Size().Peek().Width
				s.mu.Lock()
				s.sidebarWidth = clampSidebarWidthForWindow(winW, s.sidebarWidth+dx)
				s.mu.Unlock()
				s.publishSidebarLayout()
				s.invalidate()
			}
		case ui.PointerRelease, ui.PointerCancel:
			if !held.Peek() {
				return
			}
			held.Set(false)
			sidePaneHandles.setDragging(sidebarResizeHandleKey, false)
			persistUIState(s)
		}
	})

	// 侧边栏位于窗口左侧：右箭头加宽、左箭头变窄。
	handle.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		var step float32
		switch k.Key {
		case ui.KeyRight:
			step = sidePaneHandleStep
		case ui.KeyLeft:
			step = -sidePaneHandleStep
		default:
			return false
		}
		winW := c.Size().Peek().Width
		s.mu.Lock()
		s.sidebarWidth = clampSidebarWidthForWindow(winW, s.sidebarWidth+step)
		s.mu.Unlock()
		s.publishSidebarLayout()
		s.invalidate()
		persistUIState(s)
		return true
	})

	renderSplitterHandleLines(handle, sidebarResizeHandleKey, hovered, held, 0, "")
}
