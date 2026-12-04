package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/providers/agy/quota"
)

var usagePanelNow = time.Now

// usageStripSmallSize 是额度条里状态图标与加载转圈的边长，比 IconSM 更小以免撑高单行。
const usageStripSmallSize float32 = 10

// composerCreditsTTL 是 Composer 余额缓存的过期时间：过期后下一帧再在后台刷新。
const composerCreditsTTL = time.Minute

// composerCreditsEntry 是某个 provider 的一次余额读取结果；ok 为假表示后端不支持或还没读到数据。
type composerCreditsEntry struct {
	credits  ProviderCredits
	ok       bool
	err      string
	loading  bool
	loadedAt time.Time
}

type composerCreditsOpenTracker struct {
	usageOpen bool
	quotaOpen bool
}

// composerCreditsByChat 按 chatState 旁挂缓存 Composer 展示的提供方余额（chatState 字段不在本文件，
// 用旁挂表保存）。键是 chatState 指针，随会话对象存活；读写统一由 composerCreditsMu 保护。
var (
	composerCreditsMu         sync.Mutex
	composerCreditsByChat     = make(map[*chatState]map[string]composerCreditsEntry)
	composerCreditsOpenByChat = make(map[*chatState]composerCreditsOpenTracker)
)

// SetChatCreditsForProvider 为指定 chatState 与 provider 注入余额缓存（测试或外部注入用）。
func SetChatCreditsForProvider(s *chatState, provider string, credits ProviderCredits) {
	provider = strings.TrimSpace(provider)
	if s == nil || provider == "" {
		return
	}
	composerCreditsMu.Lock()
	if composerCreditsByChat[s] == nil {
		composerCreditsByChat[s] = make(map[string]composerCreditsEntry)
	}
	composerCreditsByChat[s][provider] = composerCreditsEntry{credits: credits, ok: true, loadedAt: time.Now()}
	composerCreditsMu.Unlock()
}

// getChatCreditsForProvider 读取 provider 的余额缓存；ok 为假表示没有可展示的余额。
func getChatCreditsForProvider(s *chatState, provider string) (ProviderCredits, bool) {
	provider = strings.TrimSpace(provider)
	if s == nil || provider == "" {
		return ProviderCredits{}, false
	}
	composerCreditsMu.Lock()
	defer composerCreditsMu.Unlock()
	entry, ok := composerCreditsByChat[s][provider]
	if !ok || !entry.ok {
		return ProviderCredits{}, false
	}
	return entry.credits, true
}

// getChatCreditsErrForProvider 读取 provider 最近一次余额读取失败的简短错误文案。
func getChatCreditsErrForProvider(s *chatState, provider string) string {
	provider = strings.TrimSpace(provider)
	if s == nil || provider == "" {
		return ""
	}
	composerCreditsMu.Lock()
	defer composerCreditsMu.Unlock()
	return composerCreditsByChat[s][provider].err
}

// clearComposerCreditsErr 清除指定 provider 的余额错误，使下次打开浮层时照常重试。
func (s *chatState) clearComposerCreditsErr(provider string) {
	provider = strings.TrimSpace(provider)
	if s == nil || provider == "" {
		return
	}
	composerCreditsMu.Lock()
	if entries := composerCreditsByChat[s]; entries != nil {
		if entry, ok := entries[provider]; ok && entry.err != "" {
			entry.err = ""
			entries[provider] = entry
		}
	}
	composerCreditsMu.Unlock()
}

// markComposerCreditsPopoverOpen 记录某类浮层曾经处于打开状态，用于关闭后重置错误缓存。
func markComposerCreditsPopoverOpen(s *chatState, usage, quota bool) {
	if s == nil {
		return
	}
	composerCreditsMu.Lock()
	tr := composerCreditsOpenByChat[s]
	if usage {
		tr.usageOpen = true
	}
	if quota {
		tr.quotaOpen = true
	}
	composerCreditsOpenByChat[s] = tr
	composerCreditsMu.Unlock()
}

// syncComposerCreditsPopoverState 在浮层从打开变为关闭时清理余额错误，保证下次打开浮层照常重试。
func syncComposerCreditsPopoverState(s *chatState) {
	if s == nil {
		return
	}
	composerCreditsMu.Lock()
	tr := composerCreditsOpenByChat[s]
	closed := (tr.usageOpen && !s.composerView.usageOpen) || (tr.quotaOpen && !s.composerView.quotaOpen)
	if tr.usageOpen && !s.composerView.usageOpen {
		tr.usageOpen = false
	}
	if tr.quotaOpen && !s.composerView.quotaOpen {
		tr.quotaOpen = false
	}
	composerCreditsOpenByChat[s] = tr
	if closed {
		if entries := composerCreditsByChat[s]; entries != nil {
			for k, entry := range entries {
				if entry.err != "" {
					entry.err = ""
					entries[k] = entry
				}
			}
		}
	}
	composerCreditsMu.Unlock()
}

func formatComposerCreditsErr(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return locale.T("cmpBalanceTimeout")
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		return locale.T("cmpBalanceReadFailed")
	}
	return locale.T("cmpBalanceReadFailedWithErr", "err", msg)
}

// loadComposerCreditsForProvider 后台加载 provider 的余额：同一 provider 一分钟内不重复请求。
// 后端未实现或不支持余额时不写入数据，因此这类 provider 不会出现在面板上。
func (s *chatState) loadComposerCreditsForProvider(provider string, force bool) {
	provider = strings.TrimSpace(provider)
	if s == nil || provider == "" || s.client == nil {
		return
	}
	now := time.Now()
	composerCreditsMu.Lock()
	entries := composerCreditsByChat[s]
	if entries == nil {
		entries = make(map[string]composerCreditsEntry)
		composerCreditsByChat[s] = entries
	}
	prev := entries[provider]
	if prev.loading {
		composerCreditsMu.Unlock()
		return
	}
	if !force && prev.err == "" && !prev.loadedAt.IsZero() && now.Sub(prev.loadedAt) < composerCreditsTTL {
		composerCreditsMu.Unlock()
		return
	}
	if !force && prev.err != "" {
		// 当前打开期间已失败，避免逐帧重复请求；关闭重开或手动刷新时清除 err 后再重试。
		composerCreditsMu.Unlock()
		return
	}
	// 先写入 loading 占位，避免同一并发渲染重复发起请求；不提前写 loadedAt，失败时保持零值。
	entries[provider] = composerCreditsEntry{credits: prev.credits, ok: prev.ok, loading: true, loadedAt: prev.loadedAt}
	composerCreditsMu.Unlock()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		defer cancel()
		credits, err := s.client.ProviderCredits(ctx, provider)
		composerCreditsMu.Lock()
		entries := composerCreditsByChat[s]
		if entries == nil {
			entries = make(map[string]composerCreditsEntry)
			composerCreditsByChat[s] = entries
		}
		entry := entries[provider]
		switch {
		case err == nil:
			entry = composerCreditsEntry{credits: credits, ok: true, loadedAt: time.Now()}
		case errors.Is(err, ErrNotImplemented):
			// 该 provider 没有余额接口：不展示，TTL 内不再请求。
			entry = composerCreditsEntry{loadedAt: time.Now()}
		default:
			// 读取失败：保留上一次的余额结果（若有），记录错误且不写 loadedAt，下次打开浮层时照常重试。
			entry = composerCreditsEntry{
				credits: entry.credits,
				ok:      entry.ok,
				err:     formatComposerCreditsErr(err),
			}
		}
		entries[provider] = entry
		composerCreditsMu.Unlock()
		s.invalidate()
	}()
}

// SetChatQuotaWindowsForProvider 为指定 provider 设置额度窗口缓存；provider 为空时
// 兼容旧行为，直接覆盖当前会话 provider 的缓存。
func SetChatQuotaWindowsForProvider(s *chatState, provider string, windows []ProviderQuotaWindow) {
	s.mu.Lock()
	provider = chatQuotaCacheKey(s, provider)
	if s.quotaWindowsByProvider == nil {
		s.quotaWindowsByProvider = make(map[string][]ProviderQuotaWindow)
	}
	if s.quotaErrs == nil {
		s.quotaErrs = make(map[string]string)
	}
	s.quotaWindowsByProvider[provider] = append([]ProviderQuotaWindow(nil), windows...)
	delete(s.quotaErrs, provider)
	if s.quotaLoadingProviders != nil {
		delete(s.quotaLoadingProviders, provider)
	}
	// 手动注入的数据视为已加载，渲染时不再触发请求、也不显示加载中。
	if provider != "" {
		if s.quotaLoadedProviders == nil {
			s.quotaLoadedProviders = make(map[string]time.Time)
		}
		s.quotaLoadedProviders[provider] = time.Now()
	}
	s.quotaProvider = provider
	s.quotaWindows = append([]ProviderQuotaWindow(nil), windows...)
	s.quotaErr = ""
	s.quotaLoading = false
	s.quotaLoadedAt = time.Now()
	s.mu.Unlock()
}

// chatQuotaCacheKey 把 provider 归一化为额度缓存键：为空时回退到当前会话 provider。
func chatQuotaCacheKey(s *chatState, provider string) string {
	provider = strings.TrimSpace(provider)
	if provider == "" {
		provider = strings.TrimSpace(s.quotaProvider)
	}
	return provider
}

// threadQuotaProvider 返回会话对应的额度 key：
// pi 线程的模型 ID 形如「magpie-jp/auto/deepseek-v4.1-flash」（第一段是 pi provider id），
// 内置引擎的 mcode 线程同样把 Magpie 端点编进模型串（「magpie-jp/auto」），额度都按
// magpie 端点区分，所以取第一段并加「pi:」或「mcode:」前缀；Magpie 端点自身的 provider
// （magpie、magpie2…magpie4）本身就是 key。其余情况沿用会话 provider。
func threadQuotaProvider(th *Thread) string {
	if th == nil {
		return ""
	}
	if th.Provider == "pi" || th.Provider == "mcode" {
		if model := strings.TrimSpace(th.Model); model != "" {
			if head, _, ok := strings.Cut(model, "/"); ok && head != "" {
				return th.Provider + ":" + head
			}
		}
	}
	return th.Provider
}

// getChatQuotaWindowsForProvider 读取指定 provider 的额度窗口缓存。
func getChatQuotaWindowsForProvider(s *chatState, provider string) []ProviderQuotaWindow {
	if s == nil || strings.TrimSpace(provider) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	provider = chatQuotaCacheKey(s, provider)
	return append([]ProviderQuotaWindow(nil), s.quotaWindowsByProvider[provider]...)
}

// composerQuotaLoadTimeout 是一次额度请求的最长等待时间：超时按失败/空态处理，
// 停止加载动画并允许重新发起请求。
const composerQuotaLoadTimeout = 15 * time.Second

// quotaLoadingKey 是额度请求发起时间旁挂表的键：会话对象 + provider。
type quotaLoadingKey struct {
	chat     *chatState
	provider string
}

// quotaLoadingSince 旁挂记录各 provider 额度请求的发起时间（chatState 字段不在本文件，
// 用旁挂表保存），用于判定请求是否已卡死。读写统一由 quotaLoadingSinceMu 保护。
var (
	quotaLoadingSinceMu sync.Mutex
	quotaLoadingSince   = make(map[quotaLoadingKey]time.Time)
)

// markQuotaLoadingSince 记录一次额度请求的发起时间。
func markQuotaLoadingSince(s *chatState, provider string) {
	quotaLoadingSinceMu.Lock()
	defer quotaLoadingSinceMu.Unlock()
	quotaLoadingSince[quotaLoadingKey{chat: s, provider: provider}] = time.Now()
}

// clearQuotaLoadingSince 清除额度请求的发起时间记录。
func clearQuotaLoadingSince(s *chatState, provider string) {
	quotaLoadingSinceMu.Lock()
	defer quotaLoadingSinceMu.Unlock()
	delete(quotaLoadingSince, quotaLoadingKey{chat: s, provider: provider})
}

// quotaLoadingExpired 返回某 provider 的额度请求是否已超过 composerQuotaLoadTimeout。
func quotaLoadingExpired(s *chatState, provider string) bool {
	quotaLoadingSinceMu.Lock()
	defer quotaLoadingSinceMu.Unlock()
	since, ok := quotaLoadingSince[quotaLoadingKey{chat: s, provider: provider}]
	return ok && time.Since(since) >= composerQuotaLoadTimeout
}

// quotaLoadedThread 记录各 provider 上次额度请求对应的会话：切换会话后「在用」账号
// 可能变了（多账号路由按会话绑定），缓存必须跟着会话失效，否则弹窗会沿用上一个会话的标记。
// 与 quotaLoadingSince 共用同一把锁与键类型。
var quotaLoadedThread = make(map[quotaLoadingKey]string)

// quotaLoadedThreadFor 返回某 provider 上次额度请求对应的会话 ID。
func quotaLoadedThreadFor(s *chatState, provider string) string {
	quotaLoadingSinceMu.Lock()
	defer quotaLoadingSinceMu.Unlock()
	return quotaLoadedThread[quotaLoadingKey{chat: s, provider: provider}]
}

// markQuotaLoadedThread 记录某 provider 本次额度请求对应的会话 ID。
func markQuotaLoadedThread(s *chatState, provider, threadID string) {
	quotaLoadingSinceMu.Lock()
	defer quotaLoadingSinceMu.Unlock()
	quotaLoadedThread[quotaLoadingKey{chat: s, provider: provider}] = threadID
}

// composerQuotaStatus 返回指定 provider 的加载中与错误状态。
func composerQuotaStatus(s *chatState, provider string) (loading bool, errText string) {
	s.mu.Lock()
	loading = s.quotaLoadingProviders[provider]
	errText = s.quotaErrs[provider]
	if errText == "" {
		// 手动刷新失败也要能在额度区域看到，不能被随后成功的读取掩盖。
		errText = s.quotaRefreshErrs[provider]
	}
	s.mu.Unlock()
	// 请求超过 15 秒仍未返回：不再显示加载动画，当作失败/空态渲染。
	if loading && quotaLoadingExpired(s, provider) {
		loading = false
	}
	return loading, errText
}

// loadComposerQuotaForProvider 按 provider 加载额度窗口：同一 provider 一分钟内不重复请求。
// 没有 client（例如尚未接上后端的嵌入状态）时安全返回，额度条随之不渲染。
func (s *chatState) loadComposerQuotaForProvider(provider, threadID, model string, force bool) {
	provider = strings.TrimSpace(provider)
	if provider == "" || s == nil || s.client == nil {
		return
	}
	s.mu.Lock()
	if s.quotaLoadingProviders == nil {
		s.quotaLoadingProviders = make(map[string]bool)
	}
	if s.quotaLoadedProviders == nil {
		s.quotaLoadedProviders = make(map[string]time.Time)
	}
	if s.quotaErrs == nil {
		s.quotaErrs = make(map[string]string)
	}
	if s.quotaWindowsByProvider == nil {
		s.quotaWindowsByProvider = make(map[string][]ProviderQuotaWindow)
	}
	if threadID == "" && model == "" {
		threadID = s.selectedThreadID
	}
	key := quotaGroupKey(chatQuotaCacheKey(s, provider), threadID, model, s.selectedThreadID)
	loadedAt := s.quotaLoadedProviders[key]
	// 会话切走后「在用」账号可能变了：会话变了就当作缓存过期，重新拉一次。
	if s.quotaLoadingProviders[key] {
		// 超过 15 秒仍在加载视为卡死：清掉状态并允许重新发起请求。
		if !quotaLoadingExpired(s, key) {
			s.mu.Unlock()
			return
		}
		delete(s.quotaLoadingProviders, key)
		clearQuotaLoadingSince(s, key)
	} else if !force && !loadedAt.IsZero() && time.Since(loadedAt) < time.Minute && quotaLoadedThreadFor(s, key) == threadID {
		s.mu.Unlock()
		return
	}
	s.quotaLoadingProviders[key] = true
	markQuotaLoadingSince(s, key)
	markQuotaLoadedThread(s, key, threadID)
	s.quotaProvider = provider
	s.quotaWindows = append([]ProviderQuotaWindow(nil), s.quotaWindowsByProvider[key]...)
	s.quotaErr = ""
	s.quotaLoading = true
	s.mu.Unlock()
	go func() {
		// 15 秒超时：RPC 无论如何返回（成功/失败/超时）都会清掉加载状态，不会无限转圈。
		ctx, cancel := context.WithTimeout(context.Background(), composerQuotaLoadTimeout)
		defer cancel()
		// 带上会话 ID：agy 多账号按会话绑定账号，「在用」要标在当前会话真正用的那个号上。
		ctx = WithQuotaModel(WithQuotaThread(ctx, threadID), model)
		windows, err := s.client.ProviderQuota(ctx, provider)
		s.mu.Lock()
		prevWindows := s.quotaWindowsByProvider[key]
		if len(windows) > 0 || (err == nil && (!force || len(prevWindows) == 0)) {
			s.quotaWindowsByProvider[key] = windows
		}
		delete(s.quotaErrs, key)
		if err != nil && !errors.Is(err, ErrNotImplemented) {
			s.quotaErrs[key] = err.Error()
		}
		delete(s.quotaLoadingProviders, key)
		clearQuotaLoadingSince(s, key)
		s.quotaLoadedProviders[key] = time.Now()
		s.quotaProvider = provider
		s.quotaWindows = append([]ProviderQuotaWindow(nil), s.quotaWindowsByProvider[key]...)
		s.quotaErr = s.quotaErrs[key]
		s.quotaLoading = false
		s.quotaLoadedAt = time.Now()
		s.mu.Unlock()
		s.invalidate()
	}()
}

// composerQuotaRefreshTimeout 是手动刷新额度的超时：网关要重新向厂商读取，比普通读取慢得多。
const composerQuotaRefreshTimeout = 30 * time.Second

// composerAgyOpenRefreshTimeout 是打开 agy 额度弹层或手动刷新全部 agy 账号额度时的超时时间。
const composerAgyOpenRefreshTimeout = 60 * time.Second

// composerQuotaRefreshing 返回某 provider 是否正在让网关重读额度。
func composerQuotaRefreshing(s *chatState, provider string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quotaRefreshingProviders[provider]
}

// composerQuotaRefreshErr 返回某 provider 最近一次手动刷新的错误。
func composerQuotaRefreshErr(s *chatState, provider string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.quotaRefreshErrs[provider]
}

// startComposerQuotaRefresh 以单飞方式在后台执行一次额度刷新，完成后强制重载 composer 额度缓存并请求重绘。
func (s *chatState) startComposerQuotaRefresh(provider, threadID, model string, timeout time.Duration, reloadCredits bool, refreshFn func(context.Context) error) {
	provider = strings.TrimSpace(provider)
	if provider == "" || s == nil || s.client == nil || refreshFn == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	if s.quotaRefreshingProviders == nil {
		s.quotaRefreshingProviders = make(map[string]bool)
	}
	if s.quotaRefreshingProviders[provider] {
		s.mu.Unlock()
		return
	}
	s.quotaRefreshingProviders[provider] = true
	if s.quotaRefreshErrs == nil {
		s.quotaRefreshErrs = make(map[string]string)
	}
	delete(s.quotaRefreshErrs, provider)
	s.mu.Unlock()
	s.invalidate()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		err := refreshFn(ctx)
		s.mu.Lock()
		delete(s.quotaRefreshingProviders, provider)
		if err != nil && !errors.Is(err, ErrNotImplemented) {
			s.quotaRefreshErrs[provider] = locale.T("cmpUsageRefreshFailed", "err", err.Error())
		}
		closed := s.closed
		s.mu.Unlock()
		if closed {
			return
		}
		// 无论刷新成败都重新读取：成功时拿到最新快照，失败时至少刷新一次缓存。
		s.loadComposerQuotaForProvider(provider, threadID, model, true)
		if reloadCredits {
			s.loadComposerCreditsForProvider(provider, true)
		}
		s.invalidate()
	}()
}

// refreshComposerQuotaForProvider 手动刷新某 provider 的额度：先让 Magpie 网关重新向厂商
// 读取（直连 provider 是空操作），再重新拉额度与余额。刷新期间按钮显示「刷新中…」并忽略
// 重复点击；刷新失败写进额度错误提示，但不阻止随后的读取。
func (s *chatState) refreshComposerQuotaForProvider(provider, threadID, model string) {
	timeout := composerQuotaRefreshTimeout
	if strings.TrimSpace(provider) == "agy" {
		timeout = composerAgyOpenRefreshTimeout
	}
	s.startComposerQuotaRefresh(provider, threadID, model, timeout, true, func(ctx context.Context) error {
		return s.client.RefreshProviderQuota(ctx, provider)
	})
}

// refreshComposerAgyQuotaOnOpen 在打开 agy 额度弹层时后台刷新近期用过的 agy 账号额度。
func (s *chatState) refreshComposerAgyQuotaOnOpen(provider, threadID, model string) {
	if strings.TrimSpace(provider) != "agy" {
		return
	}
	s.startComposerQuotaRefresh(provider, threadID, model, composerAgyOpenRefreshTimeout, false, func(ctx context.Context) error {
		return s.client.AgyRefreshRecentQuota(ctx)
	})
}

// quotaUsageSnapshot 记录某个账户上一次观察到的已用百分比。
type quotaUsageSnapshot struct {
	used map[string]float64
}

// quotaAccountGroup 是某个账户下的一组额度窗口（窗口名已去掉账户前缀）。
type quotaAccountGroup struct {
	account  string
	active   bool
	disabled bool
	windows  []ProviderQuotaWindow
}

// quotaWindowAccount 返回窗口所属账户与去掉账户前缀后的窗口名：
// 优先采用后端给出的 Account 字段，否则按「 · 」切分 Label，首段含 @ 时视为账户。
func quotaWindowAccount(w ProviderQuotaWindow) (account, name string) {
	label := strings.TrimSpace(w.Label)
	if account = strings.TrimSpace(w.Account); account != "" {
		name = strings.TrimSpace(strings.TrimPrefix(label, account+" · "))
		return account, name
	}
	if key, rest, ok := strings.Cut(label, " · "); ok && strings.Contains(key, "@") {
		return strings.TrimSpace(key), strings.TrimSpace(rest)
	}
	return "", label
}

// groupQuotaWindowsByAccount 按账户分组（保持窗口原有顺序），并汇总后端的 Active / Disabled 标记。
func groupQuotaWindowsByAccount(windows []ProviderQuotaWindow) []quotaAccountGroup {
	var groups []quotaAccountGroup
	index := make(map[string]int)
	for _, w := range windows {
		account, name := quotaWindowAccount(w)
		i, ok := index[account]
		if !ok {
			i = len(groups)
			index[account] = i
			// 先假定整组停用，只要有一个窗口没被停用就改回启用。
			groups = append(groups, quotaAccountGroup{account: account, disabled: true})
		}
		// 整份复制再覆盖账号与窗口名，避免 ProviderQuotaWindow 新增字段时被漏掉。
		cp := w
		cp.Label = name
		cp.Account = account
		groups[i].windows = append(groups[i].windows, cp)
		if w.Active {
			groups[i].active = true
		}
		if !w.Disabled {
			groups[i].disabled = false
		}
	}
	return groups
}

// quotaSoleAccount 返回唯一未停用账户组的账号：只有一个账号时不存在「在用哪个」的猜测，
// 额度条与弹层都可以直接把它当作在用账号。账号名可能为空串（后端没给 Account、
// Label 里也没有邮箱的窗口组，如 workbuddy 的 Credits）；没有任何未停用组或有两组
// 以上时 ok 为 false，交给在用判定与最近应答线索。
func quotaSoleAccount(groups []quotaAccountGroup) (account string, ok bool) {
	for _, g := range groups {
		if g.disabled {
			continue
		}
		if ok {
			return "", false
		}
		account, ok = g.account, true
	}
	return account, ok
}

// observeQuotaAccounts 观察一次额度结果：与「上次看到」的快照比对，已用百分比有变化就刷新
// 该账户的额度变动时间（按 provider+账户记录）；同时记录后端的 Active 标记。
func (s *chatState) observeQuotaAccounts(provider string, windows []ProviderQuotaWindow) {
	if len(windows) == 0 {
		return
	}
	now := time.Now()
	used := make(map[string]map[string]float64)
	var activeAccount string
	for _, w := range windows {
		account, name := quotaWindowAccount(w)
		label := strings.TrimSpace(w.Label)
		if account == "" {
			account, name = label, label
		}
		if used[account] == nil {
			used[account] = make(map[string]float64)
		}
		used[account][name] = w.UsedPercent
		if w.Active && activeAccount == "" {
			activeAccount = account
		}
	}
	cv := &s.composerView
	if cv.quotaLastSeen == nil {
		cv.quotaLastSeen = make(map[string]quotaUsageSnapshot)
	}
	if cv.quotaChangedAt == nil {
		cv.quotaChangedAt = make(map[string]time.Time)
	}
	if cv.activeQuotaAccount == nil {
		cv.activeQuotaAccount = make(map[string]string)
	}
	for account, values := range used {
		key := provider + "\x00" + account
		prev, seen := cv.quotaLastSeen[key]
		if !seen || !maps.Equal(prev.used, values) {
			cv.quotaChangedAt[key] = now
		}
		cv.quotaLastSeen[key] = quotaUsageSnapshot{used: values}
	}
	if activeAccount != "" {
		cv.activeQuotaAccount[provider] = activeAccount
	}
}

// quotaInUseAccount 判定 provider 的在用账户：只有后端给出的唯一 Active 账户才算在用。
// 多个 Active 通常是旧后端只到 provider 粒度的标记，无法区分真正在用的那一张卡，视为不可信；
// Magpie 来源没有 Active 时返回空串，由展示层改用 quotaRecentAccount 标注「最近使用」或显示未知，
// 不按模型名、返回顺序或额度变动猜测。非 Magpie 来源（直连本机登录）保留原来的回退链：
// 观察到的 Active、额度最近变动时间；已停用（Disabled）的账户不参与判定。
func (s *chatState) quotaInUseAccount(provider string, windows []ProviderQuotaWindow) string {
	groups := groupQuotaWindowsByAccount(windows)
	var active []string
	for _, g := range groups {
		if g.account == "" || g.disabled || !g.active {
			continue
		}
		if !slices.Contains(active, g.account) {
			active = append(active, g.account)
		}
	}
	switch {
	case len(active) == 1:
		return active[0]
	case len(active) > 1:
		return ""
	}
	// Magpie 卡片只能证明网关里有这些账号，证明不了当前会话在用哪个。
	if s == nil || quotaWindowsFromMagpie(windows) {
		return ""
	}
	if active := s.composerView.activeQuotaAccount[provider]; active != "" {
		for _, g := range groups {
			if g.account == active && !g.disabled {
				return active
			}
		}
	}
	best := ""
	var bestAt time.Time
	for _, g := range groups {
		if g.account == "" || g.disabled {
			continue
		}
		at := s.composerView.quotaChangedAt[provider+"\x00"+g.account]
		if at.IsZero() {
			continue
		}
		if best == "" || at.After(bestAt) {
			best, bestAt = g.account, at
		}
	}
	return best
}

// quotaRecentAccount 返回 Magpie 记录的最近应答账户，作为「在用」未知时的展示回退：
// 优先 Last 为 true 的账户组（多组时取 LastServedAt 最新的一组），没有 Last 时取
// LastServedAt 最新的一组；完全没有应答时间线索时返回空串。已停用的账户不参与。
func quotaRecentAccount(windows []ProviderQuotaWindow) string {
	lastAccount, anyAccount := "", ""
	var lastAt, anyAt time.Time
	for _, g := range groupQuotaWindowsByAccount(windows) {
		if g.account == "" || g.disabled {
			continue
		}
		groupLast := false
		var groupAt time.Time
		for _, w := range g.windows {
			if w.Last {
				groupLast = true
			}
			if w.LastServedAt.After(groupAt) {
				groupAt = w.LastServedAt
			}
		}
		if groupLast && (lastAccount == "" || groupAt.After(lastAt)) {
			lastAccount, lastAt = g.account, groupAt
		}
		if !groupAt.IsZero() && (anyAccount == "" || groupAt.After(anyAt)) {
			anyAccount, anyAt = g.account, groupAt
		}
	}
	if lastAccount != "" {
		return lastAccount
	}
	return anyAccount
}

// quotaGroupPlan 返回账户组里第一个非空的套餐名。
func quotaGroupPlan(windows []ProviderQuotaWindow) string {
	for _, w := range windows {
		if plan := strings.TrimSpace(w.Plan); plan != "" {
			return plan
		}
	}
	return ""
}

// creditsAmountColor 返回余额金额文本颜色：余额不足（Depleted）时用错误色，否则主文本色。
func creditsAmountColor(credits ProviderCredits) style.Color {
	if credits.Depleted() {
		return ThemeDanger()
	}
	return ThemePrimaryText()
}

// renderComposerCreditsRow 渲染一行预付费余额：金额与设置页余额面板同格式（AmountText 优先，
// 缺失时用「金额 + 币种」），余额不足时金额标红并跟一个「余额不足」标记。
func renderComposerCreditsRow(key string, credits ProviderCredits) {
	amount := strings.TrimSpace(credits.AmountText)
	if amount == "" {
		amount = strings.TrimSpace(fmt.Sprintf("%.2f %s", credits.Total, credits.Currency))
	}
	depleted := credits.Depleted()
	ui.Row().Key(key).
		Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
		Children(func() {
			ui.Text(locale.T("cmpBalance")).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			ui.Box().Key(key + "-spacer").Style(ui.Style{Grow: 1})
			ui.Text(amount).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: creditsAmountColor(credits), MaxLines: 1})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if depleted {
				ui.Text(locale.T("cmpBalanceInsufficient")).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), MaxLines: 1})
			}
		})
}

// renderComposerCreditsErrRow 在原本显示余额的位置展示一行错误色简短提示。
func renderComposerCreditsErrRow(key, errText string) {
	ui.Row().Key(key).
		Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(errText).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

					0)}).
				Shrink(1)
		})
}

// formatTurnCostUSD 把单轮费用格式化成面板里的一行文本，金额保留 4 位小数；
// 金额不大于 0（provider 未上报）时返回空串，面板不显示费用行。
func formatTurnCostUSD(cost float64) string {
	if cost <= 0 {
		return ""
	}
	return locale.T("cmpUsageTurnCost", "cost", fmt.Sprintf("%.4f", cost))
}

// cacheHitRateText 计算缓存命中率文本（四舍五入到整数百分比，夹在 0–100 之间）；
// input 或 cached 不大于 0 时返回空串。
func cacheHitRateText(input, cached int64) string {
	if input <= 0 || cached <= 0 {
		return ""
	}
	pct := int(math.Round(float64(cached) * 100 / float64(input)))
	if pct < 0 {
		pct = 0
	} else if pct > 100 {
		pct = 100
	}
	return locale.T("cmpUsageCacheHitPct", "pct", pct)
}

// latestTurnCostLocked 计算最新一轮的费用（美元）；调用方需持有 s.mu。
// 累计语义（claude、ACP、agy）上报的是会话累计花费，取最新轮 CostUSD 减去更早轮次里最近一个
// CostUSD > 0 的值；差值为负（CLI 进程重开、累计从 0 重新开始）时直接取最新轮值。
func latestTurnCostLocked(u ThreadUsage, cumulative bool) float64 {
	latestIdx := -1
	var latestCost float64
	for idx, turn := range u.Turns {
		if idx > latestIdx {
			latestIdx = idx
			latestCost = turn.CostUSD
		}
	}
	if latestIdx < 0 || latestCost <= 0 {
		return 0
	}
	if !cumulative {
		return latestCost
	}
	prevIdx := -1
	var prevCost float64
	for idx, turn := range u.Turns {
		if idx < latestIdx && idx > prevIdx && turn.CostUSD > 0 {
			prevIdx = idx
			prevCost = turn.CostUSD
		}
	}
	if prevIdx < 0 {
		return latestCost
	}
	delta := latestCost - prevCost
	if delta < 0 {
		return latestCost
	}
	return delta
}

const usagePopoverWidth float32 = 360

// renderUsagePanel 渲染上下文用量浮窗内容（卡片外观由 PopoverBase 的外层面板提供）。
func renderUsagePanel(s *chatState, th *Thread) {
	if s != nil && s.composerView.usageOpen {
		markComposerCreditsPopoverOpen(s, true, false)
	}
	threadProvider := ""
	if th != nil {
		threadProvider = th.Provider
	}
	popoverCardShadow(ui.Column().Key("composer-usage-panel").
		Label(locale.T("cmpUsagePanelLabel")).
		Style(ui.Style{Width: style.Px(clampPopoverWidth(usagePopoverWidth)), Padding: style.Pad(
			Space4, Space5, Space4, Space5), Gap: Space4, Radius: RadiusMD, Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
		Children(func() {
			// 1. 上下文窗口区域
			used, limit, ok := currentThreadContextTokens(s, th)
			hasContextData := ok && limit > 0
			s.mu.Lock()
			total := s.threadUsage.Total
			costUSD := latestTurnCostLocked(s.threadUsage, sessionCostIsCumulative(s.providers, threadProvider))
			canForward := th != nil && th.ID != "" && len(s.messages) > 0 && (s.selectedThreadID == "" || s.selectedThreadID == th.ID)
			forwarding := th != nil && s.forwardInflight[th.ID]
			s.mu.Unlock()
			if th != nil && stewardSelected(s, th.ID) {
				canForward = false
			}

			ui.Column().Key("composer-usage-context-section").
				Style(ui.Style{Width: style.Fill, Gap: Space3}).
				Children(func() {
					// 标题行与数字
					ui.Row().Key("composer-usage-context-header").
						Style(ui.Style{Width: style.Fill, Align: style.Center}).
						Children(func() {
							ui.Text(locale.T("cmpUsageContextWindow")).
								Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})

							ui.Box().Key("composer-usage-context-spacer").Style(ui.Style{Grow: 1})

							// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							if hasContextData {
								pct := int(math.Round(contextUsagePercent(used, limit)))
								txt := fmt.Sprintf("%s / %s (%d%%)", formatTokenCount(used), formatTokenCount(limit), pct)
								ui.Text(txt).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
							}
						})

					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if hasContextData {
						fraction := contextUsageFraction(used, limit)
						clamped := math.Max(0, math.Min(1.0, fraction))
						ratio := float32(clamped)
						barColor := ThemeAccent()
						if fraction > 0.85 {
							barColor = ThemeWarning()
						}
						if fraction > 0.95 {
							barColor = ThemeDanger()
						}

						ui.Row().Key("composer-usage-context-bar").
							Style(ui.Style{Width: style.Fill, Height: style.Px(
								Space2), Radius: RadiusPill, Background: ThemeOverlay(0.1), Overflow: style.Clip}).
							Children(func() {
								if ratio > 0 {
									ui.Box().Key("composer-usage-context-bar-fill").
										Style(ui.Style{Height: style.Fill, Width: style.Px(
											0), Grow: ratio, Radius: RadiusPill, Background: barColor})
								}
								if ratio < 1 {
									ui.Box().Key("composer-usage-context-bar-empty").
										Style(ui.Style{Width: style.Px(0), Grow: 1 - ratio})
								}
							})
					} else {
						ui.Text(locale.T("cmpUsageNoContextData")).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if total.Input > 0 || total.Output > 0 || total.Cached > 0 {
						ui.Text(locale.T("cmpUsageTokensSummary",
							"in", formatTokenCount(total.Input),
							"out", formatTokenCount(total.Output),
							"cached", formatTokenCount(total.Cached),
							"rate", cacheHitRateText(total.Input, total.Cached))).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if costLine := formatTurnCostUSD(costUSD); costLine != "" {
						ui.Text(costLine).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if canForward {
						ui.Row().Key("composer-usage-forward-divider").
							Style(ui.Style{Width: style.Fill, Height: style.Px(
								Hairline), Background: ThemeDivider()})

						btnLabel := locale.T("cmpChatForwardToNew")
						if forwarding {
							btnLabel = locale.T("cmpUsageForwarding")
						}
						fwdBtn := ui.ButtonBase().Key("composer-usage-forward-btn").
							Label(btnLabel).
							Disabled(forwarding).
							Style(ui.Style{Width: style.Fill, Height: style.Px(
								ControlMD), Padding: style.Pad(

								0, Space2), Radius: RadiusSM, Cursor: style.CursorPointer}).
							OnClick(func() {
								s.composerView.usageOpen = false
								s.forwardThread(th.ProjectID, th.ID)
							})
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if !forwarding && fwdBtn.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							fwdBtn.Background(ThemeHover())
						}
						if forwarding {
							// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							fwdBtn.Opacity(0.55)
						}
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(fwdBtn, "button-press-scale", !forwarding && fwdBtn.Pressed())
						// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
						fwdBtn.Scale(scale, scale)
						fwdBtn.Children(func() {
							ui.Row().Key("composer-usage-forward-row").
								Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
								Children(func() {
									ui.Icon(IconForward()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
									ui.Text(btnLabel).
										Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
									ui.Spacer()
									ui.Text(shortcutKeysDisplay("forward-thread", "⇧⌘D")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
								})
						})
					}
				})

			// 预付费余额：仅当 provider 支持余额接口时出现（如 DeepSeek、Z.ai）。
			s.loadComposerCreditsForProvider(threadProvider, false)
			credits, hasCredits := getChatCreditsForProvider(s, threadProvider)
			creditsErr := getChatCreditsErrForProvider(s, threadProvider)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if creditsErr != "" || hasCredits {
				ui.Row().Key("composer-usage-credits-divider").
					Style(ui.Style{Width: style.Fill, Height: style.Px(
						Hairline), Background: ThemeDivider()})
				if creditsErr != "" {
					renderComposerCreditsErrRow("composer-usage-credits-err", creditsErr)
				} else {
					renderComposerCreditsRow("composer-usage-credits", credits)
				}
			}
		}))
}

// magpieQuotaProviderName 返回 Magpie 供应商展示名：
// claude→Claude、codex→Codex、cline→Cline、zai→Z.ai、droid→Droid、gemini→Gemini，
// workbuddy→WorkBuddy，commandcode 与以 commandcode- 开头的 id→Command Code，
// 其余非空 provider 首字母大写。
func magpieQuotaProviderName(provider string) string {
	lower := strings.ToLower(strings.TrimSpace(provider))
	switch {
	case lower == "claude":
		return "Claude"
	case lower == "codex":
		return "Codex"
	case lower == "cline":
		return "Cline"
	case lower == "zai":
		return "Z.ai"
	case lower == "droid":
		return "Droid"
	case lower == "gemini":
		return "Gemini"
	case lower == "workbuddy":
		return "WorkBuddy"
	case lower == "commandcode" || strings.HasPrefix(lower, "commandcode-"):
		return "Command Code"
	default:
		p := strings.TrimSpace(provider)
		if p == "" {
			return ""
		}
		runes := []rune(p)
		runes[0] = unicode.ToUpper(runes[0])
		return string(runes)
	}
}

// quotaAccountDisplayName 去掉账号开头的 provider + " · " 前缀（大小写不敏感），
// 去掉后为空时返回原值。
func quotaAccountDisplayName(account, provider string) string {
	raw := strings.TrimSpace(account)
	p := strings.TrimSpace(provider)
	if p != "" {
		prefix := p + " · "
		if len(raw) >= len(prefix) && strings.EqualFold(raw[:len(prefix)], prefix) {
			rest := strings.TrimSpace(raw[len(prefix):])
			if rest != "" {
				return rest
			}
			return account
		}
	}
	return account
}

// quotaProviderGroup 表示按供应商分组后的额度窗口列表。
type quotaProviderGroup struct {
	provider string
	windows  []ProviderQuotaWindow
}

// groupQuotaWindowsByProvider 按供应商对额度窗口分组：保持 Provider 首次出现的顺序及组内窗口原顺序。
// 只有当 windows 中至少一个窗口 Source == "magpie" 且 Provider 非空时才按供应商分组；
// 否则返回 nil（调用方走单供应商/直连默认逻辑）。
func groupQuotaWindowsByProvider(windows []ProviderQuotaWindow) []quotaProviderGroup {
	hasMagpie := false
	for _, w := range windows {
		if w.Source == "magpie" && strings.TrimSpace(w.Provider) != "" {
			hasMagpie = true
			break
		}
	}
	if !hasMagpie {
		return nil
	}

	var groups []quotaProviderGroup
	index := make(map[string]int)
	for _, w := range windows {
		p := w.Provider
		i, ok := index[p]
		if !ok {
			i = len(groups)
			index[p] = i
			groups = append(groups, quotaProviderGroup{provider: p})
		}
		groups[i].windows = append(groups[i].windows, w)
	}
	return groups
}

// composerQuotaGroupModels 将浮窗额度转换为托盘共用的展示模型。
func composerQuotaGroupModels(provider, title string, windows []ProviderQuotaWindow, activeAccount, recentAccount string, now time.Time) []trayQuotaGroupModel {
	sole, soleKnown := quotaSoleAccount(groupQuotaWindowsByAccount(windows))
	if soleKnown {
		activeAccount, recentAccount = sole, ""
	}
	if activeAccount == recentAccount {
		recentAccount = ""
	}
	providerGroups := groupQuotaWindowsByProvider(windows)
	var groups []TrayQuotaGroup
	if len(providerGroups) == 0 {
		groups = append(groups, TrayQuotaGroup{Provider: provider, Title: title, Windows: windows})
	} else {
		for _, group := range providerGroups {
			groups = append(groups, TrayQuotaGroup{Provider: "magpie:" + group.provider, Title: magpieQuotaProviderName(group.provider), Windows: group.windows})
		}
	}
	models := buildTrayQuotaModel(groups, time.Time{}, now, false).Groups
	windowsByProvider := make(map[string][]ProviderQuotaWindow, len(groups))
	for _, group := range groups {
		windowsByProvider[group.Provider] = group.Windows
	}
	for i := range models {
		for j := range models[i].Accounts {
			account := &models[i].Accounts[j]
			account.DisplayName = strings.TrimSuffix(account.DisplayName, " · 最近使用")
			account.DisplayName = strings.TrimSuffix(account.DisplayName, locale.T("cmpUsageRecentlyUsedSuffix"))
			account.DisplayName = quotaAccountDisplayName(account.DisplayName, strings.TrimPrefix(models[i].Provider, "magpie:"))
			for _, window := range windowsByProvider[models[i].Provider] {
				if window.Account == account.Account && window.Provider != "" {
					account.DisplayName = quotaAccountDisplayName(account.DisplayName, window.Provider)
				}
			}
			if len(providerGroups) == 0 && strings.Contains(strings.ToLower(provider), "magpie") {
				if prefix, _, ok := strings.Cut(account.Account, " · "); ok {
					account.DisplayName = quotaAccountDisplayName(account.DisplayName, prefix)
				}
			}
			account.IsActive = account.Account == activeAccount && (activeAccount != "" || soleKnown)
			account.IsRecent = recentAccount != "" && account.Account == recentAccount
			if account.IsRecent {
				account.DisplayName += locale.T("cmpUsageRecentlyUsedSuffix")
			}
		}
		slices.SortStableFunc(models[i].Accounts, func(a, b trayQuotaAccountModel) int {
			rank := func(account trayQuotaAccountModel) int {
				if account.IsActive {
					return 0
				}
				if account.IsRecent {
					return 1
				}
				return 2
			}
			return rank(a) - rank(b)
		})
	}
	slices.SortStableFunc(models, func(a, b trayQuotaGroupModel) int {
		rank := func(group trayQuotaGroupModel) int {
			result := 2
			for _, account := range group.Accounts {
				if account.IsActive {
					return 0
				}
				if account.IsRecent {
					result = 1
				}
			}
			return result
		}
		return rank(a) - rank(b)
	})
	return models
}

const (
	quotaPopoverWidth  float32 = 456
	quotaPopoverMargin float32 = 8
)

// clampPopoverWidth 把浮层理想宽度限制在「窗口宽 - 2*边距」之内，避免窄窗口溢出。
func clampPopoverWidth(ideal float32) float32 {
	c := ui.Current()
	if c == nil {
		return ideal
	}
	winW, _ := c.Size()
	if winW <= 0 {
		return ideal
	}
	return min(ideal, max(0, winW-2*quotaPopoverMargin))
}

// quotaStripGroup 是额度条里的一组读数：一个供应商对应一组。
type quotaStripGroup struct {
	provider  string
	threadID  string
	model     string
	accountID string
}

func quotaGroupKey(provider, threadID, model, selectedThreadID string) string {
	if threadID == "" && model != "" {
		return provider + "#" + model
	}
	if threadID != "" && threadID != selectedThreadID {
		return provider + "@" + threadID
	}
	return provider
}

func quotaGroupWindows(s *chatState, g quotaStripGroup) []ProviderQuotaWindow {
	if (g.threadID == "" && g.model == "") || (g.threadID != "" && g.threadID == s.selectedThreadID) {
		return getChatQuotaWindowsForProvider(s, g.provider)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := quotaGroupKey(chatQuotaCacheKey(s, g.provider), g.threadID, g.model, s.selectedThreadID)
	return append([]ProviderQuotaWindow(nil), s.quotaWindowsByProvider[key]...)
}

// quotaStripSwarmOn 根据后端 Swarm 面板状态判断子代理是否开启。
func quotaStripSwarmOn(s *chatState, th *Thread) bool {
	if th.ID == "" {
		return false
	}
	panel := getSwarmPanelState(s)
	if panel == nil {
		return false
	}
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	return panel.state.Enabled
}

// quotaStripProviders 返回额度条要展示的组：当前会话排第一；子代理开启且会话的
// Swarm bee 子会话用了其他供应商时，也各列一组（子代理关闭则只展示主代理额度）。
// 嵌入状态（浮动面板里的子代理输入框）只展示该子代理会话自己的供应商。
// 同一供应商下不同订阅账户的去重留给渲染阶段。
func quotaStripProviders(s *chatState, th *Thread) []quotaStripGroup {
	if s == nil || th == nil {
		return nil
	}
	groups := []quotaStripGroup{{provider: threadQuotaProvider(th), accountID: strings.TrimSpace(th.Account)}}
	if !s.embeddedBee && !quotaStripSwarmOn(s, th) {
		return groups
	}

	// Swarm bee 的供应商：Lead 会话摘要里显式配置的 BeesProvider，或 Swarm 面板里
	// 挂在该 Lead 下的 bee 所用的供应商。额度按 threadQuotaProvider 算 key，
	// 所以 pi bee 也要分成到它自己的 magpie 端点。
	if s.embeddedBee {
		if hp := threadQuotaProvider(&Thread{Provider: th.BeesProvider, Model: th.BeesModel}); hp != "" {
			groups = append(groups, quotaStripGroup{provider: hp})
		}
		return groups
	}
	beesAccount := strings.TrimSpace(th.BeesAccount)
	var beeGroups []quotaStripGroup
	if panel := getSwarmPanelState(s); panel != nil {
		swarmPanelMu.Lock()
		for _, h := range panel.state.Bees {
			provider := threadQuotaProvider(&Thread{Provider: h.Provider, Model: h.Model})
			if provider != "" {
				beeGroups = append(beeGroups, quotaStripGroup{provider: provider, threadID: h.ThreadID, accountID: beesAccount})
			}
		}
		swarmPanelMu.Unlock()
	}
	if hp := threadQuotaProvider(&Thread{Provider: th.BeesProvider, Model: th.BeesModel}); hp != "" {
		hasSession := false
		for _, g := range beeGroups {
			if g.provider == hp && g.threadID != "" {
				hasSession = true
				break
			}
		}
		if !hasSession {
			groups = append(groups, quotaStripGroup{provider: hp, model: th.BeesModel, accountID: beesAccount})
		}
	}
	groups = append(groups, beeGroups...)
	return groups
}

// quotaStripAccount 选额度条某个组要展示的订阅账户：若组已显式指定 accountID
// 且窗口里有对应 AccountID，直接返回该窗口的账户分组键；否则只有一个未停用账户组时直接用它
// （账号名可能为空串，如没有账号名的 Credits 窗口）；再其次优先本会话确认在用的账户，
// 没有时用 Magpie 记录的最近应答账户并返回 recent=true，让调用方标注「最近使用」；
// 两者都没有时返回空串，不再从模型名或返回顺序推断账户。
func quotaStripAccount(s *chatState, provider, accountID string, windows []ProviderQuotaWindow) (account string, recent bool) {
	if accountID = strings.TrimSpace(accountID); accountID != "" {
		for _, w := range windows {
			if strings.TrimSpace(w.AccountID) == accountID {
				account, _ := quotaWindowAccount(w)
				return account, false
			}
		}
	}
	// 只有一个账号时不存在猜测，单账号 provider 与没有账号名的分组都直接展示它的读数。
	if account, ok := quotaSoleAccount(groupQuotaWindowsByAccount(windows)); ok {
		return account, false
	}
	if s != nil {
		if account := s.quotaInUseAccount(provider, windows); account != "" {
			return account, false
		}
	}
	if account := quotaRecentAccount(windows); account != "" {
		return account, true
	}
	return "", false
}

// quotaStripPlan 是额度条里一组已确定订阅账户与元素 key 的渲染计划。
type quotaStripPlan struct {
	group   quotaStripGroup
	windows []ProviderQuotaWindow
	// account 是这组用的订阅账户（可能为空，表示本会话账号未知）。
	account string
	// recent 为 true 表示 account 只是 Magpie 记录的最近应答账号，不是本会话确认在用。
	recent bool
	// key 是这组元素 key 的后缀：默认就是 provider，同一 provider 有多组时带上账户避免冲突。
	key string
}

// quotaAccountWindows 取某个账户下的窗口，包括账号为空串的无名窗口组（如 Credits）；
// 空串只有在整份数据仅有一个未停用组、且这组没有账号名时才代表当前在用的那份额度。
// 账户不在列表里时返回 nil，不再借用第一组窗口冒充这个账号。
func quotaAccountWindows(account string, windows []ProviderQuotaWindow) []ProviderQuotaWindow {
	groups := groupQuotaWindowsByAccount(windows)
	if account == "" {
		if sole, ok := quotaSoleAccount(groups); !ok || sole != "" {
			return nil
		}
	}
	for _, g := range groups {
		if g.account == account {
			return g.windows
		}
	}
	return nil
}

// quotaStripPlans 把额度条的分组整理成渲染计划：没有额度数据的组跳过，按 provider+选中账户去重，
// 同一 provider 有多组（lead 与 bee 用不同订阅）时给元素 key 带上账户。
func quotaStripPlans(s *chatState, groups []quotaStripGroup) []quotaStripPlan {
	seen := make(map[string]bool, len(groups))
	counts := make(map[string]int, len(groups))
	plans := make([]quotaStripPlan, 0, len(groups))
	for _, g := range groups {
		windows := quotaGroupWindows(s, g)
		if len(windows) == 0 {
			continue
		}
		account, recent := quotaStripAccount(s, g.provider, g.accountID, windows)
		dedupe := g.provider + "\x00" + account
		if seen[dedupe] {
			continue
		}
		seen[dedupe] = true
		counts[g.provider]++
		plans = append(plans, quotaStripPlan{
			group:   g,
			windows: quotaAccountWindows(account, windows),
			account: account,
			recent:  recent,
		})
	}
	for i := range plans {
		key := plans[i].group.provider
		if counts[key] > 1 && plans[i].account != "" {
			// 同一 provider 的账户可能带「 · 标识」（多个账号），空格不进元素 key。
			key += "-" + strings.ReplaceAll(plans[i].account, " ", "-")
		}
		plans[i].key = key
	}
	return plans
}

// renderComposerQuotaStrip 渲染 Composer 左下角的供应商额度条：每个供应商一组、各自可点击，
// 点击在某组下方锚定打开只含该 provider 的额度弹层。每组只显示一个账户的 5h/周窗口：
// 有唯一在用账户时显示它，否则显示 Magpie 记录的最近应答账户（悬停注明最近使用）；
// 两者都没有时这组显示「额度未知」，不借用其他账户的数字。
// 嵌入状态（浮动面板里的子代理输入框）同样渲染，用的是该子代理会话的供应商。
func renderComposerQuotaStrip(s *chatState, th *Thread, tiers ...composerChinSize) {
	syncComposerCreditsPopoverState(s)
	tier := composerChinFull
	if len(tiers) > 0 {
		tier = tiers[0]
	}
	if s == nil || th == nil || strings.TrimSpace(th.Provider) == "" {
		return
	}

	groups := quotaStripProviders(s, th)
	for _, g := range groups {
		s.loadComposerQuotaForProvider(g.provider, g.threadID, g.model, false)
	}

	anyWindows := false
	for _, g := range groups {
		if windows := quotaGroupWindows(s, g); len(windows) > 0 {
			anyWindows = true
			s.observeQuotaAccounts(g.provider, windows)
		}
	}
	// 只有全部组都没有额度数据时，才由主 provider 的状态决定整体显示加载中或不可用；
	// 任一组已有数据时按组渲染，仍在加载或无数据的附加组直接跳过。
	loading, quotaErr := composerQuotaStatus(s, threadQuotaProvider(th))
	stripStatus := chatUsageStatus(s, threadQuotaProvider(th), usagePanelNow())
	if stripStatus.State == usageStateOK && quotaErr != "" {
		// 加载中与状态读取之间可能刚好翻转，这里按错误文本兑一个可用状态，避免短标签为空。
		stripStatus = usageStatusFor(quotaErr, nil, time.Time{}, usagePanelNow())
	}
	if !anyWindows && quotaErr == "" && !loading {
		return
	}

	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	viewport := ui.Row().Key("composer-quota-chip").
		Label(locale.T("cmpUsageProviderQuotaLabel")).
		Style(ui.Style{Align: style.Center})

	viewport.Children(func() {
		// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
		ui.Row().Key("composer-quota-chip-content").
			Style(ui.Style{Align: style.Center}).
			Children(func() {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case !anyWindows && quotaErr != "":
					// 没有任何一组数据时才落在整体状态上：图标 + 状态短标签，不可点击。
					ui.Row().Key("composer-quota-status").
						Style(ui.Style{Gap: Space2, Align: style.Center}).
						Children(func() {
							ui.Icon(IconOctagonAlert()).
								Style(ui.Style{Width: style.Px(usageStripSmallSize), Height: style.Px(usageStripSmallSize), TextColor: usageStatusColor(stripStatus)})
							ui.Text(usageStatusStripLabel(stripStatus)).
								Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: usageStatusColor(stripStatus)})
						})
				case !anyWindows && loading:
					ui.Row().Key("composer-quota-status").
						Style(ui.Style{Gap: Space2, Align: style.Center}).
						Children(func() {
							if tier >= composerChinIcons {
								renderComposerQuotaRing("loading", locale.T("cmpUsageLabel"), &quotaRingWindow{}, nil)
								return
							}
							renderRunningGlyph("quota-loading", usageStripSmallSize, ThemeSecondaryText())
							ui.Text(locale.T("commonLoading")).
								Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText()})
						})
				default:
					// 最窄档只保留使用率最高的供应商组。
					plans := quotaStripPlans(s, groups)
					if tier == composerChinNarrow && len(plans) > 1 {
						best, maxUsed := -1, -1.0
						for i, plan := range plans {
							for _, w := range plan.windows {
								if !quotaWindowIsAuxiliary(w) && w.UsedPercent > maxUsed {
									if plan.group.provider == "agy" {
										if _, ok := agyQuotaStripWindowKey(w.Label); !ok {
											continue
										}
									}
									best, maxUsed = i, w.UsedPercent
								}
							}
						}
						if best >= 0 {
							plans = plans[best : best+1]
						} else {
							plans = plans[:1]
						}
					}
					rendered := false
					for _, plan := range plans {
						if !renderComposerQuotaProviderGroup(s, th, plan, rendered, tier, len(plans) > 1) {
							continue
						}
						rendered = true
					}
					if !rendered {
						// 有窗口但都无法映射成短标签时，不能再显示「加载中…」。
						ui.Text(locale.T("cmpUsageNoData")).
							Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText()})
					}
				}
			})
	})
}

// quotaStripGroupTooltip 拼接额度条一个分组的悬停提示。一组只展示一个账号的额度：
// 注明是哪个账号，避免看成本机或其他账号；只有最近应答线索时明确说明它不是本会话确认的
// 在用账号。无名分组（如 workbuddy 的 Credits）读数照常展示，只有窗口也为空时才提示账号未知。
func quotaStripGroupTooltip(name string, plan quotaStripPlan) string {
	tooltip := locale.T("cmpUsageGroupTitle", "name", name)
	switch {
	case plan.account != "" && plan.recent:
		tooltip = locale.T("cmpUsageGroupRecentTip", "name", name, "account", plan.account)
	case plan.account != "":
		tooltip = locale.T("cmpUsageGroupAccountTip", "name", name, "account", plan.account)
	case len(plan.windows) == 0:
		tooltip = locale.T("cmpUsageGroupUnknownTip", "name", name)
	}
	return tooltip
}

// agyQuotaWindowsHaveMultipleAccounts 判断额度窗口里是否存在至少 2 个未停用且 AccountID 非空的不同账号。
func agyQuotaWindowsHaveMultipleAccounts(windows []ProviderQuotaWindow) bool {
	seen := make(map[string]struct{}, 4)
	for _, w := range windows {
		id := strings.TrimSpace(w.AccountID)
		if w.Disabled || id == "" {
			continue
		}
		seen[id] = struct{}{}
		if len(seen) >= 2 {
			return true
		}
	}
	return false
}

// agyAccountSelectable 判断当前会话与额度窗口是否满足 agy 账号选择条件：
// 仅当当前线程 Provider == "agy"、点击的是 agy 组，且存在至少 2 个未停用且 AccountID 非空的不同账号时为真。
func agyAccountSelectable(th *Thread, provider string, windows []ProviderQuotaWindow) bool {
	if th == nil || th.Provider != "agy" || provider != "agy" {
		return false
	}
	return agyQuotaWindowsHaveMultipleAccounts(windows)
}

// agyAccountLocked 判断 agy 账号选择器是否锁定：
// 运行中始终锁定；无消息时解锁；已有消息时默认锁定，
// 例外是线程显式指定的账号已不可用（不在窗口里、已停用、或任一窗口 UsedPercent >= 100）时解锁。
func agyAccountLocked(th *Thread, hasMessages, isRunning bool, windows []ProviderQuotaWindow) bool {
	if isRunning {
		return true
	}
	if !hasMessages {
		return false
	}
	if th == nil {
		return true
	}
	accountID := strings.TrimSpace(th.Account)
	if accountID == "" {
		return true
	}
	// shortcut: 冷却状态不在窗口里、暂不参与解锁判断。
	found := false
	enabled := false
	for _, w := range windows {
		if strings.TrimSpace(w.AccountID) != accountID {
			continue
		}
		found = true
		if !w.Disabled {
			enabled = true
		}
		if w.UsedPercent >= 100 {
			return false
		}
	}
	return found && enabled
}

// composerAgyAccountLockInputs 读取用于账号锁定判定的消息非空与运行状态。
func composerAgyAccountLockInputs(s *chatState, th *Thread) (hasMessages, isRunning bool) {
	if th != nil && (th.IsRunning || th.SwarmBusy) {
		isRunning = true
	}
	if s == nil {
		return false, isRunning
	}
	s.mu.Lock()
	hasMessages = len(s.messages) > 0 || s.embeddedBee
	if th != nil && !isRunning {
		for _, t := range s.threads {
			if t.ID == th.ID {
				if t.IsRunning || t.SwarmBusy {
					isRunning = true
				}
				break
			}
		}
	}
	s.mu.Unlock()
	return hasMessages, isRunning
}

// agyAccountDisplayNameForID 从额度窗口中查出指定 AccountID 对应的显示名（经 quotaAccountDisplayName 处理）。
func agyAccountDisplayNameForID(provider, accountID string, windows []ProviderQuotaWindow) string {
	accountID = strings.TrimSpace(accountID)
	if accountID == "" {
		return ""
	}
	for _, w := range windows {
		if strings.TrimSpace(w.AccountID) != accountID {
			continue
		}
		name := strings.TrimSpace(w.Account)
		if name == "" {
			name, _ = quotaWindowAccount(w)
		}
		return quotaAccountDisplayName(name, provider)
	}
	return ""
}

type agyAccountOption struct {
	accountID    string
	displayName  string
	trailing     string
	disabled     bool
	fiveHourFull bool
}

// agyAccountOptions 从额度窗口提取可选的 agy 账号列表（保持窗口出现顺序）。
func agyAccountOptions(provider string, windows []ProviderQuotaWindow) []agyAccountOption {
	var opts []agyAccountOption
	index := make(map[string]int, 4)
	has5h := make(map[string]bool, 4)
	for _, w := range windows {
		id := strings.TrimSpace(w.AccountID)
		if id == "" {
			continue
		}
		i, ok := index[id]
		if !ok {
			name := strings.TrimSpace(w.Account)
			if name == "" {
				name, _ = quotaWindowAccount(w)
			}
			display := quotaAccountDisplayName(name, provider)
			if display == "" {
				display = id
			}
			i = len(opts)
			index[id] = i
			opts = append(opts, agyAccountOption{
				accountID:   id,
				displayName: display,
				disabled:    true,
			})
		}
		if !w.Disabled {
			opts[i].disabled = false
		}
		if !has5h[id] {
			if key, ok := agyQuotaStripWindowKey(w.Label); ok && key == "5h" {
				has5h[id] = true
				pct := int(math.Round(math.Max(0, math.Min(100, w.UsedPercent))))
				opts[i].trailing = fmt.Sprintf("%d%%", pct)
				opts[i].fiveHourFull = w.UsedPercent >= 100
			}
		}
	}
	return opts
}

// selectComposerAgyAccount 乐观更新当前会话的 agy 账号，收起额度弹层，并在后台下发 SetThreadAccount；
// 失败时回滚会话账号并弹提示，成功后强制重载该会话额度让额度条切到新账号。
func selectComposerAgyAccount(s *chatState, th *Thread, provider, targetThreadID, quotaThreadID, quotaModel, targetAccountID string) {
	if s == nil {
		return
	}
	s.composerView.quotaOpen = false
	s.composerView.quotaPopoverKey = ""

	prevAccount := ""
	if th != nil && (targetThreadID == "" || th.ID == targetThreadID) {
		prevAccount = th.Account
		th.Account = targetAccountID
	}
	if targetThreadID == "" {
		s.invalidate()
		return
	}

	s.mu.Lock()
	foundPrev := false
	for i := range s.threads {
		if s.threads[i].ID == targetThreadID {
			prevAccount = s.threads[i].Account
			foundPrev = true
			s.threads[i].Account = targetAccountID
			break
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == targetThreadID {
				if !foundPrev {
					prevAccount = list[i].Account
					foundPrev = true
				}
				list[i].Account = targetAccountID
				break
			}
		}
	}
	s.mu.Unlock()
	s.invalidate()

	if s.client == nil {
		return
	}
	go func() {
		if err := s.client.SetThreadAccount(targetThreadID, targetAccountID); err != nil {
			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == targetThreadID && s.threads[i].Account == targetAccountID {
					s.threads[i].Account = prevAccount
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == targetThreadID && list[i].Account == targetAccountID {
						list[i].Account = prevAccount
					}
				}
			}
			s.mu.Unlock()
			s.setToast(locale.T("cmpUsageSwitchAccountFailed", "err", err.Error()))
			s.invalidate()
			return
		}
		s.loadComposerQuotaForProvider(provider, quotaThreadID, quotaModel, true)
	}()
}

// selectComposerBeesAccount 乐观更新当前主会话的 BeesAccount，收起额度弹层，并在后台下发 SetThreadBeesAccount；
// 失败时回滚 BeesAccount 并弹提示。
func selectComposerBeesAccount(s *chatState, th *Thread, targetAccountID string) {
	if s == nil {
		return
	}
	s.composerView.quotaOpen = false
	s.composerView.quotaPopoverKey = ""

	leadID := ""
	if th != nil {
		leadID = th.ID
	}
	if leadID == "" {
		leadID = s.selectedThreadID
	}

	prevAccount := ""
	if th != nil {
		prevAccount = th.BeesAccount
		th.BeesAccount = targetAccountID
	}
	if leadID == "" {
		s.invalidate()
		return
	}

	s.mu.Lock()
	foundPrev := false
	for i := range s.threads {
		if s.threads[i].ID == leadID {
			prevAccount = s.threads[i].BeesAccount
			foundPrev = true
			s.threads[i].BeesAccount = targetAccountID
			break
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == leadID {
				if !foundPrev {
					prevAccount = list[i].BeesAccount
					foundPrev = true
				}
				list[i].BeesAccount = targetAccountID
				break
			}
		}
	}
	s.mu.Unlock()
	s.invalidate()

	if s.client == nil {
		return
	}
	go func() {
		if err := s.client.SetThreadBeesAccount(leadID, targetAccountID); err != nil {
			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == leadID && s.threads[i].BeesAccount == targetAccountID {
					s.threads[i].BeesAccount = prevAccount
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == leadID && list[i].BeesAccount == targetAccountID {
						list[i].BeesAccount = prevAccount
					}
				}
			}
			s.mu.Unlock()
			s.setToast(locale.T("cmpUsageSwitchAccountFailed", "err", err.Error()))
			s.invalidate()
			return
		}
	}()
}

// renderComposerQuotaProviderGroup 渲染额度条里一个供应商的读数（点击组打开该 provider 的额度弹层），
// 以及组间的 secondary 色竖线（竖线属于组外，不可点击）。不是第一组时前置竖线。
// 组内顺序：供应商图标，然后每个窗口「短标签 + 迷你进度条 + 已用百分比」。
// 没有可展示的窗口时返回 false。
func renderComposerQuotaProviderGroup(s *chatState, th *Thread, plan quotaStripPlan, separated bool, tier composerChinSize, showProvider bool) bool {
	windows := plan.windows
	// 账户未知时 windows 为空（quotaAccountWindows 不再回退第一组），这组仍要渲染，
	// 只是把读数换成「额度未知」，不能整组消失。
	unknownAccount := len(windows) == 0
	provider := plan.group.provider
	keySuffix := plan.key

	type readout struct {
		label    string
		text     string
		used     float64
		minutes  int // 推断出的周期时长，未知为 0
		resetsAt time.Time
		scope    int // 0 = 账户/全模型窗口，1 = 按模型限定的窗口
		order    int
	}
	var candidates []readout
	appendReadout := func(label string, used float64, minutes, scope int, resetsAt time.Time) {
		candidates = append(candidates, readout{
			label:    label,
			used:     math.Max(0, math.Min(100, used)),
			minutes:  minutes,
			resetsAt: resetsAt,
			scope:    scope,
			order:    len(candidates),
		})
	}
	for _, w := range windows {
		// MCP tools、附加用量等辅助窗口不是订阅额度，不能混进主额度条。
		if quotaWindowIsAuxiliary(w) || w.Text {
			continue
		}
		if provider == "agy" {
			key, ok := agyQuotaStripWindowKey(w.Label)
			if !ok {
				continue
			}
			// agy 的窗口名只区分 Gemini 的 5h / 7d 两档，排序用的时长由短标签本身决定。
			minutes := 0
			switch key {
			case "5h":
				minutes = 5 * quotaHourMinutes
			case locale.T("cmpUsagePeriodWeek"), "周":
				minutes = quotaWeekMinutes
			}
			appendReadout(key, w.UsedPercent, minutes, 0, w.ResetsAt)
			continue
		}
		key, minutes, ok := quotaStripWindowKey(w)
		if !ok {
			continue
		}
		appendReadout(key, w.UsedPercent, minutes, quotaWindowScopeRank(w.Label), w.ResetsAt)
	}
	// 周期短的排前面；同一周期优先账户/全模型窗口，其次保持接口返回顺序。
	slices.SortStableFunc(candidates, func(a, b readout) int {
		if a.minutes != b.minutes {
			return a.minutes - b.minutes
		}
		if a.scope != b.scope {
			return a.scope - b.scope
		}
		return a.order - b.order
	})
	seen := make(map[string]bool, 2)
	var readouts []readout
	for _, r := range candidates {
		if seen[r.label] {
			continue
		}
		seen[r.label] = true
		readouts = append(readouts, r)
	}
	if len(readouts) == 0 && provider != "agy" {
		// 周期全都推断不出来时兜底显示前两条数据，避免拿到配额却显示「暂无额度数据」。
		// agy 只展示 Gemini 系列，这里不兜底，以免把 Claude/GPT 分组带进额度条。
		for i, w := range windows {
			if i >= 2 {
				break
			}
			if w.Text || w.Display != "" {
				if w.Display != "" {
					readouts = append(readouts, readout{text: w.Display, order: i})
				}
				continue
			}
			label := locale.T("cmpUsageLabel")
			if i > 0 {
				label = locale.T("cmpUsageLabelIndexed", "index", i+1)
			}
			readouts = append(readouts, readout{label: label, used: math.Max(0, math.Min(100, w.UsedPercent)), resetsAt: w.ResetsAt, order: i})
		}
	}
	if len(readouts) == 0 && !unknownAccount {
		return false
	}
	if tier == composerChinNarrow && len(readouts) > 1 {
		best := 0
		for i := 1; i < len(readouts); i++ {
			if readouts[i].used > readouts[best].used {
				best = i
			}
		}
		readouts = readouts[best : best+1]
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if separated {
		// 竖线两侧各留 Space2，与组内更紧的 Gap(0) 区分开分组边界。
		// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
		ui.Row().Key("composer-quota-separator-" + keySuffix).
			Style(ui.Style{Margin: style.Pad(0, Space2), Align: style.Center}).
			Children(func() {
				ui.Text("｜").
					Style(ui.Style{FontSize: uiFont(FontSizeProjectName), TextColor: ThemeTertiaryText(), MaxLines: 1})
			})
	}

	groupOpen := s.composerView.quotaOpen && s.composerView.quotaPopoverKey == keySuffix
	accountLabel := ""
	// 嵌入子代理浮窗很窄，不渲染账号名以免挤占或裁掉额度读数（账号仍可在悬停提示和弹层里看到）。
	if (s == nil || !s.embeddedBee) && th != nil && strings.TrimSpace(th.Account) != "" {
		allWindows := quotaGroupWindows(s, plan.group)
		if agyAccountSelectable(th, provider, allWindows) {
			accountLabel = agyAccountDisplayNameForID(provider, th.Account, allWindows)
		}
	}
	groupTooltip := quotaStripGroupTooltip(s.providerDisplayName(provider), plan)
	outer, inner := quotaRingWindows(provider, windows)
	if tier >= composerChinIcons && outer != nil {
		parts := []string{fmt.Sprintf("%s %d%%", outer.label, int(math.Round(outer.used)))}
		if inner != nil {
			parts = append(parts, fmt.Sprintf("%s %d%%", inner.label, int(math.Round(inner.used))))
		}
		groupTooltip = strings.Join(parts, " · ")
	}
	group := ui.ButtonBase().Key("composer-quota-provider-" + keySuffix).
		Label(locale.T("cmpUsageItemLabel", "name", s.providerDisplayName(provider))).
		Tooltip(groupTooltip).
		// 纵向与横向都取半格间距：额度条在输入框上方的行高里只占一行，保持紧凑。
		Style(ui.Style{Padding: style.Pad(Space0, Space0, Space0, Space0), Radius: RadiusXS, Background: style.Transparent}).
		OnClick(func() {
			if s.composerView.quotaOpen && s.composerView.quotaPopoverKey == keySuffix {
				s.composerView.quotaOpen = false
				s.composerView.quotaPopoverKey = ""
				return
			}
			s.composerView.quotaOpen = true
			s.composerView.quotaPopoverKey = keySuffix
			s.clearComposerCreditsErr(provider)
			if provider == "agy" {
				s.refreshComposerAgyQuotaOnOpen(provider, plan.group.threadID, plan.group.model)
			} else {
				s.loadComposerQuotaForProvider(provider, plan.group.threadID, plan.group.model, false)
			}
		})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if groupOpen || group.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		group.Background(ThemeHover())
	}

	group.Children(func() {
		ui.Row().Key("composer-quota-provider-content-" + keySuffix).
			Style(ui.Style{Gap: Space2, Align: style.Center}).
			Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if showProvider {
					ui.Box().Key("composer-quota-provider-icon-" + keySuffix).
						Label(s.providerDisplayName(provider)).
						Children(func() { renderProviderIconColor(provider, IconSM, ThemeSecondaryText()) })
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if tier < composerChinIcons && accountLabel != "" {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(accountLabel).
						Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

							0), MaxWidth: 120}).Shrink(1)

				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if unknownAccount {
					ui.Text(locale.T("cmpUsageUnknown")).
						Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText(), MaxLines: 1})
					return
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if tier >= composerChinIcons && outer != nil {
					renderComposerQuotaRing(keySuffix, groupTooltip, outer, inner)
					if tier == composerChinIcons {
						used := outer.used
						if inner != nil && inner.used > used {
							used = inner.used
						}
						ui.Row().Key("composer-quota-ring-percent-" + keySuffix).Label(fmt.Sprintf("%d%%", int(math.Round(used)))).Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText()}).Children(func() {
							rollingNumber("composer-quota-ring-number-"+keySuffix, int(math.Round(used)))
							ui.Text("%")
						})
					}
					return
				}
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, r := range readouts {
					if r.text != "" {
						ui.Text(r.text).
							Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText(), MaxLines: 1})
						continue
					}
					// 每个窗口自己一组：短标签、迷你进度条、已用百分比，窗口之间靠外层 Gap 留白。
					ui.Row().Key(fmt.Sprintf("composer-quota-provider-window-%s-%s", keySuffix, r.label)).
						Style(ui.Style{Gap: Space0, Align: style.Center}).
						Children(func() {
							if tier != composerChinNarrow {
								ui.Text(r.label).
									Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText(), MaxLines: 1})
								if tier < composerChinIcons {
									renderComposerQuotaMiniGauge(keySuffix+"-"+r.label, r.used, r.resetsAt, r.minutes)
								}
							}
							ui.Row().Key("composer-quota-percent-" + keySuffix + "-" + r.label).Label(fmt.Sprintf("%d%%", int(math.Round(r.used)))).Style(ui.Style{FontSize: uiFont(FontSizeProjectName), FontWeight: 500, TextColor: ThemeSecondaryText()}).Children(func() {
								rollingNumber("composer-quota-number-"+keySuffix+"-"+r.label, int(math.Round(r.used)))
								ui.Text("%")
							})
						})
				}
			})
	})

	// 弹层锚定在被点击的组上。点击打开时由 OnClick 写入状态，这里不能再把标记取反；
	// 各组用各自的局部开关，避免共享 quotaOpen 导致点一组时其他组的弹层也打开；
	// 点外部或 Esc 时 PopoverCard 会把局部开关置回 false，仅当本组原本打开时才据此清空全局状态。
	// 卡片贴在锚点下方左对齐，与原来 PopoverBase 的默认位置一致，圆角、边框、Popover 阴影与入场动画由 PopoverCard 统一负责。
	open := groupOpen
	popoverMaxHeight := composerQuotaPopoverMaxHeight(group)
	// PopoverCard 的卡片自带 Space2 内边距，内容可用高度要扣掉它，否则内容会顶出卡片。
	contentMaxHeight := popoverMaxHeight
	if contentMaxHeight > Space2*2 {
		contentMaxHeight -= Space2 * 2
	}
	popoverW := clampPopoverWidth(quotaPopoverWidth)
	popover := PopoverCard(group, PopoverProps{
		Key:       "composer-quota-popover-" + keySuffix,
		Open:      &open,
		Width:     popoverW,
		MaxWidth:  popoverW,
		MaxHeight: popoverMaxHeight,
	}, func() {
		renderComposerQuotaPopover(s, th, provider, contentMaxHeight, plan.group)
	})
	// TODO(mygo 1.0): .Margin is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	popover.Margin(Space1, 0, 0, 0)
	// TODO(mygo 1.0): Dismissed() is gone: overlays close by their open signal
	if groupOpen && popover.Dismissed() {
		s.composerView.quotaOpen = false
		s.composerView.quotaPopoverKey = ""
		s.clearComposerCreditsErr(provider)
	}
	return true
}

// renderComposerQuotaMiniGauge 渲染额度条里的迷你进度条：宽 18 高 3、圆角 1.5，底色 ThemeBorder。
// 有重置时间与周期时按时间进度分段渲染（竖线 1px，整条同色，虚影为同色 35% 透明）；
// 没有时间信息时按已用比例填充，颜色取配额分档色。
func renderComposerQuotaMiniGauge(key string, used float64, resetsAt time.Time, minutes int) {
	const width, height = 18.0, 3.0
	ratio := float32(1)
	if used < 100 {
		ratio = float32(used / 100)
	}
	fill := quotaLevelColor(used)
	elapsed, hasElapsed := quotaElapsedRatioAt(usagePanelNow(), resetsAt, minutes)
	// 竖线固定 1px，从总宽里扣掉，其余段按比例分配，保证整条仍是 18px。
	const markerWidth = 1.0
	contentWidth := float32(width - markerWidth)
	ui.Row().Key("composer-quota-gauge-" + key).
		Label("composer-quota-gauge-" + key).
		Style(ui.Style{Width: style.Px(width), Height: style.Px(height), Radius: RadiusPill, Background: ThemeBorder(), Overflow: style.Clip, Align: style.Center}).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !hasElapsed {
				// 零填充也保留一个等高的空盒，保证进度条元素始终存在。
				box := ui.Box().Key("composer-quota-gauge-" + key + "-fill")
				if reduceMotion() {
					// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
					box.Jump("ratio", ratio)
				}
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
				ratio = box.AnimateTo("ratio", ratio, ui.Animation{Duration: animateDuration(DurBase), Ease: ui.EaseOut})
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Size is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				box.Size(width*ratio, height).Background(fill)
				return
			}
			usedRatio := float64(used) / 100
			paceKnown := used >= paceMinUsedPercent && elapsed >= paceMinElapsedRatio
			usedRatio = math.Round(usedRatio*float64(contentWidth)) / float64(contentWidth)
			elapsed = math.Round(elapsed*float64(contentWidth)) / float64(contentWidth)
			segs := quotaBarSegments(usedRatio, elapsed, paceKnown, false)
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, seg := range segs {
				segKey := fmt.Sprintf("composer-quota-gauge-%s-seg-%d", key, i)
				if seg.kind == quotaBarSegmentMarker {
					ui.Box().Key(segKey).
						Label("composer-quota-gauge-" + key + "-marker").
						Style(ui.Style{Width: style.Px(markerWidth), Height: style.Px(height), Background: ThemePrimaryText()})
					continue
				}
				box := ui.Box().Key(segKey)
				if reduceMotion() {
					box.Jump("grow", seg.grow)
				}
				grow := box.AnimateTo("grow", seg.grow, ui.Animation{Duration: animateDuration(DurBase), Ease: ui.EaseOut})
				// TODO(mygo 1.0): .Size is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				box.Size(contentWidth*grow, height)
				switch seg.kind {
				case quotaBarSegmentNormal, quotaBarSegmentOver:
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					box.Background(fill)
				case quotaBarSegmentGhost, quotaBarSegmentGhostOver:
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					box.Background(fill.Alpha(0.35))
				}
			}
		})
}

// agyQuotaStripWindowKey 提取 agy 额度条短标签：agy 额度条只展示 Gemini 系列。
func agyQuotaStripWindowKey(label string) (string, bool) {
	group := label
	if idx := strings.LastIndex(label, " · "); idx >= 0 {
		group = label[idx+len(" · "):]
	}
	group = strings.TrimSpace(group)
	switch group {
	case quota.GroupGemini:
		return "5h", true
	case quota.GroupGemini + " 7d":
		return locale.T("cmpUsagePeriodWeek"), true
	default:
		return "", false
	}
}

// quotaStripWindowKey 把窗口映射为额度条短标签：后端给了 Period（5h、1d、7d、30d）就直接用它，
// 否则从窗口名推断周期；两种都认不出时不映射（额度条另有兜底显示）。
// 短标签都以 ASCII 字母或中文字符结尾，后面紧跟「 · 百分比」时不会与数字粘连。
func quotaStripWindowKey(w ProviderQuotaWindow) (string, int, bool) {
	minutes, ok := quotaPayloadPeriodMinutes(w.Period)
	if !ok {
		minutes, ok = quotaWindowDurationMinutes(w.Label)
	}
	if !ok {
		return "", 0, false
	}
	return quotaPeriodLabel(minutes), minutes, true
}

// quotaPayloadPeriodMinutes 把后端给出的周期标记（5h、1d、7d、30d…）换算成分钟；
// 认不出（空串或非周期文本）时返回 false，交回标题推断。
func quotaPayloadPeriodMinutes(period string) (int, bool) {
	text := strings.ToLower(strings.TrimSpace(period))
	if text == "" {
		return 0, false
	}
	return quotaDurationInText(text)
}

// quotaWindowIsAuxiliary 判断窗口是附加用量而非订阅额度：
// 预付费余额占位（ai-credits）、按需附加用量（…extra-usage）与 MCP tools 配额（tools-*）都不进主额度条。
// 后端没给 ID 时才退回窗口名判断。
func quotaWindowIsAuxiliary(w ProviderQuotaWindow) bool {
	if id := strings.ToLower(strings.TrimSpace(w.ID)); id != "" {
		return id == "ai-credits" || strings.Contains(id, "extra-usage") || strings.HasPrefix(id, "tools-")
	}
	label := strings.ToLower(strings.TrimSpace(w.Label))
	return strings.Contains(label, "mcp tools") || strings.Contains(label, "extra usage")
}

// 常用周期统一换算成分钟，便于跨单位比较：30m < 5h < 1d < 1w < 1mo。
const (
	quotaHourMinutes  = 60
	quotaDayMinutes   = 24 * quotaHourMinutes
	quotaWeekMinutes  = 7 * quotaDayMinutes
	quotaMonthMinutes = 30 * quotaDayMinutes
)

var (
	// quotaDurationPattern 匹配「数字 + 时长单位」；同组单位按长到短排列，才能命中完整单位。
	quotaDurationPattern = regexp.MustCompile(`(\d+)\s*-?\s*(分钟|分|小时|时|minutes|minute|mins|min|hours|hour|hrs|hr|h|days|day|d|weeks|week|wks|wk|w|months|month|mos|mo|m)`)
	// quotaClockPattern 匹配时钟（12:00、18:30、12 点）：这类文本描述的是重置时间点。
	quotaClockPattern = regexp.MustCompile(`\d{1,2}\s*[:：]\s*\d{2}|\d{1,2}\s*点`)
	// quotaCalendarDatePattern 匹配日历日期（1 月 1 日、每月 1 日、第 1 日）。
	quotaCalendarDatePattern = regexp.MustCompile(`\d+\s*月\s*\d+\s*[日号]|每\s*月?\s*\d+\s*[日号]|第\s*\d+\s*[日号]`)
	// quotaDayOfMonthPattern 匹配「月」后面的「N 日 / N 号」：前面的月是日历，不是周期。
	quotaDayOfMonthPattern = regexp.MustCompile(`^\s*\d+\s*[日号]`)
	// quotaEnglishDayPattern 匹配裸词 day（没有数字时也算一天周期）。
	quotaEnglishDayPattern = regexp.MustCompile(`\bday\b`)
)

// quotaDurationUnits 把时长单位换算成分钟；未登记的单位返回 0。
// 裸写「m」按 30m 这类分钟缩写处理，月份只认 月/mo/month。
var quotaDurationUnits = map[string]int{
	"分钟": 1, "分": 1,
	"min": 1, "mins": 1, "minute": 1, "minutes": 1, "m": 1,
	"小时": quotaHourMinutes, "时": quotaHourMinutes,
	"h": quotaHourMinutes, "hr": quotaHourMinutes, "hrs": quotaHourMinutes,
	"hour": quotaHourMinutes, "hours": quotaHourMinutes,
	"天": quotaDayMinutes, "日": quotaDayMinutes,
	"d": quotaDayMinutes, "day": quotaDayMinutes, "days": quotaDayMinutes,
	"周": quotaWeekMinutes,
	"w": quotaWeekMinutes, "wk": quotaWeekMinutes, "wks": quotaWeekMinutes,
	"week": quotaWeekMinutes, "weeks": quotaWeekMinutes,
	"月":  quotaMonthMinutes,
	"mo": quotaMonthMinutes, "mos": quotaMonthMinutes,
	"month": quotaMonthMinutes, "months": quotaMonthMinutes,
}

// quotaDurationAliases 把无数字的周期别名映射时长：fiveHour、weekly、每天、每月…
var quotaDurationAliases = []struct {
	needle  string
	minutes int
}{
	{"fivehour", 5 * quotaHourMinutes},
	{"five_hour", 5 * quotaHourMinutes},
	{"five-hour", 5 * quotaHourMinutes},
	{"hourly", quotaHourMinutes},
	{"每小时", quotaHourMinutes},
	{"seven_day", quotaWeekMinutes},
	{"sevenday", quotaWeekMinutes},
	{"seven-day", quotaWeekMinutes},
	{"daily", quotaDayMinutes},
	{"每日", quotaDayMinutes},
	{"每天", quotaDayMinutes},
	{"weekly", quotaWeekMinutes},
	{"每周", quotaWeekMinutes},
	{"每星期", quotaWeekMinutes},
	{"monthly", quotaMonthMinutes},
	{"每月", quotaMonthMinutes},
}

// quotaClockTails 出现在「时」后面就说明它是钟点而不是时长（「12 时重置」）。
var quotaClockTails = []string{"重置", "刷新", "恢复", "过期", "到期", "开始", "结束", "点", "整", "半",
	"reset", "refresh", "recover", "restore", "expir"}

// quotaResetTails 是重置/到期类措辞，跟在一个日期后面说明那是日期而不是天数。
var quotaResetTails = []string{"重置", "刷新", "恢复", "过期", "到期", "开始", "结束",
	"reset", "refresh", "recover", "restore", "expir"}

// quotaWindowDurationMinutes 从窗口名推断周期时长（分钟）；推断不出时返回 false。
// 只看窗口名本身的 id/title 证据，不看重置时间。
func quotaWindowDurationMinutes(label string) (int, bool) {
	return quotaDurationInText(strings.ToLower(strings.TrimSpace(label)))
}

// quotaDurationInText 从一段已小写的窗口名里取最短的周期时长（分钟）。
// 显式「数字 + 单位」优先；没有显式时长时，重置时间点文本（「每天 12:00 重置」
// 「每月 1 日」）一律不猜周期，只有真正写周期词（每天/每周/weekly）的才回退。
func quotaDurationInText(text string) (int, bool) {
	found := quotaExplicitMinutes(text)
	if len(found) == 0 {
		if quotaClockPattern.MatchString(text) || quotaCalendarDatePattern.MatchString(text) {
			return 0, false
		}
		found = quotaAliasMinutes(text)
	}
	if len(found) == 0 {
		found = quotaBareUnitMinutes(text)
	}
	if len(found) == 0 {
		return 0, false
	}
	return slices.Min(found), true
}

// quotaExplicitMinutes 收集所有「数字 + 单位」的时长，跳过时间点等假阳性。
func quotaExplicitMinutes(text string) []int {
	var found []int
	for _, m := range quotaDurationPattern.FindAllStringSubmatchIndex(text, -1) {
		unit := text[m[4]:m[5]]
		factor := quotaDurationUnits[unit]
		if factor == 0 {
			continue
		}
		head, tail := text[:m[0]], text[m[1]:]
		if !quotaDurationMatchCounts(unit, head, tail) {
			continue
		}
		if minutes, ok := quotaScaledMinutes(text[m[2]:m[3]], factor); ok {
			found = append(found, minutes)
		}
	}
	return found
}

// quotaDurationMatchCounts 判断一次「数字 + 单位」匹配是时长还是钟点/日期。
func quotaDurationMatchCounts(unit, head, tail string) bool {
	// 单位后面紧跟拉丁字母说明匹配到了更长的单词（"5hx"），不是时长。
	if len(tail) > 0 && (tail[0] >= 'a' && tail[0] <= 'z' || tail[0] >= 'A' && tail[0] <= 'Z') {
		return false
	}
	switch unit {
	case "时":
		return !quotaStartsWithAny(tail, quotaClockTails)
	case "日":
		trimmed := strings.TrimSpace(head)
		// 「每月 1 日」「第 1 日」「1 月 1 日」都是日历日期。
		if strings.HasSuffix(trimmed, "每") || strings.HasSuffix(trimmed, "第") || strings.HasSuffix(trimmed, "月") {
			return false
		}
		return !quotaStartsWithAny(tail, quotaResetTails)
	case "月":
		// 「1 月 1 日」里的月是日期的一部分，不是一个月周期。
		return !quotaDayOfMonthPattern.MatchString(tail)
	}
	return true
}

// quotaScaledMinutes 把数字乘以单位分钟数；非正数或过大（防溢出）返回 false。
func quotaScaledMinutes(digits string, factor int) (int, bool) {
	value, err := strconv.Atoi(digits)
	if err != nil || value <= 0 || value > 100_000 {
		return 0, false
	}
	return value * factor, true
}

// quotaAliasMinutes 收集无数字的周期别名（daily/weekly/每天/每周…）。
func quotaAliasMinutes(text string) []int {
	var found []int
	for _, alias := range quotaDurationAliases {
		if strings.Contains(text, alias.needle) {
			found = append(found, alias.minutes)
		}
	}
	return found
}

// quotaBareUnitMinutes 是最后的兜底：只有单位没有数字的窗口名（「周限额」「本月额度」）。
// 周期（billing cycle）与「周一…周日」不是周窗口，今天/明天等相对日期不是一天周期。
func quotaBareUnitMinutes(text string) []int {
	var found []int
	if !strings.Contains(text, "周期") && quotaHasWeekUnit(text) {
		found = append(found, quotaWeekMinutes)
	}
	if strings.Contains(text, "月") {
		found = append(found, quotaMonthMinutes)
	}
	stripped := text
	for _, word := range []string{"今天", "明天", "昨天", "前天", "后天"} {
		stripped = strings.ReplaceAll(stripped, word, "")
	}
	if strings.Contains(stripped, "天") {
		found = append(found, quotaDayMinutes)
	}
	if quotaEnglishDayPattern.MatchString(text) {
		found = append(found, quotaDayMinutes)
	}
	return found
}

// quotaHasWeekUnit 判断「周」是否指一周：后面跟星期几（「周一」…「周日」）时不算。
func quotaHasWeekUnit(text string) bool {
	runes := []rune(text)
	for i, r := range runes {
		if r != '周' {
			continue
		}
		if i+1 >= len(runes) || !strings.ContainsRune("一二三四五六日天", runes[i+1]) {
			return true
		}
	}
	return false
}

// quotaStartsWithAny 判断文本trim后是否以候选词之一开头。
func quotaStartsWithAny(text string, words []string) bool {
	trimmed := strings.TrimSpace(text)
	for _, word := range words {
		if strings.HasPrefix(trimmed, word) {
			return true
		}
	}
	return false
}

// quotaPeriodLabel 把周期时长映射成额度条短标签：30m、5h、日、周、月，其余用 Nd/Nh/Nm。
func quotaPeriodLabel(minutes int) string {
	switch minutes {
	case quotaDayMinutes:
		return locale.T("cmpUsagePeriodDay")
	case quotaWeekMinutes:
		return locale.T("cmpUsagePeriodWeek")
	case quotaMonthMinutes:
		return locale.T("cmpUsagePeriodMonth")
	}
	if minutes > 0 && minutes%quotaDayMinutes == 0 {
		return fmt.Sprintf("%dd", minutes/quotaDayMinutes)
	}
	if minutes > 0 && minutes%quotaHourMinutes == 0 {
		return fmt.Sprintf("%dh", minutes/quotaHourMinutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

// quotaWindowScopeRank 给同周期的窗口排序用：0 是账户窗口或「all models」全模型窗口，
// 1 是按模型限定的窗口（「Weekly · Opus」），额度条优先展示前者。
func quotaWindowScopeRank(label string) int {
	lower := strings.ToLower(label)
	if strings.Contains(lower, "all models") || strings.Contains(label, "全部模型") || strings.Contains(label, "全模型") {
		return 0
	}
	if _, rest, ok := strings.Cut(label, " · "); ok && strings.TrimSpace(rest) != "" {
		return 1
	}
	return 0
}

type composerQuotaAccountState struct {
	selectable       bool
	locked           bool
	currentAccountID string
	onSelect         func(accountID string)
	pickManualID     func() string
	listOpts         quotaGroupListOptions
}

func buildComposerQuotaAccountState(s *chatState, th *Thread, provider string, g quotaStripGroup, windows []ProviderQuotaWindow) composerQuotaAccountState {
	state := composerQuotaAccountState{
		listOpts: quotaGroupListOptions{HideSingleGroupTitle: true},
	}
	if len(windows) == 0 {
		return state
	}
	isBeeGroup := s != nil && !s.embeddedBee && th != nil && (g.model != "" || (g.threadID != "" && g.threadID != th.ID))
	if isBeeGroup {
		state.selectable = provider == "agy" && agyQuotaWindowsHaveMultipleAccounts(windows)
	} else {
		state.selectable = agyAccountSelectable(th, provider, windows)
	}
	if !state.selectable {
		return state
	}
	options := agyAccountOptions(provider, windows)
	if isBeeGroup {
		state.currentAccountID = strings.TrimSpace(th.BeesAccount)
		state.onSelect = func(accountID string) {
			selectComposerBeesAccount(s, th, accountID)
		}
	} else {
		hasMessages, isRunning := composerAgyAccountLockInputs(s, th)
		state.locked = agyAccountLocked(th, hasMessages, isRunning, windows)
		if th != nil {
			state.currentAccountID = strings.TrimSpace(th.Account)
		}
		targetThreadID := g.threadID
		if targetThreadID == "" && th != nil {
			targetThreadID = th.ID
		}
		if targetThreadID == "" && s != nil {
			targetThreadID = s.selectedThreadID
		}
		state.onSelect = func(accountID string) {
			selectComposerAgyAccount(s, th, provider, targetThreadID, g.threadID, g.model, accountID)
		}
	}
	accountIDByName := make(map[string]string, len(options))
	selectedAccountName := ""
	for _, w := range windows {
		id := strings.TrimSpace(w.AccountID)
		if id == "" {
			continue
		}
		name := strings.TrimSpace(w.Account)
		if name == "" {
			name, _ = quotaWindowAccount(w)
		}
		if name == "" {
			continue
		}
		if _, exists := accountIDByName[name]; !exists {
			accountIDByName[name] = id
		}
		if id == state.currentAccountID && selectedAccountName == "" {
			selectedAccountName = name
		}
	}
	disabledByID := make(map[string]bool, len(options))
	for _, opt := range options {
		disabledByID[opt.accountID] = opt.disabled || opt.fiveHourFull
	}
	state.listOpts.SelectedAccount = selectedAccountName
	state.listOpts.AccountDisabled = func(account string) bool {
		if state.locked {
			return true
		}
		id := accountIDByName[account]
		if id == "" {
			return true
		}
		return disabledByID[id]
	}
	state.listOpts.OnSelectAccount = func(account string) {
		id := accountIDByName[account]
		if id == "" {
			return
		}
		state.onSelect(id)
	}
	state.pickManualID = func() string {
		if s != nil {
			if inUseName := s.quotaInUseAccount(provider, windows); inUseName != "" {
				if id := accountIDByName[inUseName]; id != "" && !disabledByID[id] {
					return id
				}
			}
		}
		for _, opt := range options {
			if !disabledByID[opt.accountID] {
				return opt.accountID
			}
		}
		return ""
	}
	return state
}

func renderComposerQuotaRouteSeg(acct composerQuotaAccountState) {
	track := ui.Row().Key("composer-quota-route-seg").
		Label(locale.T("cmpUsageAccountRouting")).
		Style(ui.Style{Height: style.Px(ControlSM), Padding: style.Pad(
			Space0), Gap: Space0, Radius: RadiusPill, Background: ThemeHover(), Align: style.Center, NoShrink: true})
	if acct.locked {
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		track.Disabled(true).Opacity(switchDisabledOpacity)
	}
	segments := []struct {
		key      string
		label    string
		selected bool
		onClick  func()
	}{
		{
			key:      "auto",
			label:    locale.T("cmpUsageAutoAccount"),
			selected: acct.currentAccountID == "",
			onClick: func() {
				if acct.locked || acct.currentAccountID == "" {
					return
				}
				acct.onSelect("")
			},
		},
		{
			key:      "manual",
			label:    locale.T("cmpUsagePinnedAccount"),
			selected: acct.currentAccountID != "",
			onClick: func() {
				if acct.locked || acct.currentAccountID != "" {
					return
				}
				if id := acct.pickManualID(); id != "" {
					acct.onSelect(id)
				}
			},
		},
	}
	track.Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, seg := range segments {
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			item := ui.ButtonBase().Key("composer-quota-route-" + seg.key).
				Label(seg.label).
				Style(ui.Style{Height: style.Px(ControlXS), Padding: style.Pad(
					0, Space2), Radius: RadiusPill, Align: style.Center, Justify: style.Center, NoShrink: true}).
				Checked(seg.selected).
				Disabled(acct.locked).
				Transition(motionFeedback()).
				OnClick(seg.onClick)
			bg := style.Transparent
			textColor := ThemeSecondaryText()
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if seg.selected {
				bg = ThemeSurface()
				textColor = ThemePrimaryText()
			} else if item.Hovered() && !acct.locked {
				bg = ThemeOverlay(OverlayFaint)
				textColor = ThemePrimaryText()
			}
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			item.Background(bg)
			item.Children(func() {
				ui.Text(seg.label).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: style.Weight(
						weightFor(500)), TextColor: textColor, MaxLines: 1}).
					Transition(motionFeedback())
			})
		}
	})
}

func renderComposerQuotaRefreshButton(s *chatState, provider string, g quotaStripGroup) {
	refreshing := composerQuotaRefreshing(s, provider)
	refresh := ui.ButtonBase().Key("composer-quota-refresh").
		Label(locale.T("cmpUsageRefresh")).
		Tooltip(locale.T("cmpUsageRefresh")).
		Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), Align: style.Center, Justify: style.Center, Radius: RadiusSM, NoShrink: true}).
		OnClick(func() {
			// 先让网关重新向厂商读取，结束后无论成败都会重新拉额度与余额。
			s.refreshComposerQuotaForProvider(provider, g.threadID, g.model)
		})
	iconColor := ThemeSecondaryText()
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if refresh.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		refresh.Background(ThemeHover())
		iconColor = ThemePrimaryText()
	}
	refresh.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if refreshing && !reduceMotion() {
			// 仅重绘图标本身，不重建组件树；静止或减少动效时退回静态图标。
			ui.Box().Key("composer-quota-refresh-spin").
				Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true}).
				Draw(func(p *ui.Painter, r ui.Rect) {
					const periodMs, frameMs = 900, 33
					ms := int(p.Now().UnixMilli() % periodMs)
					p.After(time.Duration(frameMs-ms%frameMs) * time.Millisecond)
					angle := float32(ms) / float32(periodMs) * 360
					p.Transform(ui.Rotation(angle), r.X+r.W/2, r.Y+r.H/2, func() {
						p.Icon(IconRefreshCw(), r, iconColor)
					})
				})
			return
		}
		ui.Icon(IconRefreshCw()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: iconColor})
	})
}

// composerQuotaPopoverMaxHeight 返回额度弹层的最大高度：弹层在额度条上方展开，优先用
// 锚点上方到窗口顶部的空间（留 16 像素呼吸空间），拿不到锚点位置时退回窗口高度的 70%。
func composerQuotaPopoverMaxHeight(anchor ui.Element) float32 {
	c := ui.Current()
	const margin = 8
	_, winH := c.Size()
	if winH <= 0 {
		return 0
	}
	limit := winH - margin*2
	if ab := anchor.Bounds(); ab.H > 0 && ab.Y > 0 {
		if above := ab.Y - 16; above > 0 && above < limit {
			limit = above
		}
	} else if capped := winH * 0.7; capped < limit {
		limit = capped
	}
	return max(limit, 0)
}

// renderComposerQuotaPopover 渲染额度详情浮窗：标题行固定，下面是可滚动的按账户分组的
// 额度列表。弹层由额度条里被点击的 provider 组锚定，因此只展示这一个 provider 的额度。
// maxHeight 大于 0 时面板与列表都不超过它，供应商再多也不会长出窗口。
func renderComposerQuotaPopover(s *chatState, th *Thread, provider string, maxHeight float32, quotaGroups ...quotaStripGroup) {
	if s != nil && s.composerView.quotaOpen {
		markComposerCreditsPopoverOpen(s, false, true)
	}
	g := quotaStripGroup{provider: provider}
	if len(quotaGroups) > 0 {
		g = quotaGroups[0]
	}
	settingsProvider := provider
	if th != nil && (strings.HasPrefix(provider, "pi:") || strings.HasPrefix(provider, "mcode:")) {
		settingsProvider = th.Provider
	}
	// 卡片外观（圆角、边框、Popover 阴影、背景）由外层 PopoverCard 统一提供，这里只排内容。
	// 面板保留上下内边距，水平内边距由各行和列表提供；字号不随全局字号缩放。
	panel := ui.Column().Key("composer-quota-popover-panel").
		Label(locale.T("cmpUsageDetails")).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space4, 0), Gap: Space4})
	if maxHeight > 0 {
		// TODO(mygo 1.0): .MaxHeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		panel.MaxHeight(maxHeight)
	}
	windows := quotaGroupWindows(s, g)
	title := s.providerDisplayName(provider)
	var groups []trayQuotaGroupModel
	if len(windows) > 0 {
		groups = composerQuotaGroupModels(provider, title, windows, s.quotaInUseAccount(provider, windows), quotaRecentAccount(windows), usagePanelNow())
		if len(groups) == 1 && len(groupQuotaWindowsByProvider(windows)) == 1 {
			title += " · " + groups[0].Title
		}
	}
	acct := buildComposerQuotaAccountState(s, th, provider, g, windows)
	panel.Children(func() {
		ui.Row().Key("composer-quota-popover-header").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				0, Space4), NoShrink: true, Align: style.Center, Gap: Space2}).
			Children(func() {
				ui.Box().Key("composer-quota-popover-icon").
					Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), Align: style.Center, Justify: style.Center, NoShrink: true}).
					Children(func() {
						renderProviderIconColor(provider, IconMD, ThemeSecondaryText())
					})
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(title).
					Style(ui.Style{FontSize: uiFont(FontSizeTitle3), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1, MinWidth: style.Px(

						0), Ellipsis: "…"}).Shrink(1)

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if len(groups) == 1 && groups[0].Plan != "" {
					ui.Text("· " + groups[0].Plan).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
				}
				ui.Spacer()
				if acct.selectable {
					renderComposerQuotaRouteSeg(acct)
				}
				renderComposerQuotaRefreshButton(s, provider, g)
			})

		// 预付费余额：仅当 provider 支持余额接口时出现，与额度列表并列。
		s.loadComposerCreditsForProvider(provider, false)
		credits, hasCredits := getChatCreditsForProvider(s, provider)
		creditsErr := getChatCreditsErrForProvider(s, provider)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if creditsErr != "" {
			ui.Row().Key("composer-quota-credits-wrapper").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space4)}).Children(func() {
				renderComposerCreditsErrRow("composer-quota-credits-err", creditsErr)
			})
		} else if hasCredits {
			ui.Row().Key("composer-quota-credits-wrapper").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space4)}).Children(func() {
				renderComposerCreditsRow("composer-quota-credits", credits)
			})
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(windows) > 0 {
			errText := composerQuotaRefreshErr(s, provider)
			if errText != "" {
				// 有旧数据时列表照常展示，但刷新失败要看得见。
				ui.Row().Key("composer-quota-popover-refresh-error").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space4)}).Children(func() {
					renderUsageStatusLine(usageStatusFor(errText, nil, time.Time{}, usagePanelNow()), FontSizeCallout, usageSettingsTarget{s, settingsProvider})
				})
			}
			// 标题行固定在面板顶部，账户列表放进滚动容器：窗口矮或供应商多时只滚列
			// 表，不把弹层顶出屏幕。列表高度扣掉面板内边距、标题行与间距后不超过上限。
			listMax := maxHeight
			if listMax > 0 {
				// 面板上下内边距 Space4*2、标题行 ControlSM、列表上方间距 Space4；余额行约 ControlXS 再加同样的间距。
				listMax -= Space4*2 + ControlSM + Space4
				if hasCredits || creditsErr != "" {
					listMax -= ControlXS + Space4
				}
				if errText != "" {
					listMax -= ControlXS + Space4
				}
				listMax = max(listMax, 40)
			}
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			list := ui.ScrollView().Key("composer-quota-popover-scroll").
				Label(locale.T("cmpUsageList")).
				Style(ui.Style{Width: style.Fill, Grow: 1}).
				Shrink(1).
				ScrollbarInsets(style.Pad(4, 0, 4, 0))
			if listMax > 0 {
				// TODO(mygo 1.0): .MaxHeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				list.MaxHeight(listMax)
			}
			list.Children(func() {
				renderQuotaGroupList("composer-quota-", groups, acct.listOpts)
			})
			return
		}

		loading, quotaErr := composerQuotaStatus(s, quotaGroupKey(provider, g.threadID, g.model, s.selectedThreadID))
		status := chatUsageStatus(s, provider, usagePanelNow())
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case quotaErr != "":
			if status.State == usageStateOK {
				status = usageStatusFor(quotaErr, nil, time.Time{}, usagePanelNow())
			}
			ui.Row().Key("composer-quota-popover-error").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space4)}).Children(func() {
				renderUsageStatusLine(status, FontSizeCallout, usageSettingsTarget{s, settingsProvider})
			})
		case loading:
			ui.Row().Key("composer-quota-popover-loading").
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					0, Space4), Gap: Space2, Align: style.Center}).
				Children(func() {
					renderRunningGlyph("quota-popover-loading", IconSM, ThemeSecondaryText())
					ui.Text(locale.T("cmpUsageLoading")).
						Style(ui.Style{FontSize: uiFont(FontSizeCallout), TextColor: ThemeSecondaryText()})
				})
		default:
			ui.Row().Key("composer-quota-popover-empty").Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space4)}).Children(func() {
				ui.Text(locale.T("cmpUsageNoData")).
					Style(ui.Style{FontSize: uiFont(FontSizeCallout), TextColor: ThemeSecondaryText()})
			})
		}
	})
}
