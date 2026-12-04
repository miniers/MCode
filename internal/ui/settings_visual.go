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
	ui.Row().Key(key).Style(ui.Style{Gap: Space3, Align: s.Start}).Children(func() {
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
				ui.Column().Key(key + "-col-" + optVal.value).
					Style(ui.Style{Gap: Space2, Align: s.Center}).
					Children(func() {
						// 上方约 64x44 的圆角方块，内含图标
						tile := ui.Box().Key(key + "-box-" + optVal.value).
							Style(func() ui.Style {
								st := ui.Style{
									Width:   s.Px(settingsPreviewTileW),
									Height:  s.Px(settingsPreviewTileH),
									Radius:  RadiusMD,
									Align:   s.Center,
									Justify: s.Center,
								}
								switch {
								case disabled:
									st.Background = ThemeOverlay(0.03)
									st.BorderWidth = Hairline
									st.BorderColor = ThemeBorder().Alpha(0.5)
								case isSelected():
									st.Background = ThemeAccent().Alpha(0.12)
									st.BorderWidth = settingsSelectedBorder
									st.BorderColor = ThemeAccent()
								default:
									st.Background = ThemeOverlay(0.05)
									st.BorderWidth = Hairline
									st.BorderColor = ThemeBorder()
									st.Hover = &ui.Style{
										Background:  ThemeHover(),
										BorderWidth: Hairline,
										BorderColor: ThemeBorder(),
									}
								}
								return st
							})

						tile.Children(func() {
							if optVal.icon != nil {
								ui.Icon(optVal.icon).Style(func() ui.Style {
									iconColor := ThemeSecondaryText()
									switch {
									case disabled:
										iconColor = iconColor.Alpha(0.35)
									case isSelected():
										iconColor = ThemeAccent()
									}
									return ui.Style{
										Width:     s.Px(settingsSwatchIcon),
										Height:    s.Px(settingsSwatchIcon),
										TextColor: iconColor,
									}
								})
							}
						})

						// 下方文字：单行居中，选中时主色加粗
						ui.Text(optVal.label).Style(func() ui.Style {
							st := ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1}
							switch {
							case isSelected():
								st.TextColor = ThemePrimaryText()
								st.FontWeight = 600
							case disabled:
								st.TextColor = ThemeSecondaryText().Alpha(0.40)
							default:
								st.TextColor = ThemeSecondaryText()
							}
							return st
						})
					})
			})
		}
	})
}
