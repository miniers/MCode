package mcodeui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// TestTimelineStreamingAppendKeepsRowMounted 验证流式助手消息连续追加文本时，
// 该行只挂载一次而不重建，且界面能实时显示新增文本。
func TestTimelineStreamingAppendKeepsRowMounted(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	var a1Rebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.id == "a1" {
			a1Rebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	fake := NewFakeClient()
	running := Thread{ID: "t1", ProjectID: "p1", Title: "StreamKeepMounted", Provider: "claude", UpdatedAt: time.Now(), IsRunning: true}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "请流式输出", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "初始正文", TurnIndex: 1, IsFinal: false},
	}

	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "请流式输出") && a1Rebuilds > 0
	})
	advanceRevealFrames(tt)
	if !hasText(tt, "初始正文") {
		t.Fatalf("初始流式正文未显示：%v", tt.Texts())
	}

	before := a1Rebuilds
	chunks := []string{
		"第一段追加内容",
		"第二段追加内容",
		"第三段追加内容",
	}
	accumulated := "初始正文"
	for i, chunk := range chunks {
		accumulated += "\n\n" + chunk
		fake.TriggerUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   running,
			Messages: []Message{{ID: "a1", Role: "assistant", Text: accumulated, TurnIndex: 1, IsFinal: false}},
		})
		tt.Frame()
		advanceRevealFrames(tt)

		if a1Rebuilds != before {
			t.Fatalf("第 %d 次流式追加不应重建行：before=%d after=%d", i+1, before, a1Rebuilds)
		}
		if !hasText(tt, chunk) {
			t.Fatalf("第 %d 次流式追加后界面未出现 %q：%v", i+1, chunk, strings.Join(tt.Texts(), " | "))
		}
	}
}

// TestTimelineStreamingMentionAppendKeepsRowMounted 验证带激活 bee 提及的流式助手消息
// 连续追加文本时只重建正文块而不重建整行，且新文本可见、提及样式保持不变。
func TestTimelineStreamingMentionAppendKeepsRowMounted(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	var a1Rebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.id == "a1" {
			a1Rebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	bees := []SwarmBee{
		{ThreadID: "b1", Name: "Birch", Status: "running"},
	}
	fake := NewFakeClient()
	running := Thread{ID: "t1", ProjectID: "p1", Title: "StreamMentionKeepMounted", Provider: "claude", UpdatedAt: time.Now(), IsRunning: true}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	fake.SetSwarmState("t1", SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees:         bees,
	})
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "请流式输出", TurnIndex: 1, IsFinal: true},
	}

	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "请流式输出") && hasText(tt, "Birch 运行中")
	})

	initial := "先让 @Birch 检查"
	paraText := mentionParagraphLabel(initial, bees)
	iconSize := swarmMentionIconSize()

	fake.TriggerUpdate(ThreadUpdate{
		ThreadID: "t1",
		Thread:   running,
		Messages: []Message{{ID: "a1", Role: "assistant", Text: initial, TurnIndex: 1, IsFinal: false}},
	})
	waitFor(t, tt, func() bool {
		return a1Rebuilds > 0 && hasText(tt, paraText) && hasText(tt, mentionIconPlaceholder)
	})
	advanceRevealFrames(tt)

	before := a1Rebuilds
	chunks := []string{
		"第一段追加内容",
		"第二段追加内容",
		"第三段追加内容",
	}
	accumulated := initial
	for i, chunk := range chunks {
		accumulated += "\n\n" + chunk
		fake.TriggerUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   running,
			Messages: []Message{{ID: "a1", Role: "assistant", Text: accumulated, TurnIndex: 1, IsFinal: false}},
		})
		tt.Frame()
		advanceRevealFrames(tt)

		if a1Rebuilds != before {
			t.Fatalf("第 %d 次流式追加不应重建行：before=%d after=%d", i+1, before, a1Rebuilds)
		}
		if !hasText(tt, chunk) {
			t.Fatalf("第 %d 次流式追加后界面未出现 %q：%v", i+1, chunk, strings.Join(tt.Texts(), " | "))
		}
		if !hasText(tt, paraText) || !hasText(tt, mentionIconPlaceholder) {
			t.Fatalf("第 %d 次流式追加后提及样式丢失：%v", i+1, strings.Join(tt.Texts(), " | "))
		}
		icon, ok := tt.Find(mentionIconPlaceholder)
		if !ok || icon.W < iconSize-0.5 || icon.W > iconSize+0.5 {
			t.Fatalf("第 %d 次流式追加后提及头像占位异常：ok=%v icon=%+v wantSize=%v", i+1, ok, icon, iconSize)
		}
		nameBox, ok := tt.Find("Birch")
		if !ok || nameBox.W <= 0 {
			t.Fatalf("第 %d 次流式追加后提及名字未显示：ok=%v name=%+v", i+1, ok, nameBox)
		}
	}
}

// TestTimelineStreamingAppendAdvancesRevealBaseline 验证流式助手消息保持挂载追加文本时，
// revealProgress[id].shown 随当前可见正文同步推进，且不会触发整行重建。
func TestTimelineStreamingAppendAdvancesRevealBaseline(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, false)

	var a1Rebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.id == "a1" {
			a1Rebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	fake := NewFakeClient()
	running := Thread{ID: "t1", ProjectID: "p1", Title: "StreamRevealBaseline", Provider: "claude", UpdatedAt: time.Now(), IsRunning: true}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {running}},
	)
	initial := "初始正文\n```swarm\n{\"task\":\"检查\"}\n```"
	fake.messages["t1"] = []Message{
		{ID: "u1", Role: "user", Text: "请流式输出", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: initial, TurnIndex: 1, IsFinal: false},
	}

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "请流式输出") && a1Rebuilds > 0
	})
	advanceRevealFrames(tt)

	before := a1Rebuilds
	accumulated := initial
	for i, chunk := range []string{"第一段追加内容", "第二段追加内容"} {
		accumulated += "\n" + chunk
		fake.TriggerUpdate(ThreadUpdate{
			ThreadID: "t1",
			Thread:   running,
			Messages: []Message{{ID: "a1", Role: "assistant", Text: accumulated, TurnIndex: 1, IsFinal: false}},
		})
		tt.Frame()
		advanceRevealFrames(tt)

		if a1Rebuilds != before {
			t.Fatalf("第 %d 次流式追加不应重建行：before=%d after=%d", i+1, before, a1Rebuilds)
		}
		wantShown := len(stripSwarmFence(accumulated))
		s.mu.Lock()
		st := s.revealProgress["a1"]
		shown := 0
		if st != nil {
			shown = st.shown
		}
		s.mu.Unlock()
		if st == nil || shown != wantShown {
			t.Fatalf("第 %d 次追加后 revealProgress[\"a1\"].shown=%d，期望=%d", i+1, shown, wantShown)
		}
	}
}

// TestTimelineSessionUsageRowIgnoresDraftTyping 验证在输入框打字时，
// 时间线底部的会话统计行不会重建。
func TestTimelineSessionUsageRowIgnoresDraftTyping(t *testing.T) {
	t.Setenv("MCODE_DATA", t.TempDir())
	t.Cleanup(waitUIStateWrites)
	setAppReduceMotion(t, true)

	var usageRebuilds int
	prevHook := timelineRowRenderHook
	timelineRowRenderHook = func(item timelineItem) {
		if item.kind == timelineItemSessionUsage {
			usageRebuilds++
		}
	}
	t.Cleanup(func() { timelineRowRenderHook = prevHook })

	fake := NewFakeClient()
	fake.SetMessages("t1", []Message{
		{ID: "u1", Role: "user", Text: "统计测试", TurnIndex: 1, IsFinal: true},
		{ID: "a1", Role: "assistant", Text: "已完成", TurnIndex: 1, IsFinal: true},
	})
	fake.SetThreadUsage("t1", ThreadUsage{Total: TokenUsage{Input: 120, Output: 60}})

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1000, 700)

	statsLabel := locale.T("tlStatsTitle")
	waitFor(t, tt, func() bool {
		return hasText(tt, statsLabel) && usageRebuilds > 0
	})
	tt.Advance(3 * time.Second)
	tt.Frame()

	before := usageRebuilds
	for _, draft := range []string{"a", "ab", "abc"} {
		s.mu.Lock()
		s.draft = draft
		s.mu.Unlock()
		s.publishComposerInput()
		waitFor(t, tt, func() bool {
			return s.composerInputSignal().Peek().draft == draft
		})
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}

	if usageRebuilds != before {
		t.Fatalf("输入框打字不应重建会话统计行：before=%d after=%d", before, usageRebuilds)
	}
	if !hasText(tt, statsLabel) {
		t.Fatalf("打字后会话统计行应保持显示：%v", tt.Texts())
	}
}
