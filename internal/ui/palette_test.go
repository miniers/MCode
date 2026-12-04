package mcodeui

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

func TestPaletteGitCommands(t *testing.T) {
	items := buildPaletteItems(newChatState(NewFakeClient()))
	for id, title := range map[string]string{"cmd-git-commit": "Git：提交", "cmd-git-push": "Git：推送", "cmd-git-pull": "Git：拉取", "cmd-git-fetch": "Git：抓取", "cmd-git-switch-branch": "Git：切换分支", "cmd-git-history": "Git：历史"} {
		item := paletteItemByID(items, id)
		if item == nil || item.title != title || item.run == nil {
			t.Errorf("命令 %s 不正确", id)
		}
	}
}

func TestPaletteCommandsAndBindings(t *testing.T) {
	setShortcutOverrides(nil)
	t.Cleanup(func() { setShortcutOverrides(nil) })
	s := newChatState(NewFakeClient())
	global := []string{"cmd-toggle-sidebar", "cmd-toggle-activity", "cmd-show-shortcuts"}
	thread := []string{"cmd-pin-thread", "cmd-archive-thread", "cmd-dormant-thread", "cmd-rename-thread"}
	items := buildPaletteItems(s)
	for _, id := range global {
		if item := paletteItemByID(items, id); item == nil || item.run == nil {
			t.Fatalf("缺少命令 %s", id)
		}
	}
	for _, id := range thread {
		if paletteItemByID(items, id) != nil {
			t.Fatalf("无选中会话时出现 %s", id)
		}
	}
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", ProjectID: "p1", Title: "会话", Pinned: true, Dormant: true}}
	items = buildPaletteItems(s)
	for _, id := range thread {
		if item := paletteItemByID(items, id); item == nil || item.run == nil {
			t.Fatalf("缺少命令 %s", id)
		}
	}
	if paletteItemByID(items, "cmd-pin-thread").title != "取消置顶会话" || paletteItemByID(items, "cmd-dormant-thread").title != "重新激活会话" {
		t.Fatal("会话动作标题错误")
	}
	paletteItemByID(items, "cmd-rename-thread").run(s)
	if !s.renameModalOpen || s.renameThreadID != "t1" || s.renameThreadTitle != "会话" {
		t.Fatal("重命名动作错误")
	}

	openPalette(s)
	getPaletteState(s).query = "显示/隐藏右栏"
	tt := ui.NewTester(func() { renderCommandPalette(s) }, 1000, 700)
	if _, ok := tt.Find(formatShortcutKeys(ui.Cmd|ui.Alt, ui.KeyB)); !ok {
		t.Fatalf("未显示默认键位：%v", tt.Texts())
	}
	setShortcutOverrides(map[string]string{"toggle-inspector": "Cmd+Shift+Y"})
	tt.Frame()
	if _, ok := tt.Find(formatShortcutKeys(ui.Cmd|ui.Shift, ui.KeyY)); !ok {
		t.Fatalf("未显示自定义键位：%v", tt.Texts())
	}
}

func TestPaletteTaskCommands(t *testing.T) {
	s := newChatState(NewFakeClient())
	var openedView string
	s.openTasksWindowFn = func(view string) { openedView = view }
	tasksWindowMu.Lock()
	old := tasksWindowState
	tasksWindowState = nil
	tasksWindowMu.Unlock()
	t.Cleanup(func() {
		tasksWindowMu.Lock()
		tasksWindowState = old
		tasksWindowMu.Unlock()
		kanbanMu.Lock()
		delete(kanbanStates, s)
		kanbanMu.Unlock()
		kanbanModalMu.Lock()
		delete(kanbanModalStates, s)
		kanbanModalMu.Unlock()
		kanbanKeyboardMu.Lock()
		delete(kanbanKeyboardStates, s)
		kanbanKeyboardMu.Unlock()
	})
	items := buildPaletteItems(s)
	for id, title := range map[string]string{"cmd-new-task": "新建任务", "cmd-new-goal": "新建目标", "cmd-toggle-kanban-view": "切换看板/列表", "cmd-tasks-attention": "待你处理"} {
		item := paletteItemByID(items, id)
		if item == nil || item.title != title || item.subtitle != "" || item.run == nil {
			t.Fatalf("命令 %s 不正确: %+v", id, item)
		}
	}
	if paletteItemsHaveID(items, "cmd-new-automation") {
		t.Fatal("没有项目时不应出现新建自动化")
	}
	ks := getKanbanState(s)
	paletteItemByID(items, "cmd-new-task").run(s)
	if !ks.showNewTask {
		t.Fatal("未打开新建任务")
	}
	paletteItemByID(items, "cmd-new-goal").run(s)
	if !ks.showNewGoal {
		t.Fatal("未打开新建目标")
	}
	ks.viewMode = config.KanbanViewKanban
	paletteItemByID(items, "cmd-toggle-kanban-view").run(s)
	if ks.viewMode != config.KanbanViewList {
		t.Fatal("未切换到列表")
	}
	paletteItemByID(items, "cmd-toggle-kanban-view").run(s)
	if ks.viewMode != config.KanbanViewKanban {
		t.Fatal("未切换到看板")
	}
	paletteItemByID(items, "cmd-tasks-attention").run(s)
	if openedView != "attention" {
		t.Fatalf("未切换到待你处理一级视图：openedView=%q", openedView)
	}
	s.projects = []Project{{ID: "p1"}}
	if !paletteItemsHaveID(buildPaletteItems(s), "cmd-new-automation") {
		t.Fatal("有项目时应出现新建自动化")
	}
}

func TestPaletteCommandTasksAttention(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	var got []taskCenterTarget
	s.openTasksWindowTargetFn = func(target taskCenterTarget) {
		got = append(got, target)
	}

	items := buildPaletteItems(s)
	cmd := paletteItemByID(items, "cmd-tasks-attention")
	if cmd == nil || cmd.run == nil {
		t.Fatal("缺少命令 cmd-tasks-attention")
	}
	cmd.run(s)
	if len(got) != 1 || got[0].Kind != "attention" {
		t.Fatalf("cmd-tasks-attention 应触发 openTasksWindowTarget 且 Kind=attention，实际 %+v", got)
	}
}

func TestPaletteFocusedTaskActions(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(func() {
		kanbanKeyboardMu.Lock()
		delete(kanbanKeyboardStates, s)
		kanbanKeyboardMu.Unlock()
		kanbanMu.Lock()
		delete(kanbanStates, s)
		kanbanMu.Unlock()
	})
	if paletteItemsHaveID(buildPaletteItems(s), "cmd-task-detail") {
		t.Fatal("没有焦点时不应出现任务动作")
	}
	kanbanKeyboardMu.Lock()
	kanbanKeyboardStates[s] = &kanbanKeyboardState{focusID: "t1", tasks: []KanbanTask{{ID: "t1", Status: "done", CanMove: true}}}
	kanbanKeyboardMu.Unlock()
	items := buildPaletteItems(s)
	for _, id := range []string{"cmd-task-detail", "cmd-task-move-todo"} {
		if !paletteItemsHaveID(items, id) {
			t.Errorf("缺少 %s", id)
		}
	}
	for _, id := range []string{"cmd-task-move-in_progress", "cmd-task-move-rejected", "cmd-task-move-done"} {
		if paletteItemsHaveID(items, id) {
			t.Errorf("不应出现 %s", id)
		}
	}
}

func TestPaletteUpdateCommands(t *testing.T) {
	items := buildPaletteItems(&chatState{})
	want := map[string]string{
		"cmd-check-update": "检查更新",
		"cmd-changelog":    "更新日志",
	}
	for _, item := range items {
		if title, ok := want[item.id]; ok && (item.title != title || item.kind != "command" || item.run == nil) {
			t.Errorf("命令 %q 的标题、类型或执行函数不正确", item.id)
		}
	}
	for _, item := range filterPaletteItems(items, "更新") {
		delete(want, item.id)
	}
	for id := range want {
		t.Errorf("搜索更新未命中命令 %q", id)
	}
}

// 测试 filterPaletteItems：空查询保持原序、前缀 > 子串 > 模糊、未匹配剔除、大小写不敏感、中文匹配。
func TestFilterPaletteItems(t *testing.T) {
	items := []paletteItem{
		{id: "1", kind: "command", title: "新建会话", subtitle: ""},
		{id: "2", kind: "command", title: "快速新建项目", subtitle: "desc"},
		{id: "3", kind: "thread", title: "新功能讨论并建议", subtitle: "proj"},
		{id: "4", kind: "command", title: "显示/隐藏改动", subtitle: "diff"},
	}

	// 1. 空查询保持原序与元素内容
	emptyRes := filterPaletteItems(items, "   ")
	if len(emptyRes) != len(items) {
		t.Fatalf("expected %d items for empty query, got %d", len(items), len(emptyRes))
	}
	for i := range items {
		if emptyRes[i].id != items[i].id {
			t.Errorf("expected item %d to have id %q, got %q", i, items[i].id, emptyRes[i].id)
		}
	}

	// 2. 中文匹配与优先级：前缀(3) > 子串(2) > 模糊子序列(1)，不匹配项丢弃
	// 针对 "新建" 查询：
	// id "1" 标题为 "新建会话" -> 前缀匹配 (得分 3)
	// id "2" 标题为 "快速新建项目" -> 子串匹配 (得分 2)
	// id "3" 标题为 "新功能讨论并建议" 包含 '新'...'建' -> 模糊子序列匹配 (得分 1)
	// id "4" "显示/隐藏改动" -> 不匹配，被剔除
	// 将初始顺序打乱传入
	reordered := []paletteItem{items[3], items[2], items[1], items[0]}
	matched := filterPaletteItems(reordered, "新建")
	if len(matched) != 3 {
		t.Fatalf("expected 3 matched items, got %d", len(matched))
	}
	if matched[0].id != "1" {
		t.Errorf("expected first item to be prefix match '1', got %q", matched[0].id)
	}
	if matched[1].id != "2" {
		t.Errorf("expected second item to be substring match '2', got %q", matched[1].id)
	}
	if matched[2].id != "3" {
		t.Errorf("expected third item to be fuzzy match '3', got %q", matched[2].id)
	}

	// 3. 英文大小写不敏感测试
	enItems := []paletteItem{
		{id: "fuzzy", kind: "thread", title: "The earliest step taken", subtitle: ""},
		{id: "sub", kind: "thread", title: "Unit Test Runner", subtitle: ""},
		{id: "prefix", kind: "thread", title: "Testing environment", subtitle: ""},
		{id: "nomatch", kind: "command", title: "Other thing", subtitle: ""},
	}
	enRes := filterPaletteItems(enItems, "tEsT")
	if len(enRes) != 3 {
		t.Fatalf("expected 3 matched items for 'tEsT', got %d", len(enRes))
	}
	if enRes[0].id != "prefix" {
		t.Errorf("expected prefix match first, got %q", enRes[0].id)
	}
	if enRes[1].id != "sub" {
		t.Errorf("expected substring match second, got %q", enRes[1].id)
	}
	if enRes[2].id != "fuzzy" {
		t.Errorf("expected fuzzy match third, got %q", enRes[2].id)
	}
}

func TestPaletteKeyboardNavigation(t *testing.T) {
	fake := NewFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{ID: "t2", ProjectID: "p1", Title: "测试会话2"})
	state := newChatState(fake)
	tt := ui.NewTester(func() {
		state.init()
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			togglePalette(state)
		})
		renderCommandPalette(state)
	}, 1000, 700)
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.threads) > 0
	})

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("测试会话")
	tt.Key(0, ui.KeyDown)
	tt.Key(0, ui.KeyEnter)
	p := getPaletteState(state)
	if p.open {
		t.Fatal("Enter did not close palette")
	}
	state.mu.Lock()
	selected := state.selectedThreadID
	state.mu.Unlock()
	if selected != "t2" {
		t.Fatalf("Down and Enter selected %q, want t2", selected)
	}

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Type("no-match-xyz")
	if !hasText(tt, "没有匹配项") {
		t.Fatal("missing empty state")
	}
	tt.Key(0, ui.KeyEscape)
	if p.open {
		t.Fatal("Escape did not close palette")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	tt.Key(ui.Cmd, ui.KeyK)
	if p.open {
		t.Fatal("Cmd+K did not toggle open modal off")
	}
}

// 测试设置面板内唤起命令面板：Cmd+K 能打开面板，选中会话后离开设置并关闭面板。
// 断言用面板与设置的状态，以及只可能来自面板的条目文本；不要用“打开自动化”“返回”这类
// 侧边栏/设置页也带无障碍标签的文字，它们会让断言恒为真。
func TestPaletteAvailableInSettings(t *testing.T) {
	fake := NewFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{ID: "t2", ProjectID: "p1", Title: "测试会话2"})
	var state *chatState
	tt := ui.NewTester(Root(fake, WithSettings(settingsTestDir(t), nil), func(s *chatState) {
		state = s
	}), 1000, 700)
	waitChatReady(t, tt)
	st := getChatSettings(state)
	if st == nil {
		t.Fatal("settings state missing")
	}
	st.Open()
	tt.Key(ui.Cmd, ui.KeyK)
	if p := getPaletteState(state); p == nil || !p.open {
		t.Fatalf("Cmd+K did not open palette in settings: %v", tt.Texts())
	}
	if !hasText(tt, "Git：本轮改动") || !st.IsOpen() {
		t.Fatalf("palette or settings is not on screen: %v", tt.Texts())
	}
	tt.Key(ui.Cmd, ui.KeyK)
	if p := getPaletteState(state); p.open || !st.IsOpen() {
		t.Fatal("Cmd+K should close the palette while keeping settings open")
	}
	tt.Key(ui.Cmd, ui.KeyK)
	if p := getPaletteState(state); !p.open || !st.IsOpen() {
		t.Fatal("Cmd+K should reopen the palette above settings")
	}
	tt.Type("测试会话2")
	tt.Key(0, ui.KeyEnter)
	if p := getPaletteState(state); p != nil && p.open {
		t.Fatal("selecting thread did not close palette")
	}
	if !st.IsOpen() {
		t.Fatal("selecting thread should keep settings open")
	}
	st.Close()
	state.mu.Lock()
	selected := state.selectedThreadID
	state.mu.Unlock()
	if selected != "t2" {
		t.Fatalf("selecting thread in settings selected %q, want t2", selected)
	}
	if hasText(tt, "Git：本轮改动") {
		t.Fatalf("palette stayed on screen: %v", tt.Texts())
	}
}

// 测试 move 在 [0, n-1] 区间内的边界夹取行为。
func TestPaletteMoveClamping(t *testing.T) {
	p := &paletteState{}
	n := 5

	p.move(-1, n)
	if p.selected != 0 {
		t.Errorf("expected selected clamped at 0, got %d", p.selected)
	}

	p.move(2, n)
	if p.selected != 2 {
		t.Errorf("expected selected 2, got %d", p.selected)
	}

	p.move(10, n)
	if p.selected != 4 {
		t.Errorf("expected selected clamped at 4 (n-1), got %d", p.selected)
	}

	p.move(-2, n)
	if p.selected != 2 {
		t.Errorf("expected selected 2, got %d", p.selected)
	}

	// n == 0 时重置为 0
	p.move(3, 0)
	if p.selected != 0 {
		t.Errorf("expected selected 0 when n=0, got %d", p.selected)
	}
}

// 测试 executePaletteSelection 执行会话条目选中目标会话并关闭面板。
func TestExecutePaletteSelection(t *testing.T) {
	fake := NewFakeClient()
	state := newChatState(fake)

	openPalette(state)
	p := getPaletteState(state)
	if !p.open {
		t.Fatalf("expected palette to be open")
	}

	targetThreadID := "thread-target-42"
	state.mu.Lock()
	state.threads = []Thread{
		{ID: targetThreadID, Title: "目标测试会话", ProjectID: "p1"},
	}
	state.mu.Unlock()

	items := buildPaletteItems(state)
	var threadItemIdx int = -1
	for idx, it := range items {
		if it.kind == "thread" && it.id == "thread-"+targetThreadID {
			threadItemIdx = idx
			break
		}
	}
	if threadItemIdx == -1 {
		t.Fatalf("thread item not found in palette items: %+v", items)
	}

	p.selected = threadItemIdx
	executePaletteSelection(state, items)

	if p.open {
		t.Errorf("expected palette to be closed after execution")
	}

	state.mu.Lock()
	selected := state.selectedThreadID
	state.mu.Unlock()

	if selected != targetThreadID {
		t.Errorf("expected selectedThreadID %q, got %q", targetThreadID, selected)
	}
}

// 测试消息搜索的触发门槛：去掉首尾空白后至少 2 个 rune 才发起搜索。
func TestShouldSearchMessages(t *testing.T) {
	cases := []struct {
		query string
		want  bool
	}{
		{"", false},
		{"   ", false},
		{" a ", false},
		{"a", false},
		{"ab", true},
		{" ab ", true},
		{"中", false},
		{"中文", true},
		{"a中", true},
	}
	for _, c := range cases {
		if got := shouldSearchMessages(c.query); got != c.want {
			t.Errorf("shouldSearchMessages(%q) = %v, want %v", c.query, got, c.want)
		}
	}
}

// 测试合成列表：过滤后的候选条目之后追加消息结果条目，结果对不上当前查询时不展示。
// 不依赖真实 client：直接把命中写进面板状态。
func TestPaletteVisibleItemsIncludesMessageHits(t *testing.T) {
	fake := NewFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{ID: "t-msg", ProjectID: "p1", Title: "来源会话"})
	state := newChatState(fake)
	state.mu.Lock()
	state.threads = []Thread{{ID: "t-msg", ProjectID: "p1", Title: "来源会话"}}
	state.mu.Unlock()

	p := getPaletteState(state)
	p.msgHits = []MessageSearchHit{
		{
			ThreadID:    "t-msg",
			ThreadTitle: "来源会话",
			ProjectID:   "p1",
			MessageID:   "m-hit-1",
			Role:        "assistant",
			Snippet:     "…关键片段在中间…",
		},
	}
	p.msgQuery = "关键片段"

	base := filterPaletteItems(buildPaletteItems(state), "关键片段")
	merged := paletteVisibleItems(state, p, "关键片段")
	if len(merged) != len(base)+1 {
		t.Fatalf("期望合成列表比基础列表多 1 条，实际 %d vs %d", len(merged), len(base))
	}
	last := merged[len(merged)-1]
	if last.kind != "message" {
		t.Fatalf("最后一条应为消息条目，实际 kind=%q", last.kind)
	}
	if last.id != "msg-m-hit-1" {
		t.Fatalf("消息条目 id 应为 msg-m-hit-1，实际 %q", last.id)
	}
	if last.title != "…关键片段在中间…" {
		t.Fatalf("消息条目标题应为片段，实际 %q", last.title)
	}
	if last.subtitle != "来源会话" {
		t.Fatalf("消息条目副标题应为会话标题，实际 %q", last.subtitle)
	}

	// 查询串变了：旧结果不展示。
	if got := len(paletteVisibleItems(state, p, "关键片")); got != len(filterPaletteItems(buildPaletteItems(state), "关键片")) {
		t.Fatalf("旧查询的结果不该展示，实际 %d 条", got)
	}

	// 点击消息条目：切到目标会话并登记一次消息跳转。
	if last.run == nil {
		t.Fatal("消息条目缺少 run")
	}
	messageJumpMu.Lock()
	delete(messageJumps, state)
	messageJumpMu.Unlock()
	last.run(state)
	state.mu.Lock()
	selected := state.selectedThreadID
	state.mu.Unlock()
	if selected != "t-msg" {
		t.Fatalf("点击消息条目后选中会话应为 t-msg，实际 %q", selected)
	}
	messageJumpMu.Lock()
	jump := messageJumps[state]
	delete(messageJumps, state)
	messageJumpMu.Unlock()
	if jump == nil || jump.threadID != "t-msg" || jump.messageID != "m-hit-1" {
		t.Fatalf("点击消息条目后应登记消息跳转，实际 %+v", jump)
	}
}

// 测试面板关闭会清空消息结果与在飞的请求。
func TestClosePaletteClearsMessageHits(t *testing.T) {
	state := newChatState(NewFakeClient())
	p := getPaletteState(state)
	p.open = true
	p.msgHits = []MessageSearchHit{{ThreadID: "t1", MessageID: "m1", Snippet: "片段"}}
	p.msgQuery = "片段"
	seq := p.msgSeq

	closePalette(state)

	if p.msgHits != nil || p.msgQuery != "" {
		t.Fatalf("关闭面板应清空消息结果，实际 hits=%v query=%q", p.msgHits, p.msgQuery)
	}
	if p.msgSeq <= seq {
		t.Fatalf("关闭面板应推进请求序号，实际 %d -> %d", seq, p.msgSeq)
	}
}

// paletteItemByID 返回给定 ID 的候选条目，找不到返回 nil。
func paletteItemByID(items []paletteItem, id string) *paletteItem {
	for i := range items {
		if items[i].id == id {
			return &items[i]
		}
	}
	return nil
}

// paletteItemsHaveID 判断候选条目里是否含给定 ID。
func paletteItemsHaveID(items []paletteItem, id string) bool {
	return paletteItemByID(items, id) != nil
}

// TestPaletteStewardEntriesHiddenWithoutClient 客户端不支持总管能力时不出现打开入口。
func TestPaletteStewardEntriesHiddenWithoutProject(t *testing.T) {
	plain := newChatState(NewFakeClient())
	if items := buildPaletteItems(plain); paletteItemsHaveID(items, "cmd-open-steward") {
		t.Fatalf("客户端不支持总管时不应出现「打开总管」，实际 %+v", items)
	}
}

// TestPaletteOpenStewardUsesNickname 「打开…」条目跟着昵称走，昵称为空时回落到「总管」。
func TestPaletteOpenStewardUsesNickname(t *testing.T) {
	fake := newStewardFakeClient("t1")
	fake.name = "小明"
	state := newChatState(fake)
	state.stewardIdentity()
	pollCondition(t, func() bool {
		nick, _ := state.stewardIdentity()
		return nick == "小明"
	}, "总管昵称异步缓存刷新")

	item := paletteItemByID(buildPaletteItems(state), "cmd-open-steward")
	if item == nil {
		t.Fatal("客户端支持总管能力时应出现「打开…」条目")
	}
	if item.title != "打开小明" {
		t.Fatalf("条目标题应为「打开小明」，实际 %q", item.title)
	}
	if matched := filterPaletteItems(buildPaletteItems(state), "总管"); !paletteItemsHaveID(matched, "cmd-open-steward") {
		t.Fatalf("搜「总管」应命中「打开小明」，实际 %+v", matched)
	}
}

// TestPaletteForwardThreadEntry 选中会话时命令面板出现「转发到新会话」，未选中时不出现。
func TestPaletteForwardThreadEntry(t *testing.T) {
	fake := NewFakeClient()
	state := newChatState(fake)
	state.mu.Lock()
	state.threads = []Thread{{ID: "t1", ProjectID: "p1", Title: "会话一"}}
	state.selectedThreadID = ""
	state.mu.Unlock()

	if items := buildPaletteItems(state); paletteItemsHaveID(items, "cmd-forward-thread") {
		t.Fatalf("未选中会话时不应出现「转发到新会话」，实际 %+v", items)
	}

	state.mu.Lock()
	state.selectedThreadID = "t1"
	state.mu.Unlock()

	items := buildPaletteItems(state)
	item := paletteItemByID(items, "cmd-forward-thread")
	if item == nil {
		t.Fatalf("选中会话时应出现「转发到新会话」，实际 %+v", items)
	}
	if item.title != "转发到新会话" {
		t.Errorf("条目标题应为「转发到新会话」，实际 %q", item.title)
	}
	if item.subtitle != "" {
		t.Errorf("条目副标题应为空，实际 %q", item.subtitle)
	}
	if item.run == nil {
		t.Fatal("条目应带执行函数")
	}
	for _, query := range []string{"转发", "继续", "新会话", "forward", "continue"} {
		if matched := filterPaletteItems(items, query); !paletteItemsHaveID(matched, "cmd-forward-thread") {
			t.Errorf("搜 %q 应命中「转发到新会话」，实际 %+v", query, matched)
		}
	}
}

// 测试命令面板页脚：左侧三个键位提示，右侧结果计数与可见结果数一致，过滤后同步更新。
func TestPaletteFooterShowsKeyHintsAndResultCount(t *testing.T) {
	fake := NewFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{ID: "t2", ProjectID: "p1", Title: "测试会话2"})
	state := newChatState(fake)
	tt := ui.NewTester(func() {
		state.init()
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			togglePalette(state)
		})
		renderCommandPalette(state)
	}, 1000, 700)

	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyK)
	waitFor(t, tt, func() bool { return hasText(tt, "esc 关闭") })

	for _, want := range []string{"↑↓ 选择", "↵ 执行", "esc 关闭"} {
		if !hasText(tt, want) {
			t.Fatalf("页脚缺少 %q，当前文本：%q", want, tt.Texts())
		}
	}
	// 「↵」必须作为独立键帽渲染出来：只在提示 Label 里出现不算，键帽本身要可见。
	if _, ok := tt.Find("↵"); !ok {
		t.Fatalf("页脚应渲染「↵」键帽，当前文本：%q", tt.Texts())
	}

	p := getPaletteState(state)
	waitFor(t, tt, func() bool {
		want := fmt.Sprintf("%d 项结果", len(paletteVisibleItems(state, p, p.query)))
		return hasText(tt, want)
	})

	// 输入查询后计数跟随可见结果变化。
	tt.Type("测试会话2")
	waitFor(t, tt, func() bool {
		items := paletteVisibleItems(state, p, p.query)
		return p.query == "测试会话2" && len(items) > 0 && hasText(tt, fmt.Sprintf("%d 项结果", len(items)))
	})
}

// 验证数据未变化时静止渲染命中缓存，会话列表变化并 invalidate 后缓存刷新。
func TestPaletteCacheRefreshesOnThreadChange(t *testing.T) {
	fake := NewFakeClient()
	state := newChatState(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(func() {
		state.init()
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			togglePalette(state)
		})
		renderCommandPalette(state)
	}, 1000, 700)

	tt.Frame()
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.projects) > 0 &&
			state.catalogAppliedSeq > 0 &&
			state.selectedThreadID != "" &&
			state.timelineLoadingThread == ""
	})

	tt.Key(ui.Cmd, ui.KeyK)
	waitFor(t, tt, func() bool { return hasText(tt, "esc 关闭") })

	before := paletteVisibleBuildCount.Load()
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	if got := paletteVisibleBuildCount.Load(); got != before {
		t.Fatalf("静止渲染多帧后缓存应命中，期望 buildCount=%d，实际 %d", before, got)
	}

	state.mu.Lock()
	state.threads = append(state.threads, Thread{ID: "t-new", ProjectID: "p1", Title: "缓存新会话"})
	state.mu.Unlock()
	state.invalidate()

	waitFor(t, tt, func() bool { return hasText(tt, "缓存新会话") })

	p := getPaletteState(state)
	cached := paletteCachedVisibleItems(state, p, p.query)
	fresh := paletteVisibleItems(state, p, p.query)
	if len(cached) != len(fresh) {
		t.Fatalf("缓存刷新后条目数 = %d，期望 %d", len(cached), len(fresh))
	}
}

type paletteSearchProbeClient struct {
	*FakeClient
	boardCalls atomic.Int32
	autoCalls  atomic.Int32
}

func (c *paletteSearchProbeClient) KanbanBoard(ctx context.Context, projectID string) (KanbanBoard, error) {
	defer c.boardCalls.Add(1)
	return c.FakeClient.KanbanBoard(ctx, projectID)
}

func (c *paletteSearchProbeClient) Automations(ctx context.Context, projectID string) ([]Automation, error) {
	defer c.autoCalls.Add(1)
	return c.FakeClient.Automations(ctx, projectID)
}

func TestPaletteSearchesTasksGoalsAndAutomations(t *testing.T) {
	probe := &paletteSearchProbeClient{FakeClient: NewFakeClient()}
	probe.SetKanbanBoard(KanbanBoard{
		Tasks: []KanbanTask{
			{
				ID:        "task-review-1",
				ProjectID: "p1",
				Title:     "代码审阅任务",
				Status:    "review",
				Column:    "review",
				Origin:    "owner",
			},
		},
		Goals: []KanbanGoal{
			{
				ID:        "goal-plan-1",
				ProjectID: "p1",
				Title:     "重构架构目标",
				Status:    "plan_review",
			},
		},
	})
	probe.SetAutomations([]Automation{
		{
			ID:            "auto-fail-1",
			ProjectID:     "p1",
			Name:          "夜间巡检自动化",
			Enabled:       true,
			Status:        "active",
			LastRunStatus: "failed",
			Origin:        "steward",
		},
	})

	state := newChatState(probe)
	t.Cleanup(state.close)

	var targets []taskCenterTarget
	state.openTasksWindowTargetFn = func(target taskCenterTarget) {
		targets = append(targets, target)
	}

	tt := ui.NewTester(func() {
		state.init()
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			togglePalette(state)
		})
		renderCommandPalette(state)
	}, 1000, 700)

	waitFor(t, tt, func() bool {
		state.mu.Lock()
		projects := len(state.projects)
		selected := state.selectedThreadID
		state.mu.Unlock()
		return projects > 0 && selected != "" && probe.boardCalls.Load() >= 1
	})

	openPaletteAndWait := func(wantText string) {
		t.Helper()
		boardBefore := probe.boardCalls.Load()
		autoBefore := probe.autoCalls.Load()
		tt.Key(ui.Cmd, ui.KeyK)
		waitFor(t, tt, func() bool {
			return probe.boardCalls.Load() >= boardBefore+1 &&
				probe.autoCalls.Load() >= autoBefore+1 &&
				hasText(tt, wantText)
		})
	}

	openPaletteAndWait("代码审阅任务")
	if _, ok := tt.Find("搜索会话、任务、自动化、项目或消息"); !ok {
		t.Fatalf("命令面板占位文案不正确：%v", tt.Texts())
	}

	boardCallsBefore := probe.boardCalls.Load()
	autoCallsBefore := probe.autoCalls.Load()

	items := buildPaletteItems(state)
	if probe.boardCalls.Load() != boardCallsBefore || probe.autoCalls.Load() != autoCallsBefore {
		t.Fatalf("buildPaletteItems 不应触发 client IO：board %d->%d, auto %d->%d",
			boardCallsBefore, probe.boardCalls.Load(), autoCallsBefore, probe.autoCalls.Load())
	}
	for _, tc := range []struct {
		query string
		want  string
	}{
		{"待审阅", "task-task-review-1"},
		{"总管", "task-task-review-1"},
		{"总管", "automation-auto-fail-1"},
		{"失败", "automation-auto-fail-1"},
		{"方案待审", "goal-goal-plan-1"},
		{"代码审阅任务", "task-task-review-1"},
		{"重构架构目标", "goal-goal-plan-1"},
		{"夜间巡检自动化", "automation-auto-fail-1"},
	} {
		matched := filterPaletteItems(items, tc.query)
		if !paletteItemsHaveID(matched, tc.want) {
			t.Errorf("搜索 %q 未命中 %s，实际：%v", tc.query, tc.want, matched)
		}
	}

	// 验证任务/目标/自动化排在会话之后、项目之前
	var threadIdx, taskIdx, goalIdx, autoIdx, projectIdx int = -1, -1, -1, -1, -1
	for i, it := range items {
		switch it.kind {
		case "thread":
			threadIdx = i
		case "task":
			if taskIdx == -1 {
				taskIdx = i
			}
		case "goal":
			if goalIdx == -1 {
				goalIdx = i
			}
		case "automation":
			if autoIdx == -1 {
				autoIdx = i
			}
		case "project":
			if projectIdx == -1 {
				projectIdx = i
			}
		}
	}
	if threadIdx != -1 && (taskIdx <= threadIdx || goalIdx <= threadIdx || autoIdx <= threadIdx) {
		t.Errorf("任务/目标/自动化应排在会话之后：thread=%d task=%d goal=%d auto=%d", threadIdx, taskIdx, goalIdx, autoIdx)
	}
	if projectIdx != -1 && (taskIdx >= projectIdx || goalIdx >= projectIdx || autoIdx >= projectIdx) {
		t.Errorf("任务/目标/自动化应排在项目之前：task=%d goal=%d auto=%d project=%d", taskIdx, goalIdx, autoIdx, projectIdx)
	}

	// 1. 回车选中任务条目
	tt.Type("代码审阅任务")
	tt.Frame()
	if !hasText(tt, "待审阅") {
		t.Fatalf("任务行应渲染状态文本「待审阅」：%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if len(targets) != 1 || targets[0] != (taskCenterTarget{
		Kind:      "task",
		ID:        "task-review-1",
		ProjectID: "p1",
		Title:     "代码审阅任务",
	}) {
		t.Fatalf("回车任务条目触发目标不匹配：%v", targets)
	}

	// 2. 回车选中目标条目
	openPaletteAndWait("重构架构目标")
	tt.Type("方案待审")
	tt.Frame()
	if !hasText(tt, "重构架构目标") {
		t.Fatalf("搜索「方案待审」应显示目标「重构架构目标」：%v", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	if len(targets) != 2 || targets[1] != (taskCenterTarget{
		Kind:      "goal",
		ID:        "goal-plan-1",
		ProjectID: "p1",
		Title:     "重构架构目标",
	}) {
		t.Fatalf("回车目标条目触发目标不匹配：%v", targets)
	}

	// 3. 点击选中自动化条目
	openPaletteAndWait("夜间巡检自动化")
	tt.Type("夜间巡检自动化")
	tt.Frame()
	if !hasText(tt, "上次失败") {
		t.Fatalf("自动化行应渲染状态文本「上次失败」：%v", tt.Texts())
	}
	if err := tt.Click("夜间巡检自动化"); err != nil {
		t.Fatalf("点击「夜间巡检自动化」失败：%v", err)
	}
	tt.Frame()
	if len(targets) != 3 || targets[2] != (taskCenterTarget{
		Kind:      "automation",
		ID:        "auto-fail-1",
		ProjectID: "p1",
		Title:     "夜间巡检自动化",
	}) {
		t.Fatalf("点击自动化条目触发目标不匹配：%v", targets)
	}

	// 连续执行 buildPaletteItems 与多帧渲染、输入过滤，断言客户端调用次数零增长。
	openPaletteAndWait("代码审阅任务")
	bCalls := probe.boardCalls.Load()
	aCalls := probe.autoCalls.Load()
	for i := 0; i < 3; i++ {
		_ = buildPaletteItems(state)
		tt.Frame()
	}
	tt.Type("总管")
	tt.Frame()
	if probe.boardCalls.Load() != bCalls || probe.autoCalls.Load() != aCalls {
		t.Fatalf("渲染或 buildPaletteItems 期间不应触发额外 client IO：board %d->%d, auto %d->%d",
			bCalls, probe.boardCalls.Load(), aCalls, probe.autoCalls.Load())
	}
}

type paletteDecisionProbeClient struct {
	*paletteSearchProbeClient
	decCalls  atomic.Int32
	decisions []StewardDecisionItem
}

func (c *paletteDecisionProbeClient) StewardOpenDecisions(_ context.Context) ([]StewardDecisionItem, error) {
	c.decCalls.Add(1)
	out := make([]StewardDecisionItem, len(c.decisions))
	copy(out, c.decisions)
	return out, nil
}

func TestPaletteSearchesStewardDecisions(t *testing.T) {
	probe := &paletteDecisionProbeClient{
		paletteSearchProbeClient: &paletteSearchProbeClient{FakeClient: NewFakeClient()},
		decisions: []StewardDecisionItem{
			{
				ID:       "D-palette-1",
				TaskID:   "task-dec-1",
				ThreadID: "steward-1",
				Question: "是否发布生产版本？",
				Status:   "open",
			},
		},
	}
	probe.SetKanbanBoard(KanbanBoard{
		Tasks: []KanbanTask{
			{
				ID:        "task-dec-1",
				ProjectID: "p1",
				Title:     "发布任务",
				Status:    "needs_you",
			},
		},
	})

	state := newChatState(probe)
	t.Cleanup(state.close)

	var targets []taskCenterTarget
	state.openTasksWindowTargetFn = func(target taskCenterTarget) {
		targets = append(targets, target)
	}

	tt := ui.NewTester(func() {
		state.init()
		ui.Shortcut(ui.Cmd, ui.KeyK, func() {
			togglePalette(state)
		})
		renderCommandPalette(state)
	}, 1000, 700)

	waitFor(t, tt, func() bool {
		state.mu.Lock()
		defer state.mu.Unlock()
		return len(state.projects) > 0
	})

	tt.Key(ui.Cmd, ui.KeyK)
	waitFor(t, tt, func() bool {
		return probe.decCalls.Load() >= 1 && hasText(tt, "是否发布生产版本？")
	})

	decCallsBefore := probe.decCalls.Load()
	boardCallsBefore := probe.boardCalls.Load()
	autoCallsBefore := probe.autoCalls.Load()

	items := buildPaletteItems(state)
	for _, query := range []string{"是否发布", "总管", "待你处理", "decision", "steward", "D-palette-1"} {
		matched := filterPaletteItems(items, query)
		if !paletteItemsHaveID(matched, "decision-D-palette-1") {
			t.Errorf("搜索 %q 未命中 decision-D-palette-1，实际：%v", query, matched)
		}
	}

	tt.Type("待你处理")
	tt.Frame()
	if !hasText(tt, "决策") || !hasText(tt, "是否发布生产版本？") {
		t.Fatalf("命令面板应展示决策标签与问题标题：%v", tt.Texts())
	}

	for i := 0; i < 3; i++ {
		_ = buildPaletteItems(state)
		tt.Frame()
	}
	if probe.decCalls.Load() != decCallsBefore || probe.boardCalls.Load() != boardCallsBefore || probe.autoCalls.Load() != autoCallsBefore {
		t.Fatalf("渲染与过滤期间不应触发额外 client IO：dec %d->%d, board %d->%d, auto %d->%d",
			decCallsBefore, probe.decCalls.Load(),
			boardCallsBefore, probe.boardCalls.Load(),
			autoCallsBefore, probe.autoCalls.Load())
	}

	tt.Key(ui.Cmd, ui.KeyK)
	tt.Key(ui.Cmd, ui.KeyK)
	waitFor(t, tt, func() bool { return hasText(tt, "是否发布生产版本？") })
	tt.Type("是否发布生产版本")
	tt.Frame()
	tt.Key(0, ui.KeyEnter)
	if len(targets) != 1 || targets[0].Kind != "decision" || targets[0].ID != "D-palette-1" || targets[0].Title != "是否发布生产版本？" {
		t.Fatalf("回车未直达决策详情：%v", targets)
	}
}
