package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSegmentedHorizontalPadding(t *testing.T) {
	// 容忍布局取整和浮点误差。
	const segmentPadTolerance float32 = 0.5

	segments := []Segment{{Label: "跟随系统"}, {Label: "浅色"}, {Label: "深色"}}
	selected := 0
	tt := ui.NewTester(func() {
		Segmented("segments", &selected, segments, nil)
	}, 400, 100)
	textTester := ui.NewTester(func() {
		ui.Column().Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, segment := range segments {
				ui.Row().Style(ui.Style{Align: s.Start}).Children(func() {
					ui.Text(segment.Label).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1})
				})
			}
		})
	}, 400, 200)

	var previousTextRight float32
	for i, segment := range segments {
		box, ok := tt.Find(segment.Label)
		if !ok {
			t.Fatalf("找不到分段 %q", segment.Label)
		}
		text, ok := textTester.Find(segment.Label)
		if !ok {
			t.Fatalf("找不到参照文字 %q", segment.Label)
		}
		if box.W < text.W+2*settingsCompactPadX-segmentPadTolerance {
			t.Errorf("分段 %q 宽度 %.1f，文字宽度 %.1f，左右内边距不足", segment.Label, box.W, text.W)
		}
		// SegmentedBase 的分段居中排列子元素，由文字宽度推算文字边缘。
		textLeft := box.X + (box.W-text.W)/2
		if i > 0 && textLeft-previousTextRight < 2*settingsCompactPadX-segmentPadTolerance {
			t.Errorf("分段 %q 与前一项文字间距 %.1f，左右内边距不足", segment.Label, textLeft-previousTextRight)
		}
		previousTextRight = textLeft + text.W
	}
}
