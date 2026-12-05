package mcodeui

import (
	"errors"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"mcode/internal/openartifact"
)

// artifactsPaneTestItems 返回三件作品：a3 最新且无 owner，a1 属于会话 t1，a2 属于别的会话。
func artifactsPaneTestItems() []openartifact.ArtifactSummary {
	now := time.Now()
	return []openartifact.ArtifactSummary{
		{ID: "a2", Title: "报告B", Type: "whiteboard", OwnerSession: "t2", UpdatedAt: now.Add(-time.Hour)},
		{ID: "a1", Title: "报告A", Type: "slides", OwnerSession: "t1", UpdatedAt: now.Add(-time.Minute)},
		{ID: "a3", Title: "报告C", Type: "data", UpdatedAt: now.Add(-time.Second)},
	}
}

func artifactsPaneTestState(t *testing.T, items []openartifact.ArtifactSummary) (*chatState, *fakeOpenArtifactClient) {
	t.Helper()
	setAppReduceMotion(t, true)
	client := newOpenArtifactComposerClient()
	client.enabled = true
	client.listItems = items
	s := newChatState(client)
	s.mu.Lock()
	s.threads = []Thread{{ID: "t1"}}
	s.selectedThreadID = "t1"
	s.mu.Unlock()
	t.Cleanup(s.close)
	return s, client
}

func artifactsPaneTester(s *chatState, width int) *ui.Tester {
	return ui.NewTester(func() {
		s.bindUIContext(ui.Current())
		renderArtifactsPane(s)
	}, float32(width), 600)
}

func TestArtifactsPaneGroupsSortedByUpdatedAt(t *testing.T) {
	s, _ := artifactsPaneTestState(t, artifactsPaneTestItems())
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") && hasText(tt, "报告B") && hasText(tt, "报告C") })

	if !hasText(tt, "本会话") || !hasText(tt, "全部") {
		t.Fatalf("应同时有「本会话」「全部」分组，Texts=%v", tt.Texts())
	}
	s.artifacts.mu.Lock()
	var ids []string
	for _, it := range s.artifacts.items {
		ids = append(ids, it.ID)
	}
	s.artifacts.mu.Unlock()
	if len(ids) != 3 || ids[0] != "a3" || ids[1] != "a1" || ids[2] != "a2" {
		t.Fatalf("应按 UpdatedAt 倒序 [a3 a1 a2]，got %v", ids)
	}
	session, others := artifactsGroups(artifactsFilter(artifactsPaneTestItems(), ""), "t1")
	if len(session) != 1 || session[0].ID != "a1" || len(others) != 2 {
		t.Fatalf("分组错误: session=%v others=%v", session, others)
	}
}

func TestArtifactsPaneHidesSessionGroupWhenEmpty(t *testing.T) {
	items := artifactsPaneTestItems()
	items[1].OwnerSession = ""
	s, _ := artifactsPaneTestState(t, items)
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") })
	if hasText(tt, "本会话") {
		t.Fatalf("本会话没有作品时不应显示该分组，Texts=%v", tt.Texts())
	}
}

func TestArtifactsPaneClickOpensArtifact(t *testing.T) {
	s, client := artifactsPaneTestState(t, artifactsPaneTestItems())
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告B") })
	if err := tt.Click("报告B"); err != nil {
		t.Fatalf("点击作品行失败: %v", err)
	}
	waitFor(t, tt, func() bool { return len(client.recordedOpenCalls()) == 1 })
	call := client.recordedOpenCalls()[0]
	if call.threadID != "t1" || call.artifactID != "a2" {
		t.Fatalf("OpenArtifactOpen 参数 = %+v, want threadID=t1 artifactID=a2", call)
	}
}

func TestArtifactsPaneSearchFilters(t *testing.T) {
	s, _ := artifactsPaneTestState(t, artifactsPaneTestItems())
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") })

	s.artifactsSetQuery("白板")
	waitFor(t, tt, func() bool { return hasText(tt, "报告B") && !hasText(tt, "报告A") && !hasText(tt, "报告C") })

	s.artifactsSetQuery("不存在的作品")
	waitFor(t, tt, func() bool { return hasText(tt, "没有匹配的作品") })
}

func TestArtifactsPaneEmptyState(t *testing.T) {
	s, _ := artifactsPaneTestState(t, nil)
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "还没有作品") })
}

func TestArtifactsPaneErrorThenRetry(t *testing.T) {
	s, client := artifactsPaneTestState(t, artifactsPaneTestItems())
	client.listErr = errors.New("daemon unavailable")
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "无法读取作品列表") })

	// 失败后不自动重试。
	for i := 0; i < 5; i++ {
		tt.Advance(time.Second)
		tt.Frame()
	}
	if n := client.listCalls.Load(); n != 1 {
		t.Fatalf("读取失败后不应自动重试，OpenArtifactList 被调用 %d 次", n)
	}

	client.mu.Lock()
	client.listErr = nil
	client.mu.Unlock()
	if err := tt.Click("重试"); err != nil {
		t.Fatalf("点击重试失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") })
}

func TestArtifactsPaneChangedRefetches(t *testing.T) {
	s, client := artifactsPaneTestState(t, artifactsPaneTestItems()[:1])
	window := &mygo.Window{}
	registerChatWindow(window, s)
	defer unregisterChatWindow(window)
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告B") })

	client.mu.Lock()
	client.listItems = artifactsPaneTestItems()
	client.mu.Unlock()
	NotifyOpenArtifactsChanged()
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") && hasText(tt, "报告C") })
	if n := client.listCalls.Load(); n != 2 {
		t.Fatalf("一次变化通知应只重拉一次，OpenArtifactList 被调用 %d 次", n)
	}
}

func TestArtifactsPaneNarrowHidesTypePill(t *testing.T) {
	s, _ := artifactsPaneTestState(t, artifactsPaneTestItems())
	tt := artifactsPaneTester(s, 480)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") && hasText(tt, "幻灯片") })
	tt.Resize(320, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") && !hasText(tt, "幻灯片") })
	tt.Resize(480, 600)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") && hasText(tt, "幻灯片") })
}

func TestArtifactsPaneIdleRequestsNoFrames(t *testing.T) {
	s, _ := artifactsPaneTestState(t, artifactsPaneTestItems())
	tt := artifactsPaneTester(s, 420)
	waitFor(t, tt, func() bool { return hasText(tt, "报告A") })
	for i := 0; i < 40; i++ {
		tt.Advance(100 * time.Millisecond)
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Fatal("列表静止后不应再请求下一帧")
	}
}

func TestArtifactsPaneOpenTabsFromURL(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:7000/a/abc":         "abc",
		"http://127.0.0.1:7000/a/abc/":        "abc",
		"http://127.0.0.1:7000/a/abc?x=1#top": "abc",
		"http://127.0.0.1:7000/":              "",
		"http://127.0.0.1:7000/abc":           "",
		"not a url %%":                        "",
	}
	for raw, want := range cases {
		if got := artifactIDFromURL(raw); got != want {
			t.Fatalf("artifactIDFromURL(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestInspectorTabsShowArtifactsOnlyWhenEnabled(t *testing.T) {
	s, client := artifactsPaneTestState(t, nil)
	ids := func() []string {
		var out []string
		for _, p := range visibleSidePanes(s) {
			out = append(out, p.id)
		}
		return out
	}
	want := []string{sidePaneFileID, sidePaneGitID, sidePaneArtifactsID, sidePanePreviewID}
	if got := ids(); len(got) != len(want) || got[2] != sidePaneArtifactsID {
		t.Fatalf("启用后页签应为 %v，got %v", want, got)
	}
	client.mu.Lock()
	client.enabled = false
	client.mu.Unlock()
	if got := ids(); len(got) != 3 {
		t.Fatalf("未启用时不应有「作品」页签，got %v", got)
	}
}

func TestInspectorTabsFallbackToFilesWhenDisabled(t *testing.T) {
	s, client := artifactsPaneTestState(t, nil)
	window := &mygo.Window{}
	registerChatWindow(window, s)
	defer unregisterChatWindow(window)
	if !inspectorSelect(s, sidePaneArtifactsID, false) || !inspectorPaneOpen(s, sidePaneArtifactsID) {
		t.Fatal("启用后应能选中「作品」页签")
	}
	client.mu.Lock()
	client.enabled = false
	client.mu.Unlock()
	inspectorFallbackHiddenPane(s, inspectorSession(s))
	if inspectorPaneOpen(s, sidePaneArtifactsID) || !inspectorPaneOpen(s, sidePaneFileID) {
		t.Fatal("关闭 OpenArtifact 后应回到「文件」页签")
	}
}

func TestArtifactsPaneMenuWithoutAccel(t *testing.T) {
	prevEnabled := openArtifactPaneEnabled.Load()
	t.Cleanup(func() { openArtifactPaneEnabled.Store(prevEnabled) })
	prevGOOS := appMenuGOOS
	appMenuGOOS = "darwin"
	t.Cleanup(func() { appMenuGOOS = prevGOOS })

	s, _ := artifactsPaneTestState(t, nil)
	window := &mygo.Window{}
	registerChatWindow(window, s)
	defer unregisterChatWindow(window)
	syncOpenArtifactPaneEnabled(s)

	items := BuildAppMenu().Items()
	viewMenu := items[3].Submenu
	requireMenuItem(t, viewMenu, "显示/隐藏作品", "")

	var artifactsItem *mygo.MenuItem
	for _, it := range viewMenu {
		if it.Label == "显示/隐藏作品" {
			artifactsItem = it
			break
		}
	}
	if artifactsItem == nil {
		t.Fatal("视图菜单缺少「显示/隐藏作品」")
	}
	inspectorClose(s)
	artifactsItem.Click(nil, nil)
	id, _, ok := s.popPendingAction()
	if !ok || id != "toggle-artifacts" {
		t.Fatalf("菜单动作 = (%q, %v), want (\"toggle-artifacts\", true)", id, ok)
	}
	p := sidePaneByAction(id)
	if p == nil {
		t.Fatalf("sidePaneByAction(%q) 返回 nil", id)
	}
	p.toggle(s)
	if !inspectorPaneOpen(s, sidePaneArtifactsID) {
		t.Fatal("点击菜单后应打开「作品」面板")
	}
}
