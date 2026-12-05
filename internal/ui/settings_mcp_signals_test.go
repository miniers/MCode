package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/agentconf"
)

func TestSettingsMCPDomainRefresh(t *testing.T) {
	st := &SettingsState{agentConfLoaded: true}
	var builds int
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainMCP).Get()
			builds++
			renderMCPCustomBody(st)
		})
	}, 1000, 900)
	tt.Frame()
	before := builds
	done := make(chan struct{})
	go func() {
		st.mu.Lock()
		st.mcpServers = []agentconf.MCPServer{{Agent: "custom", Scope: "global", Name: "signal-test"}}
		st.mu.Unlock()
		st.publish(settingsDomainMCP)
		close(done)
	}()
	<-done
	tt.Frame()
	if builds <= before {
		t.Fatalf("MCP publish did not rebuild MCP page: before=%d after=%d", before, builds)
	}
	before = builds
	st.publish(settingsDomainRemote)
	tt.Frame()
	if builds != before {
		t.Fatalf("remote publish rebuilt MCP page: before=%d after=%d", before, builds)
	}
}
