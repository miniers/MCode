package mcodeui

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/automation"
	"mcode/internal/locale"
)

var locationCache sync.Map

func cachedLoadLocation(name string) (*time.Location, error) {
	if cached, ok := locationCache.Load(name); ok {
		return cached.(*time.Location), nil
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, err
	}
	actual, _ := locationCache.LoadOrStore(name, loc)
	return actual.(*time.Location), nil
}

func automationScheduleFromDraft(as *automationState) (AutomationSchedule, map[string]string) {
	sch := AutomationSchedule{Type: as.scheduleType, Timezone: strings.TrimSpace(as.timezone)}
	if sch.Type == "" {
		sch.Type = "interval"
	}
	errs := make(map[string]string)
	loc := time.Local
	if sch.Timezone != "" {
		var err error
		loc, err = cachedLoadLocation(sch.Timezone)
		if err != nil {
			errs["timezone"] = locale.T("swmAutoSchedErrTimezone")
			loc = time.Local
		}
	}
	switch sch.Type {
	case "interval":
		value, err := strconv.ParseFloat(strings.TrimSpace(as.intervalInput), 64)
		factor := 60.0
		switch as.intervalUnit {
		case "s", "秒", "seconds", locale.T("swmAutoUnitSeconds"):
			factor = 1
		case "h", "小时", "hours", locale.T("swmAutoUnitHours"):
			factor = 3600
		}
		seconds := value * factor
		if err != nil || math.IsNaN(seconds) || math.IsInf(seconds, 0) || seconds < 1 || seconds >= float64(math.MaxInt64/int64(time.Second)) {
			errs["interval"] = locale.T("swmAutoSchedErrInterval")
		} else {
			sch.Seconds = int(math.Round(seconds))
		}
	case "daily", "weekdays", "weekly":
		sch.TimeOfDay = strings.TrimSpace(as.timeOfDay)
		if _, err := time.Parse("15:04", sch.TimeOfDay); err != nil {
			errs["time"] = locale.T("swmAutoSchedErrTime")
		}
		if sch.Type == "weekly" {
			sch.DayOfWeek = as.dayOfWeek
			if sch.DayOfWeek < 0 || sch.DayOfWeek > 6 {
				errs["day"] = locale.T("swmAutoSchedErrDay")
			}
		}
	case "cron":
		sch.Expression = strings.TrimSpace(as.cronExpr)
		if err := (automation.Schedule{Type: "cron", Expression: sch.Expression}).Validate(); err != nil {
			errs["cron"] = locale.T("swmAutoSchedErrCron")
		}
	case "once":
		text := strings.TrimSpace(as.onceDateStr)
		parsed, err := time.ParseInLocation("2006-01-02 15:04", text, loc)
		if err != nil {
			parsed, err = time.ParseInLocation("2006-01-02 15:04:05", text, loc)
		}
		if err != nil {
			errs["once"] = locale.T("swmAutoSchedErrOnce")
		} else {
			sch.Date = parsed
			if as.schedule.Type == "once" && !as.schedule.Date.IsZero() && sch.Timezone == as.schedule.Timezone && text == as.schedule.Date.In(loc).Format("2006-01-02 15:04") {
				sch.Date = as.schedule.Date
			}
		}
	default:
		errs["type"] = locale.T("swmAutoSchedErrType")
	}
	return sch, errs
}

func (as *automationState) cancelSchedulePreview() {
	if as.previewTimer != nil {
		as.previewTimer.Stop()
		as.previewTimer = nil
	}
	if as.previewCancel != nil {
		as.previewCancel()
		as.previewCancel = nil
	}
	as.previewID++
	as.previewValid = false
	as.previewVisible = false
	as.previewErr = ""
}

func (as *automationState) stopSchedulePreview() {
	as.previewEpoch++
	as.cancelSchedulePreview()
}

func (as *automationState) updateSchedulePreview(s *chatState) {
	client, supported := s.client.(automationPreviewClient)
	sch, errs := automationScheduleFromDraft(as)
	valid := supported && len(errs) == 0
	if as.previewValid == valid && (!valid || automationSchedulesEqual(as.previewSchedule, sch)) {
		return
	}
	as.cancelSchedulePreview()
	id := as.previewID
	epoch := as.previewEpoch
	as.previewValid, as.previewSchedule, as.previewVisible = valid, sch, false
	if !valid {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	as.previewCancel = cancel
	as.previewTimer = time.AfterFunc(200*time.Millisecond, func() {
		if ctx.Err() != nil {
			return
		}
		result, err := client.PreviewAutomationSchedule(ctx, sch, time.Now(), 3)
		automationMu.Lock()
		defer automationMu.Unlock()
		if as.previewEpoch != epoch {
			return
		}
		s.updateWorkspace(func() {
			automationMu.Lock()
			defer automationMu.Unlock()
			current, errs := automationScheduleFromDraft(as)
			if as.previewID != id || ctx.Err() != nil || len(errs) != 0 || !automationSchedulesEqual(current, sch) {
				return
			}
			as.preview = result
			if err != nil {
				as.previewErr = err.Error()
			} else {
				as.previewErr = ""
			}
			as.previewVisible = err == nil && (len(result.Times) > 0 || result.Exhausted)
			s.invalidate()
		})
	})
}

func automationSchedulesEqual(a, b AutomationSchedule) bool {
	return a.Type == b.Type && a.Seconds == b.Seconds && a.Date.Equal(b.Date) && a.TimeOfDay == b.TimeOfDay && a.Timezone == b.Timezone && a.DayOfWeek == b.DayOfWeek && a.Expression == b.Expression
}

func automationShortTime(t, now time.Time) string {
	y, m, d := t.Date()
	ny, nm, nd := now.Date()
	if y == ny && m == nm && d == nd {
		return locale.T("swmAutoTimeToday", "time", t.Format("15:04"))
	}
	ty, tm, td := now.AddDate(0, 0, 1).Date()
	if y == ty && m == tm && d == td {
		return locale.T("swmAutoTimeTomorrow", "time", t.Format("15:04"))
	}
	weekdayKeys := [7]string{"swmWeekday0", "swmWeekday1", "swmWeekday2", "swmWeekday3", "swmWeekday4", "swmWeekday5", "swmWeekday6"}
	monthKeys := [12]string{"swmMonth1", "swmMonth2", "swmMonth3", "swmMonth4", "swmMonth5", "swmMonth6", "swmMonth7", "swmMonth8", "swmMonth9", "swmMonth10", "swmMonth11", "swmMonth12"}
	return locale.T("swmAutoTimeDate",
		"month", locale.T(monthKeys[int(m)-1]),
		"day", d,
		"weekday", locale.T(weekdayKeys[t.Weekday()]),
		"time", t.Format("15:04"),
	)
}

func automationTimeTypeIndex(kind string) int {
	switch kind {
	case "daily":
		return 0
	case "weekdays":
		return 1
	case "weekly":
		return 2
	}
	return -1
}

func (as *automationState) switchScheduleType(kind string) {
	if i := automationTimeTypeIndex(as.scheduleType); i >= 0 {
		as.typeTimes[i] = as.timeOfDay
	}
	as.scheduleType = kind
	if i := automationTimeTypeIndex(kind); i >= 0 {
		as.timeOfDay = as.typeTimes[i]
		if as.timeOfDay == "" {
			as.timeOfDay = "09:00"
		}
	}
}

// automationScheduleText 生成调度描述，如“每 60 分钟”“每天 09:00”“每周一 09:00”。
func automationScheduleText(sch AutomationSchedule) string {
	clock := sch.TimeOfDay
	if clock == "" {
		clock = "09:00"
	}
	weeklyDay := locale.T("swmAutoSchedWeeklyDefault")
	for _, d := range dayOfWeekOptions {
		if d.day == sch.DayOfWeek {
			weeklyDay = locale.T(d.labelKey)
			break
		}
	}
	switch sch.Type {
	case "interval":
		seconds := sch.Seconds
		if seconds <= 0 {
			seconds = 3600
		}
		if seconds%60 != 0 {
			return locale.T("swmAutoSchedEverySeconds", "count", seconds)
		}
		minutes := seconds / 60
		if minutes >= 60 && minutes%60 == 0 {
			return locale.T("swmAutoSchedEveryHours", "count", minutes/60)
		}
		return locale.T("swmAutoSchedEveryMinutes", "count", minutes)
	case "daily":
		return locale.T("swmAutoSchedDailyAt", "time", clock)
	case "weekdays":
		return locale.T("swmAutoSchedWeekdaysAt", "time", clock)
	case "weekly":
		return locale.T("swmAutoSchedWeeklyAt", "weekday", weeklyDay, "time", clock)
	case "cron":
		if sch.Expression == "" {
			return locale.T("swmAutoSchedCronDefault")
		}
		return "Cron " + sch.Expression
	case "once":
		if sch.Date.IsZero() {
			return locale.T("swmAutoSchedOnceDefault")
		}
		return locale.T("swmAutoSchedOnceAt", "datetime", sch.Date.Local().Format("2006-01-02 15:04"))
	case "":
		return locale.T("swmAutoSchedUnset")
	}
	return sch.Type
}

// 调度类型定义
var scheduleTypeOptions = []struct {
	key      string
	labelKey string
}{
	{key: "daily", labelKey: "swmAutoSchedTypeDaily"},
	{key: "weekdays", labelKey: "swmAutoSchedTypeWeekdays"},
	{key: "weekly", labelKey: "swmAutoSchedTypeWeekly"},
	{key: "interval", labelKey: "swmAutoSchedTypeInterval"},
	{key: "once", labelKey: "swmAutoSchedTypeOnce"},
	{key: "cron", labelKey: "swmAutoSchedTypeCron"},
}

// 星期几选项（周日开始）
var dayOfWeekOptions = []struct {
	day      int
	labelKey string
}{
	{day: 0, labelKey: "swmWeekdayFull0"},
	{day: 1, labelKey: "swmWeekdayFull1"},
	{day: 2, labelKey: "swmWeekdayFull2"},
	{day: 3, labelKey: "swmWeekdayFull3"},
	{day: 4, labelKey: "swmWeekdayFull4"},
	{day: 5, labelKey: "swmWeekdayFull5"},
	{day: 6, labelKey: "swmWeekdayFull6"},
}

func automationIntervalUnitKey(unit string) string {
	switch unit {
	case "s", "秒", "seconds", locale.T("swmAutoUnitSeconds"):
		return "s"
	case "h", "小时", "hours", locale.T("swmAutoUnitHours"):
		return "h"
	default:
		return "m"
	}
}

func automationIntervalUnitLabel(unit string) string {
	switch automationIntervalUnitKey(unit) {
	case "s":
		return locale.T("swmAutoUnitSeconds")
	case "h":
		return locale.T("swmAutoUnitHours")
	default:
		return locale.T("swmAutoUnitMinutes")
	}
}

// 间隔分钟档位：固定八档
var intervalMinuteOptions = []int{5, 15, 30, 60, 120, 240, 720, 1440}

// formatIntervalMinutesText 把秒数转成间隔选择器的分钟文本，非预设值（如 90 秒即 1.5 分钟）保持原样。
func formatIntervalMinutesText(seconds int) string {
	if seconds <= 0 {
		return "60"
	}
	return strconv.FormatFloat(float64(seconds)/60, 'f', -1, 64)
}

func renderAutomationScheduleFields(s *chatState, as *automationState) {
	// 调度类型选择
	ui.Row().Key("form-sched-type-group").
		Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2}).
		Children(func() {
			typeLabels := make([]string, len(scheduleTypeOptions))
			curType := locale.T("swmAutoSchedTypeInterval")
			for i, opt := range scheduleTypeOptions {
				typeLabels[i] = locale.T(opt.labelKey)
				if opt.key == as.scheduleType {
					curType = typeLabels[i]
				}
			}
			// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep curType in a *ui.Signal and pass it
			// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Select(&curType, typeLabels).Key("automation-sched-type-select").Label(locale.T("swmAutoSchedTypeA11y")).Style(ui.Style{MinWidth: 150}).Changed() {
				for _, opt := range scheduleTypeOptions {
					if locale.T(opt.labelKey) == curType {
						as.switchScheduleType(opt.key)
						break
					}
				}
				as.formErr = ""
				s.invalidate()
			}
			ui.Column().Key("form-sched-params").
				Children(func() {
					// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					switch as.scheduleType {
					case "interval":
						ui.Column().Key("sched-interval-group").
							Style(ui.Style{Gap: Space1}).
							Children(func() {
								ui.Row().Key("automation-interval-row").Style(ui.Style{Wrap: true, Gap: Space2}).Children(func() {
									// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.intervalInput in a *ui.Signal and pass it
									ui.TextInput(&as.intervalInput).Key("automation-interval-input").Label(locale.T("swmAutoIntervalA11y")).Style(ui.Style{Width: 110})
									if as.intervalUnit == "" {
										as.intervalUnit = "m"
									}
									unitLabel := automationIntervalUnitLabel(as.intervalUnit)
									// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep unitLabel in a *ui.Signal and pass it
									// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
									if ui.Select(&unitLabel, []string{locale.T("swmAutoUnitSeconds"), locale.T("swmAutoUnitMinutes"), locale.T("swmAutoUnitHours")}).Key("automation-interval-unit").Label(locale.T("swmAutoIntervalUnitA11y")).Style(ui.Style{MinWidth: 100}).Changed() {
										as.intervalUnit = automationIntervalUnitKey(unitLabel)
									}
								})
								if msg := as.scheduleErrors["interval"]; msg != "" {
									ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
								}
							})

					case "daily", "weekdays":
						ui.Column().Key("sched-time-group").
							Style(ui.Style{Width: 150, Gap: Space1}).
							Children(func() {
								// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.timeOfDay in a *ui.Signal and pass it
								ui.TextInput(&as.timeOfDay).Key("automation-time-input").
									Placeholder(locale.T("swmAutoTimePlaceholder")).
									Label("automation-time-input").
									Style(ui.Style{Width: style.Fill})
								if msg := as.scheduleErrors["time"]; msg != "" {
									ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
								}
							})

					case "weekly":
						ui.Row().Key("sched-weekly-group").
							Style(ui.Style{Wrap: true, Gap: Space2}).
							Children(func() {
								ui.Column().Key("sched-weekly-day-group").
									Style(ui.Style{Gap: Space1}).
									Children(func() {
										labels := make([]string, len(dayOfWeekOptions))
										day := locale.T("swmWeekdayFull1")
										for i, opt := range dayOfWeekOptions {
											labels[i] = locale.T(opt.labelKey)
											if opt.day == as.dayOfWeek {
												day = labels[i]
											}
										}
										// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep day in a *ui.Signal and pass it
										// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
										if ui.Select(&day, labels).Key("automation-sched-day").Label(locale.T("swmAutoDayA11y")).Style(ui.Style{MinWidth: 110}).Changed() {
											for _, opt := range dayOfWeekOptions {
												if locale.T(opt.labelKey) == day {
													as.dayOfWeek = opt.day
													break
												}
											}
										}
									})

								ui.Column().Key("sched-weekly-time-group").
									Style(ui.Style{Width: 120, Gap: Space1}).
									Children(func() {
										// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.timeOfDay in a *ui.Signal and pass it
										ui.TextInput(&as.timeOfDay).Key("automation-time-input").
											Placeholder(locale.T("swmAutoWeeklyTimePlaceholder")).
											Label("automation-time-input").
											Style(ui.Style{Width: style.Fill})
										if msg := as.scheduleErrors["time"]; msg != "" {
											ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
										}
									})
							})

					case "cron":
						ui.Column().Key("sched-cron-group").
							Style(ui.Style{Width: 210, Gap: Space1}).
							Children(func() {
								// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.cronExpr in a *ui.Signal and pass it
								ui.TextInput(&as.cronExpr).Key("automation-cron-input").
									Placeholder(locale.T("swmAutoCronPlaceholder")).
									Label("automation-cron-input").
									Style(ui.Style{Width: style.Fill})
								if msg := as.scheduleErrors["cron"]; msg != "" {
									ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
								}
							})

					case "once":
						ui.Column().Key("sched-once-group").
							Style(ui.Style{Width: 200, Gap: Space1}).
							Children(func() {
								// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.onceDateStr in a *ui.Signal and pass it
								ui.TextInput(&as.onceDateStr).Key("automation-once-input").
									Placeholder(locale.T("swmAutoOncePlaceholder")).
									Label("automation-once-input").
									Style(ui.Style{Width: style.Fill})
								if msg := as.scheduleErrors["once"]; msg != "" {
									ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
								}
							})
					}
				})
		})
	ui.Row().Key("automation-timezone-row").Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
		ui.Text(locale.T("swmAutoTimezone")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
		// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.timezone in a *ui.Signal and pass it
		ui.TextInput(&as.timezone).Key("automation-timezone-input").Label(locale.T("swmAutoTimezone")).Placeholder(locale.T("swmAutoTimezonePlaceholder")).Style(ui.Style{Grow: 1})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if msg := as.scheduleErrors["timezone"]; msg != "" {
		ui.Text(msg).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
	}
	as.updateSchedulePreview(s)
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if as.previewErr != "" {
		ui.Text(as.previewErr).Style(ui.Style{TextColor: ThemeDanger(), FontSize: uiFont(TypeFootnote)})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if as.previewVisible {
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		// TODO(mygo 1.0): ui.Motion is not in 1.0: see docs/ui/migration.md
		ui.Column().Key("automation-preview").Style(ui.Style{Gap: Space1}).Transition(motionTransition(ui.ElementTransition{Duration: DurBase, Enter: &ui.Motion{Opacity: 0}})).Children(func() {
			ui.Text(locale.T("swmAutoNextRuns")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			loc := time.Local
			if as.timezone != "" {
				if zone, err := cachedLoadLocation(as.timezone); err == nil {
					loc = zone
				}
			}
			for i, t := range as.preview.Times {
				if i >= 3 || (as.scheduleType == "once" && i >= 1) {
					break
				}
				ui.Text(automationShortTime(t.In(loc), time.Now().In(loc))).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
			}
			if len(as.preview.Times) == 0 && as.preview.Exhausted {
				ui.Text(locale.T("swmAutoNoUpcomingRuns")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			}
		})
	}

}
