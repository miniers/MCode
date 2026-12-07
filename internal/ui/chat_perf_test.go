package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

func TestBackgroundThreadCatalogUpdatesDoNotTriggerActiveChatOrSidebarRebuild(t *testing.T) {
	testenv.TempHome(t)
	setAppReduceMotion(t, false)

	now := time.Now()
	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "项目一", Path: t.TempDir()}},
		map[string][]Thread{
			"p1": {
				{ID: "t1", ProjectID: "p1", Title: "当前查看会话", UpdatedAt: now},
				{ID: "t2", ProjectID: "p1", Title: "后台运行会话 A", IsRunning: true, UpdatedAt: now.Add(-time.Second)},
				{ID: "t3", ProjectID: "p1", Title: "后台运行会话 B", IsRunning: true, UpdatedAt: now.Add(-2 * time.Second)},
			},
		},
	)
	fake.SetMessages("t1", []Message{
		{ID: "m1", Role: "user", Text: "查看进度", TurnIndex: 1},
		{ID: "m2", Role: "assistant", Text: "当前会话已就绪", TurnIndex: 1, IsFinal: true},
	})

	var chatApplies int
	prevChatHook := chatWatchApplyHook
	chatWatchApplyHook = func() { chatApplies++ }
	t.Cleanup(func() { chatWatchApplyHook = prevChatHook })

	s, view := buildRoot(fake, WithInitialThread("t1"))
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1280, 800)
	waitForThreadReady(t, tt, s)
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		ready := s.projectPathsMissing != nil
		s.mu.Unlock()
		return ready && hasText(tt, "当前会话已就绪")
	})
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()

	chatAppliesBefore := chatApplies
	composerBuildsBefore := 0
	prevCompHook := composerControlsRenderHook
	composerControlsRenderHook = func() { composerBuildsBefore++ }
	t.Cleanup(func() { composerControlsRenderHook = prevCompHook })

	for i := 0; i < 4; i++ {
		s.mu.Lock()
		for idx := range s.threads {
			if s.threads[idx].ID == "t2" || s.threads[idx].ID == "t3" {
				s.threads[idx].UpdatedAt = now.Add(time.Duration(i+1) * time.Second)
				s.threads[idx].Title = "后台运行会话更新"
				s.threads[idx].IsRunning = i%2 == 0
			}
		}
		s.mu.Unlock()
		s.publishCatalog()
		tt.Frame()
		tt.Advance(50 * time.Millisecond)
		tt.Frame()
	}

	if chatApplies != chatAppliesBefore {
		t.Fatalf("后台其他会话目录更新不应触发当前主时间线重建: before=%d after=%d", chatAppliesBefore, chatApplies)
	}
	if composerBuildsBefore != 0 {
		t.Fatalf("后台其他会话目录更新不应触发当前输入框快照重算: got=%d", composerBuildsBefore)
	}

	sidebarBuildsBefore := sidebarSnapshotBuilds.Load()
	bumpSidebarBeesSignal(s)
	bumpSidebarExtraSignal(s)
	tt.Frame()
	tt.Advance(50 * time.Millisecond)
	tt.Frame()
	if got := sidebarSnapshotBuilds.Load(); got != sidebarBuildsBefore {
		t.Fatalf("默认筛选下 bees/extra 信号不应重算侧栏全量快照: before=%d after=%d", sidebarBuildsBefore, got)
	}

	assertReactiveClean(t, tt, "chat.go", "sidebar.go", "composer.go")
}
