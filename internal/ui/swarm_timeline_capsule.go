package mcodeui

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/locale"
)

// 时间轴里的子线程胶囊：主会话的每个 Swarm 子线程渲染成一枚胶囊（头像、名字、状态与耗时）。
// 胶囊按“段”归位：时间线被用户消息与 Swarm 汇报行切成若干段，每段之前插一条胶囊行，
// 段内派出的子线程就留在它执行时所在的位置（下一批汇报行之前），只有最后一段出现在时间线末尾；
// 归属按子线程的 StartedAt 与各段边界的时间实时计算。
// 胶囊内容每帧按 chatState 当前的 SwarmState 渲染，因此会从「运行中」实时变成「已完成」，
// 而不是留在派出那一刻的状态。点胶囊弹出该子线程的汇报内容，并可一键把它的浮窗重新打开。

// swarmCapsuleRowID 是时间线末尾（最后一段）胶囊行的固定 Key；按段归位的行在它后面加边界条目的 id。
const swarmCapsuleRowID = "swarm-timeline-capsules"

const swarmCapsuleChevronSize float32 = 9

// swarmCapsuleBodyRenderHook 在胶囊汇报浮窗重建正文 Markdown 时供测试统计重建次数，正式运行始终为 nil。
var swarmCapsuleBodyRenderHook func()

// swarmCapsuleTurnSpan 描述一条胶囊行负责哪些子线程：StartedAt 落在 [From, Until) 内的子线程归这一行。
// From 为零值表示不设下界（第一段行用它兜住更早启动的子线程）；Latest 为 true 的行代表最后一段，
// 不设上界，并兜住 StartedAt 为零值、无法按时间归入任何段的子线程。
// 上下界由各段边界条目（用户消息或汇报行）的发送时间得到，边界不会随时间移动，所以渲染时只需比对 StartedAt。
type swarmCapsuleTurnSpan struct {
	From   time.Time
	Until  time.Time
	Latest bool
}

// swarmCapsuleRowIDForTurn 返回某个回合的兜底胶囊行 Key：只在边界条目没有 id 时使用，
// 回合号参与 Key，同一回合里的多条行再各自加边界序号。
func swarmCapsuleRowIDForTurn(turnIndex int) string {
	return swarmCapsuleRowID + "-t" + strconv.Itoa(turnIndex)
}

// swarmCapsuleRowKeyFor 返回第 j 个边界之前那条胶囊行的 Key：优先用边界条目自己的 id，
// 这样 Key 跨帧稳定且同帧内唯一；边界没有 id 时退回前一段的回合号加边界序号。
func swarmCapsuleRowKeyFor(turns []swarmCapsuleRowTurn, j int) string {
	if id := strings.TrimSpace(turns[j].itemID); id != "" {
		return swarmCapsuleRowID + "-b-" + id
	}
	return swarmCapsuleRowIDForTurn(turns[j-1].turnIndex) + "-b" + strconv.Itoa(j)
}

// swarmCapsuleRow 构造一条归位到某一段的胶囊行：id 为该行的 Key，turnIndex 为前一段的回合号，
// span 决定渲染时把哪些子线程分到这一行。
func swarmCapsuleRow(id string, turnIndex int, span swarmCapsuleTurnSpan) timelineItem {
	return timelineItem{
		kind:        timelineItemSwarmCapsules,
		id:          id,
		turnIndex:   turnIndex,
		capsuleSpan: span,
	}
}

// swarmCapsulePopoverWidth 是胶囊详情浮窗的卡片宽度：运行中的子线程与已完成的汇报共用。
const swarmCapsulePopoverWidth float32 = 460

// 两类胶囊（运行中的子线程、已完成的汇报）共用同一套外观：主文案与耗时字号取 Type*，
// 行内间距取 Space2，头像直接复用正文的 swarmMentionIconSize()。

// 胶囊浮窗的开合状态，均由 swarmFloatMu 保护（与浮窗状态同一把锁）：
//   - swarmCapsuleOpen 键为 leadID + "|" + bee 标识，值为浮窗是否展开；
//   - swarmCapsuleDiscardBee 记录待二次确认放弃改动的 bee ThreadID。
var (
	swarmCapsuleOpen       = make(map[string]bool)
	swarmCapsuleDiscardBee = make(map[string]string)
)

// appendSwarmCapsuleRow 在时间线末尾追加代表最新回合的子线程胶囊行。
// 该行是一个固定条目：内容由 renderSwarmTimelineCapsules 每帧按当前 Swarm 状态渲染，
// 没有子线程时整行渲染为空（不占高度），因此可以常驻在列表里而不影响布局。
// 它的下界取最后一条按段插好的胶囊行的上界（即最后一个边界的时间，可能是汇报行），
// 加上 Latest 标记后不再设上界，保证每个子线程只出现在一行里。
func appendSwarmCapsuleRow(items []timelineItem) []timelineItem {
	var from time.Time
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].kind == timelineItemSwarmCapsules {
			from = items[i].capsuleSpan.Until
			break
		}
	}
	return append(items, timelineItem{
		kind:        timelineItemSwarmCapsules,
		id:          swarmCapsuleRowID,
		turnIndex:   -1,
		capsuleSpan: swarmCapsuleTurnSpan{From: from, Latest: true},
	})
}

// swarmCapsuleRowTurn 记录一个分段边界（用户消息或 Swarm 汇报行）在时间线里的位置、
// 条目 id、所属回合与发送时间。
type swarmCapsuleRowTurn struct {
	itemIndex int
	itemID    string
	turnIndex int
	startedAt time.Time
}

// swarmCapsuleRowTurns 按时间线顺序取出所有分段边界：用户消息切出一个新回合，
// Swarm 汇报行（timelineItemSwarmReport，由相邻汇报消息合并而成）同样切一段——
// 同一个用户回合里多轮派出的子线程因此各自留在自己那批汇报行之前。
func swarmCapsuleRowTurns(items []timelineItem) []swarmCapsuleRowTurn {
	var turns []swarmCapsuleRowTurn
	for i, item := range items {
		switch item.kind {
		case timelineItemSingle:
			if item.msg.Role != "user" {
				continue
			}
		case timelineItemSwarmReport:
			// 汇报行也是分段边界。
		default:
			continue
		}
		at, _ := messageTime(item.msg)
		turns = append(turns, swarmCapsuleRowTurn{
			itemIndex: i,
			itemID:    item.id,
			turnIndex: item.turnIndex,
			startedAt: at,
		})
	}
	return turns
}

// swarmCapsuleRowBoundary 返回第 j 个边界的时间；该边界没有可用时间戳时
// 向后顺延到最近一个有时间的边界（没有再向前找），让缺失的边界不会把子线程排除在所有行之外。
func swarmCapsuleRowBoundary(turns []swarmCapsuleRowTurn, j int) time.Time {
	for k := j; k < len(turns); k++ {
		if !turns[k].startedAt.IsZero() {
			return turns[k].startedAt
		}
	}
	for k := j - 1; k >= 0; k-- {
		if !turns[k].startedAt.IsZero() {
			return turns[k].startedAt
		}
	}
	return time.Time{}
}

// insertSwarmCapsuleRows 按段把子线程胶囊行插进时间线：除第一个边界外，每个边界条目前插一行，
// 代表上一段派出的子线程，让这一批胶囊留在它执行时的位置（派出它的 lead 回复之后、下一批汇报行之前），
// 而不是全落到时间线最底部。边界包括用户消息与 Swarm 汇报行。
// 行与子线程的归属在渲染时按 StartedAt 与行的区间实时计算（见 swarmTimelineCapsuleData），
// 所以胶囊状态仍每帧刷新；这里只固定各段的边界。
func insertSwarmCapsuleRows(items []timelineItem) []timelineItem {
	turns := swarmCapsuleRowTurns(items)
	if len(turns) < 2 {
		return items
	}
	// 多留 3 个位置：末尾胶囊行、会话用量行与“回复中”指示都在这一步之后追加，
	// 预留后它们都落在同一块内存里，不再一帧把整表反复复制。
	res := make([]timelineItem, 0, len(items)+len(turns)-1+3)
	next := 0
	for i, item := range items {
		if next < len(turns) && i == turns[next].itemIndex {
			if next > 0 {
				prev := turns[next-1]
				// 第一段行不设下界，更早启动的子线程也归它；后续行从上一个边界的时间起算。
				var from time.Time
				if next > 1 {
					from = swarmCapsuleRowBoundary(turns, next-1)
				}
				res = append(res, swarmCapsuleRow(swarmCapsuleRowKeyFor(turns, next), prev.turnIndex, swarmCapsuleTurnSpan{
					From:  from,
					Until: swarmCapsuleRowBoundary(turns, next),
				}))
			}
			next++
		}
		res = append(res, item)
	}
	return res
}

// swarmTimelineCapsuleData 返回某条胶囊行要展示的主会话 ID 与它的子线程列表。
// 当前会话不是主会话（自身就是 bee）、Swarm 未启用或这条行没有归它的子线程时返回空。
// 归属按“状态版本 + 回合区间”缓存：同一版本里每条行只过滤一次，
// 之后每帧直接用缓存，渲染路径不再对每条行全量遍历 bees。
func swarmTimelineCapsuleData(s *chatState, span swarmCapsuleTurnSpan) (string, []SwarmBee) {
	hp := getSwarmPanelState(s)
	if hp == nil {
		return "", nil
	}
	swarmPanelMu.Lock()
	view := hp.viewLocked()
	if len(view.active) == 0 {
		swarmPanelMu.Unlock()
		return "", nil
	}
	if data, ok := view.capsules[span]; ok {
		swarmPanelMu.Unlock()
		return data.leadID, data.bees
	}
	// 计算期间不持锁；回填前再用指针比对确认视图没被换掉。
	swarmPanelMu.Unlock()

	var data swarmCapsuleRowData
	matched := make([]SwarmBee, 0, len(view.active))
	for _, h := range view.active {
		if swarmBeeInCapsuleSpan(h, span) {
			matched = append(matched, h)
		}
	}
	if len(matched) > 0 {
		data = swarmCapsuleRowData{leadID: view.leadID, bees: matched}
	}

	swarmPanelMu.Lock()
	if hp.view == view {
		if view.capsules == nil {
			view.capsules = make(map[swarmCapsuleTurnSpan]swarmCapsuleRowData, 8)
		} else if len(view.capsules) >= swarmCapsuleCacheMax {
			// 回合行数异常多时清空重来，宁可多算一次也不让缓存无限增长。
			view.capsules = make(map[swarmCapsuleTurnSpan]swarmCapsuleRowData, 8)
		}
		view.capsules[span] = data
	}
	swarmPanelMu.Unlock()
	return data.leadID, data.bees
}

// swarmBeeInCapsuleSpan 判断一个子线程是否归这条胶囊行显示：没有 StartedAt 的子线程只落在
// 最新回合行；最新回合行不设上界；其余行必须上界可用且 StartedAt 落在 [From, Until) 内，
// 这样各行的区间互不重叠，同一个子线程不会出现在两行里。
func swarmBeeInCapsuleSpan(h SwarmBee, span swarmCapsuleTurnSpan) bool {
	if h.StartedAt.IsZero() {
		return span.Latest
	}
	if !span.From.IsZero() && h.StartedAt.Before(span.From) {
		return false
	}
	if span.Until.IsZero() {
		return span.Latest
	}
	return h.StartedAt.Before(span.Until)
}

// swarmReportedBeeTimes 返回“已被汇报的子代理名字 -> 汇报消息时间”，按 messagesRev 缓存：
// 胶囊行每帧都要判定哪些子代理的汇报已经出现在时间线里，逐帧重扫全部消息并解析汇报正文是纯浪费。
// 消息时间取不到时记零值，判定时按“只认名字”处理。返回值只读，调用方不得修改。
func (s *chatState) swarmReportedBeeTimes() map[string][]time.Time {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.swarmReportedValid && s.swarmReportedRev == s.messagesRev {
		return s.swarmReportedByName
	}
	reported := make(map[string][]time.Time)
	for _, m := range s.messages {
		if !isSwarmReportMessage(m) {
			continue
		}
		at, _ := messageTime(m)
		_, entries := parseSwarmReportCached(m.ID, m.Text)
		for _, e := range entries {
			if name := strings.TrimSpace(e.Name); name != "" {
				reported[name] = append(reported[name], at)
			}
		}
	}
	s.swarmReportedRev = s.messagesRev
	s.swarmReportedByName = reported
	s.swarmReportedValid = true
	return reported
}

// swarmCapsuleHideReported 过滤掉汇报已经出现在时间线里的子代理：普通会话里子代理完成后，
// 汇报行已经有一枚同名胶囊，胶囊行不必再重复显示同一枚；总管会话的汇报行本身已被隐藏，
// 胶囊行是唯一的展示，原样返回。
func swarmCapsuleHideReported(s *chatState, bees []SwarmBee) []SwarmBee {
	if s == nil || len(bees) == 0 {
		return bees
	}
	if swarmReportMergedIntoLeadCapsule(s, getSwarmPanelState(s)) {
		return bees
	}
	reported := s.swarmReportedBeeTimes()
	if len(reported) == 0 {
		return bees
	}
	var kept []SwarmBee
	for i, bee := range bees {
		if swarmBeeReported(reported, bee) {
			// 有子线程被过滤时才另建切片，全都保留时直接返回原切片，不为每帧多分配一次。
			if kept == nil {
				kept = make([]SwarmBee, 0, len(bees))
				kept = append(kept, bees[:i]...)
			}
			continue
		}
		if kept != nil {
			kept = append(kept, bee)
		}
	}
	if kept == nil {
		return bees
	}
	return kept
}

// swarmBeeReported 判断某个子代理的汇报是否已经在时间线里出现：存在同名汇报消息，
// 且它的时间不早于该子代理的启动时间；子代理没有启动时间时只按名字判定。
// 这样同名子代理在后一轮重新派出（启动晚于旧汇报）时不会被误藏。
func swarmBeeReported(reported map[string][]time.Time, bee SwarmBee) bool {
	name := strings.TrimSpace(bee.Name)
	if name == "" {
		return false
	}
	for _, at := range reported[name] {
		if bee.StartedAt.IsZero() || at.IsZero() || !at.Before(bee.StartedAt) {
			return true
		}
	}
	return false
}

// swarmBeesPending 判断 Swarm 主会话是否还有运行中或排队中的子代理：
// 子代理（bee）自身不算；派发队列里有等待启动的、或任一子代理仍在运行，都算还没结束。
func swarmBeesPending(st SwarmState) bool {
	if st.IsBee {
		return false
	}
	if st.Queued > 0 {
		return true
	}
	for _, h := range st.Bees {
		if h.Status == "running" {
			return true
		}
	}
	return false
}

// swarmTurnEndDeferred 判断某一回合的完成块是否要推迟显示：Swarm 子代理还没回来时，
// 主会话派出子代理后自己这一轮就结束了，此时不该显示「已完成」，只推迟会话最后一轮。
func swarmTurnEndDeferred(s *chatState, turnIndex int) bool {
	if s == nil {
		return false
	}
	view := swarmStateViewFor(s)
	if view == nil || !view.pending {
		return false
	}
	// 最大回合号按消息版本缓存：这行对每个回合完成块都会调一次，
	// 每帧重新扫一遍全部消息是纯浪费。
	return turnIndex >= s.maxMessagesTurn()
}

// swarmCapsuleKey 返回某枚胶囊的稳定 Key：优先用 bee 的会话 ID，
// 没有会话 ID 时带上子线程自己的序号（不是行内下标），保证胶囊换行后 Key 不变，
// 也避免同名或空 ID 的子线程互相覆盖浮窗状态。
func swarmCapsuleKey(leadID string, h SwarmBee, idx int) string {
	id := strings.TrimSpace(h.ThreadID)
	if id == "" {
		id = fmt.Sprintf("#%d", idx)
	}
	return leadID + "|" + id
}

// swarmBeeTaskTitle 将任务标题规整为单行，空白返回空串。
func swarmBeeTaskTitle(task string) string {
	return strings.Join(strings.Fields(task), " ")
}

// swarmBeeDisplayTitle 返回统一的子代理展示主标题：优先任务标题，空时退回花名，再为空时用默认文案。
func swarmBeeDisplayTitle(task, name, fallback string) string {
	if t := swarmBeeTaskTitle(task); t != "" {
		return t
	}
	if n := strings.TrimSpace(name); n != "" {
		return n
	}
	return fallback
}

// swarmBeeStripTooltip 生成浮窗与独立窗口顶栏的悬停提示：包含完整任务标题与花名。
func swarmBeeStripTooltip(h SwarmBee) string {
	task := swarmBeeTaskTitle(h.Task)
	name := strings.TrimSpace(h.Name)
	switch {
	case task != "" && name != "":
		return task + "\n" + name
	case task != "":
		return task
	default:
		return name
	}
}

// buildSwarmCapsuleTooltip 组装胶囊悬停提示：完整任务标题、花名与状态，已完成且带非重名结论时附结论首行。
func buildSwarmCapsuleTooltip(task, name, statusLabel, summary string, isCompleted bool) string {
	task = swarmBeeTaskTitle(task)
	var lines []string
	if task != "" {
		lines = append(lines, task)
	}
	lines = append(lines, name+" · "+statusLabel)
	if isCompleted {
		if headline := swarmReportHeadline(summary); headline != "" && headline != task {
			lines = append(lines, headline)
		}
	}
	return strings.Join(lines, "\n")
}

// swarmCapsuleStatusMark 返回子代理胶囊左侧的状态标记类型：终态返回完成/失败/停止标记，其余沿用圆点。
func swarmCapsuleStatusMark(h SwarmBee) string {
	switch MapSwarmBeeStatus(h) {
	case swarmStatusCompleted:
		return swarmStatusCompleted
	case swarmStatusErrored:
		return swarmStatusErrored
	}
	if strings.EqualFold(strings.TrimSpace(h.Status), "stopped") {
		return "stopped"
	}
	return ""
}

// swarmCapsuleTooltip 返回子代理胶囊的悬停提示（任务标题、花名与状态、结论首行）。
func swarmCapsuleTooltip(h SwarmBee) string {
	status := MapSwarmBeeStatus(h)
	return buildSwarmCapsuleTooltip(h.Task, swarmCapsuleName(h), swarmStatusLabel(status), h.Summary, status == swarmStatusCompleted)
}

// swarmCapsuleName 返回胶囊用的名字：名字缺失时统一退回「子线程」，头像与文案都用它。
func swarmCapsuleName(h SwarmBee) string {
	if name := strings.TrimSpace(h.Name); name != "" {
		return name
	}
	return locale.T("swmBeeThread")
}

// swarmCapsuleTitle 返回胶囊的主文案：优先显示任务标题，缺失时退回「名字 状态」。
func swarmCapsuleTitle(h SwarmBee) string {
	if task := swarmBeeTaskTitle(h.Task); task != "" {
		return task
	}
	return swarmCapsuleName(h) + " " + swarmStatusLabel(MapSwarmBeeStatus(h))
}

// swarmCapsuleElapsed 返回胶囊上的耗时文案：终态子线程取开始到结束，
// 运行中的子线程取开始到当前，拿不到开始时间时返回空串。
func swarmCapsuleElapsed(h SwarmBee) string {
	return swarmCapsuleElapsedAt(h, time.Now())
}

// swarmCapsuleElapsedAt 按指定当前时刻返回胶囊上的耗时文案。
func swarmCapsuleElapsedAt(h SwarmBee, now time.Time) string {
	if d := formatSwarmShortDurationAt(h.StartedAt, h.FinishedAt, now); d != "" {
		return locale.T("swmCapsuleElapsed", "dur", d)
	}
	return ""
}

// swarmCapsuleReport 返回胶囊浮窗要展示的汇报正文：优先用 bee 的汇报摘要（工作汇报），
// 没有时依次退回当前活动与任务目标；都为空时返回空串，浮窗显示「暂无汇报」。
func swarmCapsuleReport(h SwarmBee) string {
	for _, text := range []string{h.Summary, h.Activity, h.Task} {
		if trimmed := strings.TrimSpace(text); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// swarmCapsuleView 是一枚时间线胶囊要展示的内容。运行中的子线程胶囊与已完成的汇报胶囊
// 共用同一套外观（高度、圆角、内边距、头像尺寸与字号），差别只在主文案、状态点颜色与浮窗正文。
type swarmCapsuleView struct {
	Label        string        // 无障碍标签，也用于按标签定位胶囊
	Tooltip      string        // 悬停提示：完整任务标题、花名与状态、结论首行
	Name         string        // 头像里的首字符来源
	Text         string        // 主文案：优先任务标题，无任务时为「花名 状态」
	StatusMark   string        // 终态语义图标（completed/errored/stopped），空串显示圆点
	StatusColor  style.Color   // 状态点颜色
	Tint         style.Color   // 结果底色：成功淡绿、失败淡红，零值表示用默认表面色
	TierName     string        // 档位展示名，为空时不显示档位徽章
	TierColor    style.Color   // 档位徽章的强调色
	TierReadOnly bool          // 档位是否只读，只读时徽章带锁图标
	Elapsed      string        // 耗时文案，为空时不显示
	ElapsedFunc  func() string // 可选的动态耗时函数，运行中子线程每秒刷新
}

// swarmCapsuleTint 根据中文状态词返回胶囊的结果底色：已完成用淡绿色、失败用淡红色，
// 其余状态返回零值表示沿用默认表面色。
func swarmCapsuleTint(status string) style.Color {
	switch strings.TrimSpace(status) {
	case "已完成":
		return style.Palette.Success.Alpha(0.12)
	case "失败":
		return style.Palette.Danger.Alpha(0.12)
	default:
		return style.Color{}
	}
}

// renderSwarmCapsuleFlow 渲染横向流式的胶囊容器：胶囊从左到右排列，放不下时自动换行；
// 运行中的子线程行与已完成的汇报行共用这一套对齐与间距。
func renderSwarmCapsuleFlow(key string, children func()) ui.Element {
	return ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).
		Children(children)
}

// renderSwarmCapsuleButton 用统一的外观渲染一枚时间线胶囊，并挂上应用内详情浮窗。
// 浮窗随时间线滚动同帧跟随，并在胶囊超出时间线净可视区超过一半时自动收起。
// open 由调用方持有并在浮窗开关时更新，body 在浮窗打开时渲染浮窗正文。
func renderSwarmCapsuleButton(s *chatState, key string, view swarmCapsuleView, open *ui.Signal[bool], onDismiss func(), body func()) {
	c := ui.Current()
	isOpen := func() bool { return open != nil && open.Get() }
	var bgAttr style.Attr
	if view.Tint.A > 0 {
		hoverTint := view.Tint
		hoverTint.A = 255
		hoverBg := hoverTint.Alpha(0.2)
		bgAttr = style.Of(
			style.Background(func() style.Color {
				if isOpen() {
					return hoverBg
				}
				return view.Tint
			}),
			style.When(func() bool { return !isOpen() }, style.Hover(style.Background(hoverBg))),
		)
	} else {
		bgAttr = style.Of(
			style.Background(func() style.Color {
				if isOpen() {
					return ThemeSelected()
				}
				return ThemeSurface()
			}),
			style.When(func() bool { return !isOpen() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
		)
	}
	btn := ui.ButtonBase().Key("swarm-capsule-"+key).
		Label(view.Label).
		Style(
			style.MaxWidth(style.Percent(100)), style.Radius(RadiusXL),
			style.Padding(Space1, Space3, Space1, Space3),
			style.BorderWidth(1), style.BorderColor(style.Palette.Border),
			bgAttr,
			composerPressStyle(true),
		).
		OnClick(func() {
			togglePopoverOpen(open)
		})
	if view.Tooltip != "" {
		btn.Tooltip(view.Tooltip)
	}
	focusRing(btn)

	btn.Children(func() {
		ui.Row().Key("swarm-capsule-content-"+key).
			Style(style.MaxWidth(style.Percent(100)), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).
			Children(func() {
				ui.Box().Key("swarm-capsule-avatar-wrap-" + key).Style(style.NoShrink(true)).Children(func() {
					renderSwarmPersonaIcon("swarm-capsule-avatar-"+key, view.Name, scaledFontPeek(12))
				})
				renderSwarmCapsuleStatusMark(key, view.StatusMark, view.StatusColor)
				ui.Text(view.Text).
					Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))

				// 档位徽章紧跟主文案，和 web 端子代理胶囊的信息顺序一致。
				if view.TierName != "" {
					ui.Box().Key("swarm-capsule-tier-wrap-" + key).Style(style.NoShrink(true)).Children(func() {
						renderSwarmTierChipColored("swarm-capsule-tier-"+key, view.TierName, view.TierColor, view.TierReadOnly)
					})
				}
				if view.ElapsedFunc != nil {
					ui.Text(view.ElapsedFunc).
						Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				} else if view.Elapsed != "" {
					ui.Text(view.Elapsed).
						Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
				}
				ui.Icon(IconChevronRight()).Style(style.Width(swarmCapsuleChevronSize), style.Height(swarmCapsuleChevronSize), style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			})
	})

	type swarmCapsuleViewportWatchKey struct {
		open       bool
		scrollY    float32
		scrollMaxY float32
		tlRev      uint64
		viewport   ui.Rect
		winSize    ui.Size
	}
	ui.Watch(func() swarmCapsuleViewportWatchKey {
		k := swarmCapsuleViewportWatchKey{
			open: open != nil && open.Get(),
		}
		if c != nil {
			k.winSize = c.Size().Get()
		}
		if !k.open || s == nil {
			return k
		}
		if s.chatScroll != nil {
			k.scrollY = s.chatScroll.Y()
			k.scrollMaxY = s.chatScroll.MaxY()
		}
		k.tlRev = s.timelineSignal().Get().rev
		k.viewport = s.timelineViewportSignal().Get()
		return k
	}, func(v, prev swarmCapsuleViewportWatchKey) {
		if !v.open || !prev.open || open == nil || s == nil {
			return
		}
		visTop, visBottom, ok := swarmCapsuleNetViewport(s, v.viewport)
		if !ok {
			return
		}
		btnRect := btn.Bounds()
		if btnRect.H <= 0 {
			return
		}
		overlap := min(btnRect.Y+btnRect.H, visBottom) - max(btnRect.Y, visTop)
		if overlap < btnRect.H*0.5 {
			open.Set(false)
		}
	})

	anchoredPopover(btn, anchoredPopoverProps{
		Key:       "swarm-capsule-popover-" + key,
		Open:      open,
		MaxWidth:  swarmCapsulePopoverWidth,
		OnDismiss: onDismiss,
	}, func(panel ui.Element) {
		holdPopoverShortcuts(panel)
		panel.Style(style.FontFeatures("tnum"))
		card := popoverCard(ui.Column().Key("swarm-capsule-popover-card-"+key)).
			Style(style.Width(swarmCapsulePopoverWidth), style.MaxWidth(style.Percent(100)), style.MaxHeight(style.Percent(100)))
		card.Children(body)
	})
}

// swarmCapsuleNetViewport 返回时间线扣除顶栏与底部悬浮输入区后的净可视纵坐标区间。
func swarmCapsuleNetViewport(s *chatState, vp ui.Rect) (top, bottom float32, ok bool) {
	if vp.H > 0 {
		return vp.Y, vp.Y + vp.H, true
	}
	if s == nil {
		return 0, 0, false
	}
	lr := s.chatList.Bounds()
	if lr.H <= 0 {
		return 0, 0, false
	}
	top = lr.Y
	bottom = max(top, lr.Y+lr.H-max(float32(0), s.chatBottomDockHeight()))
	return top, bottom, bottom > top
}

// renderSwarmTimelineCapsules 渲染一条子线程胶囊行：每枚胶囊对应一个子线程，
// 显示头像、名字、当前状态与耗时；点开弹出汇报内容并提供「打开浮窗」按钮。
// rowID 是该行在时间线里的 Key（按段归位的行带边界条目 id），行内 flow 由它区分，
// 避免多条胶囊行的元素 Key 互相覆盖。
func renderSwarmTimelineCapsules(s *chatState, rowID, leadID string, bees []SwarmBee) {
	if len(bees) == 0 {
		return
	}
	renderSwarmCapsuleFlow(rowID+"-row", func() {
		for _, h := range bees {
			renderSwarmCapsule(s, leadID, h, swarmCapsuleKey(leadID, h, h.Index))
		}
	})
}

// renderSwarmCapsuleStatusMark 渲染胶囊左侧的状态标识：终态渲染圆底对勾/叉/方块，其余保留圆点。
func renderSwarmCapsuleStatusMark(key, mark string, statusColor style.Color) {
	const markSize float32 = 12
	const iconSize float32 = 8
	const stopSize float32 = 5
	switch mark {
	case swarmStatusCompleted:
		ui.Box().Key("swarm-capsule-dot-"+key).
			Style(style.Width(markSize), style.Height(markSize), style.Radius(RadiusPill), style.Background(style.Palette.Success), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			Children(func() {
				ui.Icon(IconCheck()).Style(style.Width(iconSize), style.Height(iconSize), style.TextColor(style.Palette.AccentText))
			})
	case swarmStatusErrored:
		ui.Box().Key("swarm-capsule-dot-"+key).
			Style(style.Width(markSize), style.Height(markSize), style.Radius(RadiusPill), style.Background(style.Palette.Danger), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			Children(func() {
				ui.Icon(IconX()).Style(style.Width(iconSize), style.Height(iconSize), style.TextColor(style.Palette.AccentText))
			})
	case "stopped":
		ui.Box().Key("swarm-capsule-dot-"+key).
			Style(style.Width(markSize), style.Height(markSize), style.Radius(RadiusPill), style.Background(style.Palette.Warning), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).
			Children(func() {
				ui.Box().Key("swarm-capsule-stop-"+key).
					Style(style.Width(stopSize), style.Height(stopSize), style.Radius(RadiusXS), style.Background(style.Palette.AccentText))
			})
	default:
		ui.Box().Key("swarm-capsule-dot-"+key).
			Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(statusColor), style.NoShrink(true))
	}
}

// swarmCapsuleAppearanceKey 记录决定胶囊按钮外观的字段，用于隔绝 Activity、ToolCalls、Tokens 变化。
type swarmCapsuleAppearanceKey struct {
	name         string
	title        string
	tooltip      string
	statusMark   string
	beeStatus    string
	reportStatus string
	tier         string
	readOnly     bool
	startedZero  bool
	startedNano  int64
	finishedNil  bool
	finishedZero bool
	finishedNano int64
}

// swarmCapsuleHeaderKey 记录胶囊浮窗顶栏的构建依赖，仅在元信息变动时重建顶栏。
type swarmCapsuleHeaderKey struct {
	name              string
	tier              string
	readOnly          bool
	beeStatus         string
	provider          string
	model             string
	directModel       bool
	readOnlyViolation bool
	toolCalls         int
	fileCount         int
	startedZero       bool
	startedNano       int64
	finishedNil       bool
	finishedZero      bool
	finishedNano      int64
}

// swarmCapsuleBodyKey 记录胶囊浮窗正文（任务引用、汇报 Markdown、合并错误）的构建依赖，
// 隔绝工具计数、耗时的波动，避免正文中 Markdown 随轮询反复重建与重排版。
type swarmCapsuleBodyKey struct {
	task       string
	report     string
	mergeError string
}

// renderSwarmCapsule 渲染单枚子线程胶囊及其汇报浮窗：外观与已完成的汇报胶囊完全一致，
// 只有状态点颜色、主文案与浮窗正文不同。
func renderSwarmCapsule(s *chatState, leadID string, h SwarmBee, key string) {
	c := ui.Current()
	swarmFloatMu.Lock()
	opened := swarmCapsuleOpen[key]
	swarmFloatMu.Unlock()

	openSig := ui.NewSignal(opened)
	discardOpen := ui.NewSignal(false)
	ui.Watch(openSig.Get, func(on, _ bool) {
		swarmFloatMu.Lock()
		swarmCapsuleOpen[key] = on
		swarmFloatMu.Unlock()
	})

	threadID := strings.TrimSpace(h.ThreadID)
	latestBee := func() SwarmBee {
		if s == nil {
			return h
		}
		_ = swarmStateSignal(s).Get()
		if threadID == "" {
			return h
		}
		view := swarmStateViewFor(s)
		if view == nil {
			return h
		}
		for _, cur := range view.active {
			if strings.TrimSpace(cur.ThreadID) == threadID {
				return cur
			}
		}
		return h
	}

	appearanceKey := ui.NewMemo(func() swarmCapsuleAppearanceKey {
		cur := latestBee()
		var startedNano int64
		if !cur.StartedAt.IsZero() {
			startedNano = cur.StartedAt.UnixNano()
		}
		finishedNil := cur.FinishedAt == nil
		finishedZero := finishedNil || cur.FinishedAt.IsZero()
		var finishedNano int64
		if !finishedZero {
			finishedNano = cur.FinishedAt.UnixNano()
		}
		return swarmCapsuleAppearanceKey{
			name:         swarmCapsuleName(cur),
			title:        swarmCapsuleTitle(cur),
			tooltip:      swarmCapsuleTooltip(cur),
			statusMark:   swarmCapsuleStatusMark(cur),
			beeStatus:    MapSwarmBeeStatus(cur),
			reportStatus: swarmReportStatusText(cur.Status),
			tier:         cur.Tier,
			readOnly:     cur.ReadOnly,
			startedZero:  cur.StartedAt.IsZero(),
			startedNano:  startedNano,
			finishedNil:  finishedNil,
			finishedZero: finishedZero,
			finishedNano: finishedNano,
		}
	})

	ui.DynamicOn(appearanceKey.Get, func(_ swarmCapsuleAppearanceKey) {
		cur := ui.Untrack(latestBee)
		// 档位展示名留空时不显示徽章；档位 ID 为空则不会有徽章。
		tierName := ""
		if cur.Tier != "" {
			tierName = swarmTierName(s, cur.Tier)
		}
		beeStatus := MapSwarmBeeStatus(cur)
		var elapsed string
		var elapsedFunc func() string
		if !cur.StartedAt.IsZero() && (cur.FinishedAt == nil || cur.FinishedAt.IsZero()) && c != nil {
			tick := timelineSecond(c)
			elapsedFunc = func() string {
				return swarmCapsuleElapsedAt(cur, tick.Get())
			}
		} else {
			elapsed = swarmCapsuleElapsed(cur)
		}
		renderSwarmCapsuleButton(s, key, swarmCapsuleView{
			Label:        locale.T("swmCapsuleLabel", "name", swarmBeeDisplayTitle(cur.Task, cur.Name, locale.T("swmBeeThread")), "status", swarmStatusLabel(beeStatus)),
			Tooltip:      swarmCapsuleTooltip(cur),
			Name:         swarmCapsuleName(cur),
			Text:         swarmCapsuleTitle(cur),
			StatusMark:   swarmCapsuleStatusMark(cur),
			StatusColor:  swarmStatusColor(beeStatus),
			Tint:         swarmCapsuleTint(swarmReportStatusText(cur.Status)),
			TierName:     tierName,
			TierColor:    swarmTierColor(cur.Tier),
			TierReadOnly: cur.ReadOnly,
			Elapsed:      elapsed,
			ElapsedFunc:  elapsedFunc,
		}, openSig, nil, func() {
			bodyKey := "swarm-capsule-popover-body-" + key
			renderSwarmReportPopoverLayout(bodyKey, bodyKey+"-scroll", func() {
				headerKeyMemo := ui.NewMemo(func() swarmCapsuleHeaderKey {
					cur := latestBee()
					var startedNano int64
					if !cur.StartedAt.IsZero() {
						startedNano = cur.StartedAt.UnixNano()
					}
					finishedNil := cur.FinishedAt == nil
					finishedZero := finishedNil || cur.FinishedAt.IsZero()
					var finishedNano int64
					if !finishedZero {
						finishedNano = cur.FinishedAt.UnixNano()
					}
					return swarmCapsuleHeaderKey{
						name:              swarmCapsuleName(cur),
						tier:              cur.Tier,
						readOnly:          cur.ReadOnly,
						beeStatus:         MapSwarmBeeStatus(cur),
						provider:          strings.TrimSpace(cur.Provider),
						model:             strings.TrimSpace(cur.Model),
						directModel:       cur.DirectModel,
						readOnlyViolation: cur.ReadOnlyViolation,
						toolCalls:         cur.ToolCalls,
						fileCount:         len(cur.ChangedFiles),
						startedZero:       cur.StartedAt.IsZero(),
						startedNano:       startedNano,
						finishedNil:       finishedNil,
						finishedZero:      finishedZero,
						finishedNano:      finishedNano,
					}
				})
				bodyKeyMemo := ui.NewMemo(func() swarmCapsuleBodyKey {
					cur := latestBee()
					return swarmCapsuleBodyKey{
						task:       cur.Task,
						report:     swarmCapsuleReport(cur),
						mergeError: strings.TrimSpace(cur.MergeError),
					}
				})
				ui.DynamicOn(headerKeyMemo.Get, func(_ swarmCapsuleHeaderKey) {
					headerBee := ui.Untrack(latestBee)
					renderSwarmCapsuleHeaderWithTick(s, headerBee, key, c)
				})
				ui.DynamicOn(bodyKeyMemo.Get, func(bk swarmCapsuleBodyKey) {
					if swarmCapsuleBodyRenderHook != nil {
						swarmCapsuleBodyRenderHook()
					}
					ui.Column().Key(bodyKey+"-content").
						Style(style.Width(style.Fill), style.Padding(Space4, Space5, Space5, Space5), style.Gap(Space3)).
						Children(func() {
							renderSwarmReportTaskQuote("swarm-capsule-task-"+key, bk.task)
							if bk.report == "" {
								ui.Text(locale.T("swmNoReport")).
									Style(style.FontSize(scaledFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
							} else {
								ui.Column().Key("swarm-capsule-report-"+key).
									Style(style.Width(style.Fill), style.Gap(Space2)).
									Children(func() {
										// 汇报正文按 Markdown 渲染（粗体、列表、表格、行内代码都还原）：
										// 静态整段呈现，字号与原来的正文一致，Markdown 视图自带选区复制。
										renderSwarmReportSplitMarkdown("capsule|"+key, bk.report, func(text string) {
											themedMarkdownBlock(func() {
												markdown.View(text, swarmReportMarkdownOptions(s, TypeFootnote))
											})
										})
									})
							}
							if bk.mergeError != "" {
								ui.Text(locale.T("swmMergeErrorLine", "err", bk.mergeError)).
									Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
							}
						})
				})
			}, func() {
				actionBee := ui.Untrack(latestBee)
				renderSwarmCapsuleActions(s, leadID, actionBee, key, func() {
					openSig.Set(false)
					swarmFloatMu.Lock()
					swarmCapsuleOpen[key] = false
					swarmFloatMu.Unlock()
					if s != nil {
						invalidateSwarmState(s)
					}
				}, false, discardOpen)
			})
		})
	})
	renderSwarmCapsuleDiscardConfirm(s, key, discardOpen)
}

// renderSwarmCapsuleHeader 渲染浮窗头部：头像、名字与档位徽章、状态统计行与模型标签，全宽展示不截断。
func renderSwarmCapsuleHeader(s *chatState, h SwarmBee, key string) {
	renderSwarmCapsuleHeaderWithTick(s, h, key, nil)
}

func renderSwarmCapsuleHeaderWithTick(s *chatState, h SwarmBee, key string, hostCtx *ui.Context) {
	beeStatus := MapSwarmBeeStatus(h)
	tierName := ""
	if h.Tier != "" {
		tierName = swarmTierName(s, h.Tier)
	}
	model := strings.TrimSpace(h.Model)
	if model != "" && strings.TrimSpace(h.Provider) != "" {
		prov := strings.TrimSpace(h.Provider)
		if s != nil {
			prov = s.providerDisplayName(prov)
		}
		model = prov + "/" + model
	}
	violation := ""
	if h.ReadOnlyViolation {
		violation = locale.T("swmReadOnlyViolationTip")
	}
	var dur string
	var durFunc func() string
	if !h.StartedAt.IsZero() && (h.FinishedAt == nil || h.FinishedAt.IsZero()) && hostCtx != nil {
		tick := timelineSecond(hostCtx)
		started := h.StartedAt
		durFunc = func() string {
			return formatSwarmDurationAt(started, nil, tick.Get())
		}
	} else {
		dur = formatSwarmDuration(h.StartedAt, h.FinishedAt)
	}
	renderSwarmReportPopoverHeader(swarmReportPopoverHeaderProps{
		KeyPrefix: "swarm-capsule-header-" + key,
		Name:      swarmCapsuleName(h),
		Avatar: func() {
			renderSwarmGlyph("capsule-pop-"+key, h, swarmReportPopoverAvatarSize)
		},
		TierColor:    swarmTierColor(h.Tier),
		TierName:     tierName,
		TierReadOnly: h.ReadOnly,
		Status:       swarmStatusLabel(beeStatus),
		StatusColor:  swarmStatusColor(beeStatus),
		Duration:     dur,
		DurationFunc: durFunc,
		ToolCalls:    h.ToolCalls,
		FileCount:    len(h.ChangedFiles),
		Model:        model,
		DirectModel:  h.DirectModel,
		Violation:    violation,
	})
}

// renderSwarmCapsuleOpenFloatButton 渲染底部固定操作栏中的「打开浮窗」「查看会话」「停止/放弃改动」「复制汇报」按钮：
// 点击「打开浮窗」解除浮窗关闭记录并选中该子线程；点击「查看会话」跳转至子线程完整会话。
func renderSwarmCapsuleOpenFloatButton(s *chatState, leadID string, h SwarmBee, key string, onOpened func()) {
	renderSwarmCapsuleActions(s, leadID, h, key, onOpened, true, ui.NewSignal(false))
}

func renderSwarmCapsuleActions(s *chatState, leadID string, h SwarmBee, key string, onOpened func(), inlineConfirm bool, discardOpen *ui.Signal[bool]) {
	if s != nil {
		s.bindUIContext(ui.Current())
	}
	beeThreadID := strings.TrimSpace(h.ThreadID)
	report := swarmCapsuleReport(h)
	ui.Row().Key("swarm-capsule-actions-"+key).
		Style(style.Grow(1), style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2), style.NoShrink(true)).
		Children(func() {
			openFloatLabel := locale.T("swmOpenFloat")
			Button(ButtonOpts{
				Key:     "swarm-capsule-open-float-" + key,
				Icon:    IconPanelLeft(),
				Text:    openFloatLabel,
				Label:   openFloatLabel,
				Tooltip: locale.T("swmOpenFloatTip"),
				Variant: ButtonSecondary,
				Size:    ControlSM,
				OnClick: func() {
					if leadID == "" {
						return
					}
					if onOpened != nil {
						onOpened()
					}
					openSwarmFloatForBee(leadID, h.ThreadID)
					markSwarmFailedBeeSeen(s, leadID, h)
					if s != nil {
						invalidateSwarmState(s)
					}
				},
			})

			if beeThreadID != "" {
				viewChatLabel := locale.T("swmViewChat")
				Button(ButtonOpts{
					Key:     "swarm-capsule-open-thread-" + key,
					Icon:    IconExternalLink(),
					Text:    viewChatLabel,
					Label:   viewChatLabel,
					Tooltip: locale.T("swmViewChatTip"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					OnClick: func() {
						if onOpened != nil {
							onOpened()
						}
						if leadID != "" {
							markSwarmFailedBeeSeen(s, leadID, h)
						}
						if s != nil && s.client != nil {
							s.selectThread(beeThreadID)
						}
					},
				})
			}

			if s != nil && beeThreadID != "" {
				if h.Status == "running" {
					stopBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("stop:" + h.ThreadID) }
					stopLabel := locale.T("swmStopAction")
					Button(ButtonOpts{
						Key:      "swarm-capsule-stop-" + key,
						Text:     stopLabel,
						Label:    stopLabel,
						Tooltip:  locale.T("swmStopActionTip"),
						Variant:  ButtonDanger,
						Size:     ControlSM,
						Disabled: stopBusy,
						Loading:  stopBusy,
						OnClick: func() {
							s.stopSwarmBee(h.ThreadID)
						},
					})
				} else if h.PendingMerge && h.ReviewState != "running" {
					if h.ReviewState == "needs_human" {
						approveBusy := func() bool { _ = swarmStateSignal(s).Get(); return s.swarmActionBusy("approve:" + h.ThreadID) }
						approveLabel := locale.T("swmApproveMerge")
						Button(ButtonOpts{
							Key:      "swarm-capsule-approve-" + key,
							Text:     approveLabel,
							Label:    approveLabel,
							Variant:  ButtonPrimary,
							Size:     ControlSM,
							Disabled: approveBusy,
							Loading:  approveBusy,
							OnClick: func() {
								s.approveSwarmCapsuleMerge(leadID, h.ThreadID)
							},
						})
					}
					discardLabel := locale.T("swmDiscardChanges")
					Button(ButtonOpts{
						Key:     "swarm-capsule-discard-" + key,
						Text:    discardLabel,
						Label:   discardLabel,
						Variant: ButtonDanger,
						Size:    ControlSM,
						OnClick: func() {
							swarmFloatMu.Lock()
							swarmCapsuleDiscardBee[key] = h.ThreadID
							swarmFloatMu.Unlock()
							discardOpen.Set(true)
							if onOpened != nil {
								onOpened()
							}
							invalidateSwarmState(s)
						},
					})
				}
			}

			if report != "" {
				ui.Box().Key("swarm-capsule-actions-spacer-" + key).Style(style.Grow(1))
				renderSwarmReportCopyTextButton(s, "swarm-capsule-"+key, report)
			}
		})
	if inlineConfirm {
		renderSwarmCapsuleDiscardConfirm(s, key, discardOpen)
	}
}

// renderSwarmCapsuleDiscardConfirm 渲染胶囊底栏「放弃改动」的二次确认弹窗，复用合并审查器的确认文案与流程。
func renderSwarmCapsuleDiscardConfirm(s *chatState, key string, open *ui.Signal[bool]) {
	if s == nil {
		return
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:          "swarm-capsule-discard-confirm-" + key,
		Open:         open,
		Tone:         ConfirmDanger,
		Title:        locale.T("swmDiscardChangesTitle"),
		Body:         locale.T("swmDiscardChangesBody"),
		ConfirmLabel: locale.T("swmDiscardChanges"),
		CancelLabel:  locale.T("commonCancel"),
		OnConfirm: func() {
			open.Set(false)
			swarmFloatMu.Lock()
			beeID := swarmCapsuleDiscardBee[key]
			delete(swarmCapsuleDiscardBee, key)
			swarmFloatMu.Unlock()
			invalidateSwarmState(s)
			if beeID != "" {
				s.discardSwarmMerge(beeID)
			}
		},
		OnCancel: func() {
			open.Set(false)
			swarmFloatMu.Lock()
			delete(swarmCapsuleDiscardBee, key)
			swarmFloatMu.Unlock()
			invalidateSwarmState(s)
		},
	})
}

// approveSwarmCapsuleMerge 批准胶囊对应的 bee 合并：使用胶囊自带的 leadID 和独立的忙碌态键，
// 避免依赖合并审查面板的选中状态与错误栏。
func (s *chatState) approveSwarmCapsuleMerge(leadID, beeID string) {
	if s == nil || s.client == nil || beeID == "" {
		return
	}
	if leadID == "" {
		leadID = s.swarmTargetLeadID()
	}
	if leadID == "" {
		return
	}

	actionKey := "approve:" + beeID
	if !s.beginSwarmAction(actionKey) {
		return
	}
	go func(lid, hid string) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		defer s.endSwarmAction(actionKey)

		err := s.client.ApproveSwarmMerge(ctx, lid, hid)
		if err != nil {
			s.setToast(locale.T("swmErrApproveMerge", "err", err.Error()))
		}
		s.refreshSwarm()
	}(leadID, beeID)
}
