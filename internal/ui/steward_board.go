package mcodeui

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	stewardBoardWidth      float32 = 260
	stewardChatMinWidth    float32 = 560
	stewardBoardDoneWindow         = 24 * time.Hour
)

type stewardBoardState struct {
	active           bool
	generation       uint64
	rev              uint64
	indexRev         uint64
	index            stewardTaskIndex
	groupsValid      bool
	groupsRev        uint64
	groupsMinute     time.Time
	groups           stewardGroups
	stop             func()
	loading, pending bool
	tasks            []KanbanTask
	open, doneOpen   bool
	detailTaskID     string
}

var stewardBoardGroupsBuildCount atomic.Int64

type stewardGroups [3][]KanbanTask

func stewardBoardGroups(tasks []KanbanTask, now time.Time) stewardGroups {
	var groups stewardGroups
	for _, task := range tasks {
		if task.Origin != "owner" || task.ParentID != "" {
			continue
		}
		group := -1
		switch task.Status {
		case "failed", "needs_approval", "review", "rejected":
			group = 0
		case "waiting":
			group = 1
			if task.WaitKind == "human" {
				group = 0
			}
		case "todo", "in_progress":
			group = 1
		case "done":
			if !task.UpdatedAt.IsZero() && now.Sub(task.UpdatedAt) > stewardBoardDoneWindow {
				continue
			}
			group = 2
		}
		if group >= 0 {
			groups[group] = append(groups[group], task)
		}
	}
	for i := range groups {
		sort.SliceStable(groups[i], func(a, b int) bool { return groups[i][a].UpdatedAt.After(groups[i][b].UpdatedAt) })
	}
	return groups
}

func stewardBoardCount(groups stewardGroups) int {
	return len(groups[0]) + len(groups[1]) + len(groups[2])
}
func stewardBoardWide(width float32) bool { return width >= stewardChatMinWidth+stewardBoardWidth }

func (s *chatState) stewardBoardTasks() []KanbanTask {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]KanbanTask(nil), s.stewardBoard.tasks...)
}

// stewardBoardTaskByID 按任务 ID 查找看板任务，只拷贝命中的那一条，避免每帧复制整份切片。
func (s *chatState) stewardBoardTaskByID(id string) (KanbanTask, bool) {
	if s == nil || id == "" {
		return KanbanTask{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, task := range s.stewardBoard.tasks {
		if task.ID == id {
			return task, true
		}
	}
	return KanbanTask{}, false
}

func (s *chatState) stewardBoardRev() uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.stewardBoard.rev
}

func (s *chatState) stewardBoardGroupsCached() stewardGroups {
	if s == nil {
		return stewardGroups{}
	}
	minute := time.Now().Truncate(time.Minute)
	s.mu.Lock()
	defer s.mu.Unlock()
	b := &s.stewardBoard
	if !b.groupsValid || b.groupsRev != b.rev || !b.groupsMinute.Equal(minute) {
		b.groups = stewardBoardGroups(b.tasks, minute)
		b.groupsRev = b.rev
		b.groupsMinute = minute
		b.groupsValid = true
		stewardBoardGroupsBuildCount.Add(1)
	}
	return b.groups
}

func stopStewardBoardWatch(s *chatState) {
	s.mu.Lock()
	b := &s.stewardBoard
	b.active = false
	b.generation++
	b.loading, b.pending = false, false
	b.tasks = nil
	b.detailTaskID = ""
	b.rev++
	stop := b.stop
	b.stop = nil
	s.mu.Unlock()
	if stop != nil {
		stop()
	}
}

func (s *chatState) syncStewardBoard(active bool) {
	if !active || s.client == nil {
		s.mu.Lock()
		wasActive := s.stewardBoard.active
		s.stewardBoard.detailTaskID = ""
		s.mu.Unlock()
		if wasActive {
			stopStewardBoardWatch(s)
		}
		return
	}
	s.mu.Lock()
	b := &s.stewardBoard
	if b.active || s.closed {
		s.mu.Unlock()
		return
	}
	b.active = true
	b.generation++
	generation := b.generation
	s.mu.Unlock()
	stop := s.client.WatchKanban(func() { s.loadStewardBoard(generation) })
	s.mu.Lock()
	if b.active && b.generation == generation && !s.closed {
		b.stop = stop
		stop = nil
	}
	s.mu.Unlock()
	if stop != nil {
		stop()
		return
	}
	s.loadStewardBoard(generation)
}

func (s *chatState) loadStewardBoard(generation uint64) {
	s.mu.Lock()
	b := &s.stewardBoard
	if !b.active || b.generation != generation || s.closed {
		s.mu.Unlock()
		return
	}
	if b.loading {
		b.pending = true
		s.mu.Unlock()
		return
	}
	b.loading = true
	s.mu.Unlock()
	go func() {
		board, err := s.client.KanbanBoard(context.Background(), "")
		s.mu.Lock()
		if !b.active || b.generation != generation || s.closed {
			s.mu.Unlock()
			return
		}
		b.loading = false
		pending := b.pending
		b.pending = false
		if err == nil {
			b.tasks = board.Tasks
			b.rev++
		}
		s.mu.Unlock()
		s.invalidate()
		if pending {
			s.loadStewardBoard(generation)
		}
	}()
}

func stewardBoardSignal(task KanbanTask, group int) string {
	if group == 2 {
		return ""
	}
	if group == 1 {
		return strings.TrimSpace(task.LastActivity)
	}
	switch task.Status {
	case "failed":
		if reason := strings.TrimSpace(strings.SplitN(task.LastFailureReason, "\n", 2)[0]); reason != "" {
			return reason
		}
		return taskStatusLabel("failed")
	case "needs_approval":
		return taskStatusLabel("needs_approval")
	case "review":
		return taskStatusLabel("review")
	case "rejected":
		return taskStatusLabel("rejected")
	default:
		return kanbanColumnLabel("needs_you")
	}
}

func renderStewardBoard(s *chatState, groups stewardGroups) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Column().Key("steward-board").Style(ui.Style{Width: style.Px(stewardBoardWidth), Height: style.Fill, NoShrink: true, Borders: style.Pad(
		0, 0, 0, 1), BorderColor: ThemeBorder()}).Transition(motionSidePanel(false)).Children(func() {
		renderStewardBoardList(s, groups)
	})
}

func renderStewardBoardList(s *chatState, groups stewardGroups) {
	ui.ScrollView().Key("steward-board-scroll").Style(ui.Style{Width: style.Fill, Grow: 1}).Children(func() {
		ui.Column().Key("steward-board-groups").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space2), Gap: Space3}).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for group, tasks := range groups {
				if len(tasks) == 0 {
					continue
				}
				name := [...]string{
					locale.T("tlStewardGroupNeedsYou"),
					locale.T("tlStewardGroupInProgress"),
					locale.T("tlStewardGroupDone"),
				}[group]
				ui.Column().Key("steward-board-group-" + strconv.Itoa(group)).Style(ui.Style{Width: style.Fill}).Children(func() {
					header := ui.Row().Key("steward-board-title-" + strconv.Itoa(group)).Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2, Padding: style.Pad(Space2, Space2)})
					var chevronRotation float32
					if group == 2 {
						// TODO(mygo 1.0): .Cursor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
						// TODO(mygo 1.0): .Radius is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						header.Radius(RadiusSM).Focusable().KeepFocus().Label(name).Cursor(style.CursorPointer)
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if header.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							header.Background(ThemeHover())
						}
						focusRing(header)
						// TODO(mygo 1.0): this handler changes s.stewardBoard.doneOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						header.OnClick(func() {
							s.stewardBoard.doneOpen = !s.stewardBoard.doneOpen
						})
						header.Expanded(s.stewardBoard.doneOpen)
						chevronTarget := float32(0)
						if s.stewardBoard.doneOpen {
							chevronTarget = 90
						}
						// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
						chevronRotation = header.AnimateTo("steward-board-done-chevron", chevronTarget, ui.Animation{Duration: animateDuration(motionUnfold), Ease: motionEaseStandard})
					}
					header.Children(func() {
						if group == 2 {
							// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
							ui.Icon(IconChevronRight()).Style(ui.Style{Width: 11, Height: 11, TextColor: ThemeSecondaryText()}).Rotate(chevronRotation)
						}
						ui.Text(name).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						rollingNumber("steward-board-count-"+strconv.Itoa(group), len(tasks))
					})
					renderTasks := func() {
						for _, task := range tasks {
							task := task
							// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
							row := ui.Column().Key("steward-board-task-" + task.ID).Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Padding: style.Pad(Space2, Space2), Gap: Space1, Radius: RadiusSM, Cursor: style.CursorPointer}).Focusable().KeepFocus().Label(task.Title).Transition(motionListItem())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if row.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								row.Background(ThemeHover())
							}
							focusRing(row)
							// TODO(mygo 1.0): this handler changes s.stewardBoard.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
							row.OnClick(func() {
								stewardTaskOpen(s, task)
								s.stewardBoard.open = false
							})
							row.Children(func() {
								ui.Row().Key("steward-board-task-title-" + task.ID).Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Align: style.Center, Gap: Space2}).Children(func() {
									if stewardTaskUnread(s, task) {
										ui.Box().Key("steward-board-unread-" + task.ID).Style(ui.Style{Width: style.Px(Space1), Height: style.Px(Space1), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true})
									}
									ui.Box().Key("steward-board-dot-" + task.ID).Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: kanbanStatusColor(kanbanDisplayColumn(task)), NoShrink: true})
									// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									titleText := ui.Text(task.Title).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}).Shrink(1)
									if titleText.Truncated() {
										titleText.Tooltip(task.Title)
									}
								})
								if signal := stewardBoardSignal(task, group); signal != "" {
									signalText := ui.Text(signal).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: style.Fill, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"})
									if signalText.Truncated() {
										signalText.Tooltip(signal)
									}
								}
							})
						}
					}
					if group == 2 {
						motionUnfoldBody("steward-board-done-body", s.stewardBoard.doneOpen, renderTasks)
					} else {
						renderTasks()
					}
				})
			}
		})
	})
}

func renderStewardBoardBadge(s *chatState) {
	groups := s.stewardBoardGroupsCached()
	if stewardBoardCount(groups) == 0 {
		return
	}
	count := len(groups[0]) + len(groups[1])
	label := locale.T("tlStewardTasks")
	if count > 0 {
		label = locale.T("tlStewardTasksCount", "count", count)
	}
	btn := ui.ButtonBase().Key("steward-board-badge").Label(label).Style(ui.Style{Padding: style.Pad(Space1, Space2), Radius: RadiusSM}).OnClick(func() { s.stewardBoard.open = !s.stewardBoard.open })
	focusRing(btn)
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(scale, scale)
	btn.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if count > 0 {
			rollingNumber("steward-board-badge-count", count)
		} else {
			ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
		}
	})
	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(btn, &s.stewardBoard.open, nil, func() {
		popoverCard(ui.Column().Key("steward-board-popover-card")).Style(ui.Style{Width: style.Px(stewardBoardWidth), MaxHeight: 480}).Children(func() {
			renderStewardBoardList(s, groups)
		})
	})
}

func openStewardTaskDetail(s *chatState, task KanbanTask) {
	if s == nil || task.ID == "" {
		return
	}
	if ks := getKanbanState(s); ks != nil {
		kanbanMu.Lock()
		updated := false
		for i := range ks.board.Tasks {
			if ks.board.Tasks[i].ID == task.ID {
				ks.board.Tasks[i] = task
				updated = true
				break
			}
		}
		if !updated {
			ks.board.Tasks = append(ks.board.Tasks, task)
		}
		kanbanMu.Unlock()
	}
	s.mu.Lock()
	s.stewardBoard.detailTaskID = task.ID
	s.stewardBoard.open = false
	s.mu.Unlock()
	s.openTaskDetail(task)
}

func renderStewardTaskDetailSheet(s *chatState) {
	if s == nil || s.tasksWindowView != "" {
		return
	}
	s.mu.Lock()
	detailTaskID := s.stewardBoard.detailTaskID
	s.mu.Unlock()
	if detailTaskID == "" {
		return
	}
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	ksDetailTaskID := ks.detailTaskID
	kanbanMu.Unlock()
	if ksDetailTaskID == "" {
		return
	}
	renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
		SheetKey: "steward-task-detail-sheet",
		OnClose:  s.closeTaskDetail,
		Content:  func() { renderTaskDetailContent(s, ks) },
	})
}
