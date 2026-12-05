package mcodeui

import (
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestChatHeaderNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)

	var renderCount int
	prev := chatHeaderActionsRenderHook
	chatHeaderActionsRenderHook = func() { renderCount++ }
	t.Cleanup(func() { chatHeaderActionsRenderHook = prev })

	fake := newGitFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{
		ID:        "t2",
		ProjectID: "p1",
		Title:     "第二个会话",
	})
	s := newChatState(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	setChatSettings(s, NewSettingsState(settingsTestDir(t), nil, s))

	s.mu.Lock()
	s.projects = []Project{{ID: "p1", Name: "mcode-test", Path: "/repo"}}
	s.threads = []Thread{
		{ID: "t1", ProjectID: "p1", Title: "初始对话标题"},
		{ID: "t2", ProjectID: "p1", Title: "第二个会话"},
	}
	s.threadsByProj = map[string][]Thread{"p1": append([]Thread(nil), s.threads...)}
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	s.publishCatalog()
	s.publishSelection()

	tt := ui.NewTester(func() {
		renderChatHeader(s, "t1", ThreadUsage{}, 0)
	}, 1200, 120)
	waitFor(t, tt, func() bool {
		return hasText(tt, "初始对话标题") && hasText(tt, "feature/login")
	})
	tt.Advance(DurSheet + 50*time.Millisecond)
	tt.Frame()

	countBefore := renderCount
	if countBefore == 0 {
		t.Fatal("渲染对话头后应至少构建一次操作区")
	}

	for range 3 {
		s.invalidate()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}
	if renderCount != countBefore {
		t.Fatalf("无关 invalidate 不应重建操作区：before=%d after=%d", countBefore, renderCount)
	}

	// 状态方法改会话标题：对话头更新，且操作区不重建。
	s.setThreadTitle("t1", "更新后的标题")
	waitFor(t, tt, func() bool { return hasText(tt, "更新后的标题") })
	if renderCount != countBefore {
		t.Fatalf("仅改标题不应重建操作区：before=%d after=%d", countBefore, renderCount)
	}

	// 状态方法切换会话：对话头更新到新会话标题。
	s.selectThread("t2")
	waitFor(t, tt, func() bool { return hasText(tt, "第二个会话") })

	isTarget := func(loc string) bool {
		file, _, _ := strings.Cut(loc, ":")
		switch path.Base(filepath.ToSlash(file)) {
		case "automation_shell.go", "chat_header.go", "command_activity_view.go",
			"content_width.go", "image_preview.go", "kanban_modal.go",
			"memory_panel_views.go", "preview.go", "preview_annotate.go",
			"preview_console.go", "preview_find.go", "swarm_bee_floats.go",
			"table_popup.go", "terminal.go", "timeline_answered_question.go",
			"timeline_rows_tool.go", "timeline_rows_turn_work.go", "timeline_skeleton.go",
			"model_picker_anim.go", "rolling_number.go":
			return true
		}
		return false
	}
	for _, loc := range tt.Untracked() {
		if isTarget(loc) {
			t.Errorf("Untracked=%s", loc)
		}
	}
	for _, loc := range tt.StaticEffects() {
		if isTarget(loc) {
			t.Errorf("StaticEffects=%s", loc)
		}
	}
}

func TestChatHeaderSignalsZeroValueSafe(t *testing.T) {
	s := &chatState{}
	hs := getChatHeaderState(s)
	ts := getChatToolbarState(s)
	if hs.gitSignal() == nil || hs.gitSyncSignal() == nil || hs.branchConfirmSignal() == nil ||
		hs.editSignal() == nil || hs.menuSignal() == nil || hs.scriptsSignal() == nil ||
		hs.parentSignal() == nil || hs.memoryBadgeSignal() == nil || hs.terminalSignal() == nil ||
		hs.inspectorSignal() == nil || hs.stewardSignal() == nil || hs.settingsSignal() == nil ||
		hs.sidebarSlideSignal(0) == nil || ts.menuSignal() == nil {
		t.Fatal("零值 chatState 懒初始化头部信号失败")
	}
	// 无窗口上下文时发布不得 panic，也不会投递到 nil 上下文。
	publishHeaderGit(s)
	publishHeaderEdit(s)
	publishHeaderMenus(s)
	publishChatToolbarMenus(s)
}
