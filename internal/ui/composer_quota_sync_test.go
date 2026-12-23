package mcodeui

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/testenv"
)

func TestComposerQuotaPopoverStableOnDataUpdate(t *testing.T) {
	testenv.TempHome(t)
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	th := &Thread{ID: "t1", Provider: "codex"}
	setQuota := func(used float64) {
		SetChatQuotaWindowsForProvider(s, th.Provider, []ProviderQuotaWindow{
			{Label: "5 hours", Period: "5h", UsedPercent: used},
		})
	}
	setQuota(18)
	tt := quotaPopoverTester(s, th, 480, 400)
	badge := locale.T("cmpUsageItemLabel", "name", s.providerDisplayName(th.Provider))
	if err := tt.Click(badge); err != nil {
		t.Fatal(err)
	}
	hasPercent := func(percent string) bool { return roleHasName(tt, ui.RolePopup, percent) }
	waitFor(t, tt, func() bool { return hasPercent("18%") })
	if _, ok := tt.AccessByRole(ui.RolePopup, ""); !ok {
		t.Fatal("缺少额度浮窗")
	}
	readIDs := func() (anchor, popup, scroll uint64) {
		return elementID(tt, badge), elementID(tt, locale.T("cmpUsageDetails")), elementID(tt, locale.T("cmpUsageList"))
	}
	anchor, popup, scroll := readIDs()
	if anchor == 0 || popup == 0 || scroll == 0 {
		t.Fatalf("缺少额度节点，徽标 %d，浮窗 %d，列表 %d", anchor, popup, scroll)
	}
	setQuota(71)
	waitFor(t, tt, func() bool { return hasPercent("71%") })
	newAnchor, newPopup, newScroll := readIDs()
	if newAnchor != anchor || newPopup != popup || newScroll != scroll {
		t.Fatalf("更新后节点重挂，徽标 %d→%d，浮窗 %d→%d，列表 %d→%d", anchor, newAnchor, popup, newPopup, scroll, newScroll)
	}
}

type blockedComposerQuotaClient struct {
	*FakeClient
	reads chan [3]string
	gate  chan struct{}
}

func (f *blockedComposerQuotaClient) ProviderQuota(ctx context.Context, provider string) ([]ProviderQuotaWindow, error) {
	windows, err := f.FakeClient.ProviderQuota(ctx, provider)
	f.reads <- [3]string{provider, QuotaThread(ctx), QuotaModel(ctx)}
	select {
	case <-f.gate:
		return windows, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestComposerQuotaReloadsOnQuotaChange(t *testing.T) {
	testenv.TempHome(t)
	fake := &blockedComposerQuotaClient{FakeClient: NewFakeClient(), reads: make(chan [3]string, 10), gate: make(chan struct{}, 3)}
	s := newChatState(fake)
	closeState := sync.OnceFunc(s.close)
	t.Cleanup(closeState)
	setQuota := func(used float64) {
		fake.mu.Lock()
		fake.providerQuotaResult = []ProviderQuotaWindow{{Label: "5 hours", Period: "5h", UsedPercent: used}}
		fake.mu.Unlock()
	}
	setQuota(12)
	tt := quotaPopoverTester(s, &Thread{ID: "t1", Provider: "codex"}, 480, 400)
	// 同一个状态再次绑定时只保留一个监听者。
	s.subscribeComposerQuotaChanges()
	fake.mu.Lock()
	watcherCount := len(fake.quotaWatchers)
	fake.mu.Unlock()
	if watcherCount != 1 {
		t.Fatalf("订阅数 = %d，预期 1", watcherCount)
	}
	fake.gate <- struct{}{}
	waitFor(t, tt, func() bool {
		ws := getChatQuotaWindowsForProvider(s, "codex")
		return len(ws) == 1 && ws[0].UsedPercent == 12
	})
	s.loadComposerQuotaForProvider("pi:magpie-jp", "bee-1", "magpie-jp/auto", false)
	want := [3]string{"pi:magpie-jp", "bee-1", "magpie-jp/auto"}
	read := func(expected [3]string) {
		t.Helper()
		waitFor(t, tt, func() bool { return len(fake.reads) > 0 })
		if got := <-fake.reads; got != expected {
			t.Fatalf("读取参数 = %q，预期 %q", got, expected)
		}
	}
	read([3]string{"codex", "", ""})
	read(want)
	setQuota(48)
	for range 5 {
		fake.EmitQuotaChange("magpie-jp")
	}
	key := "pi:magpie-jp@bee-1"
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.quotaReloadTimer == nil && s.quotaReloadPending[key]
	})
	if calls := fake.ProviderQuotaCalls(); len(calls) != 2 {
		t.Fatalf("在途读取期间发起了重复调用 %v", calls)
	}
	fake.gate <- struct{}{}
	read(want)
	fake.gate <- struct{}{}
	waitFor(t, tt, func() bool {
		ws := quotaGroupWindows(s, quotaStripGroup{provider: want[0], threadID: want[1], model: want[2]})
		return len(ws) == 1 && ws[0].UsedPercent == 48
	})
	if calls := fake.RefreshProviderQuotaCalls(); len(calls) != 0 {
		t.Fatalf("通知触发了上游刷新 %v", calls)
	}
	fake.EmitQuotaChange("magpie-jp")
	closeState()
	fake.mu.Lock()
	watcherCount = len(fake.quotaWatchers)
	fake.mu.Unlock()
	if watcherCount != 0 {
		t.Fatalf("关闭后订阅数 = %d，预期 0", watcherCount)
	}
}

// TestComposerQuotaPollsWhileMounted 校验不打开面板、没有额度通知时，额度条也会定期更新。
func TestComposerQuotaPollsWhileMounted(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	setQuota := func(used float64) {
		fake.mu.Lock()
		fake.providerQuotaResult = []ProviderQuotaWindow{{Label: "5 hours", Period: "5h", UsedPercent: used}}
		fake.mu.Unlock()
	}
	expire := func() {
		s.mu.Lock()
		s.quotaLoadedProviders["codex"] = time.Now().Add(-2 * time.Minute)
		s.mu.Unlock()
	}
	var tt *ui.Tester
	// 加载标记在 UI 线程同步写入，读取完成时间在后台写入，两者都没变才算没有发起读取。
	assertNoRead := func(when string) {
		t.Helper()
		s.mu.Lock()
		before := s.quotaLoadedProviders["codex"]
		s.mu.Unlock()
		tt.Advance(composerQuotaPollInterval)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.quotaLoadingProviders["codex"] || !s.quotaLoadedProviders["codex"].Equal(before) {
			t.Fatalf("%s不应读取额度", when)
		}
	}
	setQuota(17)
	th := &Thread{ID: "t1", Provider: "codex", IsRunning: true}
	tt = quotaPopoverTester(s, th, 480, 400)
	waitFor(t, tt, func() bool { return hasText(tt, "17%") })

	// 未满一分钟时不重复读取。
	assertNoRead("节流期内")

	// 窗口在后台但会话运行中：数据过期后自动更新。
	s.windowActive.Store(false)
	setQuota(42)
	expire()
	tt.Advance(composerQuotaPollInterval)
	waitFor(t, tt, func() bool { return hasText(tt, "42%") })

	// 窗口在后台且会话空闲：不读取；回到前台后恢复。
	th.IsRunning = false
	setQuota(63)
	expire()
	assertNoRead("后台空闲时")
	s.windowActive.Store(true)
	tt.Advance(composerQuotaPollInterval)
	waitFor(t, tt, func() bool { return hasText(tt, "63%") })
	assertReactiveClean(t, tt, "composer_usage_panel")
}

func TestQuotaAccountRefreshStateShown(t *testing.T) {
	testenv.TempHome(t)
	var windows []ProviderQuotaWindow
	for i, state := range []string{"waiting", "running", "failed"} {
		windows = append(windows, ProviderQuotaWindow{
			Account: fmt.Sprintf("account-%d@example.com", i), Label: "Gemini Models", Period: "5h",
			RefreshState: state, UsedPercent: float64(21 + i),
		})
	}
	keys := []string{"miscQuotaAccountWaiting", "miscQuotaAccountRunning", "miscQuotaAccountFailed"}
	for _, size := range []int{1, 3} {
		groups := composerQuotaGroupModels("agy", "Antigravity", windows[:size], "", "", time.Now())
		tt := ui.NewTester(func() {
			ui.Box().Style(style.Width(quotaPopoverWidth)).Children(func() {
				renderQuotaGroupList("quota-sync-", groups, quotaGroupListOptions{})
			})
		}, 480, 400)
		tt.Frame()
		for i, key := range keys[:size] {
			status := locale.T(key)
			pct := fmt.Sprintf("%d%%", 21+i)
			if status == key || !tt.HasText(status) || !hasText(tt, pct) {
				t.Fatalf("账号行缺少 %q 或 %q，当前文本 %q", status, pct, tt.Texts())
			}
		}
	}
}

func TestTrayQuotaReloadsOnQuotaChange(t *testing.T) {
	fake := NewFakeClient()
	var fetches atomic.Int32
	gate := make(chan struct{})
	defer close(gate)
	mainCalls := make(chan func(), 12)
	oldRunOnMain := trayPanelRunOnMain
	trayPanelRunOnMain = func(fn func()) { mainCalls <- fn }
	t.Cleanup(func() { trayPanelRunOnMain = oldRunOnMain })
	panel := NewTrayQuotaPanel(TrayQuotaPanelOptions{
		Subscribe: fake.SubscribeQuotaChanges,
		Fetch: func(ctx context.Context) []TrayQuotaGroup {
			n := fetches.Add(1)
			if n == 1 {
				select {
				case <-gate:
				case <-ctx.Done():
					return nil
				}
			}
			return []TrayQuotaGroup{{Provider: "agy", Windows: []ProviderQuotaWindow{{UsedPercent: float64(n * 24)}}}}
		},
	})
	t.Cleanup(panel.Stop)
	tt := ui.NewTester(func() {}, 100, 100)
	fake.EmitQuotaChange("agy")
	waitFor(t, tt, func() bool { return fetches.Load() == 1 })
	for range 5 {
		fake.EmitQuotaChange("agy")
	}
	waitFor(t, tt, func() bool {
		panel.mu.Lock()
		defer panel.mu.Unlock()
		return panel.pendingForceRefresh
	})
	if n := fetches.Load(); n != 1 {
		t.Fatalf("在途读取期间 Fetch 调用数 = %d，预期 1", n)
	}
	select {
	case gate <- struct{}{}:
	case <-time.After(uiWaitTimeout):
		t.Fatal("Fetch 未接收继续信号")
	}
	// 两次读取各投递三次 UI 回调，最后一次回调发出后后台读取已完成。
	for range 6 {
		select {
		case fn := <-mainCalls:
			fn()
		case <-time.After(uiWaitTimeout):
			t.Fatal("缺少 Fetch 的 UI 回调")
		}
	}
	panel.mu.Lock()
	groups := panel.groups
	panel.mu.Unlock()
	if len(groups) != 1 || len(groups[0].Windows) != 1 || groups[0].Windows[0].UsedPercent != 48 {
		t.Fatalf("托盘未显示第二次读取结果 %+v", groups)
	}
	panel.Stop()
	fake.mu.Lock()
	watcherCount := len(fake.quotaWatchers)
	fake.mu.Unlock()
	if watcherCount != 0 {
		t.Fatalf("停止后订阅数 = %d，预期 0", watcherCount)
	}
}
