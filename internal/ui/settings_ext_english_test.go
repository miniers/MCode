package mcodeui

import (
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/quotaview"
)

// TestSettingsExtEnglishPages verifies representative migrated settings pages render in English.
func TestSettingsExtEnglishPages(t *testing.T) {
	t.Run("extensions", func(t *testing.T) {
		useTestLocale(t, "en")
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		tt := ui.NewTester(func() { renderPageExtensions(st) }, 1000, 3000)
		for _, want := range []string{"Skills", "MCP Servers", "Memory", "Filter by scope", "All Scopes", "Import"} {
			if !hasText(tt, want) {
				t.Fatalf("missing English text %q: %v", want, tt.Texts())
			}
		}
		texts := tt.Texts()
		for _, zh := range []string{"技能", "MCP 服务", "记忆"} {
			if slices.Contains(texts, zh) {
				t.Fatalf("unexpected Chinese text %q in English UI: %v", zh, texts)
			}
		}
	})

	t.Run("about", func(t *testing.T) {
		resetAboutPageStateForTest()
		useTestLocale(t, "en")
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 3000)
		for _, want := range []string{"About MCode", "Version", "Changelog"} {
			if !hasText(tt, want) {
				t.Fatalf("missing English text %q: %v", want, tt.Texts())
			}
		}
		for _, zh := range []string{"关于 MCode", "版本号", "更新日志"} {
			if hasText(tt, zh) {
				t.Fatalf("unexpected Chinese text %q in English UI: %v", zh, tt.Texts())
			}
		}
	})

	t.Run("source_control", func(t *testing.T) {
		useTestLocale(t, "en")
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		tt := ui.NewTester(func() { renderPageSourceControl(st) }, 1000, 3000)
		for _, want := range []string{"Git & Worktrees", "Board & Automation", "Commits", "Auto-Commit Single-Agent Changes", "Workspaces & Worktrees"} {
			if !hasText(tt, want) {
				t.Fatalf("missing English text %q: %v", want, tt.Texts())
			}
		}
		for _, zh := range []string{"Git 与工作树", "看板与自动化", "提交", "自动提交单代理改动", "工作区与工作树"} {
			if hasText(tt, zh) {
				t.Fatalf("unexpected Chinese text %q in English UI: %v", zh, tt.Texts())
			}
		}
	})

	t.Run("models", func(t *testing.T) {
		useTestLocale(t, "en")
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		tt := ui.NewTester(func() { renderSettingsTreePage(st, pageModels) }, 1000, 3000)
		for _, want := range []string{"Pinned Models", "Providers", "No pinned models yet", "Add Provider"} {
			if !hasText(tt, want) {
				t.Fatalf("missing English text %q: %v", want, tt.Texts())
			}
		}
		for _, zh := range []string{"收藏模型", "供应商", "尚未选择模型", "添加供应商"} {
			if hasText(tt, zh) {
				t.Fatalf("unexpected Chinese text %q in English UI: %v", zh, tt.Texts())
			}
		}
	})

	t.Run("data", func(t *testing.T) {
		useTestLocale(t, "en")
		st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
		tt := ui.NewTester(func() { renderSettingsTreePage(st, pageData) }, 1000, 3000)
		waitFor(t, tt, func() bool {
			return hasText(tt, "Storage Cleanup") && (hasText(tt, "Scanning") || hasText(tt, "Nothing to clean up")) &&
				hasText(tt, "Backup & Restore") && hasText(tt, "Data Directory")
		})
		for _, zh := range []string{"存储清理", "扫描", "备份与恢复", "数据目录"} {
			if hasText(tt, zh) {
				t.Fatalf("unexpected Chinese text %q in English UI: %v", zh, tt.Texts())
			}
		}
	})
}

// TestSettingsExtEnglishPlanLimitReset verifies quotaview.FormatLimitReset formatting in English.
func TestSettingsExtEnglishPlanLimitReset(t *testing.T) {
	useTestLocale(t, "en")
	now := time.Date(2026, time.December, 10, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name     string
		resetsAt time.Time
		want     string
	}{
		{name: "past", resetsAt: now.Add(-time.Minute), want: "Resets soon"},
		{name: "minutes", resetsAt: now.Add(30 * time.Minute), want: "Resets in 30m"},
		{name: "hours_minutes", resetsAt: now.Add(2*time.Hour + 15*time.Minute), want: "Resets in 2h 15m"},
		{name: "weekday", resetsAt: now.Add(72 * time.Hour), want: "Resets Sun 10:00"},
		{name: "date", resetsAt: now.Add(10 * 24 * time.Hour), want: "Resets Dec 20"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := quotaview.FormatLimitReset(now, tc.resetsAt); got != tc.want {
				t.Fatalf("quotaview.FormatLimitReset = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestSettingsExtEnglishTreeKeys verifies TitleKey and storage category keys exist in zh-Hans and en.
func TestSettingsExtEnglishTreeKeys(t *testing.T) {
	var keys []string
	collectSection := func(sec settingsSection) {
		for _, row := range sec.Rows {
			if row.TitleKey != "" {
				keys = append(keys, row.TitleKey)
			}
		}
	}
	for _, page := range []settingsPage{pageSourceControl, pageNowledge, pageAbout, pageProject, pageModels, pageData, pageStorage} {
		for _, sec := range page.Sections {
			collectSection(sec)
		}
	}
	for _, sec := range mcpSections {
		collectSection(sec)
	}
	collectSection(sectionSkills)
	for _, cat := range storageCategories {
		keys = append(keys, cat.titleKey)
	}
	if len(keys) == 0 {
		t.Fatal("expected non-empty TitleKey list")
	}
	for _, k := range keys {
		for _, tag := range []string{"zh-Hans", "en"} {
			got := locale.In(tag).T(k)
			if got == "" || got == k {
				t.Fatalf("missing translation for %q in %s (got %q)", k, tag, got)
			}
		}
	}
}
