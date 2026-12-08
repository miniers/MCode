package mcodeui

import (
	"context"
	"fmt"
	"maps"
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

	// sidebarBuildFrameHook 与 sidebarProjectsRenderHook 仅用于测试观测侧栏计算与项目区重建次数。
	sidebarBuildFrameHook     func()
	sidebarProjectsRenderHook func()
)

const (
	sidebarFNVOffset64 uint64 = 14695981039346656037
	sidebarFNVPrime64  uint64 = 1099511628211

	sidebarTinyIconSize      float32 = 10
	sidebarRowMetaIconSize   float32 = 11
	sidebarRowActionIconSize float32 = 12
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

type sidebarSigPub[T comparable] struct {
	sig *ui.Signal[T]
	seq uint64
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

	dormantByProj    map[string]sidebarDormantSplitCache
	latchedHoverRows int

	queryPub       sidebarSigPub[string]
	dormantProjPub sidebarSigPub[bool]
	activityPub    sidebarSigPub[bool]
	focusInputPub  sidebarSigPub[uint64]
	latchRevPub    sidebarSigPub[uint64]
	extraRevPub    sidebarSigPub[uint64]
	settingsRevPub sidebarSigPub[uint64]
	beesRevPub     sidebarSigPub[uint64]
	aiWorktreePub  sidebarSigPub[uint64]
}

const sidebarDormantProjectWindow = 14 * 24 * time.Hour

var sidebarProjectNow = time.Now

func ensureSidebarSearchStateLocked(s *chatState) *sidebarSearchState {
	state := sidebarSearch[s]
	if state == nil {
		state = &sidebarSearchState{}
		sidebarSearch[s] = state
	}
	return state
}

func bindSidebarUIContext(s *chatState) {
	if s == nil {
		return
	}
	if c := ui.Current(); c != nil {
		s.bindUIContext(c)
	}
}

func sidebarSignalOf[T comparable](s *chatState, getPub func(*sidebarSearchState) *sidebarSigPub[T], initFn func(*sidebarSearchState) T) *ui.Signal[T] {
	if s == nil {
		var zero T
		return ui.NewSignal(zero)
	}
	sidebarMu.Lock()
	st := ensureSidebarSearchStateLocked(s)
	p := getPub(st)
	sig := p.sig
	if sig == nil {
		sig = ui.NewSignal(initFn(st))
		p.sig = sig
	}
	sidebarMu.Unlock()
	return sig
}

func publishSidebarSignalValue[T comparable](s *chatState, getPub func(*sidebarSearchState) *sidebarSigPub[T], val T) {
	if s == nil {
		return
	}
	sidebarMu.Lock()
	st := ensureSidebarSearchStateLocked(s)
	p := getPub(st)
	p.seq++
	seq := p.seq
	sig := p.sig
	if sig == nil {
		sidebarMu.Unlock()
		return
	}
	sidebarMu.Unlock()

	postFileManagerUI(s, nil, func() {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		sidebarMu.Lock()
		stale := p.sig != sig || p.seq != seq
		sidebarMu.Unlock()
		if stale {
			return
		}
		sig.Set(val)
	})
}

func bumpSidebarCounterSignal(s *chatState, getPub func(*sidebarSearchState) *sidebarSigPub[uint64]) {
	if s == nil {
		return
	}
	sidebarMu.Lock()
	st := ensureSidebarSearchStateLocked(s)
	p := getPub(st)
	p.seq++
	seq := p.seq
	sig := p.sig
	if sig == nil {
		sidebarMu.Unlock()
		return
	}
	sidebarMu.Unlock()

	postFileManagerUI(s, nil, func() {
		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		sidebarMu.Lock()
		stale := p.sig != sig || p.seq != seq
		sidebarMu.Unlock()
		if stale {
			return
		}
		sig.Set(seq)
	})
}

func sidebarSearchQuerySignal(s *chatState) *ui.Signal[string] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[string] { return &st.queryPub }, func(st *sidebarSearchState) string { return st.query })
}

func setSidebarSearchQuery(s *chatState, q string) {
	if s == nil {
		return
	}
	sidebarMu.Lock()
	st := ensureSidebarSearchStateLocked(s)
	changed := st.query != q
	st.query = q
	sidebarMu.Unlock()
	if changed {
		publishSidebarSignalValue(s, func(st *sidebarSearchState) *sidebarSigPub[string] { return &st.queryPub }, q)
	}
}

func sidebarDormantProjectsOpenSignal(s *chatState) *ui.Signal[bool] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[bool] { return &st.dormantProjPub }, func(st *sidebarSearchState) bool { return st.dormantProjectsOpen })
}

func sidebarActivitySignal(s *chatState) *ui.Signal[bool] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[bool] { return &st.activityPub }, func(*sidebarSearchState) bool { return s.activityViewEnabled() })
}

func publishSidebarActivitySignal(s *chatState, enabled bool) {
	publishSidebarSignalValue(s, func(st *sidebarSearchState) *sidebarSigPub[bool] { return &st.activityPub }, enabled)
}

func sidebarSearchFocusSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.focusInputPub }, func(st *sidebarSearchState) uint64 { return st.focusInputPub.seq })
}

func bumpSidebarSearchFocusSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.focusInputPub })
}

func sidebarLatchSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.latchRevPub }, func(st *sidebarSearchState) uint64 { return st.latchRevPub.seq })
}

func bumpSidebarLatchSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.latchRevPub })
}

func sidebarExtraSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.extraRevPub }, func(st *sidebarSearchState) uint64 { return st.extraRevPub.seq })
}

func bumpSidebarExtraSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.extraRevPub })
}

func sidebarSettingsSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.settingsRevPub }, func(st *sidebarSearchState) uint64 { return st.settingsRevPub.seq })
}

func bumpSidebarSettingsSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.settingsRevPub })
}

func sidebarBeesSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.beesRevPub }, func(st *sidebarSearchState) uint64 { return st.beesRevPub.seq })
}

func bumpSidebarBeesSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.beesRevPub })
}

func bumpAllSidebarBeesSignals() {
	sidebarMu.Lock()
	states := make([]*chatState, 0, len(sidebarSearch))
	for s := range sidebarSearch {
		if s != nil {
			states = append(states, s)
		}
	}
	sidebarMu.Unlock()
	for _, s := range states {
		bumpSidebarBeesSignal(s)
	}
}

func sidebarAIWorktreeSignal(s *chatState) *ui.Signal[uint64] {
	return sidebarSignalOf(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.aiWorktreePub }, func(st *sidebarSearchState) uint64 { return st.aiWorktreePub.seq })
}

func bumpSidebarAIWorktreeSignal(s *chatState) {
	bumpSidebarCounterSignal(s, func(st *sidebarSearchState) *sidebarSigPub[uint64] { return &st.aiWorktreePub })
}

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
	state := ensureSidebarSearchStateLocked(s)
	changed := state.dormantProjectsOpen != open
	state.dormantProjectsOpen = open
	sidebarMu.Unlock()
	if changed {
		publishSidebarSignalValue(s, func(st *sidebarSearchState) *sidebarSigPub[bool] { return &st.dormantProjPub }, open)
	}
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
		s.publishCatalog()
		s.invalidate()
	}()
}

func installProjectPathFocusHook(s *chatState) {
	if s == nil {
		return
	}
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
	catalogSeq      uint64
	collapsedDigest uint64
	beesSeq         uint64
	filter          sidebarThreadFilter
	projectOrder    []string
	stewardThread   string
	chatsProjID     string
	today           time.Time
	nowMinute       time.Time
}

func (k sidebarSnapshotKey) equal(other sidebarSnapshotKey) bool {
	return k.catalogSeq == other.catalogSeq &&
		k.collapsedDigest == other.collapsedDigest &&
		k.beesSeq == other.beesSeq &&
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

func (s *chatState) nonSelectedDraftThreadsDigestLocked() uint64 {
	if len(s.drafts) == 0 {
		return 0
	}
	var ids []string
	for tid, d := range s.drafts {
		if tid == "" || tid == s.selectedThreadID || !composerDraftNonEmpty(d) {
			continue
		}
		ids = append(ids, tid)
	}
	if len(ids) == 0 {
		return 0
	}
	sort.Strings(ids)
	h := sidebarFNVOffset64
	h = hashUint64FNV(h, uint64(len(ids)))
	for _, tid := range ids {
		h = hashStringFNV(h, tid)
	}
	return h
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
	s.mu.Lock()
	filter := s.sidebarFilter
	catalogSeq := s.catalogPub.seq
	collapsedDigest := hashBoolMap(s.collapsedProj)
	s.mu.Unlock()

	var beesSeq uint64
	if filter != sidebarFilterAll {
		sidebarMu.Lock()
		if st := sidebarSearch[s]; st != nil {
			beesSeq = st.beesRevPub.seq
		}
		sidebarMu.Unlock()
	}

	var nowMinute time.Time
	if sidebarFilterActiveWindow(filter) > 0 {
		nowMinute = now.Truncate(time.Minute)
	}
	return sidebarSnapshotKey{
		catalogSeq:      catalogSeq,
		collapsedDigest: collapsedDigest,
		beesSeq:         beesSeq,
		filter:          filter,
		projectOrder:    sidebarProjectOrder(s),
		stewardThread:   s.stewardThreadID(),
		chatsProjID:     s.chatsProjectID(),
		today:           startOfLocalDay(now),
		nowMinute:       nowMinute,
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

	row := ui.Row().Key(key).
		Style(
			style.Height(m.rowHeight),
			style.Padding(m.padY, m.padX),
			style.Margin(1, ListInset, 1, ListInset+m.folderIndent),
			style.Gap(Space2),
			style.Align(style.Center),
			style.Radius(RowCornerRadius),
			style.Hover(style.Background(hoverBg)),
		).
		Label(accessibleLabel).
		Focusable()
	focusRing(row)

	row.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})

	row.Children(func() {
		chevronIcon := IconChevronRight()
		if open {
			chevronIcon = IconChevronDown()
		}
		ui.Icon(chevronIcon).
			Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize), style.TextColor(secondaryText))

		ui.Text(label).
			Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)), style.TextColor(secondaryText), style.Grow(1), style.SingleLine(true))
	})
}

// renderSidebarFooterBar 渲染分页操作与休眠会话开关共用的底栏。
func renderSidebarFooterBar(s *chatState, m sidebarMetrics, projectID string, hasMore, canFold func() bool, hiddenCount func() int, hasDormant func() bool, dormantCount func() int, dormantOpen func() bool, onToggleDormant func()) ui.Element {
	bar := ui.Column().Key("thread-footer-"+projectID).
		Style(style.Margin(Space1, ListInset, 0, ListInset+m.folderIndent), style.Gap(Space1))
	bar.Children(func() {
		ui.Box().Key("thread-footer-divider-"+projectID).
			Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)))

		row := ui.Row().Key("thread-footer-buttons-"+projectID).
			Style(style.Width(style.Fill), style.Height(ControlSM), style.Padding(0, Space1), style.Gap(Space1), style.Align(style.Center))
		row.Children(func() {
			button := func(key string, label func() string, active func() bool, onClick func(), content func()) {
				hoverBg := ui.Untrack(ThemeHover)
				hoverText := ui.Untrack(ThemePrimaryText)
				b := ui.ButtonBase().Key(key).Label(label).OnClick(onClick).Style(
					style.Height(ControlSM), style.Padding(0, Space2), style.Radius(RadiusSM), style.Gap(Space1), style.Align(style.Center),
					style.Background(func() style.Color {
						if active != nil && active() {
							return ThemeSelected()
						}
						return style.Transparent
					}),
					style.TextColor(func() style.Color {
						if active != nil && active() {
							return ThemePrimaryText()
						}
						return ThemeSecondaryText()
					}),
					style.Hover(style.Background(hoverBg), style.TextColor(hoverText)),
				)
				focusRing(b)
				b.Children(content)
			}
			ui.Show(hasMore, func() {
				button("thread-more-"+projectID, func() string {
					return locale.T("sideSidebarLoadMoreLabel", "count", hiddenCount())
				}, nil, func() {
					s.mu.Lock()
					if s.visibleThreadsProj == nil {
						s.visibleThreadsProj = make(map[string]int)
					}
					curLimit := s.visibleThreadsProj[projectID]
					if curLimit <= 0 {
						curLimit = sidebarThreadPageInit
					}
					s.visibleThreadsProj[projectID] = curLimit + sidebarThreadPageStep
					s.threadPageEnterProj = projectID
					s.threadPageEnterAt = time.Now()
					s.mu.Unlock()
					s.publishSidebarLayout()
					s.invalidate()
				}, func() {
					ui.Text(locale.T("sideSidebarLoadMore")).Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)))
					ui.Text(func() string { return fmt.Sprintf("+%d", hiddenCount()) }).Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.FontFeatures("tnum"), style.TextColor(ThemeSecondaryText))
				})
			})

			ui.Show(canFold, func() {
				button("thread-fold-"+projectID, func() string { return locale.T("sideSidebarCollapse") }, nil, func() {
					s.mu.Lock()
					delete(s.visibleThreadsProj, projectID)
					s.mu.Unlock()
					s.publishSidebarLayout()
					s.invalidate()
				}, func() {
					ui.Text(locale.T("sideSidebarCollapse")).Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)))
				})
			})

			ui.Show(func() bool { return hasDormant() && (hasMore() || canFold()) }, func() {
				ui.Box().Key("thread-footer-spacer-"+projectID).Style(style.Grow(1), style.MinWidth(Space1))
			})
			ui.Show(hasDormant, func() {
				button("thread-dormant-"+projectID, func() string {
					key := "sideSidebarDormantExpand"
					if dormantOpen() {
						key = "sideSidebarDormantCollapse"
					}
					return locale.T(key, "count", dormantCount())
				}, dormantOpen, onToggleDormant, func() {
					ui.Text(func() string {
						if hasMore() || canFold() {
							return locale.T("sideSidebarDormantShort")
						}
						return locale.T("sideSidebarDormantFull")
					}).Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)))
					ui.Text(func() string { return fmt.Sprint(dormantCount()) }).
						Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.FontFeatures("tnum"))
					ui.Show(dormantOpen, func() {
						ui.Icon(IconChevronDown()).Label("thread-dormant-chevron-down-"+projectID).AccessHidden(true).Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize))
					})
					ui.Show(func() bool { return !dormantOpen() }, func() {
						ui.Icon(IconChevronRight()).Label("thread-dormant-chevron-right-"+projectID).AccessHidden(true).Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize))
					})
				})
			})
		})
	})
	return bar
}

// appendSidebarBulkMenuItems 向项目或临时会话标题行的右键菜单追加批量整理与撤销菜单项。
func appendSidebarBulkMenuItems(m *ui.Menu, s *chatState, projectID string, allThs []Thread) {
	// 整理会话…
	m.Item(locale.T("sideBulkMenuOrganize")).OnClick(func() {
		s.mu.Lock()
		s.bulkPopoverProjectID = projectID
		s.bulkRangeDays = 7
		s.bulkIncludePinned = false
		s.bulkIncludeDormant = false
		s.mu.Unlock()
		s.publishSidebarLayout()
		s.invalidate()
	})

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
		m.Item(locale.T("sideBulkMenuMarkAllRead")).OnClick(func() {
			s.bulkMarkRead(projectID, unreadIDs)
		})
	}

	if len(dormantIDs) > 0 {
		archiveLabel := locale.T("sideBulkMenuArchiveDormant", "count", len(dormantIDs))
		m.Item(archiveLabel).OnClick(func() {
			s.bulkArchive(projectID, dormantIDs)
		})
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
		m.Item(undoTitle).OnClick(func() {
			s.undoLastBulk()
		})
	}
}

// mountSidebarBulkPopover 挂载整理会话浮窗 Popover 并锚定在标题行上。
func mountSidebarBulkPopover(s *chatState, anchor ui.Element, projectID string) {
	bindSidebarUIContext(s)
	layoutSig := s.sidebarLayoutSignal()
	s.mu.Lock()
	initOpen := s.bulkPopoverProjectID == projectID
	s.mu.Unlock()
	bulkPopoverOpen := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		return layoutSig.Get().bulkPopoverProjectID == projectID
	}, func(want, _ bool) {
		if bulkPopoverOpen.Peek() != want {
			bulkPopoverOpen.Set(want)
		}
	})
	appPopover(anchor, bulkPopoverOpen, func() {
		s.mu.Lock()
		changed := s.bulkPopoverProjectID == projectID
		if changed {
			s.bulkPopoverProjectID = ""
		}
		s.mu.Unlock()
		if changed {
			s.publishSidebarLayout()
			s.invalidate()
		}
	}, func() {
		renderBulkPopover(s, projectID)
	})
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

type sidebarProjectBodyData struct {
	project                Project
	isCollapsed            bool
	running                bool
	holdsSelection         bool
	allThs                 []Thread
	ths                    []Thread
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

type sidebarChatsFrameData struct {
	chatsProjID       string
	showSection       bool
	isSearching       bool
	canCollapse       bool
	isCollapsed       bool
	totalCount        int
	topThs            []Thread
	recentThs         []Thread
	earlierActiveThs  []Thread
	earlierDormantThs []Thread
	visibleEarlierThs []Thread
	hiddenEarlierThs  int
	earlierOpen       bool
	threadLimit       int
	pageEnter         bool
	dormantOpen       bool
	beesByParent      map[string][]Thread
	allBeesByParent   map[string][]Thread
	hiddenBeeCount    map[string]int
}

type sidebarFrameData struct {
	snap                 *sidebarSnapshot
	now                  time.Time
	metrics              sidebarMetrics
	selectedID           string
	selectedProjectID    string
	searchQuery          string
	lowerQuery           string
	activityView         bool
	focusZoneActive      bool
	showProjectIcons     bool
	stewardVisible       bool
	chatsEarlierOpen     bool
	dormantProjectsOpen  bool
	noMatch              bool
	matchesByProject     map[string][]Thread
	chatsMatches         []Thread
	matchingThreads      []Thread
	searchActivityGroups []activityGroup
	activityGroups       []activityGroup
	stateGroups          map[string]sidebarStateGroup
	needsYouAll          []Thread
	focusThreadProjID    map[string]string
	focusBees            map[string][]Thread
	focusAllBees         map[string][]Thread
	focusHiddenBeeCount  map[string]int
	resolvedTopByProj    map[string][]Thread
	resolvedBeesByProj   map[string]map[string][]Thread
	selectedInFocusZone  bool
	beeBusyFrame         map[string]bool
	recentProjects       []Project
	dormantProjects      []Project
	recentProjectIDs     []string
	dormantProjectIDs    []string
	projBodies           map[string]sidebarProjectBodyData
	chatsData            sidebarChatsFrameData
}

func (f *sidebarFrameData) liveThread(projectID string, fallback Thread) Thread {
	if f == nil || f.snap == nil || fallback.ID == "" {
		return fallback
	}
	if projectID != "" {
		for _, th := range f.snap.threadsByProj[projectID] {
			if th.ID == fallback.ID {
				return th
			}
		}
	}
	for _, th := range f.snap.threads {
		if th.ID == fallback.ID {
			return th
		}
	}
	return fallback
}

func (s *chatState) sidebarThreadBusy(f *sidebarFrameData, th Thread) bool {
	if th.IsRunning || th.SwarmBusy {
		return true
	}
	if f != nil && f.beeBusyFrame != nil {
		return f.beeBusyFrame[th.ID]
	}
	return s.threadHasRunningBees(th.ID)
}

func sidebarFocusZoneWanted(s *chatState) bool {
	if s == nil {
		return false
	}
	q := ""
	if ptr := getSearchQuery(s); ptr != nil {
		q = strings.TrimSpace(*ptr)
	}
	return q == "" && s.sidebarFilter == sidebarFilterAll && !s.activityViewEnabled()
}

func computeSidebarMatchingThreads(s *chatState) []Thread {
	now := sidebarProjectNow()
	snap := s.sidebarSnapshotForFrame(now)
	q := ""
	if ptr := getSearchQuery(s); ptr != nil {
		q = strings.TrimSpace(*ptr)
	}
	lowerQuery := strings.ToLower(q)
	_, _, matchingThreads, _ := computeSidebarSearchResults(
		s, lowerQuery, s.activityViewEnabled(), snap.key.filter, snap.key.chatsProjID, snap.projects, snap.threadsByProj, now,
	)
	return matchingThreads
}

func (s *chatState) sidebarThreadSelectedAndHighlighted(threadID string) (selected bool, highlighted bool) {
	if s == nil || threadID == "" {
		return false, false
	}
	s.mu.Lock()
	selected = s.selectedThreadID == threadID
	idx := s.searchHighlightIndex
	s.mu.Unlock()
	if idx >= 0 {
		q := ""
		if ptr := getSearchQuery(s); ptr != nil {
			q = strings.TrimSpace(*ptr)
		}
		if q != "" {
			matches := computeSidebarMatchingThreads(s)
			if idx < len(matches) && matches[idx].ID == threadID {
				highlighted = true
			}
		}
	}
	return selected, highlighted
}

func (s *chatState) sidebarLiveThread(projectID string, fallback Thread) Thread {
	if s == nil || fallback.ID == "" {
		return fallback
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if projectID != "" {
		for _, th := range s.threadsByProj[projectID] {
			if th.ID == fallback.ID {
				return th
			}
		}
	}
	for _, th := range s.threads {
		if th.ID == fallback.ID {
			return th
		}
	}
	return fallback
}

func sidebarUpdateLatchForHover(s *chatState, delta int) {
	sidebarMu.Lock()
	st := sidebarSearch[s]
	if st == nil {
		st = &sidebarSearchState{}
		sidebarSearch[s] = st
	}
	st.latchedHoverRows += delta
	if st.latchedHoverRows < 0 {
		st.latchedHoverRows = 0
	}
	count := st.latchedHoverRows
	sidebarMu.Unlock()

	if delta > 0 {
		sidebarStateGroupLatchState.beginFrame()
		sidebarStateGroupLatchState.markRowHovered()
		sidebarStateGroupLatchState.endFrame()
	} else if count == 0 {
		sidebarStateGroupLatchState.beginFrame()
		if sidebarStateGroupLatchState.endFrame() && s != nil {
			bumpSidebarLatchSignal(s)
		}
	}
}

func sidebarHoveredLatchCount(s *chatState) int {
	sidebarMu.Lock()
	defer sidebarMu.Unlock()
	if st := sidebarSearch[s]; st != nil {
		return st.latchedHoverRows
	}
	return 0
}

func buildSidebarFrame(s *chatState) *sidebarFrameData {
	if sidebarBuildFrameHook != nil {
		sidebarBuildFrameHook()
	}

	sidebarStateGroupLatchState.beginFrame()
	if sidebarHoveredLatchCount(s) > 0 {
		sidebarStateGroupLatchState.markRowHovered()
	}

	beeBusyFrame := s.computeRunningBeeParents()
	s.beeBusyFrame = beeBusyFrame
	defer func() { s.beeBusyFrame = nil }()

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
	chatsEarlierOpen := s.chatsEarlierOpen
	dormantProjectsOpen := isSidebarDormantProjectsOpen(s)
	visibleThreadsProj := maps.Clone(s.visibleThreadsProj)
	expandedDormantProj := maps.Clone(s.expandedDormantProj)
	pageEnterProj := s.threadPageEnterProj
	pageEnterAt := s.threadPageEnterAt
	s.mu.Unlock()

	now := sidebarProjectNow()
	snap := s.sidebarSnapshotForFrame(now)
	searchQueryPtr := getSearchQuery(s)
	searchQuery := ""
	if searchQueryPtr != nil {
		searchQuery = strings.TrimSpace(*searchQueryPtr)
	}
	lowerQuery := strings.ToLower(searchQuery)

	activityView := s.activityViewEnabled()
	focusZoneActive := lowerQuery == "" && snap.key.filter == sidebarFilterAll && !activityView
	matchesByProject, chatsMatches, matchingThreads, searchActivityGroups := computeSidebarSearchResults(
		s, lowerQuery, activityView, snap.key.filter, snap.key.chatsProjID, snap.projects, snap.threadsByProj, now,
	)

	s.mu.Lock()
	if len(matchingThreads) == 0 {
		s.searchHighlightIndex = 0
	} else if s.searchHighlightIndex >= len(matchingThreads) {
		s.searchHighlightIndex = len(matchingThreads) - 1
	} else if s.searchHighlightIndex < 0 {
		s.searchHighlightIndex = 0
	}
	s.mu.Unlock()

	var stateGroups map[string]sidebarStateGroup
	var needsYouAll []Thread
	var focusThreadProjID map[string]string
	var resolvedTopByProj map[string][]Thread
	var resolvedBeesByProj map[string]map[string][]Thread
	selectedInFocusZone := false
	if focusZoneActive {
		var frameActive []Thread
		focusThreadProjID = make(map[string]string)
		resolvedTopByProj = make(map[string][]Thread, len(snap.projects)+1)
		resolvedBeesByProj = make(map[string]map[string][]Thread, len(snap.projects)+1)

		if snap.key.chatsProjID != "" {
			cTop, cBees := mergeProjectSwarmStateBees(s, snap.key.chatsProjID, selectedID, snap.chatsTopThreads, snap.chatsBeesByParent)
			resolvedTopByProj[snap.key.chatsProjID] = cTop
			resolvedBeesByProj[snap.key.chatsProjID] = cBees
			for _, th := range cTop {
				if !th.Dormant {
					frameActive = append(frameActive, th)
					focusThreadProjID[th.ID] = snap.key.chatsProjID
				}
			}
		}
		for _, p := range snap.projects {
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
		sidebarStateGroupLatchState.split(nil)
	}
	if sidebarStateGroupLatchState.endFrame() {
		bumpSidebarLatchSignal(s)
	}

	var focusBees, focusAllBees map[string][]Thread
	var focusHiddenBeeCount map[string]int
	if focusZoneActive && len(needsYouAll) > 0 {
		rawBees := make(map[string][]Thread, len(needsYouAll))
		for _, th := range needsYouAll {
			pid := focusThreadProjID[th.ID]
			if pid == "" {
				pid = th.ProjectID
			}
			if bees := resolvedBeesByProj[pid][th.ID]; len(bees) > 0 {
				rawBees[th.ID] = bees
			}
		}
		if len(rawBees) > 0 {
			focusBees, focusAllBees, focusHiddenBeeCount = filterSidebarBeesForAutoHide(s, rawBees, selectedID)
		}
	}

	m := currentSidebarMetrics(s)
	filter := snap.key.filter
	noMatch := len(matchesByProject) == 0 && len(chatsMatches) == 0
	if filter != sidebarFilterAll {
		noMatch = len(matchingThreads) == 0 && len(chatsMatches) == 0
	}

	var activityGroups []activityGroup
	if activityView && lowerQuery == "" {
		activityGroups = snap.ensureActivityGroups(now)
	}

	// 计算「临时会话」段数据
	var chatsData sidebarChatsFrameData
	chatsProjID := snap.key.chatsProjID
	if chatsProjID != "" && !activityView && !(lowerQuery != "" && noMatch) {
		isSearching := lowerQuery != ""
		chatsData.chatsProjID = chatsProjID
		chatsData.isSearching = isSearching
		chatsData.canCollapse = !isSearching && filter == sidebarFilterAll
		chatsData.isCollapsed = snap.collapsed[chatsProjID] && chatsData.canCollapse

		var rawBees map[string][]Thread
		if isSearching {
			rawThreads := withoutProvisional(chatsMatches)
			rawThreads = s.filterSidebarThreads(rawThreads, filter, now, s.threadStillBusy)
			chatsData.topThs, rawBees = GroupThreadsByParent(rawThreads)
			chatsData.topThs = SortThreads(chatsData.topThs)
			chatsData.totalCount = len(chatsData.topThs)
		} else {
			var recentThs, earlierActiveThs, earlierDormantThs []Thread
			if focusZoneActive && resolvedTopByProj[chatsProjID] != nil {
				recentThs, earlierActiveThs, earlierDormantThs = splitChatsThreadsByDay(resolvedTopByProj[chatsProjID], snap.key.today)
			} else {
				recentThs = snap.chatsRecentThreads
				earlierActiveThs = snap.chatsEarlierActiveThreads
				earlierDormantThs = snap.chatsEarlierDormantThreads
			}
			if focusZoneActive && resolvedBeesByProj[chatsProjID] != nil {
				rawBees = resolvedBeesByProj[chatsProjID]
			} else {
				rawBees = snap.chatsBeesByParent
			}
			if focusZoneActive && len(stateGroups) > 0 {
				recentThs = filterOutFocusZone(recentThs, stateGroups)
				earlierActiveThs = filterOutFocusZone(earlierActiveThs, stateGroups)
				earlierDormantThs = filterOutFocusZone(earlierDormantThs, stateGroups)
			}
			if selectedID != "" {
				promoteSelected := func(ths []Thread) ([]Thread, bool) {
					for i, th := range ths {
						if th.ID != selectedID {
							continue
						}
						recentWithSel := make([]Thread, len(recentThs)+1)
						copy(recentWithSel, recentThs)
						recentWithSel[len(recentThs)] = th
						recentThs = recentWithSel

						rest := make([]Thread, 0, len(ths)-1)
						rest = append(rest, ths[:i]...)
						rest = append(rest, ths[i+1:]...)
						return rest, true
					}
					return ths, false
				}
				var promoted bool
				earlierActiveThs, promoted = promoteSelected(earlierActiveThs)
				if !promoted {
					earlierDormantThs, _ = promoteSelected(earlierDormantThs)
				}
			}
			chatsData.recentThs = recentThs
			chatsData.earlierActiveThs = earlierActiveThs
			chatsData.earlierDormantThs = earlierDormantThs
			chatsData.totalCount = len(recentThs) + len(earlierActiveThs) + len(earlierDormantThs)
		}

		if (isSearching || filter != sidebarFilterAll) && chatsData.totalCount == 0 {
			chatsData.showSection = false
		} else {
			chatsData.showSection = true
			chatsData.beesByParent, chatsData.allBeesByParent, chatsData.hiddenBeeCount = filterSidebarBeesForAutoHide(s, rawBees, selectedID)
			chatsData.earlierOpen = chatsEarlierOpen
			chatsData.threadLimit = visibleThreadsProj[chatsProjID]
			if chatsData.threadLimit <= 0 {
				chatsData.threadLimit = sidebarThreadPageInit
			}
			chatsData.pageEnter = pageEnterProj == chatsProjID && !pageEnterAt.IsZero() && time.Since(pageEnterAt) < 2*DurBase
			chatsData.visibleEarlierThs, chatsData.hiddenEarlierThs = visibleThreadWindow(chatsData.earlierActiveThs, chatsData.threadLimit, selectedID, false)
			chatsData.dormantOpen = expandedDormantProj[chatsProjID]
		}
	}

	// 计算每个项目的渲染体与分组
	projBodies := make(map[string]sidebarProjectBodyData, len(snap.projects))
	buildProjectBody := func(pVal Project) (sidebarProjectBodyData, bool) {
		isCollapsed := snap.collapsed[pVal.ID] && lowerQuery == ""
		allThs := snap.bulkThreadsByProj[pVal.ID]
		ths := snap.threadsByProj[pVal.ID]
		if lowerQuery != "" {
			var ok bool
			ths, ok = matchesByProject[pVal.ID]
			if !ok {
				return sidebarProjectBodyData{}, false
			}
		}
		if filter != sidebarFilterAll && len(ths) == 0 {
			return sidebarProjectBodyData{}, false
		}

		projectRunning := false
		if isCollapsed {
			for _, th := range ths {
				if !th.Dormant && s.threadStillBusy(th) {
					projectRunning = true
					break
				}
			}
		}

		b := sidebarProjectBodyData{
			project:     pVal,
			isCollapsed: isCollapsed,
			running:     projectRunning,
			allThs:      allThs,
			ths:         ths,
		}
		prepareProjectBody := func() {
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
			b.beesByParent, b.allBeesByParent, b.hiddenBeeCountByParent = filterSidebarBeesForAutoHide(s, rawBees, selectedID)
			b.activeThs, b.dormantThs = splitAndSortProjectThreads(s, pVal.ID, topThs)
			b.restThs = b.activeThs
			if focusZoneActive && len(stateGroups) > 0 {
				b.restThs = make([]Thread, 0, len(b.activeThs))
				for _, th := range b.activeThs {
					if stateGroups[th.ID] == sidebarStateGroupNone {
						b.restThs = append(b.restThs, th)
					}
				}
			}
			b.threadLimit = visibleThreadsProj[pVal.ID]
			b.pageEnter = pageEnterProj == pVal.ID && !pageEnterAt.IsZero() && time.Since(pageEnterAt) < 2*DurBase
			if len(b.dormantThs) > 0 {
				b.isDormantOpen = expandedDormantProj[pVal.ID] || lowerQuery != ""
			}
			if b.threadLimit <= 0 {
				b.threadLimit = sidebarThreadPageInit
			}
			b.visibleThs, b.hiddenThs = visibleThreadWindow(b.restThs, b.threadLimit, selectedID, lowerQuery != "")
		}

		if !isCollapsed {
			prepareProjectBody()
		}
		if selectedID != "" && selectedProjectID == pVal.ID && !selectedInFocusZone {
			b.holdsSelection = projectHoldsSidebarSelection(
				pVal.ID,
				selectedID,
				selectedProjectID,
				isCollapsed,
				selectedInFocusZone,
				b.visibleThs,
				b.dormantThs,
				b.isDormantOpen,
				b.beesByParent,
			)
		}
		return b, true
	}

	var recentProjects, dormantProjects []Project
	var recentProjectIDs, dormantProjectIDs []string
	if lowerQuery == "" && filter == sidebarFilterAll {
		recentProjects, dormantProjects = splitRecentAndDormantProjects(snap.projects, snap.bulkThreadsByProj, selectedID, s.threadStillBusy, now)
		for _, p := range recentProjects {
			if b, ok := buildProjectBody(p); ok {
				projBodies[p.ID] = b
				recentProjectIDs = append(recentProjectIDs, p.ID)
			}
		}
		for _, p := range dormantProjects {
			if b, ok := buildProjectBody(p); ok {
				projBodies[p.ID] = b
				dormantProjectIDs = append(dormantProjectIDs, p.ID)
			}
		}
	} else {
		for _, p := range snap.projects {
			if b, ok := buildProjectBody(p); ok {
				projBodies[p.ID] = b
				recentProjectIDs = append(recentProjectIDs, p.ID)
			}
		}
	}

	// 按最终渲染顺序同步更新 sidebarSearch[s].visible，供 s.visibleThreads() 使用。
	var visible []Thread
	appendNonDormant := func(ths []Thread) {
		for _, th := range ths {
			if !th.Dormant {
				visible = append(visible, th)
			}
		}
	}
	if activityView {
		groups := activityGroups
		if lowerQuery != "" {
			groups = searchActivityGroups
		}
		for _, g := range groups {
			appendNonDormant(g.Threads)
		}
	} else if !(lowerQuery != "" && noMatch) {
		if focusZoneActive {
			appendNonDormant(needsYouAll)
		}
		if chatsData.showSection {
			if chatsData.isSearching {
				appendNonDormant(chatsData.topThs)
			} else if !chatsData.isCollapsed {
				appendNonDormant(chatsData.recentThs)
				if chatsData.earlierOpen && len(chatsData.earlierActiveThs) > 0 {
					appendNonDormant(chatsData.visibleEarlierThs)
				}
			}
		}
		for _, pid := range recentProjectIDs {
			b := projBodies[pid]
			if !b.isCollapsed {
				appendNonDormant(b.visibleThs)
			}
		}
		if dormantProjectsOpen && lowerQuery == "" && filter == sidebarFilterAll {
			for _, pid := range dormantProjectIDs {
				b := projBodies[pid]
				if !b.isCollapsed {
					appendNonDormant(b.visibleThs)
				}
			}
		}
	}
	sidebarMu.Lock()
	ensureSidebarSearchStateLocked(s).visible = visible
	sidebarMu.Unlock()

	return &sidebarFrameData{
		snap:                 snap,
		now:                  now,
		metrics:              m,
		selectedID:           selectedID,
		selectedProjectID:    selectedProjectID,
		searchQuery:          searchQuery,
		lowerQuery:           lowerQuery,
		activityView:         activityView,
		focusZoneActive:      focusZoneActive,
		showProjectIcons:     projectIconsEnabled(s),
		stewardVisible:       sidebarStewardSectionVisible(s),
		chatsEarlierOpen:     chatsEarlierOpen,
		dormantProjectsOpen:  dormantProjectsOpen,
		noMatch:              noMatch,
		matchesByProject:     matchesByProject,
		chatsMatches:         chatsMatches,
		matchingThreads:      matchingThreads,
		searchActivityGroups: searchActivityGroups,
		activityGroups:       activityGroups,
		stateGroups:          stateGroups,
		needsYouAll:          needsYouAll,
		focusThreadProjID:    focusThreadProjID,
		focusBees:            focusBees,
		focusAllBees:         focusAllBees,
		focusHiddenBeeCount:  focusHiddenBeeCount,
		resolvedTopByProj:    resolvedTopByProj,
		resolvedBeesByProj:   resolvedBeesByProj,
		selectedInFocusZone:  selectedInFocusZone,
		beeBusyFrame:         beeBusyFrame,
		recentProjects:       recentProjects,
		dormantProjects:      dormantProjects,
		recentProjectIDs:     recentProjectIDs,
		dormantProjectIDs:    dormantProjectIDs,
		projBodies:           projBodies,
		chatsData:            chatsData,
	}
}

type sidebarFrameLayoutKey struct {
	filter          sidebarThreadFilter
	chatsEarlier    bool
	collapsedDigest uint64
	dormantDigest   uint64
	visibleDigest   uint64
}

func hashBoolMap(m map[string]bool) uint64 {
	if len(m) == 0 {
		return 0
	}
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sidebarFNVOffset64
	h = hashUint64FNV(h, uint64(len(keys)))
	for _, k := range keys {
		h = hashStringFNV(h, k)
	}
	return h
}

func hashIntMap(m map[string]int) uint64 {
	if len(m) == 0 {
		return 0
	}
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v != 0 {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	h := sidebarFNVOffset64
	h = hashUint64FNV(h, uint64(len(keys)))
	for _, k := range keys {
		h = hashStringFNV(h, k)
		h = hashUint64FNV(h, uint64(m[k]))
	}
	return h
}

type sidebarContentMode uint8

const (
	sidebarModeTree sidebarContentMode = iota
	sidebarModeActivity
	sidebarModeNoResults
)

func renderSidebar(s *chatState) {
	bindSidebarUIContext(s)
	c := ui.Current()
	sidebarMu.Lock()
	ensureSidebarSearchStateLocked(s)
	sidebarMu.Unlock()

	installProjectPathFocusHook(s)
	refreshProjectPathStatus(s)

	catalogSig := s.catalogSignal()
	selectionSig := s.selectionSignal()
	layoutSig := s.sidebarLayoutSignal()
	composerInputSig := s.composerInputSignal()
	searchQuerySig := sidebarSearchQuerySignal(s)
	dormantProjOpenSig := sidebarDormantProjectsOpenSignal(s)
	activitySig := sidebarActivitySignal(s)
	focusInputSeqSig := sidebarSearchFocusSignal(s)
	latchRevSig := sidebarLatchSignal(s)
	extraRevSig := sidebarExtraSignal(s)
	settingsRevSig := sidebarSettingsSignal(s)
	beesRevSig := sidebarBeesSignal(s)

	ui.Watch(func() [2]uint64 {
		return [2]uint64{catalogSig.Get().rev, settingsRevSig.Get()}
	}, func(_, _ [2]uint64) {
		installProjectPathFocusHook(s)
		refreshProjectPathStatus(s)
	})

	searchFocusedSig := ui.NewSignal(false)
	triggerSearchFocus := func() {
		s.mu.Lock()
		wantFocus := s.searchFocusInput
		if wantFocus {
			s.searchFocusInput = false
		}
		s.mu.Unlock()
		if wantFocus {
			searchFocusedSig.Set(true)
			c.Post(func() {
				searchFocusedSig.Set(false)
			})
		}
	}
	ui.Watch(focusInputSeqSig.Get, func(_, _ uint64) {
		triggerSearchFocus()
	})

	layoutDepsMemo := ui.NewMemo(func() sidebarFrameLayoutKey {
		l := layoutSig.Get()
		return sidebarFrameLayoutKey{
			filter:          l.sidebarFilter,
			chatsEarlier:    l.chatsEarlierOpen,
			collapsedDigest: hashBoolMap(l.collapsedProj),
			dormantDigest:   hashBoolMap(l.expandedDormantProj),
			visibleDigest:   hashIntMap(l.visibleThreadsProj),
		}
	})

	draftThreadsDigestMemo := ui.NewMemo(func() uint64 {
		_ = composerInputSig.Get().rev
		_ = selectionSig.Get()
		if s == nil {
			return 0
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.nonSelectedDraftThreadsDigestLocked()
	})

	frameMemo := ui.NewMemo(func() *sidebarFrameData {
		_ = c.Locale()
		_ = catalogSig.Get().rev
		_ = selectionSig.Get()
		_ = layoutDepsMemo.Get()
		_ = draftThreadsDigestMemo.Get()
		_ = searchQuerySig.Get()
		_ = dormantProjOpenSig.Get()
		_ = activitySig.Get()
		_ = latchRevSig.Get()
		_ = extraRevSig.Get()
		_ = settingsRevSig.Get()
		_ = beesRevSig.Get()
		return buildSidebarFrame(s)
	})

	ui.Column().Key("sidebar-column").Style(
		style.Width(style.Fill), style.Height(style.Fill),
		style.Background(style.Palette.Background),
	).Children(func() {
		// 1. 顶部避让系统窗口按钮：macOS 在交通灯占位基础上额外加 Space2 留白，Windows 按钮在右侧，占位为 0。
		ui.Box().Key("traffic-light-pad").Style(style.Height(func() float32 {
			topOffset := titleBarTopOffset()
			if topOffset > 0 {
				return topOffset + Space2
			}
			return topOffset
		})).DragWindow()

		// 2. 顶部工具栏：搜索输入框占满整行，内部右侧嵌入过滤与动态视图按钮，行内空白处仍能拖动窗口。
		topBarStyle := style.Of(style.Padding(Space1, ListInset, Space1, ListInset), style.Gap(Space2), style.Align(style.Center), style.Height(func() style.Length {
			if height := sidebarTopBarHeight(titleBarTopOffset()); height > 0 {
				return style.Px(height)
			}
			return style.Auto
		}))
		ui.Row().Key("sidebar-top-bar").
			DragWindow().
			Style(topBarStyle).
			Children(func() {
				// 搜索输入框（根据标题即时过滤，上下键移动高亮，回车打开会话）；
				// 右侧内嵌过滤与动态视图按钮，搜索框占满整行。
				SearchField(TextFieldProps{
					Key:         "sidebar-search-field",
					Value:       searchQuerySig,
					Placeholder: locale.T("sideSidebarSearchPlaceholder"),
					Label:       locale.T("sideSidebarSearchPlaceholder"),
					Clearable:   true,
					Focused:     searchFocusedSig.Get,
					OnChange: func(val string) {
						sidebarMu.Lock()
						ensureSidebarSearchStateLocked(s).query = val
						sidebarMu.Unlock()
						s.mu.Lock()
						s.searchHighlightIndex = 0
						s.mu.Unlock()
						s.publishSidebarLayout()
						s.invalidate()
					},
					// 上下键移动高亮，回车打开高亮会话。
					OnKeyDown: func(k ui.TextKey) bool {
						return s.handleSearchKey(k, computeSidebarMatchingThreads(s))
					},
					Trailing: func() {
						// 过滤入口固定放在搜索框内右侧、动态视图开关旁，保证任意视图下过滤状态都可见、可清除。
						renderSidebarFilterControl(s)
						// 动态视图开关：铃铛图标按钮（开启时用强调色高亮底），与 ⌥⌘U 共用入口
						activityMemo := ui.NewMemo(func() bool {
							return activitySig.Get()
						})
						activityBtn := IconButton(IconButtonProps{
							Key:     "sidebar-activity-btn",
							Icon:    IconBell(),
							Size:    ControlXS,
							Variant: ButtonGhost,
							Label:   locale.T("sideActivityEnableTip", "keys", shortcutDisplay("⌥⌘U")),
							Active:  activityMemo.Get,
							OnClick: func() {
								s.toggleActivityView()
							},
						})
						activityBtn.Label(func() string {
							if activityMemo.Get() {
								return locale.T("sideActivityDisableTip", "keys", shortcutDisplay("⌥⌘U"))
							}
							return locale.T("sideActivityEnableTip", "keys", shortcutDisplay("⌥⌘U"))
						})
					},
				}).Style(style.Grow(1)).Label(locale.T("sideSidebarSearchBoxLabel"))
			})

		// 回落态（搜索/过滤/动态视图）没有顶部聚焦区，总管段留在列表上方保持可达；
		// 启用聚焦区时总管行作为聚焦区第一行渲染在滚动区顶部。
		showTopStewardMemo := ui.NewMemo(func() bool {
			q := strings.TrimSpace(searchQuerySig.Get())
			filter := layoutSig.Get().sidebarFilter
			act := activitySig.Get()
			return !(q == "" && filter == sidebarFilterAll && !act)
		})
		ui.Show(showTopStewardMemo, func() {
			renderSidebarStewardSection(s)
		})

		// 3. 聚焦区 + 项目与会话列表
		type contentModeKey struct {
			mode sidebarContentMode
			lang string
		}
		modeMemo := ui.NewMemo(func() contentModeKey {
			f := frameMemo.Get()
			lang := locale.Current()
			if f.lowerQuery != "" && f.noMatch {
				return contentModeKey{mode: sidebarModeNoResults, lang: lang}
			}
			if f.activityView {
				return contentModeKey{mode: sidebarModeActivity, lang: lang}
			}
			return contentModeKey{mode: sidebarModeTree, lang: lang}
		})
		ui.ScrollView().Key("sidebar-projects-list").Style(style.Grow(1)).Children(func() {
			ui.DynamicOn(modeMemo.Get, func(mk contentModeKey) {
				switch mk.mode {
				case sidebarModeNoResults:
					renderSidebarNoResultsCard()
				case sidebarModeActivity:
					renderSidebarActivityMode(s, frameMemo)
				default:
					renderSidebarTreeMode(s, frameMemo)
				}
			})
		})

		// 撤销提示条（在列表下方、底部常驻工具栏上方）
		renderBulkUndoNotice(s)

		// 4. 底部常驻工具栏：一排无边框图标按钮（添加项目、看板、设置齿轮、更多）
		renderSidebarBottomBar(s)
	})
}

func renderSidebarActivityMode(s *chatState, frameMemo *ui.Memo[*sidebarFrameData]) {
	noResultsMemo := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		if f.lowerQuery != "" {
			return len(f.searchActivityGroups) == 0 && len(f.chatsMatches) == 0
		}
		return len(f.activityGroups) == 0
	})
	emptySearchMemo := ui.NewMemo(func() bool {
		return frameMemo.Get().lowerQuery != ""
	})
	ui.Show(noResultsMemo, func() {
		ui.Show(emptySearchMemo, func() {
			renderSidebarNoResultsCard()
		}, func() {
			EmptyState(EmptyStateProps{Title: locale.T("sideActivityEmptyChats"), Compact: true}).Style(style.Padding(Space1, sidebarEmptyPadX))
		})
	})

	groupKeysMemo := ui.NewMemoFunc(func() []string {
		f := frameMemo.Get()
		groups := f.activityGroups
		if f.lowerQuery != "" {
			groups = f.searchActivityGroups
		}
		if len(groups) == 0 {
			return nil
		}
		keys := make([]string, 0, len(groups))
		for _, g := range groups {
			keyID := g.TitleKey
			if keyID == "" {
				keyID = g.Title
			}
			keys = append(keys, keyID)
		}
		return keys
	}, slices.Equal[[]string])

	findGroup := func(f *sidebarFrameData, keyID string) (activityGroup, int) {
		groups := f.activityGroups
		if f.lowerQuery != "" {
			groups = f.searchActivityGroups
		}
		for i, g := range groups {
			k := g.TitleKey
			if k == "" {
				k = g.Title
			}
			if k == keyID {
				return g, i
			}
		}
		return activityGroup{}, -1
	}

	ui.For(groupKeysMemo, func(k string) string { return k }, func(keyID string) {
		headerMemo := ui.NewMemo(func() struct {
			title string
			first bool
			padX  float32
		} {
			f := frameMemo.Get()
			g, idx := findGroup(f, keyID)
			title := g.Title
			if g.TitleKey != "" {
				title = locale.T(g.TitleKey)
			}
			return struct {
				title string
				first bool
				padX  float32
			}{title: title, first: idx == 0, padX: f.metrics.padX}
		})
		ui.Row().Key("activity-header-"+keyID).
			Style(
				style.Padding(func() style.Edges {
					hm := headerMemo.Get()
					top := Space4
					if hm.first {
						top = Space0
					}
					return style.Edges{Top: top, Right: hm.padX, Bottom: Space1, Left: hm.padX}
				}),
				style.Align(style.Center),
			).
			Children(func() {
				ui.Text(func() string { return headerMemo.Get().title }).
					Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MaxLines(1))
			})

		threadIDsMemo := ui.NewMemoFunc(func() []string {
			f := frameMemo.Get()
			g, _ := findGroup(f, keyID)
			ids := make([]string, len(g.Threads))
			for i, th := range g.Threads {
				ids[i] = th.ID
			}
			return ids
		}, slices.Equal[[]string])

		ui.For(threadIDsMemo, func(tid string) string { return tid }, func(tid string) {
			f0 := frameMemo.Peek()
			g0, _ := findGroup(f0, keyID)
			var initTh Thread
			for _, th := range g0.Threads {
				if th.ID == tid {
					initTh = th
					break
				}
			}
			renderSidebarThreadRow(s, sidebarThreadRowOptions{
				projectID: initTh.ProjectID,
				thread:    initTh,
				frameMemo: frameMemo,
				resolve: func() sidebarThreadRowOptions {
					f := frameMemo.Get()
					g, _ := findGroup(f, keyID)
					th := initTh
					for _, cand := range g.Threads {
						if cand.ID == tid {
							th = cand
							break
						}
					}
					return sidebarThreadRowOptions{
						projectID:   th.ProjectID,
						thread:      th,
						rowHeight:   f.metrics.rowHeight,
						padY:        f.metrics.padY,
						padX:        f.metrics.padX,
						compact:     f.metrics.compact,
						providers:   f.snap.providers,
						projectName: f.snap.projectNames[th.ProjectID],
					}
				},
			})
		})
	})
}

func renderSidebarTreeMode(s *chatState, frameMemo *ui.Memo[*sidebarFrameData]) {
	renderSidebarFocusZone(s, frameMemo)
	renderSidebarChatsSectionTree(s, frameMemo)

	noProjectsMemo := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		return len(f.snap.projects) == 0 && f.lowerQuery == ""
	})
	ui.Show(noProjectsMemo, func() {
		EmptyState(EmptyStateProps{Title: locale.T("sideSidebarNoProjects"), Compact: true}).Style(style.Padding(Space5, Space5))
	})

	recentProjIDsMemo := ui.NewMemoFunc(func() []string {
		return frameMemo.Get().recentProjectIDs
	}, slices.Equal[[]string])
	ui.For(recentProjIDsMemo, func(pid string) string { return pid }, func(pid string) {
		renderSidebarProjectBlock(s, frameMemo, pid, "")
	})

	hasDormantProjectsMemo := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		return f.lowerQuery == "" && f.snap.key.filter == sidebarFilterAll && len(f.dormantProjects) > 0
	})
	dormantToggleMemo := ui.NewMemo(func() struct {
		open      bool
		count     int
		rowHeight float32
		padY      float32
		padX      float32
	} {
		f := frameMemo.Get()
		return struct {
			open      bool
			count     int
			rowHeight float32
			padY      float32
			padX      float32
		}{
			open:      f.dormantProjectsOpen,
			count:     len(f.dormantProjects),
			rowHeight: f.metrics.rowHeight,
			padY:      f.metrics.padY,
			padX:      f.metrics.padX,
		}
	})
	dormantOpenMemo := ui.NewMemo(func() bool {
		return dormantToggleMemo.Get().open
	})
	dormantProjIDsMemo := ui.NewMemoFunc(func() []string {
		f := frameMemo.Get()
		if !(f.lowerQuery == "" && f.snap.key.filter == sidebarFilterAll) {
			return nil
		}
		return f.dormantProjectIDs
	}, slices.Equal[[]string])

	ui.Show(hasDormantProjectsMemo, func() {
		toggleRow := ui.Row().Key("sidebar-dormant-projects-toggle").
			Style(
				style.Height(func() float32 { return dormantToggleMemo.Get().rowHeight }),
				style.Padding(func() style.Edges {
					tm := dormantToggleMemo.Get()
					return style.Edges{Top: tm.padY, Right: tm.padX, Bottom: tm.padY, Left: tm.padX}
				}),
				style.Margin(1, ListInset, 1, ListInset),
				style.Gap(Space2),
				style.Align(style.Center),
				style.Radius(RowCornerRadius),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			).
			Label(func() string {
				if dormantOpenMemo.Get() {
					return locale.T("sideSidebarCollapseMoreProjects")
				}
				return locale.T("sideSidebarExpandMoreProjects")
			}).
			Focusable()
		focusRing(toggleRow)
		toggleRow.OnClick(func() {
			cur := isSidebarDormantProjectsOpen(s)
			setSidebarDormantProjectsOpen(s, !cur)
			s.invalidate()
		})
		toggleRow.Children(func() {
			ui.Show(dormantOpenMemo, func() {
				ui.Icon(IconChevronDown()).
					Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize), style.TextColor(style.Palette.TextMuted))
			})
			ui.Show(func() bool { return !dormantOpenMemo.Get() }, func() {
				ui.Icon(IconChevronRight()).
					Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize), style.TextColor(style.Palette.TextMuted))
			})
			ui.Text(func() string {
				return locale.T("sideSidebarMoreProjectsCount", "count", dormantToggleMemo.Get().count)
			}).
				Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
		})
		motionUnfoldBody("sidebar-dormant-projects-body", dormantOpenMemo, func() {
			ui.For(dormantProjIDsMemo, func(pid string) string { return pid }, func(pid string) {
				renderSidebarProjectBlock(s, frameMemo, pid, "dormant-")
			})
		})
	})

	filteredEmptyMemo := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		if len(f.snap.projects) == 0 || f.snap.key.filter == sidebarFilterAll {
			return false
		}
		rendered := len(f.recentProjectIDs) > 0 || (f.lowerQuery == "" && f.snap.key.filter == sidebarFilterAll && len(f.dormantProjectIDs) > 0)
		return !rendered && len(f.snap.threadsByProj[f.snap.key.chatsProjID]) == 0
	})
	ui.Show(filteredEmptyMemo, func() {
		EmptyState(EmptyStateProps{Title: locale.T("sideSidebarNoFilteredChats"), Compact: true}).Style(style.Padding(Space1, sidebarEmptyPadX))
	})
}

func renderSidebarProjectBlock(s *chatState, frameMemo *ui.Memo[*sidebarFrameData], projectID, keyPrefix string) {
	ui.Column().Key(keyPrefix+"proj-block-"+projectID).
		Style(style.Width(style.Fill), style.NoShrink(true)).
		Children(func() {
			if sidebarProjectsRenderHook != nil {
				sidebarProjectsRenderHook()
			}
			c := ui.Current()

			type projHeaderView struct {
				isCollapsed    bool
				holdsSelection bool
				running        bool
				missingPath    bool
				showIcon       bool
				hasCustomIcon  bool
				active         bool
				name           string
				path           string
				threadCount    int
				rowHeight      float32
				padX           float32
				projectGap     float32
			}

			headerMemo := ui.NewMemo(func() projHeaderView {
				f := frameMemo.Get()
				b := f.projBodies[projectID]
				_, hasIcon := f.snap.projectIcons[projectID]
				return projHeaderView{
					isCollapsed:    b.isCollapsed,
					holdsSelection: b.holdsSelection,
					running:        b.running,
					missingPath:    f.snap.missingPaths[projectID],
					showIcon:       f.showProjectIcons,
					hasCustomIcon:  hasIcon && f.snap.projectIcons[projectID] != nil,
					active:         isProjectActive(s, projectID),
					name:           b.project.Name,
					path:           b.project.Path,
					threadCount:    len(b.ths),
					rowHeight:      f.metrics.rowHeight,
					padX:           f.metrics.padX,
					projectGap:     f.metrics.projectGap,
				}
			})
			holdsSelMemo := ui.NewMemo(func() bool { return headerMemo.Get().holdsSelection })
			expandedMemo := ui.NewMemo(func() bool { return !headerMemo.Get().isCollapsed })
			runningMemo := ui.NewMemo(func() bool { return headerMemo.Get().running })
			customIconMemo := ui.NewMemo(func() bool {
				h := headerMemo.Get()
				return !h.running && h.showIcon && h.hasCustomIcon
			})
			folderOpenMemo := ui.NewMemo(func() bool {
				h := headerMemo.Get()
				return !h.running && !(h.showIcon && h.hasCustomIcon) && !h.isCollapsed
			})
			folderClosedMemo := ui.NewMemo(func() bool {
				h := headerMemo.Get()
				return !h.running && !(h.showIcon && h.hasCustomIcon) && h.isCollapsed
			})
			hasThreadsMemo := ui.NewMemo(func() bool { return headerMemo.Get().threadCount > 0 })

			headerRow := ui.Row().Key(keyPrefix+"proj-header-"+projectID).
				Style(
					style.Height(func() float32 { return headerMemo.Get().rowHeight }),
					style.Padding(func() style.Edges {
						px := headerMemo.Get().padX
						return style.Edges{Left: px, Right: px}
					}),
					style.Margin(1, ListInset, 1, ListInset),
					style.Radius(RowCornerRadius),
					style.Align(style.Center),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
					style.When(func() bool { return headerMemo.Get().holdsSelection }, style.Background(style.Palette.Text.Alpha(0.12))),
				)

			headerRow.ContextMenu(func(m *ui.Menu) {
				f := frameMemo.Peek()
				b := f.projBodies[projectID]
				pVal := b.project
				allThs := b.allThs
				m.Item(locale.T("sideProjNewChat")).OnClick(func() {
					s.closeWorkspace()
					s.createThread(projectID)
				})
				m.Item(locale.T("sideProjNewChatInWorktree")).OnClick(func() {
					s.closeWorkspace()
					s.createThreadInWorktree(projectID)
				})
				m.Item(locale.T("sideProjResumeTerminalSession")).OnClick(func() {
					s.openTerminalSessionsModal(projectID)
				})
				m.Item(locale.T("sideProjWorktreeManageMenu")).OnClick(func() {
					s.openWorktreeManage(projectID, pVal.Path)
				})
				// 外部应用唤起：默认编辑器取打开方式列表首位可用应用，终端读 General.TerminalShell。
				m.Item(locale.T("sideProjOpenInEditor")).OnClick(func() {
					openInDefaultEditor(s, pVal.Path)
				})
				m.Item(locale.T("sideProjOpenInTerminal")).OnClick(func() {
					if err := openDirInExternalTerminal(pVal.Path, getTerminalConfiguredShell(s)); err != nil {
						s.setToast(locale.T("sideProjOpenTerminalFailed", "err", err.Error()))
					}
				})
				m.Item(revealInFileManagerLabel()).OnClick(func() {
					if pVal.Path != "" {
						mygo.Shell.ShowItemInFolder(pVal.Path)
					}
				})
				m.Item(locale.T("sideProjCopyPath")).OnClick(func() {
					c.WriteClipboard(pVal.Path)
					s.setToast(locale.T("sideProjCopiedPath"))
				})
				m.Separator()
				m.Item(locale.T("sideProjSettings")).OnClick(func() {
					openProjectSettings(s, projectID)
				})

				appendSidebarBulkMenuItems(m, s, projectID, allThs)

				m.Separator()
				m.Item(locale.T("sideProjRemoveFromSidebar")).OnClick(func() {
					// E-01：删除前确认关闭时跳过确认框，直接移除。
					if confirmBeforeDeleting(s) {
						s.openRemoveProjectModal(projectID, pVal.Name)
					} else {
						s.removeProjectNow(projectID)
					}
				})

				// 项目激活状态切换；有覆盖时提供恢复全局默认的入口。
				m.Separator()
				if isProjectActive(s, projectID) {
					m.Item(locale.T("sideProjDeactivate")).OnClick(func() {
						setProjectActive(s, projectID, false)
					})
				} else {
					m.Item(locale.T("sideProjActivate")).OnClick(func() {
						setProjectActive(s, projectID, true)
					})
				}
				if hasProjectActivationOverride(s, projectID) {
					m.Item(locale.T("sideProjFollowGlobal")).OnClick(func() {
						clearProjectActivationOverride(s, projectID)
					})
				}
			})

			mountSidebarBulkPopover(s, headerRow, projectID)

			headerRow.Children(func() {
				titleArea := ui.Row().Key(keyPrefix+"proj-toggle-"+projectID).
					Style(style.Align(style.Center), style.Grow(1), style.Gap(Space3), style.Radius(RadiusXS)).
					Label(func() string {
						h := headerMemo.Get()
						if h.name != "" {
							if h.isCollapsed {
								return locale.T("sideProjExpandNamed", "name", h.name)
							}
							return locale.T("sideProjCollapseNamed", "name", h.name)
						}
						if h.isCollapsed {
							return locale.T("sideProjExpand")
						}
						return locale.T("sideProjCollapse")
					}).
					Tooltip(func() string {
						h := headerMemo.Get()
						if h.missingPath {
							return locale.T("sideProjMissingPathTip", "path", h.path)
						}
						return h.path
					}).
					Focusable()
				ui.Watch(holdsSelMemo.Get, func(holds, _ bool) {
					if holds {
						titleArea.Current(ui.CurrentItem)
					} else {
						titleArea.Current(ui.CurrentNone)
					}
				})
				focusRing(titleArea)

				titleArea.OnClick(func() {
					sidebarMu.Lock()
					q := ""
					if st := sidebarSearch[s]; st != nil {
						q = strings.TrimSpace(st.query)
					}
					sidebarMu.Unlock()
					if q == "" {
						s.mu.Lock()
						if s.collapsedProj == nil {
							s.collapsedProj = make(map[string]bool)
						}
						s.collapsedProj[projectID] = !s.collapsedProj[projectID]
						s.mu.Unlock()
						s.publishSidebarLayout()
						s.invalidate()
					}
				})

				titleArea.Children(func() {
					ui.Show(runningMemo, func() {
						renderRunningGlyph(keyPrefix+"proj-run-"+projectID, 12, style.Palette.Accent)
					})
					ui.Show(customIconMemo, func() {
						ui.Image(func() ui.ImageSource {
							return frameMemo.Get().snap.projectIcons[projectID]
						}).Fit(ui.Contain).Style(
							style.Width(sidebarRowActionIconSize),
							style.Height(sidebarRowActionIconSize),
							style.When(func() bool { return !headerMemo.Get().active }, style.Opacity(0.5)),
						)
					})
					iconStyle := style.Of(
						style.Width(sidebarRowActionIconSize),
						style.Height(sidebarRowActionIconSize),
						style.TextColor(func() style.Color {
							iconColor := ThemeSecondaryText()
							if !headerMemo.Get().active {
								iconColor = iconColor.Alpha(0.5)
							}
							return iconColor
						}),
					)
					ui.Show(folderOpenMemo, func() {
						ui.Icon(IconFolderOpen()).Style(iconStyle)
					})
					ui.Show(folderClosedMemo, func() {
						ui.Icon(IconFolder()).Style(iconStyle)
					})

					ui.Text(func() string {
						name := headerMemo.Get().name
						if name == "" {
							return locale.T("sideProjUnnamed")
						}
						return name
					}).Style(
						style.FontSize(sidebarFontBind(FontSizeThreadTitle)),
						style.FontWeight(500),
						style.TextColor(func() style.Color {
							h := headerMemo.Get()
							if !h.active {
								return ThemeSecondaryText().Alpha(0.5)
							}
							if h.missingPath {
								return ThemeSecondaryText()
							}
							return ThemePrimaryText()
						}),
						style.Grow(1),
						style.SingleLine(true),
					)
				})

				// 右侧：会话计数（次要色、小号） + 新建会话 "+" 图标按钮（始终可点）
				ui.Show(hasThreadsMemo, func() {
					ui.Text(func() string {
						return "(" + strconv.Itoa(headerMemo.Get().threadCount) + ")"
					}).Style(style.FontSize(sidebarFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.Margin(0, Space1, 0, 0))
				})

				IconButton(IconButtonProps{
					Key:     keyPrefix + "proj-new-chat-" + projectID,
					Icon:    IconPlus(),
					Size:    ControlMD,
					Variant: ButtonGhost,
					Label:   locale.T("sideProjNewChatHere"),
					OnClick: func() {
						s.mu.Lock()
						changedProvider := false
						if s.newThreadProvider == "" {
							s.newThreadProvider = defaultNewThreadProvider(s.providers, newThreadProviderContext{threads: s.threads, stewardThreadID: s.stewardThreadID()})
							changedProvider = s.newThreadProvider != ""
						}
						s.mu.Unlock()
						if changedProvider {
							s.publishCatalog()
						}
						s.closeWorkspace()
						s.createThread(projectID)
					},
				})
			})

			// 展开状态下展示该项目的会话列表与已休眠折叠组
			motionUnfoldBody(keyPrefix+"proj-body-"+projectID, expandedMemo, func() {
				bodyEmptyMemo := ui.NewMemo(func() bool {
					b := frameMemo.Get().projBodies[projectID]
					return len(b.activeThs) == 0 && len(b.dormantThs) == 0
				})
				bodyNonEmptyMemo := ui.NewMemo(func() bool { return !bodyEmptyMemo.Get() })

				ui.Show(bodyEmptyMemo, func() {
					ui.Text(func() string {
						f := frameMemo.Get()
						b := f.projBodies[projectID]
						if f.lowerQuery != "" && !strings.Contains(strings.ToLower(b.project.Name), f.lowerQuery) {
							return locale.T("sideProjNoMatchingChats")
						}
						return locale.T("sideProjNoChats")
					}).Style(style.TextColor(style.Palette.TextMuted), style.FontSize(sidebarFontBind(TypeFootnote)), style.Padding(Space1, Space8))
				})

				visibleThreadIDsMemo := ui.NewMemoFunc(func() []string {
					b := frameMemo.Get().projBodies[projectID]
					ids := make([]string, len(b.visibleThs))
					for i, th := range b.visibleThs {
						ids[i] = th.ID
					}
					return ids
				}, slices.Equal[[]string])

				showLimitBarMemo := ui.NewMemo(func() bool {
					f := frameMemo.Get()
					b := f.projBodies[projectID]
					return f.lowerQuery == "" && len(b.restThs) > sidebarThreadPageInit
				})
				hasMoreMemo := ui.NewMemo(func() bool {
					return frameMemo.Get().projBodies[projectID].hiddenThs > 0
				})
				canFoldMemo := ui.NewMemo(func() bool {
					return frameMemo.Get().projBodies[projectID].threadLimit > sidebarThreadPageInit
				})
				hiddenCountMemo := ui.NewMemo(func() int {
					return frameMemo.Get().projBodies[projectID].hiddenThs
				})

				hasDormantMemo := ui.NewMemo(func() bool {
					return len(frameMemo.Get().projBodies[projectID].dormantThs) > 0
				})
				isDormantOpenMemo := ui.NewMemo(func() bool {
					return frameMemo.Get().projBodies[projectID].isDormantOpen
				})
				dormantCountMemo := ui.NewMemo(func() int {
					return len(frameMemo.Get().projBodies[projectID].dormantThs)
				})
				dormantThreadIDsMemo := ui.NewMemoFunc(func() []string {
					b := frameMemo.Get().projBodies[projectID]
					ids := make([]string, len(b.dormantThs))
					for i, th := range b.dormantThs {
						ids[i] = th.ID
					}
					return ids
				}, slices.Equal[[]string])

				makeThreadRow := func(tid string, isDormant bool) {
					f0 := frameMemo.Peek()
					b0 := f0.projBodies[projectID]
					var initTh Thread
					list := b0.visibleThs
					if isDormant {
						list = b0.dormantThs
					}
					for _, th := range list {
						if th.ID == tid {
							initTh = th
							break
						}
					}
					renderSidebarThreadRow(s, sidebarThreadRowOptions{
						keyPrefix: keyPrefix,
						projectID: projectID,
						thread:    initTh,
						dormant:   isDormant,
						frameMemo: frameMemo,
						resolve: func() sidebarThreadRowOptions {
							f := frameMemo.Get()
							b := f.projBodies[projectID]
							th := f.liveThread(projectID, initTh)
							return sidebarThreadRowOptions{
								keyPrefix:      keyPrefix,
								projectID:      projectID,
								thread:         th,
								bees:           b.beesByParent[tid],
								allBees:        b.allBeesByParent[tid],
								hiddenBeeCount: b.hiddenBeeCountByParent[tid],
								dormant:        isDormant,
								rowHeight:      f.metrics.rowHeight,
								padY:           f.metrics.padY,
								padX:           f.metrics.padX,
								indent:         f.metrics.folderIndent,
								compact:        f.metrics.compact,
								providers:      f.snap.providers,
								latchHover:     f.focusZoneActive,
							}
						},
					})
				}

				ui.Show(bodyNonEmptyMemo, func() {
					ui.For(visibleThreadIDsMemo, func(tid string) string { return tid }, func(tid string) {
						b0 := frameMemo.Peek().projBodies[projectID]
						colStyle := style.Width(style.Fill)
						if b0.pageEnter {
							colStyle = style.Of(colStyle, motionCollapse())
						}
						ui.Column().Key(keyPrefix + "thread-enter-" + projectID + "-" + tid).
							Style(colStyle).
							Children(func() {
								makeThreadRow(tid, false)
							})
					})

					ui.Show(func() bool { return showLimitBarMemo.Get() || hasDormantMemo.Get() }, func() {
						renderSidebarFooterBar(s, frameMemo.Peek().metrics, projectID, hasMoreMemo.Get, canFoldMemo.Get, hiddenCountMemo.Get, hasDormantMemo.Get, dormantCountMemo.Get, isDormantOpenMemo.Get, func() {
							if frameMemo.Peek().lowerQuery != "" {
								return
							}
							s.mu.Lock()
							if s.expandedDormantProj == nil {
								s.expandedDormantProj = make(map[string]bool)
							}
							s.expandedDormantProj[projectID] = !s.expandedDormantProj[projectID]
							s.mu.Unlock()
							s.publishSidebarLayout()
							s.invalidate()
						})
						motionUnfoldBody(keyPrefix+"dormant-group-body-"+projectID, isDormantOpenMemo, func() {
							ui.For(dormantThreadIDsMemo, func(tid string) string { return tid }, func(tid string) {
								makeThreadRow(tid, true)
							})
						})
					})
				})
			})

			// 项目行之间的间距（紧凑模式 6，常规模式 10）
			ui.Box().Key(keyPrefix + "proj-gap-" + projectID).
				Style(style.Height(func() float32 { return float32(headerMemo.Get().projectGap) }))
		})
}

func renderSidebarFoldRowReactive(m sidebarMetrics, key string, label, accessibleLabel func() string, open func() bool, onToggle func()) {
	row := ui.Row().Key(key).
		Style(style.Height(m.rowHeight), style.Padding(m.padY, m.padX), style.Margin(1, ListInset, 1, ListInset+m.folderIndent), style.Gap(Space2), style.Align(style.Center), style.Radius(RowCornerRadius), style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))).
		Label(accessibleLabel).
		Focusable()
	focusRing(row)

	row.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})

	row.Children(func() {
		ui.Show(open, func() {
			ui.Icon(IconChevronDown()).
				Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize), style.TextColor(style.Palette.TextMuted))
		})
		ui.Show(func() bool { return !open() }, func() {
			ui.Icon(IconChevronRight()).
				Style(style.Width(sidebarTinyIconSize), style.Height(sidebarTinyIconSize), style.TextColor(style.Palette.TextMuted))
		})

		ui.Text(label).
			Style(style.FontSize(sidebarFontBind(FontSizeDormantTitle)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MaxLines(1))
	})
}

// renderSidebarFocusZone 渲染搜索栏下方的唯一聚焦区：首行是总管/待处理入口，
// 其下依次列出全部项目（含对话段）里「等你处理」的会话，底部用中性细线与列表隔开。
func renderSidebarFocusZone(s *chatState, frameMemo *ui.Memo[*sidebarFrameData]) {
	showFocusZoneMemo := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		return f.focusZoneActive && (f.stewardVisible || len(f.needsYouAll) > 0)
	})
	stewardVisibleMemo := ui.NewMemo(func() bool {
		return frameMemo.Get().stewardVisible
	})
	needsYouIDsMemo := ui.NewMemoFunc(func() []string {
		f := frameMemo.Get()
		if !f.focusZoneActive {
			return nil
		}
		ids := make([]string, len(f.needsYouAll))
		for i, th := range f.needsYouAll {
			ids[i] = th.ID
		}
		return ids
	}, slices.Equal[[]string])
	collapseMotion := style.When(func() bool { return !reduceMotion() }, motionCollapseStyle)

	ui.Show(showFocusZoneMemo, func() {
		ui.Column().Key("sidebar-focus-zone").
			Style(style.Width(style.Fill), style.Padding(Space0, 0, Space2, 0), collapseMotion).
			Children(func() {
				ui.Show(stewardVisibleMemo, func() {
					renderSidebarStewardSection(s)
				})
				ui.For(needsYouIDsMemo, func(tid string) string { return tid }, func(tid string) {
					f0 := frameMemo.Peek()
					var initTh Thread
					for _, th := range f0.needsYouAll {
						if th.ID == tid {
							initTh = th
							break
						}
					}
					pid0 := f0.focusThreadProjID[tid]
					if pid0 == "" {
						pid0 = initTh.ProjectID
					}
					ui.Column().Key("focus-item-"+tid).
						Style(style.Width(style.Fill), collapseMotion).
						Children(func() {
							renderSidebarThreadRow(s, sidebarThreadRowOptions{
								keyPrefix: "focus-",
								projectID: pid0,
								thread:    initTh,
								frameMemo: frameMemo,
								resolve: func() sidebarThreadRowOptions {
									f := frameMemo.Get()
									th := initTh
									for _, cand := range f.needsYouAll {
										if cand.ID == tid {
											th = cand
											break
										}
									}
									pid := f.focusThreadProjID[tid]
									if pid == "" {
										pid = th.ProjectID
									}
									return sidebarThreadRowOptions{
										keyPrefix:      "focus-",
										projectID:      pid,
										thread:         th,
										bees:           f.focusBees[tid],
										allBees:        f.focusAllBees[tid],
										hiddenBeeCount: f.focusHiddenBeeCount[tid],
										rowHeight:      f.metrics.rowHeight,
										padY:           f.metrics.padY,
										padX:           f.metrics.padX,
										indent:         0,
										compact:        f.metrics.compact,
										providers:      f.snap.providers,
										latchHover:     true,
										projectName:    f.snap.projectNames[pid],
									}
								},
							})
						})
				})
			})

		ui.Box().Key("sidebar-focus-zone-divider").
			Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.Margin(0, 0, Space1, 0))
	})
}

// sidebarThreadRowOptions 是会话行渲染的参数，项目树、聚焦区与动态视图共用。
type sidebarThreadRowOptions struct {
	keyPrefix      string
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
	frameMemo      *ui.Memo[*sidebarFrameData]
	resolve        func() sidebarThreadRowOptions
}

type sidebarStatusSlotKey struct {
	kind            sidebarStatusSlot
	backgroundTasks int
	runningLabel    string
	relTime         string
}

type sidebarBeeSlotKey struct {
	count       int
	hiddenCount int
	folded      bool
	selected    bool
	digest      uint64
}

// renderSidebarThreadRow 渲染一条会话行：状态前缀、标题、模型徽章与状态点，右侧是相对时间
// （悬停时改为「更多操作」按钮），并挂载右键菜单与点击选中行为。
// 项目树与动态视图共用同一份渲染，避免两处样式漂移。
func renderSidebarThreadRow(s *chatState, o sidebarThreadRowOptions) {
	bindSidebarUIContext(s)
	c := ui.Current()
	selectionSig := s.selectionSignal()
	layoutSig := s.sidebarLayoutSignal()
	aiWorktreeSig := sidebarAIWorktreeSignal(s)
	settingsSig := sidebarSettingsSignal(s)
	beesSig := sidebarBeesSignal(s)

	thVal := o.thread
	thID := thVal.ID
	getOpt := func() sidebarThreadRowOptions {
		if o.resolve != nil {
			return o.resolve()
		}
		return o
	}
	getLive := func(f *sidebarFrameData) Thread {
		if f != nil {
			return f.liveThread(o.projectID, thVal)
		}
		return s.sidebarLiveThread(o.projectID, thVal)
	}

	rowHovered := ui.NewSignal(false)
	focusWithin := ui.NewSignal(false)
	var restoreComposer bool
	var rowHadKeyboardFocus bool
	showRowActions := func() bool {
		return rowHovered.Get() || focusWithin.Get()
	}

	var hoverLatched bool
	ui.OnCleanup(func() {
		if hoverLatched {
			hoverLatched = false
			sidebarUpdateLatchForHover(s, -1)
		}
	})

	selectedMemo := ui.NewMemo(func() bool {
		if o.frameMemo != nil {
			return selectionSig.Get() == thID
		}
		return selectionSig.Get() == thID || o.selected
	})
	highlightedMemo := ui.NewMemo(func() bool {
		if o.frameMemo == nil {
			_ = layoutSig.Get().searchHighlightIndex
			return o.highlighted
		}
		f := o.frameMemo.Get()
		if f.lowerQuery == "" || len(f.matchingThreads) == 0 {
			return false
		}
		idx := layoutSig.Get().searchHighlightIndex
		return idx >= 0 && idx < len(f.matchingThreads) && f.matchingThreads[idx].ID == thID
	})

	row := ui.Row().Key(o.keyPrefix+"th-"+o.projectID+"-"+thID).
		Style(
			style.MinHeight(func() float32 { return getOpt().rowHeight }),
			style.Padding(func() style.Edges {
				cur := getOpt()
				return style.Edges{Top: cur.padY, Right: cur.padX, Bottom: cur.padY, Left: cur.padX}
			}),
			style.Margin(func() style.Edges {
				cur := getOpt()
				return style.Edges{Top: 1, Right: ListInset, Bottom: 1, Left: ListInset + cur.indent}
			}),
			style.Gap(Space3),
			style.Align(style.Center),
			style.Radius(RowCornerRadius),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			style.When(highlightedMemo.Get, style.Background(style.Palette.Text.Alpha(0.08))),
			style.When(selectedMemo.Get, style.Background(style.Palette.Text.Alpha(0.12))),
		).
		Label(func() string {
			var f *sidebarFrameData
			if o.frameMemo != nil {
				f = o.frameMemo.Get()
			}
			live := getLive(f)
			if live.Title != "" {
				return locale.T("sideThreadOpenNamed", "title", live.Title)
			}
			return locale.T("sideThreadOpen")
		}).
		Role(ui.RoleListItem).
		Focusable()

	ui.Watch(highlightedMemo.Get, func(highlighted, _ bool) {
		if highlighted {
			c.Post(func() {
				row.ScrollIntoView(ui.ScrollIntoViewOptions{})
			})
		}
	})

	row.OnHover(func(in bool) {
		prev := rowHovered.Peek()
		rowHovered.Set(in)
		if prev == in {
			return
		}
		if in {
			if !hoverLatched && ui.Untrack(getOpt).latchHover {
				hoverLatched = true
				sidebarUpdateLatchForHover(s, 1)
			}
		} else if hoverLatched {
			hoverLatched = false
			sidebarUpdateLatchForHover(s, -1)
		}
	})
	row.OnFocus(func(in bool) {
		if in {
			focusWithin.Set(row.FocusVisible())
		}
	})
	row.OnFocusLeave(func() {
		focusWithin.Set(false)
	})
	row.ObserveInput(func(ev ui.InputEvent) {
		switch {
		case ev.Kind == ui.InputPointerDown && ev.Button == 0:
			s.mu.Lock()
			restoreComposer = s.composerFocused
			s.mu.Unlock()
			rowHadKeyboardFocus = row.FocusVisible()
		case ev.Kind == ui.InputKeyDown:
			restoreComposer = false
		}
	})
	focusComposer := func() {
		s.mu.Lock()
		s.composerFocusRequest = true
		s.mu.Unlock()
		s.publishComposerExternal()
	}

	// 悬停一段时间后在行尾浮出只读信息卡（标题、项目、分支、状态等）。
	renderSidebarHoverCard(s, row, rowHovered.Get, o, thVal)
	focusRing(row)

	row.ContextMenu(threadContextMenu(s, o.projectID, thVal))

	row.OnClick(func() {
		s.closeWorkspace()
		s.selectThread(thID)
		if !row.FocusVisible() {
			focusWithin.Set(false)
			if restoreComposer {
				focusComposer()
			}
		}
		restoreComposer = false
	})

	row.Children(func() {
		// 状态前缀：本会话或它派出的子代理仍在运行时显示点阵动态图标；
		// 这一轮跑完但用户还没打开看时，在供应商图标右上角叠一个小圆点。
		type prefixKey struct {
			busy     bool
			turnDone string
			provider string
		}
		prefixMemo := ui.NewMemo(func() prefixKey {
			var f *sidebarFrameData
			if o.frameMemo != nil {
				f = o.frameMemo.Get()
			}
			live := getLive(f)
			busy := s.sidebarThreadBusy(f, live)
			td := ""
			if !busy {
				td = s.threadTurnFinished(live.ID)
			}
			return prefixKey{busy: busy, turnDone: td, provider: live.Provider}
		})
		ui.DynamicOn(prefixMemo.Get, func(p prefixKey) {
			if p.busy {
				renderRunningGlyph(o.keyPrefix+"th-run-"+o.projectID+"-"+thID, 14, style.Palette.Accent)
			} else if p.turnDone != "" {
				renderProviderIconDone(o.keyPrefix+"th-done-"+o.projectID+"-"+thID, p.provider, 14, p.turnDone)
			} else {
				renderProviderIcon(p.provider, 14)
			}
		})

		// 来源标识：转发或分支会话在标题左侧展示来源类型小图标
		if originIcon := threadOriginIcon(thVal); originIcon != nil {
			ui.Icon(originIcon).
				Style(style.Width(sidebarRowActionIconSize), style.Height(sidebarRowActionIconSize), style.NoShrink(true), style.TextColor(style.Palette.TextMuted.Alpha(0.65)), style.Margin(0, -3, 0, 0))
		}

		// 会话标题：紧凑模式单行展示，常规模式最多两行，已休眠/已归档使用次要灰度色（12pt），活跃选中时 500 Medium（13pt）
		type titleState struct {
			title   string
			size    float32
			weight  int
			color   style.Color
			hovered bool
			compact bool
		}
		titleMemo := ui.NewMemo(func() titleState {
			var f *sidebarFrameData
			if o.frameMemo != nil {
				f = o.frameMemo.Get()
			}
			cur := getOpt()
			live := getLive(f)
			selected := selectedMemo.Get()
			busy := s.sidebarThreadBusy(f, live)
			turnDone := ""
			if !busy {
				turnDone = s.threadTurnFinished(live.ID)
			}
			t := live.Title
			if t == "" {
				t = locale.T("sideThreadNew")
			}
			primaryText := ThemePrimaryText()
			secondaryText := ThemeSecondaryText()
			var sz float32
			var wt int
			var col style.Color
			if cur.dormant {
				sz = FontSizeDormantTitle
				if selected {
					col = primaryText.Alpha(0.75)
				} else {
					col = secondaryText
				}
			} else {
				sz = FontSizeThreadTitle
				if selected {
					wt = 500
					col = primaryText
				} else if turnDone != "" {
					col = turnDoneColor(turnDone)
				} else {
					col = primaryText.Alpha(0.92)
				}
			}
			hov := false
			if cur.compact {
				hov = rowHovered.Get()
			}
			return titleState{title: t, size: sz, weight: wt, color: col, hovered: hov, compact: cur.compact}
		})
		compactMemo := ui.NewMemo(func() bool { return titleMemo.Get().compact })
		ui.Show(compactMemo, func() {
			ui.DynamicOn(titleMemo.Get, func(ts titleState) {
				renderSidebarScrollingTitle(o.keyPrefix+"th-title-"+o.projectID+"-"+thID, ts.title, ts.hovered, 0, ts.size, ts.weight, ts.color)
			})
		})
		ui.Show(func() bool { return !compactMemo.Get() }, func() {
			ui.Text(func() string { return titleMemo.Get().title }).
				Style(
					style.Grow(1),
					style.MinWidth(0),
					style.MaxLines(2),
					style.Ellipsis("…"),
					style.FontSize(func() float32 { return sidebarFont(titleMemo.Get().size) }),
					style.FontWeight(func() style.Weight { return style.Weight(titleMemo.Get().weight) }),
					style.TextColor(func() style.Color { return titleMemo.Get().color }),
				).
				Tooltip(func() string { return titleMemo.Get().title })
		})

		// 动态视图/聚焦区：标题后附带所属项目名（弱化色小字）
		projNameMemo := ui.NewMemo(func() string { return getOpt().projectName })
		ui.Show(func() bool { return projNameMemo.Get() != "" }, func() {
			ui.Text(projNameMemo.Get).
				Style(style.FontSize(sidebarFontBind(FontSizeProjectName)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})

		// 当前会话开启 Swarm 时，标题旁展示一个小 Swarm 标识。
		ui.Show(func() bool {
			_ = settingsSig.Get()
			return selectedMemo.Get() && swarmPanelEnabled(s)
		}, func() {
			ui.Icon(IconSwarm()).
				Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent))
		})

		// AI 自建 worktree 标识：会话实际写在一个自己建的 worktree 里，悬停可看路径
		worktreeMemo := ui.NewMemo(func() string {
			_ = aiWorktreeSig.Get()
			_ = selectedMemo.Get()
			return s.aiWorktreePath(thID)
		})
		ui.Show(func() bool { return worktreeMemo.Get() != "" }, func() {
			ui.Icon(IconGitBranch()).
				Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent)).
				Tooltip(func() string { return "AI Worktree\n" + worktreeMemo.Get() })
		})

		// 总管会话标识：长列表里一眼认出总管；stewardThreadID 只做类型断言加一次接口调用，很轻。
		if stewardID := s.stewardThreadID(); stewardID != "" && stewardID == thID {
			nickname, _ := s.stewardIdentity()
			ui.Icon(IconSparkles()).
				Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent)).
				Tooltip(stewardName(nickname))
		}

		// 未发送草稿标识：非当前选中且非运行中时，在标题右侧展示极简铅笔图标。
		ui.Show(func() bool {
			var f *sidebarFrameData
			if o.frameMemo != nil {
				f = o.frameMemo.Get()
			}
			live := getLive(f)
			selected := selectedMemo.Get()
			hasDraft := false
			if f != nil && f.snap != nil {
				hasDraft = f.snap.draftThreads[thID]
			} else {
				hasDraft = s.hasDraftThread(thID)
			}
			return !selected && !s.sidebarThreadBusy(f, live) && hasDraft
		}, func() {
			ui.Icon(IconSquarePen()).
				Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent.Alpha(0.75))).
				Label(locale.T("sideThreadDraft")).
				Tooltip(locale.T("sideThreadDraftTooltip"))
		})

		// 状态内容始终占位，悬停或聚焦操作覆盖在行尾，避免标题宽度跳变与行高撑大。
		ui.Row().Key(o.keyPrefix+"th-slot-"+thID).Style(style.MinWidth(ControlMD), style.NoShrink(true), style.Align(style.Center), style.Justify(style.End)).Children(func() {
			ui.Row().Key(o.keyPrefix+"th-status-"+thID).
				Style(
					style.Align(style.Center),
					style.When(showRowActions, style.Opacity(0)),
				).
				Disabled(showRowActions).
				Children(func() {
					statusMemo := ui.NewMemo(func() sidebarStatusSlotKey {
						var f *sidebarFrameData
						if o.frameMemo != nil {
							f = o.frameMemo.Get()
						}
						live := getLive(f)
						var kind sidebarStatusSlot
						switch {
						case live.HasPendingRequest:
							kind = sidebarStatusPending
						case s.sidebarThreadBusy(f, live):
							kind = sidebarStatusRunning
						case live.BackgroundTasks > 0:
							kind = sidebarStatusWaiting
						case s.hasThreadUnread(live):
							kind = sidebarStatusUnread
						case live.Pinned:
							kind = sidebarStatusPinned
						case !threadActivityTime(live).IsZero():
							kind = sidebarStatusTime
						default:
							kind = sidebarStatusNone
						}
						key := sidebarStatusSlotKey{kind: kind}
						switch kind {
						case sidebarStatusWaiting:
							key.backgroundTasks = live.BackgroundTasks
						case sidebarStatusRunning:
							key.runningLabel = sidebarRunningLabelAt(live, s.threadRunStart(live.ID), time.Now())
						case sidebarStatusTime:
							key.relTime = formatRelativeTime(threadActivityTime(live))
						}
						return key
					})
					ui.DynamicOn(statusMemo.Get, func(sk sidebarStatusSlotKey) {
						renderSidebarStatusSlotFromKey(o.keyPrefix, thID, sk)
					})
				})
		})
		// 菜单选中项只交给下一帧仍构建的按钮，指针移进菜单后行不再悬停，因此常驻构建并用 Hidden 隐藏。
		ui.Row().Key(o.keyPrefix+"th-actions-"+thID).
			Style(style.Position(style.Absolute), style.Right(func() float32 { return float32(getOpt().padX) }), style.Top(0), style.Bottom(0), style.Align(style.Center)).
			Hidden(func() bool { return !showRowActions() }).
			Children(func() {
				renderThreadRowHoverActions(s, o, thVal).OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind != ui.PointerPress || ev.Button != 0 {
						return
					}
					if restoreComposer {
						focusComposer()
						return
					}
					row.Focus(ui.FocusOptions{PreventScroll: true})
					focusWithin.Set(rowHadKeyboardFocus)
				})
			})
	})

	// 步骤 3: 渲染完父会话行之后调用 bee 子行（含全部空闲被自动隐藏时的展开触发行）
	if o.frameMemo == nil {
		if len(o.bees) > 0 || o.hiddenBeeCount > 0 {
			renderSidebarBeeSubRow(s, o)
		}
	} else {
		hasBeesMemo := ui.NewMemo(func() bool {
			cur := getOpt()
			return len(cur.bees) > 0 || cur.hiddenBeeCount > 0
		})
		beeSlotMemo := ui.NewMemo(func() sidebarBeeSlotKey {
			_ = beesSig.Get()
			cur := getOpt()
			sel := selectionSig.Get()
			h := sidebarFNVOffset64
			for _, b := range cur.bees {
				h = hashStringFNV(h, b.ID)
				h = hashStringFNV(h, b.Title)
				h = hashStringFNV(h, resolveBeeStatus(s, thID, b))
				if b.ID == sel {
					h = hashUint64FNV(h, 1)
				} else {
					h = hashUint64FNV(h, 0)
				}
			}
			return sidebarBeeSlotKey{
				count:       len(cur.bees),
				hiddenCount: cur.hiddenBeeCount,
				folded:      beesEffectivelyFolded(s, thID, cur.bees),
				selected:    sel == thID,
				digest:      h,
			}
		})
		ui.Show(hasBeesMemo, func() {
			ui.Column().Key(o.keyPrefix + "th-bees-slot-" + o.projectID + "-" + thID).
				Style(style.Width(style.Fill)).
				Children(func() {
					ui.DynamicOn(beeSlotMemo.Get, func(_ sidebarBeeSlotKey) {
						cur := ui.Untrack(getOpt)
						cur.selected = selectionSig.Peek() == thID
						if len(cur.bees) > 0 || cur.hiddenBeeCount > 0 {
							renderSidebarBeeSubRow(s, cur)
						}
					})
				})
		})
	}

	renderMoveToProjectPopover(s, thID, row)
}

func renderSidebarStatusSlotFromKey(keyPrefix, thID string, sk sidebarStatusSlotKey) {
	secondaryText := style.Palette.TextMuted
	switch sk.kind {
	case sidebarStatusPending:
		ui.Row().Key(keyPrefix+"pending-mark-"+thID).
			Style(style.Margin(0, 2, 0, 2), style.Gap(Space1), style.Align(style.Center)).
			Label(locale.T("sideThreadNeedsApproval")).
			Children(func() {
				ui.Icon(IconAlertTriangle()).
					Style(style.Width(sidebarRowActionIconSize), style.Height(sidebarRowActionIconSize), style.TextColor(style.Palette.Warning))
				ui.Text(locale.T("sideThreadNeedsApproval")).
					Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(style.Palette.Warning), style.MaxLines(1))
			})
	case sidebarStatusRunning:
		ui.Text(sk.runningLabel).
			Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(secondaryText), style.MaxLines(1))
	case sidebarStatusWaiting:
		label := locale.T("sideThreadBg")
		if sk.backgroundTasks > 1 {
			label = locale.T("sideThreadBgCount", "count", sk.backgroundTasks)
		}
		ui.Row().Key(keyPrefix+"waiting-bg-"+thID).
			Style(style.Margin(0, 2, 0, 2), style.Gap(Space1), style.Align(style.Center)).
			Label(locale.T("sideThreadWaitingBgLabel")).
			Tooltip(locale.T("sideThreadWaitingBgTip", "count", sk.backgroundTasks)).
			Children(func() {
				ui.Icon(IconClock()).
					Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent))
				ui.Text(label).
					Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(style.Palette.Accent), style.MaxLines(1))
			})
	case sidebarStatusUnread:
		ui.Box().Key(keyPrefix+"unread-dot-"+thID).
			Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Accent), style.Margin(0, 2, 0, 2))
	case sidebarStatusPinned:
		ui.Icon(IconPin()).
			Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(secondaryText), style.Margin(0, 2, 0, 0))
	case sidebarStatusTime:
		ui.Text(sk.relTime).
			Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(secondaryText))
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
// 未记录本轮起点时按最后一条用户消息时间、其次最近活动时间计算。
func sidebarRunningLabel(th Thread, now time.Time) string {
	return sidebarRunningLabelAt(th, time.Time{}, now)
}

// sidebarRunningLabelAt 优先以本轮运行起点 runStart 计算运行耗时，零值时（如应用重启时会话已在运行）
// 退回用户最后一条消息时间，再退回最近活动时间。
func sidebarRunningLabelAt(th Thread, runStart, now time.Time) string {
	start := runStart
	if start.IsZero() {
		start = th.LastUserMessageAt
	}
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
	switch s.sidebarStatusSlotKind(thVal) {
	case sidebarStatusPending:
		// 待审批用警示三角加一行同样的短字说明原因，比单个图标更明确；
		// 宽度紧张时只截断文字，行高保持不变。
		ui.Row().Key("pending-mark-"+thVal.ID).
			Style(style.Margin(0, 2, 0, 2), style.Gap(Space1), style.Align(style.Center)).
			Label(locale.T("sideThreadNeedsApproval")).
			Children(func() {
				ui.Icon(IconAlertTriangle()).
					Style(style.Width(sidebarRowActionIconSize), style.Height(sidebarRowActionIconSize), style.TextColor(style.Palette.Warning))
				ui.Text(locale.T("sideThreadNeedsApproval")).
					Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(style.Palette.Warning), style.SingleLine(true))
			})
	case sidebarStatusRunning:
		// 运行中用相对时长说明这一轮已经跑了多久；同一时间只占行尾，不再显示相对时间。
		ui.Text(sidebarRunningLabelAt(thVal, s.threadRunStart(thVal.ID), time.Now())).
			Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(secondaryText), style.SingleLine(true))
	case sidebarStatusWaiting:
		// 回合已结束但仍有后台任务在跑：强调色时钟加「后台 N」，与运行中的时长文案区分开。
		label := locale.T("sideThreadBg")
		if thVal.BackgroundTasks > 1 {
			label = locale.T("sideThreadBgCount", "count", thVal.BackgroundTasks)
		}
		ui.Row().Key("waiting-bg-"+thVal.ID).
			Style(style.Margin(0, 2, 0, 2), style.Gap(Space1), style.Align(style.Center)).
			Label(locale.T("sideThreadWaitingBgLabel")).
			Tooltip(locale.T("sideThreadWaitingBgTip", "count", thVal.BackgroundTasks)).
			Children(func() {
				ui.Icon(IconClock()).
					Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(style.Palette.Accent))
				ui.Text(label).
					Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(style.Palette.Accent), style.SingleLine(true))
			})
	case sidebarStatusUnread:
		// 仍在忙的会话不算未读，见 hasThreadUnread。
		ui.Box().Key("unread-dot-"+thVal.ID).
			Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Accent), style.Margin(0, 2, 0, 2))
	case sidebarStatusPinned:
		ui.Icon(IconPin()).
			Style(style.Width(sidebarRowMetaIconSize), style.Height(sidebarRowMetaIconSize), style.TextColor(secondaryText), style.Margin(0, 2, 0, 0))
	case sidebarStatusTime:
		ui.Text(formatRelativeTime(threadActivityTime(thVal))).
			Style(style.FontSize(sidebarFontBind(FontSizeRelativeTime)), style.TextColor(secondaryText))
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

// agentResumeAccount 返回会话当前显式指定的 agy 账号 ID，以 chatState 为准、快照兜底。
func agentResumeAccount(s *chatState, th Thread) string {
	account := th.Account
	if s == nil || th.ID == "" {
		return account
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.threads {
		if s.threads[i].ID == th.ID {
			return s.threads[i].Account
		}
	}
	return account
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
		thVal = s.sidebarLiveThread(projectID, thVal)
		// 第一组：主操作，最常用的转发与新窗口打开。
		m.Item(locale.T("sideThreadForwardToNew")).OnClick(func() {
			s.forwardThread(projectID, thVal.ID)
		})
		if s.openThreadWindow != nil {
			m.Item(locale.T("sideThreadOpenInNewWindow")).OnClick(func() {
				s.openThreadWindow(thVal.ID)
			})
		}
		m.Separator()
		// 第二组：会话自身的属性变更（重命名、置顶、休眠、迁入 Worktree）。
		m.Item(locale.T("sideThreadRenameEllipsis")).OnClick(func() {
			s.openRenameModal(thVal.ID, thVal.Title)
		})
		pinLabel := locale.T("sideThreadPin")
		if thVal.Pinned {
			pinLabel = locale.T("sideThreadUnpin")
		}
		m.Item(pinLabel).OnClick(func() {
			s.setThreadPinned(thVal.ID, !thVal.Pinned)
		})
		dormantLabel := locale.T("sideThreadMarkDormant")
		if thVal.Dormant {
			dormantLabel = locale.T("sideThreadReactivate")
		}
		m.Item(dormantLabel).OnClick(func() {
			if thVal.Dormant {
				// 取消休眠不产生撤销令牌，沿用原有路径。
				s.setThreadDormant(thVal.ID, false)
			} else {
				// 休眠后 10 秒内可通过撤销条或项目菜单撤销。
				s.markDormantWithUndo(projectID, thVal.ID)
			}
		})
		if chatsID := s.chatsProjectID(); chatsID != "" && projectID == chatsID {
			m.Item(locale.T("sideThreadMoveToProjectEllipsis")).OnClick(func() {
				s.openMoveToProjectModal(thVal.ID)
			})
		} else {
			m.Item(locale.T("sideThreadMoveToWorktreeEllipsis")).OnClick(func() {
				s.openWorktreeMove(thVal.ID)
			})
		}
		m.Separator()
		// 第三组：导出与复制类（不改动会话本身）。
		m.Item(locale.T("sideThreadExportEllipsis")).OnClick(func() {
			s.exportThread(thVal.ID)
		})
		m.Item(locale.T("sideThreadCopyMarkdown")).OnClick(func() {
			s.copyThreadMarkdown(thVal.ID)
		})
		// 会话目录：存在 AI worktree 时用 worktree 路径，否则用项目路径。
		threadDir := s.aiWorktreePath(thVal.ID)
		if threadDir == "" {
			threadDir = s.projectPathByID(projectID)
		}
		m.Item(locale.T("sideThreadCopyID")).OnClick(func() {
			c.WriteClipboard(thVal.ID)
			s.setToast(locale.T("sideThreadCopiedID"))
		})
		resumeProvider, resumeSessionID := agentResumeTarget(s, thVal)
		if harness.ResumeTemplate(resumeProvider) != "" {
			resumeBinary := s.providerBinaryFor(resumeProvider)
			var resumeHome string
			if strings.EqualFold(strings.TrimSpace(resumeProvider), "agy") && resumeSessionID != "" && s.client != nil {
				resumeHome = s.client.AgyResumeHome(resumeSessionID, thVal.ID, agentResumeAccount(s, thVal))
			}
			resumeOptsFor := func(powershell bool) harness.ResumeOptions {
				if resumeHome == "" {
					return harness.ResumeOptions{}
				}
				return harness.AgyIsolatedResumeOptions(resumeHome, powershell)
			}
			resume := harness.FormatResumeCommandInWithOptions(threadDir, resumeProvider, resumeBinary, resumeSessionID, false, resumeOptsFor(false))
			m.Item(locale.T("sideThreadCopyResume")).Disabled(resume == "").OnClick(func() {
				if _, _, kind := loginenv.CommandShell(""); strings.Contains(kind, "PowerShell") {
					resume = harness.FormatResumeCommandInWithOptions(threadDir, resumeProvider, resumeBinary, resumeSessionID, true, resumeOptsFor(true))
				}
				c.WriteClipboard(resume)
				s.setToast(locale.T("sideThreadCopiedResume"))
			})
		}
		if threadDir != "" {
			m.Item(locale.T("sideProjCopyPath")).OnClick(func() {
				c.WriteClipboard(threadDir)
				s.setToast(locale.T("sideProjCopiedPath"))
			})
			m.Item(revealInFileManagerLabel()).OnClick(func() {
				mygo.Shell.ShowItemInFolder(threadDir)
			})
		}
		m.Separator()
		// 第四组：危险操作，放在最后。
		m.Item(locale.T("sideThreadArchive")).OnClick(func() {
			// 单条归档也返回撤销令牌，可从撤销条撤销。
			s.archiveThreadWithUndo(projectID, thVal.ID)
		})
		m.Item(locale.T("sideThreadDeleteEllipsis")).Danger().OnClick(func() {
			// E-01：删除前确认关闭时跳过确认框，直接删除。
			if confirmBeforeDeleting(s) {
				s.openDeleteModal(thVal.ID, thVal.Title)
			} else {
				s.deleteThreadNow(thVal.ID, thVal.Title)
			}
		})
	}
}

// renderThreadRowHoverActions 渲染会话行悬停或焦点进入时右侧的「更多操作」按钮（ellipsis 图标，
// 热区至少 ControlSM，点击打开该会话的上下文菜单）。休眠入口只保留在右键菜单与项目菜单里，
// 行悬停不再提供按钮，避免误点把会话休眠掉。
func renderThreadRowHoverActions(s *chatState, o sidebarThreadRowOptions, thVal Thread) ui.Element {
	return IconButton(IconButtonProps{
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
	bindSidebarUIContext(s)
	c := ui.Current()
	layoutSig := s.sidebarLayoutSignal()
	s.mu.Lock()
	initOpen := s.renameModalOpen
	initTitle := s.renameThreadTitle
	s.mu.Unlock()

	openSig := ui.NewSignal(initOpen)
	titleSig := ui.NewSignal(initTitle)
	ui.Watch(func() bool {
		return layoutSig.Get().renameModalOpen
	}, func(wantOpen, _ bool) {
		var wantTitle string
		if wantOpen {
			s.mu.Lock()
			wantTitle = s.renameThreadTitle
			s.mu.Unlock()
		}
		if openSig.Peek() != wantOpen {
			openSig.Set(wantOpen)
		}
		if wantOpen && titleSig.Peek() != wantTitle {
			titleSig.Set(wantTitle)
		}
	})
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			s.closeRenameModal()
		}
	})
	ui.Watch(titleSig.Get, func(v, _ string) {
		s.mu.Lock()
		changed := s.renameThreadTitle != v
		s.renameThreadTitle = v
		s.mu.Unlock()
		if changed {
			s.invalidate()
		}
	})

	const renameModalHeight = 200
	winSize := c.Size()
	modalDragModal(modalDragRenameThread, openSig, func() {
		ui.Column().Key("modal-rename-card").
			Label("modal-rename-card").
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					width, _ := modalResizeSize(modalDragRenameThread, 380, renameModalHeight, 360, 160, sz.Width, sz.Height)
					return width
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, height := modalResizeSize(modalDragRenameThread, 380, renameModalHeight, 360, 160, sz.Width, sz.Height)
					return height
				}),
				style.Background(style.Palette.Surface),
				style.BorderColor(style.Palette.Border),
				style.BorderWidth(1),
				style.Radius(RadiusLG),
				style.Padding(Space5),
				style.Gap(Space4),
			).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragRenameThread, ui.Row().Key("modal-rename-title-row").Style(style.Width(style.Fill), modalDragHandleStyle).Children(func() {
					ui.Text(locale.T("sideThreadRenameTitle")).
						Style(style.FontSize(sidebarFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				}))

				ui.TextInput(titleSig).
					Placeholder(locale.T("sideThreadRenamePlaceholder")).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							if strings.TrimSpace(titleSig.Peek()) != "" {
								s.submitRename()
							}
							return true
						}
						if k.Key == ui.KeyEscape {
							s.closeRenameModal()
							return true
						}
						return false
					}).
					Key("modal-rename-input").
					Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.25)), style.BorderColor(style.Palette.Border), style.BorderWidth(1), style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Width(style.Fill)).
					AutoFocus()

				ui.Row().Key("modal-rename-actions").
					Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space3)).
					Children(func() {
						Button(ButtonOpts{
							Key:     "modal-rename-cancel",
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							OnClick: func() {
								s.closeRenameModal()
							},
						})

						Button(ButtonOpts{
							Key:     "modal-rename-confirm",
							Text:    locale.T("sideThreadConfirm"),
							Variant: ButtonPrimary,
							Disabled: func() bool {
								return strings.TrimSpace(titleSig.Get()) == ""
							},
							OnClick: func() {
								if strings.TrimSpace(titleSig.Peek()) != "" {
									s.submitRename()
								}
							},
						})
					})
				sz := winSize.Peek()
				width, height := modalResizeSizePeek(modalDragRenameThread, 380, renameModalHeight, 360, 160, sz.Width, sz.Height)
				modalResizeGripsMin(modalDragRenameThread, width, height, 360, 160)
			})
	})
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
	bindSidebarUIContext(s)
	layoutSig := s.sidebarLayoutSignal()
	openMemo := ui.NewMemo(func() bool {
		return layoutSig.Get().deleteModalOpen
	})
	ui.Show(openMemo, func() {
		s.mu.Lock()
		title := s.deleteThreadTitle
		s.mu.Unlock()

		desc := locale.T("sideThreadDeleteDesc")
		if title != "" {
			desc = locale.T("sideThreadDeleteDescNamed", "title", fmt.Sprintf("%q", title))
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:          modalDragDeleteThread,
			Open:         openSig,
			Tone:         ConfirmDanger,
			Title:        locale.T("sideThreadDeleteTitle"),
			Body:         desc,
			ConfirmLabel: locale.T("commonDelete"),
			// 确认与取消都沿用原有语义：confirmDelete 内部会先关闭弹窗再异步删除。
			OnConfirm: func() {
				openSig.Set(false)
				s.confirmDelete()
			},
			OnCancel: func() {
				openSig.Set(false)
				s.closeDeleteModal()
			},
		})
	}, func() {
		RenderConfirmDialog(ConfirmDialog{Key: modalDragDeleteThread})
	})
}

func renderRemoveProjectModal(s *chatState) {
	bindSidebarUIContext(s)
	layoutSig := s.sidebarLayoutSignal()
	openMemo := ui.NewMemo(func() bool {
		return layoutSig.Get().removeProjModalOpen
	})
	ui.Show(openMemo, func() {
		s.mu.Lock()
		name := s.removeProjName
		s.mu.Unlock()

		desc := locale.T("sideProjRemoveModalDesc")
		if name != "" {
			desc = locale.T("sideProjRemoveModalDescNamed", "name", fmt.Sprintf("%q", name))
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:          modalDragRemoveProject,
			Open:         openSig,
			Tone:         ConfirmDanger,
			Title:        locale.T("sideProjRemoveModalTitle"),
			Body:         desc,
			ConfirmLabel: locale.T("sideProjRemoveConfirm"),
			OnConfirm: func() {
				openSig.Set(false)
				s.confirmRemoveProject()
			},
			OnCancel: func() {
				openSig.Set(false)
				s.closeRemoveProjectModal()
			},
		})
	}, func() {
		RenderConfirmDialog(ConfirmDialog{Key: modalDragRemoveProject})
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
				prevBusy := s.threadBusySnapshotLocked()
				s.threadsByProj[projectID] = s.reconcileProjectThreadsLocked(projectID, threads)
				var all []Thread
				for _, list := range s.threadsByProj {
					all = append(all, list...)
				}
				s.threads = SortThreads(all)
				s.syncThreadRunStartsLocked(prevBusy, time.Now(), true)
				// 整份列表重载可能带来新的待处理请求/运行标记。
				s.bumpThreadsRuntimeLocked()
				if s.collapsedProj == nil {
					s.collapsedProj = make(map[string]bool)
				}
				s.collapsedProj[projectID] = false
				s.mu.Unlock()
				s.publishCatalog()
				s.publishSidebarLayout()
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
		s.publishCatalog()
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

	rev    uint64
	revSig *ui.Signal[uint64]
}

func (ws *worktreeUIState) signal() *ui.Signal[uint64] {
	ws.mu.Lock()
	sig := ws.revSig
	if sig == nil {
		sig = ui.NewSignal(ws.rev)
		ws.revSig = sig
	}
	ws.mu.Unlock()
	return sig
}

func (ws *worktreeUIState) publish(s *chatState) {
	if ws == nil {
		return
	}
	ws.mu.Lock()
	ws.rev++
	rev := ws.rev
	sig := ws.revSig
	ws.mu.Unlock()
	if sig == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		if s != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
		}
		ws.mu.Lock()
		stale := ws.revSig != sig || ws.rev != rev
		ws.mu.Unlock()
		if stale {
			return
		}
		sig.Set(rev)
	})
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
	prevBusy := s.threadBusySnapshotLocked()
	s.threadsByProj[projectID] = s.reconcileProjectThreadsLocked(projectID, threads)
	var all []Thread
	for _, list := range s.threadsByProj {
		all = append(all, list...)
	}
	s.threads = SortThreads(all)
	s.syncThreadRunStartsLocked(prevBusy, time.Now(), true)
	// 整份列表重载可能带来新的待处理请求/运行标记。
	s.bumpThreadsRuntimeLocked()
	if s.collapsedProj == nil {
		s.collapsedProj = make(map[string]bool)
	}
	s.collapsedProj[projectID] = false
	s.mu.Unlock()
	s.publishCatalog()
	s.publishSidebarLayout()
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
	ws.publish(s)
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
	ws.publish(s)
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
		ws.publish(s)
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
	ws.publish(s)
	s.invalidate()

	go func() {
		n, err := s.client.CleanSafeWorktrees(context.Background())
		ws.mu.Lock()
		ws.cleaning = false
		ws.mu.Unlock()
		ws.publish(s)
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
	ws.publish(s)
	s.invalidate()
}

func (s *chatState) closeWorktreeMove() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveOpen = false
	ws.moveThreadID = ""
	ws.moveBranch = ""
	ws.mu.Unlock()
	ws.publish(s)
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
	ws.publish(s)
	s.invalidate()

	go func() {
		ctx := context.Background()
		err := s.client.MoveToWorktree(ctx, id, branch, transfer)
		ws.mu.Lock()
		ws.moving = false
		ws.mu.Unlock()
		ws.publish(s)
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
	bindSidebarUIContext(s)
	c := ui.Current()
	ws := getWorktreeUIState(s)
	wsSig := ws.signal()
	ws.mu.Lock()
	initOpen := ws.manageOpen
	ws.mu.Unlock()

	closeManage := func() {
		ws.mu.Lock()
		ws.manageOpen = false
		ws.mu.Unlock()
		ws.publish(s)
		s.invalidate()
	}

	openSig := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		_ = wsSig.Get()
		ws.mu.Lock()
		want := ws.manageOpen
		ws.mu.Unlock()
		return want
	}, func(want, _ bool) {
		if openSig.Peek() != want {
			openSig.Set(want)
		}
	})
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			closeManage()
		}
	})

	bodyMemo := ui.NewMemo(func() uint64 {
		rev := wsSig.Get()
		ws.mu.Lock()
		open := ws.manageOpen
		ws.mu.Unlock()
		if !open {
			return 0
		}
		return rev + 1
	})

	winSize := c.Size()
	modalDragModal(modalDragWorktreeManage, openSig, func() {
		ui.Column().Key("modal-worktree-card").
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					width, _ := modalResizeSize(modalDragWorktreeManage, 480, 500, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return width
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, height := modalResizeSize(modalDragWorktreeManage, 480, 500, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
					return height
				}),
				style.Background(style.Palette.Surface),
				style.BorderColor(style.Palette.Border),
				style.BorderWidth(1),
				style.Radius(RadiusLG),
				style.Padding(Space5),
				style.Gap(Space4),
			).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragWorktreeManage, ui.Row().Key("modal-worktree-title-row").Style(style.Width(style.Fill), modalDragHandleStyle).Children(func() {
					ui.Text(locale.T("sideWorktreeManageTitle")).
						Style(style.FontSize(sidebarFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				}))

				ui.DynamicOn(bodyMemo.Get, func(rev uint64) {
					if rev == 0 {
						return
					}
					ws.mu.Lock()
					projectPath := ws.manageProjectPath
					scanning := ws.scanning
					scanErr := ws.scanErr
					var items []WorktreeInfo
					for _, it := range ws.items {
						if it.ProjectPath == projectPath {
							items = append(items, it)
						}
					}
					ws.mu.Unlock()

					switch {
					case scanning:
						ui.Row().Key("modal-worktree-scanning").
							Style(style.Gap(Space2), style.Align(style.Center)).
							Children(func() {
								LoadingIndicator(nil, "", IconSM, ThemeAccent())
								ui.Text(locale.T("sideWorktreeScanning")).
									Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
							})
					case scanErr != "":
						ui.Row().Key("modal-worktree-error").
							Style(style.Gap(Space3), style.Align(style.Center)).
							Children(func() {
								ui.Text(scanErr).
									Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
								Button(ButtonOpts{
									Key:     "modal-worktree-retry",
									Text:    locale.T("commonRetry"),
									Variant: ButtonSecondary,
									OnClick: func() {
										s.scanWorktrees()
									},
								})
							})
					case len(items) == 0:
						ui.Text(locale.T("sideWorktreeNone")).
							Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
					default:
						ui.ScrollView().Key("modal-worktree-scroll").
							Style(
								style.MaxHeight(func() float32 {
									sz := winSize.Get()
									_, height := modalResizeSize(modalDragWorktreeManage, 480, 500, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
									return max(0, height-180)
								}),
								style.Grow(1),
							).
							Children(func() {
								ui.Column().Key("modal-worktree-list").
									Style(style.Width(style.Fill), style.Gap(Space0)).
									Children(func() {
										for _, it := range items {
											renderWorktreeRow(it)
										}
									})
							})
					}
				})

				ui.Row().Key("modal-worktree-actions").
					Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space3)).
					Children(func() {
						Button(ButtonOpts{
							Key:     "modal-worktree-close",
							Text:    locale.T("commonClose"),
							Variant: ButtonSecondary,
							OnClick: func() {
								closeManage()
							},
						})
						Button(ButtonOpts{
							Key:     "modal-worktree-clean",
							Text:    locale.T("sideWorktreeCleanSafe"),
							Variant: ButtonPrimary,
							Disabled: func() bool {
								_ = wsSig.Get()
								ws.mu.Lock()
								sc := ws.scanning
								ws.mu.Unlock()
								return sc
							},
							Loading: func() bool {
								_ = wsSig.Get()
								ws.mu.Lock()
								cl := ws.cleaning
								ws.mu.Unlock()
								return cl
							},
							OnClick: func() {
								s.cleanSafeWorktrees()
							},
						})
					})
				sz := winSize.Peek()
				width, height := modalResizeSizePeek(modalDragWorktreeManage, 480, 500, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
				modalResizeGrips(modalDragWorktreeManage, width, height)
			})
	})
}

func renderWorktreeRow(it WorktreeInfo) {
	key := "modal-worktree-row-" + it.Path
	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Gap(Space3), style.Align(style.Center)).
		Children(func() {
			ui.Text(filepath.Base(it.Path)).
				Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.SingleLine(true))
			ui.Text(it.Branch).
				Style(style.FontSize(sidebarFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
			ui.Text(formatFileSize(it.SizeBytes)).
				Style(style.FontSize(sidebarFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
			ui.Text(locale.T("sideWorktreeAgeDays", "days", it.AgeDays)).
				Style(style.FontSize(sidebarFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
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
		Style(style.Padding(Hairline, Space2), style.Radius(RadiusXS), style.Background(color.Alpha(0.15))).
		Children(func() {
			ui.Text(text).
				Style(style.FontSize(sidebarFontBind(TypeCaption)), style.TextColor(color))
		})
}

func renderWorktreeMoveModal(s *chatState) {
	bindSidebarUIContext(s)
	c := ui.Current()
	ws := getWorktreeUIState(s)
	wsSig := ws.signal()
	ws.mu.Lock()
	initOpen := ws.moveOpen
	initBranch := ws.moveBranch
	initTransfer := ws.moveTransfer
	ws.mu.Unlock()

	openSig := ui.NewSignal(initOpen)
	branchSig := ui.NewSignal(initBranch)
	transferSig := ui.NewSignal(initTransfer)

	ui.Watch(func() bool {
		_ = wsSig.Get()
		ws.mu.Lock()
		wantOpen := ws.moveOpen
		ws.mu.Unlock()
		return wantOpen
	}, func(wantOpen, _ bool) {
		var wantBranch string
		var wantTransfer bool
		if wantOpen {
			ws.mu.Lock()
			wantBranch = ws.moveBranch
			wantTransfer = ws.moveTransfer
			ws.mu.Unlock()
		}
		if openSig.Peek() != wantOpen {
			openSig.Set(wantOpen)
		}
		if wantOpen && branchSig.Peek() != wantBranch {
			branchSig.Set(wantBranch)
		}
		if wantOpen && transferSig.Peek() != wantTransfer {
			transferSig.Set(wantTransfer)
		}
	})
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			s.closeWorktreeMove()
		}
	})
	ui.Watch(branchSig.Get, func(v, _ string) {
		ws.mu.Lock()
		ws.moveBranch = v
		ws.mu.Unlock()
	})
	ui.Watch(transferSig.Get, func(v, _ bool) {
		ws.mu.Lock()
		ws.moveTransfer = v
		ws.mu.Unlock()
	})

	const worktreeMoveModalHeight = 240
	winSize := c.Size()
	modalDragModal(modalDragWorktreeMove, openSig, func() {
		ui.Column().Key("modal-worktree-move-card").
			Label("modal-worktree-move-card").
			Style(
				style.Width(func() float32 {
					sz := winSize.Get()
					width, _ := modalResizeSize(modalDragWorktreeMove, 380, worktreeMoveModalHeight, 360, 160, sz.Width, sz.Height)
					return width
				}),
				style.Height(func() float32 {
					sz := winSize.Get()
					_, height := modalResizeSize(modalDragWorktreeMove, 380, worktreeMoveModalHeight, 360, 160, sz.Width, sz.Height)
					return height
				}),
				style.Background(style.Palette.Surface),
				style.BorderColor(style.Palette.Border),
				style.BorderWidth(1),
				style.Radius(RadiusLG),
				style.Padding(Space5),
				style.Gap(Space4),
			).
			Children(func() {
				// 标题行同时是弹窗的拖拽把手。
				modalDragHandle(modalDragWorktreeMove, ui.Row().Key("modal-worktree-move-title-row").Style(style.Width(style.Fill), modalDragHandleStyle).Children(func() {
					ui.Text(locale.T("sideWorktreeMoveTitle")).
						Style(style.FontSize(sidebarFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
				}))

				ui.TextInput(branchSig).
					Placeholder(locale.T("sideWorktreeMovePlaceholder")).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							s.submitWorktreeMove()
							return true
						}
						if k.Key == ui.KeyEscape {
							s.closeWorktreeMove()
							return true
						}
						return false
					}).
					Key("modal-worktree-move-input").
					Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.25)), style.BorderColor(style.Palette.Border), style.BorderWidth(1), style.Radius(RadiusSM), style.Padding(Space2, Space4), style.Width(style.Fill)).
					AutoFocus()

				ui.Row().Key("modal-worktree-move-transfer").
					Style(style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						ui.Toggle(transferSig, locale.T("sideWorktreeMoveTransfer")).Key("modal-worktree-move-transfer-check")
						ui.Text(locale.T("sideWorktreeMoveTransfer")).
							Style(style.FontSize(sidebarFontBind(TypeBody)), style.TextColor(style.Palette.Text))
					})

				ui.Row().Key("modal-worktree-move-actions").
					Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space3)).
					Children(func() {
						Button(ButtonOpts{
							Key:     "modal-worktree-move-cancel",
							Text:    locale.T("commonCancel"),
							Variant: ButtonSecondary,
							OnClick: func() {
								s.closeWorktreeMove()
							},
						})
						Button(ButtonOpts{
							Key:     "modal-worktree-move-confirm",
							Text:    locale.T("sideWorktreeMoveConfirm"),
							Variant: ButtonPrimary,
							Loading: func() bool {
								_ = wsSig.Get()
								ws.mu.Lock()
								mv := ws.moving
								ws.mu.Unlock()
								return mv
							},
							OnClick: func() {
								s.submitWorktreeMove()
							},
						})
					})
				sz := winSize.Peek()
				width, height := modalResizeSizePeek(modalDragWorktreeMove, 380, worktreeMoveModalHeight, 360, 160, sz.Width, sz.Height)
				modalResizeGripsMin(modalDragWorktreeMove, width, height, 360, 160)
			})
	})
}

func (s *chatState) openMoveToProjectModal(threadID string) {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveToProjectOpen = true
	ws.moveToProjectThreadID = threadID
	ws.movingToProject = false
	ws.mu.Unlock()
	ws.moveToProjectList.reset()
	ws.publish(s)
	s.invalidate()
}

func (s *chatState) closeMoveToProjectModal() {
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	ws.moveToProjectOpen = false
	ws.moveToProjectThreadID = ""
	ws.mu.Unlock()
	ws.publish(s)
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
	ws.publish(s)
	s.invalidate()

	oldProjectID := s.chatsProjectID()
	go func() {
		err := s.client.MoveThreadToProject(threadID, projectID)
		ws.mu.Lock()
		ws.movingToProject = false
		ws.mu.Unlock()
		ws.publish(s)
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
		s.publishCatalog()
		s.publishSidebarLayout()
		s.selectThread(threadID)
		if oldProjectID != "" {
			s.loadThreads(oldProjectID, false)
		}
		s.loadThreads(projectID, false)
	}()
}

func renderMoveToProjectPopover(s *chatState, threadID string, anchor ui.Element) {
	bindSidebarUIContext(s)
	ws := getWorktreeUIState(s)
	wsSig := ws.signal()
	ws.mu.Lock()
	initOpen := ws.moveToProjectOpen && ws.moveToProjectThreadID == threadID
	ws.mu.Unlock()

	openSig := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		_ = wsSig.Get()
		ws.mu.Lock()
		want := ws.moveToProjectOpen && ws.moveToProjectThreadID == threadID
		ws.mu.Unlock()
		return want
	}, func(want, _ bool) {
		if openSig.Peek() != want {
			openSig.Set(want)
		}
	})

	appPopover(anchor, openSig, s.closeMoveToProjectModal, func() {
		ws.mu.Lock()
		moving := ws.movingToProject
		ws.mu.Unlock()

		s.mu.Lock()
		projects := make([]Project, len(s.projects))
		copy(projects, s.projects)
		s.mu.Unlock()
		projects = withoutProjects(projects, s.stewardProjectID(), s.chatsProjectID())

		items := make([]searchListItem, 0, len(projects))
		for _, p := range projects {
			items = append(items, searchListItem{ID: p.ID, Title: p.Name})
		}

		popoverCard(ui.Column().Key("move-to-project-content")).
			Label(locale.T("sideThreadMoveToProject")).
			Style(style.Width(320), style.Padding(Space2), style.Gap(Space1)).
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
				})
			})
	})
}
