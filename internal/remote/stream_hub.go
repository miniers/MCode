package remote

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"time"

	"mcode/internal/remote/wire"
)

// rawFrameConn 允许 StreamHub 将已序列化的 JSON-RPC 通知帧直接复用发送给多个远程连接。
type rawFrameConn interface {
	NotifyRaw(frame []byte) error
}

// directLocalConn 标记同进程桌面直连通道，无需为了本地投递提前执行 JSON 编码。
type directLocalConn interface {
	IsDirectLocal() bool
}

func isDirectLocalConn(c Conn) bool {
	dc, ok := c.(directLocalConn)
	return ok && dc.IsDirectLocal()
}

// maxThreadEventFrameBytes 是单帧上限，单帧超过 512KB 时改发 resync。
const maxThreadEventFrameBytes = 512 * 1024

// maxThreadEventJournal 是每个会话保留的近期事件上限，供断线重连按序号补发。
const maxThreadEventJournal = 512

// StreamHubOptions 配置事件发布中心的聚合参数。
type StreamHubOptions struct {
	Interval time.Duration
}

type journalEntry struct {
	event     wire.ThreadEvent
	frameSize int
}

type threadState struct {
	deliverMu    sync.Mutex
	runID        string
	sequence     int
	subscribers  map[Conn]struct{}
	journal      []journalEntry
	journalBytes int

	// 待发缓冲状态
	hasPending    bool
	msgOrder      []string
	messages      map[string]wire.ThreadMessage
	removedOrder  []string
	removedSet    map[string]struct{}
	pendingThread wire.ThreadSummary

	// timer/observed* 记录送达与合并状态；observedSwarmBusy 让 SwarmBusy 的切换也立即送达观察者，
	// observedBackgroundTasks 让后台任务计数在 0 与非 0 之间切换时立即送达，侧边栏的「后台」标记才能跟上。
	timer                   *time.Timer
	observed                bool
	observedRunning         bool
	observedSwarmBusy       bool
	observedBackgroundTasks int
	observedSummary         wire.ThreadSummary
}

func ptrStringEqual(a, b *string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func autoRetryEqual(a, b *wire.ThreadAutoRetry) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// threadSummaryEqual 判断两份线程摘要是否等价（零反射手写比较）。
func threadSummaryEqual(a, b wire.ThreadSummary) bool {
	return a.ID == b.ID &&
		a.ProjectID == b.ProjectID &&
		a.Title == b.Title &&
		a.Provider == b.Provider &&
		ptrStringEqual(a.Model, b.Model) &&
		ptrStringEqual(a.Effort, b.Effort) &&
		a.Account == b.Account &&
		a.IsRunning == b.IsRunning &&
		a.IsArchived == b.IsArchived &&
		a.IsPinned == b.IsPinned &&
		a.IsDormant == b.IsDormant &&
		a.HasUnread == b.HasUnread &&
		a.Attention == b.Attention &&
		ptrStringEqual(a.LastActivityText, b.LastActivityText) &&
		a.LastErrorText == b.LastErrorText &&
		autoRetryEqual(a.AutoRetry, b.AutoRetry) &&
		a.Section == b.Section &&
		a.OrderKey == b.OrderKey &&
		a.UpdatedAt == b.UpdatedAt &&
		ptrStringEqual(a.LastUserMessageAt, b.LastUserMessageAt) &&
		ptrStringEqual(a.LastStatus, b.LastStatus) &&
		a.HasPendingRequest == b.HasPendingRequest &&
		ptrStringEqual(a.TaskID, b.TaskID) &&
		ptrStringEqual(a.GoalID, b.GoalID) &&
		a.RuntimeMode == b.RuntimeMode &&
		a.InteractionMode == b.InteractionMode &&
		a.Persona == b.Persona &&
		a.ContextUsedTokens == b.ContextUsedTokens &&
		a.ContextWindow == b.ContextWindow &&
		a.AIDurationMs == b.AIDurationMs &&
		a.TotalDurationMs == b.TotalDurationMs &&
		a.LastTurnCostUSD == b.LastTurnCostUSD &&
		a.UsageInputTokens == b.UsageInputTokens &&
		a.UsageCachedTokens == b.UsageCachedTokens &&
		a.FastMode == b.FastMode &&
		ptrStringEqual(a.SpeedTier, b.SpeedTier) &&
		a.WorktreeRequested == b.WorktreeRequested &&
		a.SwarmEnabled == b.SwarmEnabled &&
		ptrStringEqual(a.SwarmPairID, b.SwarmPairID) &&
		a.SwarmBeeTiers == b.SwarmBeeTiers &&
		a.SwarmMode == b.SwarmMode &&
		ptrStringEqual(a.SwarmBeesProvider, b.SwarmBeesProvider) &&
		ptrStringEqual(a.SwarmBeesModel, b.SwarmBeesModel) &&
		ptrStringEqual(a.SwarmBeesEffort, b.SwarmBeesEffort) &&
		ptrStringEqual(a.SwarmBeesAccount, b.SwarmBeesAccount) &&
		a.IsProvisional == b.IsProvisional &&
		ptrStringEqual(a.ParentThreadID, b.ParentThreadID) &&
		a.IsHelper == b.IsHelper &&
		a.IsSteward == b.IsSteward &&
		ptrStringEqual(a.ForkedFromThreadID, b.ForkedFromThreadID) &&
		ptrStringEqual(a.ForkedFromMessageID, b.ForkedFromMessageID) &&
		a.SwarmBusy == b.SwarmBusy &&
		a.BackgroundTasks == b.BackgroundTasks &&
		(a.MCPDisabled == nil) == (b.MCPDisabled == nil) &&
		slices.Equal(a.MCPDisabled, b.MCPDisabled) &&
		a.AgentSessionID == b.AgentSessionID
}

// estimateThreadEventBytes 估算 ThreadEvent JSON 通知帧大小的保守上界（不含 JSON 编码）。
// 仅在消息文本未触发大帧阈值时用于跳过无远程订阅者的 json.Marshal；估算值在接近阈值时
// 会触发精确 json.Marshal 核验。
func estimateThreadEventBytes(ev wire.ThreadEvent) int {
	n := 512 + len(ev.ThreadID) + len(ev.RunID) + len(ev.Payload.Thread.Title) + len(ev.Payload.Thread.LastErrorText)
	for _, m := range ev.Payload.Messages {
		n += 256 + len(m.ID) + len(m.Text)*2
		if m.ToolInput != nil {
			n += len(*m.ToolInput) * 2
		}
		for _, md := range m.Media {
			n += 128 + len(md.ID) + len(md.Name) + len(md.MimeType)
		}
	}
	for _, id := range ev.Payload.RemovedMessageIDs {
		n += 32 + len(id)
	}
	return n
}

func (s *threadState) merge(messages []wire.ThreadMessage, removedIDs []string, thread wire.ThreadSummary) {
	if s.messages == nil {
		s.messages = make(map[string]wire.ThreadMessage)
	}
	if s.removedSet == nil {
		s.removedSet = make(map[string]struct{})
	}

	for _, m := range messages {
		// 先 remove 后 upsert：从 removed 中删除
		if _, ok := s.removedSet[m.ID]; ok {
			delete(s.removedSet, m.ID)
			for i, id := range s.removedOrder {
				if id == m.ID {
					s.removedOrder = append(s.removedOrder[:i], s.removedOrder[i+1:]...)
					break
				}
			}
		}
		// 后到的覆盖先到的，保留首次出现的顺序
		if _, ok := s.messages[m.ID]; !ok {
			s.msgOrder = append(s.msgOrder, m.ID)
		}
		s.messages[m.ID] = m
	}

	for _, id := range removedIDs {
		// 先 upsert 后 remove：从 messages 中删除，保留在 removed 中
		if _, ok := s.messages[id]; ok {
			delete(s.messages, id)
			for i, mid := range s.msgOrder {
				if mid == id {
					s.msgOrder = append(s.msgOrder[:i], s.msgOrder[i+1:]...)
					break
				}
			}
		}
		// 去重加入 removedOrder
		if _, ok := s.removedSet[id]; !ok {
			s.removedSet[id] = struct{}{}
			s.removedOrder = append(s.removedOrder, id)
		}
	}

	s.pendingThread = thread
	s.hasPending = true
}

func (s *threadState) clearBuffer() {
	s.hasPending = false
	s.msgOrder = nil
	s.messages = nil
	s.removedOrder = nil
	s.removedSet = nil
	s.pendingThread = wire.ThreadSummary{}
	if s.timer != nil {
		s.timer.Stop()
		s.timer = nil
	}
}

type hubObserverItem struct {
	id int
	fn func(threadID, method string, params any)
}

type hubBeforeFlushItem struct {
	id int
	fn func(threadID string)
}

// StreamHub 管理所有会话的实时流式事件发布、聚合与订阅分发。
type StreamHub struct {
	mu          sync.Mutex
	interval    time.Duration
	threads     map[string]*threadState
	closed      bool
	observer    func(threadID, method string, params any)
	observers   []hubObserverItem
	nextObsID   int
	beforeFlush []hubBeforeFlushItem
	nextBFID    int
	// fillViews 在事件发往远程连接前补上工具识别结果，构造后端时设置一次。
	fillViews func(threadID string, msgs []wire.ThreadMessage)
}

// AddBeforeFlush 注册 Flush 前置钩子（例如刷新后端增量文本缓冲），返回注销函数。
// 回调总是在释放 h.mu 之后执行，避免锁序冲突。
func (h *StreamHub) AddBeforeFlush(fn func(threadID string)) (remove func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	id := h.nextBFID
	h.nextBFID++
	h.beforeFlush = append(h.beforeFlush, hubBeforeFlushItem{id: id, fn: fn})
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, item := range h.beforeFlush {
			if item.id == id {
				h.beforeFlush = append(h.beforeFlush[:i], h.beforeFlush[i+1:]...)
				break
			}
		}
	}
}

// AddObserver 注册一个事件观察者，返回注销函数。
func (h *StreamHub) AddObserver(fn func(threadID, method string, params any)) (remove func()) {
	h.mu.Lock()
	defer h.mu.Unlock()

	id := h.nextObsID
	h.nextObsID++
	h.observers = append(h.observers, hubObserverItem{id: id, fn: fn})

	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, item := range h.observers {
			if item.id == id {
				h.observers = append(h.observers[:i], h.observers[i+1:]...)
				break
			}
		}
	}
}

func (h *StreamHub) setFillViews(fn func(threadID string, msgs []wire.ThreadMessage)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fillViews = fn
}

// SetObserver 设置事件中心的全局观察者回调函数。
func (h *StreamHub) SetObserver(fn func(threadID, method string, params any)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.observer = fn
}

// NewStreamHub 构建并初始化 StreamHub。
func NewStreamHub(opts StreamHubOptions) *StreamHub {
	interval := opts.Interval
	if interval <= 0 {
		interval = 16 * time.Millisecond
	}
	return &StreamHub{
		interval: interval,
		threads:  make(map[string]*threadState),
	}
}

func (h *StreamHub) getOrCreateThreadLocked(threadID string) *threadState {
	st, ok := h.threads[threadID]
	if !ok {
		st = &threadState{
			subscribers: make(map[Conn]struct{}),
		}
		h.threads[threadID] = st
	}
	return st
}

// SubscribeFrom 登记连接对指定会话的订阅，并在同一把锁内判断是否可按序号补发。
// 当 runID 非空且匹配当前 run、after 合法、journal 能覆盖 (after, st.sequence]，且待补发事件帧字节总和不超过 maxThreadEventFrameBytes 时返回 ok=true 与按序号升序的事件副本；
// 否则 ok=false，replay 为 nil。
func (h *StreamHub) SubscribeFrom(c Conn, threadID, runID string, after int) (curRunID string, seq int, replay []wire.ThreadEvent, ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()

	st := h.getOrCreateThreadLocked(threadID)
	st.subscribers[c] = struct{}{}
	curRunID = st.runID
	seq = st.sequence

	if runID == "" || runID != st.runID || after < 0 || after > st.sequence {
		return curRunID, seq, nil, false
	}
	if after == st.sequence {
		return curRunID, seq, nil, true
	}
	if len(st.journal) == 0 {
		return curRunID, seq, nil, false
	}
	firstSeq := st.journal[0].event.Sequence
	lastSeq := st.journal[len(st.journal)-1].event.Sequence
	if firstSeq > after+1 || lastSeq != st.sequence {
		return curRunID, seq, nil, false
	}

	startIdx := (after + 1) - firstSeq
	if startIdx < 0 || startIdx >= len(st.journal) || st.journal[startIdx].event.Sequence != after+1 {
		return curRunID, seq, nil, false
	}

	entries := st.journal[startIdx:]
	totalBytes := 0
	for _, entry := range entries {
		totalBytes += entry.frameSize
		if totalBytes > maxThreadEventFrameBytes {
			return curRunID, seq, nil, false
		}
	}

	replay = make([]wire.ThreadEvent, len(entries))
	for i, entry := range entries {
		replay[i] = cloneThreadEvent(entry.event)
	}
	return curRunID, seq, replay, true
}

func cloneThreadEvent(ev wire.ThreadEvent) wire.ThreadEvent {
	if ev.Payload.Messages != nil {
		msgs := make([]wire.ThreadMessage, len(ev.Payload.Messages))
		copy(msgs, ev.Payload.Messages)
		ev.Payload.Messages = msgs
	}
	if ev.Payload.RemovedMessageIDs != nil {
		removed := make([]string, len(ev.Payload.RemovedMessageIDs))
		copy(removed, ev.Payload.RemovedMessageIDs)
		ev.Payload.RemovedMessageIDs = removed
	}
	return ev
}

// Subscribe 登记连接对指定会话的订阅，并在同一把锁内返回当前水位。
// 若会话从没开始过 run，返回空 runID 与 0。
func (h *StreamHub) Subscribe(c Conn, threadID string) (runID string, sequence int) {
	runID, sequence, _, _ = h.SubscribeFrom(c, threadID, "", 0)
	return runID, sequence
}

// Unsubscribe 取消连接对指定会话的订阅。
func (h *StreamHub) Unsubscribe(c Conn, threadID string) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if st, ok := h.threads[threadID]; ok {
		delete(st.subscribers, c)
	}
}

// IsSubscribed 返回连接当前是否订阅了至少一个会话。
func (h *StreamHub) IsSubscribed(c Conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, st := range h.threads {
		if _, ok := st.subscribers[c]; ok {
			return true
		}
	}
	return false
}

// HasSubscribers 返回指定会话当前是否有订阅者。
func (h *StreamHub) HasSubscribers(threadID string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()

	st, ok := h.threads[threadID]
	return ok && len(st.subscribers) > 0
}

// RemoveConn 从所有会话中移除该连接。
func (h *StreamHub) RemoveConn(c Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()

	for _, st := range h.threads {
		delete(st.subscribers, c)
	}
}

// BeginRun 生成新 runID（UUID v4 格式），把 sequence 置 0，丢弃旧 run 未发出的缓冲，并返回新 runID。
func (h *StreamHub) BeginRun(threadID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	return h.beginRunLocked(threadID)
}

func (h *StreamHub) beginRunLocked(threadID string) string {
	st := h.getOrCreateThreadLocked(threadID)
	st.clearBuffer()
	st.runID = newUUID()
	st.sequence = 0
	st.journal = nil
	st.journalBytes = 0
	return st.runID
}

// Publish 并入待发缓冲。缓冲从空变为非空时，用 time.AfterFunc 安排一次聚合 flush。
// 若会话还没有 runID，先隐式调用 BeginRun。
func (h *StreamHub) Publish(threadID string, messages []wire.ThreadMessage, removedIDs []string, thread wire.ThreadSummary) {
	var observers []func(string, string, any)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}

	st := h.getOrCreateThreadLocked(threadID)
	if st.runID == "" {
		h.beginRunLocked(threadID)
	}

	wasPending := st.hasPending
	st.merge(messages, removedIDs, thread)
	// 生命周期切换立即送达，只有同一运行态内的文本增量按帧合并。
	// SwarmBusy 的切换（如子线程全部落定）同样立即送达，否则提醒检测会错过
	// “主线程空闲且名下不再有子线程活动”的那一刻。
	// 后台任务计数只在 0 与非 0 之间切换时立即送达；同一区间内的计数变化只影响行尾文案，按帧合并即可。
	backgroundTasksToggle := (st.observedBackgroundTasks == 0) != (thread.BackgroundTasks == 0)
	if !st.observed || st.observedRunning != thread.IsRunning || st.observedSwarmBusy != thread.SwarmBusy || backgroundTasksToggle {
		st.observed, st.observedRunning, st.observedSwarmBusy = true, thread.IsRunning, thread.SwarmBusy
		st.observedBackgroundTasks = thread.BackgroundTasks
		st.observedSummary = thread
		if h.observer != nil {
			observers = append(observers, h.observer)
		}
		for _, observer := range h.observers {
			observers = append(observers, observer.fn)
		}
	}

	if !wasPending && !h.closed {
		st.timer = time.AfterFunc(h.interval, func() {
			h.Flush(threadID)
		})
	}
	h.mu.Unlock()
	for _, observer := range observers {
		observer(threadID, "thread.summary", thread)
	}
}

// TouchPending 标记指定会话存在尚未物化的流式增量文本，确保 16ms 帧定时器会唤醒 Flush
// 并在 beforeFlush 钩子中取走完整文本，而无需每次增量拷贝整段字符串。
func (h *StreamHub) TouchPending(threadID string, thread wire.ThreadSummary) {
	if h == nil {
		return
	}
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	st := h.getOrCreateThreadLocked(threadID)
	if st.runID == "" {
		h.beginRunLocked(threadID)
	}
	st.pendingThread = thread
	if !st.hasPending {
		st.hasPending = true
		st.timer = time.AfterFunc(h.interval, func() {
			h.Flush(threadID)
		})
	}
	h.mu.Unlock()
}

// Flush 同步触发指定会话的事件发送。
// 若缓冲为空则无动作；否则 sequence 加 1，组装 projection 事件并下发给所有订阅者。
func (h *StreamHub) Flush(threadID string) {
	h.mu.Lock()
	bfSt, ok := h.threads[threadID]
	var bfHooks []func(string)
	if ok && len(h.beforeFlush) > 0 && !h.closed {
		bfHooks = make([]func(string), len(h.beforeFlush))
		for i, it := range h.beforeFlush {
			bfHooks[i] = it.fn
		}
	}
	h.mu.Unlock()
	if !ok {
		return
	}
	// 按会话串行化 Flush 派发，保证同一 run 内的 sequence 送达顺序与生成顺序严格一致，
	// 且不阻塞其它会话或持有全局 hub.mu 跨过外部 Notify 调用。
	bfSt.deliverMu.Lock()
	defer bfSt.deliverMu.Unlock()

	for _, fn := range bfHooks {
		fn(threadID)
	}

	var (
		ev           wire.ThreadEvent
		frameBytes   []byte
		marshalErr   error
		subscribers  []Conn
		hasRemote    bool
		nearLimit    bool
		shouldNotify bool
		observers    []func(string, string, any)
	)

	h.mu.Lock()
	fillViews := h.fillViews
	st, ok := h.threads[threadID]
	if ok && st.hasPending {
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
		st.sequence++

		msgs := make([]wire.ThreadMessage, 0, len(st.msgOrder))
		for _, id := range st.msgOrder {
			msgs = append(msgs, st.messages[id])
		}

		removed := make([]string, len(st.removedOrder))
		copy(removed, st.removedOrder)

		ev = wire.ThreadEvent{
			ThreadID: threadID,
			RunID:    st.runID,
			Sequence: st.sequence,
			Kind:     "projection",
			Payload: wire.ThreadEventPayload{
				Messages:          msgs,
				RemovedMessageIDs: removed,
				Thread:            st.pendingThread,
			},
		}

		subscribers = make([]Conn, 0, len(st.subscribers))
		for c := range st.subscribers {
			subscribers = append(subscribers, c)
			if !isDirectLocalConn(c) {
				hasRemote = true
			}
		}

		approxSize := estimateThreadEventBytes(ev)
		nearLimit = approxSize >= maxThreadEventFrameBytes/2
		frameSize := approxSize
		if nearLimit {
			// 可能超限：立即按精确 JSON 尺寸核验，确保超大帧在入 journal 前降级为 resync。
			frameBytes, marshalErr = json.Marshal(rpcNotification{JSONRPC: "2.0", Method: "threads.event", Params: ev})
			if marshalErr == nil && len(frameBytes) > maxThreadEventFrameBytes {
				ev = wire.ThreadEvent{
					ThreadID: ev.ThreadID,
					RunID:    ev.RunID,
					Sequence: ev.Sequence,
					Kind:     "resync",
					Payload: wire.ThreadEventPayload{
						Thread: ev.Payload.Thread,
					},
				}
				frameBytes, marshalErr = json.Marshal(rpcNotification{JSONRPC: "2.0", Method: "threads.event", Params: ev})
			}
			frameSize = len(frameBytes)
			if marshalErr != nil {
				frameSize = maxThreadEventFrameBytes + 1
			}
		}
		st.journal = append(st.journal, journalEntry{event: ev, frameSize: frameSize})
		st.journalBytes += frameSize
		// SubscribeFrom 不会补发超过 maxThreadEventFrameBytes 的事件，更早的条目永远用不到。
		drop := 0
		for drop < len(st.journal) && (len(st.journal)-drop > maxThreadEventJournal || st.journalBytes > maxThreadEventFrameBytes) {
			st.journalBytes -= st.journal[drop].frameSize
			drop++
		}
		if drop > 0 {
			remain := len(st.journal) - drop
			copy(st.journal, st.journal[drop:])
			clear(st.journal[remain:])
			st.journal = st.journal[:remain]
		}

		// 清空待发缓冲
		st.hasPending = false
		st.msgOrder = nil
		st.messages = nil
		st.removedOrder = nil
		st.removedSet = nil
		st.pendingThread = wire.ThreadSummary{}

		shouldNotify = true
		if !threadSummaryEqual(st.observedSummary, ev.Payload.Thread) {
			st.observedSummary = ev.Payload.Thread
			if h.observer != nil {
				observers = append(observers, h.observer)
			}
			for _, observer := range h.observers {
				observers = append(observers, observer.fn)
			}
		}
	}
	h.mu.Unlock()

	if !shouldNotify {
		return
	}
	for _, observer := range observers {
		observer(threadID, "thread.summary", ev.Payload.Thread)
	}

	if hasRemote && fillViews != nil && len(ev.Payload.Messages) > 0 {
		// journal 里存的是未补的事件，这里改副本；阈值分支编码过的帧不含识别结果，要重新编码。
		ev = cloneThreadEvent(ev)
		fillViews(threadID, ev.Payload.Messages)
		frameBytes, marshalErr = nil, nil
	}

	// 仅在存在远程连接且尚未在阈值分支编码时，于锁外做一次 JSON 编码供全部远程连接复用。
	if hasRemote && frameBytes == nil && marshalErr == nil {
		frameBytes, marshalErr = json.Marshal(rpcNotification{JSONRPC: "2.0", Method: "threads.event", Params: ev})
		if marshalErr == nil && len(frameBytes) > maxThreadEventFrameBytes {
			ev = wire.ThreadEvent{
				ThreadID: ev.ThreadID,
				RunID:    ev.RunID,
				Sequence: ev.Sequence,
				Kind:     "resync",
				Payload: wire.ThreadEventPayload{
					Thread: ev.Payload.Thread,
				},
			}
			frameBytes, marshalErr = json.Marshal(rpcNotification{JSONRPC: "2.0", Method: "threads.event", Params: ev})
			h.mu.Lock()
			if st, ok := h.threads[threadID]; ok && st.runID == ev.RunID {
				for i := len(st.journal) - 1; i >= 0; i-- {
					if st.journal[i].event.Sequence == ev.Sequence {
						oldSize := st.journal[i].frameSize
						newSize := len(frameBytes)
						if marshalErr != nil {
							newSize = maxThreadEventFrameBytes + 1
						}
						st.journal[i] = journalEntry{event: ev, frameSize: newSize}
						st.journalBytes += newSize - oldSize
						break
					}
				}
			}
			h.mu.Unlock()
		}
	}

	if marshalErr != nil || (frameBytes != nil && len(frameBytes) > maxThreadEventFrameBytes) {
		// 摘要本身也超限时通过断连强制重新同步，绝不发送超大帧。
		for _, c := range subscribers {
			_ = c.Close()
			h.RemoveConn(c)
		}
		return
	}

	var failed []Conn
	for _, c := range subscribers {
		var err error
		if !isDirectLocalConn(c) {
			if rc, ok := c.(rawFrameConn); ok && frameBytes != nil {
				err = rc.NotifyRaw(frameBytes)
			} else {
				err = c.Notify("threads.event", ev)
			}
		} else {
			err = c.Notify("threads.event", ev)
		}
		if err != nil {
			failed = append(failed, c)
		}
	}

	if len(failed) > 0 {
		for _, c := range failed {
			h.RemoveConn(c)
		}
	}
}

// Notify 先 Flush 该线程待发的 threads.event，然后向该线程的所有订阅连接调用 Conn.Notify(method, params)。
func (h *StreamHub) Notify(threadID, method string, params any) {
	h.Flush(threadID)

	var subscribers []Conn
	var obsList []func(threadID, method string, params any)
	h.mu.Lock()
	if st, ok := h.threads[threadID]; ok {
		subscribers = make([]Conn, 0, len(st.subscribers))
		for c := range st.subscribers {
			subscribers = append(subscribers, c)
		}
	}
	if h.observer != nil {
		obsList = append(obsList, h.observer)
	}
	for _, it := range h.observers {
		obsList = append(obsList, it.fn)
	}
	h.mu.Unlock()

	for _, obs := range obsList {
		obs(threadID, method, params)
	}

	var failed []Conn
	for _, c := range subscribers {
		if err := c.Notify(method, params); err != nil {
			failed = append(failed, c)
		}
	}

	if len(failed) > 0 {
		for _, c := range failed {
			h.RemoveConn(c)
		}
	}
}

// CurrentRunID 返回指定线程当前的 runID，不存在或尚未开始则返回空字符串。
func (h *StreamHub) CurrentRunID(threadID string) string {
	h.mu.Lock()
	defer h.mu.Unlock()

	if st, ok := h.threads[threadID]; ok {
		return st.runID
	}
	return ""
}

// Close 停止所有未到期定时器，且之后的 Publish 不再安排 flush。
func (h *StreamHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.closed = true
	for _, st := range h.threads {
		if st.timer != nil {
			st.timer.Stop()
			st.timer = nil
		}
	}
}

// newUUID 使用 crypto/rand 生成标准 UUID v4 字符串。
func newUUID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%08x-%04x-4000-8000-%012x", time.Now().UnixNano(), 0, 0)
	}
	b[6] = (b[6] & 0x0f) | 0x40 // Version 4
	b[8] = (b[8] & 0x3f) | 0x80 // RFC 4122 variant
	return fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%02x%02x-%02x%02x%02x%02x%02x%02x",
		b[0], b[1], b[2], b[3],
		b[4], b[5],
		b[6], b[7],
		b[8], b[9],
		b[10], b[11], b[12], b[13], b[14], b[15],
	)
}
