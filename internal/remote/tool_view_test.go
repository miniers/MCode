package remote

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"mcode/internal/remote/wire"
)

// eventConn 记录收到的流式事件。
type eventConn struct {
	fakeConn
	events []wire.ThreadEvent
}

func (c *eventConn) Notify(method string, params any) error {
	if ev, ok := params.(wire.ThreadEvent); ok {
		c.events = append(c.events, ev)
	}
	return nil
}

// 远程客户端从历史接口与流式事件拿到的工具消息都带识别结果；Claude 任务清单按整段会话累计，
// 会话内存里的消息不受影响。
func TestToolViewsFilledForRemoteClients(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()
	b := NewMemoryBackend(hub)
	defer b.Close()
	id := newUUID()
	tool := func(msgID, name, input, status, text string) wire.ThreadMessage {
		return wire.ThreadMessage{ID: msgID, Role: "tool", ToolName: &name, ToolInput: &input, ToolStatus: &status, Text: text, CreatedAt: "2026-12-26T00:00:00Z"}
	}
	last := tool("update", "TaskUpdate", `{"taskId":"1","status":"completed"}`, "completed", "")
	msgs := []wire.ThreadMessage{
		{ID: "ask", Role: "user", Text: "开始", CreatedAt: "2026-12-26T00:00:00Z"},
		tool("bash", "mcp__x__Run_Command", `{"command":"ls"}`, "failed", "err"),
		tool("hook", "WebFetch", `{}`, "failed", "改道\nPreToolUse:WebFetch hook error: use ctx"),
		tool("todo", "TodoWrite", `{"todos":[{"content":"一","status":"done"},{"content":"二","status":"in_progress"}]}`, "completed", ""),
		tool("plan", "exit_plan_mode", `{"plan":"# 计划\n- 第一步"}`, "completed", ""),
		tool("create1", "TaskCreate", `{"subject":"甲"}`, "completed", ""),
		tool("create2", "TaskCreate", `{"subject":"乙"}`, "completed", ""),
		last,
	}
	b.AddThread(wire.ThreadSummary{ID: id, Title: "t"}, msgs)

	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "threads.history", "params": map[string]any{"threadID": id}})
	raw := NewDispatcher(&fakeAuth{}, b).Handle(context.Background(), &fakeConn{info: ClientInfo{Authenticated: true}}, req)
	var resp struct{ Result wire.HistoryPage }
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatal(err)
	}
	views := make(map[string]*wire.ToolView)
	for _, m := range resp.Result.Messages {
		views[m.ID] = m.Tool
	}
	if views["ask"] != nil {
		t.Errorf("非工具消息不应带识别结果: %+v", views["ask"])
	}
	if v := views["bash"]; v == nil || v.Category != "command" || !v.Failed {
		t.Errorf("命令工具: %+v", v)
	}
	if v := views["hook"]; v == nil || !v.Blocked || v.Failed {
		t.Errorf("hook 拦截不算失败: %+v", v)
	}
	if v := views["todo"]; v == nil || v.Todo == nil || v.Todo.Done != 1 || v.Todo.Current != "二" {
		t.Errorf("待办清单: %+v", v)
	}
	if v := views["plan"]; v == nil || v.Handoff == nil || v.Handoff.Kind != "exit" || v.Handoff.Title != "计划" {
		t.Errorf("规划交接: %+v", v)
	}
	checkTasks := func(where string, v *wire.ToolView) {
		t.Helper()
		if v == nil || v.Todo == nil || len(v.Todo.Items) != 2 || v.Todo.Done != 1 || v.Todo.Current != "乙" {
			t.Errorf("%s 的任务清单应累计: %+v", where, v)
		}
	}
	checkTasks("历史", views["update"])

	conn := &eventConn{}
	hub.Subscribe(conn, id)
	hub.Publish(id, []wire.ThreadMessage{last}, nil, wire.ThreadSummary{ID: id})
	hub.Flush(id)
	if len(conn.events) != 1 || len(conn.events[0].Payload.Messages) != 1 {
		t.Fatalf("应收到一条流式事件: %+v", conn.events)
	}
	checkTasks("流式事件", conn.events[0].Payload.Messages[0].Tool)

	b.mu.Lock()
	defer b.mu.Unlock()
	for _, m := range b.threads[id].messages {
		if m.Tool != nil {
			t.Errorf("会话内存不应写入识别结果: %s", m.ID)
		}
	}
}
