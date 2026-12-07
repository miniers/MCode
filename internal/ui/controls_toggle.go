package mcodeui

import (
	"strconv"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const switchDisabledOpacity = 0.45

// switchOffTextMix 是关闭态轨道向文字色混合的比例，与 mygo 原生开关一致。
const switchOffTextMix float32 = 0.15

// switchTrackColor 返回开关轨道底色：关闭态是中性轨道，打开态用强调色；
// 窗口失焦时强调色降级。白色滑块与文字由 mygo 绘制，不受影响。
func switchTrackColor(active, on bool) s.Color {
	off := ThemeBorder().Mix(ThemePrimaryText(), switchOffTextMix)
	if !on {
		return off
	}
	return inactiveAccentFor(active, s.Palette.Accent, ThemeTertiaryText())
}

type Segment struct {
	Label    string
	Count    int
	Disabled bool
}

// Segmented 使用索引表示选项；Count 大于零时显示数量。
// selected 为 -1 时没有选中项；onChange 在 selected 变化时调用（程序写入也算），挂载时不调用。
func Segmented(key any, selected *ui.Signal[int], segments []Segment, onChange func(int)) ui.Element {
	return segmentedControl(key, selected, segments, onChange, false)
}

// SegmentedFill 与 Segmented 相同，但各段等分整条轨道：轨道被拉满时
// 每段宽度一致、点击位置与选项一一对应，用于独占一行的选择控件。
func SegmentedFill(key any, selected *ui.Signal[int], segments []Segment, onChange func(int)) ui.Element {
	return segmentedControl(key, selected, segments, onChange, true)
}

// segmentSelectedBackground 返回分段控件选中项底色；深色下卡片色比轨道暗，看不出选中。
func segmentSelectedBackground() s.Color {
	if isDark() {
		return ThemeOverlaySelected()
	}
	return ThemeSurface()
}

func segmentedControl(key any, selected *ui.Signal[int], segments []Segment, onChange func(int), fill bool) ui.Element {
	if selected == nil {
		selected = ui.NewSignal(0)
	}
	parts := ui.SegmentedBase(selected)
	track := parts.Group.Style(s.Direction(s.Horizontal), s.Radius(RadiusSM), s.Background(s.Palette.SurfaceHover))
	if key != nil {
		track.Key(key)
	}
	track.Children(func() {
		for _, segment := range segments {
			item := parts.Segment().Label(segment.Label).Disabled(segment.Disabled)
			base := s.Of(s.Height(ControlSM), s.Padding(0, settingsCompactPadX), s.Radius(RadiusXS), s.Justify(s.Center), s.Align(s.Center))
			if fill {
				base = s.Of(base, s.Grow(1))
			}
			checkedBase := s.Of(s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.08)}), s.FontWeight(500))
			if segment.Disabled {
				item.Style(
					base,
					s.TextColor(ThemeTertiaryText),
					s.Checked(checkedBase),
				)
			} else {
				item.Style(
					base,
					s.TextColor(s.Palette.TextMuted),
					s.Hover(s.Background(s.Palette.Text.Alpha(OverlayFaint)), s.TextColor(s.Palette.Text)),
					s.Checked(checkedBase, s.TextColor(s.Palette.Text)),
				)
			}
			item.Style(
				s.When(func() bool { return !isDark() }, s.Checked(s.Background(s.Palette.Surface))),
				s.When(isDark, s.Checked(s.Background(s.Palette.Text.Alpha(0.10)))),
				s.When(func() bool { return !reduceMotion() }, motionFeedbackStyle),
			)
			focusRing(item)
			item.Children(func() {
				ui.Text(segment.Label).Style(s.FontSize(uiFontBind(TypeFootnote)), s.SingleLine(true))
				if segment.Count > 0 {
					ui.Text(strconv.Itoa(segment.Count)).Style(s.FontSize(uiFontBind(TypeCaption)), s.SingleLine(true), s.When(func() bool { return !reduceMotion() }, motionFeedbackStyle))
				}
			})
		}
	})
	if onChange != nil {
		mounted := false
		ui.Watch(selected.Get, func(v, _ int) {
			if mounted && v >= 0 && v < len(segments) {
				onChange(v)
			}
			mounted = true
		})
	}
	return track
}

// switchKnobDuration 是开关滑块滑过轨道的时长，与 mygo 原生开关一致。
const switchKnobDuration = 140 * time.Millisecond

// switchControl 是 mygo 原生开关的外观加窗口失焦降级：轨道与滑块自绘，轨道的强调色在窗口失焦时退为三级文本色。
// extra 并进根元素的样式（一个元素只有一份 Style，调用方不能再单独调 .Style）。
func switchControl(on *ui.Signal[bool], label string, extra s.Attr) ui.Element {
	winActive := ui.Current().WindowActive()
	el := ui.SwitchBase(on).Label(label).Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), extra)
	el.Children(func() {
		track := ui.Box().Style(s.Width(36), s.Height(ControlXS), s.NoShrink(true))
		knob := motionAnimateTo(func() float32 {
			if on.Get() {
				return 1
			}
			return 0
		}, switchKnobDuration, EaseOut)
		track.Draw(func(p *ui.Painter, r ui.Rect) {
			t := p.Theme()
			off := t.Resolve(t.Border).Mix(t.Resolve(t.Text), switchOffTextMix)
			accent := inactiveAccentFor(winActive.Peek(), t.Resolve(t.Accent), t.Resolve(ThemeTertiaryText()))
			pos := knob.Peek()
			p.Fill(r, off.Mix(accent, pos), r.H/2)
			const in = 2
			d := r.H - 2*in
			k := ui.Rect{X: r.X + in + pos*(r.W-r.H), Y: r.Y + in, W: d, H: d}
			p.Shadow(k, d/2, 0, 1, 3, 0, s.RGBA(0, 0, 0, 0.25))
			p.Fill(k, s.RGB(255, 255, 255), d/2)
		})
		// Draw 不追踪信号：滑块、窗口激活和主题变化时重画。
		ui.Effect(func() {
			knob.Get()
			winActive.Get()
			ThemeAccent()
			ThemeTertiaryText()
			track.Repaint()
		})
	})
	return el
}

// Switch 使用开关并在状态变化时调用 onChange；onChange 在 on 变化时调用（程序写入也算），挂载时不调用。
func Switch(key any, on *ui.Signal[bool], label string, onChange func(bool)) ui.Element {
	if label == "" {
		label = locale.T("miscSwitchLabel")
	}
	if on == nil {
		on = ui.NewSignal(false)
	}
	switcher := switchControl(on, label, s.Attr{})
	if key != nil {
		switcher.Key(key)
	}
	focusRing(switcher)
	if onChange != nil {
		mounted := false
		ui.Watch(on.Get, func(v, _ bool) {
			if mounted {
				onChange(v)
			}
			mounted = true
		})
	}
	return switcher
}

// SwitchDisabled 显示不可操作的开关；on 可以是 bool、func() bool、*ui.Signal[bool] 或 *ui.Memo[bool]。
func SwitchDisabled[V ui.BoolValue](key any, on V, label string) ui.Element {
	if label == "" {
		label = locale.T("miscSwitchLabel")
	}
	read := func() bool {
		switch x := any(on).(type) {
		case bool:
			return x
		case func() bool:
			return x()
		case *ui.Signal[bool]:
			return x.Get()
		case *ui.Memo[bool]:
			return x.Get()
		}
		return false
	}
	shown := ui.NewSignal(ui.Untrack(read))
	ui.Watch(read, func(v, _ bool) { shown.Set(v) })
	switcher := switchControl(shown, label, s.Opacity(switchDisabledOpacity)).Disabled(true)
	if key != nil {
		switcher.Key(key)
	}
	return switcher
}
