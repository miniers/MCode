package mcodeui

import (
	"context"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 续跑横幅：MCode 重启会打断正在跑的 Swarm 子代理，重开工程后这些 bee 处于「已中断」状态，
// 连同重启前排队的派发条目一起等用户决定。面板里的这条细横栏提供「继续运行」与「放弃」两个出口。
// 放弃只清标记、不删任何文件，所以不弹二次确认。

// swarmResumeClient 是续跑所需的客户端能力；本地 Client 实现了它，旧实现或 FakeClient
// 没有实现时不显示横幅（宁可少一个按钮，也不让面板渲染失败）。
type swarmResumeClient interface {
	ResumeInterruptedSwarm(ctx context.Context, leadThreadID string) (int, error)
	DismissInterruptedSwarm(ctx context.Context, leadThreadID string) (int, error)
}

// 请求进行中的标记按 chatState 记录，只用于禁用按钮与提示失败原因（风格同 chatFindStates）。
var (
	swarmResumeMu   sync.Mutex
	swarmResumeBusy = make(map[*chatState]bool)
)

// swarmResumeBusyFor 返回该 chatState 是否有续跑/放弃请求在途。
func swarmResumeBusyFor(s *chatState) bool {
	swarmResumeMu.Lock()
	defer swarmResumeMu.Unlock()
	return swarmResumeBusy[s]
}

// setSwarmResumeBusy 设置该 chatState 的请求在途标记。
func setSwarmResumeBusy(s *chatState, busy bool) {
	swarmResumeMu.Lock()
	defer swarmResumeMu.Unlock()
	if busy {
		swarmResumeBusy[s] = true
		return
	}
	delete(swarmResumeBusy, s)
}

// swarmInterruptedBannerTitle 生成横幅文案；interrupted 为 0 时返回空串。
func swarmInterruptedBannerTitle(interrupted int) string {
	if interrupted <= 0 {
		return ""
	}
	return locale.T("swmInterruptedBanner", "count", interrupted)
}

// renderSwarmInterruptedBanner 在 bee 列表上方渲染续跑横幅；没有中断条目时不占布局。
func renderSwarmInterruptedBanner(s *chatState, leadThreadID string, interrupted int) {
	c := ui.Current()
	if s == nil || c == nil {
		return
	}
	title := swarmInterruptedBannerTitle(interrupted)
	if title == "" {
		return
	}
	client, ok := s.client.(swarmResumeClient)
	if !ok || client == nil {
		return
	}
	leadID := leadThreadID
	if leadID == "" {
		return
	}
	busy := swarmResumeBusyFor(s)
	key := "swarm-interrupted-banner"

	ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			a := ThemeWarning()
			return style.Of(
				style.Width(style.Fill), style.Radius(RadiusLG),
				style.Background(buttonOverlay(ThemeSurface(), a.Alpha(0.10))),
				style.BorderWidth(1), style.BorderColor(a.Alpha(0.40)),
				style.Padding(Space2, Space4, Space2, Space3), style.Gap(Space3), style.Align(style.Center),
				style.Margin(0, 0, Space3, 0),
			)
		})).
		Children(func() {
			ui.Text(title).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Grow(1), style.MinWidth(0), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.MaxLines(2))
				}))
			ui.Row().Key(key+"-actions").Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
				renderApprovalButton(key+"-resume", locale.T("swmResumeAction"), locale.T("swmResumeTip"), true, busy, func() {
					resumeInterruptedSwarm(s, leadID)
				})
				renderApprovalButton(key+"-dismiss", locale.T("swmDiscard"), locale.T("swmResumeDismissTip"), false, busy, func() {
					dismissInterruptedSwarm(s, leadID)
				})
			})
		})
}

// resumeInterruptedSwarm 在后台续跑被打断的子代理：请求期间禁用按钮，完成后刷新 Swarm 状态。
func resumeInterruptedSwarm(s *chatState, leadID string) {
	if s == nil || leadID == "" || swarmResumeBusyFor(s) {
		return
	}
	client, ok := s.client.(swarmResumeClient)
	if !ok || client == nil {
		return
	}
	setSwarmResumeBusy(s, true)

	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()

		n, err := client.ResumeInterruptedSwarm(ctx, lid)
		setSwarmResumeBusy(s, false)
		if err != nil {
			s.setToast(locale.T("swmErrResume", "err", err.Error()))
		} else {
			s.setToast(locale.T("swmResumedToast", "count", n))
		}
		s.refreshSwarm()
		invalidateSwarmState(s)
	}(leadID)
}

// dismissInterruptedSwarm 在后台放弃续跑：只清中断标记与排队条目，不删任何文件。
func dismissInterruptedSwarm(s *chatState, leadID string) {
	if s == nil || leadID == "" || swarmResumeBusyFor(s) {
		return
	}
	client, ok := s.client.(swarmResumeClient)
	if !ok || client == nil {
		return
	}
	setSwarmResumeBusy(s, true)

	go func(lid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		n, err := client.DismissInterruptedSwarm(ctx, lid)
		setSwarmResumeBusy(s, false)
		if err != nil {
			s.setToast(locale.T("swmErrDismissResume", "err", err.Error()))
		} else {
			s.setToast(locale.T("swmDismissedResumeToast", "count", n))
		}
		s.refreshSwarm()
		invalidateSwarmState(s)
	}(leadID)
}
