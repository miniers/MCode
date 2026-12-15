package codex

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"mcode/internal/harness"
)

func TestCodexDeleteExternalSession(t *testing.T) {
	t.Run("空与非法 UUID 校验", func(t *testing.T) {
		called := false
		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			called = true
			return nil, nil
		}
		if err := h.DeleteExternalSession(context.Background(), "", ""); err != nil {
			t.Fatalf("空 sessionID 应返回 nil: %v", err)
		}
		if err := h.DeleteExternalSession(context.Background(), "not-a-uuid", ""); err == nil {
			t.Fatal("非法 UUID 必须报错")
		}
		if called {
			t.Fatal("校验阶段不应触发外部命令")
		}
	})

	t.Run("busy 常驻进程持有会话时拒绝清理", func(t *testing.T) {
		sid := "11111111-1111-4111-8111-111111111111"
		called := false
		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			called = true
			return nil, nil
		}
		h.procs = []*residentProcess{{
			busy:          true,
			cachedThreads: map[string]harness.PermissionMode{sid: harness.ModeAuto},
		}}

		err := h.DeleteExternalSession(context.Background(), sid, "")
		if err == nil || !strings.Contains(err.Error(), "busy") {
			t.Fatalf("busy 进程持有会话应报错跳过, got=%v", err)
		}
		if called {
			t.Fatal("busy 时不应调用 codex delete")
		}
	})

	t.Run("先驱逐空闲常驻进程再执行删除并注入 CODEX_HOME", func(t *testing.T) {
		sid := "22222222-2222-4222-8222-222222222222"
		h := New(Options{Binary: "/usr/local/bin/codex", CodexHome: "/tmp/codex-acc"})
		proc := &residentProcess{
			deadCh:        make(chan struct{}),
			cachedThreads: map[string]harness.PermissionMode{sid: harness.ModeAuto},
		}
		h.procs = []*residentProcess{proc}

		var gotBin string
		var gotArgs, gotEnv []string
		h.cleanExec = func(_ context.Context, bin string, env, args []string) ([]byte, error) {
			gotBin = bin
			gotEnv = env
			gotArgs = append([]string(nil), args...)
			if len(h.procs) != 0 {
				t.Fatalf("调用 codex delete 前应已驱逐空闲常驻进程, procs=%d", len(h.procs))
			}
			return []byte("Deleted session " + sid + "."), nil
		}

		if err := h.DeleteExternalSession(context.Background(), sid, ""); err != nil {
			t.Fatalf("DeleteExternalSession 失败: %v", err)
		}
		if gotBin != "/usr/local/bin/codex" {
			t.Fatalf("bin = %q, want /usr/local/bin/codex", gotBin)
		}
		if !slices.Equal(gotArgs, []string{"delete", "--force", sid}) {
			t.Fatalf("args = %v", gotArgs)
		}
		if !slices.Contains(gotEnv, "CODEX_HOME=/tmp/codex-acc") {
			t.Fatalf("缺少 CODEX_HOME: %v", gotEnv)
		}
	})

	t.Run("会话不存在报错幂等返回 nil 且真实报错向上透传", func(t *testing.T) {
		sid := "33333333-3333-4333-8333-333333333333"
		h := New(Options{})
		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			return []byte("Error: failed to delete session"), errors.New("exit status 1")
		}
		if err := h.DeleteExternalSession(context.Background(), sid, ""); err != nil {
			t.Fatalf("会话不存在应幂等返回 nil: %v", err)
		}

		h.cleanExec = func(context.Context, string, []string, []string) ([]byte, error) {
			return []byte("database is locked"), errors.New("exit status 1")
		}
		err := h.DeleteExternalSession(context.Background(), sid, "")
		if err == nil || !strings.Contains(err.Error(), "database is locked") {
			t.Fatalf("非不存在错误应返回, got=%v", err)
		}
	})
}
