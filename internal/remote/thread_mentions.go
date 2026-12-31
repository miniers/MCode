package remote

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"mcode/internal/remote/wire"
)

// MentionThreadSource 是参与 @ 会话检索与项目聚合的最小输入，宿主端与桌面端共用。
type MentionThreadSource struct {
	ID             string
	ProjectID      string
	ProjectName    string
	Title          string
	UpdatedAt      time.Time
	IsProvisional  bool
	IsHelper       bool
	ParentThreadID string
	IsArchived     bool
	IsSteward      bool
}

// MentionThreadMatch 是过滤与排序后的单个会话候选。
type MentionThreadMatch struct {
	ID               string
	ProjectID        string
	ProjectName      string
	Title            string
	UpdatedAt        time.Time
	IsCurrentProject bool
	Score            int
}

// MentionProjectGroup 是按活跃度聚合的项目目录行，供桌面端在「会话」页签下钻。
type MentionProjectGroup struct {
	ProjectID       string
	ProjectName     string
	ThreadCount     int
	LatestUpdatedAt time.Time
	RecentThreads   []MentionThreadMatch
}

// ProjectDisplayName 返回项目用于展示与检索的短名称：优先 Name，否则取 Path 末段。
func ProjectDisplayName(name, path string) string {
	if trimmed := strings.TrimSpace(name); trimmed != "" {
		return trimmed
	}
	if p := strings.TrimSpace(path); p != "" {
		if base := filepath.Base(p); base != "" && base != "." && base != string(filepath.Separator) {
			return base
		}
	}
	return ""
}

// ParseMentionThreadQuery 解析 `@` 会话查询：`项目名/关键词` 拆成项目筛选与标题关键词。
func ParseMentionThreadQuery(raw string) (projectFilter, keyword string) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", ""
	}
	if idx := strings.IndexByte(trimmed, '/'); idx > 0 {
		return strings.TrimSpace(trimmed[:idx]), strings.TrimSpace(trimmed[idx+1:])
	}
	return "", trimmed
}

func isEligibleMentionThread(src MentionThreadSource, excludeThreadID string) bool {
	if src.ID == "" || src.ID == excludeThreadID {
		return false
	}
	if src.IsArchived || src.IsProvisional || src.IsHelper || src.IsSteward || strings.TrimSpace(src.ParentThreadID) != "" {
		return false
	}
	return true
}

// mentionTextMatchScore 返回大小写不敏感匹配档位：0=精确, 1=前缀, 2=包含, 3=子序列。
func mentionTextMatchScore(query, target string) (int, bool) {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return 0, true
	}
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		return 0, false
	}
	switch {
	case t == q:
		return 0, true
	case strings.HasPrefix(t, q):
		return 1, true
	case strings.Contains(t, q):
		return 2, true
	case isRuneSubsequence(q, t):
		return 3, true
	default:
		return 0, false
	}
}

func isRuneSubsequence(query, target string) bool {
	qr := []rune(query)
	if len(qr) == 0 {
		return true
	}
	qi := 0
	for _, r := range target {
		if unicode.ToLower(r) == unicode.ToLower(qr[qi]) {
			qi++
			if qi == len(qr) {
				return true
			}
		}
	}
	return false
}

// FilterAndRankMentionThreads 过滤空白临时会话与子代理会话，并按当前项目、下钻范围与查询条件匹配排序。
func FilterAndRankMentionThreads(
	sources []MentionThreadSource,
	currentProjectID, excludeThreadID, scopeProjectID, query string,
	limit int,
) []MentionThreadMatch {
	if limit <= 0 {
		limit = 10
	}
	trimmedQuery := strings.TrimSpace(query)
	projectFilter, keyword := ParseMentionThreadQuery(trimmedQuery)

	matched := make([]MentionThreadMatch, 0, min(len(sources), limit))
	for _, src := range sources {
		if !isEligibleMentionThread(src, excludeThreadID) {
			continue
		}
		isCurrent := currentProjectID != "" && src.ProjectID == currentProjectID

		if scopeProjectID != "" {
			if src.ProjectID != scopeProjectID {
				continue
			}
			score := 0
			if trimmedQuery != "" {
				var ok bool
				score, ok = mentionTextMatchScore(trimmedQuery, src.Title)
				if !ok {
					continue
				}
			}
			matched = append(matched, MentionThreadMatch{
				ID:               src.ID,
				ProjectID:        src.ProjectID,
				ProjectName:      src.ProjectName,
				Title:            src.Title,
				UpdatedAt:        src.UpdatedAt,
				IsCurrentProject: isCurrent,
				Score:            score,
			})
			continue
		}

		// 未下钻且未输入关键词时，只列当前项目近期会话（无当前项目时退回全部）。
		if trimmedQuery == "" {
			if currentProjectID != "" && !isCurrent {
				continue
			}
			matched = append(matched, MentionThreadMatch{
				ID:               src.ID,
				ProjectID:        src.ProjectID,
				ProjectName:      src.ProjectName,
				Title:            src.Title,
				UpdatedAt:        src.UpdatedAt,
				IsCurrentProject: isCurrent,
				Score:            0,
			})
			continue
		}

		score, ok := scoreCrossProjectMention(src, isCurrent, projectFilter, keyword)
		if !ok {
			continue
		}
		matched = append(matched, MentionThreadMatch{
			ID:               src.ID,
			ProjectID:        src.ProjectID,
			ProjectName:      src.ProjectName,
			Title:            src.Title,
			UpdatedAt:        src.UpdatedAt,
			IsCurrentProject: isCurrent,
			Score:            score,
		})
	}

	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].Score != matched[j].Score {
			return matched[i].Score < matched[j].Score
		}
		if !matched[i].UpdatedAt.Equal(matched[j].UpdatedAt) {
			return matched[i].UpdatedAt.After(matched[j].UpdatedAt)
		}
		return matched[i].ID < matched[j].ID
	})
	if len(matched) > limit {
		matched = matched[:limit]
	}
	return matched
}

func scoreCrossProjectMention(src MentionThreadSource, isCurrent bool, projectFilter, keyword string) (int, bool) {
	crossPenalty := 0
	if !isCurrent {
		crossPenalty = 1
	}
	if projectFilter != "" {
		pScore, pOK := mentionTextMatchScore(projectFilter, src.ProjectName)
		if !pOK {
			return 0, false
		}
		if keyword == "" {
			return pScore*10 + crossPenalty, true
		}
		tScore, tOK := mentionTextMatchScore(keyword, src.Title)
		if !tOK {
			return 0, false
		}
		return pScore*10 + tScore*2 + crossPenalty, true
	}

	tScore, tOK := mentionTextMatchScore(keyword, src.Title)
	pScore, pOK := mentionTextMatchScore(keyword, src.ProjectName)
	if !tOK && !pOK {
		return 0, false
	}
	if tOK {
		switch tScore {
		case 0:
			return crossPenalty, true
		case 1:
			if isCurrent {
				return 2, true
			}
			return 4, true
		case 2:
			if isCurrent {
				return 3, true
			}
			return 5, true
		}
	}
	if pOK && pScore <= 2 {
		return 6 + pScore*2 + crossPenalty, true
	}
	if tOK {
		return 14 + crossPenalty, true
	}
	return 16 + crossPenalty, true
}

// GroupOtherMentionProjects 聚合除 currentProjectID 外的有效项目列表，按最近活跃时间倒序。
func GroupOtherMentionProjects(
	sources []MentionThreadSource,
	currentProjectID, excludeThreadID string,
	previewLimit int,
) []MentionProjectGroup {
	if previewLimit <= 0 {
		previewLimit = 7
	}
	byProject := make(map[string]*MentionProjectGroup)
	for _, src := range sources {
		if !isEligibleMentionThread(src, excludeThreadID) {
			continue
		}
		if src.ProjectID == "" || src.ProjectID == currentProjectID {
			continue
		}
		g := byProject[src.ProjectID]
		if g == nil {
			g = &MentionProjectGroup{
				ProjectID:   src.ProjectID,
				ProjectName: src.ProjectName,
			}
			byProject[src.ProjectID] = g
		} else if g.ProjectName == "" && src.ProjectName != "" {
			g.ProjectName = src.ProjectName
		}
		g.ThreadCount++
		if g.LatestUpdatedAt.IsZero() || src.UpdatedAt.After(g.LatestUpdatedAt) {
			g.LatestUpdatedAt = src.UpdatedAt
		}
		g.RecentThreads = append(g.RecentThreads, MentionThreadMatch{
			ID:               src.ID,
			ProjectID:        src.ProjectID,
			ProjectName:      src.ProjectName,
			Title:            src.Title,
			UpdatedAt:        src.UpdatedAt,
			IsCurrentProject: false,
		})
	}

	groups := make([]MentionProjectGroup, 0, len(byProject))
	for _, g := range byProject {
		sort.SliceStable(g.RecentThreads, func(i, j int) bool {
			if !g.RecentThreads[i].UpdatedAt.Equal(g.RecentThreads[j].UpdatedAt) {
				return g.RecentThreads[i].UpdatedAt.After(g.RecentThreads[j].UpdatedAt)
			}
			return g.RecentThreads[i].ID < g.RecentThreads[j].ID
		})
		if len(g.RecentThreads) > previewLimit {
			g.RecentThreads = g.RecentThreads[:previewLimit]
		}
		groups = append(groups, *g)
	}
	sort.SliceStable(groups, func(i, j int) bool {
		if !groups[i].LatestUpdatedAt.Equal(groups[j].LatestUpdatedAt) {
			return groups[i].LatestUpdatedAt.After(groups[j].LatestUpdatedAt)
		}
		return strings.ToLower(groups[i].ProjectName) < strings.ToLower(groups[j].ProjectName)
	})
	return groups
}

// SearchMentionThreads 按宿主统一规则检索可被 @ 引用的会话（支持跨项目与「项目名/关键词」语法）。
func (b *MemoryBackend) SearchMentionThreads(_ context.Context, p wire.RemoteThreadsMentionSearchParams) (wire.RemoteThreadsMentionSearchResult, error) {
	limit := p.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 50 {
		limit = 50
	}

	b.mu.Lock()
	projectNames := make(map[string]string, len(b.projects))
	for id, proj := range b.projects {
		projectNames[id] = ProjectDisplayName(proj.Name, proj.Path)
	}
	currentProjectID := strings.TrimSpace(p.ProjectID)
	if currentProjectID == "" && strings.TrimSpace(p.ExcludeThreadID) != "" {
		if td, ok := b.threads[p.ExcludeThreadID]; ok && td != nil {
			currentProjectID = td.summary.ProjectID
		}
	}
	sources := make([]MentionThreadSource, 0, len(b.threads))
	for _, td := range b.threads {
		if td == nil {
			continue
		}
		sum := b.summaryForPublishLocked(td)
		parentID := ""
		if sum.ParentThreadID != nil {
			parentID = *sum.ParentThreadID
		}
		updatedAt, _ := parseTime(sum.UpdatedAt)
		sources = append(sources, MentionThreadSource{
			ID:             sum.ID,
			ProjectID:      sum.ProjectID,
			ProjectName:    projectNames[sum.ProjectID],
			Title:          sum.Title,
			UpdatedAt:      updatedAt,
			IsProvisional:  sum.IsProvisional,
			IsHelper:       sum.IsHelper || td.isHelper,
			ParentThreadID: parentID,
			IsArchived:     sum.IsArchived,
			IsSteward:      sum.IsSteward || (b.stewardFeedID != "" && sum.ID == b.stewardFeedID),
		})
	}
	b.mu.Unlock()

	matches := FilterAndRankMentionThreads(sources, currentProjectID, p.ExcludeThreadID, p.ScopeProjectID, p.Query, limit)
	out := make([]wire.RemoteMentionThreadItem, len(matches))
	for i, m := range matches {
		updatedAtStr := ""
		if !m.UpdatedAt.IsZero() {
			updatedAtStr = m.UpdatedAt.UTC().Format(time.RFC3339Nano)
		}
		out[i] = wire.RemoteMentionThreadItem{
			ID:               m.ID,
			ProjectID:        m.ProjectID,
			ProjectName:      m.ProjectName,
			Title:            m.Title,
			UpdatedAt:        updatedAtStr,
			IsCurrentProject: m.IsCurrentProject,
		}
	}
	return wire.RemoteThreadsMentionSearchResult{Threads: out}, nil
}

func (d *Dispatcher) handleThreadsMentionsSearch(ctx context.Context, params json.RawMessage, replySuccess func(any) *wire.Response, replyErr func(int, string) *wire.Response, replyWithBackendErr func(error) *wire.Response) *wire.Response {
	var p wire.RemoteThreadsMentionSearchParams
	if len(strings.TrimSpace(string(params))) > 0 && strings.TrimSpace(string(params)) != "null" {
		if err := decodeStrict(params, &p); err != nil {
			return replyErr(wire.InvalidParams, "Invalid params: "+err.Error())
		}
	}
	if len([]rune(strings.TrimSpace(p.Query))) > 256 {
		return replyErr(wire.InvalidParams, "Invalid params: 'query' must be at most 256 characters")
	}
	if p.ProjectID != "" && !isValidUUID(p.ProjectID) {
		return replyErr(wire.InvalidParams, "Invalid params: 'projectID' must be a valid UUID")
	}
	if p.ExcludeThreadID != "" && !isValidUUID(p.ExcludeThreadID) {
		return replyErr(wire.InvalidParams, "Invalid params: 'excludeThreadID' must be a valid UUID")
	}
	if p.ScopeProjectID != "" && !isValidUUID(p.ScopeProjectID) {
		return replyErr(wire.InvalidParams, "Invalid params: 'scopeProjectID' must be a valid UUID")
	}
	if p.Limit < 0 || p.Limit > 50 {
		return replyErr(wire.InvalidParams, "Invalid params: 'limit' must be between 0 and 50")
	}

	mb, ok := d.memoryBackend()
	if !ok {
		return replyErr(wire.ErrCodeOperationRejected, "mention thread search unavailable")
	}
	res, err := mb.SearchMentionThreads(ctx, p)
	if err != nil {
		return replyWithBackendErr(err)
	}
	return replySuccess(res)
}
