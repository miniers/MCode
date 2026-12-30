package mcodeui

import (
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

// waitFor 辅助循环等待异步状态就绪并触发重绘帧。
// uiWaitTimeout 是 UI 测试等待条件成立的上限。
const uiWaitTimeout = 10 * time.Second

func waitFor(t *testing.T, tt *ui.Tester, cond func() bool) {
	t.Helper()
	// 条件满足即返回；上限放宽到 10s，避免全量并行测试负载高时偶发超时。
	deadline := time.Now().Add(uiWaitTimeout)
	for time.Now().Before(deadline) {
		// 测试时钟默认冻结，推进它才能让入场动画完成。
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	tt.Frame()
	if !cond() {
		t.Fatalf("condition not met within deadline, current texts: %q", tt.Texts())
	}
}

// threadReady 判断当前是否已选中会话且历史消息加载完成。
func threadReady(s *chatState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.selectedThreadID != "" && s.timelineLoadingThread == ""
}

// waitForThreadReady 等待选中会话及其历史消息加载完成。
func waitForThreadReady(t *testing.T, tt *ui.Tester, s *chatState) {
	t.Helper()
	waitFor(t, tt, func() bool { return threadReady(s) })
}

// waitChatReady 等默认会话被选中、聊天头部渲染出来；只等侧栏会话名会在选中前就开始操作。
func waitChatReady(t *testing.T, tt *ui.Tester) {
	t.Helper()
	waitFor(t, tt, func() bool { return hasText(tt, "测试会话1") && hasText(tt, "会话标题拖动区") })
}

// 场景 1：初始渲染能看到会话标题
func TestRootInitialRenderTitle(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "测试会话1")
	})
}

// 场景 2：点击头部“新建会话 ⌘N”进入临时会话，立即调 CreateThread
func TestRootCreateThread(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	fake := NewFakeClient()
	var state *chatState
	tt := ui.NewTester(Root(fake, func(s *chatState) { state = s }), 1000, 700)

	waitChatReady(t, tt)

	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(400 * time.Millisecond)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("新建会话 ⌘N")
		return ok
	})

	if err := tt.Click("新建会话 ⌘N"); err != nil {
		t.Fatalf("click '新建会话 ⌘N' failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		th, ok := state.threadSnapshotLocked(state.selectedThreadID)
		return ok && th.IsProvisional
	})
	if got := fake.CreateThreadCalls(); got != 1 {
		t.Fatalf("点击新建会话应立即创建临时会话，got %d", got)
	}

	// 输入首个字符后转正。
	tt.Frame()
	tt.Type("你好")
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		th, ok := state.threadSnapshotLocked(state.selectedThreadID)
		return ok && !th.IsProvisional
	})
}

// 场景 3：在输入框中 Type 文字后按 Enter，会调用 Send 并带上正确的文本
func TestRootSendOnEnter(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	tt.Type("hello from mcode")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool {
		return fake.LastSentText() == "hello from mcode"
	})
}

// 场景 4：Compose 组字状态下按 Enter 不发送
func TestRootComposeEnterDoesNotSend(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	fake.ResetCalls()

	// 模拟输入法组字输入
	tt.Compose("ni", 2)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()

	if fake.SendCalls() != 0 {
		t.Fatalf("expected 0 send calls during composing, got %d", fake.SendCalls())
	}
}

// 场景 5：触发 onApprovals 后能看到审批按钮，点击“允许”后调用 Respond，且 optionID 为对应值
func TestRootApprovalRespond(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	appr := Approval{
		ThreadID:  "t1",
		RequestID: "req-100",
		Title:     "权限申请",
		Detail:    "需要执行外部终端命令",
		Options: []ApprovalOption{
			{ID: "opt-allow", Title: "允许", Role: "approve"},
			{ID: "opt-decline", Title: "拒绝", Role: "decline"},
		},
	}
	fake.TriggerApprovals("t1", []Approval{appr})

	waitFor(t, tt, func() bool {
		return hasText(tt, "允许")
	})

	if err := tt.Click("允许"); err != nil {
		t.Fatalf("click '允许' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return fake.LastRespondOptionID() == "opt-allow"
	})
}

// 场景 6：触发 onUpdate 追加 assistant 消息后文本可见
func TestRootOnUpdateAssistantMessage(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	replyText := "这是助手的新回复消息"
	update := ThreadUpdate{
		ThreadID: "t1",
		Messages: []Message{
			{
				ID:        "ast-1",
				Role:      "assistant",
				Kind:      "text",
				Text:      replyText,
				IsFinal:   true,
				TurnIndex: 1,
			},
		},
	}
	fake.TriggerUpdate(update)

	waitFor(t, tt, func() bool {
		return hasText(tt, replyText)
	})
}

// 场景 7：流式接收中文文本时按字符逐步展示（非整段一次性出现）
func TestRootStreamingChineseRevealsPartially(t *testing.T) {
	setAppReduceMotion(t, false)
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	chineseText := "秋天是一个收获的季节田野里金黄的稻谷随风起伏"
	update := ThreadUpdate{
		ThreadID: "t1",
		Thread: Thread{
			ID:        "t1",
			ProjectID: "p1",
			Title:     "测试会话1",
			IsRunning: true,
			UpdatedAt: time.Now(),
		},
		Messages: []Message{
			{
				ID:        "ast-stream-1",
				Role:      "assistant",
				Kind:      "text",
				Text:      chineseText,
				IsFinal:   false,
				TurnIndex: 1,
			},
		},
	}
	fake.TriggerUpdate(update)
	tt.Frame()

	tt.Advance(100 * time.Millisecond)

	if !hasText(tt, "秋天") {
		t.Fatalf("expected prefix '秋天' to be visible at 100ms, current texts: %q", tt.Texts())
	}
	if hasText(tt, chineseText) {
		t.Fatalf("expected text to reveal partially at 100ms, but full text is already visible: %q", tt.Texts())
	}

	// Markdown bounds reveal progress per frame; one large clock step runs only one tick.
	for range 25 {
		tt.Advance(16 * time.Millisecond)
	}

	if !hasText(tt, chineseText) {
		t.Fatalf("expected full text %q to be visible after advance, current texts: %q", chineseText, tt.Texts())
	}
}

// 场景 8：历史消息（未运行会话）即使 IsFinal 为 false 也立即全部可见，不带逐字动画
func TestRootHistoryMessagesNoReveal(t *testing.T) {
	fake := NewFakeClient()
	historyText := "这是历史记录中一条未完成的正文内容包含二十个以上的无空格汉字测试立即显示"
	fake.messages["t1"] = []Message{
		{
			ID:        "ast-hist-1",
			Role:      "assistant",
			Kind:      "text",
			Text:      historyText,
			IsFinal:   false,
			TurnIndex: 1,
		},
	}

	tt := ui.NewTester(Root(fake), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "测试会话1") && hasText(tt, historyText)
	})

	// 不推进时钟（或仅推进 1ms），断言整段文字立即可见
	tt.Advance(time.Millisecond)
	if !hasText(tt, historyText) {
		t.Fatalf("expected full history text %q to be immediately visible without advancing clock, current texts: %q", historyText, tt.Texts())
	}
}

// 场景 9：运行中的会话显示“停止”按钮，点击后调用 Interrupt，停止后按钮消失
func TestRootStopButton(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)

	waitChatReady(t, tt)

	// 用 onUpdate 推送 IsRunning 为 true 的会话
	updateRunning := ThreadUpdate{
		ThreadID: "t1",
		Thread: Thread{
			ID:        "t1",
			ProjectID: "p1",
			Title:     "测试会话1",
			IsRunning: true,
			UpdatedAt: time.Now(),
		},
	}
	fake.TriggerUpdate(updateRunning)

	// 界面上能看到“停止”
	waitFor(t, tt, func() bool {
		return hasText(tt, "停止")
	})

	// 点击后假 Client 收到带正确 threadID 的 Interrupt 调用
	if err := tt.Click("停止"); err != nil {
		t.Fatalf("click '停止' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return fake.LastInterruptThreadID() == "t1"
	})

	// 推送 IsRunning 为 false 后，“停止”消失
	updateStopped := ThreadUpdate{
		ThreadID: "t1",
		Thread: Thread{
			ID:        "t1",
			ProjectID: "p1",
			Title:     "测试会话1",
			IsRunning: false,
			UpdatedAt: time.Now(),
		},
	}
	fake.TriggerUpdate(updateStopped)

	waitFor(t, tt, func() bool {
		return !hasText(tt, "停止")
	})
}

// 场景 8：多项目：两个项目的名称和各自的会话标题都可见
func TestRootMultipleProjectsAndThreadsVisible(t *testing.T) {
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "p1", Name: "项目Alpha", Path: "/path/to/alpha"},
			{ID: "p2", Name: "项目Beta", Path: "/path/to/beta"},
		},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "会话Alpha1", UpdatedAt: now}},
			"p2": {{ID: "t2", ProjectID: "p2", Title: "会话Beta1", UpdatedAt: now.Add(-time.Minute)}},
		},
	)

	tt := ui.NewTester(Root(fake), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "项目Alpha") && hasText(tt, "会话Alpha1") &&
			hasText(tt, "项目Beta") && hasText(tt, "会话Beta1")
	})
}

// 场景 9：点击某个项目的“+”后立即创建该项目的临时会话。
func TestRootCreateThreadForProject(t *testing.T) {
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "p1", Name: "项目Alpha", Path: "/path/to/alpha"},
			{ID: "p2", Name: "项目Beta", Path: "/path/to/beta"},
		},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "会话Alpha1", UpdatedAt: now}},
			"p2": {{ID: "t2", ProjectID: "p2", Title: "会话Beta1", UpdatedAt: now.Add(-time.Minute)}},
		},
	)

	state, view := buildRoot(fake)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "项目Alpha") && hasText(tt, "项目Beta")
	})

	// 1. 点击第一个项目的加号按钮
	if err := tt.Click("在此项目中新建会话"); err != nil {
		t.Fatalf("click '在此项目中新建会话' failed: %v", err)
	}

	pendingProject := func() string {
		state.mu.Lock()
		defer state.mu.Unlock()
		th, _ := state.threadSnapshotLocked(state.selectedThreadID)
		if !th.IsProvisional {
			return ""
		}
		return th.ProjectID
	}
	waitFor(t, tt, func() bool { return pendingProject() == "p1" })
	if got := fake.CreateThreadCalls(); got != 1 {
		t.Fatalf("应立即创建临时会话，got %d", got)
	}

	// 2. 点击项目Beta 同行的加号按钮
	betaBox, ok := tt.Find("项目Beta")
	if !ok {
		t.Fatalf("element for '项目Beta' not found")
	}
	tt.ClickAt(ui.Point{X: SidebarDefaultWidth - ListInset - RowHorizontalPadding - 11, Y: betaBox.Y + betaBox.H/2})

	waitFor(t, tt, func() bool { return pendingProject() == "p2" })

	// 3. 输入触发转正，创建请求的项目 ID 保持正确。
	state.mu.Lock()
	id := state.selectedThreadID
	state.pendingDraftFill = nil
	state.draft = "你好"
	state.mu.Unlock()
	state.noteComposerDraft(id, "你好")
	waitFor(t, tt, func() bool {
		return fake.LastCreatedProjectID() == "p2"
	})
}

// 场景 10：通过注入的假对话框“添加项目”后，AddProject 收到对应路径，新项目名可见
func TestRootAddProjectWithDialog(t *testing.T) {
	fake := NewFakeClient()
	fakePath := filepath.Join(t.TempDir(), "new-awesome-project")
	var dialogInvoked atomic.Bool

	state, view := buildRoot(fake, WithPickFolder(func() (string, bool) {
		dialogInvoked.Store(true)
		return fakePath, true
	}))

	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "测试会话1")
	})

	if err := tt.Click("添加项目"); err != nil {
		t.Fatalf("click '添加项目' failed: %v", err)
	}
	tt.Frame()
	// 添加项目入口先展开浮层，选择文件夹项才触发选择对话框
	if err := tt.Click("选择文件夹…"); err != nil {
		t.Fatalf("click '选择文件夹…' failed: %v", err)
	}

	waitFor(t, tt, dialogInvoked.Load)

	// AddProject 收到对应路径
	waitFor(t, tt, func() bool {
		return fake.HasAddProjectCall(fakePath)
	})

	// 新项目名可见
	waitFor(t, tt, func() bool {
		return hasText(tt, "new-awesome-project")
	})

	// 添加后右侧默认打开新项目的临时会话
	addedProjectID := func() string {
		state.mu.Lock()
		defer state.mu.Unlock()
		for _, p := range state.projects {
			if p.Path == fakePath {
				return p.ID
			}
		}
		return ""
	}
	pendingProjectID := func() string {
		state.mu.Lock()
		defer state.mu.Unlock()
		th, _ := state.threadSnapshotLocked(state.selectedThreadID)
		if !th.IsProvisional {
			return ""
		}
		return th.ProjectID
	}
	waitFor(t, tt, func() bool {
		id := addedProjectID()
		return id != "" && pendingProjectID() == id
	})
}

// 场景 11：多 provider 支持：在未手动选择时新建会话使用默认第一个可用 provider
func TestRootMultiProvidersSelectionAndDisplay(t *testing.T) {
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProviders([]ProviderInfo{
		{ID: "claude", Name: "Claude", Available: true},
		{ID: "codex", Name: "Codex", Available: true},
	})
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "p1", Name: "项目Alpha", Path: "/path/to/alpha"},
		},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "会话Alpha1", Provider: "claude", UpdatedAt: now}},
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	// 1. 界面上能看到会话标题且供应商列表已加载
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		hasProviders := len(state.providers) > 0
		state.mu.Unlock()
		return hasProviders && hasText(tt, "会话Alpha1")
	})

	// 2. 点击项目的加号按钮新建会话（进入临时会话）
	if err := tt.Click("在此项目中新建会话"); err != nil {
		t.Fatalf("click '在此项目中新建会话' failed: %v", err)
	}

	// 3. 临时会话的 provider 为默认第一个可用 provider ("claude")，创建时沿用它
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		th, ok := state.threadSnapshotLocked(state.selectedThreadID)
		return ok && th.IsProvisional && th.Provider == "claude"
	})
	state.mu.Lock()
	id := state.selectedThreadID
	state.pendingDraftFill = nil
	state.draft = "你好"
	state.mu.Unlock()
	state.noteComposerDraft(id, "你好")
	waitFor(t, tt, func() bool {
		return fake.LastCreatedProvider() == "claude"
	})
}

func TestRootThreadUsageDisplay(t *testing.T) {
	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{
			ID:        "u1",
			Role:      "user",
			Kind:      "text",
			Text:      "第一轮用户问题",
			TurnIndex: 1,
			IsFinal:   true,
		},
		{
			ID:        "a1",
			Role:      "assistant",
			Kind:      "text",
			Text:      "第一轮助手回答",
			TurnIndex: 1,
			IsFinal:   true,
		},
		{
			ID:        "u2",
			Role:      "user",
			Kind:      "text",
			Text:      "第二轮用户问题",
			TurnIndex: 2,
			IsFinal:   true,
		},
		{
			ID:        "a2",
			Role:      "assistant",
			Kind:      "text",
			Text:      "第二轮助手回答",
			TurnIndex: 2,
			IsFinal:   true,
		},
	}
	fake.SetThreadUsage("t1", ThreadUsage{
		Turns: map[int]TokenUsage{
			1: {Input: 1200, Output: 356, Cached: 8400},
			2: {Input: 2500, Output: 600, Cached: 0},
		},
		Total: TokenUsage{
			Input:  3700,
			Output: 956,
			Cached: 8400,
		},
	})

	tt := ui.NewTester(Root(fake), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "已完成 · 输出 356") &&
			hasText(tt, "已完成 · 输出 600") &&
			hasText(tt, "会话统计")
	})
}

// TestSidebarAnimatedWidth 验证侧边栏过渡动画的宽度插值纯函数。
func TestSidebarAnimatedWidth(t *testing.T) {
	tests := []struct {
		name       string
		target     float32
		progress   float32
		collapsing bool
		want       float32
	}{
		{"折叠起点：保持完整宽度", 268, 0, true, 268},
		{"折叠一半：宽度减半", 268, 0.5, true, 134},
		{"折叠完成：宽度归零", 268, 1, true, 0},
		{"展开起点：宽度为零", 268, 0, false, 0},
		{"展开一半：宽度减半", 268, 0.5, false, 134},
		{"展开完成：恢复完整宽度", 268, 1, false, 268},
		{"进度下界钳位", 268, -1, false, 0},
		{"进度上界钳位", 268, 3, false, 268},
		{"目标宽度非正时归零", 0, 1, false, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := sidebarAnimatedWidth(tc.target, tc.progress, tc.collapsing); got != tc.want {
				t.Errorf("sidebarAnimatedWidth(%v, %v, %v) = %v, want %v",
					tc.target, tc.progress, tc.collapsing, got, tc.want)
			}
		})
	}
}

// TestRootSidebarSlideAnimation 验证侧边栏折叠/展开的过渡动画与动画结束后的静态布局切换。
func TestRootSidebarSlideAnimation(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitChatReady(t, tt)
	if _, ok := tt.Find("新建会话 ⌘N"); ok {
		t.Fatalf("初始（侧栏展开）不应显示新建会话按钮")
	}

	// ⌘B 折叠：动画开始时侧边栏内容仍按目标宽度渲染（只裁切，不消失）
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	if !state.sidebarCollapsed {
		t.Fatalf("⌘B 后 sidebarCollapsed 应为 true")
	}
	if _, ok := tt.Find("在此项目中新建会话"); !ok {
		t.Fatalf("动画刚开始时侧边栏内容应保持渲染（裁切）")
	}

	// 推进约一半：显示进度应严格介于 0 与 1 之间
	tt.Advance(110 * time.Millisecond)
	if p := sidebarVisibleProgress(state); p <= 0.02 || p >= 0.98 {
		t.Fatalf("折叠动画中途显示进度应介于 0 与 1 之间, got %v", p)
	}
	if _, ok := tt.Find("测试会话1"); !ok {
		t.Fatalf("动画期间侧边栏内容仍应按目标宽度布局")
	}

	// 推进到动画结束：不再渲染侧边栏且不再请求下一帧
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("折叠动画结束后不应继续请求下一帧")
	}
	if p := sidebarVisibleProgress(state); p > 0.02 {
		t.Fatalf("折叠动画结束后显示进度应为 0, got %v", p)
	}
	if _, ok := tt.Find("在此项目中新建会话"); ok {
		t.Fatalf("折叠结束后不应再渲染侧边栏内容")
	}
	// 侧栏收起后头部出现会话列表入口与新建会话按钮，作为侧栏内容被移除的正面校验。
	if _, ok := tt.Find("会话列表"); !ok {
		t.Fatalf("折叠结束后头部应显示会话列表入口")
	}
	if _, ok := tt.Find("新建会话 ⌘N"); !ok {
		t.Fatalf("折叠结束后头部应显示新建会话按钮")
	}

	// 再按一次 ⌘B 展开
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("展开动画结束后不应继续请求下一帧")
	}
	if p := sidebarVisibleProgress(state); p < 0.98 {
		t.Fatalf("展开动画结束后显示进度应为 1, got %v", p)
	}
	if _, ok := tt.Find("新建会话 ⌘N"); ok {
		t.Fatalf("展开结束后不应显示头部新建会话按钮")
	}
	if _, ok := tt.Find("在此项目中新建会话"); !ok {
		t.Fatalf("展开结束后应恢复侧边栏")
	}
}

// TestRootSidebarSlideKeepsMainFullHeight 验证侧边栏折叠与展开动画中途主区高度始终等于窗口高度。
func TestRootSidebarSlideKeepsMainFullHeight(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.messages["t1"] = []Message{
		{ID: "m1", Role: "user", Kind: "text", Text: "第一条", IsFinal: true, TurnIndex: 1},
	}
	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitChatReady(t, tt)

	assertMainFullHeight := func(phase string) {
		t.Helper()
		r, ok := tt.Find("主工作区")
		if !ok {
			t.Fatalf("%s 找不到主工作区节点", phase)
		}
		if r.H != 700 {
			t.Fatalf("%s 主区高度 = %v, want 700", phase, r.H)
		}
		composerRect, ok := tt.Find("消息输入框")
		if !ok {
			t.Fatalf("%s 找不到消息输入框", phase)
		}
		if composerRect.Y+composerRect.H < 600 {
			t.Fatalf("%s 主区疑似垂直塌缩，输入框底缘 = %v (< 600)", phase, composerRect.Y+composerRect.H)
		}
	}

	// 折叠动画中途
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(110 * time.Millisecond)
	assertMainFullHeight("折叠动画中途")

	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("折叠动画结束后不应继续请求下一帧")
	}

	// 展开动画中途
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Frame()
	tt.Advance(110 * time.Millisecond)
	assertMainFullHeight("展开动画中途")

	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("展开动画结束后不应继续请求下一帧")
	}
}

// TestRootSidebarToggleKeepsMainState 验证侧边栏折叠再展开全过程中主区节点身份、输入框焦点与光标位置不变。
func TestRootSidebarToggleKeepsMainState(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		if !hasText(tt, "测试会话1") {
			return false
		}
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.composerFocused
	})

	// 输入 3 个字符并将光标左移 1 位（位于 index 2），重挂载会丢失该光标位置。
	tt.Type("abc")
	tt.Key(0, ui.KeyLeft)
	tt.Frame()

	// ⌘B 折叠并推进到动画结束
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("折叠动画结束后不应继续请求下一帧")
	}

	// 再 ⌘B 展开并推进到动画结束
	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("展开动画结束后不应继续请求下一帧")
	}

	state.mu.Lock()
	focused := state.composerFocused
	state.mu.Unlock()
	if !focused {
		t.Fatalf("侧边栏折叠再展开后输入框应保持焦点")
	}

	// 继续输入字符应插在原光标位置，证明主区输入框节点未重挂载。
	tt.Type("X")
	tt.Frame()
	if got := state.draft; got != "abXc" {
		t.Fatalf("侧边栏开合后草稿 = %q, want %q（输入框光标位置应保留）", got, "abXc")
	}
}

// TestRootSidebarResizeHandle 验证侧边栏调宽手柄支持向右拖拽增宽（受上限夹取）与键盘右箭头调宽。
func TestRootSidebarResizeHandle(t *testing.T) {
	setAppReduceMotion(t, false)
	withShortcutGOOS(t, "darwin")
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitChatReady(t, tt)
	waitForThreadReady(t, tt, state)

	info, ok := tt.AccessByRole(ui.RoleSplitter, sidebarResizeHandleLabel)
	if !ok {
		t.Fatalf("找不到侧边栏调宽手柄: %v", tt.AccessAll())
	}
	if info.Bounds.H != 700 {
		t.Fatalf("侧边栏调宽手柄高度 = %v, want 700", info.Bounds.H)
	}

	before := state.sidebarWidth
	hx, hy := info.Bounds.X+info.Bounds.W/2, info.Bounds.Y+info.Bounds.H/2
	tt.Press(ui.Point{X: hx, Y: hy}, 0)
	tt.MoveTo(ui.Point{X: hx + 40, Y: hy})
	tt.Release(ui.Point{X: hx + 40, Y: hy})
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("拖拽结束后不应继续请求下一帧")
	}

	maxAllowed := clampSidebarWidthForWindow(1000, SidebarMaxWidth)
	afterDrag := state.sidebarWidth
	if afterDrag <= before || afterDrag > maxAllowed {
		t.Fatalf("向右拖拽 40 DIP 后宽度 = %v, 应在 (%v, %v] 内", afterDrag, before, maxAllowed)
	}
	tt.MoveTo(ui.Point{X: hx + 80, Y: hy})
	tt.Advance(2 * motionFast)
	tt.Frame()
	if state.sidebarWidth != afterDrag || tt.FrameRequested() {
		t.Fatalf("松手后移开指针应保持宽度并结束高亮过渡: width=%v want=%v frame=%v", state.sidebarWidth, afterDrag, tt.FrameRequested())
	}

	if !tt.Focused(sidebarResizeHandleLabel) {
		t.Fatalf("按下并拖拽手柄后焦点应在手柄上")
	}
	tt.Key(0, ui.KeyRight)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("键盘调宽后不应继续请求下一帧")
	}
	wantAfterKey := clampSidebarWidthForWindow(1000, afterDrag+sidePaneHandleStep)
	if state.sidebarWidth != wantAfterKey {
		t.Fatalf("按 KeyRight 后宽度 = %v, want %v", state.sidebarWidth, wantAfterKey)
	}
}

// TestRootSidebarStatePersisted 验证切换侧边栏会把显隐状态写入 ui-state.json。
func TestRootSidebarStatePersisted(t *testing.T) {
	dataDir := settingsTestDir(t)
	t.Setenv("MCODE_DATA", dataDir)
	t.Cleanup(waitUIStateWrites)
	testenv.TempHome(t)
	fake := NewFakeClient()
	state, view := buildRoot(fake, WithUIStatePersistence())
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "测试会话1") })

	tt.Key(ui.Cmd, ui.KeyB)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if loadUIState().SidebarHidden {
			return
		}
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("切换后应把 sidebar_hidden 写入 ui-state.json, got %+v", loadUIState())
}

// TestThreadReadyWaitsForHistory 验证 threadReady 会等待选定会话的 History 返回后才为 true。
func TestThreadReadyWaitsForHistory(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	gate := make(chan struct{})
	var closeOnce sync.Once
	closeGate := func() { closeOnce.Do(func() { close(gate) }) }
	fake.SetHistoryGate(gate)

	s, view := buildRoot(fake)
	t.Cleanup(s.close)
	t.Cleanup(closeGate)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "测试会话1") && len(fake.HistoryCalls()) > 0
	})
	if threadReady(s) {
		t.Fatalf("History 未返回时 threadReady 应为 false")
	}

	closeGate()
	waitForThreadReady(t, tt, s)
	if !threadReady(s) {
		t.Fatalf("History 返回后 threadReady 应为 true")
	}
}
