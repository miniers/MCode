package mcodeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/providernotice"
)

// TestErrorRetryInFlight 验证「重试中」标记只能被同一个错误消息占用一次，重置后可再次占用。
func TestErrorRetryInFlight(t *testing.T) {
	const id = "e-err-retry-inflight"
	if !beginErrorRetry(id) {
		t.Fatalf("首次应标记成功")
	}
	if !errorRetryInProgress(id) {
		t.Fatalf("标记后应读作进行中")
	}
	if beginErrorRetry(id) {
		t.Fatalf("进行中不应再次标记成功")
	}
	finishErrorRetry(nil, id)
	if errorRetryInProgress(id) {
		t.Fatalf("清除后不应再是进行中")
	}
	if !beginErrorRetry(id) {
		t.Fatalf("清除后应能再次标记")
	}
	finishErrorRetry(nil, id)
}

// newRetryTestState 起一个带指定消息的界面，返回 Root 内部真实使用的 chatState。
func newRetryTestState(t *testing.T, msgs []Message) (*FakeClient, *chatState, *ui.Tester) {
	t.Helper()
	fake := NewFakeClient()
	fake.SetMessages("t1", msgs)
	var s *chatState
	tt := ui.NewTester(Root(fake, func(cs *chatState) { s = cs }), 1000, 700)
	waitFor(t, tt, func() bool { return s != nil && s.chatSelectedThreadID() == "t1" })
	return fake, s, tt
}

// TestOnlyLatestErrorShowsRetry 验证只有最新一条错误才提供「继续」入口。
func TestOnlyLatestErrorShowsRetry(t *testing.T) {
	msgs := []Message{
		{ID: "u1", Role: "user", Text: "帮我改配置"},
		{ID: "e1", Role: "assistant", Text: "连接中断"},
		{ID: "u2", Role: "user", Text: "再试一次"},
		{ID: "e2", Role: "assistant", Text: "还是失败"},
	}
	if errorRetryVisible(errorIsLastMessage(msgs, msgs[1]), false) {
		t.Fatalf("不是最新一条错误时不应显示继续")
	}
	if !errorRetryVisible(errorIsLastMessage(msgs, msgs[3]), false) {
		t.Fatalf("最新一条错误应显示继续")
	}
	if errorRetryVisible(errorIsLastMessage(msgs, msgs[3]), true) {
		t.Fatalf("会话运行中不应显示继续")
	}
}

// TestRetrySendsContinuationPrompt 验证点「继续」发的是从中断处继续的提示，而不是重发上一条用户消息。
func TestRetrySendsContinuationPrompt(t *testing.T) {
	errMsg := Message{ID: "e1", Role: "assistant", Text: "连接中断", TurnIndex: 1, IsFinal: true}
	fake, s, tt := newRetryTestState(t, []Message{
		{ID: "u1", Role: "user", Text: "帮我改一下配置", TurnIndex: 1, IsFinal: true},
		errMsg,
	})
	waitFor(t, tt, func() bool { return hasText(tt, "连接中断") })
	fake.ResetCalls()

	retryErrorMessage(s, errMsg)
	waitFor(t, tt, func() bool { return fake.SendCalls() > 0 })

	if got := fake.LastSentText(); got != providernotice.Continue {
		t.Fatalf("继续按钮发出的文案 = %q, want %q", got, providernotice.Continue)
	}
	if got := fake.LastSentText(); strings.Contains(got, "帮我改一下配置") {
		t.Fatalf("继续按钮不应重发上一条用户消息，实际发出 %q", got)
	}
}

// claudeUsageWindowText 是 Claude 5 小时额度窗口的真实错误原文。
const claudeUsageWindowText = "API Error: Request rejected (429) · Claude Code: You've hit your 5-hour limit · resets 9:50am (UTC)"

// usageWindowRetryMessage 造一条会渲染额度窗口横幅的错误消息。
func usageWindowRetryMessage() Message {
	return Message{ID: "e1", Role: "assistant", Kind: "error", Text: claudeUsageWindowText, ErrKind: errKindRateLimited, TurnIndex: 1, IsFinal: true}
}

// TestUsageWindowBannerSkipsAutoRetry 验证额度窗口横幅只说明不自动重试，并给出手动「继续」。
func TestUsageWindowBannerSkipsAutoRetry(t *testing.T) {
	_, _, tt := newRetryTestState(t, []Message{
		{ID: "u1", Role: "user", Text: "跑一下测试", TurnIndex: 1, IsFinal: true},
		usageWindowRetryMessage(),
	})
	waitFor(t, tt, func() bool { return hasText(tt, "不会自动重试") })
	if hasText(tt, "取消自动重试") {
		t.Fatalf("额度窗口不应显示取消按钮，当前文案: %q", tt.Texts())
	}
}
