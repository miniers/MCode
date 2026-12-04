package mcodeui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// answeredQuestion 记录一次已答复提问的历史态：每题的问题原文与用户答案。
// 答复当时只记在内存里（chatState.answeredQuestions），用于后端写入记录前即时显示；
// 后端把同一次答复写成 question_answer 消息后，重启也能从消息历史里还原同一张卡片。
type answeredQuestion struct {
	ID        string    // 审批请求 ID（Approval.RequestID）
	Time      time.Time // 答复时间
	Skip      bool      // true 表示整次跳过，没有作答
	TurnIndex int       // 所属 turn 序号，-1 表示定位不到
	TurnID    string    // 所属 turn ID
	Items     []answeredQuestionItem
}

// answeredQuestionItem 是一道题的问答对。
type answeredQuestionItem struct {
	Prompt  string   // 题目文本
	Answers []string // 该题选中的选项文本与用户填写的文本，按提交顺序
}

// questionAnswerMessageKind 是后端把已答复提问写成消息时使用的 Kind。
// 这类消息 Role 为 system，Text 是 JSON，TurnIndex 与提问所在回合一致。
const questionAnswerMessageKind = "question_answer"

// questionAnswerMessagePayload 是 question_answer 消息正文的 JSON 结构，与后端的写入格式一一对应。
type questionAnswerMessagePayload struct {
	RequestID string `json:"requestID"` // 审批请求 ID
	// RequestIDAlt 是 requestID 的另一种写法（requestId）：后端序列化时若用小驼峰，
	// 也照同一个请求 ID 处理，不让大小写差异把卡片退回成原文。
	RequestIDAlt string                      `json:"requestId"`
	Skipped      bool                        `json:"skipped"` // true 表示整次跳过提问
	Items        []questionAnswerMessageItem `json:"items"`   // 每题的问答
}

// questionAnswerMessageItem 是消息正文里的一道题的问答。
type questionAnswerMessageItem struct {
	Question string   `json:"question"` // 题目文本
	Answers  []string `json:"answers"`  // 该题选中的选项文本与用户填写的文本
}

// answeredQuestionAnswerLimit 是答案行最多显示的行数，超出的部分省略，避免长答案把时间线撑开。
const answeredQuestionAnswerLimit = 3

// answeredEntryIndent 是答复条目的左缩进，与行头图标之后的文字对齐。
const answeredEntryIndent = Space4 + IconMD + Space3

// newAnsweredQuestion 把一次答复整理成历史态。answers 的键是题目 ID，值与 buildQuestionAnswers 一致；
// skip 为 true 时只记跳过标记，不保留答案。
func newAnsweredQuestion(a Approval, answers map[string][]string, skip bool) answeredQuestion {
	q := answeredQuestion{ID: a.RequestID, Time: time.Now(), Skip: skip, TurnIndex: -1, TurnID: a.TurnID}
	if skip {
		return q
	}
	for _, aq := range a.Questions {
		q.Items = append(q.Items, answeredQuestionItem{Prompt: answeredQuestionPromptText(aq), Answers: cleanAnsweredValues(answers[aq.ID])})
	}
	if len(q.Items) == 0 && strings.TrimSpace(a.Detail) != "" {
		// 没有结构化题目时（旧版后端只给正文），把正文当成唯一的问题。
		q.Items = append(q.Items, answeredQuestionItem{Prompt: strings.TrimSpace(a.Detail)})
	}
	return q
}

// answeredQuestionPromptText 拼出题目文本：题头（Header）与题面（Prompt）都可能存在，相同时只保留一份，不同时用空格连接。
func answeredQuestionPromptText(q ApprovalQuestion) string {
	header := strings.TrimSpace(q.Header)
	prompt := strings.TrimSpace(q.Prompt)
	switch {
	case header == "":
		return prompt
	case prompt == "" || prompt == header:
		return header
	default:
		return header + " " + prompt
	}
}

// cleanAnsweredValues 去掉答案里的空白项并整理首尾空白；没有有效答案时返回 nil。
func cleanAnsweredValues(list []string) []string {
	var out []string
	for _, v := range list {
		if t := strings.TrimSpace(v); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// isQuestionAnswerMessage 判断消息是否为后端写入的问答记录消息。
func isQuestionAnswerMessage(m Message) bool {
	return m.Kind == questionAnswerMessageKind
}

// parseQuestionAnswerMessage 把问答记录消息解析成历史态卡片数据：ID 用请求 ID，时间用消息时间，
// 跳过标记与每题的问答照搬；TurnIndex 沿用消息自身的回合号。
// 正文不是合法 JSON（或结构为空、并非问答记录）时返回 false，调用方退回按普通系统消息渲染原文，
// 不能因为一条脏消息让时间线出错。
func parseQuestionAnswerMessage(m Message) (answeredQuestion, bool) {
	var payload questionAnswerMessagePayload
	if err := json.Unmarshal([]byte(m.Text), &payload); err != nil {
		return answeredQuestion{}, false
	}
	q := answeredQuestion{
		ID:        strings.TrimSpace(payload.RequestID),
		Skip:      payload.Skipped,
		TurnIndex: m.TurnIndex,
		TurnID:    m.TurnID,
	}
	if q.ID == "" {
		q.ID = strings.TrimSpace(payload.RequestIDAlt)
	}
	if at, ok := parseRFC3339Time(m.CreatedAt); ok {
		q.Time = at
	}
	if q.Skip {
		return q, true
	}
	for _, item := range payload.Items {
		aq := answeredQuestionItem{Prompt: strings.TrimSpace(item.Question), Answers: cleanAnsweredValues(item.Answers)}
		if aq.Prompt == "" && len(aq.Answers) == 0 {
			// 题目与答案都为空：跳过空条目，避免卡片里多出一行空白。
			continue
		}
		q.Items = append(q.Items, aq)
	}
	if q.ID == "" && len(q.Items) == 0 {
		// 没有任何可用信息（例如正文是 null 或 {}）：当成非法记录，退回原文渲染。
		return answeredQuestion{}, false
	}
	return q, true
}

// answeredQuestionCardID 返回问答卡片的稳定 Key：优先用请求 ID，与答复当时的内存记录用同一个 Key，
// 内存记录换成消息记录的卡片时 Key 不变；拿不到请求 ID 时退回消息 ID。
func answeredQuestionCardID(id, msgID string) string {
	if id == "" {
		id = msgID
	}
	return "answered-question-" + id
}

// dropAnsweredQuestionsRecordedInMessages 去掉已经以 question_answer 消息落进会话的问答记录：
// 这些记录已由消息渲染成卡片，内存里的同一请求再渲染一次就会显示两张卡片。
// 解析失败的记录消息不算落盘，对应内存记录保留（此时消息退回原文渲染）。
func dropAnsweredQuestionsRecordedInMessages(qs []answeredQuestion, messages []Message) []answeredQuestion {
	if len(qs) == 0 || len(messages) == 0 {
		return qs
	}
	persisted := make(map[string]bool, len(qs))
	for _, m := range messages {
		if !isQuestionAnswerMessage(m) {
			continue
		}
		if q, ok := parseQuestionAnswerMessage(m); ok && q.ID != "" {
			persisted[q.ID] = true
		}
	}
	if len(persisted) == 0 {
		return qs
	}
	kept := make([]answeredQuestion, 0, len(qs))
	for _, q := range qs {
		if q.ID != "" && persisted[q.ID] {
			continue
		}
		kept = append(kept, q)
	}
	if len(kept) == 0 {
		return nil
	}
	return kept
}

// answeredQuestionAnswerText 把一题的答案拼成一行：多个答案用「、」连接，没有答案返回空。
func answeredQuestionAnswerText(list []string) string {
	return strings.Join(cleanAnsweredValues(list), "、")
}

// answeredQuestionsKey 返回已答复提问的指纹：条目集合变化时才需要重建时间线。
// 卡片只渲染题目与答案，答复时间不参与渲染，所以指纹只要盖住 ID、跳过标记、回合号与问答内容就够了。
func answeredQuestionsKey(qs []answeredQuestion) string {
	if len(qs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, q := range qs {
		b.WriteString(q.ID)
		if q.Skip {
			b.WriteString("!skip")
		}
		b.WriteString(strconv.Itoa(q.TurnIndex))
		for _, item := range q.Items {
			b.WriteByte('|')
			b.WriteString(item.Prompt)
			b.WriteByte('=')
			b.WriteString(answeredQuestionAnswerText(item.Answers))
		}
		b.WriteByte(';')
	}
	return b.String()
}

// attachAnsweredQuestionItems 把已答复提问作为时间线条目，插在对应 turn 的末尾；定位不到 turn 时追加在时间线末尾。
// 规则与已裁决计划一致（见 attachResolvedPlanItems），只是在同回合的已裁决计划卡之后再插，保持先裁决后追问的顺序。
func attachAnsweredQuestionItems(items []timelineItem, qs []answeredQuestion) []timelineItem {
	if len(qs) == 0 {
		return items
	}
	res := items
	for _, q := range qs {
		item := timelineItem{
			kind:             timelineItemAnsweredQuestion,
			id:               answeredQuestionCardID(q.ID, ""),
			turnIndex:        q.TurnIndex,
			answeredQuestion: q,
		}
		if q.TurnIndex >= 0 {
			lastTurnIdx := -1
			for i := len(res) - 1; i >= 0; i-- {
				if res[i].turnIndex == q.TurnIndex {
					lastTurnIdx = i
					break
				}
			}
			if lastTurnIdx >= 0 {
				res = slices.Insert(res, lastTurnIdx+1, item)
				continue
			}
		}
		res = append(res, item)
	}
	return res
}

// answeredQuestionExpandedKey 是已答复提问卡片展开状态在 expandedReasoning 里的键。
func answeredQuestionExpandedKey(id string) string { return "answered-question:" + id }

// toggleAnsweredQuestion 展开或收起多题已答复卡片。
func (s *chatState) toggleAnsweredQuestion(id string) {
	s.mu.Lock()
	if s.expandedReasoning == nil {
		s.expandedReasoning = make(map[string]bool)
	}
	k := answeredQuestionExpandedKey(id)
	s.expandedReasoning[k] = !s.expandedReasoning[k]
	s.mu.Unlock()
	s.holdChatPlace()
	s.invalidate()
}

// renderAnsweredQuestionCard 渲染已答复提问的静态历史态卡片（设计稿 A 版）：收成一行；
// 单题一行显示「题目 答案」，多题显示「N 个问题」，点开后逐题列出问答；整次跳过时只显示「已跳过提问」。
func renderAnsweredQuestionCard(s *chatState, q answeredQuestion) {
	id := q.ID
	if id == "" {
		id = fmt.Sprintf("question-%d", q.Time.UnixNano())
	}
	key := "answered-question-" + id
	many := !q.Skip && len(q.Items) > 1
	open := false
	if many {
		s.mu.Lock()
		open = s.expandedReasoning[answeredQuestionExpandedKey(id)]
		s.mu.Unlock()
	}
	ui.Column().Key(key).
		Style(ui.Style{Overflow: style.Clip, Radius: RadiusLG, Background: ThemeSurfaceCard(), BorderWidth: Hairline, BorderColor: ThemeBorder(), MaxWidth: style.Px(

			timelineContentMaxWidth(s))}).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case q.Skip:
				renderAnsweredQuestionHead(key, IconCircleEllipsis(), ThemeSecondaryText(), func() {
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(locale.T("tlQuestionSkipped")).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1).Selectable()
				})
			case many:
				renderAnsweredQuestionToggle(s, key, id, len(q.Items), open)
				motionUnfoldBody(key+"-fold", open, func() {
					ui.Column().Key(key + "-list").Style(ui.Style{Width: style.Fill, Gap: Space4, Padding: style.Pad(
						Space1, Space4, Space4, answeredEntryIndent)}).Children(func() {
						for i, item := range q.Items {
							renderAnsweredQuestionEntry(id, i, item)
						}
					})
				})
			default:
				var item answeredQuestionItem
				if len(q.Items) > 0 {
					item = q.Items[0]
				}
				renderAnsweredQuestionHead(key, IconCircleCheck(), ThemeSuccess(), func() {
					if len(q.Items) == 0 {
						ui.Text(locale.T("tlApprovalQuestion")).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText()}).Selectable()
						return
					}
					renderAnsweredQuestionSummary(key, item)
				})
			}
		})
}

// renderAnsweredQuestionHead 渲染卡片的一行静态头：左侧状态图标，其余由 body 填充。
func renderAnsweredQuestionHead(key string, icon *ui.SVG, iconColor style.Color, body func()) {
	ui.Row().Key(key + "-head").Style(ui.Style{Width: style.Fill, MinHeight: style.Px(ControlLG + Space2), Padding: style.Pad(Space3, Space4), Gap: Space3, Align: style.Center}).Children(func() {
		ui.Icon(icon).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: iconColor, NoShrink: true})
		body()
	})
}

// renderAnsweredQuestionSummary 在一行里排出「题目 答案」：题目用次要色，答案用主色，放不下时一起省略；
// 没有答案显示第三级色的「未回答」。
func renderAnsweredQuestionSummary(key string, item answeredQuestionItem) {
	answer := answeredQuestionAnswerText(item.Answers)
	full := strings.TrimSpace(item.Prompt + " " + answer)
	ui.Row().Key(key + "-summary").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Gap: Space2}).Tooltip(full).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if item.Prompt != "" {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(item.Prompt).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1).Selectable()
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if answer == "" {
			ui.Text(locale.T("tlQuestionUnanswered")).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeTertiaryText(), NoShrink: true})
			return
		}
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(answer).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1).Selectable()
	})
}

// renderAnsweredQuestionToggle 渲染多题卡片的头：「N 个问题」与展开箭头，点击展开或收起。
func renderAnsweredQuestionToggle(s *chatState, key, id string, n int, open bool) {
	label := locale.T("tlQuestionCount", "count", n)
	head := ui.ButtonBase().Key(key + "-head").
		Label(label).
		Role(ui.RoleDisclosure).
		Expanded(open).
		Style(ui.Style{Width: style.Fill, MinHeight: style.Px(
			ControlLG + Space2), Padding: style.Pad(

			Space3, Space4)}).
		OnClick(func() { s.toggleAnsweredQuestion(id) })
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	hover := head.AnimateTo("answered-hover", questionStep(head.Hovered()), questionAnim(DurFast))
	// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	head.Background(style.Transparent.Mix(ThemeOverlayHover(), hover))
	focusRing(head)
	head.Children(func() {
		ui.Row().Key(key + "-head-row").Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).Children(func() {
			ui.Icon(IconCircleCheck()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeSuccess(), NoShrink: true})
			ui.Text(label).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), Grow: 1, MinWidth: style.Px(0)})
			chevron := ui.Icon(IconChevronDown()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemeTertiaryText(), NoShrink: true})
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			chevron.Rotate(chevron.AnimateTo("answered-chevron", 180*questionStep(open), questionAnim(DurBase)))
		})
	})
}

// renderAnsweredQuestionEntry 渲染展开后一道题的问答：题目用次要色小字，答案用主色；
// 没有答案的题显示第三级色的「未回答」。
func renderAnsweredQuestionEntry(cardID string, idx int, item answeredQuestionItem) {
	key := fmt.Sprintf("%s-%d", cardID, idx)
	ui.Column().Key("answered-question-entry-" + key).Style(ui.Style{Width: style.Fill, Gap: Space1}).Children(func() {
		ui.Text(item.Prompt).Style(ui.Style{FontSize: scaledFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: answeredQuestionAnswerLimit, Ellipsis: "…"}).Selectable()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if answer := answeredQuestionAnswerText(item.Answers); answer != "" {
			ui.Text(answer).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: answeredQuestionAnswerLimit, Ellipsis: "…"}).Selectable()
			return
		}
		ui.Text(locale.T("tlQuestionUnanswered")).Style(ui.Style{FontSize: scaledFont(TypeBody), TextColor: ThemeTertiaryText()})
	})
}
