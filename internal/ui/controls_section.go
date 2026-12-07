package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func SectionHeading(key any, title string) ui.Element {
	el := ui.Text(title).Style(s.FontSize(uiFontBind(TypeCaption)), s.FontWeight(500), s.TextColor(ThemeTertiaryText))
	if key != nil {
		el.Key(key)
	}
	return el
}
