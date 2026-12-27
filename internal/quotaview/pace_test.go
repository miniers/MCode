package quotaview

import (
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"mcode/internal/locale"
)

func TestMain(m *testing.M) {
	locale.SetLocaleFunc(func() string { return "zh-Hans" })
	os.Exit(m.Run())
}

// 场景 1：已用比例不足 5% 时不预测。
func TestQuotaPaceSkipsLowUsage(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	win := Window{Period: "5h", UsedPercent: 4, ResetsAt: now.Add(2 * time.Hour)}

	state, runOutAt := Pace(now, win)
	if state != PaceUnknown {
		t.Fatalf("已用 4%% 不应预测，得到 state=%v", state)
	}
	if !runOutAt.IsZero() {
		t.Fatalf("不预测时用尽时间应为零值，得到 %v", runOutAt)
	}
}

// 场景 2：已过去时长不足窗口 3% 时不预测（5h 窗口的 3% 是 9 分钟）。
func TestQuotaPaceSkipsEarlyWindow(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	// 重置在 4 小时 58 分钟后，说明窗口只过去了 2 分钟。
	win := Window{Period: "5h", UsedPercent: 60, ResetsAt: now.Add(4*time.Hour + 58*time.Minute)}

	state, _ := Pace(now, win)
	if state != PaceUnknown {
		t.Fatalf("过去 2 分钟（不足窗口 3%%）不应预测，得到 state=%v", state)
	}
}

// 场景 3：周期信息缺失时不预测。
func TestQuotaPaceWithoutPeriod(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	win := Window{Label: "未知窗口", UsedPercent: 80, ResetsAt: now.Add(time.Hour)}

	if state, _ := Pace(now, win); state != PaceUnknown {
		t.Fatalf("没有周期信息不应预测，得到 state=%v", state)
	}
}

// 场景 5：按「已用 / 已过去」外推，预计早于重置时间时判为将提前用尽并给出用尽时间。
func TestQuotaPaceEarlyRunOut(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	// 5h 窗口过去了 1 小时（重置在 4 小时后），已用 50%：按此速度 1 小时后用尽。
	win := Window{Period: "5h", UsedPercent: 50, ResetsAt: now.Add(4 * time.Hour)}

	state, runOutAt := Pace(now, win)
	if state != PaceEarly {
		t.Fatalf("预计 1 小时后用尽、重置在 4 小时后，应为将提前用尽，得到 state=%v", state)
	}
	if want := now.Add(time.Hour); !runOutAt.Equal(want) {
		t.Fatalf("预计用尽时间应为 %v，得到 %v", want, runOutAt)
	}
	if got, want := PaceRunOutText(now, runOutAt, state), "预计约 1 小时后用尽"; got != want {
		t.Fatalf("提示文案应为 %q，得到 %q", want, got)
	}
}

// 场景 6：预测用尽时间正好等于重置时间时按节奏正常处理。
func TestQuotaPaceExactlyAtReset(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	// 5h 窗口过去 2.5 小时（重置在 2.5 小时后），已用 50%：正好在重置时刻用尽。
	win := Window{Period: "5h", UsedPercent: 50, ResetsAt: now.Add(150 * time.Minute)}

	state, runOutAt := Pace(now, win)
	if state != PaceNormal {
		t.Fatalf("正好在重置时刻用尽应判为节奏正常，得到 state=%v", state)
	}
	if !runOutAt.IsZero() {
		t.Fatalf("节奏正常时不返回用尽时间，得到 %v", runOutAt)
	}
}

// 场景 8：已到重置时刻（数据未刷新）时不预测。
func TestQuotaPaceAfterResetTime(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	win := Window{Period: "5h", UsedPercent: 90, ResetsAt: now.Add(-time.Minute)}

	if state, _ := Pace(now, win); state != PaceUnknown {
		t.Fatalf("已到重置时刻不应预测，得到 state=%v", state)
	}
}

// 场景 9：FormatPaceRunOut 覆盖各时间档位，PaceRunOutText 只在将提前用尽时生成提示。
func TestFormatPaceRunOut(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name   string
		runOut time.Time
		want   string
	}{
		{name: "零值", runOut: time.Time{}, want: ""},
		{name: "已过", runOut: now.Add(-time.Minute), want: ""},
		{name: "不足 1 分钟", runOut: now.Add(30 * time.Second), want: "1 分钟内"},
		{name: "分钟档", runOut: now.Add(30 * time.Minute), want: "约 30 分钟后"},
		{name: "小时档", runOut: now.Add(2 * time.Hour), want: "约 2 小时后"},
		{name: "小时分钟档", runOut: now.Add(2*time.Hour + 30*time.Minute), want: "约 2 时 30 分后"},
		{name: "天档", runOut: now.Add(50 * time.Hour), want: "约 2 天后"},
	}

	for _, tt := range tests {
		if got := FormatPaceRunOut(now, tt.runOut); got != tt.want {
			t.Fatalf("%s：FormatPaceRunOut 应为 %q，得到 %q", tt.name, tt.want, got)
		}
	}

	if got, want := PaceRunOutText(now, now.Add(time.Hour), PaceNormal), ""; got != want {
		t.Fatalf("节奏正常不应生成提示，得到 %q", got)
	}
	if got, want := PaceRunOutText(now, now.Add(time.Hour), PaceEarly), "预计约 1 小时后用尽"; got != want {
		t.Fatalf("将提前用尽的提示应为 %q，得到 %q", want, got)
	}
}

func TestQuotaResetDayLabel(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	// 2026-11-21 14:30:00 +08:00（周六）
	now := time.Date(2026, 11, 21, 14, 30, 0, 0, cst)

	tests := []struct {
		name     string
		resetsAt time.Time
		want     string
	}{
		{name: "零值", resetsAt: time.Time{}, want: ""},
		{name: "同一天", resetsAt: time.Date(2026, 11, 21, 21, 5, 0, 0, cst), want: "21:05"},
		{name: "UTC 换算后仍为同一天", resetsAt: time.Date(2026, 11, 21, 13, 5, 0, 0, time.UTC), want: "21:05"},
		{name: "第二天不足24h", resetsAt: time.Date(2026, 11, 22, 8, 0, 0, 0, cst), want: "明天"},
		{name: "UTC 跨零点到第二天", resetsAt: time.Date(2026, 11, 21, 18, 0, 0, 0, time.UTC), want: "明天"},
		{name: "7天内周一", resetsAt: time.Date(2026, 11, 23, 10, 0, 0, 0, cst), want: "周一"},
		{name: "7天内周三", resetsAt: time.Date(2026, 11, 25, 10, 0, 0, 0, cst), want: "周三"},
		{name: "7天内周五", resetsAt: time.Date(2026, 11, 27, 10, 0, 0, 0, cst), want: "周五"},
		{name: "第7天用月日", resetsAt: time.Date(2026, 11, 28, 10, 0, 0, 0, cst), want: "11/28"},
		{name: "跨年更远用月日", resetsAt: time.Date(2027, 1, 2, 9, 0, 0, 0, cst), want: "1/2"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := ResetDayLabel(now, tc.resetsAt); got != tc.want {
				t.Fatalf("ResetDayLabel(%s) = %q, want %q", tc.name, got, tc.want)
			}
		})
	}

	// 另选周三验证周日也能正确输出。
	wed := time.Date(2026, 11, 18, 10, 0, 0, 0, cst)
	sun := time.Date(2026, 11, 22, 10, 0, 0, 0, cst)
	if got := ResetDayLabel(wed, sun); got != "周日" {
		t.Fatalf("周三看周日应为 %q，得到 %q", "周日", got)
	}

	// 周窗口提前用尽输出「<用尽日>用尽 · <重置日>重置」，5h 窗口保持相对时间文案。
	weekRunOut := time.Date(2026, 11, 22, 12, 0, 0, 0, cst)
	weekReset := time.Date(2026, 11, 25, 12, 0, 0, 0, cst)
	if got, want := WindowRunOutText(now, weekRunOut, weekReset, PaceEarly, true), "明天用尽 · 周三重置"; got != want {
		t.Fatalf("周窗口提前用尽文案 = %q, want %q", got, want)
	}
	if got, want := WindowRunOutText(now, now.Add(time.Hour), now.Add(3*time.Hour), PaceEarly, false), "预计约 1 小时后用尽"; got != want {
		t.Fatalf("5h 窗口提前用尽文案 = %q, want %q", got, want)
	}
	if got := WindowRunOutText(now, weekRunOut, weekReset, PaceNormal, true); got != "" {
		t.Fatalf("非提前用尽不应输出文案，得到 %q", got)
	}
}

// ElapsedRatio 按「重置时间 - 窗口时长」倒推起点，算出时间已过比例。
func TestQuotaElapsedRatio(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	// 5 小时窗口，重置在 2 小时后：起点是 3 小时前，时间已过 3/5 = 0.6。
	win := Window{Period: "5h", ResetsAt: now.Add(2 * time.Hour)}

	got, ok := ElapsedRatio(now, win)
	if !ok {
		t.Fatalf("有周期与重置时间时应能算出时间进度")
	}
	if math.Abs(got-0.6) > 1e-6 {
		t.Fatalf("时间已过比例应为 0.6，得到 %v", got)
	}

	// 重置时间早于一个完整周期（窗口还没开始）时无法计算。
	notStarted := Window{Period: "5h", ResetsAt: now.Add(6 * time.Hour)}
	if _, ok := ElapsedRatio(now, notStarted); ok {
		t.Fatalf("窗口还没开始时应返回 false")
	}
	// 重置时刻为零或周期未知时无法计算。
	if _, ok := ElapsedRatio(now, Window{Period: "5h"}); ok {
		t.Fatalf("重置时刻为零时应返回 false")
	}
	if _, ok := ElapsedRatio(now, Window{UsedPercent: 50, ResetsAt: now.Add(time.Hour)}); ok {
		t.Fatalf("周期未知时应返回 false")
	}
}

// 账号汇总取优先级最高的窗口作状态词，详情按窗口顺序拼接。
func TestAccountStatus(t *testing.T) {
	now := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	session := Window{Period: "5h", UsedPercent: 20, ResetsAt: now.Add(2 * time.Hour)}
	week := Window{Period: "7d", UsedPercent: 97, ResetsAt: now.Add(3 * 24 * time.Hour)}

	got := AccountStatus(now, []Status{WindowStatus(now, session), WindowStatus(now, week)}, []string{NoReadingNote("Image", "Unknown")})
	if got.Compact != "周 97%" || got.Tone != ToneDanger || got.DetailTone != ToneDanger {
		t.Fatalf("状态词应取最紧张的窗口: %+v", got)
	}
	if !strings.HasPrefix(got.DetailLeft, "5h 20%") || !strings.HasSuffix(got.Detail, "Image: Unknown") {
		t.Fatalf("详情顺序不对: %+v", got)
	}
}
