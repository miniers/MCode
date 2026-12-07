package mcodeui

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

// kanbanViewAutomations 是分段切换里的「自动化」视图，与看板 / 列表共用本地视图状态。
const kanbanViewAutomations = "automations"

// kanbanModalBodyRenderHook 在重建看板主体时供测试统计重建次数，正式运行始终为 nil。
var kanbanModalBodyRenderHook func()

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
	winSize := c.Size()
	panelSize := func(sz ui.Size) (float32, float32) {
		width, height := max(0, sz.Width-kanbanModalInset*2), max(0, sz.Height-kanbanModalInset*2)
		return modalResizeSize(modalDragKanbanWorkspace, width, height, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)
	}
	open := ui.NewSignal(true)
	ui.Watch(open.Get, func(v, prev bool) {
		if !v && prev {
			modalDragReset(modalDragKanbanWorkspace)
			kanbanBatchCancel(s)
			s.closeWorkspace()
		}
	})
	ui.DialogBase(open, func(backdrop, panel ui.Element) {
		backdrop.Style(style.Align(style.Center), style.Justify(style.Center))
		ui.Box().Key("kanban-modal-backdrop").Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(style.Transparent)).OnClick(func() {
			open.Set(false)
		})
		panel.Key("kanban-modal-panel").Label("kanban-modal-panel")
		modalDragPanel(modalDragKanbanWorkspace, panel,
			style.Width(func() float32 { w, _ := panelSize(winSize.Get()); return w }),
			style.Height(func() float32 { _, h := panelSize(winSize.Get()); return h }),
			style.Padding(0),
		)
		ui.Column().Key("kanban-modal-card").Label("kanban-modal-card").Style(
			style.Width(style.Fill), style.Height(style.Fill), style.Radius(kanbanModalRadius),
			style.Background(style.Palette.Background), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border),
			style.Overflow(style.Clip), elevationShadowAttr(ElevDialog), motionDialog(),
		).Children(func() {
			renderTasksShell(s)
			type modalPanelSizeKey struct{ w, h float32 }
			ui.DynamicOn(func() modalPanelSizeKey {
				w, h := panelSize(winSize.Get())
				return modalPanelSizeKey{w: w, h: h}
			}, func(k modalPanelSizeKey) {
				modalResizeGrips(modalDragKanbanWorkspace, k.w, k.h)
			})
		})
	})
}

type tasksShellViewData struct {
	p                kanbanModalBodyProps
	detailTaskID     string
	goalDetailOpen   bool
	detailDecisionID string
	detailWidth      float32
	contentWidth     float32
	wideDetail       bool
	hasDetail        bool
}

func computeTasksShellViewData(s *chatState, ks *kanbanState, syncSideEffects bool) tasksShellViewData {
	c := ui.Current()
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
		if syncSideEffects && destination == "tasks" {
			s.syncKanbanProject(curPID)
		}
	} else {
		kanbanMu.Lock()
		initialized := ks.initialized
		curPID = ks.scopeID
		kanbanMu.Unlock()
		if syncSideEffects && !initialized {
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

	if syncSideEffects && p.destination != "automations" {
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
	winSz := c.Size().Get()
	winWidth, winHeight := winSz.Width, winSz.Height
	contentWidth := winWidth - TasksSidebarWidth
	if s.tasksWindowView == "" {
		width, _ := modalResizeSize(modalDragKanbanWorkspace, max(0, winWidth-kanbanModalInset*2), max(0, winHeight-kanbanModalInset*2), min(360, max(0, winWidth-modalDragPanelInset)), min(240, max(0, winHeight-modalDragPanelInset)), winWidth, winHeight)
		contentWidth = width - TasksSidebarWidth
	}
	pane, _, _ := kanbanDetailLayout(contentWidth, detailWidth)
	hasDetail := detailTaskID != "" || goalDetailOpen || detailDecisionID != ""
	wideDetail := pane && p.destination != "automations" && hasDetail
	return tasksShellViewData{
		p:                p,
		detailTaskID:     detailTaskID,
		goalDetailOpen:   goalDetailOpen,
		detailDecisionID: detailDecisionID,
		detailWidth:      detailWidth,
		contentWidth:     contentWidth,
		wideDetail:       wideDetail,
		hasDetail:        hasDetail,
	}
}

// renderTasksShell 渲染任务窗口的侧栏、顶栏和内容。
func renderTasksShell(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	s.bindUIContext(c)
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	ensureScrollState(&ks.columnsScroll)

	initial := ui.Untrack(func() tasksShellViewData {
		return computeTasksShellViewData(s, ks, true)
	})
	ui.Effect(func() {
		s.catalogSignal().Get()
		kanbanStateSignal(s).Get()
		computeTasksShellViewData(s, ks, true)
	})

	initialQuery := initial.p.searchText
	if initial.p.destination == "automations" {
		initialQuery = initial.p.automationSearch
	}
	searchQuerySig := ui.NewSignal(initialQuery)
	watchChange(searchQuerySig.Get, func(v, _ string) {
		kanbanMu.Lock()
		if ks.destination == "automations" {
			ks.automationSearch = v
		} else {
			ks.searchText = v
		}
		kanbanMu.Unlock()
	})
	ui.WatchFunc(func() string {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		q := ks.searchText
		if ks.destination == "automations" {
			q = ks.automationSearch
		}
		kanbanMu.Unlock()
		return q
	}, func(q, _ string) {
		if searchQuerySig.Peek() != q {
			searchQuerySig.Set(q)
		}
	}, nil)

	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		data := computeTasksShellViewData(s, ks, false)
		return data.wideDetail && data.detailDecisionID != "" && data.detailTaskID == "" && !data.goalDetailOpen
	}, func() {
		ui.Shortcut(0, ui.KeyEscape, func() {
			kanbanMu.Lock()
			ks.detailDecisionID = ""
			kanbanMu.Unlock()
			s.invalidateKanban()
		})
	})

	renderDetailContent := func() {
		ui.DynamicOn(func() string {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			taskID, goalOpen := ks.detailTaskID, ks.goalDetailOpen
			kanbanMu.Unlock()
			if taskID != "" {
				return "task"
			}
			if goalOpen {
				return "goal"
			}
			return "decision"
		}, func(kind string) {
			switch kind {
			case "task":
				renderTaskDetailContent(s, ks)
			case "goal":
				renderGoalDetailContent(s, ks)
			default:
				renderStewardDecisionDetailContent(s, ks)
			}
		})
	}

	type tasksSidebarKey struct {
		destination, scopeID, viewFilter, goalID string
		overview                                 bool
		taskCount, goalCount, projectCount       int
	}
	ui.Row().Key("kanban-window-root").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background), style.Overflow(style.Clip)).Children(func() {
		ui.DynamicOn(func() tasksSidebarKey {
			kanbanStateSignal(s).Get()
			data := computeTasksShellViewData(s, ks, false)
			s.mu.Lock()
			projectCount := len(s.projects)
			s.mu.Unlock()
			return tasksSidebarKey{
				destination:  data.p.destination,
				scopeID:      data.p.scopeID,
				viewFilter:   data.p.viewFilter,
				goalID:       data.p.goalID,
				overview:     data.p.overview,
				taskCount:    len(data.p.board.Tasks),
				goalCount:    len(data.p.board.Goals),
				projectCount: projectCount,
			}
		}, func(_ tasksSidebarKey) {
			data := ui.Untrack(func() tasksShellViewData {
				return computeTasksShellViewData(s, ks, false)
			})
			renderTasksWindowSidebar(s, ks, data.p)
		})
		ui.Column().Key("tasks-window-content").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
			renderTasksWindowToolbar(s, ks, searchQuerySig)
			ui.Show(func() bool {
				kanbanStateSignal(s).Get()
				return computeTasksShellViewData(s, ks, false).p.destination == "automations"
			}, func() {
				autoScopeMemo := ui.NewMemo(func() string {
					kanbanStateSignal(s).Get()
					return computeTasksShellViewData(s, ks, false).p.scopeID
				})
				autoSearchMemo := ui.NewMemo(func() string {
					kanbanStateSignal(s).Get()
					searchQuerySig.Get()
					kanbanMu.Lock()
					q := ks.automationSearch
					kanbanMu.Unlock()
					return q
				})
				autoWidthMemo := ui.NewMemo(func() float32 {
					_ = c.Size().Get()
					_ = kanbanStateSignal(s).Get()
					data := computeTasksShellViewData(s, ks, false)
					return max(0, data.contentWidth-Space5*2)
				})
				ui.Column().Key("kanban-modal-body").
					Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Padding(Space5), style.Gap(Space3)).
					Children(func() {
						ui.Column().Key("kanban-automations-embed").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), motionDialog()).Children(func() {
							ui.DynamicOn(autoScopeMemo.Get, func(scopeID string) {
								renderAutomationScopedBody(s, automationWorkspaceProps{
									ScopeID:          scopeID,
									SearchTextGetter: autoSearchMemo.Get,
									AvailWidthGetter: autoWidthMemo.Get,
									ClearSearch: func() {
										kanbanMu.Lock()
										ks.automationSearch = ""
										kanbanMu.Unlock()
										s.invalidateKanban()
									},
								})
							})
						})
					})
			}, func() {
				type kanbanBodySnap struct {
					data         tasksShellViewData
					doneExpanded bool
					hasProjects  bool
				}
				bodyMemo := ui.NewMemoFunc(func() kanbanBodySnap {
					kanbanStateSignal(s).Get()
					searchQuerySig.Get()
					data := computeTasksShellViewData(s, ks, false)
					kanbanMu.Lock()
					doneExpanded := ks.doneExpanded
					kanbanMu.Unlock()
					s.mu.Lock()
					hasProjects := len(s.projects) > 0
					s.mu.Unlock()
					return kanbanBodySnap{
						data:         data,
						doneExpanded: doneExpanded,
						hasProjects:  hasProjects,
					}
				}, func(a, b kanbanBodySnap) bool {
					da, db := a.data, b.data
					pa, pb := da.p, db.p
					if da.wideDetail != db.wideDetail || da.contentWidth != db.contentWidth ||
						a.doneExpanded != b.doneExpanded || a.hasProjects != b.hasProjects ||
						pa.destination != pb.destination || pa.viewMode != pb.viewMode ||
						pa.viewFilter != pb.viewFilter || pa.originFilter != pb.originFilter ||
						pa.projectID != pb.projectID || pa.scopeID != pb.scopeID ||
						pa.searchText != pb.searchText || pa.goalID != pb.goalID ||
						pa.overview != pb.overview || pa.searching != pb.searching ||
						pa.loading != pb.loading || pa.errMsg != pb.errMsg || pa.conflict != pb.conflict ||
						pa.moveMenuTaskID != pb.moveMenuTaskID || pa.reviewTaskID != pb.reviewTaskID ||
						pa.reviewFeedback != pb.reviewFeedback || pa.rescueMenuTaskID != pb.rescueMenuTaskID ||
						pa.deleteTaskID != pb.deleteTaskID || pa.interruptTaskID != pb.interruptTaskID ||
						pa.interruptTarget != pb.interruptTarget ||
						len(pa.board.Tasks) != len(pb.board.Tasks) || len(pa.board.Goals) != len(pb.board.Goals) ||
						len(pa.visibleBoard.Tasks) != len(pb.visibleBoard.Tasks) {
						return false
					}
					for i := range pa.board.Tasks {
						if pa.board.Tasks[i].ID != pb.board.Tasks[i].ID ||
							pa.board.Tasks[i].Revision != pb.board.Tasks[i].Revision ||
							pa.board.Tasks[i].Status != pb.board.Tasks[i].Status ||
							pa.board.Tasks[i].Column != pb.board.Tasks[i].Column ||
							pa.board.Tasks[i].Title != pb.board.Tasks[i].Title {
							return false
						}
					}
					for i := range pa.board.Goals {
						if pa.board.Goals[i].ID != pb.board.Goals[i].ID ||
							pa.board.Goals[i].Revision != pb.board.Goals[i].Revision ||
							pa.board.Goals[i].Status != pb.board.Goals[i].Status ||
							pa.board.Goals[i].Done != pb.board.Goals[i].Done ||
							pa.board.Goals[i].Total != pb.board.Goals[i].Total {
							return false
						}
					}
					for i := range pa.visibleBoard.Tasks {
						if pa.visibleBoard.Tasks[i].ID != pb.visibleBoard.Tasks[i].ID ||
							pa.visibleBoard.Tasks[i].Revision != pb.visibleBoard.Tasks[i].Revision {
							return false
						}
					}
					return true
				})
				ui.Dynamic(func() {
					snap := bodyMemo.Get()
					ui.Untrack(func() struct{} {
						data := snap.data
						p := data.p
						if !data.wideDetail {
							p.boardWidth = data.contentWidth
							renderKanbanModalBody(s, ks, p)
							return struct{}{}
						}
						renderKanbanDetailSplit(s, ks, data.contentWidth, func(width float32) {
							p.boardWidth = width
							renderKanbanModalBody(s, ks, p)
						}, renderDetailContent)
						return struct{}{}
					})
				})
			})
		})
	})

	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		data := computeTasksShellViewData(s, ks, false)
		return !data.wideDetail && data.p.destination != "automations" && data.hasDetail
	}, func() {
		ui.DynamicOn(func() string {
			kanbanStateSignal(s).Get()
			data := computeTasksShellViewData(s, ks, false)
			if data.detailTaskID != "" {
				return "kanban-detail-sheet"
			}
			if data.detailDecisionID != "" {
				return "kanban-decision-sheet"
			}
			return "kanban-goal-sheet"
		}, func(key string) {
			renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
				SheetKey: key,
				OnEscape: func() {
					kanbanMu.Lock()
					decID, taskID, goalOpen := ks.detailDecisionID, ks.detailTaskID, ks.goalDetailOpen
					kanbanMu.Unlock()
					if decID != "" && taskID == "" && !goalOpen {
						kanbanMu.Lock()
						ks.detailDecisionID = ""
						kanbanMu.Unlock()
						s.invalidateKanban()
					} else if consumeKanbanEscape(s) {
						s.invalidateKanban()
					}
				},
				OnClose: func() {
					kanbanMu.Lock()
					taskID, goalOpen, decID := ks.detailTaskID, ks.goalDetailOpen, ks.detailDecisionID
					kanbanMu.Unlock()
					if taskID != "" {
						s.closeTaskDetail()
					} else if goalOpen {
						kanbanMu.Lock()
						ks.goalDetailOpen = false
						kanbanMu.Unlock()
						s.invalidateKanban()
					} else if decID != "" {
						kanbanMu.Lock()
						ks.detailDecisionID = ""
						kanbanMu.Unlock()
						s.invalidateKanban()
					}
				},
				Content: renderDetailContent,
			})
		})
	})
}

func tasksWindowToolbarTitle(s *chatState, ks *kanbanState, p kanbanModalBodyProps) string {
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
	return title
}

func renderTasksWindowToolbar(s *chatState, ks *kanbanState, searchQuerySig *ui.Signal[string]) {
	c := ui.Current()
	initViewIdx := 0
	kanbanMu.Lock()
	if ks.viewMode == config.KanbanViewList {
		initViewIdx = 1
	}
	kanbanMu.Unlock()
	viewIdxSig := ui.NewSignal(initViewIdx)
	watchChange(viewIdxSig.Get, func(idx, _ int) {
		kanbanMu.Lock()
		ks.viewMode = config.KanbanViewKanban
		if idx == 1 {
			ks.viewMode = config.KanbanViewList
		}
		kanbanMu.Unlock()
		s.invalidateKanban()
	})
	ui.WatchFunc(func() int {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		vm := ks.viewMode
		kanbanMu.Unlock()
		if vm == config.KanbanViewList {
			return 1
		}
		return 0
	}, func(want, _ int) {
		if viewIdxSig.Peek() != want {
			viewIdxSig.Set(want)
		}
	}, nil)

	ui.Row().Key("tasks-window-toolbar").Label("tasks-window-toolbar").Style(
		style.Width(style.Fill),
		style.Height(TasksToolbarHeight),
		style.NoShrink(true),
		style.Align(style.Center),
		style.Gap(Space4),
		style.BorderWidth(0, 0, Hairline, 0),
		style.BorderColor(style.Palette.Border),
		style.Padding(func() style.Edges {
			trailingPad := Space5
			if s.tasksWindowView != "" {
				trailingPad += titleBarInsetsFor(c).Trailing
			}
			return style.Pad(0, trailingPad, 0, Space5)
		}),
	).Children(func() {
		ui.Row().Key("tasks-window-toolbar-title-wrap").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(func() string {
				kanbanStateSignal(s).Get()
				data := computeTasksShellViewData(s, ks, false)
				return tasksWindowToolbarTitle(s, ks, data.p)
			}).Style(style.SingleLine(true), style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
		})
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			dest := ks.destination
			kanbanMu.Unlock()
			return dest == "tasks"
		}, func() {
			kanbanViewSwitch(viewIdxSig)
		})
		kanbanSearchRow(s, ks, searchQuerySig)
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			dest := ks.destination
			kanbanMu.Unlock()
			return dest == "automations"
		}, func() {
			renderTasksAutomationCreate(s, ks)
		})
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			dest := ks.destination
			kanbanMu.Unlock()
			return dest == "tasks"
		}, func() {
			kanbanCreateMenu(s, ks)
		})
	})
}

func renderTasksWindowHeader(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	q := p.automationSearch
	if p.destination != "automations" {
		q = ks.searchText
	}
	renderTasksWindowToolbar(s, ks, ui.NewSignal(q))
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

func renderTasksAutomationCreate(s *chatState, ks *kanbanState) {
	as := getAutomationState(s)
	chooseOpenSig := ui.NewSignal(false)
	watchAutomationProjectPicker(s, as, chooseOpenSig)
	button := Button(ButtonOpts{
		Text:     locale.T("swmTasksNew"),
		Label:    locale.T("swmAutoNewA11y"),
		Disabled: func() bool { kanbanStateSignal(s).Get(); return !automationCanCreate(s) },
		Variant:  ButtonPrimary,
		OnClick: func() {
			kanbanMu.Lock()
			scopeID := ks.scopeID
			kanbanMu.Unlock()
			requestNewAutomation(s, scopeID, func(onChosen func(string)) {
				automationMu.Lock()
				as.pendingProjectChoice = onChosen
				as.chooseProjectOpen = true
				automationMu.Unlock()
				chooseOpenSig.Set(true)
				as.projectListState().reset()
			})
		},
	})
	background := ThemeSurfacePopover()
	native := flyoutHostWindow(ui.Current()) != nil
	appFlyoutPopover("automation-choose-project", button, chooseOpenSig, nil, appFlyoutProps{Width: 320, Placement: mygo.PlacementBottomEnd, Background: &background}, func() {
		ui.DynamicOn(func() string {
			kanbanStateSignal(s).Get()
			s.mu.Lock()
			projects := slices.Clone(s.projects)
			s.mu.Unlock()
			var b strings.Builder
			for _, p := range projects {
				b.WriteString(p.ID)
				b.WriteByte(':')
				b.WriteString(p.Name)
				b.WriteByte(';')
			}
			return b.String()
		}, func(_ string) {
			s.mu.Lock()
			projects := slices.Clone(s.projects)
			s.mu.Unlock()
			items := make([]searchListItem, 0, len(projects))
			for _, project := range projects {
				items = append(items, searchListItem{ID: project.ID, Title: project.Name})
			}
			card := ui.Column().Key("tasks-automation-project-menu")
			if !native {
				card = popoverCard(card)
			}
			card.Style(style.Width(320), style.Padding(Space2), style.Gap(Space1)).
				Children(func() {
					searchList(searchListProps{
						Key:         "tasks-automation-project",
						Label:       locale.T("swmSearchProjects"),
						Placeholder: locale.T("swmSelectProjectPlaceholder"),
						Empty:       locale.T("swmNoMatchingProjects"),
						Items:       items,
						State:       as.projectListState(),
						OnSelect: func(id string) {
							automationMu.Lock()
							choose := as.pendingProjectChoice
							as.pendingProjectChoice = nil
							as.chooseProjectOpen = false
							automationMu.Unlock()
							chooseOpenSig.Set(false)
							if choose != nil {
								choose(id)
							}
						},
						OnDismiss: func() {
							chooseOpenSig.Set(false)
						},
					})
				})
		})
	})
}

func kanbanCreateMenu(s *chatState, ks *kanbanState) {
	newMenuOpenSig := ui.NewSignal(false)
	ui.Watch(newMenuOpenSig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		kanbanMu.Lock()
		ks.newMenuOpen = v
		kanbanMu.Unlock()
		s.invalidateKanban()
	})
	ui.WatchFunc(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		open := ks.newMenuOpen
		kanbanMu.Unlock()
		return open
	}, func(open, _ bool) {
		if newMenuOpenSig.Peek() != open {
			newMenuOpenSig.Set(open)
		}
	}, nil)
	ui.Row().Key("kanban-create-menu").Style(style.Align(style.Center), style.Gap(Space0)).Children(func() {
		IconButton(IconButtonProps{Icon: IconPlus(), Label: locale.T("swmKanbanNewTask"), OnClick: func() { kanbanNewTaskAction(s) }, Variant: ButtonSecondary})
		btn := ui.ButtonBase().Key("kanban-create-toggle").Label(locale.T("swmKanbanNewMenuA11y")).
			Style(composerPressStyle(true), style.Width(ControlSM), style.Height(ControlSM), style.Align(style.Center), style.Justify(style.Center)).
			OnClick(func() {
				next := !newMenuOpenSig.Peek()
				kanbanMu.Lock()
				ks.newMenuOpen = next
				kanbanMu.Unlock()
				newMenuOpenSig.Set(next)
				s.invalidateKanban()
			})
		btn.Children(func() {
			ui.Icon(IconChevronDown()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
		})
		anchoredMenu("kanban-create-picker", btn, newMenuOpenSig, func() {
			kanbanMu.Lock()
			ks.newMenuOpen = false
			kanbanMu.Unlock()
			newMenuOpenSig.Set(false)
			s.invalidateKanban()
		}, 180, 220, 200, func() {
			popoverCard(ui.Column().Key("kanban-create-card").Style(style.Padding(Space1)).Children(func() {
				newGoalLabel := locale.T("swmKanbanNewGoal")
				Button(ButtonOpts{Text: newGoalLabel, Label: newGoalLabel, Variant: ButtonGhost, OnClick: func() {
					kanbanMu.Lock()
					ks.newMenuOpen = false
					kanbanMu.Unlock()
					newMenuOpenSig.Set(false)
					kanbanNewGoalAction(s)
				}})
			}))
		})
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
func kanbanViewSwitch(viewIdx *ui.Signal[int]) ui.Element {
	return Segmented("kanban-view-switch", viewIdx, []Segment{
		{Label: locale.T("swmKanbanViewBoard")},
		{Label: locale.T("swmKanbanViewList")},
	}, nil).Label(locale.T("swmKanbanViewSwitchA11y")).Style(style.NoShrink(true))
}

// kanbanSearchRow 渲染看板自有的小号搜索行：高 24、宽 140、1pt 细边框。
// 不再用统一搜索框的胶囊外观，避免在头部占宽过多。
func kanbanSearchRow(s *chatState, ks *kanbanState, query *ui.Signal[string]) {
	var in *ui.TextInputElement
	row := ui.Row().Key("kanban-search-row").
		Style(style.Width(TasksSearchWidth), style.Height(ControlSM), style.Radius(RadiusSM), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Background(style.Palette.Text.Alpha(0.08)), style.Padding(0, Space3), style.Gap(Space2), style.Align(style.Center), style.MinWidth(TasksSearchMinWidth)).
		OnClick(func() {
			if in != nil {
				in.Focus()
			}
		})

	row.Children(func() {
		ui.Icon(IconSearch()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))

		in = ui.TextInput(query).Placeholder(locale.T("swmKanbanFilterTasksPlaceholder"))
		in.Key("kanban-search-input").
			Label(locale.T("swmKanbanFilterTasksA11y")).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.Background(style.Transparent), style.Padding(0), style.Grow(1), style.MinWidth(0))

		ui.Shortcut(ui.Cmd, ui.KeyF, func() { in.Focus() })
		ui.Effect(func() {
			kanbanStateSignal(s).Get()
			if kanbanKeyboardSearchFocus(s, false) {
				in.Focus()
			}
		})

		ui.Show(func() bool {
			return query != nil && query.Get() != ""
		}, func() {
			clear := ui.ButtonBase().Key("kanban-search-clear").
				Style(composerPressStyle(true),
					style.Width(IconSM), style.Height(IconSM), style.Radius(RadiusSM),
					style.Align(style.Center), style.Justify(style.Center), style.Cursor(style.CursorPointer),
					style.Background(style.Palette.Text.Alpha(0.10)),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.20)))).
				Label(locale.T("swmClearSearch")).
				Tooltip(locale.T("swmClearSearch")).
				OnClick(func() {
					if query != nil {
						query.Set("")
					}
					kanbanMu.Lock()
					if ks.destination == "automations" {
						ks.automationSearch = ""
					} else {
						ks.searchText = ""
					}
					kanbanMu.Unlock()
					s.invalidateKanban()
				})
			clear.Children(func() {
				ui.Icon(IconX()).Style(style.Width(microIconSize), style.Height(microIconSize), style.TextColor(style.Palette.TextMuted))
			})
		})
	})
}

// renderKanbanModalBody 渲染弹窗内容区：按视图模式在看板、列表、自动化与全部项目概览之间切换。
func renderKanbanModalBody(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	if kanbanModalBodyRenderHook != nil {
		kanbanModalBodyRenderHook()
	}
	c := ui.Current()
	ui.Column().Key("kanban-modal-body").
		Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Padding(Space5), style.Gap(Space3)).
		Children(func() {
			renderKanbanSelectionBar(s, ks)

			// 1. 版本冲突横幅
			if p.conflict {
				ui.Row().Key("kanban-conflict-banner").
					Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Radius(RadiusMD), style.Background(style.Palette.Warning.Alpha(0.16)), style.Align(style.Center), style.Gap(Space4)).
					Children(func() {
						ui.Icon(IconOctagonAlert()).
							Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Warning))
						ui.Text(locale.T("swmAutoConflictModified")).
							Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Warning), style.Grow(1))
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
			if p.destination == "automations" {
				ui.Column().Key("kanban-automations-embed").Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), motionDialog()).Children(func() {
					renderAutomationScopedBody(s, automationWorkspaceProps{ScopeID: p.scopeID, SearchText: p.automationSearch, AvailableWidth: max(0, p.boardWidth-Space5*2), ClearSearch: func() {
						kanbanMu.Lock()
						ks.automationSearch = ""
						kanbanMu.Unlock()
						s.invalidateKanban()
					}})
				})
				return
			}

			// 2b. 一级「待你处理」聚合视图
			if p.destination == "attention" {
				renderTasksAttentionView(s, ks, p)
				return
			}

			if p.errMsg != "" && (len(p.board.Tasks) > 0 || len(p.board.Goals) > 0) {
				ui.Row().Key("kanban-refresh-error").Style(style.Align(style.Center), style.Gap(Space3)).Children(func() {
					ui.Text(locale.T("swmRefreshFailedTitle")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
					retryLabel := locale.T("commonRetry")
					Button(ButtonOpts{Text: retryLabel, Label: retryLabel, Variant: ButtonGhost, OnClick: func() { s.loadKanban(p.scopeID) }})
				})
			}

			// 3. 目标区域 (Goals)
			attentionGoals := 0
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
					ui.ButtonBase().Key("tasks-attention-goal-"+goal.ID).Label(locale.T("swmKanbanConfirmGoalPlanA11y", "id", goal.ID)).Style(style.Width(style.Fill), style.Height(RowHeight), style.Align(style.Center), style.Gap(Space3)).OnClick(func() {
						kanbanMu.Lock()
						ks.goalID = goal.ID
						ks.viewFilter = ""
						ks.goalDetailOpen = true
						kanbanMu.Unlock()
						s.invalidateKanban()
					}).Children(func() {
						ui.Icon(IconOctagonAlert()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Warning))
						ui.Text(title).Style(style.SingleLine(true), style.TextColor(style.Palette.Text))
					})
				}
			}
			for _, goal := range p.board.Goals {
				if goal.ID != p.goalID {
					continue
				}
				goal := goal
				title := goal.Title
				if title == "" {
					title = goal.Prompt
				}
				ui.ButtonBase().Key("kanban-selected-goal-"+goal.ID).Label(locale.T("swmGoalDetailA11y", "title", title)).Style(style.Width(style.Fill), style.Height(ControlMD), style.NoShrink(true), style.Align(style.Center), motionCollapse()).OnClick(func() { kanbanMu.Lock(); ks.goalDetailOpen = true; kanbanMu.Unlock(); s.invalidateKanban() }).Children(func() {
					ui.Textf("%s · %d/%d", title, goal.Done, goal.Total).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text))
				})
				break
			}

			// 4. 全部项目概览

			// 5. 三态处理与看板五列主体
			if p.loading && len(p.board.Tasks) == 0 && len(p.board.Goals) == 0 {
				ui.Column().Key("kanban-loading-box").
					Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).
					Children(func() {
						LoadingIndicator(nil, locale.T("swmKanbanLoading"), IconLG)
					})
				return
			}

			if p.errMsg != "" && len(p.board.Tasks) == 0 && len(p.board.Goals) == 0 {
				ui.Column().Key("kanban-error-box").
					Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).
					Children(func() {
						ui.Icon(IconOctagonAlert()).
							Style(style.Width(ControlSM), style.Height(ControlSM), style.TextColor(style.Palette.Danger))
						ui.Text(p.errMsg).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
						retryLabel := locale.T("commonRetry")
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
			if !hasProjects {
				addProj := locale.T("swmAddProject")
				ui.Column().Key("kanban-no-projects").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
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
						Button(ButtonOpts{
							Icon:     IconPlus(),
							Text:     locale.T("swmKanbanNewTask"),
							Label:    locale.T("swmKanbanEmptyNewTaskA11y"),
							Disabled: func() bool { return p.projectID == "" },
							OnClick: func() {
								kanbanNewTaskAction(s)
							},
							Variant: ButtonPrimary,
						})
					},
				}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center))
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
						Button(ButtonOpts{Text: clearLabel, Label: clearLabel, Variant: ButtonSecondary, OnClick: func() {
							kanbanMu.Lock()
							ks.searchText = ""
							ks.goalID = ""
							ks.viewFilter = ""
							ks.originFilter = ""
							kanbanMu.Unlock()
							s.invalidateKanban()
						}})
					},
				}).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center))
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
				boardWidth = c.Size().Peek().Width
			}
			colWidth := kanbanColumnWidthFor(max(0, boardWidth-2*Space5), len(kanbanColumnDefs)-collapsed, collapsed)
			ui.Row().Key("kanban-columns-row").
				TrackScroll(ensureScrollState(&ks.columnsScroll)).
				Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0), style.Gap(kanbanColumnSpacing), style.Overflow(style.ScrollX)).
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
		Style(style.Width(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Gap(Space2)).
		Children(func() {
			for _, opt := range options {
				opt := opt
				Capsule(CapsuleProps{
					Key:         opt.key,
					Text:        opt.label,
					Size:        ControlSM,
					Interactive: true,
					Selected:    func() bool { return originFilter == opt.value },
					OnClick: func() {
						kanbanMu.Lock()
						ks.originFilter = opt.value
						kanbanMu.Unlock()
						s.invalidateKanban()
					},
				}).Label(opt.key)
			}
		})
}
