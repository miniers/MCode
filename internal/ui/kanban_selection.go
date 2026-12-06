package mcodeui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type kanbanBatchFailure struct{ Title, Reason string }
type kanbanBatchState struct {
	running       bool
	cancel        context.CancelFunc
	failures      []kanbanBatchFailure
	expanded      bool
	confirmDelete int
}

var kanbanBatchMu sync.Mutex
var kanbanBatchStates = make(map[*chatState]*kanbanBatchState)

// 不要在持有 kanbanMu 时获取 kanbanBatchMu；项目切换和关闭钩子会在释放 kanbanMu 后调用此函数。
func kanbanBatchCancel(s *chatState) {
	kanbanBatchMu.Lock()
	st := kanbanBatchStates[s]
	var cancel context.CancelFunc
	if st != nil {
		cancel = st.cancel
	}
	delete(kanbanBatchStates, s)
	kanbanBatchMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

func kanbanBatchEligible(s *chatState, tasks []KanbanTask) (moveable, deletable []KanbanTask) {
	if s == nil {
		return
	}
	ks := getKanbanState(s)
	_, canDelete := s.kanbanEditClient()
	for _, task := range tasks {
		busy := kanbanTaskBusy(ks, task.ID)
		if kanbanActions(task, busy).targets["todo"] != "" {
			moveable = append(moveable, task)
		}
		if canDelete && task.Status != "in_progress" && !busy {
			deletable = append(deletable, task)
		}
	}
	return
}

func kanbanBatchRun(s *chatState, kind string, tasks []KanbanTask) {
	if s == nil || len(tasks) == 0 {
		return
	}
	kanbanBatchMu.Lock()
	st := kanbanBatchStates[s]
	if st == nil {
		st = &kanbanBatchState{}
		kanbanBatchStates[s] = st
	}
	if st.running {
		kanbanBatchMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.running, st.cancel, st.failures = true, cancel, nil
	kanbanBatchMu.Unlock()
	go func() {
		failures := make([]kanbanBatchFailure, 0)
		for _, task := range tasks {
			if ctx.Err() != nil {
				break
			}
			itemCtx, itemCancel := context.WithTimeout(ctx, 10*time.Second)
			var err error
			switch kind {
			case "todo":
				_, err = s.client.MoveTask(itemCtx, task.ID, "todo", task.Revision)
			case "delete":
				client, ok := s.kanbanEditClient()
				if !ok {
					err = fmt.Errorf("%s", locale.T("swmKanbanErrDeleteUnavailable"))
				} else {
					err = client.DeleteTask(itemCtx, task.ID, task.Revision)
				}
			default:
				err = fmt.Errorf("%s", locale.T("swmKanbanErrUnknownBatch"))
			}
			itemCancel()
			if ctx.Err() != nil {
				break
			}
			if err != nil {
				failures = append(failures, kanbanBatchFailure{Title: task.Title, Reason: err.Error()})
				continue
			}
			kanbanKeyboardMu.Lock()
			if keyboard := kanbanKeyboardStates[s]; keyboard != nil {
				delete(keyboard.selected, task.ID)
			}
			kanbanKeyboardMu.Unlock()
		}
		kanbanBatchMu.Lock()
		if kanbanBatchStates[s] == st {
			st.running, st.cancel = false, nil
			st.failures = failures
		}
		kanbanBatchMu.Unlock()
		if ctx.Err() != nil {
			return
		}
		s.refreshKanban()
		s.invalidateKanban()
	}()
}

func renderKanbanSelectionBar(s *chatState, ks *kanbanState) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	type kanbanSelectionSnap struct {
		total         int
		moveable      []KanbanTask
		deletable     []KanbanTask
		running       bool
		failed        int
		expanded      bool
		confirmDelete int
		failures      []kanbanBatchFailure
	}
	type selectionButtonsKey struct {
		total, moveable, deletable, failed int
	}
	snapMemo := ui.NewMemoFunc(func() kanbanSelectionSnap {
		kanbanStateSignal(s).Get()
		kanbanKeyboardMu.Lock()
		var tasks []KanbanTask
		if keyboard := kanbanKeyboardStates[s]; keyboard != nil {
			for _, task := range keyboard.tasks {
				if keyboard.selected[task.ID] {
					tasks = append(tasks, task)
				}
			}
		}
		kanbanKeyboardMu.Unlock()
		if len(tasks) == 0 {
			return kanbanSelectionSnap{}
		}
		moveable, deletable := kanbanBatchEligible(s, tasks)
		kanbanBatchMu.Lock()
		st := kanbanBatchStates[s]
		if st == nil {
			st = &kanbanBatchState{}
			kanbanBatchStates[s] = st
		}
		running, failed, expanded := st.running, len(st.failures), st.expanded
		confirmDelete := st.confirmDelete
		failures := append([]kanbanBatchFailure(nil), st.failures...)
		kanbanBatchMu.Unlock()
		return kanbanSelectionSnap{
			total:         len(tasks),
			moveable:      moveable,
			deletable:     deletable,
			running:       running,
			failed:        failed,
			expanded:      expanded,
			confirmDelete: confirmDelete,
			failures:      failures,
		}
	}, func(a, b kanbanSelectionSnap) bool {
		if a.total != b.total || len(a.moveable) != len(b.moveable) || len(a.deletable) != len(b.deletable) ||
			a.running != b.running || a.failed != b.failed || a.expanded != b.expanded ||
			a.confirmDelete != b.confirmDelete || len(a.failures) != len(b.failures) {
			return false
		}
		for i := range a.moveable {
			if a.moveable[i].ID != b.moveable[i].ID || a.moveable[i].Revision != b.moveable[i].Revision {
				return false
			}
		}
		for i := range a.deletable {
			if a.deletable[i].ID != b.deletable[i].ID || a.deletable[i].Revision != b.deletable[i].Revision {
				return false
			}
		}
		for i := range a.failures {
			if a.failures[i] != b.failures[i] {
				return false
			}
		}
		return true
	})

	ui.Show(func() bool {
		return snapMemo.Get().total > 0
	}, func() {
		ui.Column().Key("kanban-selection-wrap").Style(style.Width(style.Fill), style.Gap(Space2), motionDialog()).Children(func() {
			ui.Row().Key("kanban-selection-bar").Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.Padding(Space3, Space4), style.Radius(RadiusMD), style.Background(ThemeHover()), style.Align(style.Center), style.Gap(Space3))
			})).Children(func() {
				ui.Text(func() string {
					return locale.T("swmKanbanSelectedCount", "count", snapMemo.Get().total)
				}).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.NoShrink(true))
				}))
				ui.DynamicOn(func() selectionButtonsKey {
					snap := snapMemo.Get()
					return selectionButtonsKey{
						total:     snap.total,
						moveable:  len(snap.moveable),
						deletable: len(snap.deletable),
						failed:    snap.failed,
					}
				}, func(k selectionButtonsKey) {
					Button(ButtonOpts{
						Text:     locale.T("swmKanbanMoveToTodoCount", "ready", k.moveable, "total", k.total),
						Label:    locale.T("swmKanbanMoveToTodoA11y"),
						Loading:  func() bool { return snapMemo.Get().running },
						Disabled: func() bool { return snapMemo.Get().running || k.moveable == 0 },
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						OnClick:  func() { kanbanBatchRun(s, "todo", snapMemo.Peek().moveable) },
					})
					Button(ButtonOpts{
						Text:     locale.T("swmKanbanDeleteCount", "ready", k.deletable, "total", k.total),
						Label:    "kanban-selection-delete",
						Loading:  func() bool { return snapMemo.Get().running },
						Disabled: func() bool { return snapMemo.Get().running || k.deletable == 0 },
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						OnClick: func() {
							kanbanBatchMu.Lock()
							if st := kanbanBatchStates[s]; st != nil {
								st.confirmDelete = k.deletable
							}
							kanbanBatchMu.Unlock()
							s.invalidateKanban()
						},
					})
					clearSel := locale.T("swmKanbanClearSelection")
					Button(ButtonOpts{
						Text:     clearSel,
						Label:    clearSel,
						Disabled: func() bool { return snapMemo.Get().running },
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						OnClick:  func() { kanbanKeyboardClearSelection(s); s.invalidateKanban() },
					})
					if k.failed > 0 {
						Button(ButtonOpts{Text: locale.T("swmKanbanBatchFailedCount", "count", k.failed), OnClick: func() {
							kanbanBatchMu.Lock()
							if st := kanbanBatchStates[s]; st != nil {
								st.expanded = !st.expanded
							}
							kanbanBatchMu.Unlock()
							s.invalidateKanban()
						}, Variant: ButtonGhost, Size: ControlSM})
					}
				})
			})
			ui.Show(func() bool {
				return snapMemo.Get().expanded
			}, func() {
				type indexedFailure struct {
					index   int
					failure kanbanBatchFailure
				}
				ui.For(func() []indexedFailure {
					failures := snapMemo.Get().failures
					out := make([]indexedFailure, len(failures))
					for i, f := range failures {
						out[i] = indexedFailure{index: i, failure: f}
					}
					return out
				}, func(item indexedFailure) int {
					return item.index
				}, func(item indexedFailure) {
					ui.Text(item.failure.Title + "：" + item.failure.Reason).Key(fmt.Sprintf("kanban-selection-failure-%d", item.index)).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
					}))
				})
			})
		})
		ui.DynamicOn(func() int {
			return snapMemo.Get().confirmDelete
		}, func(confirmDelete int) {
			if confirmDelete <= 0 {
				return
			}
			confirmOpen := ui.NewSignal(true)
			RenderConfirmDialog(ConfirmDialog{
				Key:          "kanban-batch-delete",
				Open:         confirmOpen,
				Tone:         ConfirmDanger,
				Title:        locale.T("swmKanbanBatchDeleteTitle", "count", confirmDelete),
				ConfirmLabel: locale.T("commonDelete"),
				ConfirmA11y:  "confirm-kanban-batch-delete-confirm",
				CancelLabel:  locale.T("commonCancel"),
				CancelA11y:   "confirm-kanban-batch-delete-cancel",
				OnConfirm: func() {
					confirmOpen.Set(false)
					kanbanBatchMu.Lock()
					if st := kanbanBatchStates[s]; st != nil {
						st.confirmDelete = 0
					}
					kanbanBatchMu.Unlock()
					kanbanBatchRun(s, "delete", snapMemo.Peek().deletable)
				},
				OnCancel: func() {
					confirmOpen.Set(false)
					kanbanBatchMu.Lock()
					if st := kanbanBatchStates[s]; st != nil {
						st.confirmDelete = 0
					}
					kanbanBatchMu.Unlock()
					s.invalidateKanban()
				},
			})
		})
	})
}
