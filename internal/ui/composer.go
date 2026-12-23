package mcodeui

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"slices"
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

// composerViewState 维护 Composer 的轻量 UI 视图状态（仅在 UI 线程访问）。
type composerViewState struct {
	planPillOpen              bool                 // 待办条的清单是否展开
	planBarThread             string               // 待办条上一次可见时所属的会话
	planBarTotal              int                  // 待办条上一次可见时的清单项数，用来认出「同一份清单」做完
	planBarShown              bool                 // 待办条是否在显示（含全部完成后的停留）
	planBarDoneAt             time.Time            // 全部完成状态开始的时间，零值表示未进入
	planBarHiding             bool                 // 全部完成的停留已结束，条正在收起
	planBarRowOpen            map[int]bool         // 展开成多行的待办行
	planBarScroll             *ui.ScrollState      // 待办清单滚动位置
	prBarShown                bool                 // PR 会话条是否已展示
	prBarThread               string               // PR 会话条当前所属会话
	prConfirmOpen             bool                 // PR 合并确认浮层是否打开
	prConfirmOpenSig          *ui.Signal[bool]     // PR 合并确认浮层开关信号
	backgroundTasksOpen       bool                 // 后台任务胶囊的浮层是否打开
	backgroundTasksOpenSig    *ui.Signal[bool]     // 后台任务浮层开关信号
	backgroundTaskExpanded    string               // 当前展开的消息 ID。
	backgroundTaskThread      string               // 后台任务浮层所属会话。
	backgroundTaskLog         string               // 最近一次获取的日志。
	backgroundTaskLogID       string               // 日志所属消息 ID。
	backgroundTaskLogPending  bool                 // 是否有日志请求在途。
	backgroundTaskLogNext     time.Time            // 下一次日志请求时间。
	backgroundTaskGeneration  uint64               // 展开状态变更时递增，用于丢弃过期回包。
	backgroundTaskStopping    map[string]bool      // 正在停止的消息。
	backgroundTaskStopped     map[string]time.Time // 已停止消息的动画起始时间。
	backgroundTaskScroll      *ui.ScrollState      // 日志滚动位置。
	backgroundTaskScrollOwner string               // 当前或最后展开的日志所属消息。
	downloadsOpen             bool
	downloadsOpenSig          *ui.Signal[bool]
	usageOpen                 bool
	usageOpenSig              *ui.Signal[bool]
	permissionMenuOpen        bool                          // 构建/计划 + 权限组合按钮的权限菜单是否打开
	permissionMenuOpenSig     *ui.Signal[bool]              // 权限菜单开关信号
	quotaOpen                 bool                          // 额度弹层是否打开
	quotaOpenSig              *ui.Signal[bool]              // 额度弹层开关信号
	quotaPopoverKey           string                        // 额度弹层当前锚定的组 key（关闭时清空）
	draftSig                  *ui.Signal[string]            // 主输入框文本信号
	history                   composerHistoryState          // 方向键历史导航状态
	lastThreadID              string                        // 上一帧的选中会话，用于切换会话时重置历史导航
	dockThreadID              string                        // 上一帧 Hero/Docked 判定所属的会话
	dockDocked                bool                          // 上一帧是否停靠（仅当 dockThreadID 与当前会话一致时有效）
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
	// keepingCompletionFocus 标记指针正按下补全浮层，忽略期间产生的瞬时失焦并保持主输入框焦点。
	keepingCompletionFocus bool
	// completionScroll 与 completionScrollKey 保持补全列表在局部重建时的滚动偏移。
	completionScroll    *ui.ScrollState
	completionScrollKey string
	// attachManageOpen 表示附件超过两行时打开的「全部附件」管理弹窗是否打开。
	attachManageOpen     bool
	attachManageOpenSig  *ui.Signal[bool]
	attachManageThreadID string
	attachManageScroll   *ui.ScrollState
	// attachChipWidths 缓存附件条条目最近一次测量到的宽度，避免收纳计算每帧抖动。
	attachChipWidths map[string]float32
	// dismissedTokenNotice 记录用户手动关闭的上下文 token 超限提示文案。
	dismissedTokenNotice string
	// 以下发布通道驱动输入框子区域的信号化局部刷新，避免无关 s.invalidate() 触发重建。
	externalPub    snapPub[uint64]
	queueExpandPub snapPub[uint64]
	attachExtraPub snapPub[uint64]
	downloadsPub   snapPub[uint64]
	mcpMenuPub     snapPub[uint64]
	completionPub  snapPub[uint64]
	quotaDataPub   snapPub[uint64]
	quotaOpenPub   snapPub[quotaOpenSnapshot]
	auxDataPub     snapPub[uint64]
}

type quotaOpenSnapshot struct {
	open bool
	key  string
}

var composerControlsRenderHook func()
var composerPanelRenderHook func()

func composerPubSignal(s *chatState, pick func(*composerViewState) *snapPub[uint64]) *ui.Signal[uint64] {
	if s == nil {
		return ui.NewSignal(uint64(0))
	}
	s.mu.Lock()
	p := pick(&s.composerView)
	if p.sig == nil {
		p.sig = ui.NewSignal(p.seq)
	}
	sig := p.sig
	s.mu.Unlock()
	return sig
}

func bumpComposerPub(s *chatState, pick func(*composerViewState) *snapPub[uint64]) {
	if s == nil {
		return
	}
	s.mu.Lock()
	p := pick(&s.composerView)
	seq := p.nextLocked()
	hasSig := p.sig != nil
	s.mu.Unlock()
	if hasSig {
		p.post(s, seq, seq)
	}
}

func (s *chatState) composerExternalSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.externalPub })
}
func (s *chatState) publishComposerExternal() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.externalPub })
}

func (s *chatState) composerQueueExpandSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.queueExpandPub })
}
func (s *chatState) publishComposerQueueExpand() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.queueExpandPub })
}

func (s *chatState) composerAttachExtraSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.attachExtraPub })
}
func (s *chatState) publishComposerAttachExtra() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.attachExtraPub })
}

func (s *chatState) composerDownloadsSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.downloadsPub })
}
func (s *chatState) publishComposerDownloads() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.downloadsPub })
}

func (s *chatState) composerMCPMenuSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.mcpMenuPub })
}
func (s *chatState) publishComposerMCPMenu() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.mcpMenuPub })
}

func (s *chatState) composerCompletionSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.completionPub })
}
func (s *chatState) publishComposerCompletion() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.completionPub })
}

func (s *chatState) composerQuotaDataSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.quotaDataPub })
}
func (s *chatState) publishComposerQuotaData() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.quotaDataPub })
}

func (s *chatState) composerQuotaOpenSignal() *ui.Signal[quotaOpenSnapshot] {
	if s == nil {
		return ui.NewSignal(quotaOpenSnapshot{})
	}
	s.mu.Lock()
	p := &s.composerView.quotaOpenPub
	if p.sig == nil {
		p.sig = ui.NewSignal(quotaOpenSnapshot{open: s.composerView.quotaOpen, key: s.composerView.quotaPopoverKey})
	}
	sig := p.sig
	s.mu.Unlock()
	return sig
}

func (s *chatState) composerAuxSignal() *ui.Signal[uint64] {
	return composerPubSignal(s, func(v *composerViewState) *snapPub[uint64] { return &v.auxDataPub })
}
func (s *chatState) publishComposerAux() {
	bumpComposerPub(s, func(v *composerViewState) *snapPub[uint64] { return &v.auxDataPub })
}

func (v *composerViewState) draftSignal(initial string) *ui.Signal[string] {
	if v.draftSig == nil {
		v.draftSig = ui.NewSignal(initial)
	}
	return v.draftSig
}

func (v *composerViewState) planBarScrollState() *ui.ScrollState {
	if v.planBarScroll == nil {
		v.planBarScroll = ui.NewScrollState()
	}
	return v.planBarScroll
}

func (v *composerViewState) backgroundTaskScrollState() *ui.ScrollState {
	if v.backgroundTaskScroll == nil {
		v.backgroundTaskScroll = ui.NewScrollState()
	}
	return v.backgroundTaskScroll
}

func (v *composerViewState) attachManageScrollState() *ui.ScrollState {
	if v.attachManageScroll == nil {
		v.attachManageScroll = ui.NewScrollState()
	}
	return v.attachManageScroll
}

func (v *composerViewState) prConfirmOpenSignal() *ui.Signal[bool] {
	if v.prConfirmOpenSig == nil {
		v.prConfirmOpenSig = ui.NewSignal(v.prConfirmOpen)
	}
	return v.prConfirmOpenSig
}

func (v *composerViewState) backgroundTasksOpenSignal() *ui.Signal[bool] {
	if v.backgroundTasksOpenSig == nil {
		v.backgroundTasksOpenSig = ui.NewSignal(v.backgroundTasksOpen)
	}
	return v.backgroundTasksOpenSig
}

func (v *composerViewState) downloadsOpenSignal() *ui.Signal[bool] {
	if v.downloadsOpenSig == nil {
		v.downloadsOpenSig = ui.NewSignal(v.downloadsOpen)
	}
	return v.downloadsOpenSig
}

func (v *composerViewState) setDownloadsOpen(open bool) {
	v.downloadsOpen = open
	v.downloadsOpenSignal().Set(open)
}

func (v *composerViewState) usageOpenSignal() *ui.Signal[bool] {
	if v.usageOpenSig == nil {
		v.usageOpenSig = ui.NewSignal(v.usageOpen)
	}
	return v.usageOpenSig
}

func (v *composerViewState) setUsageOpen(open bool) {
	v.usageOpen = open
	v.usageOpenSignal().Set(open)
}

func (v *composerViewState) permissionMenuOpenSignal() *ui.Signal[bool] {
	if v.permissionMenuOpenSig == nil {
		v.permissionMenuOpenSig = ui.NewSignal(v.permissionMenuOpen)
	}
	return v.permissionMenuOpenSig
}

func (v *composerViewState) setPermissionMenuOpen(open bool) {
	v.permissionMenuOpen = open
	if sig := v.permissionMenuOpenSig; sig != nil && sig.Peek() != open {
		sig.Set(open)
	}
}

func (v *composerViewState) quotaOpenSignal() *ui.Signal[bool] {
	if v.quotaOpenSig == nil {
		v.quotaOpenSig = ui.NewSignal(v.quotaOpen)
	}
	return v.quotaOpenSig
}

func (v *composerViewState) setQuotaOpen(open bool, key string) {
	v.quotaOpen = open
	v.quotaPopoverKey = key
	v.quotaOpenSignal().Set(open)
	if v.quotaOpenPub.sig != nil {
		v.quotaOpenPub.sig.Set(quotaOpenSnapshot{open: open, key: key})
	}
}

func (v *composerViewState) attachManageOpenSignal() *ui.Signal[bool] {
	if v.attachManageOpenSig == nil {
		v.attachManageOpenSig = ui.NewSignal(v.attachManageOpen)
	}
	return v.attachManageOpenSig
}

func (v *composerViewState) setAttachManageOpen(open bool) {
	v.attachManageOpen = open
	if sig := v.attachManageOpenSig; sig != nil && sig.Peek() != open {
		sig.Set(open)
	}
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
func composerHoverBgStyle(active, floating bool) style.Attr {
	if floating {
		return composerFloatingTabBgStyle(active, true)
	}
	bg := style.Transparent
	if active {
		bg = ThemeHover()
	}
	return style.Of(style.Background(bg), style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
}

func composerFloatingTabBgStyle(active, floating bool) style.Attr {
	if !floating {
		return composerHoverBgStyle(active, false)
	}
	surface := ThemeSurface()
	hoverBg := buttonOverlay(surface, ThemeHover())
	bg := surface
	if active {
		bg = hoverBg
	}
	return style.Of(style.Background(bg), style.Hover(style.Background(hoverBg)))
}

func composerHoverBgBind(active func() bool) style.Attr {
	return style.Of(
		style.Background(style.Transparent),
		style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
		style.When(active, style.Background(style.Palette.Text.Alpha(0.08))),
	)
}

func composerFloatingOverlay(key string, radius float32, active func() bool) {
	st := style.Of(
		style.Position(style.Absolute),
		style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
		style.Radius(radius),
		style.GroupHover(style.Background(style.Palette.Text.Alpha(0.08))),
	)
	if active != nil {
		st = style.Of(st, style.When(active, style.Background(style.Palette.Text.Alpha(0.08))))
	}
	ui.Box().Key(key).IgnoreInput(true).Style(st)
}

func composerPressStyle(enabled bool) style.Attr {
	if !enabled {
		return style.Attr{}
	}
	return style.When(func() bool { return !reduceMotion() }, style.Of(
		buttonMotionStyle,
		style.Pose(style.Transform{Scale: 1}),
		style.Pressed(style.Scale(buttonPressScale)),
	))
}

func composerPressStyleBind(enabled func() bool) style.Attr {
	return style.When(func() bool { return enabled() && !reduceMotion() }, style.Of(
		buttonMotionStyle,
		style.Pose(style.Transform{Scale: 1}),
		style.Pressed(style.Scale(buttonPressScale)),
	))
}

func renderComposerTabSlot(s *chatState, threadID string, items []QueuedFollowUp, isRunning bool, capsules []composerCapsule) bool {
	return renderComposerTabSlotWithDock(s, threadID, items, isRunning, capsules, false)
}

func renderComposerTabSlotWithDock(s *chatState, threadID string, items []QueuedFollowUp, isRunning bool, capsules []composerCapsule, docked bool) bool {
	// 浮动面板里嵌入的 composer 不显示改动统计标签，只保留排队消息。
	if !s.embeddedBee {
		s.ensureThreadChangeStats(threadID, isRunning, threadEndedAt(s, threadID))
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
	renderComposerQueueTabSlot(s, threadID, items, isRunning, recalling, docked)
	return false
}

func renderComposerQueueTabSlot(s *chatState, threadID string, items []QueuedFollowUp, isRunning, recalling, docked bool) {
	sortableScope := fmt.Sprintf("%p/%s/queue", s, threadID)
	isEditing := s.editingQueuedID() != ""
	// 插入按钮只在 provider 明确支持 steer 时显示；provider 尚未确定（空串）时保持原行为，
	// 点击后由 steerQueued 再给出明确提示。
	provider := s.queuedThreadProvider(threadID)
	canSteer := provider == "" || providerSupportsSteer(provider)

	ui.Column().Key("composer-tab-slot").Style(style.Gap(Space2)).PassThrough(true).Children(func() {
		// D-14：排队区默认折叠成 28pt 单行——数量 + 首条 12pt 摘要 + 展开箭头。
		// 展开状态按会话记住，点这一行切换。
		expanded := func() bool {
			_ = s.composerQueueExpandSignal().Get()
			return queueExpandedFor(s, threadID)
		}
		tabText := locale.T("miscQueueTabCount", "count", len(items))
		chevronRot := motionAnimateTo(func() float32 {
			if expanded() {
				return 180
			}
			return 0
		}, springSnappy.Duration, springSnappy.Ease)

		tabStyle := style.Of(
			style.Height(uiSizeLen(ControlMD)),
			style.Radius(RadiusXL),
			style.Padding(Space1, Space3),
			style.BorderWidth(Hairline),
			style.BorderColor(style.Palette.Border),
			composerPressStyle(true),
		)
		tabBtn := ui.ButtonBase().Key("composer-queue-tab").
			Label(tabText).
			Tooltip(locale.T("miscQueueMessages")).
			OnClick(func() {
				toggleQueueExpanded(s, threadID)
			})
		if docked {
			tabBtn.Group().Style(tabStyle, style.Background(style.Palette.Surface))
		} else {
			tabBtn.Style(tabStyle, composerHoverBgBind(expanded))
		}
		tabBtn.Children(func() {
			if docked {
				composerFloatingOverlay("composer-queue-tab-hover", RadiusXL, expanded)
			}
			ui.Row().Key("composer-queue-tab-content").
				Style(style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					ui.Icon(iconClock).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
					ui.Text(tabText).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text))
					if summary := queueCollapsedSummary(items); summary != "" {
						ui.Text("·").
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
						ui.Text(summary).
							Style(style.FontSize(uiFontBind(TypeFootnote)), style.MaxLines(1), style.TextColor(style.Palette.TextMuted))
					}
					ui.Icon(iconChevronDown).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.Rotate(func() float32 { return float32(chevronRot.Get()) }))
				})
		})

		// 展开时渲染排队消息抽屉面板
		motionUnfoldBody("composer-queue-body", expanded, func() {
			ui.Column().Key("composer-queue-panel").
				Style(style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Radius(RadiusXL), style.Padding(Space3, Space4, Space3, Space4), style.Gap(Space3)).
				Children(func() {
					// 顶部操作栏与编辑提示
					ui.Row().Key("composer-queue-panel-header").
						Style(style.Align(style.Center), style.Justify(style.SpaceBetween)).
						Children(func() {
							ui.Row().Key("composer-queue-header-left").
								Style(style.Gap(Space3), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("miscQueueTitle")).
										Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text))
									if isEditing {
										ui.Text(locale.T("miscEditingQueuedEsc")).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
									}
								})

							ui.Row().Key("composer-queue-header-actions").
								Style(style.Gap(Space3), style.Align(style.Center)).
								Children(func() {
									clearAllText := locale.T("miscClearAll")
									pressButton0 := ui.ButtonBase().Key("composer-queue-clear-all").
										Label(clearAllText).
										Tooltip(clearAllText).
										Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Text.Alpha(0.08)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(true)).
										OnClick(func() {
											s.clearQueue()
										})
									pressButton0.Children(func() {
										ui.Text(clearAllText).
											Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
									})

									// 正在编辑排队项时不提供全部退回，避免编辑态与草稿合并互相覆盖。
									if !isEditing {
										recallAllText := locale.T("miscRecallAll")
										recallBtn := ui.ButtonBase().Key("composer-queue-recall-all").
											Label(recallAllText).
											Tooltip(locale.T("miscRecallAllTooltip")).
											Disabled(recalling).
											Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Text.Alpha(0.08)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(!recalling)).
											OnClick(func() {
												s.recallAllQueued()
											})
										recallBtn.Children(func() {
											if recalling {
												LoadingIndicator(nil, "", IconSM)
												return
											}
											ui.Text(recallAllText).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
										})
									}
								})
						})

					// 排队项列表：展开后最多约 3 行高（132pt）就滚动。
					ui.ScrollView().Key("composer-queue-items-scroll").
						Style(style.MaxHeight(composerQueueScrollMaxHeight)).
						Children(func() {
							queueList := ui.Column().Key("composer-queue").Style(style.Gap(Space2))
							// 拖到行与行之间的空隙时，按最近一次悬停的落点重排。
							SortableTarget(queueList, sortableScope, "", nil, func(draggedID string) {
								if before := queueDropBeforeFor(s, draggedID); before != "" && before != draggedID {
									s.moveQueued(draggedID, before)
									setQueueDropBefore(s, draggedID, "")
								}
							})
							queueList.Children(func() {
								for _, item := range items {
									item := item
									isCurEditing := isEditing && s.editingQueuedID() == item.ID
									dropTargetSig := ui.NewSignal(false)

									rowBg := style.Palette.Text.Alpha(0.08)
									if isCurEditing {
										rowBg = style.Palette.Accent.Alpha(0.12)
									}
									row := ui.Row().Key("composer-queue-"+item.ID).
										Style(style.Align(style.Center), style.Background(rowBg), style.Radius(RadiusMD), style.Padding(Space2, Space3, Space2, Space3), style.Gap(Space3))

									// 拖拽排队顺序：只有行首手柄是拖拽源（Drag 挂手柄），
									// DragOver/Drop 仍挂在整行上，落点画成目标行上沿的 2pt 插入线。
									SortableTarget(row, sortableScope, item.ID, func(draggedID string, over bool) {
										dropTargetSig.Set(over)
										if over {
											setQueueDropBefore(s, draggedID, item.ID)
										}
									}, func(droppedID string) {
										dropTargetSig.Set(false)
										s.moveQueued(droppedID, item.ID)
										setQueueDropBefore(s, droppedID, "")
									})

									row.Children(func() {
										ui.Show(dropTargetSig, func() {
											renderQueueDropLine(item.ID)
										})

										// 行首六点手柄：唯一可拖拽的部分。
										renderQueueGrip(s, item, sortableScope)

										// 意图标签：区分普通排队与「本意插入但被降级成排队」。
										if label := queuedIntentLabel(item); label != "" {
											labelColor := style.Palette.TextMuted
											if item.Intent == "insert" {
												labelColor = style.Palette.Warning
											}
											ui.Row().Key("composer-queue-intent-"+item.ID).
												Style(style.Background(style.Palette.Surface), style.Radius(RadiusSM), style.Padding(Space0, Space2, Space0, Space2)).
												Children(func() {
													ui.Text(label).
														Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(labelColor))
												})
										}

										// 系统条目（priority 汇报/提问/通知）只读：显示标签，不提供编辑与删除。
										if item.System {
											ui.Row().Key("composer-queue-system-"+item.ID).
												Style(style.Background(style.Palette.Surface), style.Radius(RadiusSM), style.Padding(Space0, Space2, Space0, Space2)).
												Children(func() {
													ui.Text(locale.T("miscSystemMessage")).
														Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
												})
										}

										// 附件缩略图：排队数据只有数量、没有附件字节，用 20x20 占位块替代「N 个附件」文字。
										if item.AttachmentCount > 0 {
											renderQueueAttachmentThumb(item)
										}

										// 消息文本摘要
										ui.Text(item.Text).
											Style(style.TextColor(style.Palette.Text), style.FontSize(uiFontBind(TypeFootnote)), style.MaxLines(1), style.Grow(1))

										ui.Spacer()

										// 编辑按钮：系统条目只读，不提供。
										if !item.System {
											editText := locale.T("commonEdit")
											pressButton1 := ui.ButtonBase().Key("composer-queue-edit-"+item.ID).
												Label(editText).
												Tooltip(editText).
												Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(true)).
												OnClick(func() {
													s.beginEditQueued(item.ID)
												})
											pressButton1.Children(func() {
												ui.Text(editText).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Text))
											})
										}

										// 插入按钮：把这条排队消息插进当前轮次（不打断正在执行的回复）。
										// 带附件的排队项后端无法插入当前轮；系统条目不可撤回，插入流程也无从进行。
										// 已被降级为排队的项（Intent=insert）不再提供插入，避免重复点击。
										if !item.System && item.Intent != "insert" && canSteer && isRunning && item.AttachmentCount == 0 {
											pressButton2 := ui.ButtonBase().Key("composer-queue-steer-"+item.ID).
												Label(locale.T("miscSteerQueuedLabel", "text", item.Text)).
												Tooltip(locale.T("miscSteerQueuedTooltip")).
												Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(true)).
												OnClick(func() {
													s.steerQueued(item)
												})
											pressButton2.Children(func() {
												ui.Text(locale.T("miscInsert")).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
											})
										}

										// 立即发送按钮
										sendNowText := locale.T("miscSendNow")
										pressButton3 := ui.ButtonBase().Key("composer-queue-send-"+item.ID).
											Label(sendNowText).
											Tooltip(sendNowText).
											Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(true)).
											OnClick(func() {
												s.sendQueuedNow(item.ID)
											})
										pressButton3.Children(func() {
											ui.Text(sendNowText).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Text))
										})

										// 删除按钮：系统条目只读，不提供。
										if !item.System {
											deleteText := locale.T("commonDelete")
											pressButton4 := ui.ButtonBase().Key("composer-queue-remove-"+item.ID).
												Label(deleteText).
												Tooltip(deleteText).
												Style(style.Height(uiSizeLen(ControlXS)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), composerPressStyle(true)).
												OnClick(func() {
													s.removeQueued(item.ID)
												})
											pressButton4.Children(func() {
												ui.Text(deleteText).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
											})
										}
									})
								}
							})
						})
				})
		})
	})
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
	answers := planDeclineAnswers(text)
	if answers != nil {
		if a.Excluded, _ = s.planSelection(a); len(a.Excluded) > 0 {
			answers["excluded"] = a.Excluded
		}
	}
	s.respondAnswers(a, findApprovalOption(a, "decline"), answers, false)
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
		Style(style.Gap(Space2), style.Wrap(true), style.Align(style.Center), style.Padding(0, 0, Space0, 0)).
		Children(func() {
			for _, m := range mentions {
				renderDraftThreadMentionChip(s, m)
			}
		})
}

func renderDraftThreadMentionChip(s *chatState, mention ThreadMention) {
	title := mention.Title
	if title == "" {
		title = locale.T("miscUntitledChat")
	}
	ui.Row().Key("composer-mention-"+mention.ThreadID).
		Style(style.Gap(Space1), style.Padding(Space0, Space3, Space0, Space1), style.Radius(RadiusLG), style.Background(style.Palette.Text.Alpha(0.08)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Align(style.Center)).
		Children(func() {
			ui.Icon(IconMessageSquarePlus()).
				Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
			ui.Text(draftThreadMentionLabel(title)).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text))
			ui.ButtonBase().Key("composer-mention-remove-"+mention.ThreadID).
				Label(locale.T("miscRemoveMentionLabel", "title", title)).
				Tooltip(locale.T("miscRemoveMention")).
				Style(style.Width(IconMD), style.Height(IconMD), style.Radius(RadiusMD), style.Background(style.Transparent)).
				OnClick(func() {
					s.removeDraftThreadMention(mention.ThreadID)
				}).
				Children(func() {
					ui.Text("✕").
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				})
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

type composerRenderSnap struct {
	selectedID              string
	currentThreadID         string
	currentThread           *Thread
	historyEntries          []string
	disabledReason          string
	isRunning               bool
	planFeedbackMode        bool
	planResponding          bool
	queueItems              []QueuedFollowUp
	continueState           continuePillState
	attachmentCount         int
	hasMessages             bool
	docked                  bool
	providers               []ProviderInfo
	draftMentions           []ThreadMention
	newThreadProvider       string
	stopping                bool
	sending                 bool
	prefsSaving             bool
	hasAttachment           bool
	hasFailedAttachment     bool
	draft                   string
	trimmedDraft            string
	hasContent              bool
	isEditingQueued         bool
	isSteward               bool
	canShowContinue         bool
	continueKind            continuePillKind
	canContinue             bool
	sendKey                 string
	sendState               sendDraftState
	runningPlaceholderState sendDraftState
	isInputDisabled         bool
	isSendingDisabled       bool
	interactionMode         string
}

type composerSendMeta struct {
	label, tip         string
	disabled, isDanger bool
	state              sendDraftState
}

func (s *chatState) composerSnapshot() composerRenderSnap {
	var snap composerRenderSnap
	s.mu.Lock()
	snap.selectedID = s.selectedThreadID
	snap.historyEntries = s.composerHistoryEntriesCachedLocked()
	for _, th := range s.threads {
		if th.ID == s.selectedThreadID {
			t := th
			snap.currentThread = &t
			snap.currentThreadID = t.ID
			if th.IsRunning || th.SwarmBusy {
				snap.isRunning = true
			}
			break
		}
	}
	if snap.currentThreadID == "" {
		snap.currentThreadID = s.selectedThreadID
	}
	_, snap.planFeedbackMode = planFeedbackTarget(s.approvals, snap.currentThreadID)
	if composerApprovalDisabled(snap.currentThread != nil && snap.currentThread.HasPendingRequest, s.approvals, snap.currentThreadID) {
		snap.disabledReason = locale.T("miscApprovalPendingReason")
	}
	snap.planResponding = s.respondingApproval > 0
	if snap.currentThreadID != "" && s.queue != nil {
		snap.queueItems = append([]QueuedFollowUp(nil), s.queue[snap.currentThreadID]...)
	}
	snap.continueState = s.continuePillSnapshotLocked(snap.currentThreadID)
	snap.attachmentCount = len(s.attachments)
	snap.hasMessages = len(s.messages) > 0
	if s.embeddedBee || (snap.currentThread != nil && strings.TrimSpace(snap.currentThread.SessionID) != "") {
		snap.hasMessages = true
	}
	empty := composerThreadEmpty(
		len(s.messages),
		len(s.resolvedPlans[snap.currentThreadID]),
		len(s.answeredQuestions[snap.currentThreadID]),
	)
	snap.docked = s.composerDockDecisionLocked(empty, snap.currentThreadID).Docked
	snap.providers = append([]ProviderInfo(nil), s.providers...)
	snap.draftMentions = append([]ThreadMention(nil), s.draftThreadMentions...)
	snap.newThreadProvider = s.newThreadProvider
	snap.stopping = s.stopping
	snap.sending = s.sending
	snap.prefsSaving = s.composerPrefsSaving[snap.currentThreadID]
	snap.hasAttachment = len(s.attachments) > 0 || len(s.snippets) > 0
	for _, att := range s.attachments {
		if att.Err != "" {
			snap.hasFailedAttachment = true
			break
		}
	}
	snap.draft = s.draft
	s.mu.Unlock()

	snap.trimmedDraft = strings.TrimSpace(snap.draft)
	snap.hasContent = snap.trimmedDraft != "" || snap.hasAttachment
	snap.isEditingQueued = s.editingQueuedID() != ""
	snap.isSteward = snap.currentThreadID != "" && snap.currentThreadID == s.stewardThreadID()
	snap.canShowContinue, snap.continueKind = shouldShowContinuePill(snap.continueState)
	if snap.attachmentCount > 0 {
		snap.canShowContinue = false
	}
	snap.canContinue = snap.canShowContinue
	snap.sendKey = s.composerSendKey()
	snap.sendState = runningSendDraftState(snap.isRunning, snap.hasContent, snap.canContinue, s.queueWhileRunningEnabled(), s.insertIntoRunningTurnEnabled(), snap.isEditingQueued)
	if snap.planFeedbackMode {
		snap.sendState = sendStateSend
	}
	if snap.isSteward && snap.sendState == sendStateStop {
		snap.sendState = sendStateSend
	}
	snap.runningPlaceholderState = runningSendDraftState(snap.isRunning, true, snap.canContinue, s.queueWhileRunningEnabled(), s.insertIntoRunningTurnEnabled(), snap.isEditingQueued)
	snap.isInputDisabled = snap.disabledReason != "" || snap.currentThreadID == "" || snap.prefsSaving || (snap.planFeedbackMode && snap.planResponding)
	snap.isSendingDisabled = snap.isInputDisabled || snap.sending
	snap.interactionMode = "build"
	if snap.currentThread != nil {
		snap.interactionMode = normalizeInteractionMode(snap.currentThread.InteractionMode)
	}
	return snap
}

type composerSnapKey struct {
	sel   string
	cat   uint64
	tl    uint64
	input uint64
	ext   uint64
	aux   uint64
}

type composerSnapCache struct {
	s           *chatState
	catDigest   *ui.Memo[uint64]
	initialized bool
	lastKey     composerSnapKey
	snap        composerRenderSnap
}

func newComposerCatalogDigestMemo(s *chatState) *ui.Memo[uint64] {
	var (
		initialized   bool
		digest        uint64
		lastSel       string
		lastNewProv   string
		lastIsSteward bool
		lastHasTh     bool
		lastTh        Thread
		lastProvs     []ProviderInfo
	)
	return ui.NewMemo(func() uint64 {
		if s == nil {
			return 0
		}
		sel := s.selectionSignal().Get()
		cat := s.catalogSignal().Get()
		isSteward := sel != "" && sel == s.stewardThreadID()
		var curTh Thread
		var hasTh bool
		for i := range cat.threads {
			if cat.threads[i].ID == sel {
				curTh = cat.threads[i]
				hasTh = true
				break
			}
		}
		if !initialized ||
			sel != lastSel ||
			cat.newThreadProvider != lastNewProv ||
			isSteward != lastIsSteward ||
			hasTh != lastHasTh ||
			(hasTh && !reflect.DeepEqual(curTh, lastTh)) ||
			!reflect.DeepEqual(cat.providers, lastProvs) {
			initialized = true
			lastSel = sel
			lastNewProv = cat.newThreadProvider
			lastIsSteward = isSteward
			lastHasTh = hasTh
			lastTh = curTh
			lastProvs = cat.providers
			digest++
		}
		return digest
	})
}

func (c *composerSnapCache) Get() composerRenderSnap {
	if c.s == nil {
		return composerRenderSnap{}
	}
	catKey := uint64(0)
	if c.catDigest != nil {
		catKey = c.catDigest.Get()
	} else {
		catKey = c.s.catalogSignal().Get().rev
	}
	key := composerSnapKey{
		sel:   c.s.selectionSignal().Get(),
		cat:   catKey,
		tl:    c.s.timelineSignal().Get().rev,
		input: c.s.composerInputSignal().Get().rev,
		ext:   c.s.composerExternalSignal().Get(),
		aux:   c.s.composerAuxSignal().Get(),
	}
	if !c.initialized || key != c.lastKey {
		c.initialized = true
		c.lastKey = key
		if composerControlsRenderHook != nil {
			composerControlsRenderHook()
		}
		c.snap = c.s.composerSnapshot()
	}
	return c.snap
}

// renderComposerAttachedTray 在输入卡片正上方渲染复合停靠托盘：
// PR 状态条在上、待办条在下，两者同显时以 1px 柔和内分隔线隔开。
func renderComposerAttachedTray(s *chatState, threadID string, docked func() bool, visibleOut *ui.Signal[bool]) {
	pr := setupComposerPRBar(s, threadID)
	plan := setupComposerPlanBar(s, threadID)
	hasAny := ui.NewMemo(func() bool { return pr.visible.Get() || plan.visible.Get() })
	ui.Watch(hasAny.Get, func(vis, _ bool) { visibleOut.Set(vis) })

	trayExitMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: motionEaseStandard},
		Opacity:   true,
	}, style.Attr{}, style.Of(
		style.Collapse(true),
		style.Opacity(0),
	))

	ui.Show(hasAny, func() {
		ui.Column().Key("composer-attached-tray").
			Style(
				style.Width(style.Fill),
				style.NoShrink(true),
				style.Radius(RadiusLG, RadiusLG, 0, 0),
				style.When(func() bool { return !docked() }, style.Radius(RadiusXL, RadiusXL, 0, 0)),
				style.BorderWidth(Hairline, Hairline, 0, Hairline),
				style.BorderColor(style.Palette.Border),
				style.Background(composerAttachedTrayBg),
				style.Overflow(style.Clip),
				trayExitMotion,
			).
			Children(func() {
				pr.render()
				ui.Show(func() bool { return pr.visible.Get() && plan.visible.Get() }, func() {
					ui.Box().Key("composer-attached-tray-divider").
						Style(style.Width(style.Fill), style.Height(Hairline), style.NoShrink(true), style.Background(style.Palette.Text.Alpha(0.08)))
				})
				plan.render()
			})
	})
}

// renderComposer 渲染底部多行输入框与发送控制。
func renderComposer(s *chatState) {
	renderComposerWithDockPromotion(s, nil)
}

func renderComposerWithDockPromotion(s *chatState, dockPromote *ui.Signal[bool]) {
	c := ui.Current()
	s.bindUIContext(c)
	s.mu.Lock()
	initDraft := s.draft
	initThreadID := s.selectedThreadID
	s.mu.Unlock()
	draftSig := s.composerView.draftSignal(initDraft)

	var textarea *ui.TextAreaElement

	var initFocus, initCaret bool
	initCaretTarget := -1
	pendingCaretTarget := -1
	hasPendingCaret := false

	// 同步外部对 s.draft / sentDraft / pendingDraftFill / focus / caret / thread 的变更到信号与输入框。
	var syncExternal func() (bool, bool, int)
	syncExternal = func() (bool, bool, int) {
		if s == nil {
			return false, false, -1
		}
		var (
			fillDraft       string
			setDraft        bool
			wantFocus       bool
			wantCaret       bool
			caretTarget     int
			switched        bool
			selectedID      string
			currentThreadID string
			docked          bool
		)
		s.mu.Lock()
		if s.sentDraft != nil {
			trimmedDraft := strings.TrimSpace(s.draft)
			if trimmedDraft == *s.sentDraft || s.expandArtifactTagsLocked(trimmedDraft) == *s.sentDraft {
				s.draft = ""
				s.draftThreadMentions = nil
				s.composerView.history.reset()
			}
			s.sentDraft = nil
		}
		prevToast := s.toastMessage
		if fill, ok := s.consumePendingDraftFillLocked(); ok {
			s.draft = fill
		}
		toastChanged := s.toastMessage != prevToast
		if draftSig.Peek() != s.draft {
			fillDraft = s.draft
			setDraft = true
		}
		if s.composerFocusRequest {
			s.composerFocusRequest = false
			wantFocus = true
		}
		if s.completionCaretToEnd {
			s.completionCaretToEnd = false
			wantCaret = true
			caretTarget = s.completionCaretTarget
			s.completionCaretTarget = -1
		}
		selectedID = s.selectedThreadID
		for _, th := range s.threads {
			if th.ID == s.selectedThreadID {
				currentThreadID = th.ID
				break
			}
		}
		if currentThreadID == "" {
			currentThreadID = selectedID
		}
		empty := composerThreadEmpty(
			len(s.messages),
			len(s.resolvedPlans[currentThreadID]),
			len(s.answeredQuestions[currentThreadID]),
		)
		dockDec := s.composerDockDecisionLocked(empty, currentThreadID)
		docked = dockDec.Docked
		if !empty && s.composerDockPromoArmed(currentThreadID) {
			s.disarmComposerDockPromote(currentThreadID)
		}
		if s.composerView.lastThreadID != selectedID {
			s.composerView.lastThreadID = selectedID
			switched = true
			s.draftThreadMentions = nil
		}
		curDraft := s.draft
		s.mu.Unlock()
		if toastChanged {
			s.publishRootActions()
		}

		s.composerView.dockThreadID = currentThreadID
		s.composerView.dockDocked = docked

		if switched {
			s.composerView.history.reset()
			s.composerView.resetPlanBar()
			s.composerView.setPermissionMenuOpen(false)
			s.composerView.mcpMenuOpen = false
			s.composerView.mcpPendingDisabled = nil
			s.composerView.setAttachManageOpen(false)
			s.composerView.attachManageThreadID = ""
			s.composerView.dismissedTokenNotice = ""
		}
		if setDraft {
			draftSig.Set(fillDraft)
		}
		if wantCaret {
			n := utf8.RuneCountInString(curDraft)
			target := n
			if caretTarget >= 0 && caretTarget < target {
				target = caretTarget
			}
			pendingCaretTarget = target
			hasPendingCaret = true
		}
		if textarea != nil {
			if wantFocus {
				textarea.Focus()
			}
			if wantCaret && !setDraft {
				hasPendingCaret = false
				textarea.SetTextSelection(pendingCaretTarget, pendingCaretTarget)
				pendingCaretTarget = -1
			}
		}
		return wantFocus, wantCaret, caretTarget
	}

	catDigest := newComposerCatalogDigestMemo(s)

	type composerSyncKey struct {
		sel   string
		cat   uint64
		tl    uint64
		input uint64
		ext   uint64
		queue uint64
	}
	ui.Watch(func() composerSyncKey {
		if s == nil {
			return composerSyncKey{}
		}
		return composerSyncKey{
			sel:   s.selectionSignal().Get(),
			cat:   catDigest.Get(),
			tl:    s.timelineSignal().Get().rev,
			input: s.composerInputSignal().Get().rev,
			ext:   s.composerExternalSignal().Get(),
			queue: s.composerQueueExpandSignal().Get(),
		}
	}, func(_, _ composerSyncKey) {
		wantFocus, wantCaret, caretTarget := syncExternal()
		if textarea == nil {
			initFocus, initCaret, initCaretTarget = wantFocus, wantCaret, caretTarget
		}
	})

	// 输入框内容由用户键盘编辑时，回写 s.draft、草稿落盘与补全列表。
	ui.Watch(draftSig.Get, func(text, _ string) {
		if s == nil {
			return
		}
		caret := -1
		hasCaret := false
		if textarea != nil {
			_, caret = textarea.TextSelection()
			hasCaret = true
		}
		s.mu.Lock()
		changed := s.draft != text
		if changed {
			s.draft = text
			if hasCaret && !s.completionCaretToEnd {
				s.completionCaret = caret
			}
		}
		editingQueued := s.editingFollowUpThread == s.selectedThreadID && s.editingFollowUpID != ""
		tid := s.selectedThreadID
		s.mu.Unlock()
		if !changed {
			return
		}
		s.syncDraftTags()
		if !editingQueued {
			s.noteComposerDraft(tid, text)
		}
		s.updateCompletion(tid)
		s.publishComposerInput()
		s.publishComposerCompletion()
		s.invalidate()
	})

	snapMemo := &composerSnapCache{s: s, catDigest: catDigest}

	// 窗口级快捷键只交给一个 composer：嵌入的子代理输入框聚焦时归它，否则归主 composer。
	ui.Shortcut(ui.Cmd, ui.KeyPeriod, func() {
		if s == nil || !composerOwnsShortcuts(s) {
			return
		}
		snap := s.composerSnapshot()
		if snap.isRunning {
			s.interruptCurrent()
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyM, func() {
		if s == nil || s.embeddedBee || !composerOwnsShortcuts(s) {
			return
		}
		s.toggleInteractionMode()
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyP, func() {
		if s == nil || s.embeddedBee || !composerOwnsShortcuts(s) {
			return
		}
		s.toggleInteractionMode()
	})

	const composerDockDuration = 250 * time.Millisecond
	// 卡片最小高度的收缩时长与 composerDockTravelAnimation 的位移时长（420ms）对齐：
	// 两者同时起止，卡片在滑动过程中从 120 平滑收到 0。
	const composerCardMinHDuration = 420 * time.Millisecond
	const composerCardHeroMinHeight float32 = 120

	padBottomAnim := motionAnimateTo(func() float32 {
		if s.embeddedBee {
			return composerEmbeddedPadBottom
		}
		if !snapMemo.Get().docked {
			return 0
		}
		return composerDockPadBottom
	}, composerDockDuration, ui.EaseOut)
	if dockPromote != nil {
		ui.Watch(dockPromote.Get, func(p, _ bool) {
			if p {
				padBottomAnim.Jump(composerDockPadBottom)
			}
		})
	}

	// Hero 和停靠模式均以标准宽度居中。PassThrough 让两侧留白与子行间隙把点击和滚轮透传给下方时间线。
	containerStyle := style.Of(style.Width(style.Fill), style.Justify(style.Center))
	if s.embeddedBee {
		containerStyle = style.Of(containerStyle, style.Padding(0, Space3, composerEmbeddedPadBottom, Space3))
	} else {
		containerStyle = style.Of(
			containerStyle,
			style.Padding(func() style.Edges {
				return style.Edges{Right: Space6, Bottom: padBottomAnim.Get(), Left: Space6}
			}),
			style.When(func() bool { return !snapMemo.Get().docked }, motionFeedback()),
		)
	}
	container := ui.Row().Key("composer-container").
		Style(containerStyle).
		PassThrough(true)
	containerSize := container.Size()

	if !s.embeddedBee {
		ui.Effect(func() {
			snapMemo.Get()
			if h := containerSize.Get().Height; h > 0 {
				s.mu.Lock()
				s.composerAreaH = h
				s.mu.Unlock()
			}
		})
	}

	minHAnim := ui.NewAnimated(composerCardHeroMinHeight, ui.Animation{Duration: composerCardMinHDuration, Ease: ui.EaseOut})
	ui.Watch(func() bool { return snapMemo.Get().docked }, func(docked, _ bool) {
		// 复用外层切换信号，避免同步输入状态后再次判定时丢掉首条消息标记。
		switch {
		case !docked:
			minHAnim.Jump(composerCardHeroMinHeight)
		case dockPromote != nil && dockPromote.Peek() && !reduceMotionPeek():
			minHAnim.Set(0)
		default:
			minHAnim.Jump(0)
		}
	})

	container.Children(func() {
		outerColStyle := style.Of(style.Gap(Space3), style.Width(style.Fill), style.MinWidth(0), style.MaxWidth(composerDockMaxWidth))
		if s.embeddedBee {
			outerColStyle = style.Of(style.Gap(Space3), style.Grow(1), style.Basis(0), style.MinWidth(0))
		}
		outerCol := ui.Column().Key("composer-outer-col").
			Style(outerColStyle).
			PassThrough(true)

		outerCol.Children(func() {
			prMergedMemo := ui.NewMemo(func() bool {
				if s.embeddedBee {
					return false
				}
				snap := snapMemo.Get()
				if snap.currentThreadID != "" {
					_ = composerPRThreadSignal(s, snap.currentThreadID).Get()
					_ = sidebarSettingsSignal(s).Get()
				}
				merged, _, _ := composerPRMergedSnapshot(s, snap.currentThreadID, snap.currentThread)
				return merged
			})

			// PR 审查会话合并并归档后进入只读已合并态：隐藏输入卡片，改为「已合并」状态条与「新建会话」按钮。
			ui.Show(prMergedMemo, func() {
				ui.DynamicOn(func() struct {
					tid       string
					number    int
					projectID string
				} {
					snap := snapMemo.Get()
					if snap.currentThreadID != "" {
						_ = composerPRThreadSignal(s, snap.currentThreadID).Get()
						_ = sidebarSettingsSignal(s).Get()
					}
					_, number, projectID := composerPRMergedSnapshot(s, snap.currentThreadID, snap.currentThread)
					return struct {
						tid       string
						number    int
						projectID string
					}{tid: snap.currentThreadID, number: number, projectID: projectID}
				}, func(k struct {
					tid       string
					number    int
					projectID string
				}) {
					renderComposerPRMergedBar(s, k.tid, ui.Untrack(snapMemo.Get).currentThread)
				})
			})

			ui.Show(func() bool { return !prMergedMemo.Get() }, func() {
				queueRecalling := ui.NewMemo(func() bool {
					_ = s.composerQueueExpandSignal().Get()
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.recallAllInflight
				})
				capsulesMemo := ui.NewMemoFunc(func() []composerCapsule {
					if s == nil {
						return nil
					}
					snap := snapMemo.Get()
					pillKind := continuePillNone
					if snap.canShowContinue {
						pillKind = snap.continueKind
					}
					return composerCapsulesForKeyWithContext(c, s, snap.currentThreadID, pillKind, snap.continueState.lastMessageID, snap.isRunning, snap.isEditingQueued, snap.hasContent)
				}, nil)
				type changesRowKey struct {
					show     bool
					threadID string
					docked   bool
				}
				changesRowMemo := ui.NewMemo(func() changesRowKey {
					if s == nil || s.embeddedBee {
						return changesRowKey{}
					}
					snap := snapMemo.Get()
					if len(snap.queueItems) > 0 || queueRecalling.Get() {
						return changesRowKey{}
					}
					_, _, files, ok := threadChangeStatsFor(s, snap.currentThreadID)
					if !ok || files <= 0 {
						return changesRowKey{}
					}
					return changesRowKey{show: true, threadID: snap.currentThreadID, docked: snap.docked}
				})
				// 输入区状态胶囊与 Tab 槽位：用结构指纹去重，避免改动数字或胶囊文字刷新反复重建整块区域。
				tabCapsKey := ui.NewMemo(func() string {
					snap := snapMemo.Get()
					caps := capsulesMemo.Get()
					var b strings.Builder
					fmt.Fprintf(&b, "%s|%v|%v|%d|%v|%v", snap.currentThreadID, snap.isRunning, snap.docked, len(snap.queueItems), queueRecalling.Get(), snap.sending)
					if len(snap.queueItems) > 0 {
						fmt.Fprintf(&b, "|qedit:%s|%s", s.editingQueuedID(), s.queuedThreadProvider(snap.currentThreadID))
						for _, q := range snap.queueItems {
							fmt.Fprintf(&b, "|q:%s:%s:%s:%v:%d", q.ID, q.Intent, q.Text, q.System, q.AttachmentCount)
						}
					}
					if _, _, files, ok := threadChangeStatsFor(s, snap.currentThreadID); ok && files > 0 {
						b.WriteString("|ch:1")
					}
					for _, cap := range caps {
						fmt.Fprintf(&b, "|c:%s:%v", cap.Key, cap.Live)
					}
					return b.String()
				})
				ui.Column().Style(style.Width(style.Fill)).PassThrough(true).Children(func() {
					ui.DynamicOn(tabCapsKey.Get, func(_ string) {
						if composerPanelRenderHook != nil {
							composerPanelRenderHook()
						}
						snap := ui.Untrack(snapMemo.Get)
						if s != nil && !s.embeddedBee {
							s.ensureThreadChangeStats(snap.currentThreadID, snap.isRunning, threadEndedAt(s, snap.currentThreadID))
						}
						recalling := ui.Untrack(queueRecalling.Get)
						if len(snap.queueItems) > 0 || recalling {
							renderComposerQueueTabSlot(s, snap.currentThreadID, snap.queueItems, snap.isRunning, recalling, snap.docked)
						}
					})
					ui.DynamicOn(changesRowMemo.Get, func(rk changesRowKey) {
						if !rk.show {
							return
						}
						renderThreadChangesRowReactive(s, rk.threadID, rk.docked, capsulesMemo.Get)
					})
					ui.Show(func() bool {
						return !changesRowMemo.Get().show && len(capsulesMemo.Get()) > 0
					}, func() {
						renderComposerCapsuleRowStore(s, capsulesMemo.Get)
					})
				})

				// 快捷回复行：只在配置了快捷回复、会话已开始、输入框空闲且草稿为空时出现。
				renderQuickReplies(s)

				// 待办条与 PR 状态条拼接在输入卡片上沿；切会话时按当前 threadID 重建。
				threadKeyMemo := ui.NewMemo(func() string {
					return snapMemo.Get().currentThreadID
				})
				attachedTrayVisibleSig := ui.NewSignal(false)
				cardRadii := func() float32 {
					cardRadius, _ := composerShellRadii(!snapMemo.Get().docked)
					return cardRadius
				}
				dockStack := ui.Column().Key("composer-dock-stack").
					Style(
						style.Width(style.Fill),
						style.NoShrink(true),
						style.Radius(cardRadii),
						style.When(func() bool { return snapMemo.Get().docked }, elevationShadowAttr(ElevPopover)),
					)
				var cardEl ui.Element
				dockStack.Children(func() {
					ui.DynamicOn(threadKeyMemo.Get, func(tid string) {
						renderComposerAttachedTray(s, tid, func() bool { return snapMemo.Get().docked }, attachedTrayVisibleSig)
					})

					// 悬浮卡片主体（外层持久，内部的 composer-textarea 不随 s.invalidate 重建）。
					cardEl = ui.Column().Key("composer-card").
						Label(locale.T("miscComposerCardLabel")).
						Style(
							style.Width(style.Fill),
							style.Radius(cardRadii),
							style.When(func() bool { return attachedTrayVisibleSig.Get() && snapMemo.Get().docked }, style.Radius(0, 0, RadiusLG, RadiusLG)),
							style.When(func() bool { return attachedTrayVisibleSig.Get() && !snapMemo.Get().docked }, style.Radius(0, 0, RadiusXL, RadiusXL)),
							style.MaxHeight(func() float32 { return composerCardMaxHeight(c.Size().Get().Height) }),
							style.Background(ThemeComposerBackground),
							style.Padding(0, 0, Space2, 0),
							style.BorderWidth(Hairline),
							style.BorderColor(style.Palette.Border),
							style.MinHeight(func() float32 {
								if minH := minHAnim.Get(); minH > 0 {
									return float32(minH)
								}
								return 0
							}),
						)

					cardEl.Children(func() {
						// 附件条内嵌在输入卡片顶部（文本框之上）；没有附件和提示时不占高度。
						renderAttachments(s)

						// 待审批等禁用原因：草稿为空时在占位符说明，有草稿时在输入区上方单行提示。
						ui.Show(func() bool {
							snap := snapMemo.Get()
							return snap.disabledReason != "" && snap.trimmedDraft != ""
						}, func() {
							ui.Row().Key("composer-disabled-hint").Style(style.Padding(Space0, Space1, 0, Space1)).Children(func() {
								ui.Text(func() string {
									return snapMemo.Get().disabledReason
								}).Style(style.TextColor(style.Palette.TextMuted), style.FontSize(uiFontBind(TypeFootnote)))
							})
						})

						// 顶行：文本输入列（textarea 持久构建在 Dynamic 之外）。
						ui.Row().Key("composer-top-row").Style(style.Padding(0, Space4), style.Gap(Space2), style.Align(style.Start), style.Grow(1)).Children(func() {
							ui.Column().Key("composer-text-col").Style(style.Grow(1), style.Basis(0), style.MinWidth(0)).Children(func() {
								// 会话引用胶囊行位于输入框上方：引用的会话不再写进正文，而是排成独立胶囊。
								mentionsMemo := ui.NewMemoFunc(func() []ThreadMention {
									return snapMemo.Get().draftMentions
								}, slices.Equal)
								ui.Show(func() bool { return len(mentionsMemo.Get()) > 0 }, func() {
									ui.Column().Style(style.Width(style.Fill)).Children(func() {
										ui.Row().Key("composer-mention-row").
											Style(style.Gap(Space2), style.Wrap(true), style.Align(style.Center), style.Padding(0, 0, Space0, 0)).
											Children(func() {
												ui.For(mentionsMemo, func(m ThreadMention) string { return m.ThreadID }, func(m ThreadMention) {
													renderDraftThreadMentionChip(s, m)
												})
											})
									})
								})

								// 从一行起随折行增高，高度上限由下方的 MaxHeight 控制。
								textarea = ui.TextAreaBase(draftSig).Lines(1, math.MaxInt).TextRanges(func() []ui.TextRange {
									_ = draftSig.Get()
									if s == nil {
										return nil
									}
									_ = s.composerInputSignal().Get()
									s.mu.Lock()
									defer s.mu.Unlock()
									s.syncDraftTags()
									return s.mentionRanges(style.Palette.Accent)
								})
								textarea.OnPaste(func(text string) bool {
									return s.handlePaste(text)
								})

								ui.Effect(func() {
									_ = draftSig.Get()
									_ = s.composerInputSignal().Get()
									_ = s.composerExternalSignal().Get()
									if hasPendingCaret {
										target := pendingCaretTarget
										hasPendingCaret = false
										pendingCaretTarget = -1
										textarea.SetTextSelection(target, target)
									}
								})

								ui.Effect(func() {
									snap := snapMemo.Get()
									waitingBackground := !snap.isRunning && !snap.isEditingQueued && snap.disabledReason == "" &&
										!backgroundTasksFor(s, snap.currentThreadID).empty()
									placeholder := composerWaitingPlaceholder(composerPlaceholder(snap.interactionMode, snap.isRunning, snap.runningPlaceholderState, snap.disabledReason, snap.sendKey), waitingBackground)
									if snap.planFeedbackMode {
										placeholder = locale.T("miscPlanFeedbackPlaceholder")
									}
									textarea.Placeholder(placeholder)
								})

								textarea.OnTextKey(func(k ui.TextKey) bool {
									snap := s.composerSnapshot()
									currentThreadID := snap.currentThreadID
									isRunning := snap.isRunning
									isSendingDisabled := snap.isSendingDisabled
									planFeedbackMode := snap.planFeedbackMode
									canContinue := snap.canContinue
									sendKey := snap.sendKey
									historyEntries := snap.historyEntries
									start, end := textarea.TextSelection()

									// 同步输入文本与草稿标签。
									s.mu.Lock()
									s.draft = k.Text()
									s.completionCaret = end
									s.mu.Unlock()
									s.syncDraftTags()
									if s.editingQueuedID() == "" {
										s.noteComposerDraft(currentThreadID, k.Text())
									}
									// 光标在起始处按 Backspace：正文没东西可删时删最后一颗引用胶囊。
									if !s.isComposing && k.Key == ui.KeyBackspace && k.Mods == 0 && start == 0 && end == 0 {
										if s.removeLastDraftThreadMention() {
											return true
										}
									}
									if !s.isComposing && k.Mods == 0 && start == end && (k.Key == ui.KeyBackspace || k.Key == ui.KeyDelete) {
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
											s.publishComposerInput()
											s.publishComposerCompletion()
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

									// 补全按键处理：Up/Down/Tab/Enter/Esc
									prevDraft := k.Text()
									if newText, handled := s.handleCompletionKey(k.Key, k.Mods); handled {
										textChanged := false
										if newText != "" {
											k.SetText(newText)
											textChanged = true
										} else if s.draft != prevDraft {
											k.SetText(s.draft)
											textChanged = true
										}
										if textChanged || s.completionCaretToEnd {
											s.publishComposerInput()
										}
										s.publishComposerCompletion()
										s.invalidate()
										return true
									}

									// 方向键历史导航：首行 ↑ 翻更旧、末行 ↓ 翻更新。
									if !s.isComposing && k.Mods == 0 && start == end && s.editingQueuedID() == "" {
										switch {
										case k.Key == ui.KeyUp && caretOnFirstLine(k.Text(), start):
											if text, ok := s.composerView.history.prev(historyEntries, k.Text()); ok {
												k.SetText(text)
												s.completionCaretToEnd = true
												s.publishComposerInput()
												s.publishComposerExternal()
												s.publishComposerCompletion()
												s.invalidate()
												return true
											}
										case k.Key == ui.KeyDown && s.composerView.history.index != 0 && caretOnLastLine(k.Text(), start):
											if text, ok := s.composerView.history.next(historyEntries); ok {
												k.SetText(text)
												s.completionCaretToEnd = true
												s.publishComposerInput()
												s.publishComposerExternal()
												s.publishComposerCompletion()
												s.invalidate()
												return true
											}
										}
									}

									// Esc 处理：正在编辑排队项时取消编辑；历史导航中恢复草稿；运行中按 Esc 停止当前回合
									if k.Key == ui.KeyEscape && k.Mods == 0 {
										if s.isComposing {
											return true
										}
										if s.editingQueuedID() != "" {
											s.cancelQueuedEdit()
											return true
										}
										if text, ok := s.composerView.history.restore(); ok {
											k.SetText(text)
											s.completionCaretToEnd = true
											s.publishComposerInput()
											s.publishComposerExternal()
											s.publishComposerCompletion()
											s.invalidate()
											return true
										}
										if isRunning && !s.composerView.planPillOpen {
											s.interruptCurrent()
											return true
										}
									}

									// ⌘Return / ⌘Enter 快捷键
									if k.Key == ui.KeyEnter && (k.Mods == ui.Cmd || k.Mods == ui.Super || (k.Mods&ui.Cmd != 0) || (k.Mods&ui.Super != 0)) {
										if s.isComposing {
											return true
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

										hasContentNow := text != "" || hasAttachmentNow
										if s.editingQueuedID() != "" {
											if !isSendingDisabled {
												s.saveQueuedEdit(text)
											}
											return true
										}
										if isRunning {
											if hasContentNow && !hasFailed && !isSendingDisabled {
												s.enqueueMessage(text)
											}
											return true
										}
										if hasContentNow && !hasFailed && !isSendingDisabled {
											if s.sendDraft(currentThreadID, text) {
												k.SetText("")
											}
										}
										return true
									}

									// 普通 Enter 快捷键：按设置匹配发送键（默认 Enter 发送，Shift+Enter 换行）
									if k.Key == ui.KeyEnter && k.Mods == composerSendMods(sendKey) {
										if s.isComposing {
											return true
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

										hasContentNow := text != "" || hasAttachmentNow

										if isRunning {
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

								textareaEl := textarea.Key("composer-textarea").
									Label(locale.T("miscComposerCardLabel")).
									Style(
										style.FontSize(uiFontBind(TypeProse)),
										style.LineHeight(1.3),
										style.MinHeight(composerTextMinHeight),
										style.MaxHeight(func() float32 {
											return max(composerTextMinHeight, composerCardMaxHeight(c.Size().Get().Height)-ControlMD-Space2)
										}),
										style.TextColor(style.Palette.Text),
										style.Background(style.Transparent),
										style.Padding(Space4, 0, Space4, 0),
										style.Grow(1),
									).
									Disabled(func() bool {
										return snapMemo.Get().isInputDisabled
									}).
									OnFocus(func(focused bool) {
										if !focused && s != nil && s.composerView.keepingCompletionFocus {
											s.mu.Lock()
											s.composerFocusRequest = true
											s.mu.Unlock()
											c.Post(func() {
												s.publishComposerExternal()
												s.invalidate()
											})
											return
										}
										snap := s.composerSnapshot()
										effective := focused && !snap.isInputDisabled
										suspended := !effective
										s.mu.Lock()
										if effective {
											s.composerView.keepingCompletionFocus = false
										}
										changed := s.composerFocused != effective || s.completionSuspended != suspended
										s.composerFocused = effective
										s.completionSuspended = suspended
										s.mu.Unlock()
										noteEmbeddedComposerFocus(s, effective)
										if changed {
											s.updateCompletion(snap.currentThreadID)
											s.publishComposerCompletion()
											s.invalidate()
										}
									}).
									ObserveInput(func(ev ui.InputEvent) {
										if s == nil {
											return
										}
										switch ev.Kind {
										case ui.InputCompose:
											composing := ev.Text != ""
											s.mu.Lock()
											changed := s.isComposing != composing
											s.isComposing = composing
											tid := s.selectedThreadID
											s.mu.Unlock()
											if changed {
												s.updateCompletion(tid)
												s.publishComposerCompletion()
												s.invalidate()
											}
										case ui.InputText:
											s.mu.Lock()
											wasComposing := s.isComposing
											s.isComposing = false
											tid := s.selectedThreadID
											s.mu.Unlock()
											if wasComposing {
												s.updateCompletion(tid)
												s.publishComposerCompletion()
												s.invalidate()
											}
										case ui.InputKeyDown, ui.InputPointerDown, ui.InputPointerUp, ui.InputCommand:
											c.Post(func() {
												if s == nil || textarea == nil {
													return
												}
												_, end := textarea.TextSelection()
												s.mu.Lock()
												if s.completionCaretToEnd {
													s.mu.Unlock()
													return
												}
												changed := s.completionCaret != end
												s.completionCaret = end
												tid := s.selectedThreadID
												s.mu.Unlock()
												if changed {
													s.updateCompletion(tid)
												}
											})
										}
									})
								wantAutoFocus := !s.embeddedBee
								if initFocus {
									initFocus = false
									wantAutoFocus = true
								}
								if wantAutoFocus {
									textareaEl.AutoFocus()
								}
								if initCaret {
									initCaret = false
									n := utf8.RuneCountInString(draftSig.Peek())
									target := n
									if initCaretTarget >= 0 && initCaretTarget < target {
										target = initCaretTarget
									}
									textarea.SetTextSelection(target, target)
								}
							})
						})

						// 底行：左侧配额槽位（低优先级）+ 右侧控制按钮组
						bottomRow := ui.Row().Key("composer-bottom-row").
							Style(style.Padding(Space0, Space2), style.Align(style.Center), style.Overflow(style.Clip))
						bottomRowSize := bottomRow.Size()
						bottomRow.Children(func() {
							attachLabel := locale.T("miscAddAttachment")
							attachBtn := ui.ButtonBase().Key("composer-attach-btn").
								Label(attachLabel).
								Tooltip(attachLabel).
								Disabled(func() bool { return snapMemo.Get().isSendingDisabled }).
								Style(
									style.Width(composerActionBtnSize),
									style.Height(composerActionBtnSize),
									style.Radius(func() float32 {
										_, buttonRadius := composerShellRadii(!snapMemo.Get().docked)
										return buttonRadius
									}),
									composerHoverBgBind(s.composerView.downloadsOpenSignal().Get),
									composerPressStyleBind(func() bool { return !snapMemo.Get().isSendingDisabled }),
								).
								OnClick(func() {
									s.composerView.setDownloadsOpen(!s.composerView.downloadsOpenSignal().Peek())
									s.publishComposerDownloads()
									s.invalidate()
								})
							attachBtn.Children(func() {
								ui.Icon(IconPaperclip()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
							})

							bg := ui.Untrack(ThemeSurface)
							ui.Effect(func() { bg = ThemeSurface() })
							appFlyoutPopover(composerKeyPrefix(s, initThreadID)+"downloads-popover", attachBtn, s.composerView.downloadsOpenSignal(), func() {
								s.composerView.setDownloadsOpen(false)
								s.composerView.mcpMenuOpen = false
								s.publishComposerMCPMenu()
								s.invalidate()
							}, appFlyoutProps{Width: 360, Placement: mygo.PlacementTopStart, Background: &bg}, func() {
								s.mu.Lock()
								tid := s.selectedThreadID
								s.mu.Unlock()
								renderAttachMenuPanel(s, tid, func() {
									s.composerView.setDownloadsOpen(false)
									s.publishComposerDownloads()
									s.invalidate()
								})
							})

							// 左侧额度条只随挂载条件变化重建，读数和浮窗内容各自更新。
							type quotaSlot struct {
								threadID, provider string
								editing            bool
								tier               composerChinSize
							}
							ui.Row().Key("composer-quota-slot").
								Style(style.Align(style.Center), style.Overflow(style.Clip)).
								Children(func() {
									ui.DynamicOn(func() quotaSlot {
										snap := snapMemo.Get()
										tier := composerChinTierFor(s, bottomRowSize.Get().Width)
										return quotaSlot{snap.currentThreadID, threadQuotaProvider(snap.currentThread), snap.isEditingQueued, tier}
									}, func(slot quotaSlot) {
										ui.Row().Style(style.Align(style.Center)).Children(func() {
											if slot.editing {
												renderEditQueuedPill(s, slot.tier)
												return
											}
											if slot.provider != "" {
												renderComposerQuotaStripReactive(s, slot.provider, slot.tier, func() *Thread { return snapMemo.Get().currentThread })
											}
										})
									})
								})

							ui.Spacer()

							// 右侧控制按钮组：用 ui.Show 按会话身份挂载各子控件，保持权限/模型/上下文节点持久不重建。
							ui.Row().Key("composer-controls").Style(style.Align(style.Center), style.NoShrink(true), style.Gap(composerControlGap)).Children(func() {
								if composerPanelRenderHook != nil {
									composerPanelRenderHook()
								}
								isStewardMemo := ui.NewMemo(func() bool {
									snap := snapMemo.Get()
									stewardID := s.stewardThreadID()
									return stewardID != "" && ((snap.currentThread != nil && snap.currentThread.ID == stewardID) || (snap.currentThread == nil && snap.selectedID == stewardID))
								})
								hasNormalThreadMemo := ui.NewMemo(func() bool {
									return !isStewardMemo.Get() && snapMemo.Get().currentThread != nil
								})
								ui.Show(isStewardMemo.Get, func() {
									renderStewardComposerModel(s)
								})
								ui.Show(hasNormalThreadMemo.Get, func() {
									if !s.embeddedBee {
										renderModePermissionComboReactive(s, snapMemo)
									}
									renderComposerModelSelectorReactive(s, snapMemo, bottomRowSize)
									renderContextMeterReactive(s, func() *Thread { return snapMemo.Get().currentThread })
								})

								ui.Show(func() bool {
									snap := snapMemo.Get()
									return snap.sendState != sendStateStop && snap.sendState != sendStateContinue && snap.sendState != sendStateSaveEdit && snap.hasFailedAttachment
								}, func() {
									ui.Row().Key("composer-send-block-hint").
										Style(style.Padding(0, Space1), style.Align(style.Center), motionCapsule()).
										Children(func() {
											ui.Text(locale.T("miscAttachmentUploadFailed")).
												Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.SingleLine(true))
										})
								})

								// 5 态主操作按钮：Key 固定，持久挂载在控件组末尾。
								sendMetaMemo := ui.NewMemo(func() composerSendMeta {
									snap := snapMemo.Get()
									switch snap.sendState {
									case sendStateStop:
										lbl := locale.T("miscStop")
										return composerSendMeta{lbl, lbl, snap.stopping, true, snap.sendState}
									case sendStateQueue:
										lbl := locale.T("miscQueue")
										return composerSendMeta{lbl, lbl, snap.hasFailedAttachment || snap.isSendingDisabled, false, snap.sendState}
									case sendStateSteer:
										lbl := locale.T("miscSteer")
										return composerSendMeta{lbl, lbl, snap.hasFailedAttachment || snap.isSendingDisabled, false, snap.sendState}
									case sendStateInject:
										return composerSendMeta{locale.T("miscInsert"), locale.T("miscInjectTooltip"), snap.hasFailedAttachment || snap.isSendingDisabled, false, snap.sendState}
									case sendStateContinue:
										return composerSendMeta{locale.T("miscContinue"), locale.T("miscContinueTooltip"), snap.isSendingDisabled, false, snap.sendState}
									case sendStateSaveEdit:
										lbl := locale.T("miscSaveEdit")
										return composerSendMeta{lbl, lbl, snap.isSendingDisabled, false, snap.sendState}
									default: // sendStateSend
										canSend := (snap.trimmedDraft != "" || snap.hasAttachment) && !snap.hasFailedAttachment && !snap.isSendingDisabled
										if snap.planFeedbackMode {
											canSend = snap.trimmedDraft != "" && !snap.isSendingDisabled
										}
										lbl := locale.T("miscSend")
										return composerSendMeta{lbl, lbl, !canSend, false, snap.sendState}
									}
								})

								iconFadeAnim := ui.NewAnimated(1, ui.Animation{Duration: motionIconFade, Ease: ui.EaseOut})
								ui.Watch(func() sendDraftState {
									return snapMemo.Get().sendState
								}, func(nextState, prevState sendDraftState) {
									if nextState == prevState {
										return
									}
									s.composerView.sendIconPrevState = prevState
									s.composerView.sendIconState = nextState
									if reduceMotionPeek() {
										iconFadeAnim.Jump(1)
										return
									}
									iconFadeAnim.Jump(0)
									iconFadeAnim.Set(1)
								})

								sendBtn := ui.ButtonBase().Key("composer-primary-btn").
									Label(locale.T("miscSend")).
									Disabled(func() bool {
										return sendMetaMemo.Get().disabled
									}).
									Style(
										style.Width(composerActionBtnSize),
										style.Height(composerActionBtnSize),
										style.Radius(func() float32 {
											_, buttonRadius := composerShellRadii(!snapMemo.Get().docked)
											return buttonRadius
										}),
										style.Background(func() style.Color {
											meta := sendMetaMemo.Get()
											if meta.isDanger {
												return ThemeDanger()
											}
											if !meta.disabled {
												return ThemeAccent()
											}
											return style.Transparent
										}),
										style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
										style.When(func() bool { m := sendMetaMemo.Get(); return !m.isDanger && !m.disabled }, style.Hover(style.Background(style.Palette.AccentHover))),
										style.When(func() bool { return sendMetaMemo.Get().isDanger }, style.Hover(style.Background(style.Palette.Danger.Alpha(0.84)))),
										style.When(func() bool { m := sendMetaMemo.Get(); return m.state == sendStateStop && snapMemo.Get().stopping }, style.Opacity(0.6)),
										motionFeedback(),
										composerPressStyleBind(func() bool { return !sendMetaMemo.Get().disabled }),
									).
									OnClick(func() {
										snap := s.composerSnapshot()
										switch snap.sendState {
										case sendStateStop:
											s.stopOrRecall()
										case sendStateQueue:
											text := strings.TrimSpace(s.draft)
											if (text != "" || snap.hasAttachment) && !snap.hasFailedAttachment && !snap.isSendingDisabled {
												s.enqueueMessage(text)
											}
										case sendStateSteer:
											text := strings.TrimSpace(s.draft)
											if (text != "" || snap.hasAttachment) && !snap.hasFailedAttachment && !snap.isSendingDisabled {
												s.steerMessage(text)
											}
										case sendStateInject:
											text := strings.TrimSpace(s.draft)
											if (text != "" || snap.hasAttachment) && !snap.hasFailedAttachment && !snap.isSendingDisabled {
												s.injectMessage(text)
											}
										case sendStateContinue:
											s.continueLastTurn()
										case sendStateSaveEdit:
											text := strings.TrimSpace(s.draft)
											s.saveQueuedEdit(text)
										default:
											text := s.draft
											if s.sendPlanFeedback(snap.currentThreadID, text) {
												return
											}
											text = strings.TrimSpace(text)
											if (text != "" || snap.hasAttachment) && !snap.hasFailedAttachment && !snap.isSendingDisabled {
												s.sendDraft(snap.currentThreadID, text)
											}
										}
									})
								ui.Effect(func() {
									meta := sendMetaMemo.Get()
									sendBtn.Label(meta.label).Tooltip(meta.tip)
								})
								sendBtn.Children(func() {
									iconColor := func() style.Color {
										meta := sendMetaMemo.Get()
										if meta.isDanger || !meta.disabled {
											return ThemeOnAccent()
										}
										return ThemeSecondaryText()
									}
									ui.Row().Key("composer-send-icon-layer").
										Style(style.Width(composerActionBtnSize), style.Height(composerActionBtnSize), style.Align(style.Center), style.Justify(style.Center)).
										Children(func() {
											ui.Show(func() bool {
												return iconFadeAnim.Get() < 1 && !reduceMotion()
											}, func() {
												ui.Icon(func() *ui.SVG {
													prevIcon, _ := composerSendIconFor(s.composerView.sendIconPrevState)
													return prevIcon
												}).Style(
													style.Width(func() float32 {
														_, prevSize := composerSendIconFor(s.composerView.sendIconPrevState)
														return prevSize
													}),
													style.Height(func() float32 {
														_, prevSize := composerSendIconFor(s.composerView.sendIconPrevState)
														return prevSize
													}),
													style.TextColor(iconColor),
													style.Attach(style.AnchorCenter, style.AnchorCenter),
													style.Opacity(func() float32 { return float32(1 - iconFadeAnim.Get()) }),
												)
											})
											ui.Icon(func() *ui.SVG {
												curIcon, _ := composerSendIconFor(sendMetaMemo.Get().state)
												return curIcon
											}).Style(
												style.Width(func() float32 {
													_, curSize := composerSendIconFor(sendMetaMemo.Get().state)
													return curSize
												}),
												style.Height(func() float32 {
													_, curSize := composerSendIconFor(sendMetaMemo.Get().state)
													return curSize
												}),
												style.TextColor(iconColor),
												style.When(func() bool { return iconFadeAnim.Get() < 1 && !reduceMotion() }, style.Attach(style.AnchorCenter, style.AnchorCenter)),
												style.Opacity(func() float32 {
													if iconFadeAnim.Get() < 1 && !reduceMotion() {
														return float32(iconFadeAnim.Get())
													}
													return 1
												}),
											)
										})
								})
							})
						})
					})
				})

				// 补全弹层与参数提示条挂在输入卡片上沿的浮层里，不占用聊天区布局空间；需在卡片之后构建。
				renderCompletionMenu(s, cardEl)
				renderSlashArgHintBar(s, cardEl)
			})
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
		Style(style.Height(uiSizeLen(ControlSM)), style.Radius(RadiusPill), style.Padding(0, Space3), style.Background(style.Palette.Accent.Alpha(0.14)), composerPressStyle(true)).
		OnClick(func() {
			if s != nil {
				s.cancelQueuedEdit()
			}
		})
	pill.Children(func() {
		ui.Text(text).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Accent))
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
	liveState := func() (string, string, string, bool) {
		mode := interactionMode
		dis := disabled
		permMode := ""
		if s != nil {
			_ = s.catalogSignal().Get()
			_ = s.composerInputSignal().Get()
			_ = s.composerAuxSignal().Get()
			s.mu.Lock()
			for _, th := range s.threads {
				if th.ID == threadID {
					if th.InteractionMode != "" {
						mode = normalizeInteractionMode(th.InteractionMode)
					}
					break
				}
			}
			if s.sending || s.composerPrefsSaving[threadID] {
				dis = true
			}
			s.mu.Unlock()
			permMode = s.threadRuntimeMode(threadID)
		}
		if permMode == "autoAcceptEdits" || permMode == "agent" {
			permMode = "auto"
		}
		return threadID, mode, permMode, dis
	}
	renderModePermissionComboWith(s, liveState, func() float32 { return buttonRadius })
}

func renderModePermissionComboReactive(s *chatState, snapMemo *composerSnapCache) {
	liveState := func() (string, string, string, bool) {
		if snapMemo == nil {
			return "", "build", "", false
		}
		snap := snapMemo.Get()
		permMode := ""
		if s != nil && snap.currentThreadID != "" {
			permMode = s.threadRuntimeMode(snap.currentThreadID)
		}
		if permMode == "autoAcceptEdits" || permMode == "agent" {
			permMode = "auto"
		}
		return snap.currentThreadID, snap.interactionMode, permMode, snap.prefsSaving || snap.sending
	}
	liveRadius := func() float32 {
		if snapMemo == nil {
			return RadiusLG
		}
		_, r := composerShellRadii(!snapMemo.Get().docked)
		return r
	}
	renderModePermissionComboWith(s, liveState, liveRadius)
}

func renderModePermissionComboWith(s *chatState,
	liveState func() (threadID, mode, permMode string, disabled bool), liveButtonRadius func() float32) {
	type initialPermissionState struct{ threadID, mode, permission string }
	initial := ui.Untrack(func() initialPermissionState {
		tid, mode, permission, _ := liveState()
		return initialPermissionState{tid, mode, permission}
	})
	var permBtn ui.Element

	openSig := s.composerView.permissionMenuOpenSignal()
	isPlanFn := func() bool {
		_, mode, _, _ := liveState()
		return mode == "plan"
	}

	ui.Row().Key("composer-mode-perm-combo").
		Style(style.Align(style.Center), style.Gap(Space1)).
		Children(func() {
			modeLabel := func() string {
				_, mode, _, _ := liveState()
				if mode == "plan" {
					return locale.T("miscModePlan")
				}
				return locale.T("miscModeBuild")
			}
			modeBtn := ui.ButtonBase().Key("composer-interaction-toggle").
				Group().
				Label(modeLabel).
				Disabled(func() bool { _, _, _, dis := liveState(); return dis }).
				Tooltip(func() string { return modeLabel() + " · " + shortcutDisplay("⇧⌘M") }).
				Style(
					style.Width(composerActionBtnSize),
					style.Height(composerActionBtnSize),
					style.Radius(liveButtonRadius),
					style.Background(style.Transparent),
					style.When(func() bool { return !isPlanFn() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
					motionFeedback(),
					composerPressStyleBind(func() bool { _, _, _, dis := liveState(); return !dis }),
				).
				OnClick(func() {
					s.toggleInteractionMode()
				})
			modeBtn.Children(func() {
				ui.Show(isPlanFn, func() {
					ui.Box().Key("composer-interaction-plan-bg").
						IgnoreInput(true).
						Style(
							style.Position(style.Absolute),
							style.Left(0), style.Top(0), style.Right(0), style.Bottom(0),
							style.Radius(liveButtonRadius),
							style.Background(ThemePlan),
							style.Opacity(0.18),
							style.GroupHover(style.Opacity(0.26)),
						)
				})
				ui.Show(isPlanFn, func() {
					ui.Icon(func() *ui.SVG {
						_, mode, _, _ := liveState()
						return interactionModeIcon(mode)
					}).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemePlan))
				}, func() {
					ui.Icon(func() *ui.SVG {
						_, mode, _, _ := liveState()
						return interactionModeIcon(mode)
					}).Style(
						style.Width(IconSM),
						style.Height(IconSM),
						style.TextColor(ThemeTertiaryText),
						style.GroupHover(style.TextColor(style.Palette.Text)),
					)
				})
			})

			permTip := func() string {
				_, _, pm, _ := liveState()
				return locale.T("miscPermissionsLabel", "mode", runtimeModeTitle(pm))
			}
			permBtn = ui.ButtonBase().Key("composer-permission-btn").
				Group().
				Label(permTip).
				Tooltip(permTip).
				Disabled(func() bool { _, _, _, dis := liveState(); return dis }).
				Style(
					style.Width(composerActionBtnSize),
					style.Height(composerActionBtnSize),
					style.Radius(liveButtonRadius),
					composerHoverBgBind(openSig.Get),
					motionFeedback(),
					composerPressStyleBind(func() bool { _, _, _, dis := liveState(); return !dis }),
				).
				OnClick(func() {
					on := togglePopoverOpen(openSig)
					s.composerView.setPermissionMenuOpen(on)
					s.invalidate()
				})
			permBtn.Children(func() {
				ui.Icon(func() *ui.SVG {
					_, _, pm, _ := liveState()
					return composerPermissionIcon(pm)
				}).Style(
					style.Width(IconSM),
					style.Height(IconSM),
					style.TextColor(ThemeTertiaryText),
					style.GroupHover(style.TextColor(style.Palette.Text)),
					style.When(openSig.Get, style.TextColor(style.Palette.Text)),
				)
			})
		})

	appPopover(permBtn, openSig, func() {
		s.composerView.setPermissionMenuOpen(false)
	}, func() {
		popoverCard(ui.Column().Key("composer-permission-menu")).
			Style(style.Padding(Space1), style.MinWidth(168), style.Gap(Space0)).
			FocusGroup(ui.Vertical).
			Children(func() {
				ui.DynamicOn(func() struct{ tid, pm string } {
					tid, _, pm, _ := liveState()
					if tid == "" {
						tid = initial.threadID
					}
					return struct{ tid, pm string }{tid: tid, pm: pm}
				}, func(st struct{ tid, pm string }) {
					ui.Column().Style(style.Gap(Space0)).Children(func() {
						for _, opt := range runtimeModeOptions {
							o := opt
							targetTID := st.tid
							menuRow(menuRowProps{
								Key:     "composer-permission-option-" + o.mode,
								Icon:    composerPermissionIcon(o.mode),
								Title:   locale.T(o.titleKey),
								Checked: o.mode == st.pm,
								OnClick: func() {
									s.composerView.setPermissionMenuOpen(false)
									s.invalidate()
									s.setHeaderRuntimeMode(targetTID, o.mode)
								},
							})
						}
					})
				})
			})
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
	s.publishCatalog()
	s.publishComposerInput()
	s.publishComposerAux()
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
		s.publishRootToast()
		s.publishCatalog()
		s.publishComposerInput()
		s.publishComposerAux()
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
			s.publishCatalog()
			s.publishComposerAux()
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
	s.publishCatalog()
	s.publishComposerAux()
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
	renderProviderIconColor(provider, size, ThemeSecondaryText)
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
func syncComposerModelSelectorLoads(s *chatState, currentThread *Thread, providers []ProviderInfo, defaultProvider string) {
	if s == nil || currentThread == nil {
		return
	}
	currentProvider := currentThread.Provider
	if currentProvider == "" {
		currentProvider = defaultProvider
	}
	if currentProvider == "" && len(providers) > 0 {
		currentProvider = providers[0].ID
	}
	invalidate := func() {
		s.publishComposerAux()
		s.invalidate()
	}
	leadSelection := resolveModelPickerSelectionForProject(providers, ModelSelection{Provider: currentProvider, Model: currentThread.Model}, currentThread.ProjectID, pinnedModelPins(s), invalidate)
	leadInfo := modelPickerModelInfo(providers, currentProvider, leadSelection.Model)
	s.loadModelPreference(modelPreferencePin(currentProvider, leadInfo.ID))
	if currentThread.BeesProvider != "" || currentThread.BeesModel != "" {
		beesInfo := modelPickerModelInfo(providers, currentThread.BeesProvider, currentThread.BeesModel)
		s.loadModelPreference(modelPreferencePin(currentThread.BeesProvider, beesInfo.ID))
	}
	if !s.embeddedBee {
		s.ensureSwarm()
		s.loadHeaderPersonas(currentProvider, leadSelection.Model, false)
	}
}

func equalComposerModelPickerProps(a, b ModelPickerProps) bool {
	av, bv := reflect.ValueOf(&a).Elem(), reflect.ValueOf(&b).Elem()
	for i := 0; i < av.NumField(); i++ {
		if av.Field(i).Kind() == reflect.Func {
			av.Field(i).SetZero()
			bv.Field(i).SetZero()
		}
	}
	return reflect.DeepEqual(a, b)
}

func renderComposerModelSelectorReactive(s *chatState, snapMemo *composerSnapCache, bottomRowSize ui.Reader[ui.Size]) {
	if s == nil || snapMemo == nil {
		return
	}
	ui.Effect(func() {
		snap := snapMemo.Get()
		if snap.currentThread == nil {
			return
		}
		syncComposerModelSelectorLoads(s, snap.currentThread, snap.providers, snap.newThreadProvider)
	})
	propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
		snap := snapMemo.Get()
		if s != nil {
			_ = s.composerAuxSignal().Get()
		}
		var w float32
		if bottomRowSize != nil {
			w = bottomRowSize.Get().Width
		}
		return buildComposerModelPickerProps(s, snap.currentThread, snap.providers, snap.newThreadProvider, snap.hasMessages, w, nil)
	}, equalComposerModelPickerProps)
	renderModelPickerReactive(propsMemo.Peek(), propsMemo)
}

func buildComposerModelPickerProps(s *chatState, currentThread *Thread, providers []ProviderInfo, defaultProvider string, hasMessages bool, rowWidth float32, onReload func()) ModelPickerProps {
	if currentThread == nil {
		return modelPickerCatalogFor(s).apply(ModelPickerProps{
			Mode:      ModelPickerSwarm,
			KeyPrefix: "composer-",
			State:     composerModelPickerState,
		})
	}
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
	var reloadArg []func()
	if onReload != nil {
		reloadArg = []func(){onReload}
	}
	leadSelection := resolveModelPickerSelectionForProject(providers, ModelSelection{Provider: currentProvider, Model: currentThread.Model}, currentThread.ProjectID, pinnedModelPins(s), reloadArg...)
	leadSelection.Effort = currentThread.Effort
	leadInfo := modelPickerModelInfo(providers, currentProvider, leadSelection.Model)
	leadPin := modelPreferencePin(currentProvider, leadInfo.ID)
	// 快速模式读当前会话的 Thread.FastMode，模型偏好只作为新建会话的默认值。
	leadSelection.Fast = currentThread.FastMode

	// 执行侧：未指定 provider/model 时跟随主导，复用主导的偏好 pin。
	beesFollowsLead := currentThread.BeesProvider == "" && currentThread.BeesModel == ""
	beesSelection := ModelSelection{Provider: currentThread.BeesProvider, Model: currentThread.BeesModel, Effort: currentThread.BeesEffort}
	beesPin := leadPin
	beesInfo := leadInfo
	if !beesFollowsLead {
		beesInfo = modelPickerModelInfo(providers, currentThread.BeesProvider, currentThread.BeesModel)
		beesPin = modelPreferencePin(currentThread.BeesProvider, beesInfo.ID)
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
	return modelPickerCatalogFor(s).apply(ModelPickerProps{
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
			info := leadInfo
			if side == ModelPickerSideBees {
				info = beesInfo
			}
			// 只落盘模型自报的档位；目录里没有的值写进去后端会拒。
			if !modelSupportsEffort(info, effort) {
				return
			}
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
			s.publishComposerAux()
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
			s.publishComposerAux()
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
			s.publishCatalog()
			s.publishComposerAux()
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
			s.publishCatalog()
			s.publishComposerAux()
			s.invalidate()

			if s.client != nil && threadID != "" {
				go func(tid string) {
					if err := s.client.SetThreadBeeTiers(tid, ""); err != nil {
						s.setToast(locale.T("miscErrResetTierConfig", "err", err.Error()))
					}
				}(threadID)
			}
		},
		Invalidate: func() {
			s.publishComposerAux()
			s.invalidate()
		},
	})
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
		s.publishCatalog()
		s.publishComposerAux()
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
		s.publishCatalog()
		s.publishComposerAux()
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
// 目录仍是占位行时顺手再取一次：后台探测可能已经落地，不必等启动补拉的下一个时间点。
func ensureProviderQuotaLoaded(s *chatState) {
	if s == nil {
		return
	}
	s.mu.Lock()
	pending := catalogPending(s.providers)
	s.mu.Unlock()
	if pending {
		go s.reloadProviderCatalog()
	}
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
	liveThread := func() *Thread {
		th := currentThread
		if s == nil {
			return th
		}
		_ = s.selectionSignal().Get()
		_ = s.catalogSignal().Get()
		_ = s.timelineSignal().Get()
		_ = s.composerAuxSignal().Get()
		if currentThread != nil && currentThread.ID != "" {
			s.mu.Lock()
			for i := range s.threads {
				if s.threads[i].ID == currentThread.ID {
					t := s.threads[i]
					th = &t
					break
				}
			}
			s.mu.Unlock()
		}
		return th
	}
	renderContextMeterWith(s, currentThread, liveThread)
}

func renderContextMeterReactive(s *chatState, liveThread func() *Thread) {
	var initThread *Thread
	if liveThread != nil {
		initThread = ui.Untrack(liveThread)
	}
	renderContextMeterWith(s, initThread, liveThread)
}

func renderContextMeterWith(s *chatState, initThread *Thread, liveThread func() *Thread) {
	if initThread == nil && liveThread == nil {
		return
	}
	if liveThread == nil {
		liveThread = func() *Thread { return initThread }
	}
	openSig := s.composerView.usageOpenSignal()

	meter := ui.ButtonBase().Key("composer-context-meter").
		Label(locale.T("miscContextUsageLabel")).
		Tooltip(func() string {
			usedNow, limitNow, okNow := currentThreadContextTokens(s, liveThread())
			if !okNow || limitNow <= 0 {
				return locale.T("miscContextUsageEmpty")
			}
			return contextUsageTooltip(usedNow, limitNow)
		}).
		Style(
			style.Width(composerActionBtnSize),
			style.Height(composerActionBtnSize),
			style.Radius(RadiusMD),
			composerHoverBgBind(openSig.Get),
			composerPressStyle(true),
		).
		OnClick(func() {
			on := togglePopoverOpen(openSig)
			s.composerView.setUsageOpen(on)
			s.invalidate()
		})
	meter.Children(func() {
		ui.Image(func() ui.ImageSource {
			usedNow, limitNow, _ := currentThreadContextTokens(s, liveThread())
			frac := contextUsageFraction(usedNow, limitNow)
			return makeContextMeterSVG(isDark(), frac, frac > 0.85)
		}).
			Fit(ui.Contain).
			Style(style.Width(composerContextMeterImageSize), style.Height(composerContextMeterImageSize))
	})
	appPopover(meter, openSig, func() {
		s.composerView.setUsageOpen(false)
	}, func() {
		renderUsagePanel(s, ui.Untrack(liveThread))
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
