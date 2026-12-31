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

// recentThreadMentionItems 构造 @ 补全里的同项目会话候选：排除当前会话、临时空白会话与子代理会话，
// 按 UpdatedAt 倒序，标题按 query 过滤，最多返回 limit 条。
func recentThreadMentionItems(threads []Thread, projectID, excludeID, query string, now time.Time, limit int) []completionItem {
	if limit <= 0 {
		limit = 5
	}
	sources := mentionThreadSources(threads, nil, "")
	matches := remote.FilterAndRankMentionThreads(sources, projectID, excludeID, projectID, query, limit)
	return mentionThreadItemsFromMatches(matches, false)
}

func mentionThreadSources(threads []Thread, projects []Project, stewardID string) []remote.MentionThreadSource {
	projectNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projectNames[p.ID] = remote.ProjectDisplayName(p.Name, p.Path)
	}
	sources := make([]remote.MentionThreadSource, 0, len(threads))
	for _, th := range threads {
		sources = append(sources, remote.MentionThreadSource{
			ID:             th.ID,
			ProjectID:      th.ProjectID,
			ProjectName:    projectNames[th.ProjectID],
			Title:          th.Title,
			UpdatedAt:      th.UpdatedAt,
			IsProvisional:  th.IsProvisional,
			IsHelper:       th.IsHelper,
			ParentThreadID: th.ParentThreadID,
			IsSteward:      stewardID != "" && th.ID == stewardID,
		})
	}
	return sources
}

func mentionThreadItemsFromMatches(matches []remote.MentionThreadMatch, showProjectBadge bool) []completionItem {
	items := make([]completionItem, 0, len(matches))
	for _, m := range matches {
		title := m.Title
		if title == "" {
			title = locale.T("tlUntitledChat")
		}
		updatedAt := formatRelativeTime(m.UpdatedAt)
		detail := updatedAt
		if showProjectBadge && !m.IsCurrentProject && m.ProjectName != "" {
			if updatedAt != "" {
				detail = m.ProjectName + " · " + updatedAt
			} else {
				detail = m.ProjectName
			}
		}
		items = append(items, completionItem{
			Label:       title,
			Detail:      detail,
			UpdatedAt:   updatedAt,
			Insert:      "@" + strings.Map(mentionTitleRune, title),
			ThreadID:    m.ID,
			ProjectID:   m.ProjectID,
			ProjectName: m.ProjectName,
			Icon:        "thread",
		})
	}
	return items
}

func mentionProjectItemsFromGroups(groups []remote.MentionProjectGroup) []completionItem {
	items := make([]completionItem, 0, len(groups))
	for _, g := range groups {
		name := strings.TrimSpace(g.ProjectName)
		if name == "" {
			name = g.ProjectID
		}
		updatedAt := formatRelativeTime(g.LatestUpdatedAt)
		items = append(items, completionItem{
			Label:          name,
			Detail:         locale.T("cmpMentionProjectChatsCount", "count", g.ThreadCount),
			UpdatedAt:      updatedAt,
			ProjectID:      g.ProjectID,
			ProjectName:    name,
			IsProject:      true,
			ThreadCount:    g.ThreadCount,
			ProjectThreads: g.RecentThreads,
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
