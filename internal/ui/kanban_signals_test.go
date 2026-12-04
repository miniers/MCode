package mcodeui

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestKanbanNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	s := newChatState(NewFakeClient())
	defer s.close()

	var builds atomic.Int32
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			kanbanStateSignal(s).Get()
			builds.Add(1)
		})
	}, 840, 520)
	tt.Frame()
	before := builds.Load()

	s.invalidate()
	tt.Frame()
	if got := builds.Load(); got != before {
		t.Fatalf("unrelated invalidate rebuilt kanban: %d -> %d", before, got)
	}
}

func TestKanbanBackgroundBoardUpdateShows(t *testing.T) {
	fake := NewFakeClient()
	tt, s := newWorkspaceTester(t, fake, "tasks")
	defer s.close()
	waitFor(t, tt, func() bool { return hasText(tt, "还没有任务") })

	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "background-task", ProjectID: "p1", Title: "后台信号任务", Column: "todo",
	}}})
	fake.TriggerKanbanChange()
	waitFor(t, tt, func() bool { return hasText(tt, "后台信号任务") })
}

func TestKanbanAutomationLoadedShowsWithoutBoundContext(t *testing.T) {
	s := newChatState(NewFakeClient())
	defer s.close()

	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			kanbanStateSignal(s).Get()
			s.applyWorkspaceUpdates()
			renderAutomationWorkspaceInScope(s, automationWorkspaceProps{ScopeID: "p1"})
		})
	}, 840, 520)
	waitFor(t, tt, func() bool { return hasText(tt, "此项目没有自动化") })
	if hasText(tt, "正在加载自动化…") {
		t.Fatal("自动化加载完成后仍显示加载状态")
	}
}
