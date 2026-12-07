package mcodeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/kanban"
	"mcode/internal/locale"
)

func tasksNeedsAttention(task KanbanTask) bool {
	if task.Status == "done" || task.Status == "cancelled" {
		return false
	}
	for _, flag := range task.AttentionFlags {
		switch flag {
		case kanban.AttentionFlagFailed, kanban.AttentionFlagAwaitingApproval, kanban.AttentionFlagAwaitingInput, kanban.AttentionFlagNeedsReview:
			return true
		}
	}
	return task.Status == "needs_approval" || task.Status == "failed" || task.Status == "review" || task.Column == "review" || task.Status == "needs_you" || task.Column == "needs_you" || task.Status == "rejected" || (task.Status == "waiting" && task.WaitKind == "human")
}

func tasksAttentionCount(board KanbanBoard) int {
	seen := make(map[string]bool)
	for _, task := range board.Tasks {
		if tasksNeedsAttention(task) {
			seen[task.ID] = true
		}
	}
	count := len(seen)
	for _, goal := range board.Goals {
		if goal.Status == "plan_review" {
			count++
		}
	}
	return count
}

func renderTasksWindowSidebar(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	c := ui.Current()
	if s != nil && s.uiContext() == nil {
		s.bindUIContext(c)
	}
	winSize := c.Size()
	ui.Column().Key("tasks-sidebar").Label("tasks-sidebar").Style(style.Width(TasksSidebarWidth), style.Height(style.Fill), style.Background(style.Palette.Background), style.Padding(Space3), style.Gap(Space5)).Children(func() {
		ui.Box().Key("tasks-sidebar-titlebar").Style(style.Height(HeaderHeight), style.Width(style.Fill)).DragWindow()
		ui.Column().Key("tasks-sidebar-destinations").Style(style.Width(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				kanbanStateSignal(s).Get()
				kanbanMu.Lock()
				destination := ks.destination
				kanbanMu.Unlock()
				unread, known := automationScopeUnread(s)
				if !known {
					unread = 0
				}
				attentionBadgeCount := tasksCenterAttentionBadgeCount(s, p.board, p.scopeID)
				tasksDestinationRow(s, destination, "attention", locale.T("sideTaskNeedsYou"), IconTray(), attentionBadgeCount)
				tasksDestinationRow(s, destination, "tasks", locale.T("sideFooterTasks"), IconColumns3(), 0)
				tasksDestinationRow(s, destination, "automations", locale.T("sideFooterAutomations"), IconByName("automation"), unread)
			})
		})
		ui.Column().Key("tasks-sidebar-projects").Style(style.MaxHeight(func() float32 { return float32(max(0, winSize.Get().Height/3)) }), style.Width(style.Fill)).Children(func() {
			ui.ScrollView().Key("tasks-sidebar-project-scroll").Children(func() {
				ui.Dynamic(func() {
					kanbanStateSignal(s).Get()
					tasksSidebarRow("tasks-sidebar-project-all", locale.T("sideTasksAllProjects"), 0, p.scopeID == "", nil, func() { s.setKanbanScope("", true) })
					s.mu.Lock()
					projects := append([]Project(nil), s.projects...)
					s.mu.Unlock()
					for _, project := range projects {
						project := project
						tasksSidebarRow("tasks-sidebar-project-"+project.ID, project.Name, 0, p.scopeID == project.ID, nil, func() { s.setKanbanScope(project.ID, false) })
					}
				})
			})
		})
		ui.Dynamic(func() {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			viewFilter := ks.viewFilter
			kanbanMu.Unlock()
			if p.destination == "automations" {
				renderAutomationSidebarSection(s)
			} else if p.destination == "tasks" {
				ui.Column().Key("tasks-sidebar-views").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
					tasksSidebarRow("tasks-sidebar-all-tasks", locale.T("sideTasksAllTasks"), 0, p.goalID == "" && viewFilter == "", nil, func() {
						kanbanMu.Lock()
						ks.goalID, ks.viewFilter = "", ""
						kanbanMu.Unlock()
						s.invalidateKanban()
					})
					tasksSidebarRow("tasks-sidebar-attention", locale.T("sideTasksAttentionTasks"), tasksAttentionCount(p.board), viewFilter == "attention", nil, func() {
						kanbanMu.Lock()
						ks.goalID, ks.viewFilter = "", "attention"
						kanbanMu.Unlock()
						s.invalidateKanban()
					})
					if len(p.board.Goals) > 0 {
						ui.Column().Key("tasks-sidebar-goals").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(Space5, 0, 0, 0)).Children(func() {
							ui.Text(locale.T("sideTasksSourceGoal")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
							ui.ScrollView().Key("tasks-sidebar-goals-scroll").Label("tasks-sidebar-goals-scroll").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
								for _, goal := range p.board.Goals {
									goal := goal
									title := goal.Title
									if title == "" {
										title = goal.Prompt
									}
									var confirm func()
									if goal.Status == "plan_review" {
										confirm = func() {
											kanbanMu.Lock()
											ks.goalID, ks.viewFilter, ks.goalDetailOpen = goal.ID, "", true
											kanbanMu.Unlock()
											s.invalidateKanban()
										}
									}
									tasksSidebarRow("tasks-sidebar-goal-"+goal.ID, title, 0, p.goalID == goal.ID, confirm, func() {
										kanbanMu.Lock()
										ks.goalID, ks.viewFilter, ks.goalDetailOpen = goal.ID, "", false
										kanbanMu.Unlock()
										s.invalidateKanban()
									})
								}
							})
						})
					}
				})
			}
		})
	})
}

func tasksDestinationRow(s *chatState, current, destination, title string, icon *ui.SVG, count int) {
	selected := current == destination
	rowAttrs := []style.Attr{style.Width(style.Fill), style.Height(RowHeight), style.Padding(0, Space3), style.Radius(RowCornerRadius), style.Gap(Space3), style.Align(style.Center)}
	if selected {
		rowAttrs = append(rowAttrs, style.Background(ThemeSelected))
	} else {
		rowAttrs = append(rowAttrs, style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
	}
	row := ui.ButtonBase().Key("kanban-destination-" + destination).Label("kanban-destination-" + destination).Style(rowAttrs...).OnClick(func() { s.setTasksWindowView(destination) })
	focusRing(row)
	row.Children(func() {
		ui.Icon(icon).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(func() style.Color { return tasksSidebarIconColor(selected) }))
		tasksSidebarText(title, selected)
		if count > 0 {
			ui.Text(fmt.Sprint(count)).Key("kanban-destination-"+destination+"-count").Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), motionListItem())
		}
	})
}

func tasksSidebarRow(key, title string, count int, selected bool, confirm, click func()) {
	if confirm != nil {
		rowAttrs := []style.Attr{style.Width(style.Fill), style.Height(RowHeight), style.Padding(0, Space1, 0, Space3), style.Radius(RowCornerRadius), style.Gap(Space2), style.Align(style.Center)}
		if selected {
			rowAttrs = append(rowAttrs, style.Background(ThemeSelected))
		} else {
			rowAttrs = append(rowAttrs, style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
		}
		row := ui.Row().Key(key + "-row").Style(rowAttrs...)
		row.Children(func() {
			btn := ui.ButtonBase().Key(key).Label(title).Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Radius(RowCornerRadius), style.Gap(Space3), style.Align(style.Center)).OnClick(click)
			focusRing(btn)
			btn.Children(func() {
				tasksSidebarText(title, selected)
				if count > 0 {
					ui.Text(fmt.Sprint(count)).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
				}
			})
			IconButton(IconButtonProps{
				Key:     key + "-confirm",
				Icon:    IconOctagonAlert(),
				Label:   locale.T("sideTasksConfirmGoalPlanNamed", "title", title),
				Tooltip: locale.T("sideTasksConfirmGoalPlan"),
				Size:    ControlSM,
				Variant: ButtonGhost,
				OnClick: confirm,
			})
		})
		return
	}
	rowAttrs := []style.Attr{style.Width(style.Fill), style.Height(RowHeight), style.Padding(0, Space3), style.Radius(RowCornerRadius), style.Gap(Space3), style.Align(style.Center)}
	if selected {
		rowAttrs = append(rowAttrs, style.Background(ThemeSelected))
	} else {
		rowAttrs = append(rowAttrs, style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
	}
	row := ui.ButtonBase().Key(key).Label(title).Style(rowAttrs...).OnClick(click)
	focusRing(row)
	row.Children(func() {
		tasksSidebarText(title, selected)
		if count > 0 {
			ui.Text(fmt.Sprint(count)).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
		}
	})
}

func tasksSidebarText(title string, selected bool) {
	st := style.Of(style.SingleLine(true), style.Ellipsis("…"), style.FontSize(uiFontBind(TypeBody)), style.Grow(1), style.MinWidth(0))
	if selected {
		st = style.Of(st, style.FontWeight(500))
	}
	ui.Text(title).Style(st, style.TextColor(func() style.Color { return tasksSidebarTextColor(selected) })).TooltipTruncated()
}

func tasksSidebarTextColor(selected bool) style.Color {
	if selected {
		return ThemePrimaryText()
	}
	return ThemeSecondaryText()
}

func tasksSidebarIconColor(selected bool) style.Color {
	if selected {
		return ThemeAccent()
	}
	return ThemeSecondaryText()
}
