package mcodeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func toggleInspector(s *chatState) {
	st := inspectorSession(s)
	if st == nil {
		return
	}
	s.mu.Lock()
	open, active := st.Open, st.Active
	s.mu.Unlock()
	if open {
		inspectorClose(s)
	} else {
		inspectorSelect(s, active, false)
	}
}

func renderInspectorHeader(s *chatState, st *inspectorSessionState, topAligned bool) {
	inspectorFollowTick(s, st)
	height := diffHeaderHeight
	header := ui.Row().Key("inspector-header").Style(ui.Style{NoShrink: true, Width: style.Fill, Padding: style.Pad(0, Space3, 0, 0), Align: style.Center})
	if topAligned {
		height = HeaderHeight
		header.DragWindow()
	}
	// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	header.Height(height)
	type selection struct {
		index  int
		active string
		panes  int
	}
	s.mu.Lock()
	active := st.Active
	s.mu.Unlock()
	// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
	selectionState := ui.Local(header, "inspector-selection", func() selection { return selection{} })
	// 页签按可见面板的下标选中：「作品」被隐藏时下标不能按 sidePanes 对齐。
	panes := visibleSidePanes(s)
	if selectionState.active != active || selectionState.panes != len(panes) {
		selectionState.active, selectionState.panes = active, len(panes)
		for i := range panes {
			if panes[i].id == active {
				selectionState.index = i
				break
			}
		}
	}
	header.Children(func() {
		// TODO(mygo 1.0): ui.TabsBase takes a signal in 1.0, not a pointer: keep selectionState.index in a *ui.Signal and pass it
		tabs := ui.TabsBase(&selectionState.index, len(panes)).Key("inspector-tabs")
		tabs.List.Grow(1).Shrink(1).MinWidth(0).ClipX().Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, pane := range panes {
				paneTitle := pane.displayTitle()
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .MinWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .AlignItems is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Tab is not in 1.0: see docs/ui/migration.md
				tab := tabs.Tab(i).Height(height).Padding(0, Space4).Gap(Space2).AlignItems(style.Center).Label(paneTitle).MinWidth(0).Shrink(1)
				focusRing(tab)
				s.mu.Lock()
				count := 0
				if st.follow != nil {
					count = st.follow.badges[pane.id]
				}
				s.mu.Unlock()
				if count > 0 && tab.Clicked() {
					selectionState.index, selectionState.active = i, pane.id
					inspectorFollowResume(s, st, pane.id)
					count = 0
				}
				target := float32(0)
				if selectionState.index == i {
					target = 1
				}
				if reduceMotion() {
					tab.Jump("indicator", target)
				}
				ink := tab.AnimateTo("indicator", target, springSnappy)
				tab.Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(paneTitle).Style(ui.Style{FontSize: uiFont(TypeBody), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
					if count > 0 {
						rollingNumber(fmt.Sprintf("inspector-follow-%p-%p-%s", s, st, pane.id), count).
							Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusSM, Background: ThemeAccentSubtle(), TextColor: ThemeAccent(), NoShrink: true})
					}
					ui.Box().Style(ui.Style{Position: style.Absolute, Left: style.Px(Space4), Right: style.Px(Space4), Bottom: style.Px(0), Height: style.Px(Space0), Background: ThemeAccent().Alpha(ink)})
				})
			}
		})
		s.mu.Lock()
		curActive := st.Active
		s.mu.Unlock()
		if selectionState.index >= 0 && selectionState.index < len(panes) && panes[selectionState.index].id != curActive {
			nextID := panes[selectionState.index].id
			selectionState.active = nextID
			s.mu.Lock()
			hasBadge := st.follow != nil && st.follow.badges[nextID] > 0
			s.mu.Unlock()
			if hasBadge {
				inspectorFollowResume(s, st, nextID)
			} else {
				inspectorSelect(s, nextID, false)
			}
		}
		IconButton(IconButtonProps{Key: "inspector-close", Icon: IconX(), Label: locale.T("miscCloseInspector"), Tooltip: shortcutTitleWithKey("toggle-inspector", locale.T("commonClose")), Size: ControlXS, Variant: ButtonGhost, OnClick: func() { inspectorClose(s) }}).Style(ui.Style{NoShrink: true})
		ui.Box().Key("inspector-header-border").Style(ui.Style{Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Bottom: style.Px(0), Height: style.Px(Hairline), Background: ThemeBorder()})
	})
}
