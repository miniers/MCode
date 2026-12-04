package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestBrowserShortcutReloadAlwaysReloads(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	tab, page := browserAttachTestPage(s, "https://example.test/a")

	// 非加载态按 ⌘R：触发 Reload。
	tab.loading = false
	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyR) {
		t.Fatal("⌘R 应返回 true")
	}
	if page.reloadCalls != 1 || page.stopCalls != 0 || !tab.loading {
		t.Fatalf("非加载态 ⌘R 应调用 Reload 且保持 loading=true，got reload=%d stop=%d loading=%v", page.reloadCalls, page.stopCalls, tab.loading)
	}

	// 加载中按 ⌘R：仍应触发 Reload 而非 Stop。
	tab.loading = true
	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyR) {
		t.Fatal("加载中 ⌘R 应返回 true")
	}
	if page.reloadCalls != 2 || page.stopCalls != 0 || !tab.loading {
		t.Fatalf("加载中 ⌘R 应继续 Reload 而非 Stop，got reload=%d stop=%d loading=%v", page.reloadCalls, page.stopCalls, tab.loading)
	}

	// 按钮行为不变：加载中点击 browserReloadOrStop 仍应停止加载。
	browserReloadOrStop(s, tab)
	if page.stopCalls != 1 || page.reloadCalls != 2 || tab.loading {
		t.Fatalf("加载中按钮应调用 Stop，got reload=%d stop=%d loading=%v", page.reloadCalls, page.stopCalls, tab.loading)
	}
}

func TestBrowserShortcutHistoryBackAndForward(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	tab, page := browserAttachTestPage(s, "https://example.test/a")
	page.entries = []string{"https://example.test/a", "https://example.test/b"}
	page.index = 1
	page.navigate(page.entries[1])

	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyBracketLeft) {
		t.Fatal("⌘[ 应返回 true")
	}
	if page.backCalls != 1 || tab.url != "https://example.test/a" {
		t.Fatalf("⌘[ 应后退到第一页，got back=%d url=%q", page.backCalls, tab.url)
	}

	// 不可继续后退时不调用 GoBack。
	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyBracketLeft) {
		t.Fatal("不可后退时 ⌘[ 也应消费快捷键返回 true")
	}
	if page.backCalls != 1 {
		t.Fatalf("不可后退时不应再调用 GoBack，got back=%d", page.backCalls)
	}

	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyBracketRight) {
		t.Fatal("⌘] 应返回 true")
	}
	if page.forwardCalls != 1 || tab.url != "https://example.test/b" {
		t.Fatalf("⌘] 应前进到第二页，got forward=%d url=%q", page.forwardCalls, tab.url)
	}

	// 不可继续前进时不调用 GoForward。
	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyBracketRight) {
		t.Fatal("不可前进时 ⌘] 也应消费快捷键返回 true")
	}
	if page.forwardCalls != 1 {
		t.Fatalf("不可前进时不应再调用 GoForward，got forward=%d", page.forwardCalls)
	}
}

func TestBrowserShortcutSwitchTabWraps(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	first, _ := browserAttachTestPage(s, "https://example.test/1")
	browserNewTab(s)
	second, _ := browserAttachTestPage(s, "https://example.test/2")
	browserNewTab(s)
	third, _ := browserAttachTestPage(s, "https://example.test/3")

	if getPreviewState(s) != third {
		t.Fatal("初始激活标签应为第三个")
	}

	// 最后一个按 ⇧⌘] 循环到第一个。
	if !handleBrowserShortcut(s, ui.Cmd|ui.Shift, ui.KeyBracketRight) {
		t.Fatal("⇧⌘] 应返回 true")
	}
	if got := getPreviewState(s); got != first {
		t.Fatalf("最后一个按 ⇧⌘] 应循环到第一个标签，got %v", got.url)
	}

	// 再次按 ⇧⌘] 切到第二个。
	if !handleBrowserShortcut(s, ui.Cmd|ui.Shift, ui.KeyBracketRight) {
		t.Fatal("⇧⌘] 应返回 true")
	}
	if got := getPreviewState(s); got != second {
		t.Fatalf("⇧⌘] 应切到第二个标签，got %v", got.url)
	}

	// 按 ⇧⌘[ 切回第一个，再按 ⇧⌘[ 循环到最后一个。
	if !handleBrowserShortcut(s, ui.Cmd|ui.Shift, ui.KeyBracketLeft) {
		t.Fatal("⇧⌘[ 应返回 true")
	}
	if got := getPreviewState(s); got != first {
		t.Fatalf("⇧⌘[ 应切回第一个标签，got %v", got.url)
	}
	if !handleBrowserShortcut(s, ui.Cmd|ui.Shift, ui.KeyBracketLeft) {
		t.Fatal("⇧⌘[ 应返回 true")
	}
	if got := getPreviewState(s); got != third {
		t.Fatalf("第一个按 ⇧⌘[ 应循环到最后一个标签，got %v", got.url)
	}
}

func TestBrowserShortcutFocusAddressAndNewTab(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	first, _ := browserAttachTestPage(s, "https://example.test/1")
	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyL) {
		t.Fatal("⌘L 应返回 true")
	}
	previewMu.Lock()
	pending := first.addressFocusPending
	first.addressFocusPending = false
	previewMu.Unlock()
	if !pending {
		t.Fatal("⌘L 应请求聚焦地址栏")
	}

	if !handleBrowserShortcut(s, ui.Cmd, ui.KeyT) {
		t.Fatal("⌘T 应返回 true")
	}
	second := getPreviewState(s)
	if second == nil || second == first || len(first.owner.tabs) != 2 {
		t.Fatalf("⌘T 应新建并切换到新标签页，tabs=%d", len(first.owner.tabs))
	}
	previewMu.Lock()
	newTabFocusPending := second.addressFocusPending
	previewMu.Unlock()
	if !newTabFocusPending {
		t.Fatal("⌘T 新建标签后应请求聚焦地址栏")
	}
}

func TestBrowserShortcutUnhandledReturnsFalse(t *testing.T) {
	if handleBrowserShortcut(nil, ui.Cmd, ui.KeyR) {
		t.Fatal("nil chatState 应返回 false")
	}

	s := &chatState{}
	defer inspectorDisposeAllSessions(s)
	browserAttachTestPage(s, "https://example.test/a")

	cases := []struct {
		name string
		mods ui.Modifiers
		key  ui.Key
	}{
		{name: "Cmd+W 留给原生菜单", mods: ui.Cmd, key: ui.KeyW},
		{name: "Cmd+A 输入框全选", mods: ui.Cmd, key: ui.KeyA},
		{name: "Alt+Cmd+R 全局运行脚本", mods: ui.Cmd | ui.Alt, key: ui.KeyR},
		{name: "无修饰键 R", mods: 0, key: ui.KeyR},
		{name: "无修饰键 [", mods: 0, key: ui.KeyBracketLeft},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if handleBrowserShortcut(s, tc.mods, tc.key) {
				t.Fatalf("未处理组合 %s 不应返回 true", tc.name)
			}
		})
	}
}

func TestBrowserShortcutPanelKeyAndKeepsAddressEditing(t *testing.T) {
	s := &chatState{}
	defer inspectorDisposeAllSessions(s)

	first, pageA := browserAttachTestPage(s, "https://example.test/a")
	inspectorSelect(s, sidePanePreviewID, false)
	browserNewTab(s)
	second, _ := browserAttachTestPage(s, "https://example.test/b")

	tt := ui.NewTester(func() { renderPreviewPanel(s) }, 640, 480)
	tt.Frame()
	tt.Advance(DurSheet + 50*time.Millisecond)

	// 先点标签按钮让面板持有焦点，但焦点不在地址栏上。
	if err := tt.Click("https://example.test/a"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if getPreviewState(s) != first {
		t.Fatal("点击第一个标签后应激活 first")
	}

	// 面板内按 ⌘L：聚焦地址栏并全选，输入新字符会直接替换原地址。
	tt.Key(ui.Cmd, ui.KeyL)
	tt.Frame()
	tt.Type("https://replaced.test")
	tt.Frame()
	previewMu.Lock()
	addrAfterL := first.addr
	previewMu.Unlock()
	if addrAfterL != "https://replaced.test" {
		t.Fatalf("⌘L 应聚焦地址栏并全选以便替换，实际 addr=%q", addrAfterL)
	}

	// 不应拦截地址栏的编辑键（退格与 ⌘A 全选）。
	tt.Key(0, ui.KeyBackspace)
	tt.Frame()
	previewMu.Lock()
	addrAfterBS := first.addr
	previewMu.Unlock()
	if addrAfterBS != "https://replaced.tes" {
		t.Fatalf("退格键应正常编辑地址栏，实际 addr=%q", addrAfterBS)
	}
	tt.Key(ui.Cmd, ui.KeyA)
	tt.Type("x")
	tt.Frame()
	previewMu.Lock()
	addrAfterSelectAll := first.addr
	previewMu.Unlock()
	if addrAfterSelectAll != "x" {
		t.Fatalf("⌘A 全选后输入应替换地址栏文本，实际 addr=%q", addrAfterSelectAll)
	}

	// 面板内按 ⌘R 刷新、按 ⇧⌘] 切换标签。
	tt.Key(ui.Cmd, ui.KeyR)
	tt.Frame()
	if pageA.reloadCalls != 1 {
		t.Fatalf("面板内 ⌘R 应刷新当前页，got reload=%d", pageA.reloadCalls)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	tt.Frame()
	if getPreviewState(s) != second {
		t.Fatalf("面板内 ⇧⌘] 应切到第二个标签，got %v", getPreviewState(s).url)
	}
}

func TestBrowserShortcutGroupInAppShortcuts(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	setShortcutOverrides(nil)
	t.Cleanup(func() { setShortcutOverrides(nil) })

	useTestLocale(t, "zh-Hans")
	zhList := appShortcuts()
	wantZH := map[string]string{
		"browser-reload":        "刷新",
		"browser-back":          "后退",
		"browser-forward":       "前进",
		"browser-focus-address": "聚焦地址栏",
		"browser-new-tab":       "新建标签页",
		"browser-close-tab":     "关闭标签页",
		"browser-switch-tab":    "上/下一个标签页",
		"browser-find":          "页面内查找",
	}
	found := make(map[string]appShortcut)
	for _, sc := range zhList {
		if _, ok := wantZH[sc.id]; ok {
			found[sc.id] = sc
		}
	}
	if len(found) != len(wantZH) {
		t.Fatalf("浏览器组条目数=%d，期望 %d", len(found), len(wantZH))
	}
	for id, wantTitle := range wantZH {
		sc := found[id]
		if sc.group != "浏览器" || sc.title != wantTitle {
			t.Errorf("%s 中文文案不符：group=%q title=%q", id, sc.group, sc.title)
		}
		if sc.bound || sc.registered || sc.customizable {
			t.Errorf("%s 应仅展示不全局注册/绑定：%+v", id, sc)
		}
	}
	if found["browser-find"].keys != previewFindShortcutLabel() {
		t.Errorf("browser-find keys=%q，期望 %q", found["browser-find"].keys, previewFindShortcutLabel())
	}

	useTestLocale(t, "en")
	for _, sc := range appShortcuts() {
		if _, ok := wantZH[sc.id]; ok && sc.group != "Browser" {
			t.Errorf("%s 英文分组应为 Browser，got %q", sc.id, sc.group)
		}
	}

	// 全局绑定无冲突。
	if conflicts := shortcutConflicts(effectiveShortcutBindings()); len(conflicts) != 0 {
		t.Fatalf("全局快捷键不应存在冲突，got %v", conflicts)
	}
}
