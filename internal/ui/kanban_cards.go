package mcodeui

import (
	"fmt"
	"reflect"
	"slices"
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
	color    func() style.Color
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

type kanbanListGroupMeta struct {
	status string
	label  string
}

func kanbanTaskSlicesEqual(a, b []KanbanTask) bool {
	return slices.EqualFunc(a, b, func(x, y KanbanTask) bool {
		return reflect.DeepEqual(x, y)
	})
}

// renderKanbanListView 渲染按状态分组的任务列表视图。
func renderKanbanListView(s *chatState, tasks []KanbanTask) {
	renderKanbanListViewReactive(s, func() []KanbanTask { return tasks })
}

func renderKanbanListViewReactive(s *chatState, tasksFn func() []KanbanTask) {
	groupsMemo := ui.NewMemoFunc(func() []kanbanListGroup {
		return kanbanListGroups(tasksFn())
	}, nil)
	groupMetasMemo := ui.NewMemoFunc(func() []kanbanListGroupMeta {
		groups := groupsMemo.Get()
		metas := make([]kanbanListGroupMeta, len(groups))
		for i, g := range groups {
			metas[i] = kanbanListGroupMeta{status: g.status, label: g.label}
		}
		return metas
	}, slices.Equal)

	ui.ScrollView().Key("kanban-list-scroll").
		TrackScroll(getKanbanState(s).listScrollState()).
		Style(style.Grow(1), style.Width(style.Fill)).
		Children(func() {
			ui.Column().Key("kanban-list-root").
				Style(style.Width(style.Fill), style.Gap(Space4)).
				Children(func() {
					ui.For(groupMetasMemo, func(g kanbanListGroupMeta) string { return g.status }, func(meta kanbanListGroupMeta) {
						groupTasksMemo := ui.NewMemoFunc(func() []KanbanTask {
							for _, g := range groupsMemo.Get() {
								if g.status == meta.status {
									return g.tasks
								}
							}
							return nil
						}, kanbanTaskSlicesEqual)

						ui.Column().Key("kanban-list-group-"+meta.status).
							Label("kanban-list-group-"+meta.status).
							Style(style.Width(style.Fill), style.Gap(Space2)).
							Children(func() {
								ui.Text(func() string {
									return fmt.Sprintf("%s · %d", meta.label, len(groupTasksMemo.Get()))
								}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))

								ui.For(groupTasksMemo, func(t KanbanTask) string { return t.ID }, func(task KanbanTask) {
									renderKanbanListRow(s, task)
								})
							})
					})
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
	selectedMemo := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		return kanbanKeyboardSelected(s, task.ID)
	})

	shiftPressed := false
	row := ui.Row().Key("kanban-list-row-"+task.ID).
		Label("kanban-list-row-"+task.ID).
		Focusable().
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				shiftPressed = ev.Mods&ui.Shift != 0
			}
		}).
		Style(
			style.Width(style.Fill),
			style.Padding(Space3, Space3),
			style.Radius(RadiusMD),
			style.Align(style.Center),
			style.Gap(Space3),
			motionListItem(),
			style.When(selectedMemo.Get, style.Of(
				style.BorderWidth(kanbanDropBorder),
				style.BorderColor(style.Palette.Accent),
			)),
		).
		OnClick(func() {
			if shiftPressed {
				kanbanKeyboardSelect(s, task.ID, "range")
				return
			}
			s.openTaskDetail(task)
		})
	kanbanKeyboardItem(s, row, task)
	row.Children(func() {
		ui.Show(selectedMemo.Get, func() {
			ui.Icon(IconCheck()).Style(style.Width(kanbanBadgeIconSize), style.Height(kanbanBadgeIconSize), style.TextColor(style.Palette.Accent))
		})
		renderKanbanPriority(task)
		ui.Text(task.Title).
			Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.Grow(1), style.SingleLine(true))

		if isStewardTaskOrigin(task.Origin) {
			renderStewardOriginBadge("kanban-list-origin-" + task.ID)
		}
		if signal != "" {
			ui.Text(signal).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(kanbanSignalColor(tone)), style.SingleLine(true))
		}
		if mixed {
			if name := projectNameFor(s, task.ProjectID); name != "" {
				ui.Text(name).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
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
		return style.Palette.Danger
	case "warning":
		return style.Palette.Warning
	default:
		return style.Palette.TextMuted
	}
}

func renderKanbanPriority(task KanbanTask) {
	if label, icon, colorFn, ok := kanbanPriorityMeta(task.Priority); ok {
		switch strings.ToLower(strings.TrimSpace(task.Priority)) {
		case "urgent", "high", "medium", "low":
			prioLabel := locale.T("swmKanbanPriorityLabel", "label", label)
			ui.Icon(icon).Label(prioLabel).Tooltip(prioLabel).
				Style(style.Width(cardGlyphSize), style.Height(cardGlyphSize), style.TextColor(colorFn))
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
	s.invalidateKanban()
}

// renderTodoQuickAdd 渲染待办列底部的「+ 添加任务」：点击展开单行输入，回车提交、Esc 取消。
func renderTodoQuickAdd(s *chatState, ks *kanbanState) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	kanbanMu.Lock()
	initialText := ks.quickAddText
	kanbanMu.Unlock()
	quickAddSig := ui.NewSignal(initialText)
	ui.Watch(quickAddSig.Get, func(v, _ string) {
		kanbanMu.Lock()
		ks.quickAddText = v
		kanbanMu.Unlock()
	})
	type quickAddSync struct {
		open bool
		text string
	}
	ui.WatchFunc(func() quickAddSync {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		open, text := ks.quickAddOpen, ks.quickAddText
		kanbanMu.Unlock()
		return quickAddSync{open: open, text: text}
	}, func(v, _ quickAddSync) {
		if !v.open && quickAddSig.Peek() != v.text {
			quickAddSig.Set(v.text)
		} else if v.open && v.text == "" && quickAddSig.Peek() != "" {
			quickAddSig.Set("")
		}
	}, nil)

	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		open := ks.quickAddOpen
		kanbanMu.Unlock()
		return !open
	}, func() {
		Button(ButtonOpts{
			Icon:    IconPlus(),
			Text:    locale.T("swmKanbanAddTask"),
			Label:   "kanban-quick-add-toggle",
			Variant: ButtonSecondary,
			OnClick: func() { kanbanQuickAddAction(s) },
		})
	})

	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		open := ks.quickAddOpen
		kanbanMu.Unlock()
		return open
	}, func() {
		cancelQuickAdd := func() {
			kanbanMu.Lock()
			ks.quickAddOpen = false
			ks.quickAddText = ""
			kanbanMu.Unlock()
			quickAddSig.Set("")
			s.invalidateKanban()
		}
		ui.Row().Key("kanban-quick-add-row").
			Label("kanban-quick-add-row").
			Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusMD), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Accent.Alpha(0.60)), style.Align(style.Center), style.Gap(Space2)).
			Children(func() {
				ui.Icon(IconPlus()).Style(style.Width(inlineIconSize), style.Height(inlineIconSize), style.TextColor(style.Palette.Accent))

				in := ui.TextInput(quickAddSig).
					Placeholder(locale.T("swmKanbanAddTaskPlaceholder")).
					OnTextKey(func(k ui.TextKey) bool {
						switch k.Key {
						case ui.KeyEnter:
							kanbanMu.Lock()
							ks.quickAddText = k.Text()
							kanbanMu.Unlock()
							s.submitQuickAdd()
							return true
						case ui.KeyEscape:
							cancelQuickAdd()
							return true
						}
						return false
					})
				in.Key("kanban-quick-add-input").
					Label("kanban-quick-add-input").
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.Background(style.Transparent), style.Padding(0), style.Grow(1)).
					AutoFocus()

				// Esc 登记为当前展开行内的快捷键：优先于根工作区的 Esc。
				ui.Shortcut(0, ui.KeyEscape, cancelQuickAdd)

				ui.Show(func() bool {
					kanbanStateSignal(s).Get()
					kanbanMu.Lock()
					busy := ks.quickAddBusy
					kanbanMu.Unlock()
					return busy
				}, func() {
					LoadingIndicator(nil, "", IconSM)
				})
			})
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
	case style.Palette.Accent:
		tone = ToneAccent
	case style.Palette.Success:
		tone = ToneSuccess
	case style.Palette.Warning:
		tone = ToneWarning
	case style.Palette.Danger:
		tone = ToneDanger
	default:
		ui.Untrack(func() struct{} {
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
			return struct{}{}
		})
	}
	Badge(key, label, tone).Label(key)
}

// renderTaskCard 渲染标题、一条信号和按需显示的操作。
func renderTaskCard(s *chatState, ks *kanbanState, task KanbanTask, st kanbanTaskCardState) {
	busy := kanbanTaskBusy(ks, task.ID)
	actions := kanbanActions(task, busy)

	cardLabel := task.Title
	if strings.TrimSpace(cardLabel) == "" {
		cardLabel = locale.T("swmKanbanTaskFallback")
	}

	hoverSig := ui.NewSignal(false)
	draggingSig := ui.NewSignal(false)
	moreOpen := ui.NewSignal(st.moveMenuTaskID == task.ID || st.rescueMenuTaskID == task.ID)
	interruptOpen := ui.NewSignal(st.interruptTaskID == task.ID)
	deleteOpen := ui.NewSignal(st.deleteTaskID == task.ID)
	reviewSig := ui.NewSignal(st.reviewFeedback)
	ui.Watch(reviewSig.Get, func(v, _ string) {
		kanbanMu.Lock()
		ks.reviewFeedback = v
		kanbanMu.Unlock()
	})
	ui.Watch(moreOpen.Get, func(v, prev bool) {
		if !v && prev {
			kanbanMu.Lock()
			changed := false
			if ks.moveMenuTaskID == task.ID {
				ks.moveMenuTaskID = ""
				changed = true
			}
			if ks.rescueMenuTaskID == task.ID {
				ks.rescueMenuTaskID = ""
				changed = true
			}
			kanbanMu.Unlock()
			if changed {
				s.invalidateKanban()
			}
		}
	})
	type cardSync struct {
		menu, inter, del, rev bool
		rf                    string
	}
	ui.WatchFunc(func() cardSync {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		snap := cardSync{
			menu:  ks.moveMenuTaskID == task.ID || ks.rescueMenuTaskID == task.ID,
			inter: ks.interruptTaskID == task.ID,
			del:   ks.deleteTaskID == task.ID,
			rev:   ks.reviewTaskID == task.ID,
			rf:    ks.reviewFeedback,
		}
		kanbanMu.Unlock()
		return snap
	}, func(v, _ cardSync) {
		moreOpen.Set(v.menu)
		interruptOpen.Set(v.inter)
		deleteOpen.Set(v.del)
		if !v.rev && reviewSig.Peek() != v.rf {
			reviewSig.Set(v.rf)
		}
	}, nil)

	selectedMemo := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		return kanbanKeyboardSelected(s, task.ID)
	})
	openedMemo := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		opened := ks.detailTaskID == task.ID
		kanbanMu.Unlock()
		return opened
	})
	menuOpenMemo := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		menu := ks.moveMenuTaskID == task.ID || ks.rescueMenuTaskID == task.ID
		kanbanMu.Unlock()
		return menu
	})
	busyMemo := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		return kanbanTaskBusy(ks, task.ID)
	})

	shiftPressed := false
	card := ui.Column().Key("kanban-task-card-"+task.ID).
		Label(cardLabel).
		Focusable().
		OnHover(func(in bool) { hoverSig.Set(in) }).
		OnPointer(func(ev ui.PointerEvent) {
			if ev.Kind == ui.PointerPress {
				shiftPressed = ev.Mods&ui.Shift != 0
			}
		}).
		Style(
			style.Width(style.Fill),
			style.Padding(Space4, Space4),
			style.Radius(RadiusMD),
			style.Background(func() style.Color {
				if openedMemo.Get() || selectedMemo.Get() {
					return ThemeSelected()
				}
				return ThemeSurfaceCard()
			}),
			style.BorderWidth(Hairline),
			style.BorderColor(func() style.Color {
				if selectedMemo.Get() {
					return ThemeAccent()
				}
				return ThemeBorder()
			}),
			style.Gap(Space2),
			motionListItem(),
			style.When(func() bool { return !openedMemo.Get() && !selectedMemo.Get() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
			style.When(func() bool { return !selectedMemo.Get() }, style.Hover(style.BorderColor(style.Palette.Accent))),
			style.When(draggingSig.Get, style.Opacity(KanbanDragSourceOpacity)),
		).
		OnClick(func() {
			if shiftPressed {
				kanbanKeyboardSelect(s, task.ID, "range")
				return
			}
			s.openTaskDetail(task)
		})
	takeReturnFocus := func() bool {
		kanbanMu.Lock()
		defer kanbanMu.Unlock()
		if ks.detailFocusReturnID != task.ID {
			return false
		}
		ks.detailFocusReturnID = ""
		return true
	}
	if takeReturnFocus() {
		card.AutoFocus()
	}
	ui.Watch(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		want := ks.detailFocusReturnID == task.ID
		kanbanMu.Unlock()
		return want
	}, func(want, _ bool) {
		if want && takeReturnFocus() {
			card.Focus()
		}
	})
	kanbanKeyboardItem(s, card, task)

	// 右键菜单：与卡片内的按钮复用同一批调用
	card.ContextMenu(func(m *ui.Menu) {
		actions := kanbanActions(task, kanbanTaskBusy(ks, task.ID))
		m.Item(locale.T("swmViewDetails")).OnClick(func() {
			s.openTaskDetail(task)
		})
		if actions.primary == locale.T("swmKanbanActionStart") {
			m.Separator()
			startLabel := locale.T("swmKanbanActionStart")
			if kanbanDisplayColumn(task) == "in_progress" {
				startLabel = locale.T("swmKanbanActionResume")
			}
			m.Item(startLabel).OnClick(func() {
				if kanbanTaskBusy(ks, task.ID) {
					return
				}
				if task.Blocked {
					s.setToast(locale.T("swmKanbanCannotStart", "reason", kanbanTaskBlockReason(task)))
					return
				}
				s.startTask(task.ID, task.Revision)
			})
		}
		if len(actions.menu) > 0 {
			m.Separator()
			for _, opt := range actions.menu {
				optVal := opt
				m.Item(locale.T("swmKanbanMoveToSpace", "target", optVal.label)).OnClick(func() {
					s.performKanbanTarget(task, optVal.status)
				})
			}
		}
	})

	// 若任务允许移动，挂载原生拖拽源
	if len(actions.targets) > 0 {
		card.Drag(kanbanDragPayload{Task: task}).OnDragging(func(d bool) {
			draggingSig.Set(d)
		})
	}

	kanbanMu.Lock()
	mixed := ks.scopeID == ""
	kanbanMu.Unlock()
	signal, tone := kanbanTaskSignal(task)
	project := ""
	if mixed {
		project = projectNameFor(s, task.ProjectID)
	}
	card.Children(func() {
		ui.Show(openedMemo.Get, func() {
			ui.Box().Key("kanban-task-open-"+task.ID).Label("kanban-task-open-"+task.ID).
				Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0))
		})
		ui.Show(func() bool { return card.Focused() }, func() {
			ui.Box().Key("kanban-task-focus-"+task.ID).Label("kanban-task-focus-"+task.ID).
				Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Top(0), style.Bottom(0), style.Radius(RadiusMD), style.BorderWidth(KanbanFocusRingWidth), style.BorderColor(style.Palette.Accent))
		})
		ui.Row().Key("kanban-task-title-row-"+task.ID).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
			ui.Show(selectedMemo.Get, func() {
				ui.Icon(IconCircleCheck()).Label("kanban-task-selection-"+task.ID).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Accent))
			})
			renderKanbanPriority(task)
			ui.Text(task.Title).Label(task.Title).Tooltip(task.Title).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.MaxLines(2), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0))
			if isStewardTaskOrigin(task.Origin) {
				renderStewardOriginBadge("kanban-task-origin-" + task.ID)
			}
			ui.Row().Key("kanban-task-actions-"+task.ID).Style(style.MinWidth(KanbanCardActionSlotWidth), style.Height(ControlXS), style.NoShrink(true), style.Align(style.Center)).Children(func() {
				ui.Show(func() bool {
					return hoverSig.Get() || card.FocusWithin() || menuOpenMemo.Get() || busyMemo.Get()
				}, func() {
					if actions.primary == locale.T("swmKanbanActionStart") {
						label := locale.T("swmKanbanActionStart")
						if kanbanDisplayColumn(task) == "in_progress" {
							label = locale.T("swmKanbanActionResume")
						}
						btn := Button(ButtonOpts{
							Text:     label,
							Label:    "kanban-task-" + task.ID + "-start",
							Size:     ControlXS,
							Variant:  ButtonPrimary,
							Loading:  busyMemo.Get,
							Disabled: busyMemo.Get,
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
						Button(ButtonOpts{
							Text: label, Label: label + " " + task.Title, Size: ControlXS, Variant: ButtonPrimary,
							OnClick: func() {
								if !kanbanTaskBusy(ks, task.ID) {
									s.openTaskDetail(task)
								}
							},
						})
					}
					more := Button(ButtonOpts{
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
							s.invalidateKanban()
						},
					})
					appPopover(more, moreOpen, func() {
						kanbanMu.Lock()
						ks.moveMenuTaskID = ""
						ks.rescueMenuTaskID = ""
						kanbanMu.Unlock()
						s.invalidateKanban()
					}, func() {
						popoverCard(ui.Column().Key("kanban-task-more-menu-" + task.ID)).Style(style.Padding(Space2)).Children(func() {
							// 移动选项菜单展开
							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								kanbanMu.Lock()
								moveTaskID := ks.moveMenuTaskID
								kanbanMu.Unlock()
								return moveTaskID == task.ID
							}, func() {
								curActions := kanbanActions(task, kanbanTaskBusy(ks, task.ID))
								ui.Row().Key("kanban-task-move-options-"+task.ID).
									Style(style.Width(style.Fill), style.Wrap(true), style.Padding(Space1, Space2), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.08)), style.Align(style.Center), style.Gap(Space1)).
									Children(func() {
										for _, opt := range curActions.menu {
											optVal := opt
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
							})

							// 救援菜单展开：打开会话、提醒 Agent、中断并重置、删除
							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								kanbanMu.Lock()
								rescueTaskID := ks.rescueMenuTaskID
								kanbanMu.Unlock()
								return rescueTaskID == task.ID && !kanbanTaskBusy(ks, task.ID)
							}, func() {
								curActions := kanbanActions(task, false)
								rescuable := task.Status == "in_progress" || len(task.AttentionFlags) > 0
								ui.Row().Key("kanban-task-rescue-options-"+task.ID).
									Label("kanban-task-rescue-options-"+task.ID).
									Style(style.Width(style.Fill), style.Wrap(true), style.Padding(Space1, Space2), style.Radius(RadiusSM), style.Background(style.Palette.Text.Alpha(0.08)), style.Align(style.Center), style.Gap(Space1)).
									Children(func() {
										if (task.Status == "done" || task.Column == "done") && curActions.targets["todo"] != "" {
											Button(ButtonOpts{
												Text: locale.T("swmKanbanReopen"), Label: "kanban-task-" + task.ID + "-reopen", Size: ControlXS, Variant: ButtonSecondary,
												OnClick: func() { s.performKanbanTarget(task, "todo") },
											})
										}
										if len(curActions.menu) > 0 && task.Status != "done" && !(task.Status == "cancelled" && task.Column == "done") {
											Button(ButtonOpts{
												Text: locale.T("swmKanbanMove"), Label: "kanban-task-" + task.ID + "-move", Size: ControlXS, Variant: ButtonSecondary,
												OnClick: func() {
													kanbanMu.Lock()
													ks.rescueMenuTaskID = ""
													ks.moveMenuTaskID = task.ID
													kanbanMu.Unlock()
													s.invalidateKanban()
												},
											})
										}

										if task.ThreadID != "" {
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
											Button(ButtonOpts{
												Text:    locale.T("swmKanbanNudgeAgent"),
												Label:   "kanban-task-rescue-nudge-" + task.ID,
												Size:    ControlXS,
												Variant: ButtonSecondary,
												OnClick: func() {
													s.nudgeTaskAgent(task)
												},
											})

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
													s.invalidateKanban()
												},
											})

											if kanban.CanTransition(kanban.TaskStatus(task.Status), kanban.TaskStatusDone) && task.Status != "done" {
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
														s.invalidateKanban()
													},
												})
											}
										}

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
												s.invalidateKanban()
											},
										})
									})
							})
						})
					})
				})
			})
		})
		if signal != "" || project != "" {
			if signal != "" && project != "" {
				signal += " · "
			}
			ui.Row().Key("kanban-task-signal-" + task.ID).Label("kanban-task-signal-" + task.ID).Children(func() {
				ui.Text(signal+project).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(kanbanSignalColor(tone)), style.SingleLine(true))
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
			Open:         interruptOpen,
			Tone:         ConfirmDanger,
			Title:        interruptTitle,
			Body:         interruptBody,
			ConfirmLabel: interruptConfirmLabel,
			ConfirmA11y:  "kanban-task-interrupt-confirm-yes-" + task.ID,
			CancelLabel:  locale.T("commonCancel"),
			CancelA11y:   "kanban-task-interrupt-cancel-" + task.ID,
			OnConfirm: func() {
				kanbanMu.Lock()
				target := ks.interruptTarget
				ks.interruptTaskID = ""
				ks.interruptTarget = ""
				kanbanMu.Unlock()
				if target == "" {
					target = interruptTarget
				}
				s.interruptTask(task, target)
			},
			OnCancel: func() {
				kanbanMu.Lock()
				ks.interruptTaskID = ""
				ks.interruptTarget = ""
				kanbanMu.Unlock()
				s.invalidateKanban()
			},
		})

		// 删除二次确认：确认后调用客户端删除任务，成功时刷新看板。
		RenderConfirmDialog(ConfirmDialog{
			Key:          "kanban-task-delete-" + task.ID,
			Open:         deleteOpen,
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
				s.invalidateKanban()
			},
		})

		// 验收驳回反馈输入框
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			kanbanMu.Lock()
			rev := ks.reviewTaskID == task.ID
			kanbanMu.Unlock()
			return rev
		}, func() {
			ui.Row().Key("kanban-task-reject-form-"+task.ID).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
				Children(func() {
					ui.TextInput(reviewSig).
						Placeholder(locale.T("swmKanbanRejectPlaceholder")).
						Key("kanban-task-reject-feedback-" + task.ID).
						Label("kanban-task-reject-feedback").
						Style(style.Grow(1))

					rejectLabel := locale.T("swmKanbanConfirmReject")
					Button(ButtonOpts{
						Text:    rejectLabel,
						Label:   rejectLabel,
						Variant: ButtonDanger,
						OnClick: func() {
							s.reviewTask(task.ID, "reject", reviewSig.Peek(), task.Revision)
						},
					})
				})
		})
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
	winWidth := c.Size().Peek().Width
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
	renderKanbanColumnReactive(
		s,
		ks,
		colDef,
		func() []KanbanTask { return tasks },
		func() []KanbanTask { return allTasks },
		func() bool { return searching },
		func() float32 { return colWidth },
		st,
	)
}

func renderKanbanColumnReactive(
	s *chatState,
	ks *kanbanState,
	colDef kanbanColumnDef,
	tasksFn func() []KanbanTask,
	allTasksFn func() []KanbanTask,
	searchingFn func() bool,
	colWidthFn func() float32,
	st kanbanTaskCardState,
) {
	colKey := colDef.key
	primaryText := style.Palette.Text
	secondaryText := style.Palette.TextMuted

	colTasksMemo := ui.NewMemoFunc(func() []KanbanTask {
		var colTasks []KanbanTask
		for _, t := range tasksFn() {
			if kanbanDisplayColumn(t) == colKey {
				colTasks = append(colTasks, t)
			}
		}
		return colTasks
	}, kanbanTaskSlicesEqual)

	totalCountMemo := ui.NewMemo(func() int {
		if !searchingFn() {
			return len(colTasksMemo.Get())
		}
		totalCount := 0
		for _, t := range allTasksFn() {
			if kanbanDisplayColumn(t) == colKey {
				totalCount++
			}
		}
		return totalCount
	})

	countTextMemo := ui.NewMemo(func() string {
		f := len(colTasksMemo.Get())
		if searchingFn() {
			return fmt.Sprintf("%d/%d", f, totalCountMemo.Get())
		}
		return fmt.Sprintf("%d", f)
	})

	doneRailMemo := ui.NewMemo(func() bool {
		if colKey != "done" {
			return false
		}
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		doneExpanded := ks.doneExpanded
		kanbanMu.Unlock()
		return !doneExpanded
	})

	ui.Show(doneRailMemo.Get, func() {
		railDragOver := ui.NewSignal(false)
		var rail ui.Element
		rail = ui.Column().Key("kanban-col-done-rail").
			Label("kanban-column-"+colKey).
			Focusable().
			Style(
				style.Width(KanbanDoneRailWidth),
				style.MinWidth(KanbanDoneRailWidth),
				style.Height(style.Fill),
				style.MinHeight(KanbanEmptyDropMinHeight),
				style.Padding(Space2),
				style.Gap(Space2),
				style.Align(style.Center),
				motionCollapse(),
				style.When(func() bool { return railDragOver.Get() || rail.Focused() },
					style.BorderWidth(KanbanFocusRingWidth),
					style.BorderColor(style.Palette.Accent),
				),
				style.When(railDragOver.Get, style.Background(style.Palette.Text.Alpha(0.12))),
			).
			OnKey(func(ev ui.KeyEvent) bool {
				if ev.Key == ui.KeyEnter && ev.Mods == 0 {
					kanbanMu.Lock()
					ks.doneExpanded = true
					kanbanMu.Unlock()
					s.invalidateKanban()
					return true
				}
				return false
			}).
			OnClick(func() {
				kanbanMu.Lock()
				ks.doneExpanded = true
				kanbanMu.Unlock()
				s.invalidateKanban()
			})
		rail.OnDrop(func(payload kanbanDragPayload, _ ui.Point) {
			railDragOver.Set(false)
			s.performKanbanTarget(payload.Task, colKey)
		})
		rail.OnDragOver(func(payload kanbanDragPayload, over bool) {
			railDragOver.Set(over && kanbanActions(payload.Task, kanbanTaskBusy(ks, payload.Task.ID)).targets[colKey] != "")
		})
		rail.Children(func() {
			colTitle := colDef.title()
			ui.Icon(IconCircleCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(secondaryText))
			ui.Column().Key("kanban-done-rail-title").Label(colTitle).Style(style.Align(style.Center)).Children(func() {
				for _, char := range colTitle {
					ui.Text(string(char)).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(secondaryText))
				}
			})
			ui.DynamicOn(countTextMemo.Get, func(text string) {
				Badge("kanban-col-count-"+colKey+"-badge", text, ToneNeutral).Label("kanban-col-count-" + colKey + "-" + text)
			})
		})
	}, func() {
		columnKey := "kanban-col-" + colKey
		if colKey == "done" {
			columnKey += "-expanded"
		}
		colDragOver := ui.NewSignal(false)
		colAttrs := []style.Attr{
			style.Width(colWidthFn),
			style.MinWidth(kanbanColumnMinWidth),
			style.Height(style.Fill),
			style.MinHeight(KanbanEmptyDropMinHeight),
			style.Padding(Space3),
			style.Gap(Space3),
		}
		if colKey == "done" {
			colAttrs = append(colAttrs, motionCollapse())
		}
		colAttrs = append(colAttrs, style.When(colDragOver.Get,
			style.BorderWidth(kanbanDropBorder),
			style.BorderColor(style.Palette.Accent),
		))
		colBox := ui.Column().Key(columnKey).
			Label("kanban-column-" + colKey).
			Style(colAttrs...)

		// 原生拖拽投放响应 (Drop)
		colBox.OnDrop(func(payload kanbanDragPayload, _ ui.Point) {
			colDragOver.Set(false)
			s.performKanbanTarget(payload.Task, colKey)
		})

		// 拖拽悬停高亮：目标列边框变 accent 2pt；needs_you 列不接受投放，不高亮
		colBox.OnDragOver(func(payload kanbanDragPayload, over bool) {
			colDragOver.Set(over && kanbanActions(payload.Task, kanbanTaskBusy(ks, payload.Task.ID)).targets[colKey] != "")
		})

		colBox.Children(func() {
			colTitle := colDef.title()
			// 列头：状态图标、列名、数量徽标，待办列另加「+」
			ui.Row().Key("kanban-col-header-"+colKey).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Icon(kanbanColumnIcon(colKey)).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(colDef.color), style.NoShrink(true))
					ui.Text(colTitle).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(primaryText), style.Grow(1))

					ui.DynamicOn(countTextMemo.Get, func(text string) {
						Badge("kanban-col-count-"+colKey+"-badge", text, ToneNeutral).Label("kanban-col-count-" + colKey + "-" + text)
					})
					if colKey == "done" {
						IconButton(IconButtonProps{
							Icon: IconChevronRight(), Label: locale.T("swmKanbanCollapseDone"), Variant: ButtonGhost, Size: ControlMD,
							OnClick: func() {
								kanbanMu.Lock()
								ks.doneExpanded = false
								kanbanMu.Unlock()
								s.invalidateKanban()
							},
						})
					}

					if colKey == "todo" {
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
				ks.columnScroll = make(map[string]*ui.ScrollState)
			}
			if ks.columnScroll[colKey] == nil {
				ks.columnScroll[colKey] = ui.NewScrollState()
			}
			ui.ScrollView().Key("kanban-col-scroll-"+colKey).
				TrackScroll(ks.columnScroll[colKey]).
				Style(style.Grow(1), style.Width(style.Fill), style.MinWidth(0)).
				Children(func() {
					ui.Column().Key("kanban-col-cards-"+colKey).
						Style(style.Width(style.Fill), style.Gap(Space3)).
						Children(func() {
							ui.Show(func() bool { return len(colTasksMemo.Get()) == 0 && colKey != "todo" }, func() {
								ui.Box().Key("kanban-col-empty-drop-"+colKey).
									Label(locale.T("swmKanbanColEmpty", "col", colTitle)).
									Style(style.Width(style.Fill), style.Height(KanbanEmptyDropMinHeight), style.Radius(RadiusMD), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.BorderStyle(style.Dashed))
							})
							ui.For(colTasksMemo, func(t KanbanTask) string { return t.ID }, func(taskVal KanbanTask) {
								renderTaskCard(s, ks, taskVal, st)
							})
							// 待办列底部的快速添加
							if colKey == "todo" {
								renderTodoQuickAdd(s, ks)
							}
						})
				})
		})
	})
}
