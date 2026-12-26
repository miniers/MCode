// 轮次工作摘要和工具思考内容。
package mcodeui

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"math"
	"mcode/internal/locale"
	"mcode/internal/toolview"
	"slices"
	"strings"
	"sync"
	"time"
)

// turnWorkHeaderText 拼出回合折叠组头的摘要：结束态只说这一回合用了多久，例如「用时 3.2s」；
// 拿不到耗时（时间戳缺失或不足 1 秒）时写「过程」。计数与完成明细改放 Tooltip 与展开体尾部。
func turnWorkHeaderText(counts toolGroupCounts, elapsed string) string {
	if elapsed == "" {
		return locale.T("tlTurnWorkProcess")
	}
	return locale.T("tlTurnDuration", "duration", elapsed)
}

// turnHeaderRunningLabel 把运行中回合已处理的时长写成组头文案：与会话统计同一套整秒时分秒
// （59s / 1m / 1h2m3s），主会话、子代理浮层与独立窗口共用，各自仍用自己线程的起点。
func turnHeaderRunningLabel(elapsed time.Duration) string {
	return locale.T("tlTurnProcessedDuration", "duration", formatLiveStatsDuration(elapsed))
}

// runningTurnHeaderLabel 返回运行态头此刻的文字：拿不到起始时刻时只写「已处理」，不编造数字。
func runningTurnHeaderLabel(item timelineItem, now time.Time) string {
	if item.workStartedAt.IsZero() {
		return locale.T("tlTurnProcessed")
	}
	return turnHeaderRunningLabel(now.Sub(item.workStartedAt))
}

// turnWorkHeaderLabel 返回回合折叠项组头的完整文字：
// 静默回合只说巡视了几次、不需要处理；其余回合只留用时，唤醒原因与计数移到 Tooltip。
func turnWorkHeaderLabel(item timelineItem, counts toolGroupCounts) string {
	if item.workTaskSpan.ok {
		return locale.T("tlTurnTaskDuration", "duration", formatLiveStatsDuration(item.workTaskSpan.end.Sub(item.workTaskSpan.start)))
	}
	return turnWorkHeaderText(counts, item.workElapsed)
}

// turnWorkHeaderAccessLabel 拼出回合折叠组头的无障碍名称：说明这是一段工具调用过程、用时多少，
// 以及点按后会展开还是收起。视觉文本仍由 headerText 提供，读屏用户靠它知道这行可点。
func turnWorkHeaderAccessLabel(item timelineItem, open bool) string {
	action := locale.T("tlActionTapExpand")
	if open {
		action = locale.T("tlActionTapCollapse")
	}
	if item.workTaskSpan.ok {
		return locale.T("tlTurnWorkA11yTask", "duration", formatLiveStatsDuration(item.workTaskSpan.end.Sub(item.workTaskSpan.start)), "action", action)
	}
	if item.workElapsed != "" {
		return locale.T("tlTurnWorkA11yElapsed", "duration", item.workElapsed, "action", action)
	}
	return locale.T("tlTurnWorkA11yPlain", "action", action)
}

// turnWorkHeaderTooltip 拼出回合折叠头的 Tooltip：运行中给实时计时，结束后给过程计数、
// 唤醒原因与 token/费用/工具明细，保证组头不再显示的计数与完成信息仍然可查。
func turnWorkHeaderTooltip(s *chatState, item timelineItem, counts toolGroupCounts, usage TokenUsage, hasUsage bool, now time.Time) string {
	if item.workRunning {
		if item.workStartedAt.IsZero() {
			return locale.T("tlTurnTooltipWorking")
		}
		return locale.T("tlTurnTooltipProgress", "label", turnHeaderRunningLabel(now.Sub(item.workStartedAt)))
	}
	parts := make([]string, 0, 2)
	if summary := toolGroupSummaryText(counts); summary != "" {
		parts = append(parts, summary)
	}
	stats := turnToolStatsFor(s, item.turnIndex)
	endMsg := turnEndMessageFor(s, item.turnIndex)
	start, end := turnFinishedSpanFor(s, endMsg)
	round := turnFinishedDuration(s, endMsg, usage)
	costUSD, hasCost := turnFinishedCost(s, endMsg, usage)
	if item.workTaskSpan.ok {
		start, end = item.workTaskSpan.start, item.workTaskSpan.end
	}
	info := turnFinishedInfo{
		usage:   usage,
		stats:   stats,
		costUSD: costUSD,
		hasCost: hasCost,
		start:   start,
		end:     end,
	}
	if item.workTaskSpan.ok {
		// 没有 usage 时也要保留任务起止与本轮用时，不能整段丢掉时间详情。
		parts = append(parts, taskFinishedTooltip(info, round))
		return strings.Join(parts, "\n")
	}
	if hasUsage {
		if detail := formatTurnFinishedTooltip(info); detail != "" {
			parts = append(parts, detail)
		}
	}
	return strings.Join(parts, "\n")
}

// runningTurnHasRunningTool 判断运行中的回合里是否还有工具胶囊在扫光：
// 有的话组头不再扫光，只数秒，避免同一屏出现两处同步高光。
// 中途正文之后的工具留在头外，所以按整轮消息判断，而不只看头里收起的那一段。
func runningTurnHasRunningTool(s *chatState, item timelineItem) bool {
	if s != nil {
		s.mu.Lock()
		running := false
		for _, m := range s.messages {
			if m.TurnIndex == item.turnIndex && isToolRunning(m) {
				running = true
				break
			}
		}
		s.mu.Unlock()
		return running
	}
	for _, m := range item.tools {
		if isToolRunning(m) {
			return true
		}
	}
	return false
}

// renderTurnWorkHeaderText 渲染折叠组头的摘要文字：结束态只显示用时，组头的计数与完成明细
// 已经移到 Tooltip 与展开体尾部，这里不再需要滚动数字。
func renderTurnWorkHeaderText(item timelineItem, counts toolGroupCounts, color style.Color) {
	ui.Text(turnWorkHeaderLabel(item, counts)).Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(color), style.SingleLine(true))
}

// turnWorkSummaryTools 返回用于组头计数的消息：关闭「显示思考过程」时不再统计思考次数，
// 与工具组组头的统计口径保持一致。
func turnWorkSummaryTools(s *chatState, tools []Message) []Message {
	if isShowReasoningEnabled(s) {
		return tools
	}
	filtered := make([]Message, 0, len(tools))
	for _, m := range tools {
		if !isReasoningMessage(m) {
			filtered = append(filtered, m)
		}
	}
	return filtered
}

// renderTurnWorkItem 渲染回合的工作过程折叠项：运行中是一行不可点的「已处理 Ns」计时头，
// 结束后变为可展开的「用时 Ns」；展开后按原顺序显示被收起的思考、工具组与中途正文，
// 末尾再补一行原本放在完成行里的回合详情。折叠只影响显示：组内条目保留原有 Key 与开合状态，
// 展开后仍能逐条点开工具详情。
func renderTurnWorkItem(s *chatState, item timelineItem, usage TokenUsage, hasUsage bool) ui.Element {
	row := ui.NewSignalFunc(timelineRowData{
		item:      item,
		hasUsage:  hasUsage,
		turnUsage: usage,
	}, timelineRowDataEqual)
	return renderTurnWorkItemReactive(s, row)
}

func turnWorkWorkItemIDs(items []timelineItem) []string {
	ids := make([]string, len(items))
	for i, it := range items {
		ids[i] = it.id
	}
	return ids
}

func findTimelineItemByID(items []timelineItem, id string) (timelineItem, int, bool) {
	for i, it := range items {
		if it.id == id {
			return it, i, true
		}
	}
	return timelineItem{}, -1, false
}

func findTurnWorkRunningCommand(items []timelineItem, id string) (Message, bool) {
	for _, m := range turnWorkRunningCommands(items) {
		if m.ID == id {
			return m, true
		}
	}
	return Message{}, false
}

func turnWorkRunningCommandIDs(items []timelineItem) []string {
	cmds := turnWorkRunningCommands(items)
	ids := make([]string, len(cmds))
	for i, m := range cmds {
		ids[i] = m.ID
	}
	return ids
}

func renderTurnWorkItemReactive(s *chatState, rowReader ui.Reader[timelineRowData]) ui.Element {
	c := ui.Current()
	initData := rowReader.Peek()
	initItem := initData.item
	itemID := initItem.id
	running := initItem.workRunning
	itemFn := func() timelineItem {
		return rowReader.Get().item
	}
	openFn := func() bool {
		if running {
			// 运行中的回合没有可折叠的完整过程：头只负责计时，展开体始终跟着最新内容走。
			return true
		}
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		explicitOpen, hasExplicit := false, false
		if s != nil {
			s.mu.Lock()
			if v, ok := s.expandedTool[itemID]; ok {
				explicitOpen, hasExplicit = v, true
			}
			s.mu.Unlock()
		}
		// 用户显式设置过就按设置；否则关闭「自动折叠思考内容」时默认展开。
		// isAutoCollapseReasoningEnabled 会锁设置状态的锁，必须在释放 s.mu 之后调用。
		if hasExplicit {
			return explicitOpen
		}
		return !isAutoCollapseReasoningEnabled(s)
	}

	var tick *ui.Signal[int]
	if running && !initItem.workStartedAt.IsZero() {
		tick = ui.NewSignal(0)
		var cancelTick func()
		ui.OnCleanup(func() {
			if cancelTick != nil {
				cancelTick()
				cancelTick = nil
			}
		})
		ui.Effect(func() {
			if cancelTick != nil {
				cancelTick()
				cancelTick = nil
			}
			_ = tick.Get()
			if c == nil || !running {
				return
			}
			delay := time.Second - time.Duration(c.Now().UnixNano()%int64(time.Second))
			cancelTick = c.After(delay, func() {
				tick.Set(tick.Peek() + 1)
			})
		})
	}

	now := time.Now()
	if c != nil {
		now = c.Now()
	}
	counts := countToolGroupCategories(turnWorkSummaryTools(s, initItem.tools))
	runningLabelFn := func() string {
		if tick != nil {
			_ = tick.Get()
		}
		cur := now
		if c != nil {
			cur = c.Now()
		}
		return runningTurnHeaderLabel(initItem, cur)
	}
	// Tooltip 承载组头不再显示的计数与完成明细，两种状态都能看到对应信息；
	// 结束态再把展开/收起提示放在最前面，兼顾可发现性。
	baseTooltip := ""
	if !running {
		baseTooltip = turnWorkHeaderTooltip(s, initItem, counts, initData.turnUsage, initData.hasUsage, now)
	}
	headerLabelFn := func() string {
		if running {
			return runningLabelFn()
		}
		return turnWorkHeaderAccessLabel(initItem, openFn())
	}
	tooltipFn := func() string {
		if running {
			if tick != nil {
				_ = tick.Get()
			}
			cur := now
			if c != nil {
				cur = c.Now()
			}
			return turnWorkHeaderTooltip(s, itemFn(), countToolGroupCategories(turnWorkSummaryTools(s, itemFn().tools)), initData.turnUsage, initData.hasUsage, cur)
		}
		btnLabel := locale.T("tlTurnWorkExpand")
		if openFn() {
			btnLabel = locale.T("tlTurnWorkCollapse")
		}
		if baseTooltip == "" {
			return btnLabel
		}
		return btnLabel + "\n" + baseTooltip
	}

	hasTodoMemo := ui.NewMemo(func() bool {
		_, ok := todoItemsFromMessage(itemFn().msg)
		return ok
	})
	shimmerActive := ui.NewMemo(func() bool {
		return !runningTurnHasRunningTool(s, itemFn())
	})
	workItemIDs := ui.NewMemoFunc(func() []string {
		return turnWorkWorkItemIDs(itemFn().workItems)
	}, slices.Equal[[]string])
	runningCmdIDs := ui.NewMemoFunc(func() []string {
		return turnWorkRunningCommandIDs(itemFn().workItems)
	}, slices.Equal[[]string])

	todoItems, hasTodo := todoItemsFromMessage(initItem.msg)
	canToggleFold := !running

	return ui.Column().Key("msg-"+itemID).
		Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s))).
		Children(func() {
			renderHeader := func() {
				headerBase := style.Of(
					style.Gap(Space2),
					style.Align(style.Center),
					style.Padding(Space0, Space2),
					style.Radius(RadiusSM),
					style.MinHeight(ControlSM),
				)
				if canToggleFold {
					headerBase = style.Of(
						headerBase,
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.Palette.SurfaceHover)),
						motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: EaseOut}, Colors: true}, style.Attr{}, style.Attr{}),
					)
				}
				header := ui.Row().Key("turnwork-header-" + itemID).
					Style(headerBase).
					Label(headerLabelFn).
					Tooltip(tooltipFn)
				if canToggleFold {
					header = header.Group().Role(ui.RoleButton).Focusable().
						OnClick(func() { s.setToolGroupOpen(itemID, !ui.Untrack(openFn)) })
					focusRing(header)
				}
				hoverTextAttr := style.Attr{}
				if canToggleFold {
					hoverTextAttr = style.GroupHover(style.TextColor(style.Palette.Text))
				}
				chevronAnim := motionAnimateTo(func() float32 {
					if openFn() {
						return 90
					}
					return 0
				}, motionFast, motionEaseStandard)
				header.Children(func() {
					if initItem.workAttention {
						ui.Icon(IconAlertTriangle()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Danger)).Label(locale.T("tlToolExecFailed"))
					}
					if running {
						// 运行中的头只扫一道光；本回合已有工具胶囊在扫光时让位，避免同一屏两处同步高光。
						renderShimmerTitleReactive(itemID+"/turn-header-shimmer", locale.T("tlTurnHeaderShimmer"),
							shimmerActive.Get, func() ui.Element {
								return ui.Text(runningLabelFn).Style(
									style.FontSize(scaledFontBind(TypeBody)),
									style.TextColor(style.Palette.TextMuted),
									hoverTextAttr,
									style.SingleLine(true),
								)
							})
						return
					}
					renderTurnWorkHeaderText(initItem, counts, style.Palette.TextMuted)
					if canToggleFold {
						ui.Icon(IconChevronRight()).Style(
							style.Width(IconSM),
							style.Height(IconSM),
							style.TextColor(style.Palette.TextMuted),
							hoverTextAttr,
							style.Rotate(func() float32 { return float32(chevronAnim.Get()) }),
						).Label(locale.T("tlCollapseArrow"))
					}
				})
			}

			if running {
				ui.Row().Key("turnwork-header-line-"+itemID).
					Style(style.Align(style.Center), style.Gap(Space1)).
					Children(func() {
						renderHeader()
						ui.Show(hasTodoMemo, func() {
							renderTurnChecklistToggleReactive(s, func() Message { return itemFn().msg })
						})
					})
				ui.Show(hasTodoMemo, func() {
					renderTodoCardReactive(s, func() Message { return itemFn().msg })
				})
			} else if hasTodo {
				ui.Row().Key("turnwork-header-line-"+itemID).
					Style(style.Align(style.Center), style.Gap(Space1)).
					Children(func() {
						renderHeader()
						renderTurnChecklistToggle(s, initItem.msg, todoItems)
					})
				renderTodoCard(s, initItem.msg, todoItems)
			} else {
				renderHeader()
			}
			ui.Show(func() bool { return !openFn() }, func() {
				ui.For(runningCmdIDs, func(id string) string { return id }, func(cmdID string) {
					var last Message
					cmdMemo := ui.NewMemoFunc(func() Message {
						if m, ok := findTurnWorkRunningCommand(itemFn().workItems, cmdID); ok {
							last = m
							return m
						}
						return last
					}, messageEqual)
					ui.Column().Key("turnwork-running-command-"+cmdID).
						Style(style.Width(style.Fill), style.Padding(0, 0, 0, toolBeatPadLeft)).
						Children(func() {
							renderCommandCardReactive(s, cmdMemo.Get, func() []Message { return []Message{cmdMemo.Get()} })
						})
				})
			})
			// 展开体统一走 motionUnfoldBody：展开时高度从 0 长到完整高度，收起时反向收拢。
			motionUnfoldBody("turnwork-body-"+itemID, openFn, func() {
				ui.For(workItemIDs, func(id string) string { return id }, func(subID string) {
					var last timelineRowData
					var hasLast bool
					subMemo := ui.NewMemoFunc(func() timelineRowData {
						d := rowReader.Get()
						if inner, idx, ok := findTimelineItemByID(d.item.workItems, subID); ok {
							if inner.kind == timelineItemToolGroup {
								inner.isLast = idx == len(d.item.workItems)-1
							}
							next := timelineRowData{
								item:   inner,
								topGap: turnWorkInnerGap(idx),
							}
							if d.item.workRunning && d.liveID != "" && timelineItemHasMessageID(inner, d.liveID) {
								next.liveID = d.liveID
							}
							if d.item.workRunning && d.lastLiveID != "" && timelineItemHasMessageID(inner, d.lastLiveID) {
								next.lastLiveID = d.lastLiveID
							}
							last = next
							hasLast = true
							return next
						}
						if hasLast {
							return last
						}
						return timelineRowData{}
					}, timelineRowDataEqual)
					mountNestedTimelineRow(s, subMemo)
				})
				renderTurnWorkFooter(s, initItem, initData.turnUsage, initData.hasUsage)
			})
		})
}

// turnWorkRunningCommands 返回回合工作项里仍在运行的命令卡片，并按消息 ID 去重。
func turnWorkRunningCommands(items []timelineItem) []Message {
	var commands []Message
	seen := make(map[string]struct{})
	add := func(m Message) {
		if !isCommandCard(m) {
			return
		}
		if _, ok := seen[m.ID]; ok {
			return
		}
		seen[m.ID] = struct{}{}
		commands = append(commands, m)
	}
	for _, item := range items {
		add(item.msg)
		for _, m := range item.tools {
			add(m)
		}
		for _, m := range item.beatTools {
			add(m)
		}
	}
	return commands
}

// renderTurnChecklistToggle 渲染回合头右侧可独立点击的步骤清单入口：胶囊形小进度标记（标记 + done/total），
// 没有箭头；作为回合头折叠按钮的兄弟元素存在，点击只开合清单卡片，不触及「用时」折叠体。
func renderTurnChecklistToggle(s *chatState, m Message, items []toolview.Todo) {
	renderTurnChecklistToggleReactive(s, func() Message { return m })
}

func renderTurnChecklistToggleReactive(s *chatState, msgFn func() Message) {
	initMsg := ui.Untrack(msgFn)
	running := s.isThreadRunning(s.chatSelectedThreadID())
	expandedFn := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		return s.todoCardExpanded(msgFn(), running)
	}
	type checklistProgress struct {
		done, total int
		allDone     bool
	}
	progressMemo := ui.NewMemo(func() checklistProgress {
		items, _ := todoItemsFromMessage(msgFn())
		done, total := todoProgress(items)
		return checklistProgress{
			done:    done,
			total:   total,
			allDone: total > 0 && done == total,
		}
	})
	labelFn := func() string {
		action := locale.T("tlExpand")
		if expandedFn() {
			action = locale.T("tlCollapse")
		}
		p := progressMemo.Get()
		return locale.T("tlChecklistA11y", "action", action, "done", p.done, "total", p.total)
	}

	toggleMotion := motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: EaseOut}, Colors: true}, style.Attr{}, style.Attr{})
	btn := ui.Row().Key("turnwork-todo-toggle-"+initMsg.ID).
		Group().
		Style(
			style.Gap(Space2),
			style.Align(style.Center),
			style.Padding(Space0, Space3, Space0, Space2),
			style.Radius(RadiusPill),
			style.Height(ControlXS),
			style.Background(style.Palette.Text.Alpha(0.05)),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.10))),
			style.When(expandedFn, style.Background(style.Palette.Text.Alpha(0.10))),
			style.Cursor(style.CursorPointer),
			toggleMotion,
		).
		Focusable().
		Role(ui.RoleButton).
		Label(labelFn).
		Tooltip(labelFn).
		OnClick(func() {
			s.toggleTodoCard(ui.Untrack(msgFn).ID, !ui.Untrack(expandedFn))
		})
	focusRing(btn)
	btn.Children(func() {
		ui.Show(func() bool { return progressMemo.Get().allDone }, func() {
			ui.Icon(IconCircleCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Success))
		}, func() {
			ui.Image(func() ui.ImageSource {
				p := progressMemo.Get()
				arc := ThemeSecondaryText()
				if running {
					arc = ThemeAccent()
				}
				return turnChecklistRingSVG(p.done, p.total, ThemeDivider(), arc)
			}).Style(style.Width(IconSM), style.Height(IconSM))
		})
		ui.Text(func() string {
			p := progressMemo.Get()
			return fmt.Sprintf("%d/%d", p.done, p.total)
		}).Style(
			style.FontSize(scaledFontBind(TypeBody)),
			style.FontFeatures("tnum"),
			style.TextColor(style.Palette.TextMuted),
			style.GroupHover(style.TextColor(style.Palette.Text)),
			style.When(expandedFn, style.TextColor(style.Palette.Text)),
			style.SingleLine(true),
		)
	})
}

var turnChecklistRingCache sync.Map // key string -> *ui.SVG

// turnChecklistRingSVG 画未完成时的进度环：24 视口、半径 10、线宽 2（与 circle-check 一致），
// 底环 track，弧长 done/total，从 12 点方向顺时针。颜色与比例都是离散值，按它们缓存解析结果。
func turnChecklistRingSVG(done, total int, track, arc style.Color) *ui.SVG {
	key := fmt.Sprintf("%d/%d|%v|%v", done, total, track, arc)
	if v, ok := turnChecklistRingCache.Load(key); ok {
		return v.(*ui.SVG)
	}
	const radius = 10.0
	circumference := 2 * math.Pi * radius
	var b strings.Builder
	fmt.Fprintf(&b, `<circle cx="12" cy="12" r="%g" fill="none" stroke="#%02X%02X%02X" stroke-opacity="%.3f" stroke-width="2"/>`,
		radius, track.R, track.G, track.B, float64(track.A)/255)
	if total > 0 && done > 0 {
		fraction := math.Min(1, float64(done)/float64(total))
		fmt.Fprintf(&b, `<circle cx="12" cy="12" r="%g" fill="none" stroke="#%02X%02X%02X" stroke-opacity="%.3f" stroke-width="2" stroke-linecap="round" stroke-dasharray="%.2f %.2f" transform="rotate(-90 12 12)"/>`,
			radius, arc.R, arc.G, arc.B, float64(arc.A)/255, circumference*fraction, circumference)
	}
	svg := ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="0 0 24 24">` + b.String() + `</svg>`))
	turnChecklistRingCache.Store(key, svg)
	return svg
}

// turnEndMessageFor 返回本回合最后一条助手正文消息（原来挂完成行的就是它），
// 折叠头需要它来取线程的 provider/model 与 token 明细；找不到时返回零值。
func turnEndMessageFor(s *chatState, turnIndex int) Message {
	if s == nil {
		return Message{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.messages) - 1; i >= 0; i-- {
		m := s.messages[i]
		if m.TurnIndex == turnIndex && m.Role == "assistant" && !isReasoningMessage(m) && strings.TrimSpace(m.Text) != "" {
			return m
		}
	}
	return Message{}
}

// renderTurnWorkFooter 在展开体末尾画一行回合完成详情：复用独立完成行的文字与结束时刻，
// 这样收进折叠头的信息（模型、工具数、改动、token、速度、结束时间）一条都不少。
func renderTurnWorkFooter(s *chatState, item timelineItem, usage TokenUsage, hasUsage bool) {
	if item.workRunning {
		return
	}
	// 历史回合可能没有用量记录：用量为空时 formatTurnFinishedSummary 会退回
	// 模型/工具数/耗时，仍比整行完成信息丢掉更完整。
	if !hasUsage {
		usage = TokenUsage{}
	}
	text := turnWorkFooterText(s, item.turnIndex, usage, item.workTaskSpan)
	if text == "" {
		return
	}
	ui.Text(text).
		Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.Margin(4, 0, 0, 0))
}

// turnWorkFooterText 拼装展开体尾部的完成详情：模型、用时、工具数、改动、token 与输出速度，
// 末尾追加与用时同源的结束时钟。task 有效时用任务整体跨度与任务结束时刻（与折叠头同源）；
// 否则用时与独立完成行走 turnFinishedDuration，DurationMs 只作速度分母回退；全部数据缺失时返回空字符串。
func turnWorkFooterText(s *chatState, turnIndex int, usage TokenUsage, task taskTimingSpan) string {
	stats := turnToolStatsFor(s, turnIndex)
	endMsg := turnEndMessageFor(s, turnIndex)
	_, end := turnFinishedSpanFor(s, endMsg)
	duration := turnFinishedDuration(s, endMsg, usage)
	text := formatTurnFinishedSummary("", stats, usage, duration)
	if task.ok {
		text = taskFinishedSummary("", stats, usage, task.end.Sub(task.start))
		end = task.end
	}
	// 速度分母始终是本回合的墙钟/DurationMs，不被任务等待时间稀释。
	text = appendTurnOutputSpeed(text, usage, resolveTurnDuration(usage, duration))
	return appendTurnEndClock(text, end)
}

func toolBeatEnters(s *chatState, item timelineItem) bool {
	if s == nil || item.groupID == "" || reduceMotionPeek() {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if item.groupID != s.toolGroupEnterID || time.Since(s.toolGroupEnterAt) >= toolGroupEnterWindow {
		return false
	}
	if _, mounted := s.toolGroupEnterMounted[item.id]; mounted {
		return false
	}
	if s.toolGroupEnterMounted == nil {
		s.toolGroupEnterMounted = make(map[string]struct{})
	}
	s.toolGroupEnterMounted[item.id] = struct{}{}
	return true
}

type beatToolHeaderKey struct {
	isCmd           bool
	toolStatus      string
	toolName        string
	toolInput       string
	toolTitle       string
	toolCompletedAt string
	createdAt       string
	errKind         string
	firstTextLine   string
}

type beatToolDetailKey struct {
	text            string
	toolInput       string
	toolStatus      string
	toolCompletedAt string
	errKind         string
}

func makeBeatToolHeaderKey(tm Message) beatToolHeaderKey {
	if isCommandLine(tm) {
		return beatToolHeaderKey{isCmd: true}
	}
	var firstLine string
	if tm.ToolInput == "" {
		firstLine = tm.Text
		if idx := strings.IndexByte(firstLine, '\n'); idx != -1 {
			firstLine = firstLine[:idx]
		}
	}
	return beatToolHeaderKey{
		toolStatus:      tm.ToolStatus,
		toolName:        tm.ToolName,
		toolInput:       tm.ToolInput,
		toolTitle:       tm.ToolTitle,
		toolCompletedAt: tm.ToolCompletedAt,
		createdAt:       tm.CreatedAt,
		errKind:         tm.ErrKind,
		firstTextLine:   firstLine,
	}
}

func makeBeatToolDetailKey(tm Message) beatToolDetailKey {
	return beatToolDetailKey{
		text:            tm.Text,
		toolInput:       tm.ToolInput,
		toolStatus:      tm.ToolStatus,
		toolCompletedAt: tm.ToolCompletedAt,
		errKind:         tm.ErrKind,
	}
}

// renderToolBeatItem 渲染节拍中的思考文字、工具胶囊与详情。
func renderToolBeatItem(s *chatState, item timelineItem, liveID string) ui.Element {
	return renderToolBeatItemReactive(s, func() timelineItem { return item }, func() string { return liveID })
}

func renderToolBeatItemReactive(s *chatState, itemFn func() timelineItem, liveIDFn func() string) ui.Element {
	initItem := ui.Untrack(itemFn)
	liveID := ""
	if liveIDFn != nil {
		liveID = ui.Untrack(liveIDFn)
	}
	beatToolIDs := ui.NewMemoFunc(func() []string {
		beatTools := itemFn().beatTools
		ids := make([]string, 0, len(beatTools))
		for _, tm := range beatTools {
			if _, ok := todoItemsFromMessage(tm); ok {
				continue
			}
			ids = append(ids, tm.ID)
		}
		return ids
	}, slices.Equal[[]string])

	clipStyle := style.Of(
		style.Width(style.Fill),
		style.MaxWidth(timelineContentMaxWidth(s)),
		style.NoShrink(true),
	)
	clip := ui.Column().Key("tool-beat-" + initItem.id).Style(clipStyle)
	clip.Children(func() {
		inner := ui.Column().Key("tool-beat-body-"+initItem.id).
			Style(style.Width(style.Fill), style.Gap(Space1), style.NoShrink(true))
		inner.Children(func() {
			if isReasoningMessage(initItem.msg) && isShowReasoningEnabled(s) {
				renderToolBeatReasoning(s, initItem.msg, liveID)
			}
			ui.Show(func() bool { return len(beatToolIDs.Get()) > 0 }, func() {
				ui.Column().Key("tool-beat-chips-"+initItem.id).
					Style(style.Width(style.Fill), style.Gap(Space1), style.Align(style.Start)).
					Children(func() {
						openFnFor := func(toolID string) func() bool {
							return func() bool {
								if s == nil {
									return false
								}
								_ = s.timelineExpandedRevSignal().Get()
								beatTools := itemFn().beatTools
								tm, ok := findMessageByID(beatTools, toolID)
								if !ok || !s.toolMessageExpanded(tm) {
									return false
								}
								for _, prev := range beatTools {
									if prev.ID == toolID {
										break
									}
									if _, ok := todoItemsFromMessage(prev); ok {
										continue
									}
									if isCommandLine(prev) {
										continue
									}
									if s.toolMessageExpanded(prev) {
										return false
									}
								}
								return true
							}
						}
						ui.For(beatToolIDs, func(id string) string { return id }, func(toolID string) {
							var last Message
							var hasLast bool
							toolMemo := ui.NewMemoFunc(func() Message {
								if tm, ok := findMessageByID(itemFn().beatTools, toolID); ok {
									last = tm
									hasLast = true
									return tm
								}
								if hasLast {
									return last
								}
								return Message{}
							}, messageEqual)
							toolKindKeyMemo := ui.NewMemo(func() beatToolHeaderKey {
								return makeBeatToolHeaderKey(toolMemo.Get())
							})
							detailKeyMemo := ui.NewMemo(func() beatToolDetailKey {
								return makeBeatToolDetailKey(toolMemo.Get())
							})
							ui.DynamicOn(toolKindKeyMemo.Get, func(hk beatToolHeaderKey) {
								if hk.isCmd {
									ui.Column().Key("tool-beat-chip-row-"+toolID).
										Style(style.Width(style.Fill), style.Padding(0, 0, 0, toolBeatPadLeft)).
										Children(func() {
											renderCommandCardReactive(s, toolMemo.Get, func() []Message { return itemFn().beatTools })
										})
									return
								}
								tm := toolMemo.Peek()
								ui.Row().Key("tool-beat-chip-row-"+toolID).
									Style(style.Padding(0, 0, 0, toolBeatPadLeft), style.Align(style.Center)).
									Children(func() {
										renderToolChipWithSiblings(s, tm, func() []Message { return itemFn().beatTools })
									})
								motionUnfoldBody("tool-beat-detail-"+toolID, openFnFor(toolID), func() {
									ui.DynamicOn(detailKeyMemo.Get, func(_ beatToolDetailKey) {
										renderToolDetail(s, toolMemo.Peek())
									})
								})
							})
						})
					})
			})
		})
	})
	return clip
}

// renderToolBeatReasoning 渲染节拍里的思考叙事：直接走思考正文的 Markdown 全量渲染并带左侧导引线；
// 这条思考还在流式输出时，沿用独立思考行的「思考中…」标识与流式渲染。
func renderToolBeatReasoning(s *chatState, m Message, liveID string) {
	isLive := liveID != "" && liveID == m.ID
	src := lookupStreamRowSource(s, m.ID)

	ui.Column().Key("tool-beat-think-"+m.ID).
		Style(style.Width(style.Fill), style.Gap(Space0)).
		Children(func() {
			if isLive {
				live := ui.Row().Key("tool-beat-think-live-" + m.ID).Style(style.Align(style.Center))
				live.Children(func() {
					ui.Text(reasoningHeaderLabel(true)).
						Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				})
			}

			timelineGutter(ui.Column().Key("tool-beat-think-body-"+m.ID).Selectable().CopyData(markdown.CopyData).Style(style.Width(style.Fill)), 0).Children(func() {
				if isLive {
					renderLiveMarkdown(s, m, func() *markdown.Options { return toolBeatMarkdownOptions(s) })
				} else if src != nil {
					themedMarkdownBlock(func() {
						markdown.View(src.text, toolBeatMarkdownOptions(s))
					})
				} else {
					themedMarkdownBlock(func() {
						markdown.View(m.Text, toolBeatMarkdownOptions(s))
					})
				}
			})
		})
}
