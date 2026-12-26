package mcodeui

import (
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"mcode/internal/locale"
	"mcode/internal/remote"
)

// FormatThreadMentionLink 生成会话引用链接；标题中的 ']' 与换行替换为空格，避免破坏链接结构。
func FormatThreadMentionLink(title, threadID string) string {
	clean := strings.NewReplacer("]", " ", "\r", " ", "\n", " ").Replace(title)
	return "[@" + clean + "](" + remote.ThreadMentionScheme + threadID + ")"
}

// recentThreadMentionItems 构造 @ 补全里的会话候选：同一项目、排除当前会话，按 UpdatedAt 倒序，
// 标题按 query 做大小写不敏感包含过滤（query 为空不过滤），最多返回 limit 条。
// now 预留给调用方注入时钟；Detail 复用 formatRelativeTime，其内部以 time.Now() 为基准。
func recentThreadMentionItems(threads []Thread, projectID, excludeID, query string, now time.Time, limit int) []completionItem {
	if limit <= 0 {
		limit = 5
	}
	q := strings.ToLower(strings.TrimSpace(query))
	matched := make([]Thread, 0, len(threads))
	for _, th := range threads {
		if th.ID == excludeID || th.ProjectID != projectID {
			continue
		}
		if q != "" && !strings.Contains(strings.ToLower(th.Title), q) {
			continue
		}
		matched = append(matched, th)
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].UpdatedAt.After(matched[j].UpdatedAt) })
	if len(matched) > limit {
		matched = matched[:limit]
	}

	items := make([]completionItem, 0, len(matched))
	for _, th := range matched {
		title := th.Title
		if title == "" {
			title = locale.T("tlUntitledChat")
		}
		items = append(items, completionItem{
			Label:    title,
			Detail:   formatRelativeTime(th.UpdatedAt),
			Insert:   "@" + strings.Map(mentionTitleRune, title),
			ThreadID: th.ID,
			Icon:     "thread",
		})
	}
	return items
}

// mentionTitleRune 把标题中的空白字符替换为 '_'，保证插入草稿的引用是单个 token。
func mentionTitleRune(r rune) rune {
	if unicode.IsSpace(r) {
		return '_'
	}
	return r
}

// linkThreadMentions 把正文里的 @标题 引用替换为 mcode://thread 链接；被引用会话的资料块由宿主拼接。
// mentions 的 key 是草稿中的插入文本（形如 "@标题"），value 是会话 ID；
// titleOf 返回会话原标题，为空时回退到 key 去掉 '@'。
func linkThreadMentions(text string, mentions map[string]string, titleOf func(id string) string) string {
	keys := make([]string, 0, len(mentions))
	for key := range mentions {
		if key != "" && strings.Contains(text, key) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return text
	}
	// 长 key 先替换，避免短 key 是长 key 前缀时误伤。
	sort.Slice(keys, func(i, j int) bool {
		if len(keys[i]) != len(keys[j]) {
			return len(keys[i]) > len(keys[j])
		}
		return keys[i] < keys[j]
	})
	links := make(map[string]string, len(keys))
	quoted := make([]string, 0, len(keys))
	for _, key := range keys {
		title := titleOf(mentions[key])
		if title == "" {
			title = strings.TrimPrefix(key, "@")
		}
		links[key] = FormatThreadMentionLink(title, mentions[key])
		quoted = append(quoted, regexp.QuoteMeta(key))
	}
	// 单次扫描原文替换（keys 已按长度降序，正则交替取最左优先），
	// 避免短 key 命中已生成链接里的标题文本而破坏链接。
	return regexp.MustCompile(strings.Join(quoted, "|")).ReplaceAllStringFunc(text, func(m string) string { return links[m] })
}
