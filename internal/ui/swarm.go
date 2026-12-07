package mcodeui

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/git"
	"mcode/internal/locale"
	"mcode/internal/swarm"
)

var (
	swarmPanelMu     sync.Mutex
	swarmPanelStates = make(map[*chatState]*swarmPanelState)
)

// modalDragSwarmDiscard 是「放弃这些改动？」二次确认框的拖拽 key。
const modalDragSwarmDiscard = "modal-drag-swarm-discard"

const (
	swarmRunningDotRingSize  float32 = 9
	swarmCredibilityIconSize float32 = 10
)

// swarmPanelFilter 表示汇总面板中的成员状态分段筛选。
type swarmPanelFilter int

const (
	swarmFilterAll swarmPanelFilter = iota
	swarmFilterRunning
	swarmFilterReview
	swarmFilterFinished
)

// swarmPanelState 维护当前会话的 Swarm 协作面板状态。
type swarmPanelState struct {
	open       bool
	loadedFor  string
	loading    bool
	loaded     bool
	err        string
	state      SwarmState
	watchStop  func()
	loadID     int
	refreshed  time.Time
	reportOpen map[string]bool
	// reportDismissed 记录汇报浮窗刚被 PopoverBase 关闭（点外部或 Esc）的消息，供 shouldKeepSwarmReportOpen 使用；
	// 与 reportOpen 一样只在 UI 线程读写。
	reportDismissed map[string]bool
	filter          swarmPanelFilter
	reviewOpen      bool
	reviewBeeID     string
	reviewLoading   bool
	reviewErr       string
	reviewFiles     []git.FileDiff
	reviewDiff      *diffPanelState // 保留旧测试赋值兼容，合并审查渲染使用 changeReview
	changeReview    *changeReviewState
	reviewBusy      bool
	reviewLoadID    int
	reviewActionID  int

	// discardConfirmOpen/discardBeeID 是「放弃合并」二次确认框的状态：
	// 打开时记住待放弃的 bee，确认后才真正调用 DiscardSwarmMerge。
	discardConfirmOpen bool
	discardBeeID       string

	// offsetX/offsetY 是浮动面板相对默认停靠点（窗口右侧、会话头下方）的偏移，受 swarmPanelMu 保护。
	offsetX float32
	offsetY float32

	// 派生缓存与加载节流的记账，均由 swarmPanelMu 保护：
	//   - stateRev：state 每落地一次新内容递增，派生视图（swarmStateView）按它缓存；
	//   - view：state 的派生视图，见 viewLocked；
	//   - loadPending：一次加载在途期间又收到了变更事件，结束后补一次加载。
	stateRev    int
	view        *swarmStateView
	loadPending bool
	busy        map[string]bool
	reserveSig  *ui.Signal[panelReserve]
}

func getSwarmPanelState(s *chatState) *swarmPanelState {
	if s == nil {
		return nil
	}
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	st, ok := swarmPanelStates[s]
	if !ok {
		st = &swarmPanelState{}
		swarmPanelStates[s] = st
	}
	return st
}

// ensureChangeReviewLocked 懒初始化合并审查视图状态，调用方需持有 swarmPanelMu。
func (hp *swarmPanelState) ensureChangeReviewLocked() *changeReviewState {
	if hp.changeReview == nil {
		hp.changeReview = newChangeReviewState()
	}
	return hp.changeReview
}

func (s *chatState) swarmActionBusy(key string) bool {
	st := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	return st.busy[key]
}

func (s *chatState) beginSwarmAction(key string) bool {
	st := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	if st.busy == nil {
		st.busy = make(map[string]bool)
	}
	if st.busy[key] {
		swarmPanelMu.Unlock()
		return false
	}
	st.busy[key] = true
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)
	return true
}

func (s *chatState) endSwarmAction(key string) {
	st := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	delete(st.busy, key)
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)
}

// setStateLocked 落地新的 Swarm 状态并让派生视图失效，调用方需持有 swarmPanelMu。
func (st *swarmPanelState) setStateLocked(next SwarmState) {
	st.state = next
	st.stateRev++
	st.view = nil
}

// swarmCapsuleRowData 是一条时间线胶囊行要展示的主会话 ID 与它的子线程列表。
type swarmCapsuleRowData struct {
	leadID string
	bees   []SwarmBee
}

// swarmStateView 是一份 SwarmState 的派生视图：有效子线程列表、运行中计数、是否还有子线程没结束，
// 以及按回合分组的胶囊行缓存。它在状态落地新版本时重建一次（见 swarmPanelState.stateRev），
// 渲染路径只读它，不再每帧拷贝整份 SwarmState 或反复全量遍历 bees。
// 视图一经建立就不再修改（胶囊缓存除外，它由 swarmPanelMu 保护），因此可以在解锁后继续读。
type swarmStateView struct {
	rev       int
	leadID    string
	isBee     bool
	available bool
	enabled   bool
	queued    int
	beeCount  int // 构建时的 len(state.Bees)，用于发现绕过 setStateLocked 的直接赋值

	active  []SwarmBee // 有效子线程，与 getActiveSwarmBees 一致
	running int        // state.Bees 里运行中的子线程数
	review  int        // state.Bees 里待审查（PendingMerge）的子线程数，仅主会话统计
	pending bool       // 与 swarmBeesPending 一致

	// statusByThread 是“子线程 ID -> bee 状态”，供侧边栏按会话查子代理状态时 O(1) 取值。
	statusByThread map[string]string
	// awaitingFinalize 记录处于待定稿状态的 bee threadID（无论当前选中主会话还是子代理会话）。
	awaitingFinalize map[string]bool
	// finalized 记录用户已点定稿（FinalizeRequested）的 bee threadID。
	finalized map[string]bool
	// runningIDs 是仍在运行且带会话 ID 的子线程，侧边栏判定“还有子代理在跑”只需遍历它。
	runningIDs []string

	// capsules 缓存每条胶囊行的分组结果，键是回合区间：回合边界不会随时间移动，
	// 同一版本里每条行只需过滤一次。
	capsules map[swarmCapsuleTurnSpan]swarmCapsuleRowData
}

// swarmCapsuleCacheMax 是胶囊行缓存的最大条目数：回合行异常多时清空重来，
// 宁可多算一次也不让缓存无限增长。
const swarmCapsuleCacheMax = 256

// buildSwarmStateView 由一份 SwarmState 算出渲染所需的派生数据（只在状态变化时调用）。
func buildSwarmStateView(st SwarmState, rev int) *swarmStateView {
	v := &swarmStateView{
		rev:       rev,
		leadID:    st.LeadThreadID,
		isBee:     st.IsBee,
		available: st.Available,
		enabled:   st.Enabled,
		queued:    st.Queued,
		beeCount:  len(st.Bees),
		active:    getActiveSwarmBees(st),
	}
	for _, h := range st.Bees {
		if h.Status == "running" {
			v.running++
		}
		if id := strings.TrimSpace(h.ThreadID); id != "" {
			if v.statusByThread == nil {
				v.statusByThread = make(map[string]string, len(st.Bees))
			}
			v.statusByThread[id] = MapSwarmBeeStatus(h)
			if h.AwaitingFinalize {
				if v.awaitingFinalize == nil {
					v.awaitingFinalize = make(map[string]bool)
				}
				v.awaitingFinalize[id] = true
			}
			if h.FinalizeRequested {
				if v.finalized == nil {
					v.finalized = make(map[string]bool)
				}
				v.finalized[id] = true
			}
			if h.Status == "running" {
				v.runningIDs = append(v.runningIDs, id)
			}
		}
	}
	// active 已排除子代理会话，因此这里统计的只可能是主会话的子代理。
	for _, h := range v.active {
		if h.PendingMerge {
			v.review++
		}
	}
	v.pending = swarmBeesPending(st)
	return v
}

// viewLocked 返回与 hp.state 对应的派生视图，状态版本变化时重建，调用方需持有 swarmPanelMu。
func (st *swarmPanelState) viewLocked() *swarmStateView {
	if st.view != nil && st.view.rev == st.stateRev && st.view.beeCount == len(st.state.Bees) {
		return st.view
	}
	st.view = buildSwarmStateView(st.state, st.stateRev)
	return st.view
}

// swarmStateViewFor 返回当前会话 Swarm 状态的派生视图；没有面板状态时返回 nil。
// 每帧会被调用多次，因此只取一次锁、不拷贝 SwarmState。
func swarmStateViewFor(s *chatState) *swarmStateView {
	hp := getSwarmPanelState(s)
	if hp == nil {
		return nil
	}
	swarmPanelMu.Lock()
	view := hp.viewLocked()
	swarmPanelMu.Unlock()
	return view
}

// IsOpen 返回 Swarm 面板当前是否展开。
func (st *swarmPanelState) IsOpen() bool {
	if st == nil {
		return false
	}
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	return st.open
}

// toggleSwarmPanel 切换 Swarm 协作面板展开与折叠。
func (s *chatState) toggleSwarmPanel() {
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}

	swarmPanelMu.Lock()
	hp.open = !hp.open
	isOpen := hp.open

	swarmPanelMu.Unlock()

	if isOpen {
		s.startSwarmWatch()
		s.refreshSwarm()
	}
	invalidateSwarmState(s)
}

// openSwarmPanelWithFilter 打开汇总面板并切换到指定筛选视图。
func (s *chatState) openSwarmPanelWithFilter(filter swarmPanelFilter) {
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	swarmPanelMu.Lock()
	hp.open = true
	hp.reviewOpen = false
	hp.filter = filter
	swarmPanelMu.Unlock()

	s.startSwarmWatch()
	s.refreshSwarm()
	invalidateSwarmState(s)
}

func (s *chatState) refreshSwarm() {
	s.mu.Lock()
	tid := s.selectedThreadID
	s.mu.Unlock()
	s.loadSwarm(tid)
}

func (s *chatState) startSwarmWatch() {
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	watch := hp.watchStop == nil && s.client != nil
	swarmPanelMu.Unlock()
	if watch {
		stop := s.client.WatchSwarm(func(leadThreadID string) {
			swarmPanelMu.Lock()
			curLead := hp.state.LeadThreadID
			swarmPanelMu.Unlock()

			s.mu.Lock()
			selID := s.selectedThreadID
			s.mu.Unlock()

			if leadThreadID == curLead || leadThreadID == selID || leadThreadID == "" {
				s.loadSwarm(selID)
			}
		})
		swarmPanelMu.Lock()
		hp.watchStop = stop
		swarmPanelMu.Unlock()
	}
}

func (s *chatState) ensureSwarm() {
	c := ui.Current()
	s.startSwarmWatch()
	hp := getSwarmPanelState(s)
	s.mu.Lock()
	tid := s.selectedThreadID
	s.mu.Unlock()
	swarmPanelMu.Lock()
	load := hp.loadedFor != tid
	// running 直接读派生视图，不再每帧遍历 bees。
	running := hp.viewLocked().running > 0
	if running && !hp.loading && time.Since(hp.refreshed) >= 2*time.Second {
		load = true
	}
	swarmPanelMu.Unlock()

	if load {
		s.loadSwarm(tid)
	}
	if running && c != nil {
		var cancel func()
		stopped := false
		var schedule func()
		schedule = func() {
			if stopped {
				return
			}
			cancel = c.After(2*time.Second, func() {
				if stopped {
					return
				}
				s.loadSwarm(tid)
				schedule()
			})
		}
		schedule()
		ui.OnCleanup(func() {
			stopped = true
			if cancel != nil {
				cancel()
				cancel = nil
			}
		})
	}
}

// loadSwarm 在后台异步加载指定会话的 Swarm 状态。
// 同一会话的加载在途时，后续调用只标记脏（loadPending）并立即返回：RPC 与转换不碰 UI 线程，
// 结束后再补一次，因此事件再多也只有“一个在途 + 最多一个补发”。
func (s *chatState) loadSwarm(threadID string) {
	if s == nil || s.client == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}

	swarmPanelMu.Lock()
	if hp.loading && hp.loadedFor == threadID && threadID != "" {
		// 已经有同一个会话的加载在途：只记一笔脏，在途的那次结束后会补发。
		hp.loadPending = true
		swarmPanelMu.Unlock()
		return
	}
	hp.loadID++
	loadID := hp.loadID
	changed := hp.loadedFor != threadID
	hp.loadedFor = threadID
	if changed {
		hp.loaded = false
		hp.setStateLocked(SwarmState{})
		hp.filter = swarmFilterAll
		hp.reviewOpen = false
		hp.reviewBeeID = ""
		hp.reviewFiles = nil
		hp.reviewDiff = nil
		if hp.changeReview != nil {
			hp.changeReview.reset()
		}
		hp.reviewErr = ""
		hp.reviewLoading = false
		hp.reviewBusy = false
		hp.reviewLoadID++
		hp.reviewActionID++
		hp.discardConfirmOpen = false
		hp.discardBeeID = ""
	}
	if threadID == "" {
		hp.loading = false
		hp.loadPending = false
		hp.err = ""
		hp.setStateLocked(SwarmState{})
		swarmPanelMu.Unlock()
		publishHeaderParent(s)
		s.publishComposerAux()
		invalidateSwarmState(s)
		return
	}
	wasLoaded := hp.loaded
	hadErr := hp.err != ""
	hp.loading = true
	hp.loadPending = false
	hp.err = ""
	swarmPanelMu.Unlock()
	if changed || !wasLoaded || hadErr {
		publishHeaderParent(s)
		s.publishComposerAux()
		invalidateSwarmState(s)
	}

	go func(tid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		st, err := s.client.Swarm(ctx, tid)

		swarmPanelMu.Lock()
		if hp.loadedFor != tid || hp.loadID != loadID {
			// 已经被更新的一次加载取代：不落地任何状态，脏标记留给取代它的那次处理。
			swarmPanelMu.Unlock()
			return
		}
		prevState := hp.state
		prevErr := hp.err
		prevLoaded := hp.loaded
		hp.loading = false
		hp.refreshed = time.Now()
		if err != nil {
			// 只记错误，保留上次成功的编排状态：瞬时失败（如 5s 超时）不应清空
			// 子代理列表，也不应连带把 Swarm 开关与 lead 路由导向打回默认。
			hp.err = err.Error()
		} else {
			hp.err = ""
			hp.loaded = true
			hp.setStateLocked(st)
		}
		pending := hp.loadPending
		hp.loadPending = false
		publish := (!prevLoaded && hp.loaded) || hp.err != prevErr || !reflect.DeepEqual(prevState, hp.state)
		swarmPanelMu.Unlock()
		if publish {
			publishHeaderParent(s)
			bumpSidebarBeesSignal(s)
			s.publishComposerAux()
			invalidateSwarmState(s)
		}
		if pending {
			// 在途期间又有变更：补一次（此时已不在 loading 态，会真的发一次 RPC）。
			s.loadSwarm(tid)
		}
	}(threadID)
}

func (s *chatState) swarmTargetLeadID() string {
	s.mu.Lock()
	selected := s.selectedThreadID
	s.mu.Unlock()
	hp := getSwarmPanelState(s)
	if hp != nil {
		swarmPanelMu.Lock()
		lead := hp.state.LeadThreadID
		valid := hp.loadedFor == selected && !hp.loading
		swarmPanelMu.Unlock()
		if valid && lead != "" {
			return lead
		}
	}
	return selected
}

// setSwarmEnabled 设置是否开启 Swarm 多 bee 协作。
func (s *chatState) setSwarmEnabled(enabled bool) {
	if s == nil || s.client == nil {
		return
	}
	s.mu.Lock()
	s.mu.Unlock()
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return
	}

	if !s.beginSwarmAction("enabled") {
		return
	}
	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.endSwarmAction("enabled")

		_, err := s.client.SetSwarmEnabled(ctx, lid, enabled)
		if err != nil {
			s.setToast(locale.T("swmErrSetSwarm", "err", err.Error()))
		} else {
			s.mu.Lock()
			projectID := s.projectIDForRememberLocked(lid)
			s.mu.Unlock()
			rememberSwarmEnabled(projectID, enabled)
		}
		s.refreshSwarm()
	}(lead)
}

// setSwarmPlansOnly 设置是否开启 Swarm 只规划开关覆盖。
func (s *chatState) setSwarmPlansOnly(plansOnly bool) {
	if s == nil || s.client == nil {
		return
	}
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return
	}

	if !s.beginSwarmAction("plans") {
		return
	}
	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.endSwarmAction("plans")

		_, err := s.client.SetSwarmPlansOnly(ctx, lid, plansOnly)
		if err != nil {
			s.setToast(locale.T("swmErrSetPlansOnly", "err", err.Error()))
		}
		s.refreshSwarm()
	}(lead)
}

// stopSwarmBee 停止指定的 Swarm bee。
func (s *chatState) stopSwarmBee(beeID string) {
	if s == nil || s.client == nil {
		return
	}
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return
	}

	if !s.beginSwarmAction("stop:" + beeID) {
		return
	}
	go func(lid, hid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.endSwarmAction("stop:" + beeID)

		err := s.client.StopSwarmBee(ctx, lid, hid)
		if err != nil {
			s.setToast(locale.T("swmErrStopBee", "err", err.Error()))
		}
		s.refreshSwarm()
	}(lead, beeID)
}

// stopAllSwarmBees 停止所有运行中的 Swarm bee。
func (s *chatState) stopAllSwarmBees() {
	if s == nil || s.client == nil {
		return
	}
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return
	}

	if !s.beginSwarmAction("stop-all") {
		return
	}
	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.endSwarmAction("stop-all")

		err := s.client.StopAllSwarmBees(ctx, lid)
		if err != nil {
			s.setToast(locale.T("swmErrStopAllBees", "err", err.Error()))
		}
		s.refreshSwarm()
	}(lead)
}

// clearFinishedSwarmBees 清理已完成或已结束的 Swarm bee。
func (s *chatState) clearFinishedSwarmBees() {
	if s == nil || s.client == nil {
		return
	}
	lead := s.swarmTargetLeadID()
	if lead == "" {
		return
	}

	if !s.beginSwarmAction("clear") {
		return
	}
	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		defer s.endSwarmAction("clear")

		err := s.client.ClearFinishedSwarmBees(ctx, lid)
		if err != nil {
			s.setToast(locale.T("swmErrClearFinished", "err", err.Error()))
		}
		s.refreshSwarm()
	}(lead)
}

// popOutSwarmBee 把指定 bee 的会话弹出为系统级独立窗口。
func (s *chatState) popOutSwarmBee(beeID string) {
	if s == nil || beeID == "" {
		return
	}
	openBeeWindow(s, beeID)
}

// openSwarmReview 打开 Swarm 合并审查器并选中指定 bee。
func (s *chatState) openSwarmReview(beeID string) {
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	swarmPanelMu.Lock()
	hp.reviewOpen = true
	if hp.reviewDiff == nil {
		hp.reviewDiff = &diffPanelState{
			collapsed: make(map[string]bool),
		}
	}
	hp.ensureChangeReviewLocked()
	swarmPanelMu.Unlock()
	s.selectSwarmReviewBee(beeID)
}

// selectSwarmReviewBee 选中指定 bee 并异步加载其合并差异。
func (s *chatState) selectSwarmReviewBee(beeID string) {
	if s == nil || s.client == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}

	leadID := s.swarmTargetLeadID()
	if leadID == "" {
		return
	}

	swarmPanelMu.Lock()
	hp.reviewBeeID = beeID
	hp.reviewFiles = nil
	hp.reviewErr = ""
	hp.reviewLoading = true
	hp.reviewLoadID++
	loadID := hp.reviewLoadID
	hp.reviewDiff = &diffPanelState{collapsed: make(map[string]bool)}
	if hp.changeReview != nil {
		hp.changeReview.reset()
	}
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)

	go func(lid, hid string, curLoadID int) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		d, err := s.client.SwarmMergeDiff(ctx, lid, hid)

		swarmPanelMu.Lock()
		if hp.reviewLoadID != curLoadID {
			swarmPanelMu.Unlock()
			return
		}
		hp.reviewLoading = false
		if err != nil {
			hp.reviewErr = err.Error()
			hp.reviewFiles = nil
		} else {
			hp.reviewErr = ""
			files, parseErr := git.ParseUnifiedDiff([]byte(d.Diff))
			if parseErr != nil {
				hp.reviewErr = parseErr.Error()
				hp.reviewFiles = nil
			} else {
				hp.reviewFiles = files
			}
		}
		swarmPanelMu.Unlock()
		invalidateSwarmState(s)
	}(leadID, beeID, loadID)
}

// approveSwarmMerge 批准指定 bee 的合并。
func (s *chatState) approveSwarmMerge(beeID string) {
	if s == nil || s.client == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	leadID := s.swarmTargetLeadID()
	if leadID == "" {
		return
	}

	swarmPanelMu.Lock()
	if hp.reviewBusy {
		swarmPanelMu.Unlock()
		return
	}
	hp.reviewBusy = true
	hp.reviewActionID++
	actionID := hp.reviewActionID
	hp.reviewErr = ""
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)

	go func(lid, hid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		err := s.client.ApproveSwarmMerge(ctx, lid, hid)

		swarmPanelMu.Lock()
		if hp.reviewActionID == actionID {
			hp.reviewBusy = false
			if err != nil && hp.reviewBeeID == hid {
				hp.reviewErr = err.Error()
			}
		}
		swarmPanelMu.Unlock()

		s.refreshSwarm()
		s.refreshBeeThreads(lid)
		if err == nil {
			s.gitChanged(lid)
		}
	}(leadID, beeID)
}

// discardSwarmMerge 放弃指定 bee 的合并。
func (s *chatState) discardSwarmMerge(beeID string) {
	if s == nil || s.client == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	leadID := s.swarmTargetLeadID()
	if leadID == "" {
		return
	}

	swarmPanelMu.Lock()
	if hp.reviewBusy {
		swarmPanelMu.Unlock()
		return
	}
	hp.reviewBusy = true
	hp.reviewActionID++
	actionID := hp.reviewActionID
	hp.reviewErr = ""
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)

	go func(lid, hid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		err := s.client.DiscardSwarmMerge(ctx, lid, hid)

		swarmPanelMu.Lock()
		if hp.reviewActionID == actionID {
			hp.reviewBusy = false
			if err != nil && hp.reviewBeeID == hid {
				hp.reviewErr = err.Error()
			}
		}
		swarmPanelMu.Unlock()

		s.refreshSwarm()
		s.refreshBeeThreads(lid)
	}(leadID, beeID)
}

// closeSwarmReview 关闭 Swarm 合并审查器。
func (s *chatState) closeSwarmReview() {
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	swarmPanelMu.Lock()
	hp.reviewOpen = false
	hp.discardConfirmOpen = false
	hp.discardBeeID = ""
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)
}

// swarmBeePreview 计算 bee 的预览文字，截断至约 160 个字符并加省略号。
func swarmBeePreview(h SwarmBee) string {
	var text string
	if h.Status == "running" && strings.TrimSpace(h.Activity) != "" {
		text = h.Activity
	} else if strings.TrimSpace(h.Summary) != "" {
		text = h.Summary
	} else {
		text = h.Task
	}
	text = strings.TrimSpace(text)
	runes := []rune(text)
	if len(runes) > 160 {
		return string(runes[:160]) + "…"
	}
	return text
}

// swarmProgressText 生成如 "2/3 已结束，1 个失败" 格式的整体进度提示，无 bee 时返回空串。
// 非 running 都算已结束（completed、failed、stopped）；失败个数单独追加，便于一眼看出异常。
// 队列中还有待启动的 bee 时追加排队数，避免误判为全队已完成。
func swarmProgressText(st SwarmState) string {
	if len(st.Bees) == 0 {
		if st.Queued > 0 {
			return locale.T("swmQueuedOnly", "count", st.Queued)
		}
		return ""
	}
	done := 0
	failed := 0
	for _, h := range st.Bees {
		if h.Status == "running" {
			continue
		}
		done++
		if h.Status == "failed" {
			failed++
		}
	}
	switch {
	case failed > 0 && st.Queued > 0:
		return locale.T("swmProgressDoneFailedQueued", "done", done, "total", len(st.Bees), "failed", failed, "queued", st.Queued)
	case failed > 0:
		return locale.T("swmProgressDoneFailed", "done", done, "total", len(st.Bees), "failed", failed)
	case st.Queued > 0:
		return locale.T("swmProgressDoneQueued", "done", done, "total", len(st.Bees), "queued", st.Queued)
	default:
		return locale.T("swmProgressDone", "done", done, "total", len(st.Bees))
	}
}

// swarmHasConflicts 检查 bee 是否包含冲突文件。
func swarmHasConflicts(h SwarmBee) bool {
	return len(h.ConflictFiles) > 0
}

// 浮动面板的尺寸、边距与停靠参数。
const (
	swarmPanelWidth   float32 = 420 // 浮动面板宽度
	swarmPanelMargin  float32 = 8   // 面板与容器边缘的最小边距
	swarmPanelDockGap float32 = 24  // 距左右边缘小于该值时吸附停靠
	swarmPanelAnchorY float32 = 64  // 默认位置左上角 y（相对窗口内容区，位于会话头下方）
	swarmPanelRadius  float32 = 22  // 面板圆角：面板宽 420、内容成组，取比浮层常规更大的一档
)

// swarmHaloSpec 描述 Swarm 标题按钮光环的静态描边样式。
type swarmHaloSpec struct {
	Width float32 // 内层实色描边宽度（pt），0 表示不画光环
	Alpha float32 // 内层描边不透明度
	Glow  bool    // 是否叠加外层低 alpha 的宽描边模拟光晕（性能模式为 false）
}

// swarmHaloStyle 判定 Swarm 标题按钮光环的样式，纯函数：
//   - Swarm 关闭时不画光环；
//   - 开启但空闲时较暗（0.35），有 bee 运行时更亮（0.9）；
//   - 性能模式下只画单色细描边，不画外层柔光；
//   - 两种模式都不做旋转、呼吸或任何动画/定时重绘。
//
// 注：仓库目前没有性能模式设置（mcode 默认即性能模式
// 外观，不迁移 performanceMode 开关），调用点固定传 false，该参数为后续接入预留。
func swarmHaloStyle(enabled bool, runningBees int, performanceMode bool) swarmHaloSpec {
	if !enabled {
		return swarmHaloSpec{}
	}
	alpha := float32(0.35)
	if runningBees > 0 {
		alpha = 0.9
	}
	if performanceMode {
		return swarmHaloSpec{Width: 1, Alpha: alpha}
	}
	return swarmHaloSpec{Width: 2, Alpha: alpha, Glow: true}
}

// 编排开关环内 accent 微光的不透明度：平时 0.16（与模型选择面板一致），
// 浮窗展开时加深到 0.30，保留原有“面板已打开”的反馈。
const (
	swarmToggleGlow     float32 = 0.16
	swarmToggleGlowOpen float32 = 0.30
)

// swarmTogglePaint 描述「编排」开关按钮的底，对应模型选择面板里的编排开关
// （effort_slider.go 的 renderProviderRainbowAvatar）的同一套外观。
type swarmTogglePaint struct {
	On      bool        // 开关态：开启时画名册色角向渐变环
	Hovered bool        // 悬停：关闭态底色从 6% 加深到 10%
	RingW   float32     // 环宽，也是镂空环内侧的内缩量；<=0 时按 2 处理
	Glow    float32     // 镂空环内侧 accent 微光的不透明度，0 表示不叠
	InnerBg style.Color // 镂空环内侧的底色（用调用方所在视图的底，环心才能透出本视图底色）
}

// paintSwarmToggle 按统一外观绘制编排开关按钮的底：关闭时白 6%（悬停 10%）圆底；
// 开启时先用名册色角向渐变铺满圆，再用视图底色盖出镂空的环，最后叠一层 accent 微光。
func paintSwarmToggle(painter *ui.Painter, r ui.Rect, p swarmTogglePaint) {
	if !p.On {
		bg := ThemeOverlay(0.06)
		if p.Hovered {
			bg = ThemeOverlay(0.10)
		}
		painter.Fill(r, bg, r.W/2)
		return
	}
	ringW := p.RingW
	if ringW <= 0 {
		ringW = 2
	}
	stops := make([]ui.GradientStop, 0, len(swarmRosterColors)+1)
	for i, col := range swarmRosterColors {
		stops = append(stops, ui.GradientStop{Color: col, At: float32(i) / float32(len(swarmRosterColors))})
	}
	stops = append(stops, ui.GradientStop{Color: swarmRosterColors[0], At: 1})
	painter.FillConicGradient(r, ui.ConicGradient{Stops: stops}, r.W/2)
	inner := ui.Rect{X: r.X + ringW, Y: r.Y + ringW, W: r.W - 2*ringW, H: r.H - 2*ringW}
	painter.Fill(inner, p.InnerBg, inner.W/2)
	if p.Glow > 0 {
		painter.Fill(inner, ThemeAccent().Alpha(p.Glow), inner.W/2)
	}
}

// clampSwarmPanelPos 把浮动面板的左上角限制在容器内，四周至少留 swarmPanelMargin 边距。
func clampSwarmPanelPos(x, y, panelW, panelH, containerW, containerH float32) (float32, float32) {
	maxX := containerW - panelW - swarmPanelMargin
	if maxX < swarmPanelMargin {
		maxX = swarmPanelMargin
	}
	maxY := containerH - panelH - swarmPanelMargin
	if maxY < swarmPanelMargin {
		maxY = swarmPanelMargin
	}
	if x < swarmPanelMargin {
		x = swarmPanelMargin
	} else if x > maxX {
		x = maxX
	}
	if y < swarmPanelMargin {
		y = swarmPanelMargin
	} else if y > maxY {
		y = maxY
	}
	return x, y
}

// dockSwarmPanelPos 先 clamp，再在面板距离左右边缘不到 swarmPanelDockGap 时吸附到最近的一侧（贴边距）。
func dockSwarmPanelPos(x, y, panelW, panelH, containerW, containerH float32) (float32, float32) {
	x, y = clampSwarmPanelPos(x, y, panelW, panelH, containerW, containerH)
	leftDist := x - swarmPanelMargin
	rightDist := (containerW - panelW - swarmPanelMargin) - x
	switch {
	case leftDist < swarmPanelDockGap && leftDist <= rightDist:
		x = swarmPanelMargin
	case rightDist < swarmPanelDockGap:
		x = containerW - panelW - swarmPanelMargin
		if x < swarmPanelMargin {
			x = swarmPanelMargin
		}
	}
	return x, y
}

// swarmDragHandle 让面板顶部条充当拖拽手柄：按下拖动时按增量更新浮动面板偏移。
func swarmDragHandle(s *chatState, handle ui.Element) {
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	held := false
	var lastWinX, lastWinY float32
	handle.OnPointer(func(ev ui.PointerEvent) {
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				held = true
				lastWinX, lastWinY = ev.Window.X, ev.Window.Y
			}
		case ui.PointerMove:
			if held && ev.Button == 0 {
				dx, dy := ev.Window.X-lastWinX, ev.Window.Y-lastWinY
				lastWinX, lastWinY = ev.Window.X, ev.Window.Y
				if dx != 0 || dy != 0 {
					swarmPanelMu.Lock()
					hp.offsetX += dx
					hp.offsetY += dy
					swarmPanelMu.Unlock()
					invalidateSwarmState(s)
				}
			}
		case ui.PointerRelease, ui.PointerCancel:
			held = false
		}
	})
}

// swarmPopOutBeeID 返回标题栏弹出按钮的目标 bee：优先运行中的，其次第一个；没有 bee 时返回空串。
func swarmPopOutBeeID(st SwarmState) string {
	for _, h := range st.Bees {
		if h.Status == "running" {
			return h.ThreadID
		}
	}
	if len(st.Bees) > 0 {
		return st.Bees[0].ThreadID
	}
	return ""
}

var (
	swarmFailedSeenMu sync.Mutex
	// swarmFailedSeen 记录当前进程内用户已查看的失败子代理（主会话 ID -> 子代理 ID -> 查看时的 FinishedAt）。
	// 渲染每帧只读此内存表，不做任何磁盘 I/O；开启持久化时同步落盘并在启动时由 applyUIState 恢复。
	swarmFailedSeen = make(map[string]map[string]string)
)

// swarmFailedBeeFinishedKey 返回失败子代理用于比对是否重跑的完成时间键；FinishedAt 为 nil 时记空串。
func swarmFailedBeeFinishedKey(bee SwarmBee) string {
	if bee.FinishedAt == nil {
		return ""
	}
	return bee.FinishedAt.UTC().Format(time.RFC3339Nano)
}

// swarmUnseenFailedCount 统计当前会话里处于 failed 且尚未被查看（或 FinishedAt 已变化）的子代理数量。
// 仅读取内存表，不在渲染路径做磁盘 I/O。
func swarmUnseenFailedCount(leadID string, bees []SwarmBee) int {
	if len(bees) == 0 {
		return 0
	}
	swarmFailedSeenMu.Lock()
	defer swarmFailedSeenMu.Unlock()
	leadSeen := swarmFailedSeen[leadID]
	count := 0
	for _, bee := range bees {
		if bee.Status != "failed" {
			continue
		}
		id := strings.TrimSpace(bee.ThreadID)
		if id != "" && len(leadSeen) > 0 {
			if recorded, ok := leadSeen[id]; ok && recorded == swarmFailedBeeFinishedKey(bee) {
				continue
			}
		}
		count++
	}
	return count
}

// markSwarmFailedBeesSeen 把给定列表里所有 Status == "failed" 的子代理记为已查看，
// 并在开启持久化时异步写回 ui-state.json。
func markSwarmFailedBeesSeen(s *chatState, leadID string, bees []SwarmBee) {
	if leadID == "" || len(bees) == 0 {
		return
	}
	hasFailed := false
	for _, bee := range bees {
		if bee.Status == "failed" && strings.TrimSpace(bee.ThreadID) != "" {
			hasFailed = true
			break
		}
	}
	if !hasFailed {
		return
	}

	persist := uiStatePersistenceEnabled(s)
	var records map[string]map[string]string

	swarmFailedSeenMu.Lock()
	leadSeen := swarmFailedSeen[leadID]
	changed := false
	for _, bee := range bees {
		if bee.Status != "failed" {
			continue
		}
		id := strings.TrimSpace(bee.ThreadID)
		if id == "" {
			continue
		}
		key := swarmFailedBeeFinishedKey(bee)
		if leadSeen == nil {
			leadSeen = make(map[string]string)
			swarmFailedSeen[leadID] = leadSeen
		}
		if prev, ok := leadSeen[id]; !ok || prev != key {
			leadSeen[id] = key
			changed = true
		}
	}
	if changed && persist {
		records = copyNestedStringMap(swarmFailedSeen)
	}
	swarmFailedSeenMu.Unlock()

	if changed && persist {
		saveSwarmFailedSeen(records)
	}
}

// markSwarmFailedBeeSeen 在用户点开某个具体子代理时，若它当前处于 failed 状态则记为已查看。
func markSwarmFailedBeeSeen(s *chatState, leadID string, bee SwarmBee) {
	if bee.Status != "failed" {
		return
	}
	markSwarmFailedBeesSeen(s, leadID, []SwarmBee{bee})
}

// mergeSwarmFailedSeenMemory 把启动时从磁盘读到的已查看记录并入内存表（仅由 applyUIState 调用）。
func mergeSwarmFailedSeenMemory(records map[string]map[string]string) {
	if len(records) == 0 {
		return
	}
	swarmFailedSeenMu.Lock()
	defer swarmFailedSeenMu.Unlock()
	for leadID, bees := range records {
		if leadID == "" || len(bees) == 0 {
			continue
		}
		dst := swarmFailedSeen[leadID]
		if dst == nil {
			dst = make(map[string]string, len(bees))
			swarmFailedSeen[leadID] = dst
		}
		for beeID, finishedAt := range bees {
			if beeID == "" {
				continue
			}
			dst[beeID] = finishedAt
		}
	}
}

// renderSwarmHeaderButton 渲染会话头部的 Swarm 按钮：开启时外圈绘制名册色角向渐变环，
// 关闭时与标题栏其它 Ghost 图标按钮统一，右键弹出会话专属工作模式菜单。
func renderSwarmHeaderButton(s *chatState) {
	if s == nil {
		return
	}
	if c := ui.Current(); c != nil {
		s.bindUIContext(c)
	}
	s.startSwarmWatch()
	if getSwarmPanelState(s) == nil {
		return
	}
	ui.Effect(func() {
		_ = swarmStateSignal(s).Get()
		_ = s.selectionSignal().Get()
		s.ensureSwarm()
	})

	type swarmBtnSnap struct {
		selected     string
		runningCount int
		reviewCount  int
		activeBees   []SwarmBee
		enabled      bool
		isBee        bool
		leadID       string
		pendingCount int
		failedCount  int
		floatShown   bool
		waitingBees  []string
		tooltip      string
		haloSpec     swarmHaloSpec
		on           bool
	}
	readSnap := func() swarmBtnSnap {
		_ = swarmStateSignal(s).Get()
		_ = s.selectionSignal().Get()
		s.mu.Lock()
		selected := s.selectedThreadID
		s.mu.Unlock()
		if selected == "" {
			return swarmBtnSnap{}
		}
		view := swarmStateViewFor(s)
		var runningCount, reviewCount int
		var activeBees []SwarmBee
		var enabled, isBee bool
		var leadID string
		var queued int
		if view != nil {
			runningCount = view.running
			reviewCount = view.review
			activeBees = view.active
			enabled, isBee = view.enabled, view.isBee
			leadID, queued = view.leadID, view.queued
		}
		if queued < 0 {
			queued = 0
		}
		pendingCount := runningCount + queued
		failedCount := swarmUnseenFailedCount(leadID, activeBees)
		floatShown := swarmFloatVisible(leadID, activeBees)
		waitingBees := swarmWaitingBeeIDs(s, activeBees)
		tooltip := locale.T("swmHeaderTooltipDefault")
		if n := len(waitingBees); n > 0 {
			tooltip = locale.T("swmHeaderTooltipWaiting", "count", n)
		} else if !isBee && len(activeBees) > 0 {
			tooltip = locale.T("swmHeaderTooltipActive", "count", len(activeBees))
		}
		haloSpec := swarmHaloStyle(enabled, runningCount, false)
		return swarmBtnSnap{
			selected:     selected,
			runningCount: runningCount,
			reviewCount:  reviewCount,
			activeBees:   activeBees,
			enabled:      enabled,
			isBee:        isBee,
			leadID:       leadID,
			pendingCount: pendingCount,
			failedCount:  failedCount,
			floatShown:   floatShown,
			waitingBees:  waitingBees,
			tooltip:      tooltip,
			haloSpec:     haloSpec,
			on:           haloSpec.Width > 0,
		}
	}

	ui.Show(func() bool { return readSnap().selected != "" }, func() {
		ui.Box().Key("chat-header-swarm-btn-wrap").
			Style(style.NoShrink(true)).
			Children(func() {
				hovered := ui.NewSignal(false)
				btn := ui.ButtonBase().Key("chat-header-swarm-btn").
					Label(locale.T("swmSwarm")).
					Value(func() string {
						if readSnap().on {
							return locale.T("swmAutoSwitchOn")
						}
						return locale.T("swmAutoSwitchOff")
					}).
					Tooltip(func() string { return readSnap().tooltip }).
					OnHover(func(in bool) { hovered.Set(in) }).
					Style(
						style.Width(ControlMD), style.Height(ControlMD), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center),
						style.When(func() bool { return !readSnap().on },
							style.Hover(style.Background(style.Palette.SurfaceHover)),
							style.Pressed(style.Background(style.Palette.SurfacePressed)),
						),
						composerPressStyle(true),
					)

				ui.Effect(func() {
					readSnap()
					hovered.Get()
					ThemeWindowBg()
					btn.Repaint()
				})
				btn.Draw(func(painter *ui.Painter, r ui.Rect) {
					snap := ui.Untrack(readSnap)
					if !snap.on {
						return
					}
					glow := swarmToggleGlow
					if snap.floatShown {
						glow = swarmToggleGlowOpen
					}
					paintSwarmToggle(painter, r, swarmTogglePaint{
						On:      true,
						Hovered: hovered.Peek(),
						RingW:   snap.haloSpec.Width,
						Glow:    glow,
						InnerBg: ThemeWindowBg(),
					})
				})
				focusRing(btn)
				btn.OnClick(func() {
					snap := ui.Untrack(readSnap)
					if snap.isBee {
						return
					}
					switch {
					case len(snap.waitingBees) > 0 && snap.leadID != "":
						openSwarmFloatForBee(snap.leadID, snap.waitingBees[0])
						invalidateSwarmState(s)
					case snap.runningCount > 0 && snap.leadID != "":
						if snap.floatShown {
							dismissSwarmFloatPanel(snap.leadID, snap.activeBees)
						} else {
							undismissSwarmFloatPanel(snap.leadID)
						}
						invalidateSwarmState(s)
					case snap.reviewCount > 0:
						s.openSwarmPanelWithFilter(swarmFilterReview)
					default:
						s.toggleSwarmPanel()
					}
					markSwarmFailedBeesSeen(s, snap.leadID, snap.activeBees)
				})
				// 右键菜单直接切换会话级工作模式；子线程（isBee）本身不承载主导角色，不挂菜单。
				btn.ContextMenu(func(m *ui.Menu) {
					snap := ui.Untrack(readSnap)
					if snap.isBee {
						return
					}
					current := swarmModeOptionFor(s.threadSwarmMode(snap.selected))
					for _, opt := range swarmModeOptions {
						o := opt.resolved()
						m.Item(o.Label).Checked(o.Mode == current.Mode).OnClick(func() {
							if o.Mode != current.Mode {
								s.setThreadSwarmMode(snap.selected, o.Mode)
							}
						})
					}
				})

				btn.Children(func() {
					ui.Icon(IconSwarm()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(func() style.Color {
						if readSnap().on {
							return ThemePrimaryText()
						}
						return ThemeSecondaryText()
					}))
				})

				ui.Dynamic(func() {
					snap := readSnap()
					// 右上角只显示单个数字角标，按优先级取一：等待回答 > 未查看失败 > 待审查 > 运行与排队数。
					switch {
					case len(snap.waitingBees) > 0:
						renderSwarmHeaderBadge("chat-header-swarm-waiting-badge", len(snap.waitingBees), ThemeDanger())
					case !snap.isBee && snap.failedCount > 0:
						renderSwarmHeaderBadge("chat-header-swarm-failed-badge", snap.failedCount, ThemeDanger())
					case !snap.isBee && snap.reviewCount > 0:
						renderSwarmHeaderBadge("chat-header-swarm-review-badge", snap.reviewCount, ThemeWarning())
					case !snap.isBee && snap.pendingCount > 0:
						renderSwarmHeaderBadge("chat-header-swarm-count-badge", snap.pendingCount, ThemeAccent())
					}

					// 右下角 6px 静态运行点：仅在有 bee 运行中时显示，不做任何循环动画。
					if !snap.isBee && snap.runningCount > 0 {
						ui.Box().Key("chat-header-swarm-running-dot").
							Label(locale.T("swmFilterRunning")).
							Style(style.Position(style.Absolute), style.Bottom(1.5), style.Right(1.5), style.Width(swarmRunningDotRingSize), style.Height(swarmRunningDotRingSize), style.Radius(RadiusPill), style.Background(ThemeSurfaceMain), style.Align(style.Center), style.Justify(style.Center)).
							Children(func() {
								ui.Box().Key("chat-header-swarm-running-dot-core").
									Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Success))
							})
					}
				})
			})
	})
}

// renderSwarmHeaderBadge 渲染编排按钮右上角的数字角标：用 Absolute 叠在按钮容器上，
// 不占布局宽度也不撑高按钮；背景色由调用方指定，白字，超过 99 显示 99+。
func renderSwarmHeaderBadge(key string, count int, bg style.Color) {
	text := strconv.Itoa(count)
	if count > 99 {
		text = "99+"
	}
	fg, bg := swarmHeaderBadgeColors(bg)
	ui.Row().Key(key).Label(text).Style(style.Position(style.Absolute), style.Top(-4), style.Right(-6), style.Height(IconSM), style.MinWidth(14), style.Padding(0, Space1), style.Radius(CapsuleRadius), style.Align(style.Center), style.Justify(style.Center), style.Background(bg)).Children(func() {
		ui.Text(text).Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(fg), style.SingleLine(true))
	})
}

func swarmHeaderBadgeColors(bg style.Color) (style.Color, style.Color) {
	return ThemeOnAccent(), bg
}

// reviewBeeStatusTag 计算 bee 在审查器中的状态标签文本与语义颜色。
func reviewBeeStatusTag(h SwarmBee) (string, style.Color) {
	if len(h.ConflictFiles) > 0 {
		return locale.T("swmReviewConflicts"), style.Palette.Danger
	}
	switch h.ReviewState {
	case "running":
		return locale.T("swmReviewRunning"), style.Palette.Accent
	case "rejected":
		return locale.T("swmReviewRejected"), style.Palette.Danger
	case "needs_human":
		return locale.T("swmReviewPending"), semanticStatusColor(semanticWarning)
	}
	if h.PendingMerge {
		return locale.T("swmReviewPending"), semanticStatusColor(semanticWarning)
	}
	if h.MergeError != "" {
		return locale.T("swmReviewMergeFailed"), style.Palette.Danger
	}
	if h.Merged {
		return locale.T("swmReviewMerged"), style.Palette.Success
	}
	if h.MergeDiscarded {
		return locale.T("swmReviewDiscarded"), style.Palette.TextMuted
	}
	return locale.T("swmAutoCompleted"), style.Palette.Success
}

// reviewLayerLabel 把审查决定层标识转换为界面文案，未知取值原样展示。
func reviewLayerLabel(layer string) string {
	switch layer {
	case "l0":
		return locale.T("swmReviewLayerL0")
	case "l1":
		return locale.T("swmReviewLayerL1")
	case "l2":
		return locale.T("swmReviewLayerL2")
	case "l3":
		return locale.T("swmReviewLayerL3")
	case "human":
		return locale.T("swmReviewLayerHuman")
	}
	return layer
}

// formatReviewTokenCount 格式化审查消耗的 token 数。
func formatReviewTokenCount(n int, estimated bool) string {
	count := formatTokenCount(int64(n))
	if estimated {
		return locale.T("swmReviewApproxTokens", "count", count)
	}
	return count + " tokens"
}

// swarmMergeReviewRenderHook 在合并审查内容实际重建时供测试统计次数，正式运行始终为 nil。
var swarmMergeReviewRenderHook func()

// renderSwarmMergeReview 渲染 Swarm 多 Bee 代码合并审查器。
func renderSwarmMergeReview(s *chatState, st SwarmState) {
	if s == nil {
		return
	}
	s.bindUIContext(ui.Current())
	latestState := func() SwarmState {
		if hp := getSwarmPanelState(s); hp != nil {
			swarmPanelMu.Lock()
			rev := hp.stateRev
			cur := hp.state
			swarmPanelMu.Unlock()
			if rev > 0 || cur.Available || len(cur.Bees) > 0 {
				return cur
			}
		}
		return st
	}
	sig := swarmStateSignal(s)
	reviewKey := ui.NewMemo(func() string {
		_ = sig.Get()
		return swarmMergeReviewFingerprint(s, latestState())
	})
	ui.DynamicOn(reviewKey.Get, func(_ string) {
		renderSwarmMergeReviewContent(s, latestState())
	})
}

func swarmMergeReviewFingerprint(s *chatState, st SwarmState) string {
	hp := getSwarmPanelState(s)
	if hp == nil {
		return ""
	}
	swarmPanelMu.Lock()
	selectedBeeID := hp.reviewBeeID
	reviewLoading := hp.reviewLoading
	reviewErr := hp.reviewErr
	reviewBusy := hp.reviewBusy
	filesFP := changeReviewFilesFingerprint(hp.reviewFiles)
	swarmPanelMu.Unlock()

	var b strings.Builder
	writeField := func(v string) {
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte('|')
	}
	writeBool := func(v bool) {
		if v {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('|')
	}

	writeField(selectedBeeID)
	writeBool(reviewLoading)
	writeField(reviewErr)
	writeBool(reviewBusy)
	writeField(filesFP)

	var reviewBees []SwarmBee
	for _, h := range st.Bees {
		if (h.Status == "completed" || len(h.ConflictFiles) > 0) && (h.PendingMerge || h.Merged || h.MergeDiscarded || len(h.ConflictFiles) > 0 || h.ReviewState == "running" || h.ReviewState == "rejected") {
			reviewBees = append(reviewBees, h)
		}
	}

	var curBee *SwarmBee
	for i := range reviewBees {
		if reviewBees[i].ThreadID == selectedBeeID {
			curBee = &reviewBees[i]
			break
		}
	}
	if curBee == nil && len(reviewBees) > 0 {
		curBee = &reviewBees[0]
	}

	b.WriteString(strconv.Itoa(len(reviewBees)))
	b.WriteByte('|')
	for _, h := range reviewBees {
		writeField(h.ThreadID)
		writeField(h.Name)
		b.WriteString(strconv.Itoa(h.Index))
		b.WriteByte('|')
		writeBool(len(h.ConflictFiles) > 0)
		writeField(h.ReviewState)
		writeBool(h.PendingMerge)
		writeBool(h.MergeError != "")
		writeBool(h.Merged)
		writeBool(h.MergeDiscarded)
	}

	if curBee != nil {
		writeField(curBee.ThreadID)
		writeField(curBee.Status)
		writeField(curBee.ReviewState)
		writeField(curBee.ReviewLayer)
		b.WriteString(strconv.Itoa(curBee.ReviewTokens))
		b.WriteByte('|')
		writeBool(curBee.ReviewTokensEstimated)
		writeField(curBee.ReviewReason)
		writeField(curBee.ReviewThreadID)
		writeBool(curBee.PendingMerge)
		writeBool(curBee.Merged)
		writeBool(curBee.MergeDiscarded)
		writeBool(curBee.AwaitingFinalize)
		writeField(curBee.MergeError)
		b.WriteString(strconv.Itoa(len(curBee.ReviewConcerns)))
		b.WriteByte('|')
		for _, c := range curBee.ReviewConcerns {
			writeField(c)
		}
		b.WriteString(strconv.Itoa(len(curBee.ConflictFiles)))
		b.WriteByte('|')
		for _, cf := range curBee.ConflictFiles {
			writeField(cf)
		}
		b.WriteString(strconv.Itoa(len(curBee.Acceptance)))
		b.WriteByte('|')
		for _, cmd := range curBee.Acceptance {
			writeField(cmd)
		}
		b.WriteString(strconv.Itoa(curBee.AcceptanceStep))
		b.WriteByte('|')
		if !curBee.AcceptanceStartedAt.IsZero() {
			b.WriteString(strconv.FormatInt(curBee.AcceptanceStartedAt.UnixNano(), 10))
		}
		b.WriteByte('|')
	}
	return b.String()
}

func renderSwarmMergeReviewContent(s *chatState, st SwarmState) {
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	if swarmMergeReviewRenderHook != nil {
		swarmMergeReviewRenderHook()
	}

	swarmPanelMu.Lock()
	selectedBeeID := hp.reviewBeeID
	reviewLoading := hp.reviewLoading
	reviewErr := hp.reviewErr
	reviewBusy := hp.reviewBusy
	changeReview := hp.ensureChangeReviewLocked()
	reviewFiles := make([]git.FileDiff, len(hp.reviewFiles))
	copy(reviewFiles, hp.reviewFiles)
	swarmPanelMu.Unlock()

	// 筛选出可供审查的 bee：完成且处于待审查/已合并/已放弃状态（或含冲突），
	// 以及审查进行中或审查未通过的 bee。
	var reviewBees []SwarmBee
	for _, h := range st.Bees {
		if (h.Status == "completed" || len(h.ConflictFiles) > 0) && (h.PendingMerge || h.Merged || h.MergeDiscarded || len(h.ConflictFiles) > 0 || h.ReviewState == "running" || h.ReviewState == "rejected") {
			reviewBees = append(reviewBees, h)
		}
	}

	// 确定当前选中的 bee
	var curBee *SwarmBee
	for i := range reviewBees {
		if reviewBees[i].ThreadID == selectedBeeID {
			curBee = &reviewBees[i]
			break
		}
	}
	if curBee == nil && len(reviewBees) > 0 {
		curBee = &reviewBees[0]
		selectedBeeID = curBee.ThreadID
		s.selectSwarmReviewBee(selectedBeeID)
		reviewFiles = nil
		reviewErr = ""
		reviewLoading = true
	}

	// 汇总增删行数
	adds, dels := changeReviewTotalStats(reviewFiles)

	ui.Column().Key("swarm-review-root").
		Style(style.Width(style.Fill), style.Gap(Space3)).
		Children(func() {
			// 顶部标题栏与关闭按钮；整行兼作浮动面板的拖拽手柄
			reviewHeader := ui.Row().Key("swarm-review-header").
				Style(
					style.Width(style.Fill), style.Align(style.Center), style.Margin(0, 0, Space1, 0),
					style.Cursor(style.CursorGrab), style.Pressed(style.Cursor(style.CursorGrabbing)),
				).
				Children(func() {
					ui.Text(locale.T("swmMergeReviewTitle")).
						Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text))

					ui.Spacer()

					Button(ButtonOpts{
						Key:     "swarm-review-close-btn",
						Text:    locale.T("swmBack"),
						Icon:    IconArrowLeft(),
						Label:   locale.T("commonClose"),
						Tooltip: locale.T("swmBackToSummaryTip"),
						Variant: ButtonGhost,
						Size:    ControlSM,
						OnClick: func() {
							s.closeSwarmReview()
						},
					})
				})

			swarmDragHandle(s, reviewHeader)

			if len(reviewBees) == 0 {
				ui.Row().Key("swarm-review-no-bees").
					Style(style.Padding(Space3, 0)).
					Children(func() {
						ui.Text(locale.T("swmNoReviewBees")).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
					})
				return
			}

			// bee 切换条：窄宽下允许自动换行并收缩长名字
			ui.Row().Key("swarm-review-tabs").
				Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					for _, h := range reviewBees {
						beeItem := h
						isSelected := beeItem.ThreadID == selectedBeeID
						tagText, tagColor := reviewBeeStatusTag(beeItem)
						displayName := beeItem.Name
						if displayName == "" {
							displayName = locale.T("swmBeeIndexed", "index", beeItem.Index)
						}

						tabAttrs := []style.Attr{
							style.MinWidth(0), style.MaxWidth(style.Percent(100)),
							style.Radius(RadiusSM), style.Padding(Space1, Space3),
							composerPressStyle(true),
						}
						if isSelected {
							tabAttrs = append(tabAttrs, style.Background(ThemeSelected))
						} else {
							tabAttrs = append(tabAttrs, style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
						}
						tabBtn := ui.ButtonBase().Key("swarm-review-tab-" + beeItem.ThreadID).
							Label(displayName).
							Tooltip(displayName + " · " + tagText).
							Style(tabAttrs...)
						focusRing(tabBtn)
						tabBtn.OnClick(func() {
							s.selectSwarmReviewBee(beeItem.ThreadID)
						})
						tabBtn.Children(func() {
							ui.Row().Key("swarm-review-tab-inner-"+beeItem.ThreadID).
								Style(style.MinWidth(0), style.Gap(Space1), style.Align(style.Center)).
								Children(func() {
									titleColor := style.Palette.Text
									if isSelected {
										titleColor = style.Palette.Accent
									}
									ui.Text(displayName).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(titleColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))

									ui.Text(tagText).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(tagColor), style.SingleLine(true), style.NoShrink(true))
								})
						})
					}
				})

			// 选中 bee 的元信息与操作栏
			if curBee != nil {
				beeSnapshot := *curBee
				var warningNotice, metaText, reasonText, concernsTitle string
				if beeSnapshot.ReviewState == "rejected" {
					warningNotice = locale.T("swmReviewRejectedWarning")
				}
				if beeSnapshot.ReviewLayer != "" {
					metaText = reviewLayerLabel(beeSnapshot.ReviewLayer)
					if beeSnapshot.ReviewTokens > 0 {
						metaText += " · " + formatReviewTokenCount(beeSnapshot.ReviewTokens, beeSnapshot.ReviewTokensEstimated)
					}
				}
				if beeSnapshot.ReviewReason != "" {
					if beeSnapshot.ReviewState == "rejected" {
						reasonText = locale.T("swmReviewFeedbackPrefix", "reason", beeSnapshot.ReviewReason)
					} else {
						reasonText = locale.T("swmReviewModelFeedbackPrefix", "reason", beeSnapshot.ReviewReason)
					}
				}
				concerns := swarm.DisplayReviewConcerns(beeSnapshot.ReviewConcerns)
				if len(concerns) > 0 {
					concernsTitle = locale.T("swmReviewConcerns")
				}
				var errLines []string
				if len(beeSnapshot.ConflictFiles) > 0 {
					errLines = append(errLines, locale.T("swmConflictFilesLine", "files", strings.Join(beeSnapshot.ConflictFiles, ", ")))
				}
				if beeSnapshot.MergeError != "" {
					errLines = append(errLines, locale.T("swmMergeErrorLine", "err", beeSnapshot.MergeError))
				}
				var footerAction func()
				if beeSnapshot.ReviewThreadID != "" {
					reviewThreadID := beeSnapshot.ReviewThreadID
					footerAction = func() {
						viewReviewThread := locale.T("swmViewReviewThread")
						Button(ButtonOpts{
							Key:     "swarm-review-open-review-thread-btn",
							Text:    viewReviewThread,
							Icon:    IconEye(),
							Label:   viewReviewThread,
							Tooltip: viewReviewThread,
							Size:    ControlSM,
							Variant: ButtonGhost,
							OnClick: func() {
								s.closeSwarmReview()
								s.selectThread(reviewThreadID)
							},
						})
					}
				}

				renderChangeReviewBanner("swarm-review-bee-info", changeReviewBannerOpts{
					SummaryRow: func() {
						ui.Row().Key("swarm-review-action-row").
							Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.Gap(Space2)).
							Children(func() {
								fileCountText := locale.T("swmChangedFilesCount", "count", len(reviewFiles))
								ui.Text(fileCountText).
									Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true), style.NoShrink(true))

								if adds > 0 {
									ui.Textf("+%d", adds).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Success), style.SingleLine(true), style.NoShrink(true))
								}
								if dels > 0 {
									ui.Textf("-%d", dels).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.NoShrink(true))
								}

								ui.Spacer()

								switch {
								case beeSnapshot.ReviewState == "running":
									ui.Text(locale.T("swmReviewModelReviewing")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Accent), style.NoShrink(true))
								case beeSnapshot.ReviewState == "rejected":
									ui.Text(locale.T("swmReviewRejected")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Danger), style.NoShrink(true))
								case beeSnapshot.PendingMerge:
									// 审批操作按钮由下方共享审批栏统一渲染
								case beeSnapshot.Merged:
									ui.Text(locale.T("swmReviewMerged")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Success), style.NoShrink(true))
								case beeSnapshot.MergeDiscarded:
									ui.Text(locale.T("swmMergeDiscarded")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
								default:
									beeStatus := MapSwarmBeeStatus(beeSnapshot)
									_, statusColor := swarmStatusTone(beeStatus)
									ui.Text(swarmStatusLabel(beeStatus)).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(statusColor), style.NoShrink(true))
								}

								// 把当前选中的 bee 弹出为独立窗口
								openNewWin := locale.T("swmOpenInNewWindow")
								IconButton(IconButtonProps{
									Key:     "swarm-review-pop-out-btn",
									Icon:    IconSquareArrowOutUpRight(),
									Label:   openNewWin,
									Tooltip: openNewWin,
									Size:    ControlSM,
									Variant: ButtonGhost,
									OnClick: func() {
										s.popOutSwarmBee(beeSnapshot.ThreadID)
									},
								})
							})

						if beeSnapshot.PendingMerge && beeSnapshot.ReviewState != "running" && beeSnapshot.ReviewState != "rejected" {
							approveDisabled := reviewLoading || len(reviewFiles) == 0
							approveLabel := locale.T("swmApproveMerge")
							discardLabel := locale.T("swmDiscard")
							renderChangeReviewApprovalBar("swarm-review-"+beeSnapshot.ThreadID, changeReviewApprovalBarOpts{
								Busy:         reviewBusy,
								BusyKey:      "swarm-panel-run-merge-busy-" + beeSnapshot.ThreadID,
								BusyText:     locale.T("swmProcessingDots"),
								PrimaryFirst: true,
								Primary: &changeReviewApprovalAction{
									Key:      "swarm-review-approve-btn",
									Text:     approveLabel,
									Label:    approveLabel,
									Variant:  ButtonPrimary,
									Size:     ControlSM,
									Disabled: func() bool { return approveDisabled },
									OnClick: func() {
										if approveDisabled {
											return
										}
										s.approveSwarmMerge(beeSnapshot.ThreadID)
									},
								},
								Secondary: &changeReviewApprovalAction{
									Key:     "swarm-review-discard-btn",
									Text:    discardLabel,
									Label:   discardLabel,
									Variant: ButtonDanger,
									Size:    ControlSM,
									OnClick: func() {
										swarmPanelMu.Lock()
										hp.discardBeeID = beeSnapshot.ThreadID
										hp.discardConfirmOpen = true
										swarmPanelMu.Unlock()
										invalidateSwarmState(s)
									},
								},
							})
						}
					},
					WarningNotice: warningNotice,
					MetaText:      metaText,
					ReasonText:    reasonText,
					ConcernsTitle: concernsTitle,
					Concerns:      concerns,
					AcceptanceBee: &beeSnapshot,
					FooterAction:  footerAction,
					ErrorLines:    errLines,
				})
			}

			// 下方统一 DiffView 变更审查列表
			curBeeID := ""
			if curBee != nil {
				curBeeID = curBee.ThreadID
			}
			renderChangeReviewDiff("swarm-review-diff", changeReview, changeReviewDiffOpts{
				Files:              reviewFiles,
				Loading:            reviewLoading,
				LoadingText:        locale.T("commonLoading"),
				Err:                reviewErr,
				EmptyText:          locale.T("swmNoChanges"),
				OnRetry:            func() { s.selectSwarmReviewBee(curBeeID) },
				MaxExpandedDefault: changeReviewDefaultMaxExpand,
				ShowReadToggle:     true,
				ScopeKey:           curBeeID,
				Invalidate:         func() { invalidateSwarmState(s) },
			})
		})
}

func swarmBeeMatchesFilter(h SwarmBee, filter swarmPanelFilter) bool {
	switch filter {
	case swarmFilterRunning:
		return h.Status == "running"
	case swarmFilterReview:
		return h.PendingMerge || h.ReviewState == "running" || h.ReviewState == "rejected" || len(h.ConflictFiles) > 0
	case swarmFilterFinished:
		return h.Status != "running"
	default:
		return true
	}
}

func swarmFilterCounts(bees []SwarmBee) (all, running, review, finished int) {
	all = len(bees)
	for _, h := range bees {
		if swarmBeeMatchesFilter(h, swarmFilterRunning) {
			running++
		}
		if swarmBeeMatchesFilter(h, swarmFilterReview) {
			review++
		}
		if swarmBeeMatchesFilter(h, swarmFilterFinished) {
			finished++
		}
	}
	return all, running, review, finished
}

func swarmFilterBees(bees []SwarmBee, filter swarmPanelFilter) []SwarmBee {
	if filter == swarmFilterAll {
		return bees
	}
	filtered := make([]SwarmBee, 0, len(bees))
	for _, h := range bees {
		if swarmBeeMatchesFilter(h, filter) {
			filtered = append(filtered, h)
		}
	}
	return filtered
}

func swarmFilterEmptyText(filter swarmPanelFilter) string {
	switch filter {
	case swarmFilterRunning:
		return locale.T("swmFilterEmptyRunning")
	case swarmFilterReview:
		return locale.T("swmFilterEmptyReview")
	case swarmFilterFinished:
		return locale.T("swmFilterEmptyFinished")
	default:
		return locale.T("swmNoBees")
	}
}

func swarmPanelHeaderSummary(st SwarmState) string {
	_, running, review, _ := swarmFilterCounts(st.Bees)
	var parts []string
	if running > 0 {
		parts = append(parts, locale.T("swmSummaryRunning", "count", running))
	}
	if review > 0 {
		parts = append(parts, locale.T("swmSummaryReview", "count", review))
	}
	if len(parts) == 0 && len(st.Bees) > 0 {
		parts = append(parts, locale.T("swmSummaryTotal", "count", len(st.Bees)))
	}
	if st.Queued > 0 {
		parts = append(parts, locale.T("swmSummaryQueued", "count", st.Queued))
	}
	return strings.Join(parts, " · ")
}

func renderSwarmPanelHeader(s *chatState, isLoading bool, errMsg string, st SwarmState, reviewOpen bool) {
	normalReady := !isLoading && errMsg == "" && st.Available && !st.IsBee
	header := ui.Row().Key("swarm-panel-header").
		Style(
			style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Align(style.Center), style.Gap(Space2),
			style.Padding(Space3, Space4), style.BorderColor(style.Palette.Border),
			style.Cursor(style.CursorGrab), style.Pressed(style.Cursor(style.CursorGrabbing)), style.BorderWidth(0, 0, Hairline, 0),
		).
		Children(func() {
			ui.Text(locale.T("swmPanelTitle")).
				Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.NoShrink(true))

			if normalReady {
				if summary := swarmPanelHeaderSummary(st); summary != "" {
					ui.Text(summary).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				}
			}

			ui.Spacer()

			if normalReady && !reviewOpen {
				if beeID := swarmPopOutBeeID(st); beeID != "" {
					openNewWin := locale.T("swmOpenInNewWindow")
					IconButton(IconButtonProps{
						Key:     "swarm-pop-out-btn",
						Icon:    IconSquareArrowOutUpRight(),
						Label:   openNewWin,
						Tooltip: openNewWin,
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: func() {
							s.popOutSwarmBee(beeID)
						},
					})
				}
			}

			closePanelA11y := locale.T("swmClosePanelA11y")
			IconButton(IconButtonProps{
				Key:     "swarm-panel-close-btn",
				Icon:    IconX(),
				Label:   closePanelA11y,
				Tooltip: closePanelA11y,
				Size:    ControlSM,
				Variant: ButtonGhost,
				OnClick: func() {
					s.toggleSwarmPanel()
				},
			})
		})

	swarmDragHandle(s, header)
}

func renderSwarmPanelToolbar(s *chatState, hp *swarmPanelState, st SwarmState, filter swarmPanelFilter) {
	var hasRunning, hasFinished bool
	for _, h := range st.Bees {
		if h.Status == "running" {
			hasRunning = true
		} else {
			hasFinished = true
		}
	}
	if st.Queued > 0 {
		hasRunning = true
	}

	ui.Column().Key("swarm-panel-toolbar").
		Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Gap(Space2), style.Padding(Space2, Space4, Space3, Space4), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			ui.Row().Key("swarm-panel-actions").
				Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.Gap(Space2)).
				Children(func() {
					if st.Enabled {
						plansVariant := ButtonGhost
						var plansIcon *ui.SVG
						if st.PlansOnly {
							plansVariant = ButtonSecondary
							plansIcon = IconCheck()
						}
						plansOnly := locale.T("swmPlansOnly")
						plansBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("plans") }
						Button(ButtonOpts{
							Key:      "swarm-plans-only-btn",
							Text:     plansOnly,
							Icon:     plansIcon,
							Label:    plansOnly,
							Tooltip:  locale.T("swmPlansOnlyTip"),
							Variant:  plansVariant,
							Size:     ControlXS,
							Disabled: plansBusy,
							Loading:  plansBusy,
							OnClick: func() {
								s.setSwarmPlansOnly(!st.PlansOnly)
							},
						})
					}

					toggleLabel := locale.T("swmToggleOn")
					if st.Enabled {
						toggleLabel = locale.T("swmToggleOff")
					}
					enabledBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("enabled") }
					Button(ButtonOpts{
						Key:      "swarm-toggle-btn",
						Text:     toggleLabel,
						Label:    toggleLabel,
						Tooltip:  locale.T("swmToggleSwarmTip"),
						Variant:  ButtonSecondary,
						Size:     ControlXS,
						Disabled: enabledBusy,
						Loading:  enabledBusy,
						OnClick: func() {
							s.setSwarmEnabled(!st.Enabled)
						},
					})

					if hasRunning {
						stopAll := locale.T("swmStopAll")
						stopAllBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("stop-all") }
						Button(ButtonOpts{
							Key:      "swarm-stop-all-btn",
							Text:     stopAll,
							Label:    stopAll,
							Tooltip:  locale.T("swmStopAllTip"),
							Variant:  ButtonDanger,
							Size:     ControlXS,
							Disabled: stopAllBusy,
							Loading:  stopAllBusy,
							OnClick: func() {
								s.stopAllSwarmBees()
							},
						})
					}

					if hasFinished {
						clearFinished := locale.T("swmClearFinished")
						clearBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("clear") }
						Button(ButtonOpts{
							Key:      "swarm-clear-finished-btn",
							Text:     clearFinished,
							Label:    clearFinished,
							Tooltip:  locale.T("swmClearFinishedTip"),
							Variant:  ButtonGhost,
							Size:     ControlXS,
							Disabled: clearBusy,
							Loading:  clearBusy,
							OnClick: func() {
								s.clearFinishedSwarmBees()
							},
						})
					}
				})

			if len(st.Bees) > 0 {
				allCount, runningCount, reviewCount, finishedCount := swarmFilterCounts(st.Bees)
				selected := int(filter)
				if selected < 0 || selected > int(swarmFilterFinished) {
					selected = 0
				}
				selectedSig := ui.NewSignal(selected)
				SegmentedFill("swarm-panel-filter", selectedSig, []Segment{
					{Label: locale.T("swmAll"), Count: allCount},
					{Label: locale.T("swmFilterRunning"), Count: runningCount},
					{Label: locale.T("swmStatusWaitingReview"), Count: reviewCount},
					{Label: locale.T("swmFilterFinished"), Count: finishedCount},
				}, func(idx int) {
					swarmPanelMu.Lock()
					hp.filter = swarmPanelFilter(idx)
					swarmPanelMu.Unlock()
					invalidateSwarmState(s)
				})
			}
		})
}

var (
	swarmPanelBodyRenderHook func()
	swarmBeeRowRenderHook    func(h SwarmBee)
)

func swarmPanelHeaderFingerprint(open bool, selectedID string, isInitialLoading bool, errMsg string, st SwarmState, reviewOpen bool, filter swarmPanelFilter) string {
	if !open || selectedID == "" {
		return ""
	}
	var b strings.Builder
	writeField := func(v string) {
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte('|')
	}
	writeBool := func(v bool) {
		if v {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('|')
	}
	writeField(selectedID)
	writeBool(isInitialLoading)
	writeField(errMsg)
	writeBool(st.Available)
	writeBool(st.IsBee)
	writeBool(reviewOpen)
	b.WriteString(strconv.Itoa(int(filter)))
	b.WriteByte('|')
	if !isInitialLoading && errMsg == "" && st.Available && !st.IsBee {
		writeBool(st.Enabled)
		writeBool(st.PlansOnly)
		b.WriteString(strconv.Itoa(st.Queued))
		b.WriteByte('|')
		allCount, runningCount, reviewCount, finishedCount := swarmFilterCounts(st.Bees)
		b.WriteString(strconv.Itoa(allCount))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(runningCount))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(reviewCount))
		b.WriteByte(':')
		b.WriteString(strconv.Itoa(finishedCount))
		b.WriteByte('|')
		if !reviewOpen {
			writeField(swarmPopOutBeeID(st))
		}
	}
	return b.String()
}

func swarmPanelBodyFingerprint(open bool, selectedID string, isInitialLoading bool, errMsg string, st SwarmState, reviewOpen bool, filter swarmPanelFilter) string {
	if !open || selectedID == "" {
		return ""
	}
	var b strings.Builder
	writeField := func(v string) {
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte('|')
	}
	writeBool := func(v bool) {
		if v {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('|')
	}
	writeField(selectedID)
	writeBool(isInitialLoading)
	writeField(errMsg)
	writeBool(st.Available)
	writeBool(st.IsBee)
	writeBool(reviewOpen)
	if isInitialLoading || errMsg != "" || !st.Available {
		return b.String()
	}
	if st.IsBee {
		writeField(st.LeadThreadID)
		return b.String()
	}
	if reviewOpen {
		return b.String()
	}

	writeField(st.LeadThreadID)
	b.WriteString(strconv.Itoa(st.Interrupted))
	b.WriteByte('|')
	b.WriteString(strconv.Itoa(int(filter)))
	b.WriteByte('|')
	writeBool(len(st.Bees) == 0)
	if len(st.Bees) == 0 {
		return b.String()
	}

	filtered := swarmFilterBees(st.Bees, filter)
	b.WriteString(strconv.Itoa(len(filtered)))
	b.WriteByte('|')
	for _, h := range filtered {
		b.WriteString(strconv.Itoa(h.Index))
		b.WriteByte('|')
		writeField(h.ThreadID)
		writeField(h.Name)
		writeField(h.Tier)
		writeBool(h.ReadOnly)
		writeField(MapSwarmBeeStatus(h))
		writeField(h.Status)
		writeField(h.Provider)
		writeField(h.Model)
		writeBool(h.DirectModel)
		writeBool(h.ReadOnlyViolation)
		if h.Credibility != nil && h.Credibility.Cited > 0 && !h.ReadOnlyViolation {
			b.WriteString(strconv.Itoa(h.Credibility.Cited))
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(h.Credibility.Verified))
			b.WriteByte('|')
			writeField(h.Credibility.Summary)
		} else {
			b.WriteString("0|")
		}
		writeField(h.ReviewState)
		writeBool(h.PendingMerge)
		writeBool(h.Merged)
		writeBool(h.MergeDiscarded)
		b.WriteString(strconv.Itoa(len(h.ConflictFiles)))
		b.WriteByte('|')
		for _, cf := range h.ConflictFiles {
			writeField(cf)
		}
		writeField(h.MergeError)
	}
	return b.String()
}

// renderSwarmPanel 渲染 Swarm 浮动协作面板：不透明大圆角卡片，固定顶栏可拖拽，靠近左右边缘时吸附停靠。
func renderSwarmPanel(s *chatState) {
	if s != nil {
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	c := ui.Current()
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}

	isOpen := func() bool {
		_ = swarmStateSignal(s).Get()
		swarmPanelMu.Lock()
		open := hp.open
		swarmPanelMu.Unlock()
		if !open {
			return false
		}
		s.mu.Lock()
		selectedID := s.selectedThreadID
		s.mu.Unlock()
		return selectedID != ""
	}

	sig := swarmStateSignal(s)
	snapPanel := func() (open bool, selectedID string, loading, loaded bool, errMsg string, st SwarmState, reviewOpen bool, filter swarmPanelFilter, discardOpen bool, discardBeeID string) {
		swarmPanelMu.Lock()
		open = hp.open
		loading = hp.loading
		loaded = hp.loaded
		errMsg = hp.err
		st = hp.state
		reviewOpen = hp.reviewOpen
		filter = hp.filter
		discardOpen = hp.discardConfirmOpen
		discardBeeID = hp.discardBeeID
		swarmPanelMu.Unlock()
		s.mu.Lock()
		selectedID = s.selectedThreadID
		s.mu.Unlock()
		return
	}

	winSize := c.Size()
	ui.Show(isOpen, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			swarmPanelMu.Lock()
			hp.open = false
			hp.reviewOpen = false
			swarmPanelMu.Unlock()
			invalidateSwarmState(s)
		})
		headerKey := ui.NewMemo(func() string {
			_ = sig.Get()
			open, selectedID, loading, loaded, errMsg, st, reviewOpen, filter, _, _ := snapPanel()
			return swarmPanelHeaderFingerprint(open, selectedID, loading && !loaded, errMsg, st, reviewOpen, filter)
		})
		bodyKey := ui.NewMemo(func() string {
			_ = sig.Get()
			open, selectedID, loading, loaded, errMsg, st, reviewOpen, filter, _, _ := snapPanel()
			return swarmPanelBodyFingerprint(open, selectedID, loading && !loaded, errMsg, st, reviewOpen, filter)
		})
		discardKey := ui.NewMemo(func() string {
			_ = sig.Get()
			open, selectedID, _, _, _, _, _, _, discardOpen, discardBeeID := snapPanel()
			if !open || selectedID == "" || !discardOpen {
				return ""
			}
			return "1|" + discardBeeID
		})

		type panelBox struct {
			x, y, w, availW, maxH float32
		}
		cardMemo := ui.NewMemo(func() panelBox {
			_ = sig.Get()
			sz := winSize.Get()
			winW, winH := sz.Width, sz.Height
			availW := max(0, winW-2*swarmPanelMargin)
			availH := max(0, winH-2*swarmPanelMargin)
			swarmPanelMu.Lock()
			reviewOpen := hp.reviewOpen
			ox, oy := hp.offsetX, hp.offsetY
			swarmPanelMu.Unlock()
			targetW := float32(480)
			targetH := float32(520)
			if reviewOpen {
				targetW = 680
				targetH = 640
			}
			panelW := min(targetW, availW)
			panelMaxH := min(targetH, availH)
			baseX := winW - panelW - swarmPanelMargin
			x, y := dockSwarmPanelPos(baseX+ox, swarmPanelAnchorY+oy, panelW, panelMaxH, winW, winH)
			swarmPanelMu.Lock()
			hp.offsetX, hp.offsetY = x-baseX, y-swarmPanelAnchorY
			swarmPanelMu.Unlock()
			return panelBox{x: x, y: y, w: panelW, availW: availW, maxH: panelMaxH}
		})

		ui.Overlay(func() {
			card := ui.Column().Key("swarm-panel-root").
				BaseStyle(elevationShadowAttr(ElevDialog)).
				Style(
					style.Position(style.Absolute),
					style.Left(func() float32 { return cardMemo.Get().x }),
					style.Top(func() float32 { return cardMemo.Get().y }),
					style.Width(func() float32 { return cardMemo.Get().w }),
					style.MaxWidth(func() float32 { return cardMemo.Get().availW }),
					style.MaxHeight(func() float32 { return cardMemo.Get().maxH }),
					style.Radius(swarmPanelRadius),
					style.Background(style.Palette.Surface),
					style.BorderWidth(1),
					style.BorderColor(style.Palette.Border),
					style.Overflow(style.Clip),
				).
				Children(func() {
					ui.DynamicOn(headerKey.Get, func(k string) {
						if k == "" {
							return
						}
						open, selectedID, loading, loaded, errMsg, st, reviewOpen, filter, _, _ := snapPanel()
						if !open || selectedID == "" {
							return
						}
						isInitialLoading := loading && !loaded
						// 1. 固定顶栏：所有状态分支统一共用固定顶栏与关闭按钮
						renderSwarmPanelHeader(s, isInitialLoading, errMsg, st, reviewOpen)

						// 2. 快捷操作与四态分段筛选条（常规视图下固定在滚动区上方）
						if !isInitialLoading && errMsg == "" && st.Available && !st.IsBee && !reviewOpen {
							renderSwarmPanelToolbar(s, hp, st, filter)
						}
					})

					// 3. 独立内容滚动区留在不随轮询重建的外层作用域
					ui.ScrollView().Key("swarm-panel-scroll").
						Style(style.Width(style.Fill), style.MinHeight(0), style.Padding(Space3, Space4)).
						Children(func() {
							ui.DynamicOn(bodyKey.Get, func(k string) {
								if k == "" {
									return
								}
								open, selectedID, loading, loaded, errMsg, st, reviewOpen, _, _, _ := snapPanel()
								if !open || selectedID == "" {
									return
								}
								if swarmPanelBodyRenderHook != nil {
									swarmPanelBodyRenderHook()
								}
								isInitialLoading := loading && !loaded
								if isInitialLoading {
									renderSkeletonRows("swarm-skeleton", 3, uiFontPeek(TypeBody)+2*Space3, Space2)
									return
								}

								if errMsg != "" {
									ui.Row().Key("swarm-error-row").
										Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Gap(Space3), style.Align(style.Center), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Danger.Alpha(0.12))).
										Children(func() {
											ui.Text(errMsg).
												Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger), style.MinWidth(0))
											retryLabel := locale.T("commonRetry")
											Button(ButtonOpts{
												Key:     "swarm-retry-btn",
												Text:    retryLabel,
												Label:   retryLabel,
												Tooltip: locale.T("swmRetryReloadSwarmTip"),
												Variant: ButtonGhost,
												Size:    ControlXS,
												OnClick: func() {
													s.loadSwarm(selectedID)
												},
											})
										})
									return
								}

								if !st.Available {
									ui.Row().Key("swarm-unavailable-row").
										Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.08))).
										Children(func() {
											ui.Text(locale.T("swmUnavailableNoGit")).
												Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
										})
									return
								}

								if st.IsBee {
									leadShort := st.LeadThreadID
									if len(leadShort) > 8 {
										leadShort = leadShort[:8]
									}
									desc := locale.T("swmIsBeeNotice")
									if leadShort != "" {
										desc = locale.T("swmIsBeeNoticeWithLead", "lead", leadShort)
									}
									ui.Row().Key("swarm-is-bee-row").
										Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.08))).
										Children(func() {
											ui.Text(desc).
												Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
										})
									return
								}

								if reviewOpen {
									renderSwarmMergeReview(s, st)
									return
								}

								renderSwarmNormal(s, st)
							})
						})
				})
			_ = card
		})

		// 放弃合并的二次确认挂在根层、且在浮动面板之后渲染：嵌在面板卡片里会被裁剪，
		// 后渲染的弹窗同时能优先拿到 Esc。
		ui.DynamicOn(discardKey.Get, func(k string) {
			if k == "" {
				RenderConfirmDialog(ConfirmDialog{Key: modalDragSwarmDiscard})
				return
			}
			_, _, _, _, _, _, _, _, discardOpen, discardBeeID := snapPanel()
			if !discardOpen {
				RenderConfirmDialog(ConfirmDialog{Key: modalDragSwarmDiscard})
				return
			}
			discardOpenSig := ui.NewSignal(true)
			RenderConfirmDialog(ConfirmDialog{
				Key:          modalDragSwarmDiscard,
				Open:         discardOpenSig,
				Tone:         ConfirmDanger,
				Title:        locale.T("swmDiscardChangesTitle"),
				Body:         locale.T("swmDiscardChangesBody"),
				ConfirmLabel: locale.T("swmDiscardChanges"),
				CancelLabel:  locale.T("commonCancel"),
				OnConfirm: func() {
					discardOpenSig.Set(false)
					swarmPanelMu.Lock()
					hp.discardConfirmOpen = false
					hp.discardBeeID = ""
					swarmPanelMu.Unlock()
					invalidateSwarmState(s)
					s.discardSwarmMerge(discardBeeID)
				},
				OnCancel: func() {
					discardOpenSig.Set(false)
					swarmPanelMu.Lock()
					hp.discardConfirmOpen = false
					hp.discardBeeID = ""
					swarmPanelMu.Unlock()
					invalidateSwarmState(s)
				},
			})
		})
	})
}

// renderSwarmNormal 渲染 normal 状态下的 Swarm 成员列表内容区。
func renderSwarmNormal(s *chatState, st SwarmState) {
	// 重启后被中断的子代理/排队条目：在 bee 列表上方给出一条续跑横幅；
	// 子代理自己的会话视图由 renderSwarmPanel 提前返回，这里再兜一层 IsBee 判断。
	if !st.IsBee {
		leadID := strings.TrimSpace(st.LeadThreadID)
		if leadID == "" {
			leadID = s.swarmTargetLeadID()
		}
		renderSwarmInterruptedBanner(s, leadID, st.Interrupted)
	}

	if len(st.Bees) == 0 {
		ui.Row().Key("swarm-empty-bees").
			Style(style.Padding(Space3, 0)).
			Children(func() {
				ui.Text(locale.T("swmNoBees")).
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
			})
		return
	}

	filter := swarmFilterAll
	if hp := getSwarmPanelState(s); hp != nil {
		swarmPanelMu.Lock()
		filter = hp.filter
		swarmPanelMu.Unlock()
	}

	filtered := swarmFilterBees(st.Bees, filter)
	if len(filtered) == 0 {
		ui.Row().Key("swarm-filter-empty").
			Style(style.Width(style.Fill), style.Padding(Space3, 0)).
			Children(func() {
				ui.Text(swarmFilterEmptyText(filter)).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
			})
		return
	}

	ui.Column().Key("swarm-bees-list").
		Style(style.Width(style.Fill), style.Gap(Space2)).
		Children(func() {
			for i, h := range filtered {
				renderSwarmBeeRow(s, h, i)
			}
		})
}

// swarmTierName 返回指定档位 ID 在全局设置中配置的展示名称；未配置或未找到时回退为 tierID 本身。
func swarmTierName(s *chatState, tierID string) string {
	st := getChatSettings(s)
	if st != nil {
		st.cfgMu.Lock()
		tiers := slices.Clone(st.cfg.Orchestration.Tiers)
		st.cfgMu.Unlock()
		id := strings.TrimSpace(tierID)
		for _, t := range tiers {
			if strings.TrimSpace(t.ID) == id {
				if strings.TrimSpace(t.Name) != "" {
					return t.Name
				}
				return t.ID
			}
		}
	}
	return tierID
}

// renderSwarmBeeRow 渲染单个可点击的 bee 卡片行。
func renderSwarmBeeRow(s *chatState, h SwarmBee, idx int) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	if swarmBeeRowRenderHook != nil {
		swarmBeeRowRenderHook(h)
	}
	threadID := strings.TrimSpace(h.ThreadID)
	latestBee := func() SwarmBee {
		if s == nil || threadID == "" {
			return h
		}
		_ = swarmStateSignal(s).Get()
		view := swarmStateViewFor(s)
		if view != nil {
			for _, cur := range view.active {
				if strings.TrimSpace(cur.ThreadID) == threadID {
					return cur
				}
			}
		}
		return h
	}
	key := fmt.Sprintf("swarm-bee-%d-%s", h.Index, h.ThreadID)
	rowLabel := fmt.Sprintf("#%d %s", h.Index, h.Name)
	row := ui.Row().Key(key).
		Style(
			style.Width(style.Fill),
			style.MinWidth(0),
			style.Padding(Space3, Space3),
			style.Gap(Space2),
			style.Align(style.Start),
			style.Radius(RadiusSM),
			style.Background(style.Palette.Surface),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			style.BorderWidth(1),
			style.BorderColor(style.Palette.Border),
		)
	row.Children(func() {
		openBtn := ui.ButtonBase().Key(key+"-open").
			Label(rowLabel).
			Style(style.Grow(1), style.MinWidth(0))
		focusRing(openBtn)
		openBtn.OnClick(func() {
			if h.PendingMerge || h.ReviewState == "rejected" {
				s.openSwarmReview(h.ThreadID)
			} else if h.ThreadID != "" {
				leadID := s.swarmTargetLeadID()
				openSwarmFloatForBee(leadID, h.ThreadID)
				markSwarmFailedBeeSeen(s, leadID, h)
				invalidateSwarmState(s)
			}
		})
		openBtn.Children(func() {
			ui.Column().Key(key+"-body").
				Style(style.Width(style.Fill), style.Grow(1), style.MinWidth(0), style.Gap(Space1)).
				Children(func() {
					ui.Row().Key(key+"-meta").
						Style(style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							// #Index Name
							title := fmt.Sprintf("#%d %s", h.Index, h.Name)
							ui.Text(title).
								Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))

							if h.Tier != "" {
								renderSwarmTierChip("bee-tier-"+h.ThreadID, swarmTierName(s, h.Tier), h.Tier, h.ReadOnly)
							}

							// status label in status color
							beeStatus := MapSwarmBeeStatus(h)
							_, statusColor := swarmStatusTone(beeStatus)
							ui.Text(swarmStatusLabel(beeStatus)).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(statusColor))

							// provider/model small (show short model name: last path segment of Model)
							provModel := strings.TrimSpace(h.Provider)
							if s != nil {
								provModel = s.providerDisplayName(provModel)
							}
							shortModel := strings.TrimSpace(h.Model)
							if idx := strings.LastIndex(shortModel, "/"); idx != -1 {
								shortModel = shortModel[idx+1:]
							}
							if shortModel != "" {
								if provModel != "" {
									provModel += " / " + shortModel
								} else {
									provModel = shortModel
								}
							}
							if provModel != "" {
								ui.Text(provModel).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
							}

							if h.DirectModel {
								ui.Row().Key(key+"-direct-model-tag").
									Style(style.BorderWidth(1), style.BorderColor(style.Palette.Accent.Alpha(0.5)), style.Radius(RadiusXS), style.Padding(Space0, Space1)).
									Tooltip(locale.T("swmDirectModelTip")).
									Children(func() {
										ui.Text(locale.T("swmDirectModelTag")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
									})
							}

							// tokens & toolCalls
							ui.Text(func() string {
								cur := latestBee()
								return locale.T("swmUsageTools", "tokens", formatTokenCount(int64(cur.Tokens)), "tools", cur.ToolCalls)
							}).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))

							// 越权写入 tag when ReadOnlyViolation
							if h.ReadOnlyViolation {
								ui.Row().Key(key+"-read-only-violation-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Danger.Alpha(0.15))).
									Tooltip(locale.T("swmReadOnlyViolationTip")).
									Children(func() {
										ui.Text(locale.T("swmReadOnlyViolationTag")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Danger))
									})
							} else if h.Credibility != nil && h.Credibility.Cited > 0 {
								badgeColor := style.Palette.Success
								badgeIcon := IconCircleCheck()
								if h.Credibility.Verified != h.Credibility.Cited ||
									swarmCredibilityWarns(h.Credibility.Summary) {
									badgeColor = style.Palette.Warning
									badgeIcon = IconOctagonAlert()
								}
								ui.Row().Key(key+"-credibility-badge").
									Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Gap(Space1), style.Align(style.Center), style.Background(badgeColor.Alpha(0.15))).
									Tooltip(locale.T("swmCredibilityTooltip", "summary", swarmCredibilityText(h.Credibility.Summary))).
									Children(func() {
										ui.Icon(badgeIcon).
											Style(style.Width(swarmCredibilityIconSize), style.Height(swarmCredibilityIconSize), style.TextColor(badgeColor))
										ui.Textf("%d/%d", h.Credibility.Verified, h.Credibility.Cited).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(badgeColor))
									})
							}

							// 审查状态 tag：审查中、审查未通过或待审查
							if h.ReviewState == "running" {
								ui.Row().Key(key+"-review-running-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Accent.Alpha(0.15))).
									Children(func() {
										ui.Text(locale.T("swmReviewRunning")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
									})
							} else if h.ReviewState == "rejected" {
								ui.Row().Key(key+"-review-rejected-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Danger.Alpha(0.15))).
									Children(func() {
										ui.Text(locale.T("swmReviewRejected")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
									})
							} else if h.PendingMerge {
								ui.Row().Key(key+"-pending-merge-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Accent.Alpha(0.15))).
									Children(func() {
										ui.Text(locale.T("swmStatusWaitingReview")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
									})
							}

							// 已合并 tag when Merged
							if h.Merged {
								ui.Row().Key(key+"-merged-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Success.Alpha(0.15))).
									Children(func() {
										ui.Text(locale.T("swmReviewMerged")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Success))
									})
							}

							// 已放弃合并 tag when MergeDiscarded
							if h.MergeDiscarded {
								ui.Row().Key(key+"-discarded-tag").
									Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.TextMuted.Alpha(0.15))).
									Children(func() {
										ui.Text(locale.T("swmMergeDiscarded")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
									})
							}
						})

					// preview text in secondary color
					ui.Show(func() bool {
						return swarmBeePreview(latestBee()) != ""
					}, func() {
						ui.Text(func() string {
							return swarmBeePreview(latestBee())
						}).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.MinWidth(0))
					})

					// conflict files line in error color
					if len(h.ConflictFiles) > 0 {
						conflictText := locale.T("swmConflictFilesLine", "files", strings.Join(h.ConflictFiles, ", "))
						ui.Text(conflictText).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MinWidth(0))
					}

					// MergeError in error color
					if h.MergeError != "" {
						ui.Text(locale.T("swmMergeErrorLine", "err", h.MergeError)).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MinWidth(0))
					}
				})
		})

		ui.Row().Key(key+"-actions").
			Style(style.Align(style.Center), style.Gap(Space1)).
			Children(func() {
				// 审查 / 查看改动 / 停止 / 独立窗口 按钮
				if h.PendingMerge || h.ReviewState == "rejected" {
					reviewLabel := locale.T("swmReviewAction")
					Button(ButtonOpts{
						Key:     key + "-review-btn",
						Text:    reviewLabel,
						Label:   reviewLabel,
						Tooltip: locale.T("swmReviewActionTip"),
						Variant: ButtonPrimary,
						Size:    ControlXS,
						OnClick: func() {
							s.openSwarmReview(h.ThreadID)
						},
					})
				} else if (h.Merged || len(h.ConflictFiles) > 0) && (h.Status == "completed" || h.Status == "failed") {
					viewDiffLabel := locale.T("swmViewDiffAction")
					Button(ButtonOpts{
						Key:     key + "-view-diff-btn",
						Text:    viewDiffLabel,
						Label:   viewDiffLabel,
						Tooltip: locale.T("swmViewDiffActionTip"),
						Variant: ButtonSecondary,
						Size:    ControlXS,
						OnClick: func() {
							s.openSwarmReview(h.ThreadID)
						},
					})
				}

				if h.Status == "running" {
					stopLabel := locale.T("swmStopAction")
					stopBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("stop:" + h.ThreadID) }
					Button(ButtonOpts{
						Key:      key + "-stop-btn",
						Text:     stopLabel,
						Label:    stopLabel,
						Tooltip:  locale.T("swmStopActionTip"),
						Variant:  ButtonDanger,
						Size:     ControlXS,
						Disabled: stopBusy,
						Loading:  stopBusy,
						OnClick: func() {
							s.stopSwarmBee(h.ThreadID)
						},
					})
				} else if h.ThreadID != "" {
					IconButton(IconButtonProps{
						Key:     key + "-popout-btn",
						Icon:    IconSquareArrowOutUpRight(),
						Label:   locale.T("swmOpenBeeInNewWindowA11y", "name", h.Name),
						Tooltip: locale.T("swmOpenInNewWindow"),
						Size:    ControlXS,
						Variant: ButtonGhost,
						OnClick: func() {
							openBeeWindow(s, h.ThreadID)
						},
					})
				}
			})
	})
}

// swarmNoticePrefix 与 swarmReportPrefix 必须与 internal/swarm 的 NoticePrefix、ReportPrefix 一致，
// 因为通知与汇报以普通 user 消息下发、没有结构化字段，只能靠前缀识别。
// legacy 前缀是改名或改语言前写入历史会话的版本，识别时需兼容。
const (
	swarmNoticePrefix         = "[Swarm] "
	swarmReportPrefix         = swarmNoticePrefix + "Bee report: "
	legacyCNSwarmNoticePrefix = "[编排] "
	legacyCNSwarmReportPrefix = legacyCNSwarmNoticePrefix + "子代理汇报："
	legacySwarmNoticePrefix   = "[Hydra] "
	legacySwarmReportPrefix   = legacySwarmNoticePrefix + "协作者汇报："
	// swarmReportIDPrefix 与 swarmReportTruncatedPrefix 必须与 internal/swarm 的 ReportIDPrefix、
	// ReportTruncatedPrefix 一致：汇报总结超长被截断时，后端在总结前加 ID 字段、在总结末尾加提示行。
	swarmReportIDPrefix        = "- ID: "
	swarmReportTruncatedPrefix = "(Summary truncated: "
	// 旧版（中文）写法，识别时需兼容。
	legacySwarmReportIDPrefix        = "- ID："
	legacySwarmReportTruncatedPrefix = "（汇报总结已截断："
)

var (
	// swarmNoticePrefixes 列出所有认得的通知前缀，新写法在前。
	swarmNoticePrefixes = []string{swarmNoticePrefix, legacyCNSwarmNoticePrefix, legacySwarmNoticePrefix}
	swarmReportPrefixes = []string{swarmReportPrefix, legacyCNSwarmReportPrefix, legacySwarmReportPrefix}
)

// isSwarmNoticeText 判断文本是否为 mcode 下发的编排通知（含汇报）。
func isSwarmNoticeText(text string) bool {
	for _, p := range swarmNoticePrefixes {
		if strings.HasPrefix(text, strings.TrimSpace(p)) {
			return true
		}
	}
	return false
}

// swarmStripNoticePrefix 去掉正文开头的编排通知前缀，时间线上不显示「[Swarm] 」「[编排] 」「[Hydra] 」这类内部标记。
func swarmStripNoticePrefix(text string) string {
	for _, p := range swarmNoticePrefixes {
		if rest, ok := strings.CutPrefix(text, p); ok {
			return rest
		}
	}
	return text
}

// isSwarmReportMessage 判断某条消息是否为子代理汇报消息。
func isSwarmReportMessage(m Message) bool {
	if m.Role != "user" {
		return false
	}
	text := strings.TrimSpace(m.Text)
	for _, p := range swarmReportPrefixes {
		if strings.HasPrefix(text, p) {
			return true
		}
	}
	return false
}

// swarmReportEntry 记录从汇报文本中解析出的单个 Bee 汇报项。
type swarmReportEntry struct {
	Name          string
	Task          string
	Status        string
	MergeResult   string
	Summary       string
	ChangedFiles  []string
	ConflictFiles []string
	filesRecorded bool

	// 统计行由后端追加在文件列表之后，字段都带 omitempty，整行可能缺失。
	DurationMs    int64
	ToolCalls     int
	LinesAdded    int
	LinesDeleted  int
	statsRecorded bool

	Tier        string
	Model       string
	DirectModel bool
	Violation   string
	Credibility string

	// BeeID 只在汇报总结被截断时随汇报下发，展开卡片时凭它从存档读全文；
	// Truncated 表示 Summary 只是开头一段，截断提示行已从 Summary 里去掉。
	BeeID     string
	Truncated bool
}

// swarmReportParse 是缓存下来的一次汇报解析结果。
type swarmReportParse struct {
	size    int    // 解析时的正文长度
	sum     uint64 // 解析时的正文哈希，和长度一起盖住正文内容
	title   string
	entries []swarmReportEntry
}

// swarmReportParseKey 是汇报解析缓存的键：消息 ID 不足以区分不同会话/不同窗口里同名的消息，
// 正文长度也不足以区分长度相同的两份不同正文，两者必须同时参与。
type swarmReportParseKey struct {
	id  string
	sum uint64
}

// swarmReportTextHash 返回正文的 FNV-1a 64 位哈希，用纯字节循环实现，不为哈希另建分配。
func swarmReportTextHash(text string) uint64 {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	h := uint64(offset64)
	for i := 0; i < len(text); i++ {
		h ^= uint64(text[i])
		h *= prime64
	}
	return h
}

// swarmReportParseCache 按消息 ID + 正文内容哈希缓存汇报解析结果：汇报消息是已经定稿的文字（可达几十 KB），
// 时间线每帧都重新 Split + 逐行扫有真实开销，这里按“消息 ID + 正文长度与哈希”缓存，正文不变就只取结果。
// 只按消息 ID + 长度缓存会让不同会话里 ID、长度相同而正文不同的消息串数据（测试与多窗口会撞上），
// 所以哈希也必须参与。全局锁只在渲染汇报胶囊时短暂持有。
var (
	swarmReportParseMu    sync.Mutex
	swarmReportParseCache = make(map[swarmReportParseKey]swarmReportParse)
)

// swarmReportParseMaxCache 是汇报解析缓存的最大条目数，超过后整表清空重来，避免长期运行时无限增长。
const swarmReportParseMaxCache = 512

// parseSwarmReportCached 按消息 ID + 正文内容缓存 parseSwarmReport 的结果。
// 返回的 entries 切片与缓存共用，调用方只能读。
func parseSwarmReportCached(id, text string) (title string, entries []swarmReportEntry) {
	if id == "" {
		return parseSwarmReport(text)
	}
	size, sum := len(text), swarmReportTextHash(text)
	key := swarmReportParseKey{id: id, sum: sum}
	swarmReportParseMu.Lock()
	if cached, ok := swarmReportParseCache[key]; ok && cached.size == size && cached.sum == sum {
		swarmReportParseMu.Unlock()
		return cached.title, cached.entries
	}
	swarmReportParseMu.Unlock()

	title, entries = parseSwarmReport(text)

	swarmReportParseMu.Lock()
	if len(swarmReportParseCache) >= swarmReportParseMaxCache {
		swarmReportParseCache = make(map[swarmReportParseKey]swarmReportParse)
	}
	swarmReportParseCache[key] = swarmReportParse{size: size, sum: sum, title: title, entries: entries}
	swarmReportParseMu.Unlock()
	return title, entries
}

// parseSwarmReport 解析 Swarm 汇报纯文本，提取标题与每个 Bee 的结构化汇报信息。
func parseSwarmReport(text string) (title string, entries []swarmReportEntry) {
	lines := strings.Split(text, "\n")
	if len(lines) == 0 {
		return "", nil
	}

	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if trimmed != "" {
			title = swarmStripNoticePrefix(trimmed)
			break
		}
	}

	var curEntry *swarmReportEntry
	var inSummary bool
	var summaryLines []string
	var fence byte
	var fenceLength int
	appendSummary := func(line string) {
		summaryLines = append(summaryLines, line)
		trimmed := strings.TrimSpace(line)
		if len(trimmed) < 3 || trimmed[0] != '`' && trimmed[0] != '~' {
			return
		}
		n := 0
		for n < len(trimmed) && trimmed[n] == trimmed[0] {
			n++
		}
		if n < 3 {
			return
		}
		if fence == 0 {
			fence, fenceLength = trimmed[0], n
		} else if trimmed[0] == fence && n >= fenceLength && strings.TrimSpace(trimmed[n:]) == "" {
			fence, fenceLength = 0, 0
		}
	}

	flushEntry := func() {
		if curEntry != nil {
			if len(summaryLines) > 0 {
				summary := strings.TrimSpace(strings.Join(summaryLines, "\n"))
				if summary == "no report content." {
					summary = locale.T("swmReportNoContent")
				}
				curEntry.Summary = summary
			}
			entries = append(entries, *curEntry)
			curEntry = nil
			summaryLines = nil
			inSummary = false
			fence, fenceLength = 0, 0
		}
	}

	for i, rawLine := range lines {
		line := strings.TrimRight(rawLine, "\r")
		trimmed := strings.TrimSpace(line)
		nextIsMeta := false
		if i+1 < len(lines) {
			nxt := strings.TrimSpace(lines[i+1])
			for _, labels := range [][]string{swarmFieldTier, swarmFieldViolation, swarmFieldCredibility, swarmFieldMerge, swarmFieldChangedFiles} {
				if _, nextIsMeta = cutSwarmField(nxt, labels); nextIsMeta {
					break
				}
			}
		}
		// 新汇报附带文件元数据，可在上一个 bee 的代码块被截断时恢复分段。
		hasFileSnapshot := false
		for k := i + 1; k < len(lines) && k <= i+5; k++ {
			if _, ok := cutSwarmField(strings.TrimSpace(lines[k]), swarmFieldChangedFiles); ok {
				hasFileSnapshot = true
				break
			}
		}
		if (fence == 0 || hasFileSnapshot) && strings.HasPrefix(trimmed, "## ") && nextIsMeta {
			name, task, status, ok := parseSwarmEntryHeading(strings.TrimSpace(strings.TrimPrefix(trimmed, "## ")))
			if ok {
				flushEntry()
				curEntry = &swarmReportEntry{
					Name:   strings.TrimSpace(name),
					Task:   task,
					Status: status,
				}
				continue
			}
		}

		if curEntry == nil {
			continue
		}

		if inSummary {
			// 截断提示行只出现在带 ID 字段的条目里，界面不显示这一行。
			if curEntry.BeeID != "" && hasAnyPrefix(trimmed, swarmReportTruncatedPrefix, legacySwarmReportTruncatedPrefix) {
				curEntry.Truncated = true
				continue
			}
			appendSummary(line)
			continue
		}

		if id, ok := cutSwarmField(trimmed, swarmFieldID); ok {
			curEntry.BeeID = strings.TrimSpace(id)
			continue
		}

		if tierRest, ok := cutSwarmField(trimmed, swarmFieldTier); ok {
			for _, marker := range []string{"· user-chosen model", "user-chosen model", "· 用户指定模型", "用户指定模型"} {
				if strings.Contains(tierRest, marker) {
					curEntry.DirectModel = true
					tierRest = strings.ReplaceAll(tierRest, marker, "")
				}
			}
			if idx, n := indexAnySwarm(tierRest, "model:", "模型：", "模型:"); idx != -1 {
				curEntry.Model = strings.Trim(strings.TrimSpace(tierRest[idx+n:]), " ·")
				curEntry.Tier = strings.Trim(strings.TrimSpace(tierRest[:idx]), " ·")
			} else {
				curEntry.Tier = strings.Trim(strings.TrimSpace(tierRest), " ·")
			}
			inSummary = false
			continue
		}

		if v, ok := cutSwarmField(trimmed, swarmFieldViolation); ok {
			curEntry.Violation = strings.TrimSpace(v)
			inSummary = false
			continue
		}

		if cred, ok := cutSwarmField(trimmed, swarmFieldCredibility); ok {
			curEntry.Credibility = strings.TrimSpace(cred)
			inSummary = false
			continue
		}

		if res, ok := cutSwarmField(trimmed, swarmFieldMerge); ok {
			curEntry.MergeResult = strings.TrimSpace(res)
			inSummary = false
			continue
		}

		if sumLine, ok := cutSwarmField(trimmed, swarmFieldSummary); ok {
			appendSummary(sumLine)
			inSummary = true
			continue
		}

		if files, ok := cutSwarmField(trimmed, swarmFieldChangedFiles); ok {
			curEntry.filesRecorded = json.Unmarshal([]byte(files), &curEntry.ChangedFiles) == nil
		}
		if files, ok := cutSwarmField(trimmed, swarmFieldConflictFiles); ok {
			_ = json.Unmarshal([]byte(files), &curEntry.ConflictFiles)
		}
		if stats, ok := cutSwarmField(trimmed, swarmFieldStats); ok {
			var parsed struct {
				DurationMs   int64 `json:"durationMs"`
				ToolCalls    int   `json:"toolCalls"`
				LinesAdded   int   `json:"linesAdded"`
				LinesDeleted int   `json:"linesDeleted"`
			}
			if json.Unmarshal([]byte(stats), &parsed) == nil {
				curEntry.DurationMs = parsed.DurationMs
				curEntry.ToolCalls = parsed.ToolCalls
				curEntry.LinesAdded = parsed.LinesAdded
				curEntry.LinesDeleted = parsed.LinesDeleted
				curEntry.statsRecorded = true
			}
		}
	}
	flushEntry()
	return title, entries
}

// 汇报条目里的字段名：第一项是现在生成的英文写法，其余是历史汇报里的中文写法。
var (
	swarmFieldTier          = []string{"Tier", "档位"}
	swarmFieldViolation     = []string{"Out-of-scope writes", "越权写入"}
	swarmFieldCredibility   = []string{"Credibility", "可信度"}
	swarmFieldMerge         = []string{"Merge", "合并结果"}
	swarmFieldChangedFiles  = []string{"Changed files", "改动文件"}
	swarmFieldConflictFiles = []string{"Conflict files", "冲突文件"}
	swarmFieldStats         = []string{"Stats", "统计"}
	swarmFieldSummary       = []string{"Summary", "汇报总结"}
	swarmFieldID            = []string{"ID"}
)

// cutSwarmField 判断一行是否为「- <字段名>: 值」（冒号可为半角或全角），是则返回冒号后的值。
func cutSwarmField(line string, labels []string) (string, bool) {
	rest, ok := strings.CutPrefix(line, "- ")
	if !ok {
		return "", false
	}
	for _, label := range labels {
		v, ok := strings.CutPrefix(rest, label)
		if !ok {
			continue
		}
		if v, ok := strings.CutPrefix(v, ":"); ok {
			return v, true
		}
		if v, ok := strings.CutPrefix(v, "："); ok {
			return v, true
		}
	}
	return "", false
}

// indexAnySwarm 返回 s 里最先出现的 seps 之一的位置与长度，没有时返回 -1。
func indexAnySwarm(s string, seps ...string) (idx, n int) {
	idx = -1
	for _, sep := range seps {
		if i := strings.Index(s, sep); i != -1 && (idx == -1 || i < idx) {
			idx, n = i, len(sep)
		}
	}
	return idx, n
}

func hasAnyPrefix(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// swarmStatusAliases 把汇报标题里的状态词（英文新写法与中文旧写法）归一为界面内部统一使用的状态词。
var swarmStatusAliases = map[string]string{
	"completed": "已完成", "failed": "失败", "stopped": "已停止", "running": "运行中",
	"已完成": "已完成", "失败": "失败", "已停止": "已停止", "运行中": "运行中",
}

// parseSwarmEntryHeading 解析「Name: task (status)」或旧的「Name：task (状态)」标题，status 归一为中文状态词。
func parseSwarmEntryHeading(content string) (name, task, status string, ok bool) {
	// 任务文字可能含全角冒号，名字后的第一个冒号才是分隔符。
	idx, n := indexAnySwarm(content, ":", "：")
	if idx == -1 {
		return "", "", "", false
	}
	name, rest := strings.TrimSpace(content[:idx]), strings.TrimSpace(content[idx+n:])
	open := strings.LastIndexAny(rest, "(（")
	if open == -1 || !(strings.HasSuffix(rest, ")") || strings.HasSuffix(rest, "）")) {
		return "", "", "", false
	}
	inner := strings.TrimSuffix(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(rest[open:], "("), "（"), ")"), "）")
	status, known := swarmStatusAliases[strings.TrimSpace(inner)]
	if name == "" || !known {
		return "", "", "", false
	}
	return name, strings.TrimSpace(rest[:open]), status, true
}

// swarmMergeStateKeys 把汇报「合并结果」里已知的取值（英文新写法与中文旧写法）对应到语言包键；其余文字（合并错误等）原样显示。
var swarmMergeStateKeys = map[string]string{
	"abandoned": "swmMergeStateAbandoned", "已放弃合并": "swmMergeStateAbandoned",
	"failed": "swmMergeStateFailed", "失败": "swmMergeStateFailed",
	"review rejected": "swmMergeStateReviewRejected", "审查未通过": "swmMergeStateReviewRejected",
	"pending review": "swmMergeStatePendingReview", "待审查": "swmMergeStatePendingReview",
	"conflicts": "swmMergeStateConflicts", "有冲突": "swmMergeStateConflicts",
	"merged (review passed)": "swmMergeStateMergedReviewed", "已合入（审查通过）": "swmMergeStateMergedReviewed",
	"merged": "swmMergeStateMerged", "已合入": "swmMergeStateMerged",
	"not merged": "swmMergeStateNotMerged", "未合并": "swmMergeStateNotMerged",
}

// swarmMergeResultText 按当前界面语言显示汇报里的合并结果。
func swarmMergeResultText(raw string) string {
	if key, ok := swarmMergeStateKeys[raw]; ok {
		return locale.T(key)
	}
	return raw
}

// 可信度摘要的两种写法：后端现在生成英文，历史汇报里是中文。
var (
	swarmCredibilityRe   = regexp.MustCompile(`^cited (\d+)/(\d+) verified(?:, unverifiable: (.+?))?(?:, (read record unavailable|reads consistent)|, cited without reading: (.+))?$`)
	swarmCredibilityReCN = regexp.MustCompile(`^引用 (\d+)/(\d+) 核实(?:，不可核实：(.+?))?(?:，(读取记录不可用|读取一致)|，未读却引用：(.+))?$`)
)

// swarmCredibilityText 按当前界面语言还原可信度摘要；认不出的文字原样返回。
func swarmCredibilityText(summary string) string {
	m := swarmCredibilityRe.FindStringSubmatch(summary)
	if m == nil {
		m = swarmCredibilityReCN.FindStringSubmatch(summary)
	}
	if m == nil {
		return summary
	}
	parts := []string{locale.T("swmCredCited", "verified", m[1], "cited", m[2])}
	if m[3] != "" {
		parts = append(parts, locale.T("swmCredUnverified", "list", m[3]))
	}
	switch m[4] {
	case "read record unavailable", "读取记录不可用":
		parts = append(parts, locale.T("swmCredReadUnavailable"))
	case "reads consistent", "读取一致":
		parts = append(parts, locale.T("swmCredReadConsistent"))
	}
	if m[5] != "" {
		parts = append(parts, locale.T("swmCredNotRead", "list", m[5]))
	}
	return strings.Join(parts, locale.T("swmCredSep"))
}

// swarmCredibilityWarns 判断可信度摘要里是否有不可核实或未读却引用的项。
func swarmCredibilityWarns(summary string) bool {
	for _, k := range []string{"unverifiable", "cited without reading", "不可核实", "未读却引用"} {
		if strings.Contains(summary, k) {
			return true
		}
	}
	return false
}

func swarmReportEntryStatusLabel(status string) string {
	switch status {
	case "已完成":
		return locale.T("swmAutoCompleted")
	case "失败":
		return locale.T("swmAutoRunStatusFailed")
	case "已停止":
		return locale.T("swmStatusStopped")
	case "运行中":
		return locale.T("swmFilterRunning")
	default:
		return status
	}
}

// swarmReportStatusSummary 按状态计数生成如 "2 已完成 · 1 失败" 的汇总文本。
// 顺序依次为已完成、失败、已停止、运行中，计数为 0 的跳过。
func swarmReportStatusSummary(entries []swarmReportEntry) string {
	counts := make(map[string]int)
	for _, e := range entries {
		counts[e.Status]++
	}

	order := []string{"已完成", "失败", "已停止", "运行中"}
	var parts []string
	for _, status := range order {
		if c := counts[status]; c > 0 {
			parts = append(parts, locale.T("swmReportStatusItem", "count", c, "status", swarmReportEntryStatusLabel(status)))
		}
	}
	return strings.Join(parts, " · ")
}

// swarmReportCaptionParts 汇总表头状态说明需要的数字：耗时、工具数、文件数与增删行数。
// 汇报里的统计行优先，缺失时退回内存中的 bee 信息；增删行数只在统计行里有。
func swarmReportCaptionParts(e swarmReportEntry, h *SwarmBee) (duration string, tools, files, added, deleted int) {
	switch {
	case e.statsRecorded && e.DurationMs > 0:
		end := time.Unix(0, 0)
		duration = formatSwarmDuration(end.Add(-time.Duration(e.DurationMs)*time.Millisecond), &end)
	case h != nil && h.FinishedAt != nil && !h.StartedAt.IsZero():
		duration = formatSwarmDuration(h.StartedAt, h.FinishedAt)
	}

	if e.statsRecorded {
		tools = e.ToolCalls
	} else if h != nil {
		tools = h.ToolCalls
	}

	if e.filesRecorded {
		files = len(e.ChangedFiles)
	} else if h != nil {
		files = len(h.ChangedFiles)
	}

	added = e.LinesAdded
	deleted = e.LinesDeleted
	return duration, tools, files, added, deleted
}

// swarmAvatarColors 是名册头像按名字哈希取用的固定八色，依次为蓝、绿、紫、琥珀、珊瑚红、青、粉、靛蓝；
// 取自 identityPalette 的人设色，与浮卡外发光、名字同一套色，同一名字颜色恒定。
var swarmAvatarColors = []style.Color{
	ThemeIdentity("aria"),
	ThemeIdentity("cora"),
	ThemeIdentity("dean"),
	ThemeIdentity("eva"),
	ThemeIdentity("bram"),
	ThemeIdentity("finn"),
	ThemeIdentity("gwen"),
	ThemeIdentity("hugo"),
}

// swarmAvatarColor 根据名字哈希返回一组固定的主题色，保证同一名字的颜色稳定。
func swarmAvatarColor(name string) style.Color {
	if len(swarmAvatarColors) == 0 {
		return ThemeIdentity("aria")
	}
	var h uint32
	for _, b := range []byte(name) {
		h = h*31 + uint32(b)
	}
	return swarmAvatarColors[int(h)%len(swarmAvatarColors)]
}

// renderSwarmAvatarStack 渲染重叠头像组，每个 entry 一个直径约 22 的圆形，圆内显示名字首字符（按 rune 取）。
// 最多显示 4 个，超出部分用一个 +N 圆表示；后续头像以负外边距重叠 4px。
func renderSwarmAvatarStack(keyPrefix string, entries []swarmReportEntry) {
	const maxAvatars = 4
	total := len(entries)
	showCount := total
	hasMore := false
	moreCount := 0
	if total > maxAvatars {
		showCount = maxAvatars
		hasMore = true
		moreCount = total - maxAvatars
	}

	ui.Row().Key(keyPrefix + "-avatars").
		Style(style.Align(style.Center)).
		Children(func() {
			for i := 0; i < showCount; i++ {
				entry := entries[i]
				avatarKey := fmt.Sprintf("%s-avatar-%d", keyPrefix, i)
				margin := float32(0)
				if i > 0 {
					margin = -4
				}
				Avatar(AvatarProps{
					Key: avatarKey, Name: entry.Name, Size: 22, FontSize: TypeCaption,
					Foreground: style.Palette.AccentText, Background: findSwarmPersona(entry.Name).Color, Border: style.Palette.Surface,
					Gradient: true,
				}).Style(style.Margin(0, 0, 0, margin))
			}
			if hasMore {
				moreKey := fmt.Sprintf("%s-avatar-more", keyPrefix)
				Avatar(AvatarProps{
					Key: moreKey, Text: fmt.Sprintf("+%d", moreCount), Size: 22, FontSize: TypeCaption,
					Foreground: style.Palette.TextMuted, Background: style.Palette.TextMuted.Alpha(0.18), Border: style.Palette.Surface,
				}).Style(style.Margin(0, 0, 0, -4))
			}
		})
}

// shouldKeepSwarmReportOpen 决定点击汇报按钮后浮窗的下一状态。
// 浮窗打开时点按钮，PopoverBase 已先把状态置为 false 并把这次按下传给按钮；
// 此时按钮的 Clicked 不能再把它打开，否则会抵消关闭（表现为点浮窗外部也关不掉）。
// opened 是本帧按钮读取到的状态，dismissed 表示浮窗刚被 PopoverBase 关闭。
func shouldKeepSwarmReportOpen(opened, dismissed bool) bool {
	return !opened && !dismissed
}

// renderSwarmReportCapsule 渲染汇报行中的一枚胶囊及其详情浮窗。
// key 同时用作控件 key 后缀与 reportOpen/reportDismissed 的 map 键，
// view 描述胶囊内容，body 在浮窗打开时渲染浮窗里的内容。
func renderSwarmReportCapsule(s *chatState, hp *swarmPanelState, key string, view swarmCapsuleView, body func(closePopover func())) {
	swarmPanelMu.Lock()
	opened := false
	if hp != nil {
		if hp.reportOpen == nil {
			hp.reportOpen = make(map[string]bool)
		}
		if hp.reportDismissed == nil {
			hp.reportDismissed = make(map[string]bool)
		}
		opened = hp.reportOpen[key]
	}
	swarmPanelMu.Unlock()

	openSig := ui.NewSignal(opened)
	if hp != nil {
		ui.Watch(openSig.Get, func(on, _ bool) {
			swarmPanelMu.Lock()
			if hp.reportOpen == nil {
				hp.reportOpen = make(map[string]bool)
			}
			hp.reportOpen[key] = on
			swarmPanelMu.Unlock()
			if on && s != nil {
				s.ensureSwarm()
			}
		})
	}

	// 胶囊外观由 renderSwarmCapsuleButton 统一负责，与运行中的子线程胶囊完全一致。
	renderSwarmCapsuleButton(s, key, view, openSig, func() {
		if hp != nil {
			swarmPanelMu.Lock()
			if hp.reportOpen != nil {
				hp.reportOpen[key] = false
			}
			if hp.reportDismissed == nil {
				hp.reportDismissed = make(map[string]bool)
			}
			hp.reportDismissed[key] = true
			swarmPanelMu.Unlock()
		}
	}, func() {
		if body != nil {
			body(func() { openSig.Set(false) })
		}
	})
}

// swarmReportStatusColor 返回汇报条目状态点的颜色，与详情卡片里的状态色保持一致。
func swarmReportStatusColor(status string) style.Color {
	switch status {
	case "已完成":
		return style.Palette.Success
	case "失败":
		return style.Palette.Danger
	case "已停止":
		return style.Palette.Warning
	default:
		return style.Palette.TextMuted
	}
}

// swarmReportPillText 生成汇报胶囊的文字：优先任务标题，无任务标题时退回名字加状态后缀。
func swarmReportPillText(e swarmReportEntry) string {
	if task := swarmBeeTaskTitle(e.Task); task != "" {
		return task
	}
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = locale.T("swmBee")
	}
	switch e.Status {
	case "失败":
		return locale.T("swmReportPillFailed", "name", name)
	case "已停止":
		return locale.T("swmReportPillStopped", "name", name)
	default:
		return locale.T("swmReportPillCompleted", "name", name)
	}
}

func swarmReportCapsuleStatusMark(status string) string {
	switch status {
	case "失败":
		return swarmStatusErrored
	case "已停止":
		return "stopped"
	case "运行中":
		return ""
	default:
		return swarmStatusCompleted
	}
}

func swarmReportCapsuleTooltip(e swarmReportEntry) string {
	name := strings.TrimSpace(e.Name)
	if name == "" {
		name = locale.T("swmBee")
	}
	var statusLabel string
	var isCompleted bool
	switch e.Status {
	case "失败":
		statusLabel = locale.T("swmAutoRunStatusFailed")
	case "已停止":
		statusLabel = locale.T("swmStatusIdle")
	case "运行中":
		statusLabel = locale.T("swmFilterRunning")
	default:
		statusLabel = locale.T("swmAutoCompleted")
		isCompleted = true
	}
	return buildSwarmCapsuleTooltip(e.Task, name, statusLabel, e.Summary, isCompleted)
}

// renderSwarmReportAvatar 渲染汇报里的单人头像：直径 size 的圆形，圆内是名字首字符。
func renderSwarmReportAvatar(key, name string, size, fontSize float32) {
	Avatar(AvatarProps{
		Key: key, Name: name, Size: size, FontSize: fontSize,
		Foreground: ThemeOnAccent(), Background: findSwarmPersona(name).Color,
		Gradient: true,
	})
}

// renderSwarmReportCopyButton 渲染表头右侧的汇总复制按钮：只显示图标，复制后短暂换成对勾。
func renderSwarmReportCopyButton(s *chatState, key, text string) {
	copyKey := key + "-copy"
	copied, onCopy := swarmReportCopyFeedback(s, copyKey)
	copyReport := locale.T("swmCopyReport")
	CopyButton(CopyButtonProps{
		Key: copyKey, Label: copyReport, Tooltip: copyReport, Mode: CopyIcon, Copied: copied,
		Value: func() string { return text }, OnCopy: onCopy,
	})
}

func swarmReportCopyFeedback(s *chatState, key string) (copied func() bool, onCopy func()) {
	c := ui.Current()
	feedback := ui.NewSignal(false)
	var cancel func()
	stop := func() {
		if cancel != nil {
			cancel()
		}
	}
	ui.OnCleanup(stop)
	return feedback.Get, func() {
		markCopyFeedback(s, key)
		stop()
		feedback.Set(true)
		cancel = c.After(copyFeedbackDuration, func() { feedback.Set(false) })
	}
}

// renderSwarmReportCopyTextButton 渲染报告浮层底栏的文字复制按钮：显示「复制汇报」，复制后短暂变为对勾反馈。
func renderSwarmReportCopyTextButton(s *chatState, key, text string) {
	c := ui.Current()
	copyKey := key + "-copy"
	copied, onCopy := swarmReportCopyFeedback(s, copyKey)
	copyReport := locale.T("swmCopyReport")
	ui.Dynamic(func() {
		icon := IconCopy()
		btnText := copyReport
		if copied() {
			icon = IconCheck()
			btnText = locale.T("commonCopied")
		}
		Button(ButtonOpts{
			Key:     copyKey,
			Icon:    icon,
			Text:    btnText,
			Label:   copyReport,
			Tooltip: copyReport,
			Variant: ButtonGhost,
			Size:    ControlSM,
			OnClick: func() {
				c.WriteClipboard(text)
				onCopy()
			},
		})
	})
}

// renderSwarmReportRow 渲染时间线中的 Swarm 汇报行：相邻的汇报消息合并成一行，
// 每个 bee 一枚胶囊，胶囊横向流式排列、放不下时自动换行；点开各自弹出详情卡片。
func renderSwarmReportRow(s *chatState, msgs ...Message) ui.Element {
	if len(msgs) == 0 {
		return ui.Element{}
	}
	hp := getSwarmPanelState(s)
	if swarmReportMergedIntoLeadCapsule(s, hp) {
		// 总管会话里这些汇报都已经有原地更新的胶囊：整行都无需显示时直接不渲染，不再多一条汇报行。
		merged := true
		for _, m := range msgs {
			if !swarmReportMessageMerged(hp, m) {
				merged = false
				break
			}
		}
		if merged {
			return ui.Element{}
		}
	}
	return renderSwarmCapsuleFlow("msg-swarm-report-"+msgs[0].ID, func() {
		for _, m := range msgs {
			renderSwarmReportMessageCapsules(s, hp, m)
		}
	})
}

// swarmReportMergedIntoLeadCapsule 判断汇报是否已由时间线上的子线程胶囊展示：总管主会话作为 Lead 时，
// 它派出的子代理在时间线上已有一枚从「运行中」原地变成「已完成」的胶囊，点开就是汇报，
// 同一份汇报不再另起一行；普通会话保持原有的汇报行。
func swarmReportMergedIntoLeadCapsule(s *chatState, hp *swarmPanelState) bool {
	if s == nil || hp == nil {
		return false
	}
	stewardID := s.stewardThreadID()
	if stewardID == "" {
		return false
	}
	// stewardThreadID 内部不加锁，先取到再进临界区，避免与渲染路径互相等待。
	swarmPanelMu.Lock()
	lead, isBee := hp.state.LeadThreadID, hp.state.IsBee
	swarmPanelMu.Unlock()
	return !isBee && lead == stewardID
}

// swarmCapsuleHasBee 判断时间线胶囊行是否已经在展示同名子代理：一个 Lead 内的子代理名字唯一，
// 按名字即可判定这份汇报是否已有对应的胶囊。
func swarmCapsuleHasBee(hp *swarmPanelState, name string) bool {
	name = strings.TrimSpace(name)
	if hp == nil || name == "" {
		return false
	}
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	for _, h := range hp.state.Bees {
		if strings.TrimSpace(h.Name) == name {
			return true
		}
	}
	return false
}

// swarmReportMessageMerged 判断一条汇报消息里的每个条目是否都已由胶囊行展示。
func swarmReportMessageMerged(hp *swarmPanelState, m Message) bool {
	_, entries := parseSwarmReportCached(m.ID, m.Text)
	if len(entries) == 0 {
		return false
	}
	for _, e := range entries {
		if !swarmCapsuleHasBee(hp, e.Name) {
			return false
		}
	}
	return true
}

// renderSwarmReportMessageCapsules 渲染一条汇报消息里的所有胶囊：每个 bee 一枚胶囊，
// 解析不出条目时整条消息渲染成一枚兜底胶囊。
func renderSwarmReportMessageCapsules(s *chatState, hp *swarmPanelState, m Message) {
	// 汇报正文不再每帧解析：按消息 ID + 长度缓存。
	title, entries := parseSwarmReportCached(m.ID, m.Text)
	if len(entries) == 0 {
		label := title
		if label == "" {
			label = locale.T("swmBeeReportTitle")
		}
		renderSwarmReportCapsule(s, hp, m.ID, swarmCapsuleView{
			Label:       locale.T("swmBeeReportDetailA11y"),
			Name:        label,
			Text:        label,
			StatusColor: style.Palette.TextMuted,
		}, func(_ func()) {
			ui.Column().Key("swarm-report-fallback-"+m.ID).
				Style(style.Width(style.Fill), style.Padding(Space4, Space5)).
				Children(func() {
					ui.Text(swarmStripNoticePrefix(m.Text)).Selectable().Style(style.TextColor(style.Palette.Text))
				})
		})
		return
	}
	merged := swarmReportMergedIntoLeadCapsule(s, hp)
	for idx, e := range entries {
		// 总管会话里已有同名胶囊在展示这条汇报时跳过，避免同一份汇报出现两枚胶囊。
		if merged && swarmCapsuleHasBee(hp, e.Name) {
			continue
		}
		key := fmt.Sprintf("%s#%d", m.ID, idx)
		entryIdx, entry := idx, e
		// 档位文本与详情卡片保持一致：条目自带档位优先，缺失时用匹配到的 bee 的档位回退。
		tier := entry.Tier
		if tier == "" {
			if bee := matchSwarmReportBee(s, hp, entry); bee != nil {
				tier = bee.Tier
			}
		}
		chipColor, chipName, chipReadOnly := resolveSwarmReportTier(s, tier)
		renderSwarmReportCapsule(s, hp, key, swarmCapsuleView{
			Label:        locale.T("swmBeeReportDetailA11y"),
			Tooltip:      swarmReportCapsuleTooltip(entry),
			Name:         entry.Name,
			Text:         swarmReportPillText(entry),
			StatusMark:   swarmReportCapsuleStatusMark(entry.Status),
			StatusColor:  swarmReportStatusColor(entry.Status),
			Tint:         swarmCapsuleTint(entry.Status),
			TierName:     chipName,
			TierColor:    chipColor,
			TierReadOnly: chipReadOnly,
		}, func(closePopover func()) {
			renderSwarmReportEntryCardWithClose(s, hp, m.ID, entryIdx, entry, closePopover)
		})
	}
}

// resolveSwarmReportTier 解析汇报中记录的档位文本，返回对应的视觉颜色、展示名与只读标记。
// 若匹配配置中（或默认内置）档位的 Name 或 ID，返回档位视觉强调色；否则返回次要文本色。
func resolveSwarmReportTier(s *chatState, tierStr string) (chipColor style.Color, displayName string, isReadOnly bool) {
	trimmed := strings.TrimSpace(tierStr)
	if trimmed == "" {
		return style.Palette.TextMuted, "", false
	}
	var tiers []config.SwarmTier
	if st := getChatSettings(s); st != nil && len(st.cfg.Orchestration.Tiers) > 0 {
		tiers = st.cfg.Orchestration.Tiers
	} else {
		tiers = config.DefaultSwarmTiers()
	}
	for _, t := range tiers {
		if strings.EqualFold(strings.TrimSpace(t.ID), trimmed) || (t.Name != "" && strings.TrimSpace(t.Name) == trimmed) {
			disp := t.Name
			if disp == "" {
				disp = t.ID
			}
			return swarmTierColor(t.ID), disp, t.ReadOnly
		}
	}
	return style.Palette.TextMuted, trimmed, false
}

// matchSwarmReportBee 为一条汇报条目找出归属的 bee，用作档位/模型/文件/ThreadID 的回退来源。
// 旧汇报没有文件快照，必须核对会话与完整任务内容，不能仅凭可复用的名字匹配；
// 有文件快照的条目若未在 SwarmState.Bees 命中，也会按 - ID： 或 s.threads 回查真实 ThreadID。
func matchSwarmReportBee(s *chatState, hp *swarmPanelState, e swarmReportEntry) *SwarmBee {
	var selected string
	if s != nil {
		s.mu.Lock()
		selected = s.selectedThreadID
		s.mu.Unlock()
	}
	leadID := strings.TrimSpace(selected)

	var matched *SwarmBee
	if hp != nil {
		swarmPanelMu.Lock()
		if hp.loadedFor == selected {
			if lid := strings.TrimSpace(hp.state.LeadThreadID); lid != "" {
				leadID = lid
			}
			beeID := strings.TrimSpace(e.BeeID)
			for i := range hp.state.Bees {
				h := hp.state.Bees[i]
				if beeID != "" && strings.TrimSpace(h.ThreadID) == beeID {
					cp := h
					matched = &cp
					break
				}
				if h.Name == e.Name && h.Task == e.Task &&
					swarmReportStatusText(h.Status) == e.Status && strings.TrimSpace(h.Summary) == e.Summary {
					cp := h
					matched = &cp
					break
				}
			}
			if matched == nil && e.filesRecorded {
				for i := range hp.state.Bees {
					h := hp.state.Bees[i]
					if h.Name == e.Name && h.Task == e.Task && swarmReportStatusText(h.Status) == e.Status {
						cp := h
						matched = &cp
						break
					}
				}
			}
		}
		swarmPanelMu.Unlock()
	}

	beeThreadID := ""
	if matched != nil {
		beeThreadID = strings.TrimSpace(matched.ThreadID)
	}
	if beeThreadID == "" {
		beeThreadID = strings.TrimSpace(e.BeeID)
	}
	if beeThreadID == "" && s != nil && leadID != "" {
		if name := strings.TrimSpace(e.Name); name != "" {
			s.mu.Lock()
			var best *Thread
			for i := range s.threads {
				th := &s.threads[i]
				if th.ID == "" || th.ParentThreadID != leadID {
					continue
				}
				if extractBeeName(th.Title) != name {
					continue
				}
				if best == nil || th.UpdatedAt.After(best.UpdatedAt) {
					best = th
				}
			}
			if best != nil {
				beeThreadID = strings.TrimSpace(best.ID)
			}
			s.mu.Unlock()
		}
	}

	if matched != nil {
		if e.filesRecorded {
			matched.ChangedFiles = e.ChangedFiles
			matched.ConflictFiles = e.ConflictFiles
		}
		if strings.TrimSpace(matched.ThreadID) == "" && beeThreadID != "" {
			matched.ThreadID = beeThreadID
		}
		return matched
	}
	if e.filesRecorded || beeThreadID != "" {
		return &SwarmBee{
			ThreadID:      beeThreadID,
			Name:          e.Name,
			ChangedFiles:  e.ChangedFiles,
			ConflictFiles: e.ConflictFiles,
		}
	}
	return nil
}

const (
	swarmReportPopoverAvatarSize   = ControlMD
	swarmReportPopoverHeaderIndent = swarmReportPopoverAvatarSize + Space3
)

type swarmReportPopoverHeaderProps struct {
	KeyPrefix    string
	Name         string
	Avatar       func()
	TierColor    style.Color
	TierName     string
	TierReadOnly bool
	Status       string
	StatusColor  style.Color
	Duration     string
	DurationFunc func() string
	ToolCalls    int
	FileCount    int
	LinesAdded   int
	LinesDeleted int
	Model        string
	DirectModel  bool
	Violation    string
}

// renderSwarmReportPopoverHeader 渲染统一的报告浮层顶栏：全宽信息、不放操作按钮，
// 统计项自动换行不截断，模型名超长时允许单独截断。
func renderSwarmReportPopoverHeader(p swarmReportPopoverHeaderProps) {
	ui.Column().Key(p.KeyPrefix+"-header").
		Style(style.Width(style.Fill), style.Padding(Space4, Space5, Space3, Space5), style.Gap(Space2)).
		Children(func() {
			ui.Row().Key(p.KeyPrefix+"-title").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3), style.MinWidth(0)).
				Children(func() {
					if p.Avatar != nil {
						p.Avatar()
					}
					ui.Row().Key(p.KeyPrefix+"-identity").
						Style(style.Grow(1), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							ui.Text(p.Name).
								Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))

							if p.TierName != "" {
								ui.Box().Key(p.KeyPrefix + "-tier-wrap").Style(style.NoShrink(true)).Children(func() {
									renderSwarmTierChipColored(p.KeyPrefix+"-tier-chip", p.TierName, p.TierColor, p.TierReadOnly)
								})
							}
						})
				})

			if p.Status != "" || p.Duration != "" || p.DurationFunc != nil || p.ToolCalls > 0 || p.FileCount > 0 || p.LinesAdded+p.LinesDeleted > 0 {
				ui.Row().Key(p.KeyPrefix+"-caption").
					Style(style.Width(style.Fill), style.Padding(0, 0, 0, swarmReportPopoverHeaderIndent), style.Wrap(true), style.Align(style.Center), style.GapY(Space1)).
					Children(func() {
						captionText := func(text string, color style.Color) {
							ui.Text(text).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
						}
						hasPrev := false
						renderSeg := func(segKey string, fn func()) {
							ui.Row().Key(p.KeyPrefix+"-cap-"+segKey).
								Style(style.Align(style.Center), style.NoShrink(true)).
								Children(func() {
									if hasPrev {
										captionText(" · ", style.Palette.TextMuted)
									}
									fn()
								})
							hasPrev = true
						}
						if p.Status != "" {
							renderSeg("status", func() {
								ui.Text(p.Status).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(p.StatusColor), style.SingleLine(true), style.NoShrink(true))
							})
						}
						if p.DurationFunc != nil {
							renderSeg("dur", func() {
								ui.Text(p.DurationFunc).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
							})
						} else if p.Duration != "" {
							renderSeg("dur", func() {
								captionText(p.Duration, style.Palette.TextMuted)
							})
						}
						if p.ToolCalls > 0 {
							renderSeg("tools", func() {
								captionText(locale.T("swmReportToolCalls", "count", p.ToolCalls), style.Palette.TextMuted)
							})
						}
						if p.FileCount > 0 {
							renderSeg("files", func() {
								captionText(locale.T("swmReportFiles", "count", p.FileCount), style.Palette.TextMuted)
							})
						}
						if p.LinesAdded+p.LinesDeleted > 0 {
							renderSeg("diff", func() {
								captionText(fmt.Sprintf("+%d", p.LinesAdded), style.Palette.Success)
								captionText(" ", style.Palette.TextMuted)
								captionText(fmt.Sprintf("−%d", p.LinesDeleted), style.Palette.Danger)
							})
						}
					})
			}

			if p.Model != "" || p.DirectModel || p.Violation != "" {
				ui.Row().Key(p.KeyPrefix+"-meta").
					Style(style.Width(style.Fill), style.Padding(0, 0, 0, swarmReportPopoverHeaderIndent), style.Align(style.Center), style.Gap(Space2), style.MinWidth(0)).
					Children(func() {
						if p.Model != "" {
							ui.Text(p.Model).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
						}
						if p.DirectModel {
							ui.Row().Key(p.KeyPrefix+"-direct-model-tag").
								Style(style.BorderWidth(1), style.BorderColor(style.Palette.Accent.Alpha(0.5)), style.Radius(RadiusXS), style.Padding(Space0, Space1), style.NoShrink(true)).
								Tooltip(locale.T("swmDirectModelTip")).
								Children(func() {
									ui.Text(locale.T("swmDirectModelTag")).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent), style.SingleLine(true), style.NoShrink(true))
								})
						}
						if p.Violation != "" {
							ui.Row().Key(p.KeyPrefix+"-violation-tag").
								Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Danger.Alpha(0.15)), style.NoShrink(true)).
								Tooltip(p.Violation).
								Children(func() {
									ui.Text(locale.T("swmReadOnlyViolationTag")).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.NoShrink(true))
								})
						}
					})
			}
		})

	ui.Row().Key(p.KeyPrefix+"-divider").
		Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border))
}

// renderSwarmReportTaskQuote 用浅色左边框引用条渲染任务描述（不带「任务目标: 」前缀）。
func renderSwarmReportTaskQuote(key, task string) {
	task = strings.TrimSpace(task)
	if task == "" {
		return
	}
	ui.Column().Key(key).
		Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.35)), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, 0, 2)).
		Children(func() {
			ui.Text(task).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
		})
}

func swarmReportPopoverScrollMaxHeight(winH float32) float32 {
	if winH <= 0 {
		return 1
	}
	byRatio := max(1, (winH-Space8)*3/4)
	byFooter := max(1, winH-Space8-(ControlSM+Space2*2+Hairline+Space2))
	return min(byRatio, byFooter)
}

// renderSwarmReportPopoverLayout 渲染三层统一浮层结构：
// (a) 顶栏与正文共用的滚动区；(b) Hairline 分隔线；(c) 固定在底部的操作栏。
func renderSwarmReportPopoverLayout(keyPrefix, scrollKey string, renderTopAndBody, renderActions func()) {
	c := ui.Current()
	inFlyout := isAppFlyoutServices(c)
	winSize := c.Size()
	ui.Column().Key(keyPrefix).
		Style(style.Width(style.Fill), style.MaxHeight(style.Percent(100))).
		Children(func() {
			scrollAttrs := []style.Attr{style.Width(style.Fill), style.MinHeight(0)}
			if !inFlyout {
				scrollAttrs = append(scrollAttrs, style.MaxHeight(func() float32 {
					return swarmReportPopoverScrollMaxHeight(winSize.Get().Height)
				}))
			}
			scroll := ui.ScrollView().Key(scrollKey).
				Label(scrollKey).
				Style(scrollAttrs...)
			scroll.Children(renderTopAndBody)

			if renderActions != nil {
				ui.Box().Key(keyPrefix+"-footer-divider").
					Style(style.Width(style.Fill), style.Height(Hairline), style.NoShrink(true), style.Background(style.Palette.Border))
				ui.Row().Key(keyPrefix+"-actions").
					Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(Space2, Space4), style.Gap(Space2), style.Align(style.Center)).
					Children(renderActions)
			}
		})
}

// renderSwarmReportEntryCard 渲染单个 bee 的汇报详情。
func renderSwarmReportEntryCard(s *chatState, hp *swarmPanelState, msgID string, idx int, e swarmReportEntry) {
	renderSwarmReportEntryCardWithClose(s, hp, msgID, idx, e, nil)
}

func renderSwarmReportEntryCardWithClose(s *chatState, hp *swarmPanelState, msgID string, idx int, e swarmReportEntry, onClose func()) {
	cardKey := fmt.Sprintf("swarm-report-card-%s-%d", msgID, idx)

	matchedBee := matchSwarmReportBee(s, hp, e)
	beeThreadID := strings.TrimSpace(e.BeeID)
	if matchedBee != nil && strings.TrimSpace(matchedBee.ThreadID) != "" {
		beeThreadID = strings.TrimSpace(matchedBee.ThreadID)
	}
	selectedID := ""
	if s != nil {
		s.mu.Lock()
		selectedID = s.selectedThreadID
		s.mu.Unlock()
	}
	leadID := strings.TrimSpace(selectedID)
	if hp != nil {
		swarmPanelMu.Lock()
		if hp.loadedFor == selectedID && strings.TrimSpace(hp.state.LeadThreadID) != "" {
			leadID = strings.TrimSpace(hp.state.LeadThreadID)
		}
		swarmPanelMu.Unlock()
	}

	tier := e.Tier
	if tier == "" && matchedBee != nil {
		tier = matchedBee.Tier
	}
	model := e.Model
	if model == "" && matchedBee != nil && matchedBee.Model != "" {
		if matchedBee.Provider != "" {
			prov := matchedBee.Provider
			if s != nil {
				prov = s.providerDisplayName(prov)
			}
			model = prov + "/" + matchedBee.Model
		} else {
			model = matchedBee.Model
		}
	}
	isDirectModel := e.DirectModel || (matchedBee != nil && matchedBee.DirectModel)
	violation := e.Violation
	if violation == "" && matchedBee != nil && matchedBee.ReadOnlyViolation {
		violation = locale.T("swmReadOnlyViolationTip")
	}

	statusColor := style.Palette.TextMuted
	switch e.Status {
	case "失败":
		statusColor = style.Palette.Danger
	case "已停止":
		statusColor = style.Palette.Warning
	case "已完成":
		statusColor = style.Palette.Success
	}
	duration, toolCount, fileCount, linesAdded, linesDeleted := swarmReportCaptionParts(e, matchedBee)

	var chipColor style.Color
	var chipName string
	var isReadOnly bool
	if tier != "" {
		chipColor, chipName, isReadOnly = resolveSwarmReportTier(s, tier)
	}

	summary := swarmReportDisplaySummary(s, e)
	hasSummary := strings.TrimSpace(summary) != ""

	var renderActions func()
	if beeThreadID != "" || hasSummary {
		reportKey := fmt.Sprintf("%s#%d", msgID, idx)
		closeReportPopover := func() {
			if onClose != nil {
				onClose()
			}
			if hp != nil {
				swarmPanelMu.Lock()
				if hp.reportOpen != nil {
					hp.reportOpen[reportKey] = false
				}
				swarmPanelMu.Unlock()
			}
			if s != nil {
				invalidateSwarmState(s)
			}
		}
		renderActions = func() {
			if beeThreadID != "" {
				openFloatLabel := locale.T("swmOpenFloat")
				Button(ButtonOpts{
					Key:     cardKey + "-open-float-btn",
					Icon:    IconPanelLeft(),
					Text:    openFloatLabel,
					Label:   openFloatLabel,
					Tooltip: locale.T("swmOpenFloatTip"),
					Variant: ButtonSecondary,
					Size:    ControlSM,
					OnClick: func() {
						closeReportPopover()
						undismissSwarmFloatPanel(leadID)
						openSwarmFloatForBee(leadID, beeThreadID)
						if s != nil {
							invalidateSwarmState(s)
						}
					},
				})
				viewChatLabel := locale.T("swmViewChat")
				Button(ButtonOpts{
					Key:     cardKey + "-open-thread-btn",
					Icon:    IconExternalLink(),
					Text:    viewChatLabel,
					Label:   viewChatLabel,
					Tooltip: locale.T("swmViewChatTip"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					OnClick: func() {
						closeReportPopover()
						if s != nil && s.client != nil {
							s.selectThread(beeThreadID)
						}
					},
				})
			}
			if hasSummary {
				ui.Box().Key(cardKey + "-actions-spacer").Style(style.Grow(1))
				renderSwarmReportCopyTextButton(s, cardKey, summary)
			}
		}
	}

	renderSwarmReportPopoverLayout(cardKey, cardKey+"-body-scroll", func() {
		renderSwarmReportPopoverHeader(swarmReportPopoverHeaderProps{
			KeyPrefix: cardKey,
			Name:      e.Name,
			Avatar: func() {
				renderSwarmReportAvatar(cardKey+"-avatar", e.Name, swarmReportPopoverAvatarSize, 13)
			},
			TierColor:    chipColor,
			TierName:     chipName,
			TierReadOnly: isReadOnly,
			Status:       swarmReportEntryStatusLabel(e.Status),
			StatusColor:  statusColor,
			Duration:     duration,
			ToolCalls:    toolCount,
			FileCount:    fileCount,
			LinesAdded:   linesAdded,
			LinesDeleted: linesDeleted,
			Model:        model,
			DirectModel:  isDirectModel,
			Violation:    violation,
		})

		ui.Column().Key(cardKey+"-body").
			Style(style.Width(style.Fill), style.Padding(Space4, Space5, Space5, Space5), style.Gap(Space3)).
			Children(func() {
				renderSwarmReportTaskQuote(cardKey+"-task", e.Task)

				// 可信度（没有“不可核实 / 未读却引用”时用成功色，否则警告色）
				if e.Credibility != "" {
					credColor := style.Palette.Success
					if swarmCredibilityWarns(e.Credibility) {
						credColor = style.Palette.Warning
					}
					credText := swarmCredibilityText(e.Credibility)
					if !hasAnyPrefix(credText, "可信度", "Credibility") {
						credText = locale.T("swmCredibilityLine", "summary", credText)
					}
					ui.Text(credText).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(credColor))
				}

				// 合并结果
				if e.MergeResult != "" {
					ui.Text(locale.T("swmMergeResultLine", "result", swarmMergeResultText(e.MergeResult))).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				}

				// 改动文件与冲突文件
				if matchedBee != nil {
					if len(matchedBee.ChangedFiles) > 0 {
						ui.Column().Key(cardKey + "-changed-files").
							Style(style.Gap(Space1)).
							Children(func() {
								ui.Text(locale.T("swmChangedFilesHeader", "count", len(matchedBee.ChangedFiles))).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
								for _, f := range matchedBee.ChangedFiles {
									ui.Text(f).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
								}
							})
					}

					if len(matchedBee.ConflictFiles) > 0 {
						ui.Column().Key(cardKey + "-conflict-files").
							Style(style.Gap(Space1)).
							Children(func() {
								ui.Text(locale.T("swmConflictFilesHeader", "count", len(matchedBee.ConflictFiles))).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Danger))
								for _, f := range matchedBee.ConflictFiles {
									ui.Text(f).
										Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
								}
							})
					}
				}

				// 汇报总结全文沿用聊天区的 Markdown 样式；消息里被截断的总结从存档读全文。
				if hasSummary {
					ui.Column().Key(cardKey+"-summary").
						Style(style.Width(style.Fill), style.Gap(Space2)).
						Selectable().
						Children(func() {
							renderSwarmReportSplitMarkdown(cardKey, summary, func(text string) {
								if s != nil {
									themedMarkdownBlock(func() {
										ensureChatMarkdown(s)
										markdown.View(text, &s.mdStaticOpts)
									})
								} else {
									ui.Text(text).
										Selectable().
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text))
								}
							})
						})
				} else {
					ui.Text(locale.T("swmNoReportYet")).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				}
			})
	}, renderActions)
}
