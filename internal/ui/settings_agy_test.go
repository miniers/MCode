package mcodeui

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/providers/agy/quota"
	"mcode/internal/testenv"
)

func openAgySettingsTest(t *testing.T, fake *FakeClient) (*ui.Tester, *SettingsState) {
	t.Helper()
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	tt := ui.NewTester(func() {
		ui.Column().Key("agy-test-sheet").Children(func() { renderAgyProviderSheetSections(st) })
	}, 1000, 4000)
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.agy.loaded && !st.agy.loading && !st.agy.refreshBusy
	})
	return tt, st
}

// clickSettingsAdvancedLabel 把设置详情区滚到底，再点击页底高级区里的文案。
// 高级区默认收起且位于页底，展开后常在首屏之外，直接按坐标点击会落到窗口外。
func clickSettingsAdvancedLabel(t *testing.T, tt *ui.Tester, label string, width, height float32) {
	t.Helper()
	if _, ok := tt.Find("设置详情列"); !ok {
		if err := tt.Click(label); err != nil {
			t.Fatal(err)
		}
		return
	}
	if err := settingsClick(t, tt, label); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsAgy_RefreshAndRoutingErrorsVisible(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{{ID: "account-1", Status: accounts.StatusActive, On: true}}
	fake.agyRefreshQuotaErr = fmt.Errorf("quota unavailable")
	fake.agyRoutingErr = fmt.Errorf("routing unreadable")
	tt, _ := openAgySettingsTest(t, fake)
	// 首次加载前没有账号快照，手动刷新已加载的账号以触发额度错误。
	clickWhenSettled(t, tt, "刷新额度")
	waitFor(t, tt, func() bool { return hasText(tt, "刷新额度失败: quota unavailable") })
	waitFor(t, tt, func() bool { return hasText(tt, "保存路由配置失败: routing unreadable") })
	// 路由错误挂在开关行下方：行标题与开关都还在，说明错误不是靠副标题撑住的。
	for _, text := range []string{"调度", "冷却后的账号排到最后", "切换冷却后的账号排到最后"} {
		if !hasText(tt, text) {
			t.Fatalf("路由区缺少 %q: %v", text, tt.Texts())
		}
	}
}

func TestSettingsAgy_OptimisticQuotaAndCooldown(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{{
		ID: accounts.SystemAccountID, Status: accounts.StatusActive,
		QuotaReadAt: time.Now().Add(-time.Hour).Format(time.RFC3339),
		Quota: map[string]accounts.QuotaGroup{
			quota.GroupGemini: {UsedPercent: 100, ResetAt: time.Now().Add(-time.Minute).Format(time.RFC3339)},
		},
		CoolingUntil: time.Now().Add(time.Minute),
	}}
	tt, _ := openAgySettingsTest(t, fake)
	waitFor(t, tt, func() bool {
		return hasText(tt, "已用 0%") && hasText(tt, "路由冷却中")
	})
}

func TestAgyTerminalCommandQuotesPaths(t *testing.T) {
	cmd := agyTerminalCommand("/tmp/agy bin", []string{"HOME=/tmp/user's home", "GEMINI_FORCE_FILE_STORAGE=true"}, []string{"--gemini_dir=/tmp/user's home/.gemini"})
	if !strings.Contains(cmd, "'HOME=/tmp/user'\"'\"'s home'") || !strings.Contains(cmd, "'--gemini_dir=/tmp/user'\"'\"'s home/.gemini'") {
		t.Fatalf("paths not safely quoted: %s", cmd)
	}
	if !strings.Contains(cmd, "'/tmp/agy bin'") {
		t.Fatal("configured binary was not quoted")
	}
}

// (a) 账号列表渲染出两个账号的邮箱、“系统”“默认”徽章和“已用 N%”。
func TestSettingsAgy_AccountListRender(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{
		{
			ID:     accounts.SystemAccountID,
			Email:  "system@example.com",
			Label:  "系统默认账号",
			Status: accounts.StatusActive,
			Quota: map[string]accounts.QuotaGroup{
				quota.GroupGemini: {
					UsedPercent: 25.0,
					ResetAt:     time.Now().Add(2 * time.Hour).Format(time.RFC3339),
				},
			},
			QuotaReadAt: time.Now().Format(time.RFC3339),
		},
		{
			ID:     "acc-personal",
			Email:  "developer@example.com",
			Label:  "个人账号",
			Status: accounts.StatusActive,
			Tier:   "Pro",
			Quota: map[string]accounts.QuotaGroup{
				quota.GroupGemini: {
					UsedPercent: 60.0,
					ResetAt:     time.Now().Add(5 * time.Hour).Format(time.RFC3339),
				},
				quota.GroupGemini + " 7d": {
					UsedPercent: 40.0,
					ResetAt:     time.Now().Add(48 * time.Hour).Format(time.RFC3339),
				},
				quota.GroupClaudeGPT: {
					UsedPercent: 80.0,
					ResetAt:     time.Now().Add(5 * time.Hour).Format(time.RFC3339),
				},
			},
			QuotaReadAt: time.Now().Format(time.RFC3339),
		},
	}
	fake.agyDefaultAccountID = accounts.SystemAccountID

	tt, _ := openAgySettingsTest(t, fake)

	waitFor(t, tt, func() bool {
		return hasText(tt, "system@example.com") &&
			hasText(tt, "developer@example.com") &&
			hasText(tt, "系统") &&
			hasText(tt, "默认") &&
			hasText(tt, "Gemini:") &&
			hasText(tt, "Gemini 周额度:") &&
			hasText(tt, "已用 25%") &&
			hasText(tt, "已用 60%") &&
			hasText(tt, "已用 40%")
	})
	if hasText(tt, "Claude/GPT") || hasText(tt, "已用 80%") {
		t.Fatalf("settings agy quota must not show Claude/GPT, texts: %q", tt.Texts())
	}
}

// (b) 系统账号没有可用删除按钮，点非系统账号删除→确认后假 Client 记录到 AgyRemove 调用。
func TestSettingsAgy_DeleteSystemAndNonSystemAccount(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{
		{
			ID:     accounts.SystemAccountID,
			Email:  "sys@example.com",
			Status: accounts.StatusActive,
		},
		{
			ID:     "acc-to-delete",
			Email:  "del@example.com",
			Status: accounts.StatusActive,
		},
	}
	fake.agyDefaultAccountID = accounts.SystemAccountID
	fake.agyBoundConversations = map[string][]string{
		"acc-to-delete": {"conv-1", "conv-2"},
	}

	tt, _ := openAgySettingsTest(t, fake)

	waitFor(t, tt, func() bool {
		return hasText(tt, "sys@example.com") && hasText(tt, "del@example.com")
	})

	// 确认系统账号提示“系统账号不可删除”且无可用删除按钮
	if !hasText(tt, "系统账号不可删除") {
		t.Fatalf("expected system account to display '系统账号不可删除'")
	}

	// 点非系统账号的“删除”按钮进入确认态
	clickWhenSettled(t, tt, "删除")

	// 验证确认态提示及绑定会话提示
	waitFor(t, tt, func() bool {
		return hasText(tt, "确认删除") && hasText(tt, "2 个会话绑定")
	})

	// 点击“确认删除”
	clickWhenSettled(t, tt, "确认删除")

	// 验证假 Client 记录到 AgyRemove 调用
	waitFor(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		for _, id := range fake.agyRemovedIDs {
			if id == "acc-to-delete" {
				return true
			}
		}
		return false
	})
}

// (c) AgyAccounts 返回错误时显示错误文本和“重试”。
func TestSettingsAgy_AccountsErrorAndRetry(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccountsErr = fmt.Errorf("网络连接超时无法拉取账号")

	tt, _ := openAgySettingsTest(t, fake)

	// 验证显示错误文本和“重试”按钮
	waitFor(t, tt, func() bool {
		return hasText(tt, "网络连接超时无法拉取账号") && hasText(tt, "重试")
	})

	// 修复错误并点击“重试”
	fake.mu.Lock()
	fake.agyAccountsErr = nil
	fake.agyAccounts = []accounts.Account{
		{
			ID:    accounts.SystemAccountID,
			Email: "recovered@example.com",
		},
	}
	fake.mu.Unlock()

	clickWhenSettled(t, tt, "重试")

	waitFor(t, tt, func() bool {
		return hasText(tt, "recovered@example.com")
	})
}

// (d) 空列表显示“还没有 agy 账号”。
func TestSettingsAgy_EmptyAccounts(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{}

	tt, _ := openAgySettingsTest(t, fake)

	waitFor(t, tt, func() bool {
		return hasText(tt, "还没有 agy 账号")
	})
}

// (e) 页面打开时先用 provider-status-cache.json 里的账号快照渲染：
// 账号管理器未接线（AgyAccounts 报错）时也不应显示「未登录」。
func TestSettingsAgy_SwarmtesAccountsFromCache(t *testing.T) {
	testenv.TempHome(t)
	dataDir := settingsTestDir(t)

	updateProviderStatusCache(dataDir, func(cache *providerStatusCache) {
		cache.AgyAccounts = []accounts.Account{
			{ID: "cached-1", Email: "cached@example.com", Status: accounts.StatusActive},
		}
		cache.AgyDefaultID = "cached-1"
	})

	fake := NewFakeClient()
	fake.agyAccountsErr = errors.New("agy accounts are not configured")

	st := NewSettingsState(dataDir, nil, newChatState(fake))
	tt := ui.NewTester(func() {
		ui.Column().Key("agy-cache-test-sheet").Children(func() { renderAgyProviderSheetSections(st) })
	}, 1000, 4000)

	// 刷新失败不会清空缓存里的账号快照
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.agy.accounts) == 1 && st.agy.accounts[0].ID == "cached-1" && st.agy.err != ""
	})

	// 刷新失败时面板仍展示缓存账号及错误。
	waitFor(t, tt, func() bool {
		return hasText(tt, "cached@example.com") && hasText(tt, "agy accounts are not configured")
	})
}

// (g) 关掉的账号（On=false）徽章显示「已停用」：启用开关只写 On，状态仍是 active。
func TestSettingsAgy_DisabledAccountBadge(t *testing.T) {
	fake := NewFakeClient()
	fake.agyAccounts = []accounts.Account{{
		ID:     "acc-off",
		Email:  "off@example.com",
		Status: accounts.StatusActive,
		On:     false,
	}}
	tt, _ := openAgySettingsTest(t, fake)
	waitFor(t, tt, func() bool {
		return hasText(tt, "off@example.com") && hasText(tt, "已停用")
	})
}

// (h2) 只有系统账号且本机没有凭证时：状态徽章显示「未登录」、卡片提示缺少凭证，刷新额度跳过系统账号。
func TestSettingsAgy_SystemAccountWithoutLocalLogin(t *testing.T) {
	fake := NewFakeClient()
	// agy 已安装，只是本机没有登录凭证：供应商列表要明确报告可用，
	// 否则行摘要会按「未安装」渲染。
	fake.providers = []ProviderInfo{{ID: "agy", Name: "Antigravity", Available: true}}
	fake.agyAccounts = []accounts.Account{{
		ID:     accounts.SystemAccountID,
		Label:  "系统账号",
		Status: accounts.StatusActive,
		On:     true,
	}}
	tt, st := openAgySettingsTest(t, fake)

	// 本机凭证由宿主环境决定，测试里固定为「未登录」。
	st.mu.Lock()
	st.agy.localLogin = false
	st.mu.Unlock()
	st.invalidate()

	// 本机登录凭证与「刷新额度」都在「账号与额度」页签。

	waitFor(t, tt, func() bool {
		return hasText(tt, "本机未检测到 agy 登录凭证") && hasText(tt, "未登录")
	})

	fake.mu.Lock()
	before := len(fake.agyRefreshCalls)
	fake.mu.Unlock()

	// 按钮的 Label 是可见文案「刷新额度」，Key（agy-top-refresh-quota-btn）不参与查找，
	// 所以按文案点击。
	clickWhenSettled(t, tt, "刷新额度")
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.agy.refreshBusy
	})

	fake.mu.Lock()
	after := append([]string(nil), fake.agyRefreshCalls[before:]...)
	fake.mu.Unlock()
	if len(after) != 0 {
		t.Fatalf("本机未登录时刷新额度应跳过系统账号，got calls %v", after)
	}
}

// (h) 采纳终端登录后额度刷新失败要写行级提示，不能只显示「尚未拉取额度」。
func TestSettingsAgy_AdoptQuotaFailureVisible(t *testing.T) {
	fake := NewFakeClient()
	acc := accounts.Account{ID: "acc-term", Email: "term@example.com", Status: accounts.StatusActive, On: true}
	fake.agyAdoptAccount = acc
	fake.agyRefreshQuotaErr = fmt.Errorf("quota endpoint down")
	tt, st := openAgySettingsTest(t, fake)
	fake.mu.Lock()
	fake.agyAccounts = []accounts.Account{acc}
	fake.mu.Unlock()

	// 面板直接显示终端登录，设置标识以模拟用户完成终端授权。
	// 直接给出终端登录标识，跳过「终端登录（备用）」按钮（该文案同时是行标题，点不准）。
	st.mu.Lock()
	st.agy.terminalLoginID = "term-mock-id"
	st.mu.Unlock()
	st.publish(settingsDomainAgy)
	tt.Frame()

	if !hasText(tt, "复制命令") {
		t.Fatalf("终端登录命令旁应有复制按钮: %v", tt.Texts())
	}
	clickSettingsAdvancedLabel(t, tt, "我已完成登录", 1000, 4000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "账号已添加，额度拉取失败") && hasText(tt, "term@example.com")
	})
	accountSection, ok := tt.Find("账号")
	if !ok {
		t.Fatalf("供应商面板缺少账号节: %v", tt.Texts())
	}
	account, ok := tt.Find("term@example.com")
	if !ok || account.Y <= accountSection.Y {
		t.Fatalf("采纳的账号未显示在账号节: %v", tt.Texts())
	}
}

// 重新登录：普通账号卡片提供按钮，复用浏览器登录；系统账号不提供。
func TestAgyAccountReloginButton(t *testing.T) {
	fake := NewFakeClient()
	acc := accounts.Account{ID: "acc-relogin", Email: "relogin@example.com", Status: accounts.StatusActive, On: true}
	fake.agyAccounts = []accounts.Account{
		{ID: accounts.SystemAccountID, Email: "sys@example.com", Status: accounts.StatusActive, On: true},
		acc,
	}
	fake.agyDefaultAccountID = accounts.SystemAccountID
	fake.agyLoginAccount = acc
	tt, _ := openAgySettingsTest(t, fake)
	waitFor(t, tt, func() bool { return hasText(tt, "sys@example.com") && hasText(tt, "relogin@example.com") })

	// Tester 按可见文案查找按钮（Key 不参与查找），按钮要落在普通账号卡片里。
	relogin, ok := tt.Find("重新登录")
	if !ok {
		t.Fatalf("普通账号卡片缺少重新登录按钮: %v", tt.Texts())
	}
	accountRow, ok := tt.Find("relogin@example.com")
	if !ok || relogin.Y <= accountRow.Y {
		t.Fatalf("重新登录按钮不在普通账号卡片上: %v", tt.Texts())
	}
	clickWhenSettled(t, tt, "重新登录")
	waitFor(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return fake.agyLoginCalls == 1 && len(fake.agyLoginTargets) == 1 && fake.agyLoginTargets[0] == acc.ID
	})

	// 系统账号的凭证来自宿主机，不显示重新登录。
	sysFake := NewFakeClient()
	sysFake.agyAccounts = []accounts.Account{{ID: accounts.SystemAccountID, Email: "sys-only@example.com", Status: accounts.StatusActive, On: true}}
	sysTT, _ := openAgySettingsTest(t, sysFake)
	waitFor(t, sysTT, func() bool { return hasText(sysTT, "sys-only@example.com") })
	if _, ok := sysTT.Find("重新登录"); ok {
		t.Fatalf("系统账号不应有重新登录按钮: %v", sysTT.Texts())
	}
}

func TestAgyOneClickLogin_ClickStartsAndBusy(t *testing.T) {
	fake := NewFakeClient()
	fake.agyLoginDone = make(chan struct{})
	fake.agyLoginStarted = make(chan struct{}, 1)
	newAcc := accounts.Account{ID: "acc-oneclick", Email: "oneclick@example.com", Status: accounts.StatusActive, On: true}
	fake.agyLoginAccount = newAcc

	tt, st := openAgySettingsTest(t, fake)
	clickWhenSettled(t, tt, "浏览器登录")

	select {
	case <-fake.agyLoginStarted:
	case <-time.After(time.Second):
		t.Fatal("AgyLogin 未被调用")
	}

	waitFor(t, tt, func() bool {
		st.mu.Lock()
		busy := st.agy.loginBrowserBusy
		st.mu.Unlock()
		return busy && hasText(tt, "等待浏览器登录…") && hasText(tt, "取消")
	})

	fake.mu.Lock()
	if fake.agyLoginCalls != 1 {
		t.Fatalf("agyLoginCalls = %d, want 1", fake.agyLoginCalls)
	}
	fake.agyAccounts = []accounts.Account{newAcc}
	fake.mu.Unlock()
	close(fake.agyLoginDone)

	waitFor(t, tt, func() bool {
		st.mu.Lock()
		busy := st.agy.loginBrowserBusy
		st.mu.Unlock()
		return !busy && hasText(tt, "浏览器登录") && hasText(tt, "oneclick@example.com")
	})
}

func TestAgyOneClickLogin_CancelClearsBusyWithoutError(t *testing.T) {
	fake := NewFakeClient()
	fake.agyLoginDone = make(chan struct{})
	fake.agyLoginStarted = make(chan struct{}, 1)

	tt, st := openAgySettingsTest(t, fake)
	clickWhenSettled(t, tt, "浏览器登录")

	select {
	case <-fake.agyLoginStarted:
	case <-time.After(time.Second):
		t.Fatal("AgyLogin 未被调用")
	}

	waitFor(t, tt, func() bool { return hasText(tt, "取消") })
	clickWhenSettled(t, tt, "取消")

	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return !st.agy.loginBrowserBusy && st.agy.loginBrowserErr == "" && hasText(tt, "浏览器登录")
	})
	if hasText(tt, "context canceled") {
		t.Fatalf("取消登录不应显示错误: %v", tt.Texts())
	}
}

func TestAgyOneClickLogin_ErrorDisplayed(t *testing.T) {
	fake := NewFakeClient()
	fake.agyLoginErr = errors.New("agy 登录未完成: auth failed")

	tt, st := openAgySettingsTest(t, fake)
	clickWhenSettled(t, tt, "浏览器登录")

	waitFor(t, tt, func() bool {
		st.mu.Lock()
		busy := st.agy.loginBrowserBusy
		st.mu.Unlock()
		return !busy && hasText(tt, "agy 登录未完成: auth failed")
	})
}

func TestAgyOneClickLogin_ReloginPassesTargetID(t *testing.T) {
	fake := NewFakeClient()
	acc := accounts.Account{ID: "acc-target", Email: "target@example.com", Status: accounts.StatusActive, On: true}
	fake.agyAccounts = []accounts.Account{
		{ID: accounts.SystemAccountID, Email: "sys@example.com", Status: accounts.StatusActive, On: true},
		acc,
	}
	fake.agyLoginAccount = acc

	tt, st := openAgySettingsTest(t, fake)
	waitFor(t, tt, func() bool { return hasText(tt, "target@example.com") })

	clickWhenSettled(t, tt, "重新登录")
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		busy := st.agy.loginBrowserBusy
		st.mu.Unlock()
		fake.mu.Lock()
		calls := fake.agyLoginCalls
		targets := append([]string(nil), fake.agyLoginTargets...)
		fake.mu.Unlock()
		return !busy && calls == 1 && len(targets) == 1 && targets[0] == "acc-target"
	})
}

// agy 面板的节定义顺序固定：账号 → 通道 → 调度策略 → 会话保持模式 → 调度 → 终端登录。
func TestAgyProviderSheetSectionsOrder(t *testing.T) {
	testenv.TempHome(t)
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	defs := agyProviderSheetSections(st)
	wantIDs := []string{"sec-agy-accounts", "sec-agy-channel", "sec-agy-strategy", "sec-agy-affinity", "sec-agy-routing", "sec-agy-advanced-login"}
	wantTitles := []string{"账号", "通道", "调度策略", "会话保持模式", "调度", "终端登录"}
	if len(defs) != len(wantIDs) {
		t.Fatalf("节数量 = %d, want %d", len(defs), len(wantIDs))
	}
	for i, def := range defs {
		if def.ID != wantIDs[i] || def.Title != wantTitles[i] {
			t.Fatalf("第 %d 节 = %q/%q, want %q/%q", i, def.ID, def.Title, wantIDs[i], wantTitles[i])
		}
		if def.Render == nil {
			t.Fatalf("第 %d 节 %q 缺少 Render", i, def.ID)
		}
	}
}
