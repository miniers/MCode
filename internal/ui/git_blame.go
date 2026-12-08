package mcodeui

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/git"
	"mcode/internal/locale"
)

// gitBlameClient 是逐行追溯所需的最小后端能力。
type gitBlameClient interface {
	GitBlame(ctx context.Context, threadID, path, rev string) ([]git.BlameLine, error)
}

type gitBlameState struct {
	mu               sync.Mutex
	uiContext        *ui.Context
	path             string
	lines            []git.BlameLine
	blocks           []git.BlameBlock
	blockByRow       []int
	loading          bool
	err              error
	seq              uint64
	hoverBlockSig    *ui.Signal[int]
	hoverRow         int
	earliest, latest time.Time
	pending          bool
	viewSeq          uint64
	viewSig          *ui.Signal[gitBlameSnapshot]
}

type gitBlameSnapshot struct {
	loading    bool
	err        string
	lines      []git.BlameLine
	blocks     []git.BlameBlock
	blockByRow []int
	earliest   time.Time
	latest     time.Time
}

func gitBlameSnapshotEqual(a, b gitBlameSnapshot) bool {
	return a.loading == b.loading && a.err == b.err && a.earliest == b.earliest && a.latest == b.latest &&
		slices.Equal(a.lines, b.lines) && slices.Equal(a.blocks, b.blocks) && slices.Equal(a.blockByRow, b.blockByRow)
}

// shortcut: 面板销毁时不清理，按会话数量级可忽略；若会话量很大再接到 dispose。
var gitBlameStates sync.Map // *gitPaneState → *gitBlameState

func gitBlameStateFor(ps *gitPaneState) *gitBlameState {
	if ps == nil {
		return nil
	}
	st, _ := gitBlameStates.LoadOrStore(ps, &gitBlameState{
		hoverBlockSig: ui.NewSignal(-1),
		hoverRow:      -1,
	})
	return st.(*gitBlameState)
}

func (st *gitBlameState) hoverSignal() *ui.Signal[int] {
	if st == nil {
		return nil
	}
	st.mu.Lock()
	if st.hoverBlockSig == nil {
		st.hoverBlockSig = ui.NewSignal(-1)
	}
	sig := st.hoverBlockSig
	st.mu.Unlock()
	return sig
}

func (st *gitBlameState) viewSignal() *ui.Signal[gitBlameSnapshot] {
	st.mu.Lock()
	if st.viewSig == nil {
		st.viewSig = ui.NewSignalFunc(gitBlameSnapshot{}, gitBlameSnapshotEqual)
	}
	sig := st.viewSig
	st.mu.Unlock()
	return sig
}

func publishGitBlameView(s *chatState, st *gitBlameState) {
	if s == nil || st == nil {
		return
	}
	st.mu.Lock()
	if st.viewSig == nil {
		st.mu.Unlock()
		return
	}
	st.viewSeq++
	seq, sig := st.viewSeq, st.viewSig
	snapshot := gitBlameSnapshot{
		loading: st.loading, lines: slices.Clone(st.lines), blocks: slices.Clone(st.blocks),
		blockByRow: slices.Clone(st.blockByRow), earliest: st.earliest, latest: st.latest,
	}
	if st.err != nil {
		snapshot.err = st.err.Error()
	}
	st.mu.Unlock()
	st.mu.Lock()
	uiContext := st.uiContext
	st.mu.Unlock()
	postFileManagerUI(s, uiContext, func() {
		st.mu.Lock()
		latest := st.viewSeq == seq && st.viewSig == sig
		st.mu.Unlock()
		if latest {
			sig.Set(snapshot)
		}
	})
}

// gitBlameTimeAlpha 把提交时间映射为新旧色条透明度。
func gitBlameTimeAlpha(earliest, latest, at time.Time) float32 {
	if !earliest.Before(latest) {
		return 1
	}
	ratio := float32(at.Sub(earliest)) / float32(latest.Sub(earliest))
	if ratio < 0 {
		ratio = 0
	} else if ratio > 1 {
		ratio = 1
	}
	return 0.15 + ratio*0.85
}

func renderGitBlameView(s *chatState, threadID string, ps *gitPaneState, path string, onOpenCommit func(sha string)) {
	st := gitBlameStateFor(ps)
	if st == nil || s == nil {
		return
	}
	c := ui.Current()
	transient := isTransientUIContext(c)
	st.mu.Lock()
	if !transient || st.uiContext == nil {
		st.uiContext = c
	}
	st.mu.Unlock()
	s.bindUIContext(c)
	viewSig := st.viewSignal()
	st.mu.Lock()
	changed := st.path != path
	var seq uint64
	if changed {
		st.path, st.lines, st.blocks, st.blockByRow, st.err = path, nil, nil, nil, nil
		st.loading, st.pending = false, true
		st.hoverRow = -1
		st.seq++
		seq = st.seq
	}
	st.mu.Unlock()
	if changed {
		if st.hoverSignal().Peek() != -1 {
			c.Post(func() { st.hoverSignal().Set(-1) })
		}
		publishGitBlameView(s, st)
		go loadGitBlame(s, ps, st, threadID, path, seq)
	}

	ui.Column().Key("git-blame-content").Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
		ui.Show(func() bool { return viewSig.Get().err != "" }, func() {
			ui.DynamicOn(func() string { return viewSig.Get().err }, func(errText string) {
				renderGitPaneEmpty(errText, IconGitBranch())
			})
		})
		ui.Show(func() bool { return viewSig.Get().loading }, func() {
			LoadingIndicator("git-blame-loading", "", IconSM)
		})
		ui.Show(func() bool { return len(viewSig.Get().lines) > 20000 }, func() {
			renderGitPaneEmpty(locale.T("gitFileTooLarge"), IconGitBranch())
		})
		ui.Show(func() bool {
			for _, line := range viewSig.Get().lines {
				if strings.ContainsRune(line.Text, '\x00') {
					return true
				}
			}
			return false
		}, func() { renderGitPaneEmpty(locale.T("gitBinaryFile"), IconGitBranch()) })
		ui.ScrollView().Key("git-blame-lines-"+path).Style(style.Width(style.Fill), style.Height(style.Fill), style.MinHeight(0)).Children(func() {
			ui.For(func() []git.BlameLine { return viewSig.Get().lines }, func(line git.BlameLine) int { return line.Line }, func(line git.BlameLine) {
				snapshot := viewSig.Peek()
				index := slices.IndexFunc(snapshot.lines, func(candidate git.BlameLine) bool { return candidate.Line == line.Line })
				if index >= 0 && index < len(snapshot.blockByRow) {
					renderGitBlameLine(st, line, snapshot.blockByRow, snapshot.blocks, snapshot.earliest, snapshot.latest, index, onOpenCommit)
				}
			})
		})
	})
}

func loadGitBlame(s *chatState, ps *gitPaneState, st *gitBlameState, threadID, path string, seq uint64) {
	client, ok := s.client.(gitBlameClient)
	if !ok {
		err := fmt.Errorf("%s", locale.T("gitBlameUnsupported"))
		st.mu.Lock()
		if st.seq == seq {
			st.err, st.loading, st.pending = err, false, false
		}
		st.mu.Unlock()
		ps.fail(err)
		publishGitBlameView(s, st)
		return
	}
	timer := time.AfterFunc(150*time.Millisecond, func() {
		st.mu.Lock()
		if st.seq == seq && st.pending {
			st.loading = true
		}
		st.mu.Unlock()
		publishGitBlameView(s, st)
		s.invalidate()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	lines, err := client.GitBlame(ctx, threadID, path, "")
	timer.Stop()
	st.mu.Lock()
	if st.seq != seq {
		st.mu.Unlock()
		return
	}
	if err != nil {
		st.err, st.loading, st.pending = err, false, false
		st.mu.Unlock()
		ps.fail(err)
		publishGitBlameView(s, st)
		return
	}
	st.lines, st.blocks, st.blockByRow = lines, git.BlameBlocks(lines), make([]int, len(lines))
	st.earliest, st.latest = time.Time{}, time.Time{}
	bi := 0
	for i, line := range lines {
		for bi+1 < len(st.blocks) && line.Line > st.blocks[bi].End {
			bi++
		}
		st.blockByRow[i] = bi
		if !line.AuthorTime.IsZero() {
			if st.earliest.IsZero() || line.AuthorTime.Before(st.earliest) {
				st.earliest = line.AuthorTime
			}
			if st.latest.IsZero() || line.AuthorTime.After(st.latest) {
				st.latest = line.AuthorTime
			}
		}
	}
	st.err, st.loading, st.pending = nil, false, false
	st.mu.Unlock()
	publishGitBlameView(s, st)
	s.invalidate()
}

func renderGitBlameLine(st *gitBlameState, line git.BlameLine, blockByRow []int, blocks []git.BlameBlock, earliest, latest time.Time, i int, onOpenCommit func(string)) {
	hoverBlockSig := st.hoverSignal()
	blockIndex := blockByRow[i]
	first := line.Line == blocks[blockIndex].Start
	uncommitted := strings.Trim(line.SHA, "0") == ""
	row := ui.Row().Key(fmt.Sprintf("git-blame-line-%d", line.Line)).Style(style.Width(style.Fill), style.Height(Space6), style.Align(style.Center))
	row.Children(func() {
		ui.Row().Style(style.Width(Space0), style.Height(Space6), style.Background(style.Palette.Accent.Alpha(gitBlameTimeAlpha(earliest, latest, line.AuthorTime))))
		infoStyle := style.Of(
			style.Width(168),
			style.Height(Space6),
			style.Padding(0),
			motionFeedback(),
			style.When(func() bool { return hoverBlockSig.Get() == blockIndex }, style.Background(style.Palette.Text.Alpha(0.08))),
		)
		if first && i > 0 {
			infoStyle = style.Of(infoStyle, style.BorderColor(style.Palette.Border), style.BorderWidth(Hairline, 0, 0, 0))
		}
		info := ui.ButtonBase().Key(fmt.Sprintf("git-blame-info-%d", line.Line)).Label(fmt.Sprintf("%s %d", line.SHA, line.Line)).Style(infoStyle).OnHover(func(in bool) {
			if in {
				st.hoverRow = i
				hoverBlockSig.Set(blockIndex)
			} else if st.hoverRow == i {
				st.hoverRow = -1
				hoverBlockSig.Set(-1)
			}
		})
		if !uncommitted {
			info.Tooltip(fmt.Sprintf("%s · %s · %s\n%s", line.Author, line.AuthorTime.Format("2006-01-02 15:04"), shortBlameSHA(line.SHA), line.Summary))
			if onOpenCommit != nil {
				info.OnClick(func() { onOpenCommit(line.SHA) })
			}
		}
		info.Children(func() {
			if !first {
				return
			}
			if uncommitted {
				ui.Text(locale.T("gitUncommitted")).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				return
			}
			ui.Text(blameInitials(line.Author)).Style(style.Width(Space5), style.Height(Space5), style.Radius(RadiusPill), style.Background(style.Palette.Accent.Alpha(0.2)), style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Accent))
			ui.Text(formatRelativeTime(line.AuthorTime)).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
			ui.Text(line.Summary).Style(style.FontSize(uiFontBind(TypeCaption)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
		})
		ui.Textf("%d", line.Line).Style(style.Width(Space8+Space4), style.Font("monospace"), style.FontSize(uiFontBind(TypeCode)), style.TextColor(ThemeTertiaryText), style.TextAlign(style.End), style.SingleLine(true))
		ui.Text(line.Text).Style(style.Font("monospace"), style.FontSize(uiFontBind(TypeCode)), style.TextColor(style.Palette.Text), style.SingleLine(true), style.MinWidth(0))
	})
}

func blameInitials(author string) string {
	parts := strings.Fields(author)
	if len(parts) == 0 {
		return "?"
	}
	if len(parts) == 1 {
		r := []rune(parts[0])
		return string(r[0])
	}
	return string([]rune(parts[0])[0]) + string([]rune(parts[len(parts)-1])[0])
}

func shortBlameSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}

func init() { gitPaneBlameView = renderGitBlameView }
