package mcodeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/providernotice"
)

// TestProviderNoticeActionHint 验证各类横幅的底部指引：未登录按类别区分终端登录与设置页登录，
// 上下文已满提示新建会话或压缩；其余分类没有额外指引。
func TestProviderNoticeActionHint(t *testing.T) {
	cases := []struct {
		name    string
		kind    providernotice.Kind
		errKind string
		want    string
		opens   bool
	}{
		{"未分类未登录", providernotice.Auth, "", "登录已失效。", true},
		{"后端判出未登录走终端指引", providernotice.Auth, errKindAuthRequired, "请在终端运行 claude /login 重新登录后再发送。", false},
		{"API key 被拒绝", providernotice.Auth, errKindAPIKeyRejected, "API Key 无效或已过期。", true},
		{"上下文已满", providernotice.Context, errKindContextExhausted, "上下文已满，请新建会话或使用 /compact 后再发送。", false},
		{"限流无指引", providernotice.RateLimit, errKindRateLimited, "", false},
		{"额度无指引", providernotice.Quota, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := providerNoticeActionHint(tc.kind, tc.errKind); got != tc.want {
				t.Fatalf("providerNoticeActionHint(%v, %q) = %q, want %q", tc.kind, tc.errKind, got, tc.want)
			}
			if got := providerNoticeOpensSettings(tc.kind, tc.errKind); got != tc.opens {
				t.Fatalf("providerNoticeOpensSettings(%v, %q) = %v, want %v", tc.kind, tc.errKind, got, tc.opens)
			}
		})
	}
}

func TestProviderNoticeSettingsButton(t *testing.T) {
	resetSettingsWindowForTest()
	t.Cleanup(resetSettingsWindowForTest)
	owner := newChatState(NewFakeClient())
	t.Cleanup(owner.close)
	st := NewSettingsState(settingsTestDir(t), nil, owner)
	setChatSettings(owner, st)
	owner.mu.Lock()
	owner.selectedThreadID = "t1"
	owner.threads = []Thread{{ID: "t1", Provider: "claude"}}
	owner.mu.Unlock()
	tt := ui.NewTester(func() {
		renderProviderNoticeBanner(owner, Message{ID: "e1", Text: "401", ErrKind: errKindAPIKeyRejected}, providernotice.Auth, "")
	}, 600, 300)
	waitFor(t, tt, func() bool { _, ok := tt.Find("打开供应商设置"); return ok })
	if err := tt.Click("打开供应商设置"); err != nil {
		t.Fatalf("点击供应商设置失败：%v", err)
	}
	st.mu.Lock()
	page, sheet, provider := st.currentPage, st.openSheet, st.providerRows.currentProvider
	st.mu.Unlock()
	if page != "models" || sheet != "provider" || provider != "claude" {
		t.Fatalf("供应商设置错误：页面 %q，面板 %q，供应商 %q", page, sheet, provider)
	}
}

// rateLimitRetryMessage 造一条会渲染满载横幅的错误消息。
// 后端把这类中断写成 Role "assistant" + Kind "error" 的消息（工具结果与正文都还在），
// 只有 Kind 是 "error" 时才会走 renderErrorMessage 的横幅分支。
func rateLimitRetryMessage() Message {
	return Message{ID: "e1", Role: "assistant", Kind: "error", Text: "429 Too Many Requests: rate limit exceeded", ErrKind: errKindRateLimited, TurnIndex: 1, IsFinal: true}
}

// TestRateLimitBannerCancelStopsAutoRetry 验证取消交给宿主处理，宿主清掉进度后横幅改为手动「继续」。
func TestRateLimitBannerCancelStopsAutoRetry(t *testing.T) {
	fake, s, tt := newRetryTestState(t, []Message{
		{ID: "u1", Role: "user", Text: "跑一下测试", TurnIndex: 1, IsFinal: true},
		rateLimitRetryMessage(),
	})
	waitFor(t, tt, func() bool { return hasText(tt, "429 Too Many Requests: rate limit exceeded") })
	setTestAutoRetry(s, AutoRetry{MessageID: "e1", Attempt: 1, NextAt: tt.Now().Add(time.Minute)})
	waitFor(t, tt, func() bool { return hasText(tt, "取消自动重试") })
	fake.ResetCalls()
	if err := tt.Click("取消自动重试"); err != nil {
		t.Fatalf("点不到取消按钮: %v", err)
	}
	waitFor(t, tt, func() bool { return fake.CanceledAutoRetry() == "t1/e1" })
	setTestAutoRetry(s, AutoRetry{})
	waitFor(t, tt, func() bool { return !hasText(tt, "取消自动重试") && hasText(tt, "继续") })
	if got := fake.SendCalls(); got != 0 {
		t.Fatalf("界面不应自己重发，实际发了 %d 次", got)
	}
}

// TestRateLimitBannerExhausted 验证宿主上报次数用完后给出说明与手动「继续」。
func TestRateLimitBannerExhausted(t *testing.T) {
	_, s, tt := newRetryTestState(t, []Message{
		{ID: "u1", Role: "user", Text: "跑一下测试", TurnIndex: 1, IsFinal: true},
		rateLimitRetryMessage(),
	})
	waitFor(t, tt, func() bool { return hasText(tt, "429 Too Many Requests: rate limit exceeded") })
	setTestAutoRetry(s, AutoRetry{MessageID: "e1", Attempt: providernotice.RetryMaxAttempts})
	waitFor(t, tt, func() bool { return hasText(tt, locale.T("tlBannerAutoRetryExhausted")) })
}

// setTestAutoRetry 模拟宿主推送带自动重试进度的会话摘要。
func setTestAutoRetry(s *chatState, retry AutoRetry) {
	s.mu.Lock()
	for i := range s.threads {
		if s.threads[i].ID == s.selectedThreadID {
			s.threads[i].AutoRetry = retry
		}
	}
	s.messagesRev++
	s.mu.Unlock()
	s.publishTimeline()
	s.invalidate()
}

// TestUIReview4CapacityRetryCountdownAndCancelButton 验证：
// 1. remaining=3.5s 时请求的重绘间隔不超过 1s（精确为 0.5s 对齐整秒跳变），且倒计时按秒更新；
// 2. 取消按钮使用固定文案「取消自动重试」，不再重复带秒数；
// 3. 倒计时结束后不再登记悬空定时器/重绘。
func TestUIReview4CapacityRetryCountdownAndCancelButton(t *testing.T) {
	if got := capacityRetryRedrawDelay(3500 * time.Millisecond); got <= 0 || got > time.Second || got != 500*time.Millisecond {
		t.Fatalf("capacityRetryRedrawDelay(3.5s) = %v, want 500ms (<= 1s)", got)
	}

	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	msg := rateLimitRetryMessage()
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", Title: "测试会话"}}
	s.messages = []Message{
		{ID: "u1", Role: "user", Text: "跑一下测试", TurnIndex: 1, IsFinal: true},
		msg,
	}
	s.mu.Unlock()

	var frames int
	tt := ui.NewTester(func() {
		if frames == 0 {
			s.threads[0].AutoRetry = AutoRetry{MessageID: msg.ID, Attempt: 1, NextAt: ui.Current().Now().Add(5 * time.Second)}
		}
		frames++
		renderProviderNoticeBanner(s, msg, providernotice.RateLimit, "")
	}, 700, 300)
	tt.Frame()
	if !hasText(tt, "将在 5 秒后自动重试") {
		t.Fatalf("初始应显示 5 秒倒计时，当前文案: %q", tt.Texts())
	}
	if !hasText(tt, "取消自动重试") {
		t.Fatalf("取消按钮应显示「取消自动重试」，当前文案: %q", tt.Texts())
	}
	for _, txt := range tt.Texts() {
		if strings.HasPrefix(txt, "取消自动重试") && txt != "取消自动重试" {
			t.Fatalf("取消按钮不应包含秒数，实际文案: %q", txt)
		}
	}

	// 推进 1.5s，此时 remaining = 3.5s，当前帧仍显示 4 秒，并应登记 <= 1s（0.5s）后的重绘。
	tt.Advance(1500 * time.Millisecond)
	tt.Frame()
	if !hasText(tt, "将在 4 秒后自动重试") {
		t.Fatalf("推进 1.5s 后应显示 4 秒，当前文案: %q", tt.Texts())
	}

	// 再推进 0.5s（不超过 1s），应当触发重绘并把倒计时更新为 3 秒。
	tt.Advance(500 * time.Millisecond)
	if !hasText(tt, "将在 3 秒后自动重试") {
		t.Fatalf("remaining=3.5s 后在 1s 内（0.5s）应重绘更新到 3 秒，当前文案: %q", tt.Texts())
	}

	// 等完剩余 3s 到点后由宿主重发，界面不再登记重绘。
	tt.Advance(3 * time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("到点后不应有未决重绘")
	}
	framesAfterDone := frames
	tt.Advance(5 * time.Second)
	if frames != framesAfterDone {
		t.Fatalf("到点后不应再触发重绘，多跑了 %d 帧", frames-framesAfterDone)
	}
}
