package mcodeui

import (
	"context"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

// customEndpointsPageState 维护自定义 OpenAI 兼容端点页面的交互状态。
type customEndpointsPageState struct {
	endpoints []CustomEndpoint
	loaded    bool
	loading   bool
	err       string
	failedAt  time.Time

	// 表单状态
	editing     bool
	editScope   string // 当前展开的表单归属：custom / magpie；空值按 custom 处理
	editID      string // 为空表示新建，非空为正在编辑的端点 ID
	editName    string
	editBaseURL string
	editMagpie  bool
	editModel   string
	editAPIKey  string
	editEnabled bool
	editErr     string
	saving      bool

	// 人设来源草稿（只有 Magpie 端点用得上）；web key 明文只存在于 editWebKey，
	// 保存成功或取消编辑后立即清空，不写日志、不进任何结果文案。
	editPersonaWebURL string
	editWebKey        string
	editPersonasJSON  string
	editPersonaRules  bool
	editHasWebKey     bool // 编辑已有端点时带入 HasWebKey，仅用于提示是否已保存 web key
	editHasAPIKey     bool // 编辑已有端点时带入 HasAPIKey，仅用于提示是否已保存 API Key

	// Magpie 菜单栏额度供应商草稿
	editQuotaProviders     map[string]bool
	quotaProviderList      []string
	quotaProviderLoading   bool
	quotaProviderErr       string
	quotaProviderLoadedFor string

	// 测试状态
	testing    bool
	testResult *CustomEndpointTestResult
	testErr    string

	// 人设来源测试状态（与连通性测试互不影响）
	personaTestBusy   bool
	personaTestShown  bool
	personaTestErr    string
	personaTestResult PersonaSourceTestResult

	// 删除二次确认状态
	deleteConfirmID string
	deletingID      string
	toggling        bool
}

// 表单归属：自定义 Endpoints 与 Magpie 网关共用同一套表单草稿，用 editScope 区分。
const (
	endpointFormScopeCustom   = "custom"
	endpointFormScopeMagpie   = "magpie"
	customEndpointsRetryDelay = 30 * time.Second
)

// settingsRPCTimeout 是设置页常规 RPC 的超时上限；包级变量便于测试缩短验证超时收尾。
var settingsRPCTimeout = 10 * time.Second

// clearCustomEndpointPersonaDrafts 清空人设来源与额度供应商草稿（含明文 web key）；调用方需持有 st.mu。
func clearCustomEndpointPersonaDrafts(st *SettingsState) {
	st.endpoints.editPersonaWebURL = ""
	st.endpoints.editWebKey = ""
	st.endpoints.editPersonasJSON = ""
	st.endpoints.editPersonaRules = false
	st.endpoints.editHasWebKey = false
	st.endpoints.editHasAPIKey = false
	st.endpoints.editQuotaProviders = nil
	st.endpoints.quotaProviderList = nil
	st.endpoints.quotaProviderLoading = false
	st.endpoints.quotaProviderErr = ""
	st.endpoints.quotaProviderLoadedFor = ""
}

// openCustomEndpointForm 打开端点表单并预填草稿；ep 为 nil 表示新建，scope 决定表单归属。
// Magpie 范围必须置 editMagpie，否则 customEndpointFormEndpoint 会清空人设字段。
// 调用方需持有 st.mu。
func openCustomEndpointForm(st *SettingsState, ep *CustomEndpoint, scope string) {
	clearCustomEndpointPersonaDrafts(st)
	st.endpoints.editing = true
	st.endpoints.editScope = scope
	st.endpoints.editID = ""
	st.endpoints.editName = ""
	st.endpoints.editBaseURL = ""
	st.endpoints.editMagpie = scope == endpointFormScopeMagpie
	st.endpoints.editModel = ""
	st.endpoints.editAPIKey = ""
	st.endpoints.editEnabled = true
	st.endpoints.editErr = ""
	st.endpoints.personaTestShown = false
	st.endpoints.personaTestErr = ""
	st.endpoints.testResult = nil
	st.endpoints.testErr = ""
	st.endpoints.deleteConfirmID = ""
	if ep == nil {
		return
	}
	st.endpoints.editID = ep.ID
	st.endpoints.editName = ep.Name
	st.endpoints.editBaseURL = ep.BaseURL
	// Magpie 标记只由范围决定，避免串到普通端点。
	st.endpoints.editMagpie = scope == endpointFormScopeMagpie
	st.endpoints.editModel = ep.Model
	// 人设来源预填已保存的值，明文 web key 永远留空
	st.endpoints.editPersonaWebURL = ep.PersonaWebURL
	st.endpoints.editPersonasJSON = ep.PersonasJSON
	st.endpoints.editPersonaRules = ep.PersonaRules
	st.endpoints.editHasWebKey = ep.HasWebKey
	st.endpoints.editHasAPIKey = ep.HasAPIKey
	st.endpoints.editQuotaProviders = resolveMagpieQuotaSelection(ep.QuotaProviders)
	st.endpoints.editEnabled = ep.Enabled
}

// closeCustomEndpointForm 收起端点表单并清空草稿（含明文 web key）；调用方需持有 st.mu。
func closeCustomEndpointForm(st *SettingsState) {
	st.endpoints.editing = false
	st.endpoints.editScope = ""
	st.endpoints.editID = ""
	st.endpoints.editName = ""
	st.endpoints.editBaseURL = ""
	st.endpoints.editMagpie = false
	st.endpoints.editModel = ""
	st.endpoints.editAPIKey = ""
	st.endpoints.editErr = ""
	st.endpoints.testResult = nil
	st.endpoints.testErr = ""
	clearCustomEndpointPersonaDrafts(st)
	st.endpoints.personaTestShown = false
	st.endpoints.personaTestErr = ""
}

// customEndpointFormEndpoint 用当前表单草稿组装自定义端点；调用方需持有 st.mu。
// 人设来源只有 Magpie 端点用得上，非 Magpie 端点一律留空（后端也会清掉）。
func customEndpointFormEndpoint(st *SettingsState) CustomEndpoint {
	ep := CustomEndpoint{
		ID:      st.endpoints.editID,
		Name:    strings.TrimSpace(st.endpoints.editName),
		BaseURL: strings.TrimSpace(st.endpoints.editBaseURL),
		Magpie:  st.endpoints.editMagpie,
		Model:   strings.TrimSpace(st.endpoints.editModel),
		Enabled: st.endpoints.editEnabled,
	}
	if ep.Magpie {
		ep.PersonaWebURL = strings.TrimSpace(st.endpoints.editPersonaWebURL)
		ep.PersonasJSON = strings.TrimSpace(st.endpoints.editPersonasJSON)
		ep.PersonaRules = st.endpoints.editPersonaRules
		ep.HasWebKey = st.endpoints.editHasWebKey

		// 先按 quotaProviderList 的顺序取勾选的 id，再追加不在列表里但仍勾选的 id。
		// 结果必须是非 nil 切片，一个都没勾时用空切片，表示一个都不展示。
		selected := make([]string, 0)
		seen := make(map[string]bool)
		for _, id := range st.endpoints.quotaProviderList {
			if st.endpoints.editQuotaProviders != nil && st.endpoints.editQuotaProviders[id] {
				selected = append(selected, id)
				seen[id] = true
			}
		}
		for id, checked := range st.endpoints.editQuotaProviders {
			if checked && !seen[id] {
				selected = append(selected, id)
			}
		}
		ep.QuotaProviders = selected
	}
	return ep
}

// personaWebURLNeedsHTTPSWarning 判断 web 管理地址是否会把 web key 明文发到网络上：
// 明文 http 且主机不是本机回环地址时需要提示改用 https 或 SSH 隧道。
func personaWebURLNeedsHTTPSWarning(raw string) bool {
	rest, ok := strings.CutPrefix(strings.ToLower(strings.TrimSpace(raw)), "http://")
	if !ok {
		return false
	}
	// 去掉路径、查询与片段，只留 authority 部分
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	host := rest
	if h, _, err := net.SplitHostPort(rest); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	switch host {
	case "", "localhost", "127.0.0.1", "::1":
		return false
	}
	return true
}

func (st *SettingsState) customEndpointsClient() Client {
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat != nil {
		return chat.client
	}
	return nil
}

// refreshProviderCatalogAsync 在存在客户端时异步刷新模型目录缓存。
func refreshProviderCatalogAsync(st *SettingsState) {
	if client := st.agyClient(); client != nil {
		go refreshCustomEndpointProviders(st, client)
	}
}

// refreshCustomEndpointProviders 同步会话选择器缓存，避免保存端点后必须重启应用。
func refreshCustomEndpointProviders(st *SettingsState, client Client) {
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat == nil {
		return
	}
	seq := chat.nextProviderCatalogRequest()
	providers, err := client.Providers(context.Background())
	if err != nil || !chat.applyProviderCatalog(seq, providers, st) {
		return
	}
	preferred, _ := chat.recordedProviderPreference()
	chat.mu.Lock()
	found := false
	for _, p := range chat.providers {
		if p.ID == chat.newThreadProvider && p.Available && p.ID != config.ProviderMcode {
			found = true
			break
		}
	}
	if !found {
		chat.newThreadProvider = defaultNewThreadProvider(chat.providers, newThreadProviderContext{threads: chat.threads, stewardThreadID: chat.stewardThreadID(), preferred: preferred})
	}
	chat.mu.Unlock()
}

// loadCustomEndpoints 异步加载自定义端点列表。
func loadCustomEndpoints(st *SettingsState) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.endpoints.loading || (!st.endpoints.failedAt.IsZero() && time.Since(st.endpoints.failedAt) < customEndpointsRetryDelay) {
		st.mu.Unlock()
		return
	}
	st.endpoints.loading = true
	st.endpoints.err = ""
	st.mu.Unlock()
	st.publishIfBound(settingsDomainProviders)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		list, err := client.CustomEndpoints(ctx)
		cancel()
		st.mu.Lock()
		st.endpoints.loading = false
		st.endpoints.loaded = true
		if err != nil {
			st.endpoints.err = err.Error()
			st.endpoints.failedAt = time.Now()
		} else {
			st.endpoints.err = ""
			st.endpoints.failedAt = time.Time{}
			st.endpoints.endpoints = list
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// saveCustomEndpoint 异步保存当前编辑的端点（新建或更新）。
func saveCustomEndpoint(st *SettingsState) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.endpoints.saving || st.endpoints.testing || st.endpoints.toggling || st.endpoints.deletingID != "" {
		st.mu.Unlock()
		return
	}
	ep := customEndpointFormEndpoint(st)
	apiKey := strings.TrimSpace(st.endpoints.editAPIKey)
	// webKey 为空表示保留已保存的 web 管理密钥
	webKey := strings.TrimSpace(st.endpoints.editWebKey)
	st.endpoints.saving = true
	st.endpoints.editErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		saved, err := client.SaveCustomEndpoint(context.Background(), ep, apiKey, webKey)
		if err != nil {
			st.mu.Lock()
			st.endpoints.saving = false
			st.endpoints.editErr = err.Error()
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		list, lErr := client.CustomEndpoints(ctx)
		cancel()
		if !saved.Magpie {
			refreshCustomEndpointProviders(st, client)
		}

		st.mu.Lock()
		st.endpoints.saving = false
		closeCustomEndpointForm(st)
		if lErr != nil {
			st.endpoints.err = lErr.Error()
			st.endpoints.failedAt = time.Now()
		} else {
			st.endpoints.err = ""
			st.endpoints.failedAt = time.Time{}
			st.endpoints.endpoints = list
			st.endpoints.loaded = true
		}
		st.mu.Unlock()
		if saved.Magpie {
			refreshMagpieGatewaySnapshots(st, client)
		} else {
			st.refreshModels()
		}
		st.markSaved()
		st.publish(settingsDomainProviders)
	}()
}

// deleteCustomEndpoint 异步删除指定端点。
func deleteCustomEndpoint(st *SettingsState, id string) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.endpoints.deletingID != "" || st.endpoints.saving || st.endpoints.testing || st.endpoints.toggling {
		st.mu.Unlock()
		return
	}
	st.endpoints.deletingID = id
	st.endpoints.err = ""
	wasMagpie := false
	for _, item := range st.endpoints.endpoints {
		if item.ID == id {
			wasMagpie = item.Magpie
			break
		}
	}
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		err := client.DeleteCustomEndpoint(context.Background(), id)
		if err != nil {
			st.mu.Lock()
			st.endpoints.deletingID = ""
			st.endpoints.err = err.Error()
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		list, lErr := client.CustomEndpoints(ctx)
		cancel()
		if !wasMagpie {
			refreshCustomEndpointProviders(st, client)
		}

		st.mu.Lock()
		st.endpoints.deletingID = ""
		st.endpoints.deleteConfirmID = ""
		if lErr != nil {
			st.endpoints.err = lErr.Error()
			st.endpoints.failedAt = time.Now()
		} else {
			st.endpoints.err = ""
			st.endpoints.failedAt = time.Time{}
			st.endpoints.endpoints = list
			st.endpoints.loaded = true
		}
		if st.endpoints.editID == id {
			closeCustomEndpointForm(st)
		}
		st.mu.Unlock()
		if wasMagpie {
			refreshMagpieGatewaySnapshots(st, client)
		}
		st.publish(settingsDomainProviders)
	}()
}

// toggleCustomEndpointEnabled 异步切换端点启用状态。
func toggleCustomEndpointEnabled(st *SettingsState, ep CustomEndpoint, enabled bool) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	ep.Enabled = enabled
	st.mu.Lock()
	if st.endpoints.saving || st.endpoints.testing || st.endpoints.toggling || st.endpoints.deletingID != "" {
		st.mu.Unlock()
		return
	}
	st.endpoints.toggling = true
	st.endpoints.err = ""
	// 同步正在编辑的草稿，避免随后保存用旧的 editEnabled 覆盖刚切换的值。
	draftEnabled := false
	syncDraft := st.endpoints.editing && st.endpoints.editID == ep.ID
	if syncDraft {
		draftEnabled = st.endpoints.editEnabled
		st.endpoints.editEnabled = enabled
	}
	for i, item := range st.endpoints.endpoints {
		if item.ID == ep.ID {
			st.endpoints.endpoints[i].Enabled = enabled
			break
		}
	}
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		// ep 是列表里读回的完整端点，PersonaWebURL/PersonasJSON/PersonaRules/QuotaProviders 随原值写回；
		// 传空 webKey 表示保留已保存的 web 管理密钥。
		_, err := client.SaveCustomEndpoint(context.Background(), ep, "", "")
		if err != nil {
			st.mu.Lock()
			st.endpoints.toggling = false
			st.endpoints.err = err.Error()
			for i, item := range st.endpoints.endpoints {
				if item.ID == ep.ID {
					st.endpoints.endpoints[i].Enabled = !enabled
					break
				}
			}
			if syncDraft && st.endpoints.editing && st.endpoints.editID == ep.ID {
				st.endpoints.editEnabled = draftEnabled
			}
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), settingsRPCTimeout)
		list, lErr := client.CustomEndpoints(ctx)
		cancel()
		if !ep.Magpie {
			refreshCustomEndpointProviders(st, client)
		}

		st.mu.Lock()
		st.endpoints.toggling = false
		if lErr != nil {
			st.endpoints.err = lErr.Error()
			st.endpoints.failedAt = time.Now()
		} else {
			st.endpoints.err = ""
			st.endpoints.failedAt = time.Time{}
			st.endpoints.endpoints = list
			st.endpoints.loaded = true
		}
		st.mu.Unlock()
		if ep.Magpie {
			refreshMagpieGatewaySnapshots(st, client)
		}
		st.publish(settingsDomainProviders)
	}()
}

// testCustomEndpoint 异步测试端点连通性。
func testCustomEndpoint(st *SettingsState) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.endpoints.testing || st.endpoints.saving || st.endpoints.toggling || st.endpoints.deletingID != "" {
		st.mu.Unlock()
		return
	}
	ep := customEndpointFormEndpoint(st)
	apiKey := strings.TrimSpace(st.endpoints.editAPIKey)
	st.endpoints.testing = true
	st.endpoints.testResult = nil
	st.endpoints.testErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		res, err := client.TestCustomEndpoint(context.Background(), ep, apiKey)
		st.mu.Lock()
		st.endpoints.testing = false
		if err != nil {
			st.endpoints.testErr = err.Error()
			st.endpoints.testResult = nil
		} else {
			st.endpoints.testErr = ""
			st.endpoints.testResult = &res
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// testMagpiePersonas 异步测试当前表单的 Magpie 人设来源，不保存配置。
// ep 用表单草稿组装，webKey 取编辑草稿（为空时后端回落已保存的 web 管理密钥）。
func testMagpiePersonas(st *SettingsState) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.endpoints.personaTestBusy || st.endpoints.testing || st.endpoints.saving || st.endpoints.toggling || st.endpoints.deletingID != "" {
		st.mu.Unlock()
		return
	}
	ep := customEndpointFormEndpoint(st)
	webKey := strings.TrimSpace(st.endpoints.editWebKey)
	st.endpoints.personaTestBusy = true
	st.endpoints.personaTestShown = false
	st.endpoints.personaTestErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		res, err := client.TestMagpiePersonas(context.Background(), ep, webKey)
		st.mu.Lock()
		st.endpoints.personaTestBusy = false
		if err != nil {
			st.endpoints.personaTestErr = err.Error()
			st.endpoints.personaTestShown = false
		} else {
			st.endpoints.personaTestErr = ""
			st.endpoints.personaTestResult = res
			st.endpoints.personaTestShown = true
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// loadMagpieQuotaProviders 异步读取 Magpie 端点卡片上出现的供应商列表。
func loadMagpieQuotaProviders(st *SettingsState, endpointID string) {
	client := st.customEndpointsClient()
	if client == nil || strings.TrimSpace(endpointID) == "" {
		return
	}
	st.mu.Lock()
	if st.endpoints.quotaProviderLoading && st.endpoints.quotaProviderLoadedFor == endpointID {
		st.mu.Unlock()
		return
	}
	st.endpoints.quotaProviderLoading = true
	st.endpoints.quotaProviderErr = ""
	st.endpoints.quotaProviderLoadedFor = endpointID
	st.mu.Unlock()
	st.publishIfBound(settingsDomainProviders)

	go func() {
		list, err := client.MagpieQuotaProviders(context.Background(), endpointID)
		st.mu.Lock()
		if st.endpoints.quotaProviderLoadedFor != endpointID {
			st.mu.Unlock()
			return
		}
		st.endpoints.quotaProviderLoading = false
		if err != nil {
			st.endpoints.quotaProviderErr = err.Error()
			st.endpoints.quotaProviderList = nil
		} else {
			st.endpoints.quotaProviderErr = ""
			st.endpoints.quotaProviderList = list
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// renderPageCustomEndpoints 渲染自定义 OpenAI 兼容端点设置区域。
func renderPageCustomEndpoints(st *SettingsState) {
	st.bindUI(ui.Current())
	st.mu.Lock()
	loaded := st.endpoints.loaded
	loading := st.endpoints.loading
	errText := st.endpoints.err
	st.mu.Unlock()

	// 首次渲染且未加载时触发加载
	if (!loaded || errText != "") && !loading {
		loadCustomEndpoints(st)
	}

	renderSettingsSection("sec-custom-endpoints", locale.T("setExtCustomEndpointsSection"), func() {
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainProviders).Get()
			st.mu.Lock()
			eps := make([]CustomEndpoint, len(st.endpoints.endpoints))
			copy(eps, st.endpoints.endpoints)
			kept := eps[:0]
			for _, ep := range eps {
				if !ep.Magpie {
					kept = append(kept, ep)
				}
			}
			eps = kept
			loaded := st.endpoints.loaded
			loading := st.endpoints.loading
			errText := st.endpoints.err
			editing := st.endpoints.editing && st.endpoints.editScope != endpointFormScopeMagpie
			editID := st.endpoints.editID
			editErr := st.endpoints.editErr
			saving := st.endpoints.saving
			testing := st.endpoints.testing
			var testResult *CustomEndpointTestResult
			if st.endpoints.testResult != nil {
				r := *st.endpoints.testResult
				testResult = &r
			}
			testErr := st.endpoints.testErr
			deleteConfirmID := st.endpoints.deleteConfirmID
			deletingID := st.endpoints.deletingID
			keyDraft := st.endpoints.editAPIKey
			nameDraft, baseDraft, modelDraft := st.endpoints.editName, st.endpoints.editBaseURL, st.endpoints.editModel
			personaTestBusy := st.endpoints.personaTestBusy
			busy := saving || testing || personaTestBusy || st.endpoints.toggling || st.endpoints.deletingID != ""
			st.mu.Unlock()

			// 客户端全局错误显示在区块内
			if errText != "" {
				ui.Row().Key("custom-endpoints-err-row").
					Style(style.Padding(Space4, Space5)).
					Children(func() {
						ui.Text(errText).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Danger))
					})
				renderSettingsDivider("div-custom-endpoints-err")
			}

			// 空列表提示
			if len(eps) == 0 {
				ui.Row().Key("custom-endpoints-empty-row").
					Style(style.Padding(Space4, Space5)).
					Children(func() {
						text := locale.T("setExtCustomEndpointsEmpty")
						if loading || !loaded {
							text = locale.T("setExtLoadingEndpoints")
						}
						ui.Text(text).
							Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
					})
			} else {
				// 端点列表
				for i, ep := range eps {
					if i > 0 {
						renderSettingsDivider(fmt.Sprintf("div-custom-ep-%d", i))
					}
					epVal := ep

					renderCustomEndpointRow("row-custom-ep-"+epVal.ID, epVal.ID, epVal.Name, epVal, busy,
						func(enabled bool) { toggleCustomEndpointEnabled(st, epVal, enabled) },
						func() {
							// 编辑按钮
							editBtn := ui.ButtonBase().Key("btn-edit-ep-"+epVal.ID).
								Label(locale.T("setExtEditItem", "name", epVal.Name)).
								Disabled(busy).
								Style(
									style.Radius(RadiusSM),
									style.Padding(Space1, Space4),
									style.Background(style.Palette.Text.Alpha(0.08)),
									style.Hover(style.Background(style.Palette.Text.Alpha(0.15))),
									style.Cursor(style.CursorPointer),
								)
							focusRing(editBtn)
							editBtn.OnClick(func() {
								epCopy := epVal
								st.mu.Lock()
								openCustomEndpointForm(st, &epCopy, endpointFormScopeCustom)
								st.mu.Unlock()
								st.publish(settingsDomainProviders)
							})
							editBtn.Children(func() {
								ui.Text(locale.T("commonEdit")).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Accent))
							})

							// 删除按钮（需二次确认）
							isConfirm := (deleteConfirmID == epVal.ID)
							delLabel := locale.T("commonDelete")
							if isConfirm {
								delLabel = locale.T("setExtConfirmDelete")
							}
							if deletingID == epVal.ID {
								delLabel = locale.T("setExtDeletingShort")
							}
							var delA11y string
							switch {
							case strings.TrimSpace(epVal.Name) != "" && deletingID == epVal.ID:
								delA11y = locale.T("setExtDeletingItem", "name", epVal.Name)
							case strings.TrimSpace(epVal.Name) != "" && isConfirm:
								delA11y = locale.T("setExtConfirmDeleteItem", "name", epVal.Name)
							case strings.TrimSpace(epVal.Name) != "":
								delA11y = locale.T("setExtDeleteItem", "name", epVal.Name)
							case deletingID == epVal.ID:
								delA11y = delLabel
							default:
								delA11y = locale.T("setExtActionEndpoint", "action", delLabel)
							}
							baseBg := ThemeHover()
							hoverBg := ThemeOverlay(0.15)
							if isConfirm {
								baseBg = ThemeDanger().Alpha(0.12)
								hoverBg = ThemeDanger().Alpha(0.2)
							}
							delBtn := ui.ButtonBase().Key("btn-del-ep-"+epVal.ID).
								Label(delA11y).
								Disabled(busy).
								Style(
									style.Radius(RadiusSM),
									style.Padding(Space1, Space4),
									style.Background(baseBg),
									style.Hover(style.Background(hoverBg)),
									style.Pressed(style.Scale(buttonPressScale)),
									style.Cursor(style.CursorPointer), motionPressScale(false),
								)
							focusRing(delBtn)
							delBtn.OnClick(func() {
								if isConfirm {
									deleteCustomEndpoint(st, epVal.ID)
								} else {
									st.mu.Lock()
									st.endpoints.deleteConfirmID = epVal.ID
									st.mu.Unlock()
									st.publish(settingsDomainProviders)
								}
							})
							delBtn.Children(func() {
								delColor := ThemeSecondaryText()
								if isConfirm {
									delColor = ThemeDanger()
								}
								ui.Text(delLabel).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(delColor))
							})
						})
				}
			}

			// “添加端点”按钮（未在编辑表单时展示）
			if !editing {
				renderSettingsDivider("div-custom-ep-add")
				ui.Row().Key("row-custom-ep-add").
					Style(style.Padding(Space4, Space5)).
					Children(func() {
						addBtn := ui.ButtonBase().Key("btn-add-custom-ep").
							Label(locale.T("setExtAddEndpoint")).
							Disabled(busy).
							Style(
								style.Radius(RadiusSM),
								style.Padding(Space2, Space4),
								style.Background(style.Palette.Text.Alpha(0.08)),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.15))),
								style.Cursor(style.CursorPointer),
							)
						focusRing(addBtn)
						addBtn.OnClick(func() {
							st.mu.Lock()
							openCustomEndpointForm(st, nil, endpointFormScopeCustom)
							st.mu.Unlock()
							st.publish(settingsDomainProviders)
						})
						addBtn.Children(func() {
							ui.Text(locale.T("setExtAddEndpoint")).
								Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Accent))
						})
					})
			} else {
				// 编辑表单展开
				renderSettingsDivider("div-custom-ep-form-start")

				formTitle := locale.T("setExtAddCustomEndpoint")
				if editID != "" {
					formTitle = locale.T("setExtEditCustomEndpoint")
				}
				ui.Row().Key("row-ep-form-title").
					Style(style.Padding(Space4, Space5, Space1, Space5)).
					Children(func() {
						ui.Text(formTitle).
							Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(600), style.TextColor(style.Palette.Text))
					})

				// 1. 名称
				renderSettingRow("row-ep-form-name", locale.T("setExtName"), func() {
					providerDraftInput(st, "input-ep-name", locale.T("setExtEndpointName"), locale.T("setExtEndpointName"), nameDraft, false, func(v string) { st.endpoints.editName = v })
				})

				renderSettingsDivider("div-ep-form-1")

				// 2. BaseURL
				renderSettingRow("row-ep-form-baseurl", locale.T("setExtBaseURL"), func() {
					providerDraftInput(st, "input-ep-baseurl", locale.T("setExtEndpointBaseURL"), "https://host/v1", baseDraft, false, func(v string) { st.endpoints.editBaseURL = v })
				})

				renderSettingsDivider("div-ep-form-2")

				// 3. 默认模型（可选，留空则由端点自动选择）
				renderSettingRow("row-ep-form-model", locale.T("setExtDefaultModel"), func() {
					providerDraftInput(st, "input-ep-model", locale.T("setExtEndpointDefaultModel"), locale.T("setExtEndpointModelPlaceholder"), modelDraft, false, func(v string) { st.endpoints.editModel = v })
				})

				renderSettingsDivider("div-ep-form-3")

				// 4. API Key（编辑已有端点时 Key 框留空并提示“留空则保留已保存的 Key”）
				keyPlaceholder := "API Key"
				if editID != "" {
					keyPlaceholder = locale.T("setExtKeepSavedKeyPlaceholder")
				}
				renderSettingRow("row-ep-form-apikey", locale.T("setExtAPIKey"), func() {
					providerDraftInput(st, "input-ep-apikey", locale.T("setExtEndpointAPIKey"), keyPlaceholder, keyDraft, true, func(v string) { st.endpoints.editAPIKey = v })
				})

				// 测试结果展示
				if testErr != "" {
					renderSettingsDivider("div-ep-form-test-err")
					ui.Row().Key("row-ep-form-test-err").
						Style(style.Padding(Space3, Space5)).
						Children(func() {
							ui.Text(testErr).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
						})
				} else if testResult != nil {
					renderSettingsDivider("div-ep-form-test-res")
					ui.Row().Key("row-ep-form-test-res").
						Style(style.Padding(Space3, Space5)).
						Children(func() {
							if testResult.OK {
								msg := locale.T("setExtConnectSuccessModels", "ms", testResult.Latency.Milliseconds(), "count", len(testResult.Models))
								ui.Text(msg).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Success))
							} else {
								msg := testResult.Message
								if msg == "" {
									msg = locale.T("setExtConnectFailed")
								}
								ui.Text(msg).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
							}
						})
				}

				// 保存表单错误
				if editErr != "" {
					renderSettingsDivider("div-ep-form-edit-err")
					ui.Row().Key("row-ep-form-edit-err").
						Style(style.Padding(Space3, Space5)).
						Children(func() {
							ui.Text(editErr).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
						})
				}

				renderSettingsDivider("div-ep-form-actions")

				// 操作按钮栏：“测试连接”“保存”“取消”
				ui.Row().Key("row-ep-form-buttons").
					Style(style.Padding(Space4, Space5), style.Gap(Space4)).
					Children(func() {
						// 测试连接
						testBtnText := locale.T("setExtTestConnection")
						if testing {
							testBtnText = locale.T("setExtTesting")
						}
						testBtn := ui.ButtonBase().Key("btn-ep-test").
							Label(testBtnText).
							Style(
								style.Radius(RadiusSM),
								style.Padding(Space2, Space4),
								style.Background(style.Palette.Text.Alpha(0.08)),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.15))),
								style.Cursor(style.CursorPointer),
							).Disabled(busy).
							OnClick(func() {
								if !testing {
									testCustomEndpoint(st)
								}
							})
						focusRing(testBtn)
						testBtn.Children(func() {
							ui.Text(testBtnText).
								Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text))
						})

						// 保存按钮
						saveBtnText := locale.T("commonSave")
						if saving {
							saveBtnText = locale.T("setExtSaving")
						}
						saveBtn := ui.ButtonBase().Key("btn-ep-save").
							Label(saveBtnText).
							Style(
								style.Radius(RadiusSM),
								style.Padding(Space2, Space4),
								style.Background(style.Palette.Accent),
								style.Hover(style.Background(style.Palette.Accent.Alpha(0.85))),
								style.Cursor(style.CursorPointer),
							).Disabled(busy).
							OnClick(func() {
								if !saving {
									saveCustomEndpoint(st)
								}
							})
						focusRing(saveBtn)
						saveBtn.Children(func() {
							ui.Text(saveBtnText).
								Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.AccentText))
						})

						// 取消按钮
						cancelBtn := ui.ButtonBase().Key("btn-ep-cancel").
							Label(locale.T("commonCancel")).
							Style(
								style.Radius(RadiusSM),
								style.Padding(Space2, Space4),
								style.Background(style.Palette.Text.Alpha(0.08)),
								style.Hover(style.Background(style.Palette.Text.Alpha(0.15))),
								style.Cursor(style.CursorPointer),
							).Disabled(busy)
						focusRing(cancelBtn)
						cancelBtn.OnClick(func() {
							st.mu.Lock()
							closeCustomEndpointForm(st)
							st.mu.Unlock()
							st.publish(settingsDomainProviders)
						})
						cancelBtn.Children(func() {
							ui.Text(locale.T("commonCancel")).
								Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
						})
					})
			}
		})
	})
}

func presetProviderHasAPIKey(p ProviderSetting) bool {
	return p.HasAPIKey
}

func apiProviderStatusText(enabled, hasKey bool) string {
	if !enabled {
		return locale.T("setExtDisabled")
	}
	if !hasKey {
		return locale.T("setExtNoAPIKeyConfigured")
	}
	return locale.T("setExtConfigured")
}

// apiProviderListEntries 返回预置和普通自定义供应商的快照。
func apiProviderListEntries(st *SettingsState) []providerListEntry {
	st.mu.Lock()
	presets := append([]ProviderSetting(nil), st.presets.items...)
	endpoints := append([]CustomEndpoint(nil), st.endpoints.endpoints...)
	loadPresets := !st.presets.loaded && !st.presets.loading
	loadEndpoints := (!st.endpoints.loaded || st.endpoints.err != "") && !st.endpoints.loading
	presetBusy := st.presets.saving
	endpointBusy := st.endpoints.saving || st.endpoints.testing || st.endpoints.toggling || st.endpoints.deletingID != ""
	st.mu.Unlock()
	if loadPresets {
		loadPresetProviders(st)
	}
	if loadEndpoints {
		loadCustomEndpoints(st)
	}
	entries := make([]providerListEntry, 0, len(presets)+len(endpoints))
	for _, p := range presets {
		if p.Kind != "api" {
			continue
		}
		p := p
		entries = append(entries, providerListEntry{Kind: "preset", ID: p.ID, Name: p.Name, Status: apiProviderStatusText(p.Enabled, presetProviderHasAPIKey(p)), Enabled: p.Enabled, CanToggle: !presetBusy, Toggle: func(enabled bool) { togglePresetProviderEnabled(st, p, enabled) }})
	}
	for _, ep := range endpoints {
		if ep.Magpie {
			continue
		}
		ep := ep
		entries = append(entries, providerListEntry{Kind: "custom", ID: ep.ID, Name: ep.Name, Status: apiProviderStatusText(ep.Enabled, ep.HasAPIKey), Enabled: ep.Enabled, CanToggle: !endpointBusy, Toggle: func(enabled bool) { toggleCustomEndpointEnabled(st, ep, enabled) }})
	}
	return entries
}

// providerDraftInput 从草稿快照初始化控件；清空输入也写回草稿。
func providerDraftInput(st *SettingsState, key, label, placeholder string, value string, password bool, set func(string), domains ...settingsDomain) {
	TextField(TextFieldProps{
		Key:         key + "-input",
		Label:       locale.T("setCoreEditLabel", "title", label),
		Placeholder: placeholder,
		Value:       ui.NewSignal(value),
		Width:       settingsTextFieldWidth,
		Password:    password,
		OnChange: func(v string) {
			st.mu.Lock()
			set(v)
			st.mu.Unlock()
			if len(domains) > 0 {
				st.publish(domains...)
			}
		},
	})
}

// providerDefaultPlaceholder 用供应商默认值当占位符；没有默认值时说明可以留空。
func providerDefaultPlaceholder(defaultValue string) string {
	if strings.TrimSpace(defaultValue) == "" {
		return locale.T("setExtProviderDefaultPlaceholder")
	}
	return defaultValue
}

func providerSheetButton(key, label string, disabled bool, action func()) {
	providerSheetButtonWithColor(key, label, disabled, style.Palette.Text, action)
}

func providerSheetButtonWithColor(key, label string, disabled bool, textColor style.Color, action func()) {
	b := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
		style.Radius(RadiusSM),
		style.Padding(Space2, Space4),
		style.Background(style.Palette.Text.Alpha(0.08)),
		style.Hover(style.Background(style.Palette.Text.Alpha(0.15))),
		style.Cursor(style.CursorPointer),
	)
	focusRing(b)
	b.OnClick(func() {
		action()
	})
	b.Children(func() { ui.Text(label).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(textColor)) })
}

func providerSheetPrimaryButton[D ui.BoolValue](key, label string, disabled D, action func()) {
	b := ui.ButtonBase().Key(key).Label(label).Disabled(disabled).Style(
		style.Radius(RadiusSM),
		style.Padding(Space2, Space4),
		style.Background(style.Palette.Accent),
		style.Hover(style.Background(style.Palette.Accent.Alpha(0.85))),
		style.Cursor(style.CursorPointer),
	)
	focusRing(b)
	b.OnClick(func() {
		action()
	})
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.AccentText))
	})
}

// apiProviderSheetState 是 API 供应商面板一帧的状态快照；草稿字段来自编辑态，避免与后台保存竞争。
type apiProviderSheetState struct {
	provider ProviderSetting
	endpoint CustomEndpoint
	name     string
	base     string
	model    string
	key      string
	busy     bool
	errText  string
	testErr  string
	testing  bool
	confirm  bool
	result   *CustomEndpointTestResult
	credits  ProviderCredits
}

// apiProviderSheetStateFor 取供应商快照并初始化草稿。副作用幂等：每帧调用不会覆盖用户正在编辑的草稿。
func apiProviderSheetStateFor(st *SettingsState, kind, id string) (apiProviderSheetState, bool) {
	var state apiProviderSheetState
	st.mu.Lock()
	found := false
	if kind == "preset" {
		for _, item := range st.presets.items {
			if item.ID == id && item.Kind == "api" {
				state.provider = item
				found = true
				break
			}
		}
		if found && st.presets.editingID != id {
			st.presets.editingID, st.presets.baseURLDraft, st.presets.modelDraft = id, state.provider.BaseURL, state.provider.Model
			st.presets.apiKeyDraft, st.presets.saveErr = "", ""
		}
	} else if kind == "custom" {
		for _, item := range st.endpoints.endpoints {
			if item.ID == id && !item.Magpie {
				state.endpoint = item
				found = true
				break
			}
		}
		if found && (!st.endpoints.editing || st.endpoints.editScope != endpointFormScopeCustom || st.endpoints.editID != id) {
			openCustomEndpointForm(st, &state.endpoint, endpointFormScopeCustom)
		}
	}
	if !found {
		st.mu.Unlock()
		return apiProviderSheetState{}, false
	}
	state.credits = st.providerRows.credits[id]
	state.base, state.model, state.key, state.name = st.presets.baseURLDraft, st.presets.modelDraft, st.presets.apiKeyDraft, ""
	state.busy, state.errText = st.presets.saving, st.presets.saveErr
	if kind == "custom" {
		state.base, state.model, state.key, state.name = st.endpoints.editBaseURL, st.endpoints.editModel, st.endpoints.editAPIKey, st.endpoints.editName
		state.busy = st.endpoints.saving || st.endpoints.testing || st.endpoints.toggling || st.endpoints.deletingID != "" || st.endpoints.personaTestBusy
		state.errText, state.testErr, state.testing = st.endpoints.editErr, st.endpoints.testErr, st.endpoints.testing
		if state.errText == "" {
			state.errText = st.endpoints.err
		}
		state.confirm = st.endpoints.deleteConfirmID == id
		if st.endpoints.testResult != nil {
			r := *st.endpoints.testResult
			state.result = &r
		}
	}
	st.mu.Unlock()
	return state, true
}

// apiProviderNeedsEndpointFields 判断 API 供应商是否需要 BaseURL 与默认模型输入：
// Anthropic 只有 API Key；OpenAI、自定义端点和带默认端点的预设可以编辑地址与模型。
func apiProviderNeedsEndpointFields(st *SettingsState, kind, id string) bool {
	// Anthropic 只保存 API Key，后端不保存地址与模型；即使预设带默认端点也不显示这两个字段。
	if kind == "preset" && id == "anthropic" {
		return false
	}
	if kind == "custom" || (kind == "preset" && id == "openai") {
		return true
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, item := range st.presets.items {
		if item.ID == id {
			return strings.TrimSpace(item.DefaultBaseURL) != "" || strings.TrimSpace(item.BaseURL) != ""
		}
	}
	return true
}

// apiProviderSheetSections 返回 API 供应商面板的分节；状态、凭据与默认模型合在同一张卡片平铺。
func apiProviderSheetSections(st *SettingsState, kind, id string) []providerSheetSection {
	needsEndpoint := apiProviderNeedsEndpointFields(st, kind, id)
	return []providerSheetSection{
		{
			ID:    "sec-provider-account",
			Title: locale.T("setExtAccounts"),
			Render: func(st *SettingsState) {
				st.bindUI(ui.Current())
				state, ok := apiProviderSheetStateFor(st, kind, id)
				if !ok {
					return
				}
				renderSettingsSection("sec-provider-account", "", func() {
					rowIndex := 0
					nextRow := func(divKey string, render func()) {
						if rowIndex > 0 {
							renderSettingsDivider(divKey)
						}
						render()
						rowIndex++
					}
					if providerSheetHasStatusRow(st, kind, id) {
						nextRow("div-provider-status", func() {
							renderProviderSheetStatusRow(st, kind, id)
						})
					}
					if kind == "custom" {
						nextRow("div-ep-form-name", func() {
							renderSettingRow("row-ep-form-name", locale.T("setExtName"), func() {
								providerDraftInput(st, "input-ep-sheet-name", locale.T("setExtEndpointName"), locale.T("setExtEndpointName"), state.name, false, func(v string) { st.endpoints.editName = v })
							})
						})
						nextRow("div-ep-form-baseurl", func() {
							renderSettingRow("row-ep-form-baseurl", locale.T("setExtBaseURL"), func() {
								providerDraftInput(st, "input-ep-sheet-baseurl", locale.T("setExtEndpointBaseURL"), "https://host/v1", state.base, false, func(v string) { st.endpoints.editBaseURL = v })
							})
						})
						nextRow("div-ep-form-model", func() {
							renderSettingRow("row-ep-form-model", locale.T("setExtDefaultModel"), func() {
								providerDraftInput(st, "input-ep-sheet-model", locale.T("setExtEndpointDefaultModel"), locale.T("setExtDefaultModel"), state.model, false, func(v string) { st.endpoints.editModel = v })
							})
						})
						nextRow("div-ep-form-apikey", func() {
							renderSettingRow("row-ep-form-apikey", locale.T("setExtAPIKey"), func() {
								providerDraftInput(st, "input-ep-sheet-apikey", locale.T("setExtEndpointAPIKey"), locale.T("setExtKeepSavedKeyPlaceholder"), state.key, true, func(v string) { st.endpoints.editAPIKey = v })
							})
						})
						return
					}
					if needsEndpoint {
						nextRow("div-preset-form-baseurl", func() {
							renderSettingRow("row-preset-form-baseurl", locale.T("setExtBaseURL"), func() {
								providerDraftInput(st, "input-preset-sheet-baseurl", locale.T("setExtPresetBaseURL"), providerDefaultPlaceholder(state.provider.DefaultBaseURL), state.base, false, func(v string) { st.presets.baseURLDraft = v })
							})
						})
						nextRow("div-preset-form-model", func() {
							renderSettingRow("row-preset-form-model", locale.T("setExtDefaultModel"), func() {
								providerDraftInput(st, "input-preset-sheet-model", locale.T("setExtPresetDefaultModel"), providerDefaultPlaceholder(state.provider.DefaultModel), state.model, false, func(v string) { st.presets.modelDraft = v })
							})
						})
					}
					nextRow("div-preset-form-apikey", func() {
						renderSettingRow("row-preset-form-apikey", locale.T("setExtAPIKey"), func() {
							providerDraftInput(st, "input-preset-sheet-apikey", locale.T("setExtPresetAPIKey"), locale.T("setExtKeepSavedKeyPlaceholder"), state.key, true, func(v string) { st.presets.apiKeyDraft = v })
						})
					})
					renderProviderBalancePanel(st, id)
					breakdownMemo := ui.NewMemo(func() string {
						st.domainSignal(settingsDomainProviders).Get()
						cur, ok := apiProviderSheetStateFor(st, kind, id)
						if !ok {
							return ""
						}
						return cur.credits.BreakdownText
					})
					ui.Show(func() bool { return breakdownMemo.Get() != "" }, func() {
						renderSettingsDivider("div-provider-balance-breakdown")
						renderSettingRow("row-provider-balance-breakdown", locale.T("setExtBalanceBreakdown"), func() {
							ui.Text(breakdownMemo.Get).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
						})
					})
				})
			},
		},
	}
}

func renderAPIProviderSheetFooter(st *SettingsState, kind, id string) {
	st.bindUI(ui.Current())
	type footerStatusKey struct {
		kind string // "", "err", "ok", "fail"
		text string
	}
	type footerActionsKey struct {
		ok      bool
		busy    bool
		testing bool
		confirm bool
	}
	ui.DynamicOn(func() footerStatusKey {
		st.domainSignal(settingsDomainProviders).Get()
		state, ok := apiProviderSheetStateFor(st, kind, id)
		if !ok {
			return footerStatusKey{}
		}
		switch {
		case state.errText != "":
			return footerStatusKey{kind: "err", text: state.errText}
		case state.testErr != "":
			return footerStatusKey{kind: "err", text: state.testErr}
		case state.result != nil && state.result.OK:
			return footerStatusKey{kind: "ok", text: locale.T("setExtLatencyModels", "ms", state.result.Latency.Milliseconds(), "count", len(state.result.Models))}
		case state.result != nil:
			msg := state.result.Message
			if msg == "" {
				msg = locale.T("setExtConnectFailed")
			}
			return footerStatusKey{kind: "fail", text: msg}
		default:
			return footerStatusKey{}
		}
	}, func(k footerStatusKey) {
		ui.Column().Key("provider-sheet-status").
			Children(func() {
				switch k.kind {
				case "err", "fail":
					ui.Text(k.text).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.SingleLine(true))
				case "ok":
					ui.Row().Key("provider-sheet-status-ok").
						Style(style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Success))
							ui.Text(k.text).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
						})
				}
			})
	})
	ui.DynamicOn(func() footerActionsKey {
		st.domainSignal(settingsDomainProviders).Get()
		state, ok := apiProviderSheetStateFor(st, kind, id)
		if !ok {
			return footerActionsKey{}
		}
		return footerActionsKey{ok: true, busy: state.busy, testing: state.testing, confirm: state.confirm}
	}, func(k footerActionsKey) {
		if !k.ok {
			return
		}
		state, ok := apiProviderSheetStateFor(st, kind, id)
		if !ok {
			return
		}
		ui.Row().Key("provider-sheet-actions").
			Style(style.Grow(1), style.Align(style.Center), style.Gap(Space4)).
			Children(func() {
				if kind == "custom" {
					label := locale.T("commonDelete")
					if k.confirm {
						label = locale.T("setExtConfirmDelete")
					}
					providerSheetButtonWithColor("provider-sheet-delete", label, k.busy, style.Palette.Danger, func() {
						if k.confirm {
							deleteCustomEndpoint(st, id)
							return
						}
						st.mu.Lock()
						st.endpoints.deleteConfirmID = id
						st.mu.Unlock()
						st.publish(settingsDomainProviders)
					})
				}
				ui.Box().Key("provider-sheet-footer-spacer").Style(style.Grow(1))
				providerSheetButton("provider-sheet-cancel", locale.T("commonCancel"), k.busy, func() {
					st.mu.Lock()
					if kind == "custom" {
						closeCustomEndpointForm(st)
						st.endpoints.deleteConfirmID = ""
					} else {
						st.presets.editingID = ""
						st.presets.apiKeyDraft = ""
					}
					st.mu.Unlock()
					closeSettingsSheet(st)
				})
				if kind == "custom" {
					label := locale.T("setExtTestConnection")
					if k.testing {
						label = locale.T("setExtTesting")
					}
					providerSheetButton("provider-sheet-test", label, k.busy, func() { testCustomEndpoint(st) })
				}
				label := locale.T("commonSave")
				if k.busy && !k.testing {
					label = locale.T("setExtSaving")
				}
				providerSheetPrimaryButton("provider-sheet-save", label, k.busy, func() {
					if kind == "custom" {
						saveCustomEndpoint(st)
					} else {
						savePresetProvider(st, state.provider)
					}
				})
			})
	})
}

// renderAPIProviderSheetSections 整块堆叠，仅供测试与调试；生产路径由 providerSheet 外壳按节渲染。
func renderAPIProviderSheetSections(st *SettingsState, kind, id string) {
	st.bindUI(ui.Current())
	if _, ok := apiProviderSheetStateFor(st, kind, id); !ok {
		return
	}
	for _, def := range apiProviderSheetSections(st, kind, id) {
		def.Render(st)
	}
	renderAPIProviderSheetFooter(st, kind, id)
}

func providerAddAvailablePresets(presets []ProviderSetting) []ProviderSetting {
	var available []ProviderSetting
	for _, item := range presets {
		if item.Kind != "api" || presetProviderHasAPIKey(item) || strings.EqualFold(strings.TrimSpace(item.ID), "magpie") {
			continue
		}
		available = append(available, item)
	}
	return available
}

func providerAddSelectedPreset(available []ProviderSetting, selected string) (*ProviderSetting, int) {
	if len(available) == 0 {
		return nil, 0
	}
	for i := range available {
		if available[i].ID == selected {
			p := available[i]
			return &p, i
		}
	}
	p := available[0]
	return &p, 0
}

func renderProviderAddSheetBody(st *SettingsState, cliCandidates func() []providerListEntry) {
	st.bindUI(ui.Current())
	if cliCandidates == nil {
		cliCandidates = func() []providerListEntry { return nil }
	}
	type addBodyKey struct {
		kind           int
		customMode     bool
		selected       string
		availableCount int
		errText        string
		cliCount       int
	}
	ui.DynamicOn(func() addBodyKey {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		kind := st.presets.addType
		selected := st.presets.addPresetID
		presets := append([]ProviderSetting(nil), st.presets.items...)
		available := providerAddAvailablePresets(presets)
		customMode := kind == 2 || (kind == 1 && len(available) == 0)
		errText := st.endpoints.editErr
		if kind == 1 && !customMode {
			errText = st.presets.saveErr
		}
		st.mu.Unlock()
		return addBodyKey{
			kind:           kind,
			customMode:     customMode,
			selected:       selected,
			availableCount: len(available),
			errText:        errText,
			cliCount:       len(cliCandidates()),
		}
	}, func(addBodyKey) {
		renderProviderAddForm(st, cliCandidates)
	})
}

func renderProviderAddForm(st *SettingsState, cliCandidates func() []providerListEntry) {
	st.mu.Lock()
	kind := st.presets.addType
	selected := st.presets.addPresetID
	presets := append([]ProviderSetting(nil), st.presets.items...)
	available := providerAddAvailablePresets(presets)
	customMode := kind == 2 || (kind == 1 && len(available) == 0)
	if kind == 1 && len(available) > 0 {
		if chosen, _ := providerAddSelectedPreset(available, selected); chosen != nil && chosen.ID != selected {
			st.presets.addPresetID = chosen.ID
			st.presets.baseURLDraft = chosen.BaseURL
			st.presets.modelDraft = chosen.Model
			selected = chosen.ID
		}
	}
	if customMode && (!st.endpoints.editing || st.endpoints.editScope != endpointFormScopeCustom) {
		openCustomEndpointForm(st, nil, endpointFormScopeCustom)
	}
	load := !st.presets.loaded && !st.presets.loading
	name, base, model, key := st.endpoints.editName, st.endpoints.editBaseURL, st.endpoints.editModel, st.endpoints.editAPIKey
	presetKey := st.presets.apiKeyDraft
	busy := st.endpoints.saving
	if kind == 1 && !customMode {
		busy = st.presets.saving
	}
	st.mu.Unlock()
	if load {
		loadPresetProviders(st)
	}
	choice := kind
	if choice == 2 {
		choice = 1
	}
	renderSettingsSection("sec-provider-add", "", func() {
		renderSettingRow("row-provider-add-type", locale.T("setExtType"), func() {
			choiceFunc(
				[]string{locale.T("setExtAgents"), "API Key"},
				func(*SettingsState) (int, bool) { return choice, false },
				func(st *SettingsState, index int) {
					st.mu.Lock()
					if st.presets.addType == 2 && index == 1 {
						st.presets.addType = 1
						st.presets.addPresetID = ""
						st.presets.apiKeyDraft = ""
						st.presets.saveErr = ""
						closeCustomEndpointForm(st)
					} else {
						if st.presets.addType == 2 {
							closeCustomEndpointForm(st)
						}
						st.presets.addType = index
						st.presets.addPresetID = ""
						st.presets.apiKeyDraft = ""
						st.presets.saveErr = ""
						st.endpoints.editErr = ""
					}
					st.mu.Unlock()
					st.publish(settingsDomainProviders)
				},
			).render(st, setting{ID: "provider-add-type", Title: locale.T("setExtType")})
		})

		switch kind {
		case 0:
			for _, entry := range cliCandidates() {
				if entry.Enabled {
					continue
				}
				e := entry
				renderSettingsDivider("div-provider-add-cli-" + e.ID)
				renderSettingRow("row-provider-add-cli-"+e.ID, e.Name, func() {
					providerSheetButton("provider-add-cli-"+e.ID, locale.T("setExtEnableItem", "name", e.Name), e.Locked || !e.CanToggle || e.Toggle == nil, func() { e.Toggle(true) })
				})
			}
		case 1, 2:
			presetOptions := make([]string, 0, len(available)+1)
			for _, p := range available {
				presetOptions = append(presetOptions, p.Name)
			}
			presetOptions = append(presetOptions, locale.T("setExtCustomEndpoint"))
			_, presetIdx := providerAddSelectedPreset(available, selected)
			if customMode {
				presetIdx = len(available)
			}
			renderSettingsDivider("div-provider-add-preset")
			// 沿用 row-provider-add-preset- 前缀以匹配 settings.go 的搜索定位分支。
			renderSettingRow("row-provider-add-preset-select", locale.T("setExtPreset"), func() {
				choiceFunc(
					presetOptions,
					func(*SettingsState) (int, bool) { return presetIdx, busy },
					func(st *SettingsState, idx int) {
						st.mu.Lock()
						if idx >= len(available) {
							st.presets.addType = 2
							st.presets.addPresetID = ""
							st.presets.apiKeyDraft = ""
							st.presets.saveErr = ""
							openCustomEndpointForm(st, nil, endpointFormScopeCustom)
						} else {
							p := available[idx]
							if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeCustom {
								closeCustomEndpointForm(st)
							}
							st.presets.addType = 1
							st.presets.addPresetID = p.ID
							st.presets.baseURLDraft = p.BaseURL
							st.presets.modelDraft = p.Model
							st.presets.apiKeyDraft = ""
							st.presets.saveErr = ""
						}
						st.mu.Unlock()
						st.publish(settingsDomainProviders)
					},
				).render(st, setting{ID: "provider-add-preset", Title: locale.T("setExtPreset")})
			})

			if customMode {
				renderSettingsDivider("div-provider-add-name")
				renderSettingRow("row-provider-add-name", locale.T("setExtName"), func() {
					providerDraftInput(st, "provider-add-name", locale.T("setExtEndpointName"), locale.T("setExtEndpointName"), name, false, func(v string) { st.endpoints.editName = v })
				})
				renderSettingsDivider("div-provider-add-baseurl")
				renderSettingRow("row-provider-add-baseurl", locale.T("setExtBaseURL"), func() {
					providerDraftInput(st, "provider-add-baseurl", locale.T("setExtEndpointBaseURL"), "https://api.example.com/v1", base, false, func(v string) { st.endpoints.editBaseURL = v })
				})
				renderSettingsDivider("div-provider-add-model")
				renderSettingRow("row-provider-add-model", locale.T("setExtDefaultModel"), func() {
					providerDraftInput(st, "provider-add-model", locale.T("setExtEndpointDefaultModel"), locale.T("setExtDefaultModel"), model, false, func(v string) { st.endpoints.editModel = v })
				})
				renderSettingsDivider("div-provider-add-apikey")
				renderSettingRow("row-provider-add-apikey", locale.T("setExtAPIKey"), func() {
					providerDraftInput(st, "provider-add-key", locale.T("setExtEndpointAPIKey"), "API Key", key, true, func(v string) { st.endpoints.editAPIKey = v })
				})
			} else if chosen, _ := providerAddSelectedPreset(available, selected); chosen != nil {
				renderSettingsDivider("div-provider-add-apikey")
				renderSettingRow("row-provider-add-apikey", locale.T("setExtAPIKey"), func() {
					providerDraftInput(st, "provider-add-preset-key", locale.T("setExtPresetAPIKey"), "API Key", presetKey, true, func(v string) {
						st.presets.apiKeyDraft = v
					}, settingsDomainSave)
				})
			}
		}

		st.mu.Lock()
		errText := st.endpoints.editErr
		if kind == 1 && !customMode {
			errText = st.presets.saveErr
		}
		st.mu.Unlock()
		if errText != "" {
			renderSettingsDivider("div-provider-add-err")
			ui.Row().Key("row-provider-add-err").
				Style(style.Padding(settingsRowPadY, settingsRowPadX)).
				Children(func() {
					ui.Text(errText).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				})
		}
	})
}

func renderProviderAddSheetFooter(st *SettingsState) {
	st.bindUI(ui.Current())
	type addFooterKey struct {
		kind     int
		isCustom bool
		chosenID string
	}
	ui.DynamicOn(func() addFooterKey {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		kind := st.presets.addType
		chosen, _ := providerAddSelectedPreset(providerAddAvailablePresets(st.presets.items), st.presets.addPresetID)
		st.mu.Unlock()
		chosenID := ""
		if chosen != nil {
			chosenID = chosen.ID
		}
		return addFooterKey{kind: kind, isCustom: kind == 2 || chosen == nil, chosenID: chosenID}
	}, func(k addFooterKey) {
		if k.kind == 0 {
			return
		}
		ui.Box().Key("provider-add-footer-spacer").Style(style.Grow(1))
		if k.isCustom {
			providerSheetPrimaryButton("provider-add-custom-save", locale.T("commonAdd"), func() bool {
				st.domainSignal(settingsDomainProviders).Get()
				st.mu.Lock()
				defer st.mu.Unlock()
				return st.endpoints.saving
			}, func() { saveCustomEndpoint(st) })
			return
		}
		st.mu.Lock()
		chosen, _ := providerAddSelectedPreset(providerAddAvailablePresets(st.presets.items), st.presets.addPresetID)
		st.mu.Unlock()
		if chosen == nil {
			return
		}
		p := *chosen
		p.Enabled = true
		providerSheetPrimaryButton("provider-add-preset-save", locale.T("commonAdd"), func() bool {
			st.domainSignal(settingsDomainProviders).Get()
			st.domainSignal(settingsDomainSave).Get()
			st.mu.Lock()
			defer st.mu.Unlock()
			return st.presets.saving || strings.TrimSpace(st.presets.apiKeyDraft) == ""
		}, func() { savePresetProvider(st, p) })
	})
}

// presetProvidersState 维护「API 供应商」预设区域的交互状态。
type presetProvidersState struct {
	addType     int
	addPresetID string
	loaded      bool
	loading     bool
	items       []ProviderSetting

	// 表单状态
	editingID    string
	baseURLDraft string
	modelDraft   string
	apiKeyDraft  string
	saving       bool
	saveErr      string
}

// presetProviderItems 过滤出 Kind == "api" 的预设供应商，保持后端返回顺序。
func presetProviderItems(list []ProviderSetting) []ProviderSetting {
	items := make([]ProviderSetting, 0, len(list))
	for _, s := range list {
		if s.Kind == "api" {
			items = append(items, s)
		}
	}
	return items
}

// loadPresetProviders 异步加载 API 预设供应商列表。
func loadPresetProviders(st *SettingsState) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.presets.loading {
		st.mu.Unlock()
		return
	}
	st.presets.loading = true
	st.mu.Unlock()
	st.publishIfBound(settingsDomainProviders)

	go func() {
		list, err := client.ProviderSettings(context.Background())
		st.mu.Lock()
		st.presets.loading = false
		st.presets.loaded = true
		if err == nil {
			st.presets.items = presetProviderItems(list)
			st.presets.saveErr = ""
		} else {
			st.presets.saveErr = err.Error()
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// savePresetProvider 异步保存预设供应商的 BaseURL、模型与可选的新 API Key；
// 地址、模型与密钥在点击保存时读取草稿；密钥留空时保留已保存的值。
func savePresetProvider(st *SettingsState, s ProviderSetting) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	st.mu.Lock()
	if st.presets.saving {
		st.mu.Unlock()
		return
	}
	s.BaseURL = strings.TrimSpace(st.presets.baseURLDraft)
	s.Model = strings.TrimSpace(st.presets.modelDraft)
	apiKey := strings.TrimSpace(st.presets.apiKeyDraft)
	st.presets.saving = true
	st.presets.saveErr = ""
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		_, err := client.SaveProviderSetting(context.Background(), s, apiKey)
		if err != nil {
			st.mu.Lock()
			st.presets.saving = false
			st.presets.saveErr = err.Error()
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
			return
		}

		list, lErr := client.ProviderSettings(context.Background())
		refreshCustomEndpointProviders(st, client)

		st.mu.Lock()
		st.presets.saving = false
		st.presets.editingID = ""
		st.presets.baseURLDraft = ""
		st.presets.modelDraft = ""
		st.presets.apiKeyDraft = ""
		st.presets.saveErr = ""
		if lErr == nil {
			st.presets.items = presetProviderItems(list)
			st.presets.loaded = true
		}
		st.mu.Unlock()
		st.refreshModels()
		st.markSaved()
		st.publish(settingsDomainProviders)
	}()
}

// togglePresetProviderEnabled 异步切换预设供应商启用状态（apiKey 传空表示保留已保存的 Key）。
func togglePresetProviderEnabled(st *SettingsState, s ProviderSetting, enabled bool) {
	client := st.customEndpointsClient()
	if client == nil {
		return
	}
	s.Enabled = enabled
	st.mu.Lock()
	if st.presets.saving {
		st.mu.Unlock()
		return
	}
	for i, item := range st.presets.items {
		if item.ID == s.ID {
			st.presets.items[i].Enabled = enabled
			break
		}
	}
	st.mu.Unlock()
	st.publish(settingsDomainProviders)

	go func() {
		_, err := client.SaveProviderSetting(context.Background(), s, "")
		if err != nil {
			st.mu.Lock()
			st.presets.saveErr = err.Error()
			for i, item := range st.presets.items {
				if item.ID == s.ID {
					st.presets.items[i].Enabled = !enabled
					break
				}
			}
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
			return
		}

		list, lErr := client.ProviderSettings(context.Background())
		refreshCustomEndpointProviders(st, client)

		st.mu.Lock()
		if lErr == nil {
			st.presets.items = presetProviderItems(list)
			st.presets.loaded = true
		}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
	}()
}

// renderCustomEndpointRow 渲染单个自定义端点的行头部：左侧图标 + 名称 + 一行状态摘要
// （与 API Key 型 Provider 同一套文案），右侧固定列宽的启用开关与操作区。
// extra 为调用方追加的状态行（如 Magpie 网关的连通状态）。
func renderCustomEndpointRow(key, id, name string, ep CustomEndpoint, disabled bool, toggle func(enabled bool), controls func(), extra ...string) {
	status := providerStatusSummary(providerStatusInput{Kind: providerKindAPIKey, HasAPIKey: ep.HasAPIKey})
	summaryColor := ThemeSecondaryText()
	if !status.Ready {
		summaryColor = ThemeWarning()
	}
	// 端点地址与模型名单独占一行，便于识别当前指向哪个服务。
	endpointText := ep.BaseURL
	if model := strings.TrimSpace(ep.Model); model != "" {
		endpointText += " · " + model
	}
	ui.Row().Key(key).
		Style(style.Padding(Space4, Space5), style.Gap(Space5), style.Align(style.Center)).
		Children(func() {
			ui.Row().Key(key+"-info").
				Style(style.Grow(1), style.MinWidth(160), style.Gap(Space4), style.Align(style.Center)).
				Children(func() {
					ui.Icon(ProviderIcon(id)).
						Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.TextMuted))
					ui.Column().Key(key + "-texts").
						Style(style.Gap(Space1)).
						Children(func() {
							ui.Text(name).
								Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true))
							ui.Text(providerSubtitleText(status)).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(summaryColor), style.SingleLine(true))
							if endpointText != "" {
								ui.Text(endpointText).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
							}
							for _, line := range extra {
								if strings.TrimSpace(line) == "" {
									continue
								}
								ui.Text(line).
									Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
							}
						})
				})

			ui.Box().Key(key+"-switch-slot").
				Style(style.Width(providerSwitchSlotWidth), style.Align(style.Center)).
				Children(func() {
					toggleFunc(
						func(*SettingsState) (bool, bool) { return ep.Enabled, false },
						func(_ *SettingsState, on bool) { toggle(on) },
					).withDisabled(func(*SettingsState) bool { return disabled }).render(nil, setting{ID: key, Title: name})
				})

			ui.Row().Key(key+"-actions").
				Style(style.Align(style.Center), style.Gap(Space4)).
				Children(controls)
		})
}
