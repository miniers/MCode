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
						tile := ui.Box().Key(key + "-box-" + optVal.value).
							Style(s.Dynamic(func() s.Attr {
								st := s.Of(
									s.Width(settingsPreviewTileW),
									s.Height(settingsPreviewTileH),
									s.Radius(RadiusMD),
									s.Align(s.Center),
									s.Justify(s.Center),
								)
								switch {
								case disabled:
									st = s.Of(st, s.Background(ThemeOverlay(0.03)))
									st = s.Of(st, s.BorderWidth(Hairline))
									st = s.Of(st, s.BorderColor(ThemeBorder().Alpha(0.5)))
								case isSelected():
									st = s.Of(st, s.Background(ThemeAccent().Alpha(0.12)))
									st = s.Of(st, s.BorderWidth(settingsSelectedBorder))
									st = s.Of(st, s.BorderColor(ThemeAccent()))
								default:
									st = s.Of(st, s.Background(ThemeOverlay(0.05)))
									st = s.Of(st, s.BorderWidth(Hairline))
									st = s.Of(st, s.BorderColor(ThemeBorder()))
									st = s.Of(st, s.Hover(
										s.Background(ThemeHover()),
										s.BorderWidth(Hairline),
										s.BorderColor(ThemeBorder()),
									))
								}
								return st
							}))

						tile.Children(func() {
							if optVal.icon != nil {
								ui.Icon(optVal.icon).Style(s.Dynamic(func() s.Attr {
									iconColor := ThemeSecondaryText()
									switch {
									case disabled:
										iconColor = iconColor.Alpha(0.35)
									case isSelected():
										iconColor = ThemeAccent()
									}
									return s.Of(
										s.Width(settingsSwatchIcon),
										s.Height(settingsSwatchIcon),
										s.TextColor(iconColor),
									)
								}))
							}
						})

						// 下方文字：单行居中，选中时主色加粗
						ui.Text(optVal.label).Style(s.Dynamic(func() s.Attr {
							st := s.Of(s.FontSize(uiFont(TypeFootnote)), s.SingleLine(true))
							switch {
							case isSelected():
								st = s.Of(st, s.TextColor(ThemePrimaryText()))
								st = s.Of(st, s.FontWeight(600))
							case disabled:
								st = s.Of(st, s.TextColor(ThemeSecondaryText().Alpha(0.40)))
							default:
								st = s.Of(st, s.TextColor(ThemeSecondaryText()))
							}
							return st
						}))
					})
			})
		}
	})
}
