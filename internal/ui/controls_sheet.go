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
	Transition s.Attr
}

// settingsSheetTransition 返回设置弹窗的进出场样式；每次调用新建指针，只在构建时调用一次。
func settingsSheetTransition() s.Attr {
	return motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurSheet, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	},
		s.Of(s.Y(Space3), s.Scale(0.985), s.Opacity(0)),
		s.Of(s.Y(Space3), s.Scale(0.99), s.Opacity(0)))
}

// Sheet 渲染弹窗卡片；弹窗在 Open 为 true 时挂载。返回值是挂载时 Open 已为 true 的卡片，否则是零值元素。
func Sheet(p SheetProps, body func()) ui.Element {
	if p.Open == nil {
		return ui.Element{}
	}
	size := ui.Current().Size()
	motion := motionDialog()
	if p.Transition != (s.Attr{}) {
		motion = p.Transition
	}
	backdropMotion := motionTransition(ui.Transition{
		Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true,
		ExitDuration: DurSnap, ExitEase: EaseOut,
	}, s.Opacity(0), s.Opacity(0))
	var card ui.Element
	ui.DialogBase(p.Open, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Align(s.Center), s.Justify(s.Center), s.Background(s.RGBA(0, 0, 0, ScrimOpacity)), backdropMotion)
		if p.PanelKey != "" {
			panel.Key(p.PanelKey)
		}
		if p.PanelLabel != "" {
			panel.Label(p.PanelLabel)
		}
		maxW := func() float32 { return max(0, size.Get().Width-modalDragPanelInset) }
		maxH := func() float32 { return max(0, size.Get().Height-modalDragPanelInset) }
		limitAttr := s.Of(s.MaxWidth(maxW), s.MaxHeight(maxH))
		if p.Key != "" {
			modalDragPanel(p.Key, panel, limitAttr)
		} else {
			panel.Style(limitAttr)
		}
		cardStyle := s.Of(
			motion,
			s.Radius(RadiusLG), s.Background(s.Palette.Background), s.BorderWidth(Hairline), s.BorderColor(s.Palette.Text.Alpha(0.10)),
			elevationShadowAttr(ElevDialog), limitAttr,
		)
		if p.Width > 0 {
			cardStyle = s.Of(cardStyle, s.Width(p.Width))
		}
		if p.Height > 0 {
			cardStyle = s.Of(cardStyle, s.Height(p.Height))
		}
		card = ui.Column().Style(cardStyle)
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
