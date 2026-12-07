package mcodeui

import (
	"fmt"
	"reflect"
	"sort"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// ensureScrollState 为尚未迁移为指针的旧值类型 ui.ScrollState 字段补齐内部信号，
// 避免 TrackScroll 在零值上读取 nil place 发生 panic。
// TODO(mygo 1.0): kanbanState.listScroll / goalDetailScroll 与 automationState.listScroll 被 _test.go 引用而暂保持值类型，需保留此兜底直到测试同步改为 *ui.ScrollState。
func ensureScrollState(st *ui.ScrollState) *ui.ScrollState {
	if st != nil && reflect.ValueOf(*st).IsZero() {
		*st = *ui.NewScrollState()
	}
	return st
}

// goalStatusBadgeText 把目标状态翻译成界面文案；未知状态统一显示「处理中」，
// 避免后端新增状态时把内部枚举串直接展示给用户。
func goalStatusBadgeText(status string) string {
	switch status {
	case "planning":
		return locale.T("swmGoalStatusPlanning")
	case "plan_failed":
		return locale.T("swmGoalStatusPlanFailed")
	case "plan_review":
		return locale.T("swmGoalStatusPlanReview")
	case "running":
		return locale.T("swmKanbanColInProgress")
	case "paused":
		return locale.T("swmGoalStatusPaused")
	case "completed":
		return locale.T("swmKanbanColDone")
	case "cancelled":
		return locale.T("swmKanbanStatusCancelled")
	default:
		return locale.T("swmGoalStatusProcessing")
	}
}

func kanbanGoalSnapshot(ks *kanbanState) (goalID string, board KanbanBoard, goal *KanbanGoal, reviewGoalID, replanID, cancelGoalID, busy string) {
	kanbanMu.Lock()
	goalID, board, reviewGoalID = ks.goalID, ks.board, ks.planReviewGoalID
	replanID, cancelGoalID = ks.replanGoalID, ks.cancelGoalID
	busy = ks.goalBusy[goalID]
	kanbanMu.Unlock()
	for i := range board.Goals {
		if board.Goals[i].ID == goalID {
			goal = &board.Goals[i]
			break
		}
	}
	return goalID, board, goal, reviewGoalID, replanID, cancelGoalID, busy
}

func renderGoalDetailContent(s *chatState, ks *kanbanState) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	kanbanMu.Lock()
	initialFeedback := ks.replanFeedback
	kanbanMu.Unlock()
	ensureScrollState(&ks.goalDetailScroll)
	replanSig := ui.NewSignal(initialFeedback)
	cancelOpenSig := ui.NewSignal(false)
	ui.Watch(replanSig.Get, func(v, _ string) {
		kanbanMu.Lock()
		ks.replanFeedback = v
		kanbanMu.Unlock()
	})
	type goalDetailSync struct {
		syncReplan bool
		fb         string
		cancelOpen bool
	}
	ui.WatchFunc(func() goalDetailSync {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		gid, rid, cid, fb := ks.goalID, ks.replanGoalID, ks.cancelGoalID, ks.replanFeedback
		kanbanMu.Unlock()
		return goalDetailSync{
			syncReplan: rid != gid,
			fb:         fb,
			cancelOpen: gid != "" && cid == gid,
		}
	}, func(v, _ goalDetailSync) {
		if v.syncReplan && replanSig.Peek() != v.fb {
			replanSig.Set(v.fb)
		}
		cancelOpenSig.Set(v.cancelOpen)
	}, nil)
	closeGoal := func() {
		kanbanMu.Lock()
		ks.goalDetailOpen = false
		ks.cancelGoalID = ""
		kanbanMu.Unlock()
		s.invalidateKanban()
	}
	ui.Column().Key("kanban-goal-detail").Label("kanban-goal-detail").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			_, _, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
			return goal == nil
		}, func() {
			renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
				Key:           "kanban-goal-detail-header",
				FallbackTitle: locale.T("swmGoalDetailTitle"),
				CloseKey:      "kanban-goal-detail-close",
				CloseLabel:    locale.T("swmGoalDetailCloseA11y"),
				CloseTooltip:  locale.T("swmGoalDetailCloseA11y"),
				OnClose:       closeGoal,
			})
			ui.Column().Key("kanban-goal-detail-empty-wrap").Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space5)).Children(func() {
				renderTaskDetailDrawerEmpty("kanban-goal-detail-empty", locale.T("swmGoalNotFound"))
			})
		})
		ui.Show(func() bool {
			kanbanStateSignal(s).Get()
			_, _, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
			return goal != nil
		}, func() {
			type goalHeaderKey struct {
				id, status, title, projectID string
			}
			ui.DynamicOn(func() goalHeaderKey {
				kanbanStateSignal(s).Get()
				_, _, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
				if goal == nil {
					return goalHeaderKey{}
				}
				return goalHeaderKey{
					id:        goal.ID,
					status:    goal.Status,
					title:     goal.Title,
					projectID: goal.ProjectID,
				}
			}, func(k goalHeaderKey) {
				if k.id == "" {
					return
				}
				renderTaskDetailDrawerHeader(taskDetailDrawerHeaderOpts{
					Key:           "kanban-goal-detail-header",
					StatusLabel:   goalStatusBadgeText(k.status),
					StatusColor:   goalStatusBadgeColor(k.status),
					Title:         k.title,
					FallbackTitle: locale.T("swmGoalDetailTitle"),
					ProjectName:   projectNameFor(s, k.projectID),
					CloseKey:      "kanban-goal-detail-close",
					CloseLabel:    locale.T("swmGoalDetailCloseA11y"),
					CloseTooltip:  locale.T("swmGoalDetailCloseA11y"),
					OnClose:       closeGoal,
				})
			})
			ui.ScrollView().Key("kanban-goal-detail-scroll").Style(style.Grow(1), style.Width(style.Fill)).TrackScroll(&ks.goalDetailScroll).Children(func() {
				ui.Column().Key("kanban-goal-detail-body").Style(style.Width(style.Fill), style.Padding(Space3, Space5), style.Gap(Space3)).Children(func() {
					ui.DynamicOn(func() string {
						kanbanStateSignal(s).Get()
						goalID, board, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
						if goal == nil {
							return ""
						}
						var b strings.Builder
						fmt.Fprintf(&b, "%s|%s|%s|", goalID, goal.PlanSummary, goal.StatusReason)
						for _, task := range board.Tasks {
							if task.GoalID == goalID {
								fmt.Fprintf(&b, "%s:%d:%s:%s:%s;", task.ID, task.Revision, task.Status, task.Title, task.AcceptanceCriteria)
							}
						}
						b.WriteByte('|')
						for _, output := range goalOutputs(board, goalID) {
							fmt.Fprintf(&b, "%s:%s:%t;", output.Task.ID, output.Summary, output.HasDiff)
						}
						return b.String()
					}, func(key string) {
						if key == "" {
							return
						}
						goalID, board, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
						if goal == nil {
							return
						}
						if goal.PlanSummary != "" {
							ui.Text(goal.PlanSummary).Style(style.TextColor(style.Palette.Text))
						}
						if goal.StatusReason != "" {
							ui.Text(goal.StatusReason).Style(style.TextColor(style.Palette.TextMuted))
						}
						var tasks []KanbanTask
						for _, task := range board.Tasks {
							if task.GoalID == goalID {
								tasks = append(tasks, task)
							}
						}
						numbers := make(map[string]int, len(tasks))
						for i, task := range tasks {
							numbers[task.ID] = i + 1
						}
						for i, layer := range planLayers(tasks) {
							ui.Text(locale.T("swmGoalLayer", "n", i+1)).Style(style.TextColor(style.Palette.TextMuted))
							for _, task := range layer {
								renderPlanReviewTaskCard(s, task, numbers)
								if task.AcceptanceCriteria != "" {
									ui.Text(task.AcceptanceCriteria).Style(style.TextColor(style.Palette.TextMuted))
								}
							}
						}
						ui.Text(locale.T("swmGoalOutputs")).Style(style.FontWeight(600), style.TextColor(style.Palette.Text))
						for _, output := range goalOutputs(board, goalID) {
							renderGoalOutputRow(s, ks, output)
						}
					})
					ui.Show(func() bool {
						kanbanStateSignal(s).Get()
						goalID, _, goal, _, replanID, _, _ := kanbanGoalSnapshot(ks)
						return goal != nil && replanID == goalID
					}, func() {
						ui.TextInput(replanSig).Key("goal-replan-input").Label("goal-replan-input").Style(style.Width(style.Fill))
						Button(ButtonOpts{
							Disabled: func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, _, _, _, busy := kanbanGoalSnapshot(ks)
								return busy != ""
							},
							Loading: func() bool {
								kanbanStateSignal(s).Get()
								_, _, _, _, _, _, busy := kanbanGoalSnapshot(ks)
								return busy == "replan"
							},
							Text:  locale.T("swmSubmit"),
							Label: locale.T("swmGoalSubmitReplanA11y"),
							OnClick: func() {
								goalID, _, goal, _, _, _, _ := kanbanGoalSnapshot(ks)
								if goal != nil {
									s.replanGoal(goalID, replanSig.Peek(), goal.Revision)
								}
							},
						})
					})
				})
			})
			type goalActionsKey struct {
				id, status, reviewGoalID string
				revision                 int
			}
			ui.DynamicOn(func() goalActionsKey {
				kanbanStateSignal(s).Get()
				goalID, _, goal, reviewGoalID, _, _, _ := kanbanGoalSnapshot(ks)
				if goal == nil {
					return goalActionsKey{}
				}
				return goalActionsKey{
					id:           goalID,
					status:       goal.Status,
					reviewGoalID: reviewGoalID,
					revision:     goal.Revision,
				}
			}, func(k goalActionsKey) {
				if k.id == "" {
					return
				}
				goalDisabled := func() bool {
					kanbanStateSignal(s).Get()
					_, _, _, _, _, _, busy := kanbanGoalSnapshot(ks)
					return busy != ""
				}
				goalLoading := func(op string) func() bool {
					return func() bool {
						kanbanStateSignal(s).Get()
						_, _, _, _, _, _, busy := kanbanGoalSnapshot(ks)
						return busy == op
					}
				}
				ui.Row().Key("kanban-goal-detail-actions").Style(style.Padding(Space4, Space5), style.Gap(Space2)).Children(func() {
					if k.status == "plan_review" && k.reviewGoalID != k.id {
						reviewPlan := locale.T("swmGoalReviewPlan")
						Button(ButtonOpts{Disabled: goalDisabled, Text: reviewPlan, Label: reviewPlan, OnClick: func() { kanbanMu.Lock(); ks.planReviewGoalID = k.id; kanbanMu.Unlock(); s.invalidateKanban() }})
					}
					if k.status == "plan_review" && k.reviewGoalID == k.id {
						approveStart := locale.T("swmGoalApproveAndStart")
						Button(ButtonOpts{Disabled: goalDisabled, Loading: goalLoading("start"), Text: approveStart, Label: approveStart, Variant: ButtonPrimary, OnClick: func() { s.startGoal(k.id, k.revision) }})
					}
					if k.status == "paused" {
						resume := locale.T("swmKanbanActionResume")
						Button(ButtonOpts{Disabled: goalDisabled, Loading: goalLoading("start"), Text: resume, Label: resume, OnClick: func() { s.startGoal(k.id, k.revision) }})
					}
					if k.status == "running" {
						pause := locale.T("swmGoalPause")
						Button(ButtonOpts{Disabled: goalDisabled, Loading: goalLoading("pause"), Text: pause, Label: pause, OnClick: func() { s.pauseGoal(k.id, k.revision) }})
					}
					if k.status == "plan_review" || k.status == "plan_failed" || k.status == "paused" {
						replan := locale.T("swmGoalReplan")
						Button(ButtonOpts{Disabled: goalDisabled, Text: replan, Label: replan, OnClick: func() { kanbanMu.Lock(); ks.replanGoalID = k.id; kanbanMu.Unlock(); s.invalidateKanban() }})
					}
					if k.status != "completed" && k.status != "cancelled" {
						cancelGoal := locale.T("swmGoalCancel")
						Button(ButtonOpts{Disabled: goalDisabled, Loading: goalLoading("cancel"), Text: cancelGoal, Label: cancelGoal, Variant: ButtonDanger, OnClick: func() {
							kanbanMu.Lock()
							ks.cancelGoalID = k.id
							kanbanMu.Unlock()
							s.invalidateKanban()
						}})
					}
				})
			})
			RenderConfirmDialog(ConfirmDialog{
				Key:          "kanban-goal-cancel",
				Open:         cancelOpenSig,
				Tone:         ConfirmDanger,
				Title:        locale.T("swmGoalCancelTitle"),
				Body:         locale.T("swmGoalCancelBody"),
				ConfirmLabel: locale.T("swmGoalCancel"),
				ConfirmA11y:  "kanban-goal-cancel-confirm-yes",
				CancelLabel:  locale.T("commonCancel"),
				CancelA11y:   "kanban-goal-cancel-dismiss",
				OnConfirm: func() {
					goalID, _, goal, _, _, _, busy := kanbanGoalSnapshot(ks)
					if busy != "" || goal == nil {
						return
					}
					kanbanMu.Lock()
					ks.cancelGoalID = ""
					kanbanMu.Unlock()
					s.cancelGoal(goalID, goal.Revision)
				},
				OnCancel: func() {
					kanbanMu.Lock()
					ks.cancelGoalID = ""
					kanbanMu.Unlock()
					s.invalidateKanban()
				},
			})
		})
	})
}

// goalStatusBadgeColor 返回目标状态标签的强调色，与 goalStatusBadgeText 的映射保持一致。
func goalStatusBadgeColor(status string) style.Color {
	return semanticStatusColor(goalStatusSemantic(status))
}

// planLayers 按依赖关系用 Kahn 算法把规划任务分层：第 1 层是无依赖任务，
// 有环时剩余任务并入最后一层。dependsOn 里指向集合外的 ID 视为不存在。
func planLayers(tasks []KanbanTask) [][]KanbanTask {
	if len(tasks) == 0 {
		return nil
	}

	index := make(map[string]int, len(tasks))
	for i, t := range tasks {
		index[t.ID] = i
	}
	dependents := make([][]int, len(tasks))
	indegree := make([]int, len(tasks))
	for i, t := range tasks {
		for _, dep := range t.DependsOn {
			j, ok := index[dep]
			if !ok || j == i {
				continue
			}
			dependents[j] = append(dependents[j], i)
			indegree[i]++
		}
	}

	placed := make([]bool, len(tasks))
	var frontier []int
	for i := range tasks {
		if indegree[i] == 0 {
			frontier = append(frontier, i)
		}
	}

	var layers [][]KanbanTask
	for len(frontier) > 0 {
		layer := make([]KanbanTask, 0, len(frontier))
		var next []int
		for _, i := range frontier {
			if placed[i] {
				continue
			}
			placed[i] = true
			layer = append(layer, tasks[i])
			for _, d := range dependents[i] {
				indegree[d]--
				if indegree[d] == 0 && !placed[d] {
					next = append(next, d)
				}
			}
		}
		layers = append(layers, layer)
		frontier = next
	}

	var rest []KanbanTask
	for i, t := range tasks {
		if !placed[i] {
			rest = append(rest, t)
		}
	}
	if len(rest) > 0 {
		layers = append(layers, rest)
	}
	return layers
}

// renderGoalCard 渲染单个目标卡片。
func renderGoalCard(s *chatState, ks *kanbanState, goal KanbanGoal, replanID, replanFeedback string) {
	primaryText := ThemePrimaryText()
	secondaryText := ThemeSecondaryText()

	ui.Column().Key("goal-card-"+goal.ID).
		Style(style.Grow(1), style.Padding(Space3, Space4), style.Radius(RadiusMD), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Gap(Space2)).
		Children(func() {
			// 标题与状态标签
			ui.Row().Key("goal-header-"+goal.ID).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					title := goal.Title
					if title == "" {
						title = goal.Prompt
					}
					ui.Text(title).
						Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(600), style.TextColor(primaryText), style.Grow(1), style.SingleLine(true))

					// 状态标签：文案与颜色分开映射，未知状态也不会露出原始英文。
					badgeColor := goalStatusBadgeColor(goal.Status)
					badgeText := goalStatusBadgeText(goal.Status)
					ui.Row().Key("goal-status-badge-"+goal.ID).
						Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(badgeColor.Alpha(0.12))).
						Children(func() {
							ui.Text(badgeText).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(badgeColor))
						})
				})

			// 进度条与数字
			if goal.Total > 0 {
				ratio := float32(goal.Done) / float32(goal.Total)
				if ratio < 0 {
					ratio = 0
				} else if ratio > 1 {
					ratio = 1
				}
				ui.Row().Key("goal-progress-row-"+goal.ID).
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						// 进度条轨道
						ui.Row().Key("goal-progress-track-"+goal.ID).
							Style(style.Grow(1), style.Height(Space1), style.Radius(RadiusXS), style.Background(style.Palette.Text.Alpha(0.08))).
							Children(func() {
								if ratio > 0 {
									ui.Box().Key("goal-progress-fill-"+goal.ID).
										Style(style.Height(style.Fill), style.Width(0), style.Grow(ratio), style.Radius(RadiusXS), style.Background(style.Palette.Accent))
								}
								if ratio < 1 {
									ui.Box().Key("goal-progress-remaining-"+goal.ID).
										Style(style.Width(0), style.Grow(1-ratio))
								}
							})

						ui.Textf("%d/%d", goal.Done, goal.Total).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(secondaryText))
					})
			}

			// 描述信息
			desc := goal.StatusReason
			if desc == "" {
				desc = goal.PlanSummary
			}
			if desc == "" {
				desc = goal.ResultSummary
			}
			if desc != "" {
				ui.Text(desc).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(secondaryText), style.SingleLine(true))
			}

			cardDisabled := func() bool {
				kanbanStateSignal(s).Get()
				return kanbanGoalBusy(ks, goal.ID) != ""
			}
			cardLoading := func(op string) func() bool {
				return func() bool {
					kanbanStateSignal(s).Get()
					return kanbanGoalBusy(ks, goal.ID) == op
				}
			}

			// 操作按钮行
			ui.Row().Key("goal-actions-"+goal.ID).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
				Children(func() {
					// plan_review 或 paused 时显示开始
					if goal.Status == "plan_review" || goal.Status == "paused" {
						startLabel := locale.T("swmKanbanActionStart")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Loading:  cardLoading("start"),
							Text:     startLabel,
							Label:    startLabel,
							Variant:  ButtonPrimary,
							OnClick: func() {
								s.startGoal(goal.ID, goal.Revision)
							},
						})
					}

					// plan_review 时提供规划审查入口
					if goal.Status == "plan_review" {
						planReviewLabel := locale.T("swmGoalStatusPlanReview")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Text:     planReviewLabel,
							Label:    planReviewLabel,
							Variant:  ButtonSecondary,
							OnClick: func() {
								kanbanMu.Lock()
								if ks.planReviewSeen == nil {
									ks.planReviewSeen = make(map[string]bool)
								}
								ks.planReviewSeen[goal.ID] = true
								ks.planReviewGoalID = goal.ID
								ks.planReviewReplanOpen = false
								ks.planReviewFeedback = ""
								kanbanMu.Unlock()
								s.invalidateKanban()
							},
						})
					}

					// running 时显示暂停
					if goal.Status == "running" {
						pauseLabel := locale.T("swmGoalPause")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Loading:  cardLoading("pause"),
							Text:     pauseLabel,
							Label:    pauseLabel,
							Variant:  ButtonSecondary,
							OnClick: func() {
								s.pauseGoal(goal.ID, goal.Revision)
							},
						})
					}

					// 未完成时显示取消
					if goal.Status != "completed" && goal.Status != "cancelled" {
						cancelLabel := locale.T("commonCancel")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Loading:  cardLoading("cancel"),
							Text:     cancelLabel,
							Label:    cancelLabel,
							Variant:  ButtonDanger,
							OnClick: func() {
								s.cancelGoal(goal.ID, goal.Revision)
							},
						})
					}

					if goal.Status == "plan_failed" || goal.Status == "paused" || goal.Status == "plan_review" {
						replanLabel := locale.T("swmGoalReplan")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Text:     replanLabel,
							Label:    replanLabel,
							Variant:  ButtonSecondary,
							OnClick: func() {
								kanbanMu.Lock()
								if ks.replanGoalID == goal.ID {
									ks.replanGoalID = ""
								} else {
									ks.replanGoalID = goal.ID
								}
								kanbanMu.Unlock()
								s.invalidateKanban()
							},
						})
					}

					// 目标产物查看入口（D-KB-035）
					Button(ButtonOpts{
						Text:    locale.T("swmGoalOutputsBtn"),
						Label:   "goal-outputs-" + goal.ID,
						Variant: ButtonSecondary,
						OnClick: func() {
							kanbanMu.Lock()
							ks.outputsGoalID = goal.ID
							kanbanMu.Unlock()
							s.invalidateKanban()
						},
					})
				})

			// 重新规划反馈输入框
			if replanID == goal.ID {
				replanSig := ui.NewSignal(replanFeedback)
				ui.Watch(replanSig.Get, func(v, _ string) {
					kanbanMu.Lock()
					ks.replanFeedback = v
					kanbanMu.Unlock()
				})
				ui.Row().Key("goal-replan-form-"+goal.ID).
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
					Children(func() {
						ui.TextInput(replanSig).
							Placeholder(locale.T("swmGoalReplanPlaceholder")).
							Key("goal-replan-input-" + goal.ID).
							Label("goal-replan-input").
							Style(style.Grow(1))
						submitLabel := locale.T("swmSubmit")
						Button(ButtonOpts{
							Disabled: cardDisabled,
							Loading:  cardLoading("replan"),
							Text:     submitLabel,
							Label:    submitLabel,
							Variant:  ButtonPrimary,
							OnClick: func() {
								s.replanGoal(goal.ID, replanSig.Peek(), goal.Revision)
							},
						})
					})
			}
		})
}

// renderPlanReviewTaskCard 渲染规划审查里的单张任务卡，点击进入任务详情编辑。
func renderPlanReviewTaskCard(s *chatState, task KanbanTask, numbers map[string]int) {
	// 依赖标签按序号排序，仅保留仍在规划里的依赖
	depNums := make([]int, 0, len(task.DependsOn))
	for _, dep := range task.DependsOn {
		if n, ok := numbers[dep]; ok {
			depNums = append(depNums, n)
		}
	}
	sort.Ints(depNums)

	card := ui.Column().Key("kanban-plan-review-task-"+task.ID).
		Label(locale.T("swmGoalTaskCardA11y", "title", task.Title)).
		Style(style.Width(style.Fill), style.Padding(Space3, Space3), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.20)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Gap(Space1)).
		OnClick(func() {
			s.openTaskDetailFromGoal(task, true)
		})

	card.Children(func() {
		ui.Row().Key("kanban-plan-review-task-head-"+task.ID).
			Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
			Children(func() {
				ui.Row().Key("kanban-plan-review-task-number-"+task.ID).
					Style(style.Width(ControlXS), style.Height(ControlXS), style.Radius(RadiusMD), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent.Alpha(0.15))).
					Children(func() {
						ui.Textf("%d", numbers[task.ID]).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Accent))
					})

				ui.Text(task.Title).
					Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.Grow(1))

				if task.Status != "" && task.Status != "todo" {
					ui.Row().Key("kanban-plan-review-task-status-"+task.ID).
						Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Text.Alpha(0.08))).
						Children(func() {
							ui.Text(taskStatusLabel(task.Status)).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
						})
				}
			})

		if len(depNums) > 0 {
			labels := make([]string, 0, len(depNums))
			for _, n := range depNums {
				labels = append(labels, fmt.Sprintf("#%d", n))
			}
			ui.Text(locale.T("swmGoalDependsOn", "deps", strings.Join(labels, locale.T("swmListSepEnum")))).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
		}

		if task.Notes != "" {
			ui.Text(task.Notes).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted.Alpha(0.80)), style.SingleLine(true))
		}
	})
}

// goalOutputTask 是目标产物弹窗中的单条任务汇总。
type goalOutputTask struct {
	Task    KanbanTask
	Summary string
	HasDiff bool
}

// goalOutputs 从看板快照按目标汇总任务产物：只保留 GoalID 匹配的任务，
// 按看板列顺序（待办→进行中→等你处理→审查→完成）与标题稳定排序。
func goalOutputs(board KanbanBoard, goalID string) []goalOutputTask {
	goalID = strings.TrimSpace(goalID)
	if goalID == "" {
		return nil
	}
	var out []goalOutputTask
	for _, task := range board.Tasks {
		if task.GoalID != goalID {
			continue
		}
		out = append(out, goalOutputTask{
			Task:    task,
			Summary: goalOutputSummary(task),
			HasDiff: task.ThreadID != "",
		})
	}
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := goalOutputColumnRank(out[i].Task.Column), goalOutputColumnRank(out[j].Task.Column)
		if ri != rj {
			return ri < rj
		}
		return out[i].Task.Title < out[j].Task.Title
	})
	return out
}

// goalOutputColumnRank 返回任务所在列的展示顺序，未知列排在最后。
func goalOutputColumnRank(column string) int {
	for i, def := range kanbanColumnDefs {
		if def.key == column {
			return i
		}
	}
	return len(kanbanColumnDefs)
}

// goalOutputSummary 提取任务的完成说明/Notes 摘要，优先完成说明（评审总结）。
func goalOutputSummary(task KanbanTask) string {
	if strings.TrimSpace(task.ReviewSummary) != "" {
		return task.ReviewSummary
	}
	return task.Notes
}

// goalOutputStatusLabel 将任务状态映射为界面文案，未知状态原样返回。
func goalOutputStatusLabel(status string) string {
	return kanbanStatusLabel(status)
}

// renderGoalOutputRow 渲染目标产物弹窗中的单条任务行。
func renderGoalOutputRow(s *chatState, ks *kanbanState, out goalOutputTask) {
	task := out.Task

	ui.Column().Key("kanban-goal-output-row-"+task.ID).
		Style(style.Width(style.Fill), style.Padding(Space3, Space3), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.20)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Gap(Space1)).
		Children(func() {
			ui.Row().Key("kanban-goal-output-head-"+task.ID).
				Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).
				Children(func() {
					ui.Text(task.Title).
						Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.Grow(1))

					ui.Row().Key("kanban-goal-output-status-"+task.ID).
						Style(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(style.Palette.Text.Alpha(0.08))).
						Children(func() {
							ui.Text(goalOutputStatusLabel(task.Status)).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
						})

					if out.HasDiff {
						Button(ButtonOpts{
							Text:    locale.T("swmGoalViewDiff"),
							Label:   "kanban-goal-output-diff-" + task.ID,
							Size:    ControlXS,
							Variant: ButtonSecondary,
							OnClick: func() {
								// 关闭产物弹窗，复用任务详情浮窗中的单任务 Diff 面板
								kanbanMu.Lock()
								ks.outputsGoalID = ""
								kanbanMu.Unlock()
								s.openTaskDetailFromGoal(task, true)
							},
						})
					}
				})

			if out.Summary != "" {
				ui.Text(out.Summary).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			}
		})
}
