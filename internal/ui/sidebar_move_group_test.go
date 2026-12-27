package mcodeui

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

func moveGroupFake() *FakeClient {
	now := time.Now()
	fake := NewFakeClient()
	fake.SetChatsProjectID("chats-builtin")
	fake.SetProjectsAndThreads(
		[]Project{{ID: "chats-builtin", Name: "对话"}, {ID: "p1", Name: "普通项目"}},
		map[string][]Thread{
			"chats-builtin": {
				{ID: "c1", ProjectID: "chats-builtin", Title: "起点会话", UpdatedAt: now},
				{ID: "c2", ProjectID: "chats-builtin", Title: "派生甲", UpdatedAt: now},
				{ID: "c3", ProjectID: "chats-builtin", Title: "派生乙", UpdatedAt: now},
				{ID: "c4", ProjectID: "chats-builtin", Title: "无关会话", UpdatedAt: now},
			},
			"p1": {},
		},
	)
	fake.forkFamily = map[string][]Thread{"c1": {{ID: "c2", Title: "派生甲"}, {ID: "c3", Title: "派生乙"}}}
	return fake
}

func threadIDsIn(s *chatState, projectID string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ids []string
	for _, th := range s.threadsByProj[projectID] {
		ids = append(ids, th.ID)
	}
	slices.Sort(ids)
	return ids
}

func openMoveMenu(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	if err := tt.RightClick(title); err != nil {
		t.Fatalf("RightClick %s 失败: %v", title, err)
	}
	tt.Frame()
	if err := tt.ChooseMenuItem("移到项目…"); err != nil {
		t.Fatalf("ChooseMenuItem 移到项目… 失败: %v", err)
	}
	waitFor(t, tt, func() bool { return tt.Focused("搜索项目") })
}

// TestMoveForkFamilyToNewProject 验证派生会话默认全选、可取消，并可新建项目后整组移入。
func TestMoveForkFamilyToNewProject(t *testing.T) {
	testenv.TempHome(t)
	fake := moveGroupFake()
	dir := filepath.Join(t.TempDir(), "新项目")
	state, view := buildRoot(fake, WithPickFolder(func() (string, bool) { return dir, true }))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "起点会话") })

	openMoveMenu(t, tt, "起点会话")
	waitFor(t, tt, func() bool {
		a, okA := tt.AccessByRole(ui.RoleCheckBox, "派生甲")
		b, okB := tt.AccessByRole(ui.RoleCheckBox, "派生乙")
		return okA && okB && a.Checked && b.Checked
	})
	if _, ok := tt.AccessByRole(ui.RoleCheckBox, "无关会话"); ok {
		t.Fatal("无派生关系的会话不应出现在清单里")
	}
	box, _ := tt.AccessByRole(ui.RoleCheckBox, "派生乙")
	tt.ClickAt(ui.Point{X: box.Bounds.X + box.Bounds.W/2, Y: box.Bounds.Y + box.Bounds.H/2})
	waitFor(t, tt, func() bool {
		b, ok := tt.AccessByRole(ui.RoleCheckBox, "派生乙")
		return ok && !b.Checked
	})
	assertReactiveClean(t, tt, "sidebar")

	if err := tt.Click("新建项目…"); err != nil {
		t.Fatalf("点击新建项目失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return slices.Equal(threadIDsIn(state, "p3"), []string{"c1", "c2"}) &&
			slices.Equal(threadIDsIn(state, "chats-builtin"), []string{"c3", "c4"}) &&
			hasText(tt, "新项目")
	})
	if !fake.HasAddProjectCall(dir) {
		t.Fatal("应按所选文件夹新建项目")
	}
}

// TestMoveToNewProjectCanceled 验证取消选择文件夹时不新建项目也不移动。
func TestMoveToNewProjectCanceled(t *testing.T) {
	testenv.TempHome(t)
	fake := moveGroupFake()
	picked := make(chan struct{})
	state, view := buildRoot(fake, WithPickFolder(func() (string, bool) { defer close(picked); return "", false }))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "无关会话") })
	openMoveMenu(t, tt, "无关会话")
	if err := tt.Click("新建项目…"); err != nil {
		t.Fatalf("点击新建项目失败: %v", err)
	}
	<-picked
	waitFor(t, tt, func() bool { return !tt.Focused("搜索项目") })
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if len(fake.addProjectCalls) != 0 || len(fake.moveThreadToProjectCalls) != 0 {
		t.Fatalf("取消后不应有改动: add=%v move=%v", fake.addProjectCalls, fake.moveThreadToProjectCalls)
	}
}

// TestMoveRunningThreadPending 验证运行中的会话留在原处并提示，等后端移动后侧栏自动更新到新项目。
func TestMoveRunningThreadPending(t *testing.T) {
	testenv.TempHome(t)
	fake := moveGroupFake()
	fake.moveThreadPending = []string{"c4"}
	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "无关会话") })
	openMoveMenu(t, tt, "无关会话")
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return hasText(tt, "1 个会话正在运行，本轮结束后自动移动") })
	if got := threadIDsIn(state, "p1"); len(got) != 0 {
		t.Fatalf("运行中的会话不应提前移动: %v", got)
	}

	// 后端在本轮结束后移动，并放进本地还不认识的项目。
	fake.mu.Lock()
	fake.projects = append(fake.projects, Project{ID: "agent-new", Name: "代办新项目"})
	_ = fake.moveThreadToProjectLocked("c4", "agent-new")
	fake.mu.Unlock()
	state.applyThreadSummary(Thread{ID: "c4", ProjectID: "agent-new", Title: "无关会话"})
	if got := threadIDsIn(state, "chats-builtin"); slices.Contains(got, "c4") {
		t.Fatalf("移动后不应仍留在原项目: %v", got)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "代办新项目") && slices.Equal(threadIDsIn(state, "agent-new"), []string{"c4"})
	})
}
