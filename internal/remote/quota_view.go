package remote

import (
	"cmp"
	"strings"
	"time"

	"mcode/internal/locale"
	"mcode/internal/quotaview"
	"mcode/internal/remote/wire"
)

// quotaTones 是 quotaview.Tone 在协议里的写法。
var quotaTones = map[quotaview.Tone]string{
	quotaview.ToneNormal: "normal",
	quotaview.ToneWarn:   "warn",
	quotaview.ToneDanger: "danger",
}

// fillQuotaViews 给每个窗口与每条 budget 写上算好的显示内容；now 的时区决定重置文案里的日期与时刻。
func fillQuotaViews(budgets []wire.RemoteQuotaBudget, now time.Time) {
	for i := range budgets {
		var statuses []quotaview.Status
		var notes []string
		for j := range budgets[i].Windows {
			rw := &budgets[i].Windows[j]
			w := quotaViewWindow(*rw)
			label, _ := quotaview.ShortLabel(w)
			view := wire.RemoteQuotaView{
				ShortLabel: cmp.Or(label, locale.T("miscQuotaCreditsFallback")),
				Auxiliary:  quotaview.IsAuxiliary(w),
				NoReading:  quotaview.HasNoReading(w),
			}
			if _, minutes, ok := quotaview.WindowPeriod(w); ok {
				view.PeriodMinutes = minutes
			}
			switch {
			case w.Text:
				view.ValueText = cmp.Or(strings.TrimSpace(w.Display), w.Label)
			case w.Balance != nil && w.UsedPercent == 0:
				view.ValueText = quotaview.FormatBalance(*w.Balance, w.Unit)
			case w.Unlimited:
				view.ValueText = locale.T("sideUsageUnlimited")
			}
			if ratio, ok := quotaview.ElapsedRatio(now, w); ok && view.ValueText == "" {
				percent := ratio * 100
				view.ElapsedPercent = &percent
			}
			st := quotaview.WindowStatus(now, w)
			view.RemoteQuotaStatus = wire.RemoteQuotaStatus{
				Compact: st.Compact, Tone: quotaTones[st.Tone],
				DetailLeft: st.DetailLeft, DetailRight: st.DetailRight, Detail: st.Detail(), DetailTone: quotaTones[st.DetailTone],
			}
			rw.View = view
			switch {
			case view.Auxiliary:
			case view.NoReading:
				notes = append(notes, quotaview.NoReadingNote(w.Label, cmp.Or(strings.TrimSpace(w.Display), "Unknown")))
			default:
				statuses = append(statuses, st)
			}
		}
		a := quotaview.AccountStatus(now, statuses, notes)
		budgets[i].Status = wire.RemoteQuotaStatus{
			Compact: a.Compact, Tone: quotaTones[a.Tone],
			DetailLeft: a.DetailLeft, DetailRight: a.DetailRight, Detail: a.Detail, DetailTone: quotaTones[a.DetailTone],
		}
	}
}

// quotaViewWindow 取出规则需要的字段；时间解析不了时按未知处理。
func quotaViewWindow(w wire.RemoteQuotaWindow) quotaview.Window {
	resetsAt, _ := time.Parse(time.RFC3339, derefString(w.ResetsAt))
	return quotaview.Window{
		ID:          derefString(w.ID),
		Period:      derefString(w.Period),
		Label:       strings.TrimSpace(cmp.Or(w.Label, w.Title)),
		UsedPercent: w.UsedPercent,
		ResetsAt:    resetsAt,
		Display:     w.Display,
		Text:        w.Text,
		Unlimited:   w.Unlimited,
		Balance:     w.Balance,
		Unit:        w.Unit,
	}
}
