package mcodeui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type quotaGroupListOptions struct {
	HideSingleGroupTitle bool
	SelectedAccount      string
	OnSelectAccount      func(account string)
	AccountDisabled      func(account string) bool
}

func quotaGroupTitleVisible(groupCount int, opts quotaGroupListOptions) bool {
	return !opts.HideSingleGroupTitle || groupCount != 1
}

// quotaPercentWidth 按当前字体测量「100%」宽度并留出余量，确保不同字号与缩放下都能完整显示且按列对齐。
func quotaPercentWidth() float32 {
	w, _ := cachedMeasureText(0, ui.Span{Text: "100%", Size: uiFont(TypeFootnote), Weight: 600, Features: "tnum"})
	w = float32(math.Ceil(float64(w))) + Space1
	minW := 36 * uiScaleFactor()
	if w < minW {
		return minW
	}
	return w
}

// quotaStatusColWidth 按当前字体测量右列紧凑状态词宽度，确保多行与不同缩放下右对齐不截断。
func quotaStatusColWidth() float32 {
	var maxW float32
	for _, sample := range []string{locale.T("miscQuotaWidthSampleDate"), locale.T("miscQuotaWidthSampleDur"), locale.T("miscQuotaWidthSampleEarly")} {
		w, _ := cachedMeasureText(0, ui.Span{Text: sample, Size: uiFont(TypeCaption), Weight: 500, Features: "tnum"})
		if w > maxW {
			maxW = w
		}
	}
	w := float32(math.Ceil(float64(maxW))) + Space1
	minW := 72 * uiScaleFactor()
	if w < minW {
		return minW
	}
	return w
}

// quotaStatusColor 把紧凑状态词或悬停详情的语义色调映射为主题颜色。
func quotaStatusColor(tone quotaStatusTone) s.Color {
	switch tone {
	case quotaStatusDanger:
		return ThemeDanger()
	case quotaStatusWarn:
		return ThemeWarning()
	default:
		return ThemeTertiaryText()
	}
}

// renderQuotaPercent 按指定水平对齐方式渲染等宽数字百分比，供表格列与单账号行共用。
func renderQuotaPercent(winKey string, usedPercent float64, justify s.Align) {
	pct := int(math.Round(usedPercent))
	ui.Row().Key(winKey + "-percent").
		Label(fmt.Sprintf("%d%%", pct)).
		Style(ui.Style{MinWidth: s.Px(quotaPercentWidth()), NoShrink: true, Justify: justify, Align: s.Center, FontSize: uiFont(TypeFootnote), FontWeight: 600, FontFeatures: "tnum", TextColor: quotaPercentColor(usedPercent)}).
		Children(func() {
			rollingNumber(winKey+"-number", pct)
			ui.Text("%")
		})
}

// renderQuotaGroupError 渲染分组报错文字，使用危险色并在悬停时提示完整报错。
func renderQuotaGroupError(g trayQuotaGroupModel) {
	errTooltip := g.ErrFull
	if errTooltip == "" {
		errTooltip = g.ErrText
	}
	ui.Text(g.ErrText).
		Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MaxLines: 1}).
		Tooltip(errTooltip)
}

// quotaGroupColumnsResolved 返回分组表头列；若模型未预先填充则从账号窗口即时推导。
func quotaGroupColumnsResolved(g trayQuotaGroupModel) []trayQuotaColumn {
	if len(g.Columns) > 0 {
		return g.Columns
	}
	return deriveTrayQuotaColumns(g.Accounts)
}

type quotaRowColCell struct {
	win       *trayQuotaWindowModel
	inlineTag bool
}

// quotaRowAllocateColumns 将账号的窗口按表头列顺序归位，多余或无条窗口放到 extra。
func quotaRowAllocateColumns(windows []trayQuotaWindowModel, cols []trayQuotaColumn) (cells []quotaRowColCell, extra []trayQuotaWindowModel) {
	cells = make([]quotaRowColCell, len(cols))
	used := make([]bool, len(windows))

	for ci, col := range cols {
		for wi := range windows {
			if used[wi] || windows[wi].NoBar {
				continue
			}
			if windows[wi].ShortLabel == col.ShortLabel {
				used[wi] = true
				cells[ci] = quotaRowColCell{win: &windows[wi]}
				break
			}
		}
	}

	for wi := range windows {
		if used[wi] {
			continue
		}
		if windows[wi].NoBar {
			extra = append(extra, windows[wi])
			continue
		}
		placed := false
		for ci := range cells {
			if cells[ci].win == nil {
				cells[ci] = quotaRowColCell{win: &windows[wi], inlineTag: true}
				placed = true
				break
			}
		}
		if !placed {
			extra = append(extra, windows[wi])
		}
	}
	return cells, extra
}

// quotaRowTooltipText 组合额度行的原生 Tooltip 文案。
func quotaRowTooltipText(left, right, detail string) string {
	if left != "" && right != "" {
		return left + " · " + right
	}
	if detail != "" {
		return detail
	}
	return left
}

// renderQuotaRadioRing 渲染 14×14 单选圈，选中切换带 DurFast 过渡，尊重 ReduceMotion。
func renderQuotaRadioRing(key string, selected, disabled, rowHovered bool) {
	borderColor := ThemeBorder()
	bgColor := s.Transparent
	switch {
	case disabled:
		borderColor = ThemeHairline()
		bgColor = ThemeOverlayHover()
	case selected:
		borderColor = ThemeAccent()
		bgColor = ThemeAccent()
	case rowHovered:
		borderColor = ThemeAccent()
	}

	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ring := ui.Box().Key(key).
		Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), Radius: RadiusPill, BorderWidth: 1.5, BorderColor: borderColor, Background: bgColor, Align: s.Center, Justify: s.Center, NoShrink: true}).
		Transition(motionTransition(ui.ElementTransition{Duration: DurFast, Ease: EaseOut, Colors: true}))

	dotTarget := float32(0)
	if selected {
		dotTarget = 1
	}
	if reduceMotion() {
		// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
		ring.Jump("radio-dot", dotTarget)
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	dotScale := ring.AnimateTo("radio-dot", dotTarget, ui.Animation{Duration: animateDuration(DurFast), Ease: EaseOut})
	ring.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if dotScale > 0 {
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			ui.Box().Key(key+"-dot").
				Style(ui.Style{Width: 6, Height: 6, Radius: RadiusPill, Background: ThemeOnAccent(), Opacity: s.Frac(

					dotScale)}).Scale(dotScale, dotScale)

		}
	})
}

// renderQuotaActiveBadge 渲染自动选号模式下当前在用账号的「在用」微标。
func renderQuotaActiveBadge(key string) {
	ui.Row().Key(key).
		Style(ui.Style{Height: s.Px(Space5), Padding: s.Pad(
			0, Space2), Radius: RadiusPill, Background: ThemeAccentSubtle(), Align: s.Center, Gap: 3, NoShrink: true}).
		Children(func() {
			ui.Box().Key(key + "-dot").
				Style(ui.Style{Width: 4, Height: 4, Radius: RadiusPill, Background: ThemeAccent()})
			ui.Text(locale.T("miscQuotaActiveBadge")).
				Style(ui.Style{FontSize: uiFont(TypeMicro), FontWeight: 500, TextColor: ThemeAccent(), MaxLines: 1})
		})
}

// quotaGroupSummaryMaxText 生成分组折叠时在标题行右侧展示的最高已用百分比摘要（如「最高 80%」）。
func quotaGroupSummaryMaxText(g trayQuotaGroupModel) string {
	maxUsed := -1.0
	for _, acc := range g.Accounts {
		for _, w := range acc.Windows {
			if w.NoBar {
				continue
			}
			if w.UsedPercent > maxUsed {
				maxUsed = w.UsedPercent
			}
		}
	}
	if maxUsed < 0 {
		return ""
	}
	clamped := math.Max(0, math.Min(100, maxUsed))
	return locale.T("miscQuotaMaxUsed", "pct", int(math.Round(clamped)))
}

func renderQuotaGroupList(keyPrefix string, groups []trayQuotaGroupModel, opts quotaGroupListOptions) {
	selectable := opts.OnSelectAccount != nil
	pctW := quotaPercentWidth()
	winColW := max(92*uiScaleFactor(), pctW+Space1+36*uiScaleFactor())
	statusColW := quotaStatusColWidth()
	const colGap = Space3

	ui.Column().Key(keyPrefix + "list").
		Style(ui.Style{Width: s.Fill, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for gIdx, g := range groups {
				groupKey := fmt.Sprintf("%sg-%d", keyPrefix, gIdx)
				if gIdx > 0 {
					ui.Row().Key(groupKey + "-divider-wrap").
						Style(ui.Style{Width: s.Fill, Padding: s.Pad(
							0, Space4)}).
						Children(func() {
							ui.Row().Key(groupKey + "-divider").
								Style(ui.Style{Width: s.Fill, Height: s.Px(
									Hairline), Background: ThemeDivider()})
						})
				}

				groupCol := ui.Column().Key(groupKey).
					Style(ui.Style{Width: s.Fill, Gap: Space1})
				// TODO(mygo 1.0): ui.Local is gone: make the state in the component with ui.NewSignal, and clean up with ui.OnCleanup
				groupExpanded := ui.Local(groupCol, "group-expanded", func() bool { return true })
				noReadingsOpen := ui.Local(groupCol, "no-readings-open", func() bool { return false })
				collapsibleGroup := quotaGroupTitleVisible(len(groups), opts) && !g.HasErr && len(groups) > 1

				groupCol.Children(func() {
					if quotaGroupTitleVisible(len(groups), opts) {
						renderTitleContent := func(showChevron bool, collapsed bool) {
							ui.Box().Key(groupKey + "-icon-box").
								Style(ui.Style{Width: s.Px(IconMD), Height: s.Px(IconMD), Align: s.Center, Justify: s.Center, NoShrink: true}).
								Children(func() {
									renderProviderIconColor(g.IconID, IconMD, ThemeSecondaryText())
								})

							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text(g.Title).
								Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: s.Bold, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

									0)}).Shrink(1)

							if !g.HasErr && g.Plan != "" {
								ui.Text("· " + g.Plan).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
							}

							ui.Spacer()

							if g.HasErr {
								renderQuotaGroupError(g)
								return
							}

							if showChevron {
								if collapsed {
									if summary := quotaGroupSummaryMaxText(g); summary != "" {
										ui.Text(summary).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
									}
								}
								chevron := ui.Icon(IconChevronDown()).Key(groupKey + "-chevron").
									Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeTertiaryText(), NoShrink: true})
								targetAngle := float32(0)
								if collapsed {
									targetAngle = -90
								}
								if reduceMotion() {
									// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
									chevron.Jump(groupKey+"-chevron", targetAngle)
								}
								// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
								// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
								chevron.Rotate(chevron.AnimateTo(groupKey+"-chevron", targetAngle, ui.Animation{Duration: animateDuration(DurSnap), Ease: EaseSnap}))
							}
						}

						if collapsibleGroup {
							// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
							hdrBtn := ui.ButtonBase().Key(groupKey + "-title-btn").
								Label(g.Title).
								Style(ui.Style{Height: s.Px(ControlSM), Margin: s.Pad(
									0, Space2), Padding: s.Pad(

									0, Space2), Radius: RadiusSM, Align: s.Center, Gap: Space2}).
								Expanded(*groupExpanded).
								Transition(motionFeedback())
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if hdrBtn.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								hdrBtn.Background(ThemeOverlayHover())
							}
							focusRing(hdrBtn)
							hdrBtn.OnClick(func() {
								*groupExpanded = !*groupExpanded
							})
							hdrBtn.Children(func() {
								renderTitleContent(true, !*groupExpanded)
							})
						} else {
							ui.Row().Key(groupKey + "-title-row").
								Style(ui.Style{Width: s.Fill, Height: s.Px(
									ControlSM), Padding: s.Pad(

									0, Space4), Align: s.Center, Gap: Space2}).
								Children(func() {
									renderTitleContent(false, false)
								})
						}
					} else if g.HasErr {
						ui.Row().Key(groupKey + "-err-row").
							Style(ui.Style{Width: s.Fill, Padding: s.Pad(
								0, Space4)}).
							Children(func() {
								renderQuotaGroupError(g)
							})
					}

					if g.HasErr {
						return
					}

					renderGroupBody := func() {
						renderBar := func(win trayQuotaWindowModel, winKey string, projected bool, fixedWidth float32) {
							clamped := math.Max(0, math.Min(100, win.UsedPercent))
							ratio := float32(clamped / 100.0)

							bar := ui.Row().Key(winKey + "-bar").
								Style(ui.Style{Height: s.Px(quotaBarHeight), Radius: quotaBarRadius, Background: quotaBarTrackColor(), Overflow: s.Clip, Grow: 1, Width: s.Px(

									0), MinWidth: 24})
							if !win.hasElapsed {
								if reduceMotion() {
									bar.Jump("ratio", ratio)
								}
								ratio = bar.AnimateTo("ratio", ratio, ui.Animation{Duration: animateDuration(DurBase), Ease: ui.EaseOut})
							}
							bar.Children(func() {
								if !win.hasElapsed {
									if ratio > 0 {
										ui.Box().Key(winKey + "-fill").
											Style(ui.Style{Height: s.Fill, Width: s.Px(
												0), Grow: ratio, Radius: quotaBarRadius, Background: quotaLevelColor(win.UsedPercent)})
									}
									if ratio < 1 {
										ui.Box().Key(winKey + "-empty").
											Style(ui.Style{Width: s.Px(0), Grow: 1 - ratio})
									}
									return
								}
								width := bar.Bounds().W
								if width <= 0 {
									width = max(fixedWidth, ControlSM)
								}
								pixels := math.Max(1, float64(width-quotaMarkerWidth))
								used := math.Round(clamped/100*pixels) / pixels
								elapsed := math.Round(win.elapsedRatio*pixels) / pixels
								renderQuotaBar(winKey, used, elapsed, win.paceKnown, projected, quotaLevelColor(win.UsedPercent), keyPrefix+"pace-marker")
							})
						}

						renderStatusText := func(key, text string, tone quotaStatusTone) {
							ui.Row().Key(key).
								Style(ui.Style{Width: s.Px(statusColW), NoShrink: true, Justify: s.End, Align: s.Center}).
								Children(func() {
									if text == "" {
										return
									}
									st := ui.Text(text).
										Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: quotaStatusColor(tone), MaxLines: 1, Ellipsis: "…"})
									if tone != quotaStatusNormal {
										// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										st.FontWeight(500)
									}
								})
						}

						tableMode := selectable || g.MultiAccount
						if !tableMode && len(g.Accounts) == 1 {
							acc := g.Accounts[0]
							accKey := fmt.Sprintf("%s-a-0", groupKey)
							hasAnyStatus := false
							for _, w := range acc.Windows {
								if w.CompactStatus != "" {
									hasAnyStatus = true
									break
								}
							}
							for wIdx, win := range acc.Windows {
								winKey := fmt.Sprintf("%s-w-%d", accKey, wIdx)
								curWin := win
								row := ui.Row().Key(winKey).
									Style(ui.Style{Height: s.Px(RowHeight), Margin: s.Pad(
										0, Space2), Padding: s.Pad(

										0, Space2), Radius: RadiusSM, Align: s.Center, Gap: Space3}).Focusable().
									Transition(motionFeedback())
								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								rowActive := row.Hovered() || row.Focused()
								if rowActive {
									// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									row.Background(ThemeOverlayHover())
								}
								focusRing(row)
								if tip := quotaRowTooltipText(curWin.hoverLeft, curWin.hoverRight, curWin.HoverDetail); tip != "" {
									row.Tooltip(tip)
								}
								row.Children(func() {
									ui.Text(curWin.ShortLabel).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MinWidth: s.Px(

											32 * uiScaleFactor()), MaxLines: 1, NoShrink: true})

									if curWin.NoBar {
										ui.Spacer()
										content := ""
										switch {
										case curWin.Text:
											content = curWin.Display
										case curWin.BalanceText != "":
											content = curWin.BalanceText
										case curWin.Unlimited:
											content = locale.T("miscQuotaUnlimited")
										}
										if content != "" {
											// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
											ui.Text(content).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

													0)}).Shrink(1)

										}
										if hasAnyStatus {
											renderStatusText(winKey+"-status", curWin.CompactStatus, curWin.statusTone)
										}
										return
									}

									if curWin.Display != "" {
										// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										ui.Text(curWin.Display).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

												0)}).Shrink(1)

									}
									renderBar(curWin, winKey, rowActive, 0)
									renderQuotaPercent(winKey, curWin.UsedPercent, s.End)
									if hasAnyStatus {
										renderStatusText(winKey+"-status", curWin.CompactStatus, curWin.statusTone)
									}
								})
							}
						} else {
							cols := quotaGroupColumnsResolved(g)
							hasAnyStatus := false
							hasWarnOrDanger := false
							for _, acc := range g.Accounts {
								if acc.CompactStatus != "" {
									hasAnyStatus = true
								}
								if acc.statusTone != quotaStatusNormal {
									hasWarnOrDanger = true
								}
							}

							if len(cols) > 0 {
								statusHead := locale.T("miscQuotaColReset")
								if hasWarnOrDanger {
									statusHead = locale.T("miscQuotaColStatus")
								}
								ui.Row().Key(groupKey + "-col-head").
									Style(ui.Style{Width: s.Fill, Height: s.Px(
										ControlKbd), Padding: s.Pad(

										0, Space4), Align: s.Center, Gap: colGap}).
									Children(func() {
										ui.Text(locale.T("miscQuotaColAccount")).
											Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText(), Grow: 1, MinWidth: s.Px(

												0), MaxLines: 1})

										for ci, col := range cols {
											ui.Row().Key(fmt.Sprintf("%s-col-%d", groupKey, ci)).
												Style(ui.Style{Width: s.Px(winColW), NoShrink: true, Align: s.Center}).
												Children(func() {
													ui.Text(col.ShortLabel).
														Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText(), MaxLines: 1})
												})
										}

										if hasAnyStatus || len(cols) > 0 {
											ui.Row().Key(groupKey + "-col-status").
												Style(ui.Style{Width: s.Px(statusColW), NoShrink: true, Justify: s.End, Align: s.Center}).
												Children(func() {
													ui.Text(statusHead).
														Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText(), MaxLines: 1})
												})
										}
									})
							}

							for aIdx, acc := range g.Accounts {
								accKey := fmt.Sprintf("%s-a-%d", groupKey, aIdx)
								curAcc := acc

								renderDot := func() {
									dotColor := ThemeOverlay(0.18)
									switch {
									case curAcc.IsActive:
										dotColor = ThemeAccent()
									case curAcc.IsRecent:
										dotColor = ThemeSecondaryText()
									case curAcc.statusTone == quotaStatusDanger:
										dotColor = ThemeDanger()
									}
									ui.Box().Key(accKey + "-dot").
										Style(ui.Style{Width: s.Px(Space2), Height: s.Px(Space2), Radius: RadiusPill, Background: dotColor, NoShrink: true})
								}

								accDisabled := selectable && opts.AccountDisabled != nil && opts.AccountDisabled(curAcc.Account)
								accSelected := selectable && opts.SelectedAccount != "" && curAcc.Account == opts.SelectedAccount

								cells, extra := quotaRowAllocateColumns(curAcc.Windows, cols)

								var rowEl ui.Element
								var rowActive bool
								if selectable {
									btn := ui.ButtonBase().Key(accKey + "-btn").
										Label(curAcc.DisplayName).
										Style(ui.Style{Height: s.Px(RowHeight), Margin: s.Pad(
											0, Space2), Padding: s.Pad(

											0, Space2), Radius: RadiusSM, Align: s.Center, Gap: colGap}).
										Checked(accSelected).
										Disabled(accDisabled).
										Transition(motionFeedback())
									// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
									rowActive = (!accDisabled && btn.Hovered()) || btn.Focused()
									switch {
									case accDisabled:
										// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										btn.Opacity(0.55)
									case accSelected && rowActive:
										// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										btn.Background(ThemeAccentSubtle()).Border(Hairline, ThemeAccent().Alpha(0.32))
									case accSelected:
										// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										btn.Background(ThemeAccentSubtle().Alpha(0.75)).Border(Hairline, ThemeAccent().Alpha(0.32))
									case rowActive:
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										btn.Background(ThemeOverlayHover())
									}
									if !accDisabled {
										focusRing(btn)
										btn.OnClick(func() {
											opts.OnSelectAccount(curAcc.Account)
										})
									}
									rowEl = btn
								} else {
									row := ui.Row().Key(accKey + "-row").
										Style(ui.Style{Height: s.Px(RowHeight), Margin: s.Pad(
											0, Space2), Padding: s.Pad(

											0, Space2), Radius: RadiusSM, Align: s.Center, Gap: colGap}).Focusable().
										Transition(motionFeedback())
									// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
									rowActive = row.Hovered() || row.Focused()
									if rowActive {
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										row.Background(ThemeOverlayHover())
									}
									focusRing(row)
									rowEl = row
								}
								if tip := quotaRowTooltipText(curAcc.hoverLeft, curAcc.hoverRight, curAcc.HoverDetail); tip != "" {
									rowEl.Tooltip(tip)
								}

								rowEl.Children(func() {
									ui.Row().Key(accKey + "-acc-cell").
										Style(ui.Style{Grow: 1, MinWidth: s.Px(
											0), Align: s.Center, Gap: Space2}).
										Children(func() {
											if selectable {
												renderQuotaRadioRing(accKey+"-radio", accSelected, accDisabled, rowActive)
											} else {
												renderDot()
											}

											// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
											ui.Text(curAcc.DisplayName).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

													0)}).Shrink(1)

											if selectable && opts.SelectedAccount == "" && curAcc.IsActive {
												renderQuotaActiveBadge(accKey + "-active-badge")
											} else if !selectable && g.MultiAccount && curAcc.Plan != "" {
												ui.Text(curAcc.Plan).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
											}
										})

									barFallbackW := max(winColW-pctW-Space1, 24)
									for ci := range cols {
										cellKey := fmt.Sprintf("%s-c-%d", accKey, ci)
										cell := cells[ci]
										ui.Row().Key(cellKey).
											Style(ui.Style{Width: s.Px(winColW), NoShrink: true, Align: s.Center, Gap: Space1}).
											Children(func() {
												if cell.win == nil {
													ui.Row().Key(cellKey + "-dash").
														Style(ui.Style{Width: s.Fill, Justify: s.Center}).
														Children(func() {
															ui.Text("—").
																Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
														})
													return
												}
												if cell.inlineTag {
													ui.Text(cell.win.ShortLabel).
														Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
												}
												renderBar(*cell.win, cellKey, rowActive, barFallbackW)
												renderQuotaPercent(cellKey, cell.win.UsedPercent, s.Start)
											})
									}

									if hasAnyStatus || len(cols) > 0 {
										renderStatusText(accKey+"-status", curAcc.CompactStatus, curAcc.statusTone)
									}
								})

								for exIdx, ex := range extra {
									exKey := fmt.Sprintf("%s-ex-%d", accKey, exIdx)
									curEx := ex
									ui.Row().Key(exKey).
										Style(ui.Style{Height: s.Px(ControlSM), Margin: s.Pad(
											0, Space2), Padding: s.Pad(

											0, Space2, 0, Space6), Align: s.Center, Gap: Space2}).
										Children(func() {
											if curEx.ShortLabel != "" {
												ui.Text(curEx.ShortLabel).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
											}
											if curEx.NoBar {
												ui.Spacer()
												content := ""
												switch {
												case curEx.Text:
													content = curEx.Display
												case curEx.BalanceText != "":
													content = curEx.BalanceText
												case curEx.Unlimited:
													content = locale.T("miscQuotaUnlimited")
												}
												if content != "" {
													// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
													ui.Text(content).
														Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

															0)}).Shrink(1)

												}
												return
											}
											if curEx.Display != "" {
												// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
												ui.Text(curEx.Display).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

														0)}).Shrink(1)

											}
											renderBar(curEx, exKey, rowActive, 0)
											renderQuotaPercent(exKey, curEx.UsedPercent, s.Start)
										})
								}
							}
						}

						if len(g.NoReadings) > 0 {
							discLabel := locale.T("miscQuotaNoReadings", "count", len(g.NoReadings))
							ui.Column().Key(groupKey + "-disclosure").
								Style(ui.Style{Width: s.Fill, Padding: s.Pad(
									Space0, Space4, 0, Space4), Gap: Space1}).
								Children(func() {
									discBtn := ui.ButtonBase().Key(groupKey + "-no-readings-btn").
										Label(discLabel).
										Style(ui.Style{AlignSelf: s.Start, Padding: s.Pad(
											Space0, Space2), Radius: RadiusXS, Align: s.Center, Gap: Space1}).
										Expanded(*noReadingsOpen).
										Transition(motionFeedback())
									// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
									if discBtn.Hovered() {
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										discBtn.Background(ThemeOverlayHover())
									}
									focusRing(discBtn)
									discBtn.OnClick(func() {
										*noReadingsOpen = !*noReadingsOpen
									})
									discBtn.Children(func() {
										arrow := ui.Icon(IconChevronRight()).Key(groupKey + "-nr-arrow").
											Style(ui.Style{Width: 12, Height: 12, TextColor: ThemeTertiaryText(), NoShrink: true})
										arrowAngle := float32(0)
										if *noReadingsOpen {
											arrowAngle = 90
										}
										if reduceMotion() {
											arrow.Jump(groupKey+"-nr-arrow", arrowAngle)
										}
										arrow.Rotate(arrow.AnimateTo(groupKey+"-nr-arrow", arrowAngle, ui.Animation{Duration: animateDuration(DurSnap), Ease: EaseSnap}))
										ui.Text(discLabel).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
									})

									motionUnfoldBody(groupKey+"-no-readings-body", *noReadingsOpen, func() {
										ui.Column().Key(groupKey + "-nr-list").
											Style(ui.Style{Width: s.Fill, Padding: s.Pad(
												Space1, Space2), Radius: RadiusSM, Background: ThemeOverlayHover(), Gap: 2}).
											Children(func() {
												for nrIdx, item := range g.NoReadings {
													name := item.Label
													if g.MultiAccount && item.Account != "" {
														if name != "" {
															name = item.Account + " · " + name
														} else {
															name = item.Account
														}
													}
													ui.Row().Key(fmt.Sprintf("%s-nr-%d", groupKey, nrIdx)).
														Style(ui.Style{Width: s.Fill, Height: s.Px(
															ControlXS), Align: s.Center, Gap: Space2}).
														Children(func() {
															// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
															ui.Text(name).
																Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

																	0)}).Shrink(1)

															ui.Spacer()
															ui.Text(item.Value).
																Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
														})
												}
											})
									})
								})
						}
					}

					if collapsibleGroup {
						motionUnfoldBody(groupKey+"-body", *groupExpanded, renderGroupBody)
					} else {
						renderGroupBody()
					}
				})
			}
		})
}
