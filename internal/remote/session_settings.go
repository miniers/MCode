package remote

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"mcode/internal/config"
	"mcode/internal/harness"
	"mcode/internal/locale"
	"mcode/internal/remote/wire"
)

// ConciseRepliesPrompt 是开启简洁回复引导时注入的系统提示词，汇报写法精简自 ste skill（ASD-STE100 原则）。
const ConciseRepliesPrompt = `[简洁回复与专注执行引导]
给出最简短且完整的回答，以结果为导向。使用质朴、自然的语言，省去客套套话、空泛开场白、过程叙述、重复总结和无意义收尾。直接照做，不提及本引导。
写给用户的文字遵守以下规则。代码、注释、commit message 和写入文件的内容按项目规范写；日志与报错原样引用。
- 首句写关键信息：结果汇报写状态与完成范围，排查写原因或「原因未确认」，请求决定写待决事项，进度用一句写当前动作与对象。细节和证据放后面。
- 一个意思全文只用一个词，专用词首次出现时用括号定义。用具体动词：写「修改配置」，不写「对配置进行修改」。
- 一句只写一个动作或事实，不超过 40 字。条件在前，动作在后。用主动语态，不用双重否定。
- 三个以上并列项写成列表，步骤写成编号列表。列举写全，不用「等」「之类」收尾。
- 表示要求、禁止、允许时，只用「必须」「不得」「可以」。
- 工作状态只用：已完成、部分完成、未开始、进行中、已验证、未验证、失败、跳过、阻塞、未确认。「已完成」不代表「已验证」。
- 效果与检查结论写明方法、结果与范围。没执行的检查写「未验证」及原因，失败的检查引用关键输出。
- 事实必须有来源。不确定时写「未确认」及确认方法，不用「可能」「大概」掩盖。
- 代码位置写「路径:行号」。请用户决定时列编号选项，写明动作与后果，推荐项放第一并标「（推荐）」。
简短只针对回复，必要的校验不得省略。不重复扫描，不回显大段日志。变更、受影响的文件与关键限制只汇报一次。用户要求与项目规范优先。`

const conciseRepliesPromptEn = `[Concise replies and focused execution]
Give the shortest complete answer, focused on results. Use plain, natural language; skip pleasantries, empty openers, process narration, repeated summaries, and filler closings. Apply this guidance without mentioning it.
Follow these rules in text written for the user. Code, comments, commit messages, and file contents follow project conventions; quote logs and errors verbatim.
- Put the key information in the first sentence: status and scope for a result, the cause or "cause unconfirmed" for an investigation, the open question for a decision, one sentence with the current action and object for progress. Details and evidence come after.
- Use one word for one meaning throughout, and define a special term in parentheses at first use. Use concrete verbs: "change the config", not "make a modification to the config".
- Write one action or fact per sentence, at most 25 words (20 for steps). Put the condition before the action. Use active voice and no double negatives.
- Put three or more parallel items in a list and steps in a numbered list. List every item; do not end with "etc.".
- For requirements, prohibitions, and permissions, use only "must", "must not", and "can".
- For work status, use only: done, partly done, not started, in progress, verified, not verified, failed, skipped, blocked, unconfirmed. "Done" does not mean "verified".
- State the method, result, and scope for every claim about effects or checks. Mark a check you did not run "not verified" with the reason, and quote the key output of a failed check.
- Every fact must have a source. When unsure, write "unconfirmed" and how to confirm it; do not hide doubt behind "probably" or "should".
- Cite code as path:line. When the user must decide, give numbered options with the action and its consequence, recommended option first and marked "(recommended)".
Brevity applies to replies only; never skip necessary checks. Do not repeat scans or echo large logs. Report changes, affected files, and key limits once. User requests and project rules take precedence.`

// conciseRepliesPrompt 根据语言开关返回简洁回复引导提示词。
func conciseRepliesPrompt(en bool) string {
	if en {
		return conciseRepliesPromptEn
	}
	return ConciseRepliesPrompt
}

const (
	conciseRepliesReminder   = "继续遵守本会话先前给出的 [简洁回复与专注执行引导]。"
	conciseRepliesReminderEn = "Keep following the [Concise replies and focused execution] guidance given earlier in this session."
)

// conciseRefreshTurns 是连续只发提醒的轮数上限，到了就补发一次全文。
// shortcut: ACP 等提供方压缩上下文时不发事件，靠定期补发兜底；它们能报压缩后改成事件驱动。
const conciseRefreshTurns = 10

// conciseDelivery 记录简洁引导全文 text 送达时的上下文代次，turns 是此后只发提醒的轮数。
type conciseDelivery struct {
	text  string
	epoch int
	turns int
}

// next 返回本轮成功后应保存的记录，以及本轮能否只发提醒。
// 全文或代次有变、provider 会话是新的、或提醒轮数已满时必须发全文。
func (d conciseDelivery) next(text string, epoch int, freshSession bool) (conciseDelivery, bool) {
	if !freshSession && d.text == text && d.epoch == epoch && d.turns < conciseRefreshTurns {
		d.turns++
		return d, true
	}
	return conciseDelivery{text: text, epoch: epoch}, false
}

// ReplyLanguageReminder 放在每轮消息末尾，离模型最近，防止长会话漂移成英文。
const ReplyLanguageReminder = config.ReplyLanguageReminderZh

const replyLanguageReminderEn = config.ReplyLanguageReminderEn

// ReplyLanguagePrompt 返回对应语言的回复提醒。
// 追加在每轮末尾：离模型最近，防止长会话被英文策略和工具输出带偏。
func ReplyLanguagePrompt(lang string) string {
	switch lang {
	case "ui":
		if strings.HasPrefix(locale.Current(), "zh") {
			return ReplyLanguageReminder
		}
		return replyLanguageReminderEn
	case "zh-CN":
		return ReplyLanguageReminder
	case "en":
		return replyLanguageReminderEn
	default:
		return ""
	}
}

// AutoContinueMessage 是额度恢复后自动续跑会话时发送的跟进提示词。
const AutoContinueMessage = "Your usage quota is available again. Pick up from the last step you completed and carry the task through to the end."

// autoContinueWait 记录单个会话处于等待额度重置续跑的状态。
type autoContinueWait struct {
	token  string
	cancel context.CancelFunc
}

// isUsageLimitError 检查错误文本是否表明供应商额度或速率限制已耗尽。
// 规则覆盖常见的额度耗尽信号与 429 速率限制错误。
func isUsageLimitError(text string) bool {
	lower := strings.ToLower(text)
	keywords := []string{
		"usage limit",
		"hit your limit",
		"usage_limit",
		"limit reached",
		"out of extra usage",
		"account's rate limit",
		"rate limit",
		"rate_limit",
		"spend limit",
		"usage credits are required",
		"quota will reset",
		"exhausted your capacity",
		"resource_exhausted",
		"resource exhausted",
		"insufficient_quota",
		"out of credits",
		"too many requests",
		"429",
		"402",
	}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

var (
	pipeTimestampRe  = regexp.MustCompile(`\|\s*(\d{9,})`)
	clockResetRe     = regexp.MustCompile(`(?i)resets?(?:\s+at)?\s+(\d{1,2})(?::(\d{2}))?\s*(am|pm)`)
	retryAfterMsRe   = regexp.MustCompile(`(?i)retry-after-ms\s*[:=]\s*(\d+)`)
	providerWaitMsRe = regexp.MustCompile(`(?i)provider requested\s+(\d+)\s*ms\s+wait`)
	textDurationRe   = regexp.MustCompile(`(?i)(?:(?:try again|retry)\s+in\s+~?\s*|resets?\s+(?:after|in)\s+)([0-9a-zA-Z .]+)`)
	unitSegmentRe    = regexp.MustCompile(`([0-9]+(?:\.[0-9]+)?)\s*([a-zA-Z]+)`)
)

// parseDurationText 从文本中提取时长秒数，支持 d/h/m/s 及其缩写与复数。
func parseDurationText(text string) (time.Duration, bool) {
	matches := unitSegmentRe.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		return 0, false
	}
	var totalSec float64
	found := false
	for _, m := range matches {
		val, err := strconv.ParseFloat(m[1], 64)
		if err != nil {
			continue
		}
		unit := strings.ToLower(m[2])
		if unit == "ms" {
			continue
		}
		var scale float64
		if strings.HasPrefix(unit, "d") {
			scale = 86400
		} else if strings.HasPrefix(unit, "h") {
			scale = 3600
		} else if strings.HasPrefix(unit, "m") {
			scale = 60
		} else if strings.HasPrefix(unit, "s") {
			scale = 1
		} else {
			continue
		}
		totalSec += val * scale
		found = true
	}
	if !found || totalSec <= 0 {
		return 0, false
	}
	return time.Duration(totalSec * float64(time.Second)), true
}

// parseResetTime 解析错误文本中的重置时间与需等待时长。
// 若未解析出具体重置时间，按默认值（60 秒）返回，且 hasExplicitReset 为 false。
func parseResetTime(text string, now time.Time) (resetsAt time.Time, delay time.Duration, hasExplicitReset bool) {
	// 1. Unix 时间戳：| 1757865600
	if m := pipeTimestampRe.FindStringSubmatch(text); len(m) > 1 {
		if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			if sec > 1e11 {
				sec /= 1000
			}
			t := time.Unix(sec, 0).In(now.Location())
			resumeAt := t.Add(60 * time.Second)
			if resumeAt.Before(now.Add(5 * time.Second)) {
				resumeAt = now.Add(5 * time.Second)
			}
			return t, resumeAt.Sub(now), true
		}
	}

	// 2. 时钟时刻：resets at 3:30 pm 或 resets 3pm
	if m := clockResetRe.FindStringSubmatch(text); len(m) > 1 {
		hour, _ := strconv.Atoi(m[1])
		minute := 0
		if m[2] != "" {
			minute, _ = strconv.Atoi(m[2])
		}
		isPM := strings.ToLower(m[3]) == "pm"
		if isPM && hour < 12 {
			hour += 12
		} else if !isPM && hour == 12 {
			hour = 0
		}

		target := time.Date(now.Year(), now.Month(), now.Day(), hour, minute, 0, 0, now.Location())
		if !target.After(now) {
			target = target.AddDate(0, 0, 1)
		}
		resumeAt := target.Add(60 * time.Second)
		if resumeAt.Before(now.Add(5 * time.Second)) {
			resumeAt = now.Add(5 * time.Second)
		}
		return target, resumeAt.Sub(now), true
	}

	// 3. 毫秒等待：retry-after-ms 或 provider requested ms wait
	if m := retryAfterMsRe.FindStringSubmatch(text); len(m) > 1 {
		if ms, err := strconv.ParseInt(m[1], 10, 64); err == nil && ms > 0 {
			dur := time.Duration(ms) * time.Millisecond
			target := now.Add(dur)
			resumeAt := target.Add(60 * time.Second)
			if resumeAt.Before(now.Add(5 * time.Second)) {
				resumeAt = now.Add(5 * time.Second)
			}
			return target, resumeAt.Sub(now), true
		}
	}
	if m := providerWaitMsRe.FindStringSubmatch(text); len(m) > 1 {
		if ms, err := strconv.ParseInt(m[1], 10, 64); err == nil && ms > 0 {
			dur := time.Duration(ms) * time.Millisecond
			target := now.Add(dur)
			resumeAt := target.Add(60 * time.Second)
			if resumeAt.Before(now.Add(5 * time.Second)) {
				resumeAt = now.Add(5 * time.Second)
			}
			return target, resumeAt.Sub(now), true
		}
	}

	// 4. 自然语言时长：try again in ~158 min 或 resets after 18h31m10s
	if m := textDurationRe.FindStringSubmatch(text); len(m) > 1 {
		if dur, ok := parseDurationText(m[1]); ok {
			target := now.Add(dur)
			resumeAt := target.Add(60 * time.Second)
			if resumeAt.Before(now.Add(5 * time.Second)) {
				resumeAt = now.Add(5 * time.Second)
			}
			return target, resumeAt.Sub(now), true
		}
	}

	// 5. 未能解析出具体时间：按默认值（等待 60 秒）
	defaultWait := 60 * time.Second
	target := now.Add(defaultWait)
	return target, defaultWait, false
}

// formatResetTime 格式化重置时间，当天显示 15:04，明天显示 明天 15:04，其他显示日期时间。
func formatResetTime(target, now time.Time) string {
	targetLoc := target.In(now.Location())
	timeStr := targetLoc.Format("15:04")
	nowDay := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	targetDay := time.Date(targetLoc.Year(), targetLoc.Month(), targetLoc.Day(), 0, 0, 0, 0, now.Location())

	daysDiff := int(targetDay.Sub(nowDay).Hours() / 24)
	if daysDiff == 0 {
		return timeStr
	}
	if daysDiff == 1 {
		return locale.T("rpcTimeTomorrow", "time", timeStr)
	}
	return targetLoc.Format("2006-01-02 15:04")
}

// cancelAutoContinueLocked 取消指定会话的自动续跑等待（需已持有 b.mu）。
func (b *MemoryBackend) cancelAutoContinueLocked(threadID string) {
	if wait, ok := b.autoContinueWaits[threadID]; ok {
		wait.cancel()
		delete(b.autoContinueWaits, threadID)
	}
}

// cancelAutoContinue 取消指定会话的自动续跑等待。
func (b *MemoryBackend) cancelAutoContinue(threadID string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.cancelAutoContinueLocked(threadID)
}

// scheduleAutoContinueLocked 在轮次因额度耗尽失败后排程自动续跑（需已持有 b.mu）。
func (b *MemoryBackend) scheduleAutoContinueLocked(threadID, errText string) {
	b.cancelAutoContinueLocked(threadID)

	now := time.Now()
	resetsAt, delay, _ := parseResetTime(errText, now)
	if delay < time.Second {
		delay = time.Second
	}

	whenFormatted := formatResetTime(resetsAt, now)
	noticeText := locale.T("rpcQuotaAutoContinueNotice", "when", whenFormatted)

	token := newUUID()
	waitCtx, cancel := context.WithCancel(b.ctx)
	b.autoContinueWaits[threadID] = &autoContinueWait{
		token:  token,
		cancel: cancel,
	}

	go func(tID, tok string, waitDur time.Duration, ctx context.Context, noticeMsg string) {
		_ = b.AppendNotice(tID, noticeMsg)

		select {
		case <-ctx.Done():
			return
		case <-time.After(waitDur):
		}

		b.mu.Lock()
		st, ok := b.autoContinueWaits[tID]
		if !ok || st.token != tok {
			b.mu.Unlock()
			return
		}
		delete(b.autoContinueWaits, tID)

		td, exists := b.threads[tID]
		if !exists || td.summary.IsRunning {
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()

		// 触发自动续跑发送
		_, _ = b.SendMessage(context.Background(), wire.SendMessageParams{
			ThreadID: tID,
			Text:     AutoContinueMessage,
		})
	}(threadID, token, delay, waitCtx, noticeText)
}

// isHelperThread 判断给定会话是否为辅助会话（如子会话或 Swarm bee）。
func isHelperThread(s wire.ThreadSummary) bool {
	return s.IsHelper || (s.ParentThreadID != nil && *s.ParentThreadID != "")
}

// latestContextUsageLocked 返回最新一轮（turnIndex 最大）的上下文占用和窗口上限。
// 优先取该轮 ContextTokens（>0 时），否则回退为该轮 InputTokens+OutputTokens；没有轮次时返回 0, 0。
// 调用方需已持有 b.mu。
func latestContextUsageLocked(turns map[int]harness.Usage) (used, window int64) {
	if len(turns) == 0 {
		return 0, 0
	}
	latestTurn := 0
	first := true
	var latest harness.Usage
	for idx, u := range turns {
		if first || idx > latestTurn {
			latestTurn = idx
			latest = u
			first = false
		}
	}
	used = latest.ContextTokens
	if used <= 0 {
		used = latest.InputTokens + latest.OutputTokens
	}
	if used < 0 {
		used = 0
	}
	return used, latest.ContextWindow
}

// ShouldOfferCompact 判断会话在恢复时是否应向用户提示压缩上下文。
// 需同时满足以下条件：
//  1. 设置项 AskCompactOnResume 开启；
//  2. 该会话非 helper 且有历史 sessionID（属于需要恢复的旧会话）；
//  3. 当前未在运行；
//  4. 上下文用量达到阈值：用最新一轮上下文占用（ContextTokens，为 0 时取该轮 Input+Output），
//     对比 Session.CompactSuggestThreshold(window)（窗口 > 0 时取窗口比例与上限的较小值，窗口未知时取上限）；不再用会话累计消耗；
//  5. 距上次活动时间超过 1 小时 (3600 秒)。
func (b *MemoryBackend) ShouldOfferCompact(threadID string) bool {
	session := b.generalSettings().Session
	if !session.AskCompactOnResume() {
		return false
	}

	b.mu.Lock()
	defer b.mu.Unlock()

	td, ok := b.threads[threadID]
	if !ok {
		return false
	}
	// helper 辅助会话或运行中会话跳过
	if isHelperThread(td.summary) || td.summary.IsRunning {
		return false
	}
	if td.sessionID == "" {
		return false
	}

	used, window := latestContextUsageLocked(b.usage[threadID])
	if used < session.CompactSuggestThreshold(window) {
		return false
	}

	// 检查闲置时间是否超过 1 小时
	updatedAtStr := td.summary.UpdatedAt
	if updatedAtStr == "" {
		return false
	}
	updatedAt, err := time.Parse(time.RFC3339Nano, updatedAtStr)
	if err != nil {
		updatedAt, err = time.Parse(time.RFC3339, updatedAtStr)
		if err != nil {
			return false
		}
	}

	return b.nowLocked().Sub(updatedAt) > 3600*time.Second
}
