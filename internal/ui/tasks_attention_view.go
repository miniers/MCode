package mcodeui

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	attentionPriorityDecision = 1
	attentionPriorityKanban   = 2
	attentionPriorityAuto     = 3
	attentionPriorityInbox    = 4
)

type taskCenterAttentionItem struct {
	Key              string
	Kind             string // "decision", "task", "goal", "automation", "automation_run", "attention"
	EntityID         string
	ProjectID        string
	ProjectName      string
	ThreadID         string
	AttentionEventID string
	SubjectType      string
	SubjectID        string
	Title            string
	Subtitle         string
	SourceLabel      string
	StatusLabel      string
	StatusSemantic   semanticStatus
	FromSteward      bool
	Priority         int
	CreatedAt        time.Time
}

func tasksCenterAttentionBadgeCount(s *chatState, board KanbanBoard, scopeID string) int {
	return len(buildTaskCenterAttentionItems(s, board, scopeID, ""))
}

// buildTaskCenterAttentionItems 从内存快照聚合四类待你处理事项，按优先级排序、去重并支持范围与关键词过滤。
func buildTaskCenterAttentionItems(s *chatState, board KanbanBoard, scopeID string, searchText string) []taskCenterAttentionItem {
	projNames := make(map[string]string)
	threadProjects := make(map[string]string)
	if s != nil {
		s.mu.Lock()
		for _, p := range s.projects {
			projNames[p.ID] = p.Name
		}
		for _, th := range s.threads {
			if th.ID != "" && th.ProjectID != "" {
				threadProjects[th.ID] = th.ProjectID
			}
		}
		s.mu.Unlock()
	}

	taskProjects := make(map[string]string, len(board.Tasks))
	for _, task := range board.Tasks {
		if task.ID != "" && task.ProjectID != "" {
			taskProjects[task.ID] = task.ProjectID
		}
	}

	var items []taskCenterAttentionItem
	seenDecisions := make(map[string]bool)
	seenTasks := make(map[string]int)
	seenGoals := make(map[string]int)
	seenAutos := make(map[string]int)

	// 1. 未答总管决策
	var decisions []StewardDecisionItem
	if s != nil {
		stewardOpenMu.Lock()
		st := stewardOpenStates[s]
		stewardOpenMu.Unlock()
		if st != nil {
			st.mu.Lock()
			if len(st.openDecisions) > 0 {
				decisions = append([]StewardDecisionItem(nil), st.openDecisions...)
			}
			st.mu.Unlock()
		}
	}
	for _, d := range decisions {
		if d.ID == "" || seenDecisions[d.ID] {
			continue
		}
		if d.Status != "" && d.Status != "open" {
			continue
		}
		pid := ""
		if d.TaskID != "" {
			pid = taskProjects[d.TaskID]
		}
		if pid == "" && d.ThreadID != "" {
			pid = threadProjects[d.ThreadID]
		}
		if scopeID != "" && pid != "" && pid != scopeID {
			continue
		}
		seenDecisions[d.ID] = true
		title := strings.TrimSpace(d.Question)
		if title == "" {
			title = d.ID
		}
		items = append(items, taskCenterAttentionItem{
			Key:            "decision-" + d.ID,
			Kind:           "decision",
			EntityID:       d.ID,
			ProjectID:      pid,
			ProjectName:    projNames[pid],
			ThreadID:       d.ThreadID,
			Title:          title,
			Subtitle:       strings.TrimSpace(d.Context),
			SourceLabel:    locale.T("sideTasksStewardDecision"),
			StatusLabel:    locale.T("sideTaskNeedsYou"),
			StatusSemantic: semanticWarning,
			FromSteward:    true,
			Priority:       attentionPriorityDecision,
			CreatedAt:      d.CreatedAt,
		})
	}

	// 2. 待你处理任务与待审方案目标
	for _, task := range board.Tasks {
		if task.ID == "" {
			continue
		}
		if scopeID != "" && task.ProjectID != scopeID {
			continue
		}
		if !tasksNeedsAttention(task) {
			continue
		}
		if _, exists := seenTasks[task.ID]; exists {
			continue
		}
		title := strings.TrimSpace(task.Title)
		if title == "" {
			title = task.ID
		}
		subtitle := strings.TrimSpace(task.LastFailureReason)
		if subtitle == "" {
			subtitle = strings.TrimSpace(task.LastActivity)
		}
		statusLabel := taskBadgeLabel(task)
		if task.Status == "needs_you" || statusLabel == "" {
			statusLabel = taskStatusLabel(task.Status)
		}
		if statusLabel == "" {
			statusLabel = locale.T("sideTaskNeedsYou")
		}
		sem := taskStatusSemantic(task.Status)
		if sem == semanticNeutral {
			sem = taskStatusSemantic(kanbanDisplayColumn(task))
		}
		if sem == semanticNeutral {
			sem = semanticWarning
		}
		seenTasks[task.ID] = len(items)
		items = append(items, taskCenterAttentionItem{
			Key:            "task-" + task.ID,
			Kind:           "task",
			EntityID:       task.ID,
			ProjectID:      task.ProjectID,
			ProjectName:    projNames[task.ProjectID],
			ThreadID:       task.ThreadID,
			Title:          title,
			Subtitle:       subtitle,
			SourceLabel:    locale.T("sideTasksSourceTask"),
			StatusLabel:    statusLabel,
			StatusSemantic: sem,
			FromSteward:    isStewardTaskOrigin(task.Origin),
			Priority:       attentionPriorityKanban,
			CreatedAt:      task.UpdatedAt,
		})
	}

	for _, goal := range board.Goals {
		if goal.ID == "" {
			continue
		}
		if scopeID != "" && goal.ProjectID != scopeID {
			continue
		}
		if goal.Status != "plan_review" && goal.Status != "plan_failed" {
			continue
		}
		if _, exists := seenGoals[goal.ID]; exists {
			continue
		}
		title := strings.TrimSpace(goal.Title)
		if title == "" {
			title = strings.TrimSpace(goal.Prompt)
		}
		if title == "" {
			title = goal.ID
		}
		subtitle := strings.TrimSpace(goal.StatusReason)
		if subtitle == "" {
			subtitle = strings.TrimSpace(goal.PlanSummary)
		}
		seenGoals[goal.ID] = len(items)
		items = append(items, taskCenterAttentionItem{
			Key:            "goal-" + goal.ID,
			Kind:           "goal",
			EntityID:       goal.ID,
			ProjectID:      goal.ProjectID,
			ProjectName:    projNames[goal.ProjectID],
			Title:          title,
			Subtitle:       subtitle,
			SourceLabel:    locale.T("sideTasksSourceGoal"),
			StatusLabel:    goalStatusLabel(goal.Status),
			StatusSemantic: goalStatusSemantic(goal.Status),
			Priority:       attentionPriorityKanban,
			CreatedAt:      goal.UpdatedAt,
		})
	}

	// 3. 失败或未读自动化
	var autos []Automation
	var autoUnread map[string]int
	if s != nil {
		automationMu.Lock()
		if as := automationStates[s]; as != nil {
			if len(as.autos) > 0 {
				autos = append([]Automation(nil), as.autos...)
			}
			if len(as.unread) > 0 {
				autoUnread = make(map[string]int, len(as.unread))
				for k, v := range as.unread {
					autoUnread[k] = v
				}
			}
		}
		automationMu.Unlock()
	}
	for _, a := range autos {
		if a.ID == "" {
			continue
		}
		if scopeID != "" && a.ProjectID != scopeID {
			continue
		}
		unread := autoUnread[a.ID]
		failed := a.LastRunStatus == "failed" || a.LastRunStatus == "error" || a.Status == "failed" || (!a.Enabled && a.Status == "failed" && a.ConsecutiveFailures > 0)
		if !failed && unread <= 0 {
			continue
		}
		if _, exists := seenAutos[a.ID]; exists {
			continue
		}
		title := strings.TrimSpace(a.Name)
		if title == "" {
			title = a.ID
		}
		subtitle := strings.TrimSpace(a.StopReason)
		if subtitle == "" && unread > 0 {
			subtitle = locale.T("sideTasksUnreadRuns", "count", unread)
		}
		statusLabel := locale.T("sideTasksHasUnread")
		sem := semanticAccent
		if failed {
			statusLabel, _ = automationRunStatusDict(a.LastRunStatus)
			if statusLabel == "" || statusLabel == locale.T("sideAutoRunUnknown") {
				statusLabel = locale.T("sideTaskFailed")
			}
			sem = semanticDanger
		}
		seenAutos[a.ID] = len(items)
		items = append(items, taskCenterAttentionItem{
			Key:            "automation-" + a.ID,
			Kind:           "automation",
			EntityID:       a.ID,
			ProjectID:      a.ProjectID,
			ProjectName:    projNames[a.ProjectID],
			Title:          title,
			Subtitle:       subtitle,
			SourceLabel:    locale.T("sideTasksSourceAuto"),
			StatusLabel:    statusLabel,
			StatusSemantic: sem,
			FromSteward:    isStewardAutomationOrigin(a.Origin),
			Priority:       attentionPriorityAuto,
			CreatedAt:      a.LastRunAt,
		})
	}

	// 4. 其余未消解收件箱事件（若关联的任务或目标已在第 2 类收录，则合并其 AttentionEventID 以便快捷标记已处理）
	var inboxItems []AttentionItem
	if s != nil {
		s.mu.Lock()
		st := s.attentionInbox
		s.mu.Unlock()
		if st != nil {
			st.mu.Lock()
			if len(st.items) > 0 {
				inboxItems = append([]AttentionItem(nil), st.items...)
			}
			st.mu.Unlock()
		}
	}
	for _, ev := range inboxItems {
		if scopeID != "" && ev.ProjectID != "" && ev.ProjectID != scopeID {
			continue
		}
		if ev.SubjectType == "kanban_task" && ev.SubjectID != "" {
			if idx, ok := seenTasks[ev.SubjectID]; ok {
				if items[idx].AttentionEventID == "" {
					items[idx].AttentionEventID = ev.ID
				}
				continue
			}
		}
		if ev.SubjectType == "kanban_goal" && ev.SubjectID != "" {
			if idx, ok := seenGoals[ev.SubjectID]; ok {
				if items[idx].AttentionEventID == "" {
					items[idx].AttentionEventID = ev.ID
				}
				continue
			}
		}
		if ev.SubjectType == "automation" && ev.SubjectID != "" {
			if idx, ok := seenAutos[ev.SubjectID]; ok {
				if items[idx].AttentionEventID == "" {
					items[idx].AttentionEventID = ev.ID
				}
				continue
			}
		}

		kind := "attention"
		entityID := ev.ID
		sourceLabel := locale.T("sideTasksSourceInbox")
		if ev.SubjectType == "automation_run" && ev.SubjectID != "" {
			kind = "automation_run"
			entityID = ev.SubjectID
			sourceLabel = locale.T("sideTasksSourceAuto")
		} else if ev.SubjectType == "automation" && ev.SubjectID != "" {
			kind = "automation"
			entityID = ev.SubjectID
			sourceLabel = locale.T("sideTasksSourceAuto")
		}
		title := strings.TrimSpace(ev.Title)
		if title == "" {
			title = attentionKindTitle(ev.Kind)
		}
		if title == "" {
			title = locale.T("sideTasksAttentionTitle")
		}
		statusLabel := attentionKindTitle(ev.Kind)
		items = append(items, taskCenterAttentionItem{
			Key:              "attention-" + ev.ID,
			Kind:             kind,
			EntityID:         entityID,
			ProjectID:        ev.ProjectID,
			ProjectName:      projNames[ev.ProjectID],
			ThreadID:         ev.ThreadID,
			AttentionEventID: ev.ID,
			SubjectType:      ev.SubjectType,
			SubjectID:        ev.SubjectID,
			Title:            title,
			Subtitle:         strings.TrimSpace(ev.Detail),
			SourceLabel:      sourceLabel,
			StatusLabel:      statusLabel,
			StatusSemantic:   attentionEventSemantic(ev.Kind),
			Priority:         attentionPriorityInbox,
			CreatedAt:        ev.CreatedAt,
		})
	}

	sort.SliceStable(items, func(i, j int) bool {
		if items[i].Priority != items[j].Priority {
			return items[i].Priority < items[j].Priority
		}
		if !items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].CreatedAt.After(items[j].CreatedAt)
		}
		return items[i].Key < items[j].Key
	})

	query := strings.ToLower(strings.TrimSpace(searchText))
	if query == "" {
		return items
	}
	filtered := make([]taskCenterAttentionItem, 0, len(items))
	for _, item := range items {
		if attentionItemMatchesQuery(item, query) {
			filtered = append(filtered, item)
		}
	}
	return filtered
}

func attentionEventSemantic(kind string) semanticStatus {
	_, tone := attentionKindMark(kind)
	switch tone {
	case ToneDanger:
		return semanticDanger
	case ToneWarning:
		return semanticWarning
	case ToneAccent:
		return semanticAccent
	default:
		return semanticNeutral
	}
}

func attentionItemMatchesQuery(item taskCenterAttentionItem, query string) bool {
	return strings.Contains(strings.ToLower(item.Title), query) ||
		strings.Contains(strings.ToLower(item.Subtitle), query) ||
		strings.Contains(strings.ToLower(item.StatusLabel), query) ||
		strings.Contains(strings.ToLower(item.ProjectName), query) ||
		strings.Contains(strings.ToLower(item.SourceLabel), query)
}

func renderTasksAttentionView(s *chatState, ks *kanbanState, p kanbanModalBodyProps) {
	items := buildTaskCenterAttentionItems(s, p.board, p.scopeID, p.searchText)
	if len(items) == 0 {
		EmptyState(EmptyStateProps{
			Key:     "tasks-attention-empty",
			Title:   locale.T("sideTasksAttentionEmpty"),
			Compact: true,
		}).Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center})
		return
	}

	kanbanMu.Lock()
	detailTaskID := ks.detailTaskID
	goalID := ks.goalID
	goalDetailOpen := ks.goalDetailOpen
	detailDecisionID := ks.detailDecisionID
	kanbanMu.Unlock()

	ui.ScrollView().Key("tasks-attention-scroll").Style(ui.Style{Grow: 1, Width: style.Fill, MinHeight: style.Px(0)}).Children(func() {
		ui.Column().Key("tasks-attention-list").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
			for _, item := range items {
				item := item
				selected := (item.Kind == "decision" && detailDecisionID == item.EntityID) ||
					(item.Kind == "task" && detailTaskID == item.EntityID) ||
					(item.Kind == "goal" && goalDetailOpen && goalID == item.EntityID)
				renderTasksAttentionItemRow(s, ks, p.board, item, selected)
			}
		})
	})
}

func renderTasksAttentionItemRow(s *chatState, ks *kanbanState, board KanbanBoard, item taskCenterAttentionItem, selected bool) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	row := ui.Row().Key("tasks-attention-item-" + item.Key).
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space2, Space3), Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder(), Gap: Space3, Align: style.Center}).
		Transition(motionListItem())
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if selected {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeSelected())
	} else if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeHover())
	} else {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeSurface())
	}

	row.Children(func() {
		btn := ui.ButtonBase().Key("tasks-attention-select-" + item.Key).
			Label(item.Title).
			Style(ui.Style{Grow: 1, MinWidth: style.Px(
				0)}).
			OnClick(func() {
				activateTasksAttentionItem(s, ks, board, item)
			})
		focusRing(btn)
		btn.Children(func() {
			ui.Column().Key("tasks-attention-body-" + item.Key).Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Gap: Space1}).Children(func() {
				ui.Row().Key("tasks-attention-top-" + item.Key).Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Align: style.Center, Gap: Space2}).Children(func() {
					if item.FromSteward {
						renderStewardOriginBadge("tasks-attention-steward-" + item.Key)
					}
					if item.SourceLabel != "" {
						Badge("tasks-attention-source-"+item.Key, item.SourceLabel, ToneNeutral).Style(ui.Style{NoShrink: true})
					}
					if item.StatusLabel != "" {
						renderSemanticStatusBadge("tasks-attention-status-"+item.Key, item.StatusLabel, item.StatusSemantic)
					}
					ui.Text(item.Title).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", Grow: 1, MinWidth: style.Px(

							0)}).Tooltip(item.Title)

					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if item.ProjectName != "" {
						ui.Text(item.ProjectName).
							Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
					}
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if item.Subtitle != "" {
					ui.Text(item.Subtitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", Width: style.Fill})
				}
			})
		})

		if item.AttentionEventID != "" {
			evID := item.AttentionEventID
			Button(ButtonOpts{
				Key:     "tasks-attention-resolve-" + item.Key,
				Text:    locale.T("sideTasksMarkHandled"),
				Label:   locale.T("sideTasksMarkHandledNamed", "title", item.Title),
				Size:    ControlXS,
				Variant: ButtonSecondary,
				OnClick: func() {
					s.resolveAttentionItem(evID)
				},
			}).Style(ui.Style{NoShrink: true})
		}
	})
}

func renderSemanticStatusBadge(key, text string, status semanticStatus) {
	color := semanticStatusColor(status)
	ui.Row().Key(key).
		Label(text).
		Style(ui.Style{NoShrink: true, Padding: style.Pad(
			Space0, Space2), Radius: RadiusXS, Background: color.Alpha(0.12)}).
		Children(func() {
			ui.Text(text).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: color, MaxLines: 1})
		})
}

func activateTasksAttentionItem(s *chatState, ks *kanbanState, board KanbanBoard, item taskCenterAttentionItem) {
	if s == nil {
		return
	}
	switch item.Kind {
	case "task":
		var matched *KanbanTask
		kanbanMu.Lock()
		if ks != nil {
			ks.detailDecisionID = ""
			for i := range ks.board.Tasks {
				if ks.board.Tasks[i].ID == item.EntityID {
					t := ks.board.Tasks[i]
					matched = &t
					break
				}
			}
		}
		kanbanMu.Unlock()
		if matched == nil {
			for i := range board.Tasks {
				if board.Tasks[i].ID == item.EntityID {
					t := board.Tasks[i]
					matched = &t
					break
				}
			}
		}
		if matched != nil {
			s.openTaskDetail(*matched)
		}
	case "goal":
		if ks == nil {
			return
		}
		s.closeTaskDetail()
		kanbanMu.Lock()
		ks.goalID = item.EntityID
		ks.goalDetailOpen = true
		ks.detailTaskID = ""
		ks.detailDecisionID = ""
		kanbanMu.Unlock()
		s.invalidate()
	case "decision":
		if ks == nil {
			return
		}
		s.closeTaskDetail()
		kanbanMu.Lock()
		ks.detailDecisionID = item.EntityID
		ks.detailTaskID = ""
		ks.goalDetailOpen = false
		kanbanMu.Unlock()
		s.invalidate()
	case "automation", "automation_run":
		s.applyTasksWindowTarget(taskCenterTarget{
			Kind:      item.Kind,
			ID:        item.EntityID,
			ProjectID: item.ProjectID,
			Title:     item.Title,
		})
	default:
		if item.ThreadID != "" {
			s.revealThread(item.ThreadID)
		} else if item.SubjectType != "" {
			s.openAttentionItem(AttentionItem{
				ID:          item.AttentionEventID,
				SubjectType: item.SubjectType,
				SubjectID:   item.SubjectID,
				ProjectID:   item.ProjectID,
				ThreadID:    item.ThreadID,
				Title:       item.Title,
			})
		}
	}
}

func renderStewardDecisionDetailContent(s *chatState, ks *kanbanState) {
	kanbanMu.Lock()
	decisionID := ks.detailDecisionID
	kanbanMu.Unlock()

	var decision StewardDecisionItem
	var found bool
	var decisionErr string
	if s != nil && decisionID != "" {
		stewardOpenMu.Lock()
		st := stewardOpenStates[s]
		stewardOpenMu.Unlock()
		if st != nil {
			st.mu.Lock()
			for _, d := range st.openDecisions {
				if d.ID == decisionID {
					decision = d
					found = true
					break
				}
			}
			decisionErr = st.decisionErrors[decisionID]
			st.mu.Unlock()
		}
	}

	var projectName string
	if found && s != nil {
		var projectID string
		if decision.TaskID != "" {
			kanbanMu.Lock()
			for _, task := range ks.board.Tasks {
				if task.ID == decision.TaskID && task.ProjectID != "" {
					projectID = task.ProjectID
					break
				}
			}
			kanbanMu.Unlock()
		}
		if projectID == "" && decision.ThreadID != "" {
			s.mu.Lock()
			for _, th := range s.threads {
				if th.ID == decision.ThreadID && th.ProjectID != "" {
					projectID = th.ProjectID
					break
				}
			}
			s.mu.Unlock()
		}
		if projectID != "" {
			projectName = projectNameFor(s, projectID)
		}
	}

	var onOpenThread func()
	if found && decision.ThreadID != "" {
		threadID := decision.ThreadID
		onOpenThread = func() {
			s.revealThread(threadID)
		}
	}

	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Column().Key("kanban-decision-detail").Label("kanban-decision-detail").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0)}).Children(func() {
		renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
			Key:           "kanban-decision-detail-header",
			OriginSteward: true,
			StatusLabel:   locale.T("sideTaskNeedsYou"),
			StatusColor:   ThemeWarning(),
			Title:         locale.T("sideTasksDecisionDetail"),
			ProjectName:   projectName,
			ThreadID:      decision.ThreadID,
			OnOpenThread:  onOpenThread,
			CloseKey:      "kanban-decision-detail-close",
			CloseLabel:    locale.T("sideTasksCloseDecisionDetail"),
			CloseTooltip:  locale.T("sideTasksCloseDecisionDetail"),
			OnClose: func() {
				kanbanMu.Lock()
				ks.detailDecisionID = ""
				kanbanMu.Unlock()
				s.invalidate()
			},
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !found {
			ui.Column().Key("kanban-decision-detail-empty-wrap").Style(ui.Style{Grow: 1, Width: style.Fill, Align: style.Center, Justify: style.Center, Padding: style.Pad(Space5)}).Children(func() {
				renderTaskDetailDrawerEmpty("kanban-decision-detail-empty", locale.T("sideTasksDecisionHandled"))
			})
			return
		}

		ui.ScrollView().Key("kanban-decision-detail-scroll").Style(ui.Style{Grow: 1, Width: style.Fill, MinHeight: style.Px(0)}).Children(func() {
			ui.Column().Key("kanban-decision-detail-body").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space4, Space5), Gap: Space4}).Children(func() {
				ui.Text(decision.Question).
					Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), Width: style.Fill})

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if strings.TrimSpace(decision.Context) != "" {
					ui.Column().Key("kanban-decision-detail-context").
						Style(ui.Style{Width: style.Fill, Padding: style.Pad(
							Space3, Space4), Radius: RadiusMD, Background: ThemeHover()}).
						Children(func() {
							ui.Text(decision.Context).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: style.Fill})

						})
				}

				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if decisionErr != "" && !strings.HasPrefix(decisionErr, stewardDecisionSubmitting) {
					ui.Text(decisionErr).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Width: style.Fill})

				}

				ui.Column().Key("kanban-decision-detail-options").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i, opt := range decision.Options {
						opt := opt
						recommended := decision.Recommended != "" && opt == decision.Recommended
						btn := ui.ButtonBase().Key(fmt.Sprintf("kanban-decision-option-%s-%d", decision.ID, i)).
							Label(opt).
							Style(ui.Style{Width: style.Fill, Padding: style.Pad(
								Space2, Space3), Radius: RadiusSM}).
							OnClick(func() {
								answerStewardDecisionFromTasksCenter(s, decision.ID, opt)
							})
						focusRing(btn)
						bg := ThemeSurface()
						border := ThemeBorder()
						if recommended {
							bg = ThemeAccent().Alpha(0.08)
							border = ThemeAccent()
						}
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if btn.Hovered() {
							bg = ThemeHover()
						}
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						btn.Border(Hairline, border).Background(bg).Children(func() {
							ui.Row().Key(fmt.Sprintf("kanban-decision-option-row-%s-%d", decision.ID, i)).
								Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2}).
								Children(func() {
									ui.Text(opt).
										Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(

											0)})
									if recommended {
										renderRecommendedBadge(fmt.Sprintf("kanban-decision-recommended-%s-%d", decision.ID, i))
									}
								})
						})
					}
				})
			})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if decision.ThreadID != "" {
			threadID := decision.ThreadID
			ui.Row().Key("kanban-decision-detail-footer").
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					Space4, Space5), Gap: Space2, Borders: style.Pad(

					Hairline, 0, 0, 0), BorderColor: ThemeBorder()}).
				Children(func() {
					Button(ButtonOpts{
						Key:     "kanban-decision-open-thread",
						Text:    locale.T("sideTasksOpenStewardChat"),
						Label:   locale.T("sideTasksOpenStewardChat"),
						Variant: ButtonSecondary,
						Size:    ControlMD,
						OnClick: func() {
							s.revealThread(threadID)
						},
					})
				})
		}
	})
}

func answerStewardDecisionFromTasksCenter(s *chatState, id, answer string) {
	if s == nil || s.client == nil || id == "" {
		return
	}
	client, ok := s.client.(stewardDecisionAnswerClient)
	if !ok {
		return
	}
	st := getStewardOpenState(s)
	if st == nil {
		return
	}

	st.mu.Lock()
	var removed StewardDecisionItem
	removedAt := -1
	kept := make([]StewardDecisionItem, 0, len(st.openDecisions))
	for i, d := range st.openDecisions {
		if d.ID == id && removedAt < 0 {
			removed = d
			removedAt = i
			continue
		}
		kept = append(kept, d)
	}
	st.openDecisions = kept
	st.decisionCount = len(kept)
	if st.decisionErrors != nil {
		delete(st.decisionErrors, id)
	}
	st.mu.Unlock()
	s.invalidate()

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := client.AnswerStewardDecision(ctx, id, answer)
		cancel()
		if err != nil {
			st.mu.Lock()
			if removedAt >= 0 {
				if removedAt > len(st.openDecisions) {
					removedAt = len(st.openDecisions)
				}
				restored := make([]StewardDecisionItem, 0, len(st.openDecisions)+1)
				restored = append(restored, st.openDecisions[:removedAt]...)
				restored = append(restored, removed)
				restored = append(restored, st.openDecisions[removedAt:]...)
				st.openDecisions = restored
				st.decisionCount = len(restored)
			}
			if st.decisionErrors == nil {
				st.decisionErrors = make(map[string]string)
			}
			st.decisionErrors[id] = err.Error()
			st.mu.Unlock()
			s.invalidate()
			return
		}
		refreshStewardOpenDecisions(s)
	}()
}
