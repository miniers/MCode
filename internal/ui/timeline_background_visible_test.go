package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFoldedToolGroupShowsRunningCommands(t *testing.T) {
	running := Message{ID: "running", Role: "tool", ToolName: "Bash", ToolInput: `{"command":"go test ./..."}`, Text: `Bash {"command":"go test ./..."}`, ToolStatus: "running"}
	completed := Message{ID: "completed", Role: "tool", ToolName: "Bash", ToolInput: `{"command":"go build ./..."}`, Text: `Bash {"command":"go build ./..."}`, ToolStatus: "completed"}
	tools := []Message{running, completed}
	for i := 0; i < toolGroupPreviewCount+1; i++ {
		tools = append(tools, Message{ID: "read-" + string(rune('a'+i)), Role: "tool", ToolName: "Read", Text: "Read file", ToolStatus: "completed"})
	}
	s := newChatState(NewFakeClient())
	s.threads = []Thread{{ID: "thread", IsRunning: true}}
	s.messages = tools
	s.selectedThreadID = "thread"
	s.commandActivity = map[string]*commandActivityState{running.ID: commandCardTestActivity("go test ./...", false)}
	t.Cleanup(s.close)

	tt := ui.NewTester(func() { renderToolGroupItem(s, tools, "group", tools[len(tools)-1].ID, false) }, 900, 600)
	if !hasText(tt, "$ go test ./...") {
		t.Fatalf("折叠工具组应显示预览范围外的运行命令卡片：%q", tt.Texts())
	}
	if hasText(tt, "$ go build ./...") {
		t.Fatalf("已完成命令不应作为命令卡片额外显示：%q", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group.go", "command_activity_view.go")
}

func TestFoldedTurnWorkShowsRunningCommands(t *testing.T) {
	running := Message{ID: "running-turn", Role: "tool", ToolName: "Bash", ToolInput: `{"command":"go test ./..."}`, Text: `Bash {"command":"go test ./..."}`, ToolStatus: "running"}
	completed := Message{ID: "completed-turn", Role: "tool", ToolName: "Bash", ToolInput: `{"command":"go build ./..."}`, Text: `Bash {"command":"go build ./..."}`, ToolStatus: "completed"}
	s := newAutoCollapseTestState(t, true)
	s.commandActivity = map[string]*commandActivityState{running.ID: commandCardTestActivity("go test ./...", false)}
	item := timelineItem{
		kind: timelineItemTurnWork,
		id:   "turnwork-running-test",
		msg:  Message{ID: "turn-answer", Role: "assistant", Text: "done", TurnIndex: 1},
		workItems: []timelineItem{
			{kind: timelineItemSingle, msg: running},
			{kind: timelineItemSingle, msg: completed},
		},
	}
	tt := ui.NewTester(func() { renderTurnWorkItem(s, item, TokenUsage{}, false) }, 900, 600)
	if !hasText(tt, "$ go test ./...") {
		t.Fatalf("折叠回合应在组头下显示运行命令卡片：%q", tt.Texts())
	}
	if hasText(tt, "$ go build ./...") {
		t.Fatalf("已完成命令不应作为命令卡片额外显示：%q", tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_turn_work.go", "command_activity_view.go")
}
