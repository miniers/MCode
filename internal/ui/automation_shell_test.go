package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAutomationShellActionsAndLeaveGuard(t *testing.T) {
	s := &chatState{}
	as := getAutomationState(s)
	called := 0
	next := func() { called++ }
	if !prepareAutomationLeave(s, next) || called != 0 {
		t.Fatal("无修改时应由调用者继续")
	}
	as.editorOpen = true
	as.name = "修改"
	if prepareAutomationLeave(s, next) || !as.confirmDiscard || as.pendingLeave == nil {
		t.Fatal("未保护未保存修改")
	}
	if !handleAutomationEscape(s) || as.pendingLeave != nil || called != 0 {
		t.Fatal("取消确认后不应离开")
	}
}

func TestAutomationShellCreateChooseProject(t *testing.T) {
	s := &chatState{projects: []Project{{ID: "p1"}, {ID: "p2"}}}
	as := getAutomationState(s)
	as.projectID = ""
	var choose func(string)
	requestNewAutomation(s, "", func(callback func(string)) { choose = callback })
	if choose == nil || as.editorOpen {
		t.Fatal("应先选择项目")
	}
	choose("p2")
	choose("p1")
	if !as.editorOpen || as.editorProjectID != "p2" || as.projectID != "" {
		t.Fatal("所选项目或范围不正确")
	}
	as.editorOpen = false
	requestNewAutomation(s, "p1", func(func(string)) { t.Fatal("单项目不应选择项目") })
	if !as.editorOpen || as.editorProjectID != "p1" {
		t.Fatal("单项目新建失败")
	}
}

func TestAutomationShellEscape(t *testing.T) {
	s := &chatState{}
	as := getAutomationState(s)
	as.editorOpen = true
	as.name = "修改"
	if !handleAutomationEscape(s) || !as.confirmDiscard {
		t.Fatal("未保护草稿")
	}
	if !handleAutomationEscape(s) || as.confirmDiscard || !as.editorOpen {
		t.Fatal("未关闭确认")
	}
	as.editorOpen = false
	as.openRunID = "run"
	as.narrowDetail = true
	if !handleAutomationEscape(s) || as.openRunID != "" || !as.narrowDetail {
		t.Fatal("未先返回运行列表")
	}
	if !handleAutomationEscape(s) || as.narrowDetail {
		t.Fatal("未返回自动化列表")
	}
	if handleAutomationEscape(s) {
		t.Fatal("无可关闭内容时不应消费")
	}
}

func TestAutomationShellLeaveDiscardRunsNextOnce(t *testing.T) {
	tt, s := newWorkspaceTester(t, NewFakeClient(), "automations")
	waitFor(t, tt, func() bool { return hasText(tt, "此项目没有自动化") || hasText(tt, "还没有自动化") })
	requestNewAutomation(s, "p1", nil)
	waitFor(t, tt, func() bool { return tt.Focused("automation-name-input") })
	tt.Type("草稿")
	called := 0
	next := func() { called++ }
	if prepareAutomationLeave(s, next) {
		t.Fatal("草稿未阻止离开")
	}
	waitFor(t, tt, func() bool { return hasText(tt, "继续编辑") })
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Fatal("继续编辑执行了回调")
	}
	if prepareAutomationLeave(s, next) {
		t.Fatal("草稿未阻止离开")
	}
	waitFor(t, tt, func() bool { return hasText(tt, "放弃") })
	if err := tt.Click("放弃"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if called != 1 {
		t.Fatalf("回调执行 %d 次", called)
	}
}

func TestAutomationShellClearSearchIsolation(t *testing.T) {
	s := &chatState{}
	as := getAutomationState(s)
	as.initialized, as.filter, as.unreadOnly = true, 1, true
	autoSearch, taskSearch := "自动化", "任务"
	tt := ui.NewTester(func() {
		renderAutomationWorkspaceInScope(s, automationWorkspaceProps{SearchText: autoSearch, ClearSearch: func() { autoSearch = "" }})
	}, 800, 600)
	tt.Frame()
	if err := tt.Click("清除筛选"); err != nil {
		t.Fatal(err)
	}
	if autoSearch != "" || taskSearch != "任务" || as.filter != 0 || as.unreadOnly {
		t.Fatal("清除筛选影响了其他搜索或未重置筛选")
	}
}

func TestAutomationVisualEmptyStates(t *testing.T) {
	for _, tc := range []struct {
		name, scope, search, want string
		loading                   bool
		err                       string
	}{
		{name: "all", want: "还没有自动化"},
		{name: "project", scope: "p1", want: "此项目没有自动化"},
		{name: "filtered", search: "x", want: "无匹配结果"},
		{name: "loading", loading: true, want: "正在加载自动化…"},
		{name: "error", err: "读取失败", want: "读取失败"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &chatState{}
			as := getAutomationState(s)
			as.initialized, as.projectID, as.loading, as.err = true, tc.scope, tc.loading, tc.err
			tt := ui.NewTester(func() {
				renderAutomationWorkspaceInScope(s, automationWorkspaceProps{ScopeID: tc.scope, SearchText: tc.search})
			}, 800, 600)
			tt.Frame()
			if !hasText(tt, tc.want) {
				t.Fatalf("缺少 %s", tc.want)
			}
			for _, text := range []string{"还没有自动化", "此项目没有自动化", "无匹配结果", "正在加载自动化…", "读取失败"} {
				if text != tc.want && hasText(tt, text) {
					t.Fatalf("错误显示 %s", text)
				}
			}
		})
	}
}

// TestAutomationProjectPickerSearch 验证自动化顶栏与空态的项目选择浮层均支持搜索过滤与回车选中。
func TestAutomationProjectPickerSearch(t *testing.T) {
	t.Run("top_bar", func(t *testing.T) {
		t.Setenv("MCODE_DATA", t.TempDir())
		s, view := buildTasksRoot(nil, WithTasksWindowMode("automations"))
		defer s.close()
		s.projects = []Project{{ID: "p1", Name: "项目一"}, {ID: "p2", Name: "项目二"}}
		as := getAutomationState(s)
		as.initialized = true
		as.autos = []Automation{{ID: "a1", ProjectID: "p1", Name: "已有自动化"}}
		tt := ui.NewTester(view, 1140, 720)
		tt.Frame()

		if err := tt.Click("新建自动化"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !as.chooseProjectOpen {
			t.Fatal("未打开项目选择浮层")
		}
		if !tt.Focused("搜索项目") {
			t.Fatal("顶栏项目选择浮层应聚焦搜索框")
		}
		tt.Type("二")
		tt.Frame()
		hasPopoverProject := func(name string) bool {
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleButton && a.Name == name && a.Bounds.X >= TasksSidebarWidth {
					return true
				}
			}
			return false
		}
		if hasPopoverProject("项目一") {
			t.Fatal("输入搜索词后不应再显示项目一")
		}
		if !hasPopoverProject("项目二") {
			t.Fatal("输入搜索词后应保留项目二")
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if as.chooseProjectOpen || !as.editorOpen || as.editorProjectID != "p2" {
			t.Fatalf("回车后未选中项目二或未关闭浮层: open=%v editor=%v project=%q", as.chooseProjectOpen, as.editorOpen, as.editorProjectID)
		}
	})

	t.Run("empty_state", func(t *testing.T) {
		s := &chatState{projects: []Project{{ID: "p1", Name: "项目一"}, {ID: "p2", Name: "项目二"}}}
		as := getAutomationState(s)
		as.initialized = true
		tt := ui.NewTester(func() {
			renderAutomationScopedBody(s, automationWorkspaceProps{})
		}, 1140, 720)
		tt.Frame()

		if err := tt.Click("新建自动化"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !as.chooseProjectOpen {
			t.Fatal("未打开项目选择浮层")
		}
		if !tt.Focused("搜索项目") {
			t.Fatal("空态项目选择浮层应聚焦搜索框")
		}
		tt.Type("二")
		tt.Frame()
		if _, ok := tt.AccessByRole(ui.RoleButton, "项目一"); ok {
			t.Fatal("输入搜索词后不应再显示项目一")
		}
		if _, ok := tt.AccessByRole(ui.RoleButton, "项目二"); !ok {
			t.Fatal("输入搜索词后应保留项目二")
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if as.chooseProjectOpen || !as.editorOpen || as.editorProjectID != "p2" {
			t.Fatalf("回车后未选中项目二或未关闭浮层: open=%v editor=%v project=%q", as.chooseProjectOpen, as.editorOpen, as.editorProjectID)
		}
	})
}
