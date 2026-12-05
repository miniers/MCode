package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderStewardReply(s *chatState, m Message) ui.Element {
	return ui.Row().Key("steward-reply-"+m.ID).
		Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.AlignSelf(style.Center)).
		Children(func() {
			ui.Text(m.Text).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(scaledFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.MinWidth(0))
			})).Selectable()
		})
}
