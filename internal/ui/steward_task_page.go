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
	if s != nil {
		s.bindUIContext(ui.Current())
	}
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
	return ui.Column().Key("steward-result-"+m.ID).
		Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.AlignSelf(style.Center)).
		Children(func() {
			renderAssistantMessage(s, m, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
			if result.Thread != "" {
				ui.Row().Key("steward-result-actions-" + m.ID).Style(style.Margin(Space0, 0, 0, 0)).Children(func() {
					if result.Owner {
						task := KanbanTask{ID: result.Task, ThreadID: result.Thread, Title: result.Title, Status: result.Status, ResultSummary: result.Summary, Origin: "owner"}
						if live, ok := s.stewardBoardTaskByID(result.Task); ok {
							task.Status, task.Column = live.Status, live.Column
						}
						renderStewardTaskChip(s, "steward-result-open-"+m.ID, task)
					} else {
						Button(ButtonOpts{
							Key:     "steward-result-open-btn-" + m.ID,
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
			invalidateStewardState(s)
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
		invalidateStewardState(s)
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
	s.bindUIContext(ui.Current())
	alpha := motionEnter(0)
	ui.Dynamic(func() {
		_ = stewardStateSignal(s).Get()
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
		busy := func() bool {
			_ = stewardStateSignal(s).Get()
			if ks := getKanbanState(s); ks != nil {
				return kanbanTaskBusy(ks, snapshot.ID)
			}
			return false
		}
		band := ui.Row().Key("steward-task-band-" + snapshot.ID).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)),
					style.AlignSelf(style.Center), style.Align(style.Center), style.Gap(Space3),
					style.Padding(Space2, Space3), style.Radius(RadiusSM),
					style.Background(ThemeHover()), style.Opacity(alpha.Get()),
				)
			}))
		band.Children(func() {
			kanbanToneBadge("steward-task-status-"+snapshot.ID, label, kanbanStatusColor(snapshot.Status))
			if reason != "" {
				ui.Text(reason).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
				})).TooltipTruncated()
			} else if canCancel {
				ui.Box().Key("steward-task-band-spacer-" + snapshot.ID).Style(style.Grow(1))
			}
			if canCancel {
				Button(ButtonOpts{
					Key:      "steward-task-cancel-btn-" + snapshot.ID,
					Text:     locale.T("tlStewardCancelTask"),
					Variant:  ButtonSecondary,
					Size:     ControlSM,
					Disabled: busy,
					OnClick: func() {
						s.mu.Lock()
						s.stewardTaskCancelID = snapshot.ID
						s.mu.Unlock()
						invalidateStewardState(s)
					},
				})
			}
		})
		renderCancelTaskConfirmDialog("steward-task-cancel-dialog-"+snapshot.ID, ui.NewSignal(cancelOpen && canCancel), busy(),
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
				invalidateStewardState(s)
			},
		)
	})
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
