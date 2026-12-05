package mcodeui

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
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
	tabs             []*browserTab
	activeTabID      uint64
	empty            *browserTab
	threadID         string
	viewportMenuOpen bool
	captureMenuOpen  bool
	visible          bool
	focused          bool
	panel            ui.Element
	lastUsed         time.Time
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
	previewMu.Unlock()
	s.previewInvalidate()
}

func browserCloseTab(s *chatState, st *previewState, id uint64) bool {
	previewMu.Lock()
	var removed *browserTab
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
			browserActiveTabLocked(st).visible = st.visible
		}
		break
	}
	previewMu.Unlock()
	if removed == nil {
		return false
	}
	disposeBrowserTab(s, removed)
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

func browserMaybeSyncNavigation(s *chatState, tab *browserTab) {
	previewMu.Lock()
	page, ok := tab.page.(browserHistoryPage)
	if !ok || !tab.visible || tab.consoleAvailable || time.Since(tab.navigationLastPoll) < time.Second {
		previewMu.Unlock()
		return
	}
	tab.navigationLastPoll = time.Now()
	token := previewPageTokenLocked(tab)
	previewMu.Unlock()
	// 仅在 drain 尚不可用时兜底；空闲且关闭采集时不为此安排定时重绘。
	target, back, forward, loading := page.URL(), page.CanGoBack(), page.CanGoForward(), page.IsLoading()
	previewMu.Lock()
	current := previewStateForTokenLocked(s, token)
	var off func()
	var events previewPageEvents
	if current != nil && current.visible {
		if target != "" && !loading && current.url != target {
			off = current.pageOff
			current.pageOff = nil
			previewAdvanceGenerationLocked(current)
			token = previewPageTokenLocked(current)
			events, _ = page.(previewPageEvents)
		}
		if target != "" && !loading {
			browserCommitNavigationLocked(current, target, back, forward)
		} else {
			current.canGoBack, current.canGoForward = back, forward
		}
		current.loading = loading
	}
	previewMu.Unlock()
	if off != nil {
		off()
	}
	if events != nil {
		previewBindPageCallbacks(s, token, events)
	}
}

func browserTabVisible(tab *browserTab) bool {
	previewMu.Lock()
	defer previewMu.Unlock()
	return tab.visible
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
	if tab == nil || !tab.visible || tab.page == nil || len(tab.designPick.Choices) == 0 || view == nil {
		return false
	}
	beeID := previewFeedbackThreadIDLocked(tab, "")
	return beeID != "" && view.awaitingFinalize[beeID]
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
	activeIDMemo := ui.NewMemo(func() uint64 {
		_, activeID := readTabs()
		return activeID
	})
	ui.Show(func() bool { return len(itemsMemo.Get()) >= 2 }, func() {
		selection := ui.NewSignal(0)
		ui.Watch(func() int {
			items := itemsMemo.Get()
			activeID := activeIDMemo.Get()
			for i, item := range items {
				if item.id == activeID {
					return i
				}
			}
			return -1
		}, func(idx, _ int) {
			if idx >= 0 && selection.Peek() != idx {
				selection.Set(idx)
			}
		})
		ui.Watch(selection.Get, func(idx, prev int) {
			items := itemsMemo.Peek()
			if idx != prev && idx >= 0 && idx < len(items) && items[idx].id != activeIDMemo.Peek() {
				browserActivateTab(s, st, items[idx].id)
			}
		})
		ui.Row().Key("browser-tabs-row").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill),
					style.Height(ControlLG),
					style.Padding(Space1, Space2, 0, Space2),
					style.Gap(Space1),
					style.Align(style.Center),
					style.Background(ThemeSurfaceCanvas()),
					style.BorderColor(ThemeHairline()),
					style.NoShrink(true),
					style.BorderWidth(0, 0, Hairline, 0),
				)
			})).
			Children(func() {
				ui.Dynamic(func() {
					items := itemsMemo.Get()
					tabs := ui.TabsBase(selection)
					tabs.List.Key("browser-tabs").
						Style(style.Direction(style.Horizontal), style.Gap(Space0), style.Height(style.Fill), style.Grow(1), style.MinWidth(0)).
						Children(func() {
							for i, item := range items {
								idx := i
								id := item.id
								isActive := func() bool { return selection.Get() == idx }
								hovered := ui.NewSignal(false)
								ink := motionAnimateTo(func() float32 {
									if isActive() {
										return 1
									}
									return 0
								}, DurSheet, EaseOut)
								tabRow := ui.Row().Key(fmt.Sprintf("browser-tab-%d", id)).
									Style(style.Dynamic(func() style.Attr {
										stRow := style.Of(
											style.Height(style.Fill),
											style.Align(style.Center),
											style.MinWidth(0),
											style.MaxWidth(184),
											style.Padding(0, Space1, 0, 0),
											style.Radius(RadiusSM, RadiusSM, 0, 0),
										)
										if isActive() {
											stRow = style.Of(stRow, style.Background(ThemeSurfaceMain()))
											stRow = style.Of(stRow, style.BorderWidth(Hairline, Hairline, 0, Hairline))
											stRow = style.Of(stRow, style.BorderColor(ThemeHairline()))
										} else {
											stRow = style.Of(stRow, style.Hover(style.Background(ThemeOverlayHover())))
										}
										return style.Of(stRow, motionListItem())
									})).
									OnHover(hovered.Set)
								tabRow.Children(func() {
									tabs.Tab().
										Label(item.title).
										Style(
											style.Height(style.Fill),
											style.Padding(0, Space1, 0, Space2),
											style.Gap(Space1),
											style.Align(style.Center),
											style.MinWidth(0),
										).
										Children(func() {
											ui.Box().Style(style.Dynamic(func() style.Attr {
												dotColor := ThemeTertiaryText()
												if item.hasErr {
													dotColor = ThemeDanger()
												} else if isActive() {
													dotColor = ThemeSuccess()
												}
												return style.Of(
													style.Width(Space2),
													style.Height(Space2),
													style.Radius(RadiusPill),
													style.Background(dotColor),
													style.NoShrink(true),
												)
											}))
											ui.Text(item.title).
												Style(style.Dynamic(func() style.Attr {
													active := isActive()
													textColor := ThemeSecondaryText()
													if active || hovered.Get() {
														textColor = ThemePrimaryText()
													}
													stText := style.Of(
														style.FontSize(uiFont(TypeCaption)),
														style.TextColor(textColor),
														style.MaxLines(1),
														style.Ellipsis("…"),
														style.MinWidth(0),
													)
													if active {
														stText = style.Of(stText, style.FontWeight(style.Weight(weightFor(500))))
													}
													return stText
												}))
										})
									IconButton(IconButtonProps{
										Key:     fmt.Sprintf("browser-close-%d", id),
										Icon:    IconX(),
										Label:   locale.T("sidePreviewTabClose"),
										Tooltip: locale.T("sidePreviewTabClose"),
										Size:    ControlXS,
										Variant: ButtonGhost,
										OnClick: func() { browserCloseTab(s, st, id) },
									}).Style(style.NoShrink(true))
									ui.Box().
										Style(style.Dynamic(func() style.Attr {
											return style.Of(
												style.Position(style.Absolute),
												style.Left(Space2),
												style.Right(Space2),
												style.Bottom(0),
												style.Height(Space0),
												style.Radius(RadiusPill),
												style.Background(ThemeAccent().Alpha(ink.Get())),
											)
										}))
								})
							}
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
