package mcodeui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/testenv"
)

// maki 这类没有静态目录的 CLI 供应商，每打开面板都会拉一次模型目录：刷新开始与结束
// 都会发布供应商信号。面板不得因此重建，否则滚动区被拆掉、用户滚到底的位置被拉回顶部。
func TestProviderSheetCatalogRowsSurviveCatalogRefresh(t *testing.T) {
	testenv.TempHome(t)
	resetProviderSheetLayoutForTest()
	t.Cleanup(resetProviderSheetLayoutForTest)
	models := make([]ModelInfo, 0, 30)
	for i := 1; i <= 30; i++ {
		models = append(models, ModelInfo{ID: fmt.Sprintf("m%d", i), Name: fmt.Sprintf("模型%d", i)})
	}
	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{ID: "maki", Name: "maki", Available: true, Models: models}})
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	setChatSettings(st.chat, st)
	st.chat.providers = fake.providers
	st.open = true
	st.currentPage = "models"
	openProviderSheet(st, "cli", "maki")
	t.Cleanup(func() { closeSettingsSheet(st) })
	tt := ui.NewTester(func() { renderSettingsWindowContent(st, st.chat) }, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "命令行") })
	tt.Advance(DurSheet)
	// 取两次帧后的基线：面板贴合高度会再触发一帧布局。
	tt.Frame()
	tt.Frame()
	headerRemakes := len(tt.Remakes())
	// 目录行是水平排列的换行网格，模型1 的方框高度随行数变，是表头排版的直接证据。
	before, ok := tt.Find("模型1")
	if !ok {
		t.Fatal("未找到目录首行")
	}
	for _, refreshing := range []bool{true, false} {
		st.mu.Lock()
		st.modelsRefreshing = refreshing
		st.mu.Unlock()
		st.publish(settingsDomainProviders)
		tt.Frame()
		tt.Frame()
		// 面板只在目录版本变化时重建；刷新开始/结束这种瞬时状态变化时多出一次重建
		// 就说明键里掺了刷新状态，滚动区会跟着重建、位置被拉回顶部。
		var panelRebuilt bool
		for _, r := range tt.Remakes()[headerRemakes:] {
			if strings.Contains(r.At, "settings_sheet_providers.go") && r.Cause == ui.RemakeKey && r.Made > 0 {
				panelRebuilt = true
				break
			}
		}
		if panelRebuilt {
			t.Fatalf("刷新中=%v 时面板被整段重建", refreshing)
		}
		settled, ok := tt.Find("模型1")
		if !ok {
			t.Fatalf("刷新中=%v 时目录首行消失", refreshing)
		}
		if settled != before {
			t.Fatalf("刷新中=%v 时目录行被重排：%v -> %v", refreshing, before, settled)
		}
	}
}
