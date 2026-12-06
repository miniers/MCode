package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestKanbanReactiveClean(t *testing.T) {
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{
		Goals: []KanbanGoal{
			{ID: "g1", ProjectID: "p1", Title: "目标一", Status: "running", Done: 0, Total: 1},
		},
		Tasks: []KanbanTask{
			{ID: "t1", ProjectID: "p1", GoalID: "g1", Title: "任务一", Column: "todo", Status: "todo", Revision: 1},
			{ID: "t2", ProjectID: "p1", Title: "任务二", Column: "todo", Status: "todo", Revision: 1},
		},
	})

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(st *chatState) { s = st }), 1320, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	defer func() {
		if s != nil {
			s.close()
		}
	}()

	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.projects) > 0
	})
	s.openWorkspace("tasks")
	waitFor(t, tt, func() bool {
		return hasText(tt, "任务一") && hasText(tt, "任务二")
	})

	ks := getKanbanState(s)

	// 1. 打开一张卡片详情并推进
	s.openTaskDetail(KanbanTask{ID: "t1", ProjectID: "p1", GoalID: "g1", Title: "任务一", Column: "todo", Status: "todo", Revision: 1})
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return ok
	})
	s.closeTaskDetail()
	tt.Advance(16 * time.Millisecond)

	// 2. 打开新建任务对话框并在标题里打字，断言输入保留且看板主体不重建
	kanbanNewTaskAction(s)
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-task-title")
		return ok
	})

	prevHook := kanbanModalBodyRenderHook
	bodyBuilds := 0
	kanbanModalBodyRenderHook = func() { bodyBuilds++ }
	t.Cleanup(func() { kanbanModalBodyRenderHook = prevHook })

	if err := tt.Click("kanban-new-task-title"); err != nil {
		t.Fatal(err)
	}
	tt.Type("New Reactive Task")
	tt.Advance(16 * time.Millisecond)

	if !hasText(tt, "New Reactive Task") {
		t.Fatalf("新建任务标题输入应保留，当前文本: %v", tt.Texts())
	}
	if bodyBuilds != 0 {
		t.Fatalf("新建任务标题打字不应重建看板主体，bodyBuilds=%d", bodyBuilds)
	}

	// 关闭新建任务弹窗
	if err := tt.Click("kanban-new-task-cancel"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(16 * time.Millisecond)

	// 3. 切换一次目标筛选并推进
	kanbanMu.Lock()
	ks.goalID = "g1"
	kanbanMu.Unlock()
	s.invalidateKanban()
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		return hasText(tt, "任务一") && !hasText(tt, "任务二")
	})

	kanbanMu.Lock()
	ks.goalID = ""
	kanbanMu.Unlock()
	s.invalidateKanban()
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		return hasText(tt, "任务一") && hasText(tt, "任务二")
	})

	assertReactiveClean(t, tt, "kanban_detail.go", "kanban_modal.go", "kanban_goals.go", "kanban_cards.go", "kanban_selection.go")
}
