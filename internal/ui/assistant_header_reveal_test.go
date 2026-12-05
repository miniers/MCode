package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func testHeaderInsertKeepsReveal(t *testing.T, s *chatState, render func(), publish func()) {
	t.Helper()
	setAppReduceMotion(t, false)
	t.Cleanup(s.close)
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		render()
	}, 900, 700)
	setLeadRevealText(s, "第一段正文")
	publish()
	tt.Frame()
	setLeadRevealText(s, "第一段正文，第二段末尾文字")
	publish()
	tt.Frame()
	for i := 0; i < 60 && !s.assistantRevealed("lead-answer"); i++ {
		tt.Advance(16 * time.Millisecond)
	}
	tt.Frame()
	if !s.assistantRevealed("lead-answer") || !hasText(tt, "第二段末尾文字") {
		t.Fatalf("正文应在插入头部前完全揭示：%v", tt.Texts())
	}
	s.mu.Lock()
	s.messages = append([]Message(nil), s.messages...)
	s.messages[0].IsFinal = true
	s.threads[0].IsRunning = false
	s.threads[0].UpdatedAt = time.Date(2026, 1, 1, 3, 4, 0, 0, time.Local)
	s.messagesRev++
	s.mu.Unlock()
	publish()
	tt.Frame()
	if !hasText(tt, "第二段末尾文字") {
		t.Fatalf("插入头部后正文不应重新揭示：%v", tt.Texts())
	}
	if !hasText(tt, "03:04") {
		t.Fatalf("定稿后应显示助手头部：%v", tt.Texts())
	}
}

func TestAssistantHeaderInsertKeepsReveal(t *testing.T) {
	s := newLeadRevealState()
	s.threads[0].Provider = "claude"
	testHeaderInsertKeepsReveal(t, s, func() { renderChat(s) }, s.publishTimeline)
}

func TestBeeFloatHeaderInsertKeepsReveal(t *testing.T) {
	s := newLeadRevealState()
	s.threads[0].Provider = "claude"
	bee := SwarmBee{ThreadID: "lead", Name: "Birch", Status: "running"}
	testHeaderInsertKeepsReveal(t, s, func() { renderBeeTimeline(s, bee) }, func() { invalidateSwarmState(s) })
}
