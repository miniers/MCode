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

// initChatSignals 在 chatState 初始化时创建全部 5 组快照信号，不在视图体或持锁路径 Set。
func (s *chatState) initChatSignals() {
	if s == nil {
		return
	}
	s.selectionPub = newComparableSnapPub(s.selectedThreadID)
	s.catalogPub = newSnapPub(s.catalogSnapshotLocked(0), catalogSnapshotEqual)
	s.timelinePub = newSnapPub(s.timelineSnapshotLocked(0), timelineSnapshotEqual)
	s.composerInputPub = newSnapPub(s.composerInputSnapshotLocked(0), composerInputSnapshotEqual)
	s.sidebarLayoutPub = newSnapPub(s.sidebarLayoutSnapshotLocked(0), sidebarLayoutSnapshotEqual)
}

func (s *chatState) selectionSignal() *ui.Signal[string] {
	s.mu.Lock()
	sig := s.selectionPub.sig
	if sig == nil {
		s.selectionPub = newComparableSnapPub(s.selectedThreadID)
		sig = s.selectionPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) catalogSignal() *ui.Signal[catalogSnapshot] {
	s.mu.Lock()
	sig := s.catalogPub.sig
	if sig == nil {
		s.catalogPub = newSnapPub(s.catalogSnapshotLocked(0), catalogSnapshotEqual)
		sig = s.catalogPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) timelineSignal() *ui.Signal[timelineSnapshot] {
	s.mu.Lock()
	sig := s.timelinePub.sig
	if sig == nil {
		s.timelinePub = newSnapPub(s.timelineSnapshotLocked(0), timelineSnapshotEqual)
		sig = s.timelinePub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) composerInputSignal() *ui.Signal[composerInputSnapshot] {
	s.mu.Lock()
	sig := s.composerInputPub.sig
	if sig == nil {
		s.composerInputPub = newSnapPub(s.composerInputSnapshotLocked(0), composerInputSnapshotEqual)
		sig = s.composerInputPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) sidebarLayoutSignal() *ui.Signal[sidebarLayoutSnapshot] {
	s.mu.Lock()
	sig := s.sidebarLayoutPub.sig
	if sig == nil {
		s.sidebarLayoutPub = newSnapPub(s.sidebarLayoutSnapshotLocked(0), sidebarLayoutSnapshotEqual)
		sig = s.sidebarLayoutPub.sig
	}
	s.mu.Unlock()
	return sig
}

func (s *chatState) publishSelectionLocked() func() {
	if s == nil || s.closed || s.selectionPub.sig == nil {
		return nil
	}
	seq := s.selectionPub.nextLocked()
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
	if s == nil || s.closed || s.catalogPub.sig == nil {
		return nil
	}
	seq := s.catalogPub.nextLocked()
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
	if s == nil || s.closed || s.timelinePub.sig == nil {
		return nil
	}
	seq := s.timelinePub.nextLocked()
	snap := s.timelineSnapshotLocked(seq)
	return func() {
		s.timelinePub.post(s, seq, snap)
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
	if s == nil || s.closed || s.composerInputPub.sig == nil {
		return nil
	}
	seq := s.composerInputPub.nextLocked()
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
	if s == nil || s.closed || s.sidebarLayoutPub.sig == nil {
		return nil
	}
	seq := s.sidebarLayoutPub.nextLocked()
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
