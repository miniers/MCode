package mcodeui

import (
	"maps"
	"slices"
	"sync"

	"github.com/egoist/mygo/ui"
)

// snapPub 将后台加锁修改的状态快照按单调递增序号投递回主线程写入信号。
// 序号过期或窗口上下文已关闭时丢弃旧快照，防止乱序回退。
type snapPub[T any] struct {
	sig *ui.Signal[T]
	seq uint64
}

func newSnapPub[T any](init T, equal func(a, b T) bool) snapPub[T] {
	return snapPub[T]{sig: ui.NewSignalFunc(init, equal)}
}

func newComparableSnapPub[T comparable](init T) snapPub[T] {
	return snapPub[T]{sig: ui.NewSignal(init)}
}

// nextLocked 在持有 s.mu 时递增发布序号并返回新序号。
func (p *snapPub[T]) nextLocked() uint64 {
	p.seq++
	return p.seq
}

// post 在解锁 s.mu 后调用，经 postFileManagerUI 回主线程写入信号；序号过期或已关闭则丢弃。
func (p *snapPub[T]) post(s *chatState, seq uint64, v T) {
	if s == nil || p.sig == nil {
		return
	}
	sig := p.sig
	postFileManagerUI(s, nil, func() {
		s.mu.Lock()
		stale := s.closed || p.sig != sig || p.seq != seq
		s.mu.Unlock()
		if stale {
			return
		}
		sig.Set(v)
	})
}

// publishViewRevision wakes readers of locked state. The posted callback
// reads the newest revision so out-of-order posts cannot roll it back.
func publishViewRevision(s *chatState, mu *sync.Mutex, pub *snapPub[uint64]) {
	mu.Lock()
	sig := pub.sig
	if sig == nil {
		mu.Unlock()
		return
	}
	pub.nextLocked()
	mu.Unlock()
	postFileManagerUI(s, nil, func() {
		mu.Lock()
		rev := pub.seq
		mu.Unlock()
		sig.Set(rev)
	})
}

// catalogSnapshot 是侧栏与模型目录相关的只读快照；equal 只比 rev。
// 切片与 map 在发布时浅/深克隆：
// - projects：slices.Clone（Project 仅含值类型字符串）；
// - threads：slices.Clone（Thread 会被原地改写字段，MCPDisabled 只整体替换不原地修改）；
// - threadsByProj：外层 map 与每个项目切片均克隆；
// - providers：cloneProviders；
// - projectIcons / projectPathsMissing：maps.Clone。
type catalogSnapshot struct {
	rev                 uint64
	projects            []Project
	threads             []Thread
	threadsByProj       map[string][]Thread
	providers           []ProviderInfo
	newThreadProvider   string
	projectIcons        map[string]ui.ImageSource
	projectPathsMissing map[string]bool
}

func catalogSnapshotEqual(a, b catalogSnapshot) bool {
	return a.rev == b.rev
}

// timelineSnapshot 是主时间线与审批/用量相关的只读快照；equal 只比 rev。
// 切片与 map 在发布时克隆：
// - messages 以 messagesRev 与 messageCount 表示（不拷贝完整消息切片）；
// - approvals：slices.Clone（Approval 及其子切片生成后不原地修改）；
// - threadUsage：值拷贝并克隆 Turns 与 TopTools；
// - resolvedPlans / answeredQuestions：外层 map 与每个会话切片均克隆；
// - timelineLoadErrors / interrupted / continueDismissed：maps.Clone；
// - toolOutputDialog：指针拷贝（toolOutputDialogState 构造后不可变，只整体替换或置 nil）。
type timelineSnapshot struct {
	rev                   uint64
	messagesRev           uint64
	messageCount          int
	approvals             []Approval
	threadUsage           ThreadUsage
	resolvedPlans         map[string][]resolvedPlan
	answeredQuestions     map[string][]answeredQuestion
	timelineLoadingThread string
	timelineLoadErrors    map[string]string
	toolOutputDialog      *toolOutputDialogState
	respondingApproval    int
	interrupted           map[string]bool
	continueDismissed     map[string]string
	expandedRev           uint64
	stewardBoardRev       uint64
}

func timelineSnapshotEqual(a, b timelineSnapshot) bool {
	return a.rev == b.rev
}

// composerInputSnapshot 是输入框草稿、附件、排队与发送态的只读快照；equal 只比 rev。
// 切片与 map 在发布时克隆：
// - attachments：slices.Clone（composerAttachment 为值拷贝，RetryData/Data 只整体替换不原地改字节）；
// - snippets / draftThreadMentions：slices.Clone；
// - queue：外层 map 与每个会话切片均克隆；
// - composerPrefsSaving：maps.Clone。
type composerInputSnapshot struct {
	rev                 uint64
	draft               string
	attachments         []composerAttachment
	snippets            []composerSnippet
	draftThreadMentions []ThreadMention
	queue               map[string][]QueuedFollowUp
	sending             bool
	stopping            bool
	composerPrefsSaving map[string]bool
}

func composerInputSnapshotEqual(a, b composerInputSnapshot) bool {
	return a.rev == b.rev
}

// sidebarLayoutSnapshot 是侧栏布局、折叠、过滤、弹窗与搜索高亮的只读快照；equal 只比 rev。
// map 字段 collapsedProj / expandedDormantProj / visibleThreadsProj 在发布时均通过 maps.Clone 克隆。
type sidebarLayoutSnapshot struct {
	rev                  uint64
	sidebarWidth         float32
	sidebarCollapsed     bool
	sidebarFilter        sidebarThreadFilter
	sidebarFilterOpen    bool
	collapsedProj        map[string]bool
	expandedDormantProj  map[string]bool
	visibleThreadsProj   map[string]int
	chatsEarlierOpen     bool
	searchHighlightIndex int
	renameModalOpen      bool
	deleteModalOpen      bool
	removeProjModalOpen  bool
	bulkPopoverProjectID string
}

func sidebarLayoutSnapshotEqual(a, b sidebarLayoutSnapshot) bool {
	return a.rev == b.rev
}

func cloneSliceMap[K comparable, V any](src map[K][]V) map[K][]V {
	if src == nil {
		return nil
	}
	dst := make(map[K][]V, len(src))
	for k, list := range src {
		dst[k] = slices.Clone(list)
	}
	return dst
}

func (s *chatState) catalogSnapshotLocked(rev uint64) catalogSnapshot {
	return catalogSnapshot{
		rev:                 rev,
		projects:            slices.Clone(s.projects),
		threads:             slices.Clone(s.threads),
		threadsByProj:       cloneSliceMap(s.threadsByProj),
		providers:           cloneProviders(s.providers),
		newThreadProvider:   s.newThreadProvider,
		projectIcons:        maps.Clone(s.projectIcons),
		projectPathsMissing: maps.Clone(s.projectPathsMissing),
	}
}

func (s *chatState) timelineSnapshotLocked(rev uint64) timelineSnapshot {
	return timelineSnapshot{
		rev:                   rev,
		messagesRev:           s.messagesRev,
		messageCount:          len(s.messages),
		approvals:             slices.Clone(s.approvals),
		threadUsage:           cloneThreadUsage(s.threadUsage),
		resolvedPlans:         cloneSliceMap(s.resolvedPlans),
		answeredQuestions:     cloneSliceMap(s.answeredQuestions),
		timelineLoadingThread: s.timelineLoadingThread,
		timelineLoadErrors:    maps.Clone(s.timelineLoadErrors),
		toolOutputDialog:      s.toolOutputDialog,
		respondingApproval:    s.respondingApproval,
		interrupted:           maps.Clone(s.interrupted),
		continueDismissed:     maps.Clone(s.continueDismissed),
		expandedRev:           s.expandedRev,
		stewardBoardRev:       s.stewardBoard.rev,
	}
}

func (s *chatState) composerInputSnapshotLocked(rev uint64) composerInputSnapshot {
	return composerInputSnapshot{
		rev:                 rev,
		draft:               s.draft,
		attachments:         slices.Clone(s.attachments),
		snippets:            slices.Clone(s.snippets),
		draftThreadMentions: slices.Clone(s.draftThreadMentions),
		queue:               cloneSliceMap(s.queue),
		sending:             s.sending,
		stopping:            s.stopping,
		composerPrefsSaving: maps.Clone(s.composerPrefsSaving),
	}
}

func (s *chatState) sidebarLayoutSnapshotLocked(rev uint64) sidebarLayoutSnapshot {
	return sidebarLayoutSnapshot{
		rev:                  rev,
		sidebarWidth:         s.sidebarWidth,
		sidebarCollapsed:     s.sidebarCollapsed,
		sidebarFilter:        s.sidebarFilter,
		sidebarFilterOpen:    s.sidebarFilterOpen,
		collapsedProj:        maps.Clone(s.collapsedProj),
		expandedDormantProj:  maps.Clone(s.expandedDormantProj),
		visibleThreadsProj:   maps.Clone(s.visibleThreadsProj),
		chatsEarlierOpen:     s.chatsEarlierOpen,
		searchHighlightIndex: s.searchHighlightIndex,
		renameModalOpen:      s.renameModalOpen,
		deleteModalOpen:      s.deleteModalOpen,
		removeProjModalOpen:  s.removeProjModalOpen,
		bulkPopoverProjectID: s.bulkPopoverProjectID,
	}
}

func (s *chatState) selectionSignal() *ui.Signal[string] {
	s.mu.Lock()
	sig := s.selectionPub.sig
	if sig == nil {
		s.selectionPub.sig = ui.NewSignal(s.selectedThreadID)
		sig = s.selectionPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) catalogSignal() *ui.Signal[catalogSnapshot] {
	s.mu.Lock()
	sig := s.catalogPub.sig
	if sig == nil {
		s.catalogPub.sig = ui.NewSignalFunc(s.catalogSnapshotLocked(s.catalogPub.seq), catalogSnapshotEqual)
		sig = s.catalogPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) timelineSignal() *ui.Signal[timelineSnapshot] {
	s.mu.Lock()
	sig := s.timelinePub.sig
	if sig == nil {
		s.timelinePub.sig = ui.NewSignalFunc(s.timelineSnapshotLocked(s.timelinePub.seq), timelineSnapshotEqual)
		sig = s.timelinePub.sig
	}
	s.mu.Unlock()
	return sig
}

type timelineFlashState struct {
	messageID string
	seq       uint64
}

type timelineInlineEditState struct {
	msgID string
	draft string
}

type timelineNarrowSignals struct {
	expandedRev       *ui.Signal[uint64]
	reasoningExpanded *ui.Signal[uint64]
	userExpanded      *ui.Signal[uint64]
	flash             *ui.Signal[timelineFlashState]
	copyFeedback      *ui.Signal[uint64]
	revealedRev       *ui.Signal[uint64]
	inlineEdit        *ui.Signal[timelineInlineEditState]
	messageMedia      *ui.Signal[uint64]
	toolDiff          *ui.Signal[uint64]
	backgroundTasks   *ui.Signal[uint64]
	mentionPreview    *ui.Signal[uint64]
	timelineViewport  *ui.Signal[ui.Rect]
}

type timelineNarrowSnapshot struct {
	hasExpandedRev       bool
	expandedRev          uint64
	hasReasoningExpanded bool
	reasoningExpanded    uint64
	hasUserExpanded      bool
	hasFlash             bool
	flash                timelineFlashState
	hasCopyFeedback      bool
	hasRevealedRev       bool
	revealedRev          uint64
	hasInlineEdit        bool
	hasMessageMedia      bool
	hasToolDiff          bool
	toolDiff             uint64
	hasBackgroundTasks   bool
	backgroundTasks      uint64
	hasMentionPreview    bool
}

var timelineNarrowMu sync.Mutex

func timelineFNV64a(str string) uint64 {
	var h uint64 = 14695981039346656037
	for i := 0; i < len(str); i++ {
		h ^= uint64(str[i])
		h *= 1099511628211
	}
	return h
}

func timelineBoolMapStamp(m map[string]bool) uint64 {
	var h uint64
	for k, v := range m {
		if v {
			h ^= timelineFNV64a(k) ^ 0x9e3779b97f4a7c15
		}
	}
	return h
}

func timelineRevealedStampLocked(s *chatState) uint64 {
	var trueCount uint64
	for _, v := range s.revealedMsgs {
		if v {
			trueCount++
		}
	}
	return trueCount ^ (uint64(len(s.revealedMsgs)) << 32)
}

func timelineToolDiffStampLocked(s *chatState) uint64 {
	h := s.toolDiff.generation ^ (uint64(len(s.toolDiff.open)) << 48) ^ (uint64(len(s.toolDiff.entries)) << 32) ^ (uint64(len(s.toolDiff.reviews)) << 16)
	h ^= timelineBoolMapStamp(s.toolDiff.open)
	for k, e := range s.toolDiff.entries {
		entryHash := timelineFNV64a(k) ^ 0x517cc1b727220a95
		if e != nil {
			entryHash ^= e.generation*0x9e3779b97f4a7c15 + uint64(len(e.files))<<8 + uint64(len(e.err))<<16 + uint64(len(e.failure))<<24
			if e.loading {
				entryHash ^= 1 << 40
			}
			if e.stale {
				entryHash ^= 1 << 41
			}
			if e.truncated {
				entryHash ^= 1 << 42
			}
		}
		h += entryHash
	}
	for k, e := range s.toolDiff.reviews {
		entryHash := timelineFNV64a(k) ^ 0x94d049bb133111eb
		if e != nil {
			entryHash ^= e.generation*0x9e3779b97f4a7c15 + uint64(len(e.err))<<16 + uint64(len(e.failure))<<24
			if e.loading {
				entryHash ^= 1 << 40
			}
			if e.stale {
				entryHash ^= 1 << 41
			}
			if e.snapshot != nil {
				entryHash ^= 1 << 43
			}
		}
		h += entryHash
	}
	return h
}

func timelineBackgroundTasksStampLocked(s *chatState) uint64 {
	v := &s.composerView
	h := v.backgroundTaskGeneration ^
		(timelineFNV64a(v.backgroundTaskExpanded) << 1) ^
		(timelineFNV64a(v.backgroundTaskLogID) << 2) ^
		(timelineFNV64a(v.backgroundTaskLog) << 3) ^
		(uint64(len(v.backgroundTaskLog)) << 32)
	for k := range v.backgroundTaskStopped {
		h ^= timelineFNV64a(k) ^ 0x9e3779b97f4a7c15
	}
	h ^= timelineBoolMapStamp(v.backgroundTaskStopping) << 1
	return h
}

func timelineUserExpandedStamp() uint64 {
	userMsgExpandedMu.Lock()
	h := timelineBoolMapStamp(userMsgExpanded)
	userMsgExpandedMu.Unlock()
	return h
}

func timelineCopyFeedbackStamp() uint64 {
	copyFeedbackMu.Lock()
	var h uint64
	for k, at := range copyFeedbackAt {
		h ^= timelineFNV64a(k) + uint64(at.UnixNano())
	}
	h += uint64(len(copyFeedbackAt)) << 48
	copyFeedbackMu.Unlock()
	return h
}

func timelineInlineEditSnapshot(s *chatState) timelineInlineEditState {
	if st, ok := inlineEditOf(s); ok {
		return timelineInlineEditState{msgID: st.msgID, draft: st.draft}
	}
	return timelineInlineEditState{}
}

func timelineMessageMediaStamp() uint64 {
	var count, ready, failed uint64
	messageMediaCache.Range(func(_, v any) bool {
		count++
		e := v.(*messageMediaEntry)
		e.mu.Lock()
		switch e.state {
		case messageMediaReady:
			ready++
		case messageMediaFailed:
			failed++
		}
		e.mu.Unlock()
		return true
	})
	return count ^ (ready << 20) ^ (failed << 40)
}

func timelineMentionPreviewStamp() uint64 {
	mentionPreviewMu.Lock()
	h := timelineFNV64a(mentionPreviewActive) ^
		timelineBoolMapStamp(mentionPreviewOpen) ^
		(timelineBoolMapStamp(mentionPreviewDismissed) << 1)
	mentionPreviewMu.Unlock()
	return h
}

func ensureTimelineNarrowSignal[T comparable](s *chatState, field func(*timelineNarrowSignals) **ui.Signal[T], initFn func() T) *ui.Signal[T] {
	if s == nil {
		return ui.NewSignal(initFn())
	}
	timelineNarrowMu.Lock()
	if ns := s.timelineNarrow; ns != nil {
		if sig := *field(ns); sig != nil {
			timelineNarrowMu.Unlock()
			return sig
		}
	}
	timelineNarrowMu.Unlock()

	initVal := initFn()

	timelineNarrowMu.Lock()
	ns := s.timelineNarrow
	if ns == nil {
		ns = &timelineNarrowSignals{}
		s.timelineNarrow = ns
	}
	ptr := field(ns)
	if *ptr == nil {
		*ptr = ui.NewSignal(initVal)
	}
	sig := *ptr
	timelineNarrowMu.Unlock()
	return sig
}

func (s *chatState) timelineExpandedRevSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.expandedRev }, func() uint64 {
		if s == nil {
			return 0
		}
		s.mu.Lock()
		v := s.expandedRev
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineReasoningExpandedSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.reasoningExpanded }, func() uint64 {
		if s == nil {
			return 0
		}
		s.mu.Lock()
		v := timelineBoolMapStamp(s.expandedReasoning)
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineUserExpandedSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.userExpanded }, timelineUserExpandedStamp)
}

func (s *chatState) timelineFlashSignal() *ui.Signal[timelineFlashState] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[timelineFlashState] { return &ns.flash }, func() timelineFlashState {
		if s == nil {
			return timelineFlashState{}
		}
		s.mu.Lock()
		v := timelineFlashState{messageID: s.flashMessageID, seq: s.flashSeq}
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineCopyFeedbackSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.copyFeedback }, timelineCopyFeedbackStamp)
}

func (s *chatState) timelineRevealedRevSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.revealedRev }, func() uint64 {
		if s == nil {
			return 0
		}
		s.mu.Lock()
		v := timelineRevealedStampLocked(s)
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineInlineEditSignal() *ui.Signal[timelineInlineEditState] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[timelineInlineEditState] { return &ns.inlineEdit }, func() timelineInlineEditState {
		return timelineInlineEditSnapshot(s)
	})
}

func (s *chatState) timelineMessageMediaSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.messageMedia }, timelineMessageMediaStamp)
}

func (s *chatState) timelineToolDiffSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.toolDiff }, func() uint64 {
		if s == nil {
			return 0
		}
		s.mu.Lock()
		v := timelineToolDiffStampLocked(s)
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineBackgroundTasksSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.backgroundTasks }, func() uint64 {
		if s == nil {
			return 0
		}
		s.mu.Lock()
		v := timelineBackgroundTasksStampLocked(s)
		s.mu.Unlock()
		return v
	})
}

func (s *chatState) timelineMentionPreviewSignal() *ui.Signal[uint64] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[uint64] { return &ns.mentionPreview }, timelineMentionPreviewStamp)
}

func (s *chatState) timelineViewportSignal() *ui.Signal[ui.Rect] {
	return ensureTimelineNarrowSignal(s, func(ns *timelineNarrowSignals) **ui.Signal[ui.Rect] { return &ns.timelineViewport }, func() ui.Rect {
		if s == nil {
			return ui.Rect{}
		}
		s.mu.Lock()
		tl, list, dockH := s.chatTimelineBounds, s.chatListBounds, s.chatBottomDockH
		s.mu.Unlock()
		return timelineNetViewportRect(tl, list, dockH)
	})
}

func captureTimelineNarrowLocked(s *chatState) (*timelineNarrowSignals, timelineNarrowSnapshot, bool) {
	if s == nil {
		return nil, timelineNarrowSnapshot{}, false
	}
	timelineNarrowMu.Lock()
	ns := s.timelineNarrow
	if ns == nil {
		timelineNarrowMu.Unlock()
		return nil, timelineNarrowSnapshot{}, false
	}
	snap := timelineNarrowSnapshot{
		hasExpandedRev:       ns.expandedRev != nil,
		hasReasoningExpanded: ns.reasoningExpanded != nil,
		hasUserExpanded:      ns.userExpanded != nil,
		hasFlash:             ns.flash != nil,
		hasCopyFeedback:      ns.copyFeedback != nil,
		hasRevealedRev:       ns.revealedRev != nil,
		hasInlineEdit:        ns.inlineEdit != nil,
		hasMessageMedia:      ns.messageMedia != nil,
		hasToolDiff:          ns.toolDiff != nil,
		hasBackgroundTasks:   ns.backgroundTasks != nil,
		hasMentionPreview:    ns.mentionPreview != nil,
	}
	timelineNarrowMu.Unlock()

	any := snap.hasExpandedRev || snap.hasReasoningExpanded || snap.hasUserExpanded ||
		snap.hasFlash || snap.hasCopyFeedback || snap.hasRevealedRev ||
		snap.hasInlineEdit || snap.hasMessageMedia || snap.hasToolDiff ||
		snap.hasBackgroundTasks || snap.hasMentionPreview
	if !any {
		return nil, snap, false
	}
	if snap.hasExpandedRev {
		snap.expandedRev = s.expandedRev
	}
	if snap.hasReasoningExpanded {
		snap.reasoningExpanded = timelineBoolMapStamp(s.expandedReasoning)
	}
	if snap.hasFlash {
		snap.flash = timelineFlashState{messageID: s.flashMessageID, seq: s.flashSeq}
	}
	if snap.hasRevealedRev {
		snap.revealedRev = timelineRevealedStampLocked(s)
	}
	if snap.hasToolDiff {
		snap.toolDiff = timelineToolDiffStampLocked(s)
	}
	if snap.hasBackgroundTasks {
		snap.backgroundTasks = timelineBackgroundTasksStampLocked(s)
	}
	return ns, snap, true
}

func applyTimelineNarrow(s *chatState, ns *timelineNarrowSignals, snap timelineNarrowSnapshot) {
	if ns == nil {
		return
	}
	timelineNarrowMu.Lock()
	expandedRevSig := ns.expandedRev
	reasoningExpandedSig := ns.reasoningExpanded
	userExpandedSig := ns.userExpanded
	flashSig := ns.flash
	copyFeedbackSig := ns.copyFeedback
	revealedRevSig := ns.revealedRev
	inlineEditSig := ns.inlineEdit
	messageMediaSig := ns.messageMedia
	toolDiffSig := ns.toolDiff
	backgroundTasksSig := ns.backgroundTasks
	mentionPreviewSig := ns.mentionPreview
	timelineNarrowMu.Unlock()

	if expandedRevSig != nil {
		expandedRevSig.Set(snap.expandedRev)
	}
	if reasoningExpandedSig != nil {
		reasoningExpandedSig.Set(snap.reasoningExpanded)
	}
	if userExpandedSig != nil {
		userExpandedSig.Set(timelineUserExpandedStamp())
	}
	if flashSig != nil {
		flashSig.Set(snap.flash)
	}
	if copyFeedbackSig != nil {
		copyFeedbackSig.Set(timelineCopyFeedbackStamp())
	}
	if revealedRevSig != nil {
		revealedRevSig.Set(snap.revealedRev)
	}
	if inlineEditSig != nil {
		inlineEditSig.Set(timelineInlineEditSnapshot(s))
	}
	if messageMediaSig != nil {
		messageMediaSig.Set(timelineMessageMediaStamp())
	}
	if toolDiffSig != nil {
		toolDiffSig.Set(snap.toolDiff)
	}
	if backgroundTasksSig != nil {
		backgroundTasksSig.Set(snap.backgroundTasks)
	}
	if mentionPreviewSig != nil {
		mentionPreviewSig.Set(timelineMentionPreviewStamp())
	}
}

func (s *chatState) composerInputSignal() *ui.Signal[composerInputSnapshot] {
	s.mu.Lock()
	sig := s.composerInputPub.sig
	if sig == nil {
		s.composerInputPub.sig = ui.NewSignalFunc(s.composerInputSnapshotLocked(s.composerInputPub.seq), composerInputSnapshotEqual)
		sig = s.composerInputPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) sidebarLayoutSignal() *ui.Signal[sidebarLayoutSnapshot] {
	s.mu.Lock()
	sig := s.sidebarLayoutPub.sig
	if sig == nil {
		s.sidebarLayoutPub.sig = ui.NewSignalFunc(s.sidebarLayoutSnapshotLocked(s.sidebarLayoutPub.seq), sidebarLayoutSnapshotEqual)
		sig = s.sidebarLayoutPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) publishSelectionLocked() func() {
	if s == nil || s.closed {
		return nil
	}
	seq := s.selectionPub.nextLocked()
	if s.selectionPub.sig == nil {
		return nil
	}
	v := s.selectedThreadID
	return func() {
		s.selectionPub.post(s, seq, v)
	}
}

func (s *chatState) publishSelection() {
	if s == nil {
		return
	}
	s.mu.Lock()
	post := s.publishSelectionLocked()
	s.mu.Unlock()
	if post != nil {
		post()
	}
}

// afterSelectionChange 在 selectedThreadID 变化后统一发布选中信号并同步右栏标签与脚本弹窗。
func (s *chatState) afterSelectionChange() {
	if s == nil {
		return
	}
	s.publishSelection()
	publishInspectorTabs(s)
	syncScriptsSheetSelectedThread(s)
}

func (s *chatState) publishCatalogLocked() func() {
	if s == nil || s.closed {
		return nil
	}
	seq := s.catalogPub.nextLocked()
	if s.catalogPub.sig == nil {
		return nil
	}
	snap := s.catalogSnapshotLocked(seq)
	return func() {
		s.catalogPub.post(s, seq, snap)
	}
}

func (s *chatState) publishCatalog() {
	if s == nil {
		return
	}
	s.mu.Lock()
	post := s.publishCatalogLocked()
	s.mu.Unlock()
	if post != nil {
		post()
	}
}

func (s *chatState) publishTimelineLocked() func() {
	if s == nil || s.closed {
		return nil
	}
	seq := s.timelinePub.nextLocked()
	sig := s.timelinePub.sig
	ns, narrowSnap, hasNarrow := captureTimelineNarrowLocked(s)
	if sig == nil && !hasNarrow {
		return nil
	}
	var snap timelineSnapshot
	if sig != nil {
		snap = s.timelineSnapshotLocked(seq)
	}
	return func() {
		postFileManagerUI(s, nil, func() {
			s.mu.Lock()
			stale := s.closed || s.timelinePub.seq != seq
			sigOK := sig != nil && s.timelinePub.sig == sig
			s.mu.Unlock()
			if stale {
				return
			}
			if sigOK {
				sig.Set(snap)
			}
			if hasNarrow {
				applyTimelineNarrow(s, ns, narrowSnap)
			}
		})
	}
}

func (s *chatState) publishTimeline() {
	if s == nil {
		return
	}
	s.mu.Lock()
	post := s.publishTimelineLocked()
	s.mu.Unlock()
	if post != nil {
		post()
	}
}

func (s *chatState) publishComposerInputLocked() func() {
	if s == nil || s.closed {
		return nil
	}
	seq := s.composerInputPub.nextLocked()
	if s.composerInputPub.sig == nil {
		return nil
	}
	snap := s.composerInputSnapshotLocked(seq)
	return func() {
		s.composerInputPub.post(s, seq, snap)
	}
}

func (s *chatState) publishComposerInput() {
	if s == nil {
		return
	}
	s.mu.Lock()
	post := s.publishComposerInputLocked()
	s.mu.Unlock()
	if post != nil {
		post()
	}
}

func (s *chatState) publishSidebarLayoutLocked() func() {
	if s == nil || s.closed {
		return nil
	}
	seq := s.sidebarLayoutPub.nextLocked()
	if s.sidebarLayoutPub.sig == nil {
		return nil
	}
	snap := s.sidebarLayoutSnapshotLocked(seq)
	return func() {
		s.sidebarLayoutPub.post(s, seq, snap)
	}
}

func (s *chatState) publishSidebarLayout() {
	if s == nil {
		return
	}
	s.mu.Lock()
	post := s.publishSidebarLayoutLocked()
	s.mu.Unlock()
	if post != nil {
		post()
	}
}
