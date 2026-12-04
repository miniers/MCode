package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitPaneClient interface {
	GitStatusEntries(context.Context, string) ([]git.StatusEntry, error)
	GitPullWith(context.Context, string, string) error
	GitPushForceWithLease(context.Context, string) error
	GitOpState(context.Context, string) (git.OpState, error)
	GitContinueOp(context.Context, string) error
	GitSkipOp(context.Context, string) error
	GitAbortOp(context.Context, string) error
	GitRestoreSnapshot(context.Context, string, *git.Snapshot) error
}

// 分支浮层由分支模块接入；未接入时分支按钮不打开浮层。
var gitPaneBranchPopover func(c *ui.Context, s *chatState, threadID string, width float32, open *bool)

// 远端弹窗由远端模块接入。
var gitPaneRemotesDialog func(c *ui.Context, s *chatState, threadID string, open *bool)

const gitSwitchStashMarker = "mcode 切换前自动贮藏"

func gitPaneSwitchStash(entries []git.StashEntry, branch string) *git.StashEntry {
	if branch == "" {
		return nil
	}
	var latest *git.StashEntry
	for _, entry := range entries {
		if entry.Branch == branch && strings.HasSuffix(entry.Message, gitSwitchStashMarker) && (latest == nil || entry.Index < latest.Index) {
			copy := entry
			latest = &copy
		}
	}
	return latest
}

func gitPaneHasUnmergedBees(threadID string, state SwarmState) bool {
	if threadID == "" || state.LeadThreadID != threadID || state.IsBee {
		return false
	}
	for _, bee := range state.Bees {
		if bee.Status == "completed" && !bee.Merged {
			return true
		}
	}
	return false
}

type gitPaneState struct {
	mu       sync.Mutex
	owner    *chatState
	threadID string
	state    GitState
	entries  []git.StatusEntry
	op       git.OpState
	// pathsSig 是最近一次状态里改动路径的签名，改动面板据此在文件增删时重取「未提交」。
	pathsSig                     string
	syncing                      bool
	cancel                       context.CancelFunc
	progress                     git.Progress
	failure                      *git.Failure
	switchStash                  *git.StashEntry
	fetchPending                 bool
	refreshing, pending, loading bool
	refreshCancel                context.CancelFunc
	refreshSeq                   uint64
	visible, disposed            bool
	lifeCtx                      context.Context
	lifeCancel                   context.CancelFunc
	watchCancel                  context.CancelFunc
	watchRoot                    string
	undoLabel                    string
	undoSnap                     *git.Snapshot
	undoTimer                    *time.Timer
	undoSeq                      uint64
	// 浮层与弹窗只由 UI 线程读写。
	branchOpen, menuOpen, turnsOpen, forceOpen, detailOpen bool
	forceBranch                                            string
	stash                                                  *gitStashDialog
	prCreate                                               *gitPRCreateDialog
	remotesOpen                                            bool
}

func getGitPaneState(s *chatState) *gitPaneState {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	slot := inspectorSessionLocked(s, s.selectedThreadID)
	if slot.Git == nil {
		slot.Git = &gitPaneState{owner: s, threadID: s.selectedThreadID, progress: git.Progress{Percent: -1}}
	}
	return slot.Git
}

func toggleGitPane(s *chatState) {
	s.toggleGitTabScope("all")
}

func gitPaneAgentBusy(s *chatState, threadID string) bool {
	return s != nil && s.isThreadRunning(threadID)
}

func (ps *gitPaneState) fail(err error) {
	var failure *git.Failure
	if err != nil {
		f := git.ClassifyError(err)
		if f.Kind != git.FailureCanceled {
			failure = &f
		}
	}
	ps.mu.Lock()
	if !ps.disposed {
		ps.failure = failure
	}
	ps.mu.Unlock()
	ps.owner.invalidate()
}

// requestRefresh 将在途的任意多个请求合并为一次补跑。
func (ps *gitPaneState) requestRefresh() {
	client, ok := ps.owner.client.(gitPaneClient)
	if !ok || ps.threadID == "" {
		return
	}
	ps.mu.Lock()
	if ps.disposed {
		ps.mu.Unlock()
		return
	}
	if ps.refreshing {
		ps.pending = true
		ps.mu.Unlock()
		return
	}
	ps.refreshing = true
	ps.refreshSeq++
	seq := ps.refreshSeq
	ps.mu.Unlock()
	go ps.refresh(client, seq)
}

func (ps *gitPaneState) refresh(client gitPaneClient, seq uint64) {
	for {
		ps.mu.Lock()
		if ps.disposed || (ps.refreshSeq != seq && !ps.pending) {
			ps.refreshing = false
			ps.mu.Unlock()
			return
		}
		requestSeq := ps.refreshSeq
		ps.pending = false
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		ps.refreshCancel = cancel
		ps.mu.Unlock()
		timer := time.AfterFunc(150*time.Millisecond, func() {
			ps.mu.Lock()
			if !ps.disposed && ps.visible && ps.refreshing && ps.refreshSeq == requestSeq {
				ps.loading = true
			}
			ps.mu.Unlock()
			ps.owner.invalidate()
		})
		state, err := ps.owner.client.GitState(ctx, ps.threadID)
		var entries []git.StatusEntry
		var op git.OpState
		var switchStash *git.StashEntry
		if err == nil {
			entries, err = client.GitStatusEntries(ctx, ps.threadID)
		}
		if err == nil {
			op, err = client.GitOpState(ctx, ps.threadID)
		}
		if err == nil && state.HasStash && !state.Detached {
			if stashClient, ok := ps.owner.client.(gitStashClient); ok {
				if list, listErr := stashClient.GitStashList(ctx, ps.threadID); listErr == nil {
					switchStash = gitPaneSwitchStash(list, state.Branch)
				}
			}
		}
		cancel()
		timer.Stop()
		ps.mu.Lock()
		valid := !ps.disposed && ps.refreshSeq == requestSeq
		if valid {
			if err == nil {
				ps.state, ps.entries, ps.op = state, entries, op
				ps.switchStash = switchStash
				ps.pathsSig = strings.Join(gitChangesPaths(entries), "\x00")
			}
			if errors.Is(err, git.ErrNotRepo) {
				ps.state, ps.entries, ps.op = GitState{}, nil, git.OpState{}
				ps.switchStash = nil
			}
			if err != nil && !errors.Is(err, git.ErrNotRepo) && !errors.Is(err, context.Canceled) {
				f := git.ClassifyError(err)
				ps.failure = &f
			}
		}
		ps.loading = false
		fetch := valid && err == nil && ps.fetchPending
		if fetch {
			ps.fetchPending = false
		}
		ps.refreshCancel = nil
		again := ps.pending && !ps.disposed
		if !again {
			ps.refreshing = false
		} else {
			ps.refreshSeq++
			seq = ps.refreshSeq
		}
		ps.mu.Unlock()
		if valid && (err == nil || errors.Is(err, git.ErrNotRepo)) {
			root := gitPaneWatchRoot(state)
			if err != nil {
				root = ""
			}
			ps.ensureWatch(root)
		}
		if valid && err == nil {
			reloadBranchPopoverIfLoaded(ps.owner, ps.threadID)
		}
		ps.owner.invalidate()
		if fetch {
			ps.backgroundFetch()
		}
		if !again {
			return
		}
	}
}

func (ps *gitPaneState) setVisible(visible bool) {
	if visible {
		if _, ok := ps.owner.client.(gitPaneClient); !ok || ps.threadID == "" {
			return
		}
	}
	ps.mu.Lock()
	if ps.disposed || ps.visible == visible {
		ps.mu.Unlock()
		return
	}
	ps.visible = visible
	if !visible {
		if ps.lifeCancel != nil {
			ps.lifeCancel()
			ps.lifeCancel = nil
		}
		if ps.watchCancel != nil {
			ps.watchCancel()
			ps.watchCancel = nil
		}
		if ps.refreshCancel != nil {
			ps.refreshCancel()
		}
		ps.watchRoot = ""
		ps.pending, ps.loading = false, false
		ps.refreshSeq++ // 隐藏前的读取结果不得覆盖重新打开后的状态。
		ps.mu.Unlock()
		if value, ok := gitChangesStates.Load(ps); ok {
			st := value.(*gitChangesState)
			st.mu.Lock()
			st.autoGenerated = false
			st.mu.Unlock()
		}
		if ps.stash != nil {
			ps.stash.closeStashDialog()
		}
		if ps.prCreate != nil {
			ps.prCreate.close()
		}
		ps.owner.cancelPushPRConfirm()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	ps.lifeCtx, ps.lifeCancel = ctx, cancel
	root := gitPaneWatchRoot(ps.state)
	ps.mu.Unlock()
	ps.observe(ctx)
	ps.ensureWatch(root)
	ps.requestBackgroundFetch()
}

func (ps *gitPaneState) requestBackgroundFetch() {
	ps.mu.Lock()
	ps.fetchPending = true
	ps.mu.Unlock()
	ps.requestRefresh()
}

func (ps *gitPaneState) backgroundFetch() {
	if !gitAutoFetchEnabled(ps.owner) {
		return
	}
	ps.mu.Lock()
	if ps.disposed || !ps.visible || ps.syncing || ps.state.WorkDir == "" || ps.state.Detached || ps.lifeCtx == nil || ps.lifeCtx.Err() != nil {
		ps.mu.Unlock()
		return
	}
	root, lifeCtx := gitPaneWatchRoot(ps.state), ps.lifeCtx
	if !gitAutoFetchClaim(root, time.Now()) {
		ps.mu.Unlock()
		return
	}
	ps.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(lifeCtx, 30*time.Second)
		defer cancel()
		if ps.owner.client.GitFetch(ctx, ps.threadID) != nil || ctx.Err() != nil {
			return
		}
		ps.requestRefresh()
		ps.owner.loadGitState(ps.threadID)
	}()
}

func (ps *gitPaneState) observe(ctx context.Context) {
	stop := ps.owner.client.WatchThreadSummaries(func(th Thread) {
		if ctx.Err() == nil && th.ID == ps.threadID && !th.IsRunning && !th.SwarmBusy {
			ps.requestRefresh()
		}
	})
	var off func()
	if win := ps.owner.currentWindow(); win != nil {
		off = win.OnFocus(func() {
			if ctx.Err() == nil {
				ps.requestBackgroundFetch()
			}
		})
	}
	go func() {
		<-ctx.Done()
		if stop != nil {
			stop()
		}
		if off != nil {
			off()
		}
	}()
}

func gitPaneWatchIgnore(path string, _ bool) bool {
	path = strings.TrimPrefix(strings.ReplaceAll(path, "\\", "/"), "./")
	return path == ".git/objects" || strings.HasPrefix(path, ".git/objects/") ||
		path == ".git/logs" || strings.HasPrefix(path, ".git/logs/") ||
		path == "node_modules" || strings.HasPrefix(path, "node_modules/") || strings.Contains(path, "/node_modules/") || strings.HasSuffix(path, "/node_modules")
}

func gitPaneWatchRoot(state GitState) string {
	for _, worktree := range state.Worktrees {
		if worktree.Current && worktree.Path != "" {
			return worktree.Path
		}
	}
	return state.WorkDir
}

func (ps *gitPaneState) ensureWatch(root string) {
	ps.mu.Lock()
	if ps.disposed || !ps.visible || root == ps.watchRoot || ps.lifeCtx == nil || ps.lifeCtx.Err() != nil {
		ps.mu.Unlock()
		return
	}
	if ps.watchCancel != nil {
		ps.watchCancel()
	}
	ps.watchRoot, ps.watchCancel = root, nil
	if root == "" {
		ps.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(ps.lifeCtx)
	ps.watchCancel, ps.watchRoot = cancel, root
	ps.mu.Unlock()
	go func() {
		watcher, err := mygo.WatchFiles(ctx, root, mygo.FileWatchOptions{Recursive: true, HintsOnly: true, Debounce: DurBase, Ignore: gitPaneWatchIgnore})
		if err != nil {
			if ctx.Err() == nil {
				ps.fail(err)
			}
			return
		}
		defer watcher.Close()
		for {
			_, err := watcher.Next(ctx)
			if err != nil {
				if ctx.Err() == nil {
					ps.fail(err)
				}
				return
			}
			if ctx.Err() == nil {
				ps.requestRefresh()
			}
		}
	}()
}

func (ps *gitPaneState) dispose() {
	ps.setVisible(false)
	ps.mu.Lock()
	ps.disposed = true
	if ps.cancel != nil {
		ps.cancel()
	}
	if ps.refreshCancel != nil {
		ps.refreshCancel()
	}
	if ps.undoTimer != nil {
		ps.undoTimer.Stop()
		ps.undoTimer = nil
	}
	ps.mu.Unlock()
	if ps.stash != nil {
		ps.stash.closeStashDialog()
	}
	if ps.prCreate != nil {
		ps.prCreate.close()
	}
}

func (ps *gitPaneState) showUndo(label string, snap *git.Snapshot) {
	ps.mu.Lock()
	if ps.disposed {
		ps.mu.Unlock()
		return
	}
	ps.undoSeq++
	seq := ps.undoSeq
	ps.undoLabel, ps.undoSnap = label, snap
	if ps.undoTimer != nil {
		ps.undoTimer.Stop()
	}
	ps.undoTimer = time.AfterFunc(10*time.Second, func() {
		ps.mu.Lock()
		if ps.undoSeq == seq {
			ps.undoLabel, ps.undoSnap, ps.undoTimer = "", nil, nil
		}
		ps.mu.Unlock()
		ps.owner.invalidate()
	})
	ps.mu.Unlock()
	ps.owner.invalidate()
}

func gitPaneSyncAction(state GitState) (label, action string) {
	switch {
	case !state.HasUpstream:
		return locale.T("gitPublish"), "push"
	case state.Ahead > 0 && state.Behind > 0:
		return locale.T("gitSync"), "sync"
	case state.Behind > 0:
		return locale.T("gitPullCount", "count", state.Behind), "pull"
	case state.Ahead > 0:
		return locale.T("gitPushCount", "count", state.Ahead), "push"
	default:
		return locale.T("gitFetch"), "fetch"
	}
}

func (ps *gitPaneState) run(action string) {
	client, ok := ps.owner.client.(gitPaneClient)
	if !ok {
		return
	}
	ps.mu.Lock()
	if ps.syncing || ps.disposed {
		ps.mu.Unlock()
		return
	}
	ps.syncing, ps.failure, ps.progress = true, nil, git.Progress{Percent: -1}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	ps.cancel = cancel
	state := ps.state
	undoSnap, undoSeq := ps.undoSnap, ps.undoSeq
	ps.mu.Unlock()
	ps.owner.invalidate()
	go func() {
		defer cancel()
		ctx = git.WithProgress(ctx, func(p git.Progress) {
			ps.mu.Lock()
			ps.progress = p
			ps.mu.Unlock()
			ps.owner.invalidate()
		})
		var err error
		toast := ""
		switch action {
		case "fetch":
			err = ps.owner.client.GitFetch(ctx, ps.threadID)
			toast = locale.T("gitFetched")
		case "pull", "rebase", "merge", "sync", "retry":
			strategy := ""
			if action == "rebase" || action == "merge" {
				strategy = action
			}
			err = client.GitPullWith(ctx, ps.threadID, strategy)
			toast = locale.T("gitPulled")
			if err == nil && (action == "sync" || action == "retry") {
				err = ps.owner.client.GitPush(ctx, ps.threadID)
				toast = locale.T("gitSynced")
			}
		case "push":
			err = ps.owner.client.GitPush(ctx, ps.threadID)
			toast = locale.T("gitPushed")
			if state.Branch != "" {
				toast = locale.T("gitPushedTo", "branch", state.Branch)
			}
		case "restore-switch-stash":
			stashClient, ok := ps.owner.client.(gitStashClient)
			if !ok {
				err = errors.New(locale.T("gitStashUnavailable"))
				break
			}
			// 分支与贮藏序号都可能变化，恢复前重新核对。
			var current GitState
			current, err = ps.owner.client.GitState(ctx, ps.threadID)
			if err == nil && (current.Detached || current.Branch != state.Branch || current.WorkDir != state.WorkDir) {
				err = errors.New(locale.T("gitBranchChangedRetry"))
			}
			if err == nil && !current.HasStash {
				err = errors.New(locale.T("gitSwitchStashChangedRetry"))
			}
			if err == nil {
				var entries []git.StashEntry
				entries, err = stashClient.GitStashList(ctx, ps.threadID)
				if err == nil {
					if entry := gitPaneSwitchStash(entries, current.Branch); entry != nil {
						err = stashClient.GitStashPopAt(ctx, ps.threadID, entry.Index)
					} else {
						err = errors.New(locale.T("gitSwitchStashChangedRetry"))
					}
				}
			}
			toast = locale.T("gitRestoredChanges")
		case "force":
			err = client.GitPushForceWithLease(ctx, ps.threadID)
			toast = locale.T("gitForcePushed")
		case "continue", "skip", "abort":
			if gitPaneAgentBusy(ps.owner, ps.threadID) {
				err = errors.New(locale.T("gitAgentBusy"))
				break
			}
			switch action {
			case "continue":
				err = client.GitContinueOp(ctx, ps.threadID)
				toast = locale.T("gitOpContinued")
			case "skip":
				err = client.GitSkipOp(ctx, ps.threadID)
				toast = locale.T("gitOpSkipped")
			case "abort":
				err = client.GitAbortOp(ctx, ps.threadID)
				toast = locale.T("gitOpAborted")
			}
		case "undo":
			if undoSnap != nil {
				err = client.GitRestoreSnapshot(ctx, ps.threadID, undoSnap)
				toast = locale.T("gitUndone")
			}
			if err == nil {
				ps.mu.Lock()
				if ps.undoSeq == undoSeq {
					ps.undoLabel, ps.undoSnap = "", nil
				}
				ps.mu.Unlock()
			}
		}
		ps.mu.Lock()
		if err != nil && !ps.disposed {
			failure := git.ClassifyError(err)
			if failure.Kind != git.FailureCanceled {
				ps.failure = &failure
			}
		}
		ps.syncing, ps.cancel = false, nil
		disposed := ps.disposed
		ps.mu.Unlock()
		if disposed {
			return
		}
		if err == nil && toast != "" {
			ps.owner.setToast(toast)
		}
		ps.owner.gitChanged(ps.threadID)
		ps.owner.invalidate()
	}()
}

func (ps *gitPaneState) stopSyncAndRefresh(s *chatState, dp *diffPanelState) {
	ps.mu.Lock()
	cancel := ps.cancel
	refreshCancel := ps.refreshCancel
	ps.pending = false
	ps.loading = false
	ps.refreshSeq++
	ps.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if refreshCancel != nil {
		refreshCancel()
	}
	if s != nil {
		s.cancelDiffLoad(dp)
	} else if dp != nil {
		diffPanelMu.Lock()
		dp.requestGen++
		dp.loading = false
		diffPanelMu.Unlock()
	}
}

func renderGitPane(s *chatState) {
	c := ui.Current()
	ps := getGitPaneState(s)
	if ps == nil {
		return
	}
	if ps.threadID == "" {
		renderGitPaneEmpty(locale.T("gitNoChatSelected"), IconGitBranch())
		return
	}
	dp := getDiffPanelState(s)
	if dp == nil {
		return
	}
	diffPanelMu.Lock()
	if dp.scope == "" {
		dp.scope = "all"
	}
	scope := reviewScope(dp.scope)
	turnID := dp.turnID
	diffLoading := dp.loading
	hasLoadedReview := dp.requestGen > 0
	diffPanelMu.Unlock()

	_, hasGit := s.client.(gitPaneClient)
	_, modern := s.client.(reviewClient)
	_, hasHist := s.client.(gitHistoryClient)
	if !hasGit && scope == "all" && !(modern && hasLoadedReview) {
		renderGitPaneEmpty("Git", IconGitBranch())
		return
	}
	if hasGit {
		ps.setVisible(true)
	}
	var state GitState
	var syncing, loading bool
	var progress git.Progress
	if hasGit {
		ps.mu.Lock()
		state, syncing, progress, loading = ps.state, ps.syncing, ps.progress, ps.loading
		ps.mu.Unlock()
	}
	notRepo := hasGit && scope == "all" && !loading && state.WorkDir == ""
	if hasGit && modern && hasHist && state.WorkDir != "" && scope == "all" {
		handleGitHistorySearchShortcut(gitHistoryStateFor(ps))
	}
	pane := ui.Column().Key("git-pane").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0)})
	pane.Draw(func(_ *ui.Painter, r ui.Rect) {
		if updateReviewPanelWidth(dp, r.W) {
			// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
			c.Invalidate()
		}
	})
	width := pane.Bounds().W
	if width <= 0 {
		width = inspectorSession(s).Width
	}
	pane.Children(func() {
		if notRepo {
			renderGitPaneNotRepoEmpty(s, ps.threadID)
			return
		}
		if hasGit {
			renderGitPaneToolbar(s, ps, state, width)
			if syncing && progress.Percent >= 0 {
				ProgressBar(ProgressBarProps{Key: "git-pane-progress", Label: locale.T("gitSyncProgress"), Ratio: float32(progress.Percent) / 100, Height: Space0, Fill: ThemeAccent(), Track: ThemeBorder()})
			}
			renderGitPaneOpBanner(s, ps)
			renderGitPaneFailure(ps)
			renderGitPaneSwitchStash(ps)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if modern {
			ui.Row().Key("git-pane-filter-bar").
				Style(ui.Style{Width: style.Fill, MinWidth: style.Px(
					0), Height: style.Px(

					diffHeaderHeight), NoShrink: true, Padding: style.Pad(

					0, Space2, 0, Space3), Borders: style.Pad(

					0, 0, Hairline, 0), BorderColor: ThemeBorder(), Align: style.Center, Gap: Space1}).
				Children(func() {
					if !hasGit {
						renderReviewScope(s, dp)
						// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
						renderDiffHeaderActions(s, dp, ps.threadID, turnID, reviewTurns(s), diffLoading, true)
						return
					}
					renderGitPaneFilterBar(s, ps, dp, state, scope, hasHist)
				})
			if hasGit {
				renderGitPaneCommentsStrip(s, dp, ps.threadID)
			}
		}
		content := ui.Column().Key("git-pane-content").Style(ui.Style{Grow: 1, MinHeight: style.Px(0), Width: style.Fill})
		contentH := content.Bounds().H
		if contentH <= 0 {
			_, winH := c.Size()
			contentH = max(0, winH-HeaderHeight-diffHeaderHeight*2)
		}
		content.Children(func() {
			if scope != "all" {
				if modern {
					inspectorFollowSurface(s, ps.threadID, "review-follow-surface").Children(func() {
						renderDiffPanelBody(s)
					})
				} else {
					renderDiffPanelBody(s)
				}
				return
			}
			if !hasGit {
				inspectorFollowSurface(s, ps.threadID, "review-follow-surface").Children(func() {
					renderReviewPanelBody(s, dp)
				})
				return
			}
			if loading && state.WorkDir == "" {
				LoadingIndicator("git-pane-loading", "", IconMD)
				return
			}
			if state.WorkDir == "" {
				renderGitPaneNotRepoEmpty(s, ps.threadID)
				return
			}
			renderGitPaneAllScope(s, ps, dp, pane, contentH, modern)
		})
		if hasGit {
			renderGitPaneUndo(ps)
		}
	})
	if hasGit {
		renderGitPaneForceConfirm(ps)
		if ps.stash != nil {
			renderGitStashDialog(ps.stash)
		}
		renderGitPRCreateDialog(ps.prCreate)
		if gitPaneRemotesDialog != nil && ps.remotesOpen {
			gitPaneRemotesDialog(s, ps.threadID, &ps.remotesOpen)
		}
	}
}

func renderGitPaneFilterBar(s *chatState, ps *gitPaneState, dp *diffPanelState, state GitState, scope string, hasHist bool) {
	c := ui.Current()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if scope != "all" || !hasHist || state.WorkDir == "" {
		renderReviewScope(s, dp)
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		return
	}
	h := gitHistoryStateFor(ps)
	h.mu.Lock()
	searchOpen, search, all, path, writeIndicator := h.searchOpen, h.search, h.opts.All, h.opts.Path, h.writeIndicator
	h.mu.Unlock()
	closeSearch := func() { gitHistoryCloseSearch(ps, h) }
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if searchOpen && c.Shortcut(0, ui.KeyEscape) {
		closeSearch()
		searchOpen = false
	}
	if searchOpen {
		renderGitHistorySearchField(ps, h, search, closeSearch)
		renderGitHistoryFileChip(ps, h, path)
		renderGitHistoryScopeDropdown(ps, h, all)
		if writeIndicator {
			LoadingIndicator("git-history-writing", "", IconSM)
		}
		return
	}
	renderReviewScope(s, dp)
	// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	ui.Spacer().Style(ui.Style{Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
	renderGitHistoryFileChip(ps, h, path)
	renderGitHistorySearchButton(ps, h)
	renderGitHistoryScopeDropdown(ps, h, all)
	if writeIndicator {
		LoadingIndicator("git-history-writing", "", IconSM)
	}
}

func renderGitPaneCommentsStrip(s *chatState, dp *diffPanelState, tid string) {
	count, queueable, busy, show := reviewCommentsActionState(s, dp, tid)
	if !show {
		return
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("git-pane-comments-strip").
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			ControlLG), NoShrink: true, Padding: style.Pad(

			0, Space3), Borders: style.Pad(

			0, 0, Hairline, 0), BorderColor: ThemeBorder(), Background: ThemeAccent().Alpha(0.08), Align: style.Center}).
		Transition(motionCollapse()).
		Children(func() {
			renderReviewCommentsActionButton(s, dp, tid, count, queueable, busy)
		})
}

type gitTimelineRowKey string

func renderGitTimelineWipHead(tid string, files []ReviewFile, entries []git.StatusEntry, graphWidth float32, g *reviewGit, connectDown bool) {
	fileCount := len(files)
	if fileCount == 0 {
		fileCount = len(entries)
	}
	var totalAdd, totalDel int
	for _, f := range files {
		totalAdd += f.Additions
		totalDel += f.Deletions
	}
	ui.Row().Key("git-all-wip-head").Style(ui.Style{Width: style.Fill, Height: style.Px(RowHeight), Align: style.Stretch, Background: ThemeWindowBg()}).Children(func() {
		renderGitTimelineRailNode(graphWidth, ThemeWindowBg(), connectDown)
		ui.Row().Key("git-all-wip-head-content").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Height: style.Fill, Padding: style.Pad(0, Space2, 0, Space1), Gap: Space2, Align: style.Center, Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).Children(func() {
			ui.Text(locale.T("gitUncommitted")).Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fileCount > 0 {
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(locale.T("gitFilesCount", "count", fileCount)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if totalAdd > 0 {
				ui.Text("+" + strconv.Itoa(totalAdd)).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess(), NoShrink: true})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if totalDel > 0 {
				ui.Text("−" + strconv.Itoa(totalDel)).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), NoShrink: true})
			}
			ui.Spacer()
			if g != nil {
				groups := gitChangesGroups(entries)
				if len(groups[2].entries) > 0 {
					Button(ButtonOpts{
						Key:      "git-all-stage-all",
						Text:     locale.T("gitStageAll"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: g.busy,
						OnClick: func() {
							gitChangesRun(g.ps, g.st, "group:2", func(ctx context.Context) error {
								return g.client.GitStageFiles(ctx, tid, gitChangesPaths(groups[2].entries))
							})
						},
					})
				} else if len(groups[1].entries) > 0 {
					Button(ButtonOpts{
						Key:      "git-all-unstage-all",
						Text:     locale.T("gitUnstageAll"),
						Variant:  ButtonGhost,
						Size:     ControlXS,
						Disabled: g.busy,
						OnClick: func() {
							gitChangesRun(g.ps, g.st, "group:1", func(ctx context.Context) error {
								return g.client.GitUnstageFiles(ctx, tid, gitChangesPaths(groups[1].entries))
							})
						},
					})
				}
			}
		})
	})
}

func renderGitPaneAllScope(s *chatState, ps *gitPaneState, dp *diffPanelState, host ui.Element, contentH float32, modern bool) {
	c := ui.Current()
	tid := ps.threadID
	var g *reviewGit
	var detail, errMsg string
	var snapshot ReviewSnapshot
	if modern {
		diffPanelMu.Lock()
		needLoad := dp.threadID != tid || dp.requestGen == 0
		diffPanelMu.Unlock()
		if needLoad {
			s.loadDiff(tid, "")
		}
		diffPanelMu.Lock()
		diffLoading := dp.loading
		detail = dp.gitDetail
		snapshot = dp.snapshot
		errMsg = dp.err
		diffPanelMu.Unlock()
		g = reviewGitFor(s, "all")
		if g != nil {
			reviewGitSyncPaths(s, dp, g, tid, diffLoading)
		}
	}
	surface := inspectorFollowSurface(s, tid, "review-follow-surface")
	if g != nil && detail != "" && gitPaneDiffView != nil {
		surface.Children(func() {
			gitPaneDiffView(s, tid, g.ps, detail, false, func() {
				diffPanelMu.Lock()
				dp.gitDetail = ""
				diffPanelMu.Unlock()
				s.loadDiff(tid, "")
			})
		})
		return
	}

	h := gitHistoryStateFor(ps)
	histClient, hasHist := s.client.(gitHistoryClient)
	var branch string
	var width, height float32
	var mode, sha, blamePath string
	if hasHist {
		branch, width, height, mode, sha, blamePath = syncGitHistoryState(s, ps, h, histClient, surface, contentH)
	} else {
		width = surface.Bounds().W
		if width <= 0 {
			width = inspectorSession(s).Width
			if width <= 0 {
				width, _ = c.Size()
			}
		}
	}

	surface.Children(func() {
		if hasHist && mode == "blame" {
			renderGitHistoryBlamePane(s, tid, ps, h, blamePath)
			return
		}
		if hasHist && mode == "commit" && width < 640 {
			renderGitHistoryNarrowCommitPane(s, ps, h, histClient, sha)
			return
		}

		listPane := ui.Column().Key("git-all-timeline-pane").Style(ui.Style{Width: style.Fill, MinHeight: style.Px(0)})
		if hasHist && mode == "commit" {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			listPane.Height(max(RowHeight, height*.45)).Shrink(0)
		} else {
			// TODO(mygo 1.0): .Grow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			listPane.Grow(1)
		}
		listPane.Children(func() {
			ps.mu.Lock()
			entries := append([]git.StatusEntry(nil), ps.entries...)
			ps.mu.Unlock()
			showComposer := false
			if g != nil {
				g.st.mu.Lock()
				showComposer = len(entries) > 0 || g.st.amend || time.Now().Before(g.st.successUntil)
				g.st.mu.Unlock()
			}
			var files []ReviewFile
			if modern && errMsg == "" && snapshot.Unavailable == "" {
				files = snapshot.Files
			}
			hasStatusErr := modern && (errMsg != "" || snapshot.Unavailable != "")
			hasWorkspace := len(files) > 0 || showComposer || hasStatusErr

			var commits []git.LogCommit
			var graph []git.GraphRow
			var loading, indicator, reset, more bool
			var query string
			if hasHist {
				h.mu.Lock()
				commits, graph, loading, indicator, query, reset, more = h.commits, h.graph, h.loading, h.showLoading, h.opts.Query, h.resetList, h.more
				h.resetList = false
				h.mu.Unlock()
			}
			if reset {
				// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
				h.list = ui.ListState{}
				h.selected = -1
			}
			if !hasWorkspace && len(commits) == 0 {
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

			var nodeHeadRows, statusRowCount, composerRows int
			if hasWorkspace {
				nodeHeadRows = 1
			}
			if hasStatusErr && len(files) == 0 {
				statusRowCount = 1
			}
			if showComposer {
				composerRows = 1
			}
			filesOffset := nodeHeadRows + statusRowCount
			fileRowCount := 2 * len(files)
			composerOffset := filesOffset + fileRowCount
			commitOffset := composerOffset + composerRows
			totalRows := commitOffset + len(commits)
			graphWidth := gitGraphWidth(graph)

			if hasHist && len(commits) > 0 {
				h.list.Selected = &h.selected
				applyQuietChosen(&h.list)
			} else {
				h.list.Selected = nil
				h.selected = -1
			}
			h.list.Key = func(row int) any {
				switch {
				case nodeHeadRows == 1 && row == 0:
					return gitTimelineRowKey("wip-head")
				case statusRowCount == 1 && row == nodeHeadRows:
					return gitTimelineRowKey("wip-status")
				case row >= filesOffset && row < filesOffset+fileRowCount:
					rel := row - filesOffset
					return reviewRowKey{files[rel/2].Path, rel%2 == 1}
				case composerRows == 1 && row == composerOffset:
					return gitTimelineRowKey("composer")
				default:
					return commits[row-commitOffset].SHA
				}
			}
			h.list.Header = func(row int) bool {
				return row >= filesOffset && row < filesOffset+fileRowCount && (row-filesOffset)%2 == 0
			}
			h.list.Label = func(row int) string {
				switch {
				case nodeHeadRows == 1 && row == 0:
					return locale.T("gitUncommitted")
				case statusRowCount == 1 && row == nodeHeadRows:
					if errMsg != "" {
						return errMsg
					}
					return reviewUnavailableText(snapshot.Unavailable)
				case row >= filesOffset && row < filesOffset+fileRowCount:
					rel := row - filesOffset
					if rel%2 == 0 {
						return files[rel/2].Path
					}
					return ""
				case composerRows == 1 && row == composerOffset:
					return locale.T("gitCommitMessage")
				default:
					return commits[row-commitOffset].Subject
				}
			}
			if reduceMotion() {
				h.list.MoveAnimation = nil
			} else {
				h.list.MoveAnimation = &springGentle
			}

			var ctrl reviewCardsController
			if len(files) > 0 {
				ctrl = prepareReviewCards(s, dp, host, tid, snapshot, g, reviewHost{}, &h.list, filesOffset, graphWidth)
			}

			// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep h.list in a *ui.Signal and pass it
			list := ui.List(&h.list, totalRows, func(row int) {
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case nodeHeadRows == 1 && row == 0:
					renderGitTimelineWipHead(tid, files, entries, graphWidth, g, totalRows > 1)
				case statusRowCount == 1 && row == nodeHeadRows:
					ui.Row().Key("git-all-wip-status").Style(ui.Style{Width: style.Fill, Align: style.Stretch, Background: ThemeWindowBg()}).Children(func() {
						if composerRows == 1 || len(commits) > 0 {
							renderGitTimelineRailLine(graphWidth)
						} else {
							ui.Box().Style(ui.Style{Width: style.Px(graphWidth), NoShrink: true})
						}
						ui.Column().Key("git-all-wip-status-content").Style(ui.Style{Grow: 1, MinWidth: style.Px(0), Padding: style.Pad(Space3), Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).Children(func() {
							if errMsg != "" {
								renderDiffStatusState("review-error", IconOctagonAlert(), errMsg, "", func() { s.loadDiff(tid, "") })
							} else {
								renderDiffStatusState("review-unavailable", iconFileSearch, reviewUnavailableText(snapshot.Unavailable), "", nil)
							}
						})
					})
				case row >= filesOffset && row < filesOffset+fileRowCount:
					ctrl.renderRow(row - filesOffset)
				case composerRows == 1 && row == composerOffset:
					ui.Row().Key("git-all-composer-row").Style(ui.Style{Width: style.Fill, Align: style.Stretch, Background: ThemeWindowBg()}).Children(func() {
						renderGitTimelineRailLine(graphWidth)
						col := ui.Column().Key("git-all-composer-content").Style(ui.Style{Grow: 1, MinWidth: style.Px(0)})
						if len(commits) > 0 {
							// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							col.BorderWidth(0, 0, Hairline, 0).BorderColor(ThemeBorder())
						}
						col.Children(func() {
							renderGitCommitComposerCard(s, tid, g.ps, host)
						})
					})
				default:
					j := row - commitOffset
					renderGitHistoryRow(s, ps, h, histClient, branch, width, graphWidth, commits[j], graph[j], row == h.selected, j == 0 && hasWorkspace)
				}
			}).Key("git-all-timeline").
				Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0)})

			if h.selected >= 0 && h.selected < commitOffset {
				h.selected = -1
				// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
				c.Invalidate()
			}
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if hasHist && list.Submitted() && h.selected >= commitOffset && h.selected < commitOffset+len(commits) {
				openGitCommitDetail(ps, commits[h.selected-commitOffset].SHA)
			}
			if hasHist {
				_, last := h.list.Visible()
				if more && !loading && len(commits) > 0 && last >= commitOffset+len(commits)-20 {
					h.load(ps, histClient, false)
				}
				if indicator {
					LoadingIndicator("git-history-more", "", IconSM)
				}
			}
		})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if hasHist && mode == "commit" {
			ui.Column().Key("git-history-detail-pane").Style(ui.Style{Width: style.Fill, Grow: 1, MinHeight: style.Px(0), Borders: style.Pad(Hairline, 0, 0, 0), BorderColor: ThemeBorder()}).Children(func() { renderGitHistoryDetail(s, ps, h, histClient) })
		}
	})

	if hasHist {
		renderGitHistoryDialog(s, ps, h, histClient)
	}
	if g != nil {
		renderGitChangesDialogsFor(s, tid, g.ps)
	}
}

func renderGitSyncSpin() {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if reduceMotion() {
		ui.Icon(IconRefreshCw()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM)})
		return
	}
	color := style.Palette.Text
	ui.Box().Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM)}).Draw(func(p *ui.Painter, r ui.Rect) {
		angle := float32(p.Now().UnixNano()%int64(4*DurBase)) / float32(4*DurBase) * 360
		p.Transform(ui.Rotation(angle), r.X+r.W/2, r.Y+r.H/2, func() {
			p.Icon(IconRefreshCw(), r, color)
		})
		p.AnimationFrameRate(30)
	})
}

// gitPaneMenuWidth 是 Git 面板更多菜单的固定列宽，能放下最长的「合并子代理改动（PR）」/「Merge Bee Changes (PR)」。
const gitPaneMenuWidth = 248

func renderGitPaneToolbar(s *chatState, ps *gitPaneState, state GitState, width float32) {
	c := ui.Current()
	ui.Row().Key("git-pane-toolbar").Style(ui.Style{Width: style.Fill, Height: style.Px(diffHeaderHeight), NoShrink: true, Padding: style.Pad(0, Space3), Gap: Space2, Align: style.Center, Borders: style.Pad(0, 0, Hairline, 0), BorderColor: ThemeBorder()}).Children(func() {
		branch := state.Branch
		if state.Detached {
			branch = state.Head
			if len(branch) > 7 {
				branch = branch[:7]
			}
		}
		if branch == "" {
			branch = "Git"
		}
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		btn := ui.ButtonBase().Key("git-pane-branch-btn").Label(branch).Style(ui.Style{Height: style.Px(ControlMD), Padding: style.Pad(0, Space2), Radius: RadiusSM, MaxWidth: style.Px(width * 0.4), MinWidth: style.Px(0), Gap: Space2, Align: style.Center}).Shrink(1).Transition(motionFeedback())
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(btn, "git-pane-branch-press", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(scale, scale)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if btn.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeHover())
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if btn.Clicked() && gitPaneBranchPopover != nil {
			openBranchPopover(s, ps.threadID)
			ps.branchOpen = true
			s.invalidate()
		}
		btn.Children(func() {
			ui.Icon(IconGitBranch()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(branch).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1)
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if state.HasUpstream {
				if state.Ahead > 0 {
					ui.Textf("↑%d", state.Ahead).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSuccess()})
				}
				if state.Behind > 0 {
					ui.Textf("↓%d", state.Behind).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeWarning()})
				}
			}
		})
		// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
		appPopover(btn, &ps.branchOpen, nil, func() {
			if gitPaneBranchPopover != nil {
				gitPaneBranchPopover(s, ps.threadID, width, &ps.branchOpen)
			}
		})
		ui.Spacer()
		dp := getDiffPanelState(s)
		var diffLoading bool
		var turnID string
		scope := "all"
		if dp != nil {
			diffPanelMu.Lock()
			diffLoading = dp.loading
			turnID = dp.turnID
			scope = gitPaneCurrentScopeLocked(dp)
			diffPanelMu.Unlock()
		}
		ps.mu.Lock()
		syncing := ps.syncing
		ps.mu.Unlock()
		busy := syncing || diffLoading
		label, action := gitPaneSyncAction(state)
		iconOnly := state.WorkDir == "" || state.Detached || action == "fetch"
		btnLabel, tip := label, label
		if iconOnly {
			btnLabel, tip = locale.T("gitRefresh"), locale.T("gitRefresh")
		}
		disabled := !busy && state.WorkDir == ""
		if state.WorkDir == "" && !busy {
			tip = locale.T("gitStatusUnavailable")
		}
		b := ui.ButtonBase().Key("git-pane-sync").Label(btnLabel).Tooltip(tip).Style(ui.Style{Height: style.Px(ControlMD), Padding: style.Pad(0, Space2), Radius: RadiusSM, Gap: Space1, Align: style.Center}).Disabled(disabled).Transition(motionFeedback())
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale = motionPressScale(b, "git-pane-sync-press", !disabled && b.Pressed())
		b.Scale(scale, scale)
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if b.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			b.Background(ThemeHover())
		}
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		stop := busy && b.Hovered()
		if busy {
			b.Label(locale.T("gitStop")).Tooltip(locale.T("gitStop"))
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		if b.Clicked() && !disabled {
			if busy {
				ps.stopSyncAndRefresh(s, dp)
			} else if state.Detached {
				s.loadDiff(ps.threadID, turnID)
				ps.requestRefresh()
			} else if action == "fetch" {
				s.loadDiff(ps.threadID, turnID)
				ps.requestRefresh()
				ps.run("fetch")
			} else {
				ps.run(action)
			}
		}
		b.Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case stop:
				ui.Icon(IconSquare()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM)})
			case busy:
				renderGitSyncSpin()
			default:
				ui.Icon(IconRefreshCw()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM)})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if width >= KanbanBoardPaneMinWidth {
				switch {
				case stop:
					ui.Text(locale.T("gitStop")).Style(ui.Style{FontSize: uiFont(TypeFootnote)})
				case busy:
					text := locale.T("gitRefreshing")
					if syncing && !iconOnly {
						text = label
					}
					ui.Text(text).Style(ui.Style{FontSize: uiFont(TypeFootnote)})
				case !iconOnly:
					ui.Text(label).Style(ui.Style{FontSize: uiFont(TypeFootnote)})
				}
			}
		})
		more := IconButton(IconButtonProps{Key: "git-pane-more", Icon: IconMoreHorizontal(), Label: locale.T("gitMoreActions"), Tooltip: locale.T("gitMoreActions"), Variant: ButtonGhost, Size: ControlMD, OnClick: func() { ps.menuOpen = true; s.invalidate() }})
		// TODO(mygo 1.0): appPopover no longer takes a context: give the key to the element it makes with .Key
		appPopover(more, &ps.menuOpen, func() {
			s.cancelPushPRConfirm()
			ps.turnsOpen = false
		}, func() {
			repoURL := normalizeGitRemoteURL(state.RemoteURL)
			hs := getChatHeaderState(s)
			chatHeaderMu.Lock()
			pushBusy, pushConfirm := hs.pushBusy, hs.pushConfirm
			chatHeaderMu.Unlock()
			swarmPanelMu.Lock()
			canMergeBees := false
			if swarm := swarmPanelStates[ps.owner]; swarm != nil {
				canMergeBees = gitPaneHasUnmergedBees(ps.threadID, swarm.state)
			}
			swarmPanelMu.Unlock()
			_, modern := s.client.(reviewClient)
			var reviewData reviewHeaderMenuData
			if modern && dp != nil {
				reviewData = buildReviewHeaderMenuData(s, dp, ps.threadID, reviewTurns(s), turnID, scope)
			}
			_, winH := c.Size()
			popoverCard(ui.Column().Key("git-pane-menu").Style(ui.Style{Width: style.Px(gitPaneMenuWidth)})).Style(ui.Style{Padding: style.Pad(Space1), Gap: Space0}).Children(func() {
				// 菜单项左对齐，按刷新与同步、视图与轮次、暂存与贮藏、PR、仓库分组，组间用细分隔线；禁用时保留原因提示。
				option := func(key, label string, blocked, checked, danger bool, tip string, onClick func()) {
					el := menuRow(menuRowProps{
						Key:      "git-pane-menu-" + key,
						Label:    label,
						Title:    label,
						Checked:  checked,
						Danger:   danger,
						Disabled: blocked,
						OnClick: func() {
							ps.menuOpen = false
							ps.turnsOpen = false
							s.cancelPushPRConfirm()
							onClick()
						},
					})
					if tip != "" {
						el.Tooltip(tip)
					}
				}
				ui.ScrollView().Key("git-pane-menu-scroll").Style(ui.Style{MaxHeight: style.Px(max(120, winH-80)), Width: style.Fill}).Children(func() {
					ui.Column().Key("git-pane-menu-rows").Style(ui.Style{Width: style.Fill, Gap: Space0}).FocusGroup(ui.Vertical).Children(func() {
						// 1. 刷新与同步
						option("refresh", locale.T("gitRefreshChanges"), ps.threadID == "", false, false, "", func() {
							s.loadDiff(ps.threadID, turnID)
							ps.requestRefresh()
						})
						syncTip := ""
						switch {
						case syncing:
							syncTip = locale.T("gitOpInProgress")
						case state.WorkDir == "":
							syncTip = locale.T("gitStatusUnavailable")
						case state.Detached:
							syncTip = locale.T("gitDetachedHeadDisabled")
						}
						option("fetch", locale.T("gitFetch"), syncTip != "", false, false, syncTip, func() { ps.run("fetch") })
						option("pull", locale.T("gitPull"), syncTip != "", false, false, syncTip, func() { ps.run("pull") })
						option("force", locale.T("gitForcePushDots"), syncTip != "", false, false, syncTip, func() {
							ps.mu.Lock()
							ps.forceBranch, ps.forceOpen = state.Branch, true
							ps.mu.Unlock()
							s.invalidate()
						})

						// 2. 视图与轮次
						if modern && dp != nil {
							gitMenuDivider()
							for _, it := range reviewData.viewItems {
								it := it
								tip := ""
								if it.disabled {
									tip = it.tooltip
								}
								option(it.key, it.label, it.disabled, it.checked, it.danger, tip, it.onClick)
							}
							if len(reviewData.turns) > 0 {
								currentTurn := locale.T("gitLatestTurn")
								for _, opt := range reviewData.turns {
									if opt.checked {
										currentTurn = opt.label
										break
									}
								}
								menuRow(menuRowProps{
									Key:      "git-pane-menu-turns",
									Label:    locale.T("gitTurns"),
									Title:    locale.T("gitTurns"),
									Trailing: currentTurn + " ▸",
									OnClick: func() {
										ps.menuOpen = true
										ps.turnsOpen = !ps.turnsOpen
										s.invalidate()
									},
								})
								if ps.turnsOpen {
									for i, opt := range reviewData.turns {
										opt := opt
										option(fmt.Sprintf("turn-%d", i), opt.label, false, opt.checked, false, "", opt.onClick)
									}
								}
							}
						}

						// 3. 暂存与贮藏
						gitMenuDivider()
						for _, it := range reviewData.stageItems {
							it := it
							option(it.key, it.label, it.disabled, it.checked, it.danger, "", it.onClick)
						}
						stashTip := ""
						switch {
						case syncing:
							stashTip = locale.T("gitOpInProgress")
						case state.WorkDir == "":
							stashTip = locale.T("gitStatusUnavailable")
						}
						option("stash", locale.T("gitStashDots"), stashTip != "", false, false, stashTip, func() {
							if ps.stash == nil {
								ps.stash = &gitStashDialog{s: s, threadID: ps.threadID, confirmAt: -1}
							}
							ps.stash.openStashDialog()
						})
						if it := reviewData.discardAll; it != nil {
							option(it.key, it.label, it.disabled, it.checked, it.danger, "", it.onClick)
						}

						// 4. PR
						gitMenuDivider()
						prTip := ""
						if repoURL == "" {
							prTip = locale.T("gitNoRemoteURL")
						}
						option("pr-create", locale.T("gitCreatePRDots"), prTip != "", false, false, prTip, func() {
							openGitPRCreateDialog(s, ps.threadID)
							s.invalidate()
						})
						if canMergeBees {
							mergeTip := ""
							if syncing || pushBusy || state.WorkDir == "" || state.Detached {
								mergeTip = locale.T("gitOpOrBranchUnavailable")
							}
							option("push-pr", locale.T("gitMergeBeesPR"), mergeTip != "", false, false, mergeTip, func() {
								ps.menuOpen = true
								s.requestPushPRConfirm()
								s.invalidate()
							})
						}
						option("pr-view", locale.T("gitViewPRDots"), false, false, false, "", func() {
							s.openGitPRDialog()
							s.invalidate()
						})

						// 5. 仓库
						showRepo, showRemotes := repoURL != "", gitPaneRemotesDialog != nil
						if showRepo || showRemotes {
							gitMenuDivider()
							if showRepo {
								option("repo", locale.T("gitOpenRepo"), false, false, false, "", func() {
									c.OpenURL(repoURL)
									s.invalidate()
								})
							}
							if showRemotes {
								option("remotes", locale.T("gitRemotesDots"), false, false, false, "", func() {
									ps.remotesOpen = true
									s.invalidate()
								})
							}
						}
					})
				})
				if pushConfirm {
					renderGitPushPRConfirm(s, state)
				}
			})
		})
	})
}

func gitPaneOpTitle(op git.OpState) string {
	title := ""
	switch op.Kind {
	case git.OpRebase:
		title = locale.T("gitOpRebasing", "branch", op.Branch)
		if op.Onto != "" {
			title = locale.T("gitOpRebasingOnto", "branch", op.Branch, "onto", op.Onto)
		}
	case git.OpMerge:
		title = locale.T("gitOpMerging", "onto", op.Onto)
	case git.OpCherryPick:
		title = locale.T("gitOpCherryPicking")
	case git.OpRevert:
		title = locale.T("gitOpReverting")
	}
	if op.Total > 0 {
		title += fmt.Sprintf(" · %d/%d", op.Step, op.Total)
	}
	return title
}

// gitPaneAIResolvePrompt 生成交给 AI 的冲突解决草稿：列出全部冲突文件，并要求只解决冲突、不推进操作。
func gitPaneAIResolvePrompt(conflicts []git.ConflictFile) string {
	var b strings.Builder
	b.WriteString("请解决以下文件的 Git 冲突，保留双方意图，删除所有冲突标记（<<<<<<<、=======、>>>>>>>），解决后用 git add 标记已解决。不要执行 merge --continue、commit 或 push，我会检查后再继续。\n\n")
	for _, file := range conflicts {
		b.WriteString("- " + file.Path + "\n")
	}
	return b.String()
}

func renderGitPaneOpBanner(s *chatState, ps *gitPaneState) {
	ps.mu.Lock()
	op, syncing := ps.op, ps.syncing
	ps.mu.Unlock()
	if op.Kind == "" {
		return
	}
	busy := gitPaneAgentBusy(s, ps.threadID)
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("git-pane-op-banner").Style(ui.Style{Width: style.Fill, Height: style.Px(ControlLG), NoShrink: true, Radius: RadiusMD, Background: ThemeWarning().Alpha(0.12), Padding: style.Pad(0, Space3), Gap: Space2, Align: style.Center}).Transition(motionCollapse()).Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(gitPaneOpTitle(op)).Style(ui.Style{FontSize: uiFont(TypeFootnote), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		if len(op.Conflicts) > 0 {
			Button(ButtonOpts{Key: "git-pane-op-conflicts", Text: locale.T("gitConflictsBadge", "count", len(op.Conflicts)), Variant: ButtonGhost, Size: ControlSM, OnClick: func() {
				openReviewUncommitted(s, op.Conflicts[0].Path)
			}})
			// 禁用条件与「中止」一致：Git 操作进行中或 Agent 正在修改工作区。
			tip := ""
			if syncing {
				tip = locale.T("gitOpInProgress")
			}
			if busy {
				tip = locale.T("gitAgentBusy")
			}
			Button(ButtonOpts{Key: "git-pane-op-ai-resolve", Text: locale.T("gitResolveWithAI"), Variant: ButtonGhost, Size: ControlSM, Disabled: syncing || busy, Tooltip: tip, OnClick: func() {
				s.sendDraft(ps.threadID, gitPaneAIResolvePrompt(op.Conflicts))
			}})
		}
		for _, item := range []struct{ label, action string }{{locale.T("gitAbort"), "abort"}, {locale.T("gitSkip"), "skip"}, {locale.T("gitContinue"), "continue"}} {
			item := item
			if item.action == "skip" && op.Kind == git.OpMerge {
				continue
			}
			disabled := syncing || busy
			tip := ""
			if syncing {
				tip = locale.T("gitOpInProgress")
			}
			variant := ButtonGhost
			if item.action == "continue" {
				if len(op.Conflicts) > 0 {
					disabled = true
					tip = locale.T("gitConflictsRemaining", "count", len(op.Conflicts))
				} else {
					variant = ButtonPrimary
				}
			}
			if busy {
				tip = locale.T("gitAgentBusy")
			}
			Button(ButtonOpts{Key: "git-pane-op-" + item.action, Text: item.label, Size: ControlSM, Variant: variant, Disabled: disabled, Tooltip: tip, OnClick: func() { ps.run(item.action) }})
		}
	})
}

func renderGitPaneFailure(ps *gitPaneState) {
	ps.mu.Lock()
	failure, syncing := ps.failure, ps.syncing
	ps.mu.Unlock()
	if failure == nil || failure.Kind == git.FailureCanceled {
		return
	}
	tip := ""
	if syncing {
		tip = locale.T("gitOpInProgress")
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Column().Key("git-pane-error").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3), Gap: Space2, Radius: RadiusMD, Background: ThemeDanger().Alpha(0.12)}).Transition(motionCollapse()).Children(func() {
		ui.Row().Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(failure.Title).Style(ui.Style{FontSize: uiFont(TypeBody), Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
			Button(ButtonOpts{Text: locale.T("gitDetails"), Variant: ButtonGhost, Size: ControlSM, OnClick: func() {
				ps.detailOpen = !ps.detailOpen
				if ps.owner != nil {
					ps.owner.invalidate()
				}
			}})
			IconButton(IconButtonProps{Icon: IconX(), Label: locale.T("gitDismissError"), Size: ControlSM, Variant: ButtonGhost, OnClick: func() { ps.fail(nil) }})
		})
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch failure.Kind {
		case git.FailureDiverged:
			ui.Row().Style(ui.Style{Gap: Space2}).Children(func() {
				Button(ButtonOpts{Text: locale.T("gitPullRebase"), Variant: ButtonSecondary, Disabled: syncing, Tooltip: tip, OnClick: func() { ps.run("rebase") }})
				Button(ButtonOpts{Text: locale.T("gitPullMerge"), Variant: ButtonSecondary, Disabled: syncing, Tooltip: tip, OnClick: func() { ps.run("merge") }})
			})
		case git.FailureNoUpstream:
			Button(ButtonOpts{Text: locale.T("gitPublish"), Variant: ButtonSecondary, Disabled: syncing, Tooltip: tip, OnClick: func() { ps.run("push") }})
		case git.FailureRejected:
			Button(ButtonOpts{Text: locale.T("gitPullAndRetry"), Variant: ButtonSecondary, Disabled: syncing, Tooltip: tip, OnClick: func() { ps.run("retry") }})
		case git.FailureLease:
			Button(ButtonOpts{Text: locale.T("gitForcePushDots"), Variant: ButtonSecondary, Disabled: syncing, Tooltip: tip, OnClick: func() {
				ps.mu.Lock()
				ps.forceBranch, ps.forceOpen = ps.state.Branch, true
				ps.mu.Unlock()
				if ps.owner != nil {
					ps.owner.invalidate()
				}
			}})
		default:
			if failure.Hint != "" {
				ui.Text(failure.Hint).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			}
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ps.detailOpen {
			ui.ScrollView().Key("git-pane-error-detail").Style(ui.Style{Width: style.Fill, MaxHeight: style.Px(inspectorDefaultWidth)}).Children(func() {
				ui.Text(failure.Detail).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCode)}).Selectable()
			})
		}
	})
}

func renderGitPaneSwitchStash(ps *gitPaneState) {
	ps.mu.Lock()
	entry, syncing := ps.switchStash, ps.syncing
	ps.mu.Unlock()
	if entry == nil {
		return
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("git-pane-switch-stash").Style(ui.Style{Width: style.Fill, Height: style.Px(ControlLG), NoShrink: true, Padding: style.Pad(0, Space3), Gap: Space2, Align: style.Center, Background: ThemeSelected()}).Transition(motionCollapse()).Children(func() {
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(locale.T("gitSwitchStashBanner")).Style(ui.Style{FontSize: uiFont(TypeFootnote), Grow: 1, MinWidth: style.Px(0)}).Shrink(1)
		Button(ButtonOpts{Text: locale.T("gitRestore"), Variant: ButtonGhost, Size: ControlSM, Disabled: syncing, OnClick: func() { ps.run("restore-switch-stash") }})
	})
}

func renderGitPaneForceConfirm(ps *gitPaneState) {
	ps.mu.Lock()
	blocked := ps.syncing || ps.state.Detached || ps.state.Branch != ps.forceBranch
	open, branch := ps.forceOpen, ps.forceBranch
	ps.mu.Unlock()
	tip := ""
	if blocked {
		tip = locale.T("gitOpOrBranchChanged")
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             "git-pane-force-dialog",
		Open:            open,
		Tone:            ConfirmDanger,
		Title:           locale.T("gitForcePushConfirmTitle", "branch", branch),
		ConfirmLabel:    locale.T("gitForcePush"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		ConfirmDisabled: blocked,
		ConfirmTooltip:  tip,
		OnConfirm: func() {
			ps.mu.Lock()
			ps.forceOpen = false
			ps.mu.Unlock()
			if ps.owner != nil {
				ps.owner.invalidate()
			}
			ps.run("force")
		},
		OnCancel: func() {
			ps.mu.Lock()
			ps.forceOpen = false
			ps.mu.Unlock()
			if ps.owner != nil {
				ps.owner.invalidate()
			}
		},
	})
}

func renderGitPaneUndo(ps *gitPaneState) {
	ps.mu.Lock()
	label, snap, syncing := ps.undoLabel, ps.undoSnap, ps.syncing
	ps.mu.Unlock()
	if snap == nil {
		return
	}
	tip := ""
	if syncing {
		tip = locale.T("gitOpInProgress")
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("git-pane-undo").Style(ui.Style{Width: style.Fill, Padding: style.Pad(Space3), Gap: Space2, Align: style.Center, Background: ThemeSelected()}).Transition(motionCollapse()).Children(func() {
		ui.Text(label + " ·").Style(ui.Style{FontSize: uiFont(TypeFootnote)})
		Button(ButtonOpts{Text: locale.T("gitUndo"), Variant: ButtonGhost, Size: ControlSM, Disabled: syncing, Tooltip: tip, OnClick: func() { ps.run("undo") }})
	})
}

func renderGitPaneEmpty(title string, icon *ui.SVG) {
	ui.Column().Key("git-pane-empty").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space3}).Children(func() {
		EmptyState(EmptyStateProps{Icon: icon, Title: title})
	})
}

func renderGitPaneNotRepoEmpty(s *chatState, threadID string) {
	ui.Column().Key("git-pane-empty").Style(ui.Style{Width: style.Fill, Height: style.Fill, Align: style.Center, Justify: style.Center, Gap: Space3}).Children(func() {
		var action func()
		if canGitInit(s) {
			initBusy := isGitInitBusy(s, threadID)
			threadRunning := s != nil && s.isThreadRunning(threadID)
			tooltip := ""
			if threadRunning {
				tooltip = locale.T("gitInitChatRunningTip")
			}
			btnText := locale.T("gitInitAction")
			if initBusy {
				btnText = locale.T("gitInitBusy")
			}
			action = func() {
				Button(ButtonOpts{
					Key:      "git-pane-init-btn",
					Text:     btnText,
					Icon:     IconPlus(),
					Variant:  ButtonPrimary,
					Size:     ControlSM,
					Disabled: threadRunning,
					Loading:  initBusy,
					Tooltip:  tooltip,
					OnClick: func() {
						startGitInit(s, threadID)
					},
				})
			}
		}
		EmptyState(EmptyStateProps{Icon: IconGitBranch(), Title: locale.T("gitNotRepoDir"), Action: action})
	})
}
