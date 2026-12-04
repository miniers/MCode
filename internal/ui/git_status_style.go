package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"mcode/internal/git"
)

// gitGroupHeaderHeight 是 Git 改动分组标题的高度。
const gitGroupHeaderHeight float32 = 26

// gitStatusPresentation 是文件树、改动与 Git 面板共用的状态色来源。
func gitStatusPresentation(code byte) (letter string, color s.Color) {
	switch code {
	case 'M':
		return "M", ThemeWarning()
	case 'A':
		return "A", ThemeSuccess()
	case 'D':
		return "D", ThemeDanger()
	case 'R', 'C':
		return string(code), ThemeAccent()
	case '?':
		return "?", ThemeSuccess().Alpha(0.7)
	case 'U':
		return "!", ThemeDanger()
	default:
		return "", ThemeSecondaryText()
	}
}

func gitEntryConflicted(e git.StatusEntry) bool {
	return e.Index == 'U' || e.Worktree == 'U' ||
		(e.Index == 'A' && e.Worktree == 'A') || (e.Index == 'D' && e.Worktree == 'D')
}

func gitLaneColors() [6]s.Color {
	return [6]s.Color{ThemeAccent(), ThemeSuccess(), ThemeWarning(), ThemePlan(), ThemeCaution(), ThemeSecondaryText()}
}
