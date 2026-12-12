package mcodeui

import (
	"bytes"
	"context"
	"image"
	"math"
	"slices"
	"strconv"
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

const chatHeroAppIconSize float32 = 72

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
	pendingAlign       style.Alignment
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
	if !on {
		h.pendingScrollToEnd = false
	}
	if on && h.list != nil && h.list.Valid() {
		h.list.FollowEnd()
	}
}

func (h *chatListHandle) scheduleScrollToEnd() {
	if h == nil {
		return
	}
	h.followEnd = true
	h.hasPendingRow = false
	h.pendingScrollToEnd = true
}

func (h *chatListHandle) consumePendingScrollToEnd() bool {
	if h == nil || !h.pendingScrollToEnd {
		return false
	}
	h.pendingScrollToEnd = false
	return true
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

func (h *chatListHandle) ScrollTo(row int, align style.Alignment, a ...ui.Animation) {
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

func strictSliceEqual[T comparable](a, b []T) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	return slices.Equal(a, b)
}

func messageEqual(a, b Message) bool {
	return a.ID == b.ID &&
		a.Role == b.Role &&
		a.Kind == b.Kind &&
		a.Text == b.Text &&
		a.IsFinal == b.IsFinal &&
		a.TurnIndex == b.TurnIndex &&
		a.TurnID == b.TurnID &&
		a.TurnStatus == b.TurnStatus &&
		a.TurnStartedAt == b.TurnStartedAt &&
		a.TurnCompletedAt == b.TurnCompletedAt &&
		strictSliceEqual(a.Media, b.Media) &&
		a.CreatedAt == b.CreatedAt &&
		a.ToolName == b.ToolName &&
		a.ToolInput == b.ToolInput &&
		a.ToolTitle == b.ToolTitle &&
		a.ToolStatus == b.ToolStatus &&
		a.ToolCompletedAt == b.ToolCompletedAt &&
		a.ErrKind == b.ErrKind
}

func messagesSliceEqual(a, b []Message) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !messageEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func tokenUsageEqual(a, b TokenUsage) bool {
	return a.Input == b.Input &&
		a.Output == b.Output &&
		a.Cached == b.Cached &&
		a.DurationMs == b.DurationMs &&
		strictSliceEqual(a.Requests, b.Requests) &&
		a.ContextTokens == b.ContextTokens &&
		a.ContextWindow == b.ContextWindow &&
		a.CostUSD == b.CostUSD
}

func kanbanTaskEqual(a, b KanbanTask) bool {
	return a.Origin == b.Origin &&
		a.ParentID == b.ParentID &&
		a.SourceMessageID == b.SourceMessageID &&
		strictSliceEqual(a.AmendMessageIDs, b.AmendMessageIDs) &&
		a.AcceptanceCriteria == b.AcceptanceCriteria &&
		a.ReviewThreadID == b.ReviewThreadID &&
		a.ReviewFeedback == b.ReviewFeedback &&
		a.ReviewStatus == b.ReviewStatus &&
		a.CanApprove == b.CanApprove &&
		a.ID == b.ID &&
		a.ProjectID == b.ProjectID &&
		a.ThreadID == b.ThreadID &&
		a.GoalID == b.GoalID &&
		a.Title == b.Title &&
		a.Notes == b.Notes &&
		a.Status == b.Status &&
		a.Priority == b.Priority &&
		a.Column == b.Column &&
		strictSliceEqual(a.DependsOn, b.DependsOn) &&
		a.Blocked == b.Blocked &&
		a.CanStart == b.CanStart &&
		a.CanMove == b.CanMove &&
		a.CanReview == b.CanReview &&
		strictSliceEqual(a.AttentionFlags, b.AttentionFlags) &&
		a.LastFailureReason == b.LastFailureReason &&
		a.LastActivity == b.LastActivity &&
		a.ReviewSummary == b.ReviewSummary &&
		a.ResultSummary == b.ResultSummary &&
		a.WaitKind == b.WaitKind &&
		a.WakeAt == b.WakeAt &&
		a.AttemptCount == b.AttemptCount &&
		a.Revision == b.Revision &&
		a.UpdatedAt == b.UpdatedAt
}

func kanbanTasksSliceEqual(a, b []KanbanTask) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !kanbanTaskEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func answeredQuestionEqual(a, b answeredQuestion) bool {
	if a.ID != b.ID || a.Time != b.Time || a.Skip != b.Skip || a.TurnIndex != b.TurnIndex || a.TurnID != b.TurnID {
		return false
	}
	if (a.Items == nil) != (b.Items == nil) || len(a.Items) != len(b.Items) {
		return false
	}
	for i := range a.Items {
		if a.Items[i].Prompt != b.Items[i].Prompt || !strictSliceEqual(a.Items[i].Answers, b.Items[i].Answers) {
			return false
		}
	}
	return true
}

func timelineItemsSliceEqual(a, b []timelineItem) bool {
	if (a == nil) != (b == nil) || len(a) != len(b) {
		return false
	}
	for i := range a {
		if !timelineItemEqual(a[i], b[i]) {
			return false
		}
	}
	return true
}

func timelineItemEqual(a, b timelineItem) bool {
	return a.kind == b.kind &&
		a.id == b.id &&
		a.threadID == b.threadID &&
		a.turnIndex == b.turnIndex &&
		a.finishedAt == b.finishedAt &&
		a.stampAt == b.stampAt &&
		a.groupID == b.groupID &&
		a.groupExpanded == b.groupExpanded &&
		a.workElapsed == b.workElapsed &&
		a.workAttention == b.workAttention &&
		a.workRunning == b.workRunning &&
		a.workStartedAt == b.workStartedAt &&
		a.workHeaderID == b.workHeaderID &&
		a.workTaskSpan == b.workTaskSpan &&
		a.msgLastIndex == b.msgLastIndex &&
		a.isFirst == b.isFirst &&
		a.isLast == b.isLast &&
		a.msgIndex == b.msgIndex &&
		a.capsuleSpan == b.capsuleSpan &&
		a.forkFromThreadID == b.forkFromThreadID &&
		a.planHandoffKind == b.planHandoffKind &&
		a.planHandoff == b.planHandoff &&
		a.resolvedPlan == b.resolvedPlan &&
		messageEqual(a.msg, b.msg) &&
		kanbanTaskEqual(a.stewardTask, b.stewardTask) &&
		kanbanTasksSliceEqual(a.stewardTasks, b.stewardTasks) &&
		messagesSliceEqual(a.tools, b.tools) &&
		messagesSliceEqual(a.reportMsgs, b.reportMsgs) &&
		messagesSliceEqual(a.beatTools, b.beatTools) &&
		answeredQuestionEqual(a.answeredQuestion, b.answeredQuestion) &&
		timelineItemsSliceEqual(a.workItems, b.workItems)
}

func timelineRowDataEqual(a, b timelineRowData) bool {
	if a.liveID != b.liveID || a.lastLiveID != b.lastLiveID ||
		a.isLastAssistant != b.isLastAssistant || a.hasUsage != b.hasUsage ||
		a.topGap != b.topGap {
		return false
	}
	return tokenUsageEqual(a.turnUsage, b.turnUsage) && timelineItemEqual(a.item, b.item)
}

func timelineItemHasMessageID(item timelineItem, id string) bool {
	if id == "" {
		return false
	}
	if item.msg.ID == id ||
		containsMessageID(item.tools, id) ||
		containsMessageID(item.reportMsgs, id) ||
		containsMessageID(item.beatTools, id) {
		return true
	}
	for _, sub := range item.workItems {
		if timelineItemHasMessageID(sub, id) {
			return true
		}
	}
	return false
}

// rowLiveIDsForItem 只把命中的 liveID/lastLiveID 写入对应行，避免 liveID 变化让无关时间线行重建。
func rowLiveIDsForItem(item timelineItem, liveID, lastLiveID string) (string, string) {
	if item.kind == timelineItemSwarmDispatch {
		return liveID, lastLiveID
	}
	var rowLiveID, rowLastLiveID string
	if timelineItemHasMessageID(item, liveID) {
		rowLiveID = liveID
	}
	if timelineItemHasMessageID(item, lastLiveID) {
		rowLastLiveID = lastLiveID
	}
	return rowLiveID, rowLastLiveID
}

// newThreadPromptRenderHook 在重建新会话引导区时供测试统计重建次数，正式运行始终为 nil。
var newThreadPromptRenderHook func()

// chatWatchApplyHook 在主会话 watchChange 回调执行时供测试统计触发次数，正式运行始终为 nil。
var chatWatchApplyHook func()

type timelineFinalSnapKey struct {
	selectedID   string
	baseRev      uint64
	expandedRev  uint64
	plansKey     string
	approvalsKey string
	showWait     bool
	hasUsage     bool
	isRunning    bool
	loadErr      string
	hasForwarded bool
	forkFromID   string
}

type chatRenderSnap struct {
	selectedID           string
	rev                  uint64
	expandedRev          uint64
	messages             []Message
	timelineItems        []timelineItem
	rowIDs               []string
	rowIndex             map[string]int
	onlyChangedRowID     string
	liveID               string
	lastLiveID           string
	curUsage             ThreadUsage
	turnRunning          bool
	latestTurn           int
	lastAssistantPerTurn map[int]string
	listGap              float32
	isRunning            bool
	hasForwardedContext  bool
	dockDec              composerDockDecision
	boardGroups          stewardGroups
	showBoard            bool
}

func (snap *chatRenderSnap) rowData(id string) (timelineRowData, bool) {
	if snap == nil {
		return timelineRowData{}, false
	}
	i, ok := snap.rowIndex[id]
	if !ok || i < 0 || i >= len(snap.timelineItems) {
		return timelineRowData{}, false
	}
	item := snap.timelineItems[i]
	turnUsage, hasUsage := snap.curUsage.Turns[item.turnIndex]
	isLastAssistant := itemHoldsTurnEnd(item, snap.lastAssistantPerTurn) &&
		!turnRunSuppressesEnd(snap.turnRunning, snap.latestTurn, item.turnIndex)
	// 只把命中的 liveID/lastLiveID 写入对应行，避免 liveID 变化让无关时间线行重建。
	rowLiveID, rowLastLiveID := rowLiveIDsForItem(item, snap.liveID, snap.lastLiveID)
	return timelineRowData{
		item:            item,
		liveID:          rowLiveID,
		lastLiveID:      rowLastLiveID,
		isLastAssistant: isLastAssistant,
		hasUsage:        hasUsage,
		turnUsage:       turnUsage,
		topGap:          timelineItemTopGap(snap.timelineItems, i, snap.listGap),
	}, true
}

type chatScrollAction uint8

const (
	chatScrollNone chatScrollAction = iota
	chatScrollToEnd
	chatScrollHoldAnchor
)

// syncChatAnchorAndScroll 更新宽度、流式 reveal 帧计数，并同步发送锚定与滚动请求。
// 不触碰 chatWatchKey 依赖的任何信号，也不触发异步加载；列表滚动动作由调用方在行数据更新后执行。
func syncChatAnchorAndScroll(s *chatState) chatScrollAction {
	if s == nil {
		return chatScrollNone
	}
	updateChatPaneWidth(s)
	// 发送后置顶消息的开关：isPinSentMessageEnabled 会锁设置状态的锁，必须在 s.mu 之前取。
	pinEnabled := isPinSentMessageEnabled(s)

	s.mu.Lock()
	s.revealFrame++
	selectedID := s.selectedThreadID
	// 发送后锚定刚发出的消息：sending 或乐观运行中时先记下锚点，等消息到达后顶对齐（见 chat_anchor.go）。
	holdAnchor := s.syncChatAnchorLocked(selectedID, pinEnabled)
	needScrollToEnd := s.takeScrollToEndLocked()
	if holdAnchor {
		s.scrollToEnd = false
		s.scrollToEndPrevUserID = ""
		s.scrollToEndWaiting = false
	}
	s.mu.Unlock()

	if holdAnchor {
		return chatScrollHoldAnchor
	}
	if needScrollToEnd {
		return chatScrollToEnd
	}
	return chatScrollNone
}

// takeScrollToEndLocked 消费已就绪的滚动请求。调用方必须持有 s.mu。
func (s *chatState) takeScrollToEndLocked() bool {
	// 发送时等新用户消息进入时间线，避免用历史消息提前消费滚动请求。
	messageReady := !s.scrollToEndWaiting
	if s.scrollToEndWaiting {
		latestUserID := latestUserMessageID(s.messages)
		messageReady = latestUserID != "" && latestUserID != s.scrollToEndPrevUserID
	}
	if !s.scrollToEnd || len(s.messages) == 0 || !messageReady {
		return false
	}
	s.scrollToEnd = false
	s.scrollToEndPrevUserID = ""
	s.scrollToEndWaiting = false
	return true
}

// applyChatScroll 在新行 ID 已写入信号之后同步跟随状态，并把 ScrollToEnd 推迟到下一帧布局前
// （mygo 的 List.Bind 在 flush 后才更新 v.n），避免按旧会话行数设定目标。
func applyChatScroll(s *chatState, action chatScrollAction, scrollToEndLoop *ui.FrameLoop) {
	if s == nil {
		return
	}
	switch action {
	case chatScrollToEnd:
		s.chatList.SetFollowEnd(true)
		s.chatList.scheduleScrollToEnd()
		if scrollToEndLoop != nil {
			scrollToEndLoop.Start()
		} else {
			s.chatList.ScrollToEnd()
		}
	case chatScrollHoldAnchor:
		if scrollToEndLoop != nil {
			scrollToEndLoop.Stop()
		}
		s.chatList.SetFollowEnd(false)
	}
}

func syncChatSelectionSideEffects(s *chatState, selectedID string) {
	if s == nil {
		return
	}
	s.syncStewardBoard(stewardSelected(s, selectedID))
	s.loadForwardedContext(selectedID)
}

func syncChatRenderSideEffects(s *chatState) chatScrollAction {
	if s == nil {
		return chatScrollNone
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	s.mu.Unlock()
	syncChatSelectionSideEffects(s, selectedID)
	action := syncChatAnchorAndScroll(s)
	return action
}

// canTailStreamMessageUpdate 判断一次单消息更新是否属于「仅末条普通对话消息正文变化」，
// 满足时可直接原地更新末项而不重走整条时间线重建与组装。
func canTailStreamMessageUpdate(prev, next Message) bool {
	if prev.ID == "" || prev.ID != next.ID ||
		prev.Role != next.Role ||
		prev.Kind != next.Kind ||
		prev.TurnIndex != next.TurnIndex ||
		prev.TurnID != next.TurnID ||
		prev.ToolName != next.ToolName ||
		prev.ToolStatus != next.ToolStatus ||
		prev.ToolInput != next.ToolInput ||
		prev.ToolTitle != next.ToolTitle ||
		prev.ToolCompletedAt != next.ToolCompletedAt ||
		prev.TurnStatus != next.TurnStatus ||
		prev.TurnStartedAt != next.TurnStartedAt ||
		prev.TurnCompletedAt != next.TurnCompletedAt ||
		prev.IsFinal != next.IsFinal ||
		prev.CreatedAt != next.CreatedAt ||
		prev.ErrKind != next.ErrKind ||
		(prev.Media == nil) != (next.Media == nil) ||
		!slices.Equal(prev.Media, next.Media) {
		return false
	}
	if isActivityMessage(next) ||
		isHiddenTimelineMessage(prev) ||
		isHiddenTimelineMessage(next) ||
		isSwarmReportMessage(next) ||
		mayHaveTodoItems(next) ||
		next.Kind == planDecisionMessageKind ||
		next.Kind == questionAnswerMessageKind {
		return false
	}
	if _, _, ok := parsePlanHandoff(next); ok {
		return false
	}
	return true
}

func updateTailSingleTimelineItem(items []timelineItem, msgID string, msg Message) bool {
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].kind == timelineItemSingle && items[i].msg.ID == msgID {
			items[i].msg = msg
			return true
		}
	}
	return false
}

func pendingPlansSignature(approvals []Approval, threadID string) string {
	if len(approvals) == 0 {
		return ""
	}
	var b strings.Builder
	for _, a := range approvals {
		if a.Kind != ApprovalKindPlan {
			continue
		}
		if threadID != "" && a.ThreadID != "" && a.ThreadID != threadID {
			continue
		}
		b.WriteString(a.RequestID)
		b.WriteByte('|')
		b.WriteString(a.TurnID)
		b.WriteByte(';')
	}
	return b.String()
}

func buildChatRenderSnap(s *chatState) chatRenderSnap {
	if s == nil {
		return chatRenderSnap{}
	}
	// 切换「自动折叠思考内容」后工具组与回合折叠的默认开合要跟着变，即使没有新消息也需重建。
	groupsOpenChanged := timelineSettingsChanged(s)

	s.mu.Lock()
	selectedID := s.selectedThreadID
	s.mu.Unlock()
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

	// 尾部流式 O(1) 快路径：仅末条普通正文消息增量追加时，跳过全量切片克隆、todo 折叠、全量指纹与拼装。
	var (
		tailPatched      bool
		onlyChangedRowID string
		messages         []Message
	)
	if needRebuild && !groupsOpenChanged &&
		s.timelineCacheMsgs != nil &&
		len(s.timelineCacheMsgs) == len(s.messages) &&
		len(s.messages) > 0 &&
		len(s.timelineCacheItems) > 0 &&
		len(s.timelineSnapshotMsgs) == len(s.messages) &&
		s.timelineSnapshotThreadID == selectedID &&
		expandedRev == s.timelineCacheExpandedRev &&
		runningTurnKey == s.timelineSnapshotRunningTurn &&
		s.messagesRev == s.messagesTailCheckRev &&
		s.timelineCacheRev >= s.messagesTailBaseRev &&
		s.timelineCacheRev < s.messagesRev {
		n := len(s.messages)
		currLast := s.messages[n-1]
		prevLast := s.timelineCacheMsgs[n-1]
		lastBaseIdx := len(s.timelineCacheItems) - 1
		lastItem := s.timelineCacheItems[lastBaseIdx]
		if lastItem.kind == timelineItemSingle &&
			lastItem.msg.ID == currLast.ID &&
			lastItem.msgIndex == n-1 &&
			canTailStreamMessageUpdate(prevLast, currLast) {
			prevCacheRev := s.timelineCacheRev
			s.timelineCacheMsgs[n-1] = currLast
			s.timelineSnapshotMsgs[n-1] = makeMessageFingerprint(currLast)
			s.timelineCacheItems[lastBaseIdx].msg = currLast
			if s.timelineAssembledValid &&
				s.timelineAssembledSel == selectedID &&
				s.timelineAssembledRev == prevCacheRev &&
				s.timelineAssembledExpand == expandedRev &&
				updateTailSingleTimelineItem(s.timelineAssembledItems, currLast.ID, currLast) {
				s.timelineAssembledRev = rev
			} else {
				s.timelineAssembledValid = false
			}
			if s.timelineFinalSnapValid &&
				s.timelineFinalSnapSig.selectedID == selectedID &&
				s.timelineFinalSnapSig.baseRev == prevCacheRev &&
				updateTailSingleTimelineItem(s.timelineFinalSnapItems, currLast.ID, currLast) {
				s.timelineFinalSnapSig.baseRev = rev
			} else {
				s.timelineFinalSnapValid = false
			}
			if s.lastAsstValid && s.lastAsstRev == prevCacheRev {
				s.lastAsstRev = rev
			}
			if s.maxTurnValid && s.maxTurnRev == prevCacheRev {
				s.maxTurnRev = rev
			}
			if s.swarmReportedValid && s.swarmReportedRev == prevCacheRev {
				s.swarmReportedRev = rev
			}
			s.timelineCacheRev = rev
			messages = s.timelineCacheMsgs
			needRebuild = false
			tailPatched = true
			onlyChangedRowID = currLast.ID
		}
	}

	if needRebuild {
		messages = make([]Message, len(s.messages))
		copy(messages, s.messages)
	}
	curUsage := s.threadUsage
	var curApprovals []Approval
	if len(s.approvals) > 0 {
		curApprovals = slices.Clone(s.approvals)
	}
	var curResolvedPlans []resolvedPlan
	if s.resolvedPlans != nil && selectedID != "" {
		if rp := s.resolvedPlans[selectedID]; len(rp) > 0 {
			curResolvedPlans = slices.Clone(rp)
		}
	}
	var curAnsweredQuestions []answeredQuestion
	if s.answeredQuestions != nil && selectedID != "" {
		if aq := s.answeredQuestions[selectedID]; len(aq) > 0 {
			curAnsweredQuestions = slices.Clone(aq)
		}
	}
	var expandedCopy map[string]bool
	if needRebuild && len(s.expandedTool) > 0 {
		expandedCopy = make(map[string]bool, len(s.expandedTool))
		for k, v := range s.expandedTool {
			expandedCopy[k] = v
		}
	}
	running := false
	mainRunning := false
	var forkSourceID, forkSourceMsgID string
	for _, th := range s.threads {
		if th.ID == selectedID {
			// 子线程仍在跑时这一轮没结束，末尾活动组仍是“进行中”的组。
			mainRunning = th.IsRunning
			running = mainRunning || th.SwarmBusy
			forkSourceID = th.ForkedFromThreadID
			forkSourceMsgID = th.ForkedFromMessageID
			break
		}
	}
	loadErr := ""
	if selectedID != "" && s.timelineLoadErrors != nil {
		loadErr = s.timelineLoadErrors[selectedID]
	}
	s.mu.Unlock()

	if needRebuild {
		liveGroupID := liveToolGroupID(messages, running)
		items, newFps := s.rebuildTimelineIncremental(selectedID, messages, expandedCopy, liveGroupID)
		s.mu.Lock()
		s.timelineCacheRev = rev
		s.timelineCacheMsgs = messages
		s.timelineCacheItems = items
		s.timelineAssembledValid = false
		s.timelineFinalSnapValid = false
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
	if len(curAnsweredQuestions) > 0 {
		curAnsweredQuestions = dropAnsweredQuestionsRecordedInMessages(curAnsweredQuestions, messages)
	}
	if len(curResolvedPlans) > 0 {
		curResolvedPlans = dropResolvedPlansRecordedInMessages(curResolvedPlans, messages)
	}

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

	waitData := backgroundTasksFor(s, selectedID)
	showWait := shouldShowBackgroundWait(isRunning, waitData)
	hasUsage := curUsage.Total.Input+curUsage.Total.Output > 0
	fc, fcLoaded := s.loadedForwardedContext(selectedID)
	hasForwardedContext := fcLoaded && strings.TrimSpace(fc.Content) != ""
	var forkOriginKey string
	if selectedID != "" && forkSourceID != "" && forkSourceMsgID != "" {
		forkOriginKey = forkSourceID
	}
	finalKey := timelineFinalSnapKey{
		selectedID:   selectedID,
		baseRev:      rev,
		expandedRev:  expandedRev,
		plansKey:     timelineAssemblyKey(curResolvedPlans, curAnsweredQuestions),
		approvalsKey: pendingPlansSignature(curApprovals, selectedID),
		showWait:     showWait,
		hasUsage:     hasUsage,
		isRunning:    isRunning,
		loadErr:      loadErr,
		hasForwarded: hasForwardedContext,
		forkFromID:   forkOriginKey,
	}
	if selectedID != "" && selectedID == s.stewardThreadID() {
		finalKey.plansKey += "|steward|" + strconv.FormatUint(s.stewardBoardRev(), 10)
	}

	var (
		timelineItems []timelineItem
		rowIDs        []string
		rowIndex      map[string]int
	)
	s.mu.Lock()
	if s.timelineFinalSnapValid && s.timelineFinalSnapSig == finalKey {
		timelineItems = s.timelineFinalSnapItems
		rowIDs = s.timelineFinalRowIDs
		rowIndex = s.timelineFinalRowIndex
		s.mu.Unlock()
	} else {
		s.mu.Unlock()
		onlyChangedRowID = ""
		timelineItems = s.assembledTimelineItemsWithQuestions(curResolvedPlans, curAnsweredQuestions)
		timelineItems = attachPendingPlanItems(slices.Clip(timelineItems), curApprovals, selectedID)
		if showWait {
			timelineItems = append(timelineItems, backgroundWaitItem(selectedID))
		}
		if hasUsage {
			timelineItems = append(timelineItems, sessionUsageItem(selectedID))
		}
		if isRunning {
			timelineItems = append(timelineItems, runningIndicatorItem(selectedID))
		}
		rowIDs = make([]string, len(timelineItems))
		rowIndex = make(map[string]int, len(timelineItems))
		for i, item := range timelineItems {
			rowIDs[i] = item.id
			rowIndex[item.id] = i
		}
		s.mu.Lock()
		if s.selectedThreadID == selectedID && s.timelineCacheRev == rev && s.expandedRev == expandedRev {
			s.timelineFinalSnapSig = finalKey
			s.timelineFinalSnapItems = timelineItems
			s.timelineFinalRowIDs = rowIDs
			s.timelineFinalRowIndex = rowIndex
			s.timelineFinalSnapValid = true
		}
		s.mu.Unlock()
	}
	_ = tailPatched

	turnRunning, latestTurn := s.runningTurn(selectedID)
	lastAssistantPerTurn := s.lastAssistantPerTurn()
	listGap := currentDensity(s).Gap
	hero := composerThreadEmpty(len(messages), len(curResolvedPlans), len(curAnsweredQuestions)) && !hasForwardedContext
	dockDec := s.composerDockDecisionFor(hero, selectedID)

	return chatRenderSnap{
		selectedID:           selectedID,
		rev:                  rev,
		expandedRev:          expandedRev,
		messages:             messages,
		timelineItems:        timelineItems,
		rowIDs:               rowIDs,
		rowIndex:             rowIndex,
		onlyChangedRowID:     onlyChangedRowID,
		liveID:               liveID,
		lastLiveID:           lastLiveID,
		curUsage:             curUsage,
		turnRunning:          turnRunning,
		latestTurn:           latestTurn,
		lastAssistantPerTurn: lastAssistantPerTurn,
		listGap:              listGap,
		isRunning:            isRunning,
		hasForwardedContext:  hasForwardedContext,
		dockDec:              dockDec,
		boardGroups:          boardGroups,
		showBoard:            showBoard,
	}
}

func computeChatRenderSnap(s *chatState) (chatRenderSnap, chatScrollAction) {
	action := syncChatRenderSideEffects(s)
	return buildChatRenderSnap(s), action
}

// renderChat 渲染右侧主会话区。
func renderChat(s *chatState) {
	if s != nil {
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	renderBackupStartupResult(s)
	var inspTabsSig *ui.Signal[inspectorTabsSnapshot]
	if s != nil {
		inspTabsSig, _ = s.inspectorTabsSignal(readInspectorTabsSnapshot(s, nil))
	}
	ui.Effect(func() {
		if s != nil {
			_ = s.selectionSignal().Get()
			sb := s.sidebarLayoutSignal().Get()
			_ = sb.sidebarWidth
			_ = sb.sidebarCollapsed
		}
		if inspTabsSig != nil {
			_ = inspTabsSig.Get()
		}
		if c := ui.Current(); c != nil {
			_ = c.Size().Get()
		}
		updateChatPaneWidth(s)
	})

	// 撤销轮次预览弹窗（撤销入口）
	renderRevertDialog(s)

	// 「显示完整输出」弹窗挂在会话根上：时间线行在虚拟列表内部，放在行里不会成为根级弹窗。
	var toolOutputOpen *ui.Memo[bool]
	if s != nil {
		tlSig := s.timelineSignal()
		toolOutputOpen = ui.NewMemo(func() bool {
			return tlSig.Get().toolOutputDialog != nil
		})
	}
	ui.Show(func() bool {
		if toolOutputOpen == nil {
			return false
		}
		return toolOutputOpen.Get()
	}, func() {
		renderToolOutputDialog(s)
	})

	// 终端会话全部列表弹窗挂在会话根上。
	renderTerminalSessionsModal(s)

	hasThread := ui.NewMemo(func() bool {
		if s == nil {
			return false
		}
		return s.selectionSignal().Get() != ""
	})

	ui.Show(hasThread, func() {
		renderChatActive(s)
	}, func() {
		renderChatEmpty(s)
	})

	renderStewardTaskDetailSheet(s)
}

func renderChatAddProjectPopover(s *chatState, open *ui.Signal[bool]) {
	fs := getSidebarFooterState(s)
	popoverCard(ui.Column().Key("chat-add-project-menu")).
		Style(style.Gap(Space0), style.Padding(Space1), style.MinWidth(190)).
		FocusGroup(ui.Vertical).
		Children(func() {
			menuRow(menuRowProps{
				Key:   "chat-add-project-folder",
				Label: locale.T("sideFooterChooseFolder"),
				Title: locale.T("sideFooterChooseFolder"),
				OnClick: func() {
					if open != nil {
						open.Set(false)
					}
					fs.addProjectOpen.Set(false)
					fs.chatAddProjectOpen = false
					if s != nil {
						s.promptAddProject()
						s.invalidate()
					}
				},
			})
			menuRow(menuRowProps{
				Key:   "chat-add-project-clone",
				Label: locale.T("sideFooterCloneGitHub"),
				Title: locale.T("sideFooterCloneGitHub"),
				OnClick: func() {
					if open != nil {
						open.Set(false)
					}
					fs.addProjectOpen.Set(false)
					fs.chatAddProjectOpen = false
					openGitHubClonePanel(s)
					if s != nil {
						s.invalidate()
					}
				},
			})
		})
}

func renderChatEmpty(s *chatState) {
	fs := getSidebarFooterState(s)
	addProjOpen := ui.NewSignal(fs.chatAddProjectOpen)
	ui.Watch(addProjOpen.Get, func(on, _ bool) {
		fs.chatAddProjectOpen = on
	})

	hasProjects := ui.NewMemo(func() bool {
		if s == nil {
			return false
		}
		return len(s.catalogSignal().Get().projects) > 0
	})

	ui.Column().Key("chat-empty").Style(style.Grow(1), style.Height(style.Fill), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		ui.Show(hasProjects, func() {
			ui.Text(locale.T("cmpChatSelectOrNew")).Style(style.TextColor(style.Palette.TextMuted), style.FontSize(TypePageTitle))
			Button(ButtonOpts{Key: "chat-onboarding", Text: locale.T("cmpChatOnboarding"), Variant: ButtonSecondary, OnClick: func() { openOnboarding(s) }})
		}, func() {
			btn := Button(ButtonOpts{
				Key:     "chat-add-project",
				Text:    locale.T("cmpChatAddProject"),
				Variant: ButtonPrimary,
				OnClick: func() {
					togglePopoverOpen(addProjOpen)
				},
			})
			appPopover(btn, addProjOpen, func() { fs.chatAddProjectOpen = false }, func() {
				renderChatAddProjectPopover(s, addProjOpen)
			})
		})
	})
}

type chatTimelineView struct {
	selectedID  string
	rev         uint64
	expandedRev uint64
	messages    []Message
	items       []timelineItem
	rowIDs      []string
}

func chatTimelineViewEqual(a, b *chatTimelineView) bool {
	return a.selectedID == b.selectedID &&
		a.rev == b.rev &&
		a.expandedRev == b.expandedRev &&
		len(a.messages) == len(b.messages) &&
		slices.Equal(a.rowIDs, b.rowIDs)
}

func chatTimelineViewFromSnap(snap chatRenderSnap) *chatTimelineView {
	return &chatTimelineView{
		selectedID:  snap.selectedID,
		rev:         snap.rev,
		expandedRev: snap.expandedRev,
		messages:    snap.messages,
		items:       snap.timelineItems,
		rowIDs:      snap.rowIDs,
	}
}

func isThreadRunningInCatalog(threads []Thread, threadID string) bool {
	for _, th := range threads {
		if th.ID == threadID {
			return th.IsRunning || th.SwarmBusy
		}
	}
	return false
}

func currentThreadProjectFromCatalog(cat catalogSnapshot, threadID string) (name, id string) {
	for _, th := range cat.threads {
		if th.ID == threadID {
			id = th.ProjectID
			break
		}
	}
	for _, p := range cat.projects {
		if p.ID == id {
			name = p.Name
			break
		}
	}
	return name, id
}

func currentChatTimelineItems(s *chatState, fallback []timelineItem) []timelineItem {
	if s == nil {
		return fallback
	}
	return buildChatRenderSnap(s).timelineItems
}

func renderChatActive(s *chatState) {
	c := ui.Current()
	initSnap, initScrollAction := computeChatRenderSnap(s)
	latestSnap := initSnap
	timelineViewSig := ui.NewSignalFunc(chatTimelineViewFromSnap(initSnap), chatTimelineViewEqual)
	isDockedSig := ui.NewSignal(initSnap.dockDec.Docked)
	dockPromoteSig := ui.NewSignal(initSnap.dockDec.Promote)
	showBoardSig := ui.NewSignal(initSnap.showBoard)
	rowIDsSig := ui.NewSignalFunc(initSnap.rowIDs, slices.Equal[[]string])
	rowSigs := make(map[string]*ui.Signal[timelineRowData])
	rowEls := make(map[string]ui.Element)
	scrollToEndLoop := ui.OnFrame(func(ui.Frame) bool {
		if s != nil && s.chatList.consumePendingScrollToEnd() {
			s.chatList.ScrollToEnd()
		}
		return false
	})
	scrollToEndLoop.Stop()
	applyChatScroll(s, initScrollAction, scrollToEndLoop)

	var (
		selSig              *ui.Signal[string]
		catSig              *ui.Signal[catalogSnapshot]
		tlSig               *ui.Signal[timelineSnapshot]
		compSig             *ui.Signal[composerInputSnapshot]
		sbSig               *ui.Signal[sidebarLayoutSnapshot]
		inspTabsSig         *ui.Signal[inspectorTabsSnapshot]
		anchorSig           *ui.Signal[uint64]
		suggestDismissedSig *ui.Signal[uint64]
	)
	if s != nil {
		selSig = s.selectionSignal()
		catSig = s.catalogSignal()
		tlSig = s.timelineSignal()
		compSig = s.composerInputSignal()
		sbSig = s.sidebarLayoutSignal()
		inspTabsSig, _ = s.inspectorTabsSignal(readInspectorTabsSnapshot(s, nil))
		anchorSig = s.chatAnchorSignal()
		suggestDismissedSig = s.suggestDismissedSignal()
	}
	dockHeightSig := ui.NewSignal(s.chatBottomDockHeight())
	dockMeasureTick := ui.NewSignal(uint64(0))

	// 保持 Markdown 渲染配置跟随主题与减少动效开关。
	ui.Effect(func() {
		if s != nil {
			ensureChatMarkdown(s)
		}
	})

	// 选中会话或总管身份变化时触发异步看板同步与转发上下文加载，避免在主渲染 watch 回调中直接发布快照。
	type chatSelectionEffectKey struct {
		sel     string
		steward bool
	}
	watchChange(func() chatSelectionEffectKey {
		if s == nil {
			return chatSelectionEffectKey{}
		}
		sid := selSig.Get()
		_ = catSig.Get().rev
		return chatSelectionEffectKey{sel: sid, steward: stewardSelected(s, sid)}
	}, func(k, _ chatSelectionEffectKey) {
		s.syncStewardBoard(k.steward)
		s.loadForwardedContext(k.sel)
	})

	type chatSelectedCatalogState struct {
		found         bool
		isRunning     bool
		swarmBusy     bool
		isSteward     bool
		stewardCatRev uint64
		projectID     string
	}
	selectedCatalogMemo := ui.NewMemo(func() chatSelectedCatalogState {
		if s == nil {
			return chatSelectedCatalogState{}
		}
		sid := selSig.Get()
		cat := catSig.Get()
		st := chatSelectedCatalogState{
			isSteward: stewardSelected(s, sid),
		}
		if st.isSteward {
			st.stewardCatRev = cat.rev
		}
		for i := range cat.threads {
			if cat.threads[i].ID == sid {
				st.found = true
				st.isRunning = cat.threads[i].IsRunning
				st.swarmBusy = cat.threads[i].SwarmBusy
				st.projectID = cat.threads[i].ProjectID
				break
			}
		}
		return st
	})

	type chatWatchKey struct {
		sel         string
		selectedCat chatSelectedCatalogState
		tlRev       uint64
		sending     bool
		dockPromo   bool
		sbW         float32
		sbClosed    bool
		inspOpen    bool
		inspW       float32
		w, h        float32
	}
	var sizeReader ui.Reader[ui.Size]
	if c != nil {
		sizeReader = c.Size()
	}
	watchChange(func() chatWatchKey {
		var key chatWatchKey
		if s != nil {
			key.sel = selSig.Get()
			key.selectedCat = selectedCatalogMemo.Get()
			key.tlRev = tlSig.Get().rev
			key.sending = compSig.Get().sending
			key.dockPromo = s.composerDockPromoArmed(key.sel)
			sb := sbSig.Get()
			key.sbW = sb.sidebarWidth
			key.sbClosed = sb.sidebarCollapsed
		}
		if inspTabsSig != nil {
			it := inspTabsSig.Get()
			key.inspOpen = it.open
			key.inspW = it.width
		}
		if sizeReader != nil {
			sz := sizeReader.Get()
			key.w, key.h = sz.Width, sz.Height
		}
		return key
	}, func(_, _ chatWatchKey) {
		if chatWatchApplyHook != nil {
			chatWatchApplyHook()
		}
		scrollAction := syncChatAnchorAndScroll(s)
		snap := buildChatRenderSnap(s)
		latestSnap = snap
		isDockedSig.Set(snap.dockDec.Docked)
		dockPromoteSig.Set(snap.dockDec.Promote)
		showBoardSig.Set(snap.showBoard)
		if snap.onlyChangedRowID != "" && slices.Equal(rowIDsSig.Peek(), snap.rowIDs) {
			if sig := rowSigs[snap.onlyChangedRowID]; sig != nil {
				if data, ok := snap.rowData(snap.onlyChangedRowID); ok {
					sig.Set(data)
				}
			}
		} else {
			for id, sig := range rowSigs {
				if data, ok := snap.rowData(id); ok {
					sig.Set(data)
				}
			}
			rowIDsSig.Set(snap.rowIDs)
		}
		timelineViewSig.Set(chatTimelineViewFromSnap(snap))
		applyChatScroll(s, scrollAction, scrollToEndLoop)
	})

	// 回合跳转快捷键：跳到上一个或下一个用户消息所在的 item。
	// ⌥⌘↑ 和 ⌥⌘↓ 已被 shortcuts.go 中的 previous-thread / next-thread 占用；
	// 依要求改用未被占用的快捷键 ⌃⌥↑ / ⌃⌥↓ (ui.Ctrl|ui.Alt 加 ui.KeyUp / ui.KeyDown)。
	ui.Shortcut(ui.Ctrl|ui.Alt, ui.KeyUp, func() {
		jumpToAdjacentUserMessage(s, currentChatTimelineItems(s, latestSnap.timelineItems), -1)
	})
	ui.Shortcut(ui.Ctrl|ui.Alt, ui.KeyDown, func() {
		jumpToAdjacentUserMessage(s, currentChatTimelineItems(s, latestSnap.timelineItems), 1)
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

	reserveSig := swarmFloatReserveSignal(s)
	reserveLeading := motionAnimateTo(func() float32 {
		return reserveSig.Get().leading
	}, DurSheet, motionEaseStandard)
	reserveTrailing := motionAnimateTo(func() float32 {
		return reserveSig.Get().trailing
	}, DurSheet, motionEaseStandard)

	isHero := ui.NewMemo(func() bool { return !isDockedSig.Get() })
	selectedIDMemo := ui.NewMemo(func() string {
		if selSig == nil {
			return ""
		}
		return selSig.Get()
	})

	type chatHeroPromptKey struct {
		selectedID          string
		isEmpty             bool
		isSteward           bool
		projectID           string
		projectName         string
		hasForwardedContext bool
		continuationLabel   string
		continuationTitle   string
		terminalSessionID   string
		terminalPreviewLen  int
	}
	heroPromptMemo := ui.NewMemo(func() chatHeroPromptKey {
		if s == nil {
			return chatHeroPromptKey{}
		}
		sid := selectedIDMemo.Get()
		if sid == "" {
			return chatHeroPromptKey{}
		}
		tl := tlSig.Get()
		cat := catSig.Get()
		empty := composerThreadEmpty(tl.messageCount, len(tl.resolvedPlans[sid]), len(tl.answeredQuestions[sid]))
		if !empty {
			return chatHeroPromptKey{selectedID: sid, isEmpty: false}
		}
		projName, projID := currentThreadProjectFromCatalog(cat, sid)
		fc, fcLoaded := s.loadedForwardedContext(sid)
		hasFwd := fcLoaded && strings.TrimSpace(fc.Content) != ""
		var contLabel, contTitle string
		if info, ok := continuationStartFor(s, sid); ok {
			contLabel, contTitle = info.Label, info.DisplayTitle
		}
		var termSessID string
		var termPrevLen int
		for _, th := range cat.threads {
			if th.ID == sid {
				termSessID = strings.TrimSpace(th.SessionID)
				break
			}
		}
		if termSessID != "" {
			s.mu.Lock()
			termPrevLen = len(s.terminalOriginPreview[sid])
			s.mu.Unlock()
		}
		return chatHeroPromptKey{
			selectedID:          sid,
			isEmpty:             true,
			isSteward:           stewardSelected(s, sid),
			projectID:           projID,
			projectName:         projName,
			hasForwardedContext: hasFwd,
			continuationLabel:   contLabel,
			continuationTitle:   contTitle,
			terminalSessionID:   termSessID,
			terminalPreviewLen:  termPrevLen,
		}
	})
	heroRunningMemo := ui.NewMemo(func() bool {
		if s == nil {
			return false
		}
		sid := selectedIDMemo.Get()
		return isThreadRunningInCatalog(catSig.Get().threads, sid)
	})

	type stewardStripKey struct {
		selectedID string
		boardRev   uint64
		wide       bool
	}
	stewardStripMemo := ui.NewMemo(func() stewardStripKey {
		if s == nil {
			return stewardStripKey{}
		}
		sid := selectedIDMemo.Get()
		if !stewardSelected(s, sid) {
			return stewardStripKey{}
		}
		if sizeReader != nil {
			_ = sizeReader.Get()
		}
		sb := sbSig.Get()
		_ = sb.sidebarWidth
		_ = sb.sidebarCollapsed
		if inspTabsSig != nil {
			_ = inspTabsSig.Get()
		}
		return stewardStripKey{
			selectedID: sid,
			boardRev:   tlSig.Get().stewardBoardRev,
			wide:       stewardBoardWide(chatAreaWidth(s)),
		}
	})

	type stewardBoardKey struct {
		selectedID string
		boardRev   uint64
	}
	stewardBoardKeyMemo := ui.NewMemo(func() stewardBoardKey {
		if s == nil {
			return stewardBoardKey{}
		}
		return stewardBoardKey{
			selectedID: selectedIDMemo.Get(),
			boardRev:   tlSig.Get().stewardBoardRev,
		}
	})

	type suggestionCardKey struct {
		kind       int
		threadID   string
		projectID  string
		forwardPct int
	}
	suggestionCardMemo := ui.NewMemo(func() suggestionCardKey {
		if s == nil {
			return suggestionCardKey{}
		}
		sid := selectedIDMemo.Get()
		if sid == "" {
			return suggestionCardKey{}
		}
		tl := tlSig.Get()
		cat := catSig.Get()
		comp := compSig.Get()
		_ = suggestDismissedSig.Get()
		_ = tl.rev
		_ = cat.rev
		var currentThread Thread
		var found bool
		for i := range cat.threads {
			if cat.threads[i].ID == sid {
				currentThread, found = cat.threads[i], true
				break
			}
		}
		if !found {
			return suggestionCardKey{}
		}
		used, limit, ok := currentThreadContextTokens(s, &currentThread)
		idle := time.Since(currentThread.UpdatedAt)
		if shouldOfferCompact(s.compactSuggestSession(), compactSuggestionDismissed(s, sid), used, limit, idle, comp.draft) {
			return suggestionCardKey{kind: 1, threadID: sid, projectID: currentThread.ProjectID}
		}
		running := currentThread.IsRunning || currentThread.SwarmBusy
		if ok && shouldOfferForward(forwardSuggestionDismissed(s, sid), running, used, limit, comp.draft) {
			return suggestionCardKey{
				kind:       2,
				threadID:   sid,
				projectID:  currentThread.ProjectID,
				forwardPct: int(math.Round(contextUsagePercent(used, limit))),
			}
		}
		return suggestionCardKey{threadID: sid}
	})

	ui.Row().Key("steward-chat-layout").Style(style.Grow(1), style.Height(style.Fill)).Children(func() {
		ui.Column().Key("chat-main").Style(style.Grow(1), style.Basis(0), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
			// 子代理面板停靠在聊天列两侧：先算出它们让出的宽度，再渲染面板（先于头部构建，避免浮窗覆盖标题栏下拉菜单）
			renderSwarmBeeFloats(s)

			// 会话头部：显示会话标题与项目动作
			renderChatHeader(s, initSnap.selectedID, ThreadUsage{}, sidebarVisibleProgress(s))
			ui.DynamicOn(selectedIDMemo.Get, func(tid string) {
				ui.Untrack(func() struct{} {
					renderStewardTaskBand(s, tid)
					return struct{}{}
				})
			})

			// 消息列表铺满主聊天区全宽（让滚动条始终贴主聊天区最右缘）；
			// 两侧为停靠子代理面板的让位下放到列表内边距与列内悬浮控件，聊天内容仍在剩余空间里居中。
			chatBody := ui.Column().Key("chat-body-container").
				Style(
					style.Grow(1),
					style.MinHeight(0),
					style.Width(style.Fill),
				).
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
				// Hero 空态时在 chatStage 上应用左右让位；Docked 态清零让时间线铺满主聊天区全宽（滚动条贴最右缘），
				// 列内控件与底部悬浮区各自按 swarmReserve 让位。
				chatStage := ui.Column().Key("chat-stage").Style(
					style.Grow(1),
					style.MinHeight(0),
					style.Width(style.Fill),
					style.Padding(func() style.Edges {
						if isDockedSig.Get() {
							return style.Pad(0)
						}
						return style.Pad(0, reserveTrailing.Get(), 0, reserveLeading.Get())
					}),
				)
				chatStage.Children(func() {
					// Hero 顶部区：空态时输入框垂直居中，上方展示审批与引导屏。
					ui.Show(isHero, func() {
						renderSwarmQuestionBanner(s)
						renderApproval(s)
						ui.Spacer()
						heroExit := motionTransition(
							ui.Transition{Animation: ui.Animation{Duration: composerHeroExitDuration, Ease: EaseOut}, Colors: true, Opacity: true},
							style.Attr{},
							style.Opacity(0),
						)
						ui.Column().Key("chat-hero-container").
							Style(style.Width(style.Fill), style.Align(style.Center), heroExit).
							Children(func() {
								ui.Column().Key("chat-new-thread-prompt").
									Style(style.Width(style.Fill), style.Align(style.Center)).
									Children(func() {
										ui.DynamicOn(heroPromptMemo.Get, func(k chatHeroPromptKey) {
											if !k.isEmpty || k.selectedID == "" {
												return
											}
											ui.Untrack(func() struct{} {
												// 转发/分叉出来的新会话还没有消息：改为展示来源引导卡片，不再显示通用的新会话引导。
												if !renderContinuationStartCard(s, k.selectedID) && !renderTerminalOriginCard(s, k.selectedID) {
													renderNewThreadPrompt(s, k.selectedID)
												}
												return struct{}{}
											})
										})
									})
								ui.Show(heroRunningMemo, func() {
									ui.DynamicOn(selectedIDMemo.Get, func(tid string) {
										renderRunningIndicator(runningIndicatorKey(tid) + "-row")
									})
								})
								// 总管会话还没开口时，输入框上方给三枚起步胶囊。
								renderStewardStarterCapsules(s)
								ui.DynamicOn(stewardStripMemo.Get, func(_ stewardStripKey) {
									ui.Untrack(func() struct{} {
										renderStewardFocusStrip(s, s.stewardBoardGroupsCached())
										return struct{}{}
									})
								})
							})
					})

					// Docked 停靠模式：有消息时时间线占满高度，底部卡片与输入框悬浮于其上。
					ui.Show(isDockedSig, func() {
						s.setChatBottomDockMetrics(0, ui.Rect{}, ui.Rect{}, ui.Rect{})
						timelineEnter := motionTransition(
							ui.Transition{Animation: ui.Animation{Duration: composerHeroExitDuration, Ease: EaseOut}, Colors: true, Opacity: true},
							style.Opacity(0),
							style.Attr{},
						)
						timeline := ui.Row().Key("timeline-container").
							Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Align(style.Stretch), timelineEnter)
						timelineEl = timeline

						anchorPadAnim := ui.NewAnimated(0, ui.Smooth)
						anchorPad := ui.NewSignal(float32(0))
						var listEl *ui.ListElement[string, string]

						timeline.Children(func() {
							listEl = ui.List(rowIDsSig, func(id string) string { return id }, func(id string, r ui.ListRow) {
								initial, ok := latestSnap.rowData(id)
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
								ui.Column().Style(style.Width(style.Fill)).Children(func() {
									mountTimelineRow(s, rowSig)
									// 锚定期间在末行底部垫出空白，把刚发出的消息顶到视口顶部；不改变 List 视口高度。
									ui.Box().Style(
										style.NoShrink(true),
										style.Height(func() float32 {
											if r.Index() != len(rowIDsSig.Get())-1 {
												return 0
											}
											return anchorPad.Get()
										}),
									)
								})
							})
							listEl.FollowEnd().HoldRow(func() (int, float32, bool) {
								if s != nil && s.chatHoldPlace.Swap(false) {
									listEl.HoldPlace()
								}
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
								Style(
									style.Grow(1),
									style.MinHeight(0),
									style.Padding(func() style.Edges {
										_ = paletteOf()
										dens := currentDensity(s)
										return style.Pad(dens.PadY, reserveTrailing.Get(), dens.PadY+dockHeightSig.Get(), reserveLeading.Get())
									}),
								)
							s.chatList.attach(listEl)
							ui.OnCleanup(func() {
								s.chatList.detach(listEl)
							})

							// 虚拟列表按行按需测量，平滑滚动到底过程中把目标续到最新 MaxY。
							ui.Effect(func() {
								if s.chatScroll == nil || !s.chatScroll.Scrolling() {
									return
								}
								y, maxY := s.chatScroll.Y(), s.chatScroll.MaxY()
								if reduceMotion() || listEl.AtEnd() || maxY-y <= chatJumpEndTolerance {
									// 取消滚动动画，并让虚拟列表按末行的实测高度落位。
									s.chatScroll.ScrollTo(0, math.MaxFloat32)
									s.chatList.ScrollToEnd()
								} else {
									s.chatScroll.ScrollTo(0, math.MaxFloat32, springGentle)
								}
							})

							// 每帧只用上一帧的布局判定一次。收口时在本帧布局前一起更新垫高和滚动请求。
							anchorLoop := ui.OnFrame(func(ui.Frame) bool {
								tv := timelineViewSig.Peek()
								var anchorRowTop float32
								if anchorID := s.chatAnchorRowID(); anchorID != "" {
									if el, ok := rowEls[anchorID]; ok && el.Valid() {
										if b := el.LayoutBounds(); b.H > 0 {
											anchorRowTop = b.Y
										}
									}
								}
								padTop := currentDensity(s).PadY
								chatAnchorMu.Lock()
								aBefore := getChatAnchorState(s)
								wasHolding, wasAnimating := aBefore.holding, aBefore.padAnimating
								chatAnchorMu.Unlock()
								s.applyChatAnchor(tv.selectedID, tv.items, anchorGeometry{
									rowTop:       anchorRowTop,
									listTop:      listEl.LayoutBounds().Y,
									padTop:       padTop,
									reduceMotion: reduceMotionPeek(),
									padSettled:   anchorPadAnim.Settled(),
								})
								chatAnchorMu.Lock()
								a := *getChatAnchorState(s)
								chatAnchorMu.Unlock()
								switch {
								case a.threadID == tv.selectedID && a.padHeld:
									anchorPad.Set(chatAnchorBottomPad)
								case a.threadID == tv.selectedID && a.padAnimating:
									if !wasAnimating {
										anchorPadAnim.Jump(0)
										anchorPadAnim.Set(a.padTarget)
									}
									anchorPad.Set(anchorPadAnim.Get())
								default:
									anchorPad.Set(0)
								}
								if a.holding != wasHolding {
									s.bumpChatAnchorSignal()
								}
								return a.threadID == tv.selectedID && a.holding && a.row >= 0 && !a.pinned
							})
							// 贴顶后帧循环会停止，滚动或时间线更新时要重新检查锚点。
							type anchorLoopState struct {
								holding             bool
								timeline            *chatTimelineView
								anchorRev           uint64
								scrollY, scrollMaxY float32
							}
							ui.Watch(func() anchorLoopState {
								tv := timelineViewSig.Get()
								state := anchorLoopState{
									holding:  s.chatAnchorHolding(tv.selectedID),
									timeline: tv,
								}
								if anchorSig != nil {
									state.anchorRev = anchorSig.Get()
								}
								if s.chatScroll != nil {
									state.scrollY = s.chatScroll.Y()
									state.scrollMaxY = s.chatScroll.MaxY()
								}
								return state
							}, func(state, _ anchorLoopState) {
								if state.holding {
									anchorLoop.Start()
								} else {
									anchorLoop.Stop()
									anchorPad.Set(0)
								}
							})

							// 迷你地图与会话内查找条留在主聊天列让位区间内，不被两侧子代理浮窗遮挡。
							ui.Box().Key("timeline-column-overlay").
								Style(
									style.Position(style.Absolute),
									style.Top(0),
									style.Bottom(0),
									style.Left(reserveLeading.Get),
									style.Right(reserveTrailing.Get),
								).
								PassThrough(true).
								Children(func() {
									// 时间线迷你地图在容器内绝对定位贴主聊天列右缘（浮窗左侧）、不占列表宽度
									renderTimelineMinimap(s, func() []minimapEntry {
										return buildMinimapEntries(timelineViewSig.Get().items)
									})
									// 会话内查找条浮在主聊天列右上角，横向让出迷你地图的宽度
									renderChatFindBar(s, func() chatFindSnapshot {
										tv := timelineViewSig.Get()
										return chatFindSnapshot{
											threadID: tv.selectedID,
											rev:      tv.rev,
											messages: tv.messages,
											items:    tv.items,
										}
									})
								})
						})

						// 跳到最新按钮浮在时间线右下，底部留白加上悬浮区高度，始终停在悬浮区上方。
						type jumpToLatestState struct {
							show   bool
							unread int
						}
						// 真机缩放和小数位移下，列表 AtEnd 的容差太小。
						scrolledToEnd := ui.NewMemo(func() bool {
							return s.chatScroll != nil && s.chatScroll.MaxY()-s.chatScroll.Y() <= chatJumpEndTolerance
						})
						jumpState := ui.NewMemo(func() jumpToLatestState {
							tv := timelineViewSig.Get()
							if anchorSig != nil {
								_ = anchorSig.Get()
							}
							atEnd := s.chatList.AtEnd() || scrolledToEnd.Get()
							u := s.observeTimelineUnread(tv.selectedID, tv.messages, atEnd || s.chatAnchorHolding(tv.selectedID))
							return jumpToLatestState{
								show:   shouldShowJumpToLatest(atEnd, -1) || u > 0,
								unread: u,
							}
						})
						ui.Show(func() bool { return jumpState.Get().show }, func() {
							ui.Box().Key("chat-jump-latest-wrap").
								Style(
									style.Position(style.Absolute),
									style.Right(func() float32 { return 24 + reserveTrailing.Get() }),
									style.Bottom(func() float32 { return 10 + dockHeightSig.Get() }),
									motionPopover(motionRiseOffset),
								).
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
											OnClick:     func() { s.jumpChatToLatest(s.chatSelectedThreadID()) },
										})
									})
								})
						})
					})

					dockMoveStyle := motionTransition(
						ui.Transition{Animation: composerDockTravelAnimation, Position: true},
						style.Attr{},
						style.Attr{},
					)
					dock := ui.Column().Key("chat-bottom-dock").PassThrough(true)
					dockMoving := dock.Transitioning()
					dock.Style(
						style.When(isDockedSig.Get, style.Of(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0))),
						style.When(func() bool { return isDockedSig.Get() && (dockPromoteSig.Get() || dockMoving.Get()) }, dockMoveStyle),
						style.When(func() bool { return !isDockedSig.Get() }, style.Of(style.Position(style.Relative), style.Width(style.Fill), motionFeedback())),
						style.Padding(func() style.Edges {
							if !isDockedSig.Get() {
								return style.Pad(0)
							}
							return style.Pad(0, reserveTrailing.Get(), 0, reserveLeading.Get())
						}),
					)
					dockEl = dock
					dock.Children(func() {
						ui.Show(isDockedSig, func() {
							// 审批卡片区域
							renderSwarmQuestionBanner(s)
							renderApproval(s)

							// 长会话压缩建议卡片：输入框上方（压缩卡片优先，避免与转发建议叠在一起）
							ui.DynamicOn(suggestionCardMemo.Get, func(k suggestionCardKey) {
								ui.Untrack(func() struct{} {
									if k.kind == 1 {
										renderCompactSuggestionCard(s, k.threadID)
									} else if k.kind == 2 {
										renderForwardSuggestionCard(s, k.threadID, false)
									}
									return struct{}{}
								})
							})

							// 总管会话的起步胶囊：用户还没开口时停在输入框上方，发出后条件不再满足自然消失。
							renderStewardStarterCapsules(s)
							ui.DynamicOn(stewardStripMemo.Get, func(_ stewardStripKey) {
								ui.Untrack(func() struct{} {
									renderStewardFocusStrip(s, s.stewardBoardGroupsCached())
									return struct{}{}
								})
							})
						})

						// 底部输入框区域（Hero 与 Docked 共用同一个节点，切换时不丢焦点）
						renderComposerWithDockPromotion(s, dockPromoteSig)
					})

					ui.Show(isHero, func() {
						ui.Spacer()
					})

					// 同步悬浮区测量高度：初次布局前 dockBounds.H 为 0，排一帧后经 postFileManagerUI 重读，
					// 避免 After(0) 在同一帧 runTimers 内直接写信号导致布局未执行而死循环。
					var dockMeasureCancel func()
					ui.OnCleanup(func() {
						if dockMeasureCancel != nil {
							dockMeasureCancel()
						}
					})
					ui.Effect(func() {
						_ = dockMeasureTick.Get()
						_ = rowIDsSig.Get()
						if s != nil {
							_ = tlSig.Get().rev
							_ = compSig.Get().rev
							sb := sbSig.Get()
							_ = sb.sidebarWidth
							_ = sb.sidebarCollapsed
						}
						var winH float32 = 1
						if sizeReader != nil {
							winH = sizeReader.Get().Height
						}
						if inspTabsSig != nil {
							_ = inspTabsSig.Get()
						}
						if !isDockedSig.Get() {
							if s.setChatBottomDockMetrics(0, ui.Rect{}, ui.Rect{}, ui.Rect{}) {
								postFileManagerUI(s, c, func() { dockHeightSig.Set(0) })
								s.invalidate()
							}
							if vpSig := s.timelineViewportSignal(); vpSig.Peek() != (ui.Rect{}) {
								postFileManagerUI(s, c, func() { vpSig.Set(ui.Rect{}) })
							}
							return
						}
						// 滑动结束时重测卡片收缩后的高度，供时间线保留底距。
						_ = dockMoving.Get()
						dockBounds := dockEl.Bounds()
						roundedDockH := float32(math.Round(float64(dockBounds.H)))
						var tlBounds ui.Rect
						if timelineEl.Valid() {
							tlBounds = timelineEl.Bounds()
						}
						listBounds := s.chatList.Bounds()
						if s.setChatBottomDockMetrics(roundedDockH, tlBounds, listBounds, dockBounds) {
							postFileManagerUI(s, c, func() { dockHeightSig.Set(roundedDockH) })
							s.invalidate()
						} else if dockBounds.H == 0 && c != nil && winH > 0 {
							if dockMeasureCancel != nil {
								dockMeasureCancel()
							}
							dockMeasureCancel = c.After(0, func() {
								postFileManagerUI(s, c, func() {
									if s != nil && s.isClosed() {
										return
									}
									dockMeasureTick.Set(dockMeasureTick.Peek() + 1)
								})
							})
						}
						netViewport := timelineNetViewportRect(tlBounds, listBounds, roundedDockH)
						if vpSig := s.timelineViewportSignal(); vpSig.Peek() != netViewport {
							postFileManagerUI(s, c, func() { vpSig.Set(netViewport) })
						}
					})
				})

				// 骨架层与拖文件覆盖层约束在主聊天列让位区间内，避免被子代理浮窗遮挡。
				ui.Box().Key("chat-body-column-overlay").
					Style(
						style.Position(style.Absolute),
						style.Top(0),
						style.Bottom(0),
						style.Left(reserveLeading.Get),
						style.Right(reserveTrailing.Get),
					).
					PassThrough(true).
					IgnoreInput(true).
					Children(func() {
						// D-18 骨架：历史加载时显示，数据到达后用 motionFast 淡出。
						// 它是绝对定位的 PassThrough 层，不参与布局，也不改变已有滚动位置。
						renderTimelineSkeletonLayer(s, initSnap.selectedID, len(initSnap.messages) > 0)
						// D-9 拖文件覆盖层：铺在时间线与输入区整块区域上方，不拦截拖放。
						renderComposerDropOverlay(s)
					})
			})
		})
		ui.Show(showBoardSig, func() {
			ui.DynamicOn(stewardBoardKeyMemo.Get, func(_ stewardBoardKey) {
				ui.Untrack(func() struct{} {
					renderStewardBoard(s, s.stewardBoardGroupsCached())
					return struct{}{}
				})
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
	s.evictThreadSnapshot(threadID) // 压缩会改写历史，旧快照作废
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

	ui.Column().Key("chat-compact-offer").Style(style.Width(style.Fill), style.Padding(Space3, Space7), style.Align(style.Center), motionCollapse()).PassThrough(true).Children(func() {
		ui.Column().Key("chat-compact-offer-card").
			Style(style.Align(style.End), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusXL), style.Padding(Space5), style.Gap(Space4)).
			Children(func() {
				ui.Text(locale.T("cmpChatCompactPrompt")).
					Style(style.FontSize(TypeBody), style.TextColor(style.Palette.TextMuted))

				ui.Row().Key("chat-compact-offer-actions").Style(style.Gap(Space3)).Children(func() {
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

	ui.Column().Key("chat-forward-offer").Style(style.Width(style.Fill), style.Padding(Space3, Space7), style.Align(style.Center)).PassThrough(true).Children(func() {
		ui.Column().Key("chat-forward-offer-card").
			Style(style.Align(style.End), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusXL), style.Padding(Space5), style.Gap(Space4)).
			Children(func() {
				ui.Text(locale.T("cmpChatContextUsedForward", "pct", int(math.Round(contextUsagePercent(used, limit))))).
					Style(style.FontSize(TypeBody), style.TextColor(style.Palette.TextMuted))

				ui.Row().Key("chat-forward-offer-actions").Style(style.Gap(Space3)).Children(func() {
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
	if newThreadPromptRenderHook != nil {
		newThreadPromptRenderHook()
	}
	c := ui.Current()
	if stewardSelected(s, selectedID) {
		renderStewardEmptyPrompt(s)
		return
	}
	projectName, projectID := currentThreadProject(s, selectedID)

	ui.Column().
		Style(style.Align(style.Center), style.Margin(0, 0, 22, 0)).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(style.Width(chatHeroAppIconSize), style.Height(chatHeroAppIconSize))
			} else {
				ui.Icon(IconBoxes()).
					Style(style.Width(chatHeroAppIconSize), style.Height(chatHeroAppIconSize), style.TextColor(style.Palette.TextMuted.Alpha(0.55)))
			}

			ui.Row().Key("chat-new-thread-question-"+selectedID).
				Style(style.Align(style.Center), style.Margin(20, 0, 0, 0)).
				Children(func() {
					if projectName == "" {
						ui.Text(locale.T("cmpChatWhatToBuild")).
							Style(style.FontSize(chatHeroFontSize), style.TextColor(style.Palette.Text), style.SingleLine(true))
						return
					}

					ui.Text(locale.T("cmpChatBuildInPrefix")).
						Style(style.FontSize(chatHeroFontSize), style.TextColor(style.Palette.Text), style.SingleLine(true))

					us := getChatUIState(s)
					projectOpen := ui.NewSignal(us.projectPopoverOpen)
					ui.Watch(projectOpen.Get, func(on, _ bool) {
						us.projectPopoverOpen = on
					})

					trigger := ui.ButtonBase().Key("chat-new-thread-project-btn-"+selectedID).
						Group().
						Label(locale.T("cmpChatSwitchProject")).
						Style(
							style.Padding(0),
							style.When(func() bool { return !reduceMotion() }, style.Of(
								motionPressStyle,
								style.Pose(style.Transform{Scale: 1}),
								style.Pressed(style.Scale(0.975)),
							)),
						).
						OnClick(func() {
							on := togglePopoverOpen(projectOpen)
							us.projectPopoverOpen = on
							if on {
								us.projectPopoverList.reset()
							}
						})
					trigger.Children(func() {
						ui.Text(projectName).
							Style(
								style.FontSize(chatHeroFontSize),
								style.TextColor(style.Palette.TextMuted),
								style.GroupHover(style.TextColor(style.Palette.Accent)),
								style.Underline(true),
								style.SingleLine(true),
							)
					})
					background := style.Palette.Inverse
					native := flyoutHostWindow(c) != nil
					appFlyoutPopover("chat-new-thread-project-popover", trigger, projectOpen, func() {
						us.projectPopoverOpen = false
					}, appFlyoutProps{Width: 320, Background: &background}, func() {
						renderProjectChoicesPopover(s, projectID, native, projectOpen)
					})

					ui.Text(locale.T("cmpChatBuildInSuffix")).
						Style(style.FontSize(chatHeroFontSize), style.TextColor(style.Palette.Text), style.SingleLine(true))
				})
		})
}

// renderStewardEmptyPrompt 是空的总管会话的引导屏：「{名字}在这儿」加一行能力说明，
// 下面接 renderStewardStarterCapsules 的起步胶囊。
func renderStewardEmptyPrompt(s *chatState) {
	nickname, _ := s.stewardIdentity()

	ui.Column().Key("chat-steward-empty-prompt").
		Style(style.Align(style.Center), style.Margin(0, 0, 22, 0)).
		Children(func() {
			// 应用图标（约 72pt）；解码失败时回退为品牌图标
			if bmp := appIconBitmap(); bmp != nil {
				ui.Image(bmp).Style(style.Width(chatHeroAppIconSize), style.Height(chatHeroAppIconSize))
			} else {
				ui.Icon(IconBoxes()).
					Style(style.Width(chatHeroAppIconSize), style.Height(chatHeroAppIconSize), style.TextColor(style.Palette.TextMuted.Alpha(0.55)))
			}

			ui.Text(locale.T("cmpChatStewardHere", "name", stewardName(nickname))).
				Style(style.FontSize(chatHeroFontSize), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Margin(20, 0, 0, 0))

			ui.Text(locale.T("cmpChatStewardCapabilities")).
				Style(style.FontSize(TypeProse), style.TextColor(style.Palette.TextMuted), style.MaxWidth(420), style.Margin(8, 0, 0, 0))
		})
}

// renderProjectChoicesPopover 渲染空态项目切换浮层：项目列表、添加项目与从 GitHub 克隆入口。
func renderProjectChoicesPopover(s *chatState, currentProjectID string, native bool, open *ui.Signal[bool]) {
	c := ui.Current()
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
		Style(style.Width(320), style.Padding(Space2), style.Gap(Space1)).
		Children(func() {
			searchList(searchListProps{
				Key:         "chat-new-thread-project",
				Label:       locale.T("cmpChatSearchProjects"),
				Placeholder: locale.T("cmpChatSelectProjectPlaceholder"),
				Empty:       locale.T("cmpChatNoMatchingProjects"),
				Items:       items,
				State:       listState,
				OnSelect: func(id string) {
					closeAppFlyoutPopover(c, "chat-new-thread-project-popover")
					if open != nil {
						open.Set(false)
					}
					switchEmptyThreadProject(s, id)
					s.invalidate()
				},
				OnDismiss: func() {
					closeAppFlyoutPopover(c, "chat-new-thread-project-popover")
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
				Style(style.Height(DividerWidth), style.Width(style.Fill), style.Background(style.Palette.Border), style.Margin(4, 4))

			menuRow(menuRowProps{
				Key:   "chat-new-thread-add-project-btn",
				Label: locale.T("cmpChatAddProjectEllipsis"),
				Icon:  IconPlus(),
				Title: locale.T("cmpChatAddProjectEllipsis"),
				OnClick: func() {
					closeAppFlyoutPopover(c, "chat-new-thread-project-popover")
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
				Style(
					style.Padding(Space2, Space3),
					style.Radius(RadiusSM),
					style.Width(style.Fill),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					style.When(func() bool { return !reduceMotion() }, style.Of(
						motionPressStyle,
						style.Pose(style.Transform{Scale: 1}),
						style.Pressed(style.Scale(0.975)),
					)),
				)
			cloneBtn.OnClick(func() {
				closeAppFlyoutPopover(c, "chat-new-thread-project-popover")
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
					Style(style.Gap(Space3), style.Align(style.Center)).
					Children(func() {
						ui.Icon(IconGitFork()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
						ui.Text(locale.T("cmpChatCloneGitHub")).
							Style(style.FontSize(TypeBody), style.TextColor(style.Palette.Text), style.SingleLine(true))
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

func timelineNetViewportRect(tlBounds, listBounds ui.Rect, dockH float32) ui.Rect {
	base := listBounds
	if base.H <= 0 {
		base = tlBounds
	}
	if base.H <= 0 {
		return ui.Rect{}
	}
	visTop := base.Y
	visBottom := max(visTop, base.Y+base.H-max(float32(0), dockH))
	return ui.Rect{X: base.X, Y: visTop, W: base.W, H: visBottom - visTop}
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
