package harness

import "strings"

// HardLockActive 报告本轮是否要拦截危险命令：看板任务执行会话且未获一次性解锁。
func (t Turn) HardLockActive() bool {
	return t.HardLocked && strings.TrimSpace(t.HardLockOverride) == ""
}

// AskWhenLocked 在硬锁生效时把完全访问降为逐次询问：CLI 的完全访问不经过 Approver，硬锁看不到命令。
// 会话仍是完全访问，Approver 会自动放行普通操作，用户不会多看到审批卡。
func (t Turn) AskWhenLocked() Turn {
	if !t.HardLockActive() {
		return t
	}
	if t.Mode == ModeFullAccess {
		t.Mode = ModeSupervised
	}
	if t.PlanExitMode == ModeFullAccess {
		t.PlanExitMode = ModeSupervised
	}
	return t
}
