package mcodeui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/providernotice"
)

// 与 internal/harness 的 ErrKind* 常量取值一致；这里按字符串对齐。
const (
	errKindAuthRequired     = "auth_required"
	errKindAPIKeyRejected   = "api_key_rejected"
	errKindRateLimited      = "rate_limited"
	errKindContextExhausted = "context_exhausted"
)

// providerNoticeTitle 返回横幅标题。
func providerNoticeTitle(kind providernotice.Kind) string {
	switch kind {
	case providernotice.RateLimit:
		return locale.T("tlBannerRateLimit")
	case providernotice.Quota:
		return locale.T("tlBannerQuota")
	case providernotice.Auth:
		return locale.T("tlBannerAuth")
	case providernotice.Context:
		return locale.T("tlBannerContextFull")
	}
	return ""
}

// providerNoticeActionHint 返回横幅底部的处理指引；没有需要额外说明的动作时返回空串。
func providerNoticeActionHint(kind providernotice.Kind, errKind string) string {
	switch kind {
	case providernotice.Auth:
		if errKind == errKindAPIKeyRejected {
			return locale.T("tlBannerAPIKeyInvalid")
		}
		// 后端判出未登录时，Claude CLI 的凭证要在终端刷新，设置页的登录入口帮不上忙。
		if errKind == errKindAuthRequired {
			return locale.T("tlBannerClaudeLoginHint")
		}
		return locale.T("tlBannerAuthExpired")
	case providernotice.Context:
		return locale.T("tlBannerContextHint")
	}
	return ""
}

func providerNoticeOpensSettings(kind providernotice.Kind, errKind string) bool {
	return kind == providernotice.Auth && errKind != errKindAuthRequired
}

// providerNoticeStyle 返回横幅的图标与主色：限流用警告色、额度耗尽用危险色、
// 登录失效用强调色（提示用户去设置里重新登录）。
func providerNoticeStyle(kind providernotice.Kind) (*ui.SVG, style.Color) {
	switch kind {
	case providernotice.RateLimit:
		return IconOctagonAlert(), style.Palette.Warning
	case providernotice.Quota:
		return IconOctagonAlert(), style.Palette.Danger
	case providernotice.Auth:
		return IconLogIn(), style.Palette.Accent
	case providernotice.Context:
		return IconFoldVertical(), style.Palette.Warning
	}
	return IconInfo(), style.Palette.TextMuted
}

// renderProviderNoticeBanner 渲染限流 / 额度耗尽 / 登录失效 / 上下文已满的横幅行：
// 标题行（图标 + 标题）、原文正文、可选的「预计 X 后恢复」与处理引导。
// 未命中分类的 warning、error 仍走原来的药丸样式，由调用方决定。
func renderProviderNoticeBanner(s *chatState, m Message, kind providernotice.Kind, resetHint string) ui.Element {
	icon, fg := providerNoticeStyle(kind)
	return ui.Row().Key("msg-provider-banner-" + m.ID).Style(style.MaxWidth(timelineContentMaxWidth(s))).Children(func() {
		ui.Column().Key("provider-banner-"+m.ID).
			Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Radius(RadiusLG), style.Gap(Space1), style.Background(fg.Alpha(0.08)), style.BorderWidth(Hairline), style.BorderColor(fg.Alpha(0.28))).
			Children(func() {
				ui.Row().Key("provider-banner-head-"+m.ID).Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
					ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(fg))
					ui.Text(providerNoticeTitle(kind)).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(style.Bold), style.TextColor(fg))
				})
				ui.Text(strings.TrimSpace(m.Text)).
					Style(style.FontSize(scaledFontBind(TypeFootnote)), style.LineHeight(1.45), style.TextColor(style.Palette.TextMuted)).
					Selectable()
				if resetHint != "" {
					ui.Text(locale.T("tlBannerResetHint", "hint", resetHint)).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(fg.Alpha(0.85)))
				}
				if hint := providerNoticeActionHint(kind, m.ErrKind); hint != "" {
					ui.Text(hint).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(fg.Alpha(0.85)))
				}
				if s != nil && providerNoticeOpensSettings(kind, m.ErrKind) {
					providerID := s.threadProvider(s.chatSelectedThreadID())
					Button(ButtonOpts{
						Key:     "provider-banner-settings-" + m.ID,
						Text:    locale.T("tlBannerOpenProviderSettings"),
						Variant: ButtonSecondary,
						Size:    ControlSM,
						Label:   locale.T("tlBannerOpenProviderSettings"),
						OnClick: func() { openProviderSettings(s, providerID) },
					})
				}
				if kind == providernotice.RateLimit || kind == providernotice.Quota {
					renderCapacityAutoRetry(s, m, fg)
				}
			})
	})
}

// providerNoticeProgress 读横幅需要的会话状态：这条消息是否会话里的最新一条、会话是否还在跑。
func providerNoticeProgress(s *chatState, m Message) (isLast, running bool) {
	if s == nil {
		return false, false
	}
	s.mu.Lock()
	if n := len(s.messages); n > 0 {
		isLast = s.messages[n-1].ID == m.ID
	}
	threadID := s.selectedThreadID
	s.mu.Unlock()
	return isLast, s.isThreadRunning(threadID)
}

// capacityRetryRedrawDelay 返回倒计时下一次整秒跳变（或到点）前的重绘等待时长，
// 取整方式与 capacityRetrySeconds 对齐，确保秒数按秒更新且不早于到期时间。
func capacityRetryRedrawDelay(remaining time.Duration) time.Duration {
	if remaining <= 0 {
		return 0
	}
	secs := capacityRetrySeconds(remaining)
	toNextSecond := remaining - time.Duration(secs-1)*time.Second
	return min(remaining, toNextSecond)
}

// renderCapacityAutoRetry 渲染满载/限流横幅里的自动重试进度：宿主负责计时与重发，
// 这里只按会话摘要显示倒计时与取消按钮；没有在等待时给手动「继续」。
func renderCapacityAutoRetry(s *chatState, m Message, fg style.Color) {
	c := ui.Current()
	if s == nil {
		return
	}
	s.bindUIContext(c)
	type capacityRetryMode uint8
	const (
		capacityRetryNone capacityRetryMode = iota
		capacityRetryArmed
		capacityRetryManual
		capacityRetryNoAuto
		capacityRetryExhausted
	)
	tick := ui.NewSignal(uint64(0))
	modeSig := ui.NewSignal(capacityRetryNone)
	secsSig := ui.NewSignal(0)
	attemptsSig := ui.NewSignal(0)
	var cancelTimer func()
	ui.OnCleanup(func() {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
	})
	ui.WatchFunc(func() struct{} {
		_ = tick.Get()
		_ = s.timelineSignal().Get()
		return struct{}{}
	}, func(_, _ struct{}) {
		if cancelTimer != nil {
			cancelTimer()
			cancelTimer = nil
		}
		isLast, running := providerNoticeProgress(s, m)
		retry := s.threadAutoRetry(m.ID)
		if !retry.NextAt.IsZero() {
			remaining := max(retry.NextAt.Sub(c.Now()), 0)
			attemptsSig.Set(retry.Attempt)
			secsSig.Set(capacityRetrySeconds(remaining))
			modeSig.Set(capacityRetryArmed)
			if remaining > 0 {
				// 等待期间按整秒边界登记一次刷新，让倒计时按秒走；到点后等宿主推送新一轮的状态。
				cancelTimer = c.After(capacityRetryRedrawDelay(remaining), func() {
					tick.Set(tick.Peek() + 1)
				})
			}
			return
		}
		switch kind, _ := providernotice.Classify(m.ErrKind, m.Text); {
		case !errorRetryVisible(isLast, running):
			modeSig.Set(capacityRetryNone)
		case retry.MessageID != "":
			modeSig.Set(capacityRetryExhausted)
		case !providernotice.RetryWorthwhile(kind, m.Text):
			// 额度窗口这类要几个小时才恢复：自动重发没有意义，直接说明并给手动「继续」。
			modeSig.Set(capacityRetryNoAuto)
		default:
			// 已取消、宿主重启过，或由子代理与看板任务的调度方处理：只给手动「继续」。
			modeSig.Set(capacityRetryManual)
		}
	}, nil)
	ui.DynamicOn(modeSig.Get, func(mode capacityRetryMode) {
		switch mode {
		case capacityRetryArmed:
			ui.Row().Key("provider-banner-retry-"+m.ID).Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
				ui.Text(func() string {
					return locale.T("tlBannerAutoRetryIn", "secs", secsSig.Get(), "attempt", attemptsSig.Get(), "max", providernotice.RetryMaxAttempts)
				}).
					Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(fg.Alpha(0.85)))
				Button(ButtonOpts{
					Key:     "provider-banner-cancel-" + m.ID,
					Text:    locale.T("tlBannerCancelAutoRetry"),
					Variant: ButtonSecondary,
					Size:    ControlSM,
					Label:   locale.T("tlBannerCancelAutoRetry"),
					OnClick: func() { s.cancelCapacityRetry(m) },
				})
			})
		case capacityRetryManual:
			renderErrorActionButton("err-retry-btn-"+m.ID, locale.T("tlContinue"), locale.T("tlContinueTooltip"), IconRefreshCw(), fg, func() {
				retryErrorMessage(s, m)
			})
		case capacityRetryNoAuto:
			ui.Text(locale.T("tlBannerQuotaNoAutoRetry")).
				Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(fg.Alpha(0.85)))
			renderErrorActionButton("err-retry-btn-"+m.ID, locale.T("tlContinue"), locale.T("tlContinueTooltip"), IconRefreshCw(), fg, func() {
				retryErrorMessage(s, m)
			})
		case capacityRetryExhausted:
			ui.Text(locale.T("tlBannerAutoRetryExhausted")).
				Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(fg.Alpha(0.85)))
			renderErrorActionButton("err-retry-btn-"+m.ID, locale.T("tlContinue"), locale.T("tlContinueTooltip"), IconRefreshCw(), fg, func() {
				retryErrorMessage(s, m)
			})
		}
	})
}
