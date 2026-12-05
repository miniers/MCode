package mcodeui

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
)

type uiReview12DiffClient struct {
	*gitDiffFakeClient
}

func (f *uiReview12DiffClient) GitDiscardFiles(_ context.Context, _ string, paths []string) (*git.Snapshot, error) {
	return f.snap, nil
}
func (f *uiReview12DiffClient) GitCommitIndex(context.Context, string, string, bool) (string, error) {
	f.record("commit")
	return "1234567", nil
}
func (f *uiReview12DiffClient) GitLastCommitMessage(context.Context, string) (string, error) {
	return "message", nil
}
func (f *uiReview12DiffClient) GitHeadPushed(context.Context, string) (bool, error) {
	return false, nil
}
func (f *uiReview12DiffClient) GitLog(context.Context, string, git.LogOptions) ([]git.LogCommit, error) {
	return nil, nil
}

func TestUIReview12ReviewDetailShowsUndo(t *testing.T) {
	s, ps, base := gitPaneTestState(t)
	root := t.TempDir()
	file := gitDiffFixture(t)
	base.state = GitState{WorkDir: root}
	base.entries = []git.StatusEntry{{Path: "a.go", Worktree: 'M'}}
	client := &uiReview12DiffClient{
		gitDiffFakeClient: &gitDiffFakeClient{
			gitPaneFakeClient: base,
			files:             []git.FileDiff{file},
			snap:              &git.Snapshot{Root: root},
		},
	}
	s.client = client
	t.Cleanup(func() { gitDiffStates.Delete(ps) })
	review := ReviewSnapshot{
		Scope:        "uncommitted",
		HeadRevision: "head",
		Files:        []ReviewFile{{Path: "a.go", Status: "M", Additions: 1, Deletions: 1}},
	}
	base.SetReviewSnapshot("git-test", "uncommitted", "", "", review)
	ps.mu.Lock()
	ps.state = base.state
	ps.entries = base.entries
	ps.mu.Unlock()
	dp := getDiffPanelState(s)
	dp.scope = "all"
	dp.gitDetail = "a.go"

	tt := ui.NewTester(func() { renderReviewPanel(s, dp) }, 900, 600)
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		reviewLoaded := !dp.loading && dp.snapshot.HeadRevision == review.HeadRevision
		diffPanelMu.Unlock()
		st := gitDiffStateFor(ps)
		st.mu.Lock()
		defer st.mu.Unlock()
		return reviewLoaded && st.view != nil && !st.loading
	})
	if _, ok := tt.Find("丢弃此块"); ok {
		t.Fatal("悬停前显示了丢弃此块")
	}
	hoverGitDiffHunk(t, tt, ps)
	if _, ok := tt.Find("丢弃此块"); !ok {
		t.Fatal("悬停后缺少丢弃此块")
	}
	review.HeadRevision = "next-head"
	base.SetReviewSnapshot("git-test", "uncommitted", "", "", review)
	s.loadDiff("git-test", "")
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		return !dp.loading && dp.snapshot.HeadRevision == review.HeadRevision
	})
	if err := tt.Click("丢弃此块"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "丢弃此块改动？") && hasText(tt, "确认丢弃")
	})
	clickWhenSettled(t, tt, "确认丢弃")
	waitFor(t, tt, func() bool {
		return hasText(tt, "已丢弃 1 块 ·") && hasText(tt, "撤销")
	})
}

func TestUIReview12ReviewDetailShowsForceConfirm(t *testing.T) {
	s, ps, base := gitPaneTestState(t)
	root := t.TempDir()
	file := gitDiffFixture(t)
	base.state = GitState{WorkDir: root, Branch: "main"}
	base.entries = []git.StatusEntry{{Path: "a.go", Worktree: 'M'}}
	s.client = &uiReview12DiffClient{
		gitDiffFakeClient: &gitDiffFakeClient{
			gitPaneFakeClient: base,
			files:             []git.FileDiff{file},
		},
	}
	t.Cleanup(func() { gitDiffStates.Delete(ps) })
	ps.mu.Lock()
	ps.state = base.state
	ps.entries = base.entries
	ps.forceOpen = true
	ps.forceBranch = "main"
	ps.mu.Unlock()
	dp := getDiffPanelState(s)
	dp.scope = "all"
	dp.gitDetail = "a.go"

	tt := ui.NewTester(func() { renderReviewPanel(s, dp) }, 900, 600)
	waitFor(t, tt, func() bool {
		return hasText(tt, "强制推送 main？")
	})
}

func TestUIReview12ConflictMenuClosesOnBulkResolve(t *testing.T) {
	_, ps, f, tt := newGitDiffTester(t, git.FileDiff{}, "<<<<<<< ours\nA\n=======\nB\n>>>>>>> theirs\n")
	conflicts := []git.ConflictFile{{Path: "a.go"}, {Path: "b.go"}}
	f.gitPaneFakeClient.paneMu.Lock()
	f.gitPaneFakeClient.op = git.OpState{Conflicts: conflicts}
	f.gitPaneFakeClient.paneMu.Unlock()
	ps.mu.Lock()
	ps.op.Conflicts = conflicts
	ps.mu.Unlock()
	invalidateGitPane(ps)
	tt.Frame()

	for _, tc := range []struct {
		label   string
		confirm string
	}{
		{label: "整个文件用 当前", confirm: "覆盖文件"},
		{label: "全部用 当前", confirm: "全部覆盖"},
	} {
		if err := tt.Click("差异菜单"); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		st := gitDiffStateFor(ps)
		if !st.menuOpen.Peek() {
			t.Fatalf("%s 前菜单未打开", tc.label)
		}
		if err := tt.Click(tc.label); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		if st.menuOpen.Peek() {
			t.Fatalf("点击 %s 后菜单应关闭", tc.label)
		}
		if !hasText(tt, tc.confirm) {
			t.Fatalf("点击 %s 后未弹出确认弹窗：%v", tc.label, tt.Texts())
		}
		if err := tt.Click(tc.confirm); err != nil {
			t.Fatal(err)
		}
		tt.Frame()
		waitFor(t, tt, func() bool {
			st.mu.Lock()
			defer st.mu.Unlock()
			return !st.pending && !st.loading
		})
	}
	f.diffMu.Lock()
	defer f.diffMu.Unlock()
	if !slices.Contains(f.diffCalls, "ours") {
		t.Fatalf("未触发按侧解决：%v", f.diffCalls)
	}
}

func TestUIReview12CommitBlockedWhileSyncing(t *testing.T) {
	s, ps, base := gitPaneTestState(t)
	s.client = &gitChangesFakeClient{gitPaneFakeClient: base}
	root := t.TempDir()
	ps.mu.Lock()
	ps.state = GitState{WorkDir: root}
	ps.entries = []git.StatusEntry{{Path: "a.txt", Worktree: 'M'}}
	ps.syncing = true
	ps.mu.Unlock()
	st := gitChangesStateFor(ps)
	st.mu.Lock()
	st.root = root
	st.draft = "fix: block during sync"
	st.autoGenerated = true
	st.mu.Unlock()

	tt := ui.NewTester(func() { renderGitComposerForTest(s, ps) }, 800, 600)
	tt.Frame()
	if node, ok := tt.AccessNamed("提交全部 1 个文件"); !ok || !node.Disabled {
		t.Fatalf("同步中提交按钮应禁用：%+v, ok=%v", node, ok)
	}
	if err := tt.Click("提交全部 1 个文件"); err != nil {
		t.Fatal(err)
	}
	tt.Key(ui.Cmd, ui.KeyEnter)
	tt.Frame()
	if err := tt.Click("提交选项"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if node, ok := tt.AccessNamed("提交并推送"); !ok || !node.Disabled {
		t.Fatalf("同步中提交并推送按钮应禁用：%+v, ok=%v", node, ok)
	}
	if err := tt.Click("提交并推送"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()

	base.paneMu.Lock()
	calls := slices.Clone(base.calls)
	base.paneMu.Unlock()
	if slices.Contains(calls, "commit") {
		t.Fatalf("同步进行中不应调用提交客户端：%v", calls)
	}
}

func TestUIReview12PRApproveAndMergeToasts(t *testing.T) {
	pr := git.PRDetail{PRSummary: git.PRSummary{Number: 42, State: "open"}}
	f := &gitPRDialogFake{FakeClient: NewFakeClient(), prs: []git.PRSummary{pr.PRSummary}, detail: pr}
	s := newGitPRDialogTestState(t, f)
	st := getGitPRDialogState(s)
	st.mu.Lock()
	st.open, st.threadID, st.selected = true, "thread-1", 42
	st.detail = &pr
	st.mu.Unlock()

	dp := getDiffPanelState(s)
	diffPanelMu.Lock()
	dp.scope, dp.prNumber = "pr", 42
	diffPanelMu.Unlock()

	if !submitReviewPR(s, dp, "thread-1", "approve") {
		t.Fatal("PR 批准未启动")
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		approveToast := s.toastMessage
		if approveToast == "已批准" {
			s.toastMessage = ""
			s.mu.Unlock()
			break
		}
		s.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("PR 批准后 toast = %q，期望 %q", approveToast, "已批准")
		}
		time.Sleep(time.Millisecond)
	}

	s.runGitPRAction("merge", "squash")
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
		return st.actionBusy == "" && !st.detailLoading && !st.listLoading
	})
	deadline = time.Now().Add(3 * time.Second)
	for {
		s.mu.Lock()
		mergeToast := s.toastMessage
		s.mu.Unlock()
		if mergeToast == "已合并" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("PR 合并后 toast = %q，期望 %q", mergeToast, "已合并")
		}
		time.Sleep(time.Millisecond)
	}
}
