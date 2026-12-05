package mcodeui

import (
	"context"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

func reviewFixture() (ReviewSnapshot, ReviewSnapshot) {
	list := ReviewSnapshot{Scope: "turn", TurnID: "turn-1", BaseRevision: "base", HeadRevision: "head", Files: []ReviewFile{{Path: "a.go", Status: "modified", Language: "go"}, {Path: "b.go", Status: "added"}}}
	full := list
	full.File = &ReviewFileContent{Path: "a.go", OldText: "package main\nvar a = 1\n", NewText: "package main\nvar a = 2\n"}
	return list, full
}

func newReviewTester(t *testing.T, client Client) (*chatState, *ui.Tester, *diffPanelState) {
	t.Helper()
	s, view := buildRoot(client)
	t.Cleanup(s.close)
	tt := ui.NewTester(view, 1200, 750)
	waitChatReady(t, tt)
	tt.Key(ui.Cmd, ui.KeyD)
	tt.Advance(DurSheet + 50*time.Millisecond)
	dp := getDiffPanelState(s)
	waitFor(t, tt, func() bool { diffPanelMu.Lock(); defer diffPanelMu.Unlock(); return dp.requestGen > 0 && !dp.loading })
	return s, tt, dp
}

func TestReviewDiffFullLineCoordinates(t *testing.T) {
	prefix := strings.Repeat("unchanged\n", 1233)
	view := newReviewDiffView(ReviewFileContent{Path: "a.go", OldText: prefix + "old\n", NewText: prefix + "new\n"}, "go")
	hunks := view.state.Hunks()
	if len(hunks) != 1 || hunks[0].OldStart != 1233 || hunks[0].NewStart != 1233 {
		t.Fatalf("全文坐标错误: %+v", hunks)
	}
	if view.state.Editable || view.state.NoLineNumbers || view.state.Inline == editor.DiffInlineNone || view.state.FitContent {
		t.Fatal("只读、行号、行内高亮或有界视口配置错误")
	}
	if view.state.New.Language() == nil {
		t.Fatal("未识别 Go 语法")
	}
	unknown := newReviewDiffView(ReviewFileContent{Path: "a.unknown", NewText: "plain"}, "")
	if unknown.state.New.Language() != nil {
		t.Fatal("未知扩展名不应伪造语言")
	}
}

func TestReviewUnifiedSplitSharedState(t *testing.T) {
	content := benchReviewContent(200)
	view := newReviewDiffView(content, "go")
	old, next := view.state.Old, view.state.New
	split, width := ui.NewSignal(false), ui.NewSignal(float32(800))
	tt := ui.NewTester(func() {
		ui.Dynamic(func() {
			renderReviewDiffView("diff", view, split.Get(), width.Get(), false).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	}, 800, 300)
	tt.Frame()
	view.state.SetScrollY(1000)
	tt.Frame()
	tt.Frame()
	anchorY := view.state.ScrollY()
	if anchorY <= 0 {
		t.Fatal("未滚动")
	}
	view.state.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffNew, Start: 50, End: 51}, true)
	split.Set(true)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if view.state.Layout != editor.DiffSplit || view.state.New != next || view.state.Old != old {
		t.Fatal("布局切换替换了全文状态")
	}
	width.Set(400)
	tt.Frame()
	tt.Frame()
	tt.Frame()
	if view.state.Layout != editor.DiffUnified || !split.Peek() {
		t.Fatal("窄栏应临时统一且保留并排偏好")
	}
	if math.Abs(view.state.ScrollY()-anchorY) > 50 {
		t.Fatalf("切换丢失定位: %v -> %v", anchorY, view.state.ScrollY())
	}
	if selection, ok := view.state.SelectedLines(); !ok || selection.Start != 50 {
		t.Fatal("切换丢失行选区")
	}
	width.Set(800)
	tt.Frame()
	tt.Frame()
	if view.state.Layout != editor.DiffSplit {
		t.Fatal("加宽后未恢复并排")
	}
}

func TestReviewCardsFetchOnlyOpenCards(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	list.Files[0].Additions, list.Files[0].Deletions = 1, 1
	list.Files = append(list.Files, ReviewFile{Path: "big.go", Status: "M", Additions: diffLargeFileLineThreshold + 1})
	fake.SetReviewSnapshot("t1", "turn", "", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	_, tt, dp := newReviewTester(t, fake)
	if !hasText(tt, "a.go") || !hasText(tt, "b.go") || !hasText(tt, "big.go") || !hasText(tt, "+1") || !hasText(tt, "−1") {
		t.Fatal("文件卡片头缺少文件名或增删行数")
	}
	diffPanelMu.Lock()
	loaded := len(dp.views)
	diffPanelMu.Unlock()
	if loaded != 0 {
		t.Fatalf("默认折叠不应读取正文：%d 个视图", loaded)
	}
	clickText(t, tt, "a.go")
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		for _, view := range dp.views {
			if view != nil {
				return true
			}
		}
		return false
	})
	for _, call := range fake.ReviewGetCalls() {
		if call.Path == "big.go" {
			t.Fatal("超大文件默认折叠，不应读取全文")
		}
	}
	clickText(t, tt, "a.go")
	tt.Advance(DurSlow)
	tt.Frame()
	diffPanelMu.Lock()
	open, ok := dp.cardOpen["a.go"]
	diffPanelMu.Unlock()
	if !ok || open {
		t.Fatal("再次点击文件头应收起卡片")
	}
	if tt.FrameRequested() {
		t.Fatal("卡片收起动画结束后仍在请求下一帧")
	}
}

func TestReviewBinaryAndLargeFileFallback(t *testing.T) {
	for _, tc := range []struct {
		name string
		file ReviewFileContent
	}{
		{"二进制文件", ReviewFileContent{Binary: true}}, {"文件过大", ReviewFileContent{TooLarge: true}}, {"文件版本不可用", ReviewFileContent{Missing: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if newReviewDiffView(tc.file, "") != nil {
				t.Fatal("不可用正文不应成为空 diff")
			}
			fake := NewFakeClient()
			list, _ := reviewFixture()
			list.Files = []ReviewFile{{Path: "a.go", Binary: tc.file.Binary, TooLarge: tc.file.TooLarge, Missing: tc.file.Missing}}
			fake.SetReviewSnapshot("t1", "turn", "", "", list)
			_, tt, dp := newReviewTester(t, fake)
			clickText(t, tt, "a.go")
			waitFor(t, tt, func() bool { return hasText(tt, tc.name) })
			if len(dp.views) != 0 {
				t.Fatal("不可用文件不应创建 Buffer")
			}
			for _, call := range fake.ReviewGetCalls() {
				if call.Path != "" {
					t.Fatal("元数据已标记不可用，不应读取全文")
				}
			}
		})
	}
}

func TestReviewUnavailableShowsReason(t *testing.T) {
	fake := NewFakeClient()
	reason := "该轮缺少起始 checkpoint"
	fake.SetReviewSnapshot("t1", "turn", "", "", ReviewSnapshot{Unavailable: reason})
	_, tt, _ := newReviewTester(t, fake)
	if !hasText(tt, reason) || hasText(tt, diffEmptyTitle) {
		t.Fatal("应显示后端真实原因，不能伪装成无改动")
	}
}

func TestReviewHiddenStateCacheBounded(t *testing.T) {
	dp := &diffPanelState{}
	for i := 0; i < reviewDiffCacheLimit*4; i++ {
		key := reviewDiffKey{workspace: "root", scope: "turn", head: fmt.Sprint(i), path: "a.go"}
		reviewViewFor(dp, key, ReviewFileContent{Path: "a.go", OldText: "old", NewText: "new"}, "go")
	}
	if len(dp.views) != reviewDiffCacheLimit || len(dp.viewOrder) != reviewDiffCacheLimit {
		t.Fatal("隐藏面板编辑器缓存没有上限")
	}
}

type reviewHookClient struct {
	Client
	source reviewClient
	get    func(context.Context, string, string, string, string) (ReviewSnapshot, error)
}

func (f reviewHookClient) ReviewGet(ctx context.Context, tid, scope, turn, path string) (ReviewSnapshot, error) {
	if f.get != nil {
		return f.get(ctx, tid, scope, turn, path)
	}
	return f.source.ReviewGet(ctx, tid, scope, turn, path)
}

func TestReviewScopeSwitchKeepsOldUntilReady(t *testing.T) {
	fake := NewFakeClient()
	list, _ := reviewFixture()
	started, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var sessionOnce sync.Once
	client := reviewHookClient{Client: fake, get: func(ctx context.Context, tid, scope, turn, path string) (ReviewSnapshot, error) {
		switch scope {
		case "session":
			blocked := false
			sessionOnce.Do(func() { blocked = true })
			if !blocked {
				return ReviewSnapshot{Scope: scope}, nil
			}
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return ReviewSnapshot{}, ctx.Err()
			}
			defer close(done)
			return ReviewSnapshot{Scope: scope, HeadRevision: "stale", Files: []ReviewFile{{Path: "stale.go"}}}, nil
		case "uncommitted":
			return ReviewSnapshot{Scope: scope, HeadRevision: "work", Files: []ReviewFile{{Path: "work.go"}}}, nil
		default:
			return list, nil
		}
	}}
	s, tt, dp := newReviewTester(t, client)
	s.selectReviewScope(dp, "session")
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("未请求整个会话")
	}
	tt.Frame()
	if !hasText(tt, "a.go") {
		t.Fatal("新批次就绪前不应清空旧内容")
	}
	s.selectReviewScope(dp, "all")
	waitFor(t, tt, func() bool { return hasText(tt, "work.go") })
	close(release)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("旧请求未结束")
	}
	for i := 0; i < 5; i++ {
		tt.Frame()
	}
	diffPanelMu.Lock()
	head := dp.snapshot.HeadRevision
	diffPanelMu.Unlock()
	if head != "work" || hasText(tt, "stale.go") {
		t.Fatal("过期回包覆盖了当前作用域")
	}
}

func TestTimelineAndInspectorUseSameRevision(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	s.loadToolReview(fake, "t1", 0, "turn-1", s.toolDiff.generation)
	dp := getDiffPanelState(s)
	s.loadDiff("t1", "turn-1")
	tt := ui.NewTester(func() { renderReviewPanel(s, dp) }, 480, 600)
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		return !dp.loading && dp.snapshot.HeadRevision == "head"
	})
	s.mu.Lock()
	timeline := *s.toolDiff.reviews["t1|turn-1"].snapshot
	s.mu.Unlock()
	key := reviewKey(s, "t1", timeline, "a.go")
	entry := reviewContentFor(s, dp, key)
	waitFor(t, tt, func() bool { entry = reviewContentFor(s, dp, key); return !entry.loading })
	diffPanelMu.Lock()
	inspectorKey := reviewKey(s, "t1", dp.snapshot, "a.go")
	diffPanelMu.Unlock()
	if key != inspectorKey || entry.content == nil {
		t.Fatal("时间线和右栏没有使用同一版本坐标")
	}
	a := reviewViewFor(dp, key, *entry.content, "go")
	timelineKey := key
	timelineKey.surface = "message"
	b := reviewViewFor(dp, timelineKey, *entry.content, "go")
	if fmt.Sprint(a.state.Hunks()) != fmt.Sprint(b.state.Hunks()) || a.state.New.String() != b.state.New.String() {
		t.Fatal("两处全文或行号不同")
	}
	if a.state == b.state {
		t.Fatal("两个同时显示的视口不能共用滚动状态")
	}
}

func TestReviewRejectsChangedRevision(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	full.HeadRevision = "new-head"
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	s := newChatState(fake)
	t.Cleanup(s.close)
	dp := getDiffPanelState(s)
	key := reviewKey(s, "t1", list, "a.go")
	tt := ui.NewTester(func() { ui.Text("wait") }, 400, 300)
	reviewContentFor(s, dp, key)
	waitFor(t, tt, func() bool { return !reviewContentFor(s, dp, key).loading })
	entry := reviewContentFor(s, dp, key)
	if entry.content != nil || entry.err != "改动已更新，请刷新" {
		t.Fatalf("不应接纳漂移版本: %+v", entry)
	}
}

func TestReviewScopeMenuAndTurnIsolation(t *testing.T) {
	fake := NewFakeClient()
	list, _ := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "", "", list)
	fake.SetReviewSnapshot("t1", "session", "", "", ReviewSnapshot{HeadRevision: "session-head", Files: []ReviewFile{{Path: "session.go"}}})
	fake.SetReviewSnapshot("t1", "uncommitted", "", "", ReviewSnapshot{HeadRevision: "working-head", Files: []ReviewFile{{Path: "working.go"}}})
	s, tt, dp := newReviewTester(t, fake)
	if !hasText(tt, "全部") || !hasText(tt, "本轮") || !hasText(tt, "会话") {
		t.Fatal("作用域分段控件不完整")
	}
	clickText(t, tt, "会话")
	waitFor(t, tt, func() bool { return hasText(tt, "session.go") })
	diffPanelMu.Lock()
	dp.turnID = "old-turn"
	diffPanelMu.Unlock()
	s.selectReviewScope(dp, "all")
	waitFor(t, tt, func() bool { return hasText(tt, "working.go") })
	for _, call := range fake.ReviewGetCalls() {
		if call.Scope != "turn" && call.TurnID != "" {
			t.Fatal("非本轮作用域泄漏了轮次参数")
		}
	}
	s.mu.Lock()
	s.selectedThreadID = "t2"
	s.mu.Unlock()
	other := getDiffPanelState(s)
	if reviewScope(other.scope) != "turn" {
		t.Fatal("新会话作用域应为本轮")
	}
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	if getDiffPanelState(s) != dp || dp.scope != "all" {
		t.Fatal("返回会话未恢复作用域")
	}
}

func TestReviewScopeLegacyUncommitted(t *testing.T) {
	if got := reviewScope("uncommitted"); got != "all" {
		t.Fatalf("reviewScope(uncommitted) = %q, want all", got)
	}
	if got := reviewScope("all"); got != "all" {
		t.Fatalf("reviewScope(all) = %q, want all", got)
	}
	if got := reviewScopeTitle("uncommitted"); got != "全部" {
		t.Fatalf("reviewScopeTitle(uncommitted) = %q, want 全部", got)
	}
	if got := reviewScopeTitle("all"); got != "全部" {
		t.Fatalf("reviewScopeTitle(all) = %q, want 全部", got)
	}
	if got := reviewScopeTitle("session"); got != "会话" {
		t.Fatalf("reviewScopeTitle(session) = %q, want 会话", got)
	}
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)
	dp := getDiffPanelState(s)
	diffPanelMu.Lock()
	dp.scope = "uncommitted"
	diffPanelMu.Unlock()
	tt := ui.NewTester(func() { renderReviewScope(s, dp) }, 400, 60)
	for _, want := range []string{"全部", "本轮", "会话"} {
		if !hasText(tt, want) {
			t.Fatalf("renderReviewScope 缺少 %q, texts=%v", want, tt.Texts())
		}
	}
}

func TestReviewContentCacheBoundedAndInvalidated(t *testing.T) {
	fake := NewFakeClient()
	s := newChatState(fake)
	t.Cleanup(s.close)
	dp := getDiffPanelState(s)
	for i := 0; i < reviewDiffCacheLimit*3; i++ {
		key := reviewDiffKey{threadID: "t1", scope: "turn", head: fmt.Sprint(i), path: "a.go"}
		reviewContentFor(s, dp, key)
	}
	diffPanelMu.Lock()
	if len(dp.contents) > reviewDiffCacheLimit || len(dp.contentOrder) > reviewDiffCacheLimit {
		diffPanelMu.Unlock()
		t.Fatal("正文缓存未受上限约束")
	}
	diffPanelMu.Unlock()
	started, release := make(chan struct{}), make(chan struct{})
	client := reviewHookClient{Client: fake, get: func(ctx context.Context, tid, scope, turn, path string) (ReviewSnapshot, error) {
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			return ReviewSnapshot{}, ctx.Err()
		}
		return ReviewSnapshot{HeadRevision: "late", File: &ReviewFileContent{Path: path, NewText: "stale"}}, nil
	}}
	s.client = client
	key := reviewDiffKey{threadID: "t1", scope: "turn", head: "late", path: "late.go"}
	reviewContentFor(s, dp, key)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("正文请求没有启动")
	}
	diffPanelMu.Lock()
	dp.requestGen++
	diffPanelMu.Unlock()
	close(release)
	// 读取门闩完成后等待发布路径；任何已失效请求都不能成为可渲染正文。
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		diffPanelMu.Lock()
		content := dp.contents[key].content
		diffPanelMu.Unlock()
		if content != nil {
			t.Fatal("已失效的正文回包仍被接纳")
		}
		time.Sleep(time.Millisecond)
	}
}

func TestTimelineReviewOpensInspectorPath(t *testing.T) {
	fake := NewFakeClient()
	list, full := reviewFixture()
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "", list)
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "a.go", full)
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	m := Message{ID: "tool", Role: "tool", ToolName: "edit", ToolInput: `{"path":"a.go"}`, TurnID: "turn-1"}
	dp := getDiffPanelState(s)
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { renderTimelineReview(s, m) })
	}, 800, 600)
	waitFor(t, tt, func() bool { return len(dp.views) == 1 && hasText(tt, "在改动中打开") })
	clickText(t, tt, "在改动中打开")
	waitFor(t, tt, func() bool {
		diffPanelMu.Lock()
		defer diffPanelMu.Unlock()
		return !dp.loading && dp.selectedPath == "a.go"
	})
	if !inspectorPaneOpen(s, sidePaneGitID) {
		t.Fatal("未打开右栏 Git 标签")
	}
	for key, view := range dp.views {
		if key.head != "head" || view.state.New.String() != full.File.NewText {
			t.Fatal("时间线未使用固定版本全文")
		}
	}
}

// 不在 git 仓库时拿不到文件版本，改用工具入参显示改动，且不给打不开的「在改动中打开」。
func TestTimelineReviewFallsBackToToolInput(t *testing.T) {
	fake := NewFakeClient()
	fake.SetReviewSnapshot("t1", "turn", "turn-1", "", ReviewSnapshot{Unavailable: "not a git repository"})
	s := newChatState(fake)
	t.Cleanup(s.close)
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	m := Message{ID: "tool", Role: "tool", ToolName: "Edit", ToolInput: `{"file_path":"/tmp/a.md","old_string":"keep\nOLD-LINE","new_string":"keep\nNEW-LINE"}`, TurnID: "turn-1"}
	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() { renderTimelineReview(s, m) })
	}, 800, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "NEW-LINE") })
	if !hasText(tt, "OLD-LINE") || hasText(tt, "not a git repository") || hasText(tt, "在改动中打开") {
		t.Fatalf("应显示入参合成的改动: %q", tt.Texts())
	}
}

func TestReviewBodyShowsNotGitText(t *testing.T) {
	fake := NewFakeClient()
	fake.SetReviewSnapshot("t1", "turn", "", "", ReviewSnapshot{Unavailable: "not a git repository"})
	_, tt, _ := newReviewTester(t, fake)
	if !hasText(tt, diffNotGitTitle) || hasText(tt, "not a git repository") {
		t.Fatalf("非 Git 仓库应显示中文文案且隐藏原始错误: texts=%q", tt.Texts())
	}
}
