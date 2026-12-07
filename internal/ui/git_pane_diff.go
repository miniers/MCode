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

type gitDiffBodyState struct {
	conflict bool
	disposed bool
	noClient bool
	showLoad bool
	errText  string
	binary   bool
	large    bool
	empty    bool
	staged   bool
	path     string
	threadID string
	root     string
	view     *editor.DiffState
}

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
	// editor 与浮层状态只由 UI 线程读写；后台只发布不可变的加载结果。
	confirmDiscardSig  *ui.Signal[*gitDiffDiscardConfirm]
	confirmConflictSig *ui.Signal[*gitConflictConfirm]
	applied            *gitDiffResult
	appliedKey         gitDiffKey
	view               *editor.DiffState
	split              bool
	menuOpen           *ui.Signal[bool]
	widthSig           *ui.Signal[float32]
	modeSig            *ui.Signal[int]
	currentHunk        int
}

var gitDiffStates sync.Map // *gitPaneState → *gitDiffViewState

// shortcut: 面板销毁时不清理，按会话数量级可忽略；若会话量很大再接到 dispose
func gitDiffStateFor(ps *gitPaneState) *gitDiffViewState {
	v, _ := gitDiffStates.LoadOrStore(ps, &gitDiffViewState{
		confirmDiscardSig:  ui.NewSignal[*gitDiffDiscardConfirm](nil),
		confirmConflictSig: ui.NewSignal[*gitConflictConfirm](nil),
		menuOpen:           ui.NewSignal(false),
		widthSig:           ui.NewSignal(float32(0)),
		modeSig:            ui.NewSignal(0),
	})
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
			invalidateGitPaneArea(s, "diff")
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
		invalidateGitPaneArea(s, "diff")
	}()
}

func renderGitPaneDiff(s *chatState, threadID string, ps *gitPaneState, path string, staged bool, onBack func()) {
	c := ui.Current()
	if ps == nil || s == nil || path == "" {
		return
	}
	ps.mu.Lock()
	ps.uiContext = c
	ps.mu.Unlock()
	s.bindUIContext(c)
	st := gitDiffStateFor(ps)
	bodyKeySig := ui.NewSignal(gitDiffBodyState{})
	statsSig := ui.NewSignal([2]int{})
	disabledSig := ui.NewSignal(false)
	showSpinSig := ui.NewSignal(false)

	syncView := func() {
		client, ok := s.client.(gitDiffClient)
		if !ok {
			bodyKeySig.Set(gitDiffBodyState{noClient: true})
			return
		}
		key, refreshSeq, refreshing, disposed := gitDiffIdentity(ps, threadID, path, staged)
		if disposed {
			bodyKeySig.Set(gitDiffBodyState{disposed: true})
			return
		}
		loadGitDiff(s, ps, st, client, key, refreshSeq, refreshing)
		st.mu.Lock()
		result, loading, showLoading, pending, clearSelection := st.result, st.loading, st.showLoading, st.pending, st.clearSelection
		st.clearSelection = false
		st.mu.Unlock()
		if clearSelection && st.view != nil {
			st.view.SetSelectedLines(editor.DiffLineRange{}, false)
		}
		if st.applied != result || st.appliedKey != key {
			sameKey := st.appliedKey == key
			if !sameKey {
				st.confirmDiscardSig.Set(nil)
				st.confirmConflictSig.Set(nil)
			}
			sameFile := sameKey && st.applied != nil && result != nil && reflect.DeepEqual(st.applied.file, result.file)
			if sameKey && st.applied != nil && result != nil && st.applied.conflict != nil && result.conflict != nil && st.applied.conflict.text == result.conflict.text {
				result.conflict.choices = st.applied.conflict.choices
				result.conflict.choiceCountSig = st.applied.conflict.choiceCountSig
			}
			if !sameFile {
				st.view = nil
				st.currentHunk = 0
			}
			st.applied, st.appliedKey = result, key
			st.menuOpen.Set(false)
			if st.view == nil && result != nil && !key.conflict && !result.file.Binary && !result.large && !gitDiffTooLarge(result.file) {
				st.view = &editor.DiffState{Layout: editor.DiffUnified, Inline: editor.DiffInlineWordAlt, Indicators: editor.DiffClassic, Font: editor.Font{Size: uiFont(TypeCode)}}
				st.view.SetPatch(gitFilePatch(result.file))
			}
		}
		disabledSig.Set(loading || pending)
		showSpinSig.Set(result != nil && loading && showLoading)
		if key.conflict {
			bodyKeySig.Set(gitDiffBodyState{
				conflict: true,
				staged:   key.staged,
				path:     key.path,
				threadID: key.threadID,
				root:     key.root,
			})
			return
		}
		width := st.widthSig.Peek()
		modeIdx := 0
		if st.split && width >= gitDiffSplitWidth {
			modeIdx = 1
		}
		if st.modeSig.Peek() != modeIdx {
			st.modeSig.Set(modeIdx)
		}
		f := git.FileDiff{}
		if result != nil {
			f = result.file
		}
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
		statsSig.Set([2]int{adds, dels})
		next := gitDiffBodyState{
			staged:   key.staged,
			path:     key.path,
			threadID: key.threadID,
			root:     key.root,
		}
		switch {
		case result == nil:
			next.showLoad = showLoading
		case result.err != nil:
			next.errText = git.ClassifyError(result.err).Title
		case f.Binary:
			next.binary = true
		case result.large || gitDiffTooLarge(f):
			next.large = true
		case len(f.Hunks) == 0:
			next.empty = true
		default:
			d := st.view
			wantLayout := editor.DiffUnified
			if st.split && width >= gitDiffSplitWidth {
				wantLayout = editor.DiffSplit
			}
			changedLayout := d.Layout != wantLayout || d.Font.Size != uiFont(TypeCode)
			d.Layout = wantLayout
			d.Font.Size = uiFont(TypeCode)
			d.HunkActions, d.LineSelection = true, true
			d.OnLineSelection = func(editor.DiffLineRange) { invalidateGitPaneArea(s, "diff") }
			d.RenderHunkActions = func(bar ui.Element, a *editor.DiffHunkActions) {
				barStyle := style.Of(style.Direction(style.Horizontal), style.Gap(Space1), style.Cursor(style.CursorDefault))
				if a.Index == st.currentHunk {
					barStyle = style.Of(barStyle, style.Background(style.Palette.Text.Alpha(0.12)))
				}
				bar.Style(barStyle)
				renderGitHunkActions(s, ps, st, client, key, f, a.Hunk, disabledSig.Get)
			}
			if changedLayout {
				d.Refresh()
			}
			next.view = d
		}
		bodyKeySig.Set(next)
	}

	type diffWatchKey struct {
		diffRev uint64
		paneRev uint64
		width   float32
	}
	ui.Watch(func() diffWatchKey {
		return diffWatchKey{
			diffRev: gitPaneAreaSignal(s, "diff").Get(),
			paneRev: gitPaneAreaSignal(s, "pane").Get(),
			width:   st.widthSig.Get(),
		}
	}, func(_, _ diffWatchKey) { syncView() })

	container := ui.Column().Key("git-pane-diff").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.MinHeight(0))
	container.Draw(func(_ *ui.Painter, r ui.Rect) {
		w := float32(int(r.W))
		if w > 0 && w != st.widthSig.Peek() {
			c.Post(func() { st.widthSig.Set(w) })
		}
	})
	container.OnKey(func(k ui.KeyEvent) bool {
		if k.Mods != 0 {
			return false
		}
		d := st.view
		if d == nil || st.applied == nil {
			return false
		}
		client, ok := s.client.(gitDiffClient)
		if !ok {
			return false
		}
		key, _, _, disposed := gitDiffIdentity(ps, threadID, path, staged)
		if disposed || key.conflict {
			return false
		}
		f := st.applied.file
		hunks := d.Hunks()
		if len(hunks) > 0 {
			st.currentHunk = moveGitHunk(st.currentHunk, 0, len(hunks))
			move := func(delta int) {
				st.currentHunk = moveGitHunk(st.currentHunk, delta, len(hunks))
				d.GoToHunk(st.currentHunk)
			}
			switch k.Key {
			case ui.KeyJ:
				move(1)
				return true
			case ui.KeyK:
				move(-1)
				return true
			case ui.KeyS:
				if !disabledSig.Peek() {
					applyGitSelections(s, ps, st, client, key, diffHunkSelections(f, hunks[st.currentHunk]), false, true)
				}
				return true
			}
		}
		if selection, has := d.SelectedLines(); has {
			switch k.Key {
			case ui.KeyEscape:
				clearGitDiffSelection(s, d)
				return true
			case ui.KeySpace:
				if !disabledSig.Peek() {
					applyGitSelections(s, ps, st, client, key, diffRangeSelections(f, selection), false, false)
				}
				return true
			}
		}
		return false
	})
	container.Children(func() {
		type gitDiffShellKey struct {
			mode     uint8
			threadID string
			root     string
			path     string
			staged   bool
		}
		var renderVersion uint64
		ui.DynamicOn(func() gitDiffShellKey {
			body := bodyKeySig.Get()
			var mode uint8 = 3
			switch {
			case body.disposed:
				mode = 0
			case body.noClient:
				mode = 1
			case body.conflict:
				mode = 2
			}
			return gitDiffShellKey{mode: mode, threadID: body.threadID, root: body.root, path: body.path, staged: body.staged}
		}, func(sk gitDiffShellKey) {
			renderVersion++
			version := renderVersion
			switch sk.mode {
			case 0:
				return
			case 1:
				renderGitPaneEmpty(locale.T("gitOpsUnavailable"), IconGitBranch())
				return
			case 2:
				client := s.client.(gitDiffClient)
				key := gitDiffKey{threadID: sk.threadID, root: sk.root, path: sk.path, staged: sk.staged, conflict: true}
				renderGitConflictConfirm(s, ps, st, client, key, disabledSig)
				ui.Dynamic(func() {
					gitPaneAreaSignal(s, "diff").Get()
					gitPaneAreaSignal(s, "pane").Get()
					w := st.widthSig.Get()
					st.mu.Lock()
					result, loading, showLoading, pending := st.result, st.loading, st.showLoading, st.pending
					st.mu.Unlock()
					renderGitConflict(s, ps, st, client, key, result, loading || pending, w, onBack)
					if result == nil && showLoading {
						LoadingIndicator("git-conflict-loading", "", IconMD)
					}
				})
				return
			}
			toolbarKey := fmt.Sprintf("git-diff-toolbar-%s-%t-%d", path, staged, version)
			ui.Row().Key(toolbarKey).Style(style.Width(style.Fill), style.Height(diffHeaderHeight), style.Gap(Space2), style.Align(style.Center), style.Padding(0, Space3)).Children(func() {
				if onBack != nil {
					IconButton(IconButtonProps{Key: "git-diff-back", Icon: IconArrowLeft(), Label: locale.T("gitBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: onBack})
				}
				ui.Text(func() string {
					return gitDiffTruncatedPath(path, st.widthSig.Get())
				}).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCode)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
				ui.Text(func() string {
					return fmt.Sprintf("+%d", statsSig.Get()[0])
				}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Success))
				ui.Text(func() string {
					return fmt.Sprintf("−%d", statsSig.Get()[1])
				}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				modeKey := fmt.Sprintf("git-diff-unified-%s-%t-%d", path, staged, version)
				ui.DynamicOn(func() bool { return st.widthSig.Get() >= gitDiffSplitWidth }, func(wide bool) {
					Segmented(modeKey, st.modeSig, []Segment{
						{Label: locale.T("gitDiffUnified")},
						{Label: locale.T("gitDiffSplit"), Disabled: !wide},
					}, func(idx int) {
						nextSplit := idx == 1
						if st.split != nextSplit {
							st.split = nextSplit
							syncView()
						}
					}).Style(style.NoShrink(true))
				})
				client, _ := s.client.(gitDiffClient)
				key, _, _, _ := gitDiffIdentity(ps, threadID, path, staged)
				renderGitDiffMenu(s, ps, st, client, key, nil, disabledSig.Peek())
				ui.Show(showSpinSig.Get, func() {
					LoadingIndicator("git-diff-refresh", "", IconSM)
				})
			})
			ui.DynamicOn(bodyKeySig.Get, func(b gitDiffBodyState) {
				client, ok := s.client.(gitDiffClient)
				if !ok {
					return
				}
				key := gitDiffKey{threadID: b.threadID, root: b.root, path: b.path, staged: b.staged}
				switch {
				case b.view != nil:
					d := b.view
					viewKey := fmt.Sprintf("git-diff-view-%s", b.path)
					editor.DiffView(d).Key(viewKey).Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0)).Label(locale.T("gitFileDiff"))
					watchDiffStateAppearance(d, uiFontBind(TypeCode))
					ui.Dynamic(func() {
						gitPaneAreaSignal(s, "diff").Get()
						f := git.FileDiff{}
						if st.applied != nil {
							f = st.applied.file
						}
						disabled := disabledSig.Get()
						if selection, has := d.SelectedLines(); has {
							sels := diffRangeSelections(f, selection)
							ui.Shortcut(0, ui.KeyEscape, func() { clearGitDiffSelection(s, d) })
							ui.Shortcut(0, ui.KeySpace, func() {
								if !disabled {
									applyGitSelections(s, ps, st, client, key, sels, false, false)
								}
							})
							renderGitSelectionBar(s, ps, st, client, key, f, selection, sels, selection.End-selection.Start+1, disabled)
						}
					})
					renderGitDiffDiscardConfirm(s, ps, st, client, key, disabledSig)
				case b.errText != "":
					renderGitPaneEmpty(b.errText, IconGitBranch())
				case b.binary:
					renderGitPaneEmpty(locale.T("gitBinaryFile"), IconFile())
				case b.large:
					renderGitPaneEmpty(locale.T("gitFileTooLarge"), IconFile())
					label := locale.T("gitStageFile")
					if b.staged {
						label = locale.T("gitUnstageFile")
					}
					Button(ButtonOpts{Text: label, Disabled: disabledSig.Get, OnClick: func() {
						runGitDiffWrite(s, ps, st, key, false, "", func(ctx context.Context) (*git.Snapshot, error) {
							if b.staged {
								return nil, client.GitUnstageFiles(ctx, b.threadID, []string{b.path})
							}
							return nil, client.GitStageFiles(ctx, b.threadID, []string{b.path})
						}, "")
					}})
				case b.empty:
					renderGitPaneEmpty(locale.T("gitNoChanges"), IconFile())
				case b.showLoad:
					LoadingIndicator("git-diff-loading", "", IconMD)
				}
			})
		})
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
	s.publishComposerExternal()
	return true
}

func gitDiffTruncatedPath(path string, width float32) string {
	// 根据等宽字宽预留工具按钮空间，尾部路径始终可见。
	r := []rune(path)
	limit := max(8, int((width-300)/(uiFont(TypeCode)*0.65)))
	if len(r) > limit {
		return "…" + string(r[len(r)-limit+1:])
	}
	return path
}

func gitDiffPath(path string, width float32) {
	ui.Text(func() string { return gitDiffTruncatedPath(path, width) }).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCode)), style.SingleLine(true), style.Grow(1), style.MinWidth(0))
}

func renderGitHunkActions(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, file git.FileDiff, h editor.DiffHunk, disabled func() bool) {
	sels := diffHunkSelections(file, h)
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
		Button(ButtonOpts{Text: "↺", Label: locale.T("gitDiscardHunk"), Tooltip: tip, Size: ControlSM, Disabled: func() bool { return disabled() || busy }, OnClick: func() {
			st.confirmDiscardSig.Set(&gitDiffDiscardConfirm{
				key:  key,
				sels: append([]git.LineSel(nil), sels...),
				hunk: true,
			})
		}})
	}
}

func renderGitDiffDiscardConfirm(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, disabled *ui.Signal[bool]) {
	ui.DynamicOn(st.confirmDiscardSig.Get, func(pending *gitDiffDiscardConfirm) {
		if pending == nil || pending.key != key {
			return
		}
		openSig := ui.NewSignal(true)
		clear := func() {
			openSig.Set(false)
			st.confirmDiscardSig.Set(nil)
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
			Open:            openSig,
			Tone:            ConfirmDanger,
			Title:           title,
			Body:            body,
			ConfirmLabel:    locale.T("gitConfirmDiscardAction"),
			CancelLabel:     locale.T("commonCancel"),
			CancelAutoFocus: true,
			ConfirmDisabled: disabled.Peek() || busy,
			ConfirmTooltip:  tip,
			OnConfirm: func() {
				clear()
				applyGitSelections(s, ps, st, client, key, sels, true, hunk)
			},
			OnCancel: clear,
		})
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
	invalidateGitPaneArea(s, "diff")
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
		invalidateGitPaneArea(s, "diff")
	}()
}

func clearGitDiffSelection(s *chatState, d *editor.DiffState) {
	d.SetSelectedLines(editor.DiffLineRange{}, false)
	invalidateGitPaneArea(s, "diff")
}

func renderGitSelectionBar(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, file git.FileDiff, selection editor.DiffLineRange, sels []git.LineSel, selectedCount int, disabled bool) {
	n := 0
	for _, sel := range sels {
		n += sel.End - sel.Start + 1
	}
	ui.Row().Key("git-diff-selection").Style(style.Radius(RadiusPill), style.Background(style.Palette.Surface), style.BorderWidth(Hairline), style.BorderColor(style.Palette.Border), style.Padding(Space2, Space3), style.Gap(Space2), style.Align(style.Center), motionPopover(motionRiseOffset)).Children(func() {
		s.mu.Lock()
		current := s.selectedThreadID == key.threadID
		s.mu.Unlock()
		Button(ButtonOpts{Text: locale.T("gitAddToChat"), Size: ControlSM, Disabled: func() bool { return !current }, OnClick: func() {
			if addGitDiffSelectionToConversation(s, key, file, selection) {
				clearGitDiffSelection(s, st.view)
			}
		}})
		ui.Text(locale.T("gitSelectedLines", "count", selectedCount)).Style(style.FontSize(uiFontBind(TypeFootnote)))
		label := locale.T("gitStage")
		if key.staged {
			label = locale.T("gitUnstage")
		}
		Button(ButtonOpts{Text: label, Size: ControlSM, Disabled: func() bool { return disabled || n == 0 }, OnClick: func() { applyGitSelections(s, ps, st, client, key, sels, false, false) }})
		if !key.staged {
			busy := gitPaneAgentBusy(s, key.threadID)
			tip := ""
			if busy {
				tip = locale.T("gitAgentBusy")
			}
			Button(ButtonOpts{Text: locale.T("gitDiscardAction"), Size: ControlSM, Disabled: func() bool { return disabled || busy || n == 0 }, Tooltip: tip, OnClick: func() {
				st.confirmDiscardSig.Set(&gitDiffDiscardConfirm{
					key:   key,
					sels:  append([]git.LineSel(nil), sels...),
					count: n,
				})
			}})
		}
		Button(ButtonOpts{Text: "esc", Size: ControlSM, Variant: ButtonGhost, OnClick: func() { clearGitDiffSelection(s, st.view) }})
	})
}

func renderGitDiffMenu(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, conflict *gitConflictState, disabled bool) {
	trigger := Button(ButtonOpts{Key: "git-diff-menu-btn", Text: "⋯", Label: locale.T("gitDiffMenu"), Variant: ButtonGhost, Size: ControlSM, OnClick: func() { st.menuOpen.Set(true) }})
	appPopover(trigger, st.menuOpen, nil, func() {
		popoverCard(ui.Column()).Style(style.Padding(Space1)).Children(func() {
			Button(ButtonOpts{Text: locale.T("gitFileHistory"), Variant: ButtonGhost, OnClick: func() {
				st.menuOpen.Set(false)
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
			Button(ButtonOpts{Text: locale.T("gitBlame"), Variant: ButtonGhost, Disabled: func() bool { return blocked }, Tooltip: tip, OnClick: func() {
				st.menuOpen.Set(false)
				openGitBlame(ps, key.path)
			}})
			firstLine, lastLine := 0, 0
			if st.view != nil && st.applied != nil {
				if selection, has := st.view.SelectedLines(); has {
					firstLine, lastLine, _ = gitDiffSelectionLineRange(st.applied.file, selection)
				}
			}
			Button(ButtonOpts{Text: locale.T("gitOpenInEditor"), Variant: ButtonGhost, OnClick: func() {
				st.menuOpen.Set(false)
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
				st.menuOpen.Set(false)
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
