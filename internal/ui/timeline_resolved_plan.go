package mcodeui

import (
	"encoding/json"
	"strings"

	"mcode/internal/locale"
	"mcode/internal/toolview"
)

const planDecisionMessageKind = "plan_decision"

func isPlanDecisionMessage(m Message) bool { return m.Kind == planDecisionMessageKind }

func parsePlanDecisionMessage(m Message) (resolvedPlan, bool) {
	if !isPlanDecisionMessage(m) {
		return resolvedPlan{}, false
	}
	var payload struct {
		RequestID string   `json:"requestID"`
		Plan      string   `json:"plan"`
		Approved  *bool    `json:"approved"`
		Feedback  string   `json:"feedback"`
		Excluded  []string `json:"excluded"`
	}
	if json.Unmarshal([]byte(m.Text), &payload) != nil || strings.TrimSpace(payload.RequestID) == "" || payload.Approved == nil {
		return resolvedPlan{}, false
	}
	plan := resolvedPlan{ID: strings.TrimSpace(payload.RequestID), Plan: payload.Plan, Approved: *payload.Approved, Feedback: payload.Feedback, Excluded: strings.Join(payload.Excluded, "\n"), TurnIndex: m.TurnIndex, TurnID: m.TurnID}
	plan.Time, _ = parseRFC3339Time(m.CreatedAt)
	return plan, true
}

// 消息是持久化后的权威记录，内存条目只填补响应到消息到达之间的空档。
func dropResolvedPlansRecordedInMessages(plans []resolvedPlan, messages []Message) []resolvedPlan {
	if len(plans) == 0 || len(messages) == 0 {
		return plans
	}
	persisted := make(map[string]bool)
	for _, m := range messages {
		if p, ok := parsePlanDecisionMessage(m); ok {
			persisted[p.ID] = true
		}
	}
	if len(persisted) == 0 {
		return plans
	}
	var kept []resolvedPlan
	for _, p := range plans {
		if !persisted[p.ID] {
			kept = append(kept, p)
		}
	}
	return kept
}

// 待批计划放在最后一个回合之后，正文和时间线共用滚动区域。
func attachPendingPlanItems(items []timelineItem, approvals []Approval, threadID string) []timelineItem {
	for _, a := range approvals {
		if a.Kind != ApprovalKindPlan || (a.ThreadID != "" && a.ThreadID != threadID) {
			continue
		}
		items = append(items, timelineItem{kind: timelineItemPendingPlan, id: pendingPlanCardID(a.RequestID), turnIndex: -1,
			resolvedPlan: resolvedPlan{ID: a.RequestID, Plan: a.Detail, TurnID: a.TurnID, TurnIndex: -1}})
	}
	return items
}

func pendingPlanCardID(requestID string) string { return "pending-plan-" + requestID }

func resolvedPlanExport(p resolvedPlan) string {
	status := locale.T("tlPlanRejected")
	if p.Approved {
		status = locale.T("tlPlanApproved")
	}
	text := "## " + status + "\n\n" + p.checklist()
	if !p.Approved && p.Feedback != "" {
		text += "\n\n> " + strings.ReplaceAll(p.Feedback, "\n", "\n> ")
	}
	return text
}

// planDecisionTurnSet 收集已有宿主计划审批卡（plan_decision）的回合号，
// 避免同回合的 exit_plan_mode 再被升级为内部规划交接卡片。
func planDecisionTurnSet(messages []Message) map[int]bool {
	var turns map[int]bool
	for _, m := range messages {
		if _, ok := parsePlanDecisionMessage(m); !ok {
			continue
		}
		if turns == nil {
			turns = make(map[int]bool)
		}
		turns[m.TurnIndex] = true
	}
	return turns
}

type planHandoffKind = toolview.HandoffKind

const (
	planHandoffExit  = toolview.HandoffExit
	planHandoffEnter = toolview.HandoffEnter
)

// parsePlanHandoff 识别裸名 exit_plan_mode（plan 字段）与 enter_plan_mode（reason 字段）。
func parsePlanHandoff(m Message) (planHandoffKind, string, bool) {
	if m.Role != "tool" {
		return "", "", false
	}
	return toolview.PlanHandoff(m.ToolName, m.ToolInput, m.Text, m.ToolStatus)
}

// parsePlanHandoffText 判断工具消息是否为裸名 exit_plan_mode 且携带非空 plan Markdown 正文。
func parsePlanHandoffText(m Message) (string, bool) {
	kind, text, ok := parsePlanHandoff(m)
	if !ok || kind != planHandoffExit {
		return "", false
	}
	return text, true
}

func planHandoffFromMessage(m Message, planDecisionTurns map[int]bool) (planHandoffKind, string, bool) {
	kind, text, ok := parsePlanHandoff(m)
	if !ok {
		return "", "", false
	}
	if kind == planHandoffExit && planDecisionTurns[m.TurnIndex] {
		return "", "", false
	}
	return kind, text, true
}

func isPlanHandoffMessage(m Message, planDecisionTurns map[int]bool) bool {
	_, _, ok := planHandoffFromMessage(m, planDecisionTurns)
	return ok
}
