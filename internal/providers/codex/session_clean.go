package codex

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/google/uuid"

	"mcode/internal/harness"
	"mcode/internal/procattr"
	"mcode/internal/providers/loginenv"
)

var _ harness.ExternalSessionCleaner = (*Harness)(nil)

const externalSessionCleanTimeout = 30 * time.Second

// DeleteExternalSession 删除 codex 持久化的历史 rollout 与线程记录。
func (h *Harness) DeleteExternalSession(ctx context.Context, sessionID, _ string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	if _, err := uuid.Parse(sessionID); err != nil {
		return fmt.Errorf("codex: invalid session id %q: %w", sessionID, err)
	}

	h.mu.Lock()
	for _, p := range h.procs {
		if p != nil && p.busy && p.hasCachedThread(sessionID) {
			h.mu.Unlock()
			return fmt.Errorf("codex: session %s is busy", sessionID)
		}
	}
	h.mu.Unlock()

	h.EvictThread(sessionID)

	bin := h.opts.Binary
	if bin == "" {
		bin = "codex"
	}
	if !strings.ContainsAny(bin, "/\\") {
		if resolved, err := loginenv.LookPath(bin); err == nil && resolved != "" {
			bin = resolved
		}
	}

	env := withCodexHomeEnv(loginenv.Environ(), h.opts.CodexHome)
	execFn := h.cleanExec
	if execFn == nil {
		execFn = defaultCodexCleanExec
	}
	out, err := execFn(ctx, bin, env, []string{"delete", "--force", sessionID})
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if isCodexNotFoundError(out, err) {
			return nil
		}
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("codex: delete session %s: %w (%s)", sessionID, err, msg)
		}
		return fmt.Errorf("codex: delete session %s: %w", sessionID, err)
	}
	return nil
}

func withCodexHomeEnv(base []string, codexHome string) []string {
	if codexHome == "" {
		return base
	}
	out := make([]string, 0, len(base)+1)
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if ok && strings.EqualFold(k, "CODEX_HOME") {
			continue
		}
		out = append(out, entry)
	}
	return append(out, "CODEX_HOME="+codexHome)
}

func isCodexNotFoundError(out []byte, err error) bool {
	trimmed := strings.TrimSpace(strings.ToLower(string(out)))
	if trimmed == "error: failed to delete session" || trimmed == "failed to delete session" {
		return true
	}
	combined := trimmed
	if err != nil {
		combined += " " + strings.ToLower(err.Error())
	}
	return strings.Contains(combined, "not found") ||
		strings.Contains(combined, "no rollout found")
}

func defaultCodexCleanExec(ctx context.Context, bin string, env, args []string) ([]byte, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, externalSessionCleanTimeout)
		defer cancel()
	}
	cmd := procattr.HideWindow(exec.CommandContext(ctx, bin, args...))
	cmd.Env = env
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}
