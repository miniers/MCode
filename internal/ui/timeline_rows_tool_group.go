// 工具调用分类、标题和分组。
package mcodeui

import (
	"fmt"
	"mcode/internal/config"
	"mcode/internal/locale"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const timelineToolGroupIconSize float32 = 11

// toolNameKey 规整工具名：小写、去掉 MCP 前缀与命名空间、去掉 _ 与 -，用于归类。
func toolNameKey(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))
	if idx := strings.LastIndex(key, "__"); idx != -1 {
		key = key[idx+2:]
	}
	if idx := strings.LastIndexAny(key, "./:"); idx != -1 {
		key = key[idx+1:]
	}
	key = toolNameKeyStripper.Replace(key)
	switch key {
	case "readfile":
		return "read"
	case "writefile":
		return "write"
	case "editfile":
		return "edit"
	default:
		return key
	}
}

// classifyToolCategory 按工具名归类，供工具组摘要统计使用。
func classifyToolCategory(name string) toolCategory {
	key := toolNameKey(name)
	switch {
	case key == "":
		return toolCategoryOther
	case readToolNames[key]:
		return toolCategoryRead
	case searchToolNames[key]:
		return toolCategorySearch
	case fileEditToolNames[key]:
		return toolCategoryEdit
	case commandToolNames[key]:
		return toolCategoryCommand
	default:
		return toolCategoryOther
	}
}

// countToolGroupCategories 统计一组工具调用（含思考行）里各类别的出现次数。
func countToolGroupCategories(items []Message) toolGroupCounts {
	var counts toolGroupCounts
	for _, m := range items {
		if isTodoTimelineMessage(m) {
			continue
		}
		counts.total++
		switch {
		case isReasoningMessage(m):
			counts.thoughts++
		case parseCommandToolInfo(m).IsCommand:
			counts.commands++
		case isFileEditTool(m):
			counts.edits++
		default:
			switch classifyToolCategory(toolMessageName(m)) {
			case toolCategoryCommand:
				counts.commands++
			case toolCategoryEdit:
				counts.edits++
			case toolCategoryRead:
				counts.reads++
			case toolCategorySearch:
				counts.searches++
			default:
				counts.others++
			}
		}
	}
	return counts
}

// toolGroupSummary 按类别统计一组工具调用（含思考行）并拼出中文摘要，计数为 0 的类别省略。
func toolGroupSummary(items []Message) string {
	return toolGroupSummaryText(countToolGroupCategories(items))
}

// toolGroupCategoryNames 只显示组内出现的类别。
func toolGroupCategoryNames(counts toolGroupCounts) string {
	var names []string
	if counts.thoughts > 0 {
		names = append(names, locale.T("tlCatThinking"))
	}
	if counts.commands > 0 {
		names = append(names, locale.T("tlCatCommand"))
	}
	if counts.edits > 0 {
		names = append(names, locale.T("tlCatEdit"))
	}
	if counts.reads > 0 {
		names = append(names, locale.T("tlCatRead"))
	}
	if counts.searches > 0 {
		names = append(names, locale.T("tlCatSearch"))
	}
	if counts.others > 0 {
		names = append(names, locale.T("tlCatTool"))
	}
	if len(names) == 0 {
		return locale.T("tlCatTool")
	}
	return strings.Join(names, " · ")
}

// toolGroupSummaryText 把分类计数拼成中文摘要，计数为 0 的类别省略。
func toolGroupSummaryText(counts toolGroupCounts) string {
	parts := make([]string, 0, 6)
	if counts.thoughts > 0 {
		parts = append(parts, locale.T("tlSumThoughts", "count", counts.thoughts))
	}
	if counts.commands > 0 {
		parts = append(parts, locale.T("tlSumCommands", "count", counts.commands))
	}
	if counts.edits > 0 {
		parts = append(parts, locale.T("tlSumEdits", "count", counts.edits))
	}
	if counts.reads > 0 {
		parts = append(parts, locale.T("tlSumReads", "count", counts.reads))
	}
	if counts.searches > 0 {
		parts = append(parts, locale.T("tlSumSearches", "count", counts.searches))
	}
	if counts.others > 0 {
		parts = append(parts, locale.T("tlSumOthers", "count", counts.others))
	}
	if len(parts) == 0 {
		return locale.T("tlSumTotalTools", "count", counts.total)
	}
	return strings.Join(parts, " · ")
}

// toolCallFields 返回工具调用的输入字段：优先解析 m.ToolInput 的完整 JSON，
// 拿不到（旧消息或输入被截断）时回退到从 m.Text 首行提取。
func toolCallFields(m Message) map[string]any {
	if fields := toolInputFields(m); len(fields) > 0 {
		return fields
	}
	return toolTextFieldsCached(m)
}

// toolTextFieldsCached 从 m.Text 首行提取回退字段，结果按消息 ID 缓存；
// 结果只取决于 m.Text，因此单帧重复调用不再重复解码 JSON。
// 返回的 map 只读，调用方不得修改；m.ID 为空时不走缓存。
func toolTextFieldsCached(m Message) map[string]any {
	if m.ID == "" {
		return toolDisplayFieldsFromText(m.Text)
	}
	toolParseCacheMu.Lock()
	e, hit := toolParseCacheLookup(m)
	if hit && e.hasTextFields {
		fields := e.textFields
		toolParseCacheMu.Unlock()
		return fields
	}
	toolParseCacheMu.Unlock()

	// 解析在锁外进行，避免与其它缓存路径嵌套加锁。
	fields := toolDisplayFieldsFromText(m.Text)

	toolParseCacheMu.Lock()
	if hit && e.matches(m) {
		e.textFields, e.hasTextFields = fields, true
	} else {
		// 失配（Text 或 ToolInput 变了）时新建条目覆盖；输入字段只取决于 ToolInput，
		// 它没变就沿用旧条目上已算好的结果，不丢也不重算。
		rebuilt := newToolParseCacheEntry(m)
		if hit && e.ToolInput == m.ToolInput {
			rebuilt.hasFields, rebuilt.fields = e.hasFields, e.fields
		}
		rebuilt.textFields, rebuilt.hasTextFields = fields, true
		toolParseCachePut(m, rebuilt)
	}
	toolParseCacheMu.Unlock()
	return fields
}

// toolFieldString 不区分大小写地取输入字段的第一个非空字符串值：
// 各家工具的字段名大小写并不统一（Path/path/filePath）。
func toolFieldString(fields map[string]any, keys ...string) (string, bool) {
	for _, key := range keys {
		for k, v := range fields {
			if !strings.EqualFold(k, key) {
				continue
			}
			if s, ok := v.(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s), true
			}
		}
	}
	return "", false
}

// toolFieldInt 不区分大小写地取输入字段的整数值：JSON 数字与数字字符串都接受。
func toolFieldInt(fields map[string]any, keys ...string) (int, bool) {
	for _, key := range keys {
		for k, v := range fields {
			if !strings.EqualFold(k, key) {
				continue
			}
			switch n := v.(type) {
			case float64:
				return int(n), true
			case string:
				if i, err := strconv.Atoi(strings.TrimSpace(n)); err == nil {
					return i, true
				}
			}
		}
	}
	return 0, false
}

// toolCallFirstStringValue 取输入里第一个非空字符串值（按字段名排序，保证每次渲染结果一致）。
func toolCallFirstStringValue(fields map[string]any) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if s, ok := fields[k].(string); ok && strings.TrimSpace(s) != "" {
			return truncateCommandLine(s, 80)
		}
	}
	return ""
}

// toolCallPath 返回工具调用涉及的文件路径（完整路径，供 tooltip 与目录展示）；不涉及文件时返回空。
func toolCallPath(m Message) string {
	if p, ok := toolFieldString(toolCallFields(m), toolCallPathKeys...); ok {
		return p
	}
	// apply_patch 这类把路径写在补丁头或补丁正文里的工具交给提取逻辑
	if paths := toolCallEditPaths(m); len(paths) > 0 {
		return paths[0]
	}
	return ""
}

// toolPatchBodyPaths 从工具输入、文本与输出里的补丁正文中提取被修改的路径（去重，保持出现顺序）。
// 按 +++ b/（含删除文件时的 --- a/）→ diff --git → *** File: 的顺序尝试，先有结果的一层即返回。
func toolPatchBodyPaths(m Message) []string {
	src := m.ToolInput + "\n" + m.Text
	// 补丁正文有时被塞进 JSON 字符串，换行是转义后的 \n，先还原成真实换行再按行匹配
	src = strings.ReplaceAll(src, `\n`, "\n")
	for _, re := range []*regexp.Regexp{toolPatchFileLineRe, toolPatchGitLineRe, toolPatchHdrLineRe} {
		var paths []string
		seen := make(map[string]bool)
		for _, match := range re.FindAllStringSubmatch(src, -1) {
			p := strings.TrimSpace(match[1])
			if p == "" || p == "/dev/null" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
		if len(paths) > 0 {
			return paths
		}
	}
	return nil
}

// toolCallEditPaths 返回编辑类工具涉及的全部文件路径（去重，保持出现顺序）：
// 先按大小写不敏感的路径字段（Path/path/filePath 等）取结构化的单个路径——此时以 ToolInput
// 为准，避免被截断的 Text 影响；其次用输入字段与 apply_patch 补丁头（toolEditedPaths），
// 拿不到时再从工具文本和输出里的补丁正文提取——入参为 "apply_patch {}" 时路径只存在于正文里。
func toolCallEditPaths(m Message) []string {
	// 这里直接读字段而不调 toolCallPath：toolCallPath 会回调本函数，互相调用会形成递归
	if isFileEditTool(m) {
		if p, ok := toolFieldString(toolCallFields(m), toolCallPathKeys...); ok {
			return []string{p}
		}
	}
	if paths := toolEditedPaths(m); len(paths) > 0 {
		return paths
	}
	if !isFileEditTool(m) {
		return nil
	}
	return toolPatchBodyPaths(m)
}

// toolCallEditVerb 区分「新建」与「编辑」：写入类工具返回「新建」，其余修改类工具返回「编辑」。
func toolCallEditVerb(name string) string {
	if createToolNames[toolNameKey(name)] {
		return locale.T("tlToolVerbCreate")
	}
	return locale.T("tlToolVerbEdit")
}

// toolCallLineRange 返回读取类工具的行范围后缀（如 ":120–525"）：
// 优先 StartLine/EndLine，其次 offset/limit（offset 为起始行偏移），都没有时返回空。
func toolCallLineRange(fields map[string]any) string {
	start, hasStart := toolFieldInt(fields, "start_line", "startline", "start")
	end, hasEnd := toolFieldInt(fields, "end_line", "endline", "end")
	switch {
	case hasStart && hasEnd:
		return fmt.Sprintf(":%d–%d", start, end)
	case hasStart:
		return fmt.Sprintf(":%d", start)
	case hasEnd:
		return fmt.Sprintf(":1–%d", end)
	}
	offset, hasOffset := toolFieldInt(fields, "offset")
	limit, hasLimit := toolFieldInt(fields, "limit")
	switch {
	case hasOffset && hasLimit && limit > 0:
		return fmt.Sprintf(":%d–%d", offset, offset+limit)
	case hasOffset:
		return fmt.Sprintf(":%d", offset)
	}
	return ""
}

// toolCallTitle 生成工具行的可读标题，取代原来直翻的「工具名 {JSON}」截断文本：
// verb 是动词（读取/编辑/新建/搜索，命令为 "$"，其余工具用工具名），
// target 是主要对象（文件名、模式串、命令正文），detail 是补充信息（行范围、搜索范围）。
// 只从工具输入里取字段，不回显原始 JSON；字段名不区分大小写。
func toolCallTitle(m Message) (verb, target, detail string) {
	name := strings.TrimSpace(toolMessageName(m))
	originalName := name
	switch name {
	case "read_file", "write_file", "edit_file":
		name = toolNameKey(name)
	}
	fields := toolCallFields(m)

	switch classifyToolCategory(name) {
	case toolCategoryRead:
		if path := toolCallPath(m); path != "" {
			return locale.T("tlToolVerbRead"), filepath.Base(path), toolCallLineRange(fields)
		}
	case toolCategoryEdit:
		if paths := toolCallEditPaths(m); len(paths) > 0 {
			if len(paths) > 1 {
				return toolCallEditVerb(name), locale.T("tlFileCount", "count", len(paths)), ""
			}
			return toolCallEditVerb(name), filepath.Base(paths[0]), ""
		}
	case toolCategorySearch:
		if pattern, ok := toolFieldString(fields, toolCallPatternKeys...); ok {
			path, _ := toolFieldString(fields, toolCallSearchPathKeys...)
			return locale.T("tlToolVerbSearch"), `"` + truncateCommandLine(pattern, 60) + `"`, path
		}
	case toolCategoryCommand:
		if info := parseCommandToolInfo(m); info.Command != "" {
			return "$", info.Command, ""
		}
	}
	if isCommandTool(m) {
		if info := parseCommandToolInfo(m); info.Command != "" {
			return "$", info.Command, ""
		}
	}
	// 其余工具：动词用工具名，对象取第一个字符串参数；
	// 没有结构化输入时退回工具文本首行剩下的部分（旧消息或非 JSON 工具，如 "ls -la"），不回显 JSON
	if value := toolCallFirstStringValue(fields); value != "" {
		return name, value, ""
	}
	return name, toolCallTextRemainder(m, originalName), ""
}

// toolCallVerbTense 把工具行动词改成与当前状态一致的时态：运行中用「正在读取」「正在运行」，
// 结束后用「已读取」「已运行」，失败时按已完成（失败本身就是一种结束）处理。
// 命令行的「$」、未知工具名与空动词原样返回：这两类不是中文动词，分词时态反而难读。
func toolCallVerbTense(verb string, running, failed bool) string {
	done, doing, known := toolCallVerbTensePair(verb)
	switch {
	case !known:
		return verb
	case failed:
		return done
	case running:
		return doing
	default:
		return done
	}
}

// toolCallVerbTensePair 返回一个中文动词的完成体与进行体；不是内置动词时 known 为 false。
func toolCallVerbTensePair(verb string) (done, doing string, known bool) {
	switch verb {
	case locale.T("tlToolVerbRead"), "读取":
		return locale.T("tlToolVerbReadDone"), locale.T("tlToolVerbReadDoing"), true
	case locale.T("tlToolVerbEdit"), "编辑":
		return locale.T("tlToolVerbEditDone"), locale.T("tlToolVerbEditDoing"), true
	case locale.T("tlToolVerbCreate"), "新建":
		return locale.T("tlToolVerbCreateDone"), locale.T("tlToolVerbCreateDoing"), true
	case locale.T("tlToolVerbSearch"), "搜索":
		return locale.T("tlToolVerbSearchDone"), locale.T("tlToolVerbSearchDoing"), true
	}
	return "", "", false
}

// toolCallVerb 返回工具行的中文动词：按工具状态选时态，命令行统一用 "$"。
func toolCallVerb(verb string, m Message) string {
	// 后台任务仍由 provider 继续执行，按进行时显示（「正在读取」），和运行中一致。
	return toolCallVerbTense(verb, isToolRunning(m) || isToolBackground(m), isToolFailed(m))
}

// toolCallTextRemainder 返回工具文本首行去掉工具名后的剩余部分；没有剩余内容或剩余内容以 JSON 开头时返回空。
func toolCallTextRemainder(m Message, name string) string {
	line := m.Text
	if idx := strings.IndexByte(line, '\n'); idx != -1 {
		line = line[:idx]
	}
	rest := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), name))
	if rest == "" || strings.HasPrefix(rest, "{") {
		return ""
	}
	return truncateCommandLine(rest, 80)
}

// toolGroupStartTime 返回组内第一条工具消息的时间戳；组里没有带时间戳的工具行时返回零值。
func toolGroupStartTime(tools []Message) time.Time {
	for _, m := range tools {
		if m.Role != "tool" {
			continue
		}
		if at, ok := messageTime(m); ok {
			return at
		}
	}
	return time.Time{}
}

// toolGroupClock 把组内首条工具消息的时刻格式化为组头右侧的 HH:mm（本地时区），零值返回空。
func toolGroupClock(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Local().Format("15:04")
}

// toolGroupHeaderTooltip 给组头摘要补上完整日期时间，方便悬停确认这组命令是什么时候跑的。
func toolGroupHeaderTooltip(summary string, at time.Time) string {
	if at.IsZero() {
		return summary
	}
	return summary + " · " + at.Local().Format("2006-01-02 15:04:05")
}

func toolGroupRunningCommandIDs(tools []Message) []string {
	var ids []string
	for _, m := range tools {
		if isCommandCard(m) {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func findMessageByID(list []Message, id string) (Message, bool) {
	for _, m := range list {
		if m.ID == id {
			return m, true
		}
	}
	return Message{}, false
}

// renderToolGroupItem 渲染多个连续工具调用的合并组头（按 2.5 节）：一行文字摘要（如「用时 3.2s · 思考 4 次 · 运行 5 条命令」），
// 后面紧跟展开箭头，整行可点击展开或收起。展开后的节拍由列表虚拟化为独立行（renderToolBeatItem）。
// liveID 命中组内消息，或这个组就是运行中会话末尾的活动段时，摘要前显示运行中的点阵图标，
// 摘要带「工作中 · 」前缀、耗时每秒刷新，折叠态还会在组头下方列出最近几条工具行的只读预览。
func renderToolGroupItem(s *chatState, tools []Message, groupID string, liveID string, defaultOpen bool) ui.Element {
	item := timelineItem{
		kind:          timelineItemToolGroup,
		tools:         tools,
		id:            groupID,
		groupID:       groupID,
		groupExpanded: defaultOpen,
	}
	return renderToolGroupItemReactive(s, func() timelineItem { return item }, func() string { return liveID })
}

func renderToolGroupItemReactive(s *chatState, itemFn func() timelineItem, liveIDFn func() string) ui.Element {
	initItem := ui.Untrack(itemFn)
	groupID := initItem.id
	open := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		defaultOpen := itemFn().groupExpanded
		if s == nil {
			return defaultOpen
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		return toolGroupOpen(s.expandedTool, groupID, defaultOpen)
	}

	runningMemo := ui.NewMemo(func() bool {
		if s != nil {
			_ = s.catalogSignal().Get().rev
		}
		tools := itemFn().tools
		liveID := ""
		if liveIDFn != nil {
			liveID = liveIDFn()
		}
		return toolGroupLive(s, tools, liveID)
	})

	headerTextMemo := ui.NewMemo(func() string {
		tools := itemFn().tools
		// 关闭“显示思考过程”时，摘要不能再统计思考次数
		summaryTools := tools
		if !isShowReasoningEnabled(s) {
			filtered := make([]Message, 0, len(tools))
			for _, m := range tools {
				if !isReasoningMessage(m) {
					filtered = append(filtered, m)
				}
			}
			summaryTools = filtered
		}
		return toolGroupCategoryNames(countToolGroupCategories(summaryTools))
	})
	clockMemo := ui.NewMemo(func() string {
		return toolGroupClock(toolGroupStartTime(itemFn().tools))
	})
	tooltipMemo := ui.NewMemo(func() string {
		return toolGroupHeaderTooltip(headerTextMemo.Get(), toolGroupStartTime(itemFn().tools))
	})
	previewRowIDsMemo := ui.NewMemoFunc(func() []string {
		tools := itemFn().tools
		preview := toolGroupPreviewTools(tools, toolGroupPreviewCount)
		running := toolGroupRunningCommandIDs(tools)
		if len(preview) == 0 && len(running) == 0 {
			return nil
		}
		ids := make([]string, 0, len(preview)+len(running))
		for _, m := range preview {
			ids = append(ids, m.ID)
		}
		ids = append(ids, running...)
		return ids
	}, slices.Equal[[]string])

	btnLabel := func() string {
		if open() {
			return locale.T("tlCollapse")
		}
		return locale.T("tlExpand")
	}

	return ui.Column().Key("msg-group-"+groupID).Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s))).Children(func() {
		header := ui.Row().Key("group-header-"+groupID).
			Group().
			Style(
				style.Gap(Space2),
				style.Align(style.Center),
				style.Padding(Space0, Space2),
				style.Radius(RadiusSM),
				style.MinHeight(24),
				style.Cursor(style.CursorPointer),
				style.Background(style.Transparent),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08*0.35))),
			).
			Focusable().
			Role(ui.RoleButton).
			Label(btnLabel).
			Tooltip(tooltipMemo.Get).
			OnClick(func() {
				s.setToolGroupOpen(groupID, !ui.Untrack(open))
			})
		focusRing(header)

		iconAnim := motionAnimateTo(func() float32 {
			if open() {
				return 90
			}
			return 0
		}, motionFast, motionEaseStandard)
		revealAnim := motionAnimateTo(func() float32 {
			if open() {
				return 1
			}
			return 0
		}, motionFast, motionEaseStandard)

		header.Children(func() {
			ui.Show(runningMemo, func() {
				glyphID := groupID
				if len(initItem.tools) > 0 && initItem.tools[0].ID != "" {
					glyphID = initItem.tools[0].ID
				}
				renderRunningGlyph("tool-group-run-"+glyphID, 12, style.Palette.TextMuted)
			})
			// 摘要已带上“工作中 · / 用时 Xs · ”前缀，耗时不再单独显示一次
			ui.Text(headerTextMemo).Style(
				style.FontSize(scaledFontBind(TypeBody)),
				style.TextColor(style.Palette.TextMuted),
				style.GroupHover(style.TextColor(style.Palette.Text)),
			)
			ui.Icon(IconChevronRight()).Style(
				style.Width(timelineToolGroupIconSize),
				style.Height(timelineToolGroupIconSize),
				style.TextColor(style.Palette.TextMuted),
				style.GroupHover(style.TextColor(style.Palette.Text)),
				style.Rotate(func() float32 { return float32(iconAnim.Get()) }),
			)
			// 右侧时刻位：默认透明，组头 hover 或展开时淡入；组内没有时间戳就不画。
			ui.Show(func() bool { return clockMemo.Get() != "" }, func() {
				ui.Spacer()
				ui.Text(clockMemo).Key("group-time-"+groupID).
					Style(
						style.FontSize(scaledFontBind(TypeCaption)),
						style.TextColor(style.Palette.TextMuted),
						style.Width(44),
						style.TextAlign(style.End),
						style.Opacity(func() float32 { return float32(revealAnim.Get()) }),
						style.GroupHover(style.Opacity(1)),
					)
			})
		})
		// 末尾运行中且折叠时，组头下方以同一个列表容器渲染最近几条工具行与运行中/后台命令卡片；
		// 组跑完或展开后不再渲染。两者共用同一套间距与 32 DIP 外框高度，避免形态切换时高度抖动。
		ui.Show(func() bool { return runningMemo.Get() && !open() && len(previewRowIDsMemo.Get()) > 0 }, func() {
			renderToolGroupPreview(s, itemFn, groupID, previewRowIDsMemo)
		})
	})
}

// toolGroupLive 判断这个工具组是不是当前会话末尾仍在进行的活动组：组内命中了正在流式输出的消息，
// 或线程仍在运行且组内最后一条消息就是整个会话的最后一条消息（即末尾活动段由它收尾）。
// 每次渲染都重新判定，组跑完或回合结束时立刻回到普通折叠行，不依赖缓存里的旧状态。
func toolGroupLive(s *chatState, tools []Message, liveID string) bool {
	if len(tools) == 0 {
		return false
	}
	if liveID != "" && containsMessageID(tools, liveID) {
		return true
	}
	s.mu.Lock()
	lastID := ""
	if len(s.messages) > 0 {
		lastID = s.messages[len(s.messages)-1].ID
	}
	threadID := s.selectedThreadID
	s.mu.Unlock()
	if lastID == "" || lastID != tools[len(tools)-1].ID {
		return false
	}
	return s.isThreadRunning(threadID)
}

// toolGroupPreviewTools 返回折叠预览要显示的非命令卡片工具行：按原始顺序排列，最多 limit 条。
// 运行中/后台命令卡片在同一容器内占行且不截断，这里扣掉它们的数量给它们留出位置，
// 新命令到来时旧工具让位，总高度保持 limit 行不跳动（命令卡片超过 limit 时全部显示）。
// 例外：最近一条运行中的非命令工具一定保留，命令卡片占满 limit 时总行数会超过 limit。
func toolGroupPreviewTools(tools []Message, limit int) []Message {
	if limit <= 0 {
		return nil
	}
	running := 0
	live := -1 // 最近一条运行中的非命令工具
	for i, m := range tools {
		if isCommandCard(m) {
			running++
		} else if m.Role == "tool" && isToolRunning(m) && !isTodoTimelineMessage(m) {
			live = i
		}
	}
	limit = max(limit-running, 0)
	if live >= 0 {
		limit = max(limit, 1)
	}
	picked := make([]Message, 0, limit)
	for i := len(tools) - 1; i >= 0 && len(picked) < limit; i-- {
		if tools[i].Role != "tool" || isTodoTimelineMessage(tools[i]) || isCommandCard(tools[i]) {
			continue
		}
		if live >= 0 && i > live && len(picked) == limit-1 {
			continue // 最后一个名额留给 live
		}
		picked = append(picked, tools[i])
	}
	slices.Reverse(picked)
	return picked
}

func toolGroupPreviewChipKey(m Message) string {
	var b strings.Builder
	b.WriteString(toolMessageName(m))
	b.WriteByte('|')
	b.WriteString(m.Kind)
	b.WriteByte('|')
	b.WriteString(m.ToolStatus)
	b.WriteByte('|')
	if isToolBackground(m) {
		b.WriteByte('B')
	}
	if isToolFailed(m) {
		b.WriteByte('F')
	}
	if isToolBlockedByHook(m) {
		b.WriteByte('H')
	}
	if toolChipCommandDescription(m) {
		b.WriteByte('D')
	}
	return b.String()
}

// renderToolGroupPreview 在同一个列表容器里竖排折叠预览的只读胶囊与运行中/后台命令卡片：
// 共用同一套间距和固定外框高度，并按消息 ID 稳定复用行节点，避免相邻胶囊变化时重建运行卡片。
func renderToolGroupPreview(s *chatState, itemFn func() timelineItem, groupID string, rowIDs *ui.Memo[[]string]) {
	ui.Column().Key("group-preview-"+groupID).
		Style(style.Width(style.Fill), style.Gap(Space1), style.Padding(Hairline, Space2, Hairline, toolBeatPadLeft)).
		Children(func() {
			ui.For(rowIDs.Get, func(id string) string { return id }, func(id string) {
				var last Message
				msgMemo := ui.NewMemoFunc(func() Message {
					if m, ok := findMessageByID(itemFn().tools, id); ok {
						last = m
						return m
					}
					return last
				}, messageEqual)
				isCardMemo := ui.NewMemo(func() bool {
					return isCommandCard(msgMemo.Get())
				})
				ui.Column().Key("group-preview-item-" + id).Style(style.Width(style.Fill)).Children(func() {
					ui.Show(isCardMemo, func() {
						renderCommandCardReactive(s, msgMemo.Get, func() []Message { return itemFn().tools })
					})
					ui.Show(func() bool { return !isCardMemo.Get() }, func() {
						chipKeyMemo := ui.NewMemo(func() string {
							return toolGroupPreviewChipKey(msgMemo.Get())
						})
						ui.DynamicOn(chipKeyMemo.Get, func(_ string) {
							s.renderToolChipReadOnlyReactive(msgMemo.Get)
						})
					})
				})
			})
		})
}

// renderToolChipReadOnly 渲染预览里的只读胶囊：状态字形、类别标记、短标题与耗时与普通胶囊一致，
// 但不响应点击，也不展开工具详情。
func renderToolChipReadOnly(s *chatState, m Message) {
	s.renderToolChipReadOnlyReactive(func() Message { return m })
}

// renderToolChipReadOnlyReactive 渲染预览里的只读胶囊，消息内容由 msgFn 驱动。
// 运行中或后台命令走同一容器内的命令卡片分支；非命令的后台任务仍在这里显示实时时长。
func (s *chatState) renderToolChipReadOnlyReactive(msgFn func() Message) {
	m := ui.Untrack(msgFn)
	cmdInfo := parseCommandToolInfo(m)
	category := classifyToolCategory(toolMessageName(m))
	isBg := isToolBackground(m)
	// 只读预览里的后台任务同样显示实时运行时长，避免被误读成已完成。
	var bgTick *ui.Signal[time.Time]
	if isBg {
		bgTick = timelineSecond(ui.Current())
	}

	var appCfg config.AppearanceConfig
	if st := getChatSettings(s); st != nil {
		appCfg = st.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)
	label := ui.NewMemo(func() string {
		cur := msgFn()
		verb, target, detail := toolCallTitle(cur)
		if isToolBackground(cur) {
			verb = toolCallVerb(verb, cur)
		}
		return locale.T("tlPreviewPrefix", "label", toolCallRowLabel(verb, target, detail))
	})
	title := ui.NewMemo(func() string {
		verb, target, _ := toolCallTitle(msgFn())
		return toolChipShortTitle(msgFn(), toolCallVerb(verb, msgFn()), target)
	})
	duration := ui.NewMemo(func() string {
		cur := msgFn()
		if d := parseCommandToolInfo(cur).Duration; d != "" {
			return d
		}
		return toolElapsedText(cur)
	})
	chipStyle := style.Of(
		style.AlignSelf(style.Start),
		style.Gap(Space2),
		style.Height(commandCardHeadHeight),
		style.Radius(commandCardHeadHeight/2),
		style.Padding(0, Space3),
		style.Background(style.Palette.TextMuted.Alpha(0.06)),
	)
	if isToolFailed(m) {
		chipStyle = style.Of(chipStyle, style.BorderWidth(Hairline), style.BorderColor(style.Palette.Danger))
	}
	chip := ui.Row().Key("tool-chip-preview-" + m.ID).
		Style(chipStyle).Label(label).
		Tooltip(func() string { return label.Get() })

	chip.Children(func() {
		renderToolChipStatus(m)
		renderToolChipCategoryMark(category, cmdInfo.IsCommand, fontFam)
		titleStyle := style.Of(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
		if cmdInfo.IsCommand && !toolChipCommandDescription(m) {
			titleStyle = style.Of(titleStyle, style.Font(fontFam))
		}
		ui.Text(title).Style(titleStyle)
		if isBg {
			ui.Text(func() string {
				text, _ := toolBackgroundBadgeAt(msgFn(), bgTick.Get())
				return text
			}).Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted.Alpha(0.85)))
		} else {
			ui.Show(func() bool { return duration.Get() != "" }, func() {
				ui.Text(duration).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted.Alpha(0.85)))
			})
		}
	})
}

// toolGroupOpen 返回工具组的实际开合状态：用户显式设置过就以设置为准，
// 没有设置过时用默认值（所有组默认折叠，运行中的组靠组头耗时与预览显示进度）。
func toolGroupOpen(expanded map[string]bool, groupID string, defaultOpen bool) bool {
	if v, ok := expanded[groupID]; ok {
		return v
	}
	return defaultOpen
}

const toolGroupEnterWindow = 2 * DurBase

// setToolGroupOpen 显式记录工具组的开合状态，覆盖默认值
// （运行中的活动组默认展开，用户点一下后按用户设置收起）。
func (s *chatState) setToolGroupOpen(groupID string, open bool) {
	s.mu.Lock()
	if s.expandedTool == nil {
		s.expandedTool = make(map[string]bool)
	}
	s.expandedTool[groupID] = open
	if open {
		s.toolGroupEnterID = groupID
		s.toolGroupEnterAt = time.Now()
		s.toolGroupEnterMounted = nil
	} else if s.toolGroupEnterID == groupID {
		s.toolGroupEnterID = ""
		s.toolGroupEnterAt = time.Time{}
		s.toolGroupEnterMounted = nil
	}
	s.expandedRev++
	s.mu.Unlock()
	s.holdChatPlace()
	s.publishTimeline()
	s.invalidate()
}
