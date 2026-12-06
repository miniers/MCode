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
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1"}}

	var msgs []Message
	for i := 1; i <= 20; i++ {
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
	waitFor(t, tt, func() bool { return s.chatList.AtEnd() && hasText(tt, "回答-20") })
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
	waitFor(t, tt, func() bool { return testChatAnchor(s).padAnimating })
	if !tt.Animating() {
		t.Fatal("发送后置顶应播放垫高动画")
	}
	waitFor(t, tt, func() bool { return testChatAnchor(s).pinned })
	pinnedRect, ok := tt.Find("新问题-21")
	if !ok {
		t.Fatal("置顶后应显示新问题-21")
	}

	s.releaseChatAnchor("t1", true)
	tt.Frame()
	endRect, ok := tt.Find("新问题-21")
	if !ok || !s.chatList.AtEnd() || endRect.Y <= pinnedRect.Y {
		t.Fatalf("解除锚定后应立即清除垫高并贴底：pinnedY=%v endY=%v", pinnedRect.Y, endRect.Y)
	}
}
