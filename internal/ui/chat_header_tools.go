package mcodeui

import (
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// headerScriptsState 维护标题栏脚本菜单的交互状态，只在 UI 线程读写（按 chatState 附加）。
// expanded 控制「全部脚本」折叠行是否展开，仅在列表较长时使用。
type headerScriptsState struct {
	expanded bool
}

// headerScriptsCollapseThreshold 是脚本菜单超过多少项时折叠「全部脚本」。
const headerScriptsCollapseThreshold = 10

// renderHeaderScriptsMenuButton 渲染标题栏执行命令按钮：有项目工作目录就显示，
// 没有脚本时菜单给出空状态与「添加脚本…」入口；菜单同时列出项目脚本（在前）与 package.json
// 脚本（只读展示），只要存在项目脚本就提供「编辑脚本…」入口打开应用内的脚本编辑弹窗
// （scripts_sheet.go）。
// 数据复用 chat_header.go 的缓存（loadHeaderScripts 加载、getChatHeaderState 读取），不重复实现。
func renderHeaderScriptsMenuButton(s *chatState, threadID string) {
	if s == nil {
		return
	}
	// 脚本编辑弹窗独立于菜单与按钮可见性：打开后每帧都要渲染。
	renderScriptsSheet(s)
	if !s.headerScriptsButtonVisible(threadID) {
		return
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	scripts := append([]Script(nil), hs.scripts[threadID]...)
	_, loaded := hs.scripts[threadID]
	chatHeaderMu.Unlock()
	// 项目脚本排在 package.json 脚本之前（各自保持原有顺序）。
	ordered := make([]Script, 0, len(scripts))
	for _, sc := range scripts {
		if sc.Kind == "project" {
			ordered = append(ordered, sc)
		}
	}
	for _, sc := range scripts {
		if sc.Kind != "project" {
			ordered = append(ordered, sc)
		}
	}
	scripts = ordered
	// 本会话还没拉取过脚本时补拉一次（非 Git 会话不会走 renderChatHeaderGit 的加载路径）；
	// 加载完成后 scripts 里会出现条目（可能为空列表）；失败时不缓存并按指数退避，退避期内不会每帧重试。
	if !loaded {
		s.loadHeaderScripts(threadID)
	}

	// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
	trigger := IconButton(IconButtonProps{
		Icon:   IconPlay(),
		Label:  locale.T("cmpToolsRunScript"),
		Active: hs.scriptsMenuOpen,
		OnClick: func() {
			togglePopoverOpen(&hs.scriptsMenuOpen)
			closeProjectActionMenus(hs, "scripts")
			hs.titleMenuOpen = false
			hs.branchMenuOpen = false
			hs.commitMenuOpen = false
			hs.auxMenuOpen = false
			s.invalidate()
		},
		Variant: ButtonGhost,
		Size:    ControlMD,
	})

	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(trigger, &hs.scriptsMenuOpen, func() {
		hs.scriptsMenuOpen = false
	}, func() {
		popoverCard(ui.Column().Key("chat-header-scripts-menu-unified")).
			Label("chat-header-scripts-menu-unified").
			Style(ui.Style{Gap: Space0, Padding: style.Pad(
				Space1), MinWidth: 220, MaxWidth: 320}).
			Children(func() {
				ui.ScrollView().Key("chat-header-scripts-scroll").
					Label("chat-header-scripts-scroll").
					Style(ui.Style{Width: style.Fill, MaxHeight: 360}).
					Children(func() {
						renderHeaderScriptsMenuRows(s, threadID, func() {
							hs.scriptsMenuOpen = false
						})
					})
			})
	})
}

// renderHeaderScriptsMenuRows 渲染脚本菜单内的脚本列表与编辑入口；供标题栏按钮弹层与窄屏「…」弹层共用。
func renderHeaderScriptsMenuRows(s *chatState, threadID string, closeMenu func()) {
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	scripts := append([]Script(nil), hs.scripts[threadID]...)
	_, loaded := hs.scripts[threadID]
	chatHeaderMu.Unlock()
	ordered := make([]Script, 0, len(scripts))
	for _, sc := range scripts {
		if sc.Kind == "project" {
			ordered = append(ordered, sc)
		}
	}
	for _, sc := range scripts {
		if sc.Kind != "project" {
			ordered = append(ordered, sc)
		}
	}
	scripts = ordered
	if !loaded {
		s.loadHeaderScripts(threadID)
	}
	mn := headerScriptsViewState(s)

	ui.Column().Key("chat-header-scripts-menu-list").
		Style(ui.Style{Gap: Space0, Width: style.Fill}).
		FocusGroup(ui.Vertical).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if loaded && len(scripts) == 0 {
				ui.Text(locale.T("cmpToolsNoScripts")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Padding: style.Pad(

						Space1, Space3)})
			}
			visible := scripts
			if len(scripts) > headerScriptsCollapseThreshold && !mn.expanded {
				visible = scripts[:headerScriptsCollapseThreshold]
			}
			for _, sc := range visible {
				script := sc
				key := "chat-header-script-" + script.Name
				if script.ID != "" {
					key = "chat-header-script-" + script.ID
				}
				menuRow(menuRowProps{
					Key:      key,
					Label:    script.Name,
					Icon:     IconTerminal(),
					Title:    script.Name,
					Trailing: script.Command,
					OnClick: func() {
						if closeMenu != nil {
							closeMenu()
						}
						s.runScriptInTerminal(script)
						s.invalidate()
					},
				})
			}
			if len(scripts) > headerScriptsCollapseThreshold {
				renderHeaderScriptsExpandRow(s, mn, len(scripts))
			}

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(scripts) > 0 {
				ui.Box().Key("chat-header-scripts-divider").
					Style(ui.Style{Width: style.Fill, Height: style.Px(
						Hairline), Background: ThemeDivider(), Margin: style.Pad(

						4, 4, 4, 4)})
			}

			// 只有项目脚本能在弹窗里编辑，package.json 脚本只读展示。
			label := locale.T("cmpToolsAddScript")
			for _, sc := range scripts {
				if sc.Kind == "project" {
					label = locale.T("cmpToolsEditScript")
					break
				}
			}
			menuRow(menuRowProps{
				Key:   "chat-header-scripts-edit",
				Label: label,
				Icon:  IconPencilLine(),
				Title: label,
				OnClick: func() {
					if closeMenu != nil {
						closeMenu()
					}
					openScriptsSheet(s, threadID)
				},
			})
		})
}

// renderHeaderScriptsExpandRow 渲染脚本菜单的「全部脚本（n）」折叠行；点击只展开/收起，不关闭菜单。
func renderHeaderScriptsExpandRow(s *chatState, mn *headerScriptsState, total int) {
	label := locale.T("cmpToolsAllScriptsCount", "count", total)
	more := ui.ButtonBase().Key("chat-header-script-toggle-all").
		Label(label).
		Style(ui.Style{Padding: style.Pad(Space2, Space3), Radius: RadiusPill, Width: style.Fill})
	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(more, "button-press-scale", more.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		more.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if more.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		more.Background(ThemeHover())
	}
	// TODO(mygo 1.0): this handler changes mn.expanded, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	more.OnClick(func() {
		mn.expanded = !mn.expanded
		s.invalidate()
	})
	more.Children(func() {
		ui.Row().Key("chat-header-script-toggle-all-row").
			Style(ui.Style{Gap: Space3, Align: style.Center}).
			Children(func() {
				chevron := IconChevronRight()
				if mn.expanded {
					chevron = IconChevronDown()
				}
				ui.Icon(chevron).Style(ui.Style{Width: 14, Height: 14, TextColor: ThemeSecondaryText()})
				ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()})
			})
	})
}

// headerScriptsMu / headerScriptsMenus 按 chatState 缓存脚本菜单的交互状态（同 chatToolbarState）。
var (
	headerScriptsMu    sync.Mutex
	headerScriptsMenus = make(map[*chatState]*headerScriptsState)
)

func headerScriptsViewState(s *chatState) *headerScriptsState {
	headerScriptsMu.Lock()
	defer headerScriptsMu.Unlock()
	st, ok := headerScriptsMenus[s]
	if !ok {
		st = &headerScriptsState{}
		headerScriptsMenus[s] = st
	}
	return st
}

// currentWorkbenchConfig 返回设置面板里当前加载的工作台配置；没有设置状态时回落磁盘配置，再回落默认值。
func currentWorkbenchConfig(s *chatState) config.WorkbenchConfig {
	if st := getChatSettings(s); st != nil {
		st.mu.Lock()
		wb := st.cfg.Workbench
		st.mu.Unlock()
		return wb
	}
	return config.Defaults().Workbench
}

// installedOpenInApps 把配置里的打开方式转成菜单项：只保留已启用、本机可用的应用。
// 可用指应用路径存在，或（macOS 上）配置了非空 BundleID，后者用 open -b 唤起。
// 文件管理器与终端由调用方单独列出，这里只处理配置中的应用。
func installedOpenInApps(wb config.WorkbenchConfig, statFn func(string) bool) []openInApp {
	if statFn == nil {
		statFn = defaultOpenInAppStat
	}
	var apps []openInApp
	for _, app := range wb.OpenInAppsOrDefault() {
		if !app.Enabled {
			continue
		}
		path := strings.TrimSpace(app.AppPath)
		bundle := strings.TrimSpace(app.BundleID)
		switch {
		case path != "" && statFn(path):
			apps = append(apps, openInApp{Name: app.Name, AppPath: path, BundleID: bundle})
		case bundle != "" && openInGOOS == "darwin":
			apps = append(apps, openInApp{Name: app.Name, AppPath: path, BundleID: bundle})
		}
	}
	return apps
}

const openInAppsCacheTTL = 30 * time.Second

type openInAppsCacheEntry struct {
	fingerprint string
	apps        []openInApp
	hasValue    bool
	updatedAt   time.Time
	probing     bool
}

var (
	openInAppsCacheMu  sync.Mutex
	openInAppsCache    = make(map[*chatState]*openInAppsCacheEntry)
	openInAppsCacheGen uint64
)

func clearOpenInAppsCache() {
	openInAppsCacheMu.Lock()
	defer openInAppsCacheMu.Unlock()
	openInAppsCache = make(map[*chatState]*openInAppsCacheEntry)
	openInAppsCacheGen++
}

func openInAppsConfigFingerprint(wb config.WorkbenchConfig, goos string) string {
	apps := wb.OpenInAppsOrDefault()
	var b strings.Builder
	b.WriteString(goos)
	for _, app := range apps {
		b.WriteByte('|')
		b.WriteString(app.Name)
		b.WriteByte(0)
		b.WriteString(app.AppPath)
		b.WriteByte(0)
		b.WriteString(app.BundleID)
		b.WriteByte(0)
		if app.Enabled {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	return b.String()
}

// cachedOpenInApps 读取内存缓存的可用「打开方式」列表；缓存未命中或超过 30 秒 TTL 时
// 仅派发一次后台 goroutine 探测本机应用并调用 s.invalidate()，不在渲染路径同步执行 os.Stat。
func cachedOpenInApps(s *chatState, wb config.WorkbenchConfig) []openInApp {
	fp := openInAppsConfigFingerprint(wb, openInGOOS)
	now := time.Now()

	openInAppsCacheMu.Lock()
	entry := openInAppsCache[s]
	if entry == nil {
		entry = &openInAppsCacheEntry{}
		openInAppsCache[s] = entry
	}
	var cached []openInApp
	sameFP := entry.hasValue && entry.fingerprint == fp
	if sameFP {
		cached = append([]openInApp(nil), entry.apps...)
	}
	fresh := sameFP && now.Sub(entry.updatedAt) < openInAppsCacheTTL
	if !fresh && !entry.probing {
		entry.probing = true
		statFn := openInStatFn
		gen := openInAppsCacheGen
		go func() {
			probed := installedOpenInApps(wb, statFn)
			openInAppsCacheMu.Lock()
			if openInAppsCacheGen == gen {
				if cur := openInAppsCache[s]; cur == entry {
					cur.fingerprint = fp
					cur.apps = probed
					cur.hasValue = true
					cur.updatedAt = time.Now()
					cur.probing = false
				}
			}
			openInAppsCacheMu.Unlock()
			if s != nil {
				s.invalidate()
			}
		}()
	}
	openInAppsCacheMu.Unlock()
	return cached
}

func cachedOpenInAppsFresh(s *chatState, wb config.WorkbenchConfig) ([]openInApp, bool) {
	fp := openInAppsConfigFingerprint(wb, openInGOOS)
	now := time.Now()
	openInAppsCacheMu.Lock()
	defer openInAppsCacheMu.Unlock()
	entry := openInAppsCache[s]
	if entry != nil && entry.hasValue && entry.fingerprint == fp && now.Sub(entry.updatedAt) < openInAppsCacheTTL {
		return append([]openInApp(nil), entry.apps...), true
	}
	return nil, false
}

func (s *chatState) openInWithApp(app openInApp, dir string) {
	if err := openInWithApp(app, dir); err != nil {
		s.setToast(locale.T("cmpToolsOpenFailed", "err", err.Error()))
	}
}

// openInDefaultEditor 用「打开方式」列表里第一个可用应用打开目录（默认列表首位是编辑器），
// 一个可用应用都没有时退回系统文件管理器打开目录本身。
func openInDefaultEditor(s *chatState, dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	wb := currentWorkbenchConfig(s)
	apps, ok := cachedOpenInAppsFresh(s, wb)
	if !ok {
		apps = installedOpenInApps(wb, openInStatFn)
	}
	if len(apps) > 0 {
		s.openInWithApp(apps[0], dir)
		return
	}
	s.openInWithApp(openInApp{Name: openInFileManagerName()}, dir)
}

// renderHeaderOpenInButton 渲染标题栏「打开方式」按钮：菜单列出配置中已启用且已安装的应用，
// 末尾是「自定义…」，跳到设置里的「打开方式」页。打开逻辑复用 openInWithApp，不改原函数。
func renderHeaderOpenInButton(s *chatState, threadID string) {
	if s == nil || threadID == "" {
		return
	}
	dir := s.headerProjectDir(threadID)
	if dir == "" {
		return
	}
	hs := getChatHeaderState(s)

	// TODO(mygo 1.0): IconButton no longer takes a context: give the key to the element it makes with .Key
	trigger := IconButton(IconButtonProps{
		Icon:   IconSquareArrowOutUpRight(),
		Label:  locale.T("cmpToolsOpenInOtherApp"),
		Active: hs.openInMenuOpen,
		OnClick: func() {
			togglePopoverOpen(&hs.openInMenuOpen)
			closeProjectActionMenus(hs, "openin")
			hs.titleMenuOpen = false
			hs.branchMenuOpen = false
			hs.commitMenuOpen = false
			hs.auxMenuOpen = false
			s.invalidate()
		},
		Variant: ButtonGhost,
		Size:    ControlMD,
	})

	// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
	appPopover(trigger, &hs.openInMenuOpen, func() {
		hs.openInMenuOpen = false
	}, func() {
		popoverCard(ui.Column().Key("chat-header-open-in-menu-unified")).
			Style(ui.Style{Gap: Space0, Padding: style.Pad(
				Space1), MinWidth: 200, MaxWidth: 300}).
			FocusGroup(ui.Vertical).
			Children(func() {
				renderHeaderOpenInMenuRows(s, dir, func() {
					hs.openInMenuOpen = false
				})
			})
	})
}

// renderHeaderOpenInMenuRows 渲染「在其它应用中打开」的菜单行，供标题栏按钮弹层与窄屏「…」弹层共用。
func renderHeaderOpenInMenuRows(s *chatState, dir string, closeMenu func()) {
	c := ui.Current()
	apps := cachedOpenInApps(s, currentWorkbenchConfig(s))
	openSettings := func() {
		if closeMenu != nil {
			closeMenu()
		}
		openSettingsWindow(s, "openIn")
		s.invalidate()
	}

	menuRow(menuRowProps{
		Key:   "chat-header-open-in-unified-finder",
		Label: openInFileManagerName(),
		Icon:  IconFolderOpen(),
		Title: openInFileManagerName(),
		OnClick: func() {
			if closeMenu != nil {
				closeMenu()
			}
			s.openInWithApp(openInApp{Name: openInFileManagerName()}, dir)
			s.invalidate()
		},
	})
	// 终端读取 General.TerminalShell 配置的终端应用，空则默认 Terminal。
	menuRow(menuRowProps{
		Key:   "chat-header-open-in-unified-terminal",
		Label: locale.T("cmpToolsOpenInTerminal"),
		Icon:  IconTerminal(),
		Title: locale.T("cmpToolsOpenInTerminal"),
		OnClick: func() {
			if closeMenu != nil {
				closeMenu()
			}
			if err := openDirInExternalTerminal(dir, getTerminalConfiguredShell(s)); err != nil {
				s.setToast(locale.T("cmpToolsOpenTerminalFailed", "err", err.Error()))
			}
			s.invalidate()
		},
	})
	for _, app := range apps {
		a := app
		menuRow(menuRowProps{
			Key:   "chat-header-open-in-unified-" + a.Name,
			Label: a.Name,
			Icon:  IconExternalLink(),
			Title: a.Name,
			OnClick: func() {
				if closeMenu != nil {
					closeMenu()
				}
				s.openInWithApp(a, dir)
				s.invalidate()
			},
		})
	}
	ui.Box().Key("chat-header-open-in-unified-divider").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			Hairline), Background: ThemeDivider(), Margin: style.Pad(

			4, 4, 4, 4)})
	menuRow(menuRowProps{
		Key:   "chat-header-open-in-unified-copy-path",
		Label: locale.T("cmpToolsCopyPath"),
		Icon:  IconCopy(),
		Title: locale.T("cmpToolsCopyPath"),
		OnClick: func() {
			if closeMenu != nil {
				closeMenu()
			}
			c.WriteClipboard(dir)
			s.setToast(locale.T("cmpToolsCopiedPath"))
			s.invalidate()
		},
	})
	menuRow(menuRowProps{
		Key:     "chat-header-open-in-unified-custom",
		Label:   locale.T("cmpToolsCustomize"),
		Icon:    IconSettings(),
		Title:   locale.T("cmpToolsCustomize"),
		OnClick: openSettings,
	})
}
