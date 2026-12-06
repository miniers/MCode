package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

func newIdleBeesExpandSidebar(t *testing.T, threads []Thread) (*chatState, *ui.Tester) {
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
		[]Project{{ID: "p1", Name: "mcode-expand", Path: "/path/to/expand"}},
		map[string][]Thread{"p1": threads},
	)
	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	cs := getChatSettings(state)
	if cs == nil || !cs.cfg.Orchestration.AutoHidesIdleBees {
		t.Fatalf("期望默认开启 AutoHidesIdleBees，实际 settings=%+v", cs)
	}
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		return len(threads) == 0 || hasText(tt, threads[0].Title)
	})
	if len(threads) > 0 && selectedThreadIDOf(state) != threads[0].ID {
		if err := tt.Click(threads[0].Title); err != nil {
			t.Fatalf("选中父会话 %s 失败: %v", threads[0].Title, err)
		}
		waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == threads[0].ID })
	}
	return state, tt
}

// TestSidebarIdleBeesExpand 验证开启自动隐藏空闲子代理后，按父会话展开查看全部历史子代理的交互：
// (a) 全部子代理都空闲且父会话选中时直接展开全部子代理头像，支持点击子行收起入口折叠为摘要行与再次展开；
// (b) 部分运行中 + 部分空闲时在容器末尾显示 +N 按钮，点击后展示全部子代理并支持再次收起。
func TestSidebarIdleBeesExpand(t *testing.T) {
	t.Run("all_idle_hidden_expand_and_collapse", func(t *testing.T) {
		now := time.Now()
		state, tt := newIdleBeesExpandSidebar(t, []Thread{
			{ID: "lead-1", ProjectID: "p1", Title: "全空闲主会话", UpdatedAt: now},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 历史任务 1", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-2 * time.Minute)},
			{ID: "bee-2", ProjectID: "p1", Title: "Birch: 历史任务 2", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "failed", UpdatedAt: now.Add(-1 * time.Minute)},
		})

		if IsBeeShowAll("lead-1") {
			t.Fatalf("选中全空闲父会话直接展开时不应写入手动 ShowAll 状态")
		}
		SetBeeFolded("lead-1", false)
		tt.Frame()
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if hasText(tt, "2 个子代理") {
			t.Fatalf("展开后不应再显示 '2 个子代理' 摘要行，texts: %q", tt.Texts())
		}
		if !hasText(tt, "收起子会话") {
			t.Fatalf("展开后应显示「收起子会话」按钮，texts: %q", tt.Texts())
		}
		for _, txt := range tt.Texts() {
			if txt == "收起" {
				t.Fatalf("不应再显示旧「收起」按钮，texts: %q", tt.Texts())
			}
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("选中全空闲父会话后应直接显示 Aspen 头像，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Birch"); !ok {
			t.Fatalf("选中全空闲父会话后应直接显示 Birch 头像，texts: %q", tt.Texts())
		}

		// 验证展开后的历史子代理可正常点击打开，且另一个空闲子代理仍保持可见
		if err := tt.Click("Aspen"); err != nil {
			t.Fatalf("点击展开后的子代理 Aspen 失败: %v", err)
		}
		waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "bee-1" })
		if _, ok := tt.Find("Birch"); !ok {
			t.Fatalf("选中子代理 Aspen 后 Birch 仍应保持可见，texts: %q", tt.Texts())
		}

		// 切回主会话后点击收起入口可手动折叠（failed 子代理仍保留头像，completed 收进 +1），再点击可重新展开
		if err := tt.Click("全空闲主会话"); err != nil {
			t.Fatalf("切回主会话失败: %v", err)
		}
		waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "lead-1" })

		if err := tt.Click("收起子会话"); err != nil {
			t.Fatalf("点击「收起子会话」失败: %v", err)
		}
		tt.Advance(DurSlow + 50*time.Millisecond)
		tt.Frame()

		if !IsBeeFolded("lead-1") {
			t.Fatalf("点击「收起子会话」后应标记为折叠状态")
		}
		if IsBeeShowAll("lead-1") {
			t.Fatalf("点击「收起子会话」后应清除手动展开全部状态")
		}
		if _, ok := tt.Find("+1"); !ok {
			t.Fatalf("折叠后应显示「+1」，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Aspen"); ok {
			t.Fatalf("折叠后不应再显示已完成子代理 Aspen，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Birch"); !ok {
			t.Fatalf("折叠后失败子代理 Birch 仍应显示头像，texts: %q", tt.Texts())
		}

		if err := tt.Click("+1"); err != nil {
			t.Fatalf("点击「+1」重新展开失败: %v", err)
		}
		tt.Advance(DurSlow + 50*time.Millisecond)
		tt.Frame()

		if IsBeeFolded("lead-1") {
			t.Fatalf("点击「+1」后应恢复展开状态")
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("重新展开后应显示 Aspen，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Birch"); !ok {
			t.Fatalf("重新展开后应显示 Birch，texts: %q", tt.Texts())
		}
	})

	t.Run("partial_running_plus_n_expand_and_collapse", func(t *testing.T) {
		now := time.Now()
		_, tt := newIdleBeesExpandSidebar(t, []Thread{
			{ID: "lead-2", ProjectID: "p1", Title: "混合主会话", UpdatedAt: now.Add(-5 * time.Minute)},
			{ID: "bee-run", ProjectID: "p1", Title: "Cove: 运行中任务", ParentThreadID: "lead-2", IsHelper: true, IsRunning: true, UpdatedAt: now},
			{ID: "bee-idle-1", ProjectID: "p1", Title: "Aspen: 已完成任务", ParentThreadID: "lead-2", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-1 * time.Minute)},
			{ID: "bee-idle-2", ProjectID: "p1", Title: "Birch: 已停止任务", ParentThreadID: "lead-2", IsHelper: true, LastStatus: "stopped", UpdatedAt: now.Add(-2 * time.Minute)},
		})

		SetBeeFolded("lead-2", false)
		tt.Frame()
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if _, ok := tt.Find("Cove"); !ok {
			t.Fatalf("运行中子代理 Cove 应可见，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Aspen"); ok {
			t.Fatalf("未展开前空闲子代理 Aspen 应隐藏，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Birch"); ok {
			t.Fatalf("未展开前空闲子代理 Birch 应隐藏，texts: %q", tt.Texts())
		}
		if !hasText(tt, "+2") {
			t.Fatalf("部分可见且有隐藏时应显示 '+2' 展开按钮，texts: %q", tt.Texts())
		}

		if err := tt.Click("+2"); err != nil {
			t.Fatalf("点击 '+2' 展开按钮失败: %v", err)
		}
		tt.Frame()

		if !IsBeeShowAll("lead-2") {
			t.Fatalf("点击 '+2' 后应标记为手动展开全部状态")
		}
		for _, name := range []string{"Cove", "Aspen", "Birch"} {
			if _, ok := tt.Find(name); !ok {
				t.Fatalf("点击 '+2' 后应展示子代理 %s，texts: %q", name, tt.Texts())
			}
		}
		if hasText(tt, "+2") {
			t.Fatalf("全部展开后不应再显示 '+2'，texts: %q", tt.Texts())
		}
		if !hasText(tt, "收起子会话") {
			t.Fatalf("全部展开后应显示「收起子会话」按钮，texts: %q", tt.Texts())
		}

		if err := tt.Click("收起子会话"); err != nil {
			t.Fatalf("点击「收起子会话」按钮失败: %v", err)
		}
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()

		if !IsBeeFolded("lead-2") {
			t.Fatalf("点击「收起子会话」后应同时标记为折叠状态")
		}
		if IsBeeShowAll("lead-2") {
			t.Fatalf("点击「收起子会话」后应清除手动展开全部状态")
		}
		if !hasText(tt, "+2") {
			t.Fatalf("收起后应恢复 '+2' 入口，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Cove"); !ok {
			t.Fatalf("收起后运行中子代理 Cove 仍应可见，texts: %q", tt.Texts())
		}
		if _, ok := tt.Find("Aspen"); ok {
			t.Fatalf("收起后空闲子代理 Aspen 应重新隐藏，texts: %q", tt.Texts())
		}
	})
}

// TestSidebarIdleBeesHiddenUntilSelected 验证「侧边栏自动隐藏空闲子代理」开启时的完整隐藏与展开生命周期：
// (a) 未选中且子代理全部空闲时，既不显示 "2 个子代理" 也不显示子代理头像；
// (b) 点击父会话标题选中后直接展开全部子代理头像，且点击其中某个子代理后其余头像保持可见；
// (c) 选中态可点击收起入口折叠为 "2 个子代理"，再点击重新展开；
// (d) 切换到另一个会话后，原空闲父会话的子代理头像与 "2 个子代理" 自动隐藏；
// (e) 过渡结束后不再持续请求下一帧，且 ReduceMotion 下即时完成。
func TestSidebarIdleBeesHiddenUntilSelected(t *testing.T) {
	settingsDir := func(t *testing.T, reduced bool) string {
		t.Helper()
		resetRuntimeTheme(t)
		dir := settingsTestDir(t)
		cfg := config.Defaults()
		cfg.Appearance.ReduceMotion = reduced
		if err := config.Save(dir, cfg); err != nil {
			t.Fatal(err)
		}
		return dir
	}

	for _, reduced := range []bool{false, true} {
		name := "normal_motion"
		if reduced {
			name = "reduce_motion"
		}
		t.Run(name, func(t *testing.T) {
			ResetBeeFolded()
			ResetBeeShowAll()
			resetSidebarHoverCardForTest()
			t.Cleanup(func() {
				ResetBeeFolded()
				ResetBeeShowAll()
				resetSidebarHoverCardForTest()
			})

			now := time.Now()
			threads := []Thread{
				{ID: "other-1", ProjectID: "p1", Title: "另一个主会话", UpdatedAt: now},
				{ID: "lead-1", ProjectID: "p1", Title: "全空闲主会话", UpdatedAt: now.Add(-time.Minute)},
				{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 历史任务 1", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-3 * time.Minute)},
				{ID: "bee-2", ProjectID: "p1", Title: "Birch: 历史任务 2", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "failed", UpdatedAt: now.Add(-2 * time.Minute)},
			}
			fake := NewFakeClient()
			fake.SetProjectsAndThreads(
				[]Project{{ID: "p1", Name: "mcode-expand", Path: "/path/to/expand"}},
				map[string][]Thread{"p1": threads},
			)
			state, view := buildRoot(fake, WithSettings(settingsDir(t, reduced), nil))
			t.Cleanup(state.close)
			tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{
				Preferences: ui.Preferences{ReduceMotion: reduced},
			})
			waitFor(t, tt, func() bool {
				return hasText(tt, "另一个主会话") && hasText(tt, "全空闲主会话")
			})
			if selectedThreadIDOf(state) != "other-1" {
				if err := tt.Click("另一个主会话"); err != nil {
					t.Fatalf("选中 other-1 失败: %v", err)
				}
				waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "other-1" })
			}
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			if !reduced {
				tt.Advance(DurSlow + 200*time.Millisecond)
			}
			tt.Frame()

			// (a) 未选中且全部空闲：不显示 "2 个子代理" 也不显示头像
			if hasText(tt, "2 个子代理") {
				t.Fatalf("未选中全空闲父会话时不应显示 '2 个子代理'，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Aspen"); ok {
				t.Fatalf("未选中全空闲父会话时不应显示 Aspen，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Birch"); ok {
				t.Fatalf("未选中全空闲父会话时不应显示 Birch，texts: %q", tt.Texts())
			}

			// (b) 点击父会话标题选中后直接展开全部头像，且点选 Aspen 后 Birch 保持可见
			if err := tt.Click("全空闲主会话"); err != nil {
				t.Fatalf("点击全空闲主会话失败: %v", err)
			}
			waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "lead-1" })
			SetBeeFolded("lead-1", false)
			tt.Frame()
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			tt.Frame()
			tt.Advance(DurSlow + 200*time.Millisecond)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatalf("展开过渡结束后不应持续请求下一帧")
			}
			if hasText(tt, "2 个子代理") {
				t.Fatalf("展开后不应显示 '2 个子代理'，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Aspen"); !ok {
				t.Fatalf("选中父会话后应直接显示 Aspen，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Birch"); !ok {
				t.Fatalf("选中父会话后应直接显示 Birch，texts: %q", tt.Texts())
			}

			if err := tt.Click("Aspen"); err != nil {
				t.Fatalf("点击子代理 Aspen 失败: %v", err)
			}
			waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "bee-1" })
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			tt.Frame()
			if _, ok := tt.Find("Birch"); !ok {
				t.Fatalf("选中 Aspen 后 Birch 仍应保持可见，texts: %q", tt.Texts())
			}

			// (c) 切回父会话选中态，点击收起入口折叠为 "2 个子代理"，再点击重新展开
			if err := tt.Click("全空闲主会话"); err != nil {
				t.Fatalf("切回全空闲主会话失败: %v", err)
			}
			waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "lead-1" })
			if err := tt.Click("收起子会话"); err != nil {
				t.Fatalf("点击「收起子会话」失败: %v", err)
			}
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			tt.Advance(DurSlow + 200*time.Millisecond)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatalf("折叠过渡结束后不应持续请求下一帧")
			}
			if _, ok := tt.Find("+1"); !ok {
				t.Fatalf("折叠后应显示「+1」，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Aspen"); ok {
				t.Fatalf("折叠后不应再显示 Aspen，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Birch"); !ok {
				t.Fatalf("折叠后失败子代理 Birch 仍应显示头像，texts: %q", tt.Texts())
			}

			if err := tt.Click("+1"); err != nil {
				t.Fatalf("点击「+1」展开失败: %v", err)
			}
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			tt.Advance(DurSlow + 200*time.Millisecond)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatalf("重新展开过渡结束后不应持续请求下一帧")
			}
			if _, ok := tt.Find("Aspen"); !ok {
				t.Fatalf("重新展开后应显示 Aspen，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Birch"); !ok {
				t.Fatalf("重新展开后应显示 Birch，texts: %q", tt.Texts())
			}

			// (d) 切换到另一个会话后，原空闲父会话的子代理头像与 "2 个子代理" 均自动隐藏
			if err := tt.Click("另一个主会话"); err != nil {
				t.Fatalf("切换到另一个主会话失败: %v", err)
			}
			waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "other-1" })
			tt.MoveTo(ui.Point{X: 0, Y: 0})
			tt.Advance(DurSlow + 200*time.Millisecond)
			tt.Frame()
			if tt.FrameRequested() {
				t.Fatalf("切换会话收起过渡结束后不应持续请求下一帧")
			}
			if hasText(tt, "2 个子代理") {
				t.Fatalf("切走后不应显示 '2 个子代理'，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Aspen"); ok {
				t.Fatalf("切走后不应显示 Aspen，texts: %q", tt.Texts())
			}
			if _, ok := tt.Find("Birch"); ok {
				t.Fatalf("切走后不应显示 Birch，texts: %q", tt.Texts())
			}
		})
	}

	t.Run("reduce_motion_immediate_no_pending_frame", func(t *testing.T) {
		ResetBeeFolded()
		ResetBeeShowAll()
		resetSidebarHoverCardForTest()
		t.Cleanup(func() {
			ResetBeeFolded()
			ResetBeeShowAll()
			resetSidebarHoverCardForTest()
		})

		now := time.Now()
		threads := []Thread{
			{ID: "other-1", ProjectID: "p1", Title: "另一个主会话", UpdatedAt: now},
			{ID: "lead-1", ProjectID: "p1", Title: "全空闲主会话", UpdatedAt: now.Add(-time.Minute)},
			{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 历史任务 1", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-3 * time.Minute)},
			{ID: "bee-2", ProjectID: "p1", Title: "Birch: 历史任务 2", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "failed", UpdatedAt: now.Add(-2 * time.Minute)},
		}
		fake := NewFakeClient()
		fake.SetProjectsAndThreads(
			[]Project{{ID: "p1", Name: "mcode-expand", Path: "/path/to/expand"}},
			map[string][]Thread{"p1": threads},
		)
		state, view := buildRoot(fake, WithSettings(settingsDir(t, true), nil))
		t.Cleanup(state.close)
		tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true},
		})
		waitFor(t, tt, func() bool {
			return hasText(tt, "另一个主会话") && hasText(tt, "全空闲主会话")
		})
		// 不通过鼠标悬停切会话，避免 sidebar_hover_card 宽限期干扰 ReduceMotion 的零帧等待断言
		state.selectThreadState("lead-1", true, nil)
		SetBeeFolded("lead-1", false)
		tt.Frame()
		tt.Advance(DurBase + 50*time.Millisecond)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 下展开头像条不应请求下一帧")
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("ReduceMotion 下选中父会话后应立即显示 Aspen，texts: %q", tt.Texts())
		}

		ToggleBeeFold("lead-1")
		state.invalidate()
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 下折叠头像条不应请求下一帧")
		}
		if _, ok := tt.Find("+1"); !ok {
			t.Fatalf("ReduceMotion 下折叠后应立即显示「+1」，texts: %q", tt.Texts())
		}

		ToggleBeeFold("lead-1")
		state.invalidate()
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 下重新展开头像条不应请求下一帧")
		}
		if _, ok := tt.Find("Aspen"); !ok {
			t.Fatalf("ReduceMotion 下重新展开应立即显示 Aspen，texts: %q", tt.Texts())
		}

		state.selectThreadState("other-1", true, nil)
		tt.Frame()
		if tt.FrameRequested() {
			t.Fatalf("ReduceMotion 下切走隐藏头像条不应请求下一帧")
		}
		if _, ok := tt.Find("Aspen"); ok || hasText(tt, "2 个子代理") {
			t.Fatalf("ReduceMotion 下切走应立即隐藏头像条与摘要行，texts: %q", tt.Texts())
		}
	})
}

func TestSidebarIdleBeesFoldAfterReduceMotionChange(t *testing.T) {
	setAppReduceMotion(t, false)
	const parentID = "lead-motion"
	SetBeeFolded(parentID, false)
	t.Cleanup(ResetBeeFolded)
	o := sidebarThreadRowOptions{
		projectID: "p1",
		thread:    Thread{ID: parentID},
		bees:      []Thread{{ID: "bee-1", Title: "Aspen: 已完成", LastStatus: "completed"}},
	}
	folded := ui.NewSignal(false)
	tt := ui.NewTester(func() {
		ui.DynamicOn(folded.Get, func(bool) { renderSidebarBeeSubRow(nil, o) })
	}, 300, 200)
	fold := func(value bool) {
		SetBeeFolded(parentID, value)
		folded.Set(value)
		tt.Frame()
	}

	fold(true)
	if !tt.FrameRequested() {
		t.Fatal("普通模式下折叠头像条应请求过渡帧")
	}
	tt.Advance(DurBase + DurSnap)
	fold(false)
	tt.Advance(DurBase + DurSnap)

	storeReduceMotion(true)
	tt.Frame()
	fold(true)
	if tt.FrameRequested() {
		t.Fatal("头像条展开后开启减少动效，折叠时不应请求过渡帧")
	}
}

// TestSidebarBeeFoldAutoHideExpandChip 验证开启自动隐藏空闲子代理且默认折叠时，
// 折叠行将已隐藏的空闲子代理计入「+N」，点一次同时展开并显示全部子代理。
func TestSidebarBeeFoldAutoHideExpandChip(t *testing.T) {
	now := time.Now()
	_, tt := newIdleBeesExpandSidebar(t, []Thread{
		{ID: "lead-1", ProjectID: "p1", Title: "自动隐藏折叠主会话", UpdatedAt: now},
		{ID: "bee-run", ProjectID: "p1", Title: "Cove: 运行中", ParentThreadID: "lead-1", IsHelper: true, IsRunning: true, UpdatedAt: now},
		{ID: "bee-idle-1", ProjectID: "p1", Title: "Aspen: 已完成", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Minute)},
		{ID: "bee-idle-2", ProjectID: "p1", Title: "Birch: 已停止", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "stopped", UpdatedAt: now.Add(-2 * time.Minute)},
	})

	if !IsBeeFolded("lead-1") {
		t.Fatalf("初始状态应为默认折叠")
	}
	if _, ok := tt.Find("Cove"); !ok {
		t.Fatalf("折叠行应保留运行中子代理 Cove 头像，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Aspen"); ok {
		t.Fatalf("折叠且自动隐藏时不应显示 Aspen，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Birch"); ok {
		t.Fatalf("折叠且自动隐藏时不应显示 Birch，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("+2"); !ok {
		t.Fatalf("折叠行应显示「+2」，texts: %q", tt.Texts())
	}

	if err := tt.Click("+2"); err != nil {
		t.Fatalf("点击「+2」失败: %v", err)
	}
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()

	if IsBeeFolded("lead-1") {
		t.Fatalf("点击「+2」后折叠状态应为 false")
	}
	if !IsBeeShowAll("lead-1") {
		t.Fatalf("点击「+2」后应开启显示全部子代理")
	}
	for _, name := range []string{"Cove", "Aspen", "Birch"} {
		if _, ok := tt.Find(name); !ok {
			t.Fatalf("展开后应显示子代理 %s，texts: %q", name, tt.Texts())
		}
	}
}

// TestSidebarBeeFoldErroredShowsAvatar 验证默认折叠时失败的子代理露出头像，已完成的收进「+1」。
func TestSidebarBeeFoldErroredShowsAvatar(t *testing.T) {
	now := time.Now()
	_, tt := newIdleBeesExpandSidebar(t, []Thread{
		{ID: "lead-1", ProjectID: "p1", Title: "失败头像主会话", UpdatedAt: now},
		{ID: "bee-err", ProjectID: "p1", Title: "Birch: 失败任务", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "failed", UpdatedAt: now},
		{ID: "bee-done", ProjectID: "p1", Title: "Aspen: 完成任务", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Minute)},
	})

	if !IsBeeFolded("lead-1") {
		t.Fatalf("初始状态应为默认折叠")
	}
	if _, ok := tt.Find("Birch"); !ok {
		t.Fatalf("默认折叠时失败子代理 Birch 应露出头像，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("Aspen"); ok {
		t.Fatalf("默认折叠时已完成子代理 Aspen 应被收进「+1」，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("+1"); !ok {
		t.Fatalf("默认折叠时应显示「+1」，texts: %q", tt.Texts())
	}
}

// TestSidebarBeeSubRowExpandAnimationSettles 验证子代理行展开动效结束后不再持续请求下一帧。
func TestSidebarBeeSubRowExpandAnimationSettles(t *testing.T) {
	ResetBeeFolded()
	ResetBeeShowAll()
	resetSidebarHoverCardForTest()
	t.Cleanup(func() {
		ResetBeeFolded()
		ResetBeeShowAll()
		resetSidebarHoverCardForTest()
	})

	now := time.Now()
	threads := []Thread{
		{ID: "lead-1", ProjectID: "p1", Title: "动效收敛主会话", UpdatedAt: now},
		{ID: "bee-1", ProjectID: "p1", Title: "Aspen: 完成 1", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-time.Minute)},
		{ID: "bee-2", ProjectID: "p1", Title: "Birch: 完成 2", ParentThreadID: "lead-1", IsHelper: true, LastStatus: "completed", UpdatedAt: now.Add(-2 * time.Minute)},
	}
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-anim", Path: "/path/to/anim"}},
		map[string][]Thread{"p1": threads},
	)
	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)
	setAppReduceMotion(t, false)
	tt := ui.NewTesterWith(view, 1000, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: false},
	})
	waitFor(t, tt, func() bool {
		return hasText(tt, "动效收敛主会话")
	})
	if selectedThreadIDOf(state) != "lead-1" {
		if err := tt.Click("动效收敛主会话"); err != nil {
			t.Fatalf("选中主会话失败: %v", err)
		}
		waitFor(t, tt, func() bool { return selectedThreadIDOf(state) == "lead-1" })
	}
	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Advance(DurSlow + 200*time.Millisecond)
	tt.Frame()

	if err := tt.Click("+2"); err != nil {
		t.Fatalf("点击「+2」展开失败: %v", err)
	}
	if !tt.FrameRequested() {
		t.Fatalf("开启展开动效后首帧应仍在过渡中")
	}
	tt.MoveTo(ui.Point{X: 0, Y: 0})
	tt.Frame()

	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("展开动画结束后不应再请求下一帧")
	}
	if IsBeeFolded("lead-1") {
		t.Fatalf("展开后折叠状态应为 false")
	}
	if _, ok := tt.Find("Aspen"); !ok {
		t.Fatalf("展开动画结束后应显示 Aspen，texts: %q", tt.Texts())
	}
	if _, ok := tt.Find("收起子会话"); !ok {
		t.Fatalf("展开动画结束后应显示「收起子会话」，texts: %q", tt.Texts())
	}
}
