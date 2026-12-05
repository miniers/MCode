package mcodeui

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

type gitConflictConfirm struct {
	key   gitDiffKey
	all   bool
	ours  bool
	label string
	paths []string
}

type gitConflictConfirmSlot struct {
	mu      sync.Mutex
	pending *gitConflictConfirm
}

var gitConflictConfirms sync.Map // *gitDiffViewState → *gitConflictConfirmSlot

func gitConflictConfirmFor(st *gitDiffViewState) *gitConflictConfirmSlot {
	v, _ := gitConflictConfirms.LoadOrStore(st, &gitConflictConfirmSlot{})
	return v.(*gitConflictConfirmSlot)
}

type gitConflictListItem struct {
	index int
	row   gitConflictRow
}

type gitConflictRow struct {
	isRegionBar bool
	regionIdx   int
	text        string
}

type gitConflictRowKey struct {
	key   gitDiffKey
	bar   bool
	index int
}

type gitConflictState struct {
	text             string
	regions          []git.ConflictRegion
	rows             []gitConflictRow
	rowsText         string
	rowsBuilt        bool
	choices          map[int]git.ConflictChoice
	choiceCountSig   *ui.Signal[int]
	err              error
	binary, tooLarge bool
}

func buildGitConflictRows(text string, regions []git.ConflictRegion) []gitConflictRow {
	lines := strings.SplitAfter(text, "\n")
	rows := make([]gitConflictRow, 0, len(lines)+len(regions))
	pos := 0
	for i, region := range regions {
		start := min(max(region.Start, pos), len(lines))
		for _, line := range lines[pos:start] {
			rows = append(rows, gitConflictRow{text: strings.TrimSuffix(line, "\n")})
		}
		rows = append(rows, gitConflictRow{isRegionBar: true, regionIdx: i})
		end := min(max(region.End+1, start), len(lines))
		for _, line := range lines[start:end] {
			rows = append(rows, gitConflictRow{text: strings.TrimSuffix(line, "\n")})
		}
		pos = end
	}
	for _, line := range lines[pos:] {
		rows = append(rows, gitConflictRow{text: strings.TrimSuffix(line, "\n")})
	}
	return rows
}

func (cs *gitConflictState) ensureRows() {
	if cs == nil || cs.err != nil || cs.binary || cs.tooLarge {
		return
	}
	if cs.rowsBuilt && cs.rowsText == cs.text {
		return
	}
	cs.rows = buildGitConflictRows(cs.text, cs.regions)
	cs.rowsText = cs.text
	cs.rowsBuilt = true
}

func gitConflictPath(root, path string) (string, error) {
	if !filepath.IsLocal(path) || path == ".git" || strings.HasPrefix(filepath.ToSlash(path), ".git/") {
		return "", fmt.Errorf("%s", locale.T("gitConflictInvalidPath"))
	}
	full, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil {
		return "", err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(realRoot, full)
	if err != nil || !filepath.IsLocal(rel) || rel == ".git" || strings.HasPrefix(filepath.ToSlash(rel), ".git/") {
		return "", fmt.Errorf("%s", locale.T("gitConflictOutOfWorkspace"))
	}
	return full, nil
}

func readGitConflict(root, path string) *gitConflictState {
	cs := &gitConflictState{choices: map[int]git.ConflictChoice{}, choiceCountSig: ui.NewSignal(0)}
	full, err := gitConflictPath(root, path)
	if err != nil {
		cs.err = err
		return cs
	}
	info, err := os.Stat(full)
	if err != nil {
		cs.err = err
		return cs
	}
	if info.Size() > gitDiffMaxBytes {
		cs.tooLarge = true
		return cs
	}
	data, err := os.ReadFile(full)
	if err != nil {
		cs.err = err
		return cs
	}
	cs.binary = bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data)
	if !cs.binary {
		cs.text = string(data)
		cs.regions = git.ParseConflicts(cs.text)
		cs.ensureRows()
	}
	return cs
}

func gitConflictReady(cs *gitConflictState) bool {
	if cs == nil || cs.err != nil || cs.binary || cs.tooLarge {
		return false
	}
	for i := range cs.regions {
		switch cs.choices[i] {
		case git.ConflictOurs, git.ConflictTheirs, git.ConflictBoth:
		default:
			return false
		}
	}
	return true
}

func gitConflictLabels(ps *gitPaneState) (string, string) {
	ps.mu.Lock()
	ours, theirs := ps.op.OursLabel, ps.op.TheirsLabel
	ps.mu.Unlock()
	if ours == "" {
		ours = locale.T("gitConflictCurrent")
	}
	if theirs == "" {
		theirs = locale.T("gitConflictIncoming")
	}
	return ours, theirs
}

func renderGitConflict(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, result *gitDiffResult, disabled bool, width float32, onBack func()) {
	cs := (*gitConflictState)(nil)
	if result != nil {
		cs = result.conflict
	}
	ours, theirs := gitConflictLabels(ps)
	st.mu.Lock()
	pendingAction := st.pendingAction
	st.mu.Unlock()
	ui.Row().Key("git-conflict-toolbar").Style(style.Width(style.Fill), style.Height(diffHeaderHeight), style.Gap(Space2), style.Align(style.Center), style.Padding(0, Space3)).Children(func() {
		if onBack != nil {
			IconButton(IconButtonProps{Key: "git-conflict-back", Icon: IconArrowLeft(), Label: locale.T("gitBack"), Variant: ButtonGhost, Size: ControlSM, OnClick: onBack})
		}
		gitDiffPath(key.path, width)
		ready := gitConflictReady(cs)
		busy := gitPaneAgentBusy(s, key.threadID)
		tip := ""
		if !ready {
			n := 0
			if cs != nil {
				n = len(cs.regions) - len(cs.choices)
			}
			tip = locale.T("gitConflictUnresolvedCount", "count", n)
			if cs != nil && (cs.err != nil || cs.binary || cs.tooLarge) {
				tip = locale.T("gitConflictUseWholeFile")
			}
		}
		if busy {
			tip = locale.T("gitAgentBusy")
		}
		Button(ButtonOpts{Text: locale.T("gitConflictSaveResolved"), Loading: func() bool { return pendingAction == "save" }, Size: ControlSM, Disabled: func() bool {
			if cs != nil && cs.choiceCountSig != nil {
				cs.choiceCountSig.Get()
			}
			return disabled || !gitConflictReady(cs) || busy
		}, Tooltip: tip, OnClick: func() { saveGitConflict(s, ps, st, client, key, cs) }})
		menuState := cs
		if menuState == nil {
			menuState = &gitConflictState{}
		}
		renderGitDiffMenu(s, ps, st, client, key, menuState, disabled)
	})
	if cs == nil {
		renderGitConflictConfirm(s, ps, st, client, key, disabled)
		return
	}
	if cs.err != nil {
		renderGitPaneEmpty(locale.T("gitConflictReadFailed"), IconFile())
		renderGitConflictConfirm(s, ps, st, client, key, disabled)
		return
	}
	if cs.binary {
		renderGitPaneEmpty(locale.T("gitBinaryFile"), IconFile())
		renderGitConflictConfirm(s, ps, st, client, key, disabled)
		return
	}
	if cs.tooLarge {
		renderGitPaneEmpty(locale.T("gitFileTooLarge"), IconFile())
		renderGitConflictConfirm(s, ps, st, client, key, disabled)
		return
	}
	// 冲突需要在首行之前插入工具条；DiffAnnotation 只支持行后插入，因此使用等宽文本列表。
	cs.ensureRows()
	items := make([]gitConflictListItem, len(cs.rows))
	for i, row := range cs.rows {
		items[i] = gitConflictListItem{index: i, row: row}
	}
	ui.List(items, func(item gitConflictListItem) gitConflictRowKey {
		if item.row.isRegionBar {
			return gitConflictRowKey{key: key, bar: true, index: item.row.regionIdx}
		}
		return gitConflictRowKey{key: key, index: item.index}
	}, func(item gitConflictListItem, _ ui.ListRow) {
		row := item.row
		if row.isRegionBar {
			regionIdx := row.regionIdx
			ui.Row().Key(fmt.Sprintf("git-conflict-region-%d", regionIdx)).Style(style.Width(style.Fill), style.Height(gitGroupHeaderHeight), style.Gap(Space1), style.Align(style.Center)).Children(func() {
				ui.Text(locale.T("gitConflictRegionIndex", "current", regionIdx+1, "total", len(cs.regions))).Style(style.FontSize(uiFont(TypeFootnote)))
				for _, choice := range []struct {
					value git.ConflictChoice
					label string
				}{{git.ConflictOurs, locale.T("gitConflictKeepSide", "side", ours)}, {git.ConflictTheirs, locale.T("gitConflictKeepSide", "side", theirs)}, {git.ConflictBoth, locale.T("gitConflictKeepBoth")}} {
					renderButton(ButtonOpts{
						Key:      fmt.Sprintf("choice-%d-%s", regionIdx, choice.value),
						Text:     choice.label,
						Label:    locale.T("gitConflictRegionChoiceLabel", "index", regionIdx+1, "choice", choice.label),
						Size:     ControlSM,
						Variant:  ButtonGhost,
						Disabled: func() bool { return disabled },
						OnClick: func() {
							if cs.choices == nil {
								cs.choices = map[int]git.ConflictChoice{}
							}
							cs.choices[regionIdx] = choice.value
							if cs.choiceCountSig == nil {
								cs.choiceCountSig = ui.NewSignal(len(cs.choices))
							} else {
								cs.choiceCountSig.Set(len(cs.choices))
							}
							if s != nil {
								invalidateGitPaneArea(s, "diff")
							}
						},
					}, false, func() bool { return cs.choices[regionIdx] == choice.value })
				}
			})
			return
		}
		ui.Text(row.text).Style(style.Font("monospace"), style.FontSize(uiFont(TypeCode)), style.MinHeight(ControlXS), style.MaxLines(1)).Selectable()
	}).Key("git-conflict-content").
		Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(0))
	renderGitConflictConfirm(s, ps, st, client, key, disabled)
}

func saveGitConflict(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, cs *gitConflictState) {
	if !gitConflictReady(cs) {
		return
	}
	// 在启动后台写入前固定正文与选择，避免改选与 ResolveRegions 并发读 map。
	content := []byte(git.ResolveRegions(cs.text, cs.choices))
	original := cs.text
	runGitDiffWrite(s, ps, st, key, true, "save", func(ctx context.Context) (*git.Snapshot, error) {
		current := readGitConflict(key.root, key.path)
		if current.err != nil {
			return nil, current.err
		}
		if current.binary || current.tooLarge || current.text != original {
			return nil, fmt.Errorf("%s", locale.T("gitConflictFileModified"))
		}
		if err := client.GitWriteResolved(ctx, key.threadID, key.path, content); err != nil {
			return nil, err
		}
		return nil, client.GitMarkResolved(ctx, key.threadID, []string{key.path})
	}, "")
}

func gitConflictPaths(ps *gitPaneState) []string {
	ps.mu.Lock()
	defer ps.mu.Unlock()
	paths := make([]string, 0, len(ps.op.Conflicts))
	for _, conflict := range ps.op.Conflicts {
		paths = append(paths, conflict.Path)
	}
	return paths
}

func renderGitConflictMenu(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, cs *gitConflictState, disabled bool) {
	ours, theirs := gitConflictLabels(ps)
	busy := gitPaneAgentBusy(s, key.threadID)
	tip := ""
	if busy {
		tip = locale.T("gitAgentBusy")
	}
	paths := gitConflictPaths(ps)
	st.mu.Lock()
	pendingAction := st.pendingAction
	st.mu.Unlock()
	slot := gitConflictConfirmFor(st)
	for _, side := range []struct {
		ours  bool
		label string
	}{{true, ours}, {false, theirs}} {
		action := fmt.Sprintf("file-%t", side.ours)
		Button(ButtonOpts{Text: locale.T("gitConflictFileUseSide", "side", side.label), Loading: func() bool { return pendingAction == action }, Variant: ButtonGhost, Disabled: func() bool { return disabled || busy }, Tooltip: tip, OnClick: func() {
			slot.mu.Lock()
			slot.pending = &gitConflictConfirm{
				key:   key,
				all:   false,
				ours:  side.ours,
				label: side.label,
				paths: []string{key.path},
			}
			slot.mu.Unlock()
			st.menuOpen.Set(false)
			s.invalidate()
		}})
		if len(paths) > 1 {
			action := fmt.Sprintf("all-%t", side.ours)
			Button(ButtonOpts{Text: locale.T("gitConflictAllUseSide", "side", side.label), Loading: func() bool { return pendingAction == action }, Variant: ButtonGhost, Disabled: func() bool { return disabled || busy }, Tooltip: tip, OnClick: func() {
				slot.mu.Lock()
				slot.pending = &gitConflictConfirm{
					key:   key,
					all:   true,
					ours:  side.ours,
					label: side.label,
					paths: append([]string(nil), paths...),
				}
				slot.mu.Unlock()
				st.menuOpen.Set(false)
				s.invalidate()
			}})
		}
	}
	Button(ButtonOpts{Text: locale.T("gitResolveWithAI"), Variant: ButtonGhost, Disabled: func() bool { return disabled || cs.err != nil || cs.binary || cs.tooLarge }, OnClick: func() {
		st.menuOpen.Set(false)
		s.mu.Lock()
		selected := s.selectedThreadID == key.threadID
		s.mu.Unlock()
		if selected {
			lines := strings.SplitAfter(cs.text, "\n")
			prompt := "请解决文件 " + key.path + " 的 Git 冲突，保留双方意图：\n\n"
			for _, region := range cs.regions {
				prompt += strings.Join(lines[region.Start:region.End+1], "") + "\n"
			}
			// 代码围栏保留冲突标记与正文原文。
			fence := threadExportFence(prompt)
			s.sendDraft(key.threadID, fence+"\n"+prompt+"\n"+fence)
			s.setToast(locale.T("gitSentToAI"))
		}
	}})
}

func renderGitConflictConfirm(s *chatState, ps *gitPaneState, st *gitDiffViewState, client gitDiffClient, key gitDiffKey, disabled bool) {
	slot := gitConflictConfirmFor(st)
	slot.mu.Lock()
	pending := slot.pending
	if pending != nil && pending.key != key {
		slot.pending = nil
		pending = nil
	}
	slot.mu.Unlock()
	if pending == nil {
		RenderConfirmDialog(ConfirmDialog{Key: "git-conflict-resolve-confirm"})
		return
	}
	openSig := ui.NewSignal(true)
	clear := func() {
		openSig.Set(false)
		slot.mu.Lock()
		slot.pending = nil
		slot.mu.Unlock()
		s.invalidate()
	}
	busy := gitPaneAgentBusy(s, key.threadID)
	tip := ""
	if busy {
		tip = locale.T("gitAgentBusy")
	}
	title := locale.T("gitConflictOverwriteFileTitle", "side", pending.label)
	body := locale.T("gitConflictOverwriteFileBody", "side", pending.label, "path", key.path)
	confirmLabel := locale.T("gitConflictOverwriteFileConfirm")
	action := fmt.Sprintf("file-%t", pending.ours)
	if pending.all {
		title = locale.T("gitConflictOverwriteAllTitle", "count", len(pending.paths), "side", pending.label)
		body = locale.T("gitConflictOverwriteAllBody", "side", pending.label, "count", len(pending.paths))
		confirmLabel = locale.T("gitConflictOverwriteAllConfirm")
		action = fmt.Sprintf("all-%t", pending.ours)
	}
	paths := append([]string(nil), pending.paths...)
	ours := pending.ours
	all := pending.all
	RenderConfirmDialog(ConfirmDialog{
		Key:             "git-conflict-resolve-confirm",
		Open:            openSig,
		Tone:            ConfirmDanger,
		Title:           title,
		Body:            body,
		ConfirmLabel:    confirmLabel,
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		ConfirmDisabled: disabled || busy,
		ConfirmTooltip:  tip,
		OnConfirm: func() {
			clear()
			runGitDiffWrite(s, ps, st, key, true, action, func(ctx context.Context) (*git.Snapshot, error) {
				if all {
					for _, path := range paths {
						if err := client.GitResolveFileSide(ctx, key.threadID, path, ours); err != nil {
							return nil, err
						}
					}
					return nil, client.GitMarkResolved(ctx, key.threadID, paths)
				}
				if err := client.GitResolveFileSide(ctx, key.threadID, key.path, ours); err != nil {
					return nil, err
				}
				return nil, client.GitMarkResolved(ctx, key.threadID, []string{key.path})
			}, "")
		},
		OnCancel: clear,
	})
}
