package mcodeui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func timelineTrackingSetupFake(t *testing.T, now time.Time, msgs []Message, swarm *SwarmState) (*FakeClient, *chatState) {
	t.Helper()
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	fake := NewFakeClient()
	th := Thread{
		ID:        "t1",
		ProjectID: "p1",
		Title:     "TimelineTracking",
		Provider:  "claude",
		UpdatedAt: now,
	}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {th}},
	)
	fake.messages["t1"] = msgs
	if swarm != nil {
		fake.SetSwarmState("t1", *swarm)
	}
	var state *chatState
	return fake, state
}

// TestTimelineBackgroundTaskBarClickExpands 验证时间线里的后台任务条点击后会展开详情内容。
func TestTimelineBackgroundTaskBarClickExpands(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	bg := Message{
		ID:         "bg-expand-1",
		Role:       "tool",
		Kind:       "tool",
		TurnIndex:  1,
		IsFinal:    true,
		ToolName:   "bash",
		ToolStatus: "background",
		ToolInput:  `{"command":"npm run build"}`,
		Text:       "npm run build\nBG-EXPAND-DETAIL-OUTPUT",
		CreatedAt:  now.Add(-5 * time.Second).Format(time.RFC3339Nano),
	}
	fake, _ := timelineTrackingSetupFake(t, now, []Message{
		{ID: "u1", Role: "user", Text: "启动后台任务", TurnIndex: 1, IsFinal: true},
		bg,
	}, nil)

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(cs *chatState) { s = cs }), 1000, 700, ui.TesterOptions{Now: now})
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitFor(t, tt, func() bool {
		return s != nil && hasText(tt, "npm run build")
	})

	if hasText(tt, "BG-EXPAND-DETAIL-OUTPUT") {
		t.Fatalf("初始状态下后台任务条应处于收起态：%v", tt.Texts())
	}

	verb, target, detail := toolCallTitle(bg)
	clickText(t, tt, toolCallRowLabel(verb, target, detail))
	waitFor(t, tt, func() bool {
		return s.toolMessageExpanded(bg) && hasText(tt, "BG-EXPAND-DETAIL-OUTPUT")
	})
}

// TestTimelineBackgroundTaskCPUUpdates 验证时间线后台任务条的 CPU 百分比在采样更新后自动刷新。
func TestTimelineBackgroundTaskCPUUpdates(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	bg := backgroundTasksTestBackgroundAt("bg-cpu-1", "npm run build", now.Add(-10*time.Second))
	fake, _ := timelineTrackingSetupFake(t, now, []Message{
		{ID: "u1", Role: "user", Text: "观察后台 CPU", TurnIndex: 1, IsFinal: true},
		bg,
	}, nil)
	fake.SetRunningCommandActivity("t1", map[string][]CommandProc{
		"bg-cpu-1": {{PID: 101, Command: "/go/compile -p ui", StartTime: now.Add(-10 * time.Second), CPUTime: time.Second, RSS: 4 << 20}},
	})

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(cs *chatState) { s = cs }), 1000, 700, ui.TesterOptions{Now: now})
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitFor(t, tt, func() bool { return s != nil && hasText(tt, "$ npm run build") })
	clickText(t, tt, "$ npm run build")
	waitFor(t, tt, func() bool {
		return commandActivitySnapshot(s, "bg-cpu-1").sampleCount > 0 && hasText(tt, "10%")
	})

	fake.SetRunningCommandActivity("t1", map[string][]CommandProc{
		"bg-cpu-1": {{PID: 101, Command: "/go/compile -p ui", StartTime: now.Add(-10 * time.Second), CPUTime: 2 * time.Second, RSS: 4 << 20}},
	})
	tt.Advance(commandActivityInterval + time.Second)
	waitFor(t, tt, func() bool {
		return hasText(tt, "33%") || (!hasText(tt, "10%") && commandActivitySnapshot(s, "bg-cpu-1").sampleCount >= 2)
	})
	gotCPU := fmt.Sprintf("%.0f%%", commandActivitySnapshot(s, "bg-cpu-1").cpu)
	if !hasText(tt, gotCPU) {
		t.Fatalf("CPU 更新为 %s 后界面未自动刷新：%v", gotCPU, tt.Texts())
	}
}

// TestTimelineSwarmCapsuleUpdatesStatusAndElapsed 验证时间线子代理胶囊推进时钟后耗时变化，
// 且子代理完成后胶囊状态变为已完成。
func TestTimelineSwarmCapsuleUpdatesStatusAndElapsed(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	started := now.Add(-5 * time.Second)
	fake, _ := timelineTrackingSetupFake(t, now, []Message{
		{ID: "u1", Role: "user", Text: "派发子代理", TurnIndex: 1, IsFinal: true, CreatedAt: now.Add(-10 * time.Second).Format(time.RFC3339Nano)},
		{ID: "a1", Role: "assistant", Text: "正在协作处理。", TurnIndex: 1, IsFinal: true},
	}, &SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees: []SwarmBee{
			{ThreadID: "b1", Name: "Birch", Status: "running", StartedAt: started},
		},
	})

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(cs *chatState) { s = cs }), 1000, 700, ui.TesterOptions{Now: now})
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitFor(t, tt, func() bool {
		return s != nil && hasText(tt, "Birch 运行中") && hasText(tt, "5s")
	})

	tt.Advance(3 * time.Second)
	tt.Frame()
	if !hasText(tt, "8s") {
		t.Fatalf("推进时钟 3s 后胶囊耗时应更新为 8s：%v", tt.Texts())
	}

	finishedAt := now.Add(3 * time.Second)
	fake.SetSwarmState("t1", SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees: []SwarmBee{
			{ThreadID: "b1", Name: "Birch", Status: "completed", StartedAt: started, FinishedAt: &finishedAt},
		},
	})
	fake.TriggerSwarmChange("t1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "Birch 已完成")
	})
}

// TestTimelineRowsNoUntrackedReads 检查含后台任务条、子代理胶囊、流式助手消息的时间线渲染后，
// Untracked() 中不含来自 internal/ui 行渲染代码的条目。
func TestTimelineRowsNoUntrackedReads(t *testing.T) {
	now := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	started := now.Add(-5 * time.Second)
	running := Thread{
		ID:        "t1",
		ProjectID: "p1",
		Title:     "UntrackedCheck",
		Provider:  "claude",
		UpdatedAt: now,
		IsRunning: true,
	}
	fake, _ := timelineTrackingSetupFake(t, now, []Message{
		{ID: "u0", Role: "user", Text: "初始消息", TurnIndex: 1, IsFinal: true, CreatedAt: now.Add(-20 * time.Second).Format(time.RFC3339Nano)},
	}, nil)
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)

	var s *chatState
	tt := ui.NewTesterWith(Root(fake, func(cs *chatState) { s = cs }), 1000, 700, ui.TesterOptions{Now: now})
	t.Cleanup(func() {
		if s != nil {
			s.close()
		}
	})
	waitFor(t, tt, func() bool {
		return s != nil && hasText(tt, "初始消息")
	})
	baseline := len(tt.Untracked())

	fake.SetSwarmState("t1", SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees: []SwarmBee{
			{ThreadID: "b1", Name: "Birch", Status: "running", StartedAt: started},
		},
	})
	fake.SetRunningCommandActivity("t1", map[string][]CommandProc{
		"bg-u1": {{PID: 101, Command: "/go/compile -p ui", StartTime: now.Add(-10 * time.Second), CPUTime: time.Second, RSS: 4 << 20}},
	})
	fake.TriggerUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   running,
		Messages: []Message{
			{ID: "u0", Role: "user", Text: "初始消息", TurnIndex: 1, IsFinal: true, CreatedAt: now.Add(-20 * time.Second).Format(time.RFC3339Nano)},
			{ID: "u1", Role: "user", Text: "检查未追踪读取", TurnIndex: 2, IsFinal: true, CreatedAt: now.Add(-10 * time.Second).Format(time.RFC3339Nano)},
			backgroundTasksTestBackgroundAt("bg-u1", "npm run build", now.Add(-10*time.Second)),
			{ID: "a1", Role: "assistant", Text: "流式输出片段", TurnIndex: 2, IsFinal: false},
		},
	})
	fake.TriggerSwarmChange("t1")

	waitFor(t, tt, func() bool {
		return hasText(tt, "流式输出片段") && hasText(tt, "Birch 运行中") && hasText(tt, "npm run build")
	})

	var rowUntracked []string
	var otherUntracked []string
	for _, entry := range tt.Untracked()[baseline:] {
		if strings.Contains(entry, "internal/ui/titlebar_inset.go:") ||
			strings.Contains(entry, "internal/ui/theme.go:316") ||
			!strings.Contains(entry, "internal/ui/") {
			otherUntracked = append(otherUntracked, entry)
		} else {
			rowUntracked = append(rowUntracked, entry)
		}
	}
	if len(otherUntracked) > 0 {
		t.Logf("过滤的非行渲染或窗级主题 Untracked 条目：%v", otherUntracked)
	}
	if len(rowUntracked) > 0 {
		t.Fatalf("时间线行渲染存在未追踪信号读取：%v", rowUntracked)
	}
}
