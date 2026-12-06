// 用户消息及附件的渲染。
package mcodeui

import (
	"fmt"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	timelineUserWarnIconSize      float32 = 18
	timelineUserFileIconSize      float32 = 11
	timelineUserExpandChevronSize float32 = 10
)

// userCollapseLimits 返回当前会话的折叠阈值（行数、字数）。
func userCollapseLimits(s *chatState) (maxLines, maxRunes int) {
	if s != nil && s.embeddedBee {
		return userCollapseEmbeddedLines, userCollapseEmbeddedRunes
	}
	return userCollapseLines, userCollapseRunes
}

// shouldCollapseUserText 判断用户消息正文是否应默认折叠（超过 maxLines 行或 maxRunes 个字符）。
func shouldCollapseUserText(text string, maxLines, maxRunes int) bool {
	if strings.Count(text, "\n")+1 > maxLines {
		return true
	}
	return utf8.RuneCountInString(text) > maxRunes
}

// userPromptPreview 生成长提问折叠时的预览文本，按普通会话的默认阈值截断。
// 保留这个签名给本文件之外的调用点（如 timeline_mention_test.go）使用。
func userPromptPreview(text string) string {
	return userPromptPreviewWithLimits(text, userCollapseLines, userCollapseRunes)
}

// userPromptPreviewWithLimits 取前 maxLines 行、且不超过 maxRunes 个字符作为预览。
// 不再补省略号（折叠提示交给气泡里的展开胶囊）；按字数截断时尽量退到最后一个空白处，
// 避免断在半个词中间，退不到就硬切。
func userPromptPreviewWithLimits(text string, maxLines, maxRunes int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}
	preview := strings.Join(lines, "\n")
	runes := []rune(preview)
	if len(runes) <= maxRunes {
		return preview
	}
	cut := runes[:maxRunes]
	// 最多往回退 40 个字符找空白，再多就会把预览缩得太短。
	for i := len(cut) - 1; i > 0 && len(cut)-i <= 40; i-- {
		if unicode.IsSpace(cut[i]) {
			cut = cut[:i]
			break
		}
	}
	return strings.TrimRightFunc(string(cut), unicode.IsSpace)
}

// userHiddenLineCount 返回折叠后被藏起来的行数：原文行数减预览行数，最小为 0。
// 为 0 表示只因字数折叠，预览行数没变。
func userHiddenLineCount(text, preview string) int {
	hidden := strings.Count(text, "\n") - strings.Count(preview, "\n")
	if hidden < 0 {
		return 0
	}
	return hidden
}

// userBubbleColor 保证气泡和渐隐终点使用相同底色。
func userBubbleColor() style.Color {
	return ThemeUserMessageBackground()
}

func isUserMessageExpanded(msgID string) bool {
	if msgID == "" {
		return false
	}
	userMsgExpandedMu.Lock()
	defer userMsgExpandedMu.Unlock()
	return userMsgExpanded[msgID]
}

func toggleUserMessageExpanded(s *chatState, msgID string) {
	if msgID == "" {
		return
	}
	userMsgExpandedMu.Lock()
	userMsgExpanded[msgID] = !userMsgExpanded[msgID]
	userMsgExpandedMu.Unlock()
	if s != nil {
		s.holdChatPlace()
		s.publishTimeline()
		s.invalidate()
	}
}

// isImageMedia 判断媒体是否为图片。
func isImageMedia(media MessageMedia) bool {
	if isDirectoryMime(media.MimeType) {
		return false
	}
	if isAllowedImageMime(media.MimeType) || strings.HasPrefix(strings.ToLower(media.MimeType), "image/") {
		return true
	}
	ext := strings.ToLower(filepath.Ext(media.Name))
	if ext == ".png" || ext == ".jpg" || ext == ".jpeg" || ext == ".gif" || ext == ".webp" {
		return true
	}
	if media.Width > 0 && media.Height > 0 {
		return true
	}
	return false
}

// renderUserMessageAttachments 在用户气泡顶部渲染附件条：图片媒体加载好缩略图后显示可点击
// 放大的预览图，加载中显示转圈占位卡，加载失败显示可点击重试的失败占位卡；
// PDF、docx、zip 等非图片媒体只显示文件胶囊，不做内容预览。
func renderUserMessageAttachments(s *chatState, m Message) {
	if len(m.Media) == 0 {
		return
	}

	threadID := selectedThreadIDSnapshot(s)

	ui.Row().Key("msg-user-attachments-"+m.ID).
		Style(style.Gap(Space2), style.Padding(Space0, 0, Space1, 0), style.Wrap(true), style.Align(style.Center)).
		Children(func() {
			for i, med := range m.Media {
				idx := i
				media := med
				name := media.Name
				if !isImageMedia(media) {
					// 非图片附件不会解码或加载缩略图，只在图片之后补一个文件胶囊。
					renderUserMessageFileCapsule(s, threadID, m, idx, media)
					continue
				}
				if name == "" {
					name = "image"
				}
				if _, ok := s.client.(messageMediaReader); !ok || media.ID == "" || threadID == "" {
					// 客户端不支持读取消息媒体或缺少 ID，缩略图永远不会就绪，保持回形针胶囊。
					renderUserMessageFileCapsule(s, threadID, m, idx, media)
					continue
				}
				type userMediaAttachKey struct {
					ready  bool
					failed bool
					err    string
				}
				ui.DynamicOn(func() userMediaAttachKey {
					if s != nil {
						_ = s.timelineMessageMediaSignal().Get()
					}
					if cachedMessageMedia(s, threadID, m.ID, media.ID, "thumb") != nil {
						return userMediaAttachKey{ready: true}
					}
					state, errText := messageMediaStatus(threadID, m.ID, media.ID, "thumb")
					return userMediaAttachKey{failed: state == messageMediaFailed, err: errText}
				}, func(st userMediaAttachKey) {
					if !st.ready {
						// 缩略图未就绪：加载中与加载失败各用一张可区分的占位卡。
						renderUserMessageImagePlaceholder(s, m, idx, media, threadID, name)
						return
					}
					thumb := cachedMessageMedia(s, threadID, m.ID, media.ID, "thumb")
					if thumb == nil {
						renderUserMessageImagePlaceholder(s, m, idx, media, threadID, name)
						return
					}
					// 缩略图最大 160×160，按原始比例等比缩小。
					w, h := imageSourceSize(thumb)
					if w <= 0 || h <= 0 {
						// 位图尺寸未知时退回消息自带的宽高比。
						w, h = float32(media.Width), float32(media.Height)
					}
					imgStyle := style.Of(
						style.MaxWidth(160),
						style.MaxHeight(160),
						style.Radius(RadiusMD),
						style.BorderWidth(1),
						style.BorderColor(ThemeBorder()),
						style.Cursor(style.CursorPointer),
					)
					if w > 0 && h > 0 {
						imgStyle = style.Of(imgStyle, style.AspectRatio(w/h))
					}
					thumbSrc := thumb
					ui.Image(func() ui.ImageSource { return thumbSrc }).
						Key(fmt.Sprintf("msg-user-attach-%s-%d", m.ID, idx)).
						Style(imgStyle).
						Label(name).
						Tooltip(name).
						OnClick(func() {
							setImagePreview(s, &imagePreviewState{
								src:  thumbSrc,
								alt:  name,
								full: &messageMediaRef{threadID: threadID, messageID: m.ID, mediaID: media.ID},
							})
							prefetchMessageMedia(s, threadID, m.ID, media.ID, "full")
						})
				})
			}
		})
}

// userAttachmentPlaceholderSize 计算图片附件占位卡（加载中/加载失败）的尺寸。
// 与成功时的缩略图同一规则：最长边 160，按消息自带的宽高比等比缩小，宽高未知时 160×160；
// 两侧再夹一个最小边长，避免极端比例把「图片加载失败」「点击重试」这两行字压没。
func userAttachmentPlaceholderSize(med MessageMedia) (float32, float32) {
	const maxSide float32 = 160
	const minSide float32 = 48
	w, h := float32(med.Width), float32(med.Height)
	if w <= 0 || h <= 0 {
		return maxSide, maxSide
	}
	if w >= h {
		w, h = maxSide, maxSide*h/w
	} else {
		w, h = maxSide*w/h, maxSide
	}
	if w < minSide {
		w = minSide
	}
	if h < minSide {
		h = minSide
	}
	return w, h
}

// renderUserMessageImagePlaceholder 在缩略图未就绪时渲染与缩略图同尺寸的占位卡：
// 加载中显示转圈；失败时用危险色描边，中间一个告警图标加「图片加载失败」「点击重试」，
// 整张卡可点击，点击后清掉失败缓存让下一帧重新加载；悬停提示给出文件名与错误文本。
func renderUserMessageImagePlaceholder(s *chatState, m Message, idx int, med MessageMedia, threadID, name string) {
	key := fmt.Sprintf("msg-user-attach-%s-%d", m.ID, idx)
	w, h := userAttachmentPlaceholderSize(med)
	state, errText := messageMediaStatus(threadID, m.ID, med.ID, "thumb")

	if state == messageMediaFailed {
		tip := name
		if errText != "" {
			tip = name + "\n" + errText
		}
		ui.Row().Key(key).
			Style(
				style.Gap(Space1),
				style.Width(w),
				style.Height(h),
				style.Radius(RadiusMD),
				style.Justify(style.Center),
				style.Align(style.Center),
				style.Background(ThemeDanger().Alpha(0.06)),
				style.BorderWidth(1),
				style.BorderColor(ThemeDanger()),
				style.Cursor(style.CursorPointer),
			).
			Label(locale.T("tlImageRetryLabel")).
			Tooltip(tip).
			OnClick(func() {
				retryMessageMedia(s.uiContext(), threadID, m.ID, med.ID, "thumb")
				s.publishTimeline()
				s.invalidate()
			}).
			Children(func() {
				ui.Column().Key(key+"-failed").
					Style(style.Align(style.Center), style.Gap(Space0)).
					Children(func() {
						ui.Icon(IconAlertTriangle()).Style(style.Width(timelineUserWarnIconSize), style.Height(timelineUserWarnIconSize), style.TextColor(ThemeDanger()))
						ui.Text(locale.T("tlImageLoadFailed")).
							Style(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeDanger()))
						ui.Text(locale.T("tlClickToRetry")).
							Style(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
					})
			})
		return
	}

	ui.Row().Key(key).
		Style(
			style.Gap(Space1),
			style.Width(w),
			style.Height(h),
			style.Radius(RadiusMD),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.Background(ThemeHover()),
			style.BorderWidth(1),
			style.BorderColor(ThemeBorder()),
		).
		Label(name).
		Tooltip(name).
		Children(func() {
			LoadingIndicator(nil, "", 18, ThemeSecondaryText())
		})
}

// renderUserMessageFileCapsule 在用户气泡顶部为非图片附件渲染文件胶囊：
// 显示文件图标与文件名（或解析出的工作区引用路径），完整名称放 hover 提示，
// 挂上右键菜单，左键点击打开只读附件预览弹窗。
func renderUserMessageFileCapsule(s *chatState, threadID string, m Message, idx int, med MessageMedia) {
	prefetchTimelineAttachmentRef(s, threadID, m.ID, med)
	ref := cachedTimelineAttachmentRef(threadID, m.ID, med.ID)
	name := timelineFileCapsuleDisplayName(med, ref)
	isDir := med.Path != "" && isDirectoryMime(med.MimeType)
	label := locale.T("tlPreviewAttachment", "name", name)
	if isDir {
		label = locale.T("tlOpenFolder", "name", name)
	}
	row := ui.Row().Key(fmt.Sprintf("msg-user-attach-%s-%d", m.ID, idx)).
		Style(style.Gap(Space2), style.Padding(Space0, Space3, Space0, Space3), style.Radius(RadiusLG), style.Background(ThemeHover()), style.BorderWidth(1), style.BorderColor(ThemeBorder()), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(label).
		Tooltip(name).
		OnClick(func() {
			if isDir {
				openTimelinePathAttachment(s, med.Path, fileManagerOpenDefault)
				return
			}
			openTimelineAttachmentPreview(s, threadID, m, idx)
		}).
		ContextMenu(timelineFileCapsuleMenu(s, threadID, m, med))
	row.Children(func() {
		icon := IconFile()
		if isDir {
			icon = IconFolder()
		}
		ui.Icon(icon).Style(style.Width(timelineUserFileIconSize), style.Height(timelineUserFileIconSize), style.TextColor(ThemeSecondaryText()))
		ui.Text(truncateAttachmentName(name, 18)).
			Style(style.FontSize(scaledFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
	})
}

// shouldAnimateMessageEnter 判断消息是否播放入场动画：只有第一次出现、且时间戳距今不到
// messageEnterWindow 的完成态消息才播；流式输出中的助手消息等完成态再补播一次。
func shouldAnimateMessageEnter(seen bool, msgTime, now time.Time, streaming bool) bool {
	if seen || streaming || msgTime.IsZero() {
		return false
	}
	return now.Sub(msgTime) < messageEnterWindow
}

// beginMessageEnter 判定这条消息本帧是否播入场动画，并把判定结果记进登记表，
// 保证同一条消息只播一次：流式中的助手消息只记「流式中出现过」，完成态再补播一次；
// 登记表超过上限就整表清空重建（清空后旧消息早已超出时间窗，不会重播）。
func (s *chatState) beginMessageEnter(m Message, streaming bool, now time.Time) bool {
	if s == nil || m.ID == "" {
		return false
	}
	msgTime, _ := messageTime(m)
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, seen := s.seenMsgIDs[m.ID]; seen {
		return false
	}
	if streaming {
		if len(s.streamedMsgIDs) >= messageEnterCap {
			s.streamedMsgIDs = make(map[string]struct{})
		}
		s.streamedMsgIDs[m.ID] = struct{}{}
		return false
	}
	_, streamed := s.streamedMsgIDs[m.ID]
	delete(s.streamedMsgIDs, m.ID)
	animate := streamed || shouldAnimateMessageEnter(false, msgTime, now, false)
	if len(s.seenMsgIDs) >= messageEnterCap {
		s.seenMsgIDs = make(map[string]struct{})
	}
	s.seenMsgIDs[m.ID] = struct{}{}
	return animate
}

// messageEnterStyle 把消息入场进度应用到基础样式上，保留调用方的宽度/对齐等布局样式。
func messageEnterStyle(base style.Attr, anim *ui.Animated) style.Attr {
	if anim == nil {
		return base
	}
	k := anim.Get()
	return style.Of(base, style.Y((1-k)*messageEnterShift), style.Opacity(k))
}

// animateMessageEnter 给消息行挂入场动画：Y 方向从 messageEnterShift 上落到 0、透明度从 0 淡入到 1。
func animateMessageEnter(el ui.Element, msgID string, play bool) ui.Element {
	if !play || reduceMotionPeek() {
		return el
	}
	anim := motionEnter(0)
	return el.Style(style.Dynamic(func() style.Attr {
		k := anim.Get()
		return style.Of(style.Y((1-k)*messageEnterShift), style.Opacity(k))
	}))
}

var userMentionThreadsSnapshot = mentionThreadsSnapshot

// renderUserMessage 渲染靠右对齐的用户气泡。
// 超过折叠阈值（普通会话 8 行 / 600 字，子代理嵌入会话 5 行 / 400 字）时只显示预览：
// 正文底部渐隐，气泡内右下角给「展开 · 还有 N 行」胶囊；展开后同一位置改为「收起」，
// 操作栏里也补一个「收起」。若带图片附件在顶部展示缩略图条。
// 就地编辑中时原位改为多行输入框（见 timeline_menu.go 的 inlineEditState）。
func renderUserMessage(s *chatState, m Message) ui.Element {
	editingMemo := ui.NewMemo(func() *inlineEditState {
		if s != nil {
			_ = s.timelineInlineEditSignal().Get()
		}
		if st, ok := inlineEditOf(s); ok && st.msgID == m.ID {
			return st
		}
		return nil
	})
	return ui.Column().Key("msg-user-slot-" + m.ID).
		Style(style.Width(style.Fill)).
		Children(func() {
			ui.Show(func() bool { return editingMemo.Get() != nil }, func() {
				if st := editingMemo.Peek(); st != nil {
					renderUserMessageInlineEdit(s, m, st)
				}
			}, func() {
				renderUserMessageBubble(s, m)
			})
		})
}

func renderUserMessageBubble(s *chatState, m Message) ui.Element {
	c := ui.Current()
	enter := s.beginMessageEnter(m, false, c.Now())

	maxLines, maxRunes := userCollapseLimits(s)
	collapsible := shouldCollapseUserText(m.Text, maxLines, maxRunes)
	expandedFn := func() bool {
		if !collapsible {
			return false
		}
		if s != nil {
			_ = s.timelineUserExpandedSignal().Get()
		}
		return isUserMessageExpanded(m.ID)
	}

	var enterAnim *ui.Animated
	if enter && !reduceMotionPeek() {
		enterAnim = motionEnter(0)
	}
	baseRowStyle := style.Of(style.Width(style.Fill), style.Justify(style.End))
	row := ui.Row().Key("msg-user-" + m.ID).Style(style.Dynamic(func() style.Attr {
		return messageEnterStyle(baseRowStyle, enterAnim)
	})).ContextMenu(messageContextMenu(s, m))
	// 整行 hover 或键盘焦点进入：指针停在这个消息行上，或键盘聚焦其中按钮时，操作栏据此显隐
	rowHovered := ui.NewSignal(false)
	row.OnHover(func(in bool) { rowHovered.Set(in) })

	row.Children(func() {
		ui.Spacer()
		ui.Column().Key("msg-user-box-"+m.ID).Style(style.Align(style.End), style.Gap(Space1), style.MinWidth(0), style.MaxWidth(userBubbleMaxWidth(s))).Children(func() {
			// 顶部图片附件缩略图条
			renderUserMessageAttachments(s, m)

			// 保留用户气泡自身的对齐与间距。
			bubble := ui.Column().Key("msg-user-bubble-"+m.ID).
				Style(style.Align(style.End), style.Gap(Space1), style.MinWidth(0), style.MaxWidth(style.Percent(100)), style.Padding(Space4, Space5), style.Radius(RadiusLG), style.Background(userBubbleColor()))
			bubble.Children(func() {
				// 正文包一层，方便把渐隐层错定在正文底部（而不是气泡底部，那里是胶囊）。
				// MaxWidthPercent(100)：气泡是 AlignItems(End) 的列，子元素不拉伸，只按固有宽度排版，
				// 固有宽度又是 min-content（最长不可断词）算的；含超宽表格行、长行内代码的正文
				// min-content 远大于气泡宽度，展开后会按那个宽度排版并因右对齐而向左溢出气泡。
				// 用百分比上限把正文宽度压回气泡内容宽度，随气泡/窗口变窄一起缩小。
				body := ui.Column().Key("msg-user-body-"+m.ID).Style(style.Align(style.End), style.MaxWidth(style.Percent(100))).Selectable()
				body = body.ContextMenu(messageContextMenuWithSelection(s, m, func() []ui.SelectedText {
					return body.SelectedTexts()
				}))
				body.Children(func() {
					renderUserBodyText := func(displayText string) {
						// 正文里命中当前会话列表的 @会话引用渲染为可点击胶囊，其余文本原样渲染；不含 '@' 时跳过快照与拆分。
						var segments []mentionSegment
						if strings.Contains(displayText, "@") {
							segments = splitThreadMentions(displayText, userMentionThreadsSnapshot(s))
						}
						if hasThreadMention(segments) {
							renderUserMentionParagraph(s, m, segments)
						} else {
							ui.Text(displayText).
								Style(style.MaxWidth(style.Percent(100)), style.FontSize(scaledFont(TypeBody)), style.LineHeight(1.45), style.TextColor(ThemePrimaryText()))
						}
					}
					if !collapsible {
						renderUserBodyText(m.Text)
						return
					}
					previewText := userPromptPreviewWithLimits(m.Text, maxLines, maxRunes)
					ui.Show(expandedFn, func() {
						renderUserBodyText(m.Text)
					}, func() {
						renderUserBodyText(previewText)
						// 折叠态在正文底部叠一层渐隐：左右负偏移越过气泡内边距，和气泡内框对齐；
						// PassThrough 让指针落到底下的文字上，不影响选中。
						fadeColor := userBubbleColor()
						ui.Box().Key("msg-user-fade-"+m.ID).
							Style(style.Position(style.Absolute), style.Left(-Space5), style.Right(-Space5), style.Bottom(0), style.Height(userFadeHeight), ui.GradientFill(&ui.LinearGradient{
								Angle: 180,
								From:  fadeColor.Alpha(0),
								To:    fadeColor,
							})).
							PassThrough(true)
					})
				})

				// 气泡内右下角的展开/收起胶囊
				if collapsible {
					hiddenLines := userHiddenLineCount(m.Text, userPromptPreviewWithLimits(m.Text, maxLines, maxRunes))
					renderUserMessageToggle(s, m, expandedFn, hiddenLines)
				}
			})

			// 气泡下方的操作栏：复制原文与就地修改；展开时长消息再多一个「收起」，
			// 这样滚到长消息底部也能收起；最后是「⋯」更多菜单，条目与右键菜单完全一致。
			// 与助手操作栏一样默认隐藏、hover 这一行才显示，
			// 隐藏时只把不透明度置零以保留占位。
			copyKey := "copy-btn-" + m.ID
			bar := ui.Row().Key("msg-user-actions-" + m.ID).Style(style.Dynamic(func() style.Attr {
				if s != nil {
					_ = s.timelineCopyFeedbackSignal().Get()
				}
				st := style.Of(style.Align(style.Center), style.Gap(Space3), style.MaxWidth(style.Percent(100)), style.Wrap(true), style.Justify(style.End))
				if !messageActionBarVisible(rowHovered.Get() || row.FocusWithin(), copyFeedbackActive(copyKey, time.Now())) {
					st = style.Of(st, style.Opacity(0))
				}
				return st
			}))
			bar.Children(func() {
				renderCopyMessageButton(s, m, copyKey)
				renderEditMessageButton(s, m)
				ui.Show(func() bool { return collapsible && expandedFn() }, func() {
					renderUserMessageCollapseButton(s, m)
				})
				renderMessageMoreButton(s, m)
			})
		})
	})

	return row
}

// renderUserMessageToggle 渲染用户气泡内右下角的展开/收起胶囊：
// 折叠态显示「展开 · 还有 N 行」（只因字数折叠时显示「展开全文」）加向下 chevron，展开态显示「收起」加向上 chevron。
func renderUserMessageToggle(s *chatState, m Message, expandedFn func() bool, hiddenLines int) {
	labelFn := func() string {
		if expandedFn() {
			return locale.T("tlCollapse")
		}
		if hiddenLines > 0 {
			return locale.T("tlExpandMoreLines", "count", hiddenLines)
		}
		return locale.T("tlExpandFull")
	}

	ui.ButtonBase().Key("msg-user-toggle-"+m.ID).
		Label(labelFn).
		Tooltip(labelFn).
		Style(
			style.Padding(Space0, Space3),
			style.Radius(RadiusMD),
			style.Background(ThemePrimaryText().Alpha(0.06)),
			style.Hover(style.Background(ThemePrimaryText().Alpha(0.12))),
			style.Cursor(style.CursorPointer),
		).
		OnClick(func() {
			toggleUserMessageExpanded(s, m.ID)
		}).
		Children(func() {
			ui.Row().Key("msg-user-toggle-row-"+m.ID).Style(style.Gap(Space1), style.Align(style.Center)).Children(func() {
				ui.Text(labelFn).
					Style(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
				ui.Icon(IconChevronDown()).Style(style.Dynamic(func() style.Attr {
					var chevron float32 // 0 表示 chevron 向下，180 表示向上
					if expandedFn() {
						chevron = 180
					}
					return style.Of(style.Width(timelineUserExpandChevronSize), style.Height(timelineUserExpandChevronSize), style.TextColor(ThemeSecondaryText()), style.Rotate(chevron))
				}))
			})
		})
}

// renderUserMessageCollapseButton 渲染用户消息操作栏里的「收起」按钮，样式与 renderEditMessageButton 一致。
func renderUserMessageCollapseButton(s *chatState, m Message) {
	ui.ButtonBase().Key("msg-user-collapse-"+m.ID).
		Label(locale.T("tlCollapse")).
		Tooltip(locale.T("tlCollapsePromptTooltip")).
		Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(ThemeHover())).
		OnClick(func() {
			toggleUserMessageExpanded(s, m.ID)
		}).
		Children(func() {
			ui.Row().Key("msg-user-collapse-row-"+m.ID).Style(style.Gap(Space1), style.Align(style.Center)).Children(func() {
				ui.Icon(IconChevronDown()).Style(style.Width(timelineUserFileIconSize), style.Height(timelineUserFileIconSize), style.TextColor(ThemeSecondaryText()), style.Rotate(180))
				ui.Text(locale.T("tlCollapse")).Style(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
			})
		})
}

// renderUserMessageInlineEdit 渲染用户消息的就地编辑框：预填原文的多行输入框，下方是取消与发送按钮。
// Esc 取消，⌘Enter 发送；发送后从该消息之前最近的助手最终答复分支出新会话并直接发送编辑后的文本。
func renderUserMessageInlineEdit(s *chatState, m Message, st *inlineEditState) ui.Element {
	draftSig := ui.NewSignal(st.draft)
	ui.WatchFunc(func() string {
		if s != nil {
			_ = s.timelineInlineEditSignal().Get()
		}
		return st.draft
	}, func(draft, _ string) {
		if draft != draftSig.Peek() {
			draftSig.Set(draft)
		}
	}, nil)
	ui.Effect(func() {
		st.draft = draftSig.Get()
	})
	submit := func() {
		s.submitInlineEdit(st.msgID, draftSig.Peek())
	}

	lineH := scaledFont(TypeBody) * 1.45
	minH := 2*lineH + 2*Space3
	maxH := 8*lineH + 2*Space3

	return ui.Row().Key("msg-user-edit-"+m.ID).Style(style.Width(style.Fill), style.Justify(style.End)).Children(func() {
		ui.Spacer()
		ui.Column().Key("msg-user-edit-box-"+m.ID).Style(style.Align(style.End), style.Gap(Space2), style.Width(style.Fill), style.MaxWidth(userBubbleMaxWidth(s))).Children(func() {
			ui.TextArea(draftSig).
				OnTextKey(func(k ui.TextKey) bool {
					st.draft = k.Text()
					if k.Key == ui.KeyEscape && k.Mods == 0 {
						cancelInlineEdit(s)
						return true
					}
					if k.Key == ui.KeyEnter && (k.Mods&ui.Cmd != 0 || k.Mods&ui.Super != 0) {
						submit()
						return true
					}
					return false
				}).
				Key("msg-user-edit-input-"+m.ID).
				Style(
					style.FontSize(scaledFont(TypeBody)),
					style.LineHeight(1.45),
					style.TextColor(ThemePrimaryText()),
					style.Background(ThemeSurface()),
					style.BorderWidth(1),
					style.BorderColor(ThemeBorder()),
					style.Radius(RadiusLG),
					style.Padding(Space3, Space4),
					style.Width(style.Fill),
					style.MinHeight(minH),
					style.MaxHeight(maxH),
				).
				AutoFocus()

			ui.Row().Key("msg-user-edit-actions-"+m.ID).Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
				ui.Text(locale.T("tlInlineEditHint", "shortcut", shortcutDisplay("⌘Enter"))).Style(style.FontSize(scaledFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
				ui.Spacer()
				Button(ButtonOpts{
					Key:     "msg-user-edit-cancel-" + m.ID,
					Text:    locale.T("commonCancel"),
					Label:   locale.T("tlInlineEditCancelLabel"),
					Variant: ButtonSecondary,
					Size:    ControlMD,
					OnClick: func() {
						cancelInlineEdit(s)
					},
				})
				Button(ButtonOpts{
					Key:     "msg-user-edit-send-" + m.ID,
					Text:    locale.T("tlSend"),
					Label:   locale.T("tlInlineEditSendLabel"),
					Variant: ButtonPrimary,
					Size:    ControlMD,
					OnClick: func() {
						submit()
					},
				})
			})
		})
	})
}
