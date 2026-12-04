package mcodeui

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestSettingsSwarmDomainRefresh(t *testing.T) {
	var st SettingsState
	var builds int
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainSwarm).Get()
			builds++
			st.cfgMu.Lock()
			pairCount := len(st.cfg.Orchestration.Pairs)
			st.cfgMu.Unlock()
			ui.Text(fmt.Sprintf("pairs:%d", pairCount))
		})
	}, 400, 300)
	tt.Frame()

	before := builds
	done := make(chan struct{})
	go func() {
		st.mu.Lock()
		st.cfgMu.Lock()
		st.cfg.Orchestration.Pairs = []config.SwarmPair{{ID: "background"}}
		st.cfgMu.Unlock()
		st.mu.Unlock()
		st.publish(settingsDomainSwarm)
		close(done)
	}()
	<-done
	tt.Frame()
	if builds <= before {
		t.Fatalf("swarm publish did not rebuild subscriber: before=%d after=%d", before, builds)
	}
	if _, found := tt.Find("pairs:1"); !found {
		t.Fatal("swarm page did not render the updated pair count")
	}

	before = builds
	st.publish(settingsDomainRemote)
	tt.Frame()
	if builds != before {
		t.Fatalf("remote publish rebuilt swarm subscriber: before=%d after=%d", before, builds)
	}
}
