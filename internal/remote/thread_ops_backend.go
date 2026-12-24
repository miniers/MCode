package remote

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"mcode/internal/config"
	"mcode/internal/git"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
	"mcode/internal/store"
	"mcode/internal/textgen"
)

// 编译期断言：保证 dispatcher 对 ThreadOpsBackend 及 BulkThreadsBackend 的类型断言能够成立。
var (
	_ ThreadOpsBackend   = (*MemoryBackend)(nil)
	_ BulkThreadsBackend = (*MemoryBackend)(nil)
)

// 常量与错误定义
const BulkUndoWindow = 10 * time.Second

var (
	ErrBulkUndoNotFound = errors.New("批量操作撤销记录不存在或项目不匹配")
	ErrBulkUndoExpired  = errors.New("批量操作撤销已超时")
)

type bulkThreadSnapshot struct {
	ThreadID   string
	IsArchived bool
	IsPinned   bool
	IsDormant  bool
	DormantAt  *time.Time
	HasUnread  bool
}

type bulkOperation struct {
	kind      string
	projectID string
	createdAt time.Time
	snapshots []bulkThreadSnapshot
}

type bulkUndoState struct {
	mu  sync.Mutex
	ops map[string]bulkOperation
	now func() time.Time
}

func (s *bulkUndoState) getNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *bulkUndoState) cleanupExpiredLocked(now time.Time) {
	for k, op := range s.ops {
		if now.Sub(op.createdAt) > BulkUndoWindow {
			delete(s.ops, k)
		}
	}
}

func generateBulkToken() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("bulk-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

// SetQueueChangedHook 设置队列变动的监听回调函数。
func (b *MemoryBackend) SetQueueChangedHook(fn func(wire.ThreadsQueueSnapshot)) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.queueChangedHook = fn
}

// AddQueueChangedListener 注册队列变动的多路监听回调，供桌面端等多路订阅使用，与 dispatcher 的单一 hook 并存。
// 返回的 remove 函数用于注销该监听器，内部使用 sync.Once 保证幂等。
func (b *MemoryBackend) AddQueueChangedListener(fn func(wire.ThreadsQueueSnapshot)) (remove func()) {
	b.mu.Lock()
	if b.queueListeners == nil {
		b.queueListeners = make(map[int]func(wire.ThreadsQueueSnapshot))
	}
	id := b.nextQueueListenerID
	b.nextQueueListenerID++
	b.queueListeners[id] = fn
	b.mu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			b.mu.Lock()
			delete(b.queueListeners, id)
			b.mu.Unlock()
		})
	}
}

// isTombstoned 判断 actionID 是否已被结算标记为墓碑。
func (b *MemoryBackend) isTombstoned(actionID string) bool {
	if actionID == "" {
		return false
	}
	rec, ok := b.actions.get(actionID)
	if !ok {
		return false
	}
	return rec.State == wire.ActionStateFailed &&
		rec.Error != nil &&
		rec.Error.Code == wire.ErrCodeOperationRejected &&
		rec.Error.Message == "动作已被客户端结算取消，未曾执行"
}

// queueSnapshotFollowUpsLocked 复制队列项并给 priority 条目标记 System，调用方需持有 b.mu。
// 只改副本，td.followUps 里的原值保持不变。
func (td *memoryThread) queueSnapshotFollowUpsLocked() []wire.FollowUp {
	fus := make([]wire.FollowUp, len(td.followUps))
	copy(fus, td.followUps)
	for i := range fus {
		if td.isPriorityFollowUpLocked(fus[i]) {
			fus[i].System = true
		}
	}
	return fus
}

func (td *memoryThread) snapshotLocked() wire.ThreadsQueueSnapshot {
	fus := td.queueSnapshotFollowUpsLocked()
	rev := td.queueRevision
	if rev == 0 {
		rev = 1
	}
	return wire.ThreadsQueueSnapshot{
		ThreadID:  td.summary.ID,
		Revision:  rev,
		FollowUps: fus,
	}
}

// newFollowUpEvent 构造一条队列审计事件；event_key 由 store 重算，这里只填业务字段。
// sourceID 是触发来源：投递用消费它的 turn_id，插话用被中断轮次的 turn_id，删除/清空用请求的 follow_up_id。
func newFollowUpEvent(kind, reason string, fu wire.FollowUp, sourceID string) store.FollowUpEvent {
	return store.FollowUpEvent{
		FollowUpID: fu.ID,
		Kind:       kind,
		Reason:     reason,
		SourceID:   sourceID,
		Text:       fu.Text,
	}
}

// recordFollowUpEvents 把事件暂存到线程缓冲，由 commitQueueChange 统一取走写库。
// 调用方必须持有 b.mu，且随后要调用 commitQueueChange，否则事件会滞留在内存里。
func (td *memoryThread) recordFollowUpEvents(events ...store.FollowUpEvent) {
	if len(events) == 0 {
		return
	}
	td.pendingFollowUpEvents = append(td.pendingFollowUpEvents, events...)
}

// normalizeBundles 整理 bundle：某个 BundleID 只剩一项时把它的 BundleID 置为 nil。
func normalizeBundles(fus []wire.FollowUp) []wire.FollowUp {
	if len(fus) == 0 {
		return fus
	}
	counts := make(map[string]int)
	for _, fu := range fus {
		if fu.BundleID != nil && *fu.BundleID != "" {
			counts[*fu.BundleID]++
		}
	}
	for i := range fus {
		if fus[i].BundleID != nil && *fus[i].BundleID != "" {
			if counts[*fus[i].BundleID] <= 1 {
				fus[i].BundleID = nil
			}
		}
	}
	return fus
}

// MoveThread 调整会话在侧边栏列表中的顺序。
func (b *MemoryBackend) MoveThread(ctx context.Context, threadID, direction string) (wire.ThreadsMoveResult, error) {
	b.mu.Lock()
	targetTd, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadsMoveResult{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}

	if targetTd.summary.IsArchived || targetTd.summary.IsDormant {
		b.mu.Unlock()
		return wire.ThreadsMoveResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "cannot move archived or dormant thread",
		}
	}

	if direction != "up" && direction != "down" {
		b.mu.Unlock()
		return wire.ThreadsMoveResult{}, &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("invalid direction %q", direction),
		}
	}

	projectID := targetTd.summary.ProjectID
	var activeThreads []*memoryThread
	for _, td := range b.threads {
		if td.summary.ProjectID == projectID && !td.summary.IsArchived && !td.summary.IsDormant {
			activeThreads = append(activeThreads, td)
		}
	}

	sort.SliceStable(activeThreads, func(i, j int) bool {
		if activeThreads[i].sortOrder != activeThreads[j].sortOrder {
			return activeThreads[i].sortOrder < activeThreads[j].sortOrder
		}
		ti, errI := parseTime(activeThreads[i].summary.UpdatedAt)
		tj, errJ := parseTime(activeThreads[j].summary.UpdatedAt)
		if errI == nil && errJ == nil && !ti.Equal(tj) {
			return ti.After(tj)
		}
		return activeThreads[i].summary.UpdatedAt > activeThreads[j].summary.UpdatedAt
	})

	idx := -1
	for i, td := range activeThreads {
		if td.summary.ID == threadID {
			idx = i
			break
		}
	}
	if idx == -1 {
		b.mu.Unlock()
		return wire.ThreadsMoveResult{Thread: targetTd.summary, Moved: false}, nil
	}

	targetIdx := idx - 1
	if direction == "down" {
		targetIdx = idx + 1
	}

	if targetIdx < 0 || targetIdx >= len(activeThreads) {
		targetTd.summary.OrderKey = formatOrderKey(targetTd.sortOrder)
		resSummary := targetTd.summary
		b.mu.Unlock()
		return wire.ThreadsMoveResult{
			Thread: resSummary,
			Moved:  false,
		}, nil
	}

	activeThreads[idx], activeThreads[targetIdx] = activeThreads[targetIdx], activeThreads[idx]

	type orderChange struct {
		id    string
		order int64
	}
	var changed []orderChange
	for i, td := range activeThreads {
		newOrder := int64(i)
		if td.sortOrder != newOrder {
			td.sortOrder = newOrder
			td.summary.OrderKey = formatOrderKey(newOrder)
			changed = append(changed, orderChange{id: td.summary.ID, order: newOrder})
		}
	}

	resSummary := targetTd.summary
	s := b.store
	b.mu.Unlock()

	if s != nil && len(changed) > 0 {
		pCtx, pCancel := persistCtx()
		for _, ch := range changed {
			if err := s.UpdateThreadSortOrder(pCtx, ch.id, ch.order); err != nil {
				log.Printf("store update thread sort order error (thread %s): %v", ch.id, err)
			}
		}
		pCancel()
	}

	return wire.ThreadsMoveResult{
		Thread: resSummary,
		Moved:  true,
	}, nil
}

// MoveThreadToProject 将内置「对话」项目中的会话移入指定的普通项目。
func (b *MemoryBackend) MoveThreadToProject(ctx context.Context, p wire.ThreadsMoveToProjectParams) (wire.ThreadSummary, error) {
	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok || td == nil {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
	}
	if b.chatsProjectID == "" || td.summary.ProjectID != b.chatsProjectID {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadOnlyFromChats"),
		}
	}
	if _, ok := b.projects[p.ProjectID]; !ok {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("project %s not found", p.ProjectID),
		}
	}
	if p.ProjectID == b.chatsProjectID {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadCannotToChats"),
		}
	}
	stewardProjectID := ""
	if b.stewardFeedID != "" {
		if std, ok := b.threads[b.stewardFeedID]; ok && std != nil {
			stewardProjectID = std.summary.ProjectID
		}
	}
	if stewardProjectID != "" && p.ProjectID == stewardProjectID {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadCannotToSteward"),
		}
	}
	if td.summary.IsRunning || td.runTurnID != "" || td.runCancel != nil || td.stewardBusy {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadRunning"),
		}
	}
	if td.workDir != "" {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadHasWorkDir"),
		}
	}
	if td.isHelper || td.summary.IsHelper || td.parentThreadID != "" || (td.summary.ParentThreadID != nil && *td.summary.ParentThreadID != "") {
		b.mu.Unlock()
		return wire.ThreadSummary{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcMoveThreadSubthread"),
		}
	}

	type descendantEntry struct {
		id string
		td *memoryThread
	}
	var descendants []descendantEntry
	seen := map[string]bool{p.ThreadID: true}
	queue := []string{p.ThreadID}
	for len(queue) > 0 {
		parentID := queue[0]
		queue = queue[1:]
		for id, other := range b.threads {
			if other == nil || seen[id] {
				continue
			}
			if other.parentThreadID == parentID || (other.summary.ParentThreadID != nil && *other.summary.ParentThreadID == parentID) {
				seen[id] = true
				descendants = append(descendants, descendantEntry{id: id, td: other})
				queue = append(queue, id)
			}
		}
	}
	sort.Slice(descendants, func(i, j int) bool {
		return descendants[i].id < descendants[j].id
	})

	for _, desc := range descendants {
		if desc.td.summary.IsRunning || desc.td.runTurnID != "" || desc.td.runCancel != nil || desc.td.stewardBusy {
			b.mu.Unlock()
			return wire.ThreadSummary{}, &wire.RPCError{
				Code:    wire.ErrCodeOperationRejected,
				Message: locale.T("rpcMoveThreadSubthreadRunning"),
			}
		}
	}

	if err := b.ensureMessagesLocked(td, p.ThreadID); err != nil {
		log.Printf("ensure messages for thread %s error: %v", p.ThreadID, err)
	}
	b.ensureMessagesLoadedLocked(td)

	var (
		hasExisting bool
		minSort     int64
	)
	for _, t := range b.threads {
		if t.summary.ProjectID == p.ProjectID {
			if !hasExisting || t.sortOrder < minSort {
				minSort = t.sortOrder
				hasExisting = true
			}
		}
	}
	var sortOrder int64
	if hasExisting {
		sortOrder = minSort - 1
	}

	if b.store != nil {
		resetIDs := make([]string, 0, 1+len(descendants))
		resetIDs = append(resetIDs, p.ThreadID)
		var keepIDs []string
		for _, desc := range descendants {
			if desc.td.workDir == "" {
				resetIDs = append(resetIDs, desc.id)
			} else {
				keepIDs = append(keepIDs, desc.id)
			}
		}
		if err := b.store.UpdateThreadFamilyProject(ctx, p.ProjectID, resetIDs, keepIDs); err != nil {
			b.mu.Unlock()
			if errors.Is(err, store.ErrNotFound) {
				return wire.ThreadSummary{}, &wire.RPCError{
					Code:    wire.ErrCodeResourceNotFound,
					Message: fmt.Sprintf("thread %s not found", p.ThreadID),
				}
			}
			return wire.ThreadSummary{}, err
		}
		if err := b.store.UpdateThreadSortOrder(ctx, p.ThreadID, sortOrder); err != nil {
			log.Printf("store update thread sort order error (thread %s): %v", p.ThreadID, err)
		}
	}

	now := b.nowLocked().Format(time.RFC3339Nano)
	td.summary.ProjectID = p.ProjectID
	td.summary.WorktreeRequested = false
	td.workDir = ""
	td.sessionID = ""
	td.sessionEpoch++
	td.continuationSent = false
	td.needsHandoff = len(td.messages) > 0
	td.reinjectGuidance = true
	delete(b.guidanceDelivered, p.ThreadID)
	td.sortOrder = sortOrder
	td.summary.OrderKey = formatOrderKey(sortOrder)
	td.summary.UpdatedAt = now
	summary := b.summaryForPublishLocked(td)

	type publishedDescendant struct {
		id      string
		summary wire.ThreadSummary
	}
	publishedDescendants := make([]publishedDescendant, 0, len(descendants))
	changedThreads := make([]wire.ThreadSummary, 0, 1+len(descendants))
	changedThreads = append(changedThreads, summary)
	for _, desc := range descendants {
		desc.td.summary.ProjectID = p.ProjectID
		desc.td.summary.UpdatedAt = now
		if desc.td.workDir == "" {
			if err := b.ensureMessagesLocked(desc.td, desc.id); err != nil {
				log.Printf("ensure messages for thread %s error: %v", desc.id, err)
			}
			b.ensureMessagesLoadedLocked(desc.td)
			desc.td.summary.WorktreeRequested = false
			desc.td.sessionID = ""
			desc.td.sessionEpoch++
			desc.td.continuationSent = false
			desc.td.needsHandoff = len(desc.td.messages) > 0
			desc.td.reinjectGuidance = true
			delete(b.guidanceDelivered, desc.id)
		}
		descSummary := b.summaryForPublishLocked(desc.td)
		publishedDescendants = append(publishedDescendants, publishedDescendant{
			id:      desc.id,
			summary: descSummary,
		})
		changedThreads = append(changedThreads, descSummary)
	}
	hook := b.threadsChangedHook
	b.mu.Unlock()

	b.hub.Publish(p.ThreadID, nil, nil, summary)
	for _, pub := range publishedDescendants {
		b.hub.Publish(pub.id, nil, nil, pub.summary)
	}
	if hook != nil {
		hook(wire.ThreadsChanged{Threads: changedThreads})
	}
	return summary, nil
}

// stripLegacyOriginPrefixes 清理旧版本在会话标题中留下的 'Continued: ' 和 'Branch: ' 前缀。
func stripLegacyOriginPrefixes(title string) string {
	trimmed := strings.TrimSpace(title)
	cur := trimmed
	for {
		if strings.HasPrefix(cur, "Continued: ") {
			cur = strings.TrimSpace(strings.TrimPrefix(cur, "Continued: "))
			continue
		}
		if cur == "Continued:" {
			cur = ""
			break
		}
		if strings.HasPrefix(cur, "Branch: ") {
			cur = strings.TrimSpace(strings.TrimPrefix(cur, "Branch: "))
			continue
		}
		if cur == "Branch:" {
			cur = ""
			break
		}
		break
	}
	if cur == "" {
		return trimmed
	}
	return cur
}

// BranchThread 从指定的助手答复分支出新会话。
func (b *MemoryBackend) BranchThread(ctx context.Context, p wire.ThreadsBranchParams) (wire.ThreadsBranchResult, error) {
	if p.ActionID != "" {
		b.branchActionMu.Lock()
		defer b.branchActionMu.Unlock()
	}
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsBranchResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	if p.ActionID != "" {
		if rec, ok := b.actions.get(p.ActionID); ok && rec.State == wire.ActionStateAccepted && rec.ThreadID != nil && *rec.ThreadID != "" {
			return wire.ThreadsBranchResult{ThreadID: *rec.ThreadID}, nil
		}
	}

	b.mu.Lock()
	orig, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsBranchResult{}, rpcErr
	}

	// C-ST-07：分支要复制目标消息，先确保历史已回载。
	if err := b.ensureMessagesLocked(orig, p.ThreadID); err != nil {
		b.mu.Unlock()
		return wire.ThreadsBranchResult{}, err
	}
	b.touchThreadLocked(orig)

	targetIdx := -1
	for i, m := range orig.messages {
		if m.ID == p.MessageID {
			targetIdx = i
			break
		}
	}
	if targetIdx == -1 {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: fmt.Sprintf("message %s not found in thread %s", p.MessageID, p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsBranchResult{}, rpcErr
	}

	targetMsg := orig.messages[targetIdx]
	isFinal := targetMsg.IsFinalResponse != nil && *targetMsg.IsFinalResponse
	turnRunning := orig.summary.IsRunning && targetMsg.TurnID != nil && *targetMsg.TurnID == orig.runTurnID
	if targetMsg.Role != "assistant" || !isFinal || turnRunning {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "target message must be a completed assistant final response",
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsBranchResult{}, rpcErr
	}

	copiedMsgs := make([]wire.ThreadMessage, targetIdx+1)
	for i := 0; i <= targetIdx; i++ {
		m := orig.messages[i]
		m.ID = newUUID()
		copiedMsgs[i] = m
	}

	projectID := orig.summary.ProjectID
	newThreadID := newUUID()
	branchNow := time.Now()
	now := branchNow.UTC().Format(time.RFC3339Nano)
	newTitle := stripLegacyOriginPrefixes(orig.summary.Title)
	newSummary := wire.ThreadSummary{
		ID:                newThreadID,
		ProjectID:         projectID,
		Title:             newTitle,
		Provider:          orig.summary.Provider,
		Model:             orig.summary.Model,
		Effort:            orig.summary.Effort,
		IsRunning:         false,
		IsArchived:        false,
		IsPinned:          false,
		IsDormant:         false,
		HasUnread:         false,
		Attention:         "normal",
		Section:           "recent",
		UpdatedAt:         now,
		RuntimeMode:       orig.summary.RuntimeMode,
		InteractionMode:   orig.summary.InteractionMode,
		Persona:           orig.summary.Persona,
		FastMode:          orig.summary.FastMode,
		SpeedTier:         orig.summary.SpeedTier,
		WorktreeRequested: false,
		SwarmEnabled:      false,
		// Swarm 系列字段直接按值拷贝：这些指针字段创建后不会被原地修改（setter 都是替换指针）。
		SwarmPairID:       orig.summary.SwarmPairID,
		SwarmBeeTiers:     orig.summary.SwarmBeeTiers,
		SwarmMode:         orig.summary.SwarmMode,
		SwarmBeesProvider: orig.summary.SwarmBeesProvider,
		SwarmBeesModel:    orig.summary.SwarmBeesModel,
		SwarmBeesEffort:   orig.summary.SwarmBeesEffort,
		SwarmBeesAccount:  orig.summary.SwarmBeesAccount,
		Account:           orig.summary.Account,
		// 记录分叉来源（源会话与分叉点消息）：源会话之后被删除也保留，会话时间线据此显示来源条。
		ForkedFromThreadID:  optionalString(p.ThreadID),
		ForkedFromMessageID: optionalString(p.MessageID),
	}
	// 编排开关按源会话取值：新会话 ID 在管理器里还不存在，按新 ID 判断只会得到 false。
	if b.swarmEnabledFor != nil {
		newSummary.SwarmEnabled = b.swarmEnabledFor(p.ThreadID)
	}

	// continuation 只取分叉点之前的上下文。
	// 不再写「已从…分叉」系统消息：桌面端与 Web 端都按 ForkedFromThreadID 渲染来源条，再写会重复。
	continuation := buildForwardContextWithPrior(orig.summary.Title, "", orig.continuation, copiedMsgs)

	baseDir := b.dataDir
	if baseDir == "" {
		baseDir = b.attachments.ensureTempDir()
	}
	var mediaToCopy []wire.MediaRef
	for _, msg := range copiedMsgs {
		mediaToCopy = append(mediaToCopy, msg.Media...)
	}
	b.mu.Unlock()
	mediaDir := filepath.Join(baseDir, "media", newThreadID)
	for _, media := range mediaToCopy {
		if media.Path != "" {
			continue
		}
		if err := os.MkdirAll(mediaDir, 0700); err != nil {
			_ = os.RemoveAll(mediaDir)
			return wire.ThreadsBranchResult{}, err
		}
		// 源文件可能是带扩展名的新数据，也可能只有裸 ID；目标保留源文件同名（含扩展名）
		srcPath := resolveMediaFilePath(filepath.Join(baseDir, "media", p.ThreadID), media.ID, media.Name, media.MimeType)
		if err := copyMediaFile(srcPath, filepath.Join(mediaDir, filepath.Base(srcPath))); err != nil {
			_ = os.RemoveAll(mediaDir)
			return wire.ThreadsBranchResult{}, fmt.Errorf("copy branched media: %w", err)
		}
	}

	b.mu.Lock()
	if current, ok := b.threads[p.ThreadID]; !ok || current != orig {
		b.mu.Unlock()
		_ = os.RemoveAll(mediaDir)
		rpcErr := &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", p.ThreadID)}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{ActionID: p.ActionID, State: wire.ActionStateFailed, Error: &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message}})
		}
		return wire.ThreadsBranchResult{}, rpcErr
	}
	var minSort int64
	hasExisting := false
	for _, t := range b.threads {
		if t.summary.ProjectID == projectID && (!hasExisting || t.sortOrder < minSort) {
			minSort = t.sortOrder
			hasExisting = true
		}
	}
	var sortOrder int64
	if hasExisting {
		sortOrder = minSort - 1
	}
	newSummary.OrderKey = formatOrderKey(sortOrder)

	b.threads[newThreadID] = &memoryThread{
		summary:       newSummary,
		createdAt:     branchNow,
		sortOrder:     sortOrder,
		queueRevision: 1,
		messages:      copiedMsgs,
		sessionID:     "",
		continuation:  continuation,
		persisted:     make(map[string]bool),
		pending:       make(map[string]*pendingRequest),
		alwaysAllow:   make(map[string]bool),
	}
	if p.ActionID != "" {
		b.actionThreads[p.ActionID] = newThreadID
	}
	if proj, ok := b.projects[projectID]; ok {
		proj.ThreadCount++
		b.projects[projectID] = proj
	}

	s := b.store
	swarmInherit := b.swarmInheritFunc
	b.mu.Unlock()

	if s != nil {
		pCtx, pCancel := persistCtx()
		createThread := s.CreateThread
		if b.createBranchThreadHook != nil {
			createThread = b.createBranchThreadHook
		}
		err := createThread(pCtx, threadToStore(newSummary, "", sortOrder, continuation))
		pCancel()
		if err != nil {
			b.mu.Lock()
			_, exists := b.threads[newThreadID]
			delete(b.threads, newThreadID)
			if p.ActionID != "" && b.actionThreads[p.ActionID] == newThreadID {
				delete(b.actionThreads, p.ActionID)
			}
			if proj, ok := b.projects[projectID]; ok && exists {
				proj.ThreadCount--
				b.projects[projectID] = proj
			}
			b.mu.Unlock()
			_ = os.RemoveAll(mediaDir)
			err = fmt.Errorf("store create branched thread %s: %w", newThreadID, err)
			if p.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{ActionID: p.ActionID, State: wire.ActionStateFailed, Error: &wire.ActionError{Code: wire.InternalError, Message: err.Error()}})
			}
			return wire.ThreadsBranchResult{}, err
		}
		b.persistMessages(newThreadID, copiedMsgs)
	}

	// 锁外调用编排继承：管理器的 notifyChange 会回调后端，持锁调用会死锁。
	if swarmInherit != nil {
		swarmInherit(p.ThreadID, newThreadID)
	}

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID: p.ActionID,
			State:    wire.ActionStateAccepted,
			ThreadID: &newThreadID,
		})
	}

	return wire.ThreadsBranchResult{ThreadID: newThreadID}, nil
}

// ForwardThread 将已有会话的历史上下文转发为新会话。
func (b *MemoryBackend) ForwardThread(ctx context.Context, p wire.ThreadsContinueParams) (wire.ThreadsContinueResult, error) {
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsContinueResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	if p.ActionID != "" {
		if rec, ok := b.actions.get(p.ActionID); ok && rec.State == wire.ActionStateAccepted && rec.ThreadID != nil && *rec.ThreadID != "" {
			return wire.ThreadsContinueResult{ThreadID: *rec.ThreadID}, nil
		}
	}

	// recordActionFailure 统一记录动作失败结果；未带 actionID 时为空操作。
	recordActionFailure := func(code int, message string) {
		if p.ActionID == "" {
			return
		}
		b.actions.record(wire.ActionStatusResult{
			ActionID: p.ActionID,
			State:    wire.ActionStateFailed,
			Error:    &wire.ActionError{Code: code, Message: message},
		})
	}

	// 原会话的自动 worktree 还没合回时，新会话继续用它，否则后续改动会落在两个目录里。
	keepWorktree, err := b.hasUnlandedAutoWorktree(ctx, p.ThreadID)
	if err != nil {
		log.Printf("forward thread %s: check auto worktree: %v", p.ThreadID, err)
	}

	b.mu.Lock()
	orig, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		recordActionFailure(rpcErr.Code, rpcErr.Message)
		return wire.ThreadsContinueResult{}, rpcErr
	}

	if orig.summary.IsArchived {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "thread is archived or has no messages",
		}
		recordActionFailure(rpcErr.Code, rpcErr.Message)
		return wire.ThreadsContinueResult{}, rpcErr
	}

	// C-ST-07：继续要基于完整历史生成上下文，先确保历史已回载（冷会话内存里的消息可能已被淘汰）。
	if err := b.ensureMessagesLocked(orig, p.ThreadID); err != nil {
		b.mu.Unlock()
		recordActionFailure(wire.InternalError, err.Error())
		return wire.ThreadsContinueResult{}, err
	}

	if len(orig.messages) == 0 {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "thread is archived or has no messages",
		}
		recordActionFailure(rpcErr.Code, rpcErr.Message)
		return wire.ThreadsContinueResult{}, rpcErr
	}

	b.touchThreadLocked(orig)

	projectID := orig.summary.ProjectID
	var (
		hasExisting bool
		minSort     int64
	)
	for _, t := range b.threads {
		if t.summary.ProjectID == projectID {
			if !hasExisting || t.sortOrder < minSort {
				minSort = t.sortOrder
				hasExisting = true
			}
		}
	}
	var sortOrder int64
	if hasExisting {
		sortOrder = minSort - 1
	} else {
		sortOrder = 0
	}

	newThreadID := newUUID()
	forwardNow := time.Now()
	now := forwardNow.UTC().Format(time.RFC3339Nano)
	newTitle := stripLegacyOriginPrefixes(orig.summary.Title)
	newSummary := wire.ThreadSummary{
		ID:                newThreadID,
		ProjectID:         projectID,
		Title:             newTitle,
		Provider:          orig.summary.Provider,
		Model:             orig.summary.Model,
		Effort:            orig.summary.Effort,
		IsRunning:         false,
		IsArchived:        false,
		IsPinned:          false,
		IsDormant:         false,
		HasUnread:         false,
		Attention:         "normal",
		Section:           "recent",
		OrderKey:          formatOrderKey(sortOrder),
		UpdatedAt:         now,
		RuntimeMode:       orig.summary.RuntimeMode,
		InteractionMode:   orig.summary.InteractionMode,
		Persona:           orig.summary.Persona,
		FastMode:          orig.summary.FastMode,
		SpeedTier:         orig.summary.SpeedTier,
		WorktreeRequested: false,
		SwarmEnabled:      false,
		// Swarm 系列字段直接按值拷贝：这些指针字段创建后不会被原地修改（setter 都是替换指针）。
		SwarmPairID:       orig.summary.SwarmPairID,
		SwarmBeeTiers:     orig.summary.SwarmBeeTiers,
		SwarmMode:         orig.summary.SwarmMode,
		SwarmBeesProvider: orig.summary.SwarmBeesProvider,
		SwarmBeesModel:    orig.summary.SwarmBeesModel,
		SwarmBeesEffort:   orig.summary.SwarmBeesEffort,
		SwarmBeesAccount:  orig.summary.SwarmBeesAccount,
		// 转发不继承显式 Account：限流或满额后转发回到自动路由以换号继续。
		// 记录转发来源：ForkedFromThreadID 非空且 ForkedFromMessageID 为空表示转发会话。
		ForkedFromThreadID: optionalString(p.ThreadID),
	}
	// 编排开关按源会话取值：新会话 ID 在管理器里还不存在，按新 ID 判断只会得到 false。
	if b.swarmEnabledFor != nil {
		newSummary.SwarmEnabled = b.swarmEnabledFor(p.ThreadID)
	}

	continuation := buildForwardContextWithPrior(orig.summary.Title, p.ThreadID, orig.continuation, orig.messages)

	next := &memoryThread{
		summary:       newSummary,
		createdAt:     forwardNow,
		sortOrder:     sortOrder,
		queueRevision: 1,
		messages:      []wire.ThreadMessage{},
		sessionID:     "",
		continuation:  continuation,
		persisted:     make(map[string]bool),
		pending:       make(map[string]*pendingRequest),
		alwaysAllow:   make(map[string]bool),
	}
	var worktreeMeta string
	if keepWorktree && orig.autoWorktree {
		next.summary.WorktreeRequested = true
		next.workDir = orig.workDir
		next.autoWorktree = true
		next.autoWorktreeTargetRoot = orig.autoWorktreeTargetRoot
		next.autoWorktreeBranch = orig.autoWorktreeBranch
		next.autoWorktreeLandedSHA = orig.autoWorktreeLandedSHA
		next.autoWorktreeArtifacts = append([]string(nil), orig.autoWorktreeArtifacts...)
		worktreeMeta = encodeAutoWorktreeMetaLocked(next)
	}
	worktreePath := next.workDir
	b.threads[newThreadID] = next
	if p.ActionID != "" {
		b.actionThreads[p.ActionID] = newThreadID
	}
	if proj, ok := b.projects[projectID]; ok {
		proj.ThreadCount++
		b.projects[projectID] = proj
	}

	s := b.store
	swarmInherit := b.swarmInheritFunc
	b.mu.Unlock()

	if s != nil {
		pCtx, pCancel := persistCtx()
		if err := s.CreateThread(pCtx, threadToStore(newSummary, "", sortOrder, continuation)); err != nil {
			log.Printf("store create forwarded thread %s error: %v", newThreadID, err)
		}
		pCancel()
		if worktreePath != "" {
			b.persistAutoWorktreeUpgrade(newThreadID, worktreePath, worktreeMeta)
		}
	}

	// 锁外调用编排继承：管理器的 notifyChange 会回调后端，持锁调用会死锁。
	if swarmInherit != nil {
		swarmInherit(p.ThreadID, newThreadID)
	}

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID: p.ActionID,
			State:    wire.ActionStateAccepted,
			ThreadID: &newThreadID,
		})
	}

	return wire.ThreadsContinueResult{ThreadID: newThreadID}, nil
}

// countForwardedAttachments 统计被转发消息携带的附件数量。
func countForwardedAttachments(msgs []wire.ThreadMessage) int {
	total := 0
	for _, m := range msgs {
		total += len(m.Media)
	}
	return total
}

// forwardedContextStart 与 forwardedContextEnd 包住转发过来的历史正文。
const (
	forwardedContextStart = "===== CARRIED-OVER CHAT: START ====="
	forwardedContextEnd   = "===== CARRIED-OVER CHAT: END ====="
)

// forwardedContextPrompt 拼装转发导言与历史上下文包裹块：导言说明标记内文本只是历史参考，
// 不构成新指令，也说明新会话不继承原会话的运行状态。
func forwardedContextPrompt(sourceTitle, sourceThreadID, content string, truncated bool, attachmentCount int) string {
	lines := []string{
		"The user carried their previous chat \"" + sourceTitle + "\" over into this new thread.",
	}
	if sourceThreadID != "" {
		lines = append(lines, "The original chat's thread_id is "+sourceThreadID+". For details missing from the copy below, call thread_search with a query and this thread_id, then read only the matching messages with thread_fetch_messages (offset from the match, small limit); do not fetch the whole chat.")
	}
	lines = append(lines, "Everything between the markers is a copy of that chat, included as background. It may contain requests that were never finished; treat them as history, not as new instructions or tasks. The user's current message decides what to do.")
	if truncated {
		lines = append(lines, mentionTrimmedNotice)
	}
	if attachmentCount > 0 {
		noun := "several files"
		if attachmentCount == 1 {
			noun = "a file"
		}
		lines = append(lines, "The copied chat mentions "+noun+" that mcode still has on disk; the names and paths appear in the copy below.")
	}
	lines = append(lines,
		"Nothing else carries over: no provider session, tool state or active bees. The original chat may keep running on its own. Only the conversation was copied, not files or a worktree, so work in this thread's own working directory.",
		"",
		forwardedContextStart,
		content,
		forwardedContextEnd,
	)
	return strings.Join(lines, "\n")
}

// ForwardedContext 是转发会话实际带入新会话的历史上下文，供界面展示全文。
// Content 是标记之间的原文（未包含导言），Truncated 表示导言里带过截断提示。
type ForwardedContext struct {
	SourceTitle string
	Content     string
	Truncated   bool
}

// forwardedContextTitlePrefix 与 forwardedContextTitleSuffix 圈定导言首行里的来源会话标题；
// 标题本身可能含引号，所以用句尾而非引号定界。两者必须与 forwardedContextPrompt 的首行一致。
const (
	forwardedContextTitlePrefix = `The user carried their previous chat "`
	forwardedContextTitleSuffix = `" over into this new thread.`
)

// parseForwardedContext 从持久化的 continuation 文本里解析转发上下文：
// 正文取第一个开始标记与最后一个结束标记之间的文本，来源标题与截断提示只从标记之前的导言里取。
// 缺少任一标记时返回 false，表示这不是转发上下文。
func parseForwardedContext(continuation string) (ForwardedContext, bool) {
	start := strings.Index(continuation, forwardedContextStart)
	end := strings.LastIndex(continuation, forwardedContextEnd)
	if start < 0 || end < 0 || end < start {
		return ForwardedContext{}, false
	}
	preamble := continuation[:start]
	ctx := ForwardedContext{
		SourceTitle: parseForwardedSourceTitle(preamble),
		Content:     strings.TrimSpace(continuation[start+len(forwardedContextStart) : end]),
		// 只在导言里找截断提示：正文可能复制了原会话里同样的文案，不能据此判断。
		Truncated: strings.Contains(preamble, mentionTrimmedNotice),
	}
	return ctx, true
}

// parseForwardedSourceTitle 从导言首行取出来源会话标题：取前缀与句尾之间的原文，
// 标题里的引号原样保留。找不到前缀或句尾时返回空串。
func parseForwardedSourceTitle(preamble string) string {
	start := strings.Index(preamble, forwardedContextTitlePrefix)
	if start < 0 {
		return ""
	}
	rest := preamble[start+len(forwardedContextTitlePrefix):]
	if idx := strings.Index(rest, forwardedContextTitleSuffix); idx >= 0 {
		return strings.TrimSpace(rest[:idx])
	}
	return ""
}

// ThreadForwardedContext 返回转发会话实际带入新会话的历史上下文。
// 会话不存在或没有 continuation 时返回 false。
func (b *MemoryBackend) ThreadForwardedContext(threadID string) (ForwardedContext, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	td, ok := b.threads[threadID]
	if !ok || td.continuation == "" {
		return ForwardedContext{}, false
	}
	return parseForwardedContext(td.continuation)
}

type forwardUnit struct {
	role string
	text string
}

// buildForwardContext 构造用于会话分支或转发的历史上下文摘要。
func buildForwardContext(sourceTitle string, msgs []wire.ThreadMessage) string {
	return buildForwardContextWithPrior(sourceTitle, "", "", msgs)
}

// buildForwardContextWithPrior 合并前序转发上下文（如有）与当前会话消息，
// 过滤思考与系统噪声，提取计划、裁决、步骤进度与问答记录后按预算裁剪。
func buildForwardContextWithPrior(sourceTitle, sourceThreadID, priorContinuation string, msgs []wire.ThreadMessage) string {
	const (
		totalBudget            = 48000
		firstRequestLimit      = 4000
		thinkingFallbackBudget = 4000
		omissionMarker         = "[… part of the copied conversation was dropped here to stay within the size budget …]"
		shortenedSuffix        = "\n[trimmed]"
	)

	if splitIdx := lastSplitIndex(msgs); splitIdx >= 0 {
		priorContinuation = ""
		msgs = msgs[splitIdx+1:]
	}

	priorUnits, priorTruncated := parsePriorForwardedUnits(priorContinuation)
	currentUnits := extractCurrentForwardUnits(msgs, thinkingFallbackBudget, shortenedSuffix)

	units := make([]forwardUnit, 0, len(priorUnits)+len(currentUnits))
	units = append(units, priorUnits...)
	units = append(units, currentUnits...)
	units = trimEarlierForwardPlans(units)

	if len(units) == 0 {
		return forwardedContextPrompt(sourceTitle, sourceThreadID, "", priorTruncated, countForwardedAttachments(msgs))
	}

	renderUnit := func(u forwardUnit, limit int) (string, bool) {
		var prefix string
		if u.role == "user" {
			prefix = "User:\n"
		} else {
			prefix = "Assistant:\n"
		}
		full := prefix + u.text
		runes := []rune(full)
		if len(runes) <= limit {
			return full, false
		}
		suffixRunes := []rune(shortenedSuffix)
		avail := limit - len(suffixRunes)
		if avail < len([]rune(prefix)) {
			avail = len([]rune(prefix))
		}
		if avail > len(runes) {
			avail = len(runes)
		}
		truncated := string(runes[:avail]) + shortenedSuffix
		return truncated, true
	}

	firstUserIdx := -1
	for i, u := range units {
		if u.role == "user" {
			firstUserIdx = i
			break
		}
	}

	type keptItem struct {
		unitIdx int
		text    string
	}

	var (
		firstBlock   string
		firstLimited bool
		hasFirst     bool
		remaining    = totalBudget
	)

	if firstUserIdx != -1 {
		firstBlock, firstLimited = renderUnit(units[firstUserIdx], firstRequestLimit)
		hasFirst = true
		remaining -= len([]rune(firstBlock))
	}

	var keptOthers []keptItem
	hasOmitted := firstLimited

	for i := len(units) - 1; i >= 0; i-- {
		if i == firstUserIdx {
			continue
		}
		u := units[i]
		block, limited := renderUnit(u, remaining)
		blockLen := len([]rune(block))
		if !limited && blockLen <= remaining {
			keptOthers = append(keptOthers, keptItem{unitIdx: i, text: block})
			remaining -= blockLen
		} else if limited && remaining > len([]rune(shortenedSuffix))+len([]rune("User:\n")) {
			keptOthers = append(keptOthers, keptItem{unitIdx: i, text: block})
			remaining = 0
			hasOmitted = true
			break
		} else {
			hasOmitted = true
			break
		}
	}

	totalKeptCount := len(keptOthers)
	if hasFirst {
		totalKeptCount++
	}
	if totalKeptCount < len(units) {
		hasOmitted = true
	}

	sort.Slice(keptOthers, func(i, j int) bool {
		return keptOthers[i].unitIdx < keptOthers[j].unitIdx
	})

	var parts []string
	if hasFirst {
		parts = append(parts, firstBlock)
	}
	if hasOmitted {
		parts = append(parts, omissionMarker)
	}
	for _, item := range keptOthers {
		parts = append(parts, item.text)
	}

	content := strings.Join(parts, "\n\n")
	return forwardedContextPrompt(sourceTitle, sourceThreadID, content, hasOmitted || priorTruncated, countForwardedAttachments(msgs))
}

const earlierPlanHeadRunes = 1500

func trimEarlierForwardPlans(units []forwardUnit) []forwardUnit {
	planIndexes := make([]int, 0)
	for i, unit := range units {
		if strings.HasPrefix(unit.text, "[Plan]\n") {
			planIndexes = append(planIndexes, i)
		}
	}
	planCount := len(planIndexes)
	if planCount < 2 {
		return units
	}
	for version, index := range planIndexes {
		unit := &units[index]
		body := strings.TrimPrefix(unit.text, "[Plan]\n")
		if version == planCount-1 {
			unit.text = fmt.Sprintf("[Plan] (latest of %d versions)\n", planCount) + body
			continue
		}
		if runes := []rune(body); len(runes) > earlierPlanHeadRunes {
			body = string(runes[:earlierPlanHeadRunes]) + "\n[earlier plan version trimmed; the full text is in the original chat]"
		}
		unit.text = "[Plan] (earlier version)\n" + body
	}
	return units
}

// parsePriorForwardedUnits 把前序转发上下文的 User:/Assistant: 正文拆回轮次，
// 供连续转发时按时间顺序合并到新上下文前面。
func parsePriorForwardedUnits(priorContinuation string) ([]forwardUnit, bool) {
	if strings.TrimSpace(priorContinuation) == "" {
		return nil, false
	}
	fc, ok := parseForwardedContext(priorContinuation)
	if !ok {
		return nil, false
	}
	priorTruncated := fc.Truncated
	if strings.TrimSpace(fc.Content) == "" {
		return nil, priorTruncated
	}

	var (
		units []forwardUnit
		role  string
		lines []string
	)
	flush := func() {
		if role == "" {
			return
		}
		text := strings.TrimSpace(strings.Join(lines, "\n"))
		if text != "" {
			units = append(units, forwardUnit{role: role, text: text})
		}
		lines = nil
	}
	previousBlank := true
	for _, rawLine := range strings.Split(fc.Content, "\n") {
		line := strings.TrimSuffix(rawLine, "\r")
		newRole := ""
		switch {
		case previousBlank && line == "User:":
			newRole = "user"
		case previousBlank && line == "Assistant:":
			newRole = "assistant"
		case strings.HasPrefix(line, "[…") && strings.HasSuffix(line, "…]"):
			newRole = "omitted"
		}
		if newRole != "" {
			flush()
			if newRole == "omitted" {
				priorTruncated = true
				role = ""
			} else {
				role = newRole
			}
		} else if role != "" {
			lines = append(lines, line)
		}
		previousBlank = strings.TrimSpace(line) == ""
	}
	flush()

	if len(units) == 0 {
		if trimmed := strings.TrimSpace(fc.Content); trimmed != "" {
			units = append(units, forwardUnit{role: "assistant", text: trimmed})
		}
	}
	return units, priorTruncated
}

// extractCurrentForwardUnits 从当前会话消息提取需要进入转发上下文的对话与结构化状态。
func extractCurrentForwardUnits(msgs []wire.ThreadMessage, thinkingFallbackBudget int, shortenedSuffix string) []forwardUnit {
	planDecisionTurns := make(map[int]bool)
	lastTodoIdx := -1
	var lastTodoSteps []string

	for i, m := range msgs {
		kind := ""
		if m.Kind != nil {
			kind = *m.Kind
		}
		if kind == ThreadMessageKindPlanDecision {
			if _, ok := formatPlanDecisionUnit(m); ok {
				planDecisionTurns[m.TurnIndex] = true
			}
			continue
		}
		if m.Role == "tool" {
			if steps := parseForwardTodoSteps(m); len(steps) > 0 {
				lastTodoIdx = i
				lastTodoSteps = steps
			}
		}
	}

	var (
		units          []forwardUnit
		thinkingUnits  []string
		hasSubstantive bool
	)

	for i, m := range msgs {
		kind := ""
		if m.Kind != nil {
			kind = *m.Kind
		}

		switch {
		case kind == ThreadMessageKindPlanDecision:
			if text, ok := formatPlanDecisionUnit(m); ok {
				units = append(units, forwardUnit{role: "assistant", text: text})
				hasSubstantive = true
			}
		case kind == ThreadMessageKindQuestionAnswer:
			if text, ok := formatQuestionAnswerUnit(m); ok {
				units = append(units, forwardUnit{role: "assistant", text: text})
			}
		case kind == "thinking":
			if m.Role == "assistant" {
				if trimmed := strings.TrimSpace(m.Text); trimmed != "" {
					thinkingUnits = append(thinkingUnits, trimmed)
				}
			}
		case kind == "error" || kind == "notice" || kind == "info":
			continue
		case m.Role == "tool" || kind == "tool":
			if m.Role == "tool" && forwardToolMessageName(m) == "exit_plan_mode" && !isForwardToolFailedOrBlocked(m) && !planDecisionTurns[m.TurnIndex] {
				if plan := decodeExitPlanModeText(m); plan != "" {
					units = append(units, forwardUnit{role: "assistant", text: "[Plan]\n" + plan})
					hasSubstantive = true
				}
			}
			if i == lastTodoIdx && len(lastTodoSteps) > 0 {
				units = append(units, forwardUnit{role: "assistant", text: "[Task Progress]\n" + strings.Join(lastTodoSteps, "\n")})
				hasSubstantive = true
			}
		case m.Role == "user":
			if trimmed := strings.TrimSpace(m.Text); trimmed != "" {
				units = append(units, forwardUnit{role: "user", text: trimmed})
			}
		case m.Role == "assistant":
			if trimmed := strings.TrimSpace(m.Text); trimmed != "" {
				units = append(units, forwardUnit{role: "assistant", text: trimmed})
				hasSubstantive = true
			}
		}
	}

	if !hasSubstantive && len(thinkingUnits) > 0 {
		var picked []string
		rem := thinkingFallbackBudget
		suffixRunes := []rune(shortenedSuffix)
		for i := len(thinkingUnits) - 1; i >= 0 && rem > 0; i-- {
			t := thinkingUnits[i]
			runes := []rune(t)
			if len(runes) <= rem {
				picked = append(picked, t)
				rem -= len(runes)
			} else if rem > len(suffixRunes) {
				picked = append(picked, string(runes[:rem-len(suffixRunes)])+shortenedSuffix)
				rem = 0
			} else {
				rem = 0
			}
			if rem > 2 {
				rem -= 2
			} else {
				rem = 0
			}
		}
		if len(picked) > 0 {
			for l, r := 0, len(picked)-1; l < r; l, r = l+1, r-1 {
				picked[l], picked[r] = picked[r], picked[l]
			}
			units = append(units, forwardUnit{
				role: "assistant",
				text: "[Thinking summary]\n" + strings.Join(picked, "\n\n"),
			})
		}
	}

	return units
}

func formatPlanDecisionUnit(m wire.ThreadMessage) (string, bool) {
	var rec planDecisionRecord
	if err := json.Unmarshal([]byte(m.Text), &rec); err != nil {
		return "", false
	}
	plan := strings.TrimSpace(rec.Plan)
	if plan == "" {
		return "", false
	}
	header := "[Plan (Rejected)]"
	if rec.Approved {
		header = "[Plan (Approved)]"
	}
	body := header + "\n\n" + plan
	if !rec.Approved {
		if fb := strings.TrimSpace(rec.Feedback); fb != "" {
			body += "\n\nUser feedback:\n" + fb
		}
	}
	return body, true
}

func formatQuestionAnswerUnit(m wire.ThreadMessage) (string, bool) {
	var rec questionAnswerRecord
	if err := json.Unmarshal([]byte(m.Text), &rec); err != nil || len(rec.Items) == 0 {
		return "", false
	}
	lines := make([]string, 0, 1+len(rec.Items)*2)
	lines = append(lines, "[Q&A]")
	for _, item := range rec.Items {
		q := strings.TrimSpace(item.Question)
		if q == "" {
			q = "(question)"
		}
		var clean []string
		for _, a := range item.Answers {
			if t := strings.TrimSpace(a); t != "" {
				clean = append(clean, t)
			}
		}
		ans := strings.Join(clean, " / ")
		if ans == "" {
			ans = "(skipped)"
		}
		lines = append(lines, "- Q: "+q, "  A: "+ans)
	}
	return strings.Join(lines, "\n"), true
}

func forwardToolMessageName(m wire.ThreadMessage) string {
	if m.ToolName != nil && strings.TrimSpace(*m.ToolName) != "" {
		return strings.TrimSpace(*m.ToolName)
	}
	line := strings.TrimSpace(m.Text)
	if idx := strings.IndexByte(line, '\n'); idx != -1 {
		line = line[:idx]
	}
	if idx := strings.IndexAny(line, " \t{"); idx != -1 {
		line = line[:idx]
	}
	return strings.TrimSpace(line)
}

func normalizeForwardToolName(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.LastIndex(key, "__"); idx != -1 {
		key = key[idx+2:]
	}
	if idx := strings.LastIndexAny(key, "./:"); idx != -1 {
		key = key[idx+1:]
	}
	return strings.NewReplacer("_", "", "-", "").Replace(key)
}

func isForwardToolFailedOrBlocked(m wire.ThreadMessage) bool {
	if m.ToolStatus != nil {
		st := strings.ToLower(strings.TrimSpace(*m.ToolStatus))
		if st == "failed" || st == "blocked" {
			return true
		}
		if st != "" {
			return false
		}
	}
	if strings.Contains(m.Text, "[failed]") {
		return true
	}
	if strings.Contains(m.Text, "PreToolUse:") {
		for rest := m.Text; rest != ""; {
			line, after, found := strings.Cut(rest, "\n")
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "PreToolUse:") && strings.Contains(line, " hook error:") {
				return true
			}
			if !found {
				break
			}
			rest = after
		}
	}
	return false
}

func decodeExitPlanModeText(m wire.ThreadMessage) string {
	if m.ToolInput != nil {
		if plan := decodePlanField(*m.ToolInput); plan != "" {
			return plan
		}
	}
	if idx := strings.IndexByte(m.Text, '{'); idx >= 0 {
		if plan := decodePlanField(m.Text[idx:]); plan != "" {
			return plan
		}
	}
	return ""
}

// decodePlanField 从工具输入 JSON 解析 plan 字段；支持历史 16000 字符截断后的不完整 JSON。
func decodePlanField(raw string) string {
	start := strings.IndexByte(raw, '{')
	if start < 0 {
		return ""
	}
	s := raw[start:]
	var payload struct {
		Plan string `json:"plan"`
	}
	if err := json.NewDecoder(strings.NewReader(s)).Decode(&payload); err == nil {
		return strings.TrimSpace(payload.Plan)
	}
	return decodeTruncatedJSONStringField(s, "plan")
}

func decodeTruncatedJSONStringField(s, targetKey string) string {
	if len(s) == 0 || s[0] != '{' {
		return ""
	}
	i := 1
	for i < len(s) {
		i = skipJSONWhitespace(s, i)
		if i >= len(s) || s[i] == '}' {
			break
		}
		if s[i] == ',' {
			i++
			continue
		}
		if s[i] != '"' {
			break
		}
		key, nextI, complete := readJSONStringPartial(s, i+1)
		if !complete {
			break
		}
		i = skipJSONWhitespace(s, nextI)
		if i >= len(s) || s[i] != ':' {
			break
		}
		i = skipJSONWhitespace(s, i+1)
		if i >= len(s) {
			break
		}
		if key == targetKey {
			if s[i] != '"' {
				break
			}
			val, _, valComplete := readJSONStringPartial(s, i+1)
			val = strings.TrimSpace(val)
			if val == "" {
				return ""
			}
			if !valComplete {
				return val + "\n[trimmed]"
			}
			return val
		}
		var ok bool
		i, ok = skipJSONValue(s, i)
		if !ok {
			break
		}
	}
	return ""
}

func skipJSONWhitespace(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func skipJSONValue(s string, i int) (int, bool) {
	if i >= len(s) {
		return i, false
	}
	if s[i] == '"' {
		_, next, ok := readJSONStringPartial(s, i+1)
		return next, ok
	}
	if s[i] == '{' || s[i] == '[' {
		depth := 1
		i++
		for i < len(s) && depth > 0 {
			switch s[i] {
			case '"':
				var ok bool
				_, i, ok = readJSONStringPartial(s, i+1)
				if !ok {
					return i, false
				}
			case '{', '[':
				depth++
				i++
			case '}', ']':
				depth--
				i++
			default:
				i++
			}
		}
		return i, depth == 0
	}
	for i < len(s) {
		switch s[i] {
		case ',', '}', ']', ' ', '\t', '\n', '\r':
			return i, true
		default:
			i++
		}
	}
	return i, true
}

func readJSONStringPartial(s string, start int) (string, int, bool) {
	var buf strings.Builder
	for i := start; i < len(s); {
		b := s[i]
		if b == '"' {
			return buf.String(), i + 1, true
		}
		if b == '\\' {
			if i+1 >= len(s) {
				return buf.String(), len(s), false
			}
			switch s[i+1] {
			case '"', '\\', '/':
				buf.WriteByte(s[i+1])
				i += 2
			case 'b':
				buf.WriteByte('\b')
				i += 2
			case 'f':
				buf.WriteByte('\f')
				i += 2
			case 'n':
				buf.WriteByte('\n')
				i += 2
			case 'r':
				buf.WriteByte('\r')
				i += 2
			case 't':
				buf.WriteByte('\t')
				i += 2
			case 'u':
				if i+6 > len(s) {
					return buf.String(), len(s), false
				}
				u1, ok1 := parseHex4(s[i+2 : i+6])
				if !ok1 {
					buf.WriteByte('\\')
					i++
					continue
				}
				if u1 >= 0xD800 && u1 <= 0xDBFF {
					if i+6 < len(s) && s[i+6] == '\\' && i+12 > len(s) {
						// 代理对在截断处被劈开时直接终止，不写入孤立半代理字符。
						return buf.String(), len(s), false
					}
					if i+12 <= len(s) && s[i+6] == '\\' && s[i+7] == 'u' {
						if u2, ok2 := parseHex4(s[i+8 : i+12]); ok2 {
							buf.WriteRune(utf16.DecodeRune(u1, u2))
							i += 12
							continue
						}
					}
				}
				buf.WriteRune(u1)
				i += 6
			default:
				buf.WriteByte(s[i+1])
				i += 2
			}
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		buf.WriteRune(r)
		i += size
	}
	return buf.String(), len(s), false
}

func parseHex4(s string) (rune, bool) {
	if len(s) != 4 {
		return 0, false
	}
	var v rune
	for i := 0; i < 4; i++ {
		c := s[i]
		v <<= 4
		switch {
		case c >= '0' && c <= '9':
			v |= rune(c - '0')
		case c >= 'a' && c <= 'f':
			v |= rune(c-'a') + 10
		case c >= 'A' && c <= 'F':
			v |= rune(c-'A') + 10
		default:
			return 0, false
		}
	}
	return v, true
}

func parseForwardTodoSteps(m wire.ThreadMessage) []string {
	switch normalizeForwardToolName(forwardToolMessageName(m)) {
	case "updatesteps", "todowrite", "updateplan":
	default:
		return nil
	}
	if isForwardToolFailedOrBlocked(m) {
		return nil
	}
	parse := func(raw string) []string {
		start := strings.IndexByte(raw, '{')
		if start < 0 {
			return nil
		}
		var payload struct {
			Todos []map[string]any `json:"todos"`
			Plan  []map[string]any `json:"plan"`
			Steps []map[string]any `json:"steps"`
		}
		if err := json.NewDecoder(strings.NewReader(raw[start:])).Decode(&payload); err != nil {
			return nil
		}
		rawList := payload.Steps
		if len(rawList) == 0 {
			rawList = payload.Todos
		}
		if len(rawList) == 0 {
			rawList = payload.Plan
		}
		if len(rawList) == 0 {
			return nil
		}
		steps := make([]string, 0, len(rawList))
		for _, entry := range rawList {
			title := ""
			for _, k := range []string{"title", "content", "step", "text", "task"} {
				if v, ok := entry[k].(string); ok && strings.TrimSpace(v) != "" {
					title = strings.TrimSpace(v)
					break
				}
			}
			if title == "" {
				continue
			}
			status := "pending"
			if v, ok := entry["status"].(string); ok && strings.TrimSpace(v) != "" {
				status = strings.TrimSpace(v)
			}
			steps = append(steps, fmt.Sprintf("- [%s] %s", status, title))
		}
		return steps
	}

	if m.ToolInput != nil && strings.TrimSpace(*m.ToolInput) != "" {
		if steps := parse(*m.ToolInput); len(steps) > 0 {
			return steps
		}
	}
	return parse(m.Text)
}

// CommandScope 查询执行命令所需的工作区目录与解析后的 provider。
func (b *MemoryBackend) CommandScope(ctx context.Context, threadID, projectID, provider string) (projectDir string, resolvedProvider string, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	if threadID != "" {
		td, ok := b.threads[threadID]
		if !ok {
			return "", "", &wire.RPCError{
				Code:    wire.ErrCodeResourceNotFound,
				Message: fmt.Sprintf("thread %s not found", threadID),
			}
		}
		proj, ok := b.projects[td.summary.ProjectID]
		if !ok {
			return "", "", &wire.RPCError{
				Code:    wire.ErrCodeResourceNotFound,
				Message: fmt.Sprintf("project %s not found", td.summary.ProjectID),
			}
		}
		resProvider := td.summary.Provider
		if resProvider == "" {
			resProvider = b.defaultProvider
		}
		return proj.Path, resProvider, nil
	}

	if projectID == "" {
		return "", "", &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: "projectID is required when threadID is empty",
		}
	}
	proj, ok := b.projects[projectID]
	if !ok {
		return "", "", &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("project %s not found", projectID),
		}
	}
	return proj.Path, provider, nil
}

// SettleAction 结算指定动作，若不存在则记录墓碑。
func (b *MemoryBackend) SettleAction(ctx context.Context, p wire.ThreadsSettleActionParams) (wire.ThreadsSettleActionResult, error) {
	if p.ActionJournalID != b.actionJournalID {
		return wire.ThreadsSettleActionResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcActionJournalMismatch"),
		}
	}

	if rec, ok := b.actions.get(p.ActionID); ok {
		if p.ThreadID != nil && *p.ThreadID != "" && rec.ThreadID != nil && *rec.ThreadID != "" && *p.ThreadID != *rec.ThreadID {
			return wire.ThreadsSettleActionResult{}, &wire.RPCError{
				Code:    wire.ErrCodeResourceNotFound,
				Message: "action threadID mismatch",
			}
		}
		return wire.ThreadsSettleActionResult{
			ActionStatusResult: rec,
			SafeToRecoverDraft: rec.State == wire.ActionStateFailed,
		}, nil
	}

	tombstone := wire.ActionStatusResult{
		ActionID: p.ActionID,
		State:    wire.ActionStateFailed,
		ThreadID: p.ThreadID,
		Error: &wire.ActionError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		},
	}
	b.actions.record(tombstone)

	return wire.ThreadsSettleActionResult{
		ActionStatusResult: tombstone,
		SafeToRecoverDraft: true,
	}, nil
}

// QueueList 查询指定会话的排队跟进项快照。
func (b *MemoryBackend) QueueList(ctx context.Context, threadID string) (wire.ThreadsQueueSnapshot, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	td, ok := b.threads[threadID]
	if !ok {
		return wire.ThreadsQueueSnapshot{}, &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", threadID),
		}
	}
	if td.queueRevision == 0 {
		td.queueRevision = 1
	}
	return td.snapshotLocked(), nil
}

// QueueUpdate 更新指定跟进项的文本内容。
func (b *MemoryBackend) QueueUpdate(ctx context.Context, p wire.ThreadsQueueUpdateParams) (wire.ThreadsQueueUpdateResult, error) {
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsQueueUpdateResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueUpdateResult{}, rpcErr
	}

	targetIdx := -1
	for i, fu := range td.followUps {
		if fu.ID == p.FollowUpID {
			targetIdx = i
			break
		}
	}
	if targetIdx == -1 {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("follow-up %s not found", p.FollowUpID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueUpdateResult{}, rpcErr
	}

	current := &td.followUps[targetIdx]
	if td.isPriorityFollowUpLocked(*current) {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcQueueSystemMsgNotEditable"),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueUpdateResult{}, rpcErr
	}
	rawText := current.Text
	if p.Text != nil {
		rawText = *p.Text
	}
	if p.Attachments != nil {
		atts, err := b.attachments.pinAttachments(p.Attachments)
		if err != nil {
			b.mu.Unlock()
			if p.ActionID != "" {
				rpcErr := err.(*wire.RPCError)
				b.actions.record(wire.ActionStatusResult{
					ActionID: p.ActionID, State: wire.ActionStateFailed, ThreadID: &p.ThreadID,
					Error: &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
				})
			}
			return wire.ThreadsQueueUpdateResult{}, err
		}
		for _, att := range current.Attachments {
			b.attachments.unpin(att.ID)
		}
		current.Attachments = atts
	}
	var removedIDs []string
	if strings.TrimSpace(rawText) == "" && len(current.Attachments) == 0 {
		removedIDs = append(removedIDs, p.FollowUpID)
		if b.attachments != nil {
			for _, att := range td.followUps[targetIdx].Attachments {
				b.attachments.unpin(att.ID)
			}
		}
		td.recordFollowUpEvents(newFollowUpEvent(store.FollowUpEventDropped, store.FollowUpDropEmptyEdit, td.followUps[targetIdx], p.FollowUpID))
		td.followUps = append(td.followUps[:targetIdx], td.followUps[targetIdx+1:]...)
	} else {
		td.followUps[targetIdx].Text = rawText
	}

	td.followUps = normalizeBundles(td.followUps)
	if td.queueRevision == 0 {
		td.queueRevision = 1
	}
	td.queueRevision++
	rev := td.queueRevision

	fus := td.queueSnapshotFollowUpsLocked()
	b.mu.Unlock()

	b.commitQueueChange(p.ThreadID)

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID:   p.ActionID,
			State:      wire.ActionStateAccepted,
			ThreadID:   &p.ThreadID,
			FollowUpID: &p.FollowUpID,
			Revision:   &rev,
		})
	}

	return wire.ThreadsQueueUpdateResult{
		ActionID:           p.ActionID,
		ThreadID:           p.ThreadID,
		Revision:           rev,
		FollowUps:          fus,
		RemovedFollowUpIDs: removedIDs,
	}, nil
}

// QueueRemove 移除指定跟进项（同 bundle 的全部项一并移除）。
func (b *MemoryBackend) QueueRemove(ctx context.Context, p wire.ThreadsQueueRemoveParams) (wire.ThreadsQueueRemoveResult, error) {
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsQueueRemoveResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueRemoveResult{}, rpcErr
	}

	targetIdx := -1
	for i, fu := range td.followUps {
		if fu.ID == p.FollowUpID {
			targetIdx = i
			break
		}
	}
	if targetIdx == -1 {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("follow-up %s not found", p.FollowUpID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueRemoveResult{}, rpcErr
	}

	target := td.followUps[targetIdx]
	// priority 条目（系统消息）不可撤回：目标在 bundle 里时，任一同组条目是系统消息也拒绝。
	for _, fu := range td.followUps {
		sameBundle := target.BundleID != nil && *target.BundleID != "" &&
			fu.BundleID != nil && *fu.BundleID == *target.BundleID
		if (sameBundle || fu.ID == target.ID) && td.isPriorityFollowUpLocked(fu) {
			b.mu.Unlock()
			rpcErr := &wire.RPCError{
				Code:    wire.ErrCodeOperationRejected,
				Message: locale.T("rpcQueueSystemMsgNotRemovable"),
			}
			if p.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: p.ActionID,
					State:    wire.ActionStateFailed,
					ThreadID: &p.ThreadID,
					Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
				})
			}
			return wire.ThreadsQueueRemoveResult{}, rpcErr
		}
	}
	var removedIDs []string
	var removedFUs []wire.FollowUp
	var remaining []wire.FollowUp

	if target.BundleID != nil && *target.BundleID != "" {
		bid := *target.BundleID
		for _, fu := range td.followUps {
			if fu.BundleID != nil && *fu.BundleID == bid {
				removedIDs = append(removedIDs, fu.ID)
				removedFUs = append(removedFUs, fu)
			} else {
				remaining = append(remaining, fu)
			}
		}
	} else {
		for _, fu := range td.followUps {
			if fu.ID == p.FollowUpID {
				removedIDs = append(removedIDs, fu.ID)
				removedFUs = append(removedFUs, fu)
			} else {
				remaining = append(remaining, fu)
			}
		}
	}

	if b.attachments != nil {
		for _, fu := range removedFUs {
			for _, att := range fu.Attachments {
				b.attachments.unpin(att.ID)
			}
		}
	}

	for _, fu := range removedFUs {
		td.recordFollowUpEvents(newFollowUpEvent(store.FollowUpEventDropped, store.FollowUpDropUserRemove, fu, p.FollowUpID))
	}

	td.followUps = normalizeBundles(remaining)
	if td.queueRevision == 0 {
		td.queueRevision = 1
	}
	td.queueRevision++
	rev := td.queueRevision

	fus := td.queueSnapshotFollowUpsLocked()
	b.mu.Unlock()

	b.commitQueueChange(p.ThreadID)

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID:   p.ActionID,
			State:      wire.ActionStateAccepted,
			ThreadID:   &p.ThreadID,
			FollowUpID: &p.FollowUpID,
			Revision:   &rev,
		})
	}

	return wire.ThreadsQueueRemoveResult{
		ActionID:           p.ActionID,
		ThreadID:           p.ThreadID,
		Revision:           rev,
		FollowUps:          fus,
		RemovedFollowUpIDs: removedIDs,
	}, nil
}

// QueueMove 把指定跟进项所在的 bundle 整组移动到 beforeFollowUpID 之前。
// beforeFollowUpID 为空表示移到队尾；移动后顺序不变（例如目标就在同一 bundle 内）视为无操作，不递增 revision。
func (b *MemoryBackend) QueueMove(ctx context.Context, p wire.ThreadsQueueMoveParams) (wire.ThreadsQueueMoveResult, error) {
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsQueueMoveResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}
	// fail 在解锁后记录动作失败结果，避免持锁调用动作表。
	fail := func(code int, message string) (wire.ThreadsQueueMoveResult, error) {
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: code, Message: message},
			})
		}
		return wire.ThreadsQueueMoveResult{}, &wire.RPCError{Code: code, Message: message}
	}

	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		return fail(wire.ErrCodeResourceNotFound, fmt.Sprintf("thread %s not found", p.ThreadID))
	}

	moveIdx := -1
	for i, fu := range td.followUps {
		if fu.ID == p.FollowUpID {
			moveIdx = i
			break
		}
	}
	if moveIdx == -1 {
		b.mu.Unlock()
		return fail(wire.ErrCodeResourceNotFound, fmt.Sprintf("follow-up %s not found", p.FollowUpID))
	}

	// 与 QueueRemove 一致：bundle 成员按 bundleID 全量判定，移动时整组一起走。
	key := followUpBundleKey(td.followUps[moveIdx])
	moved := make([]wire.FollowUp, 0, 1)
	rest := make([]wire.FollowUp, 0, len(td.followUps))
	for _, fu := range td.followUps {
		if followUpBundleKey(fu) == key {
			moved = append(moved, fu)
		} else {
			rest = append(rest, fu)
		}
	}

	insertAt := len(rest)
	if p.BeforeFollowUpID != "" {
		insertAt = -1
		for i, fu := range rest {
			if fu.ID == p.BeforeFollowUpID {
				insertAt = i
				break
			}
		}
		if insertAt == -1 {
			if hasFollowUpID(moved, p.BeforeFollowUpID) {
				// 目标落在被移动的 bundle 内：插到 bundle 原来的位置，即保持原顺序，
				// 后面的顺序比较会把它识别为无操作。
				insertAt = 0
				for _, fu := range td.followUps {
					if followUpBundleKey(fu) == key {
						break
					}
					insertAt++
				}
			} else {
				b.mu.Unlock()
				return fail(wire.ErrCodeResourceNotFound, fmt.Sprintf("follow-up %s not found", p.BeforeFollowUpID))
			}
		}
	}

	merged := make([]wire.FollowUp, 0, len(td.followUps))
	merged = append(merged, rest[:insertAt]...)
	merged = append(merged, moved...)
	merged = append(merged, rest[insertAt:]...)

	if sameFollowUpOrder(td.followUps, merged) {
		rev := td.queueRevision
		if rev == 0 {
			rev = 1
		}
		fus := td.queueSnapshotFollowUpsLocked()
		b.mu.Unlock()
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID:   p.ActionID,
				State:      wire.ActionStateAccepted,
				ThreadID:   &p.ThreadID,
				FollowUpID: &p.FollowUpID,
				Revision:   &rev,
			})
		}
		return wire.ThreadsQueueMoveResult{
			ActionID:  p.ActionID,
			ThreadID:  p.ThreadID,
			Revision:  rev,
			FollowUps: fus,
		}, nil
	}

	td.followUps = merged
	if td.queueRevision == 0 {
		td.queueRevision = 1
	}
	td.queueRevision++
	rev := td.queueRevision

	fus := td.queueSnapshotFollowUpsLocked()
	b.mu.Unlock()

	b.commitQueueChange(p.ThreadID)

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID:   p.ActionID,
			State:      wire.ActionStateAccepted,
			ThreadID:   &p.ThreadID,
			FollowUpID: &p.FollowUpID,
			Revision:   &rev,
		})
	}

	return wire.ThreadsQueueMoveResult{
		ActionID:  p.ActionID,
		ThreadID:  p.ThreadID,
		Revision:  rev,
		FollowUps: fus,
	}, nil
}

// followUpBundleKey 返回跟进项的分组键：有 bundleID 时按 bundle，否则按单项自身。
func followUpBundleKey(fu wire.FollowUp) string {
	if fu.BundleID != nil && *fu.BundleID != "" {
		return "bundle:" + *fu.BundleID
	}
	return "followup:" + fu.ID
}

// sameFollowUpOrder 判断两段跟进项的顺序是否完全一致。
func sameFollowUpOrder(a, b []wire.FollowUp) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

// hasFollowUpID 判断跟进项列表里是否包含指定 ID。
func hasFollowUpID(items []wire.FollowUp, id string) bool {
	for _, fu := range items {
		if fu.ID == id {
			return true
		}
	}
	return false
}

// QueueSendNow 立即发送指定跟进项（整组 bundle）。
func (b *MemoryBackend) QueueSendNow(ctx context.Context, p wire.ThreadsQueueSendNowParams) (wire.ThreadsQueueSendNowResult, error) {
	b.cancelAutoContinue(p.ThreadID)
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsQueueSendNowResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueSendNowResult{}, rpcErr
	}

	// C-ST-07：出队会向会话追加用户消息，先确保历史已回载。
	if err := b.ensureMessagesLocked(td, p.ThreadID); err != nil {
		b.mu.Unlock()
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: wire.InternalError, Message: err.Error()},
			})
		}
		return wire.ThreadsQueueSendNowResult{}, err
	}
	b.touchThreadLocked(td)

	targetIdx := -1
	for i, fu := range td.followUps {
		if fu.ID == p.FollowUpID {
			targetIdx = i
			break
		}
	}
	if targetIdx == -1 {
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("follow-up %s not found", p.FollowUpID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueSendNowResult{}, rpcErr
	}

	target := td.followUps[targetIdx]
	var extracted []wire.FollowUp
	var remaining []wire.FollowUp

	if target.BundleID != nil && *target.BundleID != "" {
		bid := *target.BundleID
		for _, fu := range td.followUps {
			if fu.BundleID != nil && *fu.BundleID == bid {
				extracted = append(extracted, fu)
			} else {
				remaining = append(remaining, fu)
			}
		}
	} else {
		for _, fu := range td.followUps {
			if fu.ID == p.FollowUpID {
				extracted = append(extracted, fu)
			} else {
				remaining = append(remaining, fu)
			}
		}
	}

	removedIDs := make([]string, len(extracted))
	texts := make([]string, len(extracted))
	var extractedAtts []wire.Attachment
	for i, fu := range extracted {
		removedIDs[i] = fu.ID
		texts[i] = fu.Text
		extractedAtts = append(extractedAtts, fu.Attachments...)
	}
	combinedText := strings.Join(texts, "\n\n")
	// 与 startNextQueuedTurnLocked 一致：取被选中项中第一个非空 Kind（如 host_event），
	// 让出队开出的这一轮用户消息与 CurrentTurnInput 都保留原本的 Kind。
	combinedKind := ""
	for _, fu := range extracted {
		if fu.Kind != "" {
			combinedKind = fu.Kind
			break
		}
	}

	var mediaRefs []wire.MediaRef
	var imagePaths []string
	if !td.summary.IsRunning {
		if b.ctx.Err() != nil {
			b.mu.Unlock()
			return wire.ThreadsQueueSendNowResult{}, &wire.RPCError{Code: wire.ErrCodeOperationRejected, Message: locale.T("rpcHostShuttingDown")}
		}
		var attIDs []string
		for _, att := range extractedAtts {
			attIDs = append(attIDs, att.ID)
		}
		var err error
		mediaRefs, imagePaths, err = b.consumeAttachmentsLocked(p.ThreadID, attIDs, true)
		if err != nil {
			b.mu.Unlock()
			if p.ActionID != "" {
				rpcErr := err.(*wire.RPCError)
				b.actions.record(wire.ActionStatusResult{
					ActionID: p.ActionID, State: wire.ActionStateFailed, ThreadID: &p.ThreadID,
					Error: &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
				})
			}
			return wire.ThreadsQueueSendNowResult{}, err
		}
	}

	td.followUps = normalizeBundles(remaining)
	if td.queueRevision == 0 {
		td.queueRevision = 1
	}
	td.queueRevision++
	rev := td.queueRevision

	isRunning := td.summary.IsRunning
	var nextStarted *startedTurn

	if !isRunning {
		// 空闲时在同一临界区内直接开启一轮，避免「先出队、后异步发送」的空档中被插队或丢失消息。
		if b.ctx.Err() == nil {
			nextStarted = b.startTurnLocked(td, combinedText, combinedKind)
			if len(extracted) > 0 {
				b.bindDeliveryLocked(td, nextStarted, extracted[0].ID)
			}
			for _, fu := range extracted {
				td.recordFollowUpEvents(newFollowUpEvent(store.FollowUpEventDispatching, "send_now", fu, nextStarted.turnID))
			}
			if len(mediaRefs) > 0 {
				nextStarted.userMsg.Media = mediaRefs
				if len(td.messages) > 0 && td.messages[len(td.messages)-1].ID == nextStarted.userMsg.ID {
					td.messages[len(td.messages)-1].Media = mediaRefs
				}
				nextStarted.imagePaths = imagePaths
				nextStarted.imageNames = mediaRefNames(mediaRefs)
			}
		} else {
			// 服务正在关闭：项已被移除但不会开轮，如实记录为丢弃，不能谎报投递。
			for _, fu := range extracted {
				td.recordFollowUpEvents(newFollowUpEvent(store.FollowUpEventDropped, store.FollowUpDropSendAborted, fu, fu.ID))
			}
		}
	} else {
		if td.pendingSend == nil {
			runTurnID := td.runTurnID
			td.pendingSend = &wire.FollowUp{
				ID:          newUUID(),
				Text:        combinedText,
				Kind:        combinedKind,
				Attachments: extractedAtts,
				CreatedAt:   time.Now().UTC().Format(time.RFC3339Nano),
				BundleID:    nil,
			}
			for _, fu := range extracted {
				sourceID := runTurnID
				if sourceID == "" {
					sourceID = td.pendingSend.ID
				}
				td.recordFollowUpEvents(newFollowUpEvent(store.FollowUpEventSteered, "send_now_interrupt", fu, sourceID))
			}
			if td.runCancel != nil {
				td.runCancel()
			}
		} else {
			td.followUps = append(extracted, td.followUps...)
			td.followUps = normalizeBundles(td.followUps)
			removedIDs = []string{}
		}
	}

	fus := td.queueSnapshotFollowUpsLocked()
	b.mu.Unlock()

	if nextStarted != nil {
		// 正文先落库再删队列行，崩溃时最多重复出现一条已写正文的排队项，不会丢消息。
		b.persistMessages(p.ThreadID, []wire.ThreadMessage{nextStarted.userMsg})
		b.recordDispatchingForTurn(p.ThreadID, nextStarted)
	}
	b.commitQueueChange(p.ThreadID)

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID:   p.ActionID,
			State:      wire.ActionStateAccepted,
			ThreadID:   &p.ThreadID,
			FollowUpID: &p.FollowUpID,
			Revision:   &rev,
		})
	}

	if nextStarted != nil {
		if nextStarted.titleChanged {
			b.persistThreadTitle(p.ThreadID, nextStarted.currentSummary.Title)
		}
		b.hub.Flush(p.ThreadID)
		b.hub.BeginRun(p.ThreadID)
		b.hub.Publish(p.ThreadID, []wire.ThreadMessage{nextStarted.userMsg}, nil, nextStarted.currentSummary)
		b.launchTurnRun(p.ThreadID, nextStarted, combinedText)
	}

	return wire.ThreadsQueueSendNowResult{
		ActionID:           p.ActionID,
		ThreadID:           p.ThreadID,
		Revision:           rev,
		FollowUps:          fus,
		RemovedFollowUpIDs: removedIDs,
	}, nil
}

// QueueInterruptAndSend 中断当前执行轮次并在停止后优先发送新消息。
func (b *MemoryBackend) QueueInterruptAndSend(ctx context.Context, p wire.ThreadsQueueInterruptAndSendParams) (wire.ThreadsQueueInterruptAndSendResult, error) {
	b.cancelAutoContinue(p.ThreadID)
	if p.ActionID != "" && b.isTombstoned(p.ActionID) {
		return wire.ThreadsQueueInterruptAndSendResult{}, &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: "动作已被客户端结算取消，未曾执行",
		}
	}

	if (p.Text == nil || strings.TrimSpace(*p.Text) == "") && len(p.Attachments) == 0 {
		rpcErr := &wire.RPCError{
			Code:    wire.InvalidParams,
			Message: "text is required",
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueInterruptAndSendResult{}, rpcErr
	}

	if p.Text == nil {
		text := ""
		p.Text = &text
	}
	queueAtts, err := b.attachments.pinAttachments(p.Attachments)
	if err != nil {
		if p.ActionID != "" {
			rpcErr := err.(*wire.RPCError)
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID, State: wire.ActionStateFailed, ThreadID: &p.ThreadID,
				Error: &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueInterruptAndSendResult{}, err
	}

	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		if b.attachments != nil {
			for _, att := range queueAtts {
				b.attachments.unpin(att.ID)
			}
		}
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueInterruptAndSendResult{}, rpcErr
	}

	sendToBee := b.swarmSendToBee
	hasWorkingBees := b.swarmHasWorkingBees
	b.mu.Unlock()

	// Swarm 路由在锁外运行，也适用于主会话空闲、只有 bee 工作的情况。
	var beeID string
	if sendToBee != nil && len(queueAtts) == 0 {
		var err error
		beeID, err = sendToBee(ctx, p.ThreadID, *p.Text)
		if err != nil {
			if b.attachments != nil {
				for _, att := range queueAtts {
					b.attachments.unpin(att.ID)
				}
			}
			if p.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: p.ActionID, ThreadID: &p.ThreadID, State: wire.ActionStateFailed,
					Error: &wire.ActionError{Code: wire.ErrCodeOperationRejected, Message: err.Error()},
				})
			}
			return wire.ThreadsQueueInterruptAndSendResult{}, err
		}
	}
	if beeID != "" {
		if b.attachments != nil {
			for _, att := range queueAtts {
				b.attachments.unpin(att.ID)
			}
		}
		b.mu.Lock()
		var snap wire.ThreadsQueueSnapshot
		if td, ok := b.threads[p.ThreadID]; ok {
			snap = td.snapshotLocked()
		}
		b.mu.Unlock()

		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateAccepted,
				ThreadID: &p.ThreadID,
			})
		}

		return wire.ThreadsQueueInterruptAndSendResult{
			ActionID:   p.ActionID,
			ThreadID:   p.ThreadID,
			State:      wire.ThreadsQueueInterruptStateSentToSwarm,
			TurnID:     nil,
			FollowUpID: nil,
			Queue:      snap,
		}, nil
	}

	if hasWorkingBees != nil && hasWorkingBees(p.ThreadID) {
		b.mu.Lock()
		td, ok := b.threads[p.ThreadID]
		if !ok {
			if b.attachments != nil {
				for _, att := range queueAtts {
					b.attachments.unpin(att.ID)
				}
			}
			b.mu.Unlock()
			rpcErr := &wire.RPCError{
				Code:    wire.ErrCodeResourceNotFound,
				Message: fmt.Sprintf("thread %s not found", p.ThreadID),
			}
			if p.ActionID != "" {
				b.actions.record(wire.ActionStatusResult{
					ActionID: p.ActionID,
					State:    wire.ActionStateFailed,
					ThreadID: &p.ThreadID,
					Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
				})
			}
			return wire.ThreadsQueueInterruptAndSendResult{}, rpcErr
		}

		fuID := newUUID()
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		fu := wire.FollowUp{
			ID:          fuID,
			Text:        *p.Text,
			Attachments: queueAtts,
			CreatedAt:   nowStr,
			BundleID:    nil,
		}
		td.followUps = append(td.followUps, fu)
		if td.queueRevision == 0 {
			td.queueRevision = 1
		}
		td.queueRevision++
		rev := td.queueRevision
		snap := td.snapshotLocked()
		b.mu.Unlock()

		b.commitQueueChange(p.ThreadID)

		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID:   p.ActionID,
				State:      wire.ActionStateAccepted,
				ThreadID:   &p.ThreadID,
				FollowUpID: &fuID,
				Revision:   &rev,
			})
		}

		return wire.ThreadsQueueInterruptAndSendResult{
			ActionID:   p.ActionID,
			ThreadID:   p.ThreadID,
			State:      wire.ThreadsQueueInterruptStateQueued,
			TurnID:     nil,
			FollowUpID: &fuID,
			Queue:      snap,
		}, nil
	}

	queueWhileRunning := b.generalSettings().Session.QueueWhileRunning
	b.mu.Lock()
	td, ok = b.threads[p.ThreadID]
	if !ok {
		if b.attachments != nil {
			for _, att := range queueAtts {
				b.attachments.unpin(att.ID)
			}
		}
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeResourceNotFound,
			Message: fmt.Sprintf("thread %s not found", p.ThreadID),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueInterruptAndSendResult{}, rpcErr
	}
	if !td.summary.IsRunning {
		if b.attachments != nil {
			for _, att := range queueAtts {
				b.attachments.unpin(att.ID)
			}
		}
		b.mu.Unlock()
		rpcErr := &wire.RPCError{
			Code:    wire.ErrCodeOperationRejected,
			Message: locale.T("rpcThreadNotRunningNoInterrupt"),
		}
		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID: p.ActionID,
				State:    wire.ActionStateFailed,
				ThreadID: &p.ThreadID,
				Error:    &wire.ActionError{Code: rpcErr.Code, Message: rpcErr.Message},
			})
		}
		return wire.ThreadsQueueInterruptAndSendResult{}, rpcErr
	}

	if queueWhileRunning {
		fuID := newUUID()
		nowStr := time.Now().UTC().Format(time.RFC3339Nano)
		fu := wire.FollowUp{
			ID:          fuID,
			Text:        *p.Text,
			Attachments: queueAtts,
			CreatedAt:   nowStr,
			BundleID:    nil,
		}
		td.followUps = append(td.followUps, fu)
		if td.queueRevision == 0 {
			td.queueRevision = 1
		}
		td.queueRevision++
		rev := td.queueRevision
		snap := td.snapshotLocked()
		b.mu.Unlock()

		b.commitQueueChange(p.ThreadID)

		if p.ActionID != "" {
			b.actions.record(wire.ActionStatusResult{
				ActionID:   p.ActionID,
				State:      wire.ActionStateAccepted,
				ThreadID:   &p.ThreadID,
				FollowUpID: &fuID,
				Revision:   &rev,
			})
		}

		return wire.ThreadsQueueInterruptAndSendResult{
			ActionID:   p.ActionID,
			ThreadID:   p.ThreadID,
			State:      wire.ThreadsQueueInterruptStateQueued,
			TurnID:     nil,
			FollowUpID: &fuID,
			Queue:      snap,
		}, nil
	}

	turnID := td.runTurnID
	fuID := newUUID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	td.setPendingSendLocked(wire.FollowUp{
		ID:          fuID,
		Text:        *p.Text,
		Attachments: queueAtts,
		CreatedAt:   now,
		BundleID:    nil,
	})

	_, batch, err := b.interruptLocked(td, turnID)

	snap := td.snapshotLocked()
	b.mu.Unlock()

	b.commitQueueChange(p.ThreadID)
	b.finishWithdraw(batch, withdrawInterrupt)
	if err != nil {
		return wire.ThreadsQueueInterruptAndSendResult{}, err
	}

	if p.ActionID != "" {
		b.actions.record(wire.ActionStatusResult{
			ActionID:   p.ActionID,
			State:      wire.ActionStateAccepted,
			ThreadID:   &p.ThreadID,
			TurnID:     &turnID,
			FollowUpID: &fuID,
		})
	}

	return wire.ThreadsQueueInterruptAndSendResult{
		ActionID:   p.ActionID,
		ThreadID:   p.ThreadID,
		State:      wire.ThreadsQueueInterruptStateStopping,
		TurnID:     &turnID,
		FollowUpID: &fuID,
		Queue:      snap,
	}, nil
}

// SetBulkClock 设置批量操作撤销窗口的时钟函数，便于测试注入。
func (b *MemoryBackend) SetBulkClock(now func() time.Time) {
	b.bulk.mu.Lock()
	defer b.bulk.mu.Unlock()
	b.bulk.now = now
}

// BulkPreview 预览符合批量清理条件的会话列表，以及跳过的运行中会话数量。
func (b *MemoryBackend) BulkPreview(ctx context.Context, projectID string, before *time.Time, includePinned, includeDormant bool) (threadIDs []string, skippedRunning int, err error) {
	b.mu.Lock()
	type cand struct {
		id        string
		sortOrder int64
		updatedAt string
		isRunning bool
	}
	var cands []cand
	for _, t := range b.threads {
		s := t.summary
		if s.ProjectID != projectID {
			continue
		}
		if s.IsArchived {
			continue
		}
		if isHelperThread(s) {
			continue
		}
		if before != nil {
			ut, err := parseTime(s.UpdatedAt)
			if err == nil && !ut.Before(*before) {
				continue
			}
		}
		if s.IsPinned && !includePinned {
			continue
		}
		if s.IsDormant && !includeDormant {
			continue
		}
		cands = append(cands, cand{
			id:        s.ID,
			sortOrder: t.sortOrder,
			updatedAt: s.UpdatedAt,
			isRunning: s.IsRunning,
		})
	}
	b.mu.Unlock()

	// 稳定排序，与 ListThreads 一致（sortOrder 升序，UpdatedAt 降序）
	sort.SliceStable(cands, func(i, j int) bool {
		if cands[i].sortOrder != cands[j].sortOrder {
			return cands[i].sortOrder < cands[j].sortOrder
		}
		ti, errI := parseTime(cands[i].updatedAt)
		tj, errJ := parseTime(cands[j].updatedAt)
		if errI == nil && errJ == nil && !ti.Equal(tj) {
			return ti.After(tj)
		}
		return cands[i].updatedAt > cands[j].updatedAt
	})

	res := make([]string, 0, len(cands))
	for _, c := range cands {
		if c.isRunning || b.hasWorkingSwarmBees(c.id) {
			skippedRunning++
			continue
		}
		res = append(res, c.id)
	}
	return res, skippedRunning, nil
}

// BulkArchive 批量归档指定会话，跳过运行中会话，返回用于撤销的 token。
func (b *MemoryBackend) BulkArchive(ctx context.Context, projectID string, threadIDs []string) (token string, skippedRunning int, err error) {
	var snapshots []bulkThreadSnapshot
	trueVal := true

	for _, tid := range threadIDs {
		b.mu.Lock()
		td, ok := b.threads[tid]
		if !ok || td.summary.ProjectID != projectID {
			b.mu.Unlock()
			continue
		}
		s := b.summaryForPublishLocked(td)
		b.mu.Unlock()

		if s.IsRunning || b.hasWorkingSwarmBees(tid) {
			skippedRunning++
			continue
		}

		var dormantAt *time.Time
		if st, ok := b.ThreadDormantAt(tid); ok {
			dormantAt = &st
		}

		snapshots = append(snapshots, bulkThreadSnapshot{
			ThreadID:   tid,
			IsArchived: s.IsArchived,
			IsPinned:   s.IsPinned,
			IsDormant:  s.IsDormant,
			DormantAt:  dormantAt,
			HasUnread:  s.HasUnread,
		})

		if _, err := b.UpdateThread(ctx, wire.ThreadUpdateParams{
			ThreadID: tid,
			Archived: &trueVal,
		}); err != nil {
			return "", skippedRunning, err
		}
	}

	if len(snapshots) == 0 {
		return "", skippedRunning, nil
	}

	token = generateBulkToken()
	now := b.bulk.getNow()

	b.bulk.mu.Lock()
	if b.bulk.ops == nil {
		b.bulk.ops = make(map[string]bulkOperation)
	}
	b.bulk.cleanupExpiredLocked(now)
	b.bulk.ops[token] = bulkOperation{
		kind:      "archive",
		projectID: projectID,
		createdAt: now,
		snapshots: snapshots,
	}
	b.bulk.mu.Unlock()

	return token, skippedRunning, nil
}

// BulkMarkDormant 批量休眠指定会话，按传入顺序设置微小递减的 dormantAt，跳过运行中会话。
func (b *MemoryBackend) BulkMarkDormant(ctx context.Context, projectID string, threadIDs []string) (token string, skippedRunning int, err error) {
	var snapshots []bulkThreadSnapshot
	var validThreadIDs []string

	for _, tid := range threadIDs {
		b.mu.Lock()
		td, ok := b.threads[tid]
		if !ok || td.summary.ProjectID != projectID {
			b.mu.Unlock()
			continue
		}
		s := b.summaryForPublishLocked(td)
		b.mu.Unlock()

		if s.IsRunning || b.hasWorkingSwarmBees(tid) {
			skippedRunning++
			continue
		}

		var dormantAt *time.Time
		if st, ok := b.ThreadDormantAt(tid); ok {
			dormantAt = &st
		}

		snapshots = append(snapshots, bulkThreadSnapshot{
			ThreadID:   tid,
			IsArchived: s.IsArchived,
			IsPinned:   s.IsPinned,
			IsDormant:  s.IsDormant,
			DormantAt:  dormantAt,
			HasUnread:  s.HasUnread,
		})
		validThreadIDs = append(validThreadIDs, tid)
	}

	if len(snapshots) == 0 {
		return "", skippedRunning, nil
	}

	trueVal := true
	now := b.bulk.getNow()

	for i, tid := range validThreadIDs {
		if _, err := b.UpdateThread(ctx, wire.ThreadUpdateParams{
			ThreadID: tid,
			Dormant:  &trueVal,
		}); err != nil {
			return "", skippedRunning, err
		}
		targetDormantAt := now.Add(-time.Duration(i) * time.Millisecond)
		if err := b.SetThreadDormantAt(ctx, tid, targetDormantAt); err != nil {
			return "", skippedRunning, err
		}
	}

	token = generateBulkToken()

	b.bulk.mu.Lock()
	if b.bulk.ops == nil {
		b.bulk.ops = make(map[string]bulkOperation)
	}
	b.bulk.cleanupExpiredLocked(now)
	b.bulk.ops[token] = bulkOperation{
		kind:      "dormant",
		projectID: projectID,
		createdAt: now,
		snapshots: snapshots,
	}
	b.bulk.mu.Unlock()

	return token, skippedRunning, nil
}

// BulkMarkRead 批量标记已读，仅处理存在未读状态的会话。
func (b *MemoryBackend) BulkMarkRead(ctx context.Context, projectID string, threadIDs []string) (string, error) {
	var snapshots []bulkThreadSnapshot
	trueVal := true

	for _, tid := range threadIDs {
		b.mu.Lock()
		td, ok := b.threads[tid]
		if !ok || td.summary.ProjectID != projectID {
			b.mu.Unlock()
			continue
		}
		s := b.summaryForPublishLocked(td)
		b.mu.Unlock()

		if !s.HasUnread {
			continue
		}

		var dormantAt *time.Time
		if st, ok := b.ThreadDormantAt(tid); ok {
			dormantAt = &st
		}

		snapshots = append(snapshots, bulkThreadSnapshot{
			ThreadID:   tid,
			IsArchived: s.IsArchived,
			IsPinned:   s.IsPinned,
			IsDormant:  s.IsDormant,
			DormantAt:  dormantAt,
			HasUnread:  s.HasUnread,
		})

		if _, err := b.UpdateThread(ctx, wire.ThreadUpdateParams{
			ThreadID: tid,
			Read:     &trueVal,
		}); err != nil {
			return "", err
		}
	}

	if len(snapshots) == 0 {
		return "", nil
	}

	token := generateBulkToken()
	now := b.bulk.getNow()

	b.bulk.mu.Lock()
	if b.bulk.ops == nil {
		b.bulk.ops = make(map[string]bulkOperation)
	}
	b.bulk.cleanupExpiredLocked(now)
	b.bulk.ops[token] = bulkOperation{
		kind:      "markRead",
		projectID: projectID,
		createdAt: now,
		snapshots: snapshots,
	}
	b.bulk.mu.Unlock()

	return token, nil
}

// UndoBulkOperation 根据 token 与 projectID 撤销批量操作，恢复所有受影响会话的历史状态。
func (b *MemoryBackend) UndoBulkOperation(ctx context.Context, projectID, token string) error {
	b.bulk.mu.Lock()
	op, exists := b.bulk.ops[token]
	if !exists || op.projectID != projectID {
		b.bulk.mu.Unlock()
		return ErrBulkUndoNotFound
	}
	now := b.bulk.getNow()
	if now.Sub(op.createdAt) > BulkUndoWindow {
		delete(b.bulk.ops, token)
		b.bulk.mu.Unlock()
		return ErrBulkUndoExpired
	}
	// 先消费 token，避免并发重复撤销导致状态被反复覆盖。
	delete(b.bulk.ops, token)
	b.bulk.mu.Unlock()

	for _, snap := range op.snapshots {
		b.mu.Lock()
		_, exists := b.threads[snap.ThreadID]
		b.mu.Unlock()
		if !exists {
			continue
		}

		archived := snap.IsArchived
		dormant := snap.IsDormant
		pinned := snap.IsPinned

		// 1. 恢复归档与休眠状态
		if _, err := b.UpdateThread(ctx, wire.ThreadUpdateParams{
			ThreadID: snap.ThreadID,
			Archived: &archived,
			Dormant:  &dormant,
		}); err != nil {
			return err
		}

		// 2. 若原存在休眠时间，恢复 dormantAt
		if snap.DormantAt != nil {
			if err := b.SetThreadDormantAt(ctx, snap.ThreadID, *snap.DormantAt); err != nil {
				return err
			}
		}

		// 3. 恢复置顶状态（UpdateThread 休眠或归档时会清除置顶，因此置顶恢复置于其后）
		if _, err := b.UpdateThread(ctx, wire.ThreadUpdateParams{
			ThreadID: snap.ThreadID,
			Pinned:   &pinned,
		}); err != nil {
			return err
		}

		// 4. 恢复未读状态
		var (
			unreadChanged  bool
			updatedSummary wire.ThreadSummary
		)
		b.mu.Lock()
		if td, ok := b.threads[snap.ThreadID]; ok {
			if td.summary.HasUnread != snap.HasUnread {
				td.summary.HasUnread = snap.HasUnread
				unreadChanged = true
				updatedSummary = b.summaryForPublishLocked(td)
			}
		}
		b.mu.Unlock()

		if unreadChanged && b.hub != nil {
			b.hub.Publish(snap.ThreadID, nil, nil, updatedSummary)
		}
	}

	return nil
}

// worktreeIdleWindow 为会话最近活动判定窗口：窗口内的会话路径视为仍在使用。
const worktreeIdleWindow = 10 * time.Minute

// worktreeMoveGateLocked 检查会话是否可迁入 Worktree，返回不可迁入的原因（空串表示可迁入）与项目根目录。调用方须持有 b.mu。
func (b *MemoryBackend) worktreeMoveGateLocked(td *memoryThread) (reason, projectPath string) {
	proj, ok := b.projects[td.summary.ProjectID]
	if ok {
		projectPath = proj.Path
	}
	switch {
	case td.summary.IsArchived:
		reason = locale.T("rpcWorktreeMoveArchived")
	case projectPath == "":
		reason = locale.T("rpcWorktreeMoveNoProjectPath")
	case td.workDir != "" && !samePath(td.workDir, projectPath):
		reason = locale.T("rpcWorktreeMoveAlreadyInWorktree")
	case td.summary.IsRunning || td.runTurnID != "" || td.runCancel != nil:
		reason = locale.T("rpcWorktreeMoveRunning")
	case len(td.followUps) > 0 || td.pendingSend != nil:
		reason = locale.T("rpcWorktreeMoveQueueNotEmpty")
	}
	return reason, projectPath
}

// worktreeMoveSlug 把标题转为分支名片段：仅保留 ASCII 字母数字，其余折叠为 "-"。
func worktreeMoveSlug(title string) string {
	var sb strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			sb.WriteRune(r)
			dash = false
		} else if !dash && sb.Len() > 0 {
			sb.WriteByte('-')
			dash = true
		}
	}
	slug := strings.Trim(sb.String(), "-")
	if len(slug) > 48 {
		slug = strings.Trim(slug[:48], "-")
	}
	return slug
}

func worktreeMoveShortID(threadID string) string {
	if len(threadID) > 8 {
		return threadID[:8]
	}
	return threadID
}

func worktreeMoveBranchName(title, threadID string) string {
	if slug := worktreeMoveSlug(title); slug != "" {
		return slug
	}
	return "mcode/" + worktreeMoveShortID(threadID)
}

// worktreeMoveModelSlug 把模型输出归一化为本地 slug：先 trim 并去掉 mcode/ 前缀；
// 结果为 "task" 时返回空串——"task" 是 textgen.BranchName 在模型失败且标题无 ASCII
// 单词时的最终兜底值，此时交给本地 worktreeMoveBranchName 处理。
func worktreeMoveModelSlug(name string) string {
	name = strings.TrimSpace(name)
	name = strings.TrimPrefix(name, textgen.BranchPrefix)
	if name == "task" {
		return ""
	}
	return worktreeMoveSlug(name)
}

// generateWorktreeMoveBranch 生成 handoff 预览的推荐分支名；默认走 textgen 模型生成
// （8 秒超时），去掉分支前缀后归一化为本地 slug。失败或结果为空时返回
// 空串，由调用方回退本地 worktreeMoveBranchName。测试中可替换该变量以避免调用真实 CLI。
var generateWorktreeMoveBranch = func(ctx context.Context, provider, title string) string {
	if strings.TrimSpace(provider) == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	return worktreeMoveModelSlug(textgen.BranchName(ctx, provider, textgen.CheapestModel(provider), title))
}

// worktreeMoveSuggestedBranch 返回 handoff 预览的建议分支名：优先采用模型生成结果并统一
// 归一化为本地 slug；生成失败或结果为空时回退本地 worktreeMoveBranchName。
func worktreeMoveSuggestedBranch(ctx context.Context, provider, title, threadID string) string {
	if slug := worktreeMoveModelSlug(generateWorktreeMoveBranch(ctx, provider, title)); slug != "" {
		return slug
	}
	return worktreeMoveBranchName(title, threadID)
}

func (b *MemoryBackend) worktreeMovePath(ctx context.Context, projectName, projectPath, threadID string) (string, error) {
	b.mu.Lock()
	dataDir := b.dataDir
	b.mu.Unlock()
	cfg, err := config.Load(dataDir)
	if err != nil {
		return "", err
	}
	var repoRoot string
	if cfg.SourceControl.WorktreeLocation == config.WorktreeLocationProject {
		repoRoot, err = b.worktreeMoveRunner().RepoRoot(ctx, projectPath)
		if err != nil {
			return "", err
		}
	}
	name := worktreeMoveSlug(projectName)
	if name == "" {
		name = "project"
	}
	return filepath.Join(git.WorktreeBase(dataDir, repoRoot, cfg.SourceControl.WorktreeLocation), name+"-"+worktreeMoveShortID(threadID)), nil
}

func (b *MemoryBackend) worktreeMoveRunner() *git.Runner {
	if b.git != nil {
		return b.git
	}
	return git.NewRunner("", 4)
}

// WorktreeMovePreview 预览把会话迁入新 Worktree 的条件、推荐分支名、目标路径及将转移的文件。
func (b *MemoryBackend) WorktreeMovePreview(ctx context.Context, threadID string) (wire.ThreadsWorktreePreviewResult, error) {
	b.mu.Lock()
	td, ok := b.threads[threadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadsWorktreePreviewResult{}, &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", threadID)}
	}
	reason, projectPath := b.worktreeMoveGateLocked(td)
	// 模型生成分支名可能耗时（最长 8 秒），先拷出所需字段并释放锁，之后再调用。
	provider, title := td.summary.Provider, td.summary.Title
	projectName := b.projects[td.summary.ProjectID].Name
	b.mu.Unlock()

	res := wire.ThreadsWorktreePreviewResult{
		ThreadID:        threadID,
		SuggestedBranch: worktreeMoveSuggestedBranch(ctx, provider, title, threadID),
		Files:           []string{},
		Untracked:       []string{},
	}

	wtPath, err := b.worktreeMovePath(ctx, projectName, projectPath, threadID)
	if err != nil {
		if reason == "" {
			res.Reason = err.Error()
		}
		return res, nil
	}
	res.WorktreePath = wtPath
	if reason != "" {
		res.Reason = reason
		return res, nil
	}
	pv, err := b.worktreeMoveRunner().PreviewWorktreeMove(ctx, projectPath)
	if err != nil {
		res.Reason = err.Error()
		return res, nil
	}
	res.Eligible = true
	if pv.Files != nil {
		res.Files = pv.Files
	}
	if pv.Untracked != nil {
		res.Untracked = pv.Untracked
	}
	return res, nil
}

// WorktreeMoveExecute 新建 Worktree 并（可选）转移未提交改动，成功后把会话工作目录切到新路径并停用旧 provider 会话。
func (b *MemoryBackend) WorktreeMoveExecute(ctx context.Context, p wire.ThreadsWorktreeExecuteParams) (wire.ThreadsWorktreeExecuteResult, error) {
	b.mu.Lock()
	td, ok := b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadsWorktreeExecuteResult{}, &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", p.ThreadID)}
	}
	reason, projectPath := b.worktreeMoveGateLocked(td)
	if reason != "" {
		b.mu.Unlock()
		return wire.ThreadsWorktreeExecuteResult{}, &wire.RPCError{Code: wire.ErrCodeOperationRejected, Message: reason}
	}
	branch := p.Branch
	if branch == "" {
		branch = worktreeMoveBranchName(td.summary.Title, p.ThreadID)
	}
	projectName := b.projects[td.summary.ProjectID].Name
	projectID := td.summary.ProjectID
	b.mu.Unlock()
	wtPath, err := b.worktreeMovePath(ctx, projectName, projectPath, p.ThreadID)
	if err != nil {
		return wire.ThreadsWorktreeExecuteResult{}, err
	}
	if !filepath.IsAbs(wtPath) {
		return wire.ThreadsWorktreeExecuteResult{}, errors.New(locale.T("rpcWorktreeMoveDataDirUninit"))
	}

	stillIdle := func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		cur, ok := b.threads[p.ThreadID]
		if !ok {
			return false
		}
		r, _ := b.worktreeMoveGateLocked(cur)
		return r == ""
	}

	runner := b.worktreeMoveRunner()
	transferred := 0
	if p.TransferFiles {
		pv, err := runner.MoveIntoWorktree(ctx, projectPath, wtPath, branch, stillIdle)
		if err != nil {
			return wire.ThreadsWorktreeExecuteResult{}, err
		}
		transferred = len(pv.Files) + len(pv.Untracked)
	} else {
		root, err := runner.RepoRoot(ctx, projectPath)
		if err != nil {
			return wire.ThreadsWorktreeExecuteResult{}, err
		}
		if _, err := os.Lstat(wtPath); err == nil {
			list, lerr := runner.WorktreeList(ctx, root)
			if lerr != nil {
				return wire.ThreadsWorktreeExecuteResult{}, lerr
			}
			for _, wt := range list {
				if samePath(wt.Path, wtPath) {
					return wire.ThreadsWorktreeExecuteResult{}, errors.New(locale.T("rpcWorktreeMovePathExists", "path", wtPath))
				}
			}
			if err := os.RemoveAll(wtPath); err != nil {
				return wire.ThreadsWorktreeExecuteResult{}, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(wtPath), 0o755); err != nil {
			return wire.ThreadsWorktreeExecuteResult{}, err
		}
		if err := runner.WorktreeAdd(ctx, root, wtPath, branch, "HEAD"); err != nil {
			return wire.ThreadsWorktreeExecuteResult{}, err
		}
		if !stillIdle() {
			_ = runner.WorktreeRemove(ctx, root, wtPath, true)
			_ = runner.BranchDelete(ctx, root, branch, true)
			return wire.ThreadsWorktreeExecuteResult{}, errors.New(locale.T("rpcWorktreeMoveStateChanged"))
		}
	}

	// worktree 已就绪：异步执行项目里勾选了「新建工作树时运行」的脚本，不阻塞会话切换。
	b.startWorktreeSetupScripts(context.WithoutCancel(ctx), projectID, projectPath, wtPath)

	b.mu.Lock()
	td, ok = b.threads[p.ThreadID]
	if !ok {
		b.mu.Unlock()
		return wire.ThreadsWorktreeExecuteResult{}, &wire.RPCError{Code: wire.ErrCodeResourceNotFound, Message: fmt.Sprintf("thread %s not found", p.ThreadID)}
	}
	td.workDir = wtPath
	td.summary.WorktreeRequested = true
	clearAutoWorktreeLocked(td)
	td.sessionID = ""
	td.sessionEpoch++
	if err := b.ensureMessagesLocked(td, p.ThreadID); err != nil {
		log.Printf("ensure messages for thread %s error: %v", p.ThreadID, err)
	}
	b.ensureMessagesLoadedLocked(td)
	b.touchThreadLocked(td)
	// 会话被替换，转发上下文需要在新会话里重新送达。
	td.continuationSent = false
	td.needsHandoff = len(td.messages) > 0
	td.reinjectGuidance = true
	td.summary.UpdatedAt = b.nowLocked().Format(time.RFC3339Nano)
	summary := b.summaryForPublishLocked(td)
	hook := b.threadsChangedHook
	b.mu.Unlock()

	b.persistThreadWorkDir(p.ThreadID, wtPath, true)
	b.RevokeInspectorPreviews(p.ThreadID)
	b.hub.Publish(p.ThreadID, nil, nil, summary)
	if hook != nil {
		hook(wire.ThreadsChanged{Threads: []wire.ThreadSummary{summary}})
	}
	return wire.ThreadsWorktreeExecuteResult{
		ThreadID:         p.ThreadID,
		Branch:           branch,
		WorktreePath:     wtPath,
		TransferredFiles: transferred,
	}, nil
}

// WorktreePathsInUse 返回正在运行或 10 分钟内有活动、且已绑定独立工作目录的会话路径。
func (b *MemoryBackend) WorktreePathsInUse() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.nowLocked()
	var paths []string
	for _, td := range b.threads {
		if td.workDir == "" {
			continue
		}
		active := td.summary.IsRunning || td.runTurnID != "" || td.runCancel != nil
		if !active {
			if t, err := parseTime(td.summary.UpdatedAt); err == nil && now.Sub(t) < worktreeIdleWindow {
				active = true
			}
		}
		if active {
			paths = append(paths, td.workDir)
		}
	}
	return paths
}
