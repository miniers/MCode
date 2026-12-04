package mcodeui

var sheetMagpieGateway = settingsSheet{
	ID: "magpie-gateway", Title: "Magpie 网关", TitleKey: "setCoreSheetMagpieGateway",
	Body: func(st *SettingsState) {
		st.mu.Lock()
		id := st.magpieHub.sheetGatewayID
		st.mu.Unlock()
		renderMagpieGatewaySheetBody(st, id)
	},
	Footer: renderMagpieGatewaySheetFooter,
}

var sheetMagpiePersonas = settingsSheet{
	ID: "magpie-personas", Title: "人设", TitleKey: "setCoreSheetMagpiePersonas",
	Body:   renderMagpiePersonasSheetBody,
	Footer: renderMagpiePersonasSheetFooter,
}

func init() {
	settingsTreeSheetDefs = append(settingsTreeSheetDefs, sheetMagpieGateway, sheetMagpiePersonas)
}
