// 助手消息与思考内容的渲染。
package mcodeui

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/locale"
	"strings"
	"time"
)

// renderMessageItem 渲染单条时间线消息。
func renderMessageItem(s *chatState, m Message, liveID, lastLiveID string, isLastAssistant bool, hasUsage bool, turnUsage TokenUsage, turnDur time.Duration, suppressTurnEnd bool) ui.Element {
	switch {
	case m.Kind == stewardReplyKind:
		return renderStewardReply(s, m)
	case m.Kind == stewardDecisionKind:
		return renderStewardDecisionCard(s, m)
	case m.Kind == stewardDecisionAnswerKind:
		return ui.Element{}
	case m.Kind == stewardResultKind:
		return renderStewardResult(s, m, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
	case m.Role == "user" && m.Kind == hostEventKind:
		return renderHostEventCard(s, m)

	case m.Role == "user":
		return renderUserMessage(s, m)

	case m.Role == "error" || m.Kind == "error" || strings.HasPrefix(m.Role, "error"):
		return renderErrorMessage(s, m)

	case isReasoningMessage(m):
		if !isShowReasoningEnabled(s) {
			return ui.Element{}
		}
		return renderReasoningMessage(s, m, liveID, isLastAssistant, hasUsage, turnUsage, turnDur)

	case m.Role == "tool":
		return renderSingleToolItem(s, m)

	case m.Kind == splitSessionKind:
		return renderSplitDivider(m)

	case m.Kind == contextCompactedKind:
		return renderContextCompactedDivider(m)

	case m.Role == "system":
		return renderSystemMessage(s, m)

	default:
		// assistant 角色
		return renderAssistantMessage(s, m, liveID, lastLiveID, isLastAssistant, hasUsage, turnUsage, turnDur, suppressTurnEnd)
	}
}

// renderContextCompactedDivider 渲染「上下文已压缩」边界行：左右两条淡色横线夹一段灰色小字，
// 与分割线同一套克制样式。它只是界线，上面的历史照常显示、可以滚动回看。
func renderContextCompactedDivider(m Message) ui.Element {
	text := strings.TrimSpace(m.Text)
	if text == "" {
		text = locale.T("tlContextCompacted")
	}
	return ui.Row().Key("context-compacted-" + m.ID).
		Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space3, Margin: style.Pad(

			0, 0, 10, 0)}).
		Children(func() {
			ui.Box().Key("context-compacted-left-" + m.ID).
				Style(ui.Style{Height: style.Px(Hairline), Grow: 1, Background: ThemeDivider()})
			ui.Text(text).
				Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
			ui.Box().Key("context-compacted-right-" + m.ID).
				Style(ui.Style{Height: style.Px(Hairline), Grow: 1, Background: ThemeDivider()})
		})
}

// shouldShowAssistantActions 判断助手回复是否渲染 hover 操作栏：只有本回合最后一条助手回复、
// 非流式、正文非空且已完全显示时才渲染；同轮中间的回复只保留正文与右键菜单。
func shouldShowAssistantActions(m Message, isStreaming, isLastAssistant, revealed bool) bool {
	return isLastAssistant && !isStreaming && revealed && strings.TrimSpace(m.Text) != ""
}

// messageActionBarVisible 判断消息操作栏此刻是否显示：指针停在消息行上，或复制对勾反馈仍在
// 显示窗口内（刚复制完就把指针移开时，反馈不能被立刻藏起来）。
func messageActionBarVisible(rowHovered, copied bool) bool {
	return rowHovered || copied
}

// renderCopyMessageButton 渲染消息操作栏的复制按钮：自绘无边框浅底胶囊，点击把正文原文写入剪贴板，
// 1.4 秒内图标换成绿色对勾。助手回复与用户提问的操作栏共用这一个按钮。
func renderCopyMessageButton(s *chatState, m Message, key string) {
	copied := copyFeedbackActive(key, time.Now())
	CopyButton(CopyButtonProps{
		Key: key, Label: locale.T("commonCopy"), Tooltip: locale.T("tlCopyBodyTooltip"), Text: locale.T("commonCopy"), Copied: copied,
		Value: func() string { return m.Text }, OnCopy: func() { markCopyFeedback(s, key) },
	})
}

// stripSwarmFenceCached 返回去掉 swarm 派单代码块的正文，按消息 ID 缓存：
// 同一条消息每帧渲染时正文通常不变，而切行、小写比较、正则替换与拼接都要重做一遍；
// 浮窗同时打开多个时可见消息数成倍增长，这里是最直接的浪费。
func (s *chatState) stripSwarmFenceCached(m Message) string {
	if s == nil || m.ID == "" {
		return stripSwarmFence(m.Text)
	}
	s.mu.Lock()
	entry, ok := s.swarmFenceCache[m.ID]
	s.mu.Unlock()
	if ok && entry.src == m.Text {
		return entry.out
	}
	out := stripSwarmFence(m.Text)
	s.mu.Lock()
	if s.swarmFenceCache == nil {
		s.swarmFenceCache = make(map[string]swarmFenceEntry, swarmFenceCacheMax)
	} else if len(s.swarmFenceCache) >= swarmFenceCacheMax {
		s.swarmFenceCache = make(map[string]swarmFenceEntry, swarmFenceCacheMax)
	}
	s.swarmFenceCache[m.ID] = swarmFenceEntry{src: m.Text, out: out}
	s.mu.Unlock()
	return out
}

// renderAssistantMessage 渲染无气泡平铺、左对齐的助手 Markdown 回复（按 2.2、4.1 节）。
func renderAssistantMessage(s *chatState, m Message, liveID, lastLiveID string, isLastAssistant bool, hasUsage bool, turnUsage TokenUsage, turnDur time.Duration, suppressTurnEnd bool) ui.Element {
	c := ui.Current()
	m.Text = s.stripSwarmFenceCached(m)
	ensureCodeBlockContainer(s)
	isStreamingNow := liveID != "" && m.ID == liveID
	// 读上一帧记下的完全显示状态：头部与操作栏跟正文同帧渲染，晚一帧补上可以接受。
	revealed := s.assistantRevealed(m.ID)
	// 流式中先不播；IsFinal 一置位就算完成态，即便 liveID 还没切走也补播一次。
	enter := s.beginMessageEnter(m, isStreamingNow && !m.IsFinal, c.Now())

	col := ui.Column().Key("msg-md-" + m.ID).Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), Gap: Space1}).Selectable()
	col = col.ContextMenu(messageContextMenuWithSelection(s, m, func() []ui.SelectedText {
		return col.SelectedTexts()
	}))
	// 整行 hover 或键盘焦点进入：指针停在这条消息的正文、元信息或操作栏上，或键盘聚焦其中元素时，操作栏据此显隐
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	rowHovered := col.Hovered() || col.FocusWithin()

	col.Children(func() {
		// 最终回复上方的元信息行：模型图标、模型名、耗时与时间戳
		renderAssistantHeader(s, m, revealed)

		contentRevealed := renderAssistantContentWithMentions(s, m, isStreamingNow, lastLiveID)
		// 本会话里流式输出过的消息先记下「以流式状态渲染过」，正文显示完才露出时间与操作栏。
		s.markAssistantRevealed(m.ID, isStreamingNow || lastLiveID != "" && m.ID == lastLiveID, contentRevealed)

		// 助手回复下方淡色小图标操作栏（复制、分支、回报父会话、更多）：默认隐藏，hover 才显示。
		// 隐藏时只把不透明度置零，占位高度照旧，hover 时布局不跳动。
		lastLiveAssistant := lastLiveID != "" && m.ID == lastLiveID && s.lastAssistantPerTurn()[m.TurnIndex] == m.ID
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if shouldShowAssistantActions(m, isStreamingNow, isLastAssistant || lastLiveAssistant, revealed) {
			copyKey := "copy-btn-" + m.ID
			bar := ui.Row().Key("msg-actions-" + m.ID).
				Style(ui.Style{Align: style.Center, Gap: Space3, Margin: style.Pad(

					2, 0, 0, 0)})
			if !messageActionBarVisible(rowHovered, copyFeedbackActive(copyKey, time.Now())) {
				// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				bar.Opacity(0)
			}
			bar.Children(func() {
				renderCopyMessageButton(s, m, copyKey)

				// 分支按钮：确认后从这条回复分出新会话
				renderBranchActionButton(s, m)

				// 回报父会话按钮：只在子会话（Swarm bee）中显示
				if leadID := parentThreadID(s); leadID != "" {
					renderSendToParentButton(s, m, leadID)
				}

				// 更多按钮：弹出与右键完全同一个菜单
				renderMessageMoreButton(s, m)
			})
		}

		// 回合完成块：有折叠头时完成信息已经移到折叠头上，这条答复只保留改动文件卡片；
		// 没有折叠头（纯答复回合）才画完整的完成行。
		if suppressTurnEnd {
			renderTurnFilesCard(s, m)
		} else if !isStreamingNow && isLastAssistant && hasUsage {
			renderTurnFinishedBlock(s, m, turnUsage, turnDur)
		}
	})

	return animateMessageEnter(col, m.ID, enter)
}

// ensureCodeBlockContainer 为助手正文的 Markdown 代码块安装带语言标题栏与复制按钮的容器（只安装一次）。
// mygo 的 Markdown 组件不支持在渲染前拆出围栏代码块，但提供 Options.CodeBlock 钩子，用它包出标题栏即可，
// 流式渲染、语法高亮、横向滚动与选区复制都保持原样。
func ensureCodeBlockContainer(s *chatState) {
	if s.mdStaticOpts.CodeBlock != nil {
		return
	}
	renderer := func(b *markdown.CodeBlockView) {
		renderCodeBlockContainer(s, b)
	}
	s.mdStaticOpts.CodeBlock = renderer
	s.mdOpts.CodeBlock = renderer
}

// renderCodeBlockContainer 渲染围栏代码块：顶部标题栏左侧是语言名、右侧是复制按钮，正文走 mygo 的高亮块。
func renderCodeBlockContainer(s *chatState, b *markdown.CodeBlockView) {
	lang := strings.TrimSpace(b.Language)
	if lang == "" {
		lang = locale.T("tlCodeFallback")
	}
	key := fmt.Sprintf("code-block-%d", b.Index)

	ui.Column().Key(key).
		Direction(ui.LeftToRight).
		Style(ui.Style{AlignSelf: style.Stretch, Background: ThemeSurface(), BorderWidth: 1, BorderColor: ThemeBorder(), Radius: RadiusLG, Overflow: style.Clip}).
		Children(func() {
			ui.Row().Key(key + "-header").
				Style(ui.Style{Height: style.Px(codeBlockHeaderHeight), Align: style.Center, Padding: style.Pad(

					Space1, Space2), Background: ThemeHover(), Borders: style.Pad(

					0, 0, 1, 0), BorderColor: ThemeBorder()}).
				Children(func() {
					ui.Text(lang).Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText()}).Unselectable()
					ui.Spacer()
					copyKey := key + "-copy"
					copied := copyFeedbackActive(copyKey, time.Now())
					CopyButton(CopyButtonProps{
						Key: copyKey, Label: locale.T("tlCopyCode"), Tooltip: locale.T("tlCopyCode"), Text: locale.T("commonCopy"),
						Copied: copied, Disabled: b.Open, Value: b.Code,
						OnCopy: func() {
							markCopyFeedback(s, copyKey)
							s.setToast(locale.T("commonCopied"))
						},
					})
				})
			b.Body()
		})
}

// assistantMetaText 拼装助手回复头部的元信息文本：模型名、耗时（如 12s）与时间戳（HH:mm），空的部分省略。
func assistantMetaText(model string, duration time.Duration, at time.Time) string {
	parts := make([]string, 0, 3)
	if name := strings.TrimSpace(model); name != "" {
		parts = append(parts, name)
	}
	if duration > 0 {
		parts = append(parts, formatShortDuration(duration))
	}
	if !at.IsZero() {
		parts = append(parts, at.Local().Format("15:04"))
	}
	return strings.Join(parts, " · ")
}

// formatShortDuration 把耗时格式化为「12s」「1.2s」「2m 30s」这类短文本；
// 不足 10 秒保留一位小数，其余区间复用 formatDuration。
func formatShortDuration(d time.Duration) string {
	if d > 0 && d < 10*time.Second {
		return locale.T("tlDurationSubSec", "s", fmt.Sprintf("%.1f", d.Seconds()))
	}
	return formatDuration(d)
}

// assistantMetaSource 返回助手回复头部可用的元信息：供应商、模型名（缺省用供应商）与时间戳。
// UI 的消息结构不带时间戳：只有会话空闲时最后一条消息才能用会话更新时间近似出 HH:mm。
func assistantMetaSource(s *chatState, m Message) (provider, model string, at time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var th Thread
	found := false
	for _, t := range s.threads {
		if t.ID == s.selectedThreadID {
			th = t
			found = true
			break
		}
	}
	if !found {
		return "", "", time.Time{}
	}
	model = strings.TrimSpace(th.Model)
	if model == "" {
		model = strings.TrimSpace(th.Provider)
	}
	if !th.IsRunning && len(s.messages) > 0 && s.messages[len(s.messages)-1].ID == m.ID {
		at = th.UpdatedAt
	}
	return th.Provider, model, at
}

// renderAssistantHeader 渲染助手最终回复上方的供应商图标与时间戳：正文完全显示后才出现，
// 不在打字动画进行中途弹出来。
func renderAssistantHeader(s *chatState, m Message, revealed bool) {
	if !m.IsFinal || !revealed {
		return
	}
	provider, _, at := assistantMetaSource(s, m)
	// 模型由回合完成块按需显示。
	meta := assistantMetaText("", 0, at)
	if provider == "" && meta == "" {
		return
	}
	ui.Row().Key("msg-meta-" + m.ID).Style(ui.Style{Gap: Space2, Align: style.Center, Margin: style.Pad(0, 0, 2, 0)}).Children(func() {
		if provider != "" {
			renderProviderIcon(provider, 11)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if meta != "" {
			ui.Text(meta).Style(ui.Style{FontSize: scaledFont(TypeCaption), TextColor: ThemeSecondaryText()})
		}
	})
}

// reasoningHeaderLabel 返回思考行的标题文案：流式中显示「思考中…」，结束后显示「思考过程」。
func reasoningHeaderLabel(streaming bool) string {
	if streaming {
		return locale.T("tlThinkingLive")
	}
	return locale.T("tlThinkingDone")
}

// reasoningMarkdownOptions 返回独立思考行（基准字号 12）的 Markdown 配置。
func reasoningMarkdownOptions(s *chatState) *markdown.Options {
	return reasoningMarkdownOptionsAt(s, 12)
}

// toolBeatMarkdownOptions 返回工具组节拍内思考叙事（基准字号 13）的 Markdown 配置。
func toolBeatMarkdownOptions(s *chatState) *markdown.Options {
	return reasoningMarkdownOptionsAt(s, 13)
}

// reasoningMarkdownOptionsAt 返回指定基准字号的思考正文 Markdown 配置：小字号、次要文本色，其余留零值由 DefaultTheme 补齐。
// 这里只建一个稀疏主题并复用助手正文的代码块容器与揭示节奏，不整体复制 markdown.Options
// （它内部带 sync.Map 图片缓存，复制会触发 go vet 的 copylocks 且语义不正确）。
func reasoningMarkdownOptionsAt(s *chatState, baseSize float32) *markdown.Options {
	key := reasoningMarkdownKey{state: s, size: baseSize}
	reasoningMDOptsMu.Lock()
	opts := reasoningMDOpts[key]
	if opts == nil {
		opts = &markdown.Options{}
		reasoningMDOpts[key] = opts
	}
	reasoningMDOptsMu.Unlock()

	if opts.Theme == nil {
		opts.Theme = &markdown.Theme{
			FontSize:   baseSize,
			LineHeight: 1.45,
			Text:       ThemeSecondaryText(),
			Muted:      ThemeSecondaryText().Alpha(0.75),
		}
	}
	// 代码块跟随用户在设置里选择的等宽字体与字号（每帧同步，改动立即生效）
	if base := s.mdStaticOpts.Theme; base != nil {
		opts.Theme.Font, opts.Theme.CodeFont, opts.Theme.CodeSize = base.Font, base.CodeFont, base.CodeSize
	}
	// 思考正文字号同样跟随「文字大小」。
	opts.Theme.FontSize = scaledFont(baseSize)
	installMarkdownHooks(opts, s)
	opts.Reveal = s.mdOpts.Reveal
	return opts
}

// renderReasoningMessage 渲染单行可折叠的思考行（按 2.3 节）：默认折叠，流式时展开并显示「思考中…」，
// 展开图标带 90 度旋转动画，正文按助手正文的 Markdown 方式渲染，字号小、颜色为次要文本色。
// 关闭「自动折叠思考内容」开关后，非流式的思考行默认展开，由用户点击自行收起。
func renderReasoningMessage(s *chatState, m Message, liveID string, isLastAssistant bool, hasUsage bool, turnUsage TokenUsage, turnDur time.Duration) ui.Element {
	s.mu.Lock()
	userOpen := s.expandedReasoning[m.ID]
	s.mu.Unlock()

	open := userOpen
	isLive := liveID != "" && m.ID == liveID
	autoCollapse := isAutoCollapseReasoningEnabled(s)
	// 关闭自动折叠时默认展开，用户点击后翻转。
	if !autoCollapse && !isLive {
		open = !userOpen
	}

	if isLive {
		reasoningWasLiveMu.Lock()
		reasoningWasLive[m.ID] = true
		reasoningWasLiveMu.Unlock()
		open = true
	} else {
		// 刚结束流式输出的那一帧：用户正在往上翻时先保持展开，别把视线跳走。
		atEnd := s != nil && s.chatListState.AtEnd()
		atBottom := !shouldShowJumpToLatest(atEnd, -1)
		reasoningWasLiveMu.Lock()
		hold, forget := reasoningHoldOpen(reasoningWasLive[m.ID], autoCollapse, atBottom)
		if forget {
			delete(reasoningWasLive, m.ID)
		}
		reasoningWasLiveMu.Unlock()
		if hold {
			open = true
		}
	}

	// 标题行：显示「思考过程 · 要旨」，要旨取正文第一行（流式中取最后一行，说明当前在想什么），
	// 正文为空时只显示标题本身。所有会话都带上要旨，不再只限总管会话。
	headerText := reasoningHeaderTitle(m.Text, isLive)
	headerTooltip := headerText
	if full := reasoningHeadlineFull(m.Text, isLive); full != "" {
		headerTooltip = reasoningHeaderLabel(isLive) + " · " + full
	}

	// 展开/收起箭头：同一个右箭头按顺时针 90 度插值旋转成下箭头
	chevronTarget := float32(0)
	if open {
		chevronTarget = 90
	}

	thinkLabel := locale.T("tlThinkingExpand")
	if open {
		thinkLabel = locale.T("tlThinkingCollapse")
	}

	return ui.Column().Key("msg-reasoning-" + m.ID).Style(ui.Style{Width: style.Fill, MaxWidth: style.Px(timelineContentMaxWidth(s)), Gap: Space2}).Children(func() {
		// 单行指示条：淡色、可点击展开
		header := ui.Row().Key("think-header-" + m.ID).
			Style(ui.Style{Gap: Space2, Align: style.Center}).
			Label(thinkLabel).
			Tooltip(headerTooltip).
			OnClick(func() {
				if isLive {
					return
				}
				s.toggleReasoning(m.ID)
			})
		if !isLive {
			// TODO(mygo 1.0): .Cursor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			header.Cursor(style.CursorPointer).Focusable().Role(ui.RoleButton)
			focusRing(header)
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		chevronRotation := header.AnimateTo("think-chevron", chevronTarget, ui.Animation{Duration: animateDuration(motionUnfold), Ease: motionEaseStandard})
		header.Children(func() {
			ui.Icon(IconBrain()).Style(ui.Style{Width: 12, Height: 12, TextColor: ThemeSecondaryText()})
			label := ui.Text(headerText).Style(ui.Style{FontSize: scaledFont(TypeFootnote)})
			// 摘要只占一行，超出宽度尾端省略：不抢正文的垂直空间。
			// TODO(mygo 1.0): .TextColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .MinWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Ellipsis is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .MaxLines is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			label.MaxLines(1).Ellipsis("…").Shrink(1).MinWidth(0).
				TextColor(ThemeSecondaryText())
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			ui.Icon(IconChevronRight()).Style(ui.Style{Width: 11, Height: 11, TextColor: ThemeSecondaryText()}).Rotate(chevronRotation)
		})

		// 展开后正文左侧加发丝导引线并留出内边距，与助手正文一样走 Markdown 渲染（字号 12、次要文本色）；
		// 展开/收起统一走 motionUnfoldBody：高度从 0 长到渲染后的完整高度，收起时反向收拢。
		motionUnfoldBody("think-body-"+m.ID, open, func() {
			timelineGutter(ui.Column().Key("think-body-"+m.ID).Selectable().Style(ui.Style{Width: style.Fill}), Space2).Children(func() {
				if isLive {
					renderLiveMarkdown(s, m, reasoningMarkdownOptions(s))
				} else {
					markdown.View(m.Text, reasoningMarkdownOptions(s))
				}
			})
		})

		// 回合完成块：本回合的 token 统计挂在独立的完成块上
		if isLastAssistant && m.ID != liveID && hasUsage {
			renderTurnFinishedBlock(s, m, turnUsage, turnDur)
		}
	})
}
