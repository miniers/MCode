package remote

import (
	"mcode/internal/remote/wire"
	"mcode/internal/toolview"
)

// fillToolViews 给发往远程客户端的工具消息写上识别结果，客户端不再自己解析工具名与输入。
// msgs 必须是副本，不得与会话内存共用底层数组。调用方不得持有 b.mu。
func (b *MemoryBackend) fillToolViews(threadID string, msgs []wire.ThreadMessage) {
	tasks := make(map[string]*wire.ToolView)
	for i := range msgs {
		m := &msgs[i]
		if m.Role != "tool" && derefString(m.Kind) != "tool" {
			continue
		}
		name, input, status := derefString(m.ToolName), derefString(m.ToolInput), derefString(m.ToolStatus)
		view := &wire.ToolView{
			Category: string(toolview.Classify(toolview.Name(name, m.Text))),
			Blocked:  toolview.Blocked(status, m.Text),
			Failed:   toolview.Failed(status, m.Text),
		}
		if toolview.IsTaskTool(name) {
			tasks[m.ID] = view
		} else if items, ok := toolview.Todos(input, m.Text); ok {
			view.Todo = wireTodoPlan(items)
		}
		if kind, text, ok := toolview.PlanHandoff(name, input, m.Text, status); ok {
			view.Handoff = &wire.PlanHandoff{Kind: string(kind), Title: toolview.HandoffTitle(kind, text), Text: text}
		}
		m.Tool = view
	}
	if len(tasks) == 0 {
		return
	}

	// Claude 的任务工具每次只报一条，清单要从整段会话累计到该条消息为止。
	b.mu.Lock()
	defer b.mu.Unlock()
	td, ok := b.threads[threadID]
	if !ok {
		return
	}
	var plan toolview.Tasks
	for i, m := range td.messages {
		if plan.Add(derefString(m.ToolName), derefString(m.ToolInput), m.Text, i) && tasks[m.ID] != nil {
			tasks[m.ID].Todo = wireTodoPlan(plan.Items)
		}
	}
}

func wireTodoPlan(items []toolview.Todo) *wire.TodoPlan {
	if len(items) == 0 {
		return nil
	}
	plan := &wire.TodoPlan{Items: make([]wire.TodoItem, len(items))}
	for i, item := range items {
		plan.Items[i] = wire.TodoItem{Text: item.Text, Status: item.Status}
		if toolview.TodoDone(item.Status) {
			plan.Done++
		}
	}
	if i := toolview.CurrentTodo(items); i >= 0 {
		plan.Current = items[i].Text
	}
	return plan
}
