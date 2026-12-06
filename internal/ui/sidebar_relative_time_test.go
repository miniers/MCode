package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestWatchUpdateRepublishesCatalogAfterMinute(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	base := time.Now().UTC().Truncate(time.Second)
	th1 := Thread{ID: "t1", ProjectID: "p1", Title: "会话1", IsRunning: false, UpdatedAt: base}

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.projects = []Project{{ID: "p1", Name: "proj1", Path: t.TempDir()}}
	s.threads = []Thread{th1}
	s.threadsByProj["p1"] = []Thread{th1}
	s.messages = []Message{{ID: "u1", Role: "user", Text: "hello", TurnIndex: 1, IsFinal: true}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Text(func() string {
			return fmt.Sprintf("cat=%d tl=%d",
				s.catalogSignal().Get().rev,
				s.timelineSignal().Get().rev,
			)
		})
	}, 400, 120)
	tt.Frame()

	catBefore := s.catalogSignal().Peek().rev
	tlBefore := s.timelineSignal().Peek().rev

	// 首次更新因 IsRunning 变化发布 catalog。
	running := th1
	running.IsRunning = true
	running.UpdatedAt = base
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   running,
		Messages: []Message{{ID: "a1", Role: "assistant", Text: "第1段", TurnIndex: 1, IsFinal: false}},
	})
	waitFor(t, tt, func() bool {
		return s.catalogSignal().Peek().rev == catBefore+1 && s.timelineSignal().Peek().rev == tlBefore+1
	})

	// 10s 后仅 UpdatedAt 变化，不应再次发布 catalog。
	tenSec := running
	tenSec.UpdatedAt = base.Add(10 * time.Second)
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   tenSec,
		Messages: []Message{{ID: "a1", Role: "assistant", Text: "第1段 第2段", TurnIndex: 1, IsFinal: false}},
	})
	waitFor(t, tt, func() bool {
		return s.timelineSignal().Peek().rev == tlBefore+2
	})
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if got := s.catalogSignal().Peek().rev; got != catBefore+1 {
		t.Fatalf("相差 10s 的仅时间更新不应发布 catalog：got=%d want=%d", got, catBefore+1)
	}

	// 距上次发布 61s 后仅 UpdatedAt 变化，应触发一次 catalog 发布。
	afterMinute := running
	afterMinute.UpdatedAt = base.Add(61 * time.Second)
	s.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   afterMinute,
		Messages: []Message{{ID: "a1", Role: "assistant", Text: "第1段 第2段 第3段", TurnIndex: 1, IsFinal: false}},
	})
	waitFor(t, tt, func() bool {
		return s.catalogSignal().Peek().rev == catBefore+2 && s.timelineSignal().Peek().rev == tlBefore+3
	})
}
