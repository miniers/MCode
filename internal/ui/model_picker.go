package mcodeui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/apisource"
	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/locale"
)

// ModelPickerMode 决定模型选择组件的形态。
type ModelPickerMode int

const (
	// ModelPickerSimple 只选择单个 provider + model，并配置推理强度与快速模式。
	ModelPickerSimple ModelPickerMode = iota
	// ModelPickerSwarm 在单模型之上支持 Swarm 主导/执行配对、Swarm 开关与并发上限。
	ModelPickerSwarm
)

// ModelPickerSide 标识模型选择作用于哪一侧（主导 Lead 或执行 Bees）。
type ModelPickerSide int

const (
	ModelPickerSideLead ModelPickerSide = iota
	ModelPickerSideBees
)

// modelSideDisabledReason 返回某一侧在选择器内被禁用时的原因文案；未禁用返回空串。
func modelSideDisabledReason(overallDisabled bool, sideDisabled bool) string {
	if overallDisabled {
		return locale.T("cmpModelLockedRunning")
	}
	if sideDisabled {
		return locale.T("cmpModelLockedSaving")
	}
	return ""
}

// ModelSelection 是一次模型选择的完整结果，可直接序列化到配置或界面状态。
type ModelSelection struct {
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
	Fast     bool   `json:"fast,omitempty"`
}

// ModelPickerState 保存模型选择组件的展开状态，由调用方持有以便跨帧保持。
// State 为 nil 时组件按 KeyPrefix+ScopeKey 在包内维护状态。
type ModelPickerState struct {
	MenuOpen    bool            // 触发胶囊的 Popover 展开状态
	Tab         string          // Swarm 模式当前分段："lead"（默认）或 "bees"
	ListOpen    map[string]bool // 二级模型列表页展开状态，key 为 ScopeKey+"/"+side
	MaxBeesOpen bool            // 并发 Bee 上限下拉菜单展开状态
	PersonaOpen bool            // 人设子菜单展开状态
	TierEditing string          // 正在为其选择模型的档位 ID，空表示未编辑档位
	tiersOpen   bool            // 列表页档位区是否展开；默认折叠
	openCard    string          // 列表页当前展开的卡片；"" 表示全部收起；未设置时按默认
	openCardSet bool
	searchQuery string // 列表页搜索框内容，按名称筛选模型

	// pageDepth 是上一帧渲染的二级页深度（0 强度卡片、1 模型列表、2 更多模型），
	// pageDir 是最近一次换页的方向（1 进入、-1 返回）；两者共同驱动换页的滑入淡入动画。
	pageDepth int
	pageDir   float32

	// reopenAfterSwarm 记录「点了执行段、编排还在异步开启」：开关生效后要把弹层拉回来并停在执行侧，
	// 否则宿主重建造成的浮层关闭会被当成用户主动关闭，第一次点击看起来就是列表自己关掉了。
	reopenAfterSwarm bool
	reopenDeadline   time.Time

	revMu          sync.Mutex
	revCount       uint64
	bodySig        *ui.Signal[uint64]
	menuOpenSig    *ui.Signal[bool]
	maxBeesOpenSig *ui.Signal[bool]
	searchQuerySig *ui.Signal[string]
	hasLatestProps bool
	latestProps    ModelPickerProps
}

func (st *ModelPickerState) bodySignal() *ui.Signal[uint64] {
	if st == nil {
		return nil
	}
	if st.bodySig == nil {
		st.bodySig = ui.NewSignal(st.revCount)
	}
	return st.bodySig
}

func (st *ModelPickerState) bump() {
	if st == nil {
		return
	}
	st.revMu.Lock()
	st.revCount++
	n := st.revCount
	st.revMu.Unlock()
	if sig := st.bodySignal(); sig != nil {
		sig.Set(n)
	}
}

func (st *ModelPickerState) menuOpenSignal() *ui.Signal[bool] {
	if st == nil {
		return nil
	}
	if st.menuOpenSig == nil {
		st.menuOpenSig = ui.NewSignal(st.MenuOpen)
	}
	return st.menuOpenSig
}

func (st *ModelPickerState) setMenuOpen(open bool) {
	if st == nil {
		return
	}
	st.MenuOpen = open
	if sig := st.menuOpenSignal(); sig != nil {
		sig.Set(open)
	}
}

func (st *ModelPickerState) maxBeesOpenSignal() *ui.Signal[bool] {
	if st == nil {
		return nil
	}
	if st.maxBeesOpenSig == nil {
		st.maxBeesOpenSig = ui.NewSignal(st.MaxBeesOpen)
	}
	return st.maxBeesOpenSig
}

func (st *ModelPickerState) setMaxBeesOpen(open bool) {
	if st == nil {
		return
	}
	st.MaxBeesOpen = open
	if sig := st.maxBeesOpenSignal(); sig != nil {
		sig.Set(open)
	}
}

func (st *ModelPickerState) searchQuerySignal() *ui.Signal[string] {
	if st == nil {
		return nil
	}
	if st.searchQuerySig == nil {
		st.searchQuerySig = ui.NewSignal(st.searchQuery)
	}
	return st.searchQuerySig
}

func (st *ModelPickerState) setSearchQuery(q string) {
	if st == nil {
		return
	}
	st.searchQuery = q
	if sig := st.searchQuerySignal(); sig != nil && sig.Peek() != q {
		sig.Set(q)
	}
}

// Reset 清空全部选择器展开、分段与临时编辑状态。
func (st *ModelPickerState) Reset() {
	if st == nil {
		return
	}
	st.setMenuOpen(false)
	st.Tab = ""
	st.ListOpen = nil
	st.setMaxBeesOpen(false)
	st.PersonaOpen = false
	st.TierEditing = ""
	st.tiersOpen = false
	st.openCard = ""
	st.openCardSet = false
	st.setSearchQuery("")
	st.pageDepth = 0
	st.pageDir = 0
	st.reopenAfterSwarm = false
	st.reopenDeadline = time.Time{}
	st.bump()
}

// ModelPickerProps 定义模型选择组件的入参。
type ModelPickerProps struct {
	Mode      ModelPickerMode // 组件形态：Simple 或 Swarm
	KeyPrefix string          // 组件内控件 key 前缀，需在同一界面内唯一
	ScopeKey  string          // 展开状态与胶囊文案快照的键（会话 ID 或设置项 ID）
	State     *ModelPickerState

	Providers    []ProviderInfo // 可选 provider 范围
	MagpieFilter modelPickerMagpieFilter
	Selection    ModelSelection // 主导侧（Simple 模式即唯一一侧）的当前选择
	Bees         ModelSelection // Swarm 执行侧选择
	SwarmOn      bool
	HasMessages  bool
	Disabled     bool // 整体禁用（触发胶囊）
	LeadDisabled bool // 主导侧卡片的额外禁用（偏好写入中）
	BeesDisabled bool // 执行侧卡片的额外禁用（偏好写入中）

	Pins            []ModelPin      // 一级页精选模型；为空时直接展示按 provider 分组的全部模型
	ProviderEnabled map[string]bool // 各 provider 的启用状态（false 为已关闭）；列表页据此隐藏其模型，为空表示不过滤
	Pairs           []SwarmPair     // 已完成就绪检查的原始配对，展示在主导侧列表顶部
	PairID          string          // 会话选中的配对 ID，选定则优先高亮这一条
	MaxBees         int             // 并发 Bee 上限

	Tiers             []config.SwarmTier                  // Swarm Bee 档位列表
	TierOverrides     map[string]config.SwarmTierOverride // 会话级档位覆盖
	PairTierOverrides map[string]config.SwarmTierOverride // 当前配对的档位覆盖配置

	CapsuleLabel   string // 触发胶囊的主名称，不含推理强度
	NoEffortSignal bool   // 胶囊不显示推理强度信号格（跟随默认、未选模型时用）
	ListOnly       bool   // 没有强度可调：打开即是模型列表，没有卡片页与返回按钮
	HideBeeName    bool   // 窄宽度时子代理区只留图标、不显示短名
	Tooltip        string
	TriggerLabel   string // 触发按钮的无障碍名，同一界面有多个胶囊时用来区分；为空时使用“选择模型”
	Compact        bool   // 胶囊只显示供应商图标与箭头，完整文案放进提示，供浮动面板这类窄处使用
	Inline         bool   // 只渲染推理强度卡片（供设置页在自有弹层内复用），不渲染触发胶囊与 Popover
	NativeMenu     func(ui.Rect, float32, bool)

	QuotaUsed            func(providerID string) (float64, bool) // 读取 provider 配额用量（可选）
	OnPickModel          func(side ModelPickerSide, prov ProviderInfo, m ModelInfo)
	OnEffort             func(side ModelPickerSide, effort string)
	OnToggleFast         func(side ModelPickerSide)
	OnReset              func(side ModelPickerSide)
	OnFollowLead         func()
	OnToggleSwarm        func(on bool)
	OnApplyPair          func(pair SwarmPair)
	OnSetMaxBees         func(n int)
	OnSetTierOverride    func(tierID string, ov *config.SwarmTierOverride)
	OnResetTierOverrides func()
	// OnRefreshCatalog 请求重新拉取供应商目录；只有传了它，目录为空的供应商才画出“重新探测”按钮。
	OnRefreshCatalog func()
	// OnOpenList 用户进入模型列表页时调用，用于按需加载限额等数据。
	OnOpenList        func()
	OnOpen            func() // 打开模型浮层时调用（可选）
	Personas          []MagpiePersona
	Persona           string
	OnPersona         func(id string)
	CatalogRefreshing bool
	Invalidate        func()
}

type modelPickerMagpieFilter struct{}

func newModelPickerMagpieFilter(_ config.Config) modelPickerMagpieFilter {
	return modelPickerMagpieFilter{}
}

func filterModelPickerMagpie(providers []ProviderInfo, _ modelPickerMagpieFilter) []ProviderInfo {
	filtered := make([]ProviderInfo, 0, len(providers))
	for _, provider := range providers {
		if provider.ID == "mcode" {
			continue
		}
		filtered = append(filtered, provider)
	}
	return filtered
}

// modelPickerStates 保存调用方未持有状态时组件内部按 key 分配的状态。
var (
	modelPickerStatesMu sync.Mutex
	modelPickerStates   = make(map[string]*ModelPickerState)
)

// modelPickerStateFor 返回按 key 复用的组件状态。
func modelPickerStateFor(key string) *ModelPickerState {
	modelPickerStatesMu.Lock()
	defer modelPickerStatesMu.Unlock()
	st, ok := modelPickerStates[key]
	if !ok {
		st = &ModelPickerState{}
		modelPickerStates[key] = st
	}
	return st
}

// modelPickerSideKey 返回侧别在状态键中的名称。
func modelPickerSideKey(side ModelPickerSide) string {
	if side == ModelPickerSideBees {
		return "bees"
	}
	return "lead"
}

func (st *ModelPickerState) listOpen(scopeKey string, side ModelPickerSide) bool {
	if st == nil || st.ListOpen == nil {
		return false
	}
	return st.ListOpen[scopeKey+"/"+modelPickerSideKey(side)]
}

// setListOpen 设置指定侧别二级模型列表页的展开状态。
func (st *ModelPickerState) setListOpen(scopeKey string, side ModelPickerSide, open bool) {
	if st == nil {
		return
	}
	key := scopeKey + "/" + modelPickerSideKey(side)
	if open {
		if st.ListOpen == nil {
			st.ListOpen = make(map[string]bool)
		}
		st.ListOpen[key] = true
		return
	}
	delete(st.ListOpen, key)
}

// modelPickerInvalidate 请求调用方重绘。
func modelPickerInvalidate(p ModelPickerProps) {
	if p.Invalidate != nil {
		p.Invalidate()
	}
}

// 弹层展开期间冻结胶囊文案的包级快照（展开宽度锁定）。
// ui 框架不提供控件宽度测量，改为在弹层打开那一刻快照胶囊文案、关闭时清除，
// 让切换模型/配对后胶囊文字与宽度保持不变，避免弹层随之漂移。
var (
	modelCapsuleSnapMu    sync.Mutex
	modelCapsuleSnapshots = make(map[string]string)
)

func getModelCapsuleSnapshot(scopeKey string) (string, bool) {
	modelCapsuleSnapMu.Lock()
	defer modelCapsuleSnapMu.Unlock()
	label, ok := modelCapsuleSnapshots[scopeKey]
	return label, ok
}

func setModelCapsuleSnapshot(scopeKey, label string) {
	modelCapsuleSnapMu.Lock()
	defer modelCapsuleSnapMu.Unlock()
	modelCapsuleSnapshots[scopeKey] = label
}

func clearModelCapsuleSnapshot(scopeKey string) {
	modelCapsuleSnapMu.Lock()
	defer modelCapsuleSnapMu.Unlock()
	delete(modelCapsuleSnapshots, scopeKey)
	delete(modelCapsuleSnapshots, scopeKey+modelCapsuleBeeSnapshotSuffix)
}

// modelCapsuleBeeSnapshotSuffix 是子代理短名快照的键后缀：与主名称同开同关，保持胶囊宽度锁定。
const modelCapsuleBeeSnapshotSuffix = "/bee"

// modelCapsuleTwoLine 让编组胶囊改用双行布局：主代理在上、子代理在下；
// 改为 false 即整体退回单行。
const modelCapsuleTwoLine = true

// 双行模型胶囊的行高：上行放主模型名与品牌图标，下行放子代理名。
// 两行行高加 Space0 行距正好等于发送按钮的 ControlMD，胶囊不会把底栏撑高。
const (
	modelCapsuleLeadLineHeight = IconSM
	modelCapsuleLineGap        = Space0
)

// 模型列表里各 provider 分组的次要模型展开状态（key: ScopeKey+"/"+side+"/"+providerID）。
var (
	modelPanelProviderMoreMu sync.Mutex
	modelPanelProviderMore   = make(map[string]bool)
)

func isModelPanelProviderMoreOpen(scopeKey, side, providerID string) bool {
	modelPanelProviderMoreMu.Lock()
	defer modelPanelProviderMoreMu.Unlock()
	return modelPanelProviderMore[scopeKey+"/"+side+"/"+providerID]
}

func setModelPanelProviderMoreOpen(scopeKey, side, providerID string, open bool) {
	modelPanelProviderMoreMu.Lock()
	defer modelPanelProviderMoreMu.Unlock()
	if open {
		modelPanelProviderMore[scopeKey+"/"+side+"/"+providerID] = true
	} else {
		delete(modelPanelProviderMore, scopeKey+"/"+side+"/"+providerID)
	}
}

// 二级模型列表里各 provider 分组的折叠状态（key: ScopeKey+"/"+side+"/"+providerID）。
// 关闭弹层时不清除，折叠偏好保留到本次进程结束。
var (
	modelPanelProviderCollapsedMu sync.Mutex
	modelPanelProviderCollapsed   = make(map[string]bool)
)

func isModelPanelProviderCollapsed(scopeKey, side, providerID string) bool {
	modelPanelProviderCollapsedMu.Lock()
	defer modelPanelProviderCollapsedMu.Unlock()
	return modelPanelProviderCollapsed[scopeKey+"/"+side+"/"+providerID]
}

func setModelPanelProviderCollapsed(scopeKey, side, providerID string, collapsed bool) {
	modelPanelProviderCollapsedMu.Lock()
	defer modelPanelProviderCollapsedMu.Unlock()
	if collapsed {
		modelPanelProviderCollapsed[scopeKey+"/"+side+"/"+providerID] = true
	} else {
		delete(modelPanelProviderCollapsed, scopeKey+"/"+side+"/"+providerID)
	}
}

// modelPickerQueryMatch 判断模型是否命中列表页搜索词；查询为空时一律命中。
// 规则与设置页 filterProviderModels 一致：大小写不敏感，命中模型名、ID、说明、Agent 名称/ID
// 或模型行的实际显示名之一即可。
func modelPickerQueryMatch(prov ProviderInfo, m ModelInfo, query string) bool {
	trimmed := strings.TrimSpace(query)
	if trimmed == "" {
		return true
	}
	q := strings.ToLower(trimmed)
	for _, field := range []string{m.Name, m.ID, m.Detail, prov.Name, prov.ID, defaultModelRowDisplayName(prov, m)} {
		if field != "" && strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

// hasDefaultModel 判断模型列表中是否存在标记为默认的模型。
func hasDefaultModel(models []ModelInfo) bool {
	for _, m := range models {
		if m.IsDefault {
			return true
		}
	}
	return false
}

// currentModelDisplayName 计算模型胶囊上应当显示的名称。
// 继承默认时显示实际解析出的模型名，
// 解析不出模型名时显示“默认模型”；侧边栏徽章等“有指定非默认模型才展示”的场景也沿用该判定。
func currentModelDisplayName(providers []ProviderInfo, currentProvider, modelID string) string {
	name, _, _ := modelDisplayIdentity(providers, currentProvider, modelID)
	return name
}

// effectiveModelName 解析 provider 下实际生效的模型名：
// modelID 为空或为默认模型时取该 provider 的默认模型（无默认则取首个），解析不出时返回空串。
func effectiveModelName(providers []ProviderInfo, providerID, modelID string) string {
	prov, ok := findProviderInfo(providers, providerID)
	if !ok {
		return ""
	}
	var picked ModelInfo
	if modelID == "" {
		picked = resolveModelInfo(prov.Models, "")
	} else {
		for _, m := range prov.Models {
			if m.ID == modelID {
				picked = m
				break
			}
		}
		if picked.ID == "" {
			return ""
		}
		if picked.IsDefault {
			picked = resolveModelInfo(prov.Models, "")
		}
	}
	if picked.Name != "" {
		return picked.Name
	}
	return picked.ID
}

// modelDisplayIdentity 汇总模型身份：Name 为显示名（默认时为实际解析出的模型名），
// NameIsDefault 标记显示名是否表示“继承默认配置”，Provider 为 provider 显示名。
// 卡片标题与胶囊共用，保证两处文案一致。
func modelDisplayIdentity(providers []ProviderInfo, providerID, modelID string) (name string, nameIsDefault bool, provName string) {
	effective := effectiveModelName(providers, providerID, modelID)
	isDefault := strings.TrimSpace(modelID) == ""
	if !isDefault {
		for _, p := range providers {
			if p.ID != providerID {
				continue
			}
			for _, m := range p.Models {
				if m.ID == modelID && m.IsDefault {
					isDefault = true
				}
			}
		}
	}
	if isDefault {
		if effective != "" {
			return effective, true, modelProviderDisplayName(providers, providerID)
		}
		return locale.T("cmpModelDefault"), true, modelProviderDisplayName(providers, providerID)
	}
	if modelID != "" {
		if effective == "" {
			effective = modelID
		}
		return effective, false, modelProviderDisplayName(providers, providerID)
	}
	return locale.T("cmpModelDefault"), true, modelProviderDisplayName(providers, providerID)
}

// modelProviderDisplayName 返回 provider 的展示名：优先 ProviderInfo.Name，其次内置映射，最后原 ID。
func modelProviderDisplayName(providers []ProviderInfo, providerID string) string {
	if prov, ok := findProviderInfo(providers, providerID); ok && prov.Name != "" {
		return prov.Name
	}
	if strings.TrimSpace(providerID) == "" {
		return ""
	}
	return providerDisplayName(providerID)
}

// modelPickerDisplayName 返回模型选择组件使用的显示名：继承默认时显示实际解析出的模型名，否则显示真实模型名或 ID。
func modelPickerDisplayName(providers []ProviderInfo, providerID, modelID string) string {
	name, _, _ := modelDisplayIdentity(providers, providerID, modelID)
	return name
}

// modelCapsuleLabel 在模型名后追加推理强度，格式为空格分隔、首字母大写，
// 例如「Opus 5.5 Medium」；强度为空时不追加。
func modelCapsuleLabel(name, effort string) string {
	effort = strings.TrimSpace(effort)
	if effort == "" {
		return name
	}
	capEffort := modelEffortTitle(effort)
	if name == "" {
		return capEffort
	}
	return name + " " + capEffort
}

// modelEffortTitle 把推理强度档位转成标题格式：先转小写再归一化，首字母大写，
// xhigh/extra-high → Extra High；“HIGH”也得到 High。
func modelEffortTitle(effort string) string {
	effort = strings.ToLower(strings.TrimSpace(effort))
	switch effort {
	case "":
		return "Default"
	case "xhigh", "extra-high", "extra_high", "extra high":
		return "Extra High"
	}
	r := []rune(effort)
	return strings.ToUpper(string(r[0])) + string(r[1:])
}

// modelPickerModelInfo 解析指定 provider 下某个模型的元数据；未指定时回退默认模型或首个模型。
func modelPickerModelInfo(providers []ProviderInfo, providerID, modelID string) ModelInfo {
	prov, ok := findProviderInfo(providers, providerID)
	if !ok {
		if modelID == "" {
			return ModelInfo{}
		}
		return ModelInfo{ID: modelID, Name: modelID}
	}
	return resolveModelInfo(prov.Models, modelID)
}

// resolveModelPickerSelection 解析组件实际使用的模型选择：已指定模型时原样返回；
// 未指定时优先使用上次记录的模型（provider 与模型都仍可用），其次使用该 provider 模型列表的第一个。
// provider 也为空时同样优先采用上次记录的 provider。
// 渲染期只读内存缓存并在后台检查磁盘变更，避免每帧 os.Stat。
func resolveModelPickerSelection(providers []ProviderInfo, sel ModelSelection, onReload ...func()) ModelSelection {
	var reload func()
	if len(onReload) > 0 {
		reload = onReload[0]
	}
	last, hasLast := loadLastModelSelectionCached(reload)
	return resolveModelPickerSelectionWith(providers, sel, last, hasLast, nil)
}

// resolveModelPickerSelectionForProject 在 resolveModelPickerSelection 的基础上按项目恢复：
// 项目桶里有记录时以它作为「上次使用」，没有记录时退回全局记忆（行为与旧版完全一致）。
// 渲染期只读内存缓存并在后台检查磁盘变更，避免每帧 os.Stat。
func resolveModelPickerSelectionForProject(providers []ProviderInfo, sel ModelSelection, projectID string, pins []ModelPin, onReload ...func()) ModelSelection {
	var reload func()
	if len(onReload) > 0 {
		reload = onReload[0]
	}
	last, hasLast := lastSelectionForProjectCached(projectID, reload)
	return resolveModelPickerSelectionWith(providers, sel, last, hasLast, pins)
}

// lastSelectionForProject 返回某个项目上次使用的模型选择：项目桶优先，
// 项目桶里没有完整的 provider+model 时退回全局最近一次选择（非渲染路径用，允许同步检查磁盘）。
func lastSelectionForProject(projectID string) (ModelSelection, bool) {
	if proj, ok := loadProjectModelSelection(projectID); ok && proj.Provider != "" && proj.Model != "" {
		return ModelSelection{Provider: proj.Provider, Model: proj.Model, Effort: proj.Effort, Fast: proj.Fast}, true
	}
	return loadLastModelSelection()
}

// lastSelectionForProjectCached 供渲染路径只读获取项目上次使用的模型选择，并在后台异步检查磁盘变更。
func lastSelectionForProjectCached(projectID string, onReload func()) (ModelSelection, bool) {
	if proj, ok := loadProjectModelSelectionCached(projectID, onReload); ok && proj.Provider != "" && proj.Model != "" {
		return ModelSelection{Provider: proj.Provider, Model: proj.Model, Effort: proj.Effort, Fast: proj.Fast}, true
	}
	return loadLastModelSelectionCached(onReload)
}

// resolveModelPickerSelectionWith 是 resolveModelPickerSelection 的实现体：
// last/hasLast 是「上次使用」的快照，由调用方按项目或全局选取。
func resolveModelPickerSelectionWith(providers []ProviderInfo, sel ModelSelection, last ModelSelection, hasLast bool, pins []ModelPin) ModelSelection {
	if strings.TrimSpace(sel.Model) != "" {
		if strings.TrimSpace(sel.Provider) != "" {
			if prov, ok := findProviderInfo(providers, sel.Provider); ok {
				if m, found := findModelInfo(prov.Models, sel.Model); found {
					sel.Model = m.ID
				}
				return sel
			}
		}
		for _, prov := range providers {
			if m, found := findModelInfo(prov.Models, sel.Model); found {
				sel.Provider = prov.ID
				sel.Model = m.ID
				break
			}
		}
		return sel
	}
	if strings.TrimSpace(sel.Provider) == "" {
		if hasLast {
			sel.Provider = last.Provider
		} else if len(providers) > 0 {
			sel.Provider = providers[0].ID
		}
	}
	prov, ok := findProviderInfo(providers, sel.Provider)
	if !ok {
		return sel
	}
	if hasLast && last.Provider == sel.Provider {
		if modelUsable(prov, last.Model, pins) {
			sel.Model = last.Model
			return sel
		}
	}
	if len(prov.Models) > 0 {
		sel.Model = prov.Models[0].ID
	}
	return sel
}

// currentSwarmPair 在会话 Swarm 开启时按 Lead 与 Bees 配置匹配第一个配对模板。
// th.PairID 非空时优先认定这条配对（仍需与当前模型一致）。
func currentSwarmPair(pairs []SwarmPair, th Thread, leadProvider, leadModel string) (SwarmPair, bool) {
	return currentSwarmPairFor(pairs, th.PairID, leadProvider, leadModel, th.BeesProvider, th.BeesModel)
}

// currentSwarmPairFor 先按会话选中的配对 ID 认定，再回退到按配置推断：
// 选中的配对存在且仍与当前 Lead 和 Bees 的 provider/model 一致时用它，
// 否则按当前配置推断。推断分两轮扫描：第一轮只取 LeadModel 非空且完全一致的配对，
// 第二轮才接受 LeadModel 为空的通配配对，同一轮内按列表顺序取第一条（与后端 MatchPair 一致）。
func currentSwarmPairFor(pairs []SwarmPair, pairID, leadProvider, leadModel, beesProvider, beesModel string) (SwarmPair, bool) {
	if pairID != "" {
		for _, p := range pairs {
			// 模型已经被换掉时这条配对不再代表当前会话，回退到按模型推断。
			if p.ID == pairID && swarmPairMatches(p, leadProvider, leadModel, beesProvider, beesModel) {
				return p, true
			}
		}
	}
	for pass := 0; pass < 2; pass++ {
		for _, p := range pairs {
			if pass == 0 {
				if p.LeadModel == "" {
					continue
				}
			} else if p.LeadModel != "" {
				continue
			}
			if swarmPairMatches(p, leadProvider, leadModel, beesProvider, beesModel) {
				return p, true
			}
		}
	}
	return SwarmPair{}, false
}

// swarmPairMatches 判断单条配对是否与当前 Lead 与 Bees 的 provider/model 一致。
// Bees 为空视作跟随 Lead；配对 WorkerProvider 为空时回退 LeadProvider（swarmWorkerProvider 语义），
// WorkerModel 为空时跟随配对 LeadModel。配对一侧的 LeadModel 为空视为通配：只要求 LeadProvider 相等，
// Worker 的比较同样回落到这条通配规则（模型为空即不再比较）。
func swarmPairMatches(p SwarmPair, leadProvider, leadModel, beesProvider, beesModel string) bool {
	if p.LeadProvider != leadProvider {
		return false
	}
	if p.LeadModel != "" && p.LeadModel != leadModel {
		return false
	}
	if beesProvider == "" {
		beesProvider = leadProvider
	}
	if beesModel == "" {
		beesModel = leadModel
	}
	if swarmWorkerProvider(p) != beesProvider {
		return false
	}
	workerModel := p.WorkerModel
	if workerModel == "" {
		workerModel = p.LeadModel
	}
	return workerModel == "" || workerModel == beesModel
}

// readySwarmPairs 过滤出在当前提供方目录中两侧都能解析的配对模板：
// Lead 与 Worker 的 provider 都存在，且各自指定的模型在该 provider 的模型列表中存在；
// 模型为空表示不指定，不做校验。
func readySwarmPairs(cfg config.Config, pairs []SwarmPair, providers []ProviderInfo, pins []ModelPin) []SwarmPair {
	var out []SwarmPair
	for _, p := range pairs {
		leadProvider, leadModel, leadMapped := apisource.NormalizeBeeModel(cfg, nil, p.LeadProvider, p.LeadModel)
		if p.LeadProvider == "mcode" {
			if _, ok := findProviderInfo(providers, p.LeadProvider); !ok || !leadMapped {
				continue
			}
		}
		leadProv, ok := findProviderInfo(providers, leadProvider)
		if !ok || (!modelUsable(leadProv, leadModel, pins) && !providerHasPinnedModel(p.LeadProvider, p.LeadModel, pins)) {
			continue
		}
		originalWorkerProvider, originalWorkerModel := swarmWorkerProvider(p), p.WorkerModel
		if originalWorkerModel == "" {
			originalWorkerModel = p.LeadModel
		}
		workerProvider, workerModel, workerMapped := apisource.NormalizeBeeModel(cfg, nil, originalWorkerProvider, originalWorkerModel)
		if originalWorkerProvider == "mcode" && !workerMapped {
			continue
		}
		workerProv, ok := findProviderInfo(providers, workerProvider)
		if !ok || (!modelUsable(workerProv, workerModel, pins) && !providerHasPinnedModel(originalWorkerProvider, originalWorkerModel, pins)) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// providerHasPlaceholderCatalog 判断 provider 目录是否为空或仅有占位模型。
func providerHasPlaceholderCatalog(prov ProviderInfo) bool {
	if len(prov.Models) == 0 {
		return true
	}
	return len(prov.Models) == 1 && prov.Models[0].ID == "default"
}

// providerHasModel 判断 provider 的模型目录中是否存在指定模型；modelID 为空视为通过。
// 目录为空、仅有占位行，或属于 CLI 动态目录的 provider 放行任意非空模型名（对齐后端 IsValidModel）。
func providerHasModel(prov ProviderInfo, modelID string) bool {
	if modelID == "" {
		return true
	}
	for _, m := range prov.Models {
		if m.ID == modelID {
			return true
		}
	}
	if providerHasPlaceholderCatalog(prov) || harness.IsCLICatalogProvider(prov.ID) {
		return true
	}
	return false
}

// providerHasPinnedModel 判断模型是否在用户固定的模型列表里（跨目录的自定义模型 ID）。
func providerHasPinnedModel(provider, modelID string, pins []ModelPin) bool {
	for _, pin := range pins {
		if pin.Provider == provider && pin.ModelID == modelID {
			return true
		}
	}
	return false
}

// modelUsable 在目录校验之外放行已固定的模型，避免恢复记忆时把自定义模型换成目录首项。
func modelUsable(prov ProviderInfo, modelID string, pins []ModelPin) bool {
	return providerHasModel(prov, modelID) || providerHasPinnedModel(prov.ID, modelID, pins)
}

// swarmPairModelLabel 返回配对一侧模型的显示名；modelID 为空时返回 fallback。
func swarmPairModelLabel(providers []ProviderInfo, providerID, modelID, fallback string) string {
	if modelID == "" {
		return fallback
	}
	for _, p := range providers {
		if p.ID == providerID {
			for _, m := range p.Models {
				if m.ID == modelID {
					if m.Name != "" {
						return m.Name
					}
					return m.ID
				}
			}
		}
	}
	return modelID
}

// swarmPairModelShortLabel 与 swarmPairModelLabel 规则相同，但返回胶囊用的模型短名。
func swarmPairModelShortLabel(providers []ProviderInfo, providerID, modelID, fallback string) string {
	if modelID == "" {
		return fallback
	}
	return modelShortDisplayName(providers, providerID, modelID)
}

// swarmPairTooltip 生成配对胶囊的悬停提示：「名称 · 强度 · Lead 模型 + Bee 模型」。
func swarmPairTooltip(p SwarmPair, effort string, providers []ProviderInfo) string {
	name := p.Name
	if name == "" {
		name = locale.T("cmpSwarmPair")
	}
	parts := []string{name}
	if label := effortLabel(effort); label != "" {
		parts = append(parts, label)
	}
	lead := swarmPairModelLabel(providers, p.LeadProvider, p.LeadModel, locale.T("cmpAnyModel"))
	worker := swarmPairModelLabel(providers, swarmWorkerProvider(p), p.WorkerModel, locale.T("cmpFollowLeadFull"))
	parts = append(parts, lead+" + "+worker)
	return strings.Join(parts, " · ")
}

// trimModelIDPrefix 去掉模型 id 的第一段（`<provider>/`），没有可去掉的前缀时原样返回。
// 只用于匹配兜底：pi 这类 CLI 的模型 id 自带斜杠（`jp/group/x`），会话里存下的可能是
// 去掉 provider 前缀的裸 id，而目录里是带前缀的完整 id。
func trimModelIDPrefix(modelID string) string {
	if index := strings.IndexByte(modelID, '/'); index > 0 && index < len(modelID)-1 {
		return modelID[index+1:]
	}
	return modelID
}

// findModelInfo 在模型列表里查模型：先精确匹配完整 id，再认“带 / 不带 provider 前缀”的
// 另一种形状（两种形状指同一个模型，不跨 provider 比较）。查不到时返回 false。
func findModelInfo(models []ModelInfo, modelID string) (ModelInfo, bool) {
	wanted := strings.TrimSpace(modelID)
	if wanted == "" {
		return ModelInfo{}, false
	}
	for _, m := range models {
		if m.ID == wanted {
			return m, true
		}
	}
	trimmed := trimModelIDPrefix(wanted)
	for _, m := range models {
		if m.ID == trimmed || trimModelIDPrefix(m.ID) == wanted || trimModelIDPrefix(m.ID) == trimmed {
			return m, true
		}
	}
	return ModelInfo{}, false
}

// modelMatches 判断列表中第 mIdx 个模型是否对应已选模型 ID（为空时取默认模型，没有默认则取第一个）。
func modelMatches(models []ModelInfo, selected string, mIdx int, m ModelInfo) bool {
	if _, ok := findModelInfo([]ModelInfo{m}, selected); ok {
		return true
	}
	return (selected == "" && m.IsDefault) ||
		(selected == "" && !hasDefaultModel(models) && mIdx == 0)
}

// resolveModelInfo 在模型列表中查找指定 ID 的模型；找不到时优先回退至默认模型，再找不到返回首个模型。
func resolveModelInfo(models []ModelInfo, modelID string) ModelInfo {
	if modelID != "" {
		if m, ok := findModelInfo(models, modelID); ok {
			return m
		}
		return ModelInfo{ID: modelID, Name: modelID}
	}
	if len(models) == 0 {
		return ModelInfo{}
	}
	for _, m := range models {
		if m.IsDefault {
			return m
		}
	}
	return models[0]
}

// modelPickerPinnedEntry 是一级页展示的精选模型条目。
type modelPickerPinnedEntry struct {
	Provider ProviderInfo
	Model    ModelInfo
}

// modelPickerPinnedEntries 把设置中固定的模型解析为当前可用的条目。
func modelPickerPinnedEntries(pins []ModelPin, providers []ProviderInfo) []modelPickerPinnedEntry {
	seen := make(map[string]bool)
	var list []modelPickerPinnedEntry
	for _, pin := range pins {
		prov, ok := findProviderInfo(providers, pin.Provider)
		if !ok {
			continue
		}
		var m ModelInfo
		for _, model := range prov.Models {
			if model.ID == pin.ModelID && model.ID != "" {
				m = model
				break
			}
		}
		if m.ID == "" {
			continue
		}
		key := prov.ID + "/" + m.ID
		if seen[key] {
			continue
		}
		seen[key] = true
		list = append(list, modelPickerPinnedEntry{Provider: prov, Model: m})
	}
	return list
}

// modelPickerDisabledProviders 把启用状态表转成 filterPinsByEnabledProviders /
// filterProvidersByEnabled 使用的过滤表：只保留已关闭、且不在 keep 中的 provider（值为 false）。
// keep 传入当前正在使用的 provider，保证已有会话仍能看到自己的模型。
func modelPickerDisabledProviders(p ModelPickerProps, keep ...string) map[string]bool {
	if len(p.ProviderEnabled) == 0 {
		return nil
	}
	disabled := make(map[string]bool)
	for id, on := range p.ProviderEnabled {
		if on || id == "" {
			continue
		}
		inUse := false
		for _, k := range keep {
			if k != "" && k == id {
				inUse = true
				break
			}
		}
		if !inUse {
			disabled[id] = false
		}
	}
	return disabled
}

// modelPickerSide 汇总某一侧渲染所需的 provider 与模型信息。
type modelPickerSide struct {
	Side        ModelPickerSide
	Provider    ProviderInfo
	Model       ModelInfo
	Selection   ModelSelection
	FollowsLead bool // 执行侧未指定 provider/model，跟随主导
}

// modelPickerSideInfo 解析指定侧别的 provider 与模型；执行侧未指定时跟随主导。
func modelPickerSideInfo(p ModelPickerProps, side ModelPickerSide) modelPickerSide {
	lead := p.Selection
	sel := lead
	followsLead := false
	if side == ModelPickerSideBees {
		sel = p.Bees
		if sel.Provider == "" && sel.Model == "" {
			followsLead = true
			sel.Provider = lead.Provider
			sel.Model = lead.Model
		}
	}
	if strings.TrimSpace(sel.Provider) == "" && strings.TrimSpace(sel.Model) != "" {
		for _, prov := range p.Providers {
			if _, ok := findModelInfo(prov.Models, sel.Model); ok {
				sel.Provider = prov.ID
				break
			}
		}
	}
	prov, ok := findProviderInfo(p.Providers, sel.Provider)
	if !ok {
		prov = ProviderInfo{ID: sel.Provider}
	}
	return modelPickerSide{
		Side:        side,
		Provider:    prov,
		Model:       resolveModelInfo(prov.Models, sel.Model),
		Selection:   sel,
		FollowsLead: followsLead,
	}
}

// modelPickerModelTitle 返回某一侧的模型名，继承默认时显示实际解析出的模型名。
// name 为空时退回 provName。
func modelPickerModelTitle(providers []ProviderInfo, s modelPickerSide) string {
	name, _, provName := modelDisplayIdentity(providers, s.Selection.Provider, s.Selection.Model)
	if name == "" {
		return provName
	}
	return name
}

// modelPickerSideCaption 返回档位标题下方的模型说明行（模型名）：
// 主导侧返回主导模型名；执行侧跟随主导时注明跟随关系，否则返回执行模型名。
func modelPickerSideCaption(p ModelPickerProps, side ModelPickerSide) string {
	lead := modelPickerSideInfo(p, ModelPickerSideLead)
	bees := modelPickerSideInfo(p, ModelPickerSideBees)
	leadTitle := modelPickerModelTitle(p.Providers, lead)
	beesTitle := modelPickerModelTitle(p.Providers, bees)

	if side == ModelPickerSideBees {
		if bees.FollowsLead {
			return locale.T("cmpFollowLeadWithTitle", "lead", leadTitle)
		}
		return beesTitle
	}
	return leadTitle
}

// renderModelPicker 渲染公共模型选择组件。
// Swarm 模式提供主导/执行两侧的模型、推理强度、快速模式、配对模板与并发上限（即 Composer 的完整功能）；
// Simple 模式只提供单侧 provider + model、推理强度与快速模式。
func renderModelPicker(p ModelPickerProps) {
	renderModelPickerWithProps(p, nil)
}

// renderModelPickerReactive 使用 propsMemo 响应式更新公共模型选择组件，保持外层容器与弹层挂载不重建。
func renderModelPickerReactive(initP ModelPickerProps, propsMemo *ui.Memo[ModelPickerProps]) {
	renderModelPickerWithProps(initP, propsMemo)
}

func modelPickerDisplayMetrics(p ModelPickerProps, state *ModelPickerState) (lead modelPickerSide, bees modelPickerSide, showBee bool, twoLine bool, leadBrand string, beeBrand string, capsuleLabel string, beeLabel string) {
	lead = modelPickerSideInfo(p, ModelPickerSideLead)
	bees = modelPickerSideInfo(p, ModelPickerSideBees)
	paired := p.Mode == ModelPickerSwarm && p.SwarmOn && !bees.FollowsLead
	showBee = paired && (providerIconKey(lead.Selection.Provider) != providerIconKey(bees.Selection.Provider) || lead.Selection.Model != bees.Selection.Model)
	twoLine = modelCapsuleTwoLine && showBee && !p.Compact && !p.HideBeeName
	leadBrand = modelBrandForModel(p.Providers, lead.Selection.Provider, lead.Selection.Model)
	beeBrand = modelBrandForModel(p.Providers, bees.Selection.Provider, bees.Selection.Model)
	beeLabel = modelShortDisplayName(p.Providers, bees.Selection.Provider, bees.Selection.Model)
	capsuleLabel = p.CapsuleLabel
	if state != nil && state.MenuOpen {
		if snap, ok := getModelCapsuleSnapshot(p.ScopeKey); ok {
			capsuleLabel = snap
		}
		if snap, ok := getModelCapsuleSnapshot(p.ScopeKey + modelCapsuleBeeSnapshotSuffix); ok {
			beeLabel = snap
		}
	}
	return
}

func renderModelPickerWithProps(initP ModelPickerProps, propsMemo *ui.Memo[ModelPickerProps]) {
	c := ui.Current()
	p := initP
	if propsMemo != nil {
		p = propsMemo.Peek()
	}
	state := p.State
	if state == nil {
		state = modelPickerStateFor(p.KeyPrefix + p.ScopeKey)
	}
	if p.Inline {
		renderModelPickerCard(p, state, ModelPickerSideLead)
		return
	}
	liveProps := func() ModelPickerProps {
		if propsMemo != nil {
			return propsMemo.Get()
		}
		return p
	}
	livePropsPeek := func() ModelPickerProps {
		if propsMemo != nil {
			return propsMemo.Peek()
		}
		return p
	}
	// 同步外部直接改写的字段到信号，并保存最新 props 供独立浮窗内刷新。
	hadLatestProps := state.hasLatestProps
	state.latestProps = p
	state.hasLatestProps = true
	// 点执行段会异步开启编排：开关生效前宿主已重建，浮层那次关闭会被当成用户主动关掉面板。
	// 开关一到就把弹层拉回来并停在执行侧，这一次点击才算真正落在「子代理」上。
	if state.reopenAfterSwarm && p.SwarmOn && time.Now().Before(state.reopenDeadline) {
		state.reopenAfterSwarm = false
		state.MenuOpen = true
		state.Tab = "bees"
	}
	menuOpen := state.menuOpenSignal()
	maxBeesOpen := state.maxBeesOpenSignal()
	searchQuery := state.searchQuerySignal()
	if hadLatestProps || menuOpen.Peek() != state.MenuOpen || maxBeesOpen.Peek() != state.MaxBeesOpen || searchQuery.Peek() != state.searchQuery {
		c.Post(func() {
			if menuOpen.Peek() != state.MenuOpen {
				menuOpen.Set(state.MenuOpen)
			}
			if maxBeesOpen.Peek() != state.MaxBeesOpen {
				maxBeesOpen.Set(state.MaxBeesOpen)
			}
			if searchQuery.Peek() != state.searchQuery {
				searchQuery.Set(state.searchQuery)
			}
			state.bump()
		})
	}

	syncOpenState := func(curP ModelPickerProps, on bool) {
		_, _, _, _, _, _, _, curBeeLabel := modelPickerDisplayMetrics(curP, state)
		state.MenuOpen = on
		if on {
			setModelCapsuleSnapshot(curP.ScopeKey, curP.CapsuleLabel)
			setModelCapsuleSnapshot(curP.ScopeKey+modelCapsuleBeeSnapshotSuffix, curBeeLabel)
			return
		}
		clearModelCapsuleSnapshot(curP.ScopeKey)
		state.PersonaOpen = false
		state.TierEditing = ""
		state.Tab = ""
		state.setListOpen(curP.ScopeKey, ModelPickerSideLead, false)
		state.setListOpen(curP.ScopeKey, ModelPickerSideBees, false)
		// 关闭时把换页动画状态归零：下次打开直接显示强度卡片，不再补播上一轮的换页动效。
		state.pageDepth = 0
		state.pageDir = 0
	}
	syncOpenState(p, state.MenuOpen)
	watchChange(menuOpen.Get, func(on, _ bool) {
		syncOpenState(livePropsPeek(), on)
	})
	if propsMemo != nil {
		var propsVer uint64
		watchChange(func() uint64 {
			_ = propsMemo.Get()
			propsVer++
			return propsVer
		}, func(_, _ uint64) {
			cur := propsMemo.Peek()
			state.latestProps = cur
			state.hasLatestProps = true
			if state.reopenAfterSwarm && cur.SwarmOn && time.Now().Before(state.reopenDeadline) {
				state.reopenAfterSwarm = false
				state.Tab = "bees"
				state.setMenuOpen(true)
			}
			state.bump()
		})
	}

	// 触发按钮的无障碍名：调用方传了 TriggerLabel 就原样使用（如“选择主导模型”），
	// 否则固定为“选择模型”；不再拼接模型名或强度，胶囊上的可见文案由内部 Text 呈现。
	triggerLabelFor := func(curP ModelPickerProps) string {
		if curP.TriggerLabel != "" {
			return curP.TriggerLabel
		}
		return locale.T("cmpSelectModel")
	}

	renderSelectorRow := func() {
		ui.Row().Key(p.KeyPrefix + "model-selector-row").Style(style.Align(style.Center)).Children(func() {
			triggerHover := ui.NewSignal(false)
			tipFor := func(curP ModelPickerProps) string {
				if curP.Disabled {
					return locale.T("cmpModelLockedRunning")
				}
				return curP.Tooltip
			}
			trigger := ui.ButtonBase().Key(p.KeyPrefix + "model-trigger")
			if propsMemo != nil {
				trigger = trigger.
					Label(func() string { return triggerLabelFor(liveProps()) }).
					Disabled(func() bool { return liveProps().Disabled }).
					Tooltip(func() string { return tipFor(liveProps()) })
			} else {
				trigger = trigger.
					Label(triggerLabelFor(p)).
					Disabled(p.Disabled).
					Tooltip(tipFor(p))
			}
			trigger = trigger.
				Style(style.Dynamic(func() style.Attr {
					curP := liveProps()
					_, _, _, twoLine, _, _, _, _ := modelPickerDisplayMetrics(curP, state)
					triggerPadY := Space1
					if twoLine {
						triggerPadY = 0
					}
					st := style.Of(style.Padding(triggerPadY, Space3), style.Radius(RadiusXL))
					if curP.KeyPrefix != "composer-" {
						st = style.Of(st, style.Margin(0, Space2, 0, 0))
					}
					st = style.Of(st, composerHoverBgStyle(menuOpen.Get(), false))
					if !curP.Disabled {
						st = style.Of(st, composerPressStyle(true))
					}
					return st
				})).
				OnHover(func(in bool) { triggerHover.Set(in) })

			trigger.OnClick(func() {
				curP := livePropsPeek()
				_, _, _, _, _, _, _, beeLabel := modelPickerDisplayMetrics(curP, state)
				on := togglePopoverOpen(menuOpen)
				state.MenuOpen = on
				// 用户自己动手开关弹层：此前的「等编排生效再拉回弹层」意图作废。
				state.reopenAfterSwarm = false
				state.reopenDeadline = time.Time{}
				if on {
					// 打开那一刻快照胶囊文案（展开宽度锁定），子代理短名同开同关。
					setModelCapsuleSnapshot(curP.ScopeKey, curP.CapsuleLabel)
					setModelCapsuleSnapshot(curP.ScopeKey+modelCapsuleBeeSnapshotSuffix, beeLabel)
					state.PersonaOpen = false
					state.setListOpen(curP.ScopeKey, ModelPickerSideLead, false)
					state.setListOpen(curP.ScopeKey, ModelPickerSideBees, false)
					state.TierEditing = ""
					state.Tab = ""
					if curP.OnOpen != nil {
						curP.OnOpen()
					}
				} else {
					syncOpenState(curP, false)
				}
				state.bump()
				modelPickerInvalidate(curP)
			})

			// 单行布局：未启用双行时原样保留旧的单行渲染。
			renderSingleLine := func(curP ModelPickerProps, lead, bees modelPickerSide, showBee bool, leadBrand, beeBrand, capsuleLabel, beeLabel string) {
				ui.Row().Key(curP.KeyPrefix+"model-trigger-content").
					Style(style.Gap(Space1), style.Align(style.Center)).
					Children(func() {
						renderModelBrandIcon(lead.Selection.Provider, leadBrand, 14)
						if !curP.Compact {
							ui.Text(capsuleLabel).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(FontSizeCapsuleText)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(140))
								}))
						}
						if !curP.Compact && !curP.NoEffortSignal {
							renderEffortSignal(curP.KeyPrefix+"model-effort-signal", EffortSliderCardProps{
								Efforts:        lead.Model.Efforts,
								Current:        lead.Selection.Effort,
								DefaultEffort:  lead.Model.DefaultEffort,
								SupportsFast:   lead.Model.SupportsFast,
								FastMode:       lead.Selection.Fast,
								ProviderID:     lead.Selection.Provider,
								BrandID:        leadBrand,
								PairProviderID: bees.Selection.Provider,
								PairBrandID:    beeBrand,
								Paired:         showBee,
							})
						}
						if lead.Model.SupportsFast && lead.Selection.Fast {
							ui.Icon(IconByName("zap")).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(modelPickerFastBoltSize), style.Height(modelPickerFastBoltSize), style.TextColor(ThemeWarning()))
							}))
						}
						if showBee {
							ui.Text("·").
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText().Alpha(0.5)))
								}))
							ui.Box().Key(curP.KeyPrefix + "model-bee-icon").
								Style(style.Dynamic(func() style.Attr {
									alpha := float32(0.7)
									if triggerHover.Get() || menuOpen.Get() {
										alpha = 1
									}
									return style.Of(style.Width(modelPickerSmallBrandSize), style.Height(modelPickerSmallBrandSize), style.Align(style.Center), style.Justify(style.Center), style.Opacity(alpha))
								})).
								Children(func() {
									renderModelBrandIcon(bees.Selection.Provider, beeBrand, modelPickerSmallBrandSize)
								})
							if !curP.Compact && !curP.HideBeeName {
								ui.Text(beeLabel).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(FontSizeProjectName)), style.TextColor(ThemeSecondaryText().Alpha(0.75)), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(110))
									}))
							}
						}
						ui.Icon(IconChevronDown()).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(modelPickerMiniChevronSize), style.Height(modelPickerMiniChevronSize), style.TextColor(ThemeSecondaryText()))
							}))
					})
			}

			// 双行布局：上行主代理，下行子代理；两行的图标盒左对齐。
			renderTwoLine := func(curP ModelPickerProps, lead, bees modelPickerSide, showBee bool, leadBrand, beeBrand, capsuleLabel, beeLabel string) {
				ui.Row().Key(curP.KeyPrefix+"model-trigger-content").
					Style(style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						ui.Column().Key(curP.KeyPrefix+"model-trigger-lines").
							Style(style.Gap(modelCapsuleLineGap), style.Align(style.Start)).
							Children(func() {
								// 两行都用固定行高：单行文字的测量高度不受 LineHeight 影响，固定行高才能压住总高。
								ui.Row().Key(curP.KeyPrefix+"model-trigger-lead-line").
									Style(style.Height(modelCapsuleLeadLineHeight), style.Gap(Space1), style.Align(style.Center)).
									Children(func() {
										renderModelBrandIcon(lead.Selection.Provider, leadBrand, 13)
										ui.Text(capsuleLabel).
											Style(style.Dynamic(func() style.Attr {
												return style.Of(style.FontSize(uiFont(FontSizeCapsuleText)), style.FontWeight(500), style.TextColor(ThemePrimaryText().Alpha(0.9)), style.LineHeight(1), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(150))
											}))
										if !curP.NoEffortSignal {
											renderEffortSignal(curP.KeyPrefix+"model-effort-signal", EffortSliderCardProps{
												Efforts:        lead.Model.Efforts,
												Current:        lead.Selection.Effort,
												DefaultEffort:  lead.Model.DefaultEffort,
												SupportsFast:   lead.Model.SupportsFast,
												FastMode:       lead.Selection.Fast,
												ProviderID:     lead.Selection.Provider,
												BrandID:        leadBrand,
												PairProviderID: bees.Selection.Provider,
												PairBrandID:    beeBrand,
												Paired:         showBee,
											})
										}
										if lead.Model.SupportsFast && lead.Selection.Fast {
											ui.Icon(IconByName("zap")).Style(style.Dynamic(func() style.Attr {
												return style.Of(style.Width(modelPickerFastBoltSize), style.Height(modelPickerFastBoltSize), style.TextColor(ThemeWarning()))
											}))
										}
									})
								ui.Row().Key(curP.KeyPrefix+"model-trigger-bee-line").
									Style(style.Height(modelPickerBeeLineHeight), style.Gap(Space1), style.Align(style.Center)).
									Children(func() {
										// 盒子宽 13，与上一行的主代理图标左对齐。
										ui.Box().Key(curP.KeyPrefix + "model-bee-icon").
											Style(style.Dynamic(func() style.Attr {
												alpha := float32(0.7)
												if triggerHover.Get() || menuOpen.Get() {
													alpha = 1
												}
												return style.Of(style.Width(modelPickerSmallBrandSize), style.Height(modelPickerMiniChevronSize), style.Align(style.Center), style.Justify(style.Center), style.Opacity(alpha))
											})).
											Children(func() {
												renderModelBrandIcon(bees.Selection.Provider, beeBrand, modelPickerMiniChevronSize)
											})
										ui.Text(beeLabel).
											Style(style.Dynamic(func() style.Attr {
												return style.Of(style.FontSize(uiFont(FontSizeProjectName)), style.TextColor(ThemeSecondaryText().Alpha(0.75)), style.LineHeight(1), style.SingleLine(true), style.Ellipsis("…"), style.MaxWidth(150))
											}))
									})
							})
						ui.Icon(IconChevronDown()).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Width(modelPickerMiniChevronSize), style.Height(modelPickerMiniChevronSize), style.TextColor(ThemeSecondaryText()))
							}))
					})
			}

			trigger.Children(func() {
				if propsMemo == nil {
					lead, bees, showBee, twoLine, leadBrand, beeBrand, capsuleLabel, beeLabel := modelPickerDisplayMetrics(p, state)
					if twoLine {
						renderTwoLine(p, lead, bees, showBee, leadBrand, beeBrand, capsuleLabel, beeLabel)
						return
					}
					renderSingleLine(p, lead, bees, showBee, leadBrand, beeBrand, capsuleLabel, beeLabel)
					return
				}
				ui.Dynamic(func() {
					curP := liveProps()
					state.bodySignal().Get()
					_ = menuOpen.Get()
					ui.Untrack(func() struct{} {
						lead, bees, showBee, twoLine, leadBrand, beeBrand, capsuleLabel, beeLabel := modelPickerDisplayMetrics(curP, state)
						// 无 key 包装行隔离同一父节点下的新旧交替，避免重建时重复 key。
						ui.Row().Style(style.Align(style.Center)).Children(func() {
							if twoLine {
								renderTwoLine(curP, lead, bees, showBee, leadBrand, beeBrand, capsuleLabel, beeLabel)
								return
							}
							renderSingleLine(curP, lead, bees, showBee, leadBrand, beeBrand, capsuleLabel, beeLabel)
						})
						return struct{}{}
					})
				})
			})

			// 面板锚点：始终按触发胶囊的 Bounds 定位——面板水平居中于胶囊，PopoverBase 路径下箭头对准胶囊中心
			// （见下方 DrawOver：用胶囊中心的绝对 x 减去面板左边缘得到偏移，再限制在圆角内）。
			// 读不到 Bounds 时 PopoverBase 自身的居中兜底会让箭头保持正中。
			anchor := trigger

			if p.NativeMenu != nil {
				p.NativeMenu(anchor.Bounds(), c.Zoom(), state.MenuOpen)
				return
			}
			if flyoutHostWindow(c) != nil {
				hostSize := c.Size()
				panelBg := modelPickerPanelBg()
				appFlyoutPopover(p.KeyPrefix+"model-popover", anchor, menuOpen, nil, appFlyoutProps{
					Width:         modelPickerPanelWidth,
					MaxHeight:     int(modelPickerPanelMaxHeight),
					Placement:     mygo.PlacementTop,
					Background:    &panelBg,
					RiseY:         Space4,
					DisableScroll: true,
				}, func() {
					renderModelPickerMenuBodyWithProps(p, state, propsMemo).
						Style(style.MaxHeight(func() float32 { return min(modelPickerPanelMaxHeight, hostSize.Get().Height) }))
				})
				return
			}
			ui.PopoverBase(anchor, menuOpen, func(panel ui.Element) {
				holdPopoverShortcuts(panel)
				panel.Key(p.KeyPrefix + "model-popover")
				panelBg := modelPickerPanelBg()
				borderColor := ThemeBorder()
				// DrawOver 可能在只重绘的 pass 执行，那时旧 Element 已过期：构建期先读出锚点位置。
				anchorBounds := anchor.Bounds()
				// 面板阴影使用 ElevDialog。
				panel.Style(
					style.Radius(modelPickerPanelRadius),
					style.Background(panelBg),
					style.BorderWidth(1),
					style.BorderColor(borderColor),
					elevationShadowAttr(ElevDialog), motionPopover(Space4),
				).
					DrawOver(func(painter *ui.Painter, r ui.Rect) {
						// 底部箭头指向锚点（模型胶囊）的水平中心：用锚点 Bounds 的中心与面板左边缘的差值
						// 算出偏移，并限制在面板圆角区域之内，避免箭头压到圆角上。
						tipOffset := r.W / 2
						if anchorBounds.W > 0 {
							tipOffset = anchorBounds.X + anchorBounds.W/2 - r.X
						}
						// 面板圆角 22、箭头半宽 7，再留 4 的安全边距：箭头尖端始终落在圆角之外。
						const arrowInset = float32(33)
						if r.W > arrowInset*2 {
							tipOffset = min(max(tipOffset, arrowInset), r.W-arrowInset)
						}
						tipX := r.X + tipOffset
						baseY := r.Y + r.H
						var arrow ui.Path
						arrow.MoveTo(tipX-7, baseY-1)
						arrow.LineTo(tipX, baseY+6)
						arrow.LineTo(tipX+7, baseY-1)
						arrow.Close()
						painter.FillPath(&arrow, panelBg)

						var stroke ui.Path
						stroke.MoveTo(tipX-7, baseY-1)
						stroke.LineTo(tipX, baseY+6)
						stroke.LineTo(tipX+7, baseY-1)
						painter.StrokePath(&stroke, 1, borderColor)

						painter.Line(tipX-6, baseY, tipX+6, baseY, 2, panelBg)
					})

				renderModelPickerMenuBodyWithProps(p, state, propsMemo)
			}, ui.Placement{Side: ui.SideTop, Align: style.Center, Offset: Space3})
		})
	}

	renderSelectorRow()
}

func modelPickerPanelBg() style.Color       { return ThemeSurfaceMain().Alpha(0.95) }
func modelPickerCardBg() style.Color        { return ThemeSurfacePopover() }
func modelPickerDivider() style.Color       { return ThemeBorder() }
func modelPickerTextPrimary() style.Color   { return ThemePrimaryText() }
func modelPickerTextSecondary() style.Color { return ThemeSecondaryText() }

// modelPickerPanelWidth 是模型选择面板的宽度。
const modelPickerPanelWidth = 368

// modelPickerPanelMaxHeight 为列表、分段栏、搜索框和内边距预留空间。
const modelPickerPanelMaxHeight = modelPickerListMaxHeight + 2*ControlMD + Space3 + Space0 + 3*Space2 + Space1

// modelPickerPanelRadius 是模型选择面板的圆角：面板宽 368、内容成组，取比浮层常规圆角更大的一档。
const modelPickerPanelRadius = float32(22)

// modelPickerSwarmReopenWindow 是「点执行段后等编排开关生效」的时间窗：超过这段时间还没开成，
// 不再把弹层拉回来，避免用户已经去做别的事时面板突然弹出。
const modelPickerSwarmReopenWindow = 5 * time.Second

// modelPickerRowHeight 是模型列表单行（只有模型名）的行高。
const modelPickerRowHeight = float32(30)

// modelPickerRowHeightTwoLine 是模型列表两行内容（名称 + 说明）的行高。
const modelPickerRowHeightTwoLine = float32(46)

// modelPickerBeeLineHeight 是模型胶囊里子代理行的行高：11pt 字号的子代理名留出余量，
// 与上行 IconSM、行距 Space0 相加正好等于发送按钮的 ControlMD。
const modelPickerBeeLineHeight = Space4

const (
	modelPickerMiniChevronSize  float32 = 10
	modelPickerFastBoltSize     float32 = 12
	modelPickerSmallBrandSize   float32 = 13
	modelPickerTierResetBtnSize float32 = 26
)

// renderModelPickerMenuBody 渲染模型选择面板的主体内容（宽 368）：
// 卡片页由双槽配对卡直接承载主/子模型切换与编排开关；二级模型列表页上方保留主导/执行分段栏。
func renderModelPickerMenuBody(p ModelPickerProps, state *ModelPickerState) {
	renderModelPickerMenuBodyWithProps(p, state, nil)
}

func renderModelPickerMenuBodyWithProps(p ModelPickerProps, state *ModelPickerState, propsMemo *ui.Memo[ModelPickerProps]) ui.Element {
	menuStyle := style.Width(modelPickerPanelWidth)
	if p.NativeMenu != nil {
		menuStyle = style.Of(style.MaxWidth(modelPickerPanelWidth), style.Width(style.Fill))
	}
	liveProps := func() ModelPickerProps {
		if propsMemo != nil {
			return propsMemo.Get()
		}
		if state != nil && state.hasLatestProps {
			return state.latestProps
		}
		return p
	}
	curSide := func(curP ModelPickerProps) ModelPickerSide {
		if curP.Mode == ModelPickerSwarm && curP.SwarmOn && state != nil && state.Tab == "bees" {
			// Swarm 开关是异步生效的：点执行段时 SwarmOn 可能还没变为 true，保留 Tab 等开关生效后再切过去。
			return ModelPickerSideBees
		}
		return ModelPickerSideLead
	}
	tabsVisible := ui.NewMemo(func() bool {
		if state != nil {
			state.bodySignal().Get()
		}
		curP := liveProps()
		return curP.Mode == ModelPickerSwarm && modelPickerPageDepth(curP, state, curSide(curP)) > 0
	})
	tabsKey := ui.NewMemo(func() string {
		if !tabsVisible.Get() {
			return ""
		}
		curP := liveProps()
		lead := modelPickerSideInfo(curP, ModelPickerSideLead)
		bees := modelPickerSideInfo(curP, ModelPickerSideBees)
		tab := "lead"
		if curP.SwarmOn && state != nil && state.Tab == "bees" {
			tab = "bees"
		}
		return fmt.Sprintf("%s:%v:%s:%s:%s", curP.ScopeKey, curP.SwarmOn, tab, modelPickerSideEffort(lead), modelPickerSideEffort(bees))
	})
	listMode := ui.NewMemo(func() string {
		if state != nil {
			state.bodySignal().Get()
		}
		curP := liveProps()
		depth := modelPickerPageDepth(curP, state, curSide(curP))
		if depth <= 0 {
			return ""
		}
		return fmt.Sprintf("%d:%d:%s", depth, curSide(curP), curP.ScopeKey)
	})
	return ui.Column().Key(p.KeyPrefix+"model-menu-list").Style(menuStyle, style.MinHeight(0)).Children(func() {
		ui.Show(tabsVisible.Get, func() {
			ui.Row().Key(p.KeyPrefix+"model-tabs-wrap").
				Style(style.Padding(Space3, Space4, Space0, Space4), style.AlignSelf(style.Stretch), style.NoShrink(true)).
				Children(func() {
					ui.DynamicOn(tabsKey.Get, func(key string) {
						if key == "" {
							return
						}
						curP := ui.Untrack(liveProps)
						ui.Row().Style(style.Grow(1)).Children(func() {
							renderModelPickerSideTabs(curP, state)
						})
					})
				})
		})
		ui.Show(func() bool { return listMode.Get() != "" }, func() {
			// 换页过渡由列表页自己的容器负责，这里只给内边距，避免同一页动画挂在两层上。
			ui.Column().Key(p.KeyPrefix+"model-list-wrap").Style(style.Padding(Space2), style.MinHeight(0)).Children(func() {
				ui.DynamicOn(listMode.Get, func(mode string) {
					if mode == "" {
						return
					}
					curP := ui.Untrack(liveProps)
					ui.Column().Style(style.Width(style.Fill), style.MinHeight(0)).Children(func() {
						renderModelPickerListPageWithProps(curP, state, ui.Untrack(func() ModelPickerSide { return curSide(curP) }), propsMemo)
					})
				})
			})
		})
		ui.Show(func() bool { return listMode.Get() == "" }, func() {
			ui.Column().Key(p.KeyPrefix + "model-slider-wrap").
				Style(modelPickerPageTransitionStyle(state, 0)).
				Children(func() {
					ui.Dynamic(func() {
						if listMode.Get() != "" {
							return
						}
						curP := liveProps()
						if state != nil {
							state.bodySignal().Get()
						}
						ui.Untrack(func() struct{} {
							ui.Column().Style(style.Width(style.Fill)).Children(func() {
								renderModelPickerCard(curP, state, curSide(curP))
							})
							return struct{}{}
						})
					})
				})
		})
	})
}

// modelPickerSideEffort 返回某一侧分段标签用的档位：当前选择的档位，为空时回退模型默认档位
// （与卡片大标题一致，取自模型档位列表中实际生效的一档）；模型没有档位列表时取选择或默认值。
func modelPickerSideEffort(s modelPickerSide) string {
	if len(s.Model.Efforts) > 0 {
		return s.Model.Efforts[effortIndex(s.Model.Efforts, s.Selection.Effort, s.Model.DefaultEffort)]
	}
	if e := strings.TrimSpace(s.Selection.Effort); e != "" {
		return e
	}
	return s.Model.DefaultEffort
}

// renderModelPickerSideTabs 渲染顶部主导/执行分段控件：占满宽度的
// 胶囊轨道（白 8% 底、高 28、内边距 2、段间距 2），两段等宽；选中段是 accent 实心胶囊配白字，
// 未选中段为主文字 85%；字号 13、medium。未开启 Swarm 时执行段未选中即半透明，点击会先开启 Swarm。
func renderModelPickerSideTabs(p ModelPickerProps, state *ModelPickerState) {
	lead := modelPickerSideInfo(p, ModelPickerSideLead)
	bees := modelPickerSideInfo(p, ModelPickerSideBees)
	leadLabel := swarmSideTabLabel("lead", modelPickerSideEffort(lead), false)
	beesLabel := swarmSideTabLabel("bees", modelPickerSideEffort(bees), !p.SwarmOn)
	tab := state.Tab
	if !p.SwarmOn || tab != "bees" {
		tab = "lead"
	}

	// 选中指示块画在轨道自己的背景之上、两段按钮之下：位置按 tabSel 在轨道内插值，
	// 因此切换分段时是整块胶囊滑动，而不是两段各自淡入淡出。
	tabSel := float32(0)
	if tab == "bees" {
		tabSel = 1
	}
	track := ui.Row().Key(p.KeyPrefix+"model-tabs").
		// 轨道内边距与段间距都是 2：两段高 24 加上下各 2 刚好铺满 28 的轨道，不能换成 Space1。
		Style(style.Gap(Space0), style.Padding(Space0), style.Height(ControlMD), style.Radius(RadiusXL), style.Background(ThemeHover()), style.Grow(1))
	slide := modelPickerTabSlide(func() float32 { return tabSel })
	ui.Effect(func() {
		slide.Get()
		track.Repaint()
	})
	track.Draw(func(painter *ui.Painter, r ui.Rect) {
		// 轨道内宽扣掉左右各 2 的内边距与 2 的段间距后，两段等宽；
		// 指示块沿这个宽度从 0（主导段）滑到 1（执行段）。
		cell := (r.W - 6) / 2
		painter.Fill(ui.Rect{
			X: r.X + 2 + slide.Peek()*(cell+2),
			Y: r.Y + 2,
			W: cell,
			H: r.H - 4,
		}, ThemeAccent(), RadiusLG)
	})
	track.Children(func() {
		for _, t := range []struct{ id, label string }{{"lead", leadLabel}, {"bees", beesLabel}} {
			item := t
			isSel := (tab == item.id)
			// 选中胶囊撑满轨道内高（28 减上下各 2 的内边距），不随文字高度收缩。
			// 未开启 Swarm 时执行段整体半透明。
			opacity := float32(1.0)
			if item.id == "bees" && !p.SwarmOn && !isSel {
				opacity = 0.5
			}
			tabBtn := ui.ButtonBase().Key(p.KeyPrefix + "model-tab-" + item.id).
				Label(item.label).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(0),
						style.Height(ControlSM),
						style.Padding(0, Space2),
						style.Radius(RadiusLG),
						style.Grow(1),
						style.Align(style.Center),
						style.Justify(style.Center),
						style.Background(style.Transparent),
						style.Opacity(opacity), composerPressStyle(true),
					)
				})).
				OnClick(func() {
					// 列表页展开时切换分段要留在列表页：把展开状态一并带到目标分段，
					// 否则第一次点击只是把列表关掉，要再点一次才回到列表。
					if state.listOpen(p.ScopeKey, modelPickerSideFromTab(state.Tab)) {
						state.setListOpen(p.ScopeKey, modelPickerSideFromTab(state.Tab), false)
						state.setListOpen(p.ScopeKey, modelPickerSideFromTab(item.id), true)
						state.openCard = ""
						state.openCardSet = false
					}
					state.Tab = item.id
					state.TierEditing = ""
					if item.id == "bees" && !p.SwarmOn && p.OnToggleSwarm != nil {
						// 开启编排是异步的，宿主重建会让浮层关闭；记下意图，开关生效时把弹层拉回来。
						state.reopenAfterSwarm = true
						state.reopenDeadline = time.Now().Add(modelPickerSwarmReopenWindow)
						p.OnToggleSwarm(true)
					}
					state.bump()
					modelPickerInvalidate(p)
				})
			if item.id == "bees" && !p.SwarmOn {
				tabBtn.Tooltip(locale.T("cmpSwarmClickToEnable"))
			}
			tabBtn.Children(func() {
				color := modelPickerTextPrimary().Alpha(0.85)
				if isSel {
					color = ThemeOnAccent()
				}
				ui.Text(item.label).
					Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.TextColor(color))
			})
		}
	})
}

// renderModelPickerCard 渲染某一侧的推理强度卡片（含快速模式、重置与进入模型列表的入口）。
func renderModelPickerCard(p ModelPickerProps, state *ModelPickerState, side ModelPickerSide) {
	lead := modelPickerSideInfo(p, ModelPickerSideLead)
	bees := modelPickerSideInfo(p, ModelPickerSideBees)
	cur := lead
	if side == ModelPickerSideBees {
		cur = bees
	}
	paired := p.Mode == ModelPickerSwarm && p.SwarmOn && !bees.FollowsLead

	modelTitle := modelPickerModelTitle(p.Providers, cur)
	var subtitle string
	if side == ModelPickerSideBees && bees.FollowsLead {
		subtitle = locale.T("cmpFollowLeadShort")
	}
	var subtitlePair string
	if side == ModelPickerSideLead && paired {
		subtitlePair = modelPickerModelTitle(p.Providers, bees)
	}
	var subtitleAccessory func()
	if side == ModelPickerSideBees && p.Mode == ModelPickerSwarm {
		subtitleAccessory = func() {
			renderModelPickerMaxBeesCapsule(p, state)
		}
	}
	// 调整强度后会短暂进入保存中的禁用态：原因只放进各控件的 Tooltip，不改说明行，
	// 否则说明行在保存期间变长换行、保存完又缩回，弹层高度会连跳两次。
	disabled := p.Disabled || p.LeadDisabled
	if side == ModelPickerSideBees {
		disabled = p.Disabled || p.BeesDisabled
	}

	// Inline 模式（设置页自有弹层内）不提供进入模型列表的入口，只保留推理强度与快速模式。
	var onOpenModelList func()
	if !p.Inline {
		onOpenModelList = func() {
			state.setListOpen(p.ScopeKey, side, true)
			if p.OnOpenList != nil {
				p.OnOpenList()
			}
			state.bump()
			modelPickerInvalidate(p)
		}
	}

	props := EffortSliderCardProps{
		KeyPrefix:         p.KeyPrefix,
		ProviderID:        cur.Selection.Provider,
		BrandID:           modelBrandKey(cur.Selection.Provider, cur.Selection.Model, modelPickerDisplayName(p.Providers, cur.Selection.Provider, cur.Selection.Model)),
		PairProviderID:    bees.Selection.Provider,
		PairBrandID:       modelBrandKey(bees.Selection.Provider, bees.Selection.Model, modelPickerDisplayName(p.Providers, bees.Selection.Provider, bees.Selection.Model)),
		Paired:            paired,
		IsBees:            side == ModelPickerSideBees,
		SwarmOn:           p.SwarmOn,
		ModelTitle:        modelTitle,
		Subtitle:          subtitle,
		SubtitlePair:      subtitlePair,
		SubtitleAccessory: subtitleAccessory,
		LockedReason:      effortCardLockedReason(p, side),
		Efforts:           cur.Model.Efforts,
		Current:           cur.Selection.Effort,
		DefaultEffort:     cur.Model.DefaultEffort,
		SupportsFast:      cur.Model.SupportsFast,
		FastMode:          cur.Selection.Fast,
		Disabled:          disabled,
		OnEffort: func(effort string) {
			if p.OnEffort != nil {
				p.OnEffort(side, effort)
			}
			// 独立弹层闭包捕获宿主帧 props，切换档位后需主动请求重绘。
			modelPickerInvalidate(p)
		},
		OnToggleFast: func() {
			if p.OnToggleFast != nil {
				p.OnToggleFast(side)
			}
			modelPickerInvalidate(p)
		},
		OnReset: func() {
			if p.OnReset != nil {
				p.OnReset(side)
			}
			modelPickerInvalidate(p)
		},
		OnOpenModelList: onOpenModelList,
		Personas:        p.Personas,
		Persona:         p.Persona,
		OnPersona:       p.OnPersona,
		PersonaOpen:     &state.PersonaOpen,
		Invalidate:      p.Invalidate,
	}

	// 只在能带团队的选择器里给卡片顶栏放编排开关，并同步异步开启的拉回窗口。
	if p.Mode == ModelPickerSwarm && p.OnToggleSwarm != nil {
		props.OnToggleSwarm = func() {
			if p.SwarmOn {
				state.Tab = "lead"
			} else {
				state.reopenAfterSwarm = true
				state.reopenDeadline = time.Now().Add(modelPickerSwarmReopenWindow)
			}
			p.OnToggleSwarm(!p.SwarmOn)
			modelPickerInvalidate(p)
		}
	}

	// 双槽卡只用于 Composer 主面板（ModelPickerSwarm 且非 Inline）；Simple 模式只有一个槽，走单卡。
	if !p.Inline && p.Mode == ModelPickerSwarm {
		openListFor := func(targetSide ModelPickerSide, targetTab string) func() {
			return func() {
				state.Tab = targetTab
				state.setListOpen(p.ScopeKey, targetSide, true)
				if p.OnOpenList != nil {
					p.OnOpenList()
				}
				state.bump()
				modelPickerInvalidate(p)
			}
		}
		leadRole := ""
		if p.Mode == ModelPickerSwarm {
			leadRole = locale.T("cmpRoleLead")
		}
		leadEffort := ""
		if len(lead.Model.Efforts) > 0 {
			leadEffort = effortThumbLabel(modelPickerSideEffort(lead))
		}
		leadBrand := modelBrandKey(lead.Selection.Provider, lead.Selection.Model, modelPickerDisplayName(p.Providers, lead.Selection.Provider, lead.Selection.Model))
		roster := []EffortRosterSlot{{
			Key:         "lead",
			Role:        leadRole,
			BrandID:     leadBrand,
			ProviderID:  lead.Selection.Provider,
			ModelTitle:  modelPickerModelTitle(p.Providers, lead),
			EffortLabel: leadEffort,
			Active:      side == ModelPickerSideLead,
			Disabled:    p.Disabled || p.LeadDisabled,
			LockedTip:   effortCardLockedReason(p, ModelPickerSideLead),
			OnSelect: func() {
				state.Tab = "lead"
				state.TierEditing = ""
				state.bump()
				modelPickerInvalidate(p)
			},
			OnOpenList: openListFor(ModelPickerSideLead, "lead"),
		}}
		if p.Mode == ModelPickerSwarm && p.SwarmOn {
			beesEffort := ""
			if len(bees.Model.Efforts) > 0 {
				beesEffort = effortThumbLabel(modelPickerSideEffort(bees))
			}
			beesPlaceholder := ""
			if bees.FollowsLead {
				beesPlaceholder = locale.T("cmpFollowLeadShort")
			}
			beesBrand := modelBrandKey(bees.Selection.Provider, bees.Selection.Model, modelPickerDisplayName(p.Providers, bees.Selection.Provider, bees.Selection.Model))
			roster = append(roster, EffortRosterSlot{
				Key:         "bees",
				Role:        locale.T("cmpRoleBee"),
				BrandID:     beesBrand,
				ProviderID:  bees.Selection.Provider,
				ModelTitle:  modelPickerModelTitle(p.Providers, bees),
				Placeholder: beesPlaceholder,
				EffortLabel: beesEffort,
				Active:      side == ModelPickerSideBees,
				Disabled:    p.Disabled || p.BeesDisabled,
				LockedTip:   effortCardLockedReason(p, ModelPickerSideBees),
				Accessory: func() {
					renderModelPickerMaxBeesCapsule(p, state)
				},
				OnSelect: func() {
					state.Tab = "bees"
					state.TierEditing = ""
					state.bump()
					modelPickerInvalidate(p)
				},
				OnOpenList: openListFor(ModelPickerSideBees, "bees"),
			})
		}
		props.Roster = roster
	}

	// 配对时顶栏右侧渲染收藏按钮：无论当前激活主代理还是子代理，收藏星均稳定可见。
	if paired {
		if fav := swarmPairFavProps(p, lead, bees); fav != nil {
			toggle := fav.OnToggle
			fav.OnToggle = func() {
				toggle()
				state.bump()
			}
			props.PairFav = fav
		}
	}

	renderEffortSliderCard(props)
}

func effortCardLockedReason(p ModelPickerProps, side ModelPickerSide) string {
	sideDisabled := p.LeadDisabled
	if side == ModelPickerSideBees {
		sideDisabled = p.BeesDisabled
	}
	return modelSideDisabledReason(p.Disabled, sideDisabled)
}

// renderModelPickerMaxBeesCapsule 渲染执行侧“最多 N 个 ⌄”并发 Bee 上限选择胶囊。
func renderModelPickerMaxBeesCapsule(p ModelPickerProps, state *ModelPickerState) {
	curVal := p.MaxBees
	if curVal < 0 || curVal > 8 {
		curVal = 4
	}

	label := locale.T("cmpMaxBeesCount", "count", curVal)
	if curVal == 0 {
		// 0 实际按每个主代理最多 8 个执行（见 swarm.Manager 的 defaultMaxBees），不再是“不限”。
		label = locale.T("cmpAuto")
	}

	maxBeesOpen := state.maxBeesOpenSignal()
	watchChange(maxBeesOpen.Get, func(on, _ bool) {
		state.MaxBeesOpen = on
	})

	btn := ui.ButtonBase().Key(p.KeyPrefix + "bees-max-capsule").
		Label(label).
		Tooltip(locale.T("cmpMaxBeesTip")).
		// 纵向 2 与卡片行内高度对齐，左右收紧为 Space2 使并发胶囊更紧凑。
		Style(style.Dynamic(func() style.Attr {
			bg := ThemeHover()
			if maxBeesOpen.Get() {
				bg = ThemeSelected()
			}
			return style.Of(
				style.Padding(Space0, Space2),
				style.Radius(RadiusLG),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.Background(bg),
				style.Hover(style.Background(ThemeSelected())),
			)
		})).
		OnClick(func() {
			state.MaxBeesOpen = togglePopoverOpen(maxBeesOpen)
			state.bump()
			modelPickerInvalidate(p)
		})

	btn.Children(func() {
		ui.Row().Key(p.KeyPrefix+"bees-max-content").
			Style(style.Align(style.Center), style.Gap(Space1)).
			Children(func() {
				ui.Text(label).
					Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Bold), style.TextColor(ThemePrimaryText()))
				ui.Icon(IconChevronDown()).
					Style(style.Width(Space3), style.Height(Space3), style.TextColor(ThemeSecondaryText()))
			})
	})

	raisedBg := ThemeSurfaceRaised()
	appFlyoutPopover(p.KeyPrefix+"bees-max-popover", btn, maxBeesOpen, func() {
		state.MaxBeesOpen = false
	}, appFlyoutProps{Width: 230, Background: &raisedBg}, func() {
		fc := ui.Current()
		st := style.Padding(Space1)
		// 选项面板阴影使用 ElevPopover。
		if flyoutHostWindow(fc) == nil {
			st = style.Of(st,
				style.Radius(RadiusMD),
				style.Background(ThemeSurfaceRaised()),
				style.BorderWidth(1),
				style.BorderColor(ThemeBorder()),
				elevationShadowAttr(ElevPopover))
		}
		ui.Column().Key(p.KeyPrefix + "bees-max-options").
			Style(st).
			FocusGroup(ui.Vertical).
			Children(func() {
				options := []struct {
					val   int
					label string
				}{
					{0, locale.T("cmpMaxBeesAuto")},
					{1, locale.T("cmpMaxBeesCount", "count", 1)},
					{2, locale.T("cmpMaxBeesCount", "count", 2)},
					{3, locale.T("cmpMaxBeesCount", "count", 3)},
					{4, locale.T("cmpMaxBeesCount", "count", 4)},
					{6, locale.T("cmpMaxBeesCount", "count", 6)},
					{8, locale.T("cmpMaxBeesCount", "count", 8)},
				}
				for _, opt := range options {
					o := opt
					isSel := (curVal == o.val)
					menuRow(menuRowProps{
						Key:         fmt.Sprintf("%smax-bees-opt-%d", p.KeyPrefix, o.val),
						Label:       o.label,
						Title:       o.label,
						Checked:     isSel,
						Highlighted: func() bool { return isSel },
						OnClick: func() {
							state.setMaxBeesOpen(false)
							if p.OnSetMaxBees != nil {
								p.OnSetMaxBees(o.val)
							}
							state.bump()
							modelPickerInvalidate(p)
						},
					})
				}
			})
	})
}

// effectiveTierModel 按 session override > pair override > global tier 的优先级解析档位最终模型配置。
// 当所有层级均未指定 Model 时返回空字符串，调用方据此回退至跟随会话 Bee 模型。
func effectiveTierModel(tier config.SwarmTier, pairOverrides, sessionOverrides map[string]config.SwarmTierOverride) (provider, model, effort string, fast bool) {
	provider = tier.Provider
	model = tier.Model
	effort = tier.Effort
	fast = tier.FastMode

	if pairOverrides != nil {
		if pov, ok := pairOverrides[tier.ID]; ok {
			if pov.Provider != "" {
				provider = pov.Provider
			}
			if pov.Model != "" {
				model = pov.Model
			}
			if pov.Effort != "" {
				effort = pov.Effort
			}
			if pov.FastMode != nil {
				fast = *pov.FastMode
			}
		}
	}

	if sessionOverrides != nil {
		if sov, ok := sessionOverrides[tier.ID]; ok {
			if sov.Provider != "" {
				provider = sov.Provider
			}
			if sov.Model != "" {
				model = sov.Model
			}
			if sov.Effort != "" {
				effort = sov.Effort
			}
			if sov.FastMode != nil {
				fast = *sov.FastMode
			}
		}
	}

	return provider, model, effort, fast
}

func renderTierEditingBanner(p ModelPickerProps, state *ModelPickerState) {
	tierID := state.TierEditing
	tierName := tierID
	for _, t := range p.Tiers {
		if t.ID == tierID {
			if t.Name != "" {
				tierName = t.Name
			}
			break
		}
	}
	ui.Row().Key(p.KeyPrefix + "tier-editing-banner").
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2),
				style.Padding(Space2, Space3), style.Radius(RadiusSM),
				style.Background(ThemeAccent().Alpha(0.12)), style.Width(style.Fill),
			)
		})).
		Children(func() {
			ui.Text(locale.T("cmpTierSelectingModel", "tier", tierName)).
				Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(modelPickerTextPrimary()), style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"))

			cancelBtn := ui.ButtonBase().Key(p.KeyPrefix+"tier-editing-cancel").
				Label(locale.T("commonCancel")).
				Tooltip(locale.T("cmpCancelSelect")).
				Style(
					style.Padding(Space0, Space2), style.Radius(RadiusXS),
					style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
					style.Background(style.Transparent), style.Hover(style.Background(ThemeHover())),
				)
			cancelBtn.OnClick(func() {
				state.TierEditing = ""
				state.bump()
				modelPickerInvalidate(p)
			})
			cancelBtn.Children(func() {
				ui.Text(locale.T("commonCancel")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
					}))
			})
		})
}

func renderModelPickerTiersSection(p ModelPickerProps, state *ModelPickerState) {
	open := state != nil && (state.tiersOpen || state.TierEditing != "")
	renderProviderGroupHeaderToggle(p.KeyPrefix+"tier-group-header", locale.T("cmpTiersGroup"), !open, func() {
		if state != nil {
			state.tiersOpen = !open
			state.bump()
		}
		modelPickerInvalidate(p)
	})
	if !open {
		return
	}

	ui.Column().Key(p.KeyPrefix+"tier-rows").
		Style(style.Gap(Space0), style.Width(style.Fill), motionCollapse()).
		Children(func() {
			for _, t := range p.Tiers {
				tier := t
				prov, mdl, eff, fast := effectiveTierModel(tier, p.PairTierOverrides, p.TierOverrides)
				effectiveText := swarmModelCapsuleText(p.Providers, prov, mdl, eff, fast)

				_, hasSessionOverride := p.TierOverrides[tier.ID]
				isEditing := (state != nil && state.TierEditing == tier.ID)

				ui.Row().Key(p.KeyPrefix+"tier-row-container-"+tier.ID).
					Style(style.Align(style.Center), style.Width(style.Fill)).
					Children(func() {
						rowBg := style.Transparent
						if isEditing {
							rowBg = ThemeHover()
						}
						rowBtn := ui.ButtonBase().Key(p.KeyPrefix+"tier-row-"+tier.ID).
							Label(tier.Name).
							Tooltip(tier.Name).
							Style(
								style.Height(ControlLG), style.Padding(0, Space3), style.Radius(RadiusMD),
								style.Grow(1), style.MinWidth(0), style.Background(rowBg),
								style.Hover(style.Background(ThemeHover())),
							)
						rowBtn.OnClick(func() {
							if state != nil {
								state.TierEditing = tier.ID
								state.bump()
								modelPickerInvalidate(p)
							}
						})
						rowBtn.Children(func() {
							ui.Row().Key(p.KeyPrefix+"tier-row-content-"+tier.ID).
								Style(style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2), style.Grow(1), style.MinWidth(0)).
								Children(func() {
									renderSwarmTierChip(p.KeyPrefix+"tier-chip-"+tier.ID, tier.Name, tier.ID, tier.ReadOnly)
									ui.Row().Key(p.KeyPrefix+"tier-row-right-"+tier.ID).
										Style(style.Align(style.Center), style.Gap(Space2), style.MinWidth(0)).
										Children(func() {
											ui.Text(effectiveText).
												Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(modelPickerTextSecondary()), style.SingleLine(true), style.MinWidth(0), style.Ellipsis("…"))

											if hasSessionOverride {
												ui.Box().Key(p.KeyPrefix + "tier-dot-" + tier.ID).
													Style(style.Dynamic(func() style.Attr {
														return style.Of(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(ThemeAccent()), style.NoShrink(true))
													})).Tooltip(locale.T("cmpChatOverride"))

											}
										})
								})
						})

						if hasSessionOverride {
							resetHover := ui.NewSignal(false)
							btnReset := ui.ButtonBase().Key(p.KeyPrefix+"tier-reset-"+tier.ID).
								Label(locale.T("cmpResetOne")).
								Tooltip(locale.T("cmpResetOne")).
								Style(
									style.Width(modelPickerTierResetBtnSize), style.Height(modelPickerTierResetBtnSize), style.Radius(RadiusPill),
									style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true),
									style.Background(style.Transparent), style.Hover(style.Background(ThemeHover())),
								).
								OnHover(func(in bool) { resetHover.Set(in) })
							btnReset.OnClick(func() {
								if state != nil && state.TierEditing == tier.ID {
									state.TierEditing = ""
									state.bump()
								}
								if p.OnSetTierOverride != nil {
									p.OnSetTierOverride(tier.ID, nil)
								}
								modelPickerInvalidate(p)
							})
							btnReset.Children(func() {
								ui.Icon(iconRotateCcw).
									Style(style.Dynamic(func() style.Attr {
										textColor := ThemeSecondaryText()
										if resetHover.Get() {
											textColor = ThemePrimaryText()
										}
										return style.Of(style.Width(modelPickerSmallBrandSize), style.Height(modelPickerSmallBrandSize), style.TextColor(textColor))
									}))
							})
						}
					})
			}

			if len(p.TierOverrides) > 0 {
				ui.Row().Key(p.KeyPrefix+"tier-footer-row").
					Style(style.Align(style.Center), style.Justify(style.End), style.Padding(Space1, Space3), style.Width(style.Fill)).
					Children(func() {
						btnResetAll := ui.ButtonBase().Key(p.KeyPrefix+"tier-reset-all").
							Label(locale.T("cmpResetAll")).
							Tooltip(locale.T("cmpResetAll")).
							Style(
								style.Padding(Space0, Space2), style.Radius(RadiusXS),
								style.Align(style.Center), style.Justify(style.Center),
								style.Background(style.Transparent), style.Hover(style.Background(ThemeHover())),
							)
						btnResetAll.OnClick(func() {
							if state != nil {
								state.TierEditing = ""
								state.bump()
							}
							if p.OnResetTierOverrides != nil {
								p.OnResetTierOverrides()
							}
							modelPickerInvalidate(p)
						})
						btnResetAll.Children(func() {
							ui.Text(locale.T("cmpResetAll")).
								Style(style.Dynamic(func() style.Attr {
									return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeAccent()))
								}))
						})
					})
			}
		})
}

func defaultModelRowDisplayName(prov ProviderInfo, m ModelInfo) string {
	name := m.Name
	if name == "" {
		name = m.ID
	}
	if name == "" {
		return locale.T("cmpModelDefault")
	}
	if eff := effectiveModelName([]ProviderInfo{prov}, prov.ID, m.ID); eff != "" {
		return eff
	}
	return name
}

// renderProviderGroupHeader 渲染模型分组标题（步骤 6：高 22，Padding 上 6、右 8、下 3、左 8；11px 粗体，ThemeSecondaryText；文字是 provider 显示名）。
func renderProviderGroupHeader(key, title string) {
	ui.Row().Key(key).
		Style(style.Height(ControlXS), style.Padding(Space2, Space3, Space1, Space3), style.Align(style.Center), style.Width(style.Fill)).
		Children(func() {
			ui.Text(title).
				Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Bold), style.TextColor(modelPickerTextSecondary()))
		})
}

// renderProviderGroupHeaderToggle 渲染可点击折叠的 Agent 分组标题：外观与 renderProviderGroupHeader 一致
// （高 22，Padding 上 6、右 8、下 3、左 8；11px 粗体次要色），整行可点击，
// 右侧 10 号箭头指示展开（向下）或折叠（向右），悬停时用与模型行一致的淡色底。
func renderProviderGroupHeaderToggle(key, title string, collapsed bool, onToggle func()) {
	label := locale.T("cmpCollapseGroup", "title", title)
	if collapsed {
		label = locale.T("cmpExpandGroup", "title", title)
	}
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(label).
		Style(
			style.Height(ControlXS), style.Padding(Space2, Space3, Space1, Space3),
			style.Radius(RadiusXS), style.Background(style.Transparent),
			style.Hover(style.Background(ThemeHover())),
		)
	btn.OnClick(func() {
		if onToggle != nil {
			onToggle()
		}
	})
	btn.Children(func() {
		ui.Row().Key(key+"-content").
			Style(style.Align(style.Center), style.Gap(Space1), style.Width(style.Fill)).
			Children(func() {
				ui.Text(title).
					Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Bold), style.TextColor(modelPickerTextSecondary()), style.Grow(1))
				arrow := IconChevronDown()
				if collapsed {
					arrow = IconChevronRight()
				}
				ui.Icon(arrow).
					Style(style.Width(modelPickerMiniChevronSize), style.Height(modelPickerMiniChevronSize), style.TextColor(modelPickerTextSecondary()))
			})
	})
}

// renderModelListPairRow 渲染模型列表里的一个 Swarm 配对：行高 46，
// 左侧 34 宽的盒子里并排两个 16 号完整品牌图标（主导 + 执行），中间是 14 号配对标题与次要色说明行，
// 右侧对勾标出会话正在使用的配对；悬停白 10% 圆角底，点击套用该配对。
func renderModelListPairRow(p ModelPickerProps, key string, pair SwarmPair, selected bool, onEnter func()) {
	title := swarmPairTitle(pair, p.Providers)
	detail := swarmPairListDetail(pair, p.Providers)

	row := ui.ButtonBase().Key(key).
		Label(title).
		Tooltip(swarmPairTooltip(pair, "", p.Providers)).
		Checked(selected).
		Style(
			style.Height(modelPickerRowHeightTwoLine), style.Padding(0, Space3),
			style.Radius(RadiusMD), style.Grow(1), style.Background(style.Transparent),
			style.Hover(style.Background(ThemeOverlay(0.04))),
		)
	row.OnClick(onEnter)

	row.Children(func() {
		ui.Row().Key(key+"-content").
			Style(style.Align(style.Center), style.Gap(Space3), style.Grow(1)).
			Children(func() {
				ui.Box().Key(key+"-icon-box").
					Style(style.Width(34), style.Align(style.Start)).
					Children(func() {
						renderModelPairIcons(key+"-icon", p.Providers, pair.LeadProvider, pair.LeadModel, swarmWorkerProvider(pair), pair.WorkerModel, 16)
					})
				ui.Column().Key(key+"-col").
					Style(style.Gap(Space0), style.Grow(1), style.MinWidth(0)).
					Children(func() {
						ui.Text(title).
							Style(style.FontSize(uiFont(TypeProse)), style.TextColor(modelPickerTextPrimary()), style.SingleLine(true), style.Ellipsis("…"))
						if detail != "" {
							ui.Text(detail).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(modelPickerTextSecondary()), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
				if selected {
					ui.Icon(IconCheck()).
						Style(style.Width(modelPickerSmallBrandSize), style.Height(modelPickerSmallBrandSize), style.TextColor(modelPickerTextPrimary()))
				} else {
					ui.Box().Key(key+"-check-placeholder").
						Style(style.Width(modelPickerSmallBrandSize), style.Height(modelPickerSmallBrandSize))
				}
			})
	})
}

// swarmPairListDetail 返回配对行标题下的说明：
// 有自定义名称时先列出“主导模型 + 执行模型”，之后是 provider（跨 provider 时为“X 主导，Y 执行”），
// 再是两侧设置过的强度与快速模式；都没设置的部分不出现。
func swarmPairListDetail(pair SwarmPair, providers []ProviderInfo) string {
	var parts []string
	if pair.Name != "" && !swarmPairIsAutoName(pair, providers) {
		unnamed := pair
		unnamed.Name = ""
		if modelPart := swarmPairTitle(unnamed, providers); modelPart != pair.Name {
			parts = append(parts, modelPart)
		}
	}
	leadProv := modelProviderDisplayName(providers, pair.LeadProvider)
	if worker := swarmWorkerProvider(pair); worker != pair.LeadProvider {
		parts = append(parts, locale.T("cmpPairLeadBeeSummary", "lead", leadProv, "bee", modelProviderDisplayName(providers, worker)))
	} else if leadProv != "" {
		parts = append(parts, leadProv)
	}
	if summary := swarmPairSummary(pair); summary != locale.T("setPageSwarmDefaultEffort") {
		parts = append(parts, summary)
	}
	return strings.Join(parts, " · ")
}

// renderProviderCatalogNotice 渲染“供应商可用但模型目录为空”的说明块：
// 第一行是“<Agent 名> · <原因>”，下面一行是“重新探测”按钮（仅在调用方给了 OnRefreshCatalog 时）。
// 说明块直接放在选择器已有的列表内容区里，不另开弹窗或浮层。
func renderProviderCatalogNotice(p ModelPickerProps, prefix string, prov ProviderInfo) {
	key := p.KeyPrefix + prefix + "model-provider-notice-" + prov.ID
	title := prov.Name
	if title == "" {
		title = providerDisplayName(prov.ID)
	}
	ui.Column().Key(key).
		Style(style.Width(style.Fill), style.Gap(Space1), style.Padding(Space3, Space3, Space3, Space3)).
		Children(func() {
			ui.Text(title+" · "+prov.UnavailableReason).
				Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(modelPickerTextSecondary()), style.Width(style.Fill))
			if p.OnRefreshCatalog == nil {
				return
			}
			btn := ui.ButtonBase().Key(key + "-rescan-btn").
				Label(locale.T("cmpReprobe")).
				Disabled(p.CatalogRefreshing).
				Style(style.Dynamic(func() style.Attr {
					st := style.Of(
						style.Height(ControlMD), style.Padding(0, Space3),
						style.Radius(RadiusMD), style.Background(style.Transparent),
					)
					if !p.CatalogRefreshing {
						st = style.Of(st, style.Hover(style.Background(ThemeHover())))
						st = style.Of(st, composerPressStyle(true))
					}
					return st
				})).
				OnClick(p.OnRefreshCatalog)
			btn.Children(func() {
				if p.CatalogRefreshing {
					LoadingIndicator(nil, "", IconSM)
					return
				}
				ui.Text(locale.T("cmpReprobe")).
					Style(style.FontSize(uiFont(TypeBody)), style.TextColor(modelPickerTextPrimary()), style.SingleLine(true))
			})
		})
}
