package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderStewardReply(s *chatState, m Message) ui.Element {
	return ui.Row().Key("steward-reply-" + m.ID).
		Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center}).
		Children(func() {
			ui.Text(m.Text).Style(func() ui.Style {
				return ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), MinWidth: style.Px(0)}
			}).Selectable()
		})
}
