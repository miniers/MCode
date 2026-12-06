package mcodeui

import (
	"context"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/openartifact"
)

const (
	// artifactsLoadTimeout 是读取作品列表的等待上限。
	artifactsLoadTimeout = 5 * time.Second
	// artifactsRefetchGap 是两次读取之间的最短间隔：daemon 写文件时 artifacts/changed 会连发，合并成一次重拉。
	artifactsRefetchGap = time.Second
	// artifactsWideWidth 以上显示行内类型胶囊；窄于它（inspectorMinWidth 附近）只留图标、标题、时间。
	artifactsWideWidth   float32 = 400
	artifactsRowHeight           = ControlLG
	artifactsGroupHeight         = RowHeightCompact
)

// artifactsPaneState 是「作品」面板在一个窗口里的状态：列表只在后台读取，渲染期只读缓存。
type artifactsPaneState struct {
	mu sync.Mutex
	// items 是最近一次读取结果，已按 UpdatedAt 倒序。
	items []openartifact.ArtifactSummary
	// loaded 表示至少成功读取过一次；stale 表示数据已过期、下次显示或事件到达时重拉。
	loaded, loading, stale bool
	err                    string
	// seq 在每次读取开始或缓存被清空时递增，过期的读取结果不写入。
	seq       uint64
	lastFetch time.Time
	timer     bool
	// opening 记录正在新开标签的作品，避免连点开出多个标签。
	opening map[string]bool

	query            string
	selected         string
	sessionCollapsed bool
	allCollapsed     bool
	focusSearch      bool
	autoFocused      bool
	focusWithin      bool
}

// openArtifactEnabled 返回 OpenArtifact 是否启用；只读内存，渲染时可调用。
func (s *chatState) openArtifactEnabled() bool {
	if s == nil {
		return false
	}
	oa, ok := s.client.(OpenArtifactClient)
	return ok && oa.OpenArtifactEnabled()
}

func toggleArtifactsPane(s *chatState) {
	if s == nil || !s.openArtifactEnabled() {
		return
	}
	inspectorSelect(s, sidePaneArtifactsID, true)
}

// NotifyOpenArtifactsChanged 在 daemon 推送作品变化时由 app 层调用（任意 goroutine，须立即返回）：
// 各窗口的缓存标记为过期；面板正显示时立刻重绘，由渲染触发后台重拉。
func NotifyOpenArtifactsChanged() {
	for _, s := range allChatStates() {
		s.artifactsMarkStale()
	}
}

// NotifyOpenArtifactEnabledChanged 在设置页改变 OpenArtifact 启用状态后调用：
// 丢弃各窗口的缓存、刷新原生菜单，并重绘（页签栏随之增减「作品」）。
func NotifyOpenArtifactEnabledChanged() {
	for _, s := range allChatStates() {
		syncOpenArtifactPaneEnabled(s)
		s.artifactsReset()
		publishInspectorTabs(s)
		s.artifactInvalidate()
	}
}

func allChatStates() []*chatState {
	chatWindowsMu.RLock()
	defer chatWindowsMu.RUnlock()
	out := make([]*chatState, 0, len(chatWindows))
	for _, s := range chatWindows {
		if s != nil {
			out = append(out, s)
		}
	}
	return out
}

// openArtifactPaneEnabled 镜像「OpenArtifact 是否启用」，供不属于任何窗口的原生菜单读取。
var openArtifactPaneEnabled atomic.Bool

// syncOpenArtifactPaneEnabled 把窗口里的启用状态同步到全局镜像；变化时重建原生菜单。
func syncOpenArtifactPaneEnabled(s *chatState) {
	if s == nil {
		return
	}
	if enabled := s.openArtifactEnabled(); openArtifactPaneEnabled.Swap(enabled) != enabled {
		refreshAppMenu()
	}
}

func (s *chatState) artifactsMarkStale() {
	a := &s.artifacts
	a.mu.Lock()
	a.stale = true
	a.err = ""
	a.mu.Unlock()
	s.artifactInvalidate()
}

func (s *chatState) artifactsReset() {
	a := &s.artifacts
	a.mu.Lock()
	a.seq++
	a.items, a.loaded, a.loading, a.stale, a.err = nil, false, false, false, ""
	a.mu.Unlock()
}

// artifactsEnsureLoaded 在面板可见时按需启动后台读取：首次显示、数据过期时各一次，
// 读取失败后不自动重试（由「重试」按钮或下一次 artifacts/changed 触发）。
func (s *chatState) artifactsEnsureLoaded(oa OpenArtifactClient) {
	a := &s.artifacts
	a.mu.Lock()
	need := !a.loading && a.err == "" && (!a.loaded || a.stale)
	if need && a.loaded && !a.lastFetch.IsZero() {
		if wait := artifactsRefetchGap - time.Since(a.lastFetch); wait > 0 {
			need = false
			if !a.timer {
				a.timer = true
				time.AfterFunc(wait, func() {
					a.mu.Lock()
					a.timer = false
					a.mu.Unlock()
					if c := s.uiContext(); c != nil {
						c.Post(s.artifactInvalidate)
					}
				})
			}
		}
	}
	if need {
		a.loading, a.stale = true, false
		a.seq++
		a.lastFetch = time.Now()
	}
	seq := a.seq
	a.mu.Unlock()
	if need {
		go s.artifactsFetch(oa, seq)
	}
}

func (s *chatState) artifactsFetch(oa OpenArtifactClient, seq uint64) {
	ctx, cancel := context.WithTimeout(context.Background(), artifactsLoadTimeout)
	items, err := oa.OpenArtifactList(ctx, "")
	cancel()
	items = append([]openartifact.ArtifactSummary(nil), items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].UpdatedAt.After(items[j].UpdatedAt) })

	if s.isClosed() {
		return
	}
	a := &s.artifacts
	a.mu.Lock()
	if a.seq != seq {
		a.mu.Unlock()
		return
	}
	a.loading = false
	if err != nil {
		// 已有数据时保留旧列表，只有首次读取失败才进入失败状态。
		if !a.loaded {
			a.err = err.Error()
		}
	} else {
		a.items, a.loaded, a.err = items, true, ""
	}
	a.mu.Unlock()
	s.artifactInvalidate()
}

func (s *chatState) artifactsRetry() {
	a := &s.artifacts
	a.mu.Lock()
	a.err = ""
	a.mu.Unlock()
	s.artifactInvalidate()
}

// openArtifactsSearchIfFocused 在「作品」面板里有焦点时让 ⌘F 聚焦搜索框，返回是否已处理。
func openArtifactsSearchIfFocused(s *chatState) bool {
	if s == nil || !inspectorPaneOpen(s, sidePaneArtifactsID) {
		return false
	}
	a := &s.artifacts
	a.mu.Lock()
	ok := a.focusWithin
	if ok {
		a.focusSearch = true
	}
	a.mu.Unlock()
	if ok {
		s.artifactInvalidate()
	}
	return ok
}

// artifactIDFromURL 从浏览器标签的 URL 取作品 id（路径为 /a/<id>）；不是作品页返回空串。
func artifactIDFromURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	rest, ok := strings.CutPrefix(u.Path, "/a/")
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, "/")
	return id
}

// artifactOpenTabs 返回当前会话浏览器里已打开的作品（id -> 标签 id）与当前激活标签对应的作品 id。
func artifactOpenTabs(s *chatState) (opened map[string]uint64, active string) {
	st := inspectorSession(s)
	if st == nil {
		return nil, ""
	}
	opened = make(map[string]uint64)
	previewMu.Lock()
	defer previewMu.Unlock()
	for _, tab := range st.Browser.tabs {
		id := artifactIDFromURL(tab.url)
		if id == "" {
			continue
		}
		if _, dup := opened[id]; !dup {
			opened[id] = tab.tabID
		}
		if tab.tabID == st.Browser.activeTabID {
			active = id
		}
	}
	return opened, active
}

// artifactTypeLabel 返回作品类型的本地化名称（复用 /open-artifact 类型网格的映射），未知类型原样返回。
func artifactTypeLabel(typeID string) string {
	typeID = strings.TrimSpace(typeID)
	key := strings.ToLower(typeID)
	switch key {
	case "data":
		return locale.T("miscArtifactTypeData")
	case "design":
		return locale.T("miscArtifactTypeDesign")
	case "design-system":
		return locale.T("miscArtifactTypeDesignSystem")
	case "docs":
		return locale.T("miscArtifactTypeDocs")
	case "motion":
		return locale.T("miscArtifactTypeMotion")
	case "page":
		return locale.T("miscArtifactTypePage")
	case "sheets":
		return locale.T("miscArtifactTypeSheets")
	case "slides":
		return locale.T("miscArtifactTypeSlides")
	case "whiteboard":
		return locale.T("miscArtifactTypeWhiteboard")
	}
	if label := artifactTypeLabels[key]; label != "" {
		return label
	}
	return typeID
}

func artifactTitle(it openartifact.ArtifactSummary) string {
	if title := strings.TrimSpace(it.Title); title != "" {
		return title
	}
	return it.ID
}

// artifactsFilter 按标题和类型中文名过滤（不区分大小写）。
func artifactsFilter(items []openartifact.ArtifactSummary, query string) []openartifact.ArtifactSummary {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return items
	}
	out := make([]openartifact.ArtifactSummary, 0, len(items))
	for _, it := range items {
		if strings.Contains(strings.ToLower(artifactTitle(it)), q) ||
			strings.Contains(strings.ToLower(artifactTypeLabel(it.Type)), q) ||
			strings.Contains(strings.ToLower(it.Type), q) {
			out = append(out, it)
		}
	}
	return out
}

// artifactsGroups 把过滤后的列表分成「本会话」（owner.session 等于当前线程）与「全部」其余项，保持输入顺序。
func artifactsGroups(items []openartifact.ArtifactSummary, threadID string) (session, others []openartifact.ArtifactSummary) {
	for _, it := range items {
		if threadID != "" && it.OwnerSession == threadID {
			session = append(session, it)
		} else {
			others = append(others, it)
		}
	}
	return session, others
}

// openArtifactFromPane 打开作品：浏览器里已有 /a/<id> 标签就切过去，否则新开标签；都会切到浏览器页签。
func (s *chatState) openArtifactFromPane(id string) {
	st := inspectorSession(s)
	if st == nil || id == "" {
		return
	}
	opened, _ := artifactOpenTabs(s)
	if tabID, ok := opened[id]; ok {
		browserActivateTab(s, st.Browser, tabID)
		inspectorSelect(s, sidePanePreviewID, false)
		return
	}
	oa, ok := s.client.(OpenArtifactClient)
	if !ok {
		return
	}
	a := &s.artifacts
	a.mu.Lock()
	if a.opening[id] {
		a.mu.Unlock()
		return
	}
	if a.opening == nil {
		a.opening = make(map[string]bool)
	}
	a.opening[id] = true
	a.mu.Unlock()
	threadID := s.chatSelectedThreadID()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err := oa.OpenArtifactOpen(ctx, threadID, id)
		cancel()
		a.mu.Lock()
		delete(a.opening, id)
		a.mu.Unlock()
		if err != nil {
			s.setToast(locale.T("miscArtifactOpenErr", "err", err.Error()))
		}
	}()
}

// artifactsMoveSelection 在可见行顺序里移动选中项；还没有选中项时 ↓ 选第一项、↑ 也选第一项。
func (s *chatState) artifactsMoveSelection(order []string, delta int) {
	if len(order) == 0 {
		return
	}
	a := &s.artifacts
	a.mu.Lock()
	idx := -1
	for i, id := range order {
		if id == a.selected {
			idx = i
			break
		}
	}
	idx = min(max(idx+delta, 0), len(order)-1)
	a.selected = order[idx]
	a.mu.Unlock()
	s.artifactInvalidate()
}

// artifactsHandleKey 处理搜索框与列表共用的键盘：↑/↓ 选择、Enter 打开、Esc 清空搜索。返回是否已处理。
func (s *chatState) artifactsHandleKey(key ui.Key, mods ui.Modifiers, order []string) bool {
	if mods != 0 {
		return false
	}
	switch key {
	case ui.KeyDown:
		s.artifactsMoveSelection(order, 1)
		return len(order) > 0
	case ui.KeyUp:
		s.artifactsMoveSelection(order, -1)
		return len(order) > 0
	case ui.KeyEnter:
		a := &s.artifacts
		a.mu.Lock()
		id := a.selected
		a.mu.Unlock()
		if !containsString(order, id) {
			if len(order) == 0 {
				return false
			}
			id = order[0]
		}
		s.openArtifactFromPane(id)
		return true
	case ui.KeyEscape:
		a := &s.artifacts
		a.mu.Lock()
		had := a.query != ""
		a.query = ""
		a.mu.Unlock()
		if had {
			s.artifactInvalidate()
		}
		return had
	}
	return false
}

func (s *chatState) artifactsSetQuery(q string) {
	a := &s.artifacts
	a.mu.Lock()
	a.query = q
	a.mu.Unlock()
	s.artifactInvalidate()
}

// artifactsExternalURL 返回可交给系统浏览器的作品页地址；daemon 没给或不是 http(s) 时返回空串。
func artifactsExternalURL(it openartifact.ArtifactSummary) string {
	if !isPreviewHTTPURL(it.ViewURL) {
		return ""
	}
	return it.ViewURL
}

func artifactsRowMenu(s *chatState, it openartifact.ArtifactSummary) func(*ui.Menu) {
	c := ui.Current()
	return func(m *ui.Menu) {
		target := artifactsExternalURL(it)
		m.Item(locale.T("miscArtifactOpenInBrowser")).Disabled(target == "").OnClick(func() {
			openExternalURL(target)
		})
		m.Item(locale.T("miscArtifactCopyURL")).Disabled(target == "").OnClick(func() {
			c.WriteClipboard(target)
			s.setToast(locale.T("miscArtifactCopiedURL"))
		})
		m.Separator()
		m.Item(revealInFileManagerLabel()).Disabled(it.Root == "").OnClick(func() {
			openItemInFinder(it.Root)
		})
	}
}

// renderArtifactsPane 渲染右栏「作品」面板：顶部搜索框，下面按「本会话」「全部」分组的作品列表。
func renderArtifactsPane(s *chatState) {
	oa, _ := s.client.(OpenArtifactClient)
	a := &s.artifacts
	c := ui.Current()
	wideSig := ui.NewSignal(false)
	root := ui.Column().Key("artifacts-pane").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0)).
		Draw(func(_ *ui.Painter, bounds ui.Rect) {
			wide := bounds.W >= artifactsWideWidth
			if wide != wideSig.Peek() {
				c.Post(func() { wideSig.Set(wide) })
			}
		})

	if oa != nil {
		s.artifactsEnsureLoaded(oa)
		ui.Effect(func() {
			if s != nil {
				s.artifactSignal().Get()
			}
			s.artifactsEnsureLoaded(oa)
		})
	}

	readState := func() (items []openartifact.ArtifactSummary, loaded, loading bool, errMsg, query, selected string, sessionCollapsed, allCollapsed bool, focusSearch bool, threadID string, opened map[string]uint64, activeID string) {
		if s != nil {
			s.artifactSignal().Get()
		}
		a.mu.Lock()
		items, loaded, loading, errMsg = a.items, a.loaded, a.loading, a.err
		query, selected = a.query, a.selected
		sessionCollapsed, allCollapsed = a.sessionCollapsed, a.allCollapsed
		focusSearch = a.focusSearch
		a.mu.Unlock()
		threadID = s.chatSelectedThreadID()
		opened, activeID = artifactOpenTabs(s)
		return
	}

	a.mu.Lock()
	initQuery := a.query
	initFocus := a.focusSearch
	a.focusSearch = false
	autoFocus := !a.autoFocused
	a.autoFocused = true
	a.mu.Unlock()

	querySig := ui.NewSignal(initQuery)
	focusSig := ui.NewSignal(initFocus)
	type artifactsSync struct {
		query string
		focus bool
	}
	lastQuery := initQuery
	ui.WatchFunc(func() artifactsSync {
		if s != nil {
			s.artifactSignal().Get()
		}
		a.mu.Lock()
		q := a.query
		focus := a.focusSearch
		a.focusSearch = false
		a.mu.Unlock()
		return artifactsSync{query: q, focus: focus}
	}, func(v, _ artifactsSync) {
		if v.focus && !focusSig.Peek() {
			focusSig.Set(true)
		}
		if v.query != lastQuery {
			lastQuery = v.query
			if querySig.Peek() != v.query {
				querySig.Set(v.query)
			}
		}
	}, func(a, b artifactsSync) bool {
		return !a.focus && a == b
	})

	computeOrder := func() []string {
		items, _, _, _, query, _, sessionCollapsed, allCollapsed, _, threadID, _, _ := readState()
		filtered := artifactsFilter(items, query)
		sessionItems, otherItems := artifactsGroups(filtered, threadID)
		var order []string
		if !sessionCollapsed {
			for _, it := range sessionItems {
				order = append(order, it.ID)
			}
		}
		if !allCollapsed {
			for _, it := range otherItems {
				order = append(order, it.ID)
			}
		}
		return order
	}

	root.Children(func() {
		ui.Row().Key("artifacts-toolbar").
			Style(style.Width(style.Fill), style.Height(fileManagerHeaderHeight), style.NoShrink(true), style.Padding(Space2, Space3), style.BorderColor(ThemeBorder()), style.Align(style.Center), style.Gap(Space1), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				SearchField(TextFieldProps{
					Key: "artifacts-search", Value: querySig, Label: locale.T("miscArtifactSearchLabel"), Placeholder: locale.T("miscArtifactSearchPlaceholder"),
					Grow: true, Clearable: true, ClearLabel: locale.T("miscClearSearch"),
					Focused: focusSig.Get, AutoFocus: autoFocus,
					OnFocusChange: func(focused bool) {
						if !focused && focusSig.Peek() {
							focusSig.Set(false)
						}
					},
					OnChange: func(v string) {
						lastQuery = v
						s.artifactsSetQuery(v)
					},
					OnKeyDown: func(k ui.TextKey) bool {
						return s.artifactsHandleKey(k.Key, k.Mods, computeOrder())
					},
				}).Style(style.MinWidth(0))
			})

		ui.Dynamic(func() {
			items, loaded, loading, errMsg, query, selected, sessionCollapsed, allCollapsed, _, threadID, opened, activeID := readState()
			filtered := artifactsFilter(items, query)
			sessionItems, otherItems := artifactsGroups(filtered, threadID)
			var order []string
			if !sessionCollapsed {
				for _, it := range sessionItems {
					order = append(order, it.ID)
				}
			}
			if !allCollapsed {
				for _, it := range otherItems {
					order = append(order, it.ID)
				}
			}
			switch {
			case oa == nil:
				EmptyState(EmptyStateProps{Icon: IconPackage(), Title: locale.T("miscArtifactUnavailable"), Compact: true}).Style(style.Margin(style.AutoMargin))
			case !loaded && errMsg != "":
				renderArtifactsError(s, errMsg)
			case !loaded || (loading && len(items) == 0 && !loaded):
				ui.Column().Key("artifacts-loading").Style(style.Margin(style.AutoMargin), style.Align(style.Center), style.Gap(Space3)).Children(func() {
					renderRunningGlyph("artifacts-loading-glyph", IconMD, ThemeSecondaryText())
					ui.Text(locale.T("miscArtifactLoading")).Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
				})
			case len(items) == 0:
				EmptyState(EmptyStateProps{
					Icon: IconPackage(), Title: locale.T("miscArtifactEmptyTitle"),
					Description: locale.T("miscArtifactEmptyDesc"),
				}).Style(style.Margin(style.AutoMargin))
			case len(filtered) == 0:
				EmptyState(EmptyStateProps{
					Icon: IconSearch(), Title: locale.T("miscArtifactNoMatchTitle"),
					Description: locale.T("miscArtifactNoMatchDesc", "query", strings.TrimSpace(query)),
					Action: func() {
						Button(ButtonOpts{
							Key: "artifacts-clear-search", Text: locale.T("miscClearSearch"), Variant: ButtonSecondary,
							OnClick: func() { s.artifactsSetQuery("") },
						})
					},
				}).Style(style.Margin(style.AutoMargin))
			default:
				renderArtifactsList(s, artifactsListProps{
					sessionItems: sessionItems, otherItems: otherItems, order: order,
					selected: selected, opened: opened, activeID: activeID, wide: wideSig.Get(),
					sessionCollapsed: sessionCollapsed, allCollapsed: allCollapsed,
				})
			}
		})
	})
	ui.Effect(func() {
		fw := root.FocusWithin()
		if fw != a.focusWithinSnapshot() {
			a.mu.Lock()
			a.focusWithin = fw
			a.mu.Unlock()
		}
	})
}

func (a *artifactsPaneState) focusWithinSnapshot() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.focusWithin
}

func renderArtifactsError(s *chatState, errMsg string) {
	ui.Column().Key("artifacts-error").Style(style.Margin(style.AutoMargin), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).Children(func() {
		ui.Icon(IconOctagonAlert()).Style(style.Width(fileManagerIconAlert), style.Height(fileManagerIconAlert), style.TextColor(ThemeDanger().Alpha(0.6)))
		ui.Text(locale.T("miscArtifactLoadErr")).Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
		ui.Text(errMsg).Style(style.FontSize(uiFont(TypeFootnote)), style.MaxWidth(fileManagerErrorMaxWidth), style.TextAlign(style.Center), style.TextColor(ThemeSecondaryText()))
		Button(ButtonOpts{Key: "artifacts-error-retry", Text: locale.T("commonRetry"), Variant: ButtonSecondary, OnClick: s.artifactsRetry})
	})
}

type artifactsListProps struct {
	sessionItems, otherItems       []openartifact.ArtifactSummary
	order                          []string
	selected                       string
	opened                         map[string]uint64
	activeID                       string
	wide                           bool
	sessionCollapsed, allCollapsed bool
}

func renderArtifactsList(s *chatState, p artifactsListProps) {
	list := ui.ScrollView().Key("artifacts-scroll").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0), style.Padding(Space2)).
		Focusable().Label(locale.T("miscArtifactListLabel")).
		OnKey(func(ev ui.KeyEvent) bool {
			return s.artifactsHandleKey(ev.Key, ev.Mods, p.order)
		})
	list.Children(func() {
		ui.Column().Key("artifacts-groups").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
			if len(p.sessionItems) > 0 {
				renderArtifactsGroup(s, "session", locale.T("miscArtifactThisChat"), p.sessionItems, p.sessionCollapsed, p)
			}
			if len(p.otherItems) > 0 {
				renderArtifactsGroup(s, "all", locale.T("miscArtifactAll"), p.otherItems, p.allCollapsed, p)
			}
		})
	})
}

func renderArtifactsGroup(s *chatState, id, label string, items []openartifact.ArtifactSummary, collapsed bool, p artifactsListProps) {
	headHovered := ui.NewSignal(false)
	head := ui.Row().Key("artifacts-group-" + id).
		Label(label).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(style.Width(style.Fill), style.Height(artifactsGroupHeight), style.NoShrink(true), style.Padding(0, Space2), style.Radius(RadiusXS), style.Gap(Space1), style.Align(style.Center), style.Cursor(style.CursorPointer), motionFeedback())
			if headHovered.Get() {
				st = style.Of(st, style.Background(ThemeHover()))
			}
			return st
		})).
		OnHover(headHovered.Set).
		OnClick(func() {
			a := &s.artifacts
			a.mu.Lock()
			if id == "session" {
				a.sessionCollapsed = !a.sessionCollapsed
			} else {
				a.allCollapsed = !a.allCollapsed
			}
			a.mu.Unlock()
			s.artifactInvalidate()
		})
	head.Children(func() {
		targetAngle := float32(0)
		if collapsed {
			targetAngle = -90
		}
		angle := motionAnimateTo(func() float32 { return targetAngle }, DurSnap, EaseSnap)
		ui.Icon(IconChevronDown()).Key("artifacts-group-chevron-" + id).
			Style(style.Dynamic(func() style.Attr {
				return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()), style.NoShrink(true), style.Rotate(angle.Get()))
			}))
		ui.Text(label).Style(style.FontSize(uiFont(TypeCaption)), style.FontWeight(style.Weight(weightFor(600))), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
		ui.Text(strconv.Itoa(len(items))).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
	})
	motionUnfoldBody("artifacts-group-body-"+id, !collapsed, func() {
		ui.Column().Key("artifacts-group-rows-"+id).Style(style.Width(style.Fill), style.Gap(Space0)).Children(func() {
			for _, it := range items {
				renderArtifactRow(s, it, p)
			}
		})
	})
}

func renderArtifactRow(s *chatState, it openartifact.ArtifactSummary, p artifactsListProps) {
	title := artifactTitle(it)
	_, isOpened := p.opened[it.ID]
	isActive := isOpened && p.activeID == it.ID
	isSelected := p.selected == it.ID
	typeLabel := artifactTypeLabel(it.Type)

	rowHovered := ui.NewSignal(false)
	row := ui.Row().Key("artifacts-row-" + it.ID).
		Label(title).
		Style(style.Dynamic(func() style.Attr {
			st := style.Of(style.Width(style.Fill), style.Height(artifactsRowHeight), style.NoShrink(true), style.Padding(0, Space2), style.Radius(RadiusSM), style.Gap(Space2), style.Align(style.Center), style.Cursor(style.CursorPointer), motionListItem())
			switch {
			case isSelected:
				st = style.Of(st, style.Background(ThemeOverlaySelected()))
			case rowHovered.Get():
				st = style.Of(st, style.Background(ThemeHover()))
			}
			return st
		})).
		OnHover(rowHovered.Set).
		OnClick(func() {
			a := &s.artifacts
			a.mu.Lock()
			a.selected = it.ID
			a.mu.Unlock()
			s.openArtifactFromPane(it.ID)
		}).
		ContextMenu(artifactsRowMenu(s, it))
	if isSelected {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
	row.Children(func() {
		iconColor := ThemeSecondaryText()
		if isSelected || isActive {
			iconColor = ThemeAccent()
		}
		ui.Icon(artifactTypeIcon(strings.ToLower(strings.TrimSpace(it.Type)))).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(iconColor), style.NoShrink(true))
		weight := 400
		if isActive {
			weight = 500
		}
		ui.Text(title).
			Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(style.Weight(weightFor(weight))), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		if p.wide && typeLabel != "" {
			ui.Row().Key("artifacts-type-"+it.ID).
				Style(style.Height(ControlXS), style.Padding(0, Space2), style.Radius(RadiusXS), style.Align(style.Center), style.Background(ThemeHover()), style.NoShrink(true)).
				Children(func() {
					ui.Text(typeLabel).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
				})
		}
		ui.Row().Key("artifacts-tail-"+it.ID).Style(style.Align(style.Center), style.Gap(Space1), style.NoShrink(true)).Children(func() {
			if it.Working {
				renderRunningGlyph("artifacts-working-"+it.ID, Space4, ThemeAccent())
			}
			if isOpened {
				renderArtifactOpenDot(it.ID, isActive)
			}
			ui.Show(rowHovered.Get, func() {
				moreText := locale.T("miscMoreActions")
				IconButton(IconButtonProps{
					Key: "artifacts-more-" + it.ID, Icon: IconMoreHorizontal(), Size: ControlXS,
					Variant: ButtonGhost, Label: moreText, Tooltip: moreText,
				}).Menu(artifactsRowMenu(s, it))
			})
			if rel := formatRelativeTime(it.UpdatedAt); rel != "" {
				ui.Show(func() bool { return !rowHovered.Get() }, func() {
					ui.Text(rel).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
				})
			}
		})
	})
}

// renderArtifactOpenDot 标出已在浏览器里打开的作品：当前激活的标签是实心带光圈，后台标签是空心圈。
func renderArtifactOpenDot(id string, active bool) {
	if active {
		activeTip := locale.T("miscArtifactDotActive")
		ui.Box().Key("artifacts-dot-"+id).Style(style.Width(Space4), style.Height(Space4), style.Radius(RadiusPill), style.NoShrink(true), style.Background(ThemeAccentSubtle()), style.Align(style.Center), style.Justify(style.Center), motionFeedback()).Label(activeTip).Tooltip(activeTip).
			Children(func() {
				ui.Box().Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(ThemeAccent()))
			})
		return
	}
	bgTip := locale.T("miscArtifactDotBg")
	ui.Box().Key("artifacts-dot-"+id).Style(style.Width(Space4), style.Height(Space4), style.Radius(RadiusPill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), motionFeedback()).Label(bgTip).Tooltip(bgTip).
		Children(func() {
			ui.Box().Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.BorderWidth(Hairline), style.BorderColor(ThemeAccent()))
		})
}
