package mcodeui

import (
	"encoding/json"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

// refreshMagpieGatewaySnapshots 刷新网关变更影响的快照和模型目录。
func refreshMagpieGatewaySnapshots(st *SettingsState, client Client) {
	st.loadPiMagpieEndpoints()
	for _, agent := range magpieMatrixAgents {
		st.reloadAgentMagpie(agent)
	}
	st.publish(settingsDomainProviders)
	refreshCatalogAfterPiMagpieSave(st, client)
	st.refreshModels()
}

func magpieGateways(st *SettingsState) (gateways []CustomEndpoint, loaded bool) {
	st.domainSignal(settingsDomainProviders).Get()
	st.mu.Lock()
	loaded = st.endpoints.loaded && !st.endpoints.loading && st.endpoints.err == ""
	loading := st.endpoints.loading
	for _, ep := range st.endpoints.endpoints {
		if ep.Magpie {
			gateways = append(gateways, ep)
		}
	}
	st.mu.Unlock()
	if !loaded && !loading {
		loadCustomEndpoints(st)
	}
	return
}

func magpieConnected(st *SettingsState) (connected bool, known bool) {
	gateways, loaded := magpieGateways(st)
	if !loaded {
		return false, false
	}
	eligible := false
	for _, gw := range gateways {
		if gw.Enabled && gw.HasAPIKey {
			eligible = true
			break
		}
	}
	if !eligible {
		return false, true
	}
	endpoints, loading, loaded, errText, _ := magpieEndpointsFor(st, "pi")
	if !loaded {
		if !loading && errText == "" {
			magpieLoadFor(st, "pi")()
		}
		return false, false
	}
	if errText != "" {
		return false, false
	}
	unknown := false
	for _, gw := range gateways {
		if !gw.Enabled || !gw.HasAPIKey {
			continue
		}
		found := false
		for _, ep := range endpoints {
			if ep.ID == gw.ID {
				found = true
				if ep.Err == "" {
					return true, true
				}
				break
			}
		}
		if !found {
			unknown = true
		}
	}
	return false, !unknown
}

func magpieNavStatus(st *SettingsState) (string, bool) {
	connected, known := magpieConnected(st)
	if !known {
		return "Magpie", false
	}
	if connected {
		return "Magpie", true
	}
	return "Magpie", false
}

func magpieModelSource(st *SettingsState, agent, modelID string) (endpointID string, ok bool) {
	st.domainSignal(settingsDomainProviders).Get()
	endpoints, loading, loaded, errText, _ := magpieEndpointsFor(st, agent)
	if !loaded {
		if !loading && errText == "" {
			magpieLoadFor(st, agent)()
		}
		return "", false
	}
	if errText != "" {
		return "", false
	}
	for _, ep := range endpoints {
		for _, selected := range ep.Selected {
			if ep.ProviderID != "" && ep.ProviderID+"/"+selected == modelID {
				return ep.ID, true
			}
		}
	}
	return "", false
}

func magpiePersonaCount(st *SettingsState) (n int, known bool) {
	st.domainSignal(settingsDomainProviders).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, ep := range st.endpoints.endpoints {
		if !ep.Magpie || !ep.Enabled {
			continue
		}
		if text := strings.TrimSpace(ep.PersonasJSON); text != "" {
			var personas []json.RawMessage
			if json.Unmarshal([]byte(text), &personas) == nil && personas != nil {
				return len(personas), true
			}
		}
		if st.endpoints.editID == ep.ID && st.endpoints.personaTestShown && st.endpoints.personaTestResult.OK {
			return st.endpoints.personaTestResult.Count, true
		}
		break
	}
	return 0, false
}

func openMagpieGatewaySheet(st *SettingsState, gatewayID string) {
	st.mu.Lock()
	if st.endpoints.editing {
		closeCustomEndpointForm(st)
	}
	st.magpieHub.sheetGatewayID = gatewayID
	st.magpieHub.sheetSaving = false
	st.mu.Unlock()
	openSettingsSheet(st, "magpie-gateway", "")
}

func magpieOpenGatewayDraft(st *SettingsState, gatewayID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeMagpie && st.endpoints.editID == gatewayID {
		return true
	}
	if st.endpoints.editing {
		return false
	}
	if gatewayID == "" {
		openCustomEndpointForm(st, nil, endpointFormScopeMagpie)
		st.endpoints.editName = "Magpie"
		st.endpoints.editBaseURL = magpieDefaultBaseURL
		return true
	}
	for _, gw := range st.endpoints.endpoints {
		if gw.Magpie && gw.ID == gatewayID {
			openCustomEndpointForm(st, &gw, endpointFormScopeMagpie)
			return true
		}
	}
	return false
}

func renderMagpieGatewayListRow(st *SettingsState, gw CustomEndpoint, onOpen func()) {
	row := ui.ButtonBase().Key("row-magpie-gateway-" + gw.ID).Label(locale.T("setExtOpenItem", "name", gw.Name)).
		Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Width(s.Fill), s.Padding(settingsRowPadY, settingsRowPadX), s.MinHeight(settingsRowMinHeight),
				s.Hover(s.Background(ThemeHover())),
			)
		}))
	if onOpen != nil {
		row.OnClick(onOpen)
	}
	row.Children(func() {
		statusMemo := ui.NewMemo(func() magpieGatewayStatus {
			st.domainSignal(settingsDomainProviders).Get()
			endpoints, _, _, _, _ := magpieEndpointsFor(st, "pi")
			return magpieGatewayStatusOf(gw, endpoints)
		})
		pillMemo := ui.NewMemo(func() magpieGatewayStatus {
			status := statusMemo.Get()
			if status.Kind == magpieGatewayStatusDanger {
				status.Text = locale.T("setExtConnectFailed")
			}
			return status
		})
		ui.Column().Key("content-magpie-gateway-"+gw.ID).Style(s.Width(s.Fill), s.Gap(Space1)).Children(func() {
			ui.Row().Key("head-magpie-gateway-"+gw.ID).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(Space4)).Children(func() {
				ui.Column().Key("name-magpie-gateway-" + gw.ID).Style(s.Grow(1)).Children(func() {
					ui.Text(gw.Name).Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemePrimaryText()), s.SingleLine(true))
					}))
				})
				ui.Row().Key("actions-magpie-gateway-"+gw.ID).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(Space4)).Children(func() {
					ui.DynamicOn(pillMemo.Get, func(pill magpieGatewayStatus) {
						renderMagpieHubStatusPill("pill-magpie-gateway-"+gw.ID, pill)
					})
					ui.Icon(IconChevronRight()).Key("chevron-magpie-gateway-" + gw.ID).Style(s.Dynamic(func() s.Attr {
						return s.Of(s.Width(IconSM), s.Height(IconSM), s.TextColor(ThemeSecondaryText()))
					}))
				})
			})
			ui.Show(func() bool { return statusMemo.Get().Kind == magpieGatewayStatusDanger }, func() {
				ui.Text(func() string { return statusMemo.Get().Text }).Style(s.Dynamic(func() s.Attr {
					return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger()))
				}))
			})
		})
	})
}

func renderMagpieGatewaySheetBody(st *SettingsState, gatewayID string) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	ui.Watch(func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		finished := st.magpieHub.sheetSaving && !st.endpoints.saving && !st.endpoints.editing
		if finished || (!st.endpoints.saving && st.endpoints.editErr != "") {
			st.magpieHub.sheetSaving = false
		}
		st.mu.Unlock()
		return finished
	}, func(finished, _ bool) {
		if finished {
			closeSettingsSheet(st)
		}
	})
	if !magpieOpenGatewayDraft(st, gatewayID) {
		return
	}
	st.mu.Lock()
	shouldLoad := gatewayID != "" && st.endpoints.quotaProviderLoadedFor != gatewayID
	st.mu.Unlock()
	if shouldLoad {
		loadMagpieQuotaProviders(st, gatewayID)
	}
	if gatewayID != "" {
		gatewayByID := func() (gateway CustomEndpoint, busy, confirm bool) {
			st.mu.Lock()
			defer st.mu.Unlock()
			for _, ep := range st.endpoints.endpoints {
				if ep.ID == gatewayID {
					gateway = ep
					break
				}
			}
			busy = st.endpoints.saving || st.endpoints.testing || st.endpoints.personaTestBusy || st.endpoints.toggling || st.endpoints.deletingID != ""
			confirm = st.endpoints.deleteConfirmID == gatewayID
			return gateway, busy, confirm
		}
		gateway, _, _ := gatewayByID()
		renderSettingsSection("sec-magpie-gateway-operations", "", func() {
			renderSettingRow("row-magpie-gateway-enabled", locale.T("setExtEnabled"), func() {
				// 开关的无障碍标签带上网关名，行内标题保持「启用」。
				enabledSetting := setting{ID: "row-magpie-gateway-enabled", Title: locale.T("setExtEnableItem", "name", gateway.Name)}
				// 保存和回滚可合并为一次发布，启用值相同也要同步开关。
				toggleFunc(
					func(*SettingsState) (bool, bool) {
						st.domainSignal(settingsDomainProviders).Get()
						g, busy, _ := gatewayByID()
						return g.Enabled, busy
					},
					func(st *SettingsState, on bool) {
						g, _, _ := gatewayByID()
						toggleCustomEndpointEnabled(st, g, on)
					},
				).renderWithRevision(st, enabledSetting, false, st.domainSignal(settingsDomainProviders))
			})
			renderSettingsDivider("div-magpie-gateway-operations")
			renderSettingRow("row-magpie-gateway-operations", locale.T("setExtManage"), func() {
				ui.Row().Key("magpie-sheet-operations").Style(s.Gap(settingsCompactPadX)).Children(func() {
					refreshLabel := locale.T("setExtRefresh")
					isBusy := func() bool {
						st.domainSignal(settingsDomainProviders).Get()
						_, busy, _ := gatewayByID()
						return busy
					}
					refresh := ui.ButtonBase().Key("magpie-sheet-refresh").Label(refreshLabel).Disabled(isBusy)
					refresh.OnClick(func() {
						st.refreshPiMagpieEndpoints()
						st.publish(settingsDomainProviders)
					})
					refresh.Children(func() { ui.Text(refreshLabel) })
					delLabel := func() string {
						st.domainSignal(settingsDomainProviders).Get()
						_, _, confirm := gatewayByID()
						if confirm {
							return locale.T("setExtConfirmDelete")
						}
						return locale.T("commonDelete")
					}
					del := ui.ButtonBase().Key("magpie-sheet-delete").Label(delLabel).Disabled(isBusy)
					del.OnClick(func() {
						_, _, confirm := gatewayByID()
						if confirm {
							deleteCustomEndpoint(st, gatewayID)
							closeSettingsSheet(st)
						} else {
							st.mu.Lock()
							st.endpoints.deleteConfirmID = gatewayID
							st.mu.Unlock()
							st.publish(settingsDomainProviders)
						}
					})
					del.Children(func() { ui.Text(delLabel) })
				})
			})
		})
	}
	renderMagpieFormSnapshot(st, gatewayID, "gateway")
}

func renderMagpiePersonasSheetBody(st *SettingsState) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	ui.DynamicOn(func() bool {
		_, loaded := magpieGateways(st)
		return loaded
	}, func(loaded bool) {
		if !loaded {
			return
		}
		var gateways []CustomEndpoint
		ui.Untrack(func() struct{} {
			gateways, _ = magpieGateways(st)
			return struct{}{}
		})
		st.mu.Lock()
		id := ""
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeMagpie {
			id = st.endpoints.editID
		}
		st.mu.Unlock()
		if id == "" {
			for _, gw := range gateways {
				if gw.Enabled {
					id = gw.ID
					break
				}
			}
		}
		if id == "" || !magpieOpenGatewayDraft(st, id) {
			return
		}
		if len(gateways) > 1 {
			curIDMemo := ui.NewMemo(func() string {
				st.domainSignal(settingsDomainProviders).Get()
				st.mu.Lock()
				defer st.mu.Unlock()
				return st.endpoints.editID
			})
			for _, gw := range gateways {
				gw := gw
				btn := ui.ButtonBase().Key("persona-gateway-" + gw.ID).Label(gw.Name).Disabled(func() bool { return gw.ID == curIDMemo.Get() })
				btn.OnClick(func() {
					st.mu.Lock()
					activeID := st.endpoints.editID
					current := customEndpointFormEndpoint(st)
					var original CustomEndpoint
					for _, ep := range st.endpoints.endpoints {
						if ep.ID == activeID {
							original = ep
							break
						}
					}
					dirty := current.PersonaWebURL != strings.TrimSpace(original.PersonaWebURL) || current.PersonasJSON != strings.TrimSpace(original.PersonasJSON) || current.PersonaRules != original.PersonaRules || st.endpoints.editWebKey != "" || current.Name != strings.TrimSpace(original.Name) || current.BaseURL != strings.TrimSpace(original.BaseURL) || current.Model != strings.TrimSpace(original.Model) || st.endpoints.editAPIKey != ""
					if !dirty {
						closeCustomEndpointForm(st)
						openCustomEndpointForm(st, &gw, endpointFormScopeMagpie)
					} else {
						st.endpoints.editErr = locale.T("setExtMagpieSaveOrCancelFirst")
					}
					st.mu.Unlock()
					st.publish(settingsDomainProviders)
				})
				btn.Children(func() { ui.Text(gw.Name) })
			}
		}
		renderMagpieFormSnapshot(st, id, "persona")
	})
}

func renderMagpieConnectForm(st *SettingsState) {
	if !magpieOpenGatewayDraft(st, "") {
		return
	}
	renderMagpieFormSnapshot(st, "", "connect")
}

func renderMagpieFormSnapshot(st *SettingsState, id, mode string) {
	st.bindUI(ui.Current())
	st.mu.Lock()
	e := st.endpoints
	quota := make(map[string]bool, len(e.editQuotaProviders))
	for k, v := range e.editQuotaProviders {
		quota[k] = v
	}
	list := append([]string(nil), e.quotaProviderList...)
	var result *CustomEndpointTestResult
	if e.testResult != nil {
		copy := *e.testResult
		result = &copy
	}
	busy := e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	st.mu.Unlock()
	renderMagpieGatewayForm(st, id, e.editAPIKey, e.editWebKey, e.editPersonaWebURL, e.editPersonasJSON,
		e.editHasWebKey, e.editHasAPIKey, e.personaTestBusy, e.personaTestShown, e.personaTestErr, e.personaTestResult,
		e.quotaProviderLoading, e.quotaProviderErr, list, quota, busy, e.testing, e.saving, e.editErr, e.testErr, result, mode)
}
