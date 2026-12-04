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
	ui.Row().Key(key).Style(ui.Style{Gap: Space3, Align: s.Start}).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, opt := range options {
			optVal := opt
			isSelected := *selected == optVal.value

			col := ui.ButtonBase().Key(key + "-tile-" + optVal.value).
				Label(optVal.label)
			focusRing(col)

			if disabled {
				col.Disabled(true)
			} else {
				col.OnClick(func() {
					if *selected != optVal.value {
						*selected = optVal.value
						if onSelect != nil {
							onSelect(optVal.value)
						}
					}
				})
			}

			col.Children(func() {
				ui.Column().Key(key + "-col-" + optVal.value).
					Style(ui.Style{Gap: Space2, Align: s.Center}).
					Children(func() {
						// 上方约 64x44 的圆角方块，内含图标
						tile := ui.Box().Key(key + "-box-" + optVal.value).
							Style(ui.Style{Width: s.Px(settingsPreviewTileW), Height: s.Px(settingsPreviewTileH), Radius: RadiusMD, Align: s.Center, Justify: s.Center})

						iconColor := ThemeSecondaryText()
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if disabled {
							// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							tile.Background(ThemeOverlay(0.03)).Border(Hairline, ThemeBorder().Alpha(0.5))
							iconColor = iconColor.Alpha(0.35)
						} else if isSelected {
							// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							tile.Background(ThemeAccent().Alpha(0.12)).
								Border(settingsSelectedBorder, ThemeAccent())
							iconColor = ThemeAccent()
						} else if col.Hovered() {
							// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							tile.Background(ThemeHover()).
								Border(Hairline, ThemeBorder())
							iconColor = ThemePrimaryText()
						} else {
							// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							tile.Background(ThemeOverlay(0.05)).
								Border(Hairline, ThemeBorder())
						}

						tile.Children(func() {
							if optVal.icon != nil {
								ui.Icon(optVal.icon).Style(ui.Style{Width: s.Px(settingsSwatchIcon), Height: s.Px(settingsSwatchIcon), TextColor: iconColor})
							}
						})

						// 下方文字：单行居中，选中时主色加粗
						txt := ui.Text(optVal.label).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1})
						if isSelected {
							// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .TextColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							txt.TextColor(ThemePrimaryText()).FontWeight(600)
						} else if disabled {
							// TODO(mygo 1.0): .TextColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							txt.TextColor(ThemeSecondaryText().Alpha(0.40))
						} else {
							// TODO(mygo 1.0): .TextColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							txt.TextColor(ThemeSecondaryText())
						}
					})
			})
		}
	})
}
