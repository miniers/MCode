package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func LoadingIndicator(key any, text string, size float32, colors ...s.Color) ui.Element {
	color := func() s.Color {
		if len(colors) > 0 {
			return colors[0]
		}
		return ThemeAccent()
	}
	staticColor := func() s.Color {
		if len(colors) > 0 {
			return colors[0]
		}
		return ThemeSecondaryText()
	}
	st := ui.Style{Align: s.Center}
	if text != "" {
		st.Gap = Space3
	}
	row := ui.Row().Style(st)
	if key != nil {
		row.Key(key)
	}
	if text != "" {
		row.Label(text)
	}
	row.Children(func() {
		ui.Show(reduceMotion, func() {
			dot := ui.Box().Style(ui.Style{Width: s.Px(size), Height: s.Px(size), Justify: s.Center, Align: s.Center})
			if text == "" {
				dot.Label(locale.T("miscLoadingLabel"))
			}
			dot.Children(func() {
				ui.Box().Style(func() ui.Style {
					return ui.Style{Width: s.Px(size / 3), Height: s.Px(size / 3), Radius: size / 6, Background: staticColor()}
				})
			})
		}, func() {
			ui.Spinner().Style(func() ui.Style {
				return ui.Style{Width: s.Px(size), Height: s.Px(size), TextColor: color()}
			}).Label(locale.T("miscLoadingLabel"))
		})
		if text != "" {
			ui.Text(text).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()}
			})
		}
	})
	return row
}
