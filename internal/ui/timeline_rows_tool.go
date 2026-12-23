// 工具调用状态、卡片与差异统计。
package mcodeui

import (
	"fmt"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/git"
	"mcode/internal/locale"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const timelineToolRowIconSize float32 = 11

// timelineSecond supplies a reactive clock aligned to whole seconds.
func timelineSecond(c *ui.Context) *ui.Signal[time.Time] {
	now := ui.NewSignal(c.Now())
	var cancel func()
	var schedule func()
	schedule = func() {
		at := c.Now()
		cancel = c.After(time.Second-time.Duration(at.UnixNano()%int64(time.Second)), func() {
			schedule()
			now.Set(c.Now())
		})
	}
	schedule()
	ui.OnCleanup(func() { cancel() })
	return now
}

// toolBackgroundRunDurationAt 计算后台任务从创建到 now 的运行时长；时间戳缺失或解析失败时 ok 为 false。
func toolBackgroundRunDurationAt(now time.Time, m Message) (string, bool) {
	start, okStart := parseRFC3339Time(m.CreatedAt)
	if !okStart {
		return "", false
	}
	elapsed := now.Sub(start)
	if elapsed < 0 {
		elapsed = 0
	}
	return formatDuration(elapsed), true
}

// toolBackgroundBadgeAt 返回后台任务胶囊在 now 时刻的状态文本「后台 · 12s」；不是后台任务时 ok 为 false。
func toolBackgroundBadgeAt(m Message, now time.Time) (text string, ok bool) {
	if !isToolBackground(m) {
		return "", false
	}
	duration, okStart := toolBackgroundRunDurationAt(now, m)
	if !okStart {
		return locale.T("tlBackground"), true
	}
	return locale.T("tlBackgroundDuration", "duration", duration), true
}

func toolBackgroundBadgeWith(c *ui.Context, m Message) (text string, ok bool) {
	if c == nil {
		return "", false
	}
	return toolBackgroundBadgeAt(m, c.Now())
}

// toolElapsedText 由工具消息的创建与完成时间计算显示用耗时；缺少时间戳时返回空。
func toolElapsedText(m Message) string {
	start, okStart := parseRFC3339Time(m.CreatedAt)
	end, okEnd := parseRFC3339Time(m.ToolCompletedAt)
	if !okStart || !okEnd {
		return ""
	}
	d := end.Sub(start)
	if d < 0 {
		d = 0
	}
	return fmt.Sprintf("%.1fs", d.Seconds())
}

// isToolRunning 判断工具是否正在执行。
func isToolRunning(m Message) bool {
	return strings.EqualFold(strings.TrimSpace(m.ToolStatus), "running")
}

// isToolBackground 判断工具是否是 provider 托管的后台任务：工具已交给供应商在后台继续跑，
// 消息里没有完成时间（ToolCompletedAt 为空），结束后状态会变回 completed / failed。
func isToolBackground(m Message) bool {
	return strings.EqualFold(strings.TrimSpace(m.ToolStatus), "background")
}

// toolIsRunningCommand 判断工具消息是否是一条仍在运行的命令类工具：
// 状态为 running，或状态未知且还没有完成时间戳；已 completed / failed / blocked 的一律算结束。
// provider 托管的后台任务（background）也按结束态处理：它不归本轮管，
// 卡片里另有实时时长，不应再给出终止按钮或输出停滞徽标。
func toolIsRunningCommand(m Message) bool {
	if !isCommandTool(m) {
		return false
	}
	if isToolRunning(m) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(m.ToolStatus)) {
	case "completed", "failed", "error", "blocked", "cancelled", "canceled", "background":
		return false
	}
	return strings.TrimSpace(m.ToolCompletedAt) == ""
}

// observeToolRun 记录这条运行中命令工具本次的输出长度与变化时刻，返回已运行时长与
// 距上次输出变化的时长；时间戳解析不了时 ok 为 false。
// 每帧渲染时调用一次：输出长度变化就刷新时刻，消息不再运行就删掉记录，避免 map 泄漏。
func (s *chatState) observeToolRun(m Message, now time.Time) (elapsed, idleFor time.Duration, ok bool) {
	start, okStart := parseRFC3339Time(m.CreatedAt)
	if !okStart {
		return 0, 0, false
	}
	elapsed = now.Sub(start)
	if elapsed < 0 {
		elapsed = 0
	}

	s.mu.Lock()
	if !toolIsRunningCommand(m) {
		delete(s.toolRunIdle, m.ID)
		delete(s.commandActivity, m.ID)
		s.mu.Unlock()
		return elapsed, 0, true
	}
	if s.toolRunIdle == nil {
		s.toolRunIdle = make(map[string]toolRunIdleState)
	}
	cur := s.toolRunIdle[m.ID]
	if cur.changedAt.IsZero() || cur.textLen != len(m.Text) {
		cur.textLen = len(m.Text)
		cur.changedAt = now
	}
	s.toolRunIdle[m.ID] = cur
	s.mu.Unlock()

	idleFor = now.Sub(cur.changedAt)
	if idleFor < 0 {
		idleFor = 0
	}
	return elapsed, idleFor, true
}

// runningCommandBadge 返回运行中命令卡片上的时长文本与「长时间无输出」标记；
// 后台任务的文本以「后台 · 」开头且不判停滞。不是运行中的命令或后台任务，或时间戳解析不了时返回空文本。
// 当前会话确实还在运行时才按秒取下一帧（与 renderBeeWindow 同一套机制），让时长每秒刷新；
// 历史/中断会话里状态未知的工具不再触发每秒整窗重建。
func (s *chatState) runningCommandBadge(c *ui.Context, m Message) (text string, stalled bool) {
	if c == nil {
		return "", false
	}
	background := isToolBackground(m) && isCommandTool(m)
	if !background && !toolIsRunningCommand(m) {
		return "", false
	}
	now := c.Now()
	var elapsed, idleFor time.Duration
	if background {
		start, ok := parseRFC3339Time(m.CreatedAt)
		if !ok {
			return locale.T("tlBackground"), false
		}
		elapsed = max(now.Sub(start), 0)
	} else {
		var ok bool
		if elapsed, idleFor, ok = s.observeToolRun(m, now); !ok {
			return "", false
		}
	}
	threadID := s.chatSelectedThreadID()
	s.mu.Lock()
	ensureCommandActivityLocked(s, m)
	s.mu.Unlock()
	if elapsed >= commandActivityStartAfter {
		requestCommandActivity(s, threadID, now)
	}
	activity := commandActivitySnapshot(s, m.ID)
	text = formatDuration(elapsed)
	if activity.estimateSet && activity.estimate > elapsed {
		text += " / ~" + formatDuration(activity.estimate)
	}
	if background {
		return locale.T("tlBackgroundDuration", "duration", text), false
	}
	if activity.hasProcess {
		if activity.sampleCount >= 2 && elapsed >= toolRunStallMinRun && idleFor >= toolRunStallAfter && now.Sub(activity.lastBusyAt) >= toolRunStallAfter {
			return locale.T("tlToolIdleSuffix", "duration", text), true
		}
		return text, false
	}
	lastStep := ""
	if len(activity.steps) > 0 {
		lastStep = activity.steps[len(activity.steps)-1]
	}
	if elapsed >= toolRunStallMinRun && idleFor >= toolRunStallAfter && !commandActivityNoOutputExpected(lastStep) {
		return locale.T("tlToolNoOutputSuffix", "duration", text), true
	}
	return text, false
}

// toolCallRowLabel 把标题拼成无障碍 Label（如 "读取 timeline_rows.go :120–525"），
// 屏幕阅读器与测试都靠它定位整行。
func toolCallRowLabel(verb, target, detail string) string {
	label := strings.TrimSpace(strings.Join([]string{verb, target, detail}, " "))
	if label == "" {
		return locale.T("tlToolCall")
	}
	return label
}

// renderSingleToolItem 渲染单条工具调用：一个左对齐的动作胶囊，点开后下方展开详情（按 2.4 节）。
func renderSingleToolItem(s *chatState, m Message) ui.Element {
	// 待办清单只在回合头渲染，活动列表跳过。
	if _, ok := todoItemsFromMessage(m); ok {
		return ui.Element{}
	}

	// 单条工具没有节拍同伴，传自己即可满足“同一节拍只展开一个”的约定
	siblings := []Message{m}
	if isCommandLine(m) {
		return ui.Column().Key("msg-tool-"+m.ID).Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s))).Children(func() {
			renderCommandCard(s, m, siblings)
		})
	}
	openFn := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		return s.toolMessageExpanded(m)
	}
	return ui.Column().Key("msg-tool-"+m.ID).Style(style.Width(style.Fill), style.MaxWidth(timelineContentMaxWidth(s)), style.Gap(Space1)).Children(func() {
		ui.Row().Key("tool-chips-"+m.ID).
			Style(style.Gap(Space2), style.Wrap(true), style.Align(style.Center)).
			Children(func() {
				renderToolChip(s, m, siblings)
			})
		motionUnfoldBody("tool-body-"+m.ID, openFn, func() {
			renderToolDetail(s, m)
		})
	})
}

// toolMessageExpanded 默认展开等待审批的入参，用户选择优先。
func (s *chatState) toolMessageExpanded(m Message) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	open, explicit := s.expandedTool[m.ID]
	return open || !explicit && toolMessageState(m) == ToolPending
}

// toggleToolChip 展开或收起一个动作胶囊的详情：同一节拍同一时刻只展开一个，
// 点开的胶囊同时收起同节拍里的其它胶囊；编辑类工具展开时直接带上这次调用的改动。
func (s *chatState) toggleToolChip(m Message, beatTools []Message) {
	s.mu.Lock()
	if s.expandedTool == nil {
		s.expandedTool = make(map[string]bool)
	}
	previous, explicit := s.expandedTool[m.ID]
	open := !(previous || !explicit && toolMessageState(m) == ToolPending)
	for _, other := range beatTools {
		if other.ID != m.ID {
			s.expandedTool[other.ID] = false
		}
	}
	s.expandedTool[m.ID] = open
	s.expandedRev++
	s.mu.Unlock()
	s.holdChatPlace()
	s.publishTimeline()

	// 编辑类工具：展开胶囊时直接显示这次调用的改动，收起时一并关掉
	// （走 toggleToolDiff 以复用它在重新展开时清掉失败缓存的逻辑）。
	if isFileEditTool(m) {
		if open != s.isToolDiffOpen(m.ID) {
			s.toggleToolDiff(m)
			return
		}
	}
	s.publishTimeline()
	s.invalidate()
}

// hideToolDetail 收起某个工具的详情区与内嵌改动。
func (s *chatState) hideToolDetail(m Message) {
	s.mu.Lock()
	if s.expandedTool == nil {
		s.expandedTool = make(map[string]bool)
	}
	s.expandedTool[m.ID] = false
	if s.toolDiff.open != nil {
		s.toolDiff.open[m.ID] = false
	}
	s.expandedRev++
	s.mu.Unlock()
	s.holdChatPlace()
	s.publishTimeline()
	s.invalidate()
}

// toolChipFullTitle 生成工具标题的完整版本（基于 toolCallTitle）：与 toolChipShortTitle 相同，但命令分支不做字符数截断，供按宽度省略的命令卡片使用。
func toolChipFullTitle(m Message, verb, target string) string {
	category := classifyToolCategory(toolMessageName(m))
	if parseCommandToolInfo(m).IsCommand || category == toolCategoryCommand {
		if desc := toolChipDescription(m); desc != "" {
			return desc
		}
		if title := toolChipProviderTitle(m, category); title != "" {
			return title
		}
		return toolChipCommandShort(target)
	}
	switch category {
	case toolCategoryRead, toolCategoryEdit:
		return target
	case toolCategorySearch:
		return truncateRunes(strings.Trim(target, `"`), 24)
	}
	if title := toolChipProviderTitle(m, category); title != "" {
		return title
	}
	return strings.TrimSpace(strings.TrimSpace(verb) + " " + target)
}

// toolChipProviderTitle 返回 provider 上报的工具意图说明（ACP tool_call.title），规整为单行。
// 读写与搜索类工具的对象是一眼可读的文件名或模式串，仍按输入推导，不被泛化描述替代；
// 命令类工具即使输入里取不到命令正文（如 ACP 的 bash 把参数放在别的字段），也优先显示这句意图。
func toolChipProviderTitle(m Message, category toolCategory) string {
	if m.ToolTitle == "" {
		return ""
	}
	switch category {
	case toolCategoryRead, toolCategoryEdit, toolCategorySearch:
		return ""
	}
	if (category == toolCategoryCommand || parseCommandToolInfo(m).IsCommand) && toolChipDescription(m) != "" {
		return ""
	}
	return strings.Join(strings.Fields(m.ToolTitle), " ")
}

// toolChipCommandDescription 判断这条消息在胶囊里是否显示自然语言标题：
// 命令类工具优先用输入里的 description，其次是 provider 上报的意图说明（ACP tool_call.title）。
// 这类标题用默认字体渲染，命令正文才用等宽字体。
func toolChipCommandDescription(m Message) bool {
	return toolChipDescription(m) != "" || toolChipProviderTitle(m, classifyToolCategory(toolMessageName(m))) != ""
}

// toolChipShortTitle 生成胶囊里的短标题（基于 toolChipFullTitle）：命令按字符数截断
// （有 description 时截断到 40 个字符，否则截断到 48 个字符），其余工具类别与 toolChipFullTitle 一致。
func toolChipShortTitle(m Message, verb, target string) string {
	full := toolChipFullTitle(m, verb, target)
	category := classifyToolCategory(toolMessageName(m))
	if parseCommandToolInfo(m).IsCommand || category == toolCategoryCommand {
		if toolChipDescription(m) != "" {
			return truncateRunes(full, 40)
		}
		return truncateRunes(full, 48)
	}
	return full
}

// toolChipDescription 取命令工具输入里的 description 字段（各家 agent 用它写一句自然语言意图），
// 规整为单行；没有该字段或内容为空时返回空串。
func toolChipDescription(m Message) string {
	desc, ok := toolFieldString(toolCallFields(m), "description")
	if !ok {
		return ""
	}
	return strings.Join(strings.Fields(desc), " ")
}

// toolChipCommandShort 从命令正文里语义提取最能说明意图的一段，用于胶囊标题：
// 先剥掉 bash -c / sh -lc 这类包装并取首行，再按 && || ; | 切段跳过 cd、export 之类的噪声段，
// for/while 循环取循环体里的主命令（前缀 for: / while:），然后去掉 rtk/env/sudo 等包装前缀
// 与 KEY=VALUE 赋值，最后保留最多 4 个 token（其中的路径换成文件名）。
// 提取不到时退回旧行为：首行的前两个 token。
func toolChipCommandShort(cmd string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(toolChipShellScript(cmd)), "\n")
	line = strings.TrimSpace(line)
	if line == "" {
		return ""
	}

	segments := toolChipCommandSegments(line)
	main, prefix := "", ""
	for _, seg := range segments {
		if toolChipNoiseSegment(seg) {
			continue
		}
		main = seg
		if strings.HasPrefix(seg, "for ") || strings.HasPrefix(seg, "while ") {
			prefix = "for: "
			if strings.HasPrefix(seg, "while ") {
				prefix = "while: "
			}
			if body := toolChipLoopBody(segments); body != "" {
				main = body
			}
		}
		break
	}

	tokens := toolChipUnwrapTokens(strings.Fields(main))
	if len(tokens) == 0 {
		return toolChipCommandBeeShort(line)
	}
	if len(tokens) > 4 {
		tokens = tokens[:4]
	}
	toolChipBaseNames(tokens)
	return prefix + strings.Join(tokens, " ")
}

// toolChipShellScript 剥掉 `bash -c '...'`、`sh -lc "..."` 这类包装，返回去掉引号与转义的脚本；
// 不是这种包装，或引号后面还有别的内容时原样返回。
func toolChipShellScript(cmd string) string {
	rest := cmd
	next := func() string {
		rest = strings.TrimSpace(rest)
		end := strings.IndexAny(rest, " \t\r\n")
		if end < 0 {
			end = len(rest)
		}
		field := rest[:end]
		rest = rest[end:]
		return field
	}
	switch filepath.Base(next()) {
	case "bash", "sh", "zsh":
	default:
		return cmd
	}
	for {
		option := next()
		if !strings.HasPrefix(option, "-") {
			return cmd
		}
		if strings.HasPrefix(option, "--") {
			continue
		}
		if strings.HasSuffix(option, "c") {
			break
		}
		if strings.HasSuffix(option, "o") {
			next() // -o pipefail
		}
	}
	rest = strings.TrimSpace(rest)
	if rest == "" {
		return cmd
	}
	if rest[0] != '\'' && rest[0] != '"' {
		return rest
	}
	if words := commandActivityWords(rest); len(words) == 1 {
		return strings.TrimSpace(words[0])
	}
	return cmd
}

// toolChipCommandSegments 按顶层分隔符 && || ; | 与换行把脚本切成命令段。
func toolChipCommandSegments(script string) []string {
	var segments []string
	start := 0
	cut := func(end, next int) {
		if seg := strings.TrimSpace(script[start:end]); seg != "" {
			segments = append(segments, seg)
		}
		start = next
	}
	scanShell(script, func(i, depth int) {
		if i < start || depth > 0 {
			return
		}
		switch script[i] {
		case '\n', ';', '|':
			cut(i, i+1)
		case '&':
			if strings.HasPrefix(script[i:], "&&") {
				cut(i, i+2)
			}
		}
	}, nil)
	cut(len(script), len(script))
	return segments
}

// toolChipNoiseSegment 判断命令段是否只是噪声（空段，或 cd/export/set -x 之类的准备动作）。
func toolChipNoiseSegment(seg string) bool {
	seg = strings.TrimSpace(seg)
	if seg == "" {
		return true
	}
	for _, p := range []string{"cd ", "pushd ", "export ", "set -", "source ", ". "} {
		if strings.HasPrefix(seg, p) {
			return true
		}
	}
	return false
}

// toolChipLoopBody 返回 for/while 循环体里的第一个非噪声命令段，找不到时返回空串。
func toolChipLoopBody(segments []string) string {
	for i, seg := range segments {
		body := ""
		switch {
		case seg == "do":
		case strings.HasPrefix(seg, "do "):
			body = strings.TrimSpace(strings.TrimPrefix(seg, "do "))
		default:
			continue
		}
		if body != "" && !toolChipNoiseSegment(body) {
			return body
		}
		for _, next := range segments[i+1:] {
			if next == "done" {
				return ""
			}
			if !toolChipNoiseSegment(next) {
				return next
			}
		}
		return ""
	}
	return ""
}

// toolChipUnwrapTokens 反复去掉开头的包装前缀 token（rtk/env/time/sudo 等）与 KEY=VALUE 环境变量赋值。
func toolChipUnwrapTokens(fields []string) []string {
	for len(fields) > 0 {
		switch fields[0] {
		case "rtk", "env", "time", "sudo", "nohup", "exec":
			fields = fields[1:]
			continue
		}
		if toolChipEnvAssignment(fields[0]) {
			fields = fields[1:]
			continue
		}
		break
	}
	return fields
}

// toolChipEnvAssignment 判断 token 是否是 KEY=VALUE 形式的环境变量赋值。
func toolChipEnvAssignment(tok string) bool {
	eq := strings.IndexByte(tok, '=')
	if eq <= 0 || strings.HasPrefix(tok, "-") {
		return false
	}
	for _, r := range tok[:eq] {
		if r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// toolChipBaseNames 把 token 列表里含路径分隔符的路径换成文件名（原地修改）。
func toolChipBaseNames(tokens []string) {
	for i, tok := range tokens {
		if !strings.HasPrefix(tok, "-") && strings.ContainsAny(tok, `/\`) {
			tokens[i] = filepath.Base(tok)
		}
	}
}

// toolChipCommandBeeShort 是旧行为：取命令首行的前两个 token，并把其中的路径换成文件名。
func toolChipCommandBeeShort(line string) string {
	fields := strings.Fields(line)
	if len(fields) > 2 {
		fields = fields[:2]
	}
	toolChipBaseNames(fields)
	return strings.Join(fields, " ")
}

// truncateRunes 把文本截断到最多 n 个字符，超出时补省略号。
func truncateRunes(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return string(runes[:n]) + "…"
}

// toolMessageState 将消息状态映射为统一的工具状态。
func toolMessageState(m Message) ToolState {
	switch {
	case isToolFailed(m) || isToolBlockedByHook(m):
		return ToolError
	case strings.EqualFold(strings.TrimSpace(m.ToolStatus), "pending"):
		return ToolPending
	case isToolRunning(m) || isToolBackground(m):
		return ToolRunning
	default:
		return ToolDone
	}
}

func toolStateMarker(state ToolState) (toolMarkerShape, Tone) {
	switch state {
	case ToolRunning:
		return toolMarkerSpinner, ToneAccent
	case ToolDone:
		return toolMarkerCheck, ToneSuccess
	case ToolError:
		return toolMarkerAlert, ToneDanger
	default:
		return toolMarkerHollow, ToneNeutral
	}
}

// renderToolChipStatus 渲染工具状态形状及语义色。
func renderToolChipStatus(m Message) {
	shape, tone := toolStateMarker(toolMessageState(m))
	if shape == toolMarkerSpinner {
		LoadingIndicator(nil, "", IconSM, style.Palette.Accent)
		return
	}
	colorFn := ThemeTertiaryText
	switch tone {
	case ToneAccent:
		colorFn = func() style.Color { return style.Palette.Accent }
	case ToneSuccess:
		colorFn = func() style.Color { return style.Palette.Success }
	case ToneDanger:
		colorFn = func() style.Color { return style.Palette.Danger }
	}
	switch shape {
	case toolMarkerHollow:
		ui.Box().Style(style.Width(IconSM), style.Height(IconSM), style.Radius(RadiusPill), style.BorderWidth(Space1/4), style.BorderColor(colorFn))
	case toolMarkerCheck:
		ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(colorFn))
	case toolMarkerAlert:
		ui.Icon(IconAlertTriangle()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(colorFn))
	}
}

// renderToolChipCategoryMark 渲染胶囊里的类别标记：命令用等宽的 $，编辑用笔图标，读取用眼睛图标，
// 搜索用放大镜图标，其余工具用扳手图标。
func renderToolChipCategoryMark(category toolCategory, isCommand bool, fontFam string) {
	if isCommand {
		ui.Text("$").Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
		return
	}
	icon := IconWrench()
	switch category {
	case toolCategoryEdit:
		icon = IconPencilLine()
	case toolCategoryRead:
		icon = IconEye()
	case toolCategorySearch:
		icon = IconGlobe()
	}
	ui.Icon(icon).Style(style.Width(timelineToolRowIconSize), style.Height(timelineToolRowIconSize), style.TextColor(style.Palette.TextMuted))
}

// renderToolChipTitle 渲染工具胶囊的标题：运行中时在标题上扫一道高光。扫光动画与常量
// 统一交给 renderShimmerTitle，与后台任务卡、运行中的回合头共用同一套实现；
// 离开 running / background 状态后高光消失。
func renderToolChipTitle(m Message, fn func() ui.Element) {
	renderToolChipTitleReactive(m.ID, func() bool { return isToolRunning(m) || isToolBackground(m) }, fn)
}

func renderToolChipTitleReactive(msgID string, running func() bool, fn func() ui.Element) ui.Element {
	return renderShimmerTitleReactive("tool-shimmer-"+msgID, locale.T("tlToolShimmer"), running, fn)
}

// toolChipSurface 是可点击工具胶囊的共用外观，普通工具与命令条目都用它。
func toolChipSurface(openFn func() bool) style.Attr {
	return style.Of(
		style.Gap(Space2),
		style.Height(toolChipHeight),
		style.Radius(toolChipHeight/2),
		style.Padding(0, Space3),
		style.Cursor(style.CursorPointer),
		style.Background(func() style.Color {
			if openFn() {
				return ThemeSurfaceRaised()
			}
			return ThemeSurfaceCard()
		}),
		style.When(func() bool { return !openFn() }, style.Hover(style.Background(style.Palette.TextMuted.Alpha(0.14)))),
		style.When(func() bool { return !reduceMotion() }, style.Of(
			motionPressStyle,
			style.Pose(style.Transform{Scale: 1}),
			style.Pressed(style.Scale(0.975)),
		)),
	)
}

// renderToolChip 渲染一个动作胶囊：状态字形、类别标记、短标题、diff 统计与耗时，点击展开或收起这个工具的详情。
// beatTools 是同一节拍里的全部工具，用于保证同一节拍同时只展开一个胶囊。
// 编辑类工具的胶囊本身就是这次改动的开关，它的 Label 用「查看改动 <文件名>」/「收起改动 <文件名>」，
// 其余工具用完整标题（toolCallRowLabel），测试与屏幕阅读器都按它定位。
func renderToolChip(s *chatState, m Message, beatTools []Message) {
	renderToolChipWithSiblings(s, m, func() []Message { return beatTools })
}

func renderToolChipWithSiblings(s *chatState, m Message, siblingsFn func() []Message) {
	c := ui.Current()
	verb, target, detail := toolCallTitle(m)
	// 动词按时态显示：运行中「正在读取」、完成后「已读取」；命令行「$」与未知工具名原样保留。
	verb = toolCallVerb(verb, m)
	cmdInfo := parseCommandToolInfo(m)
	category := classifyToolCategory(toolMessageName(m))
	adds, dels := toolCallDiffStat(m)

	durationTick := ui.NewSignal(0)
	var cancelDurationTick func()
	ui.Effect(func() {
		if cancelDurationTick != nil {
			cancelDurationTick()
			cancelDurationTick = nil
		}
		_ = durationTick.Get()
		if c == nil || (!isToolRunning(m) && !isToolBackground(m)) {
			return
		}
		// 若该消息在当前会话里已停止运行（例如已被新状态替代但旧视图尚未卸载），不再继续安排每秒定时器。
		if s != nil {
			s.mu.Lock()
			stillLive := false
			for i := len(s.messages) - 1; i >= 0; i-- {
				if s.messages[i].ID == m.ID {
					stillLive = isToolRunning(s.messages[i]) || isToolBackground(s.messages[i])
					break
				}
			}
			s.mu.Unlock()
			if !stillLive {
				return
			}
		}
		delay := time.Second - time.Duration(c.Now().UnixNano()%int64(time.Second))
		cancelDurationTick = c.After(delay, func() {
			durationTick.Set(durationTick.Peek() + 1)
		})
	})

	computeDuration := func() (duration string, runStalled bool) {
		_ = durationTick.Get()
		duration = cmdInfo.Duration
		if duration == "" {
			duration = toolElapsedText(m)
		}
		if toolText, stalled := s.runningCommandBadge(c, m); toolText != "" {
			duration, runStalled = toolText, stalled
		}
		if toolText, ok := toolBackgroundBadgeWith(c, m); ok {
			duration = toolText
		}
		return duration, runStalled
	}

	openFn := func() bool {
		if s != nil {
			_ = s.timelineExpandedRevSignal().Get()
		}
		return s.toolMessageExpanded(m)
	}
	failed := isToolFailed(m)

	labelFn := func() string {
		if isFileEditTool(m) {
			label := locale.T("tlViewChanges")
			if openFn() {
				label = locale.T("tlHideChanges")
			}
			if target != "" {
				label += " " + target
			}
			return label
		}
		// provider 给的 intent 说明（ACP title）优先：比只有命令名的正文更能说明这次调用在做什么。
		if title := toolChipProviderTitle(m, classifyToolCategory(toolMessageName(m))); title != "" {
			return title
		}
		return toolCallRowLabel(verb, target, detail)
	}

	var appCfg config.AppearanceConfig
	if st := getChatSettings(s); st != nil {
		appCfg = st.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)

	chipStyle := toolChipSurface(openFn)
	if failed {
		chipStyle = style.Of(chipStyle, style.BorderWidth(1), style.BorderColor(style.Palette.Danger))
	} else if toolMessageState(m) == ToolPending {
		chipStyle = style.Of(chipStyle, style.BorderWidth(1), style.BorderColor(style.Palette.Text.Alpha(toolPendingBorderOpacity)))
	}
	chip := ui.ButtonBase().Key("tool-chip-" + m.ID).
		Style(chipStyle).
		Label(labelFn).
		Tooltip(toolCallRowLabel(verb, target, detail)).
		OnClick(func() {
			var beatTools []Message
			if siblingsFn != nil {
				beatTools = ui.Untrack(siblingsFn)
			}
			s.toggleToolChip(m, beatTools)
		})
	chip.Children(func() {
		renderToolChipStatus(m)
		renderToolChipCategoryMark(category, cmdInfo.IsCommand, fontFam)
		// 运行中的工具在标题上扫一道高光，动词时态也在这里变成「正在读取」这类现在进行时。
		renderToolChipTitle(m, func() ui.Element {
			titleStyle := style.Of(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.SingleLine(true))
			if cmdInfo.IsCommand && !toolChipCommandDescription(m) {
				// 命令文本用等宽字体，和终端的观感保持一致；有 description / provider 标题时是自然语言，用默认字体
				titleStyle = style.Of(titleStyle, style.Font(fontFam))
			}
			return ui.Text(toolChipShortTitle(m, verb, target)).Style(titleStyle)
		})
		if adds > 0 || dels > 0 {
			ui.Row().Key("tool-chip-diff-"+m.ID).Style(style.Gap(Space1), style.Align(style.Center)).Children(func() {
				if adds > 0 {
					ui.Textf("+%d", adds).
						Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Success))
				}
				if dels > 0 {
					ui.Textf("−%d", dels).
						Style(style.Font(fontFam), style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Danger))
				}
			})
		}
		ui.Show(func() bool {
			d, _ := computeDuration()
			return d != ""
		}, func() {
			ui.Text(func() string {
				d, _ := computeDuration()
				return d
			}).Style(
				style.FontSize(scaledFontBind(TypeCaption)),
				style.TextColor(style.Palette.TextMuted.Alpha(0.85)),
				style.When(func() bool { _, stalled := computeDuration(); return stalled }, style.TextColor(style.Palette.Warning)),
			)
		})
	})
}

// timelineGutter 给时间线展开容器左侧加上发丝宽（Hairline）的导引竖线，
// 竖线与正文之间留 Space3 内边距，外侧按 marginLeft 与折叠头对齐。
func timelineGutter(e ui.Element, marginLeft float32) ui.Element {
	st := style.Of(
		style.BorderColor(style.Palette.Border),
		style.Padding(0, 0, 0, Space3),
		style.BorderWidth(0, 0, 0, Hairline),
	)
	if marginLeft > 0 {
		// Width(Fill) 加 MarginLeft 会让元素占宽超出父容器，改用 Auto+Stretch 扣除左外边距。
		st = style.Of(st, style.Width(style.Auto), style.AlignSelf(style.Stretch), style.Margin(0, 0, 0, marginLeft))
	} else {
		st = style.Of(st, style.Width(style.Fill))
	}
	return e.Style(st)
}

// renderToolDetail 渲染一个工具调用的详情区：左侧加发丝导引线的圆角浅底卡片，
// 编辑类工具先在顶部给「收起改动」按钮与这次调用的行级 diff，下面是等宽小号字体的输出正文
// （超过 300 字符时默认折叠，用户可就地展开全文）。
// 工具组里的胶囊详情与未分组的单条工具共用这套渲染。
func renderToolDetail(s *chatState, m Message) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	// 被 hook 拦截/改道的结果末尾会跟一行 [failed]，它只是改道的标记，详情区不显示这一行
	text := m.Text
	if isToolBlockedByHook(m) {
		if idx := strings.LastIndexByte(text, '\n'); idx >= 0 {
			if strings.TrimSpace(text[idx+1:]) == "[failed]" {
				text = text[:idx]
			}
		} else if strings.TrimSpace(text) == "[failed]" {
			text = ""
		}
	}
	diffOpen := isFileEditTool(m) && s.isToolDiffOpen(m.ID)

	var appCfg config.AppearanceConfig
	if st := getChatSettings(s); st != nil {
		appCfg = st.cfg.Appearance
	}
	fontFam := codeFontFamily(appCfg)

	// 详情区卡片的内边距跟界面密度走；outputMax 是正文滚动区的最大高度，紧凑档更矮，避免占满时间线。
	dens := currentDensity(s)
	detailPad := dens.PadX
	outputMax := toolOutputMaxHeight
	if dens.isCompact() {
		outputMax = toolOutputMaxHeightCompact
	}

	timelineGutter(ui.Column().Key("tool-detail-wrap-"+m.ID).Style(style.Width(style.Fill)), Space3).
		Children(func() {
			ui.Column().Key("tool-detail-"+m.ID).
				Style(style.Width(style.Fill), style.Padding(detailPad), style.Radius(RadiusMD), style.Background(style.Palette.Text.Alpha(0.08)), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Gap(Space2)).
				Children(func() {
					if toolMessageState(m) == ToolPending && strings.TrimSpace(m.ToolInput) != "" {
						ui.Text(m.ToolInput).Style(style.Font(fontFam), style.FontSize(scaledCodeFontBind), style.TextColor(style.Palette.TextMuted)).Selectable()
					}
					// 编辑类工具：胶囊展开后直接看到这次改动的行级 diff，顶部保留收起入口
					if diffOpen {
						diffBtnStyle := style.Of(style.Padding(0, Space0), style.Cursor(style.CursorPointer), motionPressStyle)
						if !reduceMotionPeek() {
							diffBtnStyle = style.Of(diffBtnStyle, style.Pressed(style.Scale(0.975)))
						}
						ui.ButtonBase().Key("tool-detail-diff-toggle-" + m.ID).
							Label(locale.T("tlHideChanges")).
							Tooltip(locale.T("tlHideChanges")).
							Style(diffBtnStyle).
							OnClick(func() {
								s.hideToolDetail(m)
							}).
							Children(func() {
								ui.Text(locale.T("tlHideChanges")).
									Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
							})
						if _, ok := s.client.(reviewClient); ok && (m.TurnID != "" || toolEmbeddedDiff(m.Text) == "") {
							renderTimelineReview(s, m)
						} else {
							ui.DynamicOn(func() uint64 {
								if s != nil {
									return s.timelineToolDiffSignal().Get()
								}
								return 0
							}, func(uint64) {
								renderInlineToolDiff(s, m)
							})
						}
					}

					if strings.TrimSpace(m.Text) != "" {
						// 输出正文：等宽小号字，超长时保留前 300 个字符；
						// 正文区限高后可滚动，运行中默认贴底跟随新输出，用户上滚则停止跟随。
						// 拦截标记那行已从 text 去掉；展开全部时仍限制最大字节与行数，避免单次渲染超大文本卡顿。
						foldKey := "tool-output-fold-" + m.ID
						foldedFn := func() bool {
							if s != nil {
								_ = s.timelineExpandedRevSignal().Get()
							}
							s.mu.Lock()
							expanded := s.expandedTool[foldKey]
							s.mu.Unlock()
							_, overFold := truncateFoldPrefix(text, foldRunThreshold)
							return overFold && !expanded
						}
						previewText := func() string {
							preview, _ := truncateFoldPrefix(text, foldRunThreshold)
							if !foldedFn() {
								preview, _ = toolExpandedOutputPreview(m.ID, text)
							}
							return preview
						}
						// 只给超长连续段开 BreakAll，普通输出仍按词换行。
						breakAllFn := func() bool {
							if foldedFn() {
								return false
							}
							_, breakAll := toolExpandedOutputPreview(m.ID, text)
							return breakAll
						}
						st := s.toolOutputScrollStateFor(m.ID)
						ui.Box().Key("tool-output-wrap-" + m.ID).Style(style.Width(style.Fill)).Children(func() {
							sv := ui.ScrollView().Key("tool-output-scroll-"+m.ID).Style(style.Width(style.Fill), style.MaxHeight(outputMax)).TrackScroll(st)
							if isToolRunning(m) && !ui.Untrack(foldedFn) {
								sv.FollowEnd()
							}
							sv.Children(func() {
								ui.Text(previewText).Style(style.Font(fontFam), style.FontSize(scaledCodeFontBind), style.LineHeight(1.4), style.TextColor(style.Palette.TextMuted), style.BreakAll(breakAllFn)).Selectable()
							})
							ui.Show(foldedFn, func() {
								color := style.Palette.Text.Alpha(0.08)
								ui.Box().Key("tool-output-fade-"+m.ID).Style(style.Position(style.Absolute), style.Left(0), style.Right(0), style.Bottom(0), style.Height(toolOutputFadeHeight), ui.GradientFill(&ui.LinearGradient{Angle: 180, From: color.Alpha(0), To: color})).PassThrough(true)
							})
						})
						ui.Show(foldedFn, func() {
							Capsule(CapsuleProps{Text: locale.T("tlExpandAll"), Interactive: true, OnClick: func() {
								s.mu.Lock()
								if s.expandedTool == nil {
									s.expandedTool = make(map[string]bool)
								}
								s.expandedTool[foldKey] = true
								s.expandedRev++
								s.mu.Unlock()
								s.holdChatPlace()
								s.publishTimeline()
								s.invalidate()
							}})
						})
					}
				})
		})
}

const (
	toolOutputExpandedMaxBytes = 200_000
	toolOutputExpandedMaxLines = 4000
	toolOutputMaxUnbrokenRun   = 1024
	toolOutputTruncatedNotice  = "输出过长，已截断"
	toolDiffStatCacheMax       = 1024
	toolExpandedCacheMax       = 128
)

type toolDiffStatCacheKey struct {
	id      string
	textLen int
}

type toolDiffStatCacheEntry struct {
	toolName  string
	toolInput string
	adds      int
	dels      int
}

type toolExpandedCacheKey struct {
	id      string
	textLen int
	locale  string
}

type toolExpandedCacheEntry struct {
	raw      string
	preview  string
	breakAll bool
}

var (
	toolDiffStatCacheMu sync.Mutex
	toolDiffStatCache   = make(map[toolDiffStatCacheKey]toolDiffStatCacheEntry, 128)
	// toolCallDiffStatCompute 供测试计数，验证同一消息连续渲染时 diff 解析只执行一次。
	toolCallDiffStatCompute = toolCallDiffStatUncached

	toolExpandedCacheMu sync.Mutex
	toolExpandedCache   = make(map[toolExpandedCacheKey]toolExpandedCacheEntry, 32)
)

// toolExpandedOutputPreview 返回展开后的输出预览，以及它是否含超长连续段；结果缓存，避免每帧扫描全文。
func toolExpandedOutputPreview(id, text string) (string, bool) {
	if len(text) <= toolOutputMaxUnbrokenRun {
		preview, _ := truncateExpandedToolOutput(text, toolOutputExpandedMaxBytes, toolOutputExpandedMaxLines)
		return preview, false
	}
	key := toolExpandedCacheKey{id: id, textLen: len(text), locale: i18n.Locale()}
	toolExpandedCacheMu.Lock()
	if e, ok := toolExpandedCache[key]; ok && e.raw == text {
		toolExpandedCacheMu.Unlock()
		return e.preview, e.breakAll
	}
	toolExpandedCacheMu.Unlock()

	preview, _ := truncateExpandedToolOutput(text, toolOutputExpandedMaxBytes, toolOutputExpandedMaxLines)
	breakAll := hasLongRun(preview, toolOutputMaxUnbrokenRun)

	toolExpandedCacheMu.Lock()
	if _, exists := toolExpandedCache[key]; !exists && len(toolExpandedCache) >= toolExpandedCacheMax {
		toolExpandedCache = make(map[toolExpandedCacheKey]toolExpandedCacheEntry, 32)
	}
	toolExpandedCache[key] = toolExpandedCacheEntry{raw: text, preview: preview, breakAll: breakAll}
	toolExpandedCacheMu.Unlock()
	return preview, breakAll
}

// hasLongRun 报告 text 是否有超过 maxRun 个 rune 的连续非空白串；这种串按词换行时 Core Text 要耗时数秒。
func hasLongRun(text string, maxRun int) bool {
	run := 0
	for _, r := range text {
		if unicode.IsSpace(r) {
			run = 0
			continue
		}
		run++
		if run > maxRun {
			return true
		}
	}
	return false
}

// truncateFoldPrefix 在未展开时截取前 maxRunes 个字符，避免把整段超长输出转为 []rune。
func truncateFoldPrefix(text string, maxRunes int) (string, bool) {
	if maxRunes <= 0 {
		return "", text != ""
	}
	count := 0
	for i := range text {
		if count == maxRunes {
			return text[:i], true
		}
		count++
	}
	return text, false
}

// truncateExpandedToolOutput 把展开后的工具输出限制在 maxBytes 字节与 maxLines 行以内（按 UTF-8 字符边界截断），
// 超出时在末尾追加一行「输出过长，已截断」。
func truncateExpandedToolOutput(text string, maxBytes, maxLines int) (string, bool) {
	notice := locale.T("tlToolOutputTruncated")
	if maxBytes <= 0 || maxLines <= 0 {
		return notice, true
	}
	noticeSuffix := "\n" + notice
	if len(text) <= maxBytes && strings.Count(text, "\n")+1 <= maxLines {
		return text, false
	}

	bodyMaxBytes := maxBytes - len(noticeSuffix)
	if bodyMaxBytes <= 0 {
		return notice, true
	}

	cut := len(text)
	if cut > bodyMaxBytes {
		cut = bodyMaxBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
	}

	maxBodyLines := maxLines - 1
	if maxBodyLines <= 0 {
		return notice, true
	}
	lines := 1
	for i := 0; i < cut; i++ {
		if text[i] == '\n' {
			if lines >= maxBodyLines {
				cut = i
				break
			}
			lines++
		}
	}
	return text[:cut] + noticeSuffix, true
}

// toolCallDiffStat 返回「这一次」工具调用自身的增删行数，供工具行右侧的差异角标使用。
// 按 m.ID + len(m.Text) 缓存结果（上限 toolDiffStatCacheMax 条），避免每帧重复解析 diff。
func toolCallDiffStat(m Message) (adds, dels int) {
	if m.ID == "" {
		return toolCallDiffStatCompute(m)
	}
	key := toolDiffStatCacheKey{id: m.ID, textLen: len(m.Text)}
	toolDiffStatCacheMu.Lock()
	if e, ok := toolDiffStatCache[key]; ok && e.toolName == m.ToolName && e.toolInput == m.ToolInput {
		toolDiffStatCacheMu.Unlock()
		return e.adds, e.dels
	}
	toolDiffStatCacheMu.Unlock()

	adds, dels = toolCallDiffStatCompute(m)

	toolDiffStatCacheMu.Lock()
	if _, exists := toolDiffStatCache[key]; !exists && len(toolDiffStatCache) >= toolDiffStatCacheMax {
		toolDiffStatCache = make(map[toolDiffStatCacheKey]toolDiffStatCacheEntry, 128)
	}
	toolDiffStatCache[key] = toolDiffStatCacheEntry{
		toolName:  m.ToolName,
		toolInput: m.ToolInput,
		adds:      adds,
		dels:      dels,
	}
	toolDiffStatCacheMu.Unlock()
	return adds, dels
}

// toolCallDiffStatUncached 执行单次工具调用差异统计：
// 只看这次调用的输入（编辑的 old/new 文本、写入内容、补丁正文），或这次调用输出里自带的
// unified diff。取不到就返回 0（不显示），绝不回退到整轮汇总：整轮 diff 是之前所有 edit 行
// 都显示同一对数字（如 +596 −106）的根因——同一文件在一轮里被改多次时，每行拿到的都是
// 该文件在本轮的累计改动；路径提取失败时（例如输入字段写作 "Path"）更是整轮所有文件的合计。
func toolCallDiffStatUncached(m Message) (adds, dels int) {
	if !isFileEditTool(m) {
		return 0, 0
	}
	if raw := toolEmbeddedDiff(m.Text); raw != "" {
		if files, err := git.ParseUnifiedDiff([]byte(raw)); err == nil && len(files) > 0 {
			return diffStatTotals(files)
		}
	}
	fields := toolCallFields(m)
	if len(fields) == 0 {
		return 0, 0
	}
	if patch, ok := toolFieldString(fields, "patch", "input", "diff", "patch_text"); ok {
		if a, d, ok := patchDiffStat(patch); ok {
			return a, d
		}
	}
	oldText, hasOld := toolFieldString(fields, toolCallOldTextKeys...)
	newText, hasNew := toolFieldString(fields, toolCallNewTextKeys...)
	switch {
	case hasOld && hasNew:
		return lineDiffStat(oldText, newText)
	case hasNew:
		return len(splitDiffLines(newText)), 0
	case hasOld:
		return 0, len(splitDiffLines(oldText))
	}
	return 0, 0
}

// splitDiffLines 把文本切成按行的列表：统一 CRLF，忽略结尾换行造成的空行；空文本返回 nil。
func splitDiffLines(text string) []string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if text == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(text, "\n"), "\n")
}

// lineDiffStat 用「去掉公共前缀与后缀行」的近似算法统计一次改动的增删行数：
// 中间不重合的行按纯新增/纯删除计。对单次编辑足够精确，且不需要完整 LCS。
func lineDiffStat(oldText, newText string) (adds, dels int) {
	oldLines := splitDiffLines(oldText)
	newLines := splitDiffLines(newText)
	prefix := 0
	for prefix < len(oldLines) && prefix < len(newLines) && oldLines[prefix] == newLines[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < len(oldLines)-prefix && suffix < len(newLines)-prefix &&
		oldLines[len(oldLines)-1-suffix] == newLines[len(newLines)-1-suffix] {
		suffix++
	}
	return len(newLines) - prefix - suffix, len(oldLines) - prefix - suffix
}

// patchDiffStat 从补丁文本（apply_patch 风格或 unified diff）统计增删行数；没有可识别的改动行时 ok 为 false。
func patchDiffStat(text string) (adds, dels int, ok bool) {
	for _, line := range splitDiffLines(text) {
		switch {
		case strings.HasPrefix(line, "+++"), strings.HasPrefix(line, "---"):
			continue
		case strings.HasPrefix(line, "+"):
			adds++
		case strings.HasPrefix(line, "-"):
			dels++
		}
	}
	return adds, dels, adds > 0 || dels > 0
}

// diffStatTotals 汇总一组文件改动的增删行数。
func diffStatTotals(files []git.FileDiff) (adds, dels int) {
	for _, file := range files {
		for _, hunk := range file.Hunks {
			for _, line := range hunk.Lines {
				switch line.Kind {
				case '+':
					adds++
				case '-':
					dels++
				}
			}
		}
	}
	return adds, dels
}
