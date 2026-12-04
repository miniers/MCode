package mcodeui

import (
	"fmt"
	"math"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTasksWindowToolbarAvoidsWindowsCaptionButtons(t *testing.T) {
	const captionWidth float32 = 138
	views := []struct {
		name      string
		rightMost string
	}{
		{name: "tasks", rightMost: "新建菜单"},
		{name: "automations", rightMost: "新建自动化"},
		{name: "attention", rightMost: "筛选任务"},
	}

	for _, width := range []int{840, 1140} {
		for _, v := range views {
			t.Run(fmt.Sprintf("windows/%d/%s", width, v.name), func(t *testing.T) {
				withTitleBarGOOS(t, "windows")
				s, view := buildTasksRoot(nil, WithTasksWindowMode(v.name))
				defer s.close()
				s.projects = []Project{{ID: "p1", Name: "项目一"}}
				getKanbanState(s).initialized = true

				tt := ui.NewTester(view, float32(width), 720)
				tt.SetTitleBar(ui.TitleBar{Height: TasksToolbarHeight, Right: captionWidth})

				bar, ok := tt.Find("tasks-window-toolbar")
				if !ok || bar.H != TasksToolbarHeight {
					t.Fatalf("顶栏不符: found=%v bounds=%+v", ok, bar)
				}
				r, ok := tt.Find(v.rightMost)
				if !ok {
					t.Fatalf("找不到最右侧元素 %q", v.rightMost)
				}
				limit := float32(width) - captionWidth
				if r.X+r.W > limit {
					t.Errorf("%s 右边缘 %v 超出 Windows 避让边界 %v (width=%d, captionWidth=%v)", v.rightMost, r.X+r.W, limit, width, captionWidth)
				}
			})
		}
	}

	t.Run("darwin/位置与改动前一致", func(t *testing.T) {
		withTitleBarGOOS(t, "darwin")
		const width = 1140
		s, view := buildTasksRoot(nil, WithTasksWindowMode("tasks"))
		defer s.close()
		s.projects = []Project{{ID: "p1", Name: "项目一"}}
		getKanbanState(s).initialized = true

		tt := ui.NewTester(view, width, 720)
		tt.SetTitleBar(ui.TitleBar{Height: 32, Left: 78})

		r, ok := tt.Find("新建菜单")
		if !ok {
			t.Fatal("找不到新建菜单按钮")
		}
		wantRight := float32(width) - Space5
		if math.Abs(float64((r.X+r.W)-wantRight)) > 0.5 {
			t.Errorf("macOS 新建菜单右边缘 = %v, want %v", r.X+r.W, wantRight)
		}
	})

	if got := hiddenTitleBarHeight("windows", int(TasksToolbarHeight)); got != int(TasksToolbarHeight) {
		t.Errorf("windows TitleBarHeight = %v, want %v", got, int(TasksToolbarHeight))
	}
}
