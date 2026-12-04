package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitHistoryClient interface {
	GitLog(context.Context, string, git.LogOptions) ([]git.LogCommit, error)
	GitShowCommit(context.Context, string, string) (git.CommitDetail, error)
	GitCommitDiff(context.Context, string, string, string) ([]git.FileDiff, error)
	GitCreateBranchAt(context.Context, string, string, string, bool) error
	GitTagCreate(context.Context, string, string, string, string) error
	GitCherryPick(context.Context, string, string) error
	GitRevertCommit(context.Context, string, string) error
	GitReset(context.Context, string, string, string) error
}

// shortcut: 面板销毁时不清理，按会话数量级可忽略；若会话量很大再接到 dispose
var gitHistoryStates sync.Map // *gitPaneState → *gitHistoryState

var gitPaneBlameView func(c *ui.Context, s *chatState, threadID string, ps *gitPaneState, path string, onOpenCommit func(sha string))

const gitHistoryPageSize = 200

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type gitHistoryState struct {
	mu                                                        sync.Mutex
	opts                                                      git.LogOptions
	head, root                                                string
	ahead, behind                                             int
	upstream                                                  bool
	initialized, dirty, loading, showLoading, more, resetList bool
	seq                                                       uint64
	cancel                                                    context.CancelFunc
	commits                                                   []git.LogCommit
	graph                                                     []git.GraphRow
	mode, blamePath, returnMode                               string
	sha                                                       string
	detail                                                    git.CommitDetail
	detailDirty, detailLoading, detailIndicator               bool
	detailSeq                                                 uint64
	detailCancel                                              context.CancelFunc
	diffPath                                                  string
	diff                                                      []git.FileDiff
	diffLoading, diffIndicator, diffDirty                     bool
	diffSeq                                                   uint64
	diffCancel                                                context.CancelFunc
	searchOpen                                                bool
	search                                                    string
	searchSeq                                                 uint64
	debounce                                                  *time.Timer
	bodyExpanded                                              bool
	copiedUntil                                               time.Time
	clipboardMessage                                          *string
	dialog, dialogSHA, dialogName                             string
	writing, writeIndicator                                   bool
	writeSeq                                                  uint64
	// 以下状态只在 UI 线程访问；后台只交付不可变的数据快照。
	list      ui.ListState
	selected  int
	viewSeq   uint64
	diffViews []*editor.DiffState
}

func gitHistoryStateFor(ps *gitPaneState) *gitHistoryState {
	value, _ := gitHistoryStates.LoadOrStore(ps, &gitHistoryState{dirty: true, selected: -1})
	return value.(*gitHistoryState)
}

func gitHistoryInvalidate(ps *gitPaneState) {
	if ps.owner != nil {
		ps.owner.invalidate()
	}
}

func gitHistoryAlive(ps *gitPaneState) bool { ps.mu.Lock(); defer ps.mu.Unlock(); return !ps.disposed }

func gitHistoryContext(ps *gitPaneState) (context.Context, context.CancelFunc, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	if ps.disposed {
		return nil, nil, false
	}
	parent := ps.lifeCtx
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	return ctx, cancel, true
}

// 改变过滤条件时立即废弃旧请求，防抖期间也不能覆盖新条件。
func (h *gitHistoryState) resetLocked() {
	if h.cancel != nil {
		h.cancel()
		h.cancel = nil
	}
	h.seq++
	h.loading, h.showLoading, h.dirty, h.resetList = false, false, true, true
	h.commits, h.graph = nil, nil
	h.more = true
}

func (h *gitHistoryState) closeDetailLocked() {
	if h.detailCancel != nil {
		h.detailCancel()
		h.detailCancel = nil
	}
	if h.diffCancel != nil {
		h.diffCancel()
		h.diffCancel = nil
	}
	h.detailSeq++
	h.diffSeq++
	h.detailDirty, h.detailLoading, h.detailIndicator = false, false, false
	h.diffPath, h.diff, h.diffLoading, h.diffIndicator, h.diffDirty = "", nil, false, false, false
	h.detail = git.CommitDetail{}
	h.copiedUntil = time.Time{}
}

func gitHistorySelectSegment(ps *gitPaneState) {
	gitHistoryInvalidate(ps)
}

func openGitFileHistory(ps *gitPaneState, path string) {
	if ps == nil {
		return
	}
	h := gitHistoryStateFor(ps)
	h.mu.Lock()
	h.opts.Path = path
	h.closeDetailLocked()
	h.mode, h.returnMode = "", ""
	h.resetLocked()
	h.mu.Unlock()
	gitHistorySelectSegment(ps)
}

func openGitCommitDetail(ps *gitPaneState, sha string) {
	if ps == nil || sha == "" {
		return
	}
	h := gitHistoryStateFor(ps)
	h.mu.Lock()
	if h.mode == "blame" {
		h.returnMode = "blame"
	}
	h.closeDetailLocked()
	h.mode, h.sha = "commit", sha
	h.detailDirty, h.bodyExpanded = true, false
	h.mu.Unlock()
	gitHistorySelectSegment(ps)
}

func openGitBlame(ps *gitPaneState, path string) {
	if ps == nil {
		return
	}
	h := gitHistoryStateFor(ps)
	h.mu.Lock()
	h.closeDetailLocked()
	h.mode, h.blamePath, h.returnMode = "blame", path, ""
	h.mu.Unlock()
	gitHistorySelectSegment(ps)
}

func (h *gitHistoryState) load(ps *gitPaneState, client gitHistoryClient, reset bool) {
	ctx, cancel, alive := gitHistoryContext(ps)
	if !alive {
		return
	}
	h.mu.Lock()
	if reset {
		h.resetLocked()
	}
	if h.loading || (!h.dirty && !h.more) {
		h.mu.Unlock()
		cancel()
		return
	}
	opts := h.opts
	opts.Limit, opts.Skip = gitHistoryPageSize, len(h.commits)
	if h.dirty {
		opts.Skip = 0
	}
	h.seq++
	seq := h.seq
	h.cancel, h.loading, h.showLoading, h.dirty = cancel, true, false, false
	h.initialized = true
	h.mu.Unlock()
	go func() {
		timer := time.AfterFunc(150*time.Millisecond, func() {
			h.mu.Lock()
			if h.seq == seq && h.loading && ctx.Err() == nil {
				h.showLoading = true
			}
			h.mu.Unlock()
			gitHistoryInvalidate(ps)
		})
		commits, err := client.GitLog(ctx, ps.threadID, opts)
		if err == nil {
			err = ctx.Err()
		}
		cancel()
		timer.Stop()
		alive := gitHistoryAlive(ps)
		h.mu.Lock()
		valid := h.seq == seq && alive
		if h.seq == seq {
			h.loading, h.showLoading, h.cancel = false, false, nil
		}
		if valid {
			if err == nil {
				if opts.Skip == 0 {
					h.commits = commits
				} else {
					h.commits = append(h.commits, commits...)
				}
				h.graph = git.ComputeGraph(h.commits, 6)
				h.more = len(commits) == gitHistoryPageSize
			} else {
				h.more = false
				h.dirty = errors.Is(err, context.Canceled)
			}
		}
		h.mu.Unlock()
		if valid && err != nil && !errors.Is(err, context.Canceled) {
			ps.fail(err)
		}
		if valid {
			gitHistoryInvalidate(ps)
		}
	}()
}

func (h *gitHistoryState) loadDetail(ps *gitPaneState, client gitHistoryClient) {
	ctx, cancel, alive := gitHistoryContext(ps)
	if !alive {
		return
	}
	h.mu.Lock()
	if !h.detailDirty {
		h.mu.Unlock()
		cancel()
		return
	}
	h.detailDirty, h.detailLoading, h.detailIndicator = false, true, false
	h.detailSeq++
	seq, sha := h.detailSeq, h.sha
	h.detailCancel = cancel
	h.mu.Unlock()
	go func() {
		timer := time.AfterFunc(150*time.Millisecond, func() {
			h.mu.Lock()
			if h.detailSeq == seq && h.detailLoading && ctx.Err() == nil {
				h.detailIndicator = true
			}
			h.mu.Unlock()
			gitHistoryInvalidate(ps)
		})
		detail, err := client.GitShowCommit(ctx, ps.threadID, sha)
		if err == nil {
			err = ctx.Err()
		}
		cancel()
		timer.Stop()
		alive := gitHistoryAlive(ps)
		h.mu.Lock()
		valid := h.detailSeq == seq && alive
		if h.detailSeq == seq {
			h.detailLoading, h.detailIndicator, h.detailCancel = false, false, nil
		}
		if valid {
			if err == nil {
				h.detail = detail
			} else {
				h.detailDirty = errors.Is(err, context.Canceled)
			}
		}
		h.mu.Unlock()
		if valid && err != nil && !errors.Is(err, context.Canceled) {
			ps.fail(err)
		}
		if valid {
			gitHistoryInvalidate(ps)
		}
	}()
}

func (h *gitHistoryState) openDiff(ps *gitPaneState, client gitHistoryClient, path string) {
	ctx, cancel, alive := gitHistoryContext(ps)
	if !alive {
		return
	}
	h.mu.Lock()
	if h.diffCancel != nil {
		h.diffCancel()
	}
	h.diffSeq++
	seq, sha := h.diffSeq, h.sha
	h.diffPath, h.diff, h.diffLoading, h.diffIndicator, h.diffCancel, h.diffDirty = path, nil, true, false, cancel, false
	h.mu.Unlock()
	gitHistoryInvalidate(ps)
	go func() {
		timer := time.AfterFunc(150*time.Millisecond, func() {
			h.mu.Lock()
			if h.diffSeq == seq && h.diffLoading && ctx.Err() == nil {
				h.diffIndicator = true
			}
			h.mu.Unlock()
			gitHistoryInvalidate(ps)
		})
		files, err := client.GitCommitDiff(ctx, ps.threadID, sha, path)
		if err == nil {
			err = ctx.Err()
		}
		// 延迟补丁在后台展开；editor 状态只在 UI 线程创建。
		for i := range files {
			if err == nil && files[i].IsDeferred {
				files[i], err = git.ExpandDeferred(files[i])
			}
		}
		cancel()
		timer.Stop()
		alive := gitHistoryAlive(ps)
		h.mu.Lock()
		valid := h.diffSeq == seq && alive
		if h.diffSeq == seq {
			h.diffLoading, h.diffIndicator, h.diffCancel = false, false, nil
		}
		if valid {
			if err == nil {
				h.diff = files
			} else {
				h.diffDirty = errors.Is(err, context.Canceled)
			}
		}
		h.mu.Unlock()
		if valid && err != nil && !errors.Is(err, context.Canceled) {
			ps.fail(err)
		}
		if valid {
			gitHistoryInvalidate(ps)
		}
	}()
}

func (h *gitHistoryState) setSearch(ps *gitPaneState, value string, immediate bool) {
	h.mu.Lock()
	h.search, h.opts.Query = value, value
	h.searchSeq++
	seq := h.searchSeq
	if h.debounce != nil {
		h.debounce.Stop()
		h.debounce = nil
	}
	h.resetLocked()
	// 搜索防抖期间不发送请求，由定时器只设置 dirty 后交回 UI 线程。
	h.dirty = immediate
	if !immediate {
		h.debounce = time.AfterFunc(250*time.Millisecond, func() {
			h.mu.Lock()
			if h.searchSeq == seq {
				h.dirty, h.debounce = true, nil
			}
			h.mu.Unlock()
			gitHistoryInvalidate(ps)
		})
	}
	h.mu.Unlock()
	gitHistoryInvalidate(ps)
}

func gitHistoryRefs(refs []git.LogRef, branch string) ([]git.LogRef, int) {
	visible := make([]git.LogRef, 0, len(refs))
	for _, ref := range refs {
		if ref.Kind != "head" {
			visible = append(visible, ref)
		}
	}
	sort.SliceStable(visible, func(i, j int) bool { return visible[i].Name == branch && visible[j].Name != branch })
	extra := max(0, len(visible)-2)
	if len(visible) > 2 {
		visible = visible[:2]
	}
	return visible, extra
}

func gitHistoryTimeVisible(width float32) bool { return width >= 400 }

func syncGitHistoryState(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, pane ui.Element, fallbackH float32) (branch string, width, height float32, mode, sha, blamePath string) {
	c := ui.Current()
	h.mu.Lock()
	clipboardMessage := h.clipboardMessage
	h.clipboardMessage = nil
	h.mu.Unlock()
	if clipboardMessage != nil {
		c.WriteClipboard(*clipboardMessage)
		s.setToast(locale.T("commonCopied"))
	}
	ps.mu.Lock()
	head, root, branch := ps.state.Head, ps.state.WorkDir, ps.state.Branch
	ahead, behind, upstream := ps.state.Ahead, ps.state.Behind, ps.state.HasUpstream
	ps.mu.Unlock()
	h.mu.Lock()
	if h.head != head || h.root != root || h.ahead != ahead || h.behind != behind || h.upstream != upstream {
		h.head, h.root = head, root
		h.ahead, h.behind, h.upstream = ahead, behind, upstream
		h.resetLocked()
	}
	dirty, detailDirty, diffDirty, diffPath := h.dirty, h.detailDirty, h.diffDirty, h.diffPath
	h.mu.Unlock()
	if dirty {
		h.load(ps, client, false)
	}
	if detailDirty {
		h.loadDetail(ps, client)
	}
	if diffDirty && diffPath != "" {
		h.openDiff(ps, client, diffPath)
	}
	width, height = pane.Bounds().W, pane.Bounds().H
	if width <= 0 {
		width = inspectorSession(s).Width
		if width <= 0 {
			width, _ = c.Size()
		}
	}
	if height <= 0 {
		height = fallbackH
	}
	h.mu.Lock()
	mode, sha, blamePath = h.mode, h.sha, h.blamePath
	dialog := h.dialog
	searchOpen := h.searchOpen
	h.mu.Unlock()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if dialog == "" && c.Shortcut(ui.Cmd, ui.KeyF) {
		h.mu.Lock()
		h.searchOpen = true
		h.mode = ""
		h.mu.Unlock()
		mode = ""
	}
	if dialog == "" && (!searchOpen || mode == "blame" || (mode == "commit" && width < 640)) && mode != "" && c.Shortcut(0, ui.KeyEscape) {
		h.back(ps)
		h.mu.Lock()
		mode = h.mode
		h.mu.Unlock()
	}
	return branch, width, height, mode, sha, blamePath
}

func renderGitHistoryBlamePane(s *chatState, threadID string, ps *gitPaneState, h *gitHistoryState, blamePath string) {
	gitHistoryBackBar("git-history-blame-back", filepath.Base(blamePath), func() { h.back(ps) })
	if gitPaneBlameView != nil {
		gitPaneBlameView(s, threadID, ps, blamePath, func(sha string) { openGitCommitDetail(ps, sha) })
	} else {
		renderGitPaneEmpty(locale.T("gitNoCommits"), IconGitBranch())
	}
}

func renderGitHistoryNarrowCommitPane(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, sha string) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Column().Key("git-history-slide-" + sha).Style(ui.Style{Width: style.Fill, Height: style.Fill, MinHeight: style.Px(0)}).Transition(motionSidePanel(false)).Children(func() {
		h.mu.Lock()
		diffActive := h.diffPath != ""
		h.mu.Unlock()
		if !diffActive {
			gitHistoryBackBar("git-history-detail-back", "", func() { h.back(ps) })
		}
		renderGitHistoryDetail(s, ps, h, client)
	})
}

func renderGitPaneHistory(s *chatState, threadID string, ps *gitPaneState) {
	client, ok := s.client.(gitHistoryClient)
	if !ok {
		renderGitPaneEmpty(locale.T("gitNoCommits"), IconGitBranch())
		return
	}
	h := gitHistoryStateFor(ps)
	pane := ui.Column().Key("git-history").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0), MinHeight: style.Px(0)})
	branch, width, height, mode, sha, blamePath := syncGitHistoryState(s, ps, h, client, pane, 0)
	pane.Children(func() {
		if mode == "blame" {
			renderGitHistoryBlamePane(s, threadID, ps, h, blamePath)
			return
		}
		if mode == "commit" && width < 640 {
			renderGitHistoryNarrowCommitPane(s, ps, h, client, sha)
			return
		}
		renderGitHistoryFilters(ps, h)
		listPane := ui.Column().Key("git-history-list-pane").Style(ui.Style{Width: style.Fill, MinHeight: style.Px(0)})
		if mode == "commit" {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			listPane.Height(max(RowHeight, height*.45)).Shrink(0)
		} else {
			// TODO(mygo 1.0): .Grow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			listPane.Grow(1)
		}
		listPane.Children(func() { renderGitHistoryList(s, ps, h, client, width, branch) })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if mode == "commit" {
			ui.Column().Key("git-history-detail-pane").Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0), Borders: style.Pad(Hairline, 0, 0, 0), BorderColor: ThemeBorder()}).Children(func() { renderGitHistoryDetail(s, ps, h, client) })
		}
	})
	renderGitHistoryDialog(s, ps, h, client)
}

func gitHistoryBackBar(key string, title string, back func()) {
	ui.Row().Key(key + "-bar").Style(ui.Style{Width: style.Fill, Height: style.Px(diffHeaderHeight), Gap: Space2, Align: style.Center, Padding: style.Pad(0, Space3), NoShrink: true}).Children(func() {
		IconButton(IconButtonProps{Key: key, Icon: IconArrowLeft(), Label: locale.T("gitBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: back})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if title != "" {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
		}
	})
}

func (h *gitHistoryState) back(ps *gitPaneState) {
	h.mu.Lock()
	if h.diffPath != "" {
		h.diffPath = ""
		h.diffSeq++
		if h.diffCancel != nil {
			h.diffCancel()
		}
		h.diffLoading, h.diffIndicator, h.diffDirty = false, false, false
	} else {
		mode := h.returnMode
		h.closeDetailLocked()
		h.mode, h.returnMode = mode, ""
	}
	h.mu.Unlock()
	gitHistoryInvalidate(ps)
}

func handleGitHistorySearchShortcut(h *gitHistoryState) {
	c := ui.Current()
	if h == nil {
		return
	}
	h.mu.Lock()
	dialog := h.dialog
	h.mu.Unlock()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if dialog == "" && c.Shortcut(ui.Cmd, ui.KeyF) {
		h.mu.Lock()
		h.searchOpen = true
		h.mode = ""
		h.mu.Unlock()
	}
}

func gitHistoryCloseSearch(ps *gitPaneState, h *gitHistoryState) {
	h.mu.Lock()
	h.searchOpen = false
	h.mu.Unlock()
	h.setSearch(ps, "", true)
}

func renderGitHistorySearchField(ps *gitPaneState, h *gitHistoryState, search string, closeSearch func()) {
	// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	SearchField(TextFieldProps{
		Key:         "git-history-search",
		Value:       &search,
		Label:       locale.T("gitSearchCommits"),
		Placeholder: locale.T("gitSearchCommits"),
		Grow:        true,
		AutoFocus:   true,
		Size:        ControlMD,
		OnChange:    func(value string) { h.setSearch(ps, value, false) },
		OnKeyDown: func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				closeSearch()
				return true
			}
			return false
		},
	}).Style(ui.Style{MinWidth: style.Px(0)}).Shrink(1)
}

func renderGitHistorySearchButton(ps *gitPaneState, h *gitHistoryState) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	b := ui.ButtonBase().Key("git-history-search-button").
		Label(locale.T("gitSearchCommits")).
		Tooltip(locale.T("gitSearchCommitsShortcut", "shortcut", shortcutDisplay("⌘F"))).
		Style(ui.Style{Width: style.Px(ControlMD), Height: style.Px(ControlMD), Radius: RadiusSM, Justify: style.Center, Align: style.Center, NoShrink: true}).
		Transition(motionFeedback())
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		b.Background(ThemeHover())
	}
	b.Children(func() {
		ui.Icon(IconSearch()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
	})
	b.OnClick(func() { h.mu.Lock(); h.searchOpen = true; h.mu.Unlock(); gitHistoryInvalidate(ps) })
}

func renderGitHistoryScopeDropdown(ps *gitPaneState, h *gitHistoryState, all bool) {
	label := locale.T("gitCurrentBranch")
	if all {
		label = locale.T("gitAllBranches")
	}
	b := ui.ButtonBase().Key("git-history-scope").
		Label(label).
		Tooltip(locale.T("gitFilterCommitBranchScope")).
		Style(ui.Style{Height: style.Px(ControlMD), Padding: style.Pad(
			0, Space2), Radius: RadiusSM, Gap: Space1, Align: style.Center, NoShrink: true})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		b.Background(ThemeHover())
	}
	b.Children(func() {
		ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1})
		ui.Icon(IconChevronDown()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true})
	})
	b.Menu(func(m *ui.Menu) {
		for i, label := range []string{locale.T("gitCurrentBranch"), locale.T("gitAllBranches")} {
			if m.Item(label).Chosen() {
				h.mu.Lock()
				h.opts.All = i == 1
				h.resetLocked()
				h.mu.Unlock()
				gitHistoryInvalidate(ps)
			}
		}
	})
}

func renderGitHistoryFileChip(ps *gitPaneState, h *gitHistoryState, path string) {
	if path == "" {
		return
	}
	// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	chip := ui.ButtonBase().Key("git-history-file-chip").
		Label(locale.T("gitClearFileFilter")).
		Tooltip(path).
		Style(ui.Style{Height: style.Px(ControlSM), MaxWidth: style.Px(
			TasksSearchWidth), MinWidth: style.Px(

			0), Padding: style.Pad(

			0, Space2), Radius: RadiusPill, Background: ThemeHover(), Gap: Space1, Align: style.Center}).Shrink(1)

	chip.Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(filepath.Base(path)).Style(ui.Style{MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0), FontSize: uiFont(TypeCaption)}).Shrink(1)
		ui.Icon(IconX()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), NoShrink: true})
	})
	chip.OnClick(func() { h.mu.Lock(); h.opts.Path = ""; h.resetLocked(); h.mu.Unlock(); gitHistoryInvalidate(ps) })
}

func renderGitHistoryFilters(ps *gitPaneState, h *gitHistoryState) {
	c := ui.Current()
	h.mu.Lock()
	searchOpen, search, all, path, writeIndicator := h.searchOpen, h.search, h.opts.All, h.opts.Path, h.writeIndicator
	h.mu.Unlock()
	closeSearch := func() { gitHistoryCloseSearch(ps, h) }
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if searchOpen && c.Shortcut(0, ui.KeyEscape) {
		closeSearch()
		searchOpen = false
	}
	ui.Row().Key("git-history-filters").Style(ui.Style{Width: style.Fill, Height: style.Px(ControlLG), NoShrink: true, Padding: style.Pad(0, Space2), Gap: Space2, Align: style.Center}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if searchOpen {
			renderGitHistorySearchField(ps, h, search, closeSearch)
		} else {
			renderGitHistorySearchButton(ps, h)
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		}
		renderGitHistoryScopeDropdown(ps, h, all)
		renderGitHistoryFileChip(ps, h, path)
		if writeIndicator {
			LoadingIndicator("git-history-writing", "", IconSM)
		}
	})
}

func renderGitHistoryRow(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, branch string, width, graphWidth float32, commit git.LogCommit, graphRow git.GraphRow, selected, connectTop bool) {
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	row := ui.Row().Key("git-history-row-" + commit.SHA).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Align: style.Center, Gap: Space2, Padding: style.Pad(0, Space2, 0, 0)}).Transition(motionFeedback())
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	hovered := row.Hovered()
	background := ThemeWindowBg()
	if selected {
		background = ThemeSelected()
	} else if hovered {
		background = ThemeHover()
	}
	// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	row.Background(background)
	menu := gitHistoryMenu(s, ps, h, client, commit)
	row.ContextMenu(menu)
	row.Children(func() {
		renderGitGraphRow(graphRow, graphWidth, commit.Unpushed, background, connectTop)
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(commit.Subject).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		refs, extra := gitHistoryRefs(commit.Refs, branch)
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for n, ref := range refs {
			ui.Row().Key(fmt.Sprintf("git-history-ref-%s-%d", commit.SHA, n)).Style(ui.Style{Height: style.Px(ControlXS), MaxWidth: style.Px(TasksSearchWidth), MinWidth: style.Px(0), Padding: style.Pad(0, Space1), Gap: Space1, Align: style.Center, Radius: RadiusXS, Background: ThemeHover()}).Children(func() {
				colors := gitLaneColors()
				color := colors[0]
				if ref.Kind == "tag" {
					color = colors[2]
				} else if ref.Kind == "remote" {
					color = colors[1]
				}
				ui.Box().Style(ui.Style{Width: style.Px(Space2), Height: style.Px(Space2), Radius: RadiusPill, Background: color, NoShrink: true})
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(ref.Name).Style(ui.Style{FontSize: uiFont(TypeCaption), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if extra > 0 {
			ui.Textf("+%d", extra).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText()})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if gitHistoryTimeVisible(width) {
			timeText := ui.Text(formatRelativeTime(commit.AuthorTime)).Style(ui.Style{FontSize: uiFont(TypeCaption), Font: "monospace", TextColor: ThemeTertiaryText(), NoShrink: true})
			if hovered {
				timeText.Hidden(true)
			}
		}
		more := IconButton(IconButtonProps{Key: "git-history-more-" + commit.SHA, Icon: IconMoreHorizontal(), Label: locale.T("gitCommitActions"), Tooltip: locale.T("gitCommitActions"), Variant: ButtonGhost, Size: ControlXS}).Menu(menu)
		if !hovered {
			more.Hidden(true)
		}
	})
}

func renderGitHistoryList(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, width float32, branch string) {
	h.mu.Lock()
	commits, graph, loading, indicator, query, reset, more := h.commits, h.graph, h.loading, h.showLoading, h.opts.Query, h.resetList, h.more
	h.resetList = false
	h.mu.Unlock()
	if reset {
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		h.list = ui.ListState{}
		h.selected = -1
	}
	if len(commits) == 0 {
		if indicator {
			LoadingIndicator("git-history-loading", "", IconSM)
		} else if !loading {
			label := locale.T("gitNoCommits")
			if query != "" {
				label = locale.T("gitNoMatchingCommits")
			}
			renderGitPaneEmpty(label, IconGitBranch())
		}
		return
	}
	h.list.Selected = &h.selected
	applyQuietChosen(&h.list)
	h.list.Key = func(i int) any { return commits[i].SHA }
	h.list.Label = func(i int) string { return commits[i].Subject }
	if reduceMotion() {
		h.list.MoveAnimation = nil
	} else {
		h.list.MoveAnimation = &springGentle
	}
	graphWidth := gitGraphWidth(graph)
	// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep h.list in a *ui.Signal and pass it
	list := ui.List(&h.list, len(commits), func(i int) {
		renderGitHistoryRow(s, ps, h, client, branch, width, graphWidth, commits[i], graph[i], i == h.selected, false)
	}).Key("git-history-list").
		Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0)})
	// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
	if list.Submitted() && h.selected >= 0 && h.selected < len(commits) {
		openGitCommitDetail(ps, commits[h.selected].SHA)
	}
	_, last := h.list.Visible()
	if more && !loading && last >= len(commits)-20 {
		h.load(ps, client, false)
	}
	if indicator {
		LoadingIndicator("git-history-more", "", IconSM)
	}
}

// SetPatch 保留每个 hunk 的文件行号，并让 DiffView 原生处理只读、滚动和行内差异。
func newGitHistoryDiffView(file git.FileDiff) *editor.DiffState {
	patch := editor.FilePatch{OldName: file.OldPath, NewName: file.NewPath, Binary: file.Binary}
	for _, hunk := range file.Hunks {
		h := editor.PatchHunk{OldStart: hunk.OldStart, OldLines: hunk.OldLines, NewStart: hunk.NewStart, NewLines: hunk.NewLines}
		if parts := strings.SplitN(hunk.Header, "@@", 3); len(parts) == 3 {
			h.Section = strings.TrimSpace(parts[2])
		}
		for _, line := range hunk.Lines {
			h.Lines = append(h.Lines, string(line.Kind)+line.Text)
		}
		patch.Hunks = append(patch.Hunks, h)
	}
	view := &editor.DiffState{Layout: editor.DiffUnified, Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, Font: ui.Font{Size: uiFont(TypeCode)}}
	view.SetPatch(patch)
	language := editor.LanguageFor(diffRowFilePath(file))
	view.Old.SetLanguage(language)
	view.New.SetLanguage(language)
	return view
}

func renderGitHistoryDetail(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient) {
	c := ui.Current()
	h.mu.Lock()
	detail, loading, indicator, expanded, copied := h.detail, h.detailLoading, h.detailIndicator, h.bodyExpanded, time.Now().Before(h.copiedUntil)
	diffPath, files, diffLoading, diffIndicator, diffSeq := h.diffPath, h.diff, h.diffLoading, h.diffIndicator, h.diffSeq
	h.mu.Unlock()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if diffPath != "" {
		gitHistoryBackBar("git-history-diff-back", diffPath, func() { h.back(ps) })
		if diffLoading {
			if diffIndicator {
				LoadingIndicator("git-history-diff-loading", "", IconSM)
			}
			return
		}
		if h.viewSeq != diffSeq {
			h.viewSeq, h.diffViews = diffSeq, nil
			for _, file := range files {
				h.diffViews = append(h.diffViews, newGitHistoryDiffView(file))
			}
		}
		ui.Column().Key("git-history-diff-body").Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0)}).Children(func() {
			for i, file := range files {
				if file.Binary {
					renderGitPaneEmpty(locale.T("gitBinaryFile"), IconFile())
					continue
				}
				view := h.diffViews[i]
				view.Font.Size = uiFont(TypeCode)
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				editor.DiffView(c.Key(fmt.Sprintf("git-history-diff-%s-%d", detail.SHA+":"+diffPath, i)), view).FillWidth().Grow(1).MinHeight(0)
			}
		})
		return
	}
	if loading {
		if indicator {
			LoadingIndicator("git-history-detail-loading", "", IconSM)
		}
		return
	}
	if detail.SHA == "" {
		return
	}
	ui.ScrollView().Key("git-history-detail-scroll-" + detail.SHA).Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0)}).Children(func() {
		ui.Column().Key("git-history-detail-body-" + detail.SHA).Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3), Gap: Space2}).Children(func() {
			ui.Text(detail.Subject).Style(ui.Style{FontSize: uiFont(TypeTitle), TextColor: ThemePrimaryText()}).Selectable()
			body := strings.TrimSpace(strings.TrimPrefix(detail.Body, detail.Subject))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if body != "" {
				text := ui.Text(body).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()}).Selectable()
				if !expanded {
					// TODO(mygo 1.0): .MaxLines is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					text.MaxLines(6)
				}
				// 用完整正文的排版高度判断是否超出六行，不能用已截断的元素高度猜测。
				width := text.Bounds().W
				if width <= 0 {
					// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
					c.Invalidate()
				}
				_, fullHeight := cachedMeasureText(width, ui.Span{Text: body, Size: uiFont(TypeFootnote)})
				_, lineHeight := cachedMeasureText(0, ui.Span{Text: "字", Size: uiFont(TypeFootnote)})
				if expanded || strings.Count(body, "\n") >= 6 || (width > 0 && fullHeight > lineHeight*6+Hairline) {
					label := locale.T("gitExpand")
					if expanded {
						label = locale.T("gitCollapse")
					}
					Button(ButtonOpts{Key: "git-history-body-expand", Text: label, Variant: ButtonGhost, OnClick: func() { h.mu.Lock(); h.bodyExpanded = !h.bodyExpanded; h.mu.Unlock(); gitHistoryInvalidate(ps) }})
				}
			}
			ui.Row().Key("git-history-meta").Style(ui.Style{Width: style.Fill, Wrap: true, Gap: Space2, Align: style.Center}).Children(func() {
				initial, _ := utf8.DecodeRuneInString(detail.Author)
				if initial == utf8.RuneError || initial == 0 {
					initial = '?'
				}
				ui.Box().Style(ui.Style{Width: style.Px(ControlSM), Height: style.Px(ControlSM), Radius: RadiusPill, Background: ThemeHover(), Align: style.Center, Justify: style.Center}).Children(func() { ui.Text(strings.ToUpper(string(initial))).Style(ui.Style{FontSize: uiFont(TypeCaption)}) })
				ui.Text(detail.Author + " · " + detail.AuthorTime.Local().Format("2006-01-02 15:04") + " ·").Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
				CopyButton(CopyButtonProps{Key: "git-history-copy-sha", Label: locale.T("gitCopySHA"), Text: gitHistoryShortSHA(detail.SHA), Mode: CopyInline, Copied: copied, Value: func() string { return detail.SHA }, OnCopy: func() {
					h.mu.Lock()
					h.copiedUntil = time.Now().Add(3 * DurBase)
					h.mu.Unlock()
					time.AfterFunc(3*DurBase, func() { gitHistoryInvalidate(ps) })
					gitHistoryInvalidate(ps)
				}})
				for _, parent := range detail.Parents {
					Button(ButtonOpts{Key: "git-history-parent-" + parent, Text: gitHistoryShortSHA(parent), Variant: ButtonGhost, Size: ControlSM, OnClick: func() { openGitCommitDetail(ps, parent) }})
				}
			})
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, file := range detail.Files {
				// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
				row := ui.ButtonBase().Key("git-history-file-" + file.Path).Label(file.Path).Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Gap: Space2, Align: style.Center, Radius: RadiusSM}).Transition(motionFeedback())
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if row.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					row.Background(ThemeHover())
				}
				row.Children(func() {
					status := byte(' ')
					if file.Status != "" {
						status = file.Status[0]
					}
					letter, color := gitStatusPresentation(status)
					ui.Text(letter).Style(ui.Style{Width: style.Px(IconMD), FontSize: uiFont(TypeCaption), TextColor: color})
					// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					ui.Text(filepath.Base(file.Path)).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
					dir := filepath.Dir(file.Path)
					if dir != "." {
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Text(dir).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
					} else {
						ui.Spacer()
					}
					if !file.Binary {
						ui.Textf("+%d", file.Added).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess()})
						ui.Textf("−%d", file.Deleted).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger()})
					}
				})
				row.OnClick(func() { h.openDiff(ps, client, file.Path) })
			}
		})
	})
}

func gitHistoryShortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func gitHistoryMenu(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, commit git.LogCommit) func(*ui.Menu) {
	c := ui.Current()
	return func(m *ui.Menu) {
		if m.Item(locale.T("gitCopySHA")).Chosen() {
			c.WriteClipboard(commit.SHA)
			s.setToast(locale.T("commonCopied"))
		}
		if m.Item(locale.T("gitCopyMessage")).Chosen() {
			go func() {
				ctx, cancel, ok := gitHistoryContext(ps)
				if !ok {
					return
				}
				defer cancel()
				detail, err := client.GitShowCommit(ctx, ps.threadID, commit.SHA)
				if err != nil {
					ps.fail(err)
					return
				} // 后台只交付正文，剪贴板写入交回 UI 线程。
				h.mu.Lock()
				h.clipboardMessage = &detail.Body
				h.mu.Unlock()
				gitHistoryInvalidate(ps)
			}()
		}
		blocked, tip := gitHistoryWriteBlocked(s, ps, h, true)
		item := m.Item(locale.T("gitCheckoutDetached")).Disabled(blocked).Tooltip(tip)
		if item.Chosen() {
			h.openConfirm(ps, "checkout", commit.SHA)
		}
		for _, kind := range []string{"branch", "tag"} {
			label := locale.T("gitNewBranchFromCommitDots")
			if kind == "tag" {
				label = locale.T("gitCreateTagDots")
			}
			if m.Item(label).Disabled(gitHistoryBusy(ps, h)).Chosen() {
				h.mu.Lock()
				h.dialog, h.dialogSHA, h.dialogName = kind, commit.SHA, ""
				h.mu.Unlock()
				gitHistoryInvalidate(ps)
			}
		}
		if m.Item("cherry-pick").Disabled(blocked).Tooltip(tip).Chosen() {
			h.openConfirm(ps, "cherry-pick", commit.SHA)
		}
		if m.Item(locale.T("gitRevertMenu")).Disabled(blocked).Tooltip(tip).Chosen() {
			h.openConfirm(ps, "revert", commit.SHA)
		}
		if m.Item(locale.T("gitExplainCommitAI")).Chosen() {
			s.applyQuickReply("解释提交 " + commit.SHA + "：" + commit.Subject)
		}
		m.Submenu(locale.T("gitResetToHere"), func(sub *ui.Menu) {
			for _, option := range []struct{ label, mode string }{{locale.T("gitResetSoftOption"), "soft"}, {locale.T("gitResetMixedOption"), "mixed"}, {locale.T("gitResetHardOption"), "hard"}} {
				if sub.Item(option.label).Disabled(blocked).Tooltip(tip).Chosen() {
					h.resetTo(ps, client, commit.SHA, option.mode)
				}
			}
		}).Disabled(blocked).Tooltip(tip)
	}
}

func gitHistoryBusy(ps *gitPaneState, h *gitHistoryState) bool {
	ps.mu.Lock()
	busy := ps.syncing || ps.disposed
	ps.mu.Unlock()
	return busy || h.isWriting()
}

func (h *gitHistoryState) isWriting() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.writing }

func gitHistoryWriteBlocked(s *chatState, ps *gitPaneState, h *gitHistoryState, worktree bool) (bool, string) {
	if worktree && gitPaneAgentBusy(s, ps.threadID) {
		return true, locale.T("gitAgentBusy")
	}
	ps.mu.Lock()
	syncing, disposed := ps.syncing, ps.disposed
	ps.mu.Unlock()
	if syncing || h.isWriting() {
		return true, locale.T("gitOpInProgress")
	}
	return disposed, ""
}

func (h *gitHistoryState) write(ps *gitPaneState, client gitHistoryClient, worktree bool, toast string, op func(context.Context) error) {
	if blocked, _ := gitHistoryWriteBlocked(ps.owner, ps, h, worktree); blocked {
		return
	}
	ctx, cancel, alive := gitHistoryContext(ps)
	if !alive {
		return
	}
	// 与面板工具栏共用写操作槽，避免检出与同步同时修改仓库。
	ps.mu.Lock()
	if ps.syncing || ps.disposed {
		ps.mu.Unlock()
		cancel()
		return
	}
	ps.syncing, ps.cancel, ps.failure, ps.progress = true, cancel, nil, git.Progress{Percent: -1}
	ps.mu.Unlock()
	h.mu.Lock()
	h.writing, h.writeIndicator = true, false
	h.writeSeq++
	seq := h.writeSeq
	h.mu.Unlock()
	gitHistoryInvalidate(ps)
	go func() {
		timer := time.AfterFunc(150*time.Millisecond, func() {
			h.mu.Lock()
			if h.writing && h.writeSeq == seq {
				h.writeIndicator = true
			}
			h.mu.Unlock()
			gitHistoryInvalidate(ps)
		})
		err := op(ctx)
		timer.Stop()
		cancel()
		ps.mu.Lock()
		ps.syncing, ps.cancel = false, nil
		if err == nil {
			ps.failure = nil
		}
		disposed := ps.disposed
		ps.mu.Unlock()
		h.mu.Lock()
		h.writing, h.writeIndicator = false, false
		if err == nil {
			h.resetLocked()
		}
		h.mu.Unlock()
		if disposed {
			return
		}
		if err != nil {
			ps.fail(err)
		} else {
			ps.owner.setToast(toast)
			ps.owner.gitChanged(ps.threadID)
		}
		gitHistoryInvalidate(ps)
	}()
}

func (h *gitHistoryState) openConfirm(ps *gitPaneState, kind, sha string) {
	if blocked, _ := gitHistoryWriteBlocked(ps.owner, ps, h, true); blocked {
		return
	}
	h.mu.Lock()
	h.dialog, h.dialogSHA = kind, sha
	h.mu.Unlock()
	gitHistoryInvalidate(ps)
}

func (h *gitHistoryState) resetTo(ps *gitPaneState, _ gitHistoryClient, sha, mode string) {
	h.openConfirm(ps, mode, sha)
}

func renderGitHistoryDialog(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient) {
	h.mu.Lock()
	kind, sha, name := h.dialog, h.dialogSHA, h.dialogName
	h.mu.Unlock()
	if kind == "" {
		RenderConfirmDialog(ConfirmDialog{Key: "git-history-dialog", Open: false})
		return
	}
	close := func() { h.mu.Lock(); h.dialog = ""; h.mu.Unlock(); gitHistoryInvalidate(ps) }
	short := gitHistoryShortSHA(sha)
	var confirmTitle, confirmLabel, toast string
	var confirmTone ConfirmTone
	var op func(context.Context) error
	switch kind {
	case "hard":
		confirmTone = ConfirmDanger
		confirmTitle = locale.T("gitResetHardConfirmTitle", "sha", short)
		confirmLabel = locale.T("gitResetHardConfirmAction")
		toast = locale.T("gitResetDone")
		op = func(ctx context.Context) error { return client.GitReset(ctx, ps.threadID, sha, "hard") }
	case "soft":
		confirmTone = ConfirmSafe
		confirmTitle = locale.T("gitResetSoftConfirmTitle", "sha", short)
		confirmLabel = locale.T("gitResetAction")
		toast = locale.T("gitResetDone")
		op = func(ctx context.Context) error { return client.GitReset(ctx, ps.threadID, sha, "soft") }
	case "mixed":
		confirmTone = ConfirmDanger
		confirmTitle = locale.T("gitResetMixedConfirmTitle", "sha", short)
		confirmLabel = locale.T("gitResetAction")
		toast = locale.T("gitResetDone")
		op = func(ctx context.Context) error { return client.GitReset(ctx, ps.threadID, sha, "mixed") }
	case "checkout":
		confirmTone = ConfirmDanger
		confirmTitle = locale.T("gitCheckoutDetachedConfirmTitle", "sha", short)
		confirmLabel = locale.T("gitCheckoutAction")
		toast = locale.T("gitCheckedOutSHA", "sha", short)
		op = func(ctx context.Context) error { return s.client.GitCheckout(ctx, ps.threadID, sha) }
	case "cherry-pick":
		confirmTone = ConfirmSafe
		confirmTitle = locale.T("gitCherryPickConfirmTitle", "sha", short)
		confirmLabel = "cherry-pick"
		toast = locale.T("gitCherryPicked")
		op = func(ctx context.Context) error { return client.GitCherryPick(ctx, ps.threadID, sha) }
	case "revert":
		confirmTone = ConfirmDanger
		confirmTitle = locale.T("gitRevertConfirmTitle", "sha", short)
		confirmLabel = locale.T("gitRevertAction")
		toast = locale.T("gitReverted")
		op = func(ctx context.Context) error { return client.GitRevertCommit(ctx, ps.threadID, sha) }
	}
	if op != nil {
		disabled, tip := gitHistoryWriteBlocked(s, ps, h, true)
		RenderConfirmDialog(ConfirmDialog{
			Key:             "git-history-dialog",
			Open:            true,
			Tone:            confirmTone,
			Title:           confirmTitle,
			ConfirmLabel:    confirmLabel,
			CancelLabel:     locale.T("commonCancel"),
			CancelAutoFocus: true,
			ConfirmDisabled: disabled,
			ConfirmTooltip:  tip,
			OnConfirm: func() {
				close()
				h.write(ps, client, true, toast, op)
			},
			OnCancel: close,
		})
		return
	}
	open := true
	modalDragModal("git-history-dialog", &open, func() {
		title := locale.T("gitNewBranchFromCommitTitle")
		if kind == "tag" {
			title = locale.T("gitCreateTagTitle")
		}
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		ui.Column().Key("git-history-dialog-card").Style(ui.Style{Width: style.Px(KanbanDetailMinWidth), MaxWidth: style.Px(KanbanDetailMaxWidth), Padding: style.Pad(Space5), Gap: Space4, Radius: RadiusLG, Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder()}).Transition(motionDialog()).Children(func() {
			ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeTitle), TextColor: ThemePrimaryText()})
			TextField(TextFieldProps{Key: "git-history-name", Label: locale.T("gitName"), Value: &name, AutoFocus: true, FillWidth: true, OnChange: func(value string) { h.mu.Lock(); h.dialogName = value; h.mu.Unlock() }})
			ui.Row().Key("git-history-dialog-actions").Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space2}).Children(func() {
				Button(ButtonOpts{Key: "git-history-dialog-cancel", Text: locale.T("commonCancel"), Variant: ButtonSecondary, OnClick: close})
				disabled, tip := gitHistoryWriteBlocked(s, ps, h, false)
				if strings.TrimSpace(name) == "" {
					disabled = true
					tip = locale.T("gitEnterName")
				}
				Button(ButtonOpts{Key: "git-history-dialog-confirm", Text: locale.T("gitCreate"), Variant: ButtonPrimary, Disabled: disabled, OnClick: func() {
					close()
					toast := locale.T("gitBranchCreated", "name", strings.TrimSpace(name))
					if kind == "tag" {
						toast = locale.T("gitTagCreated", "name", strings.TrimSpace(name))
					}
					h.write(ps, client, false, toast, func(ctx context.Context) error {
						if kind == "branch" {
							return client.GitCreateBranchAt(ctx, ps.threadID, strings.TrimSpace(name), sha, false)
						}
						return client.GitTagCreate(ctx, ps.threadID, strings.TrimSpace(name), sha, "")
					})
				}}).Tooltip(tip)
			})
		})
	})
	if !open {
		close()
	}
}
