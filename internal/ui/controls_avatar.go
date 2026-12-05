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
	st := s.Of(s.Width(p.Size), s.Height(p.Size), s.Radius(p.Size/2), s.Justify(s.Center), s.Align(s.Center))
	gradient := p.Gradient && p.Background.A > 0
	if !gradient {
		st = s.Of(st, s.Background(p.Background))
		if p.Border.A != 0 {
			st = s.Of(st, s.BorderWidth(1), s.BorderColor(p.Border))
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
			ui.Icon(p.Icon).Style(s.Width(p.Size*0.66), s.Height(p.Size*0.66), s.TextColor(p.Foreground))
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
			ui.Text(text).Style(s.FontSize(p.FontSize), s.FontWeight(600), s.TextColor(p.Foreground))
		}
	})
	return box
}
