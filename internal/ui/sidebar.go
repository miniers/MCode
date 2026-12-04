package mcodeui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/providers/loginenv"
)

var (
	sidebarMu     sync.Mutex
	sidebarSearch = make(map[*chatState]*sidebarSearchState)

	// sidebarDormantSortBuilds 与 sidebarSearchCacheBuilds 仅用于测试观测侧栏排序/搜索缓存重算次数。
	sidebarDormantSortBuilds atomic.Uint64
	sidebarSearchCacheBuilds atomic.Uint64
)

const (
	sidebarFNVOffset64 uint64 = 14695981039346656037
	sidebarFNVPrime64  uint64 = 1099511628211
)

type sidebarThreadsFingerprint struct {
	count          int
	latestUpdated  int64
	latestActivity int64
	digest         uint64
}

func hashStringFNV(h uint64, s string) uint64 {
	for i := 0; i < len(s); i++ {
		h ^= uint64(s[i])
		h *= sidebarFNVPrime64
	}
	h ^= 0xff
	h *= sidebarFNVPrime64
	return h
}

func hashUint64FNV(h, v uint64) uint64 {
	for i := 0; i < 8; i++ {
		h ^= v & 0xff
		h *= sidebarFNVPrime64
		v >>= 8
	}
	return h
}

func computeThreadsFingerprint(threads []Thread) sidebarThreadsFingerprint {
	h := sidebarFNVOffset64
	h = hashUint64FNV(h, uint64(len(threads)))
	var latestUpdated, latestActivity int64
	for i := range threads {
		th := &threads[i]
		u := th.UpdatedAt.UnixNano()
		if th.UpdatedAt.IsZero() {
			u = 0
		}
		if u > latestUpdated {
			latestUpdated = u
		}
		act := threadActivityTime(*th)
		a := act.UnixNano()
		if act.IsZero() {
			a = 0
		}
		if a > latestActivity {
			latestActivity = a
		}
		h = hashStringFNV(h, th.ID)
		h = hashStringFNV(h, th.Title)
		h = hashStringFNV(h, th.ProjectID)
		h = hashStringFNV(h, th.ParentThreadID)
		h = hashStringFNV(h, th.LastStatus)
		h = hashStringFNV(h, th.Provider)
		h = hashStringFNV(h, th.Model)
		h = hashStringFNV(h, th.SessionID)
		// 缓存返回的是 Thread 副本，所以凡是渲染要读、又会在原地改写的字段，都必须纳入指纹，否则会显示旧状态。
		var flags uint64
		if th.Dormant {
			flags |= 1 << 0
		}
		if th.IsHelper {
			flags |= 1 << 1
		}
		if th.IsRunning {
			flags |= 1 << 2
		}
		if th.SwarmBusy {
			flags |= 1 << 3
		}
		if th.HasPendingRequest {
			flags |= 1 << 4
		}
		if th.HasUnread {
			flags |= 1 << 5
		}
		if th.Pinned {
			flags |= 1 << 6
		}
		if th.IsProvisional {
			flags |= 1 << 7
		}
		h = hashUint64FNV(h, flags)
		h = hashUint64FNV(h, uint64(th.BackgroundTasks))
		h = hashUint64FNV(h, uint64(u))
		h = hashUint64FNV(h, uint64(a))
	}
	return sidebarThreadsFingerprint{
		count:          len(threads),
		latestUpdated:  latestUpdated,
		latestActivity: latestActivity,
		digest:         h,
	}
}

func computeProjectsFingerprint(projects []Project) uint64 {
	h := sidebarFNVOffset64
	h = hashUint64FNV(h, uint64(len(projects)))
	for i := range projects {
		h = hashStringFNV(h, projects[i].ID)
		h = hashStringFNV(h, projects[i].Name)
	}
	return h
}

func computeThreadsByProjFingerprint(chatsProjID string, projects []Project, threadsByProj map[string][]Thread) sidebarThreadsFingerprint {
	h := sidebarFNVOffset64
	total := 0
	var latestUpdated, latestActivity int64
	mixSlice := func(pid string, list []Thread) {
		fp := computeThreadsFingerprint(list)
		total += fp.count
		if fp.latestUpdated > latestUpdated {
			latestUpdated = fp.latestUpdated
		}
		if fp.latestActivity > latestActivity {
			latestActivity = fp.latestActivity
		}
		h = hashStringFNV(h, pid)
		h = hashUint64FNV(h, uint64(fp.count))
		h = hashUint64FNV(h, uint64(fp.latestUpdated))
		h = hashUint64FNV(h, uint64(fp.latestActivity))
		h = hashUint64FNV(h, fp.digest)
	}
	if chatsProjID != "" {
		mixSlice(chatsProjID, threadsByProj[chatsProjID])
	}
	for i := range projects {
		mixSlice(projects[i].ID, threadsByProj[projects[i].ID])
	}
	return sidebarThreadsFingerprint{
		count:          total,
		latestUpdated:  latestUpdated,
		latestActivity: latestActivity,
		digest:         h,
	}
}

type sidebarDormantSplitCache struct {
	fp      sidebarThreadsFingerprint
	active  []Thread
	dormant []Thread
}

type sidebarSearchCacheKey struct {
	lowerQuery   string
	activityView bool
	filter       sidebarThreadFilter
	chatsProjID  string
	projectsFP   uint64
	threadsFP    sidebarThreadsFingerprint
	dayUnix      int64
	locale       string
}

type sidebarSearchState struct {
	query               string
	visible             []Thread
	dormantProjectsOpen bool

	searchValid            bool
	searchKey              sidebarSearchCacheKey
	cachedMatchesByProject map[string][]Thread
	cachedChatsMatches     []Thread
	cachedMatchingThreads  []Thread
	cachedActivityGroups   []activityGroup

	dormantByProj map[string]sidebarDormantSplitCache
}

const sidebarDormantProjectWindow = 14 * 24 * time.Hour

var sidebarProjectNow = time.Now

func isSidebarDormantProjectsOpen(s *chatState) bool {
	sidebarMu.Lock()
	defer sidebarMu.Unlock()
	if state := sidebarSearch[s]; state != nil {
		return state.dormantProjectsOpen
	}
	return false
}

func setSidebarDormantProjectsOpen(s *chatState, open bool) {
	sidebarMu.Lock()
	defer sidebarMu.Unlock()
	state := sidebarSearch[s]
	if state == nil {
		state = &sidebarSearchState{}
		sidebarSearch[s] = state
	}
	state.dormantProjectsOpen = open
}

// splitRecentAndDormantProjects 将项目分为近期活跃（recent）与 14 天静默（dormant），保持各自原有顺序。
// 空项目、含选中会话、含置顶/忙碌会话，或所有会话时间均为零值的项目保留在 recent 中。
func splitRecentAndDormantProjects(projects []Project, allThreadsByProj map[string][]Thread, selectedThreadID string, busy func(Thread) bool, now time.Time) (recent, dormant []Project) {
	for _, p := range projects {
		ths := allThreadsByProj[p.ID]
		if len(ths) == 0 {
			recent = append(recent, p)
			continue
		}
		keepRecent := false
		hasKnownTime := false
		for _, th := range ths {
			if (selectedThreadID != "" && th.ID == selectedThreadID) || th.Pinned || (busy != nil && busy(th)) {
				keepRecent = true
				break
			}
			ts := th.UpdatedAt
			if ts.IsZero() {
				ts = th.LastUserMessageAt
			}
			if !ts.IsZero() {
				hasKnownTime = true
				if now.Sub(ts) <= sidebarDormantProjectWindow {
					keepRecent = true
					break
				}
			}
		}
		if keepRecent || !hasKnownTime {
			recent = append(recent, p)
		} else {
			dormant = append(dormant, p)
		}
	}
	return recent, dormant
}

type newThreadProviderContext struct {
	threads         []Thread
	stewardThreadID string
	preferred       string
}

// defaultNewThreadProvider 优先选择最近使用的可用供应商，跳过 mcode 和辅助会话。
func defaultNewThreadProvider(providers []ProviderInfo, contexts ...newThreadProviderContext) string {
	var ctx newThreadProviderContext
	if len(contexts) > 0 {
		ctx = contexts[0]
	}
	available := make(map[string]bool, len(providers))
	for _, p := range providers {
		if p.Available && p.ID != config.ProviderMcode {
			available[p.ID] = true
		}
	}
	if available[ctx.preferred] {
		return ctx.preferred
	}
	var recent *Thread
	for i := range ctx.threads {
		th := &ctx.threads[i]
		if th.IsHelper || (ctx.stewardThreadID != "" && th.ID == ctx.stewardThreadID) || !available[th.Provider] {
			continue
		}
		if recent == nil || threadActivityTime(*th).After(threadActivityTime(*recent)) {
			recent = th
		}
	}
	if recent != nil {
		return recent.Provider
	}
	for _, p := range providers {
		if p.Available && p.ID != config.ProviderMcode {
			return p.ID
		}
	}
	return ""
}

func getSearchQuery(s *chatState) *string {
	sidebarMu.Lock()
	defer sidebarMu.Unlock()
	q, ok := sidebarSearch[s]
	if !ok {
		q = &sidebarSearchState{}
		sidebarSearch[s] = q
	}
	return &q.query
}

// formatRelativeTime 将时间格式化为中文短格式。
func formatRelativeTime(t time.Time) string {
	return formatRelativeTimeAt(t, time.Now())
}

// formatRelativeTimeAt 以指定当前时刻为基准，将时间格式化为中文短格式。
func formatRelativeTimeAt(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	diff := now.Sub(t)
	if diff < time.Minute {
		return locale.T("sideTimeJustNow")
	}
	if diff < time.Hour {
		return locale.T("sideTimeMinutesAgo", "count", int(diff.Minutes()))
	}
	if diff < 24*time.Hour {
		return locale.T("sideTimeHoursAgo", "count", int(diff.Hours()))
	}
	days := int(diff.Hours() / 24)
	if days < 7 {
		return locale.T("sideTimeDaysAgo", "count", days)
	}
	return t.Format("01-02")
}

// isThreadDormantOrArchived 判断会话是否处于休眠状态。
func isThreadDormantOrArchived(th Thread) bool {
	return th.Dormant
}

const filterMatchCacheMaxEntries = 64

type filterMatchCacheKey struct {
	fp             sidebarThreadsFingerprint
	lowerQuery     string
	projectMatches bool
	activityView   bool
}

type filterMatchCacheEntry struct {
	key    filterMatchCacheKey
	result []Thread
}

var (
	filterMatchCacheMu sync.Mutex
	filterMatchCache   []filterMatchCacheEntry
)

// filterMatchingThreads 按搜索词过滤单个项目的会话，保持活跃在前、休眠按活跃时间倒序在后。
// 结果按会话切片指纹与过滤参数缓存，避免渲染帧重复过滤与排序休眠会话。
func filterMatchingThreads(threads []Thread, lowerQuery string, projectMatches, activityView bool) []Thread {
	if len(threads) == 0 {
		return nil
	}
	key := filterMatchCacheKey{
		fp:             computeThreadsFingerprint(threads),
		lowerQuery:     lowerQuery,
		projectMatches: projectMatches,
		activityView:   activityView,
	}
	filterMatchCacheMu.Lock()
	for i := len(filterMatchCache) - 1; i >= 0; i-- {
		if filterMatchCache[i].key == key {
			res := filterMatchCache[i].result
			filterMatchCacheMu.Unlock()
			return res
		}
	}
	filterMatchCacheMu.Unlock()

	var active, dormant []Thread
	for _, th := range threads {
		// 动态视图不显示子代理，这里同样跳过它们：否则方向键会落在看不见的行上。
		// 休眠会话也不在动态视图中显示。
		if activityView && (isActivityHiddenHelper(th) || th.Dormant) {
			continue
		}
		if projectMatches || strings.Contains(strings.ToLower(th.Title), lowerQuery) {
			if th.Dormant {
				dormant = append(dormant, th)
			} else {
				active = append(active, th)
			}
		}
	}
	if len(dormant) > 1 {
		sidebarDormantSortBuilds.Add(1)
		sort.SliceStable(dormant, func(i, j int) bool {
			return threadActivityTime(dormant[i]).After(threadActivityTime(dormant[j]))
		})
	}
	result := make([]Thread, 0, len(active)+len(dormant))
	result = append(result, active...)
	result = append(result, dormant...)

	filterMatchCacheMu.Lock()
	replaced := false
	for i := range filterMatchCache {
		if filterMatchCache[i].key == key {
			filterMatchCache[i].result = result
			replaced = true
			break
		}
	}
	if !replaced {
		if len(filterMatchCache) >= filterMatchCacheMaxEntries {
			copy(filterMatchCache, filterMatchCache[1:])
			filterMatchCache[len(filterMatchCache)-1] = filterMatchCacheEntry{key: key, result: result}
		} else {
			filterMatchCache = append(filterMatchCache, filterMatchCacheEntry{key: key, result: result})
		}
	}
	filterMatchCacheMu.Unlock()
	return result
}

func splitAndSortProjectThreads(s *chatState, projectID string, topThs []Thread) (activeThs, dormantThs []Thread) {
	if len(topThs) == 0 {
		return nil, nil
	}
	fp := computeThreadsFingerprint(topThs)
	if s != nil {
		sidebarMu.Lock()
		if state := sidebarSearch[s]; state != nil && state.dormantByProj != nil {
			if entry, ok := state.dormantByProj[projectID]; ok && entry.fp == fp {
				sidebarMu.Unlock()
				return entry.active, entry.dormant
			}
		}
		sidebarMu.Unlock()
	}

	for _, th := range topThs {
		if th.Dormant {
			dormantThs = append(dormantThs, th)
		} else {
			activeThs = append(activeThs, th)
		}
	}
	// 已休眠会话按活跃时间（LastUserMessageAt，零值回退 UpdatedAt）倒序排列，与 SortThreads 一致
	if len(dormantThs) > 1 {
		sidebarDormantSortBuilds.Add(1)
		sort.SliceStable(dormantThs, func(i, j int) bool {
			return threadActivityTime(dormantThs[i]).After(threadActivityTime(dormantThs[j]))
		})
	}

	if s != nil {
		sidebarMu.Lock()
		state := sidebarSearch[s]
		if state == nil {
			state = &sidebarSearchState{}
			sidebarSearch[s] = state
		}
		if state.dormantByProj == nil {
			state.dormantByProj = make(map[string]sidebarDormantSplitCache)
		}
		state.dormantByProj[projectID] = sidebarDormantSplitCache{
			fp:      fp,
			active:  activeThs,
			dormant: dormantThs,
		}
		sidebarMu.Unlock()
	}
	return activeThs, dormantThs
}

func computeSidebarSearchResults(
	s *chatState,
	lowerQuery string,
	activityView bool,
	filter sidebarThreadFilter,
	chatsProjID string,
	projects []Project,
	threadsByProj map[string][]Thread,
	now time.Time,
) (matchesByProject map[string][]Thread, chatsMatches []Thread, matchingThreads []Thread, activityGroups []activityGroup) {
	if lowerQuery == "" {
		return nil, nil, nil, nil
	}
	var dayUnix int64
	if activityView {
		dayUnix = startOfLocalDay(now).Unix()
	}
	key := sidebarSearchCacheKey{
		lowerQuery:   lowerQuery,
		activityView: activityView,
		filter:       filter,
		chatsProjID:  chatsProjID,
		projectsFP:   computeProjectsFingerprint(projects),
		threadsFP:    computeThreadsByProjFingerprint(chatsProjID, projects, threadsByProj),
		dayUnix:      dayUnix,
		locale:       i18n.Locale(),
	}
	if s != nil {
		sidebarMu.Lock()
		if state := sidebarSearch[s]; state != nil && state.searchValid && state.searchKey == key {
			matchesByProject = state.cachedMatchesByProject
			chatsMatches = state.cachedChatsMatches
			matchingThreads = state.cachedMatchingThreads
			activityGroups = state.cachedActivityGroups
			sidebarMu.Unlock()
			return matchesByProject, chatsMatches, matchingThreads, activityGroups
		}
		sidebarMu.Unlock()
	}

	matchesByProject = make(map[string][]Thread)
	if chatsProjID != "" {
		chatsMatches = filterMatchingThreads(threadsByProj[chatsProjID], lowerQuery, false, activityView)
		matchingThreads = append(matchingThreads, chatsMatches...)
	}
	for _, p := range projects {
		projectMatches := strings.Contains(strings.ToLower(p.Name), lowerQuery)
		matched := filterMatchingThreads(threadsByProj[p.ID], lowerQuery, projectMatches, activityView)
		if projectMatches || len(matched) > 0 {
			matchesByProject[p.ID] = matched
			matchingThreads = append(matchingThreads, matched...)
		}
	}
	if activityView {
		activityGroups = groupThreadsByActivity(matchingThreads, now)
		matchingThreads = nil
		for _, group := range activityGroups {
			matchingThreads = append(matchingThreads, group.Threads...)
		}
	}
	sidebarSearchCacheBuilds.Add(1)

	if s != nil {
		sidebarMu.Lock()
		state := sidebarSearch[s]
		if state == nil {
			state = &sidebarSearchState{}
			sidebarSearch[s] = state
		}
		state.searchValid = true
		state.searchKey = key
		state.cachedMatchesByProject = matchesByProject
		state.cachedChatsMatches = chatsMatches
		state.cachedMatchingThreads = matchingThreads
		state.cachedActivityGroups = activityGroups
		sidebarMu.Unlock()
	}
	return matchesByProject, chatsMatches, matchingThreads, activityGroups
}

// 侧边栏活跃会话分页参数：默认展示 sidebarThreadPageInit 条，每次「加载更多」追加 sidebarThreadPageStep 条。
const (
	sidebarThreadPageInit = 8  // 每个项目默认展示的活跃会话条数
	sidebarThreadPageStep = 20 // 「加载更多」一次追加的条数
)

// visibleThreadWindow 按 limit 截取要展示的活跃会话，返回可见列表与被隐藏的条数。
// limit<=0 视为默认条数；unlimited（搜索中）或总数不超过 limit 时返回全部。
// selectedID 命中的会话若落在窗口之外，会追加到可见列表末尾，避免当前选中项从侧边栏消失。
func visibleThreadWindow(threads []Thread, limit int, selectedID string, unlimited bool) (visible []Thread, hidden int) {
	if limit <= 0 {
		limit = sidebarThreadPageInit
	}
	if unlimited || len(threads) <= limit {
		return threads, 0
	}
	window := threads[:limit]
	visible = make([]Thread, 0, limit+1)
	visible = append(visible, window...)

	selectedInWindow := false
	for _, th := range window {
		if th.ID == selectedID {
			selectedInWindow = true
			break
		}
	}
	if selectedID != "" && !selectedInWindow {
		for _, th := range threads[limit:] {
			if th.ID == selectedID {
				visible = append(visible, th)
				break
			}
		}
	}
	return visible, len(threads) - len(visible)
}

// projectHoldsSidebarSelection 判断当前选中的会话是否由项目标题行代为显示选中背景：
// 选中会话属于 projectID 且未作为可见行（含子代理与顶部聚焦区）在侧栏渲染时返回 true，
// 保证侧栏任何时刻至多只有一处选中高亮。
func projectHoldsSidebarSelection(
	projectID string,
	selectedID string,
	selectedProjectID string,
	isCollapsed bool,
	renderedInFocusZone bool,
	visibleThreads []Thread,
	dormantThreads []Thread,
	dormantOpen bool,
	beesByParent map[string][]Thread,
) bool {
	if projectID == "" || selectedID == "" || selectedProjectID != projectID || renderedInFocusZone {
		return false
	}
	if isCollapsed {
		return true
	}
	for _, th := range visibleThreads {
		if th.ID == selectedID {
			return false
		}
		for _, bee := range beesByParent[th.ID] {
			if bee.ID == selectedID {
				return false
			}
		}
	}
	if dormantOpen {
		for _, th := range dormantThreads {
			if th.ID == selectedID {
				return false
			}
			for _, bee := range beesByParent[th.ID] {
				if bee.ID == selectedID {
					return false
				}
			}
		}
	}
	return true
}

// threadOriginIcon 返回会话来源类型的指示图标：
// 普通会话返回 nil；分支会话返回 IconGitBranch()；转发会话返回 IconReply()。
func threadOriginIcon(th Thread) *ui.SVG {
	if th.ForkedFromThreadID == "" {
		return nil
	}
	if th.ForkedFromMessageID != "" {
		return IconGitBranch()
	}
	return IconReply()
}

// threadStillBusy 判断会话这一轮是否还没真正结束：主会话自己在跑、后端标记名下子线程
// 还在排队/运行（SwarmBusy），或仍有子代理（Swarm bee）在跑，三者任一为真都不算结束。
// 调用方不得持有 s.mu（内部会取锁读会话列表）。
func (s *chatState) threadStillBusy(th Thread) bool {
	if th.IsRunning || th.SwarmBusy {
		return true
	}
	return s.threadHasRunningBees(th.ID)
}

// hasThreadUnread 判断会话是否存在未读消息。
// 还在忙的会话一律不算未读：子任务/子代理跑完之前不给提示，避免一轮里反复亮灯；
// 全部结束后 HasUnread 仍为真，未读点会照常显示出来。
func (s *chatState) hasThreadUnread(th Thread) bool {
	if !th.HasUnread {
		return false
	}
	return !s.threadStillBusy(th)
}

// renderSidebar 渲染左侧边栏，实现 Liquid Glass 视觉。
var projectPathMissing = func(path string) bool {
	info, err := os.Stat(path)
	return err != nil || !info.IsDir()
}

func refreshProjectPathStatus(s *chatState) {
	iconsOn := projectIconsEnabled(s)
	s.mu.Lock()
	paths := make(map[string]string, len(s.projects))
	for _, p := range s.projects {
		paths[p.ID] = p.Path
	}
	active := s.windowActive.Load()
	changed := len(paths) != len(s.projectPathsChecked) || s.projectPathsChecked == nil
	if !changed {
		for id, path := range paths {
			if old, ok := s.projectPathsChecked[id]; !ok || old != path {
				changed = true
				break
			}
		}
	}
	// 图标开关变化（设置页、恢复默认或远程改配置）也触发一次刷新：开启时查找，关闭时清空缓存。
	refresh := changed || (active && !s.projectPathsWasActive) || iconsOn != s.projectIconsOn
	s.projectPathsWasActive = active
	if !refresh {
		s.mu.Unlock()
		return
	}
	s.projectIconsOn = iconsOn
	s.projectPathsChecked = paths
	s.projectPathCheckSeq++
	seq := s.projectPathCheckSeq
	edits := make(map[string]uint64, len(s.projectIconEdit))
	for id, n := range s.projectIconEdit {
		edits[id] = n
	}
	s.mu.Unlock()
	go func() {
		missing := make(map[string]bool, len(paths))
		for id, path := range paths {
			missing[id] = projectPathMissing(path)
		}
		manual := make(map[string]bool)
		for id := range paths {
			if manualProjectIconFile(id) != "" {
				manual[id] = true
			}
		}
		var icons map[string]ui.ImageSource
		if iconsOn {
			icons = make(map[string]ui.ImageSource, len(paths))
			for id, path := range paths {
				if missing[id] {
					continue
				}
				if src := loadProjectIcon(resolveProjectIconFile(id, path)); src != nil {
					icons[id] = src
				}
			}
		}
		s.mu.Lock()
		if s.projectPathCheckSeq != seq || s.closed {
			s.mu.Unlock()
			return
		}
		s.projectPathsMissing = missing
		// 刷新期间手动改过图标的项目，保留当前缓存，由它自己的重载写入最终结果。
		for id, n := range s.projectIconEdit {
			if edits[id] == n {
				continue
			}
			if s.projectIconManual[id] {
				manual[id] = true
			} else {
				delete(manual, id)
			}
			if icons == nil {
				continue
			}
			if cur, ok := s.projectIcons[id]; ok {
				icons[id] = cur
			} else {
				delete(icons, id)
			}
		}
		s.projectIcons = icons
		s.projectIconManual = manual
		s.mu.Unlock()
		s.invalidate()
	}()
}

func sidebarTopBarHeight(topOffset float32) float32 {
	if topOffset == 0 {
		return HeaderHeight
	}
	return 0
}

type sidebarMetrics struct {
	compact      bool
	rowHeight    float32
	padY         float32
	padX         float32
	folderIndent float32
	projectGap   float32
}

// currentSidebarMetrics 返回侧栏行高与边距指标：行高跟界面密度与文字大小缩放，紧凑模式下再压低行高与缩进。
func currentSidebarMetrics(s *chatState) sidebarMetrics {
	isCompact := false
	if st := getChatSettings(s); st != nil {
		isCompact = st.cfg.Appearance.SidebarCompact
	}
	dens := currentDensity(s)
	rowScale := sidebarScaleFactor()
	m := sidebarMetrics{
		compact:      isCompact,
		rowHeight:    dens.RowH * rowScale,
		padY:         4,
		padX:         dens.PadX,
		folderIndent: FolderIndent,
		projectGap:   GroupGap,
	}
	if isCompact {
		m.rowHeight = DensityCompact.RowH * rowScale
		m.padY = Space1 / 2
		m.padX = DensityCompact.PadX
		m.folderIndent = 10
		m.projectGap = Space2
	}
	return m
}

// sidebarSnapshotBuilds 仅用于测试观测侧栏快照构建次数。
var sidebarSnapshotBuilds atomic.Uint64

type sidebarSnapshotKey struct {
	invalidateGen uint64
	filter        sidebarThreadFilter
	projectOrder  []string
	stewardThread string
	chatsProjID   string
	today         time.Time
	nowMinute     time.Time
}

func (k sidebarSnapshotKey) equal(other sidebarSnapshotKey) bool {
	return k.invalidateGen == other.invalidateGen &&
		k.filter == other.filter &&
		k.stewardThread == other.stewardThread &&
		k.chatsProjID == other.chatsProjID &&
		k.today.Equal(other.today) &&
		k.nowMinute.Equal(other.nowMinute) &&
		slices.Equal(k.projectOrder, other.projectOrder)
}

// sidebarSnapshot 缓存侧栏每帧共用的只读派生数据；仅在 invalidateGen 或关键维度变化时重建。
// 切片与 map 均为只读快照，渲染代码不得原地修改。
type sidebarSnapshot struct {
	key                        sidebarSnapshotKey
	projects                   []Project
	missingPaths               map[string]bool
	projectIcons               map[string]ui.ImageSource
	providers                  []ProviderInfo
	threads                    []Thread
	threadsByProj              map[string][]Thread
	bulkThreadsByProj          map[string][]Thread
	collapsed                  map[string]bool
	projectNames               map[string]string
	draftThreads               map[string]bool
	chatsTopThreads            []Thread
	chatsRecentThreads         []Thread
	chatsEarlierActiveThreads  []Thread
	chatsEarlierDormantThreads []Thread
	chatsBeesByParent          map[string][]Thread
	projTopThreads             map[string][]Thread
	projBeesByParent           map[string]map[string][]Thread
	activityGroups             []activityGroup
	activityMinute             time.Time
	activityLocale             string
	activityCached             bool
}

func composerDraftNonEmpty(d composerDraft) bool {
	return strings.TrimSpace(d.Text) != "" || len(d.Attachments) > 0 || len(d.Snippets) > 0
}

func (s *chatState) buildDraftThreadsLocked() map[string]bool {
	var out map[string]bool
	for tid, d := range s.drafts {
		if tid == "" || !composerDraftNonEmpty(d) {
			continue
		}
		if out == nil {
			out = make(map[string]bool, len(s.drafts)+1)
		}
		out[tid] = true
	}
	if s.selectedThreadID != "" && (strings.TrimSpace(s.draft) != "" || len(s.attachments) > 0 || len(s.snippets) > 0) {
		if out == nil {
			out = make(map[string]bool, 1)
		}
		out[s.selectedThreadID] = true
	}
	return out
}

func (s *chatState) refreshSidebarSnapshotDrafts(snap *sidebarSnapshot) {
	if s == nil || snap == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	matched := 0
	selectedHasDraft := s.selectedThreadID != "" && (strings.TrimSpace(s.draft) != "" || len(s.attachments) > 0 || len(s.snippets) > 0)
	if selectedHasDraft {
		if !snap.draftThreads[s.selectedThreadID] {
			snap.draftThreads = s.buildDraftThreadsLocked()
			return
		}
		matched++
	}
	for tid, d := range s.drafts {
		if tid == "" || !composerDraftNonEmpty(d) {
			continue
		}
		if !snap.draftThreads[tid] {
			snap.draftThreads = s.buildDraftThreadsLocked()
			return
		}
		if !(selectedHasDraft && tid == s.selectedThreadID) {
			matched++
		}
	}
	if matched != len(snap.draftThreads) {
		snap.draftThreads = s.buildDraftThreadsLocked()
	}
}

func (s *chatState) hasDraftThread(threadID string) bool {
	if s == nil || threadID == "" || s.sidebarSnap == nil {
		return false
	}
	return s.sidebarSnap.draftThreads[threadID]
}

func (snap *sidebarSnapshot) ensureActivityGroups(now time.Time) []activityGroup {
	if snap == nil {
		return nil
	}
	minute := now.Truncate(time.Minute)
	loc := i18n.Locale()
	if snap.activityCached && snap.activityMinute.Equal(minute) && snap.activityLocale == loc {
		return snap.activityGroups
	}
	snap.activityGroups = groupThreadsByActivity(snap.threads, now)
	snap.activityMinute = minute
	snap.activityLocale = loc
	snap.activityCached = true
	return snap.activityGroups
}

func (s *chatState) currentSidebarSnapshotKey(now time.Time) sidebarSnapshotKey {
	filter := s.sidebarFilter
	var nowMinute time.Time
	if sidebarFilterActiveWindow(filter) > 0 {
		nowMinute = now.Truncate(time.Minute)
	}
	return sidebarSnapshotKey{
		invalidateGen: s.invalidateGen.Load(),
		filter:        filter,
		projectOrder:  sidebarProjectOrder(s),
		stewardThread: s.stewardThreadID(),
		chatsProjID:   s.chatsProjectID(),
		today:         startOfLocalDay(now),
		nowMinute:     nowMinute,
	}
}

func (s *chatState) sidebarSnapshotForFrame(now time.Time) *sidebarSnapshot {
	key := s.currentSidebarSnapshotKey(now)
	if s.sidebarSnap != nil && s.sidebarSnap.key.equal(key) {
		s.refreshSidebarSnapshotDrafts(s.sidebarSnap)
		return s.sidebarSnap
	}
	snap := s.buildSidebarSnapshot(key, now)
	s.sidebarSnap = snap
	return snap
}

func (s *chatState) buildSidebarSnapshot(key sidebarSnapshotKey, now time.Time) *sidebarSnapshot {
	sidebarSnapshotBuilds.Add(1)

	s.mu.Lock()
	projects := make([]Project, len(s.projects))
	copy(projects, s.projects)
	missingPaths := make(map[string]bool, len(s.projectPathsMissing))
	for id, missing := range s.projectPathsMissing {
		missingPaths[id] = missing
	}
	projectIcons := make(map[string]ui.ImageSource, len(s.projectIcons))
	for id, src := range s.projectIcons {
		projectIcons[id] = src
	}

	providers := make([]ProviderInfo, len(s.providers))
	copy(providers, s.providers)

	threads := withoutProvisional(s.threads)

	threadsByProj := make(map[string][]Thread, len(s.threadsByProj))
	for pid, list := range s.threadsByProj {
		threadsByProj[pid] = withoutProvisional(list)
	}

	collapsed := make(map[string]bool, len(s.collapsedProj))
	for pid, col := range s.collapsedProj {
		collapsed[pid] = col
	}
	draftThreads := s.buildDraftThreadsLocked()
	s.mu.Unlock()

	// 总管 feed 已经在侧栏顶部单独成段：它的会话与所在项目不再在项目树、动态视图里重复出现。
	// 内置对话项目也已在侧栏顶部单独成段，不出现在项目树里。
	// 这里只过滤本地副本，不改 s.projects / s.threads 本身。
	if key.stewardThread != "" {
		projects, threads, threadsByProj = withoutStewardThread(key.stewardThread, projects, threads, threadsByProj)
	}
	if key.chatsProjID != "" {
		projects = withoutProjects(projects, key.chatsProjID)
	}

	// 「对话」段标题行的过滤条件作用于整个侧栏会话列表：普通项目、动态视图与搜索命中
	// 都按同一个条件收窄，避免筛选器只影响一个常年为空的段。
	// bulkThreadsByProj 保留过滤前的会话，项目右键菜单的批量操作仍覆盖项目全部会话。
	bulkThreadsByProj := threadsByProj
	threadsByProj = attachCrossProjectBees(threadsByProj)
	if key.filter != sidebarFilterAll {
		threads = s.filterSidebarThreads(threads, key.filter, now, s.threadStillBusy)
		filteredByProj := make(map[string][]Thread, len(threadsByProj))
		for pid, list := range threadsByProj {
			filteredByProj[pid] = s.filterSidebarThreads(list, key.filter, now, s.threadStillBusy)
		}
		threadsByProj = filteredByProj
	}

	// 按保存的项目顺序渲染，未在顺序中的项目按原顺序追加到末尾。
	projects = applyProjectOrder(projects, key.projectOrder)
	// 项目按“内部会话的最后用户消息时间”倒序：手拖顺序只作为同活跃时间与空项目的稳定兜底，
	// 不再主导项目的前后位置。
	projects = SortProjectsByActivity(projects, threadsByProj)
	projectNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projectNames[p.ID] = p.Name
	}

	var chatsTopThreads []Thread
	var chatsRecentThreads []Thread
	var chatsEarlierActiveThreads []Thread
	var chatsEarlierDormantThreads []Thread
	var chatsBeesByParent map[string][]Thread
	if key.chatsProjID != "" {
		chatsTopThreads, chatsBeesByParent = GroupThreadsByParent(threadsByProj[key.chatsProjID])
		chatsTopThreads = SortThreads(chatsTopThreads)
		chatsRecentThreads, chatsEarlierActiveThreads, chatsEarlierDormantThreads = splitChatsThreadsByDay(chatsTopThreads, key.today)
	}
	projTopThreads := make(map[string][]Thread, len(projects))
	projBeesByParent := make(map[string]map[string][]Thread, len(projects))
	for _, p := range projects {
		topThs, beesMap := GroupThreadsByParent(threadsByProj[p.ID])
		projTopThreads[p.ID] = topThs
		projBeesByParent[p.ID] = beesMap
	}

	return &sidebarSnapshot{
		key:                        key,
		projects:                   projects,
		missingPaths:               missingPaths,
		projectIcons:               projectIcons,
		providers:                  providers,
		threads:                    threads,
		threadsByProj:              threadsByProj,
		bulkThreadsByProj:          bulkThreadsByProj,
		collapsed:                  collapsed,
		projectNames:               projectNames,
		draftThreads:               draftThreads,
		chatsTopThreads:            chatsTopThreads,
		chatsRecentThreads:         chatsRecentThreads,
		chatsEarlierActiveThreads:  chatsEarlierActiveThreads,
		chatsEarlierDormantThreads: chatsEarlierDormantThreads,
		chatsBeesByParent:          chatsBeesByParent,
		projTopThreads:             projTopThreads,
		projBeesByParent:           projBeesByParent,
	}
}

// splitChatsThreadsByDay 把已排序的临时会话顶层列表拆为平铺区（recent）、
// 折叠区非休眠（earlierActive）与折叠区已休眠（earlierDormant），
// 保持原顺序，不做排序。
func splitChatsThreadsByDay(topThs []Thread, today time.Time) (recent, earlierActive, earlierDormant []Thread) {
	if len(topThs) == 0 {
		return nil, nil, nil
	}
	for _, th := range topThs {
		if th.Dormant {
			earlierDormant = append(earlierDormant, th)
			continue
		}
		at := threadActivityTime(th)
		if th.Pinned || at.IsZero() || !at.Before(today) {
			recent = append(recent, th)
			continue
		}
		earlierActive = append(earlierActive, th)
	}
	return recent, earlierActive, earlierDormant
}

// filterOutFocusZone 剔除已进入顶部聚焦区的会话，未命中任何聚焦会话时直接返回原切片。
func filterOutFocusZone(ths []Thread, stateGroups map[string]sidebarStateGroup) []Thread {
	if len(ths) == 0 || len(stateGroups) == 0 {
		return ths
	}
	hasFocused := false
	for _, th := range ths {
		if stateGroups[th.ID] != sidebarStateGroupNone {
			hasFocused = true
			break
		}
	}
	if !hasFocused {
		return ths
	}
	out := make([]Thread, 0, len(ths))
	for _, th := range ths {
		if stateGroups[th.ID] == sidebarStateGroupNone {
			out = append(out, th)
		}
	}
	return out
}

// renderSidebarFoldRow 渲染侧栏内的次级折叠行（如「已休眠会话（N）」「更早（N）」）。
func renderSidebarFoldRow(m sidebarMetrics, key, label, accessibleLabel string, open bool, onToggle func()) {
	secondaryText := ThemeSecondaryText()
	hoverBg := ThemeHover()

	// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
	row := ui.Row().Key(key).
		Style(ui.Style{Height: style.Px(m.rowHeight), Padding: style.Pad(
			m.padY, m.padX), Margin: style.Pad(

			1, ListInset, 1, ListInset+m.folderIndent), Gap: Space2, Align: style.Center, Radius: RowCornerRadius}).
		Label(accessibleLabel).
		Focusable().
		KeepFocus()

	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(hoverBg)
	}
	focusRing(row)

	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if row.Clicked() && onToggle != nil {
		onToggle()
	}

	row.Children(func() {
		chevronIcon := IconChevronRight()
		if open {
			chevronIcon = IconChevronDown()
		}
		ui.Icon(chevronIcon).
			Style(ui.Style{Width: 10, Height: 10, TextColor: secondaryText})

		ui.Text(label).
			Style(ui.Style{FontSize: sidebarFont(FontSizeDormantTitle), TextColor: secondaryText, Grow: 1, MaxLines: 1})
	})
}

// renderSidebarThreadLimitBar 渲染超过默认展示条数时的「加载更多」「收起」操作栏。
func renderSidebarThreadLimitBar(s *chatState, m sidebarMetrics, projectID string, threadLimit, hiddenThs int) {
	// 分页栏文字左边缘要与会话标题文字对齐：会话行是「状态图标 14 + Gap 8」之后再放标题
	// （见 renderSidebarThreadRow），这里把同样的偏移追加到左内边距上。
	limitBar := ui.Row().Key("thread-limit-" + projectID).
		Style(ui.Style{Height: style.Px(m.rowHeight), Padding: style.Pad(
			m.padY, m.padX+sidebarThreadTitleOffset), Margin: style.Pad(

			1, ListInset, 1, ListInset+m.folderIndent), Gap: Space4, Align: style.Center, Radius: RowCornerRadius})

	limitBar.Children(func() {
		barButton := func(key, label string, onClick func()) {
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:    label,
				Label:   label,
				Variant: ButtonGhost,
				Size:    ControlXS,
				OnClick: onClick,
			})
		}

		// 还有没展示的会话：只给一个「加载更多」
		if hiddenThs > 0 {
			barButton("thread-more-"+projectID, locale.T("sideSidebarLoadMore"), func() {
				s.mu.Lock()
				if s.visibleThreadsProj == nil {
					s.visibleThreadsProj = make(map[string]int)
				}
				s.visibleThreadsProj[projectID] = threadLimit + sidebarThreadPageStep
				s.threadPageEnterProj = projectID
				s.threadPageEnterAt = time.Now()
				s.mu.Unlock()
				s.invalidate()
			})
		}

		// 已展开过（展示条数超过默认值）时在「加载更多」右侧提供「收起」，全部显示完只剩它
		if threadLimit > sidebarThreadPageInit {
			barButton("thread-fold-"+projectID, locale.T("sideSidebarCollapse"), func() {
				s.mu.Lock()
				delete(s.visibleThreadsProj, projectID)
				s.mu.Unlock()
				s.invalidate()
			})
		}
	})
}

// appendSidebarBulkMenuItems 向项目或临时会话标题行的右键菜单追加批量整理与撤销菜单项。
func appendSidebarBulkMenuItems(m *ui.Menu, s *chatState, projectID string, allThs []Thread) {
	// 整理会话…
	if m.Item(locale.T("sideBulkMenuOrganize")).Chosen() {
		s.mu.Lock()
		s.bulkPopoverProjectID = projectID
		s.bulkRangeDays = 7
		s.bulkIncludePinned = false
		s.bulkIncludeDormant = false
		s.mu.Unlock()
		s.invalidate()
	}

	// 收集该项目内未读会话与已休眠未归档会话。
	// 这里按原始 HasUnread 收集：仍在跑的会话界面上虽不显示未读点
	// （见 hasThreadUnread），用户主动点「全部标记为已读」时也应一并清掉，
	// 否则忙完后又冒出一个没人点过的未读点。
	var unreadIDs []string
	var dormantIDs []string
	for _, th := range allThs {
		if th.HasUnread {
			unreadIDs = append(unreadIDs, th.ID)
		}
		if th.Dormant && !th.IsRunning && !th.SwarmBusy {
			dormantIDs = append(dormantIDs, th.ID)
		}
	}

	if len(unreadIDs) > 0 {
		if m.Item(locale.T("sideBulkMenuMarkAllRead")).Chosen() {
			s.bulkMarkRead(projectID, unreadIDs)
		}
	}

	if len(dormantIDs) > 0 {
		archiveLabel := locale.T("sideBulkMenuArchiveDormant", "count", len(dormantIDs))
		if m.Item(archiveLabel).Chosen() {
			s.bulkArchive(projectID, dormantIDs)
		}
	}

	// 右键菜单在 lastBulk 有效期内追加撤销菜单项
	s.mu.Lock()
	lb := s.lastBulk
	s.mu.Unlock()
	if lb != nil && lb.projectID == projectID && time.Since(lb.at) <= 10*time.Second {
		var undoTitle string
		switch lb.kind {
		case "archive":
			undoTitle = locale.T("sideBulkUndoArchive", "count", lb.count)
		case "dormant":
			undoTitle = locale.T("sideBulkUndoDormant", "count", lb.count)
		default:
			undoTitle = locale.T("sideBulkUndoRead", "count", lb.count)
		}
		if m.Item(undoTitle).Chosen() {
			s.undoLastBulk()
		}
	}
}

// mountSidebarBulkPopover 挂载整理会话浮窗 Popover 并锚定在标题行上。
func mountSidebarBulkPopover(s *chatState, anchor ui.Element, projectID string) {
	s.mu.Lock()
	wasBulkPopoverOpen := s.bulkPopoverProjectID == projectID
	s.mu.Unlock()
	bulkPopoverOpen := wasBulkPopoverOpen
	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(anchor, &bulkPopoverOpen, func() {
		s.mu.Lock()
		if s.bulkPopoverProjectID == projectID {
			s.bulkPopoverProjectID = ""
		}
		s.mu.Unlock()
	}, func() {
		renderBulkPopover(s, projectID)
	})
	if bulkPopoverOpen != wasBulkPopoverOpen {
		s.mu.Lock()
		if s.bulkPopoverProjectID == projectID {
			s.bulkPopoverProjectID = ""
		}
		s.mu.Unlock()
	}
}

// mergeProjectSwarmStateBees 把当前选中 Lead 会话在 SwarmState 里尚未来得及写入列表的新派子代理合并进来，
// 仅在命中该项目的 Lead 时浅拷贝映射，避免改写只读快照。
func mergeProjectSwarmStateBees(s *chatState, projectID, selectedID string, topThs []Thread, beesByParent map[string][]Thread) ([]Thread, map[string][]Thread) {
	if s == nil {
		return topThs, beesByParent
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return topThs, beesByParent
	}
	swarmPanelMu.Lock()
	st := hp.state
	swarmPanelMu.Unlock()
	leadID := st.LeadThreadID
	if leadID == "" {
		leadID = selectedID
	}
	if leadID == "" || len(st.Bees) == 0 {
		return topThs, beesByParent
	}
	leadInProj := len(beesByParent[leadID]) > 0
	if !leadInProj {
		for _, th := range topThs {
			if th.ID == leadID {
				leadInProj = true
				break
			}
		}
	}
	if !leadInProj {
		return topThs, beesByParent
	}
	clonedBees := make(map[string][]Thread, len(beesByParent)+1)
	for k, v := range beesByParent {
		clonedBees[k] = v
	}
	clonedBees[leadID] = MergeSwarmStateBees(beesByParent[leadID], st.Bees, leadID, projectID)
	beeIDSet := make(map[string]bool, len(st.Bees))
	for _, h := range st.Bees {
		beeIDSet[h.ThreadID] = true
	}
	cleanTop := make([]Thread, 0, len(topThs))
	for _, th := range topThs {
		if !beeIDSet[th.ID] {
			cleanTop = append(cleanTop, th)
		}
	}
	return cleanTop, clonedBees
}

func renderSidebar(s *chatState) {
	c := ui.Current()
	sidebarMu.Lock()
	if state := sidebarSearch[s]; state != nil {
		state.visible = nil
	} else {
		sidebarSearch[s] = &sidebarSearchState{}
	}
	sidebarMu.Unlock()
	if win := s.currentWindow(); win != nil {
		s.mu.Lock()
		install := !s.projectPathFocusHook
		s.projectPathFocusHook = true
		s.mu.Unlock()
		if install {
			win.OnFocus(func() {
				s.mu.Lock()
				s.projectPathsChecked = nil
				s.mu.Unlock()
				refreshProjectPathStatus(s)
			})
		}
	}
	refreshProjectPathStatus(s)
	// 状态分组闩锁按帧工作：先清空本帧的悬停标记，侧栏渲染结束后再固化
	// 「指针是否还在列表内」，并在指针刚离开、还有会话待归位时再请求一帧完成归位。
	// defer 也覆盖搜索无结果等提前返回的分支。
	sidebarStateGroupLatchState.beginFrame()
	defer func() {
		if sidebarStateGroupLatchState.endFrame() {
			s.invalidate()
		}
	}()

	// 侧栏每帧要对每个会话多次判定忙碌，逐次全表扫描在几千个会话时是 O(N²)，会卡死主线程，
	// 所以每帧只算一次，本帧内的所有判定复用同一份结果。
	s.beeBusyFrame = s.computeRunningBeeParents()
	defer func() { s.beeBusyFrame = nil }()

	primaryText := ThemePrimaryText()
	secondaryText := ThemeSecondaryText()
	hoverBg := ThemeHover()

	s.mu.Lock()
	selectedID := s.selectedThreadID
	selectedProjectID := ""
	if selectedID != "" {
		for _, th := range s.threads {
			if th.ID == selectedID {
				selectedProjectID = th.ProjectID
				break
			}
		}
		if selectedProjectID == "" {
			for pid, list := range s.threadsByProj {
				for _, th := range list {
					if th.ID == selectedID {
						selectedProjectID = th.ProjectID
						if selectedProjectID == "" {
							selectedProjectID = pid
						}
						break
					}
				}
				if selectedProjectID != "" {
					break
				}
			}
		}
	}
	if s.newThreadProvider == "" {
		s.newThreadProvider = defaultNewThreadProvider(s.providers, newThreadProviderContext{threads: s.threads, stewardThreadID: s.stewardThreadID()})
	}
	s.mu.Unlock()

	now := sidebarProjectNow()
	snap := s.sidebarSnapshotForFrame(now)
	projects := snap.projects
	missingPaths := snap.missingPaths
	projectIcons := snap.projectIcons
	showProjectIcons := projectIconsEnabled(s)
	providers := snap.providers
	threads := snap.threads
	threadsByProj := snap.threadsByProj
	bulkThreadsByProj := snap.bulkThreadsByProj
	collapsed := snap.collapsed
	projectNames := snap.projectNames
	chatsProjID := snap.key.chatsProjID
	filter := snap.key.filter

	searchQueryPtr := getSearchQuery(s)
	searchQuery := ""
	if searchQueryPtr != nil {
		searchQuery = strings.TrimSpace(*searchQueryPtr)
	}
	lowerQuery := strings.ToLower(searchQuery)

	activityView := s.activityViewEnabled()
	focusZoneActive := lowerQuery == "" && filter == sidebarFilterAll && !activityView
	matchesByProject, chatsMatches, matchingThreads, searchActivityGroups := computeSidebarSearchResults(
		s, lowerQuery, activityView, filter, chatsProjID, projects, threadsByProj, now,
	)

	// 聚焦区拆分：仅在无搜索、过滤「全部」且非动态视图时启用；
	// 整帧把「对话」段与全部项目的顶层活跃会话交给全局闩锁切分一次，聚焦区与下方列表共用同一份结果。
	var stateGroups map[string]sidebarStateGroup
	var needsYouAll []Thread
	var focusThreadProjID map[string]string
	var resolvedTopByProj map[string][]Thread
	var resolvedBeesByProj map[string]map[string][]Thread
	selectedInFocusZone := false
	if focusZoneActive {
		var frameActive []Thread
		focusThreadProjID = make(map[string]string)
		resolvedTopByProj = make(map[string][]Thread, len(projects)+1)
		resolvedBeesByProj = make(map[string]map[string][]Thread, len(projects)+1)

		if chatsProjID != "" {
			cTop, cBees := mergeProjectSwarmStateBees(s, chatsProjID, selectedID, snap.chatsTopThreads, snap.chatsBeesByParent)
			resolvedTopByProj[chatsProjID] = cTop
			resolvedBeesByProj[chatsProjID] = cBees
			for _, th := range cTop {
				if !th.Dormant {
					frameActive = append(frameActive, th)
					focusThreadProjID[th.ID] = chatsProjID
				}
			}
		}
		for _, p := range projects {
			pTop, pBees := mergeProjectSwarmStateBees(s, p.ID, selectedID, snap.projTopThreads[p.ID], snap.projBeesByParent[p.ID])
			resolvedTopByProj[p.ID] = pTop
			resolvedBeesByProj[p.ID] = pBees
			for _, th := range pTop {
				if !th.Dormant {
					frameActive = append(frameActive, th)
					focusThreadProjID[th.ID] = p.ID
				}
			}
		}

		needsYouAll, _ = sidebarStateGroupLatchState.split(frameActive)
		stateGroups = make(map[string]sidebarStateGroup, len(needsYouAll))
		for _, th := range needsYouAll {
			stateGroups[th.ID] = sidebarStateGroupNeedsYou
			if selectedID != "" && !selectedInFocusZone {
				if th.ID == selectedID {
					selectedInFocusZone = true
					continue
				}
				pid := focusThreadProjID[th.ID]
				if pid == "" {
					pid = th.ProjectID
				}
				for _, bee := range resolvedBeesByProj[pid][th.ID] {
					if bee.ID == selectedID {
						selectedInFocusZone = true
						break
					}
				}
			}
		}
	} else {
		// 回落态（搜索/过滤/动态视图）：清空归属表，退出回落态后不沿用旧归属。
		sidebarStateGroupLatchState.split(nil)
	}

	ui.Column().Key("sidebar-column").Style(ui.Style{Width: style.Fill, Height: style.Fill, Background: ThemeSidebarBg()}).Children(func() {
		// 1. 顶部避让系统窗口按钮：macOS 在交通灯占位基础上额外加 Space2 留白，Windows 按钮在右侧，占位为 0。
		topOffset := titleBarTopOffset()
		padHeight := topOffset
		if topOffset > 0 {
			padHeight = topOffset + Space2
		}
		ui.Box().Key("traffic-light-pad").Style(ui.Style{Height: style.Px(padHeight)}).DragWindow()

		// 2. 顶部工具栏：搜索输入框占满整行，内部右侧嵌入过滤与动态视图按钮，行内空白处仍能拖动窗口。
		topBar := ui.Row().Key("sidebar-top-bar").
			DragWindow().
			Style(ui.Style{Padding: style.Pad(Space1, ListInset, Space1, ListInset), Gap: Space2, Align: style.Center})
		if height := sidebarTopBarHeight(topOffset); height > 0 {
			// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			topBar.Height(height)
		}
		topBar.Children(func() {
			searchFocused := false
			s.mu.Lock()
			if s.searchFocusInput {
				searchFocused = true
				s.searchFocusInput = false
			}
			if len(matchingThreads) == 0 {
				s.searchHighlightIndex = 0
			} else if s.searchHighlightIndex >= len(matchingThreads) {
				s.searchHighlightIndex = len(matchingThreads) - 1
			} else if s.searchHighlightIndex < 0 {
				s.searchHighlightIndex = 0
			}
			s.mu.Unlock()

			// 搜索输入框（根据标题即时过滤，上下键移动高亮，回车打开会话）；
			// 右侧内嵌过滤与动态视图按钮，搜索框占满整行。
			// TODO(mygo 1.0): SearchField no longer takes a context: give the key to the element it makes with .Key
			SearchField(TextFieldProps{
				Value:       searchQueryPtr,
				Placeholder: locale.T("sideSidebarSearchPlaceholder"),
				Label:       locale.T("sideSidebarSearchPlaceholder"),
				Clearable:   true,
				Focused:     searchFocused,
				OnChange: func(val string) {
					s.mu.Lock()
					s.searchHighlightIndex = 0
					s.mu.Unlock()
					s.invalidate()
				},
				// 上下键移动高亮，回车打开高亮会话。
				OnKeyDown: func(k ui.TextKey) bool {
					return s.handleSearchKey(k, matchingThreads)
				},
				Trailing: func() {
					// 过滤入口固定放在搜索框内右侧、动态视图开关旁，保证任意视图下过滤状态都可见、可清除。
					renderSidebarFilterControl(s)
					// 动态视图开关：铃铛图标按钮（开启时用强调色高亮底），与 ⌥⌘U 共用入口
					activityOn := s.activityViewEnabled()
					activityTip := locale.T("sideActivityEnableTip", "keys", shortcutDisplay("⌥⌘U"))
					if activityOn {
						activityTip = locale.T("sideActivityDisableTip", "keys", shortcutDisplay("⌥⌘U"))
					}
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{
						Icon:    IconBell(),
						Size:    ControlXS,
						Variant: ButtonGhost,
						Label:   activityTip,
						Active:  activityOn,
						OnClick: func() {
							s.toggleActivityView()
						},
					})
				},
			}).Style(ui.Style{Grow: 1}).Label(locale.T("sideSidebarSearchBoxLabel"))
		})

		// 回落态（搜索/过滤/动态视图）没有顶部聚焦区，总管段留在列表上方保持可达；
		// 启用聚焦区时总管行作为聚焦区第一行渲染在滚动区顶部。
		if !focusZoneActive {
			renderSidebarStewardSection(s)
		}

		// 3. 聚焦区 + 项目与会话列表
		ui.ScrollView().Key("sidebar-projects-list").Style(ui.Style{Grow: 1}).Children(func() {
			m := currentSidebarMetrics(s)
			isCompact := m.compact
			threadRowHeight := m.rowHeight
			threadPadY := m.padY
			threadPadX := m.padX
			folderIndent := m.folderIndent
			projectGap := m.projectGap

			// 搜索词非空且项目与会话全部未命中时，列表区居中显示「无结果」卡片。
			// 过滤条件可能把命中的会话全部收窄掉，此时同样只显示「无结果」。
			noMatch := len(matchesByProject) == 0 && len(chatsMatches) == 0
			if filter != sidebarFilterAll {
				noMatch = len(matchingThreads) == 0 && len(chatsMatches) == 0
			}
			if lowerQuery != "" && noMatch {
				renderSidebarNoResultsCard()
				return
			}

			// 动态视图：不渲染项目树，按最后活跃时间分组平铺全部会话；搜索词非空时按标题过滤。
			if activityView {
				if lowerQuery != "" {
					groups := searchActivityGroups
					if len(groups) == 0 && len(chatsMatches) == 0 {
						renderSidebarNoResultsCard()
						return
					}
					for gi, group := range groups {
						title := group.Title
						if group.TitleKey != "" {
							title = locale.T(group.TitleKey)
						}
						keyID := group.TitleKey
						if keyID == "" {
							keyID = title
						}
						renderActivityGroupHeader(title, keyID, gi == 0, threadPadX)
						for _, th := range group.Threads {
							renderSidebarThreadRow(s, sidebarThreadRowOptions{
								projectID: th.ProjectID, thread: th, selected: th.ID == selectedID,
								highlighted: s.searchHighlightIndex >= 0 && s.searchHighlightIndex < len(matchingThreads) && matchingThreads[s.searchHighlightIndex].ID == th.ID,
								rowHeight:   threadRowHeight, padY: threadPadY, padX: threadPadX,
								compact: isCompact, providers: providers, projectName: projectNames[th.ProjectID],
							})
						}
					}
					return
				}
				renderActivityThreadList(s, sidebarActivityListOptions{
					threads:         threads,
					groups:          snap.ensureActivityGroups(now),
					groupsCached:    true,
					projectNames:    projectNames,
					providers:       providers,
					selectedID:      selectedID,
					matchingThreads: matchingThreads,
					highlightIndex:  s.searchHighlightIndex,
					query:           lowerQuery,
					rowHeight:       threadRowHeight,
					padY:            threadPadY,
					padX:            threadPadX,
					compact:         isCompact,
				})
				return
			}

			if focusZoneActive {
				renderSidebarFocusZone(s, sidebarFocusZoneOptions{
					needsYou:     needsYouAll,
					threadProjID: focusThreadProjID,
					beesByProj:   resolvedBeesByProj,
					projectNames: projectNames,
					providers:    providers,
					selectedID:   selectedID,
					rowHeight:    threadRowHeight,
					padY:         threadPadY,
					padX:         threadPadX,
					compact:      isCompact,
				})
			}

			if lowerQuery == "" {
				renderSidebarChatsSection(s, snap, selectedID, nil, focusZoneActive, stateGroups, resolvedTopByProj[chatsProjID], resolvedBeesByProj[chatsProjID])
			} else if len(chatsMatches) > 0 {
				renderSidebarChatsSection(s, snap, selectedID, chatsMatches, false, nil, nil, nil)
			}

			if len(projects) == 0 {
				if lowerQuery == "" {
					EmptyState(EmptyStateProps{Title: locale.T("sideSidebarNoProjects"), Compact: true}).Style(ui.Style{Padding: style.Pad(Space5, Space5)})
				}
				return
			}

			renderProjectBlock := func(pVal Project) bool {
				isCollapsed := collapsed[pVal.ID] && lowerQuery == ""
				// allThs 保留过滤前的会话，项目菜单的批量操作仍覆盖全部会话。
				allThs := bulkThreadsByProj[pVal.ID]
				ths := threadsByProj[pVal.ID]
				if lowerQuery != "" {
					var ok bool
					ths, ok = matchesByProject[pVal.ID]
					if !ok {
						return false
					}
				}
				// 过滤后没有命中会话的项目不再占位；关闭过滤时空项目仍保留，方便直接新建会话。
				if filter != sidebarFilterAll && len(ths) == 0 {
					return false
				}

				// 折叠状态下项目内有非休眠会话仍在运行时，用点阵运行图标替换文件夹图标（在不持锁处判定一次）。
				projectRunning := false
				if isCollapsed {
					for _, th := range ths {
						if !th.Dormant && s.threadStillBusy(th) {
							projectRunning = true
							break
						}
					}
				}

				type projectBodyData struct {
					ready                  bool
					beesByParent           map[string][]Thread
					allBeesByParent        map[string][]Thread
					hiddenBeeCountByParent map[string]int
					activeThs              []Thread
					dormantThs             []Thread
					restThs                []Thread
					threadLimit            int
					pageEnter              bool
					visibleThs             []Thread
					hiddenThs              int
					isDormantOpen          bool
				}
				var body projectBodyData
				prepareBody := func() {
					if body.ready {
						return
					}
					body.ready = true
					var topThs []Thread
					var rawBees map[string][]Thread
					if lowerQuery != "" {
						topThs, rawBees = ths, nil
					} else if focusZoneActive {
						topThs = resolvedTopByProj[pVal.ID]
						rawBees = resolvedBeesByProj[pVal.ID]
					} else {
						topThs, rawBees = mergeProjectSwarmStateBees(s, pVal.ID, selectedID, snap.projTopThreads[pVal.ID], snap.projBeesByParent[pVal.ID])
					}
					body.beesByParent, body.allBeesByParent, body.hiddenBeeCountByParent = filterSidebarBeesForAutoHide(s, rawBees, selectedID)
					body.activeThs, body.dormantThs = splitAndSortProjectThreads(s, pVal.ID, topThs)
					body.restThs = body.activeThs
					if focusZoneActive && len(stateGroups) > 0 {
						body.restThs = make([]Thread, 0, len(body.activeThs))
						for _, th := range body.activeThs {
							if stateGroups[th.ID] == sidebarStateGroupNone {
								body.restThs = append(body.restThs, th)
							}
						}
					}
					s.mu.Lock()
					body.threadLimit = s.visibleThreadsProj[pVal.ID]
					body.pageEnter = s.threadPageEnterProj == pVal.ID &&
						!s.threadPageEnterAt.IsZero() &&
						time.Since(s.threadPageEnterAt) < 2*DurBase
					if len(body.dormantThs) > 0 {
						body.isDormantOpen = s.expandedDormantProj[pVal.ID] || lowerQuery != ""
					}
					s.mu.Unlock()
					if body.threadLimit <= 0 {
						body.threadLimit = sidebarThreadPageInit
					}
					body.visibleThs, body.hiddenThs = visibleThreadWindow(body.restThs, body.threadLimit, selectedID, lowerQuery != "")
				}

				projectHoldsSelection := false
				if selectedID != "" && selectedProjectID == pVal.ID && !selectedInFocusZone {
					if !isCollapsed {
						prepareBody()
					}
					projectHoldsSelection = projectHoldsSidebarSelection(
						pVal.ID,
						selectedID,
						selectedProjectID,
						isCollapsed,
						selectedInFocusZone,
						body.visibleThs,
						body.dormantThs,
						body.isDormantOpen,
						body.beesByParent,
					)
				}

				// 项目标题行：文件夹图标 + 名称（13 号 medium），右侧是会话数与“+”图标按钮
				headerRow := ui.Row().Key("proj-header-" + pVal.ID).
					Style(ui.Style{Height: style.Px(threadRowHeight), Padding: style.Pad(
						0, threadPadX), Margin: style.Pad(

						1, ListInset, 1, ListInset), Radius: RowCornerRadius, Align: style.Center})

				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if projectHoldsSelection {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					headerRow.Background(ThemeSelected())
				} else if headerRow.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					headerRow.Background(ThemeOverlayHover())
				}

				headerRow.ContextMenu(func(m *ui.Menu) {
					if m.Item(locale.T("sideProjNewChat")).Chosen() {
						s.closeWorkspace()
						s.createThread(pVal.ID)
					}
					if m.Item(locale.T("sideProjNewChatInWorktree")).Chosen() {
						s.closeWorkspace()
						s.createThreadInWorktree(pVal.ID)
					}
					if m.Item(locale.T("sideProjWorktreeManageMenu")).Chosen() {
						s.openWorktreeManage(pVal.ID, pVal.Path)
					}
					// 外部应用唤起：默认编辑器取打开方式列表首位可用应用，终端读 General.TerminalShell。
					if m.Item(locale.T("sideProjOpenInEditor")).Chosen() {
						openInDefaultEditor(s, pVal.Path)
					}
					if m.Item(locale.T("sideProjOpenInTerminal")).Chosen() {
						if err := openDirInExternalTerminal(pVal.Path, getTerminalConfiguredShell(s)); err != nil {
							s.setToast(locale.T("sideProjOpenTerminalFailed", "err", err.Error()))
						}
					}
					if m.Item(revealInFileManagerLabel()).Chosen() {
						if pVal.Path != "" {
							mygo.Shell.ShowItemInFolder(pVal.Path)
						}
					}
					if m.Item(locale.T("sideProjCopyPath")).Chosen() {
						c.WriteClipboard(pVal.Path)
						s.setToast(locale.T("sideProjCopiedPath"))
					}
					m.Separator()
					if m.Item(locale.T("sideProjSettings")).Chosen() {
						openProjectSettings(s, pVal.ID)
					}

					appendSidebarBulkMenuItems(m, s, pVal.ID, allThs)

					m.Separator()
					if m.Item(locale.T("sideProjRemoveFromSidebar")).Chosen() {
						// E-01：删除前确认关闭时跳过确认框，直接移除。
						if confirmBeforeDeleting(s) {
							s.openRemoveProjectModal(pVal.ID, pVal.Name)
						} else {
							s.removeProjectNow(pVal.ID)
						}
					}

					// 项目激活状态切换；有覆盖时提供恢复全局默认的入口。
					m.Separator()
					if isProjectActive(s, pVal.ID) {
						if m.Item(locale.T("sideProjDeactivate")).Chosen() {
							setProjectActive(s, pVal.ID, false)
						}
					} else {
						if m.Item(locale.T("sideProjActivate")).Chosen() {
							setProjectActive(s, pVal.ID, true)
						}
					}
					if hasProjectActivationOverride(s, pVal.ID) {
						if m.Item(locale.T("sideProjFollowGlobal")).Chosen() {
							clearProjectActivationOverride(s, pVal.ID)
						}
					}
				})

				mountSidebarBulkPopover(s, headerRow, pVal.ID)

				headerRow.Children(func() {
					projToggleLabel := locale.T("sideProjExpand")
					if !isCollapsed {
						projToggleLabel = locale.T("sideProjCollapse")
					}
					if projName := pVal.Name; projName != "" {
						if isCollapsed {
							projToggleLabel = locale.T("sideProjExpandNamed", "name", projName)
						} else {
							projToggleLabel = locale.T("sideProjCollapseNamed", "name", projName)
						}
					}
					// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
					titleArea := ui.Row().Key("proj-toggle-" + pVal.ID).
						Style(ui.Style{Align: style.Center, Grow: 1, Gap: Space3, Radius: RadiusXS}).
						Label(projToggleLabel).
						Focusable().
						KeepFocus()
					if projectHoldsSelection {
						titleArea.Current(ui.CurrentItem)
					}
					focusRing(titleArea)

					// 标题区悬停显示项目绝对路径
					if missingPaths[pVal.ID] {
						titleArea.Tooltip(locale.T("sideProjMissingPathTip", "path", pVal.Path))
					} else if pVal.Path != "" {
						titleArea.Tooltip(pVal.Path)
					}

					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if titleArea.Clicked() && lowerQuery == "" {
						s.mu.Lock()
						if s.collapsedProj == nil {
							s.collapsedProj = make(map[string]bool)
						}
						s.collapsedProj[pVal.ID] = !isCollapsed
						s.mu.Unlock()
						s.invalidate()
					}

					titleArea.Children(func() {
						// 停用的项目用半透明次要色弱化文件夹图标与名称；会话仍正常列出。
						projectActive := isProjectActive(s, pVal.ID)
						iconColor := secondaryText
						nameColor := primaryText
						if missingPaths[pVal.ID] {
							nameColor = secondaryText
						}
						if !projectActive {
							iconColor = secondaryText.Alpha(0.5)
							nameColor = secondaryText.Alpha(0.5)
						}

						// 文件夹图标：折叠且有非休眠运行中会话时显示点阵运行图标，保持 12×12 尺寸不变。
						if projectRunning {
							renderRunningGlyph("proj-run-"+pVal.ID, 12, ThemeAccent())
						} else if icon := projectIcons[pVal.ID]; showProjectIcons && icon != nil {
							img := ui.Image(icon).Style(ui.Style{Width: 12, Height: 12}).Fit(ui.Contain)
							if !projectActive {
								// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								img.Opacity(0.5)
							}
						} else {
							folderIcon := IconFolderOpen()
							if isCollapsed {
								folderIcon = IconFolder()
							}
							ui.Icon(folderIcon).
								Style(ui.Style{Width: 12, Height: 12, TextColor: iconColor})
						}

						name := pVal.Name
						if name == "" {
							name = locale.T("sideProjUnnamed")
						}
						ui.Text(name).
							Style(ui.Style{FontSize: sidebarFont(FontSizeThreadTitle), FontWeight: 500, TextColor: nameColor, Grow: 1, MaxLines: 1})
					})

					// 右侧：会话计数（次要色、小号） + 新建会话 "+" 图标按钮（始终可点）
					if len(ths) > 0 {
						ui.Text("(" + strconv.Itoa(len(ths)) + ")").
							Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: ThemeTertiaryText(), Margin: style.Pad(

								0, Space1, 0, 0)})
					}

					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{
						Icon:    IconPlus(),
						Size:    ControlMD,
						Variant: ButtonGhost,
						Label:   locale.T("sideProjNewChatHere"),
						OnClick: func() {
							s.mu.Lock()
							if s.newThreadProvider == "" {
								s.newThreadProvider = defaultNewThreadProvider(s.providers, newThreadProviderContext{threads: s.threads, stewardThreadID: s.stewardThreadID()})
							}
							s.mu.Unlock()
							s.closeWorkspace()
							s.createThread(pVal.ID)
						},
					})
				})

				// 展开状态下展示该项目的会话列表与已休眠折叠组
				motionUnfoldBody("proj-body-"+pVal.ID, !isCollapsed, func() {
					prepareBody()
					beesByParent := body.beesByParent
					allBeesByParent := body.allBeesByParent
					hiddenBeeCountByParent := body.hiddenBeeCountByParent
					activeThs := body.activeThs
					dormantThs := body.dormantThs

					renderThreadItem := func(th Thread, isDormant bool) {
						// 键盘高亮匹配判定
						isHighlighted := (searchQuery != "" && len(matchingThreads) > 0 &&
							s.searchHighlightIndex >= 0 && s.searchHighlightIndex < len(matchingThreads) &&
							matchingThreads[s.searchHighlightIndex].ID == th.ID)
						renderSidebarThreadRow(s, sidebarThreadRowOptions{
							projectID:      pVal.ID,
							thread:         th,
							bees:           beesByParent[th.ID],
							allBees:        allBeesByParent[th.ID],
							hiddenBeeCount: hiddenBeeCountByParent[th.ID],
							dormant:        isDormant,
							selected:       th.ID == selectedID,
							highlighted:    isHighlighted,
							rowHeight:      threadRowHeight,
							padY:           threadPadY,
							padX:           threadPadX,
							indent:         folderIndent,
							compact:        isCompact,
							providers:      providers,
							latchHover:     focusZoneActive,
						})
					}

					if len(activeThs) == 0 && len(dormantThs) == 0 {
						emptyTip := locale.T("sideProjNoChats")
						if lowerQuery != "" && !strings.Contains(strings.ToLower(pVal.Name), lowerQuery) {
							emptyTip = locale.T("sideProjNoMatchingChats")
						}
						ui.Text(emptyTip).
							Style(ui.Style{TextColor: secondaryText, FontSize: sidebarFont(TypeFootnote), Padding: style.Pad(

								Space1, Space8)})
					} else {
						// 启用聚焦区时，已进聚焦区的「等你处理」会话从下方项目树去重；
						// 搜索/过滤回落态保持单一列表，不再按状态拆分。
						restThs := body.restThs

						// 1. 活跃会话：按项目自己的展示窗口截取，超过默认条数的部分折叠
						threadLimit := body.threadLimit
						pageEnter := body.pageEnter
						visibleThs, hiddenThs := body.visibleThs, body.hiddenThs
						for _, th := range visibleThs {
							enterCol := ui.Column().Key("thread-enter-" + th.ID).
								Style(ui.Style{Width: style.Fill})
							if pageEnter {
								// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
								enterCol.Transition(motionCollapse())
							}
							enterCol.Children(func() {
								renderThreadItem(th, false)
							})
						}

						// 搜索时不分页（结果本身就是筛选后的全集），只有默认状态下超过一页才给操作栏；
						// 分页只覆盖其余会话，等你处理会话始终全量显示。
						if lowerQuery == "" && len(restThs) > sidebarThreadPageInit {
							renderSidebarThreadLimitBar(s, m, pVal.ID, threadLimit, hiddenThs)
						}

						// 2. 已休眠会话折叠分组「已休眠会话（N）」
						if len(dormantThs) > 0 {
							isDormantOpen := body.isDormantOpen

							dormantGroupLabel := locale.T("sideProjExpandDormant")
							if isDormantOpen {
								dormantGroupLabel = locale.T("sideProjCollapseDormant")
							}
							var toggleDormant func()
							if lowerQuery == "" {
								toggleDormant = func() {
									s.mu.Lock()
									if s.expandedDormantProj == nil {
										s.expandedDormantProj = make(map[string]bool)
									}
									s.expandedDormantProj[pVal.ID] = !isDormantOpen
									s.mu.Unlock()
									s.invalidate()
								}
							}
							renderSidebarFoldRow(
								m,
								"dormant-group-"+pVal.ID,
								locale.T("sideProjDormantGroupCount", "count", len(dormantThs)),
								dormantGroupLabel,
								isDormantOpen,
								toggleDormant,
							)

							motionUnfoldBody("dormant-group-body-"+pVal.ID, isDormantOpen, func() {
								for _, th := range dormantThs {
									renderThreadItem(th, true)
								}
							})
						}
					}
				})

				// 项目行之间的间距（紧凑模式 6，常规模式 10）
				ui.Box().Key("proj-gap-" + pVal.ID).
					Style(ui.Style{Height: style.Px(projectGap)})
				return true
			}

			renderedProject := false
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if lowerQuery == "" && filter == sidebarFilterAll {
				recentProjects, dormantProjects := splitRecentAndDormantProjects(projects, bulkThreadsByProj, selectedID, s.threadStillBusy, now)
				for _, p := range recentProjects {
					if renderProjectBlock(p) {
						renderedProject = true
					}
				}
				if len(dormantProjects) > 0 {
					dormantProjectsOpen := isSidebarDormantProjectsOpen(s)
					toggleLabel := locale.T("sideSidebarExpandMoreProjects")
					if dormantProjectsOpen {
						toggleLabel = locale.T("sideSidebarCollapseMoreProjects")
					}
					toggleRow := ui.Row().Key("sidebar-dormant-projects-toggle").
						Style(ui.Style{Height: style.Px(threadRowHeight), Padding: style.Pad(
							threadPadY, threadPadX), Margin: style.Pad(

							1, ListInset, 1, ListInset), Gap: Space2, Align: style.Center, Radius: RowCornerRadius}).
						Label(toggleLabel).
						Focusable().
						KeepFocus()
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if toggleRow.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						toggleRow.Background(hoverBg)
					}
					focusRing(toggleRow)
					toggleRow.OnClick(func() {
						setSidebarDormantProjectsOpen(s, !dormantProjectsOpen)
						s.invalidate()
					})
					toggleRow.Children(func() {
						chevronIcon := IconChevronRight()
						if dormantProjectsOpen {
							chevronIcon = IconChevronDown()
						}
						ui.Icon(chevronIcon).
							Style(ui.Style{Width: 10, Height: 10, TextColor: secondaryText})
						ui.Text(locale.T("sideSidebarMoreProjectsCount", "count", len(dormantProjects))).
							Style(ui.Style{FontSize: sidebarFont(FontSizeDormantTitle), TextColor: secondaryText, Grow: 1, MaxLines: 1})
					})
					motionUnfoldBody("sidebar-dormant-projects-body", dormantProjectsOpen, func() {
						for _, p := range dormantProjects {
							if renderProjectBlock(p) {
								renderedProject = true
							}
						}
					})
				}
			} else {
				for _, p := range projects {
					if renderProjectBlock(p) {
						renderedProject = true
					}
				}
			}

			// 过滤把「对话」段和所有项目会话都收窄掉时，明确告诉用户列表为空的原因。
			if filter != sidebarFilterAll && !renderedProject && len(threadsByProj[chatsProjID]) == 0 {
				EmptyState(EmptyStateProps{Title: locale.T("sideSidebarNoFilteredChats"), Compact: true}).Style(ui.Style{Padding: style.Pad(Space1, sidebarEmptyPadX)})
			}
		})

		// 撤销提示条（在列表下方、底部常驻工具栏上方）
		renderBulkUndoNotice(s)

		// 4. 底部常驻工具栏：一排无边框图标按钮（添加项目、看板、设置齿轮、更多）
		renderSidebarBottomBar(s)
	})
}

// sidebarFocusZoneOptions 是顶部聚焦区渲染所需的只读切片与映射。
type sidebarFocusZoneOptions struct {
	needsYou     []Thread
	threadProjID map[string]string
	beesByProj   map[string]map[string][]Thread
	projectNames map[string]string
	providers    []ProviderInfo
	selectedID   string
	rowHeight    float32
	padY         float32
	padX         float32
	compact      bool
}

// renderSidebarFocusZone 渲染搜索栏下方的唯一聚焦区：首行是总管/待处理入口，
// 其下依次列出全部项目（含对话段）里「等你处理」的会话，底部用中性细线与列表隔开。
func renderSidebarFocusZone(s *chatState, o sidebarFocusZoneOptions) {
	stewardVisible := sidebarStewardSectionVisible(s)
	focusedCount := len(o.needsYou)
	if !stewardVisible && focusedCount == 0 {
		return
	}

	var focusBees, focusAllBees map[string][]Thread
	var focusHiddenBeeCount map[string]int
	if focusedCount > 0 {
		rawBees := make(map[string][]Thread, focusedCount)
		for _, th := range o.needsYou {
			pid := o.threadProjID[th.ID]
			if pid == "" {
				pid = th.ProjectID
			}
			if bees := o.beesByProj[pid][th.ID]; len(bees) > 0 {
				rawBees[th.ID] = bees
			}
		}
		if len(rawBees) > 0 {
			focusBees, focusAllBees, focusHiddenBeeCount = filterSidebarBeesForAutoHide(s, rawBees, o.selectedID)
		}
	}

	renderFocusRow := func(th Thread) {
		pid := o.threadProjID[th.ID]
		if pid == "" {
			pid = th.ProjectID
		}
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		ui.Column().Key("focus-item-" + th.ID).
			Style(ui.Style{Width: style.Fill}).
			Transition(motionCollapse()).
			Children(func() {
				renderSidebarThreadRow(s, sidebarThreadRowOptions{
					projectID:      pid,
					thread:         th,
					bees:           focusBees[th.ID],
					allBees:        focusAllBees[th.ID],
					hiddenBeeCount: focusHiddenBeeCount[th.ID],
					selected:       th.ID == o.selectedID,
					rowHeight:      o.rowHeight,
					padY:           o.padY,
					padX:           o.padX,
					indent:         0,
					compact:        o.compact,
					providers:      o.providers,
					latchHover:     true,
					projectName:    o.projectNames[pid],
				})
			})
	}

	ui.Column().Key("sidebar-focus-zone").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space0, 0, Space2, 0)}).
		Transition(motionCollapse()).
		Children(func() {
			if stewardVisible {
				renderSidebarStewardSection(s)
			}
			for _, th := range o.needsYou {
				renderFocusRow(th)
			}
		})

	ui.Box().Key("sidebar-focus-zone-divider").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			Hairline), Background: ThemeHairline(), Margin: style.Pad(

			0, 0, Space1, 0)})
}

// sidebarThreadRowOptions 是会话行渲染的参数，项目树、聚焦区与动态视图共用。
type sidebarThreadRowOptions struct {
	projectID      string
	thread         Thread
	bees           []Thread // 所属 Swarm bee 会话列表（若无则为空切片）
	allBees        []Thread // 过滤前的完整 Swarm bee 会话列表
	hiddenBeeCount int      // 自动隐藏空闲子代理模式下被隐藏的子代理数量
	dormant        bool     // 已休眠会话：标题使用次要灰度色与更小字号
	selected       bool
	highlighted    bool // 搜索键盘高亮命中
	rowHeight      float32
	padY           float32
	padX           float32
	indent         float32 // 行左缩进：项目树用文件夹缩进，聚焦区与动态视图为 0
	compact        bool
	providers      []ProviderInfo
	latchHover     bool   // 聚焦区与下方列表：把行悬停写进状态分组闩锁（动态视图不传，保持按帧实时分组）
	projectName    string // 聚焦区与动态视图：行内展示的所属项目名（弱化色小字），空则不展示
}

// renderSidebarThreadRow 渲染一条会话行：状态前缀、标题、模型徽章与状态点，右侧是相对时间
// （悬停时改为「更多操作」按钮），并挂载右键菜单与点击选中行为。
// 项目树与动态视图共用同一份渲染，避免两处样式漂移。
func renderSidebarThreadRow(s *chatState, o sidebarThreadRowOptions) {
	primaryText := ThemePrimaryText()
	secondaryText := ThemeSecondaryText()
	accent := ThemeAccent()
	hoverBg := ThemeHover()

	thVal := o.thread
	isSelected := o.selected
	// 会话的 AI 自己在外面建了 worktree 时带一个标识；识别在后台进行，结果按会话缓存。
	aiWorktree := s.aiWorktreePath(thVal.ID)

	// 会话行：根据紧凑模式自适应高度、缩进与内边距；选中时浅底，悬停或搜索高亮时 6% 遮罩
	rowLabel := locale.T("sideThreadOpen")
	if thVal.Title != "" {
		rowLabel = locale.T("sideThreadOpenNamed", "title", thVal.Title)
	}
	// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
	row := ui.Row().Key("th-" + o.projectID + "-" + thVal.ID).
		Style(ui.Style{MinHeight: style.Px(o.rowHeight), Padding: style.Pad(
			o.padY, o.padX), Margin: style.Pad(

			1, ListInset, 1, ListInset+o.indent), Gap: Space3, Align: style.Center, Radius: RowCornerRadius}).
		Label(rowLabel).
		Role(ui.RoleListItem).
		Focusable().
		KeepFocus()

	if !o.dormant && !thVal.Dormant {
		sidebarMu.Lock()
		if state := sidebarSearch[s]; state != nil {
			state.visible = append(state.visible, thVal)
		}
		sidebarMu.Unlock()
	}
	if o.highlighted {
		row.ScrollIntoView()
	}

	// 行悬停状态：驱动浅底遮罩与右侧操作按钮的显隐
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	rowHovered := row.Hovered()
	if rowHovered && o.latchHover {
		// 项目树：记录「指针还在列表内」，让悬停期间的状态变化延迟到指针离开后再归组。
		sidebarStateGroupLatchState.markRowHovered()
	}
	// 悬停一段时间后在行尾浮出只读信息卡（标题、项目、分支、状态等）。
	renderSidebarHoverCard(s, row, rowHovered, o, thVal)
	// 指针悬停或键盘焦点落入行内时显示右侧操作按钮。
	showRowActions := rowHovered || row.FocusWithin()

	if isSelected {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeSelected())
	} else if o.highlighted || rowHovered {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(hoverBg)
	}
	focusRing(row)

	row.ContextMenu(threadContextMenu(s, o.projectID, thVal))

	row.OnClick(func() {
		s.closeWorkspace()
		s.selectThread(thVal.ID)
	})

	row.Children(func() {
		// 状态前缀：本会话或它派出的子代理仍在运行时显示点阵动态图标；
		// 这一轮跑完但用户还没打开看时，在供应商图标右上角叠一个小圆点。
		// 仍在忙（主会话运行中、子线程/子代理未结束）时既不换标题色，也不亮完成角标与未读点。
		busy := s.threadStillBusy(thVal)
		turnDone := ""
		if busy {
			renderRunningGlyph("th-run-"+o.projectID+"-"+thVal.ID, 14, accent)
		} else {
			turnDone = s.threadTurnFinished(thVal.ID)
			if turnDone != "" {
				renderProviderIconDone("th-done-"+o.projectID+"-"+thVal.ID, thVal.Provider, 14, turnDone)
			} else {
				renderProviderIcon(thVal.Provider, 14)
			}
		}

		// 来源标识：转发或分支会话在标题左侧展示来源类型小图标
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if originIcon := threadOriginIcon(thVal); originIcon != nil {
			ui.Icon(originIcon).
				Style(ui.Style{Width: 12, Height: 12, NoShrink: true, TextColor: secondaryText.Alpha(0.65), Margin: style.Pad(

					0, -3, 0, 0)})
		}

		// 会话标题：紧凑模式单行展示，常规模式最多两行，已休眠/已归档使用次要灰度色（12pt），活跃选中时 500 Medium（13pt）
		title := thVal.Title
		if title == "" {
			title = locale.T("sideThreadNew")
		}
		// 紧凑模式单行：超长标题在悬停时跑马灯横向滚动。常规模式仍是两行截断，
		// 换成单行滚动会让行高在悬停瞬间跳变。
		var titleSize float32
		var titleWeight int
		var titleColor style.Color
		if o.dormant {
			titleSize = FontSizeDormantTitle
			if isSelected {
				titleColor = primaryText.Alpha(0.75)
			} else {
				titleColor = secondaryText
			}
		} else {
			titleSize = FontSizeThreadTitle
			if isSelected {
				titleWeight = 500
				titleColor = primaryText
			} else if turnDone != "" {
				// 跑完未查看：标题与角标同色，长列表里一眼能挑出来；报错才用红色。
				titleColor = turnDoneColor(turnDone)
			} else {
				titleColor = primaryText.Alpha(0.92)
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if o.compact {
			renderSidebarScrollingTitle("th-title-"+o.projectID+"-"+thVal.ID, title, rowHovered, 0, titleSize, titleWeight, titleColor)
		} else {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			tTitle := ui.Text(title).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), MaxLines: 2, Ellipsis: "…", FontSize: sidebarFont(titleSize), TextColor: titleColor}).Shrink(1).
				Tooltip(title)
			if titleWeight > 0 {
				// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				tTitle.FontWeight(titleWeight)
			}
		}

		// 动态视图：标题后附带所属项目名（弱化色小字）
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if o.projectName != "" {
			ui.Text(o.projectName).
				Style(ui.Style{FontSize: sidebarFont(FontSizeProjectName), TextColor: secondaryText, MaxLines: 1})
		}

		// 当前会话开启 Swarm 时，标题旁展示一个小 Swarm 标识。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if isSelected && swarmPanelEnabled(s) {
			ui.Icon(IconSwarm()).
				Style(ui.Style{Width: 11, Height: 11, TextColor: accent})
		}

		// AI 自建 worktree 标识：会话实际写在一个自己建的 worktree 里，悬停可看路径
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if aiWorktree != "" {
			ui.Icon(IconGitBranch()).
				Style(ui.Style{Width: 11, Height: 11, TextColor: accent}).
				Tooltip("AI Worktree\n" + aiWorktree)
		}

		// 总管会话标识：长列表里一眼认出总管；stewardThreadID 只做类型断言加一次接口调用，很轻。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if stewardID := s.stewardThreadID(); stewardID != "" && stewardID == thVal.ID {
			nickname, _ := s.stewardIdentity()
			ui.Icon(IconSparkles()).
				Style(ui.Style{Width: 11, Height: 11, TextColor: accent}).
				Tooltip(stewardName(nickname))
		}

		// 未发送草稿标识：非当前选中且非运行中时，在标题右侧展示极简铅笔图标。
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !isSelected && !busy && s.hasDraftThread(thVal.ID) {
			ui.Icon(IconSquarePen()).
				Style(ui.Style{Width: 11, Height: 11, TextColor: accent.Alpha(0.75)}).
				Label(locale.T("sideThreadDraft")).
				Tooltip(locale.T("sideThreadDraftTooltip"))
		}

		// 状态内容始终占位，悬停或聚焦操作覆盖在行尾，避免标题宽度跳变与行高撑大。
		ui.Row().Key("th-slot-" + thVal.ID).Style(ui.Style{MinWidth: style.Px(ControlMD), NoShrink: true, Align: style.Center, Justify: style.End}).Children(func() {
			status := ui.Row().Key("th-status-" + thVal.ID).Style(ui.Style{Align: style.Center})
			if showRowActions {
				// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				status.Opacity(0).Disabled(true)
			}
			status.Children(func() {
				renderSidebarStatusSlot(s, thVal, secondaryText)
			})
		})
		// 菜单选中项只交给下一帧仍构建的按钮，指针移进菜单后行不再悬停，因此常驻构建并用 Hidden 隐藏。
		ui.Row().Key("th-actions-" + thVal.ID).Style(ui.Style{Position: style.Absolute, Right: style.Px(o.padX), Top: style.Px(0), Bottom: style.Px(0), Align: style.Center}).Hidden(!showRowActions).Children(func() {
			renderThreadRowHoverActions(s, o, thVal)
		})
	})

	// 步骤 3: 渲染完父会话行之后调用 bee 子行（含全部空闲被自动隐藏时的展开触发行）
	if len(o.bees) > 0 || o.hiddenBeeCount > 0 {
		renderSidebarBeeSubRow(s, o)
	}

	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	showMoveToProject := ws.moveToProjectOpen && ws.moveToProjectThreadID == thVal.ID
	ws.mu.Unlock()
	if showMoveToProject {
		renderMoveToProjectPopover(s, thVal.ID, row)
	}
}

// sidebarStatusSlot 是会话行尾状态位的展示类型。
type sidebarStatusSlot int

const (
	sidebarStatusNone sidebarStatusSlot = iota
	sidebarStatusPending
	sidebarStatusRunning
	sidebarStatusWaiting
	sidebarStatusUnread
	sidebarStatusPinned
	sidebarStatusTime
)

// sidebarStatusSlotKind 决定会话行尾展示哪一种状态位，按优先级只选一个：
// 待审批 > 运行中 > 等待后台任务 > 未读 > 置顶 > 最近活动相对时间。运行中的会话本来就不会亮未读点，
// 运行中排在待审批之后，是为了把「为什么还没好」提前到置顶与相对时间之前。
// 等待后台任务排在运行中之后：这一轮回复已经结束，但仍有后台任务在跑，用时钟提醒它还没彻底完；
// 它不影响未读判定（未读只认 threadStillBusy，见 hasThreadUnread）。
// 优先级集中在这里，便于直接断言，渲染见 renderSidebarStatusSlot。
func (s *chatState) sidebarStatusSlotKind(th Thread) sidebarStatusSlot {
	switch {
	case th.HasPendingRequest:
		return sidebarStatusPending
	case s.threadStillBusy(th):
		return sidebarStatusRunning
	case th.BackgroundTasks > 0:
		return sidebarStatusWaiting
	case s.hasThreadUnread(th):
		return sidebarStatusUnread
	case th.Pinned:
		return sidebarStatusPinned
	case !threadActivityTime(th).IsZero():
		return sidebarStatusTime
	default:
		return sidebarStatusNone
	}
}

// sidebarRunningLabel 返回「运行 N 分钟」式的行尾文案：不足 1 分钟或拿不到起点时间时只说「运行中」。
// Thread 没有单独的本轮开始时间，取用户最后一条消息的时间当本轮起点，缺失时退回最近活动时间。
func sidebarRunningLabel(th Thread, now time.Time) string {
	start := th.LastUserMessageAt
	if start.IsZero() {
		start = th.UpdatedAt
	}
	if start.IsZero() {
		return locale.T("sideThreadRunning")
	}
	diff := now.Sub(start)
	switch {
	case diff < time.Minute:
		return locale.T("sideThreadRunning")
	case diff < time.Hour:
		return locale.T("sideThreadRunningMin", "count", int(diff.Minutes()))
	case diff < 24*time.Hour:
		return locale.T("sideThreadRunningHour", "count", int(diff.Hours()))
	default:
		return locale.T("sideThreadRunningDay", "count", int(diff.Hours()/24))
	}
}

// renderSidebarStatusSlot 渲染会话行尾的单一状态位。
func renderSidebarStatusSlot(s *chatState, thVal Thread, secondaryText style.Color) {
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch s.sidebarStatusSlotKind(thVal) {
	case sidebarStatusPending:
		// 待审批用警示三角加一行同样的短字说明原因，比单个图标更明确；
		// 宽度紧张时只截断文字，行高保持不变。
		ui.Row().Key("pending-mark-" + thVal.ID).
			Style(ui.Style{Margin: style.Pad(0, 2, 0, 2), Gap: Space1, Align: style.Center}).
			Label(locale.T("sideThreadNeedsApproval")).
			Children(func() {
				ui.Icon(IconAlertTriangle()).
					Style(ui.Style{Width: 12, Height: 12, TextColor: ThemeWarning()})
				ui.Text(locale.T("sideThreadNeedsApproval")).
					Style(ui.Style{FontSize: sidebarFont(FontSizeRelativeTime), TextColor: ThemeWarning(), MaxLines: 1})
			})
	case sidebarStatusRunning:
		// 运行中用相对时长说明这一轮已经跑了多久；同一时间只占行尾，不再显示相对时间。
		ui.Text(sidebarRunningLabel(thVal, time.Now())).
			Style(ui.Style{FontSize: sidebarFont(FontSizeRelativeTime), TextColor: secondaryText, MaxLines: 1})
	case sidebarStatusWaiting:
		// 回合已结束但仍有后台任务在跑：强调色时钟加「后台 N」，与运行中的时长文案区分开。
		label := locale.T("sideThreadBg")
		if thVal.BackgroundTasks > 1 {
			label = locale.T("sideThreadBgCount", "count", thVal.BackgroundTasks)
		}
		ui.Row().Key("waiting-bg-" + thVal.ID).
			Style(ui.Style{Margin: style.Pad(0, 2, 0, 2), Gap: Space1, Align: style.Center}).
			Label(locale.T("sideThreadWaitingBgLabel")).
			Tooltip(locale.T("sideThreadWaitingBgTip", "count", thVal.BackgroundTasks)).
			Children(func() {
				ui.Icon(IconClock()).
					Style(ui.Style{Width: 11, Height: 11, TextColor: ThemeAccent()})
				ui.Text(label).
					Style(ui.Style{FontSize: sidebarFont(FontSizeRelativeTime), TextColor: ThemeAccent(), MaxLines: 1})
			})
	case sidebarStatusUnread:
		// 仍在忙的会话不算未读，见 hasThreadUnread。
		ui.Box().Key("unread-dot-" + thVal.ID).
			Style(ui.Style{Width: 6, Height: 6, Radius: RadiusPill, Background: ThemeAccent(), Margin: style.Pad(

				0, 2, 0, 2)})
	case sidebarStatusPinned:
		ui.Icon(IconPin()).
			Style(ui.Style{Width: 11, Height: 11, TextColor: secondaryText, Margin: style.Pad(

				0, 2, 0, 0)})
	case sidebarStatusTime:
		ui.Text(formatRelativeTime(threadActivityTime(thVal))).
			Style(ui.Style{FontSize: sidebarFont(FontSizeRelativeTime), TextColor: secondaryText})
	}
}

// projectPathByID 返回项目的工作目录；项目列表里没有该 ID 时返回空串。
func (s *chatState) projectPathByID(projectID string) string {
	if s == nil || projectID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.projects {
		if p.ID == projectID {
			return p.Path
		}
	}
	return ""
}

// agentResumeTarget 返回拼 Resume 命令所需的 CLI 类型与会话 ID。
// 侧边栏行的快照只在列表刷新时更新，增量推送只写 chatState.threads，
// 故以 chatState 为准、快照兜底。
func agentResumeTarget(s *chatState, th Thread) (provider, sessionID string) {
	provider, sessionID = th.Provider, th.SessionID
	if s == nil || th.ID == "" {
		return provider, sessionID
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.threads {
		if s.threads[i].ID != th.ID {
			continue
		}
		if s.threads[i].Provider != "" {
			provider = s.threads[i].Provider
		}
		sessionID = s.threads[i].SessionID
		break
	}
	return provider, sessionID
}

// providerBinaryFor 返回该 CLI 可执行文件路径（用户配置优先，否则从 PATH 查找）。
// 渲染路径不能做 IO，所以由 prepareProviderBinary 异步备好；这里只读缓存，未备好时返回裸名。
func (s *chatState) providerBinaryFor(provider string) string {
	if provider == "" {
		return ""
	}
	s.mu.Lock()
	path, ok := s.providerBinaries[provider]
	s.mu.Unlock()
	if ok {
		return path
	}
	s.prepareProviderBinary(provider)
	// 还没解析出来：先按裸名给命令，命令本身就说明该跑哪个 CLI。
	return provider
}

// prepareProviderBinary 异步解析一次并缓存；解析失败或结果为空时缓存裸名（与 providerBinaryFor 未备好时的回退一致），
// 以免每次开菜单重复走 PATH，也不会在失败后永久禁用 Resume 菜单项。
func (s *chatState) prepareProviderBinary(provider string) {
	if provider == "" {
		return
	}
	s.mu.Lock()
	if s.providerBinaries == nil {
		s.providerBinaries = make(map[string]string)
	}
	if s.providerBinaryBusy == nil {
		s.providerBinaryBusy = make(map[string]bool)
	}
	if s.providerBinaryBusy[provider] {
		s.mu.Unlock()
		return
	}
	s.providerBinaryBusy[provider] = true
	s.mu.Unlock()
	go func() {
		binary, err := s.client.ProviderBinary(context.Background(), provider)
		s.mu.Lock()
		delete(s.providerBinaryBusy, provider)
		if err != nil || binary == "" {
			binary = provider
		}
		s.providerBinaries[provider] = binary
		s.mu.Unlock()
		s.invalidate()
	}()
}

// agentResumeCommand builds the shell command for this provider's registered
// resume template. An empty result means there is nothing to copy.
func agentResumeCommand(provider, binary, sessionID string) string {
	return harness.FormatResumeCommand(provider, binary, sessionID)
}

// threadContextMenu 返回会话行的上下文菜单构建函数：右键菜单与悬停时的「更多操作」按钮共用，
// 保证两条入口的菜单项完全一致。
func threadContextMenu(s *chatState, projectID string, thVal Thread) func(*ui.Menu) {
	c := ui.Current()
	return func(m *ui.Menu) {
		// 第一组：主操作，最常用的转发与新窗口打开。
		if m.Item(locale.T("sideThreadForwardToNew")).Chosen() {
			s.forwardThread(projectID, thVal.ID)
		}
		if s.openThreadWindow != nil {
			if m.Item(locale.T("sideThreadOpenInNewWindow")).Chosen() {
				s.openThreadWindow(thVal.ID)
			}
		}
		m.Separator()
		// 第二组：会话自身的属性变更（重命名、置顶、休眠、迁入 Worktree）。
		if m.Item(locale.T("sideThreadRenameEllipsis")).Chosen() {
			s.openRenameModal(thVal.ID, thVal.Title)
		}
		pinLabel := locale.T("sideThreadPin")
		if thVal.Pinned {
			pinLabel = locale.T("sideThreadUnpin")
		}
		if m.Item(pinLabel).Chosen() {
			s.setThreadPinned(thVal.ID, !thVal.Pinned)
		}
		dormantLabel := locale.T("sideThreadMarkDormant")
		if thVal.Dormant {
			dormantLabel = locale.T("sideThreadReactivate")
		}
		if m.Item(dormantLabel).Chosen() {
			if thVal.Dormant {
				// 取消休眠不产生撤销令牌，沿用原有路径。
				s.setThreadDormant(thVal.ID, false)
			} else {
				// 休眠后 10 秒内可通过撤销条或项目菜单撤销。
				s.markDormantWithUndo(projectID, thVal.ID)
			}
		}
		if chatsID := s.chatsProjectID(); chatsID != "" && projectID == chatsID {
			if m.Item(locale.T("sideThreadMoveToProjectEllipsis")).Chosen() {
				s.openMoveToProjectModal(thVal.ID)
			}
		} else {
			if m.Item(locale.T("sideThreadMoveToWorktreeEllipsis")).Chosen() {
				s.openWorktreeMove(thVal.ID)
			}
		}
		m.Separator()
		// 第三组：导出与复制类（不改动会话本身）。
		if m.Item(locale.T("sideThreadExportEllipsis")).Chosen() {
			s.exportThread(thVal.ID)
		}
		if m.Item(locale.T("sideThreadCopyMarkdown")).Chosen() {
			s.copyThreadMarkdown(thVal.ID)
		}
		// 会话目录：存在 AI worktree 时用 worktree 路径，否则用项目路径。
		threadDir := s.aiWorktreePath(thVal.ID)
		if threadDir == "" {
			threadDir = s.projectPathByID(projectID)
		}
		if m.Item(locale.T("sideThreadCopyID")).Chosen() {
			c.WriteClipboard(thVal.ID)
			s.setToast(locale.T("sideThreadCopiedID"))
		}
		// The item is registered only when this agent has a resume template.
		// The template does not change between the collect pass and the click
		// pass, so omitting it does not shift later items. When a template
		// exists the item stays registered and is disabled until a session id
		// is known, because mygo matches the chosen item by position.
		resumeProvider, resumeSessionID := agentResumeTarget(s, thVal)
		if harness.ResumeTemplate(resumeProvider) != "" {
			resumeBinary := s.providerBinaryFor(resumeProvider)
			resume := harness.FormatResumeCommandIn(threadDir, resumeProvider, resumeBinary, resumeSessionID, false)
			if m.Item(locale.T("sideThreadCopyResume")).Disabled(resume == "").Chosen() {
				if _, _, kind := loginenv.CommandShell(""); strings.Contains(kind, "PowerShell") {
					resume = harness.FormatResumeCommandIn(threadDir, resumeProvider, resumeBinary, resumeSessionID, true)
				}
				c.WriteClipboard(resume)
				s.setToast(locale.T("sideThreadCopiedResume"))
			}
		}
		if threadDir != "" {
			if m.Item(locale.T("sideProjCopyPath")).Chosen() {
				c.WriteClipboard(threadDir)
				s.setToast(locale.T("sideProjCopiedPath"))
			}
			if m.Item(revealInFileManagerLabel()).Chosen() {
				mygo.Shell.ShowItemInFolder(threadDir)
			}
		}
		m.Separator()
		// 第四组：危险操作，放在最后。
		if m.Item(locale.T("sideThreadArchive")).Chosen() {
			// 单条归档也返回撤销令牌，可从撤销条撤销。
			s.archiveThreadWithUndo(projectID, thVal.ID)
		}
		if m.Item(locale.T("sideThreadDeleteEllipsis")).Danger().Chosen() {
			// E-01：删除前确认关闭时跳过确认框，直接删除。
			if confirmBeforeDeleting(s) {
				s.openDeleteModal(thVal.ID, thVal.Title)
			} else {
				s.deleteThreadNow(thVal.ID, thVal.Title)
			}
		}
	}
}

// renderThreadRowHoverActions 渲染会话行悬停或焦点进入时右侧的「更多操作」按钮（ellipsis 图标，
// 热区至少 ControlSM，点击打开该会话的上下文菜单）。休眠入口只保留在右键菜单与项目菜单里，
// 行悬停不再提供按钮，避免误点把会话休眠掉。
func renderThreadRowHoverActions(s *chatState, o sidebarThreadRowOptions, thVal Thread) {
	IconButton(IconButtonProps{
		Key:     "th-more-" + thVal.ID,
		Icon:    IconMoreHorizontal(),
		Size:    ControlSM,
		Variant: ButtonGhost,
		Label:   locale.T("sideSidebarMoreActions"),
		Tooltip: locale.T("sideSidebarMoreActions"),
	}).Menu(threadContextMenu(s, o.projectID, thVal))
}

// renderSidebarModals 统一渲染侧边栏相关的模态弹窗（重命名、删除会话、移除项目）。
func renderSidebarModals(s *chatState) {
	if s == nil {
		return
	}
	renderRenameThreadModal(s)
	renderDeleteThreadModal(s)
	renderRemoveProjectModal(s)
	renderWorktreeManageModal(s)
	renderWorktreeMoveModal(s)
	renderSidebarUpdateConfirmModal(s)
}

func renderRenameThreadModal(s *chatState) {
	c := ui.Current()
	s.mu.Lock()
	open := s.renameModalOpen
	title := s.renameThreadTitle
	s.mu.Unlock()
	if !open {
		modalDragReset(modalDragRenameThread)
		return
	}

	const renameModalHeight = 200
	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragRenameThread, 380, renameModalHeight, 360, 160, winW, winH)
	modalDragModal(modalDragRenameThread, &open, func() {
		ui.Column().Key("modal-rename-card").
			Label("modal-rename-card").
			Style(ui.Style{Width: style.Px(width), Height: style.Px(
				height), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusLG, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragRenameThread, ui.Row().Key("modal-rename-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("sideThreadRenameTitle")).
						Style(ui.Style{FontSize: sidebarFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))

				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.renameThreadTitle in a *ui.Signal and pass it
				in := ui.TextInput(&s.renameThreadTitle).Key("modal-rename-input").
					Placeholder(locale.T("sideThreadRenamePlaceholder")).
					Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemePrimaryText(), Background: ThemeHover().Alpha(0.25), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusSM, Padding: style.Pad(

						Space2, Space4), Width: style.Fill}).
					AutoFocus()

				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						if strings.TrimSpace(s.renameThreadTitle) != "" {
							s.submitRename()
						}
						return true
					}
					if k.Key == ui.KeyEscape {
						s.closeRenameModal()
						return true
					}
					return false
				})

				ui.Row().Key("modal-rename-actions").
					Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							OnClick: func() {
								s.closeRenameModal()
							},
						})

						canSave := strings.TrimSpace(title) != ""
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:     locale.T("sideThreadConfirm"),
							Variant:  ButtonPrimary,
							Disabled: !canSave,
							OnClick: func() {
								if canSave {
									s.submitRename()
								}
							},
						})
					})
				modalResizeGripsMin(modalDragRenameThread, width, height, 360, 160)
			})
	})
	if !open {
		modalDragReset(modalDragRenameThread)
		s.closeRenameModal()
	}
}

// confirmBeforeDeleting 读取「删除前确认」开关（Archive.ConfirmBeforeDeleting）。
// 设置面板存在时读内存配置，否则回退读磁盘配置；读不到时按开启处理，保持原有二次确认行为。
func confirmBeforeDeleting(s *chatState) bool {
	if st := getChatSettings(s); st != nil {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.cfg.Archive.ConfirmBeforeDeleting
	}
	dataDir := resolveDataDirFallback()
	if dataDir == "" {
		return true
	}
	cfg, err := config.Load(dataDir)
	if err != nil {
		return true
	}
	return cfg.Archive.ConfirmBeforeDeleting
}

// deleteThreadNow 跳过确认弹窗直接删除会话：confirmDelete 依赖弹窗暂存的会话 ID，
// 这里先填好 ID 再走同一条删除路径。
func (s *chatState) deleteThreadNow(id, title string) {
	s.mu.Lock()
	s.deleteThreadID = id
	s.deleteThreadTitle = title
	s.mu.Unlock()
	s.confirmDelete()
}

// removeProjectNow 跳过确认弹窗直接从侧边栏移除项目。
func (s *chatState) removeProjectNow(id string) {
	s.mu.Lock()
	s.removeProjID = id
	s.mu.Unlock()
	s.confirmRemoveProject()
}

func renderDeleteThreadModal(s *chatState) {
	s.mu.Lock()
	open := s.deleteModalOpen
	title := s.deleteThreadTitle
	s.mu.Unlock()

	desc := locale.T("sideThreadDeleteDesc")
	if title != "" {
		desc = locale.T("sideThreadDeleteDescNamed", "title", fmt.Sprintf("%q", title))
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragDeleteThread,
		Open:         open,
		Tone:         ConfirmDanger,
		Title:        locale.T("sideThreadDeleteTitle"),
		Body:         desc,
		ConfirmLabel: locale.T("commonDelete"),
		// 确认与取消都沿用原有语义：confirmDelete 内部会先关闭弹窗再异步删除。
		OnConfirm: func() { s.confirmDelete() },
		OnCancel:  func() { s.closeDeleteModal() },
	})
}

func renderRemoveProjectModal(s *chatState) {
	s.mu.Lock()
	open := s.removeProjModalOpen
	name := s.removeProjName
	s.mu.Unlock()

	desc := locale.T("sideProjRemoveModalDesc")
	if name != "" {
		desc = locale.T("sideProjRemoveModalDescNamed", "name", fmt.Sprintf("%q", name))
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragRemoveProject,
		Open:         open,
		Tone:         ConfirmDanger,
		Title:        locale.T("sideProjRemoveModalTitle"),
		Body:         desc,
		ConfirmLabel: locale.T("sideProjRemoveConfirm"),
		OnConfirm:    func() { s.confirmRemoveProject() },
		OnCancel:     func() { s.closeRemoveProjectModal() },
	})
}

// forwardThread 将已有会话转发为新会话并选中它。
func (s *chatState) forwardThread(projectID, threadID string) {
	s.mu.Lock()
	if s.forwardInflight[threadID] {
		// 同一会话已在转发中，直接忽略本次触发。
		s.mu.Unlock()
		s.setToast(locale.T("sideThreadForwarding"))
		return
	}
	if s.forwardInflight == nil {
		s.forwardInflight = make(map[string]bool)
	}
	s.forwardInflight[threadID] = true
	s.mu.Unlock()
	s.invalidate()
	go func() {
		s.setToast(locale.T("sideThreadForwarding"))
		// defer 在 goroutine 退出时执行，与下面的持锁段、selectThread 天然错开，不会重入。
		defer func() {
			s.mu.Lock()
			delete(s.forwardInflight, threadID)
			s.mu.Unlock()
			s.invalidate()
		}()
		ctx := context.Background()
		newThreadID, err := s.client.ForwardThread(ctx, threadID)
		if err != nil {
			s.setToast(locale.T("sideThreadForwardFailed", "err", err.Error()))
			return
		}
		if projectID != "" {
			threads, err := s.client.Threads(ctx, projectID)
			if err == nil {
				s.mu.Lock()
				s.threadsByProj[projectID] = s.reconcileProjectThreadsLocked(projectID, threads)
				var all []Thread
				for _, list := range s.threadsByProj {
					all = append(all, list...)
				}
				s.threads = SortThreads(all)
				// 整份列表重载可能带来新的待处理请求/运行标记。
				s.bumpThreadsRuntimeLocked()
				if s.collapsedProj == nil {
					s.collapsedProj = make(map[string]bool)
				}
				s.collapsedProj[projectID] = false
				s.mu.Unlock()
			}
		}
		s.closeWorkspace()
		s.selectThread(newThreadID)
	}()
}

// isThreadForwarding 返回指定会话是否正处于转发请求进行中。
func (s *chatState) isThreadForwarding(threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.forwardInflight[threadID]
}

// forwardThreadByID 将指定会话（为空时取当前选中会话）转发为新会话。
// 找不到目标会话时什么也不做，返回 false。
func (s *chatState) forwardThreadByID(threadID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	id := threadID
	if id == "" {
		id = s.selectedThreadID
	}
	projectID := ""
	found := false
	for _, th := range s.threads {
		if th.ID == id {
			projectID = th.ProjectID
			found = true
			break
		}
	}
	s.mu.Unlock()
	if id == "" || !found {
		return false
	}
	s.forwardThread(projectID, id)
	return true
}

// forwardSelectedThread 把当前选中的会话转发为新会话。
// 没有选中会话、或选中的会话还不在列表里时什么也不做，返回 false。
func (s *chatState) forwardSelectedThread() bool {
	return s.forwardThreadByID("")
}

// setThreadDormant 设置指定会话的休眠状态，成功后播放休眠提示音。
func (s *chatState) setThreadDormant(id string, dormant bool) {
	s.setThreadDormantWithSound(id, dormant, true)
}

// setThreadDormantWithSound 同 setThreadDormant；sound 为 false 用于批量与自动休眠，不播提示音。
func (s *chatState) setThreadDormantWithSound(id string, dormant bool, sound bool) {
	go func() {
		if err := s.client.SetThreadDormant(id, dormant); err != nil {
			if dormant {
				s.setToast(locale.T("sideThreadDormantFailed", "err", err.Error()))
			} else {
				s.setToast(locale.T("sideThreadReactivateFailed", "err", err.Error()))
			}
			return
		}
		s.mu.Lock()
		for pid, list := range s.threadsByProj {
			for i := range list {
				if list[i].ID == id {
					list[i].Dormant = dormant
				}
			}
			s.threadsByProj[pid] = SortThreads(list)
		}
		for i := range s.threads {
			if s.threads[i].ID == id {
				s.threads[i].Dormant = dormant
			}
		}
		s.threads = SortThreads(s.threads)
		s.mu.Unlock()
		s.invalidate()
		if dormant && sound {
			s.playDormantChime()
		}
	}()
}

// worktreeUIState 维护侧边栏 Worktree 管理与迁入模态框的状态，按 chatState 附加（同 chatHeaderState）。
// manageOpen、moveOpen、moveBranch、moveTransfer 绑定在控件上，其余字段受 mu 保护。
type worktreeUIState struct {
	mu sync.Mutex

	manageOpen        bool
	manageProjectPath string
	scanning          bool
	scanErr           string
	items             []WorktreeInfo
	cleaning          bool
	scanSeq           int

	moveOpen     bool
	moveThreadID string
	moveBranch   string
	moveTransfer bool
	moving       bool

	moveToProjectOpen     bool
	moveToProjectThreadID string
	moveToProjectList     searchListState
	movingToProject       bool
}

var (
	worktreeUIMu     sync.Mutex
	worktreeUIStates = make(map[*chatState]*worktreeUIState)
)

func getWorktreeUIState(s *chatState) *worktreeUIState {
	worktreeUIMu.Lock()
	defer worktreeUIMu.Unlock()
	ws, ok := worktreeUIStates[s]
	if !ok {
		ws = &worktreeUIState{}
		worktreeUIStates[s] = ws
	}
	return ws
}

// refreshProjectThreads 重新拉取指定项目的会话列表并展开该项目。
func (s *chatState) refreshProjectThreads(ctx context.Context, projectID string) error {
	if projectID == "" {
		return nil
	}
	threads, err := s.client.Threads(ctx, projectID)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.threadsByProj[projectID] = s.reconcileProjectThreadsLocked(projectID, threads)
	var all []Thread
	for _, list := range s.threadsByProj {
		all = append(all, list...)
	}
	s.threads = SortThreads(all)
	// 整份列表重载可能带来新的待处理请求/运行标记。
	s.bumpThreadsRuntimeLocked()
	if s.collapsedProj == nil {
		s.collapsedProj = make(map[string]bool)
	}
	s.collapsedProj[projectID] = false
	s.mu.Unlock()
	s.invalidate()
	return nil
}

// createThreadInWorktree 创建临时会话，首次有草稿并转正后才迁入 Worktree。
// 迁入失败时新建的会话保留，仅提示错误。
func (s *chatState) createThreadInWorktree(projectID string) {
	s.createProvisionalThread(projectID, true)
}

// openWorktreeManage 打开项目的 Worktree 管理模态框并开始扫描。
func (s *chatState) openWorktreeManage(projectID, projectPath string) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.manageOpen = true
	ws.manageProjectPath = projectPath
	ws.items = nil
	ws.scanErr = ""
	ws.mu.Unlock()
	s.scanWorktrees()
}

// scanWorktrees 在后台扫描 Worktree，扫描期间显示「扫描中…」。
func (s *chatState) scanWorktrees() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.scanning = true
	ws.scanErr = ""
	ws.scanSeq++
	seq := ws.scanSeq
	ws.mu.Unlock()
	s.invalidate()

	go func() {
		items, err := s.client.ScanWorktrees(context.Background())
		ws.mu.Lock()
		if ws.scanSeq == seq {
			ws.scanning = false
			if err != nil {
				ws.scanErr = err.Error()
				ws.items = nil
			} else {
				ws.items = items
			}
		}
		ws.mu.Unlock()
		s.invalidate()
	}()
}

// cleanSafeWorktrees 清理安全的 Worktree，成功后重新扫描并刷新当前会话的 Git 状态。
func (s *chatState) cleanSafeWorktrees() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	if ws.cleaning {
		ws.mu.Unlock()
		return
	}
	ws.cleaning = true
	ws.mu.Unlock()
	s.invalidate()

	go func() {
		n, err := s.client.CleanSafeWorktrees(context.Background())
		ws.mu.Lock()
		ws.cleaning = false
		ws.mu.Unlock()
		if err != nil {
			s.setToast(err.Error())
			s.invalidate()
			return
		}
		s.setToast(locale.T("sideWorktreeCleaned", "count", n))
		s.scanWorktrees()
		if n > 0 {
			s.mu.Lock()
			tid := s.selectedThreadID
			s.mu.Unlock()
			if tid != "" {
				s.gitChanged(tid)
			}
		}
	}()
}

// openWorktreeMove 打开会话迁入 Worktree 的模态框，默认勾选迁移未提交改动。
func (s *chatState) openWorktreeMove(threadID string) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveOpen = true
	ws.moveThreadID = threadID
	ws.moveBranch = ""
	ws.moveTransfer = true
	ws.moving = false
	ws.mu.Unlock()
	s.invalidate()
}

func (s *chatState) closeWorktreeMove() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveOpen = false
	ws.moveThreadID = ""
	ws.moveBranch = ""
	ws.mu.Unlock()
	s.invalidate()
}

// submitWorktreeMove 执行迁入，成功后关闭模态框并刷新会话列表。
func (s *chatState) submitWorktreeMove() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	if ws.moving || ws.moveThreadID == "" {
		ws.mu.Unlock()
		return
	}
	ws.moving = true
	id := ws.moveThreadID
	branch := strings.TrimSpace(ws.moveBranch)
	transfer := ws.moveTransfer
	ws.mu.Unlock()
	s.invalidate()

	go func() {
		ctx := context.Background()
		err := s.client.MoveToWorktree(ctx, id, branch, transfer)
		ws.mu.Lock()
		ws.moving = false
		ws.mu.Unlock()
		if err != nil {
			s.setToast(err.Error())
			s.invalidate()
			return
		}
		s.closeWorktreeMove()
		s.setToast(locale.T("sideWorktreeMoved"))
		s.mu.Lock()
		var projectID string
		for _, th := range s.threads {
			if th.ID == id {
				projectID = th.ProjectID
				break
			}
		}
		s.mu.Unlock()
		s.refreshProjectThreads(ctx, projectID)
		s.gitChanged(id)
	}()
}

func renderWorktreeManageModal(s *chatState) {
	c := ui.Current()
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	open := ws.manageOpen
	projectPath := ws.manageProjectPath
	scanning := ws.scanning
	scanErr := ws.scanErr
	cleaning := ws.cleaning
	var items []WorktreeInfo
	for _, it := range ws.items {
		if it.ProjectPath == projectPath {
			items = append(items, it)
		}
	}
	ws.mu.Unlock()
	if !open {
		modalDragReset(modalDragWorktreeManage)
		return
	}

	closeManage := func() {
		ws.mu.Lock()
		ws.manageOpen = false
		ws.mu.Unlock()
		s.invalidate()
	}

	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragWorktreeManage, 480, 500, min(360, max(0, winW-modalDragPanelInset)), min(240, max(0, winH-modalDragPanelInset)), winW, winH)
	modalDragModal(modalDragWorktreeManage, &open, func() {
		ui.Column().Key("modal-worktree-card").
			Style(ui.Style{Width: style.Px(width), Height: style.Px(
				height), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusLG, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragWorktreeManage, ui.Row().Key("modal-worktree-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("sideWorktreeManageTitle")).
						Style(ui.Style{FontSize: sidebarFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))

				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case scanning:
					ui.Row().Key("modal-worktree-scanning").
						Style(ui.Style{Gap: Space2, Align: style.Center}).
						Children(func() {
							LoadingIndicator(nil, "", IconSM, ThemeAccent())
							ui.Text(locale.T("sideWorktreeScanning")).
								Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemeSecondaryText()})
						})
				case scanErr != "":
					ui.Row().Key("modal-worktree-error").
						Style(ui.Style{Gap: Space3, Align: style.Center}).
						Children(func() {
							ui.Text(scanErr).
								Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemeDanger()})
							// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
							Button(ButtonOpts{
								Text:    locale.T("commonRetry"),
								Variant: ButtonSecondary,
								OnClick: func() {
									s.scanWorktrees()
								},
							})
						})
				case len(items) == 0:
					ui.Text(locale.T("sideWorktreeNone")).
						Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemeSecondaryText()})
				default:
					ui.ScrollView().Key("modal-worktree-scroll").Style(ui.Style{MaxHeight: style.Px(max(0, height-180)), Grow: 1}).Children(func() {
						ui.Column().Key("modal-worktree-list").
							Style(ui.Style{Width: style.Fill, Gap: Space0}).
							Children(func() {
								for _, it := range items {
									renderWorktreeRow(it)
								}
							})
					})
				}

				ui.Row().Key("modal-worktree-actions").
					Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:    locale.T("commonClose"),
							Variant: ButtonSecondary,
							OnClick: func() {
								closeManage()
							},
						})
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:     locale.T("sideWorktreeCleanSafe"),
							Variant:  ButtonPrimary,
							Disabled: scanning,
							Loading:  cleaning,
							OnClick: func() {
								s.cleanSafeWorktrees()
							},
						})
					})
				modalResizeGrips(modalDragWorktreeManage, width, height)
			})
	})
	if !open {
		modalDragReset(modalDragWorktreeManage)
		closeManage()
	}
}

func renderWorktreeRow(it WorktreeInfo) {
	key := "modal-worktree-row-" + it.Path
	ui.Row().Key(key).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space2, Space3), Gap: Space3, Align: style.Center}).
		Children(func() {
			ui.Text(filepath.Base(it.Path)).
				Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
			ui.Text(it.Branch).
				Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Grow: 1})
			ui.Text(formatFileSize(it.SizeBytes)).
				Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: ThemeSecondaryText()})
			ui.Text(locale.T("sideWorktreeAgeDays", "days", it.AgeDays)).
				Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: ThemeSecondaryText()})
			if it.Merged {
				renderWorktreeTag(key+"-merged", locale.T("sideWorktreeMerged"), ThemeAccent())
			}
			if it.Active {
				renderWorktreeTag(key+"-active", locale.T("sideWorktreeActive"), ThemeDanger())
			}
		})
}

func renderWorktreeTag(key, text string, color style.Color) {
	ui.Row().Key(key).
		Style(ui.Style{Padding: style.Pad(Hairline, Space2), Radius: RadiusXS, Background: color.Alpha(0.15)}).
		Children(func() {
			ui.Text(text).
				Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: color})
		})
}

func renderWorktreeMoveModal(s *chatState) {
	c := ui.Current()
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	open := ws.moveOpen
	moving := ws.moving
	ws.mu.Unlock()
	if !open {
		modalDragReset(modalDragWorktreeMove)
		return
	}

	const worktreeMoveModalHeight = 240
	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragWorktreeMove, 380, worktreeMoveModalHeight, 360, 160, winW, winH)
	modalDragModal(modalDragWorktreeMove, &open, func() {
		ui.Column().Key("modal-worktree-move-card").
			Label("modal-worktree-move-card").
			Style(ui.Style{Width: style.Px(width), Height: style.Px(
				height), Background: ThemeSurface(), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusLG, Padding: style.Pad(

				Space5), Gap: Space4}).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragWorktreeMove, ui.Row().Key("modal-worktree-move-title-row").Style(ui.Style{Width: style.Fill}).Children(func() {
					ui.Text(locale.T("sideWorktreeMoveTitle")).
						Style(ui.Style{FontSize: sidebarFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
				}))

				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ws.moveBranch in a *ui.Signal and pass it
				in := ui.TextInput(&ws.moveBranch).Key("modal-worktree-move-input").
					Placeholder(locale.T("sideWorktreeMovePlaceholder")).
					Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemePrimaryText(), Background: ThemeHover().Alpha(0.25), BorderColor: ThemeBorder(), BorderWidth: 1, Radius: RadiusSM, Padding: style.Pad(

						Space2, Space4), Width: style.Fill}).
					AutoFocus()
				in.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						s.submitWorktreeMove()
						return true
					}
					if k.Key == ui.KeyEscape {
						s.closeWorktreeMove()
						return true
					}
					return false
				})

				ui.Row().Key("modal-worktree-move-transfer").
					Style(ui.Style{Gap: Space2, Align: style.Center}).
					Children(func() {
						// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep ws.moveTransfer in a *ui.Signal and pass it
						ui.Toggle(&ws.moveTransfer, locale.T("sideWorktreeMoveTransfer")).Key("modal-worktree-move-transfer-check")
						ui.Text(locale.T("sideWorktreeMoveTransfer")).
							Style(ui.Style{FontSize: sidebarFont(TypeBody), TextColor: ThemePrimaryText()})
					})

				ui.Row().Key("modal-worktree-move-actions").
					Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							OnClick: func() {
								s.closeWorktreeMove()
							},
						})
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:    locale.T("sideWorktreeMoveConfirm"),
							Variant: ButtonPrimary,
							Loading: moving,
							OnClick: func() {
								s.submitWorktreeMove()
							},
						})
					})
				modalResizeGripsMin(modalDragWorktreeMove, width, height, 360, 160)
			})
	})
	if !open {
		modalDragReset(modalDragWorktreeMove)
		s.closeWorktreeMove()
	}
}

func (s *chatState) openMoveToProjectModal(threadID string) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveToProjectOpen = true
	ws.moveToProjectThreadID = threadID
	ws.movingToProject = false
	ws.mu.Unlock()
	ws.moveToProjectList.reset()
	s.invalidate()
}

func (s *chatState) closeMoveToProjectModal() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveToProjectOpen = false
	ws.moveToProjectThreadID = ""
	ws.mu.Unlock()
	s.invalidate()
}

func (s *chatState) submitMoveToProject(projectID string) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	if ws.movingToProject || ws.moveToProjectThreadID == "" {
		ws.mu.Unlock()
		return
	}
	ws.movingToProject = true
	threadID := ws.moveToProjectThreadID
	ws.mu.Unlock()
	s.invalidate()

	oldProjectID := s.chatsProjectID()
	go func() {
		err := s.client.MoveThreadToProject(threadID, projectID)
		ws.mu.Lock()
		ws.movingToProject = false
		ws.mu.Unlock()
		if err != nil {
			s.setToast(err.Error())
			s.invalidate()
			return
		}
		s.closeMoveToProjectModal()
		s.mu.Lock()
		for i := range s.threads {
			if s.threads[i].ID == threadID {
				s.threads[i].ProjectID = projectID
			}
		}
		if oldProjectID != "" {
			oldList := s.threadsByProj[oldProjectID]
			for i := range oldList {
				if oldList[i].ID == threadID {
					moved := oldList[i]
					moved.ProjectID = projectID
					s.threadsByProj[oldProjectID] = append(oldList[:i], oldList[i+1:]...)
					s.threadsByProj[projectID] = append([]Thread{moved}, s.threadsByProj[projectID]...)
					break
				}
			}
		}
		if s.collapsedProj == nil {
			s.collapsedProj = make(map[string]bool)
		}
		s.collapsedProj[projectID] = false
		s.mu.Unlock()
		s.selectThread(threadID)
		if oldProjectID != "" {
			s.loadThreads(oldProjectID, false)
		}
		s.loadThreads(projectID, false)
	}()
}

func renderMoveToProjectPopover(s *chatState, threadID string, anchor ui.Element) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	open := ws.moveToProjectOpen && ws.moveToProjectThreadID == threadID
	moving := ws.movingToProject
	ws.mu.Unlock()
	if !open {
		return
	}

	s.mu.Lock()
	projects := make([]Project, len(s.projects))
	copy(projects, s.projects)
	s.mu.Unlock()
	projects = withoutProjects(projects, s.stewardProjectID(), s.chatsProjectID())

	items := make([]searchListItem, 0, len(projects))
	for _, p := range projects {
		items = append(items, searchListItem{ID: p.ID, Title: p.Name})
	}

	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(anchor, &open, s.closeMoveToProjectModal, func() {
		popoverCard(ui.Column().Key("move-to-project-content")).
			Label(locale.T("sideThreadMoveToProject")).
			Style(ui.Style{Width: 320, Padding: style.Pad(
				Space2), Gap: Space1}).
			Children(func() {
				searchList(searchListProps{
					Key:         "move-to-project",
					Label:       locale.T("sideThreadSearchProject"),
					Placeholder: locale.T("sideThreadMoveToProjectPlaceholder"),
					Empty:       locale.T("sideThreadNoMatchingProject"),
					Items:       items,
					State:       &ws.moveToProjectList,
					Disabled:    moving,
					OnSelect:    s.submitMoveToProject,
					OnDismiss:   s.closeMoveToProjectModal,
					Invalidate:  s.invalidate,
				})
			})
	})
}
