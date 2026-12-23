package mcp

import (
	"context"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExitPlanModeTool(t *testing.T) {
	t.Parallel()
	srv, st, projDir := setupTestMCP(t)
	registerThread(t, st, "thread-1", "proj-test-1")

	if threadToolNames(t, srv, "thread-1")[exitPlanModeToolName] {
		t.Fatal("未设置 PlanExitHooks 时不应列出 exit_plan_mode")
	}
	if text, isError := callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# 计划"}); !isError || !strings.Contains(text, "Unknown tool") {
		t.Fatalf("未注入钩子时调用应报错, got isError=%v text=%q", isError, text)
	}

	usable := false
	var gotThread, gotPlan string
	var retStatus PlanExitStatus
	var retFeedback string
	var retErr error

	srv.SetPlanExit(&PlanExitHooks{
		Usable: func(threadID string) bool {
			return usable && threadID == "thread-1"
		},
		ExitPlanMode: func(_ context.Context, threadID, plan string) (PlanExitStatus, string, error) {
			gotThread = threadID
			gotPlan = plan
			return retStatus, retFeedback, retErr
		},
	})

	if threadToolNames(t, srv, "thread-1")[exitPlanModeToolName] {
		t.Fatal("PlanExitUsable 为假时 tools/list 不应包含 exit_plan_mode")
	}
	if text, isError := callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# 计划"}); !isError || !strings.Contains(text, "Unknown tool") {
		t.Fatalf("PlanExitUsable 为假时调用应报错, got isError=%v text=%q", isError, text)
	}

	usable = true
	if !threadToolNames(t, srv, "thread-1")[exitPlanModeToolName] {
		t.Fatal("PlanExitUsable 为真时 tools/list 应包含 exit_plan_mode")
	}

	// 共享端点无会话作用域，不应列出也不应允许调用。
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	status, res := postRPC(t, ts.URL+"/mcp", srv.Token(), projDir, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"})
	if status != 200 {
		t.Fatalf("共享端点 tools/list 状态码异常: %d", status)
	}
	tools, _ := res["result"].(map[string]any)["tools"].([]any)
	for _, item := range tools {
		if name, _ := item.(map[string]any)["name"].(string); name == exitPlanModeToolName {
			t.Fatal("共享端点不应列出 exit_plan_mode")
		}
	}

	// 批准返回固定英文指令。
	retStatus = PlanExitApproved
	retFeedback = ""
	retErr = nil
	text, isError := callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1\nDo X"})
	if isError {
		t.Fatalf("批准调用不应报错: %s", text)
	}
	if gotThread != "thread-1" || gotPlan != "# Step 1\nDo X" {
		t.Fatalf("回调参数异常: thread=%q plan=%q", gotThread, gotPlan)
	}
	wantApproved := "The user approved the plan. Plan mode is off; implement the plan now."
	if text != wantApproved {
		t.Fatalf("批准返回文本 = %q, want %q", text, wantApproved)
	}

	// 只批准一部分时把去掉的项带给模型。
	retFeedback = "Do not do: icons"
	if text, _ = callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1"}); text != wantApproved+"\n\n"+retFeedback {
		t.Fatalf("部分批准返回文本 = %q", text)
	}

	// 用户尚未应答时返回非错误文本提示继续等待。
	retStatus = PlanExitPending
	retFeedback = ""
	text, isError = callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1"})
	if isError {
		t.Fatalf("pending 不应返回错误结果: %s", text)
	}
	wantPending := "The user has not answered yet. Call exit_plan_mode again with the same plan to keep waiting. Do not start implementing until it is approved."
	if text != wantPending {
		t.Fatalf("pending 返回文本 = %q, want %q", text, wantPending)
	}

	// 带反馈驳回返回非错误结果及反馈文本。
	retStatus = PlanExitRejected
	retFeedback = "Add unit tests first."
	text, isError = callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1"})
	if isError {
		t.Fatalf("驳回不应返回错误结果: %s", text)
	}
	wantRejected := "The user rejected the plan. Feedback: Add unit tests first. Revise the plan and call exit_plan_mode again."
	if text != wantRejected {
		t.Fatalf("带反馈驳回返回文本 = %q, want %q", text, wantRejected)
	}

	// 无反馈驳回。
	retFeedback = ""
	text, isError = callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1"})
	if isError {
		t.Fatalf("无反馈驳回不应返回错误结果: %s", text)
	}
	wantRejectedNoFB := "The user rejected the plan. Revise the plan and call exit_plan_mode again."
	if text != wantRejectedNoFB {
		t.Fatalf("无反馈驳回返回文本 = %q, want %q", text, wantRejectedNoFB)
	}

	// 回调返回 error 时转为工具错误。
	retErr = errors.New("boom")
	if text, isError := callThreadTool(t, srv, "thread-1", exitPlanModeToolName, map[string]any{"plan": "# Step 1"}); !isError || !strings.Contains(text, "boom") {
		t.Fatalf("钩子报错应返回工具错误, got isError=%v text=%q", isError, text)
	}

	// 非写工具判定：plan 模式下允许自动放行。
	if !ReadOnlyTool("mcp__mcode__"+exitPlanModeToolName, nil) {
		t.Fatal("exit_plan_mode 应标为非写工具")
	}
}
