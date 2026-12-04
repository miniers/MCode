package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestAgyChannelSearchIndex(t *testing.T) {
	for query, id := range map[string]string{"PrintMode": "row-agy-channel", "需要 1.5.8 以上": "row-agy-channel-update"} {
		found := false
		for _, hit := range matchSettingsItems(query) {
			if hit.Item.ID == id && hit.Item.Page == "models" && hit.Item.Sheet == "provider" {
				found = true
			}
		}
		if !found {
			t.Errorf("search %q did not find %s", query, id)
		}
	}
}

func TestAgyProviderSheetHasChannelSection(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	for _, section := range agyProviderSheetSections(st) {
		if section.ID == "sec-agy-channel" {
			if section.Advanced {
				t.Fatal("通道节不应属于高级设置")
			}
			return
		}
	}
	t.Fatal("缺少通道节")
}

func TestAgyChannelRowRendersConfirmOnlyWhenUnsupported(t *testing.T) {
	fake := NewFakeClient()
	fake.providerSettings = []ProviderSetting{{ID: "agy", Name: "agy", Kind: "cli", Enabled: true}}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	st.mu.Lock()
	st.providerRows.loaded = true
	st.providerRows.settings = map[string]ProviderSetting{
		"agy": {ID: "agy", Name: "agy", Kind: "cli", Enabled: true},
	}
	st.providerRows.versions = map[string]ProviderVersionInfo{
		"agy": {Provider: "agy", Installed: "1.5.0"},
	}
	st.mu.Unlock()

	tt := ui.NewTester(func() {
		renderAgyChannelRow(st, false)
		renderAgyPrintModeConfirm(st)
	}, 900, 600)
	tt.Frame()
	if !tt.HasText("使用单次输出") || !tt.HasText("需要 1.5.8 以上") {
		t.Fatalf("1.5.0 未确认应显示「使用单次输出」与更新行：%v", tt.Texts())
	}

	clickWhenSettled(t, tt, "使用单次输出")
	waitFor(t, tt, func() bool {
		return tt.HasText("使用单次输出？") && tt.HasText("我了解风险，继续使用")
	})
	clickWhenSettled(t, tt, "我了解风险，继续使用")
	waitFor(t, tt, func() bool { return tt.HasText("单次输出") && tt.HasText("撤销") })
	if tt.HasText("使用单次输出") {
		t.Fatalf("已确认后不应再显示「使用单次输出」：%v", tt.Texts())
	}

	st.mu.Lock()
	st.providerRows.versions["agy"] = ProviderVersionInfo{Provider: "agy", Installed: "1.6.0"}
	st.mu.Unlock()
	tt.Frame()
	if !tt.HasText("ACP") || tt.HasText("使用单次输出") || tt.HasText("需要 1.5.8 以上") {
		t.Fatalf("1.6.0 支持 ACP 时只应显示 ACP：%v", tt.Texts())
	}
}
