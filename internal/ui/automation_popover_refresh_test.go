package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func TestAutomationRunHistoryPopoverSurvivesKanbanRefresh(t *testing.T) {
	setAppReduceMotion(t, true)
	var filterBuilds, moreBuilds int
	prevHook := automationRunHistoryPopoverBuildHook
	automationRunHistoryPopoverBuildHook = func(kind string) {
		switch kind {
		case "filter":
			filterBuilds++
		case "more":
			moreBuilds++
		}
	}
	t.Cleanup(func() { automationRunHistoryPopoverBuildHook = prevHook })

	runs := []AutomationRun{
		{ID: "r1", Status: "succeeded", StartedAt: time.Now()},
	}
	f := &automationRunsTestClient{FakeClient: NewFakeClient(), runs: runs}
	s := newChatState(f)
	t.Cleanup(s.close)
	as := getAutomationState(s)
	as.projectID, as.selectedID, as.runRead, as.runs = "p1", "auto-1", map[string]time.Time{}, runs

	tt := ui.NewTesterWith(func() {
		renderAutomationRunHistory(s, as, false, "auto-1", 1, false, false, "", runs, as.runRead, nil, "")
	}, 1000, 800, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitFor(t, tt, func() bool { return hasText(tt, locale.T("swmAll")+" ▾") })

	if err := tt.Click(locale.T("swmAutoFilterRunsA11y")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, locale.T("swmAutoShowArchived"))
	})
	if filterBuilds != 1 {
		t.Fatalf("打开筛选浮层后构建次数异常: got=%d want=1", filterBuilds)
	}

	s.invalidateKanban()
	tt.Frame()

	if !hasText(tt, locale.T("swmAutoShowArchived")) {
		t.Fatal("kanban 刷新后筛选浮层被关闭")
	}
	if filterBuilds != 1 {
		t.Fatalf("筛选浮层被关闭后重建: filterBuilds=%d", filterBuilds)
	}

	if err := tt.Click(locale.T("swmAutoFilterRunsA11y")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return !hasText(tt, locale.T("swmAutoShowArchived"))
	})

	if err := tt.Click(locale.T("swmAutoRunsMoreA11y")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, locale.T("swmAutoMarkAllRead"))
	})
	if moreBuilds != 1 {
		t.Fatalf("打开更多浮层后构建次数异常: got=%d want=1", moreBuilds)
	}

	s.invalidateKanban()
	tt.Frame()

	if !hasText(tt, locale.T("swmAutoMarkAllRead")) {
		t.Fatal("kanban 刷新后更多浮层被关闭")
	}
	if moreBuilds != 1 {
		t.Fatalf("更多浮层被关闭后重建: moreBuilds=%d", moreBuilds)
	}
	assertReactiveClean(t, tt, "automation_run_history.go")
}

func TestAutomationShellMorePopoverSurvivesKanbanRefresh(t *testing.T) {
	setAppReduceMotion(t, true)
	var moreBuilds int
	prevHook := automationShellMorePopoverBuildHook
	automationShellMorePopoverBuildHook = func() { moreBuilds++ }
	t.Cleanup(func() { automationShellMorePopoverBuildHook = prevHook })

	f := &automationRunsTestClient{
		FakeClient: NewFakeClient(),
		runs:       []AutomationRun{{ID: "r1", Status: "succeeded", StartedAt: time.Now()}},
	}
	f.SetAutomations([]Automation{testAutomation("auto-1", "p1")})
	tt, s := newWorkspaceTester(t, f, "automations")
	waitFor(t, tt, func() bool { return hasText(tt, "auto-1") })
	if err := tt.Click("auto-1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find(locale.T("swmAutoMoreA11y"))
		return ok
	})
	if err := tt.Click(locale.T("swmAutoMoreA11y")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, locale.T("swmAutoCopyA11y"))
	})
	if moreBuilds != 1 {
		t.Fatalf("打开自动化详情更多浮层后构建次数异常: got=%d want=1", moreBuilds)
	}

	s.invalidateKanban()
	tt.Frame()

	if !hasText(tt, locale.T("swmAutoCopyA11y")) {
		t.Fatal("kanban 刷新后自动化详情更多浮层被关闭")
	}
	if moreBuilds != 1 {
		t.Fatalf("自动化详情更多浮层被关闭后重建: moreBuilds=%d", moreBuilds)
	}
	assertReactiveClean(t, tt, "automation_shell.go", "automation_run_history.go")
}

func TestKanbanDetailMorePopoverSurvivesKanbanRefresh(t *testing.T) {
	setAppReduceMotion(t, true)
	var moreBuilds int
	prevHook := kanbanDetailMorePopoverBuildHook
	kanbanDetailMorePopoverBuildHook = func() { moreBuilds++ }
	t.Cleanup(func() { kanbanDetailMorePopoverBuildHook = prevHook })

	fake := NewFakeClient()
	task := KanbanTask{ID: "t1", ProjectID: "p1", Title: "任务一", Status: "todo", Column: "todo", Revision: 1}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	s.openTaskDetail(task)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find(locale.T("swmKanbanMoreA11y"))
		return ok
	})
	if err := tt.Click(locale.T("swmKanbanMoreA11y")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, locale.T("swmKanbanCopyID"))
	})
	if moreBuilds != 1 {
		t.Fatalf("打开任务详情更多浮层后构建次数异常: got=%d want=1", moreBuilds)
	}

	ks := getKanbanState(s)
	kanbanMu.Lock()
	if len(ks.board.Tasks) > 0 {
		ks.board.Tasks[0].Status = "in_progress"
		ks.board.Tasks[0].Column = "in_progress"
		ks.board.Tasks[0].Revision = 2
	}
	kanbanMu.Unlock()
	s.invalidateKanban()
	tt.Frame()

	if !hasText(tt, locale.T("swmKanbanCopyID")) {
		t.Fatal("kanban 刷新后任务详情更多浮层被关闭")
	}
	if moreBuilds != 1 {
		t.Fatalf("任务详情更多浮层被关闭后重建: moreBuilds=%d", moreBuilds)
	}
	assertReactiveClean(t, tt, "kanban_detail.go")
}
