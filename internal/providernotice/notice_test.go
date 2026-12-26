package providernotice

import (
	"testing"
	"time"

	"mcode/internal/harness"
)

type notice struct{ Text, ErrKind string }

// TestClassifyText 覆盖三类供应商提示的分类与未命中情形。
func TestClassifyText(t *testing.T) {
	cases := []struct {
		name string
		text string
		want Kind
	}{
		{"英文限流", "429 Too Many Requests: rate limit exceeded", RateLimit},
		{"中文限流", "请求过于频繁，已被限流", RateLimit},
		{"裸 429", "provider returned 429", RateLimit},
		{"英文额度", "You hit your usage limit. Resets in 2h30m", Quota},
		{"中文额度", "当前账号额度已用完，请稍后重试", Quota},
		{"余额不足", "账户余额不足，请充值", Quota},
		{"英文未登录", "401 Unauthorized: not logged in", Auth},
		{"claude 未登录原文", "出错：Not logged in · Please run /login", Auth},
		{"提示运行 login", "Invalid API key · Please run /login", Auth},
		{"中文未登录", "请先登录后再发送消息", Auth},
		{"普通错误不分类", "连接失败：connection reset by peer", None},
		{"空文本不分类", "   ", None},
		{"长数字里不含状态码", "turn 242990 finished", None},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := classifyText(tc.text)
			if got != tc.want {
				t.Fatalf("classifyText(%q) = %v, want %v", tc.text, got, tc.want)
			}
		})
	}
}

// TestResetHint 覆盖重置提示的几种写法与解析不到时返回空串。
func TestResetHint(t *testing.T) {
	cases := []struct {
		name string
		text string
		want string
	}{
		{"英文时长组合", "rate limit reached, resets in 2h30m", "2h30m"},
		{"英文秒", "Rate limit exceeded, try again in 30s", "30s"},
		{"英文分钟单词", "usage limit reached, retry in ~5 minutes", "5m"},
		{"中文秒", "请求过于频繁，30 秒后重试", "30s"},
		{"中文小时", "额度已用完，2 小时后重置", "2h"},
		{"中文天", "配额用尽，3 天后恢复", "3d"},
		{"具体时刻", "resets at 3:00 pm", "3:00 pm"},
		{"中文重置时间", "重置时间：15:30", "15:30"},
		{"解析不到", "请检查网络连接", ""},
		{"空文本", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResetHint(tc.text); got != tc.want {
				t.Fatalf("ResetHint(%q) = %q, want %q", tc.text, got, tc.want)
			}
		})
	}
}

// TestClassifyErrKind 验证后端上报的失败类别优先于原文关键词：
// 类别明确时不再靠文本猜（原文可能没有任何关键词），判断不出的类别与空串仍回退到关键词。
func TestClassifyErrKind(t *testing.T) {
	cases := []struct {
		name    string
		message notice
		want    Kind
	}{
		{"未登录（原文无关键词）", notice{Text: "出错：process exited unexpectedly", ErrKind: harness.ErrKindAuthRequired}, Auth},
		{"API key 被拒绝", notice{Text: "401", ErrKind: harness.ErrKindAPIKeyRejected}, Auth},
		{"限流（原文写的是额度）", notice{Text: "额度已用完", ErrKind: harness.ErrKindRateLimited}, RateLimit},
		{"上下文已满（原文无关键词）", notice{Text: "出错：prompt is too long", ErrKind: harness.ErrKindContextExhausted}, Context},
		{"只有关键词", notice{Text: "Rate limit exceeded, resets in 45m"}, RateLimit},
		{"兜底类别回退关键词", notice{Text: "not logged in", ErrKind: "api_error"}, Auth},
		{"未知类别回退关键词", notice{Text: "请求过于频繁", ErrKind: "some_future_kind"}, RateLimit},
		{"都没命中", notice{Text: "连接失败：connection reset by peer"}, None},
		{"空消息", notice{}, None},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := Classify(tc.message.ErrKind, tc.message.Text)
			if got != tc.want {
				t.Fatalf("Classify(%+v) = %v, want %v", tc.message, got, tc.want)
			}
		})
	}

	// 类别明确时不解析重置时机：错误原文里的时长与限流无关，猜出来的时间会误导。
	if _, hint := Classify(harness.ErrKindAuthRequired, "resets in 45m"); hint != "" {
		t.Fatalf("resetHint = %q, want empty for explicit err kind", hint)
	}
}

// TestRetryDelay 验证退避节奏是 5s、10s、20s、40s、80s 且到顶后不再增长。
func TestRetryDelay(t *testing.T) {
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, 80 * time.Second, 80 * time.Second}
	for i, w := range want {
		if got := RetryDelay(i); got != w {
			t.Fatalf("RetryDelay(%d) = %v, want %v", i, got, w)
		}
	}
	if got := RetryDelay(-3); got != 5*time.Second {
		t.Fatalf("RetryDelay(-3) = %v, want 5s", got)
	}
}

// TestRetryWorthwhile 验证只有等得到恢复的满载/限流错误才值得自动重试。
func TestRetryWorthwhile(t *testing.T) {
	cases := []struct {
		name string
		msg  notice
		want bool
	}{
		{"满载", notice{Text: "请求过于频繁，已被限流"}, true},
		{"普通错误", notice{Text: "连接中断"}, false},
		{"登录失效", notice{Text: "401 Unauthorized"}, false},
		{"额度用尽", notice{Text: "You hit your usage limit"}, false},
		{"Claude 5 小时窗口", notice{Text: "API Error: Request rejected (429) · Claude Code: You've hit your 5-hour limit · resets 9:50am (UTC)", ErrKind: harness.ErrKindRateLimited}, false},
		{"长重置提示", notice{Text: "Rate limit exceeded, resets in 45m"}, false},
		{"短重置提示", notice{Text: "429 Too Many Requests, try again in 30s"}, true},
		{"短暂额度容量", notice{Text: "You have exhausted your capacity on this model. Your quota will reset after 2s"}, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind, _ := Classify(tc.msg.ErrKind, tc.msg.Text)
			if got := RetryWorthwhile(kind, tc.msg.Text); got != tc.want {
				t.Fatalf("RetryWorthwhile(%v, %q) = %v, want %v", kind, tc.msg.Text, got, tc.want)
			}
		})
	}
}
