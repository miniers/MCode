package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSwitchClick(t *testing.T) {
	on := false
	called := false
	tester := ui.NewTester(func() {
		Switch("switch", &on, "测试开关", func(value bool) { called = value })
	}, 200, 100)
	if err := tester.Click("测试开关"); err != nil {
		t.Fatal(err)
	}
	if !called || !on {
		t.Fatal("点击未传出取反后的值")
	}
}

func TestSwitchDisabled(t *testing.T) {
	changed := false
	tester := ui.NewTester(func() {
		// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
		if SwitchDisabled("switch", false, "禁用开关").Changed() {
			changed = true
		}
	}, 200, 100)
	if err := tester.Click("禁用开关"); err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("禁用开关响应了点击")
	}
}

func TestSegmentedClick(t *testing.T) {
	selected, changed := 0, -1
	tester := ui.NewTester(func() {
		Segmented("segments", &selected, []Segment{{Label: "第一项"}, {Label: "第二项", Count: 12}}, func(index int) { changed = index })
	}, 300, 100)
	if _, ok := tester.Find("12"); !ok {
		t.Fatal("未显示选项数量")
	}
	if err := tester.Click("第二项"); err != nil {
		t.Fatal(err)
	}
	if selected != 1 || changed != 1 {
		t.Fatalf("选中 = %d，回调 = %d", selected, changed)
	}
}

func TestSwitchTrackColor(t *testing.T) {
	ui.NewTester(func() {
		off := s.Palette.Border.Mix(s.Palette.Text, switchOffTextMix)
		if got := switchTrackColor(true, true); got != s.Palette.Accent {
			t.Errorf("聚焦打开态轨道 = %v，期望 %v", got, s.Palette.Accent)
		}
		if got := switchTrackColor(false, true); got != ThemeTertiaryText().Alpha(inactiveAccentAlpha) {
			t.Errorf("失焦打开态轨道 = %v", got)
		}
		if got := switchTrackColor(false, false); got != off {
			t.Errorf("关闭态轨道 = %v，期望 %v", got, off)
		}
		if got := inactiveAccent(s.Palette.Accent); got != s.Palette.Accent {
			t.Errorf("聚焦时强调色 = %v，期望 %v", got, s.Palette.Accent)
		}
	}, 200, 100)
}

func TestSegmentedSelectedBackgroundContrastsTrack(t *testing.T) {
	for _, dark := range []bool{false, true} {
		var got, overlaySelected, surface s.Color
		tester := ui.NewTester(func() {
			got = segmentSelectedBackground()
			overlaySelected = ThemeOverlaySelected()
			surface = ThemeSurface()
		}, 100, 100)
		tester.SetDark(dark)
		tester.Frame()
		if dark {
			if got != overlaySelected {
				t.Errorf("深色模式选中底色 = %v，期望 %v", got, overlaySelected)
			}
			if got == surface {
				t.Errorf("深色模式选中底色不应等于卡片色 %v", surface)
			}
		} else if got != surface {
			t.Errorf("浅色模式选中底色 = %v，期望 %v", got, surface)
		}
	}
}
