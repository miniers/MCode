package mcodeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

func (s *chatState) openTaskDetail(task KanbanTask) {
	s.openTaskDetailFromGoal(task, false)
}

func (s *chatState) openTaskDetailFromGoal(task KanbanTask, fromGoal bool) {
	ks := getKanbanState(s)
	kanbanMu.Lock()
	if fromGoal && ks.goalDetailOpen {
		ks.detailGoalID = ks.goalID
	} else {
		ks.detailGoalID = ""
		ks.goalDetailOpen = false
	}
	ks.detailMoreOpen = false
	ks.detailDeleteOpen = false
	ks.detailCancelOpen = false
	ks.detailFocusReturnID = ""
	ks.detailTab = "result"
	if task.Status == "review" || task.Column == "review" {
		ks.detailTab = "diff"
	}
	kanbanMu.Unlock()
	s.loadTaskDetail(task, true)
}

func (s *chatState) closeTaskDetail() {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	if ks.detailCancel != nil {
		ks.detailCancel()
		ks.detailCancel = nil
	}
	if !ks.goalDetailOpen {
		ks.detailFocusReturnID = ks.detailTaskID
	}
	ks.detailTaskID = ""
	ks.detailGoalID = ""
	ks.detailMoreOpen = false
	ks.detailDeleteOpen = false
	ks.detailCancelOpen = false
	ks.detailLoading = false
	ks.detailErr = ""
	ks.detailMessages = nil
	if ks.detailReview != nil {
		ks.detailReview.reset()
	}
	ks.detailFiles = nil
	ks.detailDiffErr = ""
	ks.detailFeedback = ""
	ks.detailConflict = false
	ks.detailLoadID++
	kanbanMu.Unlock()
	s.mu.Lock()
	s.stewardBoard.detailTaskID = ""
	s.mu.Unlock()
	modalDragReset(modalDragKanbanTaskDetail)
	s.invalidateKanban()
}

// renderTaskDetail 使用与宽屏详情栏相同的内容构建窄屏 sheet。
func renderTaskDetail(s *chatState, ks *kanbanState) {
	renderTaskDetailDrawerSheet(taskDetailDrawerSheetOpts{
		SheetKey: "kanban-detail-sheet",
		OnClose:  s.closeTaskDetail,
		Content:  func() { renderTaskDetailContent(s, ks) },
	})
}

func kanbanDetailTaskSnapshot(s *chatState, ks *kanbanState) (taskID, threadID string, revision int, tab string, loading bool, detailErr, diffErr string, messages []Message, detailReview *changeReviewState, files []git.FileDiff, truncated, conflict, boardLoading bool, boardErr, goalBack string, tasks []KanbanTask, goals []KanbanGoal, task *KanbanTask) {
	kanbanMu.Lock()
	taskID, threadID, revision = ks.detailTaskID, ks.detailThreadID, ks.detailRevision
	tab, loading, detailErr, diffErr = ks.detailTab, ks.detailLoading, ks.detailErr, ks.detailDiffErr
	if ks.detailReview == nil {
		ks.detailReview = newChangeReviewState()
	}
	messages, detailReview, files, truncated = ks.detailMessages, ks.detailReview, ks.detailFiles, ks.detailDiffTruncated
	conflict, boardLoading, boardErr = ks.detailConflict, ks.loading, ks.err
	tasks, goals = ks.board.Tasks, ks.board.Goals
	goalBack = ks.detailGoalID
	kanbanMu.Unlock()
	for i := range tasks {
		if tasks[i].ID == taskID {
			t := tasks[i]
			task = &t
			break
		}
	}
	return
}

func renderTaskDetailContent(s *chatState, ks *kanbanState) {
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	kanbanMu.Lock()
	moreOpen := ui.NewSignal(ks.detailMoreOpen)
	deleteOpen := ui.NewSignal(ks.detailDeleteOpen)
	cancelOpen := ui.NewSignal(ks.detailCancelOpen)
	titleSig := ui.NewSignal(ks.detailEditTitle)
	notesSig := ui.NewSignal(ks.detailEditNotes)
	// 重建后的输入框必须先获得焦点，失焦时才提交。
	ks.detailEditHadFocus = false
	kanbanMu.Unlock()

	ui.Watch(moreOpen.Get, func(v, _ bool) {
		kanbanMu.Lock()
		ks.detailMoreOpen = v
		kanbanMu.Unlock()
	})
	ui.Watch(titleSig.Get, func(v, _ string) {
		kanbanMu.Lock()
		ks.detailEditTitle = v
		kanbanMu.Unlock()
	})
	ui.Watch(notesSig.Get, func(v, _ string) {
		kanbanMu.Lock()
		ks.detailEditNotes = v
		kanbanMu.Unlock()
	})

	type detailSync struct {
		more, del, cancel                bool
		editTitleActive, editNotesActive bool
		editTitle, editNotes             string
		needLoad                         bool
		task                             KanbanTask
	}
	ui.WatchFunc(func() detailSync {
		kanbanStateSignal(s).Get()
		taskID, threadID, revision, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
		kanbanMu.Lock()
		more, del, cancel := ks.detailMoreOpen, ks.detailDeleteOpen, ks.detailCancelOpen
		editField, editTaskID, editTitle, editNotes := ks.detailEditField, ks.detailEditTaskID, ks.detailEditTitle, ks.detailEditNotes
		kanbanMu.Unlock()
		out := detailSync{
			more:            more,
			del:             del,
			cancel:          cancel && task != nil && kanbanTaskCanCancel(task.Status),
			editTitleActive: editField == "title" && editTaskID == taskID,
			editNotesActive: editField == "notes" && editTaskID == taskID,
			editTitle:       editTitle,
			editNotes:       editNotes,
		}
		if task != nil && (task.ThreadID != threadID || task.Revision != revision) {
			out.needLoad = true
			out.task = *task
		}
		return out
	}, func(v, _ detailSync) {
		moreOpen.Set(v.more)
		deleteOpen.Set(v.del)
		cancelOpen.Set(v.cancel)
		if v.editTitleActive && titleSig.Peek() != v.editTitle {
			titleSig.Set(v.editTitle)
		}
		if v.editNotesActive && notesSig.Peek() != v.editNotes {
			notesSig.Set(v.editNotes)
		}
		if v.needLoad {
			s.loadTaskDetail(v.task, false)
		}
	}, nil)

	closeDetail := func() {
		kanbanMu.Lock()
		ks.goalDetailOpen = false
		kanbanMu.Unlock()
		s.closeTaskDetail()
	}
	openExecutionThread := func(target KanbanTask) {
		if target.ThreadID == "" {
			return
		}
		if s.tasksWindowView == "" {
			s.closeTaskDetail()
			if isStewardTaskOrigin(target.Origin) {
				openStewardTask(s, stewardResult{
					Task:    target.ID,
					Thread:  target.ThreadID,
					Status:  target.Status,
					Summary: target.ResultSummary,
				})
				return
			}
		}
		s.revealThread(target.ThreadID)
	}
	headerLeading := func(goalBack string, goals []KanbanGoal) func() {
		if goalBack == "" {
			return nil
		}
		label := locale.T("swmGoalBack")
		for _, goal := range goals {
			if goal.ID == goalBack {
				label = "← " + goal.Title
				break
			}
		}
		return func() {
			Button(ButtonOpts{Text: label, Label: locale.T("swmGoalBackA11y"), Variant: ButtonGhost, OnClick: s.closeTaskDetail})
		}
	}

	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
		return taskID != ""
	}, func() {
		ui.Column().Key("kanban-task-detail").Label("kanban-task-detail").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).
			Children(func() {
				ui.Show(func() bool {
					kanbanStateSignal(s).Get()
					_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
					return task == nil
				}, func() {
					ui.DynamicOn(func() string {
						kanbanStateSignal(s).Get()
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, goalBack, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						if task != nil {
							return ""
						}
						return "empty:" + goalBack
					}, func(key string) {
						if key == "" {
							return
						}
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, goalBack, _, goals, task := kanbanDetailTaskSnapshot(s, ks)
						if task != nil {
							return
						}
						renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
							Key:           "kanban-detail-empty-header",
							Leading:       headerLeading(goalBack, goals),
							FallbackTitle: locale.T("swmKanbanDetailTitle"),
							CloseKey:      "kanban-task-detail-close",
							CloseLabel:    "kanban-task-detail-close",
							CloseTooltip:  locale.T("swmKanbanDetailCloseA11y"),
							OnClose:       closeDetail,
						})
						ui.Column().Key("kanban-task-detail-empty-wrap").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space5)).Children(func() {
							renderTaskDetailDrawerEmpty("kanban-task-detail-empty", locale.T("swmKanbanDetailNotFound"))
						})
					})
				})

				ui.Show(func() bool {
					kanbanStateSignal(s).Get()
					_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
					return task != nil
				}, func() {
					type taskHeaderKey struct {
						id, status, column, origin, projectID, threadID, goalBack, badgeLabel string
						revision                                                              int
					}
					ui.DynamicOn(func() taskHeaderKey {
						kanbanStateSignal(s).Get()
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, goalBack, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return taskHeaderKey{}
						}
						return taskHeaderKey{
							id:         task.ID,
							status:     task.Status,
							column:     task.Column,
							origin:     task.Origin,
							projectID:  task.ProjectID,
							threadID:   task.ThreadID,
							goalBack:   goalBack,
							badgeLabel: kanbanTaskBadgeLabel(*task),
							revision:   task.Revision,
						}
					}, func(k taskHeaderKey) {
						if k.id == "" {
							return
						}
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, goalBack, _, goals, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return
						}
						var onOpenThread func()
						if task.ThreadID != "" {
							curTask := *task
							onOpenThread = func() { openExecutionThread(curTask) }
						}
						renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
							Key:           "kanban-detail-header",
							Leading:       headerLeading(goalBack, goals),
							OriginSteward: isStewardTaskOrigin(task.Origin),
							StatusLabel:   k.badgeLabel,
							StatusColor:   kanbanStatusColor(task.Status),
							ProjectName:   projectNameFor(s, task.ProjectID),
							ThreadID:      task.ThreadID,
							OnOpenThread:  onOpenThread,
							ExtraActions: func() {
								if s.tasksWindowView == "" && s.openTasksWindowTargetFn != nil {
									curTask := *task
									Button(ButtonOpts{
										Text:    locale.T("swmKanbanOpenInTasksWindow"),
										Label:   locale.T("swmKanbanOpenInTasksWindow"),
										Variant: ButtonGhost,
										Size:    ControlSM,
										OnClick: func() {
											s.closeTaskDetail()
											s.openTasksWindowTarget(taskCenterTarget{
												Kind:      "task",
												ID:        curTask.ID,
												ProjectID: curTask.ProjectID,
												Title:     curTask.Title,
											})
										},
									})
								}
								more := IconButton(IconButtonProps{Icon: IconMoreHorizontal(), Label: locale.T("swmKanbanMoreA11y"), Variant: ButtonGhost, OnClick: func() {
									moreOpen.Set(true)
								}})
								appPopover(more, moreOpen, nil, func() {
									type taskMoreMenuKey struct {
										id, status, column string
										canStart, busy     bool
									}
									ui.DynamicOn(func() taskMoreMenuKey {
										kanbanStateSignal(s).Get()
										_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, curTask := kanbanDetailTaskSnapshot(s, ks)
										if curTask == nil {
											return taskMoreMenuKey{}
										}
										return taskMoreMenuKey{
											id:       curTask.ID,
											status:   curTask.Status,
											column:   curTask.Column,
											canStart: curTask.CanStart,
											busy:     kanbanTaskBusy(ks, curTask.ID),
										}
									}, func(mk taskMoreMenuKey) {
										if mk.id == "" {
											return
										}
										_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, curTask := kanbanDetailTaskSnapshot(s, ks)
										if curTask == nil {
											return
										}
										curBusy := func() bool {
											kanbanStateSignal(s).Get()
											return kanbanTaskBusy(ks, mk.id)
										}
										popoverCard(ui.Column().Key("kanban-detail-more-menu")).Style(style.Padding(Space2), style.Gap(Space1)).Children(func() {
											for _, opt := range kanbanActions(*curTask, mk.busy).menu {
												opt := opt
												if opt.status == "in_progress" && curTask.CanStart || opt.status == "done" && curTask.Status == "review" {
													continue
												}
												t := *curTask
												Button(ButtonOpts{Text: locale.T("swmKanbanMoveTo", "target", opt.label), Label: "kanban-detail-move-" + opt.status, Variant: ButtonGhost, OnClick: func() {
													moreOpen.Set(false)
													s.performKanbanTarget(t, opt.status)
												}})
											}
											t := *curTask
											Button(ButtonOpts{Text: locale.T("swmKanbanCopyID"), Variant: ButtonGhost, OnClick: func() {
												c.WriteClipboard(t.ID)
												moreOpen.Set(false)
											}})
											if kanbanTaskCanCancel(curTask.Status) {
												Button(ButtonOpts{Text: locale.T("swmKanbanCancelTask"), Label: "kanban-detail-cancel", Variant: ButtonGhost, Disabled: curBusy, OnClick: func() {
													moreOpen.Set(false)
													kanbanMu.Lock()
													ks.detailCancelOpen = true
													kanbanMu.Unlock()
													cancelOpen.Set(true)
												}})
											}
											Button(ButtonOpts{Text: locale.T("commonDelete"), Label: "kanban-detail-delete", Variant: ButtonDanger, Disabled: curBusy, OnClick: func() {
												moreOpen.Set(false)
												kanbanMu.Lock()
												ks.detailDeleteOpen = true
												kanbanMu.Unlock()
												deleteOpen.Set(true)
											}})
										})
									})
								})
							},
							CloseKey:     "kanban-task-detail-close",
							CloseLabel:   "kanban-task-detail-close",
							CloseTooltip: locale.T("swmKanbanDetailCloseA11y"),
							OnClose:      closeDetail,
						})
					})

					ui.Show(func() bool {
						kanbanStateSignal(s).Get()
						taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						kanbanMu.Lock()
						editing := ks.detailEditField == "title" && ks.detailEditTaskID == taskID
						kanbanMu.Unlock()
						return task != nil && editing
					}, func() {
						in := ui.TextInput(titleSig).OnTextKey(func(k ui.TextKey) bool {
							if k.Key == ui.KeyEscape {
								kanbanMu.Lock()
								ks.detailEditField = ""
								kanbanMu.Unlock()
								s.invalidateKanban()
								return true
							}
							if k.Key == ui.KeyEnter && k.Mods == 0 {
								_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
								kanbanMu.Lock()
								ks.detailEditTitle = k.Text()
								kanbanMu.Unlock()
								if task != nil {
									s.commitKanbanDetailEdit(*task, "title")
								}
								return true
							}
							return false
						})
						in.Key("kanban-detail-title-edit").Label(locale.T("swmKanbanTaskTitle")).Style(style.Width(style.Fill)).AutoFocus()
						ui.Effect(func() {
							focused := in.Focused()
							if focused && !ks.detailEditHadFocus {
								in.SetTextSelection(0, len([]rune(titleSig.Peek())))
								ks.detailEditHadFocus = true
							} else if focused {
								ks.detailEditHadFocus = true
							} else if ks.detailEditHadFocus {
								ks.detailEditHadFocus = false
								taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
								kanbanMu.Lock()
								stillEditing := ks.detailEditField == "title" && ks.detailEditTaskID == taskID
								kanbanMu.Unlock()
								if stillEditing && task != nil {
									s.commitKanbanDetailEdit(*task, "title")
								}
							}
						})
					})

					ui.Show(func() bool {
						kanbanStateSignal(s).Get()
						taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						kanbanMu.Lock()
						editing := ks.detailEditField == "title" && ks.detailEditTaskID == taskID
						kanbanMu.Unlock()
						return task != nil && !editing
					}, func() {
						ui.Text(func() string {
							kanbanStateSignal(s).Get()
							_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
							if task == nil {
								return ""
							}
							return task.Title
						}).Key("kanban-detail-title").Style(style.Padding(0, Space5), style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText())).Focusable().OnClick(func() {
							_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
							if task == nil || !s.kanbanEditAvailable() {
								return
							}
							t := *task
							kanbanMu.Lock()
							ks.detailEditField, ks.detailEditTaskID = "title", t.ID
							ks.detailEditTitle, ks.detailEditOrigTitle = t.Title, t.Title
							ks.detailEditHadFocus = false
							kanbanMu.Unlock()
							titleSig.Set(t.Title)
							s.invalidateKanban()
						})
					})

					RenderConfirmDialog(ConfirmDialog{
						Key:          "kanban-detail-delete-dialog",
						Open:         deleteOpen,
						Tone:         ConfirmDanger,
						Title:        locale.T("swmKanbanDeleteTaskTitle"),
						Body:         locale.T("swmActionIrreversible"),
						ConfirmLabel: locale.T("commonDelete"),
						ConfirmA11y:  "kanban-detail-delete-confirm",
						CancelLabel:  locale.T("commonCancel"),
						CancelA11y:   "kanban-detail-delete-cancel",
						OnConfirm: func() {
							_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
							if task != nil && kanbanTaskBusy(ks, task.ID) {
								return
							}
							kanbanMu.Lock()
							ks.detailDeleteOpen = false
							kanbanMu.Unlock()
							deleteOpen.Set(false)
							if task != nil {
								s.deleteKanbanTask(*task)
							}
						},
						OnCancel: func() {
							kanbanMu.Lock()
							ks.detailDeleteOpen = false
							kanbanMu.Unlock()
							deleteOpen.Set(false)
						},
					})

					ui.Show(cancelOpen.Get, func() {
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						busy := task != nil && kanbanTaskBusy(ks, task.ID)
						renderCancelTaskConfirmDialog("kanban-detail-cancel-dialog", cancelOpen, busy,
							func() {
								_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, curTask := kanbanDetailTaskSnapshot(s, ks)
								kanbanMu.Lock()
								ks.detailCancelOpen = false
								kanbanMu.Unlock()
								cancelOpen.Set(false)
								if curTask != nil {
									s.cancelKanbanTask(curTask.ID, curTask.Revision)
								}
							},
							func() {
								kanbanMu.Lock()
								ks.detailCancelOpen = false
								kanbanMu.Unlock()
								cancelOpen.Set(false)
							},
						)
					})

					type taskMetaTabsKey struct {
						id, goalID, goalTitle, reviewStatus, failReason, tab string
					}
					ui.DynamicOn(func() taskMetaTabsKey {
						kanbanStateSignal(s).Get()
						_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, _, goals, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return taskMetaTabsKey{}
						}
						goalTitle := ""
						for i := range goals {
							if goals[i].ID == task.GoalID {
								goalTitle = goals[i].Title
								break
							}
						}
						failReason := ""
						if task.ReviewStatus == "merge_failed" {
							failReason = task.LastFailureReason
							if failReason == "" {
								failReason = task.ReviewFeedback
							}
						}
						return taskMetaTabsKey{
							id:           task.ID,
							goalID:       task.GoalID,
							goalTitle:    goalTitle,
							reviewStatus: task.ReviewStatus,
							failReason:   failReason,
							tab:          tab,
						}
					}, func(k taskMetaTabsKey) {
						if k.id == "" {
							return
						}
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return
						}
						if k.goalTitle != "" || k.reviewStatus == "merge_failed" {
							ui.Row().Key("kanban-detail-meta").Style(style.Padding(Space3, Space5), style.Gap(Space3)).Children(func() {
								if k.goalTitle != "" {
									Button(ButtonOpts{Text: k.goalTitle, Label: locale.T("swmGoalOpenA11y"), Variant: ButtonGhost, OnClick: func() {
										kanbanMu.Lock()
										ks.goalID = k.goalID
										ks.goalDetailOpen = true
										kanbanMu.Unlock()
										s.closeTaskDetail()
									}})
								}
								if k.reviewStatus == "merge_failed" {
									ui.Text(locale.T("swmMergeFailedErr", "err", k.failReason)).Style(style.TextColor(ThemeDanger()))
								}
							})
						}
						ui.Row().Key("kanban-detail-tabs").Style(style.Padding(Space3, Space5, 0, Space5), style.Gap(Space2)).Children(func() {
							for _, item := range []struct{ id, label string }{{"result", locale.T("swmKanbanTabResult")}, {"diff", locale.T("swmKanbanTabDiff")}, {"session", locale.T("swmKanbanTabSession")}} {
								item := item
								variant := ButtonGhost
								if k.tab == item.id {
									variant = ButtonSecondary
								}
								t := *task
								Button(ButtonOpts{Text: item.label, Label: "kanban-detail-tab-" + item.id, Variant: variant, OnClick: func() {
									kanbanMu.Lock()
									ks.detailTab = item.id
									kanbanMu.Unlock()
									s.loadTaskDetail(t, false)
									s.invalidateKanban()
								}})
							}
						})
					})

					ui.ScrollView().Key("kanban-task-detail-scroll").Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
						ui.Column().Key("kanban-task-detail-body").Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space3), motionFeedback())
						})).Children(func() {
							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, _, _, _, _, _, _, _, _, conflict, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
								return conflict
							}, func() {
								ui.Text(locale.T("swmKanbanDetailConflict")).Style(style.TextColor(ThemeDanger()))
								ui.Show(func() bool {
									kanbanStateSignal(s).Get()
									_, _, _, _, _, _, _, _, _, _, _, _, boardLoading, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
									return boardLoading
								}, func() {
									ui.Text(locale.T("swmKanbanRefreshing")).Style(style.TextColor(ThemeSecondaryText()))
								}, func() {
									ui.Show(func() bool {
										kanbanStateSignal(s).Get()
										_, _, _, _, _, _, _, _, _, _, _, _, _, boardErr, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
										return boardErr != ""
									}, func() {
										ui.Text(func() string {
											kanbanStateSignal(s).Get()
											_, _, _, _, _, _, _, _, _, _, _, _, _, boardErr, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
											return locale.T("swmRefreshFailed", "err", boardErr)
										}).Style(style.TextColor(ThemeDanger()))
										Button(ButtonOpts{Text: locale.T("swmKanbanRefreshRetry"), Label: "kanban-task-detail-refresh", Variant: ButtonSecondary, OnClick: s.refreshKanban})
									})
								})
							})

							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
								return tab == "diff"
							}, func() {
								type kanbanDiffSnap struct {
									taskID, threadID, diffErr string
									revision                  int
									loading, truncated        bool
									filesFP                   string
									detailReview              *changeReviewState
									files                     []git.FileDiff
									task                      KanbanTask
									hasTask                   bool
								}
								// 仅在差异内容或加载态变化时重建，避免无关 kanban 刷新在同一 Dynamic 内重挂载缓存 DiffView 并被旧 OnCleanup 清空。
								diffMemo := ui.NewMemoFunc(func() kanbanDiffSnap {
									kanbanStateSignal(s).Get()
									taskID, threadID, revision, tab, loading, _, diffErr, _, detailReview, files, truncated, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
									if tab != "diff" || task == nil {
										return kanbanDiffSnap{}
									}
									return kanbanDiffSnap{
										taskID:       taskID,
										threadID:     threadID,
										revision:     revision,
										diffErr:      diffErr,
										loading:      loading,
										truncated:    truncated,
										filesFP:      changeReviewFilesFingerprint(files),
										detailReview: detailReview,
										files:        files,
										task:         *task,
										hasTask:      true,
									}
								}, func(a, b kanbanDiffSnap) bool {
									return a.hasTask == b.hasTask &&
										a.taskID == b.taskID &&
										a.threadID == b.threadID &&
										a.revision == b.revision &&
										a.diffErr == b.diffErr &&
										a.loading == b.loading &&
										a.truncated == b.truncated &&
										a.filesFP == b.filesFP &&
										a.detailReview == b.detailReview
								})
								ui.Dynamic(func() {
									snap := diffMemo.Get()
									if !snap.hasTask {
										return
									}
									t := snap.task
									renderChangeReviewDiff("kanban-detail-diff", snap.detailReview, changeReviewDiffOpts{
										Files:              snap.files,
										Loading:            snap.loading,
										LoadingText:        locale.T("swmKanbanLoadingDiff"),
										Err:                snap.diffErr,
										ErrPrefix:          locale.T("swmKanbanDiffLoadErr", "err", ""),
										Truncated:          snap.truncated,
										EmptyText:          locale.T("swmNoChanges"),
										OnRetry:            func() { s.loadTaskDetail(t, false) },
										RetryKey:           "kanban-detail-diff-retry",
										RetryLabel:         locale.T("swmKanbanRetryDiff"),
										MaxExpandedDefault: changeReviewDefaultMaxExpand,
										ShowReadToggle:     true,
										ScopeKey:           snap.taskID + ":" + snap.threadID,
										Invalidate:         s.invalidateKanban,
									})
								})
							})

							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
								return tab == "session"
							}, func() {
								type taskSessionKey struct {
									id, threadID, reviewThreadID, detailErr string
									loading                                 bool
								}
								ui.DynamicOn(func() taskSessionKey {
									kanbanStateSignal(s).Get()
									_, _, _, tab, loading, detailErr, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
									if tab != "session" || task == nil {
										return taskSessionKey{}
									}
									return taskSessionKey{
										id:             task.ID,
										threadID:       task.ThreadID,
										reviewThreadID: task.ReviewThreadID,
										detailErr:      detailErr,
										loading:        loading,
									}
								}, func(k taskSessionKey) {
									if k.id == "" {
										return
									}
									_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
									if task == nil {
										return
									}
									t := *task
									if k.threadID != "" {
										execLabel := locale.T("swmKanbanExecutionThread")
										Button(ButtonOpts{Text: execLabel, Label: execLabel, OnClick: func() { openExecutionThread(t) }})
									}
									if k.reviewThreadID != "" {
										reviewLabel := locale.T("swmKanbanReviewThread")
										Button(ButtonOpts{Text: reviewLabel, Label: reviewLabel, OnClick: func() { s.revealThread(k.reviewThreadID) }})
									}
									if k.loading {
										LoadingIndicator(nil, locale.T("swmKanbanLoadingLogs"), IconSM)
									} else if k.detailErr != "" {
										ui.Text(locale.T("swmKanbanLogLoadErr", "err", k.detailErr)).Style(style.TextColor(ThemeDanger()))
										Button(ButtonOpts{Text: locale.T("commonRetry"), Label: locale.T("swmKanbanRetryLogA11y"), OnClick: func() { s.loadTaskDetail(t, false) }})
									} else {
										type indexedSessionMsg struct {
											index int
											text  string
										}
										ui.For(func() []indexedSessionMsg {
											kanbanStateSignal(s).Get()
											_, _, _, _, _, _, _, messages, _, _, _, _, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
											out := make([]indexedSessionMsg, len(messages))
											for i, msg := range messages {
												out[i] = indexedSessionMsg{index: i, text: msg.Text}
											}
											return out
										}, func(item indexedSessionMsg) int {
											return item.index
										}, func(item indexedSessionMsg) {
											ui.Text(item.text).Key(fmt.Sprintf("kanban-detail-msg-%d", item.index)).Style(style.TextColor(ThemePrimaryText()))
										})
									}
								})
							})

							ui.Show(func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, _, _, _ := kanbanDetailTaskSnapshot(s, ks)
								return tab != "diff" && tab != "session"
							}, func() {
								ui.Show(func() bool {
									kanbanStateSignal(s).Get()
									taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
									kanbanMu.Lock()
									editing := ks.detailEditField == "notes" && ks.detailEditTaskID == taskID
									kanbanMu.Unlock()
									return task != nil && editing
								}, func() {
									in := ui.TextArea(notesSig).OnTextKey(func(k ui.TextKey) bool {
										if k.Key == ui.KeyEscape {
											kanbanMu.Lock()
											ks.detailEditField = ""
											kanbanMu.Unlock()
											s.invalidateKanban()
											return true
										}
										if k.Key == ui.KeyEnter && k.Mods == ui.Cmd {
											_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
											kanbanMu.Lock()
											ks.detailEditNotes = k.Text()
											kanbanMu.Unlock()
											if task != nil {
												s.commitKanbanDetailEdit(*task, "notes")
											}
											return true
										}
										return false
									})
									notesPad := 2 * Space2
									in.Key("kanban-detail-notes-edit").Label(locale.T("swmKanbanTaskNotes")).Style(
										style.Width(style.Fill),
										style.LineHeight(textAreaLineHeight),
										style.MinHeight(3*uiFont(TypeBody)*textAreaLineHeight+notesPad),
										style.MaxHeight(8*uiFont(TypeBody)*textAreaLineHeight+notesPad),
									).AutoFocus()
									ui.Effect(func() {
										focused := in.Focused()
										if focused {
											ks.detailEditHadFocus = true
										} else if ks.detailEditHadFocus {
											ks.detailEditHadFocus = false
											taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
											kanbanMu.Lock()
											stillEditing := ks.detailEditField == "notes" && ks.detailEditTaskID == taskID
											kanbanMu.Unlock()
											if stillEditing && task != nil {
												s.commitKanbanDetailEdit(*task, "notes")
											}
										}
									})
								})

								ui.Show(func() bool {
									kanbanStateSignal(s).Get()
									taskID, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
									kanbanMu.Lock()
									editing := ks.detailEditField == "notes" && ks.detailEditTaskID == taskID
									kanbanMu.Unlock()
									return task != nil && !editing && strings.TrimSpace(task.Notes) != ""
								}, func() {
									ui.Text(func() string {
										kanbanStateSignal(s).Get()
										_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
										if task == nil {
											return ""
										}
										return task.Notes
									}).Key("kanban-detail-notes").Focusable().OnClick(func() {
										_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
										if task == nil || !s.kanbanEditAvailable() {
											return
										}
										t := *task
										kanbanMu.Lock()
										ks.detailEditField, ks.detailEditTaskID = "notes", t.ID
										ks.detailEditNotes, ks.detailEditOrigNotes = t.Notes, t.Notes
										ks.detailEditHadFocus = false
										kanbanMu.Unlock()
										notesSig.Set(t.Notes)
										s.invalidateKanban()
									})
								})

								ui.DynamicOn(func() string {
									kanbanStateSignal(s).Get()
									_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, tasks, _, task := kanbanDetailTaskSnapshot(s, ks)
									if tab == "diff" || tab == "session" || task == nil {
										return ""
									}
									var b strings.Builder
									fmt.Fprintf(&b, "%s|%s|%s|%s|%s|%s|%s|%s|",
										task.ID, task.ResultSummary, task.AcceptanceCriteria,
										task.ReviewFeedback, task.ReviewSummary, task.LastFailureReason,
										task.WaitKind, task.WakeAt)
									for _, id := range task.DependsOn {
										title := ""
										for _, dep := range tasks {
											if dep.ID == id {
												title = dep.Title
												break
											}
										}
										fmt.Fprintf(&b, "%s:%s;", id, title)
									}
									return b.String()
								}, func(key string) {
									if key == "" {
										return
									}
									_, _, _, tab, _, _, _, _, _, _, _, _, _, _, _, tasks, _, task := kanbanDetailTaskSnapshot(s, ks)
									if tab == "diff" || tab == "session" || task == nil {
										return
									}
									for _, section := range []struct{ title, text string }{
										{locale.T("swmKanbanTabResult"), task.ResultSummary},
										{locale.T("swmKanbanSecAcceptance"), task.AcceptanceCriteria},
										{locale.T("swmKanbanSecReviewFeedback"), task.ReviewFeedback},
										{locale.T("swmKanbanSecReviewSummary"), task.ReviewSummary},
										{locale.T("swmKanbanSecFailureReason"), task.LastFailureReason},
										{locale.T("swmKanbanSecWaitKind"), task.WaitKind},
										{locale.T("swmKanbanSecWakeAt"), task.WakeAt},
									} {
										if section.text != "" {
											ui.Text(locale.T("swmFieldKVColon", "name", section.title, "value", section.text)).Style(style.TextColor(ThemePrimaryText()))
										}
									}
									for _, id := range task.DependsOn {
										found := false
										for _, dep := range tasks {
											if dep.ID == id {
												dep := dep
												found = true
												Button(ButtonOpts{Text: dep.Title, Label: dep.Title, Variant: ButtonGhost, OnClick: func() { s.openTaskDetail(dep) }})
												break
											}
										}
										if !found {
											ui.Text(locale.T("swmKanbanMissingDep", "id", id)).Style(style.TextColor(ThemeDanger()))
										}
									}
								})
							})
						})
					})

					kanbanMu.Lock()
					initFeedback := ks.detailFeedback
					kanbanMu.Unlock()
					feedbackSig := ui.NewSignal(initFeedback)
					ui.Watch(func() string {
						kanbanStateSignal(s).Get()
						kanbanMu.Lock()
						v := ks.detailFeedback
						kanbanMu.Unlock()
						return v
					}, func(v, _ string) {
						if feedbackSig.Peek() != v {
							feedbackSig.Set(v)
						}
					})
					ui.Watch(feedbackSig.Get, func(v, _ string) {
						kanbanMu.Lock()
						ks.detailFeedback = v
						kanbanMu.Unlock()
					})

					type taskFooterKey struct {
						id, column                           string
						showReview, showStart, blocked, busy bool
						canReview, canApprove, conflict      bool
						boardErr                             string
						revision                             int
					}
					ui.DynamicOn(func() taskFooterKey {
						kanbanStateSignal(s).Get()
						_, _, _, _, _, _, _, _, _, _, _, conflict, _, boardErr, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return taskFooterKey{}
						}
						showReview := task.CanReview || task.Column == "review"
						showStart := !showReview && kanbanActions(*task, false).primary == locale.T("swmKanbanActionStart")
						return taskFooterKey{
							id:         task.ID,
							column:     task.Column,
							showReview: showReview,
							showStart:  showStart,
							blocked:    task.Blocked,
							busy:       kanbanTaskBusy(ks, task.ID),
							canReview:  task.CanReview,
							canApprove: task.CanApprove,
							conflict:   conflict,
							boardErr:   boardErr,
							revision:   task.Revision,
						}
					}, func(k taskFooterKey) {
						if k.id == "" {
							return
						}
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, task := kanbanDetailTaskSnapshot(s, ks)
						if task == nil {
							return
						}
						t := *task
						ui.Column().Key("kanban-task-detail-footer").Style(style.Width(style.Fill), style.Padding(Space4, Space5), style.Gap(Space3)).Children(func() {
							if k.showReview {
								busy := k.busy || (k.conflict && k.boardErr != "")
								renderChangeReviewApprovalBar("kanban-task-detail", changeReviewApprovalBarOpts{
									ShowFeedback:        true,
									FeedbackKey:         "kanban-task-detail-feedback-input",
									FeedbackLabel:       "kanban-task-detail-feedback",
									FeedbackPlaceholder: locale.T("swmKanbanSecReviewFeedback"),
									Feedback:            feedbackSig,
									Secondary: &changeReviewApprovalAction{
										Key:      "kanban-task-detail-reject",
										Text:     locale.T("swmKanbanRequestChanges"),
										Label:    "kanban-task-detail-reject",
										Variant:  ButtonSecondary,
										Disabled: func() bool { return busy || !k.canReview },
										OnClick:  func() { s.reviewTask(t.ID, "reject", feedbackSig.Peek(), t.Revision) },
									},
									Primary: &changeReviewApprovalAction{
										Key:      "kanban-task-detail-accept",
										Text:     locale.T("swmKanbanAccept"),
										Label:    "kanban-task-detail-accept",
										Variant:  ButtonPrimary,
										Disabled: func() bool { return busy || !k.canApprove },
										OnClick:  func() { s.reviewTask(t.ID, "accept", feedbackSig.Peek(), t.Revision) },
									},
								})
							} else if k.showStart {
								Button(ButtonOpts{
									Text:    locale.T("swmKanbanActionStart"),
									Label:   "kanban-task-detail-start",
									Variant: ButtonPrimary,
									Loading: func() bool {
										kanbanStateSignal(s).Get()
										return kanbanTaskBusy(ks, t.ID)
									},
									Disabled: func() bool {
										kanbanStateSignal(s).Get()
										return kanbanTaskBusy(ks, t.ID) || t.Blocked
									},
									OnClick: func() { s.performKanbanTarget(t, "in_progress") },
								})
							}
						})
					})
				})
			})
	})
}

// renderCancelTaskConfirmDialog 渲染取消任务的确认弹窗。
func renderCancelTaskConfirmDialog(key string, open *ui.Signal[bool], busy bool, onConfirm, onCancel func()) {
	cancelTaskLabel := locale.T("swmKanbanCancelTask")
	RenderConfirmDialog(ConfirmDialog{
		Key:             key,
		Open:            open,
		Tone:            ConfirmDanger,
		Title:           cancelTaskLabel,
		Body:            locale.T("swmKanbanCancelConfirmBody"),
		ConfirmLabel:    cancelTaskLabel,
		ConfirmA11y:     key + "-confirm",
		CancelLabel:     locale.T("commonCancel"),
		CancelA11y:      key + "-cancel",
		ConfirmDisabled: busy,
		OnConfirm:       onConfirm,
		OnCancel:        onCancel,
	})
}
