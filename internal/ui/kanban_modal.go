package mcodeui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

// kanbanViewAutomations 是分段切换里的「自动化」视图，与看板 / 列表共用本地视图状态。
const kanbanViewAutomations = "automations"

const modalDragKanbanWorkspace = "modal-drag-kanban-workspace"

const (
	// kanbanModalInset 是弹窗距离窗口边缘的留白。
	kanbanModalInset = 24
	// kanbanModalRadius 是弹窗与侧滑面板的圆角。
	kanbanModalRadius = 14
	// kanbanColumnSpacing 是看板列间距。
	kanbanColumnSpacing = 14
	// kanbanColumnMinWidth 是看板单列的最小宽度：窗口不够宽时横向滚动，而不是把列压窄。
	kanbanColumnMinWidth = float32(270)
	// kanbanTopBarHeight 是弹窗顶栏（标题 + 视图切换 + 操作按钮）的高度。
	kanbanTopBarHeight float32 = 52
	// kanbanEmptyIconSize 是空态插图的边长。
	kanbanEmptyIconSize float32 = 36
	// kanbanOverviewCardMaxHeight 是概览卡片的最大高度，超出后卡片内滚动。
	kanbanOverviewCardMaxHeight float32 = 420
	// kanbanDropBorder 是拖拽悬停时列与卡片的描边宽度。
	kanbanDropBorder float32 = 2
)

// renderKanbanWorkspace 在根层挂载「任务与看板」大弹窗。
// 工作区视图为 tasks 表示弹窗打开；按 Esc 或点击遮罩时关闭工作区。
func renderKanbanWorkspace(s *chatState) {
	c := ui.Current()
	winWidth, winHeight := c.Size()
	width, height := max(0, winWidth-kanbanModalInset*2), max(0, winHeight-kanbanModalInset*2)
	width, height = modalResizeSize(modalDragKanbanWorkspace, width, height, min(360, max(0, winWidth-modalDragPanelInset)), min(240, max(0, winHeight-modalDragPanelInset)), winWidth, winHeight)
	open := true
	// TODO(mygo 1.0): ui.DialogBase takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
	ui.DialogBase(&open, func(backdrop, panel ui.Element) {
		backdrop.Absolute().Left(0).Top(0).Right(0).Bottom(0).Center()
		ui.Box().Key("kanban-modal-backdrop").Style(ui.Style{Width: style.Fill, Height: style.Fill, Background: style.Transparent}).OnClick(func() { open = false })
		if !open {
			return
		}
		panel.Key("kanban-modal-panel")
		modalDragPanel(modalDragKanbanWorkspace, panel)
		panel.Label("kanban-modal-panel").Width(width).Height(height).Padding(0).Gap(0)
		// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		card := ui.Column().Key("kanban-modal-card").Label("kanban-modal-card").Style(ui.Style{Width: style.Fill, Height: style.Fill, Radius: kanbanModalRadius, Background: ThemeWindowBg(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Overflow: style.Clip}).Transition(motionDialog())
		applyElevation(card, ElevDialog).Children(func() {
			renderTasksShell(s)
			modalResizeGrips(modalDragKanbanWorkspace, width, height)
		})
	})
	if !open {
		modalDragReset(modalDragKanbanWorkspace)
		kanbanBatchCancel(s)
		s.closeWorkspace()
	}
}

// renderTasksShell 渲染任务窗口的侧栏、顶栏和内容。
func renderTasksShell(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	if s.tasksWindowView != "" && !kanbanModalOpen(s) {
		s.openWorkspace("tasks")
	}
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	defaultView := kanbanConfiguredDefaultView(s)
	var curPID string
	if s.tasksWindowView == "" {
		ws := getWorkspaceState(s)
		workspaceMu.Lock()
		destination := ws.view
		workspaceMu.Unlock()
		curPID = s.currentWorkspaceProjectID()
		kanbanMu.Lock()
		ks.destination = destination
		// 自动化视图只同步范围，避免重启已停止的看板订阅。
		if destination == "automations" && ks.projectID != curPID {
			ks.projectID, ks.scopeID, ks.overview = curPID, curPID, curPID == ""
		}
		kanbanMu.Unlock()
		if destination == "tasks" {
			s.syncKanbanProject(curPID)
		}
	} else {
		kanbanMu.Lock()
		initialized := ks.initialized
		curPID = ks.scopeID
		kanbanMu.Unlock()
		if !initialized {
			s.setKanbanScope(curPID, curPID == "")
		}
	}

	kanbanMu.Lock()
	if ks.viewMode == "" {
		ks.viewMode = defaultView
	}
	p := kanbanModalBodyProps{
		projectID:        curPID,
		scopeID:          ks.scopeID,
		viewMode:         ks.viewMode,
		destination:      ks.destination,
		automationSearch: ks.automationSearch,
		searchText:       ks.searchText,
		goalID:           ks.goalID,
		overview:         ks.overview,
		searching:        strings.TrimSpace(ks.searchText) != "",
		loading:          ks.loading,
		errMsg:           ks.err,
		conflict:         ks.conflict,
		board:            ks.board,
		replanGoalID:     ks.replanGoalID,
		replanFeedback:   ks.replanFeedback,
		moveMenuTaskID:   ks.moveMenuTaskID,
		reviewTaskID:     ks.reviewTaskID,
		reviewFeedback:   ks.reviewFeedback,
		rescueMenuTaskID: ks.rescueMenuTaskID,
		deleteTaskID:     ks.deleteTaskID,
		interruptTaskID:  ks.interruptTaskID,
		interruptTarget:  ks.interruptTarget,
		viewFilter:       ks.viewFilter,
		originFilter:     ks.originFilter,
	}
	// 搜索只改变展示，不改看板数据；看板与列表视图共用同一份过滤结果。
	p.visibleBoard = p.board
	p.visibleBoard.Tasks = filterKanbanTasks(p.board.Tasks, ks.searchText)
	if ks.goalID != "" {
		filtered := make([]KanbanTask, 0, len(p.visibleBoard.Tasks))
		for _, task := range p.visibleBoard.Tasks {
			if task.GoalID == ks.goalID {
				filtered = append(filtered, task)
			}
		}
		p.visibleBoard.Tasks = filtered
	}
	if ks.viewFilter == "attention" {
		filtered := make([]KanbanTask, 0, len(p.visibleBoard.Tasks))
		for _, task := range p.visibleBoard.Tasks {
			if tasksNeedsAttention(task) {
				filtered = append(filtered, task)
			}
		}
		p.visibleBoard.Tasks = filtered
	}
	switch ks.originFilter {
	case "owner":
		filtered := make([]KanbanTask, 0, len(p.visibleBoard.Tasks))
		for _, task := range p.visibleBoard.Tasks {
			if task.Origin == "owner" {
				filtered = append(filtered, task)
			}
		}
		p.visibleBoard.Tasks = filtered
	case "goal":
		filtered := make([]KanbanTask, 0, len(p.visibleBoard.Tasks))
		for _, task := range p.visibleBoard.Tasks {
			if task.GoalID != "" {
				filtered = append(filtered, task)
			}
		}
		p.visibleBoard.Tasks = filtered
	}
	detailTaskID := ks.detailTaskID
	goalDetailOpen := ks.goalDetailOpen
	detailDecisionID := ks.detailDecisionID
	detailWidth := ks.detailWidth
	kanbanMu.Unlock()
	if p.destination != "automations" {
		kanbanKeyboardMu.Lock()
		oldProject := ""
		if keyboard := kanbanKeyboardStates[s]; keyboard != nil {
			oldProject = keyboard.projectID
		}
		kanbanKeyboardMu.Unlock()
		if oldProject != "" && oldProject != p.projectID {
			kanbanBatchCancel(s)
		}
		kanbanKeyboardProject(s, p.projectID)
		kanbanKeyboardUpdate(s, p.visibleBoard.Tasks, p.viewMode)
	}
	winWidth, _ := c.Size()
	contentWidth := winWidth - TasksSidebarWidth
	if s.tasksWindowView == "" {
		_, winHeight := c.Size()
		width, _ := modalResizeSize(modalDragKanbanWorkspace, max(0, winWidth-kanbanModalInset*2), max(0, winHeight-kanbanModalInset*2), min(360, max(0, winWidth-modalDragPanelInset)), min(240, max(0, winHeight-modalDragPanelInset)), winWidth, winHeight)
		contentWidth = width - TasksSidebarWidth
	}
	pane, _, _ := kanbanDetailLayout(contentWidth, detailWidth)
	hasDetail := detailTaskID != "" || goalDetailOpen || detailDecisionID != ""
	wideDetail := pane && p.destination != "automations" && hasDetail
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if wideDetail && detailDecisionID != "" && detailTaskID == "" && !goalDetailOpen && c.Shortcut(0, ui.KeyEscape) {
		kanbanMu.Lock()
		ks.detailDecisionID = ""
		kanbanMu.Unlock()
		detailDecisionID = ""
		wideDetail = false
		hasDetail = false
		s.invalidate()
	}
	renderDetailContent := func() {
		if detailTaskID != "" {
			renderTaskDetailContent(s, ks)
		} else if goalDetailOpen {
			renderGoalDetailContent(s, ks)
		} else {
			renderStewardDecisionDetailContent(s, ks)
		}
	}
	renderBody := func() {
		if !wideDetail {
			p.boardWidth = contentWidth
			renderKanbanModalBody(s, ks, p)
			return
		}
		renderKanbanDetailSplit(s, ks, contentWidth, func(width float32) {
			p.boardWidth = width
			renderKanbanModalBody(s, ks, p)
		}, renderDetailContent)
	}

	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Row().Key("kanban-window-root").Style(ui.Style{Width: style.Fill, Height: style.Fill, Background: ThemeWindowBg(), Overflow: style.Clip}).Children(func() {
		renderTasksWindowSidebar(s, ks, p)
		// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
		ui.Column().Key("tasks-window-content").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill}).Children(func() {
			renderTasksWindowHeader(s, ks, p)
			renderBody()
		})
	})

	if !wideDetail && p.destination != "automations" && hasDetail {
		key := "kanban-goal-sheet"
		if detailTaskID != "" {
			key = "kanban-detail-sheet"
		} else if detailDecisionID != "" {
			key = "kanban-decision-sheet"
		}
		renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
			SheetKey: key,
			OnEscape: func() {
				if detailDecisionID != "" && detailTaskID == "" && !goalDetailOpen {
					kanbanMu.Lock()
					ks.detailDecisionID = ""
					kanbanMu.Unlock()
					s.invalidate()
				} else {
					consumeKanbanEscape(s)
				}
			},
			OnClose: func() {
				if detailTaskID != "" {
					s.closeTaskDetail()
				} else if goalDetailOpen {
					kanbanMu.Lock()
					ks.goalDetailOpen = false
					kanbanMu.Unlock()
					s.invalidate()
				} else if detailDecisionID != "" {
					kanbanMu.Lock()
					ks.detailDecisionID = ""
					kanbanMu.Unlock()
					s.invalidate()
				}
			},
			Content: renderDetailContent,
		})
	}
}

func renderTasksWindowHeader(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	trailingPad := Space5
	if s != nil && s.tasksWindowView != "" {
		trailingPad += titleBarTrailingInset()
	}
	ui.Row().Key("tasks-window-toolbar").Label("tasks-window-toolbar").Style(ui.Style{Width: style.Fill, Height: style.Px(TasksToolbarHeight), NoShrink: true, Padding: style.Pad(0, trailingPad, 0, Space5), Align: style.Center, Gap: Space4, Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).Children(func() {
		title := locale.T("swmKanbanAllTasks")
		if p.destination == "automations" {
			title = locale.T("swmAutomations")
		} else if p.destination == "attention" {
			title = locale.T("swmKanbanColNeedsYou")
		} else if ks.viewFilter == "attention" {
			title = locale.T("swmKanbanColNeedsYou")
		} else if p.goalID != "" {
			for _, goal := range p.board.Goals {
				if goal.ID == p.goalID {
					title = goal.Title
					if title == "" {
						title = goal.Prompt
					}
					break
				}
			}
		}
		ui.Text(title).Style(ui.Style{MaxLines: 1, FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0)})
		if p.destination == "tasks" {
			idx := 0
			if p.viewMode == config.KanbanViewList {
				idx = 1
			}
			// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
			if kanbanViewSwitch(&idx).Changed() {
				kanbanMu.Lock()
				ks.viewMode = config.KanbanViewKanban
				if idx == 1 {
					ks.viewMode = config.KanbanViewList
				}
				kanbanMu.Unlock()
				s.invalidate()
			}
		}
		query := p.automationSearch
		if p.destination != "automations" {
			query = ks.searchText
		}
		kanbanSearchRow(s, ks, &query)
		if p.destination == "automations" {
			renderTasksAutomationCreate(s, p.scopeID)
		} else if p.destination == "tasks" {
			kanbanCreateMenu(s, ks)
		}
	})
}

// kanbanModalBodyProps 汇总看板弹窗内容区需要的只读状态快照。
type kanbanModalBodyProps struct {
	boardWidth       float32
	viewFilter       string
	originFilter     string
	projectID        string
	scopeID          string
	viewMode         string
	destination      string
	automationSearch string
	searchText       string
	goalID           string
	overview         bool
	searching        bool
	loading          bool
	errMsg           string
	conflict         bool
	board            KanbanBoard
	visibleBoard     KanbanBoard
	replanGoalID     string
	replanFeedback   string
	moveMenuTaskID   string
	reviewTaskID     string
	reviewFeedback   string
	rescueMenuTaskID string
	deleteTaskID     string
	interruptTaskID  string
	interruptTarget  string
}

func renderTasksAutomationCreate(s *chatState, scopeID string) {
	c := ui.Current()
	as := getAutomationState(s)
	// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
	button := Button(ButtonOpts{Text: locale.T("swmTasksNew"), Label: locale.T("swmAutoNewA11y"), Disabled: !automationCanCreate(s), Variant: ButtonPrimary, OnClick: func() {
		requestNewAutomation(s, scopeID, func(onChosen func(string)) {
			as.pendingProjectChoice = onChosen
			as.chooseProjectOpen = true
			as.projectListState().reset()
		})
	}})
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	host := c.Services()
	appPopover(button, &as.chooseProjectOpen, nil, func() {
		s.mu.Lock()
		projects := slices.Clone(s.projects)
		s.mu.Unlock()
		items := make([]searchListItem, 0, len(projects))
		for _, project := range projects {
			items = append(items, searchListItem{ID: project.ID, Title: project.Name})
		}
		popoverCard(ui.Column().Key("tasks-automation-project-menu")).
			Style(ui.Style{Width: 320, Padding: style.Pad(
				Space2), Gap: Space1}).
			Children(func() {
				searchList(searchListProps{
					Key:         "tasks-automation-project",
					Label:       locale.T("swmSearchProjects"),
					Placeholder: locale.T("swmSelectProjectPlaceholder"),
					Empty:       locale.T("swmNoMatchingProjects"),
					Items:       items,
					State:       as.projectListState(),
					OnSelect: func(id string) {
						choose := as.pendingProjectChoice
						as.pendingProjectChoice = nil
						as.chooseProjectOpen = false
						if choose != nil {
							choose(id)
						}
					},
					OnDismiss: func() {
						as.chooseProjectOpen = false
						as.pendingProjectChoice = nil
						host.Invalidate()
					},
					Invalidate: host.Invalidate,
				})
			})
	})
}

func kanbanCreateMenu(s *chatState, ks *kanbanState) {
	ui.Row().Key("kanban-create-menu").Style(ui.Style{Align: style.Center, Gap: Space0}).Children(func() {
		// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
		IconButton(IconButtonProps{Icon: IconPlus(), Label: locale.T("swmKanbanNewTask"), OnClick: func() { kanbanNewTaskAction(s) }, Variant: ButtonSecondary})
		btn := ui.ButtonBase().Key("kanban-create-toggle").Label(locale.T("swmKanbanNewMenuA11y")).Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), Align: style.Center, Justify: style.Center}).OnClick(func() { kanbanMu.Lock(); ks.newMenuOpen = !ks.newMenuOpen; kanbanMu.Unlock(); s.invalidate() })
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(scale, scale)
		btn.Children(func() {
			ui.Icon(IconChevronDown()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
		})
		kanbanMu.Lock()
		open := ks.newMenuOpen
		kanbanMu.Unlock()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if open {
			opened := true
			anchoredMenu("kanban-create-picker", btn, &opened, func() { kanbanMu.Lock(); ks.newMenuOpen = false; kanbanMu.Unlock(); s.invalidate() }, 180, 220, 200, func() {
				popoverCard(ui.Column().Key("kanban-create-card").Style(ui.Style{Padding: style.Pad(Space1)}).Children(func() {
					newGoalLabel := locale.T("swmKanbanNewGoal")
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: newGoalLabel, Label: newGoalLabel, Variant: ButtonGhost, OnClick: func() { kanbanMu.Lock(); ks.newMenuOpen = false; kanbanMu.Unlock(); kanbanNewGoalAction(s) }})
				}))
			})
		}
	})
}

// kanbanNewTaskAction 打开新建任务弹窗；工具栏按钮与空态按钮共用。
func kanbanNewTaskAction(s *chatState) {
	openKanbanNewTaskSheet(s)
}

// kanbanNewGoalAction 打开新建目标弹窗；工具栏按钮与空态按钮共用。
func kanbanNewGoalAction(s *chatState) {
	openKanbanNewGoalSheet(s)
}

// kanbanViewSwitch 渲染「看板 / 列表」两段切换。
func kanbanViewSwitch(viewIdx *int) ui.Element {
	return Segmented("kanban-view-switch", viewIdx, []Segment{
		{Label: locale.T("swmKanbanViewBoard")},
		{Label: locale.T("swmKanbanViewList")},
	}, nil).Label(locale.T("swmKanbanViewSwitchA11y")).Style(ui.Style{NoShrink: true})
}

// kanbanSearchRow 渲染看板自有的小号搜索行：高 24、宽 140、1pt 细边框。
// 不再用统一搜索框的胶囊外观，避免在头部占宽过多。
func kanbanSearchRow(s *chatState, ks *kanbanState, query *string) {
	c := ui.Current()
	// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	row := ui.Row().Key("kanban-search-row").
		Style(ui.Style{Width: style.Px(TasksSearchWidth), Height: style.Px(
			ControlSM), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeOverlay(0.10), Background: ThemeHover(), Padding: style.Pad(

			0, Space3), Gap: Space2, Align: style.Center, MinWidth: style.Px(

			TasksSearchMinWidth)}).Shrink(1)

	row.Children(func() {
		ui.Icon(IconSearch()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText(), NoShrink: true})

		// TODO(mygo 1.0): a BorderWidth of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own BorderWidth stays
		in := ui.TextInput(query).Key("kanban-search-input").
			Label(locale.T("swmKanbanFilterTasksA11y")).
			Placeholder(locale.T("swmKanbanFilterTasksPlaceholder")).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), Background: style.Transparent, Padding: style.Pad(

				0), Grow: 1, MinWidth: style.Px(

				0)})

		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
		if kanbanKeyboardSearchFocus(s, false) || row.Clicked() || c.Shortcut(ui.Cmd, ui.KeyF) {
			in.Focus()
		}
		// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
		if in.Changed() && query != nil {
			kanbanMu.Lock()
			if ks.destination == "automations" {
				ks.automationSearch = *query
			} else {
				ks.searchText = *query
			}
			kanbanMu.Unlock()
			s.invalidate()
		}

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if query != nil && *query != "" {
			clear := ui.ButtonBase().Key("kanban-search-clear").
				Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), Radius: RadiusSM, Align: style.Center, Justify: style.Center, Cursor: style.CursorPointer}).Label(locale.T("swmClearSearch")).
				Tooltip(locale.T("swmClearSearch"))

			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			scale := motionPressScale(clear, "button-press-scale", clear.Pressed())
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			clear.Scale(scale, scale)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if clear.Hovered() {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				clear.Background(ThemeOverlay(0.20))
			} else {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				clear.Background(ThemeOverlay(0.10))
			}
			clear.OnClick(func() {
				kanbanMu.Lock()
				if ks.destination == "automations" {
					ks.automationSearch = ""
				} else {
					ks.searchText = ""
				}
				kanbanMu.Unlock()
				s.invalidate()
			})
			clear.Children(func() {
				ui.Icon(IconX()).Style(ui.Style{Width: style.Px(microIconSize), Height: style.Px(microIconSize), TextColor: ThemeSecondaryText()})
			})
		}
	})
}

// renderKanbanModalBody 渲染弹窗内容区：按视图模式在看板、列表、自动化与全部项目概览之间切换。
func renderKanbanModalBody(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	c := ui.Current()
	ui.Column().Key("kanban-modal-body").
		Style(ui.Style{Grow: 1, Width: style.Fill, MinWidth: style.Px(

			0), Padding: style.Pad(

			Space5), Gap: Space3}).
		Children(func() {
			renderKanbanSelectionBar(s, ks)

			// 1. 版本冲突横幅
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.conflict {
				ui.Row().Key("kanban-conflict-banner").
					Style(ui.Style{Width: style.Fill, Padding: style.Pad(
						Space3, Space4), Radius: RadiusMD, Background: ThemeWarning().Alpha(0.16), Align: style.Center, Gap: Space4}).
					Children(func() {
						ui.Icon(IconOctagonAlert()).
							Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeWarning()})
						ui.Text(locale.T("swmAutoConflictModified")).
							Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemeWarning(), Grow: 1})
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:  locale.T("swmRefresh"),
							Label: "kanban-conflict-refresh",
							OnClick: func() {
								kanbanMu.Lock()
								ks.conflict = false
								kanbanMu.Unlock()
								s.loadKanban(p.scopeID)
							},
							Variant: ButtonPrimary,
						})
					})
			}

			// 2. 自动化视图：直接嵌入现有的自动化工作区
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.destination == "automations" {
				// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
				ui.Column().Key("kanban-automations-embed").Style(ui.Style{Grow: 1, Width: style.Fill, MinWidth: style.Px(0)}).Transition(motionDialog()).Children(func() {
					renderAutomationWorkspaceInScope(s, automationWorkspaceProps{ScopeID: p.scopeID, SearchText: p.automationSearch, ClearSearch: func() {
						kanbanMu.Lock()
						ks.automationSearch = ""
						kanbanMu.Unlock()
						s.invalidate()
					}})
				})
				return
			}

			// 2b. 一级「待你处理」聚合视图
			if p.destination == "attention" {
				renderTasksAttentionView(s, ks, p)
				return
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.errMsg != "" && (len(p.board.Tasks) > 0 || len(p.board.Goals) > 0) {
				ui.Row().Key("kanban-refresh-error").Style(ui.Style{Align: style.Center, Gap: Space3}).Children(func() {
					ui.Text(locale.T("swmRefreshFailedTitle")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
					retryLabel := locale.T("commonRetry")
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: retryLabel, Label: retryLabel, Variant: ButtonGhost, OnClick: func() { s.loadKanban(p.scopeID) }})
				})
			}

			// 3. 目标区域 (Goals)
			attentionGoals := 0
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.viewFilter == "attention" {
				query := strings.ToLower(strings.TrimSpace(ks.searchText))
				for _, goal := range p.board.Goals {
					if goal.Status != "plan_review" || (query != "" && !strings.Contains(strings.ToLower(goal.Title+" "+goal.Prompt), query)) {
						continue
					}
					goal := goal
					attentionGoals++
					title := goal.Title
					if title == "" {
						title = goal.Prompt
					}
					ui.ButtonBase().Key("tasks-attention-goal-" + goal.ID).Label(locale.T("swmKanbanConfirmGoalPlanA11y", "id", goal.ID)).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Align: style.Center, Gap: Space3}).OnClick(func() {
						kanbanMu.Lock()
						ks.goalID = goal.ID
						ks.viewFilter = ""
						ks.goalDetailOpen = true
						kanbanMu.Unlock()
						s.invalidate()
					}).Children(func() {
						ui.Icon(IconOctagonAlert()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeWarning()})
						ui.Text(title).Style(ui.Style{MaxLines: 1, TextColor: ThemePrimaryText()})
					})
				}
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, goal := range p.board.Goals {
				if goal.ID != p.goalID {
					continue
				}
				goal := goal
				title := goal.Title
				if title == "" {
					title = goal.Prompt
				}
				ui.ButtonBase().Key("kanban-selected-goal-" + goal.ID).Label(locale.T("swmGoalDetailA11y", "title", title)).Style(ui.Style{Width: style.Fill, Height: style.Px(ControlMD), NoShrink: true, Align: style.Center}).Transition(motionCollapse()).OnClick(func() { kanbanMu.Lock(); ks.goalDetailOpen = true; kanbanMu.Unlock(); s.invalidate() }).Children(func() {
					ui.Textf("%s · %d/%d", title, goal.Done, goal.Total).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()})
				})
				break
			}

			// 4. 全部项目概览

			// 5. 三态处理与看板五列主体
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.loading && len(p.board.Tasks) == 0 && len(p.board.Goals) == 0 {
				ui.Column().Key("kanban-loading-box").
					Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space3}).
					Children(func() {
						LoadingIndicator(nil, locale.T("swmKanbanLoading"), IconLG)
					})
				return
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.errMsg != "" && len(p.board.Tasks) == 0 && len(p.board.Goals) == 0 {
				ui.Column().Key("kanban-error-box").
					Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space3}).
					Children(func() {
						ui.Icon(IconOctagonAlert()).
							Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), TextColor: ThemeDanger()})
						ui.Text(p.errMsg).
							Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeDanger()})
						retryLabel := locale.T("commonRetry")
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:  retryLabel,
							Label: retryLabel,
							OnClick: func() {
								s.loadKanban(p.scopeID)
							},
							Variant: ButtonSecondary,
						})
					})
				return
			}

			s.mu.Lock()
			hasProjects := len(s.projects) > 0
			s.mu.Unlock()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !hasProjects {
				addProj := locale.T("swmAddProject")
				ui.Column().Key("kanban-no-projects").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center}).Children(func() {
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{Text: addProj, Label: addProj, Variant: ButtonPrimary, OnClick: s.promptAddProject})
				})
				return
			}
			if !p.loading && len(p.board.Tasks) == 0 && len(p.board.Goals) == 0 && !p.searching && p.goalID == "" && p.originFilter == "" {
				EmptyState(EmptyStateProps{
					Key:   "kanban-empty-box",
					Icon:  IconColumns3(),
					Title: locale.T("swmKanbanEmptyTitle"),
					Action: func() {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Icon:     IconPlus(),
							Text:     locale.T("swmKanbanNewTask"),
							Label:    locale.T("swmKanbanEmptyNewTaskA11y"),
							Disabled: p.projectID == "",
							OnClick: func() {
								kanbanNewTaskAction(s)
							},
							Variant: ButtonPrimary,
						})
					},
				}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
				return
			}

			if p.destination == "tasks" && p.goalID == "" {
				renderKanbanOriginFilterBar(s, ks, p.originFilter)
			}

			if (p.searching || p.goalID != "" || p.viewFilter == "attention" || p.originFilter != "") && len(p.visibleBoard.Tasks) == 0 && attentionGoals == 0 {
				EmptyState(EmptyStateProps{
					Key:   "kanban-search-empty",
					Icon:  IconSearch(),
					Title: locale.T("swmKanbanSearchEmptyTitle"),
					Action: func() {
						clearLabel := locale.T("swmClearFilters")
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{Text: clearLabel, Label: clearLabel, Variant: ButtonSecondary, OnClick: func() {
							kanbanMu.Lock()
							ks.searchText = ""
							ks.goalID = ""
							ks.viewFilter = ""
							ks.originFilter = ""
							kanbanMu.Unlock()
							s.invalidate()
						}})
					},
				}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
				return
			}
			if p.viewMode == config.KanbanViewList {
				renderKanbanListView(s, p.visibleBoard.Tasks)
				return
			}

			// 6. 看板五列横向排列：每列至少 270，窗口拉窄后横向滚动，不再压缩列宽
			collapsed := 0
			if !ks.doneExpanded {
				collapsed = 1
			}
			boardWidth := p.boardWidth
			if boardWidth <= 0 {
				boardWidth, _ = c.Size()
			}
			colWidth := kanbanColumnWidthFor(max(0, boardWidth-2*Space5), len(kanbanColumnDefs)-collapsed, collapsed)
			// TODO(mygo 1.0): ui.ScrollHorizontal is not in 1.0: see docs/ui/migration.md
			ui.ScrollHorizontal().Key("kanban-columns-row").
				TrackScroll(&ks.columnsScroll).
				Style(ui.Style{Grow: 1, Width: style.Fill, MinWidth: style.Px(

					0), Gap: kanbanColumnSpacing}).
				Children(func() {
					for _, colDef := range kanbanColumnDefs {
						colDefVal := colDef
						renderKanbanColumn(s, ks, colDefVal, p.visibleBoard.Tasks, p.board.Tasks, p.searching, colWidth, kanbanTaskCardState{
							moveMenuTaskID:   p.moveMenuTaskID,
							reviewTaskID:     p.reviewTaskID,
							reviewFeedback:   p.reviewFeedback,
							goals:            p.board.Goals,
							rescueMenuTaskID: p.rescueMenuTaskID,
							deleteTaskID:     p.deleteTaskID,
							interruptTaskID:  p.interruptTaskID,
							interruptTarget:  p.interruptTarget,
						})
					}
				})
		})
}

func renderKanbanOriginFilterBar(s *chatState, ks *kanbanState, originFilter string) {
	options := []struct {
		key, label, value string
	}{
		{key: "kanban-origin-all", label: locale.T("swmAll"), value: ""},
		{key: "kanban-origin-owner", label: locale.T("swmSteward"), value: "owner"},
		{key: "kanban-origin-goal", label: locale.T("swmKanbanOriginGoal"), value: "goal"},
	}
	ui.Row().Key("kanban-origin-filter").
		Style(ui.Style{Width: style.Fill, NoShrink: true, Align: style.Center, Gap: Space2}).
		Children(func() {
			for _, opt := range options {
				opt := opt
				Capsule(CapsuleProps{
					Key:         opt.key,
					Text:        opt.label,
					Size:        ControlSM,
					Interactive: true,
					Selected:    originFilter == opt.value,
					OnClick: func() {
						kanbanMu.Lock()
						ks.originFilter = opt.value
						kanbanMu.Unlock()
						s.invalidate()
					},
				}).Label(opt.key)
			}
		})
}
