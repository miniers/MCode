package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func FormActions(key any, body func()) ui.Element {
	row := ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Align(s.Center), s.Gap(Space3))
	if key != nil {
		row.Key(key)
	}
	return row.Children(body)
}
