package pi

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPiDeleteExternalSession(t *testing.T) {
	t.Run("空与越界路径校验", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("PI_CODING_AGENT_DIR", agentDir)
		sessionsRoot := filepath.Join(agentDir, "sessions")
		if err := os.MkdirAll(sessionsRoot, 0o755); err != nil {
			t.Fatal(err)
		}

		outside := filepath.Join(t.TempDir(), "evil.jsonl")
		if err := os.WriteFile(outside, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		if err := h.DeleteExternalSession(context.Background(), " ", ""); err != nil {
			t.Fatalf("空路径应返回 nil: %v", err)
		}
		for _, bad := range []string{
			"relative.jsonl",
			filepath.Join(sessionsRoot, "a", "not-jsonl.txt"),
			filepath.Join(sessionsRoot, "a", "..", "..", "escape.jsonl"),
			outside,
		} {
			if err := h.DeleteExternalSession(context.Background(), bad, ""); err == nil {
				t.Fatalf("非法路径 %q 应报错", bad)
			}
		}
		if _, err := os.Stat(outside); err != nil {
			t.Fatalf("越界文件不应被删: %v", err)
		}
	})

	t.Run("删除文件并在目录变空时删除父目录", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("PI_CODING_AGENT_DIR", agentDir)
		sessionsRoot := filepath.Join(agentDir, "sessions")
		wtDir := filepath.Join(sessionsRoot, "--tmp-wt-1--")
		if err := os.MkdirAll(wtDir, 0o755); err != nil {
			t.Fatal(err)
		}
		f1 := filepath.Join(wtDir, "s1.jsonl")
		f2 := filepath.Join(wtDir, "s2.jsonl")
		if err := os.WriteFile(f1, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f2, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		if err := h.DeleteExternalSession(context.Background(), f1, ""); err != nil {
			t.Fatalf("删除 f1 失败: %v", err)
		}
		if _, err := os.Stat(f1); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("f1 应已删除: %v", err)
		}
		if _, err := os.Stat(wtDir); err != nil {
			t.Fatalf("目录非空时不应删除父目录: %v", err)
		}

		if err := h.DeleteExternalSession(context.Background(), f2, ""); err != nil {
			t.Fatalf("删除 f2 失败: %v", err)
		}
		if _, err := os.Stat(wtDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("最后一个文件删除后空父目录应被清理: %v", err)
		}
		if _, err := os.Stat(sessionsRoot); err != nil {
			t.Fatalf("sessions 根目录不应被删: %v", err)
		}

		// 幂等重复调用
		if err := h.DeleteExternalSession(context.Background(), f2, ""); err != nil {
			t.Fatalf("文件不存在应幂等返回 nil: %v", err)
		}
	})

	t.Run("正在运行的会话拒绝删除", func(t *testing.T) {
		agentDir := t.TempDir()
		t.Setenv("PI_CODING_AGENT_DIR", agentDir)
		sessionsRoot := filepath.Join(agentDir, "sessions")
		dir := filepath.Join(sessionsRoot, "proj")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		target := filepath.Join(dir, "live.jsonl")
		if err := os.WriteFile(target, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		h.runs = append(h.runs, &activeRun{sessionID: target})
		err := h.DeleteExternalSession(context.Background(), target, "")
		if err == nil || !strings.Contains(err.Error(), "running") {
			t.Fatalf("运行中的会话应拒绝清理, got=%v", err)
		}
		if _, statErr := os.Stat(target); statErr != nil {
			t.Fatalf("拒绝删除后目标文件应保留: %v", statErr)
		}
	})
}
