package mcodeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// fileManagerTabSnapshot 是渲染用的 tab 只读快照：渲染时不再读面板的活状态。
type fileManagerTabSnapshot struct {
	path         string
	temporary    bool
	kind         string
	binaryLocal  bool
	fileLoading  bool
	fileErr      string
	content      string
	totalSize    int64
	modTime      time.Time
	lineCount    int
	hasMore      bool
	limitReached bool
	dirty        bool
	saving       bool
	imageBmp     *ui.Bitmap
	mdPreview    bool
	svg          *ui.SVG
	svgPreview   bool
	hlFirst      int
	hlLast       int
	reveal       bool
	revealSeq    int
	git          GitChangedFile
	hasGit       bool
}

// fileManagerPanelSnapshot 是渲染用的面板快照：tab 列表、当前 tab 与拆分状态。
type fileManagerPanelSnapshot struct {
	tabs          []fileManagerTabSnapshot
	active        string
	showList      bool
	splitAnchor   string
	splitSide     string
	splitVertical bool
}

// fileManagerSnapshotLocked 在 fileManagerMu 下复制面板的 tab 与拆分状态。调用方持锁。
func fileManagerSnapshotLocked(st *fileManagerState) fileManagerPanelSnapshot {
	snap := fileManagerPanelSnapshot{
		active:        st.active,
		showList:      st.showList,
		splitAnchor:   st.splitAnchor,
		splitSide:     st.splitSide,
		splitVertical: st.splitVertical,
	}
	snap.tabs = make([]fileManagerTabSnapshot, 0, len(st.tabs))
	for _, tab := range st.tabs {
		modTime := fileManagerTabModTimeLocked(st.tree, tab.path)
		git, hasGit := fileTreeStatusLocked(st.tree, tab.path, false)
		snap.tabs = append(snap.tabs, fileManagerTabSnapshot{
			path:         tab.path,
			temporary:    tab.temporary,
			kind:         tab.kind,
			binaryLocal:  tab.binaryLocal,
			fileLoading:  tab.fileLoading,
			fileErr:      tab.fileErr,
			content:      tab.content,
			totalSize:    tab.totalSize,
			modTime:      modTime,
			lineCount:    tab.lineCount,
			hasMore:      tab.hasMore,
			limitReached: tab.limitReached,
			dirty:        tab.dirty,
			saving:       tab.saving,
			imageBmp:     tab.imageBmp,
			mdPreview:    tab.mdPreview,
			svg:          tab.svg,
			svgPreview:   tab.svgPreview,
			hlFirst:      tab.hlFirst,
			hlLast:       tab.hlLast,
			reveal:       tab.reveal,
			revealSeq:    tab.revealSeq,
			git:          git,
			hasGit:       hasGit,
		})
	}
	return snap
}

// fileManagerTabModTimeLocked 从文件树已加载的父目录子列表与条目映射中查找修改时间。
// 调用方持 fileManagerMu。
func fileManagerTabModTimeLocked(tree *fileTreeState, filePath string) time.Time {
	if tree == nil || filePath == "" {
		return time.Time{}
	}
	parent := fileManagerParentPath(filePath)
	for _, childPath := range tree.children[parent] {
		if childPath == filePath {
			return tree.entries[filePath].ModTime
		}
	}
	if entry, ok := tree.entries[filePath]; ok && !entry.IsDir {
		return entry.ModTime
	}
	return time.Time{}
}

// tabByPath 按路径取快照里的 tab。
func (snap fileManagerPanelSnapshot) tabByPath(path string) (fileManagerTabSnapshot, bool) {
	for _, tab := range snap.tabs {
		if tab.path == path {
			return tab, true
		}
	}
	return fileManagerTabSnapshot{}, false
}

// activeTab 返回当前 tab 的快照。
func (snap fileManagerPanelSnapshot) activeTab() (fileManagerTabSnapshot, bool) {
	if snap.active == "" {
		return fileManagerTabSnapshot{}, false
	}
	return snap.tabByPath(snap.active)
}

// fileManagerTabMaxWidth 是单个 tab 名的最大宽度。
const fileManagerTabMaxWidth float32 = 140

const (
	fileManagerTabDragOpacity    float32 = 0.4
	fileManagerTabDragEdgeScroll float32 = 32
	fileManagerTabInsertLineW    float32 = 2
)

type fileManagerTabDragPayload struct {
	owner *chatState
	path  string
}

// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
func fileManagerTabMoveTransition() ui.ElementTransition {
	list := motionListItem()
	if reduceMotion() {
		return list
	}
	return motionTransition(ui.ElementTransition{
		Duration: list.Duration,
		Ease:     list.Ease,
		Position: true,
	})
}

func fileManagerTabInsertIndex(wrappers []ui.Element, pointerX float32) int {
	for i, w := range wrappers {
		r := w.LayoutBounds()
		if r.W <= 0 {
			continue
		}
		if pointerX < r.X+r.W/2 {
			return i
		}
	}
	return len(wrappers)
}

func fileManagerTabInsertLineX(wrappers []ui.Element, insertIdx int, scrollRect ui.Rect) float32 {
	if len(wrappers) == 0 {
		return scrollRect.X + fileManagerTabInsertLineW/2
	}
	var x float32
	switch {
	case insertIdx <= 0:
		x = wrappers[0].LayoutBounds().X
	case insertIdx >= len(wrappers):
		last := wrappers[len(wrappers)-1].LayoutBounds()
		x = last.X + last.W
	default:
		prev := wrappers[insertIdx-1].LayoutBounds()
		next := wrappers[insertIdx].LayoutBounds()
		x = (prev.X + prev.W + next.X) / 2
	}
	half := fileManagerTabInsertLineW / 2
	return min(max(x, scrollRect.X+half), scrollRect.X+scrollRect.W-half)
}

// renderFileManagerContent 渲染内容区：tab 栏与预览。窄栏导航由返回按钮切换。
func renderFileManagerContent(s *chatState, snap fileManagerPanelSnapshot, narrow, navOpen bool) {
	ui.Column().Key("file-manager-content").
		Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(

			0)}).
		Children(func() {
			renderFileManagerTabBar(s, snap, narrow, navOpen)
			renderFileManagerPanes(s, snap, !narrow)
		})
}

// renderFileManagerNavToggle 渲染内容头部的导航按钮：窄栏是返回文件树，
// 宽栏是展开或收起并排导航。只有图标，无障碍名称说明动作。
func renderFileManagerNavToggle(s *chatState, narrow, navOpen bool) {
	label := locale.T("sideFileBackToTree")
	icon := IconArrowLeft()
	action := func() { s.showFileManagerList() }
	if !narrow {
		if navOpen {
			label = locale.T("sideFileHideNav")
		} else {
			label = locale.T("sideFileShowNav")
		}
		icon = IconPanelLeft()
		action = func() {
			st := getFileManagerState(s)
			if st == nil {
				return
			}
			fileManagerMu.Lock()
			st.treeNavOpen = !st.treeNavOpen
			fileManagerMu.Unlock()
			s.invalidate()
		}
	}
	btn := ui.ButtonBase().Key("file-manager-nav-toggle").
		Label(label).
		Tooltip(label).
		Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), Radius: RadiusSM, Align: style.Center, Justify: style.Center, NoShrink: true})
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	btnScale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(btnScale, btnScale)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ThemeHover())
	}
	btn.OnClick(func() {
		action()
	})
	focusRing(btn)
	btn.Children(func() {
		ui.Icon(icon).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
	})
}

// renderFileManagerTabBar 渲染标签栏：导航切换、可横滚标签、右侧图标动作与分栏按钮。
func renderFileManagerTabBar(s *chatState, snap fileManagerPanelSnapshot, narrow, navOpen bool) {
	c := ui.Current()
	st := getFileManagerState(s)
	activeTab, hasActive := snap.activeTab()
	ui.Row().Key("file-manager-tab-bar").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			fileManagerHeaderHeight), Padding: style.Pad(

			Space1, Space3), Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder(), Align: style.Center, Gap: Space1}).
		Children(func() {
			renderFileManagerNavToggle(s, narrow, navOpen)

			// tab 多了就整行左右滑动，而不是把每个 tab 压扁。
			// TODO(mygo 1.0): .ClipX is not in 1.0: see docs/ui/migration.md
			// TODO(mygo 1.0): ui.ScrollHorizontal is not in 1.0: see docs/ui/migration.md
			tabsScroll := ui.ScrollHorizontal().Key("file-manager-tabs-scroll").
				Style(ui.Style{Grow: 1, Height: style.Px(
					RowHeightCompact), MinWidth: style.Px(

					0)}).
				ClipX()
			wrappers := make([]ui.Element, 0, len(snap.tabs))
			tabsScroll.Children(func() {
				ui.Row().Key("file-manager-tabs").
					Style(ui.Style{Gap: Space0, Align: style.Center}).
					Children(func() {
						for _, tab := range snap.tabs {
							wrappers = append(wrappers, renderFileManagerTabItem(s, snap, tab))
						}
					})
			})
			// TODO(mygo 1.0): ui.DragOver is not in 1.0: see docs/ui/migration.md
			overPayload, isOver := ui.DragOver[fileManagerTabDragPayload](tabsScroll)
			// TODO(mygo 1.0): ui.Drop is not in 1.0: see docs/ui/migration.md
			dropPayload, isDrop := ui.Drop[fileManagerTabDragPayload](tabsScroll)
			overValid := isOver && overPayload.owner == s
			dropValid := isDrop && dropPayload.owner == s
			if (overValid || dropValid) && len(wrappers) > 0 {
				// TODO(mygo 1.0): .PointerPosition is not in 1.0: see docs/ui/migration.md
				localX, _, _ := tabsScroll.PointerPosition()
				pointerX, _ := tabsScroll.LocalToWindow(localX, 0)
				insertIdx := fileManagerTabInsertIndex(wrappers, pointerX)
				dragPath := overPayload.path
				if dropValid {
					dragPath = dropPayload.path
				}
				fromIdx := -1
				for i, tab := range snap.tabs {
					if tab.path == dragPath {
						fromIdx = i
						break
					}
				}
				if dropValid && fromIdx >= 0 {
					toIdx := insertIdx
					if insertIdx > fromIdx {
						toIdx = insertIdx - 1
					}
					s.moveFileManagerTab(fromIdx, toIdx)
				} else if overValid {
					if st != nil && st.tabsScroll.MaxX > 0 {
						scrollRect := tabsScroll.LayoutBounds()
						if scrollRect.W > 0 {
							edge := min(fileManagerTabDragEdgeScroll, scrollRect.W/4)
							var dx float32
							switch {
							case localX < edge && st.tabsScroll.X > 0:
								dx = -(edge - localX) / 2
							case scrollRect.W-localX < edge && st.tabsScroll.X < st.tabsScroll.MaxX:
								dx = (edge - (scrollRect.W - localX)) / 2
							}
							if dx != 0 {
								nextX := min(max(st.tabsScroll.X+dx, 0), st.tabsScroll.MaxX)
								if nextX != st.tabsScroll.X {
									st.tabsScroll.X = nextX
									// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
									c.Invalidate()
								}
							}
						}
					}
					if fromIdx >= 0 && insertIdx != fromIdx && insertIdx != fromIdx+1 {
						accent := ThemeAccent()
						tabsScroll.DrawOver(func(p *ui.Painter, r ui.Rect) {
							lineX := fileManagerTabInsertLineX(wrappers, insertIdx, r)
							y := r.Y + Space0
							h := max(r.H-Space0*2, 0)
							p.Fill(ui.Rect{X: lineX - fileManagerTabInsertLineW/2, Y: y, W: fileManagerTabInsertLineW, H: h}, accent, fileManagerTabInsertLineW/2)
						})
					}
				}
			}
			if st != nil {
				tabsScroll.TrackScroll(&st.tabsScroll)
			}

			if hasActive {
				renderFileManagerHeaderActions(s, snap, activeTab, narrow)
			}
		})
}

// fileManagerModifiedPaneKeyPrefix 返回包含未保存修改的栏位前缀，
// 确保头部保存按钮在拆分视图下定位到实际被编辑的缓冲区；都未修改时回退到第 0 栏。
func fileManagerModifiedPaneKeyPrefix(st *fileManagerState, path string) string {
	if st == nil || st.codeViews == nil {
		return "file-manager-pane-0-"
	}
	for _, prefix := range []string{"file-manager-pane-0-", "file-manager-pane-1-"} {
		if preview := st.codeViews[prefix+path]; preview != nil && preview.state != nil && preview.state.Buffer != nil && preview.state.Buffer.Modified() {
			return prefix
		}
	}
	return "file-manager-pane-0-"
}

// fileManagerActivePaneKeyPrefix 返回头部动作区应当作用于哪一栏：未拆分或窄栏固定第 0 栏，
// 拆分且两栏不同文件时按 active 对应栏位，两栏同一文件时取最近交互栏位。
func fileManagerActivePaneKeyPrefix(snap fileManagerPanelSnapshot, st *fileManagerState, narrow bool) (fileManagerTabSnapshot, string, bool) {
	if !narrow && snap.splitAnchor != "" {
		if anchor, hasAnchor := snap.tabByPath(snap.splitAnchor); hasAnchor {
			side, hasSide := snap.tabByPath(snap.splitSide)
			if hasSide && snap.splitAnchor != snap.splitSide {
				if snap.active == snap.splitSide {
					return side, "file-manager-pane-1-", true
				}
				return anchor, "file-manager-pane-0-", true
			}
			focusedPane := 0
			if st != nil {
				fileManagerMu.Lock()
				focusedPane = st.focusedPane
				fileManagerMu.Unlock()
			}
			if focusedPane == 1 {
				if hasSide {
					return side, "file-manager-pane-1-", true
				}
				return anchor, "file-manager-pane-1-", true
			}
			return anchor, "file-manager-pane-0-", true
		}
	}
	tab, ok := snap.activeTab()
	if !ok {
		return fileManagerTabSnapshot{}, "", false
	}
	return tab, "file-manager-pane-0-", true
}

// renderFileManagerHeaderActions 渲染内容头部右侧动作组，作用于当前激活标签。
func renderFileManagerHeaderActions(s *chatState, snap fileManagerPanelSnapshot, activeTab fileManagerTabSnapshot, narrow bool) {
	threadID := fileManagerThreadID(s)
	abs := fileManagerWorkspacePath(s, threadID, activeTab.path)
	ref := inspectorFileReference(s, threadID, activeTab.path, activeTab.hlFirst, activeTab.hlLast)

	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("file-manager-header-actions").
		Style(ui.Style{NoShrink: true, Align: style.Center, Gap: Space0}).
		Transition(motionFeedback()).
		Children(func() {
			hasKindAction := isMarkdownPath(activeTab.path) ||
				(isInspectorSVGPath(activeTab.path) && activeTab.svg != nil) ||
				(isInspectorHTMLPath(activeTab.path) && inspectorPreviewAvailable(s))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if hasKindAction {
				ui.Row().Key("file-manager-header-kind-actions").
					Style(ui.Style{NoShrink: true, Align: style.Center, Gap: Space0}).
					Transition(motionFeedback()).
					Children(func() {
						if isMarkdownPath(activeTab.path) {
							renderFileManagerMarkdownToggle(s, activeTab, "file-manager-header-")
						}
						if isInspectorSVGPath(activeTab.path) && activeTab.svg != nil {
							renderFileManagerSVGToggle(s, activeTab, "file-manager-header-")
						}
						if isInspectorHTMLPath(activeTab.path) && inspectorPreviewAvailable(s) {
							renderFileManagerBrowserOpenButton(s, activeTab, "file-manager-header-")
						}
					})
			}

			if activeTab.dirty {
				IconButton(IconButtonProps{
					Key:      "file-manager-header-save",
					Icon:     IconCheck(),
					Label:    locale.T("commonSave"),
					Tooltip:  locale.T("commonSave"),
					Size:     ControlSM,
					Variant:  ButtonGhost,
					Disabled: activeTab.saving,
					OnClick: func() {
						prefix := fileManagerModifiedPaneKeyPrefix(getFileManagerState(s), activeTab.path)
						s.saveFileManagerTab(activeTab.path, prefix)
					},
				}).Transition(motionCapsule())
			}

			if targetTab, targetPrefix, hasTarget := fileManagerActivePaneKeyPrefix(snap, getFileManagerState(s), narrow); hasTarget && fileManagerTabSearchable(targetTab) {
				IconButton(IconButtonProps{
					Key:     "file-manager-header-find",
					Icon:    IconSearch(),
					Label:   locale.T("commonSearch"),
					Tooltip: locale.T("commonSearch"),
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() {
						s.openFileManagerTabFind(targetTab, targetPrefix)
					},
				})
			}

			IconButton(IconButtonProps{
				Key:     "file-manager-open-external",
				Icon:    IconSquareArrowOutUpRight(),
				Label:   locale.T("sideFileOpenInExternalEditor"),
				Tooltip: locale.T("sideFileOpenInExternalEditor"),
				Size:    ControlSM,
				Variant: ButtonGhost,
				OnClick: func() {
					s.openFileAtLocation(fileJumpRequest{
						Path:     abs,
						ThreadID: threadID,
						Target:   fileJumpExternal,
					})
				},
			})

			IconButton(IconButtonProps{
				Key:     "file-manager-header-mention",
				Icon:    IconPaperclip(),
				Label:   locale.T("sideFileReferenceToInput"),
				Tooltip: locale.T("sideFileReferenceToInput"),
				Size:    ControlSM,
				Variant: ButtonGhost,
				OnClick: func() {
					s.addInspectorFileRefs([]inspectorFileRef{ref})
				},
			})

			ui.Box().Key("file-manager-header-sep").
				Style(ui.Style{Width: style.Px(Hairline), Height: style.Px(
					IconSM), Margin: style.Pad(

					0, Space1), Background: ThemeBorder(), NoShrink: true})

			splitLabel := locale.T("sideFileSplit")
			if snap.splitAnchor != "" {
				splitLabel = locale.T("sideFileUnsplit")
			}
			IconButton(IconButtonProps{
				Key:     "file-manager-split-btn",
				Icon:    IconPanelRight(),
				Label:   splitLabel,
				Tooltip: splitLabel,
				Size:    ControlSM,
				Variant: ButtonGhost,
				Active:  snap.splitAnchor != "",
				OnClick: func() {
					if snap.splitAnchor != "" {
						s.unsplitFileManager()
						return
					}
					s.splitFileManager()
				},
			})

			if snap.splitAnchor != "" && !narrow {
				directionLabel := locale.T("sideFileSplitVertical")
				directionIcon := IconFoldVertical()
				if snap.splitVertical {
					directionLabel = locale.T("sideFileSplitHorizontal")
					directionIcon = IconColumns3()
				}
				IconButton(IconButtonProps{
					Key:     "file-manager-split-direction-btn",
					Icon:    directionIcon,
					Label:   directionLabel,
					Tooltip: directionLabel,
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() {
						s.toggleFileManagerSplitDirection()
					},
				}).Transition(motionFeedback())
			}
		})
}

// renderFileManagerTabItem 渲染单个 tab：单击激活，双击固定，× 关闭，左右拖动重排。
// 临时 tab 的文字更淡；拆分时另一栏可见的 tab 用悬停底色标出来。
func renderFileManagerTabItem(s *chatState, snap fileManagerPanelSnapshot, tab fileManagerTabSnapshot) ui.Element {
	name := fileManagerTabName(tab.path)
	tooltip := tab.path
	if tab.temporary {
		tooltip += locale.T("sideFilePreviewPinHint")
	}
	active := snap.active == tab.path
	inOtherPane := snap.splitAnchor != "" && !active &&
		(tab.path == snap.splitAnchor || tab.path == snap.splitSide)

	// 关闭 ×：当前 tab 一直显示，其他 tab 只在悬停时显示；
	// 隐藏时仍然占位（Invisible），避免悬停时 tab 宽度跳动。
	wrapper := ui.Row().Key("file-manager-tab-wrapper-" + tab.path).Style(ui.Style{NoShrink: true})
	wrapper.Drag(fileManagerTabDragPayload{owner: s, path: tab.path})
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	wrapper.Transition(fileManagerTabMoveTransition())
	// TODO(mygo 1.0): Dragging() is gone: use .OnDragging(func(bool) { … })
	if wrapper.Dragging() {
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		wrapper.Opacity(fileManagerTabDragOpacity)
	}
	wrapper.Children(func() {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		showClose := active || wrapper.Hovered()
		closeClicked := false
		btn := TabButton(TabButtonProps{
			Key: "file-manager-tab-" + tab.path, Label: name, Tooltip: tooltip, Active: active,
		}, func() {
			ui.Row().Key("file-manager-tab-inner-" + tab.path).
				Style(ui.Style{Gap: Space0, Align: style.Center}).
				Children(func() {
					color := ThemeSecondaryText()
					if active {
						color = ThemePrimaryText()
					}
					if tab.temporary {
						color = color.Alpha(0.75)
					}
					text := ui.Text(name).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, MaxWidth: style.Px(

							fileManagerTabMaxWidth), TextColor: color})
					if tab.temporary {
						// TODO(mygo 1.0): .Italic is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						text.Italic()
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if tab.dirty {
						ui.Box().Key("file-manager-tab-dirty-" + tab.path).
							Style(ui.Style{Width: 6, Height: 6, Radius: RadiusPill, Background: ThemeSecondaryText(), NoShrink: true}).
							Label(locale.T("sideFileUnsaved"))
					}

					closeBtn := ui.ButtonBase().Key("file-manager-tab-close-" + tab.path).
						Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), Radius: RadiusSM, Align: style.Center, Justify: style.Center, Cursor: style.CursorPointer}).Label(locale.T("sideFileCloseTab", "name", name)).
						Tooltip(locale.T("sideFileCloseTab", "name", name))

					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					closeBtnScale := motionPressScale(closeBtn, "button-press-scale", closeBtn.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					closeBtn.Scale(closeBtnScale, closeBtnScale)
					if showClose {
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if closeBtn.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							closeBtn.Background(ThemeOverlay(0.20))
						}
						// TODO(mygo 1.0): this handler changes closeClicked, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						closeBtn.OnClick(func() {
							// 关闭按钮先于外层 tab 评估点击，用标记拦下外层的激活。
							closeClicked = true
						})
					} else {
						// TODO(mygo 1.0): .Invisible is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						closeBtn.Invisible()
					}
					closeBtn.Children(func() {
						ui.Icon(IconX()).
							Style(ui.Style{Width: style.Px(fileManagerIconTiny), Height: style.Px(fileManagerIconTiny), TextColor: ThemeSecondaryText()})
					})
				})
		})
		if inOtherPane {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeHover())
		}
		btn.ContextMenu(fileManagerTabMenu(s, snap, tab))
		if closeClicked {
			s.closeFileManagerTab(tab.path)
			return
		}
		// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
		if btn.DoubleClicked() {
			s.pinFileManagerTab(tab.path)
			return
		}
		btn.OnClick(func() {
			s.activateFileManagerTab(tab.path)
		})
	})
	return wrapper
}

// renderFileManagerPanes 渲染预览内容区：未拆分或宽度不足时只有活动文件一栏，
// 拆分可用时两栏各占一半。拆分偏好不因窄栏而清除。
func renderFileManagerPanes(s *chatState, snap fileManagerPanelSnapshot, splitVisible bool) {
	// 代码预览的状态按「窗口 + 栏位前缀 + 路径」缓存，保存在各自窗口的 fileManagerState 里：
	// 本帧所有 tab 与两个栏位的组合都算存活，其余（已关闭的 tab）在渲染前清掉，
	// 避免缓存随打开过的文件一直增长。
	c := ui.Current()
	live := make(map[string]bool, len(snap.tabs)*2)
	for _, prefix := range []string{"file-manager-pane-0-", "file-manager-pane-1-"} {
		for _, tab := range snap.tabs {
			live[prefix+tab.path] = true
		}
	}
	st := getFileManagerState(s)
	pruneFileManagerCodeViews(st, live)

	setPreviewFocus := func(tab fileManagerTabSnapshot, prefix string) {
		if st == nil {
			return
		}
		path := ""
		if tab.path != "" && fileManagerTabSearchable(tab) {
			path = tab.path
		} else {
			prefix = ""
		}
		fileManagerMu.Lock()
		st.previewFocusPath = path
		st.previewFocusPrefix = prefix
		fileManagerMu.Unlock()
	}

	anchor, hasAnchor := snap.tabByPath(snap.splitAnchor)
	if !splitVisible || snap.splitAnchor == "" || !hasAnchor {
		tab, ok := snap.activeTab()
		if !ok {
			setPreviewFocus(fileManagerTabSnapshot{}, "")
			return
		}
		pane0 := renderFileManagerPane(s, snap, tab, 0, false)
		if pane0.Valid() && pane0.FocusWithin() {
			setPreviewFocus(tab, "file-manager-pane-0-")
		} else {
			setPreviewFocus(fileManagerTabSnapshot{}, "")
		}
		return
	}

	side, hasSide := snap.tabByPath(snap.splitSide)
	pane1Tab := anchor
	if hasSide {
		pane1Tab = side
	}
	var pane0, pane1 ui.Element
	var container func(*ui.Context) ui.Element = ui.Row
	if snap.splitVertical {
		container = ui.Column
	}
	// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
	container(c.Key("file-manager-split")).
		Grow(1).
		FillWidth().
		Children(func() {
			pane0 = renderFileManagerPane(s, snap, anchor, 0, true)

			// 中间用 1px 边框分隔两栏。
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if snap.splitVertical {
				ui.Row().Key("file-manager-split-divider").
					Style(ui.Style{Width: style.Fill, Height: style.Px(
						Hairline), NoShrink: true, Background: ThemeBorder()})
			} else {
				ui.Column().Key("file-manager-split-divider").
					Style(ui.Style{Height: style.Fill, Width: style.Px(
						Hairline), NoShrink: true, Background: ThemeBorder()})
			}

			pane1 = renderFileManagerPane(s, snap, pane1Tab, 1, true)
		})
	switch {
	case pane0.Valid() && pane0.FocusWithin():
		setPreviewFocus(anchor, "file-manager-pane-0-")
	case pane1.Valid() && pane1.FocusWithin():
		setPreviewFocus(pane1Tab, "file-manager-pane-1-")
	default:
		setPreviewFocus(fileManagerTabSnapshot{}, "")
	}
}

// renderFileManagerSplitPathBar 渲染拆分双栏时每栏顶部的极简路径条。
func renderFileManagerSplitPathBar(snap fileManagerPanelSnapshot, tab fileManagerTabSnapshot, keyPrefix string, index int) {
	activePane := tab.path == snap.active && !(index == 1 && snap.splitAnchor == snap.splitSide)
	color := ThemeSecondaryText()
	if activePane {
		color = ThemePrimaryText()
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key(keyPrefix + "split-path-bar").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			RowHeight), Padding: style.Pad(

			0, Space3), Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder(), Align: style.Center, NoShrink: true}).
		Transition(motionFeedback()).
		Children(func() {
			ui.Text(tab.path).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: color, MaxLines: 1, Grow: 1, MinWidth: style.Px(

					0)}).TruncateMiddle().
				Tooltip(tab.path)
		})
}

// renderFileManagerPane 渲染一栏：拆分时顶部有 28px 路径条，不拆分时正文直贴标签栏。
// keyPrefix 按栏区分（file-manager-pane-0- / file-manager-pane-1-），两栏同时渲染时键不冲突。
func renderFileManagerPane(s *chatState, snap fileManagerPanelSnapshot, tab fileManagerTabSnapshot, index int, split bool) ui.Element {
	prefix := fmt.Sprintf("file-manager-pane-%d-", index)
	pane := ui.Column().Key(prefix + "pane").
		Style(ui.Style{Grow: 1, MinWidth: style.Px(
			0), MinHeight: style.Px(

			0)})
	switch {
	case !split:
		// TODO(mygo 1.0): .FillWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		pane.FillWidth()
	case snap.splitVertical:
		// TODO(mygo 1.0): .FillWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		pane.FillWidth()
	default:
		// TODO(mygo 1.0): .FillHeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		pane.FillHeight()
	}
	if split {
		pane.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown {
				s.focusFileManagerPane(tab.path, index)
			}
		})
	}
	// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
	if fileManagerTabSearchable(tab) && pane.Shortcut(ui.Cmd, ui.KeyF) {
		s.openFileManagerTabFind(tab, prefix)
	}
	pane.Children(func() {
		if split {
			renderFileManagerSplitPathBar(snap, tab, prefix, index)
		}
		renderFileManagerMetaBar(tab, prefix)

		// 代码预览自带滚动与选区，直接占满剩余空间；再套 ui.Scroll 会出现两层滚动。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if fileManagerCodePreviewTab(tab) {
			ui.Column().Key(prefix + "code-body").
				Style(ui.Style{Grow: 1, Width: style.Fill, MinHeight: style.Px(

					0), Padding: style.Pad(

					Space2, Space3)}).
				Children(func() {
					renderFileManagerFileBody(s, tab, prefix)
				})
			return
		}

		scroll := ui.ScrollView().Key(prefix + "scroll").
			Style(ui.Style{Grow: 1, Width: style.Fill, Padding: style.Pad(

				Space3, Space3)})
		if tab.mdPreview && isMarkdownPath(tab.path) && tab.fileErr == "" && tab.kind != "image" && tab.kind != "binary" {
			scroll.Focusable().FocusRing(false)
		}
		scroll.Children(func() {
			renderFileManagerFileBody(s, tab, prefix)
		})
	})
	return pane
}
