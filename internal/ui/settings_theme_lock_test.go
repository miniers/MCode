package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

func TestSettingsOpenWhileRenderedDoesNotDeadlock(t *testing.T) {
	t.Cleanup(func() { setActiveTheme(config.AppearanceConfig{}) })
	dataDir := settingsTestDir(t)
	chat := newChatState(NewFakeClient())
	t.Cleanup(chat.close)
	st := NewSettingsState(dataDir, nil, chat)
	st.currentPage = "appearance"
	tt := ui.NewTester(func() { renderSettingsDetail(st) }, 1000, 1200)
	tt.Frame()

	if err := config.Update(dataDir, func(cfg *config.Config) error {
		if cfg.Appearance.Theme == config.ThemeDark {
			cfg.Appearance.Theme = config.ThemeLight
		} else {
			cfg.Appearance.Theme = config.ThemeDark
		}
		return nil
	}); err != nil {
		t.Fatalf("写入主题失败: %v", err)
	}

	done := make(chan struct{})
	go func() {
		st.OpenPage("appearance")
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("OpenPage 在已渲染设置详情时未完成")
	}
}
