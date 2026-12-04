package mcodeui

import (
	"testing"

	"mcode/internal/git"
)

func TestGitPaneNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	setAppReduceMotion(t, true)
	s, _, _, client, _, start := gitAllTimelineSetup(t, 480, 600)
	client.SetReviewSnapshot("git-test", "uncommitted", "", "", ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "head-1",
		Files:        []ReviewFile{{Path: "change.go", Status: "M"}},
	})

	rendered := 0
	prev := gitPaneTimelineRowRenderHook
	gitPaneTimelineRowRenderHook = func(path string) {
		if path == "change.go" {
			rendered++
		}
	}
	t.Cleanup(func() { gitPaneTimelineRowRenderHook = prev })

	tt := start()
	waitFor(t, tt, func() bool { return hasText(tt, "change.go") })
	before := rendered
	if before == 0 {
		t.Fatal("Git 变更行没有渲染")
	}
	s.invalidate()
	tt.Frame()
	if rendered != before {
		t.Fatalf("无关 invalidate 重建了变更行：before=%d after=%d", before, rendered)
	}
}

func TestGitPaneBackgroundStatusUpdateShows(t *testing.T) {
	setAppReduceMotion(t, true)
	s, _, _, client, _, start := gitAllTimelineSetup(t, 480, 600)
	tt := start()
	client.SetReviewSnapshot("git-test", "uncommitted", "", "", ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "head-2",
		Files: []ReviewFile{{
			Path:      "background-update.go",
			Status:    "M",
			Additions: 1,
			Deletions: 1,
		}},
	})
	client.paneMu.Lock()
	client.entries = []git.StatusEntry{{Path: "background-update.go", Worktree: 'M'}}
	client.paneMu.Unlock()
	s.loadDiff("git-test", "")
	waitFor(t, tt, func() bool { return hasText(tt, "background-update.go") })
}
