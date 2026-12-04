package mcodeui

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
// composerViewState 维护 Composer 的轻量 UI 视图状态（仅在 UI 线程访问）。
type composerViewState struct {
	planPillOpen              bool                 // 待办条的清单是否展开
	planBarThread             string               // 待办条上一次可见时所属的会话
	planBarTotal              int                  // 待办条上一次可见时的清单项数，用来认出「同一份清单」做完
	planBarShown              bool                 // 待办条是否在显示（含全部完成后的停留）
	planBarDoneAt             time.Time            // 全部完成状态开始的时间，零值表示未进入
	planBarHiding             bool                 // 全部完成的停留已结束，条正在收起
	planBarRowOpen            map[int]bool         // 展开成多行的待办行
	planBarScroll             ui.ScrollState       // 待办清单滚动位置
	prBarShown                bool                 // PR 会话条是否已展示
	prBarThread               string               // PR 会话条当前所属会话
	prConfirmOpen             bool                 // PR 合并确认浮层是否打开
	backgroundTasksOpen       bool                 // 后台任务胶囊的浮层是否打开
	backgroundTaskExpanded    string               // 当前展开的消息 ID。
	backgroundTaskThread      string               // 后台任务浮层所属会话。
	backgroundTaskLog         string               // 最近一次获取的日志。
	backgroundTaskLogID       string               // 日志所属消息 ID。
	backgroundTaskLogPending  bool                 // 是否有日志请求在途。
	backgroundTaskLogNext     time.Time            // 下一次日志请求时间。
	backgroundTaskGeneration  uint64               // 展开状态变更时递增，用于丢弃过期回包。
	backgroundTaskStopping    map[string]bool      // 正在停止的消息。
	backgroundTaskStopped     map[string]time.Time // 已停止消息的动画起始时间。
	backgroundTaskScroll      ui.ScrollState       // 日志滚动位置。
	backgroundTaskScrollOwner string               // 当前或最后展开的日志所属消息。
	backgroundTaskScrolledLog string               // 上次滚动到底部时的日志。
	downloadsOpen             bool
	usageOpen                 bool
	permissionMenuOpen        bool                          // 构建/计划 + 权限组合按钮的权限菜单是否打开
	quotaOpen                 bool                          // 额度弹层是否打开
	quotaPopoverKey           string                        // 额度弹层当前锚定的组 key（关闭时清空）
	history                   composerHistoryState          // 方向键历史导航状态
	lastThreadID              string                        // 上一帧的选中会话，用于切换会话时重置历史导航
	dockThreadID              string                        // 上一帧 Hero/Docked 判定所属的会话
	dockDocked                bool                          // 上一帧是否停靠（仅当 dockThreadID 与当前会话一致时有效）
	dockTransitioning         bool                          // 外层 chat-bottom-dock 是否正在进行 Hero→Docked 位移过渡
	quotaLastSeen             map[string]quotaUsageSnapshot // 按 provider+账户记录上一次观察到的已用百分比
	quotaChangedAt            map[string]time.Time          // 按账户记录额度最近一次变动的时间
	activeQuotaAccount        map[string]string             // 后端 Active 标记给出的在用账户（按 provider）
	// sendIconState 是发送按钮上一帧的图标状态，sendIconPrevState 是切换前的状态：
	// 两者不同且淡入进度未走完时，旧图标继续淡出、新图标淡入。
	sendIconState     sendDraftState
	sendIconPrevState sendDraftState
	// mcpMenuOpen 表示附件浮层里已进入「MCP 服务器」二级页；切会话时重置。
	mcpMenuOpen bool
	// mcpPendingDisabled 是 MCP 二级页里待提交的会话级禁用集合（键为 mcp.EndpointKey）；
	// 点「应用」才下发，未提交前不改会话。
	mcpPendingDisabled map[string]bool
	// mcpSaving 表示会话 MCP 设置正在下发，期间置灰「应用」避免重复提交。
	mcpSaving bool
	// argHintSnapCmd / argHintSnapHint 保存参数提示条最近一次可见时的命令与参数格式，供退场动画使用。
	argHintSnapCmd  string
	argHintSnapHint string
	// skillScopeIndicatorReady 标记 '$' 顶部分段选中指示是否已完成首次布局落位。
	skillScopeIndicatorReady bool
	// mentionTabIndicatorReady 标记 '@' 顶部分段选中指示是否已完成首次布局落位。
	mentionTabIndicatorReady bool
	// lastCompletionKind 记录上一次可见时的补全类型，供关闭动画维持相同面板形态。
	lastCompletionKind completionKind
	// lastArtifactGrid 记录上一次可见时是否处于交付物类型网格，供关闭动画继续渲染网格。
	lastArtifactGrid bool
	// attachManageOpen 表示附件超过两行时打开的「全部附件」管理弹窗是否打开。
	attachManageOpen     bool
	attachManageThreadID string
	attachManageScroll   ui.ScrollState
	// attachChipWidths 缓存附件条条目最近一次测量到的宽度，避免收纳计算每帧抖动。
	attachChipWidths map[string]float32
	// dismissedTokenNotice 记录用户手动关闭的上下文 token 超限提示文案。
	dismissedTokenNotice string
}

var (
	iconSteer      = parseLucideSVG(`<polyline points="15 10 20 15 15 20"/><path d="M4 4v7a4 4 0 0 0 4 4h12"/>`)
	iconPlayFilled = parseLucideSVG(`<polygon points="6 3 20 12 6 21 6 3" fill="currentColor" stroke="none"/>`)
)

func composerKeyPrefix(s *chatState, threadID string) string {
	if s.embeddedBee {
		return "bee-" + threadID + "-composer-"
	}
	return "composer-"
}

// renderComposerTabSlot 渲染输入框上方的悬浮 Tab 槽位。
// 有排队消息时优先显示排队 Tab，否则显示当前会话的改动统计 Tab。
// 只有真正渲染了改动统计行时才把 capsules 传进去并返回 true，表示状态胶囊已并入那一行；
// 其余路径返回 false，由调用方另行渲染胶囊行。
// composerHoverBg 是输入框底部控件统一的悬停/展开反馈：指针悬停或面板已展开时
// 叠加 ThemeHover 提高背景亮度，否则透明（保留调用方已有的底色时传 active=true）。
// 只改背景、不动内边距与尺寸，因此悬停切换不会带来布局抖动。
func composerHoverBg(btn ui.Element, active bool) {
	var bg style.Color
	if active {
		bg = ThemeHover()
	} else {
		bg = style.Transparent
	}
	btn.Background(bg)
}

// composerFloatingTabBg 在 Docked 悬浮态下给输入框上方胶囊/按钮铺不透明 ThemeSurface 底，
// 避免去掉底部全宽遮罩后直接与下方穿行的时间线文字叠色；Hero 或非悬浮上下文保持原透明行为。
func composerFloatingTabBg(btn ui.Element, active, floating bool) {
	if !floating {
		composerHoverBg(btn, active)
		return
	}
	if active {
		btn.Background(ThemeHover().Over(ThemeSurface()))
		return
	}
	btn.Background(ThemeSurface())
}

func renderComposerTabSlot(s *chatState, threadID string, items []QueuedFollowUp, isRunning bool, capsules []composerCapsule) bool {
	return renderComposerTabSlotWithDock(s, threadID, items, isRunning, capsules, false)
}

func renderComposerTabSlotWithDock(s *chatState, threadID string, items []QueuedFollowUp, isRunning bool, capsules []composerCapsule, docked bool) bool {
	sortableScope := fmt.Sprintf("%p/%s/queue", s, threadID)
	// 浮动面板里嵌入的 composer 不显示改动统计标签，只保留排队消息。
	if !s.embeddedBee {
		s.ensureThreadChangeStats(threadID, isRunning)
	}

	s.mu.Lock()
	recalling := s.recallAllInflight
	s.mu.Unlock()
	if len(items) == 0 && !recalling {
		if s.embeddedBee {
			return false
		}
		// 只要变更文件数大于 0 就展示胶囊，不要求有增删行（重命名、纯权限变更等也会改文件）。
		if add, del, files, ok := threadChangeStatsFor(s, threadID); ok && files > 0 {
			renderThreadChangesTabFloating(s, add, del, files, capsules, docked)
			return true
		}
		return false
	}

	isEditing := s.editingQueuedID() != ""
	// 插入按钮只在 provider 明确支持 steer 时显示；provider 尚未确定（空串）时保持原行为，
	// 点击后由 steerQueued 再给出明确提示。
	provider := s.queuedThreadProvider(threadID)
	canSteer := provider == "" || providerSupportsSteer(provider)

	ui.Column().Key("composer-tab-slot").Style(ui.Style{Gap: Space2}).PassThrough().Children(func() {
		// D-14：排队区默认折叠成 28pt 单行——数量 + 首条 12pt 摘要 + 展开箭头。
		// 展开状态按会话记住，点这一行切换。
		expanded := queueExpandedFor(s, threadID)
		tabText := locale.T("miscQueueTabCount", "count", len(items))
		tabBtn := ui.ButtonBase().Key("composer-queue-tab").
			Label(tabText).
			Tooltip(locale.T("miscQueueMessages")).
			Style(ui.Style{Height: style.Px(uiSize(ControlMD)), Radius: RadiusXL, Padding: style.Pad(

				Space1, Space3), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
			OnClick(func() {
				toggleQueueExpanded(s, threadID)
			})
		// 排队胶囊本身已有浅底，悬停或展开时再提亮一级；Docked 悬浮态下铺不透明底避免透出时间线文字。
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		composerFloatingTabBg(tabBtn, tabBtn.Hovered() || expanded, docked)

		chevronRotation := float32(0)
		if expanded {
			chevronRotation = 180
		}

		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(tabBtn, "button-press-scale", true && tabBtn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		tabBtn.Scale(scale, scale)
		tabBtn.Children(func() {
			ui.Row().Key("composer-queue-tab-content").
				Style(ui.Style{Gap: Space2, Align: style.Center}).
				Children(func() {
					ui.Icon(iconClock).
						Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
					ui.Text(tabText).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if summary := queueCollapsedSummary(items); summary != "" {
						ui.Text("·").
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						ui.Text(summary).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, TextColor: ThemeSecondaryText()})
					}
					icon := ui.Icon(iconChevronDown).
						Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
					if reduceMotion() {
						// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
						icon.Jump("queue-arrow", chevronRotation)
						icon.Rotate(chevronRotation)
					} else {
						// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
						icon.Rotate(icon.AnimateTo("queue-arrow", chevronRotation, springSnappy))
					}
				})
		})

		// 展开时渲染排队消息抽屉面板
		motionUnfoldBody("composer-queue-body", expanded, func() {
			ui.Column().Key("composer-queue-panel").
				Style(ui.Style{Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Radius: RadiusXL, Padding: style.Pad(

					Space3, Space4, Space3, Space4), Gap: Space3}).
				Children(func() {
					// 顶部操作栏与编辑提示
					ui.Row().Key("composer-queue-panel-header").
						Style(ui.Style{Align: style.Center, Justify: style.SpaceBetween}).
						Children(func() {
							ui.Row().Key("composer-queue-header-left").
								Style(ui.Style{Gap: Space3, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("miscQueueTitle")).
										Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()})
									// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
									if isEditing {
										ui.Text(locale.T("miscEditingQueuedEsc")).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
									}
								})

							ui.Row().Key("composer-queue-header-actions").
								Style(ui.Style{Gap: Space3, Align: style.Center}).
								Children(func() {
									clearAllText := locale.T("miscClearAll")
									pressButton0 := ui.ButtonBase().Key("composer-queue-clear-all").
										Label(clearAllText).
										Tooltip(clearAllText).
										Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

											0, Space3), Background: ThemeHover(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
										OnClick(func() {
											s.clearQueue()
										})
									// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
									pressScale0 := motionPressScale(pressButton0, "button-press-scale", true && pressButton0.Pressed())
									pressButton0.Scale(pressScale0, pressScale0)
									pressButton0.Children(func() {
										ui.Text(clearAllText).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
									})

									// 正在编辑排队项时不提供全部退回，避免编辑态与草稿合并互相覆盖。
									// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
									if !isEditing {
										recallAllText := locale.T("miscRecallAll")
										recallBtn := ui.ButtonBase().Key("composer-queue-recall-all").
											Label(recallAllText).
											Tooltip(locale.T("miscRecallAllTooltip")).
											Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

												0, Space3), Background: ThemeHover(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
											OnClick(func() {
												s.recallAllQueued()
											})
										recallBtn.Disabled(recalling)
										// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
										scale := motionPressScale(recallBtn, "button-press-scale", !recalling && recallBtn.Pressed())
										recallBtn.Scale(scale, scale)
										recallBtn.Children(func() {
											if recalling {
												LoadingIndicator(nil, "", IconSM)
												return
											}
											ui.Text(recallAllText).
												Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
										})
									}
								})
						})

					// 排队项列表：展开后最多约 3 行高（132pt）就滚动。
					ui.ScrollView().Key("composer-queue-items-scroll").
						Style(ui.Style{MaxHeight: style.Px(composerQueueScrollMaxHeight)}).
						Children(func() {
							queueList := ui.Column().Key("composer-queue").Style(ui.Style{Gap: Space2})
							// 拖到行与行之间的空隙时，按最近一次悬停的落点重排。
							if _, draggedID := SortableTarget(queueList, sortableScope, ""); draggedID != "" {
								if before := queueDropBeforeFor(s, draggedID); before != "" && before != draggedID {
									s.moveQueued(draggedID, before)
									setQueueDropBefore(s, draggedID, "")
								}
							}
							queueList.Children(func() {
								// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								for _, item := range items {
									item := item
									isCurEditing := isEditing && s.editingQueuedID() == item.ID

									row := ui.Row().Key("composer-queue-" + item.ID).
										Style(ui.Style{Align: style.Center, Background: ThemeHover(), Radius: RadiusMD, Padding: style.Pad(

											Space2, Space3, Space2, Space3), Gap: Space3})

									if isCurEditing {
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										row.Background(ThemeAccentSubtle())
									}
									// 拖拽排队顺序：只有行首手柄是拖拽源（Drag 挂手柄），
									// DragOver/Drop 仍挂在整行上，落点画成目标行上沿的 2pt 插入线。
									draggedID, droppedID := SortableTarget(row, sortableScope, item.ID)
									dropTarget := draggedID != ""
									if dropTarget {
										setQueueDropBefore(s, draggedID, item.ID)
									}
									if droppedID != "" {
										s.moveQueued(droppedID, item.ID)
										setQueueDropBefore(s, droppedID, "")
									}

									row.Children(func() {
										if dropTarget {
											renderQueueDropLine(item.ID)
										}

										// 行首六点手柄：唯一可拖拽的部分。
										renderQueueGrip(s, item, sortableScope)

										// 意图标签：区分普通排队与「本意插入但被降级成排队」。
										if label := queuedIntentLabel(item); label != "" {
											labelColor := ThemeSecondaryText()
											if item.Intent == "insert" {
												labelColor = ThemeWarning()
											}
											ui.Row().Key("composer-queue-intent-" + item.ID).
												Style(ui.Style{Background: ThemeSurface(), Radius: RadiusSM, Padding: style.Pad(

													Space0, Space2, Space0, Space2)}).
												Children(func() {
													ui.Text(label).
														Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: labelColor})
												})
										}

										// 系统条目（priority 汇报/提问/通知）只读：显示标签，不提供编辑与删除。
										if item.System {
											ui.Row().Key("composer-queue-system-" + item.ID).
												Style(ui.Style{Background: ThemeSurface(), Radius: RadiusSM, Padding: style.Pad(

													Space0, Space2, Space0, Space2)}).
												Children(func() {
													ui.Text(locale.T("miscSystemMessage")).
														Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
												})
										}

										// 附件缩略图：排队数据只有数量、没有附件字节，用 20x20 占位块替代「N 个附件」文字。
										if item.AttachmentCount > 0 {
											renderQueueAttachmentThumb(item)
										}

										// 消息文本摘要
										ui.Text(item.Text).
											Style(ui.Style{TextColor: ThemePrimaryText(), FontSize: uiFont(TypeFootnote), MaxLines: 1, Grow: 1})

										ui.Spacer()

										// 编辑按钮：系统条目只读，不提供。
										if !item.System {
											editText := locale.T("commonEdit")
											pressButton1 := ui.ButtonBase().Key("composer-queue-edit-" + item.ID).
												Label(editText).
												Tooltip(editText).
												Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

													0, Space3), Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
												OnClick(func() {
													s.beginEditQueued(item.ID)
												})
											// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
											pressScale1 := motionPressScale(pressButton1, "button-press-scale", true && pressButton1.Pressed())
											pressButton1.Scale(pressScale1, pressScale1)
											pressButton1.Children(func() {
												ui.Text(editText).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemePrimaryText()})
											})
										}

										// 插入按钮：把这条排队消息插进当前轮次（不打断正在执行的回复）。
										// 带附件的排队项后端无法插入当前轮；系统条目不可撤回，插入流程也无从进行。
										// 已被降级为排队的项（Intent=insert）不再提供插入，避免重复点击。
										if !item.System && item.Intent != "insert" && canSteer && isRunning && item.AttachmentCount == 0 {
											pressButton2 := ui.ButtonBase().Key("composer-queue-steer-" + item.ID).
												Label(locale.T("miscSteerQueuedLabel", "text", item.Text)).
												Tooltip(locale.T("miscSteerQueuedTooltip")).
												Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

													0, Space3), Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
												OnClick(func() {
													s.steerQueued(item)
												})
											// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
											pressScale2 := motionPressScale(pressButton2, "button-press-scale", true && pressButton2.Pressed())
											pressButton2.Scale(pressScale2, pressScale2)
											pressButton2.Children(func() {
												ui.Text(locale.T("miscInsert")).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
											})
										}

										// 立即发送按钮
										sendNowText := locale.T("miscSendNow")
										pressButton3 := ui.ButtonBase().Key("composer-queue-send-" + item.ID).
											Label(sendNowText).
											Tooltip(sendNowText).
											Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

												0, Space3), Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
											OnClick(func() {
												s.sendQueuedNow(item.ID)
											})
										// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
										pressScale3 := motionPressScale(pressButton3, "button-press-scale", true && pressButton3.Pressed())
										pressButton3.Scale(pressScale3, pressScale3)
										pressButton3.Children(func() {
											ui.Text(sendNowText).
												Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemePrimaryText()})
										})

										// 删除按钮：系统条目只读，不提供。
										if !item.System {
											deleteText := locale.T("commonDelete")
											pressButton4 := ui.ButtonBase().Key("composer-queue-remove-" + item.ID).
												Label(deleteText).
												Tooltip(deleteText).
												Style(ui.Style{Height: style.Px(uiSize(ControlXS)), Radius: RadiusPill, Padding: style.Pad(

													0, Space3), Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).
												OnClick(func() {
													s.removeQueued(item.ID)
												})
											// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
											pressScale4 := motionPressScale(pressButton4, "button-press-scale", true && pressButton4.Pressed())
											pressButton4.Scale(pressScale4, pressScale4)
											pressButton4.Children(func() {
												ui.Text(deleteText).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
											})
										}
									})
								}
							})
						})
				})
		})
	})
	return false
}

// planFeedbackTarget 仅在当前会话的全部待办都是计划时，将发送改为驳回并附意见。
func planFeedbackTarget(approvals []Approval, threadID string) (Approval, bool) {
	var target Approval
	seen := false
	for _, a := range approvals {
		if a.ThreadID != "" && a.ThreadID != threadID {
			continue
		}
		seen = true
		if a.Kind != ApprovalKindPlan {
			return Approval{}, false
		}
		if target.RequestID == "" {
			target = a
		}
	}
	return target, seen && target.RequestID != ""
}

func composerApprovalDisabled(hasPending bool, approvals []Approval, threadID string) bool {
	if _, ok := planFeedbackTarget(approvals, threadID); ok {
		return false
	}
	if hasPending {
		return true
	}
	for _, a := range approvals {
		if a.ThreadID == "" || a.ThreadID == threadID {
			return true
		}
	}
	return false
}

// sendPlanFeedback 返回 true 表示发送由计划审批接管，空草稿与在途裁决不做操作。
func (s *chatState) sendPlanFeedback(threadID, text string) bool {
	s.mu.Lock()
	a, ok := planFeedbackTarget(s.approvals, threadID)
	s.mu.Unlock()
	if !ok {
		return false
	}
	if strings.TrimSpace(text) != "" {
		s.declinePlan(a, text)
	}
	return true
}

func (s *chatState) declinePlanDraft(a Approval, requireFeedback bool) {
	s.mu.Lock()
	text := s.draft
	s.mu.Unlock()
	if requireFeedback && strings.TrimSpace(text) == "" {
		return
	}
	s.declinePlan(a, text)
}

func (s *chatState) declinePlan(a Approval, text string) {
	s.respondAnswers(a, findApprovalOption(a, "decline"), planDeclineAnswers(text), false)
}

// sendDraft 发送草稿前优先展开交付物胶囊，并拦截本地斜杠命令。
func (s *chatState) sendDraft(threadID, text string) bool {
	text = s.expandArtifactTags(text)
	if s.sendPlanFeedback(threadID, text) {
		return true
	}
	if s.runLocalSlashCommand(threadID, text) {
		return true
	}
	s.sendMessage(text)
	return false
}

// renderDraftThreadMentions 渲染草稿上方的会话引用胶囊行：
// 每颗胶囊是「@会话标题」加一个 ✕ 移除按钮，点击 ✕ 把该会话从草稿引用里去掉。
func renderDraftThreadMentions(s *chatState, mentions []ThreadMention) {
	if len(mentions) == 0 {
		return
	}
	ui.Row().Key("composer-mention-row").
		Style(ui.Style{Gap: Space2, Wrap: true, Align: style.Center, Padding: style.Pad(

			0, 0, Space0, 0)}).
		Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, m := range mentions {
				mention := m
				title := mention.Title
				if title == "" {
					title = locale.T("miscUntitledChat")
				}
				ui.Row().Key("composer-mention-" + mention.ThreadID).
					Style(ui.Style{Gap: Space1, Padding: style.Pad(
						Space0, Space3, Space0, Space1), Radius: RadiusLG, Background: ThemeHover(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Align: style.Center}).
					Children(func() {
						ui.Icon(IconMessageSquarePlus()).
							Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
						ui.Text(draftThreadMentionLabel(title)).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
						ui.ButtonBase().Key("composer-mention-remove-" + mention.ThreadID).
							Label(locale.T("miscRemoveMentionLabel", "title", title)).
							Tooltip(locale.T("miscRemoveMention")).
							Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), Radius: RadiusMD, Background: style.Transparent}).
							OnClick(func() {
								s.removeDraftThreadMention(mention.ThreadID)
							}).
							Children(func() {
								ui.Text("✕").
									Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
							})
					})
			}
		})
}

// draftThreadMentionLabel 生成胶囊文案「@会话标题」，过长的标题截断到 24 个字符。
func draftThreadMentionLabel(title string) string {
	runes := []rune(title)
	if len(runes) > 24 {
		return "@" + string(runes[:24]) + "…"
	}
	return "@" + title
}

// 输入卡片尺寸常量。
const (
	composerTextMinHeight float32 = 44 // token-exempt: 输入区规定的最小高度
	composerActionBtnSize float32 = ControlMD
	composerControlGap            = Space2
	// 右下角控件（模式切换、上下文圆环、发送）共用的图标视觉尺寸
	composerControlIconSize       float32 = IconMD
	composerContextRingDiameter           = composerControlIconSize
	composerContextMeterImageSize         = composerContextRingDiameter * 24 / 20.5 // SVG 外径 20.5，画布宽 24
	composerDockPadBottom         float32 = 10                                      // 有消息时卡片距窗口底部
	composerEmbeddedPadBottom     float32 = 8                                       // 浮动面板/子代理窗口内的输入框底距
	// composerQueueScrollMaxHeight 是排队列表展开后的滚动高度，约 3 行。
	composerQueueScrollMaxHeight float32 = 132
)

func composerShellRadii(hero bool) (float32, float32) {
	if hero {
		return RadiusXL, RadiusMD
	}
	return RadiusLG, RadiusSM
}

func composerCardMaxHeight(viewportHeight float32) float32 {
	return min(viewportHeight*0.4, 384) // token-exempt: 设计规定的视口比例和高度上限
}

// composerSendIconFadeKey 是发送按钮图标淡入进度在元素动画通道里的键。
const composerSendIconFadeKey = "composer-send-icon-fade"

// renderComposer 渲染底部多行输入框与发送控制。
func renderComposer(s *chatState) {
	c := ui.Current()
	s.mu.Lock()
	if s.sentDraft != nil {
		trimmedDraft := strings.TrimSpace(s.draft)
		if trimmedDraft == *s.sentDraft || s.expandArtifactTagsLocked(trimmedDraft) == *s.sentDraft {
			s.draft = ""
			// 引用胶囊随草稿一起清空（发送/入队后才会走到这里）。
			s.draftThreadMentions = nil
			// 草稿随发送清空，退出方向键历史导航
			s.composerView.history.reset()
		}
		s.sentDraft = nil
	}
	if fill, ok := s.consumePendingDraftFillLocked(); ok {
		s.draft = fill
	}
	selectedID := s.selectedThreadID
	// s.messages 只含当前会话，这里算出本帧方向键历史导航的条目
	historyEntries := s.composerHistoryEntriesCachedLocked()
	var disabledReason string
	var isRunning bool
	var currentThreadID string
	var currentThread *Thread
	for _, th := range s.threads {
		if th.ID == s.selectedThreadID {
			t := th
			currentThread = &t
			currentThreadID = t.ID
			// SwarmBusy 为真说明主会话本体空闲、但名下的子线程还在跑：这一轮没结束，输入区仍按忙处理。
			if th.IsRunning || th.SwarmBusy {
				isRunning = true
			}
			break
		}
	}
	if currentThreadID == "" {
		currentThreadID = s.selectedThreadID
	}
	_, planFeedbackMode := planFeedbackTarget(s.approvals, currentThreadID)
	if composerApprovalDisabled(currentThread != nil && currentThread.HasPendingRequest, s.approvals, currentThreadID) {
		disabledReason = locale.T("miscApprovalPendingReason")
	}
	planResponding := s.respondingApproval > 0
	var queueItems []QueuedFollowUp
	if currentThreadID != "" && s.queue != nil {
		queueItems = append([]QueuedFollowUp(nil), s.queue[currentThreadID]...)
	}
	continueState := s.continuePillSnapshotLocked(currentThreadID)
	attachmentCount := len(s.attachments)
	hasMessages := len(s.messages) > 0
	// 浮动面板里的子代理会话或已绑定原生会话 ID 的接续会话都已存在，模型选择器按「有消息」锁定 provider，不走新会话的宽松态。
	if s.embeddedBee || (currentThread != nil && strings.TrimSpace(currentThread.SessionID) != "") {
		hasMessages = true
	}
	// 停靠判定与 chat.go 的 hero 判定共用 composerThreadEmpty：消息、已裁决计划、已答复提问都为空才算 Hero。
	// 已答复提问这里取原始条数，chat.go 那边过了一道「已在消息里出现」的过滤；
	// 过滤只在消息非空时才会丢掉条目，两种口径的结论不会分叉。
	empty := composerThreadEmpty(
		len(s.messages),
		len(s.resolvedPlans[currentThreadID]),
		len(s.answeredQuestions[currentThreadID]),
	)
	dockDec := s.composerDockDecisionLocked(empty, currentThreadID)
	docked, promote := dockDec.Docked, dockDec.Promote
	promoteArmed := s.composerDockPromoArmed(currentThreadID)
	providers := append([]ProviderInfo(nil), s.providers...)
	// 引用胶囊快照：放到卡片顶部渲染，避免在子元素闭包里再次加锁。
	draftMentions := append([]ThreadMention(nil), s.draftThreadMentions...)
	newThreadProvider := s.newThreadProvider
	stopping := s.stopping
	sending := s.sending
	prefsSaving := s.composerPrefsSaving[currentThreadID]
	focusRequested := s.composerFocusRequest
	s.composerFocusRequest = false
	// 消息已推回（会话不再为空）时撤掉透视标记：之后不靠标记停靠，只靠真实内容。
	// renderComposer 每帧跑在 UI 线程，这里改标记是安全的。
	if !empty && promoteArmed {
		s.disarmComposerDockPromote(currentThreadID)
	}

	hasAttachment := len(s.attachments) > 0 || len(s.snippets) > 0
	hasFailedAttachment := false
	for _, att := range s.attachments {
		if att.Err != "" {
			hasFailedAttachment = true
			break
		}
	}
	s.mu.Unlock()

	// 切换会话时退出历史导航，避免把上一个会话的输入回填到新会话
	if s.composerView.lastThreadID != selectedID {
		s.composerView.lastThreadID = selectedID
		s.composerView.history.reset()
		// 待办条属于上一个会话，切换时复位。
		s.composerView.resetPlanBar()
		s.composerView.permissionMenuOpen = false
		// MCP 二级页属于上一个会话的服务列表，切换时回到附件浮层一级页。
		s.composerView.mcpMenuOpen = false
		s.composerView.mcpPendingDisabled = nil
		s.composerView.attachManageOpen = false
		s.composerView.attachManageThreadID = ""
		s.composerView.dismissedTokenNotice = ""
		// 引用胶囊不跟草稿一起持久化，切会话时清空，避免把上一个会话的引用带到新会话。
		s.mu.Lock()
		s.draftThreadMentions = nil
		s.mu.Unlock()
		draftMentions = nil
	}

	// 窗口级快捷键只交给一个 composer：嵌入的子代理输入框聚焦时归它，否则归主 composer。
	shortcutsOwned := composerOwnsShortcuts(s)
	// 运行中注册 ⌘. 快捷键中断当前会话
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if isRunning && shortcutsOwned {
		ui.Shortcut(ui.Cmd, ui.KeyPeriod, func() {
			s.interruptCurrent()
		})
	}
	// 快捷键 ⌘⇧M 与 ⇧⌘P 切换 Build/Plan 模式（子代理浮窗输入框不开放模式切换）
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if !s.embeddedBee && shortcutsOwned && (c.Shortcut(ui.Cmd|ui.Shift, ui.KeyM) || c.Shortcut(ui.Cmd|ui.Shift, ui.KeyP)) {
		s.toggleInteractionMode()
	}

	trimmedDraft := strings.TrimSpace(s.draft)
	hasContent := (trimmedDraft != "" || hasAttachment)
	isEditingQueued := s.editingQueuedID() != ""
	isSteward := currentThreadID != "" && currentThreadID == s.stewardThreadID()
	canShowContinue, continueKind := shouldShowContinuePill(continueState)
	// 有附件时继续入口也不出现：继续请求只带提示词，附件会丢。
	if attachmentCount > 0 {
		canShowContinue = false
	}
	canContinue := canShowContinue
	// 发送键由设置决定：默认 Enter 发送，也可切成 Shift+Enter 发送。
	sendKey := s.composerSendKey()
	sendState := runningSendDraftState(isRunning, hasContent, canContinue, s.queueWhileRunningEnabled(), s.insertIntoRunningTurnEnabled(), isEditingQueued)
	if planFeedbackMode {
		sendState = sendStateSend
	}
	if isSteward && sendState == sendStateStop {
		sendState = sendStateSend
	}
	// 占位符只在草稿为空时显示，而此时 sendState 多为 sendStateStop；
	// 这里按「有内容」再算一次，让运行中的占位符说明按下 Enter 后实际会执行的动作。
	runningPlaceholderState := runningSendDraftState(isRunning, true, canContinue, s.queueWhileRunningEnabled(), s.insertIntoRunningTurnEnabled(), isEditingQueued)

	isSendingDisabled := disabledReason != "" || sending || currentThreadID == "" || prefsSaving || (planFeedbackMode && planResponding)
	interactionMode := "build"
	if currentThread != nil {
		interactionMode = normalizeInteractionMode(currentThread.InteractionMode)
	}

	// 底部间距以 250ms ease-out 平滑过渡。
	// 输入框宽度上限固定为 composerDockMaxWidth，不随「内容宽度」设置变宽。
	dockWidth := composerDockMaxWidth
	dockPadBottom := composerDockPadBottom
	if !docked {
		dockPadBottom = 0
	}
	cardRadius, buttonRadius := composerShellRadii(!docked)
	_, viewportHeight := c.Size()
	textMaxHeight := max(composerTextMinHeight, composerCardMaxHeight(viewportHeight)-ControlMD-Space2)
	const composerDockDuration = 250 * time.Millisecond
	// 卡片最小高度的收缩时长与 composerDockTravelAnimation 的位移时长（420ms）对齐：
	// 两者同时起止，卡片在滑动过程中从 120 平滑收到 0。
	const composerCardMinHDuration = 420 * time.Millisecond
	const composerCardHeroMinHeight float32 = 120

	// Hero 和停靠模式均以标准宽度居中。PassThrough 让两侧留白与子行间隙把点击和滚轮透传给下方时间线。
	container := ui.Row().Key("composer-container").Style(ui.Style{Width: style.Fill, Justify: style.Center}).PassThrough()
	if s.embeddedBee {
		// 浮动面板里的输入框填满面板宽度，没有 Hero 与停靠的过渡。
		// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		container.Padding(0, Space3, composerEmbeddedPadBottom, Space3)
	} else {
		// TODO(mygo 1.0): .AnimateWith is not in 1.0: see docs/ui/migration.md
		padBottom := container.AnimateWith("composer-dock-pad", dockPadBottom, animateDuration(composerDockDuration), ui.EaseOut)
		if promote {
			// 切换帧把底距直接钉到终值：位移的目标 y 全程稳定，不被 250ms 的边距动画反复改目标。
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			padBottom = container.Jump("composer-dock-pad", dockPadBottom)
		}
		// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		container.Padding(0, Space6, padBottom, Space6)
		// 记下输入区域的高度：窄屏时浮动面板要停到它上方。
		if h := container.Bounds().H; h > 0 {
			s.mu.Lock()
			s.composerAreaH = h
			s.mu.Unlock()
		}
	}
	// 过渡注册：
	// 1. 切换帧与动画续帧注册「只跟位置」的过渡，让 mygo 的同父 FLIP 把输入框从居中位置插值到停靠位置；
	// 2. Hero 的每一帧注册一个只跟颜色（不碰位置/尺寸）的过渡，作用仅仅是让引擎的 r.target 每帧都
	//    记得居中位置——元素上一帧没注册过过渡时算 fresh，会直接瞬移到目标，那样子就没有位移可见。
	//    Hero 帧不注册位置，所以多行文本让卡片变高时不会被弹簧拖着走。
	// 3. 其余停靠帧不注册：切会话、打开已有消息的会话、第二条以后的消息都不会误播位移。
	if !s.embeddedBee {
		switch {
		case promote || container.Transitioning():
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			container.Transition(motionTransition(ui.ElementTransition{
				Position:  true,
				Animation: &composerDockTravelAnimation,
			}))
		case !docked:
			container.Transition(motionFeedback())
		}
	}
	// 记住本帧布局，供下一帧判断「是不是切换帧」。
	s.composerView.dockThreadID = currentThreadID
	s.composerView.dockDocked = docked
	container.Children(func() {
		outerCol := ui.Column().Key("composer-outer-col").Style(ui.Style{Gap: Space3}).PassThrough()
		if s.embeddedBee {
			// TODO(mygo 1.0): .Grow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			outerCol.Grow(1)
		} else {
			width := outerCol.AnimateWith("composer-dock-width", dockWidth, animateDuration(composerDockDuration), ui.EaseOut)
			// TODO(mygo 1.0): .MaxWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Grow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			outerCol.Grow(1).MaxWidth(width)
		}

		outerCol.Children(func() {
			// PR 审查会话合并并归档后进入只读已合并态：隐藏输入卡片，改为「已合并」状态条与「新建会话」按钮。
			if !s.embeddedBee && renderComposerPRMergedBar(s, currentThreadID, currentThread) {
				return
			}

			// 输入区状态胶囊：后台任务、继续提示与运行中改动统一成一行，
			// 状态类在左、内容类在右；没有胶囊时整行连同间距都不渲染。
			pillKind := continuePillNone
			if canShowContinue {
				pillKind = continueKind
			}
			capsules := composerCapsules(s, currentThreadID, pillKind, continueState.lastMessageID, isRunning, isEditingQueued, hasContent)
			// TabSlot 悬浮 Tab 槽位（排队消息等）；出现改动统计行时胶囊并入那一行，
			// 否则胶囊仍单独成行，渲染顺序保持 tab 槽在前、胶囊行在后。
			merged := renderComposerTabSlotWithDock(s, currentThreadID, queueItems, isRunning, capsules, docked)
			if !merged {
				renderComposerCapsuleRow(s, capsules)
			}

			// 快捷回复行：只在配置了快捷回复、会话已开始、输入框空闲且草稿为空时出现。
			renderQuickReplies(s)

			// 待办条紧贴输入卡片上沿，被卡片盖住最后 8pt；Hero 与停靠两种布局共用这一处。
			renderComposerPlanBar(s, currentThreadID)
			renderComposerPRBar(s, currentThreadID)

			// 悬浮卡片主体。
			card := ui.Column().Key("composer-card").
				Label(locale.T("miscComposerCardLabel")).
				Style(ui.Style{Radius: cardRadius, MaxHeight: style.Px(
					composerCardMaxHeight(viewportHeight)), Background: ThemeComposerBackground(), Padding: style.Pad(

					0, 0, Space2, 0)})

			if !docked {
				// TODO(mygo 1.0): .FillWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				card.FillWidth()
			} else {
				// TODO(mygo 1.0): .Grow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				card.Grow(1)
			}

			// 最小高度走卡片自己的动画通道：切换帧若把 120 直接清成 0，卡片会瞬间变矮，
			// 底栏先上跳约 50pt 再随位移下滑。
			// 只有切换帧（promote）和位移续帧（container.Transitioning()）才播收缩动画；
			// 其他帧直接落位，这样切会话这类非首条消息的翻转不会播放收缩动画。
			minH := composerCardHeroMinHeight
			if docked {
				minH = 0
			}
			if promote || s.composerView.dockTransitioning || container.Transitioning() {
				minH = card.AnimateWith("composer-card-min-h", minH, animateDuration(composerCardMinHDuration), ui.EaseOut)
			} else {
				minH = card.Jump("composer-card-min-h", minH)
			}
			if minH > 0 {
				// TODO(mygo 1.0): .MinHeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				card.MinHeight(minH)
			}

			// D-9：聊天区整体接收拖放，输入卡保持普通描边，提示由覆盖层显示。
			// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			card.Border(Hairline, ThemeBorder())
			var cardEl ui.Element = card
			if docked {
				cardEl = applyElevation(cardEl, ElevPopover)
			}

			cardEl.Children(func() {
				// 附件条内嵌在输入卡片顶部（文本框之上）；没有附件和提示时不占高度。
				renderAttachments(s)

				// 卡片顶部不再堆提示行：运行中提示、编辑排队消息提示都并入输入框占位符或底栏胶囊。
				// 待审批等禁用原因同理——草稿为空时占位符本身就显示原因，占位符被草稿盖住时才补这一行。
				// 占位符沿用平时的颜色（框架固定用 TextMuted），不额外高亮。
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if disabledReason != "" && trimmedDraft != "" {
					ui.Row().Key("composer-disabled-hint").Style(ui.Style{Padding: style.Pad(Space0, Space1, 0, Space1)}).Children(func() {
						ui.Text(disabledReason).Style(ui.Style{TextColor: ThemeSecondaryText(), FontSize: uiFont(TypeFootnote)})
					})
				}

				// 顶行：文本输入列。
				ui.Row().Key("composer-top-row").Style(ui.Style{Padding: style.Pad(0, Space4), Gap: Space2, Align: style.Start, Grow: 1}).Children(func() {
					// 文本输入列
					ui.Column().Key("composer-text-col").Style(ui.Style{Grow: 1}).Children(func() {
						// 会话引用胶囊行位于输入框上方：引用的会话不再写进正文，而是排成独立胶囊。
						renderDraftThreadMentions(s, draftMentions)
						// 回合已结束、后台任务还在跑时，占位文字说明完成后会自动继续；
						// 审批禁用、编辑排队消息等提示各有更重要的信息，保持原样。
						waitingBackground := !isRunning && !isEditingQueued && disabledReason == "" &&
							!backgroundTasksFor(s, currentThreadID).empty()
						placeholder := composerWaitingPlaceholder(composerPlaceholder(interactionMode, isRunning, runningPlaceholderState, disabledReason, sendKey), waitingBackground)
						if planFeedbackMode {
							placeholder = locale.T("miscPlanFeedbackPlaceholder")
						}
						// 文字区使用统一内距，达到卡片上限后由输入框内部滚动。
						// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep s.draft in a *ui.Signal and pass it
						// TODO(mygo 1.0): a BorderWidth of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own BorderWidth stays
						// TODO(mygo 1.0): .Lines is not in 1.0: see docs/ui/migration.md
						in := ui.TextArea(&s.draft).Key("composer-textarea").
							Lines(1, int(textMaxHeight)).
							Style(ui.Style{FontSize: uiFont(TypeProse), LineHeight: 1.3, MinHeight: style.Px(

								composerTextMinHeight), MaxHeight: style.Px(

								textMaxHeight), TextColor: ThemePrimaryText(), Background: style.Transparent, Padding: style.Pad(

								Space4, 0, Space4, 0), Grow: 1}).Placeholder(placeholder).
							Disabled(isSendingDisabled)
						// 浮动面板里的输入框不抢焦点：面板随子代理出现，不该打断用户正在主输入框里的输入。
						if !s.embeddedBee {
							in.AutoFocus()
						}

						// 点击“新建会话”时指针按下又清掉了焦点，这里主动要回一次，点完新建即可直接打字。
						if focusRequested {
							in.Focus()
						}

						// 补全改写草稿后光标会留在原处，这里在新文本生效的下一帧把它放到目标位置（默认文末）。
						if s.completionCaretToEnd {
							s.completionCaretToEnd = false
							n := utf8.RuneCountInString(s.draft)
							target := n
							if s.completionCaretTarget >= 0 {
								if s.completionCaretTarget < target {
									target = s.completionCaretTarget
								}
								s.completionCaretTarget = -1
							}
							in.SetTextSelection(target, target)
						}

						// 粘贴图片或文件时作为附件加入并吞掉这次粘贴；长文本收成附件行里的卡片，短文本仍交给输入框正常插入。
						// 框架的粘贴走 OnPaste，不经过 OnTextKey，必须在入口处拦截。
						in.OnPaste(func(text string) bool {
							return s.handlePaste(text)
						})

						// 记录输入框聚焦状态，供审批卡片判定是否注册 ⌘Return；审批卡片先于 composer 渲染，读到的是上一帧的值。
						// renderApproval 在 s.mu 内读取该字段，这里同样加锁写入。
						// 禁用状态的输入框不接收按键，不会和 composer 的 ⌘Return 入队冲突，所以不算占用焦点（有待处理审批时 composer 一定是禁用的）。
						if focused := in.Focused() && !isSendingDisabled; s.composerFocused != focused {
							s.mu.Lock()
							s.composerFocused = focused
							s.mu.Unlock()
							noteEmbeddedComposerFocus(s, focused)
							s.invalidate()
						}
						// TODO(mygo 1.0): .Composing is not in 1.0: see docs/ui/migration.md
						composing := in.Composing()
						if s.isComposing != composing {
							s.isComposing = composing
							s.invalidate()
						}
						start, end := in.TextSelection()
						s.completionCaret = end
						suspended := start != end || isSendingDisabled || !in.Focused()
						if s.completionSuspended != suspended {
							s.completionSuspended = suspended
							// 补全层先于输入框构建，读到的是上一帧的值；变化时补一帧让它开始收起或重新展开。
							s.invalidate()
						}
						s.syncDraftTags()
						// 记录当前会话草稿（防抖落盘），未切换会话直接退出时也能恢复；编辑排队项时输入框是排队项文本，跳过。
						if s.editingQueuedID() == "" {
							s.noteComposerDraft(currentThreadID, s.draft)
						}
						// TODO(mygo 1.0): TextRanges is gone: an editable text with styled runs is ui/richtext's editor, or ui/editor's highlighting for code
						in.TextRanges(s.mentionRanges(ThemeAccent())...)

						// 读完 draft 与 isComposing 后，更新补全状态
						s.updateCompletion(currentThreadID)

						in.OnTextKey(func(k ui.TextKey) bool {
							isComposing := func() bool {
								return composing || s.isComposing
							}
							// TextKey 的文本可能领先于上一帧绑定的草稿，不能用旧候选覆盖新输入。
							s.draft = k.Text()
							s.syncDraftTags()
							// 输入即记录草稿（1 秒防抖落盘），编辑排队项时不记录。
							if s.editingQueuedID() == "" {
								s.noteComposerDraft(currentThreadID, s.draft)
							}
							// 光标在起始处按 Backspace：正文没东西可删时删最后一颗引用胶囊。
							// start/end 取上一帧的光标位置。
							if !isComposing() && k.Key == ui.KeyBackspace && k.Mods == 0 && start == 0 && end == 0 {
								if s.removeLastDraftThreadMention() {
									return true
								}
							}
							if !isComposing() && k.Mods == 0 && start == end && (k.Key == ui.KeyBackspace || k.Key == ui.KeyDelete) {
								if draft, newCaret, ok := s.deleteTagRunAt(end, k.Key == ui.KeyDelete); ok {
									k.SetText(draft)
									s.completionCaretToEnd = true
									s.completionCaretTarget = newCaret
									if s.completionCaret >= 0 {
										s.completionCaret = newCaret
									}
									if s.editingQueuedID() == "" {
										s.noteComposerDraft(currentThreadID, s.draft)
									}
									s.updateCompletion(currentThreadID)
									s.invalidate()
									return true
								}
							}
							s.updateCompletion(currentThreadID)

							// 用户改动了回填的历史文本时退出导航，保留已输入的文本
							if h := &s.composerView.history; h.index != 0 && k.Text() != h.recalled {
								h.reset()
							}

							// 快捷键 ⌘⇧M / ⇧⌘P 切换 Build/Plan 模式（子代理浮窗输入框不开放模式切换）
							if !s.embeddedBee && (k.Key == ui.KeyM || k.Key == ui.KeyP) && ((k.Mods&ui.Cmd != 0 || k.Mods&ui.Super != 0) && (k.Mods&ui.Shift != 0)) {
								s.toggleInteractionMode()
								return true
							}

							// 补全按键处理：Up/Down/Tab/Enter/Esc（组字中跳过）
							if !isComposing() {
								if newText, handled := s.handleCompletionKey(k.Key, k.Mods); handled {
									if newText != "" {
										k.SetText(newText)
									} else if s.draft != k.Text() {
										// 会话引用胶囊化后正文可能被清空（newText 为空串），输入框还留着旧触发词，需显式同步。
										k.SetText(s.draft)
									}
									s.invalidate()
									return true
								}
							}

							// 方向键历史导航：首行 ↑ 翻更旧、末行 ↓ 翻更新。
							// ⌘⌥↑/↓ 的会话切换与补全菜单的上下键已在上方被处理，不会走到这里。
							if !isComposing() && k.Mods == 0 && start == end && s.editingQueuedID() == "" {
								switch {
								case k.Key == ui.KeyUp && caretOnFirstLine(k.Text(), start):
									if text, ok := s.composerView.history.prev(historyEntries, k.Text()); ok {
										k.SetText(text)
										s.completionCaretToEnd = true
										s.invalidate()
										return true
									}
								case k.Key == ui.KeyDown && s.composerView.history.index != 0 && caretOnLastLine(k.Text(), start):
									if text, ok := s.composerView.history.next(historyEntries); ok {
										k.SetText(text)
										s.completionCaretToEnd = true
										s.invalidate()
										return true
									}
								}
							}

							// Esc 处理：组字中交给输入法；正在编辑排队项时取消编辑；历史导航中恢复草稿；运行中按 Esc 停止当前回合
							if k.Key == ui.KeyEscape && k.Mods == 0 {
								if isComposing() {
									return false
								}
								if s.editingQueuedID() != "" {
									s.cancelQueuedEdit()
									return true
								}
								// 补全打开时 Esc 已在上方被补全处理消费，这里只处理历史导航
								if text, ok := s.composerView.history.restore(); ok {
									k.SetText(text)
									s.completionCaretToEnd = true
									s.invalidate()
									return true
								}
								// 待办清单展开时 Esc 先收起清单，由待办条处理。
								if isRunning && !s.composerView.planPillOpen {
									s.interruptCurrent()
									return true
								}
							}

							// ⌘Return / ⌘Enter 快捷键
							if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Super || (k.Mods&ui.Cmd != 0) || (k.Mods&ui.Super != 0)) {
								// 组字中返回 false
								if isComposing() {
									return false
								}
								if planFeedbackMode {
									return true
								}
								text := strings.TrimSpace(k.Text())

								s.mu.Lock()
								hasAttachmentNow := len(s.attachments) > 0 || len(s.snippets) > 0
								hasFailed := false
								for _, att := range s.attachments {
									if att.Err != "" {
										hasFailed = true
										break
									}
								}
								s.mu.Unlock()

								hasContentNow := (text != "" || hasAttachmentNow)
								if s.editingQueuedID() != "" {
									if !isSendingDisabled {
										s.saveQueuedEdit(text)
									}
									return true
								}
								if isRunning {
									// 运行中总是入队
									if hasContentNow && !hasFailed && !isSendingDisabled {
										s.enqueueMessage(text)
									}
									return true
								}
								// 空闲时等同发送
								if hasContentNow && !hasFailed && !isSendingDisabled {
									if s.sendDraft(currentThreadID, text) {
										k.SetText("")
									}
								}
								return true
							}

							// 普通 Enter 快捷键：按设置匹配发送键（默认 Enter 发送，Shift+Enter 换行）
							if k.Key == ui.KeyEnter && k.Mods == composerSendMods(sendKey) {
								// 组字中按 Enter 不发送
								if isComposing() {
									return false
								}
								text := k.Text()
								if s.sendPlanFeedback(currentThreadID, text) {
									s.mu.Lock()
									cleared := s.draft == ""
									s.mu.Unlock()
									if cleared {
										k.SetText("")
									}
									return true
								}
								text = strings.TrimSpace(text)

								// 正在编辑排队项时按 Return 保存修改
								if s.editingQueuedID() != "" {
									if !isSendingDisabled {
										s.saveQueuedEdit(text)
									}
									return true
								}

								s.mu.Lock()
								hasAttachmentNow := len(s.attachments) > 0 || len(s.snippets) > 0
								hasFailed := false
								for _, att := range s.attachments {
									if att.Err != "" {
										hasFailed = true
										break
									}
								}
								s.mu.Unlock()

								hasContentNow := (text != "" || hasAttachmentNow)

								if isRunning {
									// 运行中有内容时：根据运行中发送状态决定插入当前回合 (inject)、转向 (steer) 或排队 (queue)
									if hasContentNow && !hasFailed && !isSendingDisabled {
										runState := runningSendDraftState(isRunning, hasContentNow, canContinue, s.queueWhileRunningEnabled(), s.insertIntoRunningTurnEnabled(), false)
										if runState == sendStateInject {
											s.injectMessage(text)
										} else if runState == sendStateSteer {
											s.steerMessage(text)
										} else if runState == sendStateQueue {
											s.enqueueMessage(text)
										}
									}
									return true
								}

								// 空闲状态
								if hasFailed {
									return true
								}
								if (text == "" && !hasAttachmentNow) || isSendingDisabled {
									return false
								}
								if s.sendDraft(currentThreadID, text) {
									k.SetText("")
								}
								return true
							}
							return false
						})
					})
				})

				// 底行：左侧配额槽位（低优先级）+ 右侧控制按钮组（模式指示器、模型胶囊、上下文仪表、发送按钮）
				// 底栏上下各留 Space0，与输入正文的 Space4 内距叠成正文到按钮之间的呼吸空间。
				// TODO(mygo 1.0): .ClipX is not in 1.0: see docs/ui/migration.md
				bottomRow := ui.Row().Key("composer-bottom-row").Style(ui.Style{Padding: style.Pad(Space0, Space2), Align: style.Center}).ClipX()
				bottomRow.Children(func() {
					tier := composerChinTierFor(s, bottomRow.Bounds().W)
					attachLabel := locale.T("miscAddAttachment")
					attachBtn := ui.ButtonBase().Key("composer-attach-btn").
						Label(attachLabel).Tooltip(attachLabel).Disabled(isSendingDisabled).
						Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Radius: buttonRadius}).
						OnClick(func() { s.composerView.downloadsOpen = !s.composerView.downloadsOpen })
					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					scale := motionPressScale(attachBtn, "button-press-scale", !isSendingDisabled && attachBtn.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					attachBtn.Scale(scale, scale)
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					composerHoverBg(attachBtn, s.composerView.downloadsOpen || attachBtn.Hovered())
					attachBtn.Children(func() {
						ui.Icon(IconPaperclip()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
					})
					bg := ThemeSurface()
					// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
					host := c.Services()
					appFlyoutPopover(composerKeyPrefix(s, currentThreadID)+"downloads-popover", attachBtn, &s.composerView.downloadsOpen, func() {
						s.composerView.downloadsOpen = false
						s.composerView.mcpMenuOpen = false
					}, appFlyoutProps{Width: 360, Placement: mygo.PlacementTopStart, Background: &bg}, func() {
						renderAttachMenuPanel(s, currentThreadID, func() {
							s.composerView.downloadsOpen = false
							host.Invalidate()
						})
					})
					// 左侧供应商额度条：空间不足时优先收缩，不挤压右侧控件。
					// 浮动面板里的子代理输入框（embeddedBee）同样显示该子代理会话的额度条。
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Row().Key("composer-quota-slot").Style(ui.Style{Align: style.Center}).Shrink(1).ClipX().Children(func() {
						// 编辑排队消息时，左槽位改放编辑状态胶囊，额度条暂时让位，同一行不至于太挤。
						if isEditingQueued {
							renderEditQueuedPill(s, tier)
							return
						}
						renderComposerQuotaStrip(s, currentThread, tier)
					})

					ui.Spacer()

					// 右侧控制按钮组
					ui.Row().Key("composer-controls").Style(ui.Style{Align: style.Center, NoShrink: true, Gap: composerControlGap}).Children(func() {
						if stewardID := s.stewardThreadID(); stewardID != "" && ((currentThread != nil && currentThread.ID == stewardID) || (currentThread == nil && selectedID == stewardID)) {
							renderStewardComposerModel(s)
						} else if currentThread != nil {
							if !s.embeddedBee {
								renderModePermissionCombo(s, currentThread.ID, interactionMode, prefsSaving || sending, buttonRadius)
							}
							renderModelSelector(s, currentThread, providers, newThreadProvider, hasMessages, bottomRow.Bounds().W)
							renderContextMeter(s, currentThread)
						}

						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if sendState != sendStateStop && sendState != sendStateContinue && sendState != sendStateSaveEdit {
							if hasFailedAttachment {
								ui.Row().Key("composer-send-block-hint").
									Transition(motionCapsule()).
									Style(ui.Style{Padding: style.Pad(0, Space1), Align: style.Center}).
									Children(func() {
										ui.Text(locale.T("miscAttachmentUploadFailed")).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), MaxLines: 1})
									})
							}
						}

						// 5 态主操作按钮：Key 固定（不随状态变），按钮元素跨状态保持同一身份，
						// 底色 120ms 过渡与图标交叉淡入才能连续播放；状态差异全在 Label / 图标 / 回调上。
						sendBtnKey := "composer-primary-btn"
						var sendBtnLabel string
						var sendBtnTooltip string
						var sendBtnDisabled bool
						var sendBtnAction func()
						var sendBtnIsDanger bool

						switch sendState {
						case sendStateStop:
							sendBtnLabel = locale.T("miscStop")
							sendBtnTooltip = sendBtnLabel
							sendBtnDisabled = stopping
							sendBtnIsDanger = true
							sendBtnAction = func() {
								s.stopOrRecall()
							}

						case sendStateQueue:
							sendBtnLabel = locale.T("miscQueue")
							sendBtnTooltip = sendBtnLabel
							sendBtnDisabled = hasFailedAttachment || isSendingDisabled || s.isComposing
							sendBtnAction = func() {
								text := strings.TrimSpace(s.draft)
								if (text != "" || hasAttachment) && !hasFailedAttachment && !isSendingDisabled {
									s.enqueueMessage(text)
								}
							}

						case sendStateSteer:
							sendBtnLabel = locale.T("miscSteer")
							sendBtnTooltip = sendBtnLabel
							sendBtnDisabled = hasFailedAttachment || isSendingDisabled || s.isComposing
							sendBtnAction = func() {
								text := strings.TrimSpace(s.draft)
								if (text != "" || hasAttachment) && !hasFailedAttachment && !isSendingDisabled {
									s.steerMessage(text)
								}
							}

						case sendStateInject:
							sendBtnLabel = locale.T("miscInsert")
							sendBtnTooltip = locale.T("miscInjectTooltip")
							sendBtnDisabled = hasFailedAttachment || isSendingDisabled || s.isComposing
							sendBtnAction = func() {
								text := strings.TrimSpace(s.draft)
								if (text != "" || hasAttachment) && !hasFailedAttachment && !isSendingDisabled {
									s.injectMessage(text)
								}
							}

						case sendStateContinue:
							sendBtnLabel = locale.T("miscContinue")
							sendBtnTooltip = locale.T("miscContinueTooltip")
							sendBtnDisabled = isSendingDisabled
							sendBtnAction = func() {
								s.continueLastTurn()
							}

						case sendStateSaveEdit:
							sendBtnLabel = locale.T("miscSaveEdit")
							sendBtnTooltip = sendBtnLabel
							sendBtnDisabled = isSendingDisabled || s.isComposing
							sendBtnAction = func() {
								text := strings.TrimSpace(s.draft)
								s.saveQueuedEdit(text)
							}

						default: // sendStateSend
							trimmed := strings.TrimSpace(s.draft)
							canSend := (trimmed != "" || hasAttachment) && !hasFailedAttachment && !isSendingDisabled && !s.isComposing
							if planFeedbackMode {
								canSend = trimmed != "" && !isSendingDisabled && !s.isComposing
							}
							sendBtnLabel = locale.T("miscSend")
							sendBtnTooltip = sendBtnLabel
							sendBtnDisabled = !canSend
							sendBtnAction = func() {
								text := s.draft
								if s.sendPlanFeedback(currentThreadID, text) {
									return
								}
								text = strings.TrimSpace(text)
								if (text != "" || hasAttachment) && !hasFailedAttachment && !isSendingDisabled {
									s.sendDraft(currentThreadID, text)
								}
							}
						}

						// 图标随状态切换：切换那一帧记下旧状态并重置淡入进度，旧图标随后淡出。
						iconChanged := s.composerView.sendIconState != sendState
						if iconChanged {
							s.composerView.sendIconPrevState = s.composerView.sendIconState
							s.composerView.sendIconState = sendState
						}
						sendBtnIcon, sendBtnIconSize := composerSendIconFor(sendState)

						btn := ui.ButtonBase().Key(sendBtnKey).
							Label(sendBtnLabel).
							Tooltip(sendBtnTooltip).
							Disabled(sendBtnDisabled).
							Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Radius: buttonRadius}).
							Transition(motionFeedback())
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(btn, "button-press-scale", !sendBtnDisabled && btn.Pressed())
						btn.Scale(scale, scale)
						if iconChanged {
							// 把淡入进度拉回起点，下一帧起按 90ms ease-out 插值到 1。
							btn.Jump(composerSendIconFadeKey, 0)
						}
						// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
						iconFade := btn.AnimateTo(composerSendIconFadeKey, 1, ui.Animation{
							Duration: animateDuration(motionIconFade),
							Ease:     ui.EaseOut,
						})
						var prevIcon *ui.SVG
						var prevIconSize float32
						if iconFade < 1 && !reduceMotion() {
							// 淡入就没结束：旧图标继续在同一个位置淡出。
							prevIcon, prevIconSize = composerSendIconFor(s.composerView.sendIconPrevState)
						}

						if sendBtnIsDanger {
							// 危险态（停止）：保留红色底，悬停时叠加提亮以给出反馈。
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							btn.Background(ThemeDanger())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if btn.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								btn.Background(ThemeDanger().Mix(ThemeOnAccent(), 0.16))
							}
							btn.OnClick(sendBtnAction)
							btn.Children(func() {
								renderComposerSendIcon(sendBtnIcon, prevIcon, sendBtnIconSize, prevIconSize, iconFade, ThemeOnAccent())
							})
						} else if !sendBtnDisabled {
							// 可发送：accent 实心底，悬停时提亮。
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							btn.Background(ThemeAccent())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if btn.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								btn.Background(ThemeAccent().Mix(ThemeOnAccent(), 0.16))
							}
							btn.OnClick(sendBtnAction)
							btn.Children(func() {
								renderComposerSendIcon(sendBtnIcon, prevIcon, sendBtnIconSize, prevIconSize, iconFade, ThemeOnAccent())
							})
						} else {
							// 空闲（禁用）发送按钮：保留浅底，悬停时提亮。
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							composerHoverBg(btn, btn.Hovered())
							btn.Children(func() {
								renderComposerSendIcon(sendBtnIcon, prevIcon, sendBtnIconSize, prevIconSize, iconFade, ThemeSecondaryText())
							})
						}
						if sendState == sendStateStop && stopping {
							// 停止请求已发出：整枚按钮淡出，不再额外换文案或加转圈行。
							// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							btn.Opacity(0.6)
						}
					})
				})
			})

			// 补全弹层与参数提示条挂在输入卡片上沿的浮层里，不占用聊天区布局空间；需在卡片之后构建。
			renderCompletionMenu(s, card)
			renderSlashArgHintBar(s, card)
		})
	})
}

// composerSendIconFor 返回某一发送状态的主操作图标与尺寸，与按钮的五态一一对应。
func composerSendIconFor(state sendDraftState) (*ui.SVG, float32) {
	switch state {
	case sendStateStop:
		return IconStopFilled(), 11
	case sendStateQueue:
		return iconClock, composerControlIconSize
	case sendStateSteer, sendStateInject:
		return iconSteer, composerControlIconSize
	case sendStateContinue:
		return iconPlayFilled, composerControlIconSize - 1
	case sendStateSaveEdit:
		return IconCheck(), composerControlIconSize
	default: // sendStateSend
		return IconSend(), composerControlIconSize
	}
}

// renderComposerSendIcon 渲染主操作按钮的图标：fade 未到 1 时旧图标淡出、新图标淡入，
// 两层都贴在按钮中心（不位移，尺寸各自保持不变）；fade 到 1 后只画新图标。
func renderComposerSendIcon(cur, prev *ui.SVG, curSize, prevSize, fade float32, color style.Color) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if prev == nil || fade >= 1 {
		ui.Icon(cur).
			Style(ui.Style{Width: style.Px(curSize), Height: style.Px(curSize), TextColor: color})
		return
	}
	ui.Row().Key("composer-send-icon-layer").
		Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Align: style.Center, Justify: style.Center}).
		Children(func() {
			ui.Icon(prev).
				Style(ui.Style{Width: style.Px(prevSize), Height: style.Px(prevSize), TextColor: color, Attach: style.Attach(

					style.AnchorCenter, style.AnchorCenter), Opacity: style.Frac(

					1 - fade)})
			ui.Icon(cur).
				Style(ui.Style{Width: style.Px(curSize), Height: style.Px(curSize), TextColor: color, Attach: style.Attach(

					style.AnchorCenter, style.AnchorCenter), Opacity: style.Frac(

					fade)})
		})
}

// normalizeInteractionMode 把空值或未知值归一为 "build"。
func normalizeInteractionMode(mode string) string {
	if mode == "plan" {
		return "plan"
	}
	return "build"
}

// renderEditQueuedPill 渲染底栏左侧的「编辑排队消息」胶囊：点击等同于按 Esc 取消编辑。
func renderEditQueuedPill(s *chatState, tier composerChinSize) {
	fullText := locale.T("miscEditingQueuedEsc")
	text := fullText
	if tier >= composerChinNoShortcut {
		text = locale.T("miscEditingQueued")
	}
	pill := ui.ButtonBase().Key("composer-editing-pill").
		Label(fullText).
		Tooltip(locale.T("miscCancelEditTooltip")).
		Style(ui.Style{Height: style.Px(uiSize(ControlSM)), Radius: RadiusPill, Padding: style.Pad(

			0, Space3), Background: ThemeAccent().Alpha(0.14)}).
		OnClick(func() {
			s.cancelQueuedEdit()
		})
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(pill, "button-press-scale", true && pill.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	pill.Scale(scale, scale)
	pill.Children(func() {
		ui.Text(text).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeAccent()})
	})
}

// composerPlaceholder 按禁用原因、编辑排队状态、Build/Plan 模式与运行状态返回输入框占位符。
// 禁用原因（待审批等）优先级最高，输入框此时完全不可用，先说明原因；
// 编辑排队消息时说明发送键保存、Esc 取消；
// 运行中（AI 回答中）只给一行提示，说明发送键的实际动作与 ⌘. 停止；
// state 传「假设有内容时」的发送状态，避免空草稿的 sendStateStop 掩盖真实动作；
// sendKey 是设置里的发送键，换行键随之互换（默认 Enter 发送、Shift+Enter 换行）。
func composerPlaceholder(mode string, isRunning bool, state sendDraftState, disabledReason string, sendKey string) string {
	if reason := strings.TrimSpace(disabledReason); reason != "" {
		return reason
	}
	sendKeyLabel, newlineKeyLabel := "Enter", "Shift+Enter"
	if sendKey == config.ComposerSendKeyShiftEnter {
		sendKeyLabel, newlineKeyLabel = "Shift+Enter", "Enter"
	}
	if state == sendStateSaveEdit {
		return locale.T("miscPlaceholderEditQueued", "sendKey", sendKeyLabel)
	}
	if isRunning {
		action := locale.T("miscRunningActionQueue")
		switch state {
		case sendStateSteer:
			action = locale.T("miscRunningActionSteer")
		case sendStateInject:
			action = locale.T("miscRunningActionInject")
		}
		return locale.T("miscPlaceholderRunning", "sendKey", sendKeyLabel, "action", action, "stopKey", shortcutDisplay("⌘."))
	}
	if normalizeInteractionMode(mode) == "plan" {
		return locale.T("miscPlaceholderPlan", "sendKey", sendKeyLabel, "newlineKey", newlineKeyLabel)
	}
	return locale.T("miscPlaceholderDefault", "sendKey", sendKeyLabel, "newlineKey", newlineKeyLabel)
}

// composerWaitingPlaceholder 在等待后台任务时替换常规占位文字：说明完成后会自动继续，
// 同时保留直接输入的入口；不等待时原样返回 base。
func composerWaitingPlaceholder(base string, waiting bool) string {
	if waiting {
		return locale.T("miscPlaceholderWaitingBg")
	}
	return base
}

func interactionModeIcon(mode string) *ui.SVG {
	if mode == "plan" {
		return IconListChecks()
	}
	return IconHammer()
}

func composerPermissionIcon(mode string) *ui.SVG {
	switch mode {
	case "supervised":
		return IconShield()
	case "auto", "", "autoAcceptEdits", "agent":
		return IconSparkles()
	case "fullAccess":
		return IconLockOpen()
	default:
		return IconSquarePen()
	}
}

// renderModePermissionCombo 渲染输入框底栏的「构建/计划 + 权限」组合按钮与权限弹出菜单。
func renderModePermissionCombo(s *chatState, threadID, interactionMode string, disabled bool, buttonRadius float32) {
	modeTitle := locale.T("miscModeBuild")
	if interactionMode == "plan" {
		modeTitle = locale.T("miscModePlan")
	}
	permMode := s.threadRuntimeMode(threadID)
	if permMode == "autoAcceptEdits" || permMode == "agent" {
		permMode = "auto"
	}
	permTitle := runtimeModeTitle(permMode)
	permTooltip := locale.T("miscPermissionsLabel", "mode", permTitle)

	var permBtn ui.Element

	ui.Row().Key("composer-mode-perm-combo").
		Style(ui.Style{Align: style.Center, Gap: Space1}).
		Children(func() {
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			modeBtn := ui.ButtonBase().Key("composer-interaction-toggle").
				Label(modeTitle).
				Disabled(disabled).
				Tooltip(modeTitle + " · " + shortcutDisplay("⇧⌘M")).
				Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Radius: buttonRadius}).
				Transition(motionFeedback()).
				OnClick(func() {
					s.toggleInteractionMode()
				})
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			modeHovered := modeBtn.Hovered() && !disabled
			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			modePressed := !disabled && modeBtn.Pressed()
			modeColor := ThemeTertiaryText()
			if interactionMode == "plan" {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				modeBtn.Background(ThemePlan().Alpha(0.18))
				if modeHovered {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					modeBtn.Background(ThemePlan().Alpha(0.26))
				}
				modeColor = ThemePlan()
			} else {
				composerHoverBg(modeBtn, modeHovered)
				if modeHovered || modePressed {
					modeColor = ThemePrimaryText()
				}
			}
			modeScale := motionPressScale(modeBtn, "button-press-scale", modePressed)
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			modeBtn.Scale(modeScale, modeScale)
			modeBtn.Children(func() {
				ui.Icon(interactionModeIcon(interactionMode)).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: modeColor})
			})

			permBtn = ui.ButtonBase().Key("composer-permission-btn").
				Label(permTooltip).
				Tooltip(permTooltip).
				Disabled(disabled).
				Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Radius: buttonRadius}).
				Transition(motionFeedback()).
				OnClick(func() {
					togglePopoverOpen(&s.composerView.permissionMenuOpen)
					s.invalidate()
				})
			permHovered := permBtn.Hovered() && !disabled
			permPressed := !disabled && permBtn.Pressed()
			composerHoverBg(permBtn, permHovered || s.composerView.permissionMenuOpen)
			permColor := ThemeTertiaryText()
			if permHovered || permPressed || s.composerView.permissionMenuOpen {
				permColor = ThemePrimaryText()
			}
			permScale := motionPressScale(permBtn, "button-press-scale", permPressed)
			permBtn.Scale(permScale, permScale)
			permBtn.Children(func() {
				ui.Icon(composerPermissionIcon(permMode)).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: permColor})
			})
		})

	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(permBtn, &s.composerView.permissionMenuOpen, func() {
		s.composerView.permissionMenuOpen = false
	}, func() {
		popoverCard(ui.Column().Key("composer-permission-menu").
			Style(ui.Style{Padding: style.Pad(Space1), MinWidth: 168, Gap: Space0}).
			FocusGroup(ui.Vertical).
			Children(func() {
				for _, opt := range runtimeModeOptions {
					o := opt
					menuRow(menuRowProps{
						Key:     "composer-permission-option-" + o.mode,
						Icon:    composerPermissionIcon(o.mode),
						Title:   locale.T(o.titleKey),
						Checked: o.mode == permMode,
						OnClick: func() {
							s.composerView.permissionMenuOpen = false
							s.invalidate()
							s.setHeaderRuntimeMode(threadID, o.mode)
						},
					})
				}
			}),
		)
	})
}

// composerPrefsOf 取会话当前保存的 composer 偏好。
func composerPrefsOf(th Thread) ComposerPrefs {
	return ComposerPrefs{
		InteractionMode: normalizeInteractionMode(th.InteractionMode),
		Effort:          th.Effort,
		BeesProvider:    th.BeesProvider,
		BeesModel:       th.BeesModel,
		BeesEffort:      th.BeesEffort,
		Persona:         th.Persona,
	}
}

// applyComposerPrefsLocked 把偏好写回本地会话列表（平铺视图与按项目分组视图），调用方需持有 s.mu。
func (s *chatState) applyComposerPrefsLocked(threadID string, p ComposerPrefs) {
	apply := func(th *Thread) {
		th.InteractionMode = p.InteractionMode
		th.Effort = p.Effort
		th.BeesProvider = p.BeesProvider
		th.BeesModel = p.BeesModel
		th.BeesEffort = p.BeesEffort
		th.Persona = p.Persona
	}
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			apply(&s.threads[i])
			break
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				apply(&list[i])
				break
			}
		}
	}
}

// updateComposerPrefs 乐观更新指定会话的 composer 偏好并异步保存，失败时回滚并提示。
// mutate 只修改需要变更的字段，其余字段保留会话当前值，避免整体覆盖时丢失。
func (s *chatState) updateComposerPrefs(threadID string, mutate func(p *ComposerPrefs), failMsg string) {
	s.updateComposerPrefsWith(threadID, mutate, failMsg, nil)
}

// updateComposerPrefsWith 与 updateComposerPrefs 相同，额外在保存成功后回调 onSaved（可为 nil）。
// 「按项目记忆交互模式」靠它：只有后端确认保存成功才写项目桶，失败时保留旧记录。
func (s *chatState) updateComposerPrefsWith(threadID string, mutate func(p *ComposerPrefs), failMsg string, onSaved func(next ComposerPrefs)) {
	s.mu.Lock()
	if s.sending || s.composerPrefsSaving[threadID] {
		s.mu.Unlock()
		return
	}
	var prev ComposerPrefs
	found := false
	for _, th := range s.threads {
		if th.ID == threadID {
			prev = composerPrefsOf(th)
			found = true
			break
		}
	}
	if !found {
		s.mu.Unlock()
		return
	}
	next := prev
	mutate(&next)
	if s.composerPrefsSaving == nil {
		s.composerPrefsSaving = make(map[string]bool)
	}
	s.composerPrefsSaving[threadID] = true
	s.applyComposerPrefsLocked(threadID, next)
	s.mu.Unlock()
	s.invalidate()

	go func() {
		err := s.client.SetThreadComposerPrefs(threadID, next)
		s.mu.Lock()
		delete(s.composerPrefsSaving, threadID)
		if err != nil {
			s.applyComposerPrefsLocked(threadID, prev)
			s.toastMessage = failMsg + ": " + err.Error()
		} else {
			s.applyComposerPrefsLocked(threadID, next)
		}
		projectID := s.projectIDForRememberLocked(threadID)
		s.mu.Unlock()
		s.invalidate()
		// 执行侧的模型与强度只能从这里改（选模型、调强度、跟随主导、配对、重置），统一在这里记下供新建会话沿用。
		if err == nil && (next.BeesProvider != prev.BeesProvider || next.BeesModel != prev.BeesModel || next.BeesEffort != prev.BeesEffort) {
			rememberSwarmBees(projectID, next.BeesProvider, next.BeesModel, next.BeesEffort)
		}
		if err == nil && onSaved != nil {
			onSaved(next)
		}
	}()
}

// enableSwarmWithGlobal 切换当前会话的 Swarm。
// 开启时若全局总开关未开且未被启动参数锁定，先联动打开全局开关并持久化；关闭时不改全局开关。
func (s *chatState) enableSwarmWithGlobal(enabled bool) {
	if s == nil {
		return
	}
	if enabled {
		if st := getChatSettings(s); st != nil && !st.isLocked("swarm-enabled") && !st.cfg.Orchestration.IsEnabled() {
			v := true
			// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 在两把锁之外调。
			st.mu.Lock()
			st.cfgMu.Lock()
			st.cfg.Orchestration.Enabled = &v
			st.cfgMu.Unlock()
			st.mu.Unlock()
			st.save()
		}
	}
	s.setSwarmEnabled(enabled)
}

// applySwarmPair 一键把会话切换为指定 Swarm 配对（C-HY-19）：
// Lead 侧复用单模型切换路径，Bees 侧与 Lead 强度一次性写入 ComposerPrefs，
// 随后联动开启会话 Swarm 并关闭整个弹层。
func (s *chatState) applySwarmPair(threadID string, p SwarmPair) {
	if s == nil || s.client == nil {
		return
	}
	leadEffort := ""
	if p.LeadEffort != nil {
		leadEffort = *p.LeadEffort
	}
	workerEffort := ""
	if p.WorkerEffort != nil {
		workerEffort = *p.WorkerEffort
	}
	// 配对模板没带主导强度时，按新主导模型的默认强度补齐：换模型就该套新模型的默认档。
	// 模板显式指定了强度则原样保留，不覆盖用户的编排意图。这里不持锁，取值函数要读偏好缓存。
	if leadEffort == "" && (p.LeadProvider != "" || p.LeadModel != "") {
		s.mu.Lock()
		providers := append([]ProviderInfo(nil), s.providers...)
		s.mu.Unlock()
		leadEffort = s.defaultEffortForModel(p.LeadProvider, modelPickerModelInfo(providers, p.LeadProvider, p.LeadModel))
	}

	// 配对变更时后端自动清空档位覆盖，并记下本次选中的配对；本地乐观同步清空档位。
	s.mu.Lock()
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			s.threads[i].BeeTiers = ""
			s.threads[i].PairID = p.ID
			break
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				list[i].BeeTiers = ""
				list[i].PairID = p.ID
				break
			}
		}
	}
	s.mu.Unlock()

	// 记下选中的配对：后端据此认定会话生效的档位映射组，并在配对变化时清空会话级档位覆盖。
	go func() {
		if err := s.client.SetThreadSwarmPairID(threadID, p.ID); err != nil {
			s.setToast(locale.T("miscErrRecordSwarmPair", "err", err.Error()))
		}
	}()

	// Lead 侧：provider 与当前一致时不重复下发，只切换模型（与模型行点击一致）。
	if p.LeadProvider != "" || p.LeadModel != "" {
		reqProvider := p.LeadProvider
		remembered := ModelSelection{Provider: p.LeadProvider, Model: p.LeadModel, Effort: leadEffort}
		s.mu.Lock()
		for _, th := range s.threads {
			if th.ID == threadID {
				if th.Provider == p.LeadProvider {
					reqProvider = ""
				}
				if remembered.Provider == "" {
					remembered.Provider = th.Provider
				}
				if remembered.Effort == "" {
					remembered.Effort = th.Effort
				}
				break
			}
		}
		s.mu.Unlock()

		// 配对模板会换掉主导 Agent，同样记为“上次使用”。
		s.rememberUsedProvider(p.LeadProvider)

		go func(reqProv string) {
			if err := s.client.SetThreadAgent(threadID, reqProv, p.LeadModel); err != nil {
				s.setToast(locale.T("miscErrSwitchPairLead", "err", err.Error()))
				return
			}
			if remembered.Provider != "" && remembered.Model != "" {
				s.rememberModelSelectionForThread(threadID, remembered)
			}
			s.mu.Lock()
			delete(s.commandsCache, threadID)
			if s.completionThreadID == threadID {
				s.completionKind = completionNone
				s.completionItems = nil
				s.mentionSeq++
			}
			applyLead := func(th *Thread) {
				if reqProv != "" {
					th.Provider = p.LeadProvider
				}
				if p.LeadModel != "" || reqProv == "" {
					th.Model = p.LeadModel
				}
			}
			for i := range s.threads {
				if s.threads[i].ID == threadID {
					applyLead(&s.threads[i])
					break
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == threadID {
						applyLead(&list[i])
						break
					}
				}
			}
			s.mu.Unlock()
			s.invalidate()
		}(reqProvider)
	}

	// Bees 侧与 Lead 强度一次性写入 ComposerPrefs（整体覆盖，必须单次提交）。
	s.updateComposerPrefs(threadID, func(prefs *ComposerPrefs) {
		if leadEffort != "" {
			prefs.Effort = leadEffort
		}
		prefs.BeesProvider = p.WorkerProvider
		prefs.BeesModel = p.WorkerModel
		prefs.BeesEffort = workerEffort
	}, locale.T("miscErrApplySwarmPair"))

	// 联动开启会话 Swarm（必要时先打开全局总开关）。
	s.enableSwarmWithGlobal(true)

	// 关闭整个弹层并清理列表与宽度快照状态。
	resetComposerModelPickerState(threadID)
	s.invalidate()
}

// toggleInteractionMode 在当前会话的 build 与 plan 之间切换；没有选中会话时不做任何事。
func (s *chatState) toggleInteractionMode() {
	s.mu.Lock()
	threadID := s.selectedThreadID
	s.mu.Unlock()
	if threadID == "" {
		return
	}
	s.updateComposerPrefsWith(threadID, func(p *ComposerPrefs) {
		if p.InteractionMode == "plan" {
			p.InteractionMode = "build"
		} else {
			p.InteractionMode = "plan"
		}
	}, locale.T("miscErrToggleInteractionMode"), nil)
}

// runtimeModeOption 定义单个运行权限档位的元数据。
type runtimeModeOption struct {
	mode     string
	titleKey string
	summary  string
}

var runtimeModeOptions = []runtimeModeOption{
	{
		mode:     "supervised",
		titleKey: "miscPermSupervised",
		summary:  "询问后再执行命令和改文件",
	},
	{
		mode:     "auto",
		titleKey: "miscPermAuto",
		summary:  "改文件和只读命令不询问",
	},
	{
		mode:     "fullAccess",
		titleKey: "miscPermFullAccess",
		summary:  "不询问直接执行",
	},
}

// runtimeModeTitle 根据模式字符串获取对应的显示标题。
func runtimeModeTitle(mode string) string {
	for _, opt := range runtimeModeOptions {
		if opt.mode == mode {
			return locale.T(opt.titleKey)
		}
	}
	if mode == "" || mode == "autoAcceptEdits" || mode == "agent" {
		return locale.T("miscPermAuto")
	}
	if mode == "readonly" {
		return locale.T("miscPermReadonly")
	}
	// 未知档位不把原始英文模式名回显给用户。
	return locale.T("miscPermCustom")
}

// renderProviderIcon 根据 provider 标识渲染对应的 Agent 图标。
func renderProviderIcon(provider string, size float32) {
	renderProviderIconColor(provider, size, ThemeSecondaryText())
}

// composerModelPickerState 是 Composer 模型选择组件的展开状态（弹层、分段、二级列表与并发上限菜单）。
var composerModelPickerState = &ModelPickerState{}

// resetComposerModelPickerState 清理 Composer 模型选择组件的全部展开与残留状态。
func resetComposerModelPickerState(scopeKey string) {
	if composerModelPickerState != nil {
		composerModelPickerState.Reset()
	}
	if scopeKey != "" {
		clearModelCapsuleSnapshot(scopeKey)
	}
}

// pinnedModelPins 读取全局设置中固定的模型列表（一级页精选模型）。
func pinnedModelPins(s *chatState) []ModelPin {
	st := getChatSettings(s)
	if st == nil {
		return nil
	}
	return st.cfg.Models.Pins
}

// providerEnabledState 读取配置快照里各供应商的启用状态，供模型选择器隐藏已关闭供应商的模型。
// 只读内存中的配置，不发请求；ProviderSetting 侧的开关需要设置页缓存，Composer 没有缓存，
// 因此这里只覆盖 claude/codex/agy 与自定义端点这些由 config 控制的开关。
func providerEnabledState(s *chatState) map[string]bool {
	st := getChatSettings(s)
	if st == nil {
		return nil
	}
	return providerEnabledMap(st.cfg, nil, nil)
}

// swarmMaxBees 读取全局设置中的并发 Bee 上限。
func swarmMaxBees(s *chatState) int {
	st := getChatSettings(s)
	if st == nil {
		return 4
	}
	return st.cfg.Orchestration.MaxBees
}

// composerBeeNameMinWidth 是胶囊里子代理短名的最小可用宽度：底行比这窄时只留子代理图标。
const composerBeeNameMinWidth = float32(480)

// renderModelSelector 渲染输入框底部的模型选择组件（Swarm 模式：主导/执行两侧、配对模板与并发上限）。
// 组件实现见 model_picker.go，这里只把会话与全局设置的状态、偏好读写接到组件回调上。
// rowWidth 是底行实测宽度，用于在窄宽度下隐藏胶囊里的子代理短名。
func renderModelSelector(s *chatState, currentThread *Thread, providers []ProviderInfo, defaultProvider string, hasMessages bool, rowWidth float32) {
	s.mu.Lock()
	prefsSaving := s.composerPrefsSaving[currentThread.ID] || s.sending
	s.mu.Unlock()

	currentProvider := currentThread.Provider
	if currentProvider == "" {
		currentProvider = defaultProvider
	}
	if currentProvider == "" && len(providers) > 0 {
		currentProvider = providers[0].ID
	}

	// 主导侧：会话未指定模型时优先使用上次记录的模型（先按会话所属项目，其次全局），
	// 其次使用该 provider 模型列表的第一个。
	leadSelection := resolveModelPickerSelectionForProject(providers, ModelSelection{Provider: currentProvider, Model: currentThread.Model}, currentThread.ProjectID, pinnedModelPins(s), s.invalidate)
	leadSelection.Effort = currentThread.Effort
	leadInfo := modelPickerModelInfo(providers, currentProvider, leadSelection.Model)
	leadPin := modelPreferencePin(currentProvider, leadInfo.ID)
	s.loadModelPreference(leadPin)
	// 快速模式读当前会话的 Thread.FastMode，模型偏好只作为新建会话的默认值。
	leadSelection.Fast = currentThread.FastMode

	// 执行侧：未指定 provider/model 时跟随主导，复用主导的偏好 pin。
	beesFollowsLead := currentThread.BeesProvider == "" && currentThread.BeesModel == ""
	beesSelection := ModelSelection{Provider: currentThread.BeesProvider, Model: currentThread.BeesModel, Effort: currentThread.BeesEffort}
	beesPin := leadPin
	if !beesFollowsLead {
		beesInfo := modelPickerModelInfo(providers, currentThread.BeesProvider, currentThread.BeesModel)
		beesPin = modelPreferencePin(currentThread.BeesProvider, beesInfo.ID)
		s.loadModelPreference(beesPin)
	}
	// 执行侧跟随主导时没有独立的会话快速字段，直接沿用会话值；自定义执行侧仍读其模型偏好。
	if beesFollowsLead {
		beesSelection.Fast = currentThread.FastMode
	} else {
		beesSelection.Fast = s.modelPreference(beesPin).FastMode
	}

	swarmOn := false
	// 子代理自己不带团队：嵌入的输入框不拉取 Swarm 状态，也不显示主导/执行配对。
	if !s.embeddedBee {
		s.ensureSwarm()
		if hp := getSwarmPanelState(s); hp != nil {
			swarmPanelMu.Lock()
			swarmOn = hp.state.Enabled
			swarmPanelMu.Unlock()
		}
	}

	// 胶囊固定显示模型短名，配对名放在悬停提示和面板里。
	modelTitle := modelPickerDisplayName(providers, currentProvider, leadSelection.Model)
	capsuleLabel := modelShortDisplayName(providers, currentProvider, leadSelection.Model)
	if composerChinTierFor(s, rowWidth) == composerChinNarrow {
		name := []rune(capsuleLabel)
		if len(name) > 8 {
			capsuleLabel = string(name[:8]) + "…"
		}
	}
	pairs := swarmPairsFromSettings(s, providers, pinnedModelPins(s))
	var pairTierOverrides map[string]config.SwarmTierOverride
	modelTooltip := locale.T("miscTooltipModel", "model", modelTitle)
	matchedPair := false
	if swarmOn {
		if pair, ok := currentSwarmPairFor(pairs, currentThread.PairID, currentProvider, leadSelection.Model, currentThread.BeesProvider, currentThread.BeesModel); ok {
			modelTooltip = swarmPairTooltip(pair, currentThread.Effort, providers)
			matchedPair = true
			pairTierOverrides = pair.BeeTiers
		}
	}
	if tip := effortSignalTip(leadInfo.Efforts, currentThread.Effort, leadInfo.DefaultEffort); tip != "" {
		modelTooltip += "\n" + tip
	}
	// 编组开启且子代理另配模型时，悬停提示补一行子代理全名与强度。
	if swarmOn && !beesFollowsLead && !matchedPair {
		beeInfo := modelPickerModelInfo(providers, currentThread.BeesProvider, currentThread.BeesModel)
		line := locale.T("miscTooltipBee", "model", modelPickerDisplayName(providers, currentThread.BeesProvider, currentThread.BeesModel))
		if tip := effortSignalTip(beeInfo.Efforts, currentThread.BeesEffort, beeInfo.DefaultEffort); tip != "" {
			line += " · " + tip
		}
		modelTooltip += "\n" + line
	}

	tiers := swarmTiersFromSettings(s)
	var tierOverrides map[string]config.SwarmTierOverride
	if strings.TrimSpace(currentThread.BeeTiers) != "" {
		_ = json.Unmarshal([]byte(currentThread.BeeTiers), &tierOverrides)
	}

	// 档位绑定的模型会覆盖会话子线程模型，胶囊文字只显示会话模型，差异补在悬停提示里。
	if swarmOn {
		tierBeesProvider, tierBeesModel := currentThread.BeesProvider, currentThread.BeesModel
		if tierBeesProvider == "" {
			tierBeesProvider = currentProvider
		}
		if tierBeesModel == "" {
			tierBeesModel = leadSelection.Model
		}
		if lines := tierModelDiffLines(tiers, pairTierOverrides, tierOverrides, tierBeesProvider, tierBeesModel); len(lines) > 0 {
			modelTooltip += "\n" + locale.T("miscTooltipBeeTiersHeader") + "\n" + strings.Join(lines, "\n")
		}
	}

	threadID := currentThread.ID
	// 子代理输入框（嵌入的 bee composer）里改模型或强度不代表用户的新会话选择：
	// 不写入“上次使用的模型”，否则新建会话会被子代理模型顶替。只有主输入框才记忆。
	rememberLead := func(sel ModelSelection) {
		if s.embeddedBee {
			return
		}
		s.rememberModelSelectionForThread(threadID, sel)
	}
	pickerMode, pickerState := ModelPickerSwarm, composerModelPickerState
	if s.embeddedBee {
		// 子代理的输入框只选单个模型，不列配对，展开状态也用自己的一份，不与主输入框联动。
		pickerMode, pickerState = ModelPickerSimple, s.embeddedPicker
		pairs = nil
	}
	var personas []MagpiePersona
	var currentPersona string
	var onPersona func(string)
	var onOpen func()
	if !s.embeddedBee {
		// 首次渲染时补拉人设：已加载、正在加载或还在退避期时由 loadHeaderPersonas 自己跳过，不会按帧重复发起。
		s.loadHeaderPersonas(currentProvider, leadSelection.Model, false)
		personas = s.headerPersonas(currentProvider, leadSelection.Model)
		currentPersona = s.threadPersona(threadID)
		onPersona = func(id string) {
			current := s.threadPersona(threadID)
			value, ok := personaMenuWriteValue(current, id)
			if !ok {
				return
			}
			s.updateComposerPrefs(threadID, func(p *ComposerPrefs) {
				p.Persona = value
			}, locale.T("miscErrSwitchPersona"))
		}
		onOpen = func() {
			// 打开模型浮窗时强制刷新一次人设，网关上新增的人设不必等下次重启就能看到。
			s.loadHeaderPersonas(currentProvider, leadSelection.Model, true)
		}
	}
	// 模型目录为空时，选择器里提供「重新探测」按钮：重新拉取供应商目录。
	renderModelPicker(modelPickerCatalogFor(s).apply(ModelPickerProps{
		Mode:              pickerMode,
		KeyPrefix:         composerKeyPrefix(s, threadID),
		ScopeKey:          threadID,
		State:             pickerState,
		Selection:         leadSelection,
		Bees:              beesSelection,
		SwarmOn:           swarmOn,
		HasMessages:       hasMessages,
		Disabled:          prefsSaving,
		LeadDisabled:      prefsSaving || s.modelPreferenceBusy(leadPin),
		BeesDisabled:      prefsSaving || s.modelPreferenceBusy(beesPin),
		Pairs:             pairs,
		PairID:            currentThread.PairID,
		MaxBees:           swarmMaxBees(s),
		Tiers:             tiers,
		TierOverrides:     tierOverrides,
		PairTierOverrides: pairTierOverrides,
		CapsuleLabel:      capsuleLabel,
		HideBeeName:       rowWidth > 0 && rowWidth < composerBeeNameMinWidth,
		NoEffortSignal:    composerChinTierFor(s, rowWidth) == composerChinNarrow,
		Tooltip:           modelTooltip,
		Personas:          personas,
		Persona:           currentPersona,
		OnPersona:         onPersona,
		OnOpen:            onOpen,
		OnPickModel: func(side ModelPickerSide, prov ProviderInfo, m ModelInfo) {
			if side == ModelPickerSideLead {
				// 新模型配了默认强度就记它，否则沿用旧强度；不支持就记空强度。
				// 这里和 applyModelPickerPick 用同一个取值函数，保证“上次使用”记忆与会话实际强度一致。
				effort := s.defaultEffortForModel(prov.ID, m)
				if effort == "" {
					effort = currentThread.Effort
					if !modelSupportsEffort(m, effort) {
						effort = ""
					}
				}
				rememberLead(ModelSelection{Provider: prov.ID, Model: m.ID, Effort: effort, Fast: leadSelection.Fast})
			}
			s.applyModelPickerPick(threadID, side, currentProvider, prov, m)
		},
		OnEffort: func(side ModelPickerSide, effort string) {
			if side == ModelPickerSideBees {
				s.updateComposerPrefs(threadID, func(p *ComposerPrefs) { p.BeesEffort = effort }, locale.T("miscErrSetEffort"))
				s.setModelEffortPreference(beesPin, effort)
				return
			}
			s.updateComposerPrefs(threadID, func(p *ComposerPrefs) { p.Effort = effort }, locale.T("miscErrSetEffort"))
			s.setModelEffortPreference(leadPin, effort)
			rememberLead(ModelSelection{Provider: leadSelection.Provider, Model: leadSelection.Model, Effort: effort, Fast: leadSelection.Fast})
		},
		OnToggleFast: func(side ModelPickerSide) {
			if side == ModelPickerSideBees {
				s.toggleModelFastMode(beesPin)
				return
			}
			// 主导侧按会话切换快速模式（模型偏好不再跟随，只留给新建会话作默认值）。
			s.toggleThreadFastMode(threadID, leadSelection.Fast)
			rememberLead(ModelSelection{Provider: leadSelection.Provider, Model: leadSelection.Model, Effort: leadSelection.Effort, Fast: !leadSelection.Fast})
		},
		OnReset: func(side ModelPickerSide) {
			tab := "lead"
			pin := leadPin
			if side == ModelPickerSideBees {
				tab = "bees"
				pin = beesPin
				s.mu.Lock()
				projectID := s.projectIDForRememberLocked(threadID)
				s.mu.Unlock()
				rememberSwarmBees(projectID, "", "", "")
			} else {
				// 重置会清空强度与快速模式偏好，记录也随之回到默认。
				rememberLead(ModelSelection{Provider: leadSelection.Provider, Model: leadSelection.Model})
			}
			s.resetModelPreference(threadID, tab, pin)
		},
		OnFollowLead: func() {
			s.updateComposerPrefs(threadID, func(p *ComposerPrefs) {
				p.BeesProvider = ""
				p.BeesModel = ""
			}, locale.T("miscErrSetBeeModel"))
			s.invalidate()
		},
		OnToggleSwarm: func(on bool) {
			s.enableSwarmWithGlobal(on)
		},
		OnApplyPair: func(pair SwarmPair) {
			s.applySwarmPair(threadID, pair)
		},
		OnSetMaxBees: func(n int) {
			if st := getChatSettings(s); st != nil {
				// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 在两把锁之外调。
				st.mu.Lock()
				st.cfgMu.Lock()
				st.cfg.Orchestration.MaxBees = n
				st.cfgMu.Unlock()
				st.mu.Unlock()
				st.save()
			}
			s.invalidate()
		},
		OnSetTierOverride: func(tierID string, ov *config.SwarmTierOverride) {
			s.mu.Lock()
			curBeeTiers := ""
			for _, th := range s.threads {
				if th.ID == threadID {
					curBeeTiers = th.BeeTiers
					break
				}
			}
			s.mu.Unlock()

			newOverrides := make(map[string]config.SwarmTierOverride)
			if strings.TrimSpace(curBeeTiers) != "" {
				_ = json.Unmarshal([]byte(curBeeTiers), &newOverrides)
			}
			if ov == nil {
				delete(newOverrides, tierID)
				if composerModelPickerState != nil && composerModelPickerState.TierEditing == tierID {
					composerModelPickerState.TierEditing = ""
				}
			} else {
				newOverrides[tierID] = *ov
			}

			payload := ""
			if len(newOverrides) > 0 {
				if data, err := json.Marshal(newOverrides); err == nil {
					payload = string(data)
				}
			}

			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == threadID {
					s.threads[i].BeeTiers = payload
					break
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == threadID {
						list[i].BeeTiers = payload
						break
					}
				}
			}
			s.mu.Unlock()
			s.invalidate()

			if s.client != nil && threadID != "" {
				go func(tid, p string) {
					if err := s.client.SetThreadBeeTiers(tid, p); err != nil {
						s.setToast(locale.T("miscErrUpdateTierConfig", "err", err.Error()))
					}
				}(threadID, payload)
			}
		},
		OnResetTierOverrides: func() {
			if composerModelPickerState != nil {
				composerModelPickerState.TierEditing = ""
			}
			payload := ""
			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == threadID {
					s.threads[i].BeeTiers = payload
					break
				}
			}
			for _, list := range s.threadsByProj {
				for i := range list {
					if list[i].ID == threadID {
						list[i].BeeTiers = payload
						break
					}
				}
			}
			s.mu.Unlock()
			s.invalidate()

			if s.client != nil && threadID != "" {
				go func(tid string) {
					if err := s.client.SetThreadBeeTiers(tid, ""); err != nil {
						s.setToast(locale.T("miscErrResetTierConfig", "err", err.Error()))
					}
				}(threadID)
			}
		},
		Invalidate: s.invalidate,
	}))
}

// rememberModelSelectionForThread 按场景记录“上次使用”的模型选择：
// 项目非空时写项目场景记录 last_model 与项目桶，项目为空（快速对话）时只写 last_model_quick。
func (s *chatState) rememberModelSelectionForThread(threadID string, sel ModelSelection) {
	projectID := ""
	if s != nil {
		s.mu.Lock()
		projectID = s.projectIDForRememberLocked(threadID)
		s.mu.Unlock()
	}
	saveLastModelSelection(projectID, sel)
	if strings.TrimSpace(projectID) != "" {
		saveProjectModelSelection(projectID, sel)
	}
}

// projectIDForRememberLocked 返回会话所属项目，调用方需持有 s.mu。
// 内置「对话」项目归为快速对话场景，返回空串以写入 quick 记忆。
func (s *chatState) projectIDForRememberLocked(threadID string) string {
	if th, ok := s.threadSnapshotLocked(threadID); ok {
		if chatsID := s.chatsProjectID(); chatsID != "" && th.ProjectID == chatsID {
			return ""
		}
		return th.ProjectID
	}
	return ""
}

// rememberedFastFor 返回记忆里同一 provider+model 的快速模式；模型不同时按未开启处理。
func rememberedFastFor(provider, model string) bool {
	if last, ok := loadLastModelSelection(); ok && last.Provider == provider && last.Model == model {
		return last.Fast
	}
	return false
}

// threadSnapshotLocked 返回指定会话在本地列表里的副本，找不到时 ok=false。调用方需持有 s.mu。
func (s *chatState) threadSnapshotLocked(threadID string) (Thread, bool) {
	if threadID == "" {
		return Thread{}, false
	}
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			return s.threads[i], true
		}
	}
	for _, list := range s.threadsByProj {
		for i := range list {
			if list[i].ID == threadID {
				return list[i], true
			}
		}
	}
	return Thread{}, false
}

// modelSupportsEffort 判断模型是否支持指定推理强度：空值表示跟随模型默认，总是支持。
func modelSupportsEffort(m ModelInfo, effort string) bool {
	if effort == "" {
		return true
	}
	for _, e := range m.Efforts {
		if e == effort {
			return true
		}
	}
	return false
}

// applyModelPickerPick 处理模型选择组件中点击某个模型后的动作：
// 执行侧只写入会话的 Bees 偏好；主导侧走单模型切换路径（provider 与当前一致时不重复下发）。
func (s *chatState) applyModelPickerPick(threadID string, side ModelPickerSide, currentProvider string, prov ProviderInfo, m ModelInfo) {
	// 新模型的默认强度（用户偏好 > 模型默认档）；为空表示该模型没有可用默认值，走下面的原有清理逻辑。
	targetEffort := s.defaultEffortForModel(prov.ID, m)
	if side == ModelPickerSideBees {
		s.updateComposerPrefs(threadID, func(p *ComposerPrefs) {
			p.BeesProvider = prov.ID
			p.BeesModel = m.ID
			// 新模型配了默认强度就直接套用，否则新模型不支持当前子代理推理强度时一并重置，避免旧模型的档位残留。
			if targetEffort != "" {
				p.BeesEffort = targetEffort
			} else if !modelSupportsEffort(m, p.BeesEffort) {
				p.BeesEffort = ""
			}
		}, locale.T("miscErrSetBeeModel"))
		s.invalidate()
		return
	}

	reqProvider := ""
	if prov.ID != currentProvider {
		reqProvider = prov.ID
	}
	reqModel := m.ID
	newProvider := prov.ID

	// 主导侧选中的 Agent 就是“上次使用”，写回设置后当前进程的新建会话立即沿用。
	s.rememberUsedProvider(newProvider)

	go func() {
		if err := s.client.SetThreadAgent(threadID, reqProvider, reqModel); err != nil {
			s.setToast(locale.T("miscErrSwitchModel", "err", err.Error()))
			return
		}
		s.mu.Lock()
		// 切换前的强度/快速模式：模型切换不动这些字段，先读旧值，写入新模型后按新模型能力重置。
		prevEffort, prevFast, prevSpeedTier := "", false, ""
		if prev, ok := s.threadSnapshotLocked(threadID); ok {
			prevEffort, prevFast, prevSpeedTier = prev.Effort, prev.FastMode, prev.SpeedTier
		}
		delete(s.commandsCache, threadID)
		if s.completionThreadID == threadID {
			s.completionKind = completionNone
			s.completionItems = nil
			s.mentionSeq++
		}
		for i := range s.threads {
			if s.threads[i].ID == threadID {
				if reqProvider != "" {
					s.threads[i].Provider = newProvider
				}
				s.threads[i].Model = reqModel
				break
			}
		}
		for _, list := range s.threadsByProj {
			for i := range list {
				if list[i].ID == threadID {
					if reqProvider != "" {
						list[i].Provider = newProvider
					}
					list[i].Model = reqModel
					break
				}
			}
		}
		s.mu.Unlock()

		// 旧模型的强度、快速模式与速率档位未必被新模型支持：不支持就重置，避免参数残留到新模型。
		effortAfter := prevEffort
		if targetEffort != "" {
			// 新模型有默认强度：直接套用；与切换前一致时不重复下发，避免多余的 RPC 与界面抖动。
			effortAfter = targetEffort
			if targetEffort != prevEffort {
				s.updateComposerPrefs(threadID, func(p *ComposerPrefs) { p.Effort = targetEffort }, locale.T("miscErrResetEffort"))
			}
		} else if !modelSupportsEffort(m, prevEffort) {
			effortAfter = ""
			s.updateComposerPrefs(threadID, func(p *ComposerPrefs) { p.Effort = "" }, locale.T("miscErrResetEffort"))
		}
		if nextFast := prevFast && m.SupportsFast; nextFast != prevFast || prevSpeedTier != "" {
			if err := s.client.SetThreadFastMode(threadID, nextFast, ""); err != nil {
				s.setToast(locale.T("miscErrResetFastMode", "err", err.Error()))
			} else {
				s.mu.Lock()
				s.applyThreadFastModeLocked(threadID, nextFast, "")
				s.mu.Unlock()
			}
		}
		// 重置之后按切换后的模型再记一次，避免记忆里留下未被支持的旧强度/旧快速模式。
		if !s.embeddedBee && newProvider != "" && reqModel != "" {
			s.rememberModelSelectionForThread(threadID, ModelSelection{Provider: newProvider, Model: reqModel, Effort: effortAfter, Fast: prevFast && m.SupportsFast})
		}
		s.invalidate()
	}()
}

// renderSwarmSideTabs 渲染顶部主导/执行分段控件，供斜杠命令与测试直接复用。
func renderSwarmSideTabs(s *chatState, th *Thread, swarmOn bool) {
	renderModelPickerSideTabs(ModelPickerProps{
		Mode:      ModelPickerSwarm,
		KeyPrefix: "composer-",
		ScopeKey:  th.ID,
		State:     composerModelPickerState,
		Selection: ModelSelection{Effort: th.Effort},
		Bees:      ModelSelection{Effort: th.BeesEffort},
		SwarmOn:   swarmOn,
		OnToggleSwarm: func(on bool) {
			s.enableSwarmWithGlobal(on)
		},
		Invalidate: s.invalidate,
	}, composerModelPickerState)
}

// getProviderQuotaUsed 优先读取 Composer 额度缓存，为空时回退到设置状态中的用量百分比缓存。
func getProviderQuotaUsed(s *chatState, providerID string) (float64, bool) {
	if windows := getChatQuotaWindowsForProvider(s, providerID); len(windows) > 0 {
		return windows[0].UsedPercent, true
	}
	st := getChatSettings(s)
	if st == nil {
		return 0, false
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.providerRows.quota == nil {
		return 0, false
	}
	windows, ok := st.providerRows.quota[providerID]
	if !ok || len(windows) == 0 {
		return 0, false
	}
	return windows[0].UsedPercent, true
}

// ensureProviderQuotaLoaded 在用户进入模型列表等事件中按需触发供应商配额与状态加载。
func ensureProviderQuotaLoaded(s *chatState) {
	st := getChatSettings(s)
	if st == nil {
		return
	}
	st.mu.Lock()
	needLoad := !st.providerRows.loaded && !st.providerRows.loading
	st.mu.Unlock()
	if needLoad {
		st.loadProviderRows()
	}
}

// swarmPairsFromSettings 返回当前目录就绪的原始配对。
func swarmPairsFromSettings(s *chatState, providers []ProviderInfo, pins []ModelPin) []SwarmPair {
	st := getChatSettings(s)
	if st == nil {
		return nil
	}
	st.cfgMu.Lock()
	cfg := st.cfg
	st.cfgMu.Unlock()
	return readySwarmPairs(cfg, cfg.Orchestration.Pairs, providers, pins)
}

// swarmTiersFromSettings 读取全局设置中的 Swarm 档位列表。
func swarmTiersFromSettings(s *chatState) []config.SwarmTier {
	st := getChatSettings(s)
	if st == nil {
		return nil
	}
	return st.cfg.Orchestration.Tiers
}

// tierModelDiffLines 列出与会话子线程模型不同的档位绑定模型，供模型胶囊悬停提示说明。
// 未绑定模型的档位跟随会话子线程模型，不计入差异。
func tierModelDiffLines(tiers []config.SwarmTier, pairOverrides, sessionOverrides map[string]config.SwarmTierOverride, beesProvider, beesModel string) []string {
	var lines []string
	for _, tier := range tiers {
		prov, model, _, _ := effectiveTierModel(tier, pairOverrides, sessionOverrides)
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if prov == beesProvider && model == beesModel {
			continue
		}
		name := tier.Name
		if name == "" {
			name = tier.ID
		}
		line := locale.T("miscTierModelLinePrefix", "name", name)
		if prov != "" {
			line += prov + "/"
		}
		lines = append(lines, line+model)
	}
	return lines
}

// swarmPanelEnabled 只读返回当前会话的 Swarm 面板开关状态。
func swarmPanelEnabled(s *chatState) bool {
	hp := getSwarmPanelState(s)
	if hp == nil {
		return false
	}
	swarmPanelMu.Lock()
	defer swarmPanelMu.Unlock()
	return hp.state.Enabled
}

// modelPreferencePin 为 CLI 的空默认模型 ID 提供可持久化的标识，不改变运行时模型 ID。
func modelPreferencePin(provider, modelID string) ModelPin {
	if modelID == "" {
		modelID = "default"
	}
	return ModelPin{Provider: provider, ModelID: modelID}
}

var iconChevronLeft = parseLucideSVG(`<path d="m15 18-6-6 6-6"/>`)

// contextUsageFraction 计算已用 tokens 占上下文窗口上限的比例（0.0 ~ 1.0）。
// 若 limit <= 0 或 used <= 0 则返回 0；超过上限时截断到 1.0。
func contextUsageFraction(used, limit int64) float64 {
	if limit <= 0 || used <= 0 {
		return 0
	}
	f := float64(used) / float64(limit)
	if f > 1.0 {
		return 1.0
	}
	return f
}

// contextUsagePercent 计算已用 tokens 占上下文窗口上限的百分比（0.0 ~ 100.0）。
func contextUsagePercent(used, limit int64) float64 {
	return contextUsageFraction(used, limit) * 100.0
}

// contextUsageTooltip 生成上下文圆环悬停提示文本，格式为「已用 X / 上限 Y tokens」。
func contextUsageTooltip(used, limit int64) string {
	return locale.T("miscContextUsageTooltip", "used", formatTokenCount(used), "limit", formatTokenCount(limit))
}

// makeContextMeterSVG 生成包含背景圆环与进度圆弧的矢量图。
// dark 参数用于保证在深色背景下底环和进度弧均清晰明亮。
// contextMeterSVGCache 缓存已解析的上下文用量圆环（键为外观与进度），上限 64 条后整表清空。
// 圆环每帧在每个 composer 里都画一次，进度以 0.01 周长为精度（与 dasharray 的两位小数一致），
// 不缓存就是每帧重新拼 SVG 文本并整份解析。
var (
	contextMeterSvgMu    sync.Mutex
	contextMeterSvgCache = make(map[string]*ui.SVG, 64)
)

const contextMeterSvgCacheMax = 64

func makeContextMeterSVG(dark bool, fraction float64, isWarning bool) *ui.SVG {
	if fraction < 0 {
		fraction = 0
	}
	if fraction > 1.0 {
		fraction = 1.0
	}
	// 周长 2 * π * r (r=9, 对应 24x24 viewBox)
	const circumference = 56.548667764616276
	dash := fraction * circumference
	gap := circumference - dash
	cacheKey := fmt.Sprintf("%t|%t|%.2f", dark, isWarning, dash)
	contextMeterSvgMu.Lock()
	cached := contextMeterSvgCache[cacheKey]
	contextMeterSvgMu.Unlock()
	if cached != nil {
		return cached
	}
	bgStroke := "rgba(255, 255, 255, 0.30)"
	activeStroke := "#60A5FA" // 亮蓝色，在深色背景下清晰可见
	if !dark {
		bgStroke = "rgba(0, 0, 0, 0.18)"
		activeStroke = "#2563EB"
	}
	if isWarning {
		activeStroke = "#F59E0B"
	}
	content := fmt.Sprintf(
		`<circle cx="12" cy="12" r="9" fill="none" stroke="%s" stroke-width="2.5"/>`+
			`<circle cx="12" cy="12" r="9" fill="none" stroke="%s" stroke-width="2.5" stroke-linecap="round" stroke-dasharray="%.2f %.2f" transform="rotate(-90 12 12)"/>`,
		bgStroke, activeStroke, dash, gap,
	)
	data := fmt.Sprintf(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">%s</svg>`, content)
	svg := ui.MustParseSVG([]byte(data))
	contextMeterSvgMu.Lock()
	if len(contextMeterSvgCache) >= contextMeterSvgCacheMax {
		contextMeterSvgCache = make(map[string]*ui.SVG, contextMeterSvgCacheMax)
	}
	contextMeterSvgCache[cacheKey] = svg
	contextMeterSvgMu.Unlock()
	return svg
}

// latestTurnUsageLocked 返回会话里索引最大的一轮用量，即最近一轮真正进入模型的上下文。
// 调用方需持有 s.mu；不能直接拿 threadUsage.Total，那是全会话累计计费，多轮后会远超实际占用。
func latestTurnUsageLocked(u ThreadUsage) (TokenUsage, bool) {
	latest := -1
	var usage TokenUsage
	for idx, turn := range u.Turns {
		if idx > latest {
			latest = idx
			usage = turn
		}
	}
	return usage, latest >= 0
}

// currentThreadContextTokens 获取当前会话的上下文占用与上下文上限 tokens。
// 占用优先取该轮最后一次模型请求实际带入的上下文（ContextTokens），拿不到时退回
// 最新一轮的输入 + 输出；不是全会话累计计费的 Total。
// 上限优先取最新一轮用量里 CLI 上报的 ContextWindow（实测值，能认出 1M 变体、聚合型 CLI 的模型名），
// 没有时取当前会话模型在模型目录（models.dev）里的 ContextLimit；模型 id 未命中目录时先用
// 会话摘要携带的 ContextWindow（后端按 internal/remote/models.go modelContextLimit 兜底表算出），
// 为 0 时再退回目录里第一个带窗口的行，让圆环与侧栏悬浮卡同源。都拿不到时返回 ok=false，
// 不再用固定默认值兜底，否则小窗口模型被低估、大窗口模型被高估，圆环比例完全失真。
func currentThreadContextTokens(s *chatState, currentThread *Thread) (used int64, limit int64, ok bool) {
	if s == nil || currentThread == nil {
		return 0, 0, false
	}
	s.mu.Lock()
	turn, hasTurn := latestTurnUsageLocked(s.threadUsage)
	foundInCatalog := false
	for _, p := range s.providers {
		if p.ID == currentThread.Provider {
			limit = resolveModelInfo(p.Models, currentThread.Model).ContextLimit
			if limit <= 0 {
				// 模型 id 对不上目录（pi/omp 等聚合型 CLI 的模型名带上游前缀、目录里只有占位行）时，
				// 先用后端摘要按 modelContextLimit 兜底表算出的 ContextWindow，它为 0 时才退回该
				// provider 目录里任一带窗口的行，让圆环与侧栏悬浮卡同源，避免恒显示「暂无上下文用量数据」。
				// 目录里已经有该模型、只是没给出上限时仍报无数据，不拿别的模型顶分母。
				_, foundInCatalog = findModelInfo(p.Models, currentThread.Model)
				if !foundInCatalog {
					if currentThread.ContextWindow > 0 {
						limit = currentThread.ContextWindow
					} else {
						limit = firstModelContextLimit(p.Models)
					}
				}
			}
			break
		}
	}
	if limit <= 0 && !foundInCatalog && currentThread.ContextWindow > 0 {
		limit = currentThread.ContextWindow
	}
	s.mu.Unlock()

	if !hasTurn {
		return 0, limit, false
	}
	used = turn.Input + turn.Output
	// agy 等 provider 收尾上报的 Input 是整轮多步累计的计费用量（可远超窗口上限），
	// 单次请求实际带入的上下文由 ContextTokens 单独给出；缺省为 0 时沿用旧口径。
	if turn.ContextTokens > 0 {
		used = turn.ContextTokens
	}
	// CLI 上报的窗口上限比目录里的静态值准（例如 1M 变体、目录里只有占位行的聚合型 CLI），
	// 有值时优先用它；为 0 时沿用上面按目录解析出的 limit。
	if turn.ContextWindow > 0 {
		limit = turn.ContextWindow
	}
	if limit <= 0 {
		return used, 0, false
	}
	return used, limit, true
}

// firstModelContextLimit 返回目录里第一个已知的上下文上限，未知时返回 0。
func firstModelContextLimit(models []ModelInfo) int64 {
	for _, m := range models {
		if m.ContextLimit > 0 {
			return m.ContextLimit
		}
	}
	return 0
}

// renderContextMeter 渲染上下文用量圆环，并以圆环为锚点打开用量面板。
func renderContextMeter(s *chatState, currentThread *Thread) {
	if currentThread == nil {
		return
	}
	used, limit, ok := currentThreadContextTokens(s, currentThread)
	fraction := contextUsageFraction(used, limit)
	tooltip := contextUsageTooltip(used, limit)
	if !ok || limit <= 0 {
		tooltip = locale.T("miscContextUsageEmpty")
	}
	isWarning := fraction > 0.85

	meter := ui.ButtonBase().Key("composer-context-meter").
		Label(locale.T("miscContextUsageLabel")).
		Tooltip(tooltip).
		Style(ui.Style{Width: style.Px(composerActionBtnSize), Height: style.Px(composerActionBtnSize), Radius: RadiusMD}).
		OnClick(func() {
			s.composerView.usageOpen = !s.composerView.usageOpen
		})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	composerHoverBg(meter, s.composerView.usageOpen || meter.Hovered())

	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(meter, "button-press-scale", true && meter.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	meter.Scale(scale, scale)
	meter.Children(func() {
		ui.Image(makeContextMeterSVG(isDark(), fraction, isWarning)).
			Style(ui.Style{Width: style.Px(composerContextMeterImageSize), Height: style.Px(composerContextMeterImageSize)}).
			Fit(ui.Contain)
	})
	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(meter, &s.composerView.usageOpen, func() {
		s.composerView.usageOpen = false
	}, func() {
		renderUsagePanel(s, currentThread)
	})
}

// composerChinTier 按底栏实测宽度选择收缩档位；首帧宽度未知时保留完整布局。
type composerChinSize int

const (
	composerChinFull composerChinSize = iota
	composerChinNoShortcut
	composerChinIcons
	composerChinNarrow
)

// composerChinTierFor 在通用档位之上给浮动面板里的子代理输入框放宽一档：
// 浮窗只有单模型胶囊，主输入框的阈值对它偏紧，所以同等宽度下少收一档。
func composerChinTierFor(s *chatState, width float32) composerChinSize {
	tier := composerChinTier(width)
	if s != nil && s.embeddedBee && tier > composerChinFull {
		return tier - 1
	}
	return tier
}

func composerChinTier(width float32) composerChinSize {
	switch {
	case width <= 0 || width >= 576:
		return composerChinFull
	case width >= 480:
		return composerChinNoShortcut
	case width >= 384:
		return composerChinIcons
	default:
		return composerChinNarrow
	}
}
