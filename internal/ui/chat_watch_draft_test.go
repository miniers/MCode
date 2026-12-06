package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestChatWatchIgnoresDraftTyping(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var watchCalls int
	prev := chatWatchApplyHook
	chatWatchApplyHook = func() { watchCalls++ }
	t.Cleanup(func() { chatWatchApplyHook = prev })

	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 6; i++ {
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

	waitFor(t, tt, func() bool { return hasText(tt, "消息-05") })
	tt.Advance(3 * time.Second)
	tt.Frame()

	before := watchCalls

	for _, draft := range []string{"a", "ab", "abc"} {
		s.mu.Lock()
		s.draft = draft
		s.mu.Unlock()
		s.publishComposerInput()
		waitFor(t, tt, func() bool {
			return s.composerInputSignal().Peek().draft == draft
		})
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if watchCalls != before {
		t.Fatalf("只改草稿不应触发 chat watch 重建：before=%d after=%d", before, watchCalls)
	}

	s.mu.Lock()
	s.messages = append(s.messages, Message{
		ID:        "u06",
		Role:      "user",
		Text:      "消息-06",
		TurnIndex: 7,
		IsFinal:   true,
	})
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()

	waitFor(t, tt, func() bool { return hasText(tt, "消息-06") })
	if watchCalls <= before {
		t.Fatalf("追加消息并发布 timeline 后应触发 chat watch 重建：before=%d after=%d", before, watchCalls)
	}
}
