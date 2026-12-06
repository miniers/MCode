package mcodeui

import (
	"slices"
	"testing"
	"time"

	"mcode/internal/git"
)

func TestGitPaneReactiveClean(t *testing.T) {
	setAppReduceMotion(t, true)
	s, ps, h, client, dp, start := gitAllTimelineSetup(t, 760, 720)
	now := time.Now()
	client.log = []git.LogCommit{
		{SHA: "sha-1", Subject: "初始提交", AuthorTime: now.Add(-time.Hour)},
	}
	client.entries = []git.StatusEntry{
		{Path: "change.go", Worktree: 'M'},
	}
	ps.mu.Lock()
	ps.entries = slices.Clone(client.entries)
	ps.mu.Unlock()
	client.SetReviewSnapshot("git-test", "uncommitted", "", "", ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "head-1",
		Files: []ReviewFile{
			{Path: "change.go", Status: "M", Additions: 2, Deletions: 1},
		},
	})
	client.SetReviewSnapshot("git-test", "turn", "", "", ReviewSnapshot{
		Scope:        "turn",
		HeadRevision: "head-1",
		Files: []ReviewFile{
			{Path: "turn.go", Status: "M", Additions: 1},
		},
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
	gitHistoryWaitLoaded(t, h)
	waitFor(t, tt, func() bool { return hasText(tt, "change.go") })
	if rendered == 0 {
		t.Fatal("Git 变更行未渲染")
	}

	// 刷新状态但文件列表未变时，变更列表行不应重建。
	beforeRows := rendered
	invalidateGitPaneArea(s, "pane")
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if rendered != beforeRows {
		t.Fatalf("文件未变时刷新状态重建了变更列表行：before=%d after=%d", beforeRows, rendered)
	}

	// 工作区变更刷新后，节点头的增删行汇总应随之更新。
	if !hasText(tt, "+2") || !hasText(tt, "−1") {
		t.Fatalf("节点头初始统计缺失：texts=%v", tt.Texts())
	}
	client.SetReviewSnapshot("git-test", "uncommitted", "", "", ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "head-2",
		Files: []ReviewFile{
			{Path: "change.go", Status: "M", Additions: 9, Deletions: 4},
		},
	})
	s.loadDiff(ps.threadID, "")
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		return hasText(tt, "+9") && hasText(tt, "−4")
	})

	// 切换变更/历史页签（turn <-> all）。
	s.selectReviewScope(dp, "turn")
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		return !dp.loading && dp.scope == "turn"
	})
	s.selectReviewScope(dp, "all")
	tt.Advance(16 * time.Millisecond)
	waitFor(t, tt, func() bool { return hasText(tt, "change.go") })

	// 选中文件查看 diff。
	diffPanelMu.Lock()
	dp.gitDetail = "change.go"
	diffPanelMu.Unlock()
	invalidateGitPaneArea(s, "pane")
	tt.Advance(16 * time.Millisecond)
	tt.Frame()

	// 切换 ReduceMotion 时主内容区不应重建。
	beforeMade := tt.Stats().Made
	storeReduceMotion(false)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	storeReduceMotion(true)
	tt.Advance(16 * time.Millisecond)
	tt.Frame()
	if afterMade := tt.Stats().Made; afterMade != beforeMade {
		t.Fatalf("切换 ReduceMotion 不应重建主内容区：Made %d -> %d", beforeMade, afterMade)
	}

	assertReactiveClean(t, tt, "git_pane.go", "git_pane_history.go", "git_pane_diff.go", "git_pane_changes.go", "git_blame.go")
}
