package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type SheetProps struct {
	Key, PanelKey, PanelLabel, CardKey, Label string
	Open                                      *ui.Signal[bool]
	Width, Height                             float32
	// Transition 是卡片的进出场样式（Transition、Enter、Exit）；nil 用 motionDialog()。
	Transition *ui.Style
}

// settingsSheetTransition 返回设置弹窗的进出场样式；每次调用新建指针，只在构建时调用一次。
func settingsSheetTransition() ui.Style {
	return motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurSheet, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	},
		&ui.Style{Pose: s.Pose{Y: Space3, Scale: 0.985}, Opacity: s.Frac(0)},
		&ui.Style{Pose: s.Pose{Y: Space3, Scale: 0.99}, Opacity: s.Frac(0)})
}

// Sheet 渲染弹窗卡片；弹窗在 Open 为 true 时挂载。返回值是挂载时 Open 已为 true 的卡片，否则是零值元素。
func Sheet(p SheetProps, body func()) ui.Element {
	if p.Open == nil {
		return ui.Element{}
	}
	size := ui.Current().Size()
	motion := motionDialog()
	if p.Transition != nil {
		motion = *p.Transition
	}
	backdropMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	}, &ui.Style{Opacity: s.Frac(0)}, &ui.Style{Opacity: s.Frac(0)})
	var card ui.Element
	ui.DialogBase(p.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(ui.Style{Align: s.Center, Justify: s.Center, Background: s.RGBA(0, 0, 0, ScrimOpacity)}.With(backdropMotion))
		if p.PanelKey != "" {
			panel.Key(p.PanelKey)
		}
		if p.PanelLabel != "" {
			panel.Label(p.PanelLabel)
		}
		limit := func() ui.Style {
			sz := size.Get()
			return ui.Style{MaxWidth: s.Px(max(0, sz.Width-modalDragPanelInset)), MaxHeight: s.Px(max(0, sz.Height-modalDragPanelInset))}
		}
		if p.Key != "" {
			modalDragPanel(p.Key, panel, limit)
		} else {
			panel.Style(limit)
		}
		card = ui.Column().Style(func() ui.Style {
			st := ui.Style{
				Radius: RadiusLG, Background: ThemeWindowBg(), BorderWidth: Hairline, BorderColor: ThemeHairline(),
				Shadows: elevationShadows(ElevDialog),
			}.With(limit()).With(motion)
			if p.Width > 0 {
				st.Width = s.Px(p.Width)
			}
			if p.Height > 0 {
				st.Height = s.Px(p.Height)
			}
			return st
		})
		if p.CardKey != "" {
			card.Key(p.CardKey)
		}
		if p.Label != "" {
			card.Label(p.Label)
		}
		card.Children(func() {
			if body != nil {
				body()
			}
		})
	})
	return card
}
