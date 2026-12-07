package mcodeui

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// reviewDiffCacheLimit 覆盖改动列表一屏可见的卡片及前后缓冲。
const reviewDiffCacheLimit = 16
const reviewWideWidth float32 = 640

// 键含工作区和两端版本；不同轮次、作用域不能误用相同路径的正文。
type reviewDiffKey struct {
	workspace, threadID, scope, turnID, base, head, path, surface string
	prNumber                                                      int
}
type reviewContentEntry struct {
	loading bool
	err     string
	content *ReviewFileContent
}
type reviewDiffView struct {
	state   *editor.DiffState
	element ui.Element
	restore bool
	anchor  int
	side    editor.DiffSide
	offset  float64
}

func reviewFileReason(file ReviewFileContent) string {
	switch {
	case file.Binary:
		return locale.T("gitBinaryFile")
	case file.TooLarge:
		return locale.T("gitFileTooLarge")
	case file.Missing:
		return locale.T("gitFileVersionUnavailable")
	}
	return ""
}

func newReviewDiffView(file ReviewFileContent, language string) *reviewDiffView {
	if reviewFileReason(file) != "" {
		return nil
	}
	old, next := editor.NewBuffer(file.OldText), editor.NewBuffer(file.NewText)
	lang := editor.LanguageNamed(language)
	if lang == nil {
		lang = editor.LanguageFor(file.Path)
	}
	old.SetLanguage(lang)
	next.SetLanguage(lang)
	return &reviewDiffView{state: &editor.DiffState{Old: old, New: next, Layout: editor.DiffUnified, Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, Font: editor.Font{Size: codeFontSizePeek()}}}
}

// 布局切换保留同一全文状态，并用新侧行锚点恢复定位，不能沿用布局相关的像素距离。
func (v *reviewDiffView) layout(split bool, width float32) bool {
	layout := editor.DiffUnified
	if split && width >= reviewWideWidth {
		layout = editor.DiffSplit
	}
	d := v.state
	if d.Layout == layout {
		return false
	}
	y := d.ScrollY()
	bestTop := -1.0
	for _, side := range []editor.DiffSide{editor.DiffOld, editor.DiffNew} {
		buffer := d.Old
		if side == editor.DiffNew {
			buffer = d.New
		}
		lo, hi := 0, max(0, buffer.LineCount()-1)
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if d.LineTop(side, mid) <= y {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		top := d.LineTop(side, lo)
		if top <= y && top > bestTop {
			bestTop = top
			v.anchor, v.side = lo, side
		}
	}
	if bestTop < 0 {
		bestTop = 0
		v.anchor, v.side = 0, editor.DiffNew
	}
	v.offset, v.restore = y-bestTop, true
	d.Layout = layout
	d.SetScrollY(y)
	return true
}

// fit 为真时视图与内容等高、由外层列表滚动（改动卡片）；否则自己滚动并占满父容器（时间线）。
func renderReviewDiffView(key string, view *reviewDiffView, split bool, width float32, fit bool) ui.Element {
	c := ui.Current()
	hadEditor := view.element.Valid()
	scrollY := view.state.ScrollY()
	if view.restore {
		view.state.SetScrollY(view.state.LineTop(view.side, view.anchor) + view.offset)
		view.restore = false
	}
	changedLayout := view.layout(split, width)
	view.state.Font.Size = TypeCode
	view.state.FitContent = fit
	st := style.Width(style.Fill)
	if !fit {
		st = style.Of(st, style.Grow(1))
		st = style.Of(st, style.MinHeight(0))
	}
	mount := func() {
		view.element = editor.DiffView(view.state).Style(st)
		watchDiffStateAppearance(view.state, codeFontSize)
		if changedLayout {
			view.state.SetScrollY(scrollY)
		}
		if view.restore {
			view.element.Draw(func(_ *ui.Painter, _ ui.Rect) {
				if !view.restore {
					return
				}
				c.Post(func() {
					if !view.restore {
						return
					}
					view.state.SetScrollY(view.state.LineTop(view.side, view.anchor) + view.offset)
					view.restore = false
				})
			})
		}
	}
	return ui.Column().Key(key).Style(st).Children(func() {
		if !hadEditor {
			mount()
			return
		}
		// Dynamic 先构建新视图，再卸载旧编辑器；等待卸载后再挂载。
		ready := ui.NewSignal(false)
		ui.Show(ready, mount)
		c.Post(func() { ready.Set(true) })
	})
}

func reviewKey(s *chatState, threadID string, snapshot ReviewSnapshot, path string) reviewDiffKey {
	return reviewDiffKey{workspace: reviewWorkspace(s, threadID), threadID: threadID, scope: reviewScope(snapshot.Scope), turnID: snapshot.TurnID, base: snapshot.BaseRevision, head: snapshot.HeadRevision, path: path, prNumber: snapshot.Number}
}

// 异步评论固定来源会话，不能从当前选中的另一个会话推导工作区。
func reviewWorkspace(s *chatState, threadID string) string {
	s.mu.Lock()
	var projectID, main string
	for _, thread := range s.threads {
		if thread.ID == threadID {
			projectID = thread.ProjectID
			break
		}
	}
	for _, project := range s.projects {
		if projectID != "" && project.ID == projectID {
			main = project.Path
			break
		}
	}
	s.mu.Unlock()
	root := main
	if s.client != nil {
		if dir, ok := s.client.ThreadWorkDir(threadID); ok {
			root = dir
		}
	}
	return root + "\x00" + main
}

func touchReviewKey(order []reviewDiffKey, key reviewDiffKey) []reviewDiffKey {
	for i, k := range order {
		if k == key {
			order = append(order[:i], order[i+1:]...)
			break
		}
	}
	return append(order, key)
}

// 调用方持有 diffPanelMu。保留挂载中的正文和最近用过的未挂载正文。
func trimReviewCache[V any](dp *diffPanelState, store map[reviewDiffKey]V, order []reviewDiffKey) []reviewDiffKey {
	if dp == nil {
		return order
	}
	remaining := reviewDiffCacheLimit
	for i := len(order) - 1; i >= 0; i-- {
		key := order[i]
		if dp.mountedBodies[key] != 0 {
			continue
		}
		if remaining > 0 {
			remaining--
			continue
		}
		delete(store, key)
		order = append(order[:i], order[i+1:]...)
	}
	return order
}

func reviewViewFor(dp *diffPanelState, key reviewDiffKey, content ReviewFileContent, language string) *reviewDiffView {
	if dp == nil || reviewFileReason(content) != "" {
		return nil
	}
	diffPanelMu.Lock()
	defer diffPanelMu.Unlock()
	if dp.views == nil {
		dp.views = map[reviewDiffKey]*reviewDiffView{}
	}
	view := dp.views[key]
	if view == nil {
		view = newReviewDiffView(content, language)
		dp.views[key] = view
	}
	dp.viewOrder = touchReviewKey(dp.viewOrder, key)
	dp.viewOrder = trimReviewCache(dp, dp.views, dp.viewOrder)
	return view
}

// 正文只在文件选中或时间线片段实际展开后读取。后台不接触 editor 状态。
func reviewContentFor(s *chatState, dp *diffPanelState, key reviewDiffKey) reviewContentEntry {
	if dp == nil {
		return reviewContentEntry{}
	}
	diffPanelMu.Lock()
	if entry := dp.contents[key]; entry != nil {
		dp.contentOrder = touchReviewKey(dp.contentOrder, key)
		copy := *entry
		diffPanelMu.Unlock()
		return copy
	}
	if dp.contents == nil {
		dp.contents = map[reviewDiffKey]*reviewContentEntry{}
	}
	entry := &reviewContentEntry{loading: true}
	dp.contents[key] = entry
	dp.contentOrder = touchReviewKey(dp.contentOrder, key)
	dp.contentOrder = trimReviewCache(dp, dp.contents, dp.contentOrder)
	gen, number := dp.requestGen, dp.prNumber
	diffPanelMu.Unlock()
	client, ok := s.client.(reviewClient)
	if !ok {
		return reviewContentEntry{err: locale.T("gitFileVersionUnavailable")}
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snapshot, err := getReviewAt(ctx, client, key.threadID, key.scope, key.turnID, key.prNumber, key.head, key.path)
		result := reviewContentEntry{}
		switch {
		case err != nil:
			result.err = err.Error()
		case snapshot.Unavailable != "":
			result.err = snapshot.Unavailable
		case snapshot.HeadRevision != key.head || snapshot.BaseRevision != key.base:
			result.err = locale.T("gitChangesUpdatedRefresh")
		case snapshot.File == nil || snapshot.File.Path != key.path:
			result.err = locale.T("gitFileVersionUnavailable")
		default:
			content := *snapshot.File
			result.content = &content
		}
		diffPanelMu.Lock()
		if dp.requestGen == gen && dp.prNumber == number && dp.contents[key] == entry {
			*entry = result
		}
		diffPanelMu.Unlock()
		invalidateGitPaneArea(s, "pane")
	}()
	return reviewContentEntry{loading: true}
}

func reviewBusy(key string) {
	ui.Show(reduceMotion, func() {
		ui.Icon(IconFile()).Key(key).Style(style.Width(IconSM), style.Height(IconSM)).Label(locale.T("gitDiffLoadingLabel"))
	}, func() {
		LoadingIndicator(key, "", IconSM)
	})
}

func updateReviewPanelWidth(dp *diffPanelState, rawWidth float32) bool {
	if dp == nil {
		return false
	}
	w := float32(math.Round(float64(rawWidth)))
	diffPanelMu.Lock()
	changed := dp.reviewWidth != w
	if changed {
		dp.reviewWidth = w
	}
	diffPanelMu.Unlock()
	return changed
}

// reviewHost 区分改动内容渲染的宿主环境，避免弹窗内操作误触侧栏。
type reviewHost struct {
	dialog bool
}

func reviewUnavailableText(reason string) string {
	if diffPanelViewState(false, reason, 0) == "not-git" {
		return locale.T("gitNotGitRepo")
	}
	return reason
}

func renderReviewBody(s *chatState, dp *diffPanelState, host ui.Element, tid string, rh reviewHost) {
	if dp == nil {
		ui.Column().Key("review-body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
			renderDiffEmptyState()
		})
		return
	}
	diffPanelMu.Lock()
	snapshot, loading, errMsg := dp.snapshot, dp.loading, dp.err
	turn, scope := dp.turnID, reviewScope(dp.scope)
	diffPanelMu.Unlock()
	var g *reviewGit
	if !rh.dialog {
		g = reviewGitFor(s, scope)
	}
	ui.Column().Key("review-body").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill)).Children(func() {
		switch {
		case tid == "":
			renderDiffEmptyState()
		case errMsg != "":
			renderDiffStatusState("review-error", IconOctagonAlert(), errMsg, "", func() { s.loadDiff(tid, turn) })
		case snapshot.Unavailable != "":
			renderDiffStatusState("review-unavailable", iconFileSearch, reviewUnavailableText(snapshot.Unavailable), "", nil)
		case len(snapshot.Files) == 0:
			if !loading {
				renderDiffEmptyState()
			}
		default:
			renderReviewCards(s, dp, host, tid, snapshot, g, rh)
		}
	})
}

func renderReviewPanel(s *chatState, dp *diffPanelState) {
	renderReviewPanelWithHeader(s, dp, true)
}

func renderReviewPanelBody(s *chatState, dp *diffPanelState) {
	renderReviewPanelWithHeader(s, dp, false)
}

func renderReviewPanelWithHeader(s *chatState, dp *diffPanelState, showHeader bool) {
	if dp == nil {
		return
	}
	c := ui.Current()
	bindGitPaneUIContext(s, c)
	type reviewPanelMeta struct {
		tid     string
		scope   string
		detail  string
		hasGit  bool
		ps      *gitPaneState
		turn    string
		loading bool
	}
	metaSig := ui.NewSignal(reviewPanelMeta{})
	syncPanel := func() {
		s.mu.Lock()
		tid := s.selectedThreadID
		s.mu.Unlock()
		diffPanelMu.Lock()
		needLoad := dp.threadID != tid || dp.requestGen == 0
		diffPanelMu.Unlock()
		if needLoad {
			s.loadDiff(tid, "")
		}
		diffPanelMu.Lock()
		loading := dp.loading
		turn, scope, detail := dp.turnID, reviewScope(dp.scope), dp.gitDetail
		diffPanelMu.Unlock()
		g := reviewGitFor(s, scope)
		if g != nil {
			reviewGitSyncPaths(s, dp, g, tid, loading)
		}
		var ps *gitPaneState
		if g != nil {
			ps = g.ps
		}
		metaSig.Set(reviewPanelMeta{
			tid:     tid,
			scope:   scope,
			detail:  detail,
			hasGit:  g != nil,
			ps:      ps,
			turn:    turn,
			loading: loading,
		})
	}
	paneSig := gitPaneAreaSignal(s, "pane")
	ui.Watch(paneSig.Get, func(_, _ uint64) { syncPanel() })
	type bodyState struct {
		meta     reviewPanelMeta
		snapshot ReviewSnapshot
		err      string
		entries  []git.StatusEntry
	}
	body := ui.NewMemoFunc(func() bodyState {
		paneSig.Get()
		m := metaSig.Get()
		if m.hasGit && m.detail != "" && gitPaneDiffView != nil {
			// 评审列表的加载与刷新不重挂当前文件的编辑器。
			return bodyState{meta: reviewPanelMeta{tid: m.tid, detail: m.detail, hasGit: true, ps: m.ps}}
		}
		diffPanelMu.Lock()
		state := bodyState{meta: m, snapshot: dp.snapshot, err: dp.err}
		diffPanelMu.Unlock()
		if m.hasGit && m.detail == "" {
			state.entries = gitPaneSnapshotSignal(m.ps).Get().entries
		}
		return state
	}, func(a, b bodyState) bool { return reflect.DeepEqual(a, b) })

	panel := ui.Column().Key("review-panel").Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background))
	panel.Draw(func(_ *ui.Painter, r ui.Rect) {
		if updateReviewPanelWidth(dp, r.W) {
			c.Post(func() { invalidateGitPaneArea(s, "pane") })
		}
	})
	panel.Children(func() {
		if showHeader {
			ui.Dynamic(func() {
				m := metaSig.Get()
				renderDiffHeader(s, dp, m.tid, m.turn, reviewTurns(s), m.loading)
			})
		}
		ui.DynamicOn(func() string {
			m := metaSig.Get()
			if m.scope == "pr" {
				return m.tid
			}
			return ""
		}, func(tid string) {
			if tid != "" {
				renderReviewPRAction(s, dp, tid)
			}
		})
		ui.Dynamic(func() {
			m := body.Get().meta
			ui.Untrack(func() struct{} {
				if m.hasGit && m.ps != nil {
					ui.Column().Key("review-git-banners").Style(style.Width(style.Fill), style.NoShrink(true), style.Padding(0, Space3), style.Gap(Space2)).Children(func() {
						renderGitPaneOpBanner(s, m.ps)
						renderGitPaneFailure(m.ps)
					})
					if m.detail != "" && gitPaneDiffView != nil {
						gitPaneDiffView(s, m.tid, m.ps, m.detail, false, func() {
							diffPanelMu.Lock()
							dp.gitDetail = ""
							diffPanelMu.Unlock()
							s.loadDiff(m.tid, "")
						})
						renderGitPaneUndo(m.ps)
						renderGitPaneForceConfirm(m.ps)
						return struct{}{}
					}
				}
				renderReviewBody(s, dp, panel, m.tid, reviewHost{})
				if m.hasGit && m.ps != nil {
					renderGitPaneUndo(m.ps)
					renderGitPaneForceConfirm(m.ps)
				}
				return struct{}{}
			})
		})
		ui.Dynamic(func() {
			m := metaSig.Get()
			if m.hasGit && m.ps != nil && m.detail == "" {
				renderGitCommitComposer(s, m.tid, m.ps, panel)
			}
		})
	})
}

func renderReviewFile(s *chatState, dp *diffPanelState, tid string, snapshot ReviewSnapshot, file ReviewFile, split bool, width float32, surface ...string) {
	card := len(surface) == 0
	note := func(key string, icon *ui.SVG, text string, retry func()) {
		if card {
			reviewCardNote(key, text, retry)
			return
		}
		renderDiffStatusState(key, icon, text, "", retry)
	}
	metadata := ReviewFileContent{Binary: file.Binary, TooLarge: file.TooLarge, Missing: file.Missing}
	if reason := reviewFileReason(metadata); reason != "" {
		note("review-file-unavailable", IconFile(), reason, nil)
		return
	}
	if dp == nil {
		note("review-file-unavailable", IconFile(), locale.T("gitFileVersionUnavailable"), nil)
		return
	}
	key := reviewKey(s, tid, snapshot, file.Path)
	entry := reviewContentFor(s, dp, key)
	if entry.loading {
		if card {
			reviewCardLoading("review-file-loading-" + file.Path)
			return
		}
		reviewBusy("review-file-loading")
		return
	}
	if entry.err != "" {
		note("review-content-error", IconOctagonAlert(), entry.err, func() { s.loadDiff(tid, snapshot.TurnID) })
		return
	}
	if entry.content == nil {
		return
	}
	if reason := reviewFileReason(*entry.content); reason != "" {
		note("review-content-unavailable", IconFile(), reason, nil)
		return
	}
	if !card {
		key.surface = surface[0]
	}
	view := reviewViewFor(dp, key, *entry.content, file.Language)
	configureReviewHunkActions(s, dp, tid, snapshot, file, *entry.content, view)
	configureReviewComments(s, dp, key, *entry.content, view)
	renderReviewDiffView(fmt.Sprintf("review-diff-%s-%s", key.head, key.path), view, split, width, card)
	watchChange(gitPaneAreaSignal(s, "pane").Get, func(_, _ uint64) {
		configureReviewComments(s, dp, key, *entry.content, view)
		view.state.Refresh()
	})
	ui.Dynamic(func() {
		gitPaneAreaSignal(s, "pane").Get()
		renderReviewOrphanComments(s, dp, key, *entry.content)
	})
}
