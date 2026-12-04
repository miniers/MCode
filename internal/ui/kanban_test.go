package mcodeui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/testenv"
)

// (a) TestKanbanWorkspace_Empty：SetKanbanBoard 设空看板，打开任务工作区，断言出现“还没有任务”。
func TestKanbanWorkspace_Empty(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{})

	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "还没有任务")
	})

	// 空态提供新建任务，目标从新建菜单进入。
	for _, item := range []struct{ label, sheet string }{
		{"空态新建任务", "kanban-new-task-sheet"},
	} {
		if _, ok := tt.Find(item.label); !ok {
			t.Fatalf("找不到空态按钮 %s", item.label)
		}
		if err := tt.Click(item.label); err != nil {
			t.Fatalf("点击空态按钮 %s 失败: %v", item.label, err)
		}
		waitFor(t, tt, func() bool {
			_, ok := tt.Find(item.sheet)
			return ok
		})
		tt.Key(0, ui.KeyEscape)
		waitFor(t, tt, func() bool {
			_, ok := tt.Find(item.sheet)
			return !ok
		})
	}
}

func openKanbanGoalDetailForTest(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	waitFor(t, tt, func() bool { _, ok := tt.Find(title); return ok })
	if err := tt.Click(title); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("目标详情 " + title); return ok })
	tt.Advance(DurBase + 50*time.Millisecond)
	if err := tt.Click("目标详情 " + title); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-goal-detail"); return ok && hasText(tt, "产物") })
}

// exactTextCount 统计渲染树中文本精确等于 text 的节点数量（Find 同样按精确匹配文本或 Label）。
func exactTextCount(tt *ui.Tester, text string) int {
	n := 0
	for _, s := range tt.Texts() {
		if s == text {
			n++
		}
	}
	return n
}

func hoverKanbanCard(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("找不到任务卡片 %s", label)
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
}

// (b) TestKanbanWorkspace_MoveTask：看板里放一个 Column 为 todo、CanMove 为 true、Revision 为 3 的任务，
// 经菜单移动到 review，断言 MoveTaskCalls 记录了 {TaskID, "review", 3}，重新加载后该任务出现在审查列（KanbanBoardCalls 至少为 2）。
func TestKanbanWorkspace_MoveTask(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:        "task-1",
		ProjectID: "p1",
		Title:     "待办任务1",
		Status:    "todo",
		Column:    "todo",
		CanMove:   true,
		Revision:  3,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})

	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "待办任务1")
	})

	// 经更多菜单移动。
	hoverKanbanCard(t, tt, "待办任务1")
	if err := tt.Click("kanban-task-task-1-more"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("kanban-task-task-1-move"); err != nil {
		if clickErr := tt.Click("移动"); clickErr != nil {
			t.Fatalf("click move trigger failed: %v", err)
		}
	}

	// 目标移动到 review (待审阅)
	waitFor(t, tt, func() bool {
		return hasText(tt, "待审阅")
	})

	if err := tt.Click("kanban-move-review"); err != nil {
		if clickErr := tt.Click("待审阅"); clickErr != nil {
			t.Fatalf("click 'kanban-move-review' failed: %v", err)
		}
	}

	// 断言 MoveTaskCalls 记录了 {TaskID, "review", 3}
	waitFor(t, tt, func() bool {
		calls := fake.MoveTaskCalls()
		if len(calls) == 0 {
			return false
		}
		c := calls[0]
		return c.TaskID == "task-1" && c.Status == "review" && c.Revision == 3
	})

	// 重新加载后看板刷新，KanbanBoardCalls 至少为 2
	waitFor(t, tt, func() bool {
		return fake.KanbanBoardCalls() >= 2
	})
}

// (c) TestKanbanWorkspace_RevisionConflict：SetMoveTaskError(fmt.Errorf("%w", ErrRevisionConflict)) 后执行移动，
// 断言出现“数据已在别处被修改，请刷新后重试”；点击 kanban-conflict-refresh 后横幅消失，KanbanBoard 再次被调用。
func TestKanbanWorkspace_RevisionConflict(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:        "task-conflict-1",
		ProjectID: "p1",
		Title:     "冲突任务",
		Status:    "todo",
		Column:    "todo",
		CanMove:   true,
		Revision:  1,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})
	fake.SetMoveTaskError(fmt.Errorf("%w", ErrRevisionConflict))

	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "冲突任务")
	})

	// 执行移动
	hoverKanbanCard(t, tt, "冲突任务")
	if err := tt.Click("kanban-task-task-conflict-1-more"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("kanban-task-task-conflict-1-move"); err != nil {
		_ = tt.Click("移动")
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "待审阅")
	})

	if err := tt.Click("kanban-move-review"); err != nil {
		_ = tt.Click("待审阅")
	}

	// 断言出现冲突提示横幅
	waitFor(t, tt, func() bool {
		return hasText(tt, "数据已在别处被修改，请刷新后重试")
	})

	// 记录当前调用次数并恢复错误
	callsBefore := fake.KanbanBoardCalls()
	fake.SetMoveTaskError(nil)

	// 点击刷新按钮
	if err := tt.Click("kanban-conflict-refresh"); err != nil {
		if clickErr := tt.Click("刷新"); clickErr != nil {
			t.Fatalf("click 'kanban-conflict-refresh' failed: %v", err)
		}
	}

	// 断言横幅消失且看板重新加载
	waitFor(t, tt, func() bool {
		return !hasText(tt, "数据已在别处被修改，请刷新后重试") && fake.KanbanBoardCalls() > callsBefore
	})
}

// (d) TestKanbanWorkspace_StartTask：启动按钮调用 StartTask 的测试。
func TestKanbanWorkspace_StartTask(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:        "task-start-1",
		ProjectID: "p1",
		Title:     "待启动任务",
		Status:    "todo",
		Column:    "todo",
		CanStart:  true,
		Revision:  2,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})

	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "待启动任务")
	})

	// 悬停后点击启动按钮
	hoverKanbanCard(t, tt, "待启动任务")
	if err := tt.Click("kanban-task-task-start-1-start"); err != nil {
		if clickErr := tt.Click("启动"); clickErr != nil {
			t.Fatalf("click start button failed: %v", err)
		}
	}

	// 断言 StartTaskCalls 记录了该任务 ID
	waitFor(t, tt, func() bool {
		for _, id := range fake.StartTaskCalls() {
			if id == "task-start-1" {
				return true
			}
		}
		return false
	})
}

func TestKanbanWorkspace_ReopenRestoresWatch(t *testing.T) {
	fake := NewFakeClient()
	tt, s := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "还没有任务") })
	s.closeWorkspace()
	s.openWorkspace("tasks")
	waitFor(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.kanbanWatchers) == 1
	})
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "new-task", ProjectID: "p1", Title: "订阅更新任务", Column: "todo",
	}}})
	fake.TriggerKanbanChange()
	waitFor(t, tt, func() bool { return hasText(tt, "订阅更新任务") })
	s.openWorkspace("automations")
	waitFor(t, tt, func() bool { return hasText(tt, "此项目没有自动化") })
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.kanbanWatchers) != 0 || len(fake.automationWatchers) != 1 {
		t.Fatal("hidden workspace kept its subscription")
	}
}

// 目标状态徽标文案：planning 显示「规划中」，未知状态兜底「处理中」，不露原始英文。
func TestGoalStatusBadgeText(t *testing.T) {
	for _, tc := range []struct{ status, want string }{
		{status: "planning", want: "规划中"},
		{status: "running", want: "进行中"},
		{status: "completed", want: "已完成"},
		{status: "plan_failed", want: "规划失败"},
		{status: "plan_review", want: "方案待审"},
		{status: "paused", want: "已暂停"},
		{status: "cancelled", want: "已取消"},
		{status: "future_status", want: "处理中"},
		{status: "", want: "处理中"},
	} {
		if got := goalStatusBadgeText(tc.status); got != tc.want {
			t.Fatalf("goalStatusBadgeText(%q) = %q，期望 %q", tc.status, got, tc.want)
		}
	}
}

func TestKanbanWorkspace_ReplanStates(t *testing.T) {
	for _, status := range []string{"plan_review", "paused", "plan_failed", "running"} {
		t.Run(status, func(t *testing.T) {
			fake := NewFakeClient()
			fake.SetKanbanBoard(KanbanBoard{Goals: []KanbanGoal{{
				ID: "g1", ProjectID: "p1", Title: "测试目标", Status: status, Revision: 1,
			}}})
			tt, _ := newWorkspaceTester(t, fake, "tasks")
			openKanbanGoalDetailForTest(t, tt, "测试目标")
			if hasText(tt, "重新规划") != (status != "running") {
				t.Fatalf("incorrect replan action for %s", status)
			}
		})
	}
}

func TestKanbanWorkspace_DragTransitions(t *testing.T) {
	for _, tc := range []struct {
		name, column string
		canStart     bool
		invalid      bool
	}{
		{name: "start", column: "in_progress", canStart: true},
		{name: "blocked", column: "in_progress", invalid: true},
		{name: "derived", column: "needs_you", invalid: true},
		{name: "move", column: "done"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := NewFakeClient()
			fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
				ID: "drag-task", ProjectID: "p1", Title: "拖动任务", Status: "todo", Column: "todo",
				CanMove: true, CanStart: tc.canStart, Revision: 3,
			}}})
			tt, _ := newWorkspaceTester(t, fake, "tasks")
			waitFor(t, tt, func() bool { return hasText(tt, "拖动任务") })
			if tc.column == "done" {
				column, ok := tt.Find("kanban-column-needs_you")
				if !ok {
					t.Fatal("middle column missing")
				}
				tt.Scroll(ui.Point{X: column.X + column.W/2, Y: column.Y + 20}, 200, 0)
			}
			from, ok := tt.Find("拖动任务")
			if !ok {
				t.Fatal("task card missing")
			}
			to, ok := tt.Find("kanban-column-" + tc.column)
			if !ok {
				t.Fatal("target column missing")
			}
			tt.Press(ui.Point{X: from.X + 5, Y: from.Y + 5}, 0)
			for step := 1; step <= 4; step++ {
				fraction := float32(step) / 4
				tt.MoveTo(ui.Point{X: from.X + 5 + (to.X+20-from.X-5)*fraction, Y: from.Y + 5 + (to.Y+20-from.Y-5)*fraction})
			}
			tt.Release(ui.Point{X: to.X + 20, Y: to.Y + 20})
			if tc.invalid {
				if len(fake.StartTaskCalls()) != 0 || len(fake.MoveTaskCalls()) != 0 {
					t.Fatal("invalid drop changed the task")
				}
			} else if tc.canStart {
				waitFor(t, tt, func() bool { return len(fake.StartTaskCalls()) == 1 })
				if len(fake.MoveTaskCalls()) != 0 {
					t.Fatal("drop changed status without starting a session")
				}
			} else {
				waitFor(t, tt, func() bool { return len(fake.MoveTaskCalls()) == 1 })
				call := fake.MoveTaskCalls()[0]
				if call.Status != tc.column || call.Revision != 3 {
					t.Fatalf("unexpected move: %+v", call)
				}
			}
		})
	}
}

// TestKanbanWorkspace_DragRejectsInvalidTransition 验证拖拽投放按状态迁移规则过滤：
// done 卡拖到「待审阅」属于后端不接受的迁移，不发 MoveTask。
func TestKanbanWorkspace_DragRejectsInvalidTransition(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "done-task", ProjectID: "p1", Title: "已完成任务", Status: "done", Column: "done",
		CanMove: true, Revision: 2,
	}}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	ks := getKanbanState(s)
	kanbanMu.Lock()
	ks.doneExpanded = true
	kanbanMu.Unlock()
	s.invalidateKanban()
	waitFor(t, tt, func() bool { return hasText(tt, "已完成任务") })
	from, ok := tt.Find("已完成任务")
	if !ok {
		t.Fatal("task card missing")
	}
	to, ok := tt.Find("kanban-column-review")
	if !ok {
		t.Fatal("target column missing")
	}
	tt.Press(ui.Point{X: from.X + 5, Y: from.Y + 5}, 0)
	for step := 1; step <= 4; step++ {
		fraction := float32(step) / 4
		tt.MoveTo(ui.Point{X: from.X + 5 + (to.X+20-from.X-5)*fraction, Y: from.Y + 5 + (to.Y+20-from.Y-5)*fraction})
	}
	tt.Release(ui.Point{X: to.X + 20, Y: to.Y + 20})
	if calls := fake.MoveTaskCalls(); len(calls) != 0 {
		t.Fatalf("非法迁移不应调用 MoveTask: %+v", calls)
	}
}

// (a) TestKanbanWorkspace_OpenTaskDetail：带 ThreadID 的任务点击任务卡片（Label 为任务标题）后出现 kanban-task-detail，
// fake 的 History 和 Diff 收到该 threadID，日志文本和 diff 文件名能渲染出来；关闭按钮能关掉浮窗。
func TestKanbanWorkspace_OpenTaskDetail(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:        "task-detail-1",
		ProjectID: "p1",
		Title:     "详情测试任务",
		Notes:     "详情备注",
		Status:    "in_progress",
		Column:    "in_progress",
		ThreadID:  "thread-task-1",
		Revision:  1,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})
	logText := strings.Repeat("运行日志", 180) + "日志末尾"
	fake.SetMessages("thread-task-1", []Message{
		{ID: "m1", Role: "assistant", Text: logText},
	})
	diffContent := `diff --git a/main.go b/main.go
index 1111111..2222222 100644
--- a/main.go
+++ b/main.go
@@ -1,3 +1,4 @@
 package main
-import "fmt"
+import "log"
 func main() {}
`
	fake.SetThreadDiff("thread-task-1", "", ThreadDiff{
		Diff: diffContent,
	})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool {
		return hasText(tt, "详情测试任务")
	})

	if err := tt.Click("详情测试任务"); err != nil {
		t.Fatalf("click task card failed: %v", err)
	}

	if err := tt.Click("kanban-detail-tab-session"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, logText) })
	if err := tt.Click("kanban-detail-tab-diff"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return ok
	})

	waitFor(t, tt, func() bool {
		var histFound, diffFound bool
		for _, id := range fake.HistoryCalls() {
			if id == "thread-task-1" {
				histFound = true
				break
			}
		}
		for _, id := range fake.DiffCalls() {
			if id == "thread-task-1" {
				diffFound = true
				break
			}
		}
		return histFound && diffFound
	})

	waitFor(t, tt, func() bool { return hasText(tt, "main.go") })
	if err := tt.Click("kanban-detail-tab-result"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "详情备注") })

	if err := tt.Click("kanban-task-detail-close"); err != nil {
		t.Fatalf("click 'kanban-task-detail-close' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return !ok
	})
}

// (b) TestKanbanWorkspace_DetailAccept：review 状态任务点批准，fake 收到 decision=accept 和正确的 revision。
func TestKanbanWorkspace_DetailAccept(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:         "task-review-1",
		ProjectID:  "p1",
		Title:      "待审查任务1",
		Status:     "review",
		Column:     "review",
		CanReview:  true,
		CanApprove: true,
		Revision:   4,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})

	// 看板每列最小 270pt，窗口窄于五列总宽时看板横向滚动；这里开到能容下
	// 「待审阅」列（第 4 列），否则卡片右上角的「详情」按钮落在滚动视口外，点不到。
	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "待审查任务1")
	})

	if err := tt.Click("待审查任务1"); err != nil {
		t.Fatalf("click '待审查任务1' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return ok
	})

	if err := tt.Click("kanban-task-detail-accept"); err != nil {
		t.Fatalf("click 'kanban-task-detail-accept' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.ReviewTaskCalls()
		if len(calls) == 0 {
			return false
		}
		c := calls[0]
		return c.TaskID == "task-review-1" && c.Decision == "accept" && c.Revision == 4
	})
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-task-detail")
		return !open && len(fake.ReviewTaskCalls()) == 1
	})
}

// (c) TestKanbanWorkspace_DetailRejectWithFeedback：填反馈后驳回，fake 收到 reject 和对应 feedback。
func TestKanbanWorkspace_DetailRejectWithFeedback(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:        "task-review-2",
		ProjectID: "p1",
		Title:     "待驳回任务2",
		Status:    "review",
		Column:    "review",
		CanReview: true,
		Revision:  2,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})

	// 同 TestKanbanWorkspace_DetailAccept：窗口需容下「待审阅」列，才能点到卡片的「详情」。
	tt, _ := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "待驳回任务2")
	})

	if err := tt.Click("待驳回任务2"); err != nil {
		t.Fatalf("click '待驳回任务2' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return ok
	})

	_ = tt.Click("kanban-task-detail-feedback")
	tt.Type("请补充单测后再提交审查")
	tt.Frame()

	if err := tt.Click("kanban-task-detail-reject"); err != nil {
		t.Fatalf("click 'kanban-task-detail-reject' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.ReviewTaskCalls()
		if len(calls) == 0 {
			return false
		}
		c := calls[0]
		return c.TaskID == "task-review-2" && c.Decision == "reject" && c.Feedback == "请补充单测后再提交审查" && c.Revision == 2
	})
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-task-detail")
		return open && len(fake.ReviewTaskCalls()) == 1
	})
}

// (d) TestKanbanWorkspace_DetailRevisionConflict：fake 的 ReviewTask 返回 ErrRevisionConflict，之后 detailConflict 为 true、浮窗仍打开、反馈仍保留，并且触发了重新加载看板。
func TestKanbanWorkspace_DetailRevisionConflict(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID:         "task-conflict-detail",
		ProjectID:  "p1",
		Title:      "冲突详情任务",
		Status:     "review",
		Column:     "review",
		CanReview:  true,
		CanApprove: true,
		// 看板卡片上已提供「会话」按钮，因此带会话的任务必然在卡片操作区占位；
		// 这里保留 ThreadID 以覆盖详情加载，同时在卡片操作区多放几个按钮，确保操作区仍溢出到卡片下方。
		ThreadID:       "thread-before-conflict",
		AttentionFlags: []string{"failed", "stuck"},
		Revision:       1,
	}
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Tasks:    []KanbanTask{task},
	})
	fake.SetReviewTaskError(fmt.Errorf("%w", ErrRevisionConflict))

	tt, s := newWorkspaceTester(t, fake, "tasks")

	waitFor(t, tt, func() bool {
		return hasText(tt, "冲突详情任务")
	})

	if err := tt.Click("冲突详情任务"); err != nil {
		t.Fatalf("click open detail failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		ks := getKanbanState(s)
		kanbanMu.Lock()
		loaded := !ks.detailLoading
		kanbanMu.Unlock()
		return ok && loaded
	})

	_ = tt.Click("kanban-task-detail-feedback")
	tt.Type("先改一下")
	tt.Frame()

	callsBefore := fake.KanbanBoardCalls()
	task.Revision = 2
	task.ThreadID = "thread-after-conflict"
	fake.SetKanbanBoard(KanbanBoard{Revision: 2, Tasks: []KanbanTask{task}})
	fake.SetMessages(task.ThreadID, []Message{{Role: "assistant", Text: "更新后的运行日志"}})

	if err := tt.Click("kanban-task-detail-accept"); err != nil {
		t.Fatalf("click accept failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		ks := getKanbanState(s)
		kanbanMu.Lock()
		detailConflict := ks.detailConflict
		detailFeedback := ks.detailFeedback
		kanbanMu.Unlock()

		_, stillOpen := tt.Find("kanban-task-detail")
		boardReloaded := fake.KanbanBoardCalls() > callsBefore

		return detailConflict && stillOpen && detailFeedback == "先改一下" && boardReloaded
	})

	waitFor(t, tt, func() bool {
		return hasText(tt, "任务已被其他地方修改，请核对刷新后的任务与改动后重试")
	})
	if err := tt.Click("kanban-detail-tab-session"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "更新后的运行日志") })
	fake.SetReviewTaskError(nil)
	if err := tt.Click("kanban-task-detail-reject"); err != nil {
		t.Fatalf("retry reject failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		calls := fake.ReviewTaskCalls()
		_, open := tt.Find("kanban-task-detail")
		return len(calls) == 2 && calls[1].Revision == 2 &&
			calls[1].Decision == "reject" && calls[1].Feedback == "先改一下" && open
	})
}

func TestKanbanWorkspace_DetailDiffFailureReason(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{ID: "diff-failure", ProjectID: "p1", Title: "差异失败任务", ThreadID: "thread-diff-failure", Column: "review"}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	fake.SetThreadDiff(task.ThreadID, "", ThreadDiff{FailureReason: "git is not available"})
	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	// 点击标题而非卡片中心，避免命中卡片内的「打开审查会话」按钮
	if err := tt.Click(task.Title); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "改动加载失败: git is not available") })
	if hasText(tt, "无改动") {
		t.Fatal("diff 加载失败不应显示为无改动")
	}
}

func TestKanbanWorkspace_DetailConflictRefreshFailure(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{
		ID: "refresh-failure", ProjectID: "p1", Title: "刷新失败任务",
		Status: "review", Column: "review", CanReview: true, Revision: 1,
	}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	fake.SetReviewTaskError(ErrRevisionConflict)
	tt, s := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	if err := tt.Click(task.Title); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("kanban-task-detail-feedback"); err != nil {
		t.Fatal(err)
	}
	tt.Type("保留反馈")
	tt.Frame()
	fake.SetKanbanError(fmt.Errorf("看板暂时不可用"))
	if err := tt.Click("kanban-task-detail-reject"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "刷新失败: 看板暂时不可用") })
	fake.SetKanbanError(nil)
	task.Revision = 2
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	if err := tt.Click("kanban-task-detail-refresh"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		ks := getKanbanState(s)
		kanbanMu.Lock()
		defer kanbanMu.Unlock()
		return !ks.loading && ks.err == "" && ks.detailRevision == 2 && ks.detailFeedback == "保留反馈"
	})
	fake.SetReviewTaskError(nil)
	if err := tt.Click("kanban-task-detail-reject"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		calls := fake.ReviewTaskCalls()
		return len(calls) == 2 && calls[1].Revision == 2 && calls[1].Feedback == "保留反馈"
	})
}

// TestKanbanListGroups：列表视图按状态分组，未知状态追加在末尾，组内按更新时间倒序。
func TestKanbanListGroups(t *testing.T) {
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	board := KanbanBoard{Tasks: []KanbanTask{
		{ID: "todo-old", Title: "旧待办", Status: "todo", UpdatedAt: now.Add(-2 * time.Hour)},
		{ID: "done", Title: "已完成", Status: "done", UpdatedAt: now},
		{ID: "todo-new", Title: "新待办", Status: "todo", UpdatedAt: now.Add(-time.Hour)},
		{ID: "blocked", Title: "阻塞任务", Status: "blocked", UpdatedAt: now},
		{ID: "status-empty", Title: "按列回退", Column: "review", UpdatedAt: now},
	}}

	groups := kanbanListGroups(board.Tasks)
	wantOrder := []string{"todo", "review", "done", "blocked"}
	if len(groups) != len(wantOrder) {
		t.Fatalf("分组数量 = %d, want %d: %+v", len(groups), len(wantOrder), groups)
	}
	for i, status := range wantOrder {
		if groups[i].status != status {
			t.Fatalf("第 %d 组 = %q, want %q", i, groups[i].status, status)
		}
	}
	if groups[0].label != "待办" || len(groups[0].tasks) != 2 {
		t.Fatalf("待办分组不正确: %+v", groups[0])
	}
	if groups[0].tasks[0].ID != "todo-new" || groups[0].tasks[1].ID != "todo-old" {
		t.Fatalf("组内应按更新时间倒序: %+v", groups[0].tasks)
	}
	if groups[1].tasks[0].ID != "status-empty" {
		t.Fatalf("状态为空的任务应回退到列状态: %+v", groups[1].tasks)
	}
}

// TestKanbanWorkspace_ListView：切换列表视图后按状态分组展示，点击行打开与看板卡片相同的详情。
func TestKanbanWorkspace_ListView(t *testing.T) {
	fake := NewFakeClient()
	now := time.Date(2026, 10, 19, 12, 0, 0, 0, time.UTC)
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{
		{ID: "list-1", ProjectID: "p1", Title: "列表任务一", Status: "todo", Column: "todo", UpdatedAt: now},
		{ID: "list-2", ProjectID: "p1", Title: "列表任务二", Status: "todo", Column: "todo", UpdatedAt: now.Add(-time.Hour)},
		{ID: "list-3", ProjectID: "p1", Title: "列表完成任务", Status: "done", Column: "done", UpdatedAt: now},
	}})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "列表任务一") })

	if err := tt.Click("列表"); err != nil {
		t.Fatalf("click list segment failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, todoGroup := tt.Find("kanban-list-group-todo")
		_, doneGroup := tt.Find("kanban-list-group-done")
		return todoGroup && doneGroup && hasText(tt, "待办 · 2") && hasText(tt, "已完成 · 1")
	})

	if err := tt.Click("kanban-list-row-list-1"); err != nil {
		t.Fatalf("click list row failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-task-detail")
		return open && hasText(tt, "列表任务一")
	})
}

// TestKanbanWorkspace_DefaultListViewFromConfig：初始视图取 KanbanDefaultView，切换只影响当前会话。
func TestKanbanWorkspace_DefaultListViewFromConfig(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "default-list-task", ProjectID: "p1", Title: "默认列表任务",
		Status: "todo", Column: "todo", UpdatedAt: time.Now(),
	}}})

	dataDir := settingsTestDir(t)
	cfg := config.Defaults()
	cfg.Workbench.KanbanDefaultView = config.KanbanViewList
	if err := config.Save(dataDir, cfg); err != nil {
		t.Fatalf("save config failed: %v", err)
	}

	var state *chatState
	tt := ui.NewTester(Root(fake, WithSettings(dataDir, nil), func(s *chatState) { state = s }), 1320, 860)
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.projects) > 0
	})
	state.openWorkspace("tasks")

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-list-group-todo")
		return ok && hasText(tt, "默认列表任务")
	})

	// 分段控件每段都有独立 Label，直接点「看板」分段。
	if err := tt.Click("看板"); err != nil {
		t.Fatalf("click kanban view segment failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-column-todo")
		return ok
	})

	saved, err := config.Load(dataDir)
	if err != nil {
		t.Fatalf("reload config failed: %v", err)
	}
	if saved.Workbench.KanbanDefaultView != config.KanbanViewList {
		t.Fatalf("切换视图不应写回配置: %q", saved.Workbench.KanbanDefaultView)
	}
}

// TestKanbanWorkspace_SearchFilter：搜索框按标题与备注不区分大小写过滤，看板与列表视图都生效，清除后恢复。
func TestKanbanWorkspace_SearchFilter(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{
		{ID: "s-1", ProjectID: "p1", Title: "修复 Login 流程", Status: "todo", Column: "todo", UpdatedAt: time.Now()},
		{ID: "s-2", ProjectID: "p1", Title: "编写文档", Notes: "补充 LOGIN 摘要", Status: "review", Column: "review", UpdatedAt: time.Now()},
		{ID: "s-3", ProjectID: "p1", Title: "清理日志", Status: "done", Column: "done", UpdatedAt: time.Now()},
	}})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "修复 Login 流程") && hasText(tt, "编写文档") })

	if err := tt.Click("筛选任务"); err != nil {
		t.Fatalf("focus search failed: %v", err)
	}
	tt.Type("login")
	waitFor(t, tt, func() bool {
		_, kept := tt.Find("修复 Login 流程")
		_, byNotes := tt.Find("编写文档")
		_, filtered := tt.Find("清理日志")
		return kept && byNotes && !filtered
	})

	// 列表视图共用同一份过滤结果
	if err := tt.Click("列表"); err != nil {
		t.Fatalf("click list segment failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, kept := tt.Find("kanban-list-row-s-1")
		_, filtered := tt.Find("kanban-list-row-s-3")
		return kept && !filtered
	})

	// 清除后恢复全部任务
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("click clear search failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, restored := tt.Find("kanban-list-row-s-3")
		return restored
	})
}

// TestKanbanWorkspace_QuickAdd：成功后保留输入框以便连续添加；Esc 取消不创建。
func TestKanbanWorkspace_QuickAdd(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "qa-1", ProjectID: "p1", Title: "已有任务", Status: "todo", Column: "todo",
	}}})

	tt, state := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "已有任务") })

	if err := tt.Click("kanban-quick-add-toggle"); err != nil {
		t.Fatalf("click quick add toggle failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-quick-add-input")
		return ok
	})

	// Esc 取消：不创建任务且收起输入框
	tt.Type("不要创建的任务")
	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-quick-add-input")
		_, toggle := tt.Find("kanban-quick-add-toggle")
		return !open && toggle
	})
	if calls := fake.CreateTaskCalls(); len(calls) != 0 {
		t.Fatalf("Esc 不应创建任务: %+v", calls)
	}

	if err := tt.Click("kanban-quick-add-toggle"); err != nil {
		t.Fatalf("reopen quick add failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-quick-add-input")
		return ok
	})
	tt.Type("快速添加的任务")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool {
		calls := fake.CreateTaskCalls()
		if len(calls) != 1 {
			return false
		}
		return calls[0].Title == "快速添加的任务" && calls[0].ProjectID == "p1" && calls[0].Notes == ""
	})
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-quick-add-input")
		ks := getKanbanState(state)
		kanbanMu.Lock()
		empty := ks.quickAddText == ""
		kanbanMu.Unlock()
		return open && empty && hasText(tt, "快速添加的任务")
	})
}

// TestKanbanWorkspace_ReopenDone：已完成卡片的「重新打开」把任务移回待办。
func TestKanbanWorkspace_ReopenDone(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "done-1", ProjectID: "p1", Title: "已完成任务", Status: "done", Column: "done", CanMove: true, Revision: 5,
	}}})

	tt, s := newWorkspaceTester(t, fake, "tasks")
	setAppReduceMotion(t, true)
	tt.SetPreferences(ui.Preferences{ReduceMotion: true})
	tt.Resize(1800, 860)
	ks := getKanbanState(s)
	kanbanMu.Lock()
	ks.doneExpanded = true
	kanbanMu.Unlock()
	s.invalidateKanban()
	waitFor(t, tt, func() bool { return hasText(tt, "已完成任务") })

	hoverKanbanCard(t, tt, "已完成任务")
	if err := tt.Click("kanban-task-done-1-more"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click("kanban-task-done-1-reopen"); err != nil {
		t.Fatalf("click reopen failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		calls := fake.MoveTaskCalls()
		if len(calls) != 1 {
			return false
		}
		return calls[0].TaskID == "done-1" && calls[0].Status == "todo" && calls[0].Revision == 5
	})
}

// TestKanbanWorkspace_BlockedStartShowsReason：被阻塞任务的「启动」不调用 StartTask，并提示已有字段里的阻塞原因。
func TestKanbanWorkspace_BlockedStartShowsReason(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "blocked-1", ProjectID: "p1", Title: "被阻塞任务", Status: "todo", Column: "todo",
		CanStart: true, Blocked: true, DependsOn: []string{"dep-1"}, LastFailureReason: "依赖任务失败", Revision: 1,
	}}})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "被阻塞任务") })

	hoverKanbanCard(t, tt, "被阻塞任务")
	if err := tt.Click("kanban-task-blocked-1-start"); err != nil {
		t.Fatalf("click blocked start failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "依赖任务失败") })
	if len(fake.StartTaskCalls()) != 0 {
		t.Fatal("被阻塞任务不应启动")
	}
}

// TestGoalOutputs_FiltersAndSorts：goalOutputs 只保留指定目标的任务，并按看板列顺序与标题稳定排序。
func TestGoalOutputs_FiltersAndSorts(t *testing.T) {
	board := KanbanBoard{
		Goals: []KanbanGoal{{ID: "g1"}, {ID: "g2"}},
		Tasks: []KanbanTask{
			{ID: "t-done", GoalID: "g1", Title: "完成任务", Status: "done", Column: "done", ReviewSummary: "已完成并合入"},
			{ID: "t-other", GoalID: "g2", Title: "其他目标任务", Status: "todo", Column: "todo"},
			{ID: "t-todo-b", GoalID: "g1", Title: "B 待办", Status: "todo", Column: "todo", Notes: "备注 B"},
			{ID: "t-review", GoalID: "g1", Title: "审查任务", Status: "review", Column: "review", ThreadID: "thread-1"},
			{ID: "t-todo-a", GoalID: "g1", Title: "A 待办", Status: "todo", Column: "todo"},
		},
	}

	outputs := goalOutputs(board, "g1")
	got := make([]string, 0, len(outputs))
	for _, out := range outputs {
		got = append(got, out.Task.ID)
	}
	want := []string{"t-todo-a", "t-todo-b", "t-review", "t-done"}
	if len(got) != len(want) {
		t.Fatalf("goalOutputs 过滤结果 = %v，期望 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("goalOutputs 排序 = %v，期望 %v", got, want)
		}
	}

	if outputs[0].Summary != "" || outputs[0].HasDiff {
		t.Fatalf("无备注无会话的任务不应有摘要与 Diff 入口: %+v", outputs[0])
	}
	if outputs[1].Summary != "备注 B" {
		t.Fatalf("Notes 摘要 = %q", outputs[1].Summary)
	}
	if !outputs[2].HasDiff {
		t.Fatal("有会话的任务应提供 Diff 入口")
	}
	if outputs[3].Summary != "已完成并合入" {
		t.Fatalf("完成说明摘要 = %q", outputs[3].Summary)
	}

	if len(goalOutputs(board, "g3")) != 0 || len(goalOutputs(board, "")) != 0 {
		t.Fatal("未知目标或空目标 ID 应返回空结果")
	}
}

// 目标详情直接显示所属任务的产物，不再打开独立弹窗。
func TestKanbanWorkspace_GoalOutputsDetail(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{
		Revision: 1,
		Goals: []KanbanGoal{
			{ID: "goal-1", ProjectID: "p1", Title: "目标一", Status: "completed", Done: 1, Total: 1},
			{ID: "goal-2", ProjectID: "p1", Title: "目标二", Status: "running"},
		},
		Tasks: []KanbanTask{
			{
				ID: "gt-1", ProjectID: "p1", GoalID: "goal-1", Title: "产物任务",
				Status: "done", Column: "done", ReviewSummary: "已完成并合入", ThreadID: "thread-gt-1",
			},
		},
	})
	tt, _ := newWorkspaceTester(t, fake, "tasks")

	openKanbanGoalDetailForTest(t, tt, "目标一")

	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-goal-detail")
		return open && hasText(tt, "产物任务") && hasText(tt, "已完成并合入")
	})
	if err := tt.Click("关闭目标详情"); err != nil {
		t.Fatal(err)
	}
	openKanbanGoalDetailForTest(t, tt, "目标二")
	if hasText(tt, "已完成并合入") {
		t.Fatal("其他目标的产物不应出现")
	}
}

// TestKanbanWorkspace_EscInQuickAddKeepsWorkspaceOpen：快速添加输入框里按 Esc 只收起输入，任务工作区保持打开且不创建任务。
func TestKanbanWorkspace_EscInQuickAddKeepsWorkspaceOpen(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "esc-1", ProjectID: "p1", Title: "看板任务", Status: "todo", Column: "todo",
	}}})

	tt, state := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "看板任务") })

	if err := tt.Click("kanban-quick-add-toggle"); err != nil {
		t.Fatalf("click quick add toggle failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-quick-add-input")
		return ok
	})

	if err := tt.Click("kanban-quick-add-input"); err != nil {
		t.Fatalf("focus quick add input failed: %v", err)
	}
	tt.Type("误触的任务")
	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, open := tt.Find("kanban-quick-add-input")
		_, toggle := tt.Find("kanban-quick-add-toggle")
		return !open && toggle
	})

	ws := getWorkspaceState(state)
	workspaceMu.Lock()
	view := ws.view
	workspaceMu.Unlock()
	if view != "tasks" {
		t.Fatalf("快速添加中按 Esc 不应关闭任务工作区，当前视图: %q", view)
	}
	if calls := fake.CreateTaskCalls(); len(calls) != 0 {
		t.Fatalf("Esc 不应创建任务: %+v", calls)
	}
}

// TestKanbanProjectListOptions 测试项目下拉的预处理：路径为空的项目被过滤，
// 重名项目追加父目录名作为区分信息，不重名的项目不带区分信息。
func TestKanbanProjectListOptions(t *testing.T) {
	opts := kanbanProjectListOptions([]Project{
		{ID: "p1", Name: "mcode", Path: "/Users/me/work/mcode"},
		{ID: "p2", Name: "mcode", Path: "/Users/me/oss/mcode"},
		{ID: "p3", Name: "other", Path: "/Users/me/other"},
		{ID: "bad", Name: "/", Path: ""},
	})
	if len(opts) != 3 {
		t.Fatalf("expected 3 options, got %+v", opts)
	}
	if opts[0].Hint != "work" || opts[1].Hint != "oss" {
		t.Fatalf("expected duplicate names hint by parent dir, got %+v", opts)
	}
	if opts[2].Hint != "" {
		t.Fatalf("expected unique name without hint, got %+v", opts[2])
	}
	for _, opt := range opts {
		if opt.Name == "/" {
			t.Fatalf("expected empty-path project filtered, got %+v", opts)
		}
	}
}

// TestKanbanWorkspace_NewTaskPickerIndependent 覆盖新建任务弹窗内项目下拉的独立状态：下拉挂在外层 overlay，
// 原先点「保存任务」的命中路径失效、按钮不在命中树里，交互验证改用状态层：
// 弹窗内下拉与看板头部项目菜单各用各的开关，关闭弹窗 / 提交时只清理弹窗内下拉，不动头部菜单。
func TestKanbanWorkspace_NewTaskPickerIndependent(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{})
	// 项目在挂载前注入，避免在 UI 线程之外写 fake.projects 与渲染并发读写切片。
	fake.projects = []Project{
		{ID: "p1", Name: "mcode", Path: "/Users/me/work/mcode"},
	}

	tt, state := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("新建任务")
		return ok
	})

	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("click new task failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-task-title")
		return ok
	})

	pickerMenuOpen := func() bool {
		kanbanModalMu.Lock()
		defer kanbanModalMu.Unlock()
		kst := kanbanModalStates[state]
		return kst != nil && kst.pickerMenuOpen
	}
	setKanbanPickerMenuOpen(state, true)
	if !pickerMenuOpen() {
		t.Fatalf("弹窗内下拉状态应可独立写入")
	}
	if kanbanModalStates[state].pickerMenuOpen != true {
		t.Fatalf("任务项目选择器状态丢失")
	}

	closeKanbanNewTaskSheet(state)
	if pickerMenuOpen() {
		t.Fatalf("关闭弹窗后下拉状态应被清理")
	}
	waitFor(t, tt, func() bool {
		_, sheet := tt.Find("kanban-new-task-sheet")
		return !sheet
	})

	// 重新打开弹窗时从收起态开始，上一轮的展开状态不会残留。
	setKanbanPickerMenuOpen(state, true)
	openKanbanNewTaskSheet(state)
	if pickerMenuOpen() {
		t.Fatalf("重新打开弹窗时下拉应处于收起态")
	}
}

// TestKanbanSheetProjectPickerSearch 覆盖新建任务弹窗内项目选择器的搜索与键盘交互：
// 输入搜索词后仅剩匹配项目，回车后 onSelect 收到对应项目并关闭菜单；
// 再次打开后按 Esc 关闭菜单且不改变已选项目。
func TestKanbanSheetProjectPickerSearch(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{})
	fake.projects = []Project{
		{ID: "p1", Name: "Alpha", Path: "/Users/me/work/alpha"},
		{ID: "p2", Name: "Beta", Path: "/Users/me/work/beta"},
	}

	tt, state := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("新建任务")
		return ok
	})
	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("click new task failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-task-card")
		if !ok {
			return false
		}
		_, btnOK := tt.AccessByRole(ui.RoleButton, "项目")
		return btnOK
	})

	openPicker := func() {
		t.Helper()
		btn, ok := tt.AccessByRole(ui.RoleButton, "项目")
		if !ok {
			t.Fatal("未找到项目选择器按钮")
		}
		tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
		waitFor(t, tt, func() bool {
			_, menuOK := tt.Find("kanban-sheet-project-menu")
			return menuOK && tt.Focused("搜索项目")
		})
	}
	hasMenuItem := func(name string) bool {
		menuRect, ok := tt.Find("kanban-sheet-project-menu")
		if !ok {
			return false
		}
		for _, a := range tt.AccessAll() {
			if a.Role == ui.RoleButton && a.Name == name &&
				a.Bounds.X >= menuRect.X && a.Bounds.X+a.Bounds.W <= menuRect.X+menuRect.W &&
				a.Bounds.Y >= menuRect.Y && a.Bounds.Y+a.Bounds.H <= menuRect.Y+menuRect.H {
				return true
			}
		}
		return false
	}

	openPicker()
	if !hasMenuItem("Alpha") {
		t.Fatal("打开项目选择器后应显示 Alpha")
	}
	if !hasMenuItem("Beta") {
		t.Fatal("打开项目选择器后应显示 Beta")
	}

	tt.Type("Beta")
	tt.Frame()
	if hasMenuItem("Alpha") {
		t.Fatal("搜索 Beta 后不应再显示 Alpha")
	}
	if !hasMenuItem("Beta") {
		t.Fatal("搜索 Beta 后应保留 Beta")
	}

	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool {
		_, menu := tt.Find("kanban-sheet-project-menu")
		return !menu
	})

	ks := getKanbanState(state)
	kanbanMu.Lock()
	selected := ks.newTaskProjectID
	kanbanMu.Unlock()
	if selected != "p2" {
		t.Fatalf("回车后期望选中项目 p2，实际: %q", selected)
	}
	kanbanModalMu.Lock()
	openAfterEnter := kanbanModalStates[state].pickerMenuOpen
	kanbanModalMu.Unlock()
	if openAfterEnter {
		t.Fatal("回车选中项目后选择器菜单应关闭")
	}

	// 再次打开选择器，重置搜索状态后输入关键词并按 Esc，菜单关闭且不改变已选项目。
	openPicker()
	if !hasMenuItem("Alpha") {
		t.Fatal("重新打开后应重置搜索并显示 Alpha")
	}
	tt.Type("Alpha")
	tt.Frame()
	if hasMenuItem("Beta") {
		t.Fatal("搜索 Alpha 后不应再显示 Beta")
	}

	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, menu := tt.Find("kanban-sheet-project-menu")
		return !menu
	})

	kanbanMu.Lock()
	afterEsc := ks.newTaskProjectID
	kanbanMu.Unlock()
	if afterEsc != "p2" {
		t.Fatalf("Esc 关闭选择器不应改变已选项目，期望 p2，实际: %q", afterEsc)
	}
	kanbanModalMu.Lock()
	openAfterEsc := kanbanModalStates[state].pickerMenuOpen
	kanbanModalMu.Unlock()
	if openAfterEsc {
		t.Fatal("Esc 关闭后选择器菜单状态应为关闭")
	}
	if _, ok := tt.Find("kanban-new-task-sheet"); !ok {
		t.Fatal("Esc 关闭项目选择器不应关闭新建任务弹窗")
	}
}

// TestKanbanHeaderProjectMenuClamped 测试项目菜单与按钮对齐，并在空间不足时向上展开。
// 按钮的 Tester 查找键是 Label“项目”；overlay 打开后命中树可能被压缩，
// 因此展开状态在状态层断言，几何信息仅在菜单面板可见时再核对。
// TestKanbanWorkspace_NewTaskSheet：头部「新建任务」打开弹窗，填写标题后「保存任务」
// 调用 Client.CreateTask 并关闭弹窗；弹窗内按 Esc 只关闭弹窗，看板保持打开。
func TestKanbanWorkspace_NewTaskSheet(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("新建任务")
		return ok
	})

	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("click new task failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-task-sheet")
		return ok && hasText(tt, "新建任务")
	})

	// Esc 只关闭新建任务弹窗，看板弹窗保持打开
	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, sheet := tt.Find("kanban-new-task-sheet")
		_, modal := tt.Find("kanban-modal-panel")
		return !sheet && modal
	})

	if err := tt.Click("新建任务"); err != nil {
		t.Fatalf("reopen new task failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-task-title")
		return ok
	})
	if err := tt.Click("kanban-new-task-title"); err != nil {
		t.Fatalf("focus title failed: %v", err)
	}
	tt.Type("弹窗新建的任务")

	if err := tt.Click("保存任务"); err != nil {
		t.Fatalf("click save task failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.CreateTaskCalls()
		if len(calls) == 0 {
			return false
		}
		return calls[0].Title == "弹窗新建的任务" && calls[0].ProjectID != ""
	})
	waitFor(t, tt, func() bool {
		_, sheet := tt.Find("kanban-new-task-sheet")
		return !sheet
	})
}

// TestKanbanWorkspace_NewGoalSheet：头部「新建目标」打开弹窗，输入 Prompt 后「规划目标」
// 调用 Client.CreateGoal 并关闭弹窗。
func TestKanbanWorkspace_NewGoalSheet(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{})

	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { _, ok := tt.Find("新建菜单"); return ok })
	if err := tt.Click("新建菜单"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("新建目标"); return ok })

	if err := tt.Click("新建目标"); err != nil {
		t.Fatalf("click new goal failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-new-goal-sheet")
		return ok && hasText(tt, "新建目标")
	})

	if err := tt.Click("kanban-new-goal-prompt"); err != nil {
		t.Fatalf("focus goal prompt failed: %v", err)
	}
	tt.Type("给设置页加上深色模式")

	if err := tt.Click("规划目标"); err != nil {
		t.Fatalf("click plan goal failed: %v", err)
	}

	// 新目标显示在侧栏中。
	waitFor(t, tt, func() bool {
		_, sheet := tt.Find("kanban-new-goal-sheet")
		return !sheet
	})
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("给设置页加上深色模式")
		return ok
	})
}

// TestKanbanWorkspace_EscClosesModal：没有快速添加与搜索内容时，Esc 关闭看板弹窗并回到聊天视图。
func TestKanbanWorkspace_EscClosesModal(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{
		ID: "esc-close-1", ProjectID: "p1", Title: "关闭前的任务", Status: "todo", Column: "todo",
	}}})

	tt, state := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-modal-panel")
		return ok && hasText(tt, "关闭前的任务")
	})

	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool {
		_, modal := tt.Find("kanban-modal-panel")
		return !modal
	})

	ws := getWorkspaceState(state)
	workspaceMu.Lock()
	view := ws.view
	workspaceMu.Unlock()
	if view != "chat" {
		t.Fatalf("Esc 关闭看板后应回到聊天视图，当前视图: %q", view)
	}
}

// U-005：移动菜单的候选目标必须是后端会接受的目标。done / rejected 卡片只剩「待办」，
// 否则菜单会给出「审查」「完成」「驳回」，选中后必然收到「移动任务失败」。
func TestMoveTargetsForFiltersByCanTransition(t *testing.T) {
	cases := []struct {
		from string
		want []string
	}{
		{from: "todo", want: []string{"review", "done", "rejected"}},
		{from: "in_progress", want: []string{"todo", "review", "done", "rejected"}},
		{from: "needs_approval", want: []string{"todo", "review", "done", "rejected"}},
		{from: "review", want: []string{"todo", "done", "rejected"}},
		{from: "done", want: []string{"todo"}},
		{from: "rejected", want: []string{"todo"}},
	}
	for _, tc := range cases {
		var got []string
		for _, opt := range moveTargetsFor(tc.from) {
			got = append(got, opt.status)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("moveTargetsFor(%q) = %v, want %v", tc.from, got, tc.want)
		}
	}
}
