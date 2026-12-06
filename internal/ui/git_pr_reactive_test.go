package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

func TestGitPRReactiveClean(t *testing.T) {
	files := []string{
		"git_pr_ui.go",
		"git_branch_popover.go",
		"git_pr_create_dialog.go",
		"git_pr_filter.go",
		"github_clone.go",
		"git_stash_ui.go",
	}

	// 1. PR 列表：在筛选框打字，断言筛选框仍有焦点且列表结果更新
	f := &gitPRDialogFake{FakeClient: NewFakeClient(), prs: []git.PRSummary{
		{Number: 1, Title: "alpha fix", State: "open"},
		{Number: 2, Title: "beta feature", State: "open"},
	}}
	s := newGitPRDialogTestState(t, f)
	s.openGitPRDialog()
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
		return st.selected == 1 && st.detail != nil && !st.detailLoading
	})
	ttPR := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
	ttPR.Advance(time.Second)
	searchLabel := locale.T("commonSearch")
	if err := ttPR.Click(searchLabel); err != nil {
		t.Fatalf("点击 PR 筛选框: %v", err)
	}
	ttPR.Type("beta")
	ttPR.Advance(100 * time.Millisecond)
	if !ttPR.Focused(searchLabel) {
		t.Fatal("PR 筛选框打字后失去焦点")
	}
	if !hasText(ttPR, "beta feature") || hasText(ttPR, "alpha fix") {
		t.Fatal("PR 列表未按筛选词更新")
	}
	assertReactiveClean(t, ttPR, files...)

	// 2. 分支浮层
	bf := &branchPopoverFake{newGitFakeClient()}
	bs := newChatState(bf)
	defer bs.close()
	p := branchPopoverFor(bs, "thread")
	p.loaded = true
	p.branches = []git.BranchInfo{
		{Name: "main", Head: true},
		{Name: "feat/reactive"},
	}
	openBranchPopover(bs, "thread")
	branchOpen := true
	ttBranch := ui.NewTester(func() { renderGitBranchPopoverContent(bs, "thread", 300, &branchOpen) }, 800, 600)
	ttBranch.Advance(time.Second)
	if !hasText(ttBranch, "feature/login") {
		t.Fatal("分支浮层未渲染分支")
	}
	assertReactiveClean(t, ttBranch, files...)

	// 3. 创建 PR 对话框：在标题里打字，断言输入保留
	cs, cps, cclient := gitPaneTestState(t)
	cclient.SetGenerateCommitMessageResult("feat: initial", nil)
	cps.state = GitState{WorkDir: "/repo", RemoteURL: "git@github.com:owner/repo.git", Branch: "feature/test", HasUpstream: true}
	openGitPRCreateDialog(cs, cps.threadID)
	d := cps.prCreate
	gitPaneWait(t, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return !d.generating })
	ttCreate := ui.NewTester(func() { renderGitPRCreateDialog(d) }, 800, 700)
	ttCreate.Advance(DurSheet)
	if err := ttCreate.Click(locale.T("gitPRTitlePlaceholder")); err != nil {
		t.Fatalf("点击创建 PR 标题框: %v", err)
	}
	ttCreate.Type(" custom")
	ttCreate.Advance(100 * time.Millisecond)
	d.mu.Lock()
	gotTitle := d.title
	d.mu.Unlock()
	if gotTitle != "feat: initial custom" {
		t.Fatalf("创建 PR 标题输入未保留: %q", gotTitle)
	}
	assertReactiveClean(t, ttCreate, files...)
}
