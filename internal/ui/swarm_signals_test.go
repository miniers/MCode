package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSwarmNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	s := newFloatTestState(t)
	tt := ui.NewTester(func() { renderSwarmBeeFloats(s) }, 1600, 900)
	tt.Frame()
	if !hasText(tt, "Birch") {
		t.Fatal("未显示初始 bee")
	}

	view := swarmStateViewFor(s)
	s.invalidate()
	tt.Frame()
	if got := swarmStateViewFor(s); got != view {
		t.Fatal("无关 invalidate 重建了 Swarm 状态视图")
	}

	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	state := hp.state
	state.Bees = append([]SwarmBee(nil), state.Bees...)
	state.Bees[0].Name = "Birch Updated"
	hp.setStateLocked(state)
	swarmPanelMu.Unlock()
	invalidateSwarmState(s)
	tt.Frame()
	if !hasText(tt, "Birch Updated") {
		t.Fatal("Swarm 状态发布后界面未更新")
	}
}
