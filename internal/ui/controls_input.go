package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

type TextFieldProps struct {
	Key         any
	Value       *ui.Signal[string]
	Placeholder string
	Label       string
	Size        float32
	// Width 非零时固定宽度；Grow 让输入框占满剩余空间，FillWidth 铺满整行。
	Width     float32
	MinWidth  float32
	Grow      bool
	FillWidth bool
	// Multiline 用 ui.TextArea 渲染，外观与单行一致；MinLines、MaxLines 限定可见行数。
	Multiline bool
	MinHeight float32
	MinLines  int
	MaxLines  int
	Icon      *ui.SVG
	Clearable bool
	// ClearLabel 是清空按钮的无障碍标签，空时用「清空」。
	ClearLabel string
	Password   bool
	ReadOnly   bool
	// Focused 由假变真时聚焦输入框（挂载时已为真则作为自动聚焦）；传 sig.Get 或闭包，nil 为否。
	Focused   func() bool
	AutoFocus bool
	Disabled  func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
	// OnChange 在 Value 变化时调用（程序写入也算），挂载时不调用。
	OnChange func(string)
	OnSubmit func(string)
	// OnFocusChange 在输入框获得或失去焦点时调用，供调用方跟踪失焦时机。
	OnFocusChange func(bool)
	// OnKeyDown 只对单行输入生效。
	OnKeyDown func(k ui.TextKey) bool
	// Trailing 渲染在输入框行内、清空按钮之后的附加控件。
	Trailing func()
}

type inputColors struct {
	border, strong, accent s.Color
}

func inputBorderColor(focused, hovered, disabled, windowActive bool, colors inputColors) s.Color {
	if disabled || !windowActive {
		return colors.border
	}
	if focused {
		return colors.accent
	}
	if hovered {
		return colors.strong
	}
	return colors.border
}

func TextField(p TextFieldProps) ui.Element {
	return renderTextField(p, false)
}

func SearchField(p TextFieldProps) ui.Element {
	if p.Icon == nil {
		p.Icon = IconSearch()
	}
	return renderTextField(p, true)
}

// textAreaLineHeight 是多行输入的行高倍数；指定 MinLines、MaxLines 时用它换算高度。
const textAreaLineHeight float32 = 1.4

// watchFocusRequest 在 want 由假变真时调用 focus；挂载时已为真则调用 first（元素尚未布局，应是 AutoFocus）。
func watchFocusRequest(want func() bool, first, focus func()) {
	if want == nil {
		return
	}
	mounted := false
	ui.Watch(want, func(on, _ bool) {
		switch {
		case !on:
		case mounted:
			focus()
		default:
			first()
		}
		mounted = true
	})
}

// watchValue 在 value 变化时调用 fn，挂载时不调用。
func watchValue(value *ui.Signal[string], fn func(string)) {
	if fn == nil {
		return
	}
	mounted := false
	ui.Watch(value.Get, func(v, _ string) {
		if mounted {
			fn(v)
		}
		mounted = true
	})
}

func renderTextField(p TextFieldProps, search bool) ui.Element {
	value := p.Value
	if value == nil {
		value = ui.NewSignal("")
	}
	height, radius, font := ControlMD, RadiusMD, TypeBody
	if search {
		height, radius, font = ControlMD, RadiusPill, TypeFootnote
	}
	if p.Size > 0 {
		height = p.Size
	}
	label := p.Label
	if label == "" {
		label = p.Placeholder
	}
	disabled := func() bool { return isOn(p.Disabled) }
	if p.Multiline {
		return renderTextArea(p, value, label, radius, font, disabled)
	}
	focused := ui.NewSignal(false)
	winActive := ui.Current().WindowActive()
	var in *ui.TextInputElement
	// 点清空或尾部内嵌控件时，不让整行的点击把焦点抢回输入框。
	overAccessory := false
	rowBase := s.Of(s.Height(height), s.Radius(radius), s.Padding(0, Space3), s.Gap(Space2), s.Align(s.Center), s.BorderWidth(1))
	if p.Width > 0 {
		rowBase = s.Of(rowBase, s.Width(p.Width))
	}
	if p.MinWidth > 0 {
		rowBase = s.Of(rowBase, s.MinWidth(p.MinWidth))
	}
	if p.Grow {
		rowBase = s.Of(rowBase, s.Grow(1))
	}
	if p.FillWidth {
		rowBase = s.Of(rowBase, s.Width(s.Fill))
	}
	row := ui.Row().Style(
		rowBase,
		s.Background(func() s.Color {
			if disabled() {
				return ThemeSurfaceCanvas()
			}
			return ThemeSurfaceRaised()
		}),
		s.BorderColor(func() s.Color {
			colors := inputColors{border: ThemeBorder(), strong: ThemeOverlay(inputBorderStrongOpacity), accent: ThemeAccent()}
			return inputBorderColor(focused.Get(), false, disabled(), winActive.Get(), colors)
		}),
		s.When(func() bool { return !disabled() && winActive.Get() && !focused.Get() },
			s.Hover(s.BorderColor(s.Palette.Text.Alpha(inputBorderStrongOpacity))),
		),
	)
	if p.Key != nil {
		row.Key(p.Key)
	}
	row.Children(func() {
		if p.Icon != nil {
			ui.Icon(p.Icon).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(s.Palette.TextMuted))
		}
		// 外观由外层 row 负责：输入框本身没有底色与边框。
		in = ui.TextInputBase(value).Placeholder(p.Placeholder)
		if p.OnSubmit != nil {
			in.OnSubmit(func() { p.OnSubmit(value.Peek()) })
		}
		if p.OnKeyDown != nil {
			in.OnTextKey(p.OnKeyDown)
		}
		in.Password(p.Password).ReadOnly(p.ReadOnly)
		in.Disabled(disabled).OnFocus(func(on bool) {
			focused.Set(on)
			if p.OnFocusChange != nil {
				p.OnFocusChange(on)
			}
		}).Style(
			s.PlaceholderColor(ThemeTertiaryText),
			s.FontSize(font),
			s.TextColor(func() s.Color {
				if disabled() {
					return ThemeTertiaryText()
				}
				return ThemePrimaryText()
			}),
			s.Grow(1),
			s.MinWidth(80),
			s.Overflow(s.Clip),
		)
		if label != "" {
			// 标签挂在输入框上，让按 Label 定位的点击直接命中输入框。
			in.Label(label)
		}
		in.Key("input")
		if p.AutoFocus {
			in.AutoFocus()
		}
		watchFocusRequest(p.Focused, func() { in.AutoFocus() }, func() { in.Focus() })
		watchValue(value, p.OnChange)
		if p.Clearable {
			ui.Show(func() bool { return value.Get() != "" }, func() {
				clearLabel := p.ClearLabel
				if clearLabel == "" {
					clearLabel = locale.T("miscClear")
				}
				IconButton(IconButtonProps{
					Key: "clear", Icon: IconX(), Label: clearLabel, Size: ControlXS,
					Variant: ButtonGhost, Disabled: p.Disabled,
					OnClick: func() { value.Set("") },
				}).OnHover(func(over bool) { overAccessory = over })
				ui.OnCleanup(func() { overAccessory = false })
			})
		}
		if p.Trailing != nil {
			ui.Row().Key("trailing").Style(s.Gap(Space1), s.Align(s.Center), s.NoShrink(true)).
				OnHover(func(over bool) { overAccessory = over }).Children(p.Trailing)
		}
	})
	row.OnClick(func() {
		if !overAccessory {
			in.Focus()
		}
	})
	return row
}

// inputBorderStrongOpacity 是悬停时边框的遮罩不透明度。
const inputBorderStrongOpacity = 0.22

// renderTextArea 渲染多行输入：沿用单行的圆角与底色，边框跟随焦点变色。
func renderTextArea(p TextFieldProps, value *ui.Signal[string], label string, radius, font float32, disabled func() bool) ui.Element {
	area := ui.TextArea(value).Placeholder(p.Placeholder)
	if p.ReadOnly {
		area.ReadOnly(true)
	}
	areaStyle := s.Of(
		s.Radius(radius), s.Padding(Space2, Space3),
		s.PlaceholderColor(ThemeTertiaryText), s.FontSize(font),
		s.Background(func() s.Color {
			if disabled() {
				return ThemeSurfaceCanvas()
			}
			return ThemeSurfaceRaised()
		}),
		s.TextColor(func() s.Color {
			if disabled() {
				return ThemeTertiaryText()
			}
			return ThemePrimaryText()
		}),
	)
	pad := 2 * Space2
	if p.MinLines > 0 || p.MaxLines > 0 {
		areaStyle = s.Of(areaStyle, s.LineHeight(textAreaLineHeight))
	}
	minHeight := p.MinHeight
	if p.MinLines > 0 {
		minHeight = max(minHeight, float32(p.MinLines)*font*textAreaLineHeight+pad)
	}
	if minHeight > 0 {
		areaStyle = s.Of(areaStyle, s.MinHeight(minHeight))
	}
	if p.MaxLines > 0 {
		areaStyle = s.Of(areaStyle, s.MaxHeight(float32(p.MaxLines)*font*textAreaLineHeight+pad))
	}
	if p.Width > 0 {
		areaStyle = s.Of(areaStyle, s.Width(p.Width))
	}
	if p.MinWidth > 0 {
		areaStyle = s.Of(areaStyle, s.MinWidth(p.MinWidth))
	}
	if p.Grow {
		areaStyle = s.Of(areaStyle, s.Grow(1))
	}
	if p.FillWidth {
		areaStyle = s.Of(areaStyle, s.Width(s.Fill))
	}
	area.Disabled(disabled).Style(areaStyle)
	if label != "" {
		area.Label(label)
	}
	if p.Key != nil {
		area.Key(p.Key)
	}
	if p.OnFocusChange != nil {
		area.OnFocus(p.OnFocusChange)
	}
	if p.AutoFocus {
		area.AutoFocus()
	}
	watchFocusRequest(p.Focused, func() { area.AutoFocus() }, func() { area.Focus() })
	watchValue(value, p.OnChange)
	return area.Element
}
