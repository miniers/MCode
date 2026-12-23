package mcodeui

import (
	"encoding/json"
	"strings"
	"unicode/utf8"

	"mcode/internal/locale"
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

type planHandoffKind uint8

const (
	planHandoffExit  planHandoffKind = iota // exit_plan_mode：规划交接
	planHandoffEnter                        // enter_plan_mode：规划复审
)

// parsePlanHandoff 识别裸名 exit_plan_mode（plan 字段）与 enter_plan_mode（reason 字段）。
func parsePlanHandoff(m Message) (planHandoffKind, string, bool) {
	if m.Role != "tool" || isToolFailed(m) || isToolBlockedByHook(m) {
		return 0, "", false
	}
	var kind planHandoffKind
	var field string
	switch strings.TrimSpace(toolMessageName(m)) {
	case "exit_plan_mode":
		kind, field = planHandoffExit, "plan"
	case "enter_plan_mode":
		kind, field = planHandoffEnter, "reason"
	default:
		return 0, "", false
	}
	if text := decodeJSONStringField(m.ToolInput, field); text != "" {
		return kind, text, true
	}
	if start := strings.IndexByte(m.Text, '{'); start >= 0 {
		if text := decodeJSONStringField(m.Text[start:], field); text != "" {
			return kind, text, true
		}
	}
	return 0, "", false
}

// parsePlanHandoffText 判断工具消息是否为裸名 exit_plan_mode 且携带非空 plan Markdown 正文。
func parsePlanHandoffText(m Message) (string, bool) {
	kind, text, ok := parsePlanHandoff(m)
	if !ok || kind != planHandoffExit {
		return "", false
	}
	return text, true
}

func decodeJSONStringField(raw, field string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	var payload map[string]any
	if err := json.NewDecoder(strings.NewReader(raw)).Decode(&payload); err != nil || payload == nil {
		return ""
	}
	text, ok := payload[field].(string)
	if !ok {
		return ""
	}
	return strings.TrimSpace(text)
}

func planHandoffFromMessage(m Message, planDecisionTurns map[int]bool) (planHandoffKind, string, bool) {
	kind, text, ok := parsePlanHandoff(m)
	if !ok {
		return 0, "", false
	}
	if kind == planHandoffExit && planDecisionTurns[m.TurnIndex] {
		return 0, "", false
	}
	return kind, text, true
}

func isPlanHandoffMessage(m Message, planDecisionTurns map[int]bool) bool {
	_, _, ok := planHandoffFromMessage(m, planDecisionTurns)
	return ok
}

// cleanPlanLines 按行提取跳过代码围栏与空行后的单行标题文本；stripOrdered 控制是否一并剥离有序列表前缀。
func cleanPlanLines(body string, stripOrdered bool) []string {
	var fence byte
	var fenceLen int
	var lines []string
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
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
				lines = append(lines, cleaned)
			}
			continue
		}
		for {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") || strings.HasPrefix(trimmed, "> ") {
				line = trimmed[2:]
				continue
			}
			if stripOrdered {
				if rest, ok := trimOrderedListPrefix(trimmed); ok {
					line = rest
					continue
				}
			}
			line = trimmed
			break
		}
		if line == "-" || line == "*" || line == ">" {
			continue
		}
		if cleaned := strings.Join(strings.Fields(line), " "); cleaned != "" {
			lines = append(lines, cleaned)
		}
	}
	return lines
}

// stripPlanReviewLeadPrefix 剥离行首的汇报引导前缀（如「状态汇报：」「Status report:」）。
func stripPlanReviewLeadPrefix(line string) (rest string, matched bool) {
	lower := strings.ToLower(line)
	for _, prefix := range []string{"状态汇报", "status report", "progress report"} {
		if !strings.HasPrefix(lower, prefix) {
			continue
		}
		after := line[len(prefix):]
		if after != "" && after[0] != ' ' && after[0] != '\t' && after[0] != ':' && !strings.HasPrefix(after, "：") {
			continue
		}
		after = strings.TrimLeft(after, " \t")
		if strings.HasPrefix(after, ":") {
			after = after[1:]
		} else if strings.HasPrefix(after, "：") {
			after = after[len("："):]
		}
		return strings.TrimSpace(after), true
	}
	return line, false
}

// planHandoffTitleForKind 为阶段卡生成单行摘要标题：规划交接沿用首行提取，
// 规划复审额外剥离「状态汇报：」引导前缀并合并短小节冒号行。
func planHandoffTitleForKind(kind planHandoffKind, body string) string {
	if kind != planHandoffEnter {
		return planHandoffTitle(body)
	}
	lines := cleanPlanLines(body, true)
	if len(lines) == 0 {
		return ""
	}
	if rest, ok := stripPlanReviewLeadPrefix(lines[0]); ok {
		if rest != "" {
			lines[0] = rest
		} else if len(lines) > 1 {
			lines = lines[1:]
		} else {
			return strings.TrimSpace(strings.TrimRight(lines[0], ":："))
		}
	}
	head := lines[0]
	if len(lines) > 1 && utf8.RuneCountInString(head) <= 12 && (strings.HasSuffix(head, ":") || strings.HasSuffix(head, "：")) {
		next := strings.TrimSpace(strings.TrimRight(lines[1], ":："))
		if next != "" {
			if strings.HasSuffix(head, ":") {
				head = head + " " + next
			} else {
				head = head + next
			}
		}
	}
	return strings.TrimSpace(strings.TrimRight(head, ":："))
}

// planHandoffTitle 从交接计划正文提取单行标题：跳过代码围栏，取第一条非空行，
// 剥掉一至三级 ATX 标题标记或常见列表/引用前缀并整理空白。
func planHandoffTitle(plan string) string {
	lines := cleanPlanLines(plan, false)
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
