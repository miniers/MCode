package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type semanticStatus int

const (
	semanticNeutral semanticStatus = iota
	semanticAccent
	semanticSuccess
	semanticWarning
	semanticDanger
)

// semanticStatusColor 将跨模块共用的状态语义映射到主题色。
func semanticStatusColor(status semanticStatus) s.Color {
	switch status {
	case semanticAccent:
		return s.Palette.Accent
	case semanticSuccess:
		return s.Palette.Success
	case semanticWarning:
		return s.Palette.Warning
	case semanticDanger:
		return s.Palette.Danger
	default:
		return s.Palette.TextMuted
	}
}

// kanbanColumnLabel 返回看板列的标准中文名称，未知列原样返回。
func kanbanColumnLabel(col string) string {
	switch col {
	case "todo":
		return locale.T("sideTaskTodo")
	case "in_progress":
		return locale.T("sideTaskInProgress")
	case "needs_you":
		return locale.T("sideTaskNeedsYou")
	case "review":
		return locale.T("sideTaskReview")
	case "done":
		return locale.T("sideTaskDone")
	default:
		return col
	}
}

// taskStatusLabel 返回任务状态（含列态 needs_you）的标准中文名称，未知状态原样返回。
func taskStatusLabel(status string) string {
	switch status {
	case "todo":
		return locale.T("sideTaskTodo")
	case "in_progress":
		return locale.T("sideTaskInProgress")
	case "needs_approval":
		return locale.T("sideTaskNeedsApproval")
	case "waiting":
		return locale.T("sideTaskWaiting")
	case "review":
		return locale.T("sideTaskReview")
	case "done":
		return locale.T("sideTaskDone")
	case "rejected":
		return locale.T("sideTaskRejected")
	case "failed":
		return locale.T("sideTaskFailed")
	case "cancelled":
		return locale.T("sideTaskCancelled")
	case "needs_you":
		return locale.T("sideTaskNeedsYou")
	default:
		return status
	}
}

// taskBadgeLabel 返回任务状态徽标的中文名称；未知状态与未知列返回空串。
func taskBadgeLabel(task KanbanTask) string {
	switch task.Status {
	case "waiting", "failed", "cancelled", "needs_approval", "rejected", "review", "done", "in_progress", "todo":
		return taskStatusLabel(task.Status)
	}
	col := kanbanDisplayColumn(task)
	switch col {
	case "todo", "in_progress", "needs_you", "review", "done":
		return kanbanColumnLabel(col)
	default:
		return ""
	}
}

// taskStatusSemantic 返回看板列与任务状态对应的语义色。
func taskStatusSemantic(status string) semanticStatus {
	switch status {
	case "in_progress", "review":
		return semanticAccent
	case "needs_you", "needs_approval", "rejected":
		return semanticWarning
	case "done":
		return semanticSuccess
	case "failed":
		return semanticDanger
	case "todo", "waiting", "cancelled":
		return semanticNeutral
	default:
		return semanticNeutral
	}
}

// goalStatusLabel 返回目标状态的标准中文名称，未知状态统一返回「处理中」。
func goalStatusLabel(status string) string {
	switch status {
	case "planning":
		return locale.T("sideGoalPlanning")
	case "plan_failed":
		return locale.T("sideGoalPlanFailed")
	case "plan_review":
		return locale.T("sideGoalPlanReview")
	case "running":
		return locale.T("sideTaskInProgress")
	case "paused":
		return locale.T("sideGoalPaused")
	case "completed":
		return locale.T("sideTaskDone")
	case "cancelled":
		return locale.T("sideTaskCancelled")
	default:
		return locale.T("sideGoalProcessing")
	}
}

// goalStatusSemantic 返回目标状态对应的语义色。
func goalStatusSemantic(status string) semanticStatus {
	switch status {
	case "planning", "running":
		return semanticAccent
	case "plan_failed":
		return semanticDanger
	case "plan_review":
		return semanticWarning
	case "completed":
		return semanticSuccess
	case "paused", "cancelled":
		return semanticNeutral
	default:
		return semanticNeutral
	}
}

// automationRunStatusDict 返回自动化运行状态的中文名称与归类键。
func automationRunStatusDict(status string) (label string, kind string) {
	switch status {
	case "running":
		return locale.T("sideAutoRunRunning"), "running"
	case "succeeded", "success", "completed":
		return locale.T("sideAutoRunSucceeded"), "succeeded"
	case "failed", "error":
		return locale.T("sideTaskFailed"), "failed"
	case "skipped":
		return locale.T("sideAutoRunSkipped"), "stopped"
	case "stopped", "canceled", "cancelled":
		return locale.T("sideAutoRunStopped"), "stopped"
	case "":
		return locale.T("sideAutoRunUnknown"), ""
	default:
		return status, ""
	}
}

// automationCardStatus 生成自动化定义/卡片状态胶囊：运行中、已结束（含失败原因）或上次运行结果。
func automationCardStatus(auto Automation, running bool) (text string, kind string) {
	switch {
	case running || auto.LastRunStatus == "running":
		return locale.T("sideAutoRunRunning"), "running"
	case auto.Status == "completed":
		// 停止条件命中、迭代次数用尽或一次性调度跑完：任务已结束，不是暂停。
		return locale.T("sideTaskDone"), "succeeded"
	case !auto.Enabled && auto.Status == "failed" && auto.ConsecutiveFailures > 0:
		return locale.T("sideAutoPausedFailures"), "failed"
	case !auto.Enabled:
		return locale.T("sideGoalPaused"), "paused"
	case auto.LastRunStatus == "failed":
		return locale.T("sideAutoLastFailed"), "failed"
	case auto.LastRunStatus == "succeeded":
		return locale.T("sideAutoLastSucceeded"), "succeeded"
	case auto.LastRunStatus == "stopped", auto.LastRunStatus == "canceled", auto.LastRunStatus == "cancelled":
		return locale.T("sideAutoRunStopped"), "stopped"
	}
	return "", ""
}

// automationCardStatusColor 按自动化状态胶囊类别返回配色。
func automationCardStatusColor(kind string) s.Color {
	semantic := semanticNeutral
	switch kind {
	case "running":
		semantic = semanticAccent
	case "succeeded":
		semantic = semanticSuccess
	case "failed":
		semantic = semanticDanger
	case "paused":
		semantic = semanticWarning
	case "stopped":
		semantic = semanticNeutral
	}
	return semanticStatusColor(semantic)
}

// attentionKindTitle 返回收件箱事件类型的标准中文标题。
func attentionKindTitle(kind string) string {
	switch kind {
	case "thread_stalled":
		return locale.T("sideAttnThreadStalled")
	case "thread_failed":
		return locale.T("sideAttnThreadFailed")
	case "thread_quota":
		return locale.T("sideAttnThreadQuota")
	case "thread_approval":
		return locale.T("sideAttnThreadApproval")
	case "thread_land_conflict":
		return locale.T("sideAttnThreadLandConflict")
	case "kanban_failed":
		return locale.T("sideAttnKanbanFailed")
	case "kanban_needs_approval":
		return locale.T("sideAttnKanbanNeedsApproval")
	case "kanban_review":
		return locale.T("sideAttnKanbanReview")
	case "kanban_plan_failed":
		return locale.T("sideAttnKanbanPlanFailed")
	case "automation_failed":
		return locale.T("sideAttnAutoFailed")
	case "automation_finished":
		return locale.T("sideAttnAutoFinished")
	case "bee_failed":
		return locale.T("sideAttnBeeFailed")
	case "merge_review_pending":
		return locale.T("sideAttnMergeReview")
	case "design_awaiting_finalize":
		return locale.T("sideAttnDesignFinalize")
	case "thread_no_progress":
		return locale.T("sideAttnNoProgress")
	default:
		return kind
	}
}

// isStewardTaskOrigin 报告任务是否来自总管（owner）。
func isStewardTaskOrigin(origin string) bool {
	return origin == "owner"
}

// isStewardAutomationOrigin 报告自动化是否由总管（steward）创建。
func isStewardAutomationOrigin(origin string) bool {
	return origin == "steward"
}

// renderStewardOriginBadge 渲染轻量「总管」来源胶囊标签。
func renderStewardOriginBadge(key string) {
	ui.Row().Key(key).
		Label(key).
		Style(s.NoShrink(true), s.Padding(Space0, Space2), s.Radius(RadiusPill), s.Background(s.Palette.Text.Alpha(0.08)), s.Align(s.Center)).
		Children(func() {
			ui.Text(locale.T("sideStewardBadge")).
				Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
}
