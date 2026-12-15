package claude

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"mcode/internal/harness"
)

var _ harness.ExternalSessionCleaner = (*Harness)(nil)

// DeleteExternalSession 删除 Claude Code 在 projects 目录下持久化的历史会话文件与同名附件目录。
func (h *Harness) DeleteExternalSession(_ context.Context, sessionID, _ string) error {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return nil
	}
	if !isValidClaudeSessionID(sessionID) {
		return fmt.Errorf("claude: invalid session id %q", sessionID)
	}

	var victims []*residentProc
	h.mu.Lock()
	for tid, p := range h.residents {
		if p == nil {
			continue
		}
		p.mu.Lock()
		matched := p.sessionID == sessionID
		active := p.busy || p.bgTasks > 0
		p.mu.Unlock()
		if !matched {
			continue
		}
		if active {
			h.mu.Unlock()
			return fmt.Errorf("claude: session %s is active", sessionID)
		}
		delete(h.residents, tid)
		victims = append(victims, p)
	}
	h.mu.Unlock()

	for _, p := range victims {
		h.closeResident(p)
	}

	home, homeErr := os.UserHomeDir()
	cfgDir := configDirectory()
	if sessionActive(sessionID) {
		return fmt.Errorf("claude: session %s is active in another process", sessionID)
	}
	if cfgDir != "" && (homeErr != nil || filepath.Clean(cfgDir) != filepath.Join(home, ".claude")) {
		if claudeSessionActiveInDir(cfgDir, sessionID) {
			return fmt.Errorf("claude: session %s is active in another process", sessionID)
		}
	}

	baseDir := cfgDir
	if baseDir == "" {
		if homeErr != nil || strings.TrimSpace(home) == "" {
			return fmt.Errorf("claude: resolve home directory: %w", homeErr)
		}
		baseDir = filepath.Join(home, ".claude")
	}

	projectsDir := filepath.Join(baseDir, "projects")
	entries, err := os.ReadDir(projectsDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("claude: read projects dir %s: %w", projectsDir, err)
	}

	var firstErr error
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		projDir := filepath.Join(projectsDir, entry.Name())
		jsonlPath := filepath.Join(projDir, sessionID+".jsonl")
		if err := os.Remove(jsonlPath); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
			firstErr = fmt.Errorf("claude: remove session file %s: %w", jsonlPath, err)
		}
		subDir := filepath.Join(projDir, sessionID)
		if err := os.RemoveAll(subDir); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("claude: remove session dir %s: %w", subDir, err)
		}
	}
	return firstErr
}

func isValidClaudeSessionID(id string) bool {
	if id == "" {
		return false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

func claudeSessionActiveInDir(cfgDir, sessionID string) bool {
	files, _ := filepath.Glob(filepath.Join(cfgDir, "sessions", "*.json"))
	for _, p := range files {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var s struct {
			PID       int    `json:"pid"`
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(data, &s) == nil && s.SessionID == sessionID && s.PID > 0 && s.PID != os.Getpid() && claudeProcessAlive(s.PID) {
			return true
		}
	}
	return false
}

func claudeProcessAlive(pid int) bool {
	p, err := os.FindProcess(pid)
	if err != nil {
		return false
	}
	if runtime.GOOS == "windows" {
		return true
	}
	return p.Signal(syscall.Signal(0)) == nil
}
