package mcodeui

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestApprovalNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	defer s.close()

	s.mu.Lock()
	s.selectedThreadID = "approval-signal-test"
	s.approvals = []Approval{{
		ThreadID:  "approval-signal-test",
		RequestID: "approval-signal",
		Kind:      ApprovalKindCommand,
		Title:     "run",
		Detail:    "approval-before",
		Options:   allowDenyOptions(),
	}}
	s.mu.Unlock()

	var builds atomic.Int32
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			s.timelineSignal().Get()
			builds.Add(1)
			renderApproval(s)
		})
	}, 800, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "approval-before") })
	before := builds.Load()

	s.invalidate()
	tt.Frame()
	if got := builds.Load(); got != before {
		t.Fatalf("无关 invalidate 重建了审批区域：before=%d after=%d", before, got)
	}

	updated := []Approval{{
		ThreadID:  "approval-signal-test",
		RequestID: "approval-signal",
		Kind:      ApprovalKindCommand,
		Title:     "run",
		Detail:    "approval-after",
		Options:   allowDenyOptions(),
	}}
	s.onWatchApprovals("approval-signal-test", updated)
	waitFor(t, tt, func() bool { return hasText(tt, "approval-after") })
	if builds.Load() <= before {
		t.Fatalf("审批状态变化后区域未更新：before=%d after=%d", before, builds.Load())
	}
}
