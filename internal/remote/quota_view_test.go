package remote

import (
	"testing"
	"time"

	"mcode/internal/remote/wire"
)

// 宿主给每个窗口写好显示内容，日期按客户端时区；附加用量不进账号汇总，无读数项只进详情。
func TestFillQuotaViews(t *testing.T) {
	now := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC) // 周一
	at := func(d time.Duration) *string { return stringPtr(now.Add(d).Format(time.RFC3339)) }
	balance := 12.5
	budgets := []wire.RemoteQuotaBudget{{Windows: []wire.RemoteQuotaWindow{
		{Period: stringPtr("5h"), Title: "5-hour", UsedPercent: 18, ResetsAt: at(3*time.Hour + 36*time.Minute)},
		// 已过 25% 时间用掉 38%，约 2.86 天后（周四）用尽。
		{Period: stringPtr("7d"), Title: "Weekly", UsedPercent: 38, ResetsAt: at(126 * time.Hour)},
		{ID: stringPtr("tools-0"), Period: stringPtr("5h"), Title: "MCP tools", UsedPercent: 99},
		{Title: "Image generation", Text: true, Display: "Unknown"},
		{Title: "Credits", Balance: &balance, Unit: "credits"},
	}}}
	fillQuotaViews(budgets, now)

	windows := budgets[0].Windows
	if v := windows[0].View; v.ShortLabel != "5h" || v.PeriodMinutes != 300 || v.Compact != "3h36m 重置" || v.ElapsedPercent == nil {
		t.Errorf("5h 窗口: %+v", v)
	}
	if v := windows[1].View; v.ShortLabel != "周" || v.Compact != "周四用尽" || v.Tone != "warn" || v.DetailLeft != "周 38%" {
		t.Errorf("周窗口: %+v", v)
	}
	if !windows[2].View.Auxiliary || !windows[3].View.NoReading {
		t.Errorf("附加用量与无读数标记不对: %+v %+v", windows[2].View, windows[3].View)
	}
	if v := windows[4].View; v.ShortLabel != "额度" || v.ValueText != "剩余 12.5 credits" || v.PeriodMinutes != 0 {
		t.Errorf("余额窗口: %+v", v)
	}
	if st := budgets[0].Status; st.Compact != "周四用尽" || st.Tone != "warn" {
		t.Errorf("账号汇总: %+v", st)
	}

	// UTC 周四 08:51 用尽，在 UTC-10 仍是周三。
	fillQuotaViews(budgets, now.In(time.FixedZone("", -10*3600)))
	if got := budgets[0].Windows[1].View.Compact; got != "周三用尽" {
		t.Errorf("应按客户端时区写日期，实际 %q", got)
	}
}
