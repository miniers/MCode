package mcodeui

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestMotionSystemPresets(t *testing.T) {
	setAppReduceMotion(t, true)
	presets := []struct {
		name string
		make func() s.Attr
	}{
		{"popover", func() s.Attr { return motionPopover(-motionRiseOffset) }},
		{"dialog", motionDialog},
		{"side left", func() s.Attr { return motionSidePanel(true) }},
		{"side right", func() s.Attr { return motionSidePanel(false) }},
		{"collapse", motionCollapse},
		{"list", motionListItem},
		{"toast", motionToast},
		{"feedback", motionFeedback},
	}
	for _, tc := range presets {
		t.Run(tc.name, func(t *testing.T) {
			show := ui.NewSignal(true)
			width := ui.NewSignal(float32(40))
			var preset s.Attr
			tester := ui.NewTesterWith(func() {
				preset = tc.make()
				ui.Column().Key("shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Show(show, func() {
						ui.Box().Key("item").Style(s.Dynamic(func() s.Attr {
							return s.Of(s.Width(width.Get()), s.Height(20), preset)
						})).Label("item")
					})
				})
			}, 200, 100, ui.TesterOptions{ReduceMotion: true})
			if preset != (s.Attr{}) {
				t.Fatalf("减少动效过渡未关闭：%+v", preset)
			}
			if rect, ok := tester.Find("item"); !ok || rect.W != 40 || rect.H != 20 {
				t.Fatalf("进入时几何不正确：%+v，存在=%v", rect, ok)
			}
			width.Set(80)
			tester.Frame()
			if rect, ok := tester.Find("item"); !ok || rect.W != 80 || rect.H != 20 {
				t.Fatalf("更新时几何不正确：%+v，存在=%v", rect, ok)
			}
			show.Set(false)
			tester.Frame()
			if _, ok := tester.Find("item"); ok {
				t.Fatal("移除后仍存在退出快照")
			}
			tester.Frame()
			if tester.FrameRequested() {
				t.Fatal("减少动效后仍有待处理帧")
			}
		})
	}
}

func TestMotionSystemPresetFields(t *testing.T) {
	ui.NewTester(func() {
		if springSnappy.Duration != 0 || springSnappy.Spring.Duration != DurSheet || springSnappy.Spring.Bounce != 0.15 || springGentle.Duration != 0 || springGentle.Spring.Duration != DurSlow || springGentle.Spring.Bounce != 0 {
			t.Error("弹簧预设与约定不符")
		}
		cases := []struct {
			name string
			got  s.Attr
			want s.Attr
		}{
			{"dialog", motionDialog(), motionDialogStyle},
			{"left", motionSidePanel(true), motionSidePanelStyles[1]},
			{"right", motionSidePanel(false), motionSidePanelStyles[0]},
			{"collapse", motionCollapse(), motionCollapseStyle},
			{"list", motionListItem(), motionListItemStyle},
			{"toast", motionToast(), motionToastStyle},
			{"feedback", motionFeedback(), motionFeedbackStyle},
		}
		for _, tc := range cases {
			if tc.got == (s.Attr{}) || tc.got != tc.want {
				t.Errorf("%s 预设不符：%+v", tc.name, tc.got)
			}
		}
		pos, neg := motionPopover(4), motionPopover(-4)
		if pos == (s.Attr{}) || neg == (s.Attr{}) || pos == neg || motionPopover(4) != pos {
			t.Error("不同 offsetY 的 popover 预设不应共享样式")
		}
	}, 100, 100)
}

func TestMotionSystemPreferenceChange(t *testing.T) {
	target := ui.NewSignal(float32(0))
	var anim *ui.Animated
	tester := ui.NewTester(func() {
		anim = motionAnimateTo(target.Get, time.Second, ui.Linear)
	}, 100, 100)
	target.Set(1)
	tester.Advance(50 * time.Millisecond)
	if !tester.FrameRequested() {
		t.Fatal("普通动效应请求帧")
	}
	setAppReduceMotion(t, true)
	target.Set(0.5)
	tester.Frame()
	if anim.Peek() != 0.5 {
		t.Fatalf("切换后未直接到终态：%v", anim.Peek())
	}
	tester.Advance(50 * time.Millisecond)
	if tester.FrameRequested() {
		t.Fatal("切换后仍持续请求帧")
	}
	storeReduceMotion(false)
	target.Set(1)
	tester.Frame()
	if !tester.FrameRequested() {
		t.Fatal("恢复动效后应重新请求帧")
	}
}

func TestMotionSystemEnterStagger(t *testing.T) {
	var first, negative, limited, capped *ui.Animated
	tester := ui.NewTester(func() {
		first = motionEnter(0)
		negative = motionEnter(-1)
		limited = motionEnter(staggerLimit)
		capped = motionEnter(staggerLimit + 10)
	}, 100, 100)
	tester.Advance(DurBase / 2)
	if first.Peek() <= 0 || first.Peek() >= 1 || negative.Peek() != first.Peek() || limited.Peek() != capped.Peek() || limited.Peek() != 0 {
		t.Fatalf("交错入场进度不符：首项=%v，负数=%v，上限=%v，超限=%v", first.Peek(), negative.Peek(), limited.Peek(), capped.Peek())
	}
	tester.Advance(time.Duration(staggerLimit)*staggerStep + DurBase)
	if first.Peek() != 1 || negative.Peek() != 1 || limited.Peek() != 1 || capped.Peek() != 1 || tester.FrameRequested() {
		t.Fatalf("交错入场未结束：%v, %v, %v, %v", first.Peek(), negative.Peek(), limited.Peek(), capped.Peek())
	}
}

func TestMotionSystemCustomTransitions(t *testing.T) {
	ui.NewTester(func() {
		exitStyle := s.Y(4)
		for _, tc := range []struct {
			tr   ui.Transition
			exit s.Attr
		}{
			{ui.Transition{Animation: ui.Animation{Duration: DurSnap}, Colors: true}, s.Attr{}},
			{ui.Transition{ExitDuration: DurBase, Colors: true}, exitStyle},
		} {
			got := motionTransition(tc.tr, s.Attr{}, tc.exit)
			if got == (s.Attr{}) {
				t.Errorf("正常模式应保留自定义过渡：%+v", got)
			}
		}
	}, 100, 100)
	setAppReduceMotion(t, true)
	ui.NewTesterWith(func() {
		tr := ui.Transition{Animation: springSnappy, Pose: true}
		got := motionTransition(tr, s.Attr{}, s.Opacity(0))
		if got != (s.Attr{}) {
			t.Errorf("减少动效应清除自定义过渡：%+v", got)
		}
	}, 100, 100, ui.TesterOptions{ReduceMotion: true})
}

// 退出快照在移除那一帧按当时的过渡创建，退出途中切换偏好由 mygo 运行时处理，不在本测试覆盖范围内。
func TestMotionSystemTransitionPreferenceChange(t *testing.T) {
	setAppReduceMotion(t, false)
	show := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Column().Key("shell").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(show, func() {
				ui.Box().Key("item").Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Width(40), s.Height(20), reactiveMotionPopover(4))
				})).Label("item")
			})
		})
	}, 200, 100)
	show.Set(true)
	tester.Frame()
	tester.Advance(DurBase + 50*time.Millisecond)
	if rect, ok := tester.Find("item"); !ok || rect.W != 40 || rect.H != 20 {
		t.Fatalf("进入后几何不正确：%+v，存在=%v", rect, ok)
	}
	setAppReduceMotion(t, true)
	tester.Frame()
	show.Set(false)
	tester.Frame()
	tester.Advance(50 * time.Millisecond)
	if _, ok := tester.Find("item"); ok {
		t.Fatal("切换减少动效后退出快照仍存在")
	}
	if tester.FrameRequested() {
		t.Fatal("切换减少动效后退出动画仍持续排帧")
	}
}

func TestMotionSystemScalars(t *testing.T) {
	var press, hover s.Attr
	var num *motionNumber
	tester := ui.NewTester(func() {
		press = motionPressScale(true)
		hover = motionHoverScale(true)
		num = newMotionNumber()
	}, 100, 100)
	tester.Advance(time.Second)
	num.Play()
	tester.Frame()
	if num.roll.Peek() <= 0 || num.fade.Peek() <= 0 {
		t.Fatalf("数字变化应推进通道：%v, %v", num.roll.Peek(), num.fade.Peek())
	}
	tester.Advance(motionRoll / 2)
	if num.roll.Peek() <= 0 || num.roll.Peek() >= 1 {
		t.Fatalf("数字应继续滚动：%v, %v", num.roll.Peek(), num.fade.Peek())
	}
	setAppReduceMotion(t, true)
	press = motionPressScale(true)
	hover = motionHoverScale(true)
	num.Play()
	if press != (s.Attr{}) || hover != (s.Attr{}) || num.roll.Peek() != 1 || num.fade.Peek() != 1 {
		t.Fatalf("减少动效标量未到终态：press=%+v, hover=%+v, roll=%v, fade=%v", press, hover, num.roll.Peek(), num.fade.Peek())
	}
	storeReduceMotion(false)
	if num.roll.Peek() != 1 || num.fade.Peek() != 1 {
		t.Fatalf("恢复偏好后旧数字不应重播：%v, %v", num.roll.Peek(), num.fade.Peek())
	}
}

func TestMotionSystemReducedUnfold(t *testing.T) {
	setAppReduceMotion(t, true)
	open := ui.NewSignal(false)
	tester := ui.NewTesterWith(func() {
		motionUnfoldBody("unfold", open, func() { ui.Text("body") })
	}, 200, 100, ui.TesterOptions{ReduceMotion: true})
	open.Set(true)
	tester.Frame()
	if rect, ok := tester.Find("body"); !ok || rect.H <= 0 {
		t.Fatalf("展开应立即显示内容：%+v，存在=%v", rect, ok)
	}
	open.Set(false)
	tester.Frame()
	if _, ok := tester.Find("body"); ok {
		t.Fatal("收起应立即销毁内容")
	}
}
