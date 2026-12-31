package mcodeui

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/remote"
)

// mentionSegment 表示用户正文按 @会话引用 切开后的一个片段：纯文本，或命中当前会话列表的引用。
type mentionSegment struct {
	Text     string // 片段原文；命中引用时形如 "@标题" 或 "@会话ID"
	ThreadID string // 命中会话的 ID；纯文本片段为空
}

// splitThreadMentions 把用户正文按 @会话引用 切成片段。
// 优先解析跨项目通用的 Markdown 会话链接 [@标题](mcode://thread/<会话ID>)；
// 其余位置的 @ 后紧跟当前会话列表中的标题或会话 ID 即为命中（最长匹配优先）。
// 未命中的 @ 文本留在纯文本片段里，原样输出。
func splitThreadMentions(text string, threads []Thread) []mentionSegment {
	if text == "" {
		return nil
	}
	var out []mentionSegment
	start := 0 // 当前纯文本片段的起点
	for i := 0; i < len(text); {
		if text[i] == '[' && i+1 < len(text) && text[i+1] == '@' {
			if label, threadID, endIdx, ok := parseThreadMentionMarkdownLink(text, i); ok {
				if i > start {
					out = append(out, mentionSegment{Text: text[start:i]})
				}
				out = append(out, mentionSegment{Text: "@" + label, ThreadID: threadID})
				i = endIdx
				start = i
				continue
			}
		}
		if text[i] != '@' {
			i++
			continue
		}
		rest := text[i+1:]
		bestID, bestLen := "", 0
		for _, th := range threads {
			if th.Title != "" && len(th.Title) > bestLen && strings.HasPrefix(rest, th.Title) {
				bestID, bestLen = th.ID, len(th.Title)
			}
			if th.ID != "" && len(th.ID) > bestLen && strings.HasPrefix(rest, th.ID) {
				bestID, bestLen = th.ID, len(th.ID)
			}
		}
		if bestLen == 0 {
			i++
			continue
		}
		if i > start {
			out = append(out, mentionSegment{Text: text[start:i]})
		}
		out = append(out, mentionSegment{Text: text[i : i+1+bestLen], ThreadID: bestID})
		i += 1 + bestLen
		start = i
	}
	if start < len(text) || len(out) == 0 {
		out = append(out, mentionSegment{Text: text[start:]})
	}
	return out
}

// parseThreadMentionMarkdownLink 在 text[pos:] 解析形如 [@标题](mcode://thread/<ID>) 的会话引用链接。
func parseThreadMentionMarkdownLink(text string, pos int) (label, threadID string, endIdx int, ok bool) {
	if pos+2 >= len(text) || text[pos] != '[' || text[pos+1] != '@' {
		return "", "", 0, false
	}
	closeBracket := strings.IndexByte(text[pos+2:], ']')
	if closeBracket < 0 {
		return "", "", 0, false
	}
	bracketEnd := pos + 2 + closeBracket
	prefix := "(" + remote.ThreadMentionScheme
	if !strings.HasPrefix(text[bracketEnd+1:], prefix) {
		return "", "", 0, false
	}
	idStart := bracketEnd + 1 + len(prefix)
	closeParen := strings.IndexByte(text[idStart:], ')')
	if closeParen <= 0 {
		return "", "", 0, false
	}
	id := strings.TrimSpace(text[idStart : idStart+closeParen])
	if id == "" || strings.ContainsAny(id, " \t\r\n") {
		return "", "", 0, false
	}
	return text[pos+2 : bracketEnd], id, idStart + closeParen + 1, true
}

// hasThreadMention 判断片段列表里是否存在命中的 @会话引用。
func hasThreadMention(segments []mentionSegment) bool {
	for _, seg := range segments {
		if seg.ThreadID != "" {
			return true
		}
	}
	return false
}

// mentionThreadsSnapshot 返回当前会话所在项目的会话列表快照（持 s.mu），供 @会话引用解析使用：
// 与后端一致，只有同一项目下的会话才会被识别为引用；找不到当前会话时返回全部会话。
func mentionThreadsSnapshot(s *chatState) []Thread {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	projectID := ""
	for _, th := range s.threads {
		if th.ID == s.selectedThreadID {
			projectID = th.ProjectID
			break
		}
	}
	out := make([]Thread, 0, len(s.threads))
	for _, th := range s.threads {
		if projectID == "" || th.ProjectID == projectID {
			out = append(out, th)
		}
	}
	return out
}

// mentionThreadTitle 返回被引用会话的当前标题（会话已不存在时为空），用作胶囊的悬停提示。
func mentionThreadTitle(s *chatState, threadID string) string {
	if s == nil || threadID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Title
		}
	}
	return ""
}

// 会话引用预览浮层的尺寸上限。
const (
	// mentionPreviewWidth 是预览浮层的卡片宽度。
	mentionPreviewWidth float32 = 380
	// mentionPreviewMaxHeight 是预览浮层正文区的最大高度，窗口更矮时按窗口收窄。
	mentionPreviewMaxHeight float32 = 420
)

// mentionPreviewLine 是摘要「近期对话」里的一行，role 为展示用的角色名（用户/助手）。
type mentionPreviewLine struct {
	role, text string
}

// mentionPreviewDigest 是被引用会话的三段式摘要：目标（首条用户需求）、
// 近期对话与结论（最后一条助手答复），裁剪上限与发给模型的引用块一致。
type mentionPreviewDigest struct {
	loading    bool   // 正在从后端读取历史
	refreshing bool   // 保留缓存并在后台刷新
	missing    bool   // 读取失败后会话已不在列表里，视为已被删除
	err        string // 读取失败的原因
	goal       string
	recent     []mentionPreviewLine
	conclusion string
}

// mentionPreviewMu 保护下面几张表：胶囊浮层的开合状态、当前展开的那一枚、上一帧的关闭记录
// 与按会话 ID 缓存的摘要。
var (
	mentionPreviewMu        sync.Mutex
	mentionPreviewOpen      = map[string]bool{}
	mentionPreviewDismissed = map[string]bool{}
	mentionPreviewDigests   = map[string]*mentionPreviewDigest{}
	mentionPreviewActive    string // 当前允许展示浮层的胶囊 Key，保证同时只有一张浮层
	mentionPreviewRevision  = ui.NewSignal(uint64(0))
)

// mentionPreviewKey 返回一枚引用胶囊的稳定 Key：消息 ID 与片段序号的组合。
func mentionPreviewKey(msgID string, index int) string {
	return fmt.Sprintf("%s|%d", msgID, index)
}

// mentionPreviewState 读取胶囊浮层的开合状态与上一帧的关闭记录。
func mentionPreviewState(key string) (open, dismissed bool) {
	mentionPreviewMu.Lock()
	defer mentionPreviewMu.Unlock()
	return mentionPreviewOpen[key], mentionPreviewDismissed[key]
}

// mentionPreviewSetOpen 写入开合状态，并把展开的那一枚记为当前浮层，避免多张浮层同时展开。
func mentionPreviewSetOpen(key string, open bool) {
	mentionPreviewMu.Lock()
	defer mentionPreviewMu.Unlock()
	mentionPreviewOpen[key] = open
	if open {
		mentionPreviewActive = key
	} else if mentionPreviewActive == key {
		mentionPreviewActive = ""
	}
}

// mentionPreviewIsActive 判断某枚胶囊是否是当前允许展示浮层的那一枚。
func mentionPreviewIsActive(key string) bool {
	mentionPreviewMu.Lock()
	defer mentionPreviewMu.Unlock()
	return mentionPreviewActive == key
}

// mentionPreviewDigestOf 返回缓存的会话摘要，未读取过时返回 nil。
func mentionPreviewDigestOf(threadID string) *mentionPreviewDigest {
	mentionPreviewMu.Lock()
	defer mentionPreviewMu.Unlock()
	return mentionPreviewDigests[threadID]
}

// mentionThreadExists 判断被引用的会话是否仍在当前会话列表里。
func mentionThreadExists(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return true
		}
	}
	return false
}

// startMentionPreviewLoad 打开浮层时读取并缓存被引用会话的摘要。
func startMentionPreviewLoad(s *chatState, threadID string) {
	if s == nil || threadID == "" {
		return
	}
	mentionPreviewMu.Lock()
	cached := mentionPreviewDigests[threadID]
	if cached != nil && (cached.loading || cached.refreshing) {
		mentionPreviewMu.Unlock()
		return
	}
	if cached != nil && cached.err == "" {
		cached.refreshing = true
	} else {
		cached = nil
		mentionPreviewDigests[threadID] = &mentionPreviewDigest{loading: true}
	}
	mentionPreviewMu.Unlock()

	client := s.client
	go func() {
		digest := &mentionPreviewDigest{err: locale.T("tlMentionBackendUnavailable")}
		if client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if msgs, err := client.History(ctx, threadID); err != nil {
				digest = &mentionPreviewDigest{err: err.Error(), missing: !mentionThreadExists(s, threadID)}
			} else {
				digest = buildMentionPreviewDigest(msgs)
			}
		}
		mentionPreviewMu.Lock()
		if cached != nil && digest.err != "" {
			cached.refreshing = false
			digest = cached
		}
		mentionPreviewDigests[threadID] = digest
		mentionPreviewMu.Unlock()
		// 无已绑定窗口上下文时跳过全局信号写入，避免后台 goroutine 跨线程修改 reactive 状态。
		if c := s.uiContext(); c != nil {
			c.Post(func() {
				mentionPreviewRevision.Update(func(v uint64) uint64 { return v + 1 })
			})
		}
		s.publishTimeline()
		s.publishComposerCompletion()
		s.invalidate()
	}()
}

// buildMentionPreviewDigest 把会话历史归约为三段式摘要：目标取首条用户需求，
// 结论取最后一条助手答复，近期对话取两者之间最新的若干条。
func buildMentionPreviewDigest(msgs []Message) *mentionPreviewDigest {
	digest := &mentionPreviewDigest{}
	entries := make([]mentionPreviewLine, 0, len(msgs))
	goalIndex, conclusionIndex := -1, -1
	for _, m := range msgs {
		if m.Role != "user" && m.Role != "assistant" {
			continue
		}
		text := strings.TrimSpace(m.Text)
		if text == "" {
			continue
		}
		if m.Role == "user" {
			if goalIndex < 0 {
				goalIndex = len(entries)
			}
			entries = append(entries, mentionPreviewLine{role: locale.T("tlRoleUser"), text: text})
			continue
		}
		conclusionIndex = len(entries)
		entries = append(entries, mentionPreviewLine{role: locale.T("tlRoleAssistant"), text: text})
	}

	if goalIndex >= 0 {
		digest.goal = truncateRunes(entries[goalIndex].text, remote.MentionGoalLimit)
	}
	for i, entry := range entries {
		if i == goalIndex || i == conclusionIndex {
			continue
		}
		digest.recent = append(digest.recent, mentionPreviewLine{
			role: entry.role,
			text: truncateRunes(entry.text, remote.MentionRecentMessageLimit),
		})
	}
	if len(digest.recent) > remote.MentionRecentMessageCount {
		digest.recent = digest.recent[len(digest.recent)-remote.MentionRecentMessageCount:]
	}
	if conclusionIndex >= 0 {
		digest.conclusion = truncateRunes(entries[conclusionIndex].text, remote.MentionConclusionLimit)
	}
	return digest
}

// renderMentionPreview 渲染一枚引用胶囊的预览浮层：点击胶囊弹出，点外部或 Esc 收起。
// 浮层锚定在气泡段落上（胶囊是段落里的内联文本，无法单独作为锚点）。
// 开合状态在渲染结束后写回，关闭记录按帧刷新，避免收起后下一次点击被旧记录挡住
// （同 renderSwarmCapsule 的处理）。
func renderMentionPreview(s *chatState, anchor ui.Element, key string, seg mentionSegment) {
	c := ui.Current()
	sizeR := c.Size()
	readOpen := func() bool {
		open, _ := mentionPreviewState(key)
		return open && mentionPreviewIsActive(key)
	}
	openSig := ui.NewSignal(readOpen())
	ui.Watch(func() bool {
		if s != nil {
			_ = s.timelineMentionPreviewSignal().Get()
		}
		return readOpen()
	}, func(cur, _ bool) {
		if cur != openSig.Peek() {
			openSig.Set(cur)
		}
	})
	ui.Effect(func() {
		if !openSig.Get() && readOpen() {
			mentionPreviewMu.Lock()
			openedBefore := mentionPreviewOpen[key]
			mentionPreviewOpen[key] = false
			mentionPreviewDismissed[key] = openedBefore
			if mentionPreviewActive == key {
				mentionPreviewActive = ""
			}
			mentionPreviewMu.Unlock()
			if s != nil {
				s.publishTimeline()
				s.invalidate()
			}
		}
	})
	appPopover(anchor, openSig, func() {
		mentionPreviewSetOpen(key, false)
		if s != nil {
			s.publishTimeline()
			s.invalidate()
		}
	}, func() {
		type mentionPreviewStateKey struct {
			rev    uint64
			exists bool
		}
		maxHFn := func() float32 {
			h := max(160, sizeR.Get().Height-200)
			if h > mentionPreviewMaxHeight {
				return mentionPreviewMaxHeight
			}
			return h
		}
		card := ui.Column().Key("mention-preview-card-"+key).
			Style(
				style.Width(mentionPreviewWidth),
				style.Padding(Space4, Space5, Space4, Space5),
				style.Gap(Space3),
				style.Radius(RadiusLG),
				style.Background(style.Palette.Surface),
				style.BorderWidth(Hairline),
				style.BorderColor(style.Palette.Border),
				elevationShadowAttr(ElevPopover),
			)
		card.Children(func() {
			renderMentionPreviewHeader(s, seg)
			ui.DynamicOn(func() mentionPreviewStateKey {
				if s != nil {
					_ = s.catalogSignal().Get()
				}
				return mentionPreviewStateKey{
					rev:    mentionPreviewRevision.Get(),
					exists: mentionThreadExists(s, seg.ThreadID),
				}
			}, func(st mentionPreviewStateKey) {
				digest := mentionPreviewDigestOf(seg.ThreadID)
				switch {
				case !st.exists || (digest != nil && digest.missing):
					ui.Text(locale.T("tlMentionChatMissing")).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				case digest == nil || digest.loading:
					renderSkeletonRows("mention-preview-skeleton-"+key, 3, scaledFontPeek(TypeCaption)+scaledFontPeek(TypeFootnote)*1.45, Space3)
				case digest.err != "":
					ui.Text(locale.T("tlMentionLoadFailed", "err", digest.err)).
						Style(style.FontSize(scaledFontBind(TypeFootnote)), style.LineHeight(1.4), style.TextColor(style.Palette.Danger))
				default:
					renderMentionPreviewBody(key, digest, maxHFn)
				}
			})
			ui.Show(func() bool {
				if s != nil {
					_ = s.catalogSignal().Get()
				}
				return mentionThreadExists(s, seg.ThreadID)
			}, func() {
				renderMentionPreviewJump(s, key, seg, func() { openSig.Set(false) })
			})
		})
	})
}

// mentionThreadProjectName 返回被引用会话所属项目的展示名；若与当前会话同项目或无项目信息则返回空串。
func mentionThreadProjectName(s *chatState, threadID string) string {
	if s == nil || threadID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	curProjectID := s.projectIDForThreadLocked(s.selectedThreadID)
	targetProjectID := s.projectIDForThreadLocked(threadID)
	if targetProjectID == "" || targetProjectID == curProjectID {
		return ""
	}
	return s.projectNameByIDLocked(targetProjectID)
}

// renderMentionPreviewHeader 渲染浮层头部：被引用会话的当前标题；跨项目时展示所属项目名。
func renderMentionPreviewHeader(s *chatState, seg mentionSegment) {
	ui.Row().Key("mention-preview-header-"+seg.ThreadID).
		Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
		Children(func() {
			ui.Text(func() string {
				if s != nil {
					_ = s.catalogSignal().Get()
				}
				title := mentionThreadTitle(s, seg.ThreadID)
				if title == "" {
					title = strings.TrimPrefix(seg.Text, "@")
				}
				return title
			}).
				Style(style.FontSize(scaledFontBind(TypeBody)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Spacer()
			ui.Show(func() bool {
				if s != nil {
					_ = s.catalogSignal().Get()
				}
				return mentionThreadProjectName(s, seg.ThreadID) != ""
			}, func() {
				ui.Text(func() string {
					if s != nil {
						_ = s.catalogSignal().Get()
					}
					return mentionThreadProjectName(s, seg.ThreadID)
				}).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			})
		})
}

// renderMentionPreviewBody 渲染三段式摘要正文：目标、近期对话与结论，超出高度上限时内部滚动。
func renderMentionPreviewBody(key string, digest *mentionPreviewDigest, maxHFn func() float32) {
	if strings.TrimSpace(digest.goal) == "" && strings.TrimSpace(digest.conclusion) == "" && len(digest.recent) == 0 {
		ui.Text(locale.T("tlMentionEmpty")).Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
		return
	}
	ui.ScrollView().Key("mention-preview-scroll-"+key).Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return float32(maxHFn()) })).Children(func() {
		ui.Column().Key("mention-preview-body-"+key).Style(style.Width(style.Fill), style.Gap(Space3)).Children(func() {
			renderMentionPreviewSection(key+"-goal", locale.T("tlMentionGoal"), digest.goal)
			if len(digest.recent) > 0 {
				ui.Text(locale.T("tlMentionRecent")).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Accent))
				ui.Column().Key("mention-preview-recent-"+key).Style(style.Width(style.Fill), style.Gap(Space2)).Children(func() {
					for i, line := range digest.recent {
						ui.Column().Key(fmt.Sprintf("mention-preview-recent-%s-%d", key, i)).
							Style(style.Width(style.Fill), style.Gap(Space0)).
							Children(func() {
								ui.Text(line.role).
									Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
								ui.Text(line.text).
									Selectable().
									Style(style.FontSize(scaledFontBind(TypeFootnote)), style.LineHeight(1.4), style.TextColor(style.Palette.Text.Alpha(0.9)))
							})
					}
				})
			}
			renderMentionPreviewSection(key+"-conclusion", locale.T("tlMentionConclusion"), digest.conclusion)
		})
	})
}

// renderMentionPreviewSection 渲染摘要里的一段（标题 + 正文），内容为空时整段不占位。
func renderMentionPreviewSection(key, label, text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	ui.Column().Key("mention-preview-"+key).Style(style.Width(style.Fill), style.Gap(Space0)).Children(func() {
		ui.Text(label).
			Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Accent))
		ui.Text(text).
			Selectable().
			Style(style.FontSize(scaledFontBind(TypeFootnote)), style.LineHeight(1.45), style.TextColor(style.Palette.Text))
	})
}

// renderMentionPreviewJump 渲染浮层底部的「跳转到该会话」按钮：切换会话并收起浮层。
func renderMentionPreviewJump(s *chatState, key string, seg mentionSegment, onJumped func()) {
	btn := ui.ButtonBase().Key("mention-preview-jump-"+key).
		Label(locale.T("tlMentionJump")).
		Style(
			style.Radius(RadiusSM),
			style.Padding(Space1, Space3),
			style.Background(style.Palette.Accent.Alpha(0.14)),
			style.Hover(style.Background(style.Palette.Accent.Alpha(0.24))),
		)
	btn.OnClick(func() {
		if onJumped != nil {
			onJumped()
		}
		s.headerSelectThread(seg.ThreadID)
	})
	btn.Children(func() {
		ui.Text(locale.T("tlMentionJump")).
			Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Accent))
	})
}

// renderUserMentionParagraph 渲染带 @会话引用的用户气泡正文：引用是强调色调的圆角胶囊，
// 点击弹出该会话的摘要预览浮层，再由浮层里的「跳转到该会话」切换过去；悬停显示其当前标题。
// 底色、内边距与圆角由外层的用户气泡容器提供，这里只画段落本身，保证 mention 气泡与普通气泡外观一致。
// mygo 的段落只允许文本元素内联（非文本子元素会 panic），所以胶囊内不放图标，
// 浮层锚定在整段气泡上。
// MaxWidthPercent(100)：与普通正文同理，段落要压回气泡内容宽度，否则超宽段落会向左溢出气泡。
func renderUserMentionParagraph(s *chatState, m Message, segments []mentionSegment) {
	para := ui.RichText(func() {
		for i, seg := range segments {
			if seg.ThreadID == "" {
				if seg.Text != "" {
					ui.Text(seg.Text)
				}
				continue
			}
			key := mentionPreviewKey(m.ID, i)
			segCopy := seg
			ui.Text(seg.Text).
				Style(
					style.Padding(Hairline, Space1),
					style.TextColor(style.Palette.Accent),
					style.FontWeight(500),
					style.Background(style.Palette.Accent.Alpha(0.18)),
					style.Radius(RadiusSM),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(style.Palette.Accent.Alpha(0.24))),
				).
				OnClick(func() {
					open, dismissed := mentionPreviewState(key)
					// 浮层展开时点胶囊，PopoverBase 已先把状态置为关闭并把这次按下传给胶囊，
					// 这里不能反手再打开，否则会互相抵消（同 renderSwarmCapsule）。
					if !open && !dismissed {
						startMentionPreviewLoad(s, segCopy.ThreadID)
					}
					mentionPreviewSetOpen(key, !open && !dismissed)
					s.publishTimeline()
					s.invalidate()
				})
		}
	}).Style(style.MaxWidth(style.Percent(100)), style.FontSize(scaledFontBind(TypeBody)), style.LineHeight(1.45), style.TextColor(style.Palette.Text))

	for i, seg := range segments {
		if seg.ThreadID == "" {
			continue
		}
		key := mentionPreviewKey(m.ID, i)
		renderMentionPreview(s, para, key, seg)
	}
}
