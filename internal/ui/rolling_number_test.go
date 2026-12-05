package mcodeui

import (
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// rollingDigits 拆字符、rollingAlign 右对齐补位：位数变多时高位补空，变少时截掉高位。
func TestRollingDigitsAndAlign(t *testing.T) {
	digits := []struct {
		value int
		want  string
	}{{0, "0"}, {7, "7"}, {42, "42"}, {-12, "-12"}}
	for _, tc := range digits {
		if got := string(rollingDigits(tc.value)); got != tc.want {
			t.Fatalf("rollingDigits(%d) = %q, want %q", tc.value, got, tc.want)
		}
	}
	aligns := []struct {
		prev, next, want string
	}{
		{"99", "100", "\x0099"},
		// 位数变少：旧值右对齐截到新长度，剩下的两位都从 0 变成 9，都要滚动。
		{"100", "99", "00"},
		{"1234", "1235", "1234"},
	}
	for _, tc := range aligns {
		got := string(rollingAlign([]byte(tc.prev), []byte(tc.next)))
		if got != tc.want {
			t.Fatalf("rollingAlign(%q, %q) = %q, want %q", tc.prev, tc.next, got, tc.want)
		}
	}
}

// 滚动位移：k 到 1 时进入字符归位到 0，离场字符已完全移出到 -lineH（被裁剪隐藏）；值变大时进入字符在下方、离场字符向上走。
func TestRollingShift(t *testing.T) {
	cases := []struct {
		k, dir          float32
		wantIn, wantOut float32
	}{
		{0, 1, 16, 0},
		{0.5, 1, 8, -8},
		{0.5, -1, -8, 8},
		{1, 1, 0, -16},
	}
	for _, tc := range cases {
		in, out := rollingShift(tc.k, tc.dir, 16)
		if in != tc.wantIn || out != tc.wantOut {
			t.Fatalf("rollingShift(%v, %v, 16) = (%v, %v), want (%v, %v)", tc.k, tc.dir, in, out, tc.wantIn, tc.wantOut)
		}
	}
}

// 变化的数字位才滚动：进入字符从下方升起、离场字符向上离开；不变的数字位完全静止。
func TestRollingDigitCellMovesOnlyChangedChar(t *testing.T) {
	setAppReduceMotion(t, false)
	var num *motionNumber
	tt := ui.NewTester(func() {
		num = newMotionNumber()
		num.Play()
		ui.Column().Key("digit-shell").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			rollingDigitCell("digit-move", 0, '4', '5', 1, num)
			rollingDigitCell("digit-still", 0, '0', '0', 1, num)
		})
	}, 200, 100)

	in0, ok := tt.Find("5")
	if !ok {
		t.Fatalf("未找到进入字符 5，texts: %q", tt.Texts())
	}
	out0, hasOut := tt.Find("4")
	if !hasOut {
		t.Fatalf("滚动中应渲染离场字符，texts: %q", tt.Texts())
	}
	still0, ok := tt.Find("0")
	if !ok {
		t.Fatalf("未找到静止字符 0，texts: %q", tt.Texts())
	}
	if in0.Y <= out0.Y+0.5 {
		t.Fatalf("进入字符应从下方升起，got in=%v out=%v", in0.Y, out0.Y)
	}

	tt.Advance(motionRoll / 2)

	inMid, ok := tt.Find("5")
	if !ok {
		t.Fatal("滚动途中找不到进入字符 5")
	}
	outMid, hasOutMid := tt.Find("4")
	stillMid, ok := tt.Find("0")
	if !ok {
		t.Fatal("滚动途中找不到静止字符 0")
	}
	if !(inMid.Y < in0.Y-0.5 && inMid.Y > -0.5) {
		t.Fatalf("进入字符应向上靠近原位，got %v -> %v", in0.Y, inMid.Y)
	}
	if !(outMid.Y < out0.Y-0.5) {
		t.Fatalf("离场字符应向上移动，got %v -> %v", out0.Y, outMid.Y)
	}
	if math.Abs(float64(stillMid.Y-still0.Y)) > 0.5 {
		t.Fatalf("数值不变的数字位不应移动，got %v -> %v", still0.Y, stillMid.Y)
	}
	if !hasOutMid {
		t.Fatal("滚动途中应保留离场字符")
	}
}

// 数值不变时整串数字静止、首帧不播放滚动；变化时只换末位字符。
func TestRollingNumberKeepsUnchangedDigitsStill(t *testing.T) {
	setAppReduceMotion(t, false)
	value := ui.NewSignal(1234)
	tt := ui.NewTester(func() {
		ui.Column().Key("roll-shell").Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			rollingNumber("roll-int", value.Get)
		})
	}, 200, 100)

	whole, ok := tt.Find("1234")
	if !ok {
		t.Fatalf("应渲染整串数字，texts: %q", tt.Texts())
	}
	thousand, ok := tt.Find("1")
	if !ok {
		t.Fatalf("应渲染千位字符，texts: %q", tt.Texts())
	}
	// 首帧不滚动：再跑一帧，位置不变。
	tt.Frame()
	if again, ok := tt.Find("1234"); !ok || again.Y != whole.Y {
		t.Fatalf("数值不变时整串数字不应移动，got %+v -> %+v ok=%v", whole, again, ok)
	}

	value.Set(1235)
	tt.Frame()
	if !rollingLabelShown(tt, "4") || !rollingLabelShown(tt, "5") {
		t.Fatalf("滚动中应同时有离场与进入字符，texts: %q", tt.Texts())
	}
	if y, ok := tt.Find("1"); !ok || y.Y != thousand.Y {
		t.Fatalf("千位不应移动，got %+v -> %+v ok=%v", thousand, y, ok)
	}

	tt.Advance(motionRoll + 100*time.Millisecond)
	if rollingLabelShown(tt, "4") {
		t.Fatalf("滚动结束后离场字符应消失，texts: %q", tt.Texts())
	}
	if !rollingLabelShown(tt, "5") {
		t.Fatalf("滚动结束后应保留进入字符，texts: %q", tt.Texts())
	}
}

// rollingLabelShown 报告当前帧是否有完全等于 s 的文字或 Label。
func rollingLabelShown(tt *ui.Tester, s string) bool {
	for _, text := range tt.Texts() {
		if text == s {
			return true
		}
	}
	return false
}
