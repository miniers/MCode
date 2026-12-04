package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func FormActions(key any, body func()) ui.Element {
	row := ui.Row().Style(ui.Style{Width: s.Fill, Justify: s.End, Align: s.Center, Gap: Space3})
	if key != nil {
		row.Key(key)
	}
	return row.Children(body)
}
