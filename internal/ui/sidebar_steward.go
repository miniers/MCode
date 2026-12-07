package mcodeui

import (
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 总管段左侧圆形头像的直径，比侧栏 bee 头像大一圈，作为常驻会话的识别点。
const stewardSectionAvatarSize float32 = 22

const stewardSectionBusyDotSize float32 = 9

// sidebarStewardSectionVisible 判断顶部总管/待处理入口是否会渲染出可见行，
// 供聚焦区决定在没有任何可聚焦项时跳过空容器与底部分隔线。
func sidebarStewardSectionVisible(s *chatState) bool {
	if s == nil {
		return false
	}
	if _, ok := s.stewardClient(); !ok {
		_, hasAttention := s.attentionClient()
		return hasAttention
	}
	if enabled, known := s.stewardEnabledState(); known && !enabled {
		return true
	}
	if s.stewardThreadID() != "" {
		return true
	}
	_, hasAttention := s.attentionClient()
	return hasAttention
}

// renderSidebarStewardSection 渲染侧栏顶部的总管段：一行里是圆形头像、「昵称 · 总管」与
// 未处理数徽标。点行打开总管会话，点徽标展开待处理列表。
// 客户端没有总管能力、或总管会话还没建好时，退回只渲染原来的「待处理」行，
// 保证收件箱在这些情况下依然可达。
type sidebarStewardMode struct {
	kind     string // "attention", "disabled", "steward"
	threadID string
	nickname string
	avatar   string
	lang     string
}

func renderSidebarStewardSection(s *chatState) {
	if s == nil {
		return
	}
	if c := ui.Current(); c != nil {
		s.bindUIContext(c)
	}
	settingsSig := sidebarSettingsSignal(s)
	mode := ui.NewMemo(func() sidebarStewardMode {
		_ = stewardStateSignal(s).Get()
		_ = settingsSig.Get()
		lang := locale.Current()
		if _, ok := s.stewardClient(); !ok {
			return sidebarStewardMode{kind: "attention", lang: lang}
		}
		if enabled, known := s.stewardEnabledState(); known && !enabled {
			nickname, avatar := s.stewardIdentity()
			return sidebarStewardMode{kind: "disabled", nickname: nickname, avatar: avatar, lang: lang}
		}
		if threadID := s.stewardThreadID(); threadID != "" {
			nickname, avatar := s.stewardIdentity()
			return sidebarStewardMode{kind: "steward", threadID: threadID, nickname: nickname, avatar: avatar, lang: lang}
		}
		return sidebarStewardMode{kind: "attention", lang: lang}
	})
	ui.DynamicOn(mode.Get, func(m sidebarStewardMode) {
		switch m.kind {
		case "disabled":
			renderSidebarStewardDisabledRow(s, m.nickname, m.avatar)
			renderAttentionInboxEntry(s)
		case "steward":
			renderSidebarStewardRow(s, m.threadID, m.nickname, m.avatar)
		default:
			renderAttentionInboxEntry(s)
		}
	})
}

// settingsPageSteward 是总管设置所在的页 ID。
const settingsPageSteward = "steward"

// renderSidebarStewardDisabledRow 渲染总管未启用时的置灰行：头像与标签，
// 点行不建会话，直接打开设置面板并定位到「启用总管」那一行。
func renderSidebarStewardDisabledRow(s *chatState, nickname, avatar string) {
	label := locale.T("sideStewardDisabledLabel", "name", stewardLabel(nickname))

	row := ui.Row().Key("sidebar-steward-disabled").
		Style(
			style.MinHeight(HeightThreadRow),
			style.Padding(Space1, ListInset, Space1, ListInset),
			style.Margin(Space0, ListInset, 0, ListInset),
			style.Gap(Space3),
			style.Align(style.Center),
			style.Radius(RowCornerRadius),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
		).
		Label(label).
		Focusable()
	focusRing(row)

	row.OnClick(func() {
		openStewardSettings(s)
	})

	row.Children(func() {
		renderStewardSectionAvatar("sidebar-steward-avatar-disabled", avatar)
		ui.Text(label).
			Style(style.FontSize(sidebarFontBind(FontSizeThreadTitle)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
	})
}

// openStewardSettings 打开设置面板并定位到「启用总管」那一行：
// 切页、滚动与高亮都复用逐项搜索的 focusSettingsItem，免得另造一套定位逻辑。
func openStewardSettings(s *chatState) {
	openSettingsAt(s, "row-steward-enabled")
}

// stewardThreadUnread 是总管行的未读判断：hasThreadUnread 收的是会话本身，
// 这里先按 ID 从会话列表里找出总管会话。调用方不得持有 s.mu（内部按需取锁）。
func (s *chatState) stewardThreadUnread(threadID string) bool {
	s.mu.Lock()
	var th Thread
	found := false
	for _, candidate := range s.threads {
		if candidate.ID == threadID {
			th, found = candidate, true
			break
		}
	}
	s.mu.Unlock()
	if !found {
		return false
	}
	return s.hasThreadUnread(th)
}

// stewardSelected 判断某个会话是不是总管会话（侧栏高亮、空态文案都靠它）。
// 不想多同步一次锁：s.stewardThreadID() 每次都会从客户端现问，拿到的就是最新值。
func stewardSelected(s *chatState, threadID string) bool {
	if s == nil || threadID == "" {
		return false
	}
	return s.stewardThreadID() == threadID
}

// renderSidebarStewardRow 渲染合并后的总管行。
func renderSidebarStewardRow(s *chatState, threadID, nickname, avatar string) {
	// 待处理数据与「待处理」行同源：同一份数量、同一套订阅与同一张浮层，
	// 合并成一行后不需要第二套状态。
	var st *attentionInboxState
	if _, ok := s.attentionClient(); ok {
		s.refreshAttentionInbox()
		s.ensureAttentionWatch()
		st = getAttentionInboxState(s)
	}

	// 决策数在后台按最小间隔刷新，渲染线程只读缓存，不同步查库。
	s.refreshStewardDecisionCount()

	attnOpen := ui.NewSignal(false)
	if st != nil {
		attnOpen = st.openSignal()
	}

	selectionSig := s.selectionSignal()
	catalogSig := s.catalogSignal()
	beesSig := sidebarBeesSignal(s)
	selected := ui.NewMemo(func() bool {
		_ = selectionSig.Get()
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.selectedThreadID == threadID
	})

	label := stewardLabel(nickname)
	row := ui.Row().Key("sidebar-steward").
		Style(
			style.MinHeight(HeightThreadRow),
			style.Padding(Space1, ListInset, Space1, ListInset),
			style.Margin(Space0, ListInset, 0, ListInset),
			style.Gap(Space3),
			style.Align(style.Center),
			style.Radius(RowCornerRadius),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			style.When(func() bool { return selected.Get() || attnOpen.Get() }, style.Background(style.Palette.Text.Alpha(0.12))),
		).
		Label(label).
		Focusable()
	focusRing(row)

	row.OnClick(func() {
		s.openStewardThread()
	})

	row.Children(func() {
		busyMemo := ui.NewMemo(func() bool {
			_ = stewardStateSignal(s).Get()
			return s.stewardRowBusy(threadID)
		})
		ui.Show(busyMemo, func() {
			renderStewardSectionAvatarBusy("sidebar-steward-avatar-busy", avatar, style.Palette.Accent)
		}, func() {
			renderStewardSectionAvatar("sidebar-steward-avatar", avatar)
		})
		ui.Text(label).
			Style(style.FontSize(sidebarFontBind(FontSizeThreadTitle)), style.TextColor(style.Palette.Text.Alpha(0.92)), style.Grow(1), style.SingleLine(true))
		// 未读点与普通会话行同款：总管回复完而用户没看时能一眼看出来（可与待处理徽标共存）。
		ui.Show(func() bool {
			_ = catalogSig.Get()
			_ = beesSig.Get()
			return !selected.Get() && s.stewardThreadUnread(threadID)
		}, func() {
			StatusDot("unread-dot-"+threadID, StatusIdle, locale.T("sideStewardUnreadMsg")).
				Style(style.Background(style.Palette.Accent), style.Margin(0, Space0, 0, Space0))
		})
		decisionCountMemo := ui.NewMemo(func() int {
			_ = stewardStateSignal(s).Get()
			dc, supported := s.stewardDecisionCount()
			if !supported || dc <= 0 {
				return 0
			}
			return dc
		})
		ui.DynamicOn(decisionCountMemo.Get, func(dc int) {
			if dc > 0 {
				renderAttentionCountBadge("sidebar-steward-decisions", locale.T("sideStewardDecisionsBadge", "count", dc), dc).
					OnClick(func() {
						s.openTasksWindowTarget(taskCenterTarget{Kind: "attention"})
					})
			}
		})
		// 徽标本身就是按钮：只切换待处理浮层，不抢行走的「打开会话」。
		attnCountMemo := ui.NewMemo(func() int {
			_ = stewardStateSignal(s).Get()
			if st == nil {
				return 0
			}
			st.mu.Lock()
			c := st.count
			st.mu.Unlock()
			return c
		})
		ui.DynamicOn(attnCountMemo.Get, func(cnt int) {
			if cnt > 0 && st != nil {
				renderAttentionCountBadge("sidebar-steward-attention", locale.T("sideStewardAttentionBadge", "count", cnt), cnt).
					OnClick(func() {
						togglePopoverOpen(attnOpen)
					})
			}
		})
	})

	// 浮层沿用原来的 key 与渲染函数，只是锚点从「待处理」行换成了总管行。
	if st != nil {
		appPopover(row, attnOpen, nil, func() {
			renderAttentionInboxPopover(s)
		})
	}
}

// withoutStewardThread 从侧栏的三份副本里去掉总管 feed 会话及其项目。
// 入参都是 renderSidebar 复制出来的副本，不会改到 s.projects / s.threads。
func withoutStewardThread(stewardThread string, projects []Project, threads []Thread, threadsByProj map[string][]Thread) ([]Project, []Thread, map[string][]Thread) {
	hidden := func(threadID string) bool {
		if threadID == "" {
			return false
		}
		if stewardThread != "" && threadID == stewardThread {
			return true
		}
		return false
	}

	if projectID := stewardProjectIDForThread(stewardThread, threads, threadsByProj); projectID != "" {
		projects = withoutProjects(projects, projectID)
		delete(threadsByProj, projectID)
	}

	keptThreads := threads[:0]
	for _, th := range threads {
		if !hidden(th.ID) {
			keptThreads = append(keptThreads, th)
		}
	}
	// 分组表里的总管会话也一并摘掉：项目被删时整组已删，剩下的组各自过滤。
	for pid, list := range threadsByProj {
		keptList := list[:0]
		for _, th := range list {
			if !hidden(th.ID) {
				keptList = append(keptList, th)
			}
		}
		threadsByProj[pid] = keptList
	}
	return projects, keptThreads, threadsByProj
}

// stewardProjectIDForThread 从会话列表或分组表里找出总管会话所属的项目 ID：
// 平铺视图没有时再查分组表（总管会话被删的项目不会留在平铺视图里）。找不到返回空串。
func stewardProjectIDForThread(stewardThread string, threads []Thread, threadsByProj map[string][]Thread) string {
	if stewardThread == "" {
		return ""
	}
	for _, th := range threads {
		if th.ID == stewardThread {
			if th.ProjectID != "" {
				return th.ProjectID
			}
			break
		}
	}
	for pid, list := range threadsByProj {
		for _, th := range list {
			if th.ID == stewardThread {
				return pid
			}
		}
	}
	return ""
}

// stewardProjectID 返回总管 feed 所在项目的 ID，供侧栏和项目选择器过滤固定入口。
func (s *chatState) stewardProjectID() string {
	if s == nil {
		return ""
	}
	threadID := s.stewardThreadID()
	if threadID == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return stewardProjectIDForThread(threadID, s.threads, s.threadsByProj)
}

// withoutProjects 返回剔除指定项目 ID 后的新切片，不修改入参；空 ID 会被忽略。
func withoutProjects(projects []Project, ids ...string) []Project {
	var excluded map[string]bool
	for _, id := range ids {
		if id != "" {
			if excluded == nil {
				excluded = make(map[string]bool, len(ids))
			}
			excluded[id] = true
		}
	}
	kept := make([]Project, 0, len(projects))
	for _, p := range projects {
		if excluded[p.ID] {
			continue
		}
		kept = append(kept, p)
	}
	return kept
}

// renderStewardSectionAvatar 渲染总管段左侧的圆形头像：深色底、细描边，里面是头像字符。
// 结构与侧栏 bee 头像一致，只是尺寸更大。
func renderStewardSectionAvatar(key, avatar string) {
	acc := style.Palette.Accent
	Avatar(AvatarProps{
		Key: key, Text: avatar, Size: stewardSectionAvatarSize, FontSize: stewardSectionAvatarSize * 0.48,
		Foreground: acc, Background: acc.Alpha(0.18), Border: acc.Alpha(0.55),
	})
}

// stewardRowBusy 返回总管行是否该显示运行中角标。找不到对应会话时按不在忙处理：
// 宁可少一个动画，也不要凭空亮灯。threadStillBusy 内部会取锁，在这里统一取一次再调。
func (s *chatState) stewardRowBusy(threadID string) bool {
	if threadID == "" {
		return false
	}
	s.mu.Lock()
	var th *Thread
	for i := range s.threads {
		if s.threads[i].ID == threadID {
			th = &s.threads[i]
			break
		}
	}
	s.mu.Unlock()
	return th != nil && s.threadStillBusy(*th)
}

// renderStewardSectionAvatarBusy 在头像右上角叠一颗呼吸圆点，表示总管这一轮仍在工作。
// 普通会话行用行首 3×3 点阵表示运行中，但总管行行首是识别用的头像，
// 换成点阵会丢掉识别点，所以改成角标叠加、不动布局。
func renderStewardSectionAvatarBusy(key, avatar string, color style.Color) {
	c := ui.Current()
	ui.Row().Key(key).
		Style(style.Width(stewardSectionAvatarSize), style.Height(stewardSectionAvatarSize), style.NoShrink(true)).
		Children(func() {
			renderStewardSectionAvatar(key+"-img", avatar)
			var dot ui.Element
			dot = ui.Box().Key(key+"-busy").
				Style(style.Width(stewardSectionBusyDotSize), style.Height(stewardSectionBusyDotSize), style.Attach(
					style.AnchorTopRight, style.AnchorTopRight)).
				Draw(func(p *ui.Painter, r ui.Rect) {
					// 1000ms 一轮、约 120ms 一帧：只重绘这颗点，与点阵图标的省帧口径一致。
					alpha := float32(1)
					if !(reduceMotionPeek() || p.ReduceMotion()) {
						const period = 1000
						requestMotionRepaint(c, dot, 9)
						ms := int(p.Now().UnixMilli() % period)
						alpha = 0.35 + 0.65*(1-float32(ms)/period)
					}
					p.Fill(r, ThemeWindowBg(), 4.5)
					p.Fill(ui.Rect{X: r.X + 1.5, Y: r.Y + 1.5, W: 6, H: 6}, color.Alpha(alpha), 3)
				})
			ui.OnCleanup(func() {
				cancelMotionRepaint(c, dot)
			})
			ui.Effect(func() {
				if reduceMotion() {
					cancelMotionRepaint(c, dot)
				}
				_ = activeTheme()
				dot.Repaint()
			})
		})
}

// stewardStarterPrompts 是总管会话开场的三枚起步胶囊；用户开口后不再显示。
var stewardStarterPromptKeys = []string{
	"sideStewardStarterAttention",
	"sideStewardStarterToday",
	"sideStewardStarterTask",
}

// stewardWantsStarter 判断当前是否应该显示起步胶囊：打开的是总管会话，
// 且这段会话里还没有用户自己说的话（宿主转来的事件消息不算用户开口）。
func stewardWantsStarter(s *chatState) bool {
	if s == nil {
		return false
	}
	threadID := s.stewardThreadID()
	if threadID == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.selectedThreadID != threadID {
		return false
	}
	for _, m := range s.messages {
		if m.Role == "user" && !isHiddenTriggerKind(m.Kind) {
			return false
		}
	}
	return true
}

// renderStewardStarterCapsules 在总管会话开头渲染三枚起步胶囊，点击即按正常发送路径发出去。
func renderStewardStarterCapsules(s *chatState) {
	type starterKey struct {
		threadID string
		lang     string
	}
	settingsSig := sidebarSettingsSignal(s)
	starterThread := ui.NewMemo(func() starterKey {
		_ = stewardStateSignal(s).Get()
		_ = s.selectionSignal().Get()
		_ = s.timelineSignal().Get()
		_ = settingsSig.Get()
		if !stewardWantsStarter(s) {
			return starterKey{}
		}
		s.mu.Lock()
		id := s.selectedThreadID
		s.mu.Unlock()
		return starterKey{threadID: id, lang: locale.Current()}
	})
	ui.DynamicOn(starterThread.Get, func(k starterKey) {
		threadID := k.threadID
		if threadID == "" {
			return
		}
		ui.Row().Key("steward-starter-capsules").
			Style(style.Width(style.Fill), style.Justify(style.Center), style.Gap(Space3), style.Margin(0, 0, Space3, 0)).
			PassThrough(true).
			Children(func() {
				for i, key := range stewardStarterPromptKeys {
					text := locale.T(key)
					Button(ButtonOpts{
						Key:     "steward-starter-" + strconv.Itoa(i),
						Text:    text,
						Variant: ButtonSecondary,
						Size:    ControlMD,
						Label:   text,
						OnClick: func() {
							// 走输入框同一条发送路径：斜杠命令、忙碌排队等规则与手打一致。
							s.sendDraft(threadID, text)
							invalidateStewardState(s)
						},
					})
				}
			})
	})
}
