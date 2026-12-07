package mcodeui

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSegmentedHorizontalPadding(t *testing.T) {
	// 容忍布局取整和浮点误差。
	const segmentPadTolerance float32 = 0.5

	segments := []Segment{{Label: "跟随系统"}, {Label: "浅色"}, {Label: "深色"}}
	selected := ui.NewSignal(0)
	tt := ui.NewTester(func() {
		Segmented("segments", selected, segments, nil)
	}, 400, 100)
	textTester := ui.NewTester(func() {
		ui.Column().Children(func() {
			for _, segment := range segments {
				ui.Row().Style(s.Align(s.Start)).Children(func() {
					ui.Text(segment.Label).Style(s.FontSize(uiFontBind(TypeFootnote)), s.MaxLines(1))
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

func TestSegmentedFillCentersLabel(t *testing.T) {
	const scale = 2
	segments := []Segment{{Label: "技能"}, {Label: "MCP 服务"}, {Label: "记忆"}}
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill)).Children(func() {
			// Find 会先匹配同名的段容器。Debug 绘制文字节点的蓝色轮廓。
			SegmentedFill("segments", ui.NewSignal(0), segments, nil).Debug()
		})
	}, 900, 100)
	tt.SetScale(scale)
	img := tt.Image()

	for _, segment := range segments {
		item, ok := tt.AccessByRole(ui.RoleRadio, segment.Label)
		if !ok {
			t.Fatalf("找不到分段 %q", segment.Label)
		}
		box := item.Bounds
		y := int(box.Center().Y * scale)
		left, right := -1, -1
		for x := int((box.X + 2) * scale); x < int((box.X+box.W-2)*scale); x++ {
			pixel := img.RGBAAt(x, y)
			if int(pixel.B)-int(pixel.R) > 50 && int(pixel.B)-int(pixel.G) > 30 {
				if left == -1 {
					left = x
				}
				right = x
			}
		}
		if left == -1 || left == right {
			t.Fatalf("找不到分段 %q 的文字节点轮廓", segment.Label)
		}
		textWidth := float32(right-left+1) / scale
		if box.W-textWidth < 2*settingsCompactPadX+20 {
			t.Errorf("分段 %q 宽度 %.1f，文字节点宽度 %.1f，分段未拉宽", segment.Label, box.W, textWidth)
		}
		textCenter := float32(left+right+1) / (2 * scale)
		if offset := math.Abs(float64(textCenter - box.Center().X)); offset > 1 {
			t.Errorf("分段 %q 的文字节点偏离水平中心 %.2f pt", segment.Label, offset)
		}
	}
}
