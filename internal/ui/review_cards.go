package mcodeui

import (
	"context"
	"path"
	"slices"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// reviewCardHeadHeight 是改动卡片吸顶文件头的高度。
const reviewCardHeadHeight float32 = 32

// reviewRowKey 标识卡片列表的一行：每个文件占文件头与正文两行。
type reviewRowKey struct {
	path string
	body bool
}

// reviewStatusCode 把审阅状态（后端字母或旧接口单词）映射为 Git 状态字母。
func reviewStatusCode(status string) byte {
	switch status {
	case "A", "added":
		return 'A'
	case "D", "deleted":
		return 'D'
	case "R", "renamed":
		return 'R'
	case "C", "copied":
		return 'C'
	case "?", "untracked":
		return '?'
	case "U", "unmerged", "conflicted":
		return 'U'
	}
	return 'M'
}

// reviewCardOpen 返回卡片是否展开：默认折叠，只看用户显式开合过的值。
func reviewCardOpen(dp *diffPanelState, path string) bool {
	return dp.cardOpen[path]
}

// 调用方持有 diffPanelMu。
func setReviewCardOpenLocked(dp *diffPanelState, path string, open bool) {
	if dp.cardOpen == nil {
		dp.cardOpen = make(map[string]bool)
	}
	dp.cardOpen[path] = open
}

type listController struct {
	visibleFn    func() (int, int)
	scrollToFn   func(int, style.Alignment)
	pendingRow   int
	pendingAlign style.Alignment
	hasPending   bool
}

func (c *listController) Visible() (int, int) {
	if c == nil || c.visibleFn == nil {
		return 0, -1
	}
	return c.visibleFn()
}

func (c *listController) ScrollTo(row int, align style.Alignment) {
	if c == nil {
		return
	}
	if c.scrollToFn != nil {
		c.scrollToFn(row, align)
		return
	}
	c.pendingRow, c.pendingAlign, c.hasPending = row, align, true
}

func bindListController[T any, K comparable](c *listController, l *ui.ListElement[T, K]) {
	if c == nil || l == nil {
		return
	}
	c.visibleFn = l.Visible
	c.scrollToFn = func(i int, align style.Alignment) { l.ScrollTo(i, align) }
	if c.hasPending {
		c.hasPending = false
		l.ScrollTo(c.pendingRow, c.pendingAlign)
	}
}

// reviewCardNote 是卡片正文里一行灰字说明（二进制、过大、读取失败等），可带重试。
func reviewCardNote(key, text string, retry func()) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space2), style.Align(style.Center)).Children(func() {
		ui.Text(text).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0))
		if retry != nil {
			Button(ButtonOpts{Key: key + "-retry", Text: locale.T("commonRetry"), Variant: ButtonGhost, Size: ControlSM, OnClick: retry})
		}
	})
}

// reviewCardLoading 是卡片正文读取中的一行：小号加载指示加灰字，与 reviewCardNote 同一行高。
func reviewCardLoading(key string) {
	ui.Row().Key(key).Style(style.Width(style.Fill), style.Padding(Space3, Space4), style.Gap(Space2), style.Align(style.Center)).Children(func() {
		LoadingIndicator(key+"-spinner", "", IconSM)
		ui.Text(locale.T("gitLoading")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
	})
}

type reviewCardsController struct {
	renderRow func(relRow int)
}

// prepareReviewCards 准备审阅文件卡片列表的按行渲染与快捷键/滚动状态；可在独立列表或统一时间轴列表中按偏移量调用。
func prepareReviewCards(s *chatState, dp *diffPanelState, host ui.Element, tid string, snapshot ReviewSnapshot, g *reviewGit, rh reviewHost, list *listController, rowOffset int, railWidth float32) reviewCardsController {
	bindGitPaneUIContext(s, ui.Current())
	files := snapshot.Files
	base := reviewKey(s, tid, snapshot, "")
	scope := reviewScope(snapshot.Scope)
	diffPanelMu.Lock()
	selected := dp.selectedPath
	readKeys := dp.readKeys
	reads := make([]bool, len(files))
	opens := make([]bool, len(files))
	touched := make([]bool, len(files))
	for i, file := range files {
		key := base
		key.path = file.Path
		reads[i] = slices.Contains(readKeys, reviewReadKey(key, file))
		opens[i] = reviewCardOpen(dp, file.Path)
		touched[i] = scope == "all" && dp.sessionFiles[file.Path]
	}
	diffPanelMu.Unlock()
	// 跟随、时间线或恢复改变选中文件时，展开并滚动到它。
	ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "pane").Get() }, func(_, _ uint64) {
		diffPanelMu.Lock()
		path := dp.selectedPath
		if path == dp.scrolledPath {
			diffPanelMu.Unlock()
			return
		}
		dp.scrolledPath = path
		i := slices.IndexFunc(files, func(file ReviewFile) bool { return file.Path == path })
		if i >= 0 {
			setReviewCardOpenLocked(dp, path, true)
			opens[i] = true
		}
		diffPanelMu.Unlock()
		if i >= 0 {
			list.ScrollTo(rowOffset+2*i, style.Start)
		}
	})

	current := func() int {
		diffPanelMu.Lock()
		selected := dp.selectedPath
		diffPanelMu.Unlock()
		first, _ := list.Visible()
		for i, file := range files {
			if file.Path == selected {
				return i
			}
		}
		return min(max((first-rowOffset)/2, 0), len(files)-1)
	}
	focus := func(i int) {
		i = min(max(i, 0), len(files)-1)
		selectReviewFile(s, dp, tid, files[i].Path, rh)
		diffPanelMu.Lock()
		dp.scrolledPath = files[i].Path
		diffPanelMu.Unlock()
		list.ScrollTo(rowOffset+2*i, style.Start)
	}
	toggleCard := func(i int) {
		diffPanelMu.Lock()
		curOpen := reviewCardOpen(dp, files[i].Path)
		setReviewCardOpenLocked(dp, files[i].Path, !curOpen)
		dp.scrolledPath = files[i].Path
		diffPanelMu.Unlock()
		selectReviewFile(s, dp, tid, files[i].Path, rh)
	}
	toggleRead := func(i int) {
		key := base
		key.path = files[i].Path
		toggleReviewRead(dp, reviewReadKey(key, files[i]))
		diffPanelMu.Lock()
		wasRead := slices.Contains(dp.readKeys, reviewReadKey(key, files[i]))
		// 标记已查看后收起并把文件头顶到最上，下一个文件紧接着出现；取消已查看不自动展开。
		if wasRead {
			setReviewCardOpenLocked(dp, files[i].Path, false)
		}
		diffPanelMu.Unlock()
		rememberReviewPreference(s, dp, tid)
		if wasRead {
			list.ScrollTo(rowOffset+2*i, style.Start)
		}
		invalidateGitPaneArea(s, "pane")
	}
	if host.Valid() && len(files) > 0 {
		host.OnKey(func(k ui.KeyEvent) bool {
			if k.Mods != 0 {
				return false
			}
			switch k.Key {
			case ui.KeyJ, ui.KeyBracketRight:
				focus(current() + 1)
				return true
			case ui.KeyK, ui.KeyBracketLeft:
				focus(current() - 1)
				return true
			case ui.KeyV:
				toggleRead(current())
				return true
			case ui.KeyEnter:
				toggleCard(current())
				return true
			case ui.KeySpace:
				if g != nil {
					g.toggleStage(s, files[current()].Path)
					return true
				}
			}
			return false
		})
	}

	return reviewCardsController{
		renderRow: func(relRow int) {
			i := relRow / 2
			file := files[i]
			if relRow%2 == 0 {
				renderReviewCardHead(s, dp, tid, file, opens[i], reads[i], touched[i], file.Path == selected, railWidth, g, rh, func() { toggleCard(i) }, func() { toggleRead(i) })
				return
			}
			renderBody := func() {
				openFn := func() bool {
					if s != nil {
						gitPaneAreaSignal(s, "pane").Get()
					}
					diffPanelMu.Lock()
					op := reviewCardOpen(dp, file.Path)
					diffPanelMu.Unlock()
					return op
				}
				motionUnfoldBody("review-card-body-"+file.Path, openFn, func() {
					diffPanelMu.Lock()
					if dp.mountedBodies == nil {
						dp.mountedBodies = make(map[reviewDiffKey]int)
					}
					key := base
					key.path = file.Path
					dp.mountedBodies[key]++
					diffPanelMu.Unlock()
					ui.OnCleanup(func() {
						diffPanelMu.Lock()
						if dp.mountedBodies[key]--; dp.mountedBodies[key] == 0 {
							delete(dp.mountedBodies, key)
						}
						dp.contentOrder = trimReviewCache(dp, dp.contents, dp.contentOrder)
						dp.viewOrder = trimReviewCache(dp, dp.views, dp.viewOrder)
						diffPanelMu.Unlock()
					})
					type editorInput struct {
						entry reviewContentEntry
						split bool
					}
					// 草稿更新只刷新注解。文件内容或布局变化才重建编辑器。
					ui.DynamicOn(func() editorInput {
						gitPaneAreaSignal(s, "pane").Get()
						diffPanelMu.Lock()
						defer diffPanelMu.Unlock()
						input := editorInput{split: dp.preferSplit && dp.reviewWidth-railWidth >= reviewWideWidth}
						if entry := dp.contents[key]; entry != nil && !entry.loading {
							input.entry = *entry
						}
						return input
					}, func(input editorInput) {
						renderReviewFile(s, dp, tid, snapshot, file, input.split, reviewWideWidth)
					})
				})
			}
			if railWidth > 0 {
				ui.Row().Key("git-all-file-body-row-"+file.Path).Style(style.Width(style.Fill), style.Align(style.Stretch), style.Background(style.Palette.Background)).Children(func() {
					renderGitTimelineRailLine(railWidth)
					ui.Column().Key("git-all-file-body-content-"+file.Path).Style(style.Grow(1), style.MinWidth(0)).Children(renderBody)
				})
				return
			}
			renderBody()
		},
	}
}

// renderReviewCards 把改动渲染为连续滚动的文件卡片：文件头吸顶，正文展开时才读取全文。
func renderReviewCards(s *chatState, dp *diffPanelState, host ui.Element, tid string, snapshot ReviewSnapshot, g *reviewGit, rh reviewHost) {
	files := snapshot.Files
	var ctrlBox listController
	ctrl := prepareReviewCards(s, dp, host, tid, snapshot, g, rh, &ctrlBox, 0, 0)
	type reviewCardRowItem struct {
		relRow int
		key    reviewRowKey
		header bool
	}
	items := make([]reviewCardRowItem, 2*len(files))
	for i := range items {
		items[i] = reviewCardRowItem{
			relRow: i,
			key:    reviewRowKey{files[i/2].Path, i%2 == 1},
			header: i%2 == 0,
		}
	}
	l := ui.List(items, func(it reviewCardRowItem) reviewRowKey { return it.key }, func(it reviewCardRowItem, _ ui.ListRow) {
		ctrl.renderRow(it.relRow)
	})
	l.Header(func(it reviewCardRowItem) bool { return it.header })
	l.Key("review-files").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
	bindListController(&ctrlBox, l)
}

// renderReviewCardHead 渲染吸顶文件头：暂存勾选、开合箭头、状态、本线程圆点、文件名与目录、增删行数、悬停操作与已查看。
func renderReviewCardHead(s *chatState, dp *diffPanelState, tid string, file ReviewFile, open, read, threadTouched, selected bool, railWidth float32, g *reviewGit, rh reviewHost, onToggle, onRead func()) {
	hoveredSig := ui.NewSignal(false)
	openSig := ui.NewSignal(open)
	readSig := ui.NewSignal(read)
	selectedSig := ui.NewSignal(selected)
	if s != nil && dp != nil {
		baseKey := reviewDiffKey{workspace: reviewWorkspace(s, tid), threadID: tid, scope: reviewScope(dp.scope), turnID: dp.turnID, base: dp.snapshot.BaseRevision, head: dp.snapshot.HeadRevision, path: file.Path, prNumber: dp.snapshot.Number}
		ui.Watch(gitPaneAreaSignal(s, "pane").Get, func(_, _ uint64) {
			diffPanelMu.Lock()
			openSig.Set(reviewCardOpen(dp, file.Path))
			readSig.Set(slices.Contains(dp.readKeys, reviewReadKey(baseKey, file)))
			selectedSig.Set(dp.selectedPath == file.Path)
			diffPanelMu.Unlock()
		})
	}

	headBg := func() style.Color {
		// 吸顶时下方正文会滚过，底色必须不透明。
		bg := ThemeWindowBg()
		if rh.dialog {
			bg = ThemeSurface()
		}
		if selectedSig.Get() {
			bg = bg.Mix(ThemeAccent(), 0.08)
		}
		if hoveredSig.Get() {
			bg = bg.Mix(ThemePrimaryText(), 0.04)
		}
		return bg
	}
	var headBorder []style.Attr
	if railWidth > 0 {
		headBorder = []style.Attr{style.Gap(0)}
	} else {
		headBorder = []style.Attr{
			style.Padding(0, Space2, 0, Space1),
			style.Gap(Space1),
			style.BorderWidth(0, 0, Hairline, 0),
			style.BorderColor(style.Palette.Border),
		}
	}
	headAttrs := append([]style.Attr{
		style.Width(style.Fill),
		style.Height(reviewCardHeadHeight),
		style.Align(style.Center),
		style.Background(headBg),
	}, headBorder...)
	head := ui.Row().Key("review-card-head-" + file.Path).Label(file.Path).Style(headAttrs...).OnHover(hoveredSig.Set).Focusable().OnClick(onToggle)
	head.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 || k.Key != ui.KeyEnter || !head.Focused() {
			return false
		}
		onToggle()
		return true
	})
	menu := func(m *ui.Menu) { reviewFileMenu(m, s, dp, tid, file, g, rh) }
	head.ContextMenu(menu)
	renderContent := func() {
		if g != nil {
			g.renderStageBox(s, file.Path)
		}
		label := ui.Row().Key("review-file-"+file.Path).Style(style.Grow(1), style.MinWidth(0), style.Height(reviewCardHeadHeight), style.Padding(0, Space1), style.Gap(Space2), style.Justify(style.Start), style.Align(style.Center))
		label.Children(func() {
			ui.Icon(IconChevronRight()).Style(
				style.Width(IconSM),
				style.Height(IconSM),
				style.TextColor(ThemeTertiaryText),
				style.NoShrink(true),
				style.Rotate(func() float32 {
					if openSig.Get() {
						return 90
					}
					return 0
				}),
				style.When(func() bool { return !reduceMotion() }, ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: animateDuration(motionFast), Ease: motionEaseStandard}, Pose: true})),
			)
			letter, color := gitStatusPresentation(reviewStatusCode(file.Status))
			ui.Text(letter).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(600), style.TextColor(color), style.Width(Space3), style.NoShrink(true))
			if threadTouched {
				ui.Box().Key("review-thread-dot-"+file.Path).Label(locale.T("gitReviewChatChangeAria", "path", file.Path)).Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(style.Palette.Accent), style.NoShrink(true))
			}
			name := path.Base(file.Path)
			ui.Text(name).Style(
				style.FontSize(uiFontBind(TypeFootnote)),
				style.TextColor(func() style.Color {
					if readSig.Get() {
						return ThemeTertiaryText()
					}
					return ThemePrimaryText()
				}),
				style.SingleLine(true),
				style.MinWidth(0),
			)
			if dir := path.Dir(file.Path); dir != "." {
				ui.Text(dir).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.MinWidth(0)).TruncateStart()
			}
		})
		if file.Additions > 0 {
			ui.Text("+"+strconv.Itoa(file.Additions)).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Success), style.NoShrink(true))
		}
		if file.Deletions > 0 {
			ui.Text("−"+strconv.Itoa(file.Deletions)).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.NoShrink(true))
		}
		if g != nil {
			g.renderFileAction(s, dp, file.Path, hoveredSig.Get)
		}
		moreFocusedSig := ui.NewSignal(false)
		ui.Box().Style(style.Opacity(func() float32 {
			if !hoveredSig.Get() && !moreFocusedSig.Get() {
				return 0
			}
			return 1
		})).Children(func() {
			more := IconButton(IconButtonProps{Key: "review-file-more-" + file.Path, Icon: IconMoreHorizontal(), Label: locale.T("gitMoreOps"), Variant: ButtonGhost, Size: ControlXS})
			more.OnFocus(moreFocusedSig.Set)
			more.Menu(menu)
		})
		renderReviewReadButton(file.Path, readSig.Get, hoveredSig.Get, onRead)
	}
	if railWidth > 0 {
		head.Children(func() {
			renderGitTimelineRailLine(railWidth)
			ui.Row().Key("review-card-head-content-"+file.Path).Style(style.Grow(1), style.MinWidth(0), style.Height(reviewCardHeadHeight), style.Padding(0, Space2, 0, Space1), style.Gap(Space1), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).Children(renderContent)
		})
		return
	}
	head.Children(renderContent)
}

// renderReviewReadButton 是文件头末尾的「已查看」：未查看时只在悬停出现，已查看时常驻对勾。
func renderReviewReadButton(filePath string, read, hovered func() bool, onClick func()) {
	focusedSig := ui.NewSignal(false)
	label := func() string {
		if read() {
			return locale.T("gitReviewMarkUnviewed")
		}
		return locale.T("gitReviewMarkViewed")
	}
	button := ui.ButtonBase().Key("review-read-"+filePath).Label(label).Tooltip(label).Style(
		style.Width(ControlXS),
		style.Height(ControlXS),
		style.Radius(RadiusSM),
		style.Justify(style.Center),
		style.Align(style.Center),
		style.Opacity(func() float32 {
			if !read() && !hovered() && !focusedSig.Get() {
				return 0
			}
			return 1
		}),
		composerPressStyle(true),
	)
	button.OnFocus(focusedSig.Set)
	button.OnClick(func() {
		onClick()
	})
	button.Children(func() {
		ui.Dynamic(func() {
			isRead := read()
			icon := IconEye()
			fg := ThemeSecondaryText()
			if isRead {
				icon = IconCheck()
				fg = ThemeAccent()
			}
			ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(fg))
		})
	})
}

// reviewFileMenu 是文件头「⋯」与右键菜单：「未提交」范围复用 Git 文件菜单，其余范围只给通用项。
func reviewFileMenu(m *ui.Menu, s *chatState, dp *diffPanelState, tid string, file ReviewFile, g *reviewGit, rh reviewHost) {
	c := ui.Current()
	if g != nil {
		entry, ok := g.entry(file.Path)
		if !ok {
			entry = git.StatusEntry{Path: file.Path}
		}
		gitFileMenu(m, s, tid, g.ps, entry, func() {
			diffPanelMu.Lock()
			dp.gitDetail = file.Path
			diffPanelMu.Unlock()
			invalidateGitPaneArea(s, "pane")
		})
		return
	}
	deleted := reviewStatusCode(file.Status) == 'D'
	if !rh.dialog {
		m.Item(locale.T("gitOpenInEditor")).Disabled(deleted).OnClick(func() {
			s.openFileManagerFileExternal(tid, file.Path)
		})
		m.Item(locale.T("gitRevealInFiles")).Disabled(deleted).OnClick(func() {
			inspectorSelect(s, sidePaneFileID, false)
			dir := path.Dir(file.Path)
			if dir == "." {
				dir = ""
			}
			s.fileTreeRevealDir(tid, dir)
			s.fileTreeSelect(file.Path, 0)
		})
	}
	m.Item(locale.T("gitCopyPath")).OnClick(func() {
		c.WriteClipboard(file.Path)
	})
}

// reviewGit 是「未提交」范围下改动面板借用的 Git 状态：暂存、撤销、冲突与提交框。
type reviewGit struct {
	ps                 *gitPaneState
	st                 *gitChangesState
	client             gitChangesClient
	entries            map[string]git.StatusEntry
	busy, pendingShown bool
	pending            string
}

// reviewGitFor 只在「全部」范围且客户端支持 Git 写操作时返回；同时让 Git 状态保持刷新与监听。
func reviewGitFor(s *chatState, scope string) *reviewGit {
	if scope != "all" {
		return nil
	}
	client, ok := s.client.(gitChangesClient)
	if _, pane := s.client.(gitPaneClient); !ok || !pane {
		return nil
	}
	ps := getGitPaneState(s)
	if ps == nil || ps.threadID == "" {
		return nil
	}
	ps.setVisible(true)
	ps.mu.Lock()
	root := ps.state.WorkDir
	entries := make(map[string]git.StatusEntry, len(ps.entries))
	for _, e := range ps.entries {
		entries[e.Path] = e
	}
	ps.mu.Unlock()
	if root == "" {
		return nil
	}
	st := gitChangesStateFor(ps)
	st.mu.Lock()
	g := &reviewGit{ps: ps, st: st, client: client, entries: entries, busy: st.busy, pending: st.pending, pendingShown: st.pendingShown}
	st.mu.Unlock()
	return g
}

// reviewGitSyncPaths 在改动路径集合变化（撤销、新建、删除文件）时重取一次「未提交」。
func reviewGitSyncPaths(s *chatState, dp *diffPanelState, g *reviewGit, tid string, loading bool) {
	g.ps.mu.Lock()
	sig := g.ps.pathsSig
	g.ps.mu.Unlock()
	diffPanelMu.Lock()
	seen, changed := dp.gitSigSeen, dp.gitSig != sig
	if !loading {
		dp.gitSig, dp.gitSigSeen = sig, true
	}
	diffPanelMu.Unlock()
	if seen && changed && !loading {
		s.loadDiff(tid, "")
	}
}

// staged 返回文件的暂存状态：全部暂存、部分暂存（索引与工作区都有改动）。
func (g *reviewGit) entry(p string) (git.StatusEntry, bool) {
	if g.ps != nil {
		g.ps.mu.Lock()
		defer g.ps.mu.Unlock()
		for _, e := range g.ps.entries {
			if e.Path == p {
				return e, true
			}
		}
		return git.StatusEntry{}, false
	}
	e, ok := g.entries[p]
	return e, ok
}

func (g *reviewGit) state() (busy bool, pending string, pendingShown bool) {
	if g.st != nil {
		g.st.mu.Lock()
		defer g.st.mu.Unlock()
		return g.st.busy, g.st.pending, g.st.pendingShown
	}
	return g.busy, g.pending, g.pendingShown
}

func (g *reviewGit) staged(p string) (all, partial bool) {
	e, ok := g.entry(p)
	if !ok || e.Index == 0 || e.Index == ' ' || e.Index == '?' {
		return false, false
	}
	if e.Worktree != 0 && e.Worktree != ' ' {
		return false, true
	}
	return true, false
}

func (g *reviewGit) toggleStage(s *chatState, p string) {
	e, ok := g.entry(p)
	busy, _, _ := g.state()
	if !ok || gitEntryConflicted(e) || busy {
		return
	}
	all, _ := g.staged(p)
	tid := g.ps.threadID
	gitChangesRun(g.ps, g.st, "stage:"+p, func(ctx context.Context) error {
		if all {
			return g.client.GitUnstageFiles(ctx, tid, []string{p})
		}
		return g.client.GitStageFiles(ctx, tid, []string{p})
	})
}

// renderStageBox 渲染文件头最左侧的暂存勾选框；冲突文件留空位保持对齐。
func (g *reviewGit) renderStageBox(s *chatState, p string) {
	ui.Dynamic(func() {
		if s != nil {
			gitPaneAreaSignal(s, "pane").Get()
			gitPaneAreaSignal(s, "changes").Get()
		}
		e, ok := g.entry(p)
		if !ok || gitEntryConflicted(e) {
			ui.Box().Style(style.Width(ControlXS), style.Height(ControlXS), style.NoShrink(true))
			return
		}
		all, partial := g.staged(p)
		_, pending, pendingShown := g.state()
		label := locale.T("gitStage")
		if all {
			label = locale.T("gitUnstage")
		}
		box := ui.ButtonBase().Key("review-stage-"+p).Label(label).Tooltip(label).Style(style.Width(ControlXS), style.Height(ControlXS), style.Justify(style.Center), style.Align(style.Center), style.NoShrink(true)).Disabled(func() bool {
			if s != nil {
				gitPaneAreaSignal(s, "changes").Get()
			}
			busy, _, _ := g.state()
			return busy
		})
		box.OnClick(func() {
			g.toggleStage(s, p)
		})
		box.Children(func() {
			if pending == "stage:"+p && pendingShown {
				LoadingIndicator("review-stage-loading", "", IconSM, ThemePrimaryText())
				return
			}
			markStyle := style.Of(
				style.Width(Space3),
				style.Height(Space3),
				style.Radius(RadiusXS),
				style.Justify(style.Center),
				style.Align(style.Center), motionFeedback(),
			)
			if all || partial {
				markStyle = style.Of(markStyle, style.Background(style.Palette.Accent))
			} else {
				markStyle = style.Of(markStyle, style.BorderWidth(1), style.BorderColor(ThemeTertiaryText), style.Hover(style.BorderColor(style.Palette.TextMuted)))
			}
			mark := ui.Box().Key("mark").Style(markStyle)
			mark.Children(func() {
				switch {
				case all:
					ui.Icon(IconCheck()).Style(style.Width(Space3), style.Height(Space3), style.TextColor(style.Palette.AccentText))
				case partial:
					ui.Box().Style(style.Width(Space2), style.Height(Space0), style.Radius(RadiusPill), style.Background(style.Palette.AccentText))
				}
			})
		})
	})
}

// renderFileAction 是文件头的悬停操作：冲突文件常驻「解决冲突」，其余文件悬停出现「撤销文件」。
func (g *reviewGit) renderFileAction(s *chatState, dp *diffPanelState, p string, hovered func() bool) {
	e, ok := g.entry(p)
	if !ok {
		return
	}
	if gitEntryConflicted(e) {
		Button(ButtonOpts{Key: "review-resolve-" + p, Text: locale.T("gitResolveConflicts"), Variant: ButtonSecondary, Size: ControlXS, OnClick: func() {
			diffPanelMu.Lock()
			dp.gitDetail = p
			diffPanelMu.Unlock()
			invalidateGitPaneArea(s, "pane")
		}})
		return
	}
	agentBusy := gitPaneAgentBusy(s, g.ps.threadID)
	tip := locale.T("gitDiscardFileChanges")
	if agentBusy {
		tip = locale.T("gitAgentBusy")
	}
	key := "discard:" + p
	focusedSig := ui.NewSignal(false)
	ui.Box().Style(style.Opacity(func() float32 {
		if s != nil {
			gitPaneAreaSignal(s, "changes").Get()
		}
		_, pending, pendingShown := g.state()
		if !hovered() && !focusedSig.Get() && !(pending == key && pendingShown) {
			return 0
		}
		return 1
	})).Children(func() {
		b := IconButton(IconButtonProps{
			Key:     "review-discard-" + p,
			Icon:    iconRotateCcw,
			Label:   locale.T("gitDiscardFileChanges"),
			Tooltip: tip,
			Variant: ButtonGhost,
			Size:    ControlXS,
			Disabled: func() bool {
				if s != nil {
					gitPaneAreaSignal(s, "changes").Get()
				}
				busy, _, _ := g.state()
				return busy || agentBusy
			},
			Loading: func() bool {
				if s != nil {
					gitPaneAreaSignal(s, "changes").Get()
				}
				_, pending, pendingShown := g.state()
				return pending == key && pendingShown
			},
			OnClick: func() {
				g.st.mu.Lock()
				g.st.confirmDiscardPath = p
				g.st.mu.Unlock()
				invalidateGitPaneAreaFor(g.ps, "changes")
			},
		})
		b.OnFocus(focusedSig.Set)
	})
}

// openReviewUncommitted 打开 Git Tab 的「全部」范围；path 非空时直接进入该文件的逐行暂存或冲突解决。
func openReviewUncommitted(s *chatState, path string) {
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}
	inspectorSelect(s, sidePaneGitID, false)
	diffPanelMu.Lock()
	dp.gitDetail = path
	diffPanelMu.Unlock()
	s.selectReviewScope(dp, "all")
}

type reviewHeaderMenuItem struct {
	key      string
	label    string
	tooltip  string
	checked  bool
	danger   bool
	disabled bool
	onClick  func()
}

type reviewHeaderTurnOption struct {
	label   string
	checked bool
	onClick func()
}

type reviewHeaderMenuData struct {
	viewItems  []reviewHeaderMenuItem
	turns      []reviewHeaderTurnOption
	stageItems []reviewHeaderMenuItem
	discardAll *reviewHeaderMenuItem
}

func buildReviewHeaderMenuData(s *chatState, dp *diffPanelState, tid string, data ThreadDiff, turnID, scope string) reviewHeaderMenuData {
	diffPanelMu.Lock()
	split, width := dp.preferSplit, dp.reviewWidth
	files := dp.snapshot.Files
	diffPanelMu.Unlock()

	out := reviewHeaderMenuData{
		viewItems: []reviewHeaderMenuItem{
			{
				key:      "split",
				label:    locale.T("gitReviewSideBySide"),
				checked:  split,
				disabled: width < reviewWideWidth,
				tooltip:  locale.T("gitReviewSideBySideTooltip", "width", int(reviewWideWidth)),
				onClick: func() {
					diffPanelMu.Lock()
					dp.preferSplit = !split
					diffPanelMu.Unlock()
					invalidateGitPaneArea(s, "pane")
				},
			},
			{
				key:      "expand-all",
				label:    locale.T("gitExpandAll"),
				disabled: len(files) == 0,
				onClick: func() {
					diffPanelMu.Lock()
					for _, file := range files {
						setReviewCardOpenLocked(dp, file.Path, true)
					}
					diffPanelMu.Unlock()
					invalidateGitPaneArea(s, "pane")
				},
			},
			{
				key:      "collapse-all",
				label:    locale.T("gitCollapseAll"),
				disabled: len(files) == 0,
				onClick: func() {
					diffPanelMu.Lock()
					for _, file := range files {
						setReviewCardOpenLocked(dp, file.Path, false)
					}
					diffPanelMu.Unlock()
					invalidateGitPaneArea(s, "pane")
				},
			},
		},
	}

	if scope == "turn" && len(data.Turns) > 1 {
		out.turns = append(out.turns, reviewHeaderTurnOption{
			label:   locale.T("gitLatestTurn"),
			checked: turnID == "",
			onClick: func() {
				inspectorFollowPause(s, "")
				s.loadDiff(tid, "")
			},
		})
		for i := len(data.Turns) - 1; i >= 0; i-- {
			t := data.Turns[i]
			targetTurn := t.TurnID
			out.turns = append(out.turns, reviewHeaderTurnOption{
				label:   locale.T("gitDiffTurnN", "n", t.Index+1),
				checked: turnID == targetTurn,
				onClick: func() {
					inspectorFollowPause(s, "")
					s.loadDiff(tid, targetTurn)
				},
			})
		}
	}

	g := reviewGitFor(s, scope)
	if g == nil {
		return out
	}
	g.ps.mu.Lock()
	groups := gitChangesGroups(g.ps.entries)
	g.ps.mu.Unlock()
	out.stageItems = []reviewHeaderMenuItem{
		{
			key:      "stage-all",
			label:    locale.T("gitStageAll"),
			disabled: g.busy || len(groups[2].entries) == 0,
			onClick: func() {
				gitChangesRun(g.ps, g.st, "group:2", func(ctx context.Context) error {
					return g.client.GitStageFiles(ctx, tid, gitChangesPaths(groups[2].entries))
				})
			},
		},
		{
			key:      "unstage-all",
			label:    locale.T("gitUnstageAll"),
			disabled: g.busy || len(groups[1].entries) == 0,
			onClick: func() {
				gitChangesRun(g.ps, g.st, "group:1", func(ctx context.Context) error {
					return g.client.GitUnstageFiles(ctx, tid, gitChangesPaths(groups[1].entries))
				})
			},
		},
	}
	out.discardAll = &reviewHeaderMenuItem{
		key:      "discard-all",
		label:    locale.T("gitDiscardAllDots"),
		danger:   true,
		disabled: g.busy || len(groups[2].entries) == 0 || gitPaneAgentBusy(s, tid),
		onClick: func() {
			g.st.mu.Lock()
			g.st.confirm = true
			g.st.mu.Unlock()
			invalidateGitPaneArea(s, "pane")
		},
	}
	return out
}

// renderReviewHeaderMenu 是独立差异面板标题栏「⋯」：并排显示、全部展开或收起、轮次与「未提交」的批量操作。
func renderReviewHeaderMenu(m *ui.Menu, s *chatState, dp *diffPanelState, tid string, data ThreadDiff, turnID string) {
	diffPanelMu.Lock()
	scope := reviewScope(dp.scope)
	diffPanelMu.Unlock()
	menuData := buildReviewHeaderMenuData(s, dp, tid, data, turnID, scope)
	for _, it := range menuData.viewItems {
		cur := it
		item := m.Item(cur.label).Checked(cur.checked).Disabled(cur.disabled)
		if cur.tooltip != "" {
			item = item.Tooltip(cur.tooltip)
		}
		item.OnClick(cur.onClick)
	}
	if len(menuData.turns) > 0 {
		m.Separator()
		m.Submenu(locale.T("gitTurns"), func(m *ui.Menu) {
			for _, opt := range menuData.turns {
				o := opt
				m.Item(o.label).Radio(o.checked).OnClick(o.onClick)
			}
		})
	}
	if len(menuData.stageItems) == 0 && menuData.discardAll == nil {
		return
	}
	m.Separator()
	for _, it := range menuData.stageItems {
		cur := it
		m.Item(cur.label).Disabled(cur.disabled).OnClick(cur.onClick)
	}
	if it := menuData.discardAll; it != nil {
		cur := it
		m.Item(cur.label).Danger().Disabled(cur.disabled).OnClick(cur.onClick)
	}
}
