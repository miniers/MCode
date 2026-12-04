package mcodeui

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTimelineNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	s := newChatState(NewFakeClient())
	defer s.close()
	s.selectedThreadID = "timeline-signal-test"
	s.messages = []Message{
		{ID: "user-1", Role: "user", Text: "第一条", TurnIndex: 1, IsFinal: true},
		{ID: "assistant-1", Role: "assistant", Text: "第二条", TurnIndex: 1, IsFinal: true},
		{ID: "user-2", Role: "user", Text: "第三条", TurnIndex: 2, IsFinal: true},
	}

	var builds atomic.Int32
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			_ = s.timelineSignal().Get()
			builds.Add(1)
			s.mu.Lock()
			messages := append([]Message(nil), s.messages...)
			s.mu.Unlock()
			for _, message := range messages {
				renderMessageItem(s, message, "", "", false, false, TokenUsage{}, 0, false)
			}
		})
	}, 640, 480)
	waitFor(t, tt, func() bool { return hasText(tt, "第三条") })
	before := builds.Load()

	s.invalidate()
	tt.Frame()
	if got := builds.Load(); got != before {
		t.Fatalf("无关 invalidate 重建了时间线：before=%d after=%d", before, got)
	}

	s.mu.Lock()
	s.messages = append(s.messages, Message{ID: "assistant-2", Role: "assistant", Text: "新增消息", TurnIndex: 2, IsFinal: true})
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()
	waitFor(t, tt, func() bool { return hasText(tt, "新增消息") })
	if builds.Load() <= before {
		t.Fatalf("追加消息后时间线未更新：before=%d after=%d", before, builds.Load())
	}
}
