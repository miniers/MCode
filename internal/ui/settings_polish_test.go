package mcodeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/testenv"
)

func TestSettingsNavGroupHeadersAndMagpieDot(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.customEndpoints = []CustomEndpoint{{ID: "gw", Name: "测试网关", BaseURL: "https://example.com/v1", Enabled: true, Magpie: true, HasAPIKey: true}}
	fake.SetPiMagpieEndpoints([]PiMagpieEndpoint{{ID: "gw"}})
	s := newChatState(&routeTestClient{FakeClient: fake})
	t.Cleanup(s.close)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.open = true
	tt := ui.NewTester(func() { renderSettingsNav(st) }, 900, 1400)
	waitMagpie(t, tt, func() bool {
		_, ok := tt.Find("已连接")
		return ok
	})
	for _, group := range []string{"基础", "AI 与代理", "开发与连接"} {
		if _, ok := tt.Find(group); !ok {
			t.Fatalf("未找到导航分组 %s", group)
		}
	}
	for _, text := range tt.Texts() {
		if strings.Contains(text, "Magpie") && strings.Contains(text, "·") {
			t.Fatalf("Magpie 导航文字不应含状态后缀: %q", text)
		}
	}

	t.Run("未连接时不显示圆点", func(t *testing.T) {
		fake := NewFakeClient()
		s := newChatState(&routeTestClient{FakeClient: fake})
		t.Cleanup(s.close)
		st := NewSettingsState(settingsTestDir(t), nil, s)
		st.open = true
		tt := ui.NewTester(func() { renderSettingsNav(st) }, 900, 1400)
		waitMagpie(t, tt, func() bool {
			_, known := magpieConnected(st)
			_, ok := tt.Find("Magpie")
			return known && ok
		})
		if _, ok := tt.Find("已连接"); ok {
			t.Fatal("未连接时不应显示连接圆点")
		}
	})
}

func TestSettingsNavTitleFontSize(t *testing.T) {
	if settingsNavTitleFontSize < TypeBody || settingsNavTitleFontSize <= TypeFootnote {
		t.Fatalf("导航页名字号 = %v，应不小于 %v 且大于 %v", settingsNavTitleFontSize, TypeBody, TypeFootnote)
	}
}

// TestSettingsNavSearchTriggersLazyLoad 验证导航搜索把当前页滤掉时会自动切到第一个可见页，
// 并真的触发目标页的懒加载：渲染期只登记待切页，再由 applyPendingPageSwitch（详情区每帧开头）
// 走同一个 selectSettingsPage，以前渲染期直接写 currentPage，模型与供应商列表永远不会被拉取。
func TestSettingsNavSearchTriggersLazyLoad(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.open = true
	st.currentPage = "general"
	// 「供应商」只出现在模型与供应商页的关键词里，general 页不匹配。
	st.navSearch.Set("供应商")

	// 真实布局里导航先渲染、详情区随后在同一帧开头执行待切页，这里照样复现。
	tt := ui.NewTester(func() {
		st.bindUI(ui.Current())
		renderSettingsNav(st)
		ui.Effect(func() {
			st.domainSignal(settingsDomainShell).Get()
			st.applyPendingPageSwitch()
		})
	}, 900, 1400)
	tt.Frame()

	st.mu.Lock()
	page := st.currentPage
	st.mu.Unlock()
	if page != "models" {
		t.Fatalf("搜索「供应商」应自动切到模型与供应商页，实际 %q", page)
	}

	// 懒加载真跑了：loadProviderRows 先把 loading 置起，再由后台 goroutine 收尾置 loaded。
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.providerRows.loaded
	})
}

// TestSettingsExtra_ShortcutOverridePersistsImmediately 验证显式覆盖（行内重置等）走 updateAndSave
// 立即落盘，而输入框的逐键输入只改草稿、由 flushShortcutDrafts 防抖合并落盘（见
// TestSettingsExtra_ShortcutDraftDebouncedSave）。
func TestSettingsExtra_ShortcutOverridePersistsImmediately(t *testing.T) {
	t.Cleanup(func() { setShortcutOverrides(nil) })
	dataDir := settingsTestDir(t)
	st := NewSettingsState(dataDir, nil, nil)

	st.applyShortcutOverride("toggle-diff", "Alt+Cmd+D")
	st.applyShortcutOverride("toggle-diff", "Alt+Cmd+K")

	if cfg, err := config.Load(dataDir); err != nil {
		t.Fatalf("load saved config failed: %v", err)
	} else if got := cfg.Shortcuts.ShortcutOverrides["toggle-diff"]; got != "Alt+Cmd+K" {
		t.Fatalf("显式覆盖应立即落盘为最后一次值，磁盘上是 %q", got)
	}
}
