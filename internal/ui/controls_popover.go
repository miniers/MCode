package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type PopoverAlign int

const (
	BelowStart PopoverAlign = iota
	BelowEnd
	AboveStart
	AboveEnd
)

type PopoverProps struct {
	Key       any
	Open      *ui.Signal[bool]
	Align     PopoverAlign
	Width     float32
	MaxWidth  float32
	MaxHeight float32
	OnDismiss func()
}

type anchoredPopoverProps struct {
	Key                           any
	Open                          *ui.Signal[bool]
	Align                         PopoverAlign
	MinWidth, MaxWidth, MaxHeight float32
	OnDismiss                     func()
}

// togglePopoverOpen 切换浮层开合状态，返回调用后浮层是否处于打开状态。
// 框架的 PopoverBase 对锚点上的按下不做关闭，所以锚点的 OnClick 直接取反即可，
// 不会出现「先关后开」。
func togglePopoverOpen(open *ui.Signal[bool]) bool {
	if open == nil {
		return false
	}
	on := !open.Peek()
	open.Set(on)
	return on
}

func popoverPlacement(align PopoverAlign) ui.Placement {
	switch align {
	case BelowEnd:
		return ui.Placement{Side: ui.SideBottom, Align: s.End, Offset: Space1}
	case AboveStart:
		return ui.Placement{Side: ui.SideTop, Align: s.Start, Offset: Space1}
	case AboveEnd:
		return ui.Placement{Side: ui.SideTop, Align: s.End, Offset: Space1}
	default:
		return ui.Placement{Side: ui.SideBottom, Align: s.Start, Offset: Space1}
	}
}

// anchoredPopover 在 open 为 true 时把 content 挂在 anchor 旁的面板里，面板只带尺寸约束与升起动效，
// 外观由 content 里的卡片承担。必须在组件挂载时调用一次（不是每次状态变化时）。
// OnDismiss 在 open 由开变关时调用：点外部、Esc 与调用方自己关闭都算，调用方的回调需要幂等。
// 点外部的那一次按下只关闭浮层，不会触发下面的控件。
func anchoredPopover(anchor ui.Element, p anchoredPopoverProps, content func(ui.Element)) {
	if p.Open == nil {
		return
	}
	if p.OnDismiss != nil {
		ui.Watch(p.Open.Get, func(open, wasOpen bool) {
			if wasOpen && !open {
				p.OnDismiss()
			}
		})
	}
	placement := popoverPlacement(p.Align)
	placement.SwallowOutside = true
	ui.PopoverBase(anchor, p.Open, func(panel ui.Element) {
		if p.Key != nil {
			panel.Key(p.Key)
		}
		// 写进底座样式，content 里对 panel 再调 .Style 会合并其上而不是覆盖。
		panel.BaseStyle(
			s.MinWidth(lengthOrZero(p.MinWidth)),
			s.MaxWidth(lengthOrZero(p.MaxWidth)),
			s.MaxHeight(lengthOrZero(p.MaxHeight)), motionPopover(popoverRiseOffset(p.Align)),
		)
		if content != nil {
			content(panel)
		}
	}, placement)
}

// lengthOrZero 把大于 0 的 DIP 值换成 Length，否则返回「未设置」。
func lengthOrZero(v float32) s.Length {
	if v > 0 {
		return s.Px(v)
	}
	return 0
}

// popoverCardLook 是弹出层卡片的外观（圆角、表面底色、边框与阴影）。
func popoverCardLook() s.Attr {
	return s.Of(
		s.Radius(RadiusLG),
		s.Background(s.Palette.Inverse),
		s.BorderWidth(Hairline),
		s.BorderColor(s.Palette.Text.Alpha(0.10)),
		elevationShadowAttr(ElevPopover),
	)
}

// popoverCardStyle 把卡片外观写进元素的底座样式；先于元素自己的 .Style 调用（见 popoverCard）。
func popoverCardStyle(card ui.Element) ui.Element {
	return card.BaseStyle(popoverCardLook())
}

func PopoverCard(anchor ui.Element, p PopoverProps, content func()) {
	anchoredPopover(anchor, anchoredPopoverProps{Key: p.Key, Open: p.Open, Align: p.Align, MaxWidth: p.MaxWidth, MaxHeight: p.MaxHeight, OnDismiss: p.OnDismiss}, func(_ ui.Element) {
		look := s.Of(popoverCardLook(),
			s.Padding(Space2),
			s.Width(lengthOrZero(p.Width)),
			s.MaxWidth(lengthOrZero(p.MaxWidth)),
			s.MaxHeight(lengthOrZero(p.MaxHeight)))
		ui.Column().Style(look).Children(func() {
			if content != nil {
				content()
			}
		})
	})
}
