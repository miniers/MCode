package mcodeui

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestTimelineHoverZeroBindingsBudget 验证时间线消息行的 Hover 与无入场历史行均不产生多余节点或 binding 执行，
// 且 GroupHover 能正常点亮隐藏的操作栏。
func TestTimelineHoverZeroBindingsBudget(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	oldTS := time.Unix(1_000_000, 0).Add(-time.Hour)
	userMsg := Message{
		ID:        "hist-u1",
		Role:      "user",
		Text:      "请帮我总结一下这段历史消息。",
		CreatedAt: oldTS.UTC().Format(time.RFC3339),
		TurnIndex: 1,
		IsFinal:   true,
	}
	assistantMsg := Message{
		ID:        "hist-a1",
		Role:      "assistant",
		Text:      "这是一条已完成的历史助手回复，用于测试零 binding 悬停。",
		CreatedAt: oldTS.Add(time.Second).UTC().Format(time.RFC3339),
		TurnIndex: 1,
		IsFinal:   true,
	}

	tt := ui.NewTester(func() {
		ui.Effect(func() { ensureChatMarkdown(s) })
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(Space4), style.Gap(Space4)).Children(func() {
			renderUserMessage(s, userMsg)
			renderMessageItem(s, assistantMsg, "", "", true, false, TokenUsage{}, 0, false)
			ui.Box().Key("blank-tail").Label("blank-tail").Style(style.Width(style.Fill), style.Height(80))
		})
	}, 720, 480)
	tt.Frame()

	uTextBox, ok := tt.Find(userMsg.Text)
	if !ok {
		t.Fatalf("找不到用户消息文本，texts=%v", tt.Texts())
	}
	aTextBox, ok := tt.Find(assistantMsg.Text)
	if !ok {
		t.Fatalf("找不到助手消息文本，texts=%v", tt.Texts())
	}
	blankBox, ok := tt.Find("blank-tail")
	if !ok {
		t.Fatalf("找不到尾部空白区")
	}

	// 先移到空白区建立基线
	tt.MoveTo(blankBox.Center())
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("历史消息静止时不应继续请求下一帧")
	}
	beforeImg := append([]byte(nil), tt.Image().Pix...)
	before := tt.Stats()

	// 依次悬停用户消息与助手消息再离开
	tt.MoveTo(uTextBox.Center())
	userHoveredImg := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(beforeImg, userHoveredImg) {
		t.Fatal("悬停用户消息行时操作栏（GroupHover）未发生视觉变化")
	}

	tt.MoveTo(aTextBox.Center())
	assistantHoveredImg := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(beforeImg, assistantHoveredImg) {
		t.Fatal("悬停助手消息行时操作栏（GroupHover）未发生视觉变化")
	}

	tt.MoveTo(blankBox.Center())
	after := tt.Stats()

	if got := after.Made - before.Made; got != 0 {
		t.Fatalf("悬停消息行创建了 %d 个新节点，期望 0", got)
	}
	if got := after.Bindings - before.Bindings; got != 0 {
		t.Fatalf("悬停消息行执行了 %d 次 binding，期望 0", got)
	}
	assertReactiveClean(t, tt, "timeline_rows_")
}
