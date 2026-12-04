package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestChatNewThreadPromptNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var renderCount int
	prev := newThreadPromptRenderHook
	newThreadPromptRenderHook = func() { renderCount++ }
	t.Cleanup(func() { newThreadPromptRenderHook = prev })

	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "空会话1", UpdatedAt: now},
				{ID: "t2", ProjectID: "p1", Title: "空会话2", UpdatedAt: now.Add(-time.Minute)},
			},
		},
	)

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, " 中构建什么？") && hasText(tt, "proj1") && renderCount > 0
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	countBefore := renderCount
	if countBefore == 0 {
		t.Fatal("空会话下应至少渲染一次新会话引导区")
	}

	for range 3 {
		s.invalidate()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}
	if renderCount != countBefore {
		t.Fatalf("无关 invalidate 不应重建新会话引导区：before=%d after=%d", countBefore, renderCount)
	}

	// 通过状态方法追加一条消息，断言切换为消息列表并显示新消息，且引导区不再重建。
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1", Title: "空会话1", UpdatedAt: time.Now()},
		Messages: []Message{{
			ID:        "m1",
			Role:      "user",
			Text:      "第一条信号消息",
			TurnIndex: 1,
			IsFinal:   true,
		}},
	})
	waitFor(t, tt, func() bool {
		return hasText(tt, "第一条信号消息")
	})
	if hasText(tt, " 中构建什么？") {
		t.Fatal("追加消息后不应继续显示新会话引导区")
	}
	if renderCount != countBefore {
		t.Fatalf("切到消息列表过程中不应重建新会话引导区：before=%d after=%d", countBefore, renderCount)
	}
}

func TestChatViewSignalsSwitchEmptyThreadsAndBackgroundAppend(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
			{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
		},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "空会话1", UpdatedAt: now}},
			"p2": {{ID: "t2", ProjectID: "p2", Title: "空会话2", UpdatedAt: now.Add(-time.Minute)}},
		},
	)

	s := newChatState(fake)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.projects = []Project{
		{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"},
		{ID: "p2", Name: "Beta", Path: "/tmp/beta"},
	}
	s.threads = []Thread{
		{ID: "t1", ProjectID: "p1", Title: "空会话1", UpdatedAt: now},
		{ID: "t2", ProjectID: "p2", Title: "空会话2", UpdatedAt: now.Add(-time.Minute)},
	}
	s.threadsByProj["p1"] = []Thread{s.threads[0]}
	s.threadsByProj["p2"] = []Thread{s.threads[1]}
	s.mu.Unlock()
	s.selectThreadState("t1", true, nil)

	tt := ui.NewTester(func() { renderChat(s) }, 900, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "Alpha") && hasText(tt, " 中构建什么？") })

	// 切换到另一个空会话，项目名应更新为 Beta。
	s.selectThreadState("t2", true, nil)
	waitFor(t, tt, func() bool { return hasText(tt, "Beta") && hasText(tt, " 中构建什么？") })

	// 从后台 goroutine 追加消息，断言列表刷新显示该消息。
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.onWatchUpdate(ThreadUpdate{
			ThreadID: "t2",
			Thread:   Thread{ID: "t2", ProjectID: "p2", Title: "空会话2", UpdatedAt: time.Now()},
			Messages: []Message{{
				ID:        "m2",
				Role:      "user",
				Text:      "后台追加消息",
				TurnIndex: 1,
				IsFinal:   true,
			}},
		})
	}()
	<-done

	waitFor(t, tt, func() bool { return hasText(tt, "后台追加消息") })
}

func TestChatViewSignalsFirstFrameBounded(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)

	var watchCalls int
	prev := chatWatchApplyHook
	chatWatchApplyHook = func() { watchCalls++ }
	t.Cleanup(func() { chatWatchApplyHook = prev })

	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 20; i++ {
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("u%02d", i),
			Role:      "user",
			Text:      fmt.Sprintf("消息-%02d", i),
			TurnIndex: i + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", msgs)

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "消息-19") })
	tt.Advance(3 * time.Second)
	tt.Frame()

	if watchCalls > 5 {
		t.Fatalf("watch 回调触发次数过多: got %d", watchCalls)
	}
	before := watchCalls
	for range 3 {
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if watchCalls != before {
		t.Fatalf("静止推进帧不应继续触发 watch 回调: before=%d after=%d", before, watchCalls)
	}
	if tt.FrameRequested() {
		t.Fatal("静止后不应再请求下一帧")
	}
}

func TestChatRootSettlesWithoutFrameRequests(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)

	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 10; i++ {
		role := "user"
		if i%2 == 1 {
			role = "assistant"
		}
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("m%02d", i),
			Role:      role,
			Text:      fmt.Sprintf("消息-%02d", i),
			TurnIndex: i/2 + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", msgs)

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "消息-09") })
	for range 10 {
		tt.Advance(500 * time.Millisecond)
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Fatal("对话区静止后不应再请求下一帧")
	}
}
