package mcodeui

import "github.com/egoist/mygo/ui"

// settingStatus 渲染一行次要色小字，只用于运行时值，不写说明句。
func settingStatus(key string, value string) {
	ui.Row().Key(key).Children(func() {
		ui.Text(value).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
	})
}

// settingBadge 渲染短徽标，例如锁定行的「锁定」。
func settingBadge(key string, label string) {
	Badge(key, label, ToneNeutral)
}
