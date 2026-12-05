package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestSettingsProvidersDomainRefresh(t *testing.T) {
	st := &SettingsState{
		cfg: config.Defaults(),
		providerRows: providerRowsState{
			loaded: true,
			cliIDs: []string{"pi"},
			settings: map[string]ProviderSetting{
				"pi": {ID: "pi", Name: "pi", Enabled: true},
			},
			available: map[string]bool{"pi": true},
		},
	}
	builds := 0
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainProviders).Get()
			builds++
			renderProvidersCard(st, nil)
		})
	}, 1000, 2400)
	tt.Frame()
	before := builds

	done := make(chan struct{})
	go func() {
		st.mu.Lock()
		st.providerRows.settings["pi"] = ProviderSetting{ID: "pi", Name: "pi", Enabled: false}
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
		close(done)
	}()
	<-done
	tt.Frame()
	if builds <= before {
		t.Fatalf("provider publish did not refresh page: before=%d after=%d", before, builds)
	}

	before = builds
	st.publish(settingsDomainRemote)
	tt.Frame()
	if builds != before {
		t.Fatalf("remote publish rebuilt provider page: before=%d after=%d", before, builds)
	}
}
