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
	if s != nil {
		s.bindUIContext(c)
	}
	winSize := c.Size()
	ui.Column().Key("tasks-sidebar").Label("tasks-sidebar").Style(func() ui.Style {
		return ui.Style{Width: style.Px(TasksSidebarWidth), Height: style.Fill, Background: ThemeSidebarBg(), Padding: style.Pad(Space3), Gap: Space5}
	}).Children(func() {
		ui.Box().Key("tasks-sidebar-titlebar").Style(ui.Style{Height: style.Px(HeaderHeight), Width: style.Fill}).DragWindow()
		ui.Column().Key("tasks-sidebar-destinations").Style(ui.Style{Width: style.Fill}).Children(func() {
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
		ui.Column().Key("tasks-sidebar-projects").Style(func() ui.Style {
			return ui.Style{MaxHeight: style.Px(max(0, winSize.Get().Height/3)), Width: style.Fill}
		}).Children(func() {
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
				ui.Column().Key("tasks-sidebar-views").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill}).Children(func() {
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
						ui.Column().Key("tasks-sidebar-goals").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill, Padding: style.Pad(Space5, 0, 0, 0)}).Children(func() {
							ui.Text(locale.T("sideTasksSourceGoal")).Style(func() ui.Style {
								return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()}
							})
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
	row := ui.ButtonBase().Key("kanban-destination-" + destination).Label("kanban-destination-" + destination).Style(func() ui.Style {
		st := ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space3), Radius: RowCornerRadius, Gap: Space3, Align: style.Center}
		if selected {
			st.Background = ThemeSelected()
		} else {
			st.Hover = &ui.Style{Background: ThemeHover()}
		}
		return st
	}).OnClick(func() { s.setTasksWindowView(destination) })
	focusRing(row)
	row.Children(func() {
		ui.Icon(icon).Style(func() ui.Style {
			return ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: tasksSidebarIconColor(selected)}
		})
		tasksSidebarText(title, selected)
		if count > 0 {
			ui.Text(fmt.Sprint(count)).Key("kanban-destination-" + destination + "-count").Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()}.With(motionListItem())
			})
		}
	})
}

func tasksSidebarRow(key, title string, count int, selected bool, confirm, click func()) {
	if confirm != nil {
		row := ui.Row().Key(key + "-row").Style(func() ui.Style {
			st := ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space1, 0, Space3), Radius: RowCornerRadius, Gap: Space2, Align: style.Center}
			if selected {
				st.Background = ThemeSelected()
			} else {
				st.Hover = &ui.Style{Background: ThemeHover()}
			}
			return st
		})
		row.Children(func() {
			btn := ui.ButtonBase().Key(key).Label(title).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill, Radius: RowCornerRadius, Gap: Space3, Align: style.Center}).OnClick(click)
			focusRing(btn)
			btn.Children(func() {
				tasksSidebarText(title, selected)
				if count > 0 {
					ui.Text(fmt.Sprint(count)).Style(func() ui.Style {
						return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()}
					})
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
	row := ui.ButtonBase().Key(key).Label(title).Style(func() ui.Style {
		st := ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Padding: style.Pad(0, Space3), Radius: RowCornerRadius, Gap: Space3, Align: style.Center}
		if selected {
			st.Background = ThemeSelected()
		} else {
			st.Hover = &ui.Style{Background: ThemeHover()}
		}
		return st
	}).OnClick(click)
	focusRing(row)
	row.Children(func() {
		tasksSidebarText(title, selected)
		if count > 0 {
			ui.Text(fmt.Sprint(count)).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()}
			})
		}
	})
}

func tasksSidebarText(title string, selected bool) {
	st := ui.Style{MaxLines: 1, Ellipsis: "…", FontSize: uiFont(TypeBody), Grow: 1, MinWidth: style.Px(0)}
	if selected {
		st.FontWeight = 500
	}
	ui.Text(title).Style(func() ui.Style {
		return st.With(ui.Style{TextColor: tasksSidebarTextColor(selected)})
	}).TooltipTruncated()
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
