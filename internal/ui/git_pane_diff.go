package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitDiffClient interface {
	GitIndexDiff(context.Context, string, string, bool) ([]git.FileDiff, error)
	GitStageFiles(context.Context, string, []string) error
	GitUnstageFiles(context.Context, string, []string) error
	GitStageLines(context.Context, string, string, []git.LineSel) error
	GitUnstageLines(context.Context, string, string, []git.LineSel) error
	GitDiscardLines(context.Context, string, string, []git.LineSel) (*git.Snapshot, error)
	GitResolveFileSide(context.Context, string, string, bool) error
	GitMarkResolved(context.Context, string, []string) error
	GitWriteResolved(context.Context, string, string, []byte) error
}

const gitDiffMaxBytes = 2 << 20
const gitDiffSplitWidth float32 = 560

type gitDiffKey struct {
	threadID, root, path string
	staged, conflict     bool
}

type gitDiffResult struct {
	file     git.FileDiff
	conflict *gitConflictState
	err      error
	large    bool
}

type gitDiffDiscardConfirm struct {
	key   gitDiffKey
	sels  []git.LineSel
	hunk  bool
	count int
}

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type gitDiffViewState struct {
	mu                                   sync.Mutex
	key                                  gitDiffKey
	seq, refreshSeq                      uint64
	loadedDuringRefresh                  bool
	loading, showLoading, dirty, pending bool
	pendingAction                        string
	cancel                               context.CancelFunc
	result                               *gitDiffResult
	clearSelection                       bool
	confirmDiscard                       *gitDiffDiscardConfirm
	// editor 与浮层状态只由 UI 线程读写；后台只发布不可变的加载结果。
	applied         *gitDiffResult
	appliedKey      gitDiffKey
	view            *editor.DiffState
	split, menuOpen bool
	conflictList    ui.ListState
	currentHunk     int
}

var gitDiffStates sync.Map // *gitPaneState → *gitDiffViewState

// shortcut: 面板销毁时不清理，按会话数量级可忽略；若会话量很大再接到 dispose
func gitDiffStateFor(ps *gitPaneState) *gitDiffViewState {
	v, _ := gitDiffStates.LoadOrStore(ps, &gitDiffViewState{})
	return v.(*gitDiffViewState)
}

func appendGitLineSelection(out []git.LineSel, old bool, no int) []git.LineSel {
	if no < 1 {
		return out
	}
	if n := len(out); n > 0 && out[n-1].Old == old && out[n-1].End+1 == no {
		out[n-1].End = no
		return out
	}
	return append(out, git.LineSel{Old: old, Start: no, End: no})
}

func hunkLineSelections(h git.Hunk) []git.LineSel {
	var out []git.LineSel
	for _, l := range h.Lines {
		if l.Kind == '-' {
			out = appendGitLineSelection(out, true, l.OldNo)
		}
		if l.Kind == '+' {
			out = appendGitLineSelection(out, false, l.NewNo)
		}
	}
	return out
}

// SetPatch 的选择回调返回片段 Buffer 的零基坐标，必须先映射回文件真实行号。
func diffRangeSelections(f git.FileDiff, r editor.DiffLineRange) []git.LineSel {
	var out []git.LineSel
	if r.Start < 0 || r.End < r.Start {
		return out
	}
	index := 0
	old := r.Side == editor.DiffOld
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			if l.Kind != ' ' && l.Kind != '-' && l.Kind != '+' {
				continue
			}
			if old && l.Kind == '+' || !old && l.Kind == '-' {
				continue
			}
			if index >= r.Start && index <= r.End {
				if old && l.Kind == '-' {
					out = appendGitLineSelection(out, true, l.OldNo)
				}
				if !old && l.Kind == '+' {
					out = appendGitLineSelection(out, false, l.NewNo)
				}
			}
			index++
		}
	}
	return out
}

func diffHunkSelections(f git.FileDiff, h editor.DiffHunk) []git.LineSel {
	old, next := 0, 0
	for _, patchHunk := range f.Hunks {
		oldEnd, newEnd := old, next
		for _, l := range patchHunk.Lines {
			if l.Kind == ' ' || l.Kind == '-' {
				oldEnd++
			}
			if l.Kind == ' ' || l.Kind == '+' {
				newEnd++
			}
		}
		if h.OldStart < oldEnd && h.OldEnd > old || h.NewStart < newEnd && h.NewEnd > next {
			return hunkLineSelections(patchHunk)
		}
		old, next = oldEnd, newEnd
	}
	return nil
}

func gitFilePatch(f git.FileDiff) editor.FilePatch {
	p := editor.FilePatch{OldName: f.OldPath, NewName: f.NewPath, Binary: f.Binary}
	for _, h := range f.Hunks {
		section := ""
		if i := strings.Index(h.Header, " @@"); i >= 0 {
			section = strings.TrimSpace(h.Header[i+3:])
		}
		ph := editor.PatchHunk{OldStart: h.OldStart, OldLines: h.OldLines, NewStart: h.NewStart, NewLines: h.NewLines, Section: section}
		for _, l := range h.Lines {
			ph.Lines = append(ph.Lines, string(l.Kind)+l.Text)
		}
		p.Hunks = append(p.Hunks, ph)
	}
	return p
}

func gitDiffTooLarge(f git.FileDiff) bool {
	if len(f.DeferredPatch) > gitDiffMaxBytes {
		return true
	}
	n := 0
	for _, h := range f.Hunks {
		for _, l := range h.Lines {
			n += len(l.Text) + 1
			if n > gitDiffMaxBytes {
				return true
			}
		}
	}
	return false
}

func gitDiffContext(ps *gitPaneState) (context.Context, context.CancelFunc) {
	ps.mu.Lock()
	parent := ps.lifeCtx
	ps.mu.Unlock()
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, 30*time.Second)
}

func gitDiffIdentity(ps *gitPaneState, tid, path string, staged bool) (gitDiffKey, uint64, bool, bool) {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	key := gitDiffKey{threadID: tid, root: ps.state.WorkDir, path: path, staged: staged}
	for _, e := range ps.entries {
		if e.Path == path {
			key.conflict = gitEntryConflicted(e)
			break
		}
	}
	return key, ps.refreshSeq, ps.refreshing, ps.disposed
}

func loadGitDiff(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, refreshSeq uint64, refreshing bool) {
	st.mu.Lock()
	changed := st.key != key
	if !changed && (st.pending || st.loading || !st.dirty && st.result != nil && (refreshing || !st.loadedDuringRefresh && st.refreshSeq == refreshSeq)) {
		st.mu.Unlock()
		return
	}
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := gitDiffContext(ps)
	st.cancel = cancel
	st.key, st.refreshSeq, st.seq = key, refreshSeq, st.seq+1
	st.loadedDuringRefresh = refreshing
	st.loading, st.showLoading, st.dirty = true, false, false
	if changed {
		st.result = nil
	}
	seq := st.seq
	st.mu.Unlock()
	go func() {
		defer cancel()
		timer := time.AfterFunc(150*time.Millisecond, func() {
			st.mu.Lock()
			if st.seq == seq && st.loading {
				st.showLoading = true
			}
			st.mu.Unlock()
			s.invalidate()
		})
		defer timer.Stop()
		result := &gitDiffResult{}
		if key.conflict {
			result.conflict = readGitConflict(key.root, key.path)
		} else {
			var files []git.FileDiff
			files, result.err = client.GitIndexDiff(ctx, key.threadID, key.path, key.staged)
			if len(files) > 0 {
				result.file = files[0]
			}
			if info, err := os.Stat(filepath.Join(key.root, filepath.FromSlash(key.path))); err == nil {
				result.large = info.Size() > gitDiffMaxBytes
			}
			if result.err == nil && result.file.IsDeferred && !result.large && !gitDiffTooLarge(result.file) {
				result.file, result.err = git.ExpandDeferred(result.file)
			}
		}
		if ctx.Err() != nil {
			result.err = ctx.Err()
			if result.conflict != nil {
				result.conflict.err = ctx.Err()
			}
		}
		st.mu.Lock()
		if st.seq == seq {
			st.result, st.loading, st.showLoading = result, false, false
		}
		st.mu.Unlock()
		s.invalidate()
	}()
}

func renderGitPaneDiff(s *chatState, threadID string, ps *gitPaneState, path string, staged bool, onBack func()) {
	c := ui.Current()
	if ps == nil || s == nil || path == "" {
		return
	}
	client, ok := s.client.(gitDiffClient)
	if !ok {
		renderGitPaneEmpty(locale.T("gitOpsUnavailable"), IconGitBranch())
		return
	}
	key, refreshSeq, refreshing, disposed := gitDiffIdentity(ps, threadID, path, staged)
	if disposed {
		return
	}
	st := gitDiffStateFor(ps)
	loadGitDiff(s, ps, st, client, key, refreshSeq, refreshing)
	st.mu.Lock()
	result, loading, showLoading, pending, clearSelection := st.result, st.loading, st.showLoading, st.pending, st.clearSelection
	st.clearSelection = false
	st.mu.Unlock()
	if clearSelection && st.view != nil {
		st.view.SetSelectedLines(editor.DiffLineRange{}, false)
	}
	if st.applied != result {
		sameKey := st.appliedKey == key
		sameFile := sameKey && st.applied != nil && result != nil && reflect.DeepEqual(st.applied.file, result.file)
		if sameKey && st.applied != nil && result != nil && st.applied.conflict != nil && result.conflict != nil && st.applied.conflict.text == result.conflict.text {
			result.conflict.choices = st.applied.conflict.choices
		}
		if !sameFile {
			st.view = nil
			st.currentHunk = 0
		}
		st.applied, st.appliedKey, st.menuOpen = result, key, false
		if !sameKey {
			// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
			st.conflictList = ui.ListState{}
		}
		if st.view == nil && result != nil && !key.conflict && !result.file.Binary && !result.large && !gitDiffTooLarge(result.file) {
			st.view = &editor.DiffState{Layout: editor.DiffUnified, Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, Font: ui.Font{Size: uiFont(TypeCode)}}
			st.view.SetPatch(gitFilePatch(result.file))
		}
	}
	container := ui.Column().Key("git-pane-diff").Style(ui.Style{Width: style.Fill, Height: style.Fill, MinWidth: style.Px(0), MinHeight: style.Px(0)})
	width := container.Bounds().W
	container.Children(func() {
		if key.conflict {
			renderGitConflict(s, ps, st, client, key, result, loading || pending, width, onBack)
			if result == nil && showLoading {
				LoadingIndicator("git-conflict-loading", "", IconMD)
			}
			return
		}
		f := git.FileDiff{}
		if result != nil {
			f = result.file
		}
		ui.Row().Key("git-diff-toolbar").Style(ui.Style{Width: style.Fill, Height: style.Px(diffHeaderHeight), Gap: Space2, Align: style.Center, Padding: style.Pad(0, Space3)}).Children(func() {
			if onBack != nil {
				IconButton(IconButtonProps{Key: "git-diff-back", Icon: IconArrowLeft(), Label: locale.T("gitBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: onBack})
			}
			gitDiffPath(path, width)
			adds, dels := f.Additions, f.Deletions
			if !f.IsDeferred {
				adds, dels = 0, 0
				for _, h := range f.Hunks {
					for _, l := range h.Lines {
						if l.Kind == '+' {
							adds++
						}
						if l.Kind == '-' {
							dels++
						}
					}
				}
			}
			ui.Textf("+%d", adds).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSuccess()})
			ui.Textf("−%d", dels).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			modeIdx := 0
			if st.split && width >= gitDiffSplitWidth {
				modeIdx = 1
			}
			Segmented("git-diff-unified", &modeIdx, []Segment{
				{Label: locale.T("gitDiffUnified")},
				{Label: locale.T("gitDiffSplit"), Disabled: width < gitDiffSplitWidth},
			}, func(idx int) {
				st.split = idx == 1
			}).Style(ui.Style{NoShrink: true})
			renderGitDiffMenu(s, ps, st, client, key, nil, loading || pending)
			if result != nil && loading && showLoading {
				LoadingIndicator("git-diff-refresh", "", IconSM)
			}
		})
		if result == nil {
			if showLoading {
				LoadingIndicator("git-diff-loading", "", IconMD)
			}
			return
		}
		if result.err != nil {
			renderGitPaneEmpty(git.ClassifyError(result.err).Title, IconGitBranch())
			return
		}
		if f.Binary {
			renderGitPaneEmpty(locale.T("gitBinaryFile"), IconFile())
			return
		}
		if result.large || gitDiffTooLarge(f) {
			renderGitPaneEmpty(locale.T("gitFileTooLarge"), IconFile())
			label := locale.T("gitStageFile")
			if staged {
				label = locale.T("gitUnstageFile")
			}
			Button(ButtonOpts{Text: label, Disabled: loading || pending, OnClick: func() {
				runGitDiffWrite(s, ps, st, key, false, "", func(ctx context.Context) (*git.Snapshot, error) {
					if staged {
						return nil, client.GitUnstageFiles(ctx, threadID, []string{path})
					}
					return nil, client.GitStageFiles(ctx, threadID, []string{path})
				}, "")
			}})
			return
		}
		if len(f.Hunks) == 0 {
			renderGitPaneEmpty(locale.T("gitNoChanges"), IconFile())
			return
		}
		d := st.view
		if st.split && width >= gitDiffSplitWidth {
			d.Layout = editor.DiffSplit
		} else {
			d.Layout = editor.DiffUnified
		}
		d.Font.Size = uiFont(TypeCode)
		d.HunkActions, d.LineSelection = true, true
		d.OnLineSelection = func(editor.DiffLineRange) { s.invalidate() }
		d.RenderHunkActions = func(bar ui.Element, a *editor.DiffHunkActions) {
			if a.Index == st.currentHunk {
				bar.Background(ThemeSelected())
			}
			renderGitHunkActions(bar, s, ps, st, client, key, f, a.Hunk, loading || pending)
		}
		// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
		editor.DiffView(c.Key("git-diff-view"), d).Grow(1).FillWidth().MinHeight(0).Label(locale.T("gitFileDiff"))
		hunks := d.Hunks()
		if len(hunks) > 0 {
			st.currentHunk = moveGitHunk(st.currentHunk, 0, len(hunks))
			move := func(delta int) {
				st.currentHunk = moveGitHunk(st.currentHunk, delta, len(hunks))
				d.GoToHunk(st.currentHunk)
			}
			// TODO(mygo 1.0): .OnShortcut is not in 1.0: see docs/ui/migration.md
			container.OnShortcut(0, ui.KeyJ, func() { move(1) })
			container.OnShortcut(0, ui.KeyK, func() { move(-1) })
			container.OnShortcut(0, ui.KeyS, func() {
				if !loading && !pending {
					applyGitSelections(s, ps, st, client, key, diffHunkSelections(f, hunks[st.currentHunk]), false, true)
				}
			})
		}
		if selection, has := d.SelectedLines(); has {
			container.OnShortcut(0, ui.KeyEscape, func() { d.SetSelectedLines(editor.DiffLineRange{}, false) })
			container.OnShortcut(0, ui.KeySpace, func() {
				if !loading && !pending {
					applyGitSelections(s, ps, st, client, key, diffRangeSelections(f, selection), false, false)
				}
			})
			// TODO(mygo 1.0):  (left as it is: the if has an init, an else, or leaves the function)
			// TODO(mygo 1.0): c.Shortcut(mods, key) is gone: use ui.Shortcut(mods, key, func() { … })
			// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
			if c.Shortcut(0, ui.KeyEscape) {
				d.SetSelectedLines(editor.DiffLineRange{}, false)
			} else {
				sels := diffRangeSelections(f, selection)
				if c.Shortcut(0, ui.KeySpace) && !loading && !pending {
					applyGitSelections(s, ps, st, client, key, sels, false, false)
				}
				renderGitSelectionBar(s, ps, st, client, key, f, selection, sels, selection.End-selection.Start+1, loading || pending)
			}
		}
		renderGitDiffDiscardConfirm(s, ps, st, client, key, loading || pending)
	})
}

func moveGitHunk(current, delta, count int) int {
	if count <= 0 {
		return 0
	}
	return max(0, min(count-1, current+delta))
}

func gitDiffSelectionLineRange(file git.FileDiff, selection editor.DiffLineRange) (first, last int, lines []string) {
	if selection.Start < 0 || selection.End < selection.Start {
		return 0, 0, nil
	}
	old := selection.Side == editor.DiffOld
	index := 0
	for _, h := range file.Hunks {
		for _, line := range h.Lines {
			if line.Kind != ' ' && line.Kind != '-' && line.Kind != '+' || old && line.Kind == '+' || !old && line.Kind == '-' {
				continue
			}
			if index >= selection.Start && index <= selection.End {
				no := line.NewNo
				if old {
					no = line.OldNo
				}
				if first == 0 {
					first = no
				}
				last = no
				lines = append(lines, line.Text)
			}
			index++
		}
	}
	if first == 0 || last < first {
		return 0, 0, nil
	}
	return first, last, lines
}

func addGitDiffSelectionToConversation(s *chatState, key gitDiffKey, file git.FileDiff, selection editor.DiffLineRange) bool {
	if selection.Start < 0 || selection.End < selection.Start {
		return false
	}
	s.mu.Lock()
	current := s.selectedThreadID == key.threadID
	s.mu.Unlock()
	if !current {
		return false
	}
	first, last, lines := gitDiffSelectionLineRange(file, selection)
	if first == 0 || last < first {
		return false
	}
	ref := inspectorFileReference(s, key.threadID, key.path, first, last)
	name := fmt.Sprintf("%s:%d-%d", key.path, first, last)
	content := fmt.Sprintf("工作区相对路径：%q\n行范围：%d-%d（从 1 开始，含首尾）\n%s\n", key.path, first, last, strings.Join(lines, "\n"))
	if !s.addAttachmentToThread(key.threadID, name, "text/plain", []byte(content), &ref) {
		return false
	}
	s.mu.Lock()
	s.composerFocusRequest = true
	s.mu.Unlock()
	return true
}

func gitDiffPath(path string, width float32) {
	// 根据等宽字宽预留工具按钮空间，尾部路径始终可见。
	r := []rune(path)
	limit := max(8, int((width-300)/(uiFont(TypeCode)*0.65)))
	if len(r) > limit {
		path = "…" + string(r[len(r)-limit+1:])
	}
	ui.Text(path).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCode), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)})
}

func renderGitHunkActions(bar ui.Element, s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, file git.FileDiff, h editor.DiffHunk, disabled bool) {
	sels := diffHunkSelections(file, h)
	bar.Row().Gap(Space1).Children(func() {
		label := locale.T("gitStageHunk")
		if key.staged {
			label = locale.T("gitUnstageHunk")
		}
		Button(ButtonOpts{Text: label, Size: ControlSM, Disabled: disabled, OnClick: func() { applyGitSelections(s, ps, st, client, key, sels, false, true) }})
		if !key.staged {
			busy := gitPaneAgentBusy(s, key.threadID)
			tip := locale.T("gitDiscardHunk")
			if busy {
				tip = locale.T("gitAgentBusy")
			}
			Button(ButtonOpts{Text: "↺", Label: locale.T("gitDiscardHunk"), Tooltip: tip, Size: ControlSM, Disabled: disabled || busy, OnClick: func() {
				st.mu.Lock()
				st.confirmDiscard = &gitDiffDiscardConfirm{
					key:  key,
					sels: append([]git.LineSel(nil), sels...),
					hunk: true,
				}
				st.mu.Unlock()
				s.invalidate()
			}})
		}
	})
}

func renderGitDiffDiscardConfirm(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, disabled bool) {
	st.mu.Lock()
	pending := st.confirmDiscard
	if pending != nil && pending.key != key {
		st.confirmDiscard = nil
		pending = nil
	}
	st.mu.Unlock()
	if pending == nil {
		RenderConfirmDialog(ConfirmDialog{Key: "git-diff-discard-confirm", Open: false})
		return
	}
	clear := func() {
		st.mu.Lock()
		st.confirmDiscard = nil
		st.mu.Unlock()
		s.invalidate()
	}
	busy := gitPaneAgentBusy(s, key.threadID)
	tip := ""
	if busy {
		tip = locale.T("gitAgentBusy")
	}
	title := locale.T("gitDiscardLinesConfirmTitle")
	body := locale.T("gitDiscardLinesConfirmBody", "path", key.path, "count", pending.count)
	if pending.hunk {
		title = locale.T("gitDiscardHunkConfirmTitle")
		body = locale.T("gitDiscardHunkConfirmBody", "path", key.path)
	}
	sels := append([]git.LineSel(nil), pending.sels...)
	hunk := pending.hunk
	RenderConfirmDialog(ConfirmDialog{
		Key:             "git-diff-discard-confirm",
		Open:            true,
		Tone:            ConfirmDanger,
		Title:           title,
		Body:            body,
		ConfirmLabel:    locale.T("gitConfirmDiscardAction"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		ConfirmDisabled: disabled || busy,
		ConfirmTooltip:  tip,
		OnConfirm: func() {
			clear()
			applyGitSelections(s, ps, st, client, key, sels, true, hunk)
		},
		OnCancel: clear,
	})
}

func applyGitSelections(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, sels []git.LineSel, discard, hunk bool) {
	label := locale.T("gitDiscardedLines")
	if hunk {
		label = locale.T("gitDiscardedHunk")
	}
	runGitDiffWrite(s, ps, st, key, discard, "", func(ctx context.Context) (*git.Snapshot, error) {
		if discard {
			return client.GitDiscardLines(ctx, key.threadID, key.path, sels)
		}
		if key.staged {
			return nil, client.GitUnstageLines(ctx, key.threadID, key.path, sels)
		}
		return nil, client.GitStageLines(ctx, key.threadID, key.path, sels)
	}, label)
}

// 在 UI 线程先占用写入槽，防止连点启动多个并发写；后台不接触编辑器状态。
func runGitDiffWrite(s *chatState, ps *gitPaneState, st *gitDiffViewState, key gitDiffKey, destructive bool, action string, write func(context.Context) (*git.Snapshot, error), undoLabel string) {
	_, _, _, disposed := gitDiffIdentity(ps, key.threadID, key.path, key.staged)
	if disposed || destructive && gitPaneAgentBusy(s, key.threadID) {
		return
	}
	st.mu.Lock()
	if st.pending || st.key != key || st.loading {
		st.mu.Unlock()
		return
	}
	st.pending, st.pendingAction = true, action
	st.mu.Unlock()
	s.invalidate()
	go func() {
		ctx, cancel := gitDiffContext(ps)
		defer cancel()
		snap, err := write(ctx)
		if err != nil && !errors.Is(err, git.ErrEmptySelection) {
			ps.fail(err)
		}
		if err == nil && snap != nil {
			ps.showUndo(undoLabel, snap)
		}
		st.mu.Lock()
		st.pending, st.pendingAction = false, ""
		if st.key == key && key.conflict {
			st.dirty = true
		}
		if st.key == key && (err == nil || errors.Is(err, git.ErrEmptySelection)) {
			st.dirty = true
			st.clearSelection = true
		}
		st.mu.Unlock()
		if err == nil {
			if key.conflict {
				s.setToast(locale.T("gitMarkedResolved"))
			}
			ps.mu.Lock()
			ps.failure = nil
			ps.mu.Unlock()
			s.gitChanged(key.threadID)
		}
		s.invalidate()
	}()
}

func renderGitSelectionBar(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, file git.FileDiff, selection editor.DiffLineRange, sels []git.LineSel, selectedCount int, disabled bool) {
	n := 0
	for _, sel := range sels {
		n += sel.End - sel.Start + 1
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	ui.Row().Key("git-diff-selection").Style(ui.Style{Radius: RadiusPill, Background: ThemeSurface(), BorderWidth: Hairline, BorderColor: ThemeBorder(), Padding: style.Pad(Space2, Space3), Gap: Space2, Align: style.Center}).Transition(motionPopover(motionRiseOffset)).Children(func() {
		s.mu.Lock()
		current := s.selectedThreadID == key.threadID
		s.mu.Unlock()
		Button(ButtonOpts{Text: locale.T("gitAddToChat"), Size: ControlSM, Disabled: !current, OnClick: func() {
			if addGitDiffSelectionToConversation(s, key, file, selection) {
				st.view.SetSelectedLines(editor.DiffLineRange{}, false)
			}
		}})
		ui.Text(locale.T("gitSelectedLines", "count", selectedCount)).Style(ui.Style{FontSize: uiFont(TypeFootnote)})
		label := locale.T("gitStage")
		if key.staged {
			label = locale.T("gitUnstage")
		}
		Button(ButtonOpts{Text: label, Size: ControlSM, Disabled: disabled || n == 0, OnClick: func() { applyGitSelections(s, ps, st, client, key, sels, false, false) }})
		if !key.staged {
			busy := gitPaneAgentBusy(s, key.threadID)
			tip := ""
			if busy {
				tip = locale.T("gitAgentBusy")
			}
			Button(ButtonOpts{Text: locale.T("gitDiscardAction"), Size: ControlSM, Disabled: disabled || busy || n == 0, Tooltip: tip, OnClick: func() {
				st.mu.Lock()
				st.confirmDiscard = &gitDiffDiscardConfirm{
					key:   key,
					sels:  append([]git.LineSel(nil), sels...),
					count: n,
				}
				st.mu.Unlock()
				s.invalidate()
			}})
		}
		Button(ButtonOpts{Text: "esc", Size: ControlSM, Variant: ButtonGhost, OnClick: func() { st.view.SetSelectedLines(editor.DiffLineRange{}, false) }})
	})
}

func renderGitDiffMenu(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, conflict *gitConflictState, disabled bool) {
	trigger := Button(ButtonOpts{Text: "⋯", Label: locale.T("gitDiffMenu"), Variant: ButtonGhost, Size: ControlSM, OnClick: func() { st.menuOpen = true }})
	appPopover(trigger, &st.menuOpen, nil, func() {
		popoverCard(ui.Column()).Style(ui.Style{Padding: style.Pad(Space1)}).Children(func() {
			Button(ButtonOpts{Text: locale.T("gitFileHistory"), Variant: ButtonGhost, OnClick: func() {
				st.menuOpen = false
				openGitFileHistory(ps, key.path)
			}})
			ps.mu.Lock()
			blocked := false
			for _, entry := range ps.entries {
				if entry.Path == key.path {
					blocked = entry.Index == '?' || entry.Worktree == '?' || entry.Index == 'D' || entry.Worktree == 'D'
					break
				}
			}
			ps.mu.Unlock()
			tip := ""
			if blocked {
				tip = locale.T("gitBlameDisabledTip")
			}
			Button(ButtonOpts{Text: locale.T("gitBlame"), Variant: ButtonGhost, Disabled: blocked, Tooltip: tip, OnClick: func() {
				st.menuOpen = false
				openGitBlame(ps, key.path)
			}})
			firstLine, lastLine := 0, 0
			if st.view != nil && st.applied != nil {
				if selection, has := st.view.SelectedLines(); has {
					firstLine, lastLine, _ = gitDiffSelectionLineRange(st.applied.file, selection)
				}
			}
			Button(ButtonOpts{Text: locale.T("gitOpenInEditor"), Variant: ButtonGhost, OnClick: func() {
				st.menuOpen = false
				s.openFileAtLocation(fileJumpRequest{
					Path:     key.path,
					WorkDir:  key.root,
					ThreadID: key.threadID,
					Line:     firstLine,
					EndLine:  lastLine,
					Target:   fileJumpExternal,
				})
			}})
			Button(ButtonOpts{Text: locale.T("gitOpenInFiles"), Variant: ButtonGhost, OnClick: func() {
				st.menuOpen = false
				s.openFileAtLocation(fileJumpRequest{
					Path:     key.path,
					WorkDir:  key.root,
					ThreadID: key.threadID,
					Line:     firstLine,
					EndLine:  lastLine,
					Target:   fileJumpBuiltIn,
				})
			}})
			if conflict != nil {
				renderGitConflictMenu(s, ps, st, client, key, conflict, disabled)
			}
		})
	})
}

func init() { gitPaneDiffView = renderGitPaneDiff }
