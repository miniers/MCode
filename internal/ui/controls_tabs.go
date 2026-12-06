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

// tabButtonMotionStyle 是页签按钮的过渡：颜色用反馈时长，进出场沿用列表项的位移与淡入淡出。
var tabButtonMotionStyle = s.Of(
	ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	}),
	s.Enter(motionListItemEnter),
	s.Exit(motionListItemExit),
)

func TabButton(p TabButtonProps, body func()) ui.Element {
	btn := ui.ButtonBase().Label(p.Label).Style(motionStyle(tabButtonMotionStyle), s.Dynamic(func() s.Attr {
		st := s.Of(s.Radius(RadiusSM), s.Padding(Space1, Space2), s.NoShrink(true))
		if isOn(p.Active) {
			st = s.Of(st, s.Background(ThemeSelected()))
		} else {
			st = s.Of(st, s.Hover(s.Background(ThemeHover())))
		}
		return st
	}))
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
		ui.Text(p.Label).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemePrimaryText()), s.SingleLine(true))
		}))
	})
	return btn
}
