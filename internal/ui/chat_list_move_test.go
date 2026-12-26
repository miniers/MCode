package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

func newChatListMoveTester(t *testing.T) (*chatState, *ui.Tester) {
	t.Helper()
	return newChatListMoveTesterN(t, 20)
}

// newChatListMoveTesterN 构造有 turns 轮问答、已贴底的会话时间线。
func newChatListMoveTesterN(t *testing.T, turns int) (*chatState, *ui.Tester) {
	t.Helper()
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1"}}

	var msgs []Message
	for i := 1; i <= turns; i++ {
		msgs = append(msgs,
			Message{ID: fmt.Sprintf("u%d", i), Role: "user", Text: fmt.Sprintf("问题-%02d", i), TurnIndex: i, IsFinal: true},
			Message{ID: fmt.Sprintf("a%d", i), Role: "assistant", Text: fmt.Sprintf("回答-%02d", i), TurnIndex: i, IsFinal: true},
		)
	}
	s.mu.Lock()
	s.messages = msgs
	s.messagesRev = 1
	s.scrollToEnd = true
	s.markRevealBaselineLocked(msgs)
	s.mu.Unlock()

	tt := ui.NewTester(func() { renderChat(s) }, 900, 700)
	waitFor(t, tt, func() bool { return s.chatList.AtEnd() && hasText(tt, fmt.Sprintf("回答-%02d", turns)) })
	tt.Advance(3 * time.Second)
	tt.Frame()
	return s, tt
}

func appendChatListMoveMessage(s *chatState) {
	s.mu.Lock()
	s.messages = append(s.messages, Message{
		ID:        "u21",
		Role:      "user",
		Text:      "新问题-21",
		TurnIndex: 21,
		IsFinal:   true,
	})
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()
}

// TestChatListAppendDoesNotSlideRows 验证贴底跟随时，追加消息首帧直接显示旧行的最终位置。
func TestChatListAppendDoesNotSlideRows(t *testing.T) {
	s, tt := newChatListMoveTester(t)

	if !s.chatList.FollowEnd() || !s.chatList.AtEnd() {
		t.Fatalf("初始应处于溢出并贴底跟随状态：FollowEnd=%v AtEnd=%v", s.chatList.FollowEnd(), s.chatList.AtEnd())
	}
	if hasText(tt, "问题-01") {
		t.Fatal("初始消息列表应溢出视口，最早期消息不应仍在视口内")
	}
	if tt.FrameRequested() {
		t.Fatal("静止状态下不应请求下一帧")
	}
	beforeRect, ok := tt.Find("回答-20")
	if !ok {
		t.Fatal("找不到追加前的最后一条助手消息 回答-20")
	}

	// 追加新用户消息后渲染一帧：旧行应立即落到最终位置。
	appendChatListMoveMessage(s)
	tt.Frame()

	// FrameRequested 也会计入布局与后台回调，Animating 才报告动画续帧。
	if tt.Animating() {
		t.Fatal("追加消息后不应播放行位移动画")
	}
	if !hasText(tt, "新问题-21") {
		t.Fatal("追加后应立即显示新消息 新问题-21")
	}
	afterRect, ok := tt.Find("回答-20")
	if !ok {
		t.Fatal("追加后应仍能找到 回答-20")
	}
	if afterRect.Y >= beforeRect.Y {
		t.Fatalf("贴底跟随追加后原有可见行应上移：beforeY=%v afterY=%v", beforeRect.Y, afterRect.Y)
	}

	tt.Advance(3 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("追加消息并完成布局后不应持续请求帧")
	}
	settledRect, ok := tt.Find("回答-20")
	if !ok {
		t.Fatal("推进时钟后应仍能找到 回答-20")
	}
	if afterRect.Y != settledRect.Y {
		t.Fatalf("原有可见行在追加首帧应直接位于最终位置：afterY=%v settledY=%v", afterRect.Y, settledRect.Y)
	}
}

func TestChatListAnimatesSentMessageAnchor(t *testing.T) {
	s, tt := newChatListMoveTester(t)
	cfg := config.Defaults()
	pin := true
	cfg.Session.PinSentMessage = &pin
	setChatSettings(s, &SettingsState{cfg: cfg})

	s.armChatAnchor("t1")
	appendChatListMoveMessage(s)
	waitFor(t, tt, func() bool { return s.chatScroll.Scrolling() })
	pos := func() float32 {
		t.Helper()
		r, ok := tt.Find("新问题-21")
		if !ok {
			t.Fatal("滑动期间应一直显示 新问题-21")
		}
		return r.Y
	}
	startY, prevY, moves := pos(), pos(), 0
	replied := false
	for range 120 {
		tt.Frame()
		y := pos()
		if y > prevY+0.5 {
			t.Fatalf("滑动应一直向上：%v -> %v", prevY, y)
		}
		if y < prevY {
			moves++
		}
		prevY = y
		// 滑动途中进入回复行，不应打断滑动或改变落点。
		if moves == 3 && !replied {
			replied = true
			s.mu.Lock()
			s.messages = append(s.messages, Message{ID: "a21", Role: "assistant", Text: "回答-21", TurnIndex: 21})
			s.messagesRev++
			s.mu.Unlock()
			s.publishTimeline()
		}
		if testChatAnchor(s).pinned {
			break
		}
	}
	if !testChatAnchor(s).pinned || moves < 5 || prevY >= startY {
		t.Fatalf("应分多帧滑到顶部：移动 %d 帧，startY=%v endY=%v 锚定=%+v", moves, startY, prevY, testChatAnchor(s))
	}
	// 贴顶位置是列表顶边加上内距，行内自身留白之外不应再有偏移。
	if top := s.chatList.Bounds().Y; prevY-top > 80 {
		t.Fatalf("新消息应停在列表顶部：列表顶边 %v，消息 %v", top, prevY)
	}
	pinnedRect, _ := tt.Find("新问题-21")

	s.releaseChatAnchor("t1", true)
	tt.Frame()
	endRect, ok := tt.Find("新问题-21")
	if !ok || !s.chatList.AtEnd() || endRect.Y <= pinnedRect.Y {
		t.Fatalf("解除锚定后应立即清除垫高并贴底：pinnedY=%v endY=%v", pinnedRect.Y, endRect.Y)
	}
}

// TestChatAnchorYieldsToUserScroll 验证滑动途中用户滚动时让出控制权，不再把视口拽回锚点或底部。
func TestChatAnchorYieldsToUserScroll(t *testing.T) {
	s, tt := newChatListMoveTester(t)
	cfg := config.Defaults()
	pin := true
	cfg.Session.PinSentMessage = &pin
	setChatSettings(s, &SettingsState{cfg: cfg})

	s.armChatAnchor("t1")
	appendChatListMoveMessage(s)
	waitFor(t, tt, func() bool { return s.chatScroll.Scrolling() })
	tt.Frame()
	tt.Scroll(ui.Point{X: 400, Y: 300}, 0, -900)
	tt.Frame()
	waitFor(t, tt, func() bool { return !s.chatAnchorHolding("t1") })
	tt.Advance(time.Second)
	tt.Frame()
	if s.chatList.AtEnd() || hasText(tt, "新问题-21") {
		t.Fatalf("用户滚走后不应回到底部或锚点：AtEnd=%v", s.chatList.AtEnd())
	}
	if tt.FrameRequested() {
		t.Fatal("让出后不应继续请求帧")
	}
}

// TestChatAnchorPinsInShortChat 验证内容不满一屏时，新消息同样滑到顶部。
func TestChatAnchorPinsInShortChat(t *testing.T) {
	s, tt := newChatListMoveTesterN(t, 3)
	cfg := config.Defaults()
	pin := true
	cfg.Session.PinSentMessage = &pin
	setChatSettings(s, &SettingsState{cfg: cfg})

	s.armChatAnchor("t1")
	appendChatListMoveMessage(s)
	waitFor(t, tt, func() bool { return testChatAnchor(s).pinned })
	r, ok := tt.Find("新问题-21")
	if top := s.chatList.Bounds().Y; !ok || r.Y-top > 80 {
		t.Fatalf("新消息应停在列表顶部：列表顶边 %v，消息 %+v", top, r)
	}
}
