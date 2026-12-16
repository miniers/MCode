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
				// 只按目录版本与 Magpie 路由可用性重建整个面板；刷新中/结束这类瞬时状态
				// 由模型段自己订阅，重建整个面板会拆掉滚动区、把滚动位置拉回顶部。
				ui.DynamicOn(func() uint64 {
					st.domainSignal(settingsDomainProviders).Get()
					st.mu.Lock()
					v := st.modelCatalogVersion
					st.mu.Unlock()
					if kind == "cli" && providerSheetMagpieRouteAvailable(st, id) {
						return v*2 + 1
					}
					return v * 2
				}, func(uint64) { renderProviderSheetBody(st) })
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
