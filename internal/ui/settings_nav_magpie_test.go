package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestSettingsNav_MagpieEntry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		connected bool
		status    string
	}{
		{"未连接", false, "Magpie"},
		{"已连接", true, "Magpie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testenv.TempHome(t)
			fake := NewFakeClient()
			if tc.connected {
				fake.customEndpoints = []CustomEndpoint{{ID: "gw", Name: "测试网关", BaseURL: "https://example.com/v1", Enabled: true, Magpie: true, HasAPIKey: true}}
				fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "gw"}})
			}
			state := newChatState(&routeTestClient{FakeClient: fake})
			st := NewSettingsState(settingsTestDir(t), nil, state)
			st.open = true
			st.currentPage = "general"
			tt := ui.NewTester(func() { renderSettingsWindow(st) }, 1000, 4000)
			waitMagpie(t, tt, func() bool {
				return hasText(tt, tc.status) && hasText(tt, "模型与供应商") && hasText(tt, "会话")
			})
			models, ok := tt.Find("模型与供应商")
			if !ok {
				t.Fatal("未找到模型与供应商导航项")
			}
			session, ok := tt.Find("会话")
			if !ok {
				t.Fatal("未找到会话导航项")
			}
			magpie, ok := tt.Find("Magpie")
			if !ok || magpie.Y <= models.Y || magpie.Y >= session.Y || magpie.X >= 500 {
				t.Fatalf("Magpie 导航项应位于模型与供应商和会话之间：models=%+v magpie=%+v session=%+v", models, magpie, session)
			}
			tt.ClickAt(ui.Point{X: magpie.X + magpie.W/2, Y: magpie.Y + magpie.H/2})
			waitMagpie(t, tt, func() bool {
				gateway, ok := tt.Find("网关")
				return ok && gateway.X > magpie.X+magpie.W
			})
		})
	}
}

func TestSettingsSearch_ProviderItemOpensSheet(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.open = true
	st.currentPage = "general"
	tt := ui.NewTester(func() {
		renderSettingsWindow(st)
	}, 1000, 4000)
	tt.Frame()
	if err := tt.Click("搜索设置"); err != nil {
		t.Fatal(err)
	}
	tt.Type("可执行文件路径")
	waitMagpie(t, tt, func() bool { return hasText(tt, "Claude 可执行文件路径") })
	if err := tt.Click("Claude 可执行文件路径"); err != nil {
		t.Fatal(err)
	}
	waitMagpie(t, tt, func() bool {
		open, _ := settingsTreeSheetState(st)
		return open == "provider" && hasText(tt, "可执行文件路径 Claude")
	})
}
