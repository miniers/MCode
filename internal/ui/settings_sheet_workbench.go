package mcodeui

import (
	"mcode/internal/locale"
)

func worktreeCleanupCount(_ *SettingsState) string {
	globalArchiveWorktreeState.mu.Lock()
	defer globalArchiveWorktreeState.mu.Unlock()
	if !globalArchiveWorktreeState.loaded {
		return ""
	}
	return locale.T("setCoreWorktreeCount", "count", len(globalArchiveWorktreeState.items))
}

var sheetWorktree = settingsSheet{
	ID:       "worktree",
	Title:    "Worktree 清理",
	TitleKey: "setCoreSheetWorktree",
	Body: func(st *SettingsState) {
		renderArchiveWorktreeSectionWithTitle(st, "")
	},
}

func init() { settingsTreeSheetDefs = append(settingsTreeSheetDefs, sheetWorktree) }
