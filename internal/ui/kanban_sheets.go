package mcodeui

import (
	"path/filepath"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const kanbanPickerChevronSize float32 = 10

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
	s.invalidateKanban()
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
	s.invalidateKanban()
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
	s.invalidateKanban()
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
	s.invalidateKanban()
}

// kanbanSheetLabel 渲染弹窗里的字段名。
func kanbanSheetLabel(key, text string) {
	ui.Text(text).
		Label(key).
		Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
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
func kanbanSheetProjectPicker(s *chatState, projectID *ui.Signal[string], onSelect func(string)) {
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
	initOpen := kst.pickerMenuOpen
	kanbanModalMu.Unlock()
	openSig := ui.NewSignal(initOpen)
	ui.WatchFunc(func() bool {
		kanbanStateSignal(s).Get()
		kanbanModalMu.Lock()
		o := kst.pickerMenuOpen
		kanbanModalMu.Unlock()
		return o
	}, func(o, _ bool) {
		openSig.Set(o)
	}, nil)
	watchChange(openSig.Get, func(on, _ bool) {
		setKanbanPickerMenuOpen(s, on)
	})

	selectedName := func() string {
		pid := ""
		if projectID != nil {
			pid = projectID.Get()
		}
		for _, opt := range opts {
			if opt.ID == pid {
				return opt.Name
			}
		}
		return locale.T("swmSelectProject")
	}

	ui.Column().Key("kanban-sheet-project").Style(style.Gap(Space1)).Children(func() {
		btn := ui.ButtonBase().Key("kanban-sheet-project-toggle").
			Label(locale.T("swmProject")).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill), style.Height(ControlMD),
					style.Padding(0, Space3), style.Radius(RadiusSM),
					style.Align(style.Center), style.Gap(Space2), style.Cursor(style.CursorPointer),
					style.Background(ThemeOverlay(0.06)), composerPressStyle(true),
				)
			})).
			// 点按钮只负责开合；关闭统一走下面的 anchoredMenu（点外部 / Esc 也会写回该状态）。
			OnClick(func() {
				next := togglePopoverOpen(openSig)
				setKanbanPickerMenuOpen(s, next)
			})
		btn.Children(func() {
			ui.Icon(IconFolder()).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
			}))
			ui.Text(selectedName).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
				}))
			ui.Icon(IconChevronDown()).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(kanbanPickerChevronSize), style.Height(kanbanPickerChevronSize), style.TextColor(ThemeSecondaryText()))
			}))
		})

		if len(opts) == 0 {
			return
		}
		const pickerMenuWidth float32 = 320
		// 列表上限由 searchList 默认 MaxHeight(360) 控制，整体加上搜索框与内边距不超过 404。
		pickerMenuMaxHeight := 360 + ControlMD + Space2*2 + Space1
		anchoredMenu("kanban-sheet-project-menu", btn, openSig, func() {
			setKanbanPickerMenuOpen(s, false)
		}, pickerMenuWidth, pickerMenuWidth, pickerMenuMaxHeight, func() {
			pid := ""
			if projectID != nil {
				pid = projectID.Peek()
			}
			items := make([]searchListItem, 0, len(opts))
			for _, opt := range opts {
				items = append(items, searchListItem{
					ID:       opt.ID,
					Title:    opt.Name,
					Trailing: opt.Hint,
					Checked:  opt.ID == pid,
				})
			}
			popoverCard(ui.Column().Key("kanban-sheet-project-menu-card")).
				Style(style.Width(pickerMenuWidth), style.Padding(Space2), style.Gap(Space1)).
				Children(func() {
					searchList(searchListProps{
						Key:         "kanban-sheet-project",
						Label:       locale.T("swmSearchProjects"),
						Placeholder: locale.T("swmSelectProjectPlaceholder"),
						Empty:       locale.T("swmNoMatchingProjects"),
						Items:       items,
						State:       &kst.pickerList,
						OnSelect: func(id string) {
							openSig.Set(false)
							setKanbanPickerMenuOpen(s, false)
							onSelect(id)
						},
						OnDismiss: func() {
							openSig.Set(false)
							setKanbanPickerMenuOpen(s, false)
						},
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
	if s != nil {
		s.bindUIContext(c)
	}
	ks := getKanbanState(s)
	if ks == nil {
		return
	}
	kanbanMu.Lock()
	initShow := ks.showNewTask
	initProjectID := ks.newTaskProjectID
	kanbanMu.Unlock()

	openSig := ui.NewSignal(initShow)
	projectIDSig := ui.NewSignal(initProjectID)
	busySig := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		busy := ks.newTaskBusy
		kanbanMu.Unlock()
		return busy
	})
	errSig := ui.NewMemo(func() string {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		errMsg := ks.newTaskErr
		kanbanMu.Unlock()
		return errMsg
	})

	type newTaskSync struct {
		show bool
		pid  string
	}
	ui.WatchFunc(func() newTaskSync {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		show, pid := ks.showNewTask, ks.newTaskProjectID
		kanbanMu.Unlock()
		return newTaskSync{show: show, pid: pid}
	}, func(v, _ newTaskSync) {
		if !v.show {
			modalDragReset(modalDragKanbanNewTask)
		}
		openSig.Set(v.show)
		projectIDSig.Set(v.pid)
	}, nil)
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			closeKanbanNewTaskSheet(s)
		}
	})

	winSize := c.Size()
	sz := winSize.Peek()
	width, height := modalResizeSize(modalDragKanbanNewTask, 540, 480, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)

	Sheet(SheetProps{Key: modalDragKanbanNewTask, PanelKey: "kanban-new-task-sheet", PanelLabel: "kanban-new-task-sheet", CardKey: "kanban-new-task-card", Label: "kanban-new-task-card", Open: openSig, Width: width, Height: height}, func() {
		kanbanMu.Lock()
		initTitle := ks.newTaskTitle
		initNotes := ks.newTaskNotes
		kanbanMu.Unlock()
		titleSig := ui.NewSignal(initTitle)
		notesSig := ui.NewSignal(initNotes)
		watchChange(titleSig.Get, func(v, _ string) {
			kanbanMu.Lock()
			ks.newTaskTitle = v
			ks.newTaskVersion++
			kanbanMu.Unlock()
		})
		watchChange(notesSig.Get, func(v, _ string) {
			kanbanMu.Lock()
			ks.newTaskNotes = v
			ks.newTaskVersion++
			kanbanMu.Unlock()
		})

		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Padding(Space6), style.Gap(Space5)).Children(func() {
			// 标题行：标题 + 右上角取消，整行兼作弹窗的拖拽把手
			modalDragHandle(modalDragKanbanNewTask, ui.Row().Key("kanban-new-task-header").
				Style(style.Width(style.Fill), style.Align(style.Center), modalDragHandleStyle).
				Children(func() {
					ui.Text(locale.T("swmKanbanNewTask")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.Grow(1))
						}))
					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Label:   "kanban-new-task-cancel",
						Variant: ButtonSecondary,
						OnClick: func() {
							openSig.Set(false)
						},
					})
				}))

			ui.ScrollView().Key("kanban-new-task-scroll").Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
				ui.Column().Key("kanban-new-task-fields").Style(style.Width(style.Fill), style.Gap(Space5)).Children(func() {
					// 任务标题（可留空，由备注自动生成标题）
					ui.Column().Key("kanban-new-task-title-field").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
						taskTitle := locale.T("swmKanbanTaskTitle")
						kanbanSheetLabel(taskTitle, taskTitle)
						ui.TextInput(titleSig).
							Placeholder(locale.T("swmKanbanTitlePlaceholder")).
							Key("kanban-new-task-title").
							Label("kanban-new-task-title").
							Style(style.Width(style.Fill)).
							AutoFocus()
					})

					// 项目
					ui.Column().Key("kanban-new-task-project-field").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
						projLabel := locale.T("swmProject")
						kanbanSheetLabel(projLabel, projLabel)
						kanbanSheetProjectPicker(s, projectIDSig, func(id string) {
							projectIDSig.Set(id)
							kanbanMu.Lock()
							ks.newTaskProjectID = id
							ks.newTaskVersion++
							kanbanMu.Unlock()
							s.invalidateKanban()
						})
					})

					// 需求与备注（多行）
					ui.Column().Key("kanban-new-task-notes-field").Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
						notesLabel := locale.T("swmKanbanNotesLabel")
						kanbanSheetLabel(notesLabel, notesLabel)
						notesLineH := uiFont(TypeBody) * 1.4
						ui.TextArea(notesSig).Key("kanban-new-task-notes").
							Label("kanban-new-task-notes").
							Style(style.Width(style.Fill), style.MinHeight(notesLineH*4+Space4), style.MaxHeight(notesLineH*6+Space4))
					})

				})
			})
			// 底部：保存任务
			ui.Row().Key("kanban-new-task-footer").
				Style(style.Width(style.Fill), style.Align(style.Center)).
				Children(func() {
					ui.Show(func() bool { return errSig.Get() != "" }, func() {
						ui.Text(errSig.Get).Style(style.Dynamic(func() style.Attr { return style.TextColor(ThemeDanger()) }))
					})
					ui.Box().Key("kanban-new-task-footer-spacer").Style(style.Grow(1))
					saveTask := locale.T("swmKanbanSaveTask")
					Button(ButtonOpts{
						Text:    saveTask,
						Label:   saveTask,
						Variant: ButtonPrimary,
						Disabled: func() bool {
							return busySig.Get() || (strings.TrimSpace(titleSig.Get()) == "" && strings.TrimSpace(notesSig.Get()) == "")
						},
						OnClick: func() {
							submitKanbanNewTask(s)
						},
					})
				})
		})
		modalResizeGrips(modalDragKanbanNewTask, width, height)
	})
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
	initShow := ks.showNewGoal
	initProjectID := ks.newGoalProjectID
	kanbanMu.Unlock()

	openSig := ui.NewSignal(initShow)
	projectIDSig := ui.NewSignal(initProjectID)
	busySig := ui.NewMemo(func() bool {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		busy := ks.newGoalBusy
		kanbanMu.Unlock()
		return busy
	})
	errSig := ui.NewMemo(func() string {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		errMsg := ks.newGoalErr
		kanbanMu.Unlock()
		return errMsg
	})

	type newGoalSync struct {
		show bool
		pid  string
	}
	ui.WatchFunc(func() newGoalSync {
		kanbanStateSignal(s).Get()
		kanbanMu.Lock()
		show, pid := ks.showNewGoal, ks.newGoalProjectID
		kanbanMu.Unlock()
		return newGoalSync{show: show, pid: pid}
	}, func(v, _ newGoalSync) {
		if !v.show {
			modalDragReset(modalDragKanbanNewGoal)
		}
		openSig.Set(v.show)
		projectIDSig.Set(v.pid)
	}, nil)
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			closeKanbanNewGoalSheet(s)
		}
	})

	winSize := c.Size()
	sz := winSize.Peek()
	width, height := modalResizeSize(modalDragKanbanNewGoal, 560, 520, min(360, max(0, sz.Width-modalDragPanelInset)), min(240, max(0, sz.Height-modalDragPanelInset)), sz.Width, sz.Height)

	Sheet(SheetProps{Key: modalDragKanbanNewGoal, PanelKey: "kanban-new-goal-sheet", PanelLabel: "kanban-new-goal-sheet", CardKey: "kanban-new-goal-card", Label: "kanban-new-goal-card", Open: openSig, Width: width, Height: height}, func() {
		kanbanMu.Lock()
		initPrompt := ks.newGoalPrompt
		kanbanMu.Unlock()
		promptSig := ui.NewSignal(initPrompt)
		watchChange(promptSig.Get, func(v, _ string) {
			kanbanMu.Lock()
			ks.newGoalPrompt = v
			ks.newGoalVersion++
			kanbanMu.Unlock()
		})

		ui.Column().Style(style.Width(style.Fill), style.Grow(1), style.Padding(Space7), style.Gap(Space5)).Children(func() {
			// 头部：标题、说明与关闭，整行兼作弹窗的拖拽把手
			modalDragHandle(modalDragKanbanNewGoal, ui.Row().Key("kanban-new-goal-header").
				Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space4), modalDragHandleStyle).
				Children(func() {
					ui.Column().Key("kanban-new-goal-header-text").Style(style.Grow(1), style.Gap(Space1)).Children(func() {
						ui.Text(locale.T("swmKanbanNewGoal")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypePageTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
							}))
					})
					Button(ButtonOpts{
						Text:    locale.T("commonCancel"),
						Label:   "kanban-new-goal-cancel",
						Variant: ButtonSecondary,
						OnClick: func() {
							openSig.Set(false)
						},
					})
				}))

			ui.ScrollView().Key("kanban-new-goal-scroll").Style(style.Width(style.Fill), style.Grow(1)).Children(func() {
				ui.Column().Key("kanban-new-goal-fields").Style(style.Width(style.Fill), style.Gap(Space5)).Children(func() {
					// Prompt 输入卡：多行输入 + 底部工具栏（项目选择）
					ui.Column().Key("kanban-new-goal-prompt-card").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Width(style.Fill), style.Radius(RadiusXL), style.Background(ThemeOverlay(0.04)), style.BorderWidth(1), style.BorderColor(ThemeOverlay(0.10)))
						})).
						Children(func() {
							promptLineH := uiFont(TypeProse) * 1.4
							ui.TextArea(promptSig).
								Placeholder(locale.T("swmGoalPromptPlaceholder")).
								Key("kanban-new-goal-prompt").
								Label("kanban-new-goal-prompt").
								Style(style.FontSize(uiFont(TypeProse)), style.Width(style.Fill), style.MinHeight(promptLineH*5+Space4), style.MaxHeight(promptLineH*9+Space4)).
								AutoFocus()
							ui.Row().Key("kanban-new-goal-toolbar").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(style.Fill), style.Padding(Space3, Space3), style.BorderColor(ThemeOverlay(0.06)), style.Align(style.Center), style.BorderWidth(1, 0, 0, 0))
								})).
								Children(func() {
									ui.Column().Key("kanban-new-goal-project").Style(style.Width(220)).Children(func() {
										kanbanSheetProjectPicker(s, projectIDSig, func(id string) {
											projectIDSig.Set(id)
											kanbanMu.Lock()
											ks.newGoalProjectID = id
											ks.newGoalVersion++
											kanbanMu.Unlock()
											s.invalidateKanban()
										})
									})
								})
						})

				})
			})
			// 底部：说明 + 规划目标
			ui.Row().Key("kanban-new-goal-footer").
				Style(style.Width(style.Fill), style.Align(style.Center)).
				Children(func() {
					ui.Show(func() bool { return errSig.Get() != "" }, func() {
						ui.Text(errSig.Get).Style(style.Dynamic(func() style.Attr { return style.TextColor(ThemeDanger()) }))
					})
					ui.Box().Style(style.Grow(1))
					planGoal := locale.T("swmGoalPlanAction")
					Button(ButtonOpts{
						Text:    planGoal,
						Label:   planGoal,
						Variant: ButtonPrimary,
						Size:    ControlLG,
						Disabled: func() bool {
							return busySig.Get() || projectIDSig.Get() == "" || strings.TrimSpace(promptSig.Get()) == ""
						},
						OnClick: func() {
							submitKanbanNewGoal(s)
						},
					})
				})
		})
		modalResizeGrips(modalDragKanbanNewGoal, width, height)
	})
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
		Selected: func() bool { return on },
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
