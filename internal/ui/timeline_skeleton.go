package mcodeui

import (
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func renderSkeletonRows(key string, rows int, rowHeight, gap float32) {
	widths := [...]float32{78, 56, 70}
	ui.Column().Key(key).Style(ui.Style{Width: style.Fill, Gap: gap}).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i := 0; i < rows; i++ {
			line := ui.Box().Key(key + "-" + strconv.Itoa(i)).
				Style(ui.Style{Width: style.Percent(widths[i%len(widths)]), Height: style.Px(rowHeight), Radius: timelineSkeletonRadius})
			drawSkeletonLine(line)
		}
	})
}

func drawSkeletonLine(line ui.Element) {
	color := ThemeHover().Alpha(timelineSkeletonFillAlpha)
	reduced := reduceMotion()
	line.Draw(func(p *ui.Painter, r ui.Rect) {
		alpha := float32(1)
		if !reduced {
			phase := float32(p.Now().UnixNano()%int64(2*motionSweep)) / float32(motionSweep)
			if phase > 1 {
				phase = 2 - phase
			}
			alpha = 0.55 + 0.45*motionEaseStandard(phase)
			p.AnimationFrameRate(30)
		}
		p.Fill(r, color.Alpha(alpha), timelineSkeletonRadius)
	})
}

// 骨架行：用户消息右对齐、助手消息左对齐、工具行居中偏左。
const (
	timelineSkeletonUserWidth      float32 = 40
	timelineSkeletonAssistantWidth float32 = 78
	timelineSkeletonToolWidth      float32 = 56
	timelineSkeletonLineHeight     float32 = 14
	timelineSkeletonToolHeight     float32 = 12
	timelineSkeletonRadius         float32 = RadiusSM
	timelineSkeletonFillAlpha      float32 = 0.35
)

// renderTimelineSkeleton 画 3 条呼吸中的骨架行，宽度分别为父容器的 40% / 78% / 56%。
// 减少动效时不呼吸，停在 35% 的静态填充上。
func renderTimelineSkeleton() {
	rows := []struct {
		key    string
		width  float32
		height float32
		align  style.Align
	}{
		{key: "user", width: timelineSkeletonUserWidth, height: timelineSkeletonLineHeight, align: style.End},
		{key: "assistant", width: timelineSkeletonAssistantWidth, height: timelineSkeletonLineHeight, align: style.Start},
		{key: "tool", width: timelineSkeletonToolWidth, height: timelineSkeletonToolHeight, align: style.Start},
	}

	ui.Column().Key("timeline-skeleton").
		Style(ui.Style{Gap: blockGap}).
		Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, row := range rows {
				line := ui.Box().Key("timeline-skeleton-" + row.key).
					Style(ui.Style{Width: style.Percent(row.width), Height: style.Px(
						row.height), Radius: timelineSkeletonRadius, AlignSelf: row.align})
				drawSkeletonLine(line)
			}
		})
}

// renderTimelineSkeletonLayer 在聊天区顶部铺骨架层；数据落地后用 motionFast 淡出。
// 骨架是绝对定位的 PassThrough 层，不参与布局、不改变已有滚动位置。
func renderTimelineSkeletonLayer(s *chatState, threadID string, hasMessages bool) {
	s.mu.Lock()
	loading := threadID != "" && s.timelineLoadingThread == threadID && s.timelineLoadErrors[threadID] == ""
	hasError := s.timelineLoadErrors[threadID] != ""
	s.mu.Unlock()
	target := float32(0)
	if !hasMessages && loading {
		target = 1
	}
	if hasError {
		return
	}

	layer := ui.Column().Key("timeline-skeleton-layer").
		Style(ui.Style{Position: style.Absolute, Left: style.Px(
			0), Top: style.Px(

			0), Right: style.Px(

			0), Padding: style.Pad(

			Space5, Space7)}).
		PassThrough().
		IgnoreInput(true)
	// TODO(mygo 1.0): .AnimateWith is not in 1.0: see docs/ui/migration.md
	alpha := layer.AnimateWith("timeline-skeleton-layer/alpha", target, animateDuration(motionFast), motionEaseStandard)
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	layer.Opacity(alpha)
	if alpha <= 0.01 {
		return
	}
	layer.Children(func() {
		renderTimelineSkeleton()
	})
}
