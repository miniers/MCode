package mcodeui

import (
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

const (
	// shortcutHelpWidth/Height 是快捷键浮层的默认尺寸。
	shortcutHelpKey                 = "modal-drag-shortcut-help"
	shortcutHelpWidth       float32 = 560
	shortcutHelpHeight      float32 = 420
	shortcutHelpWindowInset float32 = 80
	// shortcutHelpHeaderHeight 是浮层标题行的高度。
	shortcutHelpHeaderHeight float32 = 52
)

// shortcutHelpState 维护单个聊天窗口的快捷键浮层状态。
// 字段只在 UI 线程读写（键位分发、菜单派发与渲染都发生在界面线程），互斥锁只保护状态表。
type shortcutHelpState struct {
	open bool
	// query 是搜索框的文本；作为稳定指针交给 TextInput，避免每帧换指针导致输入被重置。
	query *string
	// focusPending 表示下一帧给搜索框要一次焦点。
	focusPending bool
	viewPub      snapPub[uint64]
}

var (
	shortcutHelpMu     sync.Mutex
	shortcutHelpStates = make(map[*chatState]*shortcutHelpState)
)

// getShortcutHelpState 获取或初始化当前 chatState 的快捷键浮层状态。
func getShortcutHelpState(s *chatState) *shortcutHelpState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	closed := s.closed
	s.mu.Unlock()
	shortcutHelpMu.Lock()
	defer shortcutHelpMu.Unlock()
	if closed {
		delete(shortcutHelpStates, s)
		return nil
	}
	st, ok := shortcutHelpStates[s]
	if !ok {
		st = &shortcutHelpState{query: new(string)}
		shortcutHelpStates[s] = st
	}
	return st
}

// toggleShortcutHelp 打开或关闭快捷键浮层；打开时清空上一次的搜索词并让搜索框聚焦。
func (s *chatState) toggleShortcutHelp() {
	st := getShortcutHelpState(s)
	if st == nil {
		return
	}
	shortcutHelpMu.Lock()
	st.open = !st.open
	opened := st.open
	if opened {
		*st.query = ""
		st.focusPending = true
	}
	shortcutHelpMu.Unlock()
	if !opened {
		modalDragReset(shortcutHelpKey)
	}
	publishViewRevision(s, &shortcutHelpMu, &st.viewPub)
	s.invalidate()
}

// closeShortcutHelp 关闭快捷键浮层。
func (s *chatState) closeShortcutHelp() {
	st := getShortcutHelpState(s)
	if st == nil {
		return
	}
	shortcutHelpMu.Lock()
	open := st.open
	st.open = false
	shortcutHelpMu.Unlock()
	modalDragReset(shortcutHelpKey)
	if open {
		publishViewRevision(s, &shortcutHelpMu, &st.viewPub)
		s.invalidate()
	}
}

// IsOpen 报告快捷键浮层是否打开。
func (st *shortcutHelpState) IsOpen() bool {
	if st == nil {
		return false
	}
	shortcutHelpMu.Lock()
	defer shortcutHelpMu.Unlock()
	return st.open
}

// shortcutHelpGroup 是浮层里的一组快捷键，保持快捷键表里的分组顺序。
type shortcutHelpGroup struct {
	name  string
	items []appShortcut
}

// shortcutHelpGroups 按出现顺序把快捷键表分组。
func shortcutHelpGroups(list []appShortcut) []shortcutHelpGroup {
	groups := make([]shortcutHelpGroup, 0, 4)
	index := make(map[string]int, 4)
	for _, sc := range list {
		i, ok := index[sc.group]
		if !ok {
			i = len(groups)
			index[sc.group] = i
			groups = append(groups, shortcutHelpGroup{name: sc.group})
		}
		groups[i].items = append(groups[i].items, sc)
	}
	return groups
}

// shortcutHelpMatches 判断条目是否命中搜索词：标题、键位或分组名包含查询串即命中。
func shortcutHelpMatches(sc appShortcut, query string) bool {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return true
	}
	if strings.Contains(strings.ToLower(sc.title), needle) {
		return true
	}
	if strings.Contains(strings.ToLower(sc.keys), needle) {
		return true
	}
	return strings.Contains(strings.ToLower(sc.group), needle)
}

// filterShortcutHelpGroups 按搜索词过滤分组，丢弃没有命中的分组。
func filterShortcutHelpGroups(groups []shortcutHelpGroup, query string) []shortcutHelpGroup {
	if strings.TrimSpace(query) == "" {
		return groups
	}
	filtered := make([]shortcutHelpGroup, 0, len(groups))
	for _, grp := range groups {
		items := make([]appShortcut, 0, len(grp.items))
		for _, sc := range grp.items {
			if shortcutHelpMatches(sc, query) {
				items = append(items, sc)
			}
		}
		if len(items) > 0 {
			filtered = append(filtered, shortcutHelpGroup{name: grp.name, items: items})
		}
	}
	return filtered
}

// renderShortcutHelp 渲染快捷键浮层（D-15）：搜索、按组两列网格与「在设置中编辑」。
// Esc 与点击浮层外由 ui.DialogBase 关闭；关闭后把状态写回，避免下一帧重新弹出。
func renderShortcutHelp(s *chatState) {
	c := ui.Current()
	st := getShortcutHelpState(s)
	if st == nil {
		return
	}
	if s.uiContext() == nil {
		s.bindUIContext(c)
	}
	shortcutHelpMu.Lock()
	initOpen := st.open
	initFocus := st.focusPending
	initQuery := ""
	if st.query != nil {
		initQuery = *st.query
	}
	shortcutHelpMu.Unlock()
	if !initOpen {
		modalDragReset(shortcutHelpKey)
	}
	viewSig := headerUint64Signal(&shortcutHelpMu, &st.viewPub)

	openSig := ui.NewSignal(initOpen)
	querySig := ui.NewSignal(initQuery)
	focusSig := ui.NewSignal(initFocus)

	ui.Watch(openSig.Get, func(v, prev bool) {
		if !v && prev {
			modalDragReset(shortcutHelpKey)
			s.closeShortcutHelp()
		}
	})
	ui.Watch(querySig.Get, func(v, _ string) {
		shortcutHelpMu.Lock()
		if st.query != nil {
			*st.query = v
		}
		shortcutHelpMu.Unlock()
	})
	type shortcutHelpSync struct {
		open, fp bool
		hasQuery bool
		query    string
	}
	ui.WatchFunc(func() shortcutHelpSync {
		viewSig.Get()
		shortcutHelpMu.Lock()
		open, fp := st.open, st.focusPending
		hasQuery := st.query != nil
		q := ""
		if hasQuery {
			q = *st.query
		}
		shortcutHelpMu.Unlock()
		return shortcutHelpSync{open: open, fp: fp, hasQuery: hasQuery, query: q}
	}, func(v, _ shortcutHelpSync) {
		if v.fp {
			shortcutHelpMu.Lock()
			st.focusPending = false
			shortcutHelpMu.Unlock()
		}
		if !v.open {
			modalDragReset(shortcutHelpKey)
		}
		if openSig.Peek() != v.open {
			openSig.Set(v.open)
		}
		if v.hasQuery && (v.fp || !v.open) && querySig.Peek() != v.query {
			querySig.Set(v.query)
		}
		focusSig.Set(v.fp)
	}, nil)

	winSize := c.Size()
	renderBody := func() {
		modalDragHandle(shortcutHelpKey, ui.Row().Key("shortcut-help-header").
			Style(style.Width(style.Fill), style.Height(shortcutHelpHeaderHeight), style.Padding(0, Space5), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).
			Children(func() {
				ui.Text(locale.T("sideScHelpTitle")).
					Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text))
			}))

		ui.Column().Key("shortcut-help-body").
			Style(style.Width(style.Fill), style.Grow(1), style.Padding(Space5, Space5), style.Gap(Space3)).
			Children(func() {
				SearchField(TextFieldProps{
					Key: "shortcut-help-search", Value: querySig,
					Label: locale.T("sideScHelpSearch"), Placeholder: locale.T("sideScHelpSearch"), FillWidth: true,
					Focused: focusSig.Get,
				})

				groups := ui.NewMemoFunc(func() []shortcutHelpGroup {
					shortcutBindingsSignal.Get()
					return filterShortcutHelpGroups(shortcutHelpGroups(appShortcuts()), querySig.Get())
				}, nil)
				ui.Show(func() bool { return len(groups.Get()) == 0 }, func() {
					ui.Text(locale.T("sideScHelpEmpty")).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				})
				ui.ScrollView().Key("shortcut-help-scroll").
					Style(style.Width(style.Fill), style.Grow(1)).
					Children(func() {
						ui.Dynamic(func() {
							conflicts := shortcutConflicts(effectiveShortcutBindings())
							groupList := groups.Get()
							ui.Column().Key("shortcut-help-groups").
								Style(style.Width(style.Fill), style.Gap(Space3)).
								Children(func() {
									for _, grp := range groupList {
										renderShortcutHelpGroup(grp, conflicts)
									}
								})
						})
					})
			})

		ui.Row().Key("shortcut-help-footer").
			Style(style.Width(style.Fill), style.Height(shortcutHelpHeaderHeight), style.Padding(0, Space5), style.Gap(Space3), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).
			Children(func() {
				ui.Text(locale.T("sideScHelpCount", "count", len(shortcutDefaults()))).
					Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
				// 没有设置状态时（如精简窗口/测试未注入设置）不渲染按钮，避免点了没反应。
				if getChatSettings(s) != nil {
					ui.Box().Key("shortcut-help-footer-spacer").Style(style.Grow(1))
					Button(ButtonOpts{
						Text:    locale.T("sideScHelpEditInSettings"),
						Label:   locale.T("sideScHelpEditInSettingsLabel"),
						Variant: ButtonSecondary,
						OnClick: func() {
							s.closeShortcutHelp()
							openSettingsWindow(s, "shortcuts")
						},
					})
				}
			})
		sz := winSize.Peek()
		width, height := modalResizeClamp(shortcutHelpWidth, shortcutHelpHeight, 0, 0, 360, 240, sz.Width, sz.Height)
		modalResizeGrips(shortcutHelpKey, width, height)
	}
	Sheet(SheetProps{Key: shortcutHelpKey, CardKey: "shortcut-help-card", Label: "shortcut-help-card", Open: openSig}, func() {
		shortcutDim := func() (float32, float32) {
			sz := winSize.Get()
			return modalResizeSheetContentSize(shortcutHelpKey, shortcutHelpWidth, shortcutHelpHeight, 360, 240, sz.Width, sz.Height)
		}
		ui.Column().Style(
			style.Width(func() float32 { w, _ := shortcutDim(); return w }),
			style.Height(func() float32 { _, h := shortcutDim(); return h }),
		).Children(renderBody)
	})
}

// renderShortcutHelpGroup 渲染一组快捷键：组名在上，组内每行左侧标题、右侧键位。
func renderShortcutHelpGroup(grp shortcutHelpGroup, conflicts map[string][]string) {
	ui.Column().Key("shortcut-help-group-"+grp.name).
		Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Radius(RadiusLG), style.Gap(Space0), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border)).
		Children(func() {
			ui.Text(grp.name).
				Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted))
			for _, sc := range grp.items {
				renderShortcutHelpRow(sc, conflicts[sc.id])
			}
		})
}

// renderShortcutHelpRow 渲染一行快捷键：左边标题（冲突项带 10pt 红色角标），右边键位。
func renderShortcutHelpRow(sc appShortcut, conflicts []string) {
	ui.Row().Key("shortcut-help-row-"+sc.id).
		Style(style.Width(style.Fill), style.Height(ControlMD), style.Gap(Space3), style.Align(style.Center)).
		Children(func() {
			ui.Text(sc.title).
				Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

			if len(conflicts) > 0 {
				ui.Row().Key("shortcut-help-conflict-"+sc.id).
					Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(style.Palette.Danger.Alpha(0.14))).
					Children(func() {
						ui.Text(locale.T("sideScHelpConflict")).
							Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(style.Palette.Danger))
					})
			}
			if sc.keys != "" {
				Kbd("shortcut-help-kbd-"+sc.id, sc.keys)
			}
		})
}
