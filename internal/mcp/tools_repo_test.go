package mcp

import (
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"mcode/internal/repocache"
)

func TestRepoGitTool(t *testing.T) {
	t.Parallel()

	srvWithout, _, _ := setupTestMCP(t)
	if _, ok := srvWithout.registry.Get("repo_git"); ok {
		t.Fatal("repo_git 不应在未配置 RepoCache 时注册")
	}

	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary not found")
	}

	remoteDir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = remoteDir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.name", "test")
	runGit("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(remoteDir, "README.md"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "init repo")
	if err := os.WriteFile(filepath.Join(remoteDir, "README.md"), []byte("hello again\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", "README.md")
	runGit("commit", "-m", "second commit title")

	u := &url.URL{Scheme: "file", Path: filepath.ToSlash(remoteDir)}
	if !strings.HasPrefix(u.Path, "/") {
		u.Path = "/" + u.Path
	}

	cache := &repocache.Cache{
		Root: t.TempDir(),
		RemoteURL: func(host, path string) string {
			return u.String()
		},
	}
	srvWith, _, _ := setupTestMCPWithOptions(t, func(o *Options) {
		o.RepoCache = cache
	})
	if _, ok := srvWith.registry.Get("repo_git"); !ok {
		t.Fatal("repo_git 应在配置 RepoCache 时注册")
	}

	badRes := callWorkspaceHandler(t, srvWith, "repo_git", ToolContext{Server: srvWith}, map[string]any{
		"repo": "http://github.com/a/b",
		"args": []any{"log", "--oneline"},
	})
	if !badRes.IsError || toolErrorCode(badRes) != CodeInvalidArguments {
		t.Fatalf("非法 repo 应返回 %s 错误, 实际: %+v", CodeInvalidArguments, badRes)
	}

	okRes := callWorkspaceHandler(t, srvWith, "repo_git", ToolContext{Server: srvWith}, map[string]any{
		"repo": "github.com/owner/repo",
		"args": []any{"log", "--oneline"},
	})
	if okRes.IsError {
		t.Fatalf("repo_git 调用失败: %s", okRes.Text)
	}
	if !strings.Contains(okRes.Text, "second commit title") {
		t.Fatalf("输出缺少提交标题:\n%s", okRes.Text)
	}
}

func TestRepoGitTruncationHint(t *testing.T) {
	long := strings.Repeat("x", workspaceInlineMaxBytes+100)
	got := truncateRepoGitOutput(long)
	if !strings.HasSuffix(got, repoGitTruncationHint) || len(got) > workspaceInlineMaxBytes {
		t.Fatalf("长输出应带截断提示且不超过上限: len=%d", len(got))
	}
	short := "short output"
	if got := truncateRepoGitOutput(short); got != short || strings.Contains(got, repoGitTruncationHint) {
		t.Fatalf("短输出应保持不变: %q", got)
	}
}
