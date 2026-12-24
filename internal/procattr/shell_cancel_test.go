//go:build !windows

package procattr

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// 超时必须连子进程一起结束，并且不能因为子进程占着输出管道而一直等待。
func TestShellCommandCancelKillsChildren(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "survived")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	cmd := ShellCommand(ctx, "(sleep 2; touch '"+marker+"') & wait; echo done")
	started := time.Now()
	if _, err := cmd.CombinedOutput(); err == nil {
		t.Fatal("超时的命令应返回错误")
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("超时后仍等待子进程: %s", elapsed)
	}
	time.Sleep(2200*time.Millisecond - time.Since(started))
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("超时后子进程仍在运行")
	}
}
