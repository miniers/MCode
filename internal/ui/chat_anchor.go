package mcodeui

import (
	"math"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 发送后锚定：把刚发出的那条用户消息停在时间线视口顶部，回复在下方流入时视口不动。
// 先在列表底部垫出一屏空白，让锚点行停得住；再用 ScrollTo(row, Start, ui.Smooth) 平滑滑到顶部。
// 滑动期间回复行进入列表也不受影响：列表按行的 key 落位。
//
// 锚定只在“刚发出 → 回复到来”这段窗口里保持：期间关掉 FollowEnd，不再跟着最新一行跑。
// 用户手动滚动、点回到底部、切换会话，或者回复已经超过一屏时立刻解除，回到跟随到底。

// chatAnchorBottomPad 是锚定期间加在时间线列表底部的空白（点）。
// 锚点行就是最后一行时，下方没有空白就滚不到顶部。解除锚定时这块空白一并撤掉。
const chatAnchorBottomPad float32 = 1200

// anchorPinTries 是等待列表量到垫高、以及滑动结束后等待确认贴顶的帧数上限。
const anchorPinTries = 12

// anchorVisibleRowsFallback 是列表还没排过版时估算的可视行数（下一页判定用）。
const anchorVisibleRowsFallback = 12

// anchorPinTolerance 是“贴顶”的判定余量：列表把刚好压到上沿的那一行也算在可见范围内，
// 行距比列表上内距小的时候锚点行上面那一行会当首行报出来，这时仍算已经贴顶。
const anchorPinTolerance = 1

// chatAnchor 维护一个会话的锚定状态。
type chatAnchor struct {
	threadID  string // 所属会话
	messageID string // 锚定的用户消息 ID；解除后保留，避免同一帧内反复重建
	row       int    // 锚点行的下标，-1 表示还没算出来
	// lead 是锚点行正上方连续的占位行数（子线程胶囊行、派发占位行，没有子线程时高度为 0），
	// 贴顶判定要把它们一并当作余量：这些行看不见，列表把它们算进可见范围也不算漏出内容。
	lead    int
	holding bool // 是否正在保持锚定
	pending bool // 已确定锚点消息，但还没出现在时间线条目里
	pinned  bool // 是否已经停在锚点行顶部
	tries   int  // 当前这一步已经等了几帧
	// sendWindow 记下“刚发出消息”的窗口是否还在：后端的权威摘要会先撤掉乐观运行标记，
	// 用户消息往往在其后的一帧才进列表，只看当帧的 sending/乐观标记会错过建锚时机。
	sendWindow bool

	padded  bool // 底部空白已垫出，保持到解除锚定
	gliding bool // 已下发滚到顶部的请求
	revSig  *ui.Signal[uint64]
	revSeq  uint64
}

// release 解除锚定；保留 messageID，这样同一条消息不会在下一帧又被锚定一次。
func (a *chatAnchor) release() {
	a.row = -1
	a.lead = 0
	a.holding = false
	a.pending = false
	a.pinned = false
	a.tries = 0
	a.sendWindow = false
	a.padded = false
	a.gliding = false
}

func (a *chatAnchor) reset(threadID string) {
	*a = chatAnchor{threadID: threadID, row: -1, revSig: a.revSig, revSeq: a.revSeq}
}

var (
	chatAnchorMu     sync.Mutex
	chatAnchorStates = make(map[*chatState]*chatAnchor)
)

// getChatAnchorState 获取或初始化会话的锚定状态，调用方需持有 chatAnchorMu。
func getChatAnchorState(s *chatState) *chatAnchor {
	a, ok := chatAnchorStates[s]
	if !ok {
		a = &chatAnchor{}
		chatAnchorStates[s] = a
	}
	return a
}

// anchorArmed 判断这一帧是否处在“刚发出消息”的窗口里：
// 请求还在发送中，或者乐观运行标记还在（消息常常先于 sending 复位到达）。
func anchorArmed(sending, optimisticRunning bool) bool {
	return sending || optimisticRunning
}

// armChatAnchor 在真正发出消息之前直接记下“刚发出”的窗口，调用方无需持有 chatAnchorMu。
// 只靠渲染帧探测 sending/乐观运行标记并不可靠：发送请求可能在渲染出一帧之前就返回，
// 后端的权威摘要又会撤掉乐观运行标记，这个窗口就再也建不起来了（锁顺序与
// syncChatAnchorLocked 一致，允许在持有 s.mu 时调用）。
func (s *chatState) armChatAnchor(selectedThreadID string) {
	if s == nil || selectedThreadID == "" {
		return
	}
	chatAnchorMu.Lock()
	defer chatAnchorMu.Unlock()
	a := getChatAnchorState(s)
	if a.threadID != selectedThreadID {
		// 切了会话：上一个会话的锚定直接作废，只留下这次的发送窗口。
		a.reset(selectedThreadID)
	}
	a.sendWindow = true
}

// latestUserMessageID 取消息列表里最后一条用户消息的 ID，没有时返回空串。
func latestUserMessageID(msgs []Message) string {
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Role == "user" && msgs[i].ID != "" {
			return msgs[i].ID
		}
	}
	return ""
}

// anchorRowIndex 找出这条消息对应的时间线条目下标，找不到返回 -1。
func anchorRowIndex(items []timelineItem, messageID string) int {
	if messageID == "" {
		return -1
	}
	for i, item := range items {
		if item.id == messageID || item.msg.ID == messageID {
			return i
		}
	}
	return -1
}

// anchorPlaceholderItem 判断这个时间线条目是不是高度为 0 的占位行：子线程胶囊行
// （没有子线程时不渲染）和派发占位行（派单块写完、子代理还没出现时也不渲染）。
func anchorPlaceholderItem(item timelineItem) bool {
	return item.kind == timelineItemSwarmCapsules || item.kind == timelineItemSwarmDispatch
}

// anchorLeadPlaceholders 从 row-1 往上数连续的占位行，遇到第一个非占位行就停。
func anchorLeadPlaceholders(items []timelineItem, row int) int {
	lead := 0
	for i := row - 1; i >= 0 && i < len(items); i-- {
		if !anchorPlaceholderItem(items[i]) {
			break
		}
		lead++
	}
	return lead
}

// anchorShouldRelease 判断锚点是否已经离末尾太远：下方内容超过一屏后停在这里就看不到新东西了，
// 这时应当解除锚定并回到底部跟随。
func anchorShouldRelease(anchorRow, lastItem, visibleRows int) bool {
	if anchorRow < 0 || lastItem < 0 {
		return false
	}
	if visibleRows <= 0 {
		visibleRows = anchorVisibleRowsFallback
	}
	return lastItem-anchorRow > visibleRows
}

// pinnedAtTop 判断锚点行是否已经停在视口顶部（允许上面漏出 anchorPinTolerance 行），
// lastVisible 要盖住锚点行。锚点行上方那串占位行高度为 0，允许它们一起当余量：
// 以 row-a.lead 为基准，可见首行落在它附近就算已经贴顶。
func (a *chatAnchor) pinnedAtTop(firstVisible, lastVisible, row int) bool {
	base := row - a.lead
	return firstVisible >= base-anchorPinTolerance && firstVisible <= row && lastVisible >= row
}

// scrolledByUser 判断用户是否自己滚走了：停稳之后可见首行离开了锚点行
// （锚点行上方的占位行同样算作余量）。
func (a *chatAnchor) scrolledByUser(firstVisible int) bool {
	base := a.row - a.lead
	return firstVisible < base-anchorPinTolerance || firstVisible > a.row+anchorPinTolerance
}

// syncChatAnchorLocked 在渲染前更新锚定状态，返回这一帧是否保持锚定（保持时列表底部要垫空白）。
// 调用方必须持有 s.mu：这里读 sending、乐观运行标记与消息列表。enabled 为假（设置里关掉
// 「发送后置顶消息」）时解除锚定并把 messageID 记成当前最新用户消息，之后重新打开开关
// 不会把旧消息补锚定一次。
func (s *chatState) syncChatAnchorLocked(selectedThreadID string, enabled bool) bool {
	if s == nil {
		return false
	}
	chatAnchorMu.Lock()
	defer chatAnchorMu.Unlock()
	a := getChatAnchorState(s)
	if a.threadID != selectedThreadID {
		// 切了会话：上一个会话的锚定直接作废。
		a.reset(selectedThreadID)
	}
	// 计划沿用同一套垫高、贴顶和减少动效逻辑，避免与发送锚定同时争夺滚动。
	for _, approval := range s.approvals {
		if approval.Kind != ApprovalKindPlan || approval.RequestID == "" ||
			(approval.ThreadID != "" && approval.ThreadID != selectedThreadID) {
			continue
		}
		key := pendingPlanCardID(approval.RequestID)
		if s.planAnchorSeen == nil {
			s.planAnchorSeen = make(map[string]bool)
		}
		if !s.planAnchorSeen[approval.RequestID] {
			s.planAnchorSeen[approval.RequestID] = true
			a.reset(selectedThreadID)
			a.messageID = key
			a.holding = true
		}
		if a.messageID == key {
			return a.holding
		}
	}
	if !enabled {
		// 关掉开关：撤掉锚定并吞掉发送窗口，把 messageID 推进到最新一条用户消息，
		// 这样重新打开开关也不会把已经发出去的旧消息补锚定到顶部。
		a.release()
		a.messageID = latestUserMessageID(s.messages)
		return false
	}
	armed := anchorArmed(s.sending, s.optimisticRunning[selectedThreadID])
	if armed {
		// 发送窗口一旦出现就记住：onWatchUpdate 收到后端摘要时会撤掉乐观运行标记，
		// sending 也在发送请求返回后立刻复位，回推的用户消息通常晚于这两者到列表。
		a.sendWindow = true
	}
	latest := latestUserMessageID(s.messages)
	// 只锁“刚发出去、还没被回复顶下去”的那一条：发送请求还在路上时列表末尾可能仍是
	// 上一条回复，这时锚定最新一条用户消息会把视口往上拽，得等乐观消息落到末尾再说。
	lastID := ""
	if n := len(s.messages); n > 0 {
		lastID = s.messages[n-1].ID
	}
	if a.sendWindow && latest != "" && latest == lastID && latest != a.messageID {
		// 新的用户消息：重新建锚点，顶对齐在 applyChatAnchor 里下发。
		a.messageID = latest
		a.row = -1
		a.holding = true
		a.pending = true
		a.pinned = false
		a.tries = 0
		a.sendWindow = false
		// 上一段锚定可能还留着垫高：清掉后新消息先停在底部，再从底部平滑滑上去。
		a.padded = false
		a.gliding = false
	}
	if a.holding && a.pending && latest == a.messageID {
		// 消息已经落到本地列表里，可以锚定了。
		a.pending = false
	}
	if a.holding && !a.pending && latest != a.messageID {
		// 锚点已经不是最新一条用户消息（消息被重新加载、或者用户又发了一条还没到）：
		// 保持就没有意义了，交还给跟随到底。
		a.release()
	}
	return a.holding
}

// applyChatAnchor 在每帧布局前推进锚定：先垫出底部空白，下一帧滑到锚点行；贴顶之后只观察是否需要解除，
// 不再干预用户的滚动。scrolling 表示列表的滑动还在进行，padReady 表示列表已经量到垫高。
func (s *chatState) applyChatAnchor(selectedThreadID string, items []timelineItem, scrolling, padReady, reduceMotion bool) {
	if s == nil || selectedThreadID == "" {
		return
	}
	chatAnchorMu.Lock()
	defer chatAnchorMu.Unlock()
	a := getChatAnchorState(s)
	if a.threadID != selectedThreadID || !a.holding || a.pending || a.messageID == "" {
		return
	}
	row := anchorRowIndex(items, a.messageID)
	if row < 0 {
		return
	}
	first, last := s.chatList.Visible()
	visibleRows := anchorVisibleRowsFallback
	if last > first {
		visibleRows = last - first
	}
	if a.pinned && anchorShouldRelease(row, len(items)-1, visibleRows) {
		// 回复已经超过一屏：停在这里看不到新内容，直接回到底部跟随。
		a.release()
		s.chatList.SetFollowEnd(true)
		s.chatList.ScrollToEnd()
		return
	}
	// 锚点行上方可能有连续的空占位行（子线程胶囊行、派发占位行）：它们高度为 0，
	// 却会把可见首行顶到更上面，先数出来交给贴顶判定当余量。
	a.lead = anchorLeadPlaceholders(items, row)
	switch {
	case a.gliding && scrolling:
		a.row = row
	case a.gliding && a.pinnedAtTop(first, last-1, row):
		// 已经停在锚点行顶部：记下行号，之后只等用户滚动或回复满屏。
		a.pinned = true
		a.row = row
		a.tries = 0
	case a.pinned && a.scrolledByUser(first), a.tries >= anchorPinTries:
		// 停稳后离开锚点行，或滑动结束却没有贴顶：用户自己滚走了，解除锚定但不强行回到底部
		// （这里不能 ScrollToEnd，否则会把用户刚滚到的位置又拽回末尾）。
		a.release()
		s.chatList.followEnd = true
	case !a.padded:
		// 垫高和停止跟随同时下发，画面不动。
		a.row = row
		a.padded = true
		s.chatList.SetFollowEnd(false)
		if l := s.chatList.list; l != nil {
			l.HoldPlace()
		}
	case !a.gliding && (padReady || reduceMotion):
		// 列表按已量到的内容高度截断滑动终点，要等垫高计入后再滑。
		a.row = row
		a.tries = 0
		a.gliding = true
		if reduceMotion {
			s.chatList.ScrollTo(row, style.Start)
		} else {
			s.chatList.ScrollTo(row, style.Start, ui.Smooth)
		}
	default:
		a.row = row
		a.tries++
	}
}

// chatAnchorHolding 判断这个会话当前是否处于锚定状态。
func (s *chatState) chatAnchorHolding(selectedThreadID string) bool {
	if s == nil {
		return false
	}
	chatAnchorMu.Lock()
	defer chatAnchorMu.Unlock()
	a := getChatAnchorState(s)
	return a.threadID == selectedThreadID && a.holding
}

// chatSelectedThreadID 读当前选中的会话 ID。时间线渲染期调用：这里短暂持锁，
// 避免和发送协程并发读写同一个字段。
func (s *chatState) chatSelectedThreadID() string {
	if s == nil {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedThreadID
}

// chatJumpEndTolerance 是跳到最新时可以直接收口的剩余距离（DIP）。
const chatJumpEndTolerance float32 = 0.5

// jumpChatToLatest 回到时间线最新处：清空未读并解除锚定后，减少动效时直接到底，
// 否则平滑滚到底；「跳到最新」按钮与同名快捷键共用这一条路径。
func (s *chatState) jumpChatToLatest(selectedThreadID string) {
	if s == nil || selectedThreadID == "" {
		return
	}
	s.clearTimelineUnread(selectedThreadID)
	if reduceMotionPeek() {
		s.releaseChatAnchor(selectedThreadID, true)
		return
	}
	s.clearChatAnchor(selectedThreadID)
	// 保留跟随模式；调用 FollowEnd() 会立即滚到底。
	s.chatList.followEnd = true
	if l := s.chatList.list; l != nil {
		l.HoldPlace()
	}
	s.chatScroll.ScrollTo(0, math.MaxFloat32, springGentle)
}

func (s *chatState) chatAnchorSignal() *ui.Signal[uint64] {
	if s == nil {
		return ui.NewSignal(uint64(0))
	}
	chatAnchorMu.Lock()
	a := getChatAnchorState(s)
	if a.revSig == nil {
		a.revSig = ui.NewSignal(a.revSeq)
	}
	sig := a.revSig
	chatAnchorMu.Unlock()
	return sig
}

func (s *chatState) bumpChatAnchorSignal() {
	if s == nil {
		return
	}
	chatAnchorMu.Lock()
	a := getChatAnchorState(s)
	sig := a.revSig
	if sig == nil {
		chatAnchorMu.Unlock()
		return
	}
	a.revSeq++
	seq := a.revSeq
	chatAnchorMu.Unlock()
	postFileManagerUI(s, nil, func() {
		if s.isClosed() {
			return
		}
		sig.Set(seq)
	})
}

// releaseChatAnchor 解除锚定并恢复跟随；toEnd 为真时顺手直接滚到底。
func (s *chatState) clearChatAnchor(selectedThreadID string) {
	chatAnchorMu.Lock()
	a := getChatAnchorState(s)
	if a.threadID == selectedThreadID {
		a.release()
	}
	chatAnchorMu.Unlock()
	s.bumpChatAnchorSignal()
}

func (s *chatState) releaseChatAnchor(selectedThreadID string, toEnd bool) {
	if s == nil {
		return
	}
	s.clearChatAnchor(selectedThreadID)
	if toEnd {
		s.chatList.ScrollToEnd()
		return
	}
	// 解除锚定后保留当前位置。用户滚到底时，列表会恢复跟随。
	s.chatList.followEnd = true
}

// timelineEstimatedRowHeight 是还没测量的时间线行的典型高度。必须显式设置：否则 mygo 用已测量行的平均值估算，
// 锚定垫高的末行会把平均值拉高，滑动途中目标随之漂移、画面滑空。
const timelineEstimatedRowHeight float32 = 80
