package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// BenchmarkComposerKeystroke 测量约 200 条消息会话下输入框每次按键输入并推进一帧的耗时与分配。
func BenchmarkComposerKeystroke(b *testing.B) {
	lastModelSelectionMu.Lock()
	old := lastSelectionStatInterval
	lastSelectionStatInterval = time.Second
	lastModelSelectionMu.Unlock()
	b.Cleanup(func() {
		lastModelSelectionMu.Lock()
		lastSelectionStatInterval = old
		lastModelSelectionMu.Unlock()
	})
	aiWorktreeRedetectInterval = 5 * time.Second
	b.Cleanup(func() {
		aiWorktreeRedetectInterval = 0
	})

	fake := NewFakeClient()
	fake.SetProviders(benchSwarmProviders())
	fake.SetMessages(benchTimelineThreadID, benchTimelineMessages(b))

	var s *chatState
	view := Root(fake, func(cs *chatState) { s = cs })
	b.Cleanup(s.close)
	st := NewSettingsState(b.TempDir(), nil, s)
	setChatSettings(s, st)

	frozen := func() {
		c := ui.Current()
		c.DisableAnimations()
		view()
	}
	tt := ui.NewTester(frozen, 1920, 1080)
	waitBench(b, "会话选中与时间线消息加载", func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.selectedThreadID == benchTimelineThreadID && len(s.messages) >= benchTimelineToolCount
	})

	tt.Frame()
	tt.Frame()
	if err := tt.Click("消息输入框"); err != nil {
		b.Fatalf("点击消息输入框失败: %v", err)
	}
	tt.Frame()
	if !tt.Focused("消息输入框") {
		b.Fatal("消息输入框未获得焦点")
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tt.Type("a")
		tt.Frame()
	}
	b.StopTimer()
	s.mu.Lock()
	draftLen := len(s.draft)
	s.mu.Unlock()
	if draftLen == 0 {
		b.Fatal("基准执行后输入框草稿为空")
	}
}
