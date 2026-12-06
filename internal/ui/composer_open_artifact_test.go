package mcodeui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/openartifact"
)

func newOpenArtifactComposerClient() *fakeOpenArtifactClient {
	fake := NewFakeClient()
	fake.SetCommands([]SlashCommand{
		{Name: "plan", Detail: "制定计划", Kind: "command"},
		{Name: "open-artifact", Detail: "创建交付物", Kind: "command"},
	})
	return &fakeOpenArtifactClient{
		FakeClient: fake,
		artifactTypes: []openartifact.ArtifactType{
			{ID: "data", Name: "Data (dashboards and reports)"},
			{ID: "slides", Name: "Slides (presentation deck)"},
			{ID: "whiteboard", Name: "Whiteboard (shared board)"},
		},
	}
}

func TestComposerOpenArtifactGrid(t *testing.T) {
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	s := newChatState(client)
	tt := composerTester(s)

	// 1. 输入 /交付物 能命中 /open-artifact 及其中文别名提示
	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	if !hasText(tt, "创建交付物（别名 /交付物）") {
		t.Fatalf("未展示创建交付物详情与别名提示，Texts=%v", tt.Texts())
	}

	// 2. 回车确认进入二级类型网格，且草稿保持原状
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	s.mu.Lock()
	inGrid := s.completionArtifactGrid
	draftInGrid := s.draft
	s.mu.Unlock()
	if !inGrid {
		t.Fatal("确认 /open-artifact 后未进入二级类型网格")
	}
	if draftInGrid != "/交付物" {
		t.Fatalf("进入网格时不应修改草稿，实际 = %q", draftInGrid)
	}
	for _, want := range []string{"看板", "幻灯片", "白板", "不指定类型，直接写需求"} {
		if !hasText(tt, want) {
			t.Fatalf("类型网格缺少 %q，Texts=%v", want, tt.Texts())
		}
	}

	// 3. Backspace 在网格内返回一级补全列表
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	s.mu.Lock()
	backToList := !s.completionArtifactGrid && s.completionKind == completionSlash
	draftAfterBack := s.draft
	s.mu.Unlock()
	if !backToList || draftAfterBack != "/交付物" {
		t.Fatalf("网格内按 Backspace 未返回一级列表: back=%v draft=%q", backToList, draftAfterBack)
	}
	if !hasText(tt, "/open-artifact") {
		t.Fatalf("返回一级列表后未重新显示 /open-artifact，Texts=%v", tt.Texts())
	}

	// 4. 再次进入网格，方向键右移选 slides 并回车插入带 Tag 的中文胶囊「幻灯片」
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if s.draft != "幻灯片 " {
		t.Fatalf("选择 slides 后草稿 = %q, want %q", s.draft, "幻灯片 ")
	}
	ranges := s.mentionRanges(style.RGB(0, 100, 200))
	if len(ranges) != 1 {
		t.Fatalf("选择 slides 后 Tag 数量 = %d, want 1", len(ranges))
	}
	wantTagLen := utf8.RuneCountInString("幻灯片")
	if ranges[0].Start != 0 || ranges[0].End != wantTagLen {
		t.Fatalf("slides Tag 区间 = %+v, want [0,%d)", ranges[0], wantTagLen)
	}
	if gotTag := s.draftText.AttributesAt(ranges[0].Start).Tag; gotTag != "open-artifact slides" {
		t.Fatalf("slides Tag 值 = %q, want %q", gotTag, "open-artifact slides")
	}

	// 5. 清空草稿重新输入 /交付物，选「不指定类型，直接写需求」得到「交付物 」
	s.clearDraftAndCompletion()
	tt.Frame()
	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if s.draft != "交付物 " {
		t.Fatalf("选择不指定类型后草稿 = %q, want %q", s.draft, "交付物 ")
	}
	ranges = s.mentionRanges(style.RGB(0, 100, 200))
	if len(ranges) != 1 || ranges[0].Start != 0 || ranges[0].End != utf8.RuneCountInString("交付物") {
		t.Fatalf("不指定类型 Tag 区间 = %+v", ranges)
	}
	if gotTag := s.draftText.AttributesAt(ranges[0].Start).Tag; gotTag != "open-artifact" {
		t.Fatalf("不指定类型 Tag 值 = %q, want %q", gotTag, "open-artifact")
	}

	// 6. 删掉尾部空格后在胶囊末尾按退格整段删除胶囊
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if s.draft != "交付物" {
		t.Fatalf("首次退格应只删掉尾部空格，实际 = %q", s.draft)
	}
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	if s.draft != "" {
		t.Fatalf("退格未整段删除交付物胶囊，实际 = %q", s.draft)
	}
	if got := s.mentionRanges(style.RGB(0, 100, 200)); len(got) != 0 {
		t.Fatalf("整段删除后不应残留 Tag: %+v", got)
	}
}

func TestComposerOpenArtifactChipExpandsOnSend(t *testing.T) {
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	s := newChatState(client)
	t.Cleanup(s.close)
	tt := composerTester(s)

	// 1. 选 slides 胶囊后接着输入描述并发送，收到展开后的命令文本且草稿清空
	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("做季度汇报")
	tt.Frame()

	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		cleared := s.draft == "" && s.sentDraft == nil && !s.sending
		s.mu.Unlock()
		return client.SendCalls() == 1 && cleared
	})
	if got := client.LastSentText(); got != "/open-artifact slides 做季度汇报" {
		t.Fatalf("发送文本 = %q, want %q", got, "/open-artifact slides 做季度汇报")
	}

	// 2. 回合结束后发送普通文本（无胶囊），发送保持原样
	s.mu.Lock()
	s.markThreadIdleLocked("t1")
	s.mu.Unlock()
	tt.Frame()

	if err := tt.Click("消息输入框"); err != nil {
		t.Fatalf("聚焦消息输入框失败: %v", err)
	}
	tt.Type("普通消息内容")
	tt.Frame()
	if err := tt.Click("发送"); err != nil {
		t.Fatalf("点击发送普通文本失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		cleared := s.draft == "" && s.sentDraft == nil && !s.sending
		s.mu.Unlock()
		return client.SendCalls() == 2 && cleared
	})
	if got := client.LastSentText(); got != "普通消息内容" {
		t.Fatalf("普通文本发送 = %q, want %q", got, "普通消息内容")
	}
}

func TestComposerOpenArtifactChipExpandsOnEnqueue(t *testing.T) {
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	s := newChatState(client)
	t.Cleanup(s.close)
	tt := composerTester(s)

	// 让会话处于运行中，经网格选 slides 并输入描述后触发排队，确认入队文本已展开胶囊。
	s.mu.Lock()
	s.markThreadRunningOptimisticallyLocked("t1")
	s.mu.Unlock()
	tt.Frame()

	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Key(0, ui.KeyRight)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	tt.Type("做季度汇报")
	tt.Frame()

	s.mu.Lock()
	draft := strings.TrimSpace(s.draft)
	s.mu.Unlock()
	s.enqueueMessage(draft)

	waitFor(t, tt, func() bool {
		client.mu.Lock()
		enqueueCount := len(client.enqueueCalls)
		client.mu.Unlock()
		s.mu.Lock()
		cleared := s.draft == "" && s.sentDraft == nil && !s.sending
		s.mu.Unlock()
		return enqueueCount == 1 && cleared
	})

	client.mu.Lock()
	got := client.enqueueCalls[0].Text
	client.mu.Unlock()
	if got != "/open-artifact slides 做季度汇报" {
		t.Fatalf("入队文本 = %q, want %q", got, "/open-artifact slides 做季度汇报")
	}
}

func TestComposerOpenArtifactGridAnimationSettles(t *testing.T) {
	t.Run("normal", func(t *testing.T) {
		setAppReduceMotion(t, false)
		s := newChatState(newOpenArtifactComposerClient())
		t.Cleanup(s.close)
		tt := composerTester(s)

		tt.Type("/交付物")
		waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		tt.Key(0, ui.KeyEnter)
		start, ok := tt.Find("看板")
		if !ok {
			t.Fatalf("进入网格后应显示类型：%v", tt.Texts())
		}
		if !tt.FrameRequested() {
			t.Fatal("进入类型网格滑入动画期间应请求下一帧")
		}

		tt.Advance(DurFast + DurBase + 50*time.Millisecond)
		tt.Frame()
		if end, ok := tt.Find("看板"); !ok || start.X <= end.X {
			t.Fatalf("类型网格应从右侧滑入：start=%+v end=%+v", start, end)
		}
		if tt.FrameRequested() {
			t.Fatal("滑入动画结束后不应继续请求下一帧")
		}

		tt.Key(0, ui.KeyEscape)
		tt.Advance(DurFast + 50*time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("看板"); ok {
			t.Fatal("Esc 后应隐藏类型网格")
		}
		if tt.FrameRequested() {
			t.Fatal("Esc 收起网格动画结束后不应继续请求下一帧")
		}
	})

	t.Run("reduceMotion", func(t *testing.T) {
		setAppReduceMotion(t, true)
		s := newChatState(newOpenArtifactComposerClient())
		t.Cleanup(s.close)
		tt := composerTester(s)

		tt.Type("/交付物")
		waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
		tt.Key(0, ui.KeyEnter)
		tt.Frame()
		if _, ok := tt.Find("看板"); !ok {
			t.Fatal("开启 reduceMotion 时应立即显示类型网格")
		}
		if tt.FrameRequested() {
			t.Fatal("开启 reduceMotion 时进入类型网格不应请求下一帧")
		}
	})
}

func TestSlashCompletionOpenArtifactFirst(t *testing.T) {
	cmds := []SlashCommand{
		{Name: "clear", Detail: "清空会话", Kind: "command"},
		{Name: "model", Detail: "切换模型", Kind: "command"},
		{Name: "compact", Detail: "压缩上下文", Kind: "command"},
		{Name: "open-artifact", Detail: "创建交付物", Kind: "command"},
	}

	items := slashCompletionItems(cmds, "")
	if len(items) == 0 {
		t.Fatal("slashCompletionItems(cmds, \"\") 返回空切片")
	}
	if items[0].Header || items[0].Label != "/open-artifact" {
		t.Fatalf("items[0] = %+v, want non-header Label /open-artifact", items[0])
	}
	if items[0].Icon != "sparkles" {
		t.Fatalf("items[0].Icon = %q, want %q", items[0].Icon, "sparkles")
	}

	openArtifactCount := 0
	for _, it := range items {
		if !it.Header && it.Label == "/open-artifact" {
			openArtifactCount++
		}
	}
	if openArtifactCount != 1 {
		t.Fatalf("open-artifact 出现次数 = %d, want 1", openArtifactCount)
	}

	clearItems := slashCompletionItems(cmds, "clear")
	if len(clearItems) == 0 || clearItems[0].Label != "/clear" {
		t.Fatalf("slashCompletionItems(cmds, \"clear\") = %+v, want first Label /clear", clearItems)
	}
}

func TestComposerOpenArtifactRecentList(t *testing.T) {
	setAppReduceMotion(t, true)
	now := time.Now()

	t.Run("caps at 5 and maps type labels", func(t *testing.T) {
		client := newOpenArtifactComposerClient()
		types := []string{"slides", "data", "whiteboard", "custom-type", "slides", "data", "whiteboard"}
		for i := 0; i < 7; i++ {
			client.listItems = append(client.listItems, openartifact.ArtifactSummary{
				ID:        fmt.Sprintf("art-%d", i+1),
				Title:     fmt.Sprintf("作品 %d", i+1),
				Type:      types[i],
				UpdatedAt: now.Add(-time.Duration(i+2) * time.Minute),
			})
		}
		s := newChatState(client)
		tt := composerTester(s)

		tt.Type("/交付物")
		waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
		tt.Key(0, ui.KeyEnter)
		waitFor(t, tt, func() bool { return hasText(tt, "最近作品") && hasText(tt, "作品 1") })

		for i := 1; i <= 5; i++ {
			if !hasText(tt, fmt.Sprintf("作品 %d", i)) {
				t.Fatalf("应渲染前 5 个作品，缺少 作品 %d，Texts=%v", i, tt.Texts())
			}
		}
		for i := 6; i <= 7; i++ {
			if hasText(tt, fmt.Sprintf("作品 %d", i)) {
				t.Fatalf("不应渲染超过 5 个作品，出现了 作品 %d，Texts=%v", i, tt.Texts())
			}
		}
		for _, want := range []string{"幻灯片", "看板", "白板", "custom-type", "2分钟前"} {
			if !hasText(tt, want) {
				t.Fatalf("最近作品列表缺少 %q，Texts=%v", want, tt.Texts())
			}
		}
	})

	t.Run("error hides recent section", func(t *testing.T) {
		client := newOpenArtifactComposerClient()
		client.listErr = errors.New("daemon unavailable")
		s := newChatState(client)
		tt := composerTester(s)

		tt.Type("/交付物")
		waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
		tt.Key(0, ui.KeyEnter)
		waitFor(t, tt, func() bool { return client.listCalls.Load() == 1 })
		tt.Frame()

		if hasText(tt, "最近作品") {
			t.Fatalf("OpenArtifactList 出错时不应渲染「最近作品」，Texts=%v", tt.Texts())
		}
		for _, want := range []string{"看板", "幻灯片", "白板"} {
			if !hasText(tt, want) {
				t.Fatalf("类型网格应保持原样，缺少 %q，Texts=%v", want, tt.Texts())
			}
		}
	})
}

func TestComposerOpenArtifactRecentClickOpensAndCloses(t *testing.T) {
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	client.listItems = []openartifact.ArtifactSummary{
		{ID: "art-1", Title: "季度汇报", Type: "slides", UpdatedAt: time.Now().Add(-5 * time.Minute)},
		{ID: "art-2", Title: "架构白板", Type: "whiteboard", UpdatedAt: time.Now().Add(-10 * time.Minute)},
	}
	s := newChatState(client)
	tt := composerTester(s)

	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return hasText(tt, "季度汇报") && hasText(tt, "架构白板") })

	if err := tt.Click("架构白板"); err != nil {
		t.Fatalf("点击最近作品行失败: %v", err)
	}
	waitFor(t, tt, func() bool { return len(client.recordedOpenCalls()) == 1 })
	calls := client.recordedOpenCalls()
	if calls[0].threadID != "t1" || calls[0].artifactID != "art-2" {
		t.Fatalf("OpenArtifactOpen 参数 = %+v, want threadID=t1 artifactID=art-2", calls[0])
	}
	s.mu.Lock()
	closed := !s.completionArtifactGrid && s.completionKind == completionNone
	draft := s.draft
	s.mu.Unlock()
	if !closed || draft != "" {
		t.Fatalf("点击后应关闭弹层并清空草稿: closed=%v draft=%q", closed, draft)
	}
}

func TestComposerOpenArtifactRecentKeyboardOpens(t *testing.T) {
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	client.listItems = []openartifact.ArtifactSummary{
		{ID: "art-1", Title: "季度汇报", Type: "slides", UpdatedAt: time.Now().Add(-5 * time.Minute)},
		{ID: "art-2", Title: "架构白板", Type: "whiteboard", UpdatedAt: time.Now().Add(-10 * time.Minute)},
	}
	client.openErr = errors.New("open boom")
	s := newChatState(client)
	tt := composerTester(s)

	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return hasText(tt, "季度汇报") })

	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyUp)
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool {
		if len(client.recordedOpenCalls()) != 1 {
			return false
		}
		s.mu.Lock()
		toast := s.toastMessage
		s.mu.Unlock()
		return strings.Contains(toast, "open boom")
	})
	calls := client.recordedOpenCalls()
	if calls[0].threadID != "t1" || calls[0].artifactID != "art-1" {
		t.Fatalf("键盘打开参数 = %+v, want threadID=t1 artifactID=art-1", calls[0])
	}
}

func TestComposerOpenArtifactRecentAnimationSettles(t *testing.T) {
	setAppReduceMotion(t, false)
	client := newOpenArtifactComposerClient()
	client.listItems = []openartifact.ArtifactSummary{
		{ID: "art-1", Title: "季度汇报", Type: "slides", UpdatedAt: time.Now().Add(-3 * time.Minute)},
	}
	s := newChatState(client)
	tt := composerTester(s)

	tt.Type("/交付物")
	waitFor(t, tt, func() bool { return hasText(tt, "/open-artifact") })
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()

	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool { return hasText(tt, "最近作品") && hasText(tt, "季度汇报") })
	tt.Advance(DurFast + DurBase + 50*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("最近作品列表出现动画结束后不应继续请求下一帧")
	}
}

func TestOpenArtifactThemeSyncDeduplicatesAndUpdates(t *testing.T) {
	resetRuntimeTheme(t)
	resetOpenArtifactThemeSyncForTest()
	t.Cleanup(resetOpenArtifactThemeSyncForTest)
	// 两个外观信号共用发布回调，隔离其他用例留下的窗口订阅。
	previousTheme, previousMotion := activeThemeSig, appReduceMotion
	activeThemeSig = ui.NewSignal(defaultResolvedTheme)
	appReduceMotion = ui.NewSignal(false)
	t.Cleanup(func() {
		activeThemeSig, appReduceMotion = previousTheme, previousMotion
	})

	client := newOpenArtifactComposerClient()
	registerOpenArtifactThemeClient(client)

	// 注册时上报一次初始主题，随后连续两次相同 (dark, accent) 不重复上报。
	initial := client.recordedThemeCalls()
	if len(initial) != 1 {
		t.Fatalf("初始注册应同步 1 次主题，实际 = %d", len(initial))
	}
	syncOpenArtifactThemeValues(false, "#123456")
	syncOpenArtifactThemeValues(false, "#123456")
	calls := client.recordedThemeCalls()
	if len(calls) != 2 || calls[1] != (openArtifactThemeCall{dark: false, accent: "#123456"}) {
		t.Fatalf("相同 (dark, accent) 连续上报两次应只调用 1 次，实际 = %+v", calls)
	}
	syncOpenArtifactThemeValues(true, "#abcdef")
	calls = client.recordedThemeCalls()
	if len(calls) != 3 || calls[2] != (openArtifactThemeCall{dark: true, accent: "#abcdef"}) {
		t.Fatalf("值变化后应再次上报，实际 = %+v", calls)
	}

	resetOpenArtifactThemeSyncForTest()
	// 模拟前一个用例留下仍订阅旧信号的深色窗口。
	oldMounted := ui.NewSignal(true)
	var oldContext *ui.Context
	oldTester := ui.NewTesterWith(func() {
		oldContext = ui.Current()
		ui.Show(oldMounted, applyAppTheme)
	}, 100, 100, ui.TesterOptions{Dark: true})
	t.Cleanup(func() {
		oldContext.Post(func() { oldMounted.Set(false) })
		oldTester.Frame()
	})
	if !themeDark.Load() {
		t.Fatal("旧窗口应为深色")
	}

	// 验证新窗口启动后通过 buildRoot 注册 client 并随系统外观变化同步。
	resetThemeGlobals()
	activeThemeSig = ui.NewSignal(defaultResolvedTheme)
	setActiveTheme(config.AppearanceConfig{
		Theme: config.ThemeSystem,
		Themes: []config.ThemeDef{
			{ID: config.ThemeLight, Base: config.ThemeLight, Colors: map[string]string{"accent": config.ThemeAccentSystem}},
			{ID: config.ThemeDark, Base: config.ThemeDark, Colors: map[string]string{"accent": config.ThemeAccentSystem}},
		},
	})
	client2 := newOpenArtifactComposerClient()
	s, view := buildRoot(client2)
	t.Cleanup(s.close)
	mounted := ui.NewSignal(true)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Show(mounted, view)
	}, 900, 600)
	t.Cleanup(func() {
		c.Post(func() { mounted.Set(false) })
		tt.Frame()
	})
	// ui.NewTester 在构造时已以默认系统外观执行首帧；重复渲染不重发。
	tt.Frame()
	tt.Frame()
	calls = client2.recordedThemeCalls()
	if len(calls) != 1 || calls[0] != (openArtifactThemeCall{dark: false, accent: "#0062cc"}) {
		t.Fatalf("启动后多帧渲染只应同步 1 次，实际 = %+v", calls)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, Accent: style.Hex("#112233")})
	tt.Frame()
	tt.Frame()
	calls = client2.recordedThemeCalls()
	if len(calls) != 2 || calls[1] != (openArtifactThemeCall{dark: false, accent: "#112233"}) {
		t.Fatalf("系统强调色变化后应同步 1 次，实际 = %+v", calls)
	}
	tt.SetDark(true)
	tt.Frame()
	calls = client2.recordedThemeCalls()
	if len(calls) != 3 || calls[2] != (openArtifactThemeCall{dark: true, accent: "#112233"}) {
		t.Fatalf("系统明暗变化后应同步新主题，实际 = %+v", calls)
	}
	tt.SetPreferences(ui.Preferences{ReduceMotion: true, Accent: style.Hex("#445566")})
	tt.Frame()
	calls = client2.recordedThemeCalls()
	if len(calls) != 4 || calls[3] != (openArtifactThemeCall{dark: true, accent: "#445566"}) {
		t.Fatalf("系统外观变化后应同步新主题，实际 = %+v", calls)
	}
}
