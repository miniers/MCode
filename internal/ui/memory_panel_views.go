package mcodeui

import (
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"mcode/internal/locale"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const (
	memoryModalPadding float32 = Space5
	// panelHeaderHeight 是记忆与上下文面板标题行共用的高度。
	panelHeaderHeight float32 = 56
	// memoryEditTextAreaHeight 是待审编辑记忆正文输入框的高度，兼顾一屏完整显示类型与相似记忆。
	memoryEditTextAreaHeight float32 = 96
	// memoryDetailEditTextAreaHeight 是记忆库右侧原地编辑正文输入框的高度。
	memoryDetailEditTextAreaHeight float32 = 220
	memoryTabHeight                float32 = ControlMD
	memoryMasterPaneWidth          float32 = 310
	memoryWorkingSideWidth         float32 = 210
)

// memoryPanelSnapshot 复制渲染需要的状态，避免渲染过程长时间持锁。
type memoryPanelSnapshot struct {
	backend     string
	open        bool
	tab         int
	projectPath string
	loading     bool
	distilling  bool
	hasThread   bool
	err         string
	busyID      string
	expanded    string

	spaceInfo     MemorySpaceInfo
	spaceLoaded   bool
	creatingSpace bool

	proposals          []MemoryProposal
	selectedProposalID string
	acceptingAll       bool

	editTitle      string
	editContent    string
	editUnitType   string
	editImportance string

	similarFor     string
	similarItems   []MemoryItem
	similarLoading bool
	similarErr     string

	condensing  bool
	condenseErr string

	creating    bool
	creatingReq bool
	newTitle    string
	newContent  string
	newUnitType string
	newScope    string

	searchQuery   string
	searchResults []MemoryItem
	searchLoading bool
	searchErr     string
	searched      bool

	allMemories []MemoryItem
	allLoading  bool
	allErr      string
	allLoaded   bool

	scopeFilter      string
	typeFilter       string
	sortBy           string
	selectedMemoryID string
	editingMemory    bool
	editMemTitle     string
	editMemContent   string
	editMemImp       string
	savingMemory     bool
	movingMemory     bool
	condensingMem    bool

	forgetConfirmID string
	forgettingID    string
	searchNotice    string
	exporting       bool

	wmScope   string
	wmText    string
	wmLoading bool
	wmErr     string
	wmLoaded  bool

	pendingCount int
}

func snapshotMemoryPanel(s *chatState) memoryPanelSnapshot {
	st := getMemoryPanelState(s)
	if st == nil {
		return memoryPanelSnapshot{}
	}
	hasThread := s.chatSelectedThreadID() != ""
	backend := "nmem"
	if s.client != nil {
		backend = s.client.MemoryBackend()
	}
	memoryPanelMu.Lock()
	defer memoryPanelMu.Unlock()
	if backend == "local" && st.tab == memoryTabWorking {
		st.tab = memoryTabPending
	}
	return memoryPanelSnapshot{
		backend:            backend,
		open:               st.open,
		tab:                st.tab,
		projectPath:        st.projectPath,
		loading:            st.loading,
		distilling:         st.distilling,
		hasThread:          hasThread,
		err:                st.err,
		busyID:             st.busyID,
		expanded:           st.expanded,
		spaceInfo:          st.spaceInfo,
		spaceLoaded:        st.spaceLoaded,
		creatingSpace:      st.creatingSpace,
		proposals:          append([]MemoryProposal(nil), st.proposals...),
		selectedProposalID: st.selectedProposalID,
		acceptingAll:       st.acceptingAll,
		editTitle:          st.editTitle,
		editContent:        st.editContent,
		editUnitType:       st.editUnitType,
		editImportance:     st.editImportance,
		similarFor:         st.similarFor,
		similarItems:       append([]MemoryItem(nil), st.similarItems...),
		similarLoading:     st.similarLoading,
		similarErr:         st.similarErr,
		condensing:         st.condensing,
		condenseErr:        st.condenseErr,
		creating:           st.creating,
		creatingReq:        st.creatingReq,
		newTitle:           st.newTitle,
		newContent:         st.newContent,
		newUnitType:        st.newUnitType,
		newScope:           st.newScope,
		searchQuery:        st.searchQuery,
		searchResults:      append([]MemoryItem(nil), st.searchResults...),
		searchLoading:      st.searchLoading,
		searchErr:          st.searchErr,
		searched:           st.searched,
		allMemories:        append([]MemoryItem(nil), st.allMemories...),
		allLoading:         st.allLoading,
		allErr:             st.allErr,
		allLoaded:          st.allLoaded,
		scopeFilter:        st.scopeFilter,
		typeFilter:         st.typeFilter,
		sortBy:             st.sortBy,
		selectedMemoryID:   st.selectedMemoryID,
		editingMemory:      st.editingMemory,
		editMemTitle:       st.editMemTitle,
		editMemContent:     st.editMemContent,
		editMemImp:         st.editMemImp,
		savingMemory:       st.savingMemory,
		movingMemory:       st.movingMemory,
		condensingMem:      st.condensingMem,
		forgetConfirmID:    st.forgetConfirmID,
		forgettingID:       st.forgettingID,
		searchNotice:       st.searchNotice,
		exporting:          st.exporting,
		wmScope:            st.wmScope,
		wmText:             st.wmText,
		wmLoading:          st.wmLoading,
		wmErr:              st.wmErr,
		wmLoaded:           st.wmLoaded,
		pendingCount:       st.pendingCount,
	}
}

func memoryProposalsEqual(a, b []MemoryProposal) bool {
	return slices.EqualFunc(a, b, func(x, y MemoryProposal) bool {
		return x.ID == y.ID && x.Title == y.Title && x.Content == y.Content &&
			x.UnitType == y.UnitType && x.Importance == y.Importance &&
			x.Source == y.Source && x.ThreadID == y.ThreadID &&
			x.Scope == y.Scope && x.TargetMemoryID == y.TargetMemoryID &&
			x.Error == y.Error && slices.Equal(x.Labels, y.Labels)
	})
}

func memoryItemsEqual(a, b []MemoryItem) bool {
	return slices.EqualFunc(a, b, func(x, y MemoryItem) bool {
		return x.ID == y.ID && x.Title == y.Title && x.Content == y.Content &&
			x.UnitType == y.UnitType && x.Importance == y.Importance &&
			x.Scope == y.Scope && x.Space == y.Space &&
			x.CreatedAt.Equal(y.CreatedAt) && x.UpdatedAt.Equal(y.UpdatedAt)
	})
}

// resolveSelectedMemory 返回记忆库当前应展示在右侧详情区的条目（默认取第一条）。
func resolveSelectedMemory(items []MemoryItem, selectedID string) (MemoryItem, bool) {
	if len(items) == 0 {
		return MemoryItem{}, false
	}
	for _, item := range items {
		if item.ID == selectedID {
			return item, true
		}
	}
	return items[0], true
}

// resolveSelectedProposal 返回待审区当前应展示在右侧详情区的提议（默认取第一条）。
func resolveSelectedProposal(proposals []MemoryProposal, selectedID string) (MemoryProposal, bool) {
	if len(proposals) == 0 {
		return MemoryProposal{}, false
	}
	for _, p := range proposals {
		if p.ID == selectedID {
			return p, true
		}
	}
	return proposals[0], true
}

// renderMemoryModal 在根层挂载记忆面板（960×660 双栏工作台，支持拖拽缩放）。
func renderMemoryModal(s *chatState) {
	st := getMemoryPanelState(s)
	if st == nil {
		return
	}
	if s.uiContext() == nil {
		s.bindUIContext(ui.Current())
	}
	viewSig := headerUint64Signal(&memoryPanelMu, &st.viewPub)
	readSnap := func() memoryPanelSnapshot {
		viewSig.Get()
		s.selectionSignal().Get()
		sidebarSettingsSignal(s).Get()
		return snapshotMemoryPanel(s)
	}
	syncProjectPath := func() {
		memoryPanelMu.Lock()
		open := st.open
		loadedPath := st.projectPath
		tab := st.tab
		emptyQuery := strings.TrimSpace(st.searchQuery) == ""
		memoryPanelMu.Unlock()
		if !open || loadedPath != "" {
			return
		}
		if path := s.getSelectedProjectPath(); path != "" {
			s.reloadMemoryProposals()
			s.reloadMemorySpaceInfo()
			if tab == memoryTabSearch && emptyQuery {
				s.reloadAllMemories()
			}
		}
	}

	initSnap := snapshotMemoryPanel(s)
	openSig := ui.NewSignal(initSnap.open)
	ui.Watch(func() bool {
		return readSnap().open
	}, func(on, _ bool) {
		if !on {
			modalDragReset(modalDragMemoryPanel)
		}
		if openSig.Peek() != on {
			openSig.Set(on)
		}
	})
	ui.Watch(func() string {
		if !openSig.Get() {
			return ""
		}
		s.selectionSignal().Get()
		s.catalogSignal().Get()
		return s.getSelectedProjectPath()
	}, func(path, _ string) {
		if path != "" {
			syncProjectPath()
		}
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragMemoryPanel)
			s.closeMemoryPanel()
		}
	})

	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragMemoryPanel, CardKey: "memory-modal-card", Label: "memory-modal-card", Open: openSig}, func() {
		ui.Column().
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					w, _ := modalResizeSheetContentSize(modalDragMemoryPanel, min(MemoryPanelWidth, sz.Width-80), min(MemoryPanelHeight, sz.Height-80), min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return w
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, h := modalResizeSheetContentSize(modalDragMemoryPanel, min(MemoryPanelWidth, sz.Width-80), min(MemoryPanelHeight, sz.Height-80), min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return h
				}),
				style.Overflow(style.Clip),
			).
			Children(func() {
				renderMemoryHeader(s, readSnap)
				renderMemorySpaceFallbackBanner(s, readSnap)
				renderMemoryTabs(s, readSnap)
				renderMemoryBody(s, readSnap)
				modalResizeGrips(modalDragMemoryPanel, MemoryPanelWidth, MemoryPanelHeight)
			})
	})

	renderMemoryCreateDialog(s, readSnap)
}

// renderMemoryHeader 渲染头部（56 高）：图标、标题、空间状态胶囊、提炼/新建/刷新/完成。
func renderMemoryHeader(s *chatState, readSnap func() memoryPanelSnapshot) {
	modalDragHandle(modalDragMemoryPanel, ui.Row().Key("memory-modal-header").
		Style(style.Height(panelHeaderHeight), style.Width(style.Fill), style.Padding(0, memoryModalPadding), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("memory-header-icon").
				Style(style.Width(ControlLG), style.Height(ControlLG), style.Radius(RadiusMD), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent.Alpha(0.18)), style.NoShrink(true)).
				Children(func() {
					ui.Icon(IconBrain()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Accent))
				})

			ui.Text(locale.T("sideMemoryTitle")).
				Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.NoShrink(true), style.TextColor(style.Palette.Text))

			ui.Show(func() bool {
				snap := readSnap()
				return snap.backend != "local" && snap.spaceLoaded && snap.spaceInfo.Space != ""
			}, func() {
				ui.Row().Key("memory-space-pill").
					Style(
						style.Height(ControlSM),
						style.Padding(0, Space3),
						style.Gap(Space2),
						style.Align(style.Center),
						style.Radius(RadiusPill),
						style.NoShrink(true),
						style.Background(func() style.Color {
							if readSnap().spaceInfo.IsDefault {
								return style.Palette.Warning.Alpha(0.16)
							}
							return style.Palette.Accent.Alpha(0.14)
						}),
					).
					Children(func() {
						ui.Text(func() string {
							info := readSnap().spaceInfo
							if info.IsDefault {
								return info.Space + " · " + locale.T("sideMemorySpaceFallbackTag")
							}
							if info.SharedGlobal {
								return info.Space + " · " + locale.T("sideMemorySpaceSharedGlobal")
							}
							return info.Space
						}).Style(
							style.FontSize(uiFontBind(TypeCaption)),
							style.Font("monospace"),
							style.SingleLine(true),
							style.TextColor(style.Palette.Text),
						)
					})
			})

			ui.Spacer()

			ui.Show(func() bool { return readSnap().backend != "local" }, func() {
				Button(ButtonOpts{
					Icon: IconSparkles(),
					Text: locale.T("sideMemoryDistillThread"),
					Disabled: func() bool {
						snap := readSnap()
						return !snap.hasThread || snap.distilling
					},
					OnClick: func() { s.distillCurrentThread() },
					Variant: ButtonSecondary,
				}).Key("memory-distill-btn").Style(style.NoShrink(true))
			})

			Button(ButtonOpts{
				Icon:    IconPlus(),
				Text:    locale.T("sideMemoryNew"),
				Variant: ButtonPrimary,
				OnClick: func() { s.requestCreateMemoryProposal() },
			}).Key("memory-new-btn").Style(style.NoShrink(true))

			Button(ButtonOpts{
				Icon: IconRefreshCw(),
				Text: locale.T("sideFileRefresh"),
				Loading: func() bool {
					snap := readSnap()
					return snap.loading || (snap.tab == memoryTabSearch && (snap.searchLoading || snap.allLoading)) || (snap.tab == memoryTabWorking && snap.wmLoading)
				},
				OnClick: func() {
					snap := snapshotMemoryPanel(s)
					s.reloadMemoryProposals()
					s.reloadMemorySpaceInfo()
					s.refreshPendingMemoryCount(true)
					if snap.tab == memoryTabSearch {
						if strings.TrimSpace(snap.searchQuery) != "" {
							s.searchMemories()
						} else {
							s.reloadAllMemories()
						}
					} else if snap.tab == memoryTabWorking {
						s.reloadWorkingMemory()
					}
				},
				Variant: ButtonSecondary,
			}).Key("memory-refresh-btn").Style(style.NoShrink(true))

			Button(ButtonOpts{
				Text:    locale.T("commonDone"),
				Variant: ButtonSecondary,
				OnClick: func() { s.closeMemoryPanel() },
			}).Key("memory-done-btn").Style(style.NoShrink(true))
		}))
}

// renderMemorySpaceFallbackBanner 当项目尚未建立独立空间（回落 default）时提示并支持一键创建。
func renderMemorySpaceFallbackBanner(s *chatState, readSnap func() memoryPanelSnapshot) {
	ui.Show(func() bool {
		snap := readSnap()
		return snap.backend != "local" && snap.spaceLoaded && snap.spaceInfo.IsDefault && snap.spaceInfo.CanCreate
	}, func() {
		ui.Row().Key("memory-space-fallback-banner").
			Style(
				style.Width(style.Fill),
				style.Padding(Space2, memoryModalPadding),
				style.Gap(Space3),
				style.Align(style.Center),
				style.Background(style.Palette.Warning.Alpha(0.12)),
				style.BorderColor(style.Palette.Border),
				style.BorderWidth(0, 0, Hairline, 0),
			).
			Children(func() {
				ui.Text(locale.T("sideMemorySpaceFallbackBanner")).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.Grow(1), style.MinWidth(0), style.TextColor(style.Palette.Text))
				ui.Dynamic(func() {
					cand := readSnap().spaceInfo.Candidate
					Button(ButtonOpts{
						Text:     locale.T("sideMemoryCreateSpaceAction", "space", cand),
						Size:     ControlSM,
						Variant:  ButtonPrimary,
						Loading:  func() bool { return readSnap().creatingSpace },
						Disabled: func() bool { return readSnap().creatingSpace },
						OnClick:  func() { s.createProjectMemorySpace() },
					}).Key("memory-create-space-btn").Style(style.NoShrink(true))
				})
			})
	})
}

// renderMemoryTabs 渲染三个标签页：待审、全部记忆、Working Memory。
func renderMemoryTabs(s *chatState, readSnap func() memoryPanelSnapshot) {
	ui.Row().Key("memory-modal-tabs").
		Style(style.Width(style.Fill), style.Padding(Space2, memoryModalPadding), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Dynamic(func() {
				snap := readSnap()
				allCount := 0
				if snap.allLoaded && !snap.allLoading {
					allCount = len(snap.allMemories)
				}
				renderMemoryTabButton(s, memoryTabPending, locale.T("sideMemoryTabPending"), snap.tab == memoryTabPending, snap.pendingCount)
				renderMemoryTabButton(s, memoryTabSearch, locale.T("sideMemoryTabAll"), snap.tab == memoryTabSearch, allCount)
				if snap.backend != "local" {
					renderMemoryTabButton(s, memoryTabWorking, "Working Memory", snap.tab == memoryTabWorking, 0)
				}
			})
			ui.Spacer()
			ui.Text(func() string { return readSnap().projectPath }).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))
		})
}

// renderMemoryTabButton 渲染单个标签页按钮，count>0 时显示数量徽标。
func renderMemoryTabButton(s *chatState, tab int, label string, active bool, count int) {
	TabButton(TabButtonProps{Key: "memory-tab-" + strconv.Itoa(tab), Label: label, Active: func() bool { return active }}, func() {
		ui.Text(label).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.TextColor(style.Palette.Text))
		if count > 0 {
			tone := ToneNeutral
			if active {
				tone = ToneAccent
			}
			badgeKey := "memory-tab-count-" + strconv.Itoa(tab)
			if tab == memoryTabPending {
				badgeKey = "memory-pending-count"
			}
			Badge(badgeKey, strconv.Itoa(count), tone)
		}
	}).Style(style.Height(memoryTabHeight), style.Gap(Space2), style.Align(style.Center)).OnClick(func() { s.switchMemoryTab(tab) })
}

// renderMemoryBody 渲染当前标签页内容。
func renderMemoryBody(s *chatState, readSnap func() memoryPanelSnapshot) {
	tabMemo := ui.NewMemo(func() int { return readSnap().tab })
	ui.DynamicOn(tabMemo.Get, func(tab int) {
		switch tab {
		case memoryTabSearch:
			renderMemorySearchTab(s, readSnap)
		case memoryTabWorking:
			renderMemoryWorkingTab(s, readSnap)
		default:
			renderMemoryPendingTab(s, readSnap)
		}
	})
}

// renderMemoryErrorBanner 渲染红色错误条，带「忽略」。
func renderMemoryErrorBanner(s *chatState, key, msg string) {
	Banner(BannerProps{
		Key:      "memory-error-banner-" + key,
		Tone:     ToneDanger,
		Text:     msg,
		Action:   locale.T("sideMemoryDismiss"),
		OnAction: func() { s.dismissMemoryPanelError() },
	})
}

// memoryUnitTypeOptions 是可选的固定记忆类型，顺序即展示顺序。
var memoryUnitTypeOptions = []string{"fact", "preference", "decision", "plan", "procedure", "learning", "context", "event"}

// renderMemoryPendingTab 渲染待审页：双栏布局（左虚拟列表 + 右审阅与编辑详情）。
func renderMemoryPendingTab(s *chatState, readSnap func() memoryPanelSnapshot) {
	ms := getMemoryPanelState(s)
	proposalsMemo := ui.NewMemoFunc(func() []MemoryProposal {
		return readSnap().proposals
	}, memoryProposalsEqual)
	selectedIDMemo := ui.NewMemo(func() string {
		snap := readSnap()
		p, ok := resolveSelectedProposal(snap.proposals, snap.selectedProposalID)
		if !ok {
			return ""
		}
		return p.ID
	})

	ui.Column().Key("memory-pending-view").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Show(func() bool {
			snap := readSnap()
			return snap.err != "" && !snap.creating
		}, func() {
			ui.Dynamic(func() {
				if msg := readSnap().err; msg != "" {
					renderMemoryErrorBanner(s, "panel", msg)
				}
			})
		})

		ui.Show(func() bool { return len(proposalsMemo.Get()) == 0 }, func() {
			ui.Column().Key("memory-pending-empty").
				Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Show(func() bool { return readSnap().loading }, func() {
						LoadingIndicator("memory-pending-loading", "", IconMD)
					})
					ui.Show(func() bool { return !readSnap().loading }, func() {
						EmptyState(EmptyStateProps{Icon: IconBrain(), Title: locale.T("sideMemoryNoPendingTitle"), Description: locale.T("sideMemoryNoPendingDesc")})
					})
				})
		})

		if ms != nil {
			ui.Show(func() bool { return len(proposalsMemo.Get()) > 0 }, func() {
				// 顶部统计与批量接受条。
				ui.Row().Key("memory-pending-bar").
					Style(style.Width(style.Fill), style.Padding(Space2, memoryModalPadding), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
					Children(func() {
						ui.Text(func() string {
							return locale.T("sideMemoryPendingCount", "count", len(proposalsMemo.Get()))
						}).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
						ui.Spacer()
						Button(ButtonOpts{
							Icon:     IconCheck(),
							Text:     locale.T("sideMemoryAcceptAll"),
							Size:     ControlSM,
							Variant:  ButtonSecondary,
							Loading:  func() bool { return readSnap().acceptingAll },
							Disabled: func() bool { snap := readSnap(); return snap.acceptingAll || snap.busyID != "" },
							OnClick:  func() { s.acceptAllMemoryProposals() },
						}).Key("memory-accept-all-btn").Style(style.NoShrink(true))
					})

				// 左右双栏主体。
				ui.Row().Key("memory-pending-split").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					// 左栏：待审提议虚拟列表。
					ui.Column().Key("memory-pending-master").
						Style(style.Width(memoryMasterPaneWidth), style.NoShrink(true), style.Height(style.Fill), style.MinHeight(0), style.BorderColor(style.Palette.Border), style.BorderWidth(0, Hairline, 0, 0)).
						Children(func() {
							list := ui.List(proposalsMemo, func(p MemoryProposal) string { return p.ID }, func(p MemoryProposal, _ ui.ListRow) {
								renderMemoryProposalListRow(s, readSnap, p)
							}).Key("memory-pending-list").
								Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(Space1), style.Padding(Space2))
							if listEl, ok := any(list).(*ui.ListElement[MemoryProposal, string]); ok {
								if takeMemoryListReset(ms, false) {
									listEl.ScrollTo(0, style.Start)
								}
								ui.Effect(func() {
									_ = readSnap()
									if takeMemoryListReset(ms, false) {
										listEl.ScrollTo(0, style.Start)
									}
								})
							}
						})

					// 右栏：当前选中提议的审阅、自动范围建议与编辑详情。
					ui.Column().Key("memory-pending-detail").
						Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.MinHeight(0)).
						Children(func() {
							ui.DynamicOn(selectedIDMemo.Get, func(selID string) {
								if selID == "" {
									return
								}
								renderMemoryProposalDetailPane(s, readSnap, selID)
							})
						})
				})
			})
		}
	})
}

// renderMemoryProposalListRow 渲染左侧待审列表的一条精简卡片；点击选中并展开编辑。
func renderMemoryProposalListRow(s *chatState, readSnap func() memoryPanelSnapshot, p MemoryProposal) {
	isSelected := func() bool {
		snap := readSnap()
		sel, ok := resolveSelectedProposal(snap.proposals, snap.selectedProposalID)
		return ok && sel.ID == p.ID
	}
	ui.Column().Key("memory-proposal-row-"+p.ID).
		Label(p.Title).
		Focusable().
		OnClick(func() { s.selectMemoryProposal(p.ID, true) }).
		Style(
			style.Width(style.Fill),
			style.Padding(Space3),
			style.Gap(Space1),
			style.Radius(RadiusMD),
			style.Cursor(style.CursorPointer),
			style.Background(func() style.Color {
				if isSelected() {
					return style.Palette.Accent.Alpha(0.14)
				}
				return style.Color{}
			}),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.06))),
		).
		Children(func() {
			ui.Text(p.Title).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.MaxLines(2), style.Width(style.Fill), style.TextColor(style.Palette.Text))
			ui.Text(p.Content).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.MaxLines(2), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
			ui.Row().Key("memory-proposal-row-meta-"+p.ID).
				Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space1), style.GapY(Space1), style.Align(style.Center)).
				Children(func() {
					scopeLabel := locale.T("sideMemoryScopeProject")
					scopeTone := ToneAccent
					if p.Scope == memoryScopeGlobal {
						scopeLabel = locale.T("sideMemoryScopeGlobal")
						scopeTone = ToneWarning
					}
					Badge(nil, scopeLabel, scopeTone)
					memoryChip(memoryUnitTypeLabel(p.UnitType))
					if p.TargetMemoryID != "" {
						memoryChip(locale.T("sideMemoryOverwriteBadge"))
					}
				})
		})
}

// renderMemoryProposalDetailPane 渲染右侧待审提议详情、自动范围判定、编辑区、相似记忆与固定底栏。
func renderMemoryProposalDetailPane(s *chatState, readSnap func() memoryPanelSnapshot, propID string) {
	findProp := func() MemoryProposal {
		snap := readSnap()
		for _, item := range snap.proposals {
			if item.ID == propID {
				return item
			}
		}
		return MemoryProposal{ID: propID}
	}
	isExpanded := func() bool { return readSnap().expanded == propID }
	isBusy := func() bool {
		snap := readSnap()
		return snap.busyID == propID || snap.acceptingAll
	}
	initP := MemoryProposal{ID: propID}
	for _, item := range snapshotMemoryPanel(s).proposals {
		if item.ID == propID {
			initP = item
			break
		}
	}

	ui.Column().Key("memory-proposal-detail-wrap-"+propID).
		Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).
		Children(func() {
			ui.ScrollView().Key("memory-proposal-detail-scroll-"+propID).
				Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space4, Space5)).
				Children(func() {
					ui.Column().Key("memory-proposal-detail-body-"+propID).
						Style(style.Width(style.Fill), style.Gap(Space3)).
						Children(func() {
							// 标题与元信息。
							ui.Text(func() string { return findProp().Title }).
								Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.Width(style.Fill), style.TextColor(style.Palette.Text))

							ui.Row().Key("memory-proposal-meta-"+propID).
								Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
								Children(func() {
									ui.Dynamic(func() {
										p := findProp()
										memoryChip(memoryUnitTypeLabel(p.UnitType))
										memoryChip(locale.T("sideMemoryImportanceValue", "value", formatImportance(p.Importance)))
										memoryChip(memorySourceLabel(p.Source))
										threadText, threadLabel := memoryThreadChip(p.ThreadID)
										memoryChipLabel(threadText, threadLabel)
										if p.TargetMemoryID != "" {
											memoryChip(locale.T("sideMemoryOverwriteBadge"))
										}
									})
								})

							// 错误条。
							ui.Show(func() bool { return findProp().Error != "" }, func() {
								ui.Dynamic(func() {
									if msg := findProp().Error; msg != "" {
										Banner(BannerProps{
											Key:  "memory-proposal-error-" + propID,
											Tone: ToneDanger,
											Text: msg,
										})
									}
								})
							})

							// 折叠态：直接阅读正文全文。
							ui.Show(func() bool { return !isExpanded() }, func() {
								ui.Column().Key("memory-proposal-preview-"+propID).
									Style(style.Width(style.Fill), style.Padding(Space3), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.04))).
									Children(func() {
										ui.Text(func() string { return findProp().Content }).
											Style(style.FontSize(uiFontBind(TypeBody)), style.LineHeight(1.5), style.Width(style.Fill), style.TextColor(style.Palette.Text))
									})
							})

							// 展开态：完整编辑区 + AI 精简 + 相似记忆合并。
							motionUnfoldBody("memory-proposal-editor-unfold-"+propID, isExpanded, func() {
								initSnap := snapshotMemoryPanel(s)
								titleSig := ui.NewSignal(initSnap.editTitle)
								contentSig := ui.NewSignal(initSnap.editContent)
								impSig := ui.NewSignal(initSnap.editImportance)
								lastTitle := initSnap.editTitle
								lastContent := initSnap.editContent
								lastImp := initSnap.editImportance

								ui.Watch(func() string { return readSnap().editTitle }, func(v, _ string) {
									if v != lastTitle {
										lastTitle = v
										if titleSig.Peek() != v {
											titleSig.Set(v)
										}
									}
								})
								watchChange(titleSig.Get, func(v, _ string) {
									if v == lastTitle {
										return
									}
									lastTitle = v
									s.setMemoryEdit("title", v)
								})

								ui.Watch(func() string { return readSnap().editContent }, func(v, _ string) {
									if v != lastContent {
										lastContent = v
										if contentSig.Peek() != v {
											contentSig.Set(v)
										}
									}
								})
								watchChange(contentSig.Get, func(v, _ string) {
									if v == lastContent {
										return
									}
									lastContent = v
									s.setMemoryEdit("content", v)
								})

								ui.Watch(func() string { return readSnap().editImportance }, func(v, _ string) {
									if v != lastImp {
										lastImp = v
										if impSig.Peek() != v {
											impSig.Set(v)
										}
									}
								})
								watchChange(impSig.Get, func(v, _ string) {
									if v == lastImp {
										return
									}
									lastImp = v
									s.setMemoryEdit("importance", v)
								})

								ui.Column().Key("memory-proposal-editor-wrap-"+propID).Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
									// 相似记忆区块放在编辑区上方，审阅时无需滚动即可发现重复记忆并一键合并。
									ui.Dynamic(func() {
										snap := readSnap()
										renderMemorySimilarBlock(s, snap, findProp(), snap.busyID == propID)
									})
									ui.Show(func() bool { return findProp().TargetMemoryID != "" }, func() {
										Banner(BannerProps{
											Key:  "memory-edit-target-hint-" + propID,
											Tone: ToneWarning,
											Text: locale.T("sideMemoryOverwriteHint"),
										})
									})
									ui.TextInput(titleSig).
										Key("memory-edit-title-" + propID).
										Label(locale.T("sideMemoryFieldTitle")).
										Style(style.Width(style.Fill))
									ui.TextArea(contentSig).
										Key("memory-edit-content-"+propID).
										Label(locale.T("sideMemoryFieldContent")).
										Style(style.Height(memoryEditTextAreaHeight), style.Width(style.Fill), style.FontSize(uiFontBind(TypeFootnote)), style.Font("monospace"), style.LineHeight(1.4), style.TextColor(style.Palette.Text))
									ui.Row().Key("memory-edit-count-"+propID).
										Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space3), style.GapY(Space1), style.Align(style.Center)).
										Children(func() {
											contentRunes := func() int {
												return utf8.RuneCountInString(contentSig.Get())
											}
											ui.Text(func() string {
												return locale.T("sideMemoryCharCount", "count", contentRunes())
											}).Style(
												style.FontSize(uiFontBind(TypeCaption)),
												style.TextColor(style.Palette.TextMuted),
												style.When(func() bool { return contentRunes() > 600 }, style.TextColor(style.Palette.Warning)),
											)
											ui.Show(func() bool { return contentRunes() > 600 }, func() {
												ui.Text(locale.T("sideMemoryCharLimitHint")).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Warning))
											})
											ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
											ui.Show(func() bool { return readSnap().condensing }, func() {
												LoadingIndicator(nil, "", IconSM)
											})
											condenseText := locale.T("sideMemoryAICondense")
											if initP.TargetMemoryID != "" {
												condenseText = locale.T("sideMemoryAIMergeCondense")
											}
											Button(ButtonOpts{
												Text:     condenseText,
												Size:     ControlXS,
												Disabled: func() bool { return readSnap().condensing || isBusy() },
												OnClick:  func() { s.condenseMemoryDraft() },
												Variant:  ButtonSecondary,
											}).Key("memory-condense-btn-" + propID).Style(style.NoShrink(true))
											ui.Show(func() bool { return readSnap().condenseErr != "" }, func() {
												ui.Text(func() string { return readSnap().condenseErr }).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
											})
										})
									ui.Column().Key("memory-edit-unit-"+propID).Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
										ui.Text(locale.T("sideMemoryFieldType")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
										ui.Dynamic(func() {
											unit := strings.TrimSpace(readSnap().editUnitType)
											ui.Row().Key("memory-edit-unit-options-"+propID).
												Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space1), style.GapY(Space1), style.Align(style.Center)).
												Children(func() {
													for _, option := range memoryUnitTypeOptions {
														unitOption := option
														variant := ButtonSecondary
														if unitOption == unit {
															variant = ButtonPrimary
														}
														Button(ButtonOpts{
															Text:     memoryUnitTypeLabel(unitOption),
															Variant:  variant,
															Size:     ControlXS,
															Disabled: isBusy,
															OnClick: func() {
																s.setMemoryEdit("unit", unitOption)
																s.invalidateMemoryPanel()
															},
														}).Key("memory-edit-unit-" + propID + "-" + unitOption).Style(style.NoShrink(true))
													}
												})
										})
									})
									if len(initP.Labels) > 0 {
										ui.Row().Key("memory-edit-labels-"+propID).
											Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
											Children(func() {
												ui.Text(locale.T("sideMemoryFieldTags")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
												for _, label := range initP.Labels {
													memoryChip(label)
												}
											})
									}
									ui.Row().Key("memory-edit-actions-"+propID).
										Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space3), style.GapY(Space2), style.Align(style.Center)).
										Children(func() {
											ui.TextInput(impSig).
												Placeholder("0.5").
												Key("memory-edit-importance-"+propID).
												Label(locale.T("sideMemoryImportanceLabel")).
												Style(style.Width(130), style.NoShrink(true))
											ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
											Button(ButtonOpts{
												Text:     locale.T("sideMemorySaveEdits"),
												Variant:  ButtonPrimary,
												Disabled: isBusy,
												OnClick:  func() { s.saveMemoryProposalEdits() },
											}).Key("memory-save-edits-btn-" + propID).Style(style.NoShrink(true))
											Button(ButtonOpts{
												Text:    locale.T("sideSidebarCollapse"),
												OnClick: func() { s.toggleMemoryProposalExpand(propID) },
												Variant: ButtonSecondary,
											}).Key("memory-collapse-btn-" + propID).Style(style.NoShrink(true))
										})
								})
							})

							// 写入目标空间与自动判断理由放在正文/编辑区下方，方便审阅后顺手确认落点。
							ui.Show(func() bool { return findProp().TargetMemoryID == "" }, func() {
								ui.Column().Key("memory-proposal-scope-box-"+propID).
									Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.06))).
									Children(func() {
										ui.Row().Key("memory-proposal-scope-row-"+propID).
											Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).
											Children(func() {
												ui.Text(locale.T("sideMemoryWriteTo")).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
												ui.Dynamic(func() {
													p := findProp()
													renderMemoryScopeOption(s, p, memoryScopeProject, locale.T("sideMemoryScopeProject"), isBusy)
													renderMemoryScopeOption(s, p, memoryScopeGlobal, locale.T("sideMemoryScopeGlobal"), isBusy)
												})
											})
										ui.Text(func() string {
											if s.client == nil {
												return ""
											}
											p := findProp()
											inferred, reason := s.client.ClassifyMemoryScope(p.ProjectPath, p.Title, p.Content, p.UnitType)
											targetLabel := locale.T("sideMemoryScopeProject")
											if inferred == memoryScopeGlobal {
												targetLabel = locale.T("sideMemoryScopeGlobal")
											}
											return locale.T("sideMemoryAutoJudge") + " → " + targetLabel + "：" + reason
										}).Style(style.FontSize(uiFontBind(TypeCaption)), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
									})
							})
						})
				})

			// 固定底栏：拒绝 / 查看编辑 / 接受并写入。
			ui.Row().Key("memory-proposal-actions-"+propID).
				Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
				Children(func() {
					Button(ButtonOpts{
						Icon:     IconX(),
						Text:     locale.T("sideMemoryReject"),
						Variant:  ButtonDanger,
						Disabled: isBusy,
						OnClick:  func() { s.rejectMemoryProposal(propID) },
					}).Key("memory-reject-btn-" + propID).Style(style.NoShrink(true))
					ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
					ui.Show(isBusy, func() {
						LoadingIndicator(nil, "", IconSM)
					})
					ui.Dynamic(func() {
						text := locale.T("sideMemoryViewEdit")
						if isExpanded() {
							text = locale.T("sideSidebarCollapse")
						}
						Button(ButtonOpts{
							Text:    text,
							OnClick: func() { s.toggleMemoryProposalExpand(propID) },
							Variant: ButtonSecondary,
						}).Key("memory-view-edit-btn-" + propID).Style(style.NoShrink(true))
					})
					Button(ButtonOpts{
						Icon:     IconCheck(),
						Text:     locale.T("sideMemoryAcceptWrite"),
						Variant:  ButtonPrimary,
						Disabled: isBusy,
						OnClick:  func() { s.acceptMemoryProposal(propID) },
					}).Key("memory-accept-btn-" + propID).Style(style.NoShrink(true))
				})
		})
}

// renderMemorySimilarBlock 渲染「相似的已有记忆」。
func renderMemorySimilarBlock(s *chatState, snap memoryPanelSnapshot, p MemoryProposal, busy bool) {
	if snap.similarFor != p.ID {
		return
	}
	ui.Column().Key("memory-similar-"+p.ID).Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
		ui.Text(locale.T("sideMemorySimilarTitle")).Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
		switch {
		case snap.similarLoading:
			ui.Row().Key("memory-similar-loading-"+p.ID).
				Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					LoadingIndicator(nil, locale.T("sideMemorySearchingSimilar"), IconSM).Style(style.Grow(1), style.MinWidth(0))
				})
		case snap.similarErr != "":
			ui.Text(snap.similarErr).Style(style.FontSize(uiFontBind(TypeCaption)), style.Width(style.Fill), style.TextColor(style.Palette.Danger))
		case len(snap.similarItems) == 0:
			ui.Text(locale.T("sideMemoryNoSimilar")).Style(style.FontSize(uiFontBind(TypeCaption)), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
		default:
			for _, item := range snap.similarItems {
				renderMemorySimilarItem(s, p, item, busy)
			}
		}
	})
}

// renderMemorySimilarItem 渲染一条相似记忆。
func renderMemorySimilarItem(s *chatState, p MemoryProposal, item MemoryItem, busy bool) {
	selected := p.TargetMemoryID != "" && p.TargetMemoryID == item.ID
	ui.Row().Key("memory-similar-item-"+p.ID+"-"+item.ID).
		Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space3), style.Align(style.Start), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.10))).
		Children(func() {
			ui.Column().Key("memory-similar-body-"+p.ID+"-"+item.ID).
				Style(style.Grow(1), style.MinWidth(0), style.Gap(Space1)).
				Children(func() {
					ui.Text(item.Title).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.SingleLine(true), style.Width(style.Fill), style.MinWidth(0), style.TextColor(style.Palette.Text))
					ui.Text(item.Content).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.MaxLines(2), style.Width(style.Fill), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))
					ui.Row().Key("memory-similar-meta-"+p.ID+"-"+item.ID).
						Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
						Children(func() {
							memoryChip(memoryUnitTypeLabel(item.UnitType))
						})
				})
			ui.Column().Key("memory-similar-action-"+p.ID+"-"+item.ID).
				Style(style.NoShrink(true), style.Gap(Space1), style.Align(style.End)).
				Children(func() {
					if selected {
						ui.Text(locale.T("sideMemorySelectedMergeTarget")).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.SingleLine(true), style.NoShrink(true), style.TextColor(style.Palette.Accent))
						Button(ButtonOpts{
							Text:     locale.T("sideMemoryCancelMerge"),
							Size:     ControlSM,
							Disabled: func() bool { return busy },
							OnClick:  func() { s.setMemoryProposalTarget(p.ID, "") },
							Variant:  ButtonSecondary,
						}).Key("memory-cancel-merge-btn-" + p.ID + "-" + item.ID).Style(style.NoShrink(true))
						return
					}
					Button(ButtonOpts{
						Text:     locale.T("sideMemoryMergeIntoThis"),
						Size:     ControlSM,
						Disabled: func() bool { return busy },
						OnClick:  func() { s.setMemoryProposalTarget(p.ID, item.ID) },
						Variant:  ButtonSecondary,
					}).Key("memory-merge-btn-" + p.ID + "-" + item.ID).Style(style.NoShrink(true))
				})
		})
}

// renderMemoryScopeOption 渲染写入空间的单个选项：选中项用主色高亮，点击未选中项才切换。
func renderMemoryScopeOption(s *chatState, p MemoryProposal, scope, text string, busy func() bool) {
	selected := (p.Scope == memoryScopeGlobal) == (scope == memoryScopeGlobal)
	variant := ButtonSecondary
	if selected {
		variant = ButtonPrimary
	}
	props := ButtonOpts{
		Text:     text,
		Label:    text,
		Variant:  variant,
		Size:     ControlSM,
		Disabled: busy,
	}
	if !selected {
		props.OnClick = func() { s.toggleMemoryProposalScope(p.ID) }
	}
	Button(props).Key("memory-scope-" + p.ID + "-" + scope).Style(style.NoShrink(true))
}

// memoryChip 渲染一枚只读元信息徽标。
func memoryChip(text string) {
	memoryChipLabel(text, text)
}

// memoryChipLabel 渲染徽标，并单独指定悬停/无障碍名称。
func memoryChipLabel(text, label string) {
	chip := Badge(nil, text, ToneNeutral)
	if label != "" {
		chip.Label(label)
	}
}

// memoryUnitTypeLabel 把记忆类型转成中文标签。
func memoryUnitTypeLabel(unit string) string {
	switch strings.TrimSpace(unit) {
	case "fact":
		return locale.T("sideMemoryUnitFact")
	case "insight":
		return locale.T("sideMemoryUnitInsight")
	case "preference":
		return locale.T("sideMemoryUnitPreference")
	case "decision":
		return locale.T("sideMemoryUnitDecision")
	case "plan":
		return locale.T("sideMemoryUnitPlan")
	case "procedure":
		return locale.T("sideMemoryUnitProcedure")
	case "learning":
		return locale.T("sideMemoryUnitLearning")
	case "context":
		return locale.T("sideMemoryUnitContext")
	case "event":
		return locale.T("sideMemoryUnitEvent")
	case "digest":
		return locale.T("sideMemoryUnitSummary")
	case "":
		return locale.T("sideMemoryUnitUncategorized")
	default:
		return unit
	}
}

// memorySourceLabel 把提议来源转成中文标签。
func memorySourceLabel(source string) string {
	switch strings.TrimSpace(source) {
	case "agent":
		return locale.T("sideMemorySourceAgent")
	case "user":
		return locale.T("sideMemorySourceUser")
	case "distill":
		return locale.T("sideMemorySourceDistill")
	case "inbox-migration":
		return locale.T("sideMemorySourceMigration")
	case "":
		return locale.T("sideMemorySourceUnknown")
	default:
		return source
	}
}

// memoryThreadChip 返回线程徽标的短文案与完整名称。
func memoryThreadChip(threadID string) (text, label string) {
	id := strings.TrimSpace(threadID)
	if id == "" {
		msg := locale.T("sideMemoryNoThread")
		return msg, msg
	}
	runes := []rune(id)
	if len(runes) <= 8 {
		msg := locale.T("sideMemoryThreadID", "id", id)
		return msg, msg
	}
	return locale.T("sideMemoryThreadID", "id", string(runes[:8])), locale.T("sideMemoryThreadID", "id", id)
}

// renderMemoryCreateDialog 渲染「新建记忆」表单：可视化类型胶囊、自动范围判断、支持直接写入或加入待审。
func renderMemoryCreateDialog(s *chatState, readSnap func() memoryPanelSnapshot) {
	creatingSig := ui.NewSignal(snapshotMemoryPanel(s).creating)
	ui.Watch(func() bool {
		return readSnap().creating
	}, func(on, _ bool) {
		if creatingSig.Peek() != on {
			creatingSig.Set(on)
		}
	})
	ui.Watch(creatingSig.Get, func(on, prev bool) {
		if prev && !on {
			modalDragReset(modalDragMemoryCreate)
			if readSnap().creating {
				s.cancelCreateMemoryProposal()
			}
		}
	})

	winSize := ui.Current().Size()
	Sheet(SheetProps{Key: modalDragMemoryCreate, CardKey: "memory-create-card", Label: "memory-create-card", Open: creatingSig}, func() {
		initSnap := snapshotMemoryPanel(s)
		titleSig := ui.NewSignal(initSnap.newTitle)
		contentSig := ui.NewSignal(initSnap.newContent)
		lastTitle, lastContent := initSnap.newTitle, initSnap.newContent

		ui.Watch(func() string { return readSnap().newTitle }, func(v, _ string) {
			if v != lastTitle {
				lastTitle = v
				if titleSig.Peek() != v {
					titleSig.Set(v)
				}
			}
		})
		watchChange(titleSig.Get, func(v, _ string) {
			if v != lastTitle {
				lastTitle = v
				s.setMemoryNewField("title", v)
			}
		})
		ui.Watch(func() string { return readSnap().newContent }, func(v, _ string) {
			if v != lastContent {
				lastContent = v
				if contentSig.Peek() != v {
					contentSig.Set(v)
				}
			}
		})
		watchChange(contentSig.Get, func(v, _ string) {
			if v != lastContent {
				lastContent = v
				s.setMemoryNewField("content", v)
			}
		})

		ui.Column().
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					w, _ := modalResizeSize(modalDragMemoryCreate, 540, 520, min(380, max(0, sz.Width-modalDragPanelInset)), min(300, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return w
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, h := modalResizeSize(modalDragMemoryCreate, 540, 520, min(380, max(0, sz.Width-modalDragPanelInset)), min(300, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return h
				}),
				style.Grow(1),
				style.Padding(Space5),
				style.Gap(Space3),
			).
			Children(func() {
				modalDragHandle(modalDragMemoryCreate, ui.Row().Key("memory-create-title-row").Style(style.Width(style.Fill)).Children(func() {
					ui.Text(locale.T("sideMemoryNew")).Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				}))
				TextField(TextFieldProps{Key: "memory-new-title", Value: titleSig, Label: locale.T("sideMemoryFieldTitle"), Placeholder: locale.T("sideMemoryNewTitlePlaceholder"), FillWidth: true, AutoFocus: true, OnChange: func(value string) {
					lastTitle = value
					s.setMemoryNewField("title", value)
				}})
				ui.TextArea(contentSig).
					Key("memory-new-content").
					Label(locale.T("sideMemoryFieldContent")).
					Style(
						style.Height(func() float32 {
							sz := winSize.Get()
							_, height := modalResizeSize(modalDragMemoryCreate, 540, 520, min(380, max(0, sz.Width-modalDragPanelInset)), min(300, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
							return max(72, height-360)
						}),
						style.Width(style.Fill),
						style.FontSize(uiFontBind(TypeFootnote)),
						style.Font("monospace"),
						style.LineHeight(1.4),
						style.TextColor(style.Palette.Text),
					)
				// 类型胶囊选择（告别手填）。
				ui.Column().Key("memory-new-unit-wrap").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
					ui.Text(locale.T("sideMemoryFieldType")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					ui.Dynamic(func() {
						cur := strings.TrimSpace(readSnap().newUnitType)
						ui.Row().Key("memory-new-unit-chips").
							Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space1), style.GapY(Space1), style.Align(style.Center)).
							Children(func() {
								for _, option := range memoryUnitTypeOptions {
									opt := option
									variant := ButtonSecondary
									if cur == opt {
										variant = ButtonPrimary
									}
									Button(ButtonOpts{
										Text:    memoryUnitTypeLabel(opt),
										Size:    ControlXS,
										Variant: variant,
										OnClick: func() {
											s.setMemoryNewField("unit", opt)
											s.invalidateMemoryPanel()
										},
									}).Key("memory-new-unit-" + opt).Style(style.NoShrink(true))
								}
							})
					})
				})
				// 写入空间选择 + 实时规则预判。
				ui.Column().Key("memory-new-scope-wrap").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
					ui.Text(locale.T("sideMemoryWriteTo")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					ui.Dynamic(func() {
						cur := readSnap().newScope
						if cur == "" {
							cur = memoryScopeAuto
						}
						scopeChoices := [][2]string{
							{memoryScopeAuto, locale.T("sideMemoryAutoJudge")},
							{memoryScopeProject, locale.T("sideMemoryScopeProject")},
							{memoryScopeGlobal, locale.T("sideMemoryScopeGlobal")},
						}
						ui.Row().Key("memory-new-scope-options").
							Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).
							Children(func() {
								for _, sc := range scopeChoices {
									val, label := sc[0], sc[1]
									variant := ButtonSecondary
									if cur == val {
										variant = ButtonPrimary
									}
									Button(ButtonOpts{
										Text:    label,
										Size:    ControlSM,
										Variant: variant,
										OnClick: func() {
											s.setMemoryNewField("scope", val)
											s.invalidateMemoryPanel()
										},
									}).Key("memory-new-scope-" + val).Style(style.NoShrink(true))
								}
							})
					})
					ui.Text(func() string {
						snap := readSnap()
						if snap.newScope != "" && snap.newScope != memoryScopeAuto {
							return ""
						}
						t := strings.TrimSpace(titleSig.Get())
						body := strings.TrimSpace(contentSig.Get())
						if t == "" && body == "" || s.client == nil {
							return ""
						}
						inferred, reason := s.client.ClassifyMemoryScope(snap.projectPath, t, body, snap.newUnitType)
						targetLabel := locale.T("sideMemoryScopeProject")
						if inferred == memoryScopeGlobal {
							targetLabel = locale.T("sideMemoryScopeGlobal")
						}
						return locale.T("sideMemoryAutoJudge") + " → " + targetLabel + "：" + reason
					}).Style(style.FontSize(uiFontBind(TypeCaption)), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
				})
				ui.Show(func() bool { return readSnap().err != "" }, func() {
					ui.Text(func() string { return readSnap().err }).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.Width(style.Fill))
				})
				FormActions("memory-create-actions", func() {
					Button(ButtonOpts{
						Text: locale.T("commonCancel"),
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.cancelCreateMemoryProposal()
						},
						Variant: ButtonSecondary,
					}).Key("memory-create-cancel-btn")
					Button(ButtonOpts{
						Text:     locale.T("sideMemoryAddToPending"),
						Variant:  ButtonSecondary,
						Disabled: func() bool { return readSnap().creatingReq },
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.createMemoryProposal()
						},
					}).Key("memory-create-pending-btn")
					Button(ButtonOpts{
						Text:     locale.T("sideMemoryCreateSave"),
						Variant:  ButtonPrimary,
						Loading:  func() bool { return readSnap().creatingReq },
						Disabled: func() bool { return readSnap().creatingReq },
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.createMemoryDirect()
						},
					}).Key("memory-create-submit-btn")
				})
				modalResizeGripsMin(modalDragMemoryCreate, 540, 520, 380, 300)
			})
	})
}

// renderMemorySearchTab 渲染记忆库（全部记忆 / 语义搜索）：顶部筛选条 + 左右双栏（左虚拟列表 + 右全文/原地编辑/迁空间）。
func renderMemorySearchTab(s *chatState, readSnap func() memoryPanelSnapshot) {
	ms := getMemoryPanelState(s)
	initQuery := snapshotMemoryPanel(s).searchQuery
	querySig := ui.NewSignal(initQuery)
	lastQuery := initQuery
	ui.Watch(func() string { return readSnap().searchQuery }, func(v, _ string) {
		if v != lastQuery {
			lastQuery = v
			if querySig.Peek() != v {
				querySig.Set(v)
			}
		}
	})

	itemsMemo := ui.NewMemoFunc(func() []MemoryItem {
		snap := readSnap()
		base := snap.allMemories
		if snap.searched {
			base = snap.searchResults
		}
		return filterAndSortMemories(base, snap.scopeFilter, snap.typeFilter, snap.sortBy)
	}, memoryItemsEqual)

	type detailKey struct {
		id      string
		editing bool
	}
	detailKeyMemo := ui.NewMemo(func() detailKey {
		snap := readSnap()
		sel, ok := resolveSelectedMemory(itemsMemo.Get(), snap.selectedMemoryID)
		if !ok {
			return detailKey{}
		}
		return detailKey{id: sel.ID, editing: snap.editingMemory && snap.selectedMemoryID == sel.ID}
	})

	ui.Column().Key("memory-search-view").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		// 搜索与空间/排序/导出工具条。
		ui.Column().Key("memory-filter-bar").
			Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding, Space2, memoryModalPadding), style.Gap(Space2), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				ui.Row().Key("memory-search-bar").
					Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						SearchField(TextFieldProps{
							Key:         "memory-search-input",
							Value:       querySig,
							Label:       locale.T("sideMemorySearchLabel"),
							Placeholder: locale.T("sideMemorySearchPlaceholder"),
							Clearable:   true,
							ClearLabel:  locale.T("sideFileClearShort"),
							Grow:        true,
							OnChange: func(value string) {
								lastQuery = value
								s.editMemorySearchQuery(value)
							},
							OnSubmit: func(string) { s.searchMemories() },
						})
						Button(ButtonOpts{
							Icon:    IconSearch(),
							Text:    locale.T("commonSearch"),
							Label:   locale.T("sideMemoryRunSearch"),
							Variant: ButtonSecondary,
							OnClick: func() { s.searchMemories() },
						}).Key("memory-search-btn").Style(style.NoShrink(true))

						// 空间筛选：全部 / 当前项目 / 全局。
						ui.Dynamic(func() {
							cur := readSnap().scopeFilter
							scopes := [][2]string{
								{"", locale.T("sideMemoryFilterAll")},
								{memoryScopeProject, locale.T("sideMemoryScopeProject")},
								{memoryScopeGlobal, locale.T("sideMemoryScopeGlobal")},
							}
							ui.Row().Key("memory-scope-filter-row").Style(style.Gap(Space1), style.Align(style.Center), style.NoShrink(true)).Children(func() {
								for _, sc := range scopes {
									val, label := sc[0], sc[1]
									variant := ButtonSecondary
									if cur == val {
										variant = ButtonPrimary
									}
									Button(ButtonOpts{
										Text:    label,
										Size:    ControlSM,
										Variant: variant,
										OnClick: func() { s.setMemoryScopeFilter(val) },
									}).Key("memory-scope-filter-" + val).Style(style.NoShrink(true))
								}
							})
						})

						// 排序切换。
						ui.Dynamic(func() {
							text := locale.T("sideMemorySortRecent")
							if readSnap().sortBy == memorySortImportance {
								text = locale.T("sideMemorySortImportance")
							}
							Button(ButtonOpts{
								Text:    text,
								Size:    ControlSM,
								Variant: ButtonSecondary,
								OnClick: func() { s.toggleMemorySort() },
							}).Key("memory-sort-btn").Style(style.NoShrink(true))
						})

						Button(ButtonOpts{
							Icon:     IconFile(),
							Text:     locale.T("sideMemoryExport"),
							Label:    locale.T("sideMemoryExportTitle"),
							Size:     ControlSM,
							Disabled: func() bool { return readSnap().exporting },
							OnClick:  func() { s.exportMemories() },
							Variant:  ButtonSecondary,
						}).Key("memory-export-btn").Style(style.NoShrink(true))
					})

				// 类型筛选胶囊行（支持自动折行）。
				ui.Dynamic(func() {
					curType := readSnap().typeFilter
					ui.Row().Key("memory-type-filter-row").
						Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space1), style.GapY(Space1), style.Align(style.Center)).
						Children(func() {
							allVariant := ButtonSecondary
							if curType == "" {
								allVariant = ButtonPrimary
							}
							Button(ButtonOpts{
								Text:    locale.T("sideMemoryFilterAllTypes"),
								Size:    ControlXS,
								Variant: allVariant,
								OnClick: func() { s.setMemoryTypeFilter("") },
							}).Key("memory-type-filter-all").Style(style.NoShrink(true))
							for _, ut := range []string{"decision", "preference", "procedure", "learning", "fact", "plan"} {
								opt := ut
								variant := ButtonSecondary
								if curType == opt {
									variant = ButtonPrimary
								}
								Button(ButtonOpts{
									Text:    memoryUnitTypeLabel(opt),
									Size:    ControlXS,
									Variant: variant,
									OnClick: func() { s.setMemoryTypeFilter(opt) },
								}).Key("memory-type-filter-" + opt).Style(style.NoShrink(true))
							}
						})
				})
			})

		ui.Show(func() bool {
			snap := readSnap()
			if snap.searched {
				return snap.searchErr != ""
			}
			return snap.allErr != "" || snap.searchErr != ""
		}, func() {
			ui.Dynamic(func() {
				snap := readSnap()
				errMsg := snap.searchErr
				if errMsg == "" {
					errMsg = snap.allErr
				}
				if errMsg != "" {
					renderMemoryErrorBanner(s, "search", errMsg)
				}
			})
		})

		ui.Show(func() bool { return readSnap().searchNotice != "" }, func() {
			ui.Row().Key("memory-search-notice").
				Style(style.Width(style.Fill), style.Padding(Space2, memoryModalPadding), style.Gap(Space2), style.Align(style.Center), style.Background(style.Palette.Accent.Alpha(0.10))).
				Children(func() {
					ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
					ui.Text(func() string { return readSnap().searchNotice }).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.Grow(1), style.MinWidth(0), style.TextColor(style.Palette.Text))
				})
		})

		searchStateMemo := ui.NewMemo(func() string {
			snap := readSnap()
			isLoading := snap.allLoading
			if snap.searched {
				isLoading = snap.searchLoading
			}
			switch {
			case isLoading:
				if snap.searched {
					return "loading-search"
				}
				return "loading-all"
			case len(itemsMemo.Get()) == 0:
				return "empty"
			default:
				return "list"
			}
		})

		ui.DynamicOn(searchStateMemo.Get, func(state string) {
			switch state {
			case "loading-search", "loading-all":
				loadingText := locale.T("sideMemoryLoadingList")
				if state == "loading-search" {
					loadingText = locale.T("sideMemorySearchingList")
				}
				ui.Column().Key("memory-search-loading").
					Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						LoadingIndicator("memory-search-spinner", loadingText, IconMD)
					})
			case "empty":
				snap := snapshotMemoryPanel(s)
				hasFilter := snap.scopeFilter != "" || snap.typeFilter != "" || snap.searched
				ui.Column().Key("memory-search-empty").
					Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						EmptyState(EmptyStateProps{Icon: IconSearch(), Title: memorySearchEmptyTitle(snap), Description: memorySearchEmptyDesc(snap)})
						if hasFilter {
							Button(ButtonOpts{
								Text:    locale.T("sideMemoryResetFilters"),
								Size:    ControlSM,
								Variant: ButtonSecondary,
								OnClick: func() { s.resetMemoryFilters() },
							}).Key("memory-reset-filters-btn")
						}
					})
			default:
				if ms == nil {
					return
				}
				ui.Row().Key("memory-library-split").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					// 左栏：计数 + 虚拟滚动记忆列表。
					ui.Column().Key("memory-library-master").
						Style(style.Width(memoryMasterPaneWidth), style.NoShrink(true), style.Height(style.Fill), style.MinHeight(0), style.BorderColor(style.Palette.Border), style.BorderWidth(0, Hairline, 0, 0)).
						Children(func() {
							ui.Row().Key("memory-search-count").
								Style(style.Width(style.Fill), style.Padding(Space2, Space3, Space1, Space3)).
								Children(func() {
									ui.Text(func() string {
										snap := readSnap()
										items := itemsMemo.Get()
										if snap.searched {
											return locale.T("sideMemoryMatchedCount", "count", len(items))
										}
										return locale.T("sideMemoryTotalCount", "count", len(items))
									}).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
								})
							list := ui.List(itemsMemo, func(item MemoryItem) string { return item.ID }, func(item MemoryItem, _ ui.ListRow) {
								renderMemoryListRow(s, readSnap, itemsMemo, item)
							}).Key("memory-search-list").
								Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(Space1), style.Padding(Space2))
							if listEl, ok := any(list).(*ui.ListElement[MemoryItem, string]); ok {
								if takeMemoryListReset(ms, true) {
									listEl.ScrollTo(0, style.Start)
								}
								ui.Effect(func() {
									_ = readSnap()
									if takeMemoryListReset(ms, true) {
										listEl.ScrollTo(0, style.Start)
									}
								})
							}
						})

					// 右栏：当前选中记忆的完整 Markdown 阅读 / 原地编辑 / 跨空间迁移 / 两步忘掉。
					ui.Column().Key("memory-library-detail").
						Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.MinHeight(0)).
						Children(func() {
							ui.DynamicOn(detailKeyMemo.Get, func(dk detailKey) {
								if dk.id == "" {
									EmptyState(EmptyStateProps{
										Key:   "memory-detail-empty",
										Icon:  IconNote(),
										Title: locale.T("sideMemorySelectPrompt"),
									}).Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center))
									return
								}
								if dk.editing {
									renderMemoryItemDetailEdit(s, readSnap, dk.id)
									return
								}
								renderMemoryItemDetailRead(s, readSnap, itemsMemo, dk.id)
							})
						})
				})
			}
		})
	})
}

// memorySearchEmptyTitle 按是否已搜索给出空态标题。
func memorySearchEmptyTitle(snap memoryPanelSnapshot) string {
	if snap.searched || snap.scopeFilter != "" || snap.typeFilter != "" {
		return locale.T("sideMemorySearchEmptyTitle")
	}
	return locale.T("sideMemoryProjectEmptyTitle")
}

// memorySearchEmptyDesc 按是否已搜索与后端类型给出空态说明。
func memorySearchEmptyDesc(snap memoryPanelSnapshot) string {
	if snap.searched || snap.scopeFilter != "" || snap.typeFilter != "" {
		return locale.T("sideMemorySearchEmptyDesc")
	}
	if snap.backend == "local" {
		return locale.T("sideMemoryLocalEmptyDesc")
	}
	return locale.T("sideMemoryRemoteEmptyDesc")
}

// renderMemoryListRow 渲染记忆库左栏的一条精简可选项。
func renderMemoryListRow(s *chatState, readSnap func() memoryPanelSnapshot, itemsMemo *ui.Memo[[]MemoryItem], item MemoryItem) {
	isSelected := func() bool {
		sel, ok := resolveSelectedMemory(itemsMemo.Get(), readSnap().selectedMemoryID)
		return ok && sel.ID == item.ID
	}
	ui.Column().Key("memory-item-row-"+item.ID).
		Label(item.Title).
		Focusable().
		OnClick(func() { s.selectMemoryItem(item.ID) }).
		Style(
			style.Width(style.Fill),
			style.Padding(Space3),
			style.Gap(Space1),
			style.Radius(RadiusMD),
			style.Cursor(style.CursorPointer),
			style.Background(func() style.Color {
				if isSelected() {
					return style.Palette.Accent.Alpha(0.14)
				}
				return style.Color{}
			}),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.06))),
		).
		Children(func() {
			ui.Text(item.Title).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.SingleLine(true), style.Ellipsis("…"), style.Width(style.Fill), style.TextColor(style.Palette.Text))
			ui.Text(item.Content).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.MaxLines(2), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
			ui.Row().Key("memory-item-meta-"+item.ID).
				Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space1), style.GapY(Space1), style.Align(style.Center)).
				Children(func() {
					if item.Scope == memoryScopeGlobal {
						Badge(nil, locale.T("sideMemoryScopeGlobal"), ToneWarning)
					} else if spaceName := strings.TrimSpace(item.Space); spaceName != "" && spaceName != "project" {
						Badge(nil, spaceName, ToneAccent)
					} else {
						Badge(nil, locale.T("sideMemoryScopeProject"), ToneAccent)
					}
					memoryChip(memoryUnitTypeLabel(item.UnitType))
					if item.Importance > 0 {
						ui.Text(locale.T("sideMemoryImportanceValue", "value", formatImportance(item.Importance))).
							Style(style.FontSize(uiFontBind(TypeMicro)), style.TextColor(style.Palette.TextMuted))
					}
				})
		})
}

// renderMemoryItemDetailRead 渲染右侧记忆完整阅读视图（支持完整 Markdown、迁空间、原地编辑与两步忘掉）。
func renderMemoryItemDetailRead(s *chatState, readSnap func() memoryPanelSnapshot, itemsMemo *ui.Memo[[]MemoryItem], itemID string) {
	findItem := func() (MemoryItem, bool) {
		for _, item := range itemsMemo.Get() {
			if item.ID == itemID {
				return item, true
			}
		}
		return MemoryItem{}, false
	}
	var (
		initItem MemoryItem
		ok       bool
	)
	for _, item := range itemsMemo.Peek() {
		if item.ID == itemID {
			initItem, ok = item, true
			break
		}
	}
	if !ok {
		return
	}
	confirming := func() bool { return readSnap().forgetConfirmID == itemID }
	forgetting := func() bool { return readSnap().forgettingID == itemID }
	busy := func() bool {
		snap := readSnap()
		return snap.forgettingID != "" || snap.movingMemory || snap.savingMemory
	}

	ui.Column().Key("memory-detail-read-"+itemID).
		Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).
		Children(func() {
			ui.ScrollView().Key("memory-detail-scroll-"+itemID).
				Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space5)).
				Children(func() {
					ui.Column().Key("memory-detail-content-"+itemID).
						Style(style.Width(style.Fill), style.Gap(Space4)).
						Children(func() {
							ui.Text(func() string {
								if cur, ok := findItem(); ok {
									return cur.Title
								}
								return initItem.Title
							}).Style(style.FontSize(uiFontBind(TypePageTitle)), style.FontWeight(600), style.Width(style.Fill), style.TextColor(style.Palette.Text))

							ui.Row().Key("memory-detail-meta-"+itemID).
								Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
								Children(func() {
									ui.Dynamic(func() {
										cur, ok := findItem()
										if !ok {
											cur = initItem
										}
										if cur.Scope == memoryScopeGlobal {
											Badge(nil, locale.T("sideMemoryScopeGlobal")+" · global", ToneWarning)
										} else {
											label := locale.T("sideMemoryScopeProject")
											if cur.Space != "" && cur.Space != "project" {
												label += " · " + cur.Space
											}
											Badge(nil, label, ToneAccent)
										}
										memoryChip(memoryUnitTypeLabel(cur.UnitType))
										memoryChip(locale.T("sideMemoryImportanceValue", "value", formatImportance(cur.Importance)))
										ts := cur.UpdatedAt
										if ts.IsZero() {
											ts = cur.CreatedAt
										}
										if !ts.IsZero() {
											ui.Text(ts.Format("2006-01-02 15:04")).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
										}
										for _, lbl := range cur.Labels {
											memoryChip("#" + lbl)
										}
									})
								})

							themedMarkdownBlock(func() {
								ensureChatMarkdown(s)
								markdown.View(func() string {
									if cur, ok := findItem(); ok {
										return cur.Content
									}
									return initItem.Content
								}, &s.mdStaticOpts).Key("memory-detail-markdown-" + itemID)
							})
						})
				})

			// 底部固定操作条：左「忘掉」，右「移至全局/项目」+「编辑」。
			ui.Row().Key("memory-detail-footer-"+itemID).
				Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
				Children(func() {
					ui.Show(forgetting, func() {
						LoadingIndicator(nil, "", IconSM)
					})
					ui.Show(confirming, func() {
						Button(ButtonOpts{
							Text:     locale.T("commonCancel"),
							Label:    locale.T("sideMemoryCancelForgetLabel", "title", initItem.Title),
							Size:     ControlSM,
							Disabled: busy,
							OnClick:  func() { s.cancelForgetMemory() },
							Variant:  ButtonSecondary,
						}).Key("memory-item-cancel-forget-" + itemID).Style(style.NoShrink(true))
					})
					ui.Dynamic(func() {
						cur, ok := findItem()
						if !ok {
							cur = initItem
						}
						forgetText := locale.T("sideMemoryForget")
						if confirming() {
							forgetText = locale.T("sideMemoryConfirmForget")
						}
						Button(ButtonOpts{
							Icon:     IconTrash2(),
							Text:     forgetText,
							Label:    locale.T("sideMemoryForgetLabel", "title", cur.Title),
							Variant:  ButtonDanger,
							Size:     ControlSM,
							Disabled: busy,
							OnClick:  func() { s.requestForgetMemory(itemID) },
						}).Key("memory-item-forget-" + itemID).Style(style.NoShrink(true))
					})

					ui.Spacer().Style(style.Grow(1), style.MinWidth(0))

					ui.Show(func() bool { return readSnap().backend != "local" }, func() {
						ui.Dynamic(func() {
							cur, ok := findItem()
							if !ok {
								cur = initItem
							}
							targetScope := memoryScopeGlobal
							moveText := locale.T("sideMemoryMoveToGlobal")
							if cur.Scope == memoryScopeGlobal {
								targetScope = memoryScopeProject
								moveText = locale.T("sideMemoryMoveToProject")
							}
							Button(ButtonOpts{
								Text:     moveText,
								Size:     ControlSM,
								Variant:  ButtonSecondary,
								Loading:  func() bool { return readSnap().movingMemory },
								Disabled: busy,
								OnClick:  func() { s.moveMemoryItemSpace(itemID, targetScope) },
							}).Key("memory-item-move-" + itemID).Style(style.NoShrink(true))
						})
						Button(ButtonOpts{
							Text:     locale.T("sideMemoryEdit"),
							Size:     ControlSM,
							Variant:  ButtonPrimary,
							Disabled: busy,
							OnClick: func() {
								if cur, ok := findItem(); ok {
									s.startEditMemoryItem(cur)
								}
							},
						}).Key("memory-item-edit-" + itemID).Style(style.NoShrink(true))
					})
				})
		})
}

// renderMemoryItemDetailEdit 渲染右侧记忆原地编辑视图。
func renderMemoryItemDetailEdit(s *chatState, readSnap func() memoryPanelSnapshot, itemID string) {
	initSnap := snapshotMemoryPanel(s)
	titleSig := ui.NewSignal(initSnap.editMemTitle)
	contentSig := ui.NewSignal(initSnap.editMemContent)
	impSig := ui.NewSignal(initSnap.editMemImp)
	lastTitle, lastContent, lastImp := initSnap.editMemTitle, initSnap.editMemContent, initSnap.editMemImp

	ui.Watch(func() string { return readSnap().editMemTitle }, func(v, _ string) {
		if v != lastTitle {
			lastTitle = v
			if titleSig.Peek() != v {
				titleSig.Set(v)
			}
		}
	})
	watchChange(titleSig.Get, func(v, _ string) {
		if v != lastTitle {
			lastTitle = v
			s.setMemoryItemEdit("title", v)
		}
	})
	ui.Watch(func() string { return readSnap().editMemContent }, func(v, _ string) {
		if v != lastContent {
			lastContent = v
			if contentSig.Peek() != v {
				contentSig.Set(v)
			}
		}
	})
	watchChange(contentSig.Get, func(v, _ string) {
		if v != lastContent {
			lastContent = v
			s.setMemoryItemEdit("content", v)
		}
	})
	ui.Watch(func() string { return readSnap().editMemImp }, func(v, _ string) {
		if v != lastImp {
			lastImp = v
			if impSig.Peek() != v {
				impSig.Set(v)
			}
		}
	})
	watchChange(impSig.Get, func(v, _ string) {
		if v != lastImp {
			lastImp = v
			s.setMemoryItemEdit("importance", v)
		}
	})

	busy := func() bool {
		snap := readSnap()
		return snap.savingMemory || snap.condensingMem
	}

	ui.Column().Key("memory-detail-edit-"+itemID).
		Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).
		Children(func() {
			ui.ScrollView().Key("memory-detail-edit-scroll-"+itemID).
				Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space5)).
				Children(func() {
					ui.Column().Key("memory-detail-edit-fields-"+itemID).
						Style(style.Width(style.Fill), style.Gap(Space3)).
						Children(func() {
							ui.Text(locale.T("sideMemoryFieldTitle")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
							ui.TextInput(titleSig).
								Key("memory-item-edit-title-" + itemID).
								Label(locale.T("sideMemoryFieldTitle")).
								Style(style.Width(style.Fill))
							ui.Text(locale.T("sideMemoryFieldContent")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
							ui.TextArea(contentSig).
								Key("memory-item-edit-content-"+itemID).
								Label(locale.T("sideMemoryFieldContent")).
								Style(style.Height(memoryDetailEditTextAreaHeight), style.Width(style.Fill), style.FontSize(uiFontBind(TypeFootnote)), style.Font("monospace"), style.LineHeight(1.4), style.TextColor(style.Palette.Text))
							ui.Row().Key("memory-item-edit-meta-"+itemID).
								Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).
								Children(func() {
									ui.TextInput(impSig).
										Placeholder("0.5").
										Key("memory-item-edit-imp-"+itemID).
										Label(locale.T("sideMemoryImportanceLabel")).
										Style(style.Width(130), style.NoShrink(true))
									ui.Spacer()
									Button(ButtonOpts{
										Text:     locale.T("sideMemoryAICondense"),
										Size:     ControlSM,
										Variant:  ButtonSecondary,
										Loading:  func() bool { return readSnap().condensingMem },
										Disabled: busy,
										OnClick:  func() { s.condenseMemoryItemDraft() },
									}).Key("memory-item-condense-btn-" + itemID).Style(style.NoShrink(true))
								})
						})
				})

			ui.Row().Key("memory-detail-edit-footer-"+itemID).
				Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
				Children(func() {
					ui.Spacer()
					Button(ButtonOpts{
						Text:     locale.T("commonCancel"),
						Size:     ControlSM,
						Variant:  ButtonSecondary,
						Disabled: busy,
						OnClick:  func() { s.cancelEditMemoryItem() },
					}).Key("memory-item-cancel-edit-" + itemID).Style(style.NoShrink(true))
					Button(ButtonOpts{
						Text:     locale.T("sideMemorySaveEdits"),
						Size:     ControlSM,
						Variant:  ButtonPrimary,
						Loading:  func() bool { return readSnap().savingMemory },
						Disabled: busy,
						OnClick:  func() { s.saveMemoryItemEdits() },
					}).Key("memory-item-save-edit-" + itemID).Style(style.NoShrink(true))
				})
		})
}

// renderMemoryWorkingTab 渲染 Working Memory 只读页：支持切换项目/全局空间，右侧附空间统计。
func renderMemoryWorkingTab(s *chatState, readSnap func() memoryPanelSnapshot) {
	ui.Column().Key("memory-working-view").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Row().Key("memory-working-hint").
			Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				ui.Dynamic(func() {
					cur := readSnap().wmScope
					if cur == "" {
						cur = memoryScopeProject
					}
					projVar, globVar := ButtonSecondary, ButtonSecondary
					if cur == memoryScopeGlobal {
						globVar = ButtonPrimary
					} else {
						projVar = ButtonPrimary
					}
					ui.Row().Key("memory-working-scope-switch").Style(style.Gap(Space1), style.Align(style.Center)).Children(func() {
						Button(ButtonOpts{
							Text:    locale.T("sideMemoryScopeProject"),
							Size:    ControlSM,
							Variant: projVar,
							OnClick: func() { s.setWorkingMemoryScope(memoryScopeProject) },
						}).Key("memory-wm-scope-project").Style(style.NoShrink(true))
						Button(ButtonOpts{
							Text:    locale.T("sideMemoryScopeGlobal"),
							Size:    ControlSM,
							Variant: globVar,
							OnClick: func() { s.setWorkingMemoryScope(memoryScopeGlobal) },
						}).Key("memory-wm-scope-global").Style(style.NoShrink(true))
					})
				})
				ui.Icon(IconSparkles()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
				ui.Text(locale.T("sideMemoryWorkingReadOnly")).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				ui.Spacer()
				Button(ButtonOpts{
					Icon:    IconRefreshCw(),
					Text:    locale.T("sideFileRefresh"),
					Size:    ControlSM,
					Loading: func() bool { return readSnap().wmLoading },
					OnClick: func() { s.reloadWorkingMemory() },
					Variant: ButtonSecondary,
				}).Key("memory-working-refresh-btn").Style(style.NoShrink(true))
			})

		ui.Show(func() bool { return readSnap().wmErr != "" }, func() {
			ui.Dynamic(func() {
				if msg := readSnap().wmErr; msg != "" {
					renderMemoryErrorBanner(s, "working", msg)
				}
			})
		})

		wmStateMemo := ui.NewMemo(func() string {
			snap := readSnap()
			switch {
			case snap.wmLoading:
				return "loading"
			case strings.TrimSpace(snap.wmText) == "":
				return "empty"
			default:
				return "ready"
			}
		})

		ui.Row().Key("memory-working-split").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			ui.Column().Key("memory-working-main").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(wmStateMemo.Get, func(state string) {
					switch state {
					case "loading":
						ui.Column().Key("memory-working-loading").
							Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).
							Children(func() {
								LoadingIndicator(nil, "", IconMD)
							})
					case "empty":
						EmptyState(EmptyStateProps{
							Key:   "memory-working-empty",
							Icon:  IconNotebook(),
							Title: locale.T("sideMemoryWorkingEmpty"),
						}).Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center))
					default:
						ui.ScrollView().Key("memory-working-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(memoryModalPadding)).Children(func() {
							themedMarkdownBlock(func() {
								ensureChatMarkdown(s)
								markdown.View(func() string { return readSnap().wmText }, &s.mdStaticOpts).Key("memory-working-markdown")
							})
						})
					}
				})
			})

			// 右侧空间概览统计栏。
			ui.Show(func() bool { return readSnap().spaceLoaded }, func() {
				ui.Column().Key("memory-working-side").
					Style(style.Width(memoryWorkingSideWidth), style.NoShrink(true), style.Height(style.Fill), style.Padding(Space4), style.Gap(Space3), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 0, Hairline)).
					Children(func() {
						ui.Text(locale.T("sideMemoryStatOverview")).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
						renderMemoryStatRow(locale.T("sideMemoryStatActive"), func() string {
							snap := readSnap()
							if snap.wmScope == memoryScopeGlobal {
								return strconv.Itoa(snap.spaceInfo.GlobalUsage.Memories)
							}
							return strconv.Itoa(snap.spaceInfo.Usage.Memories)
						})
						renderMemoryStatRow(locale.T("sideMemoryStatThreads"), func() string {
							snap := readSnap()
							if snap.wmScope == memoryScopeGlobal {
								return strconv.Itoa(snap.spaceInfo.GlobalUsage.Threads)
							}
							return strconv.Itoa(snap.spaceInfo.Usage.Threads)
						})
						renderMemoryStatRow(locale.T("sideMemoryStatArchived"), func() string {
							snap := readSnap()
							if snap.wmScope == memoryScopeGlobal {
								return strconv.Itoa(snap.spaceInfo.GlobalUsage.ArchivedMemories)
							}
							return strconv.Itoa(snap.spaceInfo.Usage.ArchivedMemories)
						})
						renderMemoryStatRow(locale.T("sideMemoryStatCrystals"), func() string {
							snap := readSnap()
							if snap.wmScope == memoryScopeGlobal {
								return strconv.Itoa(snap.spaceInfo.GlobalUsage.CrystalCount)
							}
							return strconv.Itoa(snap.spaceInfo.Usage.CrystalCount)
						})
					})
			})
		})
	})
}

func renderMemoryStatRow(label string, value func() string) {
	ui.Row().Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.05)), style.Align(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
		ui.Spacer()
		ui.Text(value).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text))
	})
}
