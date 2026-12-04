package mcodeui

func init() {
	settingsTreeSheetDefs = append(settingsTreeSheetDefs,
		settingsSheet{
			ID:             "provider",
			Width:          720,
			MinWidth:       settingsProviderSheetMinWidth,
			Title:          "供应商",
			TitleKey:       "setCoreSheetProvider",
			BodyOwnsScroll: true,
			FitContent:     true,
			FooterVisible: func(st *SettingsState) bool {
				kind, id := currentProviderSheet(st)
				return id != "" && (kind == "preset" || kind == "custom")
			},
			Header: renderProviderSheetHero,
			Body:   renderProviderSheetBody,
			Footer: func(st *SettingsState) {
				kind, id := currentProviderSheet(st)
				if id == "" || (kind != "preset" && kind != "custom") {
					return
				}
				renderAPIProviderSheetFooter(st, kind, id)
			},
		},
		settingsSheet{
			ID:       "provider-add",
			Width:    720,
			Title:    "添加供应商",
			TitleKey: "setCoreSheetProviderAdd",
			Body: func(st *SettingsState) {
				renderProviderAddSheetBody(st, cliProviderListEntries(st, modelsPageLibrary(st)))
			},
			FooterVisible: func(st *SettingsState) bool {
				st.mu.Lock()
				kind := st.presets.addType
				st.mu.Unlock()
				return kind == 1 || kind == 2
			},
			Footer: renderProviderAddSheetFooter,
		},
	)
	// 供应商面板用 Body 分发内容，Sections 只为搜索与跳转登记 agy 那几行的 ID。
	registerAgyProviderSheetSections()
}
