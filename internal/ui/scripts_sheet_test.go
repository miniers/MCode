package mcodeui

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

type scriptsSheetRecordingClient struct {
	*FakeClient
	recMu    sync.Mutex
	getCalls []string
	setCalls []string
}

func newScriptsSheetRecordingClient() *scriptsSheetRecordingClient {
	return &scriptsSheetRecordingClient{FakeClient: NewFakeClient()}
}

func (c *scriptsSheetRecordingClient) ProjectScripts(ctx context.Context, threadID string) ([]ProjectScript, error) {
	c.recMu.Lock()
	c.getCalls = append(c.getCalls, threadID)
	c.recMu.Unlock()
	return c.FakeClient.ProjectScripts(ctx, threadID)
}

func (c *scriptsSheetRecordingClient) SetProjectScripts(ctx context.Context, threadID string, scripts []ProjectScript) error {
	c.recMu.Lock()
	c.setCalls = append(c.setCalls, threadID)
	c.recMu.Unlock()
	return c.FakeClient.SetProjectScripts(ctx, threadID, scripts)
}

func (c *scriptsSheetRecordingClient) projectScriptGetCalls() []string {
	c.recMu.Lock()
	defer c.recMu.Unlock()
	return slices.Clone(c.getCalls)
}

func (c *scriptsSheetRecordingClient) projectScriptSetCalls() []string {
	c.recMu.Lock()
	defer c.recMu.Unlock()
	return slices.Clone(c.setCalls)
}

func TestScriptsSheetOpenForProjectNoThreads(t *testing.T) {
	testenv.TempHome(t)
	client := newScriptsSheetRecordingClient()
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	now := time.Now()
	s.mu.Lock()
	s.threadsByProj = map[string][]Thread{
		"p2": {{ID: "t2", ProjectID: "p2", UpdatedAt: now}},
	}
	s.threads = []Thread{{ID: "t2", ProjectID: "p2", UpdatedAt: now}}
	s.mu.Unlock()

	if openScriptsSheetForProject(nil, "p1") {
		t.Fatal("nil chatState 不应打开弹窗")
	}
	if openScriptsSheetForProject(s, "") {
		t.Fatal("空 projectID 不应打开弹窗")
	}
	if openScriptsSheetForProject(s, "p1") {
		t.Fatal("没有会话的项目不应打开弹窗")
	}

	st := getScriptsSheetState(s)
	st.mu.Lock()
	open, inSettings, threadID := st.open, st.inSettings, st.threadID
	st.mu.Unlock()
	if open || inSettings || threadID != "" {
		t.Fatalf("状态异常: open=%v inSettings=%v threadID=%q", open, inSettings, threadID)
	}
	if calls := client.projectScriptGetCalls(); len(calls) != 0 {
		t.Fatalf("没有会话时不应请求加载脚本: %v", calls)
	}
}

func TestScriptsSheetOpenForProjectUsesLatestThreadAndRendersInSettings(t *testing.T) {
	testenv.TempHome(t)
	client := newScriptsSheetRecordingClient()
	if err := client.FakeClient.SetProjectScripts(context.Background(), "t-new", []ProjectScript{
		{ID: "s1", Name: "lint", Command: "npm run lint"},
	}); err != nil {
		t.Fatal(err)
	}
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	now := time.Now()
	s.mu.Lock()
	s.selectedThreadID = "t-other"
	s.threadsByProj = map[string][]Thread{
		"p1": {
			{ID: "t-old", ProjectID: "p1", UpdatedAt: now.Add(-2 * time.Hour)},
			{ID: "t-new", ProjectID: "p1", UpdatedAt: now.Add(-10 * time.Minute)},
		},
	}
	s.threads = []Thread{
		{ID: "t-other", ProjectID: "p2", UpdatedAt: now},
	}
	s.mu.Unlock()

	if !openScriptsSheetForProject(s, "p1") {
		t.Fatal("有会话的项目应打开脚本弹窗")
	}

	st := getScriptsSheetState(s)
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading && len(st.rows) == 1
	})

	st.mu.Lock()
	open, inSettings, threadID := st.open, st.inSettings, st.threadID
	st.mu.Unlock()
	if !open || !inSettings || threadID != "t-new" {
		t.Fatalf("打开状态异常: open=%v inSettings=%v threadID=%q", open, inSettings, threadID)
	}
	if calls := client.projectScriptGetCalls(); !slices.Equal(calls, []string{"t-new"}) {
		t.Fatalf("应按最新会话加载脚本: got=%v want=[t-new]", calls)
	}

	mainTT := ui.NewTester(func() { renderScriptsSheet(s) }, 1000, 800)
	mainTT.Frame()
	if hasText(mainTT, "项目脚本") {
		t.Fatal("inSettings 为真时主窗口不应渲染脚本弹窗")
	}

	st.mu.Lock()
	open, inSettings = st.open, st.inSettings
	st.mu.Unlock()
	if !open || !inSettings {
		t.Fatalf("主窗口选中别的会话时不应关闭设置弹窗: open=%v inSettings=%v", open, inSettings)
	}

	settingsTT := ui.NewTester(func() { renderSettingsScriptsSheet(s) }, 1000, 800)
	settingsTT.Frame()
	if !hasText(settingsTT, "项目脚本") {
		t.Fatal("设置窗口应渲染脚本弹窗")
	}

	// 再次刷新主窗口，设置窗口中的弹窗仍保持打开。
	mainTT.Frame()
	settingsTT.Frame()
	st.mu.Lock()
	open, inSettings = st.open, st.inSettings
	st.mu.Unlock()
	if !open || !inSettings || !hasText(settingsTT, "项目脚本") {
		t.Fatalf("主窗口刷新后设置弹窗不应关闭: open=%v inSettings=%v", open, inSettings)
	}

	// 验证仅 s.threads 有数据时也能按 ProjectID 挑最近更新的会话。
	forceCloseScriptsSheet(s)
	s.mu.Lock()
	s.threadsByProj = nil
	s.threads = []Thread{
		{ID: "t-flat-old", ProjectID: "p3", UpdatedAt: now.Add(-time.Hour)},
		{ID: "t-flat-new", ProjectID: "p3", UpdatedAt: now.Add(-time.Minute)},
		{ID: "t-other", ProjectID: "p2", UpdatedAt: now},
	}
	s.mu.Unlock()

	if !openScriptsSheetForProject(s, "p3") {
		t.Fatal("应从 s.threads 找到项目会话")
	}
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading
	})
	st.mu.Lock()
	threadID = st.threadID
	st.mu.Unlock()
	if threadID != "t-flat-new" {
		t.Fatalf("从 s.threads 选错会话: got=%q want=t-flat-new", threadID)
	}
}

func TestScriptsSheetInSettingsResetsOnCloseSaveAndDiscard(t *testing.T) {
	setup := func(t *testing.T) (*chatState, *scriptsSheetRecordingClient, *scriptsSheetState, *ui.Tester) {
		t.Helper()
		testenv.TempHome(t)
		client := newScriptsSheetRecordingClient()
		if err := client.FakeClient.SetProjectScripts(context.Background(), "t-proj", []ProjectScript{
			{ID: "s1", Name: "lint", Command: "npm run lint"},
		}); err != nil {
			t.Fatal(err)
		}
		s := newChatState(client)
		t.Cleanup(s.close)
		t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

		s.mu.Lock()
		s.selectedThreadID = "t-other"
		s.threadsByProj = map[string][]Thread{
			"p1": {{ID: "t-proj", ProjectID: "p1", UpdatedAt: time.Now()}},
		}
		s.mu.Unlock()

		if !openScriptsSheetForProject(s, "p1") {
			t.Fatal("应打开项目脚本弹窗")
		}
		st := getScriptsSheetState(s)
		gitPaneWait(t, func() bool {
			st.mu.Lock()
			defer st.mu.Unlock()
			return !st.loading && len(st.rows) == 1
		})
		tt := ui.NewTester(func() {
			s.bindUIContext(ui.Current())
			renderSettingsScriptsSheet(s)
		}, 1000, 800)
		tt.Frame()
		return s, client, st, tt
	}

	t.Run("close_clean", func(t *testing.T) {
		_, _, st, tt := setup(t)
		if err := tt.Click("取消脚本编辑"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		st.mu.Lock()
		open, inSettings := st.open, st.inSettings
		st.mu.Unlock()
		if open || inSettings {
			t.Fatalf("关闭后未复位状态: open=%v inSettings=%v", open, inSettings)
		}
	})

	t.Run("discard_dirty", func(t *testing.T) {
		_, _, st, tt := setup(t)
		st.mu.Lock()
		st.rows[0].command = "npm test"
		st.mu.Unlock()
		tt.Frame()

		if err := tt.Click("取消脚本编辑"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if !hasText(tt, "放弃未保存修改？") {
			t.Fatal("未弹出放弃确认框")
		}
		if err := tt.Click("放弃修改"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		st.mu.Lock()
		open, inSettings := st.open, st.inSettings
		st.mu.Unlock()
		if open || inSettings {
			t.Fatalf("放弃后未复位状态: open=%v inSettings=%v", open, inSettings)
		}
	})

	t.Run("save_success", func(t *testing.T) {
		_, client, st, tt := setup(t)
		st.mu.Lock()
		st.rows[0].command = "npm run build"
		st.mu.Unlock()
		tt.Frame()

		if err := tt.Click("保存脚本"); err != nil {
			t.Fatal(err)
		}
		gitPaneWait(t, func() bool {
			st.mu.Lock()
			defer st.mu.Unlock()
			return !st.saving && !st.open
		})
		tt.Frame()

		st.mu.Lock()
		open, inSettings := st.open, st.inSettings
		st.mu.Unlock()
		if open || inSettings {
			t.Fatalf("保存成功后未复位状态: open=%v inSettings=%v", open, inSettings)
		}
		if calls := client.projectScriptSetCalls(); !slices.Equal(calls, []string{"t-proj"}) {
			t.Fatalf("保存目标会话异常: got=%v want=[t-proj]", calls)
		}
		scripts, err := client.FakeClient.ProjectScripts(context.Background(), "t-proj")
		if err != nil {
			t.Fatal(err)
		}
		if len(scripts) != 1 || scripts[0].Command != "npm run build" {
			t.Fatalf("保存内容异常: %+v", scripts)
		}
	})
}

func TestScriptsSheetOpenThreadFlowUnchanged(t *testing.T) {
	testenv.TempHome(t)
	client := newScriptsSheetRecordingClient()
	if err := client.FakeClient.SetProjectScripts(context.Background(), "t1", []ProjectScript{
		{ID: "s1", Name: "test", Command: "go test ./..."},
	}); err != nil {
		t.Fatal(err)
	}
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", UpdatedAt: time.Now()}}
	s.mu.Unlock()

	openScriptsSheet(s, "t1")
	st := getScriptsSheetState(s)
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading && len(st.rows) == 1
	})

	st.mu.Lock()
	open, inSettings, threadID := st.open, st.inSettings, st.threadID
	st.mu.Unlock()
	if !open || inSettings || threadID != "t1" {
		t.Fatalf("原打开路径状态异常: open=%v inSettings=%v threadID=%q", open, inSettings, threadID)
	}

	settingsTT := ui.NewTester(func() { renderSettingsScriptsSheet(s) }, 1000, 800)
	settingsTT.Frame()
	if hasText(settingsTT, "项目脚本") {
		t.Fatal("非设置打开路径不应在设置窗口渲染")
	}

	mainTT := ui.NewTester(func() { renderScriptsSheet(s) }, 1000, 800)
	mainTT.Frame()
	if !hasText(mainTT, "项目脚本") {
		t.Fatal("主窗口应正常渲染脚本弹窗")
	}

	s.selectThreadState("t2", true, nil)
	mainTT.Frame()

	st.mu.Lock()
	open, inSettings = st.open, st.inSettings
	st.mu.Unlock()
	if open || inSettings {
		t.Fatalf("主窗口切换会话后应关闭弹窗: open=%v inSettings=%v", open, inSettings)
	}
}

func TestScriptsSheetAccordionAndReorder(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)
	client := newScriptsSheetRecordingClient()
	if err := client.FakeClient.SetProjectScripts(context.Background(), "t-proj", []ProjectScript{
		{ID: "s1", Name: "lint", Command: "go vet ./...", RunOnWorktreeCreate: true},
		{ID: "s2", Name: "test", Command: "go test ./..."},
	}); err != nil {
		t.Fatal(err)
	}
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	s.mu.Lock()
	s.threadsByProj = map[string][]Thread{
		"p1": {{ID: "t-proj", ProjectID: "p1", UpdatedAt: time.Now()}},
	}
	s.mu.Unlock()

	if !openScriptsSheetForProject(s, "p1") {
		t.Fatal("应打开项目脚本弹窗")
	}
	st := getScriptsSheetState(s)
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading && len(st.rows) == 2
	})

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderSettingsScriptsSheet(s)
	}, 1000, 800)
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()

	if !hasText(tt, "lint") || !hasText(tt, "go vet ./...") || !hasText(tt, "test") || !hasText(tt, "go test ./...") {
		t.Fatalf("收起态应显示脚本名称和命令: %v", tt.Texts())
	}
	if hasText(tt, "新建 worktree 时运行") {
		t.Fatalf("默认应为收起态，不应展开编辑区: %v", tt.Texts())
	}

	// 点击第一行展开编辑。
	if err := tt.Click("lint"); err != nil {
		t.Fatalf("点击第一行失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "新建 worktree 时运行") || !hasText(tt, "脚本名称") {
		t.Fatalf("点击后应展开第一行编辑区: %v", tt.Texts())
	}
	tt.Advance(DurBase + 100*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("展开动画结束后不应继续请求下一帧")
	}

	// 点击第二行，同一时间只展开一行（等待旧行收起过渡完成）。
	if err := tt.Click("test"); err != nil {
		t.Fatalf("点击第二行失败: %v", err)
	}
	st.mu.Lock()
	gotExpanded := st.expandedLocalID
	wantExpanded := st.rows[1].localID
	st.mu.Unlock()
	if gotExpanded != wantExpanded {
		t.Fatalf("手风琴状态应切到第二行 %q，实际 %q", wantExpanded, gotExpanded)
	}
	tt.Advance(DurBase + 100*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("切换展开行动画结束后不应继续请求下一帧")
	}
	if got := countExactText(tt.Texts(), "新建 worktree 时运行"); got != 1 {
		t.Fatalf("手风琴同一时间应只展开一行，实际开关数量=%d", got)
	}

	// 拖动第一行把手上第二行，验证顺序改变。
	from, ok := tt.Find("拖动排序 lint")
	if !ok {
		t.Fatalf("找不到第一行拖动把手: %v", tt.Texts())
	}
	to, ok := tt.Find("拖动排序 test")
	if !ok {
		t.Fatalf("找不到第二行拖动把手: %v", tt.Texts())
	}
	fx, fy := from.X+from.W/2, from.Y+from.H/2
	tx, ty := to.X+to.W/2, to.Y+to.H/2
	tt.PressButton(ui.Point{X: fx, Y: fy}, 0, 1)
	for step := 1; step <= 4; step++ {
		frac := float32(step) / 4
		tt.MoveTo(ui.Point{X: fx + (tx-fx)*frac, Y: fy + (ty-fy)*frac})
	}
	tt.ReleaseButton(ui.Point{X: tx, Y: ty}, 0)
	tt.Frame()

	st.mu.Lock()
	var order []string
	for _, r := range st.rows {
		order = append(order, r.name)
	}
	st.mu.Unlock()
	if !slices.Equal(order, []string{"test", "lint"}) {
		t.Fatalf("拖动后顺序应变为 [test lint]，实际 %v", order)
	}

	// 点击添加脚本，应新增一行、自动展开并聚焦名称输入框。
	if err := tt.Click("添加脚本"); err != nil {
		t.Fatalf("点击添加脚本失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "新建脚本") {
		t.Fatalf("添加后应显示新建脚本行: %v", tt.Texts())
	}
	if !tt.Focused("scripts-sheet-name-input") {
		t.Fatal("添加脚本后应自动聚焦名称输入框")
	}
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("添加展开动画结束后不应继续请求下一帧")
	}

	if err := tt.Click("脚本命令"); err != nil {
		t.Fatalf("点击脚本命令输入框失败: %v", err)
	}
	tt.Type("echo ok")
	tt.Frame()

	// 环境变量格式错误时提示且不能保存，补全后随脚本一起保存。
	if err := tt.Click("脚本环境变量"); err != nil {
		t.Fatalf("点击环境变量输入框失败: %v", err)
	}
	tt.Type("TOKEN")
	tt.Frame()
	if !hasText(tt, "环境变量格式应为 KEY=VALUE") {
		t.Fatalf("环境变量格式错误时应提示: %v", tt.Texts())
	}
	_ = tt.Click("保存脚本")
	tt.Frame()
	if calls := client.projectScriptSetCalls(); len(calls) != 0 {
		t.Fatalf("环境变量格式错误时不应保存: %v", calls)
	}
	if err := tt.Click("脚本环境变量"); err != nil {
		t.Fatalf("点击环境变量输入框失败: %v", err)
	}
	st.mu.Lock()
	st.rows[2].env = "TOKEN=abc"
	st.mu.Unlock()
	invalidateScriptsSheet(s, true)
	tt.Frame()

	if err := tt.Click("保存脚本"); err != nil {
		t.Fatalf("点击保存脚本失败: %v", err)
	}
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.saving && !st.open
	})

	saved, err := client.FakeClient.ProjectScripts(context.Background(), "t-proj")
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) != 3 || saved[0].Name != "test" || saved[1].Name != "lint" || saved[2].Name != "新建脚本" || saved[2].Command != "echo ok" || saved[2].Env != "TOKEN=abc" {
		t.Fatalf("拖动并添加后保存的脚本顺序或内容异常: %+v", saved)
	}
}

func TestScriptsSheetDesignFidelity(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)
	client := newScriptsSheetRecordingClient()
	if err := client.FakeClient.SetProjectScripts(context.Background(), "t-proj", []ProjectScript{
		{ID: "s1", Name: "lint", Command: "go vet ./..."},
	}); err != nil {
		t.Fatal(err)
	}
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	s.mu.Lock()
	s.projects = []Project{{ID: "p1", Name: "MCode", Path: "/repo/mcode"}}
	s.threadsByProj = map[string][]Thread{
		"p1": {{ID: "t-proj", ProjectID: "p1", UpdatedAt: time.Now()}},
	}
	s.mu.Unlock()

	if !openScriptsSheetForProject(s, "p1") {
		t.Fatal("应打开项目脚本弹窗")
	}
	st := getScriptsSheetState(s)
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading && len(st.rows) == 1
	})

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderSettingsScriptsSheet(s)
	}, 1000, 800)
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()

	if !hasText(tt, "MCode") {
		t.Fatalf("弹窗头部应显示项目名徽标 MCode: %v", tt.Texts())
	}

	// 展开第一行，验证标签与动画收尾。
	if err := tt.Click("lint"); err != nil {
		t.Fatalf("点击脚本行失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "脚本名称") || !hasText(tt, "执行命令") {
		t.Fatalf("展开后应显示「脚本名称」和「执行命令」标签: %v", tt.Texts())
	}
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("展开动画结束后不应继续请求下一帧")
	}

	// 添加新脚本后自动聚焦名称输入框，先填命令验证底栏显示「有未保存修改」。
	if err := tt.Click("添加脚本"); err != nil {
		t.Fatalf("点击添加脚本失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("脚本命令"); err != nil {
		t.Fatalf("点击命令输入框失败: %v", err)
	}
	tt.Type("go test ./...")
	tt.Frame()
	if !hasText(tt, "有未保存修改") {
		t.Fatalf("有合法修改时底栏应显示「有未保存修改」: %v", tt.Texts())
	}

	// 清空名称后应显示「脚本名称不能为空」，且点击「保存脚本」被禁用不触发保存。
	st.mu.Lock()
	st.rows[1].name = ""
	st.mu.Unlock()
	invalidateScriptsSheet(s, true)
	tt.Frame()
	if !hasText(tt, "脚本名称不能为空") {
		t.Fatalf("名称留空时应显示「脚本名称不能为空」: %v", tt.Texts())
	}
	_ = tt.Click("保存脚本")
	tt.Frame()
	if calls := client.projectScriptSetCalls(); len(calls) != 0 {
		t.Fatalf("存在校验错误时保存按钮应禁用，不应写入: %v", calls)
	}

	// 关闭未保存弹窗时，确认框应显示「继续编辑」。
	if err := tt.Click("取消脚本编辑"); err != nil {
		t.Fatalf("点击取消失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "放弃未保存修改？") || !hasText(tt, "继续编辑") {
		t.Fatalf("确认框应显示「放弃未保存修改？」与「继续编辑」: %v", tt.Texts())
	}
	if err := tt.Click("继续编辑"); err != nil {
		t.Fatalf("点击继续编辑失败: %v", err)
	}
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("关闭确认框后动画结束不应继续请求下一帧")
	}
}

func TestScriptsSheetRowsNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)

	var renderCount int
	prev := scriptsSheetRowRenderHook
	scriptsSheetRowRenderHook = func() { renderCount++ }
	t.Cleanup(func() { scriptsSheetRowRenderHook = prev })

	client := newScriptsSheetRecordingClient()
	if err := client.FakeClient.SetProjectScripts(context.Background(), "t1", []ProjectScript{
		{ID: "s1", Name: "lint", Command: "go vet ./..."},
		{ID: "s2", Name: "test", Command: "go test ./..."},
	}); err != nil {
		t.Fatal(err)
	}
	s := newChatState(client)
	t.Cleanup(s.close)
	t.Cleanup(func() { modalDragReset(modalDragScriptsSheet) })

	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", UpdatedAt: time.Now()}}
	s.mu.Unlock()

	openScriptsSheet(s, "t1")
	st := getScriptsSheetState(s)
	gitPaneWait(t, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.loading && len(st.rows) == 2
	})

	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderScriptsSheet(s)
	}, 1000, 800)
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()

	countBefore := renderCount
	if countBefore != 2 {
		t.Fatalf("打开面板后应渲染 2 行脚本：got=%d", countBefore)
	}

	for range 3 {
		s.invalidate()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
	}
	if renderCount != countBefore {
		t.Fatalf("无关 invalidate 不应重建脚本行：before=%d after=%d", countBefore, renderCount)
	}

	if err := tt.Click("lint"); err != nil {
		t.Fatalf("点击展开第一行失败: %v", err)
	}
	tt.Advance(DurBase + 100*time.Millisecond)
	tt.Frame()
	if renderCount != countBefore {
		t.Fatalf("展开行不应重建脚本行：before=%d after=%d", countBefore, renderCount)
	}

	st.mu.Lock()
	st.rows[0].command = "make check"
	st.mu.Unlock()
	invalidateScriptsSheet(s, false)
	tt.Frame()

	if !hasText(tt, "make check") {
		t.Fatalf("修改行内容后界面应更新为 make check：%v", tt.Texts())
	}
	if renderCount != countBefore {
		t.Fatalf("修改行内容不应重建脚本行：before=%d after=%d", countBefore, renderCount)
	}
	if u := tt.Untracked(); len(u) != 0 {
		t.Fatalf("存在未追踪读取: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) != 0 {
		t.Fatalf("存在 owned scope 写入: %v", w)
	}
}
