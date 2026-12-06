package mcodeui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func TestSettingsMagpieHub_EmptyState(t *testing.T) {
	tt, _ := magpiePageWithFake(t, NewFakeClient(), false)
	for _, text := range []string{"接口地址（BaseURL）", "密钥（API Key）", "连接"} {
		if !hasText(tt, text) {
			t.Fatalf("缺少 %q: %v", text, tt.Texts())
		}
	}
	for _, text := range []string{"智能体路由", "人设", "添加网关"} {
		if hasText(tt, text) {
			t.Fatalf("未连接时不应显示 %q", text)
		}
	}
}

func TestSettingsMagpieHub_GatewayStatus(t *testing.T) {
	fake := NewFakeClient()
	fake.customEndpoints = []CustomEndpoint{
		{ID: "ok", Name: "本机网关", BaseURL: "https://example.com/v1", Enabled: true, Magpie: true, HasAPIKey: true},
		{ID: "off", Name: "停用网关", Magpie: true, HasAPIKey: true},
		{ID: "err", Name: "故障网关", Enabled: true, Magpie: true, HasAPIKey: true},
		{ID: "nokey", Name: "缺密钥网关", Enabled: true, Magpie: true},
	}
	fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "ok", Models: []PiMagpieModel{{ID: "alpha"}, {ID: "beta"}}}, {ID: "err", Err: "connection refused"}})
	tt, _ := magpiePageWithFake(t, fake, false)
	for _, text := range []string{"已连接 · 2 个模型", "未启用", "连接失败：connection refused", "未设置 API Key"} {
		if !hasText(tt, text) {
			t.Fatalf("缺少状态 %q: %v", text, tt.Texts())
		}
	}
}

func TestSettingsMagpieHub_PersonaAndQuota(t *testing.T) {
	useTestMagpieCatalogRefreshDelays(t)
	fake := NewFakeClient()
	fake.customEndpoints = []CustomEndpoint{{ID: "gw", Name: "本机网关", BaseURL: "https://example.com/v1", Enabled: true, Magpie: true, HasAPIKey: true, PersonaWebURL: "https://magpie.example.com:3430", PersonasJSON: `[{"id":"coder"}]`, PersonaRules: true, HasWebKey: true, QuotaProviders: []string{"codex"}}}
	fake.magpieQuotaProviders = []string{"claude", "codex"}
	fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "gw"}})
	tt, st := magpiePageWithFake(t, fake, false)
	if _, ok := tt.Find("人设 1"); !ok {
		t.Fatalf("人设入口或数量缺失: %v", tt.Texts())
	}
	if err := tt.Click("人设 1"); err != nil {
		t.Fatal(err)
	}
	if id, _ := settingsTreeSheetState(st); id != "magpie-personas" {
		t.Fatalf("人设面板未打开: %q", id)
	}
	closeSettingsSheet(st)
	tt.Frame()
	if err := tt.Click("打开 本机网关"); err != nil {
		t.Fatal(err)
	}
	if id, _ := settingsTreeSheetState(st); id != "magpie-gateway" {
		t.Fatalf("面板未打开: %q", id)
	}
	waitMagpie(t, tt, func() bool { return hasText(tt, "菜单栏额度") && hasText(tt, "刷新供应商") })
	waitMagpie(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.endpoints.quotaProviderLoadedFor == "gw" && !st.endpoints.quotaProviderLoading
	})
	st.mu.Lock()
	quotaOK := len(st.endpoints.quotaProviderList) == 2 && st.endpoints.editQuotaProviders["codex"] && !st.endpoints.editQuotaProviders["claude"]
	st.mu.Unlock()
	if !quotaOK {
		t.Fatal("额度供应商或选择状态错误")
	}
	for _, provider := range []string{"claude", "codex"} {
		if _, ok := tt.Find(trayQuotaProviderLabel(provider)); !ok {
			t.Fatalf("额度供应商 %q 不可见: %v", provider, tt.Texts())
		}
	}
	beforeRefresh := catalogRefreshCount(st)
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool { fake.mu.Lock(); defer fake.mu.Unlock(); return len(fake.saveCustomEndpointCalls) == 1 })
	waitCatalogRefreshCycles(t, st, beforeRefresh, 1)
	fake.mu.Lock()
	saved, webKey := fake.saveCustomEndpointCalls[0], fake.saveCustomEndpointWebKeys[0]
	fake.mu.Unlock()
	if !saved.Magpie || saved.PersonaWebURL != "https://magpie.example.com:3430" || saved.PersonasJSON != `[{"id":"coder"}]` || !saved.PersonaRules || webKey != "" || len(saved.QuotaProviders) != 1 || saved.QuotaProviders[0] != "codex" {
		t.Fatalf("保存时人设或额度丢失: %+v", saved)
	}
}

func TestSettingsMagpieHub_PersonaCount(t *testing.T) {
	for _, tc := range []struct {
		name, personas, label string
		known                 bool
	}{
		{"零个人设", "[]", "人设 0", true},
		{"未知数量", "", "人设", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := NewFakeClient()
			fake.customEndpoints = []CustomEndpoint{{ID: "gw", Name: "网关", Magpie: true, Enabled: true, HasAPIKey: true, PersonasJSON: tc.personas}}
			fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "gw"}})
			tt, st := magpiePageWithFake(t, fake, false)
			if count, known := magpiePersonaCount(st); count != 0 || known != tc.known {
				t.Fatalf("人设数量 = %d, %v", count, known)
			}
			if _, ok := tt.Find(tc.label); !ok {
				t.Fatalf("找不到入口 %q: %v", tc.label, tt.Texts())
			}
			if !tc.known && countExactText(tt.Texts(), "0") != 0 {
				t.Fatalf("未知人设数量不应显示 0: %v", tt.Texts())
			}
		})
	}
}

// TestSettingsMagpieHub_AgentRowsInlineRoute 覆盖：智能体只有 Claude、Codex、pi 三行，
// 每行内嵌直连、仅 mcode、全局三段路由。
func TestSettingsMagpieHub_AgentRowsInlineRoute(t *testing.T) {
	tt, st := magpiePageWithFake(t, NewFakeClient(), true)
	for agent, title := range map[string]string{"claude": "Claude", "codex": "Codex", "pi": "pi"} {
		agent, title := agent, title
		waitMagpie(t, tt, func() bool {
			_, known := magpieAgentRouteValue(st, agent)
			return known && hasText(tt, title)
		})
	}
	if hasText(tt, "Cline") {
		t.Fatalf("页面不应再有 Cline 行: %v", tt.Texts())
	}
	for _, option := range []string{"直连", "仅 mcode", "全局"} {
		if count := countMagpieRouteSegments(tt, option); count != 3 {
			t.Fatalf("三个智能体都应有 %s，实际 %d: %v", option, count, tt.AccessAll())
		}
	}
	for _, title := range []string{"Claude", "Codex", "pi"} {
		if _, ok := tt.Find(magpieAgentRouteLabel(title)); !ok {
			t.Fatalf("缺少 %s 的路由控件: %v", title, tt.Texts())
		}
	}
}

func countMagpieRouteSegments(tt *ui.Tester, option string) int {
	count := 0
	for _, node := range tt.AccessAll() {
		if node.Role == ui.RoleRadio && node.Name == option {
			count++
		}
	}
	return count
}

func magpieGatewayModelInputLabel() string {
	return locale.T("setExtEditItem", "name", locale.T("setExtGatewayDefaultModel"))
}

func TestSettingsMagpieHub_CodexRowShowsGlobalMode(t *testing.T) {
	fake := NewFakeClient()
	setting := agentMagpieCodexTestSetting()
	setting.Mode = "global"
	setting.Global.State = "drifted"
	setting.Global.Drifted = []string{"model"}
	fake.SetAgentMagpie(setting)
	tt, st := magpiePageWithFake(t, fake, true)
	waitMagpie(t, tt, func() bool {
		value, known := magpieAgentRouteValue(st, "codex")
		return known && value == "全局" && hasText(tt, "Codex")
	})
	// 漂移状态与操作内嵌在 Codex 行的路由区块里。
	waitMagpie(t, tt, func() bool {
		return hasText(tt, "配置被改动：model") && hasText(tt, "重新写入") && hasText(tt, "保留我的修改")
	})
}

func TestSettingsMagpieHub_ClaudeSnapshot(t *testing.T) {
	fake := NewFakeClient()
	fake.SetAgentMagpie(AgentMagpieSetting{Agent: "claude", Mode: "global", Global: AgentMagpieGlobal{Supported: true, State: "missing", Path: "/tmp/claude-settings.json"}})
	tt, st := magpiePageWithFake(t, fake, true)
	waitMagpie(t, tt, func() bool {
		value, known := magpieAgentRouteValue(st, "claude")
		return known && value == "全局" && hasText(tt, "Claude")
	})
	waitMagpie(t, tt, func() bool { return hasText(tt, "配置文件不存在：/tmp/claude-settings.json") })
}

func TestSettingsMagpieHub_GatewayMoreMenu(t *testing.T) {
	useTestMagpieCatalogRefreshDelays(t)
	fake := NewFakeClient()
	tt, st := magpiePageWithFake(t, fake, true)
	if err := tt.Click("打开 测试网关"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool {
		return hasText(tt, "启用 测试网关") && hasText(tt, "删除") && hasText(tt, "刷新")
	})
	if err := tt.Click("删除"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool { return hasText(tt, "确认删除") })
	fake.mu.Lock()
	count := len(fake.deleteCustomEndpointCalls)
	fake.mu.Unlock()
	if count != 0 {
		t.Fatal("确认前不能删除")
	}
	beforeRefresh := catalogRefreshCount(st)
	if err := tt.Click("确认删除"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.deleteCustomEndpointCalls) == 1 && fake.deleteCustomEndpointCalls[0] == "gw"
	})
	if id, _ := settingsTreeSheetState(st); id != "" {
		t.Fatalf("删除后面板未关闭: %q", id)
	}
	waitCatalogRefreshCycles(t, st, beforeRefresh, 1)
}

func TestMagpieModelSource(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.piMagpie.loaded = true
	st.piMagpie.endpoints = []PiMagpieEndpoint{{ID: "gw", ProviderID: "magpie-gw", Selected: []string{"auto/model"}}}
	if id, ok := magpieModelSource(st, "pi", "magpie-gw/auto/model"); !ok || id != "gw" {
		t.Fatalf("匹配结果 = %q, %v", id, ok)
	}
	if _, ok := magpieModelSource(st, "pi", "other/auto/model"); ok {
		t.Fatal("不同供应商不应匹配")
	}
	st.piMagpie.loading = true
	if id, ok := magpieModelSource(st, "pi", "magpie-gw/auto/model"); !ok || id != "gw" {
		t.Fatalf("重载中匹配结果 = %q, %v", id, ok)
	}
}

func TestMagpieConnected(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)
	st.endpoints.loaded = true
	if connected, known := magpieConnected(st); connected || !known {
		t.Fatalf("空列表 = %v, %v", connected, known)
	}
	st.endpoints.endpoints = []CustomEndpoint{{ID: "gw", Magpie: true, Enabled: true, HasAPIKey: true}}
	st.piMagpie.loading = true
	if connected, known := magpieConnected(st); connected || known {
		t.Fatalf("检测中 = %v, %v", connected, known)
	}
	st.piMagpie.loading = false
	st.piMagpie.loaded = true
	st.piMagpie.endpoints = []PiMagpieEndpoint{{ID: "gw"}}
	if connected, known := magpieConnected(st); !connected || !known {
		t.Fatalf("检测成功 = %v, %v", connected, known)
	}
	st.piMagpie.loading = true
	if connected, known := magpieConnected(st); !connected || !known {
		t.Fatalf("已连接时重载 = %v, %v", connected, known)
	}
	st.piMagpie.endpoints[0].Err = "连接失败"
	if connected, known := magpieConnected(st); connected || !known {
		t.Fatalf("未连接时重载 = %v, %v", connected, known)
	}
}

func TestMagpieGatewaySheetBody_SaveKeepsKey(t *testing.T) {
	useTestMagpieCatalogRefreshDelays(t)
	fake := NewFakeClient()
	gw := CustomEndpoint{ID: "gw", Name: "旧名称", BaseURL: "https://example.com/v1", Magpie: true, Enabled: true, HasAPIKey: true}
	fake.customEndpoints = []CustomEndpoint{gw}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(&catalogRefreshWatchClient{Client: fake}))
	st.endpoints.loaded = true
	st.endpoints.endpoints = []CustomEndpoint{gw}
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			renderMagpieGatewaySheetBody(st, "gw")
			ui.Row().Children(func() { renderMagpieGatewaySheetFooter(st) })
		})
	}, 1200, 4000)
	if err := tt.Click("网关名称"); err != nil {
		t.Fatal(err)
	}
	tt.Type("新名称")
	if err := tt.Click(magpieGatewayModelInputLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Type("magpie-model")
	beforeRefresh := catalogRefreshCount(st)
	if err := tt.Click("保存"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool { fake.mu.Lock(); defer fake.mu.Unlock(); return len(fake.saveCustomEndpointCalls) > 0 })
	waitCatalogRefreshCycles(t, st, beforeRefresh, 1)
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fake.saveCustomEndpointCalls[0].Name == gw.Name || fake.saveCustomEndpointKeys[0] != "" {
		t.Fatal("名称未更新或留空密钥覆盖原值")
	}
	if fake.saveCustomEndpointCalls[0].Model != "magpie-model" {
		t.Fatalf("默认模型未写入: %+v", fake.saveCustomEndpointCalls[0])
	}
}

// magpieGatewaySaveErrClient 让切换保存失败，同时保留 FakeClient 的其他行为。
type magpieGatewaySaveErrClient struct {
	*FakeClient
	err       error
	saveCalls []CustomEndpoint
}

func (c *magpieGatewaySaveErrClient) SaveCustomEndpoint(_ context.Context, ep CustomEndpoint, _, _ string) (CustomEndpoint, error) {
	c.FakeClient.mu.Lock()
	c.saveCalls = append(c.saveCalls, ep)
	c.FakeClient.mu.Unlock()
	return CustomEndpoint{}, c.err
}

func TestMagpieGatewayToggleSave_KeepsToggledEnabled(t *testing.T) {
	useTestMagpieCatalogRefreshDelays(t)
	for _, tc := range []struct {
		name            string
		initial, target bool
	}{
		{"关闭后保存重开仍关闭", true, false},
		{"开启后保存重开仍开启", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := NewFakeClient()
			gw := CustomEndpoint{ID: "gw", Name: "测试网关", BaseURL: "https://example.com/v1", Magpie: true, Enabled: tc.initial, HasAPIKey: true}
			fake.customEndpoints = []CustomEndpoint{gw}
			st := NewSettingsState(settingsTestDir(t), nil, newChatState(&catalogRefreshWatchClient{Client: fake}))
			st.mu.Lock()
			st.endpoints.loaded = true
			st.endpoints.endpoints = []CustomEndpoint{gw}
			st.mu.Unlock()
			openMagpieGatewaySheet(st, "gw")
			tt := ui.NewTester(func() { renderActiveSettingsTreeSheet(st) }, 1200, 4000)
			waitFor(t, tt, func() bool { return hasText(tt, "切换启用 测试网关") })
			if err := tt.Click("网关名称"); err != nil {
				t.Fatal(err)
			}
			tt.Type(" 草稿")
			if err := tt.Click(magpieGatewayModelInputLabel()); err != nil {
				t.Fatal(err)
			}
			tt.Type("draft-model")
			beforeRefresh1 := catalogRefreshCount(st)
			if err := tt.Click("切换启用 测试网关"); err != nil {
				t.Fatal(err)
			}
			waitMagpie(t, tt, func() bool {
				fake.mu.Lock()
				saves := len(fake.saveCustomEndpointCalls)
				fake.mu.Unlock()
				st.mu.Lock()
				defer st.mu.Unlock()
				return saves == 1 && !st.endpoints.toggling && st.endpoints.editEnabled == tc.target &&
					len(st.endpoints.endpoints) == 1 && st.endpoints.endpoints[0].Enabled == tc.target
			})
			waitCatalogRefreshCycles(t, st, beforeRefresh1, 1)
			st.mu.Lock()
			draftName, draftModel := st.endpoints.editName, st.endpoints.editModel
			st.mu.Unlock()
			if !strings.Contains(draftName, "草稿") || draftModel != "draft-model" {
				t.Fatalf("切换重置了草稿: name=%q model=%q", draftName, draftModel)
			}
			beforeRefresh2 := catalogRefreshCount(st)
			if err := tt.Click("保存"); err != nil {
				t.Fatal(err)
			}
			waitMagpie(t, tt, func() bool {
				fake.mu.Lock()
				saves := len(fake.saveCustomEndpointCalls)
				fake.mu.Unlock()
				st.mu.Lock()
				defer st.mu.Unlock()
				return saves == 2 && !st.endpoints.saving && !st.endpoints.editing
			})
			waitCatalogRefreshCycles(t, st, beforeRefresh2, 1)
			fake.mu.Lock()
			toggleSaved := fake.saveCustomEndpointCalls[0]
			formSaved := fake.saveCustomEndpointCalls[1]
			toggleKey, formKey := fake.saveCustomEndpointKeys[0], fake.saveCustomEndpointKeys[1]
			hasAPIKey := fake.customEndpoints[0].HasAPIKey
			fake.mu.Unlock()
			if toggleSaved.Enabled != tc.target || formSaved.Enabled != tc.target {
				t.Fatalf("保存的启用状态错误: toggle=%v form=%v want=%v", toggleSaved.Enabled, formSaved.Enabled, tc.target)
			}
			if toggleKey != "" || formKey != "" || !hasAPIKey {
				t.Fatalf("留空密钥覆盖了已存密钥: toggleKey=%q formKey=%q hasKey=%v", toggleKey, formKey, hasAPIKey)
			}
			if !strings.Contains(formSaved.Name, "草稿") || formSaved.Model != "draft-model" {
				t.Fatalf("表单保存丢失草稿: name=%q model=%q", formSaved.Name, formSaved.Model)
			}
			waitMagpie(t, tt, func() bool { id, _ := settingsTreeSheetState(st); return id == "" })
			openMagpieGatewaySheet(st, "gw")
			waitMagpie(t, tt, func() bool {
				st.mu.Lock()
				defer st.mu.Unlock()
				return st.endpoints.editing && st.endpoints.editID == "gw" && st.endpoints.editEnabled == tc.target &&
					len(st.endpoints.endpoints) == 1 && st.endpoints.endpoints[0].Enabled == tc.target
			})
			assertMagpieGatewaySwitch(t, tt, formSaved.Name, tc.target)
		})
	}
}

func TestMagpieGatewayToggleSave_RollbackOnFailure(t *testing.T) {
	fake := NewFakeClient()
	gw := CustomEndpoint{ID: "gw", Name: "测试网关", Magpie: true, Enabled: true, HasAPIKey: true}
	fake.customEndpoints = []CustomEndpoint{gw}
	client := &magpieGatewaySaveErrClient{FakeClient: fake, err: errors.New("切换失败")}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(client))
	st.mu.Lock()
	st.endpoints.loaded = true
	st.endpoints.endpoints = []CustomEndpoint{gw}
	st.mu.Unlock()
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			renderMagpieGatewaySheetBody(st, "gw")
			ui.Row().Children(func() { renderMagpieGatewaySheetFooter(st) })
		})
	}, 1200, 4000)
	waitMagpie(t, tt, func() bool { return hasText(tt, "切换启用 测试网关") })
	if err := tt.Click("网关名称"); err != nil {
		t.Fatal(err)
	}
	tt.Type(" 草稿")
	if err := tt.Click(magpieGatewayModelInputLabel()); err != nil {
		t.Fatal(err)
	}
	tt.Type("draft-model")
	if err := tt.Click("切换启用 测试网关"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool {
		client.mu.Lock()
		calls := len(client.saveCalls)
		client.mu.Unlock()
		st.mu.Lock()
		defer st.mu.Unlock()
		return calls == 1 && !st.endpoints.toggling
	})
	client.mu.Lock()
	saved := client.saveCalls[0]
	client.mu.Unlock()
	if saved.ID != gw.ID || saved.Enabled {
		t.Fatalf("应请求停用网关 %q，实际 ID=%q enabled=%v", gw.ID, saved.ID, saved.Enabled)
	}
	st.mu.Lock()
	draftEnabled, draftName, draftModel := st.endpoints.editEnabled, st.endpoints.editName, st.endpoints.editModel
	listEnabled := st.endpoints.endpoints[0].Enabled
	st.mu.Unlock()
	if !draftEnabled || !listEnabled {
		t.Fatalf("切换失败后应回滚为启用: draft=%v list=%v", draftEnabled, listEnabled)
	}
	if !strings.Contains(draftName, "草稿") || draftModel != "draft-model" {
		t.Fatalf("切换失败重置了草稿: name=%q model=%q", draftName, draftModel)
	}
	assertMagpieGatewaySwitch(t, tt, gw.Name, true)
}

func assertMagpieGatewaySwitch(t *testing.T, tt *ui.Tester, name string, on bool) {
	t.Helper()
	label := locale.T("setCoreToggleLabel", "title", locale.T("setExtEnableItem", "name", name))
	waitFor(t, tt, func() bool {
		node, ok := tt.AccessNamed(label)
		return ok && !node.Disabled && node.Checked == on
	})
}

func TestCustomEndpointToggle_LeavesOtherDraftUntouched(t *testing.T) {
	useTestMagpieCatalogRefreshDelays(t)
	fake := NewFakeClient()
	a := CustomEndpoint{ID: "a", Name: "网关 A", Magpie: true, Enabled: true}
	b := CustomEndpoint{ID: "b", Name: "网关 B", Magpie: true, Enabled: false}
	fake.customEndpoints = []CustomEndpoint{a, b}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(&catalogRefreshWatchClient{Client: fake}))
	st.mu.Lock()
	st.endpoints.loaded = true
	st.endpoints.endpoints = []CustomEndpoint{a, b}
	openCustomEndpointForm(st, &b, endpointFormScopeMagpie)
	st.endpoints.editName = "B 未保存"
	st.endpoints.editEnabled = false
	st.mu.Unlock()
	beforeRefresh := catalogRefreshCount(st)
	toggleCustomEndpointEnabled(st, a, false)
	tt := ui.NewTester(func() {}, 100, 100)
	waitMagpie(t, tt, func() bool {
		fake.mu.Lock()
		saves := len(fake.saveCustomEndpointCalls)
		fake.mu.Unlock()
		st.mu.Lock()
		defer st.mu.Unlock()
		return saves == 1 && !st.endpoints.toggling
	})
	waitCatalogRefreshCycles(t, st, beforeRefresh, 1)
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.endpoints.editID != "b" || st.endpoints.editEnabled || st.endpoints.editName != "B 未保存" {
		t.Fatalf("切换影响了其他端点草稿: id=%q enabled=%v name=%q", st.endpoints.editID, st.endpoints.editEnabled, st.endpoints.editName)
	}
	if st.endpoints.endpoints[0].Enabled || st.endpoints.endpoints[1].Enabled {
		t.Fatalf("列表启用状态错误: %+v", st.endpoints.endpoints)
	}
}
