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
	// memoryEditTextAreaHeight 是编辑记忆正文输入框的高度。
	memoryEditTextAreaHeight float32 = 240
	// memoryNewTextAreaHeight 是新建记忆正文输入框的高度。
	memoryNewTextAreaHeight float32 = 140
	memoryTabHeight         float32 = ControlMD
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

	proposals []MemoryProposal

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
	newTitle    string
	newContent  string
	newUnitType string

	searchQuery   string
	searchResults []MemoryItem
	searchLoading bool
	searchErr     string
	searched      bool

	allMemories []MemoryItem
	allLoading  bool
	allErr      string
	allLoaded   bool

	// 忘掉：forgetConfirmID 是已进入确认态的记忆 ID，forgettingID 是正在请求的那一条。
	forgetConfirmID string
	forgettingID    string
	// searchNotice 是搜索页的操作结果提示（已删除 / 已标记废弃 / 已导出到某路径）。
	searchNotice string
	exporting    bool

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
	hasThread := selectedThreadIDSnapshot(s) != ""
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
		backend:         backend,
		open:            st.open,
		tab:             st.tab,
		projectPath:     st.projectPath,
		loading:         st.loading,
		distilling:      st.distilling,
		hasThread:       hasThread,
		err:             st.err,
		busyID:          st.busyID,
		expanded:        st.expanded,
		proposals:       append([]MemoryProposal(nil), st.proposals...),
		editTitle:       st.editTitle,
		editContent:     st.editContent,
		editUnitType:    st.editUnitType,
		editImportance:  st.editImportance,
		similarFor:      st.similarFor,
		similarItems:    append([]MemoryItem(nil), st.similarItems...),
		similarLoading:  st.similarLoading,
		similarErr:      st.similarErr,
		condensing:      st.condensing,
		condenseErr:     st.condenseErr,
		creating:        st.creating,
		newTitle:        st.newTitle,
		newContent:      st.newContent,
		newUnitType:     st.newUnitType,
		searchQuery:     st.searchQuery,
		searchResults:   append([]MemoryItem(nil), st.searchResults...),
		searchLoading:   st.searchLoading,
		searchErr:       st.searchErr,
		searched:        st.searched,
		allMemories:     append([]MemoryItem(nil), st.allMemories...),
		allLoading:      st.allLoading,
		allErr:          st.allErr,
		allLoaded:       st.allLoaded,
		forgetConfirmID: st.forgetConfirmID,
		forgettingID:    st.forgettingID,
		searchNotice:    st.searchNotice,
		exporting:       st.exporting,
		wmText:          st.wmText,
		wmLoading:       st.wmLoading,
		wmErr:           st.wmErr,
		wmLoaded:        st.wmLoaded,
		pendingCount:    st.pendingCount,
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
			x.CreatedAt.Equal(y.CreatedAt)
	})
}

// renderMemoryModal 在根层挂载记忆面板（680×600，居中卡片）。外层用 DialogBase，避免卡片外多一圈黑边。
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
		// 面板可能在项目列表异步加载完成前打开：路径就绪后补一次加载，避免一直停在空态。
		if path := s.getSelectedProjectPath(); path != "" {
			s.reloadMemoryProposals()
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
				renderMemoryHeader(s)
				renderMemoryTabs(s, readSnap)
				renderMemoryBody(s, readSnap)
				modalResizeGrips(modalDragMemoryPanel, MemoryPanelWidth, MemoryPanelHeight)
			})
	})

	renderMemoryCreateDialog(s, readSnap)
}

// renderMemoryHeader 渲染头部（56 高）：图标块、标题与副标题、「完成」。
func renderMemoryHeader(s *chatState) {
	modalDragHandle(modalDragMemoryPanel, ui.Row().Key("memory-modal-header").
		Style(style.Height(panelHeaderHeight), style.Width(style.Fill), style.Padding(0, memoryModalPadding), style.Gap(Space4), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("memory-header-icon").
				Style(style.Width(ControlLG), style.Height(ControlLG), style.Radius(RadiusMD), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent.Alpha(0.18))).
				Children(func() {
					ui.Icon(IconBrain()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Accent))
				})

			ui.Column().Key("memory-header-titles").
				Style(style.Justify(style.Center)).
				Children(func() {
					ui.Text(locale.T("sideMemoryTitle")).
						Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				})

			ui.Spacer()

			Button(ButtonOpts{
				Icon: IconRefreshCw(),
				Text: locale.T("sideFileRefresh"),
				OnClick: func() {
					snap := snapshotMemoryPanel(s)
					s.reloadMemoryProposals()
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
			}).Key("memory-refresh-btn")

			Button(ButtonOpts{
				Text:    locale.T("commonDone"),
				Variant: ButtonPrimary,
				OnClick: func() { s.closeMemoryPanel() },
			}).Key("memory-done-btn")
		}))
}

// renderMemoryTabs 渲染三个标签页：待审、全部记忆、Working Memory。
func renderMemoryTabs(s *chatState, readSnap func() memoryPanelSnapshot) {
	ui.Row().Key("memory-modal-tabs").
		Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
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
				Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.SingleLine(true), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))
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
	ui.Dynamic(func() {
		switch tabMemo.Get() {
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

// renderMemoryPendingTab 渲染待审页：提议列表与底部「新建记忆」。
func renderMemoryPendingTab(s *chatState, readSnap func() memoryPanelSnapshot) {
	ms := getMemoryPanelState(s)
	proposalsMemo := ui.NewMemoFunc(func() []MemoryProposal {
		return readSnap().proposals
	}, memoryProposalsEqual)
	ui.Column().Key("memory-pending-view").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Dynamic(func() {
			snap := readSnap()
			if snap.err != "" && !snap.creating {
				renderMemoryErrorBanner(s, "panel", snap.err)
			}
		})

		ui.Show(func() bool { return len(proposalsMemo.Get()) == 0 }, func() {
			ui.Column().Key("memory-pending-empty").
				Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Dynamic(func() {
						if readSnap().loading {
							LoadingIndicator("memory-pending-loading", "", IconMD)
							return
						}
						EmptyState(EmptyStateProps{Icon: IconBrain(), Title: locale.T("sideMemoryNoPendingTitle"), Description: locale.T("sideMemoryNoPendingDesc")})
					})
				})
		})
		if ms != nil {
			ui.Show(func() bool { return len(proposalsMemo.Get()) > 0 }, func() {
				list := ui.List(proposalsMemo, func(p MemoryProposal) string { return p.ID }, func(p MemoryProposal, _ ui.ListRow) {
					renderMemoryProposalCard(s, readSnap, p)
				}).Key("memory-pending-list").
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(Space3), style.Padding(memoryModalPadding))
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
		}

		ui.Row().Key("memory-pending-footer").
			Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
			Children(func() {
				ui.Text(func() string {
					return locale.T("sideMemoryPendingCount", "count", len(proposalsMemo.Get()))
				}).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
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
					}).Key("memory-distill-btn")
				})
				Button(ButtonOpts{
					Icon:    IconPlus(),
					Text:    locale.T("sideMemoryNew"),
					Variant: ButtonPrimary,
					OnClick: func() { s.requestCreateMemoryProposal() },
				}).Key("memory-new-btn")
			})
	})
}

// memoryUnitTypeOptions 是编辑区可选的固定记忆类型，顺序即展示顺序。
var memoryUnitTypeOptions = []string{"fact", "preference", "decision", "plan", "procedure", "learning", "context", "event"}

// renderMemoryProposalCard 渲染一张提议卡片：标题、类型、重要度、来源、线程、
// 内容摘要（展开后编辑标题/内容/类型/重要度）、错误条，以及写入空间与「接受并写入」「拒绝」。
func renderMemoryProposalCard(s *chatState, readSnap func() memoryPanelSnapshot, p MemoryProposal) {
	isExpanded := func() bool { return readSnap().expanded == p.ID }
	isBusy := func() bool { return readSnap().busyID == p.ID }
	ui.Column().Key("memory-proposal-card-"+p.ID).
		Style(style.Width(style.Fill), style.Padding(Space4), style.Gap(Space3), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.22))).
		Children(func() {
			// 标题独占一行，点击展开编辑；长标题最多两行，不与元信息、按钮抢宽度。
			ui.Row().Key("memory-proposal-header-"+p.ID).
				Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Start)).
				Children(func() {
					contextBaseButton("memory-proposal-toggle-"+p.ID, p.Title).
						Style(contextBaseButtonStyle(), style.Width(style.Fill), style.Grow(1), style.MinWidth(0)).
						OnClick(func() { s.toggleMemoryProposalExpand(p.ID) }).
						Children(func() {
							ui.Icon(IconBrain()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
							ui.Text(p.Title).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.MaxLines(2), style.Grow(1), style.MinWidth(0), style.TextColor(style.Palette.Text))
						})
				})

			// 元信息允许换行，窄面板下收缩为多行而不是溢出卡片。
			ui.Row().Key("memory-proposal-meta-"+p.ID).
				Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
				Children(func() {
					memoryChip(memoryUnitTypeLabel(p.UnitType))
					memoryChip(locale.T("sideMemoryImportanceValue", "value", formatImportance(p.Importance)))
					memoryChip(memorySourceLabel(p.Source))
					threadText, threadLabel := memoryThreadChip(p.ThreadID)
					memoryChipLabel(threadText, threadLabel)
					if p.TargetMemoryID != "" {
						memoryChip(locale.T("sideMemoryOverwriteBadge"))
					}
				})

			if p.Error != "" {
				Banner(BannerProps{
					Key:  "memory-proposal-error-" + p.ID,
					Tone: ToneDanger,
					Text: p.Error,
				})
			}

			motionUnfoldBody("memory-proposal-editor-unfold-"+p.ID, isExpanded, func() {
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

				ui.Column().Key("memory-proposal-editor-wrap-"+p.ID).Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
					ui.Column().Key("memory-proposal-editor-"+p.ID).Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
						// 已选合并目标时提醒：接受会用当前草稿覆盖已有记忆。
						if p.TargetMemoryID != "" {
							Banner(BannerProps{
								Key:  "memory-edit-target-hint-" + p.ID,
								Tone: ToneWarning,
								Text: locale.T("sideMemoryOverwriteHint"),
							})
						}
						ui.TextInput(titleSig).
							Key("memory-edit-title-" + p.ID).
							Label(locale.T("sideMemoryFieldTitle")).
							Style(style.Width(style.Fill))
						ui.TextArea(contentSig).
							Key("memory-edit-content-"+p.ID).
							Label(locale.T("sideMemoryFieldContent")).
							Style(style.Height(memoryEditTextAreaHeight), style.Width(style.Fill), style.FontSize(uiFontBind(TypeFootnote)), style.Font("monospace"), style.LineHeight(1.4), style.TextColor(style.Palette.Text))
						ui.Row().Key("memory-edit-count-"+p.ID).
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
								if p.TargetMemoryID != "" {
									condenseText = locale.T("sideMemoryAIMergeCondense")
								}
								Button(ButtonOpts{
									Text:     condenseText,
									Size:     ControlXS,
									Disabled: func() bool { return readSnap().condensing || isBusy() },
									OnClick:  func() { s.condenseMemoryDraft() },
									Variant:  ButtonSecondary,
								}).Key("memory-condense-btn-" + p.ID).Style(style.NoShrink(true))
								ui.Show(func() bool { return readSnap().condenseErr != "" }, func() {
									ui.Text(func() string { return readSnap().condenseErr }).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
								})
							})
						ui.Column().Key("memory-edit-unit-"+p.ID).Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
							ui.Text(locale.T("sideMemoryFieldType")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
							ui.Dynamic(func() {
								unit := strings.TrimSpace(readSnap().editUnitType)
								ui.Row().Key("memory-edit-unit-options-"+p.ID).
									Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space2), style.Align(style.Center)).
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
													s.invalidate()
												},
											}).Key("memory-edit-unit-" + p.ID + "-" + unitOption).Style(style.NoShrink(true))
										}
									})
							})
						})
						if len(p.Labels) > 0 {
							ui.Row().Key("memory-edit-labels-"+p.ID).
								Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("sideMemoryFieldTags")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
									for _, label := range p.Labels {
										memoryChip(label)
									}
								})
						}
						ui.Row().Key("memory-edit-actions-"+p.ID).
							Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space3), style.GapY(Space2), style.Align(style.Center)).
							Children(func() {
								ui.TextInput(impSig).
									Placeholder("0.5").
									Key("memory-edit-importance-"+p.ID).
									Label(locale.T("sideMemoryImportanceLabel")).
									Style(style.Width(140), style.NoShrink(true))
								ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
								Button(ButtonOpts{
									Text:     locale.T("sideMemorySaveEdits"),
									Variant:  ButtonPrimary,
									Disabled: isBusy,
									OnClick:  func() { s.saveMemoryProposalEdits() },
								}).Key("memory-save-edits-btn-" + p.ID).Style(style.NoShrink(true))
								Button(ButtonOpts{
									Text:    locale.T("sideSidebarCollapse"),
									OnClick: func() { s.toggleMemoryProposalExpand(p.ID) },
									Variant: ButtonSecondary,
								}).Key("memory-collapse-btn-" + p.ID).Style(style.NoShrink(true))
							})
					})
					// 相似记忆区块放在编辑区下方，供一键设为合并目标。
					ui.Dynamic(func() {
						snap := readSnap()
						renderMemorySimilarBlock(s, snap, p, snap.busyID == p.ID)
					})
				})
			})
			ui.Show(func() bool { return !isExpanded() }, func() {
				contextBaseButton("memory-proposal-summary-"+p.ID, locale.T("sideMemoryExpandEdit", "title", p.Title)).
					Style(contextBaseButtonStyle(), style.Width(style.Fill), style.Align(style.Start)).
					OnClick(func() { s.toggleMemoryProposalExpand(p.ID) }).
					Children(func() {
						ui.Text(p.Content).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.MaxLines(2), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
					})
			})

			// 写入空间与操作按钮单独一行：左侧两个选项始终可见，右侧按钮不收缩。
			ui.Row().Key("memory-proposal-actions-"+p.ID).
				Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space2), style.Align(style.Center)).
				Children(func() {
					if p.TargetMemoryID == "" {
						ui.Text(locale.T("sideMemoryWriteTo")).Style(style.FontSize(uiFontBind(TypeCaption)), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
						renderMemoryScopeOption(s, p, memoryScopeProject, locale.T("sideMemoryScopeProject"), isBusy)
						renderMemoryScopeOption(s, p, memoryScopeGlobal, locale.T("sideMemoryScopeGlobal"), isBusy)
					}
					ui.Spacer().Style(style.Grow(1), style.MinWidth(0))

					editText := func() string {
						if isExpanded() {
							return locale.T("sideSidebarCollapse")
						}
						return locale.T("sideMemoryViewEdit")
					}
					ui.Dynamic(func() {
						Button(ButtonOpts{
							Text:    editText(),
							OnClick: func() { s.toggleMemoryProposalExpand(p.ID) },
							Variant: ButtonSecondary,
						}).Key("memory-view-edit-btn-" + p.ID).Style(style.NoShrink(true))
					})
					ui.Show(isBusy, func() {
						LoadingIndicator(nil, "", IconSM)
					})
					Button(ButtonOpts{
						Icon:     IconX(),
						Text:     locale.T("sideMemoryReject"),
						Variant:  ButtonDanger,
						Disabled: isBusy,
						OnClick:  func() { s.rejectMemoryProposal(p.ID) },
					}).Key("memory-reject-btn-" + p.ID).Style(style.NoShrink(true))
					Button(ButtonOpts{
						Icon:     IconCheck(),
						Text:     locale.T("sideMemoryAcceptWrite"),
						Variant:  ButtonPrimary,
						Disabled: isBusy,
						OnClick:  func() { s.acceptMemoryProposal(p.ID) },
					}).Key("memory-accept-btn-" + p.ID).Style(style.NoShrink(true))
				})
		})
}

// renderMemorySimilarBlock 渲染「相似的已有记忆」：加载中显示 spinner，无结果显示空态，
// 否则逐条列出标题、内容前两行与类型，并在右侧提供设为/取消合并目标的按钮。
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

// renderMemorySimilarItem 渲染一条相似记忆；已选为合并目标时改为 accent 文字加「取消合并」。
func renderMemorySimilarItem(s *chatState, p MemoryProposal, item MemoryItem, busy bool) {
	selected := p.TargetMemoryID != "" && p.TargetMemoryID == item.ID
	ui.Row().Key("memory-similar-item-"+p.ID+"-"+item.ID).
		Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space3), style.Align(style.Start), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.16))).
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

// memoryChipLabel 渲染徽标，并单独指定悬停/无障碍名称（用于完整线程 ID 等）。
func memoryChipLabel(text, label string) {
	chip := Badge(nil, text, ToneNeutral)
	if label != "" {
		chip.Label(label)
	}
}

// memoryUnitTypeLabel 把记忆类型转成中文标签（未识别的类型原样显示）。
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

// memoryThreadChip 返回线程徽标的短文案与完整名称：列表只显示 ID 前 8 位，完整 ID 放进 Label。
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

// renderMemoryCreateDialog 渲染「新建记忆」表单（来源记为用户，仍需接受后才写入）。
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
		unitSig := ui.NewSignal(initSnap.newUnitType)
		lastTitle, lastContent, lastUnit := initSnap.newTitle, initSnap.newContent, initSnap.newUnitType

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
		ui.Watch(func() string { return readSnap().newUnitType }, func(v, _ string) {
			if v != lastUnit {
				lastUnit = v
				if unitSig.Peek() != v {
					unitSig.Set(v)
				}
			}
		})
		watchChange(unitSig.Get, func(v, _ string) {
			if v != lastUnit {
				lastUnit = v
				s.setMemoryNewField("unit", v)
			}
		})

		ui.Column().
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					w, _ := modalResizeSize(modalDragMemoryCreate, 480, 450, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return w
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, h := modalResizeSize(modalDragMemoryCreate, 480, 450, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return h
				}),
				style.Grow(1),
				style.Padding(Space5),
				style.Gap(Space4),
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
							_, height := modalResizeSize(modalDragMemoryCreate, 480, 450, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
							return max(40, height-330)
						}),
						style.Width(style.Fill),
						style.FontSize(uiFontBind(TypeFootnote)),
						style.Font("monospace"),
						style.LineHeight(1.4),
						style.TextColor(style.Palette.Text),
					)
				TextField(TextFieldProps{Key: "memory-new-unit", Value: unitSig, Label: locale.T("sideMemoryFieldType"), Placeholder: "fact / insight / preference", FillWidth: true, OnChange: func(value string) {
					lastUnit = value
					s.setMemoryNewField("unit", value)
				}})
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
						Text:    locale.T("sideMemoryAddToPending"),
						Variant: ButtonPrimary,
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.createMemoryProposal()
						},
					}).Key("memory-create-submit-btn")
				})
				modalResizeGripsMin(modalDragMemoryCreate, 480, 450, 360, 240)
			})
	})
}

// renderMemorySearchTab 渲染全部记忆/搜索页：搜索框、导出按钮与列表（查询为空时按创建时间倒序列出全部记忆）。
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
		if snap.searched {
			return snap.searchResults
		}
		return snap.allMemories
	}, memoryItemsEqual)

	ui.Column().Key("memory-search-view").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		ui.Row().Key("memory-search-bar").
			Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding), style.Gap(Space3), style.Align(style.Center)).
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
				}).Key("memory-search-btn")
				Button(ButtonOpts{
					Icon:     IconFile(),
					Text:     locale.T("sideMemoryExport"),
					Label:    locale.T("sideMemoryExportTitle"),
					Disabled: func() bool { return readSnap().exporting },
					OnClick:  func() { s.exportMemories() },
					Variant:  ButtonSecondary,
				}).Key("memory-export-btn").Style(style.NoShrink(true))
			})

		ui.Dynamic(func() {
			snap := readSnap()
			errMsg := snap.allErr
			if snap.searched {
				errMsg = snap.searchErr
			}
			if errMsg != "" {
				renderMemoryErrorBanner(s, "search", errMsg)
			}
		})

		ui.Show(func() bool { return readSnap().searchNotice != "" }, func() {
			ui.Row().Key("memory-search-notice").
				Style(style.Width(style.Fill), style.Padding(Space2, memoryModalPadding), style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
					ui.Text(func() string { return readSnap().searchNotice }).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.Grow(1), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))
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

		ui.Dynamic(func() {
			switch searchStateMemo.Get() {
			case "loading-search", "loading-all":
				loadingText := locale.T("sideMemoryLoadingList")
				if readSnap().searched {
					loadingText = locale.T("sideMemorySearchingList")
				}
				ui.Column().Key("memory-search-loading").
					Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						LoadingIndicator("memory-search-spinner", loadingText, IconMD)
					})
			case "empty":
				snap := readSnap()
				ui.Column().Key("memory-search-empty").
					Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						EmptyState(EmptyStateProps{Icon: IconSearch(), Title: memorySearchEmptyTitle(snap), Description: memorySearchEmptyDesc(snap)})
					})
			default:
				if ms == nil {
					return
				}
				ui.Row().Key("memory-search-count").
					Style(style.Width(style.Fill), style.Padding(Space2, memoryModalPadding, 0, memoryModalPadding)).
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
					renderMemoryItemCard(s, readSnap, item)
				}).Key("memory-search-list").
					Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Gap(Space3), style.Padding(memoryModalPadding))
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
			}
		})
	})
}

// memorySearchEmptyTitle 按是否已搜索给出空态标题。
func memorySearchEmptyTitle(snap memoryPanelSnapshot) string {
	if snap.searched {
		return locale.T("sideMemorySearchEmptyTitle")
	}
	return locale.T("sideMemoryProjectEmptyTitle")
}

// memorySearchEmptyDesc 按是否已搜索与后端类型给出空态说明。
func memorySearchEmptyDesc(snap memoryPanelSnapshot) string {
	if snap.searched {
		return locale.T("sideMemorySearchEmptyDesc")
	}
	if snap.backend == "local" {
		return locale.T("sideMemoryLocalEmptyDesc")
	}
	return locale.T("sideMemoryRemoteEmptyDesc")
}

// renderMemoryItemCard 渲染一条记忆卡片：标题、元信息与两行正文预览，支持两步确认「忘掉」。
func renderMemoryItemCard(s *chatState, readSnap func() memoryPanelSnapshot, item MemoryItem) {
	confirming := func() bool { return readSnap().forgetConfirmID == item.ID }
	forgetting := func() bool { return readSnap().forgettingID == item.ID }
	disabled := func() bool {
		snap := readSnap()
		return snap.forgettingID == item.ID || snap.forgettingID != ""
	}
	ui.Column().Key("memory-item-card-"+item.ID).
		Style(style.Width(style.Fill), style.Padding(Space4), style.Gap(Space2), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.22))).
		Children(func() {
			ui.Row().Key("memory-item-header-"+item.ID).
				Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					ui.Icon(IconNote()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(style.Palette.Accent))
					ui.Text(item.Title).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.SingleLine(true), style.Grow(1), style.MinWidth(0), style.TextColor(style.Palette.Text))

					ui.Show(forgetting, func() {
						LoadingIndicator(nil, "", IconSM)
					})
					ui.Show(confirming, func() {
						Button(ButtonOpts{
							Text:     locale.T("commonCancel"),
							Label:    locale.T("sideMemoryCancelForgetLabel", "title", item.Title),
							Size:     ControlSM,
							Disabled: disabled,
							OnClick:  func() { s.cancelForgetMemory() },
							Variant:  ButtonSecondary,
						}).Key("memory-item-cancel-forget-" + item.ID).Style(style.NoShrink(true))
					})
					ui.Dynamic(func() {
						forgetText := locale.T("sideMemoryForget")
						if confirming() {
							forgetText = locale.T("sideMemoryConfirmForget")
						}
						Button(ButtonOpts{
							Icon:     IconTrash2(),
							Text:     forgetText,
							Label:    locale.T("sideMemoryForgetLabel", "title", item.Title),
							Variant:  ButtonDanger,
							Size:     ControlSM,
							Disabled: disabled,
							OnClick:  func() { s.requestForgetMemory(item.ID) },
						}).Key("memory-item-forget-" + item.ID).Style(style.NoShrink(true))
					})
				})
			ui.Row().Key("memory-item-meta-"+item.ID).
				Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.GapY(Space1), style.Align(style.Center)).
				Children(func() {
					memoryChip(memoryUnitTypeLabel(item.UnitType))
					memoryChip(locale.T("sideMemoryImportanceValue", "value", formatImportance(item.Importance)))
					if !item.CreatedAt.IsZero() {
						ui.Text(item.CreatedAt.Format("2006-01-02 15:04")).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.NoShrink(true), style.TextColor(style.Palette.TextMuted))
					}
				})
			ui.Text(item.Content).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.MaxLines(2), style.Width(style.Fill), style.TextColor(style.Palette.TextMuted))
		})
}

// renderMemoryWorkingTab 渲染 Working Memory 只读页。
func renderMemoryWorkingTab(s *chatState, readSnap func() memoryPanelSnapshot) {
	ui.Column().Key("memory-working-view").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Row().Key("memory-working-hint").
			Style(style.Width(style.Fill), style.Padding(Space3, memoryModalPadding), style.Gap(Space3), style.Align(style.Center)).
			Children(func() {
				ui.Icon(IconSparkles()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Accent))
				ui.Text(locale.T("sideMemoryWorkingReadOnly")).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				ui.Spacer()
				Button(ButtonOpts{
					Icon:    IconRefreshCw(),
					Text:    locale.T("sideFileRefresh"),
					OnClick: func() { s.reloadWorkingMemory() },
					Variant: ButtonSecondary,
				}).Key("memory-working-refresh-btn")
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

		ui.Dynamic(func() {
			switch wmStateMemo.Get() {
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
				ui.ScrollView().Key("memory-working-scroll").Style(style.Grow(1), style.Width(style.Fill), style.Padding(memoryModalPadding)).Children(func() {
					themedMarkdownBlock(func() {
						ensureChatMarkdown(s)
						markdown.View(func() string { return readSnap().wmText }, &s.mdStaticOpts).Key("memory-working-markdown")
					})
				})
			}
		})
	})
}
