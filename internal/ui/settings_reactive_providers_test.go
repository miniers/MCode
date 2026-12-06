package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

var reactiveProviderFiles = []string{
	"settings_page_providers_agents.go",
	"settings_providers.go",
	"settings_agy.go",
	"settings_magpie_hub.go",
	"settings_agent_magpie.go",
	"settings_magpie_matrix.go",
	"settings_magpie_data.go",
	"settings_page_magpie.go",
	"settings_page_models.go",
	"settings_page_nowledge.go",
	"settings_models_data.go",
	"settings_pi_magpie.go",
	"settings_sheet_magpie.go",
	"settings_sheet_providers.go",
	"settings_provider_status_cache.go",
	"settings_plan_limits.go",
	"settings_tray_quota.go",
}

func TestSettingsReactiveCleanProviders(t *testing.T) {
	t.Run("providers_and_models_page", func(t *testing.T) {
		fake := NewFakeClient()
		fake.customEndpoints = []CustomEndpoint{{
			ID: "ep-1", Name: "Custom", BaseURL: "https://api.example.com/v1", Enabled: true, HasAPIKey: true,
		}}
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
		tt := ui.NewTester(func() {
			st.bindUI(ui.Current())
			renderSettingsTreePage(st, pageModels)
		}, 1000, 4000)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		// 触发供应商保存错误状态刷新与模型开关切换
		st.mu.Lock()
		st.providerRows.saveErr = map[string]string{"claude": "save failed"}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
		tt.Advance(50 * time.Millisecond)

		st.mu.Lock()
		st.providerRows.saveErr = nil
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
		tt.Advance(50 * time.Millisecond)

		assertReactiveClean(t, tt, reactiveProviderFiles...)
	})

	t.Run("magpie_page", func(t *testing.T) {
		fake := NewFakeClient()
		fake.customEndpoints = []CustomEndpoint{{
			ID: "gw", Name: "测试网关", BaseURL: "https://example.com/v1", Enabled: true, Magpie: true, HasAPIKey: true,
		}}
		fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "gw"}})
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
		tt := ui.NewTester(func() {
			st.bindUI(ui.Current())
			renderPageMagpie(st)
		}, 1000, 4000)
		tt.Frame()
		tt.Advance(100 * time.Millisecond)

		// 触发网关状态更新与重试
		st.mu.Lock()
		st.piMagpie.err = "temporary error"
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
		tt.Advance(50 * time.Millisecond)

		retryPiMagpieLoad(st)
		tt.Advance(50 * time.Millisecond)

		assertReactiveClean(t, tt, reactiveProviderFiles...)
	})

	t.Run("nowledge_page", func(t *testing.T) {
		fake := NewFakeClient()
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
		tt := ui.NewTester(func() {
			st.bindUI(ui.Current())
			renderPageNowledge(st)
		}, 1000, 4000)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		// 触发范围切换
		st.mu.Lock()
		st.extensionsScopeFilter = extensionsScopeGlobal
		st.mu.Unlock()
		st.publish(settingsDomainPage)
		tt.Advance(50 * time.Millisecond)

		assertReactiveClean(t, tt, reactiveProviderFiles...)
	})

	t.Run("unrelated_signal_does_not_rebuild_nodes", func(t *testing.T) {
		fake := NewFakeClient()
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
		tt := ui.NewTester(func() {
			st.bindUI(ui.Current())
			renderAgyTerminalLoginBody(st)
		}, 800, 600)
		tt.Frame()
		tt.Advance(50 * time.Millisecond)

		madeBefore := tt.Stats().Made

		// 修改无关的 agy 字段（未改动 terminalLoginID / terminalLoginBusy / terminalLoginErr）
		st.mu.Lock()
		st.agy.routingBusy = !st.agy.routingBusy
		st.mu.Unlock()
		st.publish(settingsDomainAgy)
		tt.Advance(50 * time.Millisecond)

		if got := tt.Stats().Made; got != madeBefore {
			t.Fatalf("无关信号变化不应重建终端登录块节点：before=%d after=%d", madeBefore, got)
		}

		assertReactiveClean(t, tt, reactiveProviderFiles...)
	})
}
