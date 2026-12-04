package mcodeui

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func dragTreeToComposer(t *testing.T, tt *ui.Tester, s *chatState, name string) {
	t.Helper()
	from, ok := tt.Find(name)
	if !ok {
		t.Fatalf("未找到拖动源 %s", name)
	}
	x, y := from.X+from.W/2, from.Y+from.H/2
	tt.Press(ui.Point{X: x, Y: y}, 0)
	tt.MoveTo(ui.Point{X: x - 15, Y: y + 8})
	// 1400×800 测试窗口的聊天区，避开右栏和左侧会话列表。
	tt.MoveTo(ui.Point{X: 550, Y: 180})
	if !composerFileDragOver(s) {
		t.Fatal("内部引用未复用拖入高亮")
	}
	tt.Release(ui.Point{X: 550, Y: 180})
	tt.Advance(DurSheet + 50*time.Millisecond)
}

func TestFileTreeDragReference(t *testing.T) {
	client := &inspectorContextClient{
		FakeClient:   treeTestBase(),
		requests:     make(chan inspectorUploadRequest, 8),
		pathRequests: make(chan inspectorPathRequest, 8),
	}
	s, tt := openFileTreeForTest(t, client)
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return tt.HasText("a.txt") })
	dragTreeToComposer(t, tt, s, "a.txt")
	wantPath := filepath.Join("/tmp/mcode-file-tree-test", "a.txt")
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 1 &&
			s.attachments[0].ByPath &&
			s.attachments[0].SourcePath == wantPath &&
			s.attachments[0].Name == "a.txt" &&
			s.draft == ""
	})
	if len(client.pathRequests) != 0 || len(client.requests) != 0 {
		t.Fatal("工作区拖动添加阶段不应调用 AttachPath 或 UploadAttachment")
	}
	if err := tt.Click("删除附件 a.txt"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 0
	})
}

func TestFileTreeMultiSelectionDropOrder(t *testing.T) {
	client := &inspectorContextClient{
		FakeClient:   treeTestBase(),
		requests:     make(chan inspectorUploadRequest, 8),
		pathRequests: make(chan inspectorPathRequest, 8),
	}
	s, tt := openFileTreeForTest(t, client)
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return tt.HasText("a.txt") })
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	openSet := st.tree.open
	fileManagerMu.Unlock()
	openSet.Add("sub")
	waitFor(t, tt, func() bool { return tt.HasText("b.go") })
	fileManagerMu.Lock()
	st.tree.selection.Add("a.txt")
	st.tree.selection.Add("sub/b.go")
	st.tree.selection.Add("sub")
	fileManagerMu.Unlock()
	tt.Frame()
	dragTreeToComposer(t, tt, s, "sub")
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 3
	})
	wantPaths := []string{
		filepath.Join("/tmp/mcode-file-tree-test", "sub"),
		filepath.Join("/tmp/mcode-file-tree-test", "sub", "b.go"),
		filepath.Join("/tmp/mcode-file-tree-test", "a.txt"),
	}
	s.mu.Lock()
	names := []string{s.attachments[0].Name, s.attachments[1].Name, s.attachments[2].Name}
	atts := slices.Clone(s.attachments)
	s.mu.Unlock()
	if !slices.Equal(names, []string{"sub", "sub/b.go", "a.txt"}) {
		t.Fatalf("多选引用未按树顺序添加：%v", names)
	}
	for i, att := range atts {
		if !att.ByPath || att.SourcePath != wantPaths[i] {
			t.Fatalf("第 %d 个拖动附件字段错误：ByPath=%v SourcePath=%q want=%q", i, att.ByPath, att.SourcePath, wantPaths[i])
		}
	}
	if len(client.pathRequests) != 0 || len(client.requests) != 0 {
		t.Fatal("多选工作区拖动添加阶段不应调用 AttachPath 或 UploadAttachment")
	}
}

func TestFileTreeDragRejectsProtectedAndDeleted(t *testing.T) {
	s, _ := inspectorContextSetup(t)
	if _, ok := fileTreeDragReference(s, "t1", FileEntry{Path: "secret.env", Protected: true}); ok {
		t.Fatal("受保护条目可拖动")
	}
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	st.tree.onlyChanged = true
	st.tree.git = map[string]GitChangedFile{"gone.go": {Path: "gone.go", Status: "D"}}
	fileManagerMu.Unlock()
	if _, ok := fileTreeDragReference(s, "t1", FileEntry{Path: "gone.go"}); ok {
		t.Fatal("已删除占位行可拖动")
	}
}

func TestFileTreeMultiSelectionMenuReference(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return tt.HasText("a.txt") })
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	st.tree.selection.Add("a.txt")
	st.tree.selection.Add("sub")
	fileManagerMu.Unlock()
	tt.Frame()
	if err := tt.RightClick("sub"); err != nil {
		t.Fatal(err)
	}
	if err := tt.ChooseMenuItem("引用到输入框"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 2 && s.attachments[0].Name == "sub" && s.attachments[1].Name == "a.txt" && s.draft == ""
	})
}

func TestFileManagerHeaderReferenceIncludesLines(t *testing.T) {
	s, tt := openFileTreeForTest(t, treeTestBase())
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return tt.HasText("a.txt") })
	threadID, _ := getSelectedThreadWorkDir(s)
	s.openFileManagerFileExternalAt(threadID, "a.txt", 2, 4)
	waitForFileManagerText(t, tt, s, "a.txt", "hello")
	tt.Advance(DurSheet + 50*time.Millisecond)
	if err := tt.Click("引用到输入框"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 1 && s.attachments[0].Name == "a.txt:2-4" && s.attachments[0].ByPath && s.draft == ""
	})
}

func TestComposerExternalFileDropUnchanged(t *testing.T) {
	client := &inspectorContextClient{
		FakeClient:   treeTestBase(),
		requests:     make(chan inspectorUploadRequest, 8),
		pathRequests: make(chan inspectorPathRequest, 8),
	}
	s, tt := openFileTreeForTest(t, client)
	t.Cleanup(s.close)
	path := filepath.Join(t.TempDir(), "external.txt")
	if err := os.WriteFile(path, []byte("外部文件正文"), 0o600); err != nil {
		t.Fatal(err)
	}
	if !tt.DropFiles(ui.Point{X: 550, Y: 180}, path) {
		t.Fatal("聊天区未接收系统文件")
	}
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.attachments) == 1 && s.attachments[0].InspectorRef == nil && s.attachments[0].ByPath && s.attachments[0].SourcePath == path
	})
	if len(client.pathRequests) != 0 || len(client.requests) != 0 {
		t.Fatal("系统文本文件不应在添加时上传或登记")
	}

	s.sendMessage("发送外部文件")
	req := inspectorPathAttach(t, client)
	if req.path != path || req.name != "external.txt" {
		t.Fatalf("系统文本文件未走路径附件：%+v", req)
	}
	if len(client.requests) != 0 {
		t.Fatal("系统文本文件不应走 UploadAttachment")
	}
	req.finish <- nil
	waitFor(t, tt, func() bool {
		s.mu.Lock()
		defer s.mu.Unlock()
		return !s.sending && len(s.attachments) == 0
	})
}

func TestFileTreeDragLabel(t *testing.T) {
	client := newWatchTestClient(treeTestBase())
	client.setChanged([]GitChangedFile{
		{Path: "a.txt", Status: "M"},
		{Path: "gone.go", Status: "D"},
	})
	s, tt := openFileTreeForTest(t, client)
	t.Cleanup(s.close)
	waitFor(t, tt, func() bool { return tt.HasText("a.txt") && tt.HasText("sub") })

	st := getFileManagerState(s)
	fileManagerMu.Lock()
	openSet := st.tree.open
	fileManagerMu.Unlock()
	openSet.Add("sub")
	waitFor(t, tt, func() bool { return tt.HasText("b.go") })

	threadID := fileManagerThreadID(s)
	fileManagerMu.Lock()
	visible := fileTreeVisiblePathsLocked(st.tree)
	aIdx := fileTreeRowIndexLocked(st.tree, "a.txt")
	subIdx := fileTreeRowIndexLocked(st.tree, "sub")
	bIdx := fileTreeRowIndexLocked(st.tree, "sub/b.go")
	fileManagerMu.Unlock()
	if aIdx < 0 || subIdx < 0 || bIdx < 0 {
		t.Fatalf("未找到文件树行下标：a=%d sub=%d b=%d", aIdx, subIdx, bIdx)
	}

	if got := fileTreeDragLabelFromRows(s, threadID, visible, []int{bIdx}); got != "b.go" {
		t.Fatalf("单个嵌套文件 DragLabel = %q, want %q", got, "b.go")
	}
	if got := fileTreeDragLabelFromRows(s, threadID, visible, []int{aIdx, subIdx, bIdx}); got != "3 个项目" {
		t.Fatalf("多选 DragLabel = %q, want %q", got, "3 个项目")
	}

	s.fileTreeToggleOnlyChanged(threadID)
	waitFor(t, tt, func() bool { return tt.HasText("gone.go") })

	fileManagerMu.Lock()
	changedVisible := fileTreeVisiblePathsLocked(st.tree)
	goneIdx := -1
	changedAIdx := -1
	for row, p := range changedVisible {
		switch p {
		case "gone.go":
			goneIdx = row
		case "a.txt":
			changedAIdx = row
		}
	}
	fileManagerMu.Unlock()
	if goneIdx < 0 || changedAIdx < 0 {
		t.Fatalf("未找到只看改动视图行下标：gone=%d a=%d", goneIdx, changedAIdx)
	}
	if _, ok := fileTreeDragPayloadFromRows(s, threadID, changedVisible, []int{goneIdx}); ok {
		t.Fatal("删除态行 DragPayload 不应允许拖动")
	}
	if got := fileTreeDragLabelFromRows(s, threadID, changedVisible, []int{goneIdx}); got != "" {
		t.Fatalf("删除态行 DragLabel = %q, want empty", got)
	}
	if got := fileTreeDragLabelFromRows(s, threadID, changedVisible, []int{changedAIdx}); got != "a.txt" {
		t.Fatalf("改动文件 DragLabel = %q, want %q", got, "a.txt")
	}
}

func TestFileTreeDragInvalidPathsUpdateAndClear(t *testing.T) {
	if fileTreeUpdateDragInvalidPathsLocked(nil, true, []string{"a.txt"}) {
		t.Fatal("nil tree 更新返回 true，want false")
	}

	tree := &fileTreeState{}
	if fileTreeUpdateDragInvalidPathsLocked(tree, false, nil) {
		t.Fatal("初始空集合清空返回 true，want false")
	}

	if !fileTreeUpdateDragInvalidPathsLocked(tree, true, []string{"a.txt", "sub"}) {
		t.Fatal("首次设置非法拖动路径集合返回 false，want true")
	}
	if len(tree.dragInvalidPaths) != 2 || !tree.dragInvalidPaths["a.txt"] || !tree.dragInvalidPaths["sub"] {
		t.Fatalf("dragInvalidPaths = %#v, want a.txt and sub", tree.dragInvalidPaths)
	}

	if fileTreeUpdateDragInvalidPathsLocked(tree, true, []string{"sub", "a.txt", "sub"}) {
		t.Fatal("相同路径集合重复更新返回 true，want false")
	}

	if !fileTreeUpdateDragInvalidPathsLocked(tree, true, []string{"b.go"}) {
		t.Fatal("切换路径集合返回 false，want true")
	}
	if len(tree.dragInvalidPaths) != 1 || !tree.dragInvalidPaths["b.go"] || tree.dragInvalidPaths["a.txt"] {
		t.Fatalf("dragInvalidPaths = %#v, want only b.go", tree.dragInvalidPaths)
	}

	if !fileTreeUpdateDragInvalidPathsLocked(tree, false, []string{"b.go"}) {
		t.Fatal("目标合法时清空路径集合返回 false，want true")
	}
	if len(tree.dragInvalidPaths) != 0 {
		t.Fatalf("清空后 dragInvalidPaths = %#v, want empty", tree.dragInvalidPaths)
	}
	if fileTreeUpdateDragInvalidPathsLocked(tree, false, nil) {
		t.Fatal("已清空后再次清空返回 true，want false")
	}

	if !fileTreeUpdateDragInvalidPathsLocked(tree, true, []string{"c.go"}) {
		t.Fatal("重新设置非法拖动路径集合返回 false，want true")
	}
	if !fileTreeUpdateDragInvalidPathsLocked(tree, true, nil) {
		t.Fatal("空切片更新未清空旧集合，want true")
	}
	if len(tree.dragInvalidPaths) != 0 {
		t.Fatalf("空切片清空后 dragInvalidPaths = %#v, want empty", tree.dragInvalidPaths)
	}
}
