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
var tabButtonMotionStyle = ui.Style{
	Transition: &ui.Transition{
		Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	},
	Enter: motionListItemStyle.Enter,
	Exit:  motionListItemStyle.Exit,
}

func TabButton(p TabButtonProps, body func()) ui.Element {
	btn := ui.ButtonBase().Label(p.Label).Style(func() ui.Style {
		st := ui.Style{Radius: RadiusSM, Padding: s.Pad(Space1, Space2), NoShrink: true}
		if isOn(p.Active) {
			st.Background = ThemeSelected()
		} else {
			st.Hover = &ui.Style{Background: ThemeHover()}
		}
		return st.With(motionStyle(tabButtonMotionStyle))
	})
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
		ui.Text(p.Label).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1}
		})
	})
	return btn
}
