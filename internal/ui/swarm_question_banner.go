package mcodeui

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 子线程提问提示条：Swarm 子线程用 ask_user 提问时，在主线程输入框上方内联第一位待答 bee 的提问卡，
// 其余 bee 显示一行摘要，用户可直接作答、打开浮窗自己回答，或转交主线程代答。

const (
	// swarmQuestionBannerMaxRows 是提示条最多展示的子线程行数，其余折叠成一行汇总。
	swarmQuestionBannerMaxRows = 3
	// swarmQuestionBannerMaxRunes 是每行提问摘要的字数上限（单行截断）。
	swarmQuestionBannerMaxRunes = 90
)

// 转交过程中的临时状态按「主会话/子线程」记录，只用于禁用按钮与显示失败原因。
var (
	swarmQuestionBannerMu        sync.Mutex
	swarmQuestionForwarding      = make(map[string]bool)
	swarmQuestionForwardErrs     = make(map[string]string)
	swarmQuestionAnswerRefreshed = make(map[string]bool)
)

// swarmQuestionBannerKey 返回某个子线程在提示条里的记录键。
func swarmQuestionBannerKey(leadID, beeID string) string {
	return leadID + "/" + beeID
}

// swarmQuestionBannerRenderHook 在提问提示条实际重建时供测试统计次数，正式运行始终为 nil。
var swarmQuestionBannerRenderHook func()

type swarmQuestionBannerSnap struct {
	key          string
	leadID       string
	shown        []SwarmBee
	hidden       int
	answeredKeys []string
	loaded       bool
}

func existingEmbeddedBee(parent *chatState, threadID string) *chatState {
	if parent == nil || threadID == "" {
		return nil
	}
	embeddedMu.Lock()
	entry := embeddedBees[embeddedBeeKey{parent, threadID}]
	var child *chatState
	if entry != nil {
		child = entry.state
	}
	embeddedMu.Unlock()
	return child
}

func swarmQuestionBannerFingerprint(leadID string, f swarmFloatFrame, shown []SwarmBee, hidden int) string {
	var b strings.Builder
	writeField := func(v string) {
		b.WriteString(strconv.Itoa(len(v)))
		b.WriteByte(':')
		b.WriteString(v)
		b.WriteByte('|')
	}
	writeBool := func(v bool) {
		if v {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('|')
	}

	writeField(leadID)
	b.WriteString(strconv.Itoa(hidden))
	b.WriteByte('|')

	// 横幅布局（是否被浮窗接管）用到的浮窗帧字段。
	writeField(f.leadID)
	writeBool(f.scene.has())
	writeBool(f.scene.showsTeam)
	b.WriteString(strconv.Itoa(len(f.scene.autoBees)))
	b.WriteByte('|')
	for _, ab := range f.scene.autoBees {
		writeField(ab.ThreadID)
	}
	if f.scene.showsTeam {
		if cur := getSelectedSwarmBee(f.leadID, f.scene.teamBees); cur != nil {
			writeField(cur.ThreadID)
		} else {
			writeField("")
		}
	}

	b.WriteString(strconv.Itoa(len(shown)))
	b.WriteByte('|')
	for _, h := range shown {
		writeField(h.ThreadID)
		writeField(h.Name)
		rec := swarmQuestionBannerKey(leadID, h.ThreadID)
		swarmQuestionBannerMu.Lock()
		forwarding := swarmQuestionForwarding[rec]
		errText := swarmQuestionForwardErrs[rec]
		swarmQuestionBannerMu.Unlock()
		writeBool(forwarding)
		writeField(errText)

		if q := h.PendingQuestion; q != nil {
			writeField(q.RequestID)
			writeBool(q.Forwarded)
			if !q.AutoForwardAt.IsZero() {
				b.WriteString(strconv.FormatInt(q.AutoForwardAt.UnixNano(), 10))
			}
			b.WriteByte('|')
			b.WriteString(strconv.Itoa(len(q.Questions)))
			b.WriteByte('|')
			for _, qq := range q.Questions {
				writeField(qq.ID)
				writeField(qq.Prompt)
				writeField(qq.Header)
				writeBool(qq.AllowsMultiple)
				writeBool(qq.AllowsOther)
				writeBool(qq.IsSecret)
				b.WriteString(strconv.Itoa(len(qq.Choices)))
				b.WriteByte('|')
				for _, ch := range qq.Choices {
					writeField(ch.Label)
					writeField(ch.Detail)
				}
			}
		} else {
			writeField("")
		}
	}
	return b.String()
}

// renderSwarmQuestionBanner 渲染主线程输入框上方的子线程提问提示条；
// 没有待回答提问（或当前本身就是嵌入的子线程输入框）时不占布局。
func renderSwarmQuestionBanner(s *chatState) {
	if s == nil || s.embeddedBee {
		return
	}
	c := ui.Current()
	sig := swarmStateSignal(s)
	childCheckSig := ui.NewSignal(uint64(0))
	var trackedChild *chatState

	buildSnap := func(trackSignals bool) swarmQuestionBannerSnap {
		if trackSignals {
			_ = sig.Get()
			_ = childCheckSig.Get()
		}
		hp := getSwarmPanelState(s)
		if hp == nil {
			return swarmQuestionBannerSnap{}
		}
		// 有效子线程列表读派生视图（状态变化时只算一次），不再每帧重建一份 bee 切片。
		view := swarmStateViewFor(s)
		if view == nil {
			return swarmQuestionBannerSnap{}
		}

		leadID := strings.TrimSpace(view.leadID)
		if leadID == "" {
			return swarmQuestionBannerSnap{}
		}
		bees := swarmBeesWithPendingQuestion(view.active)
		if len(bees) == 0 {
			return swarmQuestionBannerSnap{}
		}

		if trackSignals {
			for _, h := range bees {
				if child := existingEmbeddedBee(s, h.ThreadID); child != nil {
					_ = child.timelineSignal().Get()
				}
			}
		}

		f := swarmFloatFrameFor(s)
		pending := make([]SwarmBee, 0, len(bees))
		var answeredKeys []string
		for _, h := range bees {
			if beeQuestionAnsweredInChild(s, h) {
				if h.PendingQuestion != nil {
					answeredKeys = append(answeredKeys, swarmQuestionBannerKey(leadID, h.ThreadID)+"/"+h.PendingQuestion.RequestID)
				}
				continue
			}
			if beeQuestionShownInFloat(s, f, h) {
				continue
			}
			pending = append(pending, h)
		}
		swarmPanelMu.Lock()
		loaded := hp.loaded
		swarmPanelMu.Unlock()

		if len(pending) == 0 {
			return swarmQuestionBannerSnap{
				answeredKeys: answeredKeys,
				loaded:       loaded,
			}
		}

		shown := pending
		hidden := 0
		if len(shown) > swarmQuestionBannerMaxRows {
			hidden = len(shown) - swarmQuestionBannerMaxRows
			shown = shown[:swarmQuestionBannerMaxRows]
		}
		if trackSignals {
			trackedChild = existingEmbeddedBee(s, shown[0].ThreadID)
		}

		return swarmQuestionBannerSnap{
			key:          swarmQuestionBannerFingerprint(leadID, f, shown, hidden),
			leadID:       leadID,
			shown:        shown,
			hidden:       hidden,
			answeredKeys: answeredKeys,
			loaded:       loaded,
		}
	}

	bannerKey := ui.NewMemo(func() string {
		return buildSnap(true).key
	})
	ui.DynamicOn(bannerKey.Get, func(k string) {
		snap := ui.Untrack(func() swarmQuestionBannerSnap {
			return buildSnap(false)
		})
		if len(snap.answeredKeys) > 0 && snap.loaded {
			maybeRefreshSwarmForAnsweredBees(s, snap.answeredKeys)
		}
		if k == "" || len(snap.shown) == 0 {
			return
		}
		if swarmQuestionBannerRenderHook != nil {
			swarmQuestionBannerRenderHook()
		}

		firstChild := beeChatState(s, snap.shown[0])
		if firstChild != nil {
			ui.OnCleanup(retainEmbeddedBee(s, snap.shown[0].ThreadID))
			if trackedChild != firstChild && c != nil {
				mounted := false
				ui.Watch(func() uint64 {
					return firstChild.timelineSignal().Get().rev
				}, func(_, _ uint64) {
					if mounted {
						c.Post(func() { childCheckSig.Set(childCheckSig.Peek() + 1) })
					}
					mounted = true
				})
			}
		}

		ui.Row().Key("swarm-question-banner-container").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill), style.MinWidth(0), style.Justify(style.Center),
					style.Padding(0, Space6, Space2, Space6), motionCollapse(),
				)
			})).
			PassThrough(true).
			Children(func() {
				ui.Column().Key("swarm-question-banner-stack").Style(style.Grow(1), style.MinWidth(0), style.MaxWidth(composerDockMaxWidth), style.Gap(Space2)).PassThrough(true).Children(func() {
					accent := ThemeWarning()
					for i, h := range snap.shown {
						if i == 0 {
							renderSwarmQuestionBannerInline(s, snap.leadID, h, accent, firstChild)
						} else {
							renderSwarmQuestionBannerRow(s, snap.leadID, h, accent)
						}
					}
					if snap.hidden > 0 {
						ui.Text(locale.T("swmQuestionMoreBees", "count", snap.hidden)).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
							})).
							Selectable()
					}
				})
			})
	})
}

// beeQuestionAnsweredInChild 检查已存在的子会话状态是否已提交/跳过当前待答提问，
// 避免主会话 SwarmState 尚未刷新时仍滞留在提示条里。不会主动创建子会话状态。
func beeQuestionAnsweredInChild(parent *chatState, h SwarmBee) bool {
	if parent == nil || h.PendingQuestion == nil || strings.TrimSpace(h.PendingQuestion.RequestID) == "" {
		return false
	}
	child := existingEmbeddedBee(parent, h.ThreadID)
	if child == nil {
		return false
	}
	reqID := h.PendingQuestion.RequestID
	child.mu.Lock()
	defer child.mu.Unlock()
	for _, aq := range child.answeredQuestions[h.ThreadID] {
		if aq.ID == reqID {
			return true
		}
	}
	return false
}

// beeQuestionShownInFloat 避免浮窗已展示同一提问卡时在提示条重复显示。
func beeQuestionShownInFloat(s *chatState, f swarmFloatFrame, h SwarmBee) bool {
	if s == nil || h.PendingQuestion == nil || strings.TrimSpace(h.PendingQuestion.RequestID) == "" || !f.scene.has() {
		return false
	}
	shown := false
	for _, ab := range f.scene.autoBees {
		if ab.ThreadID == h.ThreadID {
			shown = true
			break
		}
	}
	if !shown && f.scene.showsTeam {
		if cur := getSelectedSwarmBee(f.leadID, f.scene.teamBees); cur != nil && cur.ThreadID == h.ThreadID {
			shown = true
		}
	}
	if !shown {
		return false
	}

	child := existingEmbeddedBee(s, h.ThreadID)
	if child == nil {
		return false
	}

	reqID := h.PendingQuestion.RequestID
	child.mu.Lock()
	defer child.mu.Unlock()
	for _, a := range child.approvals {
		if a.Kind == ApprovalKindQuestion && a.RequestID == reqID {
			return true
		}
	}
	return false
}

// maybeRefreshSwarmForAnsweredBees 在子线程提问刚刚经内联卡答复后，对每个请求最多主动刷新一次主会话 SwarmState。
func maybeRefreshSwarmForAnsweredBees(s *chatState, keys []string) {
	if s == nil || len(keys) == 0 {
		return
	}
	needRefresh := false
	swarmQuestionBannerMu.Lock()
	for _, k := range keys {
		if !swarmQuestionAnswerRefreshed[k] {
			swarmQuestionAnswerRefreshed[k] = true
			needRefresh = true
		}
	}
	if len(swarmQuestionAnswerRefreshed) > 256 {
		swarmQuestionAnswerRefreshed = make(map[string]bool)
	}
	swarmQuestionBannerMu.Unlock()
	if needRefresh {
		s.refreshSwarm()
	}
}

// syncBeeQuestionApproval 确保子会话状态上存在与 h.PendingQuestion 对应的提问审批，
// 并返回渲染所需的审批对象；若该请求已答复则返回 false。
func syncBeeQuestionApproval(child *chatState, h SwarmBee) (Approval, bool) {
	if child == nil || h.PendingQuestion == nil || strings.TrimSpace(h.PendingQuestion.RequestID) == "" {
		return Approval{}, false
	}
	reqID := h.PendingQuestion.RequestID
	child.mu.Lock()
	defer child.mu.Unlock()
	for _, aq := range child.answeredQuestions[h.ThreadID] {
		if aq.ID == reqID {
			return Approval{}, false
		}
	}
	for _, a := range child.approvals {
		if a.RequestID == reqID {
			return a, true
		}
	}
	// 子会话刚创建时 selectThread 还在异步拉取审批，或测试仅注入了 SwarmState.PendingQuestion：
	// 先补齐一条提问审批，保证首帧即可内联作答且单选自动推进能命中同一请求。
	appr := Approval{
		ThreadID:  h.ThreadID,
		RequestID: reqID,
		Kind:      ApprovalKindQuestion,
		Questions: h.PendingQuestion.Questions,
	}
	child.approvals = append(child.approvals, appr)
	return appr, true
}

// renderSwarmQuestionBannerInline 为排在第一位的待答 bee 渲染标题栏与内联提问卡。
func renderSwarmQuestionBannerInline(s *chatState, leadID string, h SwarmBee, accent style.Color, child *chatState) {
	key := "swarm-question-banner-" + h.ThreadID
	rec := swarmQuestionBannerKey(leadID, h.ThreadID)

	swarmQuestionBannerMu.Lock()
	forwarding := swarmQuestionForwarding[rec]
	errText := swarmQuestionForwardErrs[rec]
	swarmQuestionBannerMu.Unlock()

	forwarded := h.PendingQuestion != nil && h.PendingQuestion.Forwarded
	name := strings.TrimSpace(h.Name)
	if name == "" {
		name = locale.T("swmBeeThread")
	}

	appr, hasAppr := syncBeeQuestionApproval(child, h)
	responding := false
	if child != nil {
		child.mu.Lock()
		responding = child.respondingApproval > 0
		child.mu.Unlock()
		if !responding {
			setActiveApprovalKey(child, "")
		}
	}

	ui.Column().Key(key).Style(style.Dynamic(func() style.Attr {
		return style.Of(style.Width(style.Fill), style.MinWidth(0), style.Gap(Space2), motionListItem())
	})).Children(func() {
		renderSwarmQuestionBannerHeaderRow(s, leadID, h, accent, key, locale.T("swmQuestionAsking", "name", name), swarmQuestionBannerFullSummary(h), forwarding, forwarded)
		if hasAppr {
			ui.Column().Key(key + "-inline-card").Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(style.Fill), style.MinWidth(0), motionCollapse())
			})).Children(func() {
				renderQuestionCard(child, appr)
			})
		}
		if errText != "" {
			ui.Text(locale.T("swmQuestionErrForward", "err", errText)).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.MaxLines(2))
				}))
		}
	})
}

// renderSwarmQuestionBannerRow 渲染其余待答子线程的提问摘要行。
func renderSwarmQuestionBannerRow(s *chatState, leadID string, h SwarmBee, accent style.Color) {
	key := "swarm-question-banner-" + h.ThreadID
	rec := swarmQuestionBannerKey(leadID, h.ThreadID)

	swarmQuestionBannerMu.Lock()
	forwarding := swarmQuestionForwarding[rec]
	errText := swarmQuestionForwardErrs[rec]
	swarmQuestionBannerMu.Unlock()

	forwarded := h.PendingQuestion != nil && h.PendingQuestion.Forwarded
	fullSummary := swarmQuestionBannerFullSummary(h)
	summary := swarmQuestionSingleLine(fullSummary, swarmQuestionBannerMaxRunes)

	ui.Column().Key(key).Style(style.Dynamic(func() style.Attr {
		return style.Of(style.Width(style.Fill), style.MinWidth(0), style.Gap(Space1), motionListItem())
	})).Children(func() {
		renderSwarmQuestionBannerHeaderRow(s, leadID, h, accent, key, summary, fullSummary, forwarding, forwarded)
		if errText != "" {
			ui.Text(locale.T("swmQuestionErrForward", "err", errText)).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()), style.MaxLines(2))
				}))
		}
	})
}

// renderSwarmQuestionBannerHeaderRow 渲染单个子线程提问提示的头部行（头像、标题/摘要与操作按钮）。
func renderSwarmQuestionBannerHeaderRow(s *chatState, leadID string, h SwarmBee, accent style.Color, key, summary, tooltip string, forwarding, forwarded bool) {
	c := ui.Current()
	ui.Row().Key(key + "-row").
		Style(style.Dynamic(func() style.Attr {
			a := ThemeWarning()
			return style.Of(
				style.Width(style.Fill), style.MinWidth(0), style.Wrap(true), style.Radius(RadiusXL),
				style.Background(buttonOverlay(ThemeSurface(), a.Alpha(0.10))),
				style.BorderWidth(1), style.BorderColor(a.Alpha(0.40)),
				style.Padding(Space3, Space4, Space3, Space3), style.Gap(Space3), style.Align(style.Center),
			)
		})).
		Children(func() {
			ui.Row().Key(key+"-summary").
				Style(style.Basis(240), style.Grow(1), style.MinWidth(0), style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					ui.Box().Key(key + "-avatar-wrap").Label(locale.T("swmQuestionAvatarA11y", "name", h.Name)).Style(style.NoShrink(true)).Children(func() {
						renderSwarmGlyph(key+"-avatar", h, 22)
					})
					ui.Text(summary).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.Grow(1), style.MinWidth(0), style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()), style.MaxLines(2), style.Ellipsis("…"))
						})).
						Tooltip(tooltip)
				})
			ui.Row().Key(key+"-actions").
				Style(style.Wrap(true), style.MinWidth(0), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					if forwarded {
						ui.Text(locale.T("swmQuestionForwarded")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.MinWidth(0), style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
							})).
							Selectable()
					} else {
						nowSig := ui.NewSignal(c.Now())
						var cancel func()
						stop := func() {
							if cancel != nil {
								cancel()
								cancel = nil
							}
						}
						ui.Effect(func() {
							now := nowSig.Get()
							stop()
							if d, ok := swarmQuestionAutoForwardNextChange(h.PendingQuestion, now); ok {
								cancel = c.After(d, func() {
									nowSig.Set(c.Now())
								})
							}
						})
						ui.OnCleanup(stop)
						ui.Show(func() bool {
							return swarmQuestionAutoForwardHint(h.PendingQuestion, nowSig.Get()) != ""
						}, func() {
							ui.Text(func() string {
								return swarmQuestionAutoForwardHint(h.PendingQuestion, nowSig.Get())
							}).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontFeatures("tnum"), style.TextColor(ThemeSecondaryText()), style.MaxLines(1))
							}))
						})
						Button(ButtonOpts{
							Key:     key + "-forward",
							Text:    locale.T("swmQuestionForwardBtn"),
							Variant: ButtonSecondary,
							Size:    ControlSM,
							Loading: func() bool { return forwarding },
							Tooltip: locale.T("swmQuestionForwardTip"),
							OnClick: func() {
								forwardSwarmQuestion(s, leadID, h)
							},
						})
					}
					Button(ButtonOpts{
						Key:     key + "-open",
						Text:    locale.T("swmQuestionAnswerBtn"),
						Variant: ButtonPrimary,
						Size:    ControlSM,
						Tooltip: locale.T("swmQuestionAnswerTip"),
						OnClick: func() {
							openSwarmFloatForBee(leadID, h.ThreadID)
							markSwarmFailedBeeSeen(s, leadID, h)
							invalidateSwarmState(s)
						},
					})
				})
		})
}

// swarmBeesWithPendingQuestion 过滤出正在等用户回答的 bee。
func swarmBeesWithPendingQuestion(bees []SwarmBee) []SwarmBee {
	var res []SwarmBee
	for _, h := range bees {
		if h.PendingQuestion != nil {
			res = append(res, h)
		}
	}
	return res
}

// swarmQuestionBannerFullSummary 生成完整的单行摘要，供截断后的 Tooltip 展示全文。
func swarmQuestionBannerFullSummary(h SwarmBee) string {
	name := strings.TrimSpace(h.Name)
	if name == "" {
		name = locale.T("swmBeeThread")
	}
	var text string
	if q := h.PendingQuestion; q != nil {
		prompt := swarmQuestionPrompt(q)
		n := len(q.Questions)
		switch {
		case prompt != "" && n > 1:
			text = locale.T("swmQuestionAskingPromptCount", "name", name, "prompt", prompt, "count", n)
		case prompt != "":
			text = locale.T("swmQuestionAskingPrompt", "name", name, "prompt", prompt)
		case n > 1:
			text = locale.T("swmQuestionAskingCount", "name", name, "count", n)
		default:
			text = locale.T("swmQuestionAsking", "name", name)
		}
	} else {
		text = locale.T("swmQuestionAsking", "name", name)
	}
	return strings.Join(strings.Fields(text), " ")
}

// swarmQuestionBannerSummary 生成一行摘要：「<名字> 在提问：<题干>」，多题时补题数。
func swarmQuestionBannerSummary(h SwarmBee) string {
	return swarmQuestionSingleLine(swarmQuestionBannerFullSummary(h), swarmQuestionBannerMaxRunes)
}

// swarmQuestionAutoForwardHint 返回自动转交倒计时文案；未开启自动转交或已转交时返回空。
func swarmQuestionAutoForwardHint(q *SwarmBeeQuestion, now time.Time) string {
	if q == nil || q.Forwarded || q.AutoForwardAt.IsZero() {
		return ""
	}
	left := q.AutoForwardAt.Sub(now)
	switch {
	case left <= 0:
		return locale.T("swmQuestionAutoForwardSoon")
	case left >= time.Minute:
		return locale.T("swmQuestionAutoForwardMin", "count", int((left+time.Minute-1)/time.Minute))
	default:
		return locale.T("swmQuestionAutoForwardSec", "count", int((left+time.Second-1)/time.Second))
	}
}

// swarmQuestionAutoForwardNextChange 返回倒计时文案下一次变化前的等待时长；
// 已到期、已转交或未开启自动转交时不再变化，返回 false。
func swarmQuestionAutoForwardNextChange(q *SwarmBeeQuestion, now time.Time) (time.Duration, bool) {
	if q == nil || q.Forwarded || q.AutoForwardAt.IsZero() {
		return 0, false
	}
	left := q.AutoForwardAt.Sub(now)
	if left <= 0 {
		return 0, false
	}
	if left > time.Minute {
		if rem := left % time.Minute; rem > 0 {
			return rem, true
		}
		return time.Minute, true
	}
	if left == time.Minute {
		return time.Second, true
	}
	if rem := left % time.Second; rem > 0 {
		return rem, true
	}
	return time.Second, true
}

// swarmQuestionPrompt 取第一题的题干：Prompt 为空时退回 Header。
func swarmQuestionPrompt(q *SwarmBeeQuestion) string {
	if q == nil || len(q.Questions) == 0 {
		return ""
	}
	first := q.Questions[0]
	prompt := strings.TrimSpace(first.Prompt)
	if prompt == "" {
		prompt = strings.TrimSpace(first.Header)
	}
	return prompt
}

// swarmQuestionSingleLine 把文本压成一行并在超长时截断。
func swarmQuestionSingleLine(text string, maxRunes int) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= maxRunes {
		return text
	}
	return string(runes[:maxRunes]) + "…"
}

// forwardSwarmQuestion 把子线程的提问转交主线程回答：请求期间禁用按钮，成功后刷新 Swarm 状态。
func forwardSwarmQuestion(s *chatState, leadID string, h SwarmBee) {
	if s == nil || s.client == nil || h.PendingQuestion == nil {
		return
	}
	rec := swarmQuestionBannerKey(leadID, h.ThreadID)
	requestID := h.PendingQuestion.RequestID

	swarmQuestionBannerMu.Lock()
	if swarmQuestionForwarding[rec] {
		swarmQuestionBannerMu.Unlock()
		return
	}
	swarmQuestionForwarding[rec] = true
	delete(swarmQuestionForwardErrs, rec)
	swarmQuestionBannerMu.Unlock()
	invalidateSwarmState(s)

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		err := s.client.ForwardBeeQuestion(ctx, leadID, h.ThreadID, requestID)
		swarmQuestionBannerMu.Lock()
		delete(swarmQuestionForwarding, rec)
		if err != nil {
			swarmQuestionForwardErrs[rec] = err.Error()
		}
		swarmQuestionBannerMu.Unlock()
		if err != nil {
			invalidateSwarmState(s)
			return
		}
		s.refreshSwarm()
	}()
}
