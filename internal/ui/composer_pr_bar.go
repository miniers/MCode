package mcodeui

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

const (
	// composerPRMergedTitlePrefix 与后端 archiveMergedPRThread 写入的标题前缀保持一致。
	composerPRMergedTitlePrefix = "已合并 · "
	// composerPRPopoverMaxWidth 是合并确认浮层的最大宽度（DIP）。
	composerPRPopoverMaxWidth float32 = 340
	// composerPRStateTimeout 是后台读取 PR 分支状态的超时时间。
	composerPRStateTimeout = 15 * time.Second
)

var composerPRNumberPattern = regexp.MustCompile(`#(\d+)`)

var composerPRIdleRenderHook func()

// gitPRFlowClient 是输入框上方 PR 会话条与一键合并流程所需的后端能力，由 app.Client 实现。
type gitPRFlowClient interface {
	GitPRThreadState(ctx context.Context, threadID string) (git.PRThreadState, bool, error)
	GitPRMergeFlow(ctx context.Context, threadID string, number int, method, from string, onStep func(step string)) (failedStep string, err error)
}

var composerPRMergeSteps = []struct {
	key      string
	labelKey string
}{
	{key: "push", labelKey: "cmpPRStepPush"},
	{key: "merge", labelKey: "cmpPRStepMerge"},
	{key: "sync", labelKey: "cmpPRStepSync"},
	{key: "cleanup", labelKey: "cmpPRStepCleanup"},
}

type composerPRThreadEntry struct {
	view *ui.Signal[composerPRThreadSnapshot]

	state      git.PRThreadState
	hasPR      bool
	loadedOnce bool
	loading    bool
	seq        uint64

	lastGitSeq  uint64
	lastGitSnap string
	wasRunning  bool

	mergeMethod string

	merging         bool
	activeStep      string
	completedSteps  map[string]bool
	failedStep      string
	mergeErr        string
	merged          bool
	mergedNumber    int
	mergedProjectID string
}

type composerPRThreadSnapshot struct {
	state           git.PRThreadState
	hasPR           bool
	mergeMethod     string
	merging         bool
	activeStep      string
	completedSteps  map[string]bool
	failedStep      string
	mergeErr        string
	merged          bool
	mergedNumber    int
	mergedProjectID string
}

type composerPRBarState struct {
	threads map[string]*composerPRThreadEntry
}

var (
	composerPRBarMu     sync.Mutex
	composerPRBarStates = make(map[*chatState]*composerPRBarState)
)

func getComposerPRBarStateLocked(s *chatState) *composerPRBarState {
	st, ok := composerPRBarStates[s]
	if !ok {
		st = &composerPRBarState{threads: make(map[string]*composerPRThreadEntry)}
		composerPRBarStates[s] = st
	}
	return st
}

func getComposerPRThreadEntryLocked(st *composerPRBarState, threadID string) *composerPRThreadEntry {
	entry, ok := st.threads[threadID]
	if !ok {
		entry = &composerPRThreadEntry{mergeMethod: "squash"}
		st.threads[threadID] = entry
	}
	return entry
}

func snapshotComposerPRThread(s *chatState, threadID string) composerPRThreadSnapshot {
	if s == nil || threadID == "" {
		return composerPRThreadSnapshot{mergeMethod: "squash"}
	}
	composerPRBarMu.Lock()
	defer composerPRBarMu.Unlock()
	st := getComposerPRBarStateLocked(s)
	entry := st.threads[threadID]
	if entry == nil {
		return composerPRThreadSnapshot{mergeMethod: "squash"}
	}
	return entry.snapshotLocked()
}

func (entry *composerPRThreadEntry) snapshotLocked() composerPRThreadSnapshot {
	return composerPRThreadSnapshot{
		state:           entry.state,
		hasPR:           entry.hasPR,
		mergeMethod:     gitPRCurrentMergeMethod(entry.mergeMethod),
		merging:         entry.merging,
		activeStep:      entry.activeStep,
		completedSteps:  maps.Clone(entry.completedSteps),
		failedStep:      entry.failedStep,
		mergeErr:        entry.mergeErr,
		merged:          entry.merged,
		mergedNumber:    entry.mergedNumber,
		mergedProjectID: entry.mergedProjectID,
	}
}

func composerPRThreadSignal(s *chatState, threadID string) *ui.Signal[composerPRThreadSnapshot] {
	composerPRBarMu.Lock()
	defer composerPRBarMu.Unlock()
	entry := getComposerPRThreadEntryLocked(getComposerPRBarStateLocked(s), threadID)
	if entry.view == nil {
		entry.view = ui.NewSignalFunc(entry.snapshotLocked(), func(a, b composerPRThreadSnapshot) bool {
			sameSteps := maps.Equal(a.completedSteps, b.completedSteps)
			return sameSteps && a.state == b.state && a.hasPR == b.hasPR && a.mergeMethod == b.mergeMethod &&
				a.merging == b.merging && a.activeStep == b.activeStep && a.failedStep == b.failedStep && a.mergeErr == b.mergeErr &&
				a.merged == b.merged && a.mergedNumber == b.mergedNumber && a.mergedProjectID == b.mergedProjectID
		})
	}
	return entry.view
}

func (entry *composerPRThreadEntry) publish(s *chatState) {
	composerPRBarMu.Lock()
	sig := entry.view
	composerPRBarMu.Unlock()
	if sig == nil {
		return
	}
	postFileManagerUI(s, nil, func() {
		if s.isClosed() {
			return
		}
		composerPRBarMu.Lock()
		snap := entry.snapshotLocked()
		composerPRBarMu.Unlock()
		sig.Set(snap)
	})
}

// headerGitObs 返回指定会话当前的 Git 刷新序号与状态指纹，用于感知切会话、回合结束与 git 刷新（不做 IO）。
func headerGitObs(s *chatState, threadID string) (uint64, string) {
	if s == nil || threadID == "" {
		return 0, ""
	}
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	seq := hs.gitSeq[threadID]
	st, ok := hs.git[threadID]
	if !ok {
		return seq, ""
	}
	return seq, fmt.Sprintf("%s|%s|%d|%d|%d|%v|%v",
		st.Branch, st.Head, st.Changes, st.Ahead, st.Behind, st.HasUpstream, st.Detached)
}

func threadSnapshotForPRBar(s *chatState, threadID string) (Thread, bool) {
	if s == nil || threadID == "" {
		return Thread{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, th := range s.threads {
		if th.ID == threadID {
			return th, true
		}
	}
	return Thread{}, false
}

func archivedThreadSnapshotForPRBar(threadID string) (Thread, bool) {
	if threadID == "" {
		return Thread{}, false
	}
	globalArchiveState.mu.Lock()
	defer globalArchiveState.mu.Unlock()
	for _, th := range globalArchiveState.threads {
		if th.ID == threadID {
			return th, true
		}
	}
	return Thread{}, false
}

func parsePRNumberFromTitle(title string) int {
	m := composerPRNumberPattern.FindStringSubmatch(title)
	if len(m) != 2 {
		return 0
	}
	n, err := strconv.Atoi(m[1])
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func startPRThreadStateRefreshLocked(s *chatState, flowClient gitPRFlowClient, entry *composerPRThreadEntry, threadID string) {
	entry.seq++
	seq := entry.seq
	entry.loading = true

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), composerPRStateTimeout)
		defer cancel()
		state, ok, err := flowClient.GitPRThreadState(ctx, threadID)

		s.mu.Lock()
		closed := s.closed
		s.mu.Unlock()

		composerPRBarMu.Lock()
		if closed || entry.seq != seq {
			composerPRBarMu.Unlock()
			return
		}
		entry.loading = false
		entry.loadedOnce = true
		if err == nil {
			entry.hasPR = ok && state.Number > 0
			if entry.hasPR {
				entry.state = state
			} else {
				entry.state = git.PRThreadState{}
			}
		}
		composerPRBarMu.Unlock()
		entry.publish(s)
		s.invalidate()
	}()
}

// syncComposerPRThreadState 根据切会话、回合结束与 Git 状态刷新事件按需触发一次异步状态刷新。
func syncComposerPRThreadState(s *chatState, threadID string, isRunning bool) {
	if s == nil || s.client == nil || s.embeddedBee || threadID == "" {
		return
	}
	flowClient, ok := s.client.(gitPRFlowClient)
	if !ok || flowClient == nil {
		return
	}

	curGitSeq, curGitSnap := headerGitObs(s, threadID)

	composerPRBarMu.Lock()
	st := getComposerPRBarStateLocked(s)
	entry := getComposerPRThreadEntryLocked(st, threadID)
	if entry.merged || entry.merging {
		entry.lastGitSeq = curGitSeq
		entry.lastGitSnap = curGitSnap
		entry.wasRunning = isRunning
		composerPRBarMu.Unlock()
		return
	}
	needRefresh := false
	switch {
	case !entry.loadedOnce && !entry.loading:
		needRefresh = true
	case curGitSeq != entry.lastGitSeq || curGitSnap != entry.lastGitSnap:
		needRefresh = true
	case entry.wasRunning && !isRunning:
		needRefresh = true
	}
	entry.lastGitSeq = curGitSeq
	entry.lastGitSnap = curGitSnap
	entry.wasRunning = isRunning
	if needRefresh {
		startPRThreadStateRefreshLocked(s, flowClient, entry, threadID)
	}
	composerPRBarMu.Unlock()
}

// refreshComposerPRThreadState 主动触发一次 PR 分支状态异步刷新（点击主按钮或流程失败后调用）。
func refreshComposerPRThreadState(s *chatState, threadID string) {
	if s == nil || s.client == nil || s.embeddedBee || threadID == "" {
		return
	}
	flowClient, ok := s.client.(gitPRFlowClient)
	if !ok || flowClient == nil {
		return
	}
	composerPRBarMu.Lock()
	st := getComposerPRBarStateLocked(s)
	entry := getComposerPRThreadEntryLocked(st, threadID)
	if !entry.merging && !entry.merged {
		startPRThreadStateRefreshLocked(s, flowClient, entry, threadID)
	}
	composerPRBarMu.Unlock()
}

func startComposerPRMergeFlow(s *chatState, threadID string, number int, method, from string) {
	if s == nil || s.client == nil || threadID == "" || number <= 0 {
		return
	}
	flowClient, ok := s.client.(gitPRFlowClient)
	if !ok || flowClient == nil {
		return
	}
	method = gitPRCurrentMergeMethod(method)
	projectID := ""
	if th, found := threadSnapshotForPRBar(s, threadID); found {
		projectID = th.ProjectID
	}

	composerPRBarMu.Lock()
	st := getComposerPRBarStateLocked(s)
	entry := getComposerPRThreadEntryLocked(st, threadID)
	if entry.merging || entry.merged {
		composerPRBarMu.Unlock()
		return
	}
	entry.merging = true
	entry.mergeMethod = method
	entry.failedStep = ""
	entry.mergeErr = ""
	entry.mergedNumber = number
	if projectID != "" {
		entry.mergedProjectID = projectID
	}
	initialStep := from
	if initialStep == "" {
		initialStep = composerPRMergeSteps[0].key
	}
	entry.activeStep = initialStep
	entry.completedSteps = make(map[string]bool)
	for _, step := range composerPRMergeSteps {
		if step.key == initialStep {
			break
		}
		entry.completedSteps[step.key] = true
	}
	composerPRBarMu.Unlock()
	entry.publish(s)
	s.invalidate()

	go func() {
		onStep := func(step string) {
			if s.isClosed() {
				return
			}
			composerPRBarMu.Lock()
			if entry.completedSteps == nil {
				entry.completedSteps = make(map[string]bool)
			}
			for _, candidate := range composerPRMergeSteps {
				if candidate.key == step {
					break
				}
				entry.completedSteps[candidate.key] = true
			}
			entry.activeStep = step
			composerPRBarMu.Unlock()
			entry.publish(s)
			s.invalidate()
		}

		failedStep, err := flowClient.GitPRMergeFlow(context.Background(), threadID, number, method, from, onStep)
		if s.isClosed() {
			return
		}
		th, _ := threadSnapshotForPRBar(s, threadID)

		composerPRBarMu.Lock()
		entry.merging = false
		if err != nil {
			entry.failedStep = failedStep
			entry.mergeErr = err.Error()
			composerPRBarMu.Unlock()
			entry.publish(s)
			refreshComposerPRThreadState(s, threadID)
			s.invalidate()
			return
		}
		entry.activeStep = ""
		entry.failedStep = ""
		entry.mergeErr = ""
		entry.merged = true
		entry.mergedNumber = number
		if entry.mergedProjectID == "" {
			entry.mergedProjectID = th.ProjectID
		}
		if entry.completedSteps == nil {
			entry.completedSteps = make(map[string]bool)
		}
		for _, step := range composerPRMergeSteps {
			entry.completedSteps[step.key] = true
		}
		composerPRBarMu.Unlock()
		entry.publish(s)
		s.gitChanged(threadID)
		s.refreshGitPRList()
	}()
}

// composerPRMergedSnapshot 从内存态与会话快照判断当前会话是否处于「已合并」只读归档态（不做 IO）。
func composerPRMergedSnapshot(s *chatState, threadID string, currentThread *Thread) (merged bool, number int, projectID string) {
	if s == nil || s.embeddedBee || threadID == "" {
		return false, 0, ""
	}
	snap := snapshotComposerPRThread(s, threadID)
	if snap.merged {
		num := snap.mergedNumber
		if num <= 0 {
			num = snap.state.Number
		}
		projID := snap.mergedProjectID
		if projID == "" && currentThread != nil {
			projID = currentThread.ProjectID
		}
		if num <= 0 && currentThread != nil {
			num = parsePRNumberFromTitle(currentThread.Title)
		}
		return true, num, projID
	}

	if currentThread != nil && strings.HasPrefix(currentThread.Title, composerPRMergedTitlePrefix) {
		num := snap.state.Number
		if num <= 0 {
			num = parsePRNumberFromTitle(currentThread.Title)
		}
		return true, num, currentThread.ProjectID
	}

	if archived, ok := archivedThreadSnapshotForPRBar(threadID); ok && strings.HasPrefix(archived.Title, composerPRMergedTitlePrefix) {
		num := snap.state.Number
		if num <= 0 {
			num = parsePRNumberFromTitle(archived.Title)
		}
		return true, num, archived.ProjectID
	}

	return false, 0, ""
}

// renderComposerPRMergedBar 在会话处于「已合并」只读归档态时替代输入框编辑区渲染状态条与新建会话按钮。
func renderComposerPRMergedBar(s *chatState, threadID string, currentThread *Thread) bool {
	merged, number, projectID := composerPRMergedSnapshot(s, threadID, currentThread)
	if !merged {
		return false
	}

	label := locale.T("cmpPRMerged")
	if number > 0 {
		label = locale.T("cmpPRMergedNumber", "number", number)
	}

	banner := ui.Row().Key("composer-pr-merged-bar").
		Label(label).
		Style(style.Width(style.Fill), style.NoShrink(true), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space3), style.Padding(Space3, Space4), style.Radius(RadiusLG), style.BorderWidth(Hairline), style.BorderColor(ThemePlan().Alpha(0.30)), style.Background(ThemePlan().Alpha(0.12)))

	banner.Children(func() {
		ui.Row().Key("composer-pr-merged-info").
			Style(style.Align(style.Center), style.Gap(Space2), style.Grow(1), style.MinWidth(0)).
			Children(func() {
				ui.Icon(IconMerge()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(ThemePlan()))
				ui.Text(label).
					Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
			})

		Button(ButtonOpts{
			Key:     "composer-pr-new-thread-btn",
			Text:    locale.T("cmpNewChat"),
			Icon:    IconPlus(),
			Variant: ButtonSecondary,
			Size:    ControlSM,
			OnClick: func() {
				if projectID != "" {
					s.createThread(projectID)
					return
				}
				s.createNewThread()
			},
		})
	})

	return true
}

func composerPRPrimaryButtonSpec(state git.PRThreadState) (text string, disabled bool, variant ButtonVariant) {
	if state.Dirty {
		return locale.T("cmpPRDirtyChanges"), true, ButtonSecondary
	}
	if state.LocalCommits > 0 && !state.CrossRepo {
		return locale.T("cmpPRPushAndMerge"), false, ButtonPrimary
	}
	return locale.T("cmpPRMerge"), false, ButtonPrimary
}

func composerPRStepLabel(stepKey string) string {
	for _, step := range composerPRMergeSteps {
		if step.key == stepKey {
			return locale.T(step.labelKey)
		}
	}
	return stepKey
}

// renderComposerPRBar 在输入卡片正上方渲染 PR 会话条：显示 PR 状态、合并确认浮层以及四步合并进度与重试。
func renderComposerPRBar(s *chatState, threadID string) {
	if s == nil || s.embeddedBee || threadID == "" {
		return
	}
	if _, ok := s.client.(gitPRFlowClient); !ok {
		return
	}

	v := &s.composerView
	if v.prBarThread != threadID {
		v.prBarThread = threadID
		v.prBarShown = false
		v.prConfirmOpen = false
		v.prConfirmOpenSig = nil
	}
	confirmSig := v.prConfirmOpenSignal()
	ui.Watch(confirmSig.Get, func(on, _ bool) {
		v.prConfirmOpen = on
	})

	ui.Shortcut(0, ui.KeyEscape, func() {
		if confirmSig.Peek() {
			confirmSig.Set(false)
		}
	})

	prSig := composerPRThreadSignal(s, threadID)
	catalog := s.catalogSignal()
	// 归档列表加载完成时经设置状态通知聊天窗口。
	archiveSig := sidebarSettingsSignal(s)
	gitSig := getChatHeaderState(s).gitSignal()
	mergedMemo := ui.NewMemo(func() bool {
		_ = prSig.Get()
		_ = catalog.Get()
		_ = archiveSig.Get()
		th, hasThread := threadSnapshotForPRBar(s, threadID)
		var currentThreadPtr *Thread
		if hasThread {
			currentThreadPtr = &th
		}
		merged, _, _ := composerPRMergedSnapshot(s, threadID, currentThreadPtr)
		return merged
	})
	type refreshKey struct {
		seq             uint64
		git             string
		running, merged bool
	}
	ui.Watch(func() refreshKey {
		_ = catalog.Get()
		_ = gitSig.Get()
		th, hasThread := threadSnapshotForPRBar(s, threadID)
		seq, git := headerGitObs(s, threadID)
		return refreshKey{seq, git, hasThread && (th.IsRunning || th.SwarmBusy), mergedMemo.Get()}
	}, func(key, _ refreshKey) {
		if !key.merged {
			syncComposerPRThreadState(s, threadID, key.running)
		}
	})
	visibleMemo := ui.NewMemo(func() bool {
		snap := prSig.Get()
		return !mergedMemo.Get() && (snap.hasPR || snap.merging || snap.mergeErr != "")
	})

	ui.Watch(visibleMemo.Get, func(vis, _ bool) {
		if vis {
			v.prBarShown = true
		} else {
			v.prBarShown = false
			confirmSig.Set(false)
		}
	})

	collapseMotion := motionCollapse()
	ui.Show(visibleMemo, func() {
		wrap := ui.Column().Key("composer-pr-bar").
			Style(style.Dynamic(func() style.Attr {
				return style.Of(
					style.Width(style.Fill),
					style.NoShrink(true),
					style.Padding(0, Space4),
					style.Margin(0, 0, -(Space3+planBarOverlap), 0),
					style.Overflow(style.Clip), collapseMotion,
				)
			}))
		wrap.Children(func() {
			ui.Column().Key("composer-pr-bar-strip").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(style.Fill),
						style.NoShrink(true),
						style.Padding(0, 0, planBarOverlap, 0),
						style.BorderWidth(Hairline), style.BorderWidth(Hairline, Hairline, 0, Hairline),
						style.BorderColor(ThemeBorder()),
						style.Background(buttonOverlay(ThemeSurface(), ThemeOverlayHover())),
						style.Radius(RadiusLG, RadiusLG, 0, 0),
					)
				})).
				Children(func() {
					modeMemo := ui.NewMemo(func() bool {
						snap := prSig.Get()
						return snap.merging || snap.mergeErr != ""
					})
					ui.Show(modeMemo, func() {
						renderComposerPRFlowBar(s, threadID, prSig)
					}, func() {
						renderComposerPRIdleBar(s, threadID)
					})
				})
		})
	})
}

func renderComposerPRIdleBar(s *chatState, threadID string) {
	v := &s.composerView
	confirmSig := v.prConfirmOpenSignal()
	snap := composerPRThreadSignal(s, threadID).Get

	ui.Row().Key("composer-pr-bar-head").
		Label(func() string { return fmt.Sprintf("PR #%d", snap().state.Number) }).
		Style(style.Width(style.Fill), style.Height(ControlLG), style.Padding(0, Space3, 0, Space4), style.Gap(Space2), style.Align(style.Center)).
		Children(func() {
			ui.Row().Key("composer-pr-bar-left").
				Style(style.Grow(1), style.MinWidth(0), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					if composerPRIdleRenderHook != nil {
						composerPRIdleRenderHook()
					}
					ui.Icon(IconGitPullRequest()).Style(style.Dynamic(func() style.Attr {
						return style.Of(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeAccent()))
					}))
					ui.Text(func() string {
						return fmt.Sprintf("#%d", snap().state.Number)
					}).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.NoShrink(true))
						}))
					ui.Show(func() bool { return snap().state.LocalCommits > 0 }, func() {
						ui.Row().
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Padding(Space0, Space2), style.Radius(RadiusPill), style.Background(ThemeAccent().Alpha(0.12)), style.NoShrink(true))
							})).
							Children(func() {
								ui.Text(func() string {
									return locale.T("cmpPRLocalCommitsBadge", "count", snap().state.LocalCommits)
								}).
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(ThemeAccent()), style.SingleLine(true))
									}))
							})
					})
					ui.Show(func() bool { return snap().state.CrossRepo }, func() {
						ui.Row().
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Padding(Space0, Space2), style.Radius(RadiusPill), style.Background(ThemeWarning().Alpha(0.12)), style.NoShrink(true))
							})).
							Children(func() {
								ui.Text("Fork").
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(ThemeWarning()), style.SingleLine(true))
									}))
							})
					})
				})

			buttonText := func() string {
				text, _, _ := composerPRPrimaryButtonSpec(snap().state)
				return text
			}
			isDirty := func() bool { return snap().state.Dirty }
			windowActive := ui.Current().WindowActive()
			mergeBtn := ui.ButtonBase().Key("composer-pr-merge-btn").
				Label(buttonText).Disabled(isDirty).
				Style(style.Dynamic(func() style.Attr {
					_, off, variant := composerPRPrimaryButtonSpec(snap().state)
					colors := buttonColors{accent: ThemeAccent(), accentHover: ThemeAccentHover(), accentPressed: ThemeAccentPressed()}
					win := windowActive.Get()
					st := style.Of(style.Height(ControlSM), style.Radius(RadiusSM), style.Padding(0, Space3), style.Align(style.Center))
					st = style.Of(st, style.TextColor(buttonForeground(variant, false, off, ThemePrimaryText(), ThemeSecondaryText(), ThemeTertiaryText(), ThemeOnAccent(), ThemeDanger())))
					st = style.Of(st, style.Background(buttonBackground(variant, false, win, 0, 0, colors)))
					if off {
						st = style.Of(st, style.BorderWidth(Hairline), style.BorderColor(ThemeBorder()))
					} else {
						pressedBg := style.Background(buttonBackground(variant, false, win, 1, 1, colors))
						st = style.Of(st, style.Hover(style.Background(buttonBackground(variant, false, win, 1, 0, colors))))
						if !reduceMotion() {
							st = style.Of(st, style.Pose(style.Transform{Scale: 1}), style.Pressed(pressedBg, style.Scale(buttonPressScale)))
						} else {
							st = style.Of(st, style.Pressed(pressedBg))
						}
					}
					return style.Of(st, motionStyle(buttonMotionStyle))
				})).OnClick(func() {
				if togglePopoverOpen(confirmSig) {
					refreshComposerPRThreadState(s, threadID)
				}
			})
			focusRing(mergeBtn)
			mergeBtn.Children(func() {
				ui.Text(buttonText).Style(style.Dynamic(func() style.Attr { return style.FontSize(uiFont(TypeFootnote)) }))
			})

			anchoredPopover(mergeBtn, anchoredPopoverProps{
				Key:       "composer-pr-merge-popover",
				Open:      confirmSig,
				Align:     AboveEnd,
				MaxWidth:  composerPRPopoverMaxWidth,
				OnDismiss: func() { confirmSig.Set(false) },
			}, func(_ ui.Element) {
				renderComposerPRMergePopover(s, threadID)
			})
		})
}

func renderComposerPRMergePopover(s *chatState, threadID string) {
	v := &s.composerView
	confirmSig := v.prConfirmOpenSignal()
	prSig := composerPRThreadSignal(s, threadID)

	popoverCard(ui.Column()).
		Style(style.Width(composerPRPopoverMaxWidth), style.Padding(Space4), style.Gap(Space3)).
		Children(func() {
			ui.Row().Key("composer-pr-merge-popover-head").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2)).
				Children(func() {
					ui.Text(func() string {
						return locale.T("cmpPRMergeModalTitle", "number", prSig.Get().state.Number)
					}).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeHeading)), style.FontWeight(600), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
						}))
					ui.Show(func() bool { return prSig.Get().state.CrossRepo }, func() {
						ui.Row().Key("composer-pr-merge-popover-fork").
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.Padding(Space0, Space2), style.Radius(RadiusPill), style.Background(ThemeWarning().Alpha(0.12)))
							})).
							Children(func() {
								ui.Text("Fork").
									Style(style.Dynamic(func() style.Attr {
										return style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500), style.TextColor(ThemeWarning()), style.SingleLine(true))
									}))
							})
					})
				})

			ui.Row().Key("composer-pr-merge-methods").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.Width(style.Fill), style.Padding(Space0), style.Gap(Space0), style.Radius(RadiusSM), style.Background(ThemeOverlayHover()))
				})).
				Children(func() {
					feedbackMotion := motionFeedback()
					for _, m := range []string{"squash", "merge", "rebase"} {
						methodVal := m
						isActive := func() bool {
							return gitPRCurrentMergeMethod(prSig.Get().mergeMethod) == methodVal
						}
						btn := ui.ButtonBase().Key("composer-pr-method-" + methodVal).
							Label(gitPRMergeMethodShortLabel(methodVal)).
							Style(style.Dynamic(func() style.Attr {
								st := style.Of(
									style.Grow(1),
									style.Height(ControlSM),
									style.Align(style.Center),
									style.Justify(style.Center),
									style.Radius(RadiusXS),
								)
								if isActive() {
									st = style.Of(st, style.Background(ThemeSurface()))
									st = style.Of(st, style.BorderWidth(Hairline))
									st = style.Of(st, style.BorderColor(ThemeHairline()))
								} else {
									st = style.Of(st, style.Hover(style.Background(ThemeOverlayHover())))
								}
								return style.Of(st, feedbackMotion)
							})).
							OnClick(func() {
								composerPRBarMu.Lock()
								st := getComposerPRBarStateLocked(s)
								entry := getComposerPRThreadEntryLocked(st, threadID)
								entry.mergeMethod = methodVal
								composerPRBarMu.Unlock()
								entry.publish(s)
								s.invalidate()
							})
						focusRing(btn)
						btn.Children(func() {
							ui.Text(gitPRMergeMethodShortLabel(methodVal)).
								Style(style.Dynamic(func() style.Attr {
									fg := ThemeSecondaryText()
									if isActive() {
										fg = ThemePrimaryText()
									}
									return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(fg), style.SingleLine(true))
								}))
						})
					}
				})

			ui.Row().Key("composer-pr-merge-commits").
				Style(style.Dynamic(func() style.Attr {
					return style.Of(
						style.Width(style.Fill),
						style.Padding(Space2, Space3),
						style.Radius(RadiusSM),
						style.BorderWidth(Hairline),
						style.BorderColor(ThemeHairline()),
						style.Background(ThemeSurface()),
					)
				})).
				Children(func() {
					ui.Text(func() string {
						st := prSig.Get().state
						switch {
						case st.Dirty:
							return locale.T("cmpPRSummaryDirty")
						case st.LocalCommits > 0 && st.CrossRepo:
							return locale.T("cmpPRSummaryFork", "count", st.LocalCommits)
						case st.LocalCommits > 0:
							return locale.T("cmpPRSummaryPush", "count", st.LocalCommits)
						default:
							return locale.T("cmpPRSummaryRemoteOnly")
						}
					}).
						Style(style.Dynamic(func() style.Attr {
							summaryColor := ThemeSecondaryText()
							if prSig.Get().state.Dirty {
								summaryColor = ThemeWarning()
							}
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(summaryColor))
						}))
				})

			ui.Row().Key("composer-pr-merge-actions").
				Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space2)).
				Children(func() {
					Button(ButtonOpts{
						Key:     "composer-pr-merge-cancel",
						Text:    locale.T("commonCancel"),
						Variant: ButtonGhost,
						Size:    ControlSM,
						OnClick: func() { confirmSig.Set(false) },
					})
					renderConfirm := func(text string) {
						Button(ButtonOpts{
							Key:      "composer-pr-merge-confirm",
							Text:     text,
							Variant:  ButtonPrimary,
							Size:     ControlSM,
							Disabled: func() bool { snap := prSig.Get(); return snap.state.Dirty || snap.merging },
							OnClick: func() {
								confirmSig.Set(false)
								snap := prSig.Peek()
								startComposerPRMergeFlow(s, threadID, snap.state.Number, gitPRCurrentMergeMethod(snap.mergeMethod), "")
							},
						})
					}
					ui.Show(func() bool {
						st := prSig.Get().state
						return st.LocalCommits > 0 && !st.CrossRepo
					}, func() {
						renderConfirm(locale.T("cmpPRConfirmPushAndMerge"))
					}, func() {
						renderConfirm(locale.T("cmpHeaderConfirmMerge"))
					})
				})
		})
}

func renderComposerPRFlowBar(s *chatState, threadID string, prSig *ui.Signal[composerPRThreadSnapshot]) {
	showErrMemo := ui.NewMemo(func() bool {
		snap := prSig.Get()
		return !snap.merging && snap.mergeErr != ""
	})

	ui.Column().
		Style(style.Width(style.Fill), style.Padding(Space2, Space3, Space2, Space4), style.Gap(Space2)).
		Children(func() {
			ui.Row().Key("composer-pr-flow-steps").
				Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2)).
				Children(func() {
					ui.Row().Key("composer-pr-flow-step-list").
						Style(style.Align(style.Center), style.Wrap(true), style.Gap(Space2), style.Grow(1), style.MinWidth(0)).
						Children(func() {
							for i, step := range composerPRMergeSteps {
								if i > 0 {
									ui.Text("→").
										Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeTertiaryText()), style.SingleLine(true))
								}
								renderComposerPRStepItem(step.key, locale.T(step.labelKey), prSig)
							}
						})

					ui.Show(showErrMemo, func() {
						Button(ButtonOpts{
							Key:     "composer-pr-retry-btn",
							Text:    locale.T("commonRetry"),
							Variant: ButtonPrimary,
							Size:    ControlSM,
							OnClick: func() {
								snap := prSig.Peek()
								prNum := snap.mergedNumber
								if prNum <= 0 {
									prNum = snap.state.Number
								}
								startComposerPRMergeFlow(s, threadID, prNum, snap.mergeMethod, snap.failedStep)
							},
						})
					})
				})

			ui.Show(showErrMemo, func() {
				ui.Row().Key("composer-pr-flow-error").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2), style.Padding(Space1, Space2), style.Radius(RadiusSM), style.BorderWidth(Hairline), style.BorderColor(ThemeDanger().Alpha(0.30)), style.Background(ThemeDanger().Alpha(0.12))).
					Children(func() {
						ui.Icon(IconAlertTriangle()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeDanger()))
						ui.Text(func() string {
							snap := prSig.Get()
							if snap.failedStep != "" {
								return locale.T("cmpPRStepFailedWithErr", "step", composerPRStepLabel(snap.failedStep), "err", snap.mergeErr)
							}
							return locale.T("cmpPRMergeFailedWithErr", "err", snap.mergeErr)
						}).
							Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()), style.Grow(1), style.MinWidth(0))
					})
			})
		})
}

func renderComposerPRStepItem(stepKey, stepLabel string, prSig *ui.Signal[composerPRThreadSnapshot]) {
	const (
		stepPending = iota
		stepRunning
		stepDone
		stepFailed
	)
	stepState := func() int {
		snap := prSig.Get()
		switch {
		case snap.completedSteps[stepKey]:
			return stepDone
		case snap.merging && snap.activeStep == stepKey:
			return stepRunning
		case !snap.merging && snap.mergeErr != "" && snap.failedStep == stepKey:
			return stepFailed
		default:
			return stepPending
		}
	}

	ui.Row().Key("composer-pr-step-"+stepKey).
		Style(style.Align(style.Center), style.Gap(Space1), style.NoShrink(true)).
		Children(func() {
			ui.DynamicOn(stepState, func(state int) {
				switch state {
				case stepDone:
					ui.Icon(IconCheck()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSuccess()))
				case stepRunning:
					renderRunningGlyph("composer-pr-step-run-"+stepKey, IconSM, ThemeAccent())
				case stepFailed:
					ui.Icon(IconCircleX()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeDanger()))
				default:
					ui.Icon(IconCircleSmall()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeTertiaryText()))
				}
			})
			ui.Text(stepLabel).
				Style(style.Dynamic(func() style.Attr {
					textColor := ThemeTertiaryText()
					switch stepState() {
					case stepDone:
						textColor = ThemeSecondaryText()
					case stepRunning:
						textColor = ThemePrimaryText()
					case stepFailed:
						textColor = ThemeDanger()
					}
					return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(textColor), style.SingleLine(true))
				}))
		})
}
