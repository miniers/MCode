package mcodeui

import (
	"context"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

var (
	paletteMu     sync.Mutex
	paletteStates = make(map[*chatState]*paletteState)

	// paletteVisibleBuildCount 记录 paletteVisibleItems 实际重算次数，供缓存回归测试观测。
	paletteVisibleBuildCount atomic.Int64
)

const (
	paletteWidth         float32 = 560
	paletteWindowInset   float32 = 40
	paletteCardInset     float32 = 80
	paletteListMaxHeight float32 = 360
)

// paletteState 维护单个聊天会话视图下的命令面板状态。
type paletteState struct {
	open            bool
	query           string
	prevQuery       string
	selected        int
	scrollSelection bool
	openPub         snapPub[uint64]
	resultsPub      snapPub[uint64]

	// 消息正文搜索结果：msgHits 是 msgQuery 的命中，msgPending 是已经排上防抖的查询串，
	// msgSeq 是请求序号（只有最新一次的异步结果会被采纳），msgTimer 是防抖定时器，
	// msgSearching 表示防抖或搜索请求仍在途。
	msgErr       string
	msgHits      []MessageSearchHit
	msgQuery     string
	msgPending   string
	msgSeq       uint64
	msgTimer     *time.Timer
	msgSearching bool

	// 候选列表缓存：只在面板打开、query 变化、语言变化或消息搜索结果到达时重算。
	cachedItems  []paletteItem
	cachedQuery  string
	cachedInputs paletteInputs
	cachedLocale string
	cacheValid   bool

	// 任务、目标与自动化内存缓存（受 paletteMu 保护，避免与后台 goroutine 竞态）。
	cachedTasks       []KanbanTask
	cachedGoals       []KanbanGoal
	cachedAutomations []Automation
	cachedDecisions   []StewardDecisionItem
	taskCacheSeq      uint64
	taskCacheVer      uint64
	cachedTaskVer     uint64
	taskCacheOpen     bool
}

// getPaletteState 获取或初始化当前 chatState 的命令面板状态。
func getPaletteState(s *chatState) *paletteState {
	if s == nil {
		return nil
	}
	paletteMu.Lock()
	defer paletteMu.Unlock()
	st, ok := paletteStates[s]
	if !ok {
		st = &paletteState{}
		paletteStates[s] = st
	}
	return st
}

// paletteItem 表示命令面板中的单个匹配候选条目。
// keywords 是只参与搜索、不显示的关键词（别名、别称），用来让「总管」「话题」这类说法也能命中。
type paletteItem struct {
	id          string
	kind        string
	title       string
	subtitle    string
	statusText  string
	statusColor func() style.Color
	keywords    string
	shortcutID  string
	run         func(s *chatState)
}

// sidePanePaletteItems 由 side_pane.go 的注册表生成右侧分栏面板的命令面板开关项。
// 循环变量先拷贝到局部变量，避免所有 run 闭包捕获同一个值。
func sidePanePaletteItems(s *chatState) []paletteItem {
	panes := visibleSidePanes(s)
	items := make([]paletteItem, 0, len(panes)+1)
	for _, p := range panes {
		toggle := p.toggle
		title := locale.T("sidePalToggleSidePane", "title", p.displayTitle())
		zhTitle := locale.In("zh-Hans").T("sidePalToggleSidePane", "title", p.title)
		if p.id == sidePaneGitID {
			title = p.displayPaletteTitle()
			zhTitle = p.paletteTitle
		}
		keywords := zhTitle
		if p.title != "" && !strings.Contains(keywords, p.title) {
			keywords += " " + p.title
		}
		items = append(items, paletteItem{
			id:         p.paletteID,
			shortcutID: p.actionID,
			kind:       "command",
			title:      title,
			keywords:   keywords,
			run: func(cs *chatState) {
				if toggle != nil {
					toggle(cs)
				}
			},
		})
	}
	items = append(items, paletteItem{id: "cmd-toggle-inspector", shortcutID: "toggle-inspector", kind: "command", title: locale.T("sidePalToggleInspector"), run: toggleInspector})
	return items
}

func readMemoryKanbanSnapshot(s *chatState) ([]KanbanTask, []KanbanGoal) {
	if s == nil {
		return nil, nil
	}
	kanbanMu.Lock()
	defer kanbanMu.Unlock()
	ks := kanbanStates[s]
	if ks == nil {
		return nil, nil
	}
	var tasks []KanbanTask
	if len(ks.board.Tasks) > 0 {
		tasks = make([]KanbanTask, len(ks.board.Tasks))
		copy(tasks, ks.board.Tasks)
	}
	var goals []KanbanGoal
	if len(ks.board.Goals) > 0 {
		goals = make([]KanbanGoal, len(ks.board.Goals))
		copy(goals, ks.board.Goals)
	}
	return tasks, goals
}

func readMemoryAutomationSnapshot(s *chatState) []Automation {
	if s == nil {
		return nil
	}
	automationMu.Lock()
	defer automationMu.Unlock()
	as := automationStates[s]
	if as == nil || len(as.autos) == 0 {
		return nil
	}
	autos := make([]Automation, len(as.autos))
	copy(autos, as.autos)
	return autos
}

func readMemoryDecisionSnapshot(s *chatState) []StewardDecisionItem {
	if s == nil {
		return nil
	}
	stewardOpenMu.Lock()
	st := stewardOpenStates[s]
	stewardOpenMu.Unlock()
	if st == nil {
		return nil
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.openDecisions) == 0 {
		return nil
	}
	decisions := make([]StewardDecisionItem, len(st.openDecisions))
	copy(decisions, st.openDecisions)
	return decisions
}

func paletteSlicesEqual[T any](a, b []T) bool {
	if len(a) == 0 && len(b) == 0 {
		return true
	}
	return reflect.DeepEqual(a, b)
}

func paletteTasksState(s *chatState) *chatState {
	tasksWindowMu.Lock()
	ts := tasksWindowState
	tasksWindowMu.Unlock()
	if ts == nil {
		return s
	}
	return ts
}

func paletteWithTasksWindow(s *chatState, view string, fn func(ts *chatState)) {
	s.openTasksWindow(view)
	ts := paletteTasksState(s)
	fn(ts)
	ts.invalidate()
}

// buildPaletteItems 收集全部候选项目：命令优先，随后是所有会话与项目。
func buildPaletteItems(s *chatState) []paletteItem {
	if s == nil {
		return nil
	}

	items := make([]paletteItem, 0, 6)

	for _, command := range []struct {
		id, titleKey, action string
	}{
		{"cmd-git-commit", "sidePalGitCommit", "commit"},
		{"cmd-git-push", "sidePalGitPush", "push"},
		{"cmd-git-pull", "sidePalGitPull", "pull"},
		{"cmd-git-fetch", "sidePalGitFetch", "fetch"},
		{"cmd-git-switch-branch", "sidePalGitSwitchBranch", "branch"},
		{"cmd-git-history", "sidePalGitHistory", "history"},
	} {
		command := command
		items = append(items, paletteItem{id: command.id, kind: "command", title: locale.T(command.titleKey), run: func(cs *chatState) {
			if command.action == "commit" {
				openReviewUncommitted(cs, "")
				return
			}
			inspectorSelect(cs, sidePaneGitID, false)
			ps := getGitPaneState(cs)
			if ps == nil {
				return
			}
			switch command.action {
			case "history":
				cs.invalidate()
			case "branch":
				openBranchPopover(cs, ps.threadID)
				ps.branchOpen = true
				cs.invalidate()
			default:
				ps.run(command.action)
			}
		}})
	}

	// 1. 命令优先
	items = append(items,
		paletteItem{
			id:         "cmd-new-thread",
			shortcutID: "new-thread",
			kind:       "command",
			title:      locale.T("sideProjNewChat"),
			run: func(cs *chatState) {
				cs.closeWorkspace()
				cs.createNewThread()
			},
		},
		paletteItem{
			id:         "cmd-add-project",
			shortcutID: "add-project",
			kind:       "command",
			title:      locale.T("sideFooterAddProject"),
			run: func(cs *chatState) {
				cs.promptAddProject()
			},
		},
		paletteItem{
			id:         "cmd-open-settings",
			shortcutID: "open-settings",
			kind:       "command",
			title:      locale.T("sidePalOpenSettings"),
			run: func(cs *chatState) {
				openSettingsWindow(cs, "")
			},
		},
	)
	for _, page := range settingsPages() {
		if page.id == "about" {
			continue
		}
		pageID := page.id
		items = append(items, paletteItem{
			id:       "cmd-settings-" + pageID,
			kind:     "command",
			title:    locale.T("sidePalSettingsPage", "title", page.displayTitle()),
			keywords: "设置 settings " + page.title + " " + page.displayTitle() + " " + strings.Join(page.keywords, " "),
			run: func(cs *chatState) {
				openSettingsWindow(cs, pageID)
			},
		})
	}
	items = append(items,
		paletteItem{
			id:    "cmd-check-update",
			kind:  "command",
			title: locale.T("sidePalCheckUpdate"),
			run:   openAboutAndCheckUpdate,
		},
		paletteItem{
			id:    "cmd-changelog",
			kind:  "command",
			title: locale.T("sidePalChangelog"),
			run: func(cs *chatState) {
				if getChatSettings(cs) == nil {
					return
				}
				if versions := changelogVersions(); len(versions) > 0 {
					aboutChangelogExpanded[versions[0].Version] = true
				}
				openSettingsWindow(cs, "about")
				if st := currentSettingsWindowState(); st != nil {
					st.focusSettingsItem(settingsItemHit{Item: settingsItem{ID: "row-about-changelog", Page: "about"}})
				}
			},
		},
		paletteItem{
			id:    "cmd-open-tasks",
			kind:  "command",
			title: locale.T("sidePalOpenTasks"),
			run: func(cs *chatState) {
				cs.openTasksWindow("tasks")
			},
		},
		paletteItem{
			id:    "cmd-open-automations",
			kind:  "command",
			title: locale.T("sidePalOpenAutomations"),
			run: func(cs *chatState) {
				cs.openTasksWindow("automations")
			},
		},
		paletteItem{
			id:         "cmd-toggle-terminal",
			shortcutID: "toggle-terminal",
			kind:       "command",
			title:      locale.T("sidePalToggleTerminal"),
			run: func(cs *chatState) {
				toggleTerminal(cs)
			},
		},
	)
	items = append(items,
		paletteItem{id: "cmd-toggle-sidebar", shortcutID: "toggle-sidebar", kind: "command", title: locale.T("sidePalToggleSidebar"), run: toggleSidebarPersisted},
		paletteItem{id: "cmd-toggle-activity", shortcutID: "toggle-activity", kind: "command", title: locale.T("sidePalActivity"), run: func(cs *chatState) { cs.toggleActivityView() }},
		paletteItem{id: "cmd-show-shortcuts", shortcutID: "show-shortcuts", kind: "command", title: locale.T("sidePalShowShortcuts"), run: func(cs *chatState) { cs.toggleShortcutHelp() }},
	)
	items = append(items,
		paletteItem{id: "cmd-new-task", kind: "command", title: locale.T("sidePalNewTask"), run: func(cs *chatState) {
			paletteWithTasksWindow(cs, "tasks", kanbanNewTaskAction)
		}},
		paletteItem{id: "cmd-new-goal", kind: "command", title: locale.T("sidePalNewGoal"), run: func(cs *chatState) {
			paletteWithTasksWindow(cs, "tasks", kanbanNewGoalAction)
		}},
		paletteItem{id: "cmd-toggle-kanban-view", kind: "command", title: locale.T("sidePalToggleKanbanView"), run: func(cs *chatState) {
			paletteWithTasksWindow(cs, "tasks", func(ts *chatState) {
				ks := getKanbanState(ts)
				kanbanMu.Lock()
				if ks.viewMode == config.KanbanViewList {
					ks.viewMode = config.KanbanViewKanban
				} else {
					ks.viewMode = config.KanbanViewList
				}
				kanbanMu.Unlock()
			})
		}},
		paletteItem{id: "cmd-tasks-attention", kind: "command", title: locale.T("sidePalNeedsYou"), run: func(cs *chatState) {
			cs.openTasksWindowTarget(taskCenterTarget{Kind: "attention"})
		}},
	)
	if automationCanCreate(s) {
		items = append(items, paletteItem{id: "cmd-new-automation", kind: "command", title: locale.T("sidePalNewAutomation"), run: func(cs *chatState) {
			paletteWithTasksWindow(cs, "automations", func(ts *chatState) {
				ks := getKanbanState(ts)
				kanbanMu.Lock()
				scopeID := ks.scopeID
				kanbanMu.Unlock()
				if scopeID == "" {
					scopeID = cs.currentWorkspaceProjectID()
				}
				requestNewAutomation(ts, scopeID, nil)
			})
		}})
	}
	ts := paletteTasksState(s)
	var focused KanbanTask
	kanbanKeyboardMu.Lock()
	if kb := kanbanKeyboardStates[ts]; kb != nil && kb.focusID != "" {
		for _, task := range kb.tasks {
			if task.ID == kb.focusID {
				focused = task
				break
			}
		}
	}
	kanbanKeyboardMu.Unlock()
	if focused.ID != "" {
		items = append(items, paletteItem{id: "cmd-task-detail", kind: "command", title: locale.T("sidePalOpenTaskDetail"), run: func(cs *chatState) {
			paletteWithTasksWindow(cs, "tasks", func(ts *chatState) { ts.openTaskDetail(focused) })
		}})
		actions := kanbanActions(focused, kanbanTaskBusy(getKanbanState(ts), focused.ID))
		for _, opt := range actions.menu {
			if actions.targets[opt.status] == "review" {
				continue
			}
			target := opt.status
			items = append(items, paletteItem{id: "cmd-task-move-" + target, kind: "command", title: locale.T("sidePalMoveTask", "label", opt.label), run: func(cs *chatState) {
				paletteWithTasksWindow(cs, "tasks", func(ts *chatState) { ts.performKanbanTarget(focused, target) })
			}})
		}
	}

	// 总管入口：与侧栏、项目右键菜单共用同一组函数。
	items = append(items, stewardPaletteItems(s)...)

	// 右侧分栏面板（改动、文件管理、网页预览）的开关项由 side_pane.go 的注册表生成。
	items = append(items, sidePanePaletteItems(s)...)
	items = append(items, paletteItem{
		id:         "cmd-toggle-diff",
		shortcutID: "toggle-diff",
		kind:       "command",
		title:      locale.T("sidePalGitTurnChanges"),
		run:        func(cs *chatState) { cs.toggleDiffPanel() },
	})

	s.mu.Lock()
	selectedTID := s.selectedThreadID
	selectedThread, _ := s.threadSnapshotLocked(selectedTID)
	s.mu.Unlock()
	for _, sess := range s.cachedTerminalSessions(selectedThread.ProjectID) {
		title := strings.TrimSpace(sess.Title)
		if title == "" {
			title = sess.ID
		}
		subtitle := terminalSessionAgentName(sess.Agent)
		if sess.Active {
			subtitle += " · " + locale.T("cmpTerminalSessionsRunningBranch")
		}
		projectID := selectedThread.ProjectID
		items = append(items, paletteItem{
			id: "terminal-session-" + sess.ID, kind: "thread", title: title, subtitle: subtitle,
			run: func(cs *chatState) { cs.resumeTerminalSession(projectID, sess) },
		})
	}
	if selectedTID != "" {
		pinTitle, dormantTitle := locale.T("sidePalPinChat"), locale.T("sidePalDormantChat")
		if selectedThread.Pinned {
			pinTitle = locale.T("sidePalUnpinChat")
		}
		if selectedThread.Dormant {
			dormantTitle = locale.T("sidePalReactivateChat")
		}
		items = append(items,
			paletteItem{id: "cmd-pin-thread", kind: "command", title: pinTitle, run: func(cs *chatState) { cs.setThreadPinned(selectedTID, !selectedThread.Pinned) }},
			paletteItem{id: "cmd-archive-thread", shortcutID: "archive-thread", kind: "command", title: locale.T("sidePalArchiveChat"), run: func(cs *chatState) { cs.archiveThreadWithUndo(selectedThread.ProjectID, selectedTID) }},
			paletteItem{id: "cmd-dormant-thread", shortcutID: "dormant-thread", kind: "command", title: dormantTitle, run: func(cs *chatState) {
				if selectedThread.Dormant {
					cs.setThreadDormant(selectedTID, false)
				} else {
					cs.markDormantWithUndo(selectedThread.ProjectID, selectedTID)
				}
			}},
			paletteItem{id: "cmd-rename-thread", kind: "command", title: locale.T("sidePalRenameChat"), run: func(cs *chatState) { cs.openRenameModal(selectedTID, selectedThread.Title) }},
		)
	}

	if s.openThreadWindow != nil && selectedTID != "" {
		items = append(items, paletteItem{
			id:    "cmd-open-thread-window",
			kind:  "command",
			title: locale.T("sidePalOpenInNewWindow"),
			run: func(cs *chatState) {
				cs.mu.Lock()
				curTID := cs.selectedThreadID
				cs.mu.Unlock()
				if cs.openThreadWindow != nil && curTID != "" {
					cs.openThreadWindow(curTID)
				}
			},
		})
	}

	// 会话转发：选中会话时才出现，与右键菜单、⇧⌘D 共用 forwardSelectedThread。
	if selectedTID != "" {
		items = append(items, paletteItem{
			id:         "cmd-forward-thread",
			shortcutID: "forward-thread",
			kind:       "command",
			title:      locale.T("sideThreadForwardToNew"),
			keywords:   "转发 继续 新会话 forward continue",
			run: func(cs *chatState) {
				cs.forwardSelectedThread()
			},
		})
	}

	// 2. 全部会话与 3. 全部项目，在 s.mu 保护下读取数据
	s.mu.Lock()
	projects := make([]Project, len(s.projects))
	copy(projects, s.projects)

	threads := withoutProvisional(s.threads)

	projNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projNames[p.ID] = p.Name
	}
	threadProjects := make(map[string]string, len(s.threads))
	for _, th := range s.threads {
		if th.ID != "" && th.ProjectID != "" {
			threadProjects[th.ID] = th.ProjectID
		}
	}
	s.mu.Unlock()

	for _, th := range threads {
		tID := th.ID
		title := th.Title
		if title == "" {
			title = locale.T("sidePalUntitledChat")
		}
		subtitle := projNames[th.ProjectID]
		items = append(items, paletteItem{
			id:       "thread-" + tID,
			kind:     "thread",
			title:    title,
			subtitle: subtitle,
			run: func(cs *chatState) {
				cs.closeWorkspace()
				cs.selectThread(tID)
			},
		})
	}

	// 2.5 未答决策、任务、目标与自动化（只读内存快照，严禁 IO）
	var (
		tasks     []KanbanTask
		goals     []KanbanGoal
		autos     []Automation
		decisions []StewardDecisionItem
	)
	if p := getPaletteState(s); p != nil {
		paletteMu.Lock()
		if len(p.cachedTasks) > 0 {
			tasks = make([]KanbanTask, len(p.cachedTasks))
			copy(tasks, p.cachedTasks)
		}
		if len(p.cachedGoals) > 0 {
			goals = make([]KanbanGoal, len(p.cachedGoals))
			copy(goals, p.cachedGoals)
		}
		if len(p.cachedAutomations) > 0 {
			autos = make([]Automation, len(p.cachedAutomations))
			copy(autos, p.cachedAutomations)
		}
		if len(p.cachedDecisions) > 0 {
			decisions = make([]StewardDecisionItem, len(p.cachedDecisions))
			copy(decisions, p.cachedDecisions)
		}
		paletteMu.Unlock()
	}
	if len(tasks) == 0 || len(goals) == 0 {
		memTasks, memGoals := readMemoryKanbanSnapshot(s)
		if len(tasks) == 0 {
			tasks = memTasks
		}
		if len(goals) == 0 {
			goals = memGoals
		}
	}
	if len(autos) == 0 {
		autos = readMemoryAutomationSnapshot(s)
	}
	if len(decisions) == 0 {
		decisions = readMemoryDecisionSnapshot(s)
	}

	taskProjects := make(map[string]string, len(tasks))
	for _, t := range tasks {
		if t.ID != "" && t.ProjectID != "" {
			taskProjects[t.ID] = t.ProjectID
		}
	}

	for _, d := range decisions {
		if d.ID == "" {
			continue
		}
		if d.Status != "" && d.Status != "open" {
			continue
		}
		decision := d
		title := strings.TrimSpace(decision.Question)
		if title == "" {
			title = decision.ID
		}
		pid := ""
		if decision.TaskID != "" {
			pid = taskProjects[decision.TaskID]
		}
		if pid == "" && decision.ThreadID != "" {
			pid = threadProjects[decision.ThreadID]
		}
		projName := projNames[pid]
		subtitle := projName
		if subtitle == "" {
			subtitle = decision.TaskID
		}
		kwParts := []string{
			"总管 决策 待你处理 decision steward",
			decision.ID,
			decision.TaskID,
			projName,
		}
		items = append(items, paletteItem{
			id:         "decision-" + decision.ID,
			kind:       "decision",
			title:      title,
			subtitle:   subtitle,
			statusText: locale.T("sidePalNeedsYou"),
			statusColor: func() style.Color {
				return ThemeWarning()
			},
			keywords: strings.Join(kwParts, " "),
			run: func(cs *chatState) {
				cs.openTasksWindowTarget(taskCenterTarget{
					Kind:      "decision",
					ID:        decision.ID,
					ProjectID: pid,
					Title:     decision.Question,
				})
			},
		})
	}

	for _, t := range tasks {
		task := t
		title := task.Title
		if title == "" {
			title = task.ID
		}
		projName := projNames[task.ProjectID]
		badge := taskBadgeLabel(task)
		kwParts := []string{
			taskStatusLabel(task.Status),
			kanbanColumnLabel(kanbanDisplayColumn(task)),
			badge,
			projName,
			"任务 kanban task",
		}
		if isStewardTaskOrigin(task.Origin) {
			kwParts = append(kwParts, "总管")
		}
		items = append(items, paletteItem{
			id:         "task-" + task.ID,
			kind:       "task",
			title:      title,
			subtitle:   projName,
			statusText: badge,
			statusColor: func() style.Color {
				return kanbanStatusColor(task.Status)
			},
			keywords: strings.Join(kwParts, " "),
			run: func(cs *chatState) {
				cs.openTasksWindowTarget(taskCenterTarget{
					Kind:      "task",
					ID:        task.ID,
					ProjectID: task.ProjectID,
					Title:     task.Title,
				})
			},
		})
	}

	for _, g := range goals {
		goal := g
		title := goal.Title
		if title == "" {
			title = goal.Prompt
		}
		if title == "" {
			title = goal.ID
		}
		projName := projNames[goal.ProjectID]
		statusText := goalStatusLabel(goal.Status)
		kwParts := []string{
			statusText,
			projName,
			"目标 goal",
		}
		items = append(items, paletteItem{
			id:         "goal-" + goal.ID,
			kind:       "goal",
			title:      title,
			subtitle:   projName,
			statusText: statusText,
			statusColor: func() style.Color {
				return goalStatusBadgeColor(goal.Status)
			},
			keywords: strings.Join(kwParts, " "),
			run: func(cs *chatState) {
				cs.openTasksWindowTarget(taskCenterTarget{
					Kind:      "goal",
					ID:        goal.ID,
					ProjectID: goal.ProjectID,
					Title:     title,
				})
			},
		})
	}

	for _, a := range autos {
		auto := a
		title := auto.Name
		if title == "" {
			title = auto.ID
		}
		projName := projNames[auto.ProjectID]
		statusText, statusKind := automationCardStatus(auto, false)
		runLabel, _ := automationRunStatusDict(auto.LastRunStatus)
		kwParts := []string{
			statusText,
			runLabel,
			projName,
			"自动化 automation",
		}
		if isStewardAutomationOrigin(auto.Origin) {
			kwParts = append(kwParts, "总管")
		}
		items = append(items, paletteItem{
			id:         "automation-" + auto.ID,
			kind:       "automation",
			title:      title,
			subtitle:   projName,
			statusText: statusText,
			statusColor: func() style.Color {
				return automationCardStatusColor(statusKind)
			},
			keywords: strings.Join(kwParts, " "),
			run: func(cs *chatState) {
				cs.openTasksWindowTarget(taskCenterTarget{
					Kind:      "automation",
					ID:        auto.ID,
					ProjectID: auto.ProjectID,
					Title:     title,
				})
			},
		})
	}

	projects = withoutProjects(projects, s.stewardProjectID(), s.chatsProjectID())
	for _, p := range projects {
		pID := p.ID
		items = append(items, paletteItem{
			id:       "project-" + pID,
			kind:     "project",
			title:    p.Name,
			subtitle: p.Path,
			run: func(cs *chatState) {
				cs.mu.Lock()
				projThreads := cs.threadsByProj[pID]
				var firstThreadID string
				firstThreadID = firstVisibleThreadID(projThreads)
				cs.mu.Unlock()

				if firstThreadID != "" {
					cs.closeWorkspace()
					cs.selectThread(firstThreadID)
				} else {
					cs.closeWorkspace()
					cs.createThread(pID)
				}
			},
		})
	}

	return items
}

// stewardPaletteItems 生成总管会话入口候选条目。
func stewardPaletteItems(s *chatState) []paletteItem {
	if s == nil {
		return nil
	}
	if _, ok := s.stewardClient(); !ok {
		return nil
	}

	nickname, _ := s.stewardIdentity()
	name := stewardName(nickname)
	return []paletteItem{{
		id:       "cmd-open-steward",
		kind:     "command",
		title:    locale.T("sidePalOpenSteward", "name", name),
		keywords: "总管 默默 steward 会话",
		run: func(cs *chatState) {
			cs.openStewardThread()
		},
	}}
}

func matchSubsequence(target []rune, pattern []rune) bool {
	if len(pattern) == 0 {
		return true
	}
	pi := 0
	for _, r := range target {
		if r == pattern[pi] {
			pi++
			if pi == len(pattern) {
				return true
			}
		}
	}
	return false
}

// filterPaletteItems 根据输入过滤命令面板候选条目。
// 前缀匹配得 3 分，子串匹配得 2 分，字符子序列（模糊）匹配得 1 分，无匹配丢弃。
// 稳定按分数降序排序，相同分数保留原有相对顺序，最多返回 50 条。
func filterPaletteItems(items []paletteItem, query string) []paletteItem {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		if len(items) > 50 {
			return items[:50]
		}
		return items
	}

	type scoredItem struct {
		item  paletteItem
		score int
	}

	patternRunes := []rune(q)
	var matched []scoredItem

	for _, it := range items {
		target := strings.ToLower(it.title + " " + it.subtitle + " " + it.keywords)
		score := 0
		if strings.HasPrefix(target, q) {
			score = 3
		} else if strings.Contains(target, q) {
			score = 2
		} else if matchSubsequence([]rune(target), patternRunes) {
			score = 1
		}

		if score > 0 {
			matched = append(matched, scoredItem{item: it, score: score})
		}
	}

	sort.SliceStable(matched, func(i, j int) bool {
		return matched[i].score > matched[j].score
	})

	if len(matched) > 50 {
		matched = matched[:50]
	}

	result := make([]paletteItem, len(matched))
	for i, sm := range matched {
		result[i] = sm.item
	}
	return result
}

// paletteVisibleItems 把过滤后的候选条目与消息正文搜索结果合成一份列表。
// 渲染与键盘上下键/Enter 都基于这份列表，保证选中下标与画面一致。
func paletteVisibleItems(s *chatState, p *paletteState, query string) []paletteItem {
	paletteVisibleBuildCount.Add(1)
	items := filterPaletteItems(buildPaletteItems(s), query)
	msgItems := paletteMessageItems(p, query)
	if len(msgItems) == 0 {
		return items
	}
	merged := make([]paletteItem, 0, len(items)+len(msgItems))
	merged = append(merged, items...)
	merged = append(merged, msgItems...)
	return merged
}

type paletteInputs struct {
	threadID                                    string
	catalog, tasks, steward, settings, terminal uint64
	artifacts                                   bool
}

// paletteInputState reads the domains that supply command candidates.
func paletteInputState(s *chatState, tracked bool) paletteInputs {
	if s == nil {
		return paletteInputs{}
	}
	tasks := kanbanStateSignal(paletteTasksState(s))
	catalog := s.catalogSignal()
	selection := s.selectionSignal()
	steward := stewardStateSignal(s)
	settings := sidebarSettingsSignal(s)
	terminal := s.revisionSignal(&s.terminalSessionsPub)
	if tracked {
		tasks.Get()
		catalog.Get()
		selection.Get()
		steward.Get()
		settings.Get()
		terminal.Get()
	}
	return paletteInputs{selection.Peek(), catalog.Peek().rev, tasks.Peek(), steward.Peek(), settings.Peek(), terminal.Peek(), s.openArtifactEnabled()}
}

// paletteCachedVisibleItems recomputes candidates when a source or query changes.
func paletteCachedVisibleItems(s *chatState, p *paletteState, query string) []paletteItem {
	return paletteCachedItems(s, p, query, paletteInputState(s, false))
}

func paletteCachedItems(s *chatState, p *paletteState, query string, inputs paletteInputs) []paletteItem {
	if p == nil {
		return nil
	}
	paletteMu.Lock()
	ver := p.taskCacheVer
	paletteMu.Unlock()
	loc := i18n.Locale()
	if !p.cacheValid || p.cachedQuery != query || p.cachedTaskVer != ver || p.cachedInputs != inputs || p.cachedLocale != loc {
		p.cachedItems = paletteVisibleItems(s, p, query)
		p.cachedQuery = query
		p.cachedTaskVer = ver
		p.cachedInputs = inputs
		p.cachedLocale = loc
		p.cacheValid = true
	}
	return p.cachedItems
}

func (p *paletteState) move(delta, n int) {
	p.scrollSelection = true
	if n <= 0 {
		p.selected = 0
		return
	}
	p.selected += delta
	if p.selected < 0 {
		p.selected = 0
	} else if p.selected >= n {
		p.selected = n - 1
	}
}

// openPalette 打开命令面板，并重置查询与选中项；同步预热并异步刷新任务/目标/自动化缓存。
func openPalette(s *chatState) {
	p := getPaletteState(s)
	if p == nil {
		return
	}
	s.mu.Lock()
	selected, _ := s.threadSnapshotLocked(s.selectedThreadID)
	s.mu.Unlock()
	s.refreshTerminalSessions(selected.ProjectID)
	p.open = true
	p.query = ""
	p.prevQuery = ""
	p.selected = 0
	p.scrollSelection = true
	p.cachedItems = nil
	p.cachedQuery = ""
	p.cacheValid = false
	clearMessageSearch(p)

	var (
		preTasks     []KanbanTask
		preGoals     []KanbanGoal
		preAutos     []Automation
		preDecisions []StewardDecisionItem
	)
	if s != nil {
		tasksWindowMu.Lock()
		ts := tasksWindowState
		tasksWindowMu.Unlock()

		preTasks, preGoals = readMemoryKanbanSnapshot(s)
		if len(preTasks) == 0 && len(preGoals) == 0 && ts != nil && ts != s {
			preTasks, preGoals = readMemoryKanbanSnapshot(ts)
		}

		preAutos = readMemoryAutomationSnapshot(s)
		if len(preAutos) == 0 && ts != nil && ts != s {
			preAutos = readMemoryAutomationSnapshot(ts)
		}

		preDecisions = readMemoryDecisionSnapshot(s)
		if len(preDecisions) == 0 && ts != nil && ts != s {
			preDecisions = readMemoryDecisionSnapshot(ts)
		}
	}

	paletteMu.Lock()
	if len(preTasks) > 0 {
		p.cachedTasks = preTasks
	}
	if len(preGoals) > 0 {
		p.cachedGoals = preGoals
	}
	if len(preAutos) > 0 {
		p.cachedAutomations = preAutos
	}
	if len(preDecisions) > 0 {
		p.cachedDecisions = preDecisions
	}
	p.taskCacheOpen = true
	p.taskCacheSeq++
	seq := p.taskCacheSeq
	paletteMu.Unlock()

	if s != nil && s.client != nil {
		client := s.client
		decClient, hasDecClient := client.(stewardDecisionListClient)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			var (
				board     KanbanBoard
				boardErr  error
				autos     []Automation
				autoErr   error
				decisions []StewardDecisionItem
				decErr    error
				wg        sync.WaitGroup
			)
			wg.Add(2)
			go func() {
				defer wg.Done()
				board, boardErr = client.KanbanBoard(ctx, "")
			}()
			go func() {
				defer wg.Done()
				autos, autoErr = client.Automations(ctx, "")
			}()
			if hasDecClient {
				wg.Add(1)
				go func() {
					defer wg.Done()
					decisions, decErr = decClient.StewardOpenDecisions(ctx)
				}()
			}
			wg.Wait()

			paletteMu.Lock()
			if !p.taskCacheOpen || p.taskCacheSeq != seq {
				paletteMu.Unlock()
				return
			}
			changed := false
			if boardErr == nil {
				if !paletteSlicesEqual(p.cachedTasks, board.Tasks) {
					p.cachedTasks = append([]KanbanTask(nil), board.Tasks...)
					changed = true
				}
				if !paletteSlicesEqual(p.cachedGoals, board.Goals) {
					p.cachedGoals = append([]KanbanGoal(nil), board.Goals...)
					changed = true
				}
			}
			if autoErr == nil {
				if !paletteSlicesEqual(p.cachedAutomations, autos) {
					p.cachedAutomations = append([]Automation(nil), autos...)
					changed = true
				}
			}
			if hasDecClient && decErr == nil {
				if !paletteSlicesEqual(p.cachedDecisions, decisions) {
					p.cachedDecisions = append([]StewardDecisionItem(nil), decisions...)
					changed = true
				}
			}
			if changed {
				p.taskCacheVer++
			}
			paletteMu.Unlock()

			if changed {
				publishViewRevision(s, &paletteMu, &p.resultsPub)
				s.invalidate()
			}
		}()
	}

	if s != nil {
		publishViewRevision(s, &paletteMu, &p.openPub)
		s.invalidate()
	}
}

// closePalette 关闭命令面板。
func closePalette(s *chatState) {
	p := getPaletteState(s)
	if p == nil {
		return
	}
	p.open = false
	p.cachedItems = nil
	p.cachedQuery = ""
	p.cacheValid = false
	paletteMu.Lock()
	p.taskCacheOpen = false
	p.taskCacheSeq++
	paletteMu.Unlock()
	clearMessageSearch(p)
	if s != nil {
		publishViewRevision(s, &paletteMu, &p.openPub)
		s.invalidate()
	}
}

// togglePalette 切换命令面板的打开/关闭状态。
func togglePalette(s *chatState) {
	p := getPaletteState(s)
	if p == nil {
		return
	}
	if p.open {
		closePalette(s)
	} else {
		openPalette(s)
	}
}

// executePaletteSelection 执行当前选中的条目并关闭面板。
func executePaletteSelection(s *chatState, items []paletteItem) {
	p := getPaletteState(s)
	if p == nil {
		return
	}
	var target *paletteItem
	if p.selected >= 0 && p.selected < len(items) {
		target = &items[p.selected]
	}
	closePalette(s)
	if target != nil && target.run != nil {
		target.run(s)
	}
}

// renderCommandPalette 渲染命令面板模态框。
func renderCommandPalette(s *chatState) {
	c := ui.Current()
	if s == nil {
		return
	}
	p := getPaletteState(s)
	if p == nil {
		return
	}

	if s.uiContext() == nil {
		s.bindUIContext(c)
	}
	openRev := headerUint64Signal(&paletteMu, &p.openPub)
	resultsRev := headerUint64Signal(&paletteMu, &p.resultsPub)
	inspectorSig, _ := s.inspectorTabsSignal(readInspectorTabsSnapshot(s, nil))
	openSig := ui.NewSignal(p.open)
	querySig := ui.NewSignal(p.query)
	selSig := ui.NewSignal(p.selected)

	ui.Watch(openSig.Get, func(v, prev bool) {
		if !v && prev && p.open {
			closePalette(s)
		}
	})
	ui.Watch(querySig.Get, func(v, _ string) {
		if p.query != v {
			p.query = v
			p.prevQuery = v
			p.selected = 0
			selSig.Set(0)
			p.scrollSelection = true
			if p.open {
				scheduleMessageSearch(s, p, v)
			}
		}
	})
	type paletteSync struct {
		open     bool
		query    string
		selected int
	}
	ui.WatchFunc(func() paletteSync {
		openRev.Get()
		return paletteSync{
			open:     p.open,
			query:    p.query,
			selected: p.selected,
		}
	}, func(v, _ paletteSync) {
		if !v.open {
			paletteMu.Lock()
			p.taskCacheOpen = false
			p.taskCacheSeq++
			paletteMu.Unlock()
		}
		if openSig.Peek() != v.open {
			openSig.Set(v.open)
		}
		if querySig.Peek() != v.query {
			querySig.Set(v.query)
		}
		if selSig.Peek() != v.selected {
			selSig.Set(v.selected)
		}
	}, nil)

	winSize := c.Size()
	// 这里用 DialogBase 而不是 Modal，因为 Modal 给面板自带背景与内边距，卡片外会多出一圈黑框，
	// 面板只负责限制大小，外观全部由卡片自己负责。
	ui.DialogBase(openSig, func(backdrop, panel ui.Element) {
		backdrop.Style(
			style.Align(style.Center),
			style.Justify(style.Center),
			style.Background(style.RGBA(0, 0, 0, ScrimOpacity)),
		)
		panel.Style(style.Dynamic(func() style.Attr {
			sz := winSize.Get()
			return style.Of(
				style.MaxWidth(sz.Width-paletteWindowInset),
				style.MaxHeight(sz.Height-paletteWindowInset),
			)
		}))
		ui.DynamicOn(shortcutBindingsSignal.Get, func(_ uint64) {
			if mods, key, ok := shortcutBindingFor("command-palette"); ok {
				backdrop.OverlayShortcut(mods, key, func() { closePalette(s) })
			}
		})

		currentItemsMemo := ui.NewMemoFunc(func() []paletteItem {
			resultsRev.Get()
			inspectorSig.Get()
			return paletteCachedItems(s, p, querySig.Get(), paletteInputState(s, true))
		}, nil)
		currentItems := currentItemsMemo.Get
		rowSpecsMemo := ui.NewMemoFunc(func() []paletteRowSpec {
			items := currentItemsMemo.Get()
			shortcutBindingsSignal.Get()
			specs := make([]paletteRowSpec, len(items))
			for i, it := range items {
				specs[i] = makePaletteRowSpec(it)
			}
			return specs
		}, slices.Equal)
		selectedIDMemo := ui.NewMemo(func() string {
			specs := rowSpecsMemo.Get()
			idx := selSig.Get()
			if idx >= 0 && idx < len(specs) {
				return specs[idx].id
			}
			return ""
		})
		isSelected := ui.NewSelector(selectedIDMemo)
		ui.WatchFunc(func() int {
			return len(currentItems())
		}, func(n, _ int) {
			if n > 0 {
				if p.selected < 0 {
					p.selected = 0
				} else if p.selected >= n {
					p.selected = n - 1
				}
			} else {
				p.selected = 0
			}
			if selSig.Peek() != p.selected {
				selSig.Set(p.selected)
			}
		}, nil)

		ui.Column().Key("command-palette-card").
			Style(style.Dynamic(func() style.Attr {
				sz := winSize.Get()
				return style.Of(
					style.Width(paletteWidth),
					style.MaxWidth(sz.Width-paletteCardInset),
					style.Background(ThemeSurface()),
					style.BorderColor(ThemeBorder()),
					style.BorderWidth(Hairline),
					style.Radius(RadiusLG),
					style.Padding(Space3),
					style.Gap(Space3),
				)
			})).
			Children(func() {
				// 顶部搜索输入框
				ui.Row().Key("palette-input-wrapper").
					Style(style.Width(style.Fill), style.Radius(RadiusMD), style.Background(ThemeHover().Alpha(0.25)), style.BorderColor(ThemeBorder()), style.BorderWidth(Hairline), style.Padding(Space2, Space3), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						ui.Icon(IconSearch()).
							Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))

						in := ui.TextInput(querySig).
							Placeholder(locale.T("sidePalSearchPlaceholder")).
							OnTextKey(func(k ui.TextKey) bool {
								if k.Text() != p.prevQuery {
									p.prevQuery = k.Text()
									p.selected = 0
									selSig.Set(0)
									scheduleMessageSearch(s, p, k.Text())
								}
								current := paletteCachedVisibleItems(s, p, k.Text())
								if k.Key == ui.KeyUp {
									p.move(-1, len(current))
									selSig.Set(p.selected)
									return true
								}
								if k.Key == ui.KeyDown {
									p.move(1, len(current))
									selSig.Set(p.selected)
									return true
								}
								if k.Key == ui.KeyEnter {
									executePaletteSelection(s, current)
									return true
								}
								if k.Key == ui.KeyEscape {
									closePalette(s)
									return true
								}
								return false
							})
						in.Key("palette-query-input").
							Label(locale.T("sidePalSearchPlaceholder")).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.Background(style.Transparent), style.Grow(1)).
							AutoFocus()
					})

				// 候选项列表或空状态
				hasItems := ui.NewMemo(func() bool { return len(rowSpecsMemo.Get()) != 0 })
				ui.Show(func() bool { return !hasItems.Get() }, func() {
					ui.Dynamic(func() {
						resultsRev.Get()
						ui.Row().Key("palette-empty-row").
							Style(style.Width(style.Fill), style.Padding(Space7, 0), style.Justify(style.Center)).
							Children(func() {
								title := locale.T("sidePalNoMatches")
								color := ThemeSecondaryText()
								if p.msgSearching {
									title = locale.T("sidePalSearching")
								} else if p.msgErr != "" {
									title = locale.T("sidePalSearchFailed", "err", p.msgErr)
									color = ThemeDanger()
								}
								ui.Text(title).
									Style(style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"), style.FontSize(uiFont(TypeFootnote)), style.TextColor(color))
							})
					})
				})
				ui.Show(hasItems.Get, func() {
					ui.ScrollView().Key("palette-scroll").
						Style(style.MaxHeight(paletteListMaxHeight), style.Width(style.Fill)).
						Children(func() {
							ui.Column().Key("palette-items-list").
								Style(style.Width(style.Fill), style.Gap(Space0)).
								Children(func() {
									ui.For(rowSpecsMemo, func(it paletteRowSpec) string { return it.id }, func(item paletteRowSpec) {
										row := ui.ButtonBase().Key("palette-item-" + item.id).
											Label(item.title).
											Style(style.Dynamic(func() style.Attr {
												st := style.Of(
													style.Width(style.Fill),
													style.Padding(Space3, Space3),
													style.Radius(RadiusSM),
													style.Align(style.Center),
													style.Justify(style.Start),
													style.Gap(Space3),
													style.Cursor(style.CursorPointer),
												)
												if isSelected.Is(item.id) {
													st = style.Of(st, style.Background(ThemeSelected()))
												} else {
													st = style.Of(st, style.Hover(style.Background(ThemeHover())))
												}
												return st
											})).
											OnHover(func(in bool) {
												if !in {
													return
												}
												if idx := paletteSpecIndex(rowSpecsMemo.Peek(), item.id); idx >= 0 && selSig.Peek() != idx {
													p.scrollSelection = false
													p.selected = idx
													selSig.Set(idx)
												}
											}).
											OnClick(func() {
												items := paletteCachedVisibleItems(s, p, querySig.Peek())
												if idx := paletteItemIndex(items, item.id); idx >= 0 {
													p.selected = idx
													selSig.Set(idx)
												}
												executePaletteSelection(s, items)
											})

										ui.Effect(func() {
											if isSelected.Is(item.id) && p.scrollSelection {
												p.scrollSelection = false
												row.ScrollIntoView(ui.ScrollIntoViewOptions{})
											}
										})

										kindLabel := paletteKindLabel(item.kind)
										row.Children(func() {
											ui.Box().Key("palette-kind-tag-"+item.id).
												Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(ThemeHover())).
												Children(func() {
													ui.Text(kindLabel).
														Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
												})

											ui.Text(item.title).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

											if item.statusText != "" {
												ui.Text(item.statusText).
													Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(item.statusColor), style.NoShrink(true), style.SingleLine(true))
											}

											if item.subtitle != "" {
												ui.Text(item.subtitle).
													Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))
											}
											if item.shortcut != "" {
												Kbd("palette-kbd-"+item.id, item.shortcut)
											}
										})
									})
									ui.Dynamic(func() {
										resultsRev.Get()
										if p.msgSearching {
											renderPaletteStatusRow("palette-msg-searching", locale.T("sidePalSearching"), ThemeSecondaryText())
										} else if p.msgErr != "" {
											renderPaletteStatusRow("palette-msg-error", locale.T("sidePalSearchFailed", "err", p.msgErr), ThemeDanger())
										}
									})
								})
						})
				})

				// 面板页脚：左侧按键提示，右侧当前可见结果数。
				ui.Column().Key("palette-footer").Style(style.Width(style.Fill)).Children(func() {
					ui.Box().Key("palette-footer-divider").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeBorder()))
					ui.Row().Key("palette-footer-row").
						Style(style.Width(style.Fill), style.Height(ControlMD), style.Align(style.Center), style.Gap(Space4)).
						Children(func() {
							renderPaletteFooterHint("palette-footer-nav", "↑↓", locale.T("sidePalFooterSelect"))
							renderPaletteFooterHint("palette-footer-enter", "↵", locale.T("sidePalFooterRun"))
							renderPaletteFooterHint("palette-footer-esc", "esc", locale.T("commonClose"))
							ui.Spacer()
							ui.Text(func() string {
								return locale.T("sidePalResultsCount", "count", len(rowSpecsMemo.Get()))
							}).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
						})
				})
			})
	})
}

type paletteRowSpec struct {
	id          string
	kind        string
	title       string
	subtitle    string
	statusText  string
	statusColor style.Color
	shortcut    string
}

func makePaletteRowSpec(it paletteItem) paletteRowSpec {
	sc := ""
	if mods, key, ok := shortcutBindingFor(it.shortcutID); ok {
		sc = formatShortcutKeys(mods, key)
	}
	statusCol := ThemeSecondaryText()
	if it.statusColor != nil {
		statusCol = it.statusColor()
	}
	return paletteRowSpec{
		id:          it.id,
		kind:        it.kind,
		title:       it.title,
		subtitle:    it.subtitle,
		statusText:  it.statusText,
		statusColor: statusCol,
		shortcut:    sc,
	}
}

func paletteSpecIndex(specs []paletteRowSpec, id string) int {
	for i, sp := range specs {
		if sp.id == id {
			return i
		}
	}
	return -1
}

func paletteItemIndex(items []paletteItem, id string) int {
	for i, it := range items {
		if it.id == id {
			return i
		}
	}
	return -1
}

func paletteKindLabel(kind string) string {
	switch kind {
	case "thread":
		return locale.T("sidePalKindChat")
	case "decision":
		return locale.T("sidePalKindDecision")
	case "task":
		return locale.T("sidePalKindTask")
	case "goal":
		return locale.T("sidePalKindGoal")
	case "automation":
		return locale.T("sidePalKindAutomation")
	case "project":
		return locale.T("sidePalKindProject")
	case "message":
		return locale.T("sidePalKindMessage")
	default:
		return locale.T("sidePalKindCommand")
	}
}

// renderPaletteStatusRow 在命令面板列表末尾渲染非交互的状态/错误提示行。
func renderPaletteStatusRow(key, text string, color style.Color) {
	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Padding(Space3, Space3), style.Radius(RadiusSM), style.Align(style.Center), style.Justify(style.Start), style.Gap(Space3)).
		Children(func() {
			ui.Text(text).
				Style(style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"), style.FontSize(uiFont(TypeFootnote)), style.TextColor(color))
		})
}

// renderPaletteFooterHint 渲染页脚的一组键帽加说明文字，整组带无障碍标签便于测试与读屏。
func renderPaletteFooterHint(key, kbd, label string) {
	ui.Row().Key(key).Style(style.Gap(Space1), style.Align(style.Center)).Label(kbd + " " + label).Children(func() {
		Kbd(key+"-kbd", kbd)
		ui.Text(label).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
	})
}

func openAboutAndCheckUpdate(cs *chatState) {
	if getChatSettings(cs) == nil {
		return
	}
	openSettingsWindow(cs, "about")
	if st := currentSettingsWindowState(); st != nil {
		startUpdateCheck(st)
	}
}
