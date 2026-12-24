package mcodeui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const commandCardTestMultiStep = "go build ./... && go vet ./... && go test ./..."

func commandCardTestMessage(id, command, status string, age time.Duration) Message {
	input := fmt.Sprintf(`{"command":%q}`, command)
	return Message{
		ID: id, Role: "tool", ToolName: "Bash", ToolStatus: status, ToolInput: input,
		Text:      "Bash " + input + "\n输出一行",
		CreatedAt: time.Now().Add(-age).Format(time.RFC3339Nano),
	}
}

// commandCardTestActivity 造一份已有进程采样的活动状态：CPU 99%，内存 8 GB，一个 compile 进程。
func commandCardTestActivity(command string, sampled bool) *commandActivityState {
	st := &commandActivityState{command: command, previous: make(map[int]CommandProc)}
	if sampled {
		st.hasProcess = true
		st.sampleCount = 2
		st.cpu = 99
		st.history = []float64{40, 99}
		st.rss = 8 << 30
		st.lastBusyAt = time.Now()
		st.processes = []commandProcessView{{name: "compile", object: "ui", cpu: 78, rss: 8 << 30}}
	}
	return st
}

func commandCardTestState(m Message, st *commandActivityState) *chatState {
	s := newChatState(NewFakeClient())
	s.expandedTool[m.ID] = true
	s.commandActivity = map[string]*commandActivityState{m.ID: st}
	return s
}

func commandCardTestTitle(m Message) string {
	if intent := commandCardIntent(m); intent != "" {
		return intent
	}
	return commandMainStep(commandRawText(m))
}

// commandCardHover 把指针移到名为 label 的元素中心，并推进时钟让悬停动画走完。
func commandCardHover(t *testing.T, tt *ui.Tester, label string) {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("找不到 %q，当前文本 %q", label, tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	tt.Advance(DurSlow)
	tt.Frame()
}

func commandCardTextCount(tt *ui.Tester, sub string) int {
	n := 0
	for _, text := range tt.Texts() {
		if strings.Contains(text, sub) {
			n++
		}
	}
	return n
}

func TestCommandCardRunningMultiStep(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("card-multi", commandCardTestMultiStep, "running", 10*time.Second)
	s := commandCardTestState(m, commandCardTestActivity(commandCardTestMultiStep, true))
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	// 卡片标题行与胶囊共用同一个 Label，只能靠卡片独有的 CPU 仪表区分。
	if !isCommandCard(m) {
		t.Fatal("运行中的命令应渲染成卡片")
	}
	if _, ok := tt.Find("资源占用"); !ok {
		t.Fatalf("运行中的命令应渲染卡片的 CPU 仪表: %q", tt.Texts())
	}
	if n := commandCardTextCount(tt, "99%"); n != 1 {
		t.Fatalf("CPU 百分比应只出现一次，实际 %d 次: %q", n, tt.Texts())
	}
	for _, banned := range []string{"1/3", "CPU "} {
		if hasText(tt, banned) {
			t.Fatalf("卡片不应出现 %q: %q", banned, tt.Texts())
		}
	}
	for _, step := range []string{"go build ./...", "go vet ./...", "go test ./..."} {
		if !hasText(tt, step) {
			t.Fatalf("展开后应列出步骤 %q: %q", step, tt.Texts())
		}
	}
	if hasText(tt, "compile") {
		t.Fatalf("进程行只在悬停浮层里出现: %q", tt.Texts())
	}
	commandCardHover(t, tt, commandCardTestTitle(m))
	if _, ok := tt.Find("终止此命令"); !ok {
		t.Fatalf("运行中的命令应有终止按钮: %q", tt.Texts())
	}
}

func TestCommandCardBackground(t *testing.T) {
	setAppReduceMotion(t, true)
	m := backgroundTasksTestBackground("card-bg")
	s := commandCardTestState(m, commandCardTestActivity("npm run build", false))
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !hasText(tt, "后台 ·") {
		t.Fatalf("后台命令的耗时应带「后台」: %q", tt.Texts())
	}
	commandCardHover(t, tt, commandCardTestTitle(m))
	if _, ok := tt.Find("复制命令"); !ok {
		t.Fatalf("后台命令应有复制按钮: %q", tt.Texts())
	}
	if _, ok := tt.Find("终止此命令"); ok {
		t.Fatal("后台命令不应渲染终止按钮")
	}
}

func TestCommandCardExpandsWithoutOutput(t *testing.T) {
	setAppReduceMotion(t, true)
	command := "printf 'complete command'"
	m := commandCardTestMessage("card-no-output", command, "running", time.Second)
	m.Text = "Bash " + m.ToolInput
	s := commandCardTestState(m, commandCardTestActivity(command, false))
	s.expandedTool[m.ID] = false
	t.Cleanup(s.close)
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if err := tt.Click("$ " + command); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, command) })
	assertReactiveClean(t, tt, "command_activity_view")
}

func TestCommandCardBackgroundShowsLog(t *testing.T) {
	setAppReduceMotion(t, true)
	client := NewFakeClient()
	client.backgroundTaskLogText = "后台命令日志"
	client.backgroundTaskLogAvailable = true
	m := backgroundTasksTestBackground("card-background-log")
	s := commandCardTestState(m, commandCardTestActivity("npm run build", false))
	s.client = client
	s.selectedThreadID = "thread-1"
	s.expandedTool[m.ID] = false
	t.Cleanup(s.close)
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if err := tt.Click(commandCardTestTitle(m)); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "后台命令日志") })
	assertReactiveClean(t, tt, "command_activity_view")
}

func TestCommandCardGaugePopover(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("card-gauge", commandCardTestMultiStep, "running", 10*time.Second)
	st := commandCardTestActivity(commandCardTestMultiStep, true)
	s := commandCardTestState(m, st)
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	memory := formatFileSize(st.rss)
	if hasText(tt, "compile") || hasText(tt, memory) {
		t.Fatalf("未悬停时不应显示进程与内存: %q", tt.Texts())
	}
	r, ok := tt.Find("资源占用")
	if !ok {
		t.Fatalf("有进程采样时应显示 CPU 仪表: %q", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: r.X + r.W/2, Y: r.Y + r.H/2})
	waitFor(t, tt, func() bool { return hasText(tt, "compile") && hasText(tt, memory) })
	tt.MoveTo(ui.Point{X: 890, Y: 490})
	waitFor(t, tt, func() bool { return !hasText(tt, "compile") })
}

func TestCommandCardNoGaugeWithoutSample(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("card-nosample", "go test ./...", "running", 10*time.Second)
	s := commandCardTestState(m, commandCardTestActivity("go test ./...", false))
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if _, ok := tt.Find("资源占用"); ok {
		t.Fatalf("没有进程采样时不应显示 CPU 仪表: %q", tt.Texts())
	}
	if _, ok := tt.Find("$ go test ./..."); !ok {
		t.Fatalf("卡片标题行应能按「$ 命令」定位: %q", tt.Texts())
	}
}

func TestCommandCardUnknownStatusStaysChip(t *testing.T) {
	m := commandCardTestMessage("card-unknown", "go test ./...", "", 10*time.Second)
	if isCommandCard(m) {
		t.Fatal("状态为空且没有完成时间的命令不应是运行中卡片")
	}
	s := commandCardTestState(m, commandCardTestActivity("go test ./...", true))
	tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if _, ok := tt.Find("$ go test ./..."); !ok {
		t.Fatalf("应渲染成胶囊: %q", tt.Texts())
	}
	if _, ok := tt.Find("资源占用"); ok {
		t.Fatalf("胶囊不应有 CPU 仪表: %q", tt.Texts())
	}
	if !hasText(tt, "输出一行") {
		t.Fatalf("胶囊展开后应显示输出正文: %q", tt.Texts())
	}
}

func TestCommandCardIdleAfterSampleAnimation(t *testing.T) {
	setAppReduceMotion(t, false)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	m := commandCardTestMessage("card-anim", commandCardTestMultiStep, "running", 2*time.Second)
	s := commandCardTestState(m, commandCardTestActivity(commandCardTestMultiStep, true))
	tt := ui.NewTesterWith(func() {
		s.bindUIContext(ui.Current())
		renderSingleToolItem(s, m)
	}, 900, 500, ui.TesterOptions{Now: now})
	tt.Frame()
	s.mu.Lock()
	updateCommandActivity(s.commandActivity[m.ID], []CommandProc{
		{PID: 2, Command: "/go/compile -p ui", StartTime: now.Add(-10 * time.Second), CPUTime: 8 * time.Second, RSS: 1 << 30},
	}, now)
	s.mu.Unlock()
	s.invalidate()
	tt.Frame()
	for i := 0; i < 20; i++ {
		tt.Advance(50 * time.Millisecond)
	}
	if tt.FrameRequested() {
		t.Fatal("采样更新的动画结束后不应再请求动画帧（每秒刷新耗时的定时除外）")
	}
}

func TestCommandCardStalled(t *testing.T) {
	setAppReduceMotion(t, true)
	cases := []struct {
		name    string
		sampled bool
		want    string
	}{
		{"空闲", true, "空闲"},
		{"没有进程数据", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Unix(1000, 0)
			m := commandCardTestMessage("card-stalled-"+tc.name, "go test ./...", "running", 5*time.Minute)
			m.CreatedAt = now.Add(-5 * time.Minute).Format(time.RFC3339Nano)
			st := commandCardTestActivity("go test ./...", tc.sampled)
			st.lastBusyAt = now.Add(-2 * time.Minute)
			s := commandCardTestState(m, st)
			t.Cleanup(s.close)
			s.toolRunIdle = map[string]toolRunIdleState{m.ID: {textLen: len(m.Text), changedAt: now.Add(-2 * time.Minute)}}
			tt := ui.NewTesterWith(func() { renderSingleToolItem(s, m) }, 900, 500, ui.TesterOptions{Now: now})
			for i := 0; i < 3; i++ {
				tt.Frame()
			}
			if got := hasText(tt, "空闲"); got != (tc.want != "") {
				t.Fatalf("长时间无输出时空闲提示 = %v，期望 %q: %q", got, tc.want, tt.Texts())
			}
		})
	}
}

// TestCommandCardProcessLine 验证收起且没有输出时露出当前进程，有输出时仍露最新输出。
func TestCommandCardProcessLine(t *testing.T) {
	setAppReduceMotion(t, true)
	for _, tc := range []struct{ name, output, want, banned string }{
		{"没有输出", "", "compile ui", "输出一行"},
		{"有输出", "\n输出一行", "输出一行", "compile ui"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := commandCardTestMessage("card-process-"+tc.name, "go test ./...", "running", 10*time.Second)
			m.Text = "Bash " + m.ToolInput + tc.output
			s := commandCardTestState(m, commandCardTestActivity("go test ./...", true))
			s.expandedTool[m.ID] = false
			tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 900, 500)
			for range 3 {
				tt.Frame()
			}
			if !hasText(tt, tc.want) || hasText(tt, tc.banned) {
				t.Fatalf("应显示 %q 且不显示 %q: %q", tc.want, tc.banned, tt.Texts())
			}
			assertReactiveClean(t, tt, "command_activity")
		})
	}
}

func TestCommandCardIntentIgnoresCommandText(t *testing.T) {
	for _, tc := range []struct{ title, want string }{
		{"git status", ""},
		{"bash: git status", ""},
		{"Check git status", "Check git status"},
	} {
		m := commandCardTestMessage("", "git status", "running", time.Second)
		m.ToolTitle = tc.title
		if got := commandCardIntent(m); got != tc.want {
			t.Errorf("commandCardIntent(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}

func TestCommandCardBadgeHasNoStepsOrCPU(t *testing.T) {
	m := commandCardTestMessage("card-badge", commandCardTestMultiStep, "running", time.Second)
	s := commandCardTestState(m, commandCardTestActivity(commandCardTestMultiStep, true))
	var badge string
	var stalled bool
	tt := ui.NewTester(func() { badge, stalled = s.runningCommandBadge(ui.Current(), m) }, 400, 200)
	tt.Frame()
	if stalled || badge == "" || strings.Contains(badge, "CPU") || strings.Contains(badge, "/3") {
		t.Fatalf("badge = %q, stalled = %v", badge, stalled)
	}
}

func TestCommandCardBarHeightQuantized(t *testing.T) {
	for _, tc := range []struct {
		value, peak float64
		full, want  float32
	}{
		{0, 100, 12, 1},
		{50, 100, 12, 6},
		{99, 100, 12, 12},
		{340, 340, 12, 12},
		{33, 100, 12, 4},
	} {
		got := commandGaugeBarHeight(tc.value, tc.peak, tc.full)
		if got != tc.want {
			t.Errorf("commandGaugeBarHeight(%v, %v, %v) = %v, want %v", tc.value, tc.peak, tc.full, got, tc.want)
		}
	}
}

// TestCommandCardTitleNotRuneTruncated 验证命令卡片标题走 toolChipFullTitle 时不按字符数截断，
// 而胶囊用的 toolChipShortTitle 仍保持原有的 40/48 字符截断行为。
func TestCommandCardTitleNotRuneTruncated(t *testing.T) {
	longDesc := "Build, vet and test all touched Go packages across the repository"
	descMsg := Message{
		ID:         "card-title-desc",
		Role:       "tool",
		ToolName:   "Bash",
		ToolStatus: "running",
		ToolInput:  fmt.Sprintf(`{"command":"go test ./...","description":%q}`, longDesc),
	}
	verb, target, _ := toolCallTitle(descMsg)
	if got := toolChipFullTitle(descMsg, verb, target); got != longDesc || strings.Contains(got, "…") {
		t.Fatalf("toolChipFullTitle(desc) = %q, want %q without ellipsis", got, longDesc)
	}
	if got := toolChipShortTitle(descMsg, verb, target); got != truncateRunes(longDesc, 40) || !strings.Contains(got, "…") {
		t.Fatalf("toolChipShortTitle(desc) = %q, want %q", got, truncateRunes(longDesc, 40))
	}

	longCmd := "golangci-lint run --enable-all-experimental-linters --timeout=120s"
	cmdMsg := commandCardTestMessage("card-title-cmd", longCmd, "running", time.Second)
	verb, target, _ = toolCallTitle(cmdMsg)
	if got := toolChipFullTitle(cmdMsg, verb, target); got != longCmd || strings.Contains(got, "…") {
		t.Fatalf("toolChipFullTitle(cmd) = %q, want %q without ellipsis", got, longCmd)
	}
	if got := toolChipShortTitle(cmdMsg, verb, target); got != truncateRunes(longCmd, 48) || !strings.Contains(got, "…") {
		t.Fatalf("toolChipShortTitle(cmd) = %q, want %q", got, truncateRunes(longCmd, 48))
	}
}

func TestCommandCardToolChipThemeResetDoesNotPanic(t *testing.T) {
	resetRuntimeTheme(t)
	runMsg := commandCardTestMessage("chip-theme-run", "go test ./...", "running", 2*time.Second)
	bgMsg := commandCardTestMessage("chip-theme-bg", "go test ./...", "background", 2*time.Second)
	s := commandCardTestState(runMsg, commandCardTestActivity("go test ./...", true))
	s.messages = []Message{runMsg, bgMsg}
	tt := ui.NewTester(func() {
		renderToolChip(s, runMsg, s.messages)
		renderToolChip(s, bgMsg, s.messages)
	}, 600, 200)
	tt.Frame()
	resetThemeGlobals()
}

// TestCommandCardReactiveUpdatesTitleOnLateToolTitle 验证命令卡片在 ToolTitle 晚到时响应式更新标题，
// 且不触发未追踪读或静态副作用。
func TestCommandCardReactiveUpdatesTitleOnLateToolTitle(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("card-late-title", "go test ./...", "running", time.Second)
	s := commandCardTestState(m, commandCardTestActivity("go test ./...", false))
	s.expandedTool[m.ID] = false
	t.Cleanup(s.close)

	initTitle := commandCardTestTitle(m)

	msgSig := ui.NewSignalFunc(m, messageEqual)
	tt := ui.NewTester(func() {
		renderCommandCardReactive(s, msgSig.Get, func() []Message { return []Message{msgSig.Get()} })
	}, 900, 200)
	tt.Frame()
	if !hasText(tt, initTitle) {
		t.Fatalf("初始应显示命令摘要 %q，当前文本: %q", initTitle, tt.Texts())
	}

	updated := m
	updated.ToolTitle = "运行全部测试"
	msgSig.Set(updated)
	tt.Frame()
	if !hasText(tt, "运行全部测试") {
		t.Fatalf("补发 ToolTitle 后应更新标题，当前文本: %q", tt.Texts())
	}
	assertReactiveClean(t, tt, "command_activity_view")
}

func TestCommandCardOutputFollowEndAndScrollAway(t *testing.T) {
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	makeLines := func(n int) string {
		lines := make([]string, n)
		for i := range lines {
			lines[i] = fmt.Sprintf("output-line-%02d", i+1)
		}
		return strings.Join(lines, "\n")
	}

	msgID := "cmd-follow-end"
	textSig := ui.NewSignal(makeLines(12))
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(320), style.Height(100)).Children(func() {
			renderCommandCardOutputReactive(s, msgID, textSig, true, "monospace", 60)
		})
	}, 360, 120)
	tt.Frame()

	scroll := s.toolOutputScrollStateFor(msgID)
	if scroll.MaxY() <= 0 {
		t.Fatalf("测试前滚动条应已溢出，got MaxY=%v", scroll.MaxY())
	}
	if scroll.Y() < scroll.MaxY()-1 {
		t.Fatalf("FollowEnd 初始应贴底: Y=%v MaxY=%v", scroll.Y(), scroll.MaxY())
	}

	textSig.Set(makeLines(20))
	tt.Frame()
	if scroll.Y() < scroll.MaxY()-1 {
		t.Fatalf("输出追加后应自动跟随到底部: Y=%v MaxY=%v", scroll.Y(), scroll.MaxY())
	}

	// 用户手动上滚离开底部后，追加输出不再自动拉回底部。
	scroll.ScrollTo(0, 0)
	tt.Frame()
	if scroll.Y() != 0 {
		t.Fatalf("手动滚到顶部失败: Y=%v", scroll.Y())
	}
	textSig.Set(makeLines(25))
	tt.Frame()
	if scroll.Y() >= scroll.MaxY()-10 {
		t.Fatalf("用户上滚后不应再自动追底: Y=%v MaxY=%v", scroll.Y(), scroll.MaxY())
	}
	assertReactiveClean(t, tt, "command_activity_view")
}

// TestCommandCardLifecycle 验证同一条目从运行到结束原地更新：运行中露最新一行，成功后收起，失败留最后三行。
func TestCommandCardLifecycle(t *testing.T) {
	setAppReduceMotion(t, true)
	m := commandCardTestMessage("card-life", "cd /x && go test ./...", "running", 10*time.Second)
	header := "Bash " + m.ToolInput + "\n"
	m.Text = header + "OUT-1\nOUT-2"
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	msg := ui.NewSignalFunc(m, messageEqual)
	tt := ui.NewTester(func() {
		renderCommandCardReactive(s, msg.Get, func() []Message { return []Message{msg.Get()} })
	}, 900, 400)
	tt.Frame()
	if !hasText(tt, "go test ./...") || !hasText(tt, "OUT-2") || hasText(tt, "OUT-1") {
		t.Fatalf("运行中应显示主命令与最新一行输出: %q", tt.Texts())
	}

	m.Text = header + "OUT-1\nOUT-2\nOUT-3\nOUT-4"
	msg.Set(m)
	tt.Frame()
	if !hasText(tt, "OUT-4") || hasText(tt, "OUT-2") {
		t.Fatalf("新输出应原地替换最新一行: %q", tt.Texts())
	}

	done := m
	done.ToolStatus = "completed"
	done.ToolCompletedAt = time.Now().Format(time.RFC3339Nano)
	msg.Set(done)
	tt.Frame()
	if hasText(tt, "OUT-") {
		t.Fatalf("成功后应收起输出: %q", tt.Texts())
	}
	if _, ok := tt.Find("终止此命令"); ok {
		t.Fatal("结束后不应再有终止按钮")
	}
	tt.Advance(3 * time.Second)
	if tt.FrameRequested() {
		t.Fatal("结束后的条目不应再按秒刷新")
	}

	failed := done
	failed.ToolStatus = "failed"
	failed.Text = header + "Exit code 1\nOUT-1\nOUT-2\nOUT-3\n[failed]"
	msg.Set(failed)
	tt.Frame()
	if !hasText(tt, "OUT-1") || !hasText(tt, "OUT-3") || !hasText(tt, "退出码 1") || hasText(tt, "[failed]") {
		t.Fatalf("失败应显示退出码与最后三行: %q", tt.Texts())
	}
	if err := tt.Click("go test ./..."); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !hasText(tt, "Exit code 1") || !hasText(tt, "cd /x && go test ./...") {
		t.Fatalf("点击后应展开完整命令与输出: %q", tt.Texts())
	}
	assertReactiveClean(t, tt, "command_activity_view")
}

// TestCommandCardIntentWidth 验证空间足够时意图不因命令短而被截断，空间不足时给命令留出位置。
func TestCommandCardIntentWidth(t *testing.T) {
	setAppReduceMotion(t, true)
	width := func(intent, command string) float32 {
		t.Helper()
		m := commandCardTestMessage("card-intent", command, "running", time.Second)
		m.ToolInput = fmt.Sprintf(`{"command":%q,"description":%q}`, command, intent)
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, 700, 200)
		for i := 0; i < 4; i++ {
			tt.Frame()
		}
		r, ok := tt.Find(intent)
		if !ok {
			t.Fatalf("找不到意图 %q: %q", intent, tt.Texts())
		}
		assertReactiveClean(t, tt, "command_activity_view")
		return float32(r.W)
	}
	intent := "检查中断后的残留进程、临时目录和新快照"
	short, long := width(intent, "date"), width(intent, "go test ./internal/ui -run "+strings.Repeat("Name", 60))
	if short < long-1 || short < 200 {
		t.Fatalf("短命令时意图宽 %.1f，长命令时宽 %.1f，短命令不应截断意图", short, long)
	}
	if got := width(strings.Repeat(intent, 6), "date"); got > 700*0.6 {
		t.Fatalf("超长意图宽 %.1f，应给命令留出位置", got)
	}
}

// TestCommandCardCapsule 验证命令条目与普通工具胶囊同高、宽度随内容，过长时不超出整行，运行中与结束后形态相同。
func TestCommandCardCapsule(t *testing.T) {
	setAppReduceMotion(t, true)
	const paneWidth = 700
	head := func(command, status string) ui.Rect {
		t.Helper()
		m := commandCardTestMessage("card-capsule", command, status, time.Second)
		m.Text = "Bash " + m.ToolInput
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		tt := ui.NewTester(func() { renderSingleToolItem(s, m) }, paneWidth, 200)
		for i := 0; i < 4; i++ {
			tt.Frame()
		}
		verb, target, detail := toolCallTitle(m)
		r, ok := tt.Find(toolCallRowLabel(verb, target, detail))
		if !ok {
			t.Fatalf("找不到命令胶囊 %q: %q", command, tt.Texts())
		}
		assertReactiveClean(t, tt, "command_activity_view")
		return r
	}
	short, long := head("date", "completed"), head("go test "+strings.Repeat("./internal/ui ", 40)+"-v", "completed")
	if short.H != toolChipHeight || long.H != toolChipHeight {
		t.Fatalf("命令胶囊高度应为 %.0f: short=%+v long=%+v", toolChipHeight, short, long)
	}
	if short.W >= paneWidth/2 || long.W <= short.W || long.X+long.W > paneWidth {
		t.Fatalf("宽度应随内容且不超出整行: short=%+v long=%+v", short, long)
	}
	if running := head("date", "running"); running.X != short.X || running.H != short.H || running.W >= paneWidth/2 {
		t.Fatalf("运行中应与结束后同为胶囊: running=%+v done=%+v", running, short)
	}
}
