package git

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// 复用上一次的 index 时，每次检查点的内容必须与完整哈希的结果一致。
func TestCheckpointReusedIndexMatchesFullSnapshot(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	r := NewRunner("", 4)
	run := func(args ...string) string {
		t.Helper()
		out, err := r.run(ctx, root, nil, append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(rel, content string) {
		t.Helper()
		p := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("init", "-q")
	write("a.txt", "0")
	write("dir/b.txt", "b\n")
	write(".gitignore", "*.log\n")
	run("add", "-A")
	run("commit", "-qm", "init")

	cached, err := r.gitPath(ctx, root, "mcode/checkpoint-index")
	if err != nil {
		t.Fatal(err)
	}
	normalizedCache := cached + "-normalized"
	check := func(step string) {
		t.Helper()
		reused, err := r.Checkpoint(ctx, root, "refs/mcode/test/reused", "reused")
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if _, err := os.Stat(cached); err != nil {
			t.Fatalf("%s: 未保存 index: %v", step, err)
		}
		// 规范化模式每次删掉缓存走完整哈希；测试文件都是 LF，两种模式结果应相同。
		_ = os.Remove(normalizedCache)
		full, err := r.CheckpointNormalized(ctx, root, "refs/mcode/test/full", "full")
		if err != nil {
			t.Fatalf("%s: %v", step, err)
		}
		if got, want := run("rev-parse", reused+"^{tree}"), run("rev-parse", full+"^{tree}"); got != want {
			t.Fatalf("%s: 复用 index 的结果 %s 与完整快照 %s 不一致", step, got, want)
		}
	}

	check("初始")
	// 紧接着写入同样长度的内容，文件大小与秒级时间都不变。
	for _, content := range []string{"1", "2", "3", "4", "5"} {
		write("a.txt", content)
		check("同长度改动 " + content)
	}
	write("new.txt", "new\n")
	write("x.log", "ignored\n")
	check("新增")
	if err := os.Remove(filepath.Join(root, "dir/b.txt")); err != nil {
		t.Fatal(err)
	}
	check("删除")
	run("add", "-A")
	run("add", "-f", "x.log")
	run("commit", "-qm", "second")
	check("HEAD 前进")
	write("x.log", "changed\n")
	check("已跟踪的忽略文件")
	run("update-index", "--assume-unchanged", "a.txt")
	write("a.txt", "9")
	check("assume-unchanged")
	run("update-index", "--no-assume-unchanged", "a.txt")
	run("reset", "-q", "--hard", "HEAD~1")
	check("HEAD 回退")
	if err := os.WriteFile(cached, []byte("broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	check("缓存损坏")
}
