package mcodeui

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 预设返回 ui.Style 片段（Transition + Enter + Exit），调用方用 Style.With 合并：
//
//	ui.Style{Width: s.Fill}.With(motionCollapse())
//
// 减少动效开启时返回零 Style：没有过渡，状态与挂载卸载直接到终点。
// 预设按构建时的开关值生成（reduceMotionPeek），可以在视图体里直接调用。
// Style 以指针持有 Transition/Enter/Exit 并按地址入表，所以静态预设都是包级变量，每次返回同一个指针。

var (
	springSnappy = ui.Animation{Spring: ui.SpringOptions{Duration: DurSheet, Bounce: 0.15}}
	springGentle = ui.Animation{Spring: ui.SpringOptions{Duration: DurSlow, Bounce: 0}}
)

// motionCollapsed 是折叠入场/离场的样式：占位收到 0 并淡出。
var motionCollapsed = &ui.Style{Collapse: true, Opacity: s.Frac(0)}

var (
	motionPressStyle = ui.Style{Transition: &ui.Transition{Animation: springSnappy, Pose: true}}
	motionHoverStyle = ui.Style{Transition: &ui.Transition{Animation: springGentle, Pose: true}}

	motionDialogStyle = ui.Style{
		Transition: &ui.Transition{
			Animation: springGentle, Colors: true, Opacity: true, Pose: true, ExitDuration: DurSnap, ExitEase: EaseOut,
		},
		Enter: &ui.Style{Pose: s.Pose{Y: motionRiseOffset, Scale: 0.98}, Opacity: s.Frac(0)},
		Exit:  &ui.Style{Pose: s.Pose{Y: motionRiseOffset, Scale: 0.99}, Opacity: s.Frac(0)},
	}
	motionCollapseStyle = ui.Style{
		Transition: &ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Colors: true, Opacity: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		},
		Enter: motionCollapsed,
		Exit:  motionCollapsed,
	}
	motionListItemStyle = ui.Style{
		Transition: &ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		},
		Enter: &ui.Style{Pose: s.Pose{Y: motionRiseOffset}, Opacity: s.Frac(0), Collapse: true},
		Exit:  &ui.Style{Pose: s.Pose{Y: -motionRiseOffset}, Opacity: s.Frac(0), Collapse: true},
	}
	motionToastStyle = ui.Style{
		Transition: &ui.Transition{
			Animation: ui.Animation{Duration: DurSheet, Ease: EaseOut}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		},
		Enter: &ui.Style{Pose: s.Pose{Y: 2 * motionRiseOffset}, Opacity: s.Frac(0)},
		Exit:  &ui.Style{Pose: s.Pose{Y: motionRiseOffset}, Opacity: s.Frac(0)},
	}
	motionFeedbackStyle = ui.Style{
		Transition: &ui.Transition{Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true},
	}
	motionCapsuleStyle = ui.Style{
		Transition: &ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		},
		Enter: &ui.Style{Pose: s.Pose{Scale: 0.96}, Opacity: s.Frac(0)},
		Exit:  &ui.Style{Pose: s.Pose{Scale: 0.96}, Opacity: s.Frac(0)},
	}
	motionSidePanelStyles = [2]ui.Style{motionSidePanelStyle(100), motionSidePanelStyle(-100)}
)

func motionSidePanelStyle(x float32) ui.Style {
	edge := &ui.Style{Pose: s.Pose{XPercent: x}}
	return ui.Style{
		Transition: &ui.Transition{
			Animation: ui.Animation{Duration: DurSheet, Ease: EaseSnap}, Colors: true, Pose: true,
			ExitDuration: DurBase, ExitEase: EaseOut,
		},
		Enter: edge,
		Exit:  edge,
	}
}

// motionStyle 返回减少动效下为零值的预设。
func motionStyle(st ui.Style) ui.Style {
	if reduceMotionPeek() {
		return ui.Style{}
	}
	return st
}

// motionTransition 把调用方自定义的过渡和入场/离场样式包成预设（减少动效下为零 Style）。
// 每次调用都新建指针；调用方应只在构建时调用一次，不要放进会重复执行的 Style 函数。
func motionTransition(t ui.Transition, enter, exit *ui.Style) ui.Style {
	return motionStyle(ui.Style{Transition: &t, Enter: enter, Exit: exit})
}

// motionPressScale 按按下状态给出缩放：放进 Style 函数里，随 pressed 重新求值。
//
//	btn.Style(func() ui.Style { return base.With(motionPressScale(!busy && btn.Pressed())) })
func motionPressScale(pressed bool) ui.Style {
	return motionScale(motionPressStyle, pressed, 0.975)
}

// motionHoverScale 按悬停状态给出缩放，用法同 motionPressScale。
func motionHoverScale(hovered bool) ui.Style {
	return motionScale(motionHoverStyle, hovered, 1.015)
}

func motionScale(base ui.Style, on bool, scale float32) ui.Style {
	if reduceMotionPeek() {
		return ui.Style{}
	}
	base.Pose = s.Pose{Scale: 1}
	if on {
		base.Pose.Scale = scale
	}
	return base
}

// motionNumber 是数字滚动的两条进度：roll 管位移，fade 管进出字符的淡入淡出。
// 在组件里创建一次；数字变化时调 Play。在 Draw 里读 roll.Peek()/fade.Peek()，
// 在 ui.Effect 里读 Get() 并 Repaint。
type motionNumber struct{ roll, fade *ui.Animated }

func newMotionNumber() *motionNumber {
	return &motionNumber{
		roll: ui.NewAnimated(1, ui.Animation{Duration: motionRoll, Ease: motionEaseEmphasis}),
		fade: ui.NewAnimated(1, ui.Animation{Duration: motionRollFade, Ease: ui.Linear}),
	}
}

// Play 从头滚动一次；减少动效时直接落在终点。
func (n *motionNumber) Play() {
	if reduceMotionPeek() {
		n.roll.Jump(1)
		n.fade.Jump(1)
		return
	}
	n.roll.Jump(0)
	n.fade.Jump(0)
	n.roll.Set(1)
	n.fade.Set(1)
}

// motionEnter 返回第 index 项的入场进度（0→1，按序交错延迟）：在组件里创建一次，放进 Style 函数里读 Get()。
// 减少动效时直接是 1。
func motionEnter(index int) *ui.Animated {
	if reduceMotionPeek() {
		return ui.NewAnimated(1, springGentle)
	}
	return ui.Keyframes([]ui.Keyframe{{Value: 0}, {At: DurBase, Value: 1, Ease: EaseSnap}},
		ui.KeyframeOptions{Delay: staggerDelayFor(min(max(index, 0), staggerLimit), staggerStep)})
}

// motionKeyframes 返回关键帧动画；减少动效时直接落在最后一帧。
func motionKeyframes(frames []ui.Keyframe, opts ...ui.KeyframeOptions) *ui.Animated {
	if reduceMotionPeek() {
		return ui.NewAnimated(frames[len(frames)-1].Value, springGentle)
	}
	return ui.Keyframes(frames, opts...)
}

var (
	motionPopoverMu     sync.Mutex
	motionPopoverStyles = map[float32]ui.Style{}
)

// motionPopover 是浮层升起并淡入；同一个 offsetY 复用同一份样式。
func motionPopover(offsetY float32) ui.Style {
	motionPopoverMu.Lock()
	defer motionPopoverMu.Unlock()
	st, ok := motionPopoverStyles[offsetY]
	if !ok {
		st = ui.Style{
			Transition: &ui.Transition{
				Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
				ExitDuration: DurFast, ExitEase: EaseOut,
			},
			Enter: &ui.Style{Pose: s.Pose{Y: offsetY, Scale: 0.98}, Opacity: s.Frac(0)},
			Exit:  &ui.Style{Pose: s.Pose{Y: offsetY, Scale: 0.99}, Opacity: s.Frac(0)},
		}
		motionPopoverStyles[offsetY] = st
	}
	return motionStyle(st)
}

func motionDialog() ui.Style { return motionStyle(motionDialogStyle) }

func motionSidePanel(fromLeft bool) ui.Style {
	if fromLeft {
		return motionStyle(motionSidePanelStyles[1])
	}
	return motionStyle(motionSidePanelStyles[0])
}

func motionCollapse() ui.Style { return motionStyle(motionCollapseStyle) }

func motionListItem() ui.Style { return motionStyle(motionListItemStyle) }

func motionToast() ui.Style { return motionStyle(motionToastStyle) }

func motionFeedback() ui.Style { return motionStyle(motionFeedbackStyle) }

func motionCapsule() ui.Style { return motionStyle(motionCapsuleStyle) }
