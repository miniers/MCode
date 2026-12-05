package mcodeui

import (
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

type stewardTaskWatchClient struct {
	*FakeClient
	mu    sync.Mutex
	stops int
}

func (f *stewardTaskWatchClient) WatchKanban(onChange func()) func() {
	stop := f.FakeClient.WatchKanban(onChange)
	return func() {
		stop()
		f.mu.Lock()
		f.stops++
		f.mu.Unlock()
	}
}

func (f *stewardTaskWatchClient) stopCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stops
}

func TestParseStewardResult(t *testing.T) {
	result, ok := parseStewardResult(`{"task":"task-1","thread":"thread-1","title":"整理任务","summary":"已完成","status":"done"}`)
	if !ok || result.Task != "task-1" || result.Thread != "thread-1" || result.Status != "done" {
		t.Fatalf("解析结果错误: %+v, %v", result, ok)
	}
	for _, text := range []string{"旧的纯文本结果", `{"task":"task-1","title":"缺少状态","summary":"结果"}`, `{"task":"task-1","thread":"thread-1","title":"错误状态","summary":"结果","status":"waiting"}`} {
		if _, ok := parseStewardResult(text); ok {
			t.Fatalf("无效结果不应解析成功: %q", text)
		}
	}
}

func TestStewardTaskBandApprovalStatus(t *testing.T) {
	s := newChatState(NewFakeClient())
	s.stewardTaskThreadID = "t1"
	s.stewardTask = stewardTaskSnapshot{ID: "task-1", Status: "needs_approval"}
	tt := ui.NewTester(func() { renderStewardTaskBand(s, "t1") }, 800, 300)
	if !hasText(tt, "待审批") || hasText(tt, "needs_approval") || hasText(tt, "—") {
		t.Fatalf("任务状态显示错误: %q", tt.Texts())
	}
}

func TestStewardTaskBandBackgroundPublish(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.mu.Lock()
	s.stewardTaskThreadID = "t1"
	s.stewardTask = stewardTaskSnapshot{ID: "task-1", Status: "in_progress", ResultSummary: "原状态"}
	s.mu.Unlock()

	tt := ui.NewTester(func() { renderStewardTaskBand(s, "t1") }, 800, 300)
	if !hasText(tt, "原状态") {
		t.Fatalf("初始任务信息带应显示原状态: %q", tt.Texts())
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		s.mu.Lock()
		s.stewardTask = stewardTaskSnapshot{ID: "task-1", Status: "done", ResultSummary: "新状态"}
		s.mu.Unlock()
		publishStewardState(s)
	}()
	<-done

	tt.Frame()
	if !hasText(tt, "新状态") || hasText(tt, "原状态") || hasText(tt, "取消任务") {
		t.Fatalf("后台发布后任务信息带未更新: %q", tt.Texts())
	}
}

func TestStewardTaskBandRefreshesOnKanbanChange(t *testing.T) {
	fake := &stewardTaskWatchClient{FakeClient: NewFakeClient()}
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "项目"}}, map[string][]Thread{
		"p1": {{ID: "t1", ProjectID: "p1", Title: "任务线程"}, {ID: "t2", ProjectID: "p1", Title: "其他线程"}},
	})
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "task-1", ThreadID: "t1", Status: "waiting", ResultSummary: "原状态"}}})
	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "原状态") && fake.KanbanBoardCalls() >= 2 })
	calls := fake.KanbanBoardCalls()
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "task-1", ThreadID: "t1", Status: "done", ResultSummary: "新状态"}}})
	fake.TriggerKanbanChange()
	waitFor(t, tt, func() bool { return hasText(tt, "新状态") && fake.KanbanBoardCalls() > calls })
	if hasText(tt, "原状态") {
		t.Fatalf("任务信息带未更新: %q", tt.Texts())
	}
	s.selectThread("t2")
	if got := fake.stopCount(); got != 1 {
		t.Fatalf("切换会话后停止订阅次数 = %d，期望 1", got)
	}
}

func TestStewardTaskResultOpensThreadAndShowsBand(t *testing.T) {
	fake := newStewardFakeClient("feed")
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "项目"}}, map[string][]Thread{
		"p1": {
			{ID: "feed", ProjectID: "p1", Title: "总管"},
			{ID: "task-thread", ProjectID: "p1", Title: "任务线程"},
			{ID: "other", ProjectID: "p1", Title: "其他线程"},
		},
	})
	resultText, _ := json.Marshal(stewardResult{Task: "task-1", Thread: "task-thread", Title: "整理任务", Summary: "已完成", Status: "done", Owner: true})
	fake.SetMessages("feed", []Message{{ID: "result-1", Role: "assistant", Kind: stewardResultKind, Text: string(resultText), TurnIndex: 1, IsFinal: true}})
	fake.SetMessages("task-thread", nil)
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "task-1", ThreadID: "task-thread", Status: "waiting", ResultSummary: "等待文件", WaitKind: "machine", WakeAt: time.Now().Add(time.Hour).Format(time.RFC3339)}}})

	state, view := buildRoot(fake, WithInitialThread("feed"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "整理任务") })
	if hasText(tt, "打开任务") {
		t.Fatal("用户任务结果不应显示打开任务按钮")
	}
	if !hasText(tt, "已完成") || hasText(tt, "整理任务：已完成") {
		t.Fatalf("用户任务结果应只显示摘要: %q", tt.Texts())
	}
	if err := tt.Click("整理任务"); err != nil {
		t.Fatalf("点击打开任务失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("kanban-task-detail")
		return ok
	})
	if selectedThreadForTest(state) != "feed" {
		t.Fatalf("点击结果胶囊不应直接切离当前会话: got %q", selectedThreadForTest(state))
	}
	if err := tt.Click("打开会话"); err != nil {
		t.Fatalf("点击打开会话失败: %v", err)
	}
	waitFor(t, tt, func() bool { return selectedThreadForTest(state) == "task-thread" && hasText(tt, "等待中") })
	if !hasText(tt, "等待文件") {
		t.Fatalf("任务信息带缺少结果摘要: %q", tt.Texts())
	}

	state.selectThread("other")
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if hasText(tt, "等待文件") || hasText(tt, "等待中") {
		t.Fatalf("切换线程后任务信息带仍存在: %q", tt.Texts())
	}
}

func TestStewardResultCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, role, text, want string
		system                 bool
	}{
		{"旧 JSON", "assistant", `{"task":"task-1","title":"整理任务","summary":"已完成","status":"done"}`, "整理任务：已完成", false},
		{"失败", "assistant", `{"task":"task-1","title":"整理任务","summary":"缺少文件","status":"failed","owner":true}`, "没能完成「整理任务」：缺少文件", false},
		{"系统消息", "system", "整理任务\n已完成", "整理任务\n已完成", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			msg := Message{ID: "result", Role: tc.role, Kind: stewardResultKind, Text: tc.text, IsFinal: true}
			tt := ui.NewTester(func() {
				renderMessageItem(s, msg, "", "", true, false, TokenUsage{}, 0, false)
			}, 800, 300)
			if !hasText(tt, tc.want) {
				t.Fatalf("结果正文不匹配: %q", tt.Texts())
			}
			if _, ok := tt.Find("sys-pill-result"); ok != tc.system {
				t.Fatalf("系统消息样式不匹配: %q", tt.Texts())
			}
		})
	}
}

func TestStewardTaskBandForSelectedThread(t *testing.T) {
	fake := NewFakeClient()
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "项目"}}, map[string][]Thread{
		"p1": {{ID: "t1", ProjectID: "p1", Title: "任务线程"}, {ID: "t2", ProjectID: "p1", Title: "其他线程"}},
	})
	wakeAt := "2026-11-09T12:00:00Z"
	fake.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "task-1", ThreadID: "t1", Status: "waiting", WaitKind: "machine", WakeAt: wakeAt}}})
	state, view := buildRoot(fake, WithInitialThread("t2"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return selectedThreadForTest(state) == "t2" })
	if hasText(tt, "等待中") || hasText(tt, "等待条件满足") {
		t.Fatalf("普通线程不应显示任务信息带: %q", tt.Texts())
	}

	state.selectThread("t1")
	waitFor(t, tt, func() bool {
		return hasText(tt, "等待中") && hasText(tt, "等待条件满足 · "+stewardWakeLocalTime(wakeAt))
	})
	state.selectThread("t2")
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if hasText(tt, "等待中") || hasText(tt, "等待条件满足 · "+stewardWakeLocalTime(wakeAt)) {
		t.Fatalf("切换到普通线程后任务信息带仍存在: %q", tt.Texts())
	}
}

func TestStewardResultPlainTextFallback(t *testing.T) {
	fake := NewFakeClient()
	fake.SetProjectsAndThreads([]Project{{ID: "p1", Name: "项目"}}, map[string][]Thread{
		"p1": {{ID: "feed", ProjectID: "p1", Title: "总管"}},
	})
	fake.SetMessages("feed", []Message{{ID: "result-1", Role: "assistant", Kind: stewardResultKind, Text: "旧的纯文本结果", TurnIndex: 1, IsFinal: true}})
	state, view := buildRoot(fake, WithInitialThread("feed"))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "旧的纯文本结果") })
	if hasText(tt, "打开任务") {
		t.Fatal("旧纯文本结果不应显示打开任务按钮")
	}
}

func TestUIReview12_TaskPageUsesByIDAndTooltip(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	longReason := "这是一个非常非常长在任务信息带宽度下一定会发生单行截断并触发完整悬停提示的等待文件同步完成说明文本用于验证超长原因展示"
	s.mu.Lock()
	s.stewardBoard.tasks = []KanbanTask{{ID: "task-1", ThreadID: "task-thread", Status: "in_progress", Column: "doing"}}
	s.stewardTaskThreadID = "task-thread"
	s.stewardTask = stewardTaskSnapshot{ID: "task-1", Status: "waiting", ResultSummary: longReason}
	s.mu.Unlock()

	resultText, _ := json.Marshal(stewardResult{Task: "task-1", Thread: "task-thread", Title: "整理任务", Summary: "已完成", Status: "done", Owner: true})
	msg := Message{ID: "r1", Role: "assistant", Kind: stewardResultKind, Text: string(resultText), IsFinal: true}
	tt := ui.NewTester(func() {
		renderStewardResult(s, msg, "", "", true, false, TokenUsage{}, 0, false)
		renderStewardTaskBand(s, "task-thread")
	}, 800, 400)
	tt.Frame()
	if !hasText(tt, "整理任务") || hasText(tt, "打开任务") {
		t.Fatalf("应使用实时任务芯片渲染结果: %v", tt.Texts())
	}
	if live, ok := s.stewardBoardTaskByID("task-1"); !ok || live.Status != "in_progress" || live.Column != "doing" {
		t.Fatalf("stewardBoardTaskByID 未命中实时任务: ok=%v, live=%+v", ok, live)
	}
	if acc, ok := tt.AccessNamed(longReason); !ok || acc.Description != longReason {
		t.Fatalf("任务信息带原因文本应带 Tooltip: ok=%v, acc=%+v", ok, acc)
	}
	rect, ok := tt.Find(longReason)
	if !ok {
		t.Fatalf("未找到任务信息带原因文本: %v", tt.Texts())
	}
	tt.MoveTo(ui.Point{X: rect.X + rect.W/2, Y: rect.Y + rect.H/2})
	tt.Frame()
	tt.Advance(time.Second)
	tt.Frame()
	if tip, hasTip := tt.AccessByRole(ui.RoleTooltip, ""); !hasTip || tip.Name != longReason {
		t.Fatalf("悬停截断原因文本后应显示完整 Tooltip %q, got hasTip=%v tip=%+v", longReason, hasTip, tip)
	}

	shortState := newChatState(NewFakeClient())
	t.Cleanup(shortState.close)
	shortState.mu.Lock()
	shortState.stewardTaskThreadID = "task-thread"
	shortState.stewardTask = stewardTaskSnapshot{ID: "task-1", Status: "waiting", ResultSummary: "等待文件同步完成"}
	shortState.mu.Unlock()
	shortTT := ui.NewTester(func() {
		renderStewardTaskBand(shortState, "task-thread")
	}, 800, 400)
	shortTT.Frame()
	if acc, ok := shortTT.AccessNamed("等待文件同步完成"); !ok || acc.Description != "" {
		t.Fatalf("未截断原因文本不应带 Tooltip: ok=%v, acc=%+v", ok, acc)
	}
	shortRect, ok := shortTT.Find("等待文件同步完成")
	if !ok {
		t.Fatalf("未找到短原因文本: %v", shortTT.Texts())
	}
	shortTT.MoveTo(ui.Point{X: shortRect.X + shortRect.W/2, Y: shortRect.Y + shortRect.H/2})
	shortTT.Frame()
	shortTT.Advance(time.Second)
	shortTT.Frame()
	if tip, hasTip := shortTT.AccessByRole(ui.RoleTooltip, ""); hasTip {
		t.Fatalf("未截断原因文本悬停时不应弹出 Tooltip, got tip=%+v", tip)
	}
}
