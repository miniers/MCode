package mcodeui

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type stewardResult struct {
	Task    string `json:"task"`
	Thread  string `json:"thread"`
	Title   string `json:"title"`
	Summary string `json:"summary"`
	Status  string `json:"status"`
	Owner   bool   `json:"owner,omitempty"`
}

// stewardTaskSnapshot 是任务页信息带所需的最小看板快照。
type stewardTaskSnapshot struct {
	ID            string
	Status        string
	Column        string
	Revision      int
	ResultSummary string
	WaitKind      string
	WakeAt        string
}

func parseStewardResult(text string) (stewardResult, bool) {
	var result stewardResult
	if err := json.Unmarshal([]byte(text), &result); err != nil {
		return stewardResult{}, false
	}
	if result.Task == "" || result.Title == "" || (result.Status != "done" && result.Status != "failed") {
		return stewardResult{}, false
	}
	return result, true
}

func renderStewardResult(s *chatState, m Message, liveID, lastLiveID string, isLastAssistant, hasUsage bool, turnUsage TokenUsage, turnDur time.Duration, suppressTurnEnd bool) ui.Element {
	if m.Role == "system" {
		return renderSystemMessage(s, m)
	}
	result, ok := parseStewardResult(m.Text)
	if !ok {
		return renderAssistantMessage(s, m, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
	}

	text := result.Title + "：" + result.Summary
	if result.Status == "failed" {
		text = locale.T("tlStewardTaskFailed", "title", result.Title, "summary", result.Summary)
	} else if result.Owner {
		text = result.Summary
	}
	m.Text = text
	return ui.Column().Key("steward-result-" + m.ID).
		Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center}).
		Children(func() {
			renderAssistantMessage(s, m, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if result.Thread != "" {
				ui.Row().Key("steward-result-actions-" + m.ID).Style(ui.Style{Margin: style.Pad(Space0, 0, 0, 0)}).Children(func() {
					if result.Owner {
						task := KanbanTask{ID: result.Task, ThreadID: result.Thread, Title: result.Title, Status: result.Status, ResultSummary: result.Summary}
						if live, ok := s.stewardBoardTaskByID(result.Task); ok {
							task.Status, task.Column = live.Status, live.Column
						}
						renderStewardTaskChip(s, "steward-result-open-"+m.ID, task)
					} else {
						// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
						Button(ButtonOpts{
							Text:    locale.T("tlStewardOpenTask"),
							Variant: ButtonSecondary,
							Size:    ControlMD,
							OnClick: func() {
								if result.Task != "" {
									markStewardTaskSeenByID(s, result.Task)
									openStewardTaskDetail(s, KanbanTask{ID: result.Task, Title: result.Title, ThreadID: result.Thread, Status: result.Status, ResultSummary: result.Summary})
									return
								}
								openStewardTask(s, result)
							},
						})
					}
				})
			}
		})
}

func openStewardTask(s *chatState, result stewardResult) {
	if s == nil || result.Thread == "" || result.Task == "" {
		return
	}
	markStewardTaskSeenByID(s, result.Task)
	var revision int
	if live, ok := s.stewardBoardTaskByID(result.Task); ok {
		revision = live.Revision
	}
	s.mu.Lock()
	s.stewardTaskThreadID = result.Thread
	s.stewardTask = stewardTaskSnapshot{ID: result.Task, Status: result.Status, Revision: revision, ResultSummary: result.Summary}
	s.stewardTaskCancelID = ""
	s.mu.Unlock()
	s.selectThread(result.Thread)
}

// stopStewardTaskWatchLocked 调用方必须持有 s.mu。
func stopStewardTaskWatchLocked(s *chatState) {
	s.stewardTaskLoadSeq++
	s.stewardTaskCancelID = ""
	if s.stewardTaskWatchStop != nil {
		s.stewardTaskWatchStop()
		s.stewardTaskWatchStop = nil
	}
}

func stopStewardTaskWatch(s *chatState) {
	s.mu.Lock()
	stopStewardTaskWatchLocked(s)
	s.mu.Unlock()
}

func loadStewardTaskForThread(s *chatState, threadID string) {
	s.mu.Lock()
	if s.closed || s.selectedThreadID != threadID {
		s.mu.Unlock()
		return
	}
	s.stewardTaskLoadSeq++
	seq := s.stewardTaskLoadSeq
	s.mu.Unlock()
	go func() {
		board, err := s.client.KanbanBoard(context.Background(), "")
		if err != nil {
			return
		}
		for _, task := range board.Tasks {
			if task.ThreadID != threadID {
				continue
			}
			s.mu.Lock()
			started := false
			if !s.closed && s.selectedThreadID == threadID && s.stewardTaskLoadSeq == seq {
				if s.stewardTask.ID != task.ID {
					s.stewardTaskCancelID = ""
				}
				s.stewardTaskThreadID = threadID
				s.stewardTask = stewardTaskSnapshot{
					ID:            task.ID,
					Status:        task.Status,
					Column:        task.Column,
					Revision:      task.Revision,
					ResultSummary: task.ResultSummary,
					WaitKind:      task.WaitKind,
					WakeAt:        task.WakeAt,
				}
				if s.stewardTaskWatchStop == nil {
					s.stewardTaskWatchStop = s.client.WatchKanban(func() {
						s.mu.Lock()
						showing := !s.closed && s.selectedThreadID == threadID && s.stewardTaskThreadID == threadID
						s.mu.Unlock()
						if showing {
							loadStewardTaskForThread(s, threadID)
						}
					})
					started = true
				}
			}
			s.mu.Unlock()
			s.invalidate()
			if started {
				// 补拉订阅建立前可能发生的变更。
				loadStewardTaskForThread(s, threadID)
			}
			return
		}
		s.mu.Lock()
		if !s.closed && s.selectedThreadID == threadID && s.stewardTaskLoadSeq == seq && s.stewardTaskThreadID == threadID {
			s.stewardTaskThreadID = ""
			s.stewardTask = stewardTaskSnapshot{}
			s.stewardTaskCancelID = ""
			stopStewardTaskWatchLocked(s)
		}
		s.mu.Unlock()
		s.invalidate()
	}()
}

func (s *chatState) stewardTaskRevision(snapshot stewardTaskSnapshot) int {
	if snapshot.Revision != 0 {
		return snapshot.Revision
	}
	if live, ok := s.stewardBoardTaskByID(snapshot.ID); ok && live.Revision != 0 {
		return live.Revision
	}
	if ks := getKanbanState(s); ks != nil {
		kanbanMu.Lock()
		for _, task := range ks.board.Tasks {
			if task.ID == snapshot.ID && task.Revision != 0 {
				kanbanMu.Unlock()
				return task.Revision
			}
		}
		kanbanMu.Unlock()
	}
	return 0
}

func renderStewardTaskBand(s *chatState, selectedID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if selectedID == "" || selectedID != s.stewardTaskThreadID {
		s.mu.Unlock()
		return
	}
	snapshot := s.stewardTask
	cancelOpen := s.stewardTaskCancelID == snapshot.ID
	s.mu.Unlock()

	task := KanbanTask{ID: snapshot.ID, Status: snapshot.Status, Column: snapshot.Column}
	if task.Status == "needs_approval" && task.Column == "" {
		task.Column = "needs_you"
	}
	label := kanbanStatusBadge(task)
	if label == "" {
		label = locale.T("tlStewardUnknownStatus")
	}
	reason := strings.TrimSpace(snapshot.ResultSummary)
	if snapshot.Status == "waiting" {
		if reason == "" {
			switch snapshot.WaitKind {
			case "human":
				reason = locale.T("tlStewardWaitHuman")
			case "machine":
				reason = locale.T("tlStewardWaitMachine")
			case "children":
				reason = locale.T("tlStewardWaitChildren")
			default:
				reason = locale.T("tlStewardWaiting")
			}
		}
		if at := stewardWakeLocalTime(snapshot.WakeAt); at != "" {
			reason += " · " + at
		}
	}
	canCancel := kanbanTaskCanCancel(snapshot.Status)
	var busy bool
	if ks := getKanbanState(s); ks != nil {
		busy = kanbanTaskBusy(ks, snapshot.ID)
	}
	band := ui.Row().Key("steward-task-band-" + snapshot.ID).
		Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center, Align: style.Center, Gap: Space3, Padding: style.Pad(
			Space2, Space3), Radius: RadiusSM, Background: ThemeHover()})
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	alpha := band.AnimateTo("enter", 1, ui.Animation{Duration: animateDuration(DurBase), Ease: motionEaseStandard})
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	band.Opacity(alpha).Children(func() {
		kanbanToneBadge("steward-task-status-"+snapshot.ID, label, kanbanStatusColor(snapshot.Status))
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if reason != "" {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			reasonText := ui.Text(reason).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…", FontSize: scaledFont(TypeBody), TextColor: ThemeSecondaryText()}).Shrink(1)

			if reasonText.Truncated() {
				reasonText.Tooltip(reason)
			}
		} else if canCancel {
			ui.Box().Key("steward-task-band-spacer-" + snapshot.ID).Style(ui.Style{Grow: 1})
		}
		if canCancel {
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{
				Text:     locale.T("tlStewardCancelTask"),
				Variant:  ButtonSecondary,
				Size:     ControlSM,
				Disabled: busy,
				OnClick: func() {
					s.mu.Lock()
					s.stewardTaskCancelID = snapshot.ID
					s.mu.Unlock()
					s.invalidate()
				},
			})
		}
	})
	renderCancelTaskConfirmDialog("steward-task-cancel-dialog-"+snapshot.ID, cancelOpen && canCancel, busy,
		func() {
			s.mu.Lock()
			s.stewardTaskCancelID = ""
			s.mu.Unlock()
			s.cancelKanbanTask(snapshot.ID, s.stewardTaskRevision(snapshot))
		},
		func() {
			s.mu.Lock()
			s.stewardTaskCancelID = ""
			s.mu.Unlock()
			s.invalidate()
		},
	)
}

func stewardWakeLocalTime(value string) string {
	if value == "" {
		return ""
	}
	at, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return ""
	}
	return at.Local().Format("2006-01-02 15:04")
}
