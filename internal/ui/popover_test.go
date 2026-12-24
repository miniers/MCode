package mcodeui

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 浮层出现时从下方 4 DIP 升起并淡入：打开的那一帧比静止位置低 4 DIP。
func TestPopoverRisesFromFourDips(t *testing.T) {
	setAppReduceMotion(t, false)
	open := ui.NewSignal(false)
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Box().Key("pop-shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			anchor := ui.Box().Key("pop-anchor").Style(s.Position(s.Absolute), s.Left(20), s.Top(20), s.Width(80), s.Height(24))
			appPopover(anchor, open, nil, func() {
				popoverCard(ui.Column().Children(func() {
					ui.Text("浮层内容")
				}))
			})
		})
	}, 400, 300)

	if _, ok := tt.Find("浮层内容"); ok {
		t.Fatal("关闭状态下不应渲染浮层")
	}

	// 在帧时钟推进后打开，测量动画的起点。
	c.After(time.Millisecond, func() { open.Set(true) })
	tt.Frame()
	start, ok := tt.Find("浮层内容")
	if !ok {
		t.Fatalf("打开后应渲染浮层，texts: %q", tt.Texts())
	}

	tt.Advance(motionPop + 60*time.Millisecond)
	settled, ok := tt.Find("浮层内容")
	if !ok {
		t.Fatalf("动画结束后应保留浮层，texts: %q", tt.Texts())
	}
	if got := start.Y - settled.Y; math.Abs(float64(got-motionRiseOffset)) > 0.6 {
		t.Fatalf("浮层应从下方 %v DIP 升起，got %v（%v -> %v）", motionRiseOffset, got, start.Y, settled.Y)
	}
}

// 升起偏移方向跟随调用方设置的展开方向。
func TestPopoverRiseDirectionFollowsPlacement(t *testing.T) {
	cases := []struct {
		name  string
		align PopoverAlign
		want  float32
	}{
		{"下方左对齐", BelowStart, motionRiseOffset},
		{"下方右对齐", BelowEnd, motionRiseOffset},
		{"上方左对齐", AboveStart, -motionRiseOffset},
		{"上方右对齐", AboveEnd, -motionRiseOffset},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := popoverRiseOffset(tc.align); got != tc.want {
				t.Fatalf("升起偏移应为 %v，got %v", tc.want, got)
			}
		})
	}
}

func TestAnchoredPopoverPlacementAndWidth(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		align                     PopoverAlign
		width, minWidth, maxWidth float32
	}{
		{"下方左对齐与最小宽度", BelowStart, 40, 100, 180},
		{"下方右对齐与最大宽度", BelowEnd, 240, 100, 180},
		{"上方左对齐", AboveStart, 120, 100, 180},
		{"上方右对齐", AboveEnd, 120, 100, 180},
	} {
		t.Run(tc.name, func(t *testing.T) {
			open := ui.NewSignal(true)
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					anchor := ui.Box().Label("锚点").Style(s.Position(s.Absolute), s.Left(200), s.Top(150), s.Width(80), s.Height(24))
					anchoredPopover(anchor, anchoredPopoverProps{Open: open, Align: tc.align, MinWidth: tc.minWidth, MaxWidth: tc.maxWidth, MaxHeight: 90}, func(panel ui.Element) {
						panel.Label("浮层面板")
						ui.Box().Style(s.Width(tc.width), s.Height(60))
					})
				})
			}, 600, 400)
			tt.Frame()
			tt.Advance(motionPop + 60*time.Millisecond)
			anchor, ok := tt.Find("锚点")
			if !ok {
				t.Fatal("未找到锚点")
			}
			panel, ok := tt.Find("浮层面板")
			if !ok {
				t.Fatal("未找到浮层面板")
			}
			if panel.W < tc.minWidth || panel.W > tc.maxWidth || panel.H > 90 {
				t.Fatalf("浮层尺寸超出限制：%+v", panel)
			}
			if tc.align == AboveStart || tc.align == AboveEnd {
				if panel.Y+panel.H > anchor.Y {
					t.Fatalf("浮层不在锚点上方：%+v %+v", anchor, panel)
				}
			} else if panel.Y < anchor.Y+anchor.H {
				t.Fatalf("浮层不在锚点下方：%+v %+v", anchor, panel)
			}
			if tc.align == BelowEnd || tc.align == AboveEnd {
				if math.Abs(float64(panel.X+panel.W-anchor.X-anchor.W)) > 1 {
					t.Fatalf("浮层未右对齐：%+v %+v", anchor, panel)
				}
			} else if math.Abs(float64(panel.X-anchor.X)) > 1 {
				t.Fatalf("浮层未左对齐：%+v %+v", anchor, panel)
			}
		})
	}
}

func TestAnchoredPopoverDismiss(t *testing.T) {
	for _, escape := range []bool{false, true} {
		t.Run(map[bool]string{false: "外部点击", true: "Escape"}[escape], func(t *testing.T) {
			open, dismissed, rendered := ui.NewSignal(true), 0, 0
			tt := ui.NewTester(func() {
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					anchor := ui.Box().Style(s.Position(s.Absolute), s.Left(20), s.Top(20), s.Width(80), s.Height(24))
					appPopover(anchor, open, func() { dismissed++ }, func() { rendered++; ui.Text("浮层内容") })
				})
			}, 400, 300)
			tt.Frame()
			if escape {
				tt.Key(0, ui.KeyEscape)
			} else {
				tt.ClickAt(ui.Point{X: 350, Y: 250})
			}
			tt.Frame()
			if open.Peek() || dismissed != 1 {
				t.Fatalf("open=%v，关闭回调=%d", open.Peek(), dismissed)
			}
			before := rendered
			tt.Frame()
			if rendered != before || dismissed != 1 {
				t.Fatalf("关闭后仍渲染或重复回调：渲染=%d，回调=%d", rendered-before, dismissed)
			}
		})
	}
}

// 点浮层外的按钮：第一次只关闭浮层，第二次才触发按钮。
func TestAnchoredPopoverSwallowsOutsideClick(t *testing.T) {
	open, clicked := ui.NewSignal(true), 0
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			anchor := ui.Box().Style(s.Position(s.Absolute), s.Left(20), s.Top(20), s.Width(80), s.Height(24))
			appPopover(anchor, open, nil, func() { ui.Text("浮层内容") })
			ui.ButtonBase().Label("外部按钮").Style(s.Position(s.Absolute), s.Left(300), s.Top(200), s.Width(80), s.Height(24)).OnClick(func() { clicked++ })
		})
	}, 400, 300)
	tt.Frame()
	tt.ClickAt(ui.Point{X: 340, Y: 212})
	tt.Frame()
	if open.Peek() || clicked != 0 {
		t.Fatalf("第一次点击应只关闭浮层：open=%v，按钮触发=%d", open.Peek(), clicked)
	}
	tt.ClickAt(ui.Point{X: 340, Y: 212})
	if clicked != 1 {
		t.Fatalf("浮层关闭后按钮应可点击，触发=%d", clicked)
	}
}
