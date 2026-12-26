package mcodeui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/quotaview"
)

func TestSidebarEnglishRender(t *testing.T) {
	useTestLocale(t, "en")

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode", Path: "/tmp/mcode-sidebar-en"}},
		map[string][]Thread{
			"p1": {{
				ID:        "t1",
				ProjectID: "p1",
				Title:     "Test chat",
				UpdatedAt: time.Now().Add(-5 * time.Minute),
			}},
		},
	)

	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)

	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "Test chat") && hasText(tt, "Add Project")
	})

	for _, label := range []string{"Add Project", "Tasks", "Automations", "Search chats…"} {
		if _, ok := tt.Find(label); !ok {
			t.Fatalf("英文侧边栏缺少控件 %q: %v", label, tt.Texts())
		}
	}
	for _, unwanted := range []string{"添加项目", "任务", "自动化", "搜索对话..."} {
		if _, ok := tt.Find(unwanted); ok {
			t.Fatalf("英文侧边栏不应出现中文 %q: %v", unwanted, tt.Texts())
		}
		if hasText(tt, unwanted) {
			t.Fatalf("英文侧边栏不应渲染中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

func TestSidebarEnglishActivityCacheLocaleSwitch(t *testing.T) {
	useTestLocale(t, "zh-Hans")

	fake := NewFakeClient()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "mcode", Path: "/tmp/mcode-activity-switch"}},
		map[string][]Thread{
			"p1": {{
				ID:        "t1",
				ProjectID: "p1",
				Title:     "Activity thread",
				UpdatedAt: sidebarProjectNow(),
			}},
		},
	)

	state, view := buildRoot(fake, WithSettings(settingsTestDir(t), nil))
	t.Cleanup(state.close)
	state.toggleActivityView()

	tt := ui.NewTester(view, 1000, 700)
	waitFor(t, tt, func() bool {
		return hasText(tt, "今天") && hasText(tt, "Activity thread") && hasText(tt, "添加项目")
	})

	testLocale.Store("en")
	bumpSidebarSettingsSignal(state)
	tt.SetLocale("en")
	t.Cleanup(func() { tt.SetLocale("") })
	state.invalidate()
	tt.Frame()

	for _, want := range []string{"Today", "Activity thread", "Add Project"} {
		if !hasText(tt, want) {
			t.Fatalf("切到英文后动态视图缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, unwanted := range []string{"今天", "添加项目"} {
		if hasText(tt, unwanted) {
			t.Fatalf("切到英文后动态视图不应保留旧缓存中文 %q: %v", unwanted, tt.Texts())
		}
	}
}

func TestSidebarEnglishTimeFunctions(t *testing.T) {
	t.Run("formatRelativeTimeAt", func(t *testing.T) {
		now := time.Date(2026, 10, 18, 15, 0, 0, 0, time.Local)
		tests := []struct {
			name string
			at   time.Time
			zh   string
			en   string
		}{
			{name: "zero", at: time.Time{}, zh: "", en: ""},
			{name: "just now", at: now.Add(-20 * time.Second), zh: "刚刚", en: "just now"},
			{name: "minutes", at: now.Add(-5 * time.Minute), zh: "5分钟前", en: "5m ago"},
			{name: "hours", at: now.Add(-2 * time.Hour), zh: "2小时前", en: "2h ago"},
			{name: "days", at: now.Add(-3 * 24 * time.Hour), zh: "3天前", en: "3d ago"},
			{name: "date", at: now.Add(-17 * 24 * time.Hour), zh: "10-01", en: "10-01"},
		}
		for _, tc := range tests {
			useTestLocale(t, "zh-Hans")
			if got := formatRelativeTimeAt(tc.at, now); got != tc.zh {
				t.Fatalf("zh %s: got %q, want %q", tc.name, got, tc.zh)
			}
			useTestLocale(t, "en")
			if got := formatRelativeTimeAt(tc.at, now); got != tc.en {
				t.Fatalf("en %s: got %q, want %q", tc.name, got, tc.en)
			}
		}
	})

	t.Run("activityGroupTitle", func(t *testing.T) {
		now := time.Date(2026, 10, 18, 15, 0, 0, 0, time.Local)
		local := func(day, hour int) time.Time {
			return time.Date(2026, 10, day, hour, 0, 0, 0, time.Local)
		}
		tests := []struct {
			name string
			at   time.Time
			zh   string
			en   string
		}{
			{name: "today", at: local(18, 9), zh: "今天", en: "Today"},
			{name: "yesterday", at: local(17, 20), zh: "昨天", en: "Yesterday"},
			{name: "past 7 days", at: local(13, 12), zh: "过去 7 天", en: "Past 7 Days"},
			{name: "earlier", at: local(10, 8), zh: "更早", en: "Earlier"},
			{name: "zero", at: time.Time{}, zh: "更早", en: "Earlier"},
		}
		for _, tc := range tests {
			useTestLocale(t, "zh-Hans")
			if got := activityGroupTitle(tc.at, now); got != tc.zh {
				t.Fatalf("zh %s: got %q, want %q", tc.name, got, tc.zh)
			}
			useTestLocale(t, "en")
			if got := activityGroupTitle(tc.at, now); got != tc.en {
				t.Fatalf("en %s: got %q, want %q", tc.name, got, tc.en)
			}
		}
	})

	t.Run("quotaview.FormatPaceRunOut", func(t *testing.T) {
		now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
		tests := []struct {
			name   string
			runOut time.Time
			zh     string
			en     string
		}{
			{name: "zero", runOut: time.Time{}, zh: "", en: ""},
			{name: "past", runOut: now.Add(-time.Minute), zh: "", en: ""},
			{name: "under 1m", runOut: now.Add(30 * time.Second), zh: "1 分钟内", en: "in <1m"},
			{name: "minutes", runOut: now.Add(30 * time.Minute), zh: "约 30 分钟后", en: "in ~30m"},
			{name: "hours", runOut: now.Add(2 * time.Hour), zh: "约 2 小时后", en: "in ~2h"},
			{name: "hours minutes", runOut: now.Add(2*time.Hour + 30*time.Minute), zh: "约 2 时 30 分后", en: "in ~2h 30m"},
			{name: "days", runOut: now.Add(50 * time.Hour), zh: "约 2 天后", en: "in ~2d"},
		}
		for _, tc := range tests {
			useTestLocale(t, "zh-Hans")
			if got := quotaview.FormatPaceRunOut(now, tc.runOut); got != tc.zh {
				t.Fatalf("zh %s: got %q, want %q", tc.name, got, tc.zh)
			}
			useTestLocale(t, "en")
			if got := quotaview.FormatPaceRunOut(now, tc.runOut); got != tc.en {
				t.Fatalf("en %s: got %q, want %q", tc.name, got, tc.en)
			}
		}
	})

	t.Run("quotaview.ResetDayLabel", func(t *testing.T) {
		cst := time.FixedZone("CST", 8*3600)
		now := time.Date(2026, 11, 21, 14, 30, 0, 0, cst) // Saturday
		tests := []struct {
			name  string
			reset time.Time
			zh    string
			en    string
		}{
			{name: "zero", reset: time.Time{}, zh: "", en: ""},
			{name: "same day", reset: time.Date(2026, 11, 21, 21, 5, 0, 0, cst), zh: "21:05", en: "21:05"},
			{name: "tomorrow", reset: time.Date(2026, 11, 22, 8, 0, 0, 0, cst), zh: "明天", en: "Tomorrow"},
			{name: "monday", reset: time.Date(2026, 11, 23, 10, 0, 0, 0, cst), zh: "周一", en: "Mon"},
			{name: "friday", reset: time.Date(2026, 11, 27, 10, 0, 0, 0, cst), zh: "周五", en: "Fri"},
			{name: "date", reset: time.Date(2026, 11, 28, 10, 0, 0, 0, cst), zh: "11/28", en: "11/28"},
		}
		for _, tc := range tests {
			useTestLocale(t, "zh-Hans")
			if got := quotaview.ResetDayLabel(now, tc.reset); got != tc.zh {
				t.Fatalf("zh %s: got %q, want %q", tc.name, got, tc.zh)
			}
			useTestLocale(t, "en")
			if got := quotaview.ResetDayLabel(now, tc.reset); got != tc.en {
				t.Fatalf("en %s: got %q, want %q", tc.name, got, tc.en)
			}
		}
	})

	t.Run("quotaview.FormatCompactReset", func(t *testing.T) {
		cst := time.FixedZone("CST", 8*3600)
		now := time.Date(2026, 11, 21, 14, 30, 0, 0, cst)
		tests := []struct {
			name  string
			reset time.Time
			zh    string
			en    string
		}{
			{name: "zero", reset: time.Time{}, zh: "", en: ""},
			{name: "past", reset: now.Add(-time.Minute), zh: "即将重置", en: "Resetting soon"},
			{name: "within 24h", reset: now.Add(2*time.Hour + 15*time.Minute), zh: "2h15m 重置", en: "Resets in 2h15m"},
			{name: "weekday", reset: time.Date(2026, 11, 23, 10, 0, 0, 0, cst), zh: "周一重置", en: "Resets Mon"},
			{name: "date", reset: time.Date(2026, 11, 28, 10, 0, 0, 0, cst), zh: "11/28 重置", en: "Resets 11/28"},
		}
		for _, tc := range tests {
			useTestLocale(t, "zh-Hans")
			if got := quotaview.FormatCompactReset(now, tc.reset); got != tc.zh {
				t.Fatalf("zh %s: got %q, want %q", tc.name, got, tc.zh)
			}
			useTestLocale(t, "en")
			if got := quotaview.FormatCompactReset(now, tc.reset); got != tc.en {
				t.Fatalf("en %s: got %q, want %q", tc.name, got, tc.en)
			}
		}
	})
}

func TestSidebarEnglishDynamicKeys(t *testing.T) {
	checkKey := func(key string) {
		t.Helper()
		if key == "" {
			t.Fatal("动态文案键不应为空")
		}
		if got := locale.In("en").T(key); got == "" || got == key {
			t.Errorf("en 缺少文案键 %q", key)
		}
		if got := locale.In("zh-Hans").T(key); got == "" || got == key {
			t.Errorf("zh-Hans 缺少文案键 %q", key)
		}
	}

	for _, key := range activityGroupTitleKeys {
		checkKey(key)
	}
	for _, opt := range sidebarThreadFilterOptions {
		checkKey(opt.labelKey)
	}
	for _, key := range stewardStarterPromptKeys {
		checkKey(key)
	}
	for _, key := range quotaview.ResetWeekdayKeys {
		checkKey(key)
	}
	for _, sc := range shortcutDefaults() {
		checkKey(sc.titleKey)
		checkKey(sc.groupKey)
	}

	useTestLocale(t, "en")
	for _, sc := range appShortcuts() {
		if sc.title == "" || sc.title == sc.titleKey {
			t.Errorf("英文快捷键 %q 标题未翻译: %q", sc.id, sc.title)
		}
		if sc.group == "" || sc.group == sc.groupKey {
			t.Errorf("英文快捷键 %q 分组未翻译: %q", sc.id, sc.group)
		}
	}
	if got := shortcutTitle("select-thread-n"); got == "直达第 N 个会话" || got == "" {
		t.Fatalf("英文下 shortcutTitle(select-thread-n) = %q", got)
	}
	if got := shortcutTitle("close-or-escape"); got == "关闭/退出" || got == "" {
		t.Fatalf("英文下 shortcutTitle(close-or-escape) = %q", got)
	}
}
