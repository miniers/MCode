package remote

import (
	"context"
	"sync"
	"testing"
	"time"

	"mcode/internal/harness"
	"mcode/internal/remote/wire"
)

// 上游分两帧上报同一个工具：先发只有工具名的 tool_call（tool_start 没有输入），
// 参数流出后才到 description，这里以 tool_title 事件补到已经显示的条目上。
func TestMemoryBackend_ToolTitleArrivesAfterStart(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()

	mock := &mockHarness{
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "bash"})
			emit(harness.Event{Type: harness.EventToolTitle, ToolID: "call-1", Title: "查务工日志"})
			emit(harness.Event{Type: harness.EventToolEnd, ToolID: "call-1", Output: "ok"})
			return nil
		},
	}
	backend.SetHarness(mock, t.TempDir(), harness.ModeAgent)

	ctx := context.Background()
	threadID := "00000000-0000-0000-0000-0000000000ca"
	backend.AddThread(wire.ThreadSummary{ID: threadID, ProjectID: "p1", Title: "Title"}, nil)
	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "跑命令",
		ActionID: "00000000-0000-0000-0000-0000000000cb",
	}); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	waitThreadIdle(t, backend, ctx, threadID)

	history, err := backend.ThreadHistory(ctx, wire.HistoryParams{ThreadID: threadID})
	if err != nil {
		t.Fatalf("ThreadHistory failed: %v", err)
	}
	for _, msg := range history.Messages {
		if msg.Role != "tool" {
			continue
		}
		if msg.ToolTitle == nil || *msg.ToolTitle != "查务工日志" {
			t.Fatalf("tool title = %v, want 查务工日志", msg.ToolTitle)
		}
		return
	}
	t.Fatalf("没有工具消息: %+v", history.Messages)
}

// 标题比 tool_start 晚到时，补标题的发布必须带上当时的运行摘要。
// 零值摘要的 IsRunning 是 false，完成提醒会把还在跑的回合当成已经结束。
func TestMemoryBackend_LateToolTitleKeepsRunningSummary(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: time.Hour})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()

	titleSent := make(chan struct{})
	release := make(chan struct{})
	mock := &mockHarness{
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "read"})
			emit(harness.Event{Type: harness.EventToolTitle, ToolID: "call-1", Title: "读集群配置"})
			close(titleSent)
			select {
			case <-release:
			case <-ctx.Done():
			}
			emit(harness.Event{Type: harness.EventToolEnd, ToolID: "call-1", Output: "ok"})
			return nil
		},
	}
	backend.SetHarness(mock, t.TempDir(), harness.ModeAgent)

	var mu sync.Mutex
	var summaries []wire.ThreadSummary
	stop := WatchSessionAlerts(hub, nil, func(alert SessionAlert) {
		mu.Lock()
		summaries = append(summaries, wire.ThreadSummary{Title: string(alert.Kind)})
		mu.Unlock()
	}, nil)
	defer stop()

	threadID := "00000000-0000-0000-0000-0000000000cc"
	backend.AddThread(wire.ThreadSummary{ID: threadID, ProjectID: "p1", Title: "调参"}, nil)
	if _, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "读配置",
		ActionID: "00000000-0000-0000-0000-0000000000cd",
	}); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	select {
	case <-titleSent:
	case <-time.After(5 * time.Second):
		t.Fatal("标题帧没有发出")
	}
	// 标题帧的发布在 emit 返回前完成；留一拍让观察者回调落进 summaries。
	time.Sleep(50 * time.Millisecond)

	mu.Lock()
	got := append([]wire.ThreadSummary(nil), summaries...)
	mu.Unlock()
	close(release)
	waitThreadIdle(t, backend, context.Background(), threadID)

	for _, summary := range got {
		if summary.Title == string(SessionAlertDone) {
			t.Fatalf("标题帧期间发出了会话已完成")
		}
	}
}

// TestMemoryBackend_WhitespaceToolTitleIgnored 验证纯空白 EventToolTitle 不会占位阻断后续有效标题。
func TestMemoryBackend_WhitespaceToolTitleIgnored(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()
	backend := NewMemoryBackend(hub)
	defer backend.Close()

	mock := &mockHarness{
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			emit(harness.Event{Type: harness.EventToolStart, ToolID: "call-1", ToolName: "bash"})
			emit(harness.Event{Type: harness.EventToolTitle, ToolID: "call-1", Title: "   \t\n "})
			emit(harness.Event{Type: harness.EventToolTitle, ToolID: "call-1", Title: "查务工日志"})
			emit(harness.Event{Type: harness.EventToolEnd, ToolID: "call-1", Output: "ok"})
			return nil
		},
	}
	backend.SetHarness(mock, t.TempDir(), harness.ModeAgent)

	ctx := context.Background()
	threadID := "00000000-0000-0000-0000-0000000000ce"
	backend.AddThread(wire.ThreadSummary{ID: threadID, ProjectID: "p1", Title: "Title"}, nil)
	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{
		ThreadID: threadID,
		Text:     "跑命令",
		ActionID: "00000000-0000-0000-0000-0000000000cf",
	}); err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}
	waitThreadIdle(t, backend, ctx, threadID)

	history, err := backend.ThreadHistory(ctx, wire.HistoryParams{ThreadID: threadID})
	if err != nil {
		t.Fatalf("ThreadHistory failed: %v", err)
	}
	for _, msg := range history.Messages {
		if msg.Role != "tool" {
			continue
		}
		if msg.ToolTitle == nil || *msg.ToolTitle != "查务工日志" {
			t.Fatalf("tool title = %v, want 查务工日志", msg.ToolTitle)
		}
		return
	}
	t.Fatalf("没有工具消息: %+v", history.Messages)
}
