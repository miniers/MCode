package mcodeui

import (
	"context"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/mcp"
)

// modalDragMCPDelete 是删除 MCP 服务确认框的拖拽 key（单列在这里，不去改 modal_drag.go 的常量表）。
const modalDragMCPDelete = "modal-drag-mcp-delete-server"

const mcpStatusDotSize float32 = 7

func probeMCPTools(ctx context.Context, srv agentconf.MCPServer) ([]agentconf.MCPToolInfo, error) {
	spec := mcp.SpecFromAgentconf("", srv)
	var tokens mcp.TokenSource
	if spec.OAuth {
		// OAuth 服务探活需带上已绑定的 Token，否则上游一律返回 401，
		// 设置页无法展示工具列表与在线状态。
		tokens = mcp.DefaultTokenSource()
	}
	res, err := mcp.Probe(ctx, spec, tokens)
	if err != nil {
		return nil, err
	}
	tools := make([]agentconf.MCPToolInfo, len(res.Tools))
	for i, t := range res.Tools {
		tools[i] = agentconf.MCPToolInfo{
			Name:        t.Name,
			Description: t.Description,
		}
	}
	return tools, nil
}

func init() {
	if agentconf.DefaultToolLister == nil {
		agentconf.DefaultToolLister = probeMCPTools
	}
}

// withProbeCredentials 给设置页列表里已脱敏的服务补回 Env 与 Headers。
// 列表扫描不带凭据，直接拿去探测会丢掉 Authorization 等请求头与 token 环境变量，上游一律返回 401；
// 只复制这两个字段，Untrusted 等判定仍以列表里的为准；重扫失败或找不到目标时原样返回。
func withProbeCredentials(opts agentconf.Options, srv agentconf.MCPServer) agentconf.MCPServer {
	opts.WithCredentials = true
	full, err := scanMCP(opts)
	if err != nil {
		return srv
	}
	for _, cand := range full {
		if cand.Agent == srv.Agent && cand.Scope == srv.Scope && cand.Name == srv.Name {
			srv.Env = cand.Env
			srv.Headers = cand.Headers
			break
		}
	}
	return srv
}

// startMCPToolProbe 在后台探测某服务的工具列表并写回页面状态；已有缓存或正在探测时直接返回，
// 保证每个服务每次打开设置页只自动探测一次。服务器行展开与预设卡片公用同一份状态。
func startMCPToolProbe(st *SettingsState, uiSt *mcpPageUIState, srv agentconf.MCPServer) {
	startMCPToolProbeIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv)
}

func mcpProbeKey(projectDir string, srv agentconf.MCPServer) string {
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	if projectDir != "" && strings.EqualFold(srv.Scope, "project") {
		return projectDir + "\x00" + key
	}
	return key
}

func startMCPToolProbeIn(st *SettingsState, uiSt *mcpPageUIState, projectDir string, srv agentconf.MCPServer) {
	key := mcpProbeKey(projectDir, srv)
	uiSt.mu.Lock()
	if uiSt.toolsCache[key] != nil || uiSt.toolsLoading[key] {
		uiSt.mu.Unlock()
		return
	}
	uiSt.toolsLoading[key] = true
	delete(uiSt.toolsErr, key)
	uiSt.mu.Unlock()

	credOpts := st.agentConfWriteOptionsFor(projectDir)
	go func(s agentconf.MCPServer) {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		toolList, err := agentconf.ListMCPTools(ctx, withProbeCredentials(credOpts, s))
		if toolList == nil {
			// 探测成功但无工具时也写入非 nil 空列表，避免被当成「尚未探测」而反复重试。
			toolList = []agentconf.MCPToolInfo{}
		}
		uiSt.mu.Lock()
		delete(uiSt.toolsLoading, key)
		if err == nil {
			uiSt.toolsCache[key] = toolList
			delete(uiSt.toolsErr, key)
		} else {
			uiSt.toolsErr[key] = err.Error()
		}
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
	}(srv)
}

// resetMCPToolProbe 清空某服务的工具缓存与探测错误，供「重新检测」按钮重新探测。
func resetMCPToolProbe(uiSt *mcpPageUIState, name string) {
	uiSt.mu.Lock()
	delete(uiSt.toolsCache, name)
	delete(uiSt.toolsErr, name)
	uiSt.mu.Unlock()
}

// mcpPageUIState 维护 MCP 设置页的客户端交互状态（添加/编辑表单、展开工具列表等）。
type mcpPageUIState struct {
	mu sync.Mutex

	isFormOpen         bool
	selectedServer     string
	selectedProjectDir string
	addTab             int
	editingServer      string
	// editingScope 记录正在编辑的服务原本所在的作用域（global/project），
	// 保存时沿用原作用域，否则编辑项目级服务会另存出一份全局记录。
	editingScope      string
	editingProjectDir string
	nameInput         string
	transportInput    string // "stdio" 或 "http"
	commandInput      string
	argsInput         string
	urlInput          string
	envInput          string
	headersInput      string
	formError         string

	// editBase* 记录打开编辑表单时的基线，用于判断关闭面板前是否有未保存草稿。
	editBaseName      string
	editBaseTransport string
	editBaseCommand   string
	editBaseArgs      string
	editBaseURL       string
	editBaseEnv       string
	editBaseHeaders   string
	// 删除确认同时保存完整来源与扫描选项，避免同名服务或切项目后删错配置。
	// 删除会连凭据库条目一起清掉且无法撤销，点一下就删风险太大（S-076）。
	deleteConfirmTarget  agentconf.MCPServer
	deleteConfirmOptions agentconf.Options

	expandedServers        map[string]bool
	detailAdvancedExpanded map[string]bool
	toolsCache             map[string][]agentconf.MCPToolInfo
	toolsLoading           map[string]bool
	toolsErr               map[string]string

	// authIDs 缓存「名称+地址」到 AuthID 的映射，signedIn/signedInBusy 缓存登录状态与
	// 后台刷新标记（见 settings_page_mcp_cache.go）。渲染路径只读这些缓存，
	// 避免每帧做 sha256 与访问钥匙串。
	authIDs      map[string]string
	signedIn     map[string]mcpSignedInEntry
	signedInBusy map[string]bool

	// 工具级开关，键为 服务名 -> 工具名，持久化到 agentconf 的策略文件。
	disabledTools    map[string]map[string]bool
	autoApproveTools map[string]map[string]bool
	// foldThreshold 为工具折叠开关的持久化值：0 表示使用默认阈值（开启），负数表示关闭折叠。
	// 策略文件里没有这个字段时读到 0，正好与 "默认开启" 一致。
	foldThreshold int

	// policyPath 为策略文件路径，为空表示不持久化；policyError 为读写策略文件失败时的提示。
	policyPath  string
	policyError string

	// newThreadDisabled 缓存「新会话默认停用」的服务键集合（键为 agent:scope:name）。
	// 值存在即表示该服务在新建会话时默认关闭；渲染路径只读这份缓存，不逐帧读盘。
	newThreadDisabled map[string]bool
	// newThreadScanKey 记录缓存对应的扫描轮次（扫描用项目目录 + 服务条数），
	// MCP 列表重扫后键会变化，据此重新读取名单。
	newThreadScanKey string
	// newThreadDisabledErr 为保存「新会话默认停用」名单失败时的提示。
	newThreadDisabledErr string

	// authURLCopiedAt 供「复制链接」按钮短暂显示回执。
	authURLCopiedAt map[string]time.Time
}

// newMCPPageUIState 创建页面状态；首次创建时顺带读一次工具策略文件，
// 之后渲染路径只读写内存里的开关与折叠设置。
func newMCPPageUIState(dataDir string) *mcpPageUIState {
	uiSt := &mcpPageUIState{
		transportInput:         "stdio",
		expandedServers:        make(map[string]bool),
		detailAdvancedExpanded: make(map[string]bool),
		toolsCache:             make(map[string][]agentconf.MCPToolInfo),
		toolsLoading:           make(map[string]bool),
		toolsErr:               make(map[string]string),

		authIDs:      make(map[string]string),
		signedIn:     make(map[string]mcpSignedInEntry),
		signedInBusy: make(map[string]bool),

		disabledTools:    make(map[string]map[string]bool),
		autoApproveTools: make(map[string]map[string]bool),

		newThreadDisabled: make(map[string]bool),

		authURLCopiedAt: make(map[string]time.Time),
	}
	if dataDir != "" {
		uiSt.policyPath = agentconf.MCPToolPolicyPath(dataDir)
		policy, err := agentconf.LoadMCPToolPolicy(uiSt.policyPath)
		if err != nil {
			uiSt.policyError = locale.T("setExtMcpLoadPolicyErr", "err", err.Error())
		} else {
			// 仅在非 nil 时替换，保留已初始化的空 map，避免 setMCPToolFlag 写入 nil map。
			if policy.Disabled != nil {
				uiSt.disabledTools = policy.Disabled
			}
			if policy.AutoApprove != nil {
				uiSt.autoApproveTools = policy.AutoApprove
			}
			uiSt.foldThreshold = policy.FoldThreshold
		}
	}
	return uiSt
}

// getMCPUIState 返回 SettingsState 自己的 MCP 页面状态，首次调用时懒初始化。
// 调用方不得持有 st.mu：本函数在 st.mu 内创建状态，首次创建还会读一次策略文件。
func getMCPUIState(st *SettingsState) *mcpPageUIState {
	if st == nil {
		return newMCPPageUIState("")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.mcpPage == nil {
		st.mcpPage = newMCPPageUIState(st.dataDir)
	}
	return st.mcpPage
}

var mcpSections = []settingsSection{
	{ID: "mcp.custom", Title: "MCP 服务", TitleKey: "setExtTabMCP", Rows: []setting{
		{ID: "block-mcp-custom", Aliases: []string{"mcp", "服务器", "Claude", "Codex", "Agy", "Pi", "添加", "编辑", "删除"}, Control: customFullWidth(renderMCPCustomBody)},
	}},
	{ID: "mcp.policy", Title: "工具策略", TitleKey: "setExtMcpSecPolicy", Rows: []setting{
		{ID: "row-mcp-fold-tools", TitleKey: "setExtMcpFoldTools", Aliases: []string{"mcp", "工具", "折叠", "40", "call_tool"}, Control: toggleFunc(mcpFoldEnabled, setMCPFoldEnabled)},
	}},
}

func init() {
	settingsTreeSheetDefs = append(settingsTreeSheetDefs,
		settingsSheet{
			ID:            "mcp-detail",
			Title:         "MCP 服务",
			TitleKey:      "setExtTabMCP",
			Width:         settingsSheetWideWidth,
			Header:        func(st *SettingsState) { renderMCPDetailHeader(st) },
			Body:          func(st *SettingsState) { renderMCPDetailSheet(st) },
			Footer:        func(st *SettingsState) { renderMCPDetailFooter(st) },
			FooterVisible: mcpDetailFooterVisible,
		},
		settingsSheet{
			ID:            "mcp-add",
			Title:         "添加服务",
			TitleKey:      "setExtMcpAddServerTitle",
			Width:         settingsSheetWideWidth,
			Body:          func(st *SettingsState) { renderMCPAddSheet(st) },
			Footer:        func(st *SettingsState) { renderMCPAddFooter(st) },
			FooterVisible: mcpAddFooterVisible,
		},
	)
}

type mcpSnapshot struct {
	servers           []agentconf.MCPServer
	client            Client
	authBusy          map[string]bool
	authErr           map[string]string
	staticAuth        map[string]bool
	loading           bool
	errMsg, policyErr string
	scannedDir        string
	uiSt              *mcpPageUIState
}

func mcpPageSnapshot(st *SettingsState) mcpSnapshot {
	st.domainSignal(settingsDomainMCP).Get()
	st.domainSignal(settingsDomainSkills).Get()
	st.ensureAgentConfCurrent()
	st.mu.Lock()
	loaded := st.agentConfLoaded
	loading := st.agentConfLoading
	errMsg := st.agentConfErr
	servers := make([]agentconf.MCPServer, len(st.mcpServers))
	copy(servers, st.mcpServers)
	chat := st.chat
	authBusy := make(map[string]bool, len(st.mcpAuthBusy))
	for k, v := range st.mcpAuthBusy {
		authBusy[k] = v
	}
	authErr := make(map[string]string, len(st.mcpAuthErr))
	for k, v := range st.mcpAuthErr {
		authErr[k] = v
	}
	staticAuthMap := make(map[string]bool, len(st.mcpStaticAuth))
	for k, v := range st.mcpStaticAuth {
		staticAuthMap[k] = v
	}
	// 列表扫描时记下的项目目录，用于刷新「新会话默认停用」缓存。
	scannedDir := st.agentConfProjectDir
	st.mu.Unlock()

	var client Client
	if chat != nil {
		client = chat.client
	}

	uiSt := mcpPageLoad(st, loaded, loading, scannedDir, servers, client)
	uiSt.mu.Lock()
	policyErr := uiSt.policyError
	uiSt.mu.Unlock()

	return mcpSnapshot{servers: servers, client: client, authBusy: authBusy, authErr: authErr, staticAuth: staticAuthMap, loading: loading, errMsg: errMsg, policyErr: policyErr, scannedDir: scannedDir, uiSt: uiSt}
}

// mcpPageLoad 是 MCP 页的加载入口：补齐列表扫描、刷新「新会话默认停用」缓存，
// 并把远程服务的授权 ID 与登录状态预读进缓存，让各分区的渲染只读内存快照。
func mcpPageLoad(st *SettingsState, loaded, loading bool, scannedDir string, servers []agentconf.MCPServer, client Client) *mcpPageUIState {
	if !loaded && !loading {
		st.loadAgentConf(st.currentProjectDir())
	}

	uiSt := getMCPUIState(st)
	if loaded {
		// MCP 列表扫描完成后同步一次「新会话默认停用」名单，其余帧只读缓存，不逐帧读盘。
		uiSt.syncNewThreadDisabled(st, scannedDir+"|"+strconv.Itoa(len(servers)))
	}
	mcpPrefetchAuthState(st, uiSt, servers, client)
	return uiSt
}

// mcpScopeLabel 把作用域转成界面上的中文名。
func mcpScopeLabel(scope string) string {
	if strings.EqualFold(scope, "project") {
		return locale.T("setExtProject")
	}
	return locale.T("setExtScopeGlobal")
}

// renderMCPServerDeleteModal 渲染删除确认框，外部服务写明将改写的来源文件。
func renderMCPServerDeleteModal(st *SettingsState, uiSt *mcpPageUIState) {
	type deleteTargetKey struct {
		agent  string
		scope  string
		name   string
		source string
	}
	ui.DynamicOn(func() deleteTargetKey {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		srv := uiSt.deleteConfirmTarget
		uiSt.mu.Unlock()
		return deleteTargetKey{srv.Agent, srv.Scope, srv.Name, srv.Source}
	}, func(k deleteTargetKey) {
		if k.name == "" {
			modalDragReset(modalDragMCPDelete)
			return
		}
		uiSt.mu.Lock()
		srv := uiSt.deleteConfirmTarget
		opts := uiSt.deleteConfirmOptions
		name, scope := srv.Name, srv.Scope
		uiSt.mu.Unlock()

		openSig := ui.NewSignal(true)
		closeModal := func() {
			openSig.Set(false)
			uiSt.mu.Lock()
			uiSt.deleteConfirmTarget = agentconf.MCPServer{}
			uiSt.deleteConfirmOptions = agentconf.Options{}
			uiSt.mu.Unlock()
			st.publish(settingsDomainMCP)
		}

		body := locale.T("setExtMcpDeleteBody", "name", name, "scope", mcpScopeLabel(scope))
		if agentconf.CanDeleteExternalMCPServer(opts, srv) {
			source := srv.Source
			if rel, err := filepath.Rel(opts.Home, source); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
				source = filepath.Join("~", rel)
			}
			body = locale.T("setExtMcpDeleteExternalBody", "source", source, "name", name)
		}
		RenderConfirmDialog(ConfirmDialog{
			Key:          modalDragMCPDelete,
			Open:         openSig,
			Tone:         ConfirmDanger,
			Title:        locale.T("setExtMcpDeleteServerTitle"),
			Body:         body,
			ConfirmLabel: locale.T("commonDelete"),
			ConfirmA11y:  locale.T("setExtMcpDeleteServerConfirmA11y"),
			CancelLabel:  locale.T("commonCancel"),
			CancelA11y:   locale.T("setExtMcpDeleteServerCancelA11y"),
			OnConfirm: func() {
				closeModal()
				confirmMCPServerDelete(st, opts, srv)
			},
			// 点遮罩或按 Esc 关闭时同样要清掉待删目标，否则下一帧又会打开。
			OnCancel: closeModal,
		})
	})
}

// confirmMCPServerDelete 按服务所在作用域删除配置与凭据，失败原因必须上屏。
func confirmMCPServerDelete(st *SettingsState, opts agentconf.Options, srv agentconf.MCPServer) {
	var err error
	if strings.EqualFold(srv.Agent, "custom") || strings.EqualFold(srv.Agent, "mcode") {
		err = agentconf.DeleteMCPServerInScope(opts, srv.Scope, srv.Name)
	} else {
		err = agentconf.DeleteExternalMCPServer(opts, srv)
		if err == nil {
			uiSt := getMCPUIState(st)
			uiSt.mu.Lock()
			policy, policyErr := agentconf.LoadMCPToolPolicy(uiSt.policyPath)
			if policyErr != nil {
				uiSt.policyError = locale.T("setExtMcpLoadPolicyErr", "err", policyErr.Error())
			} else {
				uiSt.disabledTools = policy.Disabled
				uiSt.autoApproveTools = policy.AutoApprove
				uiSt.policyError = ""
			}
			uiSt.newThreadScanKey = ""
			uiSt.mu.Unlock()
		}
	}
	if err != nil {
		st.noteError(locale.T("setExtMcpDeleteErr", "name", srv.Name, "err", err.Error()))
		st.publish(settingsDomainMCP)
		return
	}
	st.noteError("")
	st.rescanAfterWrite(opts.ProjectDir)
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	st.mu.Lock()
	openSheet := st.openSheet
	st.mu.Unlock()
	uiSt := getMCPUIState(st)
	uiSt.mu.Lock()
	selected := uiSt.selectedServer
	selectedDir := uiSt.selectedProjectDir
	uiSt.mu.Unlock()
	if openSheet == "mcp-detail" && selected == key && (selectedDir == "" || selectedDir == opts.ProjectDir) {
		closeSettingsSheet(st)
	}
}

// syncNewThreadDisabled 在 MCP 列表扫描完成后刷新「新会话默认停用」缓存。
// scanKey 由扫描用项目目录与服务条数组成：只有重扫（切项目、增删服务）导致键变化时才读盘，
// 渲染路径其余时间只读缓存。
func (uiSt *mcpPageUIState) syncNewThreadDisabled(st *SettingsState, scanKey string) {
	uiSt.mu.Lock()
	if uiSt.newThreadScanKey == scanKey {
		uiSt.mu.Unlock()
		return
	}
	// 先占住键再读盘：读盘期间渲染路径命中同一键时不会重复读取。
	uiSt.newThreadScanKey = scanKey
	uiSt.mu.Unlock()

	// 写配置的 Options 与列表扫描同源，切项目后也读同一份全局配置（A3）。
	keys := agentconf.NewThreadDisabledServers(st.agentConfWriteOptions())

	uiSt.mu.Lock()
	disabled := make(map[string]bool, len(keys))
	for _, k := range keys {
		disabled[k] = true
	}
	uiSt.newThreadDisabled = disabled
	uiSt.mu.Unlock()
}

// openMCPServerDetail 打开指定 MCP 服务的详情弹窗并触发一次工具探测。
func openMCPServerDetail(st *SettingsState, uiSt *mcpPageUIState, srv agentconf.MCPServer) {
	openMCPServerDetailIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv)
}

func openMCPServerDetailIn(st *SettingsState, uiSt *mcpPageUIState, projectDir string, srv agentconf.MCPServer) {
	key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
	probeKey := mcpProbeKey(projectDir, srv)
	uiSt.mu.Lock()
	if uiSt.expandedServers == nil {
		uiSt.expandedServers = make(map[string]bool)
	}
	uiSt.selectedServer = key
	uiSt.selectedProjectDir = projectDir
	uiSt.expandedServers[probeKey] = true
	uiSt.isFormOpen = false
	uiSt.mu.Unlock()
	openSettingsSheet(st, "mcp-detail", "")
	startMCPToolProbeIn(st, uiSt, projectDir, srv)
}

// toggleMCPServerEnabled 切换 MCP 服务的启用状态。
func toggleMCPServerEnabled(st *SettingsState, uiSt *mcpPageUIState, srv agentconf.MCPServer, newEnabled, fromList bool) {
	toggleMCPServerEnabledIn(st, uiSt, st.agentConfWriteOptions().ProjectDir, srv, newEnabled, fromList)
}

// toggleMCPServerEnabledIn 按指定项目目录切换 MCP 服务的启用状态：未信任的仓库服务在列表快捷开关上
// 不静默信任或启用，而是打开详情按现有信任流程处理；其余场景写盘成功后再更新内存与信任状态并触发重扫。
func toggleMCPServerEnabledIn(st *SettingsState, uiSt *mcpPageUIState, projectDir string, srv agentconf.MCPServer, newEnabled, fromList bool) {
	if fromList && newEnabled && srv.Untrusted {
		openMCPServerDetailIn(st, uiSt, projectDir, srv)
		return
	}
	opts := st.agentConfWriteOptionsFor(projectDir)
	// 写盘失败时保持内存里的旧状态：先乐观改内存会让界面谎报成功，
	// 而开关下次重建又弹回去，用户看不出到底存了什么。
	if err := agentconf.SetMCPServerEnabledFor(opts, srv, newEnabled); err != nil {
		st.noteError(locale.T("setExtMcpToggleErr", "name", srv.Name, "err", err.Error()))
		st.publish(settingsDomainMCP)
		return
	}
	st.noteError("")
	updateMCPList := func(list []agentconf.MCPServer) {
		for idx := range list {
			item := &list[idx]
			if item.Name != srv.Name {
				continue
			}
			if newEnabled && item.Agent == srv.Agent && item.Source == srv.Source {
				// 启用即视为信任这一条仓库内命令，清掉未信任标记与探测错误。
				item.Untrusted = false
			}
			// 其它来源的同名仓库服务没有被信任，仍保持禁用。
			item.Disabled = !newEnabled || item.Untrusted
		}
	}
	st.mu.Lock()
	if projectDir == "" || st.agentConfProjectDir == projectDir {
		updateMCPList(st.mcpServers)
	}
	if projectDir != "" {
		if entry := st.projectAgentConf[projectDir]; entry != nil {
			updateMCPList(entry.mcpServers)
		}
	}
	st.mu.Unlock()
	if newEnabled {
		resetMCPToolProbe(uiSt, mcpProbeKey(projectDir, srv))
	}
	st.rescanAfterWrite(projectDir)
	st.publish(settingsDomainMCP)
}

// mcpListStatusDot 返回列表行状态点的颜色与无障碍状态文案，只读渲染缓存并复用状态徽标语义。
func mcpListStatusDot(st *SettingsState, snap mcpSnapshot, staticAuth map[string]bool, srv agentconf.MCPServer, key, probeKey string) (style.Color, string) {
	if !srv.ReadOnly && (srv.Disabled || srv.Untrusted) {
		return ThemeTertiaryText(), locale.T("setExtDisabled")
	}
	if srv.URL != "" && !srv.ReadOnly {
		serverID := mcpCachedAuthID(snap.uiSt, srv)
		if snap.authBusy[serverID] {
			return ThemeAccent(), locale.T("setExtAuthorizingShort")
		}
		if snap.authErr[serverID] != "" {
			return ThemeDanger(), locale.T("setExtAuthFailed")
		}
		if !staticAuth[key] && !mcpServerSignedIn(st, snap.uiSt, srv, snap.client) {
			return ThemeWarning(), locale.T("setExtAuthRequired")
		}
	}
	snap.uiSt.mu.Lock()
	probing := snap.uiSt.toolsLoading[probeKey]
	probeErr := snap.uiSt.toolsErr[probeKey]
	snap.uiSt.mu.Unlock()
	switch {
	case probing:
		return ThemeAccent(), locale.T("setExtConnectingShort")
	case probeErr != "":
		return ThemeDanger(), locale.T("setExtConnectFailed")
	case srv.ReadOnly:
		return ThemeSuccess(), locale.T("setExtReadOnly")
	default:
		return ThemeSuccess(), locale.T("setExtEnabledState")
	}
}

func filterMCPServersByScope(servers []agentconf.MCPServer, scope string) []agentconf.MCPServer {
	wantProject := strings.EqualFold(scope, "project")
	var out []agentconf.MCPServer
	for _, srv := range servers {
		if strings.EqualFold(srv.Scope, "project") == wantProject {
			out = append(out, srv)
		}
	}
	return out
}

type projectMCPSnapshotItem struct {
	proj       Project
	servers    []agentconf.MCPServer
	staticAuth map[string]bool
	loaded     bool
	loading    bool
	errMsg     string
}

// renderMCPCustomBody 兼容按单卡渲染的测试入口；扩展页主视图走 renderExtensionsMCPTab。
func renderMCPCustomBody(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Dynamic(func() {
		st.domainSignal(settingsDomainMCP).Get()
		snap := mcpPageSnapshot(st)
		if snap.loading {
			ui.Text(locale.T("setExtMcpScanning")).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()), style.Margin(Space2, settingsRowPadX, Space1, settingsRowPadX))
			return
		}
		renderExtensionsMCPHeader(st, false)
		renderExtensionsMCPContent(st, snap)
	})
}

// renderExtensionsMCPTab 渲染扩展页「MCP 服务」页签：工具栏、全局与项目分组卡片及工具策略。
func renderExtensionsMCPTab(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Column().Key("mcp-extensions-tab").Style(style.Width(style.Fill), style.Gap(settingsSectionGap)).Children(func() {
		renderExtensionsMCPHeader(st, true)
		ui.Dynamic(func() {
			renderExtensionsMCPContent(st, mcpPageSnapshot(st))
		})
		renderSettingsTreeSection(st, mcpSections[1], false)
	})
}

func renderExtensionsMCPHeader(st *SettingsState, inStandaloneTab bool) {
	headerStyle := style.Of(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center))
	if !inStandaloneTab {
		headerStyle = style.Of(headerStyle, style.Padding(settingsRowPadY, settingsRowPadX))
	}
	header := ui.Row().Key("row-mcp-custom-header").Style(headerStyle)
	header.Children(func() {
		type scopeOptions struct {
			currentFilter                string
			labels                       []string
			labelToFilter, filterToLabel map[string]string
		}
		// 扫描会发布范围信号。只有选项发生变化时才重建 Select，保留已打开的菜单。
		options := ui.NewMemoFunc(func() *scopeOptions {
			currentFilter, _, _, labels, labelToFilter, filterToLabel := extensionsScopeState(st)
			return &scopeOptions{currentFilter, labels, labelToFilter, filterToLabel}
		}, func(a, b *scopeOptions) bool {
			return slices.Equal(a.labels, b.labels) && maps.Equal(a.labelToFilter, b.labelToFilter)
		})
		ui.DynamicOn(options.Get, func(o *scopeOptions) {
			renderExtensionsScopeSelect(st, "sel-mcp-scope", o.currentFilter, o.labels, o.labelToFilter, o.filterToLabel)
		})
		ui.Spacer()

		addBtn := ui.ButtonBase().Key("btn-mcp-add-server").
			Style(style.Dynamic(func() style.Attr {
				pressed := motionPressScale(true)
				return style.Of(
					style.Radius(RadiusSM),
					style.Height(ControlMD),
					style.Padding(Space0, Space3),
					style.Align(style.Center),
					style.Background(ThemeOverlay(0.08)),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(ThemeHover())),
					style.Pressed(pressed), motionPressScale(false),
				)
			}))
		focusRing(addBtn)
		addBtn.OnClick(func() {
			uiSt := getMCPUIState(st)
			uiSt.mu.Lock()
			uiSt.isFormOpen = true
			uiSt.editingServer = ""
			uiSt.editingScope = ""
			uiSt.editingProjectDir = ""
			uiSt.editBaseName = ""
			uiSt.editBaseTransport = ""
			uiSt.editBaseCommand = ""
			uiSt.editBaseArgs = ""
			uiSt.editBaseURL = ""
			uiSt.editBaseEnv = ""
			uiSt.editBaseHeaders = ""
			uiSt.mu.Unlock()
			openSettingsSheet(st, "mcp-add", "")
			st.publish(settingsDomainMCP)
		})
		addBtn.Children(func() {
			ui.Text(locale.T("setExtMcpAddServerBtn")).
				Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemeAccent()))
		})
	})
}

func renderExtensionsMCPContent(st *SettingsState, snap mcpSnapshot) {
	uiSt, allServers := snap.uiSt, snap.servers

	currentFilter, showGlobal, projsToShow, _, _, _ := extensionsScopeState(st)
	for _, p := range projsToShow {
		st.ensureProjectAgentConf(p.Path)
	}

	globalServers := filterMCPServersByScope(allServers, "global")
	projSnaps := make([]projectMCPSnapshotItem, 0, len(projsToShow))
	anyProjLoading := false
	for _, p := range projsToShow {
		pServers, pStaticAuth, pLoaded, pLoading, pErr := st.projectMCPSnapshot(p.Path)
		if pLoaded && len(pServers) > 0 {
			mcpPrefetchAuthState(st, uiSt, pServers, snap.client)
		}
		if pLoading && !pLoaded {
			anyProjLoading = true
		}
		projSnaps = append(projSnaps, projectMCPSnapshotItem{
			proj:       p,
			servers:    pServers,
			staticAuth: pStaticAuth,
			loaded:     pLoaded,
			loading:    pLoading,
			errMsg:     pErr,
		})
	}

	uiSt.mu.Lock()
	isFormOpen := uiSt.isFormOpen
	uiSt.mu.Unlock()

	if snap.loading {
		ui.Text(locale.T("setExtMcpScanning")).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
	}
	if snap.errMsg != "" {
		ui.Text(snap.errMsg).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()))
	}
	if snap.policyErr != "" {
		ui.Text(snap.policyErr).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()))
	}

	if showGlobal {
		ui.Column().Key("sec-mcp-global").Style(style.Width(style.Fill), style.Gap(settingsSectionTitleGap)).Children(func() {
			renderSettingsSectionHeading("sec-mcp-global-title", locale.T("setExtMcpGlobalCount", "count", len(globalServers)))
			SectionCard("mcp.custom-card", "", func() {
				if len(globalServers) == 0 {
					if !snap.loading && !isFormOpen {
						ui.Box().Style(style.Width(style.Fill), style.Padding(Space5, settingsRowPadX)).Children(func() {
							EmptyState(EmptyStateProps{
								Key:     "mcp-custom-empty",
								Icon:    IconNetwork(),
								Title:   locale.T("setExtMcpCustomEmpty"),
								Compact: true,
							})
						})
					}
					return
				}
				renderMCPServerList(st, snap, snap.staticAuth, "global", "", locale.T("setExtScopeGlobal"), globalServers, false)
			}).Label(locale.T("setCoreSectionCard", "key", "mcp.custom"))
		})
	}

	for _, ps := range projSnaps {
		psVal := ps
		if currentFilter == extensionsScopeAll {
			if psVal.loading && !psVal.loaded {
				continue
			}
			if len(psVal.servers) == 0 && psVal.errMsg == "" {
				continue
			}
		}
		ui.Column().Key("sec-mcp-proj-"+psVal.proj.ID).Style(style.Width(style.Fill), style.Gap(settingsSectionTitleGap)).Children(func() {
			renderSettingsSectionHeading("sec-mcp-proj-title-"+psVal.proj.ID, locale.T("setExtScopeProjectCount", "name", psVal.proj.Name, "count", len(psVal.servers)))
			SectionCard("sec-mcp-proj-"+psVal.proj.ID+"-card", "", func() {
				if psVal.loading && !psVal.loaded {
					ui.Text(locale.T("setExtMcpScanning")).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()), style.Padding(settingsRowPadY, settingsRowPadX))
					return
				}
				if psVal.errMsg != "" {
					ui.Text(psVal.errMsg).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()), style.Padding(settingsRowPadY, settingsRowPadX))
					return
				}
				if len(psVal.servers) == 0 {
					ui.Row().Key("mcp-empty-"+psVal.proj.ID).
						Style(style.Width(style.Fill), style.MinHeight(settingsRowMinHeight), style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center)).
						Children(func() {
							EmptyState(EmptyStateProps{
								Key:     "mcp-empty-state-" + psVal.proj.ID,
								Title:   locale.T("setExtMcpProjectEmpty"),
								Compact: true,
							})
						})
					return
				}
				renderMCPServerList(st, snap, psVal.staticAuth, "project-"+psVal.proj.ID, psVal.proj.Path, locale.T("setExtScopeProject", "name", psVal.proj.Name), psVal.servers, false)
			}).Label(locale.T("setCoreSectionCard", "key", "sec-mcp-project-"+psVal.proj.ID))
		})
	}
	if currentFilter == extensionsScopeAll && anyProjLoading {
		ui.Box().Style(style.Padding(settingsRowPadY, settingsRowPadX)).Children(func() {
			LoadingIndicator("mcp-projects-loading", locale.T("setExtScanningProjects"), IconSM, ThemeSecondaryText())
		})
	}
}

// renderProjectMCPBody 渲染项目页的项目级 MCP 服务列表（与扩展页共用按项目缓存）。
func renderProjectMCPBody(st *SettingsState) {
	ui.Dynamic(func() {
		st.domainSignal(settingsDomainMCP).Get()
		snap := mcpPageSnapshot(st)
		uiSt := snap.uiSt
		currentDir := st.currentProjectDir()
		projServers, projStaticAuth, projLoaded, projLoading, projErr := st.projectMCPSnapshot(currentDir)
		staleProject := currentDir != "" && !projLoaded && snap.scannedDir != currentDir
		if projLoaded && len(projServers) > 0 {
			mcpPrefetchAuthState(st, uiSt, projServers, snap.client)
		}

		if snap.loading || projLoading || staleProject {
			ui.Text(locale.T("setExtMcpScanning")).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()), style.Margin(Space2, settingsRowPadX, Space1, settingsRowPadX))
		}
		errMsg := snap.errMsg
		if errMsg == "" {
			errMsg = projErr
		}
		if errMsg != "" {
			ui.Text(errMsg).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()), style.Margin(Space2, settingsRowPadX, Space1, settingsRowPadX))
		}
		if snap.policyErr != "" {
			ui.Text(snap.policyErr).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeDanger()), style.Margin(Space2, settingsRowPadX, Space1, settingsRowPadX))
		}
		if staleProject {
			return
		}

		if len(projServers) == 0 {
			if !snap.loading && !projLoading {
				ui.Row().Key("project-mcp-empty").
					Style(style.Width(style.Fill), style.MinHeight(settingsRowMinHeight), style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center)).
					Children(func() {
						EmptyState(EmptyStateProps{
							Key:     "project-mcp-empty-state",
							Title:   locale.T("setExtMcpProjectEmpty"),
							Compact: true,
						})
					})
			}
			return
		}

		renderMCPServerList(st, snap, projStaticAuth, "project-page", currentDir, "", projServers, false)
	})
}

func mcpRowSubText(source, scopeLabel, dotLabel string) string {
	var parts []string
	if source != "" {
		parts = append(parts, source)
	}
	if scopeLabel != "" {
		parts = append(parts, scopeLabel)
	}
	if dotLabel == locale.T("setExtDisabled") || dotLabel == locale.T("setExtAuthRequired") {
		parts = append(parts, dotLabel)
	}
	return strings.Join(parts, " · ")
}

func renderMCPServerList(

	st *SettingsState,
	snap mcpSnapshot,
	staticAuth map[string]bool,
	groupKey, projectDir, scopeLabel string,
	servers []agentconf.MCPServer,
	leadDivider bool,
) {
	uiSt := snap.uiSt
	for i, srv := range servers {
		if i > 0 || leadDivider {
			renderSettingsDivider("div-mcp-" + groupKey + "-" + strconv.Itoa(i))
		}
		srvVal := srv
		key := mcp.EndpointKey(srvVal.Agent, srvVal.Scope, srvVal.Name)
		probeKey := mcpProbeKey(projectDir, srvVal)
		rowKey := groupKey + "-" + key
		dotColor, dotLabel := mcpListStatusDot(st, snap, staticAuth, srvVal, key, probeKey)
		subText := mcpRowSubText(mcpSourceLabel(srvVal.Agent), scopeLabel, dotLabel)
		row := ui.ButtonBase().Key("mcp-list-"+rowKey).
			Label(locale.T("setExtMcpOpenA11y", "key", key)).
			Style(
				style.Width(style.Fill),
				style.MinHeight(settingsRowMinHeight),
				style.Padding(settingsRowPadY, settingsRowPadX),
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(ThemeHover())),
			)
		focusRing(row)
		childClicked := false
		row.OnClick(func() {
			if !childClicked {
				openMCPServerDetailIn(st, uiSt, projectDir, srvVal)
			}
		})
		row.Children(func() {
			ui.Row().Key("mcp-list-content-"+rowKey).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
				ui.Column().Key("mcp-list-main-"+rowKey).
					Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
					Children(func() {
						ui.Row().Key("mcp-list-title-row-"+rowKey).
							Style(style.Align(style.Center), style.Gap(Space2)).
							Children(func() {
								ui.Text(srvVal.Name).
									Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"))
								if srvVal.ReadOnly {
									Badge("mcp-list-readonly-"+rowKey, locale.T("setExtReadOnly"), ToneNeutral)
								}
							})
						if subText != "" {
							ui.Text(subText).
								Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"))
						}
					})
				ui.Box().Key("mcp-list-dot-"+rowKey).
					Style(style.Width(mcpStatusDotSize), style.Height(mcpStatusDotSize), style.Radius(RadiusPill), style.Background(dotColor), style.NoShrink(true)).Label(dotLabel).
					Tooltip(dotLabel)

				if !srvVal.ReadOnly {
					enabledSig := ui.NewSignal(!srvVal.Disabled && !srvVal.Untrusted)
					Switch("mcp-list-sw-"+rowKey, enabledSig, locale.T("setExtEnableItem", "name", srvVal.Name), func(newEnabled bool) {
						childClicked = true
						if c := ui.Current(); c != nil {
							c.Post(func() { childClicked = false })
						}
						toggleMCPServerEnabledIn(st, uiSt, projectDir, srvVal, newEnabled, true)
					})
				}
			})
		})
	}
}

func mcpSelectedServer(st *SettingsState) (agentconf.MCPServer, bool) {
	srv, _, ok := mcpSelectedServerWithDir(st)
	return srv, ok
}

func mcpSelectedServerWithDir(st *SettingsState) (agentconf.MCPServer, string, bool) {
	if st == nil {
		return agentconf.MCPServer{}, "", false
	}
	uiSt := getMCPUIState(st)
	uiSt.mu.Lock()
	selected := uiSt.selectedServer
	selectedDir := uiSt.selectedProjectDir
	uiSt.mu.Unlock()
	if selected == "" {
		return agentconf.MCPServer{}, "", false
	}
	if selectedDir != "" {
		projServers, _, loaded, _, _ := st.projectMCPSnapshot(selectedDir)
		if loaded {
			for _, srv := range projServers {
				if mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name) == selected {
					return srv, selectedDir, true
				}
			}
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, srv := range st.mcpServers {
		if mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name) == selected {
			dir := selectedDir
			if dir == "" && strings.EqualFold(srv.Scope, "project") {
				dir = st.agentConfProjectDir
			}
			return srv, dir, true
		}
	}
	return agentconf.MCPServer{}, "", false
}

func mcpCanDeleteServerFor(st *SettingsState, projectDir string, srv agentconf.MCPServer) bool {
	if srv.ReadOnly {
		return false
	}
	if strings.EqualFold(srv.Agent, "custom") || strings.EqualFold(srv.Agent, "mcode") {
		return true
	}
	return agentconf.CanDeleteExternalMCPServer(st.agentConfWriteOptionsFor(projectDir), srv)
}

func mcpDetailSheetTitle(st *SettingsState) string {
	if srv, ok := mcpSelectedServer(st); ok && strings.TrimSpace(srv.Name) != "" {
		return srv.Name
	}
	return locale.T("setExtTabMCP")
}

func renderMCPDetailHeader(st *SettingsState) {
	ui.Text(func() string {
		st.domainSignal(settingsDomainMCP).Get()
		return mcpDetailSheetTitle(st)
	}).Style(style.FontSize(uiFont(TypeTitle)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
}

func mcpDetailFooterVisible(st *SettingsState) bool {
	srv, projectDir, ok := mcpSelectedServerWithDir(st)
	return ok && mcpCanDeleteServerFor(st, projectDir, srv)
}

func renderMCPDetailFooter(st *SettingsState) {
	ui.Show(func() bool {
		st.domainSignal(settingsDomainMCP).Get()
		return mcpDetailFooterVisible(st)
	}, func() {
		uiSt := getMCPUIState(st)
		delBtnLabel := locale.T("setExtMcpDeleteServerBtn")
		delBtn := ui.ButtonBase().Key("btn-mcp-detail-delete").
			Label(delBtnLabel).
			Style(style.Dynamic(func() style.Attr {
				bg := ThemeSurfaceMain()
				pressed := motionPressScale(true)
				return style.Of(
					style.Height(ControlMD),
					style.Padding(Space0, Space4, Space0, Space4),
					style.Radius(RadiusSM),
					style.BorderWidth(Hairline),
					style.BorderColor(ThemeBorder()),
					style.Cursor(style.CursorPointer),
					style.Background(bg),
					style.Hover(style.Background(buttonOverlay(bg, ThemeDanger().Alpha(dangerHoverAlpha)))),
					style.Pressed(style.Background(buttonOverlay(bg, ThemeOverlayPressed())), pressed), motionPressScale(false),
				)
			}))
		focusRing(delBtn)
		delBtn.OnClick(func() {
			srv, projectDir, ok := mcpSelectedServerWithDir(st)
			if !ok {
				return
			}
			deleteOpts := st.agentConfWriteOptionsFor(projectDir)
			uiSt.mu.Lock()
			uiSt.deleteConfirmTarget = srv
			uiSt.deleteConfirmOptions = deleteOpts
			uiSt.mu.Unlock()
			st.publish(settingsDomainMCP)
		})
		delBtn.Children(func() {
			ui.Text(delBtnLabel).
				Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeDanger()))
		})
	})
}

func mcpAddFooterVisible(st *SettingsState) bool {
	st.domainSignal(settingsDomainMCP).Get()
	uiSt := getMCPUIState(st)
	uiSt.mu.Lock()
	tab := uiSt.addTab
	uiSt.mu.Unlock()
	return tab == 1
}

func renderMCPAddFooter(st *SettingsState) {
	uiSt := getMCPUIState(st)
	ui.Spacer()
	renderMCPFormActions(st, uiSt, "")
}

func renderMCPDetailSheet(st *SettingsState) {
	st.bindUI(ui.Current())
	type detailSnapshot struct {
		mcpSnapshot
		server     agentconf.MCPServer
		projectDir string
		ok         bool
	}
	// 编辑与工具开关共用 MCP 信号。数据相同时保留详情外层，让折叠区从当前高度过渡。
	detail := ui.NewMemoFunc(func() detailSnapshot {
		st.domainSignal(settingsDomainMCP).Get()
		srv, projectDir, ok := mcpSelectedServerWithDir(st)
		if !ok {
			return detailSnapshot{}
		}
		snap := mcpPageSnapshot(st)
		if projectDir != "" {
			if servers, staticAuth, loaded, _, _ := st.projectMCPSnapshot(projectDir); loaded {
				snap.servers, snap.staticAuth = servers, staticAuth
			}
		}
		return detailSnapshot{snap, srv, projectDir, true}
	}, func(a, b detailSnapshot) bool {
		return reflect.DeepEqual(a, b)
	})

	ui.Dynamic(func() {
		snap := detail.Get()
		if !snap.ok {
			return
		}
		srv, projectDir := snap.server, snap.projectDir
		key := mcp.EndpointKey(srv.Agent, srv.Scope, srv.Name)
		probeKey := mcpProbeKey(projectDir, srv)
		renderSettingsSection("sec-mcp-detail", "", func() {
			row := ui.Column().Key("mcp-detail-server")
			for _, other := range snap.servers {
				if mcp.EndpointKey(other.Agent, other.Scope, other.Name) != key && other.Name == srv.Name {
					row.Tooltip(locale.T("setExtMcpSharedToolFlagsTip"))
					break
				}
			}
			row.Children(func() {
				renderMCPServerRowIn(st, snap.uiSt, projectDir, srv, 0, snap.client, snap.authBusy, snap.authErr, snap.staticAuth, strings.EqualFold(srv.Agent, "custom") || strings.EqualFold(srv.Agent, "mcode"))
				motionUnfoldBody("mcp-detail-edit-unfold-"+probeKey, func() bool {
					st.domainSignal(settingsDomainMCP).Get()
					if srv.ReadOnly {
						return false
					}
					snap.uiSt.mu.Lock()
					open := snap.uiSt.isFormOpen
					snap.uiSt.mu.Unlock()
					return open
				}, func() {
					renderSettingsDivider("div-mcp-detail-edit")
					renderMCPCustomForm(st, snap.uiSt)
				})
			})
		})
		motionUnfoldBody("mcp-tools-unfold-"+probeKey, func() bool {
			st.domainSignal(settingsDomainMCP).Get()
			snap.uiSt.mu.Lock()
			expanded := snap.uiSt.expandedServers[probeKey]
			snap.uiSt.mu.Unlock()
			return expanded
		}, func() {
			renderMCPServerToolsSectionIn(st, snap.uiSt, projectDir, srv, 0)
		})
		// 确认框只在详情中渲染一次，避免重复叠加。
		renderMCPServerDeleteModal(st, snap.uiSt)
	})
}

func renderMCPAddSheet(st *SettingsState) {
	st.bindUI(ui.Current())
	uiSt := getMCPUIState(st)
	currentTab := func() int {
		st.domainSignal(settingsDomainMCP).Get()
		uiSt.mu.Lock()
		tab := uiSt.addTab
		uiSt.mu.Unlock()
		return tab
	}
	tabSig := ui.NewSignal(ui.Untrack(currentTab))
	ui.Watch(currentTab, func(t, _ int) {
		tabSig.Set(t)
	})
	Segmented("mcp-add-mode", tabSig, []Segment{{Label: locale.T("setExtMcpAddFromPreset")}, {Label: locale.T("setExtMcpAddManual")}}, func(next int) {
		uiSt.mu.Lock()
		uiSt.addTab = next
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
	})
	renderSettingsSection("sec-mcp-add", "", func() {
		ui.Show(func() bool { return tabSig.Get() == 0 }, func() {
			renderMCPCatalogBody(st)
		}, func() {
			renderMCPCustomForm(st, uiSt)
		})
	})
}

// parseMCPHeaderLines 解析请求头输入：兼容 KEY: VALUE 与 KEY=VALUE，逗号、分号、换行均可分隔，与 env 输入一致。
func parseMCPHeaderLines(raw string) map[string]string {
	headers := make(map[string]string)
	tokens := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == '\n' || r == ';'
	})
	for _, t := range tokens {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		k, v := t, ""
		if idx := strings.IndexAny(t, ":="); idx >= 0 {
			k = strings.TrimSpace(t[:idx])
			v = strings.TrimSpace(t[idx+1:])
		}
		if k != "" {
			headers[k] = v
		}
	}
	return headers
}

func setMCPToolFlag(uiSt *mcpPageUIState, flags map[string]map[string]bool, server, tool string, on bool) {
	uiSt.mu.Lock()
	defer uiSt.mu.Unlock()
	applyMCPToolFlagsLocked(uiSt, flags, server, []string{tool}, on)
}

// setMCPToolFlags 批量更新某服务下一组工具的开关状态，只持久化一次整份策略。
func setMCPToolFlags(uiSt *mcpPageUIState, flags map[string]map[string]bool, server string, toolNames []string, on bool) {
	uiSt.mu.Lock()
	defer uiSt.mu.Unlock()
	applyMCPToolFlagsLocked(uiSt, flags, server, toolNames, on)
}

func cloneMCPServerFlags(src map[string]bool) (map[string]bool, bool) {
	if src == nil {
		return nil, false
	}
	dst := make(map[string]bool, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst, true
}

func applyMCPToolFlagsLocked(uiSt *mcpPageUIState, flags map[string]map[string]bool, server string, toolNames []string, on bool) {
	prev, hadServer := cloneMCPServerFlags(flags[server])
	setMCPToolFlagsLocked(uiSt, flags, server, toolNames, on)
	if !saveMCPToolPolicyLocked(uiSt) {
		if !hadServer {
			delete(flags, server)
		} else {
			flags[server] = prev
		}
	}
}

// setMCPToolFlagsLocked 在已持锁的前提下写入开关状态，不触碰锁与持久化。
func setMCPToolFlagsLocked(uiSt *mcpPageUIState, flags map[string]map[string]bool, server string, toolNames []string, on bool) {
	if flags[server] == nil {
		flags[server] = make(map[string]bool)
	}
	for _, tool := range toolNames {
		if on {
			flags[server][tool] = true
		} else {
			delete(flags[server], tool)
		}
	}
}

// saveMCPToolPolicyLocked 在已持锁的前提下把整份工具策略写回文件，并记录失败提示。
func saveMCPToolPolicyLocked(uiSt *mcpPageUIState) bool {
	if uiSt.policyPath == "" {
		return true
	}
	policy := agentconf.MCPToolPolicy{
		Disabled:    uiSt.disabledTools,
		AutoApprove: uiSt.autoApproveTools,
		// 必须一并回写，否则任意一次工具开关保存都会把折叠设置重置为默认值。
		FoldThreshold: uiSt.foldThreshold,
	}
	if err := agentconf.SaveMCPToolPolicy(uiSt.policyPath, policy); err != nil {
		uiSt.policyError = locale.T("setExtMcpSavePolicyErr", "err", err.Error())
		return false
	}
	uiSt.policyError = ""
	return true
}

// saveMCPNewThreadDisabledLocked 在已持锁的前提下把「新会话默认停用」名单写回全局 MCP 配置，
// 并记录失败提示；opts 由调用方在锁外构造（构造时要读 SettingsState 的锁）。
func saveMCPNewThreadDisabledLocked(uiSt *mcpPageUIState, opts agentconf.Options) bool {
	keys := make([]string, 0, len(uiSt.newThreadDisabled))
	for k, off := range uiSt.newThreadDisabled {
		if off {
			keys = append(keys, k)
		}
	}
	if err := agentconf.SetNewThreadDisabledServers(opts, keys); err != nil {
		uiSt.newThreadDisabledErr = locale.T("setExtMcpSaveNewThreadErr", "err", err.Error())
		return false
	}
	uiSt.newThreadDisabledErr = ""
	return true
}

// startMCPAuth 串行化同一远程服务的授权操作，避免重复行同时触发登录和退出。
func (st *SettingsState) startMCPAuth(serverID string, action func() error) {
	st.mu.Lock()
	if st.mcpAuthBusy[serverID] {
		st.mu.Unlock()
		return
	}
	// 授权会改变登录状态：动作开始前作废缓存，结束时再作废一次，下一帧重新读取。
	if st.mcpAuthBusy == nil {
		st.mcpAuthBusy = make(map[string]bool)
	}
	if st.mcpAuthErr == nil {
		st.mcpAuthErr = make(map[string]string)
	}
	st.mcpAuthBusy[serverID] = true
	delete(st.mcpAuthErr, serverID)
	st.mu.Unlock()
	// 放在锁外执行：可能首次创建页面状态并读取策略文件。
	uiSt := getMCPUIState(st)
	invalidateMCPSignedIn(uiSt, serverID)
	st.publish(settingsDomainMCP)
	go func() {
		err := action()
		invalidateMCPSignedIn(uiSt, serverID)
		uiSt.mu.Lock()
		delete(uiSt.authURLCopiedAt, serverID)
		uiSt.mu.Unlock()
		st.mu.Lock()
		delete(st.mcpAuthBusy, serverID)
		if err != nil {
			st.mcpAuthErr[serverID] = err.Error()
		} else {
			delete(st.mcpAuthErr, serverID)
		}
		st.mu.Unlock()
		st.publish(settingsDomainMCP)
	}()
}

// mcpAuthInspector 是授权过程的可选查看/取消能力：Client 接口不强制要求，
// 实现方（*app.Client）提供后设置页才会显示授权链接、设备码与取消按钮。
// 方法必须在渲染线程上可快速返回：只读已生成的状态，不做网络请求。
type mcpAuthInspector interface {
	MCPAuthURL(serverID string) string
	// MCPDeviceCode 返回设备流进行中的验证码与验证地址，没有设备流会话时 ok 为 false。
	MCPDeviceCode(serverID string) (userCode, verificationURI string, ok bool)
	MCPCancelSignIn(serverID string)
}

// mcpAuthLinkMaxLen 是界面上展示授权链接的最大字符数，超出部分用省略号收尾。
const mcpAuthLinkMaxLen = 80

// mcpAuthLinkDisplay 把过长的授权链接裁到 80 个字符加省略号；复制按钮仍拷完整链接。
func mcpAuthLinkDisplay(link string) string {
	runes := []rune(link)
	if len(runes) <= mcpAuthLinkMaxLen {
		return link
	}
	return string(runes[:mcpAuthLinkMaxLen]) + "…"
}

// markMCPAuthURLCopied 记录「复制链接」的回执时间，供按钮短暂显示「已复制」。
func markMCPAuthURLCopied(st *SettingsState, uiSt *mcpPageUIState, serverID string, at time.Time) {
	uiSt.mu.Lock()
	if uiSt.authURLCopiedAt == nil {
		uiSt.authURLCopiedAt = make(map[string]time.Time)
	}
	uiSt.authURLCopiedAt[serverID] = at
	uiSt.mu.Unlock()
	if st != nil {
		st.publish(settingsDomainMCP)
		reset := func() { st.publish(settingsDomainMCP) }
		if c := ui.Current(); c != nil {
			c.After(1500*time.Millisecond, reset)
		} else {
			time.AfterFunc(1500*time.Millisecond, func() { st.publishIfBound(settingsDomainMCP) })
		}
	}
}

// mcpAuthURLCopyLabel 在复制成功后的 1.5 秒内返回完成文案，超时后自动恢复默认文案。
func mcpAuthURLCopyLabel(uiSt *mcpPageUIState, serverID, idle, copied string) string {
	uiSt.mu.Lock()
	at := uiSt.authURLCopiedAt[serverID]
	uiSt.mu.Unlock()
	if at.IsZero() {
		return idle
	}
	now := time.Now()
	if c := ui.Current(); c != nil {
		now = c.Now()
	}
	if 1500*time.Millisecond-now.Sub(at) <= 0 {
		return idle
	}
	return copied
}

func mcpSourceLabel(agent string) string {
	if strings.EqualFold(agent, "custom") || strings.EqualFold(agent, "mcode") {
		return "mcode"
	}
	return agent
}
