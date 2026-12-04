package mcodeui

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/testenv"
)

type gitPRFilterFake struct {
	*FakeClient
	mu           sync.Mutex
	prs          []git.PRSummary
	listQueries  []git.PRListQuery
	listHandler  func(git.PRListQuery) []git.PRSummary
	defaultView  string
	defaultCalls int
}

func (f *gitPRFilterFake) GitPRList(_ context.Context, _ string, q git.PRListQuery) ([]git.PRSummary, error) {
	f.mu.Lock()
	f.listQueries = append(f.listQueries, q)
	handler := f.listHandler
	prs := append([]git.PRSummary(nil), f.prs...)
	f.mu.Unlock()
	if handler != nil {
		return handler(q), nil
	}
	return prs, nil
}

func (f *gitPRFilterFake) GitPRDetail(_ context.Context, _ string, number int) (git.PRDetail, error) {
	return git.PRDetail{PRSummary: git.PRSummary{Number: number, Title: "详情", State: "open"}}, nil
}

func (f *gitPRFilterFake) queriesSnapshot() []git.PRListQuery {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]git.PRListQuery(nil), f.listQueries...)
}

type gitPRDefaultViewFake struct {
	*gitPRFilterFake
}

func (f *gitPRDefaultViewFake) GitPRDefaultView(_ context.Context, _ string) string {
	f.mu.Lock()
	f.defaultCalls++
	view := f.defaultView
	f.mu.Unlock()
	return view
}

func newGitPRFilterTestState(t *testing.T, client Client) *chatState {
	t.Helper()
	testenv.TempHome(t)
	s := newChatState(client)
	s.mu.Lock()
	s.selectedThreadID = "thread-1"
	s.threads = []Thread{{ID: "thread-1", ProjectID: "p1"}}
	s.mu.Unlock()
	t.Cleanup(func() { s.close() })
	return s
}

func TestGitPRFilterLocal(t *testing.T) {
	prs := []git.PRSummary{
		{Number: 1, Title: "Fix popover DPI", Author: "alice", BaseBranch: "main", HeadBranch: "fix/dpi", Labels: []string{"bug", "ui"}, IsDraft: false},
		{Number: 2, Title: "Draft sidebar", Author: "alice", BaseBranch: "main", HeadBranch: "wip/sidebar", Labels: []string{"ui"}, IsDraft: true},
		{Number: 3, Title: "MCP backoff", Author: "bob", BaseBranch: "release/v2", HeadBranch: "fix/mcp", Labels: []string{"bug"}, IsDraft: false},
		{Number: 4, Title: "Refactor parser", Author: "bob", BaseBranch: "main", HeadBranch: "chore/parser", Labels: []string{"perf"}, IsDraft: false},
	}

	got := filterGitPRs(prs, gitPRFilter{Author: "alice"})
	if len(got) != 2 || got[0].Number != 1 || got[1].Number != 2 {
		t.Fatalf("按作者过滤结果 = %+v", got)
	}

	got = filterGitPRs(prs, gitPRFilter{Author: "alice", HideDraft: true})
	if len(got) != 1 || got[0].Number != 1 {
		t.Fatalf("按作者+隐藏草稿过滤结果 = %+v", got)
	}

	got = filterGitPRs(prs, gitPRFilter{Label: "bug", Base: "release/v2"})
	if len(got) != 1 || got[0].Number != 3 {
		t.Fatalf("按标签+目标分支过滤结果 = %+v", got)
	}

	got = filterGitPRs(prs, gitPRFilter{Base: "main", HideDraft: true, Query: "PARSER"})
	if len(got) != 1 || got[0].Number != 4 {
		t.Fatalf("组合搜索词过滤结果 = %+v", got)
	}
}

func TestGitPRActiveFilterCount(t *testing.T) {
	cases := []struct {
		name      string
		prState   string
		author    string
		label     string
		base      string
		hideDraft bool
		want      int
	}{
		{"空状态与默认值", "", "", "", "", false, 0},
		{"显式 open 不计入", "open", "", "", "", false, 0},
		{"merged 计 1 项", "merged", "", "", "", false, 1},
		{"closed 计 1 项", "closed", "", "", "", false, 1},
		{"部分二级筛选", "open", "alice", "", "main", true, 3},
		{"全部筛选启用", "closed", "alice", "bug", "main", true, 5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := gitPRActiveFilterCount(tc.prState, tc.author, tc.label, tc.base, tc.hideDraft); got != tc.want {
				t.Fatalf("gitPRActiveFilterCount = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestGitPRDefaultViewSelection(t *testing.T) {
	t.Run("实现默认视图接口返回 mine", func(t *testing.T) {
		base := &gitPRFilterFake{
			FakeClient:  NewFakeClient(),
			defaultView: git.PRViewMine,
			prs: []git.PRSummary{
				{Number: 1, Title: "A", Author: "bob", BaseBranch: "release", Labels: []string{"ui", "bug"}},
				{Number: 2, Title: "B", Author: "alice", BaseBranch: "main", Labels: []string{"bug"}},
			},
		}
		f := &gitPRDefaultViewFake{gitPRFilterFake: base}
		s := newGitPRFilterTestState(t, f)
		s.openGitPRDialog()
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

		queries := base.queriesSnapshot()
		if len(queries) != 1 || queries[0].View != git.PRViewMine {
			t.Fatalf("列表请求 = %+v, 期望 View=%q", queries, git.PRViewMine)
		}
		st := getGitPRDialogState(s)
		st.mu.Lock()
		view := st.view
		authors := append([]string(nil), st.authorOpts...)
		labels := append([]string(nil), st.labelOpts...)
		bases := append([]string(nil), st.baseOpts...)
		st.mu.Unlock()
		if view != git.PRViewMine {
			t.Fatalf("st.view = %q, 期望 %q", view, git.PRViewMine)
		}
		if !slices.Equal(authors, []string{"alice", "bob"}) ||
			!slices.Equal(labels, []string{"bug", "ui"}) ||
			!slices.Equal(bases, []string{"main", "release"}) {
			t.Fatalf("缓存选项不正确: authors=%v labels=%v bases=%v", authors, labels, bases)
		}
	})

	t.Run("未实现默认视图接口回退 all", func(t *testing.T) {
		f := &gitPRFilterFake{FakeClient: NewFakeClient()}
		s := newGitPRFilterTestState(t, f)
		s.openGitPRDialog()
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

		queries := f.queriesSnapshot()
		if len(queries) != 1 || queries[0].View != git.PRViewAll {
			t.Fatalf("列表请求 = %+v, 期望 View=%q", queries, git.PRViewAll)
		}
	})
}

func TestGitPRViewStateAndLocalFilterBehavior(t *testing.T) {
	f := &gitPRFilterFake{
		FakeClient: NewFakeClient(),
		prs: []git.PRSummary{
			{Number: 11, Title: "Alice PR", Author: "alice", BaseBranch: "main", Labels: []string{"ui"}, State: "open"},
			{Number: 12, Title: "Bob PR", Author: "bob", BaseBranch: "dev", Labels: []string{"bug"}, State: "open"},
		},
	}
	s := newGitPRFilterTestState(t, f)
	s.openGitPRDialog()
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

	tt := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
	tt.Advance(time.Second)

	// 切换视图会重新请求列表。
	if err := tt.Click("待我评审"); err != nil {
		t.Fatalf("点击待我评审: %v", err)
	}
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
		return !st.listLoading && len(f.queriesSnapshot()) == 2
	})
	if got := f.queriesSnapshot()[1].View; got != git.PRViewReview {
		t.Fatalf("切换视图后请求 View = %q, 期望 %q", got, git.PRViewReview)
	}
	tt.Advance(time.Second)

	// 打开筛选浮层并切换状态会重新请求列表。
	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("打开筛选浮层: %v", err)
	}
	tt.Advance(time.Second)
	if err := tt.Click("已合并"); err != nil {
		t.Fatalf("切换状态已合并: %v", err)
	}
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
		return !st.listLoading && len(f.queriesSnapshot()) == 3
	})
	if got := f.queriesSnapshot()[2].State; got != "merged" {
		t.Fatalf("切换状态后请求 State = %q, 期望 merged", got)
	}
	tt.Advance(time.Second)

	// 切换作者只做本地过滤，不重新请求列表。
	if err := tt.Click("作者：alice"); err != nil {
		t.Fatalf("选择作者 alice: %v", err)
	}
	tt.Advance(time.Second)
	if n := len(f.queriesSnapshot()); n != 3 {
		t.Fatalf("切换作者不应重拉列表，当前请求数 = %d", n)
	}
	if !hasText(tt, "Alice PR") || hasText(tt, "Bob PR") {
		t.Fatalf("按作者本地过滤失败，当前文本: %v", tt.Texts())
	}
}

func TestGitPREmptyStates(t *testing.T) {
	t.Run("mine 与 all 空列表显示创建入口", func(t *testing.T) {
		for _, view := range []string{git.PRViewAll, git.PRViewMine} {
			base := &gitPRFilterFake{FakeClient: NewFakeClient(), defaultView: view}
			f := &gitPRDefaultViewFake{gitPRFilterFake: base}
			s := newGitPRFilterTestState(t, f)
			s.openGitPRDialog()
			waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

			tt := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
			tt.Advance(time.Second)
			if !hasText(tt, "没有开放的 PR") || !hasText(tt, "创建 PR") {
				t.Fatalf("view=%s 空态缺少期望文案: %v", view, tt.Texts())
			}
		}
	})

	t.Run("review 空列表只显示简短提示", func(t *testing.T) {
		base := &gitPRFilterFake{FakeClient: NewFakeClient(), defaultView: git.PRViewReview}
		f := &gitPRDefaultViewFake{gitPRFilterFake: base}
		s := newGitPRFilterTestState(t, f)
		s.openGitPRDialog()
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

		tt := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
		tt.Advance(time.Second)
		if !hasText(tt, "没有待你评审的 PR") {
			t.Fatalf("review 空态缺少期望文案: %v", tt.Texts())
		}
		if hasText(tt, "没有开放的 PR") || hasText(tt, "清除筛选") {
			t.Fatalf("review 空态不应显示其他空态文案: %v", tt.Texts())
		}
		createCount := 0
		for _, txt := range tt.Texts() {
			if txt == "创建 PR" {
				createCount++
			}
		}
		if createCount > 1 {
			t.Fatalf("review 空态不应渲染创建 PR 按钮，当前出现次数=%d: %v", createCount, tt.Texts())
		}
	})

	t.Run("筛选为空显示清除筛选并在非 open 时重拉", func(t *testing.T) {
		f := &gitPRFilterFake{
			FakeClient: NewFakeClient(),
			listHandler: func(q git.PRListQuery) []git.PRSummary {
				if q.State == "merged" {
					return nil
				}
				return []git.PRSummary{{Number: 1, Title: "Open PR", Author: "alice", State: "open"}}
			},
		}
		s := newGitPRFilterTestState(t, f)
		s.openGitPRDialog()
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

		st := getGitPRDialogState(s)
		st.mu.Lock()
		st.query = "keyword"
		st.prState = "merged"
		st.filterAuthor = "alice"
		st.mu.Unlock()
		s.fetchGitPRList()
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
			return !st.listLoading && len(f.queriesSnapshot()) == 2
		})

		tt := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
		tt.Advance(time.Second)
		if !hasText(tt, "没有符合筛选条件的 PR") || !hasText(tt, "清除筛选") {
			t.Fatalf("筛选空态缺少期望文案: %v", tt.Texts())
		}

		if err := tt.Click("清除筛选"); err != nil {
			t.Fatalf("点击清除筛选: %v", err)
		}
		waitGitPRDialog(t, s, func(st *gitPRDialogState) bool {
			return !st.listLoading && len(f.queriesSnapshot()) == 3
		})
		queries := f.queriesSnapshot()
		if len(queries) == 0 || queries[len(queries)-1].State != "" {
			t.Fatalf("清除筛选后应重拉 open 列表，实际查询: %+v", queries)
		}
		waitFor(t, tt, func() bool { return hasText(tt, "Open PR") })
		st.mu.Lock()
		cleared := st.query == "" && st.prState == "" && st.filterAuthor == "" && !st.hideDraft
		st.mu.Unlock()
		if !cleared {
			t.Fatal("清除筛选未重置全部查询与筛选条件")
		}
	})
}

func TestGitPRFilterPopoverAnimationSettles(t *testing.T) {
	f := &gitPRFilterFake{
		FakeClient: NewFakeClient(),
		prs: []git.PRSummary{
			{Number: 1, Title: "PR One", Author: "alice", BaseBranch: "main", Labels: []string{"ui"}, State: "open"},
		},
	}
	s := newGitPRFilterTestState(t, f)
	s.openGitPRDialog()
	waitGitPRDialog(t, s, func(st *gitPRDialogState) bool { return !st.listLoading })

	tt := ui.NewTester(func() { renderGitPRWindow(s) }, 1200, 800)
	tt.Advance(time.Second)
	if tt.FrameRequested() {
		t.Fatal("初始静止状态下不应继续请求下一帧")
	}

	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("打开筛选浮层: %v", err)
	}
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if !hasText(tt, "筛选条件") {
		t.Fatalf("筛选浮层未打开: %v", tt.Texts())
	}
	if tt.FrameRequested() {
		t.Fatal("筛选浮层打开动画结束后不应继续请求下一帧")
	}

	if err := tt.Click("筛选"); err != nil {
		t.Fatalf("关闭筛选浮层: %v", err)
	}
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()
	if hasText(tt, "筛选条件") {
		t.Fatalf("筛选浮层未关闭: %v", tt.Texts())
	}
	if tt.FrameRequested() {
		t.Fatal("筛选浮层关闭动画结束后不应继续请求下一帧")
	}
}
