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
	st.invalidate()
	refreshCatalogAfterPiMagpieSave(st, client)
	st.refreshModels()
}

func magpieGateways(st *SettingsState) (gateways []CustomEndpoint, loaded bool) {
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
	endpoints, _, _, _, _ := magpieEndpointsFor(st, "pi")
	status := magpieGatewayStatusOf(gw, endpoints)
	pill := status
	if status.Kind == magpieGatewayStatusDanger {
		pill.Text = locale.T("setExtConnectFailed")
	}
	row := ui.ButtonBase().Key("row-magpie-gateway-" + gw.ID).Label(locale.T("setExtOpenItem", "name", gw.Name)).Style(ui.Style{Width: s.Fill, Padding: s.Pad(
		settingsRowPadY, settingsRowPadX), MinHeight: s.Px(
		settingsRowMinHeight)})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Background(ThemeHover())
	}
	if onOpen != nil {
		row.OnClick(onOpen)
	}
	row.Children(func() {
		ui.Column().Key("content-magpie-gateway-" + gw.ID).Style(ui.Style{Width: s.Fill, Gap: Space1}).Children(func() {
			ui.Row().Key("head-magpie-gateway-" + gw.ID).Style(ui.Style{Width: s.Fill, Align: s.Center, Gap: Space4}).Children(func() {
				ui.Column().Key("name-magpie-gateway-" + gw.ID).Style(ui.Style{Grow: 1}).Children(func() {
					ui.Text(gw.Name).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
				})
				ui.Row().Key("actions-magpie-gateway-" + gw.ID).Style(ui.Style{NoShrink: true, Align: s.Center, Gap: Space4}).Children(func() {
					renderMagpieHubStatusPill("pill-magpie-gateway-"+gw.ID, pill)
					ui.Icon(IconChevronRight()).Key("chevron-magpie-gateway-" + gw.ID).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeSecondaryText()})
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if status.Kind == magpieGatewayStatusDanger {
				ui.Text(status.Text).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			}
		})
	})
}

func renderMagpieGatewaySheetBody(st *SettingsState, gatewayID string) {
	st.mu.Lock()
	finished := st.magpieHub.sheetSaving && !st.endpoints.saving && !st.endpoints.editing
	if finished || (!st.endpoints.saving && st.endpoints.editErr != "") {
		st.magpieHub.sheetSaving = false
	}
	st.mu.Unlock()
	if finished {
		closeSettingsSheet(st)
		return
	}
	if !magpieOpenGatewayDraft(st, gatewayID) {
		return
	}
	st.mu.Lock()
	shouldLoad := gatewayID != "" && st.endpoints.quotaProviderLoadedFor != gatewayID
	st.mu.Unlock()
	if shouldLoad {
		loadMagpieQuotaProviders(st, gatewayID)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if gatewayID != "" {
		st.mu.Lock()
		var gateway CustomEndpoint
		for _, ep := range st.endpoints.endpoints {
			if ep.ID == gatewayID {
				gateway = ep
				break
			}
		}
		busy := st.endpoints.saving || st.endpoints.testing || st.endpoints.personaTestBusy || st.endpoints.toggling || st.endpoints.deletingID != ""
		confirm := st.endpoints.deleteConfirmID == gatewayID
		st.mu.Unlock()
		renderSettingsSection("sec-magpie-gateway-operations", "", func() {
			renderSettingRow("row-magpie-gateway-enabled", locale.T("setExtEnabled"), func() {
				// 开关的无障碍标签带上网关名，行内标题保持「启用」。
				enabledSetting := setting{ID: "row-magpie-gateway-enabled", Title: locale.T("setExtEnableItem", "name", gateway.Name)}
				toggleFunc(
					func(*SettingsState) (bool, bool) { return gateway.Enabled, busy },
					func(st *SettingsState, on bool) { toggleCustomEndpointEnabled(st, gateway, on) },
				).render(st, enabledSetting)
			})
			renderSettingsDivider("div-magpie-gateway-operations")
			renderSettingRow("row-magpie-gateway-operations", locale.T("setExtManage"), func() {
				ui.Row().Key("magpie-sheet-operations").Style(ui.Style{Gap: settingsCompactPadX}).Children(func() {
					refreshLabel := locale.T("setExtRefresh")
					refresh := ui.ButtonBase().Key("magpie-sheet-refresh").Label(refreshLabel).Disabled(busy)
					refresh.OnClick(func() {
						st.refreshPiMagpieEndpoints()
						st.invalidate()
					})
					refresh.Children(func() { ui.Text(refreshLabel) })
					label := locale.T("commonDelete")
					if confirm {
						label = locale.T("setExtConfirmDelete")
					}
					del := ui.ButtonBase().Key("magpie-sheet-delete").Label(label).Disabled(busy)
					// TODO(mygo 1.0): this handler changes st.endpoints.deleteConfirmID, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					del.OnClick(func() {
						if confirm {
							deleteCustomEndpoint(st, gatewayID)
							closeSettingsSheet(st)
						} else {
							st.mu.Lock()
							st.endpoints.deleteConfirmID = gatewayID
							st.mu.Unlock()
							st.invalidate()
						}
					})
					del.Children(func() { ui.Text(label) })
				})
			})
		})
	}
	renderMagpieFormSnapshot(st, gatewayID, "gateway")
}

func renderMagpiePersonasSheetBody(st *SettingsState) {
	gateways, loaded := magpieGateways(st)
	if !loaded {
		return
	}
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
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if len(gateways) > 1 {
		for _, gw := range gateways {
			gw := gw
			btn := ui.ButtonBase().Key("persona-gateway-" + gw.ID).Label(gw.Name).Disabled(gw.ID == id)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
			if btn.Clicked() {
				st.mu.Lock()
				current := customEndpointFormEndpoint(st)
				var original CustomEndpoint
				for _, ep := range st.endpoints.endpoints {
					if ep.ID == id {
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
				st.invalidate()
			}
			btn.Children(func() { ui.Text(gw.Name) })
		}
	}
	renderMagpieFormSnapshot(st, id, "persona")
}

func renderMagpieConnectForm(st *SettingsState) {
	if !magpieOpenGatewayDraft(st, "") {
		return
	}
	renderMagpieFormSnapshot(st, "", "connect")
}

func renderMagpieFormSnapshot(st *SettingsState, id, mode string) {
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
