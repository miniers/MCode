package mcodeui

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

func TestFileManagerFind_ReadOnlyCmdFOpensAndMatches(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"partial.txt": {
			Path:       "partial.txt",
			Kind:       "text",
			Text:       "alpha beta alpha\ngamma alpha\n",
			TotalSize:  120,
			HasMore:    true,
			NextOffset: 29,
		},
	})
	openTestFileManagerFileExternal(t, s, "partial.txt")
	waitForFileManagerText(t, tt, s, "partial.txt", "alpha beta alpha\ngamma alpha\n")

	st := getFileManagerState(s)
	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		preview = st.codeViews["file-manager-pane-0-partial.txt"]
		return preview != nil && preview.state != nil
	})
	if !preview.state.ReadOnly {
		t.Fatal("未完整加载的文本预览应为只读状态")
	}

	clickFileManagerEditorForTest(t, tt, "partial.txt")
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()

	if getChatFindState(s).open {
		t.Fatal("只读文本预览聚焦时按 ⌘F 不应打开会话内查找")
	}
	tt.Type("alpha")
	tt.Frame()

	count, cur := preview.state.FindMatches()
	if count != 3 {
		t.Fatalf("查找 \"alpha\" 匹配数 = %d，期望 3", count)
	}
	if got := preview.state.SelectedText(); got != "alpha" {
		t.Fatalf("选中文本 = %q，期望 \"alpha\"", got)
	}

	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	_, nextCur := preview.state.FindMatches()
	if nextCur == cur {
		t.Fatalf("按回车后当前匹配下标应前进，仍为 %d", nextCur)
	}
}

func TestFileManagerFind_HeaderButtonOpensAndRefocuses(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "hello world hello", TotalSize: 17},
	})
	openTestFileManagerFileExternal(t, s, "a.txt")
	waitForFileManagerText(t, tt, s, "a.txt", "hello world hello")

	st := getFileManagerState(s)
	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		preview = st.codeViews["file-manager-pane-0-a.txt"]
		return preview != nil && preview.state != nil
	})

	if _, ok := tt.Find("搜索"); !ok {
		t.Fatal("文本预览头部应显示「搜索」按钮")
	}
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("点击「搜索」按钮失败: %v", err)
	}
	tt.Frame()

	tt.Type("hello")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 2 {
		t.Fatalf("点击搜索按钮并输入 \"hello\" 后匹配数 = %d，期望 2", count)
	}

	// 把焦点移回代码正文，再点一次「搜索」按钮应把焦点重新给到查找输入框。
	clickFileManagerEditorForTest(t, tt, "a.txt")
	if info, ok := tt.AccessByRole(ui.RoleTextField, "a.txt"); !ok || !info.Focused {
		t.Fatalf("点击正文后编辑器应重新获得焦点: ok=%v focused=%v", ok, info.Focused)
	}

	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("再次点击「搜索」按钮失败: %v", err)
	}
	tt.Frame()
	tt.Type("world")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 1 {
		t.Fatalf("再次点击搜索按钮并输入 \"world\" 后匹配数 = %d，期望 1", count)
	}
	if got := preview.state.SelectedText(); got != "world" {
		t.Fatalf("再次搜索后选中文本 = %q，期望 \"world\"", got)
	}
}

func TestFileManagerFind_MarkdownPreviewSwitchesToSourceAndOpens(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"README.md": {Path: "README.md", Kind: "text", Text: "# Title\n\nneedle one\nneedle two\n", TotalSize: 31},
	})
	openTestFileManagerFileExternal(t, s, "README.md")
	waitForFileManagerText(t, tt, s, "README.md", "# Title\n\nneedle one\nneedle two\n")

	st := getFileManagerState(s)
	waitFor(t, tt, func() bool {
		fileManagerMu.Lock()
		tab := st.findTabLocked("README.md")
		md := tab != nil && tab.mdPreview
		fileManagerMu.Unlock()
		return md && hasText(tt, "Title")
	})

	if _, ok := tt.Find("搜索"); !ok {
		t.Fatal("Markdown 渲染预览头部应显示「搜索」按钮")
	}
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("点击 Markdown 预览「搜索」按钮失败: %v", err)
	}

	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		fileManagerMu.Lock()
		tab := st.findTabLocked("README.md")
		md := tab != nil && tab.mdPreview
		fileManagerMu.Unlock()
		preview = st.codeViews["file-manager-pane-0-README.md"]
		return !md && preview != nil && preview.state != nil
	})

	tt.Type("needle")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 2 {
		t.Fatalf("Markdown 切回源码并输入 \"needle\" 后匹配数 = %d，期望 2", count)
	}
}

func TestFileManagerFind_MarkdownFocusedCmdFSwitchesToSourceAndOpens(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"README.md": {Path: "README.md", Kind: "text", Text: "# Heading\n\nneedle here\n", TotalSize: 23},
	})
	openTestFileManagerFileExternal(t, s, "README.md")
	waitForFileManagerText(t, tt, s, "README.md", "# Heading\n\nneedle here\n")
	waitFor(t, tt, func() bool { return hasText(tt, "Heading") })

	if err := tt.Click("Heading"); err != nil {
		t.Fatalf("点击 Markdown 预览内容失败: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)

	st := getFileManagerState(s)
	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		fileManagerMu.Lock()
		tab := st.findTabLocked("README.md")
		md := tab != nil && tab.mdPreview
		fileManagerMu.Unlock()
		preview = st.codeViews["file-manager-pane-0-README.md"]
		return !md && preview != nil && preview.state != nil
	})
	if getChatFindState(s).open {
		t.Fatal("Markdown 预览聚焦时按 ⌘F 不应打开会话内查找")
	}

	tt.Type("needle")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 1 {
		t.Fatalf("Markdown 按 ⌘F 切回源码并输入 \"needle\" 后匹配数 = %d，期望 1", count)
	}
}

func TestFileManagerFind_HiddenForImageBinaryErrorAndLoading(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	pngData := testPNGBytes(t)
	fake.SetFileContents(map[string]FileContent{
		"pic.png": {Path: "pic.png", Kind: "image", Data: pngData, MIME: "image/png", TotalSize: int64(len(pngData))},
		"app.bin": {Path: "app.bin", Kind: "binary", TotalSize: 8},
	})

	openTestFileManagerFileExternal(t, s, "pic.png")
	waitFor(t, tt, func() bool {
		st := getFileManagerState(s)
		fileManagerMu.Lock()
		tab := st.findTabLocked("pic.png")
		ok := tab != nil && !tab.fileLoading && tab.imageBmp != nil
		fileManagerMu.Unlock()
		return ok
	})
	tt.Frame()
	if _, ok := tt.Find("搜索"); ok {
		t.Fatal("图片标签不应显示「搜索」按钮")
	}

	openTestFileManagerFileExternal(t, s, "app.bin")
	waitFor(t, tt, func() bool { return hasText(tt, "无法预览此文件") })
	if _, ok := tt.Find("搜索"); ok {
		t.Fatal("二进制标签不应显示「搜索」按钮")
	}

	fake.SetFilesError(errors.New("读取失败"))
	openTestFileManagerFileExternal(t, s, "broken.txt")
	waitFor(t, tt, func() bool { return hasText(tt, "无法读取") })
	if _, ok := tt.Find("搜索"); ok {
		t.Fatal("出错标签不应显示「搜索」按钮")
	}

	// 加载中标签也不显示搜索按钮。
	loadingSnap := fileManagerPanelSnapshot{
		tabs:   []fileManagerTabSnapshot{{path: "loading.txt", fileLoading: true}},
		active: "loading.txt",
	}
	loadingTester := ui.NewTester(func() {
		activeTab, _ := loadingSnap.activeTab()
		renderFileManagerHeaderActions(s, loadingSnap, activeTab, false)
	}, 400, 100)
	loadingTester.Frame()
	if _, ok := loadingTester.Find("搜索"); ok {
		t.Fatal("加载中标签不应显示「搜索」按钮")
	}
}

func TestFileManagerFind_SplitPaneTargetsActivePane(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	workDir := filepath.Join(t.TempDir(), "workspace")
	fake.SetThreadWorkDir(workDir)
	fake.SetFileTree(fileManagerTestTree())
	fake.SetFileContents(map[string]FileContent{
		"a.txt":    {Path: "a.txt", Kind: "text", Text: "alpha one", TotalSize: 9},
		"sub/b.go": {Path: "sub/b.go", Kind: "text", Text: "beta two", TotalSize: 8},
	})
	s, root := buildRoot(fake)
	defer s.close()
	tt := ui.NewTester(root, 1500, 700)
	waitFor(t, tt, func() bool { return threadReady(s) && hasText(tt, "测试会话1") })

	tt.Key(ui.Cmd|ui.Shift, ui.KeyF)
	waitFor(t, tt, func() bool { return isFileManagerOpen(s) })
	s.mu.Lock()
	if sess := inspectorExistingSessionLocked(s, "t1"); sess != nil {
		sess.Width = fileTreeSplitMinWidth + 80
	}
	s.mu.Unlock()
	publishInspectorTabs(s)
	tt.Advance(DurSheet + 50*time.Millisecond)

	openTestFileManagerFileExternal(t, s, "a.txt")
	waitForFileManagerText(t, tt, s, "a.txt", "alpha one")
	openTestFileManagerFileExternal(t, s, "sub/b.go")
	waitForFileManagerText(t, tt, s, "sub/b.go", "beta two")
	s.splitFileManager()

	st := getFileManagerState(s)
	var pane0, pane1 *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		pane0 = st.codeViews["file-manager-pane-0-sub/b.go"]
		pane1 = st.codeViews["file-manager-pane-1-a.txt"]
		return pane0 != nil && pane0.state != nil && pane1 != nil && pane1.state != nil
	})

	// 激活第 1 栏（a.txt）后点击「搜索」，应作用于第 1 栏。
	s.activateFileManagerTab("a.txt")
	tt.Frame()
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("点击「搜索」失败: %v", err)
	}
	tt.Frame()
	tt.Type("alpha")
	tt.Frame()
	if count, _ := pane1.state.FindMatches(); count != 1 {
		t.Fatalf("分栏激活第 1 栏时查找 \"alpha\" 匹配数 = %d，期望 1", count)
	}
	if count, _ := pane0.state.FindMatches(); count != 0 {
		t.Fatalf("未激活的第 0 栏不应打开查找，得到匹配数 %d", count)
	}

	// 点击第 0 栏（b.go）使其激活后点击「搜索」，应作用于第 0 栏。
	clickFileManagerEditorForTest(t, tt, "b.go")
	if err := tt.Click("搜索"); err != nil {
		t.Fatalf("激活第 0 栏后点击「搜索」失败: %v", err)
	}
	tt.Frame()
	tt.Type("beta")
	tt.Frame()
	if count, _ := pane0.state.FindMatches(); count != 1 {
		t.Fatalf("分栏激活第 0 栏时查找 \"beta\" 匹配数 = %d，期望 1", count)
	}
}

func TestFileManagerFind_MenuActionAndComposerFocusRouting(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	defer s.close()
	fake.SetFileContents(map[string]FileContent{
		"a.txt": {Path: "a.txt", Kind: "text", Text: "menu match", TotalSize: 10},
	})
	openTestFileManagerFileExternal(t, s, "a.txt")
	waitForFileManagerText(t, tt, s, "a.txt", "menu match")

	st := getFileManagerState(s)
	var preview *fileManagerCodePreview
	waitFor(t, tt, func() bool {
		preview = st.codeViews["file-manager-pane-0-a.txt"]
		return preview != nil && preview.state != nil
	})

	clickFileManagerEditorForTest(t, tt, "a.txt")
	s.enqueueAction("find-in-thread", 0)
	tt.Frame()
	if getChatFindState(s).open {
		t.Fatal("文件预览聚焦时菜单 find-in-thread 不应打开会话内查找")
	}
	tt.Type("menu")
	tt.Frame()
	if count, _ := preview.state.FindMatches(); count != 1 {
		t.Fatalf("菜单触发查找后匹配数 = %d，期望 1", count)
	}

	// 焦点回到消息输入框后，⌘F 仍应打开会话内查找。
	if err := tt.Click("消息输入框"); err != nil {
		t.Fatalf("点击消息输入框失败: %v", err)
	}
	tt.Frame()
	tt.Key(ui.Cmd, ui.KeyF)
	tt.Frame()
	if !getChatFindState(s).open {
		t.Fatal("焦点在消息输入框时按 ⌘F 应打开会话内查找")
	}
}
