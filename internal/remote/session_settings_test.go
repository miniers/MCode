package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
	"mcode/internal/testenv"
)

// boolPtr 是测试辅助函数。
func testBoolPtr(b bool) *bool {
	return &b
}

// TestSessionSettings_ConciseRepliesInjection 测试 ConciseReplies 开启时注入引导，关闭时不注入，以及与 PromptDecorator 共存时的顺序。
func TestSessionSettings_ConciseRepliesInjection(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	var receivedPrompt string
	var promptMu sync.Mutex

	mock := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			promptMu.Lock()
			receivedPrompt = turn.Prompt
			promptMu.Unlock()
			emit(harness.Event{Type: harness.EventText, Text: "ok"})
			emit(harness.Event{Type: harness.EventDone, StopReason: "completed"})
			return nil
		},
	}
	backend.RegisterHarness(mock)

	// 1. 显式开启时，应该注入 ConciseRepliesPrompt。
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			ConciseRepliesEnabled: testBoolPtr(true),
		}}
	})
	thID := "thread-concise-replies-1"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID,
		Title:    "ConciseReplies Test 1",
		Provider: "mock",
	}, nil)

	_, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID,
		Text:     "请帮忙写一段代码",
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	promptMu.Lock()
	p1 := receivedPrompt
	promptMu.Unlock()

	if !strings.HasPrefix(p1, "[简洁回复与专注执行引导]") {
		t.Errorf("expected prompt to start with ConciseReplies guidance, got: %s", p1)
	}
	if !strings.Contains(p1, "请帮忙写一段代码") {
		t.Errorf("expected prompt to contain user text, got: %s", p1)
	}

	// 2. 测试与 PromptDecorator 共存的顺序：ConciseReplies 在最前，接着是 Decorator 注入，最后是用户提示词
	backend.SetPromptDecorator(func(threadID, prompt string) string {
		return "[Swarm Policy]\n\n" + prompt
	})

	thID2 := "thread-concise-replies-2"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID2,
		Title:    "ConciseReplies Test 2",
		Provider: "mock",
	}, nil)

	_, err = backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID2,
		Text:     "实现一个功能",
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	promptMu.Lock()
	p2 := receivedPrompt
	promptMu.Unlock()

	expectedPrefix := ConciseRepliesPrompt + "\n\n[Swarm Policy]\n\n"
	if !strings.HasPrefix(p2, expectedPrefix) {
		t.Errorf("expected ConciseReplies guidance before Swarm Policy and user prompt, got: %s", p2)
	}

	// 3. 关闭 ConciseReplies：不注入 ConciseRepliesPrompt
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			ConciseRepliesEnabled: testBoolPtr(false),
		}}
	})

	thID3 := "thread-concise-replies-3"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID3,
		Title:    "ConciseReplies Test 3",
		Provider: "mock",
	}, nil)

	_, err = backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID3,
		Text:     "关闭后的提示",
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	promptMu.Lock()
	p3 := receivedPrompt
	promptMu.Unlock()

	if strings.Contains(p3, "[简洁回复与专注执行引导]") {
		t.Errorf("expected no ConciseReplies guidance when disabled, got: %s", p3)
	}
	if !strings.HasPrefix(p3, "[Swarm Policy]\n\n") {
		t.Errorf("expected Swarm Policy at front when ConciseReplies is disabled, got: %s", p3)
	}
}

// TestSessionSettings_UsageLimitRecognition 测试额度错误识别及重置时间解析。
func TestSessionSettings_UsageLimitRecognition(t *testing.T) {
	// 1. isUsageLimitError 关键字匹配
	validErrors := []string{
		"Claude: usage limit reached for today",
		"You have hit your limit on fast requests",
		"error code: usage_limit_exceeded",
		"Monthly spend limit reached",
		"Account's rate limit reached",
		"HTTP 429 Too Many Requests",
		"status 402 Payment Required: out of credits",
		"Resource_exhausted: quota will reset soon",
		"insufficient_quota: exhausted your capacity",
	}
	for _, text := range validErrors {
		if !isUsageLimitError(text) {
			t.Errorf("expected %q to be recognized as usage limit error", text)
		}
	}

	invalidErrors := []string{
		"syntax error: unexpected token",
		"connection reset by peer",
		"context canceled",
		"file not found: main.go",
	}
	for _, text := range invalidErrors {
		if isUsageLimitError(text) {
			t.Errorf("expected %q NOT to be recognized as usage limit error", text)
		}
	}

	// 2. parseResetTime 时间解析
	now := time.Date(2026, 10, 17, 12, 0, 0, 0, time.UTC)

	// a. Unix 时间戳
	tsText := "usage limit reached | 1760702400"
	target, _, ok := parseResetTime(tsText, now)
	if !ok || target.Unix() != 1760702400 {
		t.Errorf("timestamp parsing failed, got %v (ok=%v)", target, ok)
	}

	// b. retry-after-ms 毫秒
	msText := "Provider requested retry-after-ms: 30000 wait"
	target, _, ok = parseResetTime(msText, now)
	if !ok || target.Sub(now) != 30*time.Second {
		t.Errorf("retry-after-ms parsing failed, diff: %v", target.Sub(now))
	}

	// c. 自然语言时长
	durText := "Please try again in ~158 min"
	target, _, ok = parseResetTime(durText, now)
	if !ok || target.Sub(now) != 158*time.Minute {
		t.Errorf("duration min parsing failed, diff: %v", target.Sub(now))
	}

	// d. 复合时长
	durText2 := "resets after 18h31m10s"
	target, _, ok = parseResetTime(durText2, now)
	expectedSec := 18*3600 + 31*60 + 10
	if !ok || target.Sub(now) != time.Duration(expectedSec)*time.Second {
		t.Errorf("compound duration parsing failed, diff: %v", target.Sub(now))
	}

	// e. 默认值
	target, delay, ok := parseResetTime("quota exceeded", now)
	if ok || delay != 60*time.Second {
		t.Errorf("expected fallback to 60s default, got delay=%v, ok=%v", delay, ok)
	}
}

// TestSessionSettings_AutoContinueAndCancel 测试开启 AutoContinueAfterLimit 时额度用尽自动续跑，以及用户发送/中断时取消等待。
func TestSessionSettings_AutoContinueAndCancel(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			AutoContinueAfterLimit: true,
		}}
	})

	var turnCount int
	var turnMu sync.Mutex

	mock := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			turnMu.Lock()
			turnCount++
			count := turnCount
			turnMu.Unlock()

			if count == 1 {
				// 第一轮因额度耗尽失败
				return errors.New("usage limit reached: please retry in 100ms")
			}
			// 第二轮（续跑）成功
			emit(harness.Event{Type: harness.EventText, Text: "resumed work completed"})
			emit(harness.Event{Type: harness.EventDone, StopReason: "completed"})
			return nil
		},
	}
	backend.RegisterHarness(mock)

	thID := "thread-auto-continue-1"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID,
		Title:    "Auto Continue Test",
		Provider: "mock",
	}, nil)

	// 1. 发送消息，第一轮失败，进入自动续跑排程
	_, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID,
		Text:     "开始执行长任务",
	})
	if err != nil {
		t.Fatalf("SendMessage failed: %v", err)
	}

	time.Sleep(50 * time.Millisecond)

	backend.mu.Lock()
	waitActive := backend.autoContinueWaits[thID] != nil
	backend.mu.Unlock()

	if !waitActive {
		t.Fatalf("expected autoContinueWait to be active after usage limit failure")
	}

	// 2. 测试取消：用户主动发消息时，取消自动续跑排程
	backend.cancelAutoContinue(thID)

	backend.mu.Lock()
	waitActiveAfterCancel := backend.autoContinueWaits[thID] != nil
	backend.mu.Unlock()

	if waitActiveAfterCancel {
		t.Errorf("expected autoContinueWait to be cancelled")
	}
}

// TestSessionSettings_QueueWhileRunning 测试 QueueWhileRunning 打开时，运行中发送消息退回到排队而非报错拒绝。
func TestSessionSettings_QueueWhileRunning(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	// 阻塞型 harness，使会话维持在 isRunning 状态
	blockCh := make(chan struct{})
	defer close(blockCh)

	mock := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			emit(harness.Event{Type: harness.EventText, Text: "working..."})
			<-blockCh
			emit(harness.Event{Type: harness.EventDone, StopReason: "completed"})
			return nil
		},
	}
	backend.RegisterHarness(mock)

	thID := "thread-queue-running"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID,
		Title:    "QueueWhileRunning Test",
		Provider: "mock",
	}, nil)

	// 启动第一轮
	_, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID,
		Text:     "任务 1",
	})
	if err != nil {
		t.Fatalf("SendMessage 1 failed: %v", err)
	}

	time.Sleep(20 * time.Millisecond)

	// 1. 插入关闭且 WhenRunning 为空时：运行中发消息应排队。
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{QueueWhileRunning: false}}
	})

	defaultRes, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID,
		Text:     "任务 2 (默认关闭)",
	})
	if err != nil {
		t.Fatalf("SendMessage with insert disabled failed: %v", err)
	}
	if defaultRes.Queued == nil || !*defaultRes.Queued || defaultRes.FollowUpID == nil {
		t.Errorf("expected queued result with insert disabled, got %+v", defaultRes)
	}

	// 2. 当 QueueWhileRunning 为 true：运行中发消息应自动排队入队，返回 Queued: true
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{QueueWhileRunning: true}}
	})

	res, err := backend.SendMessage(context.Background(), wire.SendMessageParams{
		ThreadID: thID,
		Text:     "任务 3 (开启排队)",
	})
	if err != nil {
		t.Fatalf("SendMessage with QueueWhileRunning=true failed: %v", err)
	}
	if res.Queued == nil || !*res.Queued {
		t.Errorf("expected res.Queued to be true, got: %+v", res.Queued)
	}
	if res.FollowUpID == nil {
		t.Errorf("expected res.FollowUpID to be set for queued message")
	}

	// 3. 当 QueueWhileRunning 为 true 时，QueueInterruptAndSend 也会退回排队而非打断轮次
	qRes, err := backend.QueueInterruptAndSend(context.Background(), wire.ThreadsQueueInterruptAndSendParams{
		ThreadID: thID,
		Text:     testStrPtr("任务 4 (InterruptAndSend)"),
	})
	if err != nil {
		t.Fatalf("QueueInterruptAndSend failed: %v", err)
	}
	if qRes.State != wire.ThreadsQueueInterruptStateQueued {
		t.Errorf("expected State to be queued, got: %s", qRes.State)
	}
}

// TestSessionSettings_InsertIntoRunningTurnFallsBackToQueue 验证开启「运行中的消息插入当前回合」后，
// Provider 未实现 harness.Steerer 时，运行中的普通消息退回排队而不是被拒绝。
func TestSessionSettings_InsertIntoRunningTurnFallsBackToQueue(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	started := make(chan struct{}, 1)
	mock := &mockHarness{
		kind: "mock",
		runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return ctx.Err()
		},
	}
	backend.RegisterHarness(mock)

	thID := "thread-insert-running-turn"
	backend.AddThread(wire.ThreadSummary{
		ID:       thID,
		Title:    "InsertIntoRunningTurn Test",
		Provider: "mock",
	}, nil)

	ctx := context.Background()
	if _, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thID, Text: "任务 1"}); err != nil {
		t.Fatalf("SendMessage 1 failed: %v", err)
	}
	<-started

	// 只开启插入开关，不开启 QueueWhileRunning：Provider 没有中途注入能力时仍应退回排队。
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{InsertIntoRunningTurn: true}}
	})

	res, err := backend.SendMessage(ctx, wire.SendMessageParams{ThreadID: thID, Text: "任务 2"})
	if err != nil {
		t.Fatalf("SendMessage with InsertIntoRunningTurn=true failed: %v", err)
	}
	if res.Queued == nil || !*res.Queued || res.FollowUpID == nil {
		t.Fatalf("expected running message to be queued when provider does not implement Steerer, got %+v", res)
	}

	backend.InterruptCurrent(ctx, thID)
	waitThreadIdle(t, backend, ctx, thID)
}

func testStrPtr(s string) *string {
	return &s
}

// TestSessionSettings_ShouldOfferCompact 测试 ShouldOfferCompact 判断逻辑。
func TestSessionSettings_ShouldOfferCompact(t *testing.T) {
	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()

	thID := "thread-compact-offer"
	pastTime := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339Nano)

	backend.AddThread(wire.ThreadSummary{
		ID:        thID,
		Title:     "Compact Offer Test",
		Provider:  "claude",
		UpdatedAt: pastTime,
	}, nil)

	// 设置 sessionID 与使用量
	backend.mu.Lock()
	backend.threads[thID].sessionID = "sess-12345"
	if backend.usage == nil {
		backend.usage = make(map[string]map[int]harness.Usage)
	}
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 190000, OutputTokens: 50000}, // 240,000 tokens >= 240,000
	}
	backend.mu.Unlock()

	// 1. 默认设置下（AskCompactBeforeResume 为 nil 默认开启）：应返回 true
	if !backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return true")
	}

	// 2. 如果 AskCompactBeforeResume 关闭：应返回 false
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			AskCompactBeforeResume: testBoolPtr(false),
		}}
	})
	if backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return false when AskCompactBeforeResume is false")
	}

	// 3. 恢复开启，但 tokens 不足 240,000：应返回 false
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			AskCompactBeforeResume: testBoolPtr(true),
		}}
	})
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 20000, OutputTokens: 10000}, // 30,000 tokens < 240,000
	}
	backend.mu.Unlock()

	if backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return false when tokens < 240,000")
	}

	// 4. 最新一轮带上下文窗口信息：上下文 25k / 窗口 32k，达到 70%（22.4k）阈值：应返回 true
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 20000, OutputTokens: 10000},
		1: {InputTokens: 24000, OutputTokens: 1000, ContextTokens: 25000, ContextWindow: 32000},
	}
	backend.mu.Unlock()

	if !backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return true for context 25k / window 32k")
	}

	// 5. 上下文占 20k、窗口 200k（未达 140k）：应返回 false
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 20000, OutputTokens: 10000},
		1: {InputTokens: 19000, OutputTokens: 1000, ContextTokens: 20000, ContextWindow: 200000},
	}
	backend.mu.Unlock()

	if backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return false for context 20k / window 200k")
	}

	// 6. 同一份上下文用量、但缺少窗口字段：按默认上限 240k 阈值判定（20,000 < 240,000）：应返回 false
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 20000, OutputTokens: 10000},
		1: {InputTokens: 19000, OutputTokens: 1000, ContextTokens: 20000},
	}
	backend.mu.Unlock()

	if backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return false when context window is missing")
	}

	// 7. 多轮累计 Input+Output 超过 240k，但最新一轮 ContextTokens=20k、ContextWindow=0：不提示
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 200000, OutputTokens: 50000},
		1: {InputTokens: 15000, OutputTokens: 5000, ContextTokens: 20000, ContextWindow: 0},
	}
	backend.mu.Unlock()

	if backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return false when cumulative > 240k but latest ContextTokens=20k and ContextWindow=0")
	}

	// 8. 最新一轮 ContextTokens=0、Input+Output=240k、ContextWindow=0：提示
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 10000, OutputTokens: 5000},
		1: {InputTokens: 200000, OutputTokens: 40000, ContextTokens: 0, ContextWindow: 0},
	}
	backend.mu.Unlock()

	if !backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return true when latest ContextTokens=0, Input+Output=240k, ContextWindow=0")
	}

	// 9. 设置 CompactSuggestMaxK=20 后，25k / 1M 窗口应达到 20k 上限并返回 true
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			AskCompactBeforeResume: testBoolPtr(true),
			CompactSuggestMaxK:     20,
		}}
	})
	backend.mu.Lock()
	backend.usage[thID] = map[int]harness.Usage{
		0: {InputTokens: 24000, OutputTokens: 1000, ContextTokens: 25000, ContextWindow: 1000000},
	}
	backend.mu.Unlock()

	if !backend.ShouldOfferCompact(thID) {
		t.Errorf("expected ShouldOfferCompact to return true when CompactSuggestMaxK=20 and context=25k / window=1M")
	}

	// 10. 运行中且刚刚活动过也要提示；自动化发起的一轮没有用户看着，不提示，用户发言后恢复。
	backend.mu.Lock()
	backend.threads[thID].summary.IsRunning = true
	backend.threads[thID].summary.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	backend.mu.Unlock()
	if !backend.ShouldOfferCompact(thID) {
		t.Error("运行中的会话应提示压缩")
	}
	backend.setUnattended(thID, true)
	if backend.ShouldOfferCompact(thID) {
		t.Error("没有用户看着的会话不应提示压缩")
	}
	backend.setUnattended(thID, false)

	// 11. 模型单独设置的触发点优先。
	backend.SetGeneralSettingsFunc(func() config.Config {
		cfg := config.Config{Session: config.SessionConfig{CompactSuggestMaxK: 20}}
		cfg.Models.SetModelPreference(config.ModelPin{Provider: "claude", ModelID: "default"}, config.ModelPreference{CompactAtK: 30})
		return cfg
	})
	if backend.ShouldOfferCompact(thID) {
		t.Error("未到模型单独设置的触发点时不应提示压缩")
	}
}

// TestCompactSuggestionThreshold 测试后端侧压缩建议阈值的窗口换算。
func TestCompactSuggestionThreshold(t *testing.T) {
	tests := []struct {
		name   string
		window int64
		want   int64
	}{
		{"窗口未知时用默认上限 240k", 0, 240000},
		{"32k 窗口取 70%", 32000, 22400},
		{"200k 窗口取 70%（140k）", 200000, 140000},
		{"1M 窗口受默认上限 240k 封顶", 1000000, 240000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := (config.SessionConfig{}).CompactSuggestThreshold(tc.window); got != tc.want {
				t.Errorf("SessionConfig{}.CompactSuggestThreshold(%d) = %d, want %d", tc.window, got, tc.want)
			}
		})
	}
}

// TestReplyLanguagePromptFollowsLocale 验证 "ui" 模式跟随界面语言标签，同时保留 zh-CN / en / off 的原有行为。
func TestReplyLanguagePromptFollowsLocale(t *testing.T) {
	prev := locale.Current()
	t.Cleanup(func() {
		locale.SetLocaleFunc(func() string { return prev })
	})

	locale.SetLocaleFunc(func() string { return "zh-Hans" })
	if got := ReplyLanguagePrompt(config.ReplyLanguageUI); got != ReplyLanguageReminder {
		t.Fatalf("ReplyLanguagePrompt(ui) under zh-Hans = %q, want %q", got, ReplyLanguageReminder)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageZhCN); got != ReplyLanguageReminder {
		t.Fatalf("ReplyLanguagePrompt(zh-CN) under zh-Hans = %q, want %q", got, ReplyLanguageReminder)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageEn); got != replyLanguageReminderEn {
		t.Fatalf("ReplyLanguagePrompt(en) under zh-Hans = %q, want %q", got, replyLanguageReminderEn)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageOff); got != "" {
		t.Fatalf("ReplyLanguagePrompt(off) under zh-Hans = %q, want empty", got)
	}

	locale.SetLocaleFunc(func() string { return "en" })
	if got := ReplyLanguagePrompt(config.ReplyLanguageUI); got != replyLanguageReminderEn {
		t.Fatalf("ReplyLanguagePrompt(ui) under en = %q, want %q", got, replyLanguageReminderEn)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageZhCN); got != ReplyLanguageReminder {
		t.Fatalf("ReplyLanguagePrompt(zh-CN) under en = %q, want %q", got, ReplyLanguageReminder)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageEn); got != replyLanguageReminderEn {
		t.Fatalf("ReplyLanguagePrompt(en) under en = %q, want %q", got, replyLanguageReminderEn)
	}
	if got := ReplyLanguagePrompt(config.ReplyLanguageOff); got != "" {
		t.Fatalf("ReplyLanguagePrompt(off) under en = %q, want empty", got)
	}
}

func containsHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

// TestPromptsFollowReplyLanguage 验证简洁回复引导、Plan 前缀/格式与附件引导语随回复语言切换。
func TestPromptsFollowReplyLanguage(t *testing.T) {
	testenv.TempHome(t)
	project := t.TempDir()
	attachDirRoot := t.TempDir()
	attachFile := filepath.Join(attachDirRoot, "notes.txt")
	if err := os.WriteFile(attachFile, []byte("hello"), 0600); err != nil {
		t.Fatalf("write attachFile: %v", err)
	}
	attachFolder := filepath.Join(attachDirRoot, "docs")
	if err := os.MkdirAll(attachFolder, 0755); err != nil {
		t.Fatalf("mkdir attachFolder: %v", err)
	}

	hub := NewStreamHub(StreamHubOptions{Interval: 10 * time.Millisecond})
	defer hub.Close()

	backend := NewMemoryBackend(hub)
	defer backend.Close()
	backend.SetDataDir(t.TempDir())

	h := &planExitTestHarness{
		hostTools: true,
		mockHarness: mockHarness{
			kind: "vibe",
			runFunc: func(ctx context.Context, turn harness.Turn, emit func(harness.Event)) error {
				emit(harness.Event{Type: harness.EventText, Text: "ok"})
				emit(harness.Event{Type: harness.EventDone, StopReason: "completed"})
				return nil
			},
		},
	}
	backend.SetHarness(h, project, harness.ModeAgent)
	backend.SetGuidanceBuilder(func(string) string { return "" })

	replyLang := config.ReplyLanguageEn
	var readablePlanSetting *bool
	backend.SetGeneralSettingsFunc(func() config.Config {
		return config.Config{Session: config.SessionConfig{
			ConciseRepliesEnabled: testBoolPtr(true),
			ReplyLanguage:         &replyLang,
			ReadablePlanEnabled:   readablePlanSetting,
		}}
	})

	thID := "thread-prompts-follow-reply-lang"
	backend.AddThread(wire.ThreadSummary{
		ID:              thID,
		Title:           "Prompts Follow Reply Language",
		Provider:        "vibe",
		InteractionMode: "plan",
	}, nil)

	ctx := context.Background()
	localCtx := WithLocalUpload(ctx)
	sendPlanWithAttachments := func(text string) string {
		t.Helper()
		attFile, err := backend.RegisterPathAttachment(localCtx, attachFile, "")
		if err != nil {
			t.Fatalf("RegisterPathAttachment file failed: %v", err)
		}
		attDir, err := backend.RegisterPathAttachment(localCtx, attachFolder, "")
		if err != nil {
			t.Fatalf("RegisterPathAttachment dir failed: %v", err)
		}
		before := len(h.getTurnCalls())
		if _, err := backend.SendMessage(ctx, wire.SendMessageParams{
			ThreadID:    thID,
			Text:        text,
			Attachments: []string{attFile.AttachmentID, attDir.AttachmentID},
		}); err != nil {
			t.Fatalf("SendMessage failed: %v", err)
		}
		waitThreadIdle(t, backend, ctx, thID)
		calls := h.getTurnCalls()
		if len(calls) != before+1 {
			t.Fatalf("expected %d turn calls, got %d", before+1, len(calls))
		}
		return calls[before].Prompt
	}

	enPrompt := sendPlanWithAttachments("Create a plan for this feature")
	for _, want := range []string{
		"[Concise replies and focused execution]",
		"Plan mode is active:",
		"exit_plan_mode",
		"Let the length follow the task",
		"## Implementation details",
		"- [x] change",
		"(recommended)",
		"The user attached these local files; read them with your file tools:",
		" (folder)",
	} {
		if !strings.Contains(enPrompt, want) {
			t.Errorf("en prompt missing %q, got:\n%s", want, enPrompt)
		}
	}
	if containsHan(enPrompt) {
		t.Errorf("en prompt built-in sections must not contain Han characters, got:\n%s", enPrompt)
	}

	replyLang = config.ReplyLanguageZhCN
	readablePlan := false
	readablePlanSetting = &readablePlan
	if prompt := sendPlanWithAttachments("Native plan"); strings.Contains(prompt, "## 执行细节") || !strings.Contains(prompt, "当前为 Plan 模式：") {
		t.Errorf("关闭易读计划后只应保留 Plan 模式约束, got:\n%s", prompt)
	}
	readablePlanSetting = nil
	zhPrompt := sendPlanWithAttachments("Plan in Chinese")
	for _, want := range []string{
		ConciseRepliesPrompt,
		"当前为 Plan 模式：",
		"exit_plan_mode",
		"篇幅跟着任务走",
		"## 执行细节",
		"- [x] 改动",
		"用户附带了以下本地文件附件，可使用文件读取工具查看：",
		"（文件夹）",
	} {
		if !strings.Contains(zhPrompt, want) {
			t.Errorf("zh-CN prompt missing %q, got:\n%s", want, zhPrompt)
		}
	}
	if strings.Contains(zhPrompt, "## Implementation details") || strings.Contains(zhPrompt, "The user attached these local files") {
		t.Errorf("zh-CN prompt must not contain English built-in sections, got:\n%s", zhPrompt)
	}
}
