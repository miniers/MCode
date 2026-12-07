package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type EmptyStateProps struct {
	Key                any
	Icon               *ui.SVG
	Title, Description string
	Compact            bool
	Action             func()
}

func EmptyState(p EmptyStateProps) ui.Element {
	col := ui.Column().Style(s.Align(s.Center), s.Gap(Space3))
	if p.Key != nil {
		col.Key(p.Key)
	}
	col.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(s.Width(diffStatusIconSize), s.Height(diffStatusIconSize), s.TextColor(s.Palette.TextMuted.Alpha(0.40)))
		}
		font := TypeTitle
		if p.Compact {
			font = TypeFootnote
		}
		ui.Text(p.Title).Style(s.FontSize(uiFontBind(font)), s.FontWeight(500), s.TextColor(s.Palette.Text))
		if p.Description != "" {
			ui.Text(p.Description).Style(s.FontSize(uiFontBind(TypeFootnote)), s.MaxWidth(diffStatusSubtitleMaxWidth), s.TextAlign(s.Center), s.TextColor(s.Palette.TextMuted))
		}
		if p.Action != nil {
			p.Action()
		}
	})
	return col
}
