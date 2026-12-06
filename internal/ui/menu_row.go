package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// menuRowProps 配置共用菜单行 menuRow 的键、文案、图标、状态与点击回调。
type menuRowProps struct {
	Key         string  // 元素 key，内部 Row 用 Key+"-row"
	Label       string  // 无障碍名，空则取 Title
	Icon        *ui.SVG // 可选左侧图标，14×14，ThemeSecondaryText
	Title       string
	Trailing    string // 可选右侧说明（快捷键、数量、时间）
	Checked     bool   // 右侧勾选
	Danger      bool   // 标题与图标用 ThemeDanger
	Disabled    bool
	Highlighted func() bool // 键盘选中或当前项：常亮 ThemeHover 背景；在 Style 函数里读取，可以是读信号的函数，nil 表示不高亮
	OnClick     func()
}

const (
	// menuRowTitleMinWidth 保证空间受限时标题不被右侧长说明压到 0。
	menuRowTitleMinWidth float32 = 64
	// menuRowTrailingMaxWidth 限制右侧说明最大宽度，避免长命令挤占标题。
	menuRowTrailingMaxWidth float32 = 140
)

// menuRow 渲染浮层菜单中的单行选项，返回 ButtonBase 元素供调用方继续链式配置。
// 除 Highlighted 外，props 的状态字段按构建时的值生成：浮层内容在每次打开时才挂载，状态变化时随之重建。
func menuRow(p menuRowProps) ui.Element {
	label := p.Label
	if label == "" {
		label = p.Title
	}
	btn := ui.ButtonBase().Key(p.Key).
		Label(label).
		Disabled(p.Disabled).
		Style(s.Dynamic(func() s.Attr {
			st := s.Of(s.Padding(Space2, Space3), s.Radius(RadiusSM), s.Width(s.Fill), s.Justify(s.Start))
			if p.Highlighted != nil && p.Highlighted() {
				st = s.Of(st, s.Background(ThemeHover()))
			} else if !p.Disabled {
				st = s.Of(st, s.Hover(s.Background(ThemeHover())))
			}
			return st
		}))
	if !p.Disabled {
		focusRing(btn)
	}
	if !p.Disabled && p.OnClick != nil {
		btn.OnClick(p.OnClick)
	}

	tint := ThemeSecondaryText
	titleTint := ThemePrimaryText
	if p.Danger {
		tint, titleTint = ThemeDanger, ThemeDanger
	}

	btn.Children(func() {
		ui.Row().Key(p.Key+"-row").
			Style(s.Gap(Space2), s.Align(s.Center), s.Grow(1)).
			Children(func() {
				if p.Icon != nil {
					ui.Icon(p.Icon).Style(s.Dynamic(func() s.Attr { return s.Of(s.Width(IconSM), s.Height(IconSM), s.TextColor(tint())) }))
				}
				ui.Text(p.Title).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(titleTint()), s.Grow(1), s.MinWidth(menuRowTitleMinWidth), s.SingleLine(true), s.Ellipsis("…"))
					}))

				if p.Trailing != "" {
					ui.Text(p.Trailing).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeSecondaryText()), s.MaxWidth(menuRowTrailingMaxWidth), s.SingleLine(true), s.Ellipsis("…"))
						}))
				}
				if p.Checked {
					ui.Icon(IconCheck()).Style(s.Dynamic(func() s.Attr { return s.Of(s.Width(IconSM), s.Height(IconSM), s.TextColor(ThemeAccent())) }))
				}
			})
	})
	return btn
}
