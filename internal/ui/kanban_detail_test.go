package mcodeui

import (
	"context"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

type blockedReviewClient struct {
	*FakeClient
	calls   atomic.Int32
	release chan struct{}
}

type slowDetailClient struct {
	*FakeClient
	started chan struct{}
	release chan struct{}
}

func (f *slowDetailClient) History(_ context.Context, id string) ([]Message, error) {
	if id == "thread-a" {
		close(f.started)
		<-f.release
		return []Message{{Text: "旧响应 A"}}, nil
	}
	return []Message{{Text: "新响应 B"}}, nil
}

func TestKanbanDetailDiscardsSlowPreviousResponse(t *testing.T) {
	fake := &slowDetailClient{FakeClient: NewFakeClient(), started: make(chan struct{}), release: make(chan struct{})}
	var release sync.Once
	t.Cleanup(func() { release.Do(func() { close(fake.release) }) })
	a := KanbanTask{ID: "a", ProjectID: "p1", Title: "任务 A", ThreadID: "thread-a", Status: "todo", Column: "todo"}
	b := KanbanTask{ID: "b", ProjectID: "p1", Title: "任务 B", ThreadID: "thread-b", Status: "todo", Column: "todo"}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{a, b}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, a.Title) })
	s.openTaskDetail(a)
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-detail-tab-session"); return ok })
	if err := tt.Click("kanban-detail-tab-session"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		select {
		case <-fake.started:
			return true
		default:
			return false
		}
	})
	s.openTaskDetail(b)
	waitFor(t, tt, func() bool { return hasText(tt, b.Title) })
	if err := tt.Click("kanban-detail-tab-session"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "新响应 B") })
	tt.Frame()
	release.Do(func() { close(fake.release) })
	ws := getWorkspaceState(s)
	deadline := time.Now().Add(uiWaitTimeout)
	for {
		workspaceMu.Lock()
		queued := len(ws.updates) > 0
		workspaceMu.Unlock()
		if queued {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("旧响应未入队")
		}
		time.Sleep(time.Millisecond)
	}
	tt.Frame()
	if hasText(tt, "旧响应 A") || !hasText(tt, "新响应 B") {
		t.Fatal("旧响应覆盖了当前任务")
	}
}

func (f *blockedReviewClient) ReviewTask(ctx context.Context, id, decision, feedback string, revision int) (KanbanTask, error) {
	f.calls.Add(1)
	<-f.release
	return f.FakeClient.ReviewTask(ctx, id, decision, feedback, revision)
}

func TestKanbanDetailDoubleAcceptOnlyOneRequest(t *testing.T) {
	fake := &blockedReviewClient{FakeClient: NewFakeClient(), release: make(chan struct{})}
	t.Cleanup(func() { close(fake.release) })
	task := KanbanTask{ID: "double", ProjectID: "p1", Title: "双击", Status: "review", Column: "review", CanReview: true, CanApprove: true}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	s.openTaskDetail(task)
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-task-detail-accept"); return ok })
	if err := tt.Click("kanban-task-detail-accept"); err != nil {
		t.Fatal(err)
	}
	_ = tt.Click("kanban-task-detail-accept")
	waitFor(t, tt, func() bool { return fake.calls.Load() == 1 })
	if got := fake.calls.Load(); got != 1 {
		t.Fatalf("评审请求数 = %d", got)
	}
}

func TestKanbanDetailBusyMenuActionsUnavailable(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{ID: "busy", ProjectID: "p1", Title: "忙碌任务", Status: "done", Column: "done", CanMove: true}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	ks := getKanbanState(s)
	kanbanMu.Lock()
	ks.doneExpanded = true
	kanbanMu.Unlock()
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	s.openTaskDetail(task)
	if !beginKanbanTask(ks, task.ID) {
		t.Fatal("无法设置忙碌状态")
	}
	defer endKanbanTask(ks, task.ID)
	waitFor(t, tt, func() bool { _, ok := tt.Find("任务更多操作"); return ok })
	if err := tt.Click("任务更多操作"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-detail-delete"); return ok })
	if _, ok := tt.Find("kanban-detail-move-todo"); ok {
		t.Fatal("忙碌时不应提供移动")
	}
	_ = tt.Click("kanban-detail-delete")
	tt.Frame()
	if _, ok := tt.Find("kanban-detail-delete-confirm"); ok {
		t.Fatal("忙碌时不应允许删除")
	}
}

type mergeFailedClient struct{ *FakeClient }

func (f *mergeFailedClient) ReviewTask(_ context.Context, id, decision, feedback string, revision int) (KanbanTask, error) {
	task := KanbanTask{ID: id, ProjectID: "p1", Title: "合并任务", Status: "review", Column: "review", CanReview: true, CanApprove: true, ReviewStatus: "merge_failed", LastFailureReason: "存在冲突", Revision: revision}
	f.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	return task, nil
}

func TestKanbanDetailMergeFailureKeepsPanel(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{ID: "merge", ProjectID: "p1", Title: "合并任务", Status: "review", Column: "review", CanReview: true, CanApprove: true}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	tt, s := newWorkspaceTester(t, &mergeFailedClient{fake}, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	s.openTaskDetail(task)
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-task-detail-accept"); return ok })
	if err := tt.Click("kanban-task-detail-accept"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "合并失败: 存在冲突") })
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	if kanbanStates[s].detailTaskID != task.ID {
		t.Fatal("合并失败时详情不应关闭")
	}
}

func TestKanbanDetailMissingTaskIsVisible(t *testing.T) {
	fake := NewFakeClient()
	tt, s := newWorkspaceTester(t, fake, "tasks")
	s.openTaskDetail(KanbanTask{ID: "missing"})
	waitFor(t, tt, func() bool { return hasText(tt, "任务已不存在") })
}

func TestKanbanDetailHeaderKeyOnMissingTask(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	ks := getKanbanState(s)
	ks.detailTaskID = "task"
	ks.detailTab = "result"
	ks.board.Tasks = []KanbanTask{{ID: "task", Title: "任务标题", Status: "todo"}}
	tt := ui.NewTester(func() { renderTaskDetailContent(s, ks) }, 700, 800)
	if !hasText(tt, "任务标题") {
		t.Fatal("缺少任务标题")
	}

	var logs strings.Builder
	func() {
		previous := log.Writer()
		log.SetOutput(&logs)
		defer log.SetOutput(previous)
		kanbanMu.Lock()
		ks.board.Tasks = nil
		kanbanMu.Unlock()
		s.invalidateKanban()
		tt.Frame()
	}()
	if !hasText(tt, "任务已不存在") {
		t.Fatal("缺少任务空态")
	}
	if strings.Contains(logs.String(), "ui: key kanban-detail-header given twice under one parent") {
		t.Fatal("任务消失时看板详情标题的 key 重复")
	}
}

func TestKanbanDetailDraftSurvivesThemeSwitch(t *testing.T) {
	task := KanbanTask{ID: "draft", Title: "原标题", Notes: "原备注", Status: "todo", Column: "todo", Revision: 1}
	for _, tc := range []struct {
		field, original, label, draft string
	}{
		{"title", task.Title, locale.T("swmKanbanTaskTitle"), "标题草稿"},
		{"notes", task.Notes, locale.T("swmKanbanTaskNotes"), "备注草稿"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			resetRuntimeTheme(t)
			setActiveTheme(config.AppearanceConfig{Theme: config.ThemeDark})
			fake := newKanbanEditFakeClient()
			fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
			s := newChatState(fake)
			t.Cleanup(s.close)
			ks := getKanbanState(s)
			ks.board.Tasks = []KanbanTask{task}
			s.openTaskDetail(task)

			renders := 0
			tt := ui.NewTester(func() {
				applyAppTheme()
				renders++
				renderTaskDetailContent(s, ks)
			}, 900, 700)
			if err := tt.Click(tc.original); err != nil {
				t.Fatal(err)
			}
			waitFor(t, tt, func() bool { return tt.Focused(tc.label) })
			tt.Key(ui.Cmd, ui.KeyA)
			tt.Type(tc.draft)
			assertDraft := func() {
				t.Helper()
				for _, node := range tt.Access().Nodes {
					if node.Role == ui.RoleTextField && node.Label == tc.label {
						if node.Value != tc.draft {
							t.Fatalf("%s = %q，期望 %q", tc.label, node.Value, tc.draft)
						}
						return
					}
				}
				t.Fatalf("缺少输入框 %q", tc.label)
			}
			assertDraft()

			before := renders
			setActiveTheme(config.AppearanceConfig{Theme: config.ThemeLight})
			tt.Advance(250 * time.Millisecond)
			tt.Frame()
			if renders != before {
				t.Fatalf("切换主题不应重建根视图：before=%d after=%d", before, renders)
			}
			assertDraft()
			if kanbanTaskBusy(ks, task.ID) {
				t.Fatal("切换主题时开始提交草稿")
			}
			fake.mu.Lock()
			calls := len(fake.updateCalls)
			fake.mu.Unlock()
			if calls != 0 {
				t.Fatalf("切换主题时调用 UpdateTask %d 次", calls)
			}
			kanbanMu.Lock()
			got := ks.board.Tasks[0]
			kanbanMu.Unlock()
			if got.Title != task.Title || got.Notes != task.Notes {
				t.Fatalf("任务内容改变：标题 %q，备注 %q", got.Title, got.Notes)
			}
		})
	}
}

func TestKanbanDetailSheetAndPanelShareContent(t *testing.T) {
	for _, width := range []int{800, 1400} {
		fake := NewFakeClient()
		task := KanbanTask{ID: "shared", ProjectID: "p1", Title: "共同内容", AcceptanceCriteria: "[你验] 人工验收", Status: "todo", Column: "todo"}
		fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
		var s *chatState
		tt := ui.NewTester(Root(fake, func(state *chatState) { s = state }), float32(width), 800)
		waitFor(t, tt, func() bool { return s != nil })
		s.openWorkspace("tasks")
		waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
		s.openTaskDetail(task)
		waitFor(t, tt, func() bool { return hasText(tt, "验收标准: [你验] 人工验收") })
	}
}

func TestKanbanDetailCloseReturnsFocus(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "focus", ProjectID: "p1", Title: "焦点任务", Status: "todo", Column: "todo"}}})
	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "焦点任务") })
	if err := tt.Click("焦点任务"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-task-detail-close"); return ok })
	if err := tt.Click("kanban-task-detail-close"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return tt.Focused("焦点任务") })
}

func TestKanbanDetailNoApproveOrReviewThread(t *testing.T) {
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "review", ProjectID: "p1", Title: "无批准权限", Status: "review", Column: "review", CanReview: true}}})
	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "无批准权限") })
	if err := tt.Click("无批准权限"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-task-detail-accept"); return ok })
	_ = tt.Click("kanban-task-detail-accept")
	tt.Frame()
	if len(fake.ReviewTaskCalls()) != 0 {
		t.Fatal("没有批准权限时不应提交")
	}
	if err := tt.Click("kanban-detail-tab-session"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, "评审会话") {
		t.Fatal("没有评审会话 ID 时不应显示入口")
	}
}

func TestKanbanDetailMoreMenuAndDeleteConfirmation(t *testing.T) {
	fake := NewFakeClient()
	task := KanbanTask{ID: "menu", ProjectID: "p1", Title: "菜单任务", Status: "done", Column: "done", CanMove: true}
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{task}})
	tt, s := newWorkspaceTester(t, fake, "tasks")
	ks := getKanbanState(s)
	kanbanMu.Lock()
	ks.doneExpanded = true
	kanbanMu.Unlock()
	waitFor(t, tt, func() bool { return hasText(tt, task.Title) })
	s.openTaskDetail(task)
	waitFor(t, tt, func() bool { _, ok := tt.Find("任务更多操作"); return ok })
	if err := tt.Click("任务更多操作"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-detail-delete"); return ok })
	if _, ok := tt.Find("kanban-detail-move-todo"); !ok {
		t.Fatal("应提供重新打开")
	}
	if _, ok := tt.Find("kanban-detail-move-review"); ok {
		t.Fatal("不允许的动作不应出现")
	}
	if err := tt.Click("kanban-detail-delete"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-detail-delete-confirm"); return ok })
	if err := tt.Click("kanban-detail-delete-cancel"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("kanban-detail-delete-confirm"); return !ok })
}

func TestKanbanDetailCloseMissingCard(t *testing.T) {
	tt, s := newWorkspaceTester(t, NewFakeClient(), "tasks")
	s.openTaskDetail(KanbanTask{ID: "deleted"})
	waitFor(t, tt, func() bool { return hasText(tt, "任务已不存在") })
	if err := tt.Click("kanban-task-detail-close"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
}
