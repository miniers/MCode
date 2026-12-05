package mcodeui

import (
	"context"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func reviewScope(scope string) string {
	switch scope {
	case "all", "session", "pr":
		return scope
	case "uncommitted":
		return "all"
	default:
		return "turn"
	}
}

func reviewScopeTitle(scope string) string {
	switch reviewScope(scope) {
	case "pr":
		return "PR"
	case "session":
		return locale.T("gitScopeChat")
	case "all":
		return locale.T("gitAll")
	default:
		return locale.T("gitScopeTurn")
	}
}

func (s *chatState) loadReview(dp *diffPanelState, client reviewClient, threadID, turnID string) {
	loadReviewPreference(s, dp, threadID)
	diffPanelMu.Lock()
	scope, number := reviewScope(dp.scope), dp.prNumber
	if scope != "turn" {
		turnID = ""
	}
	dp.scope = scope
	dp.requestGen++
	gen := dp.requestGen
	if dp.threadID != threadID {
		dp.sessionFiles = nil
	}
	dp.threadID, dp.turnID = threadID, turnID
	dp.loading, dp.err = threadID != "", ""
	// 旧正文请求不能阻止新批次重新取数。
	for key, entry := range dp.contents {
		if entry.loading || entry.err != "" {
			delete(dp.contents, key)
		}
	}
	if threadID == "" {
		dp.snapshot = ReviewSnapshot{}
		dp.selectedPath = ""
		dp.sessionFiles = nil
	}
	diffPanelMu.Unlock()
	publishGitPaneArea(getGitPaneState(s), "pane")
	s.invalidate()
	if threadID == "" {
		return
	}
	if scope == "all" {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			sessSnap, sessErr := getReview(ctx, client, threadID, "session", "", 0, "")
			var files map[string]bool
			if sessErr == nil && sessSnap.Unavailable == "" {
				files = make(map[string]bool, len(sessSnap.Files))
				for _, f := range sessSnap.Files {
					if f.Path != "" {
						files[f.Path] = true
					}
				}
			}
			diffPanelMu.Lock()
			valid := dp.requestGen == gen && dp.threadID == threadID && reviewScope(dp.scope) == "all"
			changed := valid && (len(files) != len(dp.sessionFiles) || len(files) > 0)
			if valid {
				dp.sessionFiles = files
			}
			diffPanelMu.Unlock()
			if changed {
				publishGitPaneArea(getGitPaneState(s), "pane")
				s.invalidate()
			}
		}()
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		snapshot, err := getReview(ctx, client, threadID, scope, turnID, number, "")
		diffPanelMu.Lock()
		if dp.requestGen != gen || dp.threadID != threadID || reviewScope(dp.scope) != scope || dp.turnID != turnID || dp.prNumber != number {
			diffPanelMu.Unlock()
			return
		}
		dp.loading = false
		if err != nil {
			dp.err = err.Error()
		} else {
			snapshot.Scope = scope
			if scope == "pr" {
				snapshot.Number = number
			}
			if scope == "turn" && snapshot.TurnID == "" {
				snapshot.TurnID = turnID
			}
			if scope == "session" && snapshot.Unavailable == "" {
				files := make(map[string]bool, len(snapshot.Files))
				for _, f := range snapshot.Files {
					if f.Path != "" {
						files[f.Path] = true
					}
				}
				dp.sessionFiles = files
			}
			dp.snapshot = snapshot
			selected := dp.pendingPath
			if selected == "" {
				selected = dp.selectedPath
			}
			dp.selectedPath = ""
			for _, file := range snapshot.Files {
				if toolDiffPathMatch(file.Path, selected) {
					dp.selectedPath = file.Path
					break
				}
			}
			dp.pendingPath = ""
		}
		diffPanelMu.Unlock()
		publishGitPaneArea(getGitPaneState(s), "pane")
		if err == nil {
			rememberReviewPreference(s, dp, threadID)
		}
		s.invalidate()
	}()
}

func (s *chatState) selectReviewScope(dp *diffPanelState, scope string) {
	diffPanelMu.Lock()
	dp.scope = reviewScope(scope)
	threadID := dp.threadID
	diffPanelMu.Unlock()
	// 只有「未提交」需要 Git 状态；离开后停掉文件监听。
	s.mu.Lock()
	st := inspectorExistingSessionLocked(s, s.selectedThreadID)
	s.mu.Unlock()
	if st != nil {
		inspectorSyncVisibility(st)
	}
	inspectorFollowPause(s, threadID)
	s.loadDiff(threadID, "")
}

// renderReviewScope 用分段控件切换范围：全部、本轮、会话，有 PR 时追加 PR。
func renderReviewScope(s *chatState, dp *diffPanelState) {
	bindGitPaneUIContext(s, ui.Current())
	type scopeMeta struct {
		hasPR  bool
		number int
	}
	metaSig := ui.NewSignal(scopeMeta{})
	selectedSig := ui.NewSignal(0)
	var curValues []string

	syncScope := func() {
		diffPanelMu.Lock()
		scope, number := reviewScope(dp.scope), dp.prNumber
		diffPanelMu.Unlock()
		_, ok := s.client.(reviewPRClient)
		hasPR := ok && number > 0
		values := []string{"all", "turn", "session"}
		if hasPR {
			values = append(values, "pr")
		}
		curValues = values
		sel := 0
		for i, value := range values {
			if value == scope {
				sel = i
				break
			}
		}
		metaSig.Set(scopeMeta{hasPR: hasPR, number: number})
		if selectedSig.Peek() != sel {
			selectedSig.Set(sel)
		}
	}

	if s != nil {
		ui.Watch(func() uint64 { return gitPaneAreaSignal(s, "pane").Get() }, func(_, _ uint64) { syncScope() })
	}

	selectScope := func(i int) {
		if i < 0 || i >= len(curValues) {
			return
		}
		target := curValues[i]
		diffPanelMu.Lock()
		cur := reviewScope(dp.scope)
		diffPanelMu.Unlock()
		if cur != target {
			s.selectReviewScope(dp, target)
		}
	}
	ui.Show(func() bool { return !metaSig.Get().hasPR }, func() {
		Segmented("review-scope", selectedSig, []Segment{
			{Label: reviewScopeTitle("all")},
			{Label: reviewScopeTitle("turn")},
			{Label: reviewScopeTitle("session")},
		}, selectScope)
	}, func() {
		Segmented("review-scope-pr", selectedSig, []Segment{
			{Label: reviewScopeTitle("all")},
			{Label: reviewScopeTitle("turn")},
			{Label: reviewScopeTitle("session")},
			{Label: fmt.Sprintf("PR #%d", metaSig.Get().number)},
		}, selectScope)
	})
}

// 轮次来自消息记录，不为获取菜单而额外读取整批 patch。
func reviewTurns(s *chatState) ThreadDiff {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := ThreadDiff{}
	seen := map[string]bool{}
	for _, m := range s.messages {
		if m.TurnID != "" && !seen[m.TurnID] {
			seen[m.TurnID] = true
			data.Turns = append(data.Turns, DiffTurn{TurnID: m.TurnID, Index: m.TurnIndex, HasChanges: true})
		}
	}
	return data
}
