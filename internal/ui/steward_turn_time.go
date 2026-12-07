package mcodeui

import (
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// stewardTimeGap 是和上一个时间标签相隔多长才再显示一次的阈值。
const stewardTimeGap = 5 * time.Minute

// insertStewardTimeRows 按消息时间间隔和本地日期插入时间分隔行，只用于总管会话。
func insertStewardTimeRows(items []timelineItem) []timelineItem {
	out := make([]timelineItem, 0, len(items))
	var last time.Time
	inserted := false
	for _, item := range items {
		switch item.kind {
		case timelineItemSingle, timelineItemToolGroup, timelineItemToolBeat, timelineItemTurnWork, timelineItemSwarmReport:
			var at time.Time
			var found bool
			for _, messages := range [][]Message{{item.msg}, item.tools, item.beatTools, item.reportMsgs} {
				for _, msg := range messages {
					if at, found = messageTime(msg); found {
						break
					}
				}
				if found {
					break
				}
			}
			localAt, localLast := at.In(time.Local), last.In(time.Local)
			if found && (!inserted || at.Sub(last) >= stewardTimeGap || localAt.Year() != localLast.Year() || localAt.YearDay() != localLast.YearDay()) {
				out = append(out, timelineItem{kind: timelineItemTurnTime, id: "steward-time-" + item.id, turnIndex: item.turnIndex, stampAt: at})
				last = at
				inserted = true
			}
		}
		out = append(out, item)
	}
	return out
}

// turnTimeLabel 按本地时区把时间标签格式化成「今天 15:04」「昨天 15:04」
// 「1月2日 15:04」或「2006年1月2日 15:04」，零值返回空串。
func turnTimeLabel(at, now time.Time) string {
	if at.IsZero() {
		return ""
	}
	at, now = at.In(time.Local), now.In(time.Local)
	date := time.Date(at.Year(), at.Month(), at.Day(), 0, 0, 0, 0, time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	switch {
	case date.Equal(today):
		return locale.T("tlTimeToday", "time", at.Format("15:04"))
	case date.Equal(today.AddDate(0, 0, -1)):
		return locale.T("tlTimeYesterday", "time", at.Format("15:04"))
	case at.Year() == now.Year():
		return locale.T("tlTimeMonthDay", "month", int(at.Month()), "monthName", at.Format("Jan"), "day", at.Day(), "time", at.Format("15:04"))
	default:
		return locale.T("tlTimeYearMonthDay", "year", at.Year(), "month", int(at.Month()), "monthName", at.Format("Jan"), "day", at.Day(), "time", at.Format("15:04"))
	}
}

func turnTimeWeekday(w time.Weekday) string {
	switch w {
	case time.Sunday:
		return locale.T("tlWeekdaySun")
	case time.Monday:
		return locale.T("tlWeekdayMon")
	case time.Tuesday:
		return locale.T("tlWeekdayTue")
	case time.Wednesday:
		return locale.T("tlWeekdayWed")
	case time.Thursday:
		return locale.T("tlWeekdayThu")
	case time.Friday:
		return locale.T("tlWeekdayFri")
	default:
		return locale.T("tlWeekdaySat")
	}
}

// turnTimeTooltip 按本地时区格式化完整日期、星期和时间，零值返回空串。
func turnTimeTooltip(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	at = at.In(time.Local)
	return locale.T("tlTimeFullTooltip",
		"year", at.Year(),
		"month", int(at.Month()),
		"monthName", at.Format("Jan"),
		"day", at.Day(),
		"weekday", turnTimeWeekday(at.Weekday()),
		"time", at.Format("15:04:05"),
	)
}

// renderTurnTimeRow 渲染居中的日期时间小字，时间取分隔行记录的时刻，拿不到时不画。
func renderTurnTimeRow(s *chatState, item timelineItem) {
	label := turnTimeLabel(item.stampAt, time.Now())
	if label == "" {
		return
	}
	ui.Row().Key(item.id+"-label").Style(style.Width(style.Fill), style.Justify(style.Center)).Children(func() {
		ui.Text(label).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted)).Tooltip(turnTimeTooltip(item.stampAt))
	})
}
