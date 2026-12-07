package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type visualPickerOption struct {
	value string
	label string
	icon  *ui.SVG
}

// renderVisualPicker 渲染图标方块选项：每个选项约 64×44 圆角方块，内含图标，下方是文字；选中时描强调色 2px 边框、文字加粗
func renderVisualPicker(key string, selected *string, options []visualPickerOption, disabled bool, onSelect func(val string)) {
	initVal := ""
	if selected != nil {
		initVal = *selected
	}
	selSig := ui.NewSignal(initVal)
	ui.Row().Key(key).Style(s.Gap(Space3), s.Align(s.Start)).Children(func() {
		for _, opt := range options {
			optVal := opt
			isSelected := func() bool { return selSig.Get() == optVal.value }

			col := ui.ButtonBase().Key(key + "-tile-" + optVal.value).
				Label(optVal.label).
				Disabled(disabled)
			focusRing(col)

			if !disabled {
				col.OnClick(func() {
					if selSig.Peek() != optVal.value {
						selSig.Set(optVal.value)
						if selected != nil {
							*selected = optVal.value
						}
						if onSelect != nil {
							onSelect(optVal.value)
						}
					}
				})
			}

			col.Children(func() {
				ui.Column().Key(key+"-col-"+optVal.value).
					Style(s.Gap(Space2), s.Align(s.Center)).
					Children(func() {
						// 上方约 64x44 的圆角方块，内含图标
						tileAttrs := []s.Attr{
							s.Width(settingsPreviewTileW),
							s.Height(settingsPreviewTileH),
							s.Radius(RadiusMD),
							s.Align(s.Center),
							s.Justify(s.Center),
						}
						if disabled {
							tileAttrs = append(tileAttrs,
								s.Background(func() s.Color { return ThemeOverlay(0.03) }),
								s.BorderWidth(Hairline),
								s.BorderColor(func() s.Color { return ThemeBorder().Alpha(0.5) }),
							)
						} else {
							tileAttrs = append(tileAttrs,
								s.Background(func() s.Color {
									if isSelected() {
										return ThemeAccent().Alpha(0.12)
									}
									return ThemeOverlay(0.05)
								}),
								s.BorderWidth(func() float32 {
									if isSelected() {
										return settingsSelectedBorder
									}
									return Hairline
								}),
								s.BorderColor(func() s.Color {
									if isSelected() {
										return ThemeAccent()
									}
									return ThemeBorder()
								}),
								s.When(func() bool { return !isSelected() }, s.Hover(
									s.Background(s.Palette.Text.Alpha(0.08)),
									s.BorderWidth(Hairline),
									s.BorderColor(s.Palette.Border),
								)),
							)
						}
						tile := ui.Box().Key(key + "-box-" + optVal.value).Style(tileAttrs...)

						tile.Children(func() {
							if optVal.icon != nil {
								iconAttrs := []s.Attr{
									s.Width(settingsSwatchIcon),
									s.Height(settingsSwatchIcon),
								}
								if disabled {
									iconAttrs = append(iconAttrs, s.TextColor(func() s.Color { return ThemeSecondaryText().Alpha(0.35) }))
								} else {
									iconAttrs = append(iconAttrs, s.TextColor(func() s.Color {
										if isSelected() {
											return ThemeAccent()
										}
										return ThemeSecondaryText()
									}))
								}
								ui.Icon(optVal.icon).Style(iconAttrs...)
							}
						})

						// 下方文字：单行居中，选中时主色加粗
						labelAttrs := []s.Attr{s.FontSize(uiFontBind(TypeFootnote)), s.SingleLine(true)}
						if disabled {
							labelAttrs = append(labelAttrs, s.TextColor(func() s.Color { return ThemeSecondaryText().Alpha(0.40) }))
						} else {
							labelAttrs = append(labelAttrs,
								s.TextColor(s.Palette.TextMuted),
								s.When(isSelected, s.Of(s.TextColor(s.Palette.Text), s.FontWeight(600))),
							)
						}
						ui.Text(optVal.label).Style(labelAttrs...)
					})
			})
		}
	})
}
