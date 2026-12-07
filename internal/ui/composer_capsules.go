package mcodeui

import (
	"fmt"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 输入区状态胶囊：后台任务、继续提示与运行中改动统一成同一行小胶囊。
// 胶囊只描述外观与回调，状态仍由 chatState 持有；弹层锚定在胶囊上。
const (
	// composerCapsuleHeight 是胶囊高度。
	composerCapsuleHeight float32 = ControlSM
	// composerCapsuleRadius 是胶囊圆角（完整胶囊形）。
	composerCapsuleRadius float32 = RadiusPill
	// composerCapsuleGap 是胶囊之间、图标与文字之间的间距。
	composerCapsuleGap float32 = 6
	// composerCapsuleIconSize 是胶囊里前导图标与尾随关闭图标的边长。
	composerCapsuleIconSize float32 = 12
	// composerCapsuleDismissSize 是关闭按钮的点击区域边长（图标仍是 12pt）。
	composerCapsuleDismissSize float32 = 18
	// composerCapsuleLiveDotSize 是实时状态胶囊前导脉动圆点的边长。
	composerCapsuleLiveDotSize float32 = 6
)

// composerCapsule 是输入区上方状态胶囊行里的一枚胶囊。
type composerCapsule struct {
	Key      string                 // 稳定的元素键，同一行内必须唯一
	Label    string                 // 无障碍与测试定位用的唯一文字
	Tooltip  string                 // 指针悬停提示，空串表示没有
	Icon     *ui.SVG                // 12pt 前导图标
	Text     string                 // 单行正文，超长截断（或 TextFunc/TextTick 非空时存稳定结构文案）
	TextFunc func() string          // 可选的动态正文函数；非 nil 时由 ui.Text 直接订阅，避免整枚胶囊随秒级计时重建
	TextTick func(time.Time) string // 可选的按秒计时正文函数；挂载后由胶囊内部订阅秒级时钟
	MaxWidth float32                // 正文最大宽度，0 表示不限制
	OnClick  func()                 // 点击胶囊主体，nil 表示不可点

	// Live 标记实时状态胶囊：前导位置换成脉动圆点，描边改用强调色。
	Live bool

	// 可选的尾随关闭按钮：DismissLabel 为空时不渲染。
	DismissLabel string
	OnDismiss    func()

	// 可选的锚定浮层（例如后台任务列表）：PopoverOpen 为 nil 时不渲染。
	PopoverKey     string
	PopoverOpen    *ui.Signal[bool]
	PopoverDismiss func()
	PopoverBody    func()
}

var composerCapsuleMountHook func(key string)

// renderComposerCapsuleRow 渲染输入框上方的胶囊行：Wrap 布局、6pt 间距。
// 没有胶囊时整行不渲染，Column 的间距也因此不会多出一段空白。
func renderComposerCapsuleRow(s *chatState, capsules []composerCapsule) {
	if len(capsules) == 0 {
		return
	}
	renderComposerCapsuleRowStore(s, func() []composerCapsule { return capsules })
}

func renderComposerCapsuleRowStore(s *chatState, capsules func() []composerCapsule) {
	ui.Row().Key("composer-capsule-row").
		Label(locale.T("cmpCapsulesRegionLabel")).
		Style(style.Wrap(true), style.Gap(composerCapsuleGap), style.Align(style.Center)).
		PassThrough(true).
		Children(func() {
			ui.ForStore(capsules, func(c composerCapsule) string { return c.Key }, func(c *ui.Store[composerCapsule]) {
				renderComposerCapsuleStore(s, c)
			})
		})
}

// renderComposerCapsule 渲染单枚胶囊：图标 + 单行正文 + 可选的关闭按钮，
// 以及可选的锚定浮层（浮层只在 open 为真时构建）。
func renderComposerCapsule(s *chatState, capsule composerCapsule) {
	if capsule.Key == "" || (capsule.Text == "" && capsule.TextFunc == nil && capsule.TextTick == nil) {
		return
	}
	ui.ForStore([]composerCapsule{capsule}, func(c composerCapsule) string { return c.Key }, func(c *ui.Store[composerCapsule]) {
		renderComposerCapsuleStore(s, c)
	})
}

func renderComposerCapsuleStore(s *chatState, capsule *ui.Store[composerCapsule]) {
	initial := capsule.Peek()
	if initial.Key == "" || (initial.Text == "" && initial.TextFunc == nil && initial.TextTick == nil) {
		return
	}
	if composerCapsuleMountHook != nil {
		composerCapsuleMountHook(initial.Key)
	}
	feedbackMotion := motionFeedback()
	labelMemo := capsule.Select(func(c *composerCapsule) string { return c.Label })
	tooltipMemo := capsule.Select(func(c *composerCapsule) string { return c.Tooltip })
	liveMemo := capsule.Select(func(c *composerCapsule) bool { return c.Live })
	maxWidthMemo := capsule.Select(func(c *composerCapsule) float32 { return c.MaxWidth })
	openSigMemo := capsule.Select(func(c *composerCapsule) *ui.Signal[bool] { return c.PopoverOpen })

	btn := ui.ButtonBase().Key(initial.Key).
		Label(labelMemo)
	btn.Style(style.Dynamic(func() style.Attr {
		// 弹层展开时保持高亮，避免指针移进浮层后胶囊看起来被选中又落空。
		openSig := openSigMemo.Get()
		open := openSig != nil && openSig.Get()
		surface := ThemeSurface()
		hoverBg := buttonOverlay(surface, ThemeHover())
		bg := surface
		if open {
			bg = hoverBg
		}
		borderColor := ThemeBorder()
		if liveMemo.Get() {
			borderColor = ThemeAccent()
		}
		st := style.Of(
			style.Height(composerCapsuleHeight),
			style.Radius(composerCapsuleRadius),
			style.Padding(0, Space3),
			style.Background(bg),
			style.BorderWidth(Hairline),
			style.BorderColor(borderColor),
			style.Hover(style.Background(hoverBg)),
		)
		if mw := maxWidthMemo.Get(); mw > 0 {
			st = style.Of(st, style.MaxWidth(mw))
		}
		return style.Of(st, composerPressStyle(true), feedbackMotion)
	}))
	btn.Tooltip(tooltipMemo)
	if initial.OnClick != nil {
		btn.OnClick(func() {
			if fn := capsule.Peek().OnClick; fn != nil {
				fn()
			}
		})
	}
	btn.Children(func() {
		ui.Row().Key(initial.Key+"-content").
			Style(style.Gap(composerCapsuleGap), style.Align(style.Center)).
			Children(func() {
				ui.Show(liveMemo.Get, func() {
					renderComposerCapsuleLiveDotByKey(initial.Key)
				}, func() {
					if initial.Icon != nil {
						ui.Icon(initial.Icon).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(composerCapsuleIconSize), style.Height(composerCapsuleIconSize), style.TextColor(ThemeSecondaryText()), style.NoShrink(true))
							}))
					}
				})
				textStyle := style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
				})
				hasTick := capsule.Select(func(c *composerCapsule) bool { return c.TextTick != nil })
				hasTextFunc := capsule.Select(func(c *composerCapsule) bool { return c.TextFunc != nil })
				staticText := capsule.Select(func(c *composerCapsule) string { return c.Text })
				ui.Show(hasTick.Get, func() {
					tick := timelineSecond(ui.Current())
					ui.Text(func() string {
						cur := capsule.Get()
						if cur.TextTick != nil {
							return cur.TextTick(tick.Get())
						}
						return cur.Text
					}).Style(textStyle)
				}, func() {
					ui.Text(func() string {
						if hasTextFunc.Get() {
							return capsule.Get().TextFunc()
						}
						return staticText.Get()
					}).Style(textStyle)
				})
				hasDismiss := capsule.Select(func(c *composerCapsule) bool { return c.OnDismiss != nil })
				ui.Show(hasDismiss.Get, func() {
					dismissLabel := capsule.Select(func(c *composerCapsule) string { return c.DismissLabel })
					renderComposerCapsuleDismissStore(initial.Key, dismissLabel.Get, func() {
						if fn := capsule.Peek().OnDismiss; fn != nil {
							fn()
						}
					})
				})
			})
	})
	if initial.PopoverOpen != nil && initial.PopoverBody != nil && initial.PopoverKey != "" {
		appPopoverAbove(btn, initial.PopoverOpen, func() {
			if fn := capsule.Peek().PopoverDismiss; fn != nil {
				fn()
			}
		}, func() {
			if fn := capsule.Peek().PopoverBody; fn != nil {
				fn()
			}
		})
	}
}

// renderComposerCapsuleLiveDotByKey 以派发占位胶囊的三角波重绘圆点，不重建视图。
func renderComposerCapsuleLiveDotByKey(key string) {
	dot := ui.Box().Key(key+"-live-dot").
		Style(style.Width(composerCapsuleLiveDotSize), style.Height(composerCapsuleLiveDotSize), style.Radius(RadiusPill))
	ui.Effect(func() {
		reduceMotion()
		ThemeAccent()
		dot.Repaint()
	})
	dot.Draw(func(p *ui.Painter, r ui.Rect) {
		color := ui.Untrack(ThemeAccent)
		pulse := 1.0
		if !reduceMotionPeek() && !p.ReduceMotion() {
			pulse = swarmDispatchPulseAlpha(p.Now())
			p.AnimationFrameRate(float32(swarmDispatchPulseSteps) / float32(swarmDispatchPulsePeriod.Seconds()))
		}
		p.Fill(r, color.Alpha(float32(pulse)), r.H/2)
	})
}

// renderComposerCapsuleDismissStore 渲染胶囊尾随的关闭按钮：点击只关闭胶囊本身。
// 框架按命中链最内层的可交互元素派发点击，所以点关闭不会同时触发胶囊主体的点击。
func renderComposerCapsuleDismissStore(key string, dismissLabel func() string, onDismiss func()) {
	var closeBtn ui.Element
	closeBtn = ui.ButtonBase().Key(key + "-dismiss").
		Label(dismissLabel).
		OnClick(onDismiss)
	closeBtn.Style(style.Dynamic(func() style.Attr {
		return style.Of(
			style.Width(composerCapsuleDismissSize),
			style.Height(composerCapsuleDismissSize),
			style.Radius(RadiusPill), composerHoverBgStyle(false, false), composerPressStyle(true),
		)
	}))
	closeBtn.Children(func() {
		ui.Icon(IconX()).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(composerCapsuleIconSize), style.Height(composerCapsuleIconSize), style.TextColor(ThemeSecondaryText()))
			}))
	})
}

// composerCapsules 收集本帧要显示的胶囊，排序固定为状态类（后台任务、继续提示）
// 在左、内容类（运行中改动）在右。待办进度不在胶囊行里，见 renderComposerPlanBar。
func composerCapsules(s *chatState, threadID string, continueKind continuePillKind, lastMessageID string, isRunning, isEditing, hasContent bool) []composerCapsule {
	return composerCapsulesWithTick(ui.Current(), s, threadID, continueKind, lastMessageID, isRunning, isEditing, hasContent, true)
}

func composerCapsulesForKey(s *chatState, threadID string, continueKind continuePillKind, lastMessageID string, isRunning, isEditing, hasContent bool) []composerCapsule {
	return composerCapsulesWithTick(ui.Current(), s, threadID, continueKind, lastMessageID, isRunning, isEditing, hasContent, false)
}

func composerCapsulesForKeyWithContext(c *ui.Context, s *chatState, threadID string, continueKind continuePillKind, lastMessageID string, isRunning, isEditing, hasContent bool) []composerCapsule {
	return composerCapsulesWithTick(c, s, threadID, continueKind, lastMessageID, isRunning, isEditing, hasContent, false)
}

func composerCapsulesWithTick(c *ui.Context, s *chatState, threadID string, continueKind continuePillKind, lastMessageID string, isRunning, isEditing, hasContent, attachTick bool) []composerCapsule {
	var capsules []composerCapsule
	if capsule, ok := composerBackgroundTasksCapsuleWith(c, s, threadID, attachTick); ok {
		capsules = append(capsules, capsule)
	}
	if capsule, ok := composerContinueCapsule(s, threadID, continueKind, lastMessageID, isRunning, isEditing, hasContent); ok {
		capsules = append(capsules, capsule)
	}
	if capsule, ok := composerRunningChangesCapsule(s, threadID); ok {
		capsules = append(capsules, capsule)
	}
	return capsules
}

// composerPlanView 返回待办条要显示的内容：最新一份待办清单没做完（Visible），
// 或刚在可见状态下做完（Complete）时 ok=true。结果按 messagesRev、运行状态与 swarm rev 缓存。
func composerPlanView(s *chatState, threadID string) (planPillView, bool) {
	if s == nil {
		return planPillView{}, false
	}
	// isThreadRunning 与 swarmStateViewFor 内部自己加锁，先取运行状态和蜂群快照，再在锁内读消息快照。
	running := s.isThreadRunning(threadID)
	swarmRev := -1
	var bees []SwarmBee
	if sv := swarmStateViewFor(s); sv != nil && sv.leadID == threadID {
		swarmRev = sv.rev
		bees = sv.active
	}
	s.mu.Lock()
	var view planPillView
	if s.planPillValid && s.planPillRev == s.messagesRev && s.planPillRunning == running && s.planPillSwarmRev == swarmRev {
		view = s.planPillCache
	} else {
		view = overlayMergedBees(buildPlanPillView(s.messages, running), bees)
		s.planPillRev = s.messagesRev
		s.planPillRunning = running
		s.planPillSwarmRev = swarmRev
		s.planPillCache = view
		s.planPillValid = true
	}
	s.mu.Unlock()
	return view, view.Visible || view.Complete
}

// composerBackgroundTasksCapsule 返回后台任务胶囊：存在 provider 托管的后台任务、回合结束后
// 仍在跑的命令或运行中的子智能体时显示，正文是「最早任务名 · 计时 +N」，点击在胶囊上弹出浮层列出各项。
// 胶囊是实时状态胶囊：强调色描边加脉动圆点，计时每秒刷新；后台项清空后胶囊消失并收起浮层。
func composerBackgroundTasksCapsule(c *ui.Context, s *chatState, threadID string) (composerCapsule, bool) {
	return composerBackgroundTasksCapsuleWith(c, s, threadID, c != nil)
}

func composerBackgroundTasksCapsuleWith(c *ui.Context, s *chatState, threadID string, attachTick bool) (composerCapsule, bool) {
	// 浮动面板里的子代理输入框空间太小，不显示后台任务胶囊。
	if s == nil || s.embeddedBee {
		return composerCapsule{}, false
	}
	var resetSig *ui.Signal[bool]
	s.mu.Lock()
	if s.composerView.backgroundTaskThread != threadID {
		s.composerView.backgroundTaskThread = threadID
		s.composerView.backgroundTaskExpanded = ""
		s.composerView.backgroundTaskGeneration++
		s.composerView.backgroundTaskStopped = nil
		s.composerView.backgroundTasksOpen = false
		resetSig = s.composerView.backgroundTasksOpenSig
	}
	s.mu.Unlock()
	syncCloseBackgroundTasksSignal(s, c, resetSig)
	data := backgroundTasksFor(s, threadID)
	if data.empty() {
		// 胶囊消失（跑完或换会话）时同步收起浮层，避免下次出现时突然弹开。
		closeBackgroundTasks(s, c)
		return composerCapsule{}, false
	}
	name, start, ok := data.lead()
	hasStart := ok && !start.IsZero()
	more := data.total() - 1
	// 测试传 nil 时在 Text 里算出实际耗时；UI 渲染时将秒级计时下沉到 TextFunc，保持 Text/指纹稳定。
	var elapsed time.Duration
	if hasStart && c == nil {
		elapsed = time.Now().Sub(start)
	}
	text := backgroundTasksStatusText(name, elapsed, hasStart, more)
	var textFunc func() string
	var textTick func(time.Time) string
	if hasStart {
		if attachTick && c != nil {
			tick := timelineSecond(c)
			textFunc = func() string {
				return backgroundTasksStatusText(name, max(0, tick.Get().Sub(start)), true, more)
			}
		} else if c != nil {
			// Memo/ForStore 计算列表时不创建定时器，把按秒刷新交给挂载后的胶囊项。
			textTick = func(now time.Time) string {
				return backgroundTasksStatusText(name, max(0, now.Sub(start)), true, more)
			}
		}
	}
	openSig := s.composerView.backgroundTasksOpenSignal()
	return composerCapsule{
		Key:      "composer-background-tasks-pill",
		Label:    data.title(),
		Tooltip:  backgroundTasksTooltipSuffix(),
		Live:     true,
		Text:     text,
		TextFunc: textFunc,
		TextTick: textTick,
		OnClick: func() {
			togglePopoverOpen(openSig)
			s.mu.Lock()
			s.composerView.backgroundTasksOpen = openSig.Peek()
			s.mu.Unlock()
		},
		PopoverKey:     "composer-background-tasks-popover",
		PopoverOpen:    openSig,
		PopoverDismiss: func() { closeBackgroundTasks(s, c) },
		PopoverBody: func() {
			renderBackgroundTasksPanel(s, "background-tasks-panel", data, func() {
				closeBackgroundTasks(s, c)
			})
		},
	}, true
}

// composerContinueCapsule 返回「上一轮已中断 / 上一轮失败」的继续胶囊。
// 显示条件与原来一致：未运行、未在编辑排队消息、草稿为空；点主体继续上一轮，
// 点关闭则忽略这一次异常结束。
func composerContinueCapsule(s *chatState, threadID string, kind continuePillKind, lastMessageID string, isRunning, isEditing, hasContent bool) (composerCapsule, bool) {
	if s == nil || kind == continuePillNone || isRunning || isEditing || hasContent || threadID == "" {
		return composerCapsule{}, false
	}
	statusText, tooltipText := continuePillLabels(kind)
	text := locale.T("cmpCapsuleContinueSuffix", "status", statusText)
	return composerCapsule{
		Key:     "composer-continue-pill",
		Label:   text,
		Tooltip: tooltipText,
		Icon:    iconPlayFilled,
		Text:    text,
		OnClick: func() { s.continueLastTurn() },
		// 关闭时同时写入忽略记录：这一轮不再提示，出现新消息后自动恢复。
		DismissLabel: locale.T("cmpCapsuleDismissContinue"),
		OnDismiss:    func() { s.dismissContinuePill(threadID, lastMessageID) },
	}, true
}

// composerRunningChangesCapsule 返回运行中回合的改动胶囊：复用回合文件收集与回合级
// diff 缓存算出「N 个文件 +A −D」。文件数为 0 时不显示，统计未就绪时只说「改动中」；
// 回合结束后由时间线里的改动卡接管。点击打开现有的改动面板。
func composerRunningChangesCapsule(s *chatState, threadID string) (composerCapsule, bool) {
	if s == nil || s.embeddedBee || threadID == "" {
		return composerCapsule{}, false
	}
	running, turnIndex := s.runningTurn(threadID)
	if !running || turnIndex < 0 {
		return composerCapsule{}, false
	}
	summary := turnFileChangeSummaryForTurn(s, threadID, turnIndex)
	if summary.Files == 0 {
		return composerCapsule{}, false
	}
	return composerCapsule{
		Key:     "composer-running-changes-pill",
		Label:   locale.T("cmpCapsuleRunningChanges"),
		Tooltip: locale.T("cmpCapsuleViewTurnChanges"),
		Icon:    IconFileDiff(),
		Text:    summary.text(),
		OnClick: func() { s.toggleDiffPanel() },
	}, true
}

// text 返回改动胶囊的正文：统计就绪时为「N 个文件 +A −D」（为 0 的那一侧省略），
// 否则只说「改动中」，不给出不可信的数字。
func (summary turnFileChangeSummary) text() string {
	if !summary.StatsReady {
		return locale.T("cmpCapsuleEditing")
	}
	text := locale.T("cmpFilesCount", "count", summary.Files)
	if summary.Adds > 0 {
		text += fmt.Sprintf(" +%d", summary.Adds)
	}
	if summary.Dels > 0 {
		text += fmt.Sprintf(" −%d", summary.Dels)
	}
	return text
}
