package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
)

// TestGlobalShortcutRecorder 验证录制框读入旧写法、录制后落盘、拒绝系统保留组合，且 Esc 只结束录制、不关闭设置。
func TestGlobalShortcutRecorder(t *testing.T) {
	dir := settingsTestDir(t)
	st := NewSettingsState(dir, nil, newChatState(NewFakeClient()))
	st.cfg.Shortcuts.GlobalShortcutEnabled = true
	st.cfg.Shortcuts.GlobalShortcut = "CmdOrCtrl+Shift+Space"
	st.open = true
	st.currentPage = "general"
	var recording []bool
	OnGlobalShortcutRecording(func(on bool) { recording = append(recording, on) })
	t.Cleanup(func() { OnGlobalShortcutRecording(nil) })

	tt := ui.NewTester(func() { renderSettingsWindow(st) }, 900, 1400)
	tt.Frame()
	const label = "全局快捷键输入"
	saved := func() string {
		t.Helper()
		cfg, err := config.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return cfg.Shortcuts.GlobalShortcut
	}
	if want := (ui.KeyShortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeySpace}).String(); !hasText(tt, want) {
		t.Fatalf("应显示已有组合 %q：%v", want, tt.Texts())
	}

	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	if !tt.CapturingKeys() {
		t.Fatal("点击后应开始录制")
	}
	tt.Key(ui.Cmd, ui.KeyQ)
	if !tt.CapturingKeys() || !hasText(tt, shortcutReservedMessage()) {
		t.Fatalf("系统保留组合应被拒绝并继续录制：%v", tt.Texts())
	}
	want := ui.KeyShortcut{Mods: ui.Cmd | ui.Alt, Key: ui.KeyJ}
	tt.Key(want.Mods, want.Key)
	tt.Frame()
	if got := saved(); got != want.Accelerator() {
		t.Fatalf("录制后配置 = %q，期望 %q", got, want.Accelerator())
	}

	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if tt.CapturingKeys() || !st.open || saved() != want.Accelerator() {
		t.Fatalf("Esc 应只结束录制：录制中 %v，设置打开 %v，配置 %q", tt.CapturingKeys(), st.open, saved())
	}

	external := ui.KeyShortcut{Mods: ui.Cmd | ui.Shift, Key: ui.KeyK}
	if err := config.Update(dir, func(cfg *config.Config) error {
		cfg.Shortcuts.GlobalShortcut = external.Accelerator()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	st.Open()
	waitFor(t, tt, func() bool { return hasText(tt, external.String()) })
	if len(recording) != 4 || !recording[0] || recording[1] || !recording[2] || recording[3] {
		t.Fatalf("录制回调 = %v，期望两次开始与结束", recording)
	}
}
