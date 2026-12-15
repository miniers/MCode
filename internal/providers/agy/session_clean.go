package agy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"

	"mcode/internal/harness"
	"mcode/internal/procattr"
	"mcode/internal/providers/loginenv"
)

var _ harness.ExternalSessionCleaner = (*Harness)(nil)

const externalSessionCleanTimeout = 30 * time.Second

type accountHomeResolver interface {
	ResumeAccountHome(sessionID, threadID, explicitAccountID string) string
}

// DeleteExternalSession 删除 agy 持久化的历史会话库与对应 brain 目录。
func (h *Harness) DeleteExternalSession(ctx context.Context, sessionID, account string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	if _, err := uuid.Parse(sessionID); err != nil {
		return fmt.Errorf("agy: invalid session id %q: %w", sessionID, err)
	}

	var accountHome string
	if resolver, ok := h.opts.Router.(accountHomeResolver); ok {
		accountHome = strings.TrimSpace(resolver.ResumeAccountHome(sessionID, "", account))
	}
	baseHome := accountHome
	if baseHome == "" {
		var err error
		baseHome, err = userHomeDir()
		if err != nil || strings.TrimSpace(baseHome) == "" {
			return fmt.Errorf("agy: resolve home directory: %w", err)
		}
	}

	geminiDir := filepath.Join(baseHome, ".gemini")
	cliDir := filepath.Join(geminiDir, "antigravity-cli")
	convDB := filepath.Join(cliDir, "conversations", sessionID+".db")
	acpConvDB := filepath.Join(geminiDir, "antigravity-acp", "conversations", sessionID+".db")
	brainDir := filepath.Join(cliDir, "brain", sessionID)

	convCLIExists, err := cleanPathExists(convDB)
	if err != nil {
		return err
	}
	convACPExists, err := cleanPathExists(acpConvDB)
	if err != nil {
		return err
	}
	brainExists, err := cleanPathExists(brainDir)
	if err != nil {
		return err
	}
	if !convCLIExists && !convACPExists && !brainExists {
		return nil
	}

	if convCLIExists || convACPExists {
		env := loginenv.Environ()
		if accountHome != "" {
			env = isolatedAccountCleanEnv(env, accountHome, geminiDir)
		}
		execFn := h.cleanExec
		if execFn == nil {
			execFn = defaultAgyCleanExec
		}
		bin := lookupBinary(h.opts.Binary)
		out, execErr := execFn(ctx, bin, env, []string{"conversations", "clean", "--yes", sessionID})
		if execErr != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return ctxErr
			}
			if !isAgyNotFoundError(out, execErr) {
				msg := strings.TrimSpace(string(out))
				if msg != "" {
					return fmt.Errorf("agy: clean conversation %s: %w (%s)", sessionID, execErr, msg)
				}
				return fmt.Errorf("agy: clean conversation %s: %w", sessionID, execErr)
			}
		}
	}

	if brainExists {
		if err := os.RemoveAll(brainDir); err != nil {
			return fmt.Errorf("agy: remove brain dir %s: %w", brainDir, err)
		}
	}
	return nil
}

func cleanPathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return false, fmt.Errorf("agy: stat %s: %w", path, err)
}

func isolatedAccountCleanEnv(base []string, accountHome, geminiDir string) []string {
	out := make([]string, 0, len(base)+4)
	for _, entry := range base {
		k, _, ok := strings.Cut(entry, "=")
		if ok && (strings.EqualFold(k, "HOME") || strings.EqualFold(k, "USERPROFILE") || strings.EqualFold(k, "ANTIGRAVITY_GEMINI_DIR")) {
			continue
		}
		out = append(out, entry)
	}
	out = append(out, "HOME="+accountHome, "ANTIGRAVITY_GEMINI_DIR="+geminiDir)
	if runtime.GOOS == "windows" {
		out = append(out, "USERPROFILE="+accountHome)
	}
	return out
}

func isAgyNotFoundError(out []byte, err error) bool {
	if strings.Contains(strings.ToLower(string(out)), "not found") {
		return true
	}
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "not found")
}

func defaultAgyCleanExec(ctx context.Context, bin string, env, args []string) ([]byte, error) {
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
