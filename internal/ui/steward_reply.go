package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderStewardReply(s *chatState, m Message) ui.Element {
	return ui.Row().Key("steward-reply-"+m.ID).
		Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.AlignSelf(style.Center)).
		Children(func() {
			ui.Text(m.Text).Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.MinWidth(0)).Selectable()
		})
}
