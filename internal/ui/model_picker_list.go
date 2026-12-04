package mcodeui

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// modelPickerSideFromTab 把分段 ID 换算成侧别；空串按主导侧处理（与默认分段一致）。
func modelPickerSideFromTab(tab string) ModelPickerSide {
	if tab == "bees" {
		return ModelPickerSideBees
	}
	return ModelPickerSideLead
}

// modelIndexByID 返回指定模型 ID 在目录中的下标；未找到返回 -1。
func modelIndexByID(models []ModelInfo, id string) int {
	for idx, m := range models {
		if m.ID == id {
			return idx
		}
	}
	return -1
}

// renderModelPickerListPage 渲染模型列表选择页：顶部返回按钮与搜索框，其下为单列分组可折叠模型列表。
func renderModelPickerListPage(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide) {
	scopeKey := p.ScopeKey
	// 分组保留当前会话正在使用的供应商，精选仅显示已启用供应商的模型。
	// 只影响展示，配置里的 ModelList 不做任何改动。
	disabledProviders := modelPickerDisabledProviders(p, p.Selection.Provider, p.Bees.Provider)
	providers := p.Providers
	if len(disabledProviders) > 0 {
		providers = filterProvidersByEnabled(providers, disabledProviders)
	}
	providers = filterModelPickerMagpie(providers, p.MagpieFilter)
	pinned := modelPickerPinnedEntries(p.Pins, filterProvidersByEnabled(providers, p.ProviderEnabled))
	// state 为 nil 时沿用包内按 key 复用的状态，避免搜索框绑定空指针。
	if state == nil {
		state = modelPickerStateFor(p.KeyPrefix + p.ScopeKey)
	}
	query := state.searchQuery
	// 正在为某个档位选模型：编辑状态记在面板状态里，选中模型后落到该档位而不是会话子代理模型。
	editingTier := ""
	if side == ModelPickerSideBees {
		editingTier = state.TierEditing
	}

	onBack := func() {
		state.setListOpen(scopeKey, side, false)
		// 返回后下次打开不残留旧查询与旧展开状态。
		state.searchQuery = ""
		state.openCard = ""
		state.openCardSet = false
		modelPickerInvalidate(p)
	}

	onPick := func(prov ProviderInfo, m ModelInfo) {
		// 偏好保存期间模型列表整体不可选，给出原因而不是静默忽略点击。
		if effortCardLockedReason(p, side) != "" {
			return
		}
		if side == ModelPickerSideBees && editingTier != "" {
			tierID := editingTier
			state.searchQuery = ""
			state.openCard = ""
			state.openCardSet = false
			if p.OnSetTierOverride != nil {
				p.OnSetTierOverride(tierID, &config.SwarmTierOverride{
					Provider: prov.ID,
					Model:    m.ID,
				})
			}
			state.TierEditing = ""
			modelPickerInvalidate(p)
			return
		}
		state.setListOpen(scopeKey, side, false)
		// 选中后清空查询与展开状态，下次打开列表不残留旧状态。
		state.searchQuery = ""
		state.openCard = ""
		state.openCardSet = false
		if p.OnPickModel != nil {
			p.OnPickModel(side, prov, m)
		}
		modelPickerInvalidate(p)
	}

	selection := p.Selection
	if side == ModelPickerSideBees {
		selection = p.Bees
	}
	// 正在为档位选模型：默认展开该档位当前模型所属 Agent，而不是会话正在用的 Agent。
	if side == ModelPickerSideBees && editingTier != "" {
		for _, tier := range p.Tiers {
			if tier.ID != editingTier {
				continue
			}
			if prov, mod, _, _ := effectiveTierModel(tier, p.PairTierOverrides, p.TierOverrides); prov != "" {
				selection.Provider = prov
				selection.Model = mod
			}
			break
		}
	}

	body := ui.Column().Key(p.KeyPrefix + "model-list-column").
		Style(ui.Style{MinWidth: s.Px(0), Width: s.Fill})
	body.Children(func() {
		// 搜索框固定在正文顶部：列表滚动时返回按钮与搜索框都不动。
		ui.Row().Key(p.KeyPrefix + "model-list-search-row").
			Style(ui.Style{Align: s.Center, Gap: Space2, Padding: s.Pad(

				Space2, Space3, Space1, Space1), Width: s.Fill}).
			Children(func() {
				if !p.ListOnly {
					renderModelPickerBackButton(p.KeyPrefix, onBack)
				}
				SearchField(TextFieldProps{Key: p.KeyPrefix + "model-list-search", Value: &state.searchQuery, Label: "model-list-search-input", Placeholder: locale.T("cmpSearchModelsPlaceholder"), FillWidth: true, AutoFocus: true, OnChange: func(string) { modelPickerInvalidate(p) }})
			})
		renderModelPickerListRegion(p, state, side, selection, query, providers, pinned, onPick)
	})
	modelPickerPageTransition(body, state, modelPickerPageDepth(p, state, side))
}

// renderModelPickerListRegion 渲染搜索框下方的列表：固定为按 Agent 折叠的分组列表，
// 搜索词非空时同一套卡片只显示命中的模型并强制展开。
func renderModelPickerListRegion(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide,
	selection ModelSelection, query string,
	providers []ProviderInfo, pinned []modelPickerPinnedEntry, onPick func(ProviderInfo, ModelInfo)) {
	c := ui.Current()
	var list ui.Element
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if isAppFlyoutServices(c.Services()) && p.NativeMenu == nil {
		list = ui.Column().Key(p.KeyPrefix + "model-list-rows")
	} else {
		list = ui.ScrollView().Key(p.KeyPrefix + "model-list-rows").Style(ui.Style{MaxHeight: 400}).ScrollbarInsets(s.Pad(4, 0, 4, 0))
	}
	list.MinWidth(0).FillWidth().Children(func() {
		// 搜索态复用同一套分组卡片：保留 Agent 标题行，只显示命中的模型。
		renderModelPickerGroupedList(p, state, side, selection, providers, pinned, query, onPick)
	})
}

const modelPickerPinnedCardID = "@pinned"

// modelPickerDefaultOpenAgent 返回列表页默认展开的 Agent ID：
// 当前选中的供应商在本次可渲染列表里且有模型时优先展开它，否则回退到第一个有模型的供应商。
func modelPickerDefaultOpenAgent(providers []ProviderInfo, current string) string {
	firstWithModels := ""
	for _, prov := range providers {
		if len(prov.Models) == 0 {
			continue
		}
		if firstWithModels == "" {
			firstWithModels = prov.ID
		}
		if current != "" && prov.ID == current {
			return prov.ID
		}
	}
	return firstWithModels
}

// modelPickerDefaultOpenCard 返回列表页默认展开的卡片 ID：
// 当前选中的模型在收藏里时默认展开收藏卡片，否则回退到默认展开的 Agent。
func modelPickerDefaultOpenCard(providers []ProviderInfo, pinned []modelPickerPinnedEntry, selection ModelSelection) string {
	for _, entry := range pinned {
		mIdx := modelIndexByID(entry.Provider.Models, entry.Model.ID)
		if selection.Provider == entry.Provider.ID && modelMatches(entry.Provider.Models, selection.Model, mIdx, entry.Model) {
			return modelPickerPinnedCardID
		}
	}
	return modelPickerDefaultOpenAgent(providers, selection.Provider)
}

// renderModelPickerListCard 渲染列表页的分组卡片容器，用于分隔收藏与各 Agent 分组。
func renderModelPickerListCard(key string, body func()) {
	ui.Column().Key(key).
		Style(ui.Style{Gap: Space0, Padding: s.Pad(
			Space1), Radius: RadiusLG, Background: modelPickerCardBg, Width: s.Fill}).
		Children(body)
}

// renderModelPickerCollapsibleCard 渲染列表页可折叠分组卡片：标题行固定在顶部，展开时渲染分隔线与带折叠动效的行体。
func renderModelPickerCollapsibleCard(keyPrefix, keySuffix, title string, open bool,
	icon, trailing, onToggle, body func()) {
	renderModelPickerListCard(keyPrefix+"-wrap"+keySuffix, func() {
		renderModelPickerAgentHeader(keyPrefix+keySuffix, icon, title, !open, trailing, onToggle)
		if !open {
			return
		}
		ui.Box().Key(keyPrefix + "-divider" + keySuffix).
			Style(ui.Style{Height: s.Px(Hairline), Margin: s.Pad(
				0, Space3), Background: modelPickerDivider, Width: s.Fill})
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		ui.Column().Key(keyPrefix + "-body" + keySuffix).
			Style(ui.Style{Gap: Space0, Width: s.Fill}).
			Transition(motionCollapse()).
			Children(body)
	})
}

// renderModelPickerGroupedList 渲染列表页纵向分组：非搜索态依次包含档位编辑提示、主导侧配对、
// 执行侧跟随主导、执行侧档位、收藏以及按 Agent 折叠的模型分组；搜索态复用同一套分组卡片，
// 只保留命中模型的 Agent 组（标题行照常显示，卡片强制展开），便于分辨模型属于哪个 Agent。
func renderModelPickerGroupedList(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide,
	selection ModelSelection, providers []ProviderInfo, pinned []modelPickerPinnedEntry,
	query string, onPick func(ProviderInfo, ModelInfo)) {
	searching := strings.TrimSpace(query) != ""
	ui.Column().Key(p.KeyPrefix + "model-list-items").
		Style(ui.Style{Gap: Space3, MinWidth: s.Px(
			0), Padding: s.Pad(

			0, 0, Space2, 0), Width: s.Fill}).
		Children(func() {
			if side == ModelPickerSideBees && state != nil && state.TierEditing != "" {
				renderTierEditingBanner(p, state)
			}
			if !searching {
				if side == ModelPickerSideLead {
					renderModelPickerPairsSection(p, state)
				}
				if p.Mode == ModelPickerSwarm && side == ModelPickerSideBees {
					renderModelPickerFollowLeadRow(p, state)
				}
				if side == ModelPickerSideBees && len(p.Tiers) > 0 {
					renderModelPickerTiersSection(p, state)
				}
			}

			openCard := ""
			if state != nil && state.openCardSet {
				openCard = state.openCard
			} else {
				openCard = modelPickerDefaultOpenCard(providers, pinned, selection)
			}
			toggleCard := func(cardID string, isOpen bool) {
				if state == nil {
					return
				}
				if isOpen {
					state.openCard = ""
				} else {
					state.openCard = cardID
				}
				state.openCardSet = true
				modelPickerInvalidate(p)
			}

			renderedAny := false
			// 搜索命中收藏里的模型时也保留收藏分组；只列命中的收藏行，并强制展开。
			pinnedShown := pinned
			if searching && len(pinned) > 0 {
				pinnedShown = make([]modelPickerPinnedEntry, 0, len(pinned))
				for _, entry := range pinned {
					if modelPickerQueryMatch(entry.Provider, entry.Model, query) {
						pinnedShown = append(pinnedShown, entry)
					}
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(pinnedShown) > 0 {
				renderedAny = true
				open := openCard == modelPickerPinnedCardID
				var onToggle func()
				if searching {
					open = true
				} else {
					onToggle = func() { toggleCard(modelPickerPinnedCardID, open) }
				}
				renderModelPickerCollapsibleCard(p.KeyPrefix+"pinned-group", "", locale.T("cmpModelPinnedGroup"), open,
					func() {
						ui.Icon(IconByName("star-filled")).
							Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: modelPickerTextSecondary})
					},
					nil,
					onToggle,
					func() {
						for _, entry := range pinnedShown {
							mIdx := modelIndexByID(entry.Provider.Models, entry.Model.ID)
							renderModelPickerListRow(p, modelRowOptions{
								KeyPrefix: "pinned-",
								Provider:  entry.Provider,
								Model:     entry.Model,
								IsChecked: selection.Provider == entry.Provider.ID && modelMatches(entry.Provider.Models, selection.Model, mIdx, entry.Model),
								IsLocked:  side == ModelPickerSideLead && p.HasMessages && entry.Provider.ID != selection.Provider,
								ShowGroup: true,
								// 收藏卡片跨 Agent，行内要标出模型归属。
								ShowGroupName: true,
								OnPick:        onPick,
							})
						}
					},
				)
			}

			currentAgent := selection.Provider
			lockAgents := side == ModelPickerSideLead && p.HasMessages
			for _, pv := range providers {
				prov := pv
				if lockAgents && prov.ID != currentAgent {
					continue
				}
				// 搜索态只保留命中模型的 Agent 组；标题行照常画出来，用来说明模型属于哪个 Agent。
				matches := make([]int, 0, len(prov.Models))
				for mIdx, m := range prov.Models {
					if !searching || modelPickerQueryMatch(prov, m, query) {
						matches = append(matches, mIdx)
					}
				}
				if len(prov.Models) == 0 && !searching {
					if prov.Available && prov.UnavailableReason != "" {
						renderModelPickerListCard(p.KeyPrefix+"agent-notice-card-"+prov.ID, func() {
							renderProviderCatalogNotice(p, "", prov)
						})
						renderedAny = true
					}
					continue
				}
				if len(matches) == 0 {
					continue
				}
				renderedAny = true
				open := openCard == prov.ID
				var onToggle func()
				if searching {
					// 搜索命中直接铺开，标题行不提供折叠，避免多一步点击。
					open = true
				} else {
					onToggle = func() { toggleCard(prov.ID, open) }
				}
				renderModelPickerCollapsibleCard(p.KeyPrefix+"agent-group", "-"+prov.ID, modelPickerAgentName(prov), open,
					func() { renderProviderIcon(prov.ID, IconSM) },
					func() { renderModelPickerQuotaPercent(p.QuotaUsed, prov.ID) },
					onToggle,
					func() {
						for _, mIdx := range matches {
							m := prov.Models[mIdx]
							renderModelPickerListRow(p, modelRowOptions{
								KeyPrefix: "model-",
								Provider:  prov,
								Model:     m,
								IsChecked: selection.Provider == prov.ID && modelMatches(prov.Models, selection.Model, mIdx, m),
								// 列表页的行也标出分组名（例如网关前缀），与收藏、搜索保持一致。
								ShowGroupName: true,
								OnPick:        onPick,
							})
						}
					},
				)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !renderedAny {
				emptyText := locale.T("cmpModelNoneAvailable")
				if searching {
					emptyText = locale.T("cmpModelNoneMatching")
				}
				ui.Text(emptyText).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: modelPickerTextSecondary, Padding: s.Pad(

						Space2, Space3)})
			}
		})
}

// modelPickerQuotaDisplay 根据已用百分比生成模型选择器中的配额展示文案、低余量标记与悬停提示。
func modelPickerQuotaDisplay(usedPercent float64) (text string, lowRemaining bool, tooltip string) {
	clamped := math.Max(0, math.Min(100, usedPercent))
	used := int(math.Round(clamped))
	remaining := 100 - used
	if remaining <= 15 {
		return locale.T("cmpModelQuotaLeftShort", "pct", remaining), true, locale.T("cmpModelQuotaLowTip", "used", used, "left", remaining)
	}
	return fmt.Sprintf("%d%%", used), false, locale.T("cmpModelQuotaTip", "used", used, "left", remaining)
}

// renderModelPickerQuotaPercent 渲染供应商配额已用百分比；未提供回调或无数据时不渲染。
func renderModelPickerQuotaPercent(quotaUsed func(string) (float64, bool), providerID string) {
	if quotaUsed == nil {
		return
	}
	usedPercent, ok := quotaUsed(providerID)
	if !ok {
		return
	}
	clamped := math.Max(0, math.Min(100, usedPercent))
	text, lowRemaining, tooltip := modelPickerQuotaDisplay(clamped)
	if lowRemaining {
		Badge("model-picker-quota-low-"+providerID, text, ToneDanger).
			Tooltip(tooltip).
			Style(ui.Style{NoShrink: true})
		return
	}
	ui.Text(text).
		Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: quotaPercentColor(clamped), MaxLines: 1, NoShrink: true}).Tooltip(tooltip)

}

// renderModelPickerAgentHeader 渲染列表页分组标题：可折叠时为可点击按钮（带悬停底与折叠箭头），不可折叠时为静态容器。
func renderModelPickerAgentHeader(key string, icon func(), title string, collapsed bool, trailing func(), onToggle func()) {
	renderContent := func() {
		ui.Box().Key(key + "-icon-slot").
			Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), Align: s.Center, Justify: s.Center, NoShrink: true}).
			Children(func() {
				if icon != nil {
					icon()
				}
			})
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(title).
			Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: modelPickerTextPrimary, MaxLines: 1, MinWidth: s.Px(

				0), Ellipsis: "…", Grow: 1}).Shrink(1)

		if trailing != nil {
			trailing()
		}
		if onToggle != nil {
			angle := float32(90)
			if collapsed {
				angle = 0
			}
			arrow := ui.Icon(IconChevronRight()).Key(key + "-arrow").
				Style(ui.Style{Width: 10, Height: 10, TextColor: modelPickerTextSecondary, NoShrink: true})
			if reduceMotion() {
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				arrow.Rotate(angle)
			} else {
				// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
				arrow.Rotate(arrow.AnimateTo(key+"-arrow", angle, ui.Animation{Duration: animateDuration(DurFast), Ease: ui.EaseOut}))
			}
		}
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if onToggle == nil {
		ui.Row().Key(key).
			Style(ui.Style{Height: s.Px(ControlMD), Padding: s.Pad(
				Space0, Space3), Radius: RadiusMD, Width: s.Fill, Align: s.Center, Gap: Space2}).
			Children(renderContent)
		return
	}

	label := locale.T("cmpCollapseGroup", "title", title)
	if collapsed {
		label = locale.T("cmpExpandGroup", "title", title)
	}
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(label).
		Style(ui.Style{Height: s.Px(ControlMD), Padding: s.Pad(
			Space0, Space3), Radius: RadiusMD, Width: s.Fill})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ColorHoverSubtleDark)
	} else {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(s.Transparent)
	}
	btn.OnClick(onToggle)
	btn.Children(func() {
		ui.Row().Key(key + "-content").
			Style(ui.Style{Align: s.Center, Gap: Space2, Width: s.Fill}).
			Children(renderContent)
	})
}

// renderModelPickerFollowLeadRow 渲染执行侧列表顶部的「跟随主导模型」行。
func renderModelPickerFollowLeadRow(p ModelPickerProps, state *ModelPickerState) {
	selected := modelPickerSideInfo(p, ModelPickerSideBees).FollowsLead
	disabled := p.Disabled || p.BeesDisabled
	tip := locale.T("cmpFollowLeadShort")
	if disabled {
		tip = modelSideDisabledReason(p.Disabled, p.BeesDisabled)
	}
	row := menuRow(menuRowProps{
		Key:         p.KeyPrefix + "follow-lead-row",
		Label:       locale.T("cmpFollowLeadShort"),
		Icon:        IconByName("merge"),
		Title:       locale.T("cmpFollowLeadShort"),
		Checked:     selected,
		Disabled:    disabled,
		Highlighted: !disabled && selected,
		OnClick: func() {
			state.setListOpen(p.ScopeKey, ModelPickerSideBees, false)
			state.searchQuery = ""
			state.openCard = ""
			state.openCardSet = false
			if p.OnFollowLead != nil {
				p.OnFollowLead()
			}
			modelPickerInvalidate(p)
		},
	}).Tooltip(tip)
	if disabled {
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		row.Opacity(0.45)
	}
}

// renderModelPickerPairsSection 渲染主导侧列表顶部的 Swarm 配对分组：
// 只有存在就绪配对模板时出现，选中项按当前两侧选择解析。
func renderModelPickerPairsSection(p ModelPickerProps, state *ModelPickerState) {
	if (p.Mode != ModelPickerSwarm && p.OnApplyPair == nil) || len(p.Pairs) == 0 {
		return
	}
	curPair, hasCurPair := SwarmPair{}, false
	if p.Mode != ModelPickerSwarm {
		curPair, hasCurPair = SwarmPair{ID: p.PairID}, p.PairID != ""
	} else if p.SwarmOn {
		curPair, hasCurPair = currentSwarmPairFor(p.Pairs, p.PairID, p.Selection.Provider, p.Selection.Model, p.Bees.Provider, p.Bees.Model)
	}
	renderProviderGroupHeader(p.KeyPrefix+"pair-group-header", locale.T("cmpModelPairsGroup"))
	for idx, pair := range p.Pairs {
		pair := pair
		if p.HasMessages && p.Selection.Provider != "" && pair.LeadProvider != "" && pair.LeadProvider != p.Selection.Provider {
			continue
		}
		selected := hasCurPair && curPair.ID == pair.ID
		onEnter := func() {
			// 应用配对后关闭整个弹层。
			state.Reset()
			clearModelCapsuleSnapshot(p.ScopeKey)
			if p.OnApplyPair != nil {
				p.OnApplyPair(pair)
			}
			modelPickerInvalidate(p)
		}
		renderModelListPairRow(p, fmt.Sprintf("%spair-row-%d", p.KeyPrefix, idx), pair, selected, onEnter)
	}
}

// renderModelPickerBackButton 渲染搜索框左侧的返回按钮：回到该侧的推理强度卡片。
func renderModelPickerBackButton(keyPrefix string, onBack func()) {
	btn := ui.ButtonBase().Key(keyPrefix + "model-list-back").
		Label(locale.T("cmpBack")).
		Tooltip(locale.T("cmpBack")).
		Style(ui.Style{Width: s.Px(ControlMD), Height: s.Px(ControlMD), Radius: RadiusSM, NoShrink: true, Align: s.Center, Justify: s.Center, Background: s.Transparent})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Background(ColorHoverDark)
	}
	btn.OnClick(onBack)
	btn.Children(func() {
		ui.Icon(iconChevronLeft).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: modelPickerTextSecondary})
	})
}

// modelPickerAgentName 返回 Agent 的显示名，供分组标题与 Tooltip 使用。
func modelPickerAgentName(prov ProviderInfo) string {
	if name := strings.TrimSpace(prov.Name); name != "" {
		return name
	}
	if name := providerDisplayName(prov.ID); name != "" {
		return name
	}
	return prov.ID
}

// modelPickerRowName 去掉列表行展示名末尾的「 (auto)」后缀；
// 若同供应商下已有其他模型的 Name 或 ID 等于去掉后的名字，则保留原名以免两行同名。
func modelPickerRowName(prov ProviderInfo, name string) string {
	trimmed := strings.TrimSpace(name)
	const suffix = " (auto)"
	if len(trimmed) <= len(suffix) || !strings.EqualFold(trimmed[len(trimmed)-len(suffix):], suffix) {
		return name
	}
	base := strings.TrimSpace(trimmed[:len(trimmed)-len(suffix)])
	if base == "" {
		return name
	}
	for _, m := range prov.Models {
		if m.Name == name || (m.Name == "" && m.ID == name) {
			continue
		}
		if m.Name == base || m.ID == base {
			return name
		}
	}
	return base
}

// modelPickerRowGroup 返回列表行要展示的分组名。
// 优先提取模型 ID 的有效上游前缀（跳过空段与网关路由段 auto/group）；
// 无有效前缀时仅在允许 Provider 回退（跨 Agent 收藏卡）时返回 prov.Name，为空时用 prov.ID。
func modelPickerRowGroup(prov ProviderInfo, modelItem ModelInfo, allowProviderFallback bool) string {
	id := strings.TrimSpace(modelItem.ID)
	if head, rest, ok := strings.Cut(id, "/"); ok && head != "" && rest != "" {
		if !strings.EqualFold(head, "auto") && !strings.EqualFold(head, "group") {
			return head
		}
	}
	if allowProviderFallback {
		if name := strings.TrimSpace(prov.Name); name != "" {
			return name
		}
		return strings.TrimSpace(prov.ID)
	}
	return ""
}

// modelPickerStripGroupPrefix 当展示名以 "<groupName>/" 开头且斜杠后非空时剥离重复前缀。
func modelPickerStripGroupPrefix(displayName, groupName string) string {
	if groupName != "" && strings.HasPrefix(displayName, groupName+"/") {
		if rest := displayName[len(groupName)+1:]; rest != "" {
			return rest
		}
	}
	return displayName
}

// renderModelPickerListRow 渲染模型列表页的一行：左侧图标槽（供应商图标或已收藏星标）、模型名与 5B 行内分组名，右侧按需展示当前选中或快速标记。
// 星标只反映模型是否在配置的精选列表里（见 ModelPickerProps.Pins），不可点击。
func renderModelPickerListRow(p ModelPickerProps, opt modelRowOptions) {
	prov := opt.Provider
	modelItem := opt.Model
	rowKey := p.KeyPrefix + opt.KeyPrefix + "model-opt-" + prov.ID + "-" + modelItem.ID

	name := modelItem.Name
	if name == "" {
		name = modelItem.ID
	}
	if name == "" {
		name = locale.T("cmpModelDefault")
	}
	if modelItem.IsDefault {
		name = defaultModelRowDisplayName(prov, modelItem)
	}
	groupName := ""
	if opt.ShowGroupName {
		groupName = modelPickerRowGroup(prov, modelItem, opt.ShowGroup)
	}
	displayName := modelPickerStripGroupPrefix(modelPickerRowName(prov, name), groupName)
	tip := name
	if groupName != "" && name != groupName && !strings.HasPrefix(name, groupName+"/") {
		tip = name + " · " + groupName
	}
	btn := ui.ButtonBase().Key(rowKey).
		Label(name).
		Tooltip(tip).
		Checked(opt.IsChecked).
		Style(ui.Style{Height: s.Px(modelPickerRowHeight), Padding: s.Pad(
			Space2, Space3), Radius: RadiusMD, Width: s.Fill})
	if opt.IsLocked {
		tip := opt.LockedReason
		if tip == "" {
			tip = locale.T("cmpModelSameAgentOnly")
		}
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn.Disabled(true).Opacity(0.45).Background(s.Transparent).Tooltip(tip)
	} else {
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		switch {
		case opt.IsChecked:
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ColorSelectedDark)
		case btn.Hovered():
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ColorHoverSubtleDark)
		default:
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(s.Transparent)
		}
		btn.OnClick(func() {
			if opt.OnPick != nil {
				opt.OnPick(prov, modelItem)
			}
		})
	}
	btn.Children(func() {
		ui.Row().Key(rowKey + "-content").
			Style(ui.Style{Align: s.Center, Gap: Space2, Width: s.Fill}).
			Children(func() {
				pinnedStar := !opt.ShowGroup && providerHasPinnedModel(prov.ID, modelItem.ID, p.Pins)
				iconSlot := ui.Box().Key(rowKey + "-icon-slot").
					Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), Align: s.Center, Justify: s.Center, NoShrink: true})
				if pinnedStar {
					iconSlot.Label(locale.T("cmpModelPinned")).Tooltip(locale.T("cmpModelPinned"))
				}
				iconSlot.Children(func() {
					// 收藏分组行已有供应商图标；普通分组内已收藏的模型在左侧图标槽显示星标。
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if opt.ShowGroup {
						renderProviderIcon(prov.ID, IconSM)
					} else if pinnedStar {
						ui.Icon(IconByName("star-filled")).
							Style(ui.Style{Width: 10, Height: 10, TextColor: modelPickerTextSecondary})
					}
				})
				ui.Row().Key(rowKey + "-label-wrap").
					Style(ui.Style{Align: s.Center, Gap: Space1, Grow: 1, MinWidth: s.Px(

						0)}).
					Children(func() {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Text(displayName).
							Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: modelPickerTextPrimary, MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

								0)}).Shrink(1)

						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if groupName != "" {
							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text("· " + groupName).
								Style(ui.Style{FontSize: uiFont(TypeMicro), TextColor: modelPickerTextSecondary, MaxLines: 1, Ellipsis: "…", MinWidth: s.Px(

									0)}).Shrink(10)

						}
					})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if opt.IsChecked {
					ui.Icon(IconCheck()).
						Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: modelPickerTextPrimary, NoShrink: true})
				} else if modelItem.SupportsFast {
					ui.Icon(IconByName("zap")).
						Style(ui.Style{Width: 12, Height: 12, TextColor: modelPickerTextSecondary, NoShrink: true})
				}
			})
	})
}

type modelRowOptions struct {
	KeyPrefix    string
	Provider     ProviderInfo
	Model        ModelInfo
	IsChecked    bool
	IsLocked     bool
	LockedReason string // 行被禁用时 Tooltip 显示的说明；为空时按锁定语义给默认文案
	// ShowGroup 控制左侧图标槽：true 时显示 Provider 图标（收藏卡跨 Agent 场景），false 时按需显示已收藏星标。
	ShowGroup bool
	// ShowGroupName 控制 5B 行内紧跟的 10px 分组名（"· <group>"）：
	// Agent 卡片内仅带上游前缀的模型展示；收藏卡片跨 Agent 时（ShowGroup=true）无前缀也回退显示 Provider ID。
	ShowGroupName bool
	OnPick        func(prov ProviderInfo, m ModelInfo)
}
