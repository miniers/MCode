package mcodeui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

var (
	sidebarBeesMu     sync.Mutex
	sidebarBeeFolded  = make(map[string]bool)
	sidebarBeeShowAll = make(map[string]bool)
)

// sidebarBeeGlyphRadius 是状态徽章里 3px 白色方块的圆角：只磨掉一丝棱角，仍读作方块。
const sidebarBeeGlyphRadius = float32(0.5)

// IsBeeFolded 判断指定父会话的 bees 是否折叠。
// 未显式记录时默认折叠：侧边栏只留一行摘要和「+」，点开再展开头像。
func IsBeeFolded(parentID string) bool {
	sidebarBeesMu.Lock()
	defer sidebarBeesMu.Unlock()
	folded, ok := sidebarBeeFolded[parentID]
	if !ok {
		return true
	}
	return folded
}

// SetBeeFolded 设置指定父会话的 bees 折叠状态。
func SetBeeFolded(parentID string, folded bool) {
	sidebarBeesMu.Lock()
	sidebarBeeFolded[parentID] = folded
	sidebarBeesMu.Unlock()
}

// ToggleBeeFold 切换指定父会话的 bees 折叠状态。未记录时默认折叠，第一次切换变为展开。
func ToggleBeeFold(parentID string) {
	sidebarBeesMu.Lock()
	folded, ok := sidebarBeeFolded[parentID]
	if !ok {
		folded = true
	}
	sidebarBeeFolded[parentID] = !folded
	sidebarBeesMu.Unlock()
}

// ResetBeeFolded 清空折叠状态，供测试或重置使用。
func ResetBeeFolded() {
	sidebarBeesMu.Lock()
	sidebarBeeFolded = make(map[string]bool)
	sidebarBeesMu.Unlock()
}

// IsBeeShowAll 判断指定父会话是否手动展开了自动隐藏的空闲子代理。默认不展开（返回 false）。
func IsBeeShowAll(parentID string) bool {
	sidebarBeesMu.Lock()
	defer sidebarBeesMu.Unlock()
	return sidebarBeeShowAll[parentID]
}

// SetBeeShowAll 设置指定父会话是否手动展开全部子代理。
func SetBeeShowAll(parentID string, showAll bool) {
	sidebarBeesMu.Lock()
	if showAll {
		sidebarBeeShowAll[parentID] = true
	} else {
		delete(sidebarBeeShowAll, parentID)
	}
	sidebarBeesMu.Unlock()
}

// ToggleBeeShowAll 切换指定父会话「手动显示全部子代理」状态。
func ToggleBeeShowAll(parentID string) {
	sidebarBeesMu.Lock()
	if sidebarBeeShowAll[parentID] {
		delete(sidebarBeeShowAll, parentID)
	} else {
		sidebarBeeShowAll[parentID] = true
	}
	sidebarBeesMu.Unlock()
}

// ResetBeeShowAll 清空手动展开全部子代理状态，供测试或重置使用。
func ResetBeeShowAll() {
	sidebarBeesMu.Lock()
	sidebarBeeShowAll = make(map[string]bool)
	sidebarBeesMu.Unlock()
}

// MapBeeStatus 将原始状态与运行标记映射为统一 5 态：
// idle、running、waiting_review、completed、errored。
func MapBeeStatus(status string, isRunning bool) string {
	norm := strings.ToLower(strings.TrimSpace(status))
	if norm == "" {
		if isRunning {
			return swarmStatusRunning
		}
		return swarmStatusIdle
	}
	mapped := normalizeSwarmStatus(norm)
	if mapped == swarmStatusIdle && isRunning {
		return swarmStatusRunning
	}
	return mapped
}

// OrderSwarmBees 对 bee 会话进行排序：运行中优先，同状态下按更新时间（UpdatedAt）倒序。
func OrderSwarmBees(bees []Thread) []Thread {
	if len(bees) <= 1 {
		res := make([]Thread, len(bees))
		copy(res, bees)
		return res
	}
	res := make([]Thread, len(bees))
	copy(res, bees)
	sort.SliceStable(res, func(i, j int) bool {
		iRunning := res[i].IsRunning
		jRunning := res[j].IsRunning
		if iRunning != jRunning {
			return iRunning
		}
		if !res[i].UpdatedAt.Equal(res[j].UpdatedAt) {
			return res[i].UpdatedAt.After(res[j].UpdatedAt)
		}
		return res[i].ID < res[j].ID
	})
	return res
}

// MergeSwarmStateBees 将当前会话列表中的 bee 线程与 SwarmState 中的 bees 进行兜底合并。
// 规则：
// 1. 去重（按 ThreadID）：已存在于 listBees 中的 bee，沿用其标题与时间，运行标记以 SwarmState 为准；
// 2. 对于 SwarmState.Bees 中存在、但在 listBees 中尚不存在的 bee，根据其 ThreadID、Name、Status 构造为 Thread 补充进列表；
// 3. 排序保持运行中优先、同状态下稳定排序。
func MergeSwarmStateBees(listBees []Thread, swarmBees []SwarmBee, leadThreadID, leadProjectID string) []Thread {
	if len(swarmBees) == 0 {
		return OrderSwarmBees(listBees)
	}

	existingIDs := make(map[string]bool, len(listBees))
	res := make([]Thread, 0, len(listBees)+len(swarmBees))
	// Swarm 状态里的 bee 状态是权威值：会话列表里的 IsRunning 只是某次加载时的快照，
	// 已结束的 bee 会一直停在运行中，折叠行因此一直画运行中图标。
	statusByBee := make(map[string]string, len(swarmBees))
	for _, h := range swarmBees {
		if h.ThreadID != "" {
			statusByBee[h.ThreadID] = MapSwarmBeeStatus(h)
		}
	}
	for _, th := range listBees {
		if th.ID != "" {
			existingIDs[th.ID] = true
		}
		if status, ok := statusByBee[th.ID]; ok {
			switch status {
			case swarmStatusRunning:
				th.IsRunning = true
			case swarmStatusWaitingReview:
				// 待审查只影响角标，不写进 LastStatus：那里沿用会话终态的四态文案。
				th.IsRunning = false
			case swarmStatusCompleted, swarmStatusErrored, swarmStatusIdle:
				th.IsRunning = false
				if th.LastStatus == "" {
					th.LastStatus = status
				}
			}
		}
		res = append(res, th)
	}

	now := time.Now()
	for _, h := range swarmBees {
		if h.ThreadID == "" || existingIDs[h.ThreadID] {
			continue
		}
		existingIDs[h.ThreadID] = true
		t := h.StartedAt
		if t.IsZero() {
			t = now
		}
		title := h.Name
		if title == "" {
			title = locale.T("sideBeeName")
		}
		res = append(res, Thread{
			ID:             h.ThreadID,
			ProjectID:      leadProjectID,
			ParentThreadID: leadThreadID,
			Title:          title,
			IsHelper:       true,
			IsRunning:      MapSwarmBeeStatus(h) == swarmStatusRunning,
			LastStatus:     h.Status,
			UpdatedAt:      t,
		})
	}

	return OrderSwarmBees(res)
}

// attachCrossProjectBees 将跨项目派发的子代理从所在项目列表移除并追加到父会话所在项目，避免在子代理项目中单独成行。
func attachCrossProjectBees(threadsByProj map[string][]Thread) map[string][]Thread {
	if len(threadsByProj) <= 1 {
		return threadsByProj
	}
	projByThreadID := make(map[string]string)
	for pid, list := range threadsByProj {
		for _, th := range list {
			if th.ID != "" {
				projByThreadID[th.ID] = pid
			}
		}
	}
	crossParentProj := func(pid string, th Thread) (string, bool) {
		if !th.IsHelper || th.ParentThreadID == "" {
			return "", false
		}
		parentPID, ok := projByThreadID[th.ParentThreadID]
		if !ok || parentPID == pid {
			return "", false
		}
		return parentPID, true
	}
	hasMove := false
	for pid, list := range threadsByProj {
		for _, th := range list {
			if _, move := crossParentProj(pid, th); move {
				hasMove = true
				break
			}
		}
		if hasMove {
			break
		}
	}
	if !hasMove {
		return threadsByProj
	}

	pids := make([]string, 0, len(threadsByProj))
	for pid := range threadsByProj {
		pids = append(pids, pid)
	}
	sort.Strings(pids)

	out := make(map[string][]Thread, len(threadsByProj))
	appended := make(map[string][]Thread)
	for _, pid := range pids {
		list := threadsByProj[pid]
		kept := make([]Thread, 0, len(list))
		for _, th := range list {
			if parentPID, move := crossParentProj(pid, th); move {
				appended[parentPID] = append(appended[parentPID], th)
				continue
			}
			kept = append(kept, th)
		}
		out[pid] = kept
	}
	for parentPID, bees := range appended {
		dst := out[parentPID]
		merged := make([]Thread, len(dst)+len(bees))
		copy(merged, dst)
		copy(merged[len(dst):], bees)
		out[parentPID] = merged
	}
	return out
}

// GroupThreadsByParent 将会话列表分为顶层会话列表与每个父会话挂载的子会话列表。
// 子列表只装 bee 子代理；派生会话（ForkedFromThreadID 非空）是独立会话，
// 始终留在顶层，不挂到来源会话下面。
// 规则：
//  1. 若会话的 IsHelper 为 true，且 ParentThreadID 非空，且 ParentThreadID 存在于当前列表中：
//     该会话从顶层会话中移除，归入其父会话的子列表中。
//  2. 找不到父会话时（父会话不在当前列表中，或 ParentThreadID 为空，或 IsHelper 为 false），
//     仍按普通会话显示在顶层。
//  3. 每组的子行排序走 OrderSwarmBees（运行中优先、时间倒序）。
func GroupThreadsByParent(threads []Thread) (topLevel []Thread, beesByParent map[string][]Thread) {
	if len(threads) == 0 {
		return nil, make(map[string][]Thread)
	}

	presentIDs := make(map[string]bool, len(threads))
	for _, th := range threads {
		presentIDs[th.ID] = true
	}

	childrenByParent := make(map[string][]Thread)
	topLevel = make([]Thread, 0, len(threads))

	// 只处理 bee 子代理——父在列表内就挂上去，否则保持顶层；派生会话始终留在顶层。
	for _, th := range threads {
		if th.IsHelper && th.ParentThreadID != "" && presentIDs[th.ParentThreadID] {
			childrenByParent[th.ParentThreadID] = append(childrenByParent[th.ParentThreadID], th)
		} else {
			topLevel = append(topLevel, th)
		}
	}

	beesByParent = make(map[string][]Thread, len(childrenByParent))
	for pID, list := range childrenByParent {
		beesByParent[pID] = OrderSwarmBees(list)
	}

	return topLevel, beesByParent
}

// FilterIdleSwarmBees 只保留运行中、等待回答或正被查看（keepID 为当前选中会话）的子代理，用于侧栏隐藏空闲子代理。
func FilterIdleSwarmBees(bees []Thread, keepID string) []Thread {
	if len(bees) == 0 {
		return nil
	}
	res := make([]Thread, 0, len(bees))
	for _, h := range bees {
		if h.IsRunning || h.HasPendingRequest || h.ID == keepID {
			res = append(res, h)
		}
	}
	return res
}

// filterSidebarBeesForAutoHide 按「侧边栏自动隐藏空闲子代理」配置过滤各父会话的子代理列表。
// 关闭自动隐藏或输入为空时原样返回 beesByParent（其余为 nil）；
// 开启时：若手动开启「显示全部」则保留完整列表，若全部子代理都空闲且当前选中了父会话或其中某个子代理，
// 也直接展开完整列表以便查看与切换，否则沿用 FilterIdleSwarmBees 只保留运行中、等待回答或当前选中的子代理。
func filterSidebarBeesForAutoHide(s *chatState, beesByParent map[string][]Thread, selectedID string) (visible map[string][]Thread, all map[string][]Thread, hiddenCount map[string]int) {
	if cs := getChatSettings(s); cs == nil || !cs.cfg.Orchestration.AutoHidesIdleBees || len(beesByParent) == 0 {
		return beesByParent, nil, nil
	}
	visible = make(map[string][]Thread, len(beesByParent))
	all = make(map[string][]Thread, len(beesByParent))
	hiddenCount = make(map[string]int, len(beesByParent))
	for pID, list := range beesByParent {
		all[pID] = list
		hasLive := false
		isGroupSelected := selectedID != "" && pID == selectedID
		for _, h := range list {
			if h.IsRunning || h.HasPendingRequest {
				hasLive = true
			}
			if selectedID != "" && h.ID == selectedID {
				isGroupSelected = true
			}
		}
		if IsBeeShowAll(pID) {
			visible[pID] = list
			continue
		}
		if !hasLive && isGroupSelected {
			visible[pID] = list
			continue
		}
		filtered := FilterIdleSwarmBees(list, selectedID)
		visible[pID] = filtered
		if diff := len(list) - len(filtered); diff > 0 {
			hiddenCount[pID] = diff
		}
	}
	return visible, all, hiddenCount
}

// extractBeeName 从会话 Title 提取 bee 名字（如 "Aspen: 子任务 1" -> "Aspen"）。
func extractBeeName(title string) string {
	trimmed := strings.TrimSpace(title)
	if idx := strings.Index(trimmed, ":"); idx != -1 {
		n := strings.TrimSpace(trimmed[:idx])
		if n != "" {
			return n
		}
	}
	if idx := strings.Index(trimmed, "："); idx != -1 {
		n := strings.TrimSpace(trimmed[:idx])
		if n != "" {
			return n
		}
	}
	return trimmed
}

// beeStatusFromLastStatus 把会话最近一轮的终态映射为 bee 展示用的状态标识。
func beeStatusFromLastStatus(status string) string {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "completed", "complete", "succeeded", "success", "done":
		return "completed"
	case "failed", "error":
		return "failed"
	case "interrupted", "cancelled", "canceled", "stopped":
		return "stopped"
	}
	return ""
}

// resolveBeeStatus 解析指定 bee 对应的最终展示状态。
// 状态优先取父会话 SwarmState 中对应 SwarmBee.Status；没有时用线程最近一轮的终态，最后才回退到 IsRunning。
// 查表走派生视图的 statusByThread，侧边栏每帧对每个子代理调用也不会拷贝整份 SwarmState。
func resolveBeeStatus(s *chatState, parentID string, bee Thread) string {
	var view *swarmStateView
	if s != nil {
		view = swarmStateViewFor(s)
	}
	return resolveBeeStatusFromView(view, parentID, bee)
}

func resolveBeeStatusFromView(view *swarmStateView, parentID string, bee Thread) string {
	if view != nil && (view.leadID == parentID || parentID == "") {
		if status, ok := view.statusByThread[bee.ID]; ok && bee.ID != "" {
			return MapBeeStatus(status, bee.IsRunning)
		}
	}
	if bee.IsRunning {
		return swarmStatusRunning
	}
	if status := beeStatusFromLastStatus(bee.LastStatus); status != "" {
		return MapBeeStatus(status, false)
	}
	return swarmStatusIdle
}

// threadHasRunningBees 判断指定主会话下是否还有子代理（Swarm bee）在执行。
// 数据只取已缓存的会话列表与 Swarm 面板状态（与侧边栏头像条的判定同源），不发起任何请求：
// 1. 会话列表中挂在该主会话下的 helper 会话，用 resolveBeeStatus 解析状态；
// 2. 会话列表还没刷新到刚派出的 bee 时，用 Swarm 面板状态兜底（该面板只缓存当前 lead）。
// 侧栏渲染期间走 beeBusyFrame 的帧内缓存（renderSidebar 每帧只算一次），其余调用方实时计算。
func (s *chatState) threadHasRunningBees(threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	if s.beeBusyFrame != nil {
		return s.beeBusyFrame[threadID]
	}
	return s.computeRunningBeeParents()[threadID]
}

// computeRunningBeeParents 一次遍历算出所有「名下还有子代理在跑」的主会话 ID 集合。
// 侧栏每帧要对每个会话多次判定忙碌，逐次全表扫描在几千个会话时是 O(N²)，所以先整体算一遍再复用。
// 判定规则与逐会话版本一致：会话列表里挂在该主会话下、resolveBeeStatus 为 running 的 helper，
// 或 Swarm 面板报了一个列表里还没有的 runningID。
// 调用方不得持有 s.mu（内部会取锁读会话列表）。
func (s *chatState) computeRunningBeeParents() map[string]bool {
	if s == nil {
		return nil
	}

	// 会话元素会被原地改写（标题、运行模式等），锁内先拷出 helper 会话，解锁后再解析状态，
	// 避免和 swarmPanelMu 形成锁顺序冲突。
	s.mu.Lock()
	helpersByParent := make(map[string][]Thread)
	for i := range s.threads {
		th := &s.threads[i]
		if !th.IsHelper || th.ParentThreadID == "" || th.ID == "" {
			continue
		}
		helpersByParent[th.ParentThreadID] = append(helpersByParent[th.ParentThreadID], *th)
	}
	selectedID := s.selectedThreadID
	s.mu.Unlock()

	result := make(map[string]bool, len(helpersByParent))
	for parentID, bees := range helpersByParent {
		for _, bee := range bees {
			if resolveBeeStatus(s, parentID, bee) == swarmStatusRunning {
				result[parentID] = true
				break
			}
		}
	}

	view := swarmStateViewFor(s)
	if view == nil {
		return result
	}
	leadID := view.leadID
	if leadID == "" {
		leadID = selectedID
	}
	if leadID == "" || result[leadID] {
		return result
	}
	known := make(map[string]bool, len(helpersByParent[leadID]))
	for _, bee := range helpersByParent[leadID] {
		known[bee.ID] = true
	}
	// 只需要看“还在跑、却不在会话列表里”的子代理，遍历 runningIDs 即可（通常不超过并发上限）。
	for _, id := range view.runningIDs {
		if !known[id] {
			result[leadID] = true
			break
		}
	}
	return result
}

// startSidebarBeesWatch 订阅 Swarm 状态变更，用于刷新侧边栏里未选中主会话下的子代理状态：
// 只有选中的会话有 Watch，其它会话的 Bee 结束后侧边栏会一直停在旧的运行中。
func (s *chatState) startSidebarBeesWatch() {
	s.mu.Lock()
	if s.stopBeesWatch != nil || s.client == nil || s.closed {
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()

	stop := s.client.WatchSwarm(func(leadThreadID string) {
		s.refreshBeeThreads(leadThreadID)
	})

	s.mu.Lock()
	if s.closed {
		if stop != nil {
			stop()
		}
	} else {
		s.stopBeesWatch = stop
	}
	s.mu.Unlock()
}

// refreshBeeThreads 重新拉取主会话所在项目的会话列表，用后端的运行标记与最近终态覆盖本地快照。
// 刷新按项目节流：子代理一多，Swarm 变更事件非常密集，每个事件都重拉整份会话列表会让
// 界面一直处在“RPC + 全量转换 + 重绘”里；窗口内的后续事件合并成一次尾随刷新。
func (s *chatState) refreshBeeThreads(leadThreadID string) {
	if leadThreadID == "" || s.client == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	leadProjectID := ""
	var beeProjectIDs []string
	for _, th := range s.threads {
		if th.ID == leadThreadID {
			leadProjectID = th.ProjectID
		}
		if th.ParentThreadID == leadThreadID && th.ProjectID != "" {
			beeProjectIDs = append(beeProjectIDs, th.ProjectID)
		}
	}
	s.mu.Unlock()
	if leadProjectID == "" {
		return
	}
	targets := make([]string, 0, 1+len(beeProjectIDs))
	seen := map[string]bool{leadProjectID: true}
	targets = append(targets, leadProjectID)
	for _, pid := range beeProjectIDs {
		if seen[pid] {
			continue
		}
		seen[pid] = true
		targets = append(targets, pid)
	}
	for _, pid := range targets {
		key := beeThreadsRefreshKey{state: s, projectID: pid}
		if throttleBeeThreadsRefresh(key, s) {
			s.loadThreads(pid, false)
		}
	}
}

// beeThreadsRefreshKey 标识一份“被 Swarm 事件驱动的项目会话列表刷新”。
type beeThreadsRefreshKey struct {
	state     *chatState
	projectID string
}

// beeThreadsRefreshInterval 是 Swarm 事件触发的会话列表刷新的最小间隔。
const beeThreadsRefreshInterval = time.Second

var (
	beeThreadsRefreshMu   sync.Mutex
	beeThreadsRefreshLast = make(map[beeThreadsRefreshKey]time.Time)
	beeThreadsRefreshTail = make(map[beeThreadsRefreshKey]*time.Timer)
)

// throttleBeeThreadsRefresh 报告这次刷新是否应该立即执行；被窗口拦下时排一次尾随刷新，
// 保证事件沉寂后还能得到一次最新的会话列表。
func throttleBeeThreadsRefresh(key beeThreadsRefreshKey, s *chatState) bool {
	now := time.Now()
	beeThreadsRefreshMu.Lock()
	defer beeThreadsRefreshMu.Unlock()
	if last, ok := beeThreadsRefreshLast[key]; ok && now.Sub(last) < beeThreadsRefreshInterval {
		if _, pending := beeThreadsRefreshTail[key]; !pending {
			wait := beeThreadsRefreshInterval - now.Sub(last)
			beeThreadsRefreshTail[key] = time.AfterFunc(wait, func() {
				beeThreadsRefreshMu.Lock()
				delete(beeThreadsRefreshTail, key)
				beeThreadsRefreshLast[key] = time.Now()
				beeThreadsRefreshMu.Unlock()
				if s == nil {
					return
				}
				s.mu.Lock()
				closed := s.closed
				s.mu.Unlock()
				if closed || s.client == nil {
					return
				}
				s.loadThreads(key.projectID, false)
			})
		}
		return false
	}
	beeThreadsRefreshLast[key] = now
	return true
}

// resetBeeThreadsRefresh 清掉某个 chatState 的刷新节流记录。
// 关闭窗口时必须调用：尾随定时器会拿着 *chatState 去拉会话列表，
// 若该指针被复用（或窗口已关）就会对别的状态发起刷新；同时避免节流表无限增长。
func resetBeeThreadsRefresh(s *chatState) {
	beeThreadsRefreshMu.Lock()
	defer beeThreadsRefreshMu.Unlock()
	for key, timer := range beeThreadsRefreshTail {
		if key.state != s {
			continue
		}
		if timer != nil {
			timer.Stop()
		}
		delete(beeThreadsRefreshTail, key)
	}
	for key := range beeThreadsRefreshLast {
		if key.state == s {
			delete(beeThreadsRefreshLast, key)
		}
	}
}

// renderRunningGlyph 渲染「进行中」动态图标：3×3 点阵，亮度沿对角线循环扫过（约 1.2s 一圈）。
// 只重绘该图形，不触发整个视图重建。
func renderRunningGlyph(key string, size float32, color style.Color) {
	ui.Box().Key(key).
		Style(ui.Style{Width: style.Px(size), Height: style.Px(size), NoShrink: true}).
		Draw(func(p *ui.Painter, r ui.Rect) {
			// 步长 200ms（6 帧一圈 1.2s）：只重绘该图形，比 ui.Spinner 的 75ms 整窗重绘省很多。
			const grid, period, frame = 3, 1200, 200
			reduced := reduceMotion()
			ms := 0
			if !reduced {
				ms = int(p.Now().UnixMilli() % period)
				p.After(time.Duration(frame-ms%frame) * time.Millisecond)
			}
			cell := r.W / grid
			dot := cell * 0.62
			for row := 0; row < grid; row++ {
				for col := 0; col < grid; col++ {
					// 对角线序号 0..4 映射到一圈内的相位，亮点之后逐渐衰减。
					alpha := float32(1)
					if !reduced {
						at := float32(row+col) / float32(2*(grid-1))
						phase := float32(ms)/period - at
						phase -= float32(int(phase))
						if phase < 0 {
							phase++
						}
						alpha = 0.25 + 0.75*(1-phase)
					}
					x := r.X + float32(col)*cell + (cell-dot)/2
					y := r.Y + float32(row)*cell + (cell-dot)/2
					p.Fill(ui.Rect{X: x, Y: y, W: dot, H: dot}, color.Alpha(alpha), dot*0.25)
				}
			}
		})
}

// beesEffectivelyFolded 返回子行容器当前是否折叠。
// 未显式记录时默认折叠；选中其中某个 bee 时强制展开，避免当前会话被藏起来。
// children 是父行下的全部子行；折叠状态仍按 parentID 记一份。
func beesEffectivelyFolded(s *chatState, parentID string, children []Thread) bool {
	if !IsBeeFolded(parentID) {
		return false
	}
	if s == nil {
		return true
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	s.mu.Unlock()
	for _, h := range children {
		if h.ID == selectedID {
			return false
		}
	}
	return true
}

// renderSidebarBeeSummaryLine 渲染子代理折叠/隐藏摘要行（"› N 个子代理"），供手动折叠态与全空闲自动隐藏态共用。
func renderSidebarBeeSummaryLine(s *chatState, o sidebarThreadRowOptions, keyPrefix, label, tooltip string, hasRunning bool, onClick func()) {
	parentID := o.thread.ID
	secondaryText := ThemeSecondaryText()

	btn := ui.ButtonBase().Key(keyPrefix + "-btn-" + o.projectID + "-" + parentID).
		Style(ui.Style{Margin: style.Pad(Space0, ListInset, Space1, ListInset+o.indent+10), Padding: style.Pad(
			Space0, Space1), Radius: RadiusXS, Justify: style.Start, Align: style.Center}).
		Label(label).
		Tooltip(tooltip).
		Focusable()
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	btnScale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(btnScale, btnScale)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ThemeHover())
	}
	focusRing(btn)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
		if s != nil {
			s.invalidate()
		}
	}
	btn.Children(func() {
		ui.Row().Key(keyPrefix + "-row-" + o.projectID + "-" + parentID).
			Style(ui.Style{Align: style.Center, Gap: Space1}).
			Children(func() {
				ui.Icon(IconChevronRight()).
					Style(ui.Style{Width: style.Px(Space3), Height: style.Px(Space3), TextColor: secondaryText})
				ui.Text(label).
					Style(ui.Style{FontSize: sidebarFont(FontSizeProjectName), TextColor: secondaryText, MaxLines: 1})
				if hasRunning {
					renderRunningGlyph(keyPrefix+"-run-"+o.projectID+"-"+parentID, 10, ThemeAccent())
				}
			})
	})
}

// renderSidebarBeeFoldAvatars 渲染折叠态头像行：
// 有未结束的子代理时平铺它们的头像；全部已结束时只留一枚灰色 bee 图标。
// 有已结束或被自动隐藏的子代理时，在行尾画「+N」芯片，点一次展开并显示全部子代理。
func renderSidebarBeeFoldAvatars(s *chatState, o sidebarThreadRowOptions, selectedID string) {
	parentID := o.thread.ID
	active, settled := sidebarFoldBees(s, parentID, o.bees, selectedID)
	if len(active) == 0 && len(settled) == 0 {
		return
	}
	expand := func() {
		SetBeeFolded(parentID, false)
		if o.hiddenBeeCount > 0 {
			SetBeeShowAll(parentID, true)
		}
	}

	row := ui.Row().Key("bee-fold-avatars-" + o.projectID + "-" + parentID).
		Style(ui.Style{Margin: style.Pad(0, ListInset, Space1, ListInset+o.indent+Space3+Space2), Gap: Space2, Align: style.Center})
	row.Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Row().Key("bee-fold-avatars-row-" + o.projectID + "-" + parentID).
			Style(ui.Style{Wrap: true, Gap: Space2, Align: style.Center}).
			Shrink(1).
			Children(func() {
				if len(active) > 0 {
					for _, bee := range active {
						hVal := bee
						renderSidebarSingleBeeAvatar(s, parentID, hVal, resolveBeeStatus(s, parentID, hVal), selectedID == hVal.ID)
					}
				} else {
					renderSidebarSettledBeeGlyph("bee-fold-settled-" + o.projectID + "-" + parentID)
				}
				if n := len(settled) + o.hiddenBeeCount; n > 0 {
					label := fmt.Sprintf("+%d", n)
					renderSidebarBeeActionChip(s, "bee-fold-chip-"+o.projectID+"-"+parentID, label, locale.T("sideBeeExpand"), locale.T("sideBeeExpandCount", "count", n), expand)
				}
			})
	})
}

// sidebarFoldBees 把折叠行要展示的子代理分成未结束与已结束两组。
// 未结束是运行中、待审查、待定稿或当前选中的子代理；其余归入已结束。
func sidebarFoldBees(s *chatState, parentID string, bees []Thread, selectedID string) (active, settled []Thread) {
	for _, bee := range bees {
		if bee.ID == selectedID || !beeAvatarSettled(resolveBeeStatus(s, parentID, bee)) {
			active = append(active, bee)
			continue
		}
		settled = append(settled, bee)
	}
	return active, settled
}

// renderSidebarSettledBeeGlyph 渲染全部子代理已结束时的灰色占位：一枚中性灰圆环里三个灰点。
func renderSidebarSettledBeeGlyph(key string) {
	const size float32 = IconSM
	gray := ThemeSecondaryText()
	ui.Box().Key(key).
		Style(ui.Style{Width: style.Px(size), Height: style.Px(size), Radius: size / 2, BorderWidth: 1, BorderColor: gray.Alpha(0.35), Justify: style.Center, Align: style.Center}).
		Children(func() {
			ui.Row().Key(key + "-dots").Style(ui.Style{Gap: 1, Align: style.Center}).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for i := 0; i < 3; i++ {
					ui.Box().Key(key + "-dot-" + strconv.Itoa(i)).
						Style(ui.Style{Width: 2, Height: 2, Radius: RadiusPill, Background: gray.Alpha(0.7)})
				}
			})
		})
}

// renderSidebarBeeActionChip 渲染子代理容器末尾的紧凑胶囊按钮（如 "+N" 与 "收起子会话"）。
func renderSidebarBeeActionChip(s *chatState, key, text, label, tooltip string, onClick func()) {
	btn := ui.ButtonBase().Key(key).
		Style(ui.Style{Height: style.Px(ControlKbd), MinWidth: 18, Padding: style.Pad(

			0, Space1), Radius: RadiusPill, Justify: style.Center, Align: style.Center, Background: ThemeOverlayHover()}).
		Label(label).
		Tooltip(tooltip).
		Focusable()
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	btnScale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(btnScale, btnScale)
	textColor := ThemeSecondaryText()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ThemeHover())
		textColor = ThemePrimaryText()
	}
	focusRing(btn)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if btn.Clicked() && onClick != nil {
		onClick()
		if s != nil {
			s.invalidate()
		}
	}
	btn.Children(func() {
		ui.Text(text).
			Style(ui.Style{FontSize: sidebarFont(TypeMicro), TextColor: textColor, MaxLines: 1})
	})
}

// renderSidebarBeeSubRow 在父会话行下方渲染无外框的缩进 bee 头像条；
// 末尾空白处点击或键盘聚焦触发收起子会话；自动隐藏空闲子代理开启时，
// 补齐按会话展开/收起全部子代理的两态极简交互。
func renderSidebarBeeSubRow(s *chatState, o sidebarThreadRowOptions) {
	bees := o.bees
	parentID := o.thread.ID

	if len(bees) == 0 {
		if o.hiddenBeeCount > 0 && o.selected {
			label := locale.T("sideBeeCount", "count", o.hiddenBeeCount)
			renderSidebarBeeSummaryLine(s, o, "bee-hidden-expand", label, locale.T("sideBeeShowAll"), false, func() {
				SetBeeShowAll(parentID, true)
				SetBeeFolded(parentID, false)
			})
		}
		return
	}

	var selectedID string
	if s != nil {
		s.mu.Lock()
		selectedID = s.selectedThreadID
		s.mu.Unlock()
	}

	if beesEffectivelyFolded(s, parentID, bees) {
		renderSidebarBeeFoldAvatars(s, o, selectedID)
		return
	}

	// 无外框缩进头像行：头像与行尾胶囊内联排列，行尾只放一枚，
	// 有被自动隐藏的子代理时是「+N」，否则是「收起子会话」。
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	row := ui.Row().Key("bee-subrow-" + o.projectID + "-" + parentID).
		Style(ui.Style{Margin: style.Pad(0, ListInset, Space1, ListInset+o.indent+Space3+Space2), Gap: Space2, Align: style.Center}).
		Transition(motionCollapse())

	row.Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Row().Key("bee-avatars-row-" + o.projectID + "-" + parentID).
			Style(ui.Style{Wrap: true, Gap: Space2, Align: style.Center}).
			Shrink(1).
			Children(func() {
				for _, bee := range bees {
					hVal := bee
					isBeeSelected := (selectedID == hVal.ID)
					status := resolveBeeStatus(s, parentID, hVal)
					renderSidebarSingleBeeAvatar(s, parentID, hVal, status, isBeeSelected)
				}
				if o.hiddenBeeCount > 0 {
					expandLabel := fmt.Sprintf("+%d", o.hiddenBeeCount)
					renderSidebarBeeActionChip(s, "bee-expand-btn-"+o.projectID+"-"+parentID, expandLabel, expandLabel, locale.T("sideBeeShowAll"), func() {
						SetBeeShowAll(parentID, true)
					})
					return
				}
				collapseSubLabel := locale.T("sideBeeCollapseSub")
				renderSidebarBeeActionChip(s, "bee-fold-btn-"+o.projectID+"-"+parentID, collapseSubLabel, collapseSubLabel, collapseSubLabel, func() {
					SetBeeFolded(parentID, true)
					SetBeeShowAll(parentID, false)
				})
			})
	})
}

// beeAvatarSettled 判断子代理是否已结束、折叠行里可以收进灰色占位：
// 已完成、空闲算结束；运行中、失败、待审查、待定稿仍要单独露出头像。
func beeAvatarSettled(status string) bool {
	return status == swarmStatusCompleted || status == swarmStatusIdle
}

// renderSidebarSingleBeeAvatar 渲染单个 bee 的约 14pt 头像及约 8pt 带描边的状态角标。
func renderSidebarSingleBeeAvatar(s *chatState, parentID string, bee Thread, status string, isSelected bool) {
	name := extractBeeName(bee.Title)
	if name == "" {
		name = locale.T("sideBeeName")
	}
	persona := findSwarmPersona(name)
	icon := safePersonaIcon(persona.Asset)
	const avatarSize float32 = IconSM
	const btnSize float32 = 18

	btnKey := fmt.Sprintf("bee-avatar-btn-%s-%s", parentID, bee.ID)
	btn := ui.ButtonBase().Key(btnKey).
		Style(ui.Style{Width: style.Px(btnSize), Height: style.Px(btnSize), Radius: btnSize / 2, Justify: style.Center, Align: style.Center}).
		Label(persona.Name).
		Tooltip(fmt.Sprintf("%s · %s", persona.Name, bee.Title))
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	btnScale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(btnScale, btnScale)

	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if isSelected {
		// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ThemeAccent().Alpha(0.24)).
			BorderWidth(1.2).
			BorderColor(ThemeAccent())
	} else if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(persona.Color.Alpha(0.20))
	}

	btn.OnClick(func() {
		if s != nil {
			s.closeWorkspace()
			s.selectThread(bee.ID)
		}
	})

	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	settled := beeAvatarSettled(status) && !isSelected && !btn.Hovered()
	fg := persona.Color
	bg := persona.Color.Alpha(0.16)
	border := persona.Color.Alpha(0.32)
	if settled {
		secondary := ThemeSecondaryText()
		fg = secondary.Alpha(0.7)
		bg = secondary.Alpha(0.10)
		border = secondary.Alpha(0.25)
	}

	btn.Children(func() {
		// 头像容器（约 14pt，未结束保留人设色，已结束退成中性灰）
		Avatar(AvatarProps{
			Key: btnKey + "-glyph", Name: name, Icon: icon, Size: avatarSize, FontSize: avatarSize * 0.48,
			Foreground: fg, Background: bg, Border: border, Gradient: !settled,
		})

		// 约 8pt 带深色描边的状态角标（已完成状态以灰色头像本身体现，不再绘制角标）
		if status != swarmStatusCompleted {
			renderSidebarBeeBadge(btnKey, status)
		}
	})
}

// renderSidebarBeeBadge 渲染约 8pt 的状态角标：带深色描边与头像区分。
func renderSidebarBeeBadge(keyPrefix string, status string) {
	const badgeSize float32 = Space3
	badgeKey := keyPrefix + "-badge"
	box := ui.Box().Key(badgeKey).
		Style(ui.Style{Position: style.Absolute, Right: -1, Bottom: -1, Width: style.Px(

			badgeSize), Height: style.Px(

			badgeSize), Radius: badgeSize / 2, BorderWidth: 1, BorderColor: ThemeSurface(), Justify: style.Center, Align: style.Center})

	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch status {
	case swarmStatusRunning:
		// 运行中：深色底与描边，内部点阵动画（自绘，200ms 一帧，不用 ui.Spinner）
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeSurface()).
			Children(func() {
				renderRunningGlyph(badgeKey+"-run", badgeSize-1, ThemeAccent())
			})
	case swarmStatusCompleted:
		// 绿底白勾表示完成
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeSuccess()).
			Children(func() {
				ui.Icon(IconCheck()).
					Style(ui.Style{Width: 5, Height: 5, TextColor: ThemeOnAccent()})
			})
	case swarmStatusWaitingReview:
		// 黄底白点表示等待人工审查
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeWarning()).
			Children(func() {
				ui.Box().Key(badgeKey + "-review-dot").
					Style(ui.Style{Width: 3, Height: 3, Radius: RadiusPill, Background: ThemeOnAccent()})
			})
	case swarmStatusErrored:
		// 红底白叉表示失败
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeDanger()).
			Children(func() {
				ui.Icon(IconCircleX()).
					Style(ui.Style{Width: 5, Height: 5, TextColor: ThemeOnAccent()})
			})
	case swarmStatusIdle:
		// 灰底白方块表示空闲或已停止
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeSecondaryText().Alpha(0.75)).
			Children(func() {
				ui.Box().Key(badgeKey + "-stop-sq").
					Style(ui.Style{Width: 3.2, Height: 3.2, Radius: sidebarBeeGlyphRadius, Background: ThemeOnAccent()})
			})
	default:
		// 未知状态：更淡的灰底白方块
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		box.Background(ThemeSecondaryText().Alpha(0.60)).
			Children(func() {
				ui.Box().Key(badgeKey + "-idle-sq").
					Style(ui.Style{Width: 3, Height: 3, Radius: sidebarBeeGlyphRadius, Background: ThemeOnAccent()})
			})
	}
}
