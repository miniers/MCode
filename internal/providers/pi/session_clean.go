package pi

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"mcode/internal/harness"
)

var _ harness.ExternalSessionCleaner = (*Harness)(nil)

// DeleteExternalSession 删除 Pi 持久化的历史会话文件，并在目录变空时删除其父目录。
func (h *Harness) DeleteExternalSession(_ context.Context, sessionID, _ string) error {
	raw := strings.TrimSpace(sessionID)
	if raw == "" {
		return nil
	}
	cleanPath := filepath.Clean(raw)
	if !filepath.IsAbs(cleanPath) || !strings.HasSuffix(cleanPath, ".jsonl") {
		return fmt.Errorf("pi: invalid session path %q", sessionID)
	}

	sessionsRoot := filepath.Clean(filepath.Join(ConfigDir(nil, ""), "sessions"))
	if !pathWithinRoot(sessionsRoot, cleanPath) {
		return fmt.Errorf("pi: session path %q outside %s", sessionID, sessionsRoot)
	}

	parentDir := filepath.Dir(cleanPath)
	realRoot, rootErr := filepath.EvalSymlinks(sessionsRoot)
	if rootErr != nil {
		if errors.Is(rootErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("pi: resolve sessions root %s: %w", sessionsRoot, rootErr)
	}
	realParent, parentErr := filepath.EvalSymlinks(parentDir)
	if parentErr != nil {
		if errors.Is(parentErr, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("pi: resolve session dir %s: %w", parentDir, parentErr)
	}
	if !pathWithinRoot(realRoot, filepath.Join(realParent, filepath.Base(cleanPath))) {
		return fmt.Errorf("pi: session path %q escapes %s", sessionID, sessionsRoot)
	}

	var victims []*proc
	h.mu.Lock()
	for _, r := range h.runs {
		if r != nil && (r.sessionID == raw || r.sessionID == cleanPath) {
			h.mu.Unlock()
			return fmt.Errorf("pi: session %s is running", cleanPath)
		}
	}
	for tid, p := range h.procs {
		if p == nil {
			continue
		}
		p.mu.Lock()
		matched := p.sessionID == raw || p.sessionID == cleanPath
		busy := p.busy
		p.mu.Unlock()
		if !matched {
			continue
		}
		if busy {
			h.mu.Unlock()
			return fmt.Errorf("pi: session %s is busy", cleanPath)
		}
		delete(h.procs, tid)
		victims = append(victims, p)
	}
	h.mu.Unlock()

	for _, p := range victims {
		p.closeAndWait()
	}

	if err := os.Remove(cleanPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("pi: remove session %s: %w", cleanPath, err)
	}
	if realParent != realRoot {
		_ = os.Remove(realParent)
	}
	return nil
}

func pathWithinRoot(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	return rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}
