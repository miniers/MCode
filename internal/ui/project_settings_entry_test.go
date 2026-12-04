package mcodeui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestOpenProjectSettings(t *testing.T) {
	resetSettingsWindowForTest()
	t.Cleanup(resetSettingsWindowForTest)

	owner := newChatState(NewFakeClient())
	t.Cleanup(owner.close)
	st := NewSettingsState(settingsTestDir(t), nil, owner)
	setChatSettings(owner, st)

	projA := Project{ID: "proj-a", Name: "ProjectA", Path: t.TempDir()}
	projB := Project{ID: "proj-b", Name: "ProjectB", Path: t.TempDir()}
	owner.mu.Lock()
	owner.projects = []Project{projA, projB}
	owner.mu.Unlock()

	// 入参不合法时直接返回，不打开设置窗口。
	openProjectSettings(nil, projA.ID)
	openProjectSettings(owner, "")
	if st.IsOpen() {
		t.Fatal("owner 为 nil 或 projectID 为空时不应打开设置窗口")
	}

	// 打开项目设置并选中项目 B。
	openProjectSettings(owner, projB.ID)
	open := st.IsOpen()
	st.mu.Lock()
	page := st.currentPage
	st.mu.Unlock()
	if !open || page != "project" || resolveProjectPageID(st) != projB.ID {
		t.Fatalf("打开项目 B 失败：打开 %v，页面 %q，选中项目 %q", open, page, resolveProjectPageID(st))
	}

	// 切到其他页面并打开面板后，再次调用应切回项目页并选中项目 A。
	openProviderSettings(owner, "claude")
	openProjectSettings(owner, projA.ID)
	open = st.IsOpen()
	st.mu.Lock()
	page, sheet := st.currentPage, st.openSheet
	st.mu.Unlock()
	if !open || page != "project" || sheet != "" || resolveProjectPageID(st) != projA.ID {
		t.Fatalf("切回项目 A 失败：打开 %v，页面 %q，面板 %q，选中项目 %q", open, page, sheet, resolveProjectPageID(st))
	}
}

func TestOpenProjectSettingsSidebarMenu(t *testing.T) {
	resetSettingsWindowForTest()
	t.Cleanup(resetSettingsWindowForTest)

	projA := Project{ID: "proj-a", Name: "ProjectA", Path: t.TempDir()}
	projB := Project{ID: "proj-b", Name: "ProjectB", Path: t.TempDir()}
	fake := NewFakeClient()
	fake.projects = []Project{projA, projB}

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	st := NewSettingsState(settingsTestDir(t), nil, state)
	setChatSettings(state, st)

	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "ProjectA") && hasText(tt, "ProjectB")
	})

	if err := tt.RightClick("ProjectB"); err != nil {
		t.Fatalf("右键项目 B 失败: %v", err)
	}
	tt.Frame()

	menu := tt.Menu()
	if !slices.Contains(menu, "项目设置…") {
		t.Fatalf("项目右键菜单缺少「项目设置…」，实际菜单: %v", menu)
	}
	copyIdx := slices.Index(menu, "复制路径")
	settingsIdx := slices.Index(menu, "项目设置…")
	bulkIdx := slices.Index(menu, "整理会话…")
	if copyIdx < 0 || bulkIdx < 0 || settingsIdx <= copyIdx || settingsIdx >= bulkIdx {
		t.Fatalf("「项目设置…」位置不符合预期，菜单: %v", menu)
	}

	if err := tt.ChooseMenuItem("项目设置…"); err != nil {
		t.Fatalf("选择「项目设置…」失败: %v", err)
	}
	tt.Frame()

	open := st.IsOpen()
	st.mu.Lock()
	page := st.currentPage
	st.mu.Unlock()
	if !open || page != "project" || resolveProjectPageID(st) != projB.ID {
		t.Fatalf("点击项目菜单后未选中项目 B：打开 %v，页面 %q，选中项目 %q", open, page, resolveProjectPageID(st))
	}
}
