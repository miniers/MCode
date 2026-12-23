package remote

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"mcode/internal/harness"
	"mcode/internal/remote/wire"
)

func planDecisionMessages(t *testing.T, backend *MemoryBackend, threadID string) []wire.ThreadMessage {
	t.Helper()
	page, err := backend.ThreadHistory(context.Background(), wire.HistoryParams{ThreadID: threadID})
	if err != nil {
		t.Fatalf("ThreadHistory failed: %v", err)
	}
	var out []wire.ThreadMessage
	for _, m := range page.Messages {
		if m.Kind != nil && *m.Kind == ThreadMessageKindPlanDecision {
			out = append(out, m)
		}
	}
	return out
}

func decodePlanDecision(t *testing.T, msg wire.ThreadMessage) planDecisionRecord {
	t.Helper()
	var record planDecisionRecord
	if err := json.Unmarshal([]byte(msg.Text), &record); err != nil {
		t.Fatalf("计划裁决正文不是合法 JSON: %v (%s)", err, msg.Text)
	}
	return record
}

func TestPlanDecisionMessageApproved(t *testing.T) {
	threadID := "00000000-0000-0000-0000-000000000095"
	backend, req, resultCh := startInteract(t, threadID, "00000000-0000-0000-0000-000000000815", harness.ApprovalRequest{
		ToolName: "ExitPlanMode",
		Kind:     harness.RequestKindPlan,
		Plan:     "# 计划\n1. 实现功能",
	})
	allow := "allow"
	if _, err := backend.RespondRequest(context.Background(), wire.RequestsRespondParams{
		ThreadID: threadID, TurnID: req.TurnID, RunID: req.RunID, RequestID: req.RequestID, OptionID: &allow,
	}); err != nil {
		t.Fatalf("RespondRequest failed: %v", err)
	}
	waitInteract(t, resultCh)

	msgs := planDecisionMessages(t, backend, threadID)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 plan_decision message, got %d", len(msgs))
	}
	record := decodePlanDecision(t, msgs[0])
	if record.RequestID != req.RequestID || record.Plan != "# 计划\n1. 实现功能" {
		t.Errorf("unexpected plan record: %+v", record)
	}
	if !record.Approved || record.Feedback != "" {
		t.Errorf("unexpected approval result: %+v", record)
	}
}

func TestPlanDecisionMessageRejectedWithFeedback(t *testing.T) {
	threadID := "00000000-0000-0000-0000-000000000096"
	backend, req, resultCh := startInteract(t, threadID, "00000000-0000-0000-0000-000000000816", harness.ApprovalRequest{
		ToolName: "ExitPlanMode",
		Kind:     harness.RequestKindPlan,
		Plan:     "# 计划",
	})
	deny := "deny"
	if _, err := backend.RespondRequest(context.Background(), wire.RequestsRespondParams{
		ThreadID: threadID, TurnID: req.TurnID, RunID: req.RunID, RequestID: req.RequestID,
		OptionID: &deny, Answers: json.RawMessage(`{"feedback":["  请先补测试  "]}`),
	}); err != nil {
		t.Fatalf("RespondRequest failed: %v", err)
	}
	waitInteract(t, resultCh)

	msgs := planDecisionMessages(t, backend, threadID)
	if len(msgs) != 1 {
		t.Fatalf("expected 1 plan_decision message, got %d", len(msgs))
	}
	record := decodePlanDecision(t, msgs[0])
	if record.Approved || record.Feedback != "请先补测试" {
		t.Errorf("unexpected rejection result: %+v", record)
	}
}

func TestPlanDecisionMessageWrittenOnce(t *testing.T) {
	threadID := "00000000-0000-0000-0000-000000000097"
	backend, req, resultCh := startInteract(t, threadID, "00000000-0000-0000-0000-000000000817", harness.ApprovalRequest{
		ToolName: "ExitPlanMode", Kind: harness.RequestKindPlan, Plan: "# 计划",
	})
	allow := "allow"
	if _, err := backend.RespondRequest(context.Background(), wire.RequestsRespondParams{
		ThreadID: threadID, RunID: req.RunID, RequestID: req.RequestID, OptionID: &allow,
	}); err != nil {
		t.Fatalf("RespondRequest failed: %v", err)
	}
	waitInteract(t, resultCh)

	backend.appendPlanDecision(threadID, req, allow, nil)
	if msgs := planDecisionMessages(t, backend, threadID); len(msgs) != 1 {
		t.Fatalf("expected exactly 1 plan_decision message, got %d", len(msgs))
	}
}

// 只批准一部分：去掉的项必须是计划里的「- [x] 」项，写进交给模型的说明与历史记录。
func TestPlanPartialApproval(t *testing.T) {
	plan := "# 计划\n\n- [x] 改文案\n- [x] 改图标\r\n- [ ] 手动验证"
	respond := func(backend *MemoryBackend, threadID string, req wire.RemoteRequest, option, answers string) error {
		_, err := backend.RespondRequest(context.Background(), wire.RequestsRespondParams{
			ThreadID: threadID, RunID: req.RunID, RequestID: req.RequestID, OptionID: &option, Answers: json.RawMessage(answers),
		})
		return err
	}

	threadID := "00000000-0000-0000-0000-000000000098"
	backend, req, resultCh := startInteract(t, threadID, "00000000-0000-0000-0000-000000000818", harness.ApprovalRequest{
		ToolName: "ExitPlanMode", Kind: harness.RequestKindPlan, Plan: plan, PlanNotes: true,
	})
	if !req.PartialApproval {
		t.Fatal("能带回说明的计划应允许只批准一部分")
	}
	for _, bad := range []string{`{"excluded":[]}`, `{"excluded":["手动验证"]}`, `{"excluded":["不存在"]}`, `{"excluded":["改图标"],"feedback":["x"]}`, `{"other":["改图标"]}`} {
		if err := respond(backend, threadID, req, "allow", bad); err == nil {
			t.Fatalf("非法答复 %s 应被拒绝", bad)
		}
	}
	if err := respond(backend, threadID, req, "allow", `{"excluded":["改图标"]}`); err != nil {
		t.Fatal(err)
	}
	r := waitInteract(t, resultCh)
	if r.resp.Decision != harness.DecisionAllow || !strings.Contains(r.resp.Feedback, "- 改图标") || strings.Contains(r.resp.Feedback, "改文案") {
		t.Fatalf("去掉的项没有交给 provider：%+v", r.resp)
	}
	record := decodePlanDecision(t, planDecisionMessages(t, backend, threadID)[0])
	if !record.Approved || len(record.Excluded) != 1 || record.Excluded[0] != "改图标" {
		t.Fatalf("历史记录缺少去掉的项：%+v", record)
	}

	threadID = "00000000-0000-0000-0000-000000000099"
	backend, req, resultCh = startInteract(t, threadID, "00000000-0000-0000-0000-000000000819", harness.ApprovalRequest{
		ToolName: "ExitPlanMode", Kind: harness.RequestKindPlan, Plan: plan,
	})
	if req.PartialApproval || respond(backend, threadID, req, "allow", `{"excluded":["改图标"]}`) == nil {
		t.Fatal("带不回说明的 provider 不能只批准一部分")
	}
	if err := respond(backend, threadID, req, "deny", `{"feedback":["重写"]}`); err != nil {
		t.Fatal(err)
	}
	waitInteract(t, resultCh)
}
