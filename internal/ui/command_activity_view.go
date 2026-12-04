package mcodeui

import (
	"fmt"
	"math"
	"strings"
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

// renderCommandGauge 渲染 CPU 仪表：迷你柱状图加一个百分比，悬停或键盘聚焦时弹出浮层，
// 列出每个进程的 CPU 占用与内存合计。没有进程采样时不渲染。stalled 时整体改用警告色。
func renderCommandGauge(key string, st commandActivityState, stalled bool) {
	if !st.hasProcess || len(st.history) == 0 {
		return
	}
	color := ThemeAccent()
	if stalled {
		color = ThemeWarning()
	}
	peak := float64(100)
	for _, value := range st.history {
		peak = max(peak, value)
	}
	gauge := ui.Row().Key(key).Style(ui.Style{NoShrink: true, Gap: Space2, Align: style.Center, Radius: RadiusXS}).Focusable().Label(locale.T("miscResourceUsage"))
	focusRing(gauge)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	open := gauge.Hovered() || gauge.FocusVisible()
	barsHeight := scaledFont(TypeFootnote)
	gauge.Children(func() {
		ui.Row().Key(key + "-bars").Style(ui.Style{Height: style.Px(barsHeight), Gap: Hairline, Align: style.End}).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, value := range st.history {
				bar := ui.Box().Key(fmt.Sprintf("%s-bar-%d", key, i)).Style(ui.Style{Width: style.Px(Space0), Background: color})
				target := commandGaugeBarHeight(value, peak, barsHeight)
				// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
				bar.Height(bar.AnimateTo("height", target, ui.Animation{Duration: animateDuration(DurBase), Ease: ui.EaseOut}))
			}
		})
		ui.Textf("%.0f%%", st.cpu).Style(ui.Style{Font: terminalFontFamily(), FontSize: scaledFont(TypeCaption), TextColor: color, MaxLines: 1})
	})
	if len(st.processes) == 0 && st.rss <= 0 {
		return
	}
	PopoverCard(gauge, PopoverProps{Key: key + "-popover", Open: &open, Align: BelowEnd, Width: commandGaugePopoverWidth}, func() {
		ui.Column().Key(key + "-processes").Style(ui.Style{Width: style.Fill, Gap: Hairline}).Children(func() {
			for i, p := range st.processes {
				renderCommandProcessRow(key, i, p, stalled)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if st.rss > 0 {
				ui.Row().Key(key + "-memory").Style(ui.Style{Width: style.Fill, Justify: style.End, Padding: style.Pad(0, Space2)}).Children(func() {
					ui.Text(formatFileSize(st.rss)).Style(ui.Style{Font: terminalFontFamily(), FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
				})
			}
		})
	})
}

// renderCommandProcessRow 渲染浮层里的一行进程：进程名、对象和随 CPU 占用伸缩的底色条。
func renderCommandProcessRow(key string, i int, p commandProcessView, stalled bool) {
	row := ui.Row().Key(fmt.Sprintf("%s-process-%d", key, i)).Style(ui.Style{Width: style.Fill, Height: style.Px(ControlXS), Radius: RadiusXS, Overflow: style.Clip, Padding: style.Pad(0, Space2), Gap: Space2, Align: style.Center})
	opacity := motionEnter(row, "enter", i)
	if p.cpu < 1 {
		opacity *= 0.5
	}
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	row.Opacity(opacity)
	tone := ThemeAccent()
	cpuColor := ThemeSecondaryText()
	if stalled {
		tone = ThemeWarning()
		cpuColor = tone
	}
	row.Children(func() {
		fill := ui.Box().Key(fmt.Sprintf("%s-fill-%d", key, i)).Style(ui.Style{Position: style.Absolute, Left: style.Px(0), Top: style.Px(0), Bottom: style.Px(0), Radius: RadiusXS, Background: tone.Alpha(0.12)}).PassThrough()
		width := commandActivityFillWidth(row.LayoutBounds().W, p.cpu)
		// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		fill.Width(fill.AnimateTo("width", width, ui.Animation{Duration: animateDuration(DurBase), Ease: ui.EaseOut}))
		ui.Text(p.name).Style(ui.Style{FontSize: scaledFont(TypeCaption), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1}).Selectable()
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		objText := ui.Text(p.object).Key(fmt.Sprintf("%s-process-%d-object", key, i)).Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), Grow: 1, MinWidth: style.Px(0), MaxLines: 1, Ellipsis: "…"}).Shrink(1).Selectable()
		if p.object != "" && objText.Truncated() {
			objText.Tooltip(p.object)
		}
		ui.Textf("%.0f%%", p.cpu).Style(ui.Style{Font: terminalFontFamily(), FontSize: scaledFont(TypeCaption), TextColor: cpuColor, MaxLines: 1})
	})
}

// renderCommandCard 渲染运行中命令或后台命令的卡片：标题行（状态图标、标题、CPU 仪表、悬停才出现的复制与终止、耗时）
// 加可收起的主体（多步命令的步骤列表与实时输出）。点标题行展开或收起，展开状态与普通工具胶囊共用。
func renderCommandCard(s *chatState, m Message, beatTools []Message) {
	badge, stalled := s.runningCommandBadge(m)
	s.mu.Lock()
	ensureCommandActivityLocked(s, m)
	killing := s.killingTools[m.ID]
	s.mu.Unlock()
	st := commandActivitySnapshot(s, m.ID)
	background := isToolBackground(m)
	open := s.toolMessageExpanded(m)
	verb, target, detail := toolCallTitle(m)
	title := toolChipFullTitle(m, verb, target)
	rawCmd := commandActivityCommand(m)

	var appCfg config.AppearanceConfig
	if cs := getChatSettings(s); cs != nil {
		appCfg = cs.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)
	tone := ThemeAccent()
	metaColor := ThemeSecondaryText()
	if stalled {
		tone, metaColor = ThemeWarning(), ThemeWarning()
	}

	ui.Column().Key("command-card-" + m.ID).Style(ui.Style{Width: style.Fill, Radius: RadiusMD, Background: ThemeSurfaceCard(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).Children(func() {
		head := ui.Row().Key("command-card-head-" + m.ID).Style(ui.Style{Width: style.Fill, Height: style.Px(ControlLG), Radius: RadiusMD, Padding: style.Pad(0, Space3), Gap: Space3, Align: style.Center, Cursor: style.CursorPointer}).Focusable().Label(toolCallRowLabel(verb, target, detail))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		showActions := head.Hovered() || head.FocusWithin()
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if head.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			head.Background(ThemeHover())
		}
		focusRing(head)
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): .Shortcut is not in 1.0: see docs/ui/migration.md
		if head.Clicked() || (head.Focused() && (head.Shortcut(0, ui.KeyEnter) || head.Shortcut(0, ui.KeySpace))) {
			s.toggleToolChip(m, beatTools)
		}
		head.Children(func() {
			renderRunningGlyph("command-card-run-"+m.ID, Space4, tone)
			// 标题外包一层可伸缩的行：运行中扫光的包裹行不带 Grow，由这一层把仪表与耗时推到右侧。
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Row().Key("command-card-title-" + m.ID).Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1).Children(func() {
				renderToolChipTitle(m, func() ui.Element {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					name := ui.Text(title).Style(ui.Style{FontSize: scaledFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
					if toolChipDescription(m) == "" {
						// TODO(mygo 1.0): .Font is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						name.Font(fontFam)
					}
					return name
				})
			})
			renderCommandGauge("command-gauge-"+m.ID, st, stalled)
			renderCommandCardActions(s, m, rawCmd, killing, background, showActions)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if badge != "" {
				ui.Text(badge).Style(ui.Style{Font: terminalFontFamily(), FontSize: scaledFont(TypeCaption), TextColor: metaColor, MaxLines: 1, NoShrink: true})
			}
		})

		output := commandOutputText(m)
		hasSteps := len(st.steps) >= 2
		if !hasSteps && strings.TrimSpace(output) == "" {
			return
		}
		motionUnfoldBody("command-card-body-"+m.ID, open, func() {
			dens := currentDensity(s)
			outputMax := toolOutputMaxHeight
			if dens.isCompact() {
				outputMax = toolOutputMaxHeightCompact
			}
			ui.Column().Key("command-card-content-" + m.ID).Style(ui.Style{Width: style.Fill, Padding: style.Pad(0, Space3, Space3, Space3), Gap: Space2}).Children(func() {
				if hasSteps {
					renderCommandCardSteps(s, m, st, fontFam)
				}
				renderCommandCardOutput(s, m, output, fontFam, outputMax)
			})
		})
	})
}

// renderCommandCardActions 渲染标题行里的复制与终止按钮：悬停或键盘聚焦标题行时宽度展开，
// 其余时间收成零宽（按钮仍在树里，键盘 Tab 能到达，聚焦后标题行 FocusWithin 即展开）。
// 终止只杀这一条命令、不中断本轮；后台任务由后台任务面板停止，这里不给终止按钮。
func renderCommandCardActions(s *chatState, m Message, rawCmd string, killing, background, show bool) {
	full := ControlXS
	if !background {
		full = ControlXS*2 + Space1
	}
	target := float32(0)
	if show {
		target = full
	}
	acts := ui.Row().Key("command-card-actions-" + m.ID).Style(ui.Style{NoShrink: true, Overflow: style.Clip, Gap: Space1, Align: style.Center})
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	width := acts.AnimateTo("width", target, ui.Animation{Duration: animateDuration(DurSnap), Ease: ui.EaseOut})
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	acts.Width(width).Opacity(width / full)
	acts.Children(func() {
		copyKey := "command-copy-" + m.ID
		copyCmdLabel := locale.T("miscCopyCommand")
		CopyButton(CopyButtonProps{
			Key:      copyKey,
			Label:    copyCmdLabel,
			Tooltip:  copyCmdLabel,
			Mode:     CopyIcon,
			Copied:   copyFeedbackActive(copyKey, time.Now()),
			Disabled: rawCmd == "",
			Value:    func() string { return rawCmd },
			OnCopy:   func() { markCopyFeedback(s, copyKey) },
		}).Style(ui.Style{NoShrink: true})
		if !background {
			stopCmdLabel := locale.T("miscStopCommand")
			IconButton(IconButtonProps{Key: "tool-kill-" + m.ID, Icon: IconCircleStop(), Label: stopCmdLabel, Tooltip: stopCmdLabel, Size: ControlXS, Variant: ButtonGhost, Loading: killing, Disabled: killing, OnClick: func() { s.killRunningCommand(m.ID) }}).Style(ui.Style{NoShrink: true})
		}
	})
}

// renderCommandCardSteps 渲染多步命令的步骤列表：每步一个状态图标，默认最多三行，
// 任一步超出三行时右侧给「展开命令」按钮。
func renderCommandCardSteps(s *chatState, m Message, st commandActivityState, fontFam string) {
	s.mu.Lock()
	expanded := s.expandedCommandSteps[m.ID]
	s.mu.Unlock()
	hasOverflow := false
	ui.Row().Key("command-header-" + m.ID).Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Start}).Children(func() {
		ui.Column().Key("command-steps-" + m.ID).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: Space1}).Children(func() {
			fontSize := scaledFont(TypeCaption)
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, step := range st.steps {
				status := commandStepStatus(i, st.maxStep)
				ui.Row().Key(fmt.Sprintf("command-step-%s-%d", m.ID, i)).Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Start}).Children(func() {
					ui.Box().Key(fmt.Sprintf("command-step-icon-wrap-%s-%d", m.ID, i)).Style(ui.Style{Padding: style.Pad(Space0, 0, 0, 0), NoShrink: true}).Children(func() {
						renderTodoStatusIcon(fmt.Sprintf("command-step-icon-%s-%d", m.ID, i), status, true)
					})
					color := ThemeSecondaryText()
					if status == "completed" {
						color = color.Alpha(0.75)
					} else if status == "in_progress" {
						color = ThemePrimaryText()
					}
					label := ui.Text(step).Key(fmt.Sprintf("command-step-text-%s-%d", m.ID, i)).Style(ui.Style{Font: fontFam, FontSize: fontSize, Grow: 1, MinWidth: style.Px(0), TextColor: color}).Selectable()
					if !expanded {
						// TODO(mygo 1.0): .Ellipsis is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .MaxLines is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						label.MaxLines(3).Ellipsis("…")
					}
					weight := 0
					if status == "in_progress" {
						weight = 500
						// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						label.FontWeight(500)
					}
					if !hasOverflow {
						if w := label.LayoutBounds().W; w > 0 {
							_, stepH := cachedMeasureText(w, ui.Span{Text: step, Font: fontFam, Size: fontSize, Weight: weight})
							_, threeLineH := cachedMeasureText(0, ui.Span{Text: "A\nA\nA", Font: fontFam, Size: fontSize, Weight: weight})
							if stepH > threeLineH+Hairline {
								hasOverflow = true
							}
						}
					}
				})
			}
		})
		if hasOverflow {
			toggleIcon := IconChevronRight()
			toggleLabel := locale.T("miscExpandCommand")
			if expanded {
				toggleIcon = IconChevronDown()
				toggleLabel = locale.T("miscCollapseCommand")
			}
			IconButton(IconButtonProps{
				Key:     "command-steps-toggle-" + m.ID,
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
					s.expandedCommandSteps[m.ID] = !expanded
					s.mu.Unlock()
					s.invalidate()
				},
			}).Style(ui.Style{NoShrink: true})
		}
	})
}

// renderCommandCardOutput 渲染实时输出：限高滚动，默认贴底跟随新输出，用户上滚则停止跟随。
func renderCommandCardOutput(s *chatState, m Message, text, fontFam string, outputMax float32) {
	if strings.TrimSpace(text) == "" {
		return
	}
	stScroll := s.toolOutputScrollStateFor(m.ID)
	if stScroll.MaxY <= 0 || stScroll.Y >= stScroll.MaxY-toolOutputFollowThreshold {
		stScroll.Y = 1e9
	}
	ui.Box().Key("tool-output-wrap-" + m.ID).Style(ui.Style{Width: style.Fill}).Children(func() {
		ui.ScrollView().Key("tool-output-scroll-" + m.ID).Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(outputMax)}).TrackScroll(stScroll).Children(func() {
			ui.Text(text).Style(ui.Style{Font: fontFam, FontSize: scaledFont(codeFontSize()), LineHeight: 1.4, TextColor: ThemeSecondaryText()}).Selectable()
		})
	})
}
