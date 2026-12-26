package mcodeui

import (
	"strconv"
	"testing"
	"time"

	"mcode/internal/config"
)

// TestSettingsDraftResync_ResetRemotePage 验证远程控制页修改监听端口并「恢复本页默认」后，
// 监听端口输入框显示的是默认端口而不是旧草稿。
func TestSettingsDraftResync_ResetRemotePage(t *testing.T) {
	fake := NewFakeClient()
	dataDir := settingsTestDir(t)
	if err := config.Update(dataDir, func(cfg *config.Config) error {
		cfg.Remote.Enabled = true
		return nil
	}); err != nil {
		t.Fatalf("预置远程控制开关失败: %v", err)
	}

	tt, st := openRemoteSettingsPageState(t, fake, dataDir)
	tt.Resize(1000, 4000)
	st.setSettingsAdvancedOpen("remote", true)
	waitFor(t, tt, func() bool { return hasText(tt, "监听端口") && hasText(tt, "恢复本页默认") })

	clickRemoteSettingsLabel(t, tt, "编辑监听端口")
	tt.Command("selectAll")
	tt.Type("50000")
	tt.Advance(600 * time.Millisecond)
	waitFor(t, tt, func() bool {
		loaded, err := config.Load(dataDir)
		return err == nil && loaded.Remote.Listen == "0.0.0.0:50000"
	})

	openSettingsResetDialog(t, tt, st, "remote")
	confirmSettingsReset(t, tt, st)

	wantPort := strconv.Itoa(remoteListenPort(config.DefaultRemoteListen))
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.remote.portInit && st.remote.portText == wantPort
	})
	commitSettingsControl(st, func(cfg *config.Config) { cfg.Remote.Enabled = true })
	st.setSettingsAdvancedOpen("remote", true)
	tt.Frame()
	waitFor(t, tt, func() bool { return hasText(tt, "编辑监听端口") })

	clickRemoteSettingsLabel(t, tt, "编辑监听端口")
	tt.Command("selectAll")
	tt.Command("copy")
	if got := tt.Clipboard(); got != wantPort {
		t.Fatalf("重置后监听端口输入框 = %q，期望 %q", got, wantPort)
	}
}
