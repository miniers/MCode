package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/openartifact/noderuntime"
	"mcode/internal/testenv"
)

func TestSettingsReactiveCleanMcpSwarm(t *testing.T) {
	testenv.TempHome(t)
	files := []string{
		"settings_page_mcp.go",
		"settings_mcp_controls.go",
		"settings_page_mcp_catalog.go",
		"settings_page_mcp_cache.go",
		"settings_page_swarm.go",
		"settings_swarm_tiers.go",
		"settings_swarm_presets.go",
		"settings_swarm_data.go",
		"settings_swarm_tier_flyout.go",
		"settings_page_steward.go",
		"settings_page_skills.go",
		"settings_sheet_skills.go",
		"settings_openartifact.go",
	}

	// 1. MCP 页
	t.Run("MCP", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		tt := ui.NewTester(func() { renderExtensionsMCPTab(st) }, 1000, 1200)
		tt.Frame()
		st.publish(settingsDomainMCP)
		tt.Advance(50 * time.Millisecond)
		assertReactiveClean(t, tt, files...)
	})

	// 2. Swarm 页
	t.Run("Swarm", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		tt := ui.NewTester(func() { renderPageSwarm(st) }, 1000, 1200)
		tt.Frame()
		st.setSettingsAdvancedOpen("swarm", true)
		st.publish(settingsDomainSwarm)
		tt.Advance(50 * time.Millisecond)
		assertReactiveClean(t, tt, files...)
	})

	// 3. Steward 页
	t.Run("Steward", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		tt := ui.NewTester(func() { renderPageSteward(st) }, 1000, 1200)
		tt.Frame()
		st.cfg.Orchestration.Steward.Enabled = true
		st.publish(settingsDomainCfg)
		tt.Advance(50 * time.Millisecond)
		assertReactiveClean(t, tt, files...)
	})

	// 4. Skills 页
	t.Run("Skills", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		tt := ui.NewTester(func() { renderSkillsContent(st) }, 1000, 1200)
		tt.Frame()
		getSkillsSearchText(st).Set("demo")
		st.publish(settingsDomainSkills)
		tt.Advance(50 * time.Millisecond)
		assertReactiveClean(t, tt, files...)
	})

	// 5. OpenArtifact 页
	t.Run("OpenArtifact", func(t *testing.T) {
		fake := &fakeOpenArtifactClient{
			FakeClient: NewFakeClient(),
			enabled:    true,
			nodeStatus: noderuntime.Status{OK: true, Version: "v22.0.0"},
			version:    "1.0.0",
		}
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		tt := ui.NewTester(func() { renderPageWorkbench(st) }, 1000, 1200)
		tt.Frame()
		st.publish(settingsDomainPage)
		tt.Advance(50 * time.Millisecond)
		assertReactiveClean(t, tt, files...)
	})

	// 6. 节点不重建断言：展开/折叠工具时，MCP 服务行节点不重建
	t.Run("MCPServerRowNoRebuildOnExpand", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(fake)
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		uiSt := getMCPUIState(st)
		srv := agentconf.MCPServer{
			Agent:     "mcode",
			Scope:     "global",
			Name:      "demo-mcp",
			Transport: "stdio",
			Command:   "echo",
		}

		var renderCount int
		mcpServerRowRenderHook = func() { renderCount++ }
		t.Cleanup(func() { mcpServerRowRenderHook = nil })

		tt := ui.NewTester(func() {
			renderMCPServerRowIn(st, uiSt, "", srv, 0, fake, nil, nil, nil, true)
		}, 900, 300)
		tt.Frame()
		if !hasText(tt, locale.T("setExtExpandTools")) {
			t.Fatalf("初始应显示展开工具按钮: %v", tt.Texts())
		}
		countBefore := renderCount

		probeKey := mcpProbeKey("", srv)
		uiSt.mu.Lock()
		uiSt.expandedServers[probeKey] = true
		uiSt.mu.Unlock()
		st.publish(settingsDomainMCP)
		tt.Advance(50 * time.Millisecond)

		if !hasText(tt, locale.T("setExtCollapseTools")) {
			t.Fatalf("展开后应显示收起工具按钮: %v", tt.Texts())
		}
		if renderCount != countBefore {
			t.Fatalf("仅切换工具展开状态时不应重建服务行节点：before=%d after=%d", countBefore, renderCount)
		}
		assertReactiveClean(t, tt, files...)
	})
}
