package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// settingStatus 渲染一行次要色小字，只用于运行时值，不写说明句。
func settingStatus(key string, value string) {
	ui.Row().Key(key).Children(func() {
		ui.Text(value).
			Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	})
}

// settingBadge 渲染短徽标，例如锁定行的「锁定」。
func settingBadge(key string, label string) {
	Badge(key, label, ToneNeutral)
}
