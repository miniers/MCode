package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
)

const (
	gitGraphLaneWidth  = Space4
	gitGraphNodeRadius = float32(3.5)
)

// 坐标保留半个泳道的边距，让节点外圈不会被裁切。
func gitGraphLaneX(lane int) float32 {
	return Space1 + gitGraphLaneWidth/2 + float32(lane)*gitGraphLaneWidth
}

type gitGraphSegment struct {
	from, to int
	color    int
	lower    bool
}

// Upper 连接行顶与节点高度，Lower 连接节点高度与行底；转弯只发生在下半行。
func gitGraphSegments(row git.GraphRow) []gitGraphSegment {
	segments := make([]gitGraphSegment, 0, len(row.Upper)+len(row.Lower))
	for _, e := range row.Upper {
		segments = append(segments, gitGraphSegment{e.From, e.To, e.Color, false})
	}
	for _, e := range row.Lower {
		segments = append(segments, gitGraphSegment{e.From, e.To, e.Color, true})
	}
	return segments
}

func gitGraphWidth(rows []git.GraphRow) float32 {
	lanes := 1
	for _, r := range rows {
		lanes = max(lanes, r.Lane+1)
		for _, s := range gitGraphSegments(r) {
			lanes = max(lanes, s.from+1, s.to+1)
		}
	}
	return float32(lanes)*gitGraphLaneWidth + Space1*2
}

func renderGitGraphRow(row git.GraphRow, width float32, unpushed bool, background func() style.Color, connectTop bool) {
	colors := gitLaneColors()
	graph := ui.Box().Style(style.Width(width), style.Height(RowHeight), style.NoShrink(true))
	var bg style.Color
	ui.Watch(background, func(next, _ style.Color) {
		bg = next
		graph.Repaint()
	})
	graph.Draw(func(p *ui.Painter, r ui.Rect) {
		x, y := r.X+gitGraphLaneX(row.Lane), r.Y+r.H/2
		if connectTop {
			x0 := r.X + gitGraphLaneX(0)
			var topPath ui.Path
			topPath.MoveTo(x0, r.Y)
			if x0 == x {
				topPath.LineTo(x, y)
			} else {
				topPath.CubeTo(x0, (r.Y+y)/2, x, (r.Y+y)/2, x, y)
			}
			p.StrokePath(&topPath, Space0, colors[0])
		}
		for _, s := range gitGraphSegments(row) {
			x1, x2 := r.X+gitGraphLaneX(s.from), r.X+gitGraphLaneX(s.to)
			y1, y2 := r.Y, r.Y+r.H/2
			if s.lower {
				y1, y2 = y2, r.Y+r.H
			}
			var path ui.Path
			path.MoveTo(x1, y1)
			if x1 == x2 {
				path.LineTo(x2, y2)
			} else {
				path.CubeTo(x1, (y1+y2)/2, x2, (y1+y2)/2, x2, y2)
			}
			p.StrokePath(&path, Space0, colors[s.color%len(colors)])
		}
		var halo, node ui.Path
		halo.Circle(x, y, gitGraphNodeRadius+Space0)
		p.FillPath(&halo, bg)
		if unpushed {
			node.Circle(x, y, gitGraphNodeRadius-Space0/2)
			p.StrokePath(&node, Space0, colors[row.Color%len(colors)])
		} else {
			node.Circle(x, y, gitGraphNodeRadius)
			p.FillPath(&node, colors[row.Color%len(colors)])
		}
	})
}

func renderGitTimelineRailNode(width float32, background style.Color, connectDown bool) {
	colors := gitLaneColors()
	laneColor := colors[0]
	ui.Box().Style(style.Width(width), style.AlignSelf(style.Stretch), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.H <= 0 {
			return
		}
		x, y := r.X+gitGraphLaneX(0), r.Y+r.H/2
		if connectDown {
			p.Line(x, y, x, r.Y+r.H, Space0, laneColor)
		}
		var halo, node ui.Path
		halo.Circle(x, y, gitGraphNodeRadius+Space0)
		p.FillPath(&halo, background)
		node.Circle(x, y, gitGraphNodeRadius-Space0/2)
		p.StrokePath(&node, Space0, laneColor)
	})
}

func renderGitTimelineRailLine(width float32) {
	colors := gitLaneColors()
	laneColor := colors[0]
	ui.Box().Style(style.Width(width), style.AlignSelf(style.Stretch), style.NoShrink(true)).Draw(func(p *ui.Painter, r ui.Rect) {
		if r.H <= 0 {
			return
		}
		x := r.X + gitGraphLaneX(0)
		p.Line(x, r.Y, x, r.Y+r.H, Space0, laneColor)
	})
}
