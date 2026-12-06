package mcodeui

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

// magpiePageConnected 报告网关是否已连上且状态已知；未知时先按未连接处理。
func magpiePageConnected(st *SettingsState) bool {
	connected, known := magpieConnected(st)
	return known && connected
}

func magpiePageHasGateways(st *SettingsState) bool {
	gateways, _ := magpieGateways(st)
	return len(gateways) > 0
}

func magpiePageHasInstalledAgents(st *SettingsState) bool {
	return magpiePageHasGateways(st) && len(magpieInstalledAgents(st)) > 0
}

// retryPiMagpieLoad 清除 pi 端点的加载错误并重新发起拉取。
func retryPiMagpieLoad(st *SettingsState) {
	st.mu.Lock()
	st.piMagpie.err = ""
	st.piMagpie.loaded = false
	st.mu.Unlock()
	magpieLoadFor(st, "pi")()
	st.publish(settingsDomainProviders)
}

var pageMagpie = settingsPage{
	ID: "magpie", Title: "Magpie", Icon: IconNetwork(),
	Sections: []settingsSection{
		{ID: "sec-magpie-gateways", Title: "网关", TitleKey: "setExtMagpieSecGateways", Rows: []setting{{ID: "row-magpie-gateways", Control: customFullWidth(func(st *SettingsState) {
			phase := func() string {
				st.domainSignal(settingsDomainProviders).Get()
				connected, known := magpieConnected(st)
				if !known {
					return "unknown"
				}
				if !connected {
					return "connect"
				}
				return "list"
			}
			errMsg := ui.NewMemo(func() string {
				st.domainSignal(settingsDomainProviders).Get()
				_, _, _, errText, _ := magpieEndpointsFor(st, "pi")
				return errText
			})
			ui.Show(func() bool { return phase() == "unknown" }, func() {
				ui.Show(func() bool { return errMsg.Get() != "" }, func() {
					ui.Row().Key("row-magpie-gateways-load-err").
						Style(s.Width(s.Fill), s.Padding(settingsRowPadY, settingsRowPadX), s.Align(s.Center), s.Gap(Space3)).
						Children(func() {
							ui.Text(func() string { return locale.T("setExtLoadFailed", "err", errMsg.Get()) }).
								Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger()), s.Grow(1))
							retryLabel := locale.T("commonRetry")
							Button(ButtonOpts{
								Key:     "btn-magpie-gateways-retry",
								Text:    retryLabel,
								Label:   retryLabel,
								Variant: ButtonSecondary,
								Size:    ControlSM,
								OnClick: func() { retryPiMagpieLoad(st) },
							})
						})
				}, func() {
					ui.Row().Key("row-magpie-gateways-loading").
						Style(s.Padding(settingsRowPadY, settingsRowPadX)).
						Children(func() {
							LoadingIndicator("magpie-gateways-loading-indicator", locale.T("setExtLoadingEllipsis"), IconSM)
						})
				})
			})
			ui.Show(func() bool { return phase() == "connect" }, func() {
				renderMagpieConnectForm(st)
			})
			ui.Show(func() bool { return phase() == "list" }, func() {
				ui.For(func() []CustomEndpoint {
					st.domainSignal(settingsDomainProviders).Get()
					gateways, _ := magpieGateways(st)
					return gateways
				}, func(gw CustomEndpoint) string { return gw.ID }, func(gw CustomEndpoint) {
					renderMagpieGatewayListRow(st, gw, func() { openMagpieGatewaySheet(st, gw.ID) })
					renderSettingsDivider("div-magpie-gateway-" + gw.ID)
				})
				addGatewayLabel := locale.T("setExtMagpieAddGateway")
				button := ui.ButtonBase().Key("row-magpie-gateway-add").Label(addGatewayLabel).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(
							s.Width(s.Fill), s.Padding(settingsRowPadY, settingsRowPadX),
							s.MinHeight(settingsRowMinHeight), s.Cursor(s.CursorPointer),
							s.Hover(s.Background(ThemeHover())),
						)
					}))
				focusRing(button)
				button.OnClick(func() {
					openMagpieGatewaySheet(st, "")
				})
				button.Children(func() {
					ui.Row().Key("row-magpie-gateway-add-content").Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
						ui.Text(addGatewayLabel).Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeAccent()))
						}))
						ui.Box().Key("row-magpie-gateway-add-spacer").Style(s.Grow(1))
					})
				})
			})
		})}, {ID: "row-magpie-personas", TitleKey: "setExtMagpiePersonas", Visible: magpiePageConnected, Control: link(func(st *SettingsState) string {
			if count, known := magpiePersonaCount(st); known {
				return fmt.Sprintf("%d", count)
			}
			return ""
		}, "magpie-personas")}}},
		{ID: "sec-magpie-agents", Title: "智能体路由", TitleKey: "setExtMagpieSecAgents", Visible: magpiePageHasInstalledAgents, Rows: []setting{
			magpieAgentRouteRow("claude"),
			magpieAgentRouteRow("codex"),
			magpieAgentRouteRow("pi"),
		}},
		{ID: "sec-magpie-models", Title: "模型矩阵", TitleKey: "setExtMagpieSecModels", Visible: magpiePageHasInstalledAgents, Rows: []setting{
			{ID: "row-magpie-model-matrix", Control: customFullWidth(renderMagpieModelMatrix)},
		}},
	},
}

func init() { settingsTreePageDefs = append(settingsTreePageDefs, pageMagpie) }

func renderPageMagpie(st *SettingsState) { renderSettingsTreePage(st, pageMagpie) }
