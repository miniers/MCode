package mcodeui

import (
	"fmt"
	"math"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 侧边栏会话行的悬停信息卡，以及紧凑模式下超长标题的跑马灯。
//
// 两者都依赖「指针停在行上」这一瞬时状态，但 mygo 的悬停只在指针位于元素上时为真：
// 指针移到卡片上时行会立刻失去悬停。因此卡片用包级状态机记住进入/离开时刻，再用
// 180ms 宽限窗口盖住「把指针移到卡片上」这段时间。chatState 在禁改的 model.go 里，
// 状态只能放包级变量（与 sidebarBeeFolded 同一做法），并提供测试用的 reset。

const (
	// sidebarHoverCardWarmup 是鼠标停在会话行上多久后才显示悬停卡。
	sidebarHoverCardWarmup = 650 * time.Millisecond
	// sidebarHoverCardGrace 是指针离开会话行后的宽限时间：留出移到卡片上的时间。
	sidebarHoverCardGrace = 180 * time.Millisecond
	// sidebarHoverCardWarm 是「温热」窗口：离开后 3 秒内回到同一行立即出卡，避免反复闪卡。
	sidebarHoverCardWarm = 3 * time.Second
	// sidebarHoverCardWidth 是卡片宽度。
	sidebarHoverCardWidth float32 = 312
	// sidebarHoverCardIn 是卡片入场（右移 4px + 淡入）的时长。
	sidebarHoverCardIn = 160 * time.Millisecond
	// sidebarMarqueeDelay 是悬停后开始滚动的延迟。
	sidebarMarqueeDelay = 600 * time.Millisecond
	// sidebarMarqueeMinOverflow 是启用跑马灯的最小溢出宽度（px）：差得太少不值得滚。
	sidebarMarqueeMinOverflow float32 = 8
)

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
// sidebarHoverState 记录当前悬停的会话行与进入/离开时刻。
// win 用来把状态绑定到某个窗口：ui.Services 是窗口级持久值，换窗口时整份状态清零。
type sidebarHoverState struct {
	mu        sync.Mutex
	win       ui.Services
	threadID  string
	projectID string
	enteredAt time.Time
	leftAt    time.Time
}

var sidebarHover sidebarHoverState

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
type sidebarMarqueeKey struct {
	win ui.Services
	key string
}

var (
	sidebarMarqueeMu    sync.Mutex
	sidebarMarqueeStart = make(map[sidebarMarqueeKey]time.Time)
)

// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
// resetSidebarHoverStateLocked 清空状态，调用方需持有 mu。
func (st *sidebarHoverState) resetLocked(win ui.Services) {
	st.win = win
	st.threadID = ""
	st.projectID = ""
	st.enteredAt = time.Time{}
	st.leftAt = time.Time{}
}

// resetSidebarHoverCardForTest 清空悬停卡和跑马灯的包级状态，避免测试之间串味。
func resetSidebarHoverCardForTest() {
	sidebarHover.mu.Lock()
	// TODO(mygo 1.0): ui.Services is gone: take c := ui.Current() before a goroutine starts and change signals in c.Post
	sidebarHover.resetLocked(ui.Services{})
	sidebarHover.mu.Unlock()
	sidebarMarqueeMu.Lock()
	clear(sidebarMarqueeStart)
	sidebarMarqueeMu.Unlock()
}

// observe 推进悬停状态机：返回本帧是否应显示卡片，以及需要等多久再请求下一帧。
// 返回的等待时长用于 c.After：预热结束时出卡、宽限期结束时收卡，两处都要下一帧。
// 状态按窗口级的 ui.Services 隔离，换窗口不会继承上一个窗口的悬停。
func (st *sidebarHoverState) observe(now time.Time, threadID, projectID string, hovered bool) (bool, time.Duration) {
	c := ui.Current()
	st.mu.Lock()
	defer st.mu.Unlock()

	// 状态按窗口隔离：上一个窗口刚离开的会话行与时刻不能带进新窗口，
	// 否则新窗口第一帧就会落进 180ms 宽限期，在从未悬停的情况下把卡片显示出来。
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	win := c.Services()
	if st.win != win {
		st.resetLocked(win)
	}

	if hovered {
		switch {
		case st.threadID != threadID:
			st.threadID, st.projectID = threadID, projectID
			st.enteredAt, st.leftAt = now, time.Time{}
		case !st.leftAt.IsZero():
			// 回到同一行：3 秒内视为温热，直接跳过预热。
			if now.Sub(st.leftAt) < sidebarHoverCardWarm {
				st.enteredAt = now.Add(-sidebarHoverCardWarmup)
			} else {
				st.enteredAt = now
			}
			st.leftAt = time.Time{}
		}
		if elapsed := now.Sub(st.enteredAt); elapsed < sidebarHoverCardWarmup {
			return false, sidebarHoverCardWarmup - elapsed
		}
		return true, 0
	}

	// 未悬停：只有当前记录的那一行负责记离开时间与收卡。
	if st.threadID != threadID {
		return false, 0
	}
	if st.leftAt.IsZero() {
		st.leftAt = now
	}
	if since := now.Sub(st.leftAt); since < sidebarHoverCardGrace {
		return true, sidebarHoverCardGrace - since
	}
	return false, 0
}

// renderSidebarHoverCard 渲染会话行的悬停信息卡。
// 只读展示 Thread 摘要字段；卡片外壳用 ui.PopoverBase（禁 ui.Popover）。
func renderSidebarHoverCard(s *chatState, row ui.Element, hovered bool, o sidebarThreadRowOptions, thVal Thread) {
	c := ui.Current()
	if s == nil || thVal.ID == "" {
		return
	}
	ws := getWorktreeUIState(s)
	ws.mu.Lock()
	showMoveToProject := ws.moveToProjectOpen && ws.moveToProjectThreadID == thVal.ID
	ws.mu.Unlock()
	if showMoveToProject {
		// shortcut: mygo#2634 同一锚点不能同时打开两个浮层，上游修复后删除这段判断
		hovered = false
	}
	open, wait := sidebarHover.observe(c.Now(), thVal.ID, o.projectID, hovered)
	if wait > 0 && !showMoveToProject {
		c.After(wait)
	}
	if showMoveToProject || !open {
		return
	}

	// 局部开关：PopoverBase 点外部或 Esc 时把它置回 false，下一帧由状态机重新决定。
	panelOpen := true
	winW, winH := c.Size()
	panel := PopoverCard(row, PopoverProps{Key: "hover-card-" + thVal.ID, Open: &panelOpen, Width: sidebarHoverCardWidth, MaxWidth: max(1, winW-Space8), MaxHeight: max(1, winH-Space8)}, func() {
		ui.ScrollView().Key("hover-card-scroll-" + thVal.ID).Style(ui.Style{MaxHeight: style.Px(max(1, winH-Space8-Space4))}).Children(func() {
			ui.Column().Key("hover-card-body-" + thVal.ID).
				Style(ui.Style{Width: style.Fill, Gap: Space2}).
				Children(func() {
					renderSidebarHoverCardBody(s, thVal)
				})
		})
	})
	// TODO(mygo 1.0): .AttachTo is not in 1.0: see docs/ui/migration.md
	panel.AttachTo(row, style.AnchorTopEnd, style.AnchorTopStart)
}

// renderSidebarHoverCardBody 渲染卡片内容：标题、派生来源、项目、分支、worktree、
// 供应商与模型、状态、AI 用时、上下文、最近活动。没有数据源的字段不展示。
func renderSidebarHoverCardBody(s *chatState, thVal Thread) {
	c := ui.Current()
	title := thVal.Title
	if title == "" {
		title = locale.T("sideThreadNew")
	}
	_, winH := c.Size()
	ui.ScrollView().Key("hover-card-title-scroll-" + thVal.ID).Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(max(1, winH/3))}).Children(func() {
		ui.Text(title).
			Style(ui.Style{FontSize: sidebarFont(FontSizeThreadTitle), FontWeight: 500, TextColor: ThemePrimaryText()})
	})

	if thVal.ForkedFromThreadID != "" {
		source := s.threadTitleByID(thVal.ForkedFromThreadID)
		if source == "" {
			source = thVal.ForkedFromThreadID
		}
		label := locale.T("sideHoverContinuedFrom")
		if thVal.ForkedFromMessageID != "" {
			label = locale.T("sideHoverForkedFrom")
		}
		hoverCardField("hover-card-fork-"+thVal.ID, label, source)
	}

	if name := filepath.Base(s.projectPathByID(thVal.ProjectID)); name != "" && name != "." && name != string(filepath.Separator) {
		hoverCardField("hover-card-project-"+thVal.ID, locale.T("sideHoverProject"), name)
	}

	worktree := s.aiWorktree(thVal.ID)
	if worktree.Branch != "" {
		hoverCardField("hover-card-branch-"+thVal.ID, locale.T("sideHoverBranch"), worktree.Branch)
	}
	if worktree.Path != "" {
		hoverCardField("hover-card-worktree-"+thVal.ID, "Worktree", worktree.Path)
	}

	var modelParts []string
	if provider := s.providerDisplayName(thVal.Provider); provider != "" {
		modelParts = append(modelParts, provider)
	}
	if thVal.Model != "" {
		modelParts = append(modelParts, thVal.Model)
	}
	hoverCardField("hover-card-model-"+thVal.ID, locale.T("sideHoverModel"), strings.Join(modelParts, " · "))

	statusKey, dot := sidebarHoverCardStatusInfo(s, thVal)
	status := locale.T(statusKey)
	ui.Row().Key("hover-card-status-" + thVal.ID).Style(ui.Style{Width: style.Fill, Gap: Space3, Align: style.Center}).Children(func() {
		ui.Text(locale.T("sideHoverStatus")).Style(ui.Style{FontSize: sidebarFont(FontSizeProjectName), TextColor: ThemeSecondaryText(), MinWidth: 76})
		StatusDot(nil, dot, status)
		ui.Text(status).Style(ui.Style{FontSize: sidebarFont(FontSizeCallout), TextColor: ThemePrimaryText(), MaxLines: 1})
	})
	if thVal.AIDuration > 0 {
		hoverCardField("hover-card-ai-duration-"+thVal.ID, locale.T("sideHoverAITime"), formatLiveStatsDuration(thVal.AIDuration))
	}
	if thVal.TotalDuration > thVal.AIDuration && formatLiveStatsDuration(thVal.TotalDuration) != formatLiveStatsDuration(thVal.AIDuration) {
		hoverCardField("hover-card-total-duration-"+thVal.ID, locale.T("sideHoverTotalTime"), formatLiveStatsDuration(thVal.TotalDuration))
	}
	if thVal.ContextWindow > 0 && thVal.ContextUsedTokens > 0 {
		pct := int(math.Round(contextUsagePercent(thVal.ContextUsedTokens, thVal.ContextWindow)))
		hoverCardField("hover-card-context-"+thVal.ID, locale.T("sideHoverContext"), formatTokenCount(thVal.ContextUsedTokens)+" / "+formatTokenCount(thVal.ContextWindow)+fmt.Sprintf(" · %d%%", pct))
	}

	if activity := threadActivityTime(thVal); !activity.IsZero() {
		hoverCardField("hover-card-activity-"+thVal.ID, locale.T("sideHoverLastActive"), formatRelativeTime(activity))
	}
}

// hoverCardField 渲染卡片里的一行「标签 + 值」；值为空时整行不渲染。
func hoverCardField(key, label, value string) {
	if value == "" {
		return
	}
	ui.Row().Key(key).Style(ui.Style{Width: style.Fill, Gap: 8}).Children(func() {
		ui.Text(label).
			Style(ui.Style{FontSize: sidebarFont(FontSizeProjectName), TextColor: ThemeSecondaryText(), MinWidth: 76})
		ui.Text(value).
			Style(ui.Style{FontSize: sidebarFont(FontSizeCallout), TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 2})
	})
}

func sidebarHoverCardStatusInfo(s *chatState, thVal Thread) (string, Status) {
	switch {
	case s.threadStillBusy(thVal):
		return "sideHoverStatusRunning", StatusRunning
	case thVal.HasPendingRequest:
		return "sideHoverStatusPending", StatusAttention
	case s.threadTurnFinished(thVal.ID) == turnDoneKindFailed:
		return "sideHoverStatusFailed", StatusError
	default:
		return "sideHoverStatusIdle", StatusIdle
	}
}

// sidebarHoverCardStatus 返回会话当前状态的短文案：运行中 / 待审批 / 失败 / 空闲。
// 运行与待审批优先于回合终态：仍在跑或等审批时，上一轮的结束状态已经没有意义。
func sidebarHoverCardStatus(s *chatState, thVal Thread) string {
	key, _ := sidebarHoverCardStatusInfo(s, thVal)
	return locale.T(key)
}

// sidebarMarqueeDuration 返回跑马灯单程时长：max(3.8s, 2.4s + 溢出px/30)。
// 溢出越多滚得越久，保持大致恒定的滚动速度。
func sidebarMarqueeDuration(over float32) time.Duration {
	sec := math.Max(3.8, 2.4+float64(over)/30)
	return time.Duration(sec * float64(time.Second))
}

// sidebarMarqueeActive 判断是否需要挂跑马灯：必须已悬停、已量到尺寸，
// 且自然宽超出可用宽超过 sidebarMarqueeMinOverflow（差得太少不值得滚）。
func sidebarMarqueeActive(natural, avail, reserved float32, hovered bool) bool {
	if !hovered || natural <= 0 || avail <= 0 {
		return false
	}
	return natural-(avail-reserved) > sidebarMarqueeMinOverflow
}

// sidebarMarqueePhase 按悬停已持续时间与单程时长算跑马灯往返相位 [0, 1]：
// 起始延迟 sidebarMarqueeDelay 内停在 0，之后以 dur 为单程在 0..1 之间往返。
func sidebarMarqueePhase(elapsed, dur time.Duration) float32 {
	if elapsed <= sidebarMarqueeDelay || dur <= 0 {
		return 0
	}
	active := elapsed - sidebarMarqueeDelay
	period := 2 * dur
	pos := active % period
	if pos <= dur {
		return float32(pos) / float32(dur)
	}
	return float32(period-pos) / float32(dur)
}

func sidebarMarqueeEnsureStart(key string, now time.Time) time.Time {
	c := ui.Current()
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	mk := sidebarMarqueeKey{win: c.Services(), key: key}
	sidebarMarqueeMu.Lock()
	defer sidebarMarqueeMu.Unlock()
	if start, ok := sidebarMarqueeStart[mk]; ok {
		return start
	}
	sidebarMarqueeStart[mk] = now
	return now
}

func sidebarMarqueeClear(key string) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	mk := sidebarMarqueeKey{win: c.Services(), key: key}
	sidebarMarqueeMu.Lock()
	delete(sidebarMarqueeStart, mk)
	sidebarMarqueeMu.Unlock()
}

// renderSidebarScrollingTitle 渲染会话标题：外层 ClipX 负责裁掉溢出部分，
// 内层文本保持自然宽度（Shrink(0)），因此可以按 LayoutBounds 量出溢出量。
// 只有紧凑单行模式才调用；悬停且溢出超过 8px 时在 Draw 回调里按 p.Now() 驱动横向往返滚动，
// 只重画该区域而不重建整棵组件树；鼠标离开或减少动效时保持静态 Ellipsis 显示。
// 文本字号（未缩放的基础字号）、字重（weight > 0 时生效）与颜色均由调用方传入，静态文本与自绘跑马灯共用同一组样式。
func renderSidebarScrollingTitle(key, title string, hovered bool, reserved, size float32, weight int, color style.Color) ui.Element {
	c := ui.Current()
	var text ui.Element
	// TODO(mygo 1.0): .ClipX is not in 1.0: see docs/ui/migration.md
	// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	clip := ui.Row().Key(key).Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1).ClipX()
	clip.Children(func() {
		text = ui.Text(title).Style(ui.Style{MaxLines: 1, FontSize: sidebarFont(size), TextColor: color}).Tooltip(title)
		if weight > 0 {
			text.FontWeight(weight)
		}
		if hovered && !reduceMotion() {
			text.Shrink(0)
		} else {
			text.Grow(1).Shrink(1).MinWidth(0).Ellipsis("…")
		}
	})
	if !hovered || reduceMotion() {
		sidebarMarqueeClear(key)
		return text
	}

	var family string
	if t := c.Theme(); t != nil {
		family = t.Font
	}
	font := ui.Font{
		Family: family,
		Size:   sidebarFont(size),
		Weight: weight,
	}
	layout := cachedShapeText(title, font, 0)
	natural, textH := layout.Size()
	avail := clip.LayoutBounds().W
	if !sidebarMarqueeActive(natural, avail, reserved, hovered) {
		sidebarMarqueeClear(key)
		return text
	}
	over := natural - (avail - reserved)
	dur := sidebarMarqueeDuration(over)
	startAt := sidebarMarqueeEnsureStart(key, c.Now())

	// 隐藏原 Text 的静态绘制但保留其布局尺寸与 Tester.Find 标签；
	// 跑马灯在 clip 的 Draw 回调里按 p.Now() 自绘，只重画该区域而不重建组件树。
	text.Opacity(0)

	clip.Draw(func(p *ui.Painter, r ui.Rect) {
		k := sidebarMarqueePhase(p.Now().Sub(startAt), dur)
		p.Clip(r, 0, func() {
			p.TextLayout(layout, r.X-over*k, r.Y+(r.H-textH)/2, color)
		})
		// shortcut: AnimationFrameRate 在真机上没有驱动这块重画（headless 复现不了），改用与 renderRunningGlyph 相同的 p.After；mygo 修好后再换回。
		p.After(time.Second / 30)
	})
	return text
}
