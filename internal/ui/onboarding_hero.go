package mcodeui

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	// onboardingNodeSize 是插画节点的直径。
	onboardingNodeSize = Space8 + Space5
	// onboardingLinkHeight 是插画节点连线的粗细。
	onboardingLinkHeight = Space0
	// onboardingHeroFrameInterval 是欢迎页 Draw 重画的帧间隔（约 30fps）。
	onboardingHeroFrameInterval = 33 * time.Millisecond
)

// onboardingEntryStyle 把交错淡入和升起动画合入基础样式。
func onboardingEntryStyle(base s.Attr, index int) s.Attr {
	k := motionEnter(index)
	return s.Of(base, s.Dynamic(func() s.Attr {
		v := k.Get()
		return s.Of(s.Y((1-v)*motionRiseOffset), s.Opacity(v))
	}))
}

// onboardingPulsePhase 按绘制时间计算循环动效相位：单向在 [0, 1) 内按 motionSweep 线性前进，
// alternate 为真时在 0→1→0 之间往返，每个半程时长为 motionSweep。
func onboardingPulsePhase(now time.Time, alternate bool) float32 {
	if motionSweep <= 0 {
		return 0
	}
	period := int64(motionSweep)
	if alternate {
		phase := now.UnixNano() % (2 * period)
		if phase < 0 {
			phase += 2 * period
		}
		k := float32(phase) / float32(period)
		if k > 1 {
			return 2 - k
		}
		return k
	}
	phase := now.UnixNano() % period
	if phase < 0 {
		phase += period
	}
	return float32(phase) / float32(period)
}

// renderOnboardingHero 展示引导首页的两个连接节点。
func renderOnboardingHero() {
	accent := ThemeAccent()
	border := ThemeBorder()
	reduced := reduceMotion()
	ui.Row().Key("onboarding-illustration").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
		for i, label := range []string{"mcode", "Magpie"} {
			if i > 0 {
				ui.Box().Key("onboarding-link-"+label).Style(s.Grow(1), s.Height(Space2)).Draw(func(p *ui.Painter, r ui.Rect) {
					lineRect := ui.Rect{X: r.X, Y: r.Y + (r.H-onboardingLinkHeight)/2, W: r.W, H: onboardingLinkHeight}
					p.Fill(lineRect, border, 0)
					k := float32(0)
					if !reduced && !p.ReduceMotion() {
						k = onboardingPulsePhase(p.Now(), false)
						p.AnimationFrameRate(30)
					}
					dotRect := ui.Rect{
						X: r.X + k*max(float32(0), r.W-Space2),
						Y: r.Y + (r.H-Space2)/2,
						W: Space2,
						H: Space2,
					}
					p.Fill(dotRect, accent, Space2/2)
				})
			}
			ui.Column().Key("onboarding-node-"+label).Style(s.Align(s.Center), s.Gap(Space2)).Children(func() {
				node := ui.Row().Key("onboarding-node-icon-"+label).Style(s.Width(onboardingNodeSize), s.Height(onboardingNodeSize), s.Radius(RadiusPill), s.Align(s.Center), s.Justify(s.Center))
				node.Draw(func(p *ui.Painter, r ui.Rect) {
					glow := float32(0)
					if !reduced && !p.ReduceMotion() {
						glow = onboardingPulsePhase(p.Now(), true)
						p.AnimationFrameRate(30)
					}
					p.Fill(r, accent.Alpha(0.08+0.1*glow), r.H/2)
					p.Border(r, accent.Alpha(0.25+0.3*glow), Hairline, r.H/2)
				})
				node.Children(func() {
					if label == "mcode" {
						renderProviderRowIcon("mcode", IconMD)
					} else if label == "Magpie" {
						ui.Icon(IconNetwork()).Style(s.Width(IconMD), s.Height(IconMD), s.TextColor(accent))
					} else {
						ui.Icon(IconSparkles()).Style(s.Width(IconMD), s.Height(IconMD), s.TextColor(accent))
					}
				})
				ui.Text(label).Style(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeSecondaryText()))
			})
		}
	})
}

// onboardingBadge 为状态变化提供淡入，并为检查中状态显示脉冲。
func onboardingBadge(key, text string, tone Tone) {
	var row ui.Element
	if !reduceMotionPeek() {
		k := motionKeyframes([]ui.Keyframe{{Value: 0}, {At: animateDuration(motionIconFade), Value: 1, Ease: ui.Linear}})
		row = ui.Row().Key(key + "-" + text).Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Gap(Space1), s.Align(s.Center), s.Opacity(k.Get()))
		}))
	} else {
		row = ui.Row().Key(key+"-"+text).Style(s.Gap(Space1), s.Align(s.Center))
	}
	row.Children(func() {
		if text == locale.T("miscOnboardingChecking") || text == locale.T("setExtChecking") {
			accent := ThemeAccent()
			reduced := reduceMotionPeek()
			ui.Box().Key(key+"-checking").Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill)).Draw(func(p *ui.Painter, r ui.Rect) {
				glow := float32(0)
				if !reduced && !p.ReduceMotion() {
					glow = onboardingPulsePhase(p.Now(), true)
					p.AnimationFrameRate(30)
				}
				p.Fill(r, accent.Alpha(0.4+0.6*glow), r.H/2)
			})
		}
		Badge(nil, text, tone)
	})
}
