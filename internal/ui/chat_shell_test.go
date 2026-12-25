package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

// TestChatHeaderLeadingInset 验证标题栏左边距随侧边栏显示进度在交通灯避让与常规内边距之间插值。
func TestChatHeaderLeadingInset(t *testing.T) {
	tests := []struct {
		progress float32
		want     float32
	}{
		{0, TrafficLightInset},                               // 侧边栏完全隐藏：让出交通灯区域
		{1, chatHeaderBaseInset},                             // 侧边栏完全显示：恢复常规内边距
		{0.5, (TrafficLightInset + chatHeaderBaseInset) / 2}, // 动画中：按进度插值
		{-1, TrafficLightInset},                              // 下界钳位
		{2, chatHeaderBaseInset},                             // 上界钳位
	}
	for _, tc := range tests {
		if got := chatHeaderLeadingInset(tc.progress); got != tc.want {
			t.Errorf("chatHeaderLeadingInset(%v) = %v, want %v", tc.progress, got, tc.want)
		}
	}
}

// TestShouldShowJumpToLatest 验证回到底部按钮的显示判定。
func TestShouldShowJumpToLatest(t *testing.T) {
	tests := []struct {
		name     string
		atEnd    bool
		distance float32
		want     bool
	}{
		{"停在底部时不显示", true, 0, false},
		{"停在底部且距离未知时不显示", true, -1, false},
		{"距离 121 时显示", false, 121, true},
		{"距离 120 时不显示", false, 120, false},
		{"距离 40 时不显示", false, 40, false},
		{"距离未知（ListState 只暴露 AtEnd）时按未到底处理", false, -1, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldShowJumpToLatest(tc.atEnd, tc.distance); got != tc.want {
				t.Errorf("shouldShowJumpToLatest(%v, %v) = %v, want %v", tc.atEnd, tc.distance, got, tc.want)
			}
		})
	}
}

// TestCompactSuggestionThreshold 验证按模型窗口换算的压缩建议阈值。
func TestCompactSuggestionThreshold(t *testing.T) {
	tests := []struct {
		name  string
		limit int64
		want  int64
	}{
		{"窗口未知时用默认上限 240k", 0, 240_000},
		{"32k 窗口取 70%", 32_000, 22_400},
		{"200k 窗口取 70%（140k）", 200_000, 140_000},
		{"1M 窗口受默认上限 240k 封顶", 1_000_000, 240_000},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := (config.SessionConfig{}).CompactSuggestThreshold(tc.limit); got != tc.want {
				t.Errorf("SessionConfig{}.CompactSuggestThreshold(%d) = %d, want %d", tc.limit, got, tc.want)
			}
		})
	}
}

// TestShouldOfferCompact 验证压缩建议卡片的判定条件。
func TestShouldOfferCompact(t *testing.T) {
	tests := []struct {
		name      string
		ask       bool
		dismissed bool
		used      int64
		draft     string
		want      bool
	}{
		{"到达触发点时提示", true, false, 240_000, "继续", true},
		{"未到触发点时不提示", true, false, 239_999, "", false},
		{"关闭询问时不提示", false, false, 300_000, "", false},
		{"已收起时不提示", true, true, 300_000, "", false},
		{"命令草稿时不提示", true, false, 300_000, "  /help", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := shouldOfferCompact(tc.ask, tc.dismissed, tc.used, 240_000, tc.draft); got != tc.want {
				t.Errorf("shouldOfferCompact() = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestCompactSuggestionDismissedUntilGrowth 验证收起后再涨四分之一才重新提示，压缩过则重新计算。
func TestCompactSuggestionDismissedUntilGrowth(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.threads = []Thread{{ID: "t1"}}
	s.threadUsage = ThreadUsage{Turns: map[int]TokenUsage{1: {ContextTokens: 240_000, ContextWindow: 1_000_000}}}
	dismissCompactSuggestion(s, "t1")
	for _, step := range []struct {
		used int64
		want bool
	}{{240_000, true}, {299_999, true}, {300_000, false}, {30_000, false}, {240_000, false}} {
		if got := compactSuggestionDismissed(s, "t1", step.used, 240_000); got != step.want {
			t.Fatalf("占用 %d 时收起状态 = %v, want %v", step.used, got, step.want)
		}
	}
}

// TestShouldOfferForward 验证“转发到新会话”建议的判定条件。
func TestShouldOfferForward(t *testing.T) {
	tests := []struct {
		name      string
		dismissed bool
		running   bool
		used      int64
		limit     int64
		draft     string
		want      bool
	}{
		{"占用 79% 时不提示", false, false, 79_000, 100_000, "", false},
		{"占用达 80% 时提示", false, false, 80_000, 100_000, "", true},
		{"占用超过 80% 时提示", false, false, 170_000, 200_000, "继续", true},
		{"本会话已忽略时不提示", true, false, 80_000, 100_000, "", false},
		{"会话运行中不提示", false, true, 80_000, 100_000, "", false},
		{"命令草稿时不提示", false, false, 80_000, 100_000, "/compact", false},
		{"带空白的命令草稿也不提示", false, false, 80_000, 100_000, "  /help", false},
		{"窗口上限未知时不提示", false, false, 80_000, 0, "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := shouldOfferForward(tc.dismissed, tc.running, tc.used, tc.limit, tc.draft)
			if got != tc.want {
				t.Errorf("shouldOfferForward(%v, %v, %d, %d, %q) = %v, want %v",
					tc.dismissed, tc.running, tc.used, tc.limit, tc.draft, got, tc.want)
			}
		})
	}
}

// TestChatEmptyStatePromptAndProjectSwitch 验证空态引导屏与项目切换浮层。
func TestChatEmptyStatePromptAndProjectSwitch(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads([]Project{
		{ID: "p1", Name: "项目Alpha", Path: "/path/to/alpha"},
		{ID: "p2", Name: "项目Beta", Path: "/path/to/beta"},
	}, map[string][]Thread{
		"p1": {{ID: "t1", ProjectID: "p1", Title: "空会话", UpdatedAt: now}},
		"p2": {{ID: "t2", ProjectID: "p2", Title: "已有会话", UpdatedAt: now}},
	})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1200, 800)

	// 空态显示大标语与项目名
	waitFor(t, tt, func() bool {
		return hasText(tt, " 中构建什么？") && hasText(tt, "项目Alpha")
	})

	// 点击项目名弹出切换浮层
	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("点击项目名失败: %v", err)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !hasText(tt, "添加项目…") || !hasText(tt, "从 GitHub 克隆…") {
		t.Fatalf("项目切换浮层缺少入口: %q", tt.Texts())
	}

	// 选择另一个项目后切换到该项目最近的会话（按 RoleButton 定位浮层项，避开侧边栏同名文本）
	betaBtn, ok := tt.AccessByRole(ui.RoleButton, "项目Beta")
	if !ok {
		t.Fatalf("未找到项目 Beta 选项: %q", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: betaBtn.Bounds.X + betaBtn.Bounds.W/2, Y: betaBtn.Bounds.Y + betaBtn.Bounds.H/2})
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return state.selectedThreadID == "t2"
	})
}

// TestNewThreadProjectPickerSearch 验证新会话空态项目切换浮层支持搜索过滤与回车选中。
func TestNewThreadProjectPickerSearch(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads([]Project{
		{ID: "p1", Name: "项目Alpha", Path: "/path/to/alpha"},
		{ID: "p2", Name: "项目Beta", Path: "/path/to/beta"},
	}, map[string][]Thread{
		"p1": {{ID: "t1", ProjectID: "p1", Title: "空会话", UpdatedAt: now}},
		"p2": {{ID: "t2", ProjectID: "p2", Title: "已有会话", UpdatedAt: now}},
	})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1200, 800)

	waitFor(t, tt, func() bool {
		return hasText(tt, " 中构建什么？") && hasText(tt, "项目Alpha")
	})

	if err := tt.Click("切换项目"); err != nil {
		t.Fatalf("点击项目名失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return tt.Focused("搜索项目")
	})

	tt.Type("Beta")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "项目Alpha"); ok {
		t.Fatal("输入搜索词后不应再显示项目Alpha")
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "项目Beta"); !ok {
		t.Fatal("输入搜索词后应保留项目Beta")
	}

	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		selected := state.selectedThreadID
		state.mu.Unlock()
		us := getChatUIState(state)
		return selected == "t2" && us != nil && !us.projectPopoverOpen
	})
}

// TestChatJumpToLatestButton 验证时间线上滚后出现回到底部按钮，点击后回到最新。
func TestChatJumpToLatestButton(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 80; i++ {
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("u%02d", i),
			Role:      "user",
			Text:      fmt.Sprintf("消息-%02d", i),
			TurnIndex: i + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", msgs)

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "消息-79") })
	// 按按钮的无障碍 Label 定位。
	jumpLabel := "跳到最新"

	// 停在底部时没有回到底部按钮
	if _, ok := tt.Find(jumpLabel); ok {
		t.Fatalf("停在底部时不应显示回到底部按钮")
	}

	// 上滚后按钮出现
	tt.Scroll(ui.Point{X: 600, Y: 300}, 0, -3000)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if _, ok := tt.Find(jumpLabel); !ok {
		t.Fatalf("上滚后应显示回到底部按钮，当前文本: %q", tt.Texts())
	}

	// 点击后回到最新
	if err := tt.Click(jumpLabel); err != nil {
		t.Fatalf("点击回到底部按钮失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "消息-79") })
	if !hasText(tt, "消息-79") {
		t.Fatalf("点击回到底部后应显示最新消息")
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find(jumpLabel)
		return !ok
	})
}

// TestChatJumpToLatestButtonHidesAtScale 验证非整数缩放与窗口高度下点击「跳到最新」后胶囊消失。
func TestChatJumpToLatestButtonHidesAtScale(t *testing.T) {
	scales := []float32{2, 1.5}
	for _, scale := range scales {
		t.Run(fmt.Sprintf("scale_%.1f", scale), func(t *testing.T) {
			t.Setenv("MCODE_DATA", t.TempDir())
			t.Cleanup(waitUIStateWrites)
			fake := NewFakeClient()
			var msgs []Message
			for i := 0; i < 80; i++ {
				msgs = append(msgs, Message{
					ID:        fmt.Sprintf("u%02d", i),
					Role:      "user",
					Text:      fmt.Sprintf("消息-%02d", i),
					TurnIndex: i + 1,
					IsFinal:   true,
				})
			}
			fake.SetMessages("t1", msgs)

			state, view := buildRoot(fake, WithInitialThread("t1"))
			t.Cleanup(state.close)
			tt := ui.NewTester(view, 1000, 700.5)
			tt.SetScale(scale)

			waitFor(t, tt, func() bool { return hasText(tt, "消息-79") })
			jumpLabel := "跳到最新"

			if _, ok := tt.Find(jumpLabel); ok {
				t.Fatalf("停在底部时不应显示回到底部按钮")
			}

			tt.Scroll(ui.Point{X: 600, Y: 300}, 0, -3000)
			for i := 0; i < 5; i++ {
				tt.Frame()
			}
			if _, ok := tt.Find(jumpLabel); !ok {
				t.Fatalf("上滚后应显示回到底部按钮，当前文本: %q", tt.Texts())
			}

			if err := tt.Click(jumpLabel); err != nil {
				t.Fatalf("点击回到底部按钮失败: %v", err)
			}
			waitFor(t, tt, func() bool { return hasText(tt, "消息-79") })
			waitFor(t, tt, func() bool {
				_, ok := tt.Find(jumpLabel)
				return !ok
			})
		})
	}
}

// TestChatJumpToLatestUnreadLabel 验证离开底部后收到新消息时，回到底部胶囊显示未读条数。
func TestChatJumpToLatestUnreadLabel(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 80; i++ {
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("u%02d", i),
			Role:      "user",
			Text:      fmt.Sprintf("消息-%02d", i),
			TurnIndex: i + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", msgs)

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool { return hasText(tt, "消息-79") })
	// 上滚离开底部，这一帧记下未读基线。
	tt.Scroll(ui.Point{X: 600, Y: 300}, 0, -3000)
	for i := 0; i < 5; i++ {
		tt.Frame()
	}

	// 后端推来一条新消息后，按钮文字换成未读条数。
	fake.TriggerUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   Thread{ID: "t1", ProjectID: "p1", Title: "测试会话1"},
		Messages: []Message{{ID: "u80", Role: "user", Text: "消息-80", TurnIndex: 81, IsFinal: true}},
	})
	want := unreadJumpLabel(1)
	waitFor(t, tt, func() bool { return hasText(tt, want) })

	// 点击未读胶囊回到最新并清空未读。
	if err := tt.Click(want); err != nil {
		t.Fatalf("点击未读胶囊失败: %v", err)
	}
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if hasText(tt, want) {
		t.Fatalf("回到最新后未读胶囊应消失")
	}
}

// TestCompactSuggestionCardDismissAndCompact 验证压缩建议卡片的出现与收起。
func TestCompactSuggestionCardDismissAndCompact(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "长会话", IsRunning: true, UpdatedAt: time.Now()}},
		})
	fake.SetMessages("t1", []Message{{ID: "m1", Role: "assistant", Text: "历史回复", TurnIndex: 1, IsFinal: true}})
	fake.SetThreadUsage("t1", ThreadUsage{Turns: map[int]TokenUsage{1: {Input: 150_000, ContextWindow: 200_000}}, Total: TokenUsage{Input: 150_000, Output: 5_000}})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "上下文已用 150k")
	})

	// 点击“暂不”后卡片消失
	waitFor(t, tt, func() bool { return tt.Click("暂不") == nil })
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if hasText(tt, "上下文已用 150k") {
		t.Fatalf("忽略后卡片应消失")
	}
}

// TestCompactSuggestionCardAcceptsCompact 验证点击“压缩”会发送 /compact 命令。
func TestCompactSuggestionCardAcceptsCompact(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {{ID: "t1", ProjectID: "p1", Title: "长会话", IsRunning: true, UpdatedAt: time.Now()}},
		})
	fake.SetMessages("t1", []Message{{ID: "m1", Role: "assistant", Text: "历史回复", TurnIndex: 1, IsFinal: true}})
	fake.SetThreadUsage("t1", ThreadUsage{Turns: map[int]TokenUsage{1: {Input: 150_000, ContextWindow: 200_000}}, Total: TokenUsage{Input: 150_000}})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "上下文已用 150k")
	})
	finishUnfold(tt)

	if err := tt.Click("压缩"); err != nil {
		t.Fatalf("点击“压缩”失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return fake.SendCalls() > 0 && fake.LastSentText() == "/compact"
	})
}

// TestCompactSuggestionCardAlwaysAuto 验证“以后自动压缩”关闭询问开关并收起卡片。
func TestCompactSuggestionCardAlwaysAuto(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	setChatSettings(s, st)
	t.Cleanup(func() { setChatSettings(s, nil) })
	s.threads = []Thread{{ID: "t1"}}
	s.threadUsage = ThreadUsage{Turns: map[int]TokenUsage{1: {Input: 180_000, ContextWindow: 200_000}}}
	tt := ui.NewTester(func() { renderCompactSuggestionCard(s, "t1") }, 800, 600)
	tt.Frame()
	finishUnfold(tt)
	if err := tt.Click("以后自动压缩"); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(st.dataDir)
	if err != nil || cfg.Session.AskBeforeCompact() {
		t.Fatalf("询问开关应已关闭并落盘: %v", err)
	}
	if s.shouldOfferThreadCompact(&s.threads[0], "") {
		t.Fatal("关闭询问后不应再提示")
	}
}

// forwardCallsContain 在加锁的前提下读取假客户端的转发调用记录。
func forwardCallsContain(fake *FakeClient, threadID string) bool {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, id := range fake.ForwardCalls {
		if id == threadID {
			return true
		}
	}
	return false
}

// newForwardSuggestionFixture 构造一个上下文占用 85%（窗口 100k）的会话，
// 并关闭压缩询问，只剩转发建议卡片。
func newForwardSuggestionFixture(t *testing.T) (*FakeClient, *chatState, func()) {
	t.Helper()
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{
		ID:     "claude",
		Models: []ModelInfo{{ID: "", IsDefault: true, ContextLimit: 100_000}},
	}})
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {{
				ID:        "t1",
				ProjectID: "p1",
				Title:     "长会话",
				Provider:  "claude",
				UpdatedAt: time.Now(),
			}},
		})
	fake.SetMessages("t1", []Message{{ID: "m1", Role: "assistant", Text: "历史回复", TurnIndex: 1, IsFinal: true}})
	fake.SetThreadUsage("t1", ThreadUsage{
		Turns: map[int]TokenUsage{0: {Input: 85_000}},
		Total: TokenUsage{Input: 85_000},
	})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	st := &SettingsState{cfg: config.Defaults()}
	ask := false
	st.cfg.Session.AskCompactBeforeResume = &ask
	setChatSettings(state, st)
	t.Cleanup(func() { setChatSettings(state, nil) })
	return fake, state, view
}

// TestForwardSuggestionCardDismiss 验证上下文占用达 80% 时出现转发建议，点“不用了”后本会话不再提示。
func TestForwardSuggestionCardDismiss(t *testing.T) {
	_, state, view := newForwardSuggestionFixture(t)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "上下文已用 85%，可以转发到新会话继续。")
	})

	if err := tt.Click("不用了"); err != nil {
		t.Fatalf("点击“不用了”失败: %v", err)
	}
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if hasText(tt, "上下文已用 85%，可以转发到新会话继续。") {
		t.Fatalf("忽略后卡片应消失")
	}
	if !forwardSuggestionDismissed(state, "t1") {
		t.Fatalf("忽略状态应记录在会话上")
	}
}

// TestForwardSuggestionCardAcceptsForward 验证点击“转发到新会话”会创建新会话。
func TestForwardSuggestionCardAcceptsForward(t *testing.T) {
	fake, state, view := newForwardSuggestionFixture(t)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "上下文已用 85%，可以转发到新会话继续。")
	})

	if err := tt.Click("转发到新会话"); err != nil {
		t.Fatalf("点击“转发到新会话”失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return forwardCallsContain(fake, "t1")
	})
	if !forwardSuggestionDismissed(state, "t1") {
		t.Fatalf("转发后应记录本会话不再提示")
	}
}

// TestCompactSuggestionCardTakesPriority 验证两张卡片的条件都满足时只出现压缩卡片。
func TestCompactSuggestionCardTakesPriority(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{
		ID:     "claude",
		Models: []ModelInfo{{ID: "", IsDefault: true, ContextLimit: 200_000}},
	}})
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{
			"p1": {{
				ID:        "t1",
				ProjectID: "p1",
				Title:     "旧会话",
				Provider:  "claude",
				UpdatedAt: time.Now().Add(-2 * time.Hour),
			}},
		})
	fake.SetMessages("t1", []Message{{ID: "m1", Role: "assistant", Text: "历史回复", TurnIndex: 1, IsFinal: true}})
	// 最新一轮占用 180k / 200k = 90%，两张卡片的阈值都满足。
	fake.SetThreadUsage("t1", ThreadUsage{
		Turns: map[int]TokenUsage{0: {Input: 180_000}},
		Total: TokenUsage{Input: 180_000},
	})

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "上下文已用 180k")
	})
	if hasText(tt, "上下文已用 90%，可以转发到新会话继续。") {
		t.Fatalf("压缩卡片显示时不应再出现转发建议卡片")
	}
}
