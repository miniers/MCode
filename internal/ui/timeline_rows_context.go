// 时间线行及上下文卡片的渲染。
package mcodeui

import (
	"context"
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/toolview"
	"strings"
	"sync"
	"time"
)

const (
	timelineContextChevronSize  float32 = 10
	timelineContextMetaIconSize float32 = 11
)

// timelineRowRenderHook 在时间线单行实际构建时供测试统计重建次数，正式运行始终为 nil。
var timelineRowRenderHook func(item timelineItem)

type streamRowSourceKey struct {
	state *chatState
	msgID string
}

type streamRowSource struct {
	text *ui.Memo[string]
	done *ui.Memo[bool]
}

var (
	streamRowSourceMu sync.Mutex
	streamRowSources  = make(map[streamRowSourceKey]*streamRowSource)
)

func registerStreamRowSource(s *chatState, msgID string, src *streamRowSource) {
	if s == nil || msgID == "" || src == nil {
		return
	}
	streamRowSourceMu.Lock()
	streamRowSources[streamRowSourceKey{state: s, msgID: msgID}] = src
	streamRowSourceMu.Unlock()
}

func unregisterStreamRowSource(s *chatState, msgID string, src *streamRowSource) {
	if s == nil || msgID == "" || src == nil {
		return
	}
	key := streamRowSourceKey{state: s, msgID: msgID}
	streamRowSourceMu.Lock()
	if streamRowSources[key] == src {
		delete(streamRowSources, key)
	}
	streamRowSourceMu.Unlock()
}

func lookupStreamRowSource(s *chatState, msgID string) *streamRowSource {
	if s == nil || msgID == "" {
		return nil
	}
	streamRowSourceMu.Lock()
	src := streamRowSources[streamRowSourceKey{state: s, msgID: msgID}]
	streamRowSourceMu.Unlock()
	return src
}

// currentMessageText 返回当前最新消息正文：流式行已登记响应式来源时优先读取其最新正文。
func currentMessageText(s *chatState, m Message) string {
	if src := lookupStreamRowSource(s, m.ID); src != nil {
		return src.text.Peek()
	}
	return m.Text
}

type timelineRowRenderKey struct {
	structRev       uint64
	statsInComposer bool
	paneW           float32
	swarmRev        uint64
	capsuleKey      string
}

func timelineRowHasReactiveText(s *chatState, d timelineRowData) bool {
	if s == nil || d.item.msg.ID == "" {
		return false
	}
	switch d.item.kind {
	case timelineItemToolBeat:
		return isReasoningMessage(d.item.msg) && d.liveID != "" && d.liveID == d.item.msg.ID
	case timelineItemSingle:
		m := d.item.msg
		if isReasoningMessage(m) {
			return d.liveID != "" && d.liveID == m.ID
		}
		if m.Role == "assistant" && !m.IsFinal &&
			m.Kind != stewardReplyKind &&
			m.Kind != stewardDecisionKind &&
			m.Kind != stewardDecisionAnswerKind &&
			m.Kind != stewardResultKind &&
			m.Kind != splitSessionKind &&
			m.Kind != contextCompactedKind {
			return true
		}
	}
	return false
}

func timelineRowHasActiveMention(s *chatState, d timelineRowData) bool {
	if s == nil || d.item.kind != timelineItemSingle {
		return false
	}
	m := d.item.msg
	if m.Role != "assistant" || isReasoningMessage(m) || m.IsFinal {
		return false
	}
	bees := getSwarmBeesForChat(s)
	return len(bees) > 0 && len(s.swarmMentionMatches(s.stripSwarmFenceCached(m))) > 0
}

func timelineRowGroupTurnEndEqual(a, b timelineRowData) bool {
	if !tokenUsageEqual(a.turnUsage, b.turnUsage) || a.item.finishedAt != b.item.finishedAt {
		return false
	}
	if containsMessageID(a.item.tools, a.liveID) != containsMessageID(b.item.tools, b.liveID) {
		return false
	}
	ma, oka := groupTurnEndMessage(a.item.tools)
	mb, okb := groupTurnEndMessage(b.item.tools)
	return oka == okb && (!oka || messageEqual(ma, mb))
}

func timelineRowStructureEqual(s *chatState, a, b timelineRowData) bool {
	if a.item.kind == b.item.kind && a.item.id == b.item.id {
		switch a.item.kind {
		case timelineItemSingle:
			if isCommandLine(a.item.msg) && isCommandLine(b.item.msg) {
				if isToolBackground(a.item.msg) != isToolBackground(b.item.msg) {
					return false
				}
				a.item.msg.Text = ""
				b.item.msg.Text = ""
				a.liveID, b.liveID = "", ""
				a.lastLiveID, b.lastLiveID = "", ""
				return timelineRowDataEqual(a, b)
			}
		case timelineItemToolGroup:
			if a.topGap != b.topGap || a.isLastAssistant != b.isLastAssistant || a.hasUsage != b.hasUsage {
				return false
			}
			if a.isLastAssistant && a.hasUsage {
				return timelineRowGroupTurnEndEqual(a, b)
			}
			return true
		case timelineItemTurnWork:
			if a.item.workRunning == b.item.workRunning {
				if a.item.workRunning {
					return a.topGap == b.topGap &&
						a.item.turnIndex == b.item.turnIndex &&
						a.item.workStartedAt == b.item.workStartedAt &&
						a.item.workAttention == b.item.workAttention
				}
				a.item.workItems = nil
				b.item.workItems = nil
				return timelineRowDataEqual(a, b)
			}
		case timelineItemToolBeat:
			if a.topGap != b.topGap ||
				a.item.msg.ID != b.item.msg.ID ||
				isReasoningMessage(a.item.msg) != isReasoningMessage(b.item.msg) ||
				(a.liveID != "" && a.liveID == a.item.msg.ID) != (b.liveID != "" && b.liveID == b.item.msg.ID) ||
				a.isLastAssistant != b.isLastAssistant ||
				a.hasUsage != b.hasUsage {
				return false
			}
			if a.isLastAssistant && a.hasUsage {
				return timelineRowGroupTurnEndEqual(a, b)
			}
			return true
		}
	}
	if timelineRowHasReactiveText(s, a) && timelineRowHasReactiveText(s, b) {
		if timelineRowHasActiveMention(s, a) != timelineRowHasActiveMention(s, b) {
			return false
		}
		a.item.msg.Text = ""
		b.item.msg.Text = ""
	}
	return timelineRowDataEqual(a, b)
}

func mountTimelineRow(s *chatState, rowSig *ui.Signal[timelineRowData], rowWidth ...*ui.Signal[float32]) {
	mountTimelineRowReader(s, rowSig, true, rowWidth...)
}

func mountNestedTimelineRow(s *chatState, rowReader ui.Reader[timelineRowData], rowWidth ...*ui.Signal[float32]) {
	mountTimelineRowReader(s, rowReader, false, rowWidth...)
}

func mountTimelineRowReader(s *chatState, rowReader ui.Reader[timelineRowData], reportHook bool, rowWidth ...*ui.Signal[float32]) {
	initial := rowReader.Peek()
	msgID := initial.item.msg.ID
	if s != nil && msgID != "" && (initial.item.msg.Role == "assistant" || isReasoningMessage(initial.item.msg)) {
		src := &streamRowSource{
			text: ui.NewMemo(func() string {
				d := rowReader.Get()
				if d.item.msg.ID != msgID {
					return ""
				}
				if d.item.msg.Role == "assistant" && !isReasoningMessage(d.item.msg) {
					return s.stripSwarmFenceCached(d.item.msg)
				}
				return d.item.msg.Text
			}),
			done: ui.NewMemo(func() bool {
				d := rowReader.Get()
				return d.item.msg.IsFinal || d.liveID == "" || d.liveID != msgID
			}),
		}
		registerStreamRowSource(s, msgID, src)
		ui.OnCleanup(func() {
			unregisterStreamRowSource(s, msgID, src)
		})
	}

	var hasPrev bool
	var prev timelineRowData
	var prevHasMention bool
	var structRev uint64
	ui.DynamicOn(func() timelineRowRenderKey {
		d := rowReader.Get()
		if s != nil && d.item.kind == timelineItemSingle && d.item.msg.Role == "assistant" && !isReasoningMessage(d.item.msg) && !d.item.msg.IsFinal {
			_ = swarmStateSignal(s).Get()
		}
		hasMention := timelineRowHasActiveMention(s, d)
		if !hasPrev || prevHasMention != hasMention || !timelineRowStructureEqual(s, prev, d) {
			hasPrev = true
			prev = d
			prevHasMention = hasMention
			structRev++
		}
		key := timelineRowRenderKey{structRev: structRev}
		if s != nil {
			if setting, _, _ := contentWidthPrefs(s); setting == config.ContentWidthFull {
				key.paneW = chatPaneWidthSignal(s).Get()
			}
		}
		if len(rowWidth) > 0 && rowWidth[0] != nil {
			key.paneW = rowWidth[0].Get()
		}
		if d.item.kind == timelineItemSessionUsage && s != nil {
			_ = s.composerAuxSignal().Get()
			_ = s.composerInputSignal().Get()
			key.statsInComposer = sessionStatsRowInComposer(s, d.item.threadID)
		}
		if s != nil {
			switch d.item.kind {
			case timelineItemBackgroundWait:
				_ = swarmStateSignal(s).Get()
				_ = s.timelineBackgroundTasksSignal().Get()
				data := backgroundTasksFor(s, "")
				name, start, ok := data.lead()
				key.capsuleKey = fmt.Sprintf("%d|%s|%d|%v", data.total(), name, start.UnixNano(), ok)
			case timelineItemSwarmDispatch:
				key.swarmRev = swarmStateSignal(s).Get()
			case timelineItemSwarmCapsules:
				_ = swarmStateSignal(s).Get()
				leadID, bees := swarmTimelineCapsuleData(s, d.item.capsuleSpan)
				bees = swarmCapsuleHideReported(s, bees)
				var b strings.Builder
				b.WriteString(leadID)
				for _, h := range bees {
					b.WriteByte('\x00')
					b.WriteString(swarmCapsuleKey(leadID, h, h.Index))
				}
				key.capsuleKey = b.String()
			}
		}
		return key
	}, func(timelineRowRenderKey) {
		d := rowReader.Peek()
		if reportHook && timelineRowRenderHook != nil {
			timelineRowRenderHook(d.item)
		}
		renderTimelineItemWithReader(s, rowReader, d)
	})
}

// renderTimelineItem 渲染时间线中的一个元素（单条消息或连续工具合并组）。
// 每行占满列表宽度并居中；内容列最宽由外观设置的内容宽度决定（标准 768），左右 padding 20 放在列上，不放在列表上，使滚动条留在列表右边缘。
// topGap 是该行上方要留的间距（列表不再统一设 Gap），由 timelineItemTopGap 决定。
func renderTimelineItem(s *chatState, item timelineItem, liveID, lastLiveID string, isLastAssistant bool, hasUsage bool, turnUsage TokenUsage, topGap float32) ui.Element {
	return renderTimelineItemWithReader(s, nil, timelineRowData{
		item:            item,
		liveID:          liveID,
		lastLiveID:      lastLiveID,
		isLastAssistant: isLastAssistant,
		hasUsage:        hasUsage,
		turnUsage:       turnUsage,
		topGap:          topGap,
	})
}

func renderTimelineItemWithReader(s *chatState, rowReader ui.Reader[timelineRowData], d timelineRowData) ui.Element {
	item := d.item
	liveID := d.liveID
	lastLiveID := d.lastLiveID
	isLastAssistant := d.isLastAssistant
	hasUsage := d.hasUsage
	turnUsage := d.turnUsage
	topGap := d.topGap
	if item.kind == timelineItemTurnTime && item.stampAt.IsZero() {
		return ui.Element{}
	}
	// 关闭“显示思考过程”时，单条思考行整行不渲染；节拍里只有思考、没有工具的也整行不渲染
	// （有工具的节拍由 renderToolBeatItem 自己略过思考文字）。
	if !isShowReasoningEnabled(s) {
		switch item.kind {
		case timelineItemSingle:
			if isReasoningMessage(item.msg) {
				return ui.Element{}
			}
		case timelineItemToolBeat:
			if isReasoningMessage(item.msg) && len(item.beatTools) == 0 {
				return ui.Element{}
			}
		}
	}
	// 子线程胶囊行没有归它的子线程时整行不渲染：列表项仍在（Key 稳定），但既不占高度也不留间距。
	var capsuleLeadID string
	var capsuleBees []SwarmBee
	if item.kind == timelineItemSwarmCapsules {
		capsuleRes := ui.Untrack(func() swarmCapsuleRowData {
			leadID, bees := swarmTimelineCapsuleData(s, item.capsuleSpan)
			// 汇报已经出现在时间线里的子代理不再显示胶囊：普通会话里汇报行本身已有同名胶囊。
			bees = swarmCapsuleHideReported(s, bees)
			return swarmCapsuleRowData{leadID: leadID, bees: bees}
		})
		capsuleLeadID, capsuleBees = capsuleRes.leadID, capsuleRes.bees
		if len(capsuleBees) == 0 {
			return ui.Element{}
		}
	}
	// 派发占位行在没有占位内容时整行不渲染：列表项仍在（Key 稳定），但既不占高度也不留间距。
	var dispatchView swarmDispatchPlaceholderView
	if item.kind == timelineItemSwarmDispatch {
		dispatchView = swarmDispatchPlaceholder(s, liveID)
		if !dispatchView.Visible {
			return ui.Element{}
		}
	}
	// 底部统计行在有改动时让位给输入框上方的改动行，整行不渲染，避免底部多出一行空白。
	if item.kind == timelineItemSessionUsage && sessionStatsRowInComposer(s, item.threadID) {
		return ui.Element{}
	}
	colPadX := timelineColumnPadX(s)
	// 回合完成块放进列表行渲染时不带时间戳；只有在没有后端耗时记在一轮用量上时，才从现有字段推导：
	// 本回合用户消息的 CreatedAt 到该轮完成时间。同轮的多段助手回复共用这个区间，每个回合只渲染一次完成块。
	turnDur := time.Duration(0)
	if isLastAssistant && hasUsage && turnUsage.DurationMs <= 0 {
		start := turnStartTimeFor(s, item.turnIndex)
		if d, ok := turnEndDuration(start, item.finishedAt); ok {
			turnDur = d
		}
	}
	row := ui.Row().Key("timeline-row-" + item.id)
	rowStyle := flashTimelineRowStyleReader(s, rowReader, item, style.Of(style.Width(style.Fill), style.Justify(style.Center), style.Padding(topGap, 0, 0, 0)))
	var enterStyle style.Attr
	if item.kind == timelineItemToolBeat && toolBeatEnters(s, item) {
		enterStyle = motionUnfoldNewRow(row)
	}
	return row.Style(rowStyle, enterStyle).Children(func() {
		// 不设最小宽度时，引擎每次流式更新都会测量整段回复的内在宽度。
		ui.Column().Key("timeline-col-"+item.id).Style(style.Width(style.Fill), style.MinWidth(0), style.MaxWidth(timelineContentMaxWidth(s)), style.Padding(0, colPadX)).Children(func() {
			switch item.kind {
			case timelineItemLoadError:
				renderTimelineLoadError(s, item)
			case timelineItemStewardTask:
				renderStewardTaskCard(s, item.id, item.stewardTask)
			case timelineItemStewardAmend:
				renderStewardTaskChip(s, item.id, item.stewardTask)
			case timelineItemStewardTaskChips:
				renderStewardTaskChips(s, item.id, item.stewardTasks)
			case timelineItemTurnTime:
				renderTurnTimeRow(s, item)
			case timelineItemToolGroup:
				if rowReader != nil {
					renderToolGroupItemReactive(s, func() timelineItem { return rowReader.Get().item }, func() string { return rowReader.Get().liveID })
				} else {
					renderToolGroupItem(s, item.tools, item.id, liveID, item.groupExpanded)
				}
			case timelineItemToolBeat:
				if rowReader != nil {
					renderToolBeatItemReactive(s, func() timelineItem { return rowReader.Get().item }, func() string { return rowReader.Get().liveID })
				} else {
					renderToolBeatItem(s, item, liveID)
				}
			case timelineItemTurnWork:
				// 回合的工作过程折叠成一行：运行中只显示「已处理 Ns」，结束后显示可展开的「用时」。
				if rowReader != nil {
					renderTurnWorkItemReactive(s, rowReader)
				} else {
					renderTurnWorkItem(s, item, turnUsage, hasUsage)
				}
			case timelineItemSwarmReport:
				// 合并后的汇报行：相邻汇报消息在同一个胶囊行里流式排列。
				msgs := item.reportMsgs
				if len(msgs) == 0 {
					msgs = []Message{item.msg}
				}
				renderSwarmReportRow(s, msgs...)
			case timelineItemSwarmCapsules:
				renderSwarmTimelineCapsules(s, item.id, capsuleLeadID, capsuleBees)
			case timelineItemSwarmDispatch:
				renderSwarmDispatchPlaceholder(item.id, dispatchView)
			case timelineItemPendingPlan:
				renderTimelinePlanCard(s, item.resolvedPlan, true)
			case timelineItemPlanHandoff:
				renderPlanHandoffCard(s, item.msg, item.planHandoffKind, item.planHandoff)
			case timelineItemResolvedPlan:
				renderResolvedPlanCard(s, item.resolvedPlan)
			case timelineItemAnsweredQuestion:
				renderAnsweredQuestionCard(s, item.answeredQuestion)
			case timelineItemRunning:
				renderRunningIndicator(item.id + "-row")
			case timelineItemBackgroundWait:
				renderBackgroundWaitBar(s, item.id)
			case timelineItemSessionUsage:
				renderSessionUsageRow(s, item.threadID, item.id)
			case timelineItemForkOrigin:
				renderForkOriginRow(s, item)
			case timelineItemForwardedContext:
				renderForwardedContextRow(s, item)
			case timelineItemSingle:
				if rowReader != nil && isCommandLine(item.msg) {
					ui.Column().Key("msg-tool-"+item.msg.ID).Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s))).Children(func() {
						renderCommandCardReactive(s, func() Message { return rowReader.Get().item.msg }, func() []Message { return []Message{rowReader.Get().item.msg} })
					})
					break
				}
				// 有折叠头承载完成信息时，收尾答复不再单独画完成行（只保留改动文件卡片）。
				suppressTurnEnd := item.workHeaderID != ""
				renderMessageItem(s, item.msg, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
			default:
				// 有折叠头承载完成信息时，收尾答复不再单独画完成行（只保留改动文件卡片）。
				suppressTurnEnd := item.workHeaderID != ""
				renderMessageItem(s, item.msg, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
			}
			// 工具组的行也可能承载回合完成块（例如以思考行收尾的工具组）：
			// 流式中的最后一条消息还在组内时不渲染，等它定稿后再算。
			if isGroupRowKind(item.kind) && isLastAssistant && hasUsage &&
				!containsMessageID(item.tools, liveID) {
				if m, ok := groupTurnEndMessage(item.tools); ok {
					renderTurnFinishedBlock(s, m, turnUsage, turnDur)
				}
			}
		})
	})
}

func timelineFlashAnimationReader(s *chatState, rowReader ui.Reader[timelineRowData], fallback timelineItem) (*ui.Animated, func() bool) {
	anim := ui.NewAnimated(0, ui.Animation{})
	currentItem := func() timelineItem {
		if rowReader != nil {
			return rowReader.Get().item
		}
		return fallback
	}
	isHit := func() bool {
		if s == nil {
			return false
		}
		flash := s.timelineFlashSignal().Get()
		return flash.messageID != "" && timelineItemContainsMessageID(currentItem(), flash.messageID)
	}
	type flashSnap struct {
		hit     bool
		seq     uint64
		reduced bool
	}
	ui.Watch(func() flashSnap {
		reduced := reduceMotion()
		if s == nil {
			return flashSnap{reduced: reduced}
		}
		flash := s.timelineFlashSignal().Get()
		return flashSnap{
			hit:     flash.messageID != "" && timelineItemContainsMessageID(currentItem(), flash.messageID),
			seq:     flash.seq,
			reduced: reduced,
		}
	}, func(snap, prev flashSnap) {
		if !snap.hit {
			anim.Jump(0)
			return
		}
		if snap.reduced {
			anim.Jump(1)
			return
		}
		if !prev.hit || snap.seq != prev.seq || prev.reduced {
			anim.Jump(1)
			anim.Play([]ui.Keyframe{
				{Value: 1},
				{At: 80 * time.Millisecond, Value: 1},
				{At: jumpFlashDuration, Value: 0, Ease: motionEaseStandard},
			})
		}
	})
	return anim, isHit
}

// flashTimelineRowStyle 返回带跳转高亮状态的响应式行样式，保留调用方的布局字段。
func flashTimelineRowStyle(s *chatState, item timelineItem, base style.Attr) style.Attr {
	return flashTimelineRowStyleReader(s, nil, item, base)
}

func flashTimelineRowStyleReader(s *chatState, rowReader ui.Reader[timelineRowData], item timelineItem, base style.Attr) style.Attr {
	if s == nil {
		return base
	}
	anim, isHit := timelineFlashAnimationReader(s, rowReader, item)
	return style.Of(
		base,
		style.Background(func() style.Color {
			if k := anim.Get(); k > 0 {
				return ThemeAccent().Alpha(0.14 * k)
			}
			return style.Transparent
		}),
		style.BorderWidth(func() float32 {
			if isHit() {
				return 2
			}
			return 0
		}),
		style.BorderColor(func() style.Color {
			if k := anim.Get(); k > 0 {
				return ThemeAccent().Alpha(0.5 * k)
			}
			return style.Transparent
		}),
	)
}

// turnEndDuration 从界面现有的字段推导本回合生成时长：回合完成时间减去本回合用户消息的发送时间。
// 用户消息只带 CreatedAt（可能为空或不是 RFC3339）、助手消息只带完成时间，两者都拿得到且结束晚于开始时
// 返回 true，否则返回 false，调用方不显示输出速度。这个区间包含工具调用等非生成时间。
func turnEndDuration(start, end time.Time) (time.Duration, bool) {
	if start.IsZero() || !end.After(start) {
		return 0, false
	}
	return end.Sub(start), true
}

// turnStartTime 返回本回合用户消息的发送时间：取同回合第一条能解析的 CreatedAt，拿不到时返回零值。
// messageTime 解析消息的 CreatedAt（RFC3339 或 RFC3339Nano）；字段为空或格式不对时返回 false。
// 现阶段转换层只给用户消息填 CreatedAt，助手消息拿不到时间，也就不显示速度（需要后端补时间或耗时）。
func messageTime(m Message) (time.Time, bool) {
	if m.CreatedAt == "" {
		return time.Time{}, false
	}
	if at, err := time.Parse(time.RFC3339Nano, m.CreatedAt); err == nil {
		return at, true
	}
	if at, err := time.Parse(time.RFC3339, m.CreatedAt); err == nil {
		return at, true
	}
	return time.Time{}, false
}

func messageFinishedAt(m Message) time.Time {
	at, _ := messageTime(m)
	return at
}

// turnStartTime 返回本回合用户消息的发送时间：取同回合第一条能解析的消息时间，拿不到时返回零值。
func turnStartTime(messages []Message, turnIndex int) time.Time {
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].TurnIndex == turnIndex {
			start, _ := turnAuthoritativeSpan(messages, messages[i])
			if !start.IsZero() {
				return start
			}
			break
		}
	}
	for _, m := range messages {
		if m.TurnIndex != turnIndex || m.Role != "user" {
			continue
		}
		if at, ok := messageTime(m); ok {
			return at
		}
	}
	return time.Time{}
}

// turnStartTimeFor 读取会话消息并取本回合用户消息的发送时间（需要持 chatState 锁）。
func turnStartTimeFor(s *chatState, turnIndex int) time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return turnStartTime(s.messages, turnIndex)
}

// renderRunningIndicator 渲染“回复中”指示行：会话运行期间常驻展示，
// 在时间线末尾提示正在等待回复（低频点阵图标，只重绘该图形）。key 为元素唯一 Key。
func renderRunningIndicator(key string) ui.Element {
	return ui.Row().Key(key).Style(style.Gap(Space3), style.Align(style.Center), style.Padding(Space0, 0)).Children(func() {
		renderRunningGlyph("timeline-reply-run", 12, style.Palette.TextMuted)
		ui.Text(locale.T("tlReplying")).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	})
}

// renderForwardedContextRow 渲染历史消息及其来源分隔线。
func renderForwardedContextRow(s *chatState, item timelineItem) {
	fc, loaded := s.loadedForwardedContext(item.threadID)
	info, ok := continuationStartInfoFor(s, item.threadID)
	if !loaded || !ok {
		return
	}
	earlier, tail := splitForwardedTail(parseForwardedTurns(fc.Content))
	count := 0
	for _, turn := range earlier {
		if turn.Role != "omitted" {
			count++
		}
	}
	ui.Column().Key(item.id+"-context").Style(style.Width(style.Fill), style.Gap(turnGap)).Children(func() {
		ui.Column().Key(item.id+"-history").Style(style.Width(style.Fill), style.Opacity(0.7), style.Gap(turnGap)).Selectable().Children(func() {
			expandedFn := func() bool {
				if s != nil {
					_ = s.timelineExpandedRevSignal().Get()
				}
				return s.forwardedContextExpanded(item.threadID, false)
			}
			if count > 0 {
				label := locale.T("tlEarlierCount", "count", count)
				btn := ui.ButtonBase().Key(item.id+"-earlier").Label(label).Style(
					style.Cursor(style.CursorPointer),
					style.Padding(Space1, Space2),
					style.Radius(RadiusSM),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
				)
				btn.OnClick(func() {
					s.toggleForwardedContext(item.threadID, false)
				})
				btn.Children(func() {
					ui.Show(expandedFn, func() {
						ui.Icon(IconChevronDown()).Style(style.Width(timelineContextChevronSize), style.Height(timelineContextChevronSize), style.TextColor(style.Palette.TextMuted))
					}, func() {
						ui.Icon(IconChevronRight()).Style(style.Width(timelineContextChevronSize), style.Height(timelineContextChevronSize), style.TextColor(style.Palette.TextMuted))
					})
					ui.Text(label).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted)).Unselectable()
				})
			}
			renderEarlier := func() {
				for i, turn := range earlier {
					renderForwardedTurn(s, fmt.Sprintf("%s-earlier-%d", item.id, i), turn)
				}
			}
			if count > 0 {
				motionUnfoldBody(item.id+"-earlier-body", expandedFn, func() {
					ui.Column().Key(item.id+"-earlier-turns").Style(style.Width(style.Fill), style.Gap(turnGap)).Children(renderEarlier)
				})
			} else {
				renderEarlier()
			}
			for i, turn := range tail {
				renderForwardedTurn(s, fmt.Sprintf("%s-tail-%d", item.id, i), turn)
			}
		})
		renderForwardedOriginRow(s, item.id, info)
	})
}

func renderForwardedTurn(s *chatState, key string, turn forwardedTurn) {
	switch turn.Role {
	case "user":
		ui.Row().Key(key).Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
			ui.Column().Key(key+"-bubble").Style(style.MaxWidth(userBubbleMaxWidth(s)), style.Padding(Space4, Space5), style.Radius(RadiusLG), style.Background(userBubbleColor)).Children(func() {
				ui.Text(turn.Text).Style(style.MaxWidth(style.Percent(100)), style.FontSize(scaledFontBind(TypeBody)), style.LineHeight(1.45), style.TextColor(style.Palette.Text)).Selectable()
			})
		})
	case "assistant":
		themedMarkdownBlock(func() {
			ensureChatMarkdown(s)
			markdown.View(turn.Text, &s.mdStaticOpts).Key(key)
		})
	case "omitted":
		ui.Row().Key(key).Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3)).Children(func() {
			ui.Box().Key(key+"-left").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
			ui.Text("…").Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted)).Unselectable()
			ui.Box().Key(key+"-right").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
		})
	}
}

func renderForwardedOriginRow(s *chatState, key string, info continuationStartInfo) {
	label := locale.T("tlOriginWithTitle", "label", info.Label, "title", info.DisplayTitle)
	ui.Row().Key(key+"-origin-row").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3), style.Margin(0, 0, 10, 0)).Children(func() {
		ui.Box().Key(key+"-origin-left").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
		color := style.Palette.TextMuted
		if info.TargetThreadID != "" {
			color = style.Palette.Accent
		}
		content := func() {
			ui.Icon(IconGitBranch()).Style(style.Width(timelineContextMetaIconSize), style.Height(timelineContextMetaIconSize), style.TextColor(color))
			text := ui.Text(label).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(color), style.SingleLine(true))
			if info.DisplayTitle != info.SourceTitle {
				text.Tooltip(info.SourceTitle)
			}
		}
		if info.TargetThreadID == "" {
			ui.Row().Key(key+"-origin-label").Style(style.Gap(Space2), style.Align(style.Center), style.Padding(Space0, Space1)).Children(content)
		} else {
			ui.ButtonBase().Key(key+"-origin-link").Label(label).Style(
				style.Cursor(style.CursorPointer),
				style.Padding(Space0, Space1),
				style.Radius(RadiusSM),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			).OnClick(func() {
				s.headerSelectThread(info.TargetThreadID)
			}).Children(content)
		}
		ui.Box().Key(key+"-origin-right").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
	})
}

// renderForkOriginRow 渲染可跳转的 fork 来源条；来源缺失时显示已删除。
func renderForkOriginRow(s *chatState, item timelineItem) {
	sourceThreadID := item.forkFromThreadID
	title := mentionThreadTitle(s, sourceThreadID)
	missing := title == ""
	if missing {
		title = locale.T("tlDeletedChat")
	}
	label := locale.T("tlForkedFromTitle", "title", title)
	ui.Row().Key(item.id+"-row").
		Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space3), style.Margin(0, 0, 10, 0)).
		Children(func() {
			ui.Box().Key(item.id+"-line-left").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
			if missing {
				ui.Row().Key(item.id+"-label").Style(style.Gap(Space2), style.Align(style.Center), style.Padding(Space0, Space1)).Children(func() {
					ui.Icon(IconGitBranch()).Style(style.Width(timelineContextMetaIconSize), style.Height(timelineContextMetaIconSize), style.TextColor(style.Palette.TextMuted))
					ui.Text(label).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})
			} else {
				ui.ButtonBase().Key(item.id+"-link").
					Label(label).
					Style(
						style.Cursor(style.CursorPointer),
						style.Padding(Space0, Space1),
						style.Radius(RadiusSM),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					).
					OnClick(func() {
						s.headerSelectThread(sourceThreadID)
					}).
					Children(func() {
						ui.Icon(IconGitBranch()).Style(style.Width(timelineContextMetaIconSize), style.Height(timelineContextMetaIconSize), style.TextColor(style.Palette.Accent))
						ui.Text(label).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.Accent), style.SingleLine(true))
					})
			}
			ui.Box().Key(item.id+"-line-right").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
		})
}

// renderSessionUsageRow 渲染时间线底部的会话统计入口：右对齐的一个小号「会话统计」按钮，
// 点击弹出完整会话统计浮层（见 session_stats_popover.go）。有改动时按钮由输入框上方的
// 改动行承载（sessionStatsRowInComposer），这一行已在 renderTimelineItem 里跳过。
func renderSessionUsageRow(s *chatState, threadID, key string) {
	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Justify(style.End), style.Margin(4, 0, 0, 0)).
		Children(func() {
			renderSessionStatsButton(s, threadID, key)
		})
}

// renderResolvedPlanCard 默认只显示一行，整行点击展开计划。
func renderResolvedPlanCard(s *chatState, plan resolvedPlan) {
	renderTimelinePlanCard(s, plan, false)
}

func planHandoffCardKey(msgID string) string { return "plan-handoff-" + msgID }

func (s *chatState) planHandoffExpanded(msgID string) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	open := s.expandedTool[planHandoffCardKey(msgID)]
	s.mu.Unlock()
	return open
}

func (s *chatState) togglePlanHandoffCard(msgID string) {
	if s == nil {
		return
	}
	key := planHandoffCardKey(msgID)
	s.mu.Lock()
	if s.expandedTool == nil {
		s.expandedTool = make(map[string]bool)
	}
	s.expandedTool[key] = !s.expandedTool[key]
	s.expandedRev++
	s.mu.Unlock()
	s.holdChatPlace()
	s.publishTimeline()
	s.invalidate()
}

// renderPlanHandoffCard 渲染内部规划交接或规划复审阶段卡：默认折叠一行（图标 + 标签 + 摘要标题 + 复制按钮），
// 点击整行展开完整 Markdown 正文。
func renderPlanHandoffCard(s *chatState, m Message, kind planHandoffKind, content string) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	key := planHandoffCardKey(m.ID)
	openFn := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		return s.planHandoffExpanded(m.ID)
	}
	badgeKey := "tlPlanHandoff"
	titleA11yKey := "tlPlanHandoffTitleA11y"
	bareA11yKey := "tlPlanHandoffA11y"
	icon := IconClipboardList()
	if kind == planHandoffEnter {
		badgeKey = "tlPlanReview"
		titleA11yKey = "tlPlanReviewTitleA11y"
		bareA11yKey = "tlPlanReviewA11y"
		icon = IconRefreshCw()
	}
	title := toolview.HandoffTitle(kind, content)
	labelFn := func() string {
		action := locale.T("tlExpand")
		if openFn() {
			action = locale.T("tlCollapse")
		}
		if title != "" {
			return locale.T(titleA11yKey, "title", title, "action", action)
		}
		return locale.T(bareA11yKey, "action", action)
	}
	chevronAnim := motionAnimateTo(func() float32 {
		if openFn() {
			return 90
		}
		return 0
	}, motionFast, motionEaseStandard)

	ui.Column().Key(key).
		Style(
			style.Width(style.Fill),
			style.MaxWidth(timelineContentMaxWidth(s)),
			style.Radius(RadiusLG),
			style.Background(style.Palette.Surface),
			style.BorderWidth(Hairline),
			style.BorderColor(style.Palette.Border),
			style.Padding(Space2, Space3),
			style.Gap(Space2),
		).
		Children(func() {
			ui.Row().Key(key+"-header-row").
				Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					header := ui.Row().Key(key+"-header").
						Group().
						Role(ui.RoleButton).
						Focusable().
						Label(labelFn).
						Style(
							style.Grow(1),
							style.MinWidth(0),
							style.Gap(Space2),
							style.Align(style.Center),
							style.Padding(Space1, Space2),
							style.Radius(RadiusSM),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(style.Palette.SurfaceHover)),
						).
						OnClick(func() {
							s.togglePlanHandoffCard(m.ID)
						})
					if title != "" {
						header.Tooltip(title)
					}
					focusRing(header)
					header.Children(func() {
						ui.Icon(IconChevronRight()).Style(
							style.Width(IconSM),
							style.Height(IconSM),
							style.TextColor(style.Palette.TextMuted),
							style.NoShrink(true),
							style.Rotate(func() float32 { return float32(chevronAnim.Get()) }),
						)
						if isToolRunning(m) {
							renderRunningGlyph(key+"-run", timelineTodoDotSize, style.Palette.Accent)
						} else {
							ui.Icon(icon).Style(
								style.Width(IconSM),
								style.Height(IconSM),
								style.TextColor(style.Palette.Accent),
								style.NoShrink(true),
							)
						}
						ui.Text(locale.T(badgeKey)).
							Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
						if title != "" {
							ui.Text(title).
								Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.MaxLines(1), style.Ellipsis("…"), style.MinWidth(0))
						}
					})
					ui.Show(openFn, func() { renderPlanViewSwitch(s, key+"-view", content) })
					renderPlanCopyButton(key+"-copy", content)
				})
			motionUnfoldBody(key+"-body-unfold", openFn, func() {
				body := ui.Column().Key(key+"-body").
					Style(
						style.Width(style.Fill),
						style.Gap(Space2),
						style.Padding(Space2, 0, Space1, 0),
						style.BorderWidth(Hairline, 0, 0, 0),
						style.BorderColor(style.Palette.Border),
					).
					Selectable().
					CopyData(markdown.CopyData)
				body = body.ContextMenu(messageContextMenuWithSelection(s, Message{Role: "assistant", Text: content}, func() []ui.SelectedText {
					return body.SelectedTexts()
				}))
				body.Children(func() {
					renderPlanMarkdown(s, key+"-markdown", func() string { return content }, nil)
				})
			})
		})
}

func renderTimelinePlanCard(s *chatState, plan resolvedPlan, pending bool) {
	id := plan.ID
	if id == "" {
		id = fmt.Sprintf("plan-%d", plan.Time.UnixNano())
	}
	collapsedFn := func() bool {
		if pending {
			return false
		}
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		s.mu.Lock()
		v := s.collapsedPlans[id]
		s.mu.Unlock()
		return v
	}
	key := "resolved-plan-" + id
	if pending {
		key = pendingPlanCardID(id)
	}
	ui.Column().Key(key).Style(style.Radius(RadiusXL), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Padding(Space4), style.Gap(Space3), style.MaxWidth(timelineContentMaxWidth(s))).Children(func() {
		headerStyle := style.Of(style.Gap(Space3), style.Align(style.Center), style.Width(style.Fill))
		if !pending {
			headerStyle = style.Of(headerStyle, style.Cursor(style.CursorPointer))
		}
		header := ui.Row().Key(key + "-header").Style(headerStyle)
		if !pending {
			header.OnClick(func() {
				s.mu.Lock()
				if s.collapsedPlans == nil {
					s.collapsedPlans = make(map[string]bool)
				}
				s.collapsedPlans[id] = !s.collapsedPlans[id]
				s.expandedRev++
				s.mu.Unlock()
				s.holdChatPlace()
				s.publishTimeline()
				s.invalidate()
			})
		}
		header.Children(func() {
			ui.Icon(IconClipboardList()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Accent))
			if !pending {
				status := locale.T("tlPlanRejected")
				if plan.Approved {
					status = locale.T("tlPlanApproved")
				}
				ui.Text(status).Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			}
			ui.Text(planTitle(plan.Plan)).Style(style.FontWeight(style.Bold), style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.MaxLines(1))
			ui.Spacer()
			ui.Show(func() bool { return !collapsedFn() }, func() { renderPlanViewSwitch(s, key+"-view", plan.Plan) })
			renderPlanCopyButton(key+"-copy", plan.checklist())
		})
		ui.Show(func() bool { return !collapsedFn() }, func() {
			body := ui.Column().Key(key+"-body").Style(style.Width(style.Fill), style.Gap(Space3), motionCollapse()).Selectable().CopyData(markdown.CopyData)
			body = body.ContextMenu(messageContextMenuWithSelection(s, Message{Role: "assistant", Text: plan.Plan}, func() []ui.SelectedText {
				return body.SelectedTexts()
			}))
			body.Children(func() {
				approval, partial := pendingApprovalByID(s, plan.ID)
				if partial = partial && pending && approval.PartialApproval; partial {
					renderPlanMarkdown(s, key+"-markdown", func() string {
						_ = s.timelineExpandedRevSignal().Get()
						s.mu.Lock()
						defer s.mu.Unlock()
						text, _ := planChecklist(plan.Plan, s.planExcluded[plan.ID])
						return text
					}, func(item string, checked bool) { s.setPlanItem(plan.ID, item, checked) })
				} else {
					renderPlanMarkdown(s, key+"-markdown", plan.checklist, nil)
				}
				if !pending && !plan.Approved && plan.Feedback != "" {
					ui.Row().Key(key+"-feedback").Style(style.BorderColor(style.Palette.Border), style.Padding(0, Space3), style.BorderWidth(0, 0, 0, Space1)).Children(func() {
						ui.Text(plan.Feedback).Style(style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted)).Selectable()
					})
				}
			})
		})
	})
}

// truncateContinuationSourceTitle 安全截断来源标题：按 rune 截断，不会切坏多字节字符或 emoji。
func truncateContinuationSourceTitle(title string) string {
	runes := []rune(strings.TrimSpace(title))
	if len(runes) <= continuationSourceTitleMaxRunes {
		return string(runes)
	}
	return string(runes[:continuationSourceTitleMaxRunes-len("...")]) + "..."
}

// parseContinuationStartTitle 解析会话标题的转发/分叉前缀，返回来源标题与提示语。
// 前缀后没有标题（如仅 "Continued: "）时视为普通标题，不展示引导。
func parseContinuationStartTitle(title string) (sourceTitle, label string, ok bool) {
	trimmed := strings.TrimSpace(title)
	for _, p := range continuationStartPrefixes {
		rest, found := strings.CutPrefix(trimmed, p.prefix)
		if !found {
			continue
		}
		source := strings.TrimSpace(rest)
		if source == "" {
			return "", "", false
		}
		return source, p.label(), true
	}
	return "", "", false
}

// continuationStartFor 判断当前空会话是否需要展示转发/分叉引导卡片（Hero 模式）：
// 会话没有消息、且来源字段（新会话）或标题前缀（旧会话兼容）表明是转发/分叉（或已加载到带入上下文）时返回卡片内容。
// 标题前缀只用于兼容旧会话，新会话按来源字段判定。
func continuationStartFor(s *chatState, threadID string) (continuationStartInfo, bool) {
	if s == nil {
		return continuationStartInfo{}, false
	}
	s.mu.Lock()
	hasMessages := len(s.messages) > 0
	s.mu.Unlock()
	if hasMessages {
		return continuationStartInfo{}, false
	}
	return continuationStartInfoFor(s, threadID)
}

// continuationStartInfoFor 解析来源引导卡片所需的信息，不关心会话是否已有消息：
// Hero 与停靠两种模式共用它，前者额外要求会话为空。新会话按来源字段判定，标题前缀仅用于兼容旧会话；
// 字段为空时保留标题前缀解析及转发上下文回退逻辑。
func continuationStartInfoFor(s *chatState, threadID string) (continuationStartInfo, bool) {
	if s == nil {
		return continuationStartInfo{}, false
	}
	var (
		forkedFromThreadID  string
		forkedFromMessageID string
		sourceTitle         string
		sourceInThreads     bool
	)
	s.mu.Lock()
	for _, th := range s.threads {
		if th.ID == threadID {
			forkedFromThreadID = th.ForkedFromThreadID
			forkedFromMessageID = th.ForkedFromMessageID
			break
		}
	}
	if forkedFromThreadID != "" {
		for _, th := range s.threads {
			if th.ID == forkedFromThreadID {
				sourceTitle = th.Title
				sourceInThreads = true
				break
			}
		}
	}
	s.mu.Unlock()

	if forkedFromThreadID != "" {
		label := locale.T("tlContinuedFrom")
		if forkedFromMessageID != "" {
			label = locale.T("tlBranchedFrom")
		}
		targetThreadID := ""
		if sourceInThreads {
			targetThreadID = forkedFromThreadID
		}
		source := strings.TrimSpace(sourceTitle)
		if source == "" {
			fc, loaded := s.loadedForwardedContext(threadID)
			if loaded {
				source = strings.TrimSpace(fc.SourceTitle)
			}
		}
		if source == "" {
			return continuationStartInfo{}, false
		}
		return continuationStartInfo{
			Label:          label,
			SourceTitle:    source,
			DisplayTitle:   truncateContinuationSourceTitle(source),
			TargetThreadID: targetThreadID,
		}, true
	}

	title, projectID := s.continuationThreadTitle(threadID)
	source, label, ok := parseContinuationStartTitle(title)
	if !ok {
		fc, loaded := s.loadedForwardedContext(threadID)
		if !loaded || strings.TrimSpace(fc.SourceTitle) == "" {
			return continuationStartInfo{}, false
		}
		source, label = strings.TrimSpace(fc.SourceTitle), locale.T("tlContinuedFrom")
	}
	return continuationStartInfo{
		Label:          label,
		SourceTitle:    source,
		DisplayTitle:   truncateContinuationSourceTitle(source),
		TargetThreadID: s.continuationTargetThread(threadID, projectID, source),
	}, true
}

// continuationThreadTitle 返回会话标题与所属项目。
func (s *chatState) continuationThreadTitle(threadID string) (title, projectID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Title, th.ProjectID
		}
	}
	return "", ""
}

// continuationTargetThread 在同一项目内按来源标题找到原会话，供「打开原会话」按钮跳转。
func (s *chatState) continuationTargetThread(threadID, projectID, sourceTitle string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID || th.Title != sourceTitle {
			continue
		}
		if projectID != "" && th.ProjectID != projectID {
			continue
		}
		return th.ID
	}
	return ""
}

func getForwardedContextState(s *chatState) *forwardedContextState {
	forwardedContextStateMu.Lock()
	defer forwardedContextStateMu.Unlock()
	st, ok := forwardedContextStates[s]
	if !ok {
		st = &forwardedContextState{
			contexts: make(map[string]ForwardedContext),
			loaded:   make(map[string]bool),
			inflight: make(map[string]bool),
			expanded: make(map[string]bool),
		}
		forwardedContextStates[s] = st
	}
	return st
}

// releaseForwardedContextState 在窗口关闭时丢弃该会话的转发上下文缓存，与头部状态同步释放。
func releaseForwardedContextState(s *chatState) {
	forwardedContextStateMu.Lock()
	defer forwardedContextStateMu.Unlock()
	delete(forwardedContextStates, s)
}

// loadForwardedContext 在后台拉取会话带入的转发上下文并按 threadID 缓存。
// 渲染路径不能做同步 RPC：这里只起一次 goroutine，inflight 防止每帧重复发起；
// 拉取失败或没有上下文都记为已加载，不再重试。
func (s *chatState) loadForwardedContext(threadID string) {
	if threadID == "" || s.client == nil {
		return
	}
	st := getForwardedContextState(s)
	st.mu.Lock()
	if st.loaded[threadID] || st.inflight[threadID] {
		st.mu.Unlock()
		return
	}
	st.inflight[threadID] = true
	st.mu.Unlock()

	go func() {
		fc, ok, err := s.client.ThreadForwardedContext(context.Background(), threadID)
		st.mu.Lock()
		delete(st.inflight, threadID)
		st.loaded[threadID] = true
		if err == nil && ok {
			st.contexts[threadID] = fc
		} else {
			delete(st.contexts, threadID)
		}
		st.mu.Unlock()
		s.publishTimeline()
		s.invalidate()
	}()
}

// loadedForwardedContext 读取已加载的转发上下文；第二个返回值表示是否已加载完成。
func (s *chatState) loadedForwardedContext(threadID string) (ForwardedContext, bool) {
	st := getForwardedContextState(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.loaded[threadID] {
		return ForwardedContext{}, false
	}
	return st.contexts[threadID], true
}

func parseForwardedTurns(content string) []forwardedTurn {
	var turns []forwardedTurn
	var role string
	var lines []string
	flush := func() {
		if role == "" {
			return
		}
		text := strings.TrimSpace(strings.Join(lines, "\n"))
		if text == "[trimmed]" {
			text = "…"
		} else if strings.HasSuffix(text, "\n[trimmed]") {
			text = strings.TrimSuffix(text, "[trimmed]") + "…"
		}
		turns = append(turns, forwardedTurn{Role: role, Text: text})
		lines = nil
	}
	previousBlank := true
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSuffix(line, "\r")
		newRole := ""
		if previousBlank && line == "User:" {
			newRole = "user"
		} else if previousBlank && line == "Assistant:" {
			newRole = "assistant"
		} else if strings.HasPrefix(line, "[…") && strings.HasSuffix(line, "…]") {
			newRole = "omitted"
		}
		if newRole != "" {
			flush()
			role = newRole
			if role == "omitted" {
				turns = append(turns, forwardedTurn{Role: role, Text: line})
				role = ""
			}
		} else if role != "" {
			lines = append(lines, line)
		}
		previousBlank = strings.TrimSpace(line) == ""
	}
	flush()
	if len(turns) == 0 {
		return []forwardedTurn{{Role: "assistant", Text: strings.TrimSpace(content)}}
	}
	return turns
}

func splitForwardedTail(turns []forwardedTurn) (earlier, tail []forwardedTurn) {
	if len(turns) == 0 {
		return nil, nil
	}
	start := len(turns) - 1
	for i := len(turns) - 1; i >= 0; i-- {
		if turns[i].Role == "user" {
			start = i
			break
		}
	}
	return turns[:start], turns[start:]
}

// forwardedContextExpanded 返回卡片的展开状态：用户点击过就按用户的来，否则用模式默认值。
func (s *chatState) forwardedContextExpanded(threadID string, defaultExpanded bool) bool {
	st := getForwardedContextState(s)
	st.mu.Lock()
	defer st.mu.Unlock()
	if v, ok := st.expanded[threadID]; ok {
		return v
	}
	return defaultExpanded
}

// toggleForwardedContext 切换卡片展开状态，并按会话记住用户的选择。
func (s *chatState) toggleForwardedContext(threadID string, defaultExpanded bool) {
	st := getForwardedContextState(s)
	st.mu.Lock()
	cur := defaultExpanded
	if v, ok := st.expanded[threadID]; ok {
		cur = v
	}
	st.expanded[threadID] = !cur
	st.mu.Unlock()
	s.mu.Lock()
	s.expandedRev++
	s.mu.Unlock()
	s.publishTimeline()
	s.invalidate()
}

// renderContinuationStartCard 在空转发/分叉会话的空态位置渲染居中的来源引导卡片，
// 返回是否渲染了卡片：渲染后调用方不再展示通用的新会话引导。
func renderContinuationStartCard(s *chatState, threadID string) bool {
	info, ok := continuationStartFor(s, threadID)
	if !ok {
		// 标题被改过的空转发会话解析不到前缀：也试一次加载，加载成功后下一帧按来源标题显示。
		if _, loaded := s.loadedForwardedContext(threadID); !loaded {
			s.loadForwardedContext(threadID)
		}
		return false
	}
	return renderContinuationContextCard(s, info)
}

// renderContinuationContextCard 渲染无带入内容时的来源卡片。
func renderContinuationContextCard(s *chatState, info continuationStartInfo) bool {
	key := "continuation-start"

	ui.Column().Key(key+"-card").
		Style(style.Width(style.Fill), style.MaxWidth(continuationStartCardMaxWidth), style.AlignSelf(style.Center), style.Align(style.Start), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusXL), style.Padding(Space5), style.Gap(Space4), style.Margin(0, 0, 22, 0)).
		Children(func() {
			// 来源标题过长时用 tooltip 展示完整标题。
			header := ui.Row().Key(key+"-header").
				Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center))
			header.Children(func() {
				ui.Icon(IconGitBranch()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Accent))
				label := locale.T("tlOriginWithTitle", "label", info.Label, "title", info.DisplayTitle)
				origin := ui.Text(label).
					Style(style.Grow(1), style.FontSize(scaledFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				if info.DisplayTitle != info.SourceTitle {
					// 标题被截断时用 tooltip 补回完整原文，卡片宽度不必为长标题让步。
					origin.Tooltip(info.SourceTitle)
				}
			})

			if info.TargetThreadID != "" {
				renderOpenOriginalThreadButton(s, key, info.TargetThreadID)
			}
		})
	return true
}

// renderOpenOriginalThreadButton 渲染「打开原会话」按钮：点击切回来源会话。
func renderOpenOriginalThreadButton(s *chatState, key, targetThreadID string) {
	ui.Row().Key(key + "-actions").Style(style.Margin(2, 0, 0, 0)).Children(func() {
		Button(ButtonOpts{
			Key:     key + "-open-original-btn",
			Text:    locale.T("tlOpenOriginalChat"),
			Variant: ButtonSecondary,
			Size:    ControlMD,
			OnClick: func() {
				s.selectThread(targetThreadID)
			},
		})
	})
}

// renderTerminalOriginCard 在接续终端会话的首屏（已有 SessionID 且暂无消息）展示居中的来源卡片。
func renderTerminalOriginCard(s *chatState, threadID string) bool {
	if s == nil || threadID == "" || stewardSelected(s, threadID) {
		return false
	}
	s.mu.Lock()
	hasMessages := len(s.messages) > 0
	th, ok := s.threadSnapshotLocked(threadID)
	projectID := ""
	if ok {
		projectID = s.threadProjectIDLocked(threadID, th)
	}
	isBranch := s.resumedTerminalBranches[threadID]
	s.mu.Unlock()
	if hasMessages || !ok || th.IsHelper || th.ForkedFromThreadID != "" || strings.TrimSpace(th.SessionID) == "" {
		return false
	}

	var previewTurns []TerminalTurn
	if agent := terminalPreviewAgent(th.Provider); agent != "" {
		previewTurns = s.terminalOriginPreviewTurns(threadID, projectID, agent, strings.TrimSpace(th.SessionID))
	}

	title := strings.TrimSpace(th.Title)
	if title == "" {
		title = th.SessionID
	}
	agentName := terminalSessionAgentName(th.Provider)
	icon := IconTerminal()
	label := locale.T("cmpTerminalOriginContinue", "title", title)
	meta := agentName
	if isBranch {
		icon = IconGitBranch()
		label = locale.T("cmpTerminalOriginBranch", "title", title)
		meta = locale.T("cmpTerminalOriginBranchMeta", "agent", agentName)
	}

	ui.Column().Key("terminal-origin-card").
		Style(
			style.Width(style.Fill),
			style.MaxWidth(continuationStartCardMaxWidth),
			style.AlignSelf(style.Center),
			style.Align(style.Start),
			style.Background(style.Palette.Surface),
			style.BorderWidth(Hairline),
			style.BorderColor(style.Palette.Border),
			style.Radius(RadiusXL),
			style.Padding(Space5),
			style.Gap(Space2),
			style.Margin(0, 0, Space6, 0), motionListItem(),
		).
		Children(func() {
			ui.Row().Key("terminal-origin-header").
				Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Accent))
					origin := ui.Text(label).
						Style(style.Grow(1), style.FontSize(scaledFontBind(TypeBody)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"))
					origin.Tooltip(title)
				})

			ui.Row().Key("terminal-origin-meta").
				Style(style.Padding(0, 0, 0, Space7), style.Align(style.Center)).
				Children(func() {
					ui.Text(meta).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				})

			if len(previewTurns) > 0 {
				ui.Column().Key("terminal-origin-preview-"+threadID).
					Style(style.Width(style.Fill), style.Padding(0, 0, 0, Space7), style.Gap(Space2), motionListItem()).
					Children(func() {
						for _, turn := range previewTurns {
							fontSizeFn := scaledFontBind(TypeFootnote)
							color := style.Palette.TextMuted
							if turn.Role == "user" {
								fontSizeFn = scaledFontBind(TypeBody)
								color = style.Palette.Text
							}
							ui.Text(turn.Text).
								Style(style.Width(style.Fill), style.MinWidth(0), style.FontSize(fontSizeFn), style.TextColor(color), style.MaxLines(3), style.Ellipsis("…"))
						}
					})
			}
		})
	return true
}

// renderHostEventCard 渲染宿主事件消息：这类消息以 Role user 落库，但不是用户自己说的话，
// 所以不套用户气泡，也不给编辑、重发、回退等操作，而是一张整宽卡片。
func renderHostEventCard(s *chatState, m Message) ui.Element {
	return ui.Column().Key("msg-host-event-"+m.ID).
		Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.AlignSelf(style.Center), style.Align(style.Start), style.Background(style.Palette.Surface), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(RadiusXL), style.Padding(Space4, Space5, Space4, Space5), style.Gap(Space3), style.Margin(0, 0, 22, 0)).
		Children(func() {
			ui.Row().Key("msg-host-event-meta-"+m.ID).Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
				ui.Icon(IconSparkles()).Style(style.Width(timelineContextMetaIconSize), style.Height(timelineContextMetaIconSize), style.TextColor(style.Palette.TextMuted.Alpha(0.7)))
				if at, ok := messageTime(m); ok {
					ui.Text(formatRelativeTime(at)).
						Style(style.FontSize(scaledFontBind(FontSizeRelativeTime)), style.TextColor(style.Palette.TextMuted.Alpha(0.85)))
				}
			})
			// 正文与普通消息一致：同样的字号、行高与可选中，只是没有气泡底色。
			ui.Text(swarmStripNoticePrefix(m.Text)).
				Style(style.Width(style.Fill), style.FontSize(scaledFontBind(TypeBody)), style.LineHeight(1.45), style.TextColor(style.Palette.Text)).Selectable()

		})
}
