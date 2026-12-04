package mcodeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// inspectorTabsRenderHook 在重建右栏标签列表时供测试统计重建次数，正式运行始终为 nil。
var inspectorTabsRenderHook func()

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
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	initSnap := readInspectorTabsSnapshot(s, st)
	var snapSig *ui.Signal[inspectorTabsSnapshot]
	if s != nil {
		var created bool
		snapSig, created = s.inspectorTabsSignal(initSnap)
		if !created && !inspectorTabsSnapshotEqual(snapSig.Peek(), initSnap) {
			publishInspectorTabs(s)
		}
		followTickSig := s.inspectorFollowTickSignal()
		ui.Watch(func() [2]uint64 {
			var trev uint64
			if cur := inspectorSession(s); cur != nil {
				fileManagerMu.Lock()
				files := cur.Files
				var tabsSig *ui.Signal[uint64]
				if files != nil {
					tabsSig = files.tabsRevSignal()
				}
				fileManagerMu.Unlock()
				if tabsSig != nil {
					trev = tabsSig.Get()
				}
			}
			return [2]uint64{followTickSig.Get(), trev}
		}, func(_, _ [2]uint64) {
			if cur := inspectorSession(s); cur != nil {
				inspectorFollowTick(s, cur)
			}
		})
	} else {
		snapSig = ui.NewSignalFunc(initSnap, inspectorTabsSnapshotEqual)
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

	selectedIdx := ui.NewSignal(initSnap.indexOf(initSnap.active))
	ui.Watch(func() string {
		snap := snapSig.Get()
		return fmt.Sprintf("%d:%s:%d", snap.indexOf(snap.active), snap.active, len(snap.panes))
	}, func(_, _ string) {
		snap := snapSig.Peek()
		idx := snap.indexOf(snap.active)
		if selectedIdx.Peek() != idx {
			selectedIdx.Set(idx)
		}
	})
	watchChange(selectedIdx.Get, func(idx, _ int) {
		snap := snapSig.Peek()
		if idx < 0 || idx >= len(snap.panes) || snap.panes[idx] == snap.active || s == nil {
			return
		}
		nextID := snap.panes[idx]
		cur := inspectorSession(s)
		if cur == nil {
			return
		}
		s.mu.Lock()
		hasBadge := cur.follow != nil && cur.follow.badges[nextID] > 0
		s.mu.Unlock()
		if hasBadge {
			inspectorFollowResume(s, cur, nextID)
		} else {
			inspectorSelect(s, nextID, false)
		}
	})

	paneListKey := ui.NewMemo(func() string {
		return strings.Join(snapSig.Get().panes, "\x00")
	})

	header.Children(func() {
		ui.Row().Key("inspector-tabs").
			Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Align: style.Center}).
			Children(func() {
				ui.Dynamic(func() {
					_ = paneListKey.Get()
					if inspectorTabsRenderHook != nil {
						inspectorTabsRenderHook()
					}
					paneIDs := ui.Untrack(func() []string { return snapSig.Peek().panes })
					tabs := ui.TabsBase(selectedIdx)
					tabs.List.
						Style(ui.Style{Direction: style.Horizontal, Grow: 1, MinWidth: style.Px(0), Overflow: style.ScrollX}).
						Children(func() {
							for i, paneID := range paneIDs {
								p := findSidePaneByID(paneID)
								if p == nil {
									continue
								}
								idx := i
								id := p.id
								paneTitle := p.displayTitle()
								isActive := func() bool { return selectedIdx.Get() == idx }
								ink := motionAnimateTo(func() float32 {
									if isActive() {
										return 1
									}
									return 0
								}, DurSheet, EaseOut)
								badgeCount := func() int {
									return snapSig.Get().badge(id)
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
										if selectedIdx.Peek() != idx {
											selectedIdx.Set(idx)
											return
										}
										cur := inspectorSession(s)
										if cur == nil {
											return
										}
										s.mu.Lock()
										hasBadge := cur.follow != nil && cur.follow.badges[id] > 0
										s.mu.Unlock()
										if hasBadge {
											inspectorFollowResume(s, cur, id)
										}
									})
								focusRing(tab)
								tab.Children(func() {
									ui.Text(paneTitle).Style(ui.Style{FontSize: uiFont(TypeBody), MaxLines: 1, MinWidth: style.Px(0)})
									ui.Show(func() bool { return badgeCount() > 0 }, func() {
										rollingNumber(fmt.Sprintf("inspector-follow-%p-%p-%s", s, st, id), badgeCount).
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
