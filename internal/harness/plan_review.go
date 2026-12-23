package harness

import (
	"context"
	"strings"
)

// ExitPlanModeTool 是引擎自带的计划提交工具名。
const ExitPlanModeTool = "exit_plan_mode"

// ExitPlanModeDescription 是计划提交工具给模型看的说明，pi 的 mcode-gate.ts 须与此一致。
const ExitPlanModeDescription = "Submit your finished plan for the user's approval. In plan mode, call this with the complete markdown plan instead of writing the plan as a reply. Once approved, implementation starts right away."

// PlanReviewer 是 Harness 的可选扩展接口：报告该后端在计划获批时能把用户的说明带回模型。
type PlanReviewer interface {
	ReviewsPlans() bool
}

// PlanVerdict 是用户对一份计划的裁决。
type PlanVerdict struct {
	// Text 是交给模型的工具结果。
	Text string `json:"text"`
	// End 为 true 时结束这一段只读运行：获批后由后端续跑，直接驳回则等用户下一条消息。
	End      bool `json:"end"`
	Approved bool `json:"-"`
	// Note 是获批时附带的说明（用户去掉的项）。
	Note string `json:"-"`
}

// CanSubmitPlan 判断本轮是否给模型计划提交工具。辅助会话无人值守，审批会被自动放行，不能让它自己开始实施。
func (t Turn) CanSubmitPlan() bool {
	interactor, ok := t.Approver.(Interactor)
	return ok && interactor != nil && t.InteractionMode == "plan" && t.PlanExitMode != "" && !t.Transient
}

// AfterPlan 返回计划获批后在同一会话里续跑的轮次：切到用户选的档位，不再重发图片。
func (t Turn) AfterPlan(sessionID, note string) Turn {
	t.Mode, t.InteractionMode, t.PlanExitMode = t.PlanExitMode, "", ""
	t.SessionID, t.Images, t.Attach = sessionID, nil, false
	t.Prompt = "Implement the plan."
	if note != "" {
		t.Prompt += "\n\n" + note
	}
	return t
}

// ReviewPlan 把计划交给用户裁决。返回的请求供调用方在答复写给模型之后回报送达。
func ReviewPlan(ctx context.Context, t Turn, plan string) (ApprovalRequest, PlanVerdict, error) {
	req := ApprovalRequest{
		ToolID: ExitPlanModeTool, ToolName: ExitPlanModeTool,
		Kind: RequestKindPlan, Summary: "Implement this plan", Plan: plan, PlanNotes: true,
	}
	interactor, ok := t.Approver.(Interactor)
	if !ok || !t.CanSubmitPlan() || strings.TrimSpace(plan) == "" {
		return req, PlanVerdict{Text: "exit_plan_mode needs a non-empty plan and only works in plan mode."}, nil
	}
	resp, err := interactor.Interact(ctx, req)
	if err != nil {
		return req, PlanVerdict{Text: "The plan could not be reviewed: " + err.Error(), End: true}, err
	}
	feedback := strings.TrimSpace(resp.Feedback)
	switch {
	case resp.Decision == DecisionAllow:
		return req, PlanVerdict{Text: "The user approved the plan.", End: true, Approved: true, Note: feedback}, nil
	case feedback == "" || resp.AutoDenied:
		return req, PlanVerdict{Text: strings.TrimSpace("The user rejected the plan. " + feedback), End: true}, nil
	default:
		return req, PlanVerdict{Text: "The user rejected the plan. Feedback: " + feedback + "\n\nRevise the plan and call exit_plan_mode again."}, nil
	}
}
