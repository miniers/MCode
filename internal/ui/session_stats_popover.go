package mcodeui

import (
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/harness"
	"mcode/internal/locale"
)

const (
	// sessionStatsMinWidth 是浮层卡片的最小宽度。
	sessionStatsMinWidth float32 = 240
	// sessionStatsMaxWidth 是浮层卡片的最大宽度。
	sessionStatsMaxWidth float32 = 330
)

func sessionStatsOpenSignal(s *chatState) *ui.Signal[bool] {
	s.mu.Lock()
	defer s.mu.Unlock()
	pub := &s.sessionStatsOpenPub
	if pub.sig == nil {
		*pub = newComparableSnapPub(s.sessionStatsIsOpen)
	}
	return pub.sig
}

func sessionStatsOpen(s *chatState) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sessionStatsIsOpen
}

// setSessionStatsOpen 写入指定窗口的会话统计浮层开合状态。
func setSessionStatsOpen(s *chatState, open bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.sessionStatsIsOpen == open {
		s.mu.Unlock()
		return
	}
	s.sessionStatsIsOpen = open
	pub := &s.sessionStatsOpenPub
	hasSignal := pub.sig != nil
	seq := pub.nextLocked()
	s.mu.Unlock()
	if hasSignal {
		pub.post(s, seq, open)
	}
}

// sessionStatsRowInComposer 判断「会话统计」按钮是否由输入框上方的改动行承载：
// 有改动、没有排队消息、且不是浮动面板里的嵌套输入框时由改动行渲染，时间线底部整行跳过，
// 保证底部只占一行。没有满足条件时统计按钮落在时间线底部的统计行里。
func sessionStatsRowInComposer(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	_, _, files, ok := threadChangeStatsFor(s, threadID)
	if !ok || files == 0 {
		return false
	}
	s.mu.Lock()
	embedded := s.embeddedBee
	queued := len(s.queue[threadID])
	s.mu.Unlock()
	return !embedded && queued == 0
}

// sessionStatsHasUsage 判断该会话是否值得显示「会话统计」入口：有 token 用量，或任一回合上报过花费。
// ACP 只报 cost 不报 token 时（input/output 全 0，cost 非 0）也要能看到花费，否则入口永远不出现。
func sessionStatsHasUsage(u ThreadUsage) bool {
	if u.Total.Input+u.Total.Output > 0 {
		return true
	}
	for _, turn := range u.Turns {
		if turn.CostUSD > 0 {
			return true
		}
	}
	return false
}

// renderSessionStatsButton 渲染底部紧凑的「会话统计」文字按钮，点击展开完整会话统计浮层；
// 浮层由 appFlyoutPopover 承载。
func renderSessionStatsButton(s *chatState, threadID, key string) {
	renderSessionStatsButtonFloating(s, threadID, key, false)
}

func renderSessionStatsButtonFloating(s *chatState, threadID, key string, floating bool) {
	c := ui.Current()
	openSig := sessionStatsOpenSignal(s)
	bgAttr := composerHoverBgBind(openSig.Get)
	if floating {
		bgAttr = style.Of(
			style.Background(func() style.Color {
				surf := ThemeSurface()
				if openSig.Get() {
					return buttonOverlay(surf, ThemeHover())
				}
				return surf
			}),
			style.Hover(style.Background(style.Palette.SurfaceHover)),
		)
	}
	btn := ui.ButtonBase().Key(key+"-stats-btn").
		Label(locale.T("tlStatsTitle")).
		Tooltip(locale.T("tlStatsTooltip")).
		Style(style.Height(ControlSM), style.Radius(RadiusLG), style.Padding(Space0, Space3), composerPressStyle(true), bgAttr).
		OnClick(func() {
			setSessionStatsOpen(s, !sessionStatsOpen(s))
		})
	btn.Children(func() {
		ui.Row().Key(key+"-stats-btn-content").
			Style(style.Gap(Space1), style.Align(style.Center)).
			Children(func() {
				ui.Icon(IconLayoutDashboard()).Style(style.Width(inlineIconSize), style.Height(inlineIconSize), style.TextColor(style.Palette.TextMuted))
				ui.Text(locale.T("tlStatsTitle")).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
			})
	})

	background := style.Palette.Inverse
	native := isAppFlyoutServices(c)
	appFlyoutPopover(key+"-stats-popover", btn, openSig, func() {
		setSessionStatsOpen(s, false)
	}, appFlyoutProps{Width: int(sessionStatsMaxWidth), Background: &background}, func() {
		ui.Show(openSig.Get, func() {
			renderSessionStatsPopover(s, threadID, key, native)
		})
	})
}

// sessionStatsSummary 是会话统计浮层展示的一组数字，全部由已持久化的用量与消息推导。
type sessionStatsSummary struct {
	usage         ThreadUsage
	turns         int
	requests      int
	toolCalls     int
	topTools      []ToolCallCount
	totalDuration time.Duration
	// liveDuration 只供「总用时」展示：已完成轮次累计加上当前主回合的实时时长；
	// liveRunning 为真时每秒刷新。平均响应与输出速度仍用 totalDuration。
	liveDuration time.Duration
	liveRunning  bool
	avgResponse  time.Duration
	speed        string
	// speedSamples 是速度统计用的有效请求样本数，0 表示后端未提供样本（速度按整轮口径）。
	speedSamples int
	cacheHit     string
	changedFiles int
	additions    int
	deletions    int
	hasChanges   bool
	bees         int
	beeTokens    int
	beeToolCalls int
	costUSD      float64
	hasCost      bool
	// costReported 表示累计花费来自后端按轮上报的金额；为假时是按目录参考价估算。
	costReported bool
	// beeCostUSD 是各 bee 会话自己上报的花费合计（美元）。
	beeCostUSD float64
}

func cloneTokenUsage(u TokenUsage) TokenUsage {
	u.Requests = slices.Clone(u.Requests)
	return u
}

func cloneThreadUsage(u ThreadUsage) ThreadUsage {
	out := u
	out.Total = cloneTokenUsage(u.Total)
	out.TopTools = slices.Clone(u.TopTools)
	if u.Turns != nil {
		out.Turns = make(map[int]TokenUsage, len(u.Turns))
		for k, v := range u.Turns {
			out.Turns[k] = cloneTokenUsage(v)
		}
	}
	return out
}

func cloneProviders(providers []ProviderInfo) []ProviderInfo {
	if providers == nil {
		return nil
	}
	out := make([]ProviderInfo, len(providers))
	for i, p := range providers {
		if p.Models != nil {
			models := make([]ModelInfo, len(p.Models))
			for j, m := range p.Models {
				m.Efforts = slices.Clone(m.Efforts)
				if m.Cost != nil {
					cost := *m.Cost
					m.Cost = &cost
				}
				models[j] = m
			}
			p.Models = models
		}
		out[i] = p
	}
	return out
}

// collectSessionStats 汇总会话统计：用量来自 ThreadUsage，时长优先取后端记录的每轮耗时、
// 缺失时用消息时间戳推导，速度优先用各轮的逐请求样本，改动取改动统计缓存，
// 子代理取 Swarm 面板状态，费用按模型参考价估算。
func collectSessionStats(s *chatState, threadID string, now time.Time) sessionStatsSummary {
	var st sessionStatsSummary
	if s == nil {
		return st
	}
	s.mu.Lock()
	st.usage = cloneThreadUsage(s.threadUsage)
	provider, model := threadAgentLocked(s, threadID)
	providers := cloneProviders(s.providers)
	st.totalDuration = sessionDurationForTurns(s.messages, st.usage.Turns)
	start, running := sessionLiveTurnLocked(s, threadID)
	if running {
		// 当前轮的贡献整体换成实时值：先从副本里去掉这一轮的消息与用量再累计，
		// 避免旧算法可能已通过 usage/消息回退把它计入后再加 now-start 造成双计。
		msgs := make([]Message, 0, len(s.messages))
		for _, m := range s.messages {
			if m.TurnIndex == start.index && (m.TurnID == start.id || m.TurnID == "" || start.id == "") {
				continue
			}
			msgs = append(msgs, m)
		}
		usage := make(map[int]TokenUsage, len(st.usage.Turns))
		for index, u := range st.usage.Turns {
			if index != start.index {
				usage[index] = u
			}
		}
		st.liveDuration = sessionDurationForTurns(msgs, usage) + max(0, now.Sub(start.at))
		st.liveRunning = true
	} else {
		st.liveDuration = st.totalDuration
	}
	s.mu.Unlock()

	st.turns = len(st.usage.Turns)
	st.requests = st.usage.Requests
	st.toolCalls = st.usage.ToolCalls
	st.topTools = st.usage.TopTools
	if st.totalDuration > 0 {
		if st.requests > 0 {
			st.avgResponse = st.totalDuration / time.Duration(st.requests)
		} else if st.turns > 0 {
			st.avgResponse = st.totalDuration / time.Duration(st.turns)
		}
	}
	if stats, ok := requestSpeedStatsFor(sessionSpeedSamples(st.usage.Turns)); ok {
		st.speed = formatRequestSpeedShort(stats)
		st.speedSamples = stats.n
	} else {
		st.speed = formatTokensPerSecond(int(st.usage.Total.Output), st.totalDuration)
	}
	// 缓存命中率与会话统计浮层、完成行 Tooltip 共用同一口径：缓存 / 输入（输入已含缓存）。
	st.cacheHit = turnCacheHitRate(st.usage.Total)

	if add, del, files, ok := threadChangeStatsFor(s, threadID); ok {
		st.additions, st.deletions, st.changedFiles = add, del, files
		st.hasChanges = files > 0
	}

	if hp := getSwarmPanelState(s); hp != nil {
		swarmPanelMu.Lock()
		for _, h := range hp.state.Bees {
			st.bees++
			st.beeTokens += h.Tokens
			st.beeToolCalls += h.ToolCalls
			st.beeCostUSD += h.CostUSD
		}
		swarmPanelMu.Unlock()
	}

	st.costUSD, st.costReported, st.hasCost = sessionStatsCost(st.usage, providers, provider, model)
	// bee 是独立会话，各自上报自己的花费，不并入主会话的累计值；有上报时加进总计。
	// 主会话是目录价估算时总计仍是估算（保留「≈」），只有主会话本身是上报值或没有花费时才算上报。
	if st.beeCostUSD > 0 {
		st.costUSD += st.beeCostUSD
		st.costReported = st.costReported || !st.hasCost
		st.hasCost = true
	}
	return st
}

// sessionStatsCost 算整场会话的累计花费（美元）。上报金额的语义按协议分两种：
// ACP（含内置 droid 与自定义 agent）与 claude 报的是同一个 CLI 进程/会话内的累计花费，
// 每轮落库的是同一个递增数字（见 ACP 规范 "Session Context Size and Cost"），逐轮相加会
// 重复计费——实测一个 11 轮的 maki 会话真实约 7.4 美元会被算成 44.5；但进程重开后累计值
// 会从 0 重新开始，所以按轮次升序分段求和（harness.CumulativeCostUSD）；pi、omp 报的是
// 本轮内各请求之和，可以直接相加。都拿不到上报时退回按模型目录参考价估算合计用量。
// reported 表示金额来自后端上报而非估算。
func sessionStatsCost(usage ThreadUsage, providers []ProviderInfo, provider, model string) (cost float64, reported, ok bool) {
	reportedAny := false
	for _, turn := range usage.Turns {
		if turn.CostUSD > 0 {
			reportedAny = true
			cost += turn.CostUSD
		}
	}
	if reportedAny {
		if sessionCostIsCumulative(providers, provider) {
			indexes := make([]int, 0, len(usage.Turns))
			for index := range usage.Turns {
				indexes = append(indexes, index)
			}
			sort.Ints(indexes)
			costs := make([]float64, 0, len(indexes))
			for _, index := range indexes {
				costs = append(costs, usage.Turns[index].CostUSD)
			}
			cost = harness.CumulativeCostUSD(costs)
		}
		return cost, true, true
	}
	if usage.Total.Input <= 0 && usage.Total.Output <= 0 {
		return 0, false, false
	}
	prov, found := findProviderInfo(providers, provider)
	if !found {
		return 0, false, false
	}
	info, isFound := findModelInfo(prov.Models, model)
	if !isFound || info.Cost == nil {
		return 0, false, false
	}
	cost, ok = estimateThreadCost(usage.Total, *info.Cost)
	return cost, false, ok
}

// sessionCostIsCumulative 判断 provider 上报的花费是否为整次会话的累计值：
// ACP agent 按规范上报会话累计；claude 的 result.total_cost_usd 同样是整次会话累计。
// agy 默认走 ACP 通道上报累计费用，但后端 providerIsACP("agy") 为假（stream-json 通道费用恒为 0，
// 按累计处理无副作用），因此这里一并视为累计。
// ACP 标记由后端按 harness 能力下发，自定义 agent 无需枚举。
func sessionCostIsCumulative(providers []ProviderInfo, provider string) bool {
	if provider == "claude" || provider == "agy" {
		return true
	}
	prov, ok := findProviderInfo(providers, provider)
	return ok && prov.ACP
}

// sessionLiveTurn 是当前运行主回合的定位：轮次索引、TurnID（可能为空）与可解析的起点。
type sessionLiveTurn struct {
	index int
	id    string
	at    time.Time
}

// sessionLiveTurnLocked 在同一份快照里判定选中会话的主回合是否仍在执行（需持有 s.mu）：
// 仅当线程 IsRunning 且非乐观运行、当前轮（最大 TurnIndex 的实际消息轮）能解析起点、
// 没有完成时间也没有终态时返回 true。主轮一旦完成即冻结；SwarmBusy 只代表子代理等待，
// 不启动计时，也不把等待时间追加进总用时。
func sessionLiveTurnLocked(s *chatState, threadID string) (sessionLiveTurn, bool) {
	var cur sessionLiveTurn
	if threadID == "" || threadID != s.selectedThreadID || s.optimisticRunning[threadID] {
		return cur, false
	}
	running := false
	for _, th := range s.threads {
		if th.ID == threadID {
			running = th.IsRunning
			break
		}
	}
	if !running {
		return cur, false
	}
	latest := -1
	for _, m := range s.messages {
		if m.TurnID == "" && m.TurnIndex < 0 {
			continue
		}
		latest = max(latest, m.TurnIndex)
	}
	if latest < 0 {
		return cur, false
	}
	cur.index = latest
	for i := len(s.messages) - 1; i >= 0; i-- {
		if m := s.messages[i]; m.TurnIndex == latest && m.TurnID != "" {
			cur.id = m.TurnID
			break
		}
	}
	target := Message{TurnID: cur.id, TurnIndex: latest}
	for _, m := range s.messages {
		if !sameTurn(m, target) {
			continue
		}
		switch m.TurnStatus {
		case "completed", "failed", "interrupted":
			return cur, false
		}
		if _, err := time.Parse(time.RFC3339Nano, m.TurnCompletedAt); err == nil {
			return cur, false
		}
	}
	cur.at = turnStartTime(s.messages, latest)
	if cur.at.IsZero() {
		return cur, false
	}
	return cur, true
}

// sessionSpeedSamples 收集会话里各轮的请求速度样本；总数 Total 里不带样本，只用每轮明细。
func sessionSpeedSamples(turns map[int]TokenUsage) []RequestSpeed {
	samples := make([]RequestSpeed, 0, len(turns))
	for _, u := range turns {
		samples = append(samples, u.Requests...)
	}
	return samples
}

// threadAgentLocked 返回会话的 provider 与模型（需持有 s.mu），找不到时返回空串。
func threadAgentLocked(s *chatState, threadID string) (provider, model string) {
	for _, th := range s.threads {
		if th.ID == threadID {
			return th.Provider, th.Model
		}
	}
	return "", ""
}

func sessionDurationForTurns(msgs []Message, usage map[int]TokenUsage) time.Duration {
	type turnKey struct {
		id    string
		index int
	}
	groups := make(map[turnKey][]Message)
	for _, m := range msgs {
		if m.TurnID == "" && m.TurnIndex < 0 {
			continue
		}
		key := turnKey{id: m.TurnID, index: m.TurnIndex}
		if key.id != "" {
			key.index = 0
		}
		groups[key] = append(groups[key], m)
	}
	var total time.Duration
	used := make(map[int]bool)
	counts := make(map[int]int)
	for _, group := range groups {
		counts[group[0].TurnIndex]++
	}
	for _, group := range groups {
		target := group[0]
		start, end := turnAuthoritativeSpan(group, target)
		running, terminal := false, false
		for _, m := range group {
			switch m.TurnStatus {
			case "running":
				running = true
			case "completed", "failed", "interrupted":
				terminal = true
			}
		}
		if running && !terminal && (start.IsZero() || end.IsZero() || end.Before(start)) {
			used[target.TurnIndex] = true
			continue
		}
		if !start.IsZero() && !end.IsZero() && !end.Before(start) {
			total += end.Sub(start)
		} else if u := usage[target.TurnIndex]; counts[target.TurnIndex] == 1 && !used[target.TurnIndex] && u.DurationMs > 0 {
			total += time.Duration(u.DurationMs) * time.Millisecond
		} else {
			start, end = turnSpanForMessage(group, target)
			if d, ok := turnEndDuration(start, end); ok {
				total += d
			}
		}
		used[target.TurnIndex] = true
	}
	for index, u := range usage {
		if !used[index] && u.DurationMs > 0 {
			total += time.Duration(u.DurationMs) * time.Millisecond
		}
	}
	return total
}

// estimateThreadCost 按模型参考价估算会话费用（美元）：缓存命中按缓存读取价、其余输入按
// 输入价、输出按输出价，单价单位为美元/百万 token。拿不到任何有效单价时返回 false。
func estimateThreadCost(u TokenUsage, cost ModelCost) (float64, bool) {
	if cost.Input <= 0 && cost.Output <= 0 && cost.CacheRead <= 0 {
		return 0, false
	}
	uncached := u.Input - u.Cached
	if uncached < 0 {
		uncached = 0
	}
	cacheRead := cost.CacheRead
	if cacheRead <= 0 {
		cacheRead = cost.Input
	}
	total := (float64(uncached)*cost.Input +
		float64(u.Cached)*cacheRead +
		float64(u.Output)*cost.Output) / 1_000_000
	return total, true
}

// formatStatsDuration 把时长格式化为紧凑可读文本，非正时长返回空串。
func formatStatsDuration(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return formatDuration(d)
}

// formatLiveStatsDuration 把实时总用时格式化为统一紧凑文本，负值按 0s。
func formatLiveStatsDuration(d time.Duration) string {
	return formatDuration(d)
}

// renderSessionStatsPopover 渲染会话统计浮层内容：Token、活动、常用工具、时间、改动、
// 子代理与费用分组，没有数据的分组整组跳过。
func renderSessionStatsPopover(s *chatState, threadID, key string, native bool) {
	c := ui.Current()
	tick := ui.NewSignal(uint64(0))
	ui.Dynamic(func() {
		tick.Get()
		if s != nil {
			s.selectionSignal().Get()
			s.timelineSignal().Get()
			s.catalogSignal().Get()
			s.composerAuxSignal().Get()
			swarmStateSignal(s).Get()
		}
		now := c.Now()
		st := collectSessionStats(s, threadID, now)
		if st.liveRunning {
			cancel := c.After(time.Second-time.Duration(now.UnixNano()%int64(time.Second)), func() {
				tick.Set(tick.Peek() + 1)
			})
			ui.OnCleanup(cancel)
		}
		renderSessionStatsCard(st, key, native)
	})
}

func renderSessionStatsCard(st sessionStatsSummary, key string, native bool) {
	var tokenRows, activityRows, toolRows, timeRows, changeRows, beeRows [][2]string
	total := st.usage.Total
	if total.Input > 0 || total.Output > 0 || total.Cached > 0 {
		tokenRows = append(tokenRows,
			[2]string{locale.T("tlStatsInput"), formatTokenCount(total.Input)},
			[2]string{locale.T("tlStatsOutput"), formatTokenCount(total.Output)},
			[2]string{locale.T("tlStatsCached"), formatTokenCount(total.Cached)},
		)
		if st.cacheHit != "" {
			tokenRows = append(tokenRows, [2]string{locale.T("tlStatsCacheHitRate"), st.cacheHit})
		}
		tokenRows = append(tokenRows, [2]string{locale.T("tlStatsTotal"), formatTokenCount(total.Input+total.Output) + " tokens"})
	}
	if st.turns > 0 {
		activityRows = append(activityRows, [2]string{locale.T("tlStatsTurns"), fmt.Sprintf("%d", st.turns)})
	}
	if st.requests > 0 {
		activityRows = append(activityRows, [2]string{locale.T("tlStatsModelRequests"), fmt.Sprintf("%d", st.requests)})
	}
	if st.toolCalls > 0 {
		activityRows = append(activityRows, [2]string{locale.T("tlStatsToolCalls"), fmt.Sprintf("%d", st.toolCalls)})
	}
	for _, t := range st.topTools {
		if t.Count <= 0 {
			continue
		}
		toolRows = append(toolRows, [2]string{t.Name, locale.T("tlStatsToolCount", "count", t.Count)})
	}
	if st.liveRunning || st.liveDuration > 0 {
		timeRows = append(timeRows, [2]string{locale.T("tlStatsTotalDuration"), formatLiveStatsDuration(st.liveDuration)})
	}
	if d := formatStatsDuration(st.avgResponse); d != "" {
		timeRows = append(timeRows, [2]string{locale.T("tlStatsAvgResponse"), d})
	}
	if st.speed != "" {
		speed := st.speed
		if st.speedSamples > 0 {
			speed = locale.T("tlStatsSpeedWithSamples", "speed", speed, "count", st.speedSamples)
		}
		timeRows = append(timeRows, [2]string{locale.T("tlStatsOutputSpeed"), speed})
	}
	if st.hasChanges {
		changeRows = append(changeRows, [2]string{locale.T("tlStatsFiles"), fmt.Sprintf("%d", st.changedFiles)})
		if st.additions > 0 {
			changeRows = append(changeRows, [2]string{locale.T("tlStatsAdded"), fmt.Sprintf("+%d", st.additions)})
		}
		if st.deletions > 0 {
			changeRows = append(changeRows, [2]string{locale.T("tlStatsDeleted"), fmt.Sprintf("-%d", st.deletions)})
		}
	}
	if st.bees > 0 {
		beeRows = append(beeRows, [2]string{locale.T("tlStatsBeeCount"), fmt.Sprintf("%d", st.bees)})
		if st.beeToolCalls > 0 {
			beeRows = append(beeRows, [2]string{locale.T("tlStatsToolCalls"), fmt.Sprintf("%d", st.beeToolCalls)})
		}
		if st.beeTokens > 0 {
			beeRows = append(beeRows, [2]string{"tokens", formatTokenCount(int64(st.beeTokens))})
		}
		if st.beeCostUSD > 0 {
			beeRows = append(beeRows, [2]string{locale.T("tlStatsBeeCost"), fmt.Sprintf("$%.2f", st.beeCostUSD)})
		}
	}

	card := ui.Column().Key(key+"-stats-card").
		Style(style.Gap(Space2), style.Padding(Space4, Space4), style.MinWidth(sessionStatsMinWidth), style.MaxWidth(sessionStatsMaxWidth))
	if !native {
		card = popoverCard(card)
	}
	card.Children(func() {
		ui.Text(locale.T("tlStatsTitle")).
			Style(style.FontSize(scaledFontBind(TypeFootnote)), style.FontWeight(style.Bold), style.TextColor(style.Palette.Text))
		sessionStatsGroup(key+"-token", "Token", tokenRows)
		sessionStatsGroup(key+"-activity", locale.T("tlStatsGroupActivity"), activityRows)
		sessionStatsGroup(key+"-tools", locale.T("tlStatsGroupTopTools"), toolRows)
		sessionStatsGroup(key+"-time", locale.T("tlStatsGroupTime"), timeRows)
		sessionStatsGroup(key+"-change", locale.T("tlStatsGroupChanges"), changeRows)
		sessionStatsGroup(key+"-bees", locale.T("tlStatsGroupBees"), beeRows)
		if st.hasCost {
			label := locale.T("tlStatsEstCost")
			value := fmt.Sprintf("≈ $%.2f", st.costUSD)
			if st.costReported {
				label = locale.T("tlStatsBeeCost")
				if st.beeCostUSD > 0 {
					label = locale.T("tlStatsTotalCostWithBees")
				}
				value = fmt.Sprintf("$%.2f", st.costUSD)
			}
			sessionStatsGroup(key+"-cost", "", [][2]string{{label, value}})
		}
		if len(tokenRows)+len(activityRows)+len(toolRows)+len(timeRows)+len(changeRows)+len(beeRows) == 0 {
			ui.Text(locale.T("tlStatsEmpty")).
				Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// sessionStatsGroup 渲染一个统计分组：小号加粗标题加一条细分隔线，下面是「标签 …… 数值」行。
// rows 为空时整组不渲染。
func sessionStatsGroup(key, title string, rows [][2]string) {
	if len(rows) == 0 {
		return
	}
	if title != "" {
		ui.Row().Key(key+"-header").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
			ui.Text(title).
				Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted))
			ui.Box().Key(key+"-header-line").Style(style.Height(Hairline), style.Grow(1), style.Background(style.Palette.BorderStrong))
		})
	} else {
		ui.Box().Key(key+"-divider").Style(style.Height(Hairline), style.Width(style.Fill), style.Background(style.Palette.BorderStrong))
	}
	for i, r := range rows {
		ui.Row().Key(fmt.Sprintf("%s-row-%d", key, i)).
			Style(style.Width(style.Fill), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(Space5)).
			Children(func() {
				ui.Text(r[0]).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				ui.Text(r[1]).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Text)).
					Selectable()
			})
	}
}
