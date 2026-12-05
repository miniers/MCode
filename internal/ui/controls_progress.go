package mcodeui

import (
	"fmt"
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type ProgressBarProps struct {
	Key   any
	Label string
	// Ratio 返回 0 到 1 的进度：传 sig.Get 或闭包；nil 为 0。
	Ratio       func() float32
	Height      float32
	Track, Fill s.Color
}

func ProgressBar(p ProgressBarProps) ui.Element {
	ratio := func() float32 {
		if p.Ratio == nil {
			return 0
		}
		v := p.Ratio()
		if math.IsNaN(float64(v)) {
			return 0
		}
		return max(0, min(1, v))
	}
	// 减少动效时 motionAnimateTo 直接跳到目标。
	shown := motionAnimateTo(ratio, DurBase, EaseOut)
	track := ui.Row().Style(s.Width(s.Fill), s.Height(p.Height), s.Radius(RadiusPill), s.Background(p.Track)).
		Label(func() string { return fmt.Sprintf("%s %.0f%%", p.Label, ratio()*100) })
	if p.Key != nil {
		track.Key(p.Key)
	}
	return track.Children(func() {
		ui.Show(func() bool { return shown.Get() > 0 }, func() {
			ui.Box().Label(locale.T("miscProgressFillLabel", "label", p.Label)).Style(s.Dynamic(func() s.Attr {
				return s.Of(s.Width(0), s.Height(p.Height), s.Radius(RadiusPill), s.Grow(min(1, shown.Get())), s.Background(p.Fill))
			}))
		})
		ui.Box().Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Width(0), s.Height(p.Height), s.Grow(1-max(0, min(1, shown.Get()))))
		}))
	})
}
