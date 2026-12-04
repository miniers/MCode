package mcodeui

import "github.com/egoist/mygo/ui"

func SectionHeading(key any, title string) ui.Element {
	el := ui.Text(title).Style(func() ui.Style {
		return ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeTertiaryText()}
	})
	if key != nil {
		el.Key(key)
	}
	return el
}
