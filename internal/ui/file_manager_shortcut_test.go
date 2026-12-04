package mcodeui

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// 面板关闭时没有可关闭的预览。
func TestFileManagerShortcutPanelClosed(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	closeFileManager(s)
	waitFor(t, tt, func() bool { return !isFileManagerOpen(s) })

	if fileManagerHasClosableTab(s) {
		t.Fatal("面板关闭时不应报告可关闭的预览")
	}
	if fileManagerCloseActiveTab(s) {
		t.Fatal("面板关闭时不应关闭任何内容")
	}
}

// 面板打开但停在目录列表时，⌘W 没有预览可关，应落回关闭窗口。
func TestFileManagerShortcutDirectoryListNotClosable(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if !isFileManagerOpen(s) {
		t.Fatal("面板应处于打开状态")
	}
	if fileManagerHasClosableTab(s) {
		t.Fatal("目录列表不应报告可关闭的预览")
	}
	if fileManagerCloseActiveTab(s) {
		t.Fatal("目录列表不应关闭任何内容")
	}
}

// 外部入口（聊天卡片、终端路径）打开的最后一个预览被 ⌘W 关掉后回到文件树，侧栏保持打开。
func TestFileManagerShortcutExternalTabReturnsToTree(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	openTestFileManagerFileExternal(t, s, "a.txt")
	waitForFileManagerText(t, tt, s, "a.txt", "hello")

	if !fileManagerHasClosableTab(s) {
		t.Fatal("预览文件时应报告可关闭的预览")
	}
	if !fileManagerCloseActiveTab(s) {
		t.Fatal("预览文件时应关闭预览")
	}
	if !isFileManagerOpen(s) {
		t.Fatal("关掉最后一个预览后侧栏应保持打开")
	}
	if _, _, _, _, _, showList := fileManagerTabsForTest(s); !showList {
		t.Fatal("关掉最后一个预览后应回到文件树")
	}
}

// 从侧栏预览文件时 ⌘W 只关闭预览 tab：回到目录列表，面板保持打开。
func TestFileManagerShortcutClosesPreviewOnly(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("a.txt"); err != nil {
		t.Fatalf("click file row failed: %v", err)
	}
	waitForFileManagerText(t, tt, s, "a.txt", "hello")

	if !fileManagerHasClosableTab(s) {
		t.Fatal("预览文件时应报告可关闭的预览")
	}
	if !fileManagerCloseActiveTab(s) {
		t.Fatal("预览文件时应关闭预览")
	}

	dir, _, active := fileManagerSnapshot(s)
	if active != "" {
		t.Fatalf("关闭预览后应没有激活的 tab，得到 %q", active)
	}
	if paths := fileManagerTabPaths(s); len(paths) != 0 {
		t.Fatalf("关闭最后一个 tab 后不应剩下 tab，得到 %v", paths)
	}
	if dir != "" {
		t.Fatalf("关闭预览后应回到文件所在目录，得到 %q", dir)
	}
	if !isFileManagerOpen(s) {
		t.Fatal("关闭预览后文件面板应保持打开")
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })
}

// macOS 下文件树选中文件按空格触发快速查看，目录、非 macOS 与输入框聚焦时不触发。
func TestFileManagerShortcutQuickLookSpace(t *testing.T) {
	oldGOOS, oldPreview := fileManagerGOOS, fileManagerPreviewItem
	t.Cleanup(func() {
		fileManagerGOOS = oldGOOS
		fileManagerPreviewItem = oldPreview
	})

	var previewed []string
	fileManagerPreviewItem = func(abs string) error {
		previewed = append(previewed, abs)
		return nil
	}
	fileManagerGOOS = "darwin"

	fake, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") })
	workDir, ok := fake.ThreadWorkDir(fileManagerThreadID(s))
	if !ok {
		t.Fatal("thread workDir missing")
	}

	// 先点目录让文件树获得焦点，再按空格：目录不触发快速查看。
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if len(previewed) != 0 {
		t.Fatalf("选中目录按空格不应触发快速查看，得到 %v", previewed)
	}

	// 收起 sub 后下移选中 a.txt，按空格触发快速查看。
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	want := []string{filepath.Join(workDir, "a.txt")}
	if !slices.Equal(previewed, want) {
		t.Fatalf("选中文件按空格后快速查看 = %v，期望 %v", previewed, want)
	}

	// 焦点在搜索输入框时，空格必须正常输入，不触发快速查看。
	previewed = nil
	if err := tt.Click("搜索文件"); err != nil {
		t.Fatalf("click search input failed: %v", err)
	}
	tt.Type("a")
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if len(previewed) != 0 {
		t.Fatalf("输入框聚焦时按空格不应触发快速查看，得到 %v", previewed)
	}

	// 非 macOS 下文件树选中文件按空格不触发快速查看。
	fileManagerGOOS = "linux"
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("click clear search failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub") })
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	tt.Key(0, ui.KeyLeft)
	tt.Frame()
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	tt.Key(0, ui.KeySpace)
	tt.Frame()
	if len(previewed) != 0 {
		t.Fatalf("非 macOS 下按空格不应触发快速查看，得到 %v", previewed)
	}
}

// 无标签页时 ⇧⌘] / ⇧⌘[ 不做任何事；有多个标签页时按顺序循环切换。
func TestFileManagerShortcutSwitchTabWrapsAndNoTabs(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"a.txt":    {Path: "a.txt", Kind: "text", Text: "alpha", TotalSize: 5},
		"b.txt":    {Path: "b.txt", Kind: "text", Text: "beta", TotalSize: 4},
		"sub/b.go": {Path: "sub/b.go", Kind: "text", Text: "package sub", TotalSize: 11},
	})
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	// 先让文件树获得焦点，且没有任何标签页。
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	tt.Frame()
	if fileManagerStepTab(s, 1) || fileManagerStepTab(s, -1) {
		t.Fatal("无标签页时切换辅助函数应返回 false")
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	tt.Frame()
	if paths := fileManagerTabPaths(s); len(paths) != 0 {
		t.Fatalf("无标签页时按 ⇧⌘] 不应产生标签页，得到 %v", paths)
	}
	if _, _, _, _, _, showList := fileManagerTabsForTest(s); !showList {
		t.Fatal("无标签页时按 ⇧⌘] 应停留在文件树")
	}

	// 打开 3 个固定标签页，当前激活最后一个 sub/b.go。
	openTestFileManagerFile(t, s, "a.txt", true)
	waitForFileManagerText(t, tt, s, "a.txt", "alpha")
	openTestFileManagerFile(t, s, "b.txt", true)
	waitForFileManagerText(t, tt, s, "b.txt", "beta")
	openTestFileManagerFile(t, s, "sub/b.go", true)
	waitForFileManagerText(t, tt, s, "sub/b.go", "package sub")

	clickFileManagerEditorForTest(t, tt, "b.go")
	if _, _, active := fileManagerSnapshot(s); active != "sub/b.go" {
		t.Fatalf("期望当前激活 sub/b.go，得到 %q", active)
	}

	// 最后一个标签页按 ⇧⌘] 循环到第一个 a.txt。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	tt.Frame()
	if _, _, active := fileManagerSnapshot(s); active != "a.txt" {
		t.Fatalf("末尾按 ⇧⌘] 应循环到 a.txt，得到 %q", active)
	}

	// 再按 ⇧⌘] 切到第二个 b.txt。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketRight)
	tt.Frame()
	if _, _, active := fileManagerSnapshot(s); active != "b.txt" {
		t.Fatalf("a.txt 按 ⇧⌘] 应切到 b.txt，得到 %q", active)
	}

	// 按 ⇧⌘[ 切回 a.txt，再按 ⇧⌘[ 循环到 sub/b.go。
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	tt.Frame()
	if _, _, active := fileManagerSnapshot(s); active != "a.txt" {
		t.Fatalf("b.txt 按 ⇧⌘[ 应切回 a.txt，得到 %q", active)
	}
	tt.Key(ui.Cmd|ui.Shift, ui.KeyBracketLeft)
	tt.Frame()
	if _, _, active := fileManagerSnapshot(s); active != "sub/b.go" {
		t.Fatalf("首个标签按 ⇧⌘[ 应循环到 sub/b.go，得到 %q", active)
	}
}

// 复制路径辅助函数与文件树快捷键 ⌥⌘C / ⇧⌥⌘C 对单选、多选及重命名拦截均表现正确。
func TestFileManagerShortcutCopyPathsSingleAndMulti(t *testing.T) {
	tree := map[string][]FileEntry{
		"": {
			{Name: "a.txt", Path: "a.txt", Size: 5},
			{Name: "b.txt", Path: "b.txt", Size: 6},
			{Name: "c.txt", Path: "c.txt", Size: 7},
		},
	}
	workDir := filepath.Join(t.TempDir(), "workspace")
	fake := treeTestBase()
	fake.SetThreadWorkDir(workDir)
	fake.SetFileTree(tree)
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "alpha", TotalSize: 5},
		"b.txt": {Path: "b.txt", Kind: "text", Text: "beta", TotalSize: 4},
	})

	s, tt := openWideFileTreeForSelectionTest(t, newTreeListRecorder(fake, tree))
	defer s.close()
	waitFor(t, tt, func() bool {
		return hasText(tt, "a.txt") && hasText(tt, "b.txt") && hasText(tt, "c.txt")
	})

	// 单选 a.txt：辅助函数与快捷键都产出单条路径与对应 toast。
	if err := tt.Click("a.txt"); err != nil {
		t.Fatalf("click a.txt failed: %v", err)
	}
	tt.Frame()

	wantSingleAbs := []string{filepath.Join(workDir, "a.txt")}
	if got := fileManagerTreeSelectedCopyPaths(s, false); !slices.Equal(got, wantSingleAbs) {
		t.Fatalf("单选绝对路径 = %v，期望 %v", got, wantSingleAbs)
	}
	if got := fileManagerTreeSelectedCopyPaths(s, true); !slices.Equal(got, []string{"a.txt"}) {
		t.Fatalf("单选相对路径 = %v，期望 [a.txt]", got)
	}

	tt.Key(ui.Cmd|ui.Alt, ui.KeyC)
	waitFor(t, tt, func() bool {
		return tt.Clipboard() == wantSingleAbs[0] && hasText(tt, locale.T("sideFileCopiedPath"))
	})

	tt.Key(ui.Cmd|ui.Alt|ui.Shift, ui.KeyC)
	waitFor(t, tt, func() bool {
		return tt.Clipboard() == "a.txt" && hasText(tt, locale.T("sideFileCopiedRelPath"))
	})

	// 多选 a.txt + b.txt：辅助函数与快捷键都产出按显示顺序拼接的路径与计数 toast。
	tt.HoldModifiers(ui.Cmd)
	err := tt.Click("b.txt")
	tt.HoldModifiers(0)
	if err != nil {
		t.Fatalf("cmd click b.txt failed: %v", err)
	}
	tt.Frame()

	wantMultiAbs := []string{filepath.Join(workDir, "a.txt"), filepath.Join(workDir, "b.txt")}
	wantMultiRel := []string{"a.txt", "b.txt"}
	if got := fileManagerTreeSelectedCopyPaths(s, false); !slices.Equal(got, wantMultiAbs) {
		t.Fatalf("多选绝对路径 = %v，期望 %v", got, wantMultiAbs)
	}
	if got := fileManagerTreeSelectedCopyPaths(s, true); !slices.Equal(got, wantMultiRel) {
		t.Fatalf("多选相对路径 = %v，期望 %v", got, wantMultiRel)
	}

	tt.Key(ui.Cmd|ui.Alt, ui.KeyC)
	waitFor(t, tt, func() bool {
		return tt.Clipboard() == fileManagerJoinClipboardPaths(wantMultiAbs) && hasText(tt, locale.T("sideFileCopiedPathsCount", "count", 2))
	})

	tt.Key(ui.Cmd|ui.Alt|ui.Shift, ui.KeyC)
	waitFor(t, tt, func() bool {
		return tt.Clipboard() == fileManagerJoinClipboardPaths(wantMultiRel) && hasText(tt, locale.T("sideFileCopiedRelPathsCount", "count", 2))
	})

	// 重命名进行中不触发树快捷键，避免误写剪贴板。
	s.fileTreeCollapseSelection()
	tt.Frame()
	s.startFileManagerInlineRename("a.txt")
	tt.Frame()
	tt.Key(ui.Cmd|ui.Alt, ui.KeyC)
	tt.Frame()
	if tt.Clipboard() != fileManagerJoinClipboardPaths(wantMultiRel) {
		t.Fatalf("重命名期间按 ⌥⌘C 不应覆盖剪贴板，得到 %q", tt.Clipboard())
	}
}

// 文件树聚焦按 ⌘F 聚焦面板搜索框且不触发会话内查找；预览正文按 ⌘F 仍走编辑器查找。
func TestFileManagerShortcutCmdFFocusesSearchAndDoesNotOpenChatFind(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "alpha needle", TotalSize: 12},
	})
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") })

	// 点击目录让文件树获得焦点（不打开预览 tab），按 ⌘F 应聚焦搜索框且不打开会话内查找。
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if getChatFindState(s).open {
		t.Fatal("文件面板聚焦时按 ⌘F 不应打开会话内查找")
	}
	tt.Type("a.txt")
	tt.Frame()
	st := getFileManagerState(s)
	fileManagerMu.Lock()
	q := st.query
	fileManagerMu.Unlock()
	if q != "a.txt" {
		t.Fatalf("⌘F 后输入应写入文件面板搜索框，得到 query=%q", q)
	}

	// 清除搜索后打开可搜索预览并聚焦正文，⌘F 仍优先触发文件内查找而非文件树搜索框。
	if err := tt.Click("清除搜索"); err != nil {
		t.Fatalf("click clear search failed: %v", err)
	}
	tt.Frame()
	openTestFileManagerFile(t, s, "a.txt", true)
	waitForFileManagerText(t, tt, s, "a.txt", "alpha needle")
	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		preview = st.codeViews["file-manager-pane-0-a.txt"]
		return preview != nil && preview.state != nil
	})
	clickFileManagerEditorForTest(t, tt, "a.txt")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if getChatFindState(s).open {
		t.Fatal("文件预览聚焦时按 ⌘F 不应打开会话内查找")
	}
	tt.Type("needle")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 1 {
		t.Fatalf("文件预览聚焦按 ⌘F 应打开行内查找，匹配数=%d 期望 1", count)
	}
}

// 文件面板聚焦按 ⌘R 刷新文件树，与目录菜单「刷新」行为一致。
func TestFileManagerShortcutCmdRRefreshesTree(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") })

	// 点击目录 sub 使其展开（当前目录切到 sub）并让文件树获得焦点。
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })

	updated := fileManagerTestTree()
	updated["sub"] = append(updated["sub"], FileEntry{Name: "fresh.txt", Path: "sub/fresh.txt", Size: 3})
	fake.SetFileTree(updated)

	tt.Key(ui.Cmd, ui.KeyR)
	waitFor(t, tt, func() bool { return hasText(tt, "fresh.txt") })
}

// 快捷键表「文件树」组包含新增展示条目，不参与全局注册且无冲突。
func TestFileManagerShortcutEntriesInAppShortcuts(t *testing.T) {
	withShortcutGOOS(t, "darwin")
	setShortcutOverrides(nil)
	t.Cleanup(func() { setShortcutOverrides(nil) })

	useTestLocale(t, "zh-Hans")
	wantZH := map[string]struct {
		title string
		keys  string
	}{
		"file-tree-open":          {title: "打开", keys: "↩"},
		"file-tree-search":        {title: "搜索文件", keys: "⌘F"},
		"file-tree-refresh":       {title: "刷新", keys: "⌘R"},
		"file-tree-copy-path":     {title: "复制路径", keys: "⌥⌘C"},
		"file-tree-copy-rel-path": {title: "复制相对路径", keys: "⇧⌥⌘C"},
		"file-tree-switch-tab":    {title: "上/下一个标签页", keys: "⇧⌘[ / ⇧⌘]"},
	}

	found := make(map[string]appShortcut)
	for _, sc := range appShortcuts() {
		if _, ok := wantZH[sc.id]; ok {
			found[sc.id] = sc
		}
	}
	if len(found) != len(wantZH) {
		t.Fatalf("文件树新增快捷键条目数 = %d，期望 %d", len(found), len(wantZH))
	}
	for id, want := range wantZH {
		sc := found[id]
		if sc.group != "文件树" || sc.title != want.title || sc.keys != want.keys {
			t.Errorf("%s 中文条目不符：group=%q title=%q keys=%q", id, sc.group, sc.title, sc.keys)
		}
		if sc.bound || sc.registered || sc.customizable {
			t.Errorf("%s 应仅展示不全局绑定/注册：%+v", id, sc)
		}
	}

	useTestLocale(t, "en")
	for _, sc := range appShortcuts() {
		if _, ok := wantZH[sc.id]; ok && sc.group != "File Tree" {
			t.Errorf("%s 英文分组应为 File Tree，got %q", sc.id, sc.group)
		}
	}

	if conflicts := shortcutConflicts(effectiveShortcutBindings()); len(conflicts) != 0 {
		t.Fatalf("全局快捷键不应存在冲突，got %v", conflicts)
	}
}
