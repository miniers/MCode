package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderStewardReply(s *chatState, m Message) ui.Element {
	return ui.Row().Key("steward-reply-" + m.ID).
		Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), AlignSelf: style.Center}).
		Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(m.Text).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), MinWidth: style.Px(
				0)}).Selectable().Shrink(1)
		})
}
