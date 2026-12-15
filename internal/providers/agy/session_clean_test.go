package agy

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type cleanAccountTestRouter struct {
	homeByAccount map[string]string
}

func (r *cleanAccountTestRouter) Route(string, string, []string) (string, []string, []string, error) {
	return "", nil, nil, nil
}

func (r *cleanAccountTestRouter) RouteExplicit(string, string, string) ([]string, []string, error) {
	return nil, nil, nil
}

func (r *cleanAccountTestRouter) Bind(string, string) {}

func (r *cleanAccountTestRouter) MarkLimited(string, string, time.Time) bool { return true }

func (r *cleanAccountTestRouter) ResumeAccountHome(_, _, explicitAccountID string) string {
	return r.homeByAccount[explicitAccountID]
}

func TestAgyDeleteExternalSession(t *testing.T) {
	t.Run("空与非法 sessionID 校验", func(t *testing.T) {
		called := false
		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			called = true
			return nil, nil
		}
		if err := h.DeleteExternalSession(context.Background(), "   ", ""); err != nil {
			t.Fatalf("空 sessionID 应直接返回 nil: %v", err)
		}
		if err := h.DeleteExternalSession(context.Background(), "../bad-id", ""); err == nil {
			t.Fatal("非法 sessionID 必须报错")
		}
		if called {
			t.Fatal("校验阶段不应触发外部命令")
		}
	})

	t.Run("文件不存在时不调 CLI 幂等返回 nil", func(t *testing.T) {
		home := t.TempDir()
		origHome := userHomeDir
		userHomeDir = func() (string, error) { return home, nil }
		t.Cleanup(func() { userHomeDir = origHome })

		called := false
		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			called = true
			return nil, nil
		}
		sid := "11111111-1111-4111-8111-111111111111"
		if err := h.DeleteExternalSession(context.Background(), sid, ""); err != nil {
			t.Fatalf("文件不存在应幂等返回 nil: %v", err)
		}
		if called {
			t.Fatal("本地无会话文件时不应调用 agy CLI")
		}
	})

	t.Run("系统账号删除 conversations 并补删 brain 目录", func(t *testing.T) {
		home := t.TempDir()
		origHome := userHomeDir
		userHomeDir = func() (string, error) { return home, nil }
		t.Cleanup(func() { userHomeDir = origHome })

		sid := "22222222-2222-4222-8222-222222222222"
		cliDir := filepath.Join(home, ".gemini", "antigravity-cli")
		convDB := filepath.Join(cliDir, "conversations", sid+".db")
		brainFile := filepath.Join(cliDir, "brain", sid, "note.txt")
		if err := os.MkdirAll(filepath.Dir(convDB), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(brainFile), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(convDB, []byte("db"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(brainFile, []byte("brain"), 0o600); err != nil {
			t.Fatal(err)
		}

		var gotArgs []string
		h := New(Options{Binary: "/usr/local/bin/agy"})
		h.cleanExec = func(_ context.Context, bin string, _ []string, args []string) ([]byte, error) {
			if bin != "/usr/local/bin/agy" {
				t.Fatalf("binary = %q, want /usr/local/bin/agy", bin)
			}
			gotArgs = append([]string(nil), args...)
			_ = os.Remove(convDB)
			return []byte("Deleted 1 conversation(s)."), nil
		}

		if err := h.DeleteExternalSession(context.Background(), sid, "system"); err != nil {
			t.Fatalf("DeleteExternalSession 失败: %v", err)
		}
		wantArgs := []string{"conversations", "clean", "--yes", sid}
		if !slices.Equal(gotArgs, wantArgs) {
			t.Fatalf("args = %v, want %v", gotArgs, wantArgs)
		}
		if _, err := os.Stat(filepath.Join(cliDir, "brain", sid)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("brain 目录应被删除: %v", err)
		}
	})

	t.Run("隔离账号注入 HOME 与 ANTIGRAVITY_GEMINI_DIR 并容忍 not found", func(t *testing.T) {
		accHome := t.TempDir()
		sid := "33333333-3333-4333-8333-333333333333"
		cliDir := filepath.Join(accHome, ".gemini", "antigravity-cli")
		convDB := filepath.Join(cliDir, "conversations", sid+".db")
		brainDir := filepath.Join(cliDir, "brain", sid)
		if err := os.MkdirAll(filepath.Dir(convDB), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(brainDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(convDB, []byte("db"), 0o600); err != nil {
			t.Fatal(err)
		}

		var gotEnv []string
		h := New(Options{
			Router: &cleanAccountTestRouter{homeByAccount: map[string]string{"acc-1": accHome}},
		})
		h.cleanExec = func(_ context.Context, _ string, env, _ []string) ([]byte, error) {
			gotEnv = env
			return []byte(`Error: conversation "` + sid + `" not found`), errors.New("exit status 1")
		}

		if err := h.DeleteExternalSession(context.Background(), sid, "acc-1"); err != nil {
			t.Fatalf("not found 应幂等返回 nil: %v", err)
		}
		if !slices.Contains(gotEnv, "HOME="+accHome) {
			t.Fatalf("缺少隔离 HOME: %v", gotEnv)
		}
		wantGemini := "ANTIGRAVITY_GEMINI_DIR=" + filepath.Join(accHome, ".gemini")
		if !slices.Contains(gotEnv, wantGemini) {
			t.Fatalf("缺少隔离 ANTIGRAVITY_GEMINI_DIR: %v", gotEnv)
		}
		if _, err := os.Stat(brainDir); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("brain 目录应被删除: %v", err)
		}
	})

	t.Run("非 not found 命令错误向上返回", func(t *testing.T) {
		home := t.TempDir()
		origHome := userHomeDir
		userHomeDir = func() (string, error) { return home, nil }
		t.Cleanup(func() { userHomeDir = origHome })

		sid := "44444444-4444-4444-8444-444444444444"
		convDB := filepath.Join(home, ".gemini", "antigravity-cli", "conversations", sid+".db")
		if err := os.MkdirAll(filepath.Dir(convDB), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(convDB, []byte("db"), 0o600); err != nil {
			t.Fatal(err)
		}

		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			return []byte("permission denied"), errors.New("exit status 2")
		}
		err := h.DeleteExternalSession(context.Background(), sid, "")
		if err == nil || !strings.Contains(err.Error(), "permission denied") {
			t.Fatalf("应返回真实命令错误, got=%v", err)
		}
	})
}
