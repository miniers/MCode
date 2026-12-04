package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSettingsDomainSignals(t *testing.T) {
	var zero SettingsState
	zero.domainSignal(settingsDomainShell)
	zero.publish(settingsDomainProviders)

	var shellBuilds int
	var st SettingsState
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainShell).Get()
			shellBuilds++
		})
	}, 400, 300)
	tt.Frame()
	before := shellBuilds
	done := make(chan struct{})
	go func() {
		defer close(done)
		st.publish(settingsDomainProviders)
	}()
	<-done
	tt.Frame()
	if shellBuilds != before {
		t.Fatalf("provider publish rebuilt shell subscriber: before=%d after=%d", before, shellBuilds)
	}
	var cfgUpdates int
	tt2 := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainCfg).Get()
			cfgUpdates++
		})
	}, 400, 300)
	tt2.Frame()
	before = cfgUpdates
	st.invalidate()
	tt2.Frame()
	if cfgUpdates <= before {
		t.Fatalf("legacy invalidate did not update cfg subscriber: before=%d after=%d", before, cfgUpdates)
	}
}
