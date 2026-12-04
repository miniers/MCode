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
		make func() ui.Style
	}{
		{"popover", func() ui.Style { return motionPopover(-motionRiseOffset) }},
		{"dialog", motionDialog},
		{"side left", func() ui.Style { return motionSidePanel(true) }},
		{"side right", func() ui.Style { return motionSidePanel(false) }},
		{"collapse", motionCollapse},
		{"list", motionListItem},
		{"toast", motionToast},
		{"feedback", motionFeedback},
	}
	for _, tc := range presets {
		t.Run(tc.name, func(t *testing.T) {
			show := ui.NewSignal(true)
			width := ui.NewSignal(float32(40))
			var preset ui.Style
			tester := ui.NewTesterWith(func() {
				preset = tc.make()
				ui.Column().Key("shell").Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
					ui.Show(show, func() {
						ui.Box().Key("item").Style(func() ui.Style {
							return ui.Style{Width: s.Px(width.Get()), Height: s.Px(20)}.With(preset)
						}).Label("item")
					})
				})
			}, 200, 100, ui.TesterOptions{ReduceMotion: true})
			if preset != (ui.Style{}) {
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
			name           string
			got            ui.Style
			duration, exit time.Duration
			enter, leave   ui.Style
		}{
			{"popover", motionPopover(-4), DurBase, DurFast, ui.Style{Pose: s.Pose{Y: -4, Scale: 0.98}, Opacity: s.Frac(0)}, ui.Style{Pose: s.Pose{Y: -4, Scale: 0.99}, Opacity: s.Frac(0)}},
			{"dialog", motionDialog(), 0, DurSnap, ui.Style{Pose: s.Pose{Y: 4, Scale: 0.98}, Opacity: s.Frac(0)}, ui.Style{Pose: s.Pose{Y: 4, Scale: 0.99}, Opacity: s.Frac(0)}},
			{"left", motionSidePanel(true), DurSheet, DurBase, ui.Style{Pose: s.Pose{XPercent: -100}}, ui.Style{Pose: s.Pose{XPercent: -100}}},
			{"right", motionSidePanel(false), DurSheet, DurBase, ui.Style{Pose: s.Pose{XPercent: 100}}, ui.Style{Pose: s.Pose{XPercent: 100}}},
			{"collapse", motionCollapse(), DurBase, DurSnap, ui.Style{Collapse: true, Opacity: s.Frac(0)}, ui.Style{Collapse: true, Opacity: s.Frac(0)}},
			{"list", motionListItem(), DurBase, DurSnap, ui.Style{Pose: s.Pose{Y: 4}, Opacity: s.Frac(0), Collapse: true}, ui.Style{Pose: s.Pose{Y: -4}, Opacity: s.Frac(0), Collapse: true}},
			{"toast", motionToast(), DurSheet, DurSnap, ui.Style{Pose: s.Pose{Y: 8}, Opacity: s.Frac(0)}, ui.Style{Pose: s.Pose{Y: 4}, Opacity: s.Frac(0)}},
		}
		for _, tc := range cases {
			p := tc.got
			tr, ok := p.Transition.(*ui.Transition)
			if !ok || tr == nil || tr.Animation.Duration != tc.duration || tr.ExitDuration != tc.exit || !tr.Colors || p.Enter == nil || p.Exit == nil || *p.Enter != tc.enter || *p.Exit != tc.leave {
				t.Errorf("%s 预设不符：%+v", tc.name, p)
			}
		}
		dialog := motionDialog()
		dialogTr, _ := dialog.Transition.(*ui.Transition)
		if dialogTr == nil || dialogTr.Animation.Spring.Duration != DurSlow {
			t.Error("dialog 应使用 gentle 弹簧")
		}
		feedback := motionFeedback()
		fbTr, _ := feedback.Transition.(*ui.Transition)
		if fbTr == nil || fbTr.Animation.Duration != DurSnap || !fbTr.Colors || feedback.Enter != nil || feedback.Exit != nil || fbTr.Pose || fbTr.Opacity {
			t.Errorf("feedback 预设不符：%+v", feedback)
		}
		pos, neg := motionPopover(4), motionPopover(-4)
		if pos.Enter == nil || neg.Enter == nil || pos.Enter == neg.Enter || pos.Enter.Pose.Y != 4 || neg.Enter.Pose.Y != -4 {
			t.Error("不同 offsetY 的 popover 预设不应共享 Enter 指针")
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
		exitStyle := &ui.Style{Pose: s.Pose{Y: 4}}
		for _, tc := range []struct {
			tr   ui.Transition
			exit *ui.Style
		}{
			{ui.Transition{Animation: ui.Animation{Duration: DurSnap}, Colors: true}, nil},
			{ui.Transition{ExitDuration: DurBase, Colors: true}, exitStyle},
		} {
			got := motionTransition(tc.tr, nil, tc.exit)
			gotTr, _ := got.Transition.(*ui.Transition)
			if gotTr == nil || gotTr.Animation.Duration != tc.tr.Animation.Duration || gotTr.ExitDuration != tc.tr.ExitDuration || gotTr.Colors != tc.tr.Colors || got.Exit != tc.exit {
				t.Errorf("正常模式应保留自定义过渡：%+v", got)
			}
		}
	}, 100, 100)
	setAppReduceMotion(t, true)
	ui.NewTesterWith(func() {
		tr := ui.Transition{Animation: springSnappy, Pose: true}
		got := motionTransition(tr, nil, &ui.Style{Opacity: s.Frac(0)})
		if got != (ui.Style{}) {
			t.Errorf("减少动效应清除自定义过渡：%+v", got)
		}
	}, 100, 100, ui.TesterOptions{ReduceMotion: true})
}

// 退出快照在移除那一帧按当时的过渡创建，退出途中切换偏好由 mygo 运行时处理，不在本测试覆盖范围内。
func TestMotionSystemTransitionPreferenceChange(t *testing.T) {
	show := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Column().Key("shell").Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
			ui.Show(show, func() {
				ui.Box().Key("item").Style(ui.Style{Width: s.Px(40), Height: s.Px(20)}.With(motionPopover(4))).Label("item")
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
	tester.SetReduceMotion(true)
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
	var press, hover ui.Style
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
	if press != (ui.Style{}) || hover != (ui.Style{}) || num.roll.Peek() != 1 || num.fade.Peek() != 1 {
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
