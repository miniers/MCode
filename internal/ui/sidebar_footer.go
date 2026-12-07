package mcodeui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// kanbanBadgeRefreshInterval 是底栏看板待审阅徽标的后台刷新间隔。
const kanbanBadgeRefreshInterval = 30 * time.Second

// sidebarFooterState 维护底栏浮层的展开状态与看板待审阅徽标缓存，按 chatState 附加（同 chatHeaderState）。
// addProjectOpen 绑定在控件上，只在 UI 线程读写；
// kanbanReviewCount、kanbanFetchedAt、kanbanLoading 由后台 goroutine 写入，受 sidebarFooterMu 保护。
type sidebarFooterState struct {
	addProjectOpen     *ui.Signal[bool]
	chatAddProjectOpen bool
	updateVisible      bool
	updateOpen         *ui.Signal[bool]
	updateConfirm      appUpdateConfirmState
	whatsNewOpen       *ui.Signal[bool]
	whatsNewChecked    bool
	whatsNewVersion    string
	whatsNewSection    string

	kanbanReviewCount int
	kanbanReviewSig   *ui.Signal[int]
	kanbanFetchedAt   time.Time
	kanbanLoading     bool
}

var (
	sidebarFooterMu     sync.Mutex
	sidebarFooterStates = make(map[*chatState]*sidebarFooterState)
)

// getSidebarFooterState 返回 chatState 对应的底栏状态，首次访问时创建。
func getSidebarFooterState(s *chatState) *sidebarFooterState {
	sidebarFooterMu.Lock()
	defer sidebarFooterMu.Unlock()
	st, ok := sidebarFooterStates[s]
	if !ok {
		st = &sidebarFooterState{
			addProjectOpen: ui.NewSignal(false),
			whatsNewOpen:   ui.NewSignal(false),
		}
		sidebarFooterStates[s] = st
	} else {
		if st.addProjectOpen == nil {
			st.addProjectOpen = ui.NewSignal(false)
		}
		if st.whatsNewOpen == nil {
			st.whatsNewOpen = ui.NewSignal(false)
		}
	}
	if st.updateOpen == nil {
		st.updateOpen = ui.NewSignal(false)
	}
	return st
}

func sidebarKanbanCountReader(s *chatState, fs *sidebarFooterState) func() int {
	if _, ok := s.attentionClient(); ok {
		sig := getAttentionInboxState(s).viewSignal()
		sidebarKanbanAttentionCount(s)
		return ui.NewMemo(func() int {
			count := 0
			for _, item := range sig.Get().items {
				if strings.HasPrefix(item.Kind, "kanban_") {
					count++
				}
			}
			return count
		}).Get
	}
	sidebarFooterMu.Lock()
	if fs.kanbanReviewSig == nil {
		fs.kanbanReviewSig = ui.NewSignal(fs.kanbanReviewCount)
	}
	sig := fs.kanbanReviewSig
	sidebarFooterMu.Unlock()
	refreshKanbanBadge(s)
	return sig.Get
}

// renderUnreadDot 渲染 6x6 的强调色圆点；样式与侧边栏会话行的未读点一致，返回元素以便调用方继续定位。
func renderUnreadDot(key string) ui.Element {
	return ui.Box().Key(key).
		Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusXS), style.Background(style.Palette.Accent))
}

// renderSidebarBottomBar 渲染底部常驻工具栏：
// 左侧「添加项目」主按钮（浮层：选择文件夹 / 从 GitHub 克隆），
// 右侧紧凑图标按钮组（任务与看板、自动化、设置及更新胶囊）。
func renderSidebarBottomBar(s *chatState) {
	if s == nil {
		return
	}
	c := ui.Current()
	s.bindUIContext(c)
	fs := getSidebarFooterState(s)
	readKanbanCount := sidebarKanbanCountReader(s, fs)
	localeKey := func() string {
		_ = c.Locale()
		_ = sidebarSettingsSignal(s).Get()
		return locale.Current()
	}

	ui.Row().Key("sidebar-bottom-bar").
		Style(style.Width(style.Fill), style.MinWidth(0), style.NoShrink(true), style.Padding(Space2, ListInset), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.Gap(Space2), style.Align(style.Center), style.BorderWidth(Hairline, 0, 0, 0)).
		Children(func() {
			// 点击展开「选择文件夹 / 从 GitHub 克隆」浮层。
			ui.DynamicOn(localeKey, func(string) {
				addBtn := Button(ButtonOpts{
					Key:     "sidebar-add-project-btn",
					Text:    locale.T("sideFooterAddProject"),
					Icon:    IconPlus(),
					Size:    ControlSM,
					Variant: ButtonGhost,
					Label:   locale.T("sideFooterAddProject"),
					Tooltip: locale.T("sideFooterAddProject"),
					OnClick: func() {
						togglePopoverOpen(fs.addProjectOpen)
					},
				})
				appPopover(addBtn, fs.addProjectOpen, nil, func() {
					renderAddProjectPopover(s)
				})
			})

			ui.Spacer()

			ui.Row().Key("sidebar-footer-actions").
				Style(style.Gap(Space0), style.Align(style.Center), style.NoShrink(true)).
				Children(func() {
					// 任务与看板入口：待处理或待审阅数大于 0 时在右上角显示纯数字角标
					ui.Row().Key("sidebar-kanban-wrapper").
						Style(style.Align(style.Center)).
						Children(func() {
							ui.DynamicOn(localeKey, func(string) {
								IconButton(IconButtonProps{
									Key:     "sidebar-kanban-btn",
									Icon:    IconColumns3(),
									Size:    ControlSM,
									Variant: ButtonGhost,
									Label:   locale.T("sideFooterTasks"),
									Tooltip: locale.T("sideFooterTasks"),
									OnClick: func() {
										s.openTasksWindow("tasks")
									},
								})
							})
							ui.Show(func() bool {
								return readKanbanCount() > 0
							}, func() {
								ui.Row().Key("sidebar-kanban-review-dot").
									Style(style.Height(IconSM), style.MinWidth(IconSM), style.Padding(0, Space1), style.Radius(RadiusPill), style.Align(style.Center), style.Justify(style.Center), style.Background(style.Palette.Accent), style.Attach(

										style.AnchorTopRight, style.AnchorCenter)).
									Children(func() {
										rollingNumber(fmt.Sprintf("sidebar-kanban-count-%p", s), readKanbanCount).
											Style(style.FontSize(sidebarFontBind(TypeMicro)), style.FontWeight(600), style.TextColor(style.Palette.AccentText))
									})
							})
						})

					ui.DynamicOn(localeKey, func(string) {
						IconButton(IconButtonProps{
							Key:     "sidebar-automations-btn",
							Icon:    IconCalendarClock(),
							Size:    ControlSM,
							Variant: ButtonGhost,
							Label:   locale.T("sideFooterAutomations"),
							Tooltip: locale.T("sideFooterAutomations"),
							OnClick: func() {
								s.openTasksWindow("automations")
							},
						})
					})

					// 设置入口图标按钮
					if st := getChatSettings(s); st != nil {
						initWhatsNew(s, st, fs)
						ui.DynamicOn(localeKey, func(string) {
							settingsBtn := IconButton(IconButtonProps{
								Key:     "sidebar-settings-btn",
								Icon:    IconSettings(),
								Size:    ControlSM,
								Variant: ButtonGhost,
								Label:   locale.T("commonSettings"),
								Tooltip: locale.T("commonSettings"),
								OnClick: func() {
									openSettingsWindow(s, "")
								},
							})
							appPopoverAbove(settingsBtn, fs.whatsNewOpen, nil, func() {
								renderUpdatePopover(s, st, locale.T("sideFooterUpdatedTo", "version", fs.whatsNewVersion), fs.whatsNewSection, nil)
							})
						})
						updateStatus := ui.NewMemo(func() AppUpdateStatus {
							_ = sidebarSettingsSignal(s).Get()
							status, _ := latestUpdateStatus(s.client)
							return status
						})
						available := func() bool { return updateStatus.Get().Available }
						ui.Watch(available, func(open, _ bool) {
							if !open {
								fs.updateOpen.Set(false)
								fs.updateVisible = false
							}
						})
						ui.Show(available, func() {
							renderUpdateCapsule(s, st, fs, updateStatus)
							fs.updateVisible = true
						})
					}
				})
		})
}

// renderAddProjectPopover 渲染「添加项目」浮层：选择本地文件夹或从 GitHub 克隆。
func renderAddProjectPopover(s *chatState) {
	fs := getSidebarFooterState(s)
	popoverCard(ui.Column().Key("sidebar-add-project-menu")).
		Style(style.Gap(Space0), style.Padding(Space1), style.MinWidth(190)).
		FocusGroup(ui.Vertical).
		Children(func() {
			menuRow(menuRowProps{
				Key:   "sidebar-add-project-folder",
				Label: locale.T("sideFooterChooseFolder"),
				Title: locale.T("sideFooterChooseFolder"),
				OnClick: func() {
					fs.addProjectOpen.Set(false)
					fs.chatAddProjectOpen = false
					s.promptAddProject()
					s.invalidate()
				},
			})
			menuRow(menuRowProps{
				Key:   "sidebar-add-project-clone",
				Label: locale.T("sideFooterCloneGitHub"),
				Title: locale.T("sideFooterCloneGitHub"),
				OnClick: func() {
					fs.addProjectOpen.Set(false)
					fs.chatAddProjectOpen = false
					openGitHubClonePanel(s)
					s.invalidate()
				},
			})
		})
}

// sidebarKanbanReviewCount 返回缓存的待审阅任务数（Column 为 review 或带 CanReview 标记）。
func sidebarKanbanReviewCount(s *chatState) int {
	if s == nil {
		return 0
	}
	sidebarFooterMu.Lock()
	defer sidebarFooterMu.Unlock()
	st := sidebarFooterStates[s]
	if st == nil {
		return 0
	}
	return st.kanbanReviewCount
}

func sidebarKanbanAttentionCount(s *chatState) (int, bool) {
	if _, ok := s.attentionClient(); !ok {
		return 0, false
	}
	s.refreshAttentionInbox()
	s.ensureAttentionWatch()
	return sidebarKanbanAttentionCountRead(s)
}

func sidebarKanbanAttentionCountRead(s *chatState) (int, bool) {
	if _, ok := s.attentionClient(); !ok {
		return 0, false
	}
	st := getAttentionInboxState(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	count := 0
	for _, item := range st.items {
		if strings.HasPrefix(item.Kind, "kanban_") {
			count++
		}
	}
	return count, true
}

// sidebarAttentionCount 合并统计看板中需要处理的任务和待审阅目标，并按 ID 去重。
func sidebarAttentionCount(board KanbanBoard) int {
	tasks, goals := make(map[string]bool), make(map[string]bool)
	for _, task := range board.Tasks {
		needs := task.Column == "review" || task.CanReview || task.Status == "review" || task.Status == "failed" || task.Status == "needs_approval" || task.Status == "awaiting_input"
		for _, flag := range task.AttentionFlags {
			switch flag {
			case "awaiting_approval", "awaiting_input", "failed", "needs_review":
				needs = true
			}
		}
		if needs {
			tasks[task.ID] = true
		}
	}
	for _, goal := range board.Goals {
		if goal.Status == "plan_review" {
			goals[goal.ID] = true
		}
	}
	return len(tasks) + len(goals)
}

// invalidateKanbanBadge 清空看板角标缓存时间并触发刷新。
// 若尚未初始化角标缓存或正在使用收件箱计数，则跳过额外拉取。
func invalidateKanbanBadge(s *chatState) {
	if s == nil {
		return
	}
	if _, ok := s.attentionClient(); ok {
		return
	}
	sidebarFooterMu.Lock()
	st := sidebarFooterStates[s]
	if st == nil {
		sidebarFooterMu.Unlock()
		return
	}
	st.kanbanFetchedAt = time.Time{}
	sidebarFooterMu.Unlock()
	refreshKanbanBadge(s)
}

// refreshKanbanBadge 在无进行中的请求、且距上次刷新超过 30 秒（或从未刷新）时，
// 异步拉取看板并更新待审阅任务数；client 为空或请求出错时静默跳过。
func refreshKanbanBadge(s *chatState) {
	if s == nil || s.client == nil {
		return
	}
	st := getSidebarFooterState(s)

	sidebarFooterMu.Lock()
	if st.kanbanLoading {
		sidebarFooterMu.Unlock()
		return
	}
	if !st.kanbanFetchedAt.IsZero() && time.Since(st.kanbanFetchedAt) < kanbanBadgeRefreshInterval {
		sidebarFooterMu.Unlock()
		return
	}
	st.kanbanLoading = true
	sidebarFooterMu.Unlock()

	go func() {
		ctx := context.Background()
		board, err := s.client.KanbanBoard(ctx, "")
		sidebarFooterMu.Lock()
		st.kanbanLoading = false
		st.kanbanFetchedAt = time.Now()
		if err == nil {
			st.kanbanReviewCount = sidebarAttentionCount(board)
		}
		sig := st.kanbanReviewSig
		sidebarFooterMu.Unlock()
		if sig != nil && err == nil {
			postFileManagerUI(s, nil, func() {
				sidebarFooterMu.Lock()
				count := st.kanbanReviewCount
				sidebarFooterMu.Unlock()
				sig.Set(count)
			})
		}
		s.invalidate()
	}()
}
