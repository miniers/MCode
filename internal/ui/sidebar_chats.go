package mcodeui

import (
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// chatsClient 是「对话」内置项目的可选客户端能力，只返回内置对话项目 ID。
type chatsClient interface {
	ChatsProjectID() string
}

// chatsProjectID 返回内置「对话」项目的 ID，客户端不支持时返回空串。
// 侧栏每帧都会调用它，因此只做类型断言加一次接口调用，不碰 s.mu，不做任何 IO。
func (s *chatState) chatsProjectID() string {
	if s == nil || s.client == nil {
		return ""
	}
	c, ok := s.client.(chatsClient)
	if !ok {
		return ""
	}
	return c.ChatsProjectID()
}

// sidebarThreadFilter 是侧栏会话过滤条件；入口在「对话」段标题行，作用于整个侧栏会话列表。
type sidebarThreadFilter int

const (
	sidebarFilterAll sidebarThreadFilter = iota
	sidebarFilterRunning
	sidebarFilterWaiting
	sidebarFilterActive24h
	sidebarFilterActive7d
	sidebarFilterActive30d
)

// sidebarThreadFilterOptions 是下拉框的展示顺序；labelKey 同时用于按钮可访问名称与菜单项标题。
var sidebarThreadFilterOptions = []struct {
	key      string
	labelKey string
	value    sidebarThreadFilter
}{
	{"all", "sideChatsFilterAll", sidebarFilterAll},
	{"running", "sideChatsFilterRunning", sidebarFilterRunning},
	{"waiting", "sideChatsFilterWaiting", sidebarFilterWaiting},
	{"24h", "sideChatsFilter24h", sidebarFilterActive24h},
	{"7d", "sideChatsFilter7d", sidebarFilterActive7d},
	{"30d", "sideChatsFilter30d", sidebarFilterActive30d},
}

// sidebarFilterActiveWindow 返回活跃时间过滤窗口；非时间类过滤返回 0。
func sidebarFilterActiveWindow(filter sidebarThreadFilter) time.Duration {
	switch filter {
	case sidebarFilterActive24h:
		return 24 * time.Hour
	case sidebarFilterActive7d:
		return 7 * 24 * time.Hour
	case sidebarFilterActive30d:
		return 30 * 24 * time.Hour
	default:
		return 0
	}
}

// sidebarThreadWaiting 判断会话是否在等用户处理：待审批/提问，或这一轮已经结束但用户还没查看结果
// （侧栏标题高亮、完成角标或未读点）。仍在运行的会话只有待审批算等待，避免旧的完成标记
// 把新开的一轮误算进等待中。
func (s *chatState) sidebarThreadWaiting(th Thread, children []Thread, busy func(Thread) bool) bool {
	if th.HasPendingRequest {
		return true
	}
	for _, child := range children {
		if child.HasPendingRequest {
			return true
		}
	}
	if busy != nil && busy(th) {
		return false
	}
	if s.sidebarThreadHasUnseenResult(th) {
		return true
	}
	for _, child := range children {
		if child.IsRunning || child.SwarmBusy {
			continue
		}
		if s.sidebarThreadHasUnseenResult(child) {
			return true
		}
	}
	return false
}

// sidebarThreadHasUnseenResult 判断空闲会话是否有用户还没查看的结果。
// turnFinished 在打开会话时清除；HasUnread 覆盖应用重启后仍存在的未读状态。
func (s *chatState) sidebarThreadHasUnseenResult(th Thread) bool {
	if s.threadTurnFinished(th.ID) != "" {
		return true
	}
	return s.hasThreadUnread(th)
}

// sidebarThreadRunning 判断会话或其任一子代理是否仍在运行；等待中的会话归入等待中，与
// 侧栏状态分组保持一致（等待优先于运行）。
func (s *chatState) sidebarThreadRunning(th Thread, children []Thread, busy func(Thread) bool) bool {
	if s.sidebarThreadWaiting(th, children, busy) {
		return false
	}
	if busy != nil && busy(th) {
		return true
	}
	for _, child := range children {
		if child.IsRunning || child.SwarmBusy || (busy != nil && busy(child)) {
			return true
		}
	}
	return false
}

// sidebarThreadMatchesFilter 判断一个顶层会话是否满足过滤条件。
func (s *chatState) sidebarThreadMatchesFilter(th Thread, children []Thread, filter sidebarThreadFilter, now time.Time, busy func(Thread) bool) bool {
	switch filter {
	case sidebarFilterRunning:
		return s.sidebarThreadRunning(th, children, busy)
	case sidebarFilterWaiting:
		return s.sidebarThreadWaiting(th, children, busy)
	default:
		window := sidebarFilterActiveWindow(filter)
		if window == 0 {
			return true
		}
		at := threadActivityTime(th)
		return !at.IsZero() && !at.Before(now.Add(-window))
	}
}

// filterSidebarThreads 按过滤条件保留顶层会话及其全部子代理，保持入参顺序。
// 侧栏「对话」段、普通项目与动态视图共用这份逻辑；子代理不单独作为匹配单位：
// 父会话命中时整组保留，避免子代理被提升成顶层会话。
func (s *chatState) filterSidebarThreads(threads []Thread, filter sidebarThreadFilter, now time.Time, busy func(Thread) bool) []Thread {
	if filter == sidebarFilterAll || len(threads) == 0 {
		return threads
	}
	topThs, beesByParent := GroupThreadsByParent(threads)
	keep := make(map[string]bool, len(threads))
	for _, th := range topThs {
		if s.sidebarThreadMatchesFilter(th, beesByParent[th.ID], filter, now, busy) {
			keep[th.ID] = true
			for _, bee := range beesByParent[th.ID] {
				keep[bee.ID] = true
			}
		}
	}
	filtered := make([]Thread, 0, len(threads))
	for _, th := range threads {
		if keep[th.ID] {
			filtered = append(filtered, th)
		}
	}
	return filtered
}

// renderSidebarChatsSection 渲染侧栏的「临时会话」一级行：气泡图标、标题、计数与常驻「+」按钮，
// 下方平铺置顶与今天有活动的会话，其余收进「更早（N）」折叠行；threadsFilter 非 nil 时只列传入的会话（搜索态过滤结果），
// 为 nil 时直接复用侧栏快照里算好的对话会话；focusZoneActive 为真时剔除已进入顶部聚焦区的会话。
// 非「全部」过滤且无命中会话时整段不渲染；聚焦区开启且本段会话全进聚焦区时仍保留标题行与分隔线。
// chatsProjectID 为空时整段不渲染。
func renderSidebarChatsSection(

	s *chatState,
	snap *sidebarSnapshot,
	selectedID string,
	threadsFilter []Thread,
	focusZoneActive bool,
	stateGroups map[string]sidebarStateGroup,
	resolvedTop []Thread,
	resolvedBees map[string][]Thread,
) {
	chatsProjID := s.chatsProjectID()
	if chatsProjID == "" {
		return
	}

	providers := snap.providers
	isSearching := threadsFilter != nil
	var topThs []Thread
	var recentThs []Thread
	var earlierActiveThs []Thread
	var earlierDormantThs []Thread
	var beesByParent map[string][]Thread
	if isSearching {
		rawThreads := withoutProvisional(threadsFilter)
		rawThreads = s.filterSidebarThreads(rawThreads, s.sidebarFilter, time.Now(), s.threadStillBusy)
		topThs, beesByParent = GroupThreadsByParent(rawThreads)
		topThs = SortThreads(topThs)
	} else {
		if resolvedTop != nil {
			recentThs, earlierActiveThs, earlierDormantThs = splitChatsThreadsByDay(resolvedTop, snap.key.today)
		} else {
			recentThs = snap.chatsRecentThreads
			earlierActiveThs = snap.chatsEarlierActiveThreads
			earlierDormantThs = snap.chatsEarlierDormantThreads
		}
		if resolvedBees != nil {
			beesByParent = resolvedBees
		} else {
			beesByParent = snap.chatsBeesByParent
		}
		if focusZoneActive && len(stateGroups) > 0 {
			recentThs = filterOutFocusZone(recentThs, stateGroups)
			earlierActiveThs = filterOutFocusZone(earlierActiveThs, stateGroups)
			earlierDormantThs = filterOutFocusZone(earlierDormantThs, stateGroups)
		}
		if selectedID != "" {
			promoteSelected := func(ths []Thread) ([]Thread, bool) {
				for i, th := range ths {
					if th.ID != selectedID {
						continue
					}
					recentWithSel := make([]Thread, len(recentThs)+1)
					copy(recentWithSel, recentThs)
					recentWithSel[len(recentThs)] = th
					recentThs = recentWithSel

					rest := make([]Thread, 0, len(ths)-1)
					rest = append(rest, ths[:i]...)
					rest = append(rest, ths[i+1:]...)
					return rest, true
				}
				return ths, false
			}
			var promoted bool
			earlierActiveThs, promoted = promoteSelected(earlierActiveThs)
			if !promoted {
				earlierDormantThs, _ = promoteSelected(earlierDormantThs)
			}
		}
	}

	filter := snap.key.filter
	totalCount := len(topThs)
	if !isSearching {
		totalCount = len(recentThs) + len(earlierActiveThs) + len(earlierDormantThs)
	}
	if (isSearching || filter != sidebarFilterAll) && totalCount == 0 {
		return
	}

	beesByParent, allBeesByParent, hiddenBeeCountByParent := filterSidebarBeesForAutoHide(s, beesByParent, selectedID)

	m := currentSidebarMetrics(s)
	canCollapse := !isSearching && filter == sidebarFilterAll
	isCollapsed := snap.collapsed[chatsProjID] && canCollapse

	createChatsThread := func() {
		s.mu.Lock()
		if s.newThreadProvider == "" {
			s.newThreadProvider = defaultNewThreadProvider(s.providers, newThreadProviderContext{threads: s.threads, stewardThreadID: s.stewardThreadID()})
		}
		s.mu.Unlock()
		s.closeWorkspace()
		s.createThread(chatsProjID)
	}

	// 一级标题行：气泡图标 + 「临时会话」（与项目标题行同字号字重），右侧是会话计数与常驻「+」图标按钮。
	headerRow := ui.Row().Key("chats-section-header").
		Style(ui.Style{Height: style.Px(m.rowHeight), Padding: style.Pad(
			0, m.padX), Margin: style.Pad(

			1, ListInset, 1, ListInset), Radius: RowCornerRadius, Align: style.Center})

	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if headerRow.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		headerRow.Background(ThemeOverlayHover())
	}

	headerRow.ContextMenu(func(menu *ui.Menu) {
		if menu.Item(locale.T("sideChatsNewChat")).Chosen() {
			createChatsThread()
		}
		appendSidebarBulkMenuItems(menu, s, chatsProjID, snap.bulkThreadsByProj[chatsProjID])
	})

	mountSidebarBulkPopover(s, headerRow, chatsProjID)

	headerRow.Children(func() {
		toggleLabel := locale.T("sideChatsExpand")
		if !isCollapsed {
			toggleLabel = locale.T("sideChatsCollapse")
		}
		// TODO(mygo 1.0): KeepFocus is not in 1.0 for apps (docs/rfc/porting.md)
		titleArea := ui.Row().Key("chats-section-toggle").
			Style(ui.Style{Align: style.Center, Grow: 1, Gap: Space3, Radius: RadiusXS}).
			Label(toggleLabel).
			Focusable().
			KeepFocus()
		focusRing(titleArea)

		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if titleArea.Clicked() && canCollapse {
			s.mu.Lock()
			if s.collapsedProj == nil {
				s.collapsedProj = make(map[string]bool)
			}
			s.collapsedProj[chatsProjID] = !isCollapsed
			s.mu.Unlock()
			s.invalidate()
		}

		titleArea.Children(func() {
			ui.Icon(IconMessageCircle()).
				Style(ui.Style{Width: 12, Height: 12, TextColor: ThemeSecondaryText()})

			ui.Text(locale.T("sideChatsTitle")).
				Style(ui.Style{FontSize: sidebarFont(FontSizeThreadTitle), FontWeight: 500, TextColor: ThemePrimaryText(), Grow: 1, MaxLines: 1})
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if totalCount > 0 {
			ui.Text("(" + strconv.Itoa(totalCount) + ")").
				Style(ui.Style{FontSize: sidebarFont(TypeCaption), TextColor: ThemeTertiaryText(), Margin: style.Pad(

					0, Space1, 0, 0)})
		}

		// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
		IconButton(IconButtonProps{
			Icon:    IconPlus(),
			Size:    ControlMD,
			Variant: ButtonGhost,
			Label:   locale.T("sideChatsNewChat"),
			OnClick: createChatsThread,
		})
	})

	motionUnfoldBody("chats-section-body", !isCollapsed, func() {
		renderChatRow := func(th Thread, isDormant bool) {
			renderSidebarThreadRow(s, sidebarThreadRowOptions{
				projectID:      chatsProjID,
				thread:         th,
				bees:           beesByParent[th.ID],
				allBees:        allBeesByParent[th.ID],
				hiddenBeeCount: hiddenBeeCountByParent[th.ID],
				dormant:        isDormant,
				selected:       th.ID == selectedID,
				rowHeight:      m.rowHeight,
				padY:           m.padY,
				padX:           m.padX,
				indent:         m.folderIndent,
				compact:        m.compact,
				providers:      providers,
				latchHover:     focusZoneActive,
			})
		}

		if isSearching {
			for _, th := range topThs {
				renderChatRow(th, th.Dormant)
			}
			return
		}

		for _, th := range recentThs {
			renderChatRow(th, th.Dormant)
		}

		earlierCount := len(earlierActiveThs) + len(earlierDormantThs)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if earlierCount > 0 {
			s.mu.Lock()
			earlierOpen := s.chatsEarlierOpen
			s.mu.Unlock()

			earlierLabel := locale.T("sideChatsExpandEarlier")
			if earlierOpen {
				earlierLabel = locale.T("sideChatsCollapseEarlier")
			}
			renderSidebarFoldRow(
				m,
				"chats-earlier-toggle",
				locale.T("sideChatsEarlierCount", "count", earlierCount),
				earlierLabel,
				earlierOpen,
				func() {
					s.mu.Lock()
					s.chatsEarlierOpen = !earlierOpen
					s.mu.Unlock()
					s.invalidate()
				},
			)

			motionUnfoldBody("chats-earlier-body", earlierOpen, func() {
				if len(earlierActiveThs) > 0 {
					s.mu.Lock()
					threadLimit := s.visibleThreadsProj[chatsProjID]
					pageEnter := s.threadPageEnterProj == chatsProjID &&
						!s.threadPageEnterAt.IsZero() &&
						time.Since(s.threadPageEnterAt) < 2*DurBase
					s.mu.Unlock()
					if threadLimit <= 0 {
						threadLimit = sidebarThreadPageInit
					}
					visibleThs, hiddenThs := visibleThreadWindow(earlierActiveThs, threadLimit, selectedID, false)
					for _, th := range visibleThs {
						enterCol := ui.Column().Key("thread-enter-" + th.ID).
							Style(ui.Style{Width: style.Fill})
						if pageEnter {
							// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
							enterCol.Transition(motionCollapse())
						}
						enterCol.Children(func() {
							renderChatRow(th, false)
						})
					}
					if len(earlierActiveThs) > sidebarThreadPageInit {
						renderSidebarThreadLimitBar(s, m, chatsProjID, threadLimit, hiddenThs)
					}
				}

				if len(earlierDormantThs) > 0 {
					s.mu.Lock()
					isDormantOpen := s.expandedDormantProj[chatsProjID]
					s.mu.Unlock()

					dormantGroupLabel := locale.T("sideProjExpandDormant")
					if isDormantOpen {
						dormantGroupLabel = locale.T("sideProjCollapseDormant")
					}
					renderSidebarFoldRow(
						m,
						"dormant-group-"+chatsProjID,
						locale.T("sideProjDormantGroupCount", "count", len(earlierDormantThs)),
						dormantGroupLabel,
						isDormantOpen,
						func() {
							s.mu.Lock()
							if s.expandedDormantProj == nil {
								s.expandedDormantProj = make(map[string]bool)
							}
							s.expandedDormantProj[chatsProjID] = !isDormantOpen
							s.mu.Unlock()
							s.invalidate()
						},
					)

					motionUnfoldBody("dormant-group-body-"+chatsProjID, isDormantOpen, func() {
						for _, th := range earlierDormantThs {
							renderChatRow(th, true)
						}
					})
				}
			})
		}
	})

	dividerPadY := Space2
	if m.compact {
		dividerPadY = Space1
	}
	ui.Box().Key("chats-section-divider").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			Hairline), Background: ThemeHairline(), Margin: style.Pad(

			dividerPadY, ListInset, dividerPadY, ListInset)})
}

// renderSidebarFilterControl 渲染过滤按钮与下拉框，内嵌置于侧栏搜索框右侧，
// 确保任何视图下过滤状态都可见、可清除。
func renderSidebarFilterControl(s *chatState) {
	// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
	trigger := IconButton(IconButtonProps{
		Icon:    IconFilter(),
		Size:    ControlXS,
		Variant: ButtonGhost,
		Label:   locale.T("sideChatsFilterLabel"),
		Tooltip: locale.T("sideChatsFilterTooltip", "filter", sidebarFilterLabel(s.sidebarFilter)),
		Active:  s.sidebarFilter != sidebarFilterAll,
		OnClick: func() { s.sidebarFilterOpen = true },
	})
	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(trigger, &s.sidebarFilterOpen, nil, func() {
		popoverCard(ui.Column().Key("chats-filter-menu")).
			Style(ui.Style{Padding: style.Pad(Space1), Gap: Space0, MinWidth: 210}).
			FocusGroup(ui.Vertical).
			Children(func() {
				current := s.sidebarFilter
				for _, opt := range sidebarThreadFilterOptions {
					opt := opt
					isCurrent := current == opt.value
					optLabel := locale.T(opt.labelKey)
					var onClick func()
					if !isCurrent {
						onClick = func() {
							s.sidebarFilter = opt.value
							s.sidebarFilterOpen = false
							s.invalidate()
						}
					}
					menuRow(menuRowProps{
						Key:         "chats-filter-" + opt.key,
						Label:       locale.T("sideChatsFilterOptionLabel", "filter", optLabel),
						Title:       optLabel,
						Checked:     isCurrent,
						Highlighted: isCurrent,
						OnClick:     onClick,
					})
				}
			})
	})
}

// sidebarFilterLabel 返回过滤条件的展示文案；未知值按「全部」处理。
func sidebarFilterLabel(filter sidebarThreadFilter) string {
	for _, opt := range sidebarThreadFilterOptions {
		if opt.value == filter {
			return locale.T(opt.labelKey)
		}
	}
	return locale.T(sidebarThreadFilterOptions[0].labelKey)
}
