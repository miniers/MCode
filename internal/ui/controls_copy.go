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
	colorFn := func() s.Color {
		if isOn(p.Copied) {
			return ThemeSuccess()
		}
		if p.Mode == CopyText && !disabled() {
			return ThemeAccent()
		}
		return ThemeSecondaryText()
	}
	base := s.Of(
		s.Height(uiSizeBind(ControlXS)), s.Padding(Space0, Space2), s.Radius(RadiusSM), s.Gap(Space1), s.Align(s.Center),
		s.TextColor(colorFn),
	)
	if p.Mode == CopyIcon {
		base = s.Of(base, s.Width(ControlXS), s.Justify(s.Center))
	}
	button := ui.ButtonBase().Label(p.Label).Tooltip(p.Tooltip).Disabled(disabled).Style(
		base,
		s.When(func() bool { return !disabled() }, s.Hover(s.Background(s.Palette.Text.Alpha(0.08)))),
		s.When(func() bool { return !reduceMotion() }, motionFeedbackStyle),
	)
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
			}, s.Opacity(0), s.Attr{})
			iconSize := s.Of(s.Width(IconSM), s.Height(IconSM))
			if p.Copied == nil {
				ui.Icon(IconCopy()).Key("复制图标").Style(iconSize).Label(locale.T("miscCopyIconLabel"))
			} else {
				ui.Show(p.Copied, func() {
					ui.Icon(IconCheck()).Key("复制成功").Style(iconSize, copiedIn).Label(locale.T("miscCopiedIconLabel"))
				}, func() {
					ui.Icon(IconCopy()).Key("复制图标").Style(iconSize, motionFeedback()).Label(locale.T("miscCopyIconLabel"))
				})
			}
		}
		if p.Mode != CopyIcon && p.Text != "" {
			ui.Text(p.Text).Style(s.FontSize(uiFontBind(TypeCaption)), s.When(func() bool { return !reduceMotion() }, motionFeedbackStyle))
		}
	})
}
