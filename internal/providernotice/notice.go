// Package providernotice 识别供应商返回的限流、额度耗尽、登录失效等提示，并给出满载类错误的自动重试规则。
// 宿主按这里的规则计时并重发，桌面端用同一份分类渲染横幅，避免各端各写一份判断。
package providernotice

import (
	"regexp"
	"strings"
	"time"

	"mcode/internal/harness"
)

// Kind 供应商提示的分类，决定横幅的标题、图标与配色。
// 只认限流、额度耗尽、登录失效与上下文已满这四类需要用户干预的提示；
// 前三类可由原文关键词识别，上下文已满只能由后端上报的失败类别识别。
type Kind int

const (
	None      Kind = iota // 未命中，按原有样式渲染
	RateLimit             // 触发限流：429、请求过于频繁
	Quota                 // 额度耗尽：quota、余额不足、额度用完
	Auth                  // 未登录或认证失败：401、需要重新登录
	Context               // 上下文已满：需要新建会话或压缩上下文
)

var (
	// keywords 按 RateLimit、Quota、Auth 的顺序匹配
	// （小写文本子串匹配）。顺序上先认限流再认额度：多数供应商的 429 原文里同时出现 limit 字样，
	// 归类为限流更贴近用户的实际处理动作（等一会儿再发）。
	keywords = []struct {
		kind     Kind
		keywords []string
	}{
		{RateLimit, []string{
			"rate limit", "rate_limit", "ratelimit", "too many requests", "throttl",
			"请求过于频繁", "请求太频繁", "限流", "限速",
		}},
		{Quota, []string{
			"quota", "usage limit", "usage_limit", "limit reached", "hit your limit",
			"insufficient", "out of credits", "credit balance", "spend limit", "exhausted your capacity",
			"额度", "余额不足", "配额",
		}},
		{Auth, []string{
			"unauthorized", "not logged in", "login required", "authentication", "invalid api key",
			"invalid_api_key", "/login", "please log in", "not signed in", "sign in again",
			"请先登录", "未登录", "登录已失效", "重新登录", "认证失败",
		}},
	}

	// statusRe 匹配裸状态码（401），要求左右不是数字，避免把长数字串里的片段当状态码。
	statusRe = regexp.MustCompile(`(?:^|[^0-9])(401|429)(?:[^0-9]|$)`)

	// resetDurationRe 匹配英文时长提示：resets in 2h30m / try again in 30s / retry in ~5 minutes。
	resetDurationRe = regexp.MustCompile(`(?i)(?:reset(?:s)?\s+(?:in|after)|try\s+again\s+in|retry\s+in|available\s+in)\s*~?\s*([0-9][0-9a-zA-Z .,]*)`)
	// resetCNRe 匹配中文时长提示：30 秒后重试 / 2 小时后重置 / 3 天后恢复。
	resetCNRe = regexp.MustCompile(`([0-9]+)\s*(秒|分钟|小时|天)\s*(?:后|以后|之后)`)
	// resetClockRe 匹配具体重置时刻：resets at 3:00 pm / 重置时间 15:30。
	resetClockRe = regexp.MustCompile(`(?i)(?:reset(?:s)?\s+(?:at|@)|重置(?:时间|于|于北京时间|时刻))\s*[:：]?\s*([0-9]{1,2}(?::[0-9]{2})?\s*(?:am|pm)?)`)
	// resetEpochRe 匹配供应商原文里的 Unix 时间戳（「| 1757865600」，毫秒时间戳也兼容）。
	resetEpochRe = regexp.MustCompile(`\|\s*([0-9]{10,13})`)
	// resetUnitRe 拆出时长片段里的数值与单位，单位按长到短排列，避免 minutes 被 m 抢先匹配。
	resetUnitRe = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*(milliseconds?|minutes?|mins?|seconds?|secs?|hours?|hrs?|days?|ms|m|s|h|d)`)
)

// durationUnit 把时长单位归一为 d/h/m/s；不是可识别单位时返回空串。
func durationUnit(raw string) string {
	unit := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case strings.HasPrefix(unit, "day"), unit == "d":
		return "d"
	case strings.HasPrefix(unit, "hour"), unit == "h", unit == "hr", unit == "hrs":
		return "h"
	case strings.HasPrefix(unit, "min"), unit == "m":
		return "m"
	case strings.HasPrefix(unit, "sec"), unit == "s":
		return "s"
	}
	return ""
}

// ResetHint 从提示原文里解析重置（或可重试）时机，返回给用户看的简短提示；
// 解析不到时返回空串。优先级：时长 > 具体时刻 > Unix 时间戳。
func ResetHint(text string) string {
	if text == "" {
		return ""
	}
	if m := resetDurationRe.FindStringSubmatch(text); len(m) > 1 {
		if hint := compactDuration(m[1]); hint != "" {
			return hint
		}
	}
	if m := resetCNRe.FindStringSubmatch(text); len(m) > 2 {
		switch m[2] {
		case "秒":
			return m[1] + "s"
		case "分钟":
			return m[1] + "m"
		case "小时":
			return m[1] + "h"
		case "天":
			return m[1] + "d"
		}
	}
	if m := resetClockRe.FindStringSubmatch(text); len(m) > 1 {
		if hint := strings.Join(strings.Fields(m[1]), " "); hint != "" {
			return hint
		}
	}
	if m := resetEpochRe.FindStringSubmatch(text); len(m) > 1 {
		if sec, ok := parseEpoch(m[1]); ok {
			return sec.Local().Format("01-02 15:04")
		}
	}
	return ""
}

// compactDuration 把「2h30m」「5 minutes」「1.5 hours」这类时长片段压缩成 2h30m 形式；
// 片段里没有可识别单位时返回空串。
func compactDuration(raw string) string {
	matches := resetUnitRe.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return ""
	}
	var b strings.Builder
	for _, m := range matches {
		unit := durationUnit(m[2])
		if unit == "" {
			continue
		}
		b.WriteString(m[1])
		b.WriteString(unit)
	}
	return b.String()
}

// parseEpoch 解析秒或毫秒级 Unix 时间戳，13 位以上按毫秒处理。
func parseEpoch(raw string) (time.Time, bool) {
	var sec int64
	for _, r := range raw {
		if r < '0' || r > '9' {
			return time.Time{}, false
		}
		sec = sec*10 + int64(r-'0')
	}
	if sec <= 0 {
		return time.Time{}, false
	}
	if sec > 1e11 {
		sec /= 1000
	}
	return time.Unix(sec, 0), true
}

// classifyText 判断一条 warning/error 文本是否属于限流、额度耗尽或登录失效，
// 并尽量解析出重置提示。未命中任何关键词时返回 None 与空提示。
func classifyText(text string) (Kind, string) {
	if strings.TrimSpace(text) == "" {
		return None, ""
	}
	lower := strings.ToLower(text)
	kind := None
	for _, rule := range keywords {
		for _, kw := range rule.keywords {
			if strings.Contains(lower, kw) {
				kind = rule.kind
				break
			}
		}
		if kind != None {
			break
		}
	}
	if kind == None {
		// 裸状态码：401 视为登录失效，429 视为限流。
		if m := statusRe.FindStringSubmatch(lower); len(m) > 1 {
			if m[1] == "401" {
				kind = Auth
			} else {
				kind = RateLimit
			}
		}
	}
	if kind == None {
		return None, ""
	}
	return kind, ResetHint(text)
}

// kindFromErrKind 把后端上报的失败类别映射为横幅分类；四类以外的类别
// （max_turns、cancelled、api_error）与空串返回 None，继续按原文关键词识别。
func kindFromErrKind(errKind string) Kind {
	switch errKind {
	case harness.ErrKindAuthRequired, harness.ErrKindAPIKeyRejected:
		return Auth
	case harness.ErrKindRateLimited:
		return RateLimit
	case harness.ErrKindContextExhausted:
		return Context
	}
	return None
}

// Classify 按消息携带的失败类别优先分类，类别缺失或未命中时
// 回退到原文关键词识别，其他 provider 的旧行为不变。
func Classify(errKind, text string) (Kind, string) {
	if kind := kindFromErrKind(errKind); kind != None {
		// 类别已明确时不解析重置时机：错误原文里可能夹着无关时长，猜出来的时间反而误导。
		return kind, ""
	}
	return classifyText(text)
}

// Continue 是「继续」发出的正文：让 agent 从中断处往下做，不要从头重来。
const Continue = "继续从中断处往下做，不要从头重来。上一轮因为出错中断了。"

// ContinueCapacity 是模型满载/限流中断时用的正文，自动退避重试也发这一条。
const ContinueCapacity = "继续从中断处往下做，不要从头重来。上一轮因为模型满载中断了。"

// ContinuePrompt 按中断原因选继续提示的文案：满载/限流说清是被模型挡住的。
func ContinuePrompt(kind Kind) string {
	if kind == RateLimit || kind == Quota {
		return ContinueCapacity
	}
	return Continue
}

// RetryLadderWindow 是退避阶梯的有效期：一次退避阶梯总共只等 155 秒，
// 留 5 分钟的窗口足够把「重试又满载」的几条新错误连成一条阶梯。
const RetryLadderWindow = 5 * time.Minute

// RetryMaxAttempts 是自动重试次数上限：满载通常几十秒到几分钟恢复，
// 再久就该让用户自己决定，而不是一直悄悄重发。
const RetryMaxAttempts = 5

// retryLadderTotal 是整条退避阶梯的总等待（5+10+20+40+80 秒）：
// 重置提示比这更久（按小时、按天或具体时刻）时，等完阶梯也恢复不了，不如让用户手动继续。
const retryLadderTotal = 155 * time.Second

// usageWindowRe 匹配「hit your ... limit」这类按额度窗口计的重置提示：
// Claude 的 5 小时窗口、每周窗口都要等窗口滚动，不是几十秒的退避阶梯能等到的。
var usageWindowRe = regexp.MustCompile(`(?i)hit\s+your\s+(?:[\w-]+\s+)*limit`)

// RetryDelay 返回第 attempt 次（从 0 开始）自动重试前的等待：5s、10s、20s、40s、80s。
func RetryDelay(attempt int) time.Duration {
	const lastAttempt = RetryMaxAttempts - 1
	if attempt < 0 {
		attempt = 0
	}
	if attempt > lastAttempt {
		// 上限之外的调用不再继续翻倍，避免位移溢出。
		attempt = lastAttempt
	}
	return 5 * time.Second << attempt
}

// RetryWorthwhile 判断满载/限流错误等完退避阶梯有没有希望恢复：重置提示明确比阶梯总时长还久、
// 命中按额度窗口计的提示，或者纯额度耗尽，都不值得自动重试。
func RetryWorthwhile(kind Kind, text string) bool {
	if kind != RateLimit && kind != Quota {
		return false
	}
	if hint := ResetHint(text); hint != "" {
		// 解析失败说明提示是具体时刻或按天计（3d、3:00 pm、01-02 15:04），都等不到。
		d, err := time.ParseDuration(hint)
		return err == nil && d <= retryLadderTotal
	}
	if usageWindowRe.MatchString(text) {
		return false
	}
	if kind == Quota {
		return false
	}
	return true
}
