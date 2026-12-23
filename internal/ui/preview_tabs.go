package mcodeui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"mcode/internal/locale"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// 非当前会话合计只保留四个原生页面；标签元数据不落盘。
const browserInactivePageLimit = 4

var browserNextTabID uint64

// browserTab 的页面、输入和采集状态统一由 previewMu 保护。
type browserTab struct {
	tabID                          uint64
	threadID                       string
	owner                          *previewState
	title, localPath               string
	addressEditing                 bool
	canGoBack, canGoForward        bool
	loading                        bool
	navigationLastPoll             time.Time
	visible                        bool
	url, html                      string
	web                            *mygo.WebView
	testWeb                        ui.NativeWebView
	page                           previewPage
	pageID, generation             uint64
	consoleRevision, annotRevision uint64
	webCreating                    bool
	pageOff                        func()
	// 本地内容一律 Untrusted；信任级别变化时重建页面。
	untrusted, pageUntrusted              bool
	localPreview                          bool
	previewThreadID                       string
	localPreviewURL                       string
	consoleConfigured, pageConsoleCapture bool
	consoleDocument                       string
	consoleWatermark, locationSequence    uint64
	consoleAvailable                      bool
	consoleClearPending                   bool
	consoleFilter                         string
	consoleSelected                       map[uint64]bool
	nextAnnotationID                      uint64
	addr, err                             string
	// 创建失败后只由显式打开或刷新重试，避免按帧重建。
	webFailed                   bool
	viewport                    previewViewportMode
	consoleErrors               []previewConsoleError
	consoleOpen, consolePolling bool
	consoleLastPoll             time.Time
	consoleResetSeq             uint64
	consoleListResetSeq         uint64
	annotating                  bool
	annotations                 []previewAnnotation
	annotPolling, annotSending  bool
	annotOps                    previewAnnotationOps
	annotHighlight, annotFocus  uint64
	annotPageHover              uint64
	annotCollapsed              bool
	annotThumbRunning           bool
	annotThumbPending           []uint64
	annotLastPoll               time.Time
	feedbackText                string
	feedbackSending             bool
	designPick                  previewDesignPickState
	designPickValid             bool
	designPickPolling           bool
	designPickLastPoll          time.Time
	designPickOps               previewAnnotationOps
	findOpen                    bool
	findQuery                   string
	findIndex                   int
	findTotal                   int
	findRevision                uint64
	findFocusPending            bool
	findOps                     previewAnnotationOps
	addressFocusPending         bool
	addressInput                *ui.TextInputElement
	pollDone                    chan struct{}
	pollCancel                  context.CancelFunc
}

type previewState struct {
	tabs        []*browserTab
	activeTabID uint64
	empty       *browserTab
	threadID    string
	visible     bool
	focused     bool
	panel       ui.Element
	lastUsed    time.Time
}

type browserHistoryPage interface {
	previewPage
	URL() string
	CanGoBack() bool
	CanGoForward() bool
	GoBack()
	GoForward()
	Reload()
	Stop()
	IsLoading() bool
}

type browserTitlePage interface {
	OnPageTitleUpdated(func(*mygo.TitleEvent)) func()
}

func browserActiveTabLocked(st *previewState) *browserTab {
	for _, tab := range st.tabs {
		if tab.tabID == st.activeTabID {
			return tab
		}
	}
	if st.empty == nil {
		st.empty = &browserTab{owner: st, threadID: st.threadID, viewport: previewViewportDesktop, visible: st.visible}
	}
	return st.empty
}

func browserPromoteTabLocked(tab *browserTab) {
	if tab.tabID != 0 || tab.owner == nil {
		return
	}
	browserNextTabID++
	tab.tabID = browserNextTabID
	st := tab.owner
	st.tabs = append(st.tabs, tab)
	st.empty = nil
	st.activeTabID = tab.tabID
	st.lastUsed = time.Now()
}

func browserNewTab(s *chatState) *browserTab {
	current := getPreviewState(s)
	if current == nil {
		return nil
	}
	st := current.owner
	hideBrowserTab(s, current)
	previewMu.Lock()
	tab := &browserTab{owner: st, threadID: st.threadID, viewport: previewViewportDesktop, visible: st.visible}
	browserPromoteTabLocked(tab)
	previewMu.Unlock()
	s.previewInvalidate()
	return tab
}

func openPreviewURLInNewTab(s *chatState, raw string) {
	if normalizePreviewURL(raw) == "" {
		openPreviewURL(s, raw)
		return
	}
	browserNewTab(s)
	openPreviewURL(s, raw)
}

func browserActivateTab(s *chatState, st *previewState, id uint64) {
	previewMu.Lock()
	old := browserActiveTabLocked(st)
	var target *browserTab
	for _, tab := range st.tabs {
		if tab.tabID == id {
			target = tab
			break
		}
	}
	previewMu.Unlock()
	if target == nil || old == target {
		return
	}
	hideBrowserTab(s, old)
	previewMu.Lock()
	st.activeTabID = id
	st.lastUsed = time.Now()
	target.visible = st.visible
	vis, page := st.visible, target.page
	previewMu.Unlock()
	if vis {
		setPreviewPageMemoryTarget(page, mygo.MemoryNormal)
	}
	s.previewInvalidate()
}

func browserMoveTab(s *chatState, st *previewState, from, to int) {
	if st == nil {
		return
	}
	previewMu.Lock()
	if from < 0 || from >= len(st.tabs) || to < 0 || to > len(st.tabs) {
		previewMu.Unlock()
		return
	}
	old := browserActiveTabLocked(st)
	moved := st.tabs[from]
	st.tabs = ui.MoveItems(st.tabs, []int{from}, to)
	previewMu.Unlock()
	if moved != old {
		hideBrowserTab(s, old)
	}
	var vis bool
	var page previewPage
	previewMu.Lock()
	st.activeTabID = moved.tabID
	st.lastUsed = time.Now()
	moved.visible = st.visible
	if moved != old {
		vis, page = st.visible, moved.page
	}
	previewMu.Unlock()
	if vis {
		setPreviewPageMemoryTarget(page, mygo.MemoryNormal)
	}
	s.previewInvalidate()
}

func browserCloseTab(s *chatState, st *previewState, id uint64) bool {
	previewMu.Lock()
	var removed *browserTab
	var nextVisible bool
	var nextPage previewPage
	for i, tab := range st.tabs {
		if tab.tabID != id {
			continue
		}
		removed = tab
		st.tabs = append(st.tabs[:i:i], st.tabs[i+1:]...)
		if st.activeTabID == id {
			st.activeTabID = 0
			if len(st.tabs) > 0 {
				st.activeTabID = st.tabs[min(i, len(st.tabs)-1)].tabID
			}
			next := browserActiveTabLocked(st)
			next.visible = st.visible
			nextVisible, nextPage = st.visible, next.page
		}
		break
	}
	previewMu.Unlock()
	if removed == nil {
		return false
	}
	disposeBrowserTab(s, removed)
	if nextVisible {
		setPreviewPageMemoryTarget(nextPage, mygo.MemoryNormal)
	}
	s.previewInvalidate()
	return true
}

// 原生菜单在主线程调用，直接使用同一关闭入口，无需新增根视图动作。
func browserCloseFromMenu(s *chatState) bool {
	if !inspectorPaneOpen(s, sidePanePreviewID) {
		return false
	}
	tab := getPreviewState(s)
	// 无真实标签时 getPreviewState 会返回 tabID == 0 的空占位页，需放行给后续关闭逻辑。
	if tab == nil || tab.tabID == 0 {
		return false
	}
	return browserCloseTab(s, tab.owner, tab.tabID)
}

func browserPageHistory(page previewPage) (bool, bool) {
	if polling, ok := page.(browserPollingPage); ok {
		page = polling.previewPage
	}
	if p, ok := page.(browserHistoryPage); ok {
		return p.CanGoBack(), p.CanGoForward()
	}
	return false, false
}

func browserCommitNavigationLocked(tab *browserTab, target string, back, forward bool) {
	tab.url = target
	tab.canGoBack, tab.canGoForward = back, forward
	if !tab.addressEditing {
		tab.addr = target
	}
}

func browserBindTitle(s *chatState, token previewPageToken, page previewPage) func() {
	p, ok := page.(browserTitlePage)
	if !ok {
		return func() {}
	}
	return p.OnPageTitleUpdated(func(e *mygo.TitleEvent) {
		e.PreventDefault()
		previewMu.Lock()
		changed := false
		if tab := previewStateForTokenLocked(s, token); tab != nil && tab.title != e.Title {
			tab.title = e.Title
			changed = true
		}
		previewMu.Unlock()
		if changed {
			s.previewInvalidate()
		}
	})
}

func browserNavigateHistory(s *chatState, tab *browserTab, forward bool) {
	previewMu.Lock()
	page, ok := tab.page.(browserHistoryPage)
	enabled := tab.canGoBack
	if forward {
		enabled = tab.canGoForward
	}
	previewMu.Unlock()
	if !ok || !enabled {
		return
	}
	if forward {
		page.GoForward()
	} else {
		page.GoBack()
	}
	s.previewInvalidate()
}

func browserReloadOrStop(s *chatState, tab *browserTab) {
	browserReloadOrStopWith(s, tab, true)
}

func browserReload(s *chatState, tab *browserTab) {
	browserReloadOrStopWith(s, tab, false)
}

func browserReloadOrStopWith(s *chatState, tab *browserTab, allowStop bool) {
	if tab == nil {
		return
	}
	previewMu.Lock()
	hasContent := tab.url != "" || tab.html != ""
	page, ok := tab.page.(browserHistoryPage)
	loading := tab.loading
	token := previewPageTokenLocked(tab)
	if hasContent {
		tab.webFailed = false
	}
	previewMu.Unlock()
	if !hasContent {
		return
	}
	if ok {
		if allowStop && loading {
			page.Stop()
		} else {
			page.Reload()
		}
		previewMu.Lock()
		if current := previewStateForTokenLocked(s, token); current != nil {
			current.loading = !(allowStop && loading)
		}
		previewMu.Unlock()
	} else if !ensureWebView(s, tab) {
		loadPreviewPage(s, tab)
	}
	s.previewInvalidate()
}

func browserFocusAddressBar(s *chatState, tab *browserTab) {
	if s == nil || tab == nil {
		return
	}
	previewMu.Lock()
	tab.addressFocusPending = true
	previewMu.Unlock()
	s.previewInvalidate()
}

func browserStepTab(s *chatState, tab *browserTab, delta int) {
	if s == nil || tab == nil || tab.owner == nil {
		return
	}
	st := tab.owner
	previewMu.Lock()
	n := len(st.tabs)
	if n <= 1 {
		previewMu.Unlock()
		return
	}
	idx := 0
	for i, item := range st.tabs {
		if item.tabID == st.activeTabID {
			idx = i
			break
		}
	}
	targetID := st.tabs[((idx+delta)%n+n)%n].tabID
	previewMu.Unlock()
	browserActivateTab(s, st, targetID)
}

var browserPanelShortcuts = []struct {
	mods ui.Modifiers
	key  ui.Key
}{
	{ui.Cmd, ui.KeyR},
	{ui.Cmd, ui.KeyBracketLeft},
	{ui.Cmd, ui.KeyBracketRight},
	{ui.Cmd, ui.KeyL},
	{ui.Cmd, ui.KeyT},
	{ui.Cmd | ui.Shift, ui.KeyBracketLeft},
	{ui.Cmd | ui.Shift, ui.KeyBracketRight},
}

// handleBrowserShortcut 处理浏览器预览面板的键盘快捷键（⌘W 由原生菜单接入 browserCloseFromMenu，不在此重复处理）。
func handleBrowserShortcut(s *chatState, mods ui.Modifiers, key ui.Key) bool {
	if s == nil {
		return false
	}
	tab := getPreviewState(s)
	if tab == nil {
		return false
	}
	switch {
	case mods == ui.Cmd && key == ui.KeyR:
		browserReload(s, tab)
		return true
	case mods == ui.Cmd && key == ui.KeyBracketLeft:
		browserNavigateHistory(s, tab, false)
		return true
	case mods == ui.Cmd && key == ui.KeyBracketRight:
		browserNavigateHistory(s, tab, true)
		return true
	case mods == ui.Cmd && key == ui.KeyL:
		browserFocusAddressBar(s, tab)
		return true
	case mods == ui.Cmd && key == ui.KeyT:
		if created := browserNewTab(s); created != nil {
			browserFocusAddressBar(s, created)
		}
		return true
	case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketLeft:
		browserStepTab(s, tab, -1)
		return true
	case mods == ui.Cmd|ui.Shift && key == ui.KeyBracketRight:
		browserStepTab(s, tab, 1)
		return true
	default:
		return false
	}
}

func renderBrowserHistory(s *chatState, tab *browserTab, snap previewSnapshot) {
	readSnap := func() previewSnapshot {
		if s != nil {
			s.previewSignal().Get()
		}
		if tab == nil {
			return snap
		}
		previewMu.Lock()
		defer previewMu.Unlock()
		return previewSnapshotLocked(tab)
	}
	IconButton(IconButtonProps{
		Key: "preview-back", Icon: IconArrowLeft(), Label: locale.T("sidePreviewTabBack"), Tooltip: locale.T("sidePreviewTabBack"),
		Size: ControlXS, Variant: ButtonGhost,
		Disabled: func() bool { return !readSnap().canGoBack },
		OnClick:  func() { browserNavigateHistory(s, tab, false) },
	}).Style(style.NoShrink(true))
	IconButton(IconButtonProps{
		Key: "preview-forward", Icon: IconArrowRight(), Label: locale.T("sidePreviewTabForward"), Tooltip: locale.T("sidePreviewTabForward"),
		Size: ControlXS, Variant: ButtonGhost,
		Disabled: func() bool { return !readSnap().canGoForward },
		OnClick:  func() { browserNavigateHistory(s, tab, true) },
	}).Style(style.NoShrink(true))
	ui.Dynamic(func() {
		cur := readSnap()
		label, icon := locale.T("sideFileRefresh"), IconRefreshCw()
		if cur.loading {
			label, icon = locale.T("sidePreviewTabStop"), IconX()
		}
		IconButton(IconButtonProps{
			Key: "preview-reload-btn", Icon: icon, Label: label, Tooltip: label,
			Size: ControlXS, Variant: ButtonGhost,
			Disabled: func() bool {
				c := readSnap()
				return c.url == "" && c.html == ""
			},
			OnClick: func() { browserReloadOrStop(s, tab) },
		}).Style(style.NoShrink(true))
	})
}

var previewDesignPickPollInterval = 400 * time.Millisecond

func previewTabNeedsDesignPickPollingLocked(tab *browserTab, view *swarmStateView) bool {
	if tab == nil || !tab.visible || tab.page == nil || view == nil {
		return false
	}
	beeID := previewFeedbackThreadIDLocked(tab, "")
	if beeID == "" {
		return false
	}
	// 改稿期间页面仍可改选，继续轮询才能在新版打开后恢复。
	return view.awaitingFinalize[beeID] || (len(tab.designPick.Choices) > 0 && !view.finalized[beeID])
}

func browserNeedsPollingLocked(tab *browserTab, capture bool) bool {
	return browserNeedsPollingWithDesignPickLocked(tab, capture, false)
}

func browserNeedsPollingWithDesignPickLocked(tab *browserTab, capture, designPick bool) bool {
	return tab.visible && tab.page != nil && (tab.loading || tab.annotating || capture || designPick)
}

type browserPollingPage struct {
	previewPage
	ctx context.Context
}

func (p browserPollingPage) Eval(script string) (any, error) {
	if page, ok := p.previewPage.(interface {
		EvalContext(context.Context, string) (any, error)
	}); ok {
		// 隐藏保留原生页；页面不响应时也必须让周期任务有机会检查生命周期。
		ctx, cancel := context.WithTimeout(p.ctx, previewConsolePollInterval)
		defer cancel()
		return page.EvalContext(ctx, script)
	}
	return p.previewPage.Eval(script)
}

// 设置和窗口状态先读完再取 previewMu；持锁期间不进入页面 API 或 UI 回调。
func browserStartPolling(s *chatState, tab *browserTab) {
	capture := previewConsoleCaptureEnabled(s)
	view := swarmStateViewFor(s)
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	previewMu.Lock()
	designPickActive := previewTabNeedsDesignPickPollingLocked(tab, view)
	if closed || tab.pollDone != nil || !browserNeedsPollingWithDesignPickLocked(tab, capture, designPickActive) {
		previewMu.Unlock()
		return
	}
	done := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	tab.pollDone, tab.pollCancel = done, cancel
	token := previewPageTokenLocked(tab)
	previewMu.Unlock()
	go func() {
		defer cancel()
		defer func() {
			previewMu.Lock()
			tab.pollDone, tab.pollCancel = nil, nil
			close(done)
			previewMu.Unlock()
			// 状态变化可能已渲染过；退出时按最新条件接管，避免漏掉重启。
			browserStartPolling(s, tab)
		}()
		ticker := time.NewTicker(previewConsolePollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			capture := previewConsoleCaptureEnabled(s)
			view := swarmStateViewFor(s)
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			previewMu.Lock()
			designPickActive := previewTabNeedsDesignPickPollingLocked(tab, view)
			if closed || previewStateForTokenLocked(s, token) == nil || !browserNeedsPollingWithDesignPickLocked(tab, capture, designPickActive) {
				previewMu.Unlock()
				return
			}
			page := browserPollingPage{previewPage: tab.page, ctx: ctx}
			console := capture && !tab.loading && !tab.consolePolling
			current := previewPageTokenLocked(tab)
			if console {
				tab.consolePolling = true
				tab.consoleLastPoll = time.Now()
			}
			previewMu.Unlock()
			if console {
				previewPollConsoleErrors(s, current, page)
			}
			previewMu.Lock()
			// 同步读取队列，整个标签只保留一个周期任务。
			annotate := previewStateForTokenLocked(s, token) != nil && tab.visible && tab.annotating && !tab.annotPolling
			current = previewPageTokenLocked(tab)
			if annotate {
				tab.annotPolling = true
				tab.annotLastPoll = time.Now()
			}
			previewMu.Unlock()
			if annotate {
				previewPollAnnotations(s, current, page)
			}
			previewMu.Lock()
			designPick := previewStateForTokenLocked(s, token) != nil &&
				previewTabNeedsDesignPickPollingLocked(tab, view) &&
				!tab.loading &&
				!tab.designPickPolling &&
				time.Since(tab.designPickLastPoll) >= previewDesignPickPollInterval
			current = previewPageTokenLocked(tab)
			if designPick {
				tab.designPickPolling = true
				tab.designPickLastPoll = time.Now()
			}
			previewMu.Unlock()
			if designPick {
				previewPollDesignPick(s, current, page)
			}
		}
	}()
}

type browserTabBarItem struct {
	id     uint64
	title  string
	hasErr bool
}

func renderBrowserTabs(s *chatState, st *previewState) {
	readTabs := func() ([]browserTabBarItem, uint64) {
		if s != nil {
			s.previewSignal().Get()
		}
		previewMu.Lock()
		defer previewMu.Unlock()
		if st == nil {
			return nil, 0
		}
		items := make([]browserTabBarItem, 0, len(st.tabs))
		for _, tab := range st.tabs {
			title := tab.title
			if title == "" {
				title = tab.url
			}
			if title == "" {
				title = locale.T("sidePreviewTabNew")
			}
			items = append(items, browserTabBarItem{tab.tabID, title, tab.err != ""})
		}
		return items, st.activeTabID
	}
	itemsMemo := ui.NewMemoFunc(func() []browserTabBarItem {
		items, _ := readTabs()
		return items
	}, slices.Equal)
	tabIDsMemo := ui.NewMemoFunc(func() []uint64 {
		items := itemsMemo.Get()
		ids := make([]uint64, len(items))
		for i, item := range items {
			ids[i] = item.id
		}
		return ids
	}, slices.Equal)
	activeIDMemo := ui.NewMemo(func() uint64 {
		_, activeID := readTabs()
		return activeID
	})
	ui.Show(func() bool { return len(tabIDsMemo.Get()) >= 2 }, func() {
		initIdx := ui.Untrack(func() int {
			if i := slices.Index(tabIDsMemo.Get(), activeIDMemo.Get()); i >= 0 {
				return i
			}
			return 0
		})
		selection := ui.NewSignal(initIdx)
		ui.Watch(func() int {
			return slices.Index(tabIDsMemo.Get(), activeIDMemo.Get())
		}, func(idx, _ int) {
			if idx >= 0 && selection.Peek() != idx {
				selection.Set(idx)
			}
		})
		ui.Watch(selection.Get, func(idx, _ int) {
			var targetID uint64
			previewMu.Lock()
			if st != nil && idx >= 0 && idx < len(st.tabs) && st.tabs[idx].tabID != st.activeTabID {
				targetID = st.tabs[idx].tabID
			}
			previewMu.Unlock()
			if targetID != 0 {
				browserActivateTab(s, st, targetID)
			}
		})
		ui.Row().Key("browser-tabs-row").
			Style(style.Width(style.Fill), style.Height(ControlLG), style.Padding(Space1, Space2, 0, Space2), style.Gap(Space1), style.Align(style.Center), style.Background(style.Palette.Background), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.NoShrink(true), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				tabs := ui.TabsBase(selection)
				tabs.Reorder(func(from, to int) { browserMoveTab(s, st, from, to) })
				tabs.OnClose(func(i int) {
					var id uint64
					previewMu.Lock()
					if st != nil && i >= 0 && i < len(st.tabs) {
						id = st.tabs[i].tabID
					}
					previewMu.Unlock()
					if id != 0 {
						browserCloseTab(s, st, id)
					}
				})
				tabs.List.Key("browser-tabs").
					Style(style.Direction(style.Horizontal), style.Gap(Space0), style.Height(style.Fill), style.MinWidth(0), style.NoShrink(false)).
					Children(func() {
						ui.For(tabIDsMemo, func(id uint64) uint64 { return id }, func(id uint64) {
							readItem := func() browserTabBarItem {
								for _, item := range itemsMemo.Get() {
									if item.id == id {
										return item
									}
								}
								return browserTabBarItem{id: id}
							}
							readTitle := func() string { return readItem().title }
							isActive := func() bool { return activeIDMemo.Get() == id }
							ink := motionAnimateTo(func() float32 {
								if isActive() {
									return 1
								}
								return 0
							}, DurSheet, EaseOut)
							tabs.Tab().
								Key(fmt.Sprintf("browser-tab-%d", id)).
								Group().
								Label(readTitle).
								Style(
									style.Direction(style.Horizontal),
									style.Height(style.Fill),
									style.Align(style.Center),
									style.Gap(Space1),
									style.MinWidth(0),
									style.MaxWidth(184),
									style.NoShrink(false),
									style.Padding(0, Space1, 0, Space2),
									style.Radius(RadiusSM, RadiusSM, 0, 0),
									style.Background(func() style.Color {
										if isActive() {
											return ThemeSurfaceMain()
										}
										return style.Transparent
									}),
									style.When(func() bool { return !isActive() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.05)))),
									style.When(isActive, style.Of(
										style.BorderWidth(Hairline, Hairline, 0, Hairline),
										style.BorderColor(style.Palette.Text.Alpha(0.10)),
									)),
									motionListItem(),
								).
								Children(func() {
									ui.Box().Style(
										style.Width(Space2),
										style.Height(Space2),
										style.Radius(RadiusPill),
										style.Background(func() style.Color {
											item := readItem()
											if item.hasErr {
												return ThemeDanger()
											}
											if isActive() {
												return ThemeSuccess()
											}
											return ThemeTertiaryText()
										}),
										style.NoShrink(true),
									)
									ui.Text(readTitle).
										Style(
											style.FontSize(uiFontBind(TypeCaption)),
											style.TextColor(style.Palette.TextMuted),
											style.GroupHover(style.TextColor(style.Palette.Text)),
											style.When(isActive, style.TextColor(style.Palette.Text)),
											style.SingleLine(true),
											style.Ellipsis("…"),
											style.MinWidth(0),
											style.FontWeight(func() style.Weight {
												if isActive() {
													return style.Weight(weightFor(500))
												}
												return style.Weight(400)
											}),
										)
									tabs.CloseButton().
										Key(fmt.Sprintf("browser-close-%d", id)).
										Label(func() string { return locale.T("sidePreviewTabClose") + " " + readTitle() }).
										Tooltip(locale.T("sidePreviewTabClose")).
										Style(
											style.Width(ControlXS),
											style.Height(ControlXS),
											style.Radius(RadiusSM),
											style.NoShrink(true),
											style.TextColor(style.Palette.TextMuted),
											style.Hover(style.Background(style.Palette.SurfaceHover), style.TextColor(style.Palette.Text)),
											style.Pressed(style.Background(style.Palette.SurfacePressed)),
										).
										Children(func() {
											ui.Icon(IconX()).Style(style.Width(IconSM), style.Height(IconSM))
										})
									ui.Box().
										Style(style.Position(style.Absolute), style.Left(Space2), style.Right(Space2), style.Bottom(0), style.Height(Space0), style.Radius(RadiusPill), style.Background(func() style.Color { return ThemeAccent().Alpha(ink.Get()) }))
								})
						})
					})
				IconButton(IconButtonProps{
					Key:     "browser-tabs-new",
					Icon:    IconPlus(),
					Label:   locale.T("sidePreviewNewTab"),
					Tooltip: locale.T("sidePreviewNewTab"),
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() { browserNewTab(s) },
				}).Style(style.NoShrink(true))
			})
	})
}

func browserEnforceSessionLimit(s *chatState) {
	s.mu.Lock()
	current := inspectorExistingSessionLocked(s, s.selectedThreadID)
	var inactive []*previewState
	for _, slot := range s.inspector.Sessions {
		if slot != current {
			inactive = append(inactive, slot.Browser)
		}
	}
	if slot := s.inspector.Temporary; slot != nil && slot != current {
		inactive = append(inactive, slot.Browser)
	}
	s.mu.Unlock()
	previewMu.Lock()
	sort.SliceStable(inactive, func(i, j int) bool { return inactive[i].lastUsed.Before(inactive[j].lastUsed) })
	count := 0
	for _, state := range inactive {
		for _, tab := range state.tabs {
			if tab.page != nil {
				count++
			}
		}
	}
	var evicted []*browserTab
	for _, state := range inactive {
		for _, tab := range state.tabs {
			if count <= browserInactivePageLimit {
				break
			}
			if tab.page != nil {
				evicted = append(evicted, tab)
				count--
			}
		}
	}
	previewMu.Unlock()
	for _, tab := range evicted {
		// 元数据保留；本地 URL 的 token 仍属于该标签，关标签时再撤销。
		browserReleaseView(tab)
	}
}

func browserReleaseView(tab *browserTab) {
	previewMu.Lock()
	page, web, off := tab.page, tab.web, tab.pageOff
	if tab.pollCancel != nil {
		tab.pollCancel()
	}
	previewAdvanceGenerationLocked(tab)
	tab.page, tab.web, tab.pageOff = nil, nil, nil
	tab.webCreating, tab.webFailed = false, false
	tab.canGoBack, tab.canGoForward, tab.loading = false, false, false
	tab.navigationLastPoll = time.Time{}
	tab.visible = false
	tab.findTotal = 0
	tab.findIndex = 0
	previewMu.Unlock()
	if off != nil {
		off()
	}
	if page != nil {
		page.Destroy()
	} else if web != nil {
		web.Destroy()
	}
}
