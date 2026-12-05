package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type ButtonVariant int

const (
	ButtonPrimary ButtonVariant = iota
	ButtonSecondary
	ButtonGhost
	ButtonDanger
)

type ButtonOpts struct {
	Key      any
	Text     string
	Icon     *ui.SVG
	Label    string
	Variant  ButtonVariant
	Size     float32
	Muted    bool        // 前景用次要文字色，用于消息操作栏这类淡色按钮
	Disabled func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
	Loading  func() bool // 同 Disabled
	OnClick  func()
	Tooltip  string
}

type ButtonProps = ButtonOpts

type IconButtonProps struct {
	Key      any
	Icon     *ui.SVG
	Label    string // 必填；为空时依次使用 Tooltip 和「按钮」。
	Size     float32
	Variant  ButtonVariant
	Muted    bool        // 前景用次要文字色，用于消息操作栏这类淡色按钮
	Active   func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
	Disabled func() bool // 同 Active
	Loading  func() bool // 同 Active
	OnClick  func()
	Tooltip  string
}

// isOn 读取可变布尔属性，nil 为否。在 Style 函数、Show、Dynamic 里调用会被追踪。
func isOn(f func() bool) bool { return f != nil && f() }

func (s *chatState) setWindowActive(active bool) {
	if s.windowActive.Swap(active) != active {
		s.invalidate()
	}
}

func buttonSize(size float32) float32 {
	switch size {
	case ControlXS, ControlSM, ControlMD, ControlLG:
		return size
	default:
		return ControlMD
	}
}

// inactiveAccentAlpha 是窗口失焦时强调色的叠加比例。
const inactiveAccentAlpha float32 = 0.18

// inactiveAccentFor 按窗口聚焦状态降级强调色：失焦时退为三级文本色的低透明叠加。
func inactiveAccentFor(active bool, accent, tertiary style.Color) style.Color {
	if !active {
		return tertiary.Alpha(inactiveAccentAlpha)
	}
	return accent
}

// inactiveAccent 用指定窗口的聚焦状态降级强调色。
func inactiveAccent(win bool, accent style.Color) style.Color {
	return inactiveAccentFor(win, accent, ThemeTertiaryText())
}

func buttonPrimaryColor(active bool, accent, tertiary style.Color) style.Color {
	return inactiveAccentFor(active, accent, tertiary)
}

const (
	dangerBaseAlpha  = 0.10
	dangerHoverAlpha = 0.16
	dangerPressAlpha = 0.22
)

type buttonColors struct {
	accent, accentHover, accentPressed, tertiary  style.Color
	overlaySelected, overlayHover, overlayPressed style.Color
	danger                                        style.Color
}

func buttonOverlay(base, overlay style.Color) style.Color {
	alpha := float32(overlay.A) / 255
	baseAlpha := float32(base.A) / 255
	combined := alpha + baseAlpha*(1-alpha)
	if combined == 0 {
		return style.Transparent
	}
	color := base.Mix(overlay, alpha/combined)
	color.A = uint8(combined*255 + 0.5)
	return color
}

func buttonBackground(variant ButtonVariant, active, windowActive bool, hover, press float32, colors buttonColors) style.Color {
	if variant == ButtonPrimary {
		bg := buttonPrimaryColor(windowActive, colors.accent, colors.tertiary)
		if windowActive {
			bg = bg.Mix(colors.accentHover, hover).Mix(colors.accentPressed, press)
		}
		return bg
	}
	bg := style.Transparent
	if variant == ButtonDanger {
		bg = colors.danger.Alpha(dangerBaseAlpha)
	}
	if active {
		bg = colors.overlaySelected
	}
	if variant == ButtonDanger {
		hoverColor, pressColor := colors.danger.Alpha(dangerHoverAlpha), colors.danger.Alpha(dangerPressAlpha)
		if active {
			hoverColor = buttonOverlay(bg, hoverColor)
			pressColor = buttonOverlay(bg, pressColor)
		}
		return bg.Mix(hoverColor, hover).Mix(pressColor, press)
	}
	return bg.Mix(buttonOverlay(bg, colors.overlayHover), hover).Mix(buttonOverlay(bg, colors.overlayPressed), press)
}

func buttonForeground(variant ButtonVariant, muted, disabled bool, primary, secondary, tertiary, onAccent, danger style.Color) style.Color {
	if disabled {
		return tertiary
	}
	switch variant {
	case ButtonPrimary:
		return onAccent
	case ButtonDanger:
		return danger
	}
	if muted {
		return secondary
	}
	return primary
}

func Button(p ButtonOpts) ui.Element {
	return renderButton(p, false, nil)
}

func IconButton(p IconButtonProps) ui.Element {
	if p.Label == "" {
		p.Label = p.Tooltip
		if p.Label == "" {
			p.Label = locale.T("miscButtonLabel")
		}
	}
	return renderButton(ButtonOpts{
		Key: p.Key, Icon: p.Icon, Label: p.Label, Size: p.Size,
		Variant: p.Variant, Muted: p.Muted, Disabled: p.Disabled, Loading: p.Loading,
		OnClick: p.OnClick, Tooltip: p.Tooltip,
	}, true, p.Active)
}

// buttonMotionStyle 让按钮的底色与按下缩放一起过渡；减少动效时用 motionStyle 清零。
var buttonMotionStyle = ui.Animate(&ui.Transition{
	Animation: ui.Animation{Duration: DurFast, Ease: EaseSnap}, Colors: true, Pose: true,
})

const buttonPressScale = 0.975

func renderButton(p ButtonOpts, iconOnly bool, active func() bool) ui.Element {
	size := buttonSize(p.Size)
	pad, radius, font, iconSize := Space3, RadiusMD, TypeBody, IconMD
	switch size {
	case ControlXS:
		pad, radius, font, iconSize = Space2, RadiusSM, TypeCaption, IconSM
	case ControlSM:
		pad, radius, font, iconSize = Space3, RadiusSM, TypeFootnote, IconSM
	case ControlLG:
		pad = Space4
	}
	label := p.Label
	if label == "" {
		label = p.Text
	}
	disabled := func() bool { return isOn(p.Disabled) || isOn(p.Loading) }
	// mygo 的 Tooltip 会跳过禁用的元素；可能被禁用的按钮带 Tooltip 时，包一层未禁用容器承载它，布局尺寸仍跟随按钮。
	wrapTooltip := p.Disabled != nil && p.Tooltip != ""
	fg := func() style.Color {
		return buttonForeground(
			p.Variant, p.Muted, isOn(p.Disabled),
			ThemePrimaryText(), ThemeSecondaryText(), ThemeTertiaryText(),
			ThemeOnAccent(), ThemeDanger(),
		)
	}
	// 布局尺寸等于视觉尺寸：底框自身就是绘制矩形，也不再撑大所在行。
	// mygo 没有不占布局的扩展命中区，所以命中区只能等于 Size。
	build := func() ui.Element {
		winActive := ui.Current().WindowActive()
		b := ui.ButtonBase().Label(label).Disabled(disabled).Style(style.Dynamic(func() style.Attr {
			off := disabled()
			colors := buttonColors{
				accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
				tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
				overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
			}
			on, win := isOn(active), winActive.Get()
			st := style.Of(
				style.Height(size), style.Radius(radius), style.Gap(Space2), style.TextColor(fg()),
				style.Background(buttonBackground(p.Variant, on, win, 0, 0, colors)),
			)
			if iconOnly {
				st = style.Of(st, style.Width(size))
			} else {
				st = style.Of(st, style.Padding(0, pad))
			}
			if p.Variant == ButtonSecondary {
				st = style.Of(st, style.BorderWidth(1), style.BorderColor(ThemeBorder()))
			}
			still := reduceMotion()
			if !still {
				st = style.Of(st, motionStyle(buttonMotionStyle))
				st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
			}
			if !off {
				pressedBg := style.Background(buttonBackground(p.Variant, on, win, 1, 1, colors))
				st = style.Of(st, style.Hover(style.Background(buttonBackground(p.Variant, on, win, 1, 0, colors))))
				if !still {
					st = style.Of(st, style.Pressed(pressedBg, style.Scale(buttonPressScale)))
				} else {
					st = style.Of(st, style.Pressed(pressedBg))
				}
			}
			return st
		}))
		switch {
		case wrapTooltip:
			b.Description(func() string {
				if disabled() {
					return p.Tooltip
				}
				return ""
			})
		case p.Tooltip != "":
			b.Tooltip(p.Tooltip)
		case iconOnly:
			b.Tooltip(label)
		}
		if p.OnClick != nil {
			b.OnClick(p.OnClick)
		}
		focusRing(b)
		b.Children(func() {
			icon := func() {
				if p.Icon != nil {
					ui.Icon(p.Icon).Style(style.Width(iconSize), style.Height(iconSize))
				}
			}
			if p.Loading != nil {
				ui.Show(p.Loading, func() {
					ui.Dynamic(func() { LoadingIndicator(nil, "", iconSize, fg()) })
				}, icon)
			} else {
				icon()
			}
			if p.Text != "" {
				ui.Text(p.Text).Style(style.FontSize(font))
			}
		})
		return b
	}
	if !wrapTooltip {
		b := build()
		if p.Key != nil {
			b.Key(p.Key)
		}
		return b
	}
	wrapStyle := style.NoShrink(true)
	if iconOnly {
		wrapStyle = style.Of(wrapStyle, style.Width(size))
	}
	wrap := ui.Box().Style(wrapStyle).Tooltip(p.Tooltip)
	if p.Key != nil {
		wrap.Key(p.Key)
	}
	return wrap.Children(func() { build() })
}

// focusRing 让元素的键盘焦点环用强调色；环本身由引擎在键盘聚焦时绘制。
func focusRing(e ui.Element) {
	ui.Effect(func() { e.FocusRingColor(ThemeAccent()) })
}
