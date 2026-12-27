package quotaview

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"mcode/internal/locale"
)

// Tone 表示紧凑状态词与悬停详情的语义色调。
type Tone uint8

const (
	ToneNormal Tone = iota
	ToneWarn
	ToneDanger
)

// PaceState 是额度用量节奏的判定结果。
type PaceState int

const (
	// PaceUnknown 表示数据不足，不做预测。
	PaceUnknown PaceState = iota
	// PaceNormal 表示按当前速度不会在重置前用尽。
	PaceNormal
	// PaceEarly 表示按当前速度会在重置前用尽。
	PaceEarly
)

// PaceMinUsedPercent 与 PaceMinElapsedRatio 是开始预测的最低门槛：
// 已用不足 5%（已用比例）或已过去不足窗口时长的 3% 时不预测。
const (
	PaceMinUsedPercent  = 5.0
	PaceMinElapsedRatio = 0.03
)

// ElapsedRatioAt 按重置时刻与窗口分钟数计算时间已过比例（0 到 1）。
// 时刻为零、时长未知、窗口还没开始或已到重置时刻时返回 false。
func ElapsedRatioAt(now, resetsAt time.Time, minutes int) (float64, bool) {
	if now.IsZero() || resetsAt.IsZero() || minutes <= 0 {
		return 0, false
	}
	window := time.Duration(minutes) * time.Minute
	elapsed := now.Sub(resetsAt.Add(-window))
	if elapsed <= 0 || !resetsAt.After(now) {
		// 窗口还没开始（重置时间晚于一个完整周期）或已到重置时刻（数据尚未刷新）。
		return 0, false
	}
	return math.Max(0, math.Min(1, float64(elapsed)/float64(window))), true
}

// ElapsedRatio 计算一个额度窗口的时间已过比例：窗口总时长从 Period 或窗口名推断
// （复用 WindowPeriod），起始时刻按「重置时间 - 总时长」倒推。
func ElapsedRatio(now time.Time, w Window) (float64, bool) {
	_, minutes, ok := WindowPeriod(w)
	if !ok {
		return 0, false
	}
	return ElapsedRatioAt(now, w.ResetsAt, minutes)
}

// Pace 按「已用比例 / 已过去时长」线性外推一个额度窗口的用量节奏。
// 窗口总时长从 Period 或窗口名推断（复用 WindowPeriod），起始时刻按「重置时间 - 总时长」倒推。
// 若预计用尽早于重置时间，返回 PaceEarly 与预计用尽时刻；否则返回 PaceNormal。
func Pace(now time.Time, w Window) (state PaceState, runOutAt time.Time) {
	used := math.Max(0, math.Min(100, w.UsedPercent))
	if used < PaceMinUsedPercent {
		return PaceUnknown, time.Time{}
	}
	ratio, ok := ElapsedRatio(now, w)
	if !ok {
		return PaceUnknown, time.Time{}
	}
	if float64(ratio) < PaceMinElapsedRatio {
		return PaceUnknown, time.Time{}
	}
	if used >= 100 {
		// 已经用满：用尽时刻就是当前时刻。
		return PaceEarly, now
	}
	// ratio 已经按窗口时长归一化，这里换回已过去时长用于外推。
	_, minutes, ok := WindowPeriod(w)
	if !ok || minutes <= 0 {
		return PaceUnknown, time.Time{}
	}
	scale := float64(time.Duration(minutes) * time.Minute)
	elapsed := time.Duration(math.Round(ratio * scale))
	remaining := 100 - used
	// 剩余比例按「已用/已过去」的速度消耗，还剩多久用尽；四舍五入到纳秒，避免浮点截断带来的误差。
	runOut := now.Add(time.Duration(math.Round(float64(remaining) / used * float64(elapsed))))
	if runOut.Before(w.ResetsAt) {
		return PaceEarly, runOut
	}
	return PaceNormal, time.Time{}
}

// FormatPaceRunOut 把预计用尽时刻格式化成相对时间文案（如「约 2 小时后」「约 30 分钟后」「约 2 时 30 分后」），
// 供额度行拼成「预计 X 用尽」；时刻为零或不在未来时返回空串。
func FormatPaceRunOut(now, runOutAt time.Time) string {
	if runOutAt.IsZero() {
		return ""
	}
	diff := runOutAt.Sub(now)
	if diff <= 0 {
		return ""
	}
	if diff < time.Minute {
		return locale.T("sideUsageRunOutUnderMin")
	}
	if diff < time.Hour {
		return locale.T("sideUsageRunOutMinutes", "minutes", int(diff.Minutes()))
	}
	if diff < 24*time.Hour {
		hours := int(diff.Hours())
		minutes := int(diff.Minutes()) % 60
		if minutes > 0 {
			return locale.T("sideUsageRunOutHoursMinutes", "hours", hours, "minutes", minutes)
		}
		return locale.T("sideUsageRunOutHours", "hours", hours)
	}
	return locale.T("sideUsageRunOutDays", "days", int(diff.Hours()/24))
}

// PaceRunOutText 生成额度行上的提前用尽提示文案（如「预计约 2 小时后用尽」）；
// 不是「将提前用尽」状态时返回空串。
func PaceRunOutText(now, runOutAt time.Time, state PaceState) string {
	if state != PaceEarly {
		return ""
	}
	if rel := FormatPaceRunOut(now, runOutAt); rel != "" {
		return locale.T("sideUsagePaceRunOut", "rel", rel)
	}
	return locale.T("sideUsagePaceRunOutEarly")
}

var ResetWeekdayKeys = [7]string{
	"sideWeekdaySun",
	"sideWeekdayMon",
	"sideWeekdayTue",
	"sideWeekdayWed",
	"sideWeekdayThu",
	"sideWeekdayFri",
	"sideWeekdaySat",
}

// ResetDayLabel 按本地时区把时间点格式化成简短重置日标签：
// 零值返回空串；同一天返回「15:04」；第二天返回「明天」；7 天内返回「周一」到「周日」；更远返回「1/2」。
func ResetDayLabel(now, resetsAt time.Time) string {
	if resetsAt.IsZero() {
		return ""
	}
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	if now.IsZero() {
		return resetsAt.In(time.Local).Format("1/2")
	}
	localNow := now.In(loc)
	rAt := resetsAt.In(loc)
	nowDay := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
	resetDay := time.Date(rAt.Year(), rAt.Month(), rAt.Day(), 0, 0, 0, 0, loc)
	days := int(math.Round(resetDay.Sub(nowDay).Hours() / 24))
	switch {
	case days == 0:
		return rAt.Format("15:04")
	case days == 1:
		return locale.T("sideUsageTomorrow")
	case days >= 2 && days < 7:
		return locale.T(ResetWeekdayKeys[rAt.Weekday()])
	default:
		return rAt.Format("1/2")
	}
}

// WindowRunOutText 生成额度窗口的提前用尽提示：周窗口并排展示用尽日与重置日，其余窗口保持相对时长文案。
func WindowRunOutText(now, runOutAt, resetsAt time.Time, state PaceState, isWeek bool) string {
	if state != PaceEarly {
		return ""
	}
	if isWeek {
		runOutDay := ResetDayLabel(now, runOutAt)
		resetDay := ResetDayLabel(now, resetsAt)
		if runOutDay != "" && resetDay != "" {
			return locale.T("sideUsageWeekRunOutReset", "runOutDay", runOutDay, "resetDay", resetDay)
		}
	}
	return PaceRunOutText(now, runOutAt, state)
}

// IsUnknownDisplay 判断展示文字是否代表无有效读数（如 "Unknown"、"N/A"、"--"）。
func IsUnknownDisplay(display string) bool {
	switch strings.ToLower(strings.TrimSpace(display)) {
	case "unknown", "n/a", "na", "--", "-", "未知", "无读数", "none", "null":
		return true
	default:
		return false
	}
}

// HasNoReading 判断额度窗口是否属于无有效读数的次要项（如 Image generation: Unknown）。
func HasNoReading(w Window) bool {
	if w.Text {
		d := strings.TrimSpace(w.Display)
		return d == "" || IsUnknownDisplay(d)
	}
	if w.Unlimited || w.Balance != nil {
		return false
	}
	if d := strings.TrimSpace(w.Display); IsUnknownDisplay(d) && w.UsedPercent <= 0 {
		return true
	}
	return false
}

// formatCompactDuration 把时长格式化成紧凑的英文缩写，例如 4h59m、1h12m、45m、1m、2h。
func formatCompactDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	if d < time.Minute {
		return "1m"
	}
	totalMinutes := int(d / time.Minute)
	hours := totalMinutes / 60
	mins := totalMinutes % 60
	if hours == 0 {
		return fmt.Sprintf("%dm", mins)
	}
	if mins == 0 {
		return fmt.Sprintf("%dh", hours)
	}
	return fmt.Sprintf("%dh%dm", hours, mins)
}

// FormatCompactReset 生成右列紧凑重置文案：24h 内用「4h59m 重置」，7 天内用「周五重置」，更远用「12/18 重置」。
func FormatCompactReset(now, resetsAt time.Time) string {
	if resetsAt.IsZero() {
		return ""
	}
	if !resetsAt.After(now) {
		return locale.T("sideUsageResettingSoon")
	}
	diff := resetsAt.Sub(now)
	if diff < 24*time.Hour {
		if dur := formatCompactDuration(diff); dur != "" {
			return locale.T("sideUsageResetsIn", "dur", dur)
		}
		return locale.T("sideUsageResettingSoon")
	}
	day := ResetDayLabel(now, resetsAt)
	if day == "" {
		return ""
	}
	if strings.Contains(day, "/") {
		return locale.T("sideUsageResetsOnDate", "day", day)
	}
	return locale.T("sideUsageResetsOnDay", "day", day)
}

// CompactStatus 生成单个窗口的右列紧凑状态词、语义色调与优先级。
// 优先级：已用尽(4) > 接近上限 ≥80%(3) > 预计提前用尽(2) > 正常重置时间(1) > 无(0)。
func CompactStatus(now time.Time, w Window, shortLabel string, sortMinutes int) (text string, tone Tone, priority int) {
	if w.Text || w.Unlimited || (w.Balance != nil && w.UsedPercent == 0) {
		if !w.ResetsAt.IsZero() {
			return FormatCompactReset(now, w.ResetsAt), ToneNormal, 1
		}
		return "", ToneNormal, 0
	}

	clamped := math.Max(0, math.Min(100, w.UsedPercent))
	pct := int(math.Round(clamped))
	label := strings.TrimSpace(shortLabel)
	isWeek := sortMinutes == WeekMinutes
	state, runOutAt := Pace(now, w)

	if pct >= 100 {
		if !w.ResetsAt.IsZero() {
			return FormatCompactReset(now, w.ResetsAt), ToneDanger, 4
		}
		return locale.T("sideUsageExhausted"), ToneDanger, 4
	}

	if clamped >= 80 {
		tone = ToneWarn
		if clamped >= 95 {
			tone = ToneDanger
		}
		if label != "" {
			return fmt.Sprintf("%s %d%%", label, pct), tone, 3
		}
		return fmt.Sprintf("%d%%", pct), tone, 3
	}

	if state == PaceEarly {
		if !runOutAt.IsZero() && runOutAt.After(now) {
			diff := runOutAt.Sub(now)
			if diff >= 24*time.Hour {
				day := ResetDayLabel(now, runOutAt)
				if day != "" {
					if strings.Contains(day, "/") {
						return locale.T("sideUsageRunsOutDate", "day", day), ToneWarn, 2
					}
					return locale.T("sideUsageRunsOutDay", "day", day), ToneWarn, 2
				}
			}
			if dur := formatCompactDuration(diff); dur != "" {
				return locale.T("sideUsageRunsOutIn", "dur", dur), ToneWarn, 2
			}
		}
		if isWeek {
			if day := ResetDayLabel(now, w.ResetsAt); day != "" {
				return locale.T("sideUsageRunsOutBefore", "day", day), ToneWarn, 2
			}
		}
		return locale.T("sideUsageRunningOut"), ToneWarn, 2
	}

	if !w.ResetsAt.IsZero() {
		return FormatCompactReset(now, w.ResetsAt), ToneNormal, 1
	}
	return "", ToneNormal, 0
}

// HoverDetail 生成单个窗口的悬停详情左右段文本与语义色调。
func HoverDetail(now time.Time, w Window, shortLabel string, sortMinutes int) (left, right string, tone Tone) {
	label := strings.TrimSpace(shortLabel)
	resetFull := FormatLimitReset(now, w.ResetsAt)

	if w.Text || w.Unlimited || (w.Balance != nil && w.UsedPercent == 0) {
		var val string
		switch {
		case w.Text:
			val = strings.TrimSpace(w.Display)
		case w.Balance != nil:
			val = FormatBalance(*w.Balance, w.Unit)
		case w.Unlimited:
			val = locale.T("sideUsageUnlimited")
		}
		if label != "" && val != "" {
			left = label + " · " + val
		} else if val != "" {
			left = val
		} else {
			left = label
		}
		return left, resetFull, ToneNormal
	}

	clamped := math.Max(0, math.Min(100, w.UsedPercent))
	pct := int(math.Round(clamped))
	isWeek := sortMinutes == WeekMinutes
	state, runOutAt := Pace(now, w)

	var pctPart string
	if pct >= 100 {
		pctPart = locale.T("sideUsageExhausted")
	} else {
		pctPart = fmt.Sprintf("%d%%", pct)
	}
	if label != "" {
		left = label + " " + pctPart
	} else {
		left = pctPart
	}

	switch {
	case pct >= 100:
		tone = ToneDanger
		right = resetFull
	case clamped >= 95:
		tone = ToneDanger
		if pace := WindowRunOutText(now, runOutAt, w.ResetsAt, state, isWeek); pace != "" {
			right = pace
		} else {
			right = resetFull
		}
	case clamped >= 80:
		tone = ToneWarn
		if pace := WindowRunOutText(now, runOutAt, w.ResetsAt, state, isWeek); pace != "" {
			right = pace
		} else {
			right = resetFull
		}
	case state == PaceEarly:
		tone = ToneWarn
		pace := WindowRunOutText(now, runOutAt, w.ResetsAt, state, isWeek)
		if !isWeek && resetFull != "" && pace != "" {
			right = pace + " · " + resetFull
		} else if pace != "" {
			right = pace
		} else {
			right = resetFull
		}
	default:
		tone = ToneNormal
		right = resetFull
	}

	return left, right, tone
}

// FormatLimitReset 生成中文的重置时间文案：
// resetsAt 零值返回空串；
// 已过去返回 "即将重置"；
// 24 小时内返回 "X 小时 Y 分钟后重置"（不足 1 小时只写 "Y 分钟后重置"）；
// 7 天内返回 "周三 14:30 重置"（中文星期：周日..周六）；
// 更久返回 "1月2日 重置"
func FormatLimitReset(now, resetsAt time.Time) string {
	if resetsAt.IsZero() {
		return ""
	}
	if !resetsAt.After(now) {
		return locale.T("setExtLimitResetSoon")
	}

	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	rAt := resetsAt.In(loc)
	diff := rAt.Sub(now)

	if diff < 24*time.Hour {
		totalSeconds := int64(diff.Seconds())
		hours := int(totalSeconds / 3600)
		minutes := int((totalSeconds % 3600) / 60)
		if hours > 0 {
			return locale.T("setExtLimitResetHourMin", "hours", hours, "minutes", minutes)
		}
		if minutes < 1 {
			minutes = 1
		}
		return locale.T("setExtLimitResetMin", "minutes", minutes)
	}

	if diff < 7*24*time.Hour {
		weekdays := [...]string{
			locale.T("setExtWeekdaySun"),
			locale.T("setExtWeekdayMon"),
			locale.T("setExtWeekdayTue"),
			locale.T("setExtWeekdayWed"),
			locale.T("setExtWeekdayThu"),
			locale.T("setExtWeekdayFri"),
			locale.T("setExtWeekdaySat"),
		}
		return locale.T("setExtLimitResetWeekday", "weekday", weekdays[rAt.Weekday()], "time", rAt.Format("15:04"))
	}

	return locale.T("setExtLimitResetDate", "date", rAt.Format(locale.T("setExtLimitResetDateFmt")))
}

// Status 是单个窗口的状态词与详情，供账号汇总使用。
type Status struct {
	Compact     string
	Tone        Tone
	Priority    int
	UsedPercent float64
	ResetsAt    time.Time
	DetailLeft  string
	DetailRight string
	DetailTone  Tone
}

// WindowStatus 算出一个窗口的状态词与详情。
func WindowStatus(now time.Time, w Window) Status {
	label, sortMinutes := ShortLabel(w)
	st := Status{UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt}
	st.Compact, st.Tone, st.Priority = CompactStatus(now, w, label, sortMinutes)
	st.DetailLeft, st.DetailRight, st.DetailTone = HoverDetail(now, w, label, sortMinutes)
	return st
}

// Detail 是左右两段详情拼成的一行。
func (s Status) Detail() string { return joinDot(s.DetailLeft, s.DetailRight) }

// Account 是一个账号下全部窗口的汇总。
type Account struct {
	Compact     string
	Tone        Tone
	DetailLeft  string
	DetailRight string
	Detail      string
	DetailTone  Tone
}

func joinDot(parts ...string) string {
	return strings.Join(slices.DeleteFunc(slices.Clone(parts), func(s string) bool { return s == "" }), " · ")
}

// NoReadingNote 拼出无有效读数项在详情里的说明，如「Image generation: Unknown」。
func NoReadingNote(label, value string) string {
	if value != "" {
		return label + ": " + value
	}
	return label
}

// AccountStatus 汇总账号下所有窗口的紧凑状态词与完整详情：状态词取优先级最高的窗口，
// 同级时用量高的、重置早的优先；notes 是无有效读数项的说明，接在详情末尾。
func AccountStatus(now time.Time, windows []Status, notes []string) Account {
	var a Account
	bestPriority, bestUsed := -1, -1.0
	var bestReset time.Time
	for _, w := range windows {
		if w.Compact == "" {
			continue
		}
		future := !w.ResetsAt.IsZero() && w.ResetsAt.After(now)
		bestFuture := !bestReset.IsZero() && bestReset.After(now)
		better := false
		switch {
		case w.Priority > bestPriority:
			better = true
		case w.Priority == bestPriority:
			if w.Priority >= 3 && w.UsedPercent != bestUsed {
				better = w.UsedPercent > bestUsed
			} else if future && (!bestFuture || w.ResetsAt.Before(bestReset)) {
				better = true
			} else if !bestFuture && bestReset.IsZero() && !w.ResetsAt.IsZero() {
				better = true
			}
		}
		if better {
			bestPriority, bestUsed, bestReset = w.Priority, w.UsedPercent, w.ResetsAt
			a.Compact, a.Tone = w.Compact, w.Tone
		}
	}

	var parts []string
	for _, w := range windows {
		if d := w.Detail(); d != "" {
			parts = append(parts, d)
			a.DetailTone = max(a.DetailTone, w.DetailTone)
		}
	}
	for _, note := range notes {
		if note != "" {
			parts = append(parts, note)
		}
	}
	a.Detail = joinDot(parts...)
	switch {
	case len(windows) == 1 && len(parts) <= 1:
		a.DetailLeft, a.DetailRight = windows[0].DetailLeft, windows[0].DetailRight
	case len(parts) > 0:
		a.DetailLeft, a.DetailRight = parts[0], joinDot(parts[1:]...)
	}
	return a
}
