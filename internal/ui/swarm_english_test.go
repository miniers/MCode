package mcodeui

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func collectTesterTexts(tt *ui.Tester) map[string]bool {
	texts := make(map[string]bool)
	for _, s := range tt.Texts() {
		texts[s] = true
	}
	return texts
}

func TestSwarmEnglish_PanelRender(t *testing.T) {
	useTestLocale(t, "en")
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	s.selectedThreadID = "t1"
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	hp.open, hp.loadedFor = true, "t1"
	hp.setStateLocked(SwarmState{
		LeadThreadID: "t1",
		Available:    true,
		Enabled:      true,
		Bees: []SwarmBee{
			{
				ThreadID: "bee-1",
				Index:    1,
				Name:     "Alpha",
				Task:     "Analyze module",
				Status:   "running",
			},
			{
				ThreadID: "bee-2",
				Index:    2,
				Name:     "Beta",
				Task:     "Check tests",
				Status:   "completed",
			},
		},
	})
	swarmPanelMu.Unlock()

	tt := ui.NewTester(func() { renderSwarmPanel(s) }, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "Bees Summary") })

	texts := collectTesterTexts(tt)
	for _, want := range []string{"Bees Summary", "Running", "Completed", "Disable", "1 running"} {
		if !texts[want] {
			t.Fatalf("英文编排面板缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, forbid := range []string{"子代理汇总", "运行中", "已完成", "停用", "1 运行"} {
		if texts[forbid] {
			t.Fatalf("英文编排面板不应出现中文 %q: %v", forbid, tt.Texts())
		}
	}
}

func TestSwarmEnglish_KanbanRender(t *testing.T) {
	useTestLocale(t, "en")
	fake := NewFakeClient()
	fake.SetKanbanBoard(KanbanBoard{
		Tasks: []KanbanTask{
			{
				ID:        "task-todo",
				ProjectID: "p1",
				Title:     "Task Alpha",
				Status:    "todo",
				Column:    "todo",
				CanStart:  true,
			},
			{
				ID:        "task-review",
				ProjectID: "p1",
				Title:     "Task Beta",
				Status:    "review",
				Column:    "review",
			},
		},
	})
	tt, _ := newWorkspaceTester(t, fake, "tasks")
	waitFor(t, tt, func() bool { return hasText(tt, "Task Alpha") && hasText(tt, "To Do") })

	for _, want := range []string{"To Do", "In Progress", "Needs You", "In Review", "Done", "New Task", "In Progress is empty"} {
		if _, ok := tt.Find(want); !ok {
			t.Fatalf("英文看板缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, forbid := range []string{"待办", "进行中", "待审阅", "已完成", "新建任务", "进行中为空"} {
		if _, ok := tt.Find(forbid); ok {
			t.Fatalf("英文看板不应出现中文 %q: %v", forbid, tt.Texts())
		}
	}
}

func TestSwarmEnglish_AutomationRender(t *testing.T) {
	useTestLocale(t, "en")
	fake := NewFakeClient()
	auto := testAutomation("auto-en-1", "p1")
	fake.SetAutomations([]Automation{auto})
	tt, _ := newWorkspaceTester(t, fake, "automations")
	waitFor(t, tt, func() bool { return hasText(tt, auto.Name) && hasText(tt, "All Sources") })

	if err := tt.Click(auto.Name); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "Run History") && hasText(tt, "Configuration") && hasText(tt, "No run history yet")
	})

	texts := collectTesterTexts(tt)
	for _, want := range []string{"All Sources", "Steward", "Run Now", "Daily at 09:00", "Run History", "Configuration", "No run history yet"} {
		if !texts[want] {
			t.Fatalf("英文自动化页缺少 %q: %v", want, tt.Texts())
		}
	}
	for _, forbid := range []string{"全部来源", "总管", "立即运行", "运行记录", "配置", "暂无运行记录"} {
		if texts[forbid] {
			t.Fatalf("英文自动化页不应出现中文 %q: %v", forbid, tt.Texts())
		}
	}
}

func TestSwarmEnglish_FormatDurationAndRunDate(t *testing.T) {
	base := time.Date(2026, 5, 10, 14, 0, 0, 0, time.Local)
	finSec := base.Add(42 * time.Second)
	finMin := base.Add(2*time.Minute + 5*time.Second)

	for _, tc := range []struct {
		locale string
		fin    *time.Time
		want   string
	}{
		{locale: "zh-Hans", fin: &finSec, want: "42秒"},
		{locale: "zh-Hans", fin: &finMin, want: "2分钟5秒"},
		{locale: "en", fin: &finSec, want: "42s"},
		{locale: "en", fin: &finMin, want: "2m 5s"},
	} {
		t.Run("duration_"+tc.locale+"_"+tc.want, func(t *testing.T) {
			useTestLocale(t, tc.locale)
			if got := formatSwarmDuration(base, tc.fin); got != tc.want {
				t.Fatalf("formatSwarmDuration = %q, want %q", got, tc.want)
			}
		})
	}

	todayAt := time.Date(2026, 5, 10, 9, 30, 0, 0, time.Local)
	yesterdayAt := todayAt.AddDate(0, 0, -1)
	olderAt := time.Date(2026, 4, 20, 9, 30, 0, 0, time.Local)
	wantOlderEn := i18n.FormatDate("en", olderAt, i18n.DateOptions{Date: i18n.MediumStyle})

	for _, tc := range []struct {
		locale string
		at     time.Time
		want   string
	}{
		{locale: "zh-Hans", at: todayAt, want: "今天"},
		{locale: "zh-Hans", at: yesterdayAt, want: "昨天"},
		{locale: "zh-Hans", at: olderAt, want: "2026-04-20"},
		{locale: "en", at: todayAt, want: "Today"},
		{locale: "en", at: yesterdayAt, want: "Yesterday"},
		{locale: "en", at: olderAt, want: wantOlderEn},
	} {
		t.Run("rundate_"+tc.locale+"_"+tc.want, func(t *testing.T) {
			useTestLocale(t, tc.locale)
			if got := automationRunDate(tc.at, base); got != tc.want {
				t.Fatalf("automationRunDate = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSwarmEnglish_DynamicKeys(t *testing.T) {
	checkKey := func(key string) {
		t.Helper()
		if got := locale.In("en").T(key); got == "" || got == key {
			t.Errorf("en 缺少文案键 %q", key)
		}
		if got := locale.In("zh-Hans").T(key); got == "" || got == key {
			t.Errorf("zh-Hans 缺少文案键 %q", key)
		}
	}

	for _, col := range kanbanColumnDefs {
		checkKey(col.labelKey)
	}
	for _, opt := range swarmModeOptions {
		checkKey(opt.LabelKey)
		checkKey(opt.DetailKey)
		checkKey(opt.ShortKey)
	}
	for _, opt := range scheduleTypeOptions {
		checkKey(opt.labelKey)
	}
	for _, opt := range dayOfWeekOptions {
		checkKey(opt.labelKey)
	}
	for _, opt := range automationRuntimeModeOptions {
		checkKey(opt.LabelKey)
	}
	for i := 0; i < 7; i++ {
		checkKey(fmt.Sprintf("swmWeekday%d", i))
	}
	for m := 1; m <= 12; m++ {
		checkKey(fmt.Sprintf("swmMonth%d", m))
	}
	for _, status := range []string{"todo", "in_progress", "needs_you", "review", "done", "failed", "rejected"} {
		for _, tag := range []string{"en", "zh-Hans"} {
			useTestLocale(t, tag)
			if got := kanbanStatusLabel(status); got == "" || got == status {
				t.Errorf("locale %s status %q label = %q", tag, status, got)
			}
		}
	}
}
