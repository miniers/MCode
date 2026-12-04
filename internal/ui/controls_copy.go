package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type CopyButtonMode int

const (
	CopyInline CopyButtonMode = iota
	CopyIcon
	CopyText
)

type CopyButtonProps struct {
	Key                  any
	Label, Tooltip, Text string
	Value                func() string
	Mode                 CopyButtonMode
	Copied, Disabled     func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
	OnCopy               func()
}

func CopyButton(p CopyButtonProps) ui.Element {
	c := ui.Current()
	disabled := func() bool { return isOn(p.Disabled) }
	button := ui.ButtonBase().Label(p.Label).Tooltip(p.Tooltip).Disabled(disabled).Style(func() ui.Style {
		color := ThemeSecondaryText()
		if p.Mode == CopyText && !disabled() {
			color = ThemeAccent()
		}
		if isOn(p.Copied) {
			color = ThemeSuccess()
		}
		st := ui.Style{
			Height: s.Px(uiSize(ControlXS)), Padding: s.Pad(Space0, Space2), Radius: RadiusSM, Gap: Space1, Align: s.Center,
			TextColor: color,
		}
		if p.Mode == CopyIcon {
			st.Width, st.Justify = s.Px(ControlXS), s.Center
		}
		if !disabled() {
			st.Hover = &ui.Style{Background: ThemeHover()}
		}
		return st.With(motionFeedback())
	})
	if p.Key != nil {
		button.Key(p.Key)
	}
	if p.Value != nil {
		button.OnClick(func() {
			c.WriteClipboard(p.Value())
			if p.OnCopy != nil {
				p.OnCopy()
			}
		})
	}
	return button.Children(func() {
		if p.Mode != CopyText {
			// 复制成功的对勾淡入；减少动效时 motionTransition 返回零样式。
			copiedIn := motionTransition(ui.Transition{
				Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true, Opacity: true,
			}, &ui.Style{Opacity: s.Frac(0)}, nil)
			iconSize := ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM)}
			if p.Copied == nil {
				ui.Icon(IconCopy()).Key("复制图标").Style(iconSize).Label(locale.T("miscCopyIconLabel"))
			} else {
				ui.Show(p.Copied, func() {
					ui.Icon(IconCheck()).Key("复制成功").Style(iconSize.With(copiedIn)).Label(locale.T("miscCopiedIconLabel"))
				}, func() {
					ui.Icon(IconCopy()).Key("复制图标").Style(iconSize.With(motionFeedback())).Label(locale.T("miscCopyIconLabel"))
				})
			}
		}
		if p.Mode != CopyIcon && p.Text != "" {
			ui.Text(p.Text).Style(func() ui.Style {
				return ui.Style{FontSize: uiFont(TypeCaption)}.With(motionFeedback())
			})
		}
	})
}
