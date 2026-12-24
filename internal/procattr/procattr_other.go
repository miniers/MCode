//go:build !windows

package procattr

import (
	"os/exec"
	"syscall"
	"time"
)

// configureShellCancel 让取消时整组结束：只结束外层 shell 的话，它启动的 npm、go 等子进程会继续运行。
// WaitDelay 限制等待输出管道的时间，避免留在后台的子进程一直占着管道，使 Wait 无法返回。
func configureShellCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}

// HideWindow 在非 Windows 平台上为空操作，直接返回 cmd，便于调用处无需分支。
func HideWindow(cmd *exec.Cmd) *exec.Cmd {
	return cmd
}

// TerminateOnCancel 让取消上下文时的子进程先收到 SIGTERM，给 git 清理锁文件的机会。
func TerminateOnCancel(cmd *exec.Cmd) *exec.Cmd {
	if cmd == nil {
		return cmd
	}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return cmd.Process.Signal(syscall.SIGTERM)
	}
	cmd.WaitDelay = 5 * time.Second
	return cmd
}
