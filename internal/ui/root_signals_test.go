package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
)

type rootSignalsClient struct {
	*composerPRFlowFake
	update AppUpdateStatus
}

func (c *rootSignalsClient) LatestUpdate() AppUpdateStatus { return c.update }

func TestRootShellNotRebuiltByUnrelatedInvalidate(t *testing.T) {
	client := &rootSignalsClient{
		composerPRFlowFake: newComposerPRFlowFake(),
		update:             AppUpdateStatus{Available: true, Latest: "9.1.0"},
	}
	client.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "review", Column: "review"}}})
	client.setPRState("t1", git.PRThreadState{Number: 31}, true, nil)
	s, view := buildRoot(client, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(s.close)
	setAppReduceMotion(t, true)

	var footerBuilds, prBuilds int
	prevFooterHook, prevPRHook := sidebarUpdateCapsuleRenderHook, composerPRIdleRenderHook
	sidebarUpdateCapsuleRenderHook = func() { footerBuilds++ }
	composerPRIdleRenderHook = func() { prBuilds++ }
	t.Cleanup(func() {
		sidebarUpdateCapsuleRenderHook, composerPRIdleRenderHook = prevFooterHook, prevPRHook
	})

	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		_, badge := tt.Find("1")
		return hasText(tt, "9.1.0") && hasText(tt, "#31") && badge
	})
	beforeFooter, beforePR := footerBuilds, prBuilds
	if beforeFooter == 0 || beforePR == 0 {
		t.Fatalf("初次挂载计数：footer=%d，PR=%d", beforeFooter, beforePR)
	}
	s.invalidate()
	tt.Frame()
	if footerBuilds != beforeFooter || prBuilds != beforePR {
		t.Fatalf("全局刷新重建了底栏或 PR 栏：footer=%d→%d，PR=%d→%d", beforeFooter, footerBuilds, beforePR, prBuilds)
	}

	client.update.Latest = "9.2.0"
	bumpSidebarSettingsSignal(s)
	client.SetKanbanBoard(KanbanBoard{Tasks: []KanbanTask{{ID: "review", Column: "review"}, {ID: "next", Column: "review"}}})
	invalidateKanbanBadge(s)
	client.setPRState("t1", git.PRThreadState{Number: 32}, true, nil)
	refreshComposerPRThreadState(s, "t1")
	waitFor(t, tt, func() bool {
		_, badge := tt.Find("2")
		return hasText(tt, "9.2.0") && hasText(tt, "#32") && badge
	})
	if footerBuilds != beforeFooter {
		t.Fatalf("更新版本号重建了更新胶囊：footer=%d→%d", beforeFooter, footerBuilds)
	}

	client.update.Available = false
	bumpSidebarSettingsSignal(s)
	waitFor(t, tt, func() bool { return !hasText(tt, "9.2.0") })
	if !hasText(tt, "#32") {
		t.Fatal("版本胶囊隐藏后应保留 PR 栏")
	}
}
