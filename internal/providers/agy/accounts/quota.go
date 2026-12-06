package accounts

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"math/rand"
	"time"

	"mcode/internal/locale"
	"mcode/internal/providers/agy/quota"
)

// quotaRecentUse 是「近期用过」的窗口：自动批量刷新只覆盖窗口内用过或正在用的账号。
const quotaRecentUse = 24 * time.Hour

var (
	quotaBatchWaitMin     = 800 * time.Millisecond
	quotaBatchWaitMax     = 2500 * time.Millisecond
	quotaDebounceDuration = 15 * time.Second

	// ErrNoQuotaProcess 表示 spawn=false 时当前账号没有存活且可用的 ACP 进程。
	ErrNoQuotaProcess = errors.New("agy: no active quota process")
	// ErrQuotaAuth 表示本地 agy 进程认证失败，需重新登录。
	ErrQuotaAuth = errors.New("agy: 登录凭证失效，请重新登录")
)

// DefaultAccountID 返回当前索引中的默认账号 ID（线程安全）。
func (m *Manager) DefaultAccountID() string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.index.DefaultAccountID
}

// StartQuotaPoller 标记启用自动额度拉取，并启动后台轮询活跃账号额度（仅复用已有进程，不新起进程）。
func (m *Manager) StartQuotaPoller(ctx context.Context) <-chan struct{} {
	done := make(chan struct{})
	if !m.autoQuota.CompareAndSwap(false, true) {
		close(done)
		return done
	}

	go func() {
		defer close(done)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.pollActiveQuota(ctx)
			}
		}
	}()
	return done
}

// QuotaUse 跟踪实际运行的子进程，不把已结束但仍绑定的历史会话计为活跃。
// 开始与结束时都记录 LastUsedAt；两把锁分开持有、从不嵌套（同 Remove）。
func (m *Manager) QuotaUse(id string) func() {
	m.lastRefreshMu.Lock()
	m.activeQuota[id]++
	m.lastRefreshMu.Unlock()
	m.touchLastUsed(id)
	return func() {
		m.lastRefreshMu.Lock()
		m.activeQuota[id]--
		m.lastRefreshMu.Unlock()
		m.touchLastUsed(id)
	}
}

// touchLastUsed 把账号 LastUsedAt 设为当前时间并落盘；账号不在索引里时什么也不做。
func (m *Manager) touchLastUsed(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.index.Accounts {
		if m.index.Accounts[i].ID != id {
			continue
		}
		m.index.Accounts[i].LastUsedAt = m.opts.Now().UTC().Format(time.RFC3339)
		if err := m.saveIndexLocked(); err != nil {
			log.Printf("agy: save last used for %s: %v", id, err)
		}
		return
	}
}

func (m *Manager) pollActiveQuota(ctx context.Context) {
	for _, acc := range m.List() {
		if ctx.Err() != nil {
			return
		}
		if acc.Status != StatusActive {
			continue
		}
		m.lastRefreshMu.Lock()
		elapsed := m.opts.Now().Sub(m.lastRefresh[acc.ID])
		refresh := m.activeQuota[acc.ID] > 0 && elapsed >= time.Minute
		m.lastRefreshMu.Unlock()
		if refresh {
			_ = m.refreshQuotaWithMode(ctx, acc.ID, false)
		}
	}
}

// RefreshQuota 刷新单个账号或所有有效账号的额度。
// id 为空时遍历所有有效账号（跳过 disabled 和 forbidden），账号间增加 0.8~2.5s 随机等待；
// 单账号刷新通过操作门闩严格串行化，具备 15s 防抖控制；持有 m.mu 时绝不执行网络或子进程调用。
func (m *Manager) RefreshQuota(ctx context.Context, id string) error {
	return m.refreshQuotaWithMode(ctx, id, true)
}

// RefreshRecentQuota 与 RefreshQuota(ctx, "") 相同，但只刷新正在用或 quotaRecentUse 内用过的有效账号，供自动刷新使用。
func (m *Manager) RefreshRecentQuota(ctx context.Context) error {
	return m.refreshAllQuota(ctx, true, true)
}

func (m *Manager) refreshQuotaWithMode(ctx context.Context, id string, spawn bool) error {
	if id == "" {
		return m.refreshAllQuota(ctx, spawn, false)
	}
	return m.refreshOneQuota(ctx, id, spawn, false)
}

// quotaRefreshStateLocked gives an active probe priority over pending batches.
func (m *Manager) quotaRefreshStateLocked(id string) string {
	state := m.quotaRefresh[id]
	if state != QuotaRefreshRunning && m.quotaWaiting[id] > 0 {
		return QuotaRefreshWaiting
	}
	return state
}

func (m *Manager) notifyQuotaChange(id string) {
	if fn := m.opts.OnQuotaChange; fn != nil {
		fn(id)
	}
}

func (m *Manager) dropQuotaWaitLocked(id string) {
	if m.quotaWaiting[id] <= 1 {
		delete(m.quotaWaiting, id)
	} else {
		m.quotaWaiting[id]--
	}
}

func (m *Manager) cancelQuotaWaits(ids []string) {
	var changed []string
	m.mu.Lock()
	for _, id := range ids {
		before := m.quotaRefreshStateLocked(id)
		m.dropQuotaWaitLocked(id)
		if before != m.quotaRefreshStateLocked(id) {
			changed = append(changed, id)
		}
	}
	m.mu.Unlock()
	for _, id := range changed {
		m.notifyQuotaChange(id)
	}
}

func (m *Manager) refreshAllQuota(ctx context.Context, spawn, recentOnly bool) error {
	now := m.opts.Now()
	m.lastRefreshMu.Lock()
	inUse := make(map[string]bool, len(m.activeQuota))
	for id, n := range m.activeQuota {
		inUse[id] = n > 0
	}
	m.lastRefreshMu.Unlock()

	m.mu.Lock()
	var targetIDs, queuedIDs []string
	for _, acc := range m.index.Accounts {
		if acc.Status == StatusDisabled || acc.Status == StatusForbidden {
			continue
		}
		if recentOnly && !inUse[acc.ID] {
			t, err := time.Parse(time.RFC3339, acc.LastUsedAt)
			if err != nil || now.Sub(t) > quotaRecentUse {
				continue
			}
		}
		targetIDs = append(targetIDs, acc.ID)
		before := m.quotaRefreshStateLocked(acc.ID)
		m.quotaWaiting[acc.ID]++
		if before == QuotaRefreshFailed {
			delete(m.quotaRefresh, acc.ID)
		}
		if before != m.quotaRefreshStateLocked(acc.ID) {
			queuedIDs = append(queuedIDs, acc.ID)
		}
	}
	m.mu.Unlock()
	for _, id := range queuedIDs {
		m.notifyQuotaChange(id)
	}

	var errs []error
	for i, accID := range targetIDs {
		if err := ctx.Err(); err != nil {
			m.cancelQuotaWaits(targetIDs[i:])
			return err
		}
		if i > 0 && quotaBatchWaitMax > 0 {
			waitRange := quotaBatchWaitMax - quotaBatchWaitMin
			var wait time.Duration
			if waitRange > 0 {
				wait = quotaBatchWaitMin + time.Duration(rand.Int63n(int64(waitRange)))
			} else {
				wait = quotaBatchWaitMin
			}
			select {
			case <-ctx.Done():
				m.cancelQuotaWaits(targetIDs[i:])
				return ctx.Err()
			case <-time.After(wait):
			}
		}
		if err := m.refreshOneQuota(ctx, accID, spawn, true); err != nil {
			// 宿主没登录 agy（没有 token 文件，系统凭据也读不到）是常态，不必每轮记一条错误。
			if accID != SystemAccountID || !errors.Is(err, fs.ErrNotExist) {
				log.Printf("agy: refresh quota for %s: %v", accID, err)
			}
			errs = append(errs, fmt.Errorf("%s: %w", accID, err))
		}
	}
	return errors.Join(errs...)
}

func (m *Manager) refreshOneQuota(ctx context.Context, id string, spawn, queued bool) error {
	// 删除检查优先于防抖，避免向已删除账号返回成功。
	m.mu.Lock()
	_, exists := m.findAccountLocked(id)
	m.mu.Unlock()
	if !exists {
		return ErrAccountGone
	}

	// 获取操作门闩（串行化同账号的 RefreshQuota）
	release, err := m.acquireAccountGate(ctx, id)
	if err != nil {
		if queued {
			m.cancelQuotaWaits([]string{id})
		}
		return err
	}
	defer release()

	// 重新读取账号最新快照
	m.mu.Lock()
	acc, exists := m.findAccountLocked(id)
	m.mu.Unlock()
	if !exists {
		return ErrAccountGone
	}

	// 防抖控制
	m.lastRefreshMu.Lock()
	now := m.opts.Now()
	prevRefresh, hadPrev := m.lastRefresh[id]
	if hadPrev && now.Sub(prevRefresh) < quotaDebounceDuration {
		lastErr := m.refreshErr[id]
		m.lastRefreshMu.Unlock()
		m.setQuotaRefresh(id, QuotaRefreshIdle, queued)
		return lastErr
	}
	m.lastRefresh[id] = now
	m.lastRefreshMu.Unlock()

	m.setQuotaRefresh(id, QuotaRefreshRunning, queued)
	err, skipped := m.refreshQuota(ctx, acc, spawn)
	m.lastRefreshMu.Lock()
	if skipped {
		// spawn=false 且无可用进程时未执行实际刷新，恢复防抖时间戳以便手动刷新立即执行。
		if hadPrev {
			m.lastRefresh[id] = prevRefresh
		} else {
			delete(m.lastRefresh, id)
		}
	} else {
		m.refreshErr[id] = err
	}
	m.lastRefreshMu.Unlock()
	state := QuotaRefreshIdle
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		state = QuotaRefreshFailed
	}
	m.setQuotaRefresh(id, state, false)
	return err
}

func (m *Manager) setQuotaRefresh(id, state string, queued bool) {
	m.mu.Lock()
	if queued {
		m.dropQuotaWaitLocked(id)
	}
	_, exists := m.findAccountLocked(id)
	if exists {
		if state == QuotaRefreshIdle {
			delete(m.quotaRefresh, id)
		} else {
			m.quotaRefresh[id] = state
		}
	}
	m.mu.Unlock()
	if exists {
		m.notifyQuotaChange(id)
	}
}

func (m *Manager) refreshQuota(ctx context.Context, acc Account, spawn bool) (err error, skipped bool) {
	if err := ctx.Err(); err != nil {
		return err, false
	}
	if m.opts.QuotaProbe == nil {
		return errors.New("agy: quota probe is not configured"), false
	}

	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	id := acc.ID
	if id == SystemAccountID && !systemLoginAvailable(ctx, m.opts.HostHome) {
		if err := ctx.Err(); err != nil {
			return err, false
		}
		return m.handleRefreshFailure(id, fmt.Errorf("%s: %w", locale.T("provAgyHostNotLoggedIn"), fs.ErrNotExist), false), false
	}
	if id != SystemAccountID && !isolatedLoginAvailable(ctx, m.accountHomeDir(id)) {
		if err := ctx.Err(); err != nil {
			return err, false
		}
		return m.handleRefreshFailure(id, fmt.Errorf("%s: %w", locale.T("provAgyCredentialsMissing"), ErrQuotaAuth), true), false
	}

	_, env, args, err := m.buildRuntimeEnv(id)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr, false
	}
	if err != nil {
		return m.handleRefreshFailure(id, err, false), false
	}

	res, err := m.opts.QuotaProbe(ctx, id, env, args, spawn)
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr, false
	}
	if err != nil {
		if errors.Is(err, ErrNoQuotaProcess) {
			return nil, true
		}
		if errors.Is(err, ErrQuotaAuth) {
			if id == SystemAccountID {
				return m.handleRefreshFailure(id, fmt.Errorf("%s (%w): %w", locale.T("provAgyHostNotLoggedIn"), fs.ErrNotExist, err), false), false
			}
			return m.handleRefreshFailure(id, err, true), false
		}
		return m.handleRefreshFailure(id, err, false), false
	}

	// 成功：在 m.mu 内先确认账号仍在索引中（防幽灵回写），更新并原子落盘
	m.mu.Lock()
	idx := m.findAccountIndexLocked(id)
	if idx == -1 {
		m.mu.Unlock()
		return ErrAccountGone, false
	}

	m.applyQuotaResultLocked(idx, res)

	if err := m.saveIndexLocked(); err != nil {
		m.mu.Unlock()
		return err, false
	}
	m.mu.Unlock()

	return nil, false
}

func (m *Manager) findAccountIndexLocked(id string) int {
	for i, a := range m.index.Accounts {
		if a.ID == id {
			return i
		}
	}
	return -1
}

// handleRefreshFailure 处理刷新失败的分支状态持久化与防幽灵校验。
func (m *Manager) handleRefreshFailure(id string, err error, isTokenRefreshFailure bool) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	idx := -1
	for i, a := range m.index.Accounts {
		if a.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		return ErrAccountGone
	}

	m.index.Accounts[idx].QuotaStale = true

	if isTokenRefreshFailure {
		m.index.Accounts[idx].Status = StatusInvalid
		m.index.Accounts[idx].StatusReason = err.Error()
	} else if errors.Is(err, quota.ErrForbidden) {
		m.index.Accounts[idx].Status = StatusForbidden
		reason := err.Error()
		var fErr *quota.ForbiddenError
		if errors.As(err, &fErr) && fErr.Reason != "" {
			reason = fErr.Reason
		}
		m.index.Accounts[idx].StatusReason = reason
	}

	return errors.Join(err, m.saveIndexLocked())
}

// applyQuotaResultLocked 更新账号额度，调用方必须持有 m.mu。
func (m *Manager) applyQuotaResultLocked(idx int, res quota.Result) {
	if res.ProjectID != "" {
		m.index.Accounts[idx].ProjectID = res.ProjectID
	}
	if res.Tier != "" {
		m.index.Accounts[idx].Tier = res.Tier
	}

	quotaMap := make(map[string]QuotaGroup, len(res.Groups))
	for k, v := range res.Groups {
		resetStr := ""
		if !v.ResetAt.IsZero() {
			resetStr = v.ResetAt.UTC().Format(time.RFC3339)
		}
		quotaMap[k] = QuotaGroup{
			UsedPercent: v.UsedPercent,
			ResetAt:     resetStr,
		}
	}
	m.index.Accounts[idx].Quota = quotaMap
	m.index.Accounts[idx].QuotaReadAt = m.opts.Now().UTC().Format(time.RFC3339)
	m.index.Accounts[idx].QuotaStale = false

	if m.index.Accounts[idx].Status == StatusInvalid || m.index.Accounts[idx].Status == StatusForbidden {
		m.index.Accounts[idx].Status = StatusActive
		m.index.Accounts[idx].StatusReason = ""
	}
}
