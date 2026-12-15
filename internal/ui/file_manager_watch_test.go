package mcodeui

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// watchTestClient 在 FakeClient 上补工作区代次与可控的 Git 改动列表。
type watchTestClient struct {
	*FakeClient

	mu         sync.Mutex
	generation map[string]uint64
	genCalls   map[string]int
	changed    []GitChangedFile
	genErr     error

	// block 与 entered 用于模拟在途检查；ctxDone 在请求因取消返回时关闭。
	block   chan struct{}
	entered chan struct{}
	ctxDone chan struct{}
}

func newWatchTestClient(fake *FakeClient) *watchTestClient {
	return &watchTestClient{
		FakeClient: fake,
		generation: make(map[string]uint64),
		genCalls:   make(map[string]int),
		entered:    make(chan struct{}, 8),
		ctxDone:    make(chan struct{}),
	}
}

func (f *watchTestClient) WorkspaceGeneration(ctx context.Context, threadID string) (uint64, error) {
	f.mu.Lock()
	gen := f.generation[threadID]
	if gen == 0 {
		gen = 1
	}
	f.genCalls[threadID]++
	block, entered := f.block, f.entered
	f.mu.Unlock()
	if entered != nil {
		select {
		case entered <- struct{}{}:
		default:
		}
	}
	if block != nil {
		select {
		case <-block:
		case <-ctx.Done():
			f.mu.Lock()
			select {
			case <-f.ctxDone:
			default:
				close(f.ctxDone)
			}
			f.mu.Unlock()
			return 0, ctx.Err()
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.genErr != nil {
		return 0, f.genErr
	}
	return gen, nil
}

func (f *watchTestClient) GitChangedFiles(ctx context.Context, threadID string) ([]GitChangedFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]GitChangedFile(nil), f.changed...), nil
}

func (f *watchTestClient) setGeneration(threadID string, generation uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.generation[threadID] = generation
}

func (f *watchTestClient) generationCalls(threadID string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.genCalls[threadID]
}

func (f *watchTestClient) setChanged(files []GitChangedFile) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.changed = append([]GitChangedFile(nil), files...)
}

func (f *watchTestClient) startBlocking() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.block = make(chan struct{})
}

func (f *watchTestClient) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-f.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("WorkspaceGeneration 未开始")
	}
}

func (f *watchTestClient) resetStarted() {
	for {
		select {
		case <-f.entered:
		default:
			return
		}
	}
}

func (f *watchTestClient) waitCanceled(t *testing.T) {
	t.Helper()
	select {
	case <-f.ctxDone:
	case <-time.After(5 * time.Second):
		t.Fatal("在途 WorkspaceGeneration 未被取消")
	}
}

func openFileTreeWatchForTest(t *testing.T, client Client) (*chatState, *ui.Tester) {
	t.Helper()
	s, tt := openFileTreeForTest(t, client)
	t.Cleanup(func() {
		st := getFileManagerState(s)
		fileTreeWatchDispose(st)
		fileManagerMu.Lock()
		delete(fileManagerStates, s)
		fileManagerMu.Unlock()
	})
	return s, tt
}

func fileWatchStateForTest(t *testing.T, st *fileManagerState) *fileTreeWatchState {
	t.Helper()
	fileTreeWatchMu.Lock()
	defer fileTreeWatchMu.Unlock()
	w := fileTreeWatches[st]
	if w == nil {
		t.Fatal("文件面板缺少监听状态")
	}
	return w
}

func treeSelectionForTest(s *chatState, path string) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	return st.tree != nil && st.tree.selection.PeekHas(path)
}

func treeOpenDirForTest(s *chatState, dir string) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	return st.tree != nil && st.tree.open.PeekHas(dir)
}

func treeHasChildForTest(s *chatState, dir, child string) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	if st.tree == nil {
		return false
	}
	for _, path := range st.tree.children[dir] {
		if path == child {
			return true
		}
	}
	return false
}

// 监听刷新目录与内容时保留树的选中项与展开状态，连续保存不重建整棵树。
func TestFileTreeWatcherRefreshPreservesSelection(t *testing.T) {
	client := newWatchTestClient(treeTestBase())
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	tt.Advance(motionUnfold + time.Second)
	if err := tt.Click("b.go"); err != nil {
		t.Fatalf("click b.go failed: %v", err)
	}
	waitForFileManagerText(t, tt, s, "sub/b.go", "world")

	nextTree := fileManagerTestTree()
	nextTree["sub"] = append(nextTree["sub"], FileEntry{Name: "c.go", Path: "sub/c.go", Size: 10})
	client.SetFileTree(nextTree)
	client.SetFileContents(map[string]FileContent{
		"a.txt":    {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"sub/b.go": {Path: "sub/b.go", Kind: "text", Text: "world2", TotalSize: 6},
		"sub/c.go": {Path: "sub/c.go", Kind: "text", Text: "new", TotalSize: 3},
	})
	client.setGeneration("t1", 2)

	waitFor(t, tt, func() bool { return treeHasChildForTest(s, "sub", "sub/c.go") })
	waitForFileManagerText(t, tt, s, "sub/b.go", "world2")
	if !treeSelectionForTest(s, "sub/b.go") {
		t.Fatal("刷新后选中项丢失")
	}
	if !treeOpenDirForTest(s, "sub") {
		t.Fatal("刷新后展开状态丢失")
	}
	_, _, active := fileManagerSnapshot(s)
	if active != "sub/b.go" {
		t.Fatalf("刷新不应切换活动标签，得到 %q", active)
	}
}

// 右栏隐藏后不再发起检查，重新显示时立即补检。
func TestFileTreeWatcherStopsWhenHidden(t *testing.T) {
	client := newWatchTestClient(treeTestBase())
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })
	waitFor(t, tt, func() bool { return client.generationCalls("t1") >= 1 })

	st := getFileManagerState(s)
	w := fileWatchStateForTest(t, st)
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return !w.inFlight
	})

	inspectorClose(s)
	tt.Frame()
	w.mu.Lock()
	stillVisible := w.visible
	hasTimer := w.timer != nil
	hasCancel := w.cancel != nil
	inFlight := w.inFlight
	w.mu.Unlock()
	if stillVisible || hasTimer || hasCancel || inFlight {
		t.Fatalf("隐藏后监听未停止：visible=%v timer=%v cancel=%v inFlight=%v",
			stillVisible, hasTimer, hasCancel, inFlight)
	}

	hiddenCalls := client.generationCalls("t1")
	// 回拨上次检查时间，确保若隐藏后仍在轮询，下一帧就会立即触发而非等满 1s。
	w.mu.Lock()
	w.lastCheck = time.Now().Add(-2 * fileTreeWatchInterval)
	w.mu.Unlock()
	for i := 0; i < 5; i++ {
		tt.Frame()
		time.Sleep(10 * time.Millisecond)
	}
	if got := client.generationCalls("t1"); got != hiddenCalls {
		t.Fatalf("隐藏后仍在检查：%d -> %d", hiddenCalls, got)
	}

	// 置回当前时间，验证重新显示会清空上次检查时间并立即补检，而非受间隔节流。
	w.mu.Lock()
	w.lastCheck = time.Now()
	w.mu.Unlock()
	inspectorSelect(s, sidePaneFileID, false)
	waitFor(t, tt, func() bool { return client.generationCalls("t1") > hiddenCalls })
}

// 只看改动保留必要父目录，数据变化时默认全部展开。
func TestFileTreeOnlyChangedKeepsParents(t *testing.T) {
	client := newWatchTestClient(treeTestBase())
	client.setChanged([]GitChangedFile{
		{Path: "a.txt", Status: "M"},
		{Path: "sub/b.go", Status: "A"},
		{Path: "sub/deep/c.go", Status: "?"},
	})
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("只看改动"); err != nil {
		t.Fatalf("click only changed failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "c.go") })
	for _, want := range []string{"sub", "deep", "b.go", "c.go"} {
		if !hasText(tt, want) {
			t.Fatalf("只看改动缺少 %q，当前文本：%q", want, tt.Texts())
		}
	}

	st := getFileManagerState(s)
	fileManagerMu.Lock()
	roots, children, _ := fileTreeChangedRowsLocked(st.tree)
	openSub := st.tree.changedOpen.PeekHas("sub")
	openDeep := st.tree.changedOpen.PeekHas("sub/deep")
	fileManagerMu.Unlock()
	if len(roots) != 2 || roots[0] != "sub" || roots[1] != "a.txt" {
		t.Fatalf("只看改动根条目 = %v", roots)
	}
	if got := children["sub"]; len(got) != 2 || got[0] != "sub/deep" || got[1] != "sub/b.go" {
		t.Fatalf("sub 子项 = %v", got)
	}
	if !openSub || !openDeep {
		t.Fatalf("只看改动应默认展开父目录，sub=%v deep=%v", openSub, openDeep)
	}

	if err := tt.Click("只看改动"); err != nil {
		t.Fatalf("toggle off failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "secret.env") })
}

// 重命名同时保留来源路径，删除文件渲染为不可打开的灰色占位行。
func TestFileTreeRenameAndDeleteStatus(t *testing.T) {
	if got := fileTreeStatusLabel("R"); got != "已重命名" {
		t.Fatalf("R 状态名称 = %q", got)
	}
	if got := fileTreeAccessibilityLabel(GitChangedFile{Path: "new.txt", OrigPath: "old.txt", Status: "R"}); got != "已重命名，原路径 old.txt" {
		t.Fatalf("重命名无障碍名称 = %q", got)
	}
	if got := fileTreeStatusLabel("D"); got != "已删除" {
		t.Fatalf("D 状态名称 = %q", got)
	}

	client := newWatchTestClient(treeTestBase())
	client.setChanged([]GitChangedFile{
		{Path: "a.txt", Status: "M"},
		{Path: "added.md", Status: "A"},
		{Path: "gone.txt", Status: "D"},
		{Path: "renamed.txt", OrigPath: "old.txt", Status: "R"},
		{Path: "tmp.log", Status: "?"},
	})
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("只看改动"); err != nil {
		t.Fatalf("click only changed failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "gone.txt") })
	if err := tt.Click("gone.txt"); err != nil {
		t.Fatalf("click deleted file failed: %v", err)
	}
	tt.Frame()
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	snap := fileManagerSnapshotLocked(st)
	deletedTab := st.findTabLocked("gone.txt")
	fileManagerMu.Unlock()
	if snap.active == "gone.txt" || deletedTab != nil {
		t.Fatal("已删除文件不应能打开")
	}
}

// 会话释放后监听状态被移除，在途请求被取消，计时器清零。
func TestFileTreeWatcherDisposeCancels(t *testing.T) {
	client := newWatchTestClient(treeTestBase())
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })
	waitFor(t, tt, func() bool { return client.generationCalls("t1") >= 1 })

	st := getFileManagerState(s)
	w := fileWatchStateForTest(t, st)
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return !w.inFlight && w.timer != nil
	})
	w.mu.Lock()
	w.stopTimerLocked()
	w.mu.Unlock()
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return !w.inFlight
	})

	client.startBlocking()
	client.setGeneration("t1", 2)
	client.resetStarted()
	w.mu.Lock()
	w.stopTimerLocked()
	w.lastCheck = time.Time{}
	w.mu.Unlock()
	fileTreeWatchTick(s, st, "t1")
	tt.Frame()
	client.waitStarted(t)

	inspectorDisposeSession(s, inspectorSession(s))
	client.waitCanceled(t)

	fileTreeWatchMu.Lock()
	_, exists := fileTreeWatches[st]
	fileTreeWatchMu.Unlock()
	if exists {
		t.Fatal("会话释放后监听状态仍留在表里")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.disposed || w.visible || w.timer != nil || w.cancel != nil || w.inFlight {
		t.Fatalf("释放后监听状态未清理：disposed=%v visible=%v timer=%v cancel=%v inFlight=%v",
			w.disposed, w.visible, w.timer != nil, w.cancel != nil, w.inFlight)
	}
}

// 文件夹内日志或无关文件持续更新时，页签行、头部操作区、元信息栏与内容区都不整块重建，
// 且页签入场动画不再每秒重播。
func TestFileTreeWatcherLogUpdatesDoNotRebuildTabOrMetaBar(t *testing.T) {
	setAppReduceMotion(t, false)
	modTime := time.Now()
	tree := fileManagerTestTree()
	tree[""] = append(tree[""],
		FileEntry{Name: "blutter.log", Path: "blutter.log", Size: 10, ModTime: modTime},
		FileEntry{Name: "other.log", Path: "other.log", Size: 5, ModTime: modTime},
	)
	base := treeTestBase()
	base.SetFileTree(tree)
	base.SetFileContents(map[string]FileContent{
		"a.txt":       {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"blutter.log": {Path: "blutter.log", Kind: "text", Text: "line 1\nlog", TotalSize: 10},
		"other.log":   {Path: "other.log", Kind: "text", Text: "other", TotalSize: 5},
	})
	client := newWatchTestClient(base)
	s, tt := openFileTreeWatchForTest(t, client)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "blutter.log") })

	openTestFileManagerFile(t, s, "a.txt", true)
	waitForFileManagerText(t, tt, s, "a.txt", "hello")
	openTestFileManagerFile(t, s, "blutter.log", false)
	waitForFileManagerText(t, tt, s, "blutter.log", "line 1\nlog")
	waitFor(t, tt, func() bool { return hasText(tt, formatFileSize(10)) })

	st := getFileManagerState(s)
	w := fileWatchStateForTest(t, st)
	waitFor(t, tt, func() bool {
		w.mu.Lock()
		defer w.mu.Unlock()
		return !w.inFlight && w.hasGen
	})
	tt.Advance(DurBase + time.Second)
	tt.Frame()

	var tabItemBuilds, headerActionsBuilds, metaBarBuilds, contentBuilds int
	prevTabHook := fileManagerTabItemRenderHook
	prevHeaderHook := fileManagerHeaderActionsRenderHook
	prevMetaHook := fileManagerMetaBarRenderHook
	prevContentHook := fileManagerContentRenderHook
	fileManagerTabItemRenderHook = func(string) { tabItemBuilds++ }
	fileManagerHeaderActionsRenderHook = func() { headerActionsBuilds++ }
	fileManagerMetaBarRenderHook = func() { metaBarBuilds++ }
	fileManagerContentRenderHook = func() { contentBuilds++ }
	t.Cleanup(func() {
		fileManagerTabItemRenderHook = prevTabHook
		fileManagerHeaderActionsRenderHook = prevHeaderHook
		fileManagerMetaBarRenderHook = prevMetaHook
		fileManagerContentRenderHook = prevContentHook
	})

	triggerWatchGen := func(nextGen uint64) {
		t.Helper()
		client.setGeneration("t1", nextGen)
		w.mu.Lock()
		w.lastCheck = time.Now().Add(-2 * fileTreeWatchInterval)
		w.mu.Unlock()
		tt.Frame()
		waitFor(t, tt, func() bool {
			w.mu.Lock()
			defer w.mu.Unlock()
			return !w.inFlight && w.lastGen == nextGen
		})
		tt.Frame()
	}

	// 1. 仅目录内其他文件变化、已打开页签均无实质变化时，不递增 tabsRev，也不重建任何相关区域。
	revBefore := st.tabsRevSignal().Peek()
	base.SetFileContents(map[string]FileContent{
		"a.txt":       {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"blutter.log": {Path: "blutter.log", Kind: "text", Text: "line 1\nlog", TotalSize: 10},
		"other.log":   {Path: "other.log", Kind: "text", Text: "other-updated", TotalSize: 13},
	})
	triggerWatchGen(2)
	if got := st.tabsRevSignal().Peek(); got != revBefore {
		t.Fatalf("无关文件变化不应递增 tabsRev：before=%d after=%d", revBefore, got)
	}
	if tabItemBuilds != 0 || headerActionsBuilds != 0 || metaBarBuilds != 0 || contentBuilds != 0 {
		t.Fatalf("无关文件变化不应重建组件：tab=%d header=%d meta=%d content=%d",
			tabItemBuilds, headerActionsBuilds, metaBarBuilds, contentBuilds)
	}

	// 2. 日志文件连续更新（小文件追加 + 超预览上限后仅 TotalSize 增长），页签与元信息行均保持挂载不重建。
	tree[""][len(tree[""])-2].Size = 17
	base.SetFileTree(tree)
	base.SetFileContents(map[string]FileContent{
		"a.txt":       {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"blutter.log": {Path: "blutter.log", Kind: "text", Text: "line 1\nlog\nline 2", TotalSize: 17},
		"other.log":   {Path: "other.log", Kind: "text", Text: "other-updated", TotalSize: 13},
	})
	triggerWatchGen(3)
	waitFor(t, tt, func() bool {
		return fileManagerTabText(s, "blutter.log") == "line 1\nlog\nline 2" && hasText(tt, formatFileSize(17))
	})

	bigText := strings.Repeat("x", fileManagerTextMaxBytes)
	tree[""][len(tree[""])-2].Size = 665 * 1024
	base.SetFileTree(tree)
	base.SetFileContents(map[string]FileContent{
		"a.txt":       {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"blutter.log": {Path: "blutter.log", Kind: "text", Text: bigText, TotalSize: 665 * 1024, HasMore: true, NextOffset: int64(fileManagerTextMaxBytes)},
		"other.log":   {Path: "other.log", Kind: "text", Text: "other-updated", TotalSize: 13},
	})
	triggerWatchGen(4)
	waitFor(t, tt, func() bool {
		return len(fileManagerTabText(s, "blutter.log")) == fileManagerTextMaxBytes && hasText(tt, formatFileSize(665*1024))
	})

	tree[""][len(tree[""])-2].Size = 666 * 1024
	base.SetFileTree(tree)
	base.SetFileContents(map[string]FileContent{
		"a.txt":       {Path: "a.txt", Kind: "text", Text: "hello", TotalSize: 5},
		"blutter.log": {Path: "blutter.log", Kind: "text", Text: bigText, TotalSize: 666 * 1024, HasMore: true, NextOffset: int64(fileManagerTextMaxBytes)},
		"other.log":   {Path: "other.log", Kind: "text", Text: "other-updated", TotalSize: 13},
	})
	triggerWatchGen(5)
	waitFor(t, tt, func() bool {
		return hasText(tt, formatFileSize(666*1024))
	})

	preview := st.codeViews["file-manager-pane-0-blutter.log"]
	if preview == nil || preview.state == nil || preview.state.Buffer.String() != bigText {
		t.Fatalf("日志更新后代码编辑器文本未同步")
	}
	if tabItemBuilds != 0 || headerActionsBuilds != 0 || metaBarBuilds != 0 || contentBuilds != 0 {
		t.Fatalf("日志更新不应重建页签、头部、元信息行或内容区：tab=%d header=%d meta=%d content=%d",
			tabItemBuilds, headerActionsBuilds, metaBarBuilds, contentBuilds)
	}
	tt.Advance(DurBase + time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("日志更新收敛后不应继续请求帧")
	}

	// 3. 固定临时页签与标记未保存均原地更新，不重建页签行。
	s.pinFileManagerTab("blutter.log")
	tt.Frame()
	if temp, ok := fileManagerTabTemporaryForTest(s, "blutter.log"); !ok || temp {
		t.Fatalf("固定后应取消临时态：temp=%v ok=%v", temp, ok)
	}
	s.activateFileManagerTab("a.txt")
	tt.Frame()
	var aPreview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		aPreview = st.codeViews["file-manager-pane-0-a.txt"]
		return aPreview != nil && aPreview.state != nil && aPreview.state.Buffer != nil
	})
	aPreview.state.Buffer.Edit(editor.Edit{Start: len("hello"), End: len("hello"), Text: "!"})
	waitFor(t, tt, func() bool {
		_, hasDot := tt.Find("未保存")
		return hasDot
	})
	if tabItemBuilds != 0 {
		t.Fatalf("固定页签与标脏不应重建页签行：tab=%d", tabItemBuilds)
	}
	assertReactiveClean(t, tt, "file_manager")
}
