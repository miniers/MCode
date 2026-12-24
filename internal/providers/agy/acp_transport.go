package agy

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/providers/acp"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/providers/cliupdate"
	"mcode/internal/providers/loginenv"
)

const (
	ChannelACP       = "acp"
	ChannelPrintMode = "printmode"
	MinACPVersion    = "1.5.8"
)

// ACPSupported 判断已安装的 agy 版本是否支持 ACP；版本号为空或无法解析时按支持处理。
func ACPSupported(installed string) bool {
	v := cliupdate.ParseVersion(installed)
	return v == "" || cliupdate.CompareVersions(v, MinACPVersion) >= 0
}

// 个人账号包装 print mode 不受官方支持：支持 ACP 或检测失败时一律走 ACP；
// 版本确定低于 1.5.8 时，只有用户确认过封号风险才走单次输出。
func selectChannel(printModeConfirmed bool, installedVersion string) (string, error) {
	if ACPSupported(installedVersion) {
		return ChannelACP, nil
	}
	if printModeConfirmed {
		return ChannelPrintMode, nil
	}
	return "", errors.New(locale.T("provAgyAcpUnsupported", "version", cliupdate.ParseVersion(installedVersion)))
}

func (h *Harness) channel(ctx context.Context, allowPrintMode bool) (string, error) {
	confirmed := false
	if allowPrintMode && h.opts.PrintModeConfirmed != nil {
		confirmed = h.opts.PrintModeConfirmed()
	}
	bin := resolveBinary(h.opts.Binary)
	if path, err := loginenv.LookPath(bin); err == nil {
		bin = path
	}
	h.versionMu.Lock()
	defer h.versionMu.Unlock()
	if h.versions == nil {
		h.versions = make(map[string]string)
	}
	version, ok := h.versions[bin]
	if !ok {
		probeCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		info, err := cliupdate.Installed(probeCtx, "agy", bin)
		cancel()
		// 被取消的探针不写缓存，后续正常回合仍可重新检测。
		if ctx.Err() == nil {
			if err == nil {
				version = info.Installed
			}
			h.versions[bin] = version
		}
	}
	return selectChannel(confirmed, version)
}

// ResetVersionCache 在 CLI 更新后清除版本缓存。
func (h *Harness) ResetVersionCache() {
	h.versionMu.Lock()
	h.versions = nil
	h.versionMu.Unlock()
}

func threadAffinityKey(turn harness.Turn) string {
	if turn.ThreadID == "" {
		return ""
	}
	return "thread:" + turn.ThreadID
}

func isUnknownModel(text string) bool {
	return strings.Contains(text, "Unknown model ID")
}

func (h *Harness) runACP(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
	if turn.Attach && !h.acp.HasUnsolicitedOutput(turn.ThreadID) {
		return nil
	}
	if turn.Account != "" && h.acp.HasResidentProcess(turn.ThreadID) {
		if boundAcc, ok := h.acpAccounts.Load(turn.ThreadID); !ok || boundAcc.(string) != turn.Account {
			h.EvictThread(turn.ThreadID)
		}
	}
	reused, err := func() (bool, error) {
		if accountID, ok := h.acpAccounts.Load(turn.ThreadID); ok {
			accID := accountID.(string)
			h.acpLiveAccounts.Store(turn.ThreadID, accID)
			defer func() {
				if !h.acp.HasResidentProcess(turn.ThreadID) {
					h.acpLiveAccounts.Delete(turn.ThreadID)
				}
			}()
			if tracker, ok := h.opts.Router.(interface{ QuotaUse(string) func() }); ok {
				if end := tracker.QuotaUse(accID); end != nil {
					defer end()
				}
			}
		}
		return h.acp.RunResident(ctx, turn, emit)
	}()
	if reused {
		if !h.acp.HasResidentProcess(turn.ThreadID) {
			h.acpAccounts.Delete(turn.ThreadID)
		}
		return err
	}
	h.acpAccounts.Delete(turn.ThreadID)
	threadKey := threadAffinityKey(turn)
	sessionID := turn.SessionID
	var exclude []string
	fresh := false
	sessionMissingRetried := false
	var unknownModelErr error
	for retryCount := 0; ; retryCount++ {
		routeKey := ""
		if !fresh {
			routeKey = sessionID
			if routeKey == "" {
				routeKey = threadKey
			}
		}
		fresh = false
		accountID := accounts.SystemAccountID
		var args, env []string
		if h.opts.Router != nil {
			var err error
			if turn.Account != "" {
				accountID = turn.Account
				env, args, err = h.opts.Router.RouteExplicit(routeKey, turn.Account, turn.Model)
			} else {
				accountID, env, args, err = h.opts.Router.Route(routeKey, turn.Model, exclude)
			}
			if err != nil {
				if unknownModelErr != nil {
					return unknownModelErr
				}
				return err
			}
			if threadKey != "" {
				h.opts.Router.Bind(threadKey, accountID)
			}
		}
		attempt := turn
		attempt.SessionID = sessionID
		attempt.Prompt = prependIsolatedHomeHint(accountID, turn.Prompt)
		attempt.Env = append(append([]string{}, turn.Env...), env...)
		// 每次尝试单独分配参数键，空 ID、并发调用和重试都不会串账号参数。
		attempt.ID = uuid.NewString()
		var eventMu sync.Mutex
		var streamedText bool
		err := func() error {
			h.acpArgs.Store(attempt.ID, append([]string(nil), args...))
			defer h.acpArgs.Delete(attempt.ID)
			h.acpLiveAccounts.Store(turn.ThreadID, accountID)
			defer func() {
				if !h.acp.HasResidentProcess(turn.ThreadID) {
					h.acpLiveAccounts.Delete(turn.ThreadID)
				}
			}()
			if tracker, ok := h.opts.Router.(interface{ QuotaUse(string) func() }); ok {
				if end := tracker.QuotaUse(accountID); end != nil {
					defer end()
				}
			}
			return h.acp.Run(ctx, attempt, func(event harness.Event) {
				eventMu.Lock()
				switch event.Type {
				case harness.EventSession:
					if strings.TrimSpace(event.SessionID) != "" {
						sessionID = event.SessionID
					}
				case harness.EventText, harness.EventToolStart, harness.EventToolOutput, harness.EventToolTitle, harness.EventToolEnd, harness.EventFileChange:
					streamedText = true
				}
				eventMu.Unlock()
				if event.Type == harness.EventSession && h.opts.Router != nil && strings.TrimSpace(event.SessionID) != "" {
					h.opts.Router.Bind(event.SessionID, accountID)
				}
				_ = harness.Emit(emit, event)
			})
		}()
		if h.acp.HasResidentProcess(turn.ThreadID) {
			h.acpAccounts.Store(turn.ThreadID, accountID)
		}
		if err == nil || h.opts.Router == nil {
			return err
		}
		eventMu.Lock()
		if sessionID != "" {
			routeKey = sessionID
		}
		streamed := streamedText
		eventMu.Unlock()
		if isUnknownModel(err.Error()) {
			if turn.Account == "" && turn.SessionID == "" && !streamed && !turn.Attach && retryCount < maxRetries {
				if unknownModelErr == nil {
					unknownModelErr = err
				}
				if h.acp.HasResidentProcess(turn.ThreadID) {
					h.acp.EvictThread(turn.ThreadID)
					h.acpAccounts.Delete(turn.ThreadID)
				}
				exclude = append(exclude, accountID)
				sessionID = ""
				fresh = true
				continue
			}
			return err
		}
		// 会话在当前账号里不存在（限流换号或路由换号把旧会话带过来）：放弃旧会话，同账号开新会话，只试一次。
		if errors.Is(err, acp.ErrSessionDataMissing) {
			if !sessionMissingRetried && !streamed && !turn.Attach && sessionID != "" {
				sessionMissingRetried = true
				retryCount--
				log.Printf("agy: acp session %s not found on account %s, starting a fresh session", sessionID, accountID)
				if h.acp.HasResidentProcess(turn.ThreadID) {
					h.acp.EvictThread(turn.ThreadID)
					h.acpAccounts.Delete(turn.ThreadID)
				}
				sessionID = ""
				fresh = true
				continue
			}
			return err
		}
		if !isRateLimited(err.Error()) {
			return err
		}
		resetAt := parseResetTime(err.Error())
		allowSwitch := h.opts.Router.MarkLimited(routeKey, accountID, resetAt)
		if turn.Account != "" {
			return explicitAccountRateLimitError(h.opts.Router, accountID, resetAt, err, "")
		}
		if !allowSwitch {
			if !resetAt.IsZero() {
				return fmt.Errorf("%s%w", locale.T("provAgyBoundAccountRateLimitedWithReset", "resetAt", resetAt.Format(time.RFC3339)), err)
			}
			return fmt.Errorf("%s%w", locale.T("provAgyBoundAccountRateLimited"), err)
		}
		// Attach 回合已回放后台任务结果，换号重试会变成空 Attach 吞掉错误。
		if streamed || turn.Attach || retryCount >= maxRetries {
			return err
		}
		unknownModelErr = nil
		exclude = append(exclude, accountID)
	}
}

func (h *Harness) SetUnsolicitedTurnHandler(fn func(string)) {
	h.acp.SetUnsolicitedTurnHandler(fn)
}

func (h *Harness) SetProcessExitHandler(fn func(string, time.Time)) {
	h.acp.SetProcessExitHandler(func(threadID string, before time.Time) {
		if !h.acp.HasResidentProcess(threadID) {
			h.acpAccounts.Delete(threadID)
			h.acpLiveAccounts.Delete(threadID)
		}
		if fn != nil {
			fn(threadID, before)
		}
	})
}

func (h *Harness) HasUnsolicitedOutput(threadID string) bool {
	return h.acp.HasUnsolicitedOutput(threadID)
}

func (h *Harness) EvictThread(threadID string) {
	h.acp.EvictThread(threadID)
	if !h.acp.HasResidentProcess(threadID) {
		h.acpAccounts.Delete(threadID)
		h.acpLiveAccounts.Delete(threadID)
	}
}

// StopBackgroundTask 停止指定会话中正在运行的托管后台任务。
func (h *Harness) StopBackgroundTask(ctx context.Context, threadID, taskID string) error {
	err := h.acp.StopBackgroundTask(ctx, threadID, taskID)
	if !h.acp.HasResidentProcess(threadID) {
		h.acpAccounts.Delete(threadID)
		h.acpLiveAccounts.Delete(threadID)
	}
	return err
}

func (h *Harness) Close() error {
	err := h.acp.Close()
	h.acpAccounts.Range(func(key, _ any) bool {
		h.acpAccounts.Delete(key)
		return true
	})
	h.acpLiveAccounts.Range(func(key, _ any) bool {
		h.acpLiveAccounts.Delete(key)
		return true
	})
	return err
}

// AccountACPPIDs 返回当前绑定指定账号且仍存活的 ACP 进程（进行中或常驻）的根 PID，不含 print mode 进程。
func (h *Harness) AccountACPPIDs(accountID string) []int {
	if h == nil || h.acp == nil || accountID == "" {
		return nil
	}
	var pids []int
	seen := make(map[int]struct{})
	h.acpLiveAccounts.Range(func(key, value any) bool {
		threadID, _ := key.(string)
		accID, _ := value.(string)
		if accID != accountID {
			return true
		}
		for _, pid := range h.acp.ProcessRootPIDs(threadID) {
			if pid <= 0 {
				continue
			}
			if _, ok := seen[pid]; ok {
				continue
			}
			seen[pid] = struct{}{}
			pids = append(pids, pid)
		}
		return true
	})
	return pids
}
