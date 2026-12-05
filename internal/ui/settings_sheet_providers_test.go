package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func TestProviderSheet_OpensOnClick(t *testing.T) {
	tt, st := openProvidersPageTest(t, NewFakeClient())
	clickProviderDetailTabForTest(t, tt, "claude", "")
	waitFor(t, tt, func() bool {
		sheet, _ := settingsTreeSheetState(st)
		_, id := currentProviderSheet(st)
		return sheet == "provider" && id == "claude" && hasText(tt, "可执行文件路径")
	})
	closeSettingsSheet(st)
	tt.Frame()
	if err := tt.Click("添加供应商"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		sheet, _ := settingsTreeSheetState(st)
		return sheet == "provider-add" && hasText(tt, "智能体") && hasText(tt, "API Key")
	})
}

func TestProviderSheet_ProvidersSingleCard(t *testing.T) {
	resetRuntimeTheme(t)
	tt, _ := openProvidersPageTest(t, NewFakeClient())
	count := 0
	for _, node := range tt.AccessAll() {
		if node.Name == locale.T("setCoreSectionCard", "key", "sec-providers") {
			count++
		}
	}
	if count != 1 {
		t.Fatalf("供应商卡片数量 = %d，期望 1", count)
	}
}

func Test供应商面板_Claude常用节顺序(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.providerRows.currentProvider = "claude"
	st.providerRows.currentProviderKind = "cli"
	tt := ui.NewTester(func() {
		renderProviderSheetBody(st)
	}, 1000, 4000)
	tt.Frame()
	previous := float32(-1)
	for _, title := range []string{"账号", "命令行"} {
		r, ok := tt.Find(title)
		if !ok || r.Y <= previous {
			t.Fatalf("常用节与命令行节 %q 顺序错误：%v", title, tt.Texts())
		}
		previous = r.Y
	}
	if !hasText(tt, "可执行文件路径") || hasText(tt, "展开高级") {
		t.Fatalf("高级命令行区应直接摊开：%v", tt.Texts())
	}
}

func TestProviderSheet_AgyAccounts(t *testing.T) {
	tt, st := openProvidersPageTest(t, NewFakeClient())
	clickProviderDetailTabForTest(t, tt, "agy", "")
	waitFor(t, tt, func() bool {
		sheet, _ := settingsTreeSheetState(st)
		_, id := currentProviderSheet(st)
		return sheet == "provider" && id == "agy" && hasText(tt, "账号")
	})
}
