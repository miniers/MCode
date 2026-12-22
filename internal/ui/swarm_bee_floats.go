package mcodeui

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 子代理浮动面板。
// 默认停在聊天框右侧并从底部向上堆叠；“自动弹出子代理面板”关闭时所有子代理聚合在一个团队面板里，
// 开启时空间允许的子代理各有自己的面板；面板可拖动换角与排序，边与角可拖拽调整大小（双击角复位）。
// 底部输入框是嵌入的 composer（见 swarm_embedded.go），与主会话共用同一套输入逻辑。

// 面板内部用到的固定尺寸。
const (
	swarmGripThick      float32 = 6
	swarmGripCorner     float32 = 12
	swarmGripInset      float32 = 24
	swarmFloatMenuArrow float32 = 10
	swarmRestDuration           = 180 * time.Millisecond
	// swarmPulseDuration 是浮窗被打开/选中后的激活脉冲时长：这期间卡片边框用强调色。
	swarmPulseDuration      = 1500 * time.Millisecond
	swarmPulseFrameInterval = 33 * time.Millisecond
)

// swarmLiveResize 是正在拖拽调整的面板尺寸：松手前只在内存里，松手后写入配置。
type swarmLiveResize struct {
	size  panelSize
	owner string
}

// swarmFloatPendingState 记录发往主会话的待派发浮窗状态（仅内存）。
type swarmFloatPendingState struct {
	sent bool
}

// 浮窗状态按主会话 ID 记录：关闭状态、选中的子代理、停靠位置与堆叠顺序、拖拽中的临时值。
var (
	swarmFloatMu             sync.Mutex
	swarmFloatPanelDismissed = make(map[string]bool)
	swarmFloatDismissedBees  = make(map[string]map[string]bool)
	swarmSelectedBeeID       = make(map[string]string)
	swarmTeamDock            = make(map[string]panelCorner)
	swarmAutoDocks           = make(map[string]map[string]panelCorner)
	swarmAutoHeld            = make(map[string]map[string]bool)
	swarmAutoForced          = make(map[string]map[string]bool)
	swarmStackOrder          = make(map[string][]panelID)
	swarmDragPos             = make(map[string]panelPoint)
	swarmLiveSizes           = make(map[string]swarmLiveResize)
	swarmMenuOpen            = make(map[string]*ui.Signal[bool])
	// swarmFloatForced 记录用户用编排按钮强制显示的浮窗；没有子代理时也会显示空团队面板。
	swarmFloatForced = make(map[string]bool)
	// swarmFloatForcedHadBees 记录强制显示期间是否出现过子代理；出现过且全部结束后自动关闭空面板。
	swarmFloatForcedHadBees = make(map[string]bool)
	// swarmFloatPending 记录主会话发送意见后的待派发浮窗状态，由 swarmFloatMu 保护。
	swarmFloatPending = make(map[string]*swarmFloatPendingState)
	// swarmAutoPopsOverride 是对“自动分散展示”的临时覆盖：键存在即覆盖，值为分散与否，不写配置。
	swarmAutoPopsOverride = make(map[string]bool)
	// swarmPulseTime 记录每个子代理浮窗的激活脉冲起点，键为「主会话|子线程」。
	// swarmPulseTimers 是脉冲到点的重绘唤醒，避免强调色边框要等下一帧事件才褪回。
	swarmPulseTime    = make(map[string]time.Time)
	swarmPulseSeq     = make(map[string]uint64)
	swarmPulseNextSeq uint64
	swarmPulseGlow    = make(map[string]swarmPulseGlowState)
	swarmPulseTimers  = make(map[string]*time.Timer)
)

// swarmPulseGlowState 记录单次激活脉冲在绘制时钟（p.Now）上的起点与完成状态。
type swarmPulseGlowState struct {
	pulseSince time.Time
	seq        uint64
	startAt    time.Time
	done       bool
}

// swarmBeePulseInfo 报告某个子代理浮窗是否还在激活脉冲期内（刚被打开或选中），并返回该次脉冲的序号与起点。
// 脉冲到期时排一次重绘唤醒，让强调色边框自动褪回常规颜色。
func swarmBeePulseInfo(s *chatState, leadID, threadID string) (bool, uint64, time.Time) {
	if leadID == "" || threadID == "" {
		return false, 0, time.Time{}
	}
	key := leadID + "|" + threadID
	now := time.Now()
	swarmFloatMu.Lock()
	since, ok := swarmPulseTime[key]
	if !ok {
		swarmFloatMu.Unlock()
		return false, 0, time.Time{}
	}
	seq := swarmPulseSeq[key]
	if glow, hasGlow := swarmPulseGlow[key]; hasGlow && glow.done && glow.seq == seq && glow.pulseSince.Equal(since) {
		delete(swarmPulseTime, key)
		delete(swarmPulseSeq, key)
		delete(swarmPulseGlow, key)
		if timer, pending := swarmPulseTimers[key]; pending {
			if timer != nil {
				timer.Stop()
			}
			delete(swarmPulseTimers, key)
		}
		swarmFloatMu.Unlock()
		return false, 0, time.Time{}
	}
	left := swarmPulseDuration - now.Sub(since)
	if left <= 0 {
		delete(swarmPulseTime, key)
		delete(swarmPulseSeq, key)
		delete(swarmPulseGlow, key)
		swarmFloatMu.Unlock()
		return false, 0, time.Time{}
	}
	if _, pending := swarmPulseTimers[key]; !pending && s != nil {
		swarmPulseTimers[key] = time.AfterFunc(left, func() {
			swarmFloatMu.Lock()
			delete(swarmPulseTimers, key)
			swarmFloatMu.Unlock()
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if c := s.uiContext(); !closed && c != nil {
				c.Post(func() { invalidateSwarmState(s) })
			}
		})
	}
	swarmFloatMu.Unlock()
	return true, seq, since
}

// swarmPulseGlowAlpha 计算脉冲进度 t∈[0,1] 的光环强度：呼吸两次后平滑淡出到 0。
func swarmPulseGlowAlpha(t float32) float32 {
	if t <= 0 {
		return 0.25
	}
	if t >= 1 {
		return 0
	}
	wave := float32(0.5 - 0.5*math.Cos(4*math.Pi*float64(t)))
	env := float32(1)
	if t > 0.75 {
		env = (1 - t) / 0.25
	}
	return 0.25*env + 0.75*wave*(1-0.2*t)
}

// paintSwarmPulseGlow 在卡片外边框画一圈人设色光环；进度按 p.Now() 计算，
// 到点后标记完成且不再调度重绘，保证真机与无头测试都能在约 1.5s 后停止重绘。
func paintSwarmPulseGlow(p *ui.Painter, r ui.Rect, pulseKey, beeName string, seq uint64, pulseSince time.Time) {
	if reduceMotionPeek() || p.ReduceMotion() {
		return
	}
	now := p.Now()
	swarmFloatMu.Lock()
	st, ok := swarmPulseGlow[pulseKey]
	if !ok || st.seq != seq || !st.pulseSince.Equal(pulseSince) {
		st = swarmPulseGlowState{
			pulseSince: pulseSince,
			seq:        seq,
			startAt:    now,
		}
		swarmPulseGlow[pulseKey] = st
	}
	swarmFloatMu.Unlock()

	if st.done {
		return
	}
	elapsed := now.Sub(st.startAt)
	if elapsed < 0 {
		elapsed = 0
	}
	if elapsed >= swarmPulseDuration {
		swarmFloatMu.Lock()
		if cur, exists := swarmPulseGlow[pulseKey]; exists && cur.seq == seq && cur.pulseSince.Equal(pulseSince) {
			cur.done = true
			swarmPulseGlow[pulseKey] = cur
		}
		swarmFloatMu.Unlock()
		return
	}

	t := float32(elapsed) / float32(swarmPulseDuration)
	intensity := swarmPulseGlowAlpha(t)
	if intensity > 0 {
		// 从内到外叠画多层同心圆角描边模拟外发光，圆角与卡片 RadiusLG 保持同心。
		layers := [3]struct {
			spread float32
			width  float32
			alpha  float32
		}{
			{spread: 1, width: 1.5, alpha: 0.75 * intensity},
			{spread: 3.5, width: 2.5, alpha: 0.42 * intensity},
			{spread: 6.5, width: 3.0, alpha: 0.18 * intensity},
		}
		for _, l := range layers {
			rect := ui.Rect{
				X: r.X - l.spread,
				Y: r.Y - l.spread,
				W: r.W + 2*l.spread,
				H: r.H + 2*l.spread,
			}
			p.Border(rect, swarmDoneGlowColor(beeName, l.alpha), l.width, RadiusLG+l.spread)
		}
	}

	fps := max(1, int(time.Second/swarmPulseFrameInterval))
	p.AnimationFrameRate(float32(fps))
}

// swarmMenuFlag 返回某个面板子代理菜单的开合信号。
func swarmMenuFlag(key string) *ui.Signal[bool] {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()
	flag, ok := swarmMenuOpen[key]
	if !ok {
		flag = ui.NewSignal(false)
		swarmMenuOpen[key] = flag
	}
	return flag
}

// isSwarmFloatPanelDismissed 检查当前主会话的浮窗是否被用户主动关闭。
// 如果派出了新的 bee（此前不在已记录的关闭集合中），自动解除关闭状态并重新显示。
func isSwarmFloatPanelDismissed(leadID string, bees []SwarmBee) bool {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()

	if !swarmFloatPanelDismissed[leadID] {
		return false
	}
	dismissedSet := swarmFloatDismissedBees[leadID]
	for _, h := range bees {
		if h.ThreadID != "" && (dismissedSet == nil || !dismissedSet[h.ThreadID]) {
			// 派出了新 bee！自动重新展示
			swarmFloatPanelDismissed[leadID] = false
			return false
		}
	}
	return true
}

// dismissSwarmFloatPanel 记录当前会话浮窗被用户关闭。
// 关闭集合按子线程累积，之前自动收起的子线程继续留在集合里，不会因用户关闭面板又冒出来。
func dismissSwarmFloatPanel(leadID string, bees []SwarmBee) {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()

	delete(swarmFloatForced, leadID)
	delete(swarmFloatForcedHadBees, leadID)
	delete(swarmFloatPending, leadID)
	// 用户关掉浮窗即解除「明确点开」的保留，下次再打开时按普通子线程重新计时。
	delete(swarmBeeKeptOpen, leadID)
	swarmFloatPanelDismissed[leadID] = true
	set := swarmFloatDismissedBees[leadID]
	if set == nil {
		set = make(map[string]bool)
		swarmFloatDismissedBees[leadID] = set
	}
	for _, h := range bees {
		if h.ThreadID != "" {
			set[h.ThreadID] = true
		}
	}
}

// undismissSwarmFloatPanel 清除浮窗的关闭记录并标记为强制显示（仅内存，不写配置）。
// 没有子代理时它会渲染一个空的团队面板。
// 已经自动收起的子线程一并放回浮窗，并从打开这一刻重新计时：满 swarmAutoHideDelay 后照常收起，
// 不会一打开就消失。编排按钮要的正是「全部放回」；时间轴里点某个子线程走 openSwarmFloatForBee，
// 那条路径只放回被点的那一个，不经过这里。
func undismissSwarmFloatPanel(leadID string) {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()

	delete(swarmFloatPanelDismissed, leadID)
	delete(swarmFloatDismissedBees, leadID)
	swarmFloatForced[leadID] = true
	// 重新手动打开时重新计数，这样之后真的有子代理全结束才自动关闭。
	delete(swarmFloatForcedHadBees, leadID)
	// 编排按钮是「全部放回」：一并解除时间轴里明确点开的保留，所有子线程都按 5 秒规则收起。
	delete(swarmBeeKeptOpen, leadID)
	now := time.Now()
	handled := swarmBeeAutoHideHandled[leadID]
	dones := swarmBeeDoneSince[leadID]
	for id := range dones {
		// 从打开这一刻重新计 5 秒，并撤掉「已处理」，下一帧按新时刻重新排定唤醒。
		dones[id] = now
		if handled != nil {
			delete(handled, id)
		}
		key := leadID + "|" + id
		if t, ok := swarmAutoHideTimers[key]; ok {
			t.Stop()
			delete(swarmAutoHideTimers, key)
		}
	}
}

// swarmFloatForcedFor 返回当前会话的浮窗是否被强制显示。
func swarmFloatForcedFor(leadID string) bool {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()
	return swarmFloatForced[leadID]
}

// settleSwarmFloatForced 结算强制显示状态，返回本帧是否继续按强制显示处理。
// 强制显示期间出现过子代理、如今全部结束时清除标记，空白编排面板随之自动关闭；
// 用户手动打开且从未有过子代理时保留空面板。
func settleSwarmFloatForced(leadID string, beeCount int) bool {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()
	if !swarmFloatForced[leadID] {
		return false
	}
	if beeCount > 0 {
		swarmFloatForcedHadBees[leadID] = true
		return true
	}
	if swarmFloatForcedHadBees[leadID] {
		delete(swarmFloatForced, leadID)
		delete(swarmFloatForcedHadBees, leadID)
		return false
	}
	return true
}

// swarmFloatVisible 判断浮窗此刻是否显示：被关闭时不显示；否则强制显示、待派发，或至少有子代理。
func swarmFloatVisible(leadID string, bees []SwarmBee) bool {
	if isSwarmFloatPanelDismissed(leadID, bees) {
		return false
	}
	return swarmFloatForcedFor(leadID) || swarmFloatPendingFor(leadID) || len(bees) > 0
}

// markSwarmFloatPending 标记主会话正在等待派发子代理，同时清除该主会话的浮窗关闭记录。
func markSwarmFloatPending(s *chatState, leadID string) {
	leadID = strings.TrimSpace(leadID)
	if leadID == "" {
		return
	}
	swarmFloatMu.Lock()
	delete(swarmFloatPanelDismissed, leadID)
	swarmFloatPending[leadID] = &swarmFloatPendingState{}
	swarmFloatMu.Unlock()
	publishSwarmState(s)
}

// markSwarmFloatPendingSent 标记发往主会话的消息已成功发出。
func markSwarmFloatPendingSent(s *chatState, leadID string) {
	leadID = strings.TrimSpace(leadID)
	if leadID == "" {
		return
	}
	swarmFloatMu.Lock()
	if p := swarmFloatPending[leadID]; p != nil {
		p.sent = true
	}
	swarmFloatMu.Unlock()
	publishSwarmState(s)
}

// clearSwarmFloatPending 清除主会话的待派发状态。
func clearSwarmFloatPending(s *chatState, leadID string) {
	leadID = strings.TrimSpace(leadID)
	if leadID == "" {
		return
	}
	swarmFloatMu.Lock()
	delete(swarmFloatPending, leadID)
	swarmFloatMu.Unlock()
	publishSwarmState(s)
}

// swarmFloatPendingFor 返回指定主会话当前是否处于待派发状态。
func swarmFloatPendingFor(leadID string) bool {
	if leadID == "" {
		return false
	}
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()
	return swarmFloatPending[leadID] != nil
}

// swarmFloatLeadRunning 只读内存运行态，判断主会话是否仍在发送或运行中。
func swarmFloatLeadRunning(s *chatState, leadID string) bool {
	if s == nil || leadID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sending && s.selectedThreadID == leadID {
		return true
	}
	for _, th := range s.threads {
		if th.ID == leadID {
			return th.IsRunning
		}
	}
	return s.optimisticRunning[leadID]
}

// settleSwarmFloatPending 在渲染帧中结算主会话的待派发状态，返回本帧是否仍按待派发显示空面板。
func settleSwarmFloatPending(s *chatState, leadID string, beeCount int) bool {
	if leadID == "" {
		return false
	}
	swarmFloatMu.Lock()
	p := swarmFloatPending[leadID]
	if p == nil {
		swarmFloatMu.Unlock()
		return false
	}
	if beeCount > 0 {
		delete(swarmFloatPending, leadID)
		swarmFloatMu.Unlock()
		return false
	}
	sent := p.sent
	swarmFloatMu.Unlock()

	if !sent {
		return true
	}
	_ = s.catalogSignal().Get()
	_ = s.composerInputSignal().Get()
	if swarmFloatLeadRunning(s, leadID) {
		return true
	}
	swarmFloatMu.Lock()
	if cur := swarmFloatPending[leadID]; cur != nil && cur.sent {
		delete(swarmFloatPending, leadID)
	}
	swarmFloatMu.Unlock()
	return false
}

// swarmAutoHideDelay 是子线程各自进入终态后，把它从浮窗里收起的等待时长。
const swarmAutoHideDelay = 5 * time.Second

// 自动收起的记账状态（按子线程），均由 swarmFloatMu 保护：
//   - swarmBeeDoneSince 记录每个子线程进入终态的时刻（主会话 -> 子线程 -> 时刻），重新运行时清除；
//   - swarmAutoHideTimers 是已排定的到期唤醒，键为「主会话|子线程」，避免每帧重复排定；
//   - swarmBeeAutoHideHandled 记录已经自动收起过、或被用户明确点开的子线程，本帧不再收起；
//   - swarmBeeSeenActive 记录本次启动里是否见过某个子线程未处于终态（主会话 -> 子线程 -> bool），
//     用来区分「本进程看着它跑完」与「启动前就已经结束」：后者首次观察到即直接收起。
//   - swarmBeeKeptOpen 记录用户在时间轴里明确点开的子线程：它们一直留在浮窗里，不自动收起、
//     不重新计时（handled 会被可见性自愈清掉，这里才是持久的那份），直到用户关闭浮窗、
//     用编排按钮整体重开，或该子线程重新开始运行。
var (
	swarmBeeDoneSince       = make(map[string]map[string]time.Time)
	swarmAutoHideTimers     = make(map[string]*time.Timer)
	swarmBeeAutoHideHandled = make(map[string]map[string]bool)
	swarmBeeSeenActive      = make(map[string]map[string]bool)
	swarmBeeKeptOpen        = make(map[string]map[string]bool)
)

// swarmAutoHideWake 是一个待排定的自动收起到期唤醒。
type swarmAutoHideWake struct {
	key  string
	wait time.Duration
}

// swarmBeeDormant 判断单个子线程是否已进入终态：既没有在运行，也没有完成但仍在等人工合并审查。
// 只有 running 的 bee 才会因为 waiting（等用户回答提问或审批）而留在浮窗里；终态 bee 残留的
// waiting 无法再被回答，不应阻止收起。
func swarmBeeDormant(h SwarmBee, waiting bool) bool {
	return !(waiting && h.Status == "running") && !h.PendingMerge && h.Status != "running"
}

// swarmBeeHoldsFloat 判断单个子线程是否还应继续留在浮窗里：待定稿的设计子代理还在等用户定稿，浮窗要一直留着。
func swarmBeeHoldsFloat(h SwarmBee, waiting bool) bool {
	return h.AwaitingFinalize || !swarmBeeDormant(h, waiting)
}

// swarmBeeShouldAutoHide 判定单个子线程此刻是否应该自动从浮窗里收起（纯函数，便于单测）：
// 该子线程已进入终态且无需留在浮窗、自它进入终态起已满 swarmAutoHideDelay，且这批完成还没处理过
// （没自动收起过、用户也没手动打开过）。
func swarmBeeShouldAutoHide(h SwarmBee, waiting bool, doneSince, now time.Time, handled bool) bool {
	if handled || doneSince.IsZero() || swarmBeeHoldsFloat(h, waiting) {
		return false
	}
	return !now.Before(doneSince.Add(swarmAutoHideDelay))
}

// swarmVisibleBees 去掉已经自动收起的子线程：自动分散展示时不再给它出面板，
// 聚合展示时它不再是当前显示项、也不出现在 bee 菜单里；
// 整体打开浮窗（undismissSwarmFloatPanel）会清掉这批关闭记录；时间轴里点某个子线程
// （openSwarmFloatForBee）只清它自己那一条，其它收起状态保留。
// 每帧要调用多次（让位宽度与面板渲染各一次），没有任何关闭记录时直接返回原切片；
// 有记录时先数一遍再按实际可见数分配，未全部收起时不为被收起的子线程白占容量。
func swarmVisibleBees(leadID string, bees []SwarmBee) []SwarmBee {
	swarmFloatMu.Lock()
	dismissed := swarmFloatDismissedBees[leadID]
	if len(dismissed) == 0 {
		swarmFloatMu.Unlock()
		return bees
	}
	keep := 0
	for _, h := range bees {
		if h.ThreadID == "" || !dismissed[h.ThreadID] {
			keep++
		}
	}
	if keep == 0 {
		swarmFloatMu.Unlock()
		return bees[:0]
	}
	visible := make([]SwarmBee, 0, keep)
	for _, h := range bees {
		if h.ThreadID == "" || !dismissed[h.ThreadID] {
			visible = append(visible, h)
		}
	}
	swarmFloatMu.Unlock()
	return visible
}

// swarmAutoDismissBees 把已到期的子线程记进关闭集合，并报告是否所有子线程都已关闭。
func swarmAutoDismissBees(leadID string, bees []SwarmBee, ids []string) bool {
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()

	set := swarmFloatDismissedBees[leadID]
	if set == nil {
		set = make(map[string]bool)
		swarmFloatDismissedBees[leadID] = set
	}
	handled := swarmBeeAutoHideHandled[leadID]
	if handled == nil {
		handled = make(map[string]bool)
		swarmBeeAutoHideHandled[leadID] = handled
	}
	for _, id := range ids {
		set[id] = true
		handled[id] = true
	}
	all := len(bees) > 0
	for _, h := range bees {
		if id := strings.TrimSpace(h.ThreadID); id != "" && !set[id] {
			all = false
			break
		}
	}
	return all
}

// swarmWaitingBeeIDs 按 bees 顺序返回正在等用户回答提问或审批的子线程 ID：
// 这类子线程的会话状态带待处理请求。待处理请求集合由 chatState 按会话运行态版本缓存，
// 这里只按 bees 做一次查表，不再每帧重扫全部会话列表。
func swarmWaitingBeeIDs(s *chatState, bees []SwarmBee) []string {
	if s == nil || len(bees) == 0 {
		return nil
	}
	pending := s.pendingRequestThreadIDs()
	if len(pending) == 0 {
		return nil
	}
	var ids []string
	var seen map[string]bool
	for _, h := range bees {
		id := strings.TrimSpace(h.ThreadID)
		if id == "" || !pending[id] {
			continue
		}
		if seen == nil {
			seen = make(map[string]bool, 2)
		}
		if seen[id] {
			continue
		}
		seen[id] = true
		ids = append(ids, id)
	}
	return ids
}

// trackSwarmAutoHide 每帧按子线程检查一次自动收起：某个子线程进入终态的那一帧记下时刻，
// 满 swarmAutoHideDelay 就把它从浮窗里收起（记进 swarmFloatDismissedBees），其余子线程照常显示；
// 最后一个子线程也收起时整个浮窗隐藏。重开应用时最先看到的一批子线程往往早就结束了（终态记账是
// 进程内状态，重启即清空），它们第一次被观察就已经是终态、也从没被看到在跑，这一帧直接收起，
// 不再重新弹出等满 5 秒。还没到点的按子线程排一个到期唤醒，
// 让浮窗在没有其它事件时也能收到下一帧。定时器只负责唤醒、不改状态，
// 避免跨帧失效的会话状态被误用。
func trackSwarmAutoHide(s *chatState, leadID string, bees []SwarmBee, precomputedWait ...[]string) {
	if s == nil || leadID == "" || len(bees) == 0 {
		return
	}
	waiting := make(map[string]bool)
	if len(precomputedWait) > 0 {
		for _, id := range precomputedWait[0] {
			waiting[id] = true
		}
	} else {
		for _, id := range swarmWaitingBeeIDs(s, bees) {
			waiting[id] = true
		}
	}

	now := time.Now()
	var hideNow []string
	var wakes []swarmAutoHideWake

	swarmFloatMu.Lock()
	dones := swarmBeeDoneSince[leadID]
	handled := swarmBeeAutoHideHandled[leadID]
	seenActive := swarmBeeSeenActive[leadID]
	keptOpen := swarmBeeKeptOpen[leadID]
	for _, h := range bees {
		id := strings.TrimSpace(h.ThreadID)
		if id == "" {
			continue
		}
		key := leadID + "|" + id
		if swarmBeeHoldsFloat(h, waiting[id]) {
			// 又跑起来了，或在等用户回答/审批/定稿：这份计时与「已处理」标记一并作废，下次结束重新计时；
			// 被自动收起过的子线程重新运行时也放回浮窗。
			// 用户明确点开的保留同样到期：重新开始运行后按新的完成时刻重新计时。
			if keptOpen != nil {
				delete(keptOpen, id)
			}
			if seenActive == nil {
				seenActive = make(map[string]bool)
				swarmBeeSeenActive[leadID] = seenActive
			}
			seenActive[id] = true
			if handled[id] {
				delete(handled, id)
				delete(swarmFloatDismissedBees[leadID], id)
			}
			delete(dones, id)
			if t, ok := swarmAutoHideTimers[key]; ok {
				t.Stop()
				delete(swarmAutoHideTimers, key)
			}
			continue
		}
		if keptOpen[id] {
			// 用户明确点开的子线程一直留在浮窗里：不收起、不重新计时，也不排到期唤醒；
			// 只有用户关闭浮窗、编排按钮整体重开，或它重新开始运行才会解除。
			if t, ok := swarmAutoHideTimers[key]; ok {
				t.Stop()
				delete(swarmAutoHideTimers, key)
			}
			continue
		}
		if dones == nil {
			dones = make(map[string]time.Time)
			swarmBeeDoneSince[leadID] = dones
		}
		since, tracked := dones[id]
		if !tracked {
			since = now
			dones[id] = now
		}
		if handled[id] {
			if swarmFloatDismissedBees[leadID][id] {
				continue
			}
			// 自愈：handled 只应在子线程已被自动收起后保留。浮窗里还能看到它，说明标记
			// 残留（例如收起记录被别的路径清掉了），清掉标记并重新计时；最坏晚 5 秒收起，
			// 不会让已经结束的子线程永久占住浮窗。
			delete(handled, id)
			tracked = true
			dones[id] = now
			since = now
		}
		// 本次启动第一次看到它、却已经是终态，而且从头到尾没见它在跑：它在启动前就结束了，
		// 不该再弹出来等 5 秒。用户手动打开过的（自愈时已把 since 重置为 now）与强制显示的
		// 浮窗不受影响，仍然按原来的 5 秒规则处理，不会被立刻关掉。
		if !tracked && !seenActive[id] && !swarmFloatForced[leadID] {
			hideNow = append(hideNow, id)
			continue
		}
		if swarmBeeShouldAutoHide(h, waiting[id], since, now, handled[id]) {
			hideNow = append(hideNow, id)
			continue
		}
		if _, pending := swarmAutoHideTimers[key]; pending {
			continue
		}
		wakes = append(wakes, swarmAutoHideWake{key: key, wait: since.Add(swarmAutoHideDelay).Sub(now)})
	}
	swarmFloatMu.Unlock()

	if len(hideNow) > 0 {
		if swarmAutoDismissBees(leadID, bees, hideNow) {
			// 最后一个子线程也收起了：整个浮窗隐藏，同时清掉强制显示。
			dismissSwarmFloatPanel(leadID, bees)
		}
		invalidateSwarmState(s)
	}

	for _, w := range wakes {
		wait := max(w.wait, 0)
		swarmFloatMu.Lock()
		if _, pending := swarmAutoHideTimers[w.key]; !pending {
			swarmAutoHideTimers[w.key] = time.AfterFunc(wait, func() {
				swarmFloatMu.Lock()
				delete(swarmAutoHideTimers, w.key)
				swarmFloatMu.Unlock()
				s.mu.Lock()
				closed := s.closed
				s.mu.Unlock()
				if closed {
					return
				}
				// 到期只唤醒一帧：是否收起由这一帧按当时的子线程状态重新判定。
				if c := s.uiContext(); c != nil {
					c.Post(func() { invalidateSwarmState(s) })
				}
			})
		}
		swarmFloatMu.Unlock()
	}
}

// openSwarmFloatForBee 只放回被点击的那一个子线程并选中它（时间轴胶囊的「打开浮窗」）。
// 它清掉浮窗本身的关闭记录、标记强制显示，但只把这一条子线程从关闭集合里摘掉，
// 其它已经收起的子线程保持收起，也不重排它们的计时；被点开的那一个记为已处理并放进
// swarmBeeKeptOpen，之后不再自动收起，直到用户关闭浮窗或它重新开始运行，
// 并加一次激活脉冲高亮提示点击已生效。
// 没有具体子线程时退回整体打开（undismissSwarmFloatPanel），保持旧行为。
func openSwarmFloatForBee(leadID, threadID string) {
	if leadID == "" {
		return
	}
	id := strings.TrimSpace(threadID)
	if id == "" {
		undismissSwarmFloatPanel(leadID)
		return
	}
	swarmFloatMu.Lock()
	delete(swarmFloatPanelDismissed, leadID)
	swarmFloatForced[leadID] = true
	// 重新手动打开时重新计数，这样之后真的有子代理全结束才自动关闭。
	delete(swarmFloatForcedHadBees, leadID)
	if set := swarmFloatDismissedBees[leadID]; set != nil {
		delete(set, id)
	}
	handled := swarmBeeAutoHideHandled[leadID]
	if handled == nil {
		handled = make(map[string]bool)
		swarmBeeAutoHideHandled[leadID] = handled
	}
	handled[id] = true
	// handled 只是本帧的「不收起」标记，可能被可见性自愈清掉；keptOpen 才是持久的用户意图。
	kept := swarmBeeKeptOpen[leadID]
	if kept == nil {
		kept = make(map[string]bool)
		swarmBeeKeptOpen[leadID] = kept
	}
	kept[id] = true
	swarmSelectedBeeID[leadID] = id
	// 记录激活脉冲：选中后的 1.5 秒内，该子线程的卡片边框用强调色提示点击已生效。
	swarmPulseTime[leadID+"|"+id] = time.Now()
	swarmPulseNextSeq++
	swarmPulseSeq[leadID+"|"+id] = swarmPulseNextSeq
	swarmFloatMu.Unlock()
}

// revealSwarmFloatForBee 由程序自动弹出浮窗并选中指定子线程（子线程新进入等用户回答或审批）。
// 它不等于用户手动打开（openSwarmFloatForBee）：不设强制显示，也不动其它子线程的关闭记录与「已处理」标记，
// 只把这一个子线程单独放回浮窗。这样刚弹出的请求一定看得见，而其它已经结束的子线程仍按各自 5 秒规则自动收起。
func revealSwarmFloatForBee(leadID, threadID string) {
	if leadID == "" {
		return
	}
	id := strings.TrimSpace(threadID)
	if id == "" {
		return
	}
	swarmFloatMu.Lock()
	delete(swarmFloatPanelDismissed, leadID)
	if set := swarmFloatDismissedBees[leadID]; set != nil {
		delete(set, id)
	}
	if handled := swarmBeeAutoHideHandled[leadID]; handled != nil {
		delete(handled, id)
	}
	swarmSelectedBeeID[leadID] = id
	// 记录激活脉冲：选中后的 1.5 秒内，该子线程的卡片边框用强调色提示点击已生效。
	swarmPulseTime[leadID+"|"+id] = time.Now()
	swarmPulseNextSeq++
	swarmPulseSeq[leadID+"|"+id] = swarmPulseNextSeq
	swarmFloatMu.Unlock()
}

// swarmAutoPopsFor 返回当前生效的“自动分散展示”状态：内存覆盖优先，其次读设置。
func swarmAutoPopsFor(s *chatState, leadID string) bool {
	autoPops, _, _ := swarmFloatPrefs(s)
	swarmFloatMu.Lock()
	override, ok := swarmAutoPopsOverride[leadID]
	swarmFloatMu.Unlock()
	if ok {
		return override
	}
	return autoPops
}

// isSwarmAutoHeld 报告指定子代理当前是否被放回并锁定在团队面板中。
func isSwarmAutoHeld(leadID, threadID string) bool {
	if leadID == "" || threadID == "" {
		return false
	}
	swarmFloatMu.Lock()
	defer swarmFloatMu.Unlock()
	return swarmAutoHeld[leadID][threadID]
}

// holdSwarmAutoBee 将独立浮窗的子代理放回团队面板并选中它。
func holdSwarmAutoBee(leadID, threadID string) {
	if leadID == "" || threadID == "" {
		return
	}
	swarmFloatMu.Lock()
	if forced := swarmAutoForced[leadID]; forced != nil {
		delete(forced, threadID)
		if len(forced) == 0 {
			delete(swarmAutoForced, leadID)
		}
	}
	held := swarmAutoHeld[leadID]
	if held == nil {
		held = make(map[string]bool)
		swarmAutoHeld[leadID] = held
	}
	held[threadID] = true
	swarmSelectedBeeID[leadID] = threadID
	swarmFloatMu.Unlock()
}

// dismissSwarmFloatBee 手动关闭浮窗中的单个子代理卡片；最后一个也关闭时整体隐藏浮窗。
func dismissSwarmFloatBee(leadID, threadID string, bees []SwarmBee) {
	id := strings.TrimSpace(threadID)
	if leadID == "" || id == "" {
		return
	}
	swarmFloatMu.Lock()
	for _, m := range []map[string]map[string]bool{swarmBeeKeptOpen, swarmAutoForced, swarmAutoHeld} {
		if sub := m[leadID]; sub != nil {
			delete(sub, id)
			if len(sub) == 0 {
				delete(m, leadID)
			}
		}
	}
	swarmFloatMu.Unlock()

	if swarmAutoDismissBees(leadID, bees, []string{id}) {
		dismissSwarmFloatPanel(leadID, bees)
	}
}

// releaseSwarmAutoHeld 解除子代理的放回锁定，并将其弹出为独立浮窗。
func releaseSwarmAutoHeld(leadID, threadID string) {
	if leadID == "" || threadID == "" {
		return
	}
	swarmFloatMu.Lock()
	if held := swarmAutoHeld[leadID]; held != nil {
		delete(held, threadID)
		if len(held) == 0 {
			delete(swarmAutoHeld, leadID)
		}
	}
	forced := swarmAutoForced[leadID]
	if forced == nil {
		forced = make(map[string]bool)
		swarmAutoForced[leadID] = forced
	}
	forced[threadID] = true
	swarmFloatMu.Unlock()
}

// toggleSwarmAutoPops 在内存里切换聚合与分散展示，不改设置。
// 切到分散模式时一并清掉 swarmAutoHeld，切回聚合模式时清掉单只弹出覆盖，避免旧记录锁死布局。
func toggleSwarmAutoPops(s *chatState, leadID string) {
	next := !swarmAutoPopsFor(s, leadID)
	swarmFloatMu.Lock()
	swarmAutoPopsOverride[leadID] = next
	if next {
		delete(swarmAutoHeld, leadID)
	} else {
		delete(swarmAutoForced, leadID)
	}
	swarmFloatMu.Unlock()
	invalidateSwarmState(s)
}

// getActiveSwarmBees 获取当前会话中所有的有效 Swarm bee。
func getActiveSwarmBees(st SwarmState) []SwarmBee {
	if !st.Available || st.IsBee || len(st.Bees) == 0 {
		return nil
	}
	var res []SwarmBee
	for _, h := range st.Bees {
		if strings.TrimSpace(h.ThreadID) == "" && strings.TrimSpace(h.Name) == "" {
			continue
		}
		res = append(res, h)
	}
	return res
}

// getSelectedSwarmBee 决定团队面板应当呈现的 bee。
// 优先级：用户手动切换选中的 bee -> 最新正在工作的 bee -> 最新的 bee。
func getSelectedSwarmBee(leadID string, bees []SwarmBee) *SwarmBee {
	if len(bees) == 0 {
		return nil
	}
	swarmFloatMu.Lock()
	selID := swarmSelectedBeeID[leadID]
	swarmFloatMu.Unlock()

	if selID != "" {
		for i := range bees {
			if bees[i].ThreadID == selID {
				return &bees[i]
			}
		}
	}
	for i := len(bees) - 1; i >= 0; i-- {
		if bees[i].Status == "running" {
			return &bees[i]
		}
	}
	return &bees[len(bees)-1]
}

// swarmFloatFrame 是一帧里的面板场景：聊天列让出的宽度与每个面板的位置。
type swarmFloatFrame struct {
	leadID     string
	bees       []SwarmBee
	pending    bool
	mainLeft   float32
	scene      swarmScene
	stackOrder []panelID
}

// swarmFloatPrefs 读取自动弹出设置和拖拽设定的尺寸。
func swarmFloatPrefs(s *chatState) (autoPops bool, prefW, prefH float32) {
	if st := getChatSettings(s); st != nil {
		h := st.cfg.Orchestration
		return h.AutoPopsBees, h.PanelWidth, h.PanelHeight
	}
	return false, 0, 0
}

// appendKeptOpenClearedBees 把已被 AutoClearFinished 清理、但用户手动打开过的子代理补回浮窗列表。
func appendKeptOpenClearedBees(s *chatState, leadID string, active []SwarmBee) []SwarmBee {
	swarmFloatMu.Lock()
	kept := swarmBeeKeptOpen[leadID]
	if len(kept) == 0 {
		swarmFloatMu.Unlock()
		return active
	}
	var missingIDs []string
	for id, on := range kept {
		if !on || id == "" {
			continue
		}
		found := false
		for _, h := range active {
			if strings.TrimSpace(h.ThreadID) == id {
				found = true
				break
			}
		}
		if !found {
			missingIDs = append(missingIDs, id)
		}
	}
	swarmFloatMu.Unlock()
	if len(missingIDs) == 0 {
		return active
	}
	if len(missingIDs) > 1 {
		slices.Sort(missingIDs)
	}
	var extra []SwarmBee
	for _, id := range missingIDs {
		if bee, ok := findBeeForWindow(s, id); ok {
			extra = append(extra, bee)
		}
	}
	if len(extra) == 0 {
		return active
	}
	merged := make([]SwarmBee, 0, len(active)+len(extra))
	merged = append(merged, active...)
	merged = append(merged, extra...)
	return merged
}

// swarmFloatFrameFor 由窗口尺寸、侧边栏与右侧分栏状态、面板状态算出本帧的面板场景；
// 主区宽度与聊天区共用 chatAreaWidth 的口径（左右分栏都扣掉），
// 主聊天区与面板渲染各调用一次，结果只取决于这些输入，两处自然一致。
func swarmFloatFrameFor(s *chatState) swarmFloatFrame {
	c := s.hostUIContext()
	var f swarmFloatFrame
	if s == nil {
		return f
	}
	s.mu.Lock()
	selectedID := s.selectedThreadID
	sidebarW := s.sidebarWidth
	sidebarHidden := s.sidebarCollapsed
	composerH := s.composerAreaH
	s.mu.Unlock()
	if selectedID == "" {
		return f
	}
	view := swarmStateViewFor(s)
	if view == nil {
		return f
	}
	leadID := view.leadID
	if leadID == "" {
		leadID = selectedID
	}
	// 已经自动收起的子线程不再出现在浮窗里；全部收起时按“没有子代理”处理，浮窗随之隐藏。
	// 子线程列表直接读派生视图，不再每帧拷贝整份 SwarmState 再重新过滤一遍。
	bees := swarmVisibleBees(leadID, appendKeptOpenClearedBees(s, leadID, view.active))
	forced := settleSwarmFloatForced(leadID, len(bees))
	pending := settleSwarmFloatPending(s, leadID, len(bees))
	if len(bees) == 0 && !forced && !pending {
		return f
	}

	f.leadID = leadID
	f.bees = bees
	f.pending = pending
	showsTeam := forced || pending || !isSwarmFloatPanelDismissed(f.leadID, bees)
	autoPops, prefW, prefH := swarmFloatPrefs(s)
	swarmFloatMu.Lock()
	if override, ok := swarmAutoPopsOverride[f.leadID]; ok {
		autoPops = override
	}
	swarmFloatMu.Unlock()
	var winH float32
	if c != nil {
		winH = c.Size().Peek().Height
	}
	// 底部控制台占住窗口底部一段高度，浮窗的停靠区要让开它：拖拽、缩放、吸角都基于这份可用高度。
	paneH := max(0, winH-terminalDockOccupiedHeight(s, winH))

	swarmFloatMu.Lock()
	if live, ok := swarmLiveSizes[f.leadID]; ok {
		prefW, prefH = live.size.w, live.size.h
	}
	teamDock := swarmTeamDock[f.leadID]
	autoDocks := maps.Clone(swarmAutoDocks[f.leadID])
	autoHeld := maps.Clone(swarmAutoHeld[f.leadID])
	autoForced := maps.Clone(swarmAutoForced[f.leadID])
	f.stackOrder = slices.Clone(swarmStackOrder[f.leadID])
	swarmFloatMu.Unlock()

	if !sidebarHidden {
		f.mainLeft = sidebarW + 1
	}
	paneW := chatPaneWidth(s)
	if paneW <= 0 {
		paneW = chatAreaWidth(s)
	}
	// 极窄窗口下主区放不下一个最小宽浮窗时，允许浮窗作为全窗浮层向左侧边栏上方借用水平空间，
	// 同时保持右边界严格停在 paneW 内，不侵占右侧内联分栏。
	if f.mainLeft > 0 && paneW < panelMinWidth+2*panelSideMargin {
		paneW += f.mainLeft
		f.mainLeft = 0
	}
	f.scene = computeSwarmScene(sceneInput{
		paneW:         paneW,
		paneH:         paneH,
		composerAreaH: composerH,
		contentMaxW:   timelineContentMaxWidth(s),
		prefW:         prefW,
		prefH:         prefH,
		bees:          bees,
		autoPops:      autoPops,
		showsTeam:     showsTeam,
		forcesTeam:    forced || pending,
		teamDock:      teamDock,
		autoDocks:     autoDocks,
		autoHeld:      autoHeld,
		autoForced:    autoForced,
		stackOrder:    f.stackOrder,
	})
	return f
}

// swarmFloatReserve 是面板从聊天列两侧让出的宽度。
func swarmFloatReserve(s *chatState) panelReserve {
	return swarmFloatFrameFor(s).scene.reserve
}

func swarmFloatReserveSignal(s *chatState) *ui.Signal[panelReserve] {
	if s == nil {
		return ui.NewSignal(panelReserve{})
	}
	hp := getSwarmPanelState(s)
	swarmPanelMu.Lock()
	sig := hp.reserveSig
	swarmPanelMu.Unlock()
	if sig != nil {
		return sig
	}
	init := ui.Untrack(func() panelReserve { return swarmFloatReserve(s) })
	swarmPanelMu.Lock()
	if hp.reserveSig == nil {
		hp.reserveSig = ui.NewSignal(init)
	}
	sig = hp.reserveSig
	swarmPanelMu.Unlock()
	return sig
}

func swarmTimePtrEqual(a, b *time.Time) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return a.Equal(*b)
}

func swarmBeeFloatEqual(a, b SwarmBee) bool {
	return a.ThreadID == b.ThreadID &&
		a.Name == b.Name &&
		a.Task == b.Task &&
		a.Status == b.Status &&
		a.Tier == b.Tier &&
		a.ReadOnly == b.ReadOnly &&
		a.PendingMerge == b.PendingMerge &&
		a.ReviewState == b.ReviewState &&
		a.AwaitingFinalize == b.AwaitingFinalize &&
		a.FinalizeRequested == b.FinalizeRequested &&
		a.AcceptanceStep == b.AcceptanceStep &&
		a.AcceptanceStartedAt.Equal(b.AcceptanceStartedAt) &&
		slices.Equal(a.Acceptance, b.Acceptance) &&
		a.StartedAt.Equal(b.StartedAt) &&
		swarmTimePtrEqual(a.FinishedAt, b.FinishedAt) &&
		a.Provider == b.Provider &&
		a.Model == b.Model &&
		a.DirectModel == b.DirectModel &&
		a.ReadOnlyViolation == b.ReadOnlyViolation
}

func swarmFloatFrameEqual(a, b swarmFloatFrame) bool {
	if a.leadID != b.leadID ||
		a.pending != b.pending ||
		a.mainLeft != b.mainLeft ||
		a.scene.showsTeam != b.scene.showsTeam ||
		a.scene.layout != b.scene.layout ||
		a.scene.reserve != b.scene.reserve ||
		a.scene.docks != b.scene.docks ||
		a.scene.isMeasured != b.scene.isMeasured {
		return false
	}
	if !maps.Equal(a.scene.slots, b.scene.slots) ||
		!maps.Equal(a.scene.slotsOnSide, b.scene.slotsOnSide) ||
		!slices.Equal(a.stackOrder, b.stackOrder) {
		return false
	}
	return slices.EqualFunc(a.bees, b.bees, swarmBeeFloatEqual) &&
		slices.EqualFunc(a.scene.teamBees, b.scene.teamBees, swarmBeeFloatEqual) &&
		slices.EqualFunc(a.scene.autoBees, b.scene.autoBees, swarmBeeFloatEqual)
}

// renderSwarmBeeFloats 渲染子代理面板：团队面板与（开启自动弹出时）各子代理自己的面板。
func renderSwarmBeeFloats(s *chatState) {
	if s != nil {
		if c := ui.Current(); c != nil {
			s.bindUIContext(c)
		}
	}
	if s == nil {
		return
	}
	hp := getSwarmPanelState(s)
	if hp == nil {
		return
	}
	reserveSig := swarmFloatReserveSignal(s)
	winSize := ui.Current().Size()

	frameMemo := ui.NewMemoFunc(func() swarmFloatFrame {
		_ = swarmStateSignal(s).Get()
		_ = winSize.Get()
		// 右栏和侧边栏开关只改主区宽度，不改窗口尺寸。
		_ = chatPaneWidthSignal(s).Get()
		// 子线程列表与运行状态都读派生视图（状态变化时才算一次），不再每帧拷贝整份 SwarmState。
		view := swarmStateViewFor(s)
		leadID := ""
		var activeBees []SwarmBee
		if view != nil {
			leadID = view.leadID
			activeBees = view.active
		}
		// 等待集合同一帧只算一次，供自动收起使用。
		waiting := swarmWaitingBeeIDs(s, activeBees)
		// 每个子线程各自进入终态满 5 秒后从浮窗里收起。
		trackSwarmAutoHide(s, leadID, activeBees, waiting)
		f := swarmFloatFrameFor(s)
		sweepEmbeddedBees(s)
		return f
	}, swarmFloatFrameEqual)
	ui.Watch(func() panelReserve {
		return frameMemo.Get().scene.reserve
	}, func(r, _ panelReserve) {
		reserveSig.Set(r)
	})

	showsTeam := ui.NewMemo(func() bool {
		f := frameMemo.Get()
		return f.scene.has() && f.scene.showsTeam
	})
	autoBeeIDs := ui.NewMemoFunc(func() []string {
		f := frameMemo.Get()
		if !f.scene.has() || len(f.scene.autoBees) == 0 {
			return nil
		}
		ids := make([]string, len(f.scene.autoBees))
		for i, h := range f.scene.autoBees {
			ids[i] = h.ThreadID
		}
		return ids
	}, slices.Equal[[]string])
	hasFloats := ui.NewMemo(func() bool {
		return showsTeam.Get() || len(autoBeeIDs.Get()) > 0
	})

	ui.Show(hasFloats, func() {
		ui.Overlay(func() {
			ui.Show(showsTeam, func() {
				renderSwarmPanelCard(s, frameMemo, teamPanelID)
			})
			ui.For(autoBeeIDs, func(tid string) string { return tid }, func(tid string) {
				renderSwarmPanelCard(s, frameMemo, autoPanelID(tid))
			})
		})
	})

	// 若用户从子代理菜单打开了汇总面板，在浮窗之外同时展示汇总面板
	renderSwarmPanel(s)
}

func swarmPanelExitStyle() style.Attr {
	return style.When(func() bool { return !reduceMotion() }, swarmPanelExitTransition)
}

// swarmPanelBees 返回面板 id 在 frame 中对应的子代理切片。
func swarmPanelBees(f swarmFloatFrame, id panelID) []SwarmBee {
	if id == teamPanelID {
		return f.scene.teamBees
	}
	beeID, ok := id.beeID()
	if !ok {
		return nil
	}
	for _, h := range f.scene.autoBees {
		if h.ThreadID == beeID {
			return []SwarmBee{h}
		}
	}
	return nil
}

// swarmPanelCurBee 返回面板当前展示的子代理：团队面板取选中的，独立面板只有自己；空团队面板返回 nil。
func swarmPanelCurBee(f swarmFloatFrame, id panelID, bees []SwarmBee) *SwarmBee {
	if len(bees) == 0 {
		return nil
	}
	cur := &bees[0]
	if id == teamPanelID {
		cur = getSelectedSwarmBee(f.leadID, bees)
	}
	return cur
}

// renderSwarmPanelCard 渲染一个面板：顶栏、对话、嵌入的输入框与缩放抓手。
// 没有子代理时只可能是用户强制显示的空团队面板：顶栏写“编排”，主体是居中的空态，没有输入框。
func renderSwarmPanelCard(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID) {
	initFrame := ui.Untrack(frameMemo.Get)
	initRest, _ := initFrame.scene.restOrigin(id)
	initKey := initFrame.leadID + "|" + string(id)
	swarmFloatMu.Lock()
	initDragAt, initDragging := swarmDragPos[initKey]
	swarmFloatMu.Unlock()
	initPos := initRest
	if initDragging {
		initPos = initDragAt
	}

	restAnim := ui.Animation{Duration: swarmRestDuration, Ease: ui.EaseOut}
	xAnim := ui.NewAnimated(initFrame.mainLeft+initPos.x, restAnim)
	yAnim := ui.NewAnimated(initPos.y, restAnim)

	type panelTargetPos struct {
		x, y     float32
		dragging bool
		reduced  bool
	}
	ui.Watch(func() panelTargetPos {
		f := frameMemo.Get()
		rest, _ := f.scene.restOrigin(id)
		key := f.leadID + "|" + string(id)
		swarmFloatMu.Lock()
		dragAt, dragging := swarmDragPos[key]
		swarmFloatMu.Unlock()
		pos := rest
		if dragging {
			pos = dragAt
		}
		return panelTargetPos{
			x:        f.mainLeft + pos.x,
			y:        pos.y,
			dragging: dragging,
			reduced:  reduceMotion(),
		}
	}, func(m, _ panelTargetPos) {
		if m.dragging || m.reduced {
			xAnim.Jump(m.x)
			yAnim.Jump(m.y)
		} else {
			xAnim.Animate(m.x, restAnim)
			yAnim.Animate(m.y, restAnim)
		}
	})

	panelBoxMemo := ui.NewMemo(func() panelSize {
		return frameMemo.Get().scene.layout.size()
	})

	cardBorderColor := func() style.Color {
		f := frameMemo.Get()
		bees := swarmPanelBees(f, id)
		cur := swarmPanelCurBee(f, id, bees)

		done := false
		if cur != nil {
			done = swarmBeeDone(*cur, swarmBeeWaiting(s, *cur))
		}
		borderColor := ThemeBorder()
		if done {
			if cur.Status == "failed" {
				borderColor = ThemeBorder().Mix(ThemeDanger(), 0.50)
			} else {
				borderColor = ThemeBorder().Mix(ThemeSuccess(), 0.42)
			}
		}
		pulsing := false
		if cur != nil {
			pulsing, _, _ = swarmBeePulseInfo(s, f.leadID, cur.ThreadID)
		}
		if pulsing {
			borderColor = ThemeAccent()
		}
		return borderColor
	}

	card := ui.Column().Key("swarm-panel-"+string(id)).
		Style(
			style.Position(style.Absolute),
			style.Left(xAnim.Get),
			style.Top(yAnim.Get),
			style.Width(func() float32 { return panelBoxMemo.Get().w }),
			style.Height(func() float32 { return panelBoxMemo.Get().h }),
			style.Radius(RadiusLG),
			style.Background(style.Palette.Surface),
			style.BorderWidth(Hairline),
			style.BorderColor(cardBorderColor),
			elevationShadowAttr(ElevFloat),
			swarmPanelExitStyle(),
		)

	card.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if reduceMotionPeek() || p.ReduceMotion() {
			return
		}
		f := ui.Untrack(frameMemo.Get)
		bees := swarmPanelBees(f, id)
		cur := swarmPanelCurBee(f, id, bees)
		if cur == nil {
			return
		}
		pulsing, pulseSeq, pulseSince := swarmBeePulseInfo(s, f.leadID, cur.ThreadID)
		if pulsing {
			paintSwarmPulseGlow(p, r, f.leadID+"|"+cur.ThreadID, cur.Name, pulseSeq, pulseSince)
		}
	})

	ui.Effect(func() {
		f := frameMemo.Get()
		bees := swarmPanelBees(f, id)
		if cur := swarmPanelCurBee(f, id, bees); cur != nil {
			if pulsing, _, _ := swarmBeePulseInfo(s, f.leadID, cur.ThreadID); pulsing {
				card.Repaint()
			}
		}
	})

	curThreadID := ui.NewMemo(func() string {
		f := frameMemo.Get()
		bees := swarmPanelBees(f, id)
		cur := swarmPanelCurBee(f, id, bees)
		if len(bees) == 0 || cur == nil {
			return ""
		}
		return cur.ThreadID
	})

	card.Children(func() {
		ui.Dynamic(func() {
			tid := curThreadID.Get()
			f := ui.Untrack(frameMemo.Get)
			bees := swarmPanelBees(f, id)
			cur := swarmPanelCurBee(f, id, bees)
			if tid == "" || len(bees) == 0 || cur == nil {
				renderSwarmEmptyTeamPanel(s, frameMemo)
				return
			}
			bee := *cur
			child := beeChatState(s, bee)
			ui.OnCleanup(retainEmbeddedBee(s, bee.ThreadID))
			currentBee := func() SwarmBee {
				f := frameMemo.Get()
				if current := swarmPanelCurBee(f, id, swarmPanelBees(f, id)); current != nil && current.ThreadID == tid {
					return *current
				}
				return SwarmBee{}
			}
			ui.Watch(func() string { return currentBee().Status }, func(status, previous string) {
				if status != "" && (previous != "" || status != bee.Status) {
					syncEmbeddedBeeState(s, child, ui.Untrack(currentBee))
				}
			})
			renderSwarmPanelStrip(s, frameMemo, id, bee, child)
			// 以子代理 ID 为键的容器：切换所选子代理时，输入框与列表的内部状态不串到另一个子代理。
			ui.Column().Key("swarm-bee-"+bee.ThreadID).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
				var rowCount func() int
				ui.Column().Key("swarm-body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Overflow(style.Clip)).Children(func() {
					rowCount = renderBeeTimelineWithRowCount(child, bee)
				})
				// 子线程的提问与审批卡片停靠在嵌入输入框的正上方。
				renderApproval(child)
				ui.Watch(func() bool {
					_, ok := acceptanceProgressText(currentBee(), 0)
					return ok
				}, func(visible, prev bool) {
					if !visible || prev || rowCount == nil {
						return
					}
					n := rowCount()
					if n == 0 {
						return
					}
					if _, last := child.chatList.Visible(); last >= n {
						child.chatList.ScrollToEnd()
					}
				})
				renderAcceptanceProgressReactive(currentBee)
				renderComposer(child)
			})
		})
		renderSwarmGrips(s, frameMemo, id)
	})
}

// renderSwarmEmptyTeamPanel 渲染强制显示时的空团队面板：顶栏写“编排”，主体居中提示暂无子代理。
func renderSwarmEmptyTeamPanel(s *chatState, frameMemo *ui.Memo[swarmFloatFrame]) {
	ui.Row().Key("swarm-strip").Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(Space3, Space4), style.Gap(Space3)).Children(func() {
		ui.Icon(IconSwarm()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Text.Alpha(0.85)))
		ui.Text(locale.T("swmSwarm")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Grow(1))
		IconButton(IconButtonProps{
			Key: "swarm-strip-close", Icon: IconX(), Label: locale.T("swmCloseSwarmPanelA11y"), Tooltip: locale.T("swmClosePanelBtnTip"),
			Size: ControlSM, Variant: ButtonGhost, OnClick: func() {
				f := ui.Untrack(frameMemo.Get)
				dismissSwarmFloatPanel(f.leadID, f.bees)
				invalidateSwarmState(s)
			},
		})
	})
	ui.Column().Key("swarm-empty-body").Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center)).Children(func() {
		ui.Dynamic(func() {
			f := frameMemo.Get()
			emptyTitle := locale.T("swmNoBees")
			if f.pending {
				emptyTitle = locale.T("swmDispatchPending")
			}
			EmptyState(EmptyStateProps{Title: emptyTitle, Compact: true})
		})
	})
}

// renderSwarmPanelStrip 渲染面板顶栏：合并后的当前子代理切换器（团队面板）、空白拖拽句柄区、弹出与关闭。
func renderSwarmPanelStrip(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID, initCur SwarmBee, child *chatState) {
	c := ui.Current()
	isTeam := id == teamPanelID

	type stripIdentityKey struct {
		threadID     string
		name         string
		title        string
		tooltip      string
		status       string
		statusText   string
		waitingBg    bool
		liveDuration bool
		staticDur    string
		startedNano  int64
	}
	identityMemo := ui.NewMemo(func() stripIdentityKey {
		f := frameMemo.Get()
		if child != nil {
			_ = child.timelineSignal().Get().rev
			_ = swarmStateSignal(child).Get()
		}
		bees := swarmPanelBees(f, id)
		cur := swarmPanelCurBee(f, id, bees)
		if cur == nil {
			cur = &initCur
		}
		childRunning := beeWindowChildRunning(child, cur.ThreadID)
		background := beeBackgroundTaskCount(child, cur.ThreadID)
		liveDur := !cur.StartedAt.IsZero() && (cur.FinishedAt == nil || cur.FinishedAt.IsZero())
		staticDur := ""
		if !liveDur {
			staticDur = formatSwarmShortDuration(cur.StartedAt, cur.FinishedAt)
		}
		return stripIdentityKey{
			threadID:     cur.ThreadID,
			name:         cur.Name,
			title:        swarmBeeDisplayTitle(cur.Task, cur.Name, locale.T("swmBee")),
			tooltip:      swarmBeeStripTooltip(*cur),
			status:       cur.Status,
			statusText:   beeStatusText(*cur, childRunning, background),
			waitingBg:    beeWaitingBackground(cur.Status, childRunning, background),
			liveDuration: liveDur,
			staticDur:    staticDur,
			startedNano:  cur.StartedAt.UnixNano(),
		}
	})

	renderIdentity := func() {
		ui.DynamicOn(identityMemo.Get, func(ik stripIdentityKey) {
			f := ui.Untrack(frameMemo.Get)
			bees := swarmPanelBees(f, id)
			cur := swarmPanelCurBee(f, id, bees)
			if cur == nil {
				cur = &initCur
			}
			curVal := *cur
			curPersona := findSwarmPersona(curVal.Name)
			renderSwarmGlyph("strip-"+curVal.ThreadID, curVal, 18)
			titleText := ui.Text(ik.title).
				Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(curPersona.Color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			if ik.tooltip != "" {
				titleText.Tooltip(ik.tooltip)
			}
			ui.Text(ik.statusText).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(func() style.Color {
					if ik.waitingBg {
						return ThemeAccent()
					}
					return swarmStatusColor(MapSwarmBeeStatus(curVal))
				}), style.SingleLine(true), style.NoShrink(true))
			if ik.liveDuration && c != nil {
				tick := timelineSecond(c)
				started := cur.StartedAt
				ui.Text(func() string {
					return formatSwarmShortDurationAt(started, nil, tick.Get())
				}).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted.Alpha(0.8)), style.SingleLine(true), style.NoShrink(true))
			} else if ik.staticDur != "" {
				ui.Text(ik.staticDur).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted.Alpha(0.8)), style.SingleLine(true), style.NoShrink(true))
			}
		})
	}

	initF := ui.Untrack(frameMemo.Get)
	key := initF.leadID + "|" + string(id)

	ui.Row().Key("swarm-strip").
		Style(style.Width(style.Fill), style.Align(style.Center), style.Padding(Space3, Space4), style.Gap(Space2), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
		Children(func() {
			if isTeam {
				open := swarmMenuFlag(key)
				btn := ui.ButtonBase().Key("swarm-strip-switcher").
					Style(
						style.MinWidth(0), style.MinHeight(ControlMD), style.Radius(RadiusMD),
						style.Padding(Space0, Space2), style.Overflow(style.Clip),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
						style.When(open.Get, style.Background(style.Palette.Text.Alpha(0.08))),
						motionFeedback(),
						composerPressStyle(true),
					).
					Label(func() string {
						f := frameMemo.Get()
						return locale.T("swmFloatListA11y", "count", len(swarmPanelBees(f, id)))
					}).
					Role(ui.RoleMenuButton).
					Tooltip(locale.T("swmFloatSwitchTip")).
					OnClick(func() {
						// 菜单打开时点按钮由 PopoverBase 负责关闭，这里不能再取反。
						if !open.Peek() {
							open.Set(true)
						}
					})
				focusRing(btn)
				btn.Children(func() {
					ui.Row().Key("swarm-strip-switcher-row").
						Style(style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).
						Children(func() {
							renderIdentity()
							ui.Row().Key("swarm-strip-count-badge").
								Style(style.NoShrink(true), style.MinHeight(ControlKbd), style.Padding(0, Space1), style.Radius(RadiusPill), style.Background(style.Palette.Text.Alpha(0.08)), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Gap(Space0)).
								Children(func() {
									ui.Text(func() string {
										f := frameMemo.Get()
										return strconv.Itoa(len(swarmPanelBees(f, id)))
									}).Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
									ui.Show(func() bool {
										f := frameMemo.Get()
										for _, h := range swarmPanelBees(f, id) {
											if h.Status == "running" {
												return true
											}
										}
										return false
									}, func() {
										renderRunningGlyph("bee-float-run-strip-"+key, 9, style.Palette.Accent)
									})
									ui.Icon(IconChevronDown()).Style(style.Width(swarmFloatMenuArrow), style.Height(swarmFloatMenuArrow), style.TextColor(style.Palette.TextMuted))
								})
						})
				})
				anchoredMenu("swarm-bees-menu-"+key, btn, open, nil, 240, 320, 360, func() {
					renderBeesMenu(s, frameMemo, id, open)
				})

				// 切换器右侧的空白区保留拖动手柄，点击切换器本身不触发拖动。
				handle := ui.Row().Key("swarm-strip-handle").
					Style(
						style.Grow(1), style.MinWidth(Space4), style.MinHeight(ControlMD),
						style.NoShrink(true), style.Align(style.Center), style.Cursor(style.CursorGrab),
						style.Pressed(style.Cursor(style.CursorGrabbing)),
					).
					Label(locale.T("swmFloatDragA11y", "name", initCur.Name))
				trackSwarmPanelDrag(s, frameMemo, id, key, handle)
			} else {
				handle := ui.Row().Key("swarm-strip-handle").
					Style(
						style.Grow(1), style.MinWidth(0), style.MinHeight(ControlMD),
						style.Align(style.Center), style.Gap(Space2), style.Padding(Space0, Space2),
						style.Radius(RadiusMD), style.Overflow(style.Clip), style.Cursor(style.CursorGrab),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.04))),
						style.Pressed(style.Cursor(style.CursorGrabbing)),
					).
					Label(locale.T("swmFloatDragA11y", "name", initCur.Name))
				handle.Children(renderIdentity)
				trackSwarmPanelDrag(s, frameMemo, id, key, handle)
			}

			ui.Row().Key("swarm-strip-actions").Style(style.NoShrink(true), style.Align(style.Center), style.Gap(Space1)).Children(func() {
				IconButton(IconButtonProps{
					Key:     "swarm-strip-pop",
					Icon:    IconSquareArrowOutUpRight(),
					Label:   locale.T("swmFloatPopOutA11y", "name", initCur.Name),
					Tooltip: locale.T("swmFloatPopOutTip"),
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() {
						s.popOutSwarmBee(initCur.ThreadID)
					},
				})

				tip := locale.T("swmFloatCloseTeamTip")
				label := locale.T("swmFloatClosePanelLabel")
				icon := IconX()
				if !isTeam {
					tip = locale.T("swmFloatDockBackTip")
					label = locale.T("swmFloatDockBackA11y", "name", initCur.Name)
					icon = IconArrowLeft()
				}
				IconButton(IconButtonProps{
					Key:     "swarm-strip-close",
					Icon:    icon,
					Label:   label,
					Tooltip: tip,
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() {
						f := ui.Untrack(frameMemo.Get)
						if isTeam {
							dismissSwarmFloatPanel(f.leadID, f.bees)
						} else {
							holdSwarmAutoBee(f.leadID, initCur.ThreadID)
						}
						invalidateSwarmState(s)
					},
				})
				if !isTeam {
					IconButton(IconButtonProps{
						Key:     "swarm-strip-dismiss",
						Icon:    IconX(),
						Label:   locale.T("swmFloatCloseBeeA11y", "name", initCur.Name),
						Tooltip: locale.T("commonClose"),
						Size:    ControlSM,
						Variant: ButtonGhost,
						OnClick: func() {
							f := ui.Untrack(frameMemo.Get)
							dismissSwarmFloatBee(f.leadID, initCur.ThreadID, f.bees)
							invalidateSwarmState(s)
						},
					})
				}
			})
		})
}

// trackSwarmPanelDrag 让顶栏胶囊充当拖拽手柄：拖动时面板跟随指针，松手后换到最近的角并排序。
func trackSwarmPanelDrag(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID, key string, handle ui.Element) {
	held := false
	hasDragged := false
	var last ui.Point
	handle.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			held, hasDragged, last = true, false, ev.Window
		case ui.PointerMove:
			if !held {
				return
			}
			dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
			last = ev.Window
			if dx == 0 && dy == 0 {
				return
			}
			hasDragged = true
			f := ui.Untrack(frameMemo.Get)
			rest, _ := f.scene.restOrigin(id)
			swarmFloatMu.Lock()
			at, dragging := swarmDragPos[key]
			if !dragging {
				at = rest
			}
			swarmDragPos[key] = f.scene.layout.clamped(panelPoint{at.x + dx, at.y + dy})
			swarmFloatMu.Unlock()
			invalidateSwarmState(s)
		case ui.PointerRelease, ui.PointerCancel:
			if !held {
				return
			}
			held = false
			if !hasDragged {
				return
			}
			f := ui.Untrack(frameMemo.Get)
			swarmFloatMu.Lock()
			at, dragging := swarmDragPos[key]
			swarmFloatMu.Unlock()
			if !dragging {
				return
			}
			// 松手：定位到最近的角，并让出/占用该侧的槽位。
			slot := f.scene.slots[id]
			corner := f.scene.layout.dockCorner(at, slot.corner, f.scene.docks)
			corners, order := reorderedPanels(f.scene, id, at, corner, f.stackOrder)
			swarmFloatMu.Lock()
			delete(swarmDragPos, key)
			for pid, cn := range corners {
				if pid == teamPanelID {
					swarmTeamDock[f.leadID] = cn
				} else if beeID, ok := pid.beeID(); ok {
					docks := swarmAutoDocks[f.leadID]
					if docks == nil {
						docks = make(map[string]panelCorner)
						swarmAutoDocks[f.leadID] = docks
					}
					docks[beeID] = cn
				}
			}
			swarmStackOrder[f.leadID] = order
			swarmFloatMu.Unlock()
			invalidateSwarmState(s)
		}
	})
}

// renderSwarmGrips 渲染缩放抓手：面向聊天列的侧边、面向窗口中线的上/下边，以及它们相交的角。
// 面板的停靠位置由新尺寸重算，所以只要改尺寸，它就从所在的角向外长。
func renderSwarmGrips(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID) {
	type gripLayoutKey struct {
		corner panelCorner
		size   panelSize
	}
	gripLayoutMemo := ui.NewMemo(func() gripLayoutKey {
		f := frameMemo.Get()
		return gripLayoutKey{
			corner: f.scene.slots[id].corner,
			size:   f.scene.layout.size(),
		}
	})
	gripMetrics := func() (sideX, vertY, cornerX, cornerY, w, h, signW, signH float32, diagonal style.CursorShape) {
		gl := gripLayoutMemo.Get()
		size := gl.size
		trailing := gl.corner.side() == panelSideTrailing
		bottom := !gl.corner.isTop()
		signW, signH = 1, 1
		if trailing {
			signW = -1
		}
		if bottom {
			signH = -1
		}
		sideX = size.w - swarmGripThick
		if trailing {
			sideX = 0
		}
		vertY = size.h - swarmGripThick
		if bottom {
			vertY = 0
		}
		cornerX = size.w - swarmGripCorner
		if trailing {
			cornerX = 0
		}
		cornerY = size.h - swarmGripCorner
		if bottom {
			cornerY = 0
		}
		diagonal = style.CursorResizeNESW
		if trailing == bottom {
			diagonal = style.CursorResizeNWSE
		}
		return sideX, vertY, cornerX, cornerY, size.w, size.h, signW, signH, diagonal
	}

	initF := ui.Untrack(frameMemo.Get)
	key := initF.leadID + "|" + string(id)

	side := ui.Box().Key("swarm-grip-side").Style(
		style.Position(style.Absolute),
		style.Left(func() float32 { sideX, _, _, _, _, _, _, _, _ := gripMetrics(); return sideX }),
		style.Top(swarmGripInset),
		style.Width(swarmGripThick),
		style.Height(func() float32 { _, _, _, _, _, h, _, _, _ := gripMetrics(); return max(0, h-2*swarmGripInset) }),
		style.Cursor(style.CursorResizeEW),
	)
	trackSwarmResize(s, frameMemo, id, key+"|side", side, true, false, false)

	vert := ui.Box().Key("swarm-grip-vert").Style(
		style.Position(style.Absolute),
		style.Left(swarmGripInset),
		style.Top(func() float32 { _, vertY, _, _, _, _, _, _, _ := gripMetrics(); return vertY }),
		style.Width(func() float32 { _, _, _, _, w, _, _, _, _ := gripMetrics(); return max(0, w-2*swarmGripInset) }),
		style.Height(swarmGripThick),
		style.Cursor(style.CursorResizeNS),
	)
	trackSwarmResize(s, frameMemo, id, key+"|vert", vert, false, true, false)

	corner := ui.Box().Key("swarm-grip-corner").Style(
		style.Position(style.Absolute),
		style.Left(func() float32 { _, _, cornerX, _, _, _, _, _, _ := gripMetrics(); return cornerX }),
		style.Top(func() float32 { _, _, _, cornerY, _, _, _, _, _ := gripMetrics(); return cornerY }),
		style.Width(swarmGripCorner),
		style.Height(swarmGripCorner),
		style.Cursor(func() style.CursorShape { _, _, _, _, _, _, _, _, diagonal := gripMetrics(); return diagonal }),
	)
	trackSwarmResize(s, frameMemo, id, key+"|corner", corner, true, true, true)
}

// trackSwarmResize 把抓手上的拖动转成面板尺寸：拖动中只改内存里的临时尺寸，松手才写入配置。
func trackSwarmResize(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID, owner string, grip ui.Element, resizeW, resizeH, resetOnDouble bool) {
	held := false
	hasDragged := false
	var last ui.Point
	grip.OnPointer(func(ev ui.PointerEvent) {
		if ev.Button != 0 {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if resetOnDouble && ev.Clicks == 2 {
				f := ui.Untrack(frameMemo.Get)
				persistSwarmPanelSize(s, f.leadID, panelSize{})
				return
			}
			held, hasDragged, last = true, false, ev.Window
		case ui.PointerMove:
			if !held {
				return
			}
			dx, dy := ev.Window.X-last.X, ev.Window.Y-last.Y
			last = ev.Window
			if dx == 0 && dy == 0 {
				return
			}
			hasDragged = true
			f := ui.Untrack(frameMemo.Get)
			slot := f.scene.slots[id]
			signW, signH := float32(0), float32(0)
			if resizeW {
				signW = 1
				if slot.corner.side() == panelSideTrailing {
					signW = -1
				}
			}
			if resizeH {
				signH = 1
				if !slot.corner.isTop() {
					signH = -1
				}
			}
			swarmFloatMu.Lock()
			base := f.scene.layout.size()
			if live, ok := swarmLiveSizes[f.leadID]; ok {
				base = live.size
			}
			next := f.scene.layout.fitted(panelSize{base.w + dx*signW, base.h + dy*signH})
			swarmLiveSizes[f.leadID] = swarmLiveResize{size: next, owner: owner}
			swarmFloatMu.Unlock()
			invalidateSwarmState(s)
		case ui.PointerRelease, ui.PointerCancel:
			if !held {
				return
			}
			held = false
			if !hasDragged {
				return
			}
			f := ui.Untrack(frameMemo.Get)
			swarmFloatMu.Lock()
			live, ok := swarmLiveSizes[f.leadID]
			swarmFloatMu.Unlock()
			if ok && live.owner == owner {
				persistSwarmPanelSize(s, f.leadID, live.size)
			}
		}
	})
}

// persistSwarmPanelSize 把拖拽设定的面板尺寸写入配置；零尺寸表示复位为自动。
// 没有设置状态（如未装配设置的窗口）时临时尺寸继续留在内存里生效。
func persistSwarmPanelSize(s *chatState, leadID string, size panelSize) {
	st := getChatSettings(s)
	if st == nil {
		if size == (panelSize{}) {
			swarmFloatMu.Lock()
			delete(swarmLiveSizes, leadID)
			swarmFloatMu.Unlock()
		}
		return
	}
	// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 与 invalidate 在两把锁之外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.Orchestration.PanelWidth = size.w
	st.cfg.Orchestration.PanelHeight = size.h
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.save()
	swarmFloatMu.Lock()
	delete(swarmLiveSizes, leadID)
	swarmFloatMu.Unlock()
	invalidateSwarmState(s)
}

// renderBeesMenu 渲染团队面板的子代理菜单：切换查看对象、逐个停止、弹出为独立浮窗或打开独立窗口，
// 以及按需展示的批量管理项与布局切换。
// 面板自身不透明（与 Git 下拉菜单同一套圆角、描边与阴影），不依赖 PopoverBase 的透明底。
func renderBeesMenu(s *chatState, frameMemo *ui.Memo[swarmFloatFrame], id panelID, open *ui.Signal[bool]) {
	card := popoverCard(ui.Column().Key("swarm-bees-menu-col")).Style(style.Width(style.Fill), style.MaxHeight(360), style.Padding(Space2), style.Gap(Space1))
	card.Children(func() {
		// 仅让子代理列表本身滚动，保留底部操作与布局切换在滚动区外；
		// 192pt 预留上下内边距、分隔线与最多四行底部操作，保证卡片总高不超过 360pt。
		ui.ScrollView().Key("swarm-bees-menu-scroll").
			Label("swarm-bees-menu-scroll").
			Style(style.Width(style.Fill), style.MaxHeight(192)).
			Children(func() {
				ui.Column().Key("swarm-bees-menu-list").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
					ui.Dynamic(func() {
						f := frameMemo.Get()
						bees := swarmPanelBees(f, id)
						cur := swarmPanelCurBee(f, id, bees)
						currentID := ""
						if cur != nil {
							currentID = cur.ThreadID
						}
						leadID := f.leadID
						multiInTeam := len(bees) > 1
						for _, h := range bees {
							bee := h
							canUndock := multiInTeam || isSwarmAutoHeld(leadID, bee.ThreadID)
							rowAttrs := []style.Attr{style.Width(style.Fill), style.Align(style.Center), style.Radius(RadiusSM), style.Padding(Space0, Space1), style.Gap(Space1)}
							if bee.ThreadID == currentID {
								rowAttrs = append(rowAttrs, style.Background(ThemeSelected))
							} else {
								rowAttrs = append(rowAttrs, style.Hover(style.Background(style.Palette.Text.Alpha(0.08))))
							}
							row := ui.Row().Key("swarm-menu-row-" + bee.ThreadID).
								Style(rowAttrs...)
							row.Children(func() {
								beeStatus := MapSwarmBeeStatus(bee)
								selectBtn := ui.ButtonBase().Key("swarm-menu-select-"+bee.ThreadID).
									Style(style.Grow(1), style.MinWidth(0), style.Justify(style.Start), style.Radius(RadiusXS), style.Padding(Space1, Space2)).
									Label(locale.T("swmFloatSelectBeeA11y", "name", bee.Name, "status", swarmStatusLabel(beeStatus))).
									Role(ui.RoleButton)
								focusRing(selectBtn)
								selectBtn.OnClick(func() {
									swarmFloatMu.Lock()
									swarmSelectedBeeID[leadID] = bee.ThreadID
									swarmFloatMu.Unlock()
									markSwarmFailedBeeSeen(s, leadID, bee)
									open.Set(false)
									invalidateSwarmState(s)
								})
								selectBtn.Children(func() {
									ui.Row().Key("swarm-menu-inner-"+bee.ThreadID).Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).Children(func() {
										renderSwarmGlyph("menu-"+bee.ThreadID, bee, IconLG)
										ui.Column().Key("swarm-menu-meta-"+bee.ThreadID).Style(style.Grow(1), style.MinWidth(0), style.Gap(Space0)).Children(func() {
											ui.Row().Key("swarm-menu-title-"+bee.ThreadID).Style(style.Width(style.Fill), style.MinWidth(0), style.Align(style.Center), style.Gap(Space2)).Children(func() {
												menuTitle := swarmBeeDisplayTitle(bee.Task, bee.Name, locale.T("swmBee"))
												titleEl := ui.Text(menuTitle).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
												if bee.Task != "" {
													titleEl.Tooltip(bee.Task)
												}
												// 菜单每行同样带档位徽章，key 带 ThreadID 保证各子代理之间唯一。
												if bee.Tier != "" {
													renderSwarmTierChip("menu-tier-"+bee.ThreadID, swarmTierName(s, bee.Tier), bee.Tier, bee.ReadOnly)
												}
												statusColor := swarmStatusColor(beeStatus)
												ui.Row().Key("swarm-menu-status-"+bee.ThreadID).
													Style(style.NoShrink(true), style.Padding(Space0, Space1), style.Radius(RadiusXS), style.Background(statusColor.Alpha(0.12))).
													Children(func() {
														ui.Text(swarmStatusLabel(beeStatus)).
															Style(style.FontSize(uiFontBind(TypeMicro)), style.FontWeight(500), style.TextColor(statusColor), style.SingleLine(true))
													})
											})
											if swarmBeeTaskTitle(bee.Task) != "" && strings.TrimSpace(bee.Name) != "" {
												ui.Text(bee.Name).
													Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Width(style.Fill))
											}
										})
									})
								})

								if bee.Status == "running" {
									stopBusy := func() bool {
										_ = swarmStateSignal(s).Get()
										return s.swarmActionBusy("stop:" + bee.ThreadID)
									}
									IconButton(IconButtonProps{
										Key:      "swarm-menu-stop-" + bee.ThreadID,
										Icon:     IconSquare(),
										Label:    locale.T("swmFloatStopBeeA11y", "name", bee.Name),
										Tooltip:  locale.T("swmFloatStopBeeTip"),
										Size:     ControlSM,
										Variant:  ButtonDanger,
										Disabled: stopBusy,
										Loading:  stopBusy,
										OnClick: func() {
											s.stopSwarmBee(bee.ThreadID)
											open.Set(false)
											invalidateSwarmState(s)
										},
									})
								}
								if canUndock {
									IconButton(IconButtonProps{
										Key:     "swarm-menu-undock-" + bee.ThreadID,
										Icon:    IconArrowUpRight(),
										Label:   locale.T("swmFloatUndockBeeA11y", "name", bee.Name),
										Tooltip: locale.T("swmFloatUndockTip"),
										Size:    ControlSM,
										Variant: ButtonGhost,
										OnClick: func() {
											releaseSwarmAutoHeld(leadID, bee.ThreadID)
											markSwarmFailedBeeSeen(s, leadID, bee)
											open.Set(false)
											invalidateSwarmState(s)
										},
									})
								}
								IconButton(IconButtonProps{
									Key:     "swarm-menu-pop-" + bee.ThreadID,
									Icon:    IconSquareArrowOutUpRight(),
									Label:   locale.T("swmFloatPopOutA11y", "name", bee.Name),
									Tooltip: locale.T("swmFloatOpenWindowTip"),
									Size:    ControlSM,
									Variant: ButtonGhost,
									OnClick: func() {
										s.popOutSwarmBee(bee.ThreadID)
										markSwarmFailedBeeSeen(s, leadID, bee)
										open.Set(false)
										invalidateSwarmState(s)
									},
								})
							})
						}
					})
				})
			})

		ui.Dynamic(func() {
			f := frameMemo.Get()
			bees := swarmPanelBees(f, id)
			leadID := f.leadID
			running := 0
			hasFinished := false
			for _, h := range bees {
				if h.Status == "running" {
					running++
				} else {
					hasFinished = true
				}
			}
			if running > 1 || hasFinished {
				ui.Box().Key("swarm-menu-divider").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border), style.Margin(Space0, 0))
				if running > 1 {
					menuRow(menuRowProps{
						Key:      "swarm-menu-stop-all",
						Label:    locale.T("swmFloatStopAllA11y"),
						Icon:     IconCircleStop(),
						Title:    locale.T("swmFloatStopAllTitle"),
						Danger:   true,
						Disabled: s.swarmActionBusy("stop-all"),
						OnClick: func() {
							s.stopAllSwarmBees()
							open.Set(false)
							invalidateSwarmState(s)
						},
					})
				}
				if hasFinished {
					menuRow(menuRowProps{
						Key:      "swarm-menu-clear",
						Label:    locale.T("swmFloatClearFinishedA11y"),
						Icon:     IconTrash2(),
						Title:    locale.T("swmClearFinished"),
						Disabled: s.swarmActionBusy("clear"),
						OnClick: func() {
							s.clearFinishedSwarmBees()
							open.Set(false)
							invalidateSwarmState(s)
						},
					})
				}
			}

			// 聚合与分散的临时切换：只改内存里的覆盖，不写配置。
			ui.Box().Key("swarm-menu-divider-layout").Style(style.Width(style.Fill), style.Height(Hairline), style.Background(style.Palette.Border), style.Margin(Space0, 0))
			scatterLabel := locale.T("swmFloatScatter")
			scatterIcon := IconColumns3()
			if swarmAutoPopsFor(s, leadID) {
				scatterLabel = locale.T("swmFloatGather")
				scatterIcon = IconFoldVertical()
			}
			menuRow(menuRowProps{
				Key:   "swarm-menu-toggle-scatter",
				Label: scatterLabel,
				Icon:  scatterIcon,
				Title: scatterLabel,
				OnClick: func() {
					toggleSwarmAutoPops(s, leadID)
					open.Set(false)
					invalidateSwarmState(s)
				},
			})
			menuRow(menuRowProps{
				Key:   "swarm-menu-toggle-panel",
				Label: locale.T("swmFloatSummaryPanel"),
				Icon:  IconLayoutDashboard(),
				Title: locale.T("swmFloatOpenSummaryPanel"),
				OnClick: func() {
					s.toggleSwarmPanel()
					open.Set(false)
					invalidateSwarmState(s)
				},
			})
		})
	})
}

// renderBeeTimeline 渲染面板的对话视图，复用主会话的时间线行渲染。
func renderBeeTimeline(s *chatState, bee SwarmBee) {
	renderBeeTimelineWithRowCount(s, bee)
}

func renderBeeTimelineWithRowCount(s *chatState, bee SwarmBee) func() int {
	s.bindUIContext(ui.Current())
	// 视图刚挂载即重置揭示基线：浮窗关闭重开、切换子代理时，旧正文直接整段出现。
	s.resetRevealBaseline()

	type beeSnap struct {
		hasMessages     bool
		running         bool
		needScrollToEnd bool
		rowIDs          []string
		rows            map[string]timelineRowData
		onlyChangedID   string
	}

	ui.Effect(func() {
		if s != nil {
			ensureChatMarkdown(s)
		}
	})

	var (
		cachedThreadID string
		cachedExpanded uint64
		cachedRunning  bool
		cachedRowIDs   []string
		cachedRows     map[string]timelineRowData
	)

	compute := func() beeSnap {
		groupsOpenChanged := timelineSettingsChanged(s)

		s.mu.Lock()
		s.revealFrame++
		selectedID := s.selectedThreadID
		s.mu.Unlock()
		var runningTurnKey int
		for {
			runningTurnKey = timelineRunningTurnKey(s, selectedID)
			s.mu.Lock()
			if selectedID == s.selectedThreadID {
				break
			}
			selectedID = s.selectedThreadID
			s.mu.Unlock()
		}
		expandedRev := s.expandedRev
		running := bee.Status == "running"
		for _, thread := range s.threads {
			if thread.ID == bee.ThreadID {
				running = thread.IsRunning || thread.SwarmBusy
				break
			}
		}
		needRebuild := s.messagesRev != s.timelineCacheRev || s.timelineCacheMsgs == nil || expandedRev != s.timelineCacheExpandedRev || selectedID != s.timelineSnapshotThreadID || runningTurnKey != s.timelineSnapshotRunningTurn || groupsOpenChanged
		rev := s.messagesRev
		var (
			messages      []Message
			onlyChangedID string
		)
		if needRebuild && !groupsOpenChanged &&
			s.timelineCacheMsgs != nil &&
			len(s.timelineCacheMsgs) == len(s.messages) &&
			len(s.messages) > 0 &&
			len(s.timelineCacheItems) > 0 &&
			len(s.timelineSnapshotMsgs) == len(s.messages) &&
			s.timelineSnapshotThreadID == selectedID &&
			expandedRev == s.timelineCacheExpandedRev &&
			runningTurnKey == s.timelineSnapshotRunningTurn &&
			s.messagesRev == s.messagesTailCheckRev &&
			s.timelineCacheRev >= s.messagesTailBaseRev &&
			s.timelineCacheRev < s.messagesRev {
			n := len(s.messages)
			currLast := s.messages[n-1]
			prevLast := s.timelineCacheMsgs[n-1]
			lastBaseIdx := len(s.timelineCacheItems) - 1
			lastItem := s.timelineCacheItems[lastBaseIdx]
			if lastItem.kind == timelineItemSingle &&
				lastItem.msg.ID == currLast.ID &&
				lastItem.msgIndex == n-1 &&
				canTailStreamMessageUpdate(prevLast, currLast) {
				prevCacheRev := s.timelineCacheRev
				s.timelineCacheMsgs[n-1] = currLast
				s.timelineSnapshotMsgs[n-1] = makeMessageFingerprint(currLast)
				s.timelineCacheItems[lastBaseIdx].msg = currLast
				if s.lastAsstValid && s.lastAsstRev == prevCacheRev {
					s.lastAsstRev = rev
				}
				if s.maxTurnValid && s.maxTurnRev == prevCacheRev {
					s.maxTurnRev = rev
				}
				if s.swarmReportedValid && s.swarmReportedRev == prevCacheRev {
					s.swarmReportedRev = rev
				}
				s.timelineCacheRev = rev
				messages = s.timelineCacheMsgs
				needRebuild = false
				if cachedRows != nil && cachedThreadID == selectedID && cachedExpanded == expandedRev && cachedRunning == running {
					if _, exists := cachedRows[currLast.ID]; exists {
						onlyChangedID = currLast.ID
					}
				}
			}
		}
		if needRebuild {
			messages = slices.Clone(s.messages)
		}
		curUsage := s.threadUsage
		needScrollToEnd := s.takeScrollToEndLocked()
		var expanded map[string]bool
		if needRebuild {
			expanded = cloneBoolMap(s.expandedTool)
		}
		s.mu.Unlock()

		if needRebuild {
			items, fps := s.rebuildTimelineIncremental(selectedID, messages, expanded, liveToolGroupID(messages, running))
			s.mu.Lock()
			s.timelineCacheRev = rev
			s.timelineCacheMsgs = messages
			s.timelineCacheItems = items
			s.timelineAssembledValid = false
			s.timelineFinalSnapValid = false
			s.timelineCacheExpandedRev = expandedRev
			s.timelineSnapshotThreadID = selectedID
			s.timelineSnapshotMsgs = fps
			s.timelineSnapshotExpanded = cloneBoolMap(expanded)
			s.mu.Unlock()
		} else {
			messages = s.timelineCacheMsgs
		}

		if len(messages) == 0 {
			cachedRows = nil
			cachedRowIDs = nil
			return beeSnap{running: running}
		}

		var liveID string
		if running {
			if last := messages[len(messages)-1]; last.Role == "assistant" || last.Kind == "reasoning" {
				liveID = last.ID
			}
		}
		if liveID != "" {
			s.mu.Lock()
			s.lastLiveID = liveID
			s.mu.Unlock()
		}
		s.mu.Lock()
		lastLiveID := s.lastLiveID
		s.mu.Unlock()

		if onlyChangedID != "" {
			row := cachedRows[onlyChangedID]
			baseItem := s.timelineCacheItems[len(s.timelineCacheItems)-1]
			row.item = baseItem
			turnUsage, hasUsage := curUsage.Turns[baseItem.turnIndex]
			row.turnUsage = turnUsage
			row.hasUsage = hasUsage
			rowLiveID, rowLastLiveID := rowLiveIDsForItem(baseItem, liveID, lastLiveID)
			row.liveID = rowLiveID
			row.lastLiveID = rowLastLiveID
			cachedRows[onlyChangedID] = row
			return beeSnap{
				hasMessages:     true,
				running:         running,
				needScrollToEnd: needScrollToEnd,
				rowIDs:          cachedRowIDs,
				rows:            cachedRows,
				onlyChangedID:   onlyChangedID,
			}
		}

		// 只在运行中复制时间线缓存并补“回复中”指示项。
		items := s.timelineCacheItems
		if running {
			items = append(slices.Clone(items), runningIndicatorItem(selectedID))
		}
		lastAssistantPerTurn := s.lastAssistantPerTurn()
		latestTurn := -1
		if running {
			latestTurn = s.maxMessagesTurn()
		}

		rowIDs := make([]string, len(items))
		rows := make(map[string]timelineRowData, len(items))
		for i, item := range items {
			rowIDs[i] = item.id
			turnUsage, hasUsage := curUsage.Turns[item.turnIndex]
			isLastAssistant := itemHoldsTurnEnd(item, lastAssistantPerTurn) &&
				!turnRunSuppressesEnd(running, latestTurn, item.turnIndex)
			rowLiveID, rowLastLiveID := rowLiveIDsForItem(item, liveID, lastLiveID)
			rows[item.id] = timelineRowData{
				item:            item,
				liveID:          rowLiveID,
				lastLiveID:      rowLastLiveID,
				isLastAssistant: isLastAssistant,
				hasUsage:        hasUsage,
				turnUsage:       turnUsage,
				topGap:          timelineItemTopGap(items, i, 12),
			}
		}
		cachedThreadID = selectedID
		cachedExpanded = expandedRev
		cachedRunning = running
		cachedRowIDs = rowIDs
		cachedRows = rows
		return beeSnap{
			hasMessages:     true,
			running:         running,
			needScrollToEnd: needScrollToEnd,
			rowIDs:          rowIDs,
			rows:            rows,
		}
	}

	initSnap := compute()
	hasMessagesSig := ui.NewSignal(initSnap.hasMessages)
	runningSig := ui.NewSignal(initSnap.running)
	rowIDsSig := ui.NewSignalFunc(initSnap.rowIDs, slices.Equal[[]string])
	latestRows := initSnap.rows
	rowSigs := make(map[string]*ui.Signal[timelineRowData])
	scrollToEndLoop := ui.OnFrame(func(ui.Frame) bool {
		if s != nil && s.chatList.consumePendingScrollToEnd() {
			s.chatList.ScrollToEnd()
		}
		return false
	})
	scrollToEndLoop.Stop()
	if initSnap.needScrollToEnd {
		applyChatScroll(s, chatScrollToEnd, scrollToEndLoop)
	}

	beeRunning := func() bool {
		if s == nil {
			return bee.Status == "running"
		}
		_ = swarmStateSignal(s).Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		for _, thread := range s.threads {
			if thread.ID == bee.ThreadID {
				return thread.IsRunning || thread.SwarmBusy
			}
		}
		return bee.Status == "running"
	}
	type beeTimelineRevision struct {
		timeline uint64
		running  bool
	}
	ui.Watch(func() beeTimelineRevision {
		return beeTimelineRevision{s.timelineSignal().Get().rev, beeRunning()}
	}, func(_, _ beeTimelineRevision) {
		snap := compute()
		latestRows = snap.rows
		hasMessagesSig.Set(snap.hasMessages)
		runningSig.Set(snap.running)
		if snap.onlyChangedID != "" {
			if sig := rowSigs[snap.onlyChangedID]; sig != nil {
				if data, ok := latestRows[snap.onlyChangedID]; ok {
					sig.Set(data)
				}
			}
			if snap.needScrollToEnd {
				applyChatScroll(s, chatScrollToEnd, scrollToEndLoop)
			}
			return
		}
		rowIDsSig.Set(snap.rowIDs)
		for id, sig := range rowSigs {
			if data, ok := latestRows[id]; ok {
				sig.Set(data)
			}
		}
		if snap.needScrollToEnd {
			applyChatScroll(s, chatScrollToEnd, scrollToEndLoop)
		}
	})

	root := ui.Column().Key("swarm-timeline-root").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	root.Children(func() {
		ui.Show(hasMessagesSig, func() {
			var listEl *ui.ListElement[string, string]
			rowWidth := ui.NewSignal(float32(0))
			listEl = ui.List(rowIDsSig, func(id string) string { return id }, func(id string, _ ui.ListRow) {
				initial, ok := latestRows[id]
				if !ok {
					return
				}
				rowSig := ui.NewSignalFunc(initial, timelineRowDataEqual)
				rowSigs[id] = rowSig
				ui.OnCleanup(func() {
					delete(rowSigs, id)
				})
				mountTimelineRow(s, rowSig, rowWidth)
			})
			listEl.OnWidth(func(w float32) { rowWidth.Set(w) })
			listEl.FollowEnd().HoldRow(func() (int, float32, bool) {
				s.chatHoldPlace.Store(false)
				first, last := listEl.Visible()
				if first >= last {
					return 0, 0, false
				}
				if first+1 < last {
					return first + 1, 0, true
				}
				return first, 0, true
			})
			listEl.Key("swarm-timeline").
				Style(style.Grow(1), style.MinHeight(0), style.Padding(Space3, Space4))
			s.chatList.attach(listEl)
			ui.OnCleanup(func() {
				s.chatList.detach(listEl)
			})
		}, func() {
			ui.Column().Key("swarm-timeline-empty").Style(style.Grow(1), style.Width(style.Fill), style.Justify(style.Center), style.Align(style.Center), style.Gap(Space2)).Children(func() {
				ui.Show(runningSig, func() {
					renderRunningGlyph("bee-float-run-timeline-empty-"+bee.ThreadID, 14, style.Palette.Accent)
					ui.Text(locale.T("swmFloatRunningTask")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				}, func() {
					ui.Text(locale.T("swmFloatNoRecords")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				})
			})
		})
	})
	return func() int {
		if !hasMessagesSig.Peek() {
			return 0
		}
		return len(rowIDsSig.Peek())
	}
}

// swarmPersonaInfo 记录 bee 的预设人设、图标与配色。
type swarmPersonaInfo struct {
	Name  string
	Asset string
	Color style.Color
}

// swarmRosterPersonas 是 mcode 的 25 位预设 Swarm 协作者名单与配色。
var swarmRosterPersonas = []swarmPersonaInfo{
	{"Aria", "swarm-bee-01.svg", ThemeIdentity("Aria")},
	{"Bram", "swarm-bee-02.svg", ThemeIdentity("Bram")},
	{"Cora", "swarm-bee-03.svg", ThemeIdentity("Cora")},
	{"Dean", "swarm-bee-04.svg", ThemeIdentity("Dean")},
	{"Eva", "swarm-bee-05.svg", ThemeIdentity("Eva")},
	{"Finn", "swarm-bee-06.svg", ThemeIdentity("Finn")},
	{"Gwen", "swarm-bee-07.svg", ThemeIdentity("Gwen")},
	{"Hugo", "swarm-bee-08.svg", ThemeIdentity("Hugo")},
	{"Iris", "swarm-bee-09.svg", ThemeIdentity("Iris")},
	{"Jude", "swarm-bee-10.svg", ThemeIdentity("Jude")},
	{"Kai", "swarm-bee-11.svg", ThemeIdentity("Kai")},
	{"Leo", "swarm-bee-12.svg", ThemeIdentity("Leo")},
	{"Milo", "swarm-bee-13.svg", ThemeIdentity("Milo")},
	{"Nora", "swarm-bee-14.svg", ThemeIdentity("Nora")},
	{"Owen", "swarm-bee-15.svg", ThemeIdentity("Owen")},
	{"Pia", "swarm-bee-16.svg", ThemeIdentity("Pia")},
	{"Quinn", "swarm-bee-17.svg", ThemeIdentity("Quinn")},
	{"Remy", "swarm-bee-18.svg", ThemeIdentity("Remy")},
	{"Sora", "swarm-bee-19.svg", ThemeIdentity("Sora")},
	{"Theo", "swarm-bee-20.svg", ThemeIdentity("Theo")},
	{"Uma", "swarm-bee-21.svg", ThemeIdentity("Uma")},
	{"Vera", "swarm-bee-22.svg", ThemeIdentity("Vera")},
	{"Wynn", "swarm-bee-23.svg", ThemeIdentity("Wynn")},
	{"Yuki", "swarm-bee-24.svg", ThemeIdentity("Yuki")},
	{"Zoe", "swarm-bee-25.svg", ThemeIdentity("Zoe")},
}

// findSwarmPersona 根据 bee 名称匹配对应的人设，带轮次后缀（如 "Birch 2"）时归一化匹配。
func findSwarmPersona(name string) swarmPersonaInfo {
	trimmed := strings.TrimSpace(name)
	bare := trimmed
	if idx := strings.LastIndex(bare, " "); idx != -1 {
		if _, err := strconv.Atoi(bare[idx+1:]); err == nil {
			bare = strings.TrimSpace(bare[:idx])
		}
	}
	for _, p := range swarmRosterPersonas {
		if strings.EqualFold(p.Name, bare) {
			return p
		}
	}
	color := swarmAvatarColor(name)
	var h uint32
	for _, b := range []byte(name) {
		h = h*31 + uint32(b)
	}
	assetIdx := (int(h) % len(swarmRosterPersonas)) + 1
	asset := fmt.Sprintf("swarm-bee-%02d.svg", assetIdx)
	return swarmPersonaInfo{
		Name:  name,
		Asset: asset,
		Color: color,
	}
}

var (
	beeIconCacheMu sync.Mutex
	beeIconCache   = make(map[string]*ui.SVG)
)

// safePersonaIcon 安全解析并缓存 icons_assets 下的 SVG 图标，资源缺失时不 panic。
func safePersonaIcon(name string) *ui.SVG {
	beeIconCacheMu.Lock()
	defer beeIconCacheMu.Unlock()
	if icon, ok := beeIconCache[name]; ok {
		return icon
	}
	data, err := bundledAssets.ReadFile("icons_assets/" + name)
	if err != nil {
		return nil
	}
	icon, err := ui.ParseSVG(data)
	if err != nil {
		return nil
	}
	beeIconCache[name] = icon
	return icon
}

// formatSwarmDuration 格式化耗时（如“7分钟46秒”）。
func formatSwarmDuration(started time.Time, finished *time.Time) string {
	return formatSwarmDurationAt(started, finished, time.Now())
}

// formatSwarmDurationAt 按指定当前时刻格式化耗时。
func formatSwarmDurationAt(started time.Time, finished *time.Time, now time.Time) string {
	if started.IsZero() {
		return ""
	}
	end := now
	if finished != nil && !finished.IsZero() {
		end = *finished
	}
	dur := end.Sub(started)
	if dur < 0 {
		dur = 0
	}
	mins := int(dur.Minutes())
	secs := int(dur.Seconds()) % 60
	if mins > 0 {
		return locale.T("swmDurationMinSec", "mins", mins, "secs", secs)
	}
	return locale.T("swmDurationSec", "secs", secs)
}

// formatSwarmShortDuration 格式化短耗时（如“7m 45s”）。
func formatSwarmShortDuration(started time.Time, finished *time.Time) string {
	return formatSwarmShortDurationAt(started, finished, time.Now())
}

// formatSwarmShortDurationAt 按指定当前时刻格式化短耗时。
func formatSwarmShortDurationAt(started time.Time, finished *time.Time, now time.Time) string {
	if started.IsZero() {
		return ""
	}
	end := now
	if finished != nil && !finished.IsZero() {
		end = *finished
	}
	return formatDuration(end.Sub(started))
}

// renderSwarmGlyph 渲染 bee 的几何徽章或首字圆形头像。
func renderSwarmGlyph(keyPrefix string, h SwarmBee, size float32) {
	persona := findSwarmPersona(h.Name)
	icon := safePersonaIcon(persona.Asset)

	Avatar(AvatarProps{
		Key:        keyPrefix + "-glyph-container",
		Name:       h.Name,
		Icon:       icon,
		Size:       size,
		FontSize:   size * 0.45,
		Foreground: persona.Color,
		Background: persona.Color.Alpha(0.16),
		Border:     persona.Color.Alpha(0.32),
		Gradient:   true,
	})
}
