package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SectionCard 渲染设置分组及其内容。
func SectionCard(key any, title string, body func()) ui.Element {
	col := ui.Column().Style(func() ui.Style {
		return ui.Style{Width: s.Fill, Radius: RadiusLG, Background: ThemeSurfaceCard(), BorderWidth: Hairline, BorderColor: ThemeHairline()}
	}).Children(func() {
		if title != "" {
			ui.Text(title).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText(), Margin: s.Pad(Space4, Space4, 0, Space4)}
			})
		}
		if body != nil {
			body()
		}
	})
	if key != nil {
		col.Key(key)
	}
	return col
}

// BannerProps 定义提示条内容和可选操作。
type BannerProps struct {
	Key      any
	Tone     Tone
	Text     string
	Action   string
	OnAction func()
}

type bannerPalette struct{ info, warning, danger, success s.Color }

func bannerToneColor(tone Tone, colors bannerPalette) s.Color {
	switch tone {
	case ToneWarning:
		return colors.warning
	case ToneDanger:
		return colors.danger
	case ToneSuccess:
		return colors.success
	default:
		return colors.info
	}
}

// Banner 渲染语义提示及其可选操作。
func Banner(p BannerProps) ui.Element {
	color := func() s.Color {
		return bannerToneColor(p.Tone, bannerPalette{ThemeAccent(), ThemeWarning(), ThemeDanger(), ThemeSuccess()})
	}
	icon := IconInfo()
	if p.Tone == ToneSuccess {
		icon = IconCheck()
	}
	row := ui.Row().Style(func() ui.Style {
		c := color()
		return ui.Style{Width: s.Fill, Radius: RadiusMD, Padding: s.Pad(Space3, Space4), Gap: Space3, Align: s.Center, Background: c.Alpha(0.1), BorderWidth: Space1 / 4, BorderColor: c.Alpha(0.2)}
	}).Children(func() {
		ui.Icon(icon).Style(func() ui.Style {
			return ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: color()}
		})
		ui.Text(p.Text).Style(func() ui.Style {
			return ui.Style{Grow: 1, FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()}
		})
		if p.Action != "" {
			Button(ButtonOpts{Text: p.Action, Variant: ButtonGhost, Size: ControlSM, OnClick: p.OnAction})
		}
	})
	if p.Key != nil {
		row.Key(p.Key)
	}
	return row
}
