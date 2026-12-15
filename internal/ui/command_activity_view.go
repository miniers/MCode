package mcodeui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// commandGaugePopoverWidth 是 CPU 仪表悬停浮层的宽度。
const commandGaugePopoverWidth float32 = 280

// commandActivityFillWidth 计算进程 CPU 占用条的目标宽度，并按整像素量化，避免动画目标随浮点抖动触发重绘。
func commandActivityFillWidth(rowWidth float32, cpu float64) float32 {
	width := rowWidth * float32(min(max(cpu, 0), 100)/100)
	return float32(math.Round(float64(width)))
}

// commandGaugeBarHeight 把一次 CPU 采样按 peak 归一化到 [1, full] 并取整像素，作为迷你图柱高的动画目标。
func commandGaugeBarHeight(value, peak float64, full float32) float32 {
	return float32(math.Max(1, math.Round(min(max(value, 0)/peak, 1)*float64(full))))
}

// isCommandCard 判断工具消息是否用命令卡片渲染：运行中的命令或 provider 托管的后台命令。
// 只认状态明确为 running / background 的命令：历史或中断会话里状态为空的命令仍走胶囊加详情。
// 等待审批的命令仍走普通胶囊，详情里要显示待批准的入参。
func isCommandCard(m Message) bool {
	return isCommandTool(m) && (isToolRunning(m) || isToolBackground(m)) && toolMessageState(m) != ToolPending
}

// commandOutputText 取命令工具消息正文里第一行（工具头）之后的实时输出。
func commandOutputText(m Message) string {
	if idx := strings.IndexByte(m.Text, '\n'); idx >= 0 {
		return m.Text[idx+1:]
	}
	return ""
}

var commandGaugePopoverRenderHook func()

type commandGaugeBar struct {
	index  int
	target float32
}

type commandGaugeProcessItem struct {
	rowKey string
	index  int
	proc   commandProcessView
}

func commandGaugeProcessItems(procs []commandProcessView) []commandGaugeProcessItem {
	if len(procs) == 0 {
		return nil
	}
	seen := make(map[string]int, len(procs))
	items := make([]commandGaugeProcessItem, len(procs))
	for i, p := range procs {
		base := p.name + "\x00" + p.object
		idx := seen[base]
		seen[base] = idx + 1
		items[i] = commandGaugeProcessItem{
			rowKey: fmt.Sprintf("%s#%d", base, idx),
			index:  i,
			proc:   p,
		}
	}
	return items
}

// renderCommandGauge 渲染 CPU 仪表：迷你柱状图加一个百分比，悬停或键盘聚焦时弹出浮层，
// 列出每个进程的 CPU 占用与内存合计。没有进程采样时不渲染。stalled 时整体改用警告色。
// 外层只在有无仪表数据时切换挂载，每秒变化的柱高、CPU 百分比、进程行与内存均下沉到细粒度节点。
func renderCommandGauge(key string, readState func() commandActivityState, stalled bool) {
	renderCommandGaugeReactive(key, readState, func() bool { return stalled })
}

func renderCommandGaugeReactive(key string, readState func() commandActivityState, stalledFn func() bool) {
	if readState == nil {
		return
	}
	isStalled := func() bool {
		return stalledFn != nil && stalledFn()
	}
	hasGauge := ui.NewMemo(func() bool {
		st := readState()
		return st.hasProcess && len(st.history) > 0
	})
	colorBind := func() style.Color {
		if isStalled() {
			return ThemeWarning()
		}
		return ThemeAccent()
	}
	ui.Show(hasGauge, func() {
		hasPopover := ui.NewMemo(func() bool {
			st := readState()
			return len(st.processes) > 0 || st.rss > 0
		})
		gaugeHovered := ui.NewSignal(false)
		gaugeFocused := ui.NewSignal(false)
		gauge := ui.Row().Key(key).Style(style.NoShrink(true), style.Gap(Space2), style.Align(style.Center), style.Radius(RadiusXS)).Focusable().Label(locale.T("miscResourceUsage"))
		focusRing(gauge)
		gauge.OnHover(gaugeHovered.Set).OnFocus(gaugeFocused.Set)
		openSig := ui.NewSignal(false)
		ui.Watch(func() bool {
			return hasPopover.Get() && (gaugeHovered.Get() || (gauge.Valid() && gauge.FocusVisible()) || gaugeFocused.Get())
		}, func(on, _ bool) {
			if openSig.Peek() != on {
				openSig.Set(on)
			}
		})
		cpuText := ui.NewMemo(func() string {
			return fmt.Sprintf("%.0f%%", readState().cpu)
		})
		gauge.Children(func() {
			ui.Row().Key(key+"-bars").Style(style.Height(scaledFontBind(TypeFootnote)), style.Gap(Hairline), style.Align(style.End)).Children(func() {
				ui.ForStore(func() []commandGaugeBar {
					history := readState().history
					peak := float64(100)
					for _, value := range history {
						peak = max(peak, value)
					}
					barsHeight := scaledFont(TypeFootnote)
					bars := make([]commandGaugeBar, len(history))
					for i, value := range history {
						bars[i] = commandGaugeBar{
							index:  i,
							target: commandGaugeBarHeight(value, peak, barsHeight),
						}
					}
					return bars
				}, func(b commandGaugeBar) int { return b.index }, func(b *ui.Store[commandGaugeBar]) {
					idx := b.Peek().index
					targetMemo := b.Select(func(x *commandGaugeBar) float32 { return x.target })
					barHeight := motionAnimateTo(targetMemo.Get, DurBase, ui.EaseOut)
					ui.Box().Key(fmt.Sprintf("%s-bar-%d", key, idx)).
						Style(style.Width(Space0), style.Height(func() float32 { return float32(barHeight.Get()) }), style.Background(colorBind))
				})
			})
			ui.Text(cpuText).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(colorBind), style.SingleLine(true))
		})
		PopoverCard(gauge, PopoverProps{Key: key + "-popover", Open: openSig, Align: BelowEnd, Width: commandGaugePopoverWidth}, func() {
			if commandGaugePopoverRenderHook != nil {
				commandGaugePopoverRenderHook()
			}
			rssText := ui.NewMemo(func() string {
				rss := readState().rss
				if rss <= 0 {
					return ""
				}
				return formatFileSize(rss)
			})
			ui.Column().Key(key+"-processes").Style(style.Width(style.Fill), style.Gap(Hairline)).Children(func() {
				ui.ForStore(func() []commandGaugeProcessItem {
					return commandGaugeProcessItems(readState().processes)
				}, func(it commandGaugeProcessItem) string { return it.rowKey }, func(item *ui.Store[commandGaugeProcessItem]) {
					renderCommandProcessRowStoreReactive(key, item, isStalled)
				})
				ui.Show(func() bool { return rssText.Get() != "" }, func() {
					ui.Row().Key(key+"-memory").Style(style.Width(style.Fill), style.Justify(style.End), style.Padding(0, Space2)).Children(func() {
						ui.Text(rssText).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
					})
				})
			})
		})
	})
}

// renderCommandProcessRow 渲染单行进程（静态快照入口，供测试复用 Store 行渲染）。
func renderCommandProcessRow(key string, i int, p commandProcessView, stalled bool) {
	item := ui.NewStore(commandGaugeProcessItem{
		rowKey: fmt.Sprint(i),
		index:  i,
		proc:   p,
	})
	renderCommandProcessRowStore(key, item, stalled)
}

// renderCommandProcessRowStore 渲染浮层里的一行进程：进程名、对象和随 CPU 占用伸缩的底色条。
func renderCommandProcessRowStore(key string, item *ui.Store[commandGaugeProcessItem], stalled bool) {
	renderCommandProcessRowStoreReactive(key, item, func() bool { return stalled })
}

func renderCommandProcessRowStoreReactive(key string, item *ui.Store[commandGaugeProcessItem], stalledFn func() bool) {
	init := item.Peek()
	opacityAnim := motionEnter(init.index)
	cpuMemo := item.Select(func(it *commandGaugeProcessItem) float64 { return it.proc.cpu })
	nameMemo := item.Select(func(it *commandGaugeProcessItem) string { return it.proc.name })
	objMemo := item.Select(func(it *commandGaugeProcessItem) string { return it.proc.object })
	cpuTextMemo := item.Select(func(it *commandGaugeProcessItem) string { return fmt.Sprintf("%.0f%%", it.proc.cpu) })
	isStalled := func() bool {
		return stalledFn != nil && stalledFn()
	}

	rowOp := func() float32 {
		op := float32(opacityAnim.Get())
		if cpuMemo.Get() < 1 {
			op *= 0.5
		}
		return op
	}
	row := ui.Row().Key(fmt.Sprintf("%s-process-%s", key, init.rowKey)).
		Style(
			style.Width(style.Fill), style.Height(ControlXS), style.Radius(RadiusXS),
			style.Overflow(style.Clip), style.Padding(0, Space2), style.Gap(Space2),
			style.Align(style.Center), style.Opacity(rowOp),
		)
	fillBg := func() style.Color {
		if isStalled() {
			return ThemeWarning().Alpha(0.12)
		}
		return ThemeAccent().Alpha(0.12)
	}
	cpuColor := func() style.Color {
		if isStalled() {
			return ThemeWarning()
		}
		return ThemeSecondaryText()
	}
	row.Children(func() {
		fillWidth := motionAnimateTo(func() float32 {
			return commandActivityFillWidth(row.LayoutBounds().W, cpuMemo.Get())
		}, DurBase, ui.EaseOut)
		ui.Box().Key(fmt.Sprintf("%s-fill-%s", key, init.rowKey)).
			Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Bottom(0), style.Width(func() float32 { return float32(fillWidth.Get()) }), style.Radius(RadiusXS), style.Background(fillBg)).PassThrough(true)
		ui.Text(nameMemo).Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true)).Selectable()
		objText := ui.Text(objMemo).Key(fmt.Sprintf("%s-process-%s-object", key, init.rowKey)).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…")).Selectable()
		trunc := objText.Truncated()
		objText.Tooltip(func() string {
			if obj := objMemo.Get(); obj != "" && trunc.Get() {
				return obj
			}
			return ""
		})
		ui.Text(cpuTextMemo).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(cpuColor), style.SingleLine(true))
	})
}

type commandBadgeState struct {
	text    string
	stalled bool
}

type commandStepsKey struct {
	count   int
	maxStep int
}

// renderCommandCard 渲染运行中命令或后台命令的卡片：标题行（状态图标、标题、CPU 仪表、悬停才出现的复制与终止、耗时）
// 加可收起的主体（多步命令的步骤列表与实时输出）。点标题行展开或收起，展开状态与普通工具胶囊共用。
func renderCommandCard(s *chatState, m Message, beatTools []Message) {
	renderCommandCardReactive(s, func() Message { return m }, func() []Message { return beatTools })
}

func renderCommandCardReactive(s *chatState, msgFn func() Message, beatToolsFn func() []Message) {
	c := ui.Current()
	s.bindUIContext(c)
	initMsg := ui.Untrack(msgFn)
	msgID := initMsg.ID
	background := isToolBackground(initMsg)
	s.mu.Lock()
	ensureCommandActivityLocked(s, initMsg)
	s.mu.Unlock()
	open := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		return s.toolMessageExpanded(msgFn())
	}
	var tick *ui.Signal[time.Time]
	if c != nil {
		tick = timelineSecond(c)
	}
	badgeMemo := ui.NewMemo(func() commandBadgeState {
		if tick != nil {
			_ = tick.Get()
		}
		if s != nil {
			_ = s.commandActivitySignal().Get()
		}
		text, stalled := s.runningCommandBadge(c, msgFn())
		return commandBadgeState{text: text, stalled: stalled}
	})
	if c != nil {
		ui.Effect(func() {
			_ = badgeMemo.Get()
		})
	}

	titleMemo := ui.NewMemo(func() string {
		m := msgFn()
		verb, target, _ := toolCallTitle(m)
		return toolChipFullTitle(m, verb, target)
	})
	monoTitleMemo := ui.NewMemo(func() bool {
		return !toolChipCommandDescription(msgFn())
	})
	labelMemo := ui.NewMemo(func() string {
		verb, target, detail := toolCallTitle(msgFn())
		return toolCallRowLabel(verb, target, detail)
	})
	rawCmdMemo := ui.NewMemo(func() string {
		return commandActivityCommand(msgFn())
	})
	killingFn := func() bool {
		if s == nil {
			return false
		}
		_ = s.commandActivitySignal().Get()
		s.mu.Lock()
		killing := s.killingTools[msgID]
		s.mu.Unlock()
		return killing
	}

	var appCfg config.AppearanceConfig
	if cs := getChatSettings(s); cs != nil {
		appCfg = cs.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)
	toneColorFn := func() style.Color {
		if badgeMemo.Get().stalled {
			return ThemeWarning()
		}
		return ThemeAccent()
	}
	metaColor := func() style.Color {
		if badgeMemo.Get().stalled {
			return ThemeWarning()
		}
		return ThemeSecondaryText()
	}

	ui.Column().Key("command-card-"+msgID).Style(style.Width(style.Fill), style.Radius(RadiusMD), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border)).Children(func() {
		headHovered := ui.NewSignal(false)
		headFocused := ui.NewSignal(false)
		head := ui.Row().Key("command-card-head-"+msgID).
			Style(style.Width(style.Fill), style.Height(ControlLG), style.Radius(RadiusMD), style.Padding(0, Space3), style.Gap(Space3), style.Align(style.Center), style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))).
			Focusable().Label(labelMemo)
		showActions := func() bool { return headHovered.Get() || (head.Valid() && head.FocusWithin()) }
		focusRing(head)
		head.OnHover(headHovered.Set).
			OnFocus(headFocused.Set).
			OnClick(func() {
				s.toggleToolChip(ui.Untrack(msgFn), ui.Untrack(beatToolsFn))
			}).
			OnKey(func(k ui.KeyEvent) bool {
				if headFocused.Get() && k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace) {
					s.toggleToolChip(ui.Untrack(msgFn), ui.Untrack(beatToolsFn))
					return true
				}
				return false
			})
		head.Children(func() {
			renderRunningGlyphFn("command-card-run-"+msgID, Space4, toneColorFn)
			// 标题外包一层可伸缩的行：运行中扫光的包裹行不带 Grow，由这一层把仪表与耗时推到右侧。
			ui.Row().Key("command-card-title-"+msgID).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
				renderToolChipTitleReactive(msgID, func() bool {
					m := msgFn()
					return isToolRunning(m) || isToolBackground(m)
				}, func() ui.Element {
					nameStyle := style.Of(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.When(monoTitleMemo, style.Font(fontFam)))
					return ui.Text(titleMemo).Style(nameStyle)
				})
			})
			// Keep the gauge under the pointer when hovering reveals the actions.
			renderCommandCardActions(s, msgID, rawCmdMemo.Get, killingFn, background, showActions)
			renderCommandGaugeReactive("command-gauge-"+msgID, func() commandActivityState {
				if s != nil {
					_ = s.commandActivitySignal().Get()
				}
				return commandActivitySnapshot(s, msgID)
			}, func() bool { return badgeMemo.Get().stalled })
			badgeStyle := style.Of(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(metaColor), style.SingleLine(true), style.NoShrink(true))
			ui.Show(func() bool { return badgeMemo.Get().text != "" }, func() {
				ui.Text(func() string { return badgeMemo.Get().text }).Style(badgeStyle)
			})
		})

		outputMemo := ui.NewMemo(func() string { return commandOutputText(msgFn()) })
		hasOutputMemo := ui.NewMemo(func() bool { return strings.TrimSpace(outputMemo.Get()) != "" })
		stepsKeyMemo := ui.NewMemo(func() commandStepsKey {
			if s != nil {
				_ = s.commandActivitySignal().Get()
			}
			st := commandActivitySnapshot(s, msgID)
			if len(st.steps) < 2 {
				return commandStepsKey{}
			}
			return commandStepsKey{count: len(st.steps), maxStep: st.maxStep}
		})
		motionUnfoldBody("command-card-body-"+msgID, open, func() {
			dens := currentDensity(s)
			outputMax := toolOutputMaxHeight
			if dens.isCompact() {
				outputMax = toolOutputMaxHeightCompact
			}
			ui.Column().Key("command-card-content-"+msgID).Style(style.Width(style.Fill), style.Padding(0, Space3, Space3, Space3), style.Gap(Space2)).Children(func() {
				ui.DynamicOn(stepsKeyMemo.Get, func(sk commandStepsKey) {
					if sk.count < 2 {
						ui.Show(func() bool { return rawCmdMemo.Get() != "" }, func() {
							ui.Text(rawCmdMemo).Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.MaxLines(3)).Selectable()
						})
						return
					}
					renderCommandCardSteps(s, msgID, commandActivitySnapshot(s, msgID), fontFam)
				})
				ui.Show(func() bool { return background && !hasOutputMemo.Get() }, func() {
					renderCommandCardBackgroundLog(s, c, msgID)
				})
				ui.Show(hasOutputMemo, func() {
					renderCommandCardOutputReactive(s, msgID, outputMemo, fontFam, outputMax)
				})
			})
		})
	})
}

// renderCommandCardBackgroundLog requests provider logs while the card is open.
func renderCommandCardBackgroundLog(s *chatState, c *ui.Context, id string) {
	if s == nil || c == nil {
		return
	}
	log := ui.NewSignal("")
	var mu sync.Mutex
	pending := false
	next := time.Time{}
	active := true
	ui.OnCleanup(func() {
		mu.Lock()
		active = false
		mu.Unlock()
	})
	tick := timelineSecond(c)
	ui.Effect(func() {
		now := tick.Get()
		if !s.toolMessageExpanded(Message{ID: id}) {
			return
		}
		mu.Lock()
		if !active || pending || now.Before(next) {
			mu.Unlock()
			return
		}
		s.mu.Lock()
		client := s.client
		threadID := s.selectedThreadID
		s.mu.Unlock()
		if client == nil || threadID == "" {
			mu.Unlock()
			return
		}
		pending = true
		next = now.Add(time.Second)
		mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), killCommandTimeout)
			defer cancel()
			text, available, err := client.BackgroundTaskLog(ctx, threadID, id)
			c.Post(func() {
				mu.Lock()
				pending = false
				stillActive := active
				mu.Unlock()
				if stillActive && err == nil && available && s.toolMessageExpanded(Message{ID: id}) {
					log.Set(text)
				}
			})
		}()
	})
	ui.Show(func() bool { return log.Get() != "" }, func() {
		scroll := ui.NewScrollState()
		ui.ScrollView().Key("command-card-log-"+id).
			Style(style.Width(style.Fill), style.MaxHeight(func() float32 {
				return backgroundTaskLogMaxLines * scaledFont(TypeCaption) * backgroundTaskLogLineHeight
			})).
			TrackScroll(scroll).Children(func() {
			ui.Text(log).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.LineHeight(backgroundTaskLogLineHeight), style.TextColor(style.Palette.TextMuted)).Selectable()
		})
	})
}

// renderCommandCardActions 渲染标题行里的复制与终止按钮：悬停或键盘聚焦标题行时宽度展开，
// 其余时间收成零宽（按钮仍在树里，键盘 Tab 能到达，聚焦后标题行 FocusWithin 即展开）。
// 终止只杀这一条命令、不中断本轮；后台任务由后台任务面板停止，这里不给终止按钮。
func renderCommandCardActions(s *chatState, msgID string, rawCmdFn func() string, killingFn func() bool, background bool, show func() bool) {
	full := ControlXS
	if !background {
		full = ControlXS*2 + Space1
	}
	widthAnim := motionAnimateTo(func() float32 {
		if show != nil && show() {
			return full
		}
		return 0
	}, DurSnap, ui.EaseOut)
	acts := ui.Row().Key("command-card-actions-"+msgID).
		Style(style.NoShrink(true), style.Overflow(style.Clip), style.Gap(Space1), style.Align(style.Center), style.Width(func() float32 { return float32(widthAnim.Get()) }), style.Opacity(func() float32 { return float32(widthAnim.Get()) / full }))
	acts.Children(func() {
		copyKey := "command-copy-" + msgID
		copyCmdLabel := locale.T("miscCopyCommand")
		CopyButton(CopyButtonProps{
			Key:     copyKey,
			Label:   copyCmdLabel,
			Tooltip: copyCmdLabel,
			Mode:    CopyIcon,
			Copied: func() bool {
				if s != nil {
					_ = s.timelineCopyFeedbackSignal().Get()
				}
				return copyFeedbackActive(copyKey, time.Now())
			},
			Disabled: func() bool { return rawCmdFn == nil || rawCmdFn() == "" },
			Value:    func() string { return rawCmdFn() },
			OnCopy:   func() { markCopyFeedback(s, copyKey) },
		}).Style(style.NoShrink(true))
		if !background {
			stopCmdLabel := locale.T("miscStopCommand")
			IconButton(IconButtonProps{Key: "tool-kill-" + msgID, Icon: IconCircleStop(), Label: stopCmdLabel, Tooltip: stopCmdLabel, Size: ControlXS, Variant: ButtonGhost, Loading: killingFn, Disabled: killingFn, OnClick: func() { s.killRunningCommand(msgID) }}).Style(style.NoShrink(true))
		}
	})
}

// renderCommandCardSteps 渲染多步命令的步骤列表：每步一个状态图标，默认最多三行，
// 任一步超出三行时右侧给「展开命令」按钮。
func renderCommandCardSteps(s *chatState, msgID string, st commandActivityState, fontFam string) {
	s.mu.Lock()
	expanded := ui.NewSignal(s.expandedCommandSteps[msgID])
	s.mu.Unlock()
	hasOverflowSig := ui.NewSignal(expanded.Peek())
	ui.Row().Key("command-header-"+msgID).Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Start)).Children(func() {
		ui.Column().Key("command-steps-"+msgID).Style(style.Grow(1), style.MinWidth(0), style.Gap(Space1)).Children(func() {
			for i, step := range st.steps {
				step := step
				status := commandStepStatus(i, st.maxStep)
				ui.Row().Key(fmt.Sprintf("command-step-%s-%d", msgID, i)).Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Start)).Children(func() {
					ui.Box().Key(fmt.Sprintf("command-step-icon-wrap-%s-%d", msgID, i)).Style(style.Padding(Space0, 0, 0, 0), style.NoShrink(true)).Children(func() {
						renderTodoStatusIcon(fmt.Sprintf("command-step-icon-%s-%d", msgID, i), status, true)
					})
					color := style.Palette.TextMuted
					if status == "completed" {
						color = color.Alpha(0.75)
					} else if status == "in_progress" {
						color = style.Palette.Text
					}
					weight := 0
					if status == "in_progress" {
						weight = 500
					}
					base := style.Of(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(style.Weight(weight)), style.Grow(1), style.MinWidth(0), style.TextColor(color))
					label := ui.Text(step).Key(fmt.Sprintf("command-step-text-%s-%d", msgID, i)).Style(base, style.When(func() bool { return !expanded.Get() }, style.Of(style.MaxLines(3), style.Ellipsis("…")))).Selectable()
					trunc := label.Truncated()
					ui.Watch(trunc.Get, func(over, _ bool) {
						if over {
							hasOverflowSig.Set(true)
						}
					})
				})
			}
		})
		ui.Dynamic(func() {
			if !hasOverflowSig.Get() {
				return
			}
			isExpanded := expanded.Get()
			toggleIcon := IconChevronRight()
			toggleLabel := locale.T("miscExpandCommand")
			if isExpanded {
				toggleIcon = IconChevronDown()
				toggleLabel = locale.T("miscCollapseCommand")
			}
			IconButton(IconButtonProps{
				Key:     "command-steps-toggle-" + msgID,
				Icon:    toggleIcon,
				Label:   toggleLabel,
				Tooltip: toggleLabel,
				Size:    ControlXS,
				Variant: ButtonGhost,
				OnClick: func() {
					s.mu.Lock()
					if s.expandedCommandSteps == nil {
						s.expandedCommandSteps = make(map[string]bool)
					}
					s.expandedCommandSteps[msgID] = !isExpanded
					s.mu.Unlock()
					expanded.Set(!isExpanded)
				},
			}).Style(style.NoShrink(true))
		})
	})
}

// renderCommandCardOutputReactive 渲染实时输出：限高滚动，默认贴底跟随新输出，用户上滚则停止跟随。
func renderCommandCardOutputReactive(s *chatState, msgID string, text ui.Reader[string], fontFam string, outputMax float32) {
	stScroll := s.toolOutputScrollStateFor(msgID)
	scrollFollow := func() {
		if ui.Untrack(func() bool {
			return stScroll.MaxY() <= 0 || stScroll.Y() >= stScroll.MaxY()-toolOutputFollowThreshold
		}) {
			stScroll.ScrollTo(0, math.MaxFloat32)
		}
	}
	scrollFollow()
	ui.Watch(text.Get, func(_, _ string) {
		scrollFollow()
	})
	ui.Box().Key("tool-output-wrap-" + msgID).Style(style.Width(style.Fill)).Children(func() {
		ui.ScrollView().Key("tool-output-scroll-"+msgID).Style(style.Width(style.Fill), style.MaxHeight(outputMax)).TrackScroll(stScroll).Children(func() {
			ui.Text(text.Get).Style(style.Font(fontFam), style.FontSize(scaledCodeFontBind), style.LineHeight(1.4), style.TextColor(style.Palette.TextMuted)).Selectable()
		})
	})
}
