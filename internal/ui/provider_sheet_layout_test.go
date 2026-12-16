package mcodeui

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/testenv"
)

func TestProviderSheetSectionForRow(t *testing.T) {
	cases := []struct {
		name string
		kind string
		id   string
		row  string
		want string
	}{
		{"预设的模型行", "preset", "openai", "row-preset-form-model", "sec-provider-models"},
		{"自定义端点的地址行", "custom", "my-endpoint", "row-endpoint-form-baseurl", "sec-provider-account"},
		{"Claude 的 Magpie 接入行", "cli", "claude", "row-provider-magpie", ""},
		{"Claude 命令行行", "cli", "claude", "row-claude-bin", "sec-provider-cli"},
		{"通用命令行行", "cli", "codex", "row-provider-bin", "sec-provider-cli"},
		{"模型行", "cli", "claude", "provider-model-sonnet", "sec-provider-models"},
		{"账号行", "cli", "claude", "row-provider-account", "sec-provider-account"},
		{"agy 通道", "cli", "agy", "row-agy-channel", "sec-agy-channel"},
		{"agy 通道更新", "cli", "agy", "row-agy-channel-update", "sec-agy-channel"},
		{"agy 调度策略", "cli", "agy", "sec-agy-routing-strategy", "sec-agy-strategy"},
		{"agy 会话保持模式", "cli", "agy", "sec-agy-routing-affinity", "sec-agy-affinity"},
		{"agy 冷却账号", "cli", "agy", "sec-agy-routing-sink", "sec-agy-routing"},
		{"agy 浏览器登录", "cli", "agy", "row-agy-browser-login", "sec-agy-accounts"},
		{"agy 终端登录", "cli", "agy", "row-agy-terminal-login", "sec-agy-advanced-login"},
		{"未知供应商类型", "unknown", "x", "row-provider-magpie", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := providerSheetSectionForRow(tc.kind, tc.id, tc.row); got != tc.want {
				t.Fatalf("providerSheetSectionForRow(%q, %q, %q) = %q，期望 %q", tc.kind, tc.id, tc.row, got, tc.want)
			}
		})
	}
}

func Test供应商面板_身份区(t *testing.T) {
	tt, st := openProvidersPageTest(t, NewFakeClient())
	clickProviderDetailTabForTest(t, tt, "claude", "")
	waitFor(t, tt, func() bool {
		sheet, _ := settingsTreeSheetState(st)
		_, id := currentProviderSheet(st)
		return sheet == "provider" && id == "claude" && hasText(tt, "关闭供应商")
	})
	for _, want := range []string{"Claude", "未安装", "安装"} {
		if !hasText(tt, want) {
			t.Fatalf("身份区缺少 %q：%v", want, tt.Texts())
		}
	}
}

func Test供应商面板_单页与高级折叠(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{ID: "claude", Name: "Claude", Available: true, Models: []ModelInfo{{ID: "test-model", Name: "测试模型"}}}})
	tt, _ := openProvidersPageTest(t, fake)
	clickProviderDetailTabForTest(t, tt, "claude", "")
	waitFor(t, tt, func() bool {
		return hasText(tt, "账号") && hasText(tt, "模型") && hasText(tt, "可执行文件路径")
	})
	if hasText(tt, "返回概览") || hasText(tt, "展开高级") || hasText(tt, "收起高级") {
		t.Fatalf("高级设置应直接平铺展开：%v", tt.Texts())
	}
}

func Test供应商面板_重新打开收起高级(t *testing.T) {
	tt, st := openProvidersPageTest(t, NewFakeClient())
	clickProviderDetailTabForTest(t, tt, "claude", "命令行")
	waitFor(t, tt, func() bool { return hasText(tt, "可执行文件路径") })
	closeSettingsSheet(st)
	tt.Frame()
	openProviderSheet(st, "cli", "claude")
	waitFor(t, tt, func() bool {
		return hasText(tt, "可执行文件路径") && !hasText(tt, "展开高级")
	})
}

func Test供应商面板_模型节顶部Magpie接入(t *testing.T) {
	fake := NewFakeClient()
	setting := routeTestSetting("claude", agentMagpieModeInject)
	fake.SetAgentMagpie(setting)
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	openProviderSheet(st, "cli", "claude")
	body := ui.NewTester(func() { renderActiveSettingsTreeSheet(st) }, 1200, 4000)
	waitFor(t, body, func() bool { return hasText(body, "Magpie 接入") && hasText(body, "仅 mcode") })
	if !hasText(body, "Magpie 接入") {
		t.Fatalf("模型节缺少 Magpie 接入行：%v", body.Texts())
	}
	if _, ok := body.Find(magpieAgentRouteLabel(magpieAgentTitle("claude"))); ok {
		t.Fatalf("模型节不应再内联路由分段：%v", body.Texts())
	}
	for _, text := range body.Texts() {
		if text == "路由" {
			t.Fatal("不应有独立路由节标题")
		}
	}
	// 标题栏不再重复分段。
	hero := ui.NewTester(func() { renderProviderSheetHero(st) }, 1200, 2400)
	hero.Frame()
	if _, ok := hero.Find(magpieAgentRouteLabel(magpieAgentTitle("claude"))); ok {
		t.Fatalf("标题栏不应再显示路由分段：%v", hero.Texts())
	}
}

func Test供应商面板_搜索命令行自动展开高级(t *testing.T) {
	tt, st := openProvidersPageTest(t, NewFakeClient())
	openProviderSheet(st, "cli", "claude")
	openSettingsSheetFrom(st, "provider", "row-claude-bin", "")
	st.mu.Lock()
	st.jumpToItemID = "row-claude-bin"
	st.mu.Unlock()
	waitFor(t, tt, func() bool {
		return hasText(tt, "可执行文件路径")
	})
	tt.Frame()
	st.mu.Lock()
	jump := st.jumpToItemID
	st.mu.Unlock()
	if jump != "" {
		t.Fatalf("命令行目标行渲染后应消费跳转标记，实际 %q", jump)
	}
}

func Test供应商面板_模型目录显示模型ID(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetProviders([]ProviderInfo{{
		ID: "claude", Name: "Claude", Available: true,
		Models: []ModelInfo{
			{ID: "sonnet-catalog", Name: "目录 Sonnet"},
			{ID: "unnamed-catalog"},
		},
	}})
	tt, _ := openProvidersPageTest(t, fake)
	clickProviderDetailTabForTest(t, tt, "claude", "")
	waitFor(t, tt, func() bool { return hasText(tt, "目录 Sonnet") && hasText(tt, "sonnet-catalog") })
	if !hasText(tt, "unnamed-catalog") {
		t.Fatalf("无名称的模型应使用 ID 作为标题：%v", tt.Texts())
	}
}

func Test供应商面板_预设没有高级折叠区(t *testing.T) {
	fake := NewFakeClient()
	fake.providerSettings = []ProviderSetting{{ID: "deepseek", Name: "DeepSeek", Kind: "api", BaseURL: "https://api.deepseek.com/v1", DefaultModel: "deepseek-chat"}}
	tt, st := openProvidersPageTest(t, fake)
	openProviderSheet(st, "preset", "deepseek")
	waitFor(t, tt, func() bool {
		return hasText(tt, "接口地址（BaseURL）") && hasText(tt, "默认模型") && hasText(tt, "密钥（API Key）")
	})
	if hasText(tt, "展开高级") || hasText(tt, "返回概览") {
		t.Fatalf("预设应直接显示全部内容：%v", tt.Texts())
	}
}

func Test供应商面板_agy滚动后展开高级(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{{ID: "acc-1", Email: "agy-user@example.com", Status: accounts.StatusActive}}
	fake.agyDefaultAccountID = "acc-1"
	tt, st := openProvidersPageTest(t, fake)
	clickProviderDetailTabForTest(t, tt, "agy", "")
	waitFor(t, tt, func() bool { return hasText(tt, "agy-user@example.com") && hasText(tt, "终端登录（备用）") })
	login, ok := tt.Find("浏览器登录")
	if !ok {
		t.Fatalf("账号节缺少浏览器登录按钮：%v", tt.Texts())
	}
	tt.Scroll(ui.Point{X: login.X + login.W/2, Y: login.Y + login.H/2}, 0, 1e6)
	tt.Frame()
	if kind, id := currentProviderSheet(st); kind != "cli" || id != "agy" {
		t.Fatalf("滚动后 agy 面板应仍然打开，当前为 %q/%q", kind, id)
	}
}

func TestProviderSheetScrolls(t *testing.T) {
	testenv.TempHome(t)
	resetProviderSheetLayoutForTest()
	t.Cleanup(resetProviderSheetLayoutForTest)
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{
		{ID: "acc-1", Email: "u1@example.com", Status: accounts.StatusActive},
		{ID: "acc-2", Email: "u2@example.com", Status: accounts.StatusActive},
		{ID: "acc-3", Email: "u3@example.com", Status: accounts.StatusActive},
		{ID: "acc-4", Email: "u4@example.com", Status: accounts.StatusActive},
	}
	fake.agyDefaultAccountID = "acc-1"
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	openProviderSheet(st, "cli", "agy")
	t.Cleanup(func() { closeSettingsSheet(st) })
	tt := ui.NewTester(func() { renderActiveSettingsTreeSheet(st) }, 1200, 900)
	waitFor(t, tt, func() bool {
		return hasText(tt, "u1@example.com") && hasText(tt, "终端登录（备用）")
	})
	tt.Advance(DurSheet)
	card, ok := tt.Find("设置面板 供应商")
	if !ok {
		t.Fatal("未找到供应商面板")
	}
	before, ok := tt.Find("u1@example.com")
	if !ok {
		t.Fatal("未找到账号行")
	}
	center := ui.Point{X: card.X + card.W/2, Y: card.Y + card.H/2}
	tt.Scroll(center, 0, 100000)
	tt.Frame()
	tt.Frame()
	after, ok := tt.Find("u1@example.com")
	if !ok {
		t.Fatal("向下滚动后未找到账号行")
	}
	if after.Y >= before.Y {
		t.Fatalf("供应商弹窗未向下滚动：before.Y=%v，after.Y=%v", before.Y, after.Y)
	}
	tt.Scroll(center, 0, -100000)
	tt.Frame()
	tt.Frame()
	restored, ok := tt.Find("u1@example.com")
	if !ok {
		t.Fatal("向上滚动后未找到账号行")
	}
	if restored.Y <= after.Y {
		t.Fatalf("供应商弹窗未向上滚动：after.Y=%v，restored.Y=%v", after.Y, restored.Y)
	}
	assertReactiveClean(t, tt, "provider_sheet_layout")
}

func Test供应商面板_agy常用节与高级提示(t *testing.T) {
	tt, _ := openProvidersPageTest(t, NewFakeClient())
	clickProviderDetailTabForTest(t, tt, "agy", "")
	waitFor(t, tt, func() bool {
		return hasText(tt, "调度策略") && hasText(tt, "会话保持模式") && hasText(tt, "终端登录（备用）")
	})
	if hasText(tt, "展开高级") || hasText(tt, "收起高级") {
		t.Fatalf("agy 高级区应直接摊开：%v", tt.Texts())
	}
}

// 动态目录在面板打开后才探测到：抽屉必须重建，否则一直停在占位行。
func Test供应商面板_目录刷新后重建模型列表(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	placeholder := []ProviderInfo{{ID: "acme", Name: "acme", Available: true, Models: []ModelInfo{{ID: "default", Name: "默认"}}}}
	fake.SetProviders(placeholder)
	// 挡住打开面板时的自动探测，先断言刷新中，再放行。
	started, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	client := modelsRefreshTestClient{Client: fake, refresh: func(ctx context.Context) ([]ProviderInfo, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return fake.RefreshProviders(ctx)
	}}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(client))
	setChatSettings(st.chat, st)
	st.chat.providers = placeholder
	st.open = true
	st.currentPage = "models"
	openProviderSheet(st, "cli", "acme")
	tt := ui.NewTester(func() { renderSettingsWindowContent(st, st.chat) }, 1200, 2400)
	waitFor(t, tt, func() bool {
		return hasText(tt, "正在刷新…") && !hasText(tt, "Grok 4") && !providerModelRowShown(tt, "默认")
	})
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("打开面板没有发起探测")
	}

	probed := []ProviderInfo{{ID: "acme", Name: "acme", Available: true, Models: []ModelInfo{{ID: "grok-4", Name: "Grok 4"}}}}
	fake.SetProviders(probed)
	close(release)
	waitFor(t, tt, func() bool {
		return hasText(tt, "Grok 4") && !hasText(tt, "正在刷新…") && !providerModelRowShown(tt, "默认")
	})
}

// providerModelRowShown 只看供应商面板的模型行。Find 按 label 精确匹配，
// 页面背景里的「默认」不带这个 key。
func providerModelRowShown(tt *ui.Tester, title string) bool {
	_, ok := tt.Find("provider-model-" + title)
	return ok
}
