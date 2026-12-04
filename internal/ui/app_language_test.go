package mcodeui

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

// 界面语言切到 en 后，外观页的语言行标题与「跟随系统」选项都用英文。
func TestAppearanceLanguageRowEnglish(t *testing.T) {
	useTestLocale(t, "en")
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	tt := ui.NewTester(func() { renderPageAppearance(st) }, 1000, 3000)
	for _, want := range []string{"Language", "System", "English", "简体中文"} {
		if !hasText(tt, want) {
			t.Fatalf("英文界面缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"语言", "跟随系统"} {
		if hasText(tt, unwanted) {
			t.Fatalf("英文界面不应再出现中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

// 在语言行选 English：配置写成 en，并且只调用一次 setAppLocale("en")。
func TestAppearanceLanguageCommit(t *testing.T) {
	resetAppLanguageForTest(t)
	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, newChatState(NewFakeClient()))
	tt := ui.NewTester(func() { renderPageAppearance(st) }, 1000, 3000)

	if err := tt.Click("English"); err != nil {
		t.Fatalf("点击 English 失败: %v", err)
	}
	waitFor(t, tt, func() bool { return slices.Equal(recordedAppLocaleCalls(), []string{"en"}) })
	settingsSaveWriters.Wait()

	if got := st.cfg.Appearance.Language; got != config.LanguageEn {
		t.Fatalf("内存配置 language = %q，期望 en", got)
	}
	cfg, err := config.Load(dataDir)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if cfg.Appearance.Language != config.LanguageEn {
		t.Fatalf("落盘 language = %q，期望 en", cfg.Appearance.Language)
	}
	if got := recordedAppLocaleCalls(); !slices.Equal(got, []string{"en"}) {
		t.Fatalf("setAppLocale 调用 = %v，期望 [en]", got)
	}
}

// 外部改写配置后 handleConfigChanged 把新语言交给 mygo；值没变不重复调用。
func TestAppearanceLanguageConfigChanged(t *testing.T) {
	resetAppLanguageForTest(t)
	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, newChatState(NewFakeClient()))
	write := func(lang string) {
		t.Helper()
		if err := config.Update(dataDir, func(cfg *config.Config) error {
			cfg.Appearance.Language = lang
			return nil
		}); err != nil {
			t.Fatalf("写配置失败: %v", err)
		}
		st.handleConfigChanged()
	}

	write(config.LanguageEn)
	write(config.LanguageEn)
	if got := recordedAppLocaleCalls(); !slices.Equal(got, []string{"en"}) {
		t.Fatalf("值未变化时不应重复调用：%v", got)
	}
	write(config.LanguageZhHans)
	write(config.LanguageSystem)
	if got := recordedAppLocaleCalls(); !slices.Equal(got, []string{"en", "zh-Hans", ""}) {
		t.Fatalf("setAppLocale 调用 = %q，期望 [en zh-Hans \"\"]", got)
	}
	// 配置里的未知值按「跟随系统」处理，不会让 mygo 收到非法 tag。
	write("fr")
	if got := recordedAppLocaleCalls(); len(got) != 3 {
		t.Fatalf("未知语言应归一为跟随系统且不重复调用：%q", got)
	}
}
