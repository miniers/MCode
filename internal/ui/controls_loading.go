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
	st := s.Align(s.Center)
	if text != "" {
		st = s.Of(st, s.Gap(Space3))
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
			dot := ui.Box().Style(s.Width(size), s.Height(size), s.Justify(s.Center), s.Align(s.Center))
			if text == "" {
				dot.Label(locale.T("miscLoadingLabel"))
			}
			dot.Children(func() {
				ui.Box().Style(s.Width(size/3), s.Height(size/3), s.Radius(size/6), s.Background(staticColor))
			})
		}, func() {
			ui.Spinner().Style(s.Width(size), s.Height(size), s.TextColor(color)).Label(locale.T("miscLoadingLabel"))
		})
		if text != "" {
			ui.Text(text).Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted))
		}
	})
	return row
}
