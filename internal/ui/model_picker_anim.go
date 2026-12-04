package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 模型选择弹层里的两处过渡都使用 mygo 1.0 的声明式过渡与动画信号：
// 换页过渡随组件挂载播放一次；分段指示块在信号变化时按 springSnappy 插值，到达目标后自动停止。
const (
	// modelPickerPageSlide 是二级页换页时内容起始的横向偏移（pt）。
	modelPickerPageSlide = float32(10)
)

// modelPickerPageDepth 返回某一侧当前渲染的页面深度：0 为推理强度卡片、1 为模型列表。
func modelPickerPageDepth(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide) int {
	if p.ListOnly || state.listOpen(p.ScopeKey, side) {
		return 1
	}
	return 0
}

// modelPickerPageTransitionStyle 返回二级页内容换页时的横向滑入与淡入样式片段：
// depth 变化时记录方向（变深视为进入、变浅视为返回），新挂载页从偏移 modelPickerPageSlide 与透明态过渡到终点；
// 首次渲染（depth == state.pageDepth）或减少动效时返回零 Style，不播放动画。
func modelPickerPageTransitionStyle(state *ModelPickerState, depth int) ui.Style {
	if state == nil {
		return ui.Style{}
	}
	if reduceMotionPeek() {
		state.pageDepth = depth
		return ui.Style{}
	}
	if depth != state.pageDepth {
		if depth < state.pageDepth {
			state.pageDir = -1
		} else {
			state.pageDir = 1
		}
		state.pageDepth = depth
		dir := state.pageDir
		return motionTransition(
			ui.Transition{Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Opacity: true, Pose: true},
			&ui.Style{Pose: s.Pose{X: dir * modelPickerPageSlide}, Opacity: s.Frac(0)},
			nil,
		)
	}
	return ui.Style{}
}

// modelPickerTabSlide 创建跟随 target（0 为主导段、1 为执行段）的主导/执行分段指示块动画值：
// 切换分段时按 springSnappy 滑动，减少动效时直接跳到目标值，动画结束后自动停止请求重绘。
func modelPickerTabSlide(target func() float32) *ui.Animated {
	x := ui.NewAnimated(ui.Untrack(target), springSnappy)
	ui.Watch(target, func(v, _ float32) {
		if reduceMotionPeek() {
			x.Jump(v)
			return
		}
		x.Animate(v, springSnappy)
	})
	return x
}
