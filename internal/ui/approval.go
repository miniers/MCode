package mcodeui

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/git"
	"mcode/internal/locale"
)

// 记录当前正在提交审批响应的按钮 key，使该按钮展示 Loading 而同卡其余按钮保持禁用。
var (
	approvalActiveKeyMu sync.Mutex
	approvalActiveKeys  = make(map[*chatState]string)
)

// 可替换时钟与延时，便于测试打字期防误触与单选自动推进。
var (
	approvalNow                      = time.Now
	questionAutoAdvanceDelay         = 200 * time.Millisecond
	questionIdleIconSize     float32 = IconSM - 2
)

type approvalGuardState struct {
	lastDraft      string
	draftChangedAt time.Time
	firstSeen      map[string]time.Time
}

type questionAutoAdvanceEntry struct {
	timer *time.Timer
	gen   uint64
}

var (
	approvalGuardMu sync.Mutex
	approvalGuards  = make(map[*chatState]*approvalGuardState)

	questionAutoAdvanceMu      sync.Mutex
	questionAutoAdvanceEntries = make(map[*chatState]map[string]questionAutoAdvanceEntry)
	questionAutoAdvanceNextGen uint64
)

func setActiveApprovalKey(s *chatState, key string) {
	if s == nil {
		return
	}
	approvalActiveKeyMu.Lock()
	if key == "" {
		delete(approvalActiveKeys, s)
	} else {
		approvalActiveKeys[s] = key
	}
	approvalActiveKeyMu.Unlock()
}

func activeApprovalKey(s *chatState) string {
	if s == nil {
		return ""
	}
	approvalActiveKeyMu.Lock()
	k := approvalActiveKeys[s]
	approvalActiveKeyMu.Unlock()
	return k
}

// findApprovalOption 查找指定 role 或标题对应的审批选项 ID。
func findApprovalOption(approval Approval, role string) string {
	for _, opt := range approval.Options {
		if opt.Role == role {
			return opt.ID
		}
	}
	for _, opt := range approval.Options {
		if role == "approve" && (opt.Title == "允许" || strings.Contains(opt.Title, "允许")) {
			return opt.ID
		}
		if role == "decline" && (opt.Title == "拒绝" || strings.Contains(opt.Title, "拒绝")) {
			return opt.ID
		}
	}
	if len(approval.Options) > 0 {
		if role == "approve" {
			return approval.Options[0].ID
		}
		return approval.Options[len(approval.Options)-1].ID
	}
	return ""
}

// cmdReturnApprovalTarget 在输入框聚焦时也允许批准计划，其它审批沿用原有规则。
func cmdReturnApprovalTarget(approvals []Approval, responding, composerFocused bool) (Approval, bool) {
	if responding {
		return Approval{}, false
	}
	for _, a := range approvals {
		if a.Kind != ApprovalKindQuestion && (!composerFocused || a.Kind == ApprovalKindPlan) {
			return a, true
		}
	}
	return Approval{}, false
}

// ApprovalActionKind 表示审批快捷键触发的动作种类。
type ApprovalActionKind string

const (
	ApprovalActionNone         ApprovalActionKind = ""
	ApprovalActionSelectChoice ApprovalActionKind = "select_choice" // 问题卡片：选中/切换第 N 个选项
	ApprovalActionOption       ApprovalActionKind = "option"        // 普通卡片：触发第 N 个 Option
	ApprovalActionApprove      ApprovalActionKind = "approve"       // 普通卡片：Enter 批准
	ApprovalActionNext         ApprovalActionKind = "next"          // 问题卡片：Enter 跳到下一题
	ApprovalActionSubmit       ApprovalActionKind = "submit"        // 问题卡片：Enter 提交答案
	ApprovalActionDecline      ApprovalActionKind = "decline"       // Esc 拒绝或跳过
)

// ApprovalShortcutAction 描述单次按键在审批卡片上产生的动作。
type ApprovalShortcutAction struct {
	Kind     ApprovalActionKind
	Index    int    // 0-indexed choice or option 下标
	OptionID string // 对应的 Option ID
}

// approvalShortcutAction 纯函数：根据当前顶层审批卡片、按键事件与聚焦/草稿状态判定应执行的审批动作。
// 规则：
// 1. responding 为 true 或审批卡片为空时，不响应任何快捷键；
// 2. 修饰键不为 0 时，不响应；
// 3. 输入框聚焦且草稿非空时不拦截 Enter 和数字键（composerFocused && composerHasDraft）；
// 4. 问题卡片的“其他”文本框聚焦时不拦截 Enter 和数字键（otherFocused）；
// 5. 问题卡片：
//   - 数字键 1~9：若下标在当前题目选项范围内，返回 ApprovalActionSelectChoice；
//   - Enter：有下一题时返回 ApprovalActionNext，否则所有题目都已回答时返回 ApprovalActionSubmit；
//   - Esc：返回 ApprovalActionDecline；
//
// 6. 普通审批卡片：
//   - 数字键 1~9：若下标在 options 范围内，返回 ApprovalActionOption；
//   - Enter：若存在 approve 选项，返回 ApprovalActionApprove；
//   - Esc：若存在 decline 选项，返回 ApprovalActionDecline。
func approvalShortcutAction(
	target Approval,
	key ui.Key,
	mods ui.Modifiers,
	responding bool,
	composerFocused bool,
	composerHasDraft bool,
	otherFocused bool,
	questionAllAnswered bool,
	questionHasNext bool,
	currentQuestionChoicesCount int,
) ApprovalShortcutAction {
	if responding || target.RequestID == "" || mods != 0 {
		return ApprovalShortcutAction{}
	}

	isTextInputBusy := (composerFocused && composerHasDraft) || otherFocused

	switch {
	case key == ui.KeyEscape:
		if target.Kind == ApprovalKindQuestion {
			return ApprovalShortcutAction{Kind: ApprovalActionDecline}
		}
		declineOpt := findApprovalOption(target, "decline")
		if declineOpt == "" {
			declineOpt = findApprovalOption(target, "cancel")
		}
		return ApprovalShortcutAction{Kind: ApprovalActionDecline, OptionID: declineOpt}

	case key == ui.KeyEnter:
		if isTextInputBusy || target.Kind == ApprovalKindPlan {
			return ApprovalShortcutAction{}
		}
		if target.Kind == ApprovalKindQuestion {
			if questionHasNext {
				return ApprovalShortcutAction{Kind: ApprovalActionNext}
			}
			if questionAllAnswered {
				return ApprovalShortcutAction{Kind: ApprovalActionSubmit}
			}
			return ApprovalShortcutAction{}
		}
		approveOpt := findApprovalOption(target, "approve")
		if approveOpt != "" {
			return ApprovalShortcutAction{Kind: ApprovalActionApprove, OptionID: approveOpt}
		}
		return ApprovalShortcutAction{}

	case key >= ui.Key1 && key <= ui.Key9:
		if isTextInputBusy || target.Kind == ApprovalKindPlan {
			return ApprovalShortcutAction{}
		}
		idx := int(key - ui.Key1)
		if target.Kind == ApprovalKindQuestion {
			if idx >= 0 && idx < currentQuestionChoicesCount {
				return ApprovalShortcutAction{Kind: ApprovalActionSelectChoice, Index: idx}
			}
			return ApprovalShortcutAction{}
		}
		if idx >= 0 && idx < len(target.Options) {
			return ApprovalShortcutAction{
				Kind:     ApprovalActionOption,
				Index:    idx,
				OptionID: target.Options[idx].ID,
			}
		}
		return ApprovalShortcutAction{}
	}

	return ApprovalShortcutAction{}
}

// shouldHoldApprovalShortcut 判断是否应暂缓审批快捷键：
// 1. 高风险普通审批禁止无修饰键裸 Enter 直接批准；
// 2. 输入框聚焦期间，最近 800ms 内草稿刚变动，或审批刚出现不足 600ms 时，暂缓 Enter 与数字键 1~9。
func shouldHoldApprovalShortcut(top Approval, key ui.Key, composerFocused bool, now, draftChangedAt, firstSeenAt time.Time) bool {
	if key == ui.KeyEnter && top.Kind != ApprovalKindQuestion && top.Kind != ApprovalKindPlan {
		if _, _, highRisk := approvalRiskBadge(top); highRisk {
			return true
		}
	}
	if key != ui.KeyEnter && (key < ui.Key1 || key > ui.Key9) {
		return false
	}
	if !composerFocused {
		return false
	}
	if !draftChangedAt.IsZero() && now.Sub(draftChangedAt) < 800*time.Millisecond {
		return true
	}
	if !firstSeenAt.IsZero() && now.Sub(firstSeenAt) < 600*time.Millisecond {
		return true
	}
	return false
}

func syncApprovalGuard(s *chatState, draft string, approvals []Approval, now time.Time) (draftChangedAt, firstSeenAt time.Time) {
	if s == nil {
		return time.Time{}, time.Time{}
	}
	approvalGuardMu.Lock()
	defer approvalGuardMu.Unlock()

	g := approvalGuards[s]
	if len(approvals) == 0 {
		if g == nil {
			if draft == "" {
				return time.Time{}, time.Time{}
			}
			approvalGuards[s] = &approvalGuardState{
				lastDraft:      draft,
				draftChangedAt: now,
			}
			return now, time.Time{}
		}
		g.firstSeen = nil
		if draft != g.lastDraft {
			g.lastDraft = draft
			g.draftChangedAt = now
		}
		if draft == "" && (g.draftChangedAt.IsZero() || now.Sub(g.draftChangedAt) >= 800*time.Millisecond) {
			delete(approvalGuards, s)
		}
		return g.draftChangedAt, time.Time{}
	}

	if g == nil {
		g = &approvalGuardState{}
		approvalGuards[s] = g
	}
	if draft != g.lastDraft {
		g.lastDraft = draft
		g.draftChangedAt = now
	}
	if g.firstSeen == nil {
		g.firstSeen = make(map[string]time.Time, len(approvals))
	}
	active := make(map[string]struct{}, len(approvals))
	for _, a := range approvals {
		if a.RequestID == "" {
			continue
		}
		active[a.RequestID] = struct{}{}
		if _, ok := g.firstSeen[a.RequestID]; !ok {
			g.firstSeen[a.RequestID] = now
		}
	}
	for id := range g.firstSeen {
		if _, ok := active[id]; !ok {
			delete(g.firstSeen, id)
		}
	}
	if topID := approvals[0].RequestID; topID != "" {
		firstSeenAt = g.firstSeen[topID]
	}
	return g.draftChangedAt, firstSeenAt
}

func cancelQuestionAutoAdvance(s *chatState, requestID string) {
	if s == nil || requestID == "" {
		return
	}
	questionAutoAdvanceMu.Lock()
	byReq := questionAutoAdvanceEntries[s]
	if entry, ok := byReq[requestID]; ok {
		if entry.timer != nil {
			entry.timer.Stop()
		}
		delete(byReq, requestID)
		if len(byReq) == 0 {
			delete(questionAutoAdvanceEntries, s)
		}
	}
	questionAutoAdvanceMu.Unlock()
}

func pruneQuestionAutoAdvance(s *chatState, approvals []Approval) {
	if s == nil {
		return
	}
	questionAutoAdvanceMu.Lock()
	byReq := questionAutoAdvanceEntries[s]
	if len(byReq) == 0 {
		questionAutoAdvanceMu.Unlock()
		return
	}
	if len(approvals) == 0 {
		for _, entry := range byReq {
			if entry.timer != nil {
				entry.timer.Stop()
			}
		}
		delete(questionAutoAdvanceEntries, s)
		questionAutoAdvanceMu.Unlock()
		return
	}
	for reqID, entry := range byReq {
		keep := false
		for _, a := range approvals {
			if a.RequestID == reqID {
				keep = true
				break
			}
		}
		if !keep {
			if entry.timer != nil {
				entry.timer.Stop()
			}
			delete(byReq, reqID)
		}
	}
	if len(byReq) == 0 {
		delete(questionAutoAdvanceEntries, s)
	}
	questionAutoAdvanceMu.Unlock()
}

func scheduleQuestionAutoAdvance(s *chatState, approval Approval, qi int) {
	if s == nil || approval.RequestID == "" {
		return
	}
	delay := questionAutoAdvanceDelay
	questionAutoAdvanceMu.Lock()
	byReq := questionAutoAdvanceEntries[s]
	if byReq == nil {
		byReq = make(map[string]questionAutoAdvanceEntry)
		questionAutoAdvanceEntries[s] = byReq
	}
	if old, ok := byReq[approval.RequestID]; ok && old.timer != nil {
		old.timer.Stop()
	}
	questionAutoAdvanceNextGen++
	gen := questionAutoAdvanceNextGen
	timer := time.AfterFunc(delay, func() {
		if c := s.uiContext(); c != nil {
			c.Post(func() { runQuestionAutoAdvance(s, approval.RequestID, qi, gen) })
		} else {
			clearQuestionAutoAdvance(s, approval.RequestID, gen)
		}
	})
	byReq[approval.RequestID] = questionAutoAdvanceEntry{timer: timer, gen: gen}
	questionAutoAdvanceMu.Unlock()
}

func clearQuestionAutoAdvance(s *chatState, requestID string, gen uint64) bool {
	questionAutoAdvanceMu.Lock()
	defer questionAutoAdvanceMu.Unlock()
	byReq := questionAutoAdvanceEntries[s]
	entry, ok := byReq[requestID]
	if !ok || entry.gen != gen {
		return false
	}
	delete(byReq, requestID)
	if len(byReq) == 0 {
		delete(questionAutoAdvanceEntries, s)
	}
	return true
}

func runQuestionAutoAdvance(s *chatState, requestID string, qi int, gen uint64) {
	if !clearQuestionAutoAdvance(s, requestID, gen) {
		return
	}
	var (
		changedDraft *questionDraft
		found        Approval
		hasApproval  bool
		submit       bool
		submitAns    map[string][]string
	)

	s.mu.Lock()
	if s.respondingApproval == 0 && !s.questionOtherFocused {
		for _, a := range s.approvals {
			if a.RequestID == requestID {
				found = a
				hasApproval = true
				break
			}
		}
		if hasApproval && found.Kind == ApprovalKindQuestion {
			draft := s.questionDraftFor(found)
			qs := found.Questions
			if draft != nil && draft.current == qi && qi >= 0 && qi < len(qs) && !qs[qi].AllowsMultiple && len(draftAt(draft.selected, qi)) > 0 {
				if qi < len(qs)-1 {
					draft.current++
					changedDraft = draft
				} else if unansweredQuestionCount(qs, draft.selected, draft.others) == 0 {
					submitAns = buildQuestionAnswers(qs, draft.selected, draft.others)
					submit = true
				}
			}
		}
	}
	s.mu.Unlock()

	if changedDraft != nil {
		s.invalidateQuestionDraft(changedDraft)
		return
	}
	if submit {
		setActiveApprovalKey(s, "question-submit-"+found.RequestID)
		s.respondAnswers(found, "", submitAns, false)
	}
}

// batchApprovals 返回可参与“全部允许/全部拒绝”的审批（排除提问与计划）。
func batchApprovals(approvals []Approval) []Approval {
	var res []Approval
	for _, a := range approvals {
		if a.Kind != ApprovalKindQuestion && a.Kind != ApprovalKindPlan {
			res = append(res, a)
		}
	}
	return res
}

// formatApprovalToolName 把 MCP 工具名 mcp__server__tool 拆成“server · tool”，其他名称原样返回。
func formatApprovalToolName(name string) string {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return name
	}
	if server, tool, found := strings.Cut(rest, "__"); found && server != "" && tool != "" {
		return server + " · " + tool
	}
	return name
}

// joinApprovalTitle 拼接卡片标题前缀与工具名，工具名为空或与前缀相同时只返回前缀。
func joinApprovalTitle(prefix, name string) string {
	if name == "" || name == prefix {
		return prefix
	}
	return prefix + " · " + name
}

// approvalCardTitle 按审批类型返回卡片标题；Kind 为空或未知时沿用 Title。
func approvalCardTitle(a Approval) string {
	switch a.Reason {
	case "credential":
		return joinApprovalTitle(locale.T("tlApprovalReadCred"), a.Title)
	case "controlPlane":
		return joinApprovalTitle(locale.T("tlApprovalEditMcodeData"), a.Title)
	}
	switch a.Kind {
	case ApprovalKindCommand:
		return joinApprovalTitle(locale.T("tlApprovalRunCmd"), a.Title)
	case ApprovalKindFileChange:
		return locale.T("tlApprovalModifyFile")
	case ApprovalKindTool, ApprovalKindPermissions:
		return joinApprovalTitle(locale.T("tlApprovalCallTool"), formatApprovalToolName(a.Title))
	case ApprovalKindCommit:
		return locale.T("tlApprovalCommitCode")
	case ApprovalKindPlan:
		return locale.T("tlApprovalPlan")
	case ApprovalKindQuestion:
		return locale.T("tlApprovalQuestion")
	}
	return a.Title
}

var (
	highRiskCmdRe    = regexp.MustCompile(`(?i)(?:\b(?:rm|rmdir|sudo|chmod|chown|mkfs|diskutil|truncate)\b|\bgit\s+(?:reset\s+--hard|clean)\b)`)
	netInstallCmdRe  = regexp.MustCompile(`(?i)\b(?:curl|wget|(?:npm|pnpm|yarn|bun|pip|pip3|uv|brew)\s+(?:add|install|update|upgrade|sync))\b`)
	readOnlySimpleRe = regexp.MustCompile(`^(?:pwd|ls|cat|head|tail|wc|stat)(?:\s+[\w./ -]+)?$`)
)

func approvalIsOutsideWorkspace(reason string) bool {
	if reason == "" {
		return false
	}
	lower := strings.ToLower(reason)
	return strings.Contains(lower, "outside the workspace") ||
		strings.Contains(reason, "工作区以外") ||
		strings.Contains(reason, "工作区外")
}

// approvalRiskBadge 按审批来源、类型与命令内容判定风险徽章标签、色调与高风险标记。
func approvalRiskBadge(a Approval) (label string, tone Tone, highRisk bool) {
	if a.Reason == "credential" || a.Reason == "controlPlane" || approvalIsOutsideWorkspace(a.Reason) {
		return locale.T("tlApprovalRiskHigh"), ToneDanger, true
	}
	if a.Kind == ApprovalKindCommand && highRiskCmdRe.MatchString(a.Detail) {
		return locale.T("tlApprovalRiskHigh"), ToneDanger, true
	}
	if a.Kind == ApprovalKindCommand && netInstallCmdRe.MatchString(a.Detail) {
		return locale.T("tlApprovalRiskNet"), ToneWarning, false
	}
	if a.Kind == ApprovalKindFileChange {
		return locale.T("tlApprovalRiskWrite"), ToneWarning, false
	}
	if a.Kind == ApprovalKindCommand && !strings.ContainsAny(a.Detail, "\r\n|><") &&
		readOnlySimpleRe.MatchString(strings.Trim(a.Detail, " \t")) {
		return locale.T("tlApprovalRiskReadOnly"), ToneNeutral, false
	}
	return "", ToneNeutral, false
}

// commitApprovalPrompt 是提交类审批的说明文字。
const commitApprovalPrompt = "修改已完成，是否提交代码并将任务标记为已完成？"

// isRecommendedChoice 判断选项标签是否标注了推荐（含 "recommended" 或“推荐”，不区分大小写）。
func isRecommendedChoice(label string) bool {
	return strings.Contains(strings.ToLower(label), "recommended") || strings.Contains(label, "推荐")
}

// recommendedLabelMarks 列出标签末尾表示推荐的写法，显示时去掉，只影响显示不影响提交值。
var recommendedLabelMarks = []string{"(recommended)", "（推荐）", "(推荐)", "（recommended）", "recommended", "推荐"}

// displayChoiceLabel 去掉选项标签末尾的推荐标注（如 " (Recommended)"、"（推荐）"），
// 返回用于显示的纯文字；只剩标注本身时保持原样，避免显示空白。
func displayChoiceLabel(label string) string {
	text := strings.TrimSpace(label)
	for {
		next := text
		for _, mark := range recommendedLabelMarks {
			if len(next) <= len(mark) || !strings.EqualFold(next[len(next)-len(mark):], mark) {
				continue
			}
			next = strings.TrimSpace(next[:len(next)-len(mark)])
			break
		}
		if next == text {
			return text
		}
		text = next
	}
}

// defaultQuestionChoices 返回题目初始默认选中的选项下标：单选取第一个推荐项，多选取全部推荐项。
func defaultQuestionChoices(q ApprovalQuestion) []int {
	var res []int
	for i, ch := range q.Choices {
		if isRecommendedChoice(ch.Label) {
			res = append(res, i)
			if !q.AllowsMultiple {
				break
			}
		}
	}
	return res
}

// newQuestionDraft 按题目列表创建草稿，并预选推荐项。
func newQuestionDraft(qs []ApprovalQuestion) *questionDraft {
	d := &questionDraft{
		selected: make([][]int, len(qs)),
		others:   make([]string, len(qs)),
	}
	for i, q := range qs {
		d.selected[i] = defaultQuestionChoices(q)
	}
	return d
}

// toggleQuestionChoice 返回点击第 idx 个选项后的选中下标：单选直接替换，多选切换并保持升序。
func toggleQuestionChoice(q ApprovalQuestion, selected []int, idx int) []int {
	if idx < 0 || idx >= len(q.Choices) {
		return selected
	}
	if !q.AllowsMultiple {
		return []int{idx}
	}
	if i := slices.Index(selected, idx); i >= 0 {
		return slices.Delete(slices.Clone(selected), i, i+1)
	}
	res := append(slices.Clone(selected), idx)
	slices.Sort(res)
	return res
}

// questionShowsOther 判断题目是否显示填空输入框：允许其他答案或没有任何选项。
func questionShowsOther(q ApprovalQuestion) bool {
	return q.AllowsOther || len(q.Choices) == 0
}

// questionAnswerValues 返回单题答案；单选填空替换选项，多选填空追加到选项后。
func questionAnswerValues(q ApprovalQuestion, selected []int, other string) []string {
	text := strings.TrimSpace(other)
	if questionShowsOther(q) && !q.AllowsMultiple && text != "" {
		return []string{text}
	}
	var res []string
	for _, idx := range selected {
		if idx >= 0 && idx < len(q.Choices) {
			res = append(res, q.Choices[idx].Label)
		}
	}
	if questionShowsOther(q) {
		if text != "" {
			res = append(res, text)
		}
	}
	return res
}

// questionAnswered 判断单题是否已作答（至少一个选项或非空填空）。
func questionAnswered(q ApprovalQuestion, selected []int, other string) bool {
	return len(questionAnswerValues(q, selected, other)) > 0
}

// unansweredQuestionCount 统计尚未作答的题数。
func unansweredQuestionCount(qs []ApprovalQuestion, selected [][]int, others []string) int {
	n := 0
	for i, q := range qs {
		if !questionAnswered(q, draftAt(selected, i), draftAt(others, i)) {
			n++
		}
	}
	return n
}

// buildQuestionAnswers 组装 requests.respond 的 answers：键为题目 ID，值为该题答案列表。
func buildQuestionAnswers(qs []ApprovalQuestion, selected [][]int, others []string) map[string][]string {
	answers := make(map[string][]string, len(qs))
	for i, q := range qs {
		if vals := questionAnswerValues(q, draftAt(selected, i), draftAt(others, i)); len(vals) > 0 {
			answers[q.ID] = vals
		}
	}
	return answers
}

// planDeclineAnswers 返回计划驳回的 answers：反馈非空时为 {"feedback": [反馈]}，否则为 nil。
func planDeclineAnswers(feedback string) map[string][]string {
	if t := strings.TrimSpace(feedback); t != "" {
		return map[string][]string{"feedback": {t}}
	}
	return nil
}

// draftAt 安全读取草稿切片的第 i 项，越界时返回零值。
func draftAt[T any](list []T, i int) T {
	var zero T
	if i < 0 || i >= len(list) {
		return zero
	}
	return list[i]
}

// pendingApprovalByID 返回仍待处理、且 RequestID 相同的审批卡片；卡片已被响应或移出列表时返回 false。
// 快捷键在同一帧内可能触发多次（如数字键批准后 Enter/Esc 也命中），借此避免对同一张卡片重复回调后端。
func pendingApprovalByID(s *chatState, requestID string) (Approval, bool) {
	if s == nil || requestID == "" {
		return Approval{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.approvals {
		if a.RequestID == requestID {
			return a, true
		}
	}
	return Approval{}, false
}

// questionDraftSignal observes a single request's draft. The draft stays under s.mu.
func (s *chatState) questionDraftSignal(draft *questionDraft) *ui.Signal[uint64] {
	s.mu.Lock()
	defer s.mu.Unlock()
	if draft.uiPub.sig == nil {
		draft.uiPub = newComparableSnapPub(draft.uiPub.seq)
	}
	return draft.uiPub.sig
}

func (s *chatState) invalidateQuestionDraft(draft *questionDraft) {
	s.mu.Lock()
	seq := draft.uiPub.nextLocked()
	hasSignal := draft.uiPub.sig != nil
	s.mu.Unlock()
	if hasSignal {
		draft.uiPub.post(s, seq, seq)
	}
	s.invalidate()
}

func (s *chatState) approvalResponding() bool {
	s.timelineSignal().Get()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.respondingApproval > 0
}

// renderApproval 渲染当前会话待处理的审批卡片，停靠在输入框正上方，宽度与输入框对齐。
func renderApproval(s *chatState) {
	if s == nil {
		return
	}

	c := ui.Current()
	s.bindUIContext(c)

	// 审批状态变动时同步防误触守护与自动推进定时器，并在无进行中响应时清空激活按钮 key。
	ui.Effect(func() {
		s.composerInputSignal().Get()
		s.timelineSignal().Get()
		now := approvalNow()
		s.mu.Lock()
		draft := s.draft
		approvals := slices.Clone(s.approvals)
		responding := s.respondingApproval > 0
		s.mu.Unlock()
		if len(approvals) == 0 {
			syncApprovalGuard(s, draft, nil, now)
			pruneQuestionAutoAdvance(s, nil)
			return
		}
		if !responding {
			setActiveApprovalKey(s, "")
		}
		syncApprovalGuard(s, draft, approvals, now)
		pruneQuestionAutoAdvance(s, approvals)
	})

	// snapshotTop 返回按下快捷键瞬间顶层审批与草稿/守卫状态。
	snapshotTop := func(now time.Time) (
		approvals []Approval,
		top Approval,
		responding, composerFocused, composerHasDraft, otherFocused bool,
		qDraft *questionDraft,
		pickerOpen, questionAllAnswered, questionHasNext bool,
		curQ ApprovalQuestion,
		curChoicesCount int,
		draftChangedAt, firstSeenAt time.Time,
	) {
		s.mu.Lock()
		draft := s.draft
		approvals = slices.Clone(s.approvals)
		responding = s.respondingApproval > 0
		composerFocused = s.composerFocused
		composerHasDraft = strings.TrimSpace(draft) != ""
		otherFocused = s.questionOtherFocused
		if len(approvals) > 0 && !responding {
			top = approvals[0]
			if top.Kind == ApprovalKindQuestion {
				qDraft = s.questionDraftFor(top)
				pickerOpen = qDraft.pickerOpen
				qs := top.Questions
				unanswered := unansweredQuestionCount(qs, qDraft.selected, qDraft.others)
				questionAllAnswered = unanswered == 0 && len(qs) > 0
				questionHasNext = qDraft != nil && len(qs) > 1 && qDraft.current < len(qs)-1
				qi := qDraft.current
				if qi >= 0 && qi < len(qs) {
					curQ = qs[qi]
					curChoicesCount = len(curQ.Choices)
				}
			}
		}
		s.mu.Unlock()
		if len(approvals) > 0 {
			draftChangedAt, firstSeenAt = syncApprovalGuard(s, draft, approvals, now)
		}
		return
	}

	hasApprovals := func() bool {
		s.timelineSignal().Get()
		s.mu.Lock()
		n := len(s.approvals)
		s.mu.Unlock()
		return n > 0
	}

	ui.Show(func() bool {
		draft := s.composerInputSignal().Get().draft
		return hasApprovals() && strings.TrimSpace(draft) == ""
	}, func() {
		// 数字键 1~9（仅对最上面一张卡片且非提问浮层展开时生效）
		for k := ui.Key1; k <= ui.Key9; k++ {
			key := k
			ui.Shortcut(0, key, func() {
				now := approvalNow()
				approvals, top, responding, composerFocused, composerHasDraft, otherFocused, qDraft, pickerOpen, questionAllAnswered, questionHasNext, curQ, curChoicesCount, draftChangedAt, firstSeenAt := snapshotTop(now)
				if len(approvals) == 0 || responding || pickerOpen || shouldHoldApprovalShortcut(top, key, composerFocused, now, draftChangedAt, firstSeenAt) {
					return
				}
				action := approvalShortcutAction(top, key, 0, responding, composerFocused, composerHasDraft, otherFocused, questionAllAnswered, questionHasNext, curChoicesCount)
				switch action.Kind {
				case ApprovalActionSelectChoice:
					s.mu.Lock()
					qi := qDraft.current
					if qi < len(qDraft.selected) {
						qDraft.selected[qi] = toggleQuestionChoice(curQ, qDraft.selected[qi], action.Index)
						if !curQ.AllowsMultiple {
							qDraft.others[qi] = ""
						}
					}
					s.mu.Unlock()
					if !curQ.AllowsMultiple {
						scheduleQuestionAutoAdvance(s, top, qi)
					} else {
						cancelQuestionAutoAdvance(s, top.RequestID)
					}
					s.invalidateQuestionDraft(qDraft)
				case ApprovalActionOption:
					if action.OptionID != "" {
						if target, ok := pendingApprovalByID(s, top.RequestID); ok {
							setActiveApprovalKey(s, "approval-opt-"+target.RequestID+"-"+action.OptionID)
							s.respondApproval(target, action.OptionID)
						}
					}
				}
			})
		}
	})

	// Enter 键
	ui.Shortcut(0, ui.KeyEnter, func() {
		now := approvalNow()
		approvals, top, responding, composerFocused, composerHasDraft, otherFocused, qDraft, pickerOpen, questionAllAnswered, questionHasNext, _, curChoicesCount, draftChangedAt, firstSeenAt := snapshotTop(now)
		if len(approvals) == 0 || responding || top.Kind == ApprovalKindPlan || pickerOpen || shouldHoldApprovalShortcut(top, ui.KeyEnter, composerFocused, now, draftChangedAt, firstSeenAt) {
			return
		}
		action := approvalShortcutAction(top, ui.KeyEnter, 0, responding, composerFocused, composerHasDraft, otherFocused, questionAllAnswered, questionHasNext, curChoicesCount)
		switch action.Kind {
		case ApprovalActionNext:
			cancelQuestionAutoAdvance(s, top.RequestID)
			s.mu.Lock()
			if qDraft != nil && qDraft.current < len(top.Questions)-1 {
				qDraft.current++
			}
			s.mu.Unlock()
			s.invalidateQuestionDraft(qDraft)
		case ApprovalActionSubmit:
			cancelQuestionAutoAdvance(s, top.RequestID)
			s.mu.Lock()
			answers := buildQuestionAnswers(top.Questions, qDraft.selected, qDraft.others)
			s.mu.Unlock()
			setActiveApprovalKey(s, "question-submit-"+top.RequestID)
			s.respondAnswers(top, "", answers, false)
		case ApprovalActionApprove:
			if action.OptionID != "" {
				if target, ok := pendingApprovalByID(s, top.RequestID); ok {
					setActiveApprovalKey(s, "approval-opt-"+target.RequestID+"-"+action.OptionID)
					s.respondApproval(target, action.OptionID)
				}
			}
		}
	})

	// Esc 键
	ui.Shortcut(0, ui.KeyEscape, func() {
		now := approvalNow()
		approvals, top, responding, composerFocused, composerHasDraft, otherFocused, _, pickerOpen, questionAllAnswered, questionHasNext, _, curChoicesCount, _, _ := snapshotTop(now)
		if len(approvals) == 0 || responding || pickerOpen {
			return
		}
		action := approvalShortcutAction(top, ui.KeyEscape, 0, responding, composerFocused, composerHasDraft, otherFocused, questionAllAnswered, questionHasNext, curChoicesCount)
		if action.Kind != ApprovalActionDecline {
			return
		}
		if top.Kind == ApprovalKindQuestion {
			cancelQuestionAutoAdvance(s, top.RequestID)
			setActiveApprovalKey(s, "question-skip-"+top.RequestID)
			s.respondAnswers(top, "", nil, true)
		} else if top.Kind == ApprovalKindPlan {
			setActiveApprovalKey(s, "plan-decline-"+top.RequestID)
			s.declinePlanDraft(top, false)
		} else if action.OptionID != "" {
			if target, ok := pendingApprovalByID(s, top.RequestID); ok {
				setActiveApprovalKey(s, "approval-opt-"+target.RequestID+"-"+action.OptionID)
				s.respondApproval(target, action.OptionID)
			}
		}
	})

	// ⌘Return 批准第一个可批准的审批；不满足 cmdReturnApprovalTarget 时不注册，把按键留给 composer。
	ui.Show(func() bool {
		s.timelineSignal().Get()
		s.composerCompletionSignal().Get()
		s.mu.Lock()
		approvals := s.approvals
		responding := s.respondingApproval > 0
		composerFocused := s.composerFocused
		s.mu.Unlock()
		_, ok := cmdReturnApprovalTarget(approvals, responding, composerFocused)
		return ok
	}, func() {
		ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
			s.mu.Lock()
			approvals := slices.Clone(s.approvals)
			responding := s.respondingApproval > 0
			composerFocused := s.composerFocused
			s.mu.Unlock()
			target, ok := cmdReturnApprovalTarget(approvals, responding, composerFocused)
			if !ok {
				return
			}
			if optID := findApprovalOption(target, "approve"); optID != "" {
				if target.Kind == ApprovalKindPlan {
					setActiveApprovalKey(s, "plan-approve-"+target.RequestID)
				} else {
					setActiveApprovalKey(s, "approval-opt-"+target.RequestID+"-"+optID)
				}
				s.respondApproval(target, optID)
			}
		})
	})

	ui.Show(hasApprovals, func() {
		isResponding := func() bool {
			return s.approvalResponding()
		}
		currentBatch := func() []Approval {
			s.timelineSignal().Get()
			s.mu.Lock()
			approvals := slices.Clone(s.approvals)
			s.mu.Unlock()
			return batchApprovals(approvals)
		}

		ui.Row().Key("approval-container").Style(style.Justify(style.Center), style.Padding(0, Space6, Space3, Space6)).PassThrough(true).Children(func() {
			ui.Column().Key("approval-stack").
				Style(style.Grow(1), style.MaxWidth(composerDockMaxWidth), style.Gap(Space4), motionListItem()).
				PassThrough(true).
				Children(func() {
					ui.Show(func() bool { return len(currentBatch()) >= 2 }, func() {
						ui.Row().Key("approval-batch-row").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).Children(func() {
							ui.Text(func() string {
								return locale.T("tlApprovalPendingCount", "count", len(currentBatch()))
							}).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontWeight(style.Bold), style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
							}))
							ui.Spacer()
							ui.Row().Key("approval-batch-actions").Style(style.Wrap(true), style.Gap(Space3), style.Align(style.Center)).Children(func() {
								allowKey := "approval-batch-allow"
								allowLoading := func() bool { return isResponding() && activeApprovalKey(s) == allowKey }
								Button(ButtonOpts{
									Key:      allowKey,
									Text:     locale.T("tlApprovalAllowAll"),
									Variant:  ButtonPrimary,
									Size:     ControlSM,
									Loading:  allowLoading,
									Disabled: func() bool { return isResponding() && !allowLoading() },
									Tooltip:  locale.T("tlApprovalAllowAll"),
									OnClick: func() {
										setActiveApprovalKey(s, allowKey)
										s.mu.Lock()
										batch := batchApprovals(slices.Clone(s.approvals))
										s.mu.Unlock()
										for _, appr := range batch {
											if optID := findApprovalOption(appr, "approve"); optID != "" {
												s.respondApproval(appr, optID)
											}
										}
									},
								})

								declineKey := "approval-batch-decline"
								declineLoading := func() bool { return isResponding() && activeApprovalKey(s) == declineKey }
								Button(ButtonOpts{
									Key:      declineKey,
									Text:     locale.T("tlApprovalDeclineAll"),
									Variant:  ButtonSecondary,
									Size:     ControlSM,
									Loading:  declineLoading,
									Disabled: func() bool { return isResponding() && !declineLoading() },
									Tooltip:  locale.T("tlApprovalDeclineAll"),
									OnClick: func() {
										setActiveApprovalKey(s, declineKey)
										s.mu.Lock()
										batch := batchApprovals(slices.Clone(s.approvals))
										s.mu.Unlock()
										for _, appr := range batch {
											if optID := findApprovalOption(appr, "decline"); optID != "" {
												s.respondApproval(appr, optID)
											}
										}
									},
								})
							})
						})
					})

					// 传 RequestID 字符串切片：string 可比较，状态字段变化时不会整卡销毁重建（保留输入焦点）。
					ui.For(func() []string {
						s.timelineSignal().Get()
						s.mu.Lock()
						ids := make([]string, len(s.approvals))
						for i, a := range s.approvals {
							ids[i] = a.RequestID
						}
						s.mu.Unlock()
						return ids
					}, func(id string) string { return id }, func(reqID string) {
						renderApprovalCard(s, reqID)
					})
				})
		})
	})
}

// renderApprovalCard 按审批类型分发渲染单张审批请求卡片。
func renderApprovalCard(s *chatState, reqID string) {
	approval, ok := pendingApprovalByID(s, reqID)
	if !ok {
		return
	}
	id := approval.RequestID
	switch approval.Kind {
	case ApprovalKindQuestion:
		renderQuestionCard(s, approval)
	case ApprovalKindPlan:
		renderPlanCard(s, approval, false)
	case ApprovalKindCommand:
		renderTypedApprovalCard(s, approval, IconTerminal(), func() {
			ui.Column().Key("approval-command-" + id).Children(func() {
				renderApprovalCode("approval-detail-"+id, approval.Detail)
			})
		})
	case ApprovalKindFileChange:
		renderTypedApprovalCard(s, approval, IconSquarePen(), func() {
			// 路径取自 Title，等宽显示
			if approval.Title != "" {
				ui.Row().Key("approval-path-" + id).Style(style.Width(style.Fill)).Children(func() {
					ui.Text(approval.Title).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Font("monospace"), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
					})).Selectable()
				})
			}
			if approval.Diff != "" {
				diffData := []byte(approval.Diff)
				if !bytes.Contains(diffData, []byte("diff --git ")) {
					diffData = append([]byte("diff --git a/file b/file\n"), diffData...)
				}
				files, err := git.ParseUnifiedDiff(diffData)
				if err == nil && len(files) > 0 {
					ui.ScrollView().Key("approval-diff-scroll-" + id).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Width(style.Fill), style.MaxHeight(180), style.Radius(RadiusMD),
								style.Background(ThemeHover()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
								style.Padding(Space3, Space3),
							)
						})).
						Selectable().
						Children(func() {
							ui.Column().Key("approval-diff-list-"+id).
								Style(style.Width(style.Fill), style.Gap(Space3)).
								Selectable().
								Children(func() {
									for idx, file := range files {
										renderInlineToolDiffFile(s, "approval-"+id, idx, file)
									}
								})
						})
					return
				}
			}
			renderApprovalCode("approval-detail-"+id, approval.Detail)
		})
	case ApprovalKindTool, ApprovalKindPermissions:
		renderTypedApprovalCard(s, approval, IconWrench(), func() {
			ui.Column().Key("approval-tool-" + id).Children(func() {
				renderApprovalCode("approval-detail-"+id, approval.Detail)
			})
		})
	case ApprovalKindCommit:
		renderTypedApprovalCard(s, approval, IconGitBranch(), func() {
			ui.Row().Key("approval-commit-prompt-" + id).Children(func() {
				ui.Text(locale.T("tlApprovalCommitPrompt")).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
				})).Selectable()
			})
			ui.Column().Key("approval-commit-" + id).Children(func() {
				renderApprovalCode("approval-detail-"+id, approval.Detail)
			})
		})
	default:
		renderLegacyApprovalCard(s, approval)
	}
}

// renderApprovalCode 渲染等宽只读代码框，最多显示 8 行，超长截断并支持滚动；text 为空时不渲染。
func renderApprovalCode(key, text string) {
	if text == "" {
		return
	}
	detail := ui.NewSignal(text)
	lineH := uiFont(TypeFootnote) * 1.3
	ui.TextArea(detail).
		ReadOnly(true).
		Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Font("monospace"), style.FontSize(uiFont(TypeFootnote)), style.LineHeight(1.3),
				style.MinHeight(lineH+2*Space3), style.MaxHeight(lineH*8+2*Space3),
				style.Padding(Space3, Space3), style.Radius(RadiusMD),
				style.Background(ThemeHover()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()),
			)
		}))
}

func approvalReasonText(a Approval) string {
	switch a.Reason {
	case "credential", "controlPlane":
		return ""
	default:
		return strings.TrimSpace(a.Reason)
	}
}

// approvalDeliveryNotice 拼出“上次答复未送达”提示；没有送达错误时返回空串。
func approvalDeliveryNotice(deliveryError string) string {
	reason := strings.TrimSpace(deliveryError)
	if reason == "" {
		return ""
	}
	return locale.T("tlApprovalDeliveryFailed", "reason", reason)
}

// approvalAuxText 把审批原因与“上次答复未送达”提示合并成一条 Banner 文案。
func approvalAuxText(approval Approval) string {
	parts := make([]string, 0, 2)
	if reason := approvalReasonText(approval); reason != "" {
		parts = append(parts, reason)
	}
	if notice := approvalDeliveryNotice(approval.DeliveryError); notice != "" {
		parts = append(parts, notice)
	}
	return strings.Join(parts, " · ")
}

// approvalBannerTone 在存在未送达错误时返回危险色调，其余原因说明保留警告色调。
func approvalBannerTone(approval Approval) Tone {
	if approvalDeliveryNotice(approval.DeliveryError) != "" {
		return ToneDanger
	}
	return ToneWarning
}

func renderLiveApprovalAuxBanner(s *chatState, fallback Approval) {
	renderLiveApprovalBanner(s, fallback, approvalAuxText, approvalBannerTone)
}

func renderLiveApprovalBanner(s *chatState, fallback Approval, text func(Approval) string, tone func(Approval) Tone) {
	type bannerView struct {
		text string
		tone Tone
	}
	view := ui.NewMemo(func() bannerView {
		cur := fallback
		if s != nil {
			s.timelineSignal().Get()
			if live, ok := pendingApprovalByID(s, fallback.RequestID); ok {
				cur = live
			}
		}
		return bannerView{text(cur), tone(cur)}
	})
	ui.Show(func() bool { return view.Get().text != "" }, func() {
		ui.Column().Key("approval-banner-" + fallback.RequestID).Style(style.Width(style.Fill)).Children(func() {
			ui.Dynamic(func() {
				v := view.Get()
				Banner(BannerProps{Tone: v.tone, Text: v.text})
			})
		})
	})
}

// approvalCardFrame 渲染审批卡的统一外壳：SurfaceCard 底色加左侧 2px 语义色条。
// 卡片需要左侧色条，因此这里用同一套令牌自绘。
func approvalCardFrame(key string, accent func() style.Color, body func()) {
	ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Overflow(style.Clip), style.Align(style.Stretch), style.Radius(RadiusLG), style.Background(ThemeSurfaceCard()), style.Gap(Space3))
		})).
		Children(func() {
			ui.Box().Key(key + "-accent").Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(Space0), style.AlignSelf(style.Stretch), style.Background(accent()))
			}))
			ui.Column().Key(key+"-content").Style(style.Grow(1), style.MinWidth(0), style.Gap(Space3), style.Padding(Space5)).Children(body)
		})
}

// renderTypedApprovalCard 渲染命令、文件修改、工具、权限与提交类审批卡片：图标标题、正文、原因与右下角操作按钮。
func renderTypedApprovalCard(s *chatState, approval Approval, icon *ui.SVG, body func()) {
	label, tone, highRisk := approvalRiskBadge(approval)
	accentColor := func() style.Color {
		if highRisk {
			return ThemeDanger()
		}
		return ThemeWarning()
	}

	approvalCardFrame("approval-"+approval.RequestID, accentColor, func() {
		ui.Row().Key("approval-header-"+approval.RequestID).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
			ui.Icon(icon).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconMD), style.Height(IconMD), style.TextColor(accentColor()), style.NoShrink(true))
			}))
			ui.Text(approvalCardTitle(approval)).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontWeight(style.Bold), style.FontSize(uiFont(TypeProse)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
			})).Selectable()
			if label != "" {
				Badge("approval-risk-"+approval.RequestID, label, tone).Style(style.NoShrink(true))
			}
		})
		body()
		renderLiveApprovalAuxBanner(s, approval)
		renderApprovalOptions(s, approval)
	})
}

// renderApprovalOptions 渲染底部操作按钮栏：右对齐并在窄窗下自动换行，批准按钮为主样式。
func renderApprovalOptions(s *chatState, approval Approval) {
	isResponding := func() bool {
		if s == nil {
			return false
		}
		return s.approvalResponding()
	}
	ui.Row().Key("approval-options-"+approval.RequestID).Style(style.Width(style.Fill), style.Wrap(true), style.Justify(style.End), style.Gap(Space3), style.Align(style.Center)).Children(func() {
		for idx, opt := range approval.Options {
			optID := opt.ID
			shortcutHint := ""
			if idx < 9 {
				shortcutHint = fmt.Sprintf("%d", idx+1)
			}
			primary := opt.Role == "approve"
			var tooltip string
			switch opt.Role {
			case "approve":
				tooltip = locale.T("tlApprovalApproveTooltip", "cmdReturn", shortcutDisplay("⌘↩"), "returnKey", shortcutDisplay("↩"))
				if shortcutHint != "" {
					tooltip = locale.T("tlApprovalApproveTooltipHint", "cmdReturn", shortcutDisplay("⌘↩"), "returnKey", shortcutDisplay("↩"), "hint", shortcutHint)
				}
			case "decline":
				tooltip = fmt.Sprintf("%s (Esc)", opt.Title)
				if shortcutHint != "" {
					tooltip = fmt.Sprintf("%s (Esc / %s)", opt.Title, shortcutHint)
				}
			default:
				tooltip = opt.Title
				if shortcutHint != "" {
					tooltip = fmt.Sprintf("%s (%s)", opt.Title, shortcutHint)
				}
			}
			btnKey := "approval-opt-" + approval.RequestID + "-" + optID
			renderApprovalOptionButton(
				btnKey, approval.RequestID, optID, opt.Title, tooltip, shortcutHint, primary,
				isResponding,
				func() bool { return isResponding() && activeApprovalKey(s) == btnKey },
				func() {
					setActiveApprovalKey(s, btnKey)
					s.respondApproval(approval, optID)
				},
			)
		}
	})
}

// renderApprovalOptionButton 渲染带数字快捷键角标的审批选项按钮，统一焦点环、禁用色与加载态。
func renderApprovalOptionButton(key, reqID, optID, title, tooltip, shortcutHint string, primary bool, disabled, loading func() bool, onClick func()) {
	variant := ButtonSecondary
	if primary {
		variant = ButtonPrimary
	}
	fg := func() style.Color {
		if isOn(disabled) && !isOn(loading) {
			return ThemeTertiaryText()
		}
		if primary {
			return ThemeOnAccent()
		}
		return ThemePrimaryText()
	}
	wrapDisabledTooltip := disabled != nil && tooltip != ""
	buildBtn := func() ui.Element {
		winActive := ui.Current().WindowActive()
		btn := ui.ButtonBase().
			Label(title).
			Disabled(disabled).
			Style(style.Dynamic(func() style.Attr {
				off := isOn(disabled)
				colors := buttonColors{
					accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed(),
					tertiary: ThemeTertiaryText(), overlaySelected: ThemeOverlaySelected(),
					overlayHover: ThemeOverlayHover(), overlayPressed: ThemeOverlayPressed(), danger: ThemeDanger(),
				}
				win := winActive.Get()
				st := style.Of(
					style.Height(ControlSM),
					style.Padding(0, Space3),
					style.Radius(RadiusSM),
					style.Gap(Space2),
					style.Background(buttonBackground(variant, false, win, 0, 0, colors)),
				)
				if variant == ButtonSecondary {
					st = style.Of(st, style.BorderWidth(1), style.BorderColor(ThemeBorder()))
				}
				still := reduceMotion()
				if !still {
					st = style.Of(st, motionStyle(buttonMotionStyle))
					st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
				}
				if !off {
					pressedBg := style.Background(buttonBackground(variant, false, win, 1, 1, colors))
					st = style.Of(st, style.Hover(style.Background(buttonBackground(variant, false, win, 1, 0, colors))))
					if !still {
						st = style.Of(st, style.Pressed(pressedBg, style.Scale(buttonPressScale)))
					} else {
						st = style.Of(st, style.Pressed(pressedBg))
					}
				}
				return st
			}))
		if wrapDisabledTooltip {
			btn.Description(func() string {
				if isOn(disabled) {
					return tooltip
				}
				return ""
			})
		} else if tooltip != "" {
			btn.Tooltip(tooltip)
		}
		if onClick != nil {
			btn.OnClick(func() {
				if !isOn(disabled) {
					onClick()
				}
			})
		}
		focusRing(btn)
		btn.Children(func() {
			ui.Row().Key("approval-opt-row-"+reqID+"-"+optID).Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
				if loading != nil {
					ui.Show(loading, func() {
						ui.Dynamic(func() { LoadingIndicator(nil, "", IconSM, fg()) })
					})
				}
				ui.Text(title).Style(style.Dynamic(func() style.Attr {
					st := style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(fg()))
					if primary {
						st = style.Of(st, style.FontWeight(style.Bold))
					}
					return st
				}))
				if shortcutHint != "" {
					if primary {
						accentKeyBadge("approval-opt-badge-"+reqID+"-"+optID, shortcutHint)
					} else {
						Kbd("approval-opt-badge-"+reqID+"-"+optID, shortcutHint)
					}
				}
			})
		})
		return btn
	}
	if !wrapDisabledTooltip {
		buildBtn().Key(key)
		return
	}
	ui.Box().Key(key).Style(style.NoShrink(true)).Tooltip(tooltip).Children(func() {
		buildBtn()
	})
}

// accentKeyBadge 在实心强调色按钮上画键帽。Kbd 只有浅色底，这里在它外面包一层
// 半透明白底，保证键帽在强调色上仍有清晰边界；通用样式仍由 Kbd 负责。
func accentKeyBadge(key, text string) ui.Element {
	return ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(ThemeOnAccent().Alpha(0.18)))
		})).
		Children(func() {
			Kbd(key+"-cap", text)
		})
}

// renderLegacyApprovalCard 渲染 Kind 为空或未知的审批卡片。
func renderLegacyApprovalCard(s *chatState, approval Approval) {
	approvalCardFrame("approval-"+approval.RequestID, ThemeWarning, func() {
		// 头部：警告图标加标题/工具名
		ui.Row().Key("approval-header-"+approval.RequestID).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
			ui.Icon(IconOctagonAlert()).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemeWarning()), style.NoShrink(true))
			}))
			ui.Text(approval.Title).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontWeight(style.Bold), style.FontSize(uiFont(TypeProse)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
			})).Selectable()
		})

		// Detail：等宽代码框，最多显示 8 行，超长截断并支持滚动
		renderApprovalCode("approval-detail-"+approval.RequestID, approval.Detail)
		renderLiveApprovalAuxBanner(s, approval)
		renderApprovalOptions(s, approval)
	})
}

// renderApprovalButton 渲染卡片内操作按钮（供跨文件调用复用 Button 统一样式与焦点环）。
func renderApprovalButton(key, label, tooltip string, primary, disabled bool, onClick func()) {
	variant := ButtonSecondary
	if primary {
		variant = ButtonPrimary
	}
	var disabledFn func() bool
	if disabled {
		disabledFn = func() bool { return true }
	}
	Button(ButtonOpts{
		Key:      key,
		Text:     label,
		Variant:  variant,
		Size:     ControlSM,
		Disabled: disabledFn,
		Tooltip:  tooltip,
		OnClick:  onClick,
	})
}

// renderPlanCopyButton 渲染计划复制按钮。
func renderPlanCopyButton(key, planText string) {
	CopyButton(CopyButtonProps{Key: key, Label: locale.T("commonCopy"), Tooltip: locale.T("commonCopy"), Text: locale.T("commonCopy"), Value: func() string { return planText }})
}

// renderPlanCard 只提供裁决操作，正文在时间线中阅读。
func renderPlanCard(s *chatState, approval Approval, responding bool) {
	id := approval.RequestID
	title := planTitle(approval.Detail)
	declineKey := "plan-decline-" + id
	approveKey := "plan-approve-" + id
	isResponding := func() bool {
		if responding {
			return true
		}
		if s == nil {
			return false
		}
		return s.approvalResponding()
	}
	declineLoading := func() bool { return isResponding() && activeApprovalKey(s) == declineKey }
	approveLoading := func() bool { return isResponding() && activeApprovalKey(s) == approveKey }
	ui.Column().Key("approval-" + id).Style(style.Dynamic(func() style.Attr {
		return style.Of(
			style.Width(style.Fill), style.Radius(RadiusLG), style.Background(ThemeSurface()),
			style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()), style.Padding(Space3), style.Gap(Space2),
		)
	})).Children(func() {
		ui.Row().Key("plan-row-"+id).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
			ui.Icon(IconClipboardList()).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemeAccent()), style.NoShrink(true))
			}))
			ui.Text(title).Key("plan-title-" + id).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontWeight(style.Bold), style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.MaxLines(1), style.Ellipsis("…"), style.MinWidth(0))
			})).TooltipTruncated()
			ui.Spacer()
			Button(ButtonOpts{
				Key:      declineKey,
				Text:     locale.T("tlApprovalReject"),
				Variant:  ButtonSecondary,
				Size:     ControlSM,
				Loading:  declineLoading,
				Disabled: func() bool { return isResponding() && !declineLoading() },
				Tooltip:  locale.T("tlApprovalRejectTooltip"),
				OnClick: func() {
					setActiveApprovalKey(s, declineKey)
					s.declinePlanDraft(approval, false)
				},
			})
			Button(ButtonOpts{
				Key:      approveKey,
				Text:     locale.T("tlApprovalApprovePlan"),
				Variant:  ButtonPrimary,
				Size:     ControlSM,
				Loading:  approveLoading,
				Disabled: func() bool { return isResponding() && !approveLoading() },
				Tooltip:  locale.T("tlApprovalApprovePlanTooltip", "shortcut", shortcutDisplay("⌘↩")),
				OnClick: func() {
					if optID := findApprovalOption(approval, "approve"); optID != "" {
						setActiveApprovalKey(s, approveKey)
						s.respondApproval(approval, optID)
					}
				},
			})
		})
		renderLiveApprovalBanner(s, approval, func(a Approval) string {
			return approvalDeliveryNotice(a.DeliveryError)
		}, func(Approval) Tone { return ToneDanger })
	})
}

// 提问卡片（设计稿 A 版）的版式常量。
const (
	questionRowHeight      = ControlLG // 选项行高
	questionSlotSize       = IconMD    // 左侧序号位
	questionListMaxRows    = 7         // 选项列表最多显示的行数，超出后滚动
	questionPromptMaxLines = 6         // 题目最多显示的行数，超出后在题目区内滚动
	questionDetailMaxLines = 3         // 选项说明最多显示的行数，超出省略
	questionTextLineHeight = float32(1.4)
	// 任一选项说明超过该字数时，整题改用「标题一行、说明叠在下面」的版式；否则说明排在标题右侧同一行。
	questionStackedDetailRunes = 28
)

// questionStep 把开关状态换成动画目标值（0 或 1）；目标值只随状态变化，静止时动画不再续帧。
func questionStep(on bool) float32 {
	if on {
		return 1
	}
	return 0
}

func questionAnim(d time.Duration) ui.Animation {
	return ui.Animation{Duration: animateDuration(d), Ease: EaseOut}
}

// questionChoiceA11yLabel 拼出选项行的无障碍名称：标题、推荐标记与说明全文（行内的说明会被省略，读屏用户仍能拿到全文）。
func questionChoiceA11yLabel(title, detail string, recommended bool) string {
	parts := []string{title}
	if recommended {
		parts = append(parts, locale.T("tlApprovalRecommended"))
	}
	if detail != "" {
		parts = append(parts, detail)
	}
	return strings.Join(parts, locale.T("tlApprovalA11ySep"))
}

// renderQuestionCard 渲染提问卡片（设计稿 A 版紧凑列表）：题目与进度、选项列表，底栏为补充要求、跳过与提交。
func renderQuestionCard(s *chatState, approval Approval) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	id := approval.RequestID
	qs := approval.Questions
	s.mu.Lock()
	draft := s.questionDraftFor(approval)
	if draft.current >= len(qs) {
		draft.current = len(qs) - 1
	}
	if draft.current < 0 {
		draft.current = 0
	}
	s.mu.Unlock()

	currentSig := ui.NewMemo(func() int {
		s.questionDraftSignal(draft).Get()
		s.mu.Lock()
		cur := draft.current
		if cur >= len(qs) {
			cur = len(qs) - 1
		}
		if cur < 0 {
			cur = 0
		}
		s.mu.Unlock()
		return cur
	})

	isResponding := func() bool {
		return s.approvalResponding()
	}
	curUnanswered := func() int {
		s.questionDraftSignal(draft).Get()
		s.mu.Lock()
		n := unansweredQuestionCount(qs, draft.selected, draft.others)
		s.mu.Unlock()
		return n
	}

	ui.Column().Key("approval-" + id).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(style.Radius(RadiusLG), style.Background(ThemeSurfaceCard()), style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()))
		})).
		Children(func() {
			if len(qs) == 0 && approval.Detail != "" {
				ui.Row().Key("question-detail-"+id).Style(style.Width(style.Fill), style.Padding(Space4, Space5, Space2, Space5)).Children(func() {
					ui.Text(approval.Detail).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.MinWidth(0), style.Grow(1))
					})).Selectable()
				})
			}
			// 仅随题号信号重建题目体：同题内选中选项或输入框打字不重建，避免丢失焦点。
			ui.Dynamic(func() {
				qi := currentSig.Get()
				if len(qs) > 0 && qi >= 0 && qi < len(qs) {
					renderQuestionBody(s, approval, draft, qi, isResponding)
				}
			})
			renderLiveApprovalAuxBanner(s, approval)
			ui.Box().Key("question-divider-" + id).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeHairline()))
			}))

			skipKey := "question-skip-" + id
			skipLoading := func() bool { return isResponding() && activeApprovalKey(s) == skipKey }
			submitKey := "question-submit-" + id
			submitLoading := func() bool { return isResponding() && activeApprovalKey(s) == submitKey }

			ui.Row().Key("question-actions-"+id).Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space3), style.Align(style.Center), style.Padding(Space3, Space4)).Children(func() {
				ui.Show(func() bool {
					qi := currentSig.Get()
					return len(qs) > 0 && qi >= 0 && qi < len(qs) && !questionShowsOther(qs[qi])
				}, func() {
					Button(ButtonOpts{
						Key:      "question-custom-note-" + id,
						Text:     locale.T("tlApprovalAddNote"),
						Variant:  ButtonGhost,
						Size:     ControlMD,
						Disabled: isResponding,
						Tooltip:  locale.T("tlApprovalAddNoteTooltip"),
						OnClick: func() {
							cancelQuestionAutoAdvance(s, id)
							if s != nil {
								s.mu.Lock()
								s.composerFocusRequest = true
								s.mu.Unlock()
								s.publishComposerExternal()
								s.invalidate()
							}
						},
					})
				})
				ui.Spacer()
				Button(ButtonOpts{
					Key:      skipKey,
					Text:     locale.T("tlApprovalSkip"),
					Variant:  ButtonGhost,
					Size:     ControlMD,
					Loading:  skipLoading,
					Disabled: func() bool { return isResponding() && !skipLoading() },
					Tooltip:  locale.T("tlApprovalSkipTooltip"),
					OnClick: func() {
						cancelQuestionAutoAdvance(s, id)
						setActiveApprovalKey(s, skipKey)
						s.respondAnswers(approval, "", nil, true)
					},
				})
				ui.Show(func() bool {
					qi := currentSig.Get()
					return len(qs) > 1 && qi < len(qs)-1
				}, func() {
					Button(ButtonOpts{
						Key:      "question-next-" + id,
						Text:     locale.T("tlApprovalNextQuestion"),
						Variant:  ButtonPrimary,
						Size:     ControlMD,
						Disabled: isResponding,
						Tooltip:  locale.T("tlApprovalNextQuestionTooltip"),
						OnClick: func() {
							cancelQuestionAutoAdvance(s, id)
							s.mu.Lock()
							if draft.current < len(qs)-1 {
								draft.current++
							}
							draft.pickerOpen = false
							s.mu.Unlock()
							s.invalidateQuestionDraft(draft)
						},
					})
				}, func() {
					allAnswered := ui.NewMemo(func() bool { return curUnanswered() == 0 })
					ui.Dynamic(func() {
						submitTooltip := locale.T("tlApprovalSubmitAnswers")
						if allAnswered.Get() && len(qs) > 0 {
							submitTooltip = locale.T("tlApprovalSubmitAnswersShortcut")
						}
						Button(ButtonOpts{
							Key:      submitKey,
							Text:     locale.T("tlApprovalSubmit"),
							Variant:  ButtonPrimary,
							Size:     ControlMD,
							Loading:  submitLoading,
							Disabled: func() bool { return (isResponding() && !submitLoading()) || curUnanswered() > 0 || len(qs) == 0 },
							Tooltip:  submitTooltip,
							OnClick: func() {
								cancelQuestionAutoAdvance(s, id)
								s.mu.Lock()
								answers := buildQuestionAnswers(qs, draft.selected, draft.others)
								draft.pickerOpen = false
								s.mu.Unlock()
								s.invalidateQuestionDraft(draft)
								setActiveApprovalKey(s, submitKey)
								s.respondAnswers(approval, "", answers, false)
							},
						})
					})
				})
			})
		})
}

// renderQuestionBody 渲染当前题目：题目与题号触发器、选项列表和填空行。换题时整块淡入。
func renderQuestionBody(s *chatState, approval Approval, draft *questionDraft, qi int, responding func() bool) {
	id := approval.RequestID
	qs := approval.Questions
	q := qs[qi]

	stacked := false
	for _, choice := range q.Choices {
		if len([]rune(strings.TrimSpace(choice.Detail))) > questionStackedDetailRunes {
			stacked = true
			break
		}
	}

	enter := motionEnter(0)
	body := ui.Column().Key(fmt.Sprintf("question-body-%s-%d", id, qi)).Style(style.Dynamic(func() style.Attr {
		return style.Of(style.Width(style.Fill), style.Opacity(enter.Get()))
	}))
	body.Children(func() {
		renderQuestionHead(s, approval, draft, qi, responding)

		listMaxHeight := questionRowHeight*questionListMaxRows + Space4
		ui.ScrollView().Key(fmt.Sprintf("question-list-scroll-%s-%d", id, qi)).Style(style.Width(style.Fill), style.MaxHeight(listMaxHeight)).Children(func() {
			list := ui.Column().Key(fmt.Sprintf("question-list-%s-%d", id, qi)).
				Style(style.Width(style.Fill), style.Padding(Space1, Space2, Space3, Space2)).
				Role(ui.RoleListBox).
				FocusGroup(ui.Vertical)
			if q.AllowsMultiple {
				list.Multiselectable(true)
			}
			list.Children(func() {
				for ci := range q.Choices {
					choiceIdx := ci
					isSel := func() bool {
						s.questionDraftSignal(draft).Get()
						s.mu.Lock()
						sel := slices.Contains(draftAt(draft.selected, qi), choiceIdx)
						s.mu.Unlock()
						return sel
					}
					renderQuestionChoice(s, approval, draft, qi, choiceIdx, isSel, stacked, responding)
				}
				if questionShowsOther(q) && qi < len(draft.others) {
					renderQuestionOtherRow(s, approval, draft, qi, responding)
				} else {
					s.mu.Lock()
					s.questionOtherFocused = false
					s.mu.Unlock()
				}
			})
		})
	})
}

// renderQuestionHead 渲染题目（Prompt，为空时用 Header）与多题时右侧的题号触发器；题目超过 6 行在题目区内滚动。
func renderQuestionHead(s *chatState, approval Approval, draft *questionDraft, qi int, responding func() bool) {
	id := approval.RequestID
	qs := approval.Questions
	q := qs[qi]
	title := strings.TrimSpace(q.Prompt)
	if title == "" {
		title = strings.TrimSpace(q.Header)
	}
	lineHeight := uiFont(TypeProse) * questionTextLineHeight
	// 顶对齐：题目多行时触发器贴在右上，与题目首行对齐。
	ui.Row().Key(fmt.Sprintf("question-head-%s-%d", id, qi)).Style(style.Width(style.Fill), style.Align(style.Start), style.Gap(Space4), style.Padding(Space4, Space5, Space2, Space5)).Children(func() {
		if title != "" {
			ui.ScrollView().Key(fmt.Sprintf("question-title-scroll-%s-%d", id, qi)).Style(style.Grow(1), style.MinWidth(0), style.MaxHeight(lineHeight*questionPromptMaxLines)).Children(func() {
				ui.Column().Key(fmt.Sprintf("question-title-%s-%d", id, qi)).Style(style.Width(style.Fill)).Children(func() {
					ui.Text(title).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontWeight(style.Bold), style.FontSize(uiFont(TypeProse)), style.LineHeight(questionTextLineHeight), style.TextColor(ThemePrimaryText()))
					})).Selectable()
				})
			})
		} else {
			ui.Spacer()
		}
		if len(qs) > 1 {
			renderQuestionProgress(s, approval, draft, qi, responding)
		}
	})
}

// 题号浮层（设计稿 C 版）：每行最多 6 格，超过 6 行滚动；格子里的题目最多取 24 个字。
const (
	questionPickerCols       = 6
	questionPickerRows       = 6
	questionPickerTitleRunes = 24
)

// questionPickerLabel 拼出题号格的名称与提示：「第 n 题：题目」，题目取 Prompt，为空取 Header，过长截断。
func questionPickerLabel(q ApprovalQuestion, n int) string {
	title := strings.Join(strings.Fields(q.Prompt), " ")
	if title == "" {
		title = strings.Join(strings.Fields(q.Header), " ")
	}
	if title == "" {
		return locale.T("tlApprovalQuestionN", "n", n+1)
	}
	if r := []rune(title); len(r) > questionPickerTitleRunes {
		title = string(r[:questionPickerTitleRunes]) + "…"
	}
	return locale.T("tlApprovalQuestionNTitle", "n", n+1, "title", title)
}

// renderQuestionProgress 渲染多题的进度触发器「2/5 ▾」，点开后在下方浮出题号格，点哪格跳哪题；提交中禁用。
func renderQuestionProgress(s *chatState, approval Approval, draft *questionDraft, current int, responding func() bool) {
	id := approval.RequestID
	qs := approval.Questions
	total := len(qs)

	off := ui.Untrack(func() bool { return isOn(responding) })
	s.mu.Lock()
	initOpen := draft.pickerOpen && !off
	s.mu.Unlock()
	pickerOpen := ui.NewSignal(initOpen)

	ui.Watch(func() bool {
		s.questionDraftSignal(draft).Get()
		off := isOn(responding)
		s.mu.Lock()
		on := draft.pickerOpen && !off
		s.mu.Unlock()
		return on
	}, func(on, _ bool) {
		if !on {
			s.mu.Lock()
			draft.pickerOpen = false
			s.mu.Unlock()
		}
		pickerOpen.Set(on)
	})
	watchChange(pickerOpen.Get, func(on, _ bool) {
		s.mu.Lock()
		draft.pickerOpen = on
		s.mu.Unlock()
	})

	isAnswered := func(idx int) bool {
		s.questionDraftSignal(draft).Get()
		s.mu.Lock()
		ok := idx >= 0 && idx < total && questionAnswered(qs[idx], draftAt(draft.selected, idx), draftAt(draft.others, idx))
		s.mu.Unlock()
		return ok
	}

	openK := motionAnimateTo(func() float32 { return questionStep(pickerOpen.Get()) }, DurBase, EaseOut)
	okK := motionAnimateTo(func() float32 { return questionStep(isAnswered(current)) }, DurBase, EaseOut)

	trigger := ui.ButtonBase().Key("question-progress-" + id).
		Label(locale.T("tlApprovalQuestionProgress", "current", current+1, "total", total)).
		HasPopup(ui.PopupDialog).
		Expanded(pickerOpen.Get).
		Disabled(responding).
		Style(style.Dynamic(func() style.Attr {
			off := isOn(responding)
			bg := style.Transparent
			if pickerOpen.Get() {
				bg = ThemeOverlaySelected()
			}
			st := style.Of(
				style.Height(ControlXS),
				style.Padding(0, Space2, 0, Space3),
				style.Radius(RadiusSM),
				style.NoShrink(true),
				style.Background(bg),
			)
			if off {
				st = style.Of(st, style.Opacity(0.4))
			} else {
				st = style.Of(st, style.Hover(style.Background(buttonOverlay(bg, ThemeOverlayHover()))))
			}
			return style.Of(st, motionFeedback())
		})).
		OnClick(func() {
			if togglePopoverOpen(pickerOpen) {
				s.mu.Lock()
				draft.pickerFocus = current + 1
				s.mu.Unlock()
				s.invalidateQuestionDraft(draft)
			}
		})
	focusRing(trigger)
	// 数字区宽度按总题数的字符数定死（「10/12」为 5 个字符，按 0.6 倍字号估宽），换题时不抖、不挤题目。
	numWidth := float32(2*len(strconv.Itoa(total))+1) * uiFont(TypeFootnote) * 0.6
	trigger.Children(func() {
		ui.Row().Key("question-progress-row-"+id).Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
			ui.Row().Key("question-progress-num-"+id).Style(style.Width(numWidth), style.Justify(style.Center)).Children(func() {
				ui.RichText(func() {
					ui.Text(strconv.Itoa(current + 1)).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontWeight(600), style.TextColor(ThemePrimaryText().Mix(ThemeAccent(), okK.Get())))
					}))
					ui.Text("/" + strconv.Itoa(total)).Style(style.Dynamic(func() style.Attr {
						return style.TextColor(ThemeTertiaryText())
					}))
				}).Key("question-progress-text-" + id).
					Style(style.FontSize(uiFont(TypeFootnote)))
			})
			ui.Icon(IconChevronDown()).Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(IconSM), style.Height(IconSM),
					style.TextColor(ThemeTertiaryText()), style.NoShrink(true),
					style.Rotate(180*openK.Get()),
				)
			}))
		})
	})
	anchoredPopover(trigger, anchoredPopoverProps{Key: "question-picker-" + id, Open: pickerOpen, Align: BelowEnd}, func(_ ui.Element) {
		renderQuestionPicker(s, approval, draft, pickerOpen, current, isAnswered)
	})
}

// renderQuestionPicker 渲染题号浮层的内容：题号格按行排列，已答用 accent-subtle 底，当前题加 accent 描边与粗体。
func renderQuestionPicker(s *chatState, approval Approval, draft *questionDraft, pickerOpen *ui.Signal[bool], current int, isAnswered func(int) bool) {
	id := approval.RequestID
	total := len(approval.Questions)
	cols := min(total, questionPickerCols)
	gridWidth := float32(cols)*ControlMD + float32(cols-1)*Space1
	maxHeight := float32(questionPickerRows)*ControlMD + float32(questionPickerRows-1)*Space1
	cells := make([]ui.Element, total)
	popoverCard(ui.Column().Key("question-picker-card-" + id)).Style(style.Padding(Space3)).Children(func() {
		ui.ScrollView().Key("question-picker-scroll-" + id).Style(style.MaxHeight(maxHeight)).Children(func() {
			ui.Column().Key("question-picker-grid-"+id).Style(style.Width(gridWidth), style.Gap(Space1)).Role(ui.RoleGroup).Label(locale.T("tlApprovalQuestionPickerLabel")).Children(func() {
				for start := 0; start < total; start += cols {
					ui.Row().Key(fmt.Sprintf("question-picker-row-%s-%d", id, start/cols)).Style(style.Gap(Space1)).Children(func() {
						for n := start; n < min(start+cols, total); n++ {
							cells[n] = renderQuestionPickerCell(s, approval, draft, pickerOpen, n, current, cols, total, isAnswered, cells)
						}
					})
				}
			})
		})
	})
}

// renderQuestionPickerCell 渲染一个题号格：点击跳题并关浮层（点当前题只关浮层），方向键在格子间移动焦点。
func renderQuestionPickerCell(s *chatState, approval Approval, draft *questionDraft, pickerOpen *ui.Signal[bool], n, current, cols, total int, isAnswered func(int) bool, cells []ui.Element) ui.Element {
	id := approval.RequestID
	label := questionPickerLabel(approval.Questions[n], n)
	cell := ui.ButtonBase().Key(fmt.Sprintf("question-picker-cell-%s-%d", id, n)).
		Label(label).
		Tooltip(label).
		Style(style.Dynamic(func() style.Attr {
			done := isAnswered(n)
			cur := n == current
			accent := ThemeAccent()
			bg := style.Transparent
			borderColor := ThemeBorder()
			if done {
				bg = ThemeAccentSubtle()
				borderColor = borderColor.Alpha(0)
			}
			if cur {
				borderColor = accent
			}
			return style.Of(
				style.Width(ControlMD), style.Height(ControlMD), style.Radius(RadiusMD), style.NoShrink(true),
				style.Background(bg), style.BorderWidth(Hairline), style.BorderColor(borderColor),
				style.Hover(style.Background(buttonOverlay(bg, ThemeOverlayHover()))),
				style.Pressed(style.Background(buttonOverlay(bg, ThemeOverlayPressed()))), motionFeedback(),
			)
		})).
		OnClick(func() {
			cancelQuestionAutoAdvance(s, id)
			s.mu.Lock()
			draft.current = n
			draft.pickerOpen = false
			s.mu.Unlock()
			pickerOpen.Set(false)
			s.invalidateQuestionDraft(draft)
		})
	if n == current {
		cell.AutoFocus()
	}
	cell.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 {
			return false
		}
		to := n
		switch ev.Key {
		case ui.KeyLeft:
			to--
		case ui.KeyRight:
			to++
		case ui.KeyUp:
			to -= cols
		case ui.KeyDown:
			to += cols
		default:
			return false
		}
		if to >= 0 && to < total && cells[to].Valid() {
			cells[to].Focus()
			return true
		}
		return false
	})
	focusRing(cell)
	cell.Children(func() {
		ui.Row().Key(fmt.Sprintf("question-picker-num-%s-%d", id, n)).Style(style.Width(style.Fill), style.Height(style.Fill), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
			ui.Text(strconv.Itoa(n + 1)).Style(style.Dynamic(func() style.Attr {
				tc := ThemeSecondaryText()
				if n == current {
					tc = ThemePrimaryText()
				}
				if isAnswered(n) {
					tc = ThemeAccent()
				}
				st := style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(tc))
				if n == current {
					st = style.Of(st, style.FontWeight(style.Bold))
				}
				return st
			}))
		})
	})
	return cell
}

// questionRowBackground 按悬停、选中、按下三个动画进度混出选项行底色（按下盖过选中，选中盖过悬停）。
func questionRowBackground(hover, sel, press float32) style.Color {
	return style.Transparent.
		Mix(ThemeOverlayHover(), hover).
		Mix(ThemeOverlaySelected(), sel).
		Mix(ThemeOverlayPressed(), press)
}

// renderQuestionSlot 渲染选项左侧的序号位：单选圆形、多选方形；选中后序号换成 accent 底白色勾。
// glyph 不为空时在未选中态画图标，否则画 digit；序号与勾在 sel 进度的前后半段依次淡出淡入。
func renderQuestionSlot(key string, digit string, glyph *ui.SVG, multi bool, responding func() bool, sel *ui.Animated) {
	radius := RadiusPill
	if multi {
		radius = RadiusXS
	}
	ui.Row().Key(key).
		Style(style.Dynamic(func() style.Attr {
			k := sel.Get()
			accent := ThemeAccent()
			return style.Of(
				style.Width(questionSlotSize), style.Height(questionSlotSize), style.NoShrink(true),
				style.Justify(style.Center), style.Align(style.Center), style.Radius(radius),
				style.Background(accent.Alpha(k)), style.BorderWidth(Hairline), style.BorderColor(ThemeOverlay(0.22).Mix(accent, k)),
			)
		})).
		Children(func() {
			ui.Show(func() bool { return sel.Get() < 0.5 }, func() {
				idleColor := func() style.Color {
					fade := 1 - 2*sel.Get()
					idle := ThemeTertiaryText()
					if isOn(responding) {
						idle = idle.Alpha(0.6)
					}
					return idle.Alpha(fade)
				}
				switch {
				case glyph != nil:
					ui.Icon(glyph).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(questionIdleIconSize), style.Height(questionIdleIconSize), style.TextColor(idleColor()))
					}))
				case digit != "":
					ui.Text(digit).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(idleColor()))
					}))
				}
			}, func() {
				ui.Icon(IconCheck()).Style(style.Dynamic(func() style.Attr {
					grow := 2*sel.Get() - 1
					sc := 0.5 + 0.5*grow
					return style.Of(
						style.Width(IconSM), style.Height(IconSM),
						style.TextColor(ThemeOnAccent().Alpha(grow)),
						style.Scale(sc),
					)
				}))
			})
		})
}

// renderQuestionRecommendedBadge 画设计稿里的「推荐」小标：accent-subtle 底、accent 字。
// 与 renderRecommendedBadge 的底色透明度和内边距不同，那个函数还被其他卡片使用，所以这里单独画。
func renderQuestionRecommendedBadge(key string) {
	ui.Row().Key(key).Style(style.Dynamic(func() style.Attr {
		return style.Of(style.Padding(0, Space2), style.Radius(RadiusXS), style.Background(ThemeAccentSubtle()), style.NoShrink(true))
	})).Children(func() {
		ui.Text(locale.T("tlApprovalRecommended")).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeAccent()))
		}))
	})
}

// renderQuestionChoice 渲染一个选项行：高 32、圆角 8；标题单行省略，说明最多 3 行并放进 tooltip 与无障碍名称。
func renderQuestionChoice(s *chatState, approval Approval, draft *questionDraft, qi, ci int, isSel func() bool, stacked bool, responding func() bool) {
	id := approval.RequestID
	q := approval.Questions[qi]
	choice := q.Choices[ci]
	title := displayChoiceLabel(choice.Label)
	detail := strings.TrimSpace(choice.Detail)
	recommended := isRecommendedChoice(choice.Label)
	key := fmt.Sprintf("%s-%d-%d", id, qi, ci)

	sel := motionAnimateTo(func() float32 { return questionStep(isSel()) }, DurSnap, EaseOut)
	pad := style.Pad(0, Space3)
	if stacked {
		pad = style.Pad(Space3, Space3)
	}

	btn := ui.ButtonBase().Key("question-choice-" + key).
		Label(questionChoiceA11yLabel(title, detail, recommended)).
		Role(ui.RoleOption).
		Checked(isSel).
		Disabled(responding).
		Style(style.Dynamic(func() style.Attr {
			off := isOn(responding)
			k := questionStep(isSel())
			st := style.Of(
				style.Width(style.Fill),
				style.MinHeight(questionRowHeight),
				style.Padding(pad),
				style.Radius(RadiusMD),
				style.Background(questionRowBackground(0, k, 0)),
			)
			if !off {
				st = style.Of(st, style.Hover(style.Background(questionRowBackground(1, k, 0))))
				st = style.Of(st, style.Pressed(style.Background(questionRowBackground(1, k, 1))))
			}
			return style.Of(st, motionFeedback())
		}))
	if detail != "" {
		btn.Tooltip(detail)
	} else {
		btn.Tooltip(title)
	}
	focusRing(btn)
	btn.OnClick(func() {
		if isOn(responding) {
			return
		}
		s.mu.Lock()
		if qi < len(draft.selected) {
			draft.selected[qi] = toggleQuestionChoice(q, draft.selected[qi], ci)
			if !q.AllowsMultiple {
				draft.others[qi] = ""
			}
		}
		s.mu.Unlock()
		if !q.AllowsMultiple {
			scheduleQuestionAutoAdvance(s, approval, qi)
		} else {
			cancelQuestionAutoAdvance(s, id)
		}
		s.invalidateQuestionDraft(draft)
	})

	titleColor := func() style.Color {
		if isOn(responding) {
			return ThemeTertiaryText()
		}
		return ThemePrimaryText()
	}
	detailColor := func() style.Color {
		if isOn(responding) {
			return ThemeTertiaryText()
		}
		return ThemeSecondaryText()
	}
	digit := ""
	if ci < 9 {
		digit = strconv.Itoa(ci + 1)
	}
	btn.Children(func() {
		align := style.Center
		if stacked {
			align = style.Start
		}
		ui.Row().Key("question-choice-row-"+key).Style(style.Width(style.Fill), style.Gap(Space4), style.Align(align)).Children(func() {
			renderQuestionSlot("question-slot-"+key, digit, nil, q.AllowsMultiple, responding, sel)
			titleText := func() {
				ui.Text(title).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(titleColor()), style.MaxLines(1), style.Ellipsis("…"), style.MinWidth(0))
				}))
			}
			if stacked {
				ui.Column().Key("question-choice-text-"+key).Style(style.Grow(1), style.MinWidth(0), style.Gap(Space1)).Children(func() {
					ui.Row().Key("question-choice-title-"+key).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
						titleText()
						if recommended {
							renderQuestionRecommendedBadge("question-choice-recommended-" + key)
						}
					})
					if detail != "" {
						ui.Text(detail).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(detailColor()), style.MaxLines(questionDetailMaxLines), style.Ellipsis("…"), style.MinWidth(0))
						}))
					}
				})
				return
			}
			titleText()
			if recommended {
				renderQuestionRecommendedBadge("question-choice-recommended-" + key)
			}
			if detail != "" {
				ui.Text(detail).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(detailColor()), style.MaxLines(1), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
				}))
			} else {
				ui.Spacer()
			}
		})
	})
}

// renderQuestionOtherRow 渲染「其他」填空行（AllowsOther 或没有任何选项时）：序号位换成笔图标，填了内容即视为选中。
func renderQuestionOtherRow(s *chatState, approval Approval, draft *questionDraft, qi int, responding func() bool) {
	id := approval.RequestID
	q := approval.Questions[qi]
	key := fmt.Sprintf("%s-%d", id, qi)
	label := locale.T("tlApprovalOther")
	if len(q.Choices) == 0 {
		label = locale.T("tlApprovalEnterAnswer")
	}

	s.mu.Lock()
	initOther := draftAt(draft.others, qi)
	s.mu.Unlock()
	otherSig := ui.NewSignal(initOther)

	ui.Watch(func() string {
		s.questionDraftSignal(draft).Get()
		s.mu.Lock()
		cur := draftAt(draft.others, qi)
		s.mu.Unlock()
		return cur
	}, func(cur, _ string) {
		otherSig.Set(cur)
	})
	watchChange(otherSig.Get, func(val, _ string) {
		cancelQuestionAutoAdvance(s, id)
		s.mu.Lock()
		if qi < len(draft.others) {
			draft.others[qi] = val
		}
		if !q.AllowsMultiple && strings.TrimSpace(val) != "" && qi < len(draft.selected) {
			draft.selected[qi] = nil
		}
		s.mu.Unlock()
		s.invalidateQuestionDraft(draft)
	})

	sel := motionAnimateTo(func() float32 { return questionStep(strings.TrimSpace(otherSig.Get()) != "") }, DurSnap, EaseOut)
	var in ui.Element

	row := ui.Row().Key("question-other-row-" + key).
		Style(style.Dynamic(func() style.Attr {
			off := isOn(responding)
			k := questionStep(strings.TrimSpace(otherSig.Get()) != "")
			bc := style.Transparent
			if !off && in.Valid() && in.Focused() {
				bc = ThemeAccent().Alpha(0.6)
			}
			st := style.Of(
				style.Width(style.Fill), style.MinHeight(questionRowHeight), style.Padding(0, Space3),
				style.Gap(Space4), style.Align(style.Center), style.Radius(RadiusMD),
				style.BorderWidth(Hairline), style.BorderColor(bc),
				style.Background(questionRowBackground(0, k, 0)),
			)
			if !off {
				st = style.Of(st, style.Hover(style.Background(questionRowBackground(1, k, 0))))
			}
			return style.Of(st, motionFeedback())
		}))
	row.Children(func() {
		renderQuestionSlot("question-slot-other-"+key, "", IconPencilLine(), q.AllowsMultiple, responding, sel)
		ti := ui.TextInputBase(otherSig).
			Placeholder(label).
			Password(q.IsSecret)
		in = ti.Key("question-other-" + key).
			Label(label).
			Disabled(responding).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0))
			}))
	})

	ui.Effect(func() {
		focused := !isOn(responding) && in.Valid() && in.Focused()
		if focused {
			cancelQuestionAutoAdvance(s, id)
		}
		s.mu.Lock()
		changed := s.questionOtherFocused != focused
		s.questionOtherFocused = focused
		s.mu.Unlock()
		if changed {
			s.invalidateQuestionDraft(draft)
		}
	})
}

// renderRecommendedBadge 渲染选项的「推荐」小胶囊：强调色文字配低透明度强调底色。
func renderRecommendedBadge(key string) {
	ui.Row().Key(key).Style(style.Dynamic(func() style.Attr {
		return style.Of(style.Padding(Hairline, Space2), style.Radius(RadiusXS), style.Background(ThemeAccent().Alpha(0.15)), style.NoShrink(true))
	})).Label(locale.T("tlApprovalRecommended")).Children(func() {
		ui.Text(locale.T("tlApprovalRecommended")).Style(style.Dynamic(func() style.Attr {
			return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeAccent()))
		}))
	})
}
