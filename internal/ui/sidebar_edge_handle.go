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
	s.mu.Lock()
	collapsed := s.sidebarCollapsed
	s.mu.Unlock()
	if !collapsed {
		return ui.Element{}
	}

	handle := ui.Box().Key("sidebar-edge-handle").
		Style(ui.Style{Position: style.Absolute, Left: style.Px(
			0), Top: style.Px(

			0), Width: style.Px(

			sidebarEdgeHandleWidth), Height: style.Fill, Cursor: style.CursorResizeEW}).
		Label(locale.T("sideSidebarExpand")).
		Tooltip(locale.T("sideSidebarDragToExpand"))

	// TODO(mygo 1.0): .Dragged is not in 1.0: see docs/ui/migration.md
	if dx, _, held := handle.Dragged(); held {
		if edgeDragShouldExpand(accumulateEdgeDrag(s, dx)) {
			// 达到阈值：重置拖拽状态并展开侧边栏（与 ⌘B 一致，写入 UI 状态）；展开后本热区不再渲染。
			resetEdgeDrag(s)
			toggleSidebarPersisted(s)
		}
	} else {
		resetEdgeDrag(s)
	}

	return handle
}

// renderSidebarResizeHandle 渲染展开态侧边栏右缘的分栏调宽手柄：
// 7 DIP 命中区内含 1 DIP 常驻分割线，悬停或拖动时叠加 2 DIP 高亮竖线；
// 支持指针拖拽与焦点状态下的左右方向键调宽，并在拖动结束及按键调宽时持久化宽度。
func renderSidebarResizeHandle(s *chatState) {
	c := ui.Current()
	handle := ui.Box().Key(sidebarResizeHandleKey).
		Style(ui.Style{Width: style.Px(sidePaneHandleWidth), NoShrink: true, Cursor: style.CursorResizeEW}).Focusable().
		Role(ui.RoleSplitter).
		Label(locale.T("sideSidebarResizeHandle"))

	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	hovered := handle.Hovered()
	elapsed, wait := sidePaneHandles.observe(sidebarResizeHandleKey, c.Now(), hovered)
	if wait > 0 {
		// 悬停未满 motionHoverDelay 时预约到点那一帧，以触发高亮淡入。
		c.After(wait)
	}

	winW, _ := c.Size()
	// TODO(mygo 1.0): .Dragged is not in 1.0: see docs/ui/migration.md
	dx, _, held := handle.Dragged()
	// TODO(mygo 1.0): DragEnded() is gone: use .OnDragging(func(bool) { … })
	_, _, released := handle.DragEnded()
	switch {
	case held:
		sidePaneHandles.setDragging(sidebarResizeHandleKey, true)
		if dx != 0 {
			s.mu.Lock()
			s.sidebarWidth = clampSidebarWidthForWindow(winW, s.sidebarWidth+dx)
			s.mu.Unlock()
		}
	case released:
		sidePaneHandles.setDragging(sidebarResizeHandleKey, false)
		persistUIState(s)
	default:
		sidePaneHandles.setDragging(sidebarResizeHandleKey, false)
	}

	// 侧边栏位于窗口左侧：右箭头加宽、左箭头变窄。
	// TODO(mygo 1.0): .OnShortcut is not in 1.0: see docs/ui/migration.md
	handle.OnShortcut(0, ui.KeyRight, func() {
		s.mu.Lock()
		s.sidebarWidth = clampSidebarWidthForWindow(winW, s.sidebarWidth+sidePaneHandleStep)
		s.mu.Unlock()
		persistUIState(s)
	})
	handle.OnShortcut(0, ui.KeyLeft, func() {
		s.mu.Lock()
		s.sidebarWidth = clampSidebarWidthForWindow(winW, s.sidebarWidth-sidePaneHandleStep)
		s.mu.Unlock()
		persistUIState(s)
	})

	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	ink := handle.AnimateTo("ink", sidePaneHandleInkTarget(hovered, held, elapsed), ui.Animation{
		Duration: animateDuration(motionFast),
		Ease:     motionEaseStandard,
	})
	handle.Children(func() {
		// 常驻 1 DIP 分割线，垂直居中。
		ui.Box().Key(sidebarResizeHandleKey + "/line").
			Style(ui.Style{Position: style.Absolute, Top: style.Px(
				0), Bottom: style.Px(

				0), Left: style.Px(

				(sidePaneHandleWidth - 1) / 2), Width: 1, Background: ThemeBorder()})
		// 高亮竖线：2 DIP，透明度由动画值驱动，淡到 0 后不再建节点。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ink > 0 {
			ui.Box().Key(sidebarResizeHandleKey + "/ink").
				Style(ui.Style{Position: style.Absolute, Top: style.Px(
					0), Bottom: style.Px(

					0), Left: style.Px(

					(sidePaneHandleWidth - motionHandleLine) / 2), Width: style.Px(

					motionHandleLine), Background: ThemeAccent().Alpha(ink)})
		}
	})
}
