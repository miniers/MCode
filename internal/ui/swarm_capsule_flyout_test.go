package mcodeui

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func popoverFlyoutTestView(t *testing.T, host *ui.Context, key string) func() {
	t.Helper()
	t.Cleanup(func() {
		appFlyoutPopoverMu.Lock()
		for k := range appFlyoutPopovers {
			if k.host == host {
				delete(appFlyoutPopovers, k)
			}
		}
		appFlyoutPopoverMu.Unlock()
	})
	appFlyoutPopoverMu.Lock()
	defer appFlyoutPopoverMu.Unlock()
	entry := appFlyoutPopovers[appFlyoutPopoverKey{host: host, key: key}]
	if entry == nil || entry.render == nil {
		t.Fatal("浮层视图不存在")
	}
	return entry.render
}

func TestSwarmCapsulePopover(t *testing.T) {
	const leadID = "capsule-flyout-lead"
	const beeID = "capsule-flyout-bee"
	key := leadID + "|" + beeID
	t.Cleanup(func() {
		swarmFloatMu.Lock()
		delete(swarmCapsuleOpen, key)
		swarmFloatMu.Unlock()
	})

	report := strings.Repeat("长汇报正文，用于确认内容在应用内浮窗正确展开。\n", 40) + "\n自然高度末尾标记"
	host := ui.NewTester(func() {
		renderSwarmTimelineCapsules(&chatState{}, swarmCapsuleRowID, leadID, []SwarmBee{{
			ThreadID: beeID,
			Name:     "Aspen",
			Status:   "completed",
			Summary:  report,
		}})
	}, 800, 800)
	if err := host.Click("子线程 Aspen 已完成"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	if !hasText(host, "长汇报正文，用于确认内容在应用内浮窗正确展开。") {
		t.Fatalf("浮层内容缺失: %v", host.Texts())
	}
	headerBounds, okHeader := host.Find("Aspen")
	if bounds, ok := host.Find("打开浮窗"); !ok || !okHeader || bounds.Y <= headerBounds.Y || bounds.Y+bounds.H > 800 {
		t.Fatalf("打开浮窗按钮未位于顶栏下方的底部操作栏: header=%+v btn=%+v found=%v", headerBounds, bounds, ok)
	}

	host.Key(0, ui.KeyEscape)
	host.Frame()
	swarmFloatMu.Lock()
	open := swarmCapsuleOpen[key]
	swarmFloatMu.Unlock()
	if open || hasText(host, "打开浮窗") {
		t.Fatal("按 Esc 后胶囊浮层应关闭")
	}

	if err := host.Click("子线程 Aspen 已完成"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	if err := host.Click("打开浮窗"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	swarmFloatMu.Lock()
	open = swarmCapsuleOpen[key]
	swarmFloatMu.Unlock()
	if open || hasText(host, "打开浮窗") {
		t.Fatal("打开子线程浮窗后胶囊浮层未关闭")
	}
}

func TestSwarmReportCapsulePopover(t *testing.T) {
	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "report-flyout-thread"
	msg := Message{
		ID:   "report-flyout-message",
		Role: "user",
		Text: "[编排] 子代理汇报：Ives 已结束工作。\n\n## Ives：Fix parser (已完成)\n- 合并结果：已合并\n- 汇报总结：解析器已修复。",
	}
	host := ui.NewTester(func() {
		s.init()
		renderSwarmReportRow(s, msg)
	}, 800, 600)
	if err := host.Click("子代理汇报详情"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	if !hasText(host, "解析器已修复") {
		t.Fatalf("汇报浮层内容缺失: %v", host.Texts())
	}
}

func TestSwarmReportPopoverFooterLayout(t *testing.T) {
	const (
		constrainedH = float32(360)
		agentName    = "Gwen-Architect-Reviewer"
		taskText     = "核查报告浮层顶栏全宽展示与底部固定操作栏"
		longModel    = "anthropic/claude-opus-4-5-20251101-thinking-extended-identifier"
	)
	longReport := strings.Repeat("这是一段很长的汇报正文，用于验证浮层滚动区受限后底部操作栏仍然固定在可见区域内。\n", 80) + "\n长汇报末尾标记"

	assertLayout := func(t *testing.T, tt *ui.Tester) {
		t.Helper()
		if hasText(tt, "任务目标") || hasText(tt, "工作汇报") {
			t.Fatalf("不应再出现「任务目标」或「工作汇报」前缀: %v", tt.Texts())
		}
		if !hasText(tt, taskText) {
			t.Fatalf("任务引用条内容缺失: %v", tt.Texts())
		}
		if _, ok := tt.Find("18 次工具调用"); !ok {
			t.Fatalf("顶栏「18 次工具调用」未完整显示（可能被截断）: %v", tt.Texts())
		}
		if _, ok := tt.Find("6 个文件"); !ok {
			t.Fatalf("顶栏「6 个文件」未完整显示（可能被截断）: %v", tt.Texts())
		}
		headerRect, ok := tt.Find(agentName)
		if !ok {
			t.Fatalf("未找到顶栏名字 %q: %v", agentName, tt.Texts())
		}

		openFloatRect, ok := tt.Find("打开浮窗")
		if !ok {
			t.Fatalf("未找到「打开浮窗」按钮: %v", tt.Texts())
		}
		openThreadRect, ok := tt.Find("查看会话")
		if !ok {
			t.Fatalf("未找到「查看会话」按钮: %v", tt.Texts())
		}
		copyRect, ok := tt.Find("复制汇报")
		if !ok {
			t.Fatalf("未找到「复制汇报」按钮: %v", tt.Texts())
		}
		for _, item := range []struct {
			name string
			rect ui.Rect
		}{
			{"打开浮窗", openFloatRect},
			{"查看会话", openThreadRect},
			{"复制汇报", copyRect},
		} {
			if item.rect.Y <= headerRect.Y {
				t.Fatalf("操作按钮 %q 应位于顶栏下方: header=%+v btn=%+v", item.name, headerRect, item.rect)
			}
			if item.rect.Y < 0 || item.rect.Y+item.rect.H > constrainedH {
				t.Fatalf("操作按钮 %q 超出可见高度 %.0f: btn=%+v", item.name, constrainedH, item.rect)
			}
		}
		if !(openFloatRect.X < openThreadRect.X && openThreadRect.X < copyRect.X) {
			t.Fatalf("底栏按钮顺序错误: openFloat=%+v openThread=%+v copy=%+v", openFloatRect, openThreadRect, copyRect)
		}
	}

	t.Run("时间线胶囊路径", func(t *testing.T) {
		const leadID = "footer-layout-lead"
		const beeID = "footer-layout-bee"
		key := leadID + "|" + beeID
		t.Cleanup(func() {
			swarmFloatMu.Lock()
			delete(swarmCapsuleOpen, key)
			swarmFloatMu.Unlock()
		})

		started := time.Date(2026, 11, 23, 10, 0, 0, 0, time.UTC)
		finished := started.Add(73 * time.Second)
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		host := ui.NewTesterWith(func() {
			renderSwarmTimelineCapsules(s, swarmCapsuleRowID, leadID, []SwarmBee{{
				ThreadID:     beeID,
				Name:         agentName,
				Task:         taskText,
				Status:       "completed",
				Tier:         "read",
				ReadOnly:     true,
				Model:        longModel,
				DirectModel:  true,
				ToolCalls:    18,
				ChangedFiles: []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"},
				StartedAt:    started,
				FinishedAt:   &finished,
				Summary:      longReport,
			}})
		}, 800, constrainedH, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		if err := host.Click("子线程 " + taskText + " 已完成"); err != nil {
			t.Fatal(err)
		}
		host.Frame()
		assertLayout(t, host)
	})

	t.Run("汇报条目卡片路径", func(t *testing.T) {
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		s.selectedThreadID = "footer-report-lead"
		hp := getSwarmPanelState(s)

		reportEntry := swarmReportEntry{
			Name:          agentName,
			Task:          taskText,
			Status:        "已完成",
			DurationMs:    73000,
			ToolCalls:     18,
			ChangedFiles:  []string{"a.go", "b.go", "c.go", "d.go", "e.go", "f.go"},
			LinesAdded:    248,
			LinesDeleted:  64,
			Tier:          "只读",
			Model:         longModel,
			DirectModel:   true,
			BeeID:         "footer-report-bee",
			Summary:       longReport,
			statsRecorded: true,
			filesRecorded: true,
		}

		tt := ui.NewTesterWith(func() {
			renderSwarmReportEntryCard(s, hp, "msg-footer-layout", 0, reportEntry)
		}, swarmCapsulePopoverWidth, constrainedH, ui.TesterOptions{
			Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1},
		})
		tt.Frame()
		assertLayout(t, tt)
	})
}

func TestSwarmCapsulePopoverSurvivesSwarmPoll(t *testing.T) {
	t.Run("胶囊按钮与浮窗在轮询更新时保留浮窗并刷新正文", func(t *testing.T) {
		const leadID = "poll-flyout-lead"
		const beeID = "poll-flyout-bee"
		key := leadID + "|" + beeID
		t.Cleanup(func() {
			swarmFloatMu.Lock()
			delete(swarmCapsuleOpen, key)
			swarmFloatMu.Unlock()
		})

		started := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
		initialBee := SwarmBee{
			ThreadID:  beeID,
			Name:      "Aspen",
			Task:      "排查胶囊闪烁",
			Status:    "running",
			Activity:  "初始活动：正在读取代码",
			ToolCalls: 2,
			Tokens:    120,
			StartedAt: started,
		}
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		s.selectedThreadID = leadID
		hp := getSwarmPanelState(s)
		swarmPanelMu.Lock()
		hp.loadedFor = leadID
		hp.setStateLocked(SwarmState{
			Available:    true,
			Enabled:      true,
			LeadThreadID: leadID,
			Bees:         []SwarmBee{initialBee},
		})
		swarmPanelMu.Unlock()

		host := ui.NewTesterWith(func() {
			renderSwarmTimelineCapsules(s, swarmCapsuleRowID, leadID, []SwarmBee{initialBee})
		}, 800, 600, ui.TesterOptions{Now: started, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		if err := host.Click("子线程 排查胶囊闪烁 运行中"); err != nil {
			t.Fatal(err)
		}
		host.Frame()
		if !hasText(host, "初始活动：正在读取代码") {
			t.Fatalf("浮窗初始活动缺失: %v", host.Texts())
		}

		const nextActivity = "新活动：正在修改胶囊渲染"
		swarmPanelMu.Lock()
		nextState := hp.state
		nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
		nextState.Bees[0].Activity = nextActivity
		nextState.Bees[0].ToolCalls = 7
		nextState.Bees[0].Tokens = 480
		hp.setStateLocked(nextState)
		swarmPanelMu.Unlock()

		invalidateSwarmState(s)
		host.Frame()

		if !hasText(host, nextActivity) {
			t.Fatalf("浮窗正文未刷新为新活动 %q: %v", nextActivity, host.Texts())
		}
		if !hasText(host, "7 次工具调用") {
			t.Fatalf("浮窗顶栏未刷新为新工具调用次数: %v", host.Texts())
		}

		assertReactiveClean(t, host, "swarm_timeline_capsule.go")
	})

	t.Run("时间线行渲染路径只改Activity不重挂载胶囊按钮", func(t *testing.T) {
		const leadID = "poll-timeline-lead"
		const beeID = "poll-timeline-bee"
		key := leadID + "|" + beeID
		t.Cleanup(func() {
			swarmFloatMu.Lock()
			delete(swarmCapsuleOpen, key)
			swarmFloatMu.Unlock()
		})

		started := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
		initialBee := SwarmBee{
			ThreadID:  beeID,
			Name:      "Birch",
			Task:      "验证时间线胶囊行稳定性",
			Status:    "running",
			Activity:  "初始时间线活动",
			ToolCalls: 1,
			StartedAt: started,
		}
		s := newChatState(NewFakeClient())
		t.Cleanup(s.close)
		s.selectedThreadID = leadID
		hp := getSwarmPanelState(s)
		swarmPanelMu.Lock()
		hp.loadedFor = leadID
		hp.setStateLocked(SwarmState{
			Available:    true,
			Enabled:      true,
			LeadThreadID: leadID,
			Bees:         []SwarmBee{initialBee},
		})
		swarmPanelMu.Unlock()

		var capsuleRowBuilds int
		prevHook := timelineRowRenderHook
		timelineRowRenderHook = func(item timelineItem) {
			if item.kind == timelineItemSwarmCapsules {
				capsuleRowBuilds++
			}
		}
		t.Cleanup(func() { timelineRowRenderHook = prevHook })

		rowSig := ui.NewSignalFunc(timelineRowData{
			item: swarmCapsuleRow(swarmCapsuleRowID, -1, swarmCapsuleTurnSpan{Latest: true}),
		}, timelineRowDataEqual)
		host := ui.NewTesterWith(func() {
			mountTimelineRow(s, rowSig)
		}, 800, 600, ui.TesterOptions{Now: started, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
		host.Frame()
		if capsuleRowBuilds != 1 {
			t.Fatalf("初始胶囊行构建次数 = %d, want 1", capsuleRowBuilds)
		}
		if err := host.Click("子线程 验证时间线胶囊行稳定性 运行中"); err != nil {
			t.Fatal(err)
		}
		host.Frame()

		const updatedActivity = "更新后时间线活动"
		swarmPanelMu.Lock()
		nextState := hp.state
		nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
		nextState.Bees[0].Activity = updatedActivity
		nextState.Bees[0].ToolCalls = 4
		hp.setStateLocked(nextState)
		swarmPanelMu.Unlock()

		invalidateSwarmState(s)
		host.Frame()

		if capsuleRowBuilds != 1 {
			t.Fatalf("只改 Activity 时时间线胶囊行不应重建: builds=%d, want 1", capsuleRowBuilds)
		}
		if !hasText(host, updatedActivity) {
			t.Fatalf("时间线路径下浮窗正文未显示新活动 %q: %v", updatedActivity, host.Texts())
		}

		assertReactiveClean(t, host, "swarm_timeline_capsule.go", "timeline_rows_context.go")
	})
}

func TestSwarmCapsulePopoverFollowsTimelineScrollAndAutoDismisses(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)

	fake := NewFakeClient()
	var msgs []Message
	for i := 0; i < 40; i++ {
		if i == 25 {
			msgs = append(msgs, Message{
				ID:        "report-scroll-msg",
				Role:      "user",
				Text:      "[编排] 子代理汇报：Cora 已结束工作。\n\n## Cora：修复时间线重建 (已完成)\n- 合并结果：已合并\n- 汇报总结：这里是滚动测试汇报正文内容。",
				TurnIndex: i + 1,
				IsFinal:   true,
			})
			continue
		}
		msgs = append(msgs, Message{
			ID:        fmt.Sprintf("m%02d", i),
			Role:      "assistant",
			Text:      fmt.Sprintf("时间线消息-%02d，用来撑开滚动高度。", i),
			TurnIndex: i + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", msgs)

	state, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(state.close)
	tt := ui.NewTesterWith(view, 1200, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})

	waitFor(t, tt, func() bool {
		return state.chatBottomDockHeight() > 0 && state.chatList.AtEnd() && hasText(tt, "时间线消息-39")
	})

	// 滚到让汇报胶囊位于时间线净可视区中部。
	for step := 0; step < 30; step++ {
		if r, ok := tt.Find("子代理汇报详情"); ok {
			vp := state.timelineViewportSignal().Peek()
			if vp.H > 0 && r.Y > vp.Y+80 && r.Y+r.H < vp.Y+vp.H-80 {
				break
			}
		}
		tt.Scroll(ui.Point{X: 600, Y: 300}, 0, -120)
		tt.Frame()
	}
	waitFor(t, tt, func() bool {
		r, ok := tt.Find("子代理汇报详情")
		vp := state.timelineViewportSignal().Peek()
		return ok && vp.H > 0 && r.Y > vp.Y+80 && r.Y+r.H < vp.Y+vp.H-80
	})

	// 点开胶囊浮窗。
	if err := tt.Click("子代理汇报详情"); err != nil {
		t.Fatalf("点击胶囊失败: %v", err)
	}
	tt.Frame()
	const reportText = "这里是滚动测试汇报正文内容。"
	if !hasText(tt, reportText) || !hasText(tt, "复制汇报") {
		t.Fatalf("点击胶囊后未打开汇报浮窗: %v", tt.Texts())
	}
	capRect0, okCap0 := tt.Find("子代理汇报详情")
	popRect0, okPop0 := tt.Find("复制汇报")
	if !okCap0 || !okPop0 {
		t.Fatalf("未找到胶囊或浮窗按钮: cap=%v pop=%v", okCap0, okPop0)
	}

	vp := state.timelineViewportSignal().Peek()
	scrollPt := ui.Point{X: vp.X + vp.W - 40, Y: vp.Y + vp.H/2}

	// 小幅滚动仍在净可视区内：浮窗不关闭，且随胶囊同帧同向移动。
	tt.Scroll(scrollPt, 0, 30)
	tt.Frame()
	if !hasText(tt, "复制汇报") {
		t.Fatalf("胶囊仍在可视区内时小幅滚动不应关闭浮窗")
	}
	capRect1, okCap1 := tt.Find("子代理汇报详情")
	popRect1, okPop1 := tt.Find("复制汇报")
	if !okCap1 || !okPop1 {
		t.Fatalf("小幅滚动后未找到胶囊或浮窗按钮: cap=%v pop=%v", okCap1, okPop1)
	}
	capDelta := capRect1.Y - capRect0.Y
	popDelta := popRect1.Y - popRect0.Y
	if math.Abs(float64(capDelta)) < 10 {
		t.Fatalf("胶囊未随滚动移动: before=%.1f after=%.1f", capRect0.Y, capRect1.Y)
	}
	if math.Abs(float64(popDelta-capDelta)) > 2 {
		t.Fatalf("浮窗未同步跟随胶囊移动: capDelta=%.1f popDelta=%.1f", capDelta, popDelta)
	}

	// 继续滚动使胶囊向上超出净可视区顶边超过一半：浮窗自动关闭。
	for step := 0; step < 30 && hasText(tt, "复制汇报"); step++ {
		tt.Scroll(scrollPt, 0, 60)
		tt.Frame()
	}
	if hasText(tt, "复制汇报") {
		t.Fatalf("胶囊滚出时间线净可视区后浮窗应自动关闭")
	}

	// 滚回让胶囊重新出现：浮窗应保持关闭，不会幽灵重开。
	for step := 0; step < 20; step++ {
		tt.Scroll(scrollPt, 0, -40)
		tt.Frame()
		if r, ok := tt.Find("子代理汇报详情"); ok {
			if r.Y > vp.Y+80 && r.Y+r.H < vp.Y+vp.H-80 {
				break
			}
		}
	}
	if hasText(tt, "复制汇报") {
		t.Fatalf("胶囊重新滚回可视区后浮窗应保持关闭")
	}

	// 再次点开后，向顶部回滚使胶囊落入底部悬浮输入区（dockHeight）遮挡超过一半：浮窗同样自动关闭。
	if err := tt.Click("子代理汇报详情"); err != nil {
		t.Fatalf("重新点开胶囊失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "复制汇报") {
		t.Fatalf("重新点开胶囊后浮窗未打开")
	}
	for step := 0; step < 30 && hasText(tt, "复制汇报"); step++ {
		tt.Scroll(scrollPt, 0, -50)
		tt.Frame()
	}
	if hasText(tt, "复制汇报") {
		t.Fatalf("胶囊被底部悬浮输入区遮挡超过一半后浮窗应自动关闭")
	}

	// 验证 FollowEnd 自动跟底把胶囊顶出净可视区时同样自动关闭浮窗：
	// 先滚回让胶囊可见并点开，再开启 FollowEnd 追加长消息由 FollowEnd 自动滚动把胶囊顶出视口。
	for step := 0; step < 20; step++ {
		tt.Scroll(scrollPt, 0, 60)
		tt.Frame()
		if r, ok := tt.Find("子代理汇报详情"); ok {
			if r.Y > vp.Y+40 && r.Y+r.H < vp.Y+vp.H-40 {
				break
			}
		}
	}
	waitFor(t, tt, func() bool {
		r, ok := tt.Find("子代理汇报详情")
		vp := state.timelineViewportSignal().Peek()
		return ok && vp.H > 0 && r.Y > vp.Y+40 && r.Y+r.H < vp.Y+vp.H-40
	})
	if err := tt.Click("子代理汇报详情"); err != nil {
		t.Fatalf("FollowEnd 测试前点开胶囊失败: %v", err)
	}
	tt.Frame()
	if !hasText(tt, "复制汇报") {
		t.Fatalf("FollowEnd 测试前浮窗未打开")
	}
	state.chatList.SetFollowEnd(true)
	extra := append([]Message(nil), msgs...)
	for i := 40; i < 65; i++ {
		extra = append(extra, Message{
			ID:        fmt.Sprintf("m%02d", i),
			Role:      "assistant",
			Text:      fmt.Sprintf("追加流式消息-%02d，用来通过 FollowEnd 把上方胶囊顶出净可视区。", i),
			TurnIndex: i + 1,
			IsFinal:   true,
		})
	}
	fake.SetMessages("t1", extra)
	state.reloadMessagesAfterResync("t1")
	state.chatList.ScrollToEnd()
	waitFor(t, tt, func() bool {
		return hasText(tt, "追加流式消息-64") && !hasText(tt, "复制汇报")
	})

	assertReactiveClean(t, tt, "swarm_timeline_capsule.go", "chat.go")
}

func TestSwarmCapsulePopoverDoesNotReshapeMarkdownOnToolCallsUpdate(t *testing.T) {
	const leadID = "reshape-lead"
	const beeID = "reshape-bee"
	key := leadID + "|" + beeID
	t.Cleanup(func() {
		swarmFloatMu.Lock()
		delete(swarmCapsuleOpen, key)
		swarmFloatMu.Unlock()
	})

	started := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	reportMD := "## 结论\n\n已完成第一阶段分析。\n\n- 检查 `swarm.go`\n- 检查 `swarm_timeline_capsule.go`"
	initialBee := SwarmBee{
		ThreadID:  beeID,
		Name:      "Cora",
		Task:      "排查 Markdown 重复排版",
		Status:    "running",
		Summary:   reportMD,
		ToolCalls: 3,
		Tokens:    200,
		StartedAt: started,
	}
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = leadID
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.loadedFor = leadID
	hp.setStateLocked(SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: leadID,
		Bees:         []SwarmBee{initialBee},
	})
	swarmPanelMu.Unlock()

	var bodyRenders int
	prevBodyHook := swarmCapsuleBodyRenderHook
	swarmCapsuleBodyRenderHook = func() { bodyRenders++ }
	t.Cleanup(func() { swarmCapsuleBodyRenderHook = prevBodyHook })

	host := ui.NewTesterWith(func() {
		renderSwarmTimelineCapsules(s, swarmCapsuleRowID, leadID, []SwarmBee{initialBee})
	}, 900, 700, ui.TesterOptions{Now: started, Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	if err := host.Click("子线程 排查 Markdown 重复排版 运行中"); err != nil {
		t.Fatal(err)
	}
	host.Frame()
	host.Frame()
	if !hasText(host, "已完成第一阶段分析。") {
		t.Fatalf("浮窗 Markdown 汇报正文未显示: %v", host.Texts())
	}

	bodyRendersBefore := bodyRenders
	shapedBefore := host.Stats().Shaped
	for _, tc := range []int{4, 5, 6} {
		swarmPanelMu.Lock()
		nextState := hp.state
		nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
		nextState.Bees[0].ToolCalls = tc
		nextState.Bees[0].Tokens = tc * 100
		hp.setStateLocked(nextState)
		swarmPanelMu.Unlock()

		invalidateSwarmState(s)
		host.Frame()
		host.Frame()
	}

	if !hasText(host, "6 次工具调用") {
		t.Fatalf("浮窗顶栏工具调用次数未刷新: %v", host.Texts())
	}
	if bodyRenders != bodyRendersBefore {
		t.Fatalf("仅更新工具计数不应重建胶囊汇报正文 Markdown: before=%d after=%d", bodyRendersBefore, bodyRenders)
	}
	// 仅更新工具数时顶栏会重排计数（每轮约 6 次 shape），绝不应触发整段 Markdown 重排。
	shapedDelta := host.Stats().Shaped - shapedBefore
	if shapedDelta > 24 {
		t.Fatalf("胶囊工具计数轮询触发了过多文本整形（疑似 Markdown 重建）: delta=%d", shapedDelta)
	}

	assertReactiveClean(t, host, "swarm_timeline_capsule.go")
}
