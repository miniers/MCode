package toolview

import (
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// HandoffKind 是规划阶段卡的类型。
type HandoffKind string

const (
	HandoffExit  HandoffKind = "exit"  // exit_plan_mode：规划交接
	HandoffEnter HandoffKind = "enter" // enter_plan_mode：规划复审
)

// PlanHandoff 识别裸名 exit_plan_mode（plan 字段）与 enter_plan_mode（reason 字段）。
func PlanHandoff(name, input, text, status string) (HandoffKind, string, bool) {
	var kind HandoffKind
	var field string
	switch strings.TrimSpace(Name(name, text)) {
	case "exit_plan_mode":
		kind, field = HandoffExit, "plan"
	case "enter_plan_mode":
		kind, field = HandoffEnter, "reason"
	default:
		return "", "", false
	}
	if Failed(status, text) || Blocked(status, text) {
		return "", "", false
	}
	if body := decodeJSONStringField(input, field); body != "" {
		return kind, body, true
	}
	if start := strings.IndexByte(text, '{'); start >= 0 {
		if body := decodeJSONStringField(text[start:], field); body != "" {
			return kind, body, true
		}
	}
	return "", "", false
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

// cleanPlanLines 按行提取跳过代码围栏与空行后的单行标题文本；stripOrdered 控制是否一并剥离有序列表前缀。
func cleanPlanLines(body string, stripOrdered bool) []string {
	var fence byte
	var fenceLen int
	var lines []string
	for _, raw := range strings.Split(strings.ReplaceAll(body, "\r\n", "\n"), "\n") {
		line := strings.TrimSpace(raw)
		var isFence bool
		if fence, fenceLen, isFence = AdvanceFence(line, fence, fenceLen); isFence {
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
				if rest, ok := TrimOrderedListPrefix(trimmed); ok {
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

// HandoffTitle 为阶段卡生成单行摘要标题：规划交接沿用首行提取，
// 规划复审额外剥离「状态汇报：」引导前缀并合并短小节冒号行。
func HandoffTitle(kind HandoffKind, body string) string {
	if kind != HandoffEnter {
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

// AdvanceFence 更新 ``` / ~~~ 代码围栏状态，并报告当前行是否为围栏开关行。
func AdvanceFence(trimmed string, fence byte, fenceLen int) (newFence byte, newLen int, isFence bool) {
	if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
		marker := trimmed[0]
		n := len(trimmed) - len(strings.TrimLeft(trimmed, string(marker)))
		if fence == 0 {
			return marker, n, true
		}
		if marker == fence && n >= fenceLen && strings.TrimSpace(trimmed[n:]) == "" {
			return 0, 0, true
		}
		return fence, fenceLen, true
	}
	return fence, fenceLen, false
}

// TrimOrderedListPrefix 去掉行首的数字序号前缀（如 "1. "、"12. "）。
func TrimOrderedListPrefix(s string) (string, bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(s) || s[i] != '.' || s[i+1] != ' ' {
		return "", false
	}
	return s[i+2:], true
}
