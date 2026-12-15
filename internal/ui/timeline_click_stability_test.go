package mcodeui

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestRunningToolGroupClickSurvivesStreamingInsideTurnWork(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var workRebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.kind == timelineItemTurnWork {
			workRebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	fake := NewFakeClient()
	running := Thread{
		ID:        "t1",
		ProjectID: "p1",
		Title:     "ClickStability",
		Provider:  "claude",
		UpdatedAt: time.Now(),
		IsRunning: true,
	}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	baseMsgs := []Message{
		{ID: "u1", Role: "user", Text: "请排查问题", TurnIndex: 1, IsFinal: true, CreatedAt: time.Now().Add(-3 * time.Second).Format(time.RFC3339Nano)},
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "初始思考第一段", TurnIndex: 1, IsFinal: false},
		{ID: "tool1", Role: "tool", ToolName: "Read", ToolStatus: "done", ToolInput: `{"file_path":"service.go"}`, Text: "package svc", TurnIndex: 1},
		{ID: "tool2", Role: "tool", ToolName: "Bash", ToolStatus: "running", ToolInput: `{"command":"go test ./..."}`, Text: "Bash {\"command\":\"go test ./...\"}\n运行输出第一行", TurnIndex: 1, CreatedAt: time.Now().Add(-1 * time.Second).Format(time.RFC3339Nano)},
	}
	fake.messages["t1"] = append([]Message(nil), baseMsgs...)

	state, view := buildRoot(fake)
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 750)
	waitFor(t, tt, func() bool {
		return threadReady(state) && hasText(tt, "已处理") && hasText(tt, "思考 · 命令 · 读取") && workRebuilds > 0
	})

	if hasText(tt, "初始思考第一段") {
		t.Fatalf("默认自动折叠开启时工具组不应预先展开: %v", tt.Texts())
	}
	headerRect, ok := tt.Find("思考 · 命令 · 读取")
	if !ok {
		t.Fatalf("找不到嵌套工具组标题行: %v", tt.Texts())
	}

	beforeWork := workRebuilds
	pt := ui.Point{X: headerRect.X + headerRect.W/2, Y: headerRect.Y + headerRect.H/2}
	tt.Press(pt, 0)

	for i := 1; i <= 3; i++ {
		nextMsgs := append([]Message(nil), baseMsgs...)
		nextMsgs[1].Text = fmt.Sprintf("初始思考第一段\n流式增量-%d", i)
		nextMsgs[3].Text = fmt.Sprintf("Bash {\"command\":\"go test ./...\"}\n运行输出第一行\n增量输出-%d", i)
		fake.TriggerUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   running,
			Messages: nextMsgs,
		})
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		if workRebuilds != beforeWork {
			t.Fatalf("按住嵌套工具组期间 TurnWork 行不应因流式文本重建: before=%d, got=%d", beforeWork, workRebuilds)
		}
	}

	tt.Release(pt)
	waitFor(t, tt, func() bool {
		state.mu.Lock()
		open := state.expandedTool["toolgroup-r1"]
		state.mu.Unlock()
		return open && hasText(tt, "初始思考第一段") && hasText(tt, "流式增量-3")
	})

	if workRebuilds != beforeWork {
		t.Fatalf("展开嵌套工具组后 TurnWork 外壳不应重建: before=%d, got=%d", beforeWork, workRebuilds)
	}
	assertReactiveClean(t, tt)
}

func TestRunningTopLevelToolGroupClickSurvivesStreaming(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	s.threads = []Thread{{ID: "t1", IsRunning: true}}

	tools := []Message{
		{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "顶层推理初始", TurnIndex: 1},
		{ID: "tool1", Role: "tool", ToolName: "Read", ToolStatus: "running", ToolInput: `{"file_path":"a.go"}`, Text: "正在读", TurnIndex: 1},
	}
	s.mu.Lock()
	s.messages = append([]Message(nil), tools...)
	s.mu.Unlock()

	var groupRebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.kind == timelineItemToolGroup && item.id == "toolgroup-r1" {
			groupRebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	rowSig := ui.NewSignalFunc(timelineRowData{
		item: timelineItem{
			kind:          timelineItemToolGroup,
			id:            "toolgroup-r1",
			groupID:       "toolgroup-r1",
			tools:         tools,
			groupExpanded: false,
		},
		liveID:          "r1",
		isLastAssistant: true,
	}, timelineRowDataEqual)

	tt := ui.NewTester(func() {
		mountTimelineRow(s, rowSig)
	}, 900, 400)
	tt.Frame()
	tt.Frame()
	if groupRebuilds != 1 {
		t.Fatalf("顶层工具组初始挂载次数 = %d, want 1", groupRebuilds)
	}

	headerRect, ok := tt.Find("思考 · 读取")
	if !ok {
		t.Fatalf("找不到顶层工具组标题: %v", tt.Texts())
	}
	pt := ui.Point{X: headerRect.X + headerRect.W/2, Y: headerRect.Y + headerRect.H/2}
	tt.Press(pt, 0)

	for i := 1; i <= 3; i++ {
		nextTools := append([]Message(nil), tools...)
		nextTools[0].Text = fmt.Sprintf("顶层推理初始\n追加内容-%d", i)
		s.mu.Lock()
		s.messages = nextTools
		s.mu.Unlock()
		rowSig.Set(timelineRowData{
			item: timelineItem{
				kind:          timelineItemToolGroup,
				id:            "toolgroup-r1",
				groupID:       "toolgroup-r1",
				tools:         nextTools,
				groupExpanded: false,
			},
			liveID:          "r1",
			isLastAssistant: true,
		})
		tt.Frame()
		if groupRebuilds != 1 {
			t.Fatalf("流式更新期间顶层工具组不应重建: rebuilds=%d", groupRebuilds)
		}
	}

	tt.Release(pt)
	tt.Frame()
	tt.Frame()

	s.mu.Lock()
	open := s.expandedTool["toolgroup-r1"]
	s.mu.Unlock()
	if !open {
		t.Fatalf("按住期间流式更新后释放鼠标应展开顶层工具组, rebuilds=%d", groupRebuilds)
	}
	assertReactiveClean(t, tt, "timeline_rows_tool_group", "timeline_rows_context")
}

func TestExpandedToolBeatClickSurvivesSiblingBeatStreaming(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"

	r1 := Message{ID: "r1", Role: "assistant", Kind: "reasoning", Text: "第一节拍思考", TurnIndex: 1}
	read1 := Message{ID: "tool1", Role: "tool", ToolName: "Read", ToolStatus: "done", ToolInput: `{"file_path":"service.go"}`, Text: "func Serve() {}\n", TurnIndex: 1}
	r2 := Message{ID: "r2", Role: "assistant", Kind: "reasoning", Text: "第二节拍初始流式", TurnIndex: 1}
	allTools := []Message{r1, read1, r2}

	var beat1Rebuilds, beat2Rebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		switch item.id {
		case "beat-1":
			beat1Rebuilds++
		case "beat-2":
			beat2Rebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	makeRow1 := func(tools []Message) timelineRowData {
		return timelineRowData{
			item: timelineItem{
				kind:          timelineItemToolBeat,
				id:            "beat-1",
				groupID:       "toolgroup-r1",
				groupExpanded: true,
				msg:           r1,
				beatTools:     []Message{read1},
				tools:         tools,
				isFirst:       true,
			},
			liveID: "r2",
		}
	}
	makeRow2 := func(tools []Message, curR2 Message) timelineRowData {
		return timelineRowData{
			item: timelineItem{
				kind:          timelineItemToolBeat,
				id:            "beat-2",
				groupID:       "toolgroup-r1",
				groupExpanded: true,
				msg:           curR2,
				tools:         tools,
				isLast:        true,
			},
			liveID:          "r2",
			isLastAssistant: true,
		}
	}

	row1Sig := ui.NewSignalFunc(makeRow1(allTools), timelineRowDataEqual)
	row2Sig := ui.NewSignalFunc(makeRow2(allTools, r2), timelineRowDataEqual)

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
			mountTimelineRow(s, row1Sig)
			mountTimelineRow(s, row2Sig)
		})
	}, 900, 500)
	tt.Frame()
	tt.Frame()
	if beat1Rebuilds != 1 || beat2Rebuilds != 1 {
		t.Fatalf("初始节拍挂载次数异常: beat1=%d, beat2=%d", beat1Rebuilds, beat2Rebuilds)
	}

	chipRect, ok := tt.Find("service.go")
	if !ok {
		t.Fatalf("找不到节拍 1 的工具胶囊: %v", tt.Texts())
	}
	pt := ui.Point{X: chipRect.X + chipRect.W/2, Y: chipRect.Y + chipRect.H/2}
	tt.Press(pt, 0)

	for i := 1; i <= 2; i++ {
		nextR2 := r2
		nextR2.Text = fmt.Sprintf("第二节拍初始流式\n同行增量-%d", i)
		nextAll := []Message{r1, read1, nextR2}
		row1Sig.Set(makeRow1(nextAll))
		row2Sig.Set(makeRow2(nextAll, nextR2))
		tt.Advance(20 * time.Millisecond)
		tt.Frame()
		if beat1Rebuilds != 1 || beat2Rebuilds != 1 {
			t.Fatalf("兄弟节拍流式更新期间不应重建节拍行: beat1=%d, beat2=%d", beat1Rebuilds, beat2Rebuilds)
		}
	}

	tt.Release(pt)
	tt.Frame()
	tt.Frame()

	if !s.toolMessageExpanded(read1) || !hasText(tt, "func Serve()") {
		t.Fatalf("按住节拍 1 胶囊期间兄弟节拍流式更新后释放应展开详情: expanded=%v, texts=%v", s.toolMessageExpanded(read1), tt.Texts())
	}
	assertReactiveClean(t, tt, "timeline_rows_turn_work", "timeline_rows_tool", "timeline_rows_context")
}

func TestRunningCommandCardClickAndHoverSurviveOutputStreaming(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	m := commandCardTestMessage("cmd-stream", "go test ./...", "running", 3*time.Second)
	s := commandCardTestState(m, commandCardTestActivity("go test ./...", true))
	t.Cleanup(s.close)
	s.expandedTool[m.ID] = true

	var cardRebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.id == m.ID {
			cardRebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	rowSig := ui.NewSignalFunc(timelineRowData{
		item: timelineItem{kind: timelineItemSingle, id: m.ID, msg: m},
	}, timelineRowDataEqual)

	tt := ui.NewTester(func() {
		mountTimelineRow(s, rowSig)
	}, 900, 500)
	tt.Frame()
	tt.Frame()
	if cardRebuilds != 1 {
		t.Fatalf("命令卡片初始挂载次数 = %d, want 1", cardRebuilds)
	}

	title := commandCardTestTitle(m)
	commandCardHover(t, tt, title)
	if _, ok := tt.Find("终止此命令"); !ok {
		t.Fatalf("悬停命令卡片标题后应显示终止按钮: %v", tt.Texts())
	}

	m.Text += "\n实时输出第二行"
	rowSig.Set(timelineRowData{
		item: timelineItem{kind: timelineItemSingle, id: m.ID, msg: m},
	})
	tt.Frame()

	if !hasText(tt, "实时输出第二行") {
		t.Fatalf("流式 stdout 增量应显示在命令卡片输出区: %v", tt.Texts())
	}
	if _, ok := tt.Find("终止此命令"); !ok {
		t.Fatalf("流式 stdout 增量后悬停操作按钮不应消失: %v", tt.Texts())
	}
	if cardRebuilds != 1 {
		t.Fatalf("流式 stdout 增量不应重建命令卡片行: rebuilds=%d", cardRebuilds)
	}

	titleRect, ok := tt.Find(title)
	if !ok {
		t.Fatalf("找不到命令卡片标题 %q: %v", title, tt.Texts())
	}
	pt := ui.Point{X: titleRect.X + titleRect.W/2, Y: titleRect.Y + titleRect.H/2}
	tt.Press(pt, 0)

	m.Text += "\n实时输出第三行"
	rowSig.Set(timelineRowData{
		item: timelineItem{kind: timelineItemSingle, id: m.ID, msg: m},
	})
	tt.Frame()
	if cardRebuilds != 1 {
		t.Fatalf("按住标题期间流式 stdout 增量不应重建命令卡片行: rebuilds=%d", cardRebuilds)
	}

	tt.Release(pt)
	tt.Frame()
	tt.Frame()

	if s.toolMessageExpanded(m) {
		t.Fatalf("按住期间有 stdout 增量后释放应成功收起命令卡片")
	}
	assertReactiveClean(t, tt, "command_activity_view", "timeline_rows_context")
}

func TestHasExpandedChangedDetectsDefaultOpenCollapse(t *testing.T) {
	cases := []struct {
		name string
		prev map[string]bool
		curr map[string]bool
		want bool
	}{
		{
			name: "nil到显式收起",
			prev: nil,
			curr: map[string]bool{"g1": false},
			want: true,
		},
		{
			name: "空map到显式收起",
			prev: map[string]bool{},
			curr: map[string]bool{"g1": false},
			want: true,
		},
		{
			name: "显式收起到空map",
			prev: map[string]bool{"g1": false},
			curr: map[string]bool{},
			want: true,
		},
		{
			name: "显式收起到nil",
			prev: map[string]bool{"g1": false},
			curr: nil,
			want: true,
		},
		{
			name: "相同显式收起不变",
			prev: map[string]bool{"g1": false},
			curr: map[string]bool{"g1": false},
			want: false,
		},
		{
			name: "nil到空map等价无变化",
			prev: nil,
			curr: map[string]bool{},
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasExpandedChanged(tc.prev, tc.curr); got != tc.want {
				t.Fatalf("hasExpandedChanged(%v, %v) = %v, want %v", tc.prev, tc.curr, got, tc.want)
			}
		})
	}
}

func TestSingleReasoningHoldOpenCollapsesOnFirstClick(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := newAutoCollapseTestState(t, true)
	const msgID = "r-hold-single"
	t.Cleanup(func() {
		reasoningWasLiveMu.Lock()
		delete(reasoningWasLive, msgID)
		reasoningWasLiveMu.Unlock()
	})

	m := Message{
		ID:        msgID,
		Role:      "assistant",
		Kind:      "reasoning",
		Text:      "思考要旨第一行\n需要首击收起的思考正文",
		TurnIndex: 1,
	}
	rowSig := ui.NewSignalFunc(timelineRowData{
		item:   timelineItem{kind: timelineItemSingle, id: msgID, msg: m},
		liveID: msgID,
	}, timelineRowDataEqual)

	ids := make([]string, 0, 20)
	ids = append(ids, msgID)
	for i := 0; i < 19; i++ {
		ids = append(ids, fmt.Sprintf("pad-%d", i))
	}
	rowIDsSig := ui.NewSignalFunc(ids, slices.Equal[[]string])

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(800), style.Height(400)).Children(func() {
			listEl := ui.List(rowIDsSig, func(id string) string { return id }, func(id string, _ ui.ListRow) {
				if id == msgID {
					mountTimelineRow(s, rowSig)
					return
				}
				ui.Box().Key("box-"+id).Style(style.Height(80), style.Width(style.Fill)).Children(func() {
					ui.Text(id)
				})
			})
			listEl.Style(style.Width(800), style.Height(400))
			s.chatList.attach(listEl)
			ui.OnCleanup(func() {
				s.chatList.detach(listEl)
			})
		})
	}, 800, 400)

	tt.Frame()
	tt.Frame()
	if s.chatList.AtEnd() {
		t.Fatalf("预设占位列表位于顶部时 chatList.AtEnd() 应为 false")
	}
	if !hasText(tt, "需要首击收起的思考正文") {
		t.Fatalf("流式思考初始应保持展开: %v", tt.Texts())
	}

	m.IsFinal = true
	rowSig.Set(timelineRowData{
		item:   timelineItem{kind: timelineItemSingle, id: msgID, msg: m},
		liveID: "",
	})
	tt.Frame()
	tt.Frame()

	if !hasText(tt, "需要首击收起的思考正文") || !hasText(tt, "收起思考过程") {
		t.Fatalf("上滚翻阅时 live 结束应由 hold-open 保持展开: %v", tt.Texts())
	}

	clickText(t, tt, "收起思考过程")
	tt.Frame()

	if hasText(tt, "需要首击收起的思考正文") {
		t.Fatalf("处于 hold-open 的单条思考应在首次点击后立刻收起: %v", tt.Texts())
	}
	reasoningWasLiveMu.Lock()
	stillHeld := reasoningWasLive[msgID]
	reasoningWasLiveMu.Unlock()
	if stillHeld {
		t.Fatalf("首次点击收起后应清除 reasoningWasLive[%q]", msgID)
	}
	assertReactiveClean(t, tt, "timeline_rows_assistant", "timeline_rows_context")
}

func TestBackgroundWaitBarIgnoresUnrelatedSwarmActivityUpdates(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	s := backgroundWaitTestState(backgroundTasksTestBackground("bg1"))
	t.Cleanup(s.close)

	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.loadedFor = "t1"
	hp.setStateLocked(SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees: []SwarmBee{
			{ThreadID: "bee-done", Name: "Oak", Status: "completed", Activity: "旧活动", ToolCalls: 2},
		},
	})
	swarmPanelMu.Unlock()

	var waitRebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.kind == timelineItemBackgroundWait {
			waitRebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	rowSig := ui.NewSignalFunc(timelineRowData{
		item: backgroundWaitItem("t1"),
	}, timelineRowDataEqual)

	tt := ui.NewTester(func() {
		mountTimelineRow(s, rowSig)
	}, 800, 300)
	tt.Frame()
	tt.Frame()
	if waitRebuilds != 1 {
		t.Fatalf("等待条初始挂载次数 = %d, want 1", waitRebuilds)
	}

	barRect, ok := tt.Find("等待后台任务")
	if !ok {
		t.Fatalf("找不到等待后台任务条: %v", tt.Texts())
	}
	pt := ui.Point{X: barRect.X + barRect.W/2, Y: barRect.Y + barRect.H/2}
	tt.Press(pt, 0)

	swarmPanelMu.Lock()
	nextState := hp.state
	nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
	nextState.Bees[0].Activity = "更新后活动"
	nextState.Bees[0].ToolCalls = 9
	hp.setStateLocked(nextState)
	swarmPanelMu.Unlock()
	publishSwarmState(s)
	tt.Advance(20 * time.Millisecond)
	tt.Frame()

	if waitRebuilds != 1 {
		t.Fatalf("无关 Swarm 活动更新不应重建等待条: rebuilds=%d", waitRebuilds)
	}

	tt.Release(pt)
	tt.Frame()
	tt.Frame()

	if !s.composerView.backgroundTasksOpen {
		t.Fatalf("按住等待条期间触发无关 Swarm 更新后释放应仍打开后台任务浮层")
	}
	assertReactiveClean(t, tt, "timeline_background_tasks", "timeline_rows_context")
}
