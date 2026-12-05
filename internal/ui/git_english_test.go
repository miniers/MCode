package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
)

func TestGitEnglishPaneRender(t *testing.T) {
	useTestLocale(t, "en")

	t.Run("toolbar and op banner", func(t *testing.T) {
		s, ps, _ := gitPaneTestState(t)
		state := GitState{WorkDir: "/repo", Branch: "feature", HasUpstream: true, Ahead: 2}
		ps.state = state
		ps.op = git.OpState{
			Kind:      git.OpRebase,
			Branch:    "feature",
			Onto:      "main",
			Step:      1,
			Total:     2,
			Conflicts: []git.ConflictFile{{Path: "conflict.go"}},
		}

		tt := ui.NewTester(func() {
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
				renderGitPaneToolbar(s, ps, ui.NewSignal(float32(600)))
				renderGitPaneOpBanner(s, ps)
			})
		}, 700, 200)

		for _, want := range []string{"Push ↑2", "Rebasing feature → main · 1/2", "· 1 conflict", "Resolve with AI", "Abort", "Skip", "Continue"} {
			if !hasText(tt, want) {
				t.Fatalf("英文 Git 面板缺少 %q: %v", want, tt.Texts())
			}
		}
		if _, ok := tt.AccessNamed("More Git actions"); !ok {
			t.Fatal("英文 Git 工具栏缺少无障碍按钮 More Git actions")
		}
		for _, unwanted := range []string{"推送 ↑2", "正在变基", "个冲突", "交给 AI 解决", "中止", "跳过", "继续", "Git 更多操作"} {
			if hasText(tt, unwanted) {
				t.Fatalf("英文 Git 面板不应出现中文 %q: %v", unwanted, tt.Texts())
			}
		}
	})

	t.Run("not repo empty state", func(t *testing.T) {
		s, _, _ := gitPaneTestState(t)
		tt := ui.NewTester(func() {
			renderGitPaneNotRepoEmpty(s, "git-test")
		}, 480, 240)

		for _, want := range []string{"Current directory is not a Git repository", "Initialize Git"} {
			if !hasText(tt, want) {
				t.Fatalf("英文非仓库空态缺少 %q: %v", want, tt.Texts())
			}
		}
		for _, unwanted := range []string{"当前目录不是 Git 仓库", "初始化 Git"} {
			if hasText(tt, unwanted) {
				t.Fatalf("英文非仓库空态不应出现中文 %q: %v", unwanted, tt.Texts())
			}
		}
	})
}

func TestGitEnglishCommitFilesPlural(t *testing.T) {
	useTestLocale(t, "en")

	if got := gitChangesCommitLabel(1, 1, false); got != "Commit 1 File" {
		t.Fatalf("staged=1 输出 = %q，期望 Commit 1 File", got)
	}
	if got := gitChangesCommitLabel(2, 2, false); got != "Commit 2 Files" {
		t.Fatalf("staged=2 输出 = %q，期望 Commit 2 Files", got)
	}
	if got := gitChangesCommitLabel(0, 1, false); got != "Commit All 1 File" {
		t.Fatalf("changed=1 输出 = %q，期望 Commit All 1 File", got)
	}
	if got := gitChangesCommitLabel(0, 2, false); got != "Commit All 2 Files" {
		t.Fatalf("changed=2 输出 = %q，期望 Commit All 2 Files", got)
	}
}
