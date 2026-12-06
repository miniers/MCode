package mcodeui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	modelPickerListMaxHeight         = 400
	modelPickerMiniIconSize  float32 = 10
	modelPickerFastIconSize  float32 = 12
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
	renderModelPickerListPageWithProps(p, state, side, nil)
}

func modelPickerListPageData(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide) (ModelSelection, []ProviderInfo, []modelPickerPinnedEntry, func(ProviderInfo, ModelInfo)) {
	scopeKey := p.ScopeKey
	disabledProviders := modelPickerDisabledProviders(p, p.Selection.Provider, p.Bees.Provider)
	providers := p.Providers
	if len(disabledProviders) > 0 {
		providers = filterProvidersByEnabled(providers, disabledProviders)
	}
	providers = filterModelPickerMagpie(providers, p.MagpieFilter)
	pinned := modelPickerPinnedEntries(p.Pins, filterProvidersByEnabled(providers, p.ProviderEnabled))
	editingTier := ""
	if side == ModelPickerSideBees && state != nil {
		editingTier = state.TierEditing
	}
	onPick := func(prov ProviderInfo, m ModelInfo) {
		// 偏好保存期间模型列表整体不可选，给出原因而不是静默忽略点击。
		if effortCardLockedReason(p, side) != "" {
			return
		}
		if side == ModelPickerSideBees && editingTier != "" {
			tierID := editingTier
			state.setSearchQuery("")
			state.openCard = ""
			state.openCardSet = false
			if p.OnSetTierOverride != nil {
				p.OnSetTierOverride(tierID, &config.SwarmTierOverride{
					Provider: prov.ID,
					Model:    m.ID,
				})
			}
			state.TierEditing = ""
			state.bump()
			modelPickerInvalidate(p)
			return
		}
		state.setListOpen(scopeKey, side, false)
		// 选中后清空查询与展开状态，下次打开列表不残留旧状态。
		state.setSearchQuery("")
		state.openCard = ""
		state.openCardSet = false
		if p.OnPickModel != nil {
			p.OnPickModel(side, prov, m)
		}
		state.bump()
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
	return selection, providers, pinned, onPick
}

func renderModelPickerListPageWithProps(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide, propsMemo *ui.Memo[ModelPickerProps]) {
	scopeKey := p.ScopeKey
	// state 为 nil 时沿用包内按 key 复用的状态，避免搜索框绑定空指针。
	if state == nil {
		state = modelPickerStateFor(p.KeyPrefix + p.ScopeKey)
	}
	querySig := state.searchQuerySignal()
	state.setSearchQuery(state.searchQuery)
	onBack := func() {
		curP := p
		if propsMemo != nil {
			curP = propsMemo.Peek()
		}
		state.setListOpen(scopeKey, side, false)
		// 返回后下次打开不残留旧查询与旧展开状态。
		state.setSearchQuery("")
		state.openCard = ""
		state.openCardSet = false
		state.bump()
		modelPickerInvalidate(curP)
	}

	body := ui.Column().Key(p.KeyPrefix+"model-list-column").
		Style(s.MinWidth(0), s.MinHeight(0), s.Width(s.Fill), modelPickerPageTransitionStyle(state, modelPickerPageDepth(p, state, side)))
	body.Children(func() {
		// 搜索框固定在正文顶部：列表滚动时返回按钮与搜索框都不动。
		ui.Row().Key(p.KeyPrefix+"model-list-search-row").
			Style(s.Align(s.Center), s.Gap(Space2), s.Padding(Space2, Space3, Space1, Space1), s.Width(s.Fill), s.NoShrink(true)).
			Children(func() {
				if !p.ListOnly {
					renderModelPickerBackButton(p.KeyPrefix, onBack)
				}
				SearchField(TextFieldProps{
					Key:         p.KeyPrefix + "model-list-search",
					Value:       querySig,
					Label:       "model-list-search-input",
					Placeholder: locale.T("cmpSearchModelsPlaceholder"),
					FillWidth:   true,
					AutoFocus:   true,
					OnChange: func(v string) {
						curP := p
						if propsMemo != nil {
							curP = propsMemo.Peek()
						}
						state.searchQuery = v
						state.bump()
						modelPickerInvalidate(curP)
					},
				})
			})
		renderModelPickerListRegionWithProps(p, state, side, querySig, propsMemo)
	})
}

// renderModelPickerListRegion 渲染搜索框下方的列表：固定为按 Agent 折叠的分组列表，
// 搜索词非空时同一套卡片只显示命中的模型并强制展开。
func renderModelPickerListRegion(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide,
	selection ModelSelection, querySig *ui.Signal[string],
	providers []ProviderInfo, pinned []modelPickerPinnedEntry, onPick func(ProviderInfo, ModelInfo)) {
	renderModelPickerListRegionWithProps(p, state, side, querySig, nil)
}

type modelPickerListSnapshot struct {
	props     ModelPickerProps
	selection ModelSelection
	providers []ProviderInfo
	pinned    []modelPickerPinnedEntry
	onPick    func(ProviderInfo, ModelInfo)
}

func renderModelPickerListRegionWithProps(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide,
	querySig *ui.Signal[string], propsMemo *ui.Memo[ModelPickerProps]) {
	liveProps := ui.NewMemoFunc(func() ModelPickerProps {
		if state != nil {
			state.bodySignal().Get()
		}
		if propsMemo != nil {
			return propsMemo.Get()
		}
		if state != nil && state.hasLatestProps {
			return state.latestProps
		}
		return p
	}, nil)
	list := ui.ScrollView().Key(p.KeyPrefix+"model-list-rows").
		Style(s.MinWidth(0), s.MinHeight(0), s.Width(s.Fill), s.MaxHeight(modelPickerListMaxHeight)).
		ScrollbarInsets(s.Pad(4, 0, 4, 0))
	list.Children(func() {
		ui.Column().Style(s.MinWidth(0), s.Width(s.Fill)).Children(func() {
			renderModelPickerGroupedListReactive(p.KeyPrefix, state, side, func() modelPickerListSnapshot {
				curP := liveProps.Get()
				selection, providers, pinned, onPick := modelPickerListPageData(curP, state, side)
				return modelPickerListSnapshot{
					props:     curP,
					selection: selection,
					providers: providers,
					pinned:    pinned,
					onPick:    onPick,
				}
			}, querySig.Get)
		})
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
		Style(s.Gap(Space0), s.Padding(Space1), s.Radius(RadiusLG), s.Background(modelPickerCardBg()), s.Width(s.Fill)).
		Children(body)
}

// renderModelPickerCollapsibleCard 渲染列表页可折叠分组卡片：标题行固定在顶部，展开时渲染分隔线与带折叠动效的行体。
func renderModelPickerCollapsibleCard(keyPrefix, keySuffix, title string, open func() bool,
	icon, trailing, onToggle, body func()) {
	renderModelPickerListCard(keyPrefix+"-wrap"+keySuffix, func() {
		renderModelPickerAgentHeader(keyPrefix+keySuffix, icon, title, open, trailing, onToggle)
		ui.Show(open, func() {
			ui.Box().Key(keyPrefix+"-divider"+keySuffix).
				Style(s.Height(Hairline), s.Margin(0, Space3), s.Background(modelPickerDivider()), s.Width(s.Fill))
			ui.Column().Key(keyPrefix+"-body"+keySuffix).
				Style(s.Gap(Space0), s.Width(s.Fill), motionCollapse()).
				Children(body)
		})
	})
}

type modelPickerGroupSpec struct {
	Key          string
	IsNotice     bool
	ProviderID   string
	Title        string
	Searching    bool
	NoticeReason string
}

type modelPickerRowSpec struct {
	RowKey       string
	SelKey       string
	KeyPrefix    string
	ProviderID   string
	ModelID      string
	Name         string
	DisplayName  string
	GroupName    string
	Tip          string
	SupportsFast bool
	IsLocked     bool
	LockedReason string
	ShowGroup    bool
	PinnedStar   bool
}

func modelPickerSelectedKey(providers []ProviderInfo, sel ModelSelection) string {
	for _, prov := range providers {
		if prov.ID != sel.Provider {
			continue
		}
		for mIdx, m := range prov.Models {
			if modelMatches(prov.Models, sel.Model, mIdx, m) {
				return prov.ID + "\x00" + m.ID
			}
		}
	}
	return ""
}

func makeModelPickerRowSpec(p ModelPickerProps, rowPrefix string, prov ProviderInfo, m ModelInfo, dupOrd int, isLocked, showGroup, showGroupName bool) modelPickerRowSpec {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	if name == "" {
		name = locale.T("cmpModelDefault")
	}
	if m.IsDefault {
		name = defaultModelRowDisplayName(prov, m)
	}
	groupName := ""
	if showGroupName {
		groupName = modelPickerRowGroup(prov, m, showGroup)
	}
	displayName := modelPickerStripGroupPrefix(modelPickerRowName(prov, name), groupName)
	tip := name
	if groupName != "" && name != groupName && !strings.HasPrefix(name, groupName+"/") {
		tip = name + " · " + groupName
	}
	return modelPickerRowSpec{
		RowKey:       fmt.Sprintf("%s%s%s\x00%s\x00%d", p.KeyPrefix, rowPrefix, prov.ID, m.ID, dupOrd),
		SelKey:       prov.ID + "\x00" + m.ID,
		KeyPrefix:    rowPrefix,
		ProviderID:   prov.ID,
		ModelID:      m.ID,
		Name:         name,
		DisplayName:  displayName,
		GroupName:    groupName,
		Tip:          tip,
		SupportsFast: m.SupportsFast,
		IsLocked:     isLocked,
		ShowGroup:    showGroup,
		PinnedStar:   !showGroup && providerHasPinnedModel(prov.ID, m.ID, p.Pins),
	}
}

// renderModelPickerGroupedList 渲染列表页纵向分组：非搜索态依次包含档位编辑提示、主导侧配对、
// 执行侧跟随主导、执行侧档位、收藏以及按 Agent 折叠的模型分组；搜索态复用同一套分组卡片，
// 只保留命中模型的 Agent 组（标题行照常显示，卡片强制展开），便于分辨模型属于哪个 Agent。
func renderModelPickerGroupedList(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide,
	selection ModelSelection, providers []ProviderInfo, pinned []modelPickerPinnedEntry,
	query string, onPick func(ProviderInfo, ModelInfo)) {
	renderModelPickerGroupedListReactive(p.KeyPrefix, state, side, func() modelPickerListSnapshot {
		return modelPickerListSnapshot{
			props:     p,
			selection: selection,
			providers: providers,
			pinned:    pinned,
			onPick:    onPick,
		}
	}, func() string { return query })
}

func renderModelPickerGroupedListReactive(
	keyPrefix string,
	state *ModelPickerState,
	side ModelPickerSide,
	dataFn func() modelPickerListSnapshot,
	queryFn func() string,
) {
	searchingMemo := ui.NewMemo(func() bool { return strings.TrimSpace(queryFn()) != "" })

	initSnap := ui.Untrack(dataFn)
	initialOpen := ""
	if state != nil && state.openCardSet {
		initialOpen = state.openCard
	} else {
		initialOpen = modelPickerDefaultOpenCard(initSnap.providers, initSnap.pinned, initSnap.selection)
	}
	// 切换卡片只更新行体和箭头，保留卡片父节点以播放 Exit。
	openCard := ui.NewSignal(initialOpen)
	ui.Watch(func() string {
		snap := dataFn()
		if state != nil && state.openCardSet {
			return state.openCard
		}
		return modelPickerDefaultOpenCard(snap.providers, snap.pinned, snap.selection)
	}, func(target, _ string) {
		if openCard.Peek() != target {
			openCard.Set(target)
		}
	})
	toggleCard := func(cardID string) {
		if state == nil {
			return
		}
		if openCard.Peek() == cardID {
			cardID = ""
		}
		state.openCard = cardID
		state.openCardSet = true
		openCard.Set(cardID)
	}

	selectedKeyMemo := ui.NewMemo(func() string {
		snap := dataFn()
		return modelPickerSelectedKey(snap.providers, snap.selection)
	})
	isSelected := ui.NewSelector(selectedKeyMemo)

	pinnedRowsMemo := ui.NewMemoFunc(func() []modelPickerRowSpec {
		snap := dataFn()
		q := queryFn()
		searching := strings.TrimSpace(q) != ""
		shown := snap.pinned
		if searching && len(snap.pinned) > 0 {
			shown = make([]modelPickerPinnedEntry, 0, len(snap.pinned))
			for _, entry := range snap.pinned {
				if modelPickerQueryMatch(entry.Provider, entry.Model, q) {
					shown = append(shown, entry)
				}
			}
		}
		specs := make([]modelPickerRowSpec, 0, len(shown))
		dupCount := make(map[string]int, len(shown))
		for _, entry := range shown {
			baseKey := entry.Provider.ID + "\x00" + entry.Model.ID
			ord := dupCount[baseKey]
			dupCount[baseKey] = ord + 1
			isLocked := side == ModelPickerSideLead && snap.props.HasMessages && entry.Provider.ID != snap.selection.Provider
			specs = append(specs, makeModelPickerRowSpec(snap.props, "pinned-", entry.Provider, entry.Model, ord, isLocked, true, true))
		}
		return specs
	}, slices.Equal)

	groupsMemo := ui.NewMemoFunc(func() []modelPickerGroupSpec {
		snap := dataFn()
		q := queryFn()
		searching := strings.TrimSpace(q) != ""
		currentAgent := snap.selection.Provider
		lockAgents := side == ModelPickerSideLead && snap.props.HasMessages
		groups := make([]modelPickerGroupSpec, 0, len(snap.providers))
		for _, prov := range snap.providers {
			if lockAgents && prov.ID != currentAgent {
				continue
			}
			if len(prov.Models) == 0 && !searching {
				if prov.Available && prov.UnavailableReason != "" {
					groups = append(groups, modelPickerGroupSpec{
						Key:          "notice:" + prov.ID,
						IsNotice:     true,
						ProviderID:   prov.ID,
						NoticeReason: prov.UnavailableReason,
					})
				}
				continue
			}
			hasMatch := false
			for _, m := range prov.Models {
				if !searching || modelPickerQueryMatch(prov, m, q) {
					hasMatch = true
					break
				}
			}
			if !hasMatch {
				continue
			}
			groups = append(groups, modelPickerGroupSpec{
				Key:        "group:" + prov.ID,
				ProviderID: prov.ID,
				Title:      modelPickerAgentName(prov),
				Searching:  searching,
			})
		}
		return groups
	}, slices.Equal)

	pickRow := func(r modelPickerRowSpec) {
		snap := dataFn()
		if snap.onPick == nil {
			return
		}
		for _, prov := range snap.providers {
			if prov.ID != r.ProviderID {
				continue
			}
			for _, m := range prov.Models {
				if m.ID == r.ModelID {
					snap.onPick(prov, m)
					return
				}
			}
			snap.onPick(prov, ModelInfo{ID: r.ModelID, Name: r.Name})
			return
		}
	}

	tierEditingKey := ui.NewMemo(func() string {
		if side != ModelPickerSideBees || state == nil {
			return ""
		}
		snap := dataFn()
		if state.TierEditing == "" {
			return ""
		}
		tierName := state.TierEditing
		for _, t := range snap.props.Tiers {
			if t.ID == state.TierEditing && t.Name != "" {
				tierName = t.Name
				break
			}
		}
		return state.TierEditing + "\x00" + tierName
	})

	ui.Column().Key(keyPrefix+"model-list-items").
		Style(s.Gap(Space3), s.MinWidth(0), s.Padding(0, 0, Space2, 0), s.Width(s.Fill)).
		Children(func() {
			ui.DynamicOn(tierEditingKey.Get, func(key string) {
				if key == "" {
					return
				}
				snap := ui.Untrack(dataFn)
				renderTierEditingBanner(snap.props, state)
			})
			ui.Show(func() bool { return !searchingMemo.Get() }, func() {
				ui.Dynamic(func() {
					curP := dataFn().props
					ui.Untrack(func() struct{} {
						if side == ModelPickerSideLead {
							renderModelPickerPairsSection(curP, state)
						}
						if curP.Mode == ModelPickerSwarm && side == ModelPickerSideBees {
							renderModelPickerFollowLeadRow(curP, state)
						}
						if side == ModelPickerSideBees && len(curP.Tiers) > 0 {
							renderModelPickerTiersSection(curP, state)
						}
						return struct{}{}
					})
				})
			})

			// 搜索命中收藏里的模型时也保留收藏分组；只列命中的收藏行，并强制展开。
			ui.Show(func() bool { return len(pinnedRowsMemo.Get()) > 0 }, func() {
				open := func() bool { return searchingMemo.Get() || openCard.Get() == modelPickerPinnedCardID }
				var onToggle func()
				// 非搜索态可折叠；搜索态强制展开。
				ui.DynamicOn(searchingMemo.Get, func(searching bool) {
					if searching {
						onToggle = nil
					} else {
						onToggle = func() { toggleCard(modelPickerPinnedCardID) }
					}
					renderModelPickerCollapsibleCard(keyPrefix+"pinned-group", "", locale.T("cmpModelPinnedGroup"), open,
						func() {
							ui.Icon(IconByName("star-filled")).
								Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(modelPickerTextSecondary()))
						},
						nil,
						onToggle,
						func() {
							ui.For(pinnedRowsMemo, func(r modelPickerRowSpec) string { return r.RowKey }, func(r modelPickerRowSpec) {
								curP := ui.Untrack(dataFn).props
								renderModelPickerListRowFromSpec(curP, r, func() bool { return isSelected.Is(r.SelKey) }, func(ProviderInfo, ModelInfo) {
									pickRow(r)
								})
							})
						},
					)
				})
			})

			ui.For(groupsMemo, func(g modelPickerGroupSpec) string { return g.Key }, func(grp modelPickerGroupSpec) {
				if grp.IsNotice {
					renderModelPickerListCard(keyPrefix+"agent-notice-card-"+grp.ProviderID, func() {
						snap := ui.Untrack(dataFn)
						for _, prov := range snap.providers {
							if prov.ID == grp.ProviderID {
								renderProviderCatalogNotice(snap.props, "", prov)
								break
							}
						}
					})
					return
				}

				open := func() bool { return grp.Searching || openCard.Get() == grp.ProviderID }
				var onToggle func()
				if !grp.Searching {
					onToggle = func() { toggleCard(grp.ProviderID) }
				}
				groupRowsMemo := ui.NewMemoFunc(func() []modelPickerRowSpec {
					snap := dataFn()
					q := queryFn()
					searching := strings.TrimSpace(q) != ""
					for _, prov := range snap.providers {
						if prov.ID != grp.ProviderID {
							continue
						}
						specs := make([]modelPickerRowSpec, 0, len(prov.Models))
						dupCount := make(map[string]int, len(prov.Models))
						for _, m := range prov.Models {
							ord := dupCount[m.ID]
							dupCount[m.ID] = ord + 1
							if searching && !modelPickerQueryMatch(prov, m, q) {
								continue
							}
							specs = append(specs, makeModelPickerRowSpec(snap.props, "model-", prov, m, ord, false, false, true))
						}
						return specs
					}
					return nil
				}, slices.Equal)

				quotaKey := ui.NewMemo(func() string {
					curP := dataFn().props
					if curP.QuotaUsed == nil {
						return ""
					}
					usedPercent, ok := curP.QuotaUsed(grp.ProviderID)
					if !ok {
						return ""
					}
					clamped := math.Max(0, math.Min(100, usedPercent))
					text, lowRemaining, tooltip := modelPickerQuotaDisplay(clamped)
					return fmt.Sprintf("%t\x00%s\x00%s", lowRemaining, text, tooltip)
				})
				renderModelPickerCollapsibleCard(keyPrefix+"agent-group", "-"+grp.ProviderID, grp.Title, open,
					func() { renderProviderIcon(grp.ProviderID, IconSM) },
					func() {
						ui.DynamicOn(quotaKey.Get, func(key string) {
							if key == "" {
								return
							}
							curP := ui.Untrack(dataFn).props
							renderModelPickerQuotaPercent(curP.QuotaUsed, grp.ProviderID)
						})
					},
					onToggle,
					func() {
						ui.For(groupRowsMemo, func(r modelPickerRowSpec) string { return r.RowKey }, func(r modelPickerRowSpec) {
							curP := ui.Untrack(dataFn).props
							renderModelPickerListRowFromSpec(curP, r, func() bool { return isSelected.Is(r.SelKey) }, func(ProviderInfo, ModelInfo) {
								pickRow(r)
							})
						})
					},
				)
			})

			ui.Show(func() bool {
				return len(pinnedRowsMemo.Get()) == 0 && len(groupsMemo.Get()) == 0
			}, func() {
				ui.Text(func() string {
					if searchingMemo.Get() {
						return locale.T("cmpModelNoneMatching")
					}
					return locale.T("cmpModelNoneAvailable")
				}).Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(modelPickerTextSecondary()), s.Padding(Space2, Space3))
			})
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
			Style(s.NoShrink(true))
		return
	}
	ui.Text(text).
		Style(s.FontSize(uiFont(TypeCaption)), s.TextColor(quotaPercentColor(clamped)), s.SingleLine(true), s.NoShrink(true)).Tooltip(tooltip)

}

// renderModelPickerAgentHeader 渲染列表页分组标题：可折叠时为可点击按钮（带悬停底与折叠箭头），不可折叠时为静态容器。
func renderModelPickerAgentHeader(key string, icon func(), title string, open func() bool, trailing func(), onToggle func()) {
	renderContent := func() {
		ui.Box().Key(key+"-icon-slot").
			Style(s.Width(IconSM), s.Height(IconSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
			Children(func() {
				if icon != nil {
					icon()
				}
			})
		ui.Text(title).
			Style(s.FontSize(uiFont(TypeBody)), s.FontWeight(600), s.TextColor(modelPickerTextPrimary()), s.SingleLine(true), s.MinWidth(0), s.Ellipsis("…"), s.Grow(1))

		if trailing != nil {
			trailing()
		}
		if onToggle != nil {
			arrowStyle := s.Of(
				s.Width(modelPickerMiniIconSize), s.Height(modelPickerMiniIconSize), s.TextColor(modelPickerTextSecondary()), s.NoShrink(true),
				motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurFast, Ease: EaseOut}, Pose: true}, s.Attr{}, s.Attr{}),
			)
			ui.Icon(IconChevronRight()).Key(key+"-arrow").Style(arrowStyle, s.Dynamic(func() s.Attr {
				if open() {
					return s.Rotate(90)
				}
				return s.Rotate(0)
			}))
		}
	}

	if onToggle == nil {
		ui.Row().Key(key).
			Style(s.Height(ControlMD), s.Padding(Space0, Space3), s.Radius(RadiusMD), s.Width(s.Fill), s.Align(s.Center), s.Gap(Space2)).
			Children(renderContent)
		return
	}

	label := func() string {
		if open() {
			return locale.T("cmpCollapseGroup", "title", title)
		}
		return locale.T("cmpExpandGroup", "title", title)
	}
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(label).
		Style(
			s.Height(ControlMD), s.Padding(Space0, Space3), s.Radius(RadiusMD), s.Width(s.Fill),
			s.Background(s.Transparent), s.Hover(s.Background(ThemeOverlay(0.04))),
		)
	btn.OnClick(onToggle)
	btn.Children(func() {
		ui.Row().Key(key+"-content").
			Style(s.Align(s.Center), s.Gap(Space2), s.Width(s.Fill)).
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
		Highlighted: func() bool { return !disabled && selected },
		OnClick: func() {
			state.setListOpen(p.ScopeKey, ModelPickerSideBees, false)
			state.setSearchQuery("")
			state.openCard = ""
			state.openCardSet = false
			if p.OnFollowLead != nil {
				p.OnFollowLead()
			}
			state.bump()
			modelPickerInvalidate(p)
		},
	}).Tooltip(tip)
	if disabled {
		row.Style(s.Opacity(0.45))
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
	btn := ui.ButtonBase().Key(keyPrefix+"model-list-back").
		Label(locale.T("cmpBack")).
		Tooltip(locale.T("cmpBack")).
		Style(
			s.Width(ControlMD), s.Height(ControlMD), s.Radius(RadiusSM), s.NoShrink(true),
			s.Align(s.Center), s.Justify(s.Center), s.Background(s.Transparent),
			s.Hover(s.Background(ThemeHover())),
		)
	btn.OnClick(onBack)
	btn.Children(func() {
		ui.Icon(iconChevronLeft).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(modelPickerTextSecondary()))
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
	checked := opt.IsChecked
	renderModelPickerListRowWithCheck(p, opt, func() bool { return checked })
}

func renderModelPickerListRowFromSpec(p ModelPickerProps, r modelPickerRowSpec, isChecked func() bool, onPick func(ProviderInfo, ModelInfo)) {
	rowKey := p.KeyPrefix + r.KeyPrefix + "model-opt-" + r.ProviderID + "-" + r.ModelID
	renderModelPickerListRowStyled(rowKey, r.ProviderID, r.Name, r.DisplayName, r.GroupName, r.Tip,
		r.SupportsFast, r.IsLocked, r.LockedReason, r.ShowGroup, r.PinnedStar, isChecked, func() {
			if onPick != nil {
				onPick(ProviderInfo{ID: r.ProviderID}, ModelInfo{ID: r.ModelID, Name: r.Name})
			}
		})
}

func renderModelPickerListRowWithCheck(p ModelPickerProps, opt modelRowOptions, isChecked func() bool) {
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
	pinnedStar := !opt.ShowGroup && providerHasPinnedModel(prov.ID, modelItem.ID, p.Pins)
	renderModelPickerListRowStyled(rowKey, prov.ID, name, displayName, groupName, tip,
		modelItem.SupportsFast, opt.IsLocked, opt.LockedReason, opt.ShowGroup, pinnedStar, isChecked, func() {
			if opt.OnPick != nil {
				opt.OnPick(prov, modelItem)
			}
		})
}

func renderModelPickerListRowStyled(rowKey, providerID, name, displayName, groupName, tip string,
	supportsFast, isLocked bool, lockedReason string, showGroup, pinnedStar bool,
	isChecked func() bool, onClick func()) {
	baseStyle := s.Of(s.Height(modelPickerRowHeight), s.Padding(Space2, Space3), s.Radius(RadiusMD), s.Width(s.Fill))
	btn := ui.ButtonBase().Key(rowKey).
		Label(name).
		Tooltip(tip).
		Checked(isChecked)
	if isLocked {
		tip := lockedReason
		if tip == "" {
			tip = locale.T("cmpModelSameAgentOnly")
		}
		btn.Disabled(true).
			Style(baseStyle, s.Opacity(0.45), s.Background(s.Transparent)).
			Tooltip(tip)
	} else {
		btn.Style(s.Dynamic(func() s.Attr {
			bg := s.Transparent
			checked := isChecked()
			if checked {
				bg = ThemeSelected()
			}
			st := s.Of(baseStyle, s.Background(bg))
			if !checked {
				st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.04))))
			}
			return st
		})).OnClick(onClick)
	}
	btn.Children(func() {
		ui.Row().Key(rowKey+"-content").
			Style(s.Align(s.Center), s.Gap(Space2), s.Width(s.Fill)).
			Children(func() {
				iconSlot := ui.Box().Key(rowKey+"-icon-slot").
					Style(s.Width(IconSM), s.Height(IconSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))
				if pinnedStar {
					iconSlot.Label(locale.T("cmpModelPinned")).Tooltip(locale.T("cmpModelPinned"))
				}
				iconSlot.Children(func() {
					// 收藏分组行已有供应商图标；普通分组内已收藏的模型在左侧图标槽显示星标。
					if showGroup {
						renderProviderIcon(providerID, IconSM)
					} else if pinnedStar {
						ui.Icon(IconByName("star-filled")).
							Style(s.Width(modelPickerMiniIconSize), s.Height(modelPickerMiniIconSize), s.TextColor(modelPickerTextSecondary()))
					}
				})
				ui.Row().Key(rowKey+"-label-wrap").
					Style(s.Align(s.Center), s.Gap(Space1), s.Grow(1), s.MinWidth(0)).
					Children(func() {
						ui.Text(displayName).
							Style(s.FontSize(uiFont(TypeBody)), s.TextColor(modelPickerTextPrimary()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))

						if groupName != "" {
							ui.Text("· "+groupName).
								Style(s.FontSize(uiFont(TypeMicro)), s.TextColor(modelPickerTextSecondary()), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
						}
					})
				ui.Show(isChecked, func() {
					ui.Icon(IconCheck()).
						Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(modelPickerTextPrimary()), s.NoShrink(true))
				}, func() {
					if supportsFast {
						ui.Icon(IconByName("zap")).
							Style(s.Width(modelPickerFastIconSize), s.Height(modelPickerFastIconSize), s.TextColor(modelPickerTextSecondary()), s.NoShrink(true))
					}
				})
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
