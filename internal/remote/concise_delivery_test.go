package remote

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/remote/wire"
)

// 不能承载系统规则的 provider：全文只在首轮和上下文可能丢失时发送，其余轮次只发提醒。
func TestConciseRepliesDelivery(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	t.Cleanup(hub.Close)
	b := NewMemoryBackend(hub)
	t.Cleanup(b.Close)

	session, compacted := "s1", false
	var runErr error
	mock := &mockHarness{kind: "mock", runFunc: func(_ context.Context, _ harness.Turn, emit func(harness.Event)) error {
		if err := runErr; err != nil {
			runErr = nil
			return err
		}
		emit(harness.Event{Type: harness.EventSession, SessionID: session})
		if compacted {
			emit(harness.Event{Type: harness.EventContextCompacted})
		}
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		return nil
	}}
	b.SetHarness(mock, t.TempDir(), harness.ModeAgent)
	b.SetGuidanceBuilder(func(string) string { return "" })
	enabled, lang := true, config.ReplyLanguageZhCN
	b.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{ConciseRepliesEnabled: &enabled, ReplyLanguage: &lang}}
	})
	b.AddThread(wire.ThreadSummary{ID: "thread", Provider: "mock"}, nil)

	n := 0
	send := func(text string) string {
		t.Helper()
		n++
		sendGuidanceMessage(t, b, "thread", text, fmt.Sprintf("00000000-0000-0000-0000-%012d", n))
		calls := mock.getTurnCalls()
		return calls[len(calls)-1].Prompt
	}
	expect := func(step, prefix string) {
		t.Helper()
		if got := send("消息"); !strings.HasPrefix(got, prefix+"\n\n消息") {
			t.Fatalf("%s: prompt = %q, want prefix %q", step, got, prefix)
		}
	}

	runErr = errors.New("boom")
	expect("首轮失败", ConciseRepliesPrompt)
	expect("失败后重发全文", ConciseRepliesPrompt)
	for i := 0; i < conciseRefreshTurns; i++ {
		expect(fmt.Sprintf("提醒轮 %d", i+1), conciseRepliesReminder)
	}
	expect("提醒轮数已满", ConciseRepliesPrompt)

	compacted = true
	expect("压缩发生在本轮", conciseRepliesReminder)
	compacted = false
	expect("压缩之后", ConciseRepliesPrompt)

	if got := send("/compact"); got != "/compact" {
		t.Fatalf("compact 轮次应原样发送: %q", got)
	}
	expect("手动压缩之后", ConciseRepliesPrompt)

	lang = config.ReplyLanguageEn
	expect("切换语言", conciseRepliesPromptEn)
	expect("英文提醒", conciseRepliesReminderEn)

	session = "s2"
	expect("provider 本轮换了会话", conciseRepliesReminderEn)
	expect("换会话之后", conciseRepliesPromptEn)

	enabled = false
	if got := send("消息"); strings.Contains(got, "Concise replies") {
		t.Fatalf("关闭后不应带引导: %q", got)
	}
	enabled = true
	expect("重新打开", conciseRepliesPromptEn)

	// 只带提醒的轮次中途重建会话时，重试必须补上全文。
	runErr = errors.New("No conversation found with session ID: s2")
	got := send("消息")
	calls := mock.getTurnCalls()
	if first := calls[len(calls)-2]; !strings.HasPrefix(first.Prompt, conciseRepliesReminderEn) || first.SessionID != "s2" {
		t.Fatalf("重建前应是提醒轮: %+v", first)
	}
	if last := calls[len(calls)-1]; last.SessionID != "" || !strings.Contains(got, conciseRepliesPromptEn) {
		t.Fatalf("重建会话后应补发全文: session=%q prompt=%q", last.SessionID, got)
	}
}
