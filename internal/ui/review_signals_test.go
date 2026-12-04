package mcodeui

import (
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
)

func TestReviewNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	setAppReduceMotion(t, true)
	s, ps, _, client, dp, _ := gitAllTimelineSetup(t, 640, 600)
	client.SetReviewSnapshot("git-test", "uncommitted", "", "", ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "review-head",
		Files:        []ReviewFile{{Path: "change.go", Status: "M", Additions: 1}},
	})
	ps.mu.Lock()
	ps.entries = []git.StatusEntry{{Path: "change.go", Worktree: 'M'}}
	ps.mu.Unlock()

	var builds atomic.Int32
	tt := ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		ui.Dynamic(func() {
			gitPaneAreaSignal(s, "pane").Get()
			builds.Add(1)
			renderDiffPanelBody(s)
		})
	}, 640, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "change.go") })
	before := builds.Load()
	if before == 0 {
		t.Fatal("差异面板未渲染")
	}

	s.invalidate()
	tt.Frame()
	if got := builds.Load(); got != before {
		t.Fatalf("无关 invalidate 重建了差异面板：before=%d after=%d", before, got)
	}

	diffPanelMu.Lock()
	dp.selectedPath = "change.go"
	diffPanelMu.Unlock()
	invalidateGitPaneArea(s, "pane")
	waitFor(t, tt, func() bool { return builds.Load() > before })
}
