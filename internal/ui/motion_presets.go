package mcodeui

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 预设返回 s.Attr 片段（Animate + Enter + Exit），调用方传给 .Style(...) 或 s.Of(...) 合并：
//
//	.Style(s.Width(s.Fill), motionCollapse())
//
// 减少动效开启时返回零 Style：没有过渡，状态与挂载卸载直接到终点。
// 预设按构建时的开关值生成（reduceMotionPeek），可以在视图体里直接调用。
// Style 以指针持有 Transition/Enter/Exit 并按地址入表，所以静态预设都是包级变量，每次返回同一个指针。

var (
	springSnappy = ui.Animation{Spring: ui.SpringOptions{Duration: DurSheet, Bounce: 0.15}}
	springGentle = ui.Animation{Spring: ui.SpringOptions{Duration: DurSlow, Bounce: 0}}
)

// motionCollapsed 是折叠入场/离场的样式：占位收到 0 并淡出。
var motionCollapsed = s.Of(s.Collapse(true), s.Opacity(0))

var (
	motionPressStyle = ui.Animate(&ui.Transition{Animation: springSnappy, Pose: true})
	motionHoverStyle = ui.Animate(&ui.Transition{Animation: springGentle, Pose: true})

	motionDialogStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation: springGentle, Colors: true, Opacity: true, Pose: true, ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(s.Y(motionRiseOffset), s.Scale(0.98), s.Opacity(0)),
		s.Exit(s.Y(motionRiseOffset), s.Scale(0.99), s.Opacity(0)),
	)
	motionCollapseStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Colors: true, Opacity: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(motionCollapsed),
		s.Exit(motionCollapsed),
	)
	motionListItemEnter = s.Of(s.Y(motionRiseOffset), s.Opacity(0), s.Collapse(true))
	motionListItemExit  = s.Of(s.Y(-motionRiseOffset), s.Opacity(0), s.Collapse(true))
	motionListItemStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(motionListItemEnter),
		s.Exit(motionListItemExit),
	)
	motionToastStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurSheet, Ease: EaseOut}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(s.Y(2*motionRiseOffset), s.Opacity(0)),
		s.Exit(s.Y(motionRiseOffset), s.Opacity(0)),
	)
	motionFeedbackStyle = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true})
	motionCapsuleStyle  = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(s.Scale(0.96), s.Opacity(0)),
		s.Exit(s.Scale(0.96), s.Opacity(0)),
	)
	motionSidePanelStyles = [2]s.Attr{motionSidePanelStyle(100), motionSidePanelStyle(-100)}

	motionFadeFastStyle      = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: EaseOut}, Opacity: true})
	motionChevronRotateStyle = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: motionFast, Ease: motionEaseStandard}, Pose: true})
	motionFastColorStyle     = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: EaseOut}, Colors: true})

	// buttonMotionStyle 让按钮的底色与按下缩放一起过渡；减少动效时用 motionStyle 清零。
	buttonMotionStyle = ui.Animate(&ui.Transition{
		Animation: ui.Animation{Duration: DurFast, Ease: EaseSnap}, Colors: true, Pose: true,
	})
	// tabButtonMotionStyle 是页签按钮的过渡：颜色用反馈时长，进出场沿用列表项的位移与淡入淡出。
	tabButtonMotionStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurSnap, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
			ExitDuration: DurSnap, ExitEase: EaseOut,
		}),
		s.Enter(motionListItemEnter),
		s.Exit(motionListItemExit),
	)
	themeFeedbackFadeStyle = s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: DurFast, Ease: EaseOut},
			Opacity:      true,
			ExitDuration: DurFast,
			ExitEase:     EaseOut,
		}),
		s.Enter(s.Opacity(0)),
		s.Exit(s.Opacity(0)),
	)
	// swarmPanelExitTransition 是浮窗卡片收起或关闭时轻微下沉并淡出的样式：
	// 显式只开 Colors 与 Opacity/Pose 过渡，不参与位置插值，以免与停靠滑动、拖拽缩放打架。
	swarmPanelExitTransition = s.Of(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Colors: true, Opacity: true, Pose: true}),
		s.Exit(s.Of(s.Y(motionRiseOffset*2), s.Scale(0.98), s.Opacity(0))),
	)
	backgroundTaskExit = s.Of(
		ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: ui.EaseOut}, Opacity: true}),
		s.Exit(motionCollapsed),
	)
)

func motionSidePanelStyle(x float32) s.Attr {
	edge := s.TranslatePercent(x, 0)
	return s.Of(
		ui.Animate(&ui.Transition{
			Animation: ui.Animation{Duration: DurSheet, Ease: EaseSnap}, Colors: true, Pose: true,
			ExitDuration: DurBase, ExitEase: EaseOut,
		}),
		s.Enter(edge),
		s.Exit(edge),
	)
}

// motionStyle 返回减少动效下为零值的预设。
func motionStyle(st s.Attr) s.Attr {
	if reduceMotionPeek() {
		return s.Attr{}
	}
	return st
}

// motionTransition 把调用方自定义的过渡和入场/离场样式包成预设（减少动效下为零 Style）。
// 每次调用都新建指针；调用方应只在构建时调用一次，不要放进会重复执行的 Style 函数。
func motionTransition(t ui.Transition, enter, exit s.Attr) s.Attr {
	if reduceMotionPeek() {
		return s.Attr{}
	}
	var e1, e2 s.Attr
	if enter != (s.Attr{}) {
		e1 = s.Enter(enter)
	}
	if exit != (s.Attr{}) {
		e2 = s.Exit(exit)
	}
	return s.Of(ui.Animate(&t), e1, e2)
}

// motionPressScale 按按下状态给出缩放：放进 Style 函数里，随 pressed 重新求值。
//
//	btn.Style(func() ui.Style { return base.With(motionPressScale(!busy && btn.Pressed())) })
func motionPressScale(pressed bool) s.Attr {
	return motionScale(motionPressStyle, pressed, 0.975)
}

// motionHoverScale 按悬停状态给出缩放，用法同 motionPressScale。
func motionHoverScale(hovered bool) s.Attr {
	return motionScale(motionHoverStyle, hovered, 1.015)
}

func motionScale(base s.Attr, on bool, scale float32) s.Attr {
	if reduceMotionPeek() {
		return s.Attr{}
	}
	if on {
		return s.Of(base, s.Pose(s.Transform{Scale: scale}))
	}
	return s.Of(base, s.Pose(s.Transform{Scale: 1}))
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
	motionPopoverStyles = map[float32]s.Attr{}
)

// motionPopover 是浮层升起并淡入；同一个 offsetY 复用同一份样式。
func motionPopover(offsetY float32) s.Attr {
	return motionStyle(popoverTransition(offsetY))
}

func reactiveMotionPopover(offsetY float32) s.Attr {
	return s.When(func() bool { return !reduceMotion() }, popoverTransition(offsetY))
}

func popoverTransition(offsetY float32) s.Attr {
	motionPopoverMu.Lock()
	defer motionPopoverMu.Unlock()
	st, ok := motionPopoverStyles[offsetY]
	if !ok {
		st = s.Of(
			ui.Animate(&ui.Transition{
				Animation: ui.Animation{Duration: DurBase, Ease: EaseSnap}, Colors: true, Opacity: true, Pose: true,
				ExitDuration: DurFast, ExitEase: EaseOut,
			}),
			s.Enter(s.Y(offsetY), s.Scale(0.98), s.Opacity(0)),
			s.Exit(s.Y(offsetY), s.Scale(0.99), s.Opacity(0)),
		)
		motionPopoverStyles[offsetY] = st
	}
	return st
}

func motionDialog() s.Attr { return motionStyle(motionDialogStyle) }

func motionSidePanel(fromLeft bool) s.Attr {
	if fromLeft {
		return motionStyle(motionSidePanelStyles[1])
	}
	return motionStyle(motionSidePanelStyles[0])
}

func motionCollapse() s.Attr { return motionStyle(motionCollapseStyle) }

func motionListItem() s.Attr { return motionStyle(motionListItemStyle) }

func motionToast() s.Attr { return motionStyle(motionToastStyle) }

func motionFeedback() s.Attr { return motionStyle(motionFeedbackStyle) }

func motionCapsule() s.Attr { return motionStyle(motionCapsuleStyle) }

// motionMessageEnterAttr 返回消息入场动画样式（Y 从 shift 上落到 0 并淡入）：
// 使用 LivePose + LiveOpacity 绑定 *ui.Animated，每帧 0 binding；
// 减少动效或无需入场时返回零值，不附加任何绑定。
func motionMessageEnterAttr(shift float32, play bool) s.Attr {
	if !play || reduceMotionPeek() {
		return s.Attr{}
	}
	anim := ui.Animation{Duration: DurBase, Ease: EaseSnap}
	y := ui.NewAnimated(shift, anim)
	op := ui.NewAnimated(0, anim)
	y.Set(0)
	op.Set(1)
	return s.Of(ui.LivePose(ui.AnimatedPose{Y: y}), ui.LiveOpacity(op))
}
