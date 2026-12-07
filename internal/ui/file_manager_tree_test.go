package mcodeui

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/git"
	"mcode/internal/testenv"
)

type treeListCall struct {
	threadID string
	dir      string
}

// treeListRecorder 记录目录请求，并可按目录拦住回包与替换下一次的目录内容。
type treeListRecorder struct {
	*FakeClient

	mu       sync.Mutex
	calls    []treeListCall
	gates    map[string]chan chan struct{}
	results  map[string][][]FileEntry
	truncate map[string]bool
}

func newTreeListRecorder(fake *FakeClient, tree map[string][]FileEntry) *treeListRecorder {
	r := &treeListRecorder{
		FakeClient: fake,
		gates:      make(map[string]chan chan struct{}),
		results:    make(map[string][][]FileEntry),
		truncate:   make(map[string]bool),
	}
	for dir, entries := range tree {
		r.results[dir] = [][]FileEntry{entries}
	}
	return r
}

func (f *treeListRecorder) FilesList(ctx context.Context, threadID, subpath string) (FileListing, error) {
	f.mu.Lock()
	index := 0
	for _, call := range f.calls {
		if call.dir == subpath {
			index++
		}
	}
	f.calls = append(f.calls, treeListCall{threadID: threadID, dir: subpath})
	var gate chan struct{}
	if ch := f.gates[subpath]; ch != nil {
		gate = make(chan struct{})
		ch <- gate
	}
	f.mu.Unlock()

	if gate != nil {
		<-gate
	}

	f.mu.Lock()
	sequences := f.results[subpath]
	var result []FileEntry
	if len(sequences) > 0 {
		if index >= len(sequences) {
			index = len(sequences) - 1
		}
		result = append([]FileEntry(nil), sequences[index]...)
	}
	truncated := f.truncate[subpath]
	f.mu.Unlock()
	return FileListing{Path: subpath, Entries: result, Truncated: truncated}, nil
}

func (f *treeListRecorder) callsFor(dir string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, call := range f.calls {
		if call.dir == dir {
			n++
		}
	}
	return n
}

func (f *treeListRecorder) totalCalls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *treeListRecorder) resetCalls() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

func (f *treeListRecorder) setResults(dir string, results ...[]FileEntry) {
	f.mu.Lock()
	f.results[dir] = results
	f.mu.Unlock()
}

func waitTreeGate(t *testing.T, ch chan chan struct{}) chan struct{} {
	t.Helper()
	select {
	case gate := <-ch:
		return gate
	case <-time.After(5 * time.Second):
		t.Fatal("目录请求未开始")
		return nil
	}
}

func treeTestBase() *FakeClient {
	fake := NewFakeClient()
	fake.SetThreadWorkDir("/tmp/mcode-file-tree-test")
	fake.SetFileTree(fileManagerTestTree())
	fake.SetFileContents(map[string]FileContent{
		"a.txt":    {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"sub/b.go": {Path: "sub/b.go", Kind: "text", Text: "world", TotalSize: 5},
	})
	return fake
}

func openFileTreeForTest(t *testing.T, client Client) (*chatState, *ui.Tester) {
	t.Helper()
	testenv.TempHome(t)
	s, root := buildRoot(client)
	tt := ui.NewTester(root, 1400, 800)
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		tid := s.selectedThreadID
		s.mu.Unlock()
		return tid != "" && hasText(tt, "测试会话1")
	})
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	waitFor(t, tt, func() bool { return isFileManagerOpen(s) })
	tt.Advance(DurSheet + 50*time.Millisecond)
	return s, tt
}

func treeFirstVisibleForTest(s *chatState) string {
	st := getFileManagerState(s)
	if st == nil {
		return ""
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.tree == nil {
		return ""
	}
	visible := fileTreeVisiblePathsLocked(st.tree)
	if len(visible) == 0 {
		return ""
	}
	el := st.tree.treeEl
	if st.tree.onlyChanged {
		el = st.tree.changedTreeEl
	}
	if el == nil {
		return ""
	}
	first, _ := el.Visible()
	if first < 0 || first >= len(visible) {
		return ""
	}
	return visible[first]
}

func treeOpenForTest(s *chatState) map[string]bool {
	st := getFileManagerState(s)
	result := make(map[string]bool)
	if st == nil {
		return result
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.tree == nil {
		return result
	}
	for _, path := range st.tree.open.PeekKeys() {
		result[path] = true
	}
	return result
}

func TestFileTreeLazyExpansion(t *testing.T) {
	fake := treeTestBase()
	client := newTreeListRecorder(fake, fileManagerTestTree())
	s, tt := openFileTreeForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	if got := client.callsFor("sub"); got != 0 {
		t.Fatalf("未展开时不应请求子目录，得到 %d 次", got)
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	if got := client.callsFor("sub"); got != 1 {
		t.Fatalf("展开子目录应请求一次，得到 %d 次", got)
	}

	// 收起再展开使用缓存，不再请求。
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("collapse sub failed: %v", err)
	}
	waitFor(t, tt, func() bool { return !hasText(tt, "b.go") })
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("expand sub again failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	if got := client.callsFor("sub"); got != 1 {
		t.Fatalf("重复展开不应重复请求，得到 %d 次", got)
	}
	_ = s
}

func TestFileTreeDropsStaleDirectoryResponse(t *testing.T) {
	fake := treeTestBase()
	client := newTreeListRecorder(fake, fileManagerTestTree())
	client.gates["sub"] = make(chan chan struct{}, 4)
	client.setResults("sub", []FileEntry{{Name: "old.go", Path: "sub/old.go"}}, []FileEntry{{Name: "new.go", Path: "sub/new.go"}})
	s, tt := openFileTreeForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	first := waitTreeGate(t, client.gates["sub"])
	threadID := fileManagerThreadID(s)
	fileTreeInvalidate(s, threadID, []string{"sub"})
	second := waitTreeGate(t, client.gates["sub"])
	close(first)
	close(second)

	waitFor(t, tt, func() bool { return hasText(tt, "new.go") })
	if hasText(tt, "old.go") {
		t.Fatal("旧代次的目录回包污染了缓存")
	}
	if got := client.callsFor("sub"); got != 2 {
		t.Fatalf("过期重载应请求两次，得到 %d 次", got)
	}
}

func TestFileTreeVisibleRowsBounded(t *testing.T) {
	const total = 10000
	entries := make([]FileEntry, 0, total)
	for i := 0; i < total; i++ {
		name := fmt.Sprintf("f%05d", i)
		entries = append(entries, FileEntry{Name: name, Path: name, Size: 1})
	}
	fake := treeTestBase()
	fake.SetFileTree(map[string][]FileEntry{"": entries})
	client := newTreeListRecorder(fake, map[string][]FileEntry{"": entries})
	s, tt := openFileTreeForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "f00000") })

	st := getFileManagerState(s)
	fileManagerMu.Lock()
	tree := ensureFileTreeLocked(st)
	rows := len(fileTreeVisiblePathsLocked(tree))
	fileManagerMu.Unlock()
	if rows != total {
		t.Fatalf("树应有 %d 行，得到 %d", total, rows)
	}

	client.resetCalls()
	tt.Frame()
	fileManagerMu.Lock()
	built := tree.rowBuilds
	fileManagerMu.Unlock()
	if built == 0 || built > 40 {
		t.Fatalf("一帧应只构建视口行，得到 %d 行", built)
	}
	if calls := client.totalCalls(); calls != 0 {
		t.Fatalf("滚动/渲染不应触发目录请求，得到 %d 次", calls)
	}
}

func TestFileTreeSearchRestoresPosition(t *testing.T) {
	entries := []FileEntry{{Name: "sub", Path: "sub", IsDir: true}}
	for i := 0; i < 80; i++ {
		name := fmt.Sprintf("f%05d", i)
		entries = append(entries, FileEntry{Name: name, Path: name, Size: 1})
	}
	fake := treeTestBase()
	fake.SetFileTree(map[string][]FileEntry{"": entries, "sub": {{Name: "b.go", Path: "sub/b.go"}}})
	fake.SetFiles([]FileMatch{{Name: "match.go", Path: "match.go"}})
	s, tt := openFileTreeForTest(t, newTreeListRecorder(fake, map[string][]FileEntry{"": entries, "sub": {{Name: "b.go", Path: "sub/b.go"}}}))
	waitFor(t, tt, func() bool { return hasText(tt, "f00000") })

	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })

	row, ok := tt.Find("f00000")
	if !ok {
		t.Fatal("找不到根目录首行")
	}
	tt.Scroll(ui.Point{X: row.X + Space2, Y: row.Y + row.H/2}, 0, 400)
	tt.Frame()
	before := treeFirstVisibleForTest(s)
	if before == "" || before == "f00000" {
		t.Fatalf("滚动后首行应变化，得到 %q", before)
	}
	s.fileTreeSelect(before, 0)
	openBefore := treeOpenForTest(s)

	if err := tt.Click("搜索文件"); err != nil {
		t.Fatal(err)
	}
	tt.Type("match")
	waitFor(t, tt, func() bool { return hasText(tt, "match.go") })
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatal(err)
	}
	state := getFileManagerState(s)
	waitFor(t, tt, func() bool {
		q := state.querySignal().Peek()
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		return q == "" && state.tree != nil && len(fileTreeVisiblePathsLocked(state.tree)) > 0
	})
	tt.Frame()

	if got := treeFirstVisibleForTest(s); got != before {
		t.Fatalf("清空搜索后滚动位置跳了：%q -> %q", before, got)
	}
	state = getFileManagerState(s)
	fileManagerMu.Lock()
	selected := ""
	for _, path := range state.tree.selection.PeekKeys() {
		selected = path
	}
	fileManagerMu.Unlock()
	if selected != before {
		t.Fatalf("清空搜索后选中项变化：%q -> %q", before, selected)
	}
	if got := treeOpenForTest(s); len(got) != len(openBefore) || !got["sub"] {
		t.Fatalf("清空搜索后展开状态变化：%v -> %v", openBefore, got)
	}
}

func TestFileTreeNarrowNavigation(t *testing.T) {
	fake := treeTestBase()
	fake.SetFileContents(map[string]FileContent{
		"a.txt":    {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"sub/b.go": {Path: "sub/b.go", Kind: "text", Text: "world", TotalSize: 5},
	})
	s, tt := openFileTreeForTest(t, fake)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	// 默认 480：树与内容二选一。
	if err := tt.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	waitForFileManagerText(t, tt, s, "a.txt", "hello")
	if _, ok := tt.Find("返回文件树"); !ok {
		t.Fatal("窄栏预览应提供返回文件树按钮")
	}
	if err := tt.Click("返回文件树"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	// 拉到 800：内容占满，用户主动展开导航后并排。
	session := inspectorSession(s)
	session.Width = 800
	publishInspectorTabs(s)
	tt.Advance(DurSheet + 50*time.Millisecond)
	if err := tt.Click("a.txt"); err != nil {
		t.Fatal(err)
	}
	waitForFileManagerText(t, tt, s, "a.txt", "hello")
	if err := tt.Click("展开文件导航"); err != nil {
		t.Fatalf("click expand nav failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })
	if _, ok := tt.Find("收起文件导航"); !ok {
		t.Fatal("宽栏展开导航后应显示收起按钮")
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })

	openTestFileManagerFile(t, s, "a.txt", true)
	openTestFileManagerFile(t, s, "sub/b.go", true)
	s.activateFileManagerTab("sub/b.go")
	s.splitFileManager()
	_, active, anchor, side, _, _ := fileManagerTabsForTest(s)
	if active != "sub/b.go" || anchor != "sub/b.go" || side != "a.txt" {
		t.Fatalf("拆分状态不符：active=%q anchor=%q side=%q", active, anchor, side)
	}

	// 缩窄后只显示活动文件，但活动文件与拆分偏好都保留。
	session.Width = 500
	publishInspectorTabs(s)
	tt.Advance(DurSheet + 50*time.Millisecond)
	_, active, anchor, side, _, _ = fileManagerTabsForTest(s)
	if active != "sub/b.go" || anchor != "sub/b.go" || side != "a.txt" {
		t.Fatalf("缩窄后丢失活动文件或拆分偏好：active=%q anchor=%q side=%q", active, anchor, side)
	}
	if _, ok := tt.Find("返回文件树"); !ok {
		t.Fatal("缩窄后内容视图应提供返回按钮")
	}

	// 再拉宽，导航展开偏好仍然保留，树与内容重新并排。
	session.Width = 800
	publishInspectorTabs(s)
	tt.Advance(DurSheet + 50*time.Millisecond)
	if _, ok := tt.Find("收起文件导航"); !ok {
		t.Fatal("重新拉宽后导航展开偏好丢失")
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })
	_, active, anchor, side, _, _ = fileManagerTabsForTest(s)
	if active != "sub/b.go" || anchor != "sub/b.go" || side != "a.txt" {
		t.Fatalf("拉宽后丢失活动文件或拆分偏好：active=%q anchor=%q side=%q", active, anchor, side)
	}
}

func TestFileTreeInvalidatePreservesState(t *testing.T) {
	entries := []FileEntry{{Name: "sub", Path: "sub", IsDir: true}}
	for i := 0; i < 60; i++ {
		name := fmt.Sprintf("f%05d", i)
		entries = append(entries, FileEntry{Name: name, Path: name, Size: 1})
	}
	fake := treeTestBase()
	sub := []FileEntry{{Name: "b.go", Path: "sub/b.go"}}
	client := newTreeListRecorder(fake, map[string][]FileEntry{"": entries, "sub": sub})
	s, tt := openFileTreeForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "f00000") })

	if err := tt.Click("sub"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	row, ok := tt.Find("f00000")
	if !ok {
		t.Fatal("找不到根目录首行")
	}
	tt.Scroll(ui.Point{X: row.X + Space2, Y: row.Y + row.H/2}, 0, 300)
	tt.Frame()
	first := treeFirstVisibleForTest(s)
	s.fileTreeSelect(first, 0)
	openBefore := treeOpenForTest(s)

	next := append([]FileEntry(nil), entries...)
	next = append(next, FileEntry{Name: "zz-extra.txt", Path: "zz-extra.txt", Size: 1})
	client.setResults("", next)
	threadID := fileManagerThreadID(s)
	fileTreeInvalidate(s, threadID, nil)
	st := getFileManagerState(s)
	waitFor(t, tt, func() bool {
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		return len(ensureFileTreeLocked(st).children[""]) == len(next)
	})
	tt.Frame()

	if got := treeFirstVisibleForTest(s); got != first {
		t.Fatalf("刷新后滚动位置跳了：%q -> %q", first, got)
	}
	fileManagerMu.Lock()
	selected := ""
	for _, path := range st.tree.selection.PeekKeys() {
		selected = path
	}
	fileManagerMu.Unlock()
	if selected != first {
		t.Fatalf("刷新后选中项变化：%q -> %q", first, selected)
	}
	if got := treeOpenForTest(s); !got["sub"] || len(got) != len(openBefore) {
		t.Fatalf("刷新后展开状态变化：%v -> %v", openBefore, got)
	}
}

func TestFileManagerCloseLastTabReturnsToTree(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	openTestFileManagerFile(t, s, "a.txt", true)
	waitForFileManagerText(t, tt, s, "a.txt", "hello")
	s.closeFileManagerTab("a.txt")

	if !isFileManagerOpen(s) {
		t.Fatal("关闭最后一个标签后右栏不应收起")
	}
	paths, _, _, _, _, showList := fileManagerTabsForTest(s)
	if len(paths) != 0 || !showList {
		t.Fatalf("关闭最后一个标签后应回到文件树：paths=%v showList=%v", paths, showList)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })
}

func TestFileManagerTreeRowCompact(t *testing.T) {
	entries := []FileEntry{
		{Name: "a.txt", Path: "a.txt", Size: 5},
		{Name: "secret.env", Path: "secret.env", Size: 12, Protected: true},
		{Name: "link.txt", Path: "link.txt", Size: 2048, IsSymlink: true},
	}
	fake := treeTestBase()
	fake.SetFileTree(map[string][]FileEntry{"": entries})
	_, tt := openFileTreeForTest(t, newTreeListRecorder(fake, map[string][]FileEntry{"": entries}))
	waitFor(t, tt, func() bool {
		return hasText(tt, "a.txt") && hasText(tt, "secret.env") && hasText(tt, "link.txt")
	})

	if _, ok := tt.Find("引用到输入框"); ok || hasText(tt, "@引用") {
		t.Fatal("紧凑树行不应包含「引用到输入框」或「@引用」按钮")
	}
	if !hasText(tt, formatFileSize(5)) {
		t.Fatalf("普通文件 a.txt 应显示大小 %q", formatFileSize(5))
	}
	if hasText(tt, formatFileSize(2048)) {
		t.Fatalf("符号链接 link.txt 不应显示大小 %q", formatFileSize(2048))
	}
	if hasText(tt, "链接") {
		t.Fatal("紧凑树行不应显示「链接」文字")
	}
	if hasText(tt, "受保护") {
		t.Fatal("紧凑树行不应显示「受保护」文字")
	}
	if _, ok := tt.Find("更多操作"); ok {
		t.Fatal("悬停前不应找到「更多操作」按钮")
	}

	row, ok := tt.Find("a.txt")
	if !ok {
		t.Fatal("找不到文件行 a.txt")
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	if _, ok := tt.Find("更多操作"); !ok {
		t.Fatal("悬停后应能找到「更多操作」按钮")
	}
}

func TestFileTreeLoadingIndicatorStops(t *testing.T) {
	fake := treeTestBase()
	client := newTreeListRecorder(fake, fileManagerTestTree())
	client.gates["sub"] = make(chan chan struct{}, 1)
	_, tt := openFileTreeForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	gate := waitTreeGate(t, client.gates["sub"])
	tt.Frame()
	if _, ok := tt.Find("加载中"); !ok {
		t.Fatal("目录加载中应在箭头位置显示加载指示")
	}

	close(gate)
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	tt.Advance(DurSlow + 100*time.Millisecond)
	tt.Frame()
	if _, ok := tt.Find("加载中"); ok {
		t.Fatal("目录加载完成后加载指示应消失")
	}
	if tt.FrameRequested() {
		t.Fatal("目录加载完成后不应继续请求下一帧")
	}
}

func treeSelectionSnapshotForTest(s *chatState) map[string]bool {
	st := getFileManagerState(s)
	result := make(map[string]bool)
	if st == nil {
		return result
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.tree == nil {
		return result
	}
	for _, path := range st.tree.selection.PeekKeys() {
		result[path] = true
	}
	return result
}

func TestFileTreeModifierClickSelectsWithoutOpening(t *testing.T) {
	tree := map[string][]FileEntry{
		"": {
			{Name: "a.txt", Path: "a.txt", Size: 5},
			{Name: "b.txt", Path: "b.txt", Size: 5},
			{Name: "c.txt", Path: "c.txt", Size: 5},
			{Name: "sub", Path: "sub", IsDir: true},
		},
		"sub": {
			{Name: "d.go", Path: "sub/d.go", Size: 5},
		},
	}
	fake := treeTestBase()
	fake.SetFileTree(tree)
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "alpha", TotalSize: 5},
		"b.txt": {Path: "b.txt", Kind: "text", Text: "beta", TotalSize: 4},
		"c.txt": {Path: "c.txt", Kind: "text", Text: "gamma", TotalSize: 5},
	})
	s, tt := openFileTreeForTest(t, newTreeListRecorder(fake, tree))
	waitFor(t, tt, func() bool {
		return hasText(tt, "a.txt") && hasText(tt, "b.txt") && hasText(tt, "c.txt") && hasText(tt, "sub")
	})

	inspectorSession(s).Width = 800
	publishInspectorTabs(s)
	s.invalidate()
	tt.Advance(DurSheet + 50*time.Millisecond)

	// (a) 普通点击文件 A：打开 A，选区只有 A。
	if err := tt.Click("a.txt"); err != nil {
		t.Fatalf("click a.txt failed: %v", err)
	}
	waitForFileManagerText(t, tt, s, "a.txt", "alpha")
	tt.Advance(motionUnfold + time.Second)

	sel := treeSelectionSnapshotForTest(s)
	if len(sel) != 1 || !sel["a.txt"] {
		t.Fatalf("点击 a.txt 后选区应只有 a.txt，得到 %v", sel)
	}
	paths, active, _, _, _, _ := fileManagerTabsForTest(s)
	if len(paths) != 1 || paths[0] != "a.txt" || active != "a.txt" {
		t.Fatalf("点击 a.txt 后应只打开 a.txt：paths=%v active=%q", paths, active)
	}

	if err := tt.Click("展开文件导航"); err != nil {
		t.Fatalf("click expand nav failed: %v", err)
	}
	tt.Advance(DurBase + time.Second)
	waitFor(t, tt, func() bool { return hasText(tt, "b.txt") && hasText(tt, "c.txt") && hasText(tt, "sub") })

	// (b) Cmd 点击文件 B：选区变为 A、B，不打开 B。
	tt.HoldModifiers(ui.Cmd)
	err := tt.Click("b.txt")
	tt.HoldModifiers(0)
	if err != nil {
		t.Fatalf("cmd click b.txt failed: %v", err)
	}
	tt.Frame()
	sel = treeSelectionSnapshotForTest(s)
	if len(sel) != 2 || !sel["a.txt"] || !sel["b.txt"] {
		t.Fatalf("Cmd 点击 b.txt 后选区应为 a.txt 与 b.txt，得到 %v", sel)
	}
	paths, active, _, _, _, _ = fileManagerTabsForTest(s)
	if len(paths) != 1 || paths[0] != "a.txt" || active != "a.txt" {
		t.Fatalf("Cmd 点击 b.txt 不应打开新标签：paths=%v active=%q", paths, active)
	}

	// (c) Shift 点击文件 C：选区变为该区间，不打开 C。
	tt.HoldModifiers(ui.Shift)
	err = tt.Click("c.txt")
	tt.HoldModifiers(0)
	if err != nil {
		t.Fatalf("shift click c.txt failed: %v", err)
	}
	tt.Frame()
	sel = treeSelectionSnapshotForTest(s)
	if len(sel) != 2 || !sel["b.txt"] || !sel["c.txt"] {
		t.Fatalf("Shift 点击 c.txt 后选区应为 b.txt 与 c.txt，得到 %v", sel)
	}
	paths, active, _, _, _, _ = fileManagerTabsForTest(s)
	if len(paths) != 1 || paths[0] != "a.txt" || active != "a.txt" {
		t.Fatalf("Shift 点击 c.txt 不应打开新标签：paths=%v active=%q", paths, active)
	}

	// (d) Cmd 点击目录：展开状态不变。
	openBefore := treeOpenForTest(s)
	tt.HoldModifiers(ui.Cmd)
	err = tt.Click("sub")
	tt.HoldModifiers(0)
	if err != nil {
		t.Fatalf("cmd click sub failed: %v", err)
	}
	tt.Frame()
	openAfter := treeOpenForTest(s)
	if len(openAfter) != len(openBefore) || openAfter["sub"] {
		t.Fatalf("Cmd 点击目录不应改变展开状态：before=%v after=%v", openBefore, openAfter)
	}
	if hasText(tt, "d.go") {
		t.Fatal("Cmd 点击未展开目录不应显示子项 d.go")
	}
}

func TestQuietChosenRowColor(t *testing.T) {
	resetRuntimeTheme(t)
	testenv.TempHome(t)
	client := newTreeListRecorder(treeTestBase(), fileManagerTestTree())
	var wantColor, wantText, wantAccent style.Color
	s, root := buildRoot(client)
	t.Cleanup(s.close)
	tt := ui.NewTester(func() {
		root()
		wantColor, wantText, wantAccent = ui.Untrack(ThemeSelected), ui.Untrack(ThemePrimaryText), ui.Untrack(ThemeAccent)
	}, 1400, 800)
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		tid := s.selectedThreadID
		s.mu.Unlock()
		return tid != "" && hasText(tt, "测试会话1")
	})
	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	waitFor(t, tt, func() bool { return isFileManagerOpen(s) })
	tt.Advance(DurSheet + 50*time.Millisecond)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	if wantColor == (style.Color{}) || wantText == (style.Color{}) {
		t.Fatalf("主题选中色或主文字色为零值: bg=%v text=%v", wantColor, wantText)
	}
	s.fileTreeSelect("sub", 0)
	tt.Advance(DurBase + 50*time.Millisecond)
	subRect, ok := tt.Find("sub")
	if !ok {
		t.Fatal("找不到目录行 sub")
	}
	treePx := tt.Image().RGBAAt(int(subRect.X+subRect.W-2), int(subRect.Y+subRect.H/2))
	if colorNear([3]int{int(treePx.R), int(treePx.G), int(treePx.B)}, [3]int{int(wantAccent.R), int(wantAccent.G), int(wantAccent.B)}, 24) {
		t.Fatalf("文件树选中行底色不应使用强调色: got=%v accent=%v", treePx, wantAccent)
	}

	gs, gps, gh, gclient := gitHistoryTestState(t)
	gclient.log = []git.LogCommit{{SHA: "abcdef012345", Subject: "测试提交", AuthorTime: time.Now()}}
	var gitWantColor, gitWantText, gitWindowBg, gitAccent style.Color
	gtt := ui.NewTester(func() {
		renderGitPaneHistory(gs, gps.threadID, gps)
		gitWantColor, gitWantText, gitWindowBg, gitAccent = ui.Untrack(ThemeSelected), ui.Untrack(ThemePrimaryText), ui.Untrack(ThemeWindowBg), ui.Untrack(ThemeAccent)
	}, 500, 320)
	gitHistoryWaitLoaded(t, gh)
	gtt.Frame()
	if gitWantColor == (style.Color{}) || gitWantText == (style.Color{}) {
		t.Fatalf("Git 历史主题选中色或主文字色为零值: bg=%v text=%v", gitWantColor, gitWantText)
	}
	if err := gtt.Click("测试提交"); err != nil {
		t.Fatalf("点击 Git 提交行失败: %v", err)
	}
	gtt.Advance(DurBase + 50*time.Millisecond)
	rowRect, ok := gtt.Find("测试提交")
	if !ok {
		t.Fatal("找不到 Git 提交行")
	}
	gitPx := gtt.Image().RGBAAt(int(rowRect.X+rowRect.W-2), int(rowRect.Y+rowRect.H/2))
	wantGitBg := buttonOverlay(gitWindowBg, gitWantColor)
	if !colorNear([3]int{int(gitPx.R), int(gitPx.G), int(gitPx.B)}, [3]int{int(wantGitBg.R), int(wantGitBg.G), int(wantGitBg.B)}, 8) {
		t.Fatalf("Git 历史选中行底色 = %v, want %v (not accent %v)", gitPx, wantGitBg, gitAccent)
	}
}

func TestFileTreeActivateOpensPinnedTab(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	s.fileTreeSelect("a.txt", 0)
	threadID := fileManagerThreadID(s)
	if !fileTreeOpenSelected(s, threadID) {
		t.Fatal("fileTreeOpenSelected 返回 false，预期打开选中文件")
	}

	st := getFileManagerState(s)
	fileManagerMu.Lock()
	tab := st.findTabLocked("a.txt")
	ok := tab != nil
	temporary := ok && tab.temporary
	fileManagerMu.Unlock()
	if !ok || temporary {
		t.Fatalf("激活打开的 tab 应固定，得到 ok=%v temporary=%v", ok, temporary)
	}
}

func TestFileTreeEnterTogglesDirectory(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	s.fileTreeSelect("sub", 0)
	threadID := fileManagerThreadID(s)
	if !fileTreeOpenSelected(s, threadID) {
		t.Fatal("fileTreeOpenSelected 返回 false，预期展开选中目录")
	}
	if open := treeOpenForTest(s); !open["sub"] {
		t.Fatalf("Enter 首次激活后目录 sub 应展开，得到 %v", open)
	}

	if !fileTreeOpenSelected(s, threadID) {
		t.Fatal("fileTreeOpenSelected 返回 false，预期收起选中目录")
	}
	if open := treeOpenForTest(s); open["sub"] {
		t.Fatalf("Enter 再次激活后目录 sub 应收起，得到 %v", open)
	}
}

func TestFileTreeDoubleClickDirectoryEndsExpanded(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })

	subRect := mustFindRect(t, tt, "sub")
	p := ui.Point{X: subRect.X + 10, Y: subRect.Y + subRect.H/2}
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.Advance(50 * time.Millisecond)
	tt.PressButton(p, 0, 2)
	tt.ReleaseButton(p, 0)
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()

	waitFor(t, tt, func() bool { return treeOpenForTest(s)["sub"] && hasText(tt, "b.go") })
}

func TestFileTreeDoubleClickFileOpensPinned(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	inspectorSession(s).Width = 800
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	st.treeNavOpen = true
	fileManagerMu.Unlock()
	publishInspectorTabs(s)
	fileManagerTabsChanged(s)
	tt.Advance(DurSheet + 50*time.Millisecond)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	aRect := mustFindRect(t, tt, "a.txt")
	p := ui.Point{X: aRect.X + 10, Y: aRect.Y + aRect.H/2}
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.Advance(50 * time.Millisecond)
	tt.PressButton(p, 0, 2)
	tt.ReleaseButton(p, 0)
	tt.Advance(DurBase + 50*time.Millisecond)
	tt.Frame()

	waitFor(t, tt, func() bool {
		fileManagerMu.Lock()
		defer fileManagerMu.Unlock()
		tab := st.findTabLocked("a.txt")
		return tab != nil && !tab.temporary
	})
}

func TestFileTreeFirstClickKeepsTreeInstance(t *testing.T) {
	setAppReduceMotion(t, false)
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	inspectorSession(s).Width = 800
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	st.treeNavOpen = true
	fileManagerMu.Unlock()
	publishInspectorTabs(s)
	fileManagerTabsChanged(s)
	tt.Advance(DurSheet + 50*time.Millisecond)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	fileManagerMu.Lock()
	treeBefore := st.tree.treeEl
	fileManagerMu.Unlock()

	aRect := mustFindRect(t, tt, "a.txt")
	p := ui.Point{X: aRect.X + 10, Y: aRect.Y + aRect.H/2}
	tt.PressButton(p, 0, 1)
	tt.ReleaseButton(p, 0)
	tt.Frame()

	fileManagerMu.Lock()
	tab := st.findTabLocked("a.txt")
	treeAfter := st.tree.treeEl
	fileManagerMu.Unlock()
	if tab == nil || !tab.temporary {
		t.Fatalf("首次单击后应打开临时标签，得到 %+v", tab)
	}
	if treeAfter == nil || treeAfter != treeBefore {
		t.Fatalf("首次打开标签后导航树元素不应重建：before=%p after=%p", treeBefore, treeAfter)
	}
	navW := mustFindRect(t, tt, "文件导航").W
	if navW < fileTreeNavWidth-1 || navW > fileTreeNavWidth+1 {
		t.Fatalf("首次打开标签首帧导航栏应保持目标宽度 %v（无折叠入场），得到 %v", fileTreeNavWidth, navW)
	}
}
