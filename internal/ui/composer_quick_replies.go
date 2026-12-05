package mcodeui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

// quickReplyItem 是快捷回复行的渲染项，与配置里的快捷回复一一对应：
// Label 是按钮上的文字，Message 是点击后填进草稿的正文（只填入、不发送）。
type quickReplyItem struct {
	Label   string
	Message string
}

// quickReplyMaxLabelRunes 是按钮文字的上限，与计划里的配置校验（label ≤ 40 字）一致；
// 超长时截断显示而不是丢掉整条，正文仍然完整填进草稿。
const quickReplyMaxLabelRunes = 40

// composerQuickReplyMaxWidth 是快捷回复胶囊的最大宽度，超长文本在胶囊内截断。
const composerQuickReplyMaxWidth float32 = 240

// quickRepliesFromConfig 读取配置里的快捷回复列表并做基础清洗。
func quickRepliesFromConfig(raw []config.QuickReply) []quickReplyItem {
	if len(raw) == 0 {
		return nil
	}
	items := make([]quickReplyItem, 0, len(raw))
	for _, item := range raw {
		if normalized, ok := normalizeQuickReplyItem(item.Label, item.Message); ok {
			items = append(items, normalized)
		}
	}
	return items
}

// decodeQuickReplies 把配置里的快捷回复列表解成渲染项并做基础清洗。
// 单独拿出来是为了在配置字段刚落地的过渡期也能测：传任意带 Label/Message 字段的切片都成立。
func decodeQuickReplies(value any) []quickReplyItem {
	data, err := json.Marshal(value)
	if err != nil {
		return nil
	}
	var raw []quickReplyItem
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	items := make([]quickReplyItem, 0, len(raw))
	for _, item := range raw {
		if normalized, ok := normalizeQuickReplyItem(item.Label, item.Message); ok {
			items = append(items, normalized)
		}
	}
	return items
}

func normalizeQuickReplyItem(label, message string) (quickReplyItem, bool) {
	message = strings.TrimSpace(message)
	if message == "" {
		return quickReplyItem{}, false
	}
	label = strings.TrimSpace(label)
	if label == "" {
		// 没填标签时退回正文首行，保证按钮上总有一句话可读。
		label = firstLineLabel(message)
	}
	label = truncateReplyLabel(label, quickReplyMaxLabelRunes)
	return quickReplyItem{Label: label, Message: message}, true
}

// truncateReplyLabel 按字符裁到 n 个，超出时补省略号。
func truncateReplyLabel(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	if n <= 1 {
		return string(runes[:n])
	}
	return string(runes[:n-1]) + "…"
}

// firstLineLabel 取正文首个非空行作为按钮文字。
func firstLineLabel(message string) string {
	for _, line := range strings.Split(message, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return message
}

// quickRepliesVisible 判断快捷回复行现在是否该出现：会话已经开始（有消息）、没有在跑轮次、
// 草稿为空且没有附件。只在“准备写新消息”的空闲时刻提示，不打断输入与执行。
func (s *chatState) quickRepliesVisible() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.sending || len(s.messages) == 0 || strings.TrimSpace(s.draft) != "" {
		return false
	}
	if len(s.attachments) > 0 {
		return false
	}
	threadID := s.selectedThreadID
	if threadID == "" {
		return false
	}
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			return !s.threads[i].IsRunning && !s.threads[i].SwarmBusy
		}
	}
	return false
}

// applyQuickReply 把快捷回复的正文填进草稿并请求下一帧聚焦输入框，不发送。
// 走与手动输入相同的同步路径（syncDraftTags + 草稿持久化），保证标签与草稿一致。
func (s *chatState) applyQuickReply(message string) {
	message = strings.TrimSpace(message)
	if s == nil || message == "" {
		return
	}
	s.mu.Lock()
	s.draft = message
	s.composerFocusRequest = true
	threadID := s.selectedThreadID
	s.mu.Unlock()
	s.syncDraftTags()
	if threadID != "" {
		s.noteComposerDraft(threadID, message)
	}
	s.publishComposerInput()
	s.invalidate()
}

// quickReplyItemsFor 返回当前会话该展示的快捷回复；渲染路径只认这一处，测试可以替换它。
// 配置里还没有该字段（设置页改动尚未落地）时视为未配置，整行不出现。
var quickReplyItemsFor = func(s *chatState) []quickReplyItem {
	settings := getChatSettings(s)
	if settings == nil {
		return nil
	}
	settings.cfgMu.Lock()
	replies := slices.Clone(settings.cfg.QuickReplies)
	settings.cfgMu.Unlock()
	return quickRepliesFromConfig(replies)
}

// renderQuickReplies 渲染输入卡片上方的快捷回复行；配置为空或当前不该显示时什么都不画。
func renderQuickReplies(s *chatState) {
	if s == nil || s.embeddedBee {
		return
	}
	type indexedQuickReply struct {
		idx  int
		item quickReplyItem
	}
	itemsMemo := ui.NewMemoFunc(func() []indexedQuickReply {
		_ = s.selectionSignal().Get()
		_ = s.catalogSignal().Get()
		_ = s.timelineSignal().Get()
		_ = s.composerInputSignal().Get()
		_ = s.composerAuxSignal().Get()
		if !s.quickRepliesVisible() {
			return nil
		}
		raw := quickReplyItemsFor(s)
		out := make([]indexedQuickReply, len(raw))
		for i, item := range raw {
			out[i] = indexedQuickReply{idx: i, item: item}
		}
		return out
	}, slices.Equal)

	ui.Show(func() bool { return len(itemsMemo.Get()) > 0 }, func() {
		ui.Row().Key("composer-quick-replies").
			Style(style.Wrap(true), style.Gap(Space3)).
			PassThrough(true).
			Children(func() {
				ui.For(itemsMemo.Get, func(entry indexedQuickReply) string {
					return fmt.Sprintf("%d\x00%s\x00%s", entry.idx, entry.item.Label, entry.item.Message)
				}, func(entry indexedQuickReply) {
					item := entry.item
					var btn ui.Element
					btn = ui.ButtonBase().Key(fmt.Sprintf("composer-quick-reply-%d", entry.idx)).
						Label(item.Label).
						Tooltip(item.Message).
						OnClick(func() {
							s.applyQuickReply(item.Message)
						})
					btn.Style(style.Dynamic(func() style.Attr {
						surface := ThemeSurface()
						hoverBg := buttonOverlay(surface, ThemeHover())
						return style.Of(
							style.Height(ControlLG),
							style.Radius(RadiusPill),
							style.Padding(0, Space4),
							style.MaxWidth(composerQuickReplyMaxWidth),
							style.Background(surface),
							style.BorderWidth(Hairline),
							style.BorderColor(ThemeBorder()),
							style.Hover(style.Background(hoverBg)), composerPressStyle(true),
						)
					}))
					btn.Children(func() {
						ui.Text(item.Label).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeFootnote)), style.MaxLines(1), style.TextColor(ThemeSecondaryText()))
							}))
					})
				})
			})
	})
}
