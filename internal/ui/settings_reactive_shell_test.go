package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSettingsReactiveCleanShell(t *testing.T) {
	resetRuntimeTheme(t)
	var navRenderCount int
	prevHook := settingsNavItemRenderHook
	settingsNavItemRenderHook = func(string) { navRenderCount++ }
	t.Cleanup(func() { settingsNavItemRenderHook = prevHook })

	fake := NewFakeClient()
	dataDir := settingsTestDir(t)
	tt := ui.NewTester(Root(fake, WithSettings(dataDir, nil)), 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "设置") })
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click '设置' failed: %v", err)
	}
	tt.Advance(20 * time.Millisecond)

	// 依次切到通用、会话、外观、关于页
	for _, page := range []string{"通用", "会话", "外观"} {
		waitFor(t, tt, func() bool { return hasText(tt, page) })
		if err := tt.Click(page); err != nil {
			t.Fatalf("click %q failed: %v", page, err)
		}
		tt.Advance(20 * time.Millisecond)
	}

	// 外观页内切换非主题选项（如界面密度）时，导航树节点不得重建
	waitFor(t, tt, func() bool { return hasText(tt, "紧凑") })
	countBefore := navRenderCount
	if err := tt.Click("紧凑"); err != nil {
		t.Fatalf("click '紧凑' failed: %v", err)
	}
	tt.Advance(20 * time.Millisecond)
	if navRenderCount != countBefore {
		t.Fatalf("页面内信号变化不应重建导航树节点：before=%d after=%d", countBefore, navRenderCount)
	}

	// 在外观页切换一次主题选项
	waitFor(t, tt, func() bool { return hasText(tt, "深色") })
	if err := tt.Click("深色"); err != nil {
		t.Fatalf("click '深色' failed: %v", err)
	}
	tt.Advance(20 * time.Millisecond)

	// 切到关于页并尝试展开一条更新日志
	if err := tt.Click("关于"); err != nil {
		t.Fatalf("click '关于' failed: %v", err)
	}
	tt.Advance(20 * time.Millisecond)

	// 在导航搜索框展开命中项
	if err := tt.Click("搜索设置"); err == nil {
		tt.Type("外观")
		tt.Advance(20 * time.Millisecond)
	}

	assertReactiveClean(t, tt,
		"/settings.go:",
		"/settings_tree.go:",
		"/settings_controls.go:",
		"/settings_extra.go:",
		"/settings_page_about.go:",
		"/settings_about_data.go:",
		"/settings_sheet_themes.go:",
		"/settings_sheet_themes_colors.go:",
		"/settings_page_appearance.go:",
		"/settings_backup.go:",
		"/settings_reset.go:",
		"/settings_window.go:",
		"/settings_visual.go:",
		"/settings_signals.go:",
		"/settings_status.go:",
		"/settings_index.go:",
		"/settings_hints.go:",
		"/settings_page_general.go:",
		"/settings_page_conversation.go:",
		"/settings_sheet_conversation.go:",
		"/settings_sheet_shortcuts.go:",
		"/settings_global_instructions_editor.go:",
	)
}
