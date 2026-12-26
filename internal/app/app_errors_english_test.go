package app

import (
	"context"
	"testing"
	"time"

	"mcode/internal/locale"
	mcodeui "mcode/internal/ui"
)

func TestAppErrorsEnglish(t *testing.T) {
	t.Cleanup(func() {
		locale.SetLocaleFunc(func() string { return "zh-Hans" })
	})

	ctx := context.Background()
	c := &Client{}

	cases := []struct {
		name string
		call func() string
		en   string
		zh   string
	}{
		{
			name: "AgentMagpie empty agent",
			call: func() string {
				_, err := c.AgentMagpie(ctx, "")
				return err.Error()
			},
			en: "Agent cannot be empty",
			zh: "agent 不能为空",
		},
		{
			name: "SaveProviderSetting unknown id",
			call: func() string {
				_, err := c.SaveProviderSetting(ctx, mcodeui.ProviderSetting{ID: "unknown"}, "")
				return err.Error()
			},
			en: `Unknown provider ID "unknown"`,
			zh: `未知的 Provider ID "unknown"`,
		},
		{
			name: "GitPRMergeFlow invalid PR number",
			call: func() string {
				_, err := c.GitPRMergeFlow(ctx, "t1", 0, "squash", "", nil)
				return err.Error()
			},
			en: "Invalid PR number: 0",
			zh: "无效的 PR 编号: 0",
		},
		{
			name: "OpenStewardThread disabled",
			call: func() string {
				_, err := c.OpenStewardThread(ctx)
				return err.Error()
			},
			en: "Steward is not enabled; enable it in Settings → Steward first",
			zh: "总管未启用，请先在设置 → 总管中启用",
		},
		{
			name: "AcceptMemoryProposal empty id",
			call: func() string {
				_, err := c.AcceptMemoryProposal("")
				return err.Error()
			},
			en: "Memory proposal ID cannot be empty",
			zh: "记忆提议 ID 不能为空",
		},
		{
			name: "SearchMemories empty query",
			call: func() string {
				_, err := c.SearchMemories(t.TempDir(), "   ")
				return err.Error()
			},
			en: "Search query cannot be empty",
			zh: "搜索内容不能为空",
		},
		{
			name: "customEndpointBaseURL invalid scheme",
			call: func() string {
				_, err := customEndpointBaseURL("ftp://example.com")
				return err.Error()
			},
			en: "BaseURL must be an http or https URL without credentials, query parameters, or fragments",
			zh: "BaseURL 必须为不含账号密码、查询参数或片段的 http 或 https 地址",
		},
		{
			name: "noProgressDetail minutes",
			call: func() string {
				return noProgressDetail(noProgressCandidate{}, 15*time.Minute)
			},
			en: "No file changes or Kanban status updates for 15 minutes",
			zh: "连续 15 分钟没有文件改动，也没有看板状态变化",
		},
		{
			name: "GitPullWith invalid strategy",
			call: func() string {
				err := c.GitPullWith(ctx, "t1", "bad-strategy")
				return err.Error()
			},
			en: "Invalid pull strategy: bad-strategy",
			zh: "无效的拉取策略：bad-strategy",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			locale.SetLocaleFunc(func() string { return "en" })
			if got := tc.call(); got != tc.en {
				t.Fatalf("en = %q, want %q", got, tc.en)
			}

			locale.SetLocaleFunc(func() string { return "zh-Hans" })
			if got := tc.call(); got != tc.zh {
				t.Fatalf("zh-Hans = %q, want %q", got, tc.zh)
			}
		})
	}
}
