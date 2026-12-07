package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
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

var gitPaneBlameView func(s *chatState, threadID string, ps *gitPaneState, path string, onOpenCommit func(sha string))

const gitHistoryPageSize = 200

type gitHistoryState struct {
	mu                                                        sync.Mutex
	ps                                                        *gitPaneState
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
	selectedSHASig *ui.Signal[string]
	searchSig      *ui.Signal[string]
	dialogOpenSig  *ui.Signal[bool]
	dialogNameSig  *ui.Signal[string]
	viewSeq        uint64
	diffViews      []*editor.DiffState
}

func gitHistoryStateFor(ps *gitPaneState) *gitHistoryState {
	value, _ := gitHistoryStates.LoadOrStore(ps, &gitHistoryState{
		ps:             ps,
		dirty:          true,
		selectedSHASig: ui.NewSignal(""),
		searchSig:      ui.NewSignal(""),
		dialogOpenSig:  ui.NewSignal(false),
		dialogNameSig:  ui.NewSignal(""),
	})
	return value.(*gitHistoryState)
}

func gitHistoryInvalidate(ps *gitPaneState) {
	if ps.owner != nil {
		invalidateGitPaneAreaFor(ps, "history")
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
		if is := inspectorSession(s); is != nil {
			width = is.Width
		}
		if width <= 0 {
			width = c.Size().Peek().Width
		}
	}
	if height <= 0 {
		height = fallbackH
	}
	h.mu.Lock()
	mode, sha, blamePath = h.mode, h.sha, h.blamePath
	h.mu.Unlock()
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
	ui.Column().Key("git-history-slide-"+sha).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0), motionSidePanel(false)).Children(func() {
		ui.Show(func() bool {
			if s != nil {
				gitPaneAreaSignal(s, "history").Get()
			}
			h.mu.Lock()
			diffActive := h.diffPath != ""
			h.mu.Unlock()
			return !diffActive
		}, func() {
			gitHistoryBackBar("git-history-detail-back", "", func() { h.back(ps) })
		})
		renderGitHistoryDetail(s, ps, h, client)
	})
}

type gitHistoryViewKey struct {
	mode      string
	sha       string
	blamePath string
	narrow    bool
}

func renderGitPaneHistory(s *chatState, threadID string, ps *gitPaneState) {
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	if ps != nil {
		ps.mu.Lock()
		ps.uiContext = c
		ps.mu.Unlock()
	}
	client, ok := s.client.(gitHistoryClient)
	if !ok {
		renderGitPaneEmpty(locale.T("gitNoCommits"), IconGitBranch())
		return
	}
	h := gitHistoryStateFor(ps)
	pane := ui.Column().Key("git-history").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	widthSig := ui.NewSignal(float32(0))
	heightSig := ui.NewSignal(float32(0))
	branchSig := ui.NewSignal("")
	viewKeySig := ui.NewSignal(gitHistoryViewKey{})

	syncState := func() {
		branch, width, height, mode, sha, blamePath := syncGitHistoryState(s, ps, h, client, pane, heightSig.Peek())
		if width > 0 && widthSig.Peek() == 0 {
			widthSig.Set(width)
		}
		if height > 0 && heightSig.Peek() == 0 {
			heightSig.Set(height)
		}
		curW := widthSig.Peek()
		if curW <= 0 {
			curW = width
		}
		branchSig.Set(branch)
		viewKeySig.Set(gitHistoryViewKey{
			mode:      mode,
			sha:       sha,
			blamePath: blamePath,
			narrow:    mode == "commit" && curW < 640,
		})
	}

	ui.Watch(func() [2]uint64 {
		return [2]uint64{gitPaneAreaSignal(s, "history").Get(), gitPaneAreaSignal(s, "pane").Get()}
	}, func(_, _ [2]uint64) { syncState() })
	ui.Watch(widthSig.Get, func(_, _ float32) { syncState() })
	ui.Watch(heightSig.Get, func(_, _ float32) { syncState() })

	pane.Draw(func(_ *ui.Painter, r ui.Rect) {
		w, hh := float32(int(r.W)), float32(int(r.H))
		if w > 0 && w != widthSig.Peek() {
			c.Post(func() { widthSig.Set(w) })
		}
		if hh > 0 && hh != heightSig.Peek() {
			c.Post(func() { heightSig.Set(hh) })
		}
	})
	pane.Children(func() {
		ui.Shortcut(ui.Cmd, ui.KeyF, func() {
			h.mu.Lock()
			dialog := h.dialog
			if dialog == "" {
				h.searchOpen = true
				h.mode = ""
			}
			h.mu.Unlock()
			if dialog == "" {
				gitHistoryInvalidate(ps)
			}
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			w := widthSig.Peek()
			h.mu.Lock()
			dialog, searchOpen, mode := h.dialog, h.searchOpen, h.mode
			h.mu.Unlock()
			if dialog == "" && (!searchOpen || mode == "blame" || (mode == "commit" && w < 640)) && mode != "" {
				h.back(ps)
			}
		})
		type historyViewModeKey struct {
			kind      string
			blamePath string
			sha       string
		}
		ui.DynamicOn(func() historyViewModeKey {
			vk := viewKeySig.Get()
			if vk.mode == "blame" {
				return historyViewModeKey{kind: "blame", blamePath: vk.blamePath}
			}
			if vk.narrow {
				return historyViewModeKey{kind: "narrow", sha: vk.sha}
			}
			return historyViewModeKey{kind: "list"}
		}, func(mk historyViewModeKey) {
			if mk.kind == "blame" {
				renderGitHistoryBlamePane(s, threadID, ps, h, mk.blamePath)
				return
			}
			if mk.kind == "narrow" {
				renderGitHistoryNarrowCommitPane(s, ps, h, client, mk.sha)
				return
			}
			renderGitHistoryFilters(ps, h)
			listPane := ui.Column().Key("git-history-list-pane").Style(
				style.Width(style.Fill),
				style.Height(func() style.Length {
					if viewKeySig.Get().mode == "commit" {
						return style.Px(max(RowHeight, heightSig.Get()*.45))
					}
					return style.Auto
				}),
				style.Grow(func() float32 {
					if viewKeySig.Get().mode == "commit" {
						return 0
					}
					return 1
				}),
				style.MinHeight(0),
				style.When(func() bool { return viewKeySig.Get().mode == "commit" }, style.NoShrink(true)),
			)
			listPane.Children(func() {
				renderGitHistoryListWith(s, ps, h, client, func() float32 {
					if w := widthSig.Get(); w > 0 {
						return w
					}
					if is := inspectorSession(s); is != nil {
						return is.Width
					}
					return 0
				}, branchSig.Get)
			})
			ui.Show(func() bool { return viewKeySig.Get().mode == "commit" }, func() {
				ui.Column().Key("git-history-detail-pane").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).Children(func() {
					renderGitHistoryDetail(s, ps, h, client)
				})
			})
		})
		renderGitHistoryDialog(s, ps, h, client)
	})
}

func gitHistoryBackBar(key string, title string, back func()) {
	ui.Row().Key(key+"-bar").Style(style.Width(style.Fill), style.Height(diffHeaderHeight), style.Gap(Space2), style.Align(style.Center), style.Padding(0, Space3), style.NoShrink(true)).Children(func() {
		IconButton(IconButtonProps{Key: key, Icon: IconArrowLeft(), Label: locale.T("gitBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: back})
		if title != "" {
			ui.Text(title).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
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
	if h == nil {
		return
	}
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		h.mu.Lock()
		dialog := h.dialog
		if dialog == "" {
			h.searchOpen = true
			h.mode = ""
		}
		ps := h.ps
		h.mu.Unlock()
		if dialog == "" && ps != nil {
			gitHistoryInvalidate(ps)
		}
	})
}

func gitHistoryCloseSearch(ps *gitPaneState, h *gitHistoryState) {
	h.mu.Lock()
	h.searchOpen = false
	h.mu.Unlock()
	h.searchSig.Set("")
	h.setSearch(ps, "", true)
}

func renderGitHistorySearchField(ps *gitPaneState, h *gitHistoryState, search string, closeSearch func()) {
	if h.searchSig.Peek() != search {
		ui.Watch(func() string { return search }, func(v, _ string) {
			if h.searchSig.Peek() != v {
				h.searchSig.Set(v)
			}
		})
	}
	SearchField(TextFieldProps{
		Key:         "git-history-search",
		Value:       h.searchSig,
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
	}).Style(style.MinWidth(0))
}

func renderGitHistorySearchButton(ps *gitPaneState, h *gitHistoryState) {
	b := ui.ButtonBase().Key("git-history-search-button").
		Label(locale.T("gitSearchCommits")).
		Tooltip(locale.T("gitSearchCommitsShortcut", "shortcut", shortcutDisplay("⌘F"))).
		Style(
			style.Width(ControlMD),
			style.Height(ControlMD),
			style.Radius(RadiusSM),
			style.Justify(style.Center),
			style.Align(style.Center),
			style.NoShrink(true),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionFeedback(),
		)
	b.Children(func() {
		ui.Icon(IconSearch()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
	})
	b.OnClick(func() { h.mu.Lock(); h.searchOpen = true; h.mu.Unlock(); gitHistoryInvalidate(ps) })
}

func renderGitHistoryScopeDropdown(ps *gitPaneState, h *gitHistoryState, all bool) {
	allSig := ui.NewSignal(all)
	if ps != nil && ps.owner != nil {
		ui.Watch(func() uint64 { return gitPaneAreaSignal(ps.owner, "history").Get() }, func(_, _ uint64) {
			h.mu.Lock()
			a := h.opts.All
			h.mu.Unlock()
			allSig.Set(a)
		})
	}
	label := func() string {
		if allSig.Get() {
			return locale.T("gitAllBranches")
		}
		return locale.T("gitCurrentBranch")
	}
	b := ui.ButtonBase().Key("git-history-scope").
		Label(label).
		Tooltip(locale.T("gitFilterCommitBranchScope")).
		Style(
			style.Height(ControlMD),
			style.Padding(0, Space2),
			style.Radius(RadiusSM),
			style.Gap(Space1),
			style.Align(style.Center),
			style.NoShrink(true),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
		)
	b.Children(func() {
		ui.Text(label).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true))
		ui.Icon(IconChevronDown()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true))
	})
	b.Menu(func(m *ui.Menu) {
		for i, lbl := range []string{locale.T("gitCurrentBranch"), locale.T("gitAllBranches")} {
			idx := i
			m.Item(lbl).OnClick(func() {
				h.mu.Lock()
				h.opts.All = idx == 1
				h.resetLocked()
				h.mu.Unlock()
				gitHistoryInvalidate(ps)
			})
		}
	})
}

func renderGitHistoryFileChip(ps *gitPaneState, h *gitHistoryState, path string) {
	if path == "" {
		return
	}
	chip := ui.ButtonBase().Key("git-history-file-chip").
		Label(locale.T("gitClearFileFilter")).
		Tooltip(path).
		Style(
			style.Height(ControlSM),
			style.MaxWidth(TasksSearchWidth),
			style.MinWidth(0),
			style.Padding(0, Space2),
			style.Radius(RadiusPill),
			style.Background(style.Palette.Text.Alpha(0.08)),
			style.Gap(Space1),
			style.Align(style.Center),
		)

	chip.Children(func() {
		ui.Text(filepath.Base(path)).Style(style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.FontSize(uiFontBind(TypeCaption)))
		ui.Icon(IconX()).Style(style.Width(IconSM), style.Height(IconSM), style.NoShrink(true))
	})
	chip.OnClick(func() { h.mu.Lock(); h.opts.Path = ""; h.resetLocked(); h.mu.Unlock(); gitHistoryInvalidate(ps) })
}

func renderGitHistoryFilters(ps *gitPaneState, h *gitHistoryState) {
	h.mu.Lock()
	searchOpen, searchInit, all, initPath, writeIndicator := h.searchOpen, h.search, h.opts.All, h.opts.Path, h.writeIndicator
	h.mu.Unlock()
	searchOpenSig := ui.NewSignal(searchOpen)
	allSig := ui.NewSignal(all)
	pathSig := ui.NewSignal(initPath)
	writeIndicatorSig := ui.NewSignal(writeIndicator)
	if ps != nil && ps.owner != nil {
		ps.owner.bindUIContext(ui.Current())
		ui.Watch(func() uint64 { return gitPaneAreaSignal(ps.owner, "history").Get() }, func(_, _ uint64) {
			h.mu.Lock()
			so, a, p, wi := h.searchOpen, h.opts.All, h.opts.Path, h.writeIndicator
			h.mu.Unlock()
			searchOpenSig.Set(so)
			allSig.Set(a)
			pathSig.Set(p)
			writeIndicatorSig.Set(wi)
		})
	}
	closeSearch := func() { gitHistoryCloseSearch(ps, h) }

	ui.Row().Key("git-history-filters").Style(style.Width(style.Fill), style.Height(ControlLG), style.NoShrink(true), style.Padding(0, Space2), style.Gap(Space2), style.Align(style.Center)).Children(func() {
		ui.Show(searchOpenSig.Get, func() {
			ui.Shortcut(0, ui.KeyEscape, closeSearch)
			h.mu.Lock()
			curSearch := h.search
			h.mu.Unlock()
			if curSearch == "" {
				curSearch = searchInit
			}
			renderGitHistorySearchField(ps, h, curSearch, closeSearch)
		})
		ui.Show(func() bool { return !searchOpenSig.Get() }, func() {
			renderGitHistorySearchButton(ps, h)
			ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
		})
		renderGitHistoryScopeDropdown(ps, h, allSig.Peek())
		ui.DynamicOn(pathSig.Get, func(p string) {
			renderGitHistoryFileChip(ps, h, p)
		})
		ui.Show(writeIndicatorSig.Get, func() {
			LoadingIndicator("git-history-writing", "", IconSM)
		})
	})
}

type gitHistoryRowItem struct {
	commit git.LogCommit
	graph  git.GraphRow
}

func gitHistorySelectedBackground() style.Color {
	return buttonOverlay(ThemeWindowBg(), ThemeSelected())
}

func renderGitHistoryRow(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, branch string, showTime bool, graphWidth float32, commit git.LogCommit, graphRow git.GraphRow, selectedFn func() bool, connectTop bool) {
	hoveredSig := ui.NewSignal(false)
	chosen := ui.NewMemo(func() bool {
		return h.selectedSHASig.Get() == commit.SHA || (selectedFn != nil && selectedFn())
	})
	background := func() style.Color {
		if chosen.Get() {
			return gitHistorySelectedBackground()
		}
		return ThemeWindowBg()
	}
	row := ui.Row().Key("git-history-row-"+commit.SHA).Style(
		style.Width(style.Fill),
		style.Height(RowHeight),
		style.Align(style.Center),
		style.Gap(Space2),
		style.Padding(0, Space2, 0, 0),
		style.Background(background),
		motionFeedback(),
		style.When(func() bool { return !chosen.Get() }, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
	).OnHover(hoveredSig.Set)
	menu := gitHistoryMenu(s, ps, h, client, commit)
	row.ContextMenu(menu)
	row.Children(func() {
		renderGitGraphRow(graphRow, graphWidth, commit.Unpushed, background, connectTop)
		ui.Text(commit.Subject).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
		refs, extra := gitHistoryRefs(commit.Refs, branch)
		for n, ref := range refs {
			ui.Row().Key(fmt.Sprintf("git-history-ref-%s-%d", commit.SHA, n)).Style(style.Height(ControlXS), style.MaxWidth(TasksSearchWidth), style.MinWidth(0), style.Padding(0, Space1), style.Gap(Space1), style.Align(style.Center), style.Radius(RadiusXS), style.Background(style.Palette.Text.Alpha(0.08))).Children(func() {
				color := style.Palette.Accent
				if ref.Kind == "tag" {
					color = style.Palette.Warning
				} else if ref.Kind == "remote" {
					color = style.Palette.Success
				}
				ui.Box().Style(style.Width(Space2), style.Height(Space2), style.Radius(RadiusPill), style.Background(color), style.NoShrink(true))
				ui.Text(ref.Name).Style(style.FontSize(uiFontBind(TypeCaption)), style.SingleLine(true), style.MinWidth(0))
			})
		}
		if extra > 0 {
			ui.Textf("+%d", extra).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText))
		}
		ui.Show(func() bool { return showTime && !hoveredSig.Get() }, func() {
			ui.Text(formatRelativeTime(commit.AuthorTime)).Style(style.FontSize(uiFontBind(TypeCaption)), style.Font("monospace"), style.TextColor(ThemeTertiaryText), style.NoShrink(true))
		})
		ui.Show(hoveredSig.Get, func() {
			IconButton(IconButtonProps{Key: "git-history-more-" + commit.SHA, Icon: IconMoreHorizontal(), Label: locale.T("gitCommitActions"), Tooltip: locale.T("gitCommitActions"), Variant: ButtonGhost, Size: ControlXS}).Menu(menu)
		})
	})
}

func renderGitHistoryList(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, width float32, branch string) {
	renderGitHistoryListWith(s, ps, h, client, func() float32 { return width }, func() string { return branch })
}

func renderGitHistoryListWith(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient, widthFn func() float32, branchFn func() string) {
	c := ui.Current()
	bindGitPaneUIContext(s, c)
	rev := gitPaneAreaSignal(s, "history")
	type historyRows struct {
		order []string
		bySHA map[string]gitHistoryRowItem
		width float32
	}
	rows := ui.NewMemoFunc(func() historyRows {
		rev.Get()
		h.mu.Lock()
		defer h.mu.Unlock()
		rows := historyRows{
			order: make([]string, len(h.commits)),
			bySHA: make(map[string]gitHistoryRowItem, len(h.commits)),
			width: gitGraphWidth(h.graph),
		}
		for i, commit := range h.commits {
			rows.order[i] = commit.SHA
			rows.bySHA[commit.SHA] = gitHistoryRowItem{commit: commit, graph: h.graph[i]}
		}
		return rows
	}, nil)
	// 图线变化只更新行的内容，不替换用于位移动画的列表行。
	items := ui.NewMemoFunc(func() []string { return rows.Get().order }, slices.Equal)
	ui.Watch(rev.Get, func(_, _ uint64) {
		h.mu.Lock()
		reset := h.resetList
		h.resetList = false
		h.mu.Unlock()
		if reset {
			h.selectedSHASig.Set("")
		}
	})

	ui.Show(func() bool { return len(items.Get()) == 0 }, func() {
		ui.DynamicOn(func() string {
			rev.Get()
			h.mu.Lock()
			loading, indicator, query := h.loading, h.showLoading, h.opts.Query
			h.mu.Unlock()
			if indicator {
				return "loading"
			}
			if !loading {
				if query != "" {
					return "empty_query"
				}
				return "empty"
			}
			return ""
		}, func(state string) {
			switch state {
			case "loading":
				LoadingIndicator("git-history-loading", "", IconSM)
			case "empty":
				renderGitPaneEmpty(locale.T("gitNoCommits"), IconGitBranch())
			case "empty_query":
				renderGitPaneEmpty(locale.T("gitNoMatchingCommits"), IconGitBranch())
			}
		})
	}, func() {
		showTime := ui.NewMemo(func() bool { return gitHistoryTimeVisible(widthFn()) })
		list := ui.List(items, func(sha string) string { return sha }, func(sha string, r ui.ListRow) {
			ui.Dynamic(func() {
				current := rows.Get()
				if it, ok := current.bySHA[sha]; ok {
					renderGitHistoryRow(s, ps, h, client, branchFn(), showTime.Get(), current.width, it.commit, it.graph, r.Selected, false)
				}
			})
		})
		ui.Effect(func() {
			applyQuietChosen(list, gitHistorySelectedBackground())
		})
		list.Select(h.selectedSHASig)
		list.RowLabel(func(sha string) string { return rows.Peek().bySHA[sha].commit.Subject })
		if !reduceMotionPeek() {
			list.MoveAnimation(springGentle)
		}
		list.OnActivate(func(sha string) {
			openGitCommitDetail(ps, sha)
		})
		el := list.Key("git-history-list").
			Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
		el.Draw(func(_ *ui.Painter, _ ui.Rect) {
			h.mu.Lock()
			more, loading, count := h.more, h.loading, len(h.commits)
			h.mu.Unlock()
			_, last := list.Visible()
			if more && !loading && last >= count-20 {
				c.Post(func() { h.load(ps, client, false) })
			}
		})
		ui.Show(func() bool {
			rev.Get()
			h.mu.Lock()
			defer h.mu.Unlock()
			return h.showLoading
		}, func() {
			LoadingIndicator("git-history-more", "", IconSM)
		})
	})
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
	view := &editor.DiffState{Layout: editor.DiffUnified, Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, Font: editor.Font{Size: uiFontPeek(TypeCode)}}
	view.SetPatch(patch)
	language := editor.LanguageFor(diffRowFilePath(file))
	view.Old.SetLanguage(language)
	view.New.SetLanguage(language)
	return view
}

type gitHistoryDetailSnap struct {
	sha           string
	loading       bool
	indicator     bool
	diffPath      string
	diffLoading   bool
	diffIndicator bool
	diffSeq       uint64
	diffLen       int
}

func renderGitHistoryDetail(s *chatState, ps *gitPaneState, h *gitHistoryState, client gitHistoryClient) {
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	readDetail := func() (bool, bool, gitHistoryDetailSnap) {
		h.mu.Lock()
		detail, loading, indicator, expanded, copied := h.detail, h.detailLoading, h.detailIndicator, h.bodyExpanded, time.Now().Before(h.copiedUntil)
		diffPath, files, diffLoading, diffIndicator, diffSeq := h.diffPath, h.diff, h.diffLoading, h.diffIndicator, h.diffSeq
		h.mu.Unlock()
		return expanded, copied, gitHistoryDetailSnap{
			sha:           detail.SHA,
			loading:       loading,
			indicator:     indicator,
			diffPath:      diffPath,
			diffLoading:   diffLoading,
			diffIndicator: diffIndicator,
			diffSeq:       diffSeq,
			diffLen:       len(files),
		}
	}
	expanded, copied, snap := readDetail()
	snapSig := ui.NewSignal(snap)
	expandedSig := ui.NewSignal(expanded)
	copiedSig := ui.NewSignal(copied)
	if s != nil {
		ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "history").Get() }, func(_, _ uint64) {
			expanded, copied, snap := readDetail()
			expandedSig.Set(expanded)
			copiedSig.Set(copied)
			snapSig.Set(snap)
		})
	}

	ui.DynamicOn(snapSig.Get, func(snap gitHistoryDetailSnap) {
		h.mu.Lock()
		detail, files := h.detail, h.diff
		h.mu.Unlock()
		if snap.diffPath != "" {
			backKey := fmt.Sprintf("git-history-diff-back-%d-%t-%t-%d", snap.diffSeq, snap.diffLoading, snap.diffIndicator, snap.diffLen)
			gitHistoryBackBar(backKey, snap.diffPath, func() { h.back(ps) })
			if snap.diffLoading {
				if snap.diffIndicator {
					LoadingIndicator("git-history-diff-loading", "", IconSM)
				}
				return
			}
			if h.viewSeq != snap.diffSeq {
				h.viewSeq, h.diffViews = snap.diffSeq, nil
				for _, file := range files {
					h.diffViews = append(h.diffViews, newGitHistoryDiffView(file))
				}
			}
			ui.Column().Key(fmt.Sprintf("git-history-diff-body-%d-%d", snap.diffSeq, snap.diffLen)).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
				for i, file := range files {
					if file.Binary {
						renderGitPaneEmpty(locale.T("gitBinaryFile"), IconFile())
						continue
					}
					view := h.diffViews[i]
					view.Font.Size = uiFontPeek(TypeCode)
					editor.DiffView(view).Key(fmt.Sprintf("git-history-diff-%s-%d", detail.SHA+":"+snap.diffPath, i)).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
					watchDiffStateAppearance(view, uiFontBind(TypeCode))
				}
			})
			return
		}
		if snap.loading {
			if snap.indicator {
				LoadingIndicator("git-history-detail-loading", "", IconSM)
			}
			return
		}
		if detail.SHA == "" {
			return
		}
		ui.ScrollView().Key("git-history-detail-scroll-"+detail.SHA).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Key("git-history-detail-body-"+detail.SHA).Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2)).Children(func() {
				ui.Text(detail.Subject).Style(style.FontSize(uiFontBind(TypeTitle)), style.TextColor(style.Palette.Text)).Selectable()
				body := strings.TrimSpace(strings.TrimPrefix(detail.Body, detail.Subject))
				if body != "" {
					bodyWidthSig := ui.NewSignal(float32(0))
					text := ui.Text(body).Style(
						style.FontSize(uiFontBind(TypeFootnote)),
						style.TextColor(style.Palette.Text),
						style.When(func() bool { return !expandedSig.Get() }, style.MaxLines(6)),
					).Selectable()
					text.Draw(func(_ *ui.Painter, r ui.Rect) {
						w := float32(int(r.W))
						if w > 0 && w != bodyWidthSig.Peek() {
							c.Post(func() { bodyWidthSig.Set(w) })
						}
					})
					ui.Show(func() bool {
						w := bodyWidthSig.Get()
						_, fullHeight := cachedMeasureTextWith(c, w, ui.Span{Text: body, Style: style.FontSize(uiFont(TypeFootnote))})
						_, lineHeight := cachedMeasureTextWith(c, 0, ui.Span{Text: "字", Style: style.FontSize(uiFont(TypeFootnote))})
						return expandedSig.Get() || strings.Count(body, "\n") >= 6 || (w > 0 && fullHeight > lineHeight*6+Hairline)
					}, func() {
						ui.Show(expandedSig, func() {
							Button(ButtonOpts{Key: "git-history-body-expand", Text: locale.T("gitCollapse"), Variant: ButtonGhost, OnClick: func() { h.mu.Lock(); h.bodyExpanded = !h.bodyExpanded; h.mu.Unlock(); gitHistoryInvalidate(ps) }})
						}, func() {
							Button(ButtonOpts{Key: "git-history-body-expand", Text: locale.T("gitExpand"), Variant: ButtonGhost, OnClick: func() { h.mu.Lock(); h.bodyExpanded = !h.bodyExpanded; h.mu.Unlock(); gitHistoryInvalidate(ps) }})
						})
					})
				}
				ui.Row().Key("git-history-meta").Style(style.Width(style.Fill), style.Wrap(true), style.Gap(Space2), style.Align(style.Center)).Children(func() {
					initial, _ := utf8.DecodeRuneInString(detail.Author)
					if initial == utf8.RuneError || initial == 0 {
						initial = '?'
					}
					ui.Box().Style(style.Width(ControlSM), style.Height(ControlSM), style.Radius(RadiusPill), style.Background(style.Palette.Text.Alpha(0.08)), style.Align(style.Center), style.Justify(style.Center)).Children(func() { ui.Text(strings.ToUpper(string(initial))).Style(style.FontSize(uiFontBind(TypeCaption))) })
					ui.Text(detail.Author+" · "+detail.AuthorTime.Local().Format("2006-01-02 15:04")+" ·").Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted))
					CopyButton(CopyButtonProps{Key: "git-history-copy-sha", Label: locale.T("gitCopySHA"), Text: gitHistoryShortSHA(detail.SHA), Mode: CopyInline, Copied: copiedSig.Get, Value: func() string { return detail.SHA }, OnCopy: func() {
						h.mu.Lock()
						h.copiedUntil = time.Now().Add(3 * DurBase)
						h.mu.Unlock()
						time.AfterFunc(3*DurBase, func() { gitHistoryInvalidate(ps) })
						gitHistoryInvalidate(ps)
					}})
					for _, parent := range detail.Parents {
						p := parent
						Button(ButtonOpts{Key: "git-history-parent-" + p, Text: gitHistoryShortSHA(p), Variant: ButtonGhost, Size: ControlSM, OnClick: func() { openGitCommitDetail(ps, p) }})
					}
				})
				for _, file := range detail.Files {
					f := file
					row := ui.ButtonBase().Key("git-history-file-"+f.Path).Label(f.Path).Style(
						style.Width(style.Fill),
						style.Height(RowHeight),
						style.Gap(Space2),
						style.Align(style.Center),
						style.Radius(RadiusSM),
						style.Hover(style.Background(style.Palette.Text.Alpha(0.08))), motionFeedback(),
					)
					row.Children(func() {
						status := byte(' ')
						if f.Status != "" {
							status = f.Status[0]
						}
						letter, color := gitStatusPresentation(status)
						ui.Text(letter).Style(style.Width(IconMD), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(color))
						ui.Text(filepath.Base(f.Path)).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.MinWidth(0))
						dir := filepath.Dir(f.Path)
						if dir != "." {
							ui.Text(dir).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
						} else {
							ui.Spacer()
						}
						if !f.Binary {
							ui.Textf("+%d", f.Added).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Success))
							ui.Textf("−%d", f.Deleted).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger))
						}
					})
					row.OnClick(func() { h.openDiff(ps, client, f.Path) })
				}
			})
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
		m.Item(locale.T("gitCopySHA")).OnClick(func() {
			c.WriteClipboard(commit.SHA)
			s.setToast(locale.T("commonCopied"))
		})
		m.Item(locale.T("gitCopyMessage")).OnClick(func() {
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
		})
		blocked, tip := gitHistoryWriteBlocked(s, ps, h, true)
		m.Item(locale.T("gitCheckoutDetached")).Disabled(blocked).Tooltip(tip).OnClick(func() {
			h.openConfirm(ps, "checkout", commit.SHA)
		})
		for _, k := range []string{"branch", "tag"} {
			kind := k
			label := locale.T("gitNewBranchFromCommitDots")
			if kind == "tag" {
				label = locale.T("gitCreateTagDots")
			}
			m.Item(label).Disabled(gitHistoryBusy(ps, h)).OnClick(func() {
				h.mu.Lock()
				h.dialog, h.dialogSHA, h.dialogName = kind, commit.SHA, ""
				h.mu.Unlock()
				h.dialogNameSig.Set("")
				gitHistoryInvalidate(ps)
			})
		}
		m.Item("cherry-pick").Disabled(blocked).Tooltip(tip).OnClick(func() {
			h.openConfirm(ps, "cherry-pick", commit.SHA)
		})
		m.Item(locale.T("gitRevertMenu")).Disabled(blocked).Tooltip(tip).OnClick(func() {
			h.openConfirm(ps, "revert", commit.SHA)
		})
		m.Item(locale.T("gitExplainCommitAI")).OnClick(func() {
			s.applyQuickReply("解释提交 " + commit.SHA + "：" + commit.Subject)
		})
		m.Submenu(locale.T("gitResetToHere"), func(sub *ui.Menu) {
			for _, opt := range []struct{ label, mode string }{{locale.T("gitResetSoftOption"), "soft"}, {locale.T("gitResetMixedOption"), "mixed"}, {locale.T("gitResetHardOption"), "hard"}} {
				option := opt
				sub.Item(option.label).Disabled(blocked).Tooltip(tip).OnClick(func() {
					h.resetTo(ps, client, commit.SHA, option.mode)
				})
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
	publishHeaderGitSyncing(ps.owner)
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
		publishHeaderGitSyncing(ps.owner)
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
	var (
		kindSig *ui.Signal[string]
		shaSig  *ui.Signal[string]
	)
	if s != nil {
		s.bindUIContext(ui.Current())
		kindSig = ui.NewSignal("")
		shaSig = ui.NewSignal("")
		ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "history").Get() }, func(_, _ uint64) {
			h.mu.Lock()
			kind, sha, name := h.dialog, h.dialogSHA, h.dialogName
			h.mu.Unlock()
			kindSig.Set(kind)
			shaSig.Set(sha)
			if h.dialogNameSig.Peek() != name {
				h.dialogNameSig.Set(name)
			}
			wantModal := kind == "branch" || kind == "tag"
			if h.dialogOpenSig.Peek() != wantModal {
				h.dialogOpenSig.Set(wantModal)
			}
		})
	} else {
		h.mu.Lock()
		kind, sha := h.dialog, h.dialogSHA
		h.mu.Unlock()
		kindSig = ui.NewSignal(kind)
		shaSig = ui.NewSignal(sha)
	}

	close := func() {
		h.mu.Lock()
		h.dialog = ""
		h.mu.Unlock()
		h.dialogOpenSig.Set(false)
		gitHistoryInvalidate(ps)
	}
	ui.Watch(h.dialogOpenSig.Get, func(on, _ bool) {
		if !on {
			h.mu.Lock()
			wasModal := h.dialog == "branch" || h.dialog == "tag"
			if wasModal {
				h.dialog = ""
			}
			h.mu.Unlock()
			if wasModal {
				gitHistoryInvalidate(ps)
			}
		}
	})

	type historyDialogKey struct{ kind, sha string }
	ui.DynamicOn(func() historyDialogKey {
		return historyDialogKey{kind: kindSig.Get(), sha: shaSig.Get()}
	}, func(dk historyDialogKey) {
		kind, sha := dk.kind, dk.sha
		if kind == "" {
			RenderConfirmDialog(ConfirmDialog{Key: "git-history-dialog"})
			return
		}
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
			confirmOpen := ui.NewSignal(true)
			RenderConfirmDialog(ConfirmDialog{
				Key:             "git-history-dialog",
				Open:            confirmOpen,
				Tone:            confirmTone,
				Title:           confirmTitle,
				ConfirmLabel:    confirmLabel,
				CancelLabel:     locale.T("commonCancel"),
				CancelAutoFocus: true,
				ConfirmDisabled: disabled,
				ConfirmTooltip:  tip,
				OnConfirm: func() {
					confirmOpen.Set(false)
					close()
					h.write(ps, client, true, toast, op)
				},
				OnCancel: func() {
					confirmOpen.Set(false)
					close()
				},
			})
			return
		}
	})

	modalDragModal("git-history-dialog", h.dialogOpenSig, func() {
		ui.Column().Key("git-history-dialog-card").Style(style.Width(KanbanDetailMinWidth), style.MaxWidth(KanbanDetailMaxWidth), style.Padding(Space5), style.Gap(Space4), style.Radius(RadiusLG), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), motionDialog()).Children(func() {
			ui.Text(func() string {
				if kindSig.Get() == "tag" {
					return locale.T("gitCreateTagTitle")
				}
				return locale.T("gitNewBranchFromCommitTitle")
			}).Style(style.FontSize(uiFontBind(TypeTitle)), style.TextColor(style.Palette.Text))
			TextField(TextFieldProps{Key: "git-history-name", Label: locale.T("gitName"), Value: h.dialogNameSig, AutoFocus: true, FillWidth: true, OnChange: func(value string) { h.mu.Lock(); h.dialogName = value; h.mu.Unlock() }})
			ui.Row().Key("git-history-dialog-actions").Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space2)).Children(func() {
				Button(ButtonOpts{Key: "git-history-dialog-cancel", Text: locale.T("commonCancel"), Variant: ButtonSecondary, OnClick: close})
				confirmDisabled := func() bool {
					if s != nil {
						gitPaneAreaSignal(s, "history").Get()
					}
					d, _ := gitHistoryWriteBlocked(s, ps, h, false)
					return d || strings.TrimSpace(h.dialogNameSig.Get()) == ""
				}
				confirmTipMemo := ui.NewMemo(func() string {
					if s != nil {
						gitPaneAreaSignal(s, "history").Get()
					}
					d, tip := gitHistoryWriteBlocked(s, ps, h, false)
					if !d && strings.TrimSpace(h.dialogNameSig.Get()) == "" {
						return locale.T("gitEnterName")
					}
					return tip
				})
				ui.DynamicOn(confirmTipMemo.Get, func(tip string) {
					Button(ButtonOpts{Key: "git-history-dialog-confirm", Text: locale.T("gitCreate"), Variant: ButtonPrimary, Disabled: confirmDisabled, Tooltip: tip, OnClick: func() {
						curName := strings.TrimSpace(h.dialogNameSig.Peek())
						kind := kindSig.Peek()
						sha := shaSig.Peek()
						close()
						toast := locale.T("gitBranchCreated", "name", curName)
						if kind == "tag" {
							toast = locale.T("gitTagCreated", "name", curName)
						}
						h.write(ps, client, false, toast, func(ctx context.Context) error {
							if kind == "branch" {
								return client.GitCreateBranchAt(ctx, ps.threadID, curName, sha, false)
							}
							return client.GitTagCreate(ctx, ps.threadID, curName, sha, "")
						})
					}})
				})
			})
		})
	})
}
