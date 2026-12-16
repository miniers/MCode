package mcodeui

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// renderProviderSheetModelRows 画供应商面板的模型目录行。模型目录是异步探测来的，
// 变化只重建这一段，不重建整个面板，否则面板里的滚动位置会被拉回顶部。
// 目录在回调里现读：modelsPageLibrary 每次返回新指针，闭包捕获的是打开面板时的快照。
func renderProviderSheetModelRows(st *SettingsState, id string, routeAgent bool) {
	ui.DynamicOn(func() string {
		st.domainSignal(settingsDomainProviders).Get()
		return modelCatalogKey(st)
	}, func(_ string) {
		if routeAgent {
			renderProviderSheetMagpieRouteRow(st, id)
		}
		info, _ := providerModelsFor(modelsPageLibrary(st), id)
		renderProviderSheetModelList(st, info.Models)
	})
}

// renderProviderSheetMagpieRouteRow 画「Magpie 接入」行，右侧显示当前路由值。
func renderProviderSheetMagpieRouteRow(st *SettingsState, id string) {
	renderSettingRow("row-provider-magpie", locale.T("setExtMagpieIntegration"), func() {
		btn := ui.ButtonBase().Key("row-provider-magpie-open").
			Label(locale.T("setExtMagpieIntegration")).
			Style(
				style.Padding(Space1, Space2),
				style.Radius(RadiusSM),
				style.Background(style.Transparent),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			).
			OnClick(func() {
				st.selectSettingsPage("magpie")
			})
		btn.Children(func() {
			ui.Row().Key("row-provider-magpie-open-body").
				Style(style.Align(style.Center), style.Gap(Space1)).
				Children(func() {
					ui.Text(func() string {
						st.domainSignal(settingsDomainProviders).Get()
						v, known := magpieAgentRouteValue(st, id)
						if !known {
							return "…"
						}
						return v
					}).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
					ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
				})
		})
	})
}

// renderProviderSheetModelList 画模型目录本身，占位行、刷新中与列表都从这里出。
func renderProviderSheetModelList(st *SettingsState, models []ModelInfo) {
	if len(models) == 0 || providerSheetModelsPending(models) {
		// 没有静态目录的 CLI provider 先带一行占位（ID "default"）。探测还在跑时
		// 显示刷新中；探测结束仍只有占位行，才显示暂无模型。
		label := locale.T("setExtNoModels")
		if providerSheetModelsPending(models) {
			st.mu.Lock()
			refreshing := st.modelsRefreshing
			st.mu.Unlock()
			if refreshing {
				label = locale.T("setExtRefreshing")
			}
		}
		renderSettingRow("provider-models-empty", label, func() {})
		return
	}
	for i, model := range models {
		if i > 0 {
			renderSettingsDivider(fmt.Sprintf("div-provider-model-%d", i))
		}
		title := model.Name
		if strings.TrimSpace(title) == "" {
			title = model.ID
		}
		renderSettingRow("provider-model-"+model.ID, title, func() {
			if strings.TrimSpace(model.ID) != strings.TrimSpace(title) {
				ui.Text(model.ID).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true))
			}
		})
	}
}

// modelCatalogKey 把模型目录与刷新状态编成一个可比较的键，只有它变才重建目录。
func modelCatalogKey(st *SettingsState) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return fmt.Sprintf("%d|%t", st.modelCatalogVersion, st.modelsRefreshing)
}
