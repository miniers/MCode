// Package quotaview 是额度窗口的共用规则：周期识别、用量节奏、状态词与详情文案。
// 桌面端直接调用，网页端显示宿主按同一套规则算好的结果。
package quotaview

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"mcode/internal/locale"
)

// Window 表示提供方额度使用窗口。
// 多账户提供方（如 agy）会把账户名写进 Label 前缀「Account · 窗口名」；
// Account 与 Active 由后端填写，为空时 UI 侧从 Label 推断。
type Window struct {
	// ID 标识窗口来源（如 extra-usage、tools-0、standard-fiveHour），
	// 额度条按它排除 MCP tools、附加用量等辅助窗口；后端没给时为空串。
	ID string
	// Period 是后端给出的周期标记（5h、1d、7d、30d），为空时 UI 再从 Label 推断。
	Period      string
	Label       string
	UsedPercent float64
	ResetsAt    time.Time
	Account     string
	// AccountID 是 agy 账号 ID，供会话指定账号使用；其它 provider 为空。
	AccountID string
	// RefreshState 是该窗口所属账号的额度刷新状态，取值见 accounts.QuotaRefreshIdle 等常量。
	RefreshState string
	// Active 表示这是后端认定新会话当前会用到的账号。
	Active bool
	// Disabled 表示账号已停用（路由覆盖关了它），不算法在用，界面显示「已停止」。
	Disabled bool
	// Source 是额度数据来源：magpie 表示来自 Magpie 网关缓存。只有后端给出的唯一
	// Active 标记才认在用，没有标记时展示最近应答账户或未知；空表示直连本机登录。
	Source string
	// Plan 是该窗口所属账号的套餐；为空时不展示。Magpie 卡片自带套餐，与本机登录套餐无关。
	Plan string
	// ReadAt 是数据在来源端的读取时间，零值表示未知（不能当作当前时间）。
	ReadAt time.Time
	// Provider 是 Magpie 的 provider id（如 claude、codex），空表示不是 Magpie 卡片。
	Provider string
	// User 是这张卡所属账号的邮箱或 login；Magpie 没给时为空，Account 只是展示名。
	User string
	// Kind 是卡片粒度：account（账号）、key（API key）或 provider（整家供应商）。
	Kind string
	// Alias 是用户给账号起的展示别名，可能为空。
	Alias string
	// Last 表示这是 Magpie 记录的该 provider 最近应答的那张卡；它只证明「最近使用」，
	// 不能证明当前会话在用。
	Last bool
	// LastServedAt 是 Magpie 记录的该 provider 最近一次应答时间，零值表示未知。
	LastServedAt time.Time
	// Display 是 Magpie 给的展示文字，例如 $12.30 / $40。
	Display string
	// Text 为 true 表示只有文字、没有占比的窗口，UsedPercent 不可用。
	Text bool
	// Unlimited 为 true 表示不限量。
	Unlimited bool
	// Balance 是剩余数量（如钱包余额/点数），nil 表示未提供。
	Balance *float64
	// Unit 是额度单位（如 "credits"）。
	Unit string
}

// WindowPeriod 把窗口映射为额度条短标签：后端给了 Period（5h、1d、7d、30d）就直接用它，
// 否则从窗口名推断周期；两种都认不出时不映射（额度条另有兜底显示）。
// 短标签都以 ASCII 字母或中文字符结尾，后面紧跟「 · 百分比」时不会与数字粘连。
func WindowPeriod(w Window) (string, int, bool) {
	minutes, ok := PeriodMinutes(w.Period)
	if !ok {
		minutes, ok = quotaWindowDurationMinutes(w.Label)
	}
	if !ok {
		return "", 0, false
	}
	return PeriodLabel(minutes), minutes, true
}

// PeriodMinutes 把后端给出的周期标记（5h、1d、7d、30d…）换算成分钟；
// 认不出（空串或非周期文本）时返回 false，交回标题推断。
func PeriodMinutes(period string) (int, bool) {
	text := strings.ToLower(strings.TrimSpace(period))
	if text == "" {
		return 0, false
	}
	return quotaDurationInText(text)
}

// IsAuxiliary 判断窗口是附加用量而非订阅额度：
// 预付费余额占位（ai-credits）、按需附加用量（…extra-usage）与 MCP tools 配额（tools-*）都不进主额度条。
// 后端没给 ID 时才退回窗口名判断。
func IsAuxiliary(w Window) bool {
	if id := strings.ToLower(strings.TrimSpace(w.ID)); id != "" {
		return id == "ai-credits" || strings.Contains(id, "extra-usage") || strings.HasPrefix(id, "tools-")
	}
	label := strings.ToLower(strings.TrimSpace(w.Label))
	return strings.Contains(label, "mcp tools") || strings.Contains(label, "extra usage")
}

// 常用周期统一换算成分钟，便于跨单位比较：30m < 5h < 1d < 1w < 1mo。
const (
	HourMinutes  = 60
	DayMinutes   = 24 * HourMinutes
	WeekMinutes  = 7 * DayMinutes
	MonthMinutes = 30 * DayMinutes
)

var (
	// quotaDurationPattern 匹配「数字 + 时长单位」；同组单位按长到短排列，才能命中完整单位。
	quotaDurationPattern = regexp.MustCompile(`(\d+)\s*-?\s*(分钟|分|小时|时|minutes|minute|mins|min|hours|hour|hrs|hr|h|days|day|d|weeks|week|wks|wk|w|months|month|mos|mo|m)`)
	// quotaClockPattern 匹配时钟（12:00、18:30、12 点）：这类文本描述的是重置时间点。
	quotaClockPattern = regexp.MustCompile(`\d{1,2}\s*[:：]\s*\d{2}|\d{1,2}\s*点`)
	// quotaCalendarDatePattern 匹配日历日期（1 月 1 日、每月 1 日、第 1 日）。
	quotaCalendarDatePattern = regexp.MustCompile(`\d+\s*月\s*\d+\s*[日号]|每\s*月?\s*\d+\s*[日号]|第\s*\d+\s*[日号]`)
	// quotaDayOfMonthPattern 匹配「月」后面的「N 日 / N 号」：前面的月是日历，不是周期。
	quotaDayOfMonthPattern = regexp.MustCompile(`^\s*\d+\s*[日号]`)
	// quotaEnglishDayPattern 匹配裸词 day（没有数字时也算一天周期）。
	quotaEnglishDayPattern = regexp.MustCompile(`\bday\b`)
)

// quotaDurationUnits 把时长单位换算成分钟；未登记的单位返回 0。
// 裸写「m」按 30m 这类分钟缩写处理，月份只认 月/mo/month。
var quotaDurationUnits = map[string]int{
	"分钟": 1, "分": 1,
	"min": 1, "mins": 1, "minute": 1, "minutes": 1, "m": 1,
	"小时": HourMinutes, "时": HourMinutes,
	"h": HourMinutes, "hr": HourMinutes, "hrs": HourMinutes,
	"hour": HourMinutes, "hours": HourMinutes,
	"天": DayMinutes, "日": DayMinutes,
	"d": DayMinutes, "day": DayMinutes, "days": DayMinutes,
	"周": WeekMinutes,
	"w": WeekMinutes, "wk": WeekMinutes, "wks": WeekMinutes,
	"week": WeekMinutes, "weeks": WeekMinutes,
	"月":  MonthMinutes,
	"mo": MonthMinutes, "mos": MonthMinutes,
	"month": MonthMinutes, "months": MonthMinutes,
}

// quotaDurationAliases 把无数字的周期别名映射时长：fiveHour、weekly、每天、每月…
var quotaDurationAliases = []struct {
	needle  string
	minutes int
}{
	{"fivehour", 5 * HourMinutes},
	{"five_hour", 5 * HourMinutes},
	{"five-hour", 5 * HourMinutes},
	{"hourly", HourMinutes},
	{"每小时", HourMinutes},
	{"seven_day", WeekMinutes},
	{"sevenday", WeekMinutes},
	{"seven-day", WeekMinutes},
	{"daily", DayMinutes},
	{"每日", DayMinutes},
	{"每天", DayMinutes},
	{"weekly", WeekMinutes},
	{"每周", WeekMinutes},
	{"每星期", WeekMinutes},
	{"monthly", MonthMinutes},
	{"每月", MonthMinutes},
}

// quotaClockTails 出现在「时」后面就说明它是钟点而不是时长（「12 时重置」）。
var quotaClockTails = []string{"重置", "刷新", "恢复", "过期", "到期", "开始", "结束", "点", "整", "半",
	"reset", "refresh", "recover", "restore", "expir"}

// quotaResetTails 是重置/到期类措辞，跟在一个日期后面说明那是日期而不是天数。
var quotaResetTails = []string{"重置", "刷新", "恢复", "过期", "到期", "开始", "结束",
	"reset", "refresh", "recover", "restore", "expir"}

// quotaWindowDurationMinutes 从窗口名推断周期时长（分钟）；推断不出时返回 false。
// 只看窗口名本身的 id/title 证据，不看重置时间。
func quotaWindowDurationMinutes(label string) (int, bool) {
	return quotaDurationInText(strings.ToLower(strings.TrimSpace(label)))
}

// quotaDurationInText 从一段已小写的窗口名里取最短的周期时长（分钟）。
// 显式「数字 + 单位」优先；没有显式时长时，重置时间点文本（「每天 12:00 重置」
// 「每月 1 日」）一律不猜周期，只有真正写周期词（每天/每周/weekly）的才回退。
func quotaDurationInText(text string) (int, bool) {
	found := quotaExplicitMinutes(text)
	if len(found) == 0 {
		if quotaClockPattern.MatchString(text) || quotaCalendarDatePattern.MatchString(text) {
			return 0, false
		}
		found = quotaAliasMinutes(text)
	}
	if len(found) == 0 {
		found = quotaBareUnitMinutes(text)
	}
	if len(found) == 0 {
		return 0, false
	}
	return slices.Min(found), true
}

// quotaExplicitMinutes 收集所有「数字 + 单位」的时长，跳过时间点等假阳性。
func quotaExplicitMinutes(text string) []int {
	var found []int
	for _, m := range quotaDurationPattern.FindAllStringSubmatchIndex(text, -1) {
		unit := text[m[4]:m[5]]
		factor := quotaDurationUnits[unit]
		if factor == 0 {
			continue
		}
		head, tail := text[:m[0]], text[m[1]:]
		if !quotaDurationMatchCounts(unit, head, tail) {
			continue
		}
		if minutes, ok := quotaScaledMinutes(text[m[2]:m[3]], factor); ok {
			found = append(found, minutes)
		}
	}
	return found
}

// quotaDurationMatchCounts 判断一次「数字 + 单位」匹配是时长还是钟点/日期。
func quotaDurationMatchCounts(unit, head, tail string) bool {
	// 单位后面紧跟拉丁字母说明匹配到了更长的单词（"5hx"），不是时长。
	if len(tail) > 0 && (tail[0] >= 'a' && tail[0] <= 'z' || tail[0] >= 'A' && tail[0] <= 'Z') {
		return false
	}
	switch unit {
	case "时":
		return !quotaStartsWithAny(tail, quotaClockTails)
	case "日":
		trimmed := strings.TrimSpace(head)
		// 「每月 1 日」「第 1 日」「1 月 1 日」都是日历日期。
		if strings.HasSuffix(trimmed, "每") || strings.HasSuffix(trimmed, "第") || strings.HasSuffix(trimmed, "月") {
			return false
		}
		return !quotaStartsWithAny(tail, quotaResetTails)
	case "月":
		// 「1 月 1 日」里的月是日期的一部分，不是一个月周期。
		return !quotaDayOfMonthPattern.MatchString(tail)
	}
	return true
}

// quotaScaledMinutes 把数字乘以单位分钟数；非正数或过大（防溢出）返回 false。
func quotaScaledMinutes(digits string, factor int) (int, bool) {
	value, err := strconv.Atoi(digits)
	if err != nil || value <= 0 || value > 100_000 {
		return 0, false
	}
	return value * factor, true
}

// quotaAliasMinutes 收集无数字的周期别名（daily/weekly/每天/每周…）。
func quotaAliasMinutes(text string) []int {
	var found []int
	for _, alias := range quotaDurationAliases {
		if strings.Contains(text, alias.needle) {
			found = append(found, alias.minutes)
		}
	}
	return found
}

// quotaBareUnitMinutes 是最后的兜底：只有单位没有数字的窗口名（「周限额」「本月额度」）。
// 周期（billing cycle）与「周一…周日」不是周窗口，今天/明天等相对日期不是一天周期。
func quotaBareUnitMinutes(text string) []int {
	var found []int
	if !strings.Contains(text, "周期") && quotaHasWeekUnit(text) {
		found = append(found, WeekMinutes)
	}
	if strings.Contains(text, "月") {
		found = append(found, MonthMinutes)
	}
	stripped := text
	for _, word := range []string{"今天", "明天", "昨天", "前天", "后天"} {
		stripped = strings.ReplaceAll(stripped, word, "")
	}
	if strings.Contains(stripped, "天") {
		found = append(found, DayMinutes)
	}
	if quotaEnglishDayPattern.MatchString(text) {
		found = append(found, DayMinutes)
	}
	return found
}

// quotaHasWeekUnit 判断「周」是否指一周：后面跟星期几（「周一」…「周日」）时不算。
func quotaHasWeekUnit(text string) bool {
	runes := []rune(text)
	for i, r := range runes {
		if r != '周' {
			continue
		}
		if i+1 >= len(runes) || !strings.ContainsRune("一二三四五六日天", runes[i+1]) {
			return true
		}
	}
	return false
}

// quotaStartsWithAny 判断文本trim后是否以候选词之一开头。
func quotaStartsWithAny(text string, words []string) bool {
	trimmed := strings.TrimSpace(text)
	for _, word := range words {
		if strings.HasPrefix(trimmed, word) {
			return true
		}
	}
	return false
}

// PeriodLabel 把周期时长映射成额度条短标签：30m、5h、日、周、月，其余用 Nd/Nh/Nm。
func PeriodLabel(minutes int) string {
	switch minutes {
	case DayMinutes:
		return locale.T("cmpUsagePeriodDay")
	case WeekMinutes:
		return locale.T("cmpUsagePeriodWeek")
	case MonthMinutes:
		return locale.T("cmpUsagePeriodMonth")
	}
	if minutes > 0 && minutes%DayMinutes == 0 {
		return fmt.Sprintf("%dd", minutes/DayMinutes)
	}
	if minutes > 0 && minutes%HourMinutes == 0 {
		return fmt.Sprintf("%dh", minutes/HourMinutes)
	}
	return fmt.Sprintf("%dm", minutes)
}

// ScopeRank 给同周期的窗口排序用：0 是账户窗口或「all models」全模型窗口，
// 1 是按模型限定的窗口（「Weekly · Opus」），额度条优先展示前者。
func ScopeRank(label string) int {
	lower := strings.ToLower(label)
	if strings.Contains(lower, "all models") || strings.Contains(label, "全部模型") || strings.Contains(label, "全模型") {
		return 0
	}
	if _, rest, ok := strings.Cut(label, " · "); ok && strings.TrimSpace(rest) != "" {
		return 1
	}
	return 0
}

// FallbackSortMinutes 让认不出周期的窗口排在最后。
const FallbackSortMinutes = 100 * MonthMinutes

// DrawsBar 判断额度窗口是否绘制进度条。
// Text、Balance（余额且用量为 0）、Unlimited 窗口不绘制额度条，也不参与托盘摘要百分比计算。
func DrawsBar(w Window) bool {
	if w.Text || w.Unlimited {
		return false
	}
	if w.Balance != nil && w.UsedPercent == 0 {
		return false
	}
	return true
}

func FallbackLabel(label string) string {
	clean := strings.TrimSpace(label)
	if strings.EqualFold(clean, "credits") {
		return locale.T("miscQuotaCreditsFallback")
	}
	return truncateRunes(clean, 8)
}

func FormatBalance(balance float64, unit string) string {
	val := strconv.FormatFloat(math.Round(balance*100)/100, 'f', -1, 64)
	unit = strings.TrimSpace(unit)
	if unit != "" {
		return locale.T("miscQuotaBalanceUnit", "val", val, "unit", unit)
	}
	return locale.T("miscQuotaBalance", "val", val)
}

// ShortLabel 返回窗口短标签与排序用的周期分钟数；认不出周期时用窗口名兜底并排到最后。
func ShortLabel(w Window) (string, int) {
	if label, minutes, ok := WindowPeriod(w); ok {
		return label, minutes
	}
	return FallbackLabel(w.Label), FallbackSortMinutes
}

func truncateRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n]) + "…"
}
