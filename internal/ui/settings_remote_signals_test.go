package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestSettingsRemoteDomainRefresh(t *testing.T) {
	st := &SettingsState{cfg: config.Defaults()}
	st.remote.lanIP = "192.168.1.2"
	st.remote.lanIPFetchedAt = time.Now()
	remoteBuilds := 0
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainRemote).Get()
			remoteBuilds++
			renderPageRemote(st)
		})
	}, 1000, 2400)
	tt.Frame()
	before := remoteBuilds

	done := make(chan struct{})
	go func() {
		st.mu.Lock()
		st.remote.status = RemoteStatus{State: RemoteStateRunning, Port: 43117}
		st.mu.Unlock()
		st.publish(settingsDomainRemote)
		close(done)
	}()
	<-done
	tt.Frame()
	if remoteBuilds <= before {
		t.Fatalf("remote publish did not refresh page: before=%d after=%d", before, remoteBuilds)
	}

	before = remoteBuilds
	st.publish(settingsDomainMCP)
	tt.Frame()
	if remoteBuilds != before {
		t.Fatalf("MCP publish rebuilt remote page: before=%d after=%d", before, remoteBuilds)
	}
}
