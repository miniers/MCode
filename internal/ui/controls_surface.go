package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// SectionCard 渲染设置分组及其内容。
func SectionCard(key any, title string, body func()) ui.Element {
	col := ui.Column().Style(s.Dynamic(func() s.Attr {
		return s.Of(s.Width(s.Fill), s.Radius(RadiusLG), s.Background(ThemeSurfaceCard()), s.BorderWidth(Hairline), s.BorderColor(ThemeHairline()))
	})).Children(func() {
		if title != "" {
			ui.Text(title).Style(s.Dynamic(func() s.Attr {
				return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(600), s.TextColor(ThemeSecondaryText()), s.Margin(Space4, Space4, 0, Space4))
			}))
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
	row := ui.Row().Style(s.Dynamic(func() s.Attr {
		c := color()
		return s.Of(s.Width(s.Fill), s.Radius(RadiusMD), s.Padding(Space3, Space4), s.Gap(Space3), s.Align(s.Center), s.Background(c.Alpha(0.1)), s.BorderWidth(Space1/4), s.BorderColor(c.Alpha(0.2)))
	})).Children(func() {
		ui.Icon(icon).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Width(IconSM), s.Height(IconSM), s.TextColor(color()))
		}))
		ui.Text(p.Text).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Grow(1), s.FontSize(uiFont(TypeBody)), s.TextColor(ThemePrimaryText()))
		}))
		if p.Action != "" {
			Button(ButtonOpts{Text: p.Action, Variant: ButtonGhost, Size: ControlSM, OnClick: p.OnAction})
		}
	})
	if p.Key != nil {
		row.Key(p.Key)
	}
	return row
}
