package mcodeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// newBeeRevealState 构造一个子代理会话状态：带一条助手正文，并按“打开会话”的方式记好揭示基线。
func newBeeRevealState(text string) *chatState {
	s := newChatState(NewFakeClient())
	s.mu.Lock()
	s.selectedThreadID = "h-birch"
	s.messages = []Message{{ID: "a1", Role: "assistant", Kind: "text", Text: text, TurnIndex: 1}}
	s.markRevealBaselineLocked(s.messages)
	s.mu.Unlock()
	return s
}

// growBeeMessage 模拟子代理又写了一段：正文变长，时间线缓存作废。
func growBeeMessage(s *chatState, text string) {
	s.mu.Lock()
	s.messages[0].Text = text
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()
}

// mygo 的揭示在每次计时回调只推进一帧，长时间跳跃不会补跑中间帧。
func advanceRevealFrames(tt *ui.Tester) {
	for range 90 {
		tt.Advance(16 * time.Millisecond)
	}
}

// TestBeeTimelineRevealNotReplayedAfterViewRecreated 验证浮窗视图重建后，
// 已经逐字显示过的正文不会从头再播一遍打字机动画。
func TestBeeTimelineRevealNotReplayedAfterViewRecreated(t *testing.T) {
	base := "子代理已经写好的一段正文" + strings.Repeat("，继续写下去", 20)
	grown := base + "，又写了一段"
	s := newBeeRevealState(base)
	bee := SwarmBee{ThreadID: "h-birch", Name: "Birch", Status: "running"}
	s.threads = []Thread{{ID: bee.ThreadID, IsRunning: true}}

	// visible 模拟浮窗的显示与否：关掉再打开时视图会被销毁重建。
	visible := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		ui.Show(visible, func() { renderBeeTimeline(s, bee) })
	}, 900, 700)

	// 视图 A：正文逐字显示完。
	tt.Advance(3 * time.Second)
	if !hasText(tt, base) {
		t.Fatalf("逐字显示完成后应能看到完整正文，实际看到：%v", tt.Texts())
	}

	// 子代理又写了一段：会话状态进入“流式中”，视图里的正文继续逐字揭示。
	growBeeMessage(s, grown)
	tt.Frame()
	tt.Frame()
	tt.Advance(3 * time.Second)
	if !hasText(tt, grown) {
		t.Fatalf("增量写完后应能看到完整正文，实际看到：%v", tt.Texts())
	}

	// 关掉浮窗：视图被销毁，Markdown 的揭示进度随之丢失。
	visible.Set(false)
	tt.Frame()
	if hasText(tt, grown) {
		t.Fatal("关闭浮窗后正文应卸载")
	}

	// 重新打开浮窗：视图重建，已显示过的正文应立即完整出现，不再重播打字机动画。
	visible.Set(true)
	tt.Frame()
	if !hasText(tt, grown) {
		t.Fatalf("视图重建后正文应立即完整显示，不应重播打字机动画，实际看到：%v", tt.Texts())
	}

	s.mu.Lock()
	s.threads[0].IsRunning = false
	s.mu.Unlock()
	s.publishTimeline()
	tt.Frame()
	if !hasText(tt, grown) || hasText(tt, streamingCursor) || hasText(tt, "正在回复…") {
		t.Fatalf("结束后应保留完整正文并移除回复指示：%v", tt.Texts())
	}
}

// TestBeeTimelineReasoningNotReplayedAfterViewRecreated 验证浮窗视图重建后，
// 已经显示过的思考正文也不会重播打字机动画。
func TestBeeTimelineReasoningNotReplayedAfterViewRecreated(t *testing.T) {
	text := "子代理正在想一件事" + strings.Repeat("，还在想", 20)
	s := newChatState(NewFakeClient())
	s.mu.Lock()
	s.selectedThreadID = "h-birch"
	s.messages = []Message{{ID: "r-bee-reveal", Role: "assistant", Kind: "reasoning", Text: text, TurnIndex: 1}}
	s.markRevealBaselineLocked(s.messages)
	s.mu.Unlock()
	// 思考行的 live 记账是全局的，测试结束后清掉，免得影响别的用例。
	t.Cleanup(func() {
		reasoningWasLiveMu.Lock()
		delete(reasoningWasLive, "r-bee-reveal")
		reasoningWasLiveMu.Unlock()
	})
	bee := SwarmBee{ThreadID: "h-birch", Name: "Birch", Status: "running"}

	visible := true
	tt := ui.NewTester(func() {
		if !visible {
			return
		}
		renderBeeTimeline(s, bee)
	}, 900, 700)
	tt.Advance(3 * time.Second)
	if !hasText(tt, text) {
		t.Fatalf("逐字显示完成后应能看到完整思考正文，实际看到：%v", tt.Texts())
	}

	// 子代理又写了一段：会话状态进入“流式中”。
	growBeeMessage(s, text+"，又想了一段")
	tt.Frame()
	tt.Frame()
	tt.Advance(3 * time.Second)

	// 关掉浮窗再打开：视图重建，思考正文应立即完整出现。
	visible = false
	tt.Frame()
	visible = true
	tt.Frame()
	if !hasText(tt, text) {
		t.Fatalf("视图重建后思考正文应立即完整显示，不应重播打字机动画，实际看到：%v", tt.Texts())
	}
}

// TestBeeTimelineRevealStillAnimatesNewText 验证新到达的正文仍然逐字揭示。
func TestBeeTimelineRevealStillAnimatesNewText(t *testing.T) {
	setAppReduceMotion(t, false)
	base := "子代理已经写好的一段正文" + strings.Repeat("，继续写下去", 20)
	fresh := "子代理又写出来的一段新正文" + strings.Repeat("，还在写", 20)
	s := newBeeRevealState(base)
	bee := SwarmBee{ThreadID: "h-birch", Name: "Birch", Status: "running"}

	tt := ui.NewTester(func() {
		renderBeeTimeline(s, bee)
	}, 900, 700)
	tt.Advance(3 * time.Second)
	if !hasText(tt, base) {
		t.Fatalf("逐字显示完成后应能看到完整正文，实际看到：%v", tt.Texts())
	}

	// 新消息到达：逐字揭示，不应整段蹦出。
	s.mu.Lock()
	s.messages = append(s.messages, Message{ID: "a2", Role: "assistant", Kind: "text", Text: fresh, TurnIndex: 2})
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()
	tt.Frame()
	if hasText(tt, fresh) {
		t.Fatalf("新到达的正文应逐字揭示，不应整段蹦出，实际看到：%v", tt.Texts())
	}
	advanceRevealFrames(tt)
	if !hasText(tt, fresh) {
		t.Fatalf("逐字揭示完成后应能看到完整正文，实际看到：%v", tt.Texts())
	}
}
