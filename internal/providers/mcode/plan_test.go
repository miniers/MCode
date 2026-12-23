package mcode

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mcode/internal/agent/llm"
	"mcode/internal/harness"
)

type planInteractor struct {
	responses []harness.ApprovalResponse
	requests  []harness.ApprovalRequest
}

func (a *planInteractor) Approve(context.Context, harness.ApprovalRequest) (harness.Decision, error) {
	return harness.DecisionDeny, nil
}

func (a *planInteractor) Interact(_ context.Context, req harness.ApprovalRequest) (harness.ApprovalResponse, error) {
	a.requests = append(a.requests, req)
	resp := a.responses[0]
	a.responses = a.responses[1:]
	return resp, nil
}

func hasTool(req llm.Request, name string) bool {
	for _, tool := range req.Tools {
		if tool.Name == name {
			return true
		}
	}
	return false
}

func lastText(req llm.Request) string {
	raw, _ := json.Marshal(req.Messages[len(req.Messages)-1])
	return string(raw)
}

// 计划先被带意见驳回、改稿后获批：同一会话里换成用户选的档位续跑，去掉的项写进续跑提示词，用量累计。
func TestPlanReviewedThenImplemented(t *testing.T) {
	first, last := toolCall("exit_plan_mode", "p1", `{"plan":"# 初稿"}`), answer()
	first.Usage, last.Usage = llm.Usage{Input: 10}, llm.Usage{Input: 20}
	client := &fakeClient{responses: []*llm.Response{first, toolCall("exit_plan_mode", "p2", `{"plan":"# 二稿"}`), last}}
	approver := &planInteractor{responses: []harness.ApprovalResponse{
		{Decision: harness.DecisionDeny, Feedback: "先补测试"},
		{Decision: harness.DecisionAllow, Feedback: "Do not do: 改图标"},
	}}
	var usage *harness.Usage
	err := harnessFor(client, Options{StoreDir: t.TempDir()}).Run(context.Background(), harness.Turn{
		ThreadID: "plan", Prompt: "plan it", WorkDir: t.TempDir(), Mode: harness.ModeReadOnly,
		InteractionMode: "plan", PlanExitMode: harness.ModeFullAccess, Approver: approver,
	}, func(event harness.Event) {
		if event.Type == harness.EventUsage {
			usage = event.Usage
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(client.requests) != 3 || len(approver.requests) != 2 {
		t.Fatalf("requests=%d approvals=%d", len(client.requests), len(approver.requests))
	}
	if req := approver.requests[1]; req.Kind != harness.RequestKindPlan || req.Plan != "# 二稿" || !req.PlanNotes {
		t.Fatalf("计划审批请求不对：%+v", req)
	}
	if got := lastText(client.requests[1]); !strings.Contains(got, "先补测试") {
		t.Fatalf("驳回意见没有交给模型：%s", got)
	}
	plan, build := client.requests[0], client.requests[2]
	if !hasTool(plan, "exit_plan_mode") || !strings.Contains(plan.System, "Plan mode is on") || !strings.Contains(plan.System, "exit_plan_mode tool") {
		t.Fatal("计划段应提供并说明 exit_plan_mode")
	}
	if hasTool(build, "exit_plan_mode") || strings.Contains(build.System, "Plan mode is on") || strings.Contains(build.System, "Read-only mode") {
		t.Fatal("获批后仍是只读计划段")
	}
	if got := lastText(build); !strings.Contains(got, "Implement the plan.") || !strings.Contains(got, "改图标") {
		t.Fatalf("续跑提示词不对：%s", got)
	}
	if usage == nil || usage.InputTokens != 30 {
		t.Fatalf("用量应累计两段：%+v", usage)
	}
}

// 直接驳回就停下；子代理没有提交工具，否则审批会被自动放行。
func TestPlanRejectedStopsAndSubagentsCannotSubmit(t *testing.T) {
	turn := harness.Turn{ThreadID: "plan", Prompt: "plan it", WorkDir: t.TempDir(), Mode: harness.ModeReadOnly, InteractionMode: "plan", PlanExitMode: harness.ModeFullAccess}
	client := &fakeClient{responses: []*llm.Response{toolCall("exit_plan_mode", "p1", `{"plan":"# 初稿"}`)}}
	turn.Approver = &planInteractor{responses: []harness.ApprovalResponse{{Decision: harness.DecisionDeny}}}
	if err := harnessFor(client, Options{}).Run(context.Background(), turn, nil); err != nil || len(client.requests) != 1 {
		t.Fatalf("err=%v requests=%d", err, len(client.requests))
	}

	client = &fakeClient{responses: []*llm.Response{answer()}}
	turn.Transient = true
	if err := harnessFor(client, Options{}).Run(context.Background(), turn, nil); err != nil || hasTool(client.requests[0], "exit_plan_mode") {
		t.Fatalf("子代理不应拿到 exit_plan_mode，err=%v", err)
	}
}
