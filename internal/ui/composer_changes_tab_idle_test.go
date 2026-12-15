package mcodeui

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"mcode/internal/testenv"
)

func diffStatsCallsFor(fake *FakeClient, threadID string) int {
	calls := 0
	for _, id := range fake.DiffStatsCalls() {
		if id == threadID {
			calls++
		}
	}
	return calls
}

func waitDiffStatsLoaded(t *testing.T, s *chatState, threadID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, _, _, ok := threadChangeStatsFor(s, threadID); ok {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("会话 %s 的改动统计未加载", threadID)
}

func waitDiffStatsIdle(t *testing.T, s *chatState, threadID string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		threadChangeStatsMu.Lock()
		st := threadChangeStatsStates[s]
		var entry *threadChangeStatsEntry
		if st != nil {
			entry = st.byThread[threadID]
		}
		idle := entry != nil && !entry.loading && !entry.loadedAt.IsZero()
		threadChangeStatsMu.Unlock()
		if idle {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("会话 %s 的改动统计后台加载未完成", threadID)
}

func useShortThreadChangeStatsTTL(t *testing.T, ttl, slack time.Duration) {
	t.Helper()
	threadChangeStatsMu.Lock()
	prevTTL := threadChangeStatsTTL
	prevSlack := threadChangeStatsIdleSlack
	threadChangeStatsTTL = ttl
	threadChangeStatsIdleSlack = slack
	threadChangeStatsMu.Unlock()
	t.Cleanup(func() {
		threadChangeStatsMu.Lock()
		threadChangeStatsTTL = prevTTL
		threadChangeStatsIdleSlack = prevSlack
		threadChangeStatsMu.Unlock()
	})
}

// TestThreadChangeStatsIdleStopsAfterSixHours 验证空闲 TTL 刷新在会话结束超过 6 小时后停止，
// 结束时间未知或仍在 6 小时内时仍按 TTL 刷新。
func TestThreadChangeStatsIdleStopsAfterSixHours(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })

	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitDiffStatsLoaded(t, s, "t1")
	waitDiffStatsIdle(t, s, "t1")
	base := diffStatsCallsFor(fake, "t1")

	expireTTL := func() {
		threadChangeStatsMu.Lock()
		defer threadChangeStatsMu.Unlock()
		entry := threadChangeStatsStates[s].byThread["t1"]
		entry.loadedAt = time.Now().Add(-threadChangeStatsTTL - time.Second)
	}

	// 结束已超过 6 小时：不再按 TTL 重拉。
	expireTTL()
	s.ensureThreadChangeStats("t1", false, time.Now().Add(-7*time.Hour))
	time.Sleep(30 * time.Millisecond)
	if got := diffStatsCallsFor(fake, "t1"); got != base {
		t.Fatalf("结束超过 6 小时后 DiffStats 调用次数 = %d，期望仍为 %d", got, base)
	}

	// 结束时间未知：缺时间不能停刷。
	s.ensureThreadChangeStats("t1", false, time.Time{})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && diffStatsCallsFor(fake, "t1") == base {
		time.Sleep(2 * time.Millisecond)
	}
	waitDiffStatsIdle(t, s, "t1")
	base = diffStatsCallsFor(fake, "t1")
	if base < 2 {
		t.Fatalf("结束时间未知时 DiffStats 调用次数 = %d，期望至少 2", base)
	}

	// 结束在 6 小时内：继续按 TTL 刷新。
	expireTTL()
	s.ensureThreadChangeStats("t1", false, time.Now().Add(-5*time.Hour))
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && diffStatsCallsFor(fake, "t1") == base {
		time.Sleep(2 * time.Millisecond)
	}
	waitDiffStatsIdle(t, s, "t1")
	if got := diffStatsCallsFor(fake, "t1"); got != base+1 {
		t.Fatalf("结束 5 小时时 DiffStats 调用次数 = %d，期望 %d", got, base+1)
	}
}

// TestThreadChangeStatsUnchangedSkipsInvalidate 验证空闲重拉拿到相同数字时不请求重绘，
// 数字确实变化时才重绘一次。
func TestThreadChangeStatsUnchangedSkipsInvalidate(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })
	s.invalidateGen.Store(0)

	waitGen := func(want uint64) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) && s.invalidateGen.Load() < want {
			time.Sleep(2 * time.Millisecond)
		}
		if got := s.invalidateGen.Load(); got != want {
			t.Fatalf("invalidate 次数 = %d，期望 %d", got, want)
		}
	}

	expireTTL := func() {
		threadChangeStatsMu.Lock()
		defer threadChangeStatsMu.Unlock()
		entry := threadChangeStatsStates[s].byThread["t1"]
		entry.loadedAt = time.Now().Add(-threadChangeStatsTTL - time.Second)
	}

	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitDiffStatsLoaded(t, s, "t1")
	waitDiffStatsIdle(t, s, "t1")
	waitGen(1)
	calls := diffStatsCallsFor(fake, "t1")

	// 数字未变：照常落地但不重绘。
	expireTTL()
	s.ensureThreadChangeStats("t1", false, time.Time{})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && diffStatsCallsFor(fake, "t1") == calls {
		time.Sleep(2 * time.Millisecond)
	}
	if got := diffStatsCallsFor(fake, "t1"); got != calls+1 {
		t.Fatalf("空闲重拉 DiffStats 调用次数 = %d，期望 %d", got, calls+1)
	}
	waitDiffStatsIdle(t, s, "t1")
	if got := s.invalidateGen.Load(); got != 1 {
		t.Fatalf("数字未变时 invalidate 次数 = %d，期望仍为 1", got)
	}

	// 数字变化：重绘一次并读到新数字。
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 2, Additions: 5, Deletions: 1})
	expireTTL()
	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitGen(2)
	waitDiffStatsIdle(t, s, "t1")
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if add, del, files, ok := threadChangeStatsFor(s, "t1"); ok && add == 5 && del == 1 && files == 2 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	add, del, files, ok := threadChangeStatsFor(s, "t1")
	t.Fatalf("统计 = %d/%d/%d ok=%v，期望 5/1/2 true", add, del, files, ok)
}

// TestThreadChangeStatsResumesAfterRun 验证结束超过 6 小时后停掉的空闲检查，
// 会话再跑完一轮（数字未变、不会因此重绘）会重新挂上。
func TestThreadChangeStatsResumesAfterRun(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })

	s.ensureThreadChangeStats("t1", false, time.Now().Add(-7*time.Hour))
	waitDiffStatsLoaded(t, s, "t1")

	threadChangeStatsMu.Lock()
	entry := threadChangeStatsStates[s].byThread["t1"]
	hadTimer := entry.idleRefresh != nil
	threadChangeStatsMu.Unlock()
	if hadTimer {
		t.Fatal("结束超过 6 小时后不应挂空闲定时器")
	}

	// 再跑一轮并结束，数字不变：定时器必须重新挂上。
	s.ensureThreadChangeStats("t1", true, time.Time{})
	s.ensureThreadChangeStats("t1", false, time.Now())
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		threadChangeStatsMu.Lock()
		entry = threadChangeStatsStates[s].byThread["t1"]
		ready := entry != nil && !entry.loading && entry.idleRefresh != nil
		threadChangeStatsMu.Unlock()
		if ready {
			waitDiffStatsIdle(t, s, "t1")
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("会话再结束后空闲定时器没有重新挂上")
}

// TestThreadChangeStatsIdleZeroDiffOverSixHoursDoesNotArmTimer 验证会话结束超 6 小时且无改动（0/0/0）时，
// 首次加载完成后不得挂空闲定时器。
func TestThreadChangeStatsIdleZeroDiffOverSixHoursDoesNotArmTimer(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })

	s.ensureThreadChangeStats("t1", false, time.Now().Add(-7*time.Hour))
	waitDiffStatsLoaded(t, s, "t1")
	waitDiffStatsIdle(t, s, "t1")

	threadChangeStatsMu.Lock()
	entry := threadChangeStatsStates[s].byThread["t1"]
	hadTimer := entry.idleRefresh != nil
	threadChangeStatsMu.Unlock()
	if hadTimer {
		t.Fatal("结束超 6 小时且零改动时不应挂空闲定时器")
	}
}

// TestThreadChangeStatsIdleTimerRefreshesWithoutRedraw 验证空闲定时器到期后自动触发后台重拉：
// 数字未变时不触发重绘，数字变化后才触发重绘并继续挂下一轮定时器。
func TestThreadChangeStatsIdleTimerRefreshesWithoutRedraw(t *testing.T) {
	testenv.TempHome(t)
	useShortThreadChangeStatsTTL(t, 20*time.Millisecond, 5*time.Millisecond)

	fake := NewFakeClient()
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	s.invalidateGen.Store(0)
	_ = s.composerAuxSignal()

	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitDiffStatsLoaded(t, s, "t1")
	waitDiffStatsIdle(t, s, "t1")
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && s.invalidateGen.Load() < 1 {
		time.Sleep(2 * time.Millisecond)
	}
	if got := s.invalidateGen.Load(); got != 1 {
		t.Fatalf("首次加载后 invalidate 次数 = %d，期望 1", got)
	}
	s.mu.Lock()
	auxAfterFirst := s.composerView.auxDataPub.seq
	s.mu.Unlock()
	auxSigAfterFirst := s.composerAuxSignal().Peek()

	// 不手动再调 ensureThreadChangeStats，等待空闲定时器自动触发至少一次重拉。
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && diffStatsCallsFor(fake, "t1") < 2 {
		time.Sleep(2 * time.Millisecond)
	}
	if got := diffStatsCallsFor(fake, "t1"); got < 2 {
		t.Fatalf("空闲定时器未触发第二次 DiffStats，calls = %d", got)
	}
	waitDiffStatsIdle(t, s, "t1")
	if got := s.invalidateGen.Load(); got != 1 {
		t.Fatalf("数字未变时定时器重拉不应重绘，invalidate = %d，期望 1", got)
	}
	s.mu.Lock()
	auxAfterUnchanged := s.composerView.auxDataPub.seq
	s.mu.Unlock()
	if auxAfterUnchanged != auxAfterFirst || s.composerAuxSignal().Peek() != auxSigAfterFirst {
		t.Fatalf("数字未变时不应发布 aux 刷新: seq %d->%d, sig %d->%d",
			auxAfterFirst, auxAfterUnchanged, auxSigAfterFirst, s.composerAuxSignal().Peek())
	}

	// 数字变化后，定时器下一轮自动重拉并重绘。
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 2, Additions: 5, Deletions: 1})
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if add, del, files, ok := threadChangeStatsFor(s, "t1"); ok && add == 5 && del == 1 && files == 2 {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	waitDiffStatsIdle(t, s, "t1")
	if add, del, files, ok := threadChangeStatsFor(s, "t1"); !ok || add != 5 || del != 1 || files != 2 {
		t.Fatalf("定时器刷新后统计 = %d/%d/%d ok=%v，期望 5/1/2 true", add, del, files, ok)
	}
	if got := s.invalidateGen.Load(); got < 2 {
		t.Fatalf("数字变化后 invalidate 次数 = %d，期望至少 2", got)
	}
	threadChangeStatsMu.Lock()
	entry := threadChangeStatsStates[s].byThread["t1"]
	hasTimer := entry != nil && entry.idleRefresh != nil
	threadChangeStatsMu.Unlock()
	if !hasTimer {
		t.Fatal("数字变化后仍应继续挂上空闲定时器")
	}
}

// TestThreadChangeStatsReleaseAndEvictStopTimers 验证关窗释放与缓存淘汰均会停掉空闲定时器，
// 且不会在释放后继续触发 DiffStats。
func TestThreadChangeStatsReleaseAndEvictStopTimers(t *testing.T) {
	testenv.TempHome(t)
	useShortThreadChangeStatsTTL(t, 20*time.Millisecond, 5*time.Millisecond)

	fake := NewFakeClient()
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 1, Additions: 1, Deletions: 1})
	s, _ := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(func() { releaseThreadChangeStats(s) })

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()

	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitDiffStatsLoaded(t, s, "t1")
	waitDiffStatsIdle(t, s, "t1")
	callsBeforeRelease := diffStatsCallsFor(fake, "t1")

	releaseThreadChangeStats(s)
	time.Sleep(60 * time.Millisecond)
	if got := diffStatsCallsFor(fake, "t1"); got != callsBeforeRelease {
		t.Fatalf("releaseThreadChangeStats 后定时器仍触发了 DiffStats: before=%d after=%d", callsBeforeRelease, got)
	}

	// 验证缓存淘汰时停掉被淘汰条目的定时器。
	s2, _ := buildRoot(fake)
	t.Cleanup(s2.close)
	t.Cleanup(func() { releaseThreadChangeStats(s2) })

	s2.ensureThreadChangeStats("t-old", false, time.Time{})
	waitDiffStatsLoaded(t, s2, "t-old")
	waitDiffStatsIdle(t, s2, "t-old")

	threadChangeStatsMu.Lock()
	oldEntry := threadChangeStatsStates[s2].byThread["t-old"]
	if oldEntry == nil || oldEntry.idleRefresh == nil {
		threadChangeStatsMu.Unlock()
		t.Fatal("淘汰前旧条目应挂有空闲定时器")
	}
	oldEntry.loadedAt = time.Now().Add(-time.Hour)
	threadChangeStatsMu.Unlock()

	for i := 1; i <= kThreadChangeStatsCache; i++ {
		id := fmt.Sprintf("t-evict-timer-%d", i)
		s2.ensureThreadChangeStats(id, false, time.Time{})
		waitDiffStatsLoaded(t, s2, id)
		waitDiffStatsIdle(t, s2, id)
	}

	threadChangeStatsMu.Lock()
	_, stillPresent := threadChangeStatsStates[s2].byThread["t-old"]
	oldTimerCleared := oldEntry.idleRefresh == nil
	threadChangeStatsMu.Unlock()
	if stillPresent {
		t.Fatal("旧条目应已被缓存淘汰")
	}
	if !oldTimerCleared {
		t.Fatal("被淘汰条目的空闲定时器未停止并清零")
	}
}

// TestThreadEndedAtThreadScopeAndConcurrentUpsert 验证 threadEndedAt 仅返回当前选中会话的结束时间，
// 且与并发 UpsertMessages 原地写切片之间无数据竞争。
func TestThreadEndedAtThreadScopeAndConcurrentUpsert(t *testing.T) {
	completed1 := "2026-12-01T10:00:00Z"
	completed2 := "2026-12-01T10:05:00Z"
	want := time.Date(2026, 12, 1, 10, 5, 0, 0, time.UTC)

	s := &chatState{
		selectedThreadID: "t1",
		messages: []Message{
			{ID: "u1", Role: "user", TurnID: "turn-1", TurnIndex: 0, TurnStatus: "completed", TurnCompletedAt: completed1},
			{ID: "a1", Role: "assistant", TurnID: "turn-2", TurnIndex: 1, TurnStatus: "completed", TurnCompletedAt: completed2},
		},
	}

	if got := threadEndedAt(s, "t1"); !got.Equal(want) {
		t.Fatalf("选中会话 t1 的 threadEndedAt = %v，期望 %v", got, want)
	}
	if got := threadEndedAt(s, "t2"); !got.IsZero() {
		t.Fatalf("非当前会话 t2 的 threadEndedAt = %v，期望零值", got)
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for i := 0; i < 300; i++ {
			s.mu.Lock()
			s.messages = UpsertMessages(s.messages, []Message{{
				ID:              "a1",
				Role:            "assistant",
				Text:            fmt.Sprintf("stream-%d", i),
				TurnID:          "turn-2",
				TurnIndex:       1,
				TurnStatus:      "completed",
				TurnCompletedAt: completed2,
			}}, nil)
			s.mu.Unlock()
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 300; i++ {
			if got := threadEndedAt(s, "t1"); !got.Equal(want) {
				t.Errorf("并发读取 threadEndedAt = %v，期望 %v", got, want)
				return
			}
		}
	}()
	wg.Wait()
}
