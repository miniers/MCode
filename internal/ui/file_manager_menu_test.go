package mcodeui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// fileManagerTestShowList 读取面板当前是否显示目录列表。
func fileManagerTestShowList(s *chatState) bool {
	st := getFileManagerState(s)
	if st == nil {
		return false
	}
	fileManagerMu.Lock()
	defer fileManagerMu.Unlock()
	return st.showList
}

// 右键文件行弹出菜单，菜单项按当前能力拼装，「复制相对路径」写入剪贴板。
func TestFileManagerEntryMenuCopyRelativePath(t *testing.T) {
	_, _, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click file row failed: %v", err)
	}
	wantItems := []string{"打开", "在右侧分栏打开"}
	if runtime.GOOS == "darwin" {
		wantItems = append(wantItems, "快速查看")
	}
	wantItems = append(wantItems,
		"-", "在外部编辑器打开", "用默认应用打开", revealInFileManagerLabel(),
		"-", "引用到输入框", "复制路径", "复制相对路径",
		"-", "文件历史", "逐行追溯", "从 Git 中忽略",
		"-", "重命名…", "复制一份",
		"-", trashActionLabel()+"…",
	)
	want := fmt.Sprint(wantItems)
	if got := fmt.Sprint(tt.Menu()); got != want {
		t.Fatalf("文件菜单应等于 %s，得到 %s", want, got)
	}

	if err := tt.ChooseMenuItem("复制相对路径"); err != nil {
		t.Fatalf("choose copy relative path failed: %v", err)
	}
	waitFor(t, tt, func() bool { return tt.Clipboard() == "a.txt" })
}

// 头部「新建」按钮打开菜单，新建文件成功后关闭弹窗、刷新列表并打开新文件的 tab。
func TestFileManagerNewFileDialogCreatesAndOpens(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("新建文件或文件夹"); err != nil {
		t.Fatalf("click new button failed: %v", err)
	}
	if err := tt.ChooseMenuItem("新建文件…"); err != nil {
		t.Fatalf("choose new file failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fileManagerOpsOpen(s) && hasText(tt, "新建文件") })

	tt.Command("selectAll")
	tt.Type("new.txt")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool {
		calls := fake.FileOpCalls()
		return len(calls) == 1 && calls[0].Op == "create" && calls[0].Path == "new.txt" && !calls[0].Dir
	})
	waitFor(t, tt, func() bool { return !fileManagerOpsOpen(s) })
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[new.txt]" })
}

// 名字里带斜杠时弹窗就地报错，不发请求。
func TestFileManagerNewFileRejectsSlash(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("新建文件或文件夹"); err != nil {
		t.Fatalf("click new button failed: %v", err)
	}
	if err := tt.ChooseMenuItem("新建文件…"); err != nil {
		t.Fatalf("choose new file failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fileManagerOpsOpen(s) && hasText(tt, "文件名") })

	tt.Command("selectAll")
	tt.Type("bad/name")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool { return hasText(tt, "名字不能包含斜杠") })
	if calls := fake.FileOpCalls(); len(calls) != 0 {
		t.Fatalf("校验失败时不应发请求，得到 %v", calls)
	}
	if !fileManagerOpsOpen(s) {
		t.Fatal("校验失败后弹窗应保持打开")
	}
}

// 重命名已打开的 tab 指向的文件后，tab 的路径跟着换到新路径。
// 搜索结果行的可见文字是完整相对路径，与 tab 标签（只有文件名）不冲突，
// 所以用搜索结果行做右键目标。
func TestFileManagerRenameUpdatesTabPath(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	fake.SetFiles([]FileMatch{{Name: "b.go", Path: "sub/b.go"}})
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("搜索文件"); err != nil {
		t.Fatalf("click search input failed: %v", err)
	}
	tt.Type("b.go")
	waitFor(t, tt, func() bool { return hasText(tt, "sub/b.go") })

	if err := tt.Click("sub/b.go"); err != nil {
		t.Fatalf("click search result failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[sub/b.go]" })

	if err := tt.Click("返回文件树"); err != nil {
		t.Fatalf("click back to list failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub/b.go") })

	if err := tt.RightClick("sub/b.go"); err != nil {
		t.Fatalf("right click result row failed: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名…"); err != nil {
		t.Fatalf("choose rename failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.AccessByRole(ui.RoleTextField, "重命名")
		return ok
	})

	tt.Command("selectAll")
	tt.Type("c.go")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool {
		calls := fake.FileOpCalls()
		return len(calls) == 1 && calls[0].Op == "rename" && calls[0].Path == "sub/b.go" && calls[0].NewPath == "sub/c.go"
	})
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[sub/c.go]" })
}

// 移到废纸篓：失败时弹窗显示错误且不关闭，成功后关掉对应 tab 并保持面板打开。
func TestFileManagerTrashClosesTabAndKeepsDialogOnError(t *testing.T) {
	fake, s, tt := openFileManagerForTest(t)
	fake.SetFiles([]FileMatch{{Name: "b.go", Path: "sub/b.go"}})
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.Click("搜索文件"); err != nil {
		t.Fatalf("click search input failed: %v", err)
	}
	tt.Type("b.go")
	waitFor(t, tt, func() bool { return hasText(tt, "sub/b.go") })
	if err := tt.Click("sub/b.go"); err != nil {
		t.Fatalf("click search result failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[sub/b.go]" })
	if err := tt.Click("返回文件树"); err != nil {
		t.Fatalf("click back to list failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "sub/b.go") })

	if err := tt.RightClick("sub/b.go"); err != nil {
		t.Fatalf("right click result row failed: %v", err)
	}
	if err := tt.ChooseMenuItem(trashActionLabel() + "…"); err != nil {
		t.Fatalf("choose trash failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "确定把 sub/b.go "+trashActionLabel()+"吗？") })

	fake.SetFileOpsError(errors.New("删除失败"))
	if err := tt.Click("确认" + trashActionLabel()); err != nil {
		t.Fatalf("click confirm trash failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "删除失败") })
	if !fileManagerOpsOpen(s) {
		t.Fatal("删除失败后弹窗应保持打开")
	}
	if got := fmt.Sprint(fileManagerTabPaths(s)); got != "[sub/b.go]" {
		t.Fatalf("删除失败后 tab 不应关闭，得到 %s", got)
	}

	fake.SetFileOpsError(nil)
	if err := tt.Click("确认" + trashActionLabel()); err != nil {
		t.Fatalf("click confirm trash again failed: %v", err)
	}
	waitFor(t, tt, func() bool { return !fileManagerOpsOpen(s) })
	waitFor(t, tt, func() bool {
		calls := fake.FileOpCalls()
		return len(calls) == 2 && calls[1].Op == "trash" && calls[1].Path == "sub/b.go"
	})
	waitFor(t, tt, func() bool { return len(fileManagerTabPaths(s)) == 0 })
	if !isFileManagerOpen(s) {
		t.Fatal("移到废纸篓后面板应保持打开")
	}
}

// tab 右键菜单：关闭其他只留目标 tab，全部关闭清空 tab 并回到目录列表。
func TestFileManagerTabMenuCloseOthersAndAll(t *testing.T) {
	_, s, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	// 「打开」是固定打开（非临时 tab），后面点开的 b.go 才会另开一个 tab。
	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click a.txt failed: %v", err)
	}
	if err := tt.ChooseMenuItem("打开"); err != nil {
		t.Fatalf("choose open failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[a.txt]" })

	if err := tt.Click("返回文件树"); err != nil {
		t.Fatalf("click back to list failed: %v", err)
	}
	if err := tt.Click("sub"); err != nil {
		t.Fatalf("click sub dir failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "b.go") })
	tt.Advance(motionUnfold + time.Second)
	if err := tt.Click("b.go"); err != nil {
		t.Fatalf("click b.go failed: %v", err)
	}
	waitFor(t, tt, func() bool { return fmt.Sprint(fileManagerTabPaths(s)) == "[a.txt sub/b.go]" })

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click tab failed: %v", err)
	}
	want := fmt.Sprint([]string{
		"关闭", "关闭其他", "关闭右侧", "全部关闭",
		"-", "复制路径", "复制相对路径", revealInFileManagerLabel(),
	})
	if got := fmt.Sprint(tt.Menu()); got != want {
		t.Fatalf("tab 菜单应等于 %s，得到 %s", want, got)
	}
	if err := tt.ChooseMenuItem("关闭其他"); err != nil {
		t.Fatalf("choose close others failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		paths := fileManagerTabPaths(s)
		_, _, active := fileManagerSnapshot(s)
		return fmt.Sprint(paths) == "[a.txt]" && active == "a.txt"
	})

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click tab again failed: %v", err)
	}
	if err := tt.ChooseMenuItem("全部关闭"); err != nil {
		t.Fatalf("choose close all failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(fileManagerTabPaths(s)) == 0 && fileManagerTestShowList(s) })
	if !isFileManagerOpen(s) {
		t.Fatal("全部关闭后面板应保持打开")
	}
}

// 受保护条目只给只读操作，不出现写操作菜单项。
func TestFileManagerProtectedEntryHidesWriteItems(t *testing.T) {
	_, _, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "secret.env") })

	if err := tt.RightClick("secret.env"); err != nil {
		t.Fatalf("right click protected row failed: %v", err)
	}
	want := fmt.Sprint([]string{
		"打开", "在右侧分栏打开",
		"-", "引用到输入框", "复制路径", "复制相对路径",
		"-", "文件历史", "逐行追溯",
	})
	if got := fmt.Sprint(tt.Menu()); got != want {
		t.Fatalf("受保护条目的菜单应等于 %s，得到 %s", want, got)
	}
	tt.CloseMenu()
}

// 本机存在的文件在各平台都提供「在访达/资源管理器中显示」与「用默认应用打开」（走 mygo.Shell）。
func TestFileManagerRevealLocalFile(t *testing.T) {
	workDir := t.TempDir()
	localPath := filepath.Join(workDir, "a.txt")
	if err := os.WriteFile(localPath, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write temp file failed: %v", err)
	}

	fake, _, tt := openFileManagerForTest(t)
	fake.SetThreadWorkDir(workDir)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click file row failed: %v", err)
	}
	got := tt.Menu()
	for _, want := range []string{revealInFileManagerLabel(), "用默认应用打开"} {
		if !slices.Contains(got, want) {
			t.Fatalf("本机文件菜单应包含「%s」，得到 %v", want, got)
		}
	}
	tt.CloseMenu()
}

// 仅 macOS 的本机文件菜单显示「快速查看」，目录菜单和非 macOS 均不显示。
func TestFileManagerEntryMenuQuickLook(t *testing.T) {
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

	workDir := t.TempDir()
	localFile := filepath.Join(workDir, "a.txt")
	if err := os.WriteFile(localFile, []byte("hello"), 0o644); err != nil {
		t.Fatalf("write temp file failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir temp dir failed: %v", err)
	}

	fake, _, tt := openFileManagerForTest(t)
	fake.SetThreadWorkDir(workDir)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") })

	fileManagerGOOS = "darwin"
	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click file row failed: %v", err)
	}
	if got := tt.Menu(); !slices.Contains(got, "快速查看") {
		t.Fatalf("macOS 文件菜单应包含「快速查看」，得到 %v", got)
	}
	if err := tt.ChooseMenuItem("快速查看"); err != nil {
		t.Fatalf("choose quick look failed: %v", err)
	}
	if !slices.Equal(previewed, []string{localFile}) {
		t.Fatalf("快速查看参数 = %v，期望 [%s]", previewed, localFile)
	}

	if err := tt.RightClick("sub"); err != nil {
		t.Fatalf("right click dir row failed: %v", err)
	}
	if got := tt.Menu(); slices.Contains(got, "快速查看") {
		t.Fatalf("目录菜单不应包含「快速查看」，得到 %v", got)
	}
	tt.CloseMenu()

	fileManagerGOOS = "linux"
	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click file row on linux failed: %v", err)
	}
	if got := tt.Menu(); slices.Contains(got, "快速查看") {
		t.Fatalf("非 macOS 文件菜单不应包含「快速查看」，得到 %v", got)
	}
	tt.CloseMenu()
}

// 右键文件或文件夹选「从 Git 中忽略」时把相对路径写入工作区根目录的 .gitignore；远程工作区不显示此项。
func TestFileManagerEntryMenuIgnoreInGit(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write temp file failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir temp dir failed: %v", err)
	}
	gitignorePath := filepath.Join(workDir, ".gitignore")
	if err := os.WriteFile(gitignorePath, []byte("*.log"), 0o644); err != nil {
		t.Fatalf("write .gitignore failed: %v", err)
	}

	fake, _, tt := openFileManagerForTest(t)
	fake.SetThreadWorkDir(workDir)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") })

	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click file row failed: %v", err)
	}
	if err := tt.ChooseMenuItem("从 Git 中忽略"); err != nil {
		t.Fatalf("choose ignore file failed: %v", err)
	}
	got, err := os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("read .gitignore failed: %v", err)
	}
	if want := "*.log\n/a.txt\n"; string(got) != want {
		t.Fatalf(".gitignore 内容 = %q，期望 %q", string(got), want)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "已加入 .gitignore") })

	if err := tt.RightClick("sub"); err != nil {
		t.Fatalf("right click dir row failed: %v", err)
	}
	if err := tt.ChooseMenuItem("从 Git 中忽略"); err != nil {
		t.Fatalf("choose ignore dir failed: %v", err)
	}
	got, err = os.ReadFile(gitignorePath)
	if err != nil {
		t.Fatalf("read .gitignore after dir failed: %v", err)
	}
	if want := "*.log\n/a.txt\n/sub\n"; string(got) != want {
		t.Fatalf("忽略目录后 .gitignore 内容 = %q，期望 %q", string(got), want)
	}

	// 本机路径不存在（远程工作区）时不显示「从 Git 中忽略」。
	fake.SetThreadWorkDir(filepath.Join(t.TempDir(), "remote"))
	if err := tt.RightClick("a.txt"); err != nil {
		t.Fatalf("right click remote file row failed: %v", err)
	}
	if gotMenu := tt.Menu(); slices.Contains(gotMenu, "从 Git 中忽略") {
		t.Fatalf("远程工作区文件菜单不应包含「从 Git 中忽略」，得到 %v", gotMenu)
	}
	tt.CloseMenu()
}

// 行尾「更多操作」打开的菜单在指针离开行后仍然生效：按钮常驻构建并用 Hidden 控制显隐，
// 菜单选中项可以正常交给下一帧仍在构建的这个按钮。
func TestFileManagerMoreMenuChoiceAfterPointerLeaves(t *testing.T) {
	_, _, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	row, ok := tt.Find("a.txt")
	if !ok {
		t.Fatal("找不到文件行 a.txt")
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	btn, ok := tt.Find("更多操作")
	if !ok {
		t.Fatal("悬停文件行后没有更多操作按钮")
	}
	tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
	tt.Frame()
	if tt.Menu() == nil {
		t.Fatal("更多操作菜单没有打开")
	}
	tt.MoveTo(ui.Point{X: btn.X + btn.W + 80, Y: btn.Y + btn.H + 80})
	tt.Frame()
	if err := tt.ChooseMenuItem("复制相对路径"); err != nil {
		t.Fatalf("选择复制相对路径失败: %v", err)
	}
	waitFor(t, tt, func() bool { return tt.Clipboard() == "a.txt" })

	// 指针移出所有文件行后按钮自动隐藏。
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	if _, ok := tt.Find("更多操作"); ok {
		t.Fatal("菜单关闭后仍显示更多操作按钮")
	}
}

// 打开「更多操作」菜单后不选任何项直接关闭，指针移出行后按钮应自动隐藏。
func TestFileManagerMoreMenuCancelHidesButton(t *testing.T) {
	_, _, tt := openFileManagerForTest(t)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") })

	row, ok := tt.Find("a.txt")
	if !ok {
		t.Fatal("找不到文件行 a.txt")
	}
	tt.MoveTo(ui.Point{X: row.X + row.W/2, Y: row.Y + row.H/2})
	tt.Frame()
	btn, ok := tt.Find("更多操作")
	if !ok {
		t.Fatal("悬停文件行后没有更多操作按钮")
	}
	tt.ClickAt(ui.Point{X: btn.X + btn.W/2, Y: btn.Y + btn.H/2})
	tt.Frame()
	if tt.Menu() == nil {
		t.Fatal("更多操作菜单没有打开")
	}

	tt.CloseMenu()
	if tt.Menu() != nil {
		t.Fatal("关闭菜单后菜单仍未关闭")
	}
	tt.MoveTo(ui.Point{X: 5, Y: 5})
	tt.Frame()
	if _, ok := tt.Find("更多操作"); ok {
		t.Fatal("取消菜单且指针移出行后仍可命中更多操作按钮")
	}
}

// 本地 Git 仓库中文件、目录、不可编辑条目三类行的菜单分组顺序与分隔线均正确，无多余分隔线。
func TestFileManagerEntryMenuGroups(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "a.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatalf("write a.txt failed: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(workDir, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(workDir, "secret.env"), []byte("SECRET=1"), 0o644); err != nil {
		t.Fatalf("write secret.env failed: %v", err)
	}

	fake, _, tt := openFileManagerForTest(t)
	fake.SetThreadWorkDir(workDir)
	waitFor(t, tt, func() bool { return hasText(tt, "a.txt") && hasText(tt, "sub") && hasText(tt, "secret.env") })

	fileOpen := []string{"打开", "在右侧分栏打开"}
	if runtime.GOOS == "darwin" {
		fileOpen = append(fileOpen, "快速查看")
	}

	fileWant := append([]string{}, fileOpen...)
	fileWant = append(fileWant,
		"-", "在外部编辑器打开", "用默认应用打开", revealInFileManagerLabel(),
		"-", "引用到输入框", "复制路径", "复制相对路径",
		"-", "文件历史", "逐行追溯", "从 Git 中忽略",
		"-", "重命名…", "复制一份",
		"-", trashActionLabel()+"…",
	)

	dirWant := []string{
		"打开",
		"-", revealInFileManagerLabel(),
		"-", "引用到输入框", "复制路径", "复制相对路径",
		"-", "从 Git 中忽略",
		"-", "在此新建文件…", "在此新建文件夹…", "重命名…",
		"-", trashActionLabel() + "…",
	}

	protectedWant := append([]string{}, fileOpen...)
	protectedWant = append(protectedWant,
		"-", "在外部编辑器打开", "用默认应用打开", revealInFileManagerLabel(),
		"-", "引用到输入框", "复制路径", "复制相对路径",
		"-", "文件历史", "逐行追溯",
	)

	cases := []struct {
		name  string
		label string
		want  []string
	}{
		{name: "file", label: "a.txt", want: fileWant},
		{name: "dir", label: "sub", want: dirWant},
		{name: "protected", label: "secret.env", want: protectedWant},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tt.RightClick(tc.label); err != nil {
				t.Fatalf("right click %s failed: %v", tc.label, err)
			}
			got := tt.Menu()
			tt.CloseMenu()
			if len(got) == 0 {
				t.Fatalf("%s 菜单为空", tc.name)
			}
			if got[0] == "-" || got[len(got)-1] == "-" {
				t.Fatalf("%s 菜单不应以分隔线开头或结尾: %v", tc.name, got)
			}
			for i := 1; i < len(got); i++ {
				if got[i] == "-" && got[i-1] == "-" {
					t.Fatalf("%s 菜单出现连续分隔线: %v", tc.name, got)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Fatalf("%s 菜单 = %v，期望 %v", tc.name, got, tc.want)
			}
		})
	}
}
