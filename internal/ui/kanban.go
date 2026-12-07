package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	// kanbanBadgeIconSize 是任务卡状态徽标里的小图标边长。
	kanbanBadgeIconSize float32 = 10
	// kanbanDetailChromeHeight 是任务详情弹窗标题与底部操作占用的总高度。
	kanbanDetailChromeHeight float32 = 70
	// kanbanDetailLogMaxHeight 是详情里执行日志滚动区的最大高度。
	kanbanDetailLogMaxHeight float32 = 180
	// kanbanDetailDiffMaxHeight 是详情里改动差异滚动区的最大高度。
	kanbanDetailDiffMaxHeight float32 = 220
	// kanbanCardHoverBorder 是任务卡悬停时的描边宽度。
	kanbanCardHoverBorder float32 = 1.5
)

// filterKanbanTasks 按查询串过滤任务：标题、备注、最近活动或失败原因包含该串即保留，
// 不区分大小写；空串原样返回。
func filterKanbanTasks(tasks []KanbanTask, query string) []KanbanTask {
	query = strings.ToLower(strings.TrimSpace(query))
	if query == "" {
		return tasks
	}
	out := make([]KanbanTask, 0, len(tasks))
	for _, task := range tasks {
		if strings.Contains(strings.ToLower(task.Title), query) ||
			strings.Contains(strings.ToLower(task.Notes), query) ||
			strings.Contains(strings.ToLower(task.LastActivity), query) ||
			strings.Contains(strings.ToLower(task.LastFailureReason), query) {
			out = append(out, task)
		}
	}
	return out
}

func kanbanColumnLocalizedLabel(col string) string {
	switch col {
	case "todo":
		return locale.T("swmKanbanColTodo")
	case "in_progress":
		return locale.T("swmKanbanColInProgress")
	case "needs_you":
		return locale.T("swmKanbanColNeedsYou")
	case "review":
		return locale.T("swmKanbanColReview")
	case "done":
		return locale.T("swmKanbanColDone")
	default:
		return col
	}
}

// kanbanStatusLabel 返回任务状态的界面文案，未知状态原样返回。
func kanbanStatusLabel(status string) string {
	switch status {
	case "todo":
		return locale.T("swmKanbanColTodo")
	case "in_progress":
		return locale.T("swmKanbanColInProgress")
	case "needs_approval":
		return locale.T("swmKanbanStatusNeedsApproval")
	case "waiting":
		return locale.T("swmKanbanStatusWaiting")
	case "review":
		return locale.T("swmKanbanColReview")
	case "done":
		return locale.T("swmKanbanColDone")
	case "rejected":
		return locale.T("swmKanbanStatusRejected")
	case "failed":
		return locale.T("swmKanbanStatusFailed")
	case "cancelled":
		return locale.T("swmKanbanStatusCancelled")
	case "needs_you":
		return locale.T("swmKanbanColNeedsYou")
	default:
		return status
	}
}

func kanbanTaskBadgeLabel(task KanbanTask) string {
	switch task.Status {
	case "waiting", "failed", "cancelled", "needs_approval", "rejected", "review", "done", "in_progress", "todo":
		return kanbanStatusLabel(task.Status)
	}
	col := kanbanDisplayColumn(task)
	switch col {
	case "todo", "in_progress", "needs_you", "review", "done":
		return kanbanColumnLocalizedLabel(col)
	default:
		return ""
	}
}

func kanbanPriorityMeta(p string) (label string, icon *ui.SVG, colorFn func() s.Color, ok bool) {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "", "none":
		return "", nil, nil, false
	case "urgent":
		return locale.T("swmKanbanPriorityUrgent"), IconFlame(), ThemeDanger, true
	case "high":
		return locale.T("swmKanbanPriorityHigh"), IconChevronsUp(), ThemeWarning, true
	case "medium":
		return locale.T("swmKanbanPriorityMedium"), IconCircleSmall(), ThemeCaution, true
	case "low":
		return locale.T("swmKanbanPriorityLow"), IconCircleSmall(), ThemeAccent, true
	default:
		return p, IconCircleSmall(), ThemeSecondaryText, true
	}
}

// kanbanPriorityStyle 返回任务优先级的徽标样式：文案、图标与颜色。
// 服务端默认值是 "none"，此时 ok 为 false，卡片不渲染优先级徽标。
func kanbanPriorityStyle(p string) (label string, icon *ui.SVG, color s.Color, ok bool) {
	label, icon, colorFn, ok := kanbanPriorityMeta(p)
	if !ok {
		return "", nil, s.Color{}, false
	}
	return label, icon, colorFn(), true
}

// kanbanStatusColor 返回看板列对应的状态色。
func kanbanStatusColor(col string) s.Color {
	return semanticStatusColor(taskStatusSemantic(col))
}

// kanbanDisplayColumn 返回任务所在的展示列：优先服务端派生的 Column，
// 为空时才回退到原始 Status（Status 含 needs_approval、rejected 等非展示列值）。
func kanbanDisplayColumn(task KanbanTask) string {
	if task.Column != "" {
		return task.Column
	}
	return task.Status
}
