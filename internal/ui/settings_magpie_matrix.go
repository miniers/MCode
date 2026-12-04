package mcodeui

import (
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

// magpieMatrixBuilds 仅用于测试观测 magpieMatrixData 的实际构建次数。
var magpieMatrixBuilds atomic.Uint64

// magpieMatrixVersion 在矩阵数据源版本递增时使缓存失效。
var magpieMatrixVersion atomic.Uint64

// magpieBuiltinAgent 是内置引擎的 agent id：矩阵列始终存在且始终可勾选，
// 没有安装状态，也没有 inject、global、off 的模式区分。
const magpieBuiltinAgent = "mcode"

// magpieMatrixAgents 是模型矩阵的列顺序：内置引擎固定在第一列。
var magpieMatrixAgents = []string{magpieBuiltinAgent, "claude", "codex", "pi"}

func magpieInstalledAgents(st *SettingsState) []string {
	st.mu.Lock()
	cfg := st.cfg
	providerRows := make(map[string]ProviderSetting, len(st.providerRows.settings))
	for id, row := range st.providerRows.settings {
		providerRows[id] = row
	}
	st.mu.Unlock()
	enabled := providerEnabledMap(cfg, providerRows, nil)

	agents := make([]string, 0, len(magpieMatrixAgents))
	for _, agent := range magpieMatrixAgents {
		// 内置引擎不来自供应商列表，providerStatusFor 对它的结果不可靠，固定保留。
		if agent == magpieBuiltinAgent {
			agents = append(agents, agent)
			continue
		}
		if providerDisabled(enabled, agent) {
			continue
		}
		st.mu.Lock()
		_, known := st.providerRows.available[agent]
		st.mu.Unlock()
		status := providerStatusFor(st, agent)
		if !known || status.Ready || !strings.HasPrefix(status.Summary, locale.T("setExtNotInstalled")) {
			agents = append(agents, agent)
		}
	}
	return agents
}

// magpieMatrixAgentTitle 返回矩阵列头与无障碍名用的 agent 名：
// 内置引擎直接用小写 id，其余沿用 Magpie 页的行标题。
func magpieMatrixAgentTitle(agent string) string {
	if agent == magpieBuiltinAgent {
		return magpieBuiltinAgent
	}
	return magpieAgentTitle(agent)
}

// magpieMatrixColWidth 是每个智能体列的固定宽度：表头、家族批量勾选与模型行共用，
// 保证各列勾选框严格竖直对齐。
const magpieMatrixColWidth float32 = 72

// magpieMatrixModel 是矩阵里的一行：模型本身与各 agent 是否勾选。
type magpieMatrixModel struct {
	model    PiMagpieModel
	selected map[string]bool
}

// magpieMatrixFamily 是同一家族的模型分组，标题显示家族名。
type magpieMatrixFamily struct {
	title  string
	models []magpieMatrixModel
}

// magpieMatrixGateway 是一个网关在矩阵里的数据：按 agent 保存端点快照与模型分组。
type magpieMatrixGateway struct {
	id        string
	name      string
	endpoints map[string]PiMagpieEndpoint
	families  []magpieMatrixFamily
}

type magpieMatrixGatewaySig struct {
	id   string
	name string
}

type magpieMatrixEndpointSig struct {
	id       string
	name     string
	err      string
	models   []PiMagpieModel
	selected []string
}

type magpieMatrixCacheEntry struct {
	version  uint64
	query    string
	agents   []string
	gateways []magpieMatrixGatewaySig
	epSigs   map[string][]magpieMatrixEndpointSig
	result   []magpieMatrixGateway
}

// magpieMatrixMatchesCache 在持有 st.mu 时对比缓存条目是否仍然有效，避免无变化的深拷贝与排序。
func magpieMatrixMatchesCache(entry *magpieMatrixCacheEntry, version uint64, query string, agents []string, gateways []CustomEndpoint, st *SettingsState) bool {
	if entry == nil || entry.version != version || entry.query != query || !slices.Equal(entry.agents, agents) {
		return false
	}
	if len(entry.gateways) != len(gateways) {
		return false
	}
	for i, gw := range gateways {
		if entry.gateways[i].id != gw.ID || entry.gateways[i].name != gw.Name {
			return false
		}
	}
	for _, agent := range agents {
		eps := st.agentMagpieFor(agent).setting.Endpoints
		sigs := entry.epSigs[agent]
		if len(eps) != len(sigs) {
			return false
		}
		for i, ep := range eps {
			if ep.ID != sigs[i].id || ep.Name != sigs[i].name || ep.Err != sigs[i].err {
				return false
			}
			if !slices.Equal(ep.Models, sigs[i].models) || !slices.Equal(ep.Selected, sigs[i].selected) {
				return false
			}
		}
	}
	return true
}

// magpieMatrixData 汇总各 agent 的 Magpie 端点，按网关配置顺序返回模型矩阵。
func magpieMatrixData(st *SettingsState, query string) []magpieMatrixGateway {
	if st == nil {
		return nil
	}
	version := magpieMatrixVersion.Load()
	gateways, _ := magpieGateways(st)
	agents := magpieInstalledAgents(st)

	var needLoad []string
	byID := make(map[string]*magpieMatrixGateway)

	st.mu.Lock()
	for _, agent := range agents {
		state := st.agentMagpieFor(agent)
		if !state.loaded && !state.loading && state.err == "" {
			needLoad = append(needLoad, agent)
		}
	}
	if magpieMatrixMatchesCache(st.magpieHub.matrixCache, version, query, agents, gateways, st) {
		cached := st.magpieHub.matrixCache.result
		st.mu.Unlock()
		for _, agent := range needLoad {
			st.loadAgentMagpie(agent)
		}
		return cached
	}

	names := make(map[string]string, len(gateways))
	order := make(map[string]int, len(gateways))
	gwSigs := make([]magpieMatrixGatewaySig, len(gateways))
	for i, gw := range gateways {
		names[gw.ID] = gw.Name
		order[gw.ID] = i
		gwSigs[i] = magpieMatrixGatewaySig{id: gw.ID, name: gw.Name}
	}

	epSigs := make(map[string][]magpieMatrixEndpointSig, len(agents))
	for _, agent := range agents {
		state := st.agentMagpieFor(agent)
		src := state.setting.Endpoints
		sigs := make([]magpieMatrixEndpointSig, len(src))
		for i, ep := range src {
			modelsCopy := append([]PiMagpieModel(nil), ep.Models...)
			selectedCopy := append([]string(nil), ep.Selected...)
			sigs[i] = magpieMatrixEndpointSig{
				id:       ep.ID,
				name:     ep.Name,
				err:      ep.Err,
				models:   modelsCopy,
				selected: selectedCopy,
			}
			ep.Models = modelsCopy
			ep.Selected = selectedCopy
			gateway := byID[ep.ID]
			if gateway == nil {
				name := strings.TrimSpace(names[ep.ID])
				if name == "" {
					name = agentMagpieEndpointName(ep)
				}
				gateway = &magpieMatrixGateway{id: ep.ID, name: name, endpoints: make(map[string]PiMagpieEndpoint)}
				byID[ep.ID] = gateway
			}
			gateway.endpoints[agent] = ep
		}
		epSigs[agent] = sigs
	}
	st.mu.Unlock()

	for _, agent := range needLoad {
		st.loadAgentMagpie(agent)
	}

	magpieMatrixBuilds.Add(1)

	var result []magpieMatrixGateway
	for _, gateway := range byID {
		models := make(map[string]*magpieMatrixModel)
		for _, agent := range agents {
			ep, ok := gateway.endpoints[agent]
			if !ok {
				continue
			}
			selected := make(map[string]bool, len(ep.Selected))
			for _, id := range ep.Selected {
				selected[id] = true
			}
			for _, model := range ep.Models {
				row := models[model.ID]
				if row == nil {
					row = &magpieMatrixModel{model: model, selected: make(map[string]bool)}
					models[model.ID] = row
				}
				if row.model.Name == "" {
					row.model.Name = model.Name
				}
				row.selected[agent] = selected[model.ID]
			}
		}

		familyMap := make(map[string][]magpieMatrixModel)
		for _, row := range models {
			name := strings.TrimSpace(row.model.Name)
			if name == "" {
				name = row.model.ID
			}
			if !modelMatchesQuery(name, row.model.ID, gateway.name, query) {
				continue
			}
			row.model.Name = name
			family := magpieModelFamily(row.model.ID)
			familyMap[family] = append(familyMap[family], *row)
		}
		for title, rows := range familyMap {
			// 组内按原始模型 ID 排序：很多模型的显示名重复，按名称排会显得无序。
			sort.Slice(rows, func(i, j int) bool {
				a := strings.ToLower(rows[i].model.ID)
				b := strings.ToLower(rows[j].model.ID)
				if a != b {
					return a < b
				}
				return rows[i].model.ID < rows[j].model.ID
			})
			gateway.families = append(gateway.families, magpieMatrixFamily{title: title, models: rows})
		}
		sort.Slice(gateway.families, func(i, j int) bool {
			a := magpieModelFamilyRank(gateway.families[i].title)
			b := magpieModelFamilyRank(gateway.families[j].title)
			if a != b {
				return a < b
			}
			return gateway.families[i].title < gateway.families[j].title
		})
		if len(gateway.families) > 0 || matrixGatewayHasError(*gateway) {
			result = append(result, *gateway)
		}
	}

	// 网关按配置顺序排列；没有配置记录的网关（例如只存在于某 agent 设置里的端点）排在最后。
	sort.Slice(result, func(i, j int) bool {
		oi, iConfigured := order[result[i].id]
		oj, jConfigured := order[result[j].id]
		if iConfigured && jConfigured {
			return oi < oj
		}
		if iConfigured != jConfigured {
			return iConfigured
		}
		return result[i].id < result[j].id
	})
	entry := &magpieMatrixCacheEntry{
		version:  version,
		query:    query,
		agents:   append([]string(nil), agents...),
		gateways: gwSigs,
		epSigs:   epSigs,
		result:   result,
	}
	st.mu.Lock()
	st.magpieHub.matrixCache = entry
	st.mu.Unlock()
	return result
}

// magpieMatrixCell 画矩阵里一个智能体列：固定宽度、内容水平居中，空单元格也占位。
func magpieMatrixCell(key string, children func()) ui.Element {
	cell := ui.Row().Key(key).
		Style(ui.Style{Width: s.Px(magpieMatrixColWidth), NoShrink: true, Justify: s.Center, Align: s.Center})
	cell.Children(children)
	return cell
}

// magpieMatrixDefaultBadge 把默认模型所属的智能体合并成一段胶囊文字，
// 例如「Claude · pi 默认」；没有默认模型时返回空串。
func magpieMatrixDefaultBadge(agents []string) string {
	if len(agents) == 0 {
		return ""
	}
	seen := make(map[string]bool, len(agents))
	names := make([]string, 0, len(agents))
	for _, agent := range agents {
		if seen[agent] {
			continue
		}
		seen[agent] = true
		names = append(names, magpieMatrixAgentTitle(agent))
	}
	return locale.T("setExtMagpieDefaultBadge", "agents", strings.Join(names, " · "))
}

// magpieMatrixModelIDLabel 返回模型名后要显示的原始 ID。
// 名称为空或与 ID 相同时（矩阵已把名称回退成 ID）返回空串，避免重复显示。
func magpieMatrixModelIDLabel(m PiMagpieModel) string {
	id := strings.TrimSpace(m.ID)
	name := strings.TrimSpace(m.Name)
	if id == "" || name == "" || id == name {
		return ""
	}
	return id
}

// magpieMatrixErrorLines 把各 agent 的错误按文字去重：同一段文字只输出一行，
// 只有部分 agent 出错时在行首标出 agent 名；输出顺序按 magpieMatrixAgents。
func magpieMatrixErrorLines(agents []string, errs map[string]string) []string {
	groups := make(map[string][]string, len(errs))
	order := make([]string, 0, len(errs))
	for _, agent := range agents {
		text := strings.TrimSpace(errs[agent])
		if text == "" {
			continue
		}
		if _, ok := groups[text]; !ok {
			order = append(order, text)
		}
		groups[text] = append(groups[text], magpieMatrixAgentTitle(agent))
	}
	lines := make([]string, 0, len(order))
	for _, text := range order {
		names := groups[text]
		if len(names) == len(agents) {
			lines = append(lines, text)
			continue
		}
		lines = append(lines, locale.T("setExtPrefixColon", "prefix", strings.Join(names, locale.T("setExtListSep")), "text", text))
	}
	return lines
}

// retryMagpieMatrixAgent 重新加载某个 agent 的 Magpie 端点，沿用各 agent 原有的加载入口。
func retryMagpieMatrixAgent(st *SettingsState, agent string) {
	magpieMatrixVersion.Add(1)
	if agent == "pi" {
		st.mu.Lock()
		st.piMagpie.err = ""
		st.piMagpie.loaded = false
		st.mu.Unlock()
		st.loadPiMagpieEndpoints()
	}
	st.mu.Lock()
	st.agentMagpieFor(agent).err = ""
	st.agentMagpieFor(agent).loaded = false
	st.mu.Unlock()
	st.loadAgentMagpie(agent)
}

// renderMagpieModelMatrix 画 Magpie 页的模型矩阵：搜索框、每个网关的模型家族与逐列勾选。
func renderMagpieModelMatrix(st *SettingsState) {
	st.mu.Lock()
	query := &st.magpieMatrixSearch
	st.mu.Unlock()

	agents := magpieInstalledAgents(st)
	for _, agent := range agents {
		ensureAgentMagpieLoaded(st, agent)
	}
	ui.Column().Key("magpie-model-matrix").Style(ui.Style{Width: s.Fill, Gap: Space2, Padding: s.Pad(Space0, Space0, Space3, Space0)}).Children(func() {
		ui.Row().Key("magpie-matrix-search").Style(ui.Style{Width: s.Fill, Align: s.Center, Gap: Space2, Padding: s.Pad(Space2, Space3)}).Children(func() {
			// 复用供应商页的搜索框，避免在 settings_controls.go 之外直接调用 ui.TextInput。
			renderProviderModelSearchBox(st, "magpie-matrix", query).Style(ui.Style{Grow: 1})
		})
		loadErrs := make(map[string]string, len(agents))
		matrixErrs := make(map[string]string, len(agents))
		allLoaded := true
		anyLoading := false
		for _, agent := range agents {
			st.mu.Lock()
			state := st.agentMagpieFor(agent)
			loading, loaded, loadErr := state.loading, state.loaded, state.err
			if agent == "pi" {
				loading = st.piMagpie.loading
				loaded = st.piMagpie.loaded
				loadErr = st.piMagpie.err
			}
			matrixErr := state.matrixErr
			if state.loading || !state.loaded || state.err != "" {
				allLoaded = false
			}
			st.mu.Unlock()
			if loading || !loaded {
				allLoaded = false
			}
			if !loaded {
				anyLoading = true
			}
			if loadErr != "" {
				loadErrs[agent] = locale.T("setExtLoadFailed", "err", loadErr)
			}
			if matrixErr != "" {
				matrixErrs[agent] = matrixErr
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if anyLoading {
			ui.Text(locale.T("setExtLoadingEllipsis")).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: s.Pad(0,

					settingsRowPadX, 0,

					settingsRowPadX)})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if lines := magpieMatrixErrorLines(agents, loadErrs); len(lines) > 0 {
			ui.Row().Key("magpie-matrix-load-err").Style(ui.Style{Gap: Space2, Padding: s.Pad(0, settingsRowPadX, 0, settingsRowPadX)}).Children(func() {
				ui.Column().Key("magpie-matrix-load-err-lines").Style(ui.Style{Gap: Space1}).Children(func() {
					for _, line := range lines {
						ui.Text(line).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
					}
				})
				retryLabel := locale.T("commonRetry")
				retry := ui.ButtonBase().Key("retry-magpie-matrix").Label(retryLabel)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				if retry.Clicked() {
					for _, agent := range agents {
						if loadErrs[agent] == "" {
							continue
						}
						retryMagpieMatrixAgent(st, agent)
					}
				}
				retry.Children(func() {
					ui.Text(retryLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeAccent()})
				})
			})
		}
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, line := range magpieMatrixErrorLines(agents, matrixErrs) {
			ui.Text(line).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: s.Pad(0,

					settingsRowPadX, 0,

					settingsRowPadX)})
		}
		ui.Row().Key("magpie-matrix-head").
			Style(ui.Style{Width: s.Fill, Gap: Space2, Align: s.Center, Padding: s.Pad(

				Space2, settingsRowPadX)}).
			Children(func() {
				ui.Text(locale.T("setExtModelCol")).
					Style(ui.Style{Grow: 1, FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText(), MaxLines: 1})
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, agent := range agents {
					magpieMatrixCell("magpie-matrix-head-"+agent, func() {
						ui.Text(magpieMatrixAgentTitle(agent)).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText(), MaxLines: 1})
					})
				}
			})
		renderSettingsDivider("magpie-matrix-head-divider")
		gateways := magpieMatrixData(st, *query)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(gateways) == 0 {
			if len(agents) > 0 && allLoaded && len(loadErrs) == 0 && strings.TrimSpace(*query) == "" {
				ui.Text(locale.T("setExtMagpieMatrixEmpty")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: s.Pad(0,

						settingsRowPadX, 0,

						settingsRowPadX)})
			}
			return
		}
		showGateway := len(gateways) > 1
		firstFamily := true
		ui.Column().Key("magpie-matrix-scroll").Style(ui.Style{Width: s.Fill}).Children(func() {
			ui.Column().Key("magpie-matrix-groups").Style(ui.Style{Width: s.Fill, Gap: Space1}).Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, gateway := range gateways {
					if showGateway {
						ui.Text(gateway.name).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText(), MaxLines: 1, Padding: s.Pad(

								Space2, settingsRowPadX)})
					}
					epErrs := make(map[string]string, len(gateway.endpoints))
					for _, agent := range agents {
						if ep, ok := gateway.endpoints[agent]; ok && ep.Err != "" {
							epErrs[agent] = ep.Err
						}
					}
					for _, line := range magpieMatrixErrorLines(agents, epErrs) {
						ui.Text(line).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Padding: s.Pad(0,

								settingsRowPadX, 0,

								settingsRowPadX)})
					}
					for _, family := range gateway.families {
						renderMagpieMatrixFamily(st, gateway, family, *query, !firstFamily)
						firstFamily = false
					}
				}
			})
		})
	})
}

// renderMagpieMatrixFamily 画一个模型家族：家族标题行带批量勾选，下面逐行列出模型。
// separated 为真时在家族上方留出间距，把不同模型组隔开。
func renderMagpieMatrixFamily(st *SettingsState, gateway magpieMatrixGateway, family magpieMatrixFamily, query string, separated bool) {
	agents := magpieInstalledAgents(st)
	ui.Column().Key("magpie-family-" + gateway.id + "-" + family.title).Style(ui.Style{Width: s.Fill}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if separated {
			ui.Box().Key("magpie-family-gap-" + gateway.id + "-" + family.title).Style(ui.Style{Height: s.Px(Space2)})
		}
		ui.Row().Key("magpie-family-head-" + gateway.id + "-" + family.title).
			Style(ui.Style{Width: s.Fill, Gap: Space2, Align: s.Center, Padding: s.Pad(

				Space1, settingsRowPadX)}).
			Children(func() {
				ui.Text(family.title).
					Style(ui.Style{Grow: 1, FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeSecondaryText(), MaxLines: 1})
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, agent := range agents {
					checked, total, picked := true, 0, 0
					for _, row := range family.models {
						ep, ok := gateway.endpoints[agent]
						if !ok {
							continue
						}
						if !matrixEndpointHasModel(ep, row.model.ID) {
							continue
						}
						total++
						if row.selected[agent] {
							picked++
						} else {
							checked = false
						}
					}
					checked = checked && total > 0
					mixed := picked > 0 && picked < total
					magpieMatrixCell("magpie-family-bulk-"+gateway.id+"-"+family.title+"-"+agent, func() {
						value := checked
						if total == 0 {
							return
						}
						label := locale.T("setExtMagpieMatrixBulkToggle", "agent", magpieMatrixAgentTitle(agent), "family", family.title)
						if mixed {
							label = locale.T("setExtMagpieMatrixPartial", "label", label)
						}
						// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
						box := ui.Checkbox(&value, "").Key("magpie-bulk-" + gateway.id + "-" + family.title + "-" + agent).
							Label(label)
						if mixed {
							// TODO(mygo 1.0): .Mixed is not in 1.0: see docs/ui/migration.md
							box = box.Mixed()
						}
						// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
						if box.Changed() {
							saveMagpieMatrixFamily(st, agent, gateway, family, value, query)
						}
					})
				}
			})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, row := range family.models {
			modelRow := ui.Row().Key("magpie-model-" + gateway.id + "-" + row.model.ID).
				Style(ui.Style{Width: s.Fill, Gap: Space2, Align: s.Center, Padding: s.Pad(

					Space1, settingsRowPadX), MinHeight: s.Px(

					RowHeight)})
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if modelRow.Hovered() {
				// TODO(mygo 1.0): .Radius is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				modelRow.Background(ThemeHover()).Radius(RadiusSM)
			}
			modelRow.Children(func() {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Row().Key("magpie-model-name-" + gateway.id + "-" + row.model.ID).
					Style(ui.Style{Grow: 1, MinWidth: s.Px(

						0), Align: s.Center, Gap: Space1}).Shrink(1).
					Children(func() {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Text(row.model.Name).
							Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1, MinWidth: s.Px(

								0)}).Shrink(1)

						if id := magpieMatrixModelIDLabel(row.model); id != "" {
							// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							ui.Text(id).
								Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, MinWidth: s.Px(

									0)}).Shrink(1)

						}
						var defaults []string
						for _, agent := range agents {
							ep, ok := gateway.endpoints[agent]
							if ok && matrixDefaultMatches(st, agent, ep, row.model.ID) {
								defaults = append(defaults, agent)
							}
						}
						if badge := magpieMatrixDefaultBadge(defaults); badge != "" {
							ui.Text(badge).
								Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent(), Background: ThemeAccent().Alpha(0.12), Radius: RadiusPill, Padding: s.Pad(

									Space0, settingsPillPadX), MaxLines: 1, NoShrink: true})
						}
					})
				for _, agent := range agents {
					magpieMatrixCell("magpie-cell-"+gateway.id+"-"+row.model.ID+"-"+agent, func() {
						ep, ok := gateway.endpoints[agent]
						if !ok || !matrixEndpointHasModel(ep, row.model.ID) {
							return
						}
						st.mu.Lock()
						saving := st.agentMagpieFor(agent).modelSaving[ep.ID]
						st.mu.Unlock()
						value := row.selected[agent]
						// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep value in a *ui.Signal and pass it
						box := ui.Checkbox(&value, "").Key("magpie-checkbox-" + gateway.id + "-" + row.model.ID + "-" + agent).
							Label(locale.T("setExtMagpieMatrixToggleModel", "agent", magpieMatrixAgentTitle(agent), "model", row.model.Name))
						if saving {
							box.Disabled(true)
						}
						// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
						if box.Changed() {
							magpieToggleFor(st, agent)(ep.ID, row.model.ID, value)
						}
					})
				}
			})
		}
	})
}

// matrixEndpointHasModel 报告该端点是否提供某个模型（已选列表也算，兼容模型列表不全的情况）。
func matrixEndpointHasModel(ep PiMagpieEndpoint, modelID string) bool {
	for _, model := range ep.Models {
		if model.ID == modelID {
			return true
		}
	}
	for _, id := range ep.Selected {
		if id == modelID {
			return true
		}
	}
	return false
}

// matrixGatewayHasError 报告网关是否有某个 agent 的端点加载失败，失败时仍要展示错误。
func matrixGatewayHasError(gateway magpieMatrixGateway) bool {
	for _, ep := range gateway.endpoints {
		if ep.Err != "" {
			return true
		}
	}
	return false
}

// matrixDefaultMatches 报告某端点的模型是否为该 agent 当前生效的默认模型。
func matrixDefaultMatches(st *SettingsState, agent string, ep PiMagpieEndpoint, modelID string) bool {
	st.mu.Lock()
	setting := st.agentMagpieFor(agent).setting
	st.mu.Unlock()
	defaultEndpointID, defaultModelID, _ := agentMagpieEffectiveDefault(setting)
	return defaultEndpointID == ep.ID && defaultModelID == modelID
}

// saveMagpieMatrixFamily 把家族内可见模型的勾选整体设为 selected，并保留家族外的已有勾选。
func saveMagpieMatrixFamily(st *SettingsState, agent string, gateway magpieMatrixGateway, family magpieMatrixFamily, selected bool, query string) {
	ep, ok := gateway.endpoints[agent]
	if !ok {
		return
	}
	visible := make(map[string]bool)
	for _, row := range family.models {
		visible[row.model.ID] = true
	}
	picked := make(map[string]bool)
	for _, id := range ep.Selected {
		picked[id] = true
	}
	for id := range visible {
		if selected {
			picked[id] = true
		} else {
			delete(picked, id)
		}
	}
	ids := make([]string, 0, len(picked))
	seen := make(map[string]bool)
	for _, model := range ep.Models {
		if picked[model.ID] && !seen[model.ID] {
			ids = append(ids, model.ID)
			seen[model.ID] = true
		}
	}
	for _, id := range ep.Selected {
		if picked[id] && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	st.setAgentMagpieEndpointModels(agent, ep.ID, ids)
}

// renderMagpieAgentDefaultPicker 画某 agent 的默认模型选择器：自动或手选某个端点的模型。
func renderMagpieAgentDefaultPicker(st *SettingsState, agent string, endpoints []PiMagpieEndpoint, setting AgentMagpieSetting) {
	rows := magpieEnabledRows(nil, endpoints)
	labels := []string{locale.T("setExtAuto")}
	for _, row := range rows {
		name := row.ModelName
		if len(endpoints) > 1 {
			name += " · " + agentMagpieEndpointName(row.Endpoint)
		}
		labels = append(labels, name)
	}
	selected := labels[0]
	endpointID, modelID, manual := agentMagpieEffectiveDefault(setting)
	if manual {
		for i, row := range rows {
			if row.Endpoint.ID == endpointID && row.EndpointModelID == modelID {
				selected = labels[i+1]
				break
			}
		}
	}
	ui.Row().Key("magpie-default-" + agent).
		Style(ui.Style{Width: s.Fill, Align: s.Center, Gap: Space2, MinHeight: s.Px(

			RowHeight)}).
		Children(func() {
			ui.Text(locale.T("setExtDefaultModel")).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep selected in a *ui.Signal and pass it
			pick := ui.Select(&selected, labels).Key("magpie-default-select-" + agent).
				Label(locale.T("setExtSelectDefaultModel")).
				Style(ui.Style{Width: 260, Height: s.Px(
					RowHeight)})
			// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
			if !pick.Changed() {
				return
			}
			if selected == labels[0] {
				st.setAgentMagpieDefault(agent, "", "")
				return
			}
			for i, row := range rows {
				if selected == labels[i+1] {
					st.setAgentMagpieDefault(agent, row.Endpoint.ID, row.EndpointModelID)
					break
				}
			}
		})
}
