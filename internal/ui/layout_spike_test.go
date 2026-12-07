package mcodeui

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type layoutSpikeRow struct {
	op       string
	measured int
	arranged int
	shaped   int
	made     int
	allocKB  float64
}

func settleLayoutFrames(tt *ui.Tester) {
	for i := 0; i < 20; i++ {
		prev := tt.Stats()
		tt.Frame()
		cur := tt.Stats()
		if cur.Measured == prev.Measured &&
			cur.Arranged == prev.Arranged &&
			cur.Shaped == prev.Shaped &&
			cur.Made == prev.Made {
			return
		}
	}
}

func measureLayoutSpikeOp(t *testing.T, m *multiSessionLoadState, op, marker string, fn func()) layoutSpikeRow {
	t.Helper()
	settleLayoutFrames(m.tt)

	var memBefore, memAfter runtime.MemStats
	runtime.ReadMemStats(&memBefore)
	before := m.tt.Stats()

	fn()
	settleLayoutFrames(m.tt)

	after := m.tt.Stats()
	runtime.ReadMemStats(&memAfter)

	if marker != "" && !hasText(m.tt, marker) {
		t.Fatalf("%s 后未找到当前会话消息文本 %q", op, marker)
	}

	var allocBytes uint64
	if memAfter.TotalAlloc > memBefore.TotalAlloc {
		allocBytes = memAfter.TotalAlloc - memBefore.TotalAlloc
	}
	return layoutSpikeRow{
		op:       op,
		measured: after.Measured - before.Measured,
		arranged: after.Arranged - before.Arranged,
		shaped:   after.Shaped - before.Shaped,
		made:     after.Made - before.Made,
		allocKB:  float64(allocBytes) / 1024.0,
	}
}

func TestLayoutSpikeScenarios(t *testing.T) {
	m := newMultiSessionLoadState(t)
	rows := make([]layoutSpikeRow, 0, 11)

	// a. 切换到另一个有 200 条消息的会话
	rows = append(rows, measureLayoutSpikeOp(t, m, "a. 切换到会话 t2", "第 t2-live 步核对结果", func() {
		m.s.selectThread("t2")
		waitMultiSessionReady(t, "切换到 t2", func() bool {
			m.s.mu.Lock()
			defer m.s.mu.Unlock()
			return m.s.selectedThreadID == "t2" &&
				m.s.timelineLoadingThread == "" &&
				len(m.s.messages) >= multiSessionMsgsPerThread
		})
	}))

	// b. 再切回原会话
	rows = append(rows, measureLayoutSpikeOp(t, m, "b. 切回原会话 t1", multiSessionSelectedMarker, func() {
		m.s.selectThread("t1")
		waitMultiSessionReady(t, "切回 t1", func() bool {
			m.s.mu.Lock()
			defer m.s.mu.Unlock()
			return m.s.selectedThreadID == "t1" &&
				m.s.timelineLoadingThread == "" &&
				len(m.s.messages) >= multiSessionMsgsPerThread
		})
	}))

	// c. 当前会话追加一条助手消息（经 onWatchUpdate，同时将 IsRunning 置为 true）
	rows = append(rows, measureLayoutSpikeOp(t, m, "c. 当前会话追加助手消息", multiSessionSelectedMarker, func() {
		m.pushSelectedStream(1)
	}))

	// d. 当前会话从运行中变成结束（IsRunning: true -> false）
	rows = append(rows, measureLayoutSpikeOp(t, m, "d. 当前会话运行中变结束", multiSessionSelectedMarker, func() {
		th := m.selectedTh
		th.IsRunning = false
		msg := Message{
			ID:        th.ID + "-live",
			Role:      "assistant",
			Kind:      "text",
			IsFinal:   true,
			TurnIndex: multiSessionMsgsPerThread/4 + 1,
			Text:      m.selBase + "\n\n当前会话流式增量 1：继续输出回答正文。",
		}
		m.s.onWatchUpdate(ThreadUpdate{
			ThreadID: th.ID,
			Thread:   th,
			Messages: []Message{msg},
		})
	}))

	// e. 当前会话 Swarm 状态变化：先预设一个 running bee 并稳定，再测 running -> completed
	hp := getSwarmPanelState(m.s)
	swarmPanelMu.Lock()
	hp.setStateLocked(SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: m.selectedTh.ID,
		Bees: []SwarmBee{
			{ThreadID: "bee-1", Index: 1, Name: "BeeOne", Status: "running", StartedAt: time.Now().Add(-10 * time.Second)},
		},
	})
	swarmPanelMu.Unlock()
	publishSwarmState(m.s)

	rows = append(rows, measureLayoutSpikeOp(t, m, "e. Swarm bee running->completed", multiSessionSelectedMarker, func() {
		swarmPanelMu.Lock()
		hp.setStateLocked(SwarmState{
			Available:    true,
			Enabled:      true,
			LeadThreadID: m.selectedTh.ID,
			Bees: []SwarmBee{
				{ThreadID: "bee-1", Index: 1, Name: "BeeOne", Status: "completed", StartedAt: time.Now().Add(-10 * time.Second)},
			},
		})
		swarmPanelMu.Unlock()
		publishSwarmState(m.s)
	}))

	// f. 窗口宽度改变 1px，再改变 40px
	rows = append(rows, measureLayoutSpikeOp(t, m, "f1. 窗口宽度 +1px", multiSessionSelectedMarker, func() {
		m.tt.Resize(1921, 1080)
	}))
	rows = append(rows, measureLayoutSpikeOp(t, m, "f2. 窗口宽度 +40px", multiSessionSelectedMarker, func() {
		m.tt.Resize(1961, 1080)
	}))

	// g. 侧栏折叠再展开
	rows = append(rows, measureLayoutSpikeOp(t, m, "g1. 侧栏折叠", multiSessionSelectedMarker, func() {
		m.s.toggleSidebar()
	}))
	rows = append(rows, measureLayoutSpikeOp(t, m, "g2. 侧栏展开", multiSessionSelectedMarker, func() {
		m.s.toggleSidebar()
	}))

	// h. 打开再关闭右侧 inspector
	rows = append(rows, measureLayoutSpikeOp(t, m, "h1. 打开右侧 inspector", multiSessionSelectedMarker, func() {
		toggleInspector(m.s)
	}))
	rows = append(rows, measureLayoutSpikeOp(t, m, "h2. 关闭右侧 inspector", multiSessionSelectedMarker, func() {
		toggleInspector(m.s)
	}))

	var sb strings.Builder
	sb.WriteString("\n操作                              | measured | arranged | shaped |   Made |    分配 KB\n")
	sb.WriteString("----------------------------------+----------+----------+--------+--------+-----------\n")
	for _, r := range rows {
		fmt.Fprintf(&sb, "%-33s | %8d | %8d | %6d | %6d | %10.1f\n",
			r.op, r.measured, r.arranged, r.shaped, r.made, r.allocKB)
	}
	t.Log(sb.String())
}
