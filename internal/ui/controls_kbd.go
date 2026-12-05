package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Kbd 渲染单个键帽。
func Kbd(key any, text string) ui.Element {
	row := ui.Row().Style(s.Dynamic(func() s.Attr {
		return s.Of(
			s.Height(uiSize(ControlKbd)), s.MinWidth(ControlKbd), s.Padding(Space1, Space2),
			s.Radius(RadiusXS), s.BorderWidth(Space1/4), s.BorderColor(ThemeBorder()), s.Background(ThemeHover().Alpha(0.5)),
			s.Justify(s.Center), s.Align(s.Center),
		)
	})).Children(func() {
		ui.Text(text).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.FontSize(uiFont(TypeCaption)), s.Font("monospace"), s.TextColor(ThemeSecondaryText()))
		}))
	})
	if key != nil {
		row.Key(key)
	}
	return row
}

// KbdRow 将快捷键按键依次渲染为键帽。
func KbdRow(key any, keys ...string) ui.Element {
	row := ui.Row().Style(s.Gap(Space1), s.Align(s.Center)).Children(func() {
		index := 0
		for _, shortcut := range keys {
			for _, label := range kbdKeys(shortcut) {
				Kbd(index, label)
				index++
			}
		}
	})
	if key != nil {
		row.Key(key)
	}
	return row
}

// kbdKeys 按现有快捷键显示顺序拆分修饰键和主键。
func kbdKeys(shortcut string) []string {
	shortcut = strings.TrimSpace(shortcut)
	if shortcut == "" {
		return nil
	}
	if mods, key, err := parseShortcutSpec(shortcut); err == nil {
		shortcut = formatShortcutKeys(mods, key)
	} else {
		shortcut = shortcutDisplay(shortcut)
	}
	// 非 macOS 的键位写成 Ctrl+Shift+P，按加号拆成键帽。
	if shortcutGOOS != "darwin" {
		return strings.Split(shortcut, "+")
	}
	var keys []string
	for len(shortcut) > 0 {
		matched := false
		for _, modifier := range shortcutModifierSymbols {
			if strings.HasPrefix(shortcut, modifier.symbol) {
				keys = append(keys, modifier.symbol)
				shortcut = strings.TrimPrefix(shortcut, modifier.symbol)
				matched = true
				break
			}
		}
		if !matched {
			keys = append(keys, shortcut)
			break
		}
	}
	return keys
}
