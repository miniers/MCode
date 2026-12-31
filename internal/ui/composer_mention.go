package mcodeui

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"mcode/internal/locale"
	"mcode/internal/remote"
)

const (
	mentionTabAll    = "all"
	mentionTabFile   = "file"
	mentionTabThread = "thread"

	// 方案 B 宽面板尺寸（DIP），对齐 .mcode/design/at-mention-menu.html .variant-b。
	mentionMenuWidth          float32 = 640
	mentionMenuPreviewMinW    float32 = 560
	mentionMenuListWidth      float32 = 340
	mentionMenuBodyHeight     float32 = 268
	mentionMenuCrumbSepSize   float32 = 12
	mentionMenuDirSlideOffset float32 = 12
	mentionMenuIgnoredOpacity float32 = 0.48
	mentionMenuNameMaxRatio   float32 = 0.58

	mentionSearchDebounce    = 150 * time.Millisecond
	mentionSearchResultLimit = 50
	mentionPreviewReadBytes  = 4096
	mentionPreviewMaxLines   = 9
	mentionPreviewMaxDirRows = 7
	mentionPreviewLineNumW   = 18
	mentionPreviewTimeout    = 5 * time.Second
	mentionListTimeout       = 10 * time.Second
)

var mentionTabOrder = []string{mentionTabAll, mentionTabFile, mentionTabThread}

var mentionTabSpecs = []scopeTabSpec{
	{ID: mentionTabAll, Key: "全部", LabelKey: "cmpScopeAll"},
	{ID: mentionTabFile, Key: "文件", LabelKey: "cmpMentionTabFiles"},
	{ID: mentionTabThread, Key: "会话", LabelKey: "cmpMentionTabChats"},
}

// mentionItemPreview 缓存右侧预览区读取到的文件或目录内容，按「会话 + 路径」索引。
type mentionItemPreview struct {
	loading    bool
	err        string
	isDir      bool
	kind       string // "text" | "image" | "binary"
	lines      []string
	dirEntries []FileEntry
	totalSize  int64
}

func mentionPreviewCacheKey(threadID, path string, isDir bool) string {
	kind := "file"
	if isDir {
		kind = "dir"
	}
	return threadID + "\x00" + kind + "\x00" + path
}

func trimMentionSlashes(p string) string {
	return strings.Trim(strings.TrimSpace(p), "/")
}

func baseNameOfPath(p string) string {
	clean := trimMentionSlashes(p)
	if clean == "" {
		return ""
	}
	if idx := strings.LastIndex(clean, "/"); idx >= 0 {
		return clean[idx+1:]
	}
	return clean
}

func parentDirOfPath(p string) string {
	clean := trimMentionSlashes(p)
	if clean == "" {
		return ""
	}
	idx := strings.LastIndex(clean, "/")
	if idx < 0 {
		return ""
	}
	return clean[:idx] + "/"
}

func parentDirClean(dir string) string {
	clean := trimMentionSlashes(dir)
	if clean == "" {
		return ""
	}
	idx := strings.LastIndex(clean, "/")
	if idx < 0 {
		return ""
	}
	return clean[:idx]
}

// resetMentionStateLocked 复位 '@' 菜单的目录、页签与防抖定时器。调用方需持有 s.mu。
func (s *chatState) resetMentionStateLocked() {
	if s.mentionDebounceTimer != nil {
		s.mentionDebounceTimer.Stop()
		s.mentionDebounceTimer = nil
	}
	s.mentionTab = ""
	s.mentionDir = ""
	s.mentionProjectID = ""
	s.mentionErr = ""
	s.mentionFiles = nil
	s.mentionFilesLoaded = false
	s.mentionFilesLoading = false
	s.mentionDirAnim = ""
	s.mentionPreviewCache = nil
}

// cycleMentionTabLocked 在 '@' 补全打开时按 ←/→ 循环切换「全部 / 文件 / 会话」页签。调用方需持有 s.mu。
func (s *chatState) cycleMentionTabLocked(step int) {
	curTab := s.mentionTab
	if curTab == "" {
		curTab = mentionTabAll
	}
	cur := 0
	for i, id := range mentionTabOrder {
		if id == curTab {
			cur = i
			break
		}
	}
	next := ((cur+step)%len(mentionTabOrder) + len(mentionTabOrder)) % len(mentionTabOrder)
	s.setMentionTabLocked(mentionTabOrder[next])
}

// setMentionTabLocked 切换 '@' 菜单页签并重建候选；切换到需要文件的页签且尚未加载时自动拉取。调用方需持有 s.mu。
func (s *chatState) setMentionTabLocked(tab string) {
	if tab == "" {
		tab = mentionTabAll
	}
	if s.mentionTab == tab {
		return
	}
	s.mentionTab = tab
	if tab != mentionTabThread {
		s.mentionProjectID = ""
	}
	s.completionSelected = 0
	s.completionScrollSelection = true
	if tab == mentionTabThread {
		s.completionLoading = false
		s.completionLoaded = true
	} else {
		if !s.mentionFilesLoaded && !s.mentionFilesLoading && s.mentionErr == "" {
			s.startMentionFileFetchLocked(s.completionThreadID, s.mentionDir, s.completionQuery, false)
		} else {
			s.completionLoading = s.mentionFilesLoading
			s.completionLoaded = s.mentionFilesLoaded || s.mentionErr != ""
		}
	}
	s.rebuildMentionItemsLocked()
	s.ensureSelectableCompletionLocked()
	s.ensureMentionSelectionPreviewLocked()
}

// enterMentionProjectLocked 在「会话」页签中进入或返回项目目录：清空当前触发词的查询成 '@'，
// 保持菜单打开并刷新目标项目下的会话列表。调用方需持有 s.mu。
func (s *chatState) enterMentionProjectLocked(projectID, anim string) (newDraft string) {
	if s.mentionDebounceTimer != nil {
		s.mentionDebounceTimer.Stop()
		s.mentionDebounceTimer = nil
	}

	s.ensureDraftTextSyncedLocked()
	s.syncDraftTags()
	totalRunes := s.draftText.Len()
	compStart := min(max(s.completionStart, 0), len(s.draft))
	start := utf8.RuneCountInString(s.draft[:compStart])
	if start > totalRunes {
		start = totalRunes
	}
	end := totalRunes
	if s.completionCaret >= 0 {
		end = min(max(s.completionCaret, start), totalRunes)
	}
	s.draftText = s.draftText.Replace(start, end, richtext.NewText("@"))
	s.draft = s.draftText.String()
	s.draftHasTags = hasTagRuns(s.draftText)
	target := start + 1
	s.completionCaretTarget = target
	if s.completionCaret >= 0 {
		s.completionCaret = target
	}
	s.completionCaretToEnd = true

	s.mentionProjectID = strings.TrimSpace(projectID)
	s.completionQuery = ""
	s.mentionTab = mentionTabThread
	s.mentionDirAnim = anim
	s.mentionDirAnimRun++
	s.completionSelected = 0
	s.completionScrollSelection = true
	s.completionLoading = false
	s.completionLoaded = true
	s.mentionSeq++

	s.rebuildMentionItemsLocked()
	s.ensureSelectableCompletionLocked()
	s.ensureMentionSelectionPreviewLocked()
	return s.draft
}

// enterMentionDirLocked 进入或返回子目录：把草稿里当前触发词的查询清成只剩 '@'，
// 保持菜单打开并立即列出目标目录。调用方需持有 s.mu。
func (s *chatState) enterMentionDirLocked(dir, anim string) (newDraft string) {
	cleanDir := trimMentionSlashes(dir)
	if s.mentionDebounceTimer != nil {
		s.mentionDebounceTimer.Stop()
		s.mentionDebounceTimer = nil
	}

	s.ensureDraftTextSyncedLocked()
	s.syncDraftTags()
	totalRunes := s.draftText.Len()
	compStart := min(max(s.completionStart, 0), len(s.draft))
	start := utf8.RuneCountInString(s.draft[:compStart])
	if start > totalRunes {
		start = totalRunes
	}
	end := totalRunes
	if s.completionCaret >= 0 {
		end = min(max(s.completionCaret, start), totalRunes)
	}
	s.draftText = s.draftText.Replace(start, end, richtext.NewText("@"))
	s.draft = s.draftText.String()
	s.draftHasTags = hasTagRuns(s.draftText)
	target := start + 1
	s.completionCaretTarget = target
	if s.completionCaret >= 0 {
		s.completionCaret = target
	}
	s.completionCaretToEnd = true

	s.mentionDir = cleanDir
	s.completionQuery = ""
	if s.mentionTab == mentionTabThread {
		s.mentionTab = mentionTabFile
	}
	s.mentionDirAnim = anim
	s.mentionDirAnimRun++
	s.mentionErr = ""
	s.mentionFiles = nil
	s.mentionFilesLoaded = false
	s.mentionFilesLoading = false
	s.completionSelected = 0
	s.completionScrollSelection = true
	s.completionItems = nil
	s.mentionSeq++

	threadID := s.completionThreadID
	if threadID == "" {
		threadID = s.selectedThreadID
	}
	s.rebuildMentionItemsLocked()
	s.startMentionFileFetchLocked(threadID, cleanDir, "", false)
	s.ensureSelectableCompletionLocked()
	s.ensureMentionSelectionPreviewLocked()
	return s.draft
}

// updateMentionCompletionLocked 在 updateCompletion 中处理 '@' 补全的更新逻辑。调用方需持有 s.mu。
func (s *chatState) updateMentionCompletionLocked(threadID, query string, start int, prevKind completionKind) (changed bool) {
	triggerChanged := prevKind != completionMention || s.completionStart != start || s.completionThreadID != threadID
	queryChanged := s.completionQuery != query
	changed = triggerChanged || queryChanged

	if triggerChanged {
		s.resetMentionStateLocked()
		s.mentionTab = mentionTabAll
	}
	if changed {
		if s.mentionDebounceTimer != nil {
			s.mentionDebounceTimer.Stop()
			s.mentionDebounceTimer = nil
		}
		s.completionItems = nil
		s.completionSelected = 0
		s.completionScrollSelection = true
		s.completionLoading = false
		s.completionLoaded = false
		s.mentionErr = ""
		s.mentionFiles = nil
		s.mentionFilesLoaded = false
		s.mentionFilesLoading = false
		s.mentionSeq++
		noteCompletionLevel(completionMention, query)
	}
	if s.mentionTab == "" {
		s.mentionTab = mentionTabAll
	}

	s.completionDismissedFor = ""
	s.completionKind = completionMention
	s.completionStart = start
	s.completionQuery = query
	s.completionThreadID = threadID

	if s.mentionTab == mentionTabThread {
		if changed || !s.completionLoaded {
			s.completionLoading = false
			s.completionLoaded = true
			s.rebuildMentionItemsLocked()
			s.ensureSelectableCompletionLocked()
			s.ensureMentionSelectionPreviewLocked()
		}
		return changed
	}

	if !s.mentionFilesLoaded && !s.mentionFilesLoading && s.mentionErr == "" {
		s.startMentionFileFetchLocked(threadID, s.mentionDir, query, query != "")
	} else {
		s.completionLoading = s.mentionFilesLoading
		s.completionLoaded = s.mentionFilesLoaded || s.mentionErr != ""
	}
	if changed {
		s.rebuildMentionItemsLocked()
		s.ensureSelectableCompletionLocked()
		s.ensureMentionSelectionPreviewLocked()
	}
	return changed
}

// startMentionFileFetchLocked 发起目录列举或防抖搜索请求。调用方需持有 s.mu。
func (s *chatState) startMentionFileFetchLocked(threadID, dir, query string, debounce bool) {
	if s.mentionDebounceTimer != nil {
		s.mentionDebounceTimer.Stop()
		s.mentionDebounceTimer = nil
	}
	s.mentionFilesLoading = true
	s.completionLoading = true
	s.completionLoaded = false
	seq := s.mentionSeq
	client := s.client

	run := func() {
		s.mu.Lock()
		stale := s.closed || s.mentionSeq != seq || s.completionKind != completionMention || s.completionThreadID != threadID || s.completionQuery != query || s.mentionDir != dir
		s.mu.Unlock()
		if stale || client == nil {
			return
		}

		ctx, cancel := context.WithTimeout(context.Background(), mentionListTimeout)
		defer cancel()
		var items []completionItem
		var err error
		if query == "" {
			var listing FileListing
			listing, err = client.FilesList(ctx, threadID, dir)
			if err == nil {
				items = mentionFileEntriesToItems(dir, listing.Entries)
			}
		} else {
			items, err = searchMentionFileItems(ctx, client, threadID, dir, query)
		}

		s.mu.Lock()
		if s.closed || s.mentionSeq != seq || s.completionKind != completionMention || s.completionThreadID != threadID || s.completionQuery != query || s.mentionDir != dir {
			s.mu.Unlock()
			return
		}
		s.mentionFilesLoading = false
		s.mentionFilesLoaded = true
		s.mentionDebounceTimer = nil
		if err != nil {
			s.mentionErr = err.Error()
			s.mentionFiles = nil
		} else {
			s.mentionErr = ""
			s.mentionFiles = items
		}
		if s.mentionTab != mentionTabThread {
			s.completionLoading = false
			s.completionLoaded = true
			s.rebuildMentionItemsLocked()
			s.ensureSelectableCompletionLocked()
			s.ensureMentionSelectionPreviewLocked()
		}
		s.mu.Unlock()
		if c := s.uiContext(); c != nil {
			c.Post(func() {
				s.publishComposerCompletion()
				s.invalidate()
			})
		}
	}

	if debounce {
		s.mentionDebounceTimer = time.AfterFunc(mentionSearchDebounce, run)
	} else {
		go run()
	}
}

func searchMentionFileItems(ctx context.Context, client Client, threadID, dir, query string) ([]completionItem, error) {
	var matches []FileMatch
	if scoped, ok := client.(FileScopedSearcher); ok {
		res, err := scoped.SearchFileEntriesIn(ctx, threadID, dir, query)
		if err != nil {
			return nil, err
		}
		matches = res.Entries
	} else {
		all, err := client.SearchFiles(ctx, threadID, query)
		if err != nil {
			return nil, err
		}
		if dir == "" {
			matches = all
		} else {
			prefix := dir + "/"
			for _, m := range all {
				clean := trimMentionSlashes(m.Path)
				if strings.HasPrefix(clean, prefix) {
					matches = append(matches, m)
				}
			}
		}
	}
	if len(matches) > mentionSearchResultLimit {
		matches = matches[:mentionSearchResultLimit]
	}
	return mentionFileMatchesToItems(dir, matches), nil
}

func mentionFileEntriesToItems(dir string, entries []FileEntry) []completionItem {
	filtered := make([]FileEntry, 0, len(entries))
	for _, e := range entries {
		if e.Protected {
			continue
		}
		if e.Path == "" && e.Name != "" {
			if dir != "" {
				e.Path = dir + "/" + e.Name
			} else {
				e.Path = e.Name
			}
		}
		if e.Name == "" {
			e.Name = baseNameOfPath(e.Path)
		}
		filtered = append(filtered, e)
	}
	sort.SliceStable(filtered, func(i, j int) bool {
		a, b := filtered[i], filtered[j]
		if a.IsDir != b.IsDir {
			return a.IsDir
		}
		if a.Ignored != b.Ignored {
			return !a.Ignored
		}
		al, bl := strings.ToLower(a.Name), strings.ToLower(b.Name)
		if al != bl {
			return al < bl
		}
		return a.Name < b.Name
	})

	items := make([]completionItem, len(filtered))
	for i, e := range filtered {
		cleanPath := trimMentionSlashes(e.Path)
		name := baseNameOfPath(cleanPath)
		if name == "" {
			name = e.Name
		}
		insert := "@" + cleanPath
		if e.IsDir {
			name += "/"
			insert += "/"
		}
		items[i] = completionItem{
			Label:   name,
			Path:    cleanPath,
			Insert:  insert,
			IsDir:   e.IsDir,
			Ignored: e.Ignored,
		}
	}
	return items
}

func mentionFileMatchesToItems(dir string, matches []FileMatch) []completionItem {
	items := make([]completionItem, len(matches))
	prefix := ""
	if dir != "" {
		prefix = dir + "/"
	}
	for i, m := range matches {
		cleanPath := trimMentionSlashes(m.Path)
		rel := cleanPath
		if prefix != "" && strings.HasPrefix(cleanPath, prefix) {
			rel = strings.TrimPrefix(cleanPath, prefix)
		}
		name := baseNameOfPath(cleanPath)
		if name == "" {
			name = m.Name
		}
		dirHint := parentDirOfPath(rel)
		insert := "@" + cleanPath
		if m.IsDir {
			name += "/"
			insert += "/"
		}
		items[i] = completionItem{
			Label:   name,
			Detail:  dirHint,
			Path:    cleanPath,
			Insert:  insert,
			IsDir:   m.IsDir,
			Ignored: m.Ignored,
		}
	}
	return items
}

// rebuildMentionItemsLocked 按当前页签、目录与已拉取的文件结果拼装候选列表。调用方需持有 s.mu。
func (s *chatState) rebuildMentionItemsLocked() {
	tab := s.mentionTab
	if tab == "" {
		tab = mentionTabAll
	}
	dir := s.mentionDir
	if s.mentionErr != "" && tab != mentionTabThread {
		s.completionItems = nil
		return
	}

	var threadItems []completionItem
	if (tab == mentionTabAll || tab == mentionTabThread) && dir == "" {
		sources := mentionThreadSources(s.threads, s.projects, s.stewardThreadID())
		curProjectID := s.projectIDForThreadLocked(s.completionThreadID)
		query := strings.TrimSpace(s.completionQuery)

		switch tab {
		case mentionTabAll:
			limit := 5
			if query != "" {
				limit = 8
			}
			matches := remote.FilterAndRankMentionThreads(sources, curProjectID, s.completionThreadID, "", query, limit)
			threadItems = mentionThreadItemsFromMatches(matches, query != "")
		case mentionTabThread:
			switch {
			case s.mentionProjectID != "":
				matches := remote.FilterAndRankMentionThreads(sources, curProjectID, s.completionThreadID, s.mentionProjectID, query, 30)
				threadItems = mentionThreadItemsFromMatches(matches, false)
			case query != "":
				matches := remote.FilterAndRankMentionThreads(sources, curProjectID, s.completionThreadID, "", query, 20)
				threadItems = mentionThreadItemsFromMatches(matches, true)
			default:
				curMatches := remote.FilterAndRankMentionThreads(sources, curProjectID, s.completionThreadID, "", "", 10)
				curItems := mentionThreadItemsFromMatches(curMatches, false)
				otherGroups := remote.GroupOtherMentionProjects(sources, curProjectID, s.completionThreadID, mentionPreviewMaxDirRows)
				otherItems := mentionProjectItemsFromGroups(otherGroups)
				if len(otherItems) == 0 {
					threadItems = curItems
				} else {
					if len(curItems) > 0 {
						curLabel := locale.T("cmpMentionCurrentProject")
						if curName := s.projectNameByIDLocked(curProjectID); curName != "" {
							curLabel = curName
						}
						threadItems = append(threadItems, completionItem{Label: curLabel, Header: true})
						threadItems = append(threadItems, curItems...)
					}
					threadItems = append(threadItems, completionItem{Label: locale.T("cmpMentionOtherProjects"), Header: true})
					threadItems = append(threadItems, otherItems...)
				}
			}
		}
	}

	var fileItems []completionItem
	if tab == mentionTabAll || tab == mentionTabFile {
		fileItems = s.mentionFiles
	}

	out := make([]completionItem, 0, len(threadItems)+len(fileItems)+2)
	switch tab {
	case mentionTabAll:
		if len(threadItems) > 0 {
			out = append(out, completionItem{Label: locale.T("cmpMentionTabChats"), Header: true})
			out = append(out, threadItems...)
		}
		if len(fileItems) > 0 {
			label := locale.T("cmpMentionTabFiles")
			if dir != "" {
				label = dir + "/"
			}
			out = append(out, completionItem{Label: label, Header: true})
			out = append(out, fileItems...)
		}
	case mentionTabFile:
		out = append(out, fileItems...)
	case mentionTabThread:
		out = append(out, threadItems...)
	}
	s.completionItems = out
}

// ensureMentionSelectionPreviewLocked 在选中项变化时按需触发右侧预览区异步加载。调用方需持有 s.mu。
func (s *chatState) ensureMentionSelectionPreviewLocked() {
	if s.completionKind != completionMention || s.client == nil {
		return
	}
	if s.mentionErr != "" && s.mentionTab != mentionTabThread {
		return
	}
	if s.completionSelected < 0 || s.completionSelected >= len(s.completionItems) {
		return
	}
	item := s.completionItems[s.completionSelected]
	if item.Header || item.IsProject {
		return
	}
	threadID := s.completionThreadID
	if item.ThreadID != "" {
		if completionThreadUnavailableLocked(s, item) != "" {
			return
		}
		if mentionPreviewDigestOf(item.ThreadID) == nil {
			targetID := item.ThreadID
			go startMentionPreviewLoad(s, targetID)
		}
		return
	}
	if item.Path == "" {
		return
	}
	if s.mentionPreviewCache == nil {
		s.mentionPreviewCache = make(map[string]*mentionItemPreview)
	}
	key := mentionPreviewCacheKey(threadID, item.Path, item.IsDir)
	if _, ok := s.mentionPreviewCache[key]; ok {
		return
	}
	entry := &mentionItemPreview{loading: true, isDir: item.IsDir}
	s.mentionPreviewCache[key] = entry
	path := item.Path
	isDir := item.IsDir
	client := s.client

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), mentionPreviewTimeout)
		defer cancel()
		result := &mentionItemPreview{isDir: isDir}
		if isDir {
			listing, err := client.FilesList(ctx, threadID, path)
			if err != nil {
				result.err = err.Error()
			} else {
				entries := make([]FileEntry, 0, len(listing.Entries))
				for _, e := range listing.Entries {
					if !e.Protected {
						if e.Name == "" {
							e.Name = baseNameOfPath(e.Path)
						}
						entries = append(entries, e)
					}
				}
				sort.SliceStable(entries, func(i, j int) bool {
					if entries[i].IsDir != entries[j].IsDir {
						return entries[i].IsDir
					}
					if entries[i].Ignored != entries[j].Ignored {
						return !entries[i].Ignored
					}
					return strings.ToLower(entries[i].Name) < strings.ToLower(entries[j].Name)
				})
				result.dirEntries = entries
			}
		} else {
			content, err := client.FilesRead(ctx, threadID, path, 0, mentionPreviewReadBytes)
			if err != nil {
				if !isMentionPreviewUnsupportedErr(err) {
					result.err = err.Error()
				}
			} else {
				result.kind = content.Kind
				result.totalSize = content.TotalSize
				if content.Kind == "" || content.Kind == "text" {
					if content.Text != "" {
						raw := strings.ReplaceAll(content.Text, "\r\n", "\n")
						lines := strings.Split(raw, "\n")
						if len(lines) > mentionPreviewMaxLines {
							lines = lines[:mentionPreviewMaxLines]
						}
						result.lines = lines
					}
				}
			}
		}

		s.mu.Lock()
		if !s.closed && s.mentionPreviewCache != nil && s.mentionPreviewCache[key] == entry {
			s.mentionPreviewCache[key] = result
		}
		s.mu.Unlock()
		s.publishComposerCompletion()
		s.invalidate()
	}()
}

// projectNameByIDLocked 返回指定项目的展示短名称。调用方需持有 s.mu。
func (s *chatState) projectNameByIDLocked(pid string) string {
	if pid == "" {
		return ""
	}
	for i := range s.projects {
		if s.projects[i].ID == pid {
			return remote.ProjectDisplayName(s.projects[i].Name, s.projects[i].Path)
		}
	}
	return ""
}

// projectNameForThreadLocked 返回会话所属项目在面包屑根结点显示的短名称。调用方需持有 s.mu。
func (s *chatState) projectNameForThreadLocked(threadID string) string {
	if name := s.projectNameByIDLocked(s.projectIDForThreadLocked(threadID)); name != "" {
		return name
	}
	return locale.T("cmpMentionWorkspace")
}

// renderMentionBreadcrumbs 渲染方案 B 顶部固定高度的路径面包屑；「会话」页签下支持「全部会话 › 项目名」下钻。
func renderMentionBreadcrumbs(s *chatState, tab, dir, rootName, projectID, projectName string) {
	ui.Column().Key("mention-breadcrumbs-wrap").Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Key("mention-breadcrumbs").
			Style(style.Width(style.Fill), style.Height(ControlMD), style.Padding(0, Space3), style.Gap(Space0), style.Align(style.Center), style.Overflow(style.Clip)).
			Children(func() {
				if tab == mentionTabThread {
					if projectID == "" {
						ui.Text(locale.T("cmpMentionAllChats")).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(weightFor(500))), style.TextColor(style.Palette.Text), style.SingleLine(true))
						return
					}
					renderMentionActionCrumbButton("mention-crumb-all-chats", locale.T("cmpMentionAllChats"), false, func() {
						s.mu.Lock()
						if s.completionKind == completionMention {
							s.enterMentionProjectLocked("", "back")
						}
						s.mu.Unlock()
						s.publishComposerInput()
						s.publishComposerCompletion()
						s.invalidate()
					})
					ui.Icon(IconChevronRight()).
						Style(style.Width(mentionMenuCrumbSepSize), style.Height(mentionMenuCrumbSepSize), style.TextColor(ThemeTertiaryText))
					name := projectName
					if name == "" {
						name = projectID
					}
					renderMentionActionCrumbButton("mention-crumb-project", name, true, nil)
					return
				}
				parts := []string(nil)
				if clean := trimMentionSlashes(dir); clean != "" {
					parts = strings.Split(clean, "/")
				}
				renderMentionCrumbButton(s, "mention-crumb-root", rootName, "", len(parts) == 0)
				acc := ""
				for i, part := range parts {
					if acc == "" {
						acc = part
					} else {
						acc += "/" + part
					}
					targetDir := acc
					isLast := i == len(parts)-1
					ui.Icon(IconChevronRight()).
						Style(style.Width(mentionMenuCrumbSepSize), style.Height(mentionMenuCrumbSepSize), style.TextColor(ThemeTertiaryText))
					renderMentionCrumbButton(s, fmt.Sprintf("mention-crumb-%d", i), part, targetDir, isLast)
				}
			})
		ui.Box().Key("mention-breadcrumbs-divider").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border))
	})
}

func renderMentionActionCrumbButton(key, label string, current bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Style(style.Height(ControlXS), style.Padding(0, Space1), style.Radius(RadiusXS))
	if !current && onClick != nil {
		btn.Group().
			Style(style.Cursor(style.CursorPointer), style.Hover(style.Background(style.Palette.Text.Alpha(0.05)))).
			OnClick(onClick)
	}
	btn.Children(func() {
		if current {
			ui.Text(label).Style(
				style.FontSize(uiFontBind(TypeCaption)),
				style.TextColor(style.Palette.Text),
				style.SingleLine(true),
				style.FontWeight(style.Weight(weightFor(500))),
			)
			return
		}
		ui.Text(label).Style(
			style.FontSize(uiFontBind(TypeCaption)),
			style.TextColor(style.Palette.TextMuted),
			style.SingleLine(true),
			style.GroupHover(style.TextColor(style.Palette.Text)),
		)
	})
}

func renderMentionCrumbButton(s *chatState, key, label, targetDir string, current bool) {
	renderMentionActionCrumbButton(key, label, current, func() {
		s.mu.Lock()
		if s.completionKind == completionMention {
			s.enterMentionDirLocked(targetDir, "back")
		}
		s.mu.Unlock()
		s.publishComposerInput()
		s.publishComposerCompletion()
		s.invalidate()
	})
}

// mentionMatchHits 计算查询词在候选行（文件名与目录提示，或会话标题）中的 rune 命中下标。
func mentionMatchHits(query string, item completionItem) (nameHits, dirHits []int) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, nil
	}
	if item.ThreadID != "" {
		projectFilter, keyword := remote.ParseMentionThreadQuery(q)
		if projectFilter != "" {
			if keyword != "" {
				nameHits = matchSubstrOrSubseq(keyword, item.Label)
			}
			if item.Detail != "" {
				dirHits = matchSubstrOrSubseq(projectFilter, item.Detail)
			}
			return nameHits, dirHits
		}
		return matchSubstrOrSubseq(q, item.Label), matchSubstrOrSubseq(q, item.Detail)
	}
	nameNoSlash := strings.TrimSuffix(item.Label, "/")
	dirHint := item.Detail
	if hits := matchSubstr(q, nameNoSlash); len(hits) > 0 {
		return hits, nil
	}
	if dirHint != "" {
		rel := dirHint + nameNoSlash
		dirLen := utf8.RuneCountInString(dirHint)
		if hits := matchSubstr(q, rel); len(hits) > 0 {
			for _, idx := range hits {
				if idx < dirLen {
					dirHits = append(dirHits, idx)
				} else {
					nameHits = append(nameHits, idx-dirLen)
				}
			}
			return nameHits, dirHits
		}
	}
	if hits := matchSubseq(q, nameNoSlash); len(hits) > 0 {
		return hits, nil
	}
	if dirHint != "" {
		rel := dirHint + nameNoSlash
		dirLen := utf8.RuneCountInString(dirHint)
		if hits := matchSubseq(q, rel); len(hits) > 0 {
			for _, idx := range hits {
				if idx < dirLen {
					dirHits = append(dirHits, idx)
				} else {
					nameHits = append(nameHits, idx-dirLen)
				}
			}
			return nameHits, dirHits
		}
	}
	return nil, nil
}

func matchSubstr(query, target string) []int {
	qr := lowerRunes(query)
	tr := lowerRunes(target)
	if len(qr) == 0 || len(qr) > len(tr) {
		return nil
	}
	for start := 0; start <= len(tr)-len(qr); start++ {
		matched := true
		for j := 0; j < len(qr); j++ {
			if tr[start+j] != qr[j] {
				matched = false
				break
			}
		}
		if matched {
			hits := make([]int, len(qr))
			for j := range qr {
				hits[j] = start + j
			}
			return hits
		}
	}
	return nil
}

func matchSubseq(query, target string) []int {
	qr := lowerRunes(query)
	tr := lowerRunes(target)
	if len(qr) == 0 {
		return nil
	}
	hits := make([]int, 0, len(qr))
	qi := 0
	for ti := 0; ti < len(tr) && qi < len(qr); ti++ {
		if tr[ti] == qr[qi] {
			hits = append(hits, ti)
			qi++
		}
	}
	if qi != len(qr) {
		return nil
	}
	return hits
}

func matchSubstrOrSubseq(query, target string) []int {
	if hits := matchSubstr(query, target); len(hits) > 0 {
		return hits
	}
	return matchSubseq(query, target)
}

func lowerRunes(s string) []rune {
	runes := []rune(s)
	for i, r := range runes {
		runes[i] = unicode.ToLower(r)
	}
	return runes
}

// renderMentionHighlightedText 用 ui.Spans 对命中字符分段着色；无命中时直接渲染 ui.Text。
func renderMentionHighlightedText(text string, hits []int, mono bool, size float32, baseColor style.Color, maxW float32, extra style.Attr) ui.Element {
	st := style.Of(
		style.FontSize(size),
		style.TextColor(baseColor),
		style.SingleLine(true),
		style.NoWrap(true),
		style.Ellipsis("…"),
	)
	if mono {
		st = style.Of(st, style.Font("monospace"))
	}
	if maxW > 0 {
		st = style.Of(st, style.MaxWidth(maxW))
	}
	st = style.Of(st, extra)

	if len(hits) == 0 {
		return ui.Text(text).Style(st)
	}
	runes := []rune(text)
	hitSet := make(map[int]bool, len(hits))
	for _, h := range hits {
		hitSet[h] = true
	}
	spans := make([]ui.Span, 0, len(hits)*2+1)
	hlColor := ThemeAccent()
	hlBg := ThemeAccentSubtle()
	hlWeight := style.Weight(weightFor(600))
	start := 0
	curHit := hitSet[0]
	for i := 1; i <= len(runes); i++ {
		nextHit := i < len(runes) && hitSet[i]
		if i == len(runes) || nextHit != curHit {
			chunk := string(runes[start:i])
			sp := ui.Span{Text: chunk}
			if curHit {
				sp.Style = style.Of(
					style.TextColor(hlColor),
					style.Background(hlBg),
					style.FontWeight(hlWeight),
				)
			}
			spans = append(spans, sp)
			start = i
			curHit = nextHit
		}
	}
	return ui.Spans(spans).Style(st)
}

// renderMentionBody 渲染方案 B 固定高度主体：左侧候选列表 +（宽面板下）右侧预览区。
func renderMentionBody(
	s *chatState,
	threadID string,
	panelW float32,
	items []completionItem,
	reasons []string,
	selected int,
	scrollSelection bool,
	tab string,
	query string,
	errMsg string,
	loading bool,
	dirAnim string,
	dirAnimRun uint64,
	draft string,
) {
	showPreview := panelW >= mentionMenuPreviewMinW
	listW := panelW
	if showPreview {
		listW = mentionMenuListWidth
	}

	ui.Row().Key("mention-body").
		Style(style.Width(style.Fill), style.Height(mentionMenuBodyHeight), style.Overflow(style.Clip)).
		Children(func() {
			listStyle := style.Of(style.Height(style.Fill), style.Overflow(style.Clip))
			if showPreview {
				listStyle = style.Of(listStyle, style.Width(listW))
				listStyle = style.Of(listStyle, style.NoShrink(true))
			} else {
				listStyle = style.Of(listStyle, style.Grow(1))
				listStyle = style.Of(listStyle, style.MinWidth(0))
			}
			ui.Column().Key("mention-list-pane").
				Style(listStyle).
				Children(func() {
					renderMentionListPane(s, listW, items, reasons, selected, scrollSelection, tab, query, errMsg, loading, dirAnim, dirAnimRun, draft)
				})
			if showPreview {
				ui.Box().Key("mention-split-divider").Style(style.Width(Hairline), style.Height(style.Fill), style.Background(style.Palette.Border))
				var selItem *completionItem
				var selReason string
				previewErr := errMsg
				if tab == mentionTabThread {
					previewErr = ""
				}
				if previewErr == "" && (!loading || len(items) > 0) && selected >= 0 && selected < len(items) && !items[selected].Header {
					it := items[selected]
					selItem = &it
					if selected < len(reasons) {
						selReason = reasons[selected]
					}
				}
				renderMentionPreviewPane(s, threadID, selItem, selReason, loading && len(items) == 0, previewErr)
			}
		})
}

func renderMentionListPane(
	s *chatState,
	listW float32,
	items []completionItem,
	reasons []string,
	selected int,
	scrollSelection bool,
	tab string,
	query string,
	errMsg string,
	loading bool,
	dirAnim string,
	dirAnimRun uint64,
	draft string,
) {
	if errMsg != "" && tab != mentionTabThread {
		ui.Column().Key("mention-error-state").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space4), style.Gap(Space2)).
			Children(func() {
				ui.Icon(IconAlertTriangle()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Danger))
				ui.Text(locale.T("cmpMentionSearchError")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				ui.Text(errMsg).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(style.Palette.TextMuted), style.MaxLines(2), style.Ellipsis("…"))
			})
		return
	}
	if loading && len(items) == 0 {
		ui.Column().Key("mention-loading-state").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space4), style.Gap(Space2)).
			Children(func() {
				ui.Show(reduceMotion, func() {
					ui.Icon(IconLoader()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.TextMuted))
				}, func() {
					renderRunningGlyph("mention-loading-glyph", IconMD, style.Palette.TextMuted)
				})
				ui.Text(locale.T("cmpMentionSearching")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
			})
		return
	}
	if len(items) == 0 {
		emptyMsg := locale.T("cmpCompleteNoFileMatch")
		if tab == mentionTabThread {
			emptyMsg = locale.T("cmpCompleteNoChatMatch")
		}
		ui.Column().Key("mention-empty-state").
			Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Padding(Space4), style.Gap(Space2)).
			Children(func() {
				ui.Icon(IconSearch()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.TextMuted))
				ui.Text(emptyMsg).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
			})
		return
	}

	sv := ui.ScrollView().Key("composer-complete-scroll").
		Style(style.Width(style.Fill), style.Height(style.Fill))
	if s != nil && s.composerView.completionScroll != nil {
		sv.TrackScroll(s.composerView.completionScroll)
	}
	sv.Children(func() {
		listKey := "composer-complete-list"
		var slideStyle style.Attr
		if !reduceMotionPeek() && dirAnimRun > 0 && dirAnim != "" {
			listKey = fmt.Sprintf("composer-complete-list-%d", dirAnimRun)
			startX := mentionMenuDirSlideOffset
			if dirAnim == "back" {
				startX = -mentionMenuDirSlideOffset
			}
			slideStyle = motionTransition(ui.Transition{
				Animation: ui.Animation{Duration: DurFast, Ease: EaseOut},
				Pose:      true,
			}, style.X(startX), style.Attr{})
		}
		ui.Column().Key(listKey).
			Style(style.Width(style.Fill), style.Padding(Space1), style.Gap(Space0), slideStyle).
			Children(func() {
				for i, item := range items {
					idx := i
					it := item
					if it.Header {
						ui.Row().Key(fmt.Sprintf("composer-complete-header-%d", idx)).
							Style(style.Width(style.Fill), style.Padding(Space1, Space3), style.Align(style.Center)).
							Children(func() {
								ui.Text(it.Label).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemeTertiaryText))
							})
						continue
					}
					reason := ""
					if idx < len(reasons) {
						reason = reasons[idx]
					}
					renderMentionRow(s, listW, idx, it, reason, idx == selected, scrollSelection, query, draft)
				}
				if loading {
					ui.Row().Key("composer-complete-loading").
						Style(style.Width(style.Fill), style.Padding(Space1, Space3)).
						Children(func() {
							ui.Text(locale.T("cmpAttachReadingText")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
						})
				}
			})
	})
}

func renderMentionRow(
	s *chatState,
	listW float32,
	idx int,
	it completionItem,
	reason string,
	isSelected bool,
	scrollSelection bool,
	query string,
	draft string,
) {
	rowStyle := style.Of(style.Width(style.Fill), style.Padding(Space1, Space3), style.Radius(RadiusSM), style.Align(style.Center), style.Gap(Space2))
	if isSelected {
		rowStyle = style.Of(rowStyle, style.Background(style.Palette.Text.Alpha(0.10)))
	}
	if reason == "" {
		rowStyle = style.Of(rowStyle, style.Cursor(style.CursorPointer))
	}
	row := ui.Row().Key(fmt.Sprintf("composer-complete-%d", idx)).Style(rowStyle)
	if reason == "" {
		row.OnClick(func() {
			s.mu.Lock()
			if s.draft == draft && s.completionKind == completionMention && !s.isComposing && !s.completionSuspended {
				switch {
				case it.IsProject:
					s.enterMentionProjectLocked(it.ProjectID, "enter")
				case it.IsDir:
					s.enterMentionDirLocked(it.Path, "enter")
				default:
					s.confirmCompletion(it)
				}
			}
			s.mu.Unlock()
			s.publishComposerInput()
			s.publishComposerCompletion()
			s.invalidate()
		}).OnPointerMove(func(_, _ float32) {
			s.selectCompletionOnHoverMove(idx, true)
		})
	}
	if isSelected && scrollSelection {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}

	row.Children(func() {
		icon := IconFile()
		switch {
		case it.ThreadID != "" || it.Icon == "thread":
			icon = IconMessageSquarePlus()
		case it.IsProject || it.IsDir:
			icon = IconFolder()
		}
		iconColor := ThemeSecondaryText()
		if isSelected && reason == "" {
			iconColor = ThemeAccent()
		} else if it.Ignored && reason == "" {
			iconColor = ThemeSecondaryText().Alpha(mentionMenuIgnoredOpacity)
		}
		ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(iconColor))

		if reason != "" {
			ui.Text(locale.T("cmpMentionExpiredChat", "reason", reason)).
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.MaxWidth(listW*mentionMenuNameMaxRatio), style.SingleLine(true), style.Ellipsis("…"))
			ui.Spacer()
			ui.Text(reason).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			return
		}

		if it.IsProject {
			ui.Text(it.Label).
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Spacer()
			if it.Detail != "" {
				ui.Text(it.Detail).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.NoShrink(true))
			}
			ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText))
			return
		}

		nameHits, dirHits := mentionMatchHits(query, it)
		if it.ThreadID != "" {
			nameColor := ThemePrimaryText()
			renderMentionHighlightedText(it.Label, nameHits, false, uiFont(TypeBody), nameColor, 0, style.MinWidth(0))
			ui.Spacer()
			if it.Detail != "" {
				renderMentionHighlightedText(it.Detail, dirHits, false, uiFont(TypeCaption), ThemeTertiaryText(), listW*0.42, style.NoShrink(true))
			}
			return
		}

		nameColor := ThemePrimaryText()
		hintColor := ThemeSecondaryText()
		if it.Ignored {
			nameColor = ThemePrimaryText().Alpha(mentionMenuIgnoredOpacity)
			hintColor = ThemeSecondaryText().Alpha(mentionMenuIgnoredOpacity)
		}
		if it.Detail != "" {
			renderMentionHighlightedText(it.Label, nameHits, true, uiFont(TypeBody), nameColor, listW*mentionMenuNameMaxRatio, style.NoShrink(true))
			renderMentionHighlightedText(it.Detail, dirHits, true, uiFont(TypeFootnote), hintColor, 0, style.MinWidth(0))
		} else {
			renderMentionHighlightedText(it.Label, nameHits, true, uiFont(TypeBody), nameColor, listW*mentionMenuNameMaxRatio, style.MinWidth(0))
		}
		ui.Spacer()
		if it.IsDir {
			ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText))
		}
	})
}

func renderMentionPreviewPane(s *chatState, threadID string, item *completionItem, unavailableReason string, listLoading bool, listErr string) {
	ui.Column().Key("mention-preview-pane").
		Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Background(ThemeSurfaceMain), style.Overflow(style.Clip)).
		Children(func() {
			if listLoading || listErr != "" || item == nil {
				ui.Column().Key("mention-preview-empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					ui.Text("—").Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText))
				})
				return
			}

			if item.IsProject {
				renderMentionProjectPreview(item)
				return
			}

			if item.ThreadID != "" {
				renderMentionThreadPreview(s, item, unavailableReason)
				return
			}

			s.mu.Lock()
			var cached *mentionItemPreview
			if s.mentionPreviewCache != nil {
				cached = s.mentionPreviewCache[mentionPreviewCacheKey(threadID, item.Path, item.IsDir)]
			}
			s.mu.Unlock()

			if item.IsDir {
				renderMentionDirPreview(item, cached)
				return
			}
			renderMentionFilePreview(item, cached)
		})
}

func renderMentionItemPreviewHeader(icon *ui.SVG, title, meta string, mono bool) {
	ui.Column().Key("mention-preview-head-wrap").Style(style.Width(style.Fill)).Children(func() {
		ui.Row().Key("mention-preview-head").
			Style(style.Width(style.Fill), style.Padding(0, 0, Space2, 0), style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
				st := style.Of(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				if mono {
					st = style.Of(st, style.Font("monospace"))
				}
				ui.Text(title).Style(st)
				ui.Spacer()
				if meta != "" {
					ui.Text(meta).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.NoShrink(true))
				}
			})
		ui.Box().Key("mention-preview-head-divider").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border))
	})
}

func renderMentionThreadPreview(s *chatState, item *completionItem, unavailableReason string) {
	meta := item.UpdatedAt
	if meta == "" {
		meta = item.Detail
	}
	if item.ProjectName != "" && !strings.Contains(meta, item.ProjectName) {
		if meta != "" {
			meta = item.ProjectName + " · " + meta
		} else {
			meta = item.ProjectName
		}
	}
	renderMentionItemPreviewHeader(IconMessageSquarePlus(), item.Label, meta, false)
	if unavailableReason != "" {
		ui.Text(unavailableReason).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
		return
	}
	digest := mentionPreviewDigestOf(item.ThreadID)
	switch {
	case digest == nil || digest.loading:
		ui.Text(locale.T("cmpAttachReadingText")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	case digest.err != "":
		ui.Text(locale.T("cmpLoadFailedWithErr", "err", digest.err)).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MaxLines(4), style.Ellipsis("…"))
	default:
		goal := strings.TrimSpace(digest.goal)
		conclusion := strings.TrimSpace(digest.conclusion)
		if goal == "" && conclusion == "" {
			summary := mentionThreadPreviewSummary(digest)
			if summary == "" {
				summary = locale.T("cmpMentionChatNoContent")
			}
			ui.Text(summary).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.LineHeight(1.5), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill), style.MinWidth(0), style.MaxLines(8), style.Ellipsis("…"))
			return
		}
		ui.Column().Key("mention-preview-thread-sections").Style(style.Width(style.Fill), style.Gap(Space2), style.Overflow(style.Clip)).Children(func() {
			if goal != "" {
				ui.Column().Key("mention-preview-thread-goal").Style(style.Width(style.Fill), style.Gap(Space0)).Children(func() {
					ui.Text(locale.T("cmpMentionFirstPrompt")).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemeTertiaryText))
					ui.Text(goal).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.LineHeight(1.45), style.TextColor(style.Palette.Text), style.Width(style.Fill), style.MinWidth(0), style.MaxLines(3), style.Ellipsis("…"))
				})
			}
			if conclusion != "" {
				ui.Column().Key("mention-preview-thread-conclusion").Style(style.Width(style.Fill), style.Gap(Space0)).Children(func() {
					ui.Text(locale.T("cmpMentionLastReply")).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemeTertiaryText))
					ui.Text(conclusion).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.LineHeight(1.45), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill), style.MinWidth(0), style.MaxLines(4), style.Ellipsis("…"))
				})
			}
		})
	}
}

func renderMentionProjectPreview(item *completionItem) {
	renderMentionItemPreviewHeader(IconFolderOpen(), item.Label, item.Detail, false)
	if len(item.ProjectThreads) == 0 {
		ui.Text(locale.T("cmpMentionProjectNoChats")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeTertiaryText))
		return
	}
	shown := item.ProjectThreads
	extra := item.ThreadCount - len(shown)
	if len(shown) > mentionPreviewMaxDirRows {
		extra = item.ThreadCount - mentionPreviewMaxDirRows
		shown = shown[:mentionPreviewMaxDirRows]
	}
	ui.Column().Key("mention-preview-project-list").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
		for i, th := range shown {
			title := strings.TrimSpace(th.Title)
			if title == "" {
				title = locale.T("tlUntitledChat")
			}
			updated := formatRelativeTime(th.UpdatedAt)
			ui.Row().Key(fmt.Sprintf("mention-preview-project-thread-%d", i)).
				Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					ui.Icon(IconMessageSquarePlus()).Style(style.Width(mentionMenuCrumbSepSize), style.Height(mentionMenuCrumbSepSize), style.TextColor(ThemeTertiaryText))
					ui.Text(title).
						Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					ui.Spacer()
					if updated != "" {
						ui.Text(updated).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.NoShrink(true))
					}
				})
		}
		if extra > 0 {
			ui.Text(locale.T("cmpMentionMoreItems", "count", extra)).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText))
		}
	})
}

func mentionThreadPreviewSummary(d *mentionPreviewDigest) string {
	if d == nil {
		return ""
	}
	var parts []string
	if g := strings.TrimSpace(d.goal); g != "" {
		parts = append(parts, g)
	}
	if con := strings.TrimSpace(d.conclusion); con != "" && con != strings.TrimSpace(d.goal) {
		parts = append(parts, con)
	}
	if len(parts) == 0 && len(d.recent) > 0 {
		last := d.recent[len(d.recent)-1]
		if t := strings.TrimSpace(last.text); t != "" {
			parts = append(parts, t)
		}
	}
	return strings.Join(parts, "\n\n")
}

func renderMentionDirPreview(item *completionItem, preview *mentionItemPreview) {
	meta := ""
	if preview != nil && !preview.loading && preview.err == "" {
		meta = locale.T("cmpItemsCount", "count", len(preview.dirEntries))
	}
	renderMentionItemPreviewHeader(IconFolderOpen(), item.Path+"/", meta, true)
	switch {
	case preview == nil || preview.loading:
		ui.Text(locale.T("cmpAttachReadingText")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	case preview.err != "":
		ui.Text(locale.T("cmpLoadFailedWithErr", "err", preview.err)).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MaxLines(4), style.Ellipsis("…"))
	case len(preview.dirEntries) == 0:
		ui.Text(locale.T("cmpMentionEmptyDir")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeTertiaryText))
	default:
		shown := preview.dirEntries
		extra := 0
		if len(shown) > mentionPreviewMaxDirRows {
			extra = len(shown) - mentionPreviewMaxDirRows
			shown = shown[:mentionPreviewMaxDirRows]
		}
		ui.Column().Key("mention-preview-dir-list").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
			for i, entry := range shown {
				icon := IconFile()
				name := entry.Name
				if entry.IsDir {
					icon = IconFolder()
					if !strings.HasSuffix(name, "/") {
						name += "/"
					}
				}
				ui.Row().Key(fmt.Sprintf("mention-preview-dir-item-%d", i)).
					Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						ui.Icon(icon).Style(style.Width(mentionMenuCrumbSepSize), style.Height(mentionMenuCrumbSepSize), style.TextColor(ThemeTertiaryText))
						ui.Text(name).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
			}
			if extra > 0 {
				ui.Text(locale.T("cmpMentionMoreItems", "count", extra)).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(ThemeTertiaryText))
			}
		})
	}
}

func isMentionPreviewUnsupportedErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unsupported") || strings.Contains(msg, "not supported")
}

func renderMentionFilePreview(item *completionItem, preview *mentionItemPreview) {
	meta := ""
	if item.Ignored {
		meta = ".gitignore"
	} else if preview != nil && !preview.loading && preview.err == "" {
		switch preview.kind {
		case "binary":
			meta = locale.T("cmpMentionBinary")
		case "image":
			meta = locale.T("cmpMentionImage")
		default:
			if len(preview.lines) > 0 {
				meta = locale.T("cmpMentionLinesCount", "count", len(preview.lines))
			}
		}
	}
	renderMentionItemPreviewHeader(IconFile(), item.Path, meta, true)
	switch {
	case preview == nil || preview.loading:
		ui.Text(locale.T("cmpAttachReadingText")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	case preview.err != "":
		ui.Text(locale.T("cmpLoadFailedWithErr", "err", preview.err)).
			Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.MaxLines(4), style.Ellipsis("…"))
	case preview.kind == "binary":
		ui.Text(locale.T("cmpMentionBinaryNoPreview")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeTertiaryText))
	case preview.kind == "image":
		ui.Text(locale.T("cmpMentionImageNoPreview")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeTertiaryText))
	case preview.kind == "" && len(preview.lines) == 0 && preview.totalSize == 0 && preview.err == "":
		// 客户端不支持或空响应时保持空白。
	case len(preview.lines) == 0:
		ui.Text(locale.T("cmpMentionEmptyFile")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(ThemeTertiaryText))
	default:
		ui.Column().Key("mention-preview-code").Style(style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
			for i, line := range preview.lines {
				ui.Row().Key(fmt.Sprintf("mention-preview-code-line-%d", i)).
					Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).
					Children(func() {
						ui.Text(strconv.Itoa(i+1)).
							Style(style.Width(mentionPreviewLineNumW), style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(ThemeTertiaryText), style.NoShrink(true))
						ui.Text(line).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
					})
			}
		})
	}
}
