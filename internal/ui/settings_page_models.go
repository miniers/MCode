package mcodeui

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"mcode/internal/config"
	"mcode/internal/locale"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// modelsPageLoadTimeout 是模型页单次加载的上限：超时后放弃等待并允许重试，
// 避免某个调用挂住时页面永远停在加载中，也不让「重新加载」无从出现。
const modelsPageLoadTimeout = 15 * time.Second
const modelsRefreshTimeout = 60 * time.Second

var (
	iconGrip        = parseLucideSVG(`<line x1="4" x2="20" y1="6" y2="6"/><line x1="4" x2="20" y1="12" y2="12"/><line x1="4" x2="20" y1="18" y2="18"/>`)
	iconMinusCircle = parseLucideSVG(`<circle cx="12" cy="12" r="10"/><path d="M8 12h8"/>`)
)

type modelsPageLoadResult struct {
	pins             []ModelPin
	limit            int
	preferences      map[string]ModelPreference
	providers        []ProviderInfo
	providerSettings []ProviderSetting
	err              error
	// catalogErr 是供应商目录（Providers）读取失败：它只影响模型库，不影响「你的模型」。
	catalogErr error
}

type modelsPageState struct {
	// 后台仅提交完成回调；列表与错误仍只由 UI 线程读写。
	opMu        sync.Mutex
	busy        map[string]bool
	completed   []func()
	pinsVersion uint64
	reorderSeq  uint64
	reorderTail <-chan struct{}
	pins        []ModelPin
	limit       int
	loaded      bool
	load        chan modelsPageLoadResult
	loadSince   time.Time // 本次加载的发起时间，用于超时放弃
	// loadErr 是加载失败（固定模型列表/偏好读取不出来），会隐藏「你的模型」；
	// catalogErr 是供应商目录读取失败，只提示不隐藏列表；opErr 是添加/排序/移除失败。
	loadErr    string
	catalogErr string
	opErr      string
	// providerSearch 按供应商 ID 保存局部搜索词信号。
	providerSearch     map[string]*ui.Signal[string]
	providers          []ProviderInfo
	catalogVersion     uint64
	loadCatalogVersion uint64
	loadPinsVersion    uint64
	providerSettings   []ProviderSetting
	dragFrom           int
	dragDy             float32
	openPopoverKey     string
	preferences        map[string]ModelPreference
	prefSeq            map[string]uint64
	prefTail           map[string]<-chan struct{}
	lastSavedPref      map[string]ModelPreference
	// seeded 表示首帧已用配置里的固定模型填过「你的模型」，避免加载期间区块空白。
	seeded bool
	// loadCatalogOnly 表示本次加载只刷新供应商目录：固定模型、偏好与上限保持原样。
	loadCatalogOnly bool
}

// modelsPageStateHook 在每帧渲染时把页面状态交给测试观察，正式运行始终为 nil。
var modelsPageStateHook func(*modelsPageState)

// canEdit 判断页面当前能否编辑：完整加载结束后允许；只刷新供应商目录的重载期间
// ps.loaded 会是 false，此时同样允许，避免模型库的添加按钮短暂变灰。
func (ps *modelsPageState) canEdit() bool {
	return (ps.loaded || ps.loadCatalogOnly) && (ps.load == nil || ps.loadCatalogOnly)
}

// refreshModels 在后台更新供应商目录，保留固定模型与偏好。
func (st *SettingsState) refreshModels() {
	st.mu.Lock()
	if st.modelsRefreshing || st.chat == nil || st.chat.client == nil {
		st.mu.Unlock()
		return
	}
	chat := st.chat
	st.modelsRefreshing = true
	st.modelsRefreshDone = false
	st.modelsRefreshErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainProviders)
	seq := chat.nextProviderCatalogRequest()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), modelsRefreshTimeout)
		defer cancel()
		providers, err := chat.client.RefreshProviders(ctx)
		if providers != nil {
			chat.applyProviderCatalog(seq, providers, st)
		}
		st.mu.Lock()
		st.modelsRefreshing = false
		st.modelsRefreshDone = true
		if err != nil {
			st.modelsRefreshErr = err.Error()
		} else {
			st.toastMessage = locale.T("setExtModelsRefreshedToast")
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

func newModelsPageState() modelsPageState {
	return modelsPageState{
		limit:          config.MaxModelListLimit,
		dragFrom:       -1,
		providerSearch: make(map[string]*ui.Signal[string]),
		preferences:    make(map[string]ModelPreference),
	}
}

// providerSearchInput 返回指定供应商的局部搜索词信号，不存在时先创建。
func (ps *modelsPageState) providerSearchInput(providerID string) *ui.Signal[string] {
	if ps.providerSearch == nil {
		ps.providerSearch = make(map[string]*ui.Signal[string])
	}
	if q, ok := ps.providerSearch[providerID]; ok {
		return q
	}
	q := ui.NewSignal("")
	ps.providerSearch[providerID] = q
	return q
}

// Client 独立写配置，设置页的预算等控件仍通过 st.save 写入，必须同步快照。
// 写 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），渲染路径在 mu 下读 cfg；
// 本函数不调 save/invalidate，避免在持锁时重入 st.mu。
func (ps *modelsPageState) syncSettings(st *SettingsState) {
	ps.syncSettingsFields(st)
	st.publish(settingsDomainCfg)
}

func (ps *modelsPageState) syncSettingsOnRender(st *SettingsState) {
	ps.syncSettingsFields(st)
	st.publishIfBound(settingsDomainCfg)
}

func (ps *modelsPageState) syncSettingsFields(st *SettingsState) {
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.Models.Pins = append([]ModelPin(nil), ps.pins...)
	for key, pref := range ps.preferences {
		provider, model, ok := strings.Cut(key, "/")
		if ok {
			st.cfg.Models.SetModelPreference(ModelPin{Provider: provider, ModelID: model}, pref)
		}
	}
	st.cfgMu.Unlock()
	st.mu.Unlock()
}

// changePin 将收藏读写放到后台；不同模型的结果合并，旧列表快照不能覆盖较新的操作。
func (ps *modelsPageState) changePin(st *SettingsState, client Client, pin ModelPin, adding bool, after func()) {
	if client == nil || ps.pinBusy(pin) {
		return
	}
	ps.pinsVersion++
	version := ps.pinsVersion
	ps.runOperation(st, pin.Key(), func(ctx context.Context) func() {
		var pref ModelPreference
		var changed bool
		var err error
		if adding {
			pref, err = client.ModelPreferences(ctx, pin)
			if err == nil {
				changed, err = client.AddModelToList(ctx, pin)
			}
		} else {
			changed, err = client.RemoveModelFromList(ctx, pin)
		}
		var pins []ModelPin
		var limit int
		var loadErr error
		if err == nil {
			pins, limit, loadErr = client.ModelList(ctx)
		}
		return func() {
			if err != nil {
				if adding {
					ps.opErr = locale.T("setExtModelAddErr", "err", err.Error())
				} else {
					ps.opErr = locale.T("setExtModelRemoveErr", "err", err.Error())
				}
				return
			}
			if changed {
				if adding {
					if !modelPinPresent(ps.pins, pin) {
						ps.pins = append(ps.pins, pin)
					}
					ps.preferences[pin.Key()] = pref
				} else {
					kept := make([]ModelPin, 0, len(ps.pins))
					for _, p := range ps.pins {
						if p.Key() != pin.Key() {
							kept = append(kept, p)
						}
					}
					ps.pins = kept
				}
			}
			if version == ps.pinsVersion {
				if loadErr != nil {
					ps.loadErr = locale.T("setExtModelsLoadErr", "err", loadErr.Error())
				} else {
					ps.pins = pins
					ps.limit = config.MaxModelListLimit
					if limit > 0 && limit < ps.limit {
						ps.limit = limit
					}
					ps.loadErr = ""
				}
			}
			ps.pinsVersion++
			ps.opErr = ""
			ps.syncSettingsOnRender(st)
			if !adding && ps.openPopoverKey == pin.Key() {
				ps.openPopoverKey = ""
			}
			if after != nil {
				after()
			}
		}
	})
}

func (ps *modelsPageState) removePin(st *SettingsState, client Client, pin ModelPin) {
	ps.changePin(st, client, pin, false, nil)
}

// reorderPins 纯函数：将 pins 中的元素从 from 移动至 to 位置，返回新切片。越界时原样返回。
func reorderPins(pins []ModelPin, from, to int) []ModelPin {
	n := len(pins)
	if from < 0 || from >= n || to < 0 || to >= n || from == to {
		res := make([]ModelPin, len(pins))
		copy(res, pins)
		return res
	}
	item := pins[from]
	remaining := make([]ModelPin, 0, n-1)
	for i, p := range pins {
		if i != from {
			remaining = append(remaining, p)
		}
	}
	res := make([]ModelPin, 0, n)
	for i := 0; i <= len(remaining); i++ {
		if i == to {
			res = append(res, item)
		}
		if i < len(remaining) {
			res = append(res, remaining[i])
		}
	}
	return res
}

// modelDragTargetIndex 纯函数：按起始下标、垂直偏移和行高换算出目标下标。
func modelDragTargetIndex(from int, dy, rowHeight float32, n int) int {
	if n <= 0 {
		return 0
	}
	if rowHeight <= 0 {
		rowHeight = 50
	}
	steps := int(math.Round(float64(dy / rowHeight)))
	target := from + steps
	if target < 0 {
		return 0
	}
	if target >= n {
		return n - 1
	}
	return target
}

// commitModelReorder 将 pins 列表重排并在 client 非空时持久化保存新顺序。
func commitModelReorder(client Client, pins []ModelPin, from, to int) ([]ModelPin, error) {
	newPins := reorderPins(pins, from, to)
	if client != nil {
		if err := client.ReorderModelList(context.Background(), newPins); err != nil {
			return pins, err
		}
	}
	return newPins, nil
}

// canAddModel 纯函数：判断指定 pin 是否允许添加到列表（未达上限且不重复）。
func canAddModel(pins []ModelPin, limit int, pin ModelPin) bool {
	if limit <= 0 || limit > config.MaxModelListLimit {
		limit = config.MaxModelListLimit
	}
	if pin.Provider == "" || pin.ModelID == "" || len(pins) >= limit {
		return false
	}
	for _, p := range pins {
		if p.Key() == pin.Key() {
			return false
		}
	}
	return true
}

// modelMatchesQuery 纯函数：判断模型是否命中搜索词。搜索词按空白切成多个词，
// 大小写不敏感，每个词都必须出现在名称、ID 或说明之一；搜索词为空时全部命中。
func modelMatchesQuery(name, id, detail, query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return true
	}
	name, id, detail = strings.ToLower(name), strings.ToLower(id), strings.ToLower(detail)
	for _, word := range strings.Fields(strings.ToLower(trimmed)) {
		if !strings.Contains(name, word) && !strings.Contains(id, word) && !strings.Contains(detail, word) {
			return false
		}
	}
	return true
}

// modelPinPresent 判断固定模型列表里是否已经有该 pin。
func modelPinPresent(pins []ModelPin, pin ModelPin) bool {
	for _, p := range pins {
		if p.Key() == pin.Key() {
			return true
		}
	}
	return false
}

// filterProviderModels 纯函数：按 query 实时过滤供应商及其模型列表。
// 没有模型的供应商（未启用、未登录或没配 API Key）默认不进入模型库；
// keepEmpty 为真时，空搜索下保留 Available 为真的空目录供应商。
func filterProviderModels(providers []ProviderInfo, query string, keepEmpty ...bool) []ProviderInfo {
	keep := len(keepEmpty) > 0 && keepEmpty[0]
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		var res []ProviderInfo
		for _, p := range providers {
			if len(p.Models) > 0 || (keep && p.Available) {
				res = append(res, p)
			}
		}
		return res
	}
	q := strings.ToLower(trimmed)
	var res []ProviderInfo
	for _, p := range providers {
		var matched []ModelInfo
		for _, m := range p.Models {
			fields := []string{m.Name, m.ID, m.Detail, p.Name, p.ID}
			matchedModel := false
			for _, f := range fields {
				if f != "" && strings.Contains(strings.ToLower(f), q) {
					matchedModel = true
					break
				}
			}
			if matchedModel {
				matched = append(matched, m)
			}
		}
		if len(matched) > 0 {
			pCopy := p
			pCopy.Models = matched
			res = append(res, pCopy)
		}
	}
	return res
}

// providerEnabledMap 汇总各供应商当前的启用状态，供渲染时跳过已关闭供应商的模型。
// 取值优先级（后者覆盖前者）：页面加载时读到的 ProviderSettings、供应商页已加载的行设置、
// 配置里直接控制的启用开关（claude/codex/agy 与自定义端点）。只读取，不写回任何数据。
func providerEnabledMap(cfg config.Config, rows map[string]ProviderSetting, settings []ProviderSetting) map[string]bool {
	enabled := make(map[string]bool, len(settings)+len(rows)+3)
	for _, s := range settings {
		enabled[s.ID] = s.Enabled
	}
	for id, row := range rows {
		enabled[id] = row.Enabled
	}
	enabled[config.ProviderClaude] = cfg.Providers.Claude.Enabled
	enabled[config.ProviderCodex] = cfg.Providers.Codex.Enabled
	enabled[config.ProviderAgy] = cfg.Providers.Agy.Enabled
	for _, ep := range cfg.Providers.Custom {
		enabled[config.CustomEndpointProviderKind(ep)] = ep.Enabled
	}
	return enabled
}

// providerDisabled 判断供应商是否已关闭；没有启用状态信息的供应商不视为关闭。
func providerDisabled(enabled map[string]bool, provider string) bool {
	val, known := enabled[provider]
	return known && !val
}

// filterPinsByEnabledProviders 纯函数：跳过所属供应商已关闭的固定模型。
// 「我的模型」的持久化数据保持不变，供应商重新启用后条目会自动重新出现。
func filterPinsByEnabledProviders(pins []ModelPin, enabled map[string]bool) []ModelPin {
	visible := make([]ModelPin, 0, len(pins))
	for _, pin := range pins {
		if providerDisabled(enabled, pin.Provider) {
			continue
		}
		visible = append(visible, pin)
	}
	return visible
}

// filterProvidersByEnabled 纯函数：跳过已关闭的供应商，模型库不再列出它的模型。
func filterProvidersByEnabled(providers []ProviderInfo, enabled map[string]bool) []ProviderInfo {
	res := make([]ProviderInfo, 0, len(providers))
	for _, p := range providers {
		if providerDisabled(enabled, p.ID) {
			continue
		}
		res = append(res, p)
	}
	return res
}

func resolveModelName(providers []ProviderInfo, pin ModelPin) string {
	for _, p := range providers {
		if p.ID == pin.Provider {
			for _, m := range p.Models {
				if m.ID == pin.ModelID {
					if m.Name != "" {
						return m.Name
					}
					return m.ID
				}
			}
		}
	}
	return pin.ModelID
}

// pinPickerProviders 返回只包含该固定模型所属 provider 的目录（推理强度卡片只针对该模型）。
func pinPickerProviders(providers []ProviderInfo, pin ModelPin) []ProviderInfo {
	if prov, ok := findProviderInfo(providers, pin.Provider); ok {
		return []ProviderInfo{prov}
	}
	return nil
}

func modelPinSummary(providers []ProviderInfo, pin ModelPin, pref ModelPreference) string {
	parts := []string{modelPinAgentName(providers, pin)}
	if pref.Effort != nil && *pref.Effort != "" {
		parts = append(parts, locale.T("setExtModelEffortPrefix", "effort", effortLabel(*pref.Effort)))
	}
	if pref.FastMode {
		parts = append(parts, locale.T("setExtFastMode"))
	}
	return strings.Join(parts, " · ")
}

// modelPinAgentName 返回固定模型所属 agent 的展示名：目录里的名称优先，
// 缺失或与 provider ID 相同时用内置显示名，仍为空才退回 provider ID。
func modelPinAgentName(providers []ProviderInfo, pin ModelPin) string {
	name := ""
	for _, p := range providers {
		if p.ID != pin.Provider {
			continue
		}
		name = strings.TrimSpace(p.Name)
		break
	}
	if name == "" || strings.EqualFold(name, pin.Provider) {
		name = strings.TrimSpace(providerDisplayName(pin.Provider))
	}
	if name == "" {
		name = pin.Provider
	}
	return name
}

// modelIDAbbreviations 是模型 ID 里保持整词大写的缩写。
var modelIDAbbreviations = map[string]bool{"gpt": true, "glm": true}

// prettyModelID 把模型 ID 整理成可读名称：去掉 provider 前缀，连字符换成空格，
// 连续的纯数字用「.」连接（5-5 → 5.5），已知缩写整词大写。
func prettyModelID(id string) string {
	if slash := strings.LastIndex(id, "/"); slash >= 0 {
		id = id[slash+1:]
	}
	if id == "" {
		return ""
	}
	tokens := make([]string, 0, 4)
	var numbers []string
	flushNumbers := func() {
		if len(numbers) == 0 {
			return
		}
		tokens = append(tokens, strings.Join(numbers, "."))
		numbers = numbers[:0]
	}
	for _, token := range strings.Split(id, "-") {
		if token == "" {
			continue
		}
		if allDigits(token) {
			numbers = append(numbers, token)
			continue
		}
		flushNumbers()
		if modelIDAbbreviations[strings.ToLower(token)] {
			tokens = append(tokens, strings.ToUpper(token))
			continue
		}
		tokens = append(tokens, capitalizeFirstRune(token))
	}
	flushNumbers()
	return strings.Join(tokens, " ")
}

func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// modelsLibraryView 是模型库的渲染结果：供应商行的展开区需要它来画自家模型列表。
type modelsLibraryView struct {
	ps        *modelsPageState
	client    Client
	providers []ProviderInfo // 已按启用状态与搜索词过滤后的供应商目录
}

var pageModels = settingsPage{
	ID: "models", Title: "模型与供应商", TitleKey: "setCoreNavModels", Icon: IconSlidersHorizontal(),
	Sections: []settingsSection{
		{ID: "sec-models-pinned", Title: "收藏模型", TitleKey: "setExtModelsSecPinned", Rows: []setting{
			{ID: "row-models-pinned", Aliases: []string{"收藏", "模型", "model", "pinned"}, Control: customFullWidth(renderPinnedModels)},
			{ID: "row-models-add", Aliases: []string{"添加收藏", "添加模型", "add model"}, Control: custom(renderAddModelPin)},
		}},
		{ID: "sec-models-utility", Title: "辅助生成模型", TitleKey: "setExtModelsSecUtility", Rows: []setting{
			{
				ID:       "row-sc-commit-model",
				TitleKey: "setExtScCommitModel",
				Aliases:  []string{"模型", "model", "utility", "会话标题", "提交"},
				Control:  custom(renderCommitMessageModelControl),
			},
		}},
		{ID: "sec-providers", Title: "供应商", TitleKey: "setExtModelsSecProviders", Rows: []setting{
			{ID: "row-providers-list", Aliases: []string{"供应商", "provider", "模型"}, Control: customFullWidth(func(st *SettingsState) {
				renderProvidersCard(st, modelsPageLibrary(st))
			})},
		}},
	},
}

func renderCommitMessageModelControl(st *SettingsState) {
	pickerKey := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		catalog := settingsModelPickerCatalog(st)
		sel := modelSelectionFromConfig(st.cfg.SourceControl.CommitMessageModel)
		sel = resolveModelPickerSelection(catalog.Providers, sel, func() { st.publish(settingsDomainPage) })
		return fmt.Sprintf("%s|%s|%s|%t|%d", sel.Provider, sel.Model, sel.Effort, sel.Fast, len(catalog.Providers))
	})
	ui.DynamicOn(pickerKey.Get, func(_ string) {
		catalog := settingsModelPickerCatalog(st)
		providers := catalog.Providers
		sel := modelSelectionFromConfig(st.cfg.SourceControl.CommitMessageModel)
		sel = resolveModelPickerSelection(providers, sel, func() { st.publish(settingsDomainPage) })
		renderModelPicker(catalog.apply(ModelPickerProps{
			Mode:         ModelPickerSimple,
			KeyPrefix:    "sc-commit-",
			ScopeKey:     "sc-commit",
			Selection:    sel,
			CapsuleLabel: modelShortDisplayName(providers, sel.Provider, sel.Model),
			Tooltip:      modelCapsuleFullNameTip(locale.T("setExtScCommitModel"), providers, sel),
			OnPickModel: func(_ ModelPickerSide, prov ProviderInfo, m ModelInfo) {
				saveCommitMessageModel(st, ModelSelection{Provider: prov.ID, Model: m.ID, Effort: sel.Effort, Fast: sel.Fast})
			},
			OnEffort: func(_ ModelPickerSide, effort string) {
				saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model, Effort: effort, Fast: sel.Fast})
			},
			OnToggleFast: func(ModelPickerSide) {
				saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model, Effort: sel.Effort, Fast: !sel.Fast})
			},
			OnReset: func(ModelPickerSide) {
				saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model})
			},
			Invalidate: func() { st.publish(settingsDomainPage) },
		}))
	})
}

func init() { settingsTreePageDefs = append(settingsTreePageDefs, pageModels) }

func renderAddModelPin(st *SettingsState) {
	st.bindUI(ui.Current())
	ps := modelsPageStateOf(st)
	const key = "models-add-pin"
	// 外层自定义行已经提供 settingsRowPadX，按钮不再叠加水平内边距。
	btn := ui.ButtonBase().Key(key+"-button").Label(locale.T("setExtAddPin")).Style(
		style.Padding(Space4, 0),
		style.Radius(RadiusSM),
		style.Cursor(style.CursorPointer),
		style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
		composerPressStyle(true),
	)
	focusRing(btn)
	btn.OnClick(func() {
		if ps.openPopoverKey == key {
			ps.openPopoverKey = ""
		} else {
			ps.openPopoverKey = key
		}
		st.publish(settingsDomainProviders)
	})
	btn.Children(func() {
		ui.Text(locale.T("setExtAddPinBtn")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Accent))
	})
	renderModelPickerPopover(st, ps, key, btn, func() modelPickerPopoverData {
		st.domainSignal(settingsDomainProviders).Get()
		st.domainSignal(settingsDomainCfg).Get()
		curLib := modelsPageLibrary(st)
		curPS, curClient := curLib.ps, curLib.client
		st.mu.Lock()
		cfg := st.cfg
		providerRows := make(map[string]ProviderSetting, len(st.providerRows.settings))
		for id, row := range st.providerRows.settings {
			providerRows[id] = row
		}
		st.mu.Unlock()
		// 浮层与模型库共用同一个启用判定，关闭的供应商整组隐藏。
		enabled := providerEnabledMap(cfg, providerRows, nil)
		// 与聊天模型选择器共用同一份 Magpie 过滤规则，关闭时整组不列出。
		magpieFilter := newModelPickerMagpieFilter(cfg)
		providers := filterModelPickerMagpie(curLib.providers, magpieFilter)
		items := []modelPickerItem{}
		pins := map[string]ModelPin{}
		for _, provider := range providers {
			if providerDisabled(enabled, provider.ID) || len(provider.Models) == 0 {
				continue
			}
			for _, item := range providerModelPickerItems(curPS, curClient, provider) {
				item.ProviderID = provider.ID
				item.Section = provider.Name
				if item.Section == "" {
					item.Section = provider.ID
				}
				pins[item.Key] = ModelPin{Provider: provider.ID, ModelID: item.ID}
				items = append(items, item)
			}
		}
		return modelPickerPopoverData{
			items:  items,
			notice: providerModelLimitHint(curPS),
			onToggle: func(item modelPickerItem, checked bool) {
				pin := pins[item.Key]
				if checked {
					magpieAddModelPin(st, curPS, curClient, pin)
				} else {
					curPS.removePin(st, curClient, pin)
				}
			},
		}
	}, locale.T("setExtNoModelsToAdd"), modelPickerCustom{})
}

func renderPinnedModels(st *SettingsState) {
	st.bindUI(ui.Current())
	dragFromSig := ui.NewSignal(-1)
	dragDySig := ui.NewSignal(float32(0))

	ui.Dynamic(func() {
		st.domainSignal(settingsDomainProviders).Get()
		st.domainSignal(settingsDomainCfg).Get()
		lib := modelsPageLibrary(st)
		ps, client, providers := lib.ps, lib.client, lib.providers
		st.mu.Lock()
		cfg := st.cfg
		providerRows := make(map[string]ProviderSetting, len(st.providerRows.settings))
		for id, row := range st.providerRows.settings {
			providerRows[id] = row
		}
		refreshDone, refreshErr := st.modelsRefreshDone, st.modelsRefreshErr
		st.mu.Unlock()
		// 加载失败与目录失败共用一条错误行；写操作失败单独一行，不隐藏「你的模型」。
		loadErrText := ps.loadErr
		if loadErrText == "" {
			loadErrText = ps.catalogErr
		}
		if loadErrText != "" || ps.opErr != "" || (refreshDone && refreshErr != "") {
			status := ui.Column().Key("models-pinned-status").Style(style.Padding(settingsRowPadY, settingsRowPadX))
			status.Children(func() {
				if loadErrText != "" {
					ui.Text(loadErrText).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
					ui.Button(locale.T("setExtReload")).Key("models-retry").OnClick(func() {
						ps.loaded = false
						ps.loadErr = ""
						ps.catalogErr = ""
						st.publish(settingsDomainProviders)
					})
				}
				if ps.opErr != "" {
					ui.Text(ps.opErr).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				}
				if refreshDone && refreshErr != "" {
					ui.Text(refreshErr).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				}
			})
		}

		// 1. 区块“收藏模型”
		// 已关闭供应商的固定模型只在渲染时跳过，不从配置里删除。
		enabledProviders := providerEnabledMap(cfg, providerRows, ps.providerSettings)
		visiblePins := filterPinsByEnabledProviders(ps.pins, enabledProviders)
		if ps.loadErr != "" {
			return
		}
		if len(ps.pins) == 0 {
			EmptyState(EmptyStateProps{
				Key:     "row-models-none",
				Title:   locale.T("setExtNoPinnedModels"),
				Compact: true,
			}).Style(style.Width(style.Fill), style.Padding(settingsRowPadY, settingsRowPadX))
		} else {
			for i, pin := range visiblePins {
				if i > 0 {
					renderSettingsDivider(fmt.Sprintf("div-models-pin-%d", i))
				}
				renderPinnedModelRow(st, ps, client, providers, visiblePins, i, pin, dragFromSig, dragDySig)
			}
		}

		if hint := providerModelLimitHint(ps); hint != "" {
			ui.Text(hint).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.Padding(0, settingsRowPadX))
		}
	})
}

// providerSheetModelsPending 表示目录还没探测到：没有静态目录的 CLI provider
// 先带一行占位（ID "default"），探测回来前不算真模型。
func providerSheetModelsPending(models []ModelInfo) bool {
	if len(models) == 0 {
		return false
	}
	for _, m := range models {
		if m.ID != "" && m.ID != "default" {
			return false
		}
	}
	return true
}

// providerModelsFor 在模型库里查找指定供应商，找不到（或没有模型库）时返回 false。
func providerModelsFor(lib *modelsLibraryView, id string) (ProviderInfo, bool) {
	if lib == nil {
		return ProviderInfo{}, false
	}
	for _, p := range lib.providers {
		if p.ID == id {
			return p, true
		}
	}
	return ProviderInfo{}, false
}

// leftoverProviderModels 返回没有对应供应商行的供应商（例如 API 预设的模型），保持原顺序。
func leftoverProviderModels(providers []ProviderInfo, rowIDs []string) []ProviderInfo {
	hasRow := make(map[string]bool, len(rowIDs))
	for _, id := range rowIDs {
		hasRow[id] = true
	}
	var left []ProviderInfo
	for _, p := range providers {
		if hasRow[p.ID] {
			continue
		}
		left = append(left, p)
	}
	return left
}

func renderPinnedModelRow(st *SettingsState, ps *modelsPageState, client Client, providers []ProviderInfo, visiblePins []ModelPin, idx int, pin ModelPin, dragFromSig *ui.Signal[int], dragDySig *ui.Signal[float32]) {
	st.bindUI(ui.Current())
	pinKey := pin.Key()
	modelName := resolveModelName(providers, pin)
	if modelName == pin.ModelID {
		modelName = prettyModelID(pin.ModelID)
	}
	summary := modelPinSummary(providers, pin, ps.preferences[pinKey])
	accessibleName := modelPinAgentName(providers, pin) + " " + modelName
	rowKey := "row-models-pin-" + pinKey

	targetOffset := func() float32 {
		from := dragFromSig.Get()
		if from < 0 {
			return 0
		}
		dy := dragDySig.Get()
		target := modelDragTargetIndex(from, dy, 59, len(visiblePins))
		if idx == from {
			return dy
		}
		if idx > from && idx <= target {
			return -59
		}
		if idx < from && idx >= target {
			return 59
		}
		return 0
	}
	animOffset := motionAnimateTo(targetOffset, DurSnap, EaseSnap)

	row := ui.Row().Key(rowKey).
		Style(
			style.Height(settingsModelRowHeight),
			style.Padding(Space4, Space5),
			style.Gap(Space4),
			style.Align(style.Center),
			style.When(func() bool { return dragFromSig.Get() == idx }, style.Of(
				style.Background(style.Palette.Surface),
				style.Radius(RadiusMD),
			)),
			ui.LivePose(func() style.Transform {
				if dragFromSig.Get() == idx {
					return style.Transform{Y: dragDySig.Get()}
				}
				return style.Transform{Y: animOffset.Get()}
			}),
		).
		Children(func() {
			handle := ui.Row().Key("handle-"+pinKey).
				Group().
				Label(locale.T("setExtDragReorderItem", "name", accessibleName)).
				Tooltip(locale.T("setExtDragReorder")).
				Style(
					style.Width(ControlSM),
					style.Height(ControlSM),
					style.Align(style.Center),
					style.Justify(style.Center),
					style.When(func() bool { return dragFromSig.Get() == idx }, style.Cursor(style.CursorGrabbing)),
					style.When(func() bool { return dragFromSig.Get() != idx }, style.Cursor(style.CursorGrab)),
				)

			dragging := false
			var lastY float32
			handle.OnPointer(func(ev ui.PointerEvent) {
				if ev.Button != 0 {
					return
				}
				switch ev.Kind {
				case ui.PointerPress:
					dragging = true
					lastY = ev.Window.Y
					ps.dragFrom = idx
					ps.dragDy = 0
					dragFromSig.Set(idx)
					dragDySig.Set(0)
				case ui.PointerMove:
					if !dragging || dragFromSig.Peek() != idx {
						return
					}
					dy := ev.Window.Y - lastY
					lastY = ev.Window.Y
					ps.dragDy += dy
					dragDySig.Set(ps.dragDy)
				case ui.PointerRelease, ui.PointerCancel:
					if !dragging {
						return
					}
					dragging = false
					if ps.dragFrom == idx {
						target := modelDragTargetIndex(idx, ps.dragDy, 59, len(visiblePins))
						from, to := -1, -1
						for i, p := range ps.pins {
							if p == pin {
								from = i
							}
							if p == visiblePins[target] {
								to = i
							}
						}
						ps.reorder(st, client, from, to)
						ps.dragFrom, ps.dragDy = -1, 0
						dragFromSig.Set(-1)
						dragDySig.Set(0)
						st.publish(settingsDomainProviders)
					}
				}
			})
			handle.Children(func() {
				ui.Icon(iconGrip).Style(
					style.Width(IconMD),
					style.Height(IconMD),
					style.TextColor(style.Palette.TextMuted),
					style.Opacity(0.7),
					style.GroupHover(style.Opacity(1)),
				)
			})

			// agent 图标：固定 16×16 槽位，没有原色图标的 provider 用通用图标保持对齐。
			ui.Row().Key("icon-"+pinKey).
				Style(style.Width(IconMD), style.Height(IconMD), style.Align(style.Center), style.Justify(style.Center)).
				Children(func() {
					renderProviderRowIcon(pin.Provider, 16)
				})

			// 2. 行主体（点击打开 Popover）
			rowBody := ui.ButtonBase().Key("body-"+pinKey).
				Label(accessibleName).
				Style(style.Grow(1), style.Justify(style.Start), style.Align(style.Center), style.Padding(Space1, Space2), style.Radius(RadiusSM), style.Cursor(style.CursorPointer), style.Background(style.Transparent), style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))

			focusRing(rowBody)

			popOpen := ui.NewSignal(ps.openPopoverKey == pinKey)
			ui.Watch(func() bool {
				st.domainSignal(settingsDomainProviders).Get()
				return ps.openPopoverKey == pinKey
			}, func(v, _ bool) {
				popOpen.Set(v)
			})
			rowBody.OnClick(func() {
				if togglePopoverOpen(popOpen) {
					ps.openPopoverKey = pinKey
				} else if ps.openPopoverKey == pinKey {
					ps.openPopoverKey = ""
				}
			})

			rowBody.Children(func() {
				ui.Column().Key("col-" + pinKey).
					Style(style.Gap(Space0)).
					Children(func() {
						ui.Row().Key("pin-name-"+pinKey).Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
							ui.Text(modelName).Tooltip(pin.ModelID).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))
							ui.Show(func() bool {
								st.domainSignal(settingsDomainProviders).Get()
								_, ok := magpieModelSource(st, pin.Provider, pin.ModelID)
								return ok
							}, func() {
								ui.Text("Magpie").Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
							})
						})
						ui.Text(summary).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					})
			})

			appPopover(rowBody, popOpen, func() {
				if ps.openPopoverKey == pinKey {
					ps.openPopoverKey = ""
				}
			}, func() {
				popoverCard(ui.Column().Key("popover-content-"+pinKey)).
					Style(style.Width(settingsModelsPanelWidth), style.Padding(Space2), style.Radius(RadiusLG), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border)).
					Children(func() {
						pref := ps.preferences[pinKey]
						var curEffort string
						if pref.Effort != nil {
							curEffort = *pref.Effort
						}
						// 固定模型的推理强度卡片：复用公共模型选择组件的 Simple 模式（Inline 只渲染卡片）。
						renderModelPicker(ModelPickerProps{
							Mode:      ModelPickerSimple,
							Inline:    true,
							KeyPrefix: "model-pref-" + pinKey + "-",
							ScopeKey:  "model-pref-" + pinKey,
							Providers: pinPickerProviders(providers, pin),
							Selection: ModelSelection{Provider: pin.Provider, Model: pin.ModelID, Effort: curEffort, Fast: pref.FastMode},
							Disabled:  client == nil,
							OnEffort: func(_ ModelPickerSide, eff string) {
								newPref := ps.preferences[pinKey]
								newPref.Effort = &eff
								ps.savePreference(st, client, pin, newPref)
							},
							OnToggleFast: func(ModelPickerSide) {
								newPref := ps.preferences[pinKey]
								newPref.FastMode = !newPref.FastMode
								ps.savePreference(st, client, pin, newPref)
							},
							OnReset: func(ModelPickerSide) {
								newPref := ModelPreference{Effort: nil, FastMode: false}
								ps.savePreference(st, client, pin, newPref)
							},
							Invalidate: st.invalidate,
						})
					})
			})

			// 3. 减号移除按钮
			busy := ps.pinBusy(pin)
			disabled := client == nil || busy
			removeAttrs := []style.Attr{
				style.Width(ControlSM), style.Height(ControlSM), style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusXS),
				style.Background(style.Transparent),
			}
			if !disabled {
				removeAttrs = append(removeAttrs,
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					composerPressStyle(true),
				)
			}
			btnRemove := ui.ButtonBase().Key("models-pin-remove-" + pinKey).
				Label(locale.T("setExtRemovePinItem", "name", accessibleName)).
				Style(removeAttrs...).
				Disabled(disabled)

			focusRing(btnRemove)
			btnRemove.OnClick(func() {
				if !disabled {
					ps.removePin(st, client, pin)
				}
			})

			btnRemove.Children(func() {
				if busy {
					LoadingIndicator(nil, "", IconSM)
					return
				}
				ui.Icon(iconMinusCircle).
					Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.TextMuted))
			})
		})
	_ = row
}

// renderProviderModelSearchBox 渲染某个供应商模型列表顶部的局部搜索框：左侧放大镜图标，
// 右侧在搜索词非空时显示清除按钮。返回节点，便于调用方按需控制宽度（如 Grow）。
func renderProviderModelSearchBox(st *SettingsState, id string, query *ui.Signal[string]) ui.Element {
	return ui.Row().Key("wrap-provider-models-search-"+id).
		Style(style.Width(style.Fill), style.Margin(0, 0, Space3, 0)).
		Children(func() {
			SearchField(TextFieldProps{
				Key:         "input-provider-models-search-" + id,
				Value:       query,
				Label:       "input-provider-models-search-" + id,
				Placeholder: locale.T("setExtSearchModelsPlaceholder"),
				Clearable:   true,
				ClearLabel:  "clear-provider-models-search-" + id,
				Grow:        true,
				OnChange: func(string) {
					st.publish(settingsDomainProviders)
				},
			})
		})
}

// providerModelPickerItems 把供应商模型转换成浮层选项：主模型在前、次要模型在后，
// 已加入的显示为勾选；不能编辑、加载失败或达到数量上限时禁用未加入的选项。
func providerModelPickerItems(ps *modelsPageState, client Client, p ProviderInfo) []modelPickerItem {
	// 加载失败时不知道当前固定模型有哪些，沿用旧「+」按钮的规则禁止添加，避免覆盖列表。
	editable := ps.canEdit() && ps.loadErr == "" && client != nil
	hasSecondary := false
	for _, m := range p.Models {
		if m.Secondary {
			hasSecondary = true
			break
		}
	}
	items := make([]modelPickerItem, 0, len(p.Models))
	for pass := 0; pass < 2; pass++ {
		for _, m := range p.Models {
			if (pass == 1) != m.Secondary {
				continue
			}
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = m.ID
			}
			pin := ModelPin{Provider: p.ID, ModelID: m.ID}
			checked := modelPinPresent(ps.pins, pin)
			section := ""
			if hasSecondary {
				section = locale.T("setExtModelPrimary")
				if m.Secondary {
					section = locale.T("setExtModelSecondary")
				}
			}
			items = append(items, modelPickerItem{
				Section:  section,
				Key:      "provider-pick-" + pin.Key(),
				Name:     name,
				ID:       m.ID,
				Detail:   m.Detail,
				Checked:  checked,
				Disabled: ps.pinBusy(pin) || !editable || (!checked && !canAddModel(ps.pins, ps.limit, pin)),
			})
		}
	}
	return items
}

// providerModelLimitHint 返回模型数量已达上限时的提示，未达上限返回空串。
func providerModelLimitHint(ps *modelsPageState) string {
	if ps.limit <= 0 || len(ps.pins) < ps.limit {
		return ""
	}
	return locale.T("setExtModelPinLimitHint", "limit", ps.limit)
}

// formatModelCost 将 API 参考价格式化为「API 参考价 $输入/$输出 每百万 token」，c 为 nil 时返回空串。
func formatModelCost(c *ModelCost) string {
	if c == nil {
		return ""
	}
	trim := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	return locale.T("setExtModelAPICost", "in", trim(c.Input), "out", trim(c.Output))
}

// providerModelRowExtras 是模型行的可选附加行为：leading 渲染在行首（名称列之前），
// beforeAdd 在点「+」时、canAddModel 判断之后最先同步调用，返回错误则不再加入列表。
type providerModelRowExtras struct {
	leading   func()
	beforeAdd func() error
	// inset 是行的左右内边距；0 表示沿用默认的 16。
	inset int
	// addTooltip 是「+」按钮的悬停提示，空串表示不显示。
	addTooltip string
}

// providerModelRowInset 返回模型行的左右内边距，inset 为 0 时用默认值。
func providerModelRowInset(inset int) float32 {
	if inset <= 0 {
		return 16
	}
	return float32(inset)
}

func renderProviderModelRow(st *SettingsState, ps *modelsPageState, client Client, p ProviderInfo, m ModelInfo) {
	st.bindUI(ui.Current())
	renderProviderModelRowExt(st, ps, client, p, m, providerModelRowExtras{})
}

func renderProviderModelRowExt(st *SettingsState, ps *modelsPageState, client Client, p ProviderInfo, m ModelInfo, extras providerModelRowExtras) {
	st.bindUI(ui.Current())
	pin := ModelPin{Provider: p.ID, ModelID: m.ID}
	pinKey := pin.Key()
	dispName := m.Name
	if dispName == "" {
		dispName = m.ID
	}
	var descParts []string
	if m.Detail != "" {
		descParts = append(descParts, m.Detail)
	}
	if cost := formatModelCost(m.Cost); cost != "" {
		descParts = append(descParts, cost)
	}
	desc := strings.Join(descParts, " · ")

	isAdded := false
	for _, pPin := range ps.pins {
		if pPin.Key() == pinKey {
			isAdded = true
			break
		}
	}
	busy := ps.pinBusy(pin)
	canAdd := !busy && ps.canEdit() && ps.loadErr == "" && client != nil && canAddModel(ps.pins, ps.limit, pin)

	ui.Row().Key("row-provider-model-"+pinKey).
		Style(style.Padding(Space4, providerModelRowInset(extras.inset)), style.Gap(Space4), style.Align(style.Center)).
		Children(func() {
			if extras.leading != nil {
				extras.leading()
			}
			ui.Column().Key("col-provider-model-"+pinKey).
				Style(style.Grow(1), style.Gap(Space0)).
				Children(func() {
					ui.Text(dispName).
						Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))
					if desc != "" {
						ui.Text(desc).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					}
				})

			if isAdded {
				// 已添加的模型可以在这里直接移除：高度固定 24 与「+」按钮一致，行高不变。
				// 宽度也固定 72 并右对齐内容：悬停时文字从「已收藏」换成「移除」，若宽度随内容收缩，
				// 按钮左边缘会移动，指针停在左侧那一段时会在悬停/非悬停之间来回切换而闪烁。
				canRemove := !busy && ps.canEdit() && ps.loadErr == "" && client != nil
				addedHovered := ui.NewSignal(false)
				addedAttrs := []style.Attr{
					style.Width(max(settingsModelPickerWidth, 84)), style.Height(ControlSM),
					style.Padding(0, Space2), style.Align(style.Center), style.Justify(style.End),
					style.Gap(Space1), style.Radius(RadiusXS), style.Background(style.Transparent),
				}
				if canRemove {
					addedAttrs = append(addedAttrs,
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
						composerPressStyle(true),
					)
				}
				btnAdded := ui.ButtonBase().Key("models-added-" + pinKey).
					Label("models-added-" + pinKey).
					Style(addedAttrs...).
					Disabled(!canRemove)

				btnAdded.OnHover(addedHovered.Set)
				focusRing(btnAdded)

				if canRemove {
					btnAdded.OnClick(func() {
						ps.removePin(st, client, pin)
					})
				}

				btnAdded.Children(func() {
					if busy {
						LoadingIndicator(nil, "", IconSM)
						return
					}
					// 悬停且可移除时显示危险色的「移除」，其余时候保持静态的「已收藏」。
					ui.Show(func() bool { return canRemove && addedHovered.Get() }, func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
							ui.Icon(iconMinusCircle).
								Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Danger))
							ui.Text(locale.T("setExtRemove")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
						})
					}, func() {
						ui.Row().Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
							ui.Icon(IconCheck()).
								Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
							ui.Text(locale.T("setExtPinned")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
						})
					})
				})
			} else {
				addAttrs := []style.Attr{
					style.Width(ControlSM), style.Height(ControlSM),
					style.Align(style.Center), style.Justify(style.Center), style.Radius(RadiusXS),
					style.Background(style.Transparent),
				}
				if canAdd {
					addAttrs = append(addAttrs,
						style.Cursor(style.CursorPointer),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
						composerPressStyle(true),
					)
				}
				btnAdd := ui.ButtonBase().Key("models-add-" + pinKey).
					Label("models-add-" + pinKey).
					Style(addAttrs...).Disabled(!canAdd)

				if extras.addTooltip != "" {
					btnAdd.Tooltip(extras.addTooltip)
				}
				focusRing(btnAdd)

				if canAdd {
					btnAdd.OnClick(func() {
						if ps.pinBusy(pin) || !canAddModel(ps.pins, ps.limit, pin) {
							return
						}
						if extras.beforeAdd != nil {
							if err := extras.beforeAdd(); err != nil {
								ps.opErr = locale.T("setExtModelAddErr", "err", err.Error())
								st.publish(settingsDomainProviders)
								return
							}
						}
						magpieAddModelPin(st, ps, client, pin)
					})
				}

				btnAdd.Children(func() {
					if busy {
						LoadingIndicator(nil, "", IconSM)
						return
					}
					col := ThemeAccent()
					op := float32(1.0)
					if !canAdd {
						col = ThemeSecondaryText()
						op = 0.35
					}
					ui.Icon(IconPlus()).
						Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(col), style.Opacity(op))
				})
			}
		})
}
