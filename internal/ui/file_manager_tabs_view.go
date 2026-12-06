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

func fileManagerTabMoveTransition() style.Attr {
	return motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap},
		Colors:    true,
		Opacity:   true,
		Pose:      true,
	}, motionListItemEnter, motionListItemExit)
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

// fileManagerContentRenderHook 在渲染内容区时供测试统计重建次数，正式运行始终为 nil。
var fileManagerContentRenderHook func()

// renderFileManagerContent 渲染内容区：tab 栏与预览。窄栏导航由返回按钮切换。
func renderFileManagerContent(s *chatState, snap fileManagerPanelSnapshot, narrow, navOpen bool) {
	if fileManagerContentRenderHook != nil {
		fileManagerContentRenderHook()
	}
	ui.Column().Key("file-manager-content").
		Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).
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
			fileManagerTabsChanged(s)
			s.invalidate()
		}
	}
	btn := ui.ButtonBase().Key("file-manager-nav-toggle").
		Label(label).
		Tooltip(label).
		Style(style.Dynamic(func() style.Attr {
			pressed := motionPressScale(true)
			stBtn := style.Of(
				style.Width(ControlSM),
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
				style.Hover(style.Background(ThemeHover())),
				style.Pressed(pressed),
			)
			if !reduceMotion() {
				stBtn = style.Of(stBtn, style.Pose(style.Transform{Scale: 1}))
			}
			return style.Of(stBtn, motionPressScale(false))
		})).
		OnClick(func() {
			action()
		})
	focusRing(btn)
	btn.Children(func() {
		ui.Icon(icon).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
		}))
	})
}

// renderFileManagerTabBar 渲染标签栏：导航切换、可横滚标签、右侧图标动作与分栏按钮。
func renderFileManagerTabBar(s *chatState, snap fileManagerPanelSnapshot, narrow, navOpen bool) {
	st := getFileManagerState(s)
	var tabsRevSig *ui.Signal[uint64]
	if st != nil {
		tabsRevSig = st.tabsRevSignal()
	}
	peekSnap := func() fileManagerPanelSnapshot {
		if st == nil {
			return snap
		}
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		return fileManagerSnapshotLocked(st)
	}
	readSnap := func() fileManagerPanelSnapshot {
		if tabsRevSig != nil {
			tabsRevSig.Get()
		}
		return peekSnap()
	}
	if st != nil && st.tabsScroll == nil {
		st.tabsScroll = ui.NewScrollState()
	}

	ui.Row().Key("file-manager-tab-bar").
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Width(style.Fill),
				style.Height(fileManagerHeaderHeight),
				style.Padding(Space1, Space3),
				style.BorderColor(ThemeBorder()),
				style.Align(style.Center),
				style.Gap(Space1),
				style.BorderWidth(0, 0, Hairline, 0),
			)
		})).
		Children(func() {
			if narrow {
				renderFileManagerNavToggle(s, true, navOpen)
			} else {
				ui.Dynamic(func() {
					curNavOpen := navOpen
					if tabsRevSig != nil {
						tabsRevSig.Get()
					}
					if st != nil {
						fileManagerMu.Lock()
						curNavOpen = st.treeNavOpen
						fileManagerMu.Unlock()
					}
					renderFileManagerNavToggle(s, false, curNavOpen)
				})
			}

			wrapperByPath := make(map[string]ui.Element)
			currentWrappers := func() []ui.Element {
				curSnap := readSnap()
				out := make([]ui.Element, 0, len(curSnap.tabs))
				for _, tab := range curSnap.tabs {
					if w, ok := wrapperByPath[tab.path]; ok && w.Valid() {
						out = append(out, w)
					}
				}
				return out
			}
			dragOverIdx := -1
			dragFromIdx := -1
			var tabsScroll ui.Element
			tabsScroll = ui.Row().Key("file-manager-tabs-scroll").
				Style(style.Grow(1), style.Height(RowHeightCompact), style.MinWidth(0), style.Overflow(style.ScrollX), style.Align(style.Center))
			if st != nil && st.tabsScroll != nil {
				tabsScroll.TrackScroll(st.tabsScroll)
			}
			handleTabDrop := func(payload fileManagerTabDragPayload, at ui.Point) {
				ws := currentWrappers()
				if payload.owner != s || len(ws) == 0 {
					return
				}
				curSnap := readSnap()
				fromIdx := -1
				for i, tab := range curSnap.tabs {
					if tab.path == payload.path {
						fromIdx = i
						break
					}
				}
				if fromIdx < 0 {
					return
				}
				insertIdx := fileManagerTabInsertIndex(ws, at.X)
				toIdx := insertIdx
				if insertIdx > fromIdx {
					toIdx = insertIdx - 1
				}
				dragOverIdx, dragFromIdx = -1, -1
				s.moveFileManagerTab(fromIdx, toIdx)
			}
			tabsScroll.OnDragOver(func(payload fileManagerTabDragPayload, over bool) {
				if !over || payload.owner != s {
					if dragOverIdx >= 0 {
						dragOverIdx, dragFromIdx = -1, -1
						tabsScroll.Repaint()
					}
				}
			}).OnDrop(handleTabDrop).DrawOver(func(p *ui.Painter, r ui.Rect) {
				ws := currentWrappers()
				if dragOverIdx >= 0 && dragFromIdx >= 0 && dragOverIdx != dragFromIdx && dragOverIdx != dragFromIdx+1 && len(ws) > 0 {
					lineX := fileManagerTabInsertLineX(ws, dragOverIdx, r)
					y := r.Y + Space0
					h := max(r.H-Space0*2, 0)
					p.Fill(ui.Rect{X: lineX - fileManagerTabInsertLineW/2, Y: y, W: fileManagerTabInsertLineW, H: h}, ThemeAccent(), fileManagerTabInsertLineW/2)
				}
			})

			tabsScroll.Children(func() {
				ui.Row().Key("file-manager-tabs").
					Style(style.Gap(Space0), style.Align(style.Center)).
					Children(func() {
						ui.For(func() []fileManagerTabSnapshot {
							return readSnap().tabs
						}, func(t fileManagerTabSnapshot) string {
							return t.path
						}, func(t fileManagerTabSnapshot) {
							curSnap := peekSnap()
							w := renderFileManagerTabItem(s, curSnap, t)
							wrapperByPath[t.path] = w
							ui.OnCleanup(func() {
								if wrapperByPath[t.path] == w {
									delete(wrapperByPath, t.path)
								}
							})
							w.OnDragOver(func(payload fileManagerTabDragPayload, over bool) {
								if payload.owner != s {
									return
								}
								snapNow := readSnap()
								idx := -1
								from := -1
								for j, other := range snapNow.tabs {
									if other.path == t.path {
										idx = j
									}
									if other.path == payload.path {
										from = j
									}
								}
								if idx < 0 {
									return
								}
								if !over {
									if dragOverIdx == idx {
										dragOverIdx, dragFromIdx = -1, -1
										tabsScroll.Repaint()
									}
									return
								}
								if from >= 0 {
									nextInsert := idx
									if from < idx {
										nextInsert = idx + 1
									}
									if dragOverIdx != nextInsert || dragFromIdx != from {
										dragOverIdx, dragFromIdx = nextInsert, from
										tabsScroll.Repaint()
									}
								}
							}).OnDrop(handleTabDrop)
						})
					})
			})

			ui.Dynamic(func() {
				curSnap := readSnap()
				if activeTab, hasActive := curSnap.activeTab(); hasActive {
					renderFileManagerHeaderActions(s, curSnap, activeTab, narrow)
				}
			})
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

	ui.Row().Key("file-manager-header-actions").
		Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space0), motionFeedback()).
		Children(func() {
			hasKindAction := isMarkdownPath(activeTab.path) ||
				(isInspectorSVGPath(activeTab.path) && activeTab.svg != nil) ||
				(isInspectorHTMLPath(activeTab.path) && inspectorPreviewAvailable(s))
			if hasKindAction {
				ui.Row().Key("file-manager-header-kind-actions").
					Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space0), motionFeedback()).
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
					Disabled: func() bool { return activeTab.saving },
					OnClick: func() {
						prefix := fileManagerModifiedPaneKeyPrefix(getFileManagerState(s), activeTab.path)
						s.saveFileManagerTab(activeTab.path, prefix)
					},
				}).Style(motionCapsule())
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
				Style(style.Width(Hairline), style.Height(IconSM), style.Margin(0, Space1), style.Background(ThemeBorder()), style.NoShrink(true))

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
				Active:  func() bool { return snap.splitAnchor != "" },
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
				}).Style(motionFeedback())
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
	st := getFileManagerState(s)
	var tabsRevSig *ui.Signal[uint64]
	if st != nil {
		tabsRevSig = st.tabsRevSignal()
	}
	readSnap := func() fileManagerPanelSnapshot {
		if st == nil {
			return snap
		}
		if tabsRevSig != nil {
			tabsRevSig.Get()
		}
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		if len(st.tabs) == 0 && len(snap.tabs) == 0 && snap.active != "" {
			return snap
		}
		return fileManagerSnapshotLocked(st)
	}
	isActive := func() bool {
		return readSnap().active == tab.path
	}
	isInOtherPane := func() bool {
		cur := readSnap()
		return cur.splitAnchor != "" && cur.active != tab.path &&
			(tab.path == cur.splitAnchor || tab.path == cur.splitSide)
	}

	// 关闭 ×：当前 tab 一直显示，其他 tab 只在悬停时显示；
	// 隐藏时仍然占位（Invisible），避免悬停时 tab 宽度跳动。
	dragging := ui.NewSignal(false)
	hovered := ui.NewSignal(false)
	wrapper := ui.Row().Key("file-manager-tab-wrapper-"+tab.path).
		Style(fileManagerTabMoveTransition(), style.Dynamic(func() style.Attr {
			stWrap := style.NoShrink(true)
			if dragging.Get() {
				stWrap = style.Of(stWrap, style.Opacity(fileManagerTabDragOpacity))
			}
			if isInOtherPane() {
				stWrap = style.Of(stWrap, style.Background(ThemeHover()))
				stWrap = style.Of(stWrap, style.Radius(RadiusSM))
			}
			return stWrap
		})).
		OnHover(hovered.Set)
	wrapper.Children(func() {
		showClose := func() bool { return isActive() || hovered.Get() }
		closeClicked := false
		btn := TabButton(TabButtonProps{
			Key: "file-manager-tab-" + tab.path, Label: name, Tooltip: tooltip, Active: isActive,
		}, func() {
			ui.Row().Key("file-manager-tab-inner-"+tab.path).
				Style(style.Gap(Space0), style.Align(style.Center)).
				Children(func() {
					ui.Text(name).
						Style(style.Dynamic(func() style.Attr {
							color := ThemeSecondaryText()
							if isActive() {
								color = ThemePrimaryText()
							}
							if tab.temporary {
								color = color.Alpha(0.75)
							}
							return style.Of(
								style.FontSize(uiFont(TypeFootnote)),
								style.SingleLine(true),
								style.MaxWidth(fileManagerTabMaxWidth),
								style.TextColor(color),
								style.Italic(tab.temporary),
							)
						}))
					if tab.dirty {
						ui.Box().Key("file-manager-tab-dirty-"+tab.path).
							Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(ThemeSecondaryText()), style.NoShrink(true)).
							Label(locale.T("sideFileUnsaved"))
					}

					closeBtn := ui.ButtonBase().Key("file-manager-tab-close-" + tab.path).
						Style(style.Dynamic(func() style.Attr {
							pressed := motionPressScale(true)
							stClose := style.Of(
								style.Width(IconSM),
								style.Height(IconSM),
								style.Radius(RadiusSM),
								style.Align(style.Center),
								style.Justify(style.Center),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(ThemeOverlay(0.20))),
								style.Pressed(pressed),
								style.Invisible(!showClose()),
							)
							if !reduceMotion() {
								stClose = style.Of(stClose, style.Pose(style.Transform{Scale: 1}))
							}
							return style.Of(stClose, motionPressScale(false))
						})).
						Label(locale.T("sideFileCloseTab", "name", name)).
						Tooltip(locale.T("sideFileCloseTab", "name", name)).
						OnClick(func() {
							if showClose() {
								closeClicked = true
								s.closeFileManagerTab(tab.path)
							}
						})
					closeBtn.Children(func() {
						ui.Icon(IconX()).
							Style(style.Width(fileManagerIconTiny), style.Height(fileManagerIconTiny), style.TextColor(ThemeSecondaryText()))
					})
				})
		})
		btn.Drag(fileManagerTabDragPayload{owner: s, path: tab.path}).
			OnDragging(dragging.Set).
			ContextMenu(func(m *ui.Menu) {
				curSnap := snap
				if st != nil {
					fileManagerMu.Lock()
					if !(len(st.tabs) == 0 && len(snap.tabs) == 0 && snap.active != "") {
						curSnap = fileManagerSnapshotLocked(st)
					}
					fileManagerMu.Unlock()
				}
				curTab := tab
				if latest, ok := curSnap.tabByPath(tab.path); ok {
					curTab = latest
				}
				fileManagerTabMenu(s, curSnap, curTab)(m)
			})
		btn.OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerRelease && ev.Button == 0 && !closeClicked {
				if ev.Clicks >= 2 {
					s.pinFileManagerTab(tab.path)
				} else if ev.Clicks == 1 {
					s.activateFileManagerTab(tab.path)
				}
			}
		})
	})
	return wrapper
}

type fileManagerPaneLayoutKey struct {
	splitVisible  bool
	splitVertical bool
	anchorPath    string
	anchorMode    string
	sidePath      string
	sideMode      string
}

func fileManagerTabModeKey(tab fileManagerTabSnapshot) string {
	if tab.path == "" {
		return ""
	}
	if tab.fileErr != "" {
		return "err:" + tab.fileErr
	}
	if tab.fileLoading && tab.content == "" && tab.imageBmp == nil {
		return "loading"
	}
	if fileManagerCodePreviewTab(tab) {
		return "code"
	}
	return fmt.Sprintf("other:%s:%v:%v:%v:%d", tab.kind, tab.mdPreview, tab.svgPreview, tab.imageBmp != nil, len(tab.content))
}

// renderFileManagerPanes 渲染预览内容区：未拆分或宽度不足时只有活动文件一栏，
// 拆分可用时两栏各占一半。拆分偏好不因窄栏而清除。
func renderFileManagerPanes(s *chatState, snap fileManagerPanelSnapshot, splitVisible bool) {
	st := getFileManagerState(s)
	var tabsRevSig *ui.Signal[uint64]
	if st != nil {
		tabsRevSig = st.tabsRevSignal()
	}
	peekSnap := func() fileManagerPanelSnapshot {
		if st == nil {
			return snap
		}
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		return fileManagerSnapshotLocked(st)
	}
	readSnap := func() fileManagerPanelSnapshot {
		if tabsRevSig != nil {
			tabsRevSig.Get()
		}
		return peekSnap()
	}
	layoutMemo := ui.NewMemo(func() fileManagerPaneLayoutKey {
		curSnap := readSnap()
		anchor, hasAnchor := curSnap.tabByPath(curSnap.splitAnchor)
		if !splitVisible || curSnap.splitAnchor == "" || !hasAnchor {
			tab, ok := curSnap.activeTab()
			if !ok {
				return fileManagerPaneLayoutKey{splitVisible: false}
			}
			return fileManagerPaneLayoutKey{
				splitVisible: false,
				anchorPath:   tab.path,
				anchorMode:   fileManagerTabModeKey(tab),
			}
		}
		side, hasSide := curSnap.tabByPath(curSnap.splitSide)
		pane1Tab := anchor
		if hasSide {
			pane1Tab = side
		}
		return fileManagerPaneLayoutKey{
			splitVisible:  true,
			splitVertical: curSnap.splitVertical,
			anchorPath:    anchor.path,
			anchorMode:    fileManagerTabModeKey(anchor),
			sidePath:      pane1Tab.path,
			sideMode:      fileManagerTabModeKey(pane1Tab),
		}
	})

	ui.Effect(func() {
		curSnap := readSnap()
		live := make(map[string]bool, len(curSnap.tabs)*2)
		for _, prefix := range []string{"file-manager-pane-0-", "file-manager-pane-1-"} {
			for _, tab := range curSnap.tabs {
				live[prefix+tab.path] = true
			}
		}
		pruneFileManagerCodeViews(st, live)
	})

	ui.For(func() []fileManagerPaneLayoutKey { return []fileManagerPaneLayoutKey{layoutMemo.Get()} }, func(fileManagerPaneLayoutKey) int { return 0 }, func(lk fileManagerPaneLayoutKey) {
		curSnap := peekSnap()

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

		clearPreviewFocus := func(prefix string) {
			if st == nil {
				return
			}
			fileManagerMu.Lock()
			if st.previewFocusPrefix == prefix {
				st.previewFocusPath = ""
				st.previewFocusPrefix = ""
			}
			fileManagerMu.Unlock()
		}

		watchPaneFocus := func(pane ui.Element, tab fileManagerTabSnapshot, prefix string) {
			ui.Watch(pane.FocusWithin, func(on, _ bool) {
				if on {
					curTab := tab
					if latest, ok := peekSnap().tabByPath(tab.path); ok {
						curTab = latest
					}
					setPreviewFocus(curTab, prefix)
					return
				}
				clearPreviewFocus(prefix)
			})
			ui.OnCleanup(func() {
				clearPreviewFocus(prefix)
			})
		}

		if !lk.splitVisible {
			tab, ok := curSnap.activeTab()
			if !ok {
				setPreviewFocus(fileManagerTabSnapshot{}, "")
				return
			}
			pane0 := renderFileManagerPane(s, curSnap, tab, 0, false, readSnap)
			watchPaneFocus(pane0, tab, "file-manager-pane-0-")
			return
		}

		anchor, hasAnchor := curSnap.tabByPath(curSnap.splitAnchor)
		if !hasAnchor {
			return
		}
		side, hasSide := curSnap.tabByPath(curSnap.splitSide)
		pane1Tab := anchor
		if hasSide {
			pane1Tab = side
		}
		container := ui.Row
		if lk.splitVertical {
			container = ui.Column
		}
		container().Key("file-manager-split").
			Style(style.Grow(1), style.Width(style.Fill)).
			Children(func() {
				pane0 := renderFileManagerPane(s, curSnap, anchor, 0, true, readSnap)
				watchPaneFocus(pane0, anchor, "file-manager-pane-0-")

				if lk.splitVertical {
					ui.Row().Key("file-manager-split-divider").
						Style(style.Width(style.Fill), style.Height(Hairline), style.NoShrink(true), style.Background(ThemeBorder()))
				} else {
					ui.Column().Key("file-manager-split-divider").
						Style(style.Height(style.Fill), style.Width(Hairline), style.NoShrink(true), style.Background(ThemeBorder()))
				}

				pane1 := renderFileManagerPane(s, curSnap, pane1Tab, 1, true, readSnap)
				watchPaneFocus(pane1, pane1Tab, "file-manager-pane-1-")
			})
	})
}

// renderFileManagerSplitPathBar 渲染拆分双栏时每栏顶部的极简路径条。
func renderFileManagerSplitPathBar(snap fileManagerPanelSnapshot, tab fileManagerTabSnapshot, keyPrefix string, index int, readSnap func() fileManagerPanelSnapshot) {
	isActivePane := func() bool {
		curSnap := snap
		if readSnap != nil {
			curSnap = readSnap()
		}
		return tab.path == curSnap.active && !(index == 1 && curSnap.splitAnchor == curSnap.splitSide)
	}
	ui.Row().Key(keyPrefix+"split-path-bar").
		Style(
			style.Width(style.Fill),
			style.Height(RowHeight),
			style.Padding(0, Space3),
			style.BorderColor(ThemeBorder()),
			style.Align(style.Center),
			style.NoShrink(true),
			style.BorderWidth(0, 0, Hairline, 0), motionFeedback(),
		).
		Children(func() {
			ui.Text(tab.path).
				Style(style.Dynamic(func() style.Attr {
					color := ThemeSecondaryText()
					if isActivePane() {
						color = ThemePrimaryText()
					}
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(color), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				})).TruncateMiddle().
				Tooltip(tab.path)
		})
}

// renderFileManagerPane 渲染一栏：拆分时顶部有 28px 路径条，不拆分时正文直贴标签栏。
// keyPrefix 按栏区分（file-manager-pane-0- / file-manager-pane-1-），两栏同时渲染时键不冲突。
func renderFileManagerPane(s *chatState, snap fileManagerPanelSnapshot, tab fileManagerTabSnapshot, index int, split bool, readSnap func() fileManagerPanelSnapshot) ui.Element {
	prefix := fmt.Sprintf("file-manager-pane-%d-", index)
	stPane := style.Of(style.Grow(1), style.MinWidth(0), style.MinHeight(0))
	if !split || snap.splitVertical {
		stPane = style.Of(stPane, style.Width(style.Fill))
	} else {
		stPane = style.Of(stPane, style.Height(style.Fill))
	}
	pane := ui.Column().Key(prefix + "pane").Style(stPane).Focusable().FocusRing(false)
	if split {
		pane.ObserveInput(func(ev ui.InputEvent) {
			if ev.Kind == ui.InputPointerDown {
				s.focusFileManagerPane(tab.path, index)
			}
		})
	}
	pane.OnKey(func(k ui.KeyEvent) bool {
		curTab := tab
		if readSnap != nil {
			if latest, ok := readSnap().tabByPath(tab.path); ok {
				curTab = latest
			}
		}
		if fileManagerTabSearchable(curTab) && k.Mods == ui.Cmd && k.Key == ui.KeyF {
			return s.openFileManagerTabFind(curTab, prefix)
		}
		return false
	})
	pane.Children(func() {
		if split {
			renderFileManagerSplitPathBar(snap, tab, prefix, index, readSnap)
		}
		ui.Dynamic(func() {
			curTab := tab
			if readSnap != nil {
				if latest, ok := readSnap().tabByPath(tab.path); ok {
					curTab = latest
				}
			}
			renderFileManagerMetaBar(curTab, prefix)
		})

		// 代码预览自带滚动与选区，直接占满剩余空间；再套 ui.Scroll 会出现两层滚动。
		if fileManagerCodePreviewTab(tab) {
			ui.Column().Key(prefix+"code-body").
				Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(Space2, Space3)).
				Children(func() {
					renderFileManagerFileBody(s, tab, prefix)
				})
			return
		}

		scroll := ui.ScrollView().Key(prefix+"scroll").
			Style(style.Grow(1), style.Width(style.Fill), style.Padding(Space3, Space3))
		if tab.mdPreview && isMarkdownPath(tab.path) && tab.fileErr == "" && tab.kind != "image" && tab.kind != "binary" {
			scroll.Focusable().FocusRing(false)
		}
		scroll.Children(func() {
			renderFileManagerFileBody(s, tab, prefix)
		})
		if st := getFileManagerState(s); st != nil {
			wantFocus := false
			fileManagerMu.Lock()
			if st.pendingPaneFocus && (!split || tab.path == st.active) {
				st.pendingPaneFocus = false
				wantFocus = true
			}
			fileManagerMu.Unlock()
			if wantFocus {
				if tab.mdPreview && isMarkdownPath(tab.path) && tab.fileErr == "" && tab.kind != "image" && tab.kind != "binary" {
					scroll.AutoFocus(ui.FocusOptions{PreventScroll: true})
				} else {
					pane.AutoFocus(ui.FocusOptions{PreventScroll: true})
				}
			}
		}
	})
	return pane
}
