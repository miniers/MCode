package mcodeui

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"
	"mcode/internal/agentconf"
	"mcode/internal/locale"
	"mcode/internal/openartifact"
)

type completionKind int

const (
	completionNone completionKind = iota
	completionSlash
	completionMention
	// completionSkill 是 '$' 触发的技能补全；追加在末尾，保持既有取值的字面量不变。
	completionSkill
)

// completionItem 描述单个候选补全项。
type completionItem struct {
	Label       string // 菜单显示名称（斜杠带 "/"，文件为文件名，目录带 "/"，会话为标题）
	Detail      string // 次要说明文字（搜索命中文件的相对目录提示、斜杠/技能说明、会话相对时间）
	Description string // 预览条展示的完整说明（技能为 Description，斜杠为原始 Detail）
	Insert      string // 插入草稿的文本（斜杠 "/"+Name，提及 "@"+Path）
	Hint        string // 高亮时显示在底部预览条的参数提示或说明
	Path        string // '@' 提及对应的工作区相对路径（不含首尾 '/'）
	ThreadID    string // 会话提及项对应的会话 ID；非空表示这是 @ 会话引用
	Icon        string // 可选的候选类型图标，目前仅 "thread"（会话气泡）
	Source      string // 技能来源（project/global/external），用于右侧来源胶囊；非技能项为空
	Tag         string // 非空时 confirmCompletion 为插入文本写入 Tag 属性，使胶囊高亮与退格整段删除生效
	IsDir       bool   // 是否为目录项
	Ignored     bool   // 是否被 .gitignore 忽略
	// Header 表示分组标题行（「本地操作」/「会话与 Provider」/「会话」/「文件」），不可选中，上下键跳过。
	Header bool
}

// ThreadMention 是一条被引用的会话：胶囊展示 Title，发送时按 ThreadID 展开上下文块。
type ThreadMention struct {
	ThreadID string
	Title    string
}

// slashCommandAliases 斜杠命令别名表，key 为命令名（不带 '/'），value 为别名（同样不带 '/'）。
// 别名只参与过滤与菜单展示，插入草稿时始终使用命令本名。
var slashCommandAliases = map[string][]string{
	"model":         {"m"},
	"effort":        {"think", "reasoning"},
	"fast":          {"speed"},
	"mode":          {"build"},
	"plan":          {"arc"},
	"export":        {"save", "dump"},
	"clear":         {"new", "reset"},
	"compact":       {"summarize"},
	"forward":       {"handoff", "fw"},
	"pair":          {"swarm", "hydra"},
	"open-artifact": {"artifact", "交付物", "创建", "做", "生成"},
}

// slashCommandArgHintKeys 斜杠命令参数示例或说明的文案键，key 为命令名（不带 '/'）。
var slashCommandArgHintKeys = map[string]string{
	"model":   "cmpSlashHintModel",
	"export":  "cmpSlashHintExport",
	"copy":    "cmpSlashHintCopy",
	"plan":    "cmpSlashHintPlan",
	"compact": "cmpSlashHintCompact",
	"forward": "cmpSlashHintForward",
}

func slashCommandArgHint(name string) string {
	if name == "effort" {
		return "low | medium | high"
	}
	if key := slashCommandArgHintKeys[name]; key != "" {
		return locale.T(key)
	}
	return ""
}

// detectCompletion 检测草稿末尾的补全触发符及参数。
// 斜杠补全：草稿必须以 '/' 开头且整个草稿不含空白，query 为 '/' 之后的文本；
// 提及补全：草稿最后一个空白分隔的 token 以 '@' 开头（'@' 位于开头或前一字符为空白），query 为 '@' 之后的文本。
func detectCompletion(draft string) (kind completionKind, start int, query string) {
	if draft == "" {
		return completionNone, 0, ""
	}

	// 斜杠补全：必须以 '/' 开头且不含任何空白字符；排除 Markdown 代码块围栏与注释开头（```、//、/*），否则粘贴代码时会误弹命令列表
	if strings.HasPrefix(draft, "/") && strings.IndexFunc(draft, unicode.IsSpace) < 0 &&
		!strings.HasPrefix(draft, "//") && !strings.HasPrefix(draft, "/*") {
		return completionSlash, 0, draft[1:]
	}

	// 提及补全：看最后一个空白分隔的 token
	lastRune, _ := utf8.DecodeLastRuneInString(draft)
	if unicode.IsSpace(lastRune) {
		return completionNone, 0, ""
	}

	lastSpace := strings.LastIndexFunc(draft, unicode.IsSpace)
	var token string
	if lastSpace == -1 {
		start = 0
		token = draft
	} else {
		_, size := utf8.DecodeRuneInString(draft[lastSpace:])
		start = lastSpace + size
		token = draft[start:]
	}

	if strings.HasPrefix(token, "@") {
		return completionMention, start, token[1:]
	}

	// 技能补全：与 @ 同规则，token 以 '$' 开头
	if strings.HasPrefix(token, "$") {
		return completionSkill, start, token[1:]
	}

	return completionNone, 0, ""
}

// filterCommands 根据 query 对斜杠指令做大小写不敏感过滤，并按匹配优先级排序：
// 名称前缀 > 别名前缀 > 名称包含 > 别名包含 > Detail 包含 > 名称子序列（query 字符按顺序出现在名称里），
// 同分保持传入顺序，最多返回 limit 条；query 为空时返回全部命令（不截断）。
func filterCommands(cmds []SlashCommand, query string, limit int) []SlashCommand {
	q := strings.ToLower(query)
	if q == "" {
		return append([]SlashCommand(nil), cmds...)
	}
	if limit <= 0 {
		limit = 8
	}

	type scored struct {
		cmd   SlashCommand
		score int
	}
	matched := make([]scored, 0, len(cmds))
	for _, cmd := range cmds {
		if score, ok := slashCommandMatchScore(cmd, q); ok {
			matched = append(matched, scored{cmd: cmd, score: score})
		}
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].score < matched[j].score })

	res := make([]SlashCommand, 0, len(matched))
	for _, m := range matched {
		if len(res) == limit {
			break
		}
		res = append(res, m.cmd)
	}
	return res
}

// slashCommandMatchScore 返回命令与 query（已转小写）的匹配档位，档位越小越靠前；不匹配时返回 false。
func slashCommandMatchScore(cmd SlashCommand, q string) (int, bool) {
	name := strings.ToLower(cmd.Name)
	switch {
	case strings.HasPrefix(name, q):
		return 0, true
	case slashCommandAliasPrefixMatch(cmd.Name, q):
		return 1, true
	case strings.Contains(name, q):
		return 2, true
	case slashCommandAliasContainsMatch(cmd.Name, q):
		return 3, true
	case strings.Contains(strings.ToLower(cmd.Detail), q):
		return 4, true
	case isSubsequence(q, name):
		return 5, true
	}
	return 0, false
}

// slashCommandAliasPrefixMatch 判断命令是否存在以 query（已转小写）开头的别名。
func slashCommandAliasPrefixMatch(name, q string) bool {
	for _, alias := range slashCommandAliases[name] {
		if strings.HasPrefix(strings.ToLower(alias), q) {
			return true
		}
	}
	return false
}

// slashCommandAliasContainsMatch 判断命令是否存在包含 query（已转小写）的别名。
func slashCommandAliasContainsMatch(name, q string) bool {
	for _, alias := range slashCommandAliases[name] {
		if strings.Contains(strings.ToLower(alias), q) {
			return true
		}
	}
	return false
}

// matchingAlias 返回命令中与 query（已转小写）匹配的别名，前缀匹配优先；无匹配时返回空字符串。
func matchingAlias(name, q string) string {
	for _, alias := range slashCommandAliases[name] {
		if strings.HasPrefix(strings.ToLower(alias), q) {
			return alias
		}
	}
	for _, alias := range slashCommandAliases[name] {
		if strings.Contains(strings.ToLower(alias), q) {
			return alias
		}
	}
	return ""
}

// isSubsequence 判断 q 的字符是否按顺序出现在 s 中（不要求连续），两者均按字节比较。
func isSubsequence(q, s string) bool {
	if q == "" {
		return true
	}
	qi := 0
	for i := 0; i < len(s) && qi < len(q); i++ {
		if s[i] == q[qi] {
			qi++
		}
	}
	return qi == len(q)
}

// isLocalSlashCommand 判断命令是否属于 runLocalSlashCommand 在本地执行的命令集合。
func isLocalSlashCommand(name string) bool {
	switch strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "/") {
	case "mode", "model", "effort", "fast", "pair", "export", "clear", "copy", "forward":
		return true
	default:
		return false
	}
}

// slashCompletionItems 生成 '/' 补全菜单项：空查询时将 open-artifact 置顶，其余命令按「本地操作」「会话与 Provider」分组；
// 非空查询时按匹配优先级排序并限制条数。
func slashCompletionItems(cmds []SlashCommand, query string) []completionItem {
	if strings.TrimSpace(query) == "" {
		all := filterCommands(cmds, "", 0)
		var openArtifactCmd *SlashCommand
		var localCmds, sessionCmds []SlashCommand
		for _, cmd := range all {
			if strings.EqualFold(cmd.Name, "open-artifact") {
				if openArtifactCmd == nil {
					c := cmd
					openArtifactCmd = &c
				}
				continue
			}
			if isLocalSlashCommand(cmd.Name) {
				localCmds = append(localCmds, cmd)
			} else {
				sessionCmds = append(sessionCmds, cmd)
			}
		}
		items := make([]completionItem, 0, len(all)+2)
		if openArtifactCmd != nil {
			items = append(items, slashCommandsToItems([]SlashCommand{*openArtifactCmd}, "")...)
		}
		if len(localCmds) > 0 {
			items = append(items, completionItem{Label: locale.T("cmpSlashGroupLocal"), Header: true})
			items = append(items, slashCommandsToItems(localCmds, "")...)
		}
		if len(sessionCmds) > 0 {
			items = append(items, completionItem{Label: locale.T("cmpSlashGroupSession"), Header: true})
			items = append(items, slashCommandsToItems(sessionCmds, "")...)
		}
		return items
	}
	return slashCommandsToItems(filterCommands(cmds, query, 8), query)
}

// slashCommandsToItems 把命令转换为补全项；query 用于识别靠别名命中的命令，
// 这类命令的 Detail 末尾会追加「（别名 /xx）」；Hint 取自参数提示表。
func slashCommandsToItems(cmds []SlashCommand, query string) []completionItem {
	q := strings.ToLower(query)
	items := make([]completionItem, len(cmds))
	for i, cmd := range cmds {
		detail := cmd.Detail
		if q != "" {
			name := strings.ToLower(cmd.Name)
			if !strings.HasPrefix(name, q) && !strings.Contains(name, q) {
				if alias := matchingAlias(cmd.Name, q); alias != "" {
					detail += locale.T("cmpSlashAliasSuffix", "alias", alias)
				}
			}
		}
		icon := ""
		if strings.EqualFold(cmd.Name, "open-artifact") {
			icon = "sparkles"
		}
		items[i] = completionItem{
			Label:       "/" + cmd.Name,
			Detail:      detail,
			Description: cmd.Detail,
			Insert:      "/" + cmd.Name,
			Hint:        slashCommandArgHint(cmd.Name),
			Icon:        icon,
		}
	}
	return items
}

var skillScopeNames = []string{"project", "global", "external"}

// skillScopeFromQuery 解析 '$' 技能补全的分类前缀（project/global/external）与前缀之后的查询。
func skillScopeFromQuery(query string) (scope, rest string) {
	for _, name := range skillScopeNames {
		prefix := name + ":"
		if len(query) >= len(prefix) && strings.EqualFold(query[:len(prefix)], prefix) {
			return name, query[len(prefix):]
		}
	}
	return "", query
}

// filterSkillsByScope 按分类前缀过滤技能；scope 为空时原样返回。
func filterSkillsByScope(skills []agentconf.Skill, scope string) []agentconf.Skill {
	if scope == "" {
		return skills
	}
	filtered := make([]agentconf.Skill, 0, len(skills))
	for _, sk := range skills {
		if strings.EqualFold(sk.Scope, scope) {
			filtered = append(filtered, sk)
		}
	}
	return filtered
}

// skillCompletionItems 把技能转换成 $ 补全项，按「名称前缀 > 名称包含 > 路径包含 > 描述包含」排序，最多 20 条。
// 名字里的空格插入时替换为 '-'：detectCompletion 以空白切 token，含空格的 token 插入后会被当成两个 token。
func skillCompletionItems(skills []agentconf.Skill, query string) []completionItem {
	type scored struct {
		skill agentconf.Skill
		name  string
		score int
	}

	q := strings.ToLower(strings.TrimSpace(query))
	matched := make([]scored, 0, len(skills))
	seen := make(map[string]bool, len(skills))
	for _, sk := range skills {
		if sk.Disabled {
			continue
		}
		name := strings.TrimSpace(sk.ID())
		if name == "" || (sk.Name == "" && sk.Path == "") {
			continue
		}
		// 同名技能在不同 scope 各留一条（Detail 区分来源），完全相同的来源只留一条。
		key := sk.Agent + "\x00" + sk.Scope + "\x00" + sk.Plugin + "\x00" + name
		if seen[key] {
			continue
		}
		seen[key] = true
		score := 0
		if q != "" {
			var ok bool
			if score, ok = skillMatchScore(sk, name, q); !ok {
				continue
			}
		}
		matched = append(matched, scored{skill: sk, name: name, score: score})
	}
	sort.SliceStable(matched, func(i, j int) bool { return matched[i].score < matched[j].score })
	if len(matched) > 20 {
		matched = matched[:20]
	}

	items := make([]completionItem, len(matched))
	for i, m := range matched {
		items[i] = completionItem{
			Label:       "$" + m.name,
			Detail:      m.skill.Agent + " · " + m.skill.Scope,
			Description: strings.TrimSpace(m.skill.Description),
			Insert:      "$" + strings.ReplaceAll(m.name, " ", "-"),
			Source:      m.skill.Scope,
		}
	}
	return items
}

// skillMatchScore 返回技能与 query（已转小写）的匹配档位，档位越小越靠前；不匹配时返回 false。
func skillMatchScore(sk agentconf.Skill, name, q string) (int, bool) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasPrefix(lower, q):
		return 0, true
	case strings.Contains(lower, q):
		return 1, true
	case strings.Contains(strings.ToLower(sk.Path), q):
		return 2, true
	case strings.Contains(strings.ToLower(sk.Description), q):
		return 3, true
	}
	return 0, false
}

// completionThreadUnavailableLocked 判断会话引用项是否已失效：会话已从 s.threads 里消失时返回原因。
// 调用方需持有 s.mu；非会话项（ThreadID 为空）永远可用。
func completionThreadUnavailableLocked(s *chatState, item completionItem) string {
	if item.ThreadID == "" {
		return ""
	}
	for i := range s.threads {
		if s.threads[i].ID == item.ThreadID {
			return ""
		}
	}
	return locale.T("cmpCompleteChatMissing")
}

// completionThreadUnavailable 是渲染路径用的版本：自行加锁。
func completionThreadUnavailable(s *chatState, item completionItem) string {
	if item.ThreadID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return completionThreadUnavailableLocked(s, item)
}

// completionUnusableReasonLocked 判断候选项是否不可选中：分组标题或已失效的会话引用不可选中。
// 调用方需持有 s.mu。
func (s *chatState) completionUnusableReasonLocked(item completionItem) string {
	if item.Header {
		return "header"
	}
	return completionThreadUnavailableLocked(s, item)
}

// ensureSelectableCompletionLocked 当当前选中项越界或不可选中（如落在分组标题上）时，
// 顺移到第一个可用项；全部不可用时置为 -1。调用方需持有 s.mu。
func (s *chatState) ensureSelectableCompletionLocked() {
	n := len(s.completionItems)
	if n == 0 {
		return
	}
	if s.completionSelected >= 0 && s.completionSelected < n && s.completionUnusableReasonLocked(s.completionItems[s.completionSelected]) == "" {
		return
	}
	reasons := make([]string, n)
	for i, it := range s.completionItems {
		reasons[i] = s.completionUnusableReasonLocked(it)
	}
	if next := nextUsableCompletionIndex(reasons, -1); next >= 0 {
		s.completionSelected = next
		s.completionScrollSelection = true
	} else {
		s.completionSelected = -1
	}
}

// selectAdjacentCompletion 沿 step 方向（+1 向下、-1 向上）循环移动选中项，跳过分组标题与失效的会话引用；
// 没有可用项时置为 -1。调用方需持有 s.mu。
func (s *chatState) selectAdjacentCompletion(step int) {
	n := len(s.completionItems)
	if n == 0 {
		return
	}
	start := s.completionSelected
	if start < 0 || start >= n {
		start = 0
	}
	for i := 1; i <= n; i++ {
		idx := ((start+step*i)%n + n) % n
		if s.completionUnusableReasonLocked(s.completionItems[idx]) == "" {
			s.completionSelected = idx
			s.completionScrollSelection = true
			return
		}
	}
	s.completionSelected = -1
}

// nextUsableCompletionIndex 从 from 的下一项开始循环查找可用项（reasons 中为空串），找不到返回 -1。
// 先向下找，绕回开头后继续找。
func nextUsableCompletionIndex(reasons []string, from int) int {
	n := len(reasons)
	if n == 0 {
		return -1
	}
	for i := 1; i <= n; i++ {
		idx := ((from+i)%n + n) % n
		if reasons[idx] == "" {
			return idx
		}
	}
	return -1
}

// caretByteOffset 把 rune 下标转为字符串的字节下标；负数或越界时夹到文末。
func caretByteOffset(s string, caretRune int) int {
	if caretRune < 0 {
		return len(s)
	}
	i := 0
	for byteOff := range s {
		if i == caretRune {
			return byteOff
		}
		i++
	}
	return len(s)
}

// draftRangeHasTagLocked 判断草稿字节区间是否落在已确认的引用 Tag 片段内，避免方向键经过已插入胶囊时误重弹补全。
// 调用方需持有 s.mu。
func (s *chatState) draftRangeHasTagLocked(startByte, endByte int) bool {
	if startByte >= endByte || s.draftText.String() != s.draft {
		return false
	}
	startRune := utf8.RuneCountInString(s.draft[:startByte])
	endRune := utf8.RuneCountInString(s.draft[:endByte])
	for at, run := range s.draftText.Runs(0, s.draftText.Len()) {
		if run.Attributes.Tag == "" {
			continue
		}
		runEnd := at + utf8.RuneCountInString(run.Text)
		if startRune < runEnd && endRune > at {
			return true
		}
	}
	return false
}

// updateCompletion 在每帧渲染输入框后，根据最新 draft 与光标位置更新补全状态。
func (s *chatState) updateCompletion(threadID string) {
	s.mu.Lock()
	draft := s.draft
	dismissedFor := s.completionDismissedFor
	caretByte := caretByteOffset(draft, s.completionCaret)
	atEnd := caretByte == len(draft)
	kind, start, query := detectCompletion(draft[:caretByte])
	if s.isComposing || s.completionSuspended {
		kind = completionNone
	} else if kind == completionSlash {
		if !atEnd || s.draftRangeHasTagLocked(start, caretByte) {
			kind = completionNone
		}
	} else if kind == completionMention || kind == completionSkill {
		if !atEnd {
			nextRune, _ := utf8.DecodeRuneInString(draft[caretByte:])
			if !unicode.IsSpace(nextRune) {
				kind = completionNone
			}
		}
		if kind != completionNone && s.draftRangeHasTagLocked(start, caretByte) {
			kind = completionNone
		}
	}
	if kind == completionNone || (dismissedFor != "" && dismissedFor == draft[start:caretByte] && s.completionStart == start && s.completionThreadID == threadID) {
		wasOpen := s.completionKind != completionNone
		s.completionKind = completionNone
		s.completionItems = nil
		s.completionLoading = false
		s.completionLoaded = false
		s.completionSkillScope = ""
		s.completionSkillDraftScope = ""
		s.resetArtifactGridLocked()
		s.resetMentionStateLocked()
		s.mentionSeq++
		if kind == completionNone && !s.isComposing {
			s.completionDismissedFor = ""
		}
		s.mu.Unlock()
		if wasOpen {
			s.invalidate()
		}
		return
	}

	prevKind := s.completionKind
	if kind == completionMention {
		s.completionSkillScope = ""
		s.completionSkillDraftScope = ""
		s.resetArtifactGridLocked()
		changed := s.updateMentionCompletionLocked(threadID, query, start, prevKind)
		s.mu.Unlock()
		if changed {
			s.invalidate()
		}
		return
	}

	s.resetMentionStateLocked()
	changed := prevKind != kind || s.completionQuery != query || s.completionThreadID != threadID
	if changed {
		s.completionItems = nil
		s.completionSelected = 0
		s.completionScrollSelection = true
		s.completionLoading = false
		s.completionLoaded = false
		s.resetArtifactGridLocked()
		s.mentionSeq++
		noteCompletionLevel(kind, query)
	} else if kind == completionSlash && s.completionArtifactGrid {
		// 停留在二级交付物类型网格时，保持当前网格状态与候选不变。
		s.mu.Unlock()
		return
	}
	effective := query
	if kind == completionSkill {
		scope, rest := skillScopeFromQuery(query)
		if scope != "" {
			effective = rest
		}
		if prevKind != completionSkill {
			s.completionSkillScope = ""
			s.completionSkillDraftScope = ""
		}
		if scope != s.completionSkillDraftScope {
			s.completionSkillScope = scope
			s.completionSkillDraftScope = scope
		}
	} else {
		s.completionSkillScope = ""
		s.completionSkillDraftScope = ""
	}
	s.completionDismissedFor = ""
	s.completionKind = kind
	s.completionStart = start
	s.completionQuery = query
	s.completionThreadID = threadID

	if kind == completionSlash {
		if cmds, cached := s.commandsCache[threadID]; cached {
			if changed || !s.completionLoaded {
				s.completionItems = slashCompletionItems(cmds, query)
				s.completionLoaded = true
				s.ensureSelectableCompletionLocked()
			}
			s.mu.Unlock()
			if changed {
				s.invalidate()
			}
			return
		}
	}

	// 技能候选来自磁盘扫描（带 60 秒缓存），不走后端请求；未就绪时面板显示 loading 行。
	if kind == completionSkill {
		skills, ready := s.skillsForProject(s.projectPathForThreadLocked(threadID))
		if changed || !s.completionLoaded || s.completionItems == nil || !ready {
			if ready {
				s.completionItems = skillCompletionItems(filterSkillsByScope(skills, s.completionSkillScope), effective)
				s.ensureSelectableCompletionLocked()
			} else {
				s.completionItems = nil
			}
		}
		s.completionLoading = !ready
		s.completionLoaded = ready
		s.mu.Unlock()
		if changed {
			s.invalidate()
		}
		return
	}

	if s.completionLoading || s.completionLoaded {
		s.mu.Unlock()
		return
	}
	s.completionLoading = true
	seq := s.mentionSeq
	s.mu.Unlock()

	go func() {
		cmds, err := s.client.Commands(context.Background(), threadID)
		items := slashCompletionItems(cmds, query)
		s.mu.Lock()
		if s.mentionSeq == seq && s.completionThreadID == threadID && s.completionKind == kind && s.completionQuery == query {
			s.completionLoading = false
			s.completionLoaded = true
			if err == nil {
				s.commandsCache[threadID] = cmds
				s.completionItems = items
				s.ensureSelectableCompletionLocked()
			} else {
				s.toastMessage = locale.T("cmpCompleteLoadFailed", "err", err.Error())
			}
		}
		s.mu.Unlock()
		s.invalidate()
	}()
}

// projectIDForThreadLocked 返回指定会话所属的项目 ID，调用方需持有 s.mu；会话不存在时返回空字符串。
func (s *chatState) projectIDForThreadLocked(threadID string) string {
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			return s.threads[i].ProjectID
		}
	}
	return ""
}

// syncDraftTags 将普通编辑同步到富文本模型，保留未被修改的文件 Tag。
// TextArea 保留原生组字和按键路径，Tag 通过 TextRanges 呈现。
func (s *chatState) syncDraftTags() {
	old, next := []rune(s.draftText.String()), []rune(s.draft)
	start := 0
	for start < len(old) && start < len(next) && old[start] == next[start] {
		start++
	}
	if start == len(old) && start == len(next) {
		return
	}
	a, b := len(old), len(next)
	for a > start && b > start && old[a-1] == next[b-1] {
		a--
		b--
	}
	for at, run := range s.draftText.Runs(0, s.draftText.Len()) {
		end := at + utf8.RuneCountInString(run.Text)
		if run.Attributes.Tag != "" && start < end && a > at {
			s.draftText = s.draftText.Format(at, end, func(attrs *richtext.Attributes) { attrs.Tag = "" })
		}
	}
	s.draftText = s.draftText.Replace(start, a, richtext.NewText(string(next[start:b])))
}

// deleteTagRunAt 在光标处删除整段引用片段：Backspace 命中 start < caret <= end，Delete 命中 start <= caret < end。
func (s *chatState) deleteTagRunAt(caret int, forward bool) (draft string, newCaret int, ok bool) {
	s.syncDraftTags()
	for start, run := range s.draftText.Runs(0, s.draftText.Len()) {
		if run.Attributes.Tag == "" {
			continue
		}
		end := start + utf8.RuneCountInString(run.Text)
		hit := start < caret && caret <= end
		if forward {
			hit = start <= caret && caret < end
		}
		if !hit {
			continue
		}
		s.draftText = s.draftText.Replace(start, end, richtext.NewText(""))
		s.draft = s.draftText.String()
		return s.draft, start, true
	}
	return "", 0, false
}

func (s *chatState) mentionRanges(color style.Color) []ui.TextRange {
	var ranges []ui.TextRange
	for start, run := range s.draftText.Runs(0, s.draftText.Len()) {
		if run.Attributes.Tag != "" {
			ranges = append(ranges, ui.TextRange{Start: start, End: start + utf8.RuneCountInString(run.Text), Color: color, Weight: 600})
		}
	}
	return ranges
}

// confirmCompletion 把选中项写进草稿并关闭补全面板。
func (s *chatState) confirmCompletion(item completionItem) string {
	if item.Tag == "" && s.completionKind == completionSlash && !s.completionArtifactGrid && isOpenArtifactCommandItem(item) {
		s.enterArtifactGridLocked()
		return s.draft
	}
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
	if s.completionKind == completionMention && item.ThreadID != "" {
		// 会话引用改成独立胶囊：不再把长标题插进正文，只把触发用的 "@查询" 从草稿里去掉。
		s.addDraftThreadMention(item.ThreadID, item.Label)
		s.draftText = s.draftText.Replace(start, end, richtext.NewText(""))
		s.draft = s.draftText.String()
		s.completionKind = completionNone
		s.completionItems = nil
		s.completionDismissedFor = ""
		s.resetArtifactGridLocked()
		s.resetMentionStateLocked()
		s.mentionSeq++
		s.completionCaretTarget = start
		if s.completionCaret >= 0 {
			s.completionCaret = start
		}
		s.completionCaretToEnd = true
		return s.draft
	}
	insert := richtext.NewText(item.Insert)
	tag := item.Tag
	if tag == "" && (s.completionKind == completionMention || s.completionKind == completionSkill) {
		tag = strings.TrimPrefix(strings.TrimPrefix(item.Insert, "@"), "$")
	}
	if tag != "" {
		insert = insert.Format(0, insert.Len(), func(a *richtext.Attributes) {
			a.Tag = tag
		})
	}
	inserted := insert
	caretByte := caretByteOffset(s.draft, end)
	followedBySpace := false
	if caretByte < len(s.draft) {
		nextRune, _ := utf8.DecodeRuneInString(s.draft[caretByte:])
		followedBySpace = unicode.IsSpace(nextRune)
	}
	if !followedBySpace {
		inserted = inserted.Append(" ", richtext.Attributes{})
	}
	s.draftText = s.draftText.Replace(start, end, inserted)
	s.draft = s.draftText.String()
	s.completionKind = completionNone
	s.completionItems = nil
	if followedBySpace {
		s.completionDismissedFor = item.Insert
	} else {
		s.completionDismissedFor = ""
	}
	s.completionSkillScope = ""
	s.completionSkillDraftScope = ""
	s.resetArtifactGridLocked()
	s.resetMentionStateLocked()
	s.mentionSeq++
	target := start + inserted.Len()
	s.completionCaretTarget = target
	if s.completionCaret >= 0 {
		s.completionCaret = target
	}
	s.completionCaretToEnd = true
	return s.draft
}

// addDraftThreadMention 把会话加进草稿的引用胶囊；同一会话只保留一颗，标题以最新一次补全为准。
// 调用方需持有 s.mu（补全确认路径已加锁）。
func (s *chatState) addDraftThreadMention(threadID, title string) {
	if threadID == "" {
		return
	}
	for i := range s.draftThreadMentions {
		if s.draftThreadMentions[i].ThreadID == threadID {
			s.draftThreadMentions[i].Title = title
			return
		}
	}
	s.draftThreadMentions = append(s.draftThreadMentions, ThreadMention{ThreadID: threadID, Title: title})
}

// removeDraftThreadMention 移除指定会话的引用胶囊（点击胶囊上的 ✕）。
func (s *chatState) removeDraftThreadMention(threadID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.draftThreadMentions {
		if s.draftThreadMentions[i].ThreadID == threadID {
			s.draftThreadMentions = append(s.draftThreadMentions[:i], s.draftThreadMentions[i+1:]...)
			break
		}
	}
	s.invalidate()
}

// removeLastDraftThreadMention 删除最后一颗引用胶囊（光标在起始处按 Backspace），返回是否删掉了胶囊。
func (s *chatState) removeLastDraftThreadMention() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.draftThreadMentions)
	if n == 0 {
		return false
	}
	s.draftThreadMentions = s.draftThreadMentions[:n-1]
	s.invalidate()
	return true
}

// expandDraftThreadMentions 把引用胶囊展开为发送文本。
// 胶囊不在正文里，所以先把缺失的引用还原成 "@标题" 追加到正文末尾（正文里已经写了同一个
// 触发词的则不再重复追加），再交给 expandThreadMentions 生成链接与上下文块。
func expandDraftThreadMentions(text string, mentions []ThreadMention, titleOf func(id string) string, history func(id string) ([]Message, error)) string {
	if len(mentions) == 0 {
		return text
	}
	keys := make(map[string]string, len(mentions))
	tokens := make([]string, 0, len(mentions))
	for _, m := range mentions {
		if m.ThreadID == "" {
			continue
		}
		title := m.Title
		if title == "" {
			title = locale.T("cmpUntitledChat")
		}
		key := "@" + strings.Map(mentionTitleRune, title)
		if _, seen := keys[key]; seen {
			// 同名会话只能落成一个触发词，保留先出现的那个。
			continue
		}
		keys[key] = m.ThreadID
		if !strings.Contains(text, key) {
			tokens = append(tokens, key)
		}
	}
	if len(keys) == 0 {
		return text
	}
	expanded := text
	if len(tokens) > 0 {
		expanded = strings.TrimRight(text, " \t\n")
		if expanded != "" {
			expanded += " "
		}
		expanded += strings.Join(tokens, " ")
	}
	return expandThreadMentions(expanded, keys, titleOf, history)
}

func (s *chatState) handleCompletionKey(key ui.Key, mods ui.Modifiers) (newText string, handled bool) {
	// MyGo 的文本编辑器先于窗口快捷键处理方向键，需在现有输入入口转交导航。
	if mods == ui.Cmd|ui.Alt && (key == ui.KeyUp || key == ui.KeyDown) {
		s.mu.Lock()
		composing := s.isComposing
		s.mu.Unlock()
		if !composing {
			offset := 1
			if key == ui.KeyUp {
				offset = -1
			}
			return "", s.selectAdjacentThread(offset)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.isComposing || s.completionSuspended {
		return "", false
	}

	if s.completionKind == completionNone {
		return "", false
	}

	n := len(s.completionItems)
	if key == ui.KeyEscape && mods == 0 {
		caretByte := caretByteOffset(s.draft, s.completionCaret)
		if s.completionStart >= 0 && s.completionStart <= caretByte && caretByte <= len(s.draft) {
			s.completionDismissedFor = s.draft[s.completionStart:caretByte]
		}
		s.completionKind = completionNone
		s.completionItems = nil
		s.completionSkillScope = ""
		s.completionSkillDraftScope = ""
		s.resetArtifactGridLocked()
		s.resetMentionStateLocked()
		s.mentionSeq++
		return "", true
	}
	if s.completionKind == completionSlash && s.completionArtifactGrid {
		switch {
		case key == ui.KeyLeft && mods == 0:
			if s.artifactRecentSelected < 0 {
				s.moveArtifactGridLocked(-1, 0)
			}
			return "", true
		case key == ui.KeyRight && mods == 0:
			if s.artifactRecentSelected < 0 {
				s.moveArtifactGridLocked(1, 0)
			}
			return "", true
		case key == ui.KeyUp && mods == 0:
			s.moveArtifactSelectionLocked(0, -1)
			return "", true
		case key == ui.KeyDown && mods == 0:
			s.moveArtifactSelectionLocked(0, 1)
			return "", true
		case key == ui.KeyBackspace && mods == 0:
			s.exitArtifactGridLocked()
			return "", true
		case key == ui.KeyEnter && mods == 0:
			if s.artifactRecentSelected >= 0 && s.artifactRecentSelected < len(s.artifactRecent) {
				art := s.artifactRecent[s.artifactRecentSelected]
				tid := s.completionThreadID
				if tid == "" {
					tid = s.selectedThreadID
				}
				s.clearDraftAndCompletionLocked()
				s.openRecentArtifact(tid, art.ID)
				return "", true
			}
			return s.confirmArtifactGridLocked(), true
		case key == ui.KeyTab && mods == 0:
			return "", true
		}
		return "", false
	}
	if (s.completionKind == completionSkill || s.completionKind == completionMention) && mods == 0 && (key == ui.KeyLeft || key == ui.KeyRight) {
		step := 1
		if key == ui.KeyLeft {
			step = -1
		}
		if s.completionKind == completionSkill {
			s.cycleSkillScopeLocked(step)
		} else {
			s.cycleMentionTabLocked(step)
		}
		return "", true
	}
	if s.completionKind == completionMention && mods == 0 && key == ui.KeyBackspace && s.completionQuery == "" && s.mentionDir != "" {
		s.enterMentionDirLocked(parentDirClean(s.mentionDir), "back")
		return "", true
	}
	if n == 0 {
		return "", false
	}

	switch {
	case key == ui.KeyUp && mods == 0:
		// 跳过分组标题与失效的会话引用；全部不可选则保持在原地。
		s.selectAdjacentCompletion(-1)
		if s.completionKind == completionMention {
			s.ensureMentionSelectionPreviewLocked()
		}
		return "", true

	case key == ui.KeyDown && mods == 0:
		s.selectAdjacentCompletion(1)
		if s.completionKind == completionMention {
			s.ensureMentionSelectionPreviewLocked()
		}
		return "", true

	case key == ui.KeyTab && mods == 0:
		// Tab 只把选中项补进草稿，不执行；'@' 下目录与文件一样直接插入完整路径并关闭菜单。
		item, ok := s.selectedUsableCompletionItemLocked()
		if !ok {
			// 分组标题或失效的会话引用不插入，按键已消费。
			return "", true
		}
		if s.completionKind == completionSlash && isOpenArtifactCommandItem(item) {
			s.enterArtifactGridLocked()
			return "", true
		}
		return s.confirmCompletion(item), true

	case key == ui.KeyEnter && mods == 0:
		item, ok := s.selectedUsableCompletionItemLocked()
		if !ok {
			return "", true
		}
		kind := s.completionKind
		if kind == completionMention && item.IsDir {
			return s.enterMentionDirLocked(item.Path, "enter"), true
		}
		if kind == completionSlash && isOpenArtifactCommandItem(item) {
			s.enterArtifactGridLocked()
			return "", true
		}
		tid := s.completionThreadID
		newDraft := s.confirmCompletion(item)
		if kind == completionSlash && isNoArgLocalSlashCommand(item.Insert) {
			s.mu.Unlock()
			s.runLocalSlashCommand(tid, item.Insert)
			s.mu.Lock()
			return "", true
		}
		return newDraft, true
	}

	return "", false
}

// selectedUsableCompletionItemLocked 在 Tab/Enter 确认前解析当前选中项：
// 越界或落在分组标题上时顺移到首个可用项；落在失效会话引用上时保持原位并返回 false。调用方需持有 s.mu。
func (s *chatState) selectedUsableCompletionItemLocked() (completionItem, bool) {
	n := len(s.completionItems)
	if s.completionSelected < 0 || s.completionSelected >= n || s.completionItems[s.completionSelected].Header {
		s.ensureSelectableCompletionLocked()
		s.completionScrollSelection = true
	}
	if s.completionSelected < 0 || s.completionSelected >= n {
		return completionItem{}, false
	}
	item := s.completionItems[s.completionSelected]
	if s.completionUnusableReasonLocked(item) != "" {
		return completionItem{}, false
	}
	return item, true
}

var skillScopeOrder = []string{"", "project", "global", "external"}

// cycleSkillScopeLocked 在 '$' 补全打开时按 ←/→ 循环切换技能来源分段。
// 调用方需持有 s.mu。
func (s *chatState) cycleSkillScopeLocked(step int) {
	cur := 0
	for i, v := range skillScopeOrder {
		if v == s.completionSkillScope {
			cur = i
			break
		}
	}
	next := ((cur+step)%len(skillScopeOrder) + len(skillScopeOrder)) % len(skillScopeOrder)
	s.setSkillScopeLocked(skillScopeOrder[next])
}

// setSkillScopeLocked 设置 '$' 技能来源分段并立刻刷新候选列表。
// 调用方需持有 s.mu。
func (s *chatState) setSkillScopeLocked(scope string) {
	s.completionSkillScope = scope
	s.completionSelected = 0
	s.completionScrollSelection = true
	s.refreshSkillCompletionItemsLocked()
}

// refreshSkillCompletionItemsLocked 根据当前 completionQuery 与 completionSkillScope 重建技能候选。
// 调用方需持有 s.mu。
func (s *chatState) refreshSkillCompletionItemsLocked() {
	if s.completionKind != completionSkill {
		return
	}
	scope, rest := skillScopeFromQuery(s.completionQuery)
	effective := s.completionQuery
	if scope != "" {
		effective = rest
	}
	skills, ready := s.skillsForProject(s.projectPathForThreadLocked(s.completionThreadID))
	if ready {
		s.completionItems = skillCompletionItems(filterSkillsByScope(skills, s.completionSkillScope), effective)
		s.ensureSelectableCompletionLocked()
	} else {
		s.completionItems = nil
	}
	s.completionLoading = !ready
	s.completionLoaded = ready
}

// isNoArgLocalSlashCommand 判断是否为无参数本地命令。
func isNoArgLocalSlashCommand(insert string) bool {
	cmd := strings.TrimSpace(insert)
	switch cmd {
	case "/mode", "/model", "/effort", "/fast", "/pair", "/clear", "/copy", "/forward":
		return true
	default:
		return false
	}
}

// runLocalSlashCommand 尝试拦截并本地执行斜杠命令。
// 草稿去掉首尾空白后，若第一个 token 是 /mode、/model、/effort、/fast、/pair、/export、/clear、/copy 之一，
// 就在本地执行对应操作、清空草稿并返回 true；未匹配则返回 false，plan、compact 和 provider 命令仍作为文本发给后端。
func (s *chatState) runLocalSlashCommand(threadID, draft string) bool {
	if s == nil {
		return false
	}
	trimmed := strings.TrimSpace(draft)
	if !strings.HasPrefix(trimmed, "/") {
		return false
	}
	fields := strings.Fields(trimmed)
	if len(fields) == 0 {
		return false
	}
	cmd := fields[0]

	switch cmd {
	case "/mode":
		s.mu.Lock()
		if s.selectedThreadID == "" && threadID != "" {
			s.selectedThreadID = threadID
		}
		s.mu.Unlock()
		s.toggleInteractionMode()
		s.clearDraftAndCompletion()
		return true

	case "/model":
		s.mu.Lock()
		tid := threadID
		if tid == "" {
			tid = s.selectedThreadID
		}
		s.mu.Unlock()
		composerModelPickerState.Tab = "lead"
		if tid != "" {
			composerModelPickerState.setListOpen(tid, ModelPickerSideLead, true)
			ensureProviderQuotaLoaded(s)
		}
		composerModelPickerState.MenuOpen = true
		s.clearDraftAndCompletion()
		return true

	case "/effort":
		s.mu.Lock()
		tid := threadID
		if tid == "" {
			tid = s.selectedThreadID
		}
		s.mu.Unlock()
		composerModelPickerState.Tab = "lead"
		if tid != "" {
			composerModelPickerState.setListOpen(tid, ModelPickerSideLead, false)
			composerModelPickerState.setListOpen(tid, ModelPickerSideBees, false)
		}
		composerModelPickerState.MenuOpen = true
		s.clearDraftAndCompletion()
		return true

	case "/fast":
		s.mu.Lock()
		tid := threadID
		if tid == "" {
			tid = s.selectedThreadID
		}
		var targetThread *Thread
		for i := range s.threads {
			if s.threads[i].ID == tid {
				targetThread = &s.threads[i]
				break
			}
		}
		provider := ""
		model := ""
		if targetThread != nil {
			provider = targetThread.Provider
			model = targetThread.Model
		}
		if provider == "" {
			provider = s.newThreadProvider
		}
		if provider == "" && len(s.providers) > 0 {
			provider = s.providers[0].ID
		}
		if provider == "" {
			provider = "claude"
		}
		pin := modelPreferencePin(provider, model)
		// 记忆值与模型胶囊一致：主导 provider/模型 + 当前强度 + 翻转后的快速模式。
		effort := ""
		if targetThread != nil {
			effort = targetThread.Effort
		}
		s.mu.Unlock()

		// 一次 /fast 恰好翻转一次：toggleModelFastModeNow 在锁内同步改缓存并登记落盘，
		// 返回值就是最终生效的快速模式，写入记忆的 Fast 与它一致。
		fast := s.toggleModelFastModeNow(pin)
		// 用户主动翻转主导侧快速模式：只在这一刻写入“上次使用”。
		if provider != "" && model != "" {
			s.rememberModelSelectionForThread(tid, ModelSelection{Provider: provider, Model: model, Effort: effort, Fast: fast})
		}
		s.clearDraftAndCompletion()
		return true

	case "/pair":
		composerModelPickerState.Tab = "bees"
		s.setSwarmEnabled(true)
		composerModelPickerState.MenuOpen = true
		s.clearDraftAndCompletion()
		return true

	case "/export":
		// 导出当前会话为 Markdown/JSON（见 thread_export.go:exportThread）
		s.clearDraftAndCompletion()
		s.exportThread(threadID)
		return true

	case "/copy":
		// 复制当前会话的预算版 Markdown；写剪贴板需要 Context，交给下一帧渲染落地
		// （见 composer_complete.go:renderCompletionMenu 与 thread_export.go:copyThreadMarkdown）。
		tid := threadID
		if tid == "" {
			s.mu.Lock()
			tid = s.selectedThreadID
			s.mu.Unlock()
		}
		s.clearDraftAndCompletion()
		requestCopyThreadMarkdown(tid)
		return true

	case "/forward":
		s.clearDraftAndCompletion()
		s.forwardThreadByID(threadID)
		return true

	case "/clear":
		tid := threadID
		if tid == "" {
			s.mu.Lock()
			tid = s.selectedThreadID
			s.mu.Unlock()
		}
		if stewardSelected(s, tid) {
			s.resetStewardThread()
		} else {
			s.createNewThread()
		}
		s.clearDraftAndCompletion()
		return true

	default:
		return false
	}
}

// clearDraftAndCompletionLocked 清空输入框草稿、引用胶囊及当前补全浮层；调用方需持有 s.mu。
func (s *chatState) clearDraftAndCompletionLocked() {
	s.draft = ""
	s.draftText = richtext.NewText("")
	s.draftThreadMentions = nil
	s.completionKind = completionNone
	s.completionItems = nil
	s.completionDismissedFor = ""
	s.completionCaretTarget = -1
	s.completionSkillScope = ""
	s.completionSkillDraftScope = ""
	s.resetArtifactGridLocked()
	s.resetMentionStateLocked()
	s.mentionSeq++
}

// clearDraftAndCompletion 清空输入框草稿、引用胶囊及当前补全浮层。
func (s *chatState) clearDraftAndCompletion() {
	s.mu.Lock()
	s.clearDraftAndCompletionLocked()
	s.mu.Unlock()
	s.invalidate()
}

const composerCompleteWidth = 460

// composerCompleteMaxRows 是面板可见行数上限，超出的候选在面板内部滚动。
const composerCompleteMaxRows = 9

// composerCompleteRowH 是单行高度估值（行高 27 + 行距 2），用于面板高度动画。
const composerCompleteRowH = 29

// composerCompleteEmptyH 是空态行高：没有候选时面板保留，只换成一句说明。
const composerCompleteEmptyH = 44

// composerCompleteFooterH 是键位页脚行高，不含顶部 1pt 分隔线。
const composerCompleteFooterH = 24

// composerCompleteHeadH 是 '$' 分段标签顶栏高度估值（ControlSM + 上下内距 + 分隔线）。
const composerCompleteHeadH = ControlSM + Space2 + Space1 + Hairline

// composerCompletePreviewH 是底部选中项预览条高度估值（单行文字 + 上下内距 + 分隔线）。
const composerCompletePreviewH = ControlMD + Hairline

// completionEmptyLabel 按补全类型返回空态文案：文件、会话、技能、指令各一句。
func completionEmptyLabel(kind completionKind, scope string) string {
	switch kind {
	case completionSkill:
		return locale.T("cmpCompleteNoSkillMatch")
	case completionMention:
		if scope == "thread" {
			return locale.T("cmpCompleteNoChatMatch")
		}
		return locale.T("cmpCompleteNoFileMatch")
	default:
		return locale.T("cmpCompleteNoCmdMatch")
	}
}

// completionItemIcon 返回叶子候选左侧的矢量图标：文件、会话、指令、技能各用一个。
func completionItemIcon(kind completionKind, item completionItem) *ui.SVG {
	switch {
	case item.Icon == "sparkles":
		return IconSparkles()
	case kind == completionSkill:
		return IconSparkles()
	case kind == completionSlash:
		return IconTerminal()
	case item.ThreadID != "" || item.Icon == "thread":
		return IconMessageSquarePlus()
	default:
		return IconFile()
	}
}

// completionSourceLabel 把技能 Scope 映射成来源胶囊文案；未知来源返回空串，不画胶囊。
func completionSourceLabel(scope string) string {
	switch strings.ToLower(strings.TrimSpace(scope)) {
	case "project":
		return locale.T("cmpScopeProject")
	case "global":
		return locale.T("cmpScopeGlobal")
	case "external":
		return locale.T("cmpScopeExternal")
	case "builtin", "internal", "system":
		return locale.T("cmpScopeBuiltin")
	}
	return ""
}

// renderCompletionFooterHint 渲染页脚的一组键帽加说明文字，整组带无障碍标签便于测试与读屏。
func renderCompletionFooterHint(key, kbd, label string) {
	ui.Row().Key(key).Style(ui.Style{Gap: Space1, Align: style.Center}).Label(kbd + " " + label).Children(func() {
		Kbd(key+"-kbd", kbd)
		ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
	})
}

// renderCompletionFooter 渲染面板底部键位页脚：24pt 高，顶部 1pt 分隔线。
func renderCompletionFooter(kind completionKind, artifactGrid bool) {
	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Column().Key("composer-complete-footer").Style(ui.Style{Width: style.Fill}).Children(func() {
		ui.Box().Key("composer-complete-footer-divider").Style(ui.Style{Width: style.Fill, Height: style.Px(Hairline), Background: ThemeBorder()})
		gap := Space4
		if kind == completionMention || artifactGrid {
			gap = Space3
		}
		ui.Row().Key("composer-complete-footer-row").
			Style(ui.Style{Width: style.Fill, Height: style.Px(
				composerCompleteFooterH), Padding: style.Pad(

				0, Space3), Align: style.Center, Gap: gap}).
			Children(func() {
				if artifactGrid {
					renderCompletionFooterHint("composer-complete-footer-nav", "↑↓←→", locale.T("cmpFooterSelect"))
					renderCompletionFooterHint("composer-complete-footer-enter", "↵", locale.T("commonConfirm"))
					renderCompletionFooterHint("composer-complete-footer-back", "⌫", locale.T("cmpBack"))
					renderCompletionFooterHint("composer-complete-footer-esc", "esc", locale.T("commonClose"))
					return
				}
				renderCompletionFooterHint("composer-complete-footer-nav", "↑↓", locale.T("cmpFooterSelect"))
				switch kind {
				case completionMention:
					renderCompletionFooterHint("composer-complete-footer-scope", "←→", locale.T("cmpFooterCategory"))
					renderCompletionFooterHint("composer-complete-footer-tab", "Tab", locale.T("cmpFooterInsert"))
					renderCompletionFooterHint("composer-complete-footer-enter", "↵", locale.T("cmpFooterOpenConfirm"))
					renderCompletionFooterHint("composer-complete-footer-back", "⌫", locale.T("cmpFooterParent"))
				case completionSkill:
					renderCompletionFooterHint("composer-complete-footer-scope", "←→", locale.T("cmpFooterCategory"))
					renderCompletionFooterHint("composer-complete-footer-tab", "Tab", locale.T("cmpFooterComplete"))
					renderCompletionFooterHint("composer-complete-footer-enter", "↵", locale.T("commonConfirm"))
				default:
					renderCompletionFooterHint("composer-complete-footer-tab", "Tab", locale.T("cmpFooterComplete"))
					renderCompletionFooterHint("composer-complete-footer-enter", "↵", locale.T("commonConfirm"))
				}
				renderCompletionFooterHint("composer-complete-footer-esc", "esc", locale.T("commonClose"))
			})
	})
}

// completionLevel 记录上一次的补全层级（触发符类型）与它的切换序号。
// 仅在渲染线程读写。
var completionLevel = struct {
	sync.Mutex
	key string
	run uint64
}{}

// noteCompletionLevel 在补全类型变化时递增序号，让面板做一次横向滑入；
// 同类型内继续输入或切换页签不重播整板滑入。
func noteCompletionLevel(kind completionKind, _ string) {
	noteCompletionSubLevel(kind, "")
}

// noteCompletionSubLevel 在补全主层级或子层级（如二级交付物网格）变化时递增序号。
func noteCompletionSubLevel(kind completionKind, sub string) {
	key := fmt.Sprintf("%d:%s", kind, sub)
	completionLevel.Lock()
	if completionLevel.key != key {
		completionLevel.key = key
		completionLevel.run++
	}
	completionLevel.Unlock()
}

// resetCompletionLevelKey 在面板完全关闭后重置层级记录，不递增序号以避免关闭期间重播滑入。
func resetCompletionLevelKey() {
	completionLevel.Lock()
	completionLevel.key = ""
	completionLevel.Unlock()
}

// completionLevelRun 返回当前层级切换序号。
func completionLevelRun() uint64 {
	completionLevel.Lock()
	defer completionLevel.Unlock()
	return completionLevel.run
}

// copyMarkdownRequest 是一条待执行的「复制会话 Markdown」请求。
// 斜杠命令在输入提交路径里同步执行、拿不到 ui.Context，而写剪贴板需要 Context，
// 所以先记下目标会话，由下一帧渲染补全弹层时（那里持有 c）消费。
type copyMarkdownRequest struct {
	mu   sync.Mutex
	tid  string
	wait bool
}

var pendingCopyMarkdown copyMarkdownRequest

// requestCopyThreadMarkdown 登记一次待执行的「复制会话 Markdown」。
func requestCopyThreadMarkdown(threadID string) {
	pendingCopyMarkdown.mu.Lock()
	pendingCopyMarkdown.tid = threadID
	pendingCopyMarkdown.wait = true
	pendingCopyMarkdown.mu.Unlock()
}

// consumeCopyThreadMarkdown 取走待执行的复制目标，第二个返回值表示是否有待执行请求。
func consumeCopyThreadMarkdown() (string, bool) {
	pendingCopyMarkdown.mu.Lock()
	defer pendingCopyMarkdown.mu.Unlock()
	if !pendingCopyMarkdown.wait {
		return "", false
	}
	tid := pendingCopyMarkdown.tid
	pendingCopyMarkdown.tid = ""
	pendingCopyMarkdown.wait = false
	return tid, true
}

type scopeTabSpec struct {
	ID       string
	Key      string
	LabelKey string
}

var skillScopeTabSpecs = []scopeTabSpec{
	{ID: "", Key: "全部", LabelKey: "cmpScopeAll"},
	{ID: "project", Key: "项目", LabelKey: "cmpScopeProject"},
	{ID: "global", Key: "全局", LabelKey: "cmpScopeGlobal"},
	{ID: "external", Key: "外部", LabelKey: "cmpScopeExternal"},
}

// renderCompletionScopeTabs 渲染补全浮层顶部的分段页签（'$' 与 '@' 共用）。
// 切换时选中指示胶囊沿轨道做 DurFast 横向滑动动效，并遵守减少动效设置。
func renderCompletionScopeTabs(keyPrefix string, tabs []scopeTabSpec, activeID, countText string, ready *bool, onSelect func(id string)) {
	if len(tabs) == 0 {
		return
	}
	activeIdx := 0
	for i, tab := range tabs {
		if tab.ID == activeID {
			activeIdx = i
			break
		}
	}
	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Column().Key(keyPrefix + "-head").Style(ui.Style{Width: style.Fill}).Children(func() {
		ui.Row().Key(keyPrefix + "-head-row").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space1, Space2), Align: style.Center, Gap: Space2}).
			Children(func() {
				track := ui.Row().Key(keyPrefix + "-track").
					Style(ui.Style{Padding: style.Pad(Space0), Gap: Space0, Radius: RadiusSM, Background: ThemeOverlayHover()})
				track.Children(func() {
					indicator := ui.Box().Key(keyPrefix + "-indicator").
						Style(ui.Style{Position: style.Absolute, Top: style.Px(
							Space0), Bottom: style.Px(

							Space0), Radius: RadiusXS})
					tabEls := make([]ui.Element, len(tabs))
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for i, tab := range tabs {
						tabID := tab.ID
						tabLabel := locale.T(tab.LabelKey)
						keySuffix := tab.Key
						if keySuffix == "" {
							keySuffix = tab.ID
						}
						isSel := i == activeIdx
						// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
						btn := ui.ButtonBase().Key(keyPrefix + "-" + keySuffix).
							Label(tabLabel).
							Style(ui.Style{Height: style.Px(ControlSM), Padding: style.Pad(
								0, Space2), Radius: RadiusXS}).
							Transition(motionFeedback()).
							OnClick(func() {
								if onSelect != nil {
									onSelect(tabID)
								}
							})
						color := ThemeSecondaryText()
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if isSel || btn.Hovered() {
							color = ThemePrimaryText()
						}
						btn.Children(func() {
							text := ui.Text(tabLabel).
								Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: color, MaxLines: 1})
							if isSel {
								// TODO(mygo 1.0): .FontWeight is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								text.FontWeight(weightFor(500))
							}
						})
						tabEls[i] = btn
					}
					trackBounds := track.LayoutBounds()
					activeBounds := tabEls[activeIdx].LayoutBounds()
					if trackBounds.W > 0 && activeBounds.W > 0 {
						targetX := float32(math.Round(float64(activeBounds.X - trackBounds.X)))
						targetW := float32(math.Round(float64(activeBounds.W)))
						var x, w float32
						if (ready != nil && !*ready) || reduceMotion() {
							// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
							indicator.Jump("scope-x", targetX)
							indicator.Jump("scope-w", targetW)
							if ready != nil {
								*ready = true
							}
							x, w = targetX, targetW
						} else {
							anim := ui.Animation{Duration: animateDuration(DurFast), Ease: EaseSnap}
							// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
							x = indicator.AnimateTo("scope-x", targetX, anim)
							w = indicator.AnimateTo("scope-w", targetW, anim)
						}
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .Left is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						indicator.Left(x).
							Width(w).
							Background(segmentSelectedBackground())
					} else {
						// TODO(mygo 1.0): .Width is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						indicator.Width(0)
						tabEls[activeIdx].Background(segmentSelectedBackground())
					}
				})
				ui.Spacer()
				ui.Text(countText).
					Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText()})
			})
		ui.Box().Key(keyPrefix + "-divider").Style(ui.Style{Width: style.Fill, Height: style.Px(Hairline), Background: ThemeBorder()})
	})
}

// renderSkillScopeTabs 渲染 '$' 技能补全浮层顶部的来源分段标签：「全部」「项目」「全局」「外部」。
func renderSkillScopeTabs(s *chatState, activeScope string, matchCount int) {
	renderCompletionScopeTabs("composer-skill-scope", skillScopeTabSpecs, activeScope, locale.T("cmpItemsCount", "count", matchCount), &s.composerView.skillScopeIndicatorReady, func(id string) {
		s.mu.Lock()
		if s.completionKind == completionSkill {
			s.setSkillScopeLocked(id)
		}
		s.mu.Unlock()
		s.invalidate()
	})
}

// completionPreviewText 返回当前选中项在底部预览条展示的完整说明；无需预览条时返回空串。
func completionPreviewText(kind completionKind, item completionItem) string {
	if item.Header {
		return ""
	}
	switch kind {
	case completionSkill:
		if desc := strings.TrimSpace(item.Description); desc != "" {
			return desc
		}
		return item.Detail
	case completionSlash:
		parts := make([]string, 0, 3)
		detail := strings.TrimSpace(item.Description)
		if detail == "" {
			detail = strings.TrimSpace(item.Detail)
		}
		if detail != "" {
			parts = append(parts, detail)
		}
		cmdName := strings.TrimPrefix(item.Insert, "/")
		hint := strings.TrimSpace(item.Hint)
		if hint == "" {
			hint = slashCommandArgHint(cmdName)
		}
		if hint != "" {
			parts = append(parts, locale.T("cmpSlashParam", "hint", hint))
		}
		if aliases := slashCommandAliases[cmdName]; len(aliases) > 0 {
			parts = append(parts, locale.T("cmpSlashAliases", "aliases", "/"+strings.Join(aliases, " /")))
		}
		return strings.Join(parts, "  ·  ")
	}
	return ""
}

// completionPreviewHeight 计算底部说明条高度：取所有候选说明的最大高度，以 3 行封顶并保留单行下限。
func completionPreviewHeight(kind completionKind, items []completionItem, width float32) float32 {
	maxW := width - 2*Space3
	var maxTextH float32
	for _, it := range items {
		t := completionPreviewText(kind, it)
		if t == "" {
			continue
		}
		_, h := cachedMeasureText(maxW, ui.Span{Text: t, Size: uiFont(TypeFootnote)})
		if h > maxTextH {
			maxTextH = h
		}
	}
	if maxTextH <= 0 {
		return 0
	}
	_, threeLineH := cachedMeasureText(0, ui.Span{Text: "A\nA\nA", Size: uiFont(TypeFootnote)})
	if threeLineH > 0 && maxTextH > threeLineH {
		maxTextH = threeLineH
	}
	h := maxTextH + 2*Space1 + Hairline
	if h < composerCompletePreviewH {
		return composerCompletePreviewH
	}
	return h
}

// renderCompletionMenu 渲染补全候选列表弹层。
// 关闭时不用框架的 Exit 复制体（兄弟节点会瞬间补位，顶部直接贴到输入框边缘），
// 而是保留最后一次的候选快照，用 AnimateTo 驱动高度、外边距与透明度一起收到 0，卡片随之逐帧上移。
func renderCompletionMenu(s *chatState, card ui.Element) {
	// /copy 的复制请求在这里落地：本函数每帧都被输入框渲染路径调用，持有可用的 Context。
	c := ui.Current()
	if tid, ok := consumeCopyThreadMarkdown(); ok {
		s.copyThreadMarkdown(tid)
	}
	s.mu.Lock()
	loading := s.completionLoading
	loaded := s.completionLoaded
	kind := s.completionKind
	threadID := s.completionThreadID
	skillScope := s.completionSkillScope
	mentionTab := s.mentionTab
	if mentionTab == "" {
		mentionTab = mentionTabAll
	}
	mentionDir := s.mentionDir
	mentionQuery := s.completionQuery
	mentionErr := s.mentionErr
	mentionDirAnim := s.mentionDirAnim
	mentionDirAnimRun := s.mentionDirAnimRun
	mentionRootName := s.projectNameForThreadLocked(threadID)
	// 补全中：有触发字符（kind 非 none），且没有被组合输入（IME）或 esc 挂起。
	completing := kind != completionNone && !s.isComposing && !s.completionSuspended
	artifactGrid := completing && kind == completionSlash && s.completionArtifactGrid
	// 加载完成后即使没有候选也要保留面板：空态本身就是一次搜索结果（技能扫描未就绪时仍显示 loading 行）。
	visible := completing && (artifactGrid || !(len(s.completionItems) == 0 && !loading && !loaded))
	if visible {
		s.composerView.lastCompletionKind = kind
		s.composerView.lastArtifactGrid = artifactGrid
		if artifactGrid {
			s.artifactGridSnap = append(s.artifactGridSnap[:0], s.artifactGridItems...)
			s.artifactRecentSnap = append(s.artifactRecentSnap[:0], s.artifactRecent...)
		} else {
			s.artifactGridSnap = s.artifactGridSnap[:0]
			s.artifactRecentSnap = s.artifactRecentSnap[:0]
		}
		if len(s.completionItems) > 0 {
			s.completionSnap = append(s.completionSnap[:0], s.completionItems...)
		} else {
			// 空结果要清掉上一次的快照，否则面板会继续显示旧候选。
			s.completionSnap = s.completionSnap[:0]
		}
	}
	activeKind := kind
	isArtifactGrid := artifactGrid
	if !visible && s.composerView.lastCompletionKind != completionNone {
		activeKind = s.composerView.lastCompletionKind
		isArtifactGrid = s.composerView.lastArtifactGrid
	}
	// 失效原因与会话快照在同一把锁内生成，保证和插入时看到的会话列一致。
	reasons := make([]string, len(s.completionSnap))
	for i := range s.completionSnap {
		reasons[i] = s.completionUnusableReasonLocked(s.completionSnap[i])
	}
	if visible && !isArtifactGrid && len(reasons) > 0 && (s.completionSelected < 0 || s.completionSelected >= len(reasons) || reasons[s.completionSelected] != "") {
		// 选中项落在分组标题或已失效项上时移到最近的可用项；全部不可用则置为 -1。
		if next := nextUsableCompletionIndex(reasons, s.completionSelected); next >= 0 {
			s.completionSelected = next
			s.completionScrollSelection = true
			if activeKind == completionMention {
				s.ensureMentionSelectionPreviewLocked()
			}
		} else {
			s.completionSelected = -1
		}
	}
	items := append([]completionItem(nil), s.completionSnap...)
	selected := s.completionSelected
	gridItems := append([]artifactGridItem(nil), s.artifactGridSnap...)
	gridSelected := s.artifactGridSelected
	recentItems := append([]openartifact.ArtifactSummary(nil), s.artifactRecentSnap...)
	recentSelected := s.artifactRecentSelected
	scrollSelection := s.completionScrollSelection
	prevPointerOn := s.completionPointerOn
	prevPointerX := s.completionPointerX
	prevPointerY := s.completionPointerY
	draft := s.draft
	s.mu.Unlock()

	target := float32(0)
	if visible {
		target = 1
	}
	// 没在补全、也没有上一帧的候选可收起时，整块浮层都不建：分屏时每个输入框都会往
	// overlay 根上挂一个面板，同 key 会让 mygo 立刻 panic；空态也因此只在补全中显示。
	if !visible && len(items) == 0 && !isArtifactGrid {
		s.mu.Lock()
		s.completionScrollSelection = false
		s.completionPointerOn = false
		s.artifactRecentSnap = nil
		s.mu.Unlock()
		s.composerView.skillScopeIndicatorReady = false
		s.composerView.mentionTabIndicatorReady = false
		s.composerView.lastCompletionKind = completionNone
		s.composerView.lastArtifactGrid = false
		resetCompletionLevelKey()
		return
	}

	isMention := activeKind == completionMention
	width := float32(composerCompleteWidth)
	var fullH float32
	var rows int
	var empty bool
	var showHeader, showPreview, showFooter bool
	var previewText string
	var previewH float32

	if isMention {
		availW := card.LayoutBounds().W
		if availW <= 0 {
			availW, _ = c.Size()
		}
		width = mentionMenuWidth
		if availW > 0 && availW < width {
			width = availW
		}
		fullH = composerCompleteHeadH + ControlMD + Hairline + mentionMenuBodyHeight + composerCompleteFooterH + 3*Hairline
	} else if isArtifactGrid {
		gridRows := (len(gridItems) + 2) / 3
		headH := ControlSM + 2*Space1 + Hairline
		recentH := float32(0)
		if recentCount := min(len(recentItems), artifactRecentLimit); recentCount > 0 {
			recentH = ControlSM + Space1 + float32(recentCount)*RowHeight + float32(recentCount-1)*Space0 + Hairline + 4
		}
		gridBodyH := Space2
		if gridRows > 0 {
			gridBodyH = 2*Space2 + float32(gridRows)*ControlLG + float32(gridRows-1)*Space1
		}
		skipH := RowHeight + Space2
		footerH := composerCompleteFooterH + Hairline
		fullH = headH + recentH + gridBodyH + skipH + footerH + 2*Hairline + 4
	} else {
		// 行高约 27pt、行距 2pt、内边距 4pt×2、边框 1pt×2，略高估即可；行数封顶后由 Scroll 内部滚动。
		rows = len(items)
		if loading {
			rows++
		}
		if rows > composerCompleteMaxRows {
			rows = composerCompleteMaxRows
		}
		contentH := float32(rows) * composerCompleteRowH
		// 空态只在面板可见时渲染；关闭动画里没有候选就直接收起，不闪现文案。
		empty = visible && len(items) == 0 && !loading
		if empty {
			contentH = composerCompleteEmptyH
		}
		showHeader = activeKind == completionSkill
		headH := float32(0)
		if showHeader {
			headH = composerCompleteHeadH
		}
		if !empty && !loading && selected >= 0 && selected < len(items) {
			reason := ""
			if selected < len(reasons) {
				reason = reasons[selected]
			}
			if reason == "" {
				previewText = completionPreviewText(activeKind, items[selected])
			}
		}
		if !empty && !loading {
			previewH = completionPreviewHeight(activeKind, items, width)
		}
		showPreview = previewH > 0
		showFooter = empty || len(items) > 0
		footerH := float32(0)
		if showFooter {
			// 1pt 分隔线 + 24pt 页脚行 + 2pt 列间距，略高估即可。
			footerH = composerCompleteFooterH + 3
		}
		fullH = headH + contentH + 12 + previewH + footerH
	}
	// 层级切换时 12pt 横向滑入，Run 变化重播；同层级内继续输入不重播。
	run := completionLevelRun()
	// 浮层挂在输入卡片上沿，向上展开，不占用聊天区布局空间。
	ui.Overlay(func() {
		// 面板挂在窗口 overlay 根上，分屏时多个输入框各有一个；key 必须带上输入框实例标识，
		// 否则两个面板会在同一父节点下撞 key（two elements under one parent have the key）。
		col := ui.Column().Key(fmt.Sprintf("composer-complete-menu-%p", s))
		p := target
		if reduceMotion() {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			col.Jump("open", target)
		} else {
			dur := DurBase
			ease := EaseSnap
			if !visible {
				dur = DurFast
				ease = EaseOut
			}
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
			p = col.AnimateTo("open", target, ui.Animation{Duration: dur, Ease: ease})
		}
		if !visible && p <= 0.01 {
			s.mu.Lock()
			s.completionSnap = nil
			s.artifactGridSnap = nil
			s.artifactRecentSnap = nil
			s.completionScrollSelection = false
			s.completionPointerOn = false
			s.mu.Unlock()
			s.composerView.skillScopeIndicatorReady = false
			s.composerView.mentionTabIndicatorReady = false
			s.composerView.lastCompletionKind = completionNone
			s.composerView.lastArtifactGrid = false
			resetCompletionLevelKey()
			return
		}
		slide := float32(0)
		if !reduceMotion() {
			// TODO(mygo 1.0): .Keyframes is not in 1.0: see docs/ui/migration.md
			slide = col.Keyframes("composer-complete-slide", []ui.Keyframe{
				{At: 0, Value: 12},
				{At: DurFast, Value: 0, Ease: ui.EaseOut},
			}, ui.KeyframeOptions{Run: run})
		}
		// TODO(mygo 1.0): .PointerPosition is not in 1.0: see docs/ui/migration.md
		lx, ly, pointerOver := col.PointerPosition()
		px, py := lx, ly
		if pointerOver {
			px, py = col.LocalToWindow(lx, ly)
		}
		pointerMoved := pointerOver && (!prevPointerOn || px != prevPointerX || py != prevPointerY)
		transition := motionPopover(-6)
		// 关闭由高度和透明度进度负责，不能叠加退出快照。
		transition.Exit = nil
		// TODO(mygo 1.0): .ClipY is not in 1.0: see docs/ui/migration.md
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
		// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
		applyElevation(col, ElevPopover).
			KeepFocus().
			AttachTo(card, style.AnchorTopLeft, style.AnchorBottomLeft).Style(ui.Style{Width: style.Px(width), Margin: style.Pad(Space2, 0, Space2, 0), Opacity: style.Frac(

			// 透明度按平方衰减，收起时先于高度消失，不会在贴近输入框时仍可见。
			p * p), MaxHeight: style.Px(

			fullH * p), BorderWidth: Hairline, BorderColor: ThemeBorder(), Radius: RadiusLG, Background: ThemeSurfacePopover()}).Transition(transition).
			Translate(slide, 0).
			ClipY()

		if isMention || isArtifactGrid {
			// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			col.Padding(0).Gap(0)
		} else {
			// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			col.Padding(Space1).Gap(Space0)
		}
		col.Children(func() {
			hoveredIdx := -1
			hoveredRecentIdx := -1
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if isMention {
				leafCount := 0
				for _, it := range items {
					if !it.Header {
						leafCount++
					}
				}
				countText := locale.T("cmpItemsCount", "count", leafCount)
				if (loading || mentionErr != "") && mentionTab != mentionTabThread {
					countText = "—"
				}
				renderCompletionScopeTabs("composer-mention-tab", mentionTabSpecs, mentionTab, countText, &s.composerView.mentionTabIndicatorReady, func(id string) {
					s.mu.Lock()
					if s.completionKind == completionMention {
						s.setMentionTabLocked(id)
					}
					s.mu.Unlock()
					s.invalidate()
				})
				renderMentionBreadcrumbs(s, mentionTab, mentionDir, mentionRootName)
				renderMentionBody(s, threadID, width, items, reasons, selected, scrollSelection, mentionTab, mentionQuery, mentionErr, loading, mentionDirAnim, mentionDirAnimRun, draft, &hoveredIdx)
				renderCompletionFooter(completionMention, false)
			} else if isArtifactGrid {
				renderArtifactGrid(s, width, gridItems, gridSelected, recentItems, recentSelected, draft, &hoveredIdx, &hoveredRecentIdx)
				renderCompletionFooter(completionSlash, true)
			} else {
				if showHeader {
					renderSkillScopeTabs(s, skillScope, len(items))
				}
				scrollable := rows < len(items)+btoi(loading)
				list := func() {
					for i, item := range items {
						idx := i
						it := item
						if it.Header {
							ui.Row().Key(fmt.Sprintf("composer-complete-header-%d", idx)).
								Style(ui.Style{Padding: style.Pad(Space1, Space3), Align: style.Center}).
								Children(func() {
									ui.Text(it.Label).
										Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(
											weightFor(600)), TextColor: ThemeTertiaryText()})
								})
							continue
						}
						reason := ""
						if idx < len(reasons) {
							reason = reasons[idx]
						}
						row := ui.Row().Key(fmt.Sprintf("composer-complete-%d", idx)).
							Style(ui.Style{Padding: style.Pad(Space1, Space3), Radius: RadiusSM, Align: style.Center, Gap: Space3})
						if reason == "" {
							// TODO(mygo 1.0): .Cursor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							row.Cursor(style.CursorPointer)
							// 失效的会话引用不注册点击，鼠标也插不进去。
							row.OnClick(func() {
								s.mu.Lock()
								if s.draft == draft && s.completionKind != completionNone && !s.isComposing && !s.completionSuspended {
									kind := s.completionKind
									tid := s.completionThreadID
									if kind == completionSlash && isOpenArtifactCommandItem(it) {
										s.enterArtifactGridLocked()
									} else {
										s.confirmCompletion(it)
										if kind == completionSlash && isNoArgLocalSlashCommand(it.Insert) {
											s.mu.Unlock()
											s.runLocalSlashCommand(tid, it.Insert)
											s.mu.Lock()
										}
									}
								}
								s.mu.Unlock()
								s.invalidate()
							})
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if row.Hovered() {
								hoveredIdx = idx
							}
						}

						if idx == selected {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							row.Background(ThemeHover())
							if scrollable && scrollSelection {
								// 仅键盘移动或候选重建后把选中行滚进可见区域，避免滚轮/拖滚动条被每帧拉回。
								row.ScrollIntoView()
							}
						}

						row.Children(func() {
							ui.Icon(completionItemIcon(activeKind, it)).
								Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
							label := it.Label
							if reason != "" {
								// 失效行带上原因，便于定位；标题用次要色表示不可用。
								label = locale.T("cmpMentionExpiredChat", "reason", reason)
							}
							labelColor := ThemePrimaryText()
							if reason != "" {
								labelColor = ThemeSecondaryText()
							}
							ui.Text(label).
								Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: labelColor, NoShrink: true, MaxWidth: style.Px(

									width * 0.45), MaxLines: 1, Ellipsis: "…"})

							if reason != "" {
								// 右侧说明换成失效原因，用危险色提示。
								ui.Spacer()
								// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								ui.Text(reason).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

										0)}).Shrink(1)

							} else if activeKind == completionSkill {
								ui.Spacer()
								// '$' 技能行保持单行：右侧只展示来源胶囊，详细描述见底部预览条。
								if source := completionSourceLabel(it.Source); source != "" {
									ui.Row().Key(fmt.Sprintf("composer-complete-source-%d", idx)).
										Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeHover().Alpha(0.6)}).
										Children(func() {
											ui.Text(source).
												Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
										})
								}
							} else if it.Detail != "" || it.Source != "" {
								ui.Spacer()
								if source := completionSourceLabel(it.Source); source != "" {
									ui.Row().Key(fmt.Sprintf("composer-complete-source-%d", idx)).
										Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeHover().Alpha(0.6)}).
										Children(func() {
											ui.Text(source).
												Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
										})
								}
								if it.Detail != "" {
									// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									ui.Text(it.Detail).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

											0)}).Shrink(1)

								}
							}
						})
					}
					if loading {
						ui.Row().Key("composer-complete-loading").
							Style(ui.Style{Padding: style.Pad(Space1, Space3)}).
							Children(func() {
								ui.Text(locale.T("cmpAttachReadingText")).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
							})
					}
				}
				if empty {
					// 没有候选时保留面板，用 44pt 空态说明「搜过但是没有结果」。
					ui.Row().Key("composer-complete-empty").
						Style(ui.Style{Height: style.Px(composerCompleteEmptyH), Padding: style.Pad(
							Space1, Space3), Align: style.Center}).
						Children(func() {
							ui.Text(completionEmptyLabel(activeKind, "")).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						})
				} else if scrollable {
					ui.ScrollView().Key("composer-complete-scroll").
						Style(ui.Style{MaxHeight: style.Px(float32(composerCompleteMaxRows) * composerCompleteRowH)}).
						Children(func() {
							ui.Column().Key("composer-complete-list").Style(ui.Style{Gap: Space0}).Children(list)
						})
				} else {
					list()
				}
				if showPreview {
					previewRowH := previewH - Hairline // 去掉顶部分隔线
					// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
					ui.Column().Key("composer-complete-preview").Style(ui.Style{Width: style.Fill}).Children(func() {
						ui.Box().Key("composer-complete-preview-divider").Style(ui.Style{Width: style.Fill, Height: style.Px(Hairline), Background: ThemeBorder()})
						ui.Row().Key("composer-complete-preview-row").
							Style(ui.Style{Width: style.Fill, Height: style.Px(
								previewRowH), Padding: style.Pad(

								Space1, Space3), Align: style.Center, Background: ThemeOverlay(OverlayFaint)}).
							Label(locale.T("cmpCompleteSelectedDesc")).
							Children(func() {
								if previewText != "" {
									ui.Text(previewText).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Width: style.Fill, MinWidth: style.Px(

											0), MaxLines: 3, Ellipsis: "…"})
								}
							})
					})
				}
				if showFooter {
					renderCompletionFooter(activeKind, false)
				}
			}
			if pointerOver != prevPointerOn || pointerMoved || scrollSelection {
				needInvalidate := false
				s.mu.Lock()
				s.completionPointerOn = pointerOver
				s.completionPointerX = px
				s.completionPointerY = py
				// 仅在指针实际进入或移动时按悬停切换选中，防止静止悬停在滚动或键盘导航时抢回选中。
				if visible && pointerMoved {
					if isArtifactGrid {
						if hoveredRecentIdx >= 0 {
							if hoveredRecentIdx != s.artifactRecentSelected || s.artifactGridSelected != -1 {
								s.artifactRecentSelected = hoveredRecentIdx
								s.artifactGridSelected = -1
								needInvalidate = true
							}
						} else if hoveredIdx >= 0 && (hoveredIdx != s.artifactGridSelected || s.artifactRecentSelected >= 0) {
							s.artifactRecentSelected = -1
							s.artifactGridSelected = hoveredIdx
							needInvalidate = true
						}
					} else if hoveredIdx >= 0 && hoveredIdx != s.completionSelected {
						s.completionSelected = hoveredIdx
						s.completionScrollSelection = false
						if isMention {
							s.ensureMentionSelectionPreviewLocked()
						}
						needInvalidate = true
					}
				} else if scrollSelection && s.completionSelected == selected {
					s.completionScrollSelection = false
				}
				s.mu.Unlock()
				if needInvalidate {
					s.invalidate()
				}
			}
		})
	})
}

// slashArgHintForDraft 当草稿第一个词是 slashCommandArgHints 中的命令且后面已有空格时，
// 返回 "/命令" 与参数格式。
func slashArgHintForDraft(draft string) (string, string, bool) {
	if !strings.HasPrefix(draft, "/") || strings.HasPrefix(draft, "//") || strings.HasPrefix(draft, "/*") {
		return "", "", false
	}
	spaceIdx := strings.IndexFunc(draft, unicode.IsSpace)
	if spaceIdx <= 1 {
		return "", "", false
	}
	name := strings.ToLower(draft[1:spaceIdx])
	hint := slashCommandArgHint(name)
	ok := hint != ""
	if !ok || hint == "" {
		return "", "", false
	}
	return "/" + name, hint, true
}

// renderSlashArgHintBar 在输入卡片上沿渲染命令参数提示条（"/命令 参数格式"）。
// 仅在首词为带参数提示的命令、后面已输入空格且补全面板未打开时显示；出现与消失带淡入淡出和轻微位移，
// 动画结束后不再请求下一帧。
func renderSlashArgHintBar(s *chatState, card ui.Element) {
	s.mu.Lock()
	draft := s.draft
	completing := s.completionKind != completionNone && !s.isComposing && !s.completionSuspended
	s.mu.Unlock()

	cmd, hint, matched := slashArgHintForDraft(draft)
	show := matched && !completing

	prevCmd := s.composerView.argHintSnapCmd
	if show {
		s.composerView.argHintSnapCmd = cmd
		s.composerView.argHintSnapHint = hint
	} else if prevCmd == "" {
		return
	}

	snapCmd := s.composerView.argHintSnapCmd
	snapHint := s.composerView.argHintSnapHint
	target := float32(0)
	if show {
		target = 1
	}

	ui.Overlay(func() {
		bar := ui.Row().Key(fmt.Sprintf("composer-slash-arg-hint-%p", s))
		var p float32
		if reduceMotion() {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			bar.Jump("arg-hint", target)
			p = target
		} else {
			if show && prevCmd == "" {
				bar.Jump("arg-hint", 0)
			}
			dur := DurBase
			ease := EaseSnap
			if !show {
				dur = DurFast
				ease = EaseOut
			}
			// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
			p = bar.AnimateTo("arg-hint", target, ui.Animation{Duration: dur, Ease: ease})
		}
		if !show && p <= 0.01 {
			s.composerView.argHintSnapCmd = ""
			s.composerView.argHintSnapHint = ""
			return
		}
		offsetY := (1 - p) * motionRiseOffset
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
		applyElevation(bar, ElevPopover).
			AttachTo(card, style.AnchorTopLeft, style.AnchorBottomLeft).
			Style(ui.Style{Margin: style.Pad(0, 0, Space1, 0), Opacity: style.Frac(

				p), Padding: style.Pad(

				Space1, Space3), Gap: Space2, Align: style.Center, Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder(), Background: ThemeSurfacePopover()}).Translate(0, offsetY).
			Label(snapCmd + " " + snapHint).
			Children(func() {
				ui.Row().Key("composer-arg-hint-cmd").
					Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeAccentSubtle()}).
					Children(func() {
						ui.Text(snapCmd).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: style.Weight(
								weightFor(600)), Font: "monospace", TextColor: ThemeAccent()})
					})
				ui.Row().Key("composer-arg-hint-sig").
					Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeOverlayHover()}).
					Children(func() {
						ui.Text(snapHint).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), Font: "monospace", TextColor: ThemePrimaryText()})
					})
			})
	})
}

// btoi 把布尔值转成 0/1，用于行数计算。
func btoi(v bool) int {
	if v {
		return 1
	}
	return 0
}

type artifactGridItem struct {
	ID    string
	Label string
	Icon  *ui.SVG
}

// artifactTypeLabels 保留给 scope 外的 artifacts_pane.go 使用；composer_complete.go 已改用 artifactTypeLabelKeys + locale.T。
var artifactTypeLabels = map[string]string{
	"data":          "看板",
	"design":        "设计",
	"design-system": "设计系统",
	"docs":          "文档",
	"motion":        "动画",
	"page":          "网页",
	"sheets":        "表格",
	"slides":        "幻灯片",
	"whiteboard":    "白板",
}

var artifactTypeLabelKeys = map[string]string{
	"data":          "cmpArtifactData",
	"design":        "cmpArtifactDesign",
	"design-system": "cmpArtifactDesignSystem",
	"docs":          "cmpArtifactDocs",
	"motion":        "cmpArtifactMotion",
	"page":          "cmpArtifactPage",
	"sheets":        "cmpArtifactSheets",
	"slides":        "cmpArtifactSlides",
	"whiteboard":    "cmpArtifactWhiteboard",
}

func artifactTypeIcon(id string) *ui.SVG {
	switch id {
	case "data":
		return iconChartColumn
	case "design":
		return IconLayoutDashboard()
	case "design-system":
		return IconPalette()
	case "docs":
		return IconBookOpenText()
	case "motion":
		return iconArtifactMotion
	case "page":
		return IconGlobe()
	case "sheets":
		return iconArtifactSheets
	case "slides":
		return iconArtifactSlides
	case "whiteboard":
		return iconArtifactWhiteboard
	default:
		return IconPackage()
	}
}

func buildArtifactGridItems(types []openartifact.ArtifactType) []artifactGridItem {
	items := make([]artifactGridItem, 0, len(types))
	for _, t := range types {
		id := strings.TrimSpace(t.ID)
		if id == "" {
			continue
		}
		key := strings.ToLower(id)
		var label string
		if lk := artifactTypeLabelKeys[key]; lk != "" {
			label = locale.T(lk)
		}
		if label == "" {
			label = strings.TrimSpace(t.Name)
		}
		if label == "" {
			label = id
		}
		items = append(items, artifactGridItem{
			ID:    id,
			Label: label,
			Icon:  artifactTypeIcon(key),
		})
	}
	return items
}

func isOpenArtifactCommandItem(item completionItem) bool {
	return strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(item.Insert), "/"), "open-artifact")
}

const artifactRecentLimit = 5

func (s *chatState) resetArtifactGridLocked() {
	s.completionArtifactGrid = false
	s.artifactGridItems = nil
	s.artifactGridSelected = 0
	s.artifactRecent = nil
	s.artifactRecentSelected = -1
	s.artifactRecentSeq++
}

func (s *chatState) enterArtifactGridLocked() {
	var oa OpenArtifactClient
	var types []openartifact.ArtifactType
	if client, ok := s.client.(OpenArtifactClient); ok {
		oa = client
		types = oa.OpenArtifactTypes()
	}
	s.completionArtifactGrid = true
	s.artifactGridItems = buildArtifactGridItems(types)
	s.artifactGridSelected = 0
	s.artifactRecent = nil
	s.artifactRecentSelected = -1
	s.artifactRecentSeq++
	seq := s.artifactRecentSeq
	s.completionPointerOn = false
	noteCompletionSubLevel(completionSlash, "artifact-grid")
	if oa == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		items, err := oa.OpenArtifactList(ctx, "")
		cancel()
		if err != nil || len(items) == 0 {
			return
		}
		if len(items) > artifactRecentLimit {
			items = items[:artifactRecentLimit]
		}
		recent := append([]openartifact.ArtifactSummary(nil), items...)
		s.mu.Lock()
		if s.closed || !s.completionArtifactGrid || s.artifactRecentSeq != seq {
			s.mu.Unlock()
			return
		}
		s.artifactRecent = recent
		s.mu.Unlock()
		s.invalidate()
	}()
}

func (s *chatState) openRecentArtifact(threadID, artifactID string) {
	oa, ok := s.client.(OpenArtifactClient)
	if !ok || strings.TrimSpace(artifactID) == "" {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := oa.OpenArtifactOpen(ctx, threadID, artifactID)
		cancel()
		if err != nil {
			s.setToast(locale.T("cmpArtifactOpenFailed", "err", err.Error()))
		}
	}()
}

func artifactRecentTypeLabel(typeID string, gridItems []artifactGridItem) string {
	for _, it := range gridItems {
		if strings.EqualFold(it.ID, typeID) && it.Label != "" {
			return it.Label
		}
	}
	return typeID
}

func (s *chatState) exitArtifactGridLocked() {
	s.resetArtifactGridLocked()
	s.completionPointerOn = false
	if cmds, ok := s.commandsCache[s.completionThreadID]; ok {
		s.completionItems = slashCompletionItems(cmds, s.completionQuery)
		s.completionLoaded = true
		s.ensureSelectableCompletionLocked()
	}
	noteCompletionSubLevel(completionSlash, "")
}

func (s *chatState) confirmArtifactGridLocked() string {
	idx := s.artifactGridSelected
	insert := locale.T("cmpArtifactWord")
	tag := "open-artifact"
	if idx >= 0 && idx < len(s.artifactGridItems) {
		item := s.artifactGridItems[idx]
		if item.Label != "" {
			insert = item.Label
		} else {
			insert = item.ID
		}
		tag = "open-artifact " + item.ID
	}
	s.resetArtifactGridLocked()
	return s.confirmCompletion(completionItem{
		Insert: insert,
		Tag:    tag,
	})
}

func isOpenArtifactTag(tag string) bool {
	return tag == "open-artifact" || strings.HasPrefix(tag, "open-artifact ")
}

// expandArtifactTags 把草稿中已确认的交付物胶囊展开为 "/open-artifact..." 命令文本。
// 仅当 s.draftText（或其去除首尾空白后的文本）与 text 一致时按 runs 重建，否则原样返回。
func (s *chatState) expandArtifactTags(text string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.expandArtifactTagsLocked(text)
}

// expandArtifactTagsLocked 在已持有 s.mu 时把交付物胶囊展开为 "/open-artifact..." 命令文本。
func (s *chatState) expandArtifactTagsLocked(text string) string {
	raw := s.draftText.String()
	trimmed := false
	if raw != text {
		if strings.TrimSpace(raw) != text {
			return text
		}
		trimmed = true
	}
	var b strings.Builder
	expanded := false
	for _, run := range s.draftText.Runs(0, s.draftText.Len()) {
		if isOpenArtifactTag(run.Attributes.Tag) {
			b.WriteByte('/')
			b.WriteString(run.Attributes.Tag)
			expanded = true
		} else {
			b.WriteString(run.Text)
		}
	}
	if !expanded {
		return text
	}
	out := b.String()
	if trimmed {
		return strings.TrimSpace(out)
	}
	return out
}

func (s *chatState) moveArtifactSelectionLocked(dx, dy int) {
	recentCount := min(len(s.artifactRecent), artifactRecentLimit)
	if s.artifactRecentSelected >= 0 {
		if recentCount == 0 {
			s.artifactRecentSelected = -1
			s.artifactGridSelected = 0
		} else if dy < 0 {
			if s.artifactRecentSelected > 0 {
				s.artifactRecentSelected--
			}
			return
		} else if dy > 0 {
			if s.artifactRecentSelected+1 < recentCount {
				s.artifactRecentSelected++
				return
			}
			s.artifactRecentSelected = -1
			s.artifactGridSelected = 0
			return
		} else {
			return
		}
	}
	total := len(s.artifactGridItems)
	if dy < 0 && recentCount > 0 && (total == 0 || s.artifactGridSelected < 3) {
		s.artifactRecentSelected = recentCount - 1
		s.artifactGridSelected = -1
		return
	}
	s.moveArtifactGridLocked(dx, dy)
}

func (s *chatState) moveArtifactGridLocked(dx, dy int) {
	total := len(s.artifactGridItems)
	if total == 0 {
		s.artifactGridSelected = 0
		return
	}
	if s.artifactGridSelected < 0 || s.artifactGridSelected > total {
		s.artifactGridSelected = 0
	}
	if s.artifactGridSelected == total {
		if dy < 0 {
			s.artifactGridSelected = ((total - 1) / 3) * 3
		}
		return
	}
	col := s.artifactGridSelected % 3
	row := s.artifactGridSelected / 3
	lastRow := (total - 1) / 3
	if dx != 0 {
		for step := 0; step < 3; step++ {
			col = (col + dx + 3) % 3
			if cand := row*3 + col; cand < total {
				s.artifactGridSelected = cand
				break
			}
		}
	}
	if dy > 0 {
		if row == lastRow {
			s.artifactGridSelected = total
		} else {
			cand := (row+1)*3 + col
			if cand >= total {
				cand = total - 1
			}
			s.artifactGridSelected = cand
		}
	} else if dy < 0 && row > 0 {
		s.artifactGridSelected = (row-1)*3 + col
	}
}

func renderArtifactGrid(s *chatState, width float32, items []artifactGridItem, selected int, recentItems []openartifact.ArtifactSummary, recentSelected int, draft string, hoveredIdx, hoveredRecentIdx *int) {
	if len(recentItems) > artifactRecentLimit {
		recentItems = recentItems[:artifactRecentLimit]
	}
	// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
	ui.Column().Key("composer-artifact-grid").Style(ui.Style{Width: style.Fill}).Children(func() {
		ui.Row().Key("composer-artifact-grid-head").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space1, Space2), Align: style.Center, Gap: Space2}).
			Children(func() {
				// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
				backBtn := ui.ButtonBase().Key("composer-artifact-grid-back").
					Label(locale.T("cmpArtifactBackToSlash")).
					Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), Radius: RadiusSM, Cursor: style.CursorPointer}).
					Transition(motionFeedback()).
					OnClick(func() {
						s.mu.Lock()
						if s.draft == draft && s.completionKind == completionSlash && s.completionArtifactGrid {
							s.exitArtifactGridLocked()
						}
						s.mu.Unlock()
						s.invalidate()
					})
				backColor := ThemeSecondaryText()
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if backBtn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					backBtn.Background(ThemeHover())
					backColor = ThemePrimaryText()
				}
				backBtn.Children(func() {
					ui.Icon(IconArrowLeft()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: backColor})
				})
				ui.Text(locale.T("cmpArtifactCreateTitle")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: style.Weight(
						weightFor(600)), TextColor: ThemePrimaryText()})
			})
		ui.Box().Key("composer-artifact-grid-divider").Style(ui.Style{Width: style.Fill, Height: style.Px(Hairline), Background: ThemeBorder()})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(recentItems) > 0 {
			// TODO(mygo 1.0): a Gap of 0 sets nothing in a 1.0 ui.Style, where 0 means not set: the element's own Gap stays
			ui.Column().Key("composer-artifact-recent").
				Style(ui.Style{Width: style.Fill}).
				Transition(motionCollapse()).
				Children(func() {
					ui.Row().Key("composer-artifact-recent-head").
						Style(ui.Style{Width: style.Fill, Padding: style.Pad(
							Space1, Space3), Align: style.Center}).
						Children(func() {
							ui.Text(locale.T("cmpArtifactRecentTitle")).
								Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: style.Weight(
									weightFor(600)), TextColor: ThemeTertiaryText()})
						})
					ui.Column().Key("composer-artifact-recent-list").
						Style(ui.Style{Width: style.Fill, Padding: style.Pad(
							0, Space2, Space1, Space2), Gap: Space0}).
						Children(func() {
							for i, it := range recentItems {
								idx := i
								art := it
								active := idx == recentSelected
								title := strings.TrimSpace(art.Title)
								if title == "" {
									title = art.ID
								}
								typeLabel := artifactRecentTypeLabel(art.Type, items)
								relTime := formatRelativeTime(art.UpdatedAt)
								row := ui.Row().Key(fmt.Sprintf("composer-artifact-recent-%d", idx)).
									Label(title).
									Style(ui.Style{Width: style.Fill, Height: style.Px(
										RowHeight), Padding: style.Pad(

										0, Space2), Radius: RadiusSM, Align: style.Center, Gap: Space2, Cursor: style.CursorPointer}).
									Transition(motionFeedback()).
									OnClick(func() {
										var tid string
										clicked := false
										s.mu.Lock()
										if s.draft == draft && s.completionKind == completionSlash && s.completionArtifactGrid {
											tid = s.completionThreadID
											if tid == "" {
												tid = s.selectedThreadID
											}
											s.clearDraftAndCompletionLocked()
											clicked = true
										}
										s.mu.Unlock()
										if clicked {
											s.openRecentArtifact(tid, art.ID)
										}
										s.invalidate()
									})
								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								if row.Hovered() {
									*hoveredRecentIdx = idx
								}
								// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
								if active {
									// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									row.Background(ThemeOverlaySelected())
								} else if row.Hovered() {
									// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									row.Background(ThemeHover())
								}
								iconColor := ThemeSecondaryText()
								if active {
									iconColor = ThemeAccent()
								}
								row.Children(func() {
									ui.Icon(artifactTypeIcon(strings.ToLower(strings.TrimSpace(art.Type)))).
										Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: iconColor, NoShrink: true})
									// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
									ui.Text(title).
										Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

											0)}).Shrink(1)

									ui.Spacer()
									if typeLabel != "" {
										ui.Row().Key(fmt.Sprintf("composer-artifact-recent-type-%d", idx)).
											Style(ui.Style{Padding: style.Pad(0, Space1), Radius: RadiusXS, Background: ThemeHover().Alpha(0.6), NoShrink: true}).
											Children(func() {
												ui.Text(typeLabel).
													Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
											})
									}
									if relTime != "" {
										ui.Text(relTime).
											Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, NoShrink: true})
									}
								})
							}
						})
					ui.Box().Key("composer-artifact-recent-divider").Style(ui.Style{Width: style.Fill, Height: style.Px(Hairline), Background: ThemeBorder()})
				})
		}

		tileW := (width - 2*Hairline - 2*Space2 - 2*Space1) / 3
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(items) > 0 {
			ui.Column().Key("composer-artifact-grid-body").
				Style(ui.Style{Width: style.Fill, Padding: style.Pad(
					Space2), Gap: Space1}).
				Children(func() {
					rows := (len(items) + 2) / 3
					for r := 0; r < rows; r++ {
						ui.Row().Key(fmt.Sprintf("composer-artifact-grid-row-%d", r)).
							Style(ui.Style{Width: style.Fill, Gap: Space1}).
							Children(func() {
								for colIdx := 0; colIdx < 3; colIdx++ {
									idx := r*3 + colIdx
									if idx >= len(items) {
										ui.Box().Key(fmt.Sprintf("composer-artifact-grid-pad-%d", idx)).
											Style(ui.Style{Width: style.Px(tileW), Height: style.Px(
												ControlLG)})
										continue
									}
									it := items[idx]
									active := idx == selected
									tile := ui.Row().Key("composer-artifact-tile-" + it.ID).
										Label(it.Label).
										Style(ui.Style{Width: style.Px(tileW), Height: style.Px(
											ControlLG), Padding: style.Pad(

											0, Space2), Radius: RadiusSM, Align: style.Center, Gap: Space2, Cursor: style.CursorPointer}).
										Transition(motionFeedback()).
										OnClick(func() {
											s.mu.Lock()
											if s.draft == draft && s.completionKind == completionSlash && s.completionArtifactGrid {
												s.artifactGridSelected = idx
												s.confirmArtifactGridLocked()
											}
											s.mu.Unlock()
											s.invalidate()
										})
									// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
									if tile.Hovered() {
										*hoveredIdx = idx
									}
									// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
									if active {
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										tile.Background(ThemeOverlaySelected())
									} else if tile.Hovered() {
										// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										tile.Background(ThemeHover())
									}
									iconColor := ThemeSecondaryText()
									if active {
										iconColor = ThemeAccent()
									}
									tile.Children(func() {
										ui.Icon(it.Icon).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: iconColor, NoShrink: true})
										// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
										ui.Text(it.Label).
											Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: style.Weight(
												weightFor(500)), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(

												0)}).Shrink(1)

									})
								}
							})
					}
				})
		}

		skipIdx := len(items)
		skipActive := selected == skipIdx
		skipPadTop := float32(0)
		if len(items) == 0 {
			skipPadTop = Space2
		}
		ui.Row().Key("composer-artifact-skip-wrap").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				skipPadTop, Space2, Space2, Space2)}).
			Children(func() {
				skipBtn := ui.Row().Key("composer-artifact-skip").
					Label(locale.T("cmpArtifactSkipType")).
					Style(ui.Style{Width: style.Fill, Height: style.Px(
						RowHeight), Padding: style.Pad(

						0, Space2), Radius: RadiusSM, Align: style.Center, Gap: Space2, Cursor: style.CursorPointer}).
					Transition(motionFeedback()).
					OnClick(func() {
						s.mu.Lock()
						if s.draft == draft && s.completionKind == completionSlash && s.completionArtifactGrid {
							s.artifactGridSelected = skipIdx
							s.confirmArtifactGridLocked()
						}
						s.mu.Unlock()
						s.invalidate()
					})
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if skipBtn.Hovered() {
					*hoveredIdx = skipIdx
				}
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if skipActive {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					skipBtn.Background(ThemeOverlaySelected())
				} else if skipBtn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					skipBtn.Background(ThemeHover())
				}
				iconColor := ThemeSecondaryText()
				textColor := ThemeSecondaryText()
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if skipActive {
					iconColor = ThemeAccent()
					textColor = ThemePrimaryText()
				} else if skipBtn.Hovered() {
					textColor = ThemePrimaryText()
				}
				skipBtn.Children(func() {
					ui.Icon(IconSparkles()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: iconColor, NoShrink: true})
					ui.Text(locale.T("cmpArtifactSkipType")).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: textColor, MaxLines: 1})
				})
			})
	})
}
