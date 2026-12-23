package pi

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"mcode/internal/harness"
)

// 计划获批后在同一会话里用用户选的档位续跑，说明写进提示词，两段用量合并，送达信号只报一次。
func TestPlanApprovedContinuesInSameSession(t *testing.T) {
	fake := newResidentFake(t)
	gatePath := t.TempDir() + "/gate.json"
	h := fake.harness(t, Options{IdleTTL: time.Minute, GatePath: gatePath})
	approver := &recordingInteractor{response: harness.ApprovalResponse{Decision: harness.DecisionAllow, Feedback: "Do not do: 改图标"}}
	events, _ := runResidentTurn(t, h, harness.Turn{
		ThreadID: "plan", Prompt: "submit-plan", WorkDir: t.TempDir(), Mode: harness.ModeReadOnly,
		InteractionMode: "plan", PlanExitMode: harness.ModeFullAccess, Approver: approver,
	})
	if text := eventTexts(events); !strings.Contains(text, "reply:Implement the plan.\n\nDo not do: 改图标") {
		t.Fatalf("没有续跑实施：%q", text)
	}
	accepted, usage := 0, int64(0)
	for _, event := range events {
		switch event.Type {
		case harness.EventTurnAccepted:
			accepted++
		case harness.EventUsage:
			usage = event.Usage.InputTokens
		}
	}
	if accepted != 1 || usage != 20 {
		t.Fatalf("accepted=%d usage=%d", accepted, usage)
	}
	raw, err := os.ReadFile(gatePath)
	if err != nil {
		t.Fatal(err)
	}
	var state gateState
	if err := json.Unmarshal(raw, &state); err != nil || state.InteractionMode != "build" || state.RuntimeMode != "fullAccess" || state.PlanReview {
		t.Fatalf("续跑没有切换门禁：%+v err=%v", state, err)
	}
	answer := fake.request(t, "extension_ui_response")
	if value, _ := answer["value"].(string); !strings.Contains(value, `"end":true`) {
		t.Fatalf("计划应答不对：%v", answer)
	}
}

// 驳回后不续跑。
func TestPlanRejectedStops(t *testing.T) {
	fake := newResidentFake(t)
	h := fake.harness(t, Options{})
	events, _ := runResidentTurn(t, h, harness.Turn{
		Prompt: "submit-plan", WorkDir: t.TempDir(), Mode: harness.ModeReadOnly, InteractionMode: "plan",
		PlanExitMode: harness.ModeFullAccess, Approver: &recordingInteractor{response: harness.ApprovalResponse{Decision: harness.DecisionDeny}},
	})
	if text := eventTexts(events); strings.Contains(text, "Implement the plan.") {
		t.Fatalf("驳回后不应实施：%q", text)
	}
}
