package claude

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClaudeDeleteExternalSession(t *testing.T) {
	t.Run("空与非法 sessionID 校验", func(t *testing.T) {
		h := New(Options{})
		if err := h.DeleteExternalSession(context.Background(), " ", ""); err != nil {
			t.Fatalf("空 sessionID 应返回 nil: %v", err)
		}
		for _, bad := range []string{"../etc/passwd", "a/b", "a..b", "bad id"} {
			if err := h.DeleteExternalSession(context.Background(), bad, ""); err == nil {
				t.Fatalf("非法 sessionID %q 应报错", bad)
			}
		}
	})

	t.Run("删除目标 jsonl 与同名目录并保留同目录其他会话", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)

		origActive := sessionActive
		sessionActive = func(string) bool { return false }
		t.Cleanup(func() { sessionActive = origActive })

		sid := "sess-123_abc"
		other := "sess-keep"
		projDir := filepath.Join(cfgDir, "projects", "-Users-test-proj")
		if err := os.MkdirAll(filepath.Join(projDir, sid, "subagents"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projDir, sid+".jsonl"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projDir, sid, "subagents", "a.jsonl"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(projDir, other+".jsonl"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		if err := h.DeleteExternalSession(context.Background(), sid, ""); err != nil {
			t.Fatalf("DeleteExternalSession 失败: %v", err)
		}
		if _, err := os.Stat(filepath.Join(projDir, sid+".jsonl")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("目标 jsonl 应已删除: %v", err)
		}
		if _, err := os.Stat(filepath.Join(projDir, sid)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("目标会话子目录应已删除: %v", err)
		}
		if _, err := os.Stat(filepath.Join(projDir, other+".jsonl")); err != nil {
			t.Fatalf("其他会话文件不应被删: %v", err)
		}

		// 幂等重复调用
		if err := h.DeleteExternalSession(context.Background(), sid, ""); err != nil {
			t.Fatalf("重复清理应幂等返回 nil: %v", err)
		}
	})

	t.Run("常驻进程 busy 或 sessions 存活时拒绝删除", func(t *testing.T) {
		cfgDir := t.TempDir()
		t.Setenv("CLAUDE_CONFIG_DIR", cfgDir)

		origActive := sessionActive
		sessionActive = func(string) bool { return false }
		t.Cleanup(func() { sessionActive = origActive })

		sid := "sess-active-1"
		projDir := filepath.Join(cfgDir, "projects", "p1")
		if err := os.MkdirAll(projDir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(projDir, sid+".jsonl")
		if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		h.residents["t1"] = &residentProc{sessionID: sid, busy: true}
		err := h.DeleteExternalSession(context.Background(), sid, "")
		if err == nil || !strings.Contains(err.Error(), "active") {
			t.Fatalf("busy 常驻会话应拒绝清理, got=%v", err)
		}

		// 清空内存进程，写入模拟活跃 PID 文件（用当前进程父 PID 保证存活且 != Getpid）
		delete(h.residents, "t1")
		sessDir := filepath.Join(cfgDir, "sessions")
		if err := os.MkdirAll(sessDir, 0o755); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(map[string]any{"pid": os.Getppid(), "sessionId": sid})
		if err := os.WriteFile(filepath.Join(sessDir, "ppid.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		err = h.DeleteExternalSession(context.Background(), sid, "")
		if err == nil || !strings.Contains(err.Error(), "active") {
			t.Fatalf("存在存活进程登记文件时应拒绝清理, got=%v", err)
		}
		if _, statErr := os.Stat(target); statErr != nil {
			t.Fatalf("拒绝删除后目标文件应保留: %v", statErr)
		}
	})
}
