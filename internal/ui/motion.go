package mcodeui

import (
	"sync/atomic"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 动效 token：供全应用复用的过渡时长、曲线与位移量。
// 时长按「越短越不打扰」排序：短过渡给开关与色块，中过渡给展开与浮层，长过渡只给数字滚动。
const (
	// motionFast 是开关、色块、图标这类即时反馈的过渡时长。
	motionFast = DurSnap
	// motionIconFade 是图标交叉淡入的时长：比 motionFast 更短，避免连点时拖尾。
	motionIconFade = DurFast
	// motionUnfold 是折叠区块展开/收起的过渡时长。
	motionUnfold = DurBase
	// motionPop 是浮层升起与淡入的过渡时长。
	motionPop = DurBase
	// motionHoverDelay 是悬停才出现的控件（时间线刻度、悬浮操作条）的延迟。
	motionHoverDelay = 150 * time.Millisecond
	// motionSweep 是一次扫光高亮从起点走到终点的时长。
	motionSweep = 1200 * time.Millisecond
	// motionRoll 是数字滚动一位的时长：位数多、变化频繁，给足时间看清。
	motionRoll = 900 * time.Millisecond
	// motionRollFade 是滚动中进/出字符的淡入淡出时长。
	motionRollFade = DurSlow
)

// motionRiseOffset 是浮层出现时抬起的距离（DIP）：配合淡入，浮层像是从锚点长出来的。
const motionRiseOffset float32 = 4

// motionHandleLine 是折叠区块左侧竖线的宽度（DIP），收起时高度收到 0，展开时随内容长高。
const motionHandleLine float32 = 2

// motionEaseStandard 是展开、浮层与手柄的统一曲线：起步快、收尾稳，短时长下前段更快、末端不拖
// （与 lody 的 easeSheet 同参数）。
var motionEaseStandard = EaseSnap

// motionEaseEmphasis 给需要「落定感」的位移用（数字滚动、展开）：后段比标准曲线更慢。
var motionEaseEmphasis = ui.CubicBezier(0.2, 0.9, 0.1, 1)

var (
	// appReduceMotion 是应用内减少动效开关的信号，只在主线程写（storeReduceMotion）。
	appReduceMotion = ui.NewSignal(false)
	// appReduceMotionNow 是同一个值的原子镜像，供非响应式和跨线程读取。
	appReduceMotionNow atomic.Bool
)

// storeReduceMotion 写入应用内开关；与 setActiveTheme 一样在主线程调用。
func storeReduceMotion(on bool) {
	appReduceMotionNow.Store(on)
	appReduceMotion.Set(on)
}

// reduceMotion 在 Style 函数、Effect、Watch 里读取并被追踪；视图体和 Draw 里用 reduceMotionPeek。
func reduceMotion() bool {
	// 减少动效只看应用内开关，有意不读系统偏好。
	return appReduceMotion.Get()
}

// reduceMotionPeek 读取开关但不追踪，任何线程都可调用。
func reduceMotionPeek() bool { return appReduceMotionNow.Load() }

// animateDuration 在减少动效时返回 0。
// 不要直接填进 ui.Animation.Duration：1.0 里 0 表示弹簧，用 motionAnimateTo 或预设。
func animateDuration(d time.Duration) time.Duration {
	if reduceMotionPeek() {
		return 0
	}
	return d
}

// motionAnimateTo 返回跟随 target 的动画值。开启减少动效时跳到目标。
func motionAnimateTo(target func() float32, d time.Duration, ease ui.Easing) *ui.Animated {
	a := ui.Animation{Duration: d, Ease: ease}
	x := ui.NewAnimated(ui.Untrack(target), a)
	type state struct {
		target  float32
		reduced bool
	}
	ui.Watch(func() state { return state{target(), reduceMotion()} }, func(v, _ state) {
		if v.reduced {
			x.Jump(v.target)
			return
		}
		x.Animate(v.target, a)
	})
	return x
}

// staggerDelayFor 返回第 i 项交错入场的延迟：减少动效时整体关闭（返回 0），
// 否则按 step 线性递增；i 为 0 或更小时没有延迟。
// 名字避开 tokens.go 里按令牌算基准延迟的 staggerDelay(i)。
func staggerDelayFor(i int, step time.Duration) time.Duration {
	if reduceMotionPeek() || i <= 0 {
		return 0
	}
	return time.Duration(i) * step
}

var unfoldTransition = ui.Transition{Animation: ui.Animation{Duration: motionUnfold, Ease: motionEaseStandard}, Opacity: true}

// motionUnfoldStyle 是折叠区块展开/收起的样式：占位在 0 与内容高度之间过渡并淡入淡出。
var motionUnfoldStyle = s.Of(
	ui.Animate(&unfoldTransition),
	s.Enter(motionCollapsed),
	s.Exit(motionCollapsed),
)

// motionUnfoldBody 渲染可折叠内容：open 为真时按内容高度展开并淡入，为假时收起到 0 高并卸载内容
// （省掉布局与测量，也让已经收起的文字搜不到）。open 是 bool 信号、Memo 或函数。
func motionUnfoldBody[V ui.BoolValue](key string, open V, fn func()) {
	ui.Show(open, func() {
		base := s.Of(s.Width(s.Fill), s.NoShrink(true))
		ui.Column().Key(key).Style(s.Dynamic(func() s.Attr {
			if reduceMotion() {
				return base
			}
			return s.Of(base, motionUnfoldStyle)
		})).Children(fn)
	})
}

// mygo does not play Enter inside the subtree of a newly mounted list row.
func motionUnfoldNewRow(row ui.Element) s.Attr {
	open := ui.NewSignal(false)
	waitForLayout := true
	ui.OnFrame(func(ui.Frame) bool {
		if waitForLayout && row.LayoutBounds().H == 0 && !reduceMotionPeek() {
			waitForLayout = false
			return true
		}
		open.Set(true)
		return false
	})
	return s.Dynamic(func() s.Attr {
		if reduceMotion() {
			return s.Attr{}
		}
		st := ui.Animate(&unfoldTransition)
		if !open.Get() {
			return s.Of(st, motionCollapsed)
		}
		return st
	})
}
