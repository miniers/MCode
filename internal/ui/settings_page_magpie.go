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
			ui.Show(func() bool { return phase() == "unknown" }, func() {
				ui.Dynamic(func() {
					st.domainSignal(settingsDomainProviders).Get()
					_, _, _, errText, _ := magpieEndpointsFor(st, "pi")
					if errText != "" {
						ui.Row().Key("row-magpie-gateways-load-err").
							Style(ui.Style{Width: s.Fill, Padding: s.Pad(settingsRowPadY, settingsRowPadX), Align: s.Center, Gap: Space3}).
							Children(func() {
								ui.Text(locale.T("setExtLoadFailed", "err", errText)).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Grow: 1})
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
						return
					}
					ui.Row().Key("row-magpie-gateways-loading").
						Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX)}).
						Children(func() {
							LoadingIndicator("magpie-gateways-loading-indicator", locale.T("setExtLoadingEllipsis"), IconSM)
						})
				})
			})
			ui.Show(func() bool { return phase() == "connect" }, func() {
				renderMagpieConnectForm(st)
			})
			ui.Show(func() bool { return phase() == "list" }, func() {
				ui.Dynamic(func() {
					st.domainSignal(settingsDomainProviders).Get()
					gateways, _ := magpieGateways(st)
					for i, gateway := range gateways {
						gw := gateway
						if i > 0 {
							renderSettingsDivider("div-magpie-gateway-" + gw.ID)
						}
						renderMagpieGatewayListRow(st, gw, func() { openMagpieGatewaySheet(st, gw.ID) })
					}
					if len(gateways) > 0 {
						renderSettingsDivider("div-magpie-gateway-add")
					}
				})
				addGatewayLabel := locale.T("setExtMagpieAddGateway")
				button := ui.ButtonBase().Key("row-magpie-gateway-add").Label(addGatewayLabel).
					Style(func() ui.Style {
						return ui.Style{
							Width: s.Fill, Padding: s.Pad(settingsRowPadY, settingsRowPadX),
							MinHeight: s.Px(settingsRowMinHeight), Cursor: s.CursorPointer,
							Hover: &ui.Style{Background: ThemeHover()},
						}
					})
				focusRing(button)
				button.OnClick(func() {
					openMagpieGatewaySheet(st, "")
				})
				button.Children(func() {
					ui.Row().Key("row-magpie-gateway-add-content").Style(ui.Style{Width: s.Fill, Align: s.Center}).Children(func() {
						ui.Text(addGatewayLabel).Style(func() ui.Style {
							return ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeAccent()}
						})
						ui.Box().Key("row-magpie-gateway-add-spacer").Style(ui.Style{Grow: 1})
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
