package mcodeui

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// sidebarSlideDuration 是侧边栏显示/隐藏过渡的时长。
const sidebarSlideDuration = 220 * time.Millisecond

// sidebarAnimatedWidth 计算侧边栏过渡动画中当前帧的裁切宽度。
// target 为展开状态下的侧边栏宽度；progress 为 0..1 的过渡进度，
// 0 表示仍停留在动画起点，1 表示已到达目标状态；
// collapsing 表示目标状态是否为折叠隐藏：折叠时宽度从 target 收缩到 0，展开时从 0 增长到 target。
func sidebarAnimatedWidth(target float32, progress float32, collapsing bool) float32 {
	if target <= 0 {
		return 0
	}
	if progress < 0 {
		progress = 0
	} else if progress > 1 {
		progress = 1
	}
	if collapsing {
		progress = 1 - progress
	}
	return target * progress
}

// Option 配置 Root 的可选参数。
type Option func(*chatState)

// WithPickFolder 注入自定义文件夹选择函数（例如测试时注入假对话框）。
func WithPickFolder(fn func() (string, bool)) Option {
	return func(s *chatState) {
		s.pickFolder = fn
	}
}

// buildRoot 构造独立的 chatState 实例与界面构建闭包。
func buildRoot(client Client, opts ...Option) (*chatState, func()) {
	state := newChatState(client)
	for _, opt := range opts {
		if opt != nil {
			opt(state)
		}
	}
	if state.tasksWindowView != "" {
		return state, tasksRootView(state)
	}
	// 启动时恢复上次持久化的侧边栏宽度与显隐状态。
	// 默认不读写 ui-state.json，只有显式传入 WithUIStatePersistence 的主窗口才恢复，
	// 避免多窗口与测试通过共享数据目录互相污染。
	if uiStatePersistenceEnabled(state) {
		applyUIState(state, loadUIState())
		// 恢复各会话草稿（含附件），首次选中会话时回填输入框。
		applyComposerDrafts(state, loadComposerDrafts())
	}
	scriptLoading := false
	attentionPrewarmed := false

	currentWorkspaceView := func() string {
		ws := getWorkspaceState(state)
		if ws == nil {
			return "chat"
		}
		workspaceMu.Lock()
		v := ws.view
		workspaceMu.Unlock()
		return v
	}

	view := func() {
		c := ui.Current()
		applyAppTheme()
		state.bindUIContext(c)
		if st := getChatSettings(state); st != nil {
			st.bindUI(c)
		}
		state.init()

		winSize := c.Size()
		layoutSig := state.sidebarLayoutSignal()
		sidebarCollapsedSig := ui.NewMemo(func() bool {
			_ = layoutSig.Get()
			state.mu.Lock()
			v := state.sidebarCollapsed
			state.mu.Unlock()
			return v
		})
		sidebarWidthSig := ui.NewMemo(func() float32 {
			_ = layoutSig.Get()
			winW := winSize.Get().Width
			state.mu.Lock()
			w := clampSidebarWidthForWindow(winW, state.sidebarWidth)
			state.mu.Unlock()
			return w
		})
		workspaceViewSig := ui.NewMemo(func() string {
			_ = kanbanStateSignal(state).Get()
			return currentWorkspaceView()
		})
		inlineSettingsSig := ui.NewMemo(func() *SettingsState {
			_ = sidebarSettingsSignal(state).Get()
			return inlineSettingsWindowState(state)
		})

		// 侧边栏显隐过渡：0 为完全展开、1 为完全折叠，按 ease-out 约 220ms 插值；
		// 展开、动画、折叠三种状态共用同一棵根布局树。
		shell := ui.Column().Key("root-shell").Style(style.Width(style.Fill), style.Height(style.Fill))
		collapse := motionAnimateTo(func() float32 {
			if sidebarCollapsedSig.Get() {
				return 1
			}
			return 0
		}, sidebarSlideDuration, ui.EaseOut)
		ui.Watch(func() float32 { return 1 - collapse.Get() }, func(v, _ float32) {
			setSidebarVisibleProgress(state, v)
		})

		sidebarSlideWidth := func() float32 {
			slide := 1 - collapse.Get()
			settled := collapse.Settled()
			collapsed := sidebarCollapsedSig.Get()
			w := sidebarWidthSig.Get()
			if !settled {
				progress := slide
				if collapsed {
					progress = 1 - slide
				}
				return sidebarAnimatedWidth(w, progress, collapsed)
			}
			if collapsed {
				return 0
			}
			return w
		}

		// renderShell 渲染外壳布局：主区始终挂在 root-shell → root-row → root-main 同一路径下，
		// 外层 Row 必须设 Align(style.Stretch)（Row 默认 Center 会让子项按内容算高、使主区与调宽手柄高度塌缩）。
		renderShell := func(renderSidebarPane, renderMainPane func()) {
			ui.Row().Key("root-row").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch)).Children(func() {
				ui.Show(func() bool { return sidebarSlideWidth() > 0.5 }, func() {
					// 侧边栏内容按目标宽度排版，只有外层裁切宽度随动画变化；
					// 右对齐让内容随宽度收缩向左滑出，而不是被逐帧重新换行。
					ui.Row().Key("root-sidebar").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Width(sidebarSlideWidth()),
								style.MinWidth(0),
								style.NoShrink(true),
								style.Overflow(style.Clip),
								style.Justify(style.End),
							)
						})).
						Children(func() {
							ui.Column().Key("root-sidebar-inner").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.Width(sidebarWidthSig.Get()), style.Height(style.Fill))
								})).
								Children(renderSidebarPane)
						})
					renderSidebarResizeHandle(state)
				})
				ui.Column().Key("root-main").
					Style(style.Grow(1), style.MinWidth(0)).
					Role(ui.RoleMain).
					Label(locale.T("miscMainWorkspaceLabel")).
					Children(renderMainPane)
				ui.Show(func() bool { return collapse.Settled() && sidebarCollapsedSig.Get() }, func() {
					// 折叠态下把窗口左缘的展开热区叠加在主面板之上
					// （绝对定位，不参与布局，不影响展开态）。
					renderSidebarEdgeHandle(state)
				})
			})
		}

		dispatchAction := func(scID string, scIdx int) {
			// 右侧分栏面板（文件、Git、浏览器）的开关由 side_pane.go 的注册表统一派发，
			// toggle-diff 作为 Git Tab 本轮改动快捷入口单独派发。
			if p := sidePaneByAction(scID); p != nil {
				p.toggle(state)
			}
			switch scID {
			case "toggle-diff":
				state.toggleDiffPanel()
			case "toggle-inspector":
				toggleInspector(state)
			case "new-thread":
				state.closeWorkspace()
				state.createNewThread()
			case "new-worktree-thread":
				// 取当前选中会话所属项目（退化为第一个项目），没有项目时提示；
				// 若目标是内置对话项目则建普通会话，不建 worktree。
				if projectID := worktreeTargetProjectID(state); projectID == "" {
					state.setToast(locale.T("miscAddProjectFirst"))
				} else {
					state.closeWorkspace()
					if chatsProjID := state.chatsProjectID(); chatsProjID != "" && projectID == chatsProjID {
						state.createThread(projectID)
					} else {
						state.createThreadInWorktree(projectID)
					}
				}
			case "toggle-terminal":
				toggleTerminal(state)
			case "toggle-plan-mode":
				if currentWorkspaceView() == "chat" {
					state.toggleInteractionMode()
				}
			case "toggle-activity":
				// A-WS：动态视图开关由 sidebar_activity.go 的 toggleActivityView 实现。
				state.toggleActivityView()
			case "run-script":
				state.mu.Lock()
				threadID := state.selectedThreadID
				state.mu.Unlock()
				if threadID != "" && !scriptLoading {
					scriptLoading = true
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
						defer cancel()
						scripts, err := client.Scripts(ctx, threadID)
						c.Post(func() {
							scriptLoading = false
							state.mu.Lock()
							current := state.selectedThreadID == threadID
							state.mu.Unlock()
							if !current {
								return
							}
							switch {
							case err != nil:
								state.setToast(locale.T("miscErrReadScripts", "err", err.Error()))
							case len(scripts) == 0:
								state.setToast(locale.T("miscNoRunnableScripts"))
							default:
								state.runScriptInTerminal(scripts[0])
							}
						})
					}()
				}
			case "select-thread-n":
				visible := state.visibleThreads()
				if scIdx >= 1 && scIdx <= len(visible) {
					state.closeWorkspace()
					state.selectThread(visible[scIdx-1].ID)
				}
			case "previous-thread":
				state.selectAdjacentThread(-1)
			case "next-thread":
				state.selectAdjacentThread(1)
			case "dormant-thread":
				if state.selectedThreadID != "" {
					state.mu.Lock()
					isDormant := false
					for _, th := range state.threads {
						if th.ID == state.selectedThreadID {
							isDormant = th.Dormant
							break
						}
					}
					state.mu.Unlock()
					state.setThreadDormant(state.selectedThreadID, !isDormant)
				}
			case "archive-thread":
				if state.selectedThreadID != "" {
					state.archiveThread(state.selectedThreadID)
				}
			case "forward-thread":
				// 没有选中会话或会话不在列表里时 forwardSelectedThread 返回 false，不做任何事。
				state.forwardSelectedThread()
			case "open-settings":
				state.closeShortcutHelp()
				openSettingsWindow(state, "")
			case "open-about":
				state.closeShortcutHelp()
				openSettingsWindow(state, "about")
			case "check-update":
				state.closeShortcutHelp()
				openAboutAndCheckUpdate(state)
			case "show-shortcuts":
				state.toggleShortcutHelp()
			case "jump-to-latest":
				// 与时间线上「跳到最新」按钮共用 chatState 上的同一方法。
				state.jumpChatToLatest(state.selectedThreadID)
			case "open-attention-inbox":
				state.toggleAttentionInbox()
			case "steward-start-topic":
				state.openStewardThread()
			case "add-project":
				state.promptAddProject()
			case "close-file-tab":
				// ⌘W：文件面板正在预览时先关预览；没有预览时菜单项直接关闭窗口，不会派发到这里。
				fileManagerCloseActiveTab(state)
			case "toggle-context":
				state.toggleContextPanel()
				state.applyPendingContextToggle()
			case "toggle-memory":
				state.toggleMemoryPanel()
			case "command-palette":
				if !clearFocusedTerminal(state) {
					togglePalette(state)
				}
			case "find-in-thread":
				// 终端、网页预览或文件预览聚焦时优先打开对应搜索条；否则打开会话内查找条（由 chat_find.go 渲染）。
				if !openTerminalSearchIfFocused(state) && !openPreviewFindIfFocused(state) && !openFileManagerFindIfFocused(state) && !openArtifactsSearchIfFocused(state) {
					state.openChatFind()
				}
			case "toggle-sidebar":
				toggleSidebarPersisted(state)
			case "stop-reply":
				state.interruptCurrent()
			}
			state.syncContextProject(false)
		}

		runPending := func() {
			// 检查是否有来自后台 goroutine 的错误信息，并在 UI 主线程中弹出 Toast。
			state.mu.Lock()
			toastMsg := state.toastMessage
			if toastMsg != "" {
				state.toastMessage = ""
			}
			state.mu.Unlock()
			if toastMsg != "" {
				c.Toast(toastMsg)
			}
			for {
				scID, scIdx, ok := state.popPendingAction()
				if !ok {
					break
				}
				dispatchAction(scID, scIdx)
			}
			// 项目文档弹窗（快捷键 ⇧⌘K 与标题栏按钮经 toggleContextPanel 打开/关闭）。
			state.applyPendingContextToggle()
		}

		shell.Children(func() {
			ui.Watch(state.revisionSignal(&state.rootActionsPub).Get, func(_, _ uint64) {
				runPending()
			})
			ui.Watch(kanbanStateSignal(state).Get, func(_, _ uint64) {
				state.applyWorkspaceUpdates()
			})
			ui.Watch(func() string {
				_ = stewardStateSignal(state).Get()
				st := getStewardOpenState(state)
				st.mu.Lock()
				defer st.mu.Unlock()
				return st.pending
			}, func(_, _ string) { consumeStewardPendingThread(state) })
			contextSig := state.contextPanelSignal()
			ui.Watch(func() string {
				_ = state.selectionSignal().Get()
				_ = state.catalogSignal().Get()
				if !contextSig.Get().open {
					return ""
				}
				return state.getSelectedProjectPath()
			}, func(_, _ string) { state.syncContextProject(false) })
			if takeOnboardingAutoOpen(state) {
				ui.Watch(func() bool { return true }, func(_, _ bool) { openOnboarding(state) })
			}

			// 限制侧边栏宽度在 SidebarMinWidth 与 SidebarMaxWidth 之间（窄窗按主区最小宽度收紧上限）。
			ui.Watch(func() float32 { return winSize.Get().Width }, func(winW, _ float32) {
				state.mu.Lock()
				prev := state.sidebarWidth
				next := clampSidebarWidthForWindow(winW, prev)
				state.sidebarWidth = next
				var post func()
				if next != prev {
					post = state.publishSidebarLayoutLocked()
				}
				state.mu.Unlock()
				if post != nil {
					post()
				}
			})

			shortcutOverridesMu.RLock()
			shortcutList := slices.Clone(registeredShortcutsList)
			shortcutOverridesMu.RUnlock()
			for _, sc := range shortcutList {
				ui.Shortcut(sc.mods, sc.key, func() {
					if id, idx, ok := matchShortcutIn(effectiveShortcutBindings(), sc.mods, sc.key); ok {
						dispatchAction(id, idx)
					}
				})
			}

			// 注册全局快捷键（后注册的优先级高于 dispatchActiveShortcut）。
			isKanbanView := func() bool {
				v := workspaceViewSig.Get()
				return v == "attention" || v == "tasks" || v == "automations"
			}
			ui.Show(isKanbanView, func() {
				ui.Shortcut(ui.Cmd, ui.KeyF, func() {
					kanbanKeyboardSearchFocus(state, true)
				})
			})
			ui.Show(func() bool { return workspaceViewSig.Get() != "chat" }, func() {
				ui.Shortcut(0, ui.KeyEscape, func() {
					v := currentWorkspaceView()
					if v == "chat" {
						return
					}
					// 看板的快速添加与搜索框先消费 Esc（取消输入或清空搜索），工作区保持打开。
					if (v != "attention" && v != "tasks" && v != "automations") ||
						(v == "automations" && !handleAutomationEscape(state) && !consumeKanbanEscape(state)) ||
						((v == "tasks" || v == "attention") && !consumeKanbanEscape(state)) {
						state.closeWorkspace()
					}
				})
			})
			if mods, key, ok := shortcutBindingFor("toggle-sidebar"); ok {
				ui.Shortcut(mods, key, func() {
					toggleSidebarPersisted(state)
				})
			}
			// 命令面板与设置窗口互不遮挡。
			// 终端聚焦时不消费命令面板快捷键，让按键直达终端视图（例如 ⌘K 清屏）。
			if mods, key, ok := shortcutBindingFor("command-palette"); ok {
				ui.Shortcut(mods, key, func() {
					if !terminalFocused(state) {
						togglePalette(state)
					}
				})
			}

			// 整体主工作区内容
			renderMainArea := func() {
				ui.Column().Key("chat-wrapper").Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(style.Fill), style.Height(style.Fill), style.Background(ThemeSurfaceMain()))
				})).Children(func() {
					renderChatArea := func() {
						ui.Column().Key("chat-terminal-col").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
							ui.Column().Key("chat-pane").Style(style.Grow(1), style.MinWidth(0)).Children(func() {
								renderChat(state)
							})
							renderTerminalDock(state)
						})
					}

					ui.Show(func() bool {
						v := workspaceViewSig.Get()
						return v == "chat" || v == "tasks"
					}, func() {
						renderSidePaneSplit(state, renderChatArea)
					}, func() {
						inspectorSuspend(state)
						renderChatArea()
					})
				})
			}

			renderShell(func() {
				renderSidebar(state)
			}, renderMainArea)

			// 仅供没有主事件循环的测试在聊天窗口内渲染设置。
			ui.Dynamic(func() {
				if st := inlineSettingsSig.Get(); st != nil {
					ui.Untrack(func() struct{} {
						ui.Box().Key("settings-inline-window").Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(ThemeWindowBg()))
						})).Children(func() { renderSettingsWindow(st) })
						return struct{}{}
					})
				}
			})

			ui.Watch(workspaceViewSig.Get, func(v, _ string) {
				if v == "attention" && !attentionPrewarmed {
					attentionPrewarmed = true
					refreshStewardOpenDecisions(state)
				} else if v != "attention" && v != "tasks" && v != "automations" {
					attentionPrewarmed = false
				}
			})
			// 任务看板与新建任务 / 新建目标弹窗挂在根层，覆盖侧边栏与主区
			ui.Show(isKanbanView, func() {
				renderKanbanWorkspace(state)
				renderKanbanNewTaskSheet(state)
				renderKanbanNewGoalSheet(state)
			})

			renderSidebarModals(state)
			renderGitHubClonePanel(state)
			renderContextModal(state)
			// 记忆面板（Nowledge）与项目文档同层，盖住侧边栏与主区。
			renderMemoryModal(state)
			// 本地图片大图浮层与上列弹窗同层，盖住侧边栏与主区。
			renderImagePreviewOverlay(state)
			// 表格展开浮窗同层渲染，不受消息列表裁切。
			renderTablePopupOverlay(state)
			// 快捷键浮层最后渲染，盖在其他弹窗之上。
			renderShortcutHelp(state)
			renderOnboardingDialog(state)
			renderCommandPalette(state)
		})
	}

	return state, view
}

// Root 导出原生桌面界面视图构造函数，供 cmd/mcode/main.go 作为 ui.View 的参数调用。
func Root(client Client, opts ...Option) func() {
	_, view := buildRoot(client, opts...)
	return view
}

func (s *chatState) selectAdjacentThread(offset int) bool {
	visible := s.visibleThreads()
	if len(visible) == 0 {
		return false
	}
	s.mu.Lock()
	selected := s.selectedThreadID
	s.mu.Unlock()
	target := 0
	if offset < 0 {
		target = len(visible) - 1
	}
	for i, thread := range visible {
		if thread.ID == selected {
			target = min(max(i+offset, 0), len(visible)-1)
			break
		}
	}
	s.closeWorkspace()
	s.selectThread(visible[target].ID)
	return true
}

// consumeKanbanEscape 按浮层、表单、选择、详情、搜索的顺序处理 Esc。
// 返回 true 表示 Esc 已被看板消费，看板弹窗应保持打开。
// mygo 的窗口级 Esc 先于输入框自身的快捷键收到按键，因此需要在根视图里判断。
func consumeKanbanEscape(s *chatState) bool {
	ks := getKanbanState(s)
	if ks == nil {
		return false
	}
	kanbanMu.Lock()
	consumed := false
	if ks.newMenuOpen {
		ks.newMenuOpen = false
		consumed = true
	} else if ks.showNewTask {
		ks.showNewTask = false
		ks.newTaskTitle = ""
		ks.newTaskNotes = ""
		consumed = true
	} else if ks.showNewGoal {
		ks.showNewGoal = false
		ks.newGoalPrompt = ""
		consumed = true
	} else if ks.quickAddOpen {
		ks.quickAddOpen = false
		ks.quickAddText = ""
		consumed = true
	} else {
		// 两个状态锁不嵌套，避免与看板刷新互相等待。
		selectionEnabled := ks.destination != "automations"
		kanbanMu.Unlock()
		cleared := selectionEnabled && kanbanKeyboardClearSelection(s)
		kanbanMu.Lock()
		if cleared {
			consumed = true
		} else if ks.destination != "automations" && ks.goalDetailOpen && ks.detailTaskID == "" {
			ks.goalDetailOpen = false
			consumed = true
		} else if ks.destination != "automations" && ks.detailDecisionID != "" {
			ks.detailDecisionID = ""
			consumed = true
		} else if ks.destination != "automations" && (ks.detailTaskID != "" || ks.planReviewGoalID != "" || ks.outputsGoalID != "") {
			// 任务详情关闭需恢复焦点及清理相关状态。
			closeTask := ks.detailTaskID != ""
			kanbanMu.Unlock()
			if closeTask {
				s.closeTaskDetail()
			}
			return true
		} else if ks.destination == "automations" && ks.automationSearch != "" {
			ks.automationSearch = ""
			consumed = true
		} else if ks.destination != "automations" && ks.searchText != "" {
			ks.searchText = ""
			consumed = true
		}
	}
	kanbanMu.Unlock()
	if consumed {
		s.invalidate()
	}
	return consumed
}

// worktreeTargetProjectID 返回「在 Worktree 新建会话」的目标项目 ID：
// 优先当前选中会话所属项目，其次第一个项目；没有任何项目时返回空串。
func worktreeTargetProjectID(s *chatState) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selectedThreadID != "" {
		for _, th := range s.threads {
			if th.ID == s.selectedThreadID && th.ProjectID != "" {
				return th.ProjectID
			}
		}
	}
	if len(s.projects) > 0 {
		return s.projects[0].ID
	}
	return ""
}

// visibleThreads 返回侧边栏当前可见的会话列表（按项目遍历与过滤后的顺序）。
func (s *chatState) visibleThreads() []Thread {
	s.mu.Lock()
	collapsed := s.sidebarCollapsed
	s.mu.Unlock()

	sidebarMu.Lock()
	var query string
	if state := sidebarSearch[s]; state != nil {
		if !collapsed && state.visible != nil {
			visible := append([]Thread(nil), state.visible...)
			sidebarMu.Unlock()
			return visible
		}
		query = strings.ToLower(strings.TrimSpace(state.query))
	}
	sidebarMu.Unlock()

	order := sidebarProjectOrder(s)
	s.mu.Lock()
	defer s.mu.Unlock()
	projects := applyProjectOrder(s.projects, order)
	var visible []Thread
	for _, p := range projects {
		if s.collapsedProj[p.ID] {
			continue
		}
		for _, th := range s.threadsByProj[p.ID] {
			if !th.Dormant && !th.IsProvisional && (query == "" || strings.Contains(strings.ToLower(th.Title), query)) {
				visible = append(visible, th)
			}
		}
	}
	return visible
}
