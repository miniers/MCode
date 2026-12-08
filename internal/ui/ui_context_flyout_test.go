package mcodeui

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestUIContextFallsBackAfterFlyoutCloses(t *testing.T) {
	var mainCtx, flyoutCtx, otherCtx *ui.Context
	ui.NewTester(func() { mainCtx = ui.Current() }, 10, 10)
	ui.NewTester(func() { flyoutCtx = ui.Current() }, 10, 10)
	ui.NewTester(func() { otherCtx = ui.Current() }, 10, 10)
	if mainCtx == nil || flyoutCtx == nil || otherCtx == nil {
		t.Fatalf("测试上下文未就绪: main=%v flyout=%v other=%v", mainCtx, flyoutCtx, otherCtx)
	}

	k := appFlyoutPopoverKey{host: mainCtx, key: "test-bind-ui-context-flyout"}
	appFlyoutPopoverMu.Lock()
	appFlyoutPopovers[k] = &appFlyoutPopoverEntry{
		appFlyout: appFlyout{
			window: new(mygo.Window),
			host:   flyoutCtx,
		},
	}
	appFlyoutPopoverMu.Unlock()
	t.Cleanup(func() {
		appFlyoutPopoverMu.Lock()
		delete(appFlyoutPopovers, k)
		appFlyoutPopoverMu.Unlock()
	})

	// 主窗口已绑定时，浮窗上下文不得劫持 s.uiContext()。
	s := &chatState{}
	s.bindUIContext(mainCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("绑定主上下文后读取到 %v，期望 %v", got, mainCtx)
	}

	s.bindUIContext(flyoutCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("主上下文已绑定时浮层不得劫持：读取到 %v，期望 %v", got, mainCtx)
	}

	// 主窗口未绑定时，可回退到活跃浮窗，浮窗关闭后返回 nil。
	s2 := &chatState{}
	s2.bindUIContext(flyoutCtx)
	if got := s2.uiContext(); got != flyoutCtx {
		t.Fatalf("无主上下文时绑定浮层后读取到 %v，期望 %v", got, flyoutCtx)
	}

	appFlyoutPopoverMu.Lock()
	delete(appFlyoutPopovers, k)
	appFlyoutPopoverMu.Unlock()

	if got := s2.uiContext(); got != nil {
		t.Fatalf("无主上下文且浮层关闭后读取到 %v，期望 nil", got)
	}

	s.bindUIContext(otherCtx)
	if got := s.uiContext(); got != otherCtx {
		t.Fatalf("绑定普通上下文后读取到 %v，期望更新为 %v", got, otherCtx)
	}
}

func TestUIContextIgnoresCreatingFlyoutFrame1(t *testing.T) {
	var mainCtx, flyoutCtx *ui.Context
	ui.NewTester(func() { mainCtx = ui.Current() }, 10, 10)
	ui.NewTester(func() { flyoutCtx = ui.Current() }, 10, 10)
	if mainCtx == nil || flyoutCtx == nil {
		t.Fatalf("测试上下文未就绪: main=%v flyout=%v", mainCtx, flyoutCtx)
	}

	k := appFlyoutPopoverKey{host: mainCtx, key: "test-creating-flyout-frame1"}
	entry := &appFlyoutPopoverEntry{
		appFlyout: appFlyout{
			creating: true,
			window:   nil,
			host:     flyoutCtx,
		},
	}
	appFlyoutPopoverMu.Lock()
	appFlyoutPopovers[k] = entry
	appFlyoutPopoverMu.Unlock()
	t.Cleanup(func() {
		appFlyoutPopoverMu.Lock()
		delete(appFlyoutPopovers, k)
		appFlyoutPopoverMu.Unlock()
	})

	if !isAppFlyoutServices(flyoutCtx) {
		t.Fatal("首帧创建中（creating=true, window=nil）的浮窗上下文应识别为 flyout")
	}

	s := &chatState{}
	s.bindUIContext(mainCtx)
	s.bindUIContext(flyoutCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("首帧创建中的浮窗不得覆写主上下文: got=%v want=%v", got, mainCtx)
	}

	appFlyoutPopoverMu.Lock()
	entry.creating = false
	entry.host = nil
	appFlyoutPopoverMu.Unlock()

	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("浮窗创建取消或关闭后主上下文丢失: got=%v want=%v", got, mainCtx)
	}
}

func TestUIContextIgnoresGitPRWindow(t *testing.T) {
	stubGitPRWindowHooks(t)
	s := newGitPRDialogTestState(t, &gitPRDialogFake{FakeClient: NewFakeClient()})
	ps := getGitPaneState(s)

	var mainCtx, prCtx *ui.Context
	main := ui.NewTester(func() {
		mainCtx = ui.Current()
		bindGitPaneUIContext(s, mainCtx)
	}, 200, 200)
	main.Frame()

	win := &mygo.Window{}
	gitPRWindowMu.Lock()
	gitPRWindow, gitPRWindowOwner = win, s
	gitPRWindowMu.Unlock()

	pr := ui.NewTester(func() {
		prCtx = ui.Current()
		setGitPRWindowContext(win, prCtx)
		renderGitPRWindow(s)
	}, 900, 700)
	pr.Frame()

	if s.uiContext() != mainCtx {
		t.Fatalf("PR 窗口覆写了主窗口上下文: got=%v want=%v", s.uiContext(), mainCtx)
	}
	ps.mu.Lock()
	psCtx := ps.uiContext
	ps.mu.Unlock()
	if psCtx != mainCtx {
		t.Fatalf("PR 窗口覆写了 Git 面板上下文: got=%v want=%v", psCtx, mainCtx)
	}

	invalidateGitPRWindow(s)
	if s.uiContext() != mainCtx {
		t.Fatalf("invalidateGitPRWindow 覆写了主窗口上下文: got=%v want=%v", s.uiContext(), mainCtx)
	}

	handleGitPRWindowClosed(win, s)
	if s.uiContext() != mainCtx {
		t.Fatalf("关闭 PR 窗口后主窗口上下文丢失: got=%v want=%v", s.uiContext(), mainCtx)
	}

	s.mu.Lock()
	s.selectedThreadID = "t-after-pr-close"
	s.mu.Unlock()
	s.publishSelection()
	main.Frame()
	if got := s.selectionSignal().Peek(); got != "t-after-pr-close" {
		t.Fatalf("关闭 PR 窗口后主窗口信号未投递: got=%q want=%q", got, "t-after-pr-close")
	}

	// PR 窗口首帧渲染时 gitPRWindow 尚未赋值，只绑定了 gitPRWindowContext。
	gitPRWindowMu.Lock()
	gitPRWindow = nil
	gitPRWindowContext = prCtx
	gitPRWindowMu.Unlock()
	t.Cleanup(func() {
		gitPRWindowMu.Lock()
		gitPRWindowContext = nil
		gitPRWindowMu.Unlock()
	})
	if !isGitPRWindowContext(prCtx) {
		t.Fatal("PR 窗口首帧创建中（gitPRWindow=nil）仍应识别为 PR 上下文")
	}
	s.bindUIContext(prCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("PR 窗口首帧覆写了主上下文: got=%v want=%v", got, mainCtx)
	}
}

func TestUIContextIgnoresNativeSettingsWindowAndPreservesCompletionAndSelection(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	t.Cleanup(resetSettingsWindowForTest)

	fake := NewFakeClient()
	fake.SetCommands([]SlashCommand{{Name: "plan", Detail: "计划"}})
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.threads = []Thread{{ID: "t1"}, {ID: "t2"}}
	s.selectedThreadID = "t1"
	s.commandsCache["t1"] = []SlashCommand{{Name: "plan", Detail: "计划"}}
	s.mu.Unlock()

	st := NewSettingsState(settingsTestDir(t), nil, s)
	setChatSettings(s, st)
	t.Cleanup(func() { setChatSettings(s, nil) })

	var mainCtx *ui.Context
	mainTT := ui.NewTester(func() {
		mainCtx = ui.Current()
		s.bindUIContext(mainCtx)
		st.bindUI(mainCtx)
		_ = s.composerCompletionSignal().Get()
		_ = s.selectionSignal().Get()
	}, 400, 300)
	t.Cleanup(mainTT.Close)
	mainTT.Frame()
	if mainCtx == nil {
		t.Fatal("主窗口上下文未就绪")
	}

	st.Open()
	entry := &settingsWindowEntry{
		win:      new(mygo.Window),
		owner:    s,
		state:    st,
		visitors: map[*chatState]bool{s: true},
	}
	settingsWindowMu.Lock()
	settingsWindow = entry
	settingsWindowMu.Unlock()

	var settingsCtx *ui.Context
	settingsTT := ui.NewTester(func() {
		settingsCtx = ui.Current()
		markAuxiliaryUIContext(settingsCtx)
		settingsWindowMu.Lock()
		entry.ctx = settingsCtx
		settingsWindowMu.Unlock()
		st.bindUI(settingsCtx)
		renderSettingsWindow(st)
	}, 900, 680)
	t.Cleanup(settingsTT.Close)
	settingsTT.Frame()

	if !isSettingsWindowContext(settingsCtx) {
		t.Fatal("独立原生设置窗口上下文未被识别")
	}
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("打开独立原生设置窗口覆写了主窗口上下文: got=%v want=%v", got, mainCtx)
	}

	// 模拟独立设置窗口关闭：清空全局入口并按 settings_window.go 逻辑恢复 st.bindUI。
	settingsWindowMu.Lock()
	if settingsWindow == entry {
		settingsWindow = nil
	}
	entry.ctx = nil
	settingsWindowMu.Unlock()
	st.Close()
	st.bindUI(entry.owner.uiContext())

	st.uiContextMu.Lock()
	stCtx := st.uiContext
	st.uiContextMu.Unlock()
	if stCtx != mainCtx {
		t.Fatalf("设置窗口关闭后 st.uiContext 未恢复到主窗口上下文: got=%v want=%v", stCtx, mainCtx)
	}

	// 关闭设置窗口后，主窗口触发补全与侧栏切会话应能投递并生效。
	compBefore := s.composerCompletionSignal().Peek()
	s.mu.Lock()
	s.draft = "/pl"
	s.completionCaret = len("/pl")
	s.mu.Unlock()
	s.updateCompletion("t1")
	s.publishComposerCompletion()
	s.selectThread("t2")
	mainTT.Frame()

	if got := s.composerCompletionSignal().Peek(); got <= compBefore {
		t.Fatalf("关闭设置窗口后主窗口补全信号未更新: got=%d before=%d", got, compBefore)
	}
	if got := s.selectionSignal().Peek(); got != "t2" {
		t.Fatalf("关闭设置窗口后主窗口切会话未投递: got=%q want=%q", got, "t2")
	}
}

func TestUIContextIgnoresClosingFlyoutAfterTableRemoval(t *testing.T) {
	var mainCtx, flyoutCtx *ui.Context
	mainTT := ui.NewTester(func() { mainCtx = ui.Current() }, 10, 10)
	t.Cleanup(mainTT.Close)
	flyTT := ui.NewTester(func() { flyoutCtx = ui.Current() }, 10, 10)
	t.Cleanup(flyTT.Close)

	s := &chatState{}
	s.bindUIContext(mainCtx)
	st := &SettingsState{}
	st.bindUI(mainCtx)

	markFlyoutUIContext(flyoutCtx)
	s.bindUIContext(flyoutCtx)
	if got := s.uiContext(); got != mainCtx {
		t.Fatalf("已从表移除的浮窗上下文覆写了 chatState.uiCtx: got=%v want=%v", got, mainCtx)
	}

	st.bindUI(flyoutCtx)
	st.uiContextMu.Lock()
	gotStCtx := st.uiContext
	st.uiContextMu.Unlock()
	if gotStCtx != mainCtx {
		t.Fatalf("已从表移除的浮窗上下文覆写了 SettingsState.uiContext: got=%v want=%v", gotStCtx, mainCtx)
	}
}

func TestApplyAppThemeDoesNotOverwriteThemeHostWithTransientContext(t *testing.T) {
	prevHost := themeHost.Load()
	t.Cleanup(func() { themeHost.Store(prevHost) })
	themeHost.Store(nil)

	var mainCtx, auxCtx, flyCtx *ui.Context
	mainTT := ui.NewTester(func() {
		mainCtx = ui.Current()
		applyAppTheme()
	}, 20, 20)
	t.Cleanup(mainTT.Close)
	if themeHost.Load() != mainCtx || mainCtx == nil {
		t.Fatalf("主窗口未写入 themeHost: got=%v want=%v", themeHost.Load(), mainCtx)
	}

	auxTT := ui.NewTester(func() {
		auxCtx = ui.Current()
		markAuxiliaryUIContext(auxCtx)
		applyAppTheme()
	}, 20, 20)
	t.Cleanup(auxTT.Close)
	if themeHost.Load() != mainCtx {
		t.Fatalf("辅助窗口上下文覆写了 themeHost: got=%v want=%v", themeHost.Load(), mainCtx)
	}

	flyTT := ui.NewTester(func() {
		flyCtx = ui.Current()
		markFlyoutUIContext(flyCtx)
		applyAppTheme()
	}, 20, 20)
	t.Cleanup(flyTT.Close)
	if themeHost.Load() != mainCtx {
		t.Fatalf("浮窗上下文覆写了 themeHost: got=%v want=%v", themeHost.Load(), mainCtx)
	}
}
