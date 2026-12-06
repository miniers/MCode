package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestKanbanSearchKeystrokeRebuildsOnlyFilteredList(t *testing.T) {
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{
		Tasks: []KanbanTask{
			{ID: "t-alpha", ProjectID: "p1", Title: "Alpha 任务", Column: "todo", Status: "todo"},
			{ID: "t-beta", ProjectID: "p1", Title: "Beta 修复", Column: "todo", Status: "todo"},
			{ID: "t-gamma", ProjectID: "p1", Title: "Gamma 文档", Column: "in_progress", Status: "in_progress"},
		},
	})
	fake.SetAutomations([]Automation{
		testAutomation("auto-alpha", "p1"),
		testAutomation("auto-beta", "p1"),
	})

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(st *chatState) { s = st }), 1320, 860, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	defer func() {
		if s != nil {
			s.close()
		}
	}()

	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.projects) > 0
	})
	s.openWorkspace("tasks")
	waitFor(t, tt, func() bool {
		return hasText(tt, "Alpha 任务") && hasText(tt, "Beta 修复") && hasText(tt, "Gamma 文档")
	})

	ks := getKanbanState(s)
	kanbanMu.Lock()
	revBefore := ks.uiRevision
	kanbanMu.Unlock()

	if err := tt.Click("筛选任务"); err != nil {
		t.Fatal(err)
	}
	tt.Type("Alpha")
	tt.Frame()

	if !hasText(tt, "Alpha 任务") {
		t.Fatalf("搜索后匹配卡片应保留: %v", tt.Texts())
	}
	if hasText(tt, "Beta 修复") || hasText(tt, "Gamma 文档") {
		t.Fatalf("搜索后不匹配卡片应消失: %v", tt.Texts())
	}
	kanbanMu.Lock()
	revAfterType := ks.uiRevision
	kanbanMu.Unlock()
	if revAfterType != revBefore {
		t.Fatalf("搜索按键不应递增 ks.uiRevision: before=%d after=%d", revBefore, revAfterType)
	}

	for range len("Alpha") {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Frame()

	if !hasText(tt, "Alpha 任务") || !hasText(tt, "Beta 修复") || !hasText(tt, "Gamma 文档") {
		t.Fatalf("清空搜索后卡片应恢复: %v", tt.Texts())
	}
	kanbanMu.Lock()
	revAfterClear := ks.uiRevision
	kanbanMu.Unlock()
	if revAfterClear != revBefore {
		t.Fatalf("清空搜索按键不应递增 ks.uiRevision: before=%d after=%d", revBefore, revAfterClear)
	}

	s.openWorkspace("automations")
	waitFor(t, tt, func() bool {
		kanbanMu.Lock()
		dest := ks.destination
		kanbanMu.Unlock()
		return dest == "automations" && hasText(tt, "auto-alpha") && hasText(tt, "auto-beta")
	})

	kanbanMu.Lock()
	autoRevBefore := ks.uiRevision
	kanbanMu.Unlock()

	if err := tt.Click("筛选任务"); err != nil {
		t.Fatal(err)
	}
	tt.Type("alpha")
	tt.Frame()

	if !hasText(tt, "auto-alpha") || hasText(tt, "auto-beta") {
		t.Fatalf("自动化搜索筛选未生效: %v", tt.Texts())
	}
	kanbanMu.Lock()
	autoRevAfterType := ks.uiRevision
	kanbanMu.Unlock()
	if autoRevAfterType != autoRevBefore {
		t.Fatalf("自动化搜索按键不应递增 ks.uiRevision: before=%d after=%d", autoRevBefore, autoRevAfterType)
	}

	for range len("alpha") {
		tt.Key(0, ui.KeyBackspace)
	}
	tt.Frame()

	if !hasText(tt, "auto-alpha") || !hasText(tt, "auto-beta") {
		t.Fatalf("清空自动化搜索后列表应恢复: %v", tt.Texts())
	}
	kanbanMu.Lock()
	autoRevAfterClear := ks.uiRevision
	kanbanMu.Unlock()
	if autoRevAfterClear != autoRevBefore {
		t.Fatalf("清空自动化搜索按键不应递增 ks.uiRevision: before=%d after=%d", autoRevBefore, autoRevAfterClear)
	}
}
