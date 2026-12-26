package toolview

import (
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Todo 是待办清单中的一项，Status 取 pending、in_progress、completed、skipped、failed。
type Todo struct {
	Text   string
	Status string
}

// todoTextKeys 是待办项正文的候选字段名；plan 类工具用 step，todos 类用 content。
var todoTextKeys = []string{"content", "step", "text", "task", "title"}

// ParseTodos 解析 TodoWrite / update_plan / update_steps 这类工具的输入 JSON（含 todos、plan 或 steps 数组，
// 每项有 content/step/title 与 status），返回待办项列表；不是待办工具时 ok 为 false。
func ParseTodos(input string) ([]Todo, bool) {
	start := strings.IndexByte(input, '{')
	if start < 0 {
		return nil, false
	}
	var payload struct {
		Todos []map[string]any `json:"todos"`
		Plan  []map[string]any `json:"plan"`
		Steps []map[string]any `json:"steps"`
	}
	if err := json.NewDecoder(strings.NewReader(input[start:])).Decode(&payload); err != nil {
		return nil, false
	}
	raw := payload.Todos
	if len(raw) == 0 {
		raw = payload.Plan
	}
	if len(raw) == 0 {
		raw = payload.Steps
	}
	if len(raw) == 0 {
		return nil, false
	}

	items := make([]Todo, 0, len(raw))
	for _, entry := range raw {
		text := firstTodoText(entry)
		if strings.TrimSpace(text) == "" {
			continue
		}
		status := "pending"
		if s, ok := entry["status"].(string); ok {
			status = NormalizeTodoStatus(s)
		}
		items = append(items, Todo{Text: text, Status: status})
	}
	if len(items) == 0 {
		return nil, false
	}
	return items, true
}

// Todos 从一条工具消息里解析待办清单：优先结构化输入，拿不到（旧消息或输入被截断）时回退到正文。
func Todos(input, text string) ([]Todo, bool) {
	if input != "" {
		if items, ok := ParseTodos(input); ok {
			return items, true
		}
	}
	return ParseTodos(text)
}

// firstTodoText 取待办项第一个非空的正文字段。
func firstTodoText(entry map[string]any) string {
	for _, key := range todoTextKeys {
		if v, ok := entry[key].(string); ok && strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// NormalizeTodoStatus 把待办状态归一到 pending / in_progress / completed / skipped / failed。
func NormalizeTodoStatus(status string) string {
	s := strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(status)))
	switch s {
	case "completed", "complete", "done", "finished":
		return "completed"
	case "in_progress", "inprogress", "active", "running", "doing":
		return "in_progress"
	case "skipped", "skip":
		return "skipped"
	case "failed", "fail", "error":
		return "failed"
	default:
		return "pending"
	}
}

// TodoDone 判断待办状态是否已完结（已完成或已跳过均计入进度并允许进度条收起）。
func TodoDone(status string) bool {
	return status == "completed" || status == "skipped"
}

// CurrentTodo 返回当前项下标：依次取首个 in_progress、首个 pending、首个 failed；全部完结时返回 -1。
func CurrentTodo(items []Todo) int {
	for i, it := range items {
		if it.Status == "in_progress" {
			return i
		}
	}
	for i, it := range items {
		if it.Status == "pending" {
			return i
		}
	}
	for i, it := range items {
		if it.Status == "failed" {
			return i
		}
	}
	return -1
}

var taskIDPattern = regexp.MustCompile(`Task #([0-9]+)`)

// IsTaskTool 判断是否为 Claude 的任务工具，它每次只报一条，清单要跨消息累计。
func IsTaskTool(name string) bool {
	return strings.EqualFold(name, "TaskCreate") || strings.EqualFold(name, "TaskUpdate")
}

// Tasks 累计 Claude 的 TaskCreate / TaskUpdate。
type Tasks struct {
	Items []Todo
	// Started 是各条任务最近一次标为进行中的消息下标，不在进行中为 -1。
	Started []int
	ids     []string
	created int
}

// Add 记入一条工具消息，不是任务工具时返回 false。msgIdx 是该消息的下标。
func (a *Tasks) Add(name, rawInput, output string, msgIdx int) bool {
	if !IsTaskTool(name) {
		return false
	}
	var input struct {
		TaskID  string  `json:"taskId"`
		Subject *string `json:"subject"`
		Status  string  `json:"status"`
	}
	if json.Unmarshal([]byte(rawInput), &input) != nil {
		return true
	}
	if strings.EqualFold(name, "TaskCreate") {
		a.created++
		id := strconv.Itoa(a.created)
		if _, result, ok := strings.Cut(output, "\n"); ok {
			if match := taskIDPattern.FindStringSubmatch(result); match != nil {
				id = match[1]
			}
		}
		text := ""
		if input.Subject != nil {
			text = *input.Subject
		}
		a.ids = append(a.ids, id)
		a.Items = append(a.Items, Todo{Text: text, Status: "pending"})
		a.Started = append(a.Started, -1)
		return true
	}
	j := slices.Index(a.ids, input.TaskID)
	if j < 0 {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(input.Status), "deleted") {
		a.ids = slices.Delete(a.ids, j, j+1)
		a.Items = slices.Delete(a.Items, j, j+1)
		a.Started = slices.Delete(a.Started, j, j+1)
		return true
	}
	if input.Subject != nil {
		a.Items[j].Text = *input.Subject
	}
	if input.Status != "" {
		a.Items[j].Status = NormalizeTodoStatus(input.Status)
		a.Started[j] = -1
		if a.Items[j].Status == "in_progress" {
			a.Started[j] = msgIdx
		}
	}
	return true
}
