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
	w, _ := cachedMeasureText(0, ui.Span{Text: "100%", Style: ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, FontFeatures: "tnum"}})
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
		w, _ := cachedMeasureText(0, ui.Span{Text: sample, Style: ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, FontFeatures: "tnum"}})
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
			rollingNumber(winKey+"-number", func() int { return pct })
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
func renderQuotaRadioRing(key string, selected, disabled bool, rowHovered func() bool) {
	ring := ui.Box().Key(key).
		Style(func() ui.Style {
			borderColor := ThemeBorder()
			bgColor := s.Transparent
			switch {
			case disabled:
				borderColor = ThemeHairline()
				bgColor = ThemeOverlayHover()
			case selected:
				borderColor = ThemeAccent()
				bgColor = ThemeAccent()
			case rowHovered():
				borderColor = ThemeAccent()
			}
			return ui.Style{
				Width: s.Px(IconSM), Height: s.Px(IconSM), Radius: RadiusPill,
				BorderWidth: 1.5, BorderColor: borderColor, Background: bgColor,
				Align: s.Center, Justify: s.Center, NoShrink: true,
			}.With(motionFeedback())
		})

	dotTarget := float32(0)
	if selected {
		dotTarget = 1
	}
	dotScale := motionAnimateTo(func() float32 { return dotTarget }, DurFast, EaseOut)
	ring.Children(func() {
		ui.Show(func() bool { return dotScale.Get() > 0 }, func() {
			ui.Box().Key(key + "-dot").
				Style(func() ui.Style {
					sc := dotScale.Get()
					return ui.Style{
						Width: 6, Height: 6, Radius: RadiusPill,
						Background: ThemeOnAccent(), Opacity: s.Frac(sc),
						Pose: s.Pose{Scale: sc},
					}
				})
		})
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
			for gIdx, g := range groups {
				g := g
				groupKey := fmt.Sprintf("%sg-%d", keyPrefix, gIdx)
				if gIdx > 0 {
					ui.Row().Key(groupKey + "-divider-wrap").
						Style(ui.Style{Width: s.Fill, Padding: s.Pad(0, Space4)}).
						Children(func() {
							ui.Row().Key(groupKey + "-divider").
								Style(ui.Style{Width: s.Fill, Height: s.Px(Hairline), Background: ThemeDivider()})
						})
				}

				groupCol := ui.Column().Key(groupKey).
					Style(ui.Style{Width: s.Fill, Gap: Space1})
				groupExpanded := ui.NewSignal(true)
				noReadingsOpen := ui.NewSignal(false)
				collapsibleGroup := quotaGroupTitleVisible(len(groups), opts) && !g.HasErr && len(groups) > 1

				groupCol.Children(func() {
					if quotaGroupTitleVisible(len(groups), opts) {
						renderTitleContent := func(showChevron bool) {
							ui.Box().Key(groupKey + "-icon-box").
								Style(ui.Style{Width: s.Px(IconMD), Height: s.Px(IconMD), Align: s.Center, Justify: s.Center, NoShrink: true}).
								Children(func() {
									renderProviderIconColor(g.IconID, IconMD, ThemeSecondaryText())
								})

							ui.Text(g.Title).
								Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: s.Bold, TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})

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
								if summary := quotaGroupSummaryMaxText(g); summary != "" {
									ui.Show(func() bool { return !groupExpanded.Get() }, func() {
										ui.Text(summary).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
									})
								}
								chevronAngle := motionAnimateTo(func() float32 {
									if !groupExpanded.Get() {
										return -90
									}
									return 0
								}, DurSnap, EaseSnap)
								ui.Icon(IconChevronDown()).Key(groupKey + "-chevron").
									Style(func() ui.Style {
										return ui.Style{
											Width: s.Px(IconSM), Height: s.Px(IconSM),
											TextColor: ThemeTertiaryText(), NoShrink: true,
											Pose: s.Pose{Rotate: chevronAngle.Get()},
										}
									})
							}
						}

						if collapsibleGroup {
							hdrHovered := ui.NewSignal(false)
							hdrBtn := ui.ButtonBase().Key(groupKey + "-title-btn").
								Label(g.Title).
								Style(func() ui.Style {
									st := ui.Style{
										Height: s.Px(ControlSM), Margin: s.Pad(0, Space2),
										Padding: s.Pad(0, Space2), Radius: RadiusSM,
										Align: s.Center, Gap: Space2,
									}.With(motionFeedback())
									if hdrHovered.Get() {
										st.Background = ThemeOverlayHover()
									}
									return st
								}).
								Expanded(groupExpanded.Get).
								OnHover(hdrHovered.Set)
							focusRing(hdrBtn)
							hdrBtn.OnClick(func() {
								groupExpanded.Update(func(v bool) bool { return !v })
							})
							hdrBtn.Children(func() {
								renderTitleContent(true)
							})
						} else {
							ui.Row().Key(groupKey + "-title-row").
								Style(ui.Style{Width: s.Fill, Height: s.Px(ControlSM), Padding: s.Pad(0, Space4), Align: s.Center, Gap: Space2}).
								Children(func() {
									renderTitleContent(false)
								})
						}
					} else if g.HasErr {
						ui.Row().Key(groupKey + "-err-row").
							Style(ui.Style{Width: s.Fill, Padding: s.Pad(0, Space4)}).
							Children(func() {
								renderQuotaGroupError(g)
							})
					}

					if g.HasErr {
						return
					}

					renderGroupBody := func() {
						renderBar := func(win trayQuotaWindowModel, winKey string, projected func() bool, fixedWidth float32) {
							clamped := math.Max(0, math.Min(100, win.UsedPercent))
							ratio := float32(clamped / 100.0)

							bar := ui.Row().Key(winKey + "-bar").
								Style(ui.Style{Height: s.Px(quotaBarHeight), Radius: quotaBarRadius, Background: quotaBarTrackColor(), Overflow: s.Clip, Grow: 1, Width: s.Px(0), MinWidth: 24})
							bar.Children(func() {
								if !win.hasElapsed {
									ratioAnim := motionAnimateTo(func() float32 { return ratio }, DurBase, ui.EaseOut)
									ui.Show(func() bool { return ratioAnim.Get() > 0 }, func() {
										ui.Box().Key(winKey + "-fill").
											Style(func() ui.Style {
												return ui.Style{Height: s.Fill, Width: s.Px(0), Grow: ratioAnim.Get(), Radius: quotaBarRadius, Background: quotaLevelColor(win.UsedPercent)}
											})
									})
									ui.Show(func() bool { return ratioAnim.Get() < 1 }, func() {
										ui.Box().Key(winKey + "-empty").
											Style(func() ui.Style {
												return ui.Style{Width: s.Px(0), Grow: 1 - ratioAnim.Get()}
											})
									})
									return
								}
								renderQuotaBar(winKey, func() quotaBarProps {
									width := bar.LayoutBounds().W
									if width <= 0 {
										width = max(fixedWidth, ControlSM)
									}
									pixels := math.Max(1, float64(width-quotaMarkerWidth))
									return quotaBarProps{
										Used:      math.Round(clamped/100*pixels) / pixels,
										Elapsed:   math.Round(win.elapsedRatio*pixels) / pixels,
										PaceKnown: win.paceKnown,
										Projected: projected(),
										Fill:      quotaLevelColor(win.UsedPercent),
									}
								}, keyPrefix+"pace-marker")
							})
						}

						renderStatusText := func(key, text string, tone quotaStatusTone) {
							ui.Row().Key(key).
								Style(ui.Style{Width: s.Px(statusColW), NoShrink: true, Justify: s.End, Align: s.Center}).
								Children(func() {
									if text == "" {
										return
									}
									txtStyle := ui.Style{FontSize: uiFont(TypeCaption), TextColor: quotaStatusColor(tone), MaxLines: 1, Ellipsis: "…"}
									if tone != quotaStatusNormal {
										txtStyle.FontWeight = 500
									}
									ui.Text(text).Style(txtStyle)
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
								rowHovered := ui.NewSignal(false)
								rowFocused := ui.NewSignal(false)
								rowActive := func() bool { return rowHovered.Get() || rowFocused.Get() }
								row := ui.Row().Key(winKey).
									Style(func() ui.Style {
										st := ui.Style{
											Height: s.Px(RowHeight), Margin: s.Pad(0, Space2),
											Padding: s.Pad(0, Space2), Radius: RadiusSM,
											Align: s.Center, Gap: Space3,
										}.With(motionFeedback())
										if rowActive() {
											st.Background = ThemeOverlayHover()
										}
										return st
									}).Focusable().
									OnHover(rowHovered.Set).
									OnFocus(rowFocused.Set)
								focusRing(row)
								if tip := quotaRowTooltipText(curWin.hoverLeft, curWin.hoverRight, curWin.HoverDetail); tip != "" {
									row.Tooltip(tip)
								}
								row.Children(func() {
									ui.Text(curWin.ShortLabel).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MinWidth: s.Px(32 * uiScaleFactor()), MaxLines: 1, NoShrink: true})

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
											ui.Text(content).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})
										}
										if hasAnyStatus {
											renderStatusText(winKey+"-status", curWin.CompactStatus, curWin.statusTone)
										}
										return
									}

									if curWin.Display != "" {
										ui.Text(curWin.Display).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})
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
									Style(ui.Style{Width: s.Fill, Height: s.Px(ControlKbd), Padding: s.Pad(0, Space4), Align: s.Center, Gap: colGap}).
									Children(func() {
										ui.Text(locale.T("miscQuotaColAccount")).
											Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText(), Grow: 1, MinWidth: s.Px(0), MaxLines: 1})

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

								rowHovered := ui.NewSignal(false)
								rowFocused := ui.NewSignal(false)
								var rowEl ui.Element
								var rowActive func() bool
								if selectable {
									rowActive = func() bool { return (!accDisabled && rowHovered.Get()) || rowFocused.Get() }
									btn := ui.ButtonBase().Key(accKey + "-btn").
										Label(curAcc.DisplayName).
										Style(func() ui.Style {
											st := ui.Style{
												Height: s.Px(RowHeight), Margin: s.Pad(0, Space2),
												Padding: s.Pad(0, Space2), Radius: RadiusSM,
												Align: s.Center, Gap: colGap,
											}.With(motionFeedback())
											active := rowActive()
											switch {
											case accDisabled:
												st.Opacity = s.Frac(0.55)
											case accSelected && active:
												st.Background = ThemeAccentSubtle()
												st.BorderWidth = Hairline
												st.BorderColor = ThemeAccent().Alpha(0.32)
											case accSelected:
												st.Background = ThemeAccentSubtle().Alpha(0.75)
												st.BorderWidth = Hairline
												st.BorderColor = ThemeAccent().Alpha(0.32)
											case active:
												st.Background = ThemeOverlayHover()
											}
											return st
										}).
										Checked(accSelected).
										Disabled(accDisabled).
										OnHover(rowHovered.Set).
										OnFocus(rowFocused.Set)
									if !accDisabled {
										focusRing(btn)
										btn.OnClick(func() {
											opts.OnSelectAccount(curAcc.Account)
										})
									}
									rowEl = btn
								} else {
									rowActive = func() bool { return rowHovered.Get() || rowFocused.Get() }
									row := ui.Row().Key(accKey + "-row").
										Style(func() ui.Style {
											st := ui.Style{
												Height: s.Px(RowHeight), Margin: s.Pad(0, Space2),
												Padding: s.Pad(0, Space2), Radius: RadiusSM,
												Align: s.Center, Gap: colGap,
											}.With(motionFeedback())
											if rowActive() {
												st.Background = ThemeOverlayHover()
											}
											return st
										}).Focusable().
										OnHover(rowHovered.Set).
										OnFocus(rowFocused.Set)
									focusRing(row)
									rowEl = row
								}
								if tip := quotaRowTooltipText(curAcc.hoverLeft, curAcc.hoverRight, curAcc.HoverDetail); tip != "" {
									rowEl.Tooltip(tip)
								}

								rowEl.Children(func() {
									ui.Row().Key(accKey + "-acc-cell").
										Style(ui.Style{Grow: 1, MinWidth: s.Px(0), Align: s.Center, Gap: Space2}).
										Children(func() {
											if selectable {
												renderQuotaRadioRing(accKey+"-radio", accSelected, accDisabled, rowActive)
											} else {
												renderDot()
											}

											ui.Text(curAcc.DisplayName).
												Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})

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
										Style(ui.Style{Height: s.Px(ControlSM), Margin: s.Pad(0, Space2), Padding: s.Pad(0, Space2, 0, Space6), Align: s.Center, Gap: Space2}).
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
													ui.Text(content).
														Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})
												}
												return
											}
											if curEx.Display != "" {
												ui.Text(curEx.Display).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})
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
								Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space0, Space4, 0, Space4), Gap: Space1}).
								Children(func() {
									discHovered := ui.NewSignal(false)
									discBtn := ui.ButtonBase().Key(groupKey + "-no-readings-btn").
										Label(discLabel).
										Style(func() ui.Style {
											st := ui.Style{AlignSelf: s.Start, Padding: s.Pad(Space0, Space2), Radius: RadiusXS, Align: s.Center, Gap: Space1}.With(motionFeedback())
											if discHovered.Get() {
												st.Background = ThemeOverlayHover()
											}
											return st
										}).
										Expanded(noReadingsOpen.Get).
										OnHover(discHovered.Set)
									focusRing(discBtn)
									discBtn.OnClick(func() {
										noReadingsOpen.Update(func(v bool) bool { return !v })
									})
									discBtn.Children(func() {
										arrowAngle := motionAnimateTo(func() float32 {
											if noReadingsOpen.Get() {
												return 90
											}
											return 0
										}, DurSnap, EaseSnap)
										ui.Icon(IconChevronRight()).Key(groupKey + "-nr-arrow").
											Style(func() ui.Style {
												return ui.Style{
													Width: 12, Height: 12,
													TextColor: ThemeTertiaryText(), NoShrink: true,
													Pose: s.Pose{Rotate: arrowAngle.Get()},
												}
											})
										ui.Text(discLabel).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
									})

									motionUnfoldBody(groupKey+"-no-readings-body", noReadingsOpen.Get, func() {
										ui.Column().Key(groupKey + "-nr-list").
											Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space1, Space2), Radius: RadiusSM, Background: ThemeOverlayHover(), Gap: 2}).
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
														Style(ui.Style{Width: s.Fill, Height: s.Px(ControlXS), Align: s.Center, Gap: Space2}).
														Children(func() {
															ui.Text(name).
																Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(0)})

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
						motionUnfoldBody(groupKey+"-body", groupExpanded.Get, renderGroupBody)
					} else {
						renderGroupBody()
					}
				})
			}
		})
}
