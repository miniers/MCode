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
	if s != nil {
		ui.Effect(func() {
			s.track()
			inspectorFollowTick(s, st)
		})
	}
	height := diffHeaderHeight
	if topAligned {
		height = HeaderHeight
	}
	header := ui.Row().Key("inspector-header").
		Style(func() ui.Style {
			return ui.Style{
				NoShrink: true,
				Width:    style.Fill,
				Height:   style.Px(height),
				Padding:  style.Pad(0, Space3, 0, 0),
				Align:    style.Center,
			}
		})
	if topAligned {
		header.DragWindow()
	}

	readHeader := func() (string, []*sidePane) {
		if s != nil {
			s.track()
		}
		s.mu.Lock()
		active := st.Active
		s.mu.Unlock()
		return active, visibleSidePanes(s)
	}

	initActive, initPanes := readHeader()
	initIndex := 0
	for i := range initPanes {
		if initPanes[i].id == initActive {
			initIndex = i
			break
		}
	}
	selectedIdx := ui.NewSignal(initIndex)
	ui.Watch(func() string {
		active, panes := readHeader()
		for i := range panes {
			if panes[i].id == active {
				return fmt.Sprintf("%d:%s:%d", i, active, len(panes))
			}
		}
		return ""
	}, func(_, _ string) {
		active, panes := readHeader()
		for i := range panes {
			if panes[i].id == active {
				if selectedIdx.Peek() != i {
					selectedIdx.Set(i)
				}
				break
			}
		}
	})
	ui.Watch(selectedIdx.Get, func(idx, prev int) {
		if idx == prev {
			return
		}
		active, panes := readHeader()
		if idx >= 0 && idx < len(panes) && panes[idx].id != active {
			nextID := panes[idx].id
			s.mu.Lock()
			hasBadge := st.follow != nil && st.follow.badges[nextID] > 0
			s.mu.Unlock()
			if hasBadge {
				inspectorFollowResume(s, st, nextID)
			} else {
				inspectorSelect(s, nextID, false)
			}
		}
	})

	header.Children(func() {
		ui.Dynamic(func() {
			_, panes := readHeader()
			tabs := ui.TabsBase(selectedIdx)
			tabs.List.Key("inspector-tabs").
				Style(ui.Style{Direction: style.Horizontal, Grow: 1, MinWidth: style.Px(0), Overflow: style.ScrollX}).
				Children(func() {
					for i, pane := range panes {
						idx := i
						p := pane
						paneTitle := p.displayTitle()
						isActive := func() bool { return selectedIdx.Get() == idx }
						ink := motionAnimateTo(func() float32 {
							if isActive() {
								return 1
							}
							return 0
						}, DurSheet, EaseOut)
						badgeCount := func() int {
							if s != nil {
								s.track()
							}
							s.mu.Lock()
							defer s.mu.Unlock()
							if st.follow != nil {
								return st.follow.badges[p.id]
							}
							return 0
						}
						tab := tabs.Tab().
							Label(paneTitle).
							Style(ui.Style{
								Height:   style.Px(height),
								Padding:  style.Pad(0, Space4),
								Gap:      Space2,
								Align:    style.Center,
								MinWidth: style.Px(0),
							}).
							OnClick(func() {
								if badgeCount() > 0 {
									selectedIdx.Set(idx)
									inspectorFollowResume(s, st, p.id)
								}
							})
						focusRing(tab)
						tab.Children(func() {
							ui.Text(paneTitle).Style(ui.Style{FontSize: uiFont(TypeBody), MaxLines: 1, MinWidth: style.Px(0)})
							ui.Show(func() bool { return badgeCount() > 0 }, func() {
								rollingNumber(fmt.Sprintf("inspector-follow-%p-%p-%s", s, st, p.id), badgeCount).
									Style(func() ui.Style {
										return ui.Style{
											Padding:    style.Pad(0, Space1),
											Radius:     RadiusSM,
											Background: ThemeAccentSubtle(),
											TextColor:  ThemeAccent(),
											NoShrink:   true,
										}
									})
							})
							ui.Box().Style(func() ui.Style {
								return ui.Style{
									Position:   style.Absolute,
									Left:       style.Px(Space4),
									Right:      style.Px(Space4),
									Bottom:     style.Px(0),
									Height:     style.Px(Space0),
									Background: ThemeAccent().Alpha(ink.Get()),
								}
							})
						})
					}
				})
		})
		IconButton(IconButtonProps{
			Key: "inspector-close", Icon: IconX(), Label: locale.T("miscCloseInspector"),
			Tooltip: shortcutTitleWithKey("toggle-inspector", locale.T("commonClose")),
			Size:    ControlXS, Variant: ButtonGhost,
			OnClick: func() { inspectorClose(s) },
		}).Style(ui.Style{NoShrink: true})
		ui.Box().Key("inspector-header-border").
			Style(func() ui.Style {
				return ui.Style{Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Bottom: style.Px(0), Height: style.Px(Hairline), Background: ThemeBorder()}
			})
	})
}
