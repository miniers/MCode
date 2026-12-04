package mcodeui

import (
	"bytes"
	"context"
	"image"
	"math"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/assets"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// TrafficLightInset 是侧边栏隐藏时聊天标题栏为窗口交通灯预留的左边距（78pt）。
const TrafficLightInset float32 = 78

// chatHeaderBaseInset 是侧边栏显示时聊天标题栏的常规水平内边距。
const chatHeaderBaseInset float32 = 20

// chatHeaderHeight 为内容 28、上下内边距各 8 与底部分隔线 1 之和。
const chatHeaderHeight = HeaderHeight

// chatHeroFontSize 是空态引导大标语的字号：字阶最高到 TypePageTitle，这一处展示标题单独取值。
const chatHeroFontSize float32 = 28

// chatHeaderLeadingInsetFrom 按侧边栏显示进度，在给定的前导边距与常规内边距之间插值：
// 侧边栏完全隐藏（进度 0）时让出前导边距（macOS 是交通灯，Windows 为 0），
// 完全显示（进度 1）时回到常规内边距，中间按进度插值。
func chatHeaderLeadingInsetFrom(leadingInset, sidebarVisibleProgress float32) float32 {
	if sidebarVisibleProgress < 0 {
		sidebarVisibleProgress = 0
	} else if sidebarVisibleProgress > 1 {
		sidebarVisibleProgress = 1
	}
	return leadingInset + (chatHeaderBaseInset-leadingInset)*sidebarVisibleProgress
}

// chatHeaderLeadingInset 按侧边栏显示进度计算聊天标题栏的左边距：
// 侧边栏完全隐藏（进度 0）时预留交通灯区域，完全显示（进度 1）时回到常规内边距，中间按进度插值。
func chatHeaderLeadingInset(sidebarVisibleProgress float32) float32 {
	return chatHeaderLeadingInsetFrom(TrafficLightInset, sidebarVisibleProgress)
}

// chatListHandle 持有当前挂载的会话时间线列表句柄，供锚定、查找、迷你地图等跨文件读取与滚动。
type chatListHandle struct {
	list               *ui.ListElement[string, string]
	followEnd          bool
	pendingScrollToEnd bool
	hasPendingRow      bool
	pendingRow         int
	pendingAlign       style.Align
}

func newChatListHandle() chatListHandle {
	return chatListHandle{followEnd: true}
}

func (h *chatListHandle) attach(l *ui.ListElement[string, string]) {
	if h == nil || l == nil {
		return
	}
	h.list = l
	if h.followEnd {
		l.FollowEnd()
	}
	if h.pendingScrollToEnd {
		h.pendingScrollToEnd = false
		l.ScrollToEnd()
	} else if h.hasPendingRow {
		h.hasPendingRow = false
		l.ScrollTo(h.pendingRow, h.pendingAlign)
	}
}

func (h *chatListHandle) detach(l *ui.ListElement[string, string]) {
	if h == nil || h.list != l {
		return
	}
	h.list = nil
}

func (h *chatListHandle) SetFollowEnd(on bool) {
	if h == nil {
		return
	}
	h.followEnd = on
	if on && h.list != nil && h.list.Valid() {
		h.list.FollowEnd()
	}
}

func (h *chatListHandle) FollowEnd() bool {
	if h == nil {
		return false
	}
	return h.followEnd
}

func (h *chatListHandle) ScrollToEnd() {
	if h == nil {
		return
	}
	h.followEnd = true
	h.hasPendingRow = false
	if h.list != nil && h.list.Valid() {
		h.list.ScrollToEnd()
		return
	}
	h.pendingScrollToEnd = true
}

func (h *chatListHandle) ScrollTo(row int, align style.Align, a ...ui.Animation) {
	if h == nil {
		return
	}
	h.pendingScrollToEnd = false
	if h.list != nil && h.list.Valid() {
		h.list.ScrollTo(row, align, a...)
		return
	}
	h.hasPendingRow = true
	h.pendingRow = row
	h.pendingAlign = align
}

func (h *chatListHandle) AtEnd() bool {
	if h != nil && h.list != nil && h.list.Valid() {
		return h.list.AtEnd()
	}
	return true
}

func (h *chatListHandle) Visible() (first, last int) {
	if h != nil && h.list != nil && h.list.Valid() {
		return h.list.Visible()
	}
	return 0, 0
}

func (h *chatListHandle) Bounds() ui.Rect {
	if h != nil && h.list != nil && h.list.Valid() {
		return h.list.Bounds()
	}
	return ui.Rect{}
}

// timelineRowData 保存时间线单行的渲染输入，仅在该行数据实际变化时触发该行重建。
type timelineRowData struct {
	item            timelineItem
	liveID          string
	lastLiveID      string
	isLastAssistant bool
	hasUsage        bool
	turnUsage       TokenUsage
	topGap          float32
}

func timelineRowDataEqual(a, b timelineRowData) bool {
	if a.liveID != b.liveID || a.lastLiveID != b.lastLiveID ||
		a.isLastAssistant != b.isLastAssistant || a.hasUsage != b.hasUsage ||
		a.topGap != b.topGap {
		return false
	}
	return reflect.DeepEqual(a.turnUsage, b.turnUsage) && reflect.DeepEqual(a.item, b.item)
}

type chatRenderSnap struct {
	selectedID          string
	rev                 uint64
	messages            []Message
	timelineItems       []timelineItem
	rowIDs              []string
	rows                map[string]timelineRowData
	isRunning           bool
	hasForwardedContext bool
	dockDec             composerDockDecision
	boardGroups         stewardGroups
	showBoard           bool
}

func computeChatRenderSnap(s *chatState) chatRenderSnap {
	updateChatPaneWidth(s)
	// 切换「自动折叠思考内容」后工具组与回合折叠的默认开合要跟着变，即使没有新消息也需重建。
	groupsOpenChanged := timelineSettingsChanged(s)
	// 发送后置顶消息的开关：isPinSentMessageEnabled 会锁设置状态的锁，必须在 s.mu 之前取。
	pinEnabled := isPinSentMessageEnabled(s)

	s.mu.Lock()
	s.revealFrame++
	selectedID := s.selectedThreadID
	s.mu.Unlock()
	s.syncStewardBoard(stewardSelected(s, selectedID))
	var runningTurnKey int
	for {
		runningTurnKey = timelineRunningTurnKey(s, selectedID)
		s.mu.Lock()
		if selectedID == s.selectedThreadID {
			break
		}
		selectedID = s.selectedThreadID
		s.mu.Unlock()
	}
	expandedRev := s.expandedRev
	needRebuild := s.messagesRev != s.timelineCacheRev || s.timelineCacheMsgs == nil || expandedRev != s.timelineCacheExpandedRev || selectedID != s.timelineSnapshotThreadID || runningTurnKey != s.timelineSnapshotRunningTurn || groupsOpenChanged
	rev := s.messagesRev
	var messages []Message
	if needRebuild {
		messages = make([]Message, len(s.messages))
		copy(messages, s.messages)
	}
	curUsage := s.threadUsage
	curApprovals := slices.Clone(s.approvals)
	var curResolvedPlans []resolvedPlan
	if s.resolvedPlans != nil && selectedID != "" {
		curResolvedPlans = slices.Clone(s.resolvedPlans[selectedID])
	}
	var curAnsweredQuestions []answeredQuestion
	if s.answeredQuestions != nil && selectedID != "" {
		curAnsweredQuestions = slices.Clone(s.answeredQuestions[selectedID])
	}
	// 发送后锚定刚发出的消息：sending 或乐观运行中时先记下锚点，等消息到达后顶对齐（见 chat_anchor.go）。
	holdAnchor := s.syncChatAnchorLocked(selectedID, pinEnabled)
	// 切换会话或发送消息后滚到底并恢复跟随；等消息到达后再消费，其余时候不干预用户的滚动。
	needScrollToEnd := s.scrollToEnd && len(s.messages) > 0
	if needScrollToEnd {
		s.scrollToEnd = false
	}
	if holdAnchor {
		s.scrollToEnd = false
	}
	var expandedCopy map[string]bool
	if len(s.expandedTool) > 0 {
		expandedCopy = make(map[string]bool, len(s.expandedTool))
		for k, v := range s.expandedTool {
			expandedCopy[k] = v
		}
	}
	running := false
	mainRunning := false
	for _, th := range s.threads {
		if th.ID == selectedID {
			// 子线程仍在跑时这一轮没结束，末尾活动组仍是“进行中”的组。
			mainRunning = th.IsRunning
			running = mainRunning || th.SwarmBusy
			break
		}
	}
	s.mu.Unlock()

	if needScrollToEnd && !holdAnchor {
		s.chatList.SetFollowEnd(true)
		s.chatList.ScrollToEnd()
	} else if holdAnchor {
		s.chatList.SetFollowEnd(false)
	}

	liveGroupID := liveToolGroupID(messages, running)
	if needRebuild {
		items, newFps := s.rebuildTimelineIncremental(selectedID, messages, expandedCopy, liveGroupID)
		s.mu.Lock()
		s.timelineCacheRev = rev
		s.timelineCacheMsgs = messages
		s.timelineCacheItems = items
		s.timelineAssembledValid = false
		s.timelineCacheExpandedRev = expandedRev
		s.timelineSnapshotThreadID = selectedID
		s.timelineSnapshotMsgs = newFps
		s.timelineSnapshotExpanded = cloneBoolMap(expandedCopy)
		s.mu.Unlock()
	} else {
		messages = s.timelineCacheMsgs
	}

	// 问答记录消息已经进来时，同一请求的内存记录不再交给时间线：卡片由消息渲染，
	// 内存记录只在消息到达前用于即时显示，两者同时出现就是两张卡片。
	curAnsweredQuestions = dropAnsweredQuestionsRecordedInMessages(curAnsweredQuestions, messages)
	curResolvedPlans = dropResolvedPlansRecordedInMessages(curResolvedPlans, messages)

	boardGroups := s.stewardBoardGroupsCached()
	showBoard := stewardSelected(s, selectedID) && stewardBoardWide(chatAreaWidth(s)) && stewardBoardCount(boardGroups) > 0
	if showBoard {
		setChatPaneWidth(s, chatAreaWidth(s)-stewardBoardWidth)
	}

	var liveID string
	s.mu.Lock()
	isRunning := running
	if mainRunning && len(messages) > 0 {
		lastMsg := messages[len(messages)-1]
		if (lastMsg.Role == "assistant" || lastMsg.Kind == "reasoning") && lastMsg.Role != "user" && lastMsg.Role != "tool" && lastMsg.Role != "system" {
			liveID = lastMsg.ID
		}
	}
	if liveID != "" {
		s.lastLiveID = liveID
	}
	lastLiveID := s.lastLiveID
	s.mu.Unlock()

	timelineItems := s.assembledTimelineItemsWithQuestions(curResolvedPlans, curAnsweredQuestions)
	timelineItems = attachPendingPlanItems(slices.Clip(timelineItems), curApprovals, selectedID)
	if waitData := backgroundTasksFor(s, selectedID); shouldShowBackgroundWait(isRunning, waitData) {
		timelineItems = append(timelineItems, backgroundWaitItem(selectedID))
	}
	if curUsage.Total.Input+curUsage.Total.Output > 0 {
		timelineItems = append(timelineItems, sessionUsageItem(selectedID))
	}
	if isRunning {
		timelineItems = append(timelineItems, runningIndicatorItem(selectedID))
	}

	turnRunning, latestTurn := s.runningTurn(selectedID)
	ensureChatMarkdown(s)
	lastAssistantPerTurn := s.lastAssistantPerTurn()
	listGap := currentDensity(s).Gap

	rowIDs := make([]string, len(timelineItems))
	rows := make(map[string]timelineRowData, len(timelineItems))
	for i, item := range timelineItems {
		rowIDs[i] = item.id
		turnUsage, hasUsage := curUsage.Turns[item.turnIndex]
		isLastAssistant := itemHoldsTurnEnd(item, lastAssistantPerTurn) &&
			!turnRunSuppressesEnd(turnRunning, latestTurn, item.turnIndex)
		rows[item.id] = timelineRowData{
			item:            item,
			liveID:          liveID,
			lastLiveID:      lastLiveID,
			isLastAssistant: isLastAssistant,
			hasUsage:        hasUsage,
			turnUsage:       turnUsage,
			topGap:          timelineItemTopGap(timelineItems, i, listGap),
		}
	}

	hasForwardedContext := s.hasForwardedContextBody(selectedID)
	hero := composerThreadEmpty(len(messages), len(curResolvedPlans), len(curAnsweredQuestions)) && !hasForwardedContext
	dockDec := s.composerDockDecisionFor(hero, selectedID)

	return chatRenderSnap{
		selectedID:          selectedID,
		rev:                 rev,
		messages:            messages,
		timelineItems:       timelineItems,
		rowIDs:              rowIDs,
		rows:                rows,
		isRunning:           isRunning,
		hasForwardedContext: hasForwardedContext,
		dockDec:             dockDec,
		boardGroups:         boardGroups,
		showBoard:           showBoard,
	}
}

// renderChat 渲染右侧主会话区。
func renderChat(s *chatState) {
	renderBackupStartupResult(s)
	ui.Effect(func() {
		if s != nil {
			s.track()
		}
		if c := ui.Current(); c != nil {
			_ = c.Size().Get()
		}
		updateChatPaneWidth(s)
	})

	// 撤销轮次预览弹窗（撤销入口）
	renderRevertDialog(s)

	// 「显示完整输出」弹窗挂在会话根上：时间线行在虚拟列表内部，放在行里不会成为根级弹窗。
	ui.Show(func() bool {
		if s == nil {
			return false
		}
		s.track()
		s.mu.Lock()
		open := s.toolOutputDialog != nil
		s.mu.Unlock()
		return open
	}, func() {
		renderToolOutputDialog(s)
	})

	// 终端会话全部列表弹窗挂在会话根上。
	renderTerminalSessionsModal(s)

	selectedThreadID := ui.NewMemo(func() string {
		s.track()
		return s.chatSelectedThreadID()
	})
	hasThread := ui.NewMemo(func() bool {
		return selectedThreadID.Get() != ""
	})

	ui.Show(hasThread, func() {
		renderChatActive(s)
	}, func() {
		renderChatEmpty(s)
	})

	renderStewardTaskDetailSheet(s)
}

func renderChatEmpty(s *chatState) {
	fs := getSidebarFooterState(s)
	addProjOpen := ui.NewSignal(fs.chatAddProjectOpen)
	ui.Watch(addProjOpen.Get, func(on, _ bool) {
		fs.chatAddProjectOpen = on
	})
	ui.WatchFunc(func() bool {
		s.track()
		return fs.chatAddProjectOpen
	}, func(on, _ bool) {
		if on != addProjOpen.Peek() {
			addProjOpen.Set(on)
		}
	}, nil)

	hasProjects := ui.NewMemo(func() bool {
		s.track()
		s.mu.Lock()
		n := len(s.projects)
		s.mu.Unlock()
		return n > 0
	})

	ui.Column().Key("chat-empty").Style(ui.Style{Grow: 1, Height: style.Fill, Justify: style.Center, Align: style.Center}).Children(func() {
		ui.Show(hasProjects, func() {
			ui.Text(locale.T("cmpChatSelectOrNew")).Style(func() ui.Style {
				return ui.Style{TextColor: ThemeSecondaryText(), FontSize: TypePageTitle}
			})
			Button(ButtonOpts{Key: "chat-onboarding", Text: locale.T("cmpChatOnboarding"), Variant: ButtonSecondary, OnClick: func() { openOnboarding(s) }})
		}, func() {
			btn := Button(ButtonOpts{
				Key:     "chat-add-project",
				Text:    locale.T("cmpChatAddProject"),
				Variant: ButtonPrimary,
				OnClick: func() {
					togglePopoverOpen(addProjOpen)
					s.invalidate()
				},
			})
			appPopover(btn, addProjOpen, func() { fs.chatAddProjectOpen = false }, func() {
				renderAddProjectPopover(s)
			})
		})
	})
}

func renderChatActive(s *chatState) {
	c := ui.Current()
	initSnap := computeChatRenderSnap(s)
	latestSnap := initSnap
	latestSnapSig := ui.NewSignal(0) // 版本递增供不涉及行切片的轻量订阅使用
	isDockedSig := ui.NewSignal(initSnap.dockDec.Docked)
	dockPromoteSig := ui.NewSignal(initSnap.dockDec.Promote)
	showBoardSig := ui.NewSignal(initSnap.showBoard)
	rowIDsSig := ui.NewSignalFunc(initSnap.rowIDs, slices.Equal[[]string])
	rowSigs := make(map[string]*ui.Signal[timelineRowData])
	rowEls := make(map[string]ui.Element)

	type chatWatchKey struct {
		gen  uint64
		w, h float32
	}
	var sizeReader ui.Reader[ui.Size]
	if c != nil {
		sizeReader = c.Size()
	}
	ui.Watch(func() chatWatchKey {
		s.track()
		var w, h float32
		if sizeReader != nil {
			sz := sizeReader.Get()
			w, h = sz.Width, sz.Height
		}
		return chatWatchKey{gen: s.invalidateGen.Load(), w: w, h: h}
	}, func(_, _ chatWatchKey) {
		snap := computeChatRenderSnap(s)
		latestSnap = snap
		isDockedSig.Set(snap.dockDec.Docked)
		dockPromoteSig.Set(snap.dockDec.Promote)
		showBoardSig.Set(snap.showBoard)
		rowIDsSig.Set(snap.rowIDs)
		for id, sig := range rowSigs {
			if data, ok := snap.rows[id]; ok {
				sig.Set(data)
			}
		}
		latestSnapSig.Set(latestSnapSig.Peek() + 1)
	})

	// 回合跳转快捷键：跳到上一个或下一个用户消息所在的 item。
	// ⌥⌘↑ 和 ⌥⌘↓ 已被 shortcuts.go 中的 previous-thread / next-thread 占用；
	// 依要求改用未被占用的快捷键 ⌃⌥↑ / ⌃⌥↓ (ui.Ctrl|ui.Alt 加 ui.KeyUp / ui.KeyDown)。
	ui.Shortcut(ui.Ctrl|ui.Alt, ui.KeyUp, func() {
		jumpToAdjacentUserMessage(s, latestSnap.timelineItems, -1)
	})
	ui.Shortcut(ui.Ctrl|ui.Alt, ui.KeyDown, func() {
		jumpToAdjacentUserMessage(s, latestSnap.timelineItems, 1)
	})

	// 会话内查找（默认 ⌘F）：按有效绑定检测，改键后同样生效。
	// 终端、网页预览或文件预览聚焦时优先打开对应的搜索条；其余场景打开会话内查找。
	if mods, key, ok := shortcutBindingFor("find-in-thread"); ok {
		ui.Shortcut(mods, key, func() {
			if !openTerminalSearchIfFocused(s) && !openPreviewFindIfFocused(s) && !openFileManagerFindIfFocused(s) && !openArtifactsSearchIfFocused(s) {
				s.openChatFind()
			}
		})
	}

	reserveLeading := motionAnimateTo(func() float32 {
		s.track()
		return swarmFloatReserve(s).leading
	}, DurSheet, motionEaseStandard)
	reserveTrailing := motionAnimateTo(func() float32 {
		s.track()
		return swarmFloatReserve(s).trailing
	}, DurSheet, motionEaseStandard)

	isHero := ui.NewMemo(func() bool { return !isDockedSig.Get() })

	ui.Row().Key("steward-chat-layout").Style(ui.Style{Grow: 1, Height: style.Fill}).Children(func() {
		ui.Column().Key("chat-main").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill}).Children(func() {
			// 子代理面板停靠在聊天列两侧：先算出它们让出的宽度，再渲染面板（先于头部构建，避免浮窗覆盖标题栏下拉菜单）
			renderSwarmBeeFloats(s)

			// 会话头部：显示会话标题与项目动作
			renderChatHeader(s, initSnap.selectedID, ThreadUsage{}, sidebarVisibleProgress(s))
			ui.Dynamic(func() {
				_ = latestSnapSig.Get()
				renderStewardTaskBand(s, latestSnap.selectedID)
			})

			// 消息列表与输入框布局（两侧为停靠的子代理面板让出宽度，聊天内容在剩余空间里居中）
			chatBody := ui.Column().Key("chat-body-container").
				Style(func() ui.Style {
					return ui.Style{
						Grow: 1, MinHeight: style.Px(0), Width: style.Fill,
						Padding: style.Pad(0, reserveTrailing.Get(), 0, reserveLeading.Get()),
					}
				}).
				OnFileDragOver(func(over bool) {
					setComposerFileDragOver(s, over)
				}).
				OnFileDrop(func(files []string) {
					s.addAttachmentFiles(files)
				})
			if composerInspectorDrop(s, chatBody) {
				setComposerFileDragOver(s, true)
			}

			var timelineEl ui.Element
			var dockEl ui.Element

			chatBody.Children(func() {
				// chatStage 位于 chatBody 的水平让位内边距之内：Absolute 定位（底部悬浮区与渐变遮罩）
				// 相对 chatStage 排版，才会跟着 swarmReserve 的左右让位一起收窄或移动。
				chatStage := ui.Column().Key("chat-stage").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
				chatStage.Children(func() {
					// Hero 顶部区：空态时输入框垂直居中，上方展示审批与引导屏。
					ui.Show(isHero, func() {
						renderSwarmQuestionBanner(s)
						renderApproval(s)
						ui.Spacer()
						heroExit := motionTransition(
							ui.Transition{Animation: ui.Animation{Duration: composerHeroExitDuration, Ease: EaseOut}, Colors: true, Opacity: true},
							nil,
							&ui.Style{Opacity: style.Frac(0)},
						)
						ui.Column().Key("chat-hero-container").
							Style(ui.Style{Width: style.Fill, Align: style.Center}.With(heroExit)).
							Children(func() {
								ui.Dynamic(func() {
									_ = latestSnapSig.Get()
									sid := latestSnap.selectedID
									// 转发/分叉出来的新会话还没有消息：改为展示来源引导卡片，不再显示通用的新会话引导。
									if !renderContinuationStartCard(s, sid) && !renderTerminalOriginCard(s, sid) {
										renderNewThreadPrompt(s, sid)
									}
									if latestSnap.isRunning {
										renderRunningIndicator(runningIndicatorKey(sid) + "-row")
									}
								})
								// 总管会话还没开口时，输入框上方给三枚起步胶囊。
								renderStewardStarterCapsules(s)
								ui.Dynamic(func() {
									_ = latestSnapSig.Get()
									renderStewardFocusStrip(s, latestSnap.boardGroups)
								})
							})
					})

					// Docked 停靠模式：有消息时时间线占满高度，底部卡片与输入框悬浮于其上。
					ui.Show(isDockedSig, func() {
						s.setChatBottomDockMetrics(0, ui.Rect{}, ui.Rect{}, ui.Rect{})
						timelineEnter := motionTransition(
							ui.Transition{Animation: ui.Animation{Duration: composerHeroExitDuration, Ease: EaseOut}, Colors: true, Opacity: true},
							&ui.Style{Opacity: style.Frac(0)},
							nil,
						)
						timeline := ui.Row().Key("timeline-container").
							Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Align: style.Stretch}.With(timelineEnter))
						timelineEl = timeline

						anchorPadAnim := ui.NewAnimated(0, ui.Smooth)
						var listEl *ui.ListElement[string, string]

						timeline.Children(func() {
							listEl = ui.List(rowIDsSig, func(id string) string { return id }, func(id string, r ui.ListRow) {
								initial, ok := latestSnap.rows[id]
								if !ok {
									return
								}
								rowSig := ui.NewSignalFunc(initial, timelineRowDataEqual)
								rowSigs[id] = rowSig
								rowEls[id] = r.Element()
								ui.OnCleanup(func() {
									delete(rowSigs, id)
									delete(rowEls, id)
								})
								ui.Column().Style(ui.Style{Width: style.Fill}).Children(func() {
									ui.Dynamic(func() {
										d := rowSig.Get()
										renderTimelineItem(s, d.item, d.liveID, d.lastLiveID, d.isLastAssistant, d.hasUsage, d.turnUsage, d.topGap)
									})
									// 锚定期间在末行底部垫出空白，把刚发出的消息顶到视口顶部；不改变 List 视口高度。
									ui.Box().Style(func() ui.Style {
										_ = latestSnapSig.Get()
										if r.Index() != len(rowIDsSig.Get())-1 {
											return ui.Style{}
										}
										extra := s.chatAnchorPadExtra(anchorPadAnim)
										if extra <= 0 {
											return ui.Style{}
										}
										return ui.Style{Height: style.Px(extra), NoShrink: true}
									})
								})
							})
							listEl.FollowEnd().HoldRow(func() (int, float32, bool) {
								s.chatHoldPlace.Store(false)
								first, last := listEl.Visible()
								if first >= last {
									return 0, 0, false
								}
								if first+1 < last {
									return first + 1, 0, true
								}
								return first, 0, true
							})
							listEl.Key("message-list").
								TrackScroll(s.chatScroll).
								Style(func() ui.Style {
									s.track()
									dens := currentDensity(s)
									listPadBottom := dens.PadY + s.chatBottomDockHeight()
									return ui.Style{Grow: 1, MinHeight: style.Px(0), Padding: style.Pad(dens.PadY, 0, listPadBottom, 0)}
								})
							s.chatList.attach(listEl)
							ui.OnCleanup(func() {
								s.chatList.detach(listEl)
							})

							// 虚拟列表按行按需测量：平滑滚动到底过程中把目标续到最新 MaxY；
							// 同时在每次列表状态/滚动/锚定动画变化后推进锚定判定。
							ui.Effect(func() {
								_ = latestSnapSig.Get()
								s.track()
								if s.chatScroll != nil {
									s.chatScroll.Y()
									s.chatScroll.MaxY()
									if s.chatScroll.Scrolling() {
										if reduceMotion() {
											s.chatScroll.ScrollTo(0, math.MaxFloat32)
											s.chatList.ScrollToEnd()
										} else {
											s.chatScroll.ScrollTo(0, math.MaxFloat32, springGentle)
										}
									}
								}
								_ = anchorPadAnim.Settled()

								snap := latestSnap
								var anchorRowTop float32
								if anchorID := s.chatAnchorRowID(); anchorID != "" {
									if el, ok := rowEls[anchorID]; ok && el.Valid() {
										if b := el.Bounds(); b.H > 0 {
											anchorRowTop = b.Y
										}
									}
								}
								padTop := currentDensity(s).PadY
								s.applyChatAnchor(snap.selectedID, snap.timelineItems, anchorGeometry{
									rowTop:       anchorRowTop,
									listTop:      listEl.Bounds().Y,
									padTop:       padTop,
									reduceMotion: reduceMotionPeek(),
								})
							})

							// 时间线迷你地图在容器内绝对定位贴右缘、不占列表宽度
							renderTimelineMinimap(s, func() []minimapEntry {
								_ = latestSnapSig.Get()
								return buildMinimapEntries(latestSnap.timelineItems)
							})
							// 会话内查找条浮在聊天区右上角，横向让出迷你地图的宽度
							renderChatFindBar(s, func() chatFindSnapshot {
								_ = latestSnapSig.Get()
								return chatFindSnapshot{
									threadID: latestSnap.selectedID,
									rev:      latestSnap.rev,
									messages: latestSnap.messages,
									items:    latestSnap.timelineItems,
								}
							})
						})

						// 跳到最新按钮浮在时间线右下，底部留白加上悬浮区高度，始终停在悬浮区上方。
						type jumpToLatestState struct {
							show   bool
							unread int
						}
						jumpState := ui.NewMemo(func() jumpToLatestState {
							_ = latestSnapSig.Get()
							s.track()
							atEnd := s.chatList.AtEnd()
							u := s.observeTimelineUnread(latestSnap.selectedID, latestSnap.messages, atEnd || s.chatAnchorHolding(latestSnap.selectedID))
							return jumpToLatestState{
								show:   shouldShowJumpToLatest(atEnd, -1) || u > 0,
								unread: u,
							}
						})
						ui.Show(func() bool { return jumpState.Get().show }, func() {
							ui.Box().Key("chat-jump-latest-wrap").
								Style(func() ui.Style {
									s.track()
									dockPad := s.chatBottomDockHeight()
									return ui.Style{
										Position: style.Absolute,
										Right:    style.Px(24),
										Bottom:   style.Px(10 + dockPad),
									}.With(motionPopover(motionRiseOffset))
								}).
								Children(func() {
									ui.Dynamic(func() {
										st := jumpState.Get()
										jumpLabel := shortcutTitleWithKey("jump-to-latest", locale.T("cmpChatJumpToLatest"))
										text := locale.T("cmpChatJumpToLatest")
										if st.unread > 0 {
											text = unreadJumpLabel(st.unread)
										}
										Capsule(CapsuleProps{
											Key:         "chat-jump-latest",
											Text:        text,
											Icon:        IconChevronDown(),
											Tone:        ToneNeutral,
											Size:        ControlMD,
											Interactive: true,
											Tooltip:     jumpLabel,
											OnClick:     func() { s.jumpChatToLatest(latestSnap.selectedID) },
										})
									})
								})
						})
					})

					dockMoveStyle := motionTransition(
						ui.Transition{Animation: composerDockTravelAnimation, Pose: true},
						nil,
						nil,
					)
					dock := ui.Column().Key("chat-bottom-dock").
						Style(func() ui.Style {
							docked := isDockedSig.Get()
							if docked {
								return ui.Style{
									Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Bottom: style.Px(0),
								}.With(dockMoveStyle)
							}
							return ui.Style{Position: style.Relative, Width: style.Fill}.With(motionFeedback())
						}).
						PassThrough()
					dockEl = dock
					dock.Children(func() {
						ui.Show(isDockedSig, func() {
							// 审批卡片区域
							renderSwarmQuestionBanner(s)
							renderApproval(s)

							// 长会话压缩建议卡片：输入框上方（压缩卡片优先，避免与转发建议叠在一起）
							ui.Dynamic(func() {
								_ = latestSnapSig.Get()
								if !renderCompactSuggestionCard(s, latestSnap.selectedID) {
									renderForwardSuggestionCard(s, latestSnap.selectedID, latestSnap.isRunning)
								}
							})

							// 总管会话的起步胶囊：用户还没开口时停在输入框上方，发出后条件不再满足自然消失。
							renderStewardStarterCapsules(s)
							ui.Dynamic(func() {
								_ = latestSnapSig.Get()
								renderStewardFocusStrip(s, latestSnap.boardGroups)
							})
						})

						// 底部输入框区域（Hero 与 Docked 共用同一个节点，切换时不丢焦点）
						renderComposer(s)
					})

					ui.Show(isHero, func() {
						ui.Dynamic(func() {
							_ = latestSnapSig.Get()
							renderTerminalSessionsEntry(s, latestSnap.selectedID, latestSnap.isRunning, latestSnap.hasForwardedContext)
						})
						ui.Spacer()
					})

					// 同步悬浮区测量高度：初次布局前 dockBounds.H 为 0，排一帧后重读。
					var dockMeasureCancel func()
					ui.OnCleanup(func() {
						if dockMeasureCancel != nil {
							dockMeasureCancel()
						}
					})
					ui.Effect(func() {
						_ = latestSnapSig.Get()
						s.track()
						if sizeReader != nil {
							sizeReader.Get()
						}
						if !isDockedSig.Get() {
							s.composerView.dockTransitioning = false
							s.setChatBottomDockMetrics(0, ui.Rect{}, ui.Rect{}, ui.Rect{})
							return
						}
						s.composerView.dockTransitioning = dockPromoteSig.Get() || dockEl.Transitioning().Get()
						dockBounds := dockEl.Bounds()
						roundedDockH := float32(math.Round(float64(dockBounds.H)))
						var tlBounds ui.Rect
						if timelineEl.Valid() {
							tlBounds = timelineEl.Bounds()
						}
						if s.setChatBottomDockMetrics(roundedDockH, tlBounds, s.chatList.Bounds(), dockBounds) {
							s.invalidate()
						} else if dockBounds.H == 0 && c != nil {
							if dockMeasureCancel != nil {
								dockMeasureCancel()
							}
							dockMeasureCancel = c.After(0, func() {
								s.invalidate()
							})
						}
					})
				})

				// D-18 骨架：历史加载时显示，数据到达后用 motionFast 淡出。
				// 它是绝对定位的 PassThrough 层，不参与布局，也不改变已有滚动位置。
				renderTimelineSkeletonLayer(s, initSnap.selectedID, len(initSnap.messages) > 0)
				// D-9 拖文件覆盖层：铺在时间线与输入区整块区域上方，不拦截拖放。
				renderComposerDropOverlay(s)
			})
		})
		ui.Show(showBoardSig, func() {
			ui.Dynamic(func() {
				_ = latestSnapSig.Get()
				renderStewardBoard(s, latestSnap.boardGroups)
			})
		})
	})
}

// compactSuggestionIdleInterval 是触发长会话压缩建议的最小空闲时长。
const compactSuggestionIdleInterval = time.Hour

// forwardSuggestionRatio 是“转发到新会话”建议的上下文占用阈值（窗口的 80%）。
// 用浮点常量直接写比例，与 contextUsageFraction 的浮点结果比较。
const forwardSuggestionRatio float64 = 0.8

// shouldOfferForward 判定是否显示“转发到新会话”建议卡片。
// dismissed 表示本会话已忽略；running 表示会话仍在跑；used/limit 为上下文占用与窗口上限
// （limit <= 0 表示窗口未知，此时不提示，避免用错分母）；草稿以“/”开头（命令）时不打扰。
func shouldOfferForward(dismissed, running bool, used, limit int64, draft string) bool {
	if dismissed || running {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(draft), "/") {
		return false
	}
	if limit <= 0 {
		return false
	}
	return contextUsageFraction(used, limit) >= forwardSuggestionRatio
}

// shouldOfferCompact 判定是否显示长会话压缩建议卡片。
// 条件：会话配置开启“恢复旧会话前询问压缩”、本会话未被忽略、
// 当前上下文占用（used）达到 session.CompactSuggestThreshold(limit) 计算的阈值（limit 为窗口上限，<= 0 表示窗口未知）、
// 会话空闲超过 compactSuggestionIdleInterval、当前草稿不是以“/”开头的命令。
// used 只用当前上下文占用，不用累计计费量。
func shouldOfferCompact(session config.SessionConfig, dismissed bool, used, limit int64, idle time.Duration, draft string) bool {
	if !session.AskCompactOnResume() || dismissed {
		return false
	}
	if strings.HasPrefix(strings.TrimSpace(draft), "/") {
		return false
	}
	if used < session.CompactSuggestThreshold(limit) {
		return false
	}
	return idle >= compactSuggestionIdleInterval
}

// compactThread 发送 /compact 命令压缩指定会话的上下文，并记录本会话不再提示。
func (s *chatState) compactThread(threadID string) {
	if s == nil || threadID == "" {
		return
	}
	dismissCompactSuggestion(s, threadID)
	s.setToast(locale.T("cmpChatCompacting"))
	go func() {
		if _, err := s.client.Send(context.Background(), threadID, "/compact"); err != nil {
			s.setToast(locale.T("cmpChatCompactFailed", "err", err.Error()))
		}
	}()
}

// renderCompactSuggestionCard 渲染长会话压缩建议卡片：输入框上方、会话较长且久未活动时出现。
// 返回是否真的渲染了卡片：调用方据此决定要不要再展示“转发到新会话”建议（两张卡片不叠加）。
// 用量只看当前上下文占用，不用全会话累计计费量。
func renderCompactSuggestionCard(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	s.mu.Lock()
	draft := s.draft
	var idle time.Duration
	var currentThread Thread
	var found bool
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			idle = time.Since(s.threads[i].UpdatedAt)
			// 复制一份再解锁使用：s.threads 可能被并发追加扩容，直接持有切片元素地址不安全。
			currentThread, found = s.threads[i], true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return false
	}

	// 按“当前上下文占用 / 模型窗口”判定；currentThreadContextTokens 内部会加锁，
	// 必须在上面解锁之后调用。
	used, limit, _ := currentThreadContextTokens(s, &currentThread)
	if !shouldOfferCompact(s.compactSuggestSession(), compactSuggestionDismissed(s, threadID), used, limit, idle, draft) {
		return false
	}

	ui.Column().Key("chat-compact-offer").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space7), Align: style.Center}.With(motionCollapse())).PassThrough().Children(func() {
		ui.Column().Key("chat-compact-offer-card").
			Style(ui.Style{Align: style.End, Background: ThemeSurface(), BorderWidth: 1, BorderColor: ThemeBorder(), Radius: RadiusXL, Padding: style.Pad(
				Space5), Gap: Space4}).
			Children(func() {
				ui.Text(locale.T("cmpChatCompactPrompt")).
					Style(ui.Style{FontSize: TypeBody, TextColor: ThemeSecondaryText()})

				ui.Row().Key("chat-compact-offer-actions").Style(ui.Style{Gap: Space3}).Children(func() {
					Button(ButtonOpts{
						Text:    locale.T("cmpChatNoThanks"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							dismissCompactSuggestion(s, threadID)
							s.invalidate()
						},
					})
					// 不压缩也可以直接转发到新会话（同样先记下忽略，切回本会话时不再弹压缩卡片）。
					Button(ButtonOpts{
						Text:    locale.T("cmpChatForwardToNew"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							dismissCompactSuggestion(s, threadID)
							s.forwardThread(currentThread.ProjectID, threadID)
						},
					})
					Button(ButtonOpts{
						Text:    locale.T("cmpChatCompact"),
						Variant: ButtonPrimary,
						Size:    ControlMD,
						OnClick: func() {
							s.compactThread(threadID)
						},
					})
				})
			})
	})
	return true
}

// renderForwardSuggestionCard 渲染“转发到新会话”建议卡片：上下文占用达到模型窗口的 80% 时
// 出现在输入框上方。只拿到真实上下文窗口才提示，会话仍在跑或草稿是命令时不打扰。
func renderForwardSuggestionCard(s *chatState, threadID string, running bool) {
	if s == nil || threadID == "" {
		return
	}
	s.mu.Lock()
	draft := s.draft
	var currentThread Thread
	var found bool
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			// 复制一份再解锁使用：s.threads 可能被并发追加扩容，直接持有切片元素地址不安全。
			currentThread, found = s.threads[i], true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return
	}

	// currentThreadContextTokens 内部会加锁，必须在上面解锁之后调用。
	// 拿不到真实窗口上限时不显示：这里不退回累计用量，否则分母失真。
	used, limit, ok := currentThreadContextTokens(s, &currentThread)
	if !ok {
		return
	}
	if !shouldOfferForward(forwardSuggestionDismissed(s, threadID), running, used, limit, draft) {
		return
	}

	ui.Column().Key("chat-forward-offer").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space7), Align: style.Center}).PassThrough().Children(func() {
		ui.Column().Key("chat-forward-offer-card").
			Style(ui.Style{Align: style.End, Background: ThemeSurface(), BorderWidth: 1, BorderColor: ThemeBorder(), Radius: RadiusXL, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				ui.Text(locale.T("cmpChatContextUsedForward", "pct", int(math.Round(contextUsagePercent(used, limit))))).
					Style(ui.Style{FontSize: TypeBody, TextColor: ThemeSecondaryText()})

				ui.Row().Key("chat-forward-offer-actions").Style(ui.Style{Gap: Space3}).Children(func() {
					Button(ButtonOpts{
						Key:     "chat-forward-offer-dismiss-btn",
						Text:    locale.T("cmpChatNoThanks"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							dismissForwardSuggestion(s, threadID)
							s.invalidate()
						},
					})
					Button(ButtonOpts{
						Key:     "chat-forward-offer-accept-btn",
						Text:    locale.T("cmpChatForwardToNew"),
						Variant: ButtonPrimary,
						Size:    ControlMD,
						OnClick: func() {
							// 先记下忽略：转发后新会话被选中，切回原会话时不该再弹这张卡片。
							dismissForwardSuggestion(s, threadID)
							s.forwardThread(currentThread.ProjectID, threadID)
						},
					})
				})
			})
	})
}

// currentThreadProject 返回指定会话所属项目的名称与 ID。
func currentThreadProject(s *chatState, threadID string) (name, id string) {
	if s == nil {
		return "", ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			id = th.ProjectID
			break
		}
	}
	for _, p := range s.projects {
		if p.ID == id {
			name = p.Name
			break
		}
	}
	return name, id
}

// switchEmptyThreadProject 在新会话空态切换到指定项目：
// 优先切到该项目最近的会话，项目下还没有会话时在该项目中新建一个。
func switchEmptyThreadProject(s *chatState, projectID string) {
	if s == nil || projectID == "" {
		return
	}
	if us := getChatUIState(s); us != nil {
		us.projectPopoverOpen = false
	}
	s.mu.Lock()
	var target string
	target = firstVisibleThreadID(s.threadsByProj[projectID])
	s.mu.Unlock()
	if target != "" {
		s.selectThread(target)
		return
	}
	s.createThread(projectID)
}

var (
	appIconOnce sync.Once
	appIconBmp  *ui.Bitmap
)

func appIconBitmap() *ui.Bitmap {
	appIconOnce.Do(func() {
		if len(assets.IconPNG) == 0 {
			return
		}
		img, _, err := image.Decode(bytes.NewReader(assets.IconPNG))
		if err != nil {
			return
		}
		appIconBmp = ui.NewBitmap(img)
	})
	return appIconBmp
}

// renderNewThreadPrompt 渲染新会话空态引导屏：
// 应用图标、大标语“在 {项目名} 中构建什么？”，项目名带下划线、悬停变色，点击弹出项目切换浮层。
// 总管会话不走项目那套说法：它不能切项目，标题换成名字，副标题说清它能做什么。
func renderNewThreadPrompt(s *chatState, selectedID string) {
	c := ui.Current()
	if stewardSelected(s, selectedID) {
		renderStewardEmptyPrompt(s)
		return
	}
	projectName, projectID := currentThreadProject(s, selectedID)

	ui.Column().Key("chat-new-thread-prompt").
		Style(ui.Style{Align: style.Center, Margin: style.Pad(0, 0, 22, 0)}).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(ui.Style{Width: 72, Height: 72})
			} else {
				ui.Icon(IconBoxes()).
					Style(ui.Style{Width: 72, Height: 72, TextColor: ThemeSecondaryText().Alpha(0.55)})
			}

			ui.Row().Key("chat-new-thread-question").
				Style(ui.Style{Align: style.Center, Margin: style.Pad(20, 0, 0, 0)}).
				Children(func() {
					if projectName == "" {
						ui.Text(locale.T("cmpChatWhatToBuild")).
							Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1})
						return
					}

					ui.Text(locale.T("cmpChatBuildInPrefix")).
						Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1})

					us := getChatUIState(s)
					projectOpen := ui.NewSignal(us.projectPopoverOpen)
					ui.Watch(projectOpen.Get, func(on, _ bool) {
						us.projectPopoverOpen = on
					})
					ui.WatchFunc(func() bool {
						s.track()
						return us.projectPopoverOpen
					}, func(on, _ bool) {
						if on != projectOpen.Peek() {
							projectOpen.Set(on)
						}
					}, nil)

					triggerHovered := ui.NewSignal(false)
					trigger := ui.ButtonBase().Key("chat-new-thread-project-btn").
						Label(locale.T("cmpChatSwitchProject")).
						Style(func() ui.Style {
							pressed := motionPressScale(true)
							return ui.Style{
								Padding: style.Pad(0),
								Pressed: &pressed,
							}.With(motionPressScale(false))
						}).
						OnHover(func(in bool) { triggerHovered.Set(in) }).
						OnClick(func() {
							on := togglePopoverOpen(projectOpen)
							us.projectPopoverOpen = on
							if on {
								us.projectPopoverList.reset()
							}
							s.invalidate()
						})
					trigger.Children(func() {
						ui.Text(projectName).
							Style(func() ui.Style {
								nameColor := ThemeSecondaryText()
								if triggerHovered.Get() {
									nameColor = ThemeAccent()
								}
								return ui.Style{FontSize: chatHeroFontSize, TextColor: nameColor, Underline: true, MaxLines: 1}
							})
					})
					background := ThemeSurfacePopover()
					native := flyoutHostWindow(c) != nil
					appFlyoutPopover("chat-new-thread-project-popover", trigger, projectOpen, func() {
						us.projectPopoverOpen = false
					}, appFlyoutProps{Width: 320, Background: &background}, func() {
						renderProjectChoicesPopover(s, projectID, native, c, projectOpen)
					})

					ui.Text(locale.T("cmpChatBuildInSuffix")).
						Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1})
				})
		})
}

// renderStewardEmptyPrompt 是空的总管会话的引导屏：「{名字}在这儿」加一行能力说明，
// 下面接 renderStewardStarterCapsules 的起步胶囊。
func renderStewardEmptyPrompt(s *chatState) {
	nickname, _ := s.stewardIdentity()

	ui.Column().Key("chat-steward-empty-prompt").
		Style(ui.Style{Align: style.Center, Margin: style.Pad(0, 0, 22, 0)}).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(ui.Style{Width: 72, Height: 72})
			} else {
				ui.Icon(IconBoxes()).
					Style(ui.Style{Width: 72, Height: 72, TextColor: ThemeSecondaryText().Alpha(0.55)})
			}

			ui.Text(locale.T("cmpChatStewardHere", "name", stewardName(nickname))).
				Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1, Margin: style.Pad(20, 0, 0, 0)})

			ui.Text(locale.T("cmpChatStewardCapabilities")).
				Style(ui.Style{FontSize: TypeProse, TextColor: ThemeSecondaryText(), MaxWidth: 420, Margin: style.Pad(8, 0, 0, 0)})
		})
}

// renderProjectChoicesPopover 渲染空态项目切换浮层：项目列表、添加项目与从 GitHub 克隆入口。
func renderProjectChoicesPopover(s *chatState, currentProjectID string, native bool, host *ui.Context, open *ui.Signal[bool]) {
	s.mu.Lock()
	projects := make([]Project, len(s.projects))
	copy(projects, s.projects)
	s.mu.Unlock()
	// 总管主目录与内置对话项目不在切换项目浮层里露出；只过滤局部副本。
	projects = withoutProjects(projects, s.stewardProjectID(), s.chatsProjectID())

	items := make([]searchListItem, 0, len(projects))
	for _, p := range projects {
		items = append(items, searchListItem{
			ID:      p.ID,
			Title:   p.Name,
			Checked: p.ID == currentProjectID,
		})
	}
	us := getChatUIState(s)
	var listState *searchListState
	if us != nil {
		listState = &us.projectPopoverList
	}

	card := ui.Column().Key("chat-new-thread-project-menu")
	if !native {
		card = popoverCard(card)
	}
	card.
		Style(ui.Style{Width: 320, Padding: style.Pad(Space2), Gap: Space1}).
		Children(func() {
			searchList(searchListProps{
				Key:         "chat-new-thread-project",
				Label:       locale.T("cmpChatSearchProjects"),
				Placeholder: locale.T("cmpChatSelectProjectPlaceholder"),
				Empty:       locale.T("cmpChatNoMatchingProjects"),
				Items:       items,
				State:       listState,
				OnSelect: func(id string) {
					closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
					if open != nil {
						open.Set(false)
					}
					switchEmptyThreadProject(s, id)
					s.invalidate()
				},
				OnDismiss: func() {
					closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
					if open != nil {
						open.Set(false)
					}
					if us != nil {
						us.projectPopoverOpen = false
					}
					s.invalidate()
				},
			})

			ui.Box().Key("chat-new-thread-project-divider").
				Style(ui.Style{Height: style.Px(DividerWidth), Width: style.Fill, Background: ThemeBorder(), Margin: style.Pad(4, 4)})

			menuRow(menuRowProps{
				Key:   "chat-new-thread-add-project-btn",
				Label: locale.T("cmpChatAddProjectEllipsis"),
				Icon:  IconPlus(),
				Title: locale.T("cmpChatAddProjectEllipsis"),
				OnClick: func() {
					closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
					if open != nil {
						open.Set(false)
					}
					if us := getChatUIState(s); us != nil {
						us.projectPopoverOpen = false
					}
					s.promptAddProject()
					s.invalidate()
				},
			})

			cloneBtn := ui.ButtonBase().Key("chat-new-thread-clone-github-btn").
				Label(locale.T("cmpChatCloneGitHub")).
				Style(func() ui.Style {
					pressed := motionPressScale(true)
					return ui.Style{
						Padding: style.Pad(Space2, Space3), Radius: RadiusSM, Width: style.Fill,
						Hover:   &ui.Style{Background: ThemeHover()},
						Pressed: &pressed,
					}.With(motionPressScale(false))
				})
			cloneBtn.OnClick(func() {
				closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
				if open != nil {
					open.Set(false)
				}
				if us := getChatUIState(s); us != nil {
					us.projectPopoverOpen = false
				}
				openGitHubClonePanel(s)
				s.invalidate()
			})
			cloneBtn.Children(func() {
				ui.Row().Key("chat-new-thread-clone-github-row").
					Style(ui.Style{Gap: Space3, Align: style.Center}).
					Children(func() {
						ui.Icon(IconGitFork()).Style(ui.Style{Width: 14, Height: 14, TextColor: ThemeSecondaryText()})
						ui.Text(locale.T("cmpChatCloneGitHub")).
							Style(ui.Style{FontSize: TypeBody, TextColor: ThemePrimaryText(), MaxLines: 1})
					})
			})
		})
}

// toolSummary 生成工具消息的单行摘要。
func toolSummary(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return locale.T("cmpChatToolCall")
	}
	if idx := strings.IndexByte(text, '\n'); idx != -1 {
		text = text[:idx]
	}
	runes := []rune(text)
	if len(runes) > 60 {
		return string(runes[:60]) + "..."
	}
	return text
}

// jumpToAdjacentUserMessage 根据视口顶部可见项定位上一个或下一个用户消息所在的 item，并用 ScrollTo 定位。
// direction < 0 为跳到上一个用户消息，direction > 0 为跳到下一个用户消息。
// 定位走 scrollToTimelineRow：目标被收进回合折叠项或工具组时先展开再滚动，
// 折叠后按 items[i].msg.ID 直接比较会漏掉那些落在组内或折叠区内的消息。
func jumpToAdjacentUserMessage(s *chatState, items []timelineItem, direction int) {
	if s == nil || len(items) == 0 {
		return
	}
	first, _ := s.chatList.Visible()
	if direction < 0 {
		for i := first - 1; i >= 0; i-- {
			if i < len(items) && items[i].kind == timelineItemSingle && items[i].msg.Role == "user" {
				scrollToTimelineRow(s, items, i)
				return
			}
		}
	} else if direction > 0 {
		for i := first + 1; i < len(items); i++ {
			if items[i].kind == timelineItemSingle && items[i].msg.Role == "user" {
				scrollToTimelineRow(s, items, i)
				return
			}
		}
	}
}

// ensureChatMarkdown 按外观设置初始化或更新会话 Markdown 渲染配置；主会话与浮动面板里嵌入的会话共用。
func ensureChatMarkdown(s *chatState) {
	// Markdown 视觉配置（保持实例稳定避免每帧 clear 段落缓存）
	var appCfg config.AppearanceConfig
	if st := getChatSettings(s); st != nil {
		appCfg = st.cfg.Appearance
	}
	wantedCodeFont := codeFontFamily(appCfg)
	wantedCodeSize := codeFontSize() / 13.0 // 13 为基础字号，CodeSize 为 em 单位
	// 助手正文的字号跟随「文字大小」；标题与代码块按 em 相对字号，自然一起缩放。
	wantedTextSize := scaledFont(13)

	if markdownThemeChanged(s.mdOpts.Theme) {
		mdTheme := buildMarkdownTheme(wantedTextSize, wantedCodeFont, wantedCodeSize)
		s.mdOpts.Theme = mdTheme
		s.mdStaticOpts.Theme = mdTheme
	} else {
		if s.mdOpts.Theme.CodeFont != wantedCodeFont || s.mdOpts.Theme.CodeSize != wantedCodeSize || s.mdOpts.Theme.FontSize != wantedTextSize {
			s.mdOpts.Theme.CodeFont = wantedCodeFont
			s.mdOpts.Theme.CodeSize = wantedCodeSize
			s.mdStaticOpts.Theme.CodeFont = wantedCodeFont
			s.mdStaticOpts.Theme.CodeSize = wantedCodeSize
			s.mdOpts.Theme.FontSize = wantedTextSize
			s.mdStaticOpts.Theme.FontSize = wantedTextSize
		}
	}

	if reduceMotion() {
		if s.mdOpts.Reveal == nil || s.mdOpts.Reveal.Unit != markdown.AtOnce {
			s.mdOpts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
		}
	} else if s.mdOpts.Reveal == nil || s.mdOpts.Reveal.Unit != markdown.ByCharacter {
		s.mdOpts.Reveal = &markdown.Reveal{Unit: markdown.ByCharacter, CatchUp: 250 * time.Millisecond}
	}
	if s.mdStaticOpts.Reveal == nil {
		s.mdStaticOpts.Reveal = &markdown.Reveal{Unit: markdown.AtOnce, Fade: -1}
	}
	secondary := ThemeSecondaryText()
	setMarkdownMissingLinkColor(&s.mdOpts, secondary)
	setMarkdownMissingLinkColor(&s.mdStaticOpts, secondary)
}

func markdownThemeChanged(theme *markdown.Theme) bool {
	if theme == nil || theme.Text != ThemePrimaryText() || theme.Link != ThemeCodeLink() ||
		theme.CodeBlockBackground != ThemeSurface() || theme.CodeBlockBorder != ThemeBorder() || theme.Muted != ThemeCodeMuted() ||
		theme.Code != ThemeCodeText() || theme.CodeBackground != ThemeCodeBackground() || theme.Strong != ThemeCodeStrong() ||
		theme.Rule != ThemeBorder() || theme.TableBorder != ThemeBorder() || theme.TableHeader != ThemeTableHeader() ||
		theme.QuoteBar != ThemeQuoteBar() || theme.QuoteText != ThemeQuoteText() {
		return true
	}
	// 代码块语法色与主题同源；比较源调色板色而不是 *editor.Theme，
	// 既避免每帧深比较，也不会被主题过渡的中间色误判。
	if cc := theme.CodeColors; cc == nil || cc.Text != ThemeCodeText() ||
		cc.Tokens[editor.TokenKeyword].Color != paletteOf().Accent ||
		cc.Tokens[editor.TokenString].Color != paletteOf().Success ||
		cc.Tokens[editor.TokenType].Color != paletteOf().Plan ||
		cc.Tokens[editor.TokenComment].Color != paletteOf().TextSecondary {
		return true
	}
	heading := ThemeCodeHeading()
	for i := range theme.Headings {
		if theme.Headings[i].Color != heading {
			return true
		}
	}
	return false
}

func newCodeMarkdownColors() *markdown.CodeColors {
	ed := newCodeEditorTheme()
	cc := &markdown.CodeColors{Text: ed.Text}
	for i := range cc.Tokens {
		cc.Tokens[i] = markdown.TokenStyle{
			Color:  ed.Tokens[i].Color,
			Italic: ed.Tokens[i].Italic,
			Bold:   ed.Tokens[i].Bold,
		}
	}
	return cc
}

func buildMarkdownTheme(textSize float32, codeFont string, codeSize float32) *markdown.Theme {
	c := ui.Current()
	mdTheme := markdown.DefaultTheme(c.Theme())
	mdTheme.FontSize = textSize
	mdTheme.LineHeight = 1.45
	mdTheme.Text = ThemePrimaryText()
	mdTheme.Code = ThemeCodeText()
	mdTheme.CodeBackground = ThemeCodeBackground()
	mdTheme.Muted = ThemeCodeMuted()
	mdTheme.Link = ThemeCodeLink()
	mdTheme.Strong = ThemeCodeStrong()
	mdTheme.CodeFont = codeFont
	mdTheme.CodeSize = codeSize
	mdTheme.CodeBlockRadius = 12
	mdTheme.CodeBlockBackground = ThemeSurface()
	mdTheme.CodeBlockBorder = ThemeBorder()
	mdTheme.CodeColors = newCodeMarkdownColors()
	mdTheme.QuoteBarWidth = 3
	mdTheme.QuoteBar = ThemeQuoteBar()
	mdTheme.QuoteText = ThemeQuoteText()
	// 表头底色走专用槽；分隔线与表格网格跟随 border，border 恒为界面默认色。
	mdTheme.Rule = ThemeBorder()
	mdTheme.TableBorder = ThemeBorder()
	mdTheme.TableHeader = ThemeTableHeader()
	headingColor := ThemeCodeHeading()
	mdTheme.Headings = [6]markdown.HeadingStyle{
		{Size: 1.30, Weight: 600, Top: 0.46, Bottom: 0.30, Color: headingColor}, // H1 17pt
		{Size: 1.15, Weight: 600, Top: 0.46, Bottom: 0.30, Color: headingColor}, // H2 15pt
		{Size: 1.00, Weight: 600, Top: 0.20, Bottom: 0.20, Color: headingColor}, // H3 13pt
		{Size: 0.85, Weight: 600, Top: 0.15, Bottom: 0.15, Color: headingColor}, // H4 11pt
		{Size: 0.85, Weight: 600, Top: 0.15, Bottom: 0.15, Color: headingColor}, // H5 11pt
		{Size: 0.85, Weight: 600, Top: 0.15, Bottom: 0.15, Color: headingColor}, // H6 11pt
	}
	return mdTheme
}

func (s *chatState) chatBottomDockHeight() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	h := s.chatBottomDockH
	s.mu.Unlock()
	return h
}

func (s *chatState) chatTimelineHeight() float32 {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	h := s.chatTimelineBounds.H
	s.mu.Unlock()
	return h
}

func (s *chatState) setChatBottomDockMetrics(dockH float32, timelineBounds, listBounds, dockBounds ui.Rect) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	changed := s.chatBottomDockH != dockH
	s.chatBottomDockH = dockH
	s.chatTimelineBounds = timelineBounds
	s.chatListBounds = listBounds
	s.chatBottomDockBounds = dockBounds
	s.mu.Unlock()
	return changed
}
