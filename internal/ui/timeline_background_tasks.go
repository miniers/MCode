package mcodeui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	// backgroundTasksShimmerLabel 是后台任务浮层扫光条的无障碍名，供测试与调试定位这条装饰层。
	backgroundTasksShimmerLabel = "后台任务卡片扫光"
	// backgroundTasksMaxRows 是浮层最多列出的条目数：再多会撑高浮层，其余用一行「还有 N 个」概括。
	backgroundTasksMaxRows = 5
	// backgroundTaskLogMaxLines 限制日志区最多显示的行数。
	backgroundTaskLogMaxLines = 8
	// backgroundTaskLogLineHeight 是日志文字的行高倍数。
	backgroundTaskLogLineHeight = 1.4
	// backgroundWaitShimmerLabel 是时间线等待条扫光的无障碍名，供测试与调试定位这条装饰层。
	backgroundWaitShimmerLabel = "等待后台任务扫光"

	bgTaskWaitClockSize float32 = 11
	bgTaskIconBoxSize   float32 = 18
	bgTaskTermIconSize  float32 = 10
	bgTaskChevronSize   float32 = 9
)

// backgroundTasksTooltipSuffix 返回后台任务胶囊 Tooltip 里的口径说明，讲清楚它统计哪些内容。
func backgroundTasksTooltipSuffix() string {
	return locale.T("tlBgTasksTooltipSuffix")
}

// backgroundTasksItem 是后台任务浮层当前要展示的内容：provider 托管、仍在运行的工具任务，
// 回合已结束但仍在跑的命令，以及 Swarm 里仍在运行中的子智能体。它不缓存在任何条目上，
// 每次渲染都按当前消息与 Swarm 状态现算，状态一变立刻反映。
type backgroundTasksItem struct {
	threadID string
	leadID   string
	tasks    []Message
	commands []Message
	bees     []SwarmBee
}

// taskCount 返回 provider 托管的后台任务数。
func (it backgroundTasksItem) taskCount() int { return len(it.tasks) }

// commandCount 返回后台命令数。
func (it backgroundTasksItem) commandCount() int { return len(it.commands) }

// beeCount 返回运行中的子智能体数。
func (it backgroundTasksItem) beeCount() int { return len(it.bees) }

// total 返回三类后台项的总数，浮层标题、胶囊正文与「还有 N 个」都用它。
func (it backgroundTasksItem) total() int {
	return len(it.tasks) + len(it.commands) + len(it.bees)
}

// empty 判断三类是否都为空：都为空时胶囊不显示，浮层也不构建。
func (it backgroundTasksItem) empty() bool { return it.total() == 0 }

// title 返回浮层与胶囊标题，如「后台任务 · 2 个运行中」；没有后台项时返回空串。
func (it backgroundTasksItem) title() string {
	return backgroundTasksTitle(it.taskCount(), it.commandCount(), it.beeCount())
}

// lead 返回三类后台项里开始时间最早的一项及其开始时间：provider 托管任务与后台命令取 CreatedAt，
// 子智能体取 StartedAt。没有时间戳的项排在最后；全都没有时间时取第一项，start 为零值。
// ok 表示是否存在后台项，name 与浮层每行显示的标题一致。
func (it backgroundTasksItem) lead() (name string, start time.Time, ok bool) {
	var (
		leadName  string
		leadStart time.Time
		leadKnown bool
		first     string
		haveAny   bool
	)
	consider := func(candidate string, at time.Time, known bool) {
		if !haveAny {
			first, haveAny = candidate, true
		}
		if !known {
			return
		}
		if !leadKnown || at.Before(leadStart) {
			leadName, leadStart, leadKnown = candidate, at, true
		}
	}
	for _, m := range it.tasks {
		at, known := parseRFC3339Time(m.CreatedAt)
		consider(backgroundTaskDisplayTitle(m), at, known)
	}
	for _, m := range it.commands {
		at, known := parseRFC3339Time(m.CreatedAt)
		consider(backgroundTaskDisplayTitle(m), at, known)
	}
	for _, h := range it.bees {
		consider(backgroundBeeDisplayTitle(h), h.StartedAt, !h.StartedAt.IsZero())
	}
	if leadKnown {
		return leadName, leadStart, true
	}
	return first, time.Time{}, haveAny
}

// backgroundTaskDisplayTitle 返回后台任务或后台命令在浮层与胶囊里显示的短标题，
// 与浮层每一行的标题保持同一套取法；标题为空时退回「后台任务」。
func backgroundTaskDisplayTitle(m Message) string {
	verb, target, _ := toolCallTitle(m)
	verb = toolCallVerb(verb, m)
	short := truncateRunes(toolChipShortTitle(m, verb, target), 40)
	if short == "" {
		return locale.T("tlBgTasks")
	}
	return short
}

// backgroundBeeDisplayTitle 返回运行中子智能体在浮层与胶囊里显示的名字。
func backgroundBeeDisplayTitle(h SwarmBee) string { return swarmCapsuleName(h) }

// backgroundTasksStatusText 拼出后台任务胶囊的实时状态文案，如「运行 ui 包全量测试 · 36s +1」：
// 时长用 formatDuration；hasStart 为假时省略时长，more 为 0 时省略「+N」；
// 名字超过 24 个字符（按 rune 计）时截断并加「…」。
func backgroundTasksStatusText(name string, elapsed time.Duration, hasStart bool, more int) string {
	name = truncateRunes(strings.TrimSpace(name), 24)
	if name == "" {
		name = locale.T("tlBgTasks")
	}
	text := name
	if hasStart {
		text += " · " + formatDuration(elapsed)
	}
	if more > 0 {
		text += fmt.Sprintf(" +%d", more)
	}
	return text
}

// backgroundProviderTasks 返回 provider 托管、仍在运行的工具消息：
// 不看工具类别、不看会话是否在跑、不按回合过滤，只要状态是 background 就计入。
func backgroundProviderTasks(messages []Message) []Message {
	var out []Message
	for _, m := range messages {
		if isToolBackground(m) {
			out = append(out, m)
		}
	}
	return out
}

// backgroundRunningCommands 返回可以算作「后台」的命令行工具消息：
// 命令本身仍在运行，且已经不属于当前正在写的回合（TurnIndex 小于当前最大回合），
// 或会话已经整体不在运行。回合还在跑的命令交给运行中工具组显示，不在两处重复。
// provider 托管的后台任务不算命令（见 toolIsRunningCommand），不会在这里重复。
// threadRunning 为假时 runningTurn 不参与判断；调用方在会话运行时应传入当前最大回合号。
func backgroundRunningCommands(messages []Message, threadRunning bool, runningTurn int) []Message {
	var out []Message
	for _, m := range messages {
		if !toolIsRunningCommand(m) {
			continue
		}
		if threadRunning && m.TurnIndex >= runningTurn {
			continue
		}
		out = append(out, m)
	}
	return out
}

// backgroundRunningBees 过滤出仍在运行中的子智能体。排队（queued）不算「在动」，不计入胶囊数字。
func backgroundRunningBees(bees []SwarmBee) []SwarmBee {
	var out []SwarmBee
	for _, h := range bees {
		if h.Status == "running" {
			out = append(out, h)
		}
	}
	return out
}

// backgroundTasksTitle 拼出后台任务浮层与胶囊标题：provider 托管的后台任务、回合结束后仍在跑的命令
// 与运行中的子智能体合计个数；总数为 0 时返回空串。
func backgroundTasksTitle(tasks, commands, bees int) string {
	total := tasks + commands + bees
	if total <= 0 {
		return ""
	}
	return locale.T("tlBgTasksRunningTitle", "count", total)
}

// backgroundTasksFor 按会话当前消息与 Swarm 状态算出后台任务浮层内容。
// runningTurn 取当前最大回合号：回合运行中时，属于这一回合的命令仍在运行中工具组里，
// 不算后台。provider 托管的后台任务（Bash run_in_background 等）按 ToolStatus=background
// 直接识别，不论会话是否在跑都计入。
func backgroundTasksFor(s *chatState, threadID string) backgroundTasksItem {
	if s == nil {
		return backgroundTasksItem{}
	}
	if threadID == "" {
		s.mu.Lock()
		threadID = s.selectedThreadID
		s.mu.Unlock()
	}
	threadRunning := s.isThreadRunning(threadID)
	runningTurn := 0
	if threadRunning {
		runningTurn = s.maxMessagesTurn()
	}
	s.mu.Lock()
	messages := s.messages
	s.mu.Unlock()

	data := backgroundTasksItem{
		threadID: threadID,
		tasks:    backgroundProviderTasks(messages),
		commands: backgroundRunningCommands(messages, threadRunning, runningTurn),
	}
	if view := swarmStateViewFor(s); view != nil {
		data.leadID = view.leadID
		data.bees = backgroundRunningBees(view.active)
	}
	return data
}

// shouldShowBackgroundWait 判断是否在时间线末尾显示等待后台任务条：
// 会话已不在运行（回合结束）且仍有后台项时才显示；运行中的后台项已由运行中工具组表达。
func shouldShowBackgroundWait(running bool, data backgroundTasksItem) bool {
	return !running && !data.empty()
}

// renderBackgroundWaitBar 渲染时间线末尾的等待后台任务条：一行扫光文字（时钟、任务数、
// 最早任务名与实时计时）。
// 整行可点，点击打开输入区胶囊上已有的后台任务浮层，不新建浮层状态。没有后台项时
// 返回空元素；有开始时间时每秒请求重绘，让计时逐秒走动。
func renderBackgroundWaitBar(s *chatState, key string) ui.Element {
	c := ui.Current()
	data := backgroundTasksFor(s, "")
	if data.empty() {
		return ui.Element{}
	}
	if key == "" {
		key = backgroundWaitKey("")
	}
	name, start, ok := data.lead()
	hasStart := ok && !start.IsZero()
	var tick *ui.Signal[time.Time]
	if hasStart {
		tick = timelineSecond(c)
	}
	// 总数已经写在前面，状态文案不再带「+N」，避免重复计数。
	text := func() string {
		var elapsed time.Duration
		if tick != nil {
			elapsed = tick.Get().Sub(start)
		}
		return locale.T("tlBgTasksWaitBar", "count", data.total(),
			"status", backgroundTasksStatusText(name, elapsed, hasStart, 0))
	}
	return ui.Column().Key(key).Style(style.Width(style.Fill), style.Gap(Space0)).Children(func() {
		btn := ui.ButtonBase().Key(key+"-button").
			Style(
				style.Width(style.Fill),
				style.MinHeight(ControlSM),
				style.Padding(Space0, 0),
				style.Radius(RadiusMD),
				style.Align(style.Center),
				style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.5))),
			).
			Label(locale.T("tlBgTasksWaitLabel")).
			Tooltip(locale.T("tlBgTasksViewTooltip"))
		focusRing(btn)
		btn.OnClick(func() {
			s.mu.Lock()
			wasOpen := s.composerView.backgroundTasksOpen
			if !wasOpen {
				s.composerView.backgroundTasksOpen = true
			}
			sig := s.composerView.backgroundTasksOpenSig
			s.mu.Unlock()
			if wasOpen {
				closeBackgroundTasks(s, c)
			} else if sig != nil {
				sig.Set(true)
			}
			s.publishTimeline()
			s.invalidate()
		})
		btn.Children(func() {
			renderShimmerTitle(key+"/shimmer", locale.T("tlBgWaitShimmer"), true, func() ui.Element {
				return ui.Row().Key(key+"/line").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
					// 时钟图标与后台工具胶囊保持同一套语义：还在等它跑完。
					ui.Icon(IconClock()).Style(style.Width(bgTaskWaitClockSize), style.Height(bgTaskWaitClockSize), style.TextColor(style.Palette.Accent))
					ui.Text(text).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(ThemeSecondaryText), style.SingleLine(true))
				})
			})
		})
	})
}

var backgroundTasksPanelRenderHook func()

// renderBackgroundTasksPanel 渲染输入区后台任务浮层的表头、分隔线和条目列表：
// 表头是状态点、「后台任务」标题与实时总数胶囊；条目列表始终展开，逐条列出后台任务、
// 回合结束后仍在跑的命令与运行中的子智能体，超过 backgroundTasksMaxRows 条时只列前几条，
// 其余用一行「还有 N 个」概括。
// 卡片外观由 popoverCard 提供（appPopover 不画底色），面板只约束宽度。没有后台项时返回空元素。
func renderBackgroundTasksPanel(s *chatState, key string, data backgroundTasksItem, onNavigate func()) ui.Element {
	title := data.title()
	if title == "" {
		return ui.Element{}
	}
	if backgroundTasksPanelRenderHook != nil {
		backgroundTasksPanelRenderHook()
	}
	if key == "" {
		key = "background-tasks-panel"
	}
	return popoverCard(ui.Column().Key(key).
		Style(style.Width(360), style.Overflow(style.Clip)).Label(title),
	).
		Children(func() {
			ui.Row().Key(key+"-header").
				Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space3), style.Align(style.Center), style.Justify(style.Start)).
				Children(func() {
					// 浮层存在就说明至少有一项在跑，状态点与标题扫光常驻；减少动效时只显示静态标题。
					ui.Box().Key(key+"/dot").Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusXS), style.Background(style.Palette.Accent))
					renderShimmerTitle(key+"/shimmer", locale.T("tlBgTasksShimmer"), true, func() ui.Element {
						return ui.Text(locale.T("tlBgTasks")).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text))
					})
					ui.Row().Key(key+"/count").
						Style(style.Padding(Space0, Space2), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.6))).
						Children(func() {
							ui.Text(locale.T("tlBgTasksRunningCount", "count", data.total())).
								Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
				})
			ui.Box().Key(key+"/divider").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border.Alpha(0.6)))
			ui.Column().Key(key+"/body").Style(style.Width(style.Fill), style.Padding(Space1, Space2, Space2, Space2)).Children(func() {
				shown := 0
				for _, m := range data.tasks {
					if shown >= backgroundTasksMaxRows {
						break
					}
					renderBackgroundTaskRow(s, key, data.threadID, m, true)
					shown++
				}
				for _, m := range data.commands {
					if shown >= backgroundTasksMaxRows {
						break
					}
					renderBackgroundTaskRow(s, key, data.threadID, m, false)
					shown++
				}
				for _, h := range data.bees {
					if shown >= backgroundTasksMaxRows {
						break
					}
					renderBackgroundBeeRow(s, key, shown, data.leadID, h, onNavigate)
					shown++
				}
				if rest := data.total() - shown; rest > 0 {
					ui.Row().Key(key + "/more").Style(style.Padding(Space1, Space3)).Children(func() {
						ui.Text(locale.T("tlMoreCount", "count", rest)).
							Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					})
				}
			})
		})
}

// syncCloseBackgroundTasksSignal 在 UI 事件循环中异步把浮层开关信号复位为 false，
// 避免在绑定求值或持有 s.mu 时同步写信号。
func syncCloseBackgroundTasksSignal(s *chatState, c *ui.Context, sig *ui.Signal[bool]) {
	if c == nil || sig == nil || !sig.Peek() {
		return
	}
	c.Post(func() {
		s.mu.Lock()
		open := s.composerView.backgroundTasksOpen
		s.mu.Unlock()
		if !open {
			sig.Set(false)
		}
	})
}

// closeBackgroundTasks 收起浮层并使未完成的日志请求失效。
func closeBackgroundTasks(s *chatState, c *ui.Context) {
	s.mu.Lock()
	s.composerView.backgroundTasksOpen = false
	s.composerView.backgroundTaskExpanded = ""
	s.composerView.backgroundTaskGeneration++
	sig := s.composerView.backgroundTasksOpenSig
	s.mu.Unlock()
	syncCloseBackgroundTasksSignal(s, c, sig)
}

// requestBackgroundTaskLog 在展开期间按秒请求日志，同一时间只允许一个请求。
func requestBackgroundTaskLog(s *chatState, threadID, messageID string) {
	c := ui.Current()
	s.mu.Lock()
	v := &s.composerView
	if !v.backgroundTasksOpen || v.backgroundTaskExpanded != messageID || v.backgroundTaskLogPending || c.Now().Before(v.backgroundTaskLogNext) || s.client == nil {
		s.mu.Unlock()
		return
	}
	v.backgroundTaskLogPending = true
	v.backgroundTaskLogNext = c.Now().Truncate(time.Second).Add(time.Second)
	generation := v.backgroundTaskGeneration
	client := s.client
	s.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), killCommandTimeout)
		defer cancel()
		text, available, err := client.BackgroundTaskLog(ctx, threadID, messageID)
		s.mu.Lock()
		v := &s.composerView
		v.backgroundTaskLogPending = false
		prevLogID := v.backgroundTaskLogID
		prevLog := v.backgroundTaskLog
		if s.selectedThreadID == threadID && v.backgroundTaskGeneration == generation && v.backgroundTaskExpanded == messageID && err == nil {
			v.backgroundTaskLogID = messageID
			v.backgroundTaskLog = ""
			if available {
				v.backgroundTaskLog = text
			}
		}
		changed := v.backgroundTaskLogID != prevLogID || v.backgroundTaskLog != prevLog
		s.mu.Unlock()
		if changed {
			s.publishComposerAux()
			s.publishTimeline()
			s.invalidate()
		}
	}()
}

// stopBackgroundTask 异步停止指定任务，失败时保留条目并提示错误。
func stopBackgroundTask(s *chatState, threadID, messageID string) {
	s.mu.Lock()
	v := &s.composerView
	if v.backgroundTaskStopping[messageID] || s.client == nil {
		s.mu.Unlock()
		return
	}
	if v.backgroundTaskStopping == nil {
		v.backgroundTaskStopping = make(map[string]bool)
	}
	v.backgroundTaskStopping[messageID] = true
	client := s.client
	s.mu.Unlock()
	s.publishTimeline()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), killCommandTimeout)
		defer cancel()
		stopped, err := client.StopBackgroundTask(ctx, threadID, messageID)
		s.mu.Lock()
		v := &s.composerView
		delete(v.backgroundTaskStopping, messageID)
		if s.selectedThreadID == threadID {
			if err != nil {
				s.toastMessage = locale.T("tlBgTasksStopFailed", "err", err.Error())
			} else if !stopped {
				s.toastMessage = locale.T("tlBgTasksStopNotStopped")
			} else {
				if v.backgroundTaskStopped == nil {
					v.backgroundTaskStopped = make(map[string]time.Time)
				}
				v.backgroundTaskStopped[messageID] = time.Now()
				if v.backgroundTaskExpanded == messageID {
					v.backgroundTaskExpanded = ""
					v.backgroundTaskGeneration++
				}
			}
		}
		s.mu.Unlock()
		s.publishRootToast()
		s.publishComposerAux()
		s.publishTimeline()
		s.invalidate()
	}()
}

// renderBackgroundTaskRow 渲染可展开的任务或命令，只有任务可以停止。
func renderBackgroundTaskRow(s *chatState, key, threadID string, m Message, canStop bool) {
	ui.Show(func() bool {
		_ = s.timelineBackgroundTasksSignal().Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		_, stopped := s.composerView.backgroundTaskStopped[m.ID]
		return !stopped
	}, func() {
		renderActiveBackgroundTaskRow(s, key, threadID, m, canStop)
	})
}

func renderActiveBackgroundTaskRow(s *chatState, key, threadID string, m Message, canStop bool) {
	c := ui.Current()
	rowKey := key + "/task-" + m.ID
	expanded := func() bool {
		_ = s.timelineBackgroundTasksSignal().Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.composerView.backgroundTaskExpanded == m.ID
	}
	base := style.Of(style.Width(style.Fill), style.Overflow(style.Clip))
	row := ui.Column().Key(rowKey).Style(base, style.When(func() bool { return !reduceMotion() }, backgroundTaskExit))
	row.Children(func() {
		ui.Row().Key(rowKey+"/header").Style(style.Width(style.Fill), style.Height(ControlMD), style.Align(style.Center)).Children(func() {
			btn := ui.ButtonBase().Key(rowKey+"/button").Style(
				style.Grow(1),
				style.MinWidth(0),
				style.Height(ControlMD),
				style.Padding(0, Space3),
				style.Radius(RadiusMD),
				style.Gap(Space3),
				style.Align(style.Center),
				style.Justify(style.Start),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.5))),
			).Label(backgroundTaskDisplayTitle(m))
			focusRing(btn)
			btn.OnClick(func() {
				s.mu.Lock()
				v := &s.composerView
				if v.backgroundTaskExpanded == m.ID {
					v.backgroundTaskExpanded = ""
				} else {
					v.backgroundTaskExpanded = m.ID
					if v.backgroundTaskScrollOwner != m.ID {
						v.backgroundTaskScrolledLog = ""
					}
					v.backgroundTaskScrollOwner = m.ID
				}
				v.backgroundTaskGeneration++
				v.backgroundTaskLogNext = time.Time{}
				s.mu.Unlock()
				s.publishComposerAux()
				s.publishTimeline()
				s.invalidate()
			})
			arrowAnim := motionAnimateTo(func() float32 {
				if expanded() {
					return 90
				}
				return 0
			}, DurFast, ui.EaseOut)
			btn.Children(func() {
				ui.Row().Key(rowKey+"/icon").Style(style.Width(bgTaskIconBoxSize), style.Height(bgTaskIconBoxSize), style.Radius(RadiusXS), style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.6)), style.Justify(style.Center), style.Align(style.Center)).
					Children(func() {
						ui.Icon(IconTerminal()).Style(style.Width(bgTaskTermIconSize), style.Height(bgTaskTermIconSize), style.TextColor(style.Palette.TextMuted))
					})
				ui.Row().Key(rowKey+"/title").Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Align(style.Center)).Children(func() {
					ui.Text(backgroundTaskDisplayTitle(m)).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true))
				})
				if start, ok := parseRFC3339Time(m.CreatedAt); ok {
					tick := timelineSecond(c)
					ui.Text(func() string { return formatDuration(max(0, tick.Get().Sub(start))) }).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
				ui.Icon(IconChevronRight()).Style(style.Width(bgTaskChevronSize), style.Height(bgTaskChevronSize), style.TextColor(style.Palette.TextMuted), style.Rotate(func() float32 { return float32(arrowAnim.Get()) }))
			})
			if canStop {
				IconButton(IconButtonProps{
					Key:     rowKey + "/stop",
					Icon:    IconStopFilled(),
					Label:   locale.T("tlStop"),
					Tooltip: locale.T("tlStop"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					Disabled: func() bool {
						if s != nil {
							_ = s.timelineBackgroundTasksSignal().Get()
						}
						s.mu.Lock()
						v := s.composerView.backgroundTaskStopping[m.ID]
						s.mu.Unlock()
						return v
					},
					OnClick: func() {
						stopBackgroundTask(s, threadID, m.ID)
					},
				})
			}
		})
		motionUnfoldBody(rowKey+"/details", expanded, func() {
			tick := timelineSecond(c)
			ui.Effect(func() {
				now := tick.Get()
				requestBackgroundTaskLog(s, threadID, m.ID)
				requestCommandActivity(s, threadID, now)
			})
			ui.Column().Key(rowKey+"/content").Style(style.Width(style.Fill), style.Padding(0, Space3, Space2, Space3), style.Gap(Space2)).Children(func() {
				if command, ok := toolFieldString(toolCallFields(m), "command"); ok && command != "" {
					ui.Text(command).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.MaxLines(3)).Selectable()
				}
				renderCommandGauge(rowKey+"/gauge", func() commandActivityState {
					_ = tick.Get()
					if s != nil {
						_ = s.commandActivitySignal().Get()
					}
					return commandActivitySnapshot(s, m.ID)
				}, false)
				renderBackgroundTaskLog(s, m.ID, rowKey)
			})
		})
	})
}

func renderBackgroundTaskLog(s *chatState, id, key string) {
	log := ui.NewMemo(func() string {
		_ = s.timelineBackgroundTasksSignal().Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		v := &s.composerView
		if v.backgroundTaskExpanded != id || v.backgroundTaskLogID != id {
			return ""
		}
		return v.backgroundTaskLog
	})
	ui.Show(func() bool { return log.Get() != "" }, func() {
		scroll := s.composerView.backgroundTaskScrollState()
		ui.ScrollView().Key(key+"/log").Style(style.Width(style.Fill), style.MaxHeight(func() float32 {
			return backgroundTaskLogMaxLines * scaledFont(TypeCaption) * backgroundTaskLogLineHeight
		})).Label(locale.T("tlBgTasksLogLabel", "id", id)).
			TrackScroll(scroll).Children(func() {
			ui.Text(log).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.LineHeight(backgroundTaskLogLineHeight), style.TextColor(style.Palette.TextMuted)).Selectable()
		})
		ui.Watch(log.Get, func(text, _ string) {
			if text != "" && text != s.composerView.backgroundTaskScrolledLog {
				scroll.ScrollTo(0, math.MaxFloat32)
				s.composerView.backgroundTaskScrolledLog = text
			}
		})
	})
}

// renderBackgroundBeeRow 渲染后台任务浮层里的一个运行中子智能体：人设图标、名字、当前活动、右侧时长与右箭头。
// 整行左对齐并固定行高，状态文字在可伸缩容器里紧跟名字，长活动不会挤掉右侧元素。
// 整行可点，复用既有浮窗 openSwarmFloatForBee；点完调用 onNavigate（不为 nil 时）关闭后台任务浮层，
// 避免两层浮层叠在一起。按钮 Label 带名字，保证同页可唯一定位。
func renderBackgroundBeeRow(s *chatState, key string, index int, leadID string, h SwarmBee, onNavigate func()) {
	name := backgroundBeeDisplayTitle(h)
	status := strings.TrimSpace(h.Activity)
	if status == "" {
		status = locale.T("tlRunning")
	}
	status = truncateRunes(status, 40)

	beeKey := fmt.Sprintf("%s/bee-%d", key, index)
	btn := ui.ButtonBase().Key(beeKey).
		Style(
			style.Width(style.Fill),
			style.Height(ControlMD),
			style.Padding(0, Space3),
			style.Radius(RadiusMD),
			style.Gap(Space3),
			style.Align(style.Center),
			style.Justify(style.Start),
			style.Cursor(style.CursorPointer),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08).Alpha(0.5))),
		).
		Label(backgroundTasksBeeLabel(name)).
		Tooltip(name + " · " + status)
	focusRing(btn)
	btn.OnClick(func() {
		openSwarmFloatForBee(leadID, h.ThreadID)
		markSwarmFailedBeeSeen(s, leadID, h)
		s.publishTimeline()
		s.invalidate()
		if onNavigate != nil {
			onNavigate()
		}
	})
	btn.Children(func() {
		renderSwarmPersonaIcon(beeKey+"-avatar", name, 18)
		ui.Text(name).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true))
		ui.Row().Key(beeKey+"/status").Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip), style.Align(style.Center), style.Justify(style.Start)).Children(func() {
			ui.Text(status).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		})
		if !h.StartedAt.IsZero() {
			tick := timelineSecond(ui.Current())
			ui.Text(func() string {
				// StartedAt 来自服务端，窗口时钟只驱动刷新。
				_ = tick.Get()
				return formatSwarmShortDurationAt(h.StartedAt, nil, time.Now())
			}).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		}
		ui.Icon(IconChevronRight()).Style(style.Width(bgTaskChevronSize), style.Height(bgTaskChevronSize), style.TextColor(style.Palette.TextMuted))
	})
}

// backgroundTasksBeeLabel 返回子智能体行的按钮 Label：带上名字，屏幕阅读器与 Tester 都能唯一定位。
// Swarm 在派发时会给重名子线程加序号后缀（如「Birch 2」），同一会话内名字不会重复。
func backgroundTasksBeeLabel(name string) string {
	return locale.T("tlBgTasksOpenBee", "name", name)
}

// renderShimmerTitle 在运行中的标题上绘制扫光，只重绘装饰层；停止或减少动效时直接显示标题。
func renderShimmerTitle(key, bandLabel string, running bool, fn func() ui.Element) ui.Element {
	if !running {
		return fn()
	}
	return renderShimmerTitleReactive(key, bandLabel, func() bool { return true }, fn)
}

// renderShimmerTitleReactive 是 renderShimmerTitle 的响应式版本：running 函数变化时原地切出或收起扫光层，不重建标题元素。
func renderShimmerTitleReactive(key, bandLabel string, running func() bool, fn func() ui.Element) ui.Element {
	row := ui.Row().Key(key).Style(style.Overflow(style.Clip))
	row.Children(func() {
		fn()
		ui.Show(func() bool { return running != nil && running() && !reduceMotion() }, func() {
			ui.Box().Key(key+"/shimmer-band").
				Label(bandLabel).
				Style(style.Position(style.Absolute), style.Top(0), style.Left(0), style.Right(0), style.Height(toolChipHeight)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					tint := ui.Untrack(ThemeAccent).Alpha(0.22)
					k := float32(p.Now().UnixNano()%int64(motionSweep)) / float32(motionSweep)
					x := k*(r.W+2*toolVerbShimmerWidth) - toolVerbShimmerWidth
					p.Clip(r, 0, func() {
						p.FillGradient(ui.Rect{X: r.X + x, Y: r.Y, W: toolVerbShimmerWidth, H: toolChipHeight}, ui.LinearGradient{Angle: 90, Stops: []ui.GradientStop{
							{Color: tint.Alpha(0), At: 0},
							{Color: tint, At: 0.5},
							{Color: tint.Alpha(0), At: 1},
						}}, 0)
					})
					if !p.ReduceMotion() {
						p.AnimationFrameRate(30)
					}
				})
		})
	})
	return row
}
