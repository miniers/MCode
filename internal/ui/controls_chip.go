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
	border := ThemeHairline()
	switch tone {
	case ToneAccent:
		color := ThemeAccent()
		return color, color.Alpha(0), border
	case ToneSuccess:
		color := ThemeSuccess()
		return color, color.Alpha(0.1), border
	case ToneWarning:
		color := ThemeWarning()
		return color, color.Alpha(0.1), border
	case ToneDanger:
		color := ThemeDanger()
		return color, color.Alpha(0.1), border
	default:
		return ThemeSecondaryText(), ThemeOverlayHover(), border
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
	// 前景色写在容器上，图标与文字继承。
	capsule.Style(func() ui.Style {
		selected := isOn(p.Selected)
		fg, bg, _ := toneColors(p.Tone)
		if selected {
			fg, bg = capsuleSelectedColors(winActive.Get())
		}
		st := ui.Style{
			Height: s.Px(uiSize(height)), Radius: RadiusPill, Padding: s.Pad(0, Space2), Gap: Space1, Align: s.Center,
			Background: bg, TextColor: fg,
		}
		if p.Interactive {
			st.Pressed = &ui.Style{Background: ThemeOverlayPressed()}
			if !selected {
				st.Hover = &ui.Style{Background: ThemeOverlayHover()}
			}
		}
		return st
	})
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
			ui.Icon(p.Icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM)})
		}
		ui.Text(p.Text).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(font), MaxLines: 1}
		})
		if p.Dismissible {
			ui.ButtonBase().Label(locale.T("miscDismissChipLabel", "text", p.Text)).
				Style(func() ui.Style {
					return ui.Style{
						Width: s.Px(ControlSM), Height: s.Px(ControlSM), Radius: RadiusPill,
						Hover: &ui.Style{Background: ThemeOverlayHover()},
					}
				}).OnClick(p.OnDismiss).Children(func() {
				ui.Icon(IconX()).Style(ui.Style{Width: s.Px(Space4), Height: s.Px(Space4)})
			})
		}
	})
}

// Badge 渲染紧凑的方角标记。
func Badge(key any, text string, tone Tone) ui.Element {
	row := ui.Row().Label(text).Style(func() ui.Style {
		fg, bg, _ := toneColors(tone)
		return ui.Style{Padding: s.Pad(Space0, Space2), Radius: RadiusXS, Background: bg, TextColor: fg}
	}).Children(func() {
		ui.Text(text).Style(func() ui.Style {
			return ui.Style{FontSize: uiFont(TypeCaption), MaxLines: 1}
		})
	})
	if key != nil {
		row.Key(key)
	}
	return row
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
	size := ui.Style{Width: s.Px(Space2), Height: s.Px(Space2), Radius: RadiusPill}
	if st != StatusRunning {
		return dot.Style(func() ui.Style {
			return size.With(ui.Style{Background: statusDotColor(st)})
		})
	}
	dot.Style(size)
	// Draw 不追踪信号：减少动效切换时由 Effect 重画，运行中按固定帧率请求下一帧。
	ui.Effect(func() {
		reduceMotion()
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
			p.AnimationFrameRate(float32(statusDotPulseSteps) / float32(statusDotPulsePeriod.Seconds()))
		}
		p.Fill(r, statusDotColor(st).Alpha(alpha), r.H/2)
	})
}
