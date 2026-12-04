package mcodeui

import (
	"context"
	"fmt"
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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type gitBlameState struct {
	mu               sync.Mutex
	path             string
	lines            []git.BlameLine
	blocks           []git.BlameBlock
	blockByRow       []int
	list             ui.ListState
	loading          bool
	err              error
	seq              uint64
	hoverBlock       int
	hoverRow         int
	hoverSeen        bool
	hoverManaged     bool
	earliest, latest time.Time
	pending          bool
}

// shortcut: 面板销毁时不清理，按会话数量级可忽略；若会话量很大再接到 dispose。
var gitBlameStates sync.Map // *gitPaneState → *gitBlameState

func gitBlameStateFor(ps *gitPaneState) *gitBlameState {
	if ps == nil {
		return nil
	}
	st, _ := gitBlameStates.LoadOrStore(ps, &gitBlameState{hoverBlock: -1, hoverRow: -1})
	return st.(*gitBlameState)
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
	c := ui.Current()
	st := gitBlameStateFor(ps)
	if st == nil || s == nil {
		return
	}
	st.mu.Lock()
	changed := st.path != path
	var seq uint64
	if changed {
		st.path, st.lines, st.blocks, st.blockByRow, st.err = path, nil, nil, nil, nil
		st.loading, st.pending = false, true
		st.hoverBlock, st.hoverRow = -1, -1
		st.hoverSeen = false
		st.seq++
		seq = st.seq
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		st.list = ui.ListState{}
	}
	loading, err, lines, blocks := st.loading, st.err, st.lines, st.blocks
	st.mu.Unlock()
	if changed {
		go loadGitBlame(s, ps, st, threadID, path, seq)
	}
	if err != nil {
		renderGitPaneEmpty(err.Error(), IconGitBranch())
		return
	}
	if len(lines) > 20000 {
		renderGitPaneEmpty(locale.T("gitFileTooLarge"), IconGitBranch())
		return
	}
	for _, line := range lines {
		if strings.ContainsRune(line.Text, '\x00') {
			renderGitPaneEmpty(locale.T("gitBinaryFile"), IconGitBranch())
			return
		}
	}
	if loading {
		LoadingIndicator(nil, "", IconSM)
		return
	}
	if len(lines) == 0 {
		return
	}

	st.mu.Lock()
	defer st.mu.Unlock()
	if st.path != path || st.seq != seq && changed {
		return
	}
	st.hoverManaged = true
	st.hoverSeen = false
	st.list.Key = func(i int) any { return lines[i].Line }
	// TODO(mygo 1.0): ui.List takes a signal in 1.0, not a pointer: keep st.list in a *ui.Signal and pass it
	list := ui.List(&st.list, len(lines), func(i int) {
		renderGitBlameLine(st, lines, blocks, i, onOpenCommit)
	}).Key("git-blame-lines-" + path).
		Style(ui.Style{Width: style.Fill, Height: style.Fill, MinHeight: style.Px(0)})
	list.Draw(func(_ *ui.Painter, _ ui.Rect) {
		if !st.hoverSeen && (st.hoverBlock != -1 || st.hoverRow != -1) {
			st.hoverBlock, st.hoverRow = -1, -1
			// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
			c.Invalidate()
		}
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
		s.invalidate()
		return
	}
	timer := time.AfterFunc(150*time.Millisecond, func() {
		st.mu.Lock()
		if st.seq == seq && st.pending {
			st.loading = true
		}
		st.mu.Unlock()
		s.invalidate()
	})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	lines, err := client.GitBlame(ctx, threadID, path, "")
	timer.Stop()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.seq != seq {
		return
	}
	if err != nil {
		st.err, st.loading, st.pending = err, false, false
		st.mu.Unlock()
		ps.fail(err)
		st.mu.Lock()
		s.invalidate()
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
	s.invalidate()
}

func renderGitBlameLine(st *gitBlameState, lines []git.BlameLine, blocks []git.BlameBlock, i int, onOpenCommit func(string)) {
	c := ui.Current()
	line := lines[i]
	blockIndex := st.blockByRow[i]
	first := line.Line == blocks[blockIndex].Start
	uncommitted := strings.Trim(line.SHA, "0") == ""
	row := ui.Row().Key(fmt.Sprintf("git-blame-line-%d", i)).Style(ui.Style{Width: style.Fill, Height: style.Px(Space6), Align: style.Center})
	row.Children(func() {
		ui.Row().Style(ui.Style{Width: style.Px(Space0), Height: style.Px(Space6), Background: ThemeAccent().Alpha(gitBlameTimeAlpha(st.earliest, st.latest, line.AuthorTime))})
		// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
		info := ui.ButtonBase().Key(fmt.Sprintf("git-blame-info-%d", i)).Label(fmt.Sprintf("%s %d", line.SHA, line.Line)).Style(ui.Style{Width: 168, Height: style.Px(Space6), Padding: style.Pad(0)}).Transition(motionFeedback())
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if info.Hovered() {
			st.hoverSeen = true
			st.hoverRow = i
			if st.hoverBlock != blockIndex {
				st.hoverBlock = blockIndex
				// TODO(mygo 1.0): c.Invalidate is not in 1.0's *ui.Context
				c.Invalidate()
			}
		} else if !st.hoverManaged && st.hoverRow == i {
			st.hoverBlock, st.hoverRow = -1, -1
			c.Invalidate()
		}
		if st.hoverBlock == blockIndex {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			info.Background(ThemeHover())
		}
		if first && i > 0 {
			// TODO(mygo 1.0): .BorderWidth is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .BorderColor is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			info.BorderColor(ThemeBorder()).BorderWidth(Hairline, 0, 0, 0)
		}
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
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if uncommitted {
				ui.Text(locale.T("gitUncommitted")).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1})
				return
			}
			ui.Text(blameInitials(line.Author)).Style(ui.Style{Width: style.Px(Space5), Height: style.Px(Space5), Radius: RadiusPill, Background: ThemeAccent().Alpha(0.2), FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
			ui.Text(formatRelativeTime(line.AuthorTime)).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), MaxLines: 1, NoShrink: true})
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(line.Summary).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemePrimaryText(), MaxLines: 1, Ellipsis: "…", MinWidth: style.Px(0)}).Shrink(1)
		})
		ui.Textf("%d", line.Line).Style(ui.Style{Width: style.Px(Space8 + Space4), Font: "monospace", FontSize: uiFont(TypeCode), TextColor: ThemeTertiaryText(), TextAlign: style.End, MaxLines: 1})
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Text(line.Text).Style(ui.Style{Font: "monospace", FontSize: uiFont(TypeCode), TextColor: ThemePrimaryText(), MaxLines: 1}).Shrink(1)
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
