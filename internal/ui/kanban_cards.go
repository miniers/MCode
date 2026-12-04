package mcodeui

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/kanban"
	"mcode/internal/locale"
)

// kanbanDragPayload 是看板卡片拖拽传递的载荷数据。
type kanbanDragPayload struct {
	Task KanbanTask
}

// kanbanColumnDef 是看板列的定义：状态键、列名键与列头圆形状态图标的颜色。
type kanbanColumnDef struct {
	key      string
	labelKey string
	color    func(*ui.Context) style.Color
}

func (d kanbanColumnDef) title() string {
	return locale.T(d.labelKey)
}

// 列定义：五列依次为待办、进行中、待你处理、待审阅、已完成。
var kanbanColumnDefs = []kanbanColumnDef{
	{key: "todo", labelKey: "swmKanbanColTodo", color: func() style.Color { return kanbanStatusColor("todo") }},
	{key: "in_progress", labelKey: "swmKanbanColInProgress", color: func() style.Color { return kanbanStatusColor("in_progress") }},
	{key: "needs_you", labelKey: "swmKanbanColNeedsYou", color: func() style.Color { return kanbanStatusColor("needs_you") }},
	{key: "review", labelKey: "swmKanbanColReview", color: func() style.Color { return kanbanStatusColor("review") }},
	{key: "done", labelKey: "swmKanbanColDone", color: func() style.Color { return kanbanStatusColor("done") }},
}

// kanbanListGroup 是列表视图里按状态聚合的一组任务。
type kanbanListGroup struct {
	status string
	label  string
	tasks  []KanbanTask
}

type kanbanListGroupsCacheEntry struct {
	valid  bool
	locale string
	fp     fpHash
	count  int
	groups []kanbanListGroup
}

var (
	kanbanListGroupsCacheMu        sync.Mutex
	kanbanListGroupsCache          kanbanListGroupsCacheEntry
	kanbanListGroupsCacheSortCount int64
)

func clearKanbanListGroupsCache() {
	kanbanListGroupsCacheMu.Lock()
	kanbanListGroupsCache = kanbanListGroupsCacheEntry{}
	kanbanListGroupsCacheSortCount = 0
	kanbanListGroupsCacheMu.Unlock()
}

func kanbanTasksFingerprint(tasks []KanbanTask) fpHash {
	h := newFPHash()
	h.int(len(tasks))
	for _, t := range tasks {
		h.str(t.ID)
		h.str(t.ProjectID)
		h.str(t.Title)
		h.str(t.Status)
		h.str(t.Priority)
		h.str(t.Column)
		h.time(t.UpdatedAt)
		h.int(t.Revision)
		h.int(t.AttemptCount)
		h.bool(t.Blocked)
		h.bool(t.CanStart)
		h.bool(t.CanMove)
		h.bool(t.CanReview)
		h.bool(t.CanApprove)
		h.str(t.ResultSummary)
		h.str(t.WaitKind)
		h.str(t.WakeAt)
		h.str(t.LastFailureReason)
		h.str(t.LastActivity)
		h.int(len(t.DependsOn))
		for _, dep := range t.DependsOn {
			h.str(dep)
		}
		h.int(len(t.AttentionFlags))
		for _, flag := range t.AttentionFlags {
			h.str(flag)
		}
	}
	return h
}

// kanbanListGroups 按固定状态顺序分组任务，未知状态追加在末尾；
// 组内按更新时间倒序，更新时间相同则按标题排序。按任务列表指纹缓存排序结果。
func kanbanListGroups(tasks []KanbanTask) []kanbanListGroup {
	loc := i18n.Locale()
	fp := kanbanTasksFingerprint(tasks)
	kanbanListGroupsCacheMu.Lock()
	if kanbanListGroupsCache.valid && kanbanListGroupsCache.locale == loc && kanbanListGroupsCache.fp == fp && kanbanListGroupsCache.count == len(tasks) {
		cached := kanbanListGroupsCache.groups
		kanbanListGroupsCacheMu.Unlock()
		return cached
	}
	kanbanListGroupsCacheMu.Unlock()

	order := []string{"todo", "in_progress", "needs_you", "review", "done"}
	groups := make([]kanbanListGroup, 0, len(order))
	index := make(map[string]int, len(order))
	for _, status := range order {
		index[status] = len(groups)
		groups = append(groups, kanbanListGroup{status: status, label: kanbanStatusLabel(status)})
	}

	for _, task := range tasks {
		status := kanbanDisplayColumn(task)
		if status == "" {
			status = "unknown"
		}
		idx, ok := index[status]
		if !ok {
			idx = len(groups)
			index[status] = idx
			groups = append(groups, kanbanListGroup{status: status, label: kanbanStatusLabel(status)})
		}
		groups[idx].tasks = append(groups[idx].tasks, task)
	}

	out := make([]kanbanListGroup, 0, len(groups))
	for _, group := range groups {
		if len(group.tasks) == 0 {
			continue
		}
		sort.SliceStable(group.tasks, func(i, j int) bool {
			if !group.tasks[i].UpdatedAt.Equal(group.tasks[j].UpdatedAt) {
				return group.tasks[i].UpdatedAt.After(group.tasks[j].UpdatedAt)
			}
			return group.tasks[i].Title < group.tasks[j].Title
		})
		out = append(out, group)
	}

	kanbanListGroupsCacheMu.Lock()
	kanbanListGroupsCache = kanbanListGroupsCacheEntry{valid: true, locale: loc, fp: fp, count: len(tasks), groups: out}
	kanbanListGroupsCacheSortCount++
	kanbanListGroupsCacheMu.Unlock()
	return out
}

// renderKanbanListView 渲染按状态分组的任务列表视图。
func renderKanbanListView(s *chatState, tasks []KanbanTask) {
	ui.ScrollView().Key("kanban-list-scroll").
		TrackScroll(&getKanbanState(s).listScroll).
		Style(ui.Style{Grow: 1, Width: style.Fill}).
		Children(func() {
			ui.Column().Key("kanban-list-root").
				Style(ui.Style{Width: style.Fill, Gap: Space4}).
				Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, group := range kanbanListGroups(tasks) {
						group := group
						ui.Column().Key("kanban-list-group-" + group.status).
							Label("kanban-list-group-" + group.status).
							Style(ui.Style{Width: style.Fill, Gap: Space2}).
							Children(func() {
								ui.Textf("%s · %d", group.label, len(group.tasks)).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText()})

								for _, task := range group.tasks {
									task := task
									renderKanbanListRow(s, task)
								}
							})
					}
				})
		})
}

// renderKanbanListRow 渲染列表视图中的单条任务行，点击打开与看板卡片相同的详情。
func renderKanbanListRow(s *chatState, task KanbanTask) {
	ks := getKanbanState(s)
	kanbanMu.Lock()
	mixed := ks.scopeID == ""
	kanbanMu.Unlock()
	signal, tone := kanbanTaskSignal(task)

	var row ui.Element
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	row = ui.Row().Key("kanban-list-row-" + task.ID).
		Label("kanban-list-row-" + task.ID).
		Focusable().
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space3, Space3), Radius: RadiusMD, Align: style.Center, Gap: Space3}).
		Transition(motionListItem()).
		OnClick(func() {
			if row.ClickModifiers()&ui.Shift != 0 {
				kanbanKeyboardSelect(s, task.ID, "range")
				return
			}
			s.openTaskDetail(task)
		})
	selected := kanbanKeyboardSelected(s, task.ID)
	if selected {
		row.BorderWidth(kanbanDropBorder).BorderColor(ThemeAccent())
	}
	kanbanKeyboardItem(s, row, task)
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if selected {
			ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(kanbanBadgeIconSize), Height: style.Px(kanbanBadgeIconSize), TextColor: ThemeAccent()})
		}
		renderKanbanPriority(task)
		ui.Text(task.Title).
			Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 1})

		if isStewardTaskOrigin(task.Origin) {
			renderStewardOriginBadge("kanban-list-origin-" + task.ID)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if signal != "" {
			ui.Text(signal).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: kanbanSignalColor(tone), MaxLines: 1})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if mixed {
			if name := projectNameFor(s, task.ProjectID); name != "" {
				ui.Text(name).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
			}
		}
	})
}

// kanbanTaskSignal 只返回一条与所在列不重复的信号。
func kanbanTaskSignal(task KanbanTask) (string, string) {
	if task.Status == "cancelled" {
		return locale.T("swmKanbanStatusCancelled"), "neutral"
	}
	if task.Status == "failed" {
		return locale.T("swmKanbanStatusFailed"), "danger"
	}
	if task.Status == "rejected" {
		return locale.T("swmKanbanStatusRejected"), "danger"
	}
	if task.Blocked {
		if len(task.DependsOn) > 0 {
			return locale.T("swmKanbanSignalDeps", "count", len(task.DependsOn)), "warning"
		}
		return locale.T("swmKanbanSignalBlocked"), "warning"
	}
	for _, flag := range task.AttentionFlags {
		switch flag {
		case kanban.AttentionFlagFailed:
			return locale.T("swmKanbanStatusFailed"), "danger"
		case kanban.AttentionFlagStuck:
			return locale.T("swmKanbanSignalStuck"), "warning"
		case kanban.AttentionFlagAwaitingApproval:
			return locale.T("swmKanbanSignalNeedsApproval"), "warning"
		case kanban.AttentionFlagAwaitingInput:
			return locale.T("swmKanbanSignalNeedsInput"), "warning"
		case kanban.AttentionFlagNeedsReview:
			if kanbanDisplayColumn(task) != "review" {
				return locale.T("swmKanbanSignalNeedsReview"), "warning"
			}
		}
	}
	if task.Status == "needs_approval" {
		return locale.T("swmKanbanSignalNeedsApproval"), "warning"
	}
	if task.Status == "waiting" {
		text := strings.TrimSpace(task.ResultSummary)
		if text == "" {
			switch task.WaitKind {
			case "human":
				text = locale.T("swmKanbanColNeedsYou")
			case "machine":
				text = locale.T("swmKanbanSignalWaitMachine")
			case "children":
				text = locale.T("swmKanbanSignalWaitChildren")
			default:
				text = locale.T("swmKanbanStatusWaiting")
			}
		}
		if at := stewardWakeLocalTime(task.WakeAt); at != "" {
			text += " · " + at
		}
		return text, "neutral"
	}
	if task.Status == "done" && strings.TrimSpace(task.ResultSummary) != "" {
		return strings.TrimSpace(task.ResultSummary), "neutral"
	}
	return "", "neutral"
}

func kanbanSignalColor(tone string) style.Color {
	switch tone {
	case "danger":
		return ThemeDanger()
	case "warning":
		return ThemeWarning()
	default:
		return ThemeSecondaryText()
	}
}

func renderKanbanPriority(task KanbanTask) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if label, icon, color, ok := kanbanPriorityStyle(task.Priority); ok {
		switch strings.ToLower(strings.TrimSpace(task.Priority)) {
		case "urgent", "high", "medium", "low":
			prioLabel := locale.T("swmKanbanPriorityLabel", "label", label)
			ui.Icon(icon).Label(prioLabel).Tooltip(prioLabel).
				Style(ui.Style{Width: style.Px(cardGlyphSize), Height: style.Px(cardGlyphSize), TextColor: color})
		}
	}
}

func kanbanQuickAddAction(s *chatState) {
	ks := getKanbanState(s)
	kanbanMu.Lock()
	projectID := ks.scopeID
	kanbanMu.Unlock()
	if projectID == "" {
		openKanbanNewTaskSheet(s)
		kanbanMu.Lock()
		ks.newTaskProjectID = ""
		ks.newTaskVersion++
		kanbanMu.Unlock()
		return
	}
	kanbanMu.Lock()
	ks.quickAddOpen = true
	kanbanMu.Unlock()
	s.invalidate()
}

// renderTodoQuickAdd 渲染待办列底部的「+ 添加任务」：点击展开单行输入，回车提交、Esc 取消。
func renderTodoQuickAdd(s *chatState, ks *kanbanState) {
	kanbanMu.Lock()
	open, busy := ks.quickAddOpen, ks.quickAddBusy
	kanbanMu.Unlock()

	if !open {
		// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
		Button(ButtonOpts{
			Icon:    IconPlus(),
			Text:    locale.T("swmKanbanAddTask"),
			Label:   "kanban-quick-add-toggle",
			Variant: ButtonSecondary,
			OnClick: func() { kanbanQuickAddAction(s) },
		})
		return
	}

	ui.Row().Key("kanban-quick-add-row").
		Label("kanban-quick-add-row").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space2, Space3), Radius: RadiusMD, Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeAccent().Alpha(0.60), Align: style.Center, Gap: Space2}).
		Children(func() {
			ui.Icon(IconPlus()).Style(ui.Style{Width: style.Px(inlineIconSize), Height: style.Px(inlineIconSize), TextColor: ThemeAccent()})

			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ks.quickAddText in a *ui.Signal and pass it
			// TODO(mygo 1.0): a BorderWidth of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own BorderWidth stays
			in := ui.TextInput(&ks.quickAddText).Key("kanban-quick-add-input").
				Placeholder(locale.T("swmKanbanAddTaskPlaceholder")).
				Label("kanban-quick-add-input").
				Style(ui.Style{FontSize: uiFont(TypeFootnote), Background: style.Transparent, Padding: style.Pad(

					0), Grow: 1}).
				AutoFocus()

			in.OnTextKey(func(k ui.TextKey) bool {
				switch k.Key {
				case ui.KeyEnter:
					s.submitQuickAdd()
					return true
				}
				return false
			})

			if busy {
				LoadingIndicator(nil, "", IconSM)
			}

			// Esc 登记为输入框自己的快捷键：根窗口的 Esc（关闭工作区）会先于 OnTextKey 收到按键。
			// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
			if in.Shortcut(0, ui.KeyEscape) {
				kanbanMu.Lock()
				ks.quickAddOpen = false
				ks.quickAddText = ""
				kanbanMu.Unlock()
				s.invalidate()
			}
		})
}

// kanbanTaskCardState 汇总看板列与任务卡片共用的渲染状态。
type kanbanTaskCardState struct {
	moveMenuTaskID, reviewTaskID, reviewFeedback string
	goals                                        []KanbanGoal
	rescueMenuTaskID, deleteTaskID               string
	interruptTaskID, interruptTarget             string
}

// projectNameFor 返回项目显示名，找不到时返回空字符串。
func projectNameFor(s *chatState, projectID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, project := range s.projects {
		if project.ID == projectID {
			return project.Name
		}
	}
	return ""
}

// kanbanToneBadge 渲染看板与总管任务共用的状态徽标。
func kanbanToneBadge(key, label string, color style.Color) {
	tone := ToneNeutral
	switch color {
	case ThemeAccent():
		tone = ToneAccent
	case ThemeSuccess():
		tone = ToneSuccess
	case ThemeWarning(), ThemeCaution():
		tone = ToneWarning
	case ThemeDanger():
		tone = ToneDanger
	}
	Badge(key, label, tone).Label(key)
}

// renderTaskCard 渲染标题、一条信号和按需显示的操作。
func renderTaskCard(s *chatState, ks *kanbanState, task KanbanTask, st kanbanTaskCardState) {
	primaryText := ThemePrimaryText()
	secondaryText := ThemeSecondaryText()
	busy := kanbanTaskBusy(ks, task.ID)
	actions := kanbanActions(task, busy)

	cardLabel := task.Title
	if strings.TrimSpace(cardLabel) == "" {
		cardLabel = locale.T("swmKanbanTaskFallback")
	}

	var card ui.Element
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	card = ui.Column().Key("kanban-task-card-" + task.ID).
		Label(cardLabel).
		Focusable().
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space4, Space4), Radius: RadiusMD, Background: ThemeSurfaceCard(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Gap: Space2}).Transition(motionListItem()).
		OnClick(func() {
			if card.ClickModifiers()&ui.Shift != 0 {
				kanbanKeyboardSelect(s, task.ID, "range")
				return
			}
			s.openTaskDetail(task)
		})
	kanbanMu.Lock()
	returnFocus := ks.detailFocusReturnID == task.ID
	opened := ks.detailTaskID == task.ID
	if returnFocus {
		ks.detailFocusReturnID = ""
	}
	kanbanMu.Unlock()
	selected := kanbanKeyboardSelected(s, task.ID)
	if returnFocus {
		card.Focus()
	}
	kanbanKeyboardItem(s, card, task)
	// 悬停时提亮底色与描边，让指针下的卡片更清晰
	if card.Hovered() {
		card.Background(ThemeHover()).BorderColor(ThemeAccent())
	}
	if opened || selected {
		card.Background(ThemeSelected())
	}
	if selected {
		card.BorderColor(ThemeAccent())
	}

	// 右键菜单：与卡片内的按钮复用同一批调用
	card.ContextMenu(func(m *ui.Menu) {
		if m.Item(locale.T("swmViewDetails")).Chosen() {
			s.openTaskDetail(task)
		}
		if actions.primary == locale.T("swmKanbanActionStart") {
			m.Separator()
			startLabel := locale.T("swmKanbanActionStart")
			if kanbanDisplayColumn(task) == "in_progress" {
				startLabel = locale.T("swmKanbanActionResume")
			}
			if m.Item(startLabel).Chosen() {
				if kanbanTaskBusy(ks, task.ID) {
					return
				}
				if task.Blocked {
					s.setToast(locale.T("swmKanbanCannotStart", "reason", kanbanTaskBlockReason(task)))
					return
				}
				s.startTask(task.ID, task.Revision)
			}
		}
		if len(actions.menu) > 0 {
			m.Separator()
			for _, opt := range actions.menu {
				optVal := opt
				if m.Item(locale.T("swmKanbanMoveToSpace", "target", optVal.label)).Chosen() {
					s.performKanbanTarget(task, optVal.status)
				}
			}
		}
	})

	// 若任务允许移动，挂载原生拖拽源
	if len(actions.targets) > 0 {
		card.Drag(kanbanDragPayload{Task: task})
		if card.Dragging() {
			card.Opacity(KanbanDragSourceOpacity)
		}
	}

	kanbanMu.Lock()
	mixed := ks.scopeID == ""
	kanbanMu.Unlock()
	signal, tone := kanbanTaskSignal(task)
	project := ""
	if mixed {
		project = projectNameFor(s, task.ProjectID)
	}
	menuOpen := st.moveMenuTaskID == task.ID || st.rescueMenuTaskID == task.ID
	var more ui.Element
	card.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if opened {
			ui.Box().Key("kanban-task-open-" + task.ID).Label("kanban-task-open-" + task.ID).
				Style(ui.Style{Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Top: style.Px(0), Bottom: style.Px(0)})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if card.Focused() {
			ui.Box().Key("kanban-task-focus-" + task.ID).Label("kanban-task-focus-" + task.ID).
				Style(ui.Style{Position: style.Absolute, Left: style.Px(0), Right: style.Px(0), Top: style.Px(0), Bottom: style.Px(0), Radius: RadiusMD, BorderWidth: KanbanFocusRingWidth, BorderColor: ThemeAccent()})
		}
		ui.Row().Key("kanban-task-title-row-" + task.ID).Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if selected {
				icon, color := IconSquare(), secondaryText
				if selected {
					icon, color = IconCircleCheck(), ThemeAccent()
				}
				ui.Icon(icon).Label("kanban-task-selection-" + task.ID).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: color})
			}
			renderKanbanPriority(task)
			ui.Text(task.Title).Label(task.Title).Tooltip(task.Title).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, MaxLines: 2, TextColor: primaryText, Grow: 1, MinWidth: style.Px(
				0)})
			if isStewardTaskOrigin(task.Origin) {
				renderStewardOriginBadge("kanban-task-origin-" + task.ID)
			}
			ui.Row().Key("kanban-task-actions-" + task.ID).Style(ui.Style{MinWidth: style.Px(KanbanCardActionSlotWidth), Height: style.Px(ControlXS), NoShrink: true, Align: style.Center}).Children(func() {
				if card.Hovered() || card.FocusWithin() || menuOpen || busy {
					if actions.primary == locale.T("swmKanbanActionStart") {
						label := locale.T("swmKanbanActionStart")
						if kanbanDisplayColumn(task) == "in_progress" {
							label = locale.T("swmKanbanActionResume")
						}
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						btn := Button(ButtonOpts{
							Text: label, Label: "kanban-task-" + task.ID + "-start", Size: ControlXS, Variant: ButtonPrimary, Loading: busy, Disabled: busy,
							OnClick: func() {
								if kanbanTaskBusy(ks, task.ID) {
									return
								}
								if task.Blocked {
									s.setToast(locale.T("swmKanbanCannotStart", "reason", kanbanTaskBlockReason(task)))
									return
								}
								s.startTask(task.ID, task.Revision)
							},
						})
						if task.Blocked {
							btn.Tooltip(locale.T("swmKanbanCannotStart", "reason", kanbanTaskBlockReason(task)))
						}
					} else if actions.primary != "" {
						label := actions.primary
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text: label, Label: label + " " + task.Title, Size: ControlXS, Variant: ButtonPrimary,
							OnClick: func() {
								if !kanbanTaskBusy(ks, task.ID) {
									s.openTaskDetail(task)
								}
							},
						})
					}
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					more = Button(ButtonOpts{
						Icon: IconMoreHorizontal(), Label: "kanban-task-" + task.ID + "-more", Size: ControlXS, Variant: ButtonSecondary,
						OnClick: func() {
							kanbanMu.Lock()
							if ks.rescueMenuTaskID == task.ID {
								ks.rescueMenuTaskID = ""
							} else {
								ks.rescueMenuTaskID = task.ID
								ks.moveMenuTaskID = ""
							}
							ks.deleteTaskID = ""
							ks.interruptTaskID = ""
							ks.interruptTarget = ""
							kanbanMu.Unlock()
							s.invalidate()
						},
					})
				}
			})
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if signal != "" || project != "" {
			if signal != "" && project != "" {
				signal += " · "
			}
			ui.Row().Key("kanban-task-signal-" + task.ID).Label("kanban-task-signal-" + task.ID).Children(func() {
				ui.Text(signal + project).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: kanbanSignalColor(tone), MaxLines: 1})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if menuOpen {
			// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
			appPopover(more, &menuOpen, func() {
				kanbanMu.Lock()
				ks.moveMenuTaskID = ""
				ks.rescueMenuTaskID = ""
				kanbanMu.Unlock()
				s.invalidate()
			}, func() {
				popoverCard(ui.Column().Key("kanban-task-more-menu-" + task.ID)).Style(ui.Style{Padding: style.Pad(Space2)}).Children(func() {
					// 移动选项菜单展开
					if st.moveMenuTaskID == task.ID {
						ui.Row().Key("kanban-task-move-options-" + task.ID).
							Style(ui.Style{Width: style.Fill, Wrap: true, Padding: style.Pad(

								Space1, Space2), Radius: RadiusSM, Background: ThemeHover(), Align: style.Center, Gap: Space1}).
							Children(func() {
								for _, opt := range actions.menu {
									optVal := opt
									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text:    optVal.label,
										Label:   optVal.key,
										Size:    ControlXS,
										Variant: ButtonSecondary,
										OnClick: func() {
											kanbanMu.Lock()
											ks.moveMenuTaskID = ""
											kanbanMu.Unlock()
											s.performKanbanTarget(task, optVal.status)
										},
									})
								}
							})
					}

					// 救援菜单展开：打开会话、提醒 Agent、中断并重置、删除
					if st.rescueMenuTaskID == task.ID && !kanbanTaskBusy(ks, task.ID) {
						rescuable := task.Status == "in_progress" || len(task.AttentionFlags) > 0
						ui.Row().Key("kanban-task-rescue-options-" + task.ID).
							Label("kanban-task-rescue-options-" + task.ID).
							Style(ui.Style{Width: style.Fill, Wrap: true, Padding: style.Pad(

								Space1, Space2), Radius: RadiusSM, Background: ThemeHover(), Align: style.Center, Gap: Space1}).
							Children(func() {
								if (task.Status == "done" || task.Column == "done") && actions.targets["todo"] != "" {
									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text: locale.T("swmKanbanReopen"), Label: "kanban-task-" + task.ID + "-reopen", Size: ControlXS, Variant: ButtonSecondary,
										OnClick: func() { s.performKanbanTarget(task, "todo") },
									})
								}
								if len(actions.menu) > 0 && task.Status != "done" && !(task.Status == "cancelled" && task.Column == "done") {
									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text: locale.T("swmKanbanMove"), Label: "kanban-task-" + task.ID + "-move", Size: ControlXS, Variant: ButtonSecondary,
										OnClick: func() {
											kanbanMu.Lock()
											ks.rescueMenuTaskID = ""
											ks.moveMenuTaskID = task.ID
											kanbanMu.Unlock()
											s.invalidate()
										},
									})
								}

								if task.ThreadID != "" {
									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text:    locale.T("swmOpenThread"),
										Label:   "kanban-task-rescue-open-" + task.ID,
										Size:    ControlXS,
										Variant: ButtonSecondary,
										OnClick: func() {
											kanbanMu.Lock()
											ks.rescueMenuTaskID = ""
											kanbanMu.Unlock()
											s.closeWorkspace()
											s.loadThreads(task.ProjectID, false)
											s.revealThread(task.ThreadID)
										},
									})
								}

								if rescuable {
									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text:    locale.T("swmKanbanNudgeAgent"),
										Label:   "kanban-task-rescue-nudge-" + task.ID,
										Size:    ControlXS,
										Variant: ButtonSecondary,
										OnClick: func() {
											s.nudgeTaskAgent(task)
										},
									})

									// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
									Button(ButtonOpts{
										Text:    locale.T("swmKanbanInterruptReset"),
										Label:   "kanban-task-rescue-interrupt-" + task.ID,
										Size:    ControlXS,
										Variant: ButtonSecondary,
										OnClick: func() {
											kanbanMu.Lock()
											ks.rescueMenuTaskID = ""
											ks.moveMenuTaskID = ""
											ks.deleteTaskID = ""
											ks.interruptTaskID = task.ID
											ks.interruptTarget = "todo"
											kanbanMu.Unlock()
											s.invalidate()
										},
									})

									if kanban.CanTransition(kanban.TaskStatus(task.Status), kanban.TaskStatusDone) && task.Status != "done" {
										// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
										Button(ButtonOpts{
											Text:    locale.T("swmKanbanInterruptComplete"),
											Label:   "kanban-task-rescue-complete-" + task.ID,
											Size:    ControlXS,
											Variant: ButtonSecondary,
											OnClick: func() {
												kanbanMu.Lock()
												ks.rescueMenuTaskID = ""
												ks.moveMenuTaskID = ""
												ks.deleteTaskID = ""
												ks.interruptTaskID = task.ID
												ks.interruptTarget = "done"
												kanbanMu.Unlock()
												s.invalidate()
											},
										})
									}
								}

								// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
								Button(ButtonOpts{
									Text:    locale.T("commonDelete"),
									Label:   "kanban-task-rescue-delete-" + task.ID,
									Size:    ControlXS,
									Variant: ButtonDanger,
									OnClick: func() {
										kanbanMu.Lock()
										ks.rescueMenuTaskID = ""
										ks.moveMenuTaskID = ""
										ks.interruptTaskID = ""
										ks.interruptTarget = ""
										ks.deleteTaskID = task.ID
										kanbanMu.Unlock()
										s.invalidate()
									},
								})
							})
					}
				})
			})
		}

		// 中断任务二次确认（重置为待办或标记完成）
		interruptTarget := st.interruptTarget
		if interruptTarget == "" {
			interruptTarget = "todo"
		}
		interruptTitle := locale.T("swmKanbanInterruptResetTitle")
		interruptBody := locale.T("swmKanbanInterruptResetBody")
		interruptConfirmLabel := locale.T("swmKanbanInterruptResetConfirm")
		if interruptTarget == "done" {
			interruptTitle = locale.T("swmKanbanInterruptDoneTitle")
			interruptBody = locale.T("swmKanbanInterruptDoneBody")
			interruptConfirmLabel = locale.T("swmKanbanInterruptDoneConfirm")
		}
		RenderConfirmDialog(ConfirmDialog{
			Key:          "kanban-task-interrupt-" + task.ID,
			Open:         st.interruptTaskID == task.ID,
			Tone:         ConfirmDanger,
			Title:        interruptTitle,
			Body:         interruptBody,
			ConfirmLabel: interruptConfirmLabel,
			ConfirmA11y:  "kanban-task-interrupt-confirm-yes-" + task.ID,
			CancelLabel:  locale.T("commonCancel"),
			CancelA11y:   "kanban-task-interrupt-cancel-" + task.ID,
			OnConfirm: func() {
				kanbanMu.Lock()
				ks.interruptTaskID = ""
				ks.interruptTarget = ""
				kanbanMu.Unlock()
				s.interruptTask(task, interruptTarget)
			},
			OnCancel: func() {
				kanbanMu.Lock()
				ks.interruptTaskID = ""
				ks.interruptTarget = ""
				kanbanMu.Unlock()
				s.invalidate()
			},
		})

		// 删除二次确认：确认后调用客户端删除任务，成功时刷新看板。
		RenderConfirmDialog(ConfirmDialog{
			Key:          "kanban-task-delete-" + task.ID,
			Open:         st.deleteTaskID == task.ID,
			Tone:         ConfirmDanger,
			Title:        locale.T("swmKanbanDeleteTaskTitle"),
			Body:         locale.T("swmActionIrreversible"),
			ConfirmLabel: locale.T("commonDelete"),
			ConfirmA11y:  "kanban-task-delete-confirm-yes-" + task.ID,
			CancelLabel:  locale.T("commonCancel"),
			CancelA11y:   "kanban-task-delete-cancel-" + task.ID,
			OnConfirm: func() {
				s.deleteKanbanTask(task)
			},
			OnCancel: func() {
				kanbanMu.Lock()
				ks.deleteTaskID = ""
				kanbanMu.Unlock()
				s.invalidate()
			},
		})

		// 验收驳回反馈输入框
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.reviewTaskID == task.ID {
			ui.Row().Key("kanban-task-reject-form-" + task.ID).
				Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
				Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep st.reviewFeedback in a *ui.Signal and pass it
					ui.TextInput(&st.reviewFeedback).Key("kanban-task-reject-feedback-" + task.ID).
						Placeholder(locale.T("swmKanbanRejectPlaceholder")).
						Label("kanban-task-reject-feedback").
						Style(ui.Style{Grow: 1})

					rejectLabel := locale.T("swmKanbanConfirmReject")
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    rejectLabel,
						Label:   rejectLabel,
						Variant: ButtonDanger,
						OnClick: func() {
							s.reviewTask(task.ID, "reject", st.reviewFeedback, task.Revision)
						},
					})
				})
		}
	})
}

// kanbanColumnIcon 按列 id 映射列头状态图标；图标颜色仍由 kanbanColumnDefs 提供。
func kanbanColumnIcon(colKey string) *ui.SVG {
	switch colKey {
	case "in_progress":
		return IconLoader()
	case "needs_you":
		return IconHandRaised()
	case "review":
		return IconEye()
	case "done":
		return IconCircleCheck()
	default:
		return IconListTodo()
	}
}

// kanbanColumnCountBadge 渲染列头计数徽标；搜索时显示「过滤后/总数」。
func kanbanColumnCountBadge(key string, filtered, total int, searching bool) {
	text := fmt.Sprintf("%d", filtered)
	if searching {
		text = fmt.Sprintf("%d/%d", filtered, total)
	}
	Badge(key+"-badge", text, ToneNeutral).Label(key + "-" + text)
}

// kanbanBoardColumnWidth 计算看板单列宽度：至少 270，窗口够宽时五列均分内容区。
// 窄窗口下回落到 270，由外层横向滚动容纳，不再压窄列。
func kanbanBoardColumnWidth(s *chatState) float32 {
	c := ui.Current()
	winWidth, _ := c.Size()
	avail := winWidth - 2*16 // 内容区左右各 16pt padding
	if s == nil || s.tasksWindowView == "" {
		avail -= float32(2 * kanbanModalInset)
	}
	return kanbanColumnWidthFor(avail-1, len(kanbanColumnDefs), 0)
}

func kanbanColumnWidthFor(boardWidth float32, expandedCount, collapsedCount int) float32 {
	if expandedCount <= 0 {
		return KanbanColumnMinWidth
	}
	columns := expandedCount + max(collapsedCount, 0)
	available := boardWidth - float32(max(collapsedCount, 0))*KanbanDoneRailWidth - float32(columns-1)*kanbanColumnSpacing
	return max(KanbanColumnMinWidth, available/float32(expandedCount))
}

// kanbanStatusBadge 返回任务状态徽标的文案，未知状态返回空串。
func kanbanStatusBadge(task KanbanTask) string {
	return taskBadgeLabel(task)
}

// renderKanbanColumn 渲染看板单列容器：列头（13pt 状态图标、列名、数量、待办列的「+」）、
// 可纵向滚动的卡片区与待办列的快速添加。tasks 是搜索过滤后的任务，
// allTasks 是未过滤的看板任务，搜索时用于显示「过滤后/总数」。
func renderKanbanColumn(

	s *chatState,
	ks *kanbanState,
	colDef kanbanColumnDef,
	tasks []KanbanTask,
	allTasks []KanbanTask,
	searching bool,
	colWidth float32,
	st kanbanTaskCardState,
) {
	colKey := colDef.key
	primaryText := ThemePrimaryText()
	secondaryText := ThemeSecondaryText()

	// 过滤归属于该列的任务（Column 优先，回退 Status）
	var colTasks []KanbanTask
	for _, t := range tasks {
		if kanbanDisplayColumn(t) == colKey {
			colTasks = append(colTasks, t)
		}
	}
	// 搜索时列头计数要拿未过滤的任务数当分母
	totalCount := len(colTasks)
	if searching {
		totalCount = 0
		for _, t := range allTasks {
			if kanbanDisplayColumn(t) == colKey {
				totalCount++
			}
		}
	}

	kanbanMu.Lock()
	doneExpanded := ks.doneExpanded
	kanbanMu.Unlock()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if colKey == "done" && !doneExpanded {
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		rail := ui.Column().Key("kanban-col-done-rail").
			Label("kanban-column-" + colKey).
			Transition(motionCollapse()).
			Focusable().Style(ui.Style{Width: style.Px(KanbanDoneRailWidth), MinWidth: style.Px(KanbanDoneRailWidth), Height: style.Fill, MinHeight: style.Px(
			KanbanEmptyDropMinHeight), Padding: style.Pad(

			Space2), Gap: Space2, Align: style.Center}).
			OnClick(func() {
				kanbanMu.Lock()
				ks.doneExpanded = true
				kanbanMu.Unlock()
				s.invalidate()
			})
		// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
		if rail.Focused() && rail.Shortcut(0, ui.KeyEnter) {
			kanbanMu.Lock()
			ks.doneExpanded = true
			kanbanMu.Unlock()
			s.invalidate()
		}
		// TODO(mygo 1.0): ui.Drop is not in 1.0: see docs/ui/migration.md
		if payload, ok := ui.Drop[kanbanDragPayload](rail); ok {
			s.performKanbanTarget(payload.Task, colKey)
		}
		// TODO(mygo 1.0): ui.DragOver is not in 1.0: see docs/ui/migration.md
		if payload, over := ui.DragOver[kanbanDragPayload](rail); over && kanbanActions(payload.Task, kanbanTaskBusy(ks, payload.Task.ID)).targets[colKey] != "" {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			rail.BorderWidth(KanbanFocusRingWidth).BorderColor(ThemeAccent()).Background(ThemeSelected())
		} else if rail.Focused() {
			// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			rail.BorderWidth(KanbanFocusRingWidth).BorderColor(ThemeAccent())
		}
		rail.Children(func() {
			colTitle := colDef.title()
			ui.Icon(IconCircleCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: secondaryText})
			// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
			ui.Column().Key("kanban-done-rail-title").Label(colTitle).Style(ui.Style{Align: style.Center}).Children(func() {
				for _, char := range colTitle {
					ui.Text(string(char)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: secondaryText})
				}
			})
			kanbanColumnCountBadge("kanban-col-count-"+colKey, len(colTasks), totalCount, searching)
		})
		return
	}

	columnKey := "kanban-col-" + colKey
	if colKey == "done" {
		columnKey += "-expanded"
	}
	colBox := ui.Column().Key(columnKey).
		Label("kanban-column-" + colKey).
		Style(ui.Style{Width: style.Px(colWidth), MinWidth: style.Px(
			kanbanColumnMinWidth), Height: style.Fill, MinHeight: style.Px(

			KanbanEmptyDropMinHeight), Padding: style.Pad(

			Space3), Gap: Space3})
	if colKey == "done" {
		colBox.Transition(motionCollapse())
	}

	// 原生拖拽投放响应 (Drop)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if payload, ok := ui.Drop[kanbanDragPayload](colBox); ok {
		s.performKanbanTarget(payload.Task, colKey)
	}

	// 拖拽悬停高亮：目标列边框变 accent 2pt；needs_you 列不接受投放，不高亮
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if payload, over := ui.DragOver[kanbanDragPayload](colBox); over && kanbanActions(payload.Task, kanbanTaskBusy(ks, payload.Task.ID)).targets[colKey] != "" {
		// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		colBox.BorderWidth(kanbanDropBorder).BorderColor(ThemeAccent())
	}

	colBox.Children(func() {
		colTitle := colDef.title()
		// 列头：状态图标、列名、数量徽标，待办列另加「+」
		ui.Row().Key("kanban-col-header-" + colKey).
			Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3}).
			Children(func() {
				ui.Icon(kanbanColumnIcon(colKey)).
					Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: colDef.color(), NoShrink: true})
				ui.Text(colTitle).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: primaryText, Grow: 1})

				kanbanColumnCountBadge("kanban-col-count-"+colKey, len(colTasks), totalCount, searching)
				if colKey == "done" {
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{
						Icon: IconChevronRight(), Label: locale.T("swmKanbanCollapseDone"), Variant: ButtonGhost, Size: ControlMD,
						OnClick: func() {
							kanbanMu.Lock()
							ks.doneExpanded = false
							kanbanMu.Unlock()
							s.invalidate()
						},
					})
				}

				if colKey == "todo" {
					// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
					IconButton(IconButtonProps{
						Icon:  IconPlus(),
						Label: locale.T("swmKanbanAddTask"),
						OnClick: func() {
							openKanbanNewTaskSheet(s)
						},
						Variant: ButtonGhost,
						Size:    ControlMD,
					})
				}
			})

		// 列内卡片滚动区域
		if ks.columnScroll == nil {
			// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
			ks.columnScroll = make(map[string]*ui.ScrollState)
		}
		if ks.columnScroll[colKey] == nil {
			ks.columnScroll[colKey] = &ui.ScrollState{}
		}
		ui.ScrollView().Key("kanban-col-scroll-" + colKey).
			TrackScroll(ks.columnScroll[colKey]).
			Style(ui.Style{Grow: 1, Width: style.Fill, MinWidth: style.Px(

				0)}).
			Children(func() {
				ui.Column().Key("kanban-col-cards-" + colKey).
					Style(ui.Style{Width: style.Fill, Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if len(colTasks) == 0 && colKey != "todo" {
							ui.Box().Key("kanban-col-empty-drop-" + colKey).
								Label(locale.T("swmKanbanColEmpty", "col", colTitle)).
								Style(ui.Style{Width: style.Fill, Height: style.Px(
									KanbanEmptyDropMinHeight), Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder(), BorderStyle: style.Dashed})
						}
						for _, task := range colTasks {
							taskVal := task
							renderTaskCard(s, ks, taskVal, st)
						}
						// 待办列底部的快速添加
						if colKey == "todo" {
							renderTodoQuickAdd(s, ks)
						}
					})
			})
	})
}
