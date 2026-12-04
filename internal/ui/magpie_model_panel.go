package mcodeui

import (
	"fmt"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// magpieModelPanelOptions 是公共 Magpie 模型面板的显示选项。
type magpieModelPanelOptions struct {
	// ShowDefault 表示显示默认模型下拉框；只有能保存默认模型的 agent 打开。
	ShowDefault bool
	// ShowTiers 表示渲染「档位映射」区块；只有写全局配置的 claude 打开。
	ShowTiers bool
	// Footer 是默认模型行或已启用标题下方的说明文字，为空时不渲染。
	Footer string
}

// magpieEnabledRow 是「已启用」区块里的一行：端点、端点侧模型 ID 与展示用名称。
type magpieEnabledRow struct {
	Endpoint        PiMagpieEndpoint
	EndpointModelID string
	ModelName       string
}

// renderMagpieModelPanel 渲染 agent 的 Magpie 模型面板：
// 「已启用」列表、默认模型与 agent 自身配置的折叠分组。首次渲染时异步加载端点。
func renderMagpieModelPanel(st *SettingsState, lib *modelsLibraryView, catalog ProviderInfo, agent string, opts magpieModelPanelOptions) {
	ns := agent
	endpoints, loading, loaded, errMsg, saveErr := magpieEndpointsFor(st, agent)

	if !loaded && !loading && errMsg == "" {
		magpieLoadFor(st, agent)()
	}

	var ps *modelsPageState
	var client Client
	if lib != nil {
		ps = lib.ps
		client = lib.client
	}
	hasGroups := len(endpoints) > 0

	// pi 以外的 agent 没有 Magpie 端点时就是普通供应商：不渲染刷新行与加载状态，
	// 直接用通用列表渲染，保证加载完成前后布局不变。
	if agent != "pi" && !hasGroups && ps != nil {
		renderProviderModelsList(st, ps, client, catalog)
		return
	}

	if loading && !loaded {
		renderPiMagpieNotice(ns+"-magpie-loading", locale.T("miscMagpieLoading"), ThemeSecondaryText())
	}
	if errMsg != "" {
		renderPiMagpieNotice(ns+"-magpie-load-err", locale.T("miscMagpieLoadErr", "err", errMsg), ThemeDanger())
	}

	if ps == nil {
		// 没有模型库（例如非模型页的供应商卡片）时只显示状态，不渲染列表。
		return
	}

	if !hasGroups {
		// pi 没有 Magpie 端点：交给通用列表样式渲染。
		renderProviderModelsList(st, ps, client, catalog)
		return
	}

	allGroups := buildMagpieModelGroups(catalog.Models, endpoints, agent)
	// 写全局配置时 agent 自身配置组只是全局配置文件的回显，隐藏它。
	if agent != "pi" && magpieAgentMode(st, agent) == agentMagpieModeGlobal {
		allGroups = dropMagpieOwnGroup(allGroups)
	}

	searchWord := ""
	if lib != nil {
		searchWord = lib.search
	}
	var ownGroup *piModelGroup
	if len(allGroups) > 0 && allGroups[len(allGroups)-1].Endpoint == nil {
		g := allGroups[len(allGroups)-1]
		if groups := filterPiModelGroups([]piModelGroup{g}, searchWord); len(groups) > 0 {
			ownGroup = &groups[0]
		}
	}

	ui.Column().Key(agent + "-magpie-model-panel").
		Style(ui.Style{Width: s.Fill}).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ps.opErr != "" {
				ui.Text(ps.opErr).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: s.Pad(0, Space5, Space1, Space5)})
			}
			renderMagpieEnabledSection(st, ps, client, catalog, agent, endpoints, opts, loading, saveErr)
			// 档位映射区块插在这里：位于「已启用」与 agent 自身配置分组之间。
			if opts.ShowTiers {
				renderMagpieTierSection(st, agent, endpoints)
			}
			renderMagpieOwnModelGroup(st, ps, client, catalog, agent, endpoints, ownGroup, strings.TrimSpace(searchWord) != "")
		})
}

// renderMagpieEnabledSection 渲染「已启用」区块：标题行、已勾选的模型行与默认模型说明。
func renderMagpieEnabledSection(st *SettingsState, ps *modelsPageState, client Client, catalog ProviderInfo, agent string, endpoints []PiMagpieEndpoint, opts magpieModelPanelOptions, loading bool, saveErr map[string]string) {
	rows := magpieEnabledRows(catalog.Models, endpoints)
	addKey := "magpie-add-" + agent

	var addAnchor ui.Element
	ui.Column().Key("magpie-enabled-" + agent).
		Style(ui.Style{Width: s.Fill, Gap: Space1}).
		Children(func() {
			ui.Row().Key("magpie-enabled-head-" + agent).
				Style(ui.Style{Width: s.Fill, Padding: s.Pad(
					Space4, Space5, Space2, Space5), Gap: Space3, Align: s.Center}).
				Children(func() {
					ui.Text(locale.T("miscMagpieEnabledCount", "count", len(rows))).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
					ui.Row().Key("magpie-enabled-head-gap-" + agent).Style(ui.Style{Grow: 1})
					renderMagpieRefreshButton(st, agent, "magpie-enabled-refresh-"+agent, loading)
					addAnchor = renderModelPickerAddButton(st, ps, addKey, locale.T("miscMagpieAddModel"))
				})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !opts.ShowDefault && strings.TrimSpace(opts.Footer) != "" {
				ui.Text(opts.Footer).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), Padding: s.Pad(

						0, Space5, Space3, Space5)})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(rows) == 0 {
				ui.Text(locale.T("miscMagpieNoEnabled")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: s.Pad(

						0, Space5, Space3, Space5)})
			}
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, ep := range endpoints {
				// 端点出错时保留提示：已启用的行照旧渲染，用户仍能停用或取消收藏。
				if ep.Err != "" {
					ui.Text(locale.T("miscMagpieEndpointUnavailable", "err", ep.Err)).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: s.Pad(

							0, Space5, Space1, Space5)})
				}
				if errText := saveErr[ep.ID]; errText != "" {
					ui.Text(locale.T("miscMagpieSaveErr", "err", errText)).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: s.Pad(

							0, Space5, Space1, Space5)})
				}
			}
			for _, row := range rows {
				renderMagpieEnabledRow(st, ps, client, agent, row, opts.ShowDefault, len(endpoints) > 1)
			}
			if opts.ShowDefault {
				renderMagpieDefaultSummary(st, catalog, agent, endpoints, opts.Footer)
			}
			items, targets := magpieModelPickerItems(endpoints)
			for i, item := range items {
				target := targets[item.Key]
				pin := ModelPin{Provider: agent, ModelID: target.providerID + "/" + item.ID}
				items[i].Disabled = items[i].Disabled || ps.pinBusy(pin)
			}
			onToggle := func(item modelPickerItem, checked bool) {
				target, ok := targets[item.Key]
				if !ok {
					return
				}
				if !checked {
					// 取消勾选一个已固定的模型时先移除固定，避免留下无法解析的模型。
					pin := ModelPin{Provider: agent, ModelID: target.providerID + "/" + item.ID}
					if modelPinPresent(ps.pins, pin) {
						ps.changePin(st, client, pin, false, func() {
							magpieToggleFor(st, agent)(target.endpointID, item.ID, false)
						})
						return
					}
				}
				magpieToggleFor(st, agent)(target.endpointID, item.ID, checked)
			}
			renderModelPickerPopover(st, ps, addKey, addAnchor, items, locale.T("miscMagpieNoAvailable"), onToggle, modelPickerCustom{})
		})
}

// magpieEnabledRows 按端点顺序、端点内按 Selected 顺序列出已启用模型。
func magpieEnabledRows(catalog []ModelInfo, endpoints []PiMagpieEndpoint) []magpieEnabledRow {
	var rows []magpieEnabledRow
	for _, ep := range endpoints {
		for _, id := range ep.Selected {
			rows = append(rows, magpieEnabledRow{
				Endpoint:        ep,
				EndpointModelID: id,
				ModelName:       magpieEnabledModelName(catalog, ep, id),
			})
		}
	}
	return rows
}

// magpieEnabledModelName 返回已启用模型的展示名：端点名称优先，其次目录名称，最后用 ID。
func magpieEnabledModelName(catalog []ModelInfo, ep PiMagpieEndpoint, modelID string) string {
	for _, m := range ep.Models {
		if m.ID != modelID {
			continue
		}
		if name := strings.TrimSpace(m.Name); name != "" {
			return name
		}
		break
	}
	fullID := ep.ProviderID + "/" + modelID
	for _, m := range catalog {
		if m.ID != fullID {
			continue
		}
		if name := strings.TrimSpace(m.Name); name != "" {
			return name
		}
		break
	}
	return modelID
}

// renderMagpieEnabledRow 渲染一行已启用模型：名称、默认标签、ID 与停用按钮。
func renderMagpieEnabledRow(st *SettingsState, ps *modelsPageState, client Client, agent string, row magpieEnabledRow, showDefault, showEndpoint bool) {
	ep := row.Endpoint
	modelID := row.EndpointModelID
	name := row.ModelName
	pin := ModelPin{Provider: agent, ModelID: ep.ProviderID + "/" + modelID}
	key := "magpie-enabled-row-" + agent + "-" + ep.ID + "-" + modelID

	ui.Row().Key(key).
		Style(ui.Style{Width: s.Fill, Padding: s.Pad(
			Space1, Space5), Gap: Space3, Align: s.Center}).
		Children(func() {
			ui.Column().Key(key + "-text").
				Style(ui.Style{Grow: 1, Gap: Space0}).
				Children(func() {
					ui.Row().Key(key + "-name").Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
						ui.Text(name).
							Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if showDefault {
							if defEP, defModel, ok := agentMagpieCurrentDefault(st, agent); ok && defEP == ep.ID && defModel == modelID {
								ui.Text(locale.T("miscMagpieDefaultBadge")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
							}
						}
					})
					ui.Text(modelID).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
				})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if showEndpoint {
				ui.Text(agentMagpieEndpointName(ep)).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
			}
			renderMagpieDisableButton(st, ps, client, agent, ep.ID, modelID, pin, name)
		})
}

// renderMagpieDisableButton 渲染停用按钮：已收藏的模型先取消收藏，再取消勾选。
func renderMagpieDisableButton(st *SettingsState, ps *modelsPageState, client Client, agent, endpointID, modelID string, pin ModelPin, name string) {
	btn := ui.ButtonBase().Key("magpie-disable-" + agent + "-" + endpointID + "-" + modelID).
		Label(locale.T("miscMagpieDisableLabel", "name", name)).
		Style(ui.Style{Radius: RadiusXS, Padding: s.Pad(
			Space1, Space1)})
	busy := ps.pinBusy(pin)
	disabled := client == nil || busy
	btn.Disabled(disabled)
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(btn, "button-press-scale", !disabled && btn.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale(scale, scale)
	btn.OnClick(func() {
		if ps.pinBusy(pin) || client == nil {
			return
		}
		disable := func() { magpieToggleFor(st, agent)(endpointID, modelID, false) }
		if modelPinPresent(ps.pins, pin) {
			ps.changePin(st, client, pin, false, disable)
		} else {
			disable()
		}
	})
	btn.Children(func() {
		if busy {
			LoadingIndicator(nil, "", IconSM)
			return
		}
		color := ThemeSecondaryText()
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if btn.Hovered() {
			color = ThemeDanger()
		}
		ui.Icon(IconX()).Style(ui.Style{Width: 16, Height: 16, TextColor: color})
	})
}

// magpieAddModelPin 把模型加入「你的模型」：与通用模型行的「+」行为保持一致。
// 这段逻辑来自 settings_page_models.go 的行内「+」，改成公共函数供新面板调用。
func magpieAddModelPin(st *SettingsState, ps *modelsPageState, client Client, pin ModelPin) {
	if client == nil || ps == nil || !ps.canEdit() || !canAddModel(ps.pins, ps.limit, pin) {
		return
	}
	ps.changePin(st, client, pin, true, nil)
}

// renderMagpieDefaultSummary 渲染默认模型下拉框、说明与失效警示。
func renderMagpieDefaultSummary(st *SettingsState, catalog ProviderInfo, agent string, endpoints []PiMagpieEndpoint, footer string) {
	st.mu.Lock()
	state := st.agentMagpieFor(agent)
	setting := state.setting
	setting.Agent = agent
	// 深拷贝端点，避免解锁后与后台保存结果时的字段写入共享底层数组。
	endpointsCopy := make([]PiMagpieEndpoint, len(setting.Endpoints))
	for i, ep := range setting.Endpoints {
		ep.Models = append([]PiMagpieModel(nil), ep.Models...)
		ep.Selected = append([]string(nil), ep.Selected...)
		endpointsCopy[i] = ep
	}
	setting.Endpoints = endpointsCopy
	st.mu.Unlock()

	endpointID, modelID, manual := agentMagpieEffectiveDefault(setting)
	stale := strings.TrimSpace(setting.DefaultModel) != "" && !manual

	autoLabel := locale.T("miscMagpieAuto")
	if agentMagpieModeOf(setting) == agentMagpieModeInject {
		autoLabel = locale.T("miscMagpieUseAgentDefault", "agent", agent)
	} else if autoEP, autoModel := agentMagpieAutoDefault(setting); autoModel != "" {
		for _, ep := range endpoints {
			if ep.ID == autoEP {
				autoLabel = locale.T("miscMagpieAutoNamed", "name", magpieEnabledModelName(catalog.Models, ep, autoModel))
				break
			}
		}
	}
	rows := magpieEnabledRows(catalog.Models, endpoints)
	labels := []string{autoLabel}
	counts := map[string]int{autoLabel: 1}
	for _, row := range rows {
		label := row.ModelName
		if len(endpoints) > 1 {
			label += " · " + agentMagpieEndpointName(row.Endpoint)
		}
		labels = append(labels, label)
		counts[label]++
	}
	sel := autoLabel
	for i, row := range rows {
		if counts[labels[i+1]] > 1 {
			labels[i+1] += " · " + row.EndpointModelID
		}
		if manual && row.Endpoint.ID == endpointID && row.EndpointModelID == modelID {
			sel = labels[i+1]
		}
	}
	ui.Row().Key("magpie-default-row-" + agent).
		Style(ui.Style{Width: s.Fill, Padding: s.Pad(
			Space2, Space5), Align: s.Center, Gap: Space3}).
		Children(func() {
			ui.Text(locale.T("miscMagpieDefaultModel")).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()})
			ui.Row().Key("magpie-default-gap-" + agent).Style(ui.Style{Grow: 1})
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
			pick := ui.Select(&sel, labels).Key("magpie-default-select-" + agent).
				Label(locale.T("miscMagpieSelectDefaultModel")).Style(ui.Style{Width: 220, Height: s.Px(RowHeight)})
			// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
			if pick.Changed() {
				if sel == labels[0] {
					st.setAgentMagpieDefault(agent, "", "")
				} else {
					for i, row := range rows {
						if sel == labels[i+1] {
							st.setAgentMagpieDefault(agent, row.Endpoint.ID, row.EndpointModelID)
							break
						}
					}
				}
			}
		})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if strings.TrimSpace(footer) != "" {
		ui.Text(footer).
			Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), Padding: s.Pad(

				0, Space5, Space3, Space5)})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if stale {
		ui.Text(locale.T("miscMagpieDefaultStale", "model", strings.TrimSpace(setting.DefaultModel))).
			Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeWarning(), Padding: s.Pad(

				0, Space5, Space3, Space5)})
	}
}

// renderMagpieTierSection 渲染「档位映射」区块：写全局配置时 Claude Code 各档位实际指向的模型。
// 这些档位由后端按默认模型自动推导，inject 模式与不支持写全局配置的 agent 不渲染。
func renderMagpieTierSection(st *SettingsState, agent string, endpoints []PiMagpieEndpoint) {
	var tiers []AgentMagpieTier
	st.mu.Lock()
	setting := st.agentMagpieFor(agent).setting
	if setting.Global.Supported && agentMagpieModeOf(setting) == agentMagpieModeGlobal && len(setting.Tiers) > 0 {
		tiers = append([]AgentMagpieTier(nil), setting.Tiers...)
	}
	st.mu.Unlock()
	if len(tiers) == 0 {
		return
	}

	ui.Column().Key("magpie-tiers-" + agent).
		Style(ui.Style{Width: s.Fill, Padding: s.Pad(
			Space3, Space5, Space1, Space5), Gap: Space1}).
		Children(func() {
			ui.Row().Key("magpie-tiers-head-" + agent).
				Style(ui.Style{Width: s.Fill, Gap: Space1, Align: s.Center}).
				Children(func() {
					ui.Text(locale.T("miscMagpieTierMapping")).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})
					ui.Text(locale.T("miscMagpieTierDerived")).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				})
			for _, tier := range tiers {
				renderMagpieTierRow(agent, tier, endpoints)
			}
		})
}

// renderMagpieTierRow 渲染一行档位映射：/model 档位 → 指向的模型名。
func renderMagpieTierRow(agent string, tier AgentMagpieTier, endpoints []PiMagpieEndpoint) {
	modelID := strings.TrimSpace(tier.ModelID)
	name := modelID
	for _, ep := range endpoints {
		if ep.ID == tier.EndpointID {
			name = agentMagpieModelName(ep, modelID)
			break
		}
	}

	ui.Row().Key("magpie-tier-" + agent + "-" + tier.Tier).
		Style(ui.Style{Width: s.Fill, Gap: Space2, Align: s.Center}).
		Children(func() {
			secondary := ThemeSecondaryText()
			ui.Text("/model " + tier.Tier).
				Style(ui.Style{Width: 110, FontSize: uiFont(TypeFootnote), TextColor: secondary})
			ui.Text("→").
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: secondary})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if modelID == "" {
				ui.Text(locale.T("miscMagpieTierBuiltin")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: secondary})
				return
			}
			ui.Text(name).
				Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if tier.Tier == "haiku" {
				ui.Text(locale.T("miscMagpieTierHaikuNote")).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: secondary})
			}
		})
}

// magpiePickerTarget 记录浮层里一行模型对应的端点，供勾选回调查回。
type magpiePickerTarget struct {
	endpointID string
	providerID string
}

// magpieModelPickerItems 把 Magpie 端点模型转换成通用浮层选项：多端点时按端点分段，
// 同时返回以选项 Key 为键的端点映射。
func magpieModelPickerItems(endpoints []PiMagpieEndpoint) ([]modelPickerItem, map[string]magpiePickerTarget) {
	multi := len(endpoints) > 1
	targets := make(map[string]magpiePickerTarget, len(endpoints)*4)
	var items []modelPickerItem
	for _, ep := range endpoints {
		selected := make(map[string]bool, len(ep.Selected))
		for _, id := range ep.Selected {
			selected[id] = true
		}
		section := ""
		if multi {
			section = agentMagpieEndpointName(ep)
		}
		for _, m := range ep.Models {
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = m.ID
			}
			key := ep.ID + "-" + m.ID
			targets[key] = magpiePickerTarget{endpointID: ep.ID, providerID: ep.ProviderID}
			items = append(items, modelPickerItem{
				Section: section,
				Key:     key,
				Name:    name,
				ID:      m.ID,
				Checked: selected[m.ID],
			})
		}
	}
	return items, targets
}

// magpieModelFamilyRank 返回系列标题的排序权重：Claude 在前，其他在最后。
func magpieModelFamilyRank(title string) int {
	switch title {
	case "Claude":
		return 0
	case locale.T("miscOther"):
		return 2
	}
	return 1
}

// magpieModelFamily 从模型 ID 推导展示用系列名：去掉路由前缀后按开头的字母识别，
// 识别不了的归入「其他」。
func magpieModelFamily(id string) string {
	rest := strings.TrimSpace(id)
	if i := strings.Index(rest, "/"); i >= 0 {
		rest = rest[i+1:]
	}
	lower := strings.ToLower(rest)
	known := []struct {
		prefix string
		title  string
	}{
		{"claude", "Claude"},
		{"gpt", "GPT"},
		{"glm", "GLM"},
		{"gemini", "Gemini"},
		{"deepseek", "DeepSeek"},
		{"qwen", "Qwen"},
		{"mimo", "MiMo"},
		{"kimi", "Kimi"},
		{"grok", "Grok"},
	}
	for _, k := range known {
		if strings.HasPrefix(lower, k.prefix) {
			return k.title
		}
	}
	return locale.T("miscOther")
}

// magpieOwnModelGroups 按 agent 保存自身配置组的展开状态。
var magpieOwnModelGroups = struct {
	sync.Mutex
	expanded map[string]bool
}{expanded: make(map[string]bool)}

// renderMagpieOwnModelGroup 渲染默认折叠的自身配置组，搜索命中时自动展开。
func renderMagpieOwnModelGroup(st *SettingsState, ps *modelsPageState, client Client, catalog ProviderInfo, agent string, endpoints []PiMagpieEndpoint, g *piModelGroup, filtering bool) {
	if g == nil || len(g.Rows) == 0 {
		return
	}
	key := agent + "-magpie-own"
	magpieOwnModelGroups.Lock()
	expanded := magpieOwnModelGroups.expanded[agent] || filtering
	magpieOwnModelGroups.Unlock()
	toggleLabel := locale.T("miscMagpieExpandGroup", "title", g.Title)
	if expanded {
		toggleLabel = locale.T("miscMagpieCollapseGroup", "title", g.Title)
	}
	ui.Column().Key(key).
		Style(ui.Style{Width: s.Fill, Padding: s.Pad(
			0, 0, Space4, 0), Gap: Space3}).
		Children(func() {
			btn := ui.ButtonBase().Key(key + "-toggle").
				Label(toggleLabel).
				Style(ui.Style{Width: s.Fill, Padding: s.Pad(
					Space2, Space5)})
			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			btn.Scale(scale, scale)
			btn.OnClick(func() {
				magpieOwnModelGroups.Lock()
				magpieOwnModelGroups.expanded[agent] = !expanded
				magpieOwnModelGroups.Unlock()
				st.invalidate()
			})
			btn.Children(func() {
				ui.Row().Key(key + "-title").Style(ui.Style{Width: s.Fill, Gap: Space3, Align: s.Center}).Children(func() {
					ui.Text(g.Title).
						Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
					ui.Text(locale.T("miscMagpieModelCount", "count", len(g.Rows))).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					ui.Row().Key(key + "-gap").Style(ui.Style{Grow: 1})
					icon := IconChevronRight()
					if expanded {
						icon = IconChevronDown()
					}
					ui.Icon(icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemeSecondaryText()})
				})
			})
			motionUnfoldBody(key+"-unfold", expanded, func() {
				ui.Column().Key(key + "-list").Style(ui.Style{Width: s.Fill}).Children(func() {
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i, r := range g.Rows {
						if i > 0 {
							renderSettingsDivider(fmt.Sprintf("div-%s-%d", key, i))
						}
						name := strings.TrimSpace(r.Model.Name)
						if name == "" {
							name = r.Model.ID
						}
						ui.Text(name).
							Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText(), Padding: s.Pad(

								Space2, Space5)})
					}
				})
			})
		})
}
