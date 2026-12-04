package mcodeui

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// openKanbanNewTaskSheet 打开新建任务弹窗。
func openKanbanNewTaskSheet(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	if ks.newTaskProjectID == "" {
		ks.newTaskProjectID = ks.projectID
	}
	ks.showNewTask = true
	ks.showNewGoal = false
	kanbanMu.Unlock()
	// 每次打开都从收起态开始，避免沿用上一轮遗留的下拉状态。
	setKanbanPickerMenuOpen(s, false)
	s.invalidate()
}

// closeKanbanNewTaskSheet 关闭新建任务弹窗，并清理弹窗内项目下拉的展开状态。
func closeKanbanNewTaskSheet(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	ks.showNewTask = false
	kanbanMu.Unlock()
	setKanbanPickerMenuOpen(s, false)
	modalDragReset(modalDragKanbanNewTask)
	s.invalidate()
}

// openKanbanNewGoalSheet 打开新建目标弹窗。
func openKanbanNewGoalSheet(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	if ks.newGoalProjectID == "" {
		ks.newGoalProjectID = ks.projectID
	}
	ks.showNewGoal = true
	ks.showNewTask = false
	kanbanMu.Unlock()
	setKanbanPickerMenuOpen(s, false)
	s.invalidate()
}

// closeKanbanNewGoalSheet 关闭新建目标弹窗。
func closeKanbanNewGoalSheet(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	ks.showNewGoal = false
	kanbanMu.Unlock()
	setKanbanPickerMenuOpen(s, false)
	modalDragReset(modalDragKanbanNewGoal)
	s.invalidate()
}

// kanbanSheetLabel 渲染弹窗里的字段名。
func kanbanSheetLabel(key, text string) {
	ui.Text(text).
		Label(key).
		Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText()})
}

// kanbanModalPickOption 是弹窗内项目下拉的一行的展示信息。
type kanbanModalPickOption struct {
	ID   string
	Name string
	// Hint 是与其他项目重名时附加的区分信息（父目录名或路径尾段），为空时不显示。
	Hint string
}

// kanbanProjectDisplayName 返回项目的展示名，空名回退为「未命名项目」。
func kanbanProjectDisplayName(p Project) string {
	if name := strings.TrimSpace(p.Name); name != "" {
		return name
	}
	return locale.T("swmUnnamedProject")
}

// kanbanProjectListOptions 把项目列表转换成下拉可选行：过滤掉路径为空的项目
// （会显示成「/」的无效项），并在展示名重复时追加父目录名或路径尾段作为区分。
func kanbanProjectListOptions(projects []Project) []kanbanModalPickOption {
	valid := make([]Project, 0, len(projects))
	counts := make(map[string]int, len(projects))
	for _, p := range projects {
		if p.ID == "" || strings.TrimSpace(p.Path) == "" {
			continue
		}
		valid = append(valid, p)
		counts[kanbanProjectDisplayName(p)]++
	}
	opts := make([]kanbanModalPickOption, 0, len(valid))
	for _, p := range valid {
		name := kanbanProjectDisplayName(p)
		opt := kanbanModalPickOption{ID: p.ID, Name: name}
		if counts[name] > 1 {
			opt.Hint = kanbanProjectHint(p.Path)
		}
		opts = append(opts, opt)
	}
	return opts
}

// kanbanProjectHint 取项目路径的父目录名（新建项目默认以仓库目录名为名称，
// 重名时父目录最能区分），取不到时回退到路径尾段。
func kanbanProjectHint(path string) string {
	parent := filepath.Dir(strings.TrimRight(path, "/"))
	if base := filepath.Base(parent); base != "" && base != "." && base != "/" {
		return base
	}
	return filepath.Base(path)
}

// kanbanSheetProjectPicker 渲染新建弹窗里的项目选择：显示当前项目名，点击在下方展开项目列表。
// 弹窗内的下拉使用独立的开关状态与浮层，不与看板头部的项目菜单共用；
// 选中、点外部、按 Esc 关闭弹窗时都会清理该状态。
func kanbanSheetProjectPicker(s *chatState, projectID string, onSelect func(string)) {
	s.mu.Lock()
	projects := append([]Project(nil), s.projects...)
	s.mu.Unlock()
	projects = withoutProjects(projects, s.stewardProjectID(), s.chatsProjectID())
	opts := kanbanProjectListOptions(projects)

	kst := getKanbanModalState(s)
	if kst == nil {
		return
	}
	kanbanModalMu.Lock()
	open := kst.pickerMenuOpen
	kanbanModalMu.Unlock()
	nextOpen := !open

	name := locale.T("swmSelectProject")
	for _, opt := range opts {
		if opt.ID == projectID {
			name = opt.Name
			break
		}
	}

	ui.Column().Key("kanban-sheet-project").Style(ui.Style{Gap: Space1}).Children(func() {
		btn := ui.ButtonBase().Key("kanban-sheet-project-toggle").
			Label(locale.T("swmProject")).
			Style(ui.Style{Width: style.Fill, Height: style.Px(
				ControlMD), Padding: style.Pad(

				0, Space3), Radius: RadiusSM, Align: style.Center, Gap: Space2, Cursor: style.CursorPointer, Background: ThemeOverlay(0.06)}).
			// 点按钮只负责开合；关闭统一走下面的 appPopover（点外部 / Esc 也会写回该状态）。
			OnClick(func() {
				setKanbanPickerMenuOpen(s, nextOpen)
			})
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(scale, scale)
		btn.Children(func() {
			ui.Icon(IconFolder()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
			ui.Text(name).
				Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 1})
			ui.Icon(IconChevronDown()).Style(ui.Style{Width: 10, Height: 10, TextColor: ThemeSecondaryText()})
		})

		if !open || len(opts) == 0 {
			return
		}
		items := make([]searchListItem, 0, len(opts))
		for _, opt := range opts {
			items = append(items, searchListItem{
				ID:       opt.ID,
				Title:    opt.Name,
				Trailing: opt.Hint,
				Checked:  opt.ID == projectID,
			})
		}
		opened := true
		const pickerMenuWidth float32 = 320
		// 列表上限由 searchList 默认 MaxHeight(360) 控制，整体加上搜索框与内边距不超过 404。
		pickerMenuMaxHeight := 360 + ControlMD + Space2*2 + Space1
		anchoredMenu("kanban-sheet-project-menu", btn, &opened, func() {
			setKanbanPickerMenuOpen(s, false)
		}, pickerMenuWidth, pickerMenuWidth, pickerMenuMaxHeight, func() {
			popoverCard(ui.Column().Key("kanban-sheet-project-menu-card")).
				Style(ui.Style{Width: style.Px(pickerMenuWidth), Padding: style.Pad(
					Space2), Gap: Space1}).
				Children(func() {
					searchList(searchListProps{
						Key:         "kanban-sheet-project",
						Label:       locale.T("swmSearchProjects"),
						Placeholder: locale.T("swmSelectProjectPlaceholder"),
						Empty:       locale.T("swmNoMatchingProjects"),
						Items:       items,
						State:       &kst.pickerList,
						OnSelect: func(id string) {
							setKanbanPickerMenuOpen(s, false)
							onSelect(id)
						},
						OnDismiss: func() {
							setKanbanPickerMenuOpen(s, false)
						},
						Invalidate: s.invalidate,
					})
				})
		})
	})
}

// renderKanbanNewTaskSheet 渲染新建任务弹窗（宽 540、内边距 20，
// 标题 / 项目 / 需求与备注三项，右上角取消，右下角「保存任务」，标题与备注都为空时不可提交）。
// 落盘字段只保留 Client.CreateTask 支持的 projectID、title、notes。
func renderKanbanNewTaskSheet(s *chatState) {
	c := ui.Current()
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	show := ks.showNewTask
	title := ks.newTaskTitle
	notes := ks.newTaskNotes
	projectID := ks.newTaskProjectID
	busy, errMsg := ks.newTaskBusy, ks.newTaskErr
	kanbanMu.Unlock()
	if !show {
		modalDragReset(modalDragKanbanNewTask)
		return
	}

	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragKanbanNewTask, 540, 480, min(360, max(0, winW-modalDragPanelInset)), min(240, max(0, winH-modalDragPanelInset)), winW, winH)
	open := true
	Sheet(SheetProps{Key: modalDragKanbanNewTask, PanelKey: "kanban-new-task-sheet", PanelLabel: "kanban-new-task-sheet", CardKey: "kanban-new-task-card", Label: "kanban-new-task-card", Open: &open, Width: width, Height: height}, func() {
		ui.Column().Style(ui.Style{Width: style.Fill, Grow: 1, Padding: style.Pad(Space6), Gap: Space5}).Children(func() {
			// 标题行：标题 + 右上角取消，整行兼作弹窗的拖拽把手
			modalDragHandle(modalDragKanbanNewTask, ui.Row().Key("kanban-new-task-header").
				Style(ui.Style{Width: style.Fill, Align: style.Center}).
				Children(func() {
					ui.Text(locale.T("swmKanbanNewTask")).
						Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), Grow: 1})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Label:   "kanban-new-task-cancel",
						Variant: ButtonSecondary,
						OnClick: func() {
							closeKanbanNewTaskSheet(s)
						},
					})
				}))

			ui.ScrollView().Key("kanban-new-task-scroll").Style(ui.Style{Width: style.Fill, Grow: 1}).Children(func() {
				ui.Column().Key("kanban-new-task-fields").Style(ui.Style{Width: style.Fill, Gap: Space5}).Children(func() {
					// 任务标题（可留空，由备注自动生成标题）
					ui.Column().Key("kanban-new-task-title-field").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
						taskTitle := locale.T("swmKanbanTaskTitle")
						kanbanSheetLabel(taskTitle, taskTitle)
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ks.newTaskTitle in a *ui.Signal and pass it
						input := ui.TextInput(&ks.newTaskTitle).Key("kanban-new-task-title").
							Label("kanban-new-task-title").
							Placeholder(locale.T("swmKanbanTitlePlaceholder")).
							Style(ui.Style{Width: style.Fill}).
							AutoFocus()
						// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
						if input.Changed() {
							kanbanMu.Lock()
							ks.newTaskVersion++
							kanbanMu.Unlock()
						}
					})

					// 项目
					ui.Column().Key("kanban-new-task-project-field").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
						projLabel := locale.T("swmProject")
						kanbanSheetLabel(projLabel, projLabel)
						kanbanSheetProjectPicker(s, projectID, func(id string) {
							kanbanMu.Lock()
							ks.newTaskProjectID = id
							ks.newTaskVersion++
							kanbanMu.Unlock()
							s.invalidate()
						})
					})

					// 需求与备注（多行）
					ui.Column().Key("kanban-new-task-notes-field").Style(ui.Style{Width: style.Fill, Gap: Space2}).Children(func() {
						notesLabel := locale.T("swmKanbanNotesLabel")
						kanbanSheetLabel(notesLabel, notesLabel)
						// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep ks.newTaskNotes in a *ui.Signal and pass it
						// TODO(mygo 1.0): .Lines is not in 1.0: see docs/ui/migration.md
						input := ui.TextArea(&ks.newTaskNotes).Key("kanban-new-task-notes").
							Label("kanban-new-task-notes").
							Lines(4, 6).
							Style(ui.Style{Width: style.Fill})
						// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
						if input.Changed() {
							kanbanMu.Lock()
							ks.newTaskVersion++
							kanbanMu.Unlock()
						}
					})

				})
			})
			// 底部：保存任务
			ui.Row().Key("kanban-new-task-footer").
				Style(ui.Style{Width: style.Fill, Align: style.Center}).
				Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if errMsg != "" {
						ui.Text(errMsg).Style(ui.Style{TextColor: ThemeDanger()})
					}
					ui.Box().Key("kanban-new-task-footer-spacer").Style(ui.Style{Grow: 1})
					saveTask := locale.T("swmKanbanSaveTask")
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:     saveTask,
						Label:    saveTask,
						Variant:  ButtonPrimary,
						Disabled: busy || (strings.TrimSpace(title) == "" && strings.TrimSpace(notes) == ""),
						OnClick: func() {
							submitKanbanNewTask(s)
						},
					})
				})
		})
		modalResizeGrips(modalDragKanbanNewTask, width, height)
	})

	if !open {
		closeKanbanNewTaskSheet(s)
	}
}

// submitKanbanNewTask 校验并提交新建任务：标题留空时用备注首行生成标题。
func submitKanbanNewTask(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	title := strings.TrimSpace(ks.newTaskTitle)
	notes := strings.TrimSpace(ks.newTaskNotes)
	projectID := ks.newTaskProjectID
	kanbanMu.Unlock()

	if projectID == "" {
		s.setToast(locale.T("swmToastSelectProject"))
		return
	}
	if title == "" {
		title = notes
		if idx := strings.IndexAny(title, "\r\n"); idx >= 0 {
			title = title[:idx]
		}
		runes := []rune(strings.TrimSpace(title))
		if len(runes) > 48 {
			runes = runes[:48]
		}
		title = strings.TrimSpace(string(runes))
		if title == "" {
			title = locale.T("swmUnnamedTask")
		}
	}

	s.createTask(projectID, title, notes)
}

// renderKanbanNewGoalSheet 渲染新建目标弹窗（宽 560、内边距 24，
// 标题与说明、大字 Prompt 输入卡、选项行、右下角「规划目标 ⌘↩」）。
// 依赖 mcode 的 CreateGoal(projectID, prompt)，选项行只展示默认策略，不参与落盘。
func renderKanbanNewGoalSheet(s *chatState) {
	c := ui.Current()
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	show := ks.showNewGoal
	prompt := ks.newGoalPrompt
	projectID := ks.newGoalProjectID
	busy, errMsg := ks.newGoalBusy, ks.newGoalErr
	kanbanMu.Unlock()
	if !show {
		modalDragReset(modalDragKanbanNewGoal)
		return
	}

	canCreate := !busy && projectID != "" && strings.TrimSpace(prompt) != ""
	winW, winH := c.Size()
	width, height := modalResizeSize(modalDragKanbanNewGoal, 560, 520, min(360, max(0, winW-modalDragPanelInset)), min(240, max(0, winH-modalDragPanelInset)), winW, winH)

	open := true
	Sheet(SheetProps{Key: modalDragKanbanNewGoal, PanelKey: "kanban-new-goal-sheet", PanelLabel: "kanban-new-goal-sheet", CardKey: "kanban-new-goal-card", Label: "kanban-new-goal-card", Open: &open, Width: width, Height: height}, func() {
		ui.Column().Style(ui.Style{Width: style.Fill, Grow: 1, Padding: style.Pad(Space7), Gap: Space5}).Children(func() {
			// 头部：标题、说明与关闭，整行兼作弹窗的拖拽把手
			modalDragHandle(modalDragKanbanNewGoal, ui.Row().Key("kanban-new-goal-header").
				Style(ui.Style{Width: style.Fill, Align: style.Start, Gap: Space4}).
				Children(func() {
					ui.Column().Key("kanban-new-goal-header-text").Style(ui.Style{Grow: 1, Gap: Space1}).Children(func() {
						ui.Text(locale.T("swmKanbanNewGoal")).
							Style(ui.Style{FontSize: uiFont(TypePageTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
					})
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Label:   "kanban-new-goal-cancel",
						Variant: ButtonSecondary,
						OnClick: func() {
							closeKanbanNewGoalSheet(s)
						},
					})
				}))

			ui.ScrollView().Key("kanban-new-goal-scroll").Style(ui.Style{Width: style.Fill, Grow: 1}).Children(func() {
				ui.Column().Key("kanban-new-goal-fields").Style(ui.Style{Width: style.Fill, Gap: Space5}).Children(func() {
					// Prompt 输入卡：多行输入 + 底部工具栏（项目选择）
					// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
					ui.Column().Key("kanban-new-goal-prompt-card").
						Style(ui.Style{Width: style.Fill, Radius: RadiusXL, Background: ThemeOverlay(0.04), BorderWidth: 1, BorderColor: ThemeOverlay(0.10)}).
						Children(func() {
							// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep ks.newGoalPrompt in a *ui.Signal and pass it
							// TODO(mygo 1.0): .Lines is not in 1.0: see docs/ui/migration.md
							input := ui.TextArea(&ks.newGoalPrompt).Key("kanban-new-goal-prompt").
								Label("kanban-new-goal-prompt").
								Placeholder(locale.T("swmGoalPromptPlaceholder")).
								Style(ui.Style{FontSize: uiFont(TypeProse), Width: style.Fill}).Lines(5, 9).
								AutoFocus()
							// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
							if input.Changed() {
								ks.newGoalVersion++
							}
							ui.Row().Key("kanban-new-goal-toolbar").
								Style(ui.Style{Width: style.Fill, Padding: style.Pad(
									Space3, Space3), Borders: style.Pad(

									1, 0, 0, 0), BorderColor: ThemeOverlay(0.06), Align: style.Center}).
								Children(func() {
									ui.Column().Key("kanban-new-goal-project").Style(ui.Style{Width: 220}).Children(func() {
										kanbanSheetProjectPicker(s, projectID, func(id string) {
											kanbanMu.Lock()
											ks.newGoalProjectID = id
											ks.newGoalVersion++
											kanbanMu.Unlock()
											s.invalidate()
										})
									})
								})
						})

				})
			})
			// 底部：说明 + 规划目标
			ui.Row().Key("kanban-new-goal-footer").
				Style(ui.Style{Width: style.Fill, Align: style.Center}).
				Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if errMsg != "" {
						ui.Text(errMsg).Style(ui.Style{TextColor: ThemeDanger()})
					}
					ui.Box().Style(ui.Style{Grow: 1})
					planGoal := locale.T("swmGoalPlanAction")
					// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
					Button(ButtonOpts{
						Text:     planGoal,
						Label:    planGoal,
						Variant:  ButtonPrimary,
						Size:     ControlLG,
						Disabled: !canCreate,
						OnClick: func() {
							submitKanbanNewGoal(s)
						},
					})
				})
		})
		modalResizeGrips(modalDragKanbanNewGoal, width, height)
	})

	if !open {
		closeKanbanNewGoalSheet(s)
	}
}

// kanbanGoalOptionPill 渲染目标弹窗里的选项胶囊，只做展示。
func kanbanGoalOptionPill(key, label string, on bool) {
	tone := ToneNeutral
	if on {
		tone = ToneAccent
	}
	Capsule(CapsuleProps{
		Key:      key,
		Text:     label,
		Icon:     IconCheck(),
		Tone:     tone,
		Size:     ControlSM,
		Selected: on,
	})
}

// submitKanbanNewGoal 校验并提交新建目标。
func submitKanbanNewGoal(s *chatState) {
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	prompt := strings.TrimSpace(ks.newGoalPrompt)
	projectID := ks.newGoalProjectID
	kanbanMu.Unlock()

	if projectID == "" {
		s.setToast(locale.T("swmToastSelectProject"))
		return
	}
	if prompt == "" {
		s.setToast(locale.T("swmToastGoalPromptEmpty"))
		return
	}

	s.createGoal(projectID, prompt)
}
