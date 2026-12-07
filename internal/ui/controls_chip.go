package mcodeui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 现有胶囊迁移对照：
// 头部工具区 → 多按钮容器，需保留组合布局，不能直接替换为单个 Capsule。
// internal/ui/composer_capsules.go:73 renderComposerCapsule → Capsule{Tone: ToneNeutral, Size: ControlMD, Interactive: true, Dismissible: true}；实时状态用 LeadingDot。
// internal/ui/kanban_modal.go:368 kanbanHeaderPill → Capsule{Tone: ToneAccent, Size: ControlSM, Interactive: true}；实心样式需另行处理。
// internal/ui/settings_status.go:16 settingBadge → Badge(..., ToneNeutral)。
// internal/ui/git_pr_ui.go:528 renderGitPRTag → Badge(..., ToneNeutral)。
// internal/ui/chat_header.go:757 renderGitBranchCapsule → Capsule{Tone: ToneNeutral, Size: ControlMD, Interactive: true}；独立无障碍名称需另行处理。
// internal/ui/timeline_rows.go:458 renderUserMessageFileCapsule → Capsule{Tone: ToneNeutral, Size: ControlXS}；原有描边和文件名截断需迁移时处理。

// Tone 定义胶囊的语义色。
type Tone int

const (
	ToneNeutral Tone = iota
	ToneAccent
	ToneSuccess
	ToneWarning
	ToneDanger
)

// CapsuleProps 定义胶囊内容和交互。
type CapsuleProps struct {
	Key         any
	Text        string
	Icon        *ui.SVG
	LeadingDot  *Status
	Tone        Tone
	Size        float32
	Interactive bool
	Selected    func() bool // 可变状态：传 sig.Get 或闭包；nil 为否
	Dismissible bool
	Tooltip     string
	OnClick     func()
	OnDismiss   func()
}

func toneColors(tone Tone) (s.Color, s.Color, s.Color) {
	border := s.Palette.Text.Alpha(0.10)
	switch tone {
	case ToneAccent:
		color := s.Palette.Accent
		return color, color.Alpha(0), border
	case ToneSuccess:
		color := s.Palette.Success
		return color, color.Alpha(0.1), border
	case ToneWarning:
		color := s.Palette.Warning
		return color, color.Alpha(0.1), border
	case ToneDanger:
		color := s.Palette.Danger
		return color, color.Alpha(0.1), border
	default:
		return s.Palette.TextMuted, s.Palette.SurfaceHover, border
	}
}

// capsuleSelectedColors 返回选中胶囊的前景与底色：底色是强调色的低透明叠加，
// 窗口失焦时随强调色一起降级；前景文字保持不变。
func capsuleSelectedColors(active bool) (s.Color, s.Color) {
	return ThemeAccent(), inactiveAccentFor(active, ThemeAccentSubtle(), ThemeTertiaryText())
}

// Capsule 渲染带可选图标、状态点和关闭按钮的胶囊。
func Capsule(p CapsuleProps) ui.Element {
	height := p.Size
	if height <= 0 {
		height = ControlSM
	}
	font := TypeCaption
	if height >= ControlMD {
		font = TypeFootnote
	}
	winActive := ui.Current().WindowActive()
	var capsule ui.Element
	if p.Interactive {
		capsule = ui.ButtonBase().Label(p.Text)
		if p.OnClick != nil {
			capsule.OnClick(p.OnClick)
		}
	} else {
		capsule = ui.Row().Label(p.Text)
	}
	fgConst, bgConst, _ := toneColors(p.Tone)
	// 前景色写在容器上，图标与文字继承。
	capsule.Style(
		s.Height(uiSizeBind(height)), s.Radius(RadiusPill), s.Padding(0, Space2), s.Gap(Space1), s.Align(s.Center),
	)
	if p.Selected == nil {
		capsule.Style(s.Background(bgConst), s.TextColor(fgConst))
	} else {
		capsule.Style(
			s.Background(func() s.Color {
				if isOn(p.Selected) {
					_, bg := capsuleSelectedColors(winActive.Get())
					return bg
				}
				return themeToneBg(p.Tone)
			}),
			s.TextColor(func() s.Color {
				if isOn(p.Selected) {
					fg, _ := capsuleSelectedColors(winActive.Get())
					return fg
				}
				return themeToneFg(p.Tone)
			}),
		)
	}
	if p.Interactive {
		capsule.Style(
			s.Pressed(s.Background(s.Palette.SurfacePressed)),
			s.When(func() bool { return !isOn(p.Selected) }, s.Hover(s.Background(s.Palette.SurfaceHover))),
		)
	}
	if p.Key != nil {
		capsule.Key(p.Key)
	}
	if p.Tooltip != "" {
		capsule.Tooltip(p.Tooltip)
	}
	return capsule.Children(func() {
		if p.LeadingDot != nil {
			StatusDot(nil, *p.LeadingDot, p.Text)
		} else if p.Icon != nil {
			ui.Icon(p.Icon).Style(s.Width(IconSM), s.Height(IconSM))
		}
		ui.Text(p.Text).Style(s.FontSize(uiFontBind(font)), s.SingleLine(true))
		if p.Dismissible {
			ui.ButtonBase().Label(locale.T("miscDismissChipLabel", "text", p.Text)).
				Style(s.Width(ControlSM), s.Height(ControlSM), s.Radius(RadiusPill), s.Hover(s.Background(s.Palette.SurfaceHover))).OnClick(p.OnDismiss).Children(func() {
				ui.Icon(IconX()).Style(s.Width(Space4), s.Height(Space4))
			})
		}
	})
}

// Badge 渲染紧凑的方角标记。
func Badge(key any, text string, tone Tone) ui.Element {
	fg, bg, _ := toneColors(tone)
	row := ui.Row().Label(text).Style(
		s.Padding(Space0, Space2), s.Radius(RadiusXS), s.Background(bg), s.TextColor(fg),
	).Children(func() {
		ui.Text(text).Style(s.FontSize(uiFontBind(TypeCaption)), s.SingleLine(true))
	})
	if key != nil {
		row.Key(key)
	}
	return row
}

func themeToneFg(tone Tone) s.Color {
	switch tone {
	case ToneAccent:
		return ThemeAccent()
	case ToneSuccess:
		return ThemeSuccess()
	case ToneWarning:
		return ThemeWarning()
	case ToneDanger:
		return ThemeDanger()
	default:
		return ThemeSecondaryText()
	}
}

func themeToneBg(tone Tone) s.Color {
	switch tone {
	case ToneAccent:
		return ThemeAccent().Alpha(0)
	case ToneSuccess:
		return ThemeSuccess().Alpha(0.1)
	case ToneWarning:
		return ThemeWarning().Alpha(0.1)
	case ToneDanger:
		return ThemeDanger().Alpha(0.1)
	default:
		return ThemeOverlayHover()
	}
}

func statusDotColor(st Status) s.Color {
	switch st {
	case StatusRunning:
		return ThemeAccent()
	case StatusAttention:
		return ThemeWarning()
	case StatusError:
		return ThemeDanger()
	default:
		return ThemeTertiaryText()
	}
}

// statusDotPulsePeriod 是状态点呼吸的完整周期。
const statusDotPulsePeriod = 1600 * time.Millisecond

// statusDotPulseSteps 是一个呼吸周期里的色阶数，也决定重绘帧率。
const statusDotPulseSteps = 8

// StatusDot 渲染带无障碍名称的四态状态点。
func StatusDot(key any, st Status, label string) ui.Element {
	dot := ui.Box().Label(label)
	if key != nil {
		dot.Key(key)
	}
	size := s.Of(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill))
	if st != StatusRunning {
		if st == StatusIdle {
			return dot.Style(size, s.Background(ThemeTertiaryText))
		}
		var bg s.Color
		switch st {
		case StatusAttention:
			bg = s.Palette.Warning
		case StatusError:
			bg = s.Palette.Danger
		}
		return dot.Style(size, s.Background(bg))
	}
	c := ui.Current()
	dot.Style(size)
	ui.OnCleanup(func() {
		cancelMotionRepaint(c, dot)
	})
	// Draw 不追踪信号：减少动效切换时由 Effect 重画，运行中按固定帧率请求下一帧。
	ui.Effect(func() {
		if reduceMotion() {
			cancelMotionRepaint(c, dot)
		}
		dot.Repaint()
	})
	return dot.Draw(func(p *ui.Painter, r ui.Rect) {
		alpha := float32(1)
		if !reduceMotionPeek() && !p.ReduceMotion() {
			step := p.Now().UnixNano() / int64(statusDotPulsePeriod/statusDotPulseSteps) % statusDotPulseSteps
			phase := float32(step) / statusDotPulseSteps
			if phase > 0.5 {
				phase = 1 - phase
			}
			alpha = 0.35 + 1.3*phase
			requestMotionRepaint(c, dot, float32(statusDotPulseSteps)/float32(statusDotPulsePeriod.Seconds()))
		}
		p.Fill(r, statusDotColor(st).Alpha(alpha), r.H/2)
	})
}
