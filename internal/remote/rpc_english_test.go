package remote

import (
	"context"
	"errors"
	"testing"
	"time"

	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
)

func TestRPCErrorsEnglish(t *testing.T) {
	t.Cleanup(func() {
		locale.SetLocaleFunc(func() string { return "zh-Hans" })
	})

	runLocaleChecks := func(t *testing.T, tag string, want map[string]string) {
		t.Helper()
		locale.SetLocaleFunc(func() string { return tag })

		hub := NewStreamHub(StreamHubOptions{})
		backend := NewMemoryBackend(hub)
		defer backend.Close()
		d := NewDispatcher(&fakeAuth{}, backend)
		conn := &fakeConn{info: ClientInfo{Authenticated: true, DeviceID: "dev-1"}}
		ctx := context.Background()

		// 1. Dispatcher threads.splitSession -> 线程不存在
		resp := d.handleSingle(ctx, conn, []byte(`{"jsonrpc":"2.0","id":1,"method":"threads.splitSession","params":{"threadID":"11111111-1111-4111-8111-111111111111"}}`))
		if resp == nil || resp.Error == nil {
			t.Fatalf("%s: expected error response for threads.splitSession", tag)
		}
		if resp.Error.Message != want["splitNotFound"] {
			t.Fatalf("%s: threads.splitSession error = %q, want %q", tag, resp.Error.Message, want["splitNotFound"])
		}

		// 2. Dispatcher swarm.tiers.get -> 编排服务不可用
		resp = d.handleSingle(ctx, conn, []byte(`{"jsonrpc":"2.0","id":2,"method":"swarm.tiers.get"}`))
		if resp == nil || resp.Error == nil {
			t.Fatalf("%s: expected error response for swarm.tiers.get", tag)
		}
		if resp.Error.Message != want["swarmUnavailable"] {
			t.Fatalf("%s: swarm.tiers.get error = %q, want %q", tag, resp.Error.Message, want["swarmUnavailable"])
		}

		// 3. AttachmentsUpload -> 附件名称无效
		if _, err := backend.AttachmentsUpload(ctx, wire.AttachmentsUploadParams{Name: "   ", Data: "YQ=="}); err == nil {
			t.Fatalf("%s: expected error for empty attachment name", tag)
		} else {
			var rpcErr *wire.RPCError
			if !errors.As(err, &rpcErr) || rpcErr.Message != want["invalidAttachmentName"] {
				t.Fatalf("%s: AttachmentsUpload error = %v, want RPCError message %q", tag, err, want["invalidAttachmentName"])
			}
		}

		// 4. GitState without git runner -> 未启用 git
		backend.SetGitRunner(nil)
		if _, err := backend.GitState(ctx, "11111111-1111-4111-8111-111111111111"); err == nil {
			t.Fatalf("%s: expected error for GitState without git", tag)
		} else if err.Error() != want["gitNotEnabled"] {
			t.Fatalf("%s: GitState error = %q, want %q", tag, err.Error(), want["gitNotEnabled"])
		}

		// 6. bootAskNotice -> 重启失效卡片提示
		if got := bootAskNotice("command", "Run tests"); got != want["bootAsk"] {
			t.Fatalf("%s: bootAskNotice = %q, want %q", tag, got, want["bootAsk"])
		}

		// 7. withdrawNoticeText -> 撤卡提示
		if got := withdrawNoticeText(withdrawArchive); got != want["withdrawArchive"] {
			t.Fatalf("%s: withdrawNoticeText = %q, want %q", tag, got, want["withdrawArchive"])
		}

		// 8. contextCompactedText -> 压缩边界行
		if got := contextCompactedText(120000, 12000); got != want["compacted"] {
			t.Fatalf("%s: contextCompactedText = %q, want %q", tag, got, want["compacted"])
		}

		// 9. sessionRotationNotice -> 换新会话提示
		if got := sessionRotationNotice(SessionRotationInfo{Idle: 2 * time.Hour, ContextTokens: 130000}); got != want["rotation"] {
			t.Fatalf("%s: sessionRotationNotice = %q, want %q", tag, got, want["rotation"])
		}

		// 10. requestOptions -> 计划审批按钮文案
		opts := requestOptions(harness.RequestKindPlan, harness.ApprovalRequest{})
		if len(opts) < 2 || opts[0].Title != want["approvePlan"] || opts[1].Title != want["rejectPlan"] {
			t.Fatalf("%s: requestOptions(plan) = %+v", tag, opts)
		}

		// 11. normalizeProjectScripts -> 脚本名称不能为空
		if _, err := normalizeProjectScripts([]ProjectScript{{Name: ""}}); err == nil {
			t.Fatalf("%s: expected error for empty script name", tag)
		} else if err.Error() != want["scriptNameRequired"] {
			t.Fatalf("%s: normalizeProjectScripts error = %q, want %q", tag, err.Error(), want["scriptNameRequired"])
		}
	}

	t.Run("en", func(t *testing.T) {
		runLocaleChecks(t, "en", map[string]string{
			"splitNotFound":         "Thread not found",
			"swarmUnavailable":      "Swarm service unavailable",
			"invalidAttachmentName": "Invalid attachment name",
			"gitNotEnabled":         "Git is not enabled",
			"cloneScheme":           "Only https:// or git@ Git URLs are supported",
			"bootAsk":               "A previous \"Command\" request (Run tests) expired when the host restarted and was not delivered.",
			"withdrawArchive":       "Withdrew pending approval (chat archived)",
			"compacted":             "Context compacted · 120k → 12k",
			"rotation":              "Started new session: Idle 2 hr, Context 130k",
			"approvePlan":           "Approve Plan",
			"rejectPlan":            "Reject",
			"scriptNameRequired":    "Script name cannot be empty",
		})
	})

	t.Run("zh-Hans", func(t *testing.T) {
		runLocaleChecks(t, "zh-Hans", map[string]string{
			"splitNotFound":         "线程不存在",
			"swarmUnavailable":      "编排服务不可用",
			"invalidAttachmentName": "附件名称无效",
			"gitNotEnabled":         "未启用 git",
			"cloneScheme":           "只支持 https:// 或 git@ 形式的 Git 地址",
			"bootAsk":               "上次有一个「命令」请求（Run tests）在宿主重启时失效，没有送达。",
			"withdrawArchive":       "已撤回等待中的审批（会话已归档）",
			"compacted":             "已压缩上下文 · 120k → 12k",
			"rotation":              "已换新会话：空闲 2 小时，上下文 13 万",
			"approvePlan":           "批准计划",
			"rejectPlan":            "驳回",
			"scriptNameRequired":    "脚本名称不能为空",
		})
	})
}
