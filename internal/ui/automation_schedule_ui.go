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
		s.queueWorkspaceUpdate(func() {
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
			s.invalidateKanban()
		})
		if c := s.uiContext(); c != nil {
			c.Post(s.invalidateKanban)
		}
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
	if s != nil {
		if s.uiContext() == nil {
			s.bindUIContext(ui.Current())
		}
		ui.Watch(kanbanStateSignal(s).Get, func(_, _ uint64) {
			s.applyWorkspaceUpdates()
		})
	}
	scheduleTypeLabel := func(k string) string {
		for _, opt := range scheduleTypeOptions {
			if opt.key == k {
				return locale.T(opt.labelKey)
			}
		}
		return locale.T("swmAutoSchedTypeInterval")
	}
	typeLabels := make([]string, len(scheduleTypeOptions))
	for i, opt := range scheduleTypeOptions {
		typeLabels[i] = locale.T(opt.labelKey)
	}
	if as.intervalUnit == "" {
		as.intervalUnit = "m"
	}

	typeSig := ui.NewSignal(scheduleTypeLabel(as.scheduleType))
	intervalSig := ui.NewSignal(as.intervalInput)
	unitSig := ui.NewSignal(automationIntervalUnitLabel(as.intervalUnit))
	timeSig := ui.NewSignal(as.timeOfDay)

	dayLabelFor := func(day int) string {
		for _, opt := range dayOfWeekOptions {
			if opt.day == day {
				return locale.T(opt.labelKey)
			}
		}
		return locale.T("swmWeekdayFull1")
	}
	dayLabels := make([]string, len(dayOfWeekOptions))
	for i, opt := range dayOfWeekOptions {
		dayLabels[i] = locale.T(opt.labelKey)
	}
	daySig := ui.NewSignal(dayLabelFor(as.dayOfWeek))
	cronSig := ui.NewSignal(as.cronExpr)
	onceSig := ui.NewSignal(as.onceDateStr)
	tzSig := ui.NewSignal(as.timezone)

	refreshPreview := func() {
		as.updateSchedulePreview(s)
		s.invalidateKanban()
	}

	typeReady := false
	ui.Watch(typeSig.Get, func(v, _ string) {
		if !typeReady {
			typeReady = true
			return
		}
		next := ""
		for _, opt := range scheduleTypeOptions {
			if locale.T(opt.labelKey) == v {
				next = opt.key
				break
			}
		}
		if next == "" || as.scheduleType == next {
			return
		}
		as.switchScheduleType(next)
		as.formErr = ""
		refreshPreview()
	})
	bindScheduleText := func(sig *ui.Signal[string], field *string) {
		ready := false
		ui.Watch(sig.Get, func(v, _ string) {
			if !ready {
				ready = true
				return
			}
			if *field == v {
				return
			}
			*field = v
			refreshPreview()
		})
	}
	bindScheduleText(intervalSig, &as.intervalInput)
	unitReady := false
	ui.Watch(unitSig.Get, func(v, _ string) {
		if !unitReady {
			unitReady = true
			return
		}
		next := automationIntervalUnitKey(v)
		if automationIntervalUnitKey(as.intervalUnit) == next {
			return
		}
		as.intervalUnit = next
		refreshPreview()
	})
	bindScheduleText(timeSig, &as.timeOfDay)
	dayReady := false
	ui.Watch(daySig.Get, func(v, _ string) {
		if !dayReady {
			dayReady = true
			return
		}
		next := -1
		for _, opt := range dayOfWeekOptions {
			if locale.T(opt.labelKey) == v {
				next = opt.day
				break
			}
		}
		if next < 0 || as.dayOfWeek == next {
			return
		}
		as.dayOfWeek = next
		refreshPreview()
	})
	bindScheduleText(cronSig, &as.cronExpr)
	bindScheduleText(onceSig, &as.onceDateStr)
	bindScheduleText(tzSig, &as.timezone)

	type scheduleDraftView struct {
		scheduleType, intervalInput, intervalUnit, timeOfDay string
		dayOfWeek                                            int
		cronExpr, onceDateStr, timezone                      string
	}
	ui.Watch(func() scheduleDraftView {
		kanbanStateSignal(s).Get()
		unit := as.intervalUnit
		if unit == "" {
			unit = "m"
		}
		return scheduleDraftView{
			scheduleType:  as.scheduleType,
			intervalInput: as.intervalInput,
			intervalUnit:  unit,
			timeOfDay:     as.timeOfDay,
			dayOfWeek:     as.dayOfWeek,
			cronExpr:      as.cronExpr,
			onceDateStr:   as.onceDateStr,
			timezone:      as.timezone,
		}
	}, func(v, _ scheduleDraftView) {
		if as.intervalUnit == "" {
			as.intervalUnit = "m"
		}
		if want := scheduleTypeLabel(v.scheduleType); typeSig.Peek() != want {
			typeSig.Set(want)
		}
		if intervalSig.Peek() != v.intervalInput {
			intervalSig.Set(v.intervalInput)
		}
		if want := automationIntervalUnitLabel(v.intervalUnit); unitSig.Peek() != want {
			unitSig.Set(want)
		}
		if timeSig.Peek() != v.timeOfDay {
			timeSig.Set(v.timeOfDay)
		}
		if want := dayLabelFor(v.dayOfWeek); daySig.Peek() != want {
			daySig.Set(want)
		}
		if cronSig.Peek() != v.cronExpr {
			cronSig.Set(v.cronExpr)
		}
		if onceSig.Peek() != v.onceDateStr {
			onceSig.Set(v.onceDateStr)
		}
		if tzSig.Peek() != v.timezone {
			tzSig.Set(v.timezone)
		}
	})

	schedErrText := func(key string) {
		ui.Dynamic(func() {
			kanbanStateSignal(s).Get()
			if msg := as.scheduleErrors[key]; msg != "" {
				ui.Text(msg).Style(style.TextColor(style.Palette.Danger), style.FontSize(uiFontBind(TypeFootnote)))
			}
		})
	}

	// 调度类型选择
	ui.Row().Key("form-sched-type-group").
		Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2)).
		Children(func() {
			ui.Select(typeSig, typeLabels).Key("automation-sched-type-select").Label(locale.T("swmAutoSchedTypeA11y")).Style(style.MinWidth(150))
			ui.Column().Key("form-sched-params").
				Children(func() {
					ui.Show(func() bool { kanbanStateSignal(s).Get(); return as.scheduleType == "interval" }, func() {
						ui.Column().Key("sched-interval-group").
							Style(style.Gap(Space1)).
							Children(func() {
								ui.Row().Key("automation-interval-row").Style(style.Wrap(true), style.Gap(Space2)).Children(func() {
									ui.TextInput(intervalSig).Key("automation-interval-input").Label(locale.T("swmAutoIntervalA11y")).Style(style.Width(110))
									ui.Select(unitSig, []string{locale.T("swmAutoUnitSeconds"), locale.T("swmAutoUnitMinutes"), locale.T("swmAutoUnitHours")}).Key("automation-interval-unit").Label(locale.T("swmAutoIntervalUnitA11y")).Style(style.MinWidth(100))
								})
								schedErrText("interval")
							})
					})

					ui.Show(func() bool {
						kanbanStateSignal(s).Get()
						return as.scheduleType == "daily" || as.scheduleType == "weekdays"
					}, func() {
						ui.Column().Key("sched-time-group").
							Style(style.Width(150), style.Gap(Space1)).
							Children(func() {
								ui.TextInput(timeSig).
									Placeholder(locale.T("swmAutoTimePlaceholder")).
									Key("automation-time-input").
									Label("automation-time-input").
									Style(style.Width(style.Fill))
								schedErrText("time")
							})
					})

					ui.Show(func() bool { kanbanStateSignal(s).Get(); return as.scheduleType == "weekly" }, func() {
						ui.Row().Key("sched-weekly-group").
							Style(style.Wrap(true), style.Gap(Space2)).
							Children(func() {
								ui.Column().Key("sched-weekly-day-group").
									Style(style.Gap(Space1)).
									Children(func() {
										ui.Select(daySig, dayLabels).Key("automation-sched-day").Label(locale.T("swmAutoDayA11y")).Style(style.MinWidth(110))
									})

								ui.Column().Key("sched-weekly-time-group").
									Style(style.Width(120), style.Gap(Space1)).
									Children(func() {
										ui.TextInput(timeSig).
											Placeholder(locale.T("swmAutoWeeklyTimePlaceholder")).
											Key("automation-time-input").
											Label("automation-time-input").
											Style(style.Width(style.Fill))
										schedErrText("time")
									})
							})
					})

					ui.Show(func() bool { kanbanStateSignal(s).Get(); return as.scheduleType == "cron" }, func() {
						ui.Column().Key("sched-cron-group").
							Style(style.Width(210), style.Gap(Space1)).
							Children(func() {
								ui.TextInput(cronSig).
									Placeholder(locale.T("swmAutoCronPlaceholder")).
									Key("automation-cron-input").
									Label("automation-cron-input").
									Style(style.Width(style.Fill))
								schedErrText("cron")
							})
					})

					ui.Show(func() bool { kanbanStateSignal(s).Get(); return as.scheduleType == "once" }, func() {
						ui.Column().Key("sched-once-group").
							Style(style.Width(200), style.Gap(Space1)).
							Children(func() {
								ui.TextInput(onceSig).
									Placeholder(locale.T("swmAutoOncePlaceholder")).
									Key("automation-once-input").
									Label("automation-once-input").
									Style(style.Width(style.Fill))
								schedErrText("once")
							})
					})
				})
		})
	ui.Row().Key("automation-timezone-row").Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
		ui.Text(locale.T("swmAutoTimezone")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
		ui.TextInput(tzSig).Placeholder(locale.T("swmAutoTimezonePlaceholder")).Key("automation-timezone-input").Label(locale.T("swmAutoTimezone")).Style(style.Grow(1))
	})
	ui.Dynamic(func() {
		kanbanStateSignal(s).Get()
		if msg := as.scheduleErrors["timezone"]; msg != "" {
			ui.Text(msg).Style(style.TextColor(style.Palette.Danger), style.FontSize(uiFontBind(TypeFootnote)))
		}
		as.updateSchedulePreview(s)
		if as.previewErr != "" {
			ui.Text(as.previewErr).Style(style.TextColor(style.Palette.Danger), style.FontSize(uiFontBind(TypeFootnote)))
		}
		if as.previewVisible {
			fadeEnter := motionTransition(ui.Transition{Animation: ui.Animation{Duration: DurBase, Ease: EaseOut}, Opacity: true}, style.Opacity(0), style.Attr{})
			ui.Column().Key("automation-preview").Style(style.Gap(Space1), fadeEnter).Children(func() {
				ui.Text(locale.T("swmAutoNextRuns")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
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
					ui.Text(automationShortTime(t.In(loc), time.Now().In(loc))).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text))
				}
				if len(as.preview.Times) == 0 && as.preview.Exhausted {
					ui.Text(locale.T("swmAutoNoUpcomingRuns")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				}
			})
		}
	})

}
