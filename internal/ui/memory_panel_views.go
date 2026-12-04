package mcodeui

import (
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

// renderMemoryModal 在根层挂载记忆面板（680×600，居中卡片）。外层用 DialogBase，避免卡片外多一圈黑边。
func renderMemoryModal(s *chatState) {
	c := ui.Current()
	st := getMemoryPanelState(s)
	if st == nil {
		return
	}
	memoryPanelMu.Lock()
	open := st.open
	loadedPath := st.projectPath
	tab := st.tab
	emptyQuery := strings.TrimSpace(st.searchQuery) == ""
	memoryPanelMu.Unlock()
	if !open {
		modalDragReset(modalDragMemoryPanel)
		return
	}
	// 面板可能在项目列表异步加载完成前打开：路径就绪后补一次加载，避免一直停在空态。
	if loadedPath == "" {
		if path := s.getSelectedProjectPath(); path != "" {
			s.reloadMemoryProposals()
			if tab == memoryTabSearch && emptyQuery {
				s.reloadAllMemories()
			}
		}
	}

	windowWidth, windowHeight := c.Size()
	width, height := modalResizeSize(modalDragMemoryPanel, min(MemoryPanelWidth, windowWidth-80), min(MemoryPanelHeight, windowHeight-80), min(360, max(0, windowWidth-modalDragPanelInset)), min(240, max(0, windowHeight-modalDragPanelInset)), windowWidth, windowHeight)

	Sheet(SheetProps{Key: modalDragMemoryPanel, CardKey: "memory-modal-card", Label: "memory-modal-card", Open: &open, Width: width, Height: height}, func() {
		renderMemoryHeader(s)
		renderMemoryTabs(s)
		renderMemoryBody(s)
		modalResizeGrips(modalDragMemoryPanel, width, height)
	}).Style(ui.Style{Overflow: style.Clip})
	if !open {
		modalDragReset(modalDragMemoryPanel)
		s.closeMemoryPanel()
	}
}

// renderMemoryHeader 渲染头部（56 高）：图标块、标题与副标题、「完成」。
func renderMemoryHeader(s *chatState) {
	snap := snapshotMemoryPanel(s)
	modalDragHandle(modalDragMemoryPanel, ui.Row().Key("memory-modal-header").
		Style(ui.Style{Height: style.Px(panelHeaderHeight), Width: style.Fill, Padding: style.Pad(

			0, memoryModalPadding), Gap: Space4, Align: style.Center, Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder()}).
		Children(func() {
			ui.Row().Key("memory-header-icon").
				Style(ui.Style{Width: style.Px(ControlLG), Height: style.Px(ControlLG), Radius: RadiusMD, Align: style.Center, Justify: style.Center, Background: ThemeAccent().Alpha(0.18)}).
				Children(func() {
					ui.Icon(IconBrain()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeAccent()})
				})

			ui.Column().Key("memory-header-titles").
				Style(ui.Style{Justify: style.Center}).
				Children(func() {
					ui.Text(locale.T("sideMemoryTitle")).
						Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
				})

			ui.Spacer()

			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Icon: IconRefreshCw(),
				Text: locale.T("sideFileRefresh"),
				OnClick: func() {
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
			})

			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:    locale.T("commonDone"),
				Variant: ButtonPrimary,
				OnClick: func() { s.closeMemoryPanel() },
			})
		}))
}

// renderMemoryTabs 渲染三个标签页：待审、全部记忆、Working Memory。
func renderMemoryTabs(s *chatState) {
	snap := snapshotMemoryPanel(s)
	allCount := 0
	if snap.allLoaded && !snap.allLoading {
		allCount = len(snap.allMemories)
	}
	ui.Row().Key("memory-modal-tabs").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space3, memoryModalPadding), Gap: Space2, Align: style.Center, Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder()}).
		Children(func() {
			renderMemoryTabButton(s, memoryTabPending, locale.T("sideMemoryTabPending"), snap.tab == memoryTabPending, snap.pendingCount)
			renderMemoryTabButton(s, memoryTabSearch, locale.T("sideMemoryTabAll"), snap.tab == memoryTabSearch, allCount)
			if snap.backend != "local" {
				renderMemoryTabButton(s, memoryTabWorking, "Working Memory", snap.tab == memoryTabWorking, 0)
			}
			ui.Spacer()
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(snap.projectPath).
				Style(ui.Style{FontSize: uiFont(TypeCaption), Font: "monospace", MaxLines: 1, MinWidth: style.Px(

					0), TextColor: ThemeSecondaryText()}).Shrink(1)

		})
}

// renderMemoryTabButton 渲染单个标签页按钮，count>0 时显示数量徽标。
func renderMemoryTabButton(s *chatState, tab int, label string, active bool, count int) {
	TabButton(TabButtonProps{Key: "memory-tab-" + strconv.Itoa(tab), Label: label, Active: active}, func() {
		ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, TextColor: ThemePrimaryText()})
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
	}).Style(ui.Style{Height: style.Px(memoryTabHeight), Gap: Space2, Align: style.Center}).OnClick(func() { s.switchMemoryTab(tab) })
}

// renderMemoryBody 渲染当前标签页内容。
func renderMemoryBody(s *chatState) {
	snap := snapshotMemoryPanel(s)
	switch snap.tab {
	case memoryTabSearch:
		renderMemorySearchTab(s, snap)
	case memoryTabWorking:
		renderMemoryWorkingTab(s, snap)
	default:
		renderMemoryPendingTab(s, snap)
	}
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
func renderMemoryPendingTab(s *chatState, snap memoryPanelSnapshot) {
	ms := getMemoryPanelState(s)
	if ms != nil && takeMemoryListReset(ms, false) {
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		ms.pendingList = ui.ListState{}
	}
	ui.Column().Key("memory-pending-view").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill}).Children(func() {
		if snap.err != "" && !snap.creating {
			renderMemoryErrorBanner(s, "panel", snap.err)
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(snap.proposals) == 0 {
			ui.Column().Key("memory-pending-empty").
				Style(ui.Style{Grow: 1, Width: style.Fill, Justify: style.Center, Align: style.Center, Gap: Space3}).
				Children(func() {
					if snap.loading {
						LoadingIndicator("memory-pending-loading", "", IconMD)
						return
					}
					EmptyState(EmptyStateProps{Icon: IconBrain(), Title: locale.T("sideMemoryNoPendingTitle"), Description: locale.T("sideMemoryNoPendingDesc")})
				})
		} else if ms != nil {
			ms.pendingList.Key = func(i int) any { return snap.proposals[i].ID }
			// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep ms.pendingList in a *ui.Signal and pass it
			ui.List(&ms.pendingList, len(snap.proposals), func(i int) {
				renderMemoryProposalCard(s, snap, snap.proposals[i])
			}).Key("memory-pending-list").
				Style(ui.Style{Grow: 1, MinHeight: style.Px(
					0), Width: style.Fill, Gap: Space3, Padding: style.Pad(

					memoryModalPadding)})
		}

		ui.Row().Key("memory-pending-footer").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space3, memoryModalPadding), Gap: Space3, Align: style.Center, Borders: style.Pad(

				Hairline, 0, 0, 0), BorderColor: ThemeBorder()}).
			Children(func() {
				ui.Text(locale.T("sideMemoryPendingCount", "count", len(snap.proposals))).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				ui.Spacer()
				if snap.backend != "local" {
					distillText := locale.T("sideMemoryDistillThread")
					if snap.distilling {
						distillText = locale.T("sideMemoryDistilling")
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Icon:     IconSparkles(),
						Text:     distillText,
						Disabled: !snap.hasThread || snap.distilling,
						OnClick:  func() { s.distillCurrentThread() },
						Variant:  ButtonSecondary,
					})
				}
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Icon:    IconPlus(),
					Text:    locale.T("sideMemoryNew"),
					Variant: ButtonPrimary,
					OnClick: func() { s.requestCreateMemoryProposal() },
				})
			})
	})

	if snap.creating {
		renderMemoryCreateDialog(s, snap)
	}
}

// memoryUnitTypeOptions 是编辑区可选的固定记忆类型，顺序即展示顺序。
var memoryUnitTypeOptions = []string{"fact", "preference", "decision", "plan", "procedure", "learning", "context", "event"}

// renderMemoryProposalCard 渲染一张提议卡片：标题、类型、重要度、来源、线程、
// 内容摘要（展开后编辑标题/内容/类型/重要度）、错误条，以及写入空间与「接受并写入」「拒绝」。
func renderMemoryProposalCard(s *chatState, snap memoryPanelSnapshot, p MemoryProposal) {
	expanded := snap.expanded == p.ID
	busy := snap.busyID == p.ID
	ui.Column().Key("memory-proposal-card-" + p.ID).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space4), Gap: Space3, Radius: RadiusMD, Background: ThemeOverlay(0.22)}).
		Children(func() {
			// 标题独占一行，点击展开编辑；长标题最多两行，不与元信息、按钮抢宽度。
			ui.Row().Key("memory-proposal-header-" + p.ID).
				Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Start}).
				Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					contextBaseButton("memory-proposal-toggle-"+p.ID, p.Title).
						Style(ui.Style{Width: style.Fill, Grow: 1, MinWidth: style.Px(

							0)}).Shrink(1).
						OnClick(func() { s.toggleMemoryProposalExpand(p.ID) }).
						Children(func() {
							ui.Icon(IconBrain()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeAccent()})
							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text(p.Title).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, MaxLines: 2, Grow: 1, MinWidth: style.Px(

									0), TextColor: ThemePrimaryText()}).Shrink(1)

						})
				})

			// 元信息允许换行，窄面板下收缩为多行而不是溢出卡片。
			ui.Row().Key("memory-proposal-meta-" + p.ID).
				Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space1, Align: style.Center}).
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

			motionUnfoldBody("memory-proposal-editor-unfold-"+p.ID, expanded, func() {
				ui.Column().Key("memory-proposal-editor-wrap-" + p.ID).Style(ui.Style{Width: style.Fill, Gap: Space3}).Children(func() {
					title := snap.editTitle
					content := snap.editContent
					unit := strings.TrimSpace(snap.editUnitType)
					importance := snap.editImportance
					contentRunes := utf8.RuneCountInString(content)
					ui.Column().Key("memory-proposal-editor-" + p.ID).Style(ui.Style{Width: style.Fill, Gap: Space3}).Children(func() {
						// 已选合并目标时提醒：接受会用当前草稿覆盖已有记忆。
						if p.TargetMemoryID != "" {
							Banner(BannerProps{
								Key:  "memory-edit-target-hint-" + p.ID,
								Tone: ToneWarning,
								Text: locale.T("sideMemoryOverwriteHint"),
							})
						}
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep title in a *ui.Signal and pass it
						// TODO(mygo 1.0): .OnChange is not in 1.0: see docs/ui/migration.md
						ui.TextInput(&title).Key("memory-edit-title-" + p.ID).
							Label(locale.T("sideMemoryFieldTitle")).
							Style(ui.Style{Width: style.Fill}).
							OnChange(func() { s.setMemoryEdit("title", title) })
						// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep content in a *ui.Signal and pass it
						ui.TextArea(&content).Key("memory-edit-content-" + p.ID).
							Label(locale.T("sideMemoryFieldContent")).
							Style(ui.Style{Height: style.Px(memoryEditTextAreaHeight), Width: style.Fill, FontSize: uiFont(TypeFootnote), Font: "monospace", LineHeight: 1.4, TextColor: ThemePrimaryText()}).
							OnChange(func() { s.setMemoryEdit("content", content) })
						ui.Row().Key("memory-edit-count-" + p.ID).
							Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space3, GapY: Space1, Align: style.Center}).
							Children(func() {
								countColor := ThemeSecondaryText()
								if contentRunes > 600 {
									countColor = ThemeWarning()
								}
								ui.Text(locale.T("sideMemoryCharCount", "count", contentRunes)).
									Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: countColor})
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if contentRunes > 600 {
									ui.Text(locale.T("sideMemoryCharLimitHint")).
										Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning()})
								}
								// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
								if snap.condensing {
									LoadingIndicator(nil, "", IconSM)
								}
								condenseText := locale.T("sideMemoryAICondense")
								if p.TargetMemoryID != "" {
									condenseText = locale.T("sideMemoryAIMergeCondense")
								}
								// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
								Button(ButtonOpts{
									Text:     condenseText,
									Size:     ControlXS,
									Disabled: snap.condensing || busy,
									OnClick:  func() { s.condenseMemoryDraft() },
									Variant:  ButtonSecondary,
								}).Style(ui.Style{NoShrink: true})
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if snap.condenseErr != "" {
									ui.Text(snap.condenseErr).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger()})
								}
							})
						ui.Column().Key("memory-edit-unit-" + p.ID).Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
							ui.Text(locale.T("sideMemoryFieldType")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
							ui.Row().Key("memory-edit-unit-options-" + p.ID).
								Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space2, Align: style.Center}).
								Children(func() {
									for _, option := range memoryUnitTypeOptions {
										unitOption := option
										variant := ButtonSecondary
										if unitOption == unit {
											variant = ButtonPrimary
										}
										// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
										Button(ButtonOpts{
											Text:     memoryUnitTypeLabel(unitOption),
											Variant:  variant,
											Size:     ControlXS,
											Disabled: busy,
											OnClick: func() {
												s.setMemoryEdit("unit", unitOption)
												s.invalidate()
											},
										}).Style(ui.Style{NoShrink: true})
									}
								})
						})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(p.Labels) > 0 {
							ui.Row().Key("memory-edit-labels-" + p.ID).
								Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space1, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("sideMemoryFieldTags")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
									for _, label := range p.Labels {
										memoryChip(label)
									}
								})
						}
						ui.Row().Key("memory-edit-actions-" + p.ID).
							Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space3, GapY: Space2, Align: style.Center}).
							Children(func() {
								// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep importance in a *ui.Signal and pass it
								ui.TextInput(&importance).Key("memory-edit-importance-" + p.ID).
									Label(locale.T("sideMemoryImportanceLabel")).
									Placeholder("0.5").
									Style(ui.Style{Width: 140, NoShrink: true}).
									OnChange(func() { s.setMemoryEdit("importance", importance) })
								// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
								// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
								Button(ButtonOpts{
									Text:     locale.T("sideMemorySaveEdits"),
									Variant:  ButtonPrimary,
									Disabled: busy,
									OnClick:  func() { s.saveMemoryProposalEdits() },
								}).Style(ui.Style{NoShrink: true})
								// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
								Button(ButtonOpts{
									Text:    locale.T("sideSidebarCollapse"),
									OnClick: func() { s.toggleMemoryProposalExpand(p.ID) },
									Variant: ButtonSecondary,
								}).Style(ui.Style{NoShrink: true})
							})
					})
					// 相似记忆区块放在编辑区下方，供一键设为合并目标。
					renderMemorySimilarBlock(s, snap, p, busy)
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !expanded {
				contextBaseButton("memory-proposal-summary-"+p.ID, locale.T("sideMemoryExpandEdit", "title", p.Title)).
					Style(ui.Style{Width: style.Fill, Align: style.Start}).
					OnClick(func() { s.toggleMemoryProposalExpand(p.ID) }).
					Children(func() {
						ui.Text(p.Content).
							Style(ui.Style{FontSize: uiFont(TypeCaption), Font: "monospace", MaxLines: 2, Width: style.Fill, TextColor: ThemeSecondaryText()})
					})
			}

			// 写入空间与操作按钮单独一行：左侧两个选项始终可见，右侧按钮不收缩。
			ui.Row().Key("memory-proposal-actions-" + p.ID).
				Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space2, Align: style.Center}).
				Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if p.TargetMemoryID == "" {
						ui.Text(locale.T("sideMemoryWriteTo")).Style(ui.Style{FontSize: uiFont(TypeCaption), NoShrink: true, TextColor: ThemeSecondaryText()})
						renderMemoryScopeOption(s, p, memoryScopeProject, locale.T("sideMemoryScopeProject"), busy)
						renderMemoryScopeOption(s, p, memoryScopeGlobal, locale.T("sideMemoryScopeGlobal"), busy)
					}
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)

					editText := locale.T("sideMemoryViewEdit")
					if expanded {
						editText = locale.T("sideSidebarCollapse")
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    editText,
						OnClick: func() { s.toggleMemoryProposalExpand(p.ID) },
						Variant: ButtonSecondary,
					}).Style(ui.Style{NoShrink: true})
					if busy {
						LoadingIndicator(nil, "", IconSM)
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Icon:     IconX(),
						Text:     locale.T("sideMemoryReject"),
						Variant:  ButtonDanger,
						Disabled: busy,
						OnClick:  func() { s.rejectMemoryProposal(p.ID) },
					}).Style(ui.Style{NoShrink: true})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Icon:     IconCheck(),
						Text:     locale.T("sideMemoryAcceptWrite"),
						Variant:  ButtonPrimary,
						Disabled: busy,
						OnClick:  func() { s.acceptMemoryProposal(p.ID) },
					}).Style(ui.Style{NoShrink: true})
				})
		})
}

// renderMemorySimilarBlock 渲染「相似的已有记忆」：加载中显示 spinner，无结果显示空态，
// 否则逐条列出标题、内容前两行与类型，并在右侧提供设为/取消合并目标的按钮。
func renderMemorySimilarBlock(s *chatState, snap memoryPanelSnapshot, p MemoryProposal, busy bool) {
	if snap.similarFor != p.ID {
		return
	}
	ui.Column().Key("memory-similar-" + p.ID).Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
		ui.Text(locale.T("sideMemorySimilarTitle")).Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 600, TextColor: ThemeSecondaryText()})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case snap.similarLoading:
			ui.Row().Key("memory-similar-loading-" + p.ID).
				Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).
				Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					LoadingIndicator(nil, locale.T("sideMemorySearchingSimilar"), IconSM).Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
				})
		case snap.similarErr != "":
			ui.Text(snap.similarErr).Style(ui.Style{FontSize: uiFont(TypeCaption), Width: style.Fill, TextColor: ThemeDanger()})
		case len(snap.similarItems) == 0:
			ui.Text(locale.T("sideMemoryNoSimilar")).Style(ui.Style{FontSize: uiFont(TypeCaption), Width: style.Fill, TextColor: ThemeSecondaryText()})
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
	ui.Row().Key("memory-similar-item-" + p.ID + "-" + item.ID).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space2, Space3), Gap: Space3, Align: style.Start, Radius: RadiusSM, Background: ThemeOverlay(0.16)}).
		Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Column().Key("memory-similar-body-" + p.ID + "-" + item.ID).
				Style(ui.Style{Grow: 1, MinWidth: style.Px(

					0), Gap: Space1}).Shrink(1).
				Children(func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(item.Title).
						Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 600, MaxLines: 1, Width: style.Fill, MinWidth: style.Px(

							0), TextColor: ThemePrimaryText()}).Shrink(1)

					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(item.Content).
						Style(ui.Style{FontSize: uiFont(TypeCaption), Font: "monospace", MaxLines: 2, Width: style.Fill, MinWidth: style.Px(

							0), TextColor: ThemeSecondaryText()}).Shrink(1)

					ui.Row().Key("memory-similar-meta-" + p.ID + "-" + item.ID).
						Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space1, Align: style.Center}).
						Children(func() {
							memoryChip(memoryUnitTypeLabel(item.UnitType))
						})
				})
			ui.Column().Key("memory-similar-action-" + p.ID + "-" + item.ID).
				Style(ui.Style{NoShrink: true, Gap: Space1, Align: style.End}).
				Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if selected {
						ui.Text(locale.T("sideMemorySelectedMergeTarget")).
							Style(ui.Style{FontSize: uiFont(TypeCaption), MaxLines: 1, NoShrink: true, TextColor: ThemeAccent()})
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:     locale.T("sideMemoryCancelMerge"),
							Size:     ControlSM,
							Disabled: busy,
							OnClick:  func() { s.setMemoryProposalTarget(p.ID, "") },
							Variant:  ButtonSecondary,
						}).Style(ui.Style{NoShrink: true})
						return
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:     locale.T("sideMemoryMergeIntoThis"),
						Size:     ControlSM,
						Disabled: busy,
						OnClick:  func() { s.setMemoryProposalTarget(p.ID, item.ID) },
						Variant:  ButtonSecondary,
					}).Style(ui.Style{NoShrink: true})
				})
		})
}

// renderMemoryScopeOption 渲染写入空间的单个选项：选中项用主色高亮，点击未选中项才切换。
func renderMemoryScopeOption(s *chatState, p MemoryProposal, scope, text string, busy bool) {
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
	// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
	Button(props).Style(ui.Style{NoShrink: true})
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
func renderMemoryCreateDialog(s *chatState, snap memoryPanelSnapshot) {
	c := ui.Current()
	title := snap.newTitle
	content := snap.newContent
	unit := snap.newUnitType
	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragMemoryCreate, 480, 450, min(360, max(0, winW-modalDragPanelInset)), min(240, max(0, winH-modalDragPanelInset)), winW, winH)
	open := true
	Sheet(SheetProps{Key: modalDragMemoryCreate, CardKey: "memory-create-card", Label: "memory-create-card", Open: &open, Width: width, Height: height}, func() {
		ui.Column().
			Style(ui.Style{Width: style.Fill, Grow: 1, Padding: style.Pad(
				Space5), Gap: Space4}).
			Children(func() {
				modalDragHandle(modalDragMemoryCreate, ui.Row().Key("memory-create-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("sideMemoryNew")).Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))
				TextField(TextFieldProps{Key: "memory-new-title", Value: &title, Label: locale.T("sideMemoryFieldTitle"), Placeholder: locale.T("sideMemoryNewTitlePlaceholder"), FillWidth: true, AutoFocus: true, OnChange: func(value string) { s.setMemoryNewField("title", value) }})
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep content in a *ui.Signal and pass it
				// TODO(mygo 1.0): .OnChange is not in 1.0: see docs/ui/migration.md
				ui.TextArea(&content).Key("memory-new-content").
					Label(locale.T("sideMemoryFieldContent")).
					Style(ui.Style{Height: style.Px(max(40, height-330)), Width: style.Fill, FontSize: uiFont(TypeFootnote), Font: "monospace", LineHeight: 1.4, TextColor: ThemePrimaryText()}).
					OnChange(func() { s.setMemoryNewField("content", content) })
				TextField(TextFieldProps{Key: "memory-new-unit", Value: &unit, Label: locale.T("sideMemoryFieldType"), Placeholder: "fact / insight / preference", FillWidth: true, OnChange: func(value string) { s.setMemoryNewField("unit", value) }})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if snap.err != "" {
					ui.Text(snap.err).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Width: style.Fill})
				}
				FormActions("memory-create-actions", func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text: locale.T("commonCancel"),
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.cancelCreateMemoryProposal()
						},
						Variant: ButtonSecondary,
					})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    locale.T("sideMemoryAddToPending"),
						Variant: ButtonPrimary,
						OnClick: func() {
							modalDragReset(modalDragMemoryCreate)
							s.createMemoryProposal()
						},
					})
				})
				modalResizeGrips(modalDragMemoryCreate, width, height)
			})
	})
	if !open {
		modalDragReset(modalDragMemoryCreate)
		s.cancelCreateMemoryProposal()
	}
}

// renderMemorySearchTab 渲染全部记忆/搜索页：搜索框、导出按钮与列表（查询为空时按创建时间倒序列出全部记忆）。
func renderMemorySearchTab(s *chatState, snap memoryPanelSnapshot) {
	ms := getMemoryPanelState(s)
	if ms != nil && takeMemoryListReset(ms, true) {
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		ms.searchList = ui.ListState{}
	}
	query := snap.searchQuery
	ui.Column().Key("memory-search-view").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill}).Children(func() {
		ui.Row().Key("memory-search-bar").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space3, memoryModalPadding), Gap: Space3, Align: style.Center}).
			Children(func() {
				SearchField(TextFieldProps{
					Key:         "memory-search-input",
					Value:       &query,
					Label:       locale.T("sideMemorySearchLabel"),
					Placeholder: locale.T("sideMemorySearchPlaceholder"),
					Clearable:   true,
					ClearLabel:  locale.T("sideFileClearShort"),
					Grow:        true,
					OnChange:    func(value string) { s.editMemorySearchQuery(value) },
					OnSubmit:    func(string) { s.searchMemories() },
				})
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Icon:    IconSearch(),
					Text:    locale.T("commonSearch"),
					Label:   locale.T("sideMemoryRunSearch"),
					Variant: ButtonSecondary,
					OnClick: func() { s.searchMemories() },
				})
				exportText := locale.T("sideMemoryExport")
				if snap.exporting {
					exportText = locale.T("sideMemoryExporting")
				}
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Icon:     IconFile(),
					Text:     exportText,
					Label:    locale.T("sideMemoryExportTitle"),
					Disabled: snap.exporting,
					OnClick:  func() { s.exportMemories() },
					Variant:  ButtonSecondary,
				}).Style(ui.Style{NoShrink: true})
			})

		errMsg := snap.allErr
		if snap.searched {
			errMsg = snap.searchErr
		}
		if errMsg != "" {
			renderMemoryErrorBanner(s, "search", errMsg)
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if snap.searchNotice != "" {
			ui.Row().Key("memory-search-notice").
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					Space2, memoryModalPadding), Gap: Space3, Align: style.Center}).
				Children(func() {
					ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeAccent()})
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(snap.searchNotice).
						Style(ui.Style{FontSize: uiFont(TypeCaption), Grow: 1, MinWidth: style.Px(

							0), TextColor: ThemeSecondaryText()}).Shrink(1)

				})
		}

		isLoading := snap.allLoading
		loadingText := locale.T("sideMemoryLoadingList")
		if snap.searched {
			isLoading = snap.searchLoading
			loadingText = locale.T("sideMemorySearchingList")
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if isLoading {
			ui.Column().Key("memory-search-loading").
				Style(ui.Style{Grow: 1, Width: style.Fill, Justify: style.Center, Align: style.Center, Gap: Space3}).
				Children(func() {
					LoadingIndicator("memory-search-spinner", loadingText, IconMD)
				})
			return
		}

		items := snap.allMemories
		if snap.searched {
			items = snap.searchResults
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(items) == 0 {
			ui.Column().Key("memory-search-empty").
				Style(ui.Style{Grow: 1, Width: style.Fill, Justify: style.Center, Align: style.Center, Gap: Space3}).
				Children(func() {
					EmptyState(EmptyStateProps{Icon: IconSearch(), Title: memorySearchEmptyTitle(snap), Description: memorySearchEmptyDesc(snap)})
				})
			return
		}

		if ms == nil {
			return
		}
		countText := locale.T("sideMemoryTotalCount", "count", len(items))
		if snap.searched {
			countText = locale.T("sideMemoryMatchedCount", "count", len(items))
		}
		ui.Row().Key("memory-search-count").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space2, memoryModalPadding, 0, memoryModalPadding)}).
			Children(func() {
				ui.Text(countText).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
			})
		ms.searchList.Key = func(i int) any { return items[i].ID }
		// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep ms.searchList in a *ui.Signal and pass it
		ui.List(&ms.searchList, len(items), func(i int) {
			renderMemoryItemCard(s, snap, items[i])
		}).Key("memory-search-list").
			Style(ui.Style{Grow: 1, MinHeight: style.Px(
				0), Width: style.Fill, Gap: Space3, Padding: style.Pad(

				memoryModalPadding)})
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
func renderMemoryItemCard(s *chatState, snap memoryPanelSnapshot, item MemoryItem) {
	confirming := snap.forgetConfirmID == item.ID
	forgetting := snap.forgettingID == item.ID
	forgetText := locale.T("sideMemoryForget")
	if confirming {
		forgetText = locale.T("sideMemoryConfirmForget")
	}
	ui.Column().Key("memory-item-card-" + item.ID).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space4), Gap: Space2, Radius: RadiusMD, Background: ThemeOverlay(0.22)}).
		Children(func() {
			ui.Row().Key("memory-item-header-" + item.ID).
				Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).
				Children(func() {
					ui.Icon(IconNote()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true, TextColor: ThemeAccent()})
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(item.Title).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, MaxLines: 1, Grow: 1, MinWidth: style.Px(

							0), TextColor: ThemePrimaryText()}).Shrink(1)

					if forgetting {
						LoadingIndicator(nil, "", IconSM)
					}
					if confirming {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:     locale.T("commonCancel"),
							Label:    locale.T("sideMemoryCancelForgetLabel", "title", item.Title),
							Size:     ControlSM,
							Disabled: forgetting || snap.forgettingID != "",
							OnClick:  func() { s.cancelForgetMemory() },
							Variant:  ButtonSecondary,
						}).Style(ui.Style{NoShrink: true})
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Icon:     IconTrash2(),
						Text:     forgetText,
						Label:    locale.T("sideMemoryForgetLabel", "title", item.Title),
						Variant:  ButtonDanger,
						Size:     ControlSM,
						Disabled: forgetting || snap.forgettingID != "",
						OnClick:  func() { s.requestForgetMemory(item.ID) },
					}).Style(ui.Style{NoShrink: true})
				})
			ui.Row().Key("memory-item-meta-" + item.ID).
				Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, GapY: Space1, Align: style.Center}).
				Children(func() {
					memoryChip(memoryUnitTypeLabel(item.UnitType))
					memoryChip(locale.T("sideMemoryImportanceValue", "value", formatImportance(item.Importance)))
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !item.CreatedAt.IsZero() {
						ui.Text(item.CreatedAt.Format("2006-01-02 15:04")).
							Style(ui.Style{FontSize: uiFont(TypeCaption), NoShrink: true, TextColor: ThemeSecondaryText()})
					}
				})
			ui.Text(item.Content).
				Style(ui.Style{FontSize: uiFont(TypeCaption), Font: "monospace", MaxLines: 2, Width: style.Fill, TextColor: ThemeSecondaryText()})
		})
}

// renderMemoryWorkingTab 渲染 Working Memory 只读页。
func renderMemoryWorkingTab(s *chatState, snap memoryPanelSnapshot) {
	c := ui.Current()
	ui.Column().Key("memory-working-view").Style(ui.Style{Grow: 1, Width: style.Fill}).Children(func() {
		ui.Row().Key("memory-working-hint").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space3, memoryModalPadding), Gap: Space3, Align: style.Center}).
			Children(func() {
				ui.Icon(IconSparkles()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeAccent()})
				ui.Text(locale.T("sideMemoryWorkingReadOnly")).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				ui.Spacer()
				// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
				Button(ButtonOpts{
					Icon:    IconRefreshCw(),
					Text:    locale.T("sideFileRefresh"),
					OnClick: func() { s.reloadWorkingMemory() },
					Variant: ButtonSecondary,
				})
			})

		if snap.wmErr != "" {
			renderMemoryErrorBanner(s, "working", snap.wmErr)
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if snap.wmLoading {
			ui.Column().Key("memory-working-loading").
				Style(ui.Style{Grow: 1, Width: style.Fill, Justify: style.Center, Align: style.Center}).
				Children(func() {
					LoadingIndicator(nil, "", IconMD)
				})
			return
		}

		if strings.TrimSpace(snap.wmText) == "" {
			EmptyState(EmptyStateProps{
				Key:   "memory-working-empty",
				Icon:  IconNotebook(),
				Title: locale.T("sideMemoryWorkingEmpty"),
			}).Style(ui.Style{Grow: 1, Width: style.Fill, Justify: style.Center})
			return
		}

		ui.ScrollView().Key("memory-working-scroll").Style(ui.Style{Grow: 1, Width: style.Fill, Padding: style.Pad(memoryModalPadding)}).Children(func() {
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			markdown.View(c.Key("memory-working-markdown"), snap.wmText, &s.mdStaticOpts)
		})
	})
}
