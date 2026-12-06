package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/providers/agy/accounts"
	"mcode/internal/providers/agy/quota"
)

func TestSettingsAgyReloadsOnQuotaChange(t *testing.T) {
	fake := NewFakeClient()
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	tt := ui.NewTester(func() { st.bindUI(ui.Current()) }, 400, 300)
	tt.Frame()
	t.Cleanup(st.Close)
	fake.mu.Lock()
	fake.agyAccounts = []accounts.Account{{ID: "new"}}
	fake.mu.Unlock()
	fake.EmitQuotaChange("agy")
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.agy.accounts) == 1 && st.agy.accounts[0].ID == "new"
	})
	if len(fake.AgyRefreshQuotaCalls()) != 0 || len(fake.RefreshProviderQuotaCalls()) != 0 {
		t.Fatal("notification triggered a refresh")
	}
}

func TestSettingsAgyQuotaRefreshState(t *testing.T) {
	for _, tc := range []struct{ state, text string }{{accounts.QuotaRefreshWaiting, "等待中"}, {accounts.QuotaRefreshRunning, "获取中"}, {accounts.QuotaRefreshFailed, "获取失败"}} {
		t.Run(tc.state, func(t *testing.T) {
			fake := NewFakeClient()
			fake.agyAccounts = []accounts.Account{{ID: "account", Status: accounts.StatusActive, QuotaRefresh: tc.state, QuotaReadAt: time.Now().Format(time.RFC3339), Quota: map[string]accounts.QuotaGroup{quota.GroupGemini: {UsedPercent: 25}}}}
			tt, st := openAgySettingsTest(t, fake)
			t.Cleanup(st.Close)
			waitFor(t, tt, func() bool { return hasText(tt, tc.text) && hasText(tt, "已用 25%") })
		})
	}
}

func TestSettingsProviderQuotaReloadsOnQuotaChange(t *testing.T) {
	fake := NewFakeClient()
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fake))
	st.providerRows.loaded = true
	st.providerRows.quota = map[string][]ProviderQuotaWindow{"claude": {{UsedPercent: 10}}, "codex": {{UsedPercent: 20}}}
	tt := ui.NewTester(func() { st.bindUI(ui.Current()) }, 400, 300)
	tt.Frame()
	t.Cleanup(st.Close)
	fake.mu.Lock()
	fake.providerQuotaResult = []ProviderQuotaWindow{{UsedPercent: 75}}
	fake.mu.Unlock()
	fake.EmitQuotaChange("claude")
	waitFor(t, tt, func() bool {
		st.mu.Lock()
		defer st.mu.Unlock()
		return len(st.providerRows.quota["claude"]) == 1 && st.providerRows.quota["claude"][0].UsedPercent == 75
	})
	calls := fake.ProviderQuotaCalls()
	if len(calls) != 1 || calls[0] != "claude" {
		t.Fatalf("quota calls = %v", calls)
	}
	if len(fake.RefreshProviderQuotaCalls()) != 0 || len(fake.AgyRefreshQuotaCalls()) != 0 {
		t.Fatal("notification triggered a refresh")
	}
}
