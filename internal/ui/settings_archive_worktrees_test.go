package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestArchiveWtSelectionSummary(t *testing.T) {
	items := []archiveWorktreeItem{
		{Path: "/wt/clean", Clean: true, SizeBytes: 100},
		{Path: "/wt/dirty", Clean: false, SizeBytes: 200},
		{Path: "/wt/inuse", Clean: true, InUse: true, SizeBytes: 50},
		{Path: "/wt/orphan", Orphan: true},
	}
	selected := map[string]bool{
		"/wt/clean":  true,
		"/wt/dirty":  true,
		"/wt/inuse":  true, // 使用中：即使被标记也应收割掉
		"/wt/orphan": false,
	}

	sel := archiveWtSelectedItems(items, selected)
	if len(sel) != 2 || sel[0].Path != "/wt/clean" || sel[1].Path != "/wt/dirty" {
		t.Fatalf("选中项错误: %+v", sel)
	}
	if got := archiveWtTotalSize(sel); got != 300 {
		t.Fatalf("总大小 = %d, want 300", got)
	}

	dirtyItems := archiveWtDirtyItems(sel)
	if len(dirtyItems) != 1 || dirtyItems[0].Path != "/wt/dirty" {
		t.Fatalf("脏改动项错误: %+v", dirtyItems)
	}
	if !archiveWtNeedsDirtyConfirm(sel) {
		t.Fatal("含有未提交改动时应需要额外确认")
	}
}

func TestArchiveWtCanConfirm(t *testing.T) {
	dirtySel := []archiveWorktreeItem{{Path: "/wt/dirty", Clean: false}}
	cleanSel := []archiveWorktreeItem{{Path: "/wt/clean", Clean: true}}
	orphanSel := []archiveWorktreeItem{{Path: "/wt/orphan", Orphan: true}}

	if archiveWtCanConfirm(dirtySel, false) {
		t.Fatal("含有未提交改动时必须先勾选确认丢弃")
	}
	if !archiveWtCanConfirm(dirtySel, true) {
		t.Fatal("已勾选确认丢弃后应可执行")
	}
	if !archiveWtCanConfirm(cleanSel, false) {
		t.Fatal("无未提交改动时无需额外确认")
	}
	if !archiveWtCanConfirm(orphanSel, false) {
		t.Fatal("孤立项无需脏改动确认")
	}
	if archiveWtCanConfirm(nil, true) {
		t.Fatal("未选择任何项时不可确认")
	}
	if archiveWtNeedsDirtyConfirm(cleanSel) || archiveWtNeedsDirtyConfirm(orphanSel) {
		t.Fatal("干净项与孤立项不应触发脏改动确认")
	}
}

func TestResetArchiveWorktreeState(t *testing.T) {
	globalArchiveWorktreeState.mu.Lock()
	globalArchiveWorktreeState.items = []archiveWorktreeItem{{Path: "/wt/a"}}
	globalArchiveWorktreeState.selected = map[string]bool{"/wt/a": true}
	globalArchiveWorktreeState.scanning = true
	globalArchiveWorktreeState.confirmOpen = true
	globalArchiveWorktreeState.confirmDirty = true
	globalArchiveWorktreeState.mu.Unlock()

	resetArchiveWorktreeStateForTest()

	globalArchiveWorktreeState.mu.Lock()
	defer globalArchiveWorktreeState.mu.Unlock()
	if globalArchiveWorktreeState.scanning || globalArchiveWorktreeState.confirmOpen ||
		globalArchiveWorktreeState.confirmDirty || len(globalArchiveWorktreeState.items) != 0 ||
		len(globalArchiveWorktreeState.selected) != 0 {
		// 只打印字段值，避免以值传递含锁的 archiveWorktreeState（go vet copylocks）。
		t.Fatalf("重置后状态未清空: scanning=%v confirmOpen=%v confirmDirty=%v items=%d selected=%d",
			globalArchiveWorktreeState.scanning, globalArchiveWorktreeState.confirmOpen,
			globalArchiveWorktreeState.confirmDirty, len(globalArchiveWorktreeState.items),
			len(globalArchiveWorktreeState.selected))
	}
}

func TestArchiveWorktreeCheckbox(t *testing.T) {
	t.Run("SingleSelectable", func(t *testing.T) {
		resetArchiveWorktreeStateForTest()
		t.Cleanup(resetArchiveWorktreeStateForTest)

		const wtPath = "/tmp/wt-alpha"
		globalArchiveWorktreeState.mu.Lock()
		globalArchiveWorktreeState.loaded = true
		globalArchiveWorktreeState.items = []archiveWorktreeItem{
			{Path: wtPath, Branch: "feat/alpha", RepoRoot: "/tmp/repo", SizeBytes: 1024, Clean: true},
		}
		globalArchiveWorktreeState.mu.Unlock()

		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		openSettingsSheet(st, "worktree", "")
		t.Cleanup(func() { closeSettingsSheet(st) })

		tt := ui.NewTester(func() { renderSettingsTreeSheet(st, sheetWorktree) }, 1000, 800)
		waitFor(t, tt, func() bool { return hasText(tt, wtPath) })
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		// sheet 标题与内部 section 不应重复出现「Worktree 清理」。
		titleCount := 0
		for _, txt := range tt.Texts() {
			if txt == "Worktree 清理" {
				titleCount++
			}
		}
		if titleCount != 1 {
			t.Fatalf("Worktree sheet 中「Worktree 清理」标题出现 %d 次，期望 1 次: %v", titleCount, tt.Texts())
		}

		// 未勾选前「清理所选」处于禁用态，点击不会弹出确认框。
		_ = tt.Click("清理所选")
		tt.Frame()
		globalArchiveWorktreeState.mu.Lock()
		confirmBefore := globalArchiveWorktreeState.confirmOpen
		globalArchiveWorktreeState.mu.Unlock()
		if confirmBefore {
			t.Fatal("未勾选任何 worktree 时「清理所选」应保持禁用")
		}

		if err := tt.Click("wt-alpha"); err != nil {
			t.Fatalf("点击 checkbox 失败: %v", err)
		}
		tt.Frame()

		globalArchiveWorktreeState.mu.Lock()
		checked := globalArchiveWorktreeState.selected[wtPath]
		globalArchiveWorktreeState.mu.Unlock()
		if !checked {
			t.Fatal("点击 checkbox 后 globalArchiveWorktreeState.selected 应变为 true")
		}

		if err := tt.Click("清理所选"); err != nil {
			t.Fatalf("点击「清理所选」失败: %v", err)
		}
		tt.Frame()
		globalArchiveWorktreeState.mu.Lock()
		confirmAfter := globalArchiveWorktreeState.confirmOpen
		globalArchiveWorktreeState.mu.Unlock()
		if !confirmAfter || !hasText(tt, "确认删除") {
			t.Fatalf("勾选后「清理所选」应变为可用并弹出确认框，texts: %v", tt.Texts())
		}
	})

	t.Run("BackendDuplicatePaths", func(t *testing.T) {
		resetArchiveWorktreeStateForTest()
		t.Cleanup(resetArchiveWorktreeStateForTest)

		const dupPath = "/tmp/wt-dup"
		fake := NewFakeClient()
		fake.scanWorktreesResult = []WorktreeInfo{
			{Path: dupPath, Branch: "feat/dup", ProjectPath: "/tmp/repo", SizeBytes: 2048, Clean: true},
			{Path: dupPath, Branch: "feat/dup", ProjectPath: "/tmp/repo", SizeBytes: 2048, Clean: true},
		}

		st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
		openSettingsSheet(st, "worktree", "")
		t.Cleanup(func() { closeSettingsSheet(st) })

		tt := ui.NewTester(func() { renderSettingsTreeSheet(st, sheetWorktree) }, 1000, 800)
		waitFor(t, tt, func() bool {
			globalArchiveWorktreeState.mu.Lock()
			ready := globalArchiveWorktreeState.loaded && !globalArchiveWorktreeState.scanning
			globalArchiveWorktreeState.mu.Unlock()
			return ready && hasText(tt, dupPath)
		})
		tt.Advance(300 * time.Millisecond)
		tt.Frame()

		globalArchiveWorktreeState.mu.Lock()
		itemCount := len(globalArchiveWorktreeState.items)
		globalArchiveWorktreeState.mu.Unlock()
		if itemCount != 1 {
			t.Fatalf("后端返回重复路径时 UI 应去重为 1 项，实际 %d 项", itemCount)
		}

		if err := tt.Click("wt-dup"); err != nil {
			t.Fatalf("点击重复路径去重后的 checkbox 失败: %v", err)
		}
		tt.Frame()

		globalArchiveWorktreeState.mu.Lock()
		checked := globalArchiveWorktreeState.selected[dupPath]
		globalArchiveWorktreeState.mu.Unlock()
		if !checked {
			t.Fatal("后端返回重复路径时点击 checkbox 后 selected 应变为 true")
		}

		if err := tt.Click("清理所选"); err != nil {
			t.Fatalf("点击「清理所选」失败: %v", err)
		}
		tt.Frame()
		globalArchiveWorktreeState.mu.Lock()
		confirmOpen := globalArchiveWorktreeState.confirmOpen
		globalArchiveWorktreeState.mu.Unlock()
		if !confirmOpen || !hasText(tt, "确认删除") {
			t.Fatalf("勾选后「清理所选」应变为可用并弹出确认框，texts: %v", tt.Texts())
		}
	})
}
