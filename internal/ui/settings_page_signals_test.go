package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

func TestSettingsPageDomainRefresh(t *testing.T) {
	st := &SettingsState{cfg: config.Defaults()}
	resetBackup := func() {
		backupUI.mu.Lock()
		backupUI.working = false
		backupUI.operation = ""
		backupUI.cancel = nil
		backupUI.message = ""
		backupUI.messageErr = false
		backupUI.restoreMessage = ""
		backupUI.confirm = false
		backupUI.relaunching = false
		backupUI.mode = ""
		backupUI.source = ""
		backupUI.mu.Unlock()
	}
	resetBackup()
	t.Cleanup(resetBackup)

	builds := 0
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		ui.Dynamic(func() {
			st.domainSignal(settingsDomainPage).Get()
			builds++
			renderBackupControl(st)
		})
	}, 800, 600)
	tt.Frame()
	before := builds

	done := make(chan struct{})
	go func() {
		backupUI.mu.Lock()
		backupUI.message = "saved"
		backupUI.mu.Unlock()
		st.publish(settingsDomainPage)
		close(done)
	}()
	<-done
	tt.Frame()
	if builds <= before {
		t.Fatalf("page publish did not refresh backup page: before=%d after=%d", before, builds)
	}

	before = builds
	st.publish(settingsDomainRemote)
	tt.Frame()
	if builds != before {
		t.Fatalf("remote publish rebuilt backup page: before=%d after=%d", before, builds)
	}
}
