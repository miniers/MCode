package mcodeui

import (
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestSwitchThreadScrollsToEndOfLongerThread 验证从长会话切到短会话再切回长会话后，
// 时间线会滚到长会话末尾并恢复跟随，而不是停在短会话末行高度。
func TestSwitchThreadScrollsToEndOfLongerThread(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "proj1", Path: "/tmp/p1"}},
		map[string][]Thread{
			"p1": {
				{ID: "tA", ProjectID: "p1", Title: "长会话A", UpdatedAt: now},
				{ID: "tB", ProjectID: "p1", Title: "短会话B", UpdatedAt: now.Add(-time.Minute)},
			},
		},
	)

	var msgsA []Message
	for i := 1; i <= 40; i++ {
		msgsA = append(msgsA,
			Message{ID: fmt.Sprintf("au%d", i), Role: "user", Text: fmt.Sprintf("A问题-%02d", i), TurnIndex: i, IsFinal: true},
			Message{ID: fmt.Sprintf("aa%d", i), Role: "assistant", Text: fmt.Sprintf("A回答-%02d", i), TurnIndex: i, IsFinal: true},
		)
	}
	fake.SetMessages("tA", msgsA)
	fake.SetMessages("tB", []Message{
		{ID: "bu1", Role: "user", Text: "B问题-01", TurnIndex: 1, IsFinal: true},
		{ID: "ba1", Role: "assistant", Text: "B回答-01", TurnIndex: 1, IsFinal: true},
	})

	s, view := buildRoot(fake, WithInitialThread("tA"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)

	threadReadyFor := func(tid string) bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.selectedThreadID == tid && s.timelineLoadingThread == ""
	}

	waitFor(t, tt, func() bool {
		return threadReadyFor("tA") && hasText(tt, "A回答-40") && s.chatList.AtEnd()
	})
	tt.Advance(3 * time.Second)
	tt.Frame()
	if s.chatScroll.MaxY() <= 0 {
		t.Fatalf("长会话 A 内容应远超视口：MaxY=%v", s.chatScroll.MaxY())
	}
	if hasText(tt, "A问题-01") {
		t.Fatal("长会话 A 滚到底后首条消息不应仍在视口内")
	}

	// 切换到只有两行的短会话 B，并等布局稳定。
	s.selectThread("tB")
	waitFor(t, tt, func() bool {
		return threadReadyFor("tB") && hasText(tt, "B回答-01")
	})
	tt.Advance(3 * time.Second)
	tt.Frame()
	if s.chatScroll.MaxY() != 0 {
		t.Fatalf("短会话 B 不应溢出视口：MaxY=%v", s.chatScroll.MaxY())
	}

	// 切回长会话 A：等历史加载并在列表中渲染后稳定布局，应位于底部而非停在 B 的高度。
	s.selectThread("tA")
	waitFor(t, tt, func() bool {
		return threadReadyFor("tA") && s.chatScroll.MaxY() > 0 && !hasText(tt, "B回答-01")
	})
	tt.Advance(3 * time.Second)
	tt.Frame()

	if tt.FrameRequested() {
		t.Fatal("切回长会话 A 布局稳定后不应继续请求帧")
	}
	if !s.chatList.FollowEnd() {
		t.Fatalf("切回长会话 A 后应恢复跟随到底：FollowEnd=%v", s.chatList.FollowEnd())
	}
	if !s.chatList.AtEnd() {
		t.Fatalf("切回长会话 A 后应滚到底部：AtEnd=%v Y=%v MaxY=%v", s.chatList.AtEnd(), s.chatScroll.Y(), s.chatScroll.MaxY())
	}
	if !hasText(tt, "A回答-40") {
		t.Fatalf("切回长会话 A 后最后一条消息应可见：Y=%v MaxY=%v", s.chatScroll.Y(), s.chatScroll.MaxY())
	}
	if hasText(tt, "A问题-01") {
		t.Fatalf("切回长会话 A 后不应停在顶部或短会话高度：Y=%v MaxY=%v", s.chatScroll.Y(), s.chatScroll.MaxY())
	}
	if diff := math.Abs(float64(s.chatScroll.MaxY() - s.chatScroll.Y())); diff > 1 {
		t.Fatalf("切回长会话 A 后滚动位置应接近 MaxY：Y=%v MaxY=%v diff=%v", s.chatScroll.Y(), s.chatScroll.MaxY(), diff)
	}
}
