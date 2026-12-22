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

const (
	// sidebarHoverCardWarmup 是鼠标停在会话行上多久后才显示悬停卡。
	sidebarHoverCardWarmup = 650 * time.Millisecond
	// sidebarHoverCardGrace 是指针离开会话行与卡片后多久收卡。
	sidebarHoverCardGrace = 180 * time.Millisecond
	// sidebarHoverCardWarm 是「温热」窗口：收卡后 3 秒内回到同一行立即出卡，避免反复闪卡。
	sidebarHoverCardWarm = 3 * time.Second
	// sidebarHoverCardWidth 是卡片宽度。
	sidebarHoverCardWidth float32 = 312
	// sidebarMarqueeDelay 是悬停后开始滚动的延迟。
	sidebarMarqueeDelay = 600 * time.Millisecond
	// sidebarMarqueeMinOverflow 是启用跑马灯的最小溢出宽度（px）：差得太少不值得滚。
	sidebarMarqueeMinOverflow float32 = 8
)

type sidebarMarqueeKey struct {
	win *ui.Context
	key string
}

var (
	sidebarMarqueeMu    sync.Mutex
	sidebarMarqueeStart = make(map[sidebarMarqueeKey]time.Time)
)

// resetSidebarHoverCardForTest 清空跑马灯的包级状态，避免测试之间串味。
func resetSidebarHoverCardForTest() {
	sidebarMarqueeMu.Lock()
	clear(sidebarMarqueeStart)
	sidebarMarqueeMu.Unlock()
}

// renderSidebarHoverCard 渲染会话行的悬停信息卡。
// 只读展示 Thread 摘要字段；卡片外壳用 ui.PreviewCardBase。
func renderSidebarHoverCard(s *chatState, row ui.Element, hovered func() bool, o sidebarThreadRowOptions, thVal Thread) {
	c := ui.Current()
	if s == nil || thVal.ID == "" || hovered == nil {
		return
	}

	ws := getWorktreeUIState(s)
	moveToProject := ui.NewMemo(func() bool {
		_ = ws.signal().Get()
		ws.mu.Lock()
		defer ws.mu.Unlock()
		return ws.moveToProjectOpen && ws.moveToProjectThreadID == thVal.ID
	})

	open := ui.NewSignal(false)
	var closedAt time.Time
	// 「移到项目」菜单与卡片同锚点会互相遮挡：菜单打开时收卡，期间的出卡也立即撤销。
	ui.Watch(func() bool { return open.Get() && moveToProject.Get() }, func(blocked, _ bool) {
		if blocked {
			open.Set(false)
		}
	})
	// 菜单关闭时指针可能原地没动，PreviewCard 收不到新的悬停事件，这里补一次预热。
	ui.Watch(moveToProject.Get, func(on, was bool) {
		if was && !on {
			ui.OnCleanup(c.After(sidebarHoverCardWarmup, func() {
				if hovered() {
					open.Set(true)
				}
			}))
		}
	})
	ui.Watch(open.Get, func(on, was bool) {
		if was && !on && !moveToProject.Peek() {
			closedAt = c.Now()
		}
	})
	ui.Watch(hovered, func(in, _ bool) {
		if in && !closedAt.IsZero() && c.Now().Sub(closedAt) < sidebarHoverCardWarm {
			open.Set(true)
		}
	})

	winSize := c.Size()
	popMotion := motionPopover(0)
	ui.PreviewCardBase(row, func(panel ui.Element) {
		panel.Key("hover-card-" + thVal.ID)
		panel.Style(
			style.MaxWidth(func() float32 { return max(1, winSize.Get().Width-Space8) }),
			style.MaxHeight(func() float32 { return max(1, winSize.Get().Height-Space8) }),
			popMotion,
		)
		ui.Column().Style(
			popoverCardLook(),
			style.Padding(Space2),
			style.Width(lengthOrZero(sidebarHoverCardWidth)),
			style.MaxWidth(func() float32 { return max(1, winSize.Get().Width-Space8) }),
			style.MaxHeight(func() float32 { return max(1, winSize.Get().Height-Space8) }),
		).Children(func() {
			ui.ScrollView().Key("hover-card-scroll-" + thVal.ID).Style(
				style.MaxHeight(func() float32 {
					maxH := max(1, winSize.Get().Height-Space8)
					return max(1, maxH-Space4)
				}),
			).Children(func() {
				ui.Column().Key("hover-card-body-"+thVal.ID).
					Style(style.Width(style.Fill), style.Gap(Space2)).
					Children(func() {
						renderSidebarHoverCardBody(s, thVal)
					})
			})
		})
	}, ui.PreviewCardOptions{
		Placement:  ui.Placement{Side: ui.SideRight, Align: style.Start},
		Delay:      sidebarHoverCardWarmup,
		CloseDelay: sidebarHoverCardGrace,
		Open:       open,
	})
}

// renderSidebarHoverCardBody 渲染卡片内容：标题、派生来源、项目、分支、worktree、
// 供应商与模型、状态、AI 用时、上下文、最近活动。没有数据源的字段不展示。
func renderSidebarHoverCardBody(s *chatState, thVal Thread) {
	c := ui.Current()
	title := thVal.Title
	if title == "" {
		title = locale.T("sideThreadNew")
	}
	winSize := c.Size()
	ui.ScrollView().Key("hover-card-title-scroll-"+thVal.ID).Style(style.Width(style.Fill), style.MaxHeight(func() float32 { return float32(max(1, winSize.Get().Height/3)) })).Children(func() {
		ui.Text(title).
			Style(style.FontSize(sidebarFontBind(FontSizeThreadTitle)), style.FontWeight(500), style.TextColor(style.Palette.Text))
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
	ui.Row().Key("hover-card-status-"+thVal.ID).Style(style.Width(style.Fill), style.Gap(Space3), style.Align(style.Center)).Children(func() {
		ui.Text(locale.T("sideHoverStatus")).Style(style.FontSize(sidebarFontBind(FontSizeProjectName)), style.TextColor(style.Palette.TextMuted), style.MinWidth(76))
		StatusDot(nil, dot, status)
		ui.Text(status).Style(style.FontSize(sidebarFontBind(FontSizeCallout)), style.TextColor(style.Palette.Text), style.SingleLine(true))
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
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(8)).Children(func() {
		ui.Text(label).
			Style(style.FontSize(sidebarFontBind(FontSizeProjectName)), style.TextColor(style.Palette.TextMuted), style.MinWidth(76))
		ui.Text(value).
			Style(style.FontSize(sidebarFontBind(FontSizeCallout)), style.TextColor(style.Palette.Text), style.Grow(1), style.MaxLines(2))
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
	mk := sidebarMarqueeKey{win: c, key: key}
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
	mk := sidebarMarqueeKey{win: c, key: key}
	sidebarMarqueeMu.Lock()
	delete(sidebarMarqueeStart, mk)
	sidebarMarqueeMu.Unlock()
}

// renderSidebarScrollingTitle 渲染会话标题：外层 Overflow: Clip 负责裁掉溢出部分，
// 内层文本在悬停且开启动效时保持自然宽度（NoShrink: true），以便按绘制区域量出溢出量。
// 只有紧凑单行模式才调用；悬停且溢出超过 8px 时在 Draw 回调里按 p.Now() 驱动横向往返滚动，
// 只重画该区域而不重建整棵组件树；鼠标离开或减少动效时保持静态 Ellipsis 显示。
// 文本字号（未缩放的基础字号）、字重（weight > 0 时生效）与颜色均由调用方传入，静态文本与自绘跑马灯共用同一组样式。
func renderSidebarScrollingTitle(key, title string, hovered bool, reserved, size float32, weight int, color style.Color) ui.Element {
	c := ui.Current()
	var text ui.Element
	marqueeActive := ui.NewSignal(false)

	var family string
	var natural, textH float32
	ui.Untrack(func() struct{} {
		if t := c.Theme(); t != nil {
			family = t.Font
		}
		l := cachedShapeText(title, style.Of(
			style.Font(family),
			style.FontSize(sidebarFont(size)),
			style.FontWeight(style.Weight(weight)),
		), 0)
		natural, textH = l.Width, l.Height
		return struct{}{}
	})

	clip := ui.Row().Key(key).Style(style.Grow(1), style.MinWidth(0), style.Overflow(style.Clip))
	clip.Children(func() {
		text = ui.Text(title).Style(
			style.SingleLine(true),
			style.FontSize(sidebarFontBind(size)),
			style.TextColor(color),
			style.FontWeight(style.Weight(weight)),
			style.When(func() bool { return hovered && !reduceMotion() }, style.NoShrink(true)),
			style.When(func() bool { return !hovered || reduceMotion() }, style.Of(style.Grow(1), style.MinWidth(0), style.Ellipsis("…"))),
			style.When(marqueeActive.Get, style.Opacity(0)),
		).Tooltip(title)
	})
	if !hovered || reduceMotionPeek() {
		sidebarMarqueeClear(key)
		return text
	}

	clip.Draw(func(p *ui.Painter, r ui.Rect) {
		avail := r.W
		active := hovered && !(reduceMotionPeek() || p.ReduceMotion()) && sidebarMarqueeActive(natural, avail, reserved, hovered)
		if !active {
			sidebarMarqueeClear(key)
			if marqueeActive.Peek() {
				c.Post(func() { marqueeActive.Set(false) })
			}
			return
		}
		if !marqueeActive.Peek() {
			c.Post(func() { marqueeActive.Set(true) })
		}
		over := natural - (avail - reserved)
		dur := sidebarMarqueeDuration(over)
		startAt := sidebarMarqueeEnsureStart(key, p.Now())
		k := sidebarMarqueePhase(p.Now().Sub(startAt), dur)
		p.Clip(r, 0, func() {
			p.Text(cachedShapeText(title, style.Of(
				style.Font(family),
				style.FontSize(sidebarFont(size)),
				style.FontWeight(style.Weight(weight)),
			), 0), r.X-over*k, r.Y+(r.H-textH)/2, color)
		})
		p.AnimationFrameRate(30)
	})
	ui.Effect(func() {
		_ = reduceMotion()
		clip.Repaint()
	})
	return text
}
