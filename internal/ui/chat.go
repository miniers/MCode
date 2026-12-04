package mcodeui

import (
	"bytes"
	"context"
	"image"
	"math"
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

// renderChat 渲染右侧主会话区。
// 标题栏左边距按本帧的侧边栏显示进度插值。
func renderChat(s *chatState) {
	c := ui.Current()
	renderBackupStartupResult(s)
	// 先记录本帧聊天区可用宽度：按比例档的内容宽度要靠它换算（侧边栏与右侧分栏都要扣掉）。
	updateChatPaneWidth(s)

	// 撤销轮次预览弹窗（撤销入口）
	renderRevertDialog(s)

	// 「显示完整输出」弹窗挂在会话根上：时间线行在虚拟列表内部，放在行里不会成为根级弹窗。
	renderToolOutputDialog(s)

	// 终端会话全部列表弹窗挂在会话根上。
	renderTerminalSessionsModal(s)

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
	if s.scrollToEnd && len(s.messages) > 0 {
		s.scrollToEnd = false
		// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
		s.chatScroll = ui.ScrollState{}
		s.chatListState.FollowEnd = true
		s.chatListState.ScrollToEnd()
	}
	if holdAnchor {
		// 锚定期间默认不跟随到底：刚发出的消息要停在视口顶部，回复在下方流入时视口不动。
		// 底部垫高动画推进的那几帧会由 applyChatAnchor（列表构建之后、布局之前）重新打开
		// FollowEnd，靠 follow-end 排版把锚点行一路顶上来。
		s.scrollToEnd = false
		s.chatListState.FollowEnd = false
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

	// 会话仍在运行且末尾仍是活动段时，末尾活动组就是“进行中”的组：构建时默认展开它，
	// 回合结束后不再传入，组回到默认折叠。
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

	// 没有选中会话时显示空状态。
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if selectedID == "" {
		s.mu.Lock()
		hasProjects := len(s.projects) > 0
		s.mu.Unlock()
		ui.Column().Key("chat-empty").Style(ui.Style{Grow: 1, Height: style.Fill, Justify: style.Center, Align: style.Center}).Children(func() {
			if !hasProjects {
				fs := getSidebarFooterState(s)
				btn := Button(ButtonOpts{Key: "chat-add-project", Text: locale.T("cmpChatAddProject"), Variant: ButtonPrimary, OnClick: func() { togglePopoverOpen(&fs.chatAddProjectOpen); s.invalidate() }})
				// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
				appPopover(btn, &fs.chatAddProjectOpen, func() { fs.chatAddProjectOpen = false }, func() { renderAddProjectPopover(s) })
			} else {
				ui.Text(locale.T("cmpChatSelectOrNew")).Style(ui.Style{TextColor: ThemeSecondaryText(), FontSize: TypePageTitle})
				Button(ButtonOpts{Key: "chat-onboarding", Text: locale.T("cmpChatOnboarding"), Variant: ButtonSecondary, OnClick: func() { openOnboarding(s) }})
			}
		})
		return
	}

	boardGroups := s.stewardBoardGroupsCached()
	showBoard := stewardSelected(s, selectedID) && stewardBoardWide(chatAreaWidth(s)) && stewardBoardCount(boardGroups) > 0
	if showBoard {
		setChatPaneWidth(s, chatAreaWidth(s)-stewardBoardWidth)
	}
	ui.Row().Key("steward-chat-layout").Style(ui.Style{Grow: 1, Height: style.Fill}).Children(func() {
		ui.Column().Key("chat-main").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill}).Children(func() {
			// 子代理面板停靠在聊天列两侧：先算出它们让出的宽度，再渲染面板（先于头部构建，避免浮窗覆盖标题栏下拉菜单）
			swarmReserve := swarmFloatReserve(s)
			renderSwarmBeeFloats(s)

			// 会话头部：显示会话标题与项目动作
			renderChatHeader(s, selectedID, curUsage, sidebarVisibleProgress(s))
			renderStewardTaskBand(s, selectedID)

			// 计算当前会话的运行中状态与正在输出的消息 ID（决定时间线的“回复中”指示与流式光标）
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

			// 聚合并组织时间线渲染项（连续工具调用合并为汇总组，并插入已裁决的计划历史态）；
			// 拼装结果按会话/消息版本/展开状态/计划指纹缓存，静止时直接复用上一帧的那份。
			timelineItems := s.assembledTimelineItemsWithQuestions(curResolvedPlans, curAnsweredQuestions)
			// 用 slices.Clip 封住容量而非整片克隆，后续 append 会另辟新切片而不写坏缓存数组。
			timelineItems = attachPendingPlanItems(slices.Clip(timelineItems), curApprovals, selectedID)
			// 回合已结束但仍有后台任务在跑时，在最后一条回复下方贴一条等待条：会话不是在空闲，
			// 而是在等这些任务。放在会话总用量之前，让它紧贴最后一条回复。
			if waitData := backgroundTasksFor(s, selectedID); shouldShowBackgroundWait(isRunning, waitData) {
				timelineItems = append(timelineItems, backgroundWaitItem(selectedID))
			}
			// 会话总用量固定放在时间线底部；即使“回复中”指示出现，它仍在指示之上。
			if curUsage.Total.Input+curUsage.Total.Output > 0 {
				timelineItems = append(timelineItems, sessionUsageItem(selectedID))
			}
			// 会话运行期间末尾常驻一条“回复中”指示，直到后端报告 turn 结束或出错；整轮不随流式输出增删，避免时间线高度来回跳。
			if isRunning {
				timelineItems = append(timelineItems, runningIndicatorItem(selectedID))
			}
			// 回合进行中每一步（每次模型调用）结束都会先写一次该回合用量：只看用量有值会在步骤之间的间隙
			// 提前冒出「已完成」，所以会话仍在跑时压掉进行中那一轮的完成块，之前的历史回合不受影响。
			turnRunning, latestTurn := s.runningTurn(selectedID)

			// 回合跳转快捷键：跳到上一个或下一个用户消息所在的 item。
			// ⌥⌘↑ 和 ⌥⌘↓ 已被 shortcuts.go 中的 previous-thread / next-thread 占用；
			// 依要求改用未被占用的快捷键 ⌃⌥↑ / ⌃⌥↓ (ui.Ctrl|ui.Alt 加 ui.KeyUp / ui.KeyDown)。
			// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
			// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
			if c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyUp) {
				jumpToAdjacentUserMessage(s, timelineItems, -1)
			} else if c.Shortcut(ui.Ctrl|ui.Alt, ui.KeyDown) {
				jumpToAdjacentUserMessage(s, timelineItems, 1)
			}

			// 会话内查找（默认 ⌘F）：按有效绑定检测，改键后同样生效。
			// 终端、网页预览或文件预览聚焦时优先打开对应的搜索条；其余场景打开会话内查找。
			// 注册表里该条目不进每帧注册集合，与 ⌘K、⌘B 的做法一致，避免被 dispatchActiveShortcut 抢占。
			if mods, key, ok := shortcutBindingFor("find-in-thread"); ok && c.Shortcut(mods, key) {
				if !openTerminalSearchIfFocused(s) && !openPreviewFindIfFocused(s) && !openFileManagerFindIfFocused(s) && !openArtifactsSearchIfFocused(s) {
					s.openChatFind()
				}
			}

			ensureChatMarkdown(s)

			// 消息列表（虚拟滚动，稳定 Key；FollowEnd 在 newChatState 中设置一次，
			// KeepOffset 为 false 使 anchorKey 锚定条目，FollowAnimation 与 MoveAnimation 均为 nil 避免位移动画）
			s.chatListState.Key = func(i int) any {
				if i >= 0 && i < len(timelineItems) {
					return timelineItems[i].id
				}
				return i
			}
			// 贴底跟随时追加行会让整屏旧行一起上滑，因此禁用 MoveAnimation；
			// 显式置 nil 以免与 swarm_bee_floats.go 共用 s.chatListState 切换时残留旧值。
			s.chatListState.MoveAnimation = nil

			// 每个回合最后一条助手消息（按 messagesRev 缓存，长会话不再逐帧重建）
			lastAssistantPerTurn := s.lastAssistantPerTurn()

			// 消息列表的间距与上下留白跟界面密度走：紧凑档一起收窄。
			dens := currentDensity(s)
			listGap := dens.Gap
			listPadY := dens.PadY

			// 消息列表与输入框布局（两侧为停靠的子代理面板让出宽度，聊天内容在剩余空间里居中）
			chatBody := ui.Column().Key("chat-body-container").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
			// TODO(mygo 1.0): FileDragOver() is gone: use .OnFileDragOver(func(over bool) { … })
			setComposerFileDragOver(s, chatBody.FileDragOver())
			if composerInspectorDrop(s, chatBody) {
				setComposerFileDragOver(s, true)
			}
			// TODO(mygo 1.0): DroppedFiles() is gone: use .OnFileDrop(func(files []string) { … })
			if dropped := chatBody.DroppedFiles(); len(dropped) > 0 {
				s.addAttachmentFiles(dropped)
			}
			// 让位宽度变化是整列位移，用略长于浮窗退场的时长，浮窗淡完后时间线再落定。
			// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .AnimateWith is not in 1.0: see docs/ui/migration.md
			chatBody.Padding(0,
				chatBody.AnimateWith("swarm-reserve-trailing", swarmReserve.trailing, animateDuration(DurSheet), motionEaseStandard),
				0,
				chatBody.AnimateWith("swarm-reserve-leading", swarmReserve.leading, animateDuration(DurSheet), motionEaseStandard))
			chatBody.Children(func() {
				// chatStage 位于 chatBody 的水平让位内边距之内：Inside 的绝对定位（底部悬浮区与渐变遮罩）
				// 相对 chatStage 排版，才会跟着 swarmReserve 的左右让位一起收窄或移动。
				chatStage := ui.Column().Key("chat-stage").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
				chatStage.Children(func() {
					// Hero 判定与输入框停靠共用 composerThreadEmpty：两处口径一致，
					// 才不会出现「输入框已停靠到底部、引导屏还占着中间」的错位。
					hasForwardedContext := s.hasForwardedContextBody(selectedID)
					hero := composerThreadEmpty(len(messages), len(curResolvedPlans), len(curAnsweredQuestions)) && !hasForwardedContext
					// dockDec 是输入框本帧的布局结论；切换帧（首条消息刚发出）时才播位移与淡入。
					dockDec := s.composerDockDecisionFor(hero, selectedID)
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if !dockDec.Docked {
						s.setChatBottomDockMetrics(0, ui.Rect{}, ui.Rect{}, ui.Rect{})
						// Hero 模式：当前会话无内容时输入框垂直居中，上方展示空态引导屏。
						renderSwarmQuestionBanner(s)
						renderApproval(s)
						// 上下两个弹性占位把「引导块 + 输入框 + chat-bottom-dock」夹在中间：居中位置与改动前一致，
						// 而且 chat-bottom-dock 与输入框的父级关系在 Hero/Docked 两态下不变，
						// mygo 的同父 FLIP 才能把同一个底部容器从中间插值到底部。
						ui.Spacer()
						heroCol := ui.Column().Key("chat-hero-container").Style(ui.Style{Width: style.Fill, Align: style.Center})
						// 引导块淡出：消失时播放（切到有消息的会话也会淡出，约 220ms）。
						// 过渡常驻注册、只在真正消失时播；输入框不放进来，否则会多出一份淡出的幽灵副本。
						// 必须显式写 Colors: true：mygo 的 ElementTransition 在 Position/Size/Colors
						// 全不设时等于三项都动画，引导块就会跟着布局变化做位置插值——审批卡长高把它挤走后，
						// 它会在旧位置停留，直到过渡停止那一帧才瞬移到位，中途盖住「提交」按钮并截走点击。
						// 只开 Colors 后只剩颜色通道与 Exit 淡出（Exit 走独立的 animateExits，不受这三项影响），
						// 不做位置和尺寸动画，布局一变就直接落在新位置。
						// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
						// TODO(mygo 1.0): ui.Motion is not in 1.0: see docs/ui/migration.md
						heroCol.Transition(motionTransition(ui.ElementTransition{
							Duration: composerHeroExitDuration,
							Colors:   true,
							Exit:     &ui.Motion{Opacity: 0},
						}))
						heroCol.Children(func() {
							// 转发/分叉出来的新会话还没有消息：改为展示来源引导卡片，不再显示通用的新会话引导。
							if !renderContinuationStartCard(s, selectedID) && !renderTerminalOriginCard(s, selectedID) {
								renderNewThreadPrompt(s, selectedID)
							}
							// 新会话首轮：后端还没推回用户消息时（messages 仍为空）也要能看到“回复中”，
							// 否则发送后引导屏毫无变化，看起来像没有反应。
							if isRunning {
								renderRunningIndicator(runningIndicatorKey(selectedID) + "-row")
							}
							// 总管会话还没开口时，输入框上方给三枚起步胶囊。
							renderStewardStarterCapsules(s)
							renderStewardFocusStrip(s, boardGroups)
						})
						dock := ui.Column().Key("chat-bottom-dock").Style(ui.Style{Width: style.Fill}).PassThrough()
						// Hero 帧只跟颜色通道（不碰位置/尺寸），让引擎记录居中坐标，供 Hero→Docked 同父 FLIP 起跳。
						dock.Transition(motionFeedback())
						s.composerView.dockTransitioning = false
						dock.Children(func() {
							renderComposer(s)
						})
						renderTerminalSessionsEntry(s, selectedID, isRunning, hasForwardedContext)
						ui.Spacer()
					} else {
						// Docked 停靠模式：有消息时时间线占满高度，底部卡片与输入框悬浮于其上。
						dockBottomPad := s.chatBottomDockHeight()
						// 锚点行在条目里的下标：列表构建时靠它接住锚点行元素，读上一帧的位置。
						anchorRow := -1
						if anchorID := s.chatAnchorRowID(); anchorID != "" {
							anchorRow = anchorRowIndex(timelineItems, anchorID)
						}
						// 锚点行与列表的上一帧窗口坐标，列表构建时再填（Bounds 只能读上一帧的值）。
						var anchorRowTop float32
						var listEl ui.Element
						timeline := ui.Row().Key("timeline-container").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Align: style.Stretch})
						// 时间线淡入：切换帧（dockDec.Promote）注册，之后只要过渡还在跑就继续注册——
						// 过渡只在这一帧注册、下一帧就停，淡入会被掐断，所以要跟到 Transitioning() 为假为止。
						// 切会话、打开已有消息的会话时时间线本来就在且没有过渡在跑，不会重播淡入。
						// Colors: true 让时间线只跟颜色通道，后续布局变化不做位置动画。
						if dockDec.Promote || timeline.Transitioning() {
							timeline.Transition(motionTransition(ui.ElementTransition{
								Duration: composerHeroExitDuration,
								Colors:   true,
								Enter:    &ui.Motion{Opacity: 0},
							}))
						}
						timeline.Children(func() {
							// 底部留白 = 常规内边距 + 悬浮区高度（保证滚到末尾时最后一行停在悬浮区上方） + 发送后锚定垫高。
							listPadBottom := listPadY + dockBottomPad + s.chatAnchorPadExtra(chatBody)
							// 虚拟列表按行按需测量：滑到底的过程中未渲染过的行会撑大 MaxY，
							// 每帧把目标续到最新 MaxY，避免停在首帧估算的底部位置。
							if s.chatScroll.Scrolling() {
								if reduceMotion() {
									s.chatScroll = ui.ScrollState{}
									s.chatListState.ScrollToEnd()
								} else {
									s.chatScroll.ScrollTo(0, math.MaxFloat32, springGentle)
								}
							}
							// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep s.chatListState in a *ui.Signal and pass it
							listEl = ui.List(&s.chatListState, len(timelineItems), func(i int) {
								item := timelineItems[i]
								isLastAssistant := itemHoldsTurnEnd(item, lastAssistantPerTurn) &&
									!turnRunSuppressesEnd(turnRunning, latestTurn, item.turnIndex)
								turnUsage, hasUsage := curUsage.Turns[item.turnIndex]

								// 工具组内的节拍由 timelineItemTopGap 自己决定间距，列表不设 Gap
								el := renderTimelineItem(s, item, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, timelineItemTopGap(timelineItems, i, listGap))
								if i == anchorRow {
									// 锚点行已排过版（高度非 0）才记位置：没渲染的行留 0，交给“等几何量”分支。
									if b := el.Bounds(); b.H > 0 {
										anchorRowTop = b.Y
									}
								}
							}).Key("message-list").
								TrackScroll(&s.chatScroll).Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Padding: style.Pad(listPadY, 0, listPadBottom, 0)})
							// 列表构建完再处理锚定：推进垫高动画、下发收口滚动、判断是否该解除。
							s.applyChatAnchor(selectedID, timelineItems, anchorGeometry{
								rowTop:       anchorRowTop,
								listTop:      listEl.Bounds().Y,
								padTop:       listPadY,
								reduceMotion: reduceMotion(),
							})
							// 时间线迷你地图在容器内绝对定位贴右缘、不占列表宽度，不走 Overlay，以免盖住浮窗
							renderTimelineMinimap(s, buildMinimapEntries(timelineItems))
							// 会话内查找条浮在聊天区右上角，横向让出迷你地图的宽度
							renderChatFindBar(s, selectedID, rev, messages, timelineItems)
						})

						// 跳到最新按钮浮在时间线右下，底部 Margin 加上悬浮区高度，始终停在悬浮区上方。
						atEnd := s.chatListState.AtEnd()
						unread := s.observeTimelineUnread(selectedID, messages, atEnd || s.chatAnchorHolding(selectedID))
						if shouldShowJumpToLatest(atEnd, -1) || unread > 0 {
							ui.Overlay(func() {
								// 悬停提示带上当前键位；离开底部后有新消息时，胶囊文字换成未读条数。
								jumpLabel := shortcutTitleWithKey("jump-to-latest", locale.T("cmpChatJumpToLatest"))
								text := locale.T("cmpChatJumpToLatest")
								if unread > 0 {
									text = unreadJumpLabel(unread)
								}
								btn := Capsule(CapsuleProps{
									Key:         "chat-jump-latest",
									Text:        text,
									Icon:        IconChevronDown(),
									Tone:        ToneNeutral,
									Size:        ControlMD,
									Interactive: true,
									Tooltip:     jumpLabel,
									OnClick:     func() { s.jumpChatToLatest(selectedID) },
								})
								btn.Transition(motionPopover(motionRiseOffset))
								// TODO(mygo 1.0): .Margin is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
								btn.AttachTo(timeline, style.AnchorBottomRight, style.AnchorBottomRight).Margin(0, 24, 10+dockBottomPad, 0)
							})
						}

						dock := ui.Column().Key("chat-bottom-dock").
							Style(ui.Style{Position: style.Absolute, Left: style.Px(
								0), Right: style.Px(

								0), Bottom: style.Px(

								0)}).
							PassThrough()
						if dockDec.Promote || dock.Transitioning() {
							dock.Transition(motionTransition(ui.ElementTransition{
								Position:  true,
								Animation: &composerDockTravelAnimation,
							}))
						}
						s.composerView.dockTransitioning = dockDec.Promote || dock.Transitioning()
						dock.Children(func() {
							// 审批卡片区域
							renderSwarmQuestionBanner(s)
							renderApproval(s)

							// 长会话压缩建议卡片：输入框上方（压缩卡片优先，避免与转发建议叠在一起）
							if !renderCompactSuggestionCard(s, selectedID) {
								renderForwardSuggestionCard(s, selectedID, isRunning)
							}

							// 总管会话的起步胶囊：用户还没开口时停在输入框上方，发出后条件不再满足自然消失。
							renderStewardStarterCapsules(s)
							renderStewardFocusStrip(s, boardGroups)

							// 底部输入框区域
							renderComposer(s)
						})

						dockBounds := dock.Bounds()
						roundedDockH := float32(math.Round(float64(dockBounds.H)))
						if s.setChatBottomDockMetrics(roundedDockH, timeline.Bounds(), listEl.Bounds(), dockBounds) || dockBounds.H == 0 {
							s.invalidate()
						}
					}
				})

				// D-18 骨架：历史加载时显示，数据到达后用 motionFast 淡出。
				// 它是绝对定位的 PassThrough 层，不参与布局，也不改变已有滚动位置。
				renderTimelineSkeletonLayer(s, selectedID, len(messages) > 0)
				// D-9 拖文件覆盖层：铺在时间线与输入区整块区域上方，不拦截拖放。
				renderComposerDropOverlay(s)
			})
		})
		if showBoard {
			renderStewardBoard(s, boardGroups)
		}
	})
	renderStewardTaskDetailSheet(s)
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

	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Column().Key("chat-compact-offer").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space7), Align: style.Center}).PassThrough().Transition(motionCollapse()).Children(func() {
		ui.Column().Key("chat-compact-offer-card").
			Style(ui.Style{Align: style.End, Background: ThemeSurface(), BorderWidth: 1, BorderColor: ThemeBorder(), Radius: RadiusXL, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				ui.Text(locale.T("cmpChatCompactPrompt")).
					Style(ui.Style{FontSize: TypeBody, TextColor: ThemeSecondaryText()})

				ui.Row().Key("chat-compact-offer-actions").Style(ui.Style{Gap: Space3}).Children(func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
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
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    locale.T("cmpChatForwardToNew"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							dismissCompactSuggestion(s, threadID)
							s.forwardThread(currentThread.ProjectID, threadID)
						},
					})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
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
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    locale.T("cmpChatNoThanks"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							dismissForwardSuggestion(s, threadID)
							s.invalidate()
						},
					})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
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
		Style(ui.Style{Align: style.Center, Margin: style.Pad(
			0, 0, 22, 0)}).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(ui.Style{Width: 72, Height: 72})
			} else {
				ui.Icon(IconBoxes()).
					Style(ui.Style{Width: 72, Height: 72, TextColor: ThemeSecondaryText().Alpha(0.55)})
			}

			ui.Row().Key("chat-new-thread-question").
				Style(ui.Style{Align: style.Center, Margin: style.Pad(
					20, 0, 0, 0)}).
				Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if projectName == "" {
						ui.Text(locale.T("cmpChatWhatToBuild")).
							Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1})
						return
					}

					ui.Text(locale.T("cmpChatBuildInPrefix")).
						Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1})

					us := getChatUIState(s)
					trigger := ui.ButtonBase().Key("chat-new-thread-project-btn").
						Label(locale.T("cmpChatSwitchProject")).
						Style(ui.Style{Padding: style.Pad(0)})
					nameColor := ThemeSecondaryText()
					{
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(trigger, "button-press-scale", trigger.Pressed())
						// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
						trigger.Scale(scale, scale)
					}
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if trigger.Hovered() {
						nameColor = ThemeAccent()
					}
					trigger.Children(func() {
						ui.Text(projectName).
							Style(ui.Style{FontSize: chatHeroFontSize, TextColor: nameColor, Underline: true, MaxLines: 1})
					})
					// TODO(mygo 1.0): this handler changes us.projectPopoverOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					trigger.OnClick(func() {
						us.projectPopoverOpen = !us.projectPopoverOpen
						if us.projectPopoverOpen {
							us.projectPopoverList.reset()
						}
						s.invalidate()
					})
					background := ThemeSurfacePopover()
					// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
					native := flyoutHostWindow(c.Services()) != nil
					host := c.Services()
					appFlyoutPopover("chat-new-thread-project-popover", trigger, &us.projectPopoverOpen, func() {
						us.projectPopoverOpen = false
					}, appFlyoutProps{Width: 320, Background: &background}, func() {
						renderProjectChoicesPopover(s, projectID, native, host)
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
		Style(ui.Style{Align: style.Center, Margin: style.Pad(
			0, 0, 22, 0)}).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(ui.Style{Width: 72, Height: 72})
			} else {
				ui.Icon(IconBoxes()).
					Style(ui.Style{Width: 72, Height: 72, TextColor: ThemeSecondaryText().Alpha(0.55)})
			}

			ui.Text(locale.T("cmpChatStewardHere", "name", stewardName(nickname))).
				Style(ui.Style{FontSize: chatHeroFontSize, TextColor: ThemePrimaryText(), MaxLines: 1, Margin: style.Pad(

					20, 0, 0, 0)})

			ui.Text(locale.T("cmpChatStewardCapabilities")).
				Style(ui.Style{FontSize: TypeProse, TextColor: ThemeSecondaryText(), MaxWidth: 420, Margin: style.Pad(

					8, 0, 0, 0)})
		})
}

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
// renderProjectChoicesPopover 渲染空态项目切换浮层：项目列表、添加项目与从 GitHub 克隆入口。
func renderProjectChoicesPopover(s *chatState, currentProjectID string, native bool, host ui.Services) {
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
	// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	card.
		Width(320).
		Padding(Space2).
		Gap(Space1).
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
					switchEmptyThreadProject(s, id)
					host.Invalidate()
				},
				OnDismiss: func() {
					closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
					if us != nil {
						us.projectPopoverOpen = false
					}
					host.Invalidate()
				},
				Invalidate: host.Invalidate,
			})

			ui.Box().Key("chat-new-thread-project-divider").
				Style(ui.Style{Height: style.Px(DividerWidth), Width: style.Fill, Background: ThemeBorder(), Margin: style.Pad(

					4, 4)})

			menuRow(menuRowProps{
				Key:   "chat-new-thread-add-project-btn",
				Label: locale.T("cmpChatAddProjectEllipsis"),
				Icon:  IconPlus(),
				Title: locale.T("cmpChatAddProjectEllipsis"),
				OnClick: func() {
					closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
					if us := getChatUIState(s); us != nil {
						us.projectPopoverOpen = false
					}
					s.promptAddProject()
					host.Invalidate()
				},
			})

			cloneBtn := ui.ButtonBase().Key("chat-new-thread-clone-github-btn").
				Label(locale.T("cmpChatCloneGitHub")).
				Style(ui.Style{Padding: style.Pad(Space2, Space3), Radius: RadiusSM, Width: style.Fill})
			{
				// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
				scale := motionPressScale(cloneBtn, "button-press-scale", cloneBtn.Pressed())
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				cloneBtn.Scale(scale, scale)
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if cloneBtn.Hovered() {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				cloneBtn.Background(ThemeHover())
			}
			cloneBtn.OnClick(func() {
				closeAppFlyoutPopover(host, "chat-new-thread-project-popover")
				if us := getChatUIState(s); us != nil {
					us.projectPopoverOpen = false
				}
				openGitHubClonePanel(s)
				host.Invalidate()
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
	first, _ := s.chatListState.Visible()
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
	mdTheme.CodeColors = newCodeEditorTheme()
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
