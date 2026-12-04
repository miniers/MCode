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
	col := ui.Column().Style(ui.Style{Align: s.Center, Gap: Space3})
	if p.Key != nil {
		col.Key(p.Key)
	}
	col.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(func() ui.Style {
				return ui.Style{Width: s.Px(diffStatusIconSize), Height: s.Px(diffStatusIconSize), TextColor: ThemeSecondaryText().Alpha(0.40)}
			})
		}
		font := TypeTitle
		if p.Compact {
			font = TypeFootnote
		}
		ui.Text(p.Title).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(font), FontWeight: 500, TextColor: ThemePrimaryText()}
		})
		if p.Description != "" {
			ui.Text(p.Description).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), MaxWidth: s.Px(diffStatusSubtitleMaxWidth), TextAlign: s.Center, TextColor: ThemeSecondaryText()}
			})
		}
		if p.Action != nil {
			p.Action()
		}
	})
	return col
}
