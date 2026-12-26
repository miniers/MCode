package mcodeui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/quotaview"
)

const quotaRowActionIconSize float32 = 12

type quotaGroupListOptions struct {
	HideSingleGroupTitle bool
	SelectedAccount      string
	OnSelectAccount      func(account string)
	AccountDisabled      func(account string) bool
	expansions           map[string]quotaGroupExpansion
}

type quotaGroupExpansion struct {
	expanded   *ui.Signal[bool]
	noReadings *ui.Signal[bool]
}

func quotaAccountRefreshText(state string) string {
	switch state {
	case accounts.QuotaRefreshWaiting:
		return locale.T("miscQuotaAccountWaiting")
	case accounts.QuotaRefreshRunning:
		return locale.T("miscQuotaAccountRunning")
	case accounts.QuotaRefreshFailed:
		return locale.T("miscQuotaAccountFailed")
	default:
		return ""
	}
}

func quotaGroupTitleVisible(groupCount int, opts quotaGroupListOptions) bool {
	return !opts.HideSingleGroupTitle || groupCount != 1
}

// quotaPercentWidth 按当前字体测量「100%」宽度并留出余量，确保不同字号与缩放下都能完整显示且按列对齐。
func quotaPercentWidth() float32 {
	return quotaPercentWidthFor(themeContext())
}

func quotaPercentWidthFor(c *ui.Context) float32 {
	w, _ := cachedMeasureTextWith(c, 0, ui.Span{Text: "100%", Style: s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(600), s.FontFeatures("tnum"))})
	w = float32(math.Ceil(float64(w))) + Space1
	minW := 36 * uiScaleFactor()
	if w < minW {
		return minW
	}
	return w
}

// quotaStatusColWidth 按当前字体测量右列紧凑状态词宽度，确保多行与不同缩放下右对齐不截断。
func quotaStatusColWidth(c *ui.Context) float32 {
	var maxW float32
	for _, sample := range []string{
		locale.T("miscQuotaWidthSampleDate"), locale.T("miscQuotaWidthSampleDur"), locale.T("miscQuotaWidthSampleEarly"),
		quotaAccountRefreshText(accounts.QuotaRefreshWaiting), quotaAccountRefreshText(accounts.QuotaRefreshRunning), quotaAccountRefreshText(accounts.QuotaRefreshFailed),
	} {
		w, _ := cachedMeasureTextWith(c, 0, ui.Span{Text: sample, Style: s.Of(s.FontSize(uiFont(TypeCaption)), s.FontWeight(500), s.FontFeatures("tnum"))})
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
func quotaStatusColor(tone quotaview.Tone) s.Color {
	switch tone {
	case quotaview.ToneDanger:
		return s.Palette.Danger
	case quotaview.ToneWarn:
		return s.Palette.Warning
	default:
		return ThemeTertiaryText()
	}
}

// renderQuotaPercent 按指定水平对齐方式渲染等宽数字百分比，供表格列与单账号行共用。
func renderQuotaPercent(winKey string, usedPercent float64, justify s.Alignment) {
	c := ui.Current()
	pct := int(math.Round(usedPercent))
	ui.Row().Key(winKey+"-percent").
		Label(fmt.Sprintf("%d%%", pct)).
		Style(s.MinWidth(func() float32 { return quotaPercentWidthFor(c) }), s.NoShrink(true), s.Justify(justify), s.Align(s.Center), s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(600), s.FontFeatures("tnum"), s.TextColor(func() s.Color { return quotaPercentColor(usedPercent) })).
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
		Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger), s.SingleLine(true)).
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
	ringAttrs := []s.Attr{
		s.Width(IconSM), s.Height(IconSM), s.Radius(RadiusPill),
		s.BorderWidth(1.5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), motionFeedback(),
	}
	switch {
	case disabled:
		ringAttrs = append(ringAttrs, s.BorderColor(ThemeHairline), s.Background(ThemeOverlayHover))
	case selected:
		ringAttrs = append(ringAttrs, s.BorderColor(s.Palette.Accent), s.Background(s.Palette.Accent))
	default:
		ringAttrs = append(ringAttrs, s.Background(s.Transparent), s.BorderColor(func() s.Color {
			if rowHovered() {
				return ThemeAccent()
			}
			return ThemeBorder()
		}))
	}
	ring := ui.Box().Key(key).Style(ringAttrs...)

	dotTarget := float32(0)
	if selected {
		dotTarget = 1
	}
	dotScale := motionAnimateTo(func() float32 { return dotTarget }, DurFast, EaseOut)
	ring.Children(func() {
		ui.Show(func() bool { return dotScale.Get() > 0 }, func() {
			ui.Box().Key(key+"-dot").
				Style(
					s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill),
					s.Background(s.Palette.AccentText),
					ui.LiveOpacity(dotScale.Get),
					ui.LivePose(func() s.Transform {
						sc := dotScale.Get()
						return s.Transform{Scale: sc}
					}),
				)
		})
	})
}

// renderQuotaActiveBadge 渲染自动选号模式下当前在用账号的「在用」微标。
func renderQuotaActiveBadge(key string) {
	ui.Row().Key(key).
		Style(s.Height(Space5), s.Padding(0, Space2), s.Radius(RadiusPill), s.Background(s.Palette.Selection), s.Align(s.Center), s.Gap(3), s.NoShrink(true)).
		Children(func() {
			ui.Box().Key(key+"-dot").
				Style(s.Width(Space1), s.Height(Space1), s.Radius(RadiusPill), s.Background(s.Palette.Accent))
			ui.Text(locale.T("miscQuotaActiveBadge")).
				Style(s.FontSize(uiFontBind(TypeMicro)), s.FontWeight(500), s.TextColor(s.Palette.Accent), s.SingleLine(true))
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
	c := ui.Current()
	selectable := opts.OnSelectAccount != nil
	pctW := func() float32 { return quotaPercentWidthFor(c) }
	winColW := func() float32 {
		return max(92*uiScaleFactor(), pctW()+Space1+36*uiScaleFactor())
	}
	statusColW := func() float32 { return quotaStatusColWidth(c) }
	const colGap = Space3

	ui.Column().Key(keyPrefix+"list").
		Style(s.Width(s.Fill), s.Gap(Space3)).
		Children(func() {
			for gIdx, g := range groups {
				g := g
				groupKey := fmt.Sprintf("%sg-%d", keyPrefix, gIdx)
				if gIdx > 0 {
					ui.Row().Key(groupKey+"-divider-wrap").
						Style(s.Width(s.Fill), s.Padding(0, Space4)).
						Children(func() {
							ui.Row().Key(groupKey+"-divider").
								Style(s.Width(s.Fill), s.Height(Hairline), s.Background(s.Palette.BorderStrong))
						})
				}

				groupCol := ui.Column().Key(groupKey).
					Style(s.Width(s.Fill), s.Gap(Space1))
				expansion := opts.expansions[g.Provider]
				if expansion.expanded == nil {
					expansion = quotaGroupExpansion{ui.NewSignal(true), ui.NewSignal(false)}
					if opts.expansions != nil {
						opts.expansions[g.Provider] = expansion
					}
				}
				groupExpanded, noReadingsOpen := expansion.expanded, expansion.noReadings
				collapsibleGroup := quotaGroupTitleVisible(len(groups), opts) && !g.HasErr && len(groups) > 1

				groupCol.Children(func() {
					if quotaGroupTitleVisible(len(groups), opts) {
						renderTitleContent := func(showChevron bool) {
							ui.Box().Key(groupKey+"-icon-box").
								Style(s.Width(IconMD), s.Height(IconMD), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
								Children(func() {
									renderProviderIconColor(g.IconID, IconMD, ThemeSecondaryText)
								})

							ui.Text(g.Title).
								Style(s.FontSize(uiFontBind(TypeBody)), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))

							if !g.HasErr && g.Plan != "" {
								ui.Text("· "+g.Plan).
									Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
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
											Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
									})
								}
								chevronAngle := motionAnimateTo(func() float32 {
									if !groupExpanded.Get() {
										return -90
									}
									return 0
								}, DurSnap, EaseSnap)
								ui.Icon(IconChevronDown()).Key(groupKey+"-chevron").
									Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(ThemeTertiaryText), s.NoShrink(true), s.Rotate(func() float32 { return float32(chevronAngle.Get()) }))
							}
						}

						if collapsibleGroup {
							hdrBtn := ui.ButtonBase().Key(groupKey+"-title-btn").
								Label(g.Title).
								Style(
									s.Height(ControlSM), s.Margin(0, Space2),
									s.Padding(0, Space2), s.Radius(RadiusSM),
									s.Align(s.Center), s.Gap(Space2), motionFeedback(),
									s.Hover(s.Background(s.Palette.Text.Alpha(0.05))),
								).
								Expanded(groupExpanded.Get)
							focusRing(hdrBtn)
							hdrBtn.OnClick(func() {
								groupExpanded.Update(func(v bool) bool { return !v })
							})
							hdrBtn.Children(func() {
								renderTitleContent(true)
							})
						} else {
							ui.Row().Key(groupKey+"-title-row").
								Style(s.Width(s.Fill), s.Height(ControlSM), s.Padding(0, Space4), s.Align(s.Center), s.Gap(Space2)).
								Children(func() {
									renderTitleContent(false)
								})
						}
					} else if g.HasErr {
						ui.Row().Key(groupKey+"-err-row").
							Style(s.Width(s.Fill), s.Padding(0, Space4)).
							Children(func() {
								renderQuotaGroupError(g)
							})
					}

					if g.HasErr {
						return
					}

					renderGroupBody := func() {
						renderBar := func(win trayQuotaWindowModel, winKey string, projected func() bool, fixedWidthFn func() float32) {
							clamped := math.Max(0, math.Min(100, win.UsedPercent))
							ratio := float32(clamped / 100.0)

							bar := ui.Row().Key(winKey+"-bar").
								Style(s.Height(quotaBarHeight), s.Radius(quotaBarRadius), s.Background(quotaBarTrackColor()), s.Overflow(s.Clip), s.Grow(1), s.Width(0), s.MinWidth(24))
							bar.Children(func() {
								if !win.hasElapsed {
									ratioAnim := motionAnimateTo(func() float32 { return ratio }, DurBase, ui.EaseOut)
									ui.Show(func() bool { return ratioAnim.Get() > 0 }, func() {
										ui.Box().Key(winKey+"-fill").
											Style(s.Height(s.Fill), s.Width(0), s.Grow(func() float32 { return float32(ratioAnim.Get()) }), s.Radius(quotaBarRadius), s.Background(func() s.Color { return quotaLevelColor(win.UsedPercent) }))
									})
									ui.Show(func() bool { return ratioAnim.Get() < 1 }, func() {
										ui.Box().Key(winKey+"-empty").
											Style(s.Width(0), s.Grow(func() float32 { return float32(1 - ratioAnim.Get()) }))
									})
									return
								}
								renderQuotaBar(winKey, func() quotaBarProps {
									width := bar.LayoutBounds().W
									if width <= 0 {
										var fixedWidth float32
										if fixedWidthFn != nil {
											fixedWidth = fixedWidthFn()
										}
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

						renderStatusText := func(key, text string, tone quotaview.Tone) {
							ui.Row().Key(key).
								Style(s.Width(statusColW), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center)).
								Children(func() {
									if text == "" {
										return
									}
									txtStyle := s.Of(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(func() s.Color { return quotaStatusColor(tone) }), s.SingleLine(true), s.Ellipsis("…"))
									if tone != quotaview.ToneNormal {
										txtStyle = s.Of(txtStyle, s.FontWeight(500))
									}
									ui.Text(text).Style(txtStyle)
								})
						}

						tableMode := selectable || g.MultiAccount
						if !tableMode && len(g.Accounts) == 1 {
							acc := g.Accounts[0]
							accKey := fmt.Sprintf("%s-a-0", groupKey)
							refreshText := quotaAccountRefreshText(acc.RefreshState)
							hasAnyStatus := refreshText != ""
							for _, w := range acc.Windows {
								if w.CompactStatus != "" {
									hasAnyStatus = true
									break
								}
							}
							for wIdx, win := range acc.Windows {
								winKey := fmt.Sprintf("%s-w-%d", accKey, wIdx)
								curWin := win
								if wIdx == 0 && refreshText != "" {
									curWin.CompactStatus = refreshText
									curWin.statusTone = quotaview.ToneNormal
								}
								rowHovered := ui.NewSignal(false)
								rowFocused := ui.NewSignal(false)
								rowActive := func() bool { return rowHovered.Get() || rowFocused.Get() }
								row := ui.Row().Key(winKey).
									Style(
										s.Height(RowHeight), s.Margin(0, Space2),
										s.Padding(0, Space2), s.Radius(RadiusSM),
										s.Align(s.Center), s.Gap(Space3), motionFeedback(),
										s.Hover(s.Background(s.Palette.Text.Alpha(0.05))),
										s.Focused(s.Background(s.Palette.Text.Alpha(0.05))),
									).Focusable().
									OnHover(rowHovered.Set).
									OnFocus(rowFocused.Set)
								focusRing(row)
								if tip := quotaRowTooltipText(curWin.hoverLeft, curWin.hoverRight, curWin.HoverDetail); tip != "" {
									row.Tooltip(tip)
								}
								row.Children(func() {
									ui.Text(curWin.ShortLabel).
										Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.MinWidth(func() float32 { return 32 * uiScaleFactor() }), s.SingleLine(true), s.NoShrink(true))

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
												Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
										}
										if hasAnyStatus {
											renderStatusText(winKey+"-status", curWin.CompactStatus, curWin.statusTone)
										}
										return
									}

									if curWin.Display != "" {
										ui.Text(curWin.Display).
											Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
									}
									renderBar(curWin, winKey, rowActive, nil)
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
								if quotaAccountRefreshText(acc.RefreshState) != "" {
									hasAnyStatus = true
									hasWarnOrDanger = true
								}
								if acc.CompactStatus != "" {
									hasAnyStatus = true
								}
								if acc.statusTone != quotaview.ToneNormal {
									hasWarnOrDanger = true
								}
							}

							if len(cols) > 0 {
								statusHead := locale.T("miscQuotaColReset")
								if hasWarnOrDanger {
									statusHead = locale.T("miscQuotaColStatus")
								}
								ui.Row().Key(groupKey+"-col-head").
									Style(s.Width(s.Fill), s.Height(ControlKbd), s.Padding(0, Space4), s.Align(s.Center), s.Gap(colGap)).
									Children(func() {
										ui.Text(locale.T("miscQuotaColAccount")).
											Style(s.FontSize(uiFontBind(TypeCaption)), s.FontWeight(500), s.TextColor(ThemeTertiaryText), s.Grow(1), s.MinWidth(0), s.SingleLine(true))

										for ci, col := range cols {
											ui.Row().Key(fmt.Sprintf("%s-col-%d", groupKey, ci)).
												Style(s.Width(winColW), s.NoShrink(true), s.Align(s.Center)).
												Children(func() {
													ui.Text(col.ShortLabel).
														Style(s.FontSize(uiFontBind(TypeCaption)), s.FontWeight(500), s.TextColor(ThemeTertiaryText), s.SingleLine(true))
												})
										}

										if hasAnyStatus || len(cols) > 0 {
											ui.Row().Key(groupKey+"-col-status").
												Style(s.Width(statusColW), s.NoShrink(true), s.Justify(s.End), s.Align(s.Center)).
												Children(func() {
													ui.Text(statusHead).
														Style(s.FontSize(uiFontBind(TypeCaption)), s.FontWeight(500), s.TextColor(ThemeTertiaryText), s.SingleLine(true))
												})
										}
									})
							}

							for aIdx, acc := range g.Accounts {
								accKey := fmt.Sprintf("%s-a-%d", groupKey, aIdx)
								curAcc := acc
								statusText, statusTone := curAcc.CompactStatus, curAcc.statusTone
								if refreshText := quotaAccountRefreshText(curAcc.RefreshState); refreshText != "" {
									statusText, statusTone = refreshText, quotaview.ToneNormal
								}

								renderDot := func() {
									dotColor := s.Palette.Text.Alpha(0.18)
									switch {
									case curAcc.IsActive:
										dotColor = s.Palette.Accent
									case curAcc.IsRecent:
										dotColor = s.Palette.TextMuted
									case curAcc.statusTone == quotaview.ToneDanger:
										dotColor = s.Palette.Danger
									}
									ui.Box().Key(accKey+"-dot").
										Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill), s.Background(dotColor), s.NoShrink(true))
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
									btnAttrs := []s.Attr{
										s.Height(RowHeight), s.Margin(0, Space2),
										s.Padding(0, Space2), s.Radius(RadiusSM),
										s.Align(s.Center), s.Gap(colGap), motionFeedback(),
									}
									switch {
									case accDisabled:
										btnAttrs = append(btnAttrs, s.Opacity(0.55))
									case accSelected:
										btnAttrs = append(btnAttrs,
											s.BorderWidth(Hairline),
											s.BorderColor(func() s.Color { return ThemeAccent().Alpha(0.32) }),
											s.Background(func() s.Color {
												if rowActive() {
													return ThemeAccentSubtle()
												}
												return ThemeAccentSubtle().Alpha(0.75)
											}),
										)
									default:
										btnAttrs = append(btnAttrs, s.Background(func() s.Color {
											if rowActive() {
												return ThemeOverlayHover()
											}
											return s.Transparent
										}))
									}
									btn := ui.ButtonBase().Key(accKey + "-btn").
										Label(curAcc.DisplayName).
										Style(btnAttrs...).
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
									row := ui.Row().Key(accKey+"-row").
										Style(
											s.Height(RowHeight), s.Margin(0, Space2),
											s.Padding(0, Space2), s.Radius(RadiusSM),
											s.Align(s.Center), s.Gap(colGap), motionFeedback(),
											s.Hover(s.Background(s.Palette.Text.Alpha(0.05))),
											s.Focused(s.Background(s.Palette.Text.Alpha(0.05))),
										).Focusable().
										OnHover(rowHovered.Set).
										OnFocus(rowFocused.Set)
									focusRing(row)
									rowEl = row
								}
								if tip := quotaRowTooltipText(curAcc.hoverLeft, curAcc.hoverRight, curAcc.HoverDetail); tip != "" {
									rowEl.Tooltip(tip)
								}

								rowEl.Children(func() {
									ui.Row().Key(accKey+"-acc-cell").
										Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(Space2)).
										Children(func() {
											if selectable {
												renderQuotaRadioRing(accKey+"-radio", accSelected, accDisabled, rowActive)
											} else {
												renderDot()
											}

											ui.Text(curAcc.DisplayName).
												Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))

											if selectable && opts.SelectedAccount == "" && curAcc.IsActive {
												renderQuotaActiveBadge(accKey + "-active-badge")
											} else if !selectable && g.MultiAccount && curAcc.Plan != "" {
												ui.Text(curAcc.Plan).
													Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
											}
										})

									barFallbackW := func() float32 { return max(winColW()-pctW()-Space1, 24) }
									for ci := range cols {
										cellKey := fmt.Sprintf("%s-c-%d", accKey, ci)
										cell := cells[ci]
										ui.Row().Key(cellKey).
											Style(s.Width(winColW), s.NoShrink(true), s.Align(s.Center), s.Gap(Space1)).
											Children(func() {
												if cell.win == nil {
													ui.Row().Key(cellKey+"-dash").
														Style(s.Width(s.Fill), s.Justify(s.Center)).
														Children(func() {
															ui.Text("—").
																Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true))
														})
													return
												}
												if cell.inlineTag {
													ui.Text(cell.win.ShortLabel).
														Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
												}
												renderBar(*cell.win, cellKey, rowActive, barFallbackW)
												renderQuotaPercent(cellKey, cell.win.UsedPercent, s.Start)
											})
									}

									if hasAnyStatus || len(cols) > 0 {
										renderStatusText(accKey+"-status", statusText, statusTone)
									}
								})

								for exIdx, ex := range extra {
									exKey := fmt.Sprintf("%s-ex-%d", accKey, exIdx)
									curEx := ex
									ui.Row().Key(exKey).
										Style(s.Height(ControlSM), s.Margin(0, Space2), s.Padding(0, Space2, 0, Space6), s.Align(s.Center), s.Gap(Space2)).
										Children(func() {
											if curEx.ShortLabel != "" {
												ui.Text(curEx.ShortLabel).
													Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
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
														Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
												}
												return
											}
											if curEx.Display != "" {
												ui.Text(curEx.Display).
													Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
											}
											renderBar(curEx, exKey, rowActive, nil)
											renderQuotaPercent(exKey, curEx.UsedPercent, s.Start)
										})
								}
							}
						}

						if len(g.NoReadings) > 0 {
							discLabel := locale.T("miscQuotaNoReadings", "count", len(g.NoReadings))
							ui.Column().Key(groupKey+"-disclosure").
								Style(s.Width(s.Fill), s.Padding(Space0, Space4, 0, Space4), s.Gap(Space1)).
								Children(func() {
									discBtn := ui.ButtonBase().Key(groupKey+"-no-readings-btn").
										Label(discLabel).
										Style(
											s.AlignSelf(s.Start), s.Padding(Space0, Space2), s.Radius(RadiusXS), s.Align(s.Center), s.Gap(Space1), motionFeedback(),
											s.Hover(s.Background(s.Palette.Text.Alpha(0.05))),
										).
										Expanded(noReadingsOpen.Get)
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
										ui.Icon(IconChevronRight()).Key(groupKey+"-nr-arrow").
											Style(s.Width(quotaRowActionIconSize), s.Height(quotaRowActionIconSize), s.TextColor(ThemeTertiaryText), s.NoShrink(true), s.Rotate(func() float32 { return float32(arrowAngle.Get()) }))
										ui.Text(discLabel).
											Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true))
									})

									motionUnfoldBody(groupKey+"-no-readings-body", noReadingsOpen.Get, func() {
										ui.Column().Key(groupKey+"-nr-list").
											Style(s.Width(s.Fill), s.Padding(Space1, Space2), s.Radius(RadiusSM), s.Background(s.Palette.SurfaceHover), s.Gap(2)).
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
														Style(s.Width(s.Fill), s.Height(ControlXS), s.Align(s.Center), s.Gap(Space2)).
														Children(func() {
															ui.Text(name).
																Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))

															ui.Spacer()
															ui.Text(item.Value).
																Style(s.FontSize(uiFontBind(TypeCaption)), s.TextColor(ThemeTertiaryText), s.SingleLine(true), s.NoShrink(true))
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
