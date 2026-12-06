package mcodeui

import (
	"slices"
	"strconv"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const sidebarChatsPinIconSize float32 = 12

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

// renderSidebarChatsSectionTree 渲染侧栏的「临时会话」一级行：气泡图标、标题、计数与常驻「+」按钮，
// 下方平铺置顶与今天有活动的会话，其余收进「更早（N）」折叠行。
func renderSidebarChatsSectionTree(s *chatState, frameMemo *ui.Memo[*sidebarFrameData]) {
	showSectionMemo := ui.NewMemo(func() bool {
		return frameMemo.Get().chatsData.showSection
	})

	ui.Show(showSectionMemo, func() {
		chatsProjID := frameMemo.Peek().chatsData.chatsProjID
		if chatsProjID == "" {
			return
		}

		headerMemo := ui.NewMemo(func() struct {
			rowHeight   float32
			padX        float32
			isCollapsed bool
			totalCount  int
			compact     bool
		} {
			f := frameMemo.Get()
			cd := f.chatsData
			return struct {
				rowHeight   float32
				padX        float32
				isCollapsed bool
				totalCount  int
				compact     bool
			}{
				rowHeight:   f.metrics.rowHeight,
				padX:        f.metrics.padX,
				isCollapsed: cd.isCollapsed,
				totalCount:  cd.totalCount,
				compact:     f.metrics.compact,
			}
		})
		expandedMemo := ui.NewMemo(func() bool { return !headerMemo.Get().isCollapsed })
		hasCountMemo := ui.NewMemo(func() bool { return headerMemo.Get().totalCount > 0 })

		createChatsThread := func() {
			s.mu.Lock()
			changedProvider := false
			if s.newThreadProvider == "" {
				s.newThreadProvider = defaultNewThreadProvider(s.providers, newThreadProviderContext{threads: s.threads, stewardThreadID: s.stewardThreadID()})
				changedProvider = s.newThreadProvider != ""
			}
			s.mu.Unlock()
			if changedProvider {
				s.publishCatalog()
			}
			s.closeWorkspace()
			s.createThread(chatsProjID)
		}

		// 一级标题行：气泡图标 + 「临时会话」（与项目标题行同字号字重），右侧是会话计数与常驻「+」图标按钮。
		headerRow := ui.Row().Key("chats-section-header").
			Style(style.Dynamic(func() style.Attr {
				hm := headerMemo.Get()
				return style.Of(
					style.Height(hm.rowHeight),
					style.Padding(0, hm.padX),
					style.Margin(1, ListInset, 1, ListInset),
					style.Radius(RowCornerRadius),
					style.Align(style.Center),
					style.Hover(style.Background(ThemeOverlayHover())),
				)
			}))

		headerRow.ContextMenu(func(menu *ui.Menu) {
			menu.Item(locale.T("sideChatsNewChat")).OnClick(func() {
				createChatsThread()
			})
			appendSidebarBulkMenuItems(menu, s, chatsProjID, frameMemo.Peek().snap.bulkThreadsByProj[chatsProjID])
		})

		mountSidebarBulkPopover(s, headerRow, chatsProjID)

		headerRow.Children(func() {
			titleArea := ui.Row().Key("chats-section-toggle").
				Style(style.Align(style.Center), style.Grow(1), style.Gap(Space3), style.Radius(RadiusXS)).
				Label(func() string {
					if headerMemo.Get().isCollapsed {
						return locale.T("sideChatsExpand")
					}
					return locale.T("sideChatsCollapse")
				}).
				Focusable()
			focusRing(titleArea)

			titleArea.OnClick(func() {
				cd := frameMemo.Peek().chatsData
				if cd.canCollapse {
					s.mu.Lock()
					if s.collapsedProj == nil {
						s.collapsedProj = make(map[string]bool)
					}
					s.collapsedProj[chatsProjID] = !s.collapsedProj[chatsProjID]
					s.mu.Unlock()
					s.publishSidebarLayout()
					s.invalidate()
				}
			})

			titleArea.Children(func() {
				ui.Icon(IconMessageCircle()).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(sidebarChatsPinIconSize), style.Height(sidebarChatsPinIconSize), style.TextColor(ThemeSecondaryText()))
					}))

				ui.Text(locale.T("sideChatsTitle")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(sidebarFont(FontSizeThreadTitle)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.Grow(1), style.SingleLine(true))
					}))
			})

			ui.Show(hasCountMemo, func() {
				ui.Text(func() string {
					return "(" + strconv.Itoa(headerMemo.Get().totalCount) + ")"
				}).Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(sidebarFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.Margin(0, Space1, 0, 0))
				}))
			})

			IconButton(IconButtonProps{
				Key:     "chats-section-add",
				Icon:    IconPlus(),
				Size:    ControlMD,
				Variant: ButtonGhost,
				Label:   locale.T("sideChatsNewChat"),
				OnClick: createChatsThread,
			})
		})

		topOrRecentIDsMemo := ui.NewMemoFunc(func() []string {
			cd := frameMemo.Get().chatsData
			list := cd.recentThs
			if cd.isSearching {
				list = cd.topThs
			}
			ids := make([]string, len(list))
			for i, th := range list {
				ids[i] = th.ID
			}
			return ids
		}, slices.Equal[[]string])

		hasEarlierMemo := ui.NewMemo(func() bool {
			cd := frameMemo.Get().chatsData
			return !cd.isSearching && len(cd.earlierActiveThs)+len(cd.earlierDormantThs) > 0
		})
		earlierCountMemo := ui.NewMemo(func() int {
			cd := frameMemo.Get().chatsData
			return len(cd.earlierActiveThs) + len(cd.earlierDormantThs)
		})
		earlierOpenMemo := ui.NewMemo(func() bool {
			return frameMemo.Get().chatsData.earlierOpen
		})
		hasEarlierActiveMemo := ui.NewMemo(func() bool {
			return len(frameMemo.Get().chatsData.earlierActiveThs) > 0
		})
		earlierActiveVisibleIDsMemo := ui.NewMemoFunc(func() []string {
			cd := frameMemo.Get().chatsData
			ids := make([]string, len(cd.visibleEarlierThs))
			for i, th := range cd.visibleEarlierThs {
				ids[i] = th.ID
			}
			return ids
		}, slices.Equal[[]string])
		showChatsLimitBarMemo := ui.NewMemo(func() bool {
			return len(frameMemo.Get().chatsData.earlierActiveThs) > sidebarThreadPageInit
		})
		hasMoreChatsMemo := ui.NewMemo(func() bool {
			return frameMemo.Get().chatsData.hiddenEarlierThs > 0
		})
		canFoldChatsMemo := ui.NewMemo(func() bool {
			return frameMemo.Get().chatsData.threadLimit > sidebarThreadPageInit
		})

		hasEarlierDormantMemo := ui.NewMemo(func() bool {
			return len(frameMemo.Get().chatsData.earlierDormantThs) > 0
		})
		dormantCountMemo := ui.NewMemo(func() int {
			return len(frameMemo.Get().chatsData.earlierDormantThs)
		})
		dormantOpenMemo := ui.NewMemo(func() bool {
			return frameMemo.Get().chatsData.dormantOpen
		})
		earlierDormantIDsMemo := ui.NewMemoFunc(func() []string {
			cd := frameMemo.Get().chatsData
			ids := make([]string, len(cd.earlierDormantThs))
			for i, th := range cd.earlierDormantThs {
				ids[i] = th.ID
			}
			return ids
		}, slices.Equal[[]string])

		findChatThread := func(cd sidebarChatsFrameData, tid string) (Thread, bool) {
			for _, th := range cd.topThs {
				if th.ID == tid {
					return th, true
				}
			}
			for _, th := range cd.recentThs {
				if th.ID == tid {
					return th, true
				}
			}
			for _, th := range cd.visibleEarlierThs {
				if th.ID == tid {
					return th, true
				}
			}
			for _, th := range cd.earlierDormantThs {
				if th.ID == tid {
					return th, true
				}
			}
			return Thread{}, false
		}

		makeChatRow := func(tid string, forceDormant bool) {
			f0 := frameMemo.Peek()
			initTh, _ := findChatThread(f0.chatsData, tid)
			renderSidebarThreadRow(s, sidebarThreadRowOptions{
				projectID: chatsProjID,
				thread:    initTh,
				dormant:   forceDormant || initTh.Dormant,
				frameMemo: frameMemo,
				resolve: func() sidebarThreadRowOptions {
					f := frameMemo.Get()
					th, ok := findChatThread(f.chatsData, tid)
					if !ok {
						th = f.liveThread(chatsProjID, initTh)
					}
					return sidebarThreadRowOptions{
						projectID:      chatsProjID,
						thread:         th,
						bees:           f.chatsData.beesByParent[tid],
						allBees:        f.chatsData.allBeesByParent[tid],
						hiddenBeeCount: f.chatsData.hiddenBeeCount[tid],
						dormant:        forceDormant || th.Dormant,
						rowHeight:      f.metrics.rowHeight,
						padY:           f.metrics.padY,
						padX:           f.metrics.padX,
						indent:         f.metrics.folderIndent,
						compact:        f.metrics.compact,
						providers:      f.snap.providers,
						latchHover:     f.focusZoneActive,
					}
				},
			})
		}

		motionUnfoldBody("chats-section-body", expandedMemo, func() {
			ui.For(topOrRecentIDsMemo, func(tid string) string { return tid }, func(tid string) {
				makeChatRow(tid, false)
			})

			ui.Show(hasEarlierMemo, func() {
				renderSidebarFoldRowReactive(
					frameMemo.Peek().metrics,
					"chats-earlier-toggle",
					func() string {
						return locale.T("sideChatsEarlierCount", "count", earlierCountMemo.Get())
					},
					func() string {
						if earlierOpenMemo.Get() {
							return locale.T("sideChatsCollapseEarlier")
						}
						return locale.T("sideChatsExpandEarlier")
					},
					earlierOpenMemo.Get,
					func() {
						s.mu.Lock()
						s.chatsEarlierOpen = !s.chatsEarlierOpen
						s.mu.Unlock()
						s.publishSidebarLayout()
						s.invalidate()
					},
				)

				motionUnfoldBody("chats-earlier-body", earlierOpenMemo, func() {
					ui.Show(hasEarlierActiveMemo, func() {
						ui.For(earlierActiveVisibleIDsMemo, func(tid string) string { return tid }, func(tid string) {
							cd0 := frameMemo.Peek().chatsData
							colStyle := style.Width(style.Fill)
							if cd0.pageEnter {
								colStyle = style.Of(colStyle, motionCollapse())
							}
							ui.Column().Key("thread-enter-" + tid).
								Style(colStyle).
								Children(func() {
									makeChatRow(tid, false)
								})
						})
						ui.Show(showChatsLimitBarMemo, func() {
							renderSidebarThreadLimitBar(s, frameMemo.Peek().metrics, chatsProjID, hasMoreChatsMemo.Get, canFoldChatsMemo.Get)
						})
					})

					ui.Show(hasEarlierDormantMemo, func() {
						renderSidebarFoldRowReactive(
							frameMemo.Peek().metrics,
							"dormant-group-"+chatsProjID,
							func() string {
								return locale.T("sideProjDormantGroupCount", "count", dormantCountMemo.Get())
							},
							func() string {
								if dormantOpenMemo.Get() {
									return locale.T("sideProjCollapseDormant")
								}
								return locale.T("sideProjExpandDormant")
							},
							dormantOpenMemo.Get,
							func() {
								s.mu.Lock()
								if s.expandedDormantProj == nil {
									s.expandedDormantProj = make(map[string]bool)
								}
								s.expandedDormantProj[chatsProjID] = !s.expandedDormantProj[chatsProjID]
								s.mu.Unlock()
								s.publishSidebarLayout()
								s.invalidate()
							},
						)

						motionUnfoldBody("dormant-group-body-"+chatsProjID, dormantOpenMemo, func() {
							ui.For(earlierDormantIDsMemo, func(tid string) string { return tid }, func(tid string) {
								makeChatRow(tid, true)
							})
						})
					})
				})
			})
		})

		ui.Box().Key("chats-section-divider").
			Style(style.Dynamic(func() style.Attr {
				dividerPadY := Space2
				if headerMemo.Get().compact {
					dividerPadY = Space1
				}
				return style.Of(style.Width(style.Fill), style.Height(Hairline), style.Background(ThemeHairline()), style.Margin(dividerPadY, ListInset, dividerPadY, ListInset))
			}))
	})
}

// renderSidebarFilterControl 渲染过滤按钮与下拉框，内嵌置于侧栏搜索框右侧，
// 确保任何视图下过滤状态都可见、可清除。
func renderSidebarFilterControl(s *chatState) {
	bindSidebarUIContext(s)
	layoutSig := s.sidebarLayoutSignal()
	s.mu.Lock()
	initOpen := s.sidebarFilterOpen
	s.mu.Unlock()
	filterOpen := ui.NewSignal(initOpen)
	ui.Watch(func() bool {
		return layoutSig.Get().sidebarFilterOpen
	}, func(want, _ bool) {
		if filterOpen.Peek() != want {
			filterOpen.Set(want)
		}
	})
	ui.Watch(filterOpen.Get, func(open, _ bool) {
		s.mu.Lock()
		changed := s.sidebarFilterOpen != open
		if changed {
			s.sidebarFilterOpen = open
		}
		s.mu.Unlock()
		if changed {
			s.publishSidebarLayout()
			s.invalidate()
		}
	})

	filterMemo := ui.NewMemo(func() sidebarThreadFilter {
		return layoutSig.Get().sidebarFilter
	})
	trigger := IconButton(IconButtonProps{
		Key:     "chats-filter-btn",
		Icon:    IconFilter(),
		Size:    ControlXS,
		Variant: ButtonGhost,
		Label:   locale.T("sideChatsFilterLabel"),
		Active:  func() bool { return filterMemo.Get() != sidebarFilterAll },
		OnClick: func() {
			filterOpen.Set(true)
		},
	})
	trigger.Tooltip(func() string {
		return locale.T("sideChatsFilterTooltip", "filter", sidebarFilterLabel(filterMemo.Get()))
	})
	appPopover(trigger, filterOpen, nil, func() {
		popoverCard(ui.Column().Key("chats-filter-menu")).
			Style(style.Padding(Space1), style.Gap(Space0), style.MinWidth(210)).
			FocusGroup(ui.Vertical).
			Children(func() {
				s.mu.Lock()
				current := s.sidebarFilter
				s.mu.Unlock()
				for _, opt := range sidebarThreadFilterOptions {
					opt := opt
					isCurrent := current == opt.value
					optLabel := locale.T(opt.labelKey)
					var onClick func()
					if !isCurrent {
						onClick = func() {
							s.mu.Lock()
							s.sidebarFilter = opt.value
							s.mu.Unlock()
							filterOpen.Set(false)
							s.publishSidebarLayout()
							s.invalidate()
						}
					}
					menuRow(menuRowProps{
						Key:         "chats-filter-" + opt.key,
						Label:       locale.T("sideChatsFilterOptionLabel", "filter", optLabel),
						Title:       optLabel,
						Checked:     isCurrent,
						Highlighted: func() bool { return isCurrent },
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
