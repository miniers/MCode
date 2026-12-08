package mcodeui

import "testing"

import "github.com/egoist/mygo/ui"

func TestBeeFloatSendFollowWaitsForNewUserMessage(t *testing.T) {
	s := newChatState(NewFakeClient())
	s.selectedThreadID = "t1"
	s.messages = []Message{{ID: "old", Role: "user", Text: "旧消息"}}
	s.scrollToEnd = true
	s.scrollToEndPrevUserID = latestUserMessageID(s.messages)
	s.scrollToEndWaiting = true
	t.Cleanup(s.close)

	tt := ui.NewTester(func() { renderBeeTimelineWithRowCount(s, SwarmBee{ThreadID: "t1"}) }, 900, 700)
	tt.Frame()
	if !s.scrollToEnd {
		t.Fatal("用户消息到达前应保留 scrollToEnd")
	}

	s.messages = append(s.messages, Message{ID: "new", Role: "user", Text: "新消息"})
	s.messagesRev++
	s.publishTimeline()
	tt.Frame()
	if s.scrollToEnd || s.scrollToEndWaiting {
		t.Fatal("消费滚动请求后应清除等待状态")
	}
	if !s.chatList.FollowEnd() {
		t.Fatal("消费滚动请求后列表应恢复跟随")
	}
}
