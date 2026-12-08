package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	swarmPolicyCardMinWidth    float32 = 240
	swarmPolicyCompareWidth    float32 = 480
	swarmPolicyCompareDimWidth float32 = 88
	swarmPolicyBulletDotSize   float32 = 4
	swarmPolicySelectedCardPad float32 = Space4 - 1
)

var swarmPolicyBulletDotMargin = style.Pad(Space2, 0, 0, 0)

type swarmPolicyOption struct {
	value   string
	label   string
	icon    *ui.SVG
	bullets []string
}

// swarmPolicyStyleControl 把编排策略渲染为双栏选择卡，并在顶行右侧提供「对比差异」浮层。
type swarmPolicyStyleControl struct{}

func (c swarmPolicyStyleControl) render(st *SettingsState, s setting) {
	c.renderDisabled(st, s, false)
}

func (c swarmPolicyStyleControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	selectedMemo := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		if st.cfg.Orchestration.PolicyStyle == config.PolicyStyleLean {
			return config.PolicyStyleLean
		}
		return config.PolicyStyleClassic
	})
	plansOnlyMemo := ui.NewMemo(func() bool {
		st.domainSignal(settingsDomainCfg).Get()
		return st.cfg.Orchestration.LeadPlansOnly
	})
	compareOpen := ui.NewSignal(false)

	options := []swarmPolicyOption{
		{
			value: config.PolicyStyleClassic,
			label: locale.T("setPageSwarmPolicyClassic"),
			icon:  IconNetwork(),
			bullets: []string{
				locale.T("setPageSwarmPolicyClassicBullet1"),
				locale.T("setPageSwarmPolicyClassicBullet2"),
			},
		},
		{
			value: config.PolicyStyleLean,
			label: locale.T("setPageSwarmPolicyLean"),
			icon:  IconGitFork(),
			bullets: []string{
				locale.T("setPageSwarmPolicyLeanBullet1"),
				locale.T("setPageSwarmPolicyLeanBullet2"),
			},
		},
	}

	row := ui.Column().Key(s.ID).
		Style(
			style.Width(style.Fill),
			style.Padding(Space3, settingsRowPadX, Space4, settingsRowPadX),
			style.Gap(Space3),
		)

	applySettingsRowFocus(row, s.ID).Children(func() {
		ui.Row().Key(s.ID+"-header").
			Style(
				style.Width(style.Fill),
				style.Align(style.Center),
				style.Justify(style.SpaceBetween),
				style.Gap(Space3),
			).
			Children(func() {
				titleEl := ui.Text(s.Title).
					Style(
						style.FontSize(uiFontBind(TypeBody)),
						style.FontWeight(400),
						style.TextColor(style.Palette.Text),
						style.SingleLine(true),
					)
				if h := settingHint(s.ID); h != "" {
					titleEl.Tooltip(h)
				}

				ui.Row().Key(s.ID+"-header-actions").
					Style(style.Align(style.Center), style.Gap(Space2)).
					Children(func() {
						if disabled {
							settingBadge(s.ID+"-locked", locale.T("setCoreLocked"))
						}
						compareBtn := Button(ButtonOpts{
							Key:     "btn-swarm-policy-compare",
							Icon:    IconInfo(),
							Text:    locale.T("setPageSwarmPolicyCompare"),
							Label:   locale.T("setPageSwarmPolicyCompare"),
							Variant: ButtonGhost,
							Size:    ControlSM,
							Muted:   true,
							OnClick: func() {
								togglePopoverOpen(compareOpen)
							},
						})
						anchoredPopover(compareBtn, anchoredPopoverProps{
							Key:   "popover-swarm-policy-compare",
							Open:  compareOpen,
							Align: BelowEnd,
						}, func(panel ui.Element) {
							holdPopoverShortcuts(panel)
							panel.Style(style.FontFeatures("tnum"))
							renderSwarmPolicyCompareCard(compareOpen, plansOnlyMemo)
						})
					})
			})

		cardsAttrs := []style.Attr{
			style.Width(style.Fill),
			style.Wrap(true),
			style.Gap(Space3),
			style.Align(style.Stretch),
		}
		if disabled {
			cardsAttrs = append(cardsAttrs, style.Opacity(settingsRowDisabledOpacity))
		}
		ui.Row().Key("picker-swarm-policy-style").
			Style(cardsAttrs...).
			Children(func() {
				for _, opt := range options {
					renderSwarmPolicyCard(st, opt, selectedMemo, disabled)
				}
			})
	})
}

func renderSwarmPolicyCard(st *SettingsState, opt swarmPolicyOption, selectedMemo *ui.Memo[string], disabled bool) {
	isSelected := func() bool {
		return selectedMemo.Get() == opt.value
	}

	cardBtn := ui.ButtonBase().Key("picker-swarm-policy-style-card-" + opt.value).
		Label(opt.label).
		Checked(isSelected).
		Disabled(disabled)
	focusRing(cardBtn)

	cardAttrs := []style.Attr{
		style.Grow(1),
		style.MinWidth(swarmPolicyCardMinWidth),
		style.Radius(RadiusMD),
		style.Align(style.Start),
		style.Justify(style.Start),
		style.Padding(func() style.Edges {
			if isSelected() {
				return style.Pad(swarmPolicySelectedCardPad)
			}
			return style.Pad(Space4)
		}),
		style.Background(func() style.Color {
			if disabled {
				return ThemeOverlay(0.03)
			}
			if isSelected() {
				return ThemeAccent().Alpha(0.10)
			}
			return ThemeOverlay(OverlayFaint)
		}),
		style.BorderWidth(func() float32 {
			if !disabled && isSelected() {
				return settingsSelectedBorder
			}
			return Hairline
		}),
		style.BorderColor(func() style.Color {
			if disabled {
				return ThemeBorder().Alpha(0.5)
			}
			if isSelected() {
				return ThemeAccent()
			}
			return ThemeBorder()
		}),
	}
	if !disabled {
		cardAttrs = append(cardAttrs,
			style.Cursor(style.CursorPointer),
			style.When(func() bool { return !isSelected() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
			composerPressStyle(true),
		)
		cardBtn.OnClick(func() {
			if selectedMemo.Peek() != opt.value {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.PolicyStyle = opt.value
				})
			}
		})
	}
	cardBtn.Style(cardAttrs...)

	cardBtn.Children(func() {
		ui.Column().Key("picker-swarm-policy-style-body-"+opt.value).
			Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Stretch)).
			Children(func() {
				ui.Row().Key("picker-swarm-policy-style-head-"+opt.value).
					Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2)).
					Children(func() {
						ui.Row().Key("picker-swarm-policy-style-title-wrap-"+opt.value).
							Style(style.Align(style.Center), style.Gap(Space2), style.MinWidth(0)).
							Children(func() {
								ui.Icon(opt.icon).Style(
									style.Width(IconMD),
									style.Height(IconMD),
									style.NoShrink(true),
									style.TextColor(func() style.Color {
										if isSelected() {
											return ThemeAccent()
										}
										return ThemeSecondaryText()
									}),
								)
								ui.Text(opt.label).Style(
									style.FontSize(uiFontBind(TypeBody)),
									style.TextColor(style.Palette.Text),
									style.FontWeight(500),
									style.When(isSelected, style.FontWeight(600)),
								)
							})
						ui.Show(isSelected, func() {
							ui.Icon(IconCircleCheck()).Key("picker-swarm-policy-style-check-"+opt.value).
								Style(
									style.Width(IconSM),
									style.Height(IconSM),
									style.NoShrink(true),
									style.TextColor(style.Palette.Accent),
								)
						})
					})

				ui.Column().Key("picker-swarm-policy-style-bullets-"+opt.value).
					Style(style.Width(style.Fill), style.Gap(Space1)).
					Children(func() {
						for _, bullet := range opt.bullets {
							b := bullet
							ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space2)).Children(func() {
								ui.Box().Style(
									style.Width(swarmPolicyBulletDotSize),
									style.Height(swarmPolicyBulletDotSize),
									style.Radius(RadiusPill),
									style.NoShrink(true),
									style.Margin(swarmPolicyBulletDotMargin),
									style.Background(func() style.Color {
										if isSelected() {
											return ThemeAccent()
										}
										return ThemeBorder()
									}),
								)
								ui.Text(b).Style(
									style.FontSize(uiFontBind(TypeFootnote)),
									style.TextColor(style.Palette.TextMuted),
									style.Grow(1),
									style.MinWidth(0),
								)
							})
						}
					})
			})
	})
}

func renderSwarmPolicyCompareCard(compareOpen *ui.Signal[bool], plansOnlyMemo *ui.Memo[bool]) {
	planOnlyClassic := locale.T("setPageSwarmPolicyClassicEditsPlanOnly")
	planOnlyLean := locale.T("setPageSwarmPolicyLeanEditsPlanOnly")
	freeClassic := locale.T("setPageSwarmPolicyClassicEditsFree")
	freeLean := locale.T("setPageSwarmPolicyLeanEditsFree")

	popoverCard(ui.Column().Key("card-swarm-policy-compare")).
		Style(
			style.Width(swarmPolicyCompareWidth),
			style.MaxWidth(style.Percent(100)),
			style.Padding(Space4),
			style.Gap(Space3),
		).
		Children(func() {
			ui.Row().Key("card-swarm-policy-compare-head").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space3)).
				Children(func() {
					ui.Text(locale.T("setPageSwarmPolicyCompareTitle")).
						Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(600), style.TextColor(style.Palette.Text))
					IconButton(IconButtonProps{
						Key:     "btn-swarm-policy-compare-close",
						Icon:    IconX(),
						Label:   locale.T("commonClose"),
						Size:    ControlSM,
						Variant: ButtonGhost,
						Muted:   true,
						OnClick: func() {
							compareOpen.Set(false)
						},
					})
				})

			ui.Column().Key("card-swarm-policy-compare-table").
				Style(style.Width(style.Fill), style.Gap(Space2)).
				Children(func() {
					ui.Row().Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).Children(func() {
						ui.Text(locale.T("setPageSwarmPolicyColDim")).
							Style(style.Width(swarmPolicyCompareDimWidth), style.NoShrink(true), style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
						ui.Text(locale.T("setPageSwarmPolicyClassic")).
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
						ui.Text(locale.T("setPageSwarmPolicyLean")).
							Style(style.Grow(1), style.MinWidth(0), style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
					})

					renderSwarmPolicyCompareHairline()
					renderSwarmPolicyCompareRow(
						locale.T("setPageSwarmPolicyDimQA"),
						func() string { return locale.T("setPageSwarmPolicyClassicQA") },
						func() string { return locale.T("setPageSwarmPolicyLeanQA") },
					)

					renderSwarmPolicyCompareHairline()
					renderSwarmPolicyCompareRow(
						locale.T("setPageSwarmPolicyDimEdits"),
						func() string {
							if plansOnlyMemo.Get() {
								return planOnlyClassic
							}
							return freeClassic
						},
						func() string {
							if plansOnlyMemo.Get() {
								return planOnlyLean
							}
							return freeLean
						},
					)

					renderSwarmPolicyCompareHairline()
					renderSwarmPolicyCompareRow(
						locale.T("setPageSwarmPolicyDimFailure"),
						func() string { return locale.T("setPageSwarmPolicyClassicFailure") },
						func() string { return locale.T("setPageSwarmPolicyLeanFailure") },
					)

					renderSwarmPolicyCompareHairline()
					renderSwarmPolicyCompareRow(
						locale.T("setPageSwarmPolicyDimPrompt"),
						func() string { return locale.T("setPageSwarmPolicyClassicPrompt") },
						func() string { return locale.T("setPageSwarmPolicyLeanPrompt") },
					)
				})

			renderSwarmPolicyCompareHairline()
			ui.Text(locale.T("setPageSwarmPolicyUnchanged")).
				Style(style.Width(style.Fill), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
		})
}

func renderSwarmPolicyCompareRow(dim string, classicFn, leanFn func() string) {
	ui.Row().Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space3)).Children(func() {
		ui.Text(dim).
			Style(style.Width(swarmPolicyCompareDimWidth), style.NoShrink(true), style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text))
		ui.Text(classicFn).
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
		ui.Text(leanFn).
			Style(style.Grow(1), style.MinWidth(0), style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	})
}

func renderSwarmPolicyCompareHairline() {
	ui.Box().Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)))
}
