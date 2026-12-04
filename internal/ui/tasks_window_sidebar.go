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
	kanbanMu.Lock()
	destination, viewFilter := ks.destination, ks.viewFilter
	kanbanMu.Unlock()
	unread, known := automationScopeUnread(s)
	if !known {
		unread = 0
	}
	attentionBadgeCount := tasksCenterAttentionBadgeCount(s, p.board, p.scopeID)
	ui.Column().Key("tasks-sidebar").Label("tasks-sidebar").Style(ui.Style{Width: style.Px(TasksSidebarWidth), Height: style.Fill, Background: ThemeSidebarBg(), Padding: style.Pad(Space3), Gap: Space5}).Children(func() {
		ui.Box().Key("tasks-sidebar-titlebar").Style(ui.Style{Height: style.Px(HeaderHeight), Width: style.Fill}).DragWindow()
		ui.Column().Key("tasks-sidebar-destinations").Style(ui.Style{Width: style.Fill}).Children(func() {
			tasksDestinationRow(s, destination, "attention", locale.T("sideTaskNeedsYou"), IconTray(), attentionBadgeCount)
			tasksDestinationRow(s, destination, "tasks", locale.T("sideFooterTasks"), IconColumns3(), 0)
			tasksDestinationRow(s, destination, "automations", locale.T("sideFooterAutomations"), IconByName("automation"), unread)
		})
		_, height := c.Size()
		ui.Column().Key("tasks-sidebar-projects").Style(ui.Style{MaxHeight: style.Px(max(0, height/3)), Width: style.Fill}).Children(func() {
			ui.ScrollView().Key("tasks-sidebar-project-scroll").Children(func() {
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
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if p.destination == "automations" {
			renderAutomationSidebarSection(s)
		} else if p.destination == "tasks" {
			ui.Column().Key("tasks-sidebar-views").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill}).Children(func() {
				tasksSidebarRow("tasks-sidebar-all-tasks", locale.T("sideTasksAllTasks"), 0, p.goalID == "" && viewFilter == "", nil, func() {
					kanbanMu.Lock()
					ks.goalID, ks.viewFilter = "", ""
					kanbanMu.Unlock()
					s.invalidate()
				})
				tasksSidebarRow("tasks-sidebar-attention", locale.T("sideTasksAttentionTasks"), tasksAttentionCount(p.board), viewFilter == "attention", nil, func() {
					kanbanMu.Lock()
					ks.goalID, ks.viewFilter = "", "attention"
					kanbanMu.Unlock()
					s.invalidate()
				})
				if len(p.board.Goals) > 0 {
					ui.Column().Key("tasks-sidebar-goals").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Padding: style.Pad(Space5, 0, 0, 0)}).Children(func() {
						ui.Text(locale.T("sideTasksSourceGoal")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						ui.ScrollView().Key("tasks-sidebar-goals-scroll").Label("tasks-sidebar-goals-scroll").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill}).Children(func() {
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
										s.invalidate()
									}
								}
								tasksSidebarRow("tasks-sidebar-goal-"+goal.ID, title, 0, p.goalID == goal.ID, confirm, func() {
									kanbanMu.Lock()
									ks.goalID, ks.viewFilter, ks.goalDetailOpen = goal.ID, "", false
									kanbanMu.Unlock()
									s.invalidate()
								})
							}
						})
					})
				}
			})
		}
	})
}

func tasksDestinationRow(s *chatState, current, destination, title string, icon *ui.SVG, count int) {
	selected := current == destination
	row := ui.ButtonBase().Key("kanban-destination-" + destination).Label("kanban-destination-" + destination).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space3), Radius: RowCornerRadius, Gap: Space3, Align: style.Center}).OnClick(func() { s.setTasksWindowView(destination) })
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if selected {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row = row.Background(ThemeSelected())
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row = row.Background(ThemeHover())
	}
	focusRing(row)
	row.Children(func() {
		ui.Icon(icon).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: tasksSidebarIconColor(selected)})
		tasksSidebarText(title, selected)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if count > 0 {
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			ui.Text(fmt.Sprint(count)).Key("kanban-destination-" + destination + "-count").Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()}).Transition(motionListItem())
		}
	})
}

func tasksSidebarRow(key, title string, count int, selected bool, confirm, click func()) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if confirm != nil {
		row := ui.Row().Key(key + "-row").Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space1, 0, Space3), Radius: RowCornerRadius, Gap: Space2, Align: style.Center})
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if selected {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			row = row.Background(ThemeSelected())
		} else if row.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			row = row.Background(ThemeHover())
		}
		row.Children(func() {
			btn := ui.ButtonBase().Key(key).Label(title).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill, Radius: RowCornerRadius, Gap: Space3, Align: style.Center}).OnClick(click)
			focusRing(btn)
			btn.Children(func() {
				tasksSidebarText(title, selected)
				if count > 0 {
					ui.Text(fmt.Sprint(count)).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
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
	row := ui.ButtonBase().Key(key).Label(title).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space3), Radius: RowCornerRadius, Gap: Space3, Align: style.Center}).OnClick(click)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if selected {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row = row.Background(ThemeSelected())
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row = row.Background(ThemeHover())
	}
	focusRing(row)
	row.Children(func() {
		tasksSidebarText(title, selected)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if count > 0 {
			ui.Text(fmt.Sprint(count)).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
		}
	})
}

func tasksSidebarText(title string, selected bool) {
	text := ui.Text(title).Style(ui.Style{MaxLines: 1, Ellipsis: "…", FontSize: uiFont(TypeBody), Grow: 1, MinWidth: style.Px(0), TextColor: tasksSidebarTextColor(selected)})
	if selected {
		// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		text.FontWeight(500)
	}
	if text.Truncated() {
		text.Tooltip(title)
	}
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
