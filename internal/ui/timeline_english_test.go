package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestTimelineEnglish_SessionAndApproval(t *testing.T) {
	useTestLocale(t, "en")

	fake := NewFakeClient()
	now := time.Now()
	th := Thread{ID: "t1", ProjectID: "p1", Title: "English Timeline Test", Provider: "claude", UpdatedAt: now}
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "Proj1", Path: "/workspace"}},
		map[string][]Thread{"p1": {th}},
	)
	fake.messages["t1"] = []Message{
		{ID: "t0", Role: "tool", Text: `Read {"file_path":"/workspace/main.go"}`, TurnIndex: 0, ToolStatus: "completed"},
		{ID: "u1", Role: "user", Text: "Please check main.go", TurnIndex: 1, IsFinal: true},
		{ID: "t1", Role: "tool", Text: `Grep {"pattern":"todo","path":"internal/ui"}`, TurnIndex: 1, ToolStatus: "completed"},
		{ID: "a1", Role: "assistant", Text: "All good", TurnIndex: 1, IsFinal: true},
	}

	tt := ui.NewTester(Root(fake), 1000, 700)
	fake.TriggerApprovals("t1", []Approval{
		{
			ThreadID:  "t1",
			RequestID: "req-cmd",
			Kind:      ApprovalKindCommand,
			Title:     "Bash",
			Detail:    "ls -la",
			Options: []ApprovalOption{
				{ID: "allow-1", Title: "Allow", Role: "approve"},
				{ID: "deny-1", Title: "Decline", Role: "decline"},
			},
		},
		{
			ThreadID:  "t1",
			RequestID: "req-commit",
			Kind:      ApprovalKindCommit,
			Options: []ApprovalOption{
				{ID: "allow-2", Title: "Allow", Role: "approve"},
				{ID: "deny-2", Title: "Decline", Role: "decline"},
			},
		},
	})

	waitFor(t, tt, func() bool {
		return hasText(tt, "All good") && hasText(tt, "Allow All")
	})

	texts := make(map[string]bool)
	for _, s := range tt.Texts() {
		texts[s] = true
	}

	for _, want := range []string{
		"main.go",
		"Process",
		"Copy",
		"Branch",
		"2 pending approvals",
		"Allow All",
		"Decline All",
		"Run Command · Bash",
		"Read-Only",
		"Commit Code",
	} {
		if !texts[want] {
			t.Fatalf("英文时间线/审批缺少 %q: %v", want, tt.Texts())
		}
	}
	if _, ok := tt.AccessNamed("Read main.go"); !ok {
		t.Fatalf("英文时间线缺少无障碍标签 %q", "Read main.go")
	}

	for _, unwanted := range []string{
		"已读取",
		"已读取 main.go",
		"过程",
		"复制",
		"分支",
		"2 个待审批",
		"全部允许",
		"全部拒绝",
		"执行命令 · Bash",
		"只读",
		"提交代码",
	} {
		if texts[unwanted] {
			t.Fatalf("英文时间线/审批不应出现中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

func TestTimelineEnglish_TurnTimeLabel(t *testing.T) {
	now := time.Date(2026, 3, 2, 12, 0, 0, 0, time.Local)
	cases := []struct {
		name   string
		locale string
		at     time.Time
		want   string
	}{
		{"en zero", "en", time.Time{}, ""},
		{"en today", "en", time.Date(2026, 3, 2, 15, 4, 0, 0, time.Local), "Today 15:04"},
		{"en yesterday", "en", time.Date(2026, 3, 1, 15, 4, 0, 0, time.Local), "Yesterday 15:04"},
		{"en same year", "en", time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local), "Jan 2, 15:04"},
		{"en cross year", "en", time.Date(2025, 1, 2, 15, 4, 0, 0, time.Local), "Jan 2, 2025 15:04"},
		{"zh zero", "zh-Hans", time.Time{}, ""},
		{"zh today", "zh-Hans", time.Date(2026, 3, 2, 15, 4, 0, 0, time.Local), "今天 15:04"},
		{"zh yesterday", "zh-Hans", time.Date(2026, 3, 1, 15, 4, 0, 0, time.Local), "昨天 15:04"},
		{"zh same year", "zh-Hans", time.Date(2026, 1, 2, 15, 4, 0, 0, time.Local), "1月2日 15:04"},
		{"zh cross year", "zh-Hans", time.Date(2025, 1, 2, 15, 4, 0, 0, time.Local), "2025年1月2日 15:04"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTestLocale(t, tc.locale)
			if got := turnTimeLabel(tc.at, now); got != tc.want {
				t.Fatalf("turnTimeLabel(%v) [%s] = %q, want %q", tc.at, tc.locale, got, tc.want)
			}
		})
	}
}

func TestTimelineEnglish_TurnTimeTooltip(t *testing.T) {
	at := time.Date(2026, 11, 9, 14, 32, 5, 0, time.Local)
	cases := []struct {
		name   string
		locale string
		at     time.Time
		want   string
	}{
		{"en zero", "en", time.Time{}, ""},
		{"en full", "en", at, "Monday, Nov 9, 2026 14:32:05"},
		{"zh zero", "zh-Hans", time.Time{}, ""},
		{"zh full", "zh-Hans", at, "2026年11月9日 星期一 14:32:05"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTestLocale(t, tc.locale)
			if got := turnTimeTooltip(tc.at); got != tc.want {
				t.Fatalf("turnTimeTooltip(%v) [%s] = %q, want %q", tc.at, tc.locale, got, tc.want)
			}
		})
	}
}

func TestTimelineEnglish_FormatDuration(t *testing.T) {
	cases := []struct {
		name   string
		locale string
		d      time.Duration
		want   string
	}{
		{"en zero", "en", 0, "0s"},
		{"en neg", "en", -5 * time.Second, "0s"},
		{"en subsec", "en", 500 * time.Millisecond, "0s"},
		{"en sec", "en", 5 * time.Second, "5s"},
		{"en min", "en", 65 * time.Second, "1m 05s"},
		{"en hour", "en", 3661 * time.Second, "1h 01m"},
		{"zh zero", "zh-Hans", 0, "0s"},
		{"zh neg", "zh-Hans", -5 * time.Second, "0s"},
		{"zh subsec", "zh-Hans", 500 * time.Millisecond, "0s"},
		{"zh sec", "zh-Hans", 5 * time.Second, "5s"},
		{"zh min", "zh-Hans", 65 * time.Second, "1m 05s"},
		{"zh hour", "zh-Hans", 3661 * time.Second, "1h 01m"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			useTestLocale(t, tc.locale)
			if got := formatDuration(tc.d); got != tc.want {
				t.Fatalf("formatDuration(%v) [%s] = %q, want %q", tc.d, tc.locale, got, tc.want)
			}
		})
	}
}
