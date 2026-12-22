package mcodeui

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	multiSessionThreadCount    = 4
	multiSessionMsgsPerThread  = 200
	multiSessionSelectedMarker = "MULTI_SESSION_SELECTED_MARKER"
)

// benchMultiSessionMessages 构造单个会话约 200 条混合消息（用户、助手、工具调用），
// 末尾保留一条未定稿的助手正文供流式增量更新。
func benchMultiSessionMessages(threadID string, selected bool) []Message {
	msgs := make([]Message, 0, multiSessionMsgsPerThread)
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	for i := 0; i < multiSessionMsgsPerThread-1; i++ {
		id := fmt.Sprintf("%s-m%d", threadID, i)
		turn := i/4 + 1
		switch i % 4 {
		case 0:
			msgs = append(msgs, Message{
				ID: id, Role: "user", Kind: "text", IsFinal: true, TurnIndex: turn,
				Text: "请核对第 " + strconv.Itoa(turn) + " 步的多会话流式渲染与侧栏更新。",
			})
		case 1:
			msgs = append(msgs, Message{
				ID: id, Role: "assistant", Kind: "text", IsFinal: true, TurnIndex: turn,
				Text: benchSwarmLongText(threadID + "-" + strconv.Itoa(turn)),
			})
		case 2:
			start := base.Add(time.Duration(i) * time.Second)
			done := start.Add(650 * time.Millisecond)
			msgs = append(msgs, Message{
				ID: id, Role: "tool", Kind: "tool", IsFinal: true, TurnIndex: turn,
				ToolName:        "bash",
				ToolStatus:      "completed",
				ToolInput:       `{"command":"go test ./internal/ui -run TestMultiSessionLoadHarness"}`,
				Text:            "ok  \tmcode/internal/ui\t0.650s\nexit code: 0\n",
				CreatedAt:       start.Format(time.RFC3339Nano),
				ToolCompletedAt: done.Format(time.RFC3339Nano),
			})
		default:
			msgs = append(msgs, Message{
				ID: id, Role: "assistant", Kind: "reasoning", IsFinal: true, TurnIndex: turn,
				Text: "第 " + strconv.Itoa(turn) + " 轮推理：检查时间线缓存、侧栏列表与输入框绑定。",
			})
		}
	}
	liveText := benchSwarmLongText(threadID + "-live")
	if selected {
		liveText = multiSessionSelectedMarker + "\n\n" + liveText
	}
	msgs = append(msgs, Message{
		ID:        threadID + "-live",
		Role:      "assistant",
		Kind:      "text",
		TurnIndex: multiSessionMsgsPerThread/4 + 1,
		Text:      liveText,
	})
	return msgs
}

func waitMultiSessionReady(tb testing.TB, what string, cond func() bool) {
	tb.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	tb.Fatalf("多会话负载场景未就绪：%s", what)
}

type multiSessionLoadState struct {
	s          *chatState
	tt         *ui.Tester
	selectedTh Thread
	bgThreads  []Thread
	bgBaseText map[string]string
	selBase    string
}

func newMultiSessionLoadState(tb testing.TB) *multiSessionLoadState {
	tb.Helper()

	lastModelSelectionMu.Lock()
	oldInterval := lastSelectionStatInterval
	lastSelectionStatInterval = time.Second
	lastModelSelectionMu.Unlock()
	tb.Cleanup(func() {
		lastModelSelectionMu.Lock()
		lastSelectionStatInterval = oldInterval
		lastModelSelectionMu.Unlock()
	})
	aiWorktreeRedetectInterval = 5 * time.Second
	tb.Cleanup(func() {
		aiWorktreeRedetectInterval = 0
	})

	fake := NewFakeClient()
	fake.SetProviders(benchSwarmProviders())

	now := time.Now()
	p := Project{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}
	threads := make([]Thread, 0, multiSessionThreadCount)
	bgBaseText := make(map[string]string, multiSessionThreadCount-1)
	var selBase string

	for i := 0; i < multiSessionThreadCount; i++ {
		id := fmt.Sprintf("t%d", i+1)
		th := Thread{
			ID:        id,
			ProjectID: p.ID,
			Title:     fmt.Sprintf("多会话负载-%d", i+1),
			UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
			IsRunning: i > 0,
		}
		threads = append(threads, th)
		msgs := benchMultiSessionMessages(id, i == 0)
		fake.SetMessages(id, msgs)
		lastText := msgs[len(msgs)-1].Text
		if i == 0 {
			selBase = lastText
		} else {
			bgBaseText[id] = lastText
		}
	}
	fake.SetProjectsAndThreads([]Project{p}, map[string][]Thread{p.ID: threads})

	var s *chatState
	view := Root(fake, func(cs *chatState) { s = cs })
	tb.Cleanup(s.close)
	st := NewSettingsState(tb.TempDir(), nil, s)
	setChatSettings(s, st)

	frozen := func() {
		c := ui.Current()
		c.DisableAnimations()
		view()
	}
	tt := ui.NewTester(frozen, 1920, 1080)

	waitMultiSessionReady(tb, "4 个会话与当前选中时间线加载", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.selectedThreadID == "t1" &&
			len(s.threads) == multiSessionThreadCount &&
			len(s.messages) >= multiSessionMsgsPerThread &&
			len(s.providers) > 0
	})

	// 热两帧：建立字体度量、侧栏与时间线稳态缓存。
	tt.Frame()
	tt.Frame()

	s.mu.Lock()
	collapsed := s.sidebarCollapsed
	s.mu.Unlock()
	if collapsed {
		tb.Fatal("预期侧栏默认展开，实际处于折叠状态")
	}
	if !hasText(tt, "消息输入框") {
		tb.Fatal("预期渲染完整聊天视图包含消息输入框")
	}
	if !hasText(tt, "多会话负载-2") {
		tb.Fatal("预期渲染侧栏会话列表包含多会话负载-2")
	}

	return &multiSessionLoadState{
		s:          s,
		tt:         tt,
		selectedTh: threads[0],
		bgThreads:  threads[1:],
		bgBaseText: bgBaseText,
		selBase:    selBase,
	}
}

func (m *multiSessionLoadState) pushBackgroundStream(i int) {
	th := m.bgThreads[i%len(m.bgThreads)]
	th.IsRunning = true
	msg := Message{
		ID:        th.ID + "-live",
		Role:      "assistant",
		Kind:      "text",
		TurnIndex: multiSessionMsgsPerThread/4 + 1,
		Text:      m.bgBaseText[th.ID] + "\n\n后台流式增量 " + strconv.Itoa(i) + "：继续输出任务进度。",
	}
	m.s.onWatchUpdate(ThreadUpdate{
		ThreadID: th.ID,
		Thread:   th,
		Messages: []Message{msg},
	})
}

func (m *multiSessionLoadState) pushSelectedStream(i int) {
	th := m.selectedTh
	th.IsRunning = true
	msg := Message{
		ID:        th.ID + "-live",
		Role:      "assistant",
		Kind:      "text",
		TurnIndex: multiSessionMsgsPerThread/4 + 1,
		Text:      m.selBase + "\n\n当前会话流式增量 " + strconv.Itoa(i) + "：继续输出回答正文。",
	}
	m.s.onWatchUpdate(ThreadUpdate{
		ThreadID: th.ID,
		Thread:   th,
		Messages: []Message{msg},
	})
}

func reportTesterStats(b *testing.B, before, after ui.Stats) {
	b.Helper()
	n := float64(b.N)
	b.ReportMetric(float64(after.Made-before.Made)/n, "rebuilds/op")
	b.ReportMetric(float64(after.Measured-before.Measured)/n, "measured/op")
	b.ReportMetric(float64(after.Arranged-before.Arranged)/n, "arranged/op")
	b.ReportMetric(float64(after.Painted-before.Painted)/n, "painted/op")
	b.ReportMetric(float64(after.Reused-before.Reused)/n, "reused/op")
	b.ReportMetric(float64(after.Bindings-before.Bindings)/n, "bindings/op")
}

// BenchmarkMultiSessionBackgroundStream 测量非当前会话流式更新并驱动一帧的开销。
func BenchmarkMultiSessionBackgroundStream(b *testing.B) {
	m := newMultiSessionLoadState(b)
	b.ReportAllocs()
	before := m.tt.Stats()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.pushBackgroundStream(i)
		m.tt.Frame()
	}
	b.StopTimer()
	after := m.tt.Stats()
	reportTesterStats(b, before, after)
}

// BenchmarkMultiSessionSelectedStream 测量当前选中会话流式更新并驱动一帧的开销。
func BenchmarkMultiSessionSelectedStream(b *testing.B) {
	m := newMultiSessionLoadState(b)
	b.ReportAllocs()
	before := m.tt.Stats()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m.pushSelectedStream(i)
		m.tt.Frame()
	}
	b.StopTimer()
	after := m.tt.Stats()
	reportTesterStats(b, before, after)
}

// TestMultiSessionLoadHarness 验证多会话负载基准场景可正常搭建并渲染选中会话消息。
func TestMultiSessionLoadHarness(t *testing.T) {
	m := newMultiSessionLoadState(t)
	for i := 0; i < 3; i++ {
		m.pushBackgroundStream(i)
		m.tt.Frame()
	}
	if !hasText(m.tt, multiSessionSelectedMarker) {
		t.Fatalf("预期渲染出当前选中会话消息标记 %q", multiSessionSelectedMarker)
	}
}

// TestSelectedStreamMeasureBudget 限定当前会话每次流式更新的平均测量次数。
func TestSelectedStreamMeasureBudget(t *testing.T) {
	const warmup, rounds, budget = 3, 50, 10
	m := newMultiSessionLoadState(t)
	for i := 0; i < warmup; i++ {
		m.pushSelectedStream(i)
		m.tt.Frame()
	}
	before := m.tt.Stats()
	for i := warmup; i < warmup+rounds; i++ {
		m.pushSelectedStream(i)
		m.tt.Frame()
	}
	avg := float64(m.tt.Stats().Measured-before.Measured) / rounds
	t.Logf("平均每次 Measured = %.2f", avg)
	if avg >= budget {
		t.Fatalf("平均每次 Measured = %.2f，预期小于 %d", avg, budget)
	}
}
