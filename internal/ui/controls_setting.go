package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func SettingRow(key, title string, control func()) ui.Element {
	return settingRow(key, title, false, nil, control)
}

func StackedSettingRow(key, title string, control func()) ui.Element {
	return settingRow(key, title, true, nil, control)
}

// SettingRowKeyed 与 SettingRow 同布局，但行自身的 key 与内部子控件前缀分开传：
// 设置搜索用行 key（如 row-theme-color-card）定位，控件前缀不进入设置索引。
func SettingRowKeyed(rowKey, controlKey, title string, control func()) ui.Element {
	return settingRowParts(rowKey, controlKey, title, false, nil, control)
}

func settingRow(key, title string, stacked bool, decorate func(ui.Element) ui.Element, control func()) ui.Element {
	return settingRowParts(key, key, title, stacked, decorate, control)
}

// SettingRowKeyedTall 与 SettingRowKeyed 同布局，但控件可以高出常规行（如颜色行里的色块）：
// 左侧标题列垂直居中并跟随行高，行高由右侧最高的控件决定。
func SettingRowKeyedTall(rowKey, controlKey, title string, control func()) ui.Element {
	return settingRowPartsTall(rowKey, controlKey, title, func(row ui.Element) ui.Element { return row }, control)
}

func settingRowParts(rowKey, controlKey, title string, stacked bool, decorate func(ui.Element) ui.Element, control func()) ui.Element {
	return settingRowPartsOf(rowKey, controlKey, title, stacked, decorate, control, false)
}

// settingRowPartsTall 与 settingRowParts 相同，但不 stacked 的行里左侧标题列垂直居中，行高交给控件。
func settingRowPartsTall(rowKey, controlKey, title string, decorate func(ui.Element) ui.Element, control func()) ui.Element {
	return settingRowPartsOf(rowKey, controlKey, title, false, decorate, control, true)
}

func settingRowPartsOf(rowKey, controlKey, title string, stacked bool, decorate func(ui.Element) ui.Element, control func(), tall bool) ui.Element {
	var row ui.Element
	if stacked {
		row = ui.Column().Key(rowKey).Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), MinHeight: s.Px(settingsRowMinHeight), Gap: Space4})
	} else {
		row = ui.Row().Key(rowKey).Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), MinHeight: s.Px(settingsRowMinHeight), Gap: Space4, Align: s.Center})
	}
	if decorate != nil {
		row = decorate(row)
	}
	row.Children(func() {
		if !stacked {
			settingRowContentOf(controlKey, title, tall, control)
			return
		}
		ui.Column().Key(controlKey + "-header").Style(ui.Style{Gap: Space1}).Children(func() {
			titleEl := ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 400, TextColor: ThemePrimaryText(), MaxLines: 1})
			if h := settingHint(controlKey); h != "" {
				titleEl.Tooltip(h)
			}
		})
		ui.Row().Key(controlKey + "-control").Style(ui.Style{Align: s.Center}).Children(control)
	})
	return row
}

func settingRowContent(key, title string, control func()) {
	settingRowContentOf(key, title, false, control)
}

func settingRowContentOf(key, title string, tall bool, control func()) {
	leftStyle := ui.Style{MinWidth: s.Px(0), Grow: 1, Gap: Space1}
	if tall {
		leftStyle.Justify = s.Center
	}
	ui.Column().Key(key + "-left").Style(leftStyle).Children(func() {
		titleEl := ui.Text(title).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(TypeBody), FontWeight: 400, TextColor: ThemePrimaryText()}
		})
		if h := settingHint(key); h != "" {
			titleEl.Tooltip(h)
		}
	})
	settingRowRight(key+"-right", control)
}

func settingRowRight(key string, control func()) {
	ui.Row().Key(key).Style(ui.Style{MinWidth: s.Px(0), Wrap: true, Justify: s.End, Align: s.Center, Gap: Space3}).Children(control)
}
