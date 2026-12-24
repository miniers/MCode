package harness

import "testing"

func TestAskWhenLocked(t *testing.T) {
	for _, tc := range []struct {
		name       string
		turn       Turn
		mode, exit PermissionMode
	}{
		{"锁定", Turn{HardLocked: true, Mode: ModeFullAccess, PlanExitMode: ModeFullAccess}, ModeSupervised, ModeSupervised},
		{"已解锁", Turn{HardLocked: true, HardLockOverride: "D-1", Mode: ModeFullAccess}, ModeFullAccess, ""},
		{"普通会话", Turn{Mode: ModeFullAccess}, ModeFullAccess, ""},
		{"其他档位不变", Turn{HardLocked: true, Mode: ModeReadOnly}, ModeReadOnly, ""},
	} {
		if got := tc.turn.AskWhenLocked(); got.Mode != tc.mode || got.PlanExitMode != tc.exit {
			t.Errorf("%s: Mode=%q PlanExitMode=%q，期望 %q %q", tc.name, got.Mode, got.PlanExitMode, tc.mode, tc.exit)
		}
	}
}
