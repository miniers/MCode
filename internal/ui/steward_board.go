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
	publishHeaderSteward(s)
	if stop != nil {
		stop()
	}
	s.publishTimeline()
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
		publishHeaderSteward(s)
		if err == nil {
			s.publishTimeline()
		}
		invalidateStewardState(s)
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
	if s != nil {
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	ui.Column().Key("steward-board").Style(func() ui.Style {
		return ui.Style{Width: style.Px(stewardBoardWidth), Height: style.Fill, NoShrink: true, Borders: style.Pad(0, 0, 0, 1), BorderColor: ThemeBorder()}.With(motionSidePanel(false))
	}).Children(func() {
		renderStewardBoardList(s, groups)
	})
}

func renderStewardBoardList(s *chatState, groups stewardGroups) {
	doneOpenSig := ui.NewSignal(false)
	if s != nil {
		s.mu.Lock()
		doneOpenSig.Set(s.stewardBoard.doneOpen)
		s.mu.Unlock()
		ui.Watch(func() bool {
			_ = stewardStateSignal(s).Get()
			s.mu.Lock()
			v := s.stewardBoard.doneOpen
			s.mu.Unlock()
			return v
		}, func(v, _ bool) {
			doneOpenSig.Set(v)
		})
	}
	ui.ScrollView().Key("steward-board-scroll").Style(ui.Style{Width: style.Fill, Grow: 1}).Children(func() {
		ui.Column().Key("steward-board-groups").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space2), Gap: Space3}).Children(func() {
			for group, tasks := range groups {
				group, tasks := group, tasks
				if len(tasks) == 0 {
					continue
				}
				name := [...]string{
					locale.T("tlStewardGroupNeedsYou"),
					locale.T("tlStewardGroupInProgress"),
					locale.T("tlStewardGroupDone"),
				}[group]
				ui.Column().Key("steward-board-group-" + strconv.Itoa(group)).Style(ui.Style{Width: style.Fill}).Children(func() {
					header := ui.Row().Key("steward-board-title-" + strconv.Itoa(group))
					var chevron *ui.Animated
					if group == 2 {
						header.Style(func() ui.Style {
							return ui.Style{
								Width: style.Fill, Align: style.Center, Gap: Space2, Padding: style.Pad(Space2, Space2),
								Radius: RadiusSM, Cursor: style.CursorPointer,
								Hover: &ui.Style{Background: ThemeHover()},
							}
						}).Focusable().Label(name).Expanded(doneOpenSig.Get)
						focusRing(header)
						header.OnClick(func() {
							next := !doneOpenSig.Peek()
							if s != nil {
								s.mu.Lock()
								s.stewardBoard.doneOpen = next
								s.mu.Unlock()
							}
							doneOpenSig.Set(next)
							if s != nil {
								invalidateStewardState(s)
							}
						})
						chevron = motionAnimateTo(func() float32 {
							if doneOpenSig.Get() {
								return 90
							}
							return 0
						}, motionUnfold, motionEaseStandard)
					} else {
						header.Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2, Padding: style.Pad(Space2, Space2)})
					}
					header.Children(func() {
						if group == 2 {
							ui.Icon(IconChevronRight()).Style(func() ui.Style {
								return ui.Style{Width: 11, Height: 11, TextColor: ThemeSecondaryText(), Pose: style.Pose{Rotate: chevron.Get()}}
							})
						}
						ui.Text(name).Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()}
						})
						rollingNumber("steward-board-count-"+strconv.Itoa(group), func() int { return len(tasks) })
					})
					renderTasks := func() {
						for _, task := range tasks {
							task := task
							row := ui.Column().Key("steward-board-task-" + task.ID).Style(func() ui.Style {
								return ui.Style{
									Width: style.Fill, MinWidth: style.Px(0), Padding: style.Pad(Space2, Space2),
									Gap: Space1, Radius: RadiusSM, Cursor: style.CursorPointer,
									Hover: &ui.Style{Background: ThemeHover()},
								}.With(motionListItem())
							}).Focusable().Label(task.Title)
							focusRing(row)
							row.OnClick(func() {
								stewardTaskOpen(s, task)
								if s != nil {
									s.mu.Lock()
									s.stewardBoard.open = false
									s.mu.Unlock()
									invalidateStewardState(s)
								}
							})
							row.Children(func() {
								ui.Row().Key("steward-board-task-title-" + task.ID).Style(ui.Style{Width: style.Fill, MinWidth: style.Px(0), Align: style.Center, Gap: Space2}).Children(func() {
									ui.Show(func() bool { _ = stewardStateSignal(s).Get(); return stewardTaskUnread(s, task) }, func() {
										ui.Box().Key("steward-board-unread-" + task.ID).Style(func() ui.Style {
											return ui.Style{Width: style.Px(Space1), Height: style.Px(Space1), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true}
										})
									})
									ui.Box().Key("steward-board-dot-" + task.ID).Style(func() ui.Style {
										return ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: kanbanStatusColor(kanbanDisplayColumn(task)), NoShrink: true}
									})
									ui.Text(task.Title).Style(func() ui.Style {
										return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}
									}).TooltipTruncated()
								})
								if signal := stewardBoardSignal(task, group); signal != "" {
									ui.Text(signal).Style(func() ui.Style {
										return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: style.Fill, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}
									}).TooltipTruncated()
								}
							})
						}
					}
					if group == 2 {
						motionUnfoldBody("steward-board-done-body", doneOpenSig, renderTasks)
					} else {
						renderTasks()
					}
				})
			}
		})
	})
}

func renderStewardBoardBadge(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	initOpen := s.stewardBoard.open
	s.mu.Unlock()
	openSig := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		_ = stewardStateSignal(s).Get()
		s.mu.Lock()
		v := s.stewardBoard.open
		s.mu.Unlock()
		return v
	}, func(v, _ bool) {
		openSig.Set(v)
	})
	hasAny := func() bool {
		_ = stewardStateSignal(s).Get()
		return stewardBoardCount(s.stewardBoardGroupsCached()) > 0
	}
	count := func() int {
		_ = stewardStateSignal(s).Get()
		g := s.stewardBoardGroupsCached()
		return len(g[0]) + len(g[1])
	}
	ui.Show(hasAny, func() {
		btn := ui.ButtonBase().Key("steward-board-badge").
			Label(func() string {
				n := count()
				if n > 0 {
					return locale.T("tlStewardTasksCount", "count", n)
				}
				return locale.T("tlStewardTasks")
			}).
			Style(func() ui.Style {
				st := ui.Style{Padding: style.Pad(Space1, Space2), Radius: RadiusSM, Hover: &ui.Style{Background: ThemeHover()}}
				if !reduceMotion() {
					st = st.With(motionStyle(buttonMotionStyle))
					st.Pose = style.Pose{Scale: 1}
					st.Pressed = &ui.Style{Pose: style.Pose{Scale: buttonPressScale}}
				}
				return st
			}).
			OnClick(func() {
				on := togglePopoverOpen(openSig)
				s.mu.Lock()
				s.stewardBoard.open = on
				s.mu.Unlock()
				invalidateStewardState(s)
			})
		focusRing(btn)
		btn.Children(func() {
			ui.Show(func() bool { return count() > 0 }, func() {
				rollingNumber("steward-board-badge-count", count)
			}, func() {
				ui.Icon(IconCheck()).Style(func() ui.Style {
					return ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()}
				})
			})
		})
		appPopover(btn, openSig, func() {
			s.mu.Lock()
			s.stewardBoard.open = false
			s.mu.Unlock()
			invalidateStewardState(s)
		}, func() {
			popoverCard(ui.Column().Key("steward-board-popover-card")).Style(ui.Style{Width: style.Px(stewardBoardWidth), MaxHeight: 480}).Children(func() {
				ui.Dynamic(func() {
					_ = stewardStateSignal(s).Get()
					renderStewardBoardList(s, s.stewardBoardGroupsCached())
				})
			})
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
