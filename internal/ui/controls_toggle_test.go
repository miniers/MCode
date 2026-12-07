package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSwitchClick(t *testing.T) {
	on := ui.NewSignal(false)
	called := false
	tester := ui.NewTester(func() {
		Switch("switch", on, "测试开关", func(value bool) { called = value })
	}, 200, 100)
	if err := tester.Click("测试开关"); err != nil {
		t.Fatal(err)
	}
	if !called || !on.Peek() {
		t.Fatal("点击未传出取反后的值")
	}
}

func TestSwitchDisabled(t *testing.T) {
	on := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		SwitchDisabled("switch", on, "禁用开关")
	}, 200, 100)
	if err := tester.Click("禁用开关"); err != nil {
		t.Fatal(err)
	}
	if on.Peek() {
		t.Fatal("禁用开关响应了点击")
	}
}

func TestSwitchNoVisibleLabelText(t *testing.T) {
	on := ui.NewSignal(false)
	tester := ui.NewTester(func() {
		ui.Row().Children(func() {
			Switch("switch", on, "测试开关", nil)
			SwitchDisabled("switch-disabled", on, "禁用开关")
		})
	}, 200, 100)
	if texts := visibleTexts(tester); len(texts) != 0 {
		t.Fatalf("开关不应渲染可见文字，实际 texts=%v", texts)
	}
	for _, tc := range []struct {
		label    string
		disabled bool
	}{
		{label: "测试开关", disabled: false},
		{label: "禁用开关", disabled: true},
	} {
		info, ok := tester.AccessNamed(tc.label)
		if !ok || info.Role != ui.RoleSwitch || info.Name != tc.label || info.Disabled != tc.disabled {
			t.Fatalf("开关无障碍信息异常 %q: info=%+v ok=%v", tc.label, info, ok)
		}
		rect, ok := tester.Find(tc.label)
		if !ok || rect.W != 36 {
			t.Fatalf("开关尺寸异常 %q: rect=%+v ok=%v", tc.label, rect, ok)
		}
	}
}

func TestSegmentedClick(t *testing.T) {
	selected, changed := ui.NewSignal(0), -1
	tester := ui.NewTester(func() {
		Segmented("segments", selected, []Segment{{Label: "第一项"}, {Label: "第二项", Count: 12}}, func(index int) { changed = index })
	}, 300, 100)
	if _, ok := tester.Find("12"); !ok {
		t.Fatal("未显示选项数量")
	}
	if err := tester.Click("第二项"); err != nil {
		t.Fatal(err)
	}
	if selected.Peek() != 1 || changed != 1 {
		t.Fatalf("选中 = %d，回调 = %d", selected.Peek(), changed)
	}
}

func TestSegmentedIgnoresOutOfRangeSelection(t *testing.T) {
	selected := ui.NewSignal(0)
	var calls []int
	tt := ui.NewTester(func() {
		Segmented("segments", selected, []Segment{{Label: "甲"}, {Label: "乙"}, {Label: "丙"}}, func(index int) {
			calls = append(calls, index)
		})
	}, 300, 100)
	selected.Set(-1)
	tt.Frame()
	if len(calls) != 0 {
		t.Fatalf("越界下标 -1 不应触发 onChange，实际 calls=%v", calls)
	}
	selected.Set(1)
	tt.Frame()
	if len(calls) != 1 || calls[0] != 1 {
		t.Fatalf("合法下标 1 应触发 onChange(1)，实际 calls=%v", calls)
	}
}

func TestSwitchTrackColor(t *testing.T) {
	ui.NewTester(func() {
		winActive := ui.Current().WindowActive()
		ui.Effect(func() {
			off := ThemeBorder().Mix(ThemePrimaryText(), switchOffTextMix)
			if got := switchTrackColor(true, true); got != s.Palette.Accent {
				t.Errorf("聚焦打开态轨道 = %v，期望 %v", got, s.Palette.Accent)
			}
			if got := switchTrackColor(false, true); got != ThemeTertiaryText().Alpha(inactiveAccentAlpha) {
				t.Errorf("失焦打开态轨道 = %v", got)
			}
			if got := switchTrackColor(false, false); got != off {
				t.Errorf("关闭态轨道 = %v，期望 %v", got, off)
			}
			if got := inactiveAccent(winActive.Get(), s.Palette.Accent); got != s.Palette.Accent {
				t.Errorf("聚焦时强调色 = %v，期望 %v", got, s.Palette.Accent)
			}
		})
	}, 200, 100)
}

func TestSegmentedSelectedBackgroundContrastsTrack(t *testing.T) {
	resetRuntimeTheme(t)
	for _, dark := range []bool{false, true} {
		var got, overlaySelected, surface s.Color
		tester := ui.NewTesterWith(func() {
			ui.Effect(func() {
				got = segmentSelectedBackground()
				overlaySelected = ThemeOverlaySelected()
				surface = ThemeSurface()
			})
		}, 100, 100, ui.TesterOptions{Dark: dark})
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
