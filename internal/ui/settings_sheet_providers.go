package mcodeui

import "github.com/egoist/mygo/ui"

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
			Body: func(st *SettingsState) {
				kind, id := currentProviderSheet(st)
				ui.DynamicOn(func() bool {
					return kind == "cli" && providerSheetMagpieRouteAvailable(st, id)
				}, func(bool) { renderProviderSheetBody(st) })
			},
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
				renderProviderAddSheetBody(st, func() []providerListEntry {
					return cliProviderListEntries(st, modelsPageLibrary(st))
				})
			},
			FooterVisible: func(st *SettingsState) bool {
				st.domainSignal(settingsDomainProviders).Get()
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
