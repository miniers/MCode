package mcodeui

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// threadChangeStatsTTL 是空闲状态下改动统计缓存的刷新间隔。
// 统计走 statOnly 只跑一次 numstat，开销小；空闲 15 秒重取一次，
// 覆盖会话在后台跑完、切回时 lastRunning 没经历 true→false 的情况。
var (
	threadChangeStatsTTL       = 15 * time.Second
	threadChangeStatsIdleSlack = 50 * time.Millisecond
)

// threadChangeStatsIdleStop 是空闲刷新停止的阈值：会话结束超过该时长后不再按 TTL 重拉，
// 避免长期后台的老会话每 15 秒起一次 numstat。首次加载、运行刚结束与 dirty 补刷不受限制。
const threadChangeStatsIdleStop = 6 * time.Hour

func shouldIdleRefreshThreadChangeStats(endedAt time.Time) bool {
	return endedAt.IsZero() || time.Since(endedAt) <= threadChangeStatsIdleStop
}

var (
	threadChangeStatsMu     sync.Mutex
	threadChangeStatsStates = make(map[*chatState]*threadChangeStats)
)

// threadChangeStats 维护单个窗口各会话的改动统计缓存。
// 按会话分开保存：切换会话时直接命中该会话上一次的结果，不必重跑整会话 diff
// （一轮统计要对最近 50 个轮次各起一个 git numstat，大会话切换时就是几十个子进程）。
type threadChangeStats struct {
	byThread map[string]*threadChangeStatsEntry
}

// threadChangeStatsEntry 是一个会话的改动统计与加载状态。
type threadChangeStatsEntry struct {
	additions   int
	deletions   int
	files       int
	loading     bool
	dirty       bool
	loadedAt    time.Time
	endedAt     time.Time
	lastRunning bool
	// idleRefresh 是下一次空闲重拉的定时器。数字没变时不再整窗重绘，
	// 不能再靠下一次渲染来发现 TTL 到期，所以由它自己叫醒一次。
	idleRefresh *time.Timer
}

// kThreadChangeStatsCache 是统计缓存保留的会话数上限，超出时淘汰最久未加载的会话。
// 一条缓存只有三个数字，留几十个会话的开销可以忽略。
const kThreadChangeStatsCache = 50

// ensureThreadChangeStats 按需在后台刷新指定会话的增删行统计。
// 会话切换、运行刚结束（isRunning 由 true 变 false）或空闲超过 15 秒时重新拉取；
// endedAt 是会话结束时间，零值表示未知（仍按 TTL 刷新），结束超过 threadChangeStatsIdleStop 后停止 TTL 刷新。
func (s *chatState) ensureThreadChangeStats(threadID string, isRunning bool, endedAt time.Time) {
	if s == nil || threadID == "" {
		return
	}
	threadChangeStatsMu.Lock()
	st := threadChangeStatsStates[s]
	if st == nil || st.byThread == nil {
		st = &threadChangeStats{byThread: make(map[string]*threadChangeStatsEntry)}
		threadChangeStatsStates[s] = st
	}
	entry := st.byThread[threadID]
	if entry == nil {
		entry = &threadChangeStatsEntry{}
		st.byThread[threadID] = entry
		trimThreadChangeStatsLocked(st, threadID)
	}
	wasRunning := entry.lastRunning
	entry.lastRunning = isRunning
	entry.endedAt = endedAt
	if isRunning || !shouldIdleRefreshThreadChangeStats(endedAt) {
		stopThreadChangeStatsIdleRefreshLocked(entry)
	}
	if wasRunning && !isRunning && entry.loading {
		entry.dirty = true
	}
	needLoad := false
	switch {
	case entry.loadedAt.IsZero() && !entry.loading:
		needLoad = true
	case entry.loading:
		// 已有加载在途，等它落地。
	case entry.dirty && !entry.loading:
		// 在途加载期间运行刚结束，补刷一次。
		entry.dirty = false
		needLoad = true
	case wasRunning && !isRunning:
		// 运行刚结束，改动可能已经变化，强制刷新一次。
		// 结束超过 6 小时后定时器已经停掉；这一轮新的结束时间让它重新挂上。
		needLoad = true
	case !isRunning && time.Since(entry.loadedAt) >= threadChangeStatsTTL &&
		shouldIdleRefreshThreadChangeStats(endedAt):
		needLoad = true
	}
	if !needLoad {
		if !isRunning && !entry.loading && !entry.loadedAt.IsZero() &&
			entry.idleRefresh == nil && shouldIdleRefreshThreadChangeStats(endedAt) {
			scheduleThreadChangeStatsIdleRefreshLocked(s, threadID, entry)
		}
		threadChangeStatsMu.Unlock()
		return
	}
	entry.loading = true
	stopThreadChangeStatsIdleRefreshLocked(entry)
	threadChangeStatsMu.Unlock()

	go func(tid string, entry *threadChangeStatsEntry) {
		// 只要三个数字：统计走 statOnly，不生成 diff 正文，也不逐个轮次起 git 子进程。
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		stats, err := s.client.DiffStats(ctx, tid)
		add, del, files := 0, 0, 0
		if err == nil {
			add, del, files = stats.Additions, stats.Deletions, stats.Files
		}

		threadChangeStatsMu.Lock()
		cur := threadChangeStatsStates[s]
		if cur == nil || cur.byThread[tid] != entry {
			threadChangeStatsMu.Unlock()
			return
		}
		entry.loading = false
		entry.loadedAt = time.Now()
		changed := false
		// 出错或解析失败时清零，不提示；原本全零时跳过重绘。
		if err != nil {
			if entry.additions != 0 || entry.deletions != 0 || entry.files != 0 {
				entry.additions, entry.deletions, entry.files = 0, 0, 0
				changed = true
			}
		} else if entry.additions != add || entry.deletions != del || entry.files != files {
			entry.additions, entry.deletions, entry.files = add, del, files
			changed = true
		}
		shouldRedraw := changed || entry.dirty
		if !entry.lastRunning && shouldIdleRefreshThreadChangeStats(entry.endedAt) {
			scheduleThreadChangeStatsIdleRefreshLocked(s, tid, entry)
		}
		threadChangeStatsMu.Unlock()
		if shouldRedraw {
			s.publishComposerAux()
			s.invalidate()
		}
	}(threadID, entry)
}

// scheduleThreadChangeStatsIdleRefreshLocked 在会话仍空闲且未超阈值时挂一次定时器，
// 到期后直接触发 ensureThreadChangeStats，不再借助重绘来驱动 TTL。调用方需持有 threadChangeStatsMu。
func scheduleThreadChangeStatsIdleRefreshLocked(s *chatState, threadID string, entry *threadChangeStatsEntry) {
	if s == nil || entry == nil || entry.idleRefresh != nil {
		return
	}
	delay := threadChangeStatsTTL - time.Since(entry.loadedAt)
	if delay < 0 {
		delay = 0
	}
	delay += threadChangeStatsIdleSlack
	var timer *time.Timer
	timer = time.AfterFunc(delay, func() {
		threadChangeStatsMu.Lock()
		cur := threadChangeStatsStates[s]
		active := cur != nil && cur.byThread[threadID] == entry && entry.idleRefresh == timer
		if active {
			entry.idleRefresh = nil
		}
		threadChangeStatsMu.Unlock()
		if !active {
			return
		}

		s.mu.Lock()
		closed := s.closed
		selected := s.selectedThreadID
		running := false
		if !closed && selected == threadID {
			for _, th := range s.threads {
				if th.ID == threadID {
					running = th.IsRunning || th.SwarmBusy
					break
				}
			}
		}
		s.mu.Unlock()
		if closed || selected != threadID || running {
			return
		}

		s.ensureThreadChangeStats(threadID, false, threadEndedAt(s, threadID))
	})
	entry.idleRefresh = timer
}

// stopThreadChangeStatsIdleRefreshLocked 停掉条目上的空闲重拉定时器。调用方需持有 threadChangeStatsMu。
func stopThreadChangeStatsIdleRefreshLocked(entry *threadChangeStatsEntry) {
	if entry == nil || entry.idleRefresh == nil {
		return
	}
	entry.idleRefresh.Stop()
	entry.idleRefresh = nil
}

// threadEndedAt 返回会话最后一轮的结束时间；该轮仍在运行、不属于当前选中会话或没有可解析的完成时间时返回零值。
// 不用 Thread.UpdatedAt：改名等操作也会刷新它，那不是会话结束时间。
// 扫描全程持 s.mu，防止与 UpsertMessages 原地写切片发生数据竞争；且在进统计缓存前调用，不与 threadChangeStatsMu 交叉持锁。
func threadEndedAt(s *chatState, threadID string) time.Time {
	if s == nil || threadID == "" {
		return time.Time{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selectedThreadID != threadID {
		return time.Time{}
	}
	msgs := s.messages

	maxTurn := 0
	found := false
	for _, m := range msgs {
		if m.TurnID == "" && m.TurnIndex < 0 {
			continue
		}
		if !found || m.TurnIndex > maxTurn {
			maxTurn = m.TurnIndex
			found = true
		}
	}
	if !found {
		return time.Time{}
	}
	var endedAt time.Time
	for _, m := range msgs {
		if m.TurnID == "" && m.TurnIndex < 0 {
			continue
		}
		if m.TurnIndex != maxTurn {
			continue
		}
		if m.TurnStatus == "running" || m.TurnStatus == "starting" {
			return time.Time{}
		}
		if t, err := time.Parse(time.RFC3339Nano, m.TurnCompletedAt); err == nil && t.After(endedAt) {
			endedAt = t
		}
	}
	return endedAt
}

// trimThreadChangeStatsLocked 把统计缓存裁剪到 kThreadChangeStatsCache 个会话。
// 在途加载及刚创建的当前会话条目不参与淘汰。调用方需持有 threadChangeStatsMu。
func trimThreadChangeStatsLocked(st *threadChangeStats, keep string) {
	for len(st.byThread) > kThreadChangeStatsCache {
		oldestID := ""
		var oldest time.Time
		for id, e := range st.byThread {
			if id == keep || e.loading {
				continue
			}
			if oldestID == "" || e.loadedAt.Before(oldest) {
				oldestID, oldest = id, e.loadedAt
			}
		}
		if oldestID == "" {
			return
		}
		stopThreadChangeStatsIdleRefreshLocked(st.byThread[oldestID])
		delete(st.byThread, oldestID)
	}
}

// invalidateThreadChangeStats 清零指定会话的改动统计缓存时间，下次渲染时触发重拉。
func invalidateThreadChangeStats(s *chatState, threadID string) {
	if s == nil || threadID == "" {
		return
	}
	threadChangeStatsMu.Lock()
	defer threadChangeStatsMu.Unlock()
	st := threadChangeStatsStates[s]
	if st == nil {
		return
	}
	entry := st.byThread[threadID]
	if entry == nil {
		return
	}
	stopThreadChangeStatsIdleRefreshLocked(entry)
	entry.loadedAt = time.Time{}
	if entry.loading {
		entry.dirty = true
	}
}

// releaseThreadChangeStats 在窗口关闭时停掉全部空闲定时器并清理改动统计缓存。
func releaseThreadChangeStats(s *chatState) {
	threadChangeStatsMu.Lock()
	if st := threadChangeStatsStates[s]; st != nil {
		for _, e := range st.byThread {
			stopThreadChangeStatsIdleRefreshLocked(e)
		}
	}
	delete(threadChangeStatsStates, s)
	threadChangeStatsMu.Unlock()
}

// threadChangeStatsFor 返回指定会话的增删行统计缓存；未加载过或属于其它会话时 ok 为 false。
func threadChangeStatsFor(s *chatState, threadID string) (add, del, files int, ok bool) {
	if s == nil || threadID == "" {
		return 0, 0, 0, false
	}
	threadChangeStatsMu.Lock()
	defer threadChangeStatsMu.Unlock()
	st := threadChangeStatsStates[s]
	if st == nil {
		return 0, 0, 0, false
	}
	entry := st.byThread[threadID]
	if entry == nil || entry.loadedAt.IsZero() {
		return 0, 0, 0, false
	}
	return entry.additions, entry.deletions, entry.files, true
}

type threadChangeStatsSnap struct {
	add   int
	del   int
	files int
}

// renderThreadChangesTab 渲染输入框上方的紧凑统计行：
// 左侧是改动文件胶囊（文件数加增删行数，点击打开改动面板），中间是调用方传入的状态胶囊，
// 右侧是「会话统计」按钮，几种信息共用一行，时间线底部不再重复占行。
// 窄屏时胶囊可以换行，避免把右侧按钮挤出行外。
func renderThreadChangesTab(s *chatState, add, del, files int, capsules []composerCapsule) {
	renderThreadChangesTabFloating(s, add, del, files, capsules, false)
}

func renderThreadChangesTabFloating(s *chatState, add, del, files int, capsules []composerCapsule, floating bool) {
	renderThreadChangesRow(s, s.chatSelectedThreadID(), floating, func() threadChangeStatsSnap {
		return threadChangeStatsSnap{add: add, del: del, files: files}
	}, func() []composerCapsule { return capsules })
}

func renderThreadChangesRowReactive(s *chatState, threadID string, floating bool, capsules func() []composerCapsule) {
	statsMemo := ui.NewMemo(func() threadChangeStatsSnap {
		if s != nil {
			_ = s.composerAuxSignal().Get()
		}
		add, del, files, ok := threadChangeStatsFor(s, threadID)
		if !ok {
			return threadChangeStatsSnap{}
		}
		return threadChangeStatsSnap{add: add, del: del, files: files}
	})
	renderThreadChangesRow(s, threadID, floating, statsMemo.Get, capsules)
}

func renderThreadChangesRow(s *chatState, threadID string, floating bool, stats func() threadChangeStatsSnap, capsules func() []composerCapsule) {
	ui.Row().Key("composer-changes-row").
		Style(style.Width(style.Fill), style.Gap(Space3), style.Wrap(true), style.Align(style.Center)).
		PassThrough(true).
		Children(func() {
			renderThreadChangesTabButton(s, stats, floating)
			ui.ForStore(capsules, func(c composerCapsule) string { return c.Key }, func(c *ui.Store[composerCapsule]) {
				renderComposerCapsuleStore(s, c)
			})
			ui.Spacer()
			renderSessionStatsButtonFloating(s, threadID, "composer-session-stats", floating)
		})
}

func renderThreadChangesTabButton(s *chatState, stats func() threadChangeStatsSnap, floating bool) {
	tab := ui.ButtonBase().Key("composer-changes-tab").
		Label(func() string {
			return locale.T("cmpFilesCount", "count", stats().files)
		}).
		Tooltip(locale.T("cmpChangesTabTip")).
		OnClick(func() {
			s.toggleGitTabScope("session")
		})
	tabStyle := style.Of(
		style.Height(ControlSM),
		style.Radius(RadiusLG),
		style.Padding(Space0, Space3),
		style.BorderWidth(Hairline),
		style.BorderColor(style.Palette.Border),
		composerPressStyle(true),
	)
	if floating {
		tab.Group().Style(tabStyle, style.Background(style.Palette.Surface))
	} else {
		tab.Style(tabStyle, composerHoverBgStyle(false, false))
	}
	tab.Children(func() {
		if floating {
			composerFloatingOverlay("composer-changes-tab-hover", RadiusLG, nil)
		}
		ui.Row().Key("composer-changes-tab-content").
			Style(style.Gap(Space2), style.Align(style.Center)).
			Children(func() {
				ui.Text(func() string {
					return locale.T("cmpFilesCount", "count", stats().files)
				}).
					Style(style.FontSize(scaledFontBind(TypeCaption)), style.TextColor(style.Palette.Text))
				ui.Show(func() bool { return stats().add > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("+%d", stats().add)
					}).
						Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Success))
				})
				ui.Show(func() bool { return stats().del > 0 }, func() {
					ui.Text(func() string {
						return fmt.Sprintf("-%d", stats().del)
					}).
						Style(style.FontSize(scaledFontBind(TypeCaption)), style.FontWeight(500), style.TextColor(style.Palette.Danger))
				})
			})
	})
}
