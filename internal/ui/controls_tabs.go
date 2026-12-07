package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type TabButtonProps struct {
	Key     any
	Label   string
	Tooltip string
	Active  func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
}

func TabButton(p TabButtonProps, body func()) ui.Element {
	activeFn := func() bool { return isOn(p.Active) }
	inactiveFn := func() bool { return !isOn(p.Active) }
	btn := ui.ButtonBase().Label(p.Label).Style(
		s.When(func() bool { return !reduceMotion() }, tabButtonMotionStyle),
		s.Radius(RadiusSM), s.Padding(Space1, Space2), s.NoShrink(true),
		s.When(activeFn, s.Background(s.Palette.Text.Alpha(0.12))),
		s.When(inactiveFn, s.Hover(s.Background(s.Palette.Text.Alpha(0.08)))),
	)
	if p.Key != nil {
		btn.Key(p.Key)
	}
	if p.Tooltip != "" {
		btn.Tooltip(p.Tooltip)
	}
	btn.Children(func() {
		if body != nil {
			body()
			return
		}
		ui.Text(p.Label).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Text), s.SingleLine(true))
	})
	return btn
}
