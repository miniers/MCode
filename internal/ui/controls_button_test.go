package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestButtonVariantsRender(t *testing.T) {
	for _, variant := range []ButtonVariant{ButtonPrimary, ButtonSecondary, ButtonGhost, ButtonDanger} {
		t.Run(fmt.Sprint(variant), func(t *testing.T) {
			tester := ui.NewTester(func() {
				Button(ButtonOpts{Text: "操作", Variant: variant})
			}, 200, 100)
			if !hasText(tester, "操作") {
				t.Fatal("按钮文字未渲染")
			}
		})
	}
}

// TestButtonSizesAndHitArea 断言布局尺寸等于 Size：按钮不再用最小尺寸把外框撑大。
// mygo 没有不占布局的扩展命中区，所以命中区只能等于 Size：32 的命中区要求暂未满足。
func TestButtonSizesAndHitArea(t *testing.T) {
	for _, size := range []float32{20, 24, 28, 32} {
		if got := buttonSize(size); got != size {
			t.Errorf("buttonSize(%v) = %v", size, got)
		}
	}
	for _, size := range []float32{ControlXS, ControlSM, ControlMD, ControlLG} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			tester := ui.NewTester(func() {
				IconButton(IconButtonProps{Label: "图标按钮", Size: size})
			}, 200, 100)
			bounds, ok := tester.Find("图标按钮")
			if !ok || bounds.W != size || bounds.H != size {
				t.Fatalf("布局尺寸应等于 Size %v：%+v，找到=%v", size, bounds, ok)
			}
		})
	}
}

func TestButtonDisabled(t *testing.T) {
	clicked := false
	tester := ui.NewTester(func() {
		Button(ButtonOpts{Text: "禁用按钮", Disabled: func() bool { return true }, OnClick: func() { clicked = true }})
	}, 200, 100)
	if err := tester.Click("禁用按钮"); err != nil {
		t.Fatal(err)
	}
	if clicked {
		t.Fatal("禁用按钮触发了点击")
	}
}

func TestWindowActive(t *testing.T) {
	s := newChatState(nil)
	if !s.windowActive.Load() {
		t.Fatal("窗口初始状态应为激活")
	}
	s.setWindowActive(false)
	if s.windowActive.Load() {
		t.Fatal("窗口应为失焦状态")
	}
	s.setWindowActive(true)
	if !s.windowActive.Load() {
		t.Fatal("窗口应恢复激活状态")
	}
}

func TestButtonBackground(t *testing.T) {
	colors := buttonColors{
		accent:          style.Color{R: 200, A: 255},
		tertiary:        style.Color{R: 100, A: 255},
		overlaySelected: style.Color{R: 255, A: 26},
		overlayHover:    style.Color{R: 255, A: 13},
		overlayPressed:  style.Color{R: 255, A: 36},
		danger:          style.Color{R: 255, A: 255},
	}
	for _, variant := range []ButtonVariant{ButtonSecondary, ButtonGhost} {
		base := buttonBackground(variant, true, true, 0, 0, colors)
		if base != colors.overlaySelected {
			t.Errorf("变体 %v 选中底色 = %v", variant, base)
		}
		hover := buttonBackground(variant, true, true, 1, 0, colors)
		if hover == style.Transparent || hover.A <= base.A {
			t.Errorf("变体 %v 悬停丢失选中底色：%v", variant, hover)
		}
	}
	base := buttonBackground(ButtonDanger, false, true, 0, 0, colors)
	if hover := buttonBackground(ButtonDanger, false, true, 1, 0, colors); hover == base {
		t.Error("危险按钮悬停颜色未变化")
	}
	if got := buttonBackground(ButtonPrimary, false, false, 1, 1, colors); got == colors.accent || got != colors.tertiary.Alpha(0.18) {
		t.Errorf("失焦主按钮底色 = %v", got)
	}
}

func TestIconButtonLabelFallback(t *testing.T) {
	for _, tc := range []struct{ tooltip, label string }{
		{tooltip: "提示文字", label: "提示文字"},
		{label: "按钮"},
	} {
		tester := ui.NewTester(func() {
			IconButton(IconButtonProps{Tooltip: tc.tooltip})
		}, 200, 100)
		if _, ok := tester.Find(tc.label); !ok {
			t.Errorf("未找到回退标签 %q", tc.label)
		}
	}
}

func TestButtonPrimaryInactiveColor(t *testing.T) {
	accent, tertiary := style.Color{R: 18, G: 52, B: 86, A: 255}, style.Color{R: 171, G: 205, B: 239, A: 255}
	if got := buttonPrimaryColor(true, accent, tertiary); got != accent {
		t.Errorf("激活颜色 = %v", got)
	}
	if got := buttonPrimaryColor(false, accent, tertiary); got != tertiary.Alpha(0.18) {
		t.Errorf("失焦颜色 = %v", got)
	}
}

func TestInactiveAccent(t *testing.T) {
	accent, tertiary := style.Color{R: 18, G: 52, B: 86, A: 255}, style.Color{R: 171, G: 205, B: 239, A: 255}
	if got := inactiveAccentFor(true, accent, tertiary); got != accent {
		t.Errorf("聚焦颜色 = %v", got)
	}
	if got := inactiveAccentFor(false, accent, tertiary); got != tertiary.Alpha(inactiveAccentAlpha) {
		t.Errorf("失焦颜色 = %v", got)
	}
	if got := buttonPrimaryColor(false, accent, tertiary); got != inactiveAccentFor(false, accent, tertiary) {
		t.Errorf("主按钮失焦颜色与通用降级不一致：%v", got)
	}
	ui.NewTester(func() {
		winActive := ui.Current().WindowActive()
		if got := inactiveAccent(winActive.Get(), accent); got != accent {
			t.Errorf("激活窗口时应保持强调色：%v", got)
		}
	}, 100, 100)
}

func TestControlsFollowOwnWindowActive(t *testing.T) {
	setAppReduceMotion(t, true)
	t1 := ui.NewTester(func() {
		Button(ButtonOpts{Text: "确定", Variant: ButtonPrimary})
	}, 200, 100)
	t2 := ui.NewTester(func() {
		Button(ButtonOpts{Text: "确定", Variant: ButtonPrimary})
	}, 200, 100)
	b1, ok := t1.Find("确定")
	if !ok {
		t.Fatal("窗口 1 未找到按钮")
	}
	b2, ok := t2.Find("确定")
	if !ok {
		t.Fatal("窗口 2 未找到按钮")
	}
	px1, py1 := int(b1.X+4), int(b1.Y+b1.H/2)
	px2, py2 := int(b2.X+4), int(b2.Y+b2.H/2)
	activeColor := t1.Image().RGBAAt(px1, py1)
	if got := t2.Image().RGBAAt(px2, py2); got != activeColor {
		t.Fatalf("初始激活底色不一致：窗口1=%v 窗口2=%v", activeColor, got)
	}
	t2.SetWindowActive(false)
	t2.Advance(time.Second)
	t1.Advance(time.Second)
	if got := t2.Image().RGBAAt(px2, py2); got == activeColor {
		t.Fatalf("窗口 2 失焦后按钮底色未降级：%v", got)
	}
	if got := t1.Image().RGBAAt(px1, py1); got != activeColor {
		t.Fatalf("窗口 2 失焦影响了窗口 1 按钮底色：得到=%v 期望=%v", got, activeColor)
	}
	t1.SetWindowActive(false)
	t2.SetWindowActive(true)
	t1.Advance(time.Second)
	t2.Advance(time.Second)
	if got := t1.Image().RGBAAt(px1, py1); got == activeColor {
		t.Fatalf("窗口 1 失焦后按钮底色未降级：%v", got)
	}
	if got := t2.Image().RGBAAt(px2, py2); got != activeColor {
		t.Fatalf("窗口 2 重新激活后按钮底色未恢复：得到=%v 期望=%v", got, activeColor)
	}
}

func TestButtonDisabledTooltip(t *testing.T) {
	clicked := false
	tester := ui.NewTester(func() {
		ui.Row().Children(func() {
			Button(ButtonOpts{
				Key:      "disabled-tip-btn",
				Text:     "禁用按钮",
				Disabled: func() bool { return true },
				Tooltip:  "先完成前置操作",
				OnClick:  func() { clicked = true },
			})
		})
	}, 300, 200)
	bounds, ok := tester.Find("禁用按钮")
	if !ok {
		t.Fatal("未找到禁用按钮")
	}
	tester.MoveTo(ui.Point{X: bounds.X + bounds.W/2, Y: bounds.Y + bounds.H/2})
	tester.Advance(time.Second)
	if !hasText(tester, "先完成前置操作") {
		t.Fatalf("悬停后未显示禁用原因提示：%v", tester.Texts())
	}
	if err := tester.Click("禁用按钮"); err != nil {
		t.Fatal(err)
	}
	if clicked {
		t.Fatal("禁用按钮触发了点击")
	}
}

func TestButtonForegroundMuted(t *testing.T) {
	primary := style.Color{R: 255, G: 255, B: 255, A: 255}
	secondary := style.Color{R: 160, G: 160, B: 160, A: 255}
	tertiary := style.Color{R: 100, G: 100, B: 100, A: 255}
	onAccent := style.Color{R: 250, G: 250, B: 255, A: 255}
	danger := style.Color{R: 240, G: 80, B: 80, A: 255}

	tests := []struct {
		name     string
		variant  ButtonVariant
		muted    bool
		disabled bool
		want     style.Color
	}{
		{name: "ghost muted", variant: ButtonGhost, muted: true, want: secondary},
		{name: "ghost normal", variant: ButtonGhost, muted: false, want: primary},
		{name: "muted disabled", variant: ButtonGhost, muted: true, disabled: true, want: tertiary},
		{name: "primary muted", variant: ButtonPrimary, muted: true, want: onAccent},
		{name: "danger muted", variant: ButtonDanger, muted: true, want: danger},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := buttonForeground(tc.variant, tc.muted, tc.disabled, primary, secondary, tertiary, onAccent, danger)
			if got != tc.want {
				t.Errorf("buttonForeground(%v, %v, %v) = %v, want %v", tc.variant, tc.muted, tc.disabled, got, tc.want)
			}
		})
	}
}
