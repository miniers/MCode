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

// reviewCardNote 是卡片正文里一行灰字说明（二进制、过大、读取失败等），可带重试。
func reviewCardNote(key, text string, retry func()) {
	ui.Row().Key(key).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space4), Gap: Space2, Align: style.Center}).Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(text).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		if retry != nil {
			Button(ButtonOpts{Key: key + "-retry", Text: locale.T("commonRetry"), Variant: ButtonGhost, Size: ControlSM, OnClick: retry})
		}
	})
}

// reviewCardLoading 是卡片正文读取中的一行：小号加载指示加灰字，与 reviewCardNote 同一行高。
func reviewCardLoading(key string) {
	ui.Row().Key(key).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3, Space4), Gap: Space2, Align: style.Center}).Children(func() {
		LoadingIndicator(key+"-spinner", "", IconSM)
		ui.Text(locale.T("gitLoading")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
	})
}

type reviewCardsController struct {
	renderRow func(relRow int)
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// prepareReviewCards 准备审阅文件卡片列表的按行渲染与快捷键/滚动状态；可在独立列表或统一时间轴列表中按偏移量调用。
func prepareReviewCards(s *chatState, dp *diffPanelState, host ui.Element, tid string, snapshot ReviewSnapshot, g *reviewGit, rh reviewHost, list *ui.ListState, rowOffset int, railWidth float32) reviewCardsController {
	files := snapshot.Files
	base := reviewKey(s, tid, snapshot, "")
	scope := reviewScope(snapshot.Scope)
	diffPanelMu.Lock()
	selected, scrolled, split, width := dp.selectedPath, dp.scrolledPath, dp.preferSplit, dp.reviewWidth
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
	// 跟随、时间线或恢复的选中文件：滚到它的文件头并展开。
	if selected != scrolled {
		dp.scrolledPath = selected
		for i, file := range files {
			if file.Path == selected {
				setReviewCardOpenLocked(dp, file.Path, true)
				opens[i] = true
				list.ScrollTo(rowOffset+2*i, style.Start)
				break
			}
		}
	}
	// 上一帧可见行加前后预建的余量；正文还在加载时每张卡片很矮，一屏能放下很多张。
	first, last := list.Visible()
	visFirst := max(first, rowOffset)
	visLast := min(last, rowOffset+2*len(files)-1)
	if visLast < visFirst {
		dp.cacheLimit = 4
	} else {
		dp.cacheLimit = (visLast-visFirst)/2 + 4
	}
	diffPanelMu.Unlock()

	current := func() int {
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
		setReviewCardOpenLocked(dp, files[i].Path, !opens[i])
		dp.scrolledPath = files[i].Path
		diffPanelMu.Unlock()
		selectReviewFile(s, dp, tid, files[i].Path, rh)
	}
	toggleRead := func(i int) {
		key := base
		key.path = files[i].Path
		toggleReviewRead(dp, reviewReadKey(key, files[i]))
		diffPanelMu.Lock()
		// 标记已查看后收起并把文件头顶到最上，下一个文件紧接着出现；取消已查看不自动展开。
		if !reads[i] {
			setReviewCardOpenLocked(dp, files[i].Path, false)
		}
		diffPanelMu.Unlock()
		rememberReviewPreference(s, dp, tid)
		if !reads[i] {
			list.ScrollTo(rowOffset+2*i, style.Start)
		}
		s.invalidate()
	}
	for _, key := range []ui.Key{ui.KeyJ, ui.KeyBracketRight} {
		if host.Shortcut(0, key) {
			focus(current() + 1)
		}
	}
	for _, key := range []ui.Key{ui.KeyK, ui.KeyBracketLeft} {
		if host.Shortcut(0, key) {
			focus(current() - 1)
		}
	}
	if host.Shortcut(0, ui.KeyV) {
		toggleRead(current())
	}
	commitSelected := list.Selected != nil && *list.Selected >= rowOffset+2*len(files) && list.Focused()
	if !commitSelected && host.Shortcut(0, ui.KeyEnter) {
		toggleCard(current())
	}
	if g != nil && host.Shortcut(0, ui.KeySpace) {
		g.toggleStage(s, files[current()].Path)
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
				motionUnfoldBody("review-card-body-"+file.Path, opens[i], func() {
					renderReviewFile(s, dp, tid, snapshot, file, split, max(0, width-railWidth))
				})
			}
			if railWidth > 0 {
				ui.Row().Key("git-all-file-body-row-" + file.Path).Style(ui.Style{Width: style.Fill, Align: style.Stretch, Background: ThemeWindowBg()}).Children(func() {
					renderGitTimelineRailLine(railWidth)
					ui.Column().Key("git-all-file-body-content-" + file.Path).Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Children(renderBody)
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
	ctrl := prepareReviewCards(s, dp, host, tid, snapshot, g, rh, &dp.rowsList, 0, 0)
	dp.rowsList.Key = func(i int) any { return reviewRowKey{files[i/2].Path, i%2 == 1} }
	dp.rowsList.Header = func(i int) bool { return i%2 == 0 }
	// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep dp.rowsList in a *ui.Signal and pass it
	ui.List(&dp.rowsList, 2*len(files), ctrl.renderRow).Key("review-files").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
}

// renderReviewCardHead 渲染吸顶文件头：暂存勾选、开合箭头、状态、本线程圆点、文件名与目录、增删行数、悬停操作与已查看。
func renderReviewCardHead(s *chatState, dp *diffPanelState, tid string, file ReviewFile, open, read, threadTouched, selected bool, railWidth float32, g *reviewGit, rh reviewHost, onToggle, onRead func()) {
	// 吸顶时下方正文会滚过，底色必须不透明。
	bg := ThemeWindowBg()
	if rh.dialog {
		bg = ThemeSurface()
	}
	head := ui.Row().Key("review-card-head-" + file.Path).Label(file.Path).Style(ui.Style{Width: style.Fill, Height: style.Px(reviewCardHeadHeight), Align: style.Center}).Focusable().OnClick(onToggle)
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	hovered := head.Hovered()
	switch {
	case selected:
		bg = bg.Mix(ThemeAccent(), 0.08)
	case hovered:
		bg = bg.Mix(ThemePrimaryText(), 0.04)
	}
	// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	head.Background(bg)
	menu := func(m *ui.Menu) { reviewFileMenu(m, s, dp, tid, file, g, rh) }
	head.ContextMenu(menu)
	renderContent := func() {
		if g != nil {
			g.renderStageBox(s, file.Path)
		}
		target := float32(0)
		if open {
			target = 1
		}
		if reduceMotion() {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			head.Jump("open", target)
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		turn := head.AnimateTo("open", target, ui.Animation{Duration: animateDuration(motionFast), Ease: motionEaseStandard})
		label := ui.Row().Key("review-file-" + file.Path).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Px(reviewCardHeadHeight), Padding: style.Pad(0, Space1), Gap: Space2, Justify: style.Start, Align: style.Center})
		label.Children(func() {
			// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
			ui.Icon(IconChevronRight()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeTertiaryText(), NoShrink: true}).Rotate(90 * turn)
			letter, color := gitStatusPresentation(reviewStatusCode(file.Status))
			ui.Text(letter).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), FontWeight: 600, TextColor: color, Width: style.Px(Space3), NoShrink: true})
			if threadTouched {
				ui.Box().Key("review-thread-dot-" + file.Path).Label(locale.T("gitReviewChatChangeAria", "path", file.Path)).Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true})
			}
			name := path.Base(file.Path)
			nameColor := ThemePrimaryText()
			if read {
				nameColor = ThemeTertiaryText()
			}
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(name).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: nameColor, MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
			if dir := path.Dir(file.Path); dir != "." {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(dir).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, MinWidth: style.Px(0)}).TruncateStart().Shrink(1)
			}
		})
		if file.Additions > 0 {
			ui.Text("+" + strconv.Itoa(file.Additions)).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess(), NoShrink: true})
		}
		if file.Deletions > 0 {
			ui.Text("−" + strconv.Itoa(file.Deletions)).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), NoShrink: true})
		}
		if g != nil {
			g.renderFileAction(s, dp, file.Path, hovered)
		}
		more := IconButton(IconButtonProps{Key: "review-file-more-" + file.Path, Icon: IconMoreHorizontal(), Label: locale.T("gitMoreOps"), Variant: ButtonGhost, Size: ControlXS}).Menu(menu)
		if !hovered && !more.Focused() {
			// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			more.Opacity(0)
		}
		renderReviewReadButton(file.Path, read, hovered, onRead)
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if railWidth > 0 {
		// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		head.Gap(0).Children(func() {
			renderGitTimelineRailLine(railWidth)
			ui.Row().Key("review-card-head-content-" + file.Path).Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Px(reviewCardHeadHeight), Padding: style.Pad(0, Space2, 0, Space1), Gap: Space1, Align: style.Center, Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).Children(renderContent)
		})
		return
	}
	// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	head.Padding(0, Space2, 0, Space1).Gap(Space1).BorderWidth(0, 0, Hairline, 0).BorderColor(ThemeBorder()).Children(renderContent)
}

// renderReviewReadButton 是文件头末尾的「已查看」：未查看时只在悬停出现，已查看时常驻对勾。
func renderReviewReadButton(filePath string, read, hovered bool, onClick func()) {
	label := locale.T("gitReviewMarkViewed")
	if read {
		label = locale.T("gitReviewMarkUnviewed")
	}
	button := ui.ButtonBase().Key("review-read-" + filePath).Label(label).Tooltip(label).Style(ui.Style{Width: style.Px(ControlXS), Height: style.Px(ControlXS), Radius: RadiusSM, Justify: style.Center, Align: style.Center})
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(button, "button-press-scale", button.Pressed())
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	button.Scale(scale, scale)
	target := float32(0)
	if read {
		target = 1
	}
	if reduceMotion() {
		// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
		button.Jump("read", target)
	}
	// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
	amount := button.AnimateTo("read", target, ui.Animation{Duration: animateDuration(motionFast), Ease: motionEaseStandard})
	if !read && !hovered && !button.Focused() {
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		button.Opacity(0)
	}
	button.OnClick(func() {
		onClick()
	})
	button.Children(func() {
		icon := IconEye()
		if read {
			icon = IconCheck()
		}
		ui.Icon(icon).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText().Mix(ThemeAccent(), amount)})
	})
}

// reviewFileMenu 是文件头「⋯」与右键菜单：「未提交」范围复用 Git 文件菜单，其余范围只给通用项。
func reviewFileMenu(m *ui.Menu, s *chatState, dp *diffPanelState, tid string, file ReviewFile, g *reviewGit, rh reviewHost) {
	c := ui.Current()
	if g != nil {
		entry, ok := g.entries[file.Path]
		if !ok {
			entry = git.StatusEntry{Path: file.Path}
		}
		gitFileMenu(m, s, tid, g.ps, entry, func() {
			diffPanelMu.Lock()
			dp.gitDetail = file.Path
			diffPanelMu.Unlock()
			s.invalidate()
		})
		return
	}
	deleted := reviewStatusCode(file.Status) == 'D'
	if !rh.dialog {
		if m.Item(locale.T("gitOpenInEditor")).Disabled(deleted).Chosen() {
			s.openFileManagerFileExternal(tid, file.Path)
		}
		if m.Item(locale.T("gitRevealInFiles")).Disabled(deleted).Chosen() {
			inspectorSelect(s, sidePaneFileID, false)
			dir := path.Dir(file.Path)
			if dir == "." {
				dir = ""
			}
			s.fileTreeRevealDir(tid, dir)
			s.fileTreeSelect(file.Path, 0)
		}
	}
	if m.Item(locale.T("gitCopyPath")).Chosen() {
		c.WriteClipboard(file.Path)
	}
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
func (g *reviewGit) staged(p string) (all, partial bool) {
	e, ok := g.entries[p]
	if !ok || e.Index == 0 || e.Index == ' ' || e.Index == '?' {
		return false, false
	}
	if e.Worktree != 0 && e.Worktree != ' ' {
		return false, true
	}
	return true, false
}

func (g *reviewGit) toggleStage(s *chatState, p string) {
	e, ok := g.entries[p]
	if !ok || gitEntryConflicted(e) || g.busy {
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
	e, ok := g.entries[p]
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !ok || gitEntryConflicted(e) {
		ui.Box().Style(ui.Style{Width: style.Px(ControlXS), Height: style.Px(ControlXS), NoShrink: true})
		return
	}
	all, partial := g.staged(p)
	label := locale.T("gitStage")
	if all {
		label = locale.T("gitUnstage")
	}
	box := ui.ButtonBase().Key("review-stage-" + p).Label(label).Tooltip(label).Style(ui.Style{Width: style.Px(ControlXS), Height: style.Px(ControlXS), Justify: style.Center, Align: style.Center, NoShrink: true}).Disabled(g.busy)
	box.OnClick(func() {
		g.toggleStage(s, p)
	})
	box.Children(func() {
		if g.pending == "stage:"+p && g.pendingShown {
			LoadingIndicator("review-stage-loading", "", IconSM, ThemePrimaryText())
			return
		}
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		mark := ui.Box().Key("mark").Style(ui.Style{Width: style.Px(Space4 - Space1), Height: style.Px(Space4 - Space1), Radius: RadiusXS, Justify: style.Center, Align: style.Center}).Transition(motionFeedback())
		if all || partial {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			mark.Background(ThemeAccent())
		} else {
			// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			mark.Border(1, ThemeTertiaryText())
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if box.Hovered() {
				// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				mark.Border(1, ThemeSecondaryText())
			}
		}
		mark.Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case all:
				ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(Space3), Height: style.Px(Space3), TextColor: ThemeOnAccent()})
			case partial:
				ui.Box().Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Hairline * 2), Radius: RadiusPill, Background: ThemeOnAccent()})
			}
		})
	})
}

// renderFileAction 是文件头的悬停操作：冲突文件常驻「解决冲突」，其余文件悬停出现「撤销文件」。
func (g *reviewGit) renderFileAction(s *chatState, dp *diffPanelState, p string, hovered bool) {
	e, ok := g.entries[p]
	if !ok {
		return
	}
	if gitEntryConflicted(e) {
		Button(ButtonOpts{Key: "review-resolve-" + p, Text: locale.T("gitResolveConflicts"), Variant: ButtonSecondary, Size: ControlXS, OnClick: func() {
			diffPanelMu.Lock()
			dp.gitDetail = p
			diffPanelMu.Unlock()
			s.invalidate()
		}})
		return
	}
	agentBusy := gitPaneAgentBusy(s, g.ps.threadID)
	tip := locale.T("gitDiscardFileChanges")
	if agentBusy {
		tip = locale.T("gitAgentBusy")
	}
	key := "discard:" + p
	b := IconButton(IconButtonProps{Key: "review-discard-" + p, Icon: iconRotateCcw, Label: locale.T("gitDiscardFileChanges"), Tooltip: tip, Variant: ButtonGhost, Size: ControlXS, Disabled: g.busy || agentBusy, Loading: g.pending == key && g.pendingShown, OnClick: func() {
		g.st.mu.Lock()
		g.st.confirmDiscardPath = p
		g.st.mu.Unlock()
		s.invalidate()
	}})
	if !hovered && !b.Focused() && !(g.pending == key && g.pendingShown) {
		// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		b.Opacity(0)
	}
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
					s.invalidate()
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
					s.invalidate()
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
					s.invalidate()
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
			s.invalidate()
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
		item := m.Item(it.label).Checked(it.checked).Disabled(it.disabled)
		if it.tooltip != "" {
			item = item.Tooltip(it.tooltip)
		}
		if item.Chosen() {
			it.onClick()
		}
	}
	if len(menuData.turns) > 0 {
		m.Separator()
		m.Submenu(locale.T("gitTurns"), func(m *ui.Menu) {
			for _, opt := range menuData.turns {
				if m.Item(opt.label).Radio(opt.checked).Chosen() {
					opt.onClick()
				}
			}
		})
	}
	if len(menuData.stageItems) == 0 && menuData.discardAll == nil {
		return
	}
	m.Separator()
	for _, it := range menuData.stageItems {
		if m.Item(it.label).Disabled(it.disabled).Chosen() {
			it.onClick()
		}
	}
	if it := menuData.discardAll; it != nil {
		if m.Item(it.label).Danger().Disabled(it.disabled).Chosen() {
			it.onClick()
		}
	}
}
