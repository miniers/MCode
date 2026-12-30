package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func buildSidebarQuickChatsFixture(t *testing.T, chats []Thread, projThreads []Thread) (*ui.Tester, *chatState) {
	t.Helper()
	testenv.TempHome(t)
	setAppReduceMotion(t, true)
	resetSidebarStateGroupLatch()
	resetSidebarHoverCardForTest()
	t.Cleanup(func() {
		resetSidebarStateGroupLatch()
		resetSidebarHoverCardForTest()
	})

	fake := NewFakeClient()
	fake.SetChatsProjectID("chats-builtin")
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "chats-builtin", Name: "内置对话"},
			{ID: "p1", Name: "普通项目", Path: "/tmp/mcode-quick-chats-p1"},
		},
		map[string][]Thread{
			"chats-builtin": chats,
			"p1":            projThreads,
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitFor(t, tt, func() bool {
		if !hasText(tt, "临时会话") || !hasText(tt, "普通项目") {
			return false
		}
		if len(chats) == 0 && len(projThreads) == 0 {
			return true
		}
		state.mu.Lock()
		gotChats := len(state.threadsByProj["chats-builtin"])
		gotProj := len(state.threadsByProj["p1"])
		state.mu.Unlock()
		return gotChats >= len(chats) && gotProj >= len(projThreads)
	})
	return tt, state
}

// TestSidebarQuickChatsTitleAndNoLegacyLabel 验证标题文字为「临时会话」、显示计数，且不再出现旧的「对话」标签。
func TestSidebarQuickChatsTitleAndNoLegacyLabel(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c1", ProjectID: "chats-builtin", Title: "闲聊一号", UpdatedAt: now},
			{ID: "c2", ProjectID: "chats-builtin", Title: "闲聊二号", UpdatedAt: now.Add(-time.Minute)},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-2 * time.Minute)},
		},
	)

	if _, ok := tt.Find("临时会话"); !ok {
		t.Fatalf("找不到「临时会话」标题: %q", tt.Texts())
	}
	if n := countExactSidebarText(tt, "对话"); n != 0 {
		t.Fatalf("不应再出现旧的「对话」段标签: got %d, texts=%q", n, tt.Texts())
	}
	if n := countExactSidebarText(tt, "(2)"); n != 1 {
		t.Fatalf("临时会话段应显示顶层会话计数 (2): got %d, texts=%q", n, tt.Texts())
	}
}

// TestSidebarQuickChatsAddButtonsAlwaysVisible 验证「临时会话」与项目标题行的两个「+」在未悬停时也可见且尺寸一致。
func TestSidebarQuickChatsAddButtonsAlwaysVisible(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c1", ProjectID: "chats-builtin", Title: "闲聊一号", UpdatedAt: now},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-time.Minute)},
		},
	)

	// 将指针移到远离侧栏的区域，确认未悬停状态下两个「+」仍直接绘制可见。
	tt.MoveTo(ui.Point{X: 900, Y: 600})
	tt.Frame()

	chatsAdd, ok := tt.Find("新建对话")
	if !ok {
		t.Fatalf("找不到「新建对话」按钮: %q", tt.Texts())
	}
	projAdd, ok := tt.Find("在此项目中新建会话")
	if !ok {
		t.Fatalf("找不到「在此项目中新建会话」按钮: %q", tt.Texts())
	}
	if chatsAdd.W != ControlMD || chatsAdd.H != ControlMD {
		t.Fatalf("临时会话「+」尺寸应为 ControlMD(%v): got %+v", ControlMD, chatsAdd)
	}
	if projAdd.W != ControlMD || projAdd.H != ControlMD {
		t.Fatalf("项目行「+」尺寸应为 ControlMD(%v): got %+v", ControlMD, projAdd)
	}

	img := tt.Image()
	if d := rectMaxChannelDelta(t, img, chatsAdd); d <= 10 {
		t.Fatalf("未悬停时临时会话「+」应可见，像素差=%d", d)
	}
	if d := rectMaxChannelDelta(t, img, projAdd); d <= 10 {
		t.Fatalf("未悬停时项目行「+」应可见，像素差=%d", d)
	}
}

// TestSidebarQuickChatsCollapseAndSearchExpand 验证点击标题行折叠/展开「临时会话」，
// 且输入搜索词时折叠态也能展示命中的会话。
func TestSidebarQuickChatsCollapseAndSearchExpand(t *testing.T) {
	now := time.Now()
	tt, state := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c1", ProjectID: "chats-builtin", Title: "闲聊一号", UpdatedAt: now},
			{ID: "c2", ProjectID: "chats-builtin", Title: "专项排查", UpdatedAt: now.Add(-time.Minute)},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-2 * time.Minute)},
		},
	)

	if _, ok := tt.Find("打开会话 闲聊一号"); !ok {
		t.Fatalf("初始展开态应显示闲聊一号: %q", tt.Texts())
	}

	// 点击标题行折叠，段内会话不再渲染，标题行与计数仍保留。
	if err := tt.Click("收起临时会话"); err != nil {
		t.Fatalf("点击收起临时会话失败: %v", err)
	}
	tt.Frame()

	state.mu.Lock()
	collapsed := state.collapsedProj["chats-builtin"]
	state.mu.Unlock()
	if !collapsed {
		t.Fatal("点击「临时会话」标题行后应写入 collapsedProj[chatsProjID]")
	}
	if _, ok := tt.Find("展开临时会话"); !ok {
		t.Fatalf("折叠后标题行标签应切为「展开临时会话」: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 闲聊一号"); ok {
		t.Fatalf("折叠后不应渲染段内会话「闲聊一号」: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 专项排查"); ok {
		t.Fatalf("折叠后不应渲染段内会话「专项排查」: %q", tt.Texts())
	}

	// 搜索时折叠态也展开并展示命中会话，且不改写折叠状态。
	setSidebarSearchQuery(state, "专项")
	state.invalidate()
	tt.Frame()

	if _, ok := tt.Find("打开会话 专项排查"); !ok {
		t.Fatalf("搜索时折叠态也应展示命中的「专项排查」: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 闲聊一号"); ok {
		t.Fatalf("搜索未命中的「闲聊一号」不应显示: %q", tt.Texts())
	}

	// 清空搜索恢复折叠；再次点击标题行恢复展开。
	setSidebarSearchQuery(state, "")
	state.invalidate()
	tt.Frame()
	if _, ok := tt.Find("打开会话 专项排查"); ok {
		t.Fatalf("清空搜索后应恢复折叠态: %q", tt.Texts())
	}

	if err := tt.Click("展开临时会话"); err != nil {
		t.Fatalf("点击展开临时会话失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("打开会话 闲聊一号"); !ok {
		t.Fatalf("再次点击标题行后应恢复显示「闲聊一号」: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 专项排查"); !ok {
		t.Fatalf("再次点击标题行后应恢复显示「专项排查」: %q", tt.Texts())
	}
}

// TestSidebarQuickChatsThreadTextLeftAlignedWithProject 验证临时会话段内会话行与项目内会话行文字左缘对齐。
func TestSidebarQuickChatsThreadTextLeftAlignedWithProject(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c1", ProjectID: "chats-builtin", Title: "闲聊对齐", UpdatedAt: now},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目对齐", UpdatedAt: now.Add(-time.Minute)},
		},
	)

	chatRow, ok := tt.Find("打开会话 闲聊对齐")
	if !ok {
		t.Fatalf("找不到「打开会话 闲聊对齐」: %q", tt.Texts())
	}
	projRow, ok := tt.Find("打开会话 项目对齐")
	if !ok {
		t.Fatalf("找不到「打开会话 项目对齐」: %q", tt.Texts())
	}
	chatText, ok := tt.Find("闲聊对齐")
	if !ok {
		t.Fatalf("找不到会话标题「闲聊对齐」: %q", tt.Texts())
	}
	projText, ok := tt.Find("项目对齐")
	if !ok {
		t.Fatalf("找不到会话标题「项目对齐」: %q", tt.Texts())
	}
	headerText, ok := tt.Find("临时会话")
	if !ok {
		t.Fatalf("找不到「临时会话」标题: %q", tt.Texts())
	}

	if chatRow.X != projRow.X {
		t.Fatalf("临时会话行与项目会话行左缘应一致: chatRow=%v, projRow=%v", chatRow.X, projRow.X)
	}
	if chatText.X != projText.X {
		t.Fatalf("临时会话行与项目会话行文字左缘应一致: chatText=%v, projText=%v", chatText.X, projText.X)
	}
	if chatText.X <= headerText.X {
		t.Fatalf("段内会话文字应相对一级标题文字缩进: chatText=%v, headerText=%v", chatText.X, headerText.X)
	}
}

// TestSidebarQuickChatsHeaderVisibleWhenAllFocused 验证聚焦区开启且段内会话全都进入聚焦区时，标题行仍保留。
func TestSidebarQuickChatsHeaderVisibleWhenAllFocused(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c-wait", ProjectID: "chats-builtin", Title: "对话待处理", HasPendingRequest: true, UpdatedAt: now},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目空闲", UpdatedAt: now.Add(-time.Minute)},
		},
	)

	focusRow, ok := tt.Find("打开会话 对话待处理")
	if !ok {
		t.Fatalf("找不到聚焦区会话「对话待处理」: %q", tt.Texts())
	}
	chatsHeader, ok := tt.Find("临时会话")
	if !ok {
		t.Fatalf("会话全进聚焦区时仍应渲染「临时会话」标题行: %q", tt.Texts())
	}
	if _, ok := tt.Find("新建对话"); !ok {
		t.Fatalf("会话全进聚焦区时仍应保留「新建对话」按钮: %q", tt.Texts())
	}
	projHeader, ok := tt.Find("收起项目 普通项目")
	if !ok {
		t.Fatalf("找不到项目标题行: %q", tt.Texts())
	}
	if focusRow.Y >= chatsHeader.Y || chatsHeader.Y >= projHeader.Y {
		t.Fatalf("位置关系应为 聚焦区(%v) < 临时会话(%v) < 普通项目(%v)", focusRow.Y, chatsHeader.Y, projHeader.Y)
	}
	if n := countExactSidebarText(tt, "(0)"); n != 0 {
		t.Fatalf("段内无剩余会话时不应对外显示 (0): %q", tt.Texts())
	}
}

// TestSidebarQuickChatsHiddenWhenFilterEmpty 验证过滤非「全部」且段内无命中时，「临时会话」标题行不渲染。
func TestSidebarQuickChatsHiddenWhenFilterEmpty(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c-idle", ProjectID: "chats-builtin", Title: "闲聊空闲", UpdatedAt: now},
		},
		[]Thread{
			{ID: "t-run", ProjectID: "p1", Title: "项目运行", IsRunning: true, UpdatedAt: now.Add(-time.Minute)},
		},
	)

	if err := tt.Click("过滤对话"); err != nil {
		t.Fatalf("打开过滤菜单失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("过滤对话：运行中"); err != nil {
		t.Fatalf("选择「运行中」过滤失败: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("临时会话"); ok {
		t.Fatalf("过滤非「全部」且临时会话无命中时不应渲染标题行: %q", tt.Texts())
	}
	if _, ok := tt.Find("新建对话"); ok {
		t.Fatalf("过滤非「全部」且临时会话无命中时不应渲染新建对话按钮: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 项目运行"); !ok {
		t.Fatalf("普通项目命中的「项目运行」仍应显示: %q", tt.Texts())
	}
}

// TestSidebarQuickChatsEarlierFold 验证临时会话段默认只平铺今天与置顶会话，
// 其余收进「更早（2）」默认收起，点开后非休眠旧会话可见、已休眠会话收在子折叠行里。
func TestSidebarQuickChatsEarlierFold(t *testing.T) {
	now := time.Now()
	tt, _ := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c-today", ProjectID: "chats-builtin", Title: "今天会话", UpdatedAt: now},
			{ID: "c-3d", ProjectID: "chats-builtin", Title: "三天前会话", UpdatedAt: now.Add(-3 * 24 * time.Hour)},
			{ID: "c-pinned-old", ProjectID: "chats-builtin", Title: "置顶旧会话", Pinned: true, UpdatedAt: now.Add(-10 * 24 * time.Hour)},
			{ID: "c-dormant", ProjectID: "chats-builtin", Title: "休眠会话", Dormant: true, UpdatedAt: now.Add(-10 * 24 * time.Hour)},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-time.Minute)},
		},
	)

	if _, ok := tt.Find("打开会话 今天会话"); !ok {
		t.Fatalf("默认应可见今天会话: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 置顶旧会话"); !ok {
		t.Fatalf("默认应可见置顶旧会话: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 三天前会话"); ok {
		t.Fatalf("默认收起时不应显示三天前会话: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 休眠会话"); ok {
		t.Fatalf("默认收起时不应显示休眠会话: %q", tt.Texts())
	}
	if !hasText(tt, "更早（2）") {
		t.Fatalf("默认应显示「更早（2）」折叠行: %q", tt.Texts())
	}

	if err := tt.Click("展开更早的临时会话"); err != nil {
		t.Fatalf("点击展开更早的临时会话失败: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("打开会话 三天前会话"); !ok {
		t.Fatalf("展开更早后应显示三天前会话: %q", tt.Texts())
	}
	if !hasText(tt, "已休眠会话") || !hasText(tt, "1") {
		t.Fatalf("展开更早后应显示已休眠会话底栏: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 休眠会话"); ok {
		t.Fatalf("未展开已休眠子折叠行时不应直接显示休眠会话: %q", tt.Texts())
	}

	if err := tt.Click("展开已休眠会话，共 1 条"); err != nil {
		t.Fatalf("点击展开已休眠会话失败: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("打开会话 休眠会话"); !ok {
		t.Fatalf("展开已休眠子折叠行后应显示休眠会话: %q", tt.Texts())
	}
}

// TestSidebarQuickChatsSelectedEarlierVisible 验证选中一条旧会话后，即使「更早」处于收起状态它仍可见。
func TestSidebarQuickChatsSelectedEarlierVisible(t *testing.T) {
	now := time.Now()
	tt, state := buildSidebarQuickChatsFixture(t,
		[]Thread{
			{ID: "c-today", ProjectID: "chats-builtin", Title: "今天会话", UpdatedAt: now},
			{ID: "c-old-sel", ProjectID: "chats-builtin", Title: "选中旧会话", UpdatedAt: now.Add(-3 * 24 * time.Hour)},
			{ID: "c-old-other", ProjectID: "chats-builtin", Title: "其他旧会话", UpdatedAt: now.Add(-4 * 24 * time.Hour)},
		},
		[]Thread{
			{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-time.Minute)},
		},
	)

	if err := tt.Click("展开更早的临时会话"); err != nil {
		t.Fatalf("点击展开更早失败: %v", err)
	}
	tt.Frame()
	if err := tt.Click("选中旧会话"); err != nil {
		t.Fatalf("点击选中旧会话失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return selectedThreadIDOf(state) == "c-old-sel"
	})

	if err := tt.Click("收起更早的临时会话"); err != nil {
		t.Fatalf("点击收起更早失败: %v", err)
	}
	tt.Frame()

	if _, ok := tt.Find("打开会话 选中旧会话"); !ok {
		t.Fatalf("更早收起时已选中的旧会话仍应可见: %q", tt.Texts())
	}
	if _, ok := tt.Find("打开会话 其他旧会话"); ok {
		t.Fatalf("更早收起时未选中的其他旧会话不应显示: %q", tt.Texts())
	}
}

// TestSidebarQuickChatsHeaderBulkMenu 验证「临时会话」标题行右键菜单提供整理、标已读、归档休眠会话，
// 选择归档休眠会话后调用 BulkArchive 并支持撤销。
func TestSidebarQuickChatsHeaderBulkMenu(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, true)
	resetSidebarStateGroupLatch()
	resetSidebarHoverCardForTest()
	t.Cleanup(func() {
		resetSidebarStateGroupLatch()
		resetSidebarHoverCardForTest()
	})

	now := time.Now()
	fake := NewFakeClient()
	fake.SetChatsProjectID("chats-builtin")
	fake.SetProjectsAndThreads(
		[]Project{
			{ID: "chats-builtin", Name: "内置对话"},
			{ID: "p1", Name: "普通项目", Path: "/tmp/mcode-quick-chats-bulk"},
		},
		map[string][]Thread{
			"chats-builtin": {
				{ID: "c1", ProjectID: "chats-builtin", Title: "未读临时会话", HasUnread: true, UpdatedAt: now},
				{ID: "c2", ProjectID: "chats-builtin", Title: "休眠临时会话", Dormant: true, UpdatedAt: now.Add(-10 * 24 * time.Hour)},
			},
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "项目会话", UpdatedAt: now.Add(-time.Minute)},
			},
		},
	)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})
	waitFor(t, tt, func() bool {
		return hasText(tt, "临时会话") && hasText(tt, "未读临时会话")
	})

	if err := tt.RightClick("临时会话"); err != nil {
		t.Fatalf("右键点击临时会话标题行失败: %v", err)
	}
	tt.Frame()

	menu := tt.Menu()
	for _, want := range []string{"整理会话…", "全部标记为已读", "归档休眠会话（1）"} {
		found := false
		for _, item := range menu {
			if item == want {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("临时会话标题行右键菜单应包含 %q，got: %v", want, menu)
		}
	}

	if err := tt.ChooseMenuItem("归档休眠会话（1）"); err != nil {
		t.Fatalf("选择「归档休眠会话（1）」失败: %v", err)
	}

	waitFor(t, tt, func() bool {
		calls := fake.BulkArchiveCalls()
		return len(calls) == 1 &&
			calls[0].ProjectID == "chats-builtin" &&
			hasText(tt, "已归档 1 个会话") &&
			hasText(tt, "撤销")
	})
}

// TestSidebarQuickChatsDayRollover 验证跨零点前后 currentSidebarSnapshotKey 不相等，
// 重建快照后会把昨天的未置顶会话归入 earlier。
func TestSidebarQuickChatsDayRollover(t *testing.T) {
	testenv.TempHome(t)
	day1 := time.Date(2026, 12, 1, 23, 59, 0, 0, time.Local)
	day2 := time.Date(2026, 12, 2, 0, 1, 0, 0, time.Local)

	fake := NewFakeClient()
	fake.SetChatsProjectID("chats-builtin")
	state := newChatState(fake)
	t.Cleanup(state.close)

	state.mu.Lock()
	state.projects = []Project{{ID: "chats-builtin", Name: "内置对话"}}
	state.threadsByProj = map[string][]Thread{
		"chats-builtin": {
			{ID: "c-yesterday", ProjectID: "chats-builtin", Title: "昨天会话", UpdatedAt: time.Date(2026, 12, 1, 12, 0, 0, 0, time.Local)},
			{ID: "c-pinned", ProjectID: "chats-builtin", Title: "置顶旧会话", Pinned: true, UpdatedAt: time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)},
		},
	}
	state.mu.Unlock()

	k1 := state.currentSidebarSnapshotKey(day1)
	k2 := state.currentSidebarSnapshotKey(day2)
	if k1.equal(k2) {
		t.Fatalf("跨零点前后 currentSidebarSnapshotKey 不应相等: k1=%+v k2=%+v", k1, k2)
	}

	snap1 := state.sidebarSnapshotForFrame(day1)
	if len(snap1.chatsRecentThreads) != 2 || len(snap1.chatsEarlierActiveThreads) != 0 {
		t.Fatalf("跨零点前会话应全部留在 recent: recent=%d earlierActive=%d", len(snap1.chatsRecentThreads), len(snap1.chatsEarlierActiveThreads))
	}

	beforeBuilds := sidebarSnapshotBuilds.Load()
	snap2 := state.sidebarSnapshotForFrame(day2)
	if sidebarSnapshotBuilds.Load() <= beforeBuilds {
		t.Fatal("跨零点后 sidebarSnapshotForFrame 应重建快照")
	}
	if len(snap2.chatsRecentThreads) != 1 || snap2.chatsRecentThreads[0].ID != "c-pinned" {
		t.Fatalf("跨零点后置顶旧会话应留在 recent: %+v", snap2.chatsRecentThreads)
	}
	if len(snap2.chatsEarlierActiveThreads) != 1 || snap2.chatsEarlierActiveThreads[0].ID != "c-yesterday" {
		t.Fatalf("跨零点后昨天的会话应归入 earlierActive: %+v", snap2.chatsEarlierActiveThreads)
	}
}

func TestSplitChatsThreadsByDay(t *testing.T) {
	today := time.Date(2026, 12, 2, 0, 0, 0, 0, time.Local)
	todayTime := time.Date(2026, 12, 2, 10, 0, 0, 0, time.Local)
	yesterdayTime := time.Date(2026, 12, 1, 18, 0, 0, 0, time.Local)
	oldTime := time.Date(2026, 11, 20, 12, 0, 0, 0, time.Local)

	collectIDs := func(ths []Thread) []string {
		ids := make([]string, len(ths))
		for i, th := range ths {
			ids[i] = th.ID
		}
		return ids
	}
	equalIDs := func(got, want []string) bool {
		if len(got) != len(want) {
			return false
		}
		for i := range got {
			if got[i] != want[i] {
				return false
			}
		}
		return true
	}

	cases := []struct {
		name               string
		input              []Thread
		wantRecent         []string
		wantEarlierActive  []string
		wantEarlierDormant []string
	}{
		{
			name: "覆盖今天、昨天、置顶旧会话、零值时间、已休眠与今天已休眠且保持顺序",
			input: []Thread{
				{ID: "pinned-old", Pinned: true, UpdatedAt: oldTime},
				{ID: "today-dormant", Dormant: true, UpdatedAt: todayTime},
				{ID: "today-active", UpdatedAt: todayTime},
				{ID: "zero-time"},
				{ID: "yesterday-active", UpdatedAt: yesterdayTime},
				{ID: "old-dormant", Dormant: true, UpdatedAt: oldTime},
				{ID: "old-active", UpdatedAt: oldTime},
			},
			wantRecent:         []string{"pinned-old", "today-active", "zero-time"},
			wantEarlierActive:  []string{"yesterday-active", "old-active"},
			wantEarlierDormant: []string{"today-dormant", "old-dormant"},
		},
		{
			name:               "空切片返回三组均为空",
			input:              nil,
			wantRecent:         nil,
			wantEarlierActive:  nil,
			wantEarlierDormant: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			recent, earlierActive, earlierDormant := splitChatsThreadsByDay(tc.input, today)
			gotRecent := collectIDs(recent)
			gotEarlierActive := collectIDs(earlierActive)
			gotEarlierDormant := collectIDs(earlierDormant)

			if !equalIDs(gotRecent, tc.wantRecent) {
				t.Fatalf("recent 不匹配: got=%v want=%v", gotRecent, tc.wantRecent)
			}
			if !equalIDs(gotEarlierActive, tc.wantEarlierActive) {
				t.Fatalf("earlierActive 不匹配: got=%v want=%v", gotEarlierActive, tc.wantEarlierActive)
			}
			if !equalIDs(gotEarlierDormant, tc.wantEarlierDormant) {
				t.Fatalf("earlierDormant 不匹配: got=%v want=%v", gotEarlierDormant, tc.wantEarlierDormant)
			}
		})
	}
}
