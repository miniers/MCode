package mcodeui

import (
	"strings"
	"testing"
	"time"

	"mcode/internal/locale"

	"github.com/egoist/mygo/ui"
)

// TestTimelineReactiveClean 验证时间线在流式输出期间不重建已有用户消息行与工具行，
// 思考块可正常展开，且重构后的时间线文件无响应式反模式。
func TestTimelineReactiveClean(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	fake := NewFakeClient()
	th1 := Thread{
		ID:        "t1",
		ProjectID: "p1",
		Title:     "TimelineReactive",
		Provider:  "claude",
		UpdatedAt: now,
	}
	th2 := Thread{
		ID:        "t2",
		ProjectID: "p1",
		Title:     "TargetThread",
		Provider:  "claude",
		UpdatedAt: now.Add(-time.Minute),
	}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {th1, th2}},
	)

	thinkingText := "THINK-HEAD " + strings.Repeat("思考推理细节 ", 40) + "THINK-TAIL-VISIBLE"
	diffText := "--- a/main.go\n+++ b/main.go\n@@ -1,1 +1,1 @@\n-old\n+new"
	userMsg1 := Message{
		ID:        "u1",
		Role:      "user",
		Text:      "请查看 @TargetThread 并修改",
		TurnIndex: 1,
		IsFinal:   true,
		CreatedAt: now.Add(-20 * time.Second).Format(time.RFC3339Nano),
	}
	reasonMsg := Message{
		ID:        "r1",
		Role:      "assistant",
		Kind:      "reasoning",
		Text:      thinkingText,
		TurnIndex: 1,
		IsFinal:   true,
		CreatedAt: now.Add(-18 * time.Second).Format(time.RFC3339Nano),
	}
	doneMsg1 := Message{
		ID:        "u3",
		Role:      "user",
		Text:      "开始回答",
		TurnIndex: 3,
		IsFinal:   true,
		CreatedAt: now.Add(-5 * time.Second).Format(time.RFC3339Nano),
	}
	userMsg2 := Message{
		ID:        "u2",
		Role:      "user",
		Text:      "继续处理",
		TurnIndex: 2,
		IsFinal:   true,
		CreatedAt: now.Add(-10 * time.Second).Format(time.RFC3339Nano),
	}
	toolMsg := Message{
		ID:         "tool1",
		Role:       "tool",
		Kind:       "tool",
		TurnIndex:  2,
		IsFinal:    true,
		ToolName:   "edit",
		ToolStatus: "completed",
		ToolInput:  `{"file_path":"main.go","old_string":"old","new_string":"new"}`,
		Text:       diffText,
		CreatedAt:  now.Add(-6 * time.Second).Format(time.RFC3339Nano),
	}
	assistantMsg := Message{
		ID:        "a1",
		Role:      "assistant",
		Text:      "初始回答",
		TurnIndex: 3,
		IsFinal:   false,
		CreatedAt: now.Add(-4 * time.Second).Format(time.RFC3339Nano),
	}
	fake.messages["t1"] = []Message{userMsg1, reasonMsg, userMsg2, toolMsg, doneMsg1, assistantMsg}

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(cs *chatState) { s = cs }), 1000, 700, ui.TesterOptions{Now: now})
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitFor(t, tt, func() bool {
		return s != nil && hasText(tt, "初始回答") && hasText(tt, "@TargetThread")
	})

	prevHook := timelineRowRenderHook
	t.Cleanup(func() { timelineRowRenderHook = prevHook })
	rendered := map[string]int{}
	timelineRowRenderHook = func(item timelineItem) {
		rendered[item.id]++
		if item.msg.ID != "" {
			rendered[item.msg.ID]++
		}
		for _, tm := range item.tools {
			rendered[tm.ID]++
		}
		for _, bt := range item.beatTools {
			rendered[bt.ID]++
		}
	}

	for _, chunk := range []string{"初始回答 第一段", "初始回答 第一段 第二段", "初始回答 第一段 第二段 第三段"} {
		a := assistantMsg
		a.Text = chunk
		fake.TriggerUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   th1,
			Messages: []Message{userMsg1, reasonMsg, userMsg2, toolMsg, doneMsg1, a},
		})
		tt.Advance(100 * time.Millisecond)
		waitFor(t, tt, func() bool {
			return hasText(tt, chunk)
		})
	}

	if rendered["u1"] != 0 {
		t.Fatalf("流式期间用户消息行不应重建，实际重建 %d 次", rendered["u1"])
	}
	if rendered["tool1"] != 0 {
		t.Fatalf("流式期间工具行不应重建，实际重建 %d 次", rendered["tool1"])
	}

	expandLabel := locale.T("tlThinkingExpand")
	if _, ok := tt.AccessByRole(ui.RoleButton, expandLabel); !ok {
		t.Fatalf("未找到思考块展开按钮 %q", expandLabel)
	}
	clickText(t, tt, expandLabel)
	waitFor(t, tt, func() bool {
		_, collapsed := tt.AccessByRole(ui.RoleButton, locale.T("tlThinkingCollapse"))
		return collapsed && hasText(tt, "THINK-TAIL-VISIBLE")
	})

	assertReactiveClean(
		t,
		tt,
		"timeline_rows_user.go",
		"timeline_diff.go",
		"timeline_rows_tool.go",
		"timeline_rows_context.go",
		"timeline_minimap.go",
		"timeline_rows_turn_work.go",
		"timeline_mention.go",
		"timeline_banner.go",
	)
}
