package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"reflect"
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
var gitPaneBranchPopover func(s *chatState, threadID string, width float32, open *ui.Signal[bool])

// 远端弹窗由远端模块接入。
var gitPaneRemotesDialog func(s *chatState, threadID string, open *ui.Signal[bool])

var gitPaneTimelineRowRenderHook func(string)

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
	mu        sync.Mutex
	owner     *chatState
	uiContext *ui.Context
	threadID  string
	state     GitState
	entries   []git.StatusEntry
	op        git.OpState
	// pathsSig 是最近一次状态里 HEAD 与改动路径的签名，改动面板据此在提交推进或文件增删时重取「未提交」。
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
	branchOpenSig, menuOpenSig, turnsOpenSig               *ui.Signal[bool]
	remotesOpenSig                                         *ui.Signal[bool]
	viewSeq                                                map[string]uint64
	viewSig                                                map[string]*ui.Signal[uint64]
	paneSnapshotSig                                        *ui.Signal[gitPaneSnapshot]
}

type gitPaneSnapshot struct {
	state       GitState
	entries     []git.StatusEntry
	op          git.OpState
	syncing     bool
	progress    git.Progress
	failure     *git.Failure
	switchStash *git.StashEntry
	loading     bool
	forceOpen   bool
	forceBranch string
	detailOpen  bool
	undoLabel   string
	undoSnap    *git.Snapshot
}

func gitPaneSnapshotLocked(ps *gitPaneState) gitPaneSnapshot {
	snapshot := gitPaneSnapshot{
		state: ps.state, entries: append([]git.StatusEntry(nil), ps.entries...), op: ps.op,
		syncing: ps.syncing, progress: ps.progress, loading: ps.loading, forceOpen: ps.forceOpen,
		forceBranch: ps.forceBranch, detailOpen: ps.detailOpen, undoLabel: ps.undoLabel, undoSnap: ps.undoSnap,
	}
	if ps.failure != nil {
		failure := *ps.failure
		snapshot.failure = &failure
	}
	if ps.switchStash != nil {
		stash := *ps.switchStash
		snapshot.switchStash = &stash
	}
	return snapshot
}

func gitPaneSnapshotEqual(a, b gitPaneSnapshot) bool { return reflect.DeepEqual(a, b) }

func gitPaneSnapshotSignal(ps *gitPaneState) *ui.Signal[gitPaneSnapshot] {
	if ps == nil {
		return ui.NewSignalFunc(gitPaneSnapshot{}, gitPaneSnapshotEqual)
	}
	ps.mu.Lock()
	if ps.paneSnapshotSig == nil {
		ps.paneSnapshotSig = ui.NewSignalFunc(gitPaneSnapshotLocked(ps), gitPaneSnapshotEqual)
		ps.areaSignalLocked("pane")
	}
	sig := ps.paneSnapshotSig
	ps.mu.Unlock()
	return sig
}

func gitPaneAreaSignal(s *chatState, area string) *ui.Signal[uint64] {
	ps := getGitPaneState(s)
	if ps == nil {
		return ui.NewSignal(uint64(0))
	}
	ps.mu.Lock()
	sig := ps.areaSignalLocked(area)
	ps.mu.Unlock()
	return sig
}

func (ps *gitPaneState) areaSignalLocked(area string) *ui.Signal[uint64] {
	if ps.viewSig == nil {
		ps.viewSig = make(map[string]*ui.Signal[uint64])
		ps.viewSeq = make(map[string]uint64)
	}
	sig := ps.viewSig[area]
	if sig == nil {
		sig = ui.NewSignal(uint64(0))
		ps.viewSig[area] = sig
	}
	return sig
}

func bindGitPaneStateContext(s *chatState, ps *gitPaneState, c *ui.Context) {
	if c == nil {
		return
	}
	if s != nil {
		s.bindUIContext(c)
	}
	if ps == nil {
		return
	}
	transient := isTransientUIContext(c)
	ps.mu.Lock()
	if !transient || ps.uiContext == nil {
		ps.uiContext = c
	}
	ps.mu.Unlock()
}

func bindGitPaneUIContext(s *chatState, c *ui.Context) {
	if s == nil || c == nil {
		return
	}
	bindGitPaneStateContext(s, getGitPaneState(s), c)
}

func publishGitPaneArea(ps *gitPaneState, area string) {
	publishGitPaneAreaInContext(ps, area, nil)
}

func publishGitPaneAreaInContext(ps *gitPaneState, area string, ctx *ui.Context) {
	if ps == nil || ps.owner == nil {
		return
	}
	ps.mu.Lock()
	if ps.disposed || ps.viewSig == nil || ps.viewSig[area] == nil {
		ps.mu.Unlock()
		return
	}
	ps.viewSeq[area]++
	seq, sig := ps.viewSeq[area], ps.viewSig[area]
	var snapshotSig *ui.Signal[gitPaneSnapshot]
	var snapshot gitPaneSnapshot
	if area == "pane" && ps.paneSnapshotSig != nil {
		snapshotSig = ps.paneSnapshotSig
		snapshot = gitPaneSnapshotLocked(ps)
	}
	ps.mu.Unlock()
	if ctx == nil {
		ps.mu.Lock()
		ctx = ps.uiContext
		ps.mu.Unlock()
	}
	postFileManagerUI(ps.owner, ctx, func() {
		ps.mu.Lock()
		latest := !ps.disposed && ps.viewSeq[area] == seq && ps.viewSig[area] == sig
		ps.mu.Unlock()
		if latest {
			if snapshotSig != nil {
				snapshotSig.Set(snapshot)
			}
			sig.Set(seq)
		}
	})
}

func invalidateGitPane(ps *gitPaneState) {
	invalidateGitPaneAreaFor(ps, "pane")
}

func invalidateGitPaneAreaFor(ps *gitPaneState, area string) {
	if ps == nil || ps.owner == nil {
		return
	}
	publishGitPaneArea(ps, area)
	ps.owner.invalidate()
}

func invalidateGitPaneState(s *chatState) {
	invalidateGitPaneArea(s, "pane")
}

func invalidateGitPaneArea(s *chatState, area string) {
	if s == nil {
		return
	}
	ps := getGitPaneState(s)
	if ps == nil {
		s.invalidate()
		return
	}
	publishGitPaneArea(ps, area)
	s.invalidate()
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
		slot.Git = &gitPaneState{
			owner:          s,
			threadID:       s.selectedThreadID,
			progress:       git.Progress{Percent: -1},
			branchOpenSig:  ui.NewSignal(false),
			menuOpenSig:    ui.NewSignal(false),
			turnsOpenSig:   ui.NewSignal(false),
			remotesOpenSig: ui.NewSignal(false),
		}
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
	invalidateGitPaneAreaFor(ps, "pane")
}

func gitPanePathsSig(head string, entries []git.StatusEntry) string {
	return head + "\x01" + strings.Join(gitChangesPaths(entries), "\x00")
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
			invalidateGitPaneAreaFor(ps, "pane")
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
				ps.pathsSig = gitPanePathsSig(state.Head, entries)
			}
			if errors.Is(err, git.ErrNotRepo) {
				ps.state, ps.entries, ps.op = GitState{}, nil, git.OpState{}
				ps.switchStash = nil
				ps.pathsSig = ""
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
		invalidateGitPaneAreaFor(ps, "pane")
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
		invalidateGitPaneAreaFor(ps, "pane")
	})
	ps.mu.Unlock()
	invalidateGitPaneAreaFor(ps, "pane")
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
	publishHeaderGitSyncing(ps.owner)
	invalidateGitPaneAreaFor(ps, "pane")
	go func() {
		defer cancel()
		ctx = git.WithProgress(ctx, func(p git.Progress) {
			ps.mu.Lock()
			ps.progress = p
			ps.mu.Unlock()
			invalidateGitPaneAreaFor(ps, "pane")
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
		publishHeaderGitSyncing(ps.owner)
		if err == nil && toast != "" {
			ps.owner.setToast(toast)
		}
		ps.owner.gitChanged(ps.threadID)
		invalidateGitPaneAreaFor(ps, "pane")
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
	bindGitPaneUIContext(s, c)
	syncRoot := func() string {
		if s == nil {
			return "nil"
		}
		ps := getGitPaneState(s)
		if ps == nil {
			return "nil"
		}
		if ps.threadID == "" {
			return "empty-thread"
		}
		dp := getDiffPanelState(s)
		if dp == nil {
			return "nil-dp"
		}
		diffPanelMu.Lock()
		if dp.scope == "" {
			dp.scope = "all"
		}
		scope := reviewScope(dp.scope)
		hasLoadedReview := dp.requestGen > 0
		diffPanelMu.Unlock()
		_, hasGit := s.client.(gitPaneClient)
		_, modern := s.client.(reviewClient)
		if !hasGit && scope == "all" && !(modern && hasLoadedReview) {
			return "no-git"
		}
		return fmt.Sprintf("main:%s:%p:%v:%v", ps.threadID, ps, hasGit, modern)
	}

	rootKeySig := ui.NewSignal(syncRoot())
	if s != nil {
		ui.Watch(func() uint64 {
			return gitPaneAreaSignal(s, "pane").Get()
		}, func(_, _ uint64) {
			rootKeySig.Set(syncRoot())
		})
	}

	ui.DynamicOn(rootKeySig.Get, func(rk string) {
		switch rk {
		case "nil":
			return
		case "empty-thread":
			renderGitPaneEmpty(locale.T("gitNoChatSelected"), IconGitBranch())
			return
		case "no-git":
			renderGitPaneEmpty("Git", IconGitBranch())
			return
		}
		ps := getGitPaneState(s)
		dp := getDiffPanelState(s)
		if ps == nil || dp == nil {
			return
		}
		_, hasGit := s.client.(gitPaneClient)
		_, modern := s.client.(reviewClient)
		_, hasHist := s.client.(gitHistoryClient)
		if hasGit {
			ps.setVisible(true)
		}

		initWidth := float32(0)
		if is := inspectorSession(s); is != nil && is.Width > 0 {
			initWidth = is.Width
		}
		widthSig := ui.NewSignal(initWidth)
		contentHSig := ui.NewSignal(float32(0))
		notRepoSig := ui.NewSignal(false)
		showProgressSig := ui.NewSignal(false)
		progressRatioSig := ui.NewSignal(float32(0))
		scopeSig := ui.NewSignal("all")
		workDirSig := ui.NewSignal("")
		loadingSig := ui.NewSignal(false)
		turnIDSig := ui.NewSignal("")
		diffLoadingSig := ui.NewSignal(false)

		syncPane := func() {
			diffPanelMu.Lock()
			if dp.scope == "" {
				dp.scope = "all"
			}
			scope := reviewScope(dp.scope)
			turnID := dp.turnID
			diffLoading := dp.loading
			diffPanelMu.Unlock()
			scopeSig.Set(scope)
			turnIDSig.Set(turnID)
			diffLoadingSig.Set(diffLoading)

			var snapshot gitPaneSnapshot
			ps.mu.Lock()
			snapshot = gitPaneSnapshotLocked(ps)
			ps.mu.Unlock()
			if hasGit {
				workDirSig.Set(snapshot.state.WorkDir)
				loadingSig.Set(snapshot.loading || diffLoading)
				notRepoSig.Set(hasGit && scope == "all" && !snapshot.loading && !diffLoading && snapshot.state.WorkDir == "")
				showProgressSig.Set(snapshot.syncing && snapshot.progress.Percent >= 0)
				if snapshot.progress.Percent >= 0 {
					progressRatioSig.Set(float32(snapshot.progress.Percent) / 100)
				} else {
					progressRatioSig.Set(0)
				}
			}
			if ps.branchOpenSig.Peek() != ps.branchOpen {
				ps.branchOpenSig.Set(ps.branchOpen)
			}
			if ps.menuOpenSig.Peek() != ps.menuOpen {
				ps.menuOpenSig.Set(ps.menuOpen)
			}
			if ps.turnsOpenSig.Peek() != ps.turnsOpen {
				ps.turnsOpenSig.Set(ps.turnsOpen)
			}
			if ps.remotesOpenSig.Peek() != ps.remotesOpen {
				ps.remotesOpenSig.Set(ps.remotesOpen)
			}
		}

		ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "pane").Get() }, func(_, _ uint64) { syncPane() })
		ui.Watch(ps.branchOpenSig.Get, func(v, _ bool) { ps.branchOpen = v })
		ui.Watch(ps.menuOpenSig.Get, func(v, _ bool) { ps.menuOpen = v })
		ui.Watch(ps.turnsOpenSig.Get, func(v, _ bool) { ps.turnsOpen = v })
		ui.Watch(ps.remotesOpenSig.Get, func(v, _ bool) { ps.remotesOpen = v })

		pane := ui.Column().Key("git-pane").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0))
		pane.Draw(func(_ *ui.Painter, r ui.Rect) {
			w := float32(int(r.W))
			if w > 0 && w != widthSig.Peek() {
				c.Post(func() { widthSig.Set(w) })
			}
			if updateReviewPanelWidth(dp, r.W) {
				c.Post(s.invalidate)
			}
		})
		pane.Children(func() {
			if hasGit && modern && hasHist {
				handleGitHistorySearchShortcut(gitHistoryStateFor(ps))
			}
			ui.Show(notRepoSig.Get, func() {
				renderGitPaneNotRepoEmpty(s, ps.threadID)
			})
			ui.Show(func() bool { return !notRepoSig.Get() }, func() {
				if hasGit {
					renderGitPaneToolbar(s, ps, widthSig)
					ui.Show(showProgressSig.Get, func() {
						ProgressBar(ProgressBarProps{Key: "git-pane-progress", Label: locale.T("gitSyncProgress"), Ratio: progressRatioSig.Get, Height: Space0, Fill: ThemeAccent(), Track: ThemeBorder()})
					})
					renderGitPaneOpBanner(s, ps)
					renderGitPaneFailure(ps)
					renderGitPaneSwitchStash(ps)
				}
				if modern {
					ui.Row().Key("git-pane-filter-bar").
						Style(style.Width(style.Fill), style.MinWidth(0), style.Height(diffHeaderHeight), style.NoShrink(true), style.Padding(0, Space2, 0, Space3), style.BorderColor(style.Palette.Border), style.Align(style.Center), style.Gap(Space1), style.BorderWidth(0, 0, Hairline, 0)).
						Children(func() {
							if !hasGit {
								renderReviewScope(s, dp)
								ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
								ui.Dynamic(func() {
									gitPaneAreaSignal(s, "pane").Get()
									renderDiffHeaderActions(s, dp, ps.threadID, turnIDSig.Get(), reviewTurns(s), diffLoadingSig.Get(), true)
								})
								return
							}
							renderGitPaneFilterBar(s, ps, dp, hasHist)
						})
					if hasGit {
						ui.Dynamic(func() {
							gitPaneAreaSignal(s, "pane").Get()
							renderGitPaneCommentsStrip(s, dp, ps.threadID)
						})
					}
				}
				content := ui.Column().Key("git-pane-content").Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill))
				content.Draw(func(_ *ui.Painter, r ui.Rect) {
					hh := float32(int(r.H))
					if hh > 0 && hh != contentHSig.Peek() {
						c.Post(func() { contentHSig.Set(hh) })
					}
				})
				content.Children(func() {
					type historyDetailKey struct{ mode, sha, blamePath string }
					historyDetail := ui.NewMemo(func() historyDetailKey {
						if !hasHist {
							return historyDetailKey{}
						}
						gitPaneAreaSignal(s, "history").Get()
						h := gitHistoryStateFor(ps)
						h.mu.Lock()
						defer h.mu.Unlock()
						return historyDetailKey{h.mode, h.sha, h.blamePath}
					})
					type gitPaneContentKey struct {
						scope     string
						hasGit    bool
						loading   bool
						hasWork   bool
						gitDetail string
						histMode  string
						histSHA   string
						blamePath string
					}
					ui.DynamicOn(func() gitPaneContentKey {
						sc := scopeSig.Get()
						if sc != "all" {
							return gitPaneContentKey{scope: sc}
						}
						if !hasGit {
							return gitPaneContentKey{scope: sc, hasGit: false}
						}
						wd := workDirSig.Get()
						ld := loadingSig.Get()
						if wd == "" {
							return gitPaneContentKey{scope: sc, hasGit: true, loading: ld, hasWork: false}
						}
						gitPaneAreaSignal(s, "pane").Get()
						detail := ""
						if modern {
							diffPanelMu.Lock()
							detail = dp.gitDetail
							diffPanelMu.Unlock()
						}
						if detail != "" {
							return gitPaneContentKey{scope: sc, hasGit: true, hasWork: true, gitDetail: detail}
						}
						hd := historyDetail.Get()
						if hd.mode == "blame" {
							return gitPaneContentKey{scope: sc, hasGit: true, hasWork: true, histMode: "blame", blamePath: hd.blamePath}
						}
						if hd.mode == "commit" && widthSig.Get() < 640 {
							return gitPaneContentKey{scope: sc, hasGit: true, hasWork: true, histMode: "narrow", histSHA: hd.sha}
						}
						return gitPaneContentKey{scope: sc, hasGit: true, hasWork: true, histMode: "timeline"}
					}, func(ck gitPaneContentKey) {
						if ck.scope != "all" {
							if modern {
								inspectorFollowSurface(s, ps.threadID, "review-follow-surface").Children(func() {
									renderDiffPanelBody(s)
								})
							} else {
								renderDiffPanelBody(s)
							}
							return
						}
						if !ck.hasGit {
							inspectorFollowSurface(s, ps.threadID, "review-follow-surface").Children(func() {
								renderReviewPanelBody(s, dp)
							})
							return
						}
						if ck.loading && !ck.hasWork {
							LoadingIndicator("git-pane-loading", "", IconMD)
							return
						}
						if !ck.hasWork {
							renderGitPaneNotRepoEmpty(s, ps.threadID)
							return
						}
						width := widthSig.Peek()
						ch := contentHSig.Peek()
						if ch <= 0 {
							winH := c.Size().Peek().Height
							ch = max(0, winH-HeaderHeight-diffHeaderHeight*2)
						}
						renderGitPaneAllScope(s, ps, dp, pane, width, ch, modern)
					})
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
				if gitPaneRemotesDialog != nil {
					gitPaneRemotesDialog(s, ps.threadID, ps.remotesOpenSig)
				}
			}
		})
	})
}

func renderGitPaneFilterBar(s *chatState, ps *gitPaneState, dp *diffPanelState, hasHist bool) {
	scopeSig := ui.NewSignal("all")
	workDirSig := ui.NewSignal("")
	searchOpenSig := ui.NewSignal(false)
	allSig := ui.NewSignal(false)
	pathSig := ui.NewSignal("")
	writeIndicatorSig := ui.NewSignal(false)

	h := gitHistoryStateFor(ps)
	syncFilter := func() {
		diffPanelMu.Lock()
		sc := reviewScope(dp.scope)
		diffPanelMu.Unlock()
		ps.mu.Lock()
		wd := ps.state.WorkDir
		ps.mu.Unlock()
		h.mu.Lock()
		so, all, p, wi := h.searchOpen, h.opts.All, h.opts.Path, h.writeIndicator
		h.mu.Unlock()
		scopeSig.Set(sc)
		workDirSig.Set(wd)
		searchOpenSig.Set(so)
		allSig.Set(all)
		pathSig.Set(p)
		writeIndicatorSig.Set(wi)
	}
	h.mu.Lock()
	initSearch := h.search
	h.mu.Unlock()
	ui.Watch(func() [2]uint64 {
		return [2]uint64{gitPaneAreaSignal(s, "pane").Get(), gitPaneAreaSignal(s, "history").Get()}
	}, func(_, _ [2]uint64) { syncFilter() })

	closeSearch := func() { gitHistoryCloseSearch(ps, h) }
	showHist := func() bool {
		return scopeSig.Get() == "all" && hasHist && workDirSig.Get() != ""
	}

	ui.Show(showHist, func() {
		ui.Show(searchOpenSig.Get, func() {
			ui.Shortcut(0, ui.KeyEscape, closeSearch)
			h.mu.Lock()
			curSearch := h.search
			h.mu.Unlock()
			if curSearch == "" {
				curSearch = initSearch
			}
			renderGitHistorySearchField(ps, h, curSearch, closeSearch)
			ui.DynamicOn(pathSig.Get, func(p string) { renderGitHistoryFileChip(ps, h, p) })
			renderGitHistoryScopeDropdown(ps, h, allSig.Peek())
			ui.Show(writeIndicatorSig.Get, func() {
				LoadingIndicator("git-history-writing", "", IconSM)
			})
		}, func() {
			renderReviewScope(s, dp)
			ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
			ui.DynamicOn(pathSig.Get, func(p string) { renderGitHistoryFileChip(ps, h, p) })
			renderGitHistorySearchButton(ps, h)
			renderGitHistoryScopeDropdown(ps, h, allSig.Peek())
			ui.Show(writeIndicatorSig.Get, func() {
				LoadingIndicator("git-history-writing", "", IconSM)
			})
		})
	}, func() {
		renderReviewScope(s, dp)
		ui.Spacer().Style(style.Grow(1), style.MinWidth(0))
	})
}

func renderGitPaneCommentsStrip(s *chatState, dp *diffPanelState, tid string) {
	count, queueable, busy, show := reviewCommentsActionState(s, dp, tid)
	if !show {
		return
	}
	ui.Row().Key("git-pane-comments-strip").
		Style(style.Width(style.Fill), style.Height(ControlLG), style.NoShrink(true), style.Padding(0, Space3), style.BorderColor(style.Palette.Border), style.Background(style.Palette.Accent.Alpha(0.08)), style.Align(style.Center), style.BorderWidth(0, 0, Hairline, 0), motionCollapse()).
		Children(func() {
			renderReviewCommentsActionButton(s, dp, tid, count, queueable, busy)
		})
}

type gitTimelineRowKey string

type gitWipHeadState struct {
	fileCount   int
	totalAdd    int
	totalDel    int
	stageMode   uint8
	connectDown bool
}

func renderGitTimelineWipHead(tid string, ps *gitPaneState, graphWidth float32, g *reviewGit, readState func() gitWipHeadState) {
	headMemo := ui.NewMemo(readState)
	ui.Row().Key("git-all-wip-head").Style(style.Width(style.Fill), style.Height(RowHeight), style.Align(style.Stretch), style.Background(style.Palette.Background)).Children(func() {
		ui.DynamicOn(func() bool { return headMemo.Get().connectDown }, func(connectDown bool) {
			renderGitTimelineRailNode(graphWidth, style.Palette.Background, connectDown)
		})
		ui.Row().Key("git-all-wip-head-content").Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill), style.Padding(0, Space2, 0, Space1), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).Children(func() {
			ui.Text(locale.T("gitUncommitted")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.SingleLine(true))
			ui.Show(func() bool { return headMemo.Get().fileCount > 0 }, func() {
				ui.Text(func() string {
					return locale.T("gitFilesCount", "count", headMemo.Get().fileCount)
				}).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(ThemeTertiaryText), style.SingleLine(true), style.MinWidth(0))
			})
			ui.Show(func() bool { return headMemo.Get().totalAdd > 0 }, func() {
				ui.Text(func() string {
					return "+" + strconv.Itoa(headMemo.Get().totalAdd)
				}).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Success), style.NoShrink(true))
			})
			ui.Show(func() bool { return headMemo.Get().totalDel > 0 }, func() {
				ui.Text(func() string {
					return "−" + strconv.Itoa(headMemo.Get().totalDel)
				}).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Danger), style.NoShrink(true))
			})
			ui.Spacer()
			if g != nil {
				isBusy := func() bool {
					g.st.mu.Lock()
					defer g.st.mu.Unlock()
					return g.st.busy
				}
				ui.DynamicOn(func() uint8 { return headMemo.Get().stageMode }, func(mode uint8) {
					switch mode {
					case 1:
						Button(ButtonOpts{
							Key:      "git-all-stage-all",
							Text:     locale.T("gitStageAll"),
							Variant:  ButtonGhost,
							Size:     ControlXS,
							Disabled: isBusy,
							OnClick: func() {
								ps.mu.Lock()
								entries := append([]git.StatusEntry(nil), ps.entries...)
								ps.mu.Unlock()
								groups := gitChangesGroups(entries)
								if len(groups[2].entries) > 0 {
									gitChangesRun(g.ps, g.st, "group:2", func(ctx context.Context) error {
										return g.client.GitStageFiles(ctx, tid, gitChangesPaths(groups[2].entries))
									})
								}
							},
						})
					case 2:
						Button(ButtonOpts{
							Key:      "git-all-unstage-all",
							Text:     locale.T("gitUnstageAll"),
							Variant:  ButtonGhost,
							Size:     ControlXS,
							Disabled: isBusy,
							OnClick: func() {
								ps.mu.Lock()
								entries := append([]git.StatusEntry(nil), ps.entries...)
								ps.mu.Unlock()
								groups := gitChangesGroups(entries)
								if len(groups[1].entries) > 0 {
									gitChangesRun(g.ps, g.st, "group:1", func(ctx context.Context) error {
										return g.client.GitUnstageFiles(ctx, tid, gitChangesPaths(groups[1].entries))
									})
								}
							},
						})
					}
				})
			}
		})
	})
}

func renderGitPaneAllScope(s *chatState, ps *gitPaneState, dp *diffPanelState, host ui.Element, contentW, contentH float32, modern bool) {
	c := ui.Current()
	tid := ps.threadID
	var g *reviewGit
	var detail string
	if modern {
		diffPanelMu.Lock()
		needLoad := dp.threadID != tid || dp.requestGen == 0
		diffPanelMu.Unlock()
		if needLoad {
			s.loadDiff(tid, "")
		}
		diffPanelMu.Lock()
		detail = dp.gitDetail
		diffPanelMu.Unlock()
		g = reviewGitFor(s, "all")
		if g != nil {
			ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "pane").Get() }, func(_, _ uint64) {
				diffPanelMu.Lock()
				diffLoading := dp.loading
				diffPanelMu.Unlock()
				reviewGitSyncPaths(s, dp, g, tid, diffLoading)
			})
		}
	}
	surface := inspectorFollowSurface(s, tid, "review-follow-surface")
	surfaceSize := surface.Size()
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
	historyRev := gitPaneAreaSignal(s, "history")
	paneRev := gitPaneAreaSignal(s, "pane")
	branchSig := ui.NewSignal("")
	widthSig := ui.NewSignal(contentW)
	heightSig := ui.NewSignal(contentH)
	viewKeySig := ui.NewSignal(gitHistoryViewKey{})

	syncAllScope := func(surfSz ui.Size) {
		var branch, mode, sha, blamePath string
		w, hh := surfSz.Width, surfSz.Height
		if hasHist {
			var syncW, syncH float32
			branch, syncW, syncH, mode, sha, blamePath = syncGitHistoryState(s, ps, h, histClient, surface, contentH)
			if w <= 0 {
				w = syncW
			}
			if w <= 0 && contentW > 0 {
				w = contentW
			}
			if hh <= 0 {
				hh = syncH
			}
		} else {
			if w <= 0 {
				w = contentW
			}
			if w <= 0 {
				if is := inspectorSession(s); is != nil {
					w = is.Width
				}
				if w <= 0 {
					w = c.Size().Peek().Width
				}
			}
			if hh <= 0 {
				hh = contentH
			}
		}
		if w > 0 && w != widthSig.Peek() {
			widthSig.Set(w)
		}
		if hh > 0 && hh != heightSig.Peek() {
			heightSig.Set(hh)
		}
		curW := widthSig.Peek()
		if curW <= 0 {
			curW = w
		}
		branchSig.Set(branch)
		viewKeySig.Set(gitHistoryViewKey{
			mode:      mode,
			sha:       sha,
			blamePath: blamePath,
			narrow:    hasHist && mode == "commit" && curW < 640,
		})
	}

	type allScopeSyncKey struct {
		pane uint64
		hist uint64
		size ui.Size
	}
	ui.Watch(func() allScopeSyncKey {
		return allScopeSyncKey{
			pane: paneRev.Get(),
			hist: historyRev.Get(),
			size: surfaceSize.Get(),
		}
	}, func(cur, _ allScopeSyncKey) {
		syncAllScope(cur.size)
	})

	surface.Children(func() {
		ui.DynamicOn(viewKeySig.Get, func(vk gitHistoryViewKey) {
			if hasHist && vk.mode == "blame" {
				renderGitHistoryBlamePane(s, tid, ps, h, vk.blamePath)
				return
			}
			if hasHist && vk.narrow {
				renderGitHistoryNarrowCommitPane(s, ps, h, histClient, vk.sha)
				return
			}

			isCommitMode := func() bool {
				if !hasHist {
					return false
				}
				historyRev.Get()
				h.mu.Lock()
				curMode := h.mode
				h.mu.Unlock()
				return curMode == "commit"
			}
			listPane := ui.Column().Key("git-all-timeline-pane").Style(
				style.Width(style.Fill),
				style.MinHeight(0),
				style.Grow(func() float32 {
					if isCommitMode() {
						return 0
					}
					return 1
				}),
				style.Height(func() style.Length {
					if isCommitMode() {
						return style.Length(max(RowHeight, heightSig.Get()*.45))
					}
					return style.Auto
				}),
				style.NoShrink(isCommitMode),
			)
			listPane.Children(func() {
				type workspaceSnap struct {
					entries        []git.StatusEntry
					files          []ReviewFile
					snapshot       ReviewSnapshot
					errMsg         string
					showComposer   bool
					hasStatusErr   bool
					hasWorkspace   bool
					nodeHeadRows   int
					statusRowCount int
					composerRows   int
					filesOffset    int
					fileRowCount   int
					composerOffset int
					commitOffset   int
				}
				readWorkspace := func() workspaceSnap {
					ps.mu.Lock()
					entries := append([]git.StatusEntry(nil), ps.entries...)
					ps.mu.Unlock()
					showComposer := false
					if g != nil {
						g.st.mu.Lock()
						showComposer = len(entries) > 0 || g.st.amend || time.Now().Before(g.st.successUntil)
						g.st.mu.Unlock()
					}
					var curSnap ReviewSnapshot
					var curErr string
					if modern {
						diffPanelMu.Lock()
						curSnap = dp.snapshot
						curErr = dp.err
						diffPanelMu.Unlock()
					}
					var files []ReviewFile
					if modern && curErr == "" && curSnap.Unavailable == "" {
						files = curSnap.Files
					}
					hasStatusErr := modern && (curErr != "" || curSnap.Unavailable != "")
					hasWorkspace := len(files) > 0 || showComposer || hasStatusErr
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
					return workspaceSnap{
						entries:        entries,
						files:          files,
						snapshot:       curSnap,
						errMsg:         curErr,
						showComposer:   showComposer,
						hasStatusErr:   hasStatusErr,
						hasWorkspace:   hasWorkspace,
						nodeHeadRows:   nodeHeadRows,
						statusRowCount: statusRowCount,
						composerRows:   composerRows,
						filesOffset:    filesOffset,
						fileRowCount:   fileRowCount,
						composerOffset: composerOffset,
						commitOffset:   commitOffset,
					}
				}

				type historyRows struct {
					commits                  []git.LogCommit
					graph                    []git.GraphRow
					loading, indicator, more bool
					query                    string
				}
				readHistory := func() historyRows {
					h.mu.Lock()
					defer h.mu.Unlock()
					return historyRows{h.commits, h.graph, h.loading, h.showLoading, h.more, h.opts.Query}
				}
				ui.DynamicOn(func() float32 {
					paneRev.Get()
					historyRev.Get()
					rows := readHistory()
					if !readWorkspace().hasWorkspace && len(rows.commits) == 0 {
						return 0
					}
					return gitGraphWidth(rows.graph)
				}, func(graphWidth float32) {
					if graphWidth == 0 {
						ui.DynamicOn(func() string {
							historyRev.Get()
							rows := readHistory()
							if rows.indicator {
								return "loading"
							}
							if !rows.loading {
								if rows.query != "" {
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
						return
					}

					type gitTimelineItem struct {
						row    int
						key    any
						label  string
						header bool
						status string
						add    int
						del    int
						commit *git.LogCommit
						graph  git.GraphRow
						cTop   bool
					}
					selSig := ui.NewSignal[any](nil)
					var curWS workspaceSnap
					var ctrl reviewCardsController
					var timelineCtrl listController
					var lastCtrlRev uint64
					var ctrlReady bool
					items := func() []gitTimelineItem {
						pv := paneRev.Get()
						historyRev.Get()
						ws := readWorkspace()
						curWS = ws
						if len(ws.files) > 0 && (!ctrlReady || pv != lastCtrlRev) {
							ctrl = prepareReviewCards(s, dp, host, tid, ws.snapshot, g, reviewHost{}, &timelineCtrl, ws.filesOffset, graphWidth)
							lastCtrlRev = pv
							ctrlReady = true
						}
						rows := readHistory()
						commits, graph := rows.commits, rows.graph
						totalRows := ws.commitOffset + len(commits)
						items := make([]gitTimelineItem, totalRows)
						for row := 0; row < totalRows; row++ {
							switch {
							case ws.nodeHeadRows == 1 && row == 0:
								items[row] = gitTimelineItem{row: row, key: gitTimelineRowKey("wip-head"), label: locale.T("gitUncommitted")}
							case ws.statusRowCount == 1 && row == ws.nodeHeadRows:
								lbl := reviewUnavailableText(ws.snapshot.Unavailable)
								if ws.errMsg != "" {
									lbl = ws.errMsg
								}
								connectDown := ws.composerRows == 1 || len(commits) > 0
								items[row] = gitTimelineItem{row: row, key: gitTimelineRowKey(fmt.Sprintf("wip-status|%t|%s", connectDown, lbl)), label: lbl}
							case row >= ws.filesOffset && row < ws.filesOffset+ws.fileRowCount:
								rel := row - ws.filesOffset
								f := ws.files[rel/2]
								if rel%2 == 0 {
									items[row] = gitTimelineItem{row: row, key: reviewRowKey{f.Path, false}, label: f.Path, header: true, status: f.Status, add: f.Additions, del: f.Deletions}
								} else {
									items[row] = gitTimelineItem{row: row, key: reviewRowKey{f.Path, true}}
								}
							case ws.composerRows == 1 && row == ws.composerOffset:
								items[row] = gitTimelineItem{row: row, key: gitTimelineRowKey("composer"), label: locale.T("gitCommitMessage")}
							default:
								j := row - ws.commitOffset
								cm := commits[j]
								items[row] = gitTimelineItem{row: row, key: cm.SHA, label: cm.Subject, commit: &cm, graph: graph[j], cTop: j == 0 && ws.hasWorkspace}
							}
						}
						return items
					}

					list := ui.List(items, func(it gitTimelineItem) any { return it.key }, func(it gitTimelineItem, r ui.ListRow) {
						row := it.row
						switch {
						case curWS.nodeHeadRows == 1 && row == 0:
							renderGitTimelineWipHead(tid, ps, graphWidth, g, func() gitWipHeadState {
								paneRev.Get()
								historyRev.Get()
								ws := readWorkspace()
								fileCount := len(ws.files)
								if fileCount == 0 {
									fileCount = len(ws.entries)
								}
								var totalAdd, totalDel int
								for _, f := range ws.files {
									totalAdd += f.Additions
									totalDel += f.Deletions
								}
								var stageMode uint8
								if g != nil {
									groups := gitChangesGroups(ws.entries)
									if len(groups[2].entries) > 0 {
										stageMode = 1
									} else if len(groups[1].entries) > 0 {
										stageMode = 2
									}
								}
								return gitWipHeadState{
									fileCount:   fileCount,
									totalAdd:    totalAdd,
									totalDel:    totalDel,
									stageMode:   stageMode,
									connectDown: ws.commitOffset+len(readHistory().commits) > 1,
								}
							})
						case curWS.statusRowCount == 1 && row == curWS.nodeHeadRows:
							ui.Row().Key("git-all-wip-status").Style(style.Width(style.Fill), style.Align(style.Stretch), style.Background(style.Palette.Background)).Children(func() {
								if curWS.composerRows == 1 || len(readHistory().commits) > 0 {
									renderGitTimelineRailLine(graphWidth)
								} else {
									ui.Box().Style(style.Width(graphWidth), style.NoShrink(true))
								}
								ui.Column().Key("git-all-wip-status-content").Style(style.Grow(1), style.MinWidth(0), style.Padding(Space3), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).Children(func() {
									if curWS.errMsg != "" {
										renderDiffStatusState("review-error", IconOctagonAlert(), curWS.errMsg, "", func() { s.loadDiff(tid, "") })
									} else {
										renderDiffStatusState("review-unavailable", iconFileSearch, reviewUnavailableText(curWS.snapshot.Unavailable), "", nil)
									}
								})
							})
						case row >= curWS.filesOffset && row < curWS.filesOffset+curWS.fileRowCount:
							if it.header && gitPaneTimelineRowRenderHook != nil {
								gitPaneTimelineRowRenderHook(it.label)
							}
							ctrl.renderRow(row - curWS.filesOffset)
						case curWS.composerRows == 1 && row == curWS.composerOffset:
							ui.Row().Key("git-all-composer-row").Style(style.Width(style.Fill), style.Align(style.Stretch), style.Background(style.Palette.Background)).Children(func() {
								renderGitTimelineRailLine(graphWidth)
								hasCommits := func() bool {
									historyRev.Get()
									return len(readHistory().commits) > 0
								}
								ui.Column().Key("git-all-composer-content").Style(
									style.Grow(1),
									style.MinWidth(0),
									style.BorderColor(style.Palette.Border),
									style.When(hasCommits, style.BorderWidth(0, 0, Hairline, 0)),
								).Children(func() {
									renderGitCommitComposerCard(s, tid, g.ps, host)
								})
							})
						default:
							renderGitHistoryRow(s, ps, h, histClient, branchSig.Peek(), gitHistoryTimeVisible(widthSig.Peek()), graphWidth, *it.commit, it.graph, r.Selected, it.cTop)
						}
					})
					if hasHist {
						ui.Effect(func() {
							applyQuietChosen(list, gitHistorySelectedBackground())
						})
						list.Select(selSig)
						list.OnActivate(func(it gitTimelineItem) {
							if it.commit != nil {
								openGitCommitDetail(ps, it.commit.SHA)
							}
						})
					}
					list.Header(func(it gitTimelineItem) bool { return it.header })
					list.RowLabel(func(it gitTimelineItem) string { return it.label })
					if !reduceMotionPeek() {
						list.MoveAnimation(springGentle)
					}
					el := list.Key("git-all-timeline").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0))
					bindListController(&timelineCtrl, list)
					el.Draw(func(_ *ui.Painter, _ ui.Rect) {
						if hasHist {
							rows := readHistory()
							_, last := list.Visible()
							if rows.more && !rows.loading && len(rows.commits) > 0 && last >= curWS.commitOffset+len(rows.commits)-20 {
								c.Post(func() { h.load(ps, histClient, false) })
							}
						}
					})
					ui.Show(func() bool {
						historyRev.Get()
						return hasHist && readHistory().indicator
					}, func() {
						LoadingIndicator("git-history-more", "", IconSM)
					})
				})
			})

			ui.Show(func() bool {
				if !hasHist {
					return false
				}
				historyRev.Get()
				h.mu.Lock()
				curMode := h.mode
				h.mu.Unlock()
				return curMode == "commit"
			}, func() {
				ui.Column().Key("git-history-detail-pane").Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0)).Children(func() { renderGitHistoryDetail(s, ps, h, histClient) })
			})
		})
	})

	if hasHist {
		renderGitHistoryDialog(s, ps, h, histClient)
	}
	if g != nil {
		renderGitChangesDialogsFor(s, tid, g.ps)
	}
}

func renderGitSyncSpin() {
	ui.Show(reduceMotion, func() {
		ui.Icon(IconRefreshCw()).Style(style.Width(IconSM), style.Height(IconSM))
	}, func() {
		color := style.Palette.Text
		ui.Box().Style(style.Width(IconSM), style.Height(IconSM)).Draw(func(p *ui.Painter, r ui.Rect) {
			angle := float32(p.Now().UnixNano()%int64(4*DurBase)) / float32(4*DurBase) * 360
			p.Transform(ui.Rotation(angle).Around(r.X+r.W/2, r.Y+r.H/2), func() {
				p.Icon(IconRefreshCw(), r, color)
			})
			if !p.ReduceMotion() {
				p.AnimationFrameRate(30)
			}
		})
	})
}

// gitPaneMenuWidth 是 Git 面板更多菜单的固定列宽，能放下最长的「合并子代理改动（PR）」/「Merge Bee Changes (PR)」。
const gitPaneMenuWidth = 248

func renderGitPaneToolbar(s *chatState, ps *gitPaneState, widthSig *ui.Signal[float32]) {
	c := ui.Current()
	if s != nil {
		s.bindUIContext(c)
	}
	stateSig := ui.NewSignalFunc(GitState{}, func(a, b GitState) bool { return reflect.DeepEqual(a, b) })
	syncingSig := ui.NewSignal(false)
	diffLoadingSig := ui.NewSignal(false)
	turnIDSig := ui.NewSignal("")
	scopeSig := ui.NewSignal("all")
	syncToolbar := func() {
		var snapshot gitPaneSnapshot
		ps.mu.Lock()
		snapshot = gitPaneSnapshotLocked(ps)
		ps.mu.Unlock()
		stateSig.Set(snapshot.state)
		syncingSig.Set(snapshot.syncing)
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
		diffLoadingSig.Set(diffLoading)
		turnIDSig.Set(turnID)
		scopeSig.Set(scope)
	}
	ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "pane").Get() }, func(_, _ uint64) { syncToolbar() })

	branchName := func() string {
		st := stateSig.Get()
		branch := st.Branch
		if st.Detached {
			branch = st.Head
			if len(branch) > 7 {
				branch = branch[:7]
			}
		}
		if branch == "" {
			branch = "Git"
		}
		return branch
	}

	ui.Row().Key("git-pane-toolbar").Style(style.Width(style.Fill), style.Height(diffHeaderHeight), style.NoShrink(true), style.Padding(0, Space3), style.Gap(Space2), style.Align(style.Center), style.BorderColor(style.Palette.Border), style.BorderWidth(0, 0, Hairline, 0)).Children(func() {
		btn := ui.ButtonBase().Key("git-pane-branch-btn").Label(branchName).Style(
			style.Height(ControlMD),
			style.Padding(0, Space2),
			style.Radius(RadiusSM),
			style.MaxWidth(func() float32 { return widthSig.Get() * 0.4 }),
			style.MinWidth(0),
			style.Gap(Space2),
			style.Align(style.Center),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			composerPressStyle(true),
		)
		btn.OnClick(func() {
			if gitPaneBranchPopover != nil {
				openBranchPopover(s, ps.threadID)
				ps.branchOpenSig.Set(true)
				invalidateGitPaneArea(s, "pane")
			}
		})
		btn.Children(func() {
			ui.Icon(IconGitBranch()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
			ui.Text(branchName).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.MinWidth(0))
			ui.Show(func() bool { st := stateSig.Get(); return st.HasUpstream && st.Ahead > 0 }, func() {
				ui.Text(func() string { return fmt.Sprintf("↑%d", stateSig.Get().Ahead) }).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Success))
			})
			ui.Show(func() bool { st := stateSig.Get(); return st.HasUpstream && st.Behind > 0 }, func() {
				ui.Text(func() string { return fmt.Sprintf("↓%d", stateSig.Get().Behind) }).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Warning))
			})
		})
		appPopover(btn, ps.branchOpenSig, nil, func() {
			if gitPaneBranchPopover != nil {
				gitPaneBranchPopover(s, ps.threadID, widthSig.Peek(), ps.branchOpenSig)
			}
		})
		ui.Spacer()
		syncHoverSig := ui.NewSignal(false)
		isBusy := func() bool { return syncingSig.Get() || diffLoadingSig.Get() }
		syncInfo := func() (label, action string, iconOnly bool, disabled bool, tip string) {
			st := stateSig.Get()
			busy := isBusy()
			label, action = gitPaneSyncAction(st)
			iconOnly = st.WorkDir == "" || st.Detached || action == "fetch"
			btnLabel := label
			tip = label
			if iconOnly {
				btnLabel, tip = locale.T("gitRefresh"), locale.T("gitRefresh")
			}
			disabled = !busy && st.WorkDir == ""
			if st.WorkDir == "" && !busy {
				tip = locale.T("gitStatusUnavailable")
			}
			if busy {
				btnLabel, tip = locale.T("gitStop"), locale.T("gitStop")
			}
			return btnLabel, action, iconOnly, disabled, tip
		}
		syncEnabled := func() bool {
			_, _, _, off, _ := syncInfo()
			return !off
		}
		b := ui.ButtonBase().Key("git-pane-sync").
			Label(func() string { l, _, _, _, _ := syncInfo(); return l }).
			Tooltip(func() string { _, _, _, _, tip := syncInfo(); return tip }).
			Disabled(func() bool { _, _, _, d, _ := syncInfo(); return d }).
			OnHover(syncHoverSig.Set).
			Style(
				style.Height(ControlMD),
				style.Padding(0, Space2),
				style.Radius(RadiusSM),
				style.Gap(Space1),
				style.Align(style.Center),
				style.When(syncEnabled, style.Hover(style.Background(style.Palette.Text.Alpha(0.08)))),
				composerPressStyleBind(syncEnabled),
			)
		b.OnClick(func() {
			_, action, _, disabled, _ := syncInfo()
			if disabled {
				return
			}
			st := stateSig.Peek()
			dp := getDiffPanelState(s)
			turnID := turnIDSig.Peek()
			if isBusy() {
				ps.stopSyncAndRefresh(s, dp)
			} else if st.Detached {
				s.loadDiff(ps.threadID, turnID)
				ps.requestRefresh()
			} else if action == "fetch" {
				s.loadDiff(ps.threadID, turnID)
				ps.requestRefresh()
				ps.run("fetch")
			} else {
				ps.run(action)
			}
		})
		b.Children(func() {
			ui.DynamicOn(func() uint8 {
				busy := isBusy()
				if busy && syncHoverSig.Get() {
					return 2
				}
				if busy {
					return 1
				}
				return 0
			}, func(mode uint8) {
				switch mode {
				case 2:
					ui.Icon(IconSquare()).Style(style.Width(IconSM), style.Height(IconSM))
				case 1:
					renderGitSyncSpin()
				default:
					ui.Icon(IconRefreshCw()).Style(style.Width(IconSM), style.Height(IconSM))
				}
			})
			ui.Show(func() bool {
				if widthSig.Get() < KanbanBoardPaneMinWidth {
					return false
				}
				busy := isBusy()
				if busy {
					return true
				}
				_, _, iconOnly, _, _ := syncInfo()
				return !iconOnly
			}, func() {
				ui.Text(func() string {
					busy := isBusy()
					if busy && syncHoverSig.Get() {
						return locale.T("gitStop")
					}
					st := stateSig.Get()
					label, _ := gitPaneSyncAction(st)
					_, _, iconOnly, _, _ := syncInfo()
					if busy {
						if syncingSig.Get() && !iconOnly {
							return label
						}
						return locale.T("gitRefreshing")
					}
					return label
				}).Style(style.FontSize(uiFontBind(TypeFootnote)))
			})
		})
		more := IconButton(IconButtonProps{Key: "git-pane-more", Icon: IconMoreHorizontal(), Label: locale.T("gitMoreActions"), Tooltip: locale.T("gitMoreActions"), Variant: ButtonGhost, Size: ControlMD, OnClick: func() { ps.menuOpenSig.Set(true); invalidateGitPaneArea(s, "pane") }})
		appPopover(more, ps.menuOpenSig, func() {
			s.cancelPushPRConfirm()
			ps.turnsOpenSig.Set(false)
		}, func() {
			ui.Dynamic(func() {
				gitPaneAreaSignal(s, "pane").Get()
				sidebarBeesSignal(s).Get()
				state := stateSig.Get()
				syncing := syncingSig.Get()
				dp := getDiffPanelState(s)
				turnID := turnIDSig.Get()
				scope := scopeSig.Get()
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
				winH := c.Size().Get().Height
				menuKey := fmt.Sprintf("git-pane-menu-%d", gitPaneAreaSignal(s, "pane").Get())
				popoverCard(ui.Column().Key(menuKey).Style(style.Width(gitPaneMenuWidth))).Style(style.Padding(Space1), style.Gap(Space0)).Children(func() {
					option := func(key, label string, blocked, checked, danger bool, tip string, onClick func()) {
						el := menuRow(menuRowProps{
							Key:      "git-pane-menu-" + key,
							Label:    label,
							Title:    label,
							Checked:  checked,
							Danger:   danger,
							Disabled: blocked,
							OnClick: func() {
								ps.menuOpenSig.Set(false)
								ps.turnsOpenSig.Set(false)
								s.cancelPushPRConfirm()
								onClick()
							},
						})
						if tip != "" {
							el.Tooltip(tip)
						}
					}
					ui.ScrollView().Key("git-pane-menu-scroll").Style(style.MaxHeight(max(120, winH-80)), style.Width(style.Fill)).Children(func() {
						ui.Column().Key("git-pane-menu-rows").Style(style.Width(style.Fill), style.Gap(Space0)).FocusGroup(ui.Vertical).Children(func() {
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
								invalidateGitPaneArea(s, "pane")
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
											ps.menuOpenSig.Set(true)
											ps.turnsOpenSig.Set(!ps.turnsOpenSig.Peek())
										},
									})
									ui.Show(ps.turnsOpenSig.Get, func() {
										for i, opt := range reviewData.turns {
											opt := opt
											option(fmt.Sprintf("turn-%d", i), opt.label, false, opt.checked, false, "", opt.onClick)
										}
									})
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
								invalidateGitPaneArea(s, "pane")
							})
							if canMergeBees {
								mergeTip := ""
								if syncing || pushBusy || state.WorkDir == "" || state.Detached {
									mergeTip = locale.T("gitOpOrBranchUnavailable")
								}
								option("push-pr", locale.T("gitMergeBeesPR"), mergeTip != "", false, false, mergeTip, func() {
									ps.menuOpenSig.Set(true)
									s.requestPushPRConfirm()
									invalidateGitPaneArea(s, "pane")
								})
							}
							option("pr-view", locale.T("gitViewPRDots"), false, false, false, "", func() {
								s.openGitPRDialog()
								invalidateGitPaneArea(s, "pane")
							})

							// 5. 仓库
							showRepo, showRemotes := repoURL != "", gitPaneRemotesDialog != nil
							if showRepo || showRemotes {
								gitMenuDivider()
								if showRepo {
									option("repo", locale.T("gitOpenRepo"), false, false, false, "", func() {
										c.OpenURL(repoURL)
										invalidateGitPaneArea(s, "pane")
									})
								}
								if showRemotes {
									option("remotes", locale.T("gitRemotesDots"), false, false, false, "", func() {
										ps.remotesOpenSig.Set(true)
										invalidateGitPaneArea(s, "pane")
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
	if s != nil {
		bindGitPaneUIContext(s, ui.Current())
	} else if ps != nil {
		bindGitPaneUIContext(ps.owner, ui.Current())
	}
	busy := func() bool {
		return s != nil && isThreadRunningInCatalog(s.catalogSignal().Get().threads, ps.threadID)
	}
	ui.Dynamic(func() {
		snapshot := gitPaneSnapshotSignal(ps).Get()
		op, syncing := snapshot.op, snapshot.syncing
		if op.Kind == "" {
			return
		}
		busy := busy()
		ui.Row().Key("git-pane-op-banner").Style(style.Width(style.Fill), style.Height(ControlLG), style.NoShrink(true), style.Radius(RadiusMD), style.Background(style.Palette.Warning.Alpha(0.12)), style.Padding(0, Space3), style.Gap(Space2), style.Align(style.Center), motionCollapse()).Children(func() {
			ui.Text(gitPaneOpTitle(op)).Style(style.FontSize(uiFontBind(TypeFootnote)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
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
				Button(ButtonOpts{Key: "git-pane-op-ai-resolve", Text: locale.T("gitResolveWithAI"), Variant: ButtonGhost, Size: ControlSM, Disabled: func() bool { return syncing || busy }, Tooltip: tip, OnClick: func() {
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
				Button(ButtonOpts{Key: "git-pane-op-" + item.action, Text: item.label, Size: ControlSM, Variant: variant, Disabled: func() bool { return disabled }, Tooltip: tip, OnClick: func() { ps.run(item.action) }})
			}
		})
	})
}

func renderGitPaneFailure(ps *gitPaneState) {
	if ps != nil && ps.owner != nil {
		bindGitPaneUIContext(ps.owner, ui.Current())
	}
	snapshot := gitPaneSnapshotSignal(ps)
	syncing := func() bool { return snapshot.Get().syncing }
	syncTip := func() string {
		if syncing() {
			return locale.T("gitOpInProgress")
		}
		return ""
	}
	type failureState struct {
		git.Failure
		show bool
	}
	ui.DynamicOn(func() failureState {
		if failure := snapshot.Get().failure; failure != nil {
			return failureState{Failure: *failure, show: failure.Kind != git.FailureCanceled}
		}
		return failureState{}
	}, func(failure failureState) {
		if !failure.show {
			return
		}
		recoveryButton := func(label string, onClick func()) {
			ui.Box().Style(style.NoShrink(true)).Tooltip(syncTip).Children(func() {
				Button(ButtonOpts{Text: label, Variant: ButtonSecondary, Disabled: syncing, OnClick: onClick}).Description(syncTip)
			})
		}
		ui.Column().Key("git-pane-error").Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Radius(RadiusMD), style.Background(style.Palette.Danger.Alpha(0.12)), motionCollapse()).Children(func() {
			ui.Row().Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
				ui.Text(failure.Title).Style(style.FontSize(uiFontBind(TypeBody)), style.Grow(1), style.MinWidth(0))
				Button(ButtonOpts{Text: locale.T("gitDetails"), Variant: ButtonGhost, Size: ControlSM, OnClick: func() {
					ps.mu.Lock()
					ps.detailOpen = !ps.detailOpen
					ps.mu.Unlock()
					if ps.owner != nil {
						invalidateGitPaneAreaFor(ps, "pane")
					}
				}})
				IconButton(IconButtonProps{Icon: IconX(), Label: locale.T("gitDismissError"), Size: ControlSM, Variant: ButtonGhost, OnClick: func() { ps.fail(nil) }})
			})
			switch failure.Kind {
			case git.FailureDiverged:
				ui.Row().Style(style.Gap(Space2)).Children(func() {
					recoveryButton(locale.T("gitPullRebase"), func() { ps.run("rebase") })
					recoveryButton(locale.T("gitPullMerge"), func() { ps.run("merge") })
				})
			case git.FailureNoUpstream:
				recoveryButton(locale.T("gitPublish"), func() { ps.run("push") })
			case git.FailureRejected:
				recoveryButton(locale.T("gitPullAndRetry"), func() { ps.run("retry") })
			case git.FailureLease:
				recoveryButton(locale.T("gitForcePushDots"), func() {
					ps.mu.Lock()
					ps.forceBranch, ps.forceOpen = ps.state.Branch, true
					ps.mu.Unlock()
					if ps.owner != nil {
						invalidateGitPaneAreaFor(ps, "pane")
					}
				})
			default:
				if failure.Hint != "" {
					ui.Text(failure.Hint).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
				}
			}
			ui.Show(func() bool { return snapshot.Get().detailOpen }, func() {
				ui.ScrollView().Key("git-pane-error-detail").Style(style.Width(style.Fill), style.MaxHeight(inspectorDefaultWidth)).Children(func() {
					ui.Text(failure.Detail).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCode))).Selectable()
				})
			})
		})
	})
}

func renderGitPaneSwitchStash(ps *gitPaneState) {
	if ps != nil && ps.owner != nil {
		ps.owner.bindUIContext(ui.Current())
	}
	ui.Show(func() bool { return gitPaneSnapshotSignal(ps).Get().switchStash != nil }, func() {
		ui.Row().Key("git-pane-switch-stash").Style(style.Width(style.Fill), style.Height(ControlLG), style.NoShrink(true), style.Padding(0, Space3), style.Gap(Space2), style.Align(style.Center), style.Background(style.Palette.Text.Alpha(0.12)), motionCollapse()).Children(func() {
			ui.Text(locale.T("gitSwitchStashBanner")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.Grow(1), style.MinWidth(0))
			Button(ButtonOpts{Text: locale.T("gitRestore"), Variant: ButtonGhost, Size: ControlSM, Disabled: func() bool { return gitPaneSnapshotSignal(ps).Get().syncing }, OnClick: func() { ps.run("restore-switch-stash") }})
		})
	})
}

func renderGitPaneForceConfirm(ps *gitPaneState) {
	if ps != nil && ps.owner != nil {
		ps.owner.bindUIContext(ui.Current())
	}
	type forceConfirmKey struct {
		open    bool
		branch  string
		blocked bool
	}
	ui.DynamicOn(func() forceConfirmKey {
		snapshot := gitPaneSnapshotSignal(ps).Get()
		return forceConfirmKey{
			open:    snapshot.forceOpen,
			branch:  snapshot.forceBranch,
			blocked: snapshot.syncing || snapshot.state.Detached || snapshot.state.Branch != snapshot.forceBranch,
		}
	}, func(fk forceConfirmKey) {
		if !fk.open {
			RenderConfirmDialog(ConfirmDialog{Key: "git-pane-force-dialog"})
			return
		}
		tip := ""
		if fk.blocked {
			tip = locale.T("gitOpOrBranchChanged")
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:             "git-pane-force-dialog",
			Open:            openSig,
			Tone:            ConfirmDanger,
			Title:           locale.T("gitForcePushConfirmTitle", "branch", fk.branch),
			ConfirmLabel:    locale.T("gitForcePush"),
			CancelLabel:     locale.T("commonCancel"),
			CancelAutoFocus: true,
			ConfirmDisabled: fk.blocked,
			ConfirmTooltip:  tip,
			OnConfirm: func() {
				openSig.Set(false)
				ps.mu.Lock()
				ps.forceOpen = false
				ps.mu.Unlock()
				if ps.owner != nil {
					invalidateGitPaneAreaFor(ps, "pane")
				}
				ps.run("force")
			},
			OnCancel: func() {
				openSig.Set(false)
				ps.mu.Lock()
				ps.forceOpen = false
				ps.mu.Unlock()
				if ps.owner != nil {
					invalidateGitPaneAreaFor(ps, "pane")
				}
			},
		})
	})
}

func renderGitPaneUndo(ps *gitPaneState) {
	if ps != nil && ps.owner != nil {
		ps.owner.bindUIContext(ui.Current())
	}
	ui.Show(func() bool { return gitPaneSnapshotSignal(ps).Get().undoSnap != nil }, func() {
		ui.Row().Key("git-pane-undo").Style(style.Width(style.Fill), style.Padding(Space3), style.Gap(Space2), style.Align(style.Center), style.Background(style.Palette.Text.Alpha(0.12)), motionCollapse()).Children(func() {
			ui.Text(func() string { return gitPaneSnapshotSignal(ps).Get().undoLabel + " ·" }).Style(style.FontSize(uiFontBind(TypeFootnote)))
			ui.DynamicOn(func() bool { return gitPaneSnapshotSignal(ps).Get().syncing }, func(syncing bool) {
				tip := ""
				if syncing {
					tip = locale.T("gitOpInProgress")
				}
				Button(ButtonOpts{Text: locale.T("gitUndo"), Variant: ButtonGhost, Size: ControlSM, Disabled: func() bool { return syncing }, Tooltip: tip, OnClick: func() { ps.run("undo") }})
			})
		})
	})
}

func renderGitPaneEmpty(title string, icon *ui.SVG) {
	ui.Column().Key("git-pane-empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).Children(func() {
		EmptyState(EmptyStateProps{Icon: icon, Title: title})
	})
}

func renderGitPaneNotRepoEmpty(s *chatState, threadID string) {
	bindGitPaneUIContext(s, ui.Current())
	ui.Column().Key("git-pane-empty").Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(Space3)).Children(func() {
		var action func()
		if canGitInit(s) {
			action = func() {
				type gitInitBtnKey struct {
					busy    bool
					running bool
				}
				ui.DynamicOn(func() gitInitBtnKey {
					if s != nil {
						gitPaneAreaSignal(s, "pane").Get()
					}
					return gitInitBtnKey{
						busy:    isGitInitBusy(s, threadID),
						running: s != nil && s.isThreadRunning(threadID),
					}
				}, func(k gitInitBtnKey) {
					text := locale.T("gitInitAction")
					if k.busy {
						text = locale.T("gitInitBusy")
					}
					tip := ""
					if k.running {
						tip = locale.T("gitInitChatRunningTip")
					}
					Button(ButtonOpts{
						Key:     "git-pane-init-btn",
						Text:    text,
						Icon:    IconPlus(),
						Variant: ButtonPrimary,
						Size:    ControlSM,
						Disabled: func() bool {
							if s != nil {
								gitPaneAreaSignal(s, "pane").Get()
							}
							return s != nil && s.isThreadRunning(threadID)
						},
						Loading: func() bool {
							if s != nil {
								gitPaneAreaSignal(s, "pane").Get()
							}
							return isGitInitBusy(s, threadID)
						},
						Tooltip: tip,
						OnClick: func() {
							startGitInit(s, threadID)
						},
					})
				})
			}
		}
		EmptyState(EmptyStateProps{Icon: IconGitBranch(), Title: locale.T("gitNotRepoDir"), Action: action})
	})
}
