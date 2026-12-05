package mcodeui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type stewardTaskIndex struct {
	source, amend map[string][]KanbanTask
}

func indexStewardTasks(tasks []KanbanTask) stewardTaskIndex {
	idx := stewardTaskIndex{source: make(map[string][]KanbanTask), amend: make(map[string][]KanbanTask)}
	for _, task := range tasks {
		if task.Origin != "owner" || task.ParentID != "" {
			continue
		}
		if task.SourceMessageID != "" {
			idx.source[task.SourceMessageID] = append(idx.source[task.SourceMessageID], task)
		}
		seen := make(map[string]bool)
		for _, id := range task.AmendMessageIDs {
			if id != "" && id != task.SourceMessageID && !seen[id] {
				idx.amend[id] = append(idx.amend[id], task)
				seen[id] = true
			}
		}
	}
	return idx
}

func (s *chatState) stewardTaskIndex() (stewardTaskIndex, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b := &s.stewardBoard
	if b.index.source == nil || b.indexRev != b.rev {
		b.index = indexStewardTasks(b.tasks)
		b.indexRev = b.rev
	}
	return b.index, b.rev
}

func insertStewardTaskRows(items []timelineItem, idx stewardTaskIndex) []timelineItem {
	if len(idx.source) == 0 && len(idx.amend) == 0 {
		return items
	}
	out := make([]timelineItem, 0, len(items))
	var messageID string
	var turn int
	flush := func() {
		tasks := idx.source[messageID]
		if len(tasks) == 1 {
			task := tasks[0]
			kind := timelineItemStewardTask
			if stewardTaskShouldCollapse(task, time.Now()) {
				kind = timelineItemStewardAmend
			}
			out = append(out, timelineItem{kind: kind, id: "steward-task-" + messageID + "-" + task.ID, turnIndex: turn, stewardTask: task})
		} else if len(tasks) > 1 {
			out = append(out, timelineItem{kind: timelineItemStewardTaskChips, id: "steward-tasks-" + messageID, turnIndex: turn, stewardTasks: tasks})
		}
		for _, task := range idx.amend[messageID] {
			out = append(out, timelineItem{kind: timelineItemStewardAmend, id: "steward-amend-" + messageID + "-" + task.ID, turnIndex: turn, stewardTask: task})
		}
	}
	for _, item := range items {
		if item.kind == timelineItemSingle && item.msg.Role == "user" {
			flush()
			messageID, turn = item.msg.ID, item.turnIndex
		}
		out = append(out, item)
	}
	flush()
	return out
}

func stewardTaskSignal(task KanbanTask) string {
	var text string
	switch task.Status {
	case "in_progress":
		return strings.TrimSpace(task.LastActivity)
	case "failed":
		text = task.LastFailureReason
	case "done":
		text = task.ResultSummary
	}
	return strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
}

func stewardTaskOpen(s *chatState, task KanbanTask) {
	markStewardTaskSeen(s, task)
	openStewardTaskDetail(s, task)
}

func stewardTaskShouldCollapse(task KanbanTask, now time.Time) bool {
	if task.UpdatedAt.IsZero() || now.Sub(task.UpdatedAt) <= stewardBoardDoneWindow {
		return false
	}
	switch task.Status {
	case "done", "failed", "cancelled", "rejected":
		return true
	default:
		return false
	}
}

func markStewardTaskSeen(s *chatState, task KanbanTask) {
	if s == nil || task.ID == "" {
		return
	}
	s.mu.Lock()
	if s.stewardTaskSeen == nil {
		s.stewardTaskSeen = make(map[string]time.Time)
	}
	s.stewardTaskSeen[task.ID] = task.UpdatedAt
	s.mu.Unlock()
}

func markStewardTaskSeenByID(s *chatState, id string) {
	if s == nil || id == "" {
		return
	}
	s.mu.Lock()
	for _, task := range s.stewardBoard.tasks {
		if task.ID == id {
			if s.stewardTaskSeen == nil {
				s.stewardTaskSeen = make(map[string]time.Time)
			}
			s.stewardTaskSeen[id] = task.UpdatedAt
			break
		}
	}
	s.mu.Unlock()
}

func stewardTaskUnread(s *chatState, task KanbanTask) bool {
	if s == nil || task.ID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stewardTaskSeen == nil {
		s.stewardTaskSeen = make(map[string]time.Time)
	}
	baseline, ok := s.stewardTaskSeen[task.ID]
	if !ok {
		s.stewardTaskSeen[task.ID] = task.UpdatedAt
		return false
	}
	switch task.Status {
	case "done", "failed", "needs_approval":
		return task.UpdatedAt.After(baseline)
	default:
		return false
	}
}

func stewardFocusTasks(groups stewardGroups) []KanbanTask {
	const maxTasks = 3
	tasks := make([]KanbanTask, 0, maxTasks)
	for _, task := range groups[0] {
		if len(tasks) == maxTasks {
			return tasks
		}
		tasks = append(tasks, task)
	}
	for _, task := range groups[1] {
		if len(tasks) == maxTasks {
			break
		}
		if task.Status == "in_progress" {
			tasks = append(tasks, task)
		}
	}
	return tasks
}

func renderStewardFocusStrip(s *chatState, groups stewardGroups) {
	if s == nil {
		return
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	s.mu.Unlock()
	if !stewardSelected(s, selectedID) || (stewardBoardWide(chatAreaWidth(s)) && stewardBoardCount(groups) > 0) {
		return
	}
	tasks := stewardFocusTasks(groups)
	if len(tasks) == 0 {
		return
	}
	ui.Row().Key("steward-focus-strip").
		Style(func() ui.Style {
			return ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center, Gap: Space2, Wrap: true}.With(motionListItem())
		}).
		PassThrough(true).
		Children(func() {
			for _, task := range tasks {
				renderStewardTaskChip(s, "steward-focus-task-"+task.ID, task)
			}
		})
}

func renderStewardTaskDot(key string, task KanbanTask) {
	ui.Box().Key(key).Style(func() ui.Style {
		return ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: kanbanStatusColor(kanbanDisplayColumn(task)), NoShrink: true}.With(motionFeedback())
	})
}

func renderStewardTaskCard(s *chatState, key string, task KanbanTask) {
	card := ui.Column().Key(key).Style(func() ui.Style {
		return ui.Style{
			Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center,
			Padding: style.Pad(Space3, Space3), Gap: Space1, Radius: RadiusSM,
			Borders: style.Pad(1, 1, 1, 1), BorderColor: ThemeBorder(), Cursor: style.CursorPointer,
			Hover: &ui.Style{Background: ThemeHover()},
		}.With(motionListItem())
	}).Focusable().Label(task.Title)
	focusRing(card)
	card.OnClick(func() {
		stewardTaskOpen(s, task)
	})
	card.Children(func() {
		ui.Row().Key(key + "-title").Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Align: style.Center, Gap: Space2}).Children(func() {
			ui.Show(func() bool { _ = stewardStateSignal(s).Get(); return stewardTaskUnread(s, task) }, func() {
				ui.Box().Key(key + "-unread").Style(func() ui.Style {
					return ui.Style{Width: style.Px(Space1), Height: style.Px(Space1), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true}
				})
			})
			renderStewardTaskDot(key+"-dot", task)
			ui.Text(task.Title).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}
			}).TooltipTruncated()
			status := kanbanStatusBadge(task)
			if task.Status == "waiting" && task.WaitKind == "human" {
				status = kanbanColumnLabel("needs_you")
			}
			ui.Text(status).Key(key + "-status-" + status).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), NoShrink: true}.With(motionListItem())
			})
		})
		if signal := stewardTaskSignal(task); signal != "" {
			ui.Text(signal).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: style.Fill, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}
			}).TooltipTruncated()
		}
	})
}

func renderStewardTaskChip(s *chatState, key string, task KanbanTask) {
	chip := ui.Row().Key(key).Style(func() ui.Style {
		surf := ThemeSurface()
		return ui.Style{
			MaxWidth: 240, MinWidth: style.Px(0), Align: style.Center, Gap: Space2,
			Padding: style.Pad(Space1, Space3), Radius: RadiusPill,
			Borders: style.Pad(1, 1, 1, 1), BorderColor: ThemeBorder(),
			Background: surf, Cursor: style.CursorPointer,
			Hover: &ui.Style{Background: buttonOverlay(surf, ThemeHover())},
		}.With(motionListItem())
	}).Focusable().Label(task.Title)
	focusRing(chip)
	chip.OnClick(func() {
		if strings.HasPrefix(key, "steward-result-open-") {
			markStewardTaskSeen(s, task)
			openStewardTaskDetail(s, task)
		} else {
			stewardTaskOpen(s, task)
		}
	})
	chip.Children(func() {
		ui.Show(func() bool { _ = stewardStateSignal(s).Get(); return stewardTaskUnread(s, task) }, func() {
			ui.Box().Key(key + "-unread").Style(func() ui.Style {
				return ui.Style{Width: style.Px(Space1), Height: style.Px(Space1), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true}
			})
		})
		renderStewardTaskDot(key+"-dot", task)
		ui.Text(task.Title).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}
		}).TooltipTruncated()
	})
}

func renderStewardTaskChips(s *chatState, key string, tasks []KanbanTask) {
	ui.Row().Key(key).Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center, Wrap: true, Gap: Space2}).Children(func() {
		for _, task := range tasks {
			renderStewardTaskChip(s, key+"-"+task.ID, task)
		}
	})
}
