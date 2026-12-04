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
		Style(func() ui.Style {
			st := ui.Style{Padding: s.Pad(Space2, Space3), Radius: RadiusSM, Width: s.Fill, Justify: s.Start}
			if p.Highlighted != nil && p.Highlighted() {
				st.Background = ThemeHover()
			} else if !p.Disabled {
				st.Hover = &ui.Style{Background: ThemeHover()}
			}
			return st
		})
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
		ui.Row().Key(p.Key + "-row").
			Style(ui.Style{Gap: Space2, Align: s.Center, Grow: 1}).
			Children(func() {
				if p.Icon != nil {
					ui.Icon(p.Icon).Style(func() ui.Style { return ui.Style{Width: 14, Height: 14, TextColor: tint()} })
				}
				ui.Text(p.Title).
					Style(func() ui.Style {
						return ui.Style{FontSize: uiFont(TypeBody), TextColor: titleTint(), Grow: 1, MinWidth: s.Px(menuRowTitleMinWidth), MaxLines: 1, Ellipsis: "…"}
					})

				if p.Trailing != "" {
					ui.Text(p.Trailing).
						Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxWidth: s.Px(menuRowTrailingMaxWidth), MaxLines: 1, Ellipsis: "…"}
						})
				}
				if p.Checked {
					ui.Icon(IconCheck()).Style(func() ui.Style { return ui.Style{Width: 14, Height: 14, TextColor: ThemeAccent()} })
				}
			})
	})
	return btn
}
