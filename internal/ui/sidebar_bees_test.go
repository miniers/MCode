package mcodeui

import (
	"bytes"
	"image"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// TestGroupThreadsByParent_ParentVisibleAndInvisible 验证父会话在列表中存在（可见）与不存在（不可见）时的分组表现。
func TestGroupThreadsByParent_ParentVisibleAndInvisible(t *testing.T) {
	now := time.Now()

	threads := []Thread{
		{ID: "lead-1", Title: "主会话 1", UpdatedAt: now.Add(-time.Minute)},
		{ID: "lead-2", Title: "主会话 2", UpdatedAt: now.Add(-2 * time.Minute)},
		// 属于 lead-1 的 bee 会话（父会话在列表中）
		{ID: "bee-1", Title: "Aspen: 子任务 1", ParentThreadID: "lead-1", IsHelper: true, UpdatedAt: now.Add(-30 * time.Second)},
		{ID: "bee-2", Title: "Birch: 子任务 2", ParentThreadID: "lead-1", IsHelper: true, UpdatedAt: now.Add(-10 * time.Second)},
		// 属于不存在父会话的孤儿 bee（父会话不在列表中）
		{ID: "bee-orphan", Title: "Cove: 孤儿任务", ParentThreadID: "missing-lead", IsHelper: true, UpdatedAt: now},
		// 普通独立会话（IsHelper 为 false，即使误填 ParentThreadID 也应保留在顶层）
		{ID: "plain-th", Title: "普通独立会话", ParentThreadID: "lead-1", IsHelper: false, UpdatedAt: now.Add(-5 * time.Minute)},
	}

	topLevel, beesByParent := GroupThreadsByParent(threads)

	// 1. 验证顶层会话数量及包含项
	// 应包含: lead-1, lead-2, bee-orphan, plain-th（共 4 个）
	if len(topLevel) != 4 {
		t.Fatalf("topLevel 长度期望 4，实际 %d: %+v", len(topLevel), topLevel)
	}

	topIDs := make(map[string]bool)
	for _, th := range topLevel {
		topIDs[th.ID] = true
	}
	for _, expectedID := range []string{"lead-1", "lead-2", "bee-orphan", "plain-th"} {
		if !topIDs[expectedID] {
			t.Errorf("topLevel 缺少预期的会话: %s", expectedID)
		}
	}
	if topIDs["bee-1"] || topIDs["bee-2"] {
		t.Errorf("找到父会话的 bee-1 或 bee-2 不应出现在 topLevel 中")
	}

	// 2. 验证 beesByParent
	lead1Bees, ok := beesByParent["lead-1"]
	if !ok || len(lead1Bees) != 2 {
		t.Fatalf("beesByParent[lead-1] 期望包含 2 个 bee，实际: %v", lead1Bees)
	}

	// 缺失父会话的 missing-lead 不应有 entry
	if orphanList, ok := beesByParent["missing-lead"]; ok && len(orphanList) > 0 {
		t.Errorf("missing-lead 不应在 beesByParent 中存在，实际: %v", orphanList)
	}
}

// TestOrderSwarmBees 验证 bee 会话排序逻辑：运行中优先，同状态下更新时间最新优先。
func TestOrderSwarmBees(t *testing.T) {
	t0 := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)

	bees := []Thread{
		{ID: "h-idle-old", Title: "Idle Old", IsRunning: false, UpdatedAt: t0.Add(-10 * time.Minute)},
		{ID: "h-running-old", Title: "Running Old", IsRunning: true, UpdatedAt: t0.Add(-5 * time.Minute)},
		{ID: "h-idle-new", Title: "Idle New", IsRunning: false, UpdatedAt: t0.Add(-1 * time.Minute)},
		{ID: "h-running-new", Title: "Running New", IsRunning: true, UpdatedAt: t0},
	}

	ordered := OrderSwarmBees(bees)
	if len(ordered) != 4 {
		t.Fatalf("ordered 长度期望 4，实际: %d", len(ordered))
	}

	// 预期顺序:
	// 1. h-running-new (运行中，最新)
	// 2. h-running-old (运行中，较旧)
	// 3. h-idle-new    (空闲，最新)
	// 4. h-idle-old    (空闲，较旧)
	expectedOrder := []string{"h-running-new", "h-running-old", "h-idle-new", "h-idle-old"}
	for i, wantID := range expectedOrder {
		if ordered[i].ID != wantID {
			t.Errorf("第 %d 个 bee 期望 %s，实际 %s", i, wantID, ordered[i].ID)
		}
	}
}

// TestBeeFoldState 验证折叠状态默认折叠、切换与重置。
func TestBeeFoldState(t *testing.T) {
	ResetBeeFolded()
	defer ResetBeeFolded()

	parentID := "lead-fold-test"

	// 未记录时默认折叠
	if !IsBeeFolded(parentID) {
		t.Errorf("默认状态期望折叠 (true)，实际为展开 (false)")
	}

	// 第一次切换变为展开
	ToggleBeeFold(parentID)
	if IsBeeFolded(parentID) {
		t.Errorf("切换后状态期望展开 (false)，实际为折叠 (true)")
	}

	// 再次切换恢复折叠
	ToggleBeeFold(parentID)
	if !IsBeeFolded(parentID) {
		t.Errorf("再次切换后期望恢复折叠 (true)")
	}

	// 手动设为展开
	SetBeeFolded(parentID, false)
	if IsBeeFolded(parentID) {
		t.Errorf("SetBeeFolded(false) 后期望为展开 (false)")
	}

	// 重置后恢复默认折叠
	ResetBeeFolded()
	if !IsBeeFolded(parentID) {
		t.Errorf("重置后期望恢复默认折叠 (true)")
	}
}

// TestExtractBeeName 验证从会话标题中提取 bee 名字。
func TestExtractBeeName(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Aspen: 子任务 1", "Aspen"},
		{"Birch：数据分析", "Birch"},
		{"  Cove : 无人区  ", "Cove"},
		{"Zephyr", "Zephyr"},
		{"", ""},
	}

	for _, tc := range cases {
		got := extractBeeName(tc.input)
		if got != tc.want {
			t.Errorf("extractBeeName(%q) = %q, 期望 %q", tc.input, got, tc.want)
		}
	}
}

// TestMapBeeStatus 验证状态映射逻辑：running、waiting_review、completed、errored、idle 以及未知状态。
func TestMapBeeStatus(t *testing.T) {
	cases := []struct {
		name      string
		status    string
		isRunning bool
		want      string
	}{
		// 1. running 状态
		{"explicit running", "running", false, "running"},
		{"uppercase RUNNING", "RUNNING", false, "running"},
		{"running with space", "  running  ", false, "running"},
		{"fallback running when empty", "", true, "running"},
		{"fallback running when unknown", "non_existent_status", true, "running"},

		// 2. completed 状态
		{"explicit completed", "completed", false, "completed"},
		{"uppercase COMPLETED", "COMPLETED", false, "completed"},
		{"titlecase Completed", "Completed", false, "completed"},

		// 3. failed 状态归一到 errored
		{"explicit failed", "failed", false, "errored"},
		{"uppercase FAILED", "FAILED", false, "errored"},
		{"titlecase Failed", "Failed", false, "errored"},

		// 4. stopped 状态归一到 idle
		{"explicit stopped", "stopped", false, "idle"},
		{"uppercase STOPPED", "STOPPED", false, "idle"},
		{"titlecase Stopped", "Stopped", false, "idle"},

		// 5. 待审查状态
		{"explicit waiting_review", "waiting_review", false, "waiting_review"},
		{"needs_human", "needs_human", false, "waiting_review"},

		// 6. 未知状态归一到 idle
		{"unknown string", "unknown", false, "idle"},
		{"idle string", "idle", false, "idle"},
		{"empty string not running", "", false, "idle"},
		{"arbitrary unknown string", "waiting_for_approval", false, "idle"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := MapBeeStatus(tc.status, tc.isRunning)
			if got != tc.want {
				t.Errorf("MapBeeStatus(%q, %v) = %q, 期望 %q", tc.status, tc.isRunning, got, tc.want)
			}
		})
	}
}

// TestMergeSwarmStateBees 验证 SwarmState 兜底合并、去重及以列表中线程为准的逻辑。
func TestMergeSwarmStateBees(t *testing.T) {
	now := time.Now()
	leadID := "lead-main"
	projID := "proj-main"

	// 准备列表中的 bee 线程（已存在于列表中）
	listBees := []Thread{
		{
			ID:             "bee-1",
			ProjectID:      projID,
			ParentThreadID: leadID,
			Title:          "Aspen: 列表中已有标题",
			IsHelper:       true,
			IsRunning:      false,
			UpdatedAt:      now.Add(-2 * time.Minute),
		},
	}

	// 准备 SwarmState 中的 bees：
	// bee-1: 列表中已有，测试去重且以列表中的线程为准（列表标题、属性优先）
	// bee-2: 刚派出（不在列表中，运行中），测试兜底合并与运行中状态
	// bee-3: 刚派出（不在列表中，已完成），测试兜底合并
	swarmBees := []SwarmBee{
		{
			ThreadID:  "bee-1",
			Name:      "Aspen",
			Task:      "来自 SwarmState 的任务描述",
			Status:    "running", // 标题等属性以列表为准，运行标记以 SwarmState 为准
			StartedAt: now.Add(-5 * time.Minute),
		},
		{
			ThreadID:  "bee-2",
			Name:      "Birch",
			Task:      "子任务 2",
			Status:    "running",
			StartedAt: now.Add(-30 * time.Second),
		},
		{
			ThreadID:  "bee-3",
			Name:      "Jesse",
			Task:      "子任务 3",
			Status:    "completed",
			StartedAt: now.Add(-10 * time.Second),
		},
	}

	merged := MergeSwarmStateBees(listBees, swarmBees, leadID, projID)

	// 验证数量：去重后应为 3 个
	if len(merged) != 3 {
		t.Fatalf("合并后长度期望 3，实际 %d: %+v", len(merged), merged)
	}

	// 验证以列表中的线程为准：bee-1 的 Title 应该是列表中的 "Aspen: 列表中已有标题"
	var found1 *Thread
	for i := range merged {
		if merged[i].ID == "bee-1" {
			found1 = &merged[i]
			break
		}
	}
	if found1 == nil {
		t.Fatalf("缺少 bee-1")
	}
	if found1.Title != "Aspen: 列表中已有标题" {
		t.Errorf("bee-1 应以列表中的线程为准，实际 Title: %q", found1.Title)
	}

	// 验证新补充的 bee-2
	var found2 *Thread
	for i := range merged {
		if merged[i].ID == "bee-2" {
			found2 = &merged[i]
			break
		}
	}
	if found2 == nil {
		t.Fatalf("缺少补充的 bee-2")
	}
	if found2.Title != "Birch" || !found2.IsRunning || found2.ParentThreadID != leadID || found2.ProjectID != projID {
		t.Errorf("bee-2 补充字段不符合预期: %+v", found2)
	}

	// 验证新补充的 bee-3：已完成的 bee 必须带有正确的 LastStatus，防止切走会话后状态回退丢失
	var found3 *Thread
	for i := range merged {
		if merged[i].ID == "bee-3" {
			found3 = &merged[i]
			break
		}
	}
	if found3 == nil {
		t.Fatalf("缺少补充的 bee-3")
	}
	if found3.LastStatus != "completed" {
		t.Errorf("bee-3 补充后应带有 LastStatus: 'completed'，实际 %q", found3.LastStatus)
	}

	// 验证排序：运行中优先（bee-2 在运行中，排在已停止/完成的 bee 前面）
	if !merged[0].IsRunning {
		t.Errorf("第一个 bee 应当是运行中的 bee，实际: %+v", merged[0])
	}

	// 测试空列表情况
	emptyMerged := MergeSwarmStateBees(nil, swarmBees, leadID, projID)
	if len(emptyMerged) != 3 {
		t.Errorf("空列表兜底合并期望 3，实际 %d", len(emptyMerged))
	}

	// 测试空 SwarmState 情况
	noneMerged := MergeSwarmStateBees(listBees, nil, leadID, projID)
	if len(noneMerged) != 1 || noneMerged[0].ID != "bee-1" {
		t.Errorf("空 SwarmState 合并结果异常: %+v", noneMerged)
	}
}

// TestFilterIdleSwarmBees 验证隐藏空闲子代理的过滤规则：运行中、等待回答、当前查看的保留，其余剔除。
func TestFilterIdleSwarmBees(t *testing.T) {
	bees := []Thread{
		{ID: "running", Title: "Aspen: 运行中", IsRunning: true},
		{ID: "done", Title: "Birch: 已完成", LastStatus: "completed"},
		{ID: "pending", Title: "Cove: 等待回答", HasPendingRequest: true},
		{ID: "failed", Title: "Grace: 失败", LastStatus: "failed"},
		{ID: "stopped", Title: "Linus: 停止", LastStatus: "stopped"},
	}

	tests := []struct {
		name    string
		bees    []Thread
		keepID  string
		wantIDs []string
		wantNil bool
	}{
		{name: "运行中保留", bees: bees[:1], wantIDs: []string{"running"}},
		{name: "已完成剔除", bees: bees[1:2], wantIDs: []string{}},
		{name: "等待回答保留", bees: bees[2:3], wantIDs: []string{"pending"}},
		{name: "keepID 命中的已完成项保留", bees: bees[1:2], keepID: "done", wantIDs: []string{"done"}},
		{name: "全部状态混合", bees: bees, keepID: "stopped", wantIDs: []string{"running", "pending", "stopped"}},
		{name: "空输入返回 nil", bees: nil, wantNil: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := FilterIdleSwarmBees(tc.bees, tc.keepID)
			if tc.wantNil {
				if got != nil {
					t.Fatalf("期望 nil，实际 %v", got)
				}
				return
			}
			if len(got) != len(tc.wantIDs) {
				t.Fatalf("期望 %d 项 %v，实际 %d 项 %+v", len(tc.wantIDs), tc.wantIDs, len(got), got)
			}
			for i, wantID := range tc.wantIDs {
				if got[i].ID != wantID {
					t.Errorf("第 %d 项期望 %s，实际 %s（应保持原顺序）", i, wantID, got[i].ID)
				}
			}
		})
	}
}

// TestBeeAvatarSettled 验证子代理头像弱化状态判定。
func TestBeeAvatarSettled(t *testing.T) {
	cases := []struct {
		name   string
		status string
		want   bool
	}{
		{name: "completed", status: swarmStatusCompleted, want: true},
		{name: "idle", status: swarmStatusIdle, want: true},
		{name: "running", status: swarmStatusRunning, want: false},
		{name: "waiting_review", status: swarmStatusWaitingReview, want: false},
		{name: "errored", status: swarmStatusErrored, want: false},
		{name: "empty", status: "", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := beeAvatarSettled(tc.status); got != tc.want {
				t.Errorf("beeAvatarSettled(%q) = %v, 期望 %v", tc.status, got, tc.want)
			}
		})
	}
}

func newFlatBeeRowSidebar(t *testing.T, threads []Thread, reduced bool) (*chatState, *ui.Tester) {
	t.Helper()
	ResetBeeFolded()
	ResetBeeShowAll()
	resetSidebarHoverCardForTest()
	t.Cleanup(func() {
		ResetBeeFolded()
		ResetBeeShowAll()
		resetSidebarHoverCardForTest()
	})

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-flat", Path: "/path/to/flat"}},
		map[string][]Thread{"p1": threads},
	)
	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)
	// buildRoot 内部加载默认设置时会刷新全局减少动效开关，必须在之后覆盖。
	setAppReduceMotion(t, reduced)
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: reduced},
	})
	waitFor(t, tt, func() bool {
		return len(threads) == 0 || hasText(tt, threads[0].Title)
	})
	return state, tt
}

// TestSidebarBeeRowDefaultFolded 验证未显式展开时，子代理头像默认收成一行摘要，行尾「+」点开后才出现头像。
func TestSidebarBeeRowDefaultFolded(t *testing.T) {
	now := time.Now()
	_, tt := newFlatBeeRowSidebar(t, []Thread{
		{ID: "lead-1", ProjectID: "p1", Title: "默认折叠主会话", UpdatedAt: now},
		{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now},
		{ID: "bee-2", ProjectID: "p1", Title: "Birch: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Second)},
	}, true)

	if _, ok := tt.Find("Aspen"); ok {
		t.Fatalf("全部已结束时折叠行不应逐枚显示 Aspen，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("+2"); !ok {
		t.Fatalf("折叠行尾应有「+2」，texts: %q", tt.Texts())
	}

	if err := tt.Click("+2"); err != nil {
		t.Fatalf("点击「+2」失败: %v", err)
	}
	tt.Frame()
	if _, ok := tt.Find("Aspen"); !ok {
		t.Fatalf("点「+」后应显示 Aspen，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Birch"); !ok {
		t.Fatalf("点「+」后应显示 Birch，texts: %q", tt.Texts())
	}
	if IsBeeFolded("lead-1") {
		t.Fatalf("点「+」后应记为展开")
	}
}

// TestSidebarBeeRowFlat 验证侧栏子代理行改为无外框缩进样式后的行为：
// (a) 子行不再渲染 bee-connector-btn-* 和 bee-container-box-* 这两个 key；
// (b) 通过新入口触发收起时，会调用 ToggleBeeFold，父行下的子行随之收起（含键盘聚焦触发）；
// (c) ReduceMotion 时运行中点阵静止，不再请求下一帧。
func TestSidebarBeeRowFlat(t *testing.T) {
	t.Run("no_connector_or_container_box", func(t *testing.T) {
		src := uiProdFileByName(t, "sidebar_bees.go").Src
		for _, oldKey := range []string{"bee-connector-btn-", "bee-container-box-"} {
			if bytes.Contains(src, []byte(oldKey)) {
				t.Fatalf("sidebar_bees.go 不应再渲染旧 key %q", oldKey)
			}
		}

		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "无外框主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 运行任务", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
			{ID: "bee-2", ProjectID: "p1", Title: "Birch: 运行任务", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now.Add(-time.Second)},
		}, true)
		SetBeeFolded("lead-1", false)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		aspenRect, ok := tt.Find("Aspen")
		if !ok {
			t.Fatalf("子行应渲染子代理头像 Aspen，texts: %q", tt.Texts())
		}
		birchRect, ok := tt.Find("Birch")
		if !ok {
			t.Fatalf("子行应渲染子代理头像 Birch，texts: %q", tt.Texts())
		}
		foldRect, ok := tt.Find("收起子会话")
		if !ok {
			t.Fatalf("展开态行尾应有「收起子会话」芯片，texts: %q", tt.Texts())
		}
		last := aspenRect
		if birchRect.X+birchRect.W > last.X+last.W || birchRect.Y > last.Y {
			last = birchRect
		}
		if foldRect.X < last.X || foldRect.X > last.X+last.W+24 {
			t.Fatalf("收起芯片应紧跟最后一个头像，foldRect=%+v, last=%+v", foldRect, last)
		}
	})

	t.Run("fold_via_new_entry_and_keyboard", func(t *testing.T) {
		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "折叠测试主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 子任务 1", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
			{ID: "bee-2", ProjectID: "p1", Title: "Birch: 子任务 2", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now.Add(-time.Second)},
		}, true)

		if !IsBeeFolded("lead-1") {
			t.Fatalf("初始状态应为折叠")
		}
		SetBeeFolded("lead-1", false)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if err := tt.Click("收起子会话"); err != nil {
			t.Fatalf("点击「收起子会话」芯片失败: %v", err)
		}
		tt.Frame()

		if !IsBeeFolded("lead-1") {
			t.Fatalf("点击「收起子会话」后应标记为折叠")
		}
		if hasText(tt, "+2") {
			t.Fatalf("运行中的子代理不应被收进「+N」，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("收起后运行中的子代理头像应保留，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Birch"); !ok {
			t.Fatalf("收起后运行中的子代理头像应保留，texts: %q", tt.Texts())
		}

		// 运行中的子代理没有可收起的数量，重新展开直接切状态，再验证「收起子会话」芯片可键盘聚焦并通过 Enter 触发收起
		SetBeeFolded("lead-1", false)
		tt.Frame()
		if IsBeeFolded("lead-1") {
			t.Fatalf("重新展开后应恢复展开状态")
		}

		for i := 0; i < 64 && !tt.Focused("收起子会话"); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("收起子会话") {
			t.Fatalf("「收起子会话」芯片应支持键盘 Tab 聚焦")
		}
		tt.Key(0, ui.KeyEnter)
		tt.Frame()

		if !IsBeeFolded("lead-1") {
			t.Fatalf("键盘触发「收起子会话」后应折叠子行")
		}
		if hasText(tt, "+2") {
			t.Fatalf("运行中的子代理不应被收进「+N」，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("键盘收起后运行中的子代理头像应保留，texts: %q", tt.Texts())
		}
	})

	t.Run("reduce_motion_glyph_static_no_pending_frame", func(t *testing.T) {
		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "减少动效主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 运行中", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
		}, true)
		SetBeeFolded("lead-1", false)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		aspenRect, ok := tt.Find("Aspen")
		if !ok {
			t.Fatalf("运行中子代理 Aspen 应可见，texts: %q", tt.Texts())
		}
		tt.MoveTo(ui.Point{X: 0, Y: 0})
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 时运行中点阵不应请求下一帧")
		}

		// 只检查子代理头像与角标所在区域（含 Right(-1)/Bottom(-1) 溢出），确保点阵本身静止。
		badgeBand := image.Rect(
			int(aspenRect.X)-2,
			int(aspenRect.Y)-2,
			int(aspenRect.X+aspenRect.W)+4,
			int(aspenRect.Y+aspenRect.H)+4,
		).Intersect(tt.Image().Bounds())
		before := cloneImage(tt.Image())
		tt.Advance(400 * time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 下推进时钟后仍不应请求下一帧")
		}
		if bandDiffers(before, tt.Image(), badgeBand) {
			t.Fatalf("ReduceMotion 时运行中点阵画面应保持静止")
		}
	})
}

// TestSidebarBeeActionChipTooltips 验证子代理操作芯片的提示规则：
// 与可见文字或无障碍标签相同的提示不设置（避免键盘聚焦时弹出同名 Tooltip 层），
// 而携带补充信息的折叠/展开芯片仍保留 Tooltip。
func TestSidebarBeeActionChipTooltips(t *testing.T) {
	t.Run("fold_chip_skips_redundant_tooltip", func(t *testing.T) {
		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "无冗余提示主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 运行任务", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
		}, true)
		SetBeeFolded("lead-1", false)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		collapseLabel := locale.T("sideBeeCollapseSub")
		if info, ok := tt.AccessNamed(collapseLabel); !ok || info.Description != "" {
			t.Fatalf("折叠芯片不应带同名 Tooltip，got ok=%v desc=%q", ok, info.Description)
		}
		for i := 0; i < 64 && !tt.Focused(collapseLabel); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused(collapseLabel) {
			t.Fatalf("折叠芯片 %q 应支持 Tab 聚焦", collapseLabel)
		}
		if tip, hasTip := tt.AccessByRole(ui.RoleTooltip, ""); hasTip {
			t.Fatalf("折叠芯片聚焦后不应弹出同名 Tooltip 层，got %+v", tip)
		}
	})

	t.Run("folded_plus_chip_keeps_tooltip", func(t *testing.T) {
		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "折叠展开提示主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now},
			{ID: "bee-2", ProjectID: "p1", Title: "Birch: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Second)},
		}, true)

		expandLabel := locale.T("sideBeeExpand")
		wantTip := locale.T("sideBeeExpandCount", "count", 2)
		if info, ok := tt.AccessNamed(expandLabel); !ok || info.Description != wantTip {
			t.Fatalf("折叠行尾 +N 芯片 Tooltip 期望 %q，got ok=%v desc=%q", wantTip, ok, info.Description)
		}
		for i := 0; i < 64 && !tt.Focused(expandLabel); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused(expandLabel) {
			t.Fatalf("折叠行尾芯片 %q 应支持 Tab 聚焦", expandLabel)
		}
		if tip, hasTip := tt.AccessByRole(ui.RoleTooltip, ""); !hasTip {
			t.Fatalf("折叠行尾芯片聚焦后应弹出 Tooltip %q，got hasTip=%v tip=%+v", wantTip, hasTip, tip)
		}
		if _, hasTipText := tt.AccessByRole(ui.RoleText, wantTip); !hasTipText {
			t.Fatalf("折叠行尾芯片 Tooltip 文案期望 %q，got texts=%q", wantTip, tt.Texts())
		}
	})

	t.Run("auto_hide_expand_chip_keeps_tooltip", func(t *testing.T) {
		now := time.Now()
		_, tt := newFlatBeeRowSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "自动隐藏展开提示主会话", UpdatedAt: now},
			{ID: "bee-run", ProjectID: "p1", Title: "Cove: 运行中", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
			{ID: "bee-idle-1", ProjectID: "p1", Title: "Aspen: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Minute)},
			{ID: "bee-idle-2", ProjectID: "p1", Title: "Birch: 已停止", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "stopped", UpdatedAt: now.Add(-2 * time.Minute)},
		}, true)
		SetBeeFolded("lead-1", false)
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		wantTip := locale.T("sideBeeShowAll")
		if info, ok := tt.AccessNamed("+2"); !ok || info.Description != wantTip {
			t.Fatalf("展开态 +N 芯片 Tooltip 期望 %q，got ok=%v desc=%q", wantTip, ok, info.Description)
		}
		for i := 0; i < 64 && !tt.Focused("+2"); i++ {
			tt.Key(0, ui.KeyTab)
		}
		if !tt.Focused("+2") {
			t.Fatalf("展开态 +2 芯片应支持 Tab 聚焦")
		}
		if tip, hasTip := tt.AccessByRole(ui.RoleTooltip, ""); !hasTip {
			t.Fatalf("展开态 +2 芯片聚焦后应弹出 Tooltip %q，got hasTip=%v tip=%+v", wantTip, hasTip, tip)
		}
		if _, hasTipText := tt.AccessByRole(ui.RoleText, wantTip); !hasTipText {
			t.Fatalf("展开态 +2 芯片 Tooltip 文案期望 %q，got texts=%q", wantTip, tt.Texts())
		}
	})
}

// TestCrossProjectBeesAttachToLeadInSnapshot 验证跨项目子代理在侧栏快照中挂载到父会话所在项目，
// 且不影响孤儿、派生会话、批量操作原始列表与筛选视图。
func TestCrossProjectBeesAttachToLeadInSnapshot(t *testing.T) {
	now := time.Now()
	lead := Thread{ID: "lead-a", ProjectID: "A", Title: "主会话 A", UpdatedAt: now.Add(-time.Minute)}
	crossBee := Thread{ID: "bee-cross", ProjectID: "B", Title: "Aspen: 跨项目子任务", ParentThreadID: "lead-a", IsHelper: true, UpdatedAt: now.Add(-30 * time.Second)}
	normalB := Thread{ID: "plain-b", ProjectID: "B", Title: "B 普通会话", UpdatedAt: now.Add(-2 * time.Minute)}
	orphanBee := Thread{ID: "bee-orphan", ProjectID: "B", Title: "Birch: 孤儿任务", ParentThreadID: "missing-lead", IsHelper: true, UpdatedAt: now.Add(-10 * time.Second)}
	forked := Thread{ID: "fork-b", ProjectID: "B", Title: "派生会话", ForkedFromThreadID: "bee-cross", UpdatedAt: now.Add(-20 * time.Second)}

	s := &chatState{
		projects: []Project{{ID: "A", Name: "项目 A"}, {ID: "B", Name: "项目 B"}},
		threadsByProj: map[string][]Thread{
			"A": {lead},
			"B": {crossBee, normalB, orphanBee, forked},
		},
		threads: []Thread{lead, crossBee, normalB, orphanBee, forked},
	}
	t.Cleanup(func() { releaseChatUIState(s) })

	hasID := func(list []Thread, id string) bool {
		for _, th := range list {
			if th.ID == id {
				return true
			}
		}
		return false
	}
	assertTopB := func(label string, list []Thread) {
		t.Helper()
		if len(list) != 3 {
			t.Fatalf("%s: projTopThreads[B] 长度期望 3，实际 %d: %+v", label, len(list), list)
		}
		if hasID(list, "bee-cross") {
			t.Fatalf("%s: projTopThreads[B] 不应包含跨项目子代理 bee-cross", label)
		}
		for _, wantID := range []string{"plain-b", "bee-orphan", "fork-b"} {
			if !hasID(list, wantID) {
				t.Fatalf("%s: projTopThreads[B] 缺少 %s", label, wantID)
			}
		}
	}

	snap := s.buildSidebarSnapshot(s.currentSidebarSnapshotKey(now), now)
	assertTopB("全量快照", snap.projTopThreads["B"])

	aBees := snap.projBeesByParent["A"]["lead-a"]
	if len(aBees) != 1 || aBees[0].ID != "bee-cross" {
		t.Fatalf("projBeesByParent[A][lead-a] 期望只含 bee-cross，实际 %+v", aBees)
	}
	if !hasID(snap.bulkThreadsByProj["B"], "bee-cross") || len(snap.bulkThreadsByProj["B"]) != 4 {
		t.Fatalf("bulkThreadsByProj[B] 应保留移动前全部会话，实际 %+v", snap.bulkThreadsByProj["B"])
	}
	origB := s.threadsByProj["B"]
	if len(origB) != 4 || origB[0].ID != "bee-cross" || origB[1].ID != "plain-b" || origB[2].ID != "bee-orphan" || origB[3].ID != "fork-b" {
		t.Fatalf("入参 s.threadsByProj[B] 不应被修改，实际 %+v", origB)
	}

	s.sidebarFilter = sidebarFilterActive24h
	filteredSnap := s.buildSidebarSnapshot(s.currentSidebarSnapshotKey(now), now)
	assertTopB("24h 筛选快照", filteredSnap.projTopThreads["B"])
	if got := filteredSnap.projBeesByParent["A"]["lead-a"]; len(got) != 1 || got[0].ID != "bee-cross" {
		t.Fatalf("24h 筛选快照中 projBeesByParent[A][lead-a] 期望只含 bee-cross，实际 %+v", got)
	}
}

// TestCrossProjectBeesRefreshReloadsBeeProject 验证 refreshBeeThreads 会同时重拉 lead 与跨项目 bee 所在项目。
func TestCrossProjectBeesRefreshReloadsBeeProject(t *testing.T) {
	now := time.Now()
	projects := []Project{{ID: "A", Name: "项目 A"}, {ID: "B", Name: "项目 B"}}
	lead := Thread{ID: "lead-a", ProjectID: "A", Title: "主会话 A", UpdatedAt: now}
	bee := Thread{ID: "bee-b", ProjectID: "B", Title: "Aspen: 跨项目子任务", ParentThreadID: "lead-a", IsHelper: true, UpdatedAt: now}

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(projects, map[string][]Thread{
		"A": {lead},
		"B": {bee},
	})

	s := newChatState(fake)
	s.projects = projects
	s.threadsByProj["A"] = []Thread{lead}
	s.threadsByProj["B"] = []Thread{bee}
	s.threads = []Thread{lead, bee}
	t.Cleanup(func() {
		resetBeeThreadsRefresh(s)
		releaseChatUIState(s)
	})

	s.refreshBeeThreads(lead.ID)

	waitThreadSync(t, "refreshBeeThreads 同时拉取项目 A 与项目 B", func() bool {
		return fake.ThreadsCalls("A") == 1 && fake.ThreadsCalls("B") == 1
	})
}
