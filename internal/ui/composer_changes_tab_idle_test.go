package mcodeui

import (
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
	base := diffStatsCallsFor(fake, "t1")

	expireTTL := func() {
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

	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitDiffStatsLoaded(t, s, "t1")
	waitGen(1)
	calls := diffStatsCallsFor(fake, "t1")

	// 数字未变：照常落地但不重绘。
	entry := threadChangeStatsStates[s].byThread["t1"]
	entry.loadedAt = time.Now().Add(-threadChangeStatsTTL - time.Second)
	s.ensureThreadChangeStats("t1", false, time.Time{})
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && diffStatsCallsFor(fake, "t1") == calls {
		time.Sleep(2 * time.Millisecond)
	}
	if got := diffStatsCallsFor(fake, "t1"); got != calls+1 {
		t.Fatalf("空闲重拉 DiffStats 调用次数 = %d，期望 %d", got, calls+1)
	}
	// 等回写完成：loading 由在途请求持有，落地后应被清掉。
	callsDone := diffStatsCallsFor(fake, "t1")
	for time.Now().Before(deadline) {
		threadChangeStatsMu.Lock()
		loading := threadChangeStatsStates[s].byThread["t1"].loading
		threadChangeStatsMu.Unlock()
		if !loading && diffStatsCallsFor(fake, "t1") == callsDone {
			break
		}
		time.Sleep(2 * time.Millisecond)
	}
	if got := s.invalidateGen.Load(); got != 1 {
		t.Fatalf("数字未变时 invalidate 次数 = %d，期望仍为 1", got)
	}

	// 数字变化：重绘一次并读到新数字。
	fake.SetThreadDiffStats("t1", ThreadDiffStats{Files: 2, Additions: 5, Deletions: 1})
	entry = threadChangeStatsStates[s].byThread["t1"]
	entry.loadedAt = time.Now().Add(-threadChangeStatsTTL - time.Second)
	s.ensureThreadChangeStats("t1", false, time.Time{})
	waitGen(2)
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
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("会话再结束后空闲定时器没有重新挂上")
}
