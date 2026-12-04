package mcodeui

import (
	"context"
	"fmt"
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
	var completed map[string]bool
	if len(entry.completedSteps) > 0 {
		completed = make(map[string]bool, len(entry.completedSteps))
		for k, v := range entry.completedSteps {
			completed[k] = v
		}
	}
	return composerPRThreadSnapshot{
		state:           entry.state,
		hasPR:           entry.hasPR,
		mergeMethod:     gitPRCurrentMergeMethod(entry.mergeMethod),
		merging:         entry.merging,
		activeStep:      entry.activeStep,
		completedSteps:  completed,
		failedStep:      entry.failedStep,
		mergeErr:        entry.mergeErr,
		merged:          entry.merged,
		mergedNumber:    entry.mergedNumber,
		mergedProjectID: entry.mergedProjectID,
	}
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
	s.invalidate()

	go func() {
		onStep := func(step string) {
			composerPRBarMu.Lock()
			if s.closed {
				composerPRBarMu.Unlock()
				return
			}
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
			s.invalidate()
		}

		failedStep, err := flowClient.GitPRMergeFlow(context.Background(), threadID, number, method, from, onStep)

		composerPRBarMu.Lock()
		if s.closed {
			composerPRBarMu.Unlock()
			return
		}
		entry.merging = false
		if err != nil {
			entry.failedStep = failedStep
			entry.mergeErr = err.Error()
			composerPRBarMu.Unlock()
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
			if th, found := threadSnapshotForPRBar(s, threadID); found {
				entry.mergedProjectID = th.ProjectID
			}
		}
		if entry.completedSteps == nil {
			entry.completedSteps = make(map[string]bool)
		}
		for _, step := range composerPRMergeSteps {
			entry.completedSteps[step.key] = true
		}
		composerPRBarMu.Unlock()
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
		Style(ui.Style{Width: style.Fill, NoShrink: true, Align: style.Center, Justify: style.SpaceBetween, Gap: Space3, Padding: style.Pad(

			Space3, Space4), Radius: RadiusLG, BorderWidth: Hairline, BorderColor: ThemePlan().Alpha(0.30), Background: ThemePlan().Alpha(0.12)})

	banner.Children(func() {
		ui.Row().Key("composer-pr-merged-info").
			Style(ui.Style{Align: style.Center, Gap: Space2, Grow: 1, MinWidth: style.Px(

				0)}).
			Children(func() {
				ui.Icon(IconMerge()).Style(ui.Style{Width: style.Px(IconMD), Height: style.Px(IconMD), TextColor: ThemePlan()})
				ui.Text(label).
					Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1})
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
	c := ui.Current()
	if s == nil || s.embeddedBee || threadID == "" {
		return
	}
	if _, ok := s.client.(gitPRFlowClient); !ok {
		return
	}

	th, hasThread := threadSnapshotForPRBar(s, threadID)
	var currentThreadPtr *Thread
	if hasThread {
		currentThreadPtr = &th
	}
	if merged, _, _ := composerPRMergedSnapshot(s, threadID, currentThreadPtr); merged {
		return
	}

	isRunning := hasThread && (th.IsRunning || th.SwarmBusy)
	syncComposerPRThreadState(s, threadID, isRunning)

	snap := snapshotComposerPRThread(s, threadID)
	visible := snap.hasPR || snap.merging || snap.mergeErr != ""

	v := &s.composerView
	if v.prBarThread != threadID {
		v.prBarThread = threadID
		v.prBarShown = false
		v.prConfirmOpen = false
	}
	if !visible && !v.prBarShown {
		return
	}
	if snap.merging && v.prConfirmOpen {
		v.prConfirmOpen = false
	}
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if v.prConfirmOpen && c.Shortcut(0, ui.KeyEscape) {
		v.prConfirmOpen = false
	}

	wrap := ui.Column().Key("composer-pr-bar").Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(0, Space4)})
	if visible && !v.prBarShown {
		v.prBarShown = true
		if !reduceMotion() {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			wrap.Jump("composer-pr-bar/show", 0)
		}
	}
	show := float32(1)
	if !visible {
		show = 0
	}
	var k float32
	if reduceMotion() {
		k = wrap.Jump("composer-pr-bar/show", show)
	} else {
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		k = wrap.AnimateTo("composer-pr-bar/show", show, ui.Animation{
			Duration: animateDuration(DurBase),
			Ease:     motionEaseStandard,
		})
	}
	if !visible && k == 0 {
		wrap.Hidden(true)
		v.prBarShown = false
		return
	}
	// 与 renderComposerPlanBar 一致：负下边距抵掉列间距并让输入卡片（或下一条）盖住底部重叠区。
	// TODO(mygo 1.0): .Margin is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	wrap.Margin(0, 0, -(Space3 + planBarOverlap*k), 0)
	wrap.Children(func() {
		strip := ui.Column().Key("composer-pr-bar-strip").
			Style(ui.Style{Width: style.Fill, NoShrink: true, Padding: style.Pad(

				0, 0, planBarOverlap, 0), Corners: style.Round(

				RadiusLG, RadiusLG, 0, 0), BorderWidth: Hairline, BorderColor: ThemeBorder(), Borders: style.Pad(

				Hairline, Hairline, 0, Hairline), Background: ThemeOverlayHover().Over(ThemeSurface())})

		strip.Children(func() {
			if snap.merging || snap.mergeErr != "" {
				renderComposerPRFlowBar(s, threadID, snap)
			} else {
				renderComposerPRIdleBar(s, threadID, snap)
			}
		})

		if h := strip.LayoutBounds().H; h > 0 && k < 1 {
			// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Height is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .ClipY is not in 1.0: see docs/ui/migration.md
			wrap.ClipY().Height(k * h).Opacity(k)
		} else if k < 1 {
			// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			wrap.Opacity(k)
		}
	})
}

func renderComposerPRIdleBar(s *chatState, threadID string, snap composerPRThreadSnapshot) {
	v := &s.composerView
	prNumText := fmt.Sprintf("#%d", snap.state.Number)

	ui.Row().Key("composer-pr-bar-head").
		Label("PR " + prNumText).
		Style(ui.Style{Width: style.Fill, Height: style.Px(
			ControlLG), Padding: style.Pad(

			0, Space3, 0, Space4), Gap: Space2, Align: style.Center}).
		Children(func() {
			ui.Row().Key("composer-pr-bar-left").
				Style(ui.Style{Grow: 1, MinWidth: style.Px(
					0), Gap: Space2, Align: style.Center}).
				Children(func() {
					ui.Icon(IconGitPullRequest()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeAccent()})
					ui.Text(prNumText).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText(), MaxLines: 1, NoShrink: true})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if snap.state.LocalCommits > 0 {
						ui.Row().Key("composer-pr-local-commits").
							Style(ui.Style{Padding: style.Pad(Space0, Space2), Radius: RadiusPill, Background: ThemeAccent().Alpha(0.12), NoShrink: true}).
							Children(func() {
								ui.Text(locale.T("cmpPRLocalCommitsBadge", "count", snap.state.LocalCommits)).
									Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeAccent(), MaxLines: 1})
							})
					}
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if snap.state.CrossRepo {
						ui.Row().Key("composer-pr-fork-badge").
							Style(ui.Style{Padding: style.Pad(Space0, Space2), Radius: RadiusPill, Background: ThemeWarning().Alpha(0.12), NoShrink: true}).
							Children(func() {
								ui.Text("Fork").
									Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeWarning(), MaxLines: 1})
							})
					}
				})

			btnText, btnDisabled, btnVariant := composerPRPrimaryButtonSpec(snap.state)
			mergeBtn := Button(ButtonOpts{
				Key:      "composer-pr-merge-btn",
				Text:     btnText,
				Variant:  btnVariant,
				Size:     ControlSM,
				Disabled: btnDisabled,
				OnClick: func() {
					if togglePopoverOpen(&v.prConfirmOpen) {
						refreshComposerPRThreadState(s, threadID)
					}
				},
			})

			anchoredPopover(mergeBtn, anchoredPopoverProps{
				Key:       "composer-pr-merge-popover",
				Open:      &v.prConfirmOpen,
				Align:     AboveEnd,
				MaxWidth:  composerPRPopoverMaxWidth,
				OnDismiss: func() { v.prConfirmOpen = false },
			}, func(_ ui.Element) {
				renderComposerPRMergePopover(s, threadID, snap)
			})
		})
}

func renderComposerPRMergePopover(s *chatState, threadID string, snap composerPRThreadSnapshot) {
	v := &s.composerView
	method := gitPRCurrentMergeMethod(snap.mergeMethod)

	popoverCard(ui.Column().Key("composer-pr-merge-card").Style(ui.Style{Width: style.Px(composerPRPopoverMaxWidth), Padding: style.Pad(Space4), Gap: Space3})).Children(func() {
		ui.Row().Key("composer-pr-merge-popover-head").
			Style(ui.Style{Width: style.Fill, Align: style.Center, Justify: style.SpaceBetween, Gap: Space2}).
			Children(func() {
				ui.Text(locale.T("cmpPRMergeModalTitle", "number", snap.state.Number)).
					Style(ui.Style{FontSize: uiFont(TypeHeading), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if snap.state.CrossRepo {
					ui.Row().Key("composer-pr-merge-popover-fork").
						Style(ui.Style{Padding: style.Pad(Space0, Space2), Radius: RadiusPill, Background: ThemeWarning().Alpha(0.12)}).
						Children(func() {
							ui.Text("Fork").
								Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: ThemeWarning(), MaxLines: 1})
						})
				}
			})

		ui.Row().Key("composer-pr-merge-methods").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space0), Gap: Space0, Radius: RadiusSM, Background: ThemeOverlayHover()}).
			Children(func() {
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, m := range []string{"squash", "merge", "rebase"} {
					methodVal := m
					active := method == methodVal
					// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
					btn := ui.ButtonBase().Key("composer-pr-method-" + methodVal).
						Label(gitPRMergeMethodShortLabel(methodVal)).
						Style(ui.Style{Grow: 1, Height: style.Px(
							ControlSM), Align: style.Center, Justify: style.Center, Radius: RadiusXS}).
						Transition(motionFeedback()).
						OnClick(func() {
							composerPRBarMu.Lock()
							st := getComposerPRBarStateLocked(s)
							entry := getComposerPRThreadEntryLocked(st, threadID)
							entry.mergeMethod = methodVal
							composerPRBarMu.Unlock()
							s.invalidate()
						})
					fg := ThemeSecondaryText()
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if active {
						// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						btn.Background(ThemeSurface()).Border(Hairline, ThemeHairline())
						fg = ThemePrimaryText()
					} else if btn.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						btn.Background(ThemeOverlayHover())
						fg = ThemePrimaryText()
					}
					focusRing(btn)
					btn.Children(func() {
						ui.Text(gitPRMergeMethodShortLabel(methodVal)).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: fg, MaxLines: 1})
					})
				}
			})

		commitSummary := locale.T("cmpPRSummaryRemoteOnly")
		summaryColor := ThemeSecondaryText()
		switch {
		case snap.state.Dirty:
			commitSummary = locale.T("cmpPRSummaryDirty")
			summaryColor = ThemeWarning()
		case snap.state.LocalCommits > 0 && snap.state.CrossRepo:
			commitSummary = locale.T("cmpPRSummaryFork", "count", snap.state.LocalCommits)
		case snap.state.LocalCommits > 0:
			commitSummary = locale.T("cmpPRSummaryPush", "count", snap.state.LocalCommits)
		}
		ui.Row().Key("composer-pr-merge-commits").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space2, Space3), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeHairline(), Background: ThemeSurface()}).
			Children(func() {
				ui.Text(commitSummary).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: summaryColor})
			})

		confirmText := locale.T("cmpHeaderConfirmMerge")
		if snap.state.LocalCommits > 0 && !snap.state.CrossRepo {
			confirmText = locale.T("cmpPRConfirmPushAndMerge")
		}
		ui.Row().Key("composer-pr-merge-actions").
			Style(ui.Style{Width: style.Fill, Justify: style.End, Gap: Space2}).
			Children(func() {
				Button(ButtonOpts{
					Key:     "composer-pr-merge-cancel",
					Text:    locale.T("commonCancel"),
					Variant: ButtonGhost,
					Size:    ControlSM,
					OnClick: func() { v.prConfirmOpen = false },
				})
				Button(ButtonOpts{
					Key:      "composer-pr-merge-confirm",
					Text:     confirmText,
					Variant:  ButtonPrimary,
					Size:     ControlSM,
					Disabled: snap.state.Dirty || snap.merging,
					OnClick: func() {
						v.prConfirmOpen = false
						startComposerPRMergeFlow(s, threadID, snap.state.Number, method, "")
					},
				})
			})
	})
}

func renderComposerPRFlowBar(s *chatState, threadID string, snap composerPRThreadSnapshot) {
	prNum := snap.mergedNumber
	if prNum <= 0 {
		prNum = snap.state.Number
	}

	ui.Column().Key("composer-pr-flow-body").
		Style(ui.Style{Width: style.Fill, Padding: style.Pad(
			Space2, Space3, Space2, Space4), Gap: Space2}).
		Children(func() {
			ui.Row().Key("composer-pr-flow-steps").
				Style(ui.Style{Width: style.Fill, Align: style.Center, Justify: style.SpaceBetween, Gap: Space2}).
				Children(func() {
					ui.Row().Key("composer-pr-flow-step-list").
						Style(ui.Style{Align: style.Center, Wrap: true, Gap: Space2, Grow: 1, MinWidth: style.Px(

							0)}).
						Children(func() {
							// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
							for i, step := range composerPRMergeSteps {
								if i > 0 {
									ui.Text("→").
										Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeTertiaryText(), MaxLines: 1})
								}
								renderComposerPRStepItem(step.key, locale.T(step.labelKey), snap)
							}
						})

					if !snap.merging && snap.mergeErr != "" {
						Button(ButtonOpts{
							Key:     "composer-pr-retry-btn",
							Text:    locale.T("commonRetry"),
							Variant: ButtonPrimary,
							Size:    ControlSM,
							OnClick: func() {
								startComposerPRMergeFlow(s, threadID, prNum, snap.mergeMethod, snap.failedStep)
							},
						})
					}
				})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !snap.merging && snap.mergeErr != "" {
				errText := locale.T("cmpPRMergeFailedWithErr", "err", snap.mergeErr)
				if snap.failedStep != "" {
					errText = locale.T("cmpPRStepFailedWithErr", "step", composerPRStepLabel(snap.failedStep), "err", snap.mergeErr)
				}
				ui.Row().Key("composer-pr-flow-error").
					Style(ui.Style{Width: style.Fill, Align: style.Center, Gap: Space2, Padding: style.Pad(

						Space1, Space2), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeDanger().Alpha(0.30), Background: ThemeDanger().Alpha(0.12)}).
					Children(func() {
						ui.Icon(IconAlertTriangle()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeDanger()})
						ui.Text(errText).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Grow: 1, MinWidth: style.Px(

								0)})
					})
			}
		})
}

func renderComposerPRStepItem(stepKey, stepLabel string, snap composerPRThreadSnapshot) {
	const (
		stepPending = iota
		stepRunning
		stepDone
		stepFailed
	)
	state := stepPending
	switch {
	case snap.completedSteps[stepKey]:
		state = stepDone
	case snap.merging && snap.activeStep == stepKey:
		state = stepRunning
	case !snap.merging && snap.mergeErr != "" && snap.failedStep == stepKey:
		state = stepFailed
	}

	ui.Row().Key("composer-pr-step-" + stepKey).
		Style(ui.Style{Align: style.Center, Gap: Space1, NoShrink: true}).
		Children(func() {
			textColor := ThemeTertiaryText()
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch state {
			case stepDone:
				ui.Icon(IconCheck()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSuccess()})
				textColor = ThemeSecondaryText()
			case stepRunning:
				renderRunningGlyph("composer-pr-step-run-"+stepKey, IconSM, ThemeAccent())
				textColor = ThemePrimaryText()
			case stepFailed:
				ui.Icon(IconCircleX()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeDanger()})
				textColor = ThemeDanger()
			default:
				ui.Icon(IconCircleSmall()).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeTertiaryText()})
			}
			ui.Text(stepLabel).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: textColor, MaxLines: 1})
		})
}
