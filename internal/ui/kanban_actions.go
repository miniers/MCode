package mcodeui

import (
	"strings"

	"mcode/internal/kanban"
	"mcode/internal/locale"
)

// kanbanTaskBlockReason 从任务已有字段拼出阻塞原因，供「启动」按钮的提示展示。
func kanbanTaskBlockReason(task KanbanTask) string {
	var parts []string
	if task.Blocked && len(task.DependsOn) > 0 {
		parts = append(parts, locale.T("swmKanbanBlockDeps", "count", len(task.DependsOn)))
	}
	if task.LastFailureReason != "" {
		parts = append(parts, task.LastFailureReason)
	}
	for _, flag := range task.AttentionFlags {
		// 后端下发的关注标志是 snake_case 标识，这里转成界面文案
		switch flag {
		case "failed":
			parts = append(parts, locale.T("swmKanbanBlockFailed"))
		case "stuck":
			parts = append(parts, locale.T("swmKanbanBlockStuck"))
		case "awaiting_approval":
			parts = append(parts, locale.T("swmKanbanBlockApproval"))
		case "awaiting_input":
			parts = append(parts, locale.T("swmKanbanBlockInput"))
		case "needs_review":
			parts = append(parts, locale.T("swmKanbanBlockReview"))
		default:
			parts = append(parts, flag)
		}
	}
	return strings.Join(parts, locale.T("swmListSepSemi"))
}

// moveTargetOption 是移动菜单里的一个可选目标状态。
type moveTargetOption struct {
	status string
	label  string
	key    string
}

type kanbanTaskActions struct {
	primary string
	targets map[string]string
	menu    []moveTargetOption
}

// kanbanActions 为拖放和菜单计算相同的目标意图。
func kanbanActions(task KanbanTask, busy bool) kanbanTaskActions {
	actions := kanbanTaskActions{targets: make(map[string]string)}
	if busy {
		return actions
	}
	if task.CanStart {
		actions.primary = locale.T("swmKanbanActionStart")
	} else if task.CanReview || task.Status == "review" {
		actions.primary = locale.T("swmKanbanActionReview")
	} else if kanbanDisplayColumn(task) == "needs_you" {
		actions.primary = locale.T("swmKanbanActionHandle")
	}
	if task.CanStart && !task.Blocked && task.Status == "todo" && kanbanDisplayColumn(task) != "in_progress" {
		actions.targets["in_progress"] = "start"
	}
	if task.CanMove {
		for _, opt := range moveTargetOptions {
			if opt.status == "rejected" || opt.status == kanbanDisplayColumn(task) || !kanban.CanTransition(kanban.TaskStatus(task.Status), kanban.TaskStatus(opt.status)) {
				continue
			}
			intent := "move"
			if task.Status == "review" && opt.status == "done" {
				intent = "review"
			}
			actions.targets[opt.status] = intent
			actions.menu = append(actions.menu, moveTargetOption{status: opt.status, label: kanbanStatusLabel(opt.status), key: opt.key})
		}
	}
	if actions.targets["in_progress"] != "" {
		actions.menu = append(actions.menu, moveTargetOption{status: "in_progress", label: locale.T("swmKanbanColInProgress"), key: "kanban-move-in-progress"})
	}
	return actions
}

func kanbanTaskCanCancel(status string) bool {
	return status != string(kanban.TaskStatusCancelled) && kanban.CanTransition(kanban.TaskStatus(status), kanban.TaskStatusCancelled)
}

func (s *chatState) performKanbanTarget(task KanbanTask, target string) {
	ks := getKanbanState(s)
	switch kanbanActions(task, kanbanTaskBusy(ks, task.ID)).targets[target] {
	case "start":
		s.startTask(task.ID, task.Revision)
	case "move":
		s.moveTask(task.ID, target, task.Revision)
	case "review":
		s.openTaskDetail(task)
	}
}

// 可移动的目标状态选项（只存状态键，显示文案在取用时按当前语言解析）
var moveTargetOptions = []moveTargetOption{
	{status: "todo", key: "kanban-move-todo"},
	{status: "review", key: "kanban-move-review"},
	{status: "done", key: "kanban-move-done"},
	{status: "rejected", key: "kanban-move-rejected"},
}
