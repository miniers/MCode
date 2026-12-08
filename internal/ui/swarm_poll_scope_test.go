package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

func TestSwarmMergeReviewSurvivesSwarmPoll(t *testing.T) {
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	initialState := SwarmState{
		LeadThreadID: "lead-review-poll",
		Available:    true,
		Enabled:      true,
		Bees: []SwarmBee{
			{
				ThreadID:     "bee-review",
				Index:        1,
				Name:         "ReviewBee",
				Status:       "completed",
				PendingMerge: true,
				Activity:     "初始审查活动",
				ToolCalls:    1,
				Tokens:       100,
			},
			{
				ThreadID:  "bee-run",
				Index:     2,
				Name:      "RunBee",
				Status:    "running",
				Activity:  "初始后台活动",
				ToolCalls: 2,
				Tokens:    120,
			},
		},
	}
	fake.SetSwarmState("lead-review-poll", initialState)

	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "lead-review-poll"

	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.open = true
	hp.loaded = true
	hp.loadedFor = "lead-review-poll"
	hp.reviewOpen = true
	hp.reviewBeeID = "bee-review"
	hp.reviewFiles = []git.FileDiff{
		{
			OldPath: "foo.go",
			NewPath: "foo.go",
			Status:  "modified",
			Hunks: []git.Hunk{
				{
					Header: "@@ -1,2 +1,2 @@",
					Lines: []git.Line{
						{Kind: ' ', Text: "package main", OldNo: 1, NewNo: 1},
						{Kind: '+', Text: "var ok = true", NewNo: 2},
					},
				},
			},
		},
	}
	hp.setStateLocked(initialState)
	swarmPanelMu.Unlock()

	var reviewBuilds int
	prevReviewHook := swarmMergeReviewRenderHook
	swarmMergeReviewRenderHook = func() { reviewBuilds++ }
	t.Cleanup(func() { swarmMergeReviewRenderHook = prevReviewHook })

	tt := ui.NewTesterWith(func() {
		s.init()
		renderSwarmMergeReview(s, initialState)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()

	if reviewBuilds != 1 {
		t.Fatalf("初始合并审查构建次数 = %d, want 1", reviewBuilds)
	}
	approveLabel := locale.T("swmApproveMerge")
	if err := tt.Focus(approveLabel); err != nil {
		t.Fatalf("聚焦批准合并按钮失败: %v", err)
	}
	if !tt.Focused(approveLabel) {
		t.Fatalf("期望批准合并按钮获得焦点")
	}

	swarmPanelMu.Lock()
	cr := hp.changeReview
	swarmPanelMu.Unlock()
	if cr == nil {
		t.Fatal("changeReview 未初始化")
	}
	cr.mu.Lock()
	initialView := cr.views["foo.go"]
	cr.mu.Unlock()
	if initialView == nil {
		t.Fatal("foo.go DiffState 未创建")
	}

	// 模拟 2 秒轮询：仅修改 bee 的 Activity、ToolCalls、Tokens。
	swarmPanelMu.Lock()
	nextState := hp.state
	nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
	nextState.Bees[0].Activity = "审查蜂更新活动"
	nextState.Bees[0].ToolCalls = 5
	nextState.Bees[0].Tokens = 300
	nextState.Bees[1].Activity = "新后台活动：正在扫描"
	nextState.Bees[1].ToolCalls = 9
	nextState.Bees[1].Tokens = 640
	hp.setStateLocked(nextState)
	swarmPanelMu.Unlock()

	invalidateSwarmState(s)
	tt.Frame()

	if reviewBuilds != 1 {
		t.Fatalf("轮询只改 Activity/ToolCalls/Tokens 时合并审查不应重建: builds=%d, want 1", reviewBuilds)
	}
	if !tt.Focused(approveLabel) {
		t.Fatalf("轮询后批准合并按钮应保留焦点")
	}
	cr.mu.Lock()
	afterView := cr.views["foo.go"]
	cr.mu.Unlock()
	if afterView != initialView {
		t.Fatalf("轮询不应重建 foo.go 的 DiffState")
	}

	// 验证审查关键字段变化时仍正常刷新。
	swarmPanelMu.Lock()
	approvedState := hp.state
	approvedState.Bees = append([]SwarmBee(nil), approvedState.Bees...)
	approvedState.Bees[0].PendingMerge = false
	approvedState.Bees[0].Merged = true
	approvedState.Bees[0].ReviewState = "approved"
	hp.setStateLocked(approvedState)
	swarmPanelMu.Unlock()

	invalidateSwarmState(s)
	tt.Frame()

	if reviewBuilds != 2 {
		t.Fatalf("合并状态变化后应刷新合并审查: builds=%d, want 2", reviewBuilds)
	}
	if !hasText(tt, locale.T("swmReviewMerged")) {
		t.Fatalf("合并状态变化后未显示 %q: %v", locale.T("swmReviewMerged"), tt.Texts())
	}

	assertReactiveClean(t, tt, "swarm.go")
}

func TestSwarmPanelSurvivesSwarmPoll(t *testing.T) {
	setAppReduceMotion(t, true)
	fake := NewFakeClient()
	initialState := SwarmState{
		LeadThreadID: "lead-panel-poll",
		Available:    true,
		Enabled:      true,
		Bees: []SwarmBee{
			{
				ThreadID:  "bee-1",
				Index:     1,
				Name:      "Aspen",
				Task:      "排查面板重建",
				Status:    "running",
				Activity:  "初始活动：正在读取代码",
				ToolCalls: 2,
				Tokens:    150,
			},
		},
	}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode-test", Path: "/path/to/test"}},
		map[string][]Thread{"p1": {{ID: "lead-panel-poll", ProjectID: "p1"}}},
	)
	fake.SetSwarmState("lead-panel-poll", initialState)

	s := newChatState(fake)
	t.Cleanup(s.close)
	s.selectedThreadID = "lead-panel-poll"

	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.open = true
	hp.loaded = true
	hp.loadedFor = "lead-panel-poll"
	hp.setStateLocked(initialState)
	swarmPanelMu.Unlock()

	var bodyBuilds, rowBuilds int
	prevBodyHook := swarmPanelBodyRenderHook
	prevRowHook := swarmBeeRowRenderHook
	swarmPanelBodyRenderHook = func() { bodyBuilds++ }
	swarmBeeRowRenderHook = func(SwarmBee) { rowBuilds++ }
	t.Cleanup(func() {
		swarmPanelBodyRenderHook = prevBodyHook
		swarmBeeRowRenderHook = prevRowHook
	})

	tt := ui.NewTesterWith(func() {
		s.init()
		renderSwarmPanel(s)
	}, 900, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()

	if bodyBuilds != 1 || rowBuilds != 1 {
		t.Fatalf("初始协作面板构建次数异常: body=%d row=%d, want 1/1", bodyBuilds, rowBuilds)
	}
	initialUsage := locale.T("swmUsageTools", "tokens", formatTokenCount(150), "tools", 2)
	if !hasText(tt, "初始活动：正在读取代码") || !hasText(tt, initialUsage) {
		t.Fatalf("初始协作面板行内容缺失: %v", tt.Texts())
	}

	if err := tt.Focus("#1 Aspen"); err != nil {
		t.Fatalf("聚焦 bee 行失败: %v", err)
	}
	if !tt.Focused("#1 Aspen") {
		t.Fatalf("期望 #1 Aspen 获得焦点")
	}

	// 模拟 2 秒轮询：仅修改运行中 bee 的 Activity、ToolCalls、Tokens。
	const nextActivity = "新活动：正在修改渲染作用域"
	swarmPanelMu.Lock()
	nextState := hp.state
	nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
	nextState.Bees[0].Activity = nextActivity
	nextState.Bees[0].ToolCalls = 7
	nextState.Bees[0].Tokens = 480
	hp.setStateLocked(nextState)
	swarmPanelMu.Unlock()

	invalidateSwarmState(s)
	tt.Frame()

	if bodyBuilds != 1 || rowBuilds != 1 {
		t.Fatalf("轮询只改 Activity/ToolCalls/Tokens 时面板与行不应重建: body=%d row=%d, want 1/1", bodyBuilds, rowBuilds)
	}
	if !tt.Focused("#1 Aspen") {
		t.Fatalf("轮询后 #1 Aspen 行应保留焦点")
	}
	nextUsage := locale.T("swmUsageTools", "tokens", formatTokenCount(480), "tools", 7)
	if !hasText(tt, nextActivity) {
		t.Fatalf("轮询后未刷新行活动文案 %q: %v", nextActivity, tt.Texts())
	}
	if !hasText(tt, nextUsage) {
		t.Fatalf("轮询后未刷新用量与工具次数 %q: %v", nextUsage, tt.Texts())
	}

	assertReactiveClean(t, tt, "swarm.go")
}

func TestSwarmQuestionBannerSurvivesSwarmPoll(t *testing.T) {
	setAppReduceMotion(t, true)
	const leadID = "lead-question-poll"
	fake := NewFakeClient()
	initialState := SwarmState{
		LeadThreadID: leadID,
		Available:    true,
		Enabled:      true,
		Bees: []SwarmBee{
			{
				ThreadID:  "h0",
				Name:      "疾风",
				Status:    "running",
				Activity:  "初始后台活动",
				ToolCalls: 1,
				Tokens:    80,
			},
			{
				ThreadID:  "h1",
				Name:      "快手",
				Status:    "running",
				Activity:  "等待回答",
				ToolCalls: 2,
				Tokens:    120,
				PendingQuestion: &SwarmBeeQuestion{
					RequestID: "req-1",
					Questions: []ApprovalQuestion{
						{
							ID:          "q1",
							Prompt:      "请选择处理方式",
							AllowsOther: true,
							Choices: []ApprovalQuestionChoice{
								{Label: "方案A"},
							},
						},
					},
				},
			},
		},
	}
	fake.SetSwarmState(leadID, initialState)
	fake.TriggerApprovals("h1", []Approval{{
		ThreadID:  "h1",
		RequestID: "req-1",
		Kind:      ApprovalKindQuestion,
		Questions: initialState.Bees[1].PendingQuestion.Questions,
	}})

	s := newChatState(fake)
	t.Cleanup(func() {
		closeEmbeddedBees(s)
		s.close()
		resetSwarmQuestionPopFor(leadID)
	})
	s.selectedThreadID = leadID
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.loadedFor = leadID
	hp.setStateLocked(initialState)
	swarmPanelMu.Unlock()
	closeSwarmFloatForBannerTest(t, leadID, initialState.Bees)

	var bannerBuilds int
	prevHook := swarmQuestionBannerRenderHook
	swarmQuestionBannerRenderHook = func() { bannerBuilds++ }
	t.Cleanup(func() { swarmQuestionBannerRenderHook = prevHook })

	tt := ui.NewTesterWith(func() {
		s.init()
		renderSwarmQuestionBanner(s)
	}, 900, 600, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	tt.Frame()

	// 等待子会话初始化完成，避免后续异步 selectThread 干扰状态。
	waitFor(t, tt, func() bool {
		child := existingEmbeddedBee(s, "h1")
		if child == nil {
			return false
		}
		child.mu.Lock()
		ready := child.watchStop != nil
		child.mu.Unlock()
		return ready
	})

	if bannerBuilds != 1 {
		t.Fatalf("初始提问横幅构建次数 = %d, want 1", bannerBuilds)
	}

	otherLabel := locale.T("tlApprovalOther")
	if err := tt.Focus(otherLabel); err != nil {
		t.Fatalf("聚焦其他输入框失败: %v", err)
	}
	tt.Type("前半段")
	if !tt.Focused(otherLabel) {
		t.Fatalf("输入前半段后输入框应保持焦点")
	}
	if !hasText(tt, "前半段") {
		t.Fatalf("输入框未显示前半段: %v", tt.Texts())
	}

	// 模拟 2 秒轮询：其他子代理及当前子代理的 Activity/ToolCalls/Tokens 变化。
	swarmPanelMu.Lock()
	nextState := hp.state
	nextState.Bees = append([]SwarmBee(nil), nextState.Bees...)
	nextState.Bees[0].Activity = "新后台活动：正在编译"
	nextState.Bees[0].ToolCalls = 9
	nextState.Bees[0].Tokens = 520
	nextState.Bees[1].Activity = "仍在等待用户输入"
	nextState.Bees[1].ToolCalls = 4
	nextState.Bees[1].Tokens = 210
	hp.setStateLocked(nextState)
	swarmPanelMu.Unlock()

	invalidateSwarmState(s)
	tt.Advance(16 * time.Millisecond)

	if bannerBuilds != 1 {
		t.Fatalf("轮询只改 Activity/ToolCalls/Tokens 时提问横幅不应重建: builds=%d, want 1", bannerBuilds)
	}
	if !tt.Focused(otherLabel) {
		t.Fatalf("轮询后提问卡输入框应保持焦点")
	}
	tt.Type("后半段")
	if !hasText(tt, "前半段后半段") {
		t.Fatalf("轮询后继续输入未拼接成功: %v", tt.Texts())
	}

	// 验证提问本身的状态变化（如已转交主线程）仍正常刷新。
	swarmPanelMu.Lock()
	fwdState := hp.state
	fwdState.Bees = append([]SwarmBee(nil), fwdState.Bees...)
	qCopy := *fwdState.Bees[1].PendingQuestion
	qCopy.Forwarded = true
	fwdState.Bees[1].PendingQuestion = &qCopy
	hp.setStateLocked(fwdState)
	swarmPanelMu.Unlock()

	invalidateSwarmState(s)
	tt.Frame()

	if bannerBuilds != 2 {
		t.Fatalf("提问状态变化后应刷新提问横幅: builds=%d, want 2", bannerBuilds)
	}
	if !hasText(tt, locale.T("swmQuestionForwarded")) {
		t.Fatalf("提问状态变化后未刷新为已转交提示: %v", tt.Texts())
	}

	assertReactiveClean(t, tt, "swarm_question_banner.go")
}
