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

func TestWatchTextDeltaSkipsCatalogPublish(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	base := time.Now().UTC().Truncate(time.Second)
	th1 := Thread{ID: "t1", ProjectID: "p1", Title: "会话1", IsRunning: true, UpdatedAt: base}
	th2 := Thread{ID: "t2", ProjectID: "p1", Title: "会话2", UpdatedAt: base.Add(-time.Minute)}

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.projects = []Project{{ID: "p1", Name: "proj1", Path: t.TempDir()}}
	s.threads = []Thread{th1, th2}
	s.threadsByProj["p1"] = []Thread{th1, th2}
	s.messages = []Message{{ID: "u1", Role: "user", Text: "hello", TurnIndex: 1, IsFinal: true}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return fmt.Sprintf("cat=%d tl=%d comp=%d",
				s.catalogSignal().Get().rev,
				s.timelineSignal().Get().rev,
				s.composerInputSignal().Get().rev,
			)
		})
	}, 400, 120)
	tt.Frame()

	catBefore := s.catalogSignal().Peek().rev
	tlBefore := s.timelineSignal().Peek().rev
	compBefore := s.composerInputSignal().Peek().rev

	for i, text := range []string{"第1段", "第1段 第2段"} {
		updThread := th1
		updThread.UpdatedAt = base.Add(time.Duration(i+1) * time.Second)
		s.onWatchUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   updThread,
			Messages: []Message{{
				ID:        "a1",
				Role:      "assistant",
				Text:      text,
				TurnIndex: 1,
				IsFinal:   false,
			}},
		})
		waitFor(t, tt, func() bool {
			return s.timelineSignal().Peek().rev > tlBefore+uint64(i)
		})
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	catAfter := s.catalogSignal().Peek().rev
	tlAfter := s.timelineSignal().Peek().rev
	compAfter := s.composerInputSignal().Peek().rev
	if catAfter != catBefore {
		t.Fatalf("纯文本增量不应发布 catalog：before=%d after=%d", catBefore, catAfter)
	}
	if compAfter != compBefore {
		t.Fatalf("纯文本增量不应发布 composerInput：before=%d after=%d", compBefore, compAfter)
	}
	if tlAfter != tlBefore+2 {
		t.Fatalf("两次纯文本增量应发布两次 timeline：before=%d after=%d", tlBefore, tlAfter)
	}
}

func TestWatchRunningChangePublishesCatalog(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	base := time.Now().UTC().Truncate(time.Second)
	th1 := Thread{ID: "t1", ProjectID: "p1", Title: "会话1", IsRunning: true, UpdatedAt: base}

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.stopping = true
	s.projects = []Project{{ID: "p1", Name: "proj1", Path: t.TempDir()}}
	s.threads = []Thread{th1}
	s.threadsByProj["p1"] = []Thread{th1}
	s.messages = []Message{{ID: "a1", Role: "assistant", Text: "正在输出", TurnIndex: 1}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return fmt.Sprintf("cat=%d tl=%d comp=%d stopping=%v",
				s.catalogSignal().Get().rev,
				s.timelineSignal().Get().rev,
				s.composerInputSignal().Get().rev,
				s.composerInputSignal().Get().stopping,
			)
		})
	}, 400, 120)
	tt.Frame()

	catBefore := s.catalogSignal().Peek().rev
	compBefore := s.composerInputSignal().Peek().rev
	if !s.composerInputSignal().Peek().stopping {
		t.Fatal("初始 composerInput 快照应反映 stopping=true")
	}

	doneThread := th1
	doneThread.IsRunning = false
	doneThread.LastStatus = "completed"
	doneThread.UpdatedAt = base.Add(time.Second)
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   doneThread,
		Messages: []Message{{
			ID:        "a1",
			Role:      "assistant",
			Text:      "完成",
			TurnIndex: 1,
			IsFinal:   true,
		}},
	})

	waitFor(t, tt, func() bool {
		cat := s.catalogSignal().Peek()
		comp := s.composerInputSignal().Peek()
		return cat.rev > catBefore && comp.rev > compBefore && !comp.stopping
	})
}
