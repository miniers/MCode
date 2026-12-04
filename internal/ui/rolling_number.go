package mcodeui

import (
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// rollingDigits 把整数拆成要逐位渲染的字符，负号单独占一位；0 渲染成 "0"。
func rollingDigits(value int) []byte {
	return []byte(strconv.Itoa(value))
}

// rollingAlign 把 prev 右对齐到 next 的长度：位数变多时高位补 0（这一位没有离场字符），
// 位数变少时从高位截掉多余字符。被截掉的最高位没有离场动画，这是刻意简化：位数变化只在
// 一帧里出现，为它再维持一套离场字符不划算。
func rollingAlign(prev, next []byte) []byte {
	out := make([]byte, len(next))
	if len(prev) > len(next) {
		prev = prev[len(prev)-len(next):]
	}
	off := len(next) - len(prev)
	for i, ch := range prev {
		out[off+i] = ch
	}
	return out
}

// rollingShift 返回滚动进度 k（0 到 1）时进入字符与离场字符的纵向位移：
// dir 为 +1（值变大）时进入字符从下方升起、离场字符向上离开；-1 时方向相反。
func rollingShift(k, dir, lineH float32) (in, out float32) {
	return dir * (1 - k) * lineH, -dir * k * lineH
}

// rollingNumber 渲染 value，值变化时只滚动字符不同的那几位：进入的字符从下方（变大）
// 或上方（变小）滑入并淡入，离场的字符反向滑出并淡出；首次渲染与数值不变时完全静止。
// 容器带整串数字的 Label，读屏与测试都能把它当一个数看。
// value 是读信号的函数：值变化时重建数字位并播一次滚动，播完静止，减少动效时直接落在终点。
func rollingNumber(key string, value func() int) ui.Element {
	row := ui.Row().Key(key).Label(func() string { return strconv.Itoa(value()) })
	num := newMotionNumber()
	var (
		first  = true
		cur    []byte  // 当前显示的字符
		shown  []byte  // 变化前显示的字符，滚动期间就是离场的那一份
		last   int     // 上一次的数值，用来判断变大还是变小
		dir    float32 = 1
		serial         = ui.NewSignal(0)
	)
	ui.Watch(value, func(v, _ int) {
		cur = rollingDigits(v)
		if first {
			first, last, shown = false, v, cur
			return
		}
		shown = rollingDigits(last)
		dir = 1
		if v < last {
			dir = -1
		}
		last = v
		num.Play()
		serial.Set(serial.Peek() + 1)
	})
	row.Children(func() {
		ui.Dynamic(func() {
			serial.Get()
			digits, aligned := cur, rollingAlign(shown, cur)
			for i := range digits {
				rollingDigitCell(key, i, aligned[i], digits[i], dir, num)
			}
		})
	})
	return row
}

// rollingDigitCell 渲染一个数字位：进入字符排在前面并参与布局，决定这个数字位的宽度，
// 离场字符绝对定位叠在上面，滚动播完（num.roll 到 1）后移除。位移用自身高度的百分比（Pose.YPercent），
// 单元按自然行高裁剪，所以不需要测量数字高度。
func rollingDigitCell(key string, idx int, from, to byte, dir float32, num *motionNumber) ui.Element {
	rolling := from != 0 && from != to
	cell := ui.Box().Key(key + "/digit/" + strconv.Itoa(idx)).Style(ui.Style{Overflow: s.Clip})
	return cell.Children(func() {
		in := ui.Text(string(to))
		if !rolling {
			return
		}
		in.Style(func() ui.Style {
			inShift, _ := rollingShift(num.roll.Get(), dir, 100)
			return ui.Style{Pose: s.Pose{YPercent: inShift}, Opacity: s.Frac(num.fade.Get())}
		})
		ui.Show(func() bool { return num.roll.Get() < 1 }, func() {
			ui.Text(string(from)).Style(func() ui.Style {
				_, outShift := rollingShift(num.roll.Get(), dir, 100)
				return ui.Style{Position: s.Absolute, Top: s.Px(0), Pose: s.Pose{YPercent: outShift}, Opacity: s.Frac(1 - num.fade.Get())}
			})
		})
	})
}
