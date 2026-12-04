package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type AvatarProps struct {
	Key                    any
	Name, Text             string
	Icon                   *ui.SVG
	Size, FontSize         float32
	Foreground, Background s.Color
	Border                 s.Color
	Gradient               bool
}

func Avatar(p AvatarProps) ui.Element {
	st := ui.Style{Width: s.Px(p.Size), Height: s.Px(p.Size), Radius: p.Size / 2, Justify: s.Center, Align: s.Center}
	gradient := p.Gradient && p.Background.A > 0
	if !gradient {
		st.Background = p.Background
		if p.Border.A != 0 {
			st.BorderWidth, st.BorderColor = 1, p.Border
		}
	}
	box := ui.Box().Style(st)
	if p.Key != nil {
		box.Key(p.Key)
	}
	if gradient {
		box.Draw(func(painter *ui.Painter, r ui.Rect) {
			var top, bottom s.Color
			if float32(p.Background.A)/255 < 0.9 {
				top = p.Background
				bottom = p.Background.Alpha(0.45)
			} else {
				top = p.Background.Mix(ColorSurfaceCardLight, 0.14)
				bottom = p.Background.Mix(ColorSurfaceCanvasDark, 0.16)
			}
			painter.FillGradient(r, ui.LinearGradient{
				Angle: 135,
				Stops: []ui.GradientStop{{Color: top, At: 0}, {Color: bottom, At: 1}},
			}, r.W/2)
			if p.Border.A > 0 {
				painter.Border(ui.Rect{X: r.X + 0.5, Y: r.Y + 0.5, W: r.W - 1, H: r.H - 1}, p.Border, 1, (r.W-1)/2)
			}
		})
	}
	box.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(ui.Style{Width: s.Px(p.Size * 0.66), Height: s.Px(p.Size * 0.66), TextColor: p.Foreground})
			return
		}
		text := p.Text
		if text == "" {
			for _, r := range strings.TrimSpace(p.Name) {
				text = string(r)
				break
			}
		}
		if text != "" {
			ui.Text(text).Style(ui.Style{FontSize: p.FontSize, FontWeight: 600, TextColor: p.Foreground})
		}
	})
	return box
}
