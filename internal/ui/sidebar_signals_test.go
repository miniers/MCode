package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestSidebarProjectsNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)

	var frameBuilds, projRenders int
	prevFrameHook := sidebarBuildFrameHook
	sidebarBuildFrameHook = func() { frameBuilds++ }
	t.Cleanup(func() { sidebarBuildFrameHook = prevFrameHook })

	prevProjHook := sidebarProjectsRenderHook
	sidebarProjectsRenderHook = func() { projRenders++ }
	t.Cleanup(func() { sidebarProjectsRenderHook = prevProjHook })

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "示例项目", Path: t.TempDir()}},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "初始会话标题", UpdatedAt: time.Now()}},
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "示例项目") && hasText(tt, "初始会话标题")
	})
	// 等首次异步项目路径/图标检查发布完再采样基准计数。
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.projectPathsMissing != nil
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	buildsBefore := frameBuilds
	rendersBefore := projRenders
	if buildsBefore == 0 || rendersBefore == 0 {
		t.Fatalf("渲染侧栏后应至少构建一次项目区：builds=%d renders=%d", buildsBefore, rendersBefore)
	}

	for range 3 {
		state.invalidate()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}
	if frameBuilds != buildsBefore {
		t.Fatalf("无关 invalidate 不应重算 buildSidebarFrame：before=%d after=%d", buildsBefore, frameBuilds)
	}
	if projRenders != rendersBefore {
		t.Fatalf("无关 invalidate 不应重建项目区：before=%d after=%d", rendersBefore, projRenders)
	}

	state.openRenameModal("t1", "初始会话标题")
	tt.Frame()
	state.mu.Lock()
	state.renameThreadTitle = "重命名后标题"
	state.mu.Unlock()
	state.submitRename()

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("打开会话 重命名后标题")
		return ok && hasText(tt, "重命名后标题")
	})
	if hasText(tt, "初始会话标题") {
		t.Fatalf("改名后不应继续显示旧标题: %q", tt.Texts())
	}
	if frameBuilds <= buildsBefore {
		t.Fatalf("状态方法改名后应重算侧栏帧数据：before=%d after=%d", buildsBefore, frameBuilds)
	}
	if projRenders != rendersBefore {
		t.Fatalf("仅改会话标题不应重建项目分组元素：before=%d after=%d", rendersBefore, projRenders)
	}
}

func TestSidebarFrameIgnoresDraftTyping(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)

	var frameBuilds int
	prevFrameHook := sidebarBuildFrameHook
	sidebarBuildFrameHook = func() { frameBuilds++ }
	t.Cleanup(func() { sidebarBuildFrameHook = prevFrameHook })

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "示例项目", Path: t.TempDir()}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "当前会话", UpdatedAt: time.Now()},
				{ID: "t2", ProjectID: "p1", Title: "另一个会话", UpdatedAt: time.Now().Add(-time.Minute)},
			},
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "示例项目") && hasText(tt, "当前会话")
	})
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.projectPathsMissing != nil
	})
	state.selectThread("t1")
	waitFor(t, tt, func() bool {
		return state.selectionSignal().Peek() == "t1"
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	buildsBefore := frameBuilds
	if buildsBefore == 0 {
		t.Fatal("渲染侧栏后应至少构建一次侧栏帧数据")
	}

	for _, draft := range []string{"a", "ab", "abc", ""} {
		state.mu.Lock()
		state.draft = draft
		state.mu.Unlock()
		state.publishComposerInput()
		waitFor(t, tt, func() bool {
			return state.composerInputSignal().Peek().draft == draft
		})
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}
	if frameBuilds != buildsBefore {
		t.Fatalf("输入框打字不应重算侧栏 frameMemo：before=%d after=%d", buildsBefore, frameBuilds)
	}

	// 验证非当前选中会话的草稿状态变化仍会触发侧栏刷新并显示草稿图标。
	state.mu.Lock()
	state.drafts["t2"] = composerDraft{Text: "后台草稿"}
	state.mu.Unlock()
	state.publishComposerInput()
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("草稿")
		return ok
	})
	if frameBuilds <= buildsBefore {
		t.Fatalf("非选中会话草稿变化应重算侧栏 frameMemo：before=%d after=%d", buildsBefore, frameBuilds)
	}
}
