package mcodeui

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func testToolRowsMessages(toolCount int) []Message {
	msgs := make([]Message, 0, toolCount+toolCount/5+1)
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for i := 0; i < toolCount; i++ {
		turn := i + 1
		if i%5 == 0 {
			msgs = append(msgs, Message{
				ID:        "st-asst-" + strconv.Itoa(i),
				Role:      "assistant",
				Kind:      "text",
				TurnIndex: turn,
				IsFinal:   true,
				Text:      fmt.Sprintf("第 %d 轮回复：核对工具状态。", i),
			})
		}
		start := base.Add(time.Duration(i) * time.Minute)
		done := start.Add(time.Duration(900+i*10) * time.Millisecond)
		id := "st-tool-" + strconv.Itoa(i)
		switch i % 3 {
		case 0:
			msgs = append(msgs, Message{
				ID:              id,
				Role:            "tool",
				Kind:            "tool",
				TurnIndex:       turn,
				IsFinal:         true,
				ToolName:        "read_file",
				ToolStatus:      "completed",
				ToolInput:       fmt.Sprintf(`{"file_path":"internal/ui/file_%d.go","offset":1,"limit":100}`, i),
				Text:            "line 1\nline 2\n",
				CreatedAt:       start.Format(time.RFC3339Nano),
				ToolCompletedAt: done.Format(time.RFC3339Nano),
			})
		case 1:
			msgs = append(msgs, Message{
				ID:              id,
				Role:            "tool",
				Kind:            "tool",
				TurnIndex:       turn,
				IsFinal:         true,
				ToolName:        "edit_file",
				ToolStatus:      "completed",
				ToolInput:       fmt.Sprintf(`{"file_path":"internal/ui/file_%d.go","old_string":"a","new_string":"b"}`, i),
				Text:            "updated",
				CreatedAt:       start.Format(time.RFC3339Nano),
				ToolCompletedAt: done.Format(time.RFC3339Nano),
			})
		default:
			msgs = append(msgs, Message{
				ID:              id,
				Role:            "tool",
				Kind:            "tool",
				TurnIndex:       turn,
				IsFinal:         true,
				ToolName:        "bash",
				ToolStatus:      "completed",
				ToolInput:       fmt.Sprintf(`{"command":"go vet ./internal/ui/ -count=%d"}`, i%5+1),
				Text:            "exit code: 0\n",
				CreatedAt:       start.Format(time.RFC3339Nano),
				ToolCompletedAt: done.Format(time.RFC3339Nano),
			})
		}
	}
	msgs = append(msgs, Message{
		ID:        "st-live",
		Role:      "assistant",
		Kind:      "text",
		TurnIndex: toolCount + 1,
		IsFinal:   false,
		Text:      "正在流式输出正文：",
	})
	return msgs
}

func measureStreamDeltaBindings(t *testing.T, toolCount int) int {
	t.Helper()
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	fake := NewFakeClient()
	fake.SetProviders(benchSwarmProviders())
	running := Thread{
		ID:        "t1",
		ProjectID: "p1",
		Title:     "StreamDeltaBindings",
		Provider:  "claude",
		UpdatedAt: time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC),
		IsRunning: true,
	}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	fake.SetMessages("t1", testToolRowsMessages(toolCount))

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	st := NewSettingsState(t.TempDir(), nil, s)
	setChatSettings(s, st)

	frozen := func() {
		c := ui.Current()
		c.DisableAnimations()
		view()
	}
	tt := ui.NewTester(frozen, 1200, 3200)
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		singleTools := 0
		for _, item := range s.timelineCacheItems {
			if item.kind == timelineItemSingle && item.msg.Role == "tool" {
				singleTools++
			}
		}
		selected := s.selectedThreadID
		s.mu.Unlock()
		return selected == "t1" && singleTools == toolCount && hasText(tt, "正在流式输出正文：")
	})
	tt.Frame()
	tt.Frame()

	first, last := s.chatList.Visible()
	if last-first < toolCount {
		t.Fatalf("应挂载全部 %d 条工具行，当前可见区间 [%d, %d)", toolCount, first, last)
	}

	before := tt.Stats().Bindings
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   running,
		Messages: []Message{{
			ID:        "st-live",
			Role:      "assistant",
			Kind:      "text",
			TurnIndex: toolCount + 1,
			IsFinal:   false,
			Text:      "正在流式输出正文：\n\n增量内容第一段。",
		}},
	})
	tt.Frame()
	after := tt.Stats().Bindings
	return after - before
}

func TestStreamDeltaBindingsIndependentOfToolRows(t *testing.T) {
	b5 := measureStreamDeltaBindings(t, 5)
	b30 := measureStreamDeltaBindings(t, 30)
	if b30 > b5+10 {
		t.Fatalf("流式增量帧的绑定运行数随工具行数增长：5 行=%d，30 行=%d", b5, b30)
	}
}

func TestToolChipExpandStillToggles(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	m := Message{
		ID:         "chip-toggle-1",
		Role:       "tool",
		Kind:       "tool",
		TurnIndex:  1,
		IsFinal:    true,
		ToolName:   "read_file",
		ToolStatus: "completed",
		ToolInput:  `{"file_path":"internal/ui/chip_sample.go"}`,
		Text:       "CHIP-TOGGLE-DETAIL-BODY",
	}
	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{
		{ID: "u1", Role: "user", Text: "查看文件", TurnIndex: 1, IsFinal: true},
		m,
	})

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)
	waitForThreadReady(t, tt, s)
	waitFor(t, tt, func() bool { return hasText(tt, "chip_sample.go") })

	if hasText(tt, "CHIP-TOGGLE-DETAIL-BODY") {
		t.Fatalf("初始状态下工具详情应处于收起态：%v", tt.Texts())
	}

	verb, target, detail := toolCallTitle(m)
	verb = toolCallVerb(verb, m)
	chipLabel := toolCallRowLabel(verb, target, detail)

	clickText(t, tt, chipLabel)
	waitFor(t, tt, func() bool {
		return s.toolMessageExpanded(m) && hasText(tt, "CHIP-TOGGLE-DETAIL-BODY")
	})

	clickText(t, tt, chipLabel)
	waitFor(t, tt, func() bool {
		return !s.toolMessageExpanded(m) && !hasText(tt, "CHIP-TOGGLE-DETAIL-BODY")
	})
}
