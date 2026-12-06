package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestSidebarReactiveClean(t *testing.T) {
	useTestLocale(t, "zh-Hans")
	testenv.TempHome(t)
	setAppReduceMotion(t, true)

	var projRenders int
	prevProjHook := sidebarProjectsRenderHook
	sidebarProjectsRenderHook = func() { projRenders++ }
	t.Cleanup(func() { sidebarProjectsRenderHook = prevProjHook })

	base := time.Now().UTC().Truncate(time.Second)
	th1 := Thread{ID: "t1", ProjectID: "p1", Title: "主对话", UpdatedAt: base}
	th2 := Thread{ID: "t2", ProjectID: "p1", Title: "次要对话", UpdatedAt: base.Add(-time.Minute)}

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-reactive", Path: t.TempDir()}},
		map[string][]Thread{"p1": {th1, th2}},
	)

	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "mcode-reactive") && hasText(tt, "主对话") && hasText(tt, "次要对话")
	})
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.projectPathsMissing != nil
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	// 1. 触发会话流式状态变化，断言项目区不重建。
	rendersBefore := projRenders
	running := th1
	running.IsRunning = true
	state.onWatchUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   running,
		Messages: []Message{{ID: "a1", Role: "assistant", Text: "正在流式输出...", TurnIndex: 1, IsFinal: false}},
	})
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if projRenders != rendersBefore {
		t.Fatalf("会话流式状态变化不应重建项目区：before=%d after=%d", rendersBefore, projRenders)
	}

	// 2. 收起并展开项目。
	if err := tt.Click("收起项目 mcode-reactive"); err != nil {
		t.Fatalf("点击收起项目失败: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if err := tt.Click("展开项目 mcode-reactive"); err != nil {
		t.Fatalf("点击展开项目失败: %v", err)
	}
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	// 3. 在搜索框输入并验证过滤结果。
	if err := tt.Click("搜索对话..."); err != nil {
		t.Fatalf("点击搜索框失败: %v", err)
	}
	tt.Type("主对话")
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	waitFor(t, tt, func() bool {
		return hasText(tt, "主对话") && !hasText(tt, "次要对话")
	})

	assertReactiveClean(t, tt, "/sidebar.go:", "sidebar_steward.go", "sidebar_bees.go", "sidebar_bulk.go")
}
