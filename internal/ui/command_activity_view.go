package mcodeui

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/toolview"
)

// commandGaugePopoverWidth 是 CPU 仪表悬停浮层的宽度。
const commandGaugePopoverWidth float32 = 280

// commandCardIndent 让最新输出与展开区和标题文字左对齐。
const commandCardIndent = Space3 + IconSM + Space2

// commandFailedTailLines 是失败的命令在收起时保留的输出行数。
const commandFailedTailLines = 3

// commandActivityFillWidth 计算进程 CPU 占用条的目标宽度，并按整像素量化，避免动画目标随浮点抖动触发重绘。
func commandActivityFillWidth(rowWidth float32, cpu float64) float32 {
	width := rowWidth * float32(min(max(cpu, 0), 100)/100)
	return float32(math.Round(float64(width)))
}

// commandGaugeBarHeight 把一次 CPU 采样按 peak 归一化到 [1, full] 并取整像素，作为迷你图柱高的动画目标。
func commandGaugeBarHeight(value, peak float64, full float32) float32 {
	return float32(math.Max(1, math.Round(min(max(value, 0)/peak, 1)*float64(full))))
}

// isCommandLine 判断工具消息是否渲染成一行命令胶囊，运行中和结束后形态相同。
// 等待审批的命令仍走普通胶囊，详情里要显示待批准的入参。
func isCommandLine(m Message) bool {
	return isCommandTool(m) && toolMessageState(m) != ToolPending
}

// isCommandCard 判断命令条目是否仍在进行：运行中的命令或 provider 托管的后台命令。
// 只认状态明确为 running / background 的命令：历史或中断会话里状态为空的命令算已结束。
func isCommandCard(m Message) bool {
	return isCommandLine(m) && (isToolRunning(m) || isToolBackground(m))
}

// commandOutputText 取命令工具消息正文里的输出：去掉第一行工具头与末尾的 [failed] 标记。
func commandOutputText(m Message) string {
	text := m.Text
	first, rest, _ := strings.Cut(text, "\n")
	if isCommandCard(m) || strings.HasPrefix(strings.TrimSpace(first), toolMessageName(m)) {
		text = rest
	}
	if trimmed, ok := strings.CutSuffix(strings.TrimRight(text, " \n"), "[failed]"); ok && (trimmed == "" || strings.HasSuffix(trimmed, "\n")) {
		return strings.TrimRight(trimmed, "\n")
	}
	return text
}

// commandOutputTail 返回输出的最后 n 个非空行；用 \r 原地刷新的进度只取最新一段。
func commandOutputTail(text string, n int) []string {
	var lines []string
	for text != "" && len(lines) < n {
		line := text
		if i := strings.LastIndexByte(text, '\n'); i >= 0 {
			line, text = text[i+1:], text[:i]
		} else {
			text = ""
		}
		line = strings.TrimRight(line, " \t\r")
		line = line[strings.LastIndexByte(line, '\r')+1:]
		if line == "" {
			continue
		}
		line, _ = truncateFoldPrefix(line, foldRunThreshold)
		lines = append(lines, strings.ReplaceAll(line, "\t", "    "))
	}
	slices.Reverse(lines)
	return lines
}

// commandCardTail 返回收起时露出的输出：运行中露最新一行，失败留最后几行，其余状态不露。
func commandCardTail(m Message) []string {
	if isToolBackground(m) {
		return nil
	}
	switch toolMessageState(m) {
	case ToolRunning:
		tail := commandOutputTail(commandOutputText(m), 1)
		for i := range tail {
			tail[i] = strings.TrimSpace(tail[i])
		}
		return tail
	case ToolError:
		return commandOutputTail(commandOutputText(m), commandFailedTailLines)
	}
	return nil
}

// commandCardProcessLine 返回占用 CPU 最高的进程及其对象，如「compile internal/ui」；没有进程时返回空串。
func commandCardProcessLine(st commandActivityState) string {
	if len(st.processes) == 0 {
		return ""
	}
	return strings.TrimSpace(st.processes[0].name + " " + st.processes[0].object)
}

// commandRawText 返回完整的命令原文；没有结构化入参时退回从正文解析的命令。
func commandRawText(m Message) string {
	if command := commandActivityCommand(m); command != "" {
		return command
	}
	return parseCommandToolInfo(m).Command
}

// commandCardIntent 返回命令的自然语言说明；provider 把命令原文（可带「工具名: 」前缀）当说明上报时返回空串。
func commandCardIntent(m Message) string {
	intent := toolChipDescription(m)
	if intent == "" {
		intent = toolChipProviderTitle(m, toolview.Command)
	}
	if raw := strings.Join(strings.Fields(commandRawText(m)), " "); intent == raw || strings.HasSuffix(intent, ": "+raw) {
		return ""
	}
	return intent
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
	failed  bool
}

// commandCardBadge 返回标题行右侧的耗时；失败时前面加退出码。
func (s *chatState) commandCardBadge(c *ui.Context, m Message) commandBadgeState {
	if text, stalled := s.runningCommandBadge(c, m); text != "" {
		return commandBadgeState{text: text, stalled: stalled}
	}
	info := parseCommandToolInfo(m)
	badge := commandBadgeState{text: info.Duration, failed: toolMessageState(m) == ToolError}
	if badge.failed && info.ExitCode != nil && *info.ExitCode != 0 {
		code := locale.T("tlCommandExitCode", "code", *info.ExitCode)
		badge.text = strings.TrimSuffix(code+" · "+badge.text, " · ")
	}
	return badge
}

// renderCommandCard 渲染一行命令胶囊，外观与普通工具胶囊一致、宽度随内容：状态图标、意图、主命令和耗时。收起时运行中的命令露最新一行输出，没有输出时露当前进程，
// 失败的命令留最后几行；点标题行展开完整命令与输出，展开状态与普通工具胶囊共用。
func renderCommandCard(s *chatState, m Message, beatTools []Message) {
	renderCommandCardReactive(s, func() Message { return m }, func() []Message { return beatTools })
}

func renderCommandCardReactive(s *chatState, msgFn func() Message, beatToolsFn func() []Message) {
	c := ui.Current()
	s.bindUIContext(c)
	initMsg := ui.Untrack(msgFn)
	msgID := initMsg.ID
	if isCommandCard(initMsg) {
		s.mu.Lock()
		ensureCommandActivityLocked(s, initMsg)
		s.mu.Unlock()
	}
	live := ui.NewMemo(func() bool { return isCommandCard(msgFn()) })
	background := ui.NewMemo(func() bool { return isToolBackground(msgFn()) })
	open := ui.NewMemo(func() bool {
		_ = s.timelineExpandedRevSignal().Get()
		return s.toolMessageExpanded(msgFn())
	})

	// 只有进行中的命令按秒刷新，历史命令不占定时器。
	tick := ui.NewSignal(0)
	var cancelTick func()
	stopTick := func() {
		if cancelTick != nil {
			cancelTick()
			cancelTick = nil
		}
	}
	ui.OnCleanup(stopTick)
	ui.Effect(func() {
		_ = tick.Get()
		stopTick()
		if live.Get() {
			cancelTick = c.After(time.Second-time.Duration(c.Now().UnixNano()%int64(time.Second)), func() { tick.Set(tick.Peek() + 1) })
		}
	})
	badge := ui.NewMemo(func() commandBadgeState {
		if live.Get() {
			_ = tick.Get()
			_ = s.commandActivitySignal().Get()
		}
		return s.commandCardBadge(c, msgFn())
	})

	intent := ui.NewMemo(func() string { return commandCardIntent(msgFn()) })
	rawCmd := ui.NewMemo(func() string { return commandRawText(msgFn()) })
	mainCmd := ui.NewMemo(func() string { return commandMainStep(rawCmd.Get()) })
	label := ui.NewMemo(func() string {
		verb, target, detail := toolCallTitle(msgFn())
		return toolCallRowLabel(verb, target, detail)
	})
	output := ui.NewMemo(func() string { return commandOutputText(msgFn()) })
	tail := ui.NewMemoFunc(func() []string {
		lines := commandCardTail(msgFn())
		if len(lines) == 0 && live.Get() && !background.Get() {
			_ = s.commandActivitySignal().Get()
			if line := commandCardProcessLine(commandActivitySnapshot(s, msgID)); line != "" {
				lines = []string{line}
			}
		}
		return lines
	}, slices.Equal[[]string])
	killing := func() bool {
		_ = s.commandActivitySignal().Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.killingTools[msgID]
	}

	var appCfg config.AppearanceConfig
	if cs := getChatSettings(s); cs != nil {
		appCfg = cs.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)
	metaColor := func() style.Color {
		switch b := badge.Get(); {
		case b.stalled:
			return ThemeWarning()
		case b.failed:
			return ThemeDanger()
		}
		return ThemeSecondaryText()
	}

	card := ui.Column().Key("command-card-" + msgID).Style(style.Width(style.Fill))
	cardSize := card.Size()
	card.Children(func() {
		headHovered := ui.NewSignal(false)
		headFocused := ui.NewSignal(false)
		head := ui.Row().Key("command-card-head-"+msgID).
			Style(toolChipSurface(open.Get), style.AlignSelf(style.Start), style.MaxWidth(style.Fill), style.Align(style.Center),
				style.When(func() bool { return badge.Get().failed }, style.Of(style.BorderWidth(Hairline), style.BorderColor(style.Palette.Danger)))).
			Focusable().Label(label)
		focusRing(head)
		toggle := func() { s.toggleToolChip(ui.Untrack(msgFn), ui.Untrack(beatToolsFn)) }
		head.OnHover(headHovered.Set).
			OnFocus(headFocused.Set).
			OnClick(toggle).
			OnKey(func(k ui.KeyEvent) bool {
				if headFocused.Get() && k.Mods == 0 && (k.Key == ui.KeyEnter || k.Key == ui.KeySpace) {
					toggle()
					return true
				}
				return false
			})
		showActions := func() bool {
			return open.Get() || headHovered.Get() || (head.Valid() && head.FocusWithin())
		}
		head.Children(func() {
			renderCommandCardStatus(msgID, func() ToolState { return toolMessageState(msgFn()) }, func() bool { return badge.Get().stalled })
			ui.Row().Key("command-card-title-"+msgID).Style(style.MinWidth(0), style.Gap(Space3), style.Align(style.Center)).Children(func() {
				titleColor := func() style.Color {
					if toolMessageState(msgFn()) == ToolDone {
						return ThemeSecondaryText()
					}
					return style.Palette.Text
				}
				command := func(color func() style.Color) ui.Element {
					return ui.Text(mainCmd).Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				}
				ui.DynamicOn(func() bool { return intent.Get() != "" }, func(hasIntent bool) {
					if !hasIntent {
						renderToolChipTitleReactive(msgID, live.Get, func() ui.Element { return command(titleColor) }).Style(style.MinWidth(0))
						return
					}
					// 胶囊宽度随内容，百分比会按文字撑开的宽度算，所以上限取整行宽度的一半。
					renderToolChipTitleReactive(msgID, live.Get, func() ui.Element {
						return ui.Text(intent).Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(titleColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					}).Style(style.NoShrink(true), style.MaxWidth(func() float32 {
						if w := cardSize.Get().Width; w > 0 {
							return w / 2
						}
						return timelineContentMaxWidthWide // 首帧还没有布局结果
					}))
					command(ThemeSecondaryText)
				})
			})
			renderCommandCardActions(s, msgID, rawCmd.Get, killing, func() bool { return live.Get() && !background.Get() }, showActions)
			ui.Show(func() bool { return open.Get() && live.Get() }, func() {
				renderCommandGaugeReactive("command-gauge-"+msgID, func() commandActivityState {
					_ = s.commandActivitySignal().Get()
					return commandActivitySnapshot(s, msgID)
				}, func() bool { return badge.Get().stalled })
			})
			ui.Show(func() bool { return badge.Get().text != "" }, func() {
				ui.Text(func() string { return badge.Get().text }).Style(style.Font(terminalFontFamily()), style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(metaColor), style.SingleLine(true), style.NoShrink(true))
			})
		})

		motionUnfoldBody("command-card-tail-"+msgID, func() bool { return !open.Get() && len(tail.Get()) > 0 }, func() {
			ui.Column().Key("command-card-tail-lines-"+msgID).Style(style.Width(style.Fill), style.Padding(0, Space3, Space2, commandCardIndent)).Children(func() {
				for i := range commandFailedTailLines {
					line := func() string {
						if lines := tail.Get(); i < len(lines) {
							return lines[i]
						}
						return ""
					}
					ui.Show(func() bool { return line() != "" }, func() {
						ui.Text(line).Style(style.Width(style.Fill), style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"))
					})
				}
			})
		})

		motionUnfoldBody("command-card-body-"+msgID, open, func() {
			outputMax := toolOutputMaxHeight
			if currentDensity(s).isCompact() {
				outputMax = toolOutputMaxHeightCompact
			}
			hasOutput := ui.NewMemo(func() bool { return strings.TrimSpace(output.Get()) != "" })
			ui.Column().Key("command-card-inset-"+msgID).Style(style.Width(style.Fill), style.Padding(Space1, Space3, Space3, commandCardIndent)).Children(func() {
				ui.Column().Key("command-card-content-"+msgID).Style(style.Width(style.Fill), style.Padding(Space4), style.Gap(Space4), style.Radius(RadiusMD), style.Background(style.Palette.Surface)).Children(func() {
					renderCommandCardSource(msgID, rawCmd, fontFam, outputMax)
					ui.Show(func() bool { return background.Get() && !hasOutput.Get() }, func() {
						renderCommandCardBackgroundLog(s, c, msgID)
					})
					ui.Show(hasOutput, func() {
						ui.DynamicOn(live.Get, func(running bool) {
							renderCommandCardOutputReactive(s, msgID, output, running, fontFam, outputMax)
						})
					})
				})
			})
		})
	})
}

// renderCommandCardStatus 渲染条目左侧的状态图标，各状态占同样大小的位置。
func renderCommandCardStatus(msgID string, state func() ToolState, stalled func() bool) {
	ui.DynamicOn(func() [2]bool { return [2]bool{state() == ToolRunning, state() == ToolError} }, func(k [2]bool) {
		icon := func(svg *ui.SVG, color func() style.Color) {
			ui.Icon(svg).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true), style.TextColor(color))
		}
		switch {
		case k[1]:
			icon(IconX(), ThemeDanger)
		case k[0]:
			ui.Show(stalled, func() { icon(IconAlertTriangle(), ThemeWarning) })
			ui.Show(func() bool { return !stalled() }, func() {
				renderRunningGlyphFn("command-card-run-"+msgID, IconSM, ThemeAccent)
			})
		default:
			icon(IconCheck(), ThemeTertiaryText)
		}
	})
}

// renderCommandCardSource 渲染完整命令，heredoc 正文默认收成「N 行」，点开就地显示。
func renderCommandCardSource(msgID string, command ui.Reader[string], fontFam string, maxHeight float32) {
	text := func(value string, color style.Color) ui.Element {
		return ui.Text(value).Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.LineHeight(1.5), style.TextColor(color), style.MinWidth(0)).Selectable()
	}
	ui.ScrollView().Key("command-card-source-"+msgID).Style(style.Width(style.Fill), style.MaxHeight(maxHeight)).Children(func() {
		ui.DynamicOn(command.Get, func(cmd string) {
			ui.Column().Key("command-card-source-body-" + msgID).Style(style.Width(style.Fill)).Children(func() {
				for i, part := range commandSourceParts(cmd) {
					if part.body == "" {
						text(part.text, style.Palette.Text)
						continue
					}
					// 折叠按钮跟在打开 heredoc 的那一行后面。
					last := part.text
					if at := strings.LastIndexByte(part.text, '\n'); at >= 0 {
						text(part.text[:at], style.Palette.Text)
						last = part.text[at+1:]
					}
					expanded := ui.NewSignal(false)
					ui.Row().Key(fmt.Sprintf("command-heredoc-%s-%d", msgID, i)).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
						if last != "" {
							text(last, style.Palette.Text)
						}
						count := locale.T("cmpMentionLinesCount", "count", part.lines)
						fold := ui.ButtonBase().Key(fmt.Sprintf("command-heredoc-toggle-%s-%d", msgID, i)).
							Label(count).
							Style(style.Height(ControlXS), style.Padding(0, Space2), style.Radius(RadiusXS), style.NoShrink(true), style.Cursor(style.CursorPointer), style.Background(style.Palette.Text.Alpha(0.08)), style.Hover(style.Background(style.Palette.Text.Alpha(0.12)))).
							OnClick(func() { expanded.Set(!expanded.Peek()) })
						fold.Children(func() {
							ui.Text(count).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
						})
					})
					ui.Show(expanded, func() { text(part.body, style.Palette.TextMuted) })
				}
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

// renderCommandCardActions 渲染标题行里的复制与终止按钮：展开、悬停或键盘聚焦标题行时宽度展开，
// 其余时间收成零宽（按钮仍在树里，键盘 Tab 能到达，聚焦后标题行 FocusWithin 即展开）。
// 终止只杀这一条命令、不中断本轮；后台任务由后台任务面板停止，这里不给终止按钮。
func renderCommandCardActions(s *chatState, msgID string, rawCmdFn func() string, killingFn, canStop, show func() bool) {
	full := func() float32 {
		if canStop() {
			return ControlXS*2 + Space1
		}
		return ControlXS
	}
	widthAnim := motionAnimateTo(func() float32 {
		if show() {
			return full()
		}
		return 0
	}, DurSnap, ui.EaseOut)
	acts := ui.Row().Key("command-card-actions-"+msgID).
		Style(style.NoShrink(true), style.Overflow(style.Clip), style.Gap(Space1), style.Align(style.Center), style.Width(func() float32 { return float32(widthAnim.Get()) }), style.Opacity(func() float32 { return min(float32(widthAnim.Get())/full(), 1) }))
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
		ui.Show(canStop, func() {
			stopCmdLabel := locale.T("miscStopCommand")
			IconButton(IconButtonProps{Key: "tool-kill-" + msgID, Icon: IconCircleStop(), Label: stopCmdLabel, Tooltip: stopCmdLabel, Size: ControlXS, Variant: ButtonGhost, Loading: killingFn, Disabled: killingFn, OnClick: func() { s.killRunningCommand(msgID) }}).Style(style.NoShrink(true))
		})
	})
}

// renderCommandCardOutputReactive 渲染输出：限高滚动。运行中默认贴底跟随新输出，用户上滚则停止跟随；
// 结束后从头显示，并限制最大字节与行数，避免单次渲染超大文本卡顿。
func renderCommandCardOutputReactive(s *chatState, msgID string, text ui.Reader[string], running bool, fontFam string, outputMax float32) {
	stScroll := s.toolOutputScrollStateFor(msgID)
	preview := func() (string, bool) {
		if running {
			return text.Get(), false
		}
		return toolExpandedOutputPreview(msgID, text.Get())
	}
	ui.Box().Key("tool-output-wrap-" + msgID).Style(style.Width(style.Fill)).Children(func() {
		sv := ui.ScrollView().Key("tool-output-scroll-"+msgID).Style(style.Width(style.Fill), style.MaxHeight(outputMax)).TrackScroll(stScroll)
		if running {
			sv.FollowEnd()
		}
		sv.Children(func() {
			ui.Text(func() string { shown, _ := preview(); return shown }).
				Style(style.Font(fontFam), style.FontSize(scaledCodeFontBind), style.LineHeight(1.4), style.TextColor(style.Palette.TextMuted), style.BreakAll(func() bool { _, long := preview(); return long })).Selectable()
		})
	})
}
