package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTasksSidebarSectionsAndDuplicateProjects(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.projects = []Project{{ID: "one", Name: "同名"}, {ID: "two", Name: "同名"}}
	ks := getKanbanState(s)
	ks.initialized = true
	ks.destination = "tasks"
	tt := ui.NewTester(func() {
		kanbanMu.Lock()
		scope := ks.scopeID
		kanbanMu.Unlock()
		renderTasksWindowSidebar(s, ks, kanbanModalBodyProps{destination: "tasks", scopeID: scope})
	}, 840, 720)
	tt.Frame()
	tasks, ok := tt.Find("kanban-destination-tasks")
	if !ok {
		t.Fatal("缺少任务目的")
	}
	autos, ok := tt.Find("kanban-destination-automations")
	if !ok {
		t.Fatal("缺少自动化目的")
	}
	all, ok := tt.Find("全部项目")
	if !ok {
		t.Fatal("缺少全部项目")
	}
	if gap := autos.Y - (tasks.Y + tasks.H); gap >= Space5 {
		t.Fatalf("目的行间距过大: %v", gap)
	}
	if gap := all.Y - (autos.Y + autos.H); gap < Space5 {
		t.Fatalf("区段间距过小: %v", gap)
	}
	if hasText(tt, "目标") {
		t.Fatal("无目标时显示分组")
	}
	for i, id := range []string{"one", "two"} {
		tt.ClickAt(ui.Point{X: all.X + Space3, Y: all.Y + all.H + RowHeight*float32(i) + RowHeight/2})
		kanbanMu.Lock()
		got := ks.scopeID
		kanbanMu.Unlock()
		if got != id {
			t.Fatalf("点击项目 %s 后范围为 %s", id, got)
		}
		tt.Frame()
	}
}

func TestTasksSidebarPlanReviewOpensDetail(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	ks := getKanbanState(s)
	ks.destination = "tasks"
	board := KanbanBoard{Goals: []KanbanGoal{{ID: "g", Title: "计划", Status: "plan_review"}}}
	tt := ui.NewTester(func() {
		renderTasksWindowSidebar(s, ks, kanbanModalBodyProps{destination: "tasks", board: board})
	}, 840, 720)
	tt.Frame()
	if err := tt.Click("确认目标计划 计划"); err != nil {
		t.Fatal(err)
	}
	kanbanMu.Lock()
	id, open := ks.goalID, ks.goalDetailOpen
	kanbanMu.Unlock()
	if id != "g" || !open {
		t.Fatalf("目标详情状态: %q %v", id, open)
	}
}

func TestTasksSidebarBackgroundKanbanLoadPostsToWindow(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	ks := getKanbanState(s)
	ks.destination = "tasks"
	tt := ui.NewTester(func() {
		renderTasksWindowSidebar(s, ks, kanbanModalBodyProps{destination: "tasks"})
	}, 840, 720)
	tt.Frame()
	signal := kanbanStateSignal(s)
	before := signal.Peek()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.invalidateKanban()
	}()
	<-done
	if got := signal.Peek(); got != before {
		t.Fatalf("窗口刷新前看板修订号 = %d，期望 %d", got, before)
	}
	tt.Frame()
	if s.uiContext() == nil {
		t.Fatal("侧栏未绑定窗口上下文")
	}
	if got := signal.Peek(); got != before+1 {
		t.Fatalf("看板修订号 = %d，期望 %d", got, before+1)
	}
}

func TestTasksSidebarAutomationUnreadBadge(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	t.Cleanup(func() {
		automationMu.Lock()
		delete(automationStates, s)
		automationMu.Unlock()
	})
	ks := getKanbanState(s)
	ks.destination = "tasks"
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderTasksWindowSidebar(s, ks, kanbanModalBodyProps{destination: "tasks"})
	}, 840, 720)
	for _, tc := range []struct {
		name        string
		initialized bool
		known       bool
		unread      int
		want        bool
	}{
		{"未读", true, true, 7, true},
		{"无未读", true, true, 0, false},
		{"未知", true, false, 7, false},
		{"未初始化", false, true, 7, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			automationMu.Lock()
			automationStates[s] = &automationState{initialized: tc.initialized, unreadKnown: tc.known, unread: map[string]int{"a": tc.unread}}
			automationMu.Unlock()
			s.invalidateKanban()
			tt.Frame()
			if got := hasText(tt, "7"); got != tc.want {
				t.Fatalf("未读数字显示 = %v，期望 %v", got, tc.want)
			}
			if tc.want {
				badge, ok := tt.Find("7")
				auto, autoOK := tt.Find("kanban-destination-automations")
				if !ok || !autoOK || badge.Y < auto.Y || badge.Y >= auto.Y+auto.H {
					t.Fatal("未读数字不在自动化行内")
				}
			}
		})
	}
}

func TestTasksSidebarTextColors(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Effect(func() {
			if tasksSidebarTextColor(true) != ThemePrimaryText() || tasksSidebarTextColor(false) != ThemeSecondaryText() {
				t.Error("侧栏文字颜色不正确")
			}
			if tasksSidebarIconColor(true) != ThemeAccent() || tasksSidebarIconColor(false) != ThemeSecondaryText() {
				t.Error("侧栏图标颜色不正确")
			}
		})
	}, 100, 100)
	for _, dark := range []bool{false, true} {
		tt.SetDark(dark)
		tt.Frame()
	}
}

func TestTruncatedTitleTooltip(t *testing.T) {
	cases := []struct {
		name    string
		title   string
		width   float32
		wantTip bool
	}{
		{
			name:    "short_title_wide_container",
			title:   "短标题",
			width:   400,
			wantTip: false,
		},
		{
			name:    "long_title_narrow_container",
			title:   "这是一个非常长的侧栏任务目标标题用于在窄容器内触发截断并显示完整悬停提示",
			width:   140,
			wantTip: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tt := ui.NewTester(func() {
				ui.Box().Style(style.Width(tc.width)).Children(func() {
					tasksSidebarRow("tasks-sidebar-trunc-row", tc.title, 0, false, nil, func() {})
				})
			}, tc.width+80, 120)
			tt.Frame()

			rect, ok := tt.Find(tc.title)
			if !ok {
				t.Fatalf("未找到侧栏标题行 %q, texts=%v", tc.title, tt.Texts())
			}
			tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
			tt.Frame()
			tt.Advance(650 * time.Millisecond)
			tt.Frame()

			tip, hasTip := tt.AccessByRole(ui.RoleTooltip, "")
			if tc.wantTip {
				if !hasTip || !tooltipHasText(tt, tc.title) {
					t.Fatalf("长标题截断后应显示完整 Tooltip %q, got hasTip=%v tip=%+v", tc.title, hasTip, tip)
				}
			} else if hasTip {
				t.Fatalf("短标题未截断时不应显示 Tooltip, got tip=%+v", tip)
			}
		})
	}
}
