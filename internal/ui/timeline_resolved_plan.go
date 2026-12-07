package mcodeui

import (
	"encoding/json"
	"strings"

	"mcode/internal/locale"
)

const planDecisionMessageKind = "plan_decision"

func isPlanDecisionMessage(m Message) bool { return m.Kind == planDecisionMessageKind }

func parsePlanDecisionMessage(m Message) (resolvedPlan, bool) {
	if !isPlanDecisionMessage(m) {
		return resolvedPlan{}, false
	}
	var payload struct {
		RequestID string `json:"requestID"`
		Plan      string `json:"plan"`
		Approved  *bool  `json:"approved"`
		Feedback  string `json:"feedback"`
	}
	if json.Unmarshal([]byte(m.Text), &payload) != nil || strings.TrimSpace(payload.RequestID) == "" || payload.Approved == nil {
		return resolvedPlan{}, false
	}
	plan := resolvedPlan{ID: strings.TrimSpace(payload.RequestID), Plan: payload.Plan, Approved: *payload.Approved, Feedback: payload.Feedback, TurnIndex: m.TurnIndex, TurnID: m.TurnID}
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
	text := "## " + status + "\n\n" + p.Plan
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

// parsePlanHandoffText 判断工具消息是否为裸名 exit_plan_mode 且携带非空 plan Markdown 正文。
func parsePlanHandoffText(m Message) (string, bool) {
	if m.Role != "tool" || strings.TrimSpace(toolMessageName(m)) != "exit_plan_mode" {
		return "", false
	}
	if isToolFailed(m) || isToolBlockedByHook(m) {
		return "", false
	}
	if plan := decodePlanFieldFromJSON(m.ToolInput); plan != "" {
		return plan, true
	}
	if start := strings.IndexByte(m.Text, '{'); start >= 0 {
		if plan := decodePlanFieldFromJSON(m.Text[start:]); plan != "" {
			return plan, true
		}
	}
	return "", false
}

func decodePlanFieldFromJSON(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var payload struct {
		Plan string `json:"plan"`
	}
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&payload); err != nil {
		return ""
	}
	return strings.TrimSpace(payload.Plan)
}

func planHandoffFromMessage(m Message, planDecisionTurns map[int]bool) (string, bool) {
	if planDecisionTurns[m.TurnIndex] {
		return "", false
	}
	return parsePlanHandoffText(m)
}

func isPlanHandoffMessage(m Message, planDecisionTurns map[int]bool) bool {
	_, ok := planHandoffFromMessage(m, planDecisionTurns)
	return ok
}

// planHandoffTitle 从交接计划正文提取单行标题：跳过代码围栏，取第一条非空行，
// 剥掉一至三级 ATX 标题标记或常见列表/引用前缀并整理空白。
func planHandoffTitle(plan string) string {
	var fence byte
	var fenceLen int
	for _, raw := range strings.Split(strings.ReplaceAll(plan, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		var isFence bool
		if fence, fenceLen, isFence = advanceFence(line, fence, fenceLen); isFence {
			continue
		}
		if fence != 0 || line == "" {
			continue
		}
		n := len(line) - len(strings.TrimLeft(line, "#"))
		if n >= 1 && n <= 3 && n < len(line) && (line[n] == ' ' || line[n] == '\t') {
			title := strings.TrimSpace(line[n:])
			end := strings.TrimRight(title, "#")
			if len(end) < len(title) && (end == "" || strings.HasSuffix(end, " ") || strings.HasSuffix(end, "\t")) {
				title = strings.TrimSpace(end)
			}
			if cleaned := strings.Join(strings.Fields(title), " "); cleaned != "" {
				return cleaned
			}
			continue
		}
		for {
			trimmed := strings.TrimSpace(line)
			switch {
			case strings.HasPrefix(trimmed, "- "), strings.HasPrefix(trimmed, "* "), strings.HasPrefix(trimmed, "> "):
				line = trimmed[2:]
				continue
			}
			line = trimmed
			break
		}
		if line == "-" || line == "*" || line == ">" {
			continue
		}
		if cleaned := strings.Join(strings.Fields(line), " "); cleaned != "" {
			return cleaned
		}
	}
	return ""
}
