package remote

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"mcode/internal/harness"
	"mcode/internal/providernotice"
	"mcode/internal/remote/wire"
)

const retryTestThread = "11111111-1111-4111-8111-111111111111"

// retryFixture 用可控时钟与手动触发的定时器驱动自动重试。
type retryFixture struct {
	t       *testing.T
	backend *MemoryBackend
	mu      sync.Mutex
	now     time.Time
	timers  []*retryTimer
	prompts []string
	failure string // 非空时每轮都以它失败
}

type retryTimer struct {
	delay   time.Duration
	fn      func()
	stopped bool
}

func newRetryFixture(t *testing.T, failure string, summary wire.ThreadSummary) *retryFixture {
	t.Helper()
	hub := NewStreamHub(StreamHubOptions{Interval: time.Millisecond})
	t.Cleanup(hub.Close)
	f := &retryFixture{t: t, backend: NewMemoryBackend(hub), now: time.Unix(1_700_000_000, 0).UTC(), failure: failure}
	t.Cleanup(f.backend.Close)
	f.backend.mu.Lock()
	f.backend.clock = func() time.Time { f.mu.Lock(); defer f.mu.Unlock(); return f.now }
	f.backend.afterFunc = func(d time.Duration, fn func()) func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		tm := &retryTimer{delay: d, fn: fn}
		f.timers = append(f.timers, tm)
		return func() bool { f.mu.Lock(); defer f.mu.Unlock(); was := !tm.stopped; tm.stopped = true; return was }
	}
	f.backend.mu.Unlock()
	f.backend.RegisterHarness(&mockHarness{kind: "mock", runFunc: func(_ context.Context, turn harness.Turn, emit func(harness.Event)) error {
		f.mu.Lock()
		f.prompts = append(f.prompts, turn.Prompt)
		failure := f.failure
		f.mu.Unlock()
		if failure != "" {
			return errors.New(failure)
		}
		emit(harness.Event{Type: harness.EventText, Text: "ok"})
		emit(harness.Event{Type: harness.EventDone, StopReason: "completed"})
		return nil
	}})
	summary.ID, summary.Title, summary.Provider = retryTestThread, "重试测试", "mock"
	f.backend.AddThread(summary, nil)
	return f
}

func (f *retryFixture) turns() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.prompts) }

func (f *retryFixture) progress() *wire.ThreadAutoRetry {
	f.backend.mu.Lock()
	defer f.backend.mu.Unlock()
	return f.backend.summaryForPublishLocked(f.backend.threads[retryTestThread]).AutoRetry
}

// waitTurn 等第 n 轮结束。
func (f *retryFixture) waitTurn(n int) {
	f.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		f.backend.mu.Lock()
		idle := f.backend.threads[retryTestThread].phase == phaseIdle
		f.backend.mu.Unlock()
		if idle && f.turns() >= n {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("等第 %d 轮结束超时，已跑 %d 轮", n, f.turns())
		}
		time.Sleep(time.Millisecond)
	}
}

func (f *retryFixture) send() {
	f.t.Helper()
	if _, err := f.backend.SendMessage(context.Background(), wire.SendMessageParams{ThreadID: retryTestThread, Text: "跑一下测试"}); err != nil {
		f.t.Fatal(err)
	}
}

// fire 推进时钟并触发延时为 delay 的未停止定时器，返回是否找到。
func (f *retryFixture) fire(delay time.Duration) bool {
	f.mu.Lock()
	var hit *retryTimer
	for _, tm := range f.timers {
		if !tm.stopped && tm.delay == delay {
			hit = tm
		}
	}
	if hit == nil {
		f.mu.Unlock()
		return false
	}
	hit.stopped = true
	f.now = f.now.Add(delay)
	f.mu.Unlock()
	hit.fn()
	return true
}

const retryTestFailure = "429 Too Many Requests"

// TestCapacityRetryLadder 验证满载错误按 5s、10s、20s、40s、80s 重发，次数用完后停下。
func TestCapacityRetryLadder(t *testing.T) {
	f := newRetryFixture(t, retryTestFailure, wire.ThreadSummary{})
	f.send()
	for i := range providernotice.RetryMaxAttempts {
		f.waitTurn(i + 1)
		p := f.progress()
		if p == nil || p.NextAt == "" || p.Attempt != i+1 || p.MessageID == "" {
			t.Fatalf("第 %d 次等待的进度 = %+v", i+1, p)
		}
		if !f.fire(providernotice.RetryDelay(i)) {
			t.Fatalf("第 %d 次没有安排 %v 的定时器", i+1, providernotice.RetryDelay(i))
		}
	}
	f.waitTurn(providernotice.RetryMaxAttempts + 1)
	if p := f.progress(); p == nil || p.NextAt != "" || p.Attempt != providernotice.RetryMaxAttempts {
		t.Fatalf("次数用完后的进度 = %+v", p)
	}
	if got := f.turns(); got != providernotice.RetryMaxAttempts+1 {
		t.Fatalf("总轮数 = %d", got)
	}
}

// TestCapacityRetryRecovers 验证重试成功后清掉进度。
func TestCapacityRetryRecovers(t *testing.T) {
	f := newRetryFixture(t, retryTestFailure, wire.ThreadSummary{})
	f.send()
	f.waitTurn(1)
	f.mu.Lock()
	f.failure = ""
	f.mu.Unlock()
	if !f.fire(5 * time.Second) {
		t.Fatal("没有安排重试")
	}
	f.waitTurn(2)
	if p := f.progress(); p != nil {
		t.Fatalf("成功后仍有进度 %+v", p)
	}
}

// TestCapacityRetryStops 验证取消、用户另发消息、归档都会让等待中的重试作废。
func TestCapacityRetryStops(t *testing.T) {
	cases := []struct {
		name  string
		stop  func(f *retryFixture)
		turns int
	}{
		{"取消", func(f *retryFixture) {
			if err := f.backend.CancelAutoRetry(retryTestThread, "别的消息"); err != nil || f.progress() == nil {
				t.Fatalf("取消别的消息不应生效: %v", err)
			}
			if err := f.backend.CancelAutoRetry(retryTestThread, f.progress().MessageID); err != nil {
				t.Fatal(err)
			}
		}, 1},
		{"用户另发消息", func(f *retryFixture) {
			f.mu.Lock()
			f.failure = ""
			f.mu.Unlock()
			f.send()
			f.waitTurn(2)
		}, 2},
		{"归档", func(f *retryFixture) {
			f.backend.mu.Lock()
			f.backend.threads[retryTestThread].summary.IsArchived = true
			f.backend.mu.Unlock()
			f.fire(5 * time.Second)
		}, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRetryFixture(t, retryTestFailure, wire.ThreadSummary{})
			f.send()
			f.waitTurn(1)
			tc.stop(f)
			if p := f.progress(); p != nil {
				t.Fatalf("进度应清空，实际 %+v", p)
			}
			if f.fire(5 * time.Second) {
				t.Fatal("定时器应已停止")
			}
			if got := f.turns(); got != tc.turns {
				t.Fatalf("轮数 = %d, want %d", got, tc.turns)
			}
		})
	}
}

// TestCapacityRetryNotArmed 验证等不到恢复的额度窗口、子代理与看板任务不自动重试。
func TestCapacityRetryNotArmed(t *testing.T) {
	parent, task := "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"
	cases := []struct {
		name, failure string
		summary       wire.ThreadSummary
	}{
		{"额度窗口", "You've hit your 5-hour limit · resets 9:50am (UTC)", wire.ThreadSummary{}},
		{"普通错误", "connection refused by policy", wire.ThreadSummary{}},
		{"子代理", retryTestFailure, wire.ThreadSummary{ParentThreadID: &parent, IsHelper: true}},
		{"看板任务", retryTestFailure, wire.ThreadSummary{TaskID: &task}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newRetryFixture(t, tc.failure, tc.summary)
			f.send()
			f.waitTurn(1)
			if p := f.progress(); p != nil {
				t.Fatalf("不应安排重试，实际 %+v", p)
			}
		})
	}
}

// TestSessionAlertWaitsForAutoRetry 验证等待自动重试时不报失败，次数用完后才报。
func TestSessionAlertWaitsForAutoRetry(t *testing.T) {
	d := NewSessionAlertDetector()
	observe := func(s wire.ThreadSummary) bool {
		s.ID = retryTestThread
		_, ok := d.Observe(retryTestThread, "thread.summary", s)
		return ok
	}
	observe(wire.ThreadSummary{IsRunning: true})
	if observe(wire.ThreadSummary{Attention: "failed", LastErrorText: retryTestFailure, AutoRetry: &wire.ThreadAutoRetry{MessageID: "e1", Attempt: 1, NextAt: "2026-01-01T00:00:00Z"}}) {
		t.Fatal("等待重试时不应提醒")
	}
	if !observe(wire.ThreadSummary{Attention: "failed", LastErrorText: retryTestFailure, AutoRetry: &wire.ThreadAutoRetry{MessageID: "e1", Attempt: 5}}) {
		t.Fatal("次数用完后应提醒")
	}
}
