package mcodeui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/git"
	"mcode/internal/testenv"
)

func TestChatHeaderRenameOnBlur(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitChatReady(t, tt)
	startHeaderTitleEdit(t, tt)
	tt.Type("失焦标题")
	if err := tt.Click("显示/隐藏侧边栏 " + shortcutDisplay("⌘B")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		calls := renameCallsOf(fake)
		return len(calls) == 1 && calls[0].Title == "失焦标题"
	})
}

func TestChatHeaderRenameOnThreadSwitch(t *testing.T) {
	fake := NewFakeClient()
	fake.threads["p1"] = append(fake.threads["p1"], Thread{ID: "t2", ProjectID: "p1", Title: "第二个会话"})
	s, root := buildRoot(fake)
	tt := ui.NewTester(root, 1000, 700)
	waitChatReady(t, tt)
	startHeaderTitleEdit(t, tt)
	tt.Type("切换前的标题")
	s.selectThread("t2")
	waitFor(t, tt, func() bool {
		calls := renameCallsOf(fake)
		return len(calls) == 1 && calls[0].ThreadID == "t1" && calls[0].Title == "切换前的标题"
	})
}

func TestChatHeaderGitRefreshOnOpen(t *testing.T) {
	fake := newGitFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	fake.mu.Lock()
	fake.gitState.Branches = append(fake.gitState.Branches, "new-branch")
	fake.mu.Unlock()
	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "new-branch") })
}

func TestChatHeaderGitRefreshAfterTurn(t *testing.T) {
	fake := newGitFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	fake.TriggerRunningUpdate("t1", true)
	fake.mu.Lock()
	fake.gitState.Branch = "agent-branch"
	fake.mu.Unlock()
	fake.TriggerRunningUpdate("t1", false)
	waitFor(t, tt, func() bool { return hasText(tt, "agent-branch") })
}

func TestChatHeaderGitLongMenuScrolls(t *testing.T) {
	fake := newGitFakeClient()
	for i := 0; i < 50; i++ {
		fake.gitState.Branches = append(fake.gitState.Branches, fmt.Sprintf("branch-%02d", i))
	}
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "branch-00") })
	scrollRect, ok := tt.Find("分支")
	if !ok {
		t.Fatal("缺少分支列表滚动区")
	}
	if scrollRect.H <= 0 || scrollRect.H > 480 {
		t.Fatalf("分支列表滚动区高度 = %v，期望在 (0, 480] 内", scrollRect.H)
	}
	if menuRect, ok := tt.Find("分支列表"); !ok || menuRect.Y+menuRect.H > 700 {
		t.Fatalf("分支列表高度越出窗口: ok=%v rect=%+v", ok, menuRect)
	}
	if lastBefore, ok := tt.Find("切换到分支 branch-49"); ok && lastBefore.Y+lastBefore.H <= scrollRect.Y+scrollRect.H+1 {
		t.Fatalf("未滚动前末端分支不应已在可视区: before=%+v scroll=%+v", lastBefore, scrollRect)
	}
	tt.Scroll(ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}, 0, 10000)
	tt.Frame()
	lastAfter, ok := tt.Find("切换到分支 branch-49")
	if !ok || lastAfter.H <= 0 || lastAfter.Y < scrollRect.Y-1 || lastAfter.Y+lastAfter.H > scrollRect.Y+scrollRect.H+1 {
		t.Fatalf("滚动到底后末端分支不可见: ok=%v after=%+v scroll=%+v", ok, lastAfter, scrollRect)
	}
	if err := tt.Click("搜索分支"); err != nil {
		t.Fatal(err)
	}
	tt.Type("branch-49")
	tt.Frame()
	if !hasText(tt, "branch-49") || hasText(tt, "branch-00") {
		t.Fatalf("搜索过滤失败: %q", tt.Texts())
	}
}

type failedHeaderClient struct{ *FakeClient }

func (failedHeaderClient) RenameThread(string, string) error {
	return errors.New("重命名被拒绝")
}

func (failedHeaderClient) GitCommit(context.Context, string, string) error {
	return errors.New("提交被拒绝")
}

func TestChatHeaderRenameFailureRollsBack(t *testing.T) {
	s, root := buildRoot(failedHeaderClient{NewFakeClient()})
	tt := ui.NewTester(root, 1000, 700)
	waitChatReady(t, tt)
	startHeaderTitleEdit(t, tt)
	tt.Type("失败的标题")
	tt.Key(0, ui.KeyEnter)
	hs := getChatHeaderState(s)
	waitFor(t, tt, func() bool {
		chatHeaderMu.Lock()
		idle := !hs.renameBusy
		chatHeaderMu.Unlock()
		return idle && hasText(tt, "测试会话1") && !hasText(tt, "失败的标题")
	})
}

func editingHeaderState(threadID string) *chatHeaderState {
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	for _, hs := range chatHeaderStates {
		if hs.editing && hs.editThreadID == threadID {
			return hs
		}
	}
	return nil
}

// renameCallsOf 获取假 Client 收到的 RenameThread 调用。
func renameCallsOf(fake *FakeClient) []renameCall {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]renameCall(nil), fake.renameCalls...)
}

// newGitFakeClient 返回带 Git 状态的假 Client：当前在主工作树的 feature/login 分支，有 2 个未提交变更。
func newGitFakeClient() *FakeClient {
	fake := NewFakeClient()
	fake.gitState = GitState{
		WorkDir:  "/repo",
		Branch:   "feature/login",
		Head:     "abc1234",
		Branches: []string{"feature/login", "main"},
		Worktrees: []GitWorktree{
			{Path: "/repo", Branch: "feature/login", Current: true},
			{Path: "/repo-wt/hotfix", Branch: "hotfix", Current: false},
		},
		Changes: 2,
	}
	return fake
}

func startHeaderTitleEdit(t *testing.T, tt *ui.Tester) *chatHeaderState {
	t.Helper()
	startHeaderTitleEditOf(t, tt, "测试会话1")
	return editingHeaderState("t1")
}

// startHeaderTitleEditOf 右键指定标题打开菜单并点击「重命名」进入编辑态。
func startHeaderTitleEditOf(t *testing.T, tt *ui.Tester, title string) {
	t.Helper()
	// 侧栏会话名先于异步选中完成出现，需等头部拖动区就绪再操作。
	waitFor(t, tt, func() bool { return hasText(tt, "会话标题拖动区") })
	if err := tt.RightClick("会话标题拖动区"); err != nil {
		t.Fatalf("right click title failed: %v", err)
	}
	if err := tt.ChooseMenuItem("重命名"); err != nil {
		t.Fatalf("choose rename in context menu failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("会话标题")
		return ok && editingHeaderState("t1") != nil
	})
	hs := editingHeaderState("t1")
	if hs.editTitle != title {
		t.Fatalf("title input not prefilled, got %q", hs.editTitle)
	}
	hs.editTitle = ""
	tt.Frame()
}

// 点标题、输入新标题、回车后 RenameThread 收到正确参数，界面乐观更新。
func TestChatHeaderRenameOnEnter(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitChatReady(t, tt)

	startHeaderTitleEdit(t, tt)
	tt.Type("新标题")
	tt.Key(0, ui.KeyEnter)

	waitFor(t, tt, func() bool {
		calls := renameCallsOf(fake)
		return len(calls) == 1 && calls[0].ThreadID == "t1" && calls[0].Title == "新标题"
	})
	waitFor(t, tt, func() bool { return hasText(tt, "新标题") })
	if _, ok := tt.Find("会话标题"); ok {
		t.Fatal("title input still visible after Enter")
	}
}

// 按 Esc 取消编辑，不调用 RenameThread。
func TestChatHeaderRenameEscapeCancels(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitChatReady(t, tt)

	startHeaderTitleEdit(t, tt)
	tt.Type("不会提交")
	tt.Key(0, ui.KeyEscape)

	waitFor(t, tt, func() bool {
		_, ok := tt.Find("会话标题")
		return !ok
	})
	tt.Frame()
	if calls := renameCallsOf(fake); len(calls) != 0 {
		t.Fatalf("RenameThread called after Escape: %+v", calls)
	}
	if !hasText(tt, "测试会话1") || hasText(tt, "不会提交") {
		t.Fatalf("title changed after Escape, texts: %q", tt.Texts())
	}
}

// 胶囊显示分支名，在分支浮层中切换后调用 GitCheckout 并刷新胶囊。
func TestChatHeaderGitCheckout(t *testing.T) {
	fake := newGitFakeClient()
	fake.gitState.Changes = 0
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("切换到分支 main"); return ok })
	if err := tt.Click("搜索分支"); err != nil {
		t.Fatal(err)
	}
	tt.Type("mai")
	tt.Frame()
	if _, ok := tt.Find("切换到分支 feature/login"); ok {
		t.Fatal("搜索未过滤分支")
	}
	if err := tt.Click("切换到分支 main"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		return len(fake.gitCheckoutCalls) == 1 && fake.gitCheckoutCalls[0] == "main"
	})
	waitFor(t, tt, func() bool { return hasText(tt, "main") && !hasText(tt, "feature/login") })
}

func TestChatHeaderGitNewBranch(t *testing.T) {
	fake := newGitFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { _, ok := tt.Find("搜索分支"); return ok })
	if err := tt.Click("搜索分支"); err != nil {
		t.Fatal(err)
	}
	tt.Type("feat/window")
	tt.Frame()
	if !hasText(tt, "新建分支 “feat/window”") {
		t.Fatalf("缺少新建项: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool {
		calls := fake.GitCreateBranchCalls()
		return len(calls) == 1 && calls[0] == [2]string{"t1", "feat/window"}
	})
	waitFor(t, tt, func() bool { return hasText(tt, "feat/window") })
}

func TestChatHeaderCopyTitle(t *testing.T) {
	fake := NewFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(s.close)
	tt := ui.NewTester(root, 1000, 700)
	waitChatReady(t, tt)

	// 首帧之后标题栏还会异步补入 Git、用量、Swarm 等控件，布局未稳定就点击会按上一帧的坐标点空。
	// 等标题拖动区的位置连续几帧不变再点（整包运行时其它用例的残留异步会放大这种抖动）。
	var prev ui.Rect
	stable := 0
	waitFor(t, tt, func() bool {
		r, ok := tt.Find("会话标题拖动区")
		if !ok {
			prev, stable = ui.Rect{}, 0
			return false
		}
		if r == prev {
			stable++
		} else {
			prev, stable = r, 1
		}
		return stable >= 3
	})

	if err := tt.RightClick("会话标题拖动区"); err != nil {
		t.Fatalf("right click title failed: %v", err)
	}
	if err := tt.ChooseMenuItem("复制名称"); err != nil {
		t.Fatalf("copy title failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return tt.Clipboard() == "测试会话1" && hasText(tt, "已复制会话名称")
	})
}

// 右键标题打开菜单，菜单里的「重命名」进入编辑态，单击不会打开菜单。
func TestChatHeaderTitleContextMenuRename(t *testing.T) {
	fake := NewFakeClient()
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "会话标题拖动区") })

	if err := tt.RightClick("会话标题拖动区"); err != nil {
		t.Fatalf("right click title failed: %v", err)
	}
	menu := tt.Menu()
	want := []string{"复制名称", "在侧栏定位", "重命名"}
	if fmt.Sprint(menu) != fmt.Sprint(want) {
		t.Fatalf("context menu = %+v, want %+v", menu, want)
	}
	if err := tt.ChooseMenuItem("重命名"); err != nil {
		t.Fatalf("choose rename failed: %v", err)
	}
	waitFor(t, tt, func() bool { return editingHeaderState("t1") != nil })
	tt.Command("selectAll")
	tt.Type("右键改名")
	tt.Key(0, ui.KeyEnter)
	waitFor(t, tt, func() bool {
		calls := renameCallsOf(fake)
		return len(calls) == 1 && calls[0].Title == "右键改名"
	})
}

func TestNormalizeGitRemoteURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
	}{
		// SSH 规范 (SCP-like)
		{
			name: "ssh standard github",
			raw:  "git@github.com:owner/repo.git",
			want: "https://github.com/owner/repo",
		},
		{
			name: "ssh without git extension",
			raw:  "git@github.com:owner/repo",
			want: "https://github.com/owner/repo",
		},
		// HTTPS 规范
		{
			name: "https standard github",
			raw:  "https://github.com/owner/repo.git",
			want: "https://github.com/owner/repo",
		},
		{
			name: "https without git extension",
			raw:  "https://github.com/owner/repo",
			want: "https://github.com/owner/repo",
		},
		{
			name: "http normalized to https",
			raw:  "http://github.com/owner/repo.git",
			want: "https://github.com/owner/repo",
		},
		// GitLab 子组 (Subgroups)
		{
			name: "gitlab ssh single subgroup",
			raw:  "git@gitlab.com:group/subgroup/repo.git",
			want: "https://gitlab.com/group/subgroup/repo",
		},
		{
			name: "gitlab ssh deep nested subgroups",
			raw:  "git@gitlab.com:org/dept/team/project.git",
			want: "https://gitlab.com/org/dept/team/project",
		},
		{
			name: "gitlab https nested subgroups",
			raw:  "https://gitlab.com/org/dept/team/project.git",
			want: "https://gitlab.com/org/dept/team/project",
		},
		// 非标准主机与私有自建服务
		{
			name: "non standard host ssh",
			raw:  "git@git.company.internal:team/project.git",
			want: "https://git.company.internal/team/project",
		},
		{
			name: "non standard host https",
			raw:  "https://code.internal.net/engineering/core-service.git",
			want: "https://code.internal.net/engineering/core-service",
		},
		{
			name: "ssh protocol with port",
			raw:  "ssh://git@git.company.internal:2222/team/project.git",
			want: "https://git.company.internal/team/project",
		},
		{
			name: "ssh protocol without port",
			raw:  "ssh://git@custom.host/group/repo.git",
			want: "https://custom.host/group/repo",
		},
		// 边界情况
		{
			name: "empty url",
			raw:  "",
			want: "",
		},
		{
			name: "whitespace url",
			raw:  "  git@github.com:foo/bar.git \n",
			want: "https://github.com/foo/bar",
		},
		{
			name: "invalid url",
			raw:  "invalid-remote-format",
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeGitRemoteURL(tt.raw)
			if got != tt.want {
				t.Errorf("normalizeGitRemoteURL(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestGitPullRequestURL(t *testing.T) {
	tests := []struct {
		name    string
		repoURL string
		branch  string
		want    string
	}{
		{
			name:    "github simple branch",
			repoURL: "https://github.com/owner/repo",
			branch:  "main",
			want:    "https://github.com/owner/repo/compare/main?expand=1",
		},
		{
			name:    "github feature branch with slash",
			repoURL: "https://github.com/owner/repo",
			branch:  "feature/login",
			want:    "https://github.com/owner/repo/compare/feature/login?expand=1",
		},
		{
			name:    "github repo url with trailing slash",
			repoURL: "https://github.com/owner/repo/",
			branch:  "fix-123",
			want:    "https://github.com/owner/repo/compare/fix-123?expand=1",
		},
		{
			name:    "gitlab simple branch",
			repoURL: "https://gitlab.com/group/subgroup/repo",
			branch:  "main",
			want:    "https://gitlab.com/group/subgroup/repo/-/merge_requests/new?merge_request[source_branch]=main",
		},
		{
			name:    "gitlab branch with slash query escaped",
			repoURL: "https://gitlab.com/group/subgroup/repo",
			branch:  "feature/login",
			want:    "https://gitlab.com/group/subgroup/repo/-/merge_requests/new?merge_request[source_branch]=feature%2Flogin",
		},
		{
			name:    "gitlab self hosted instance",
			repoURL: "https://gitlab.company.internal/dept/project",
			branch:  "feature/oauth",
			want:    "https://gitlab.company.internal/dept/project/-/merge_requests/new?merge_request[source_branch]=feature%2Foauth",
		},
		{
			name:    "empty branch",
			repoURL: "https://github.com/owner/repo",
			branch:  "",
			want:    "",
		},
		{
			name:    "empty repo url",
			repoURL: "",
			branch:  "main",
			want:    "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := gitPullRequestURL(tt.repoURL, tt.branch)
			if got != tt.want {
				t.Errorf("gitPullRequestURL(%q, %q) = %q, want %q", tt.repoURL, tt.branch, got, tt.want)
			}
		})
	}
}

// ---------------------------------------------------------------------------
// 标题栏项目动作：权限模式胶囊、在其它应用中打开、脚本菜单与手动推送
// ---------------------------------------------------------------------------

// triggerAutoMergeCallsOf 获取假 Client 收到的 TriggerAutoMerge 调用。
func triggerAutoMergeCallsOf(fake *FakeClient) []string {
	fake.mu.Lock()
	defer fake.mu.Unlock()
	return append([]string(nil), fake.triggerAutoMergeCalls...)
}

// pushBusyOf 读取头部状态上的 pushBusy 标志。
func pushBusyOf(s *chatState) bool {
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	hs := chatHeaderStates[s]
	return hs != nil && hs.pushBusy
}

// detectOpenInApps：访达始终第一项，其余按固定顺序只保留已安装的应用。
func TestDetectOpenInApps(t *testing.T) {
	origGOOS := openInGOOS
	defer func() { openInGOOS = origGOOS }()
	openInGOOS = "darwin"

	testenv.TempHome(t)

	installed := map[string]bool{
		"/Applications/Cursor.app":       true,
		"/Applications/Sublime Text.app": true,
	}
	got := detectOpenInApps(func(path string) bool { return installed[path] })
	want := []openInApp{
		{Name: "访达"},
		{Name: "Cursor", AppPath: "/Applications/Cursor.app"},
		{Name: "Sublime Text", AppPath: "/Applications/Sublime Text.app"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detectOpenInApps = %+v, want %+v", got, want)
	}

	// 一个都没装：只有访达
	if got := detectOpenInApps(func(string) bool { return false }); len(got) != 1 || got[0].Name != "访达" {
		t.Fatalf("没有已安装应用时应只返回访达, got %+v", got)
	}
	// statFn 为 nil 时同样只有访达
	if got := detectOpenInApps(nil); len(got) != 1 || got[0].Name != "访达" {
		t.Fatalf("statFn 为 nil 时应只返回访达, got %+v", got)
	}
}

// Windows 上的打开方式：资源管理器第一项，按 exe 路径检测，启动时不再调用 open。
func TestOpenInWindows(t *testing.T) {
	origGOOS := openInGOOS
	defer func() { openInGOOS = origGOOS }()
	origRunner := openInRunner
	defer func() { openInRunner = origRunner }()
	origLaunch := openInLaunchRunner
	defer func() { openInLaunchRunner = origLaunch }()
	origStat := openInStatFn
	defer func() { openInStatFn = origStat }()

	openInGOOS = "windows"
	localAppData := filepath.Join("C:", "Users", "me", "AppData", "Local")
	programFiles := filepath.Join("C:", "Program Files")
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("ProgramFiles", programFiles)

	var launches [][]string
	openInLaunchRunner = func(exePath string, args ...string) error {
		launches = append(launches, append([]string{exePath}, args...))
		return nil
	}
	var opens [][]string
	openInRunner = func(args ...string) error {
		opens = append(opens, append([]string(nil), args...))
		return nil
	}
	openInStatFn = func(string) bool { return false }

	// 检测：资源管理器第一项，已安装的 exe 按固定顺序列出
	cursorPath := filepath.Join(localAppData, "Programs", "cursor", "Cursor.exe")
	sublimePath := filepath.Join(programFiles, "Sublime Text", "sublime_text.exe")
	installed := map[string]bool{cursorPath: true, sublimePath: true}
	got := detectOpenInApps(func(path string) bool { return installed[path] })
	want := []openInApp{
		{Name: "资源管理器"},
		{Name: "Cursor", AppPath: cursorPath},
		{Name: "Sublime Text", AppPath: sublimePath},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("detectOpenInApps(windows) = %+v, want %+v", got, want)
	}
	// 一个都没装：只有资源管理器
	if got := detectOpenInApps(func(string) bool { return false }); len(got) != 1 || got[0].Name != "资源管理器" {
		t.Fatalf("windows 没有已安装应用时应只返回资源管理器, got %+v", got)
	}

	// 资源管理器：explorer.exe <dir>
	openInWithApp(openInApp{Name: "资源管理器"}, `C:\repo`)
	// 应用：直接启动可执行文件
	openInWithApp(openInApp{Name: "Cursor", AppPath: cursorPath}, `C:\repo`)
	// 路径不是可执行文件且不存在：退回资源管理器
	openInWithApp(openInApp{Name: "旧应用", AppPath: `C:\Tools\Old.app`}, `C:\repo`)

	wantLaunches := [][]string{
		{"explorer.exe", `C:\repo`},
		{cursorPath, `C:\repo`},
		{"explorer.exe", `C:\repo`},
	}
	if !reflect.DeepEqual(launches, wantLaunches) {
		t.Fatalf("windows 启动参数 = %+v, want %+v", launches, wantLaunches)
	}
	if len(opens) != 0 {
		t.Fatalf("windows 上不应调用 open, got %+v", opens)
	}
}

func TestHeaderOpenInSkipsAppStatWhileClosed(t *testing.T) {
	testenv.TempHome(t)
	origGOOS := openInGOOS
	openInGOOS = "darwin"
	t.Cleanup(func() { openInGOOS = origGOOS })
	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(s.close)
	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.cfg.Workbench.OpenInApps = []config.OpenInAppConfig{{Name: "Cursor", AppPath: "/Applications/Cursor.app", Enabled: true}}
	setChatSettings(s, st)
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	origStat := openInStatFn
	t.Cleanup(func() { openInStatFn = origStat })
	var stats atomic.Int32
	openInStatFn = func(path string) bool {
		stats.Add(1)
		return path == "/Applications/Cursor.app"
	}
	tt.Frame()
	if got := stats.Load(); got != 0 {
		t.Fatalf("菜单关闭时检测应用 %d 次，期望 0 次", got)
	}
	if err := tt.Click("在其它应用中打开"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return stats.Load() > 0 && hasText(tt, "Cursor") })
}

// 打开方式菜单：点访达传目录，点应用传 -a 加应用路径，复制路径写入剪贴板并 toast。
func TestChatHeaderOpenInMenu(t *testing.T) {
	origGOOS := openInGOOS
	defer func() { openInGOOS = origGOOS }()
	openInGOOS = "darwin"

	testenv.TempHome(t)

	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(s.close)
	// 默认打开方式列表在包初始化时按宿主编译平台确定，测试显式给出 macOS 的应用，
	// 以便在任意平台验证「open -a」分支。
	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.cfg.Workbench.OpenInApps = []config.OpenInAppConfig{{Name: "Cursor", AppPath: "/Applications/Cursor.app", Enabled: true}}
	setChatSettings(s, st)
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	origRunner := openInRunner
	defer func() { openInRunner = origRunner }()
	origStat := openInStatFn
	defer func() { openInStatFn = origStat }()

	var calls [][]string
	openInRunner = func(args ...string) error {
		calls = append(calls, append([]string(nil), args...))
		return nil
	}
	openInStatFn = func(path string) bool { return path == "/Applications/Cursor.app" }

	if err := tt.Click("在其它应用中打开"); err != nil {
		t.Fatalf("click open-in button failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("访达")
		return ok && hasText(tt, "Cursor")
	})
	if !hasText(tt, "访达") || !hasText(tt, "Cursor") {
		t.Fatalf("打开方式列表不完整, texts: %q", tt.Texts())
	}

	// 访达：open <dir>
	if err := tt.Click("访达"); err != nil {
		t.Fatalf("click 访达 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(calls) == 1 })
	if !reflect.DeepEqual(calls[0], []string{"/repo"}) {
		t.Fatalf("访达打开参数 = %q, want [%q]", calls[0], "/repo")
	}

	// 其它应用：open -a <app> <dir>
	if err := tt.Click("在其它应用中打开"); err != nil {
		t.Fatalf("reopen open-in button failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("Cursor")
		return ok
	})
	if err := tt.Click("Cursor"); err != nil {
		t.Fatalf("click Cursor failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(calls) == 2 })
	if !reflect.DeepEqual(calls[1], []string{"-a", "/Applications/Cursor.app", "/repo"}) {
		t.Fatalf("Cursor 打开参数 = %q", calls[1])
	}

	// 复制路径
	if err := tt.Click("在其它应用中打开"); err != nil {
		t.Fatalf("reopen open-in button failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("复制路径")
		return ok
	})
	if err := tt.Click("复制路径"); err != nil {
		t.Fatalf("click 复制路径 failed: %v", err)
	}
	waitFor(t, tt, func() bool { return tt.Clipboard() == "/repo" })
	waitFor(t, tt, func() bool { return hasText(tt, "已复制路径") })
}

// 会话总 token 不再出现在标题栏（改为时间线底部的 session usage 行）。
func TestChatHeaderOmitsSessionTokenTotal(t *testing.T) {
	fake := NewFakeClient()
	fake.SetThreadUsage("t1", ThreadUsage{Total: TokenUsage{Input: 3700, Output: 956, Cached: 8400}})
	tt := ui.NewTester(Root(fake), 1000, 700)
	waitChatReady(t, tt)
	tt.Frame()
	if hasText(tt, "本会话 共") {
		t.Fatalf("标题栏不应再显示会话总 token: %q", tt.Texts())
	}
}

// 执行命令菜单：有项目工作目录就显示按钮，无脚本时菜单给出空状态与「添加脚本…」入口；
// loadHeaderScripts 把 fake 返回的脚本缓存在头部状态里，菜单会列出脚本：只有 package.json 脚本时
// 仍是「添加脚本…」，有项目脚本时改为「编辑脚本…」并排在 package 脚本之前。
func TestChatHeaderScriptsMenu(t *testing.T) {
	testenv.TempHome(t)

	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("运行项目脚本")
		return ok
	})

	// 没有脚本时按钮仍显示，菜单内是空状态与添加入口
	if err := tt.Click("运行项目脚本"); err != nil {
		t.Fatalf("click scripts button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "添加脚本…") })
	if !hasText(tt, "暂无可用脚本") {
		t.Fatalf("没有脚本时菜单应显示空状态, texts: %q", tt.Texts())
	}
	if err := tt.Click("添加脚本…"); err != nil {
		t.Fatalf("click add-script item failed: %v", err)
	}
	// 「添加脚本…」改为在应用内弹窗里编辑，不再跳设置页
	waitFor(t, tt, func() bool { return hasText(tt, "项目脚本") })
	if err := tt.Click("取消脚本编辑"); err != nil {
		t.Fatalf("close scripts sheet failed: %v", err)
	}

	fake.SetScripts([]Script{{Name: "dev", Command: "npm run dev", Runner: "npm"}})
	s.loadHeaderScripts("t1")
	waitFor(t, tt, func() bool {
		chatHeaderMu.Lock()
		defer chatHeaderMu.Unlock()
		hs := chatHeaderStates[s]
		return hs != nil && len(hs.scripts["t1"]) == 1 && hs.scripts["t1"][0].Name == "dev"
	})
	if err := tt.Click("运行项目脚本"); err != nil {
		t.Fatalf("reopen scripts button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "npm run dev") })
	// 只有 package.json 脚本时仍给「添加脚本…」入口：它只负责维护项目脚本。
	if !hasText(tt, "添加脚本…") {
		t.Fatalf("只有 package 脚本时菜单应显示「添加脚本…」, texts: %q", tt.Texts())
	}
	if hasText(tt, "编辑脚本…") {
		t.Fatalf("没有项目脚本时不应显示「编辑脚本…」, texts: %q", tt.Texts())
	}
	if hasText(tt, "暂无可用脚本") {
		t.Fatalf("有脚本时不应显示空状态, texts: %q", tt.Texts())
	}

	// 加一个项目脚本后改为「编辑脚本…」，且菜单里项目脚本排在 package 脚本前面。
	if err := fake.SetProjectScripts(context.Background(), "t1", []ProjectScript{{Name: "lint", Command: "make lint"}}); err != nil {
		t.Fatalf("set project scripts failed: %v", err)
	}
	s.loadHeaderScripts("t1")
	waitFor(t, tt, func() bool {
		chatHeaderMu.Lock()
		defer chatHeaderMu.Unlock()
		hs := chatHeaderStates[s]
		return hs != nil && len(hs.scripts["t1"]) == 2
	})
	waitFor(t, tt, func() bool { return hasText(tt, "lint") && hasText(tt, "编辑脚本…") })
	if !hasText(tt, "make lint") {
		t.Fatalf("菜单应显示项目脚本命令, texts: %q", tt.Texts())
	}
	if hasText(tt, "添加脚本…") {
		t.Fatalf("有项目脚本时不再显示「添加脚本…」, texts: %q", tt.Texts())
	}
	lintIdx, devIdx := -1, -1
	texts := tt.Texts()
	for i, txt := range texts {
		switch txt {
		case "lint":
			if lintIdx < 0 {
				lintIdx = i
			}
		case "dev":
			if devIdx < 0 {
				devIdx = i
			}
		}
	}
	if lintIdx < 0 || devIdx < 0 || lintIdx > devIdx {
		t.Fatalf("项目脚本应排在 package 脚本之前, lint 下标=%d dev 下标=%d texts: %q", lintIdx, devIdx, texts)
	}
}

func TestChatHeaderScriptsMenuScroll(t *testing.T) {
	testenv.TempHome(t)

	fake := newGitFakeClient()
	scripts := make([]Script, 30)
	for i := range scripts {
		name := fmt.Sprintf("script-%02d", i)
		scripts[i] = Script{Name: name, Command: "echo " + name, Runner: "npm"}
	}
	fake.SetScripts(scripts)

	s, root := buildRoot(fake)
	tt := ui.NewTesterWith(root, 1200, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("运行项目脚本")
		return ok
	})

	s.loadHeaderScripts("t1")
	waitFor(t, tt, func() bool {
		chatHeaderMu.Lock()
		defer chatHeaderMu.Unlock()
		hs := chatHeaderStates[s]
		return hs != nil && len(hs.scripts["t1"]) == 30
	})

	if err := tt.Click("运行项目脚本"); err != nil {
		t.Fatalf("打开脚本菜单失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "全部脚本（30）") })

	if err := tt.Click("全部脚本（30）"); err != nil {
		t.Fatalf("展开全部脚本失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "script-29") })

	scrollRect, ok := tt.Find("chat-header-scripts-scroll")
	if !ok {
		t.Fatal("缺少脚本菜单滚动区 chat-header-scripts-scroll")
	}
	if scrollRect.H <= 0 || scrollRect.H > 360 {
		t.Fatalf("滚动区高度 = %v，期望在 (0, 360] 内", scrollRect.H)
	}
	cardRect, ok := tt.Find("chat-header-scripts-menu-unified")
	if !ok {
		t.Fatal("找不到脚本菜单卡片")
	}
	maxCardHeight := 360 + 2*Space1 + 2*Hairline
	if cardRect.H <= 0 || cardRect.H > maxCardHeight {
		t.Fatalf("浮层高度 = %v，超过上限 %v", cardRect.H, maxCardHeight)
	}

	if err := tt.Click("script-29"); err == nil {
		t.Fatal("未滚动前最后一个脚本不应可直接点击")
	}
	tt.Scroll(ui.Point{X: scrollRect.X + scrollRect.W/2, Y: scrollRect.Y + scrollRect.H/2}, 0, 10000)
	tt.Frame()
	lastRect, ok := tt.Find("script-29")
	if !ok || lastRect.H <= 0 {
		t.Fatalf("滚动到底后最后一个脚本不可见: ok=%v rect=%+v", ok, lastRect)
	}
}

// 右侧动作按钮不再套胶囊底板和分隔线：有项目工作目录时直接平铺显示「在其它应用中打开」与「运行项目脚本」，
// 没有工作目录时两个按钮都隐藏。
func TestChatHeaderActionGroupDivider(t *testing.T) {
	testenv.TempHome(t)

	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("在其它应用中打开")
		return ok
	})
	openInRect, ok := tt.Find("在其它应用中打开")
	if !ok {
		t.Fatal("缺少「在其它应用中打开」按钮")
	}
	scriptsRect, ok := tt.Find("运行项目脚本")
	if !ok {
		t.Fatal("缺少「运行项目脚本」按钮")
	}
	if openInRect.W != ControlMD || openInRect.H != ControlMD {
		t.Fatalf("「在其它应用中打开」尺寸 = %v×%v，期望 %v×%v", openInRect.W, openInRect.H, ControlMD, ControlMD)
	}
	if scriptsRect.W != ControlMD || scriptsRect.H != ControlMD {
		t.Fatalf("「运行项目脚本」尺寸 = %v×%v，期望 %v×%v", scriptsRect.W, scriptsRect.H, ControlMD, ControlMD)
	}
	if !s.headerScriptsButtonVisible("t1") {
		t.Fatal("有项目工作目录时应显示执行命令按钮")
	}
	if s.headerScriptsButtonVisible("") || s.headerScriptsButtonVisible("missing") {
		t.Fatal("没有项目工作目录时不应显示执行命令按钮")
	}
}

// 非 Git 项目只隐藏 Git 相关控件：只要有工作目录，打开方式与执行命令按钮照常显示。
func TestChatHeaderNonGitProjectKeepsOpenInAndScripts(t *testing.T) {
	testenv.TempHome(t)
	fake := NewFakeClient()
	fake.SetThreadWorkDir("/path/to/test")
	_, root := buildRoot(fake)
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("在其它应用中打开")
		return ok
	})
	if _, ok := tt.Find("运行项目脚本"); !ok {
		t.Fatal("非 Git 会话有工作目录时应显示执行命令按钮")
	}
	if _, ok := tt.Find("Git 面板"); ok {
		t.Fatal("非 Git 会话不应显示分支胶囊")
	}
	if _, ok := tt.Find("切换分支与同步"); ok {
		t.Fatal("非 Git 会话不应显示分支胶囊")
	}
	if _, ok := tt.Find("提交与推送"); ok {
		t.Fatal("非 Git 会话不应显示提交按钮")
	}
}

type delayedPushPRClient struct {
	*FakeClient
	release chan struct{}
}

func (f *delayedPushPRClient) TriggerAutoMerge(ctx context.Context, leadThreadID string) error {
	f.mu.Lock()
	f.triggerAutoMergeCalls = append(f.triggerAutoMergeCalls, leadThreadID)
	f.mu.Unlock()
	<-f.release
	return nil
}

// Git 面板的「推送并创建 PR」先显示确认区，确认后用当前会话 ID 调 TriggerAutoMerge，执行中不重复调用。
func TestChatHeaderManualPushPR(t *testing.T) {
	testenv.TempHome(t)

	client := &delayedPushPRClient{
		FakeClient: newGitFakeClient(),
		release:    make(chan struct{}),
	}
	s, root := buildRoot(client)
	tt := ui.NewTester(root, 1000, 700)
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(client.release) }) }
	defer release()

	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	swarmPanelMu.Lock()
	swarmPanelStates[s] = &swarmPanelState{state: SwarmState{LeadThreadID: "t1", Bees: []SwarmBee{{Status: "completed"}}}}
	swarmPanelMu.Unlock()
	ps := getGitPaneState(s)
	ps.mu.Lock()
	ps.state = s.headerGitState("t1")
	ps.mu.Unlock()
	tt = ui.NewTester(func() {
		bindGitPaneUIContext(s, ui.Current())
		renderGitPaneToolbar(s, ps, ui.NewSignal[float32](600))
	}, 1000, 700)
	if err := tt.Click("Git 更多操作"); err != nil {
		t.Fatalf("click commit button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "合并子代理改动（PR）") })
	if err := tt.Click("合并子代理改动（PR）"); err != nil {
		t.Fatalf("click push-pr failed: %v", err)
	}
	// 点击后先在菜单内弹出确认区，确认后才推送
	waitFor(t, tt, func() bool { return hasText(tt, "确认合并") })
	if calls := triggerAutoMergeCallsOf(client.FakeClient); len(calls) != 0 {
		t.Fatalf("确认前不应触发推送, calls=%v", calls)
	}
	if err := tt.Click("确认合并"); err != nil {
		t.Fatalf("click push-pr confirm failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(triggerAutoMergeCallsOf(client.FakeClient)) == 1 })
	if got := triggerAutoMergeCallsOf(client.FakeClient)[0]; got != "t1" {
		t.Fatalf("TriggerAutoMerge lead = %q, want t1", got)
	}

	tt.Frame()
	if !pushConfirmOf(s) {
		t.Fatal("执行中确认区应保持打开")
	}
	if node, ok := tt.AccessNamed("确认合并"); !ok || !node.Disabled {
		t.Fatalf("执行中确认按钮应禁用：%+v", node)
	}
	if node, ok := tt.AccessNamed("取消"); !ok || !node.Disabled {
		t.Fatalf("执行中取消按钮应禁用：%+v", node)
	}

	// 执行中（尚未返回）再触发不会重复调用
	s.triggerManualPushPR("t1")
	tt.Frame()
	if n := len(triggerAutoMergeCallsOf(client.FakeClient)); n != 1 {
		t.Fatalf("执行中重复触发, calls=%d", n)
	}
	if !pushBusyOf(s) {
		t.Fatal("执行中 pushBusy 应为 true")
	}

	// 完成后可以再次触发
	release()
	waitFor(t, tt, func() bool { return !pushBusyOf(s) })
	if pushConfirmOf(s) {
		t.Fatal("完成后确认区应关闭")
	}
	s.triggerManualPushPR("t1")
	waitFor(t, tt, func() bool { return len(triggerAutoMergeCallsOf(client.FakeClient)) == 2 })
	waitFor(t, tt, func() bool { return !pushBusyOf(s) })
}

// Swarm bee 会话里的手动推送用 swarmTargetLeadID 返回的 lead ID。
func TestChatHeaderManualPushPRUsesSwarmLeadID(t *testing.T) {
	testenv.TempHome(t)

	fake := newGitFakeClient()
	fake.SetSwarmState("t1", SwarmState{LeadThreadID: "t9", Available: true, Enabled: true})
	s, root := buildRoot(fake)
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	s.loadSwarm("t1")
	waitFor(t, tt, func() bool { return s.swarmTargetLeadID() == "t9" })

	swarmPanelMu.Lock()
	swarmPanelStates[s] = &swarmPanelState{state: SwarmState{LeadThreadID: "t1", Bees: []SwarmBee{{Status: "completed"}}}}
	swarmPanelMu.Unlock()
	ps := getGitPaneState(s)
	ps.mu.Lock()
	ps.state = s.headerGitState("t1")
	ps.mu.Unlock()
	tt = ui.NewTester(func() {
		bindGitPaneUIContext(s, ui.Current())
		renderGitPaneToolbar(s, ps, ui.NewSignal[float32](600))
	}, 1000, 700)
	if err := tt.Click("Git 更多操作"); err != nil {
		t.Fatalf("click commit button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "合并子代理改动（PR）") })
	if err := tt.Click("合并子代理改动（PR）"); err != nil {
		t.Fatalf("click push-pr failed: %v", err)
	}
	// 点击后先在菜单内弹出确认区，确认后才推送
	swarmPanelMu.Lock()
	swarmPanelStates[s].loadedFor = "t1"
	swarmPanelStates[s].state.LeadThreadID = "t9"
	swarmPanelMu.Unlock()
	waitFor(t, tt, func() bool { return hasText(tt, "确认合并") })
	if err := tt.Click("确认合并"); err != nil {
		t.Fatalf("click push-pr confirm failed: %v", err)
	}
	waitFor(t, tt, func() bool { return len(triggerAutoMergeCallsOf(fake)) == 1 })
	if got := triggerAutoMergeCallsOf(fake)[0]; got != "t9" {
		t.Fatalf("TriggerAutoMerge lead = %q, want t9", got)
	}
}

// 二次确认流程的进入与取消都不触发推送。
func TestChatHeaderPushPRConfirm(t *testing.T) {
	fake := NewFakeClient()
	s := newChatState(fake)

	if pushConfirmOf(s) {
		t.Fatal("pushConfirm 初始应为 false")
	}
	s.requestPushPRConfirm()
	if !pushConfirmOf(s) {
		t.Fatal("requestPushPRConfirm 后 pushConfirm 应为 true")
	}
	if calls := triggerAutoMergeCallsOf(fake); len(calls) != 0 {
		t.Fatalf("确认前不应触发推送, calls=%v", calls)
	}
	s.cancelPushPRConfirm()
	if pushConfirmOf(s) {
		t.Fatal("cancelPushPRConfirm 后 pushConfirm 应为 false")
	}
	if calls := triggerAutoMergeCallsOf(fake); len(calls) != 0 {
		t.Fatalf("取消后不应触发推送, calls=%v", calls)
	}
}

// pushConfirmOf 读取头部状态上的 pushConfirm 标志。
func pushConfirmOf(s *chatState) bool {
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	hs := chatHeaderStates[s]
	return hs != nil && hs.pushConfirm
}

// headerParentThread 依据 Swarm 面板状态判定父会话（lead）并从会话列表取标题。
func TestChatHeaderParentThread(t *testing.T) {
	s := newChatState(NewFakeClient())
	s.selectedThreadID = "bee1"
	s.threads = []Thread{
		{ID: "bee1", Title: "子会话"},
		{ID: "lead1", Title: "主会话 A"},
	}
	hp := getSwarmPanelState(s)

	// 面板状态不是为当前会话加载的：不算父会话
	hp.loadedFor = "other"
	hp.state.LeadThreadID = "lead1"
	if parent, ok := s.headerParentThread(); ok {
		t.Fatalf("面板未加载时不应返回父会话, parent=%+v", parent)
	}

	// 已加载且 lead 与选中会话不同：返回 lead 对应的 Thread
	hp.loadedFor = "bee1"
	parent, ok := s.headerParentThread()
	if !ok || parent.ID != "lead1" || parent.Title != "主会话 A" {
		t.Fatalf("parent=%+v ok=%v, want lead1/主会话 A", parent, ok)
	}

	// lead 等于选中会话：不算父会话
	hp.state.LeadThreadID = "bee1"
	if parent, ok := s.headerParentThread(); ok {
		t.Fatalf("lead 等于选中会话时不应返回父会话, parent=%+v", parent)
	}

	// lead 不在本地会话列表：用标题「主会话」兜底
	hp.state.LeadThreadID = "lead2"
	parent, ok = s.headerParentThread()
	if !ok || parent.ID != "lead2" || parent.Title != "主会话" {
		t.Fatalf("兜底 parent=%+v ok=%v, want lead2/主会话", parent, ok)
	}
}

// 脚本拉取失败后按指数退避，不再按帧重试：失败后写入重试时间戳，退避期内 loadHeaderScripts
// 直接返回（scriptsSeq 不递增），退避到期后才允许再发起，成功后清空失败记录。
func TestChatHeaderScripts_RetryBackoff(t *testing.T) {
	if got := headerScriptsRetryDelay(1); got != 2*time.Second {
		t.Fatalf("首次失败应退避 2s，got %v", got)
	}
	if got := headerScriptsRetryDelay(2); got != 4*time.Second {
		t.Fatalf("连续第二次失败应退避 4s，got %v", got)
	}
	if got := headerScriptsRetryDelay(10); got != headerScriptsRetryMax {
		t.Fatalf("退避应封顶 %v，got %v", headerScriptsRetryMax, got)
	}

	fake := NewFakeClient()
	fake.SetScriptsErr(errors.New("boom"))
	s := newChatState(fake)
	snapshot := func() (seq uint64, failures int, retryAt time.Time) {
		hs := getChatHeaderState(s)
		chatHeaderMu.Lock()
		defer chatHeaderMu.Unlock()
		return hs.scriptsSeq["t1"], hs.scriptsFailures["t1"], hs.scriptsRetryAt["t1"]
	}
	// waitHeader 轮询头部状态直到 cond 成立；返回最后一次快照。
	waitHeader := func(desc string, cond func(seq uint64, failures int, retryAt time.Time) bool) (uint64, int, time.Time) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for {
			seq, failures, retryAt := snapshot()
			if cond(seq, failures, retryAt) {
				return seq, failures, retryAt
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s：超时未达成，seq=%d failures=%d retryAt=%v", desc, seq, failures, retryAt)
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	// expireScriptsRetry 把退避时间推到过去，模拟退避到期。
	expireScriptsRetry := func() {
		hs := getChatHeaderState(s)
		chatHeaderMu.Lock()
		hs.scriptsRetryAt["t1"] = time.Now().Add(-time.Second)
		chatHeaderMu.Unlock()
	}

	hasCachedScripts := func() bool {
		hs := getChatHeaderState(s)
		chatHeaderMu.Lock()
		defer chatHeaderMu.Unlock()
		_, ok := hs.scripts["t1"]
		return ok
	}

	s.loadHeaderScripts("t1")
	waitHeader("首次失败应记录退避时间", func(seq uint64, failures int, retryAt time.Time) bool {
		return seq == 1 && failures == 1 && !retryAt.IsZero()
	})
	if hasCachedScripts() {
		t.Fatal("失败时不应缓存脚本列表")
	}

	// 退避期内再调用不应发起新的拉取（只增 scriptsSeq 表示真正发起了请求）
	s.loadHeaderScripts("t1")
	if seq, _, _ := snapshot(); seq != 1 {
		t.Fatalf("退避期内不应重新拉取脚本，scriptsSeq=%d", seq)
	}

	// 退避到期后允许再试，且连续失败计数递增
	expireScriptsRetry()
	s.loadHeaderScripts("t1")
	waitHeader("退避到期后应重新拉取并再次失败", func(seq uint64, failures int, retryAt time.Time) bool {
		return seq == 2 && failures == 2 && !retryAt.IsZero()
	})

	// 成功后清空失败记录与退避时间
	fake.SetScriptsErr(nil)
	fake.SetScripts([]Script{{Name: "dev", Command: "npm run dev"}})
	expireScriptsRetry()
	s.loadHeaderScripts("t1")
	waitHeader("成功后应清除退避记录", func(seq uint64, failures int, retryAt time.Time) bool {
		return failures == 0 && retryAt.IsZero()
	})
	if got := len(scriptsOf(s, "t1")); got != 1 {
		t.Fatalf("成功后应缓存 1 个脚本，got %d", got)
	}
}

// scriptsOf 在锁内读取脚本缓存条数。
func scriptsOf(s *chatState, threadID string) []Script {
	hs := getChatHeaderState(s)
	chatHeaderMu.Lock()
	defer chatHeaderMu.Unlock()
	return append([]Script(nil), hs.scripts[threadID]...)
}

// 验证非 Git 项目下 Bee 线程与 Lead 线程正确渲染提示胶囊，Git 项目不渲染。
func TestChatHeaderNonGitSwarmCapsule(t *testing.T) {
	testenv.TempHome(t)

	t.Run("BeeSharedNoGit", func(t *testing.T) {
		fake := NewFakeClient()
		fake.threads["p1"] = []Thread{
			{ID: "t1", ProjectID: "p1", Title: "Lead 会话"},
			{ID: "bee-1", ProjectID: "p1", Title: "Bee 会话", IsHelper: true, ParentThreadID: "t1"},
		}
		fake.SetSwarmState("bee-1", SwarmState{
			LeadThreadID: "t1",
			Available:    true,
			IsBee:        true,
			Bees: []SwarmBee{
				{
					ThreadID:          "bee-1",
					Name:              "Bee 1",
					SharedNoGit:       true,
					SharedNoGitReason: "影子仓库初始化失败",
				},
			},
		})
		s, root := buildRoot(fake)
		s.selectThread("bee-1")
		s.loadSwarm("bee-1")
		tt := ui.NewTester(root, 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "Bee 会话") })
		if hasText(tt, "共享工作区 · 非 Git 项目") {
			t.Fatal("非 Git 项目不应显示分支胶囊")
		}
	})

	t.Run("BeeShadowRepo", func(t *testing.T) {
		fake := NewFakeClient()
		fake.threads["p1"] = []Thread{
			{ID: "t1", ProjectID: "p1", Title: "Lead 会话"},
			{ID: "bee-2", ProjectID: "p1", Title: "Bee 会话", IsHelper: true, ParentThreadID: "t1"},
		}
		fake.SetSwarmState("bee-2", SwarmState{
			LeadThreadID: "t1",
			Available:    true,
			IsBee:        true,
			Bees: []SwarmBee{
				{
					ThreadID:   "bee-2",
					Name:       "Bee 2",
					ShadowRepo: true,
				},
			},
		})
		s, root := buildRoot(fake)
		s.selectThread("bee-2")
		s.loadSwarm("bee-2")
		tt := ui.NewTester(root, 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "Bee 会话") })
		if hasText(tt, "影子仓库 · 非 Git 项目") {
			t.Fatal("非 Git 项目不应显示分支胶囊")
		}
	})

	t.Run("LeadWithBeesSharedNoGitPriority", func(t *testing.T) {
		fake := NewFakeClient()
		fake.threads["p1"] = []Thread{
			{ID: "t1", ProjectID: "p1", Title: "Lead 会话"},
		}
		fake.SetSwarmState("t1", SwarmState{
			LeadThreadID: "t1",
			Available:    true,
			IsBee:        false,
			Bees: []SwarmBee{
				{
					ThreadID:   "bee-a",
					Name:       "Bee A",
					ShadowRepo: true,
				},
				{
					ThreadID:          "bee-b",
					Name:              "Bee B",
					SharedNoGit:       true,
					SharedNoGitReason: "未配置影子仓库",
				},
			},
		})
		s, root := buildRoot(fake)
		s.selectThread("t1")
		s.loadSwarm("t1")
		tt := ui.NewTester(root, 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "Lead 会话") })
		if hasText(tt, "共享工作区 · 非 Git 项目") {
			t.Fatal("非 Git 项目不应显示分支胶囊")
		}
	})

	t.Run("GitRepoDoesNotShow", func(t *testing.T) {
		fake := newGitFakeClient()
		fake.SetSwarmState("t1", SwarmState{
			LeadThreadID: "t1",
			Available:    true,
			Bees: []SwarmBee{
				{
					ThreadID:    "bee-1",
					Name:        "Bee 1",
					SharedNoGit: true,
				},
			},
		})
		s, root := buildRoot(fake)
		s.selectThread("t1")
		s.loadSwarm("t1")
		tt := ui.NewTester(root, 1000, 700)
		waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
		if hasText(tt, "共享工作区 · 非 Git 项目") || hasText(tt, "影子仓库 · 非 Git 项目") {
			t.Fatal("Git 项目中不应显示非 Git 胶囊")
		}
	})
}

func TestHeaderCollapseLevelBoundary(t *testing.T) {
	if got := headerCollapseLevel(760); got != 0 {
		t.Errorf("760 宽度的收起级别 = %d，期望 0", got)
	}
	if got := headerCollapseLevel(759); got != 1 {
		t.Errorf("759 宽度的收起级别 = %d，期望 1", got)
	}
	if got := headerCollapseLevel(559); got != 2 {
		t.Errorf("559 宽度的收起级别 = %d，期望 2", got)
	}
}

// TestChatHeaderLeftClusterOrder 验证头部左右布局：编排与分支胶囊依次排在标题左侧，
// 右侧顺序为外部打开、运行脚本、终端、更多、右栏，均统一为 ControlMD Ghost 按钮且无胶囊底板。
func TestChatHeaderLeftClusterOrder(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(func() { closeTerminals(s) })
	tt := ui.NewTester(root, 1400, 700)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("在其它应用中打开")
		return ok && hasText(tt, "feature/login")
	})

	swarm, ok := tt.Find("编排")
	if !ok {
		t.Fatal("头部缺少编排按钮")
	}
	branch, ok := tt.Find("切换分支与同步")
	if !ok {
		t.Fatal("头部缺少分支胶囊「切换分支与同步」")
	}
	title, ok := tt.Find("会话标题拖动区")
	if !ok {
		t.Fatal("头部缺少会话标题")
	}
	if !(swarm.X < branch.X && branch.X+branch.W <= title.X) {
		t.Fatalf("编排/分支应依次排在标题左侧：编排 %+v 分支 %+v 标题 %+v", swarm, branch, title)
	}

	openIn, ok := tt.Find("在其它应用中打开")
	if !ok {
		t.Fatal("右侧缺少「在其它应用中打开」按钮")
	}
	scripts, ok := tt.Find("运行项目脚本")
	if !ok {
		t.Fatal("右侧缺少「运行项目脚本」按钮")
	}
	termBtn, ok := tt.Find("终端")
	if !ok {
		t.Fatal("右侧缺少终端按钮")
	}
	inspectorBtn, ok := tt.Find("右栏")
	if !ok {
		t.Fatal("右侧缺少右栏按钮")
	}
	moreBtn, ok := tt.Find("更多工具")
	if !ok {
		t.Fatal("右侧缺少更多按钮")
	}
	if !(title.X+title.W <= openIn.X && openIn.X+openIn.W <= scripts.X && scripts.X+scripts.W <= termBtn.X && termBtn.X+termBtn.W <= moreBtn.X && moreBtn.X+moreBtn.W <= inspectorBtn.X) {
		t.Fatalf("右侧按钮顺序异常：title=%+v openIn=%+v scripts=%+v term=%+v inspector=%+v more=%+v", title, openIn, scripts, termBtn, inspectorBtn, moreBtn)
	}
	for name, r := range map[string]ui.Rect{
		"外部打开": openIn,
		"运行脚本": scripts,
		"终端":   termBtn,
		"右栏":   inspectorBtn,
		"更多":   moreBtn,
	} {
		if r.W != ControlMD || r.H != ControlMD {
			t.Fatalf("%s 按钮尺寸 = %v×%v，期望 %v×%v", name, r.W, r.H, ControlMD, ControlMD)
		}
	}

	// 去掉胶囊底板后，按钮外侧与头部底色一致。
	img := tt.Image()
	pixel := func(x, y int) [3]int {
		i := img.PixOffset(x, y)
		return [3]int{int(img.Pix[i]), int(img.Pix[i+1]), int(img.Pix[i+2])}
	}
	y := int(termBtn.Y + termBtn.H/2)
	nearBtn, headerBg := pixel(int(termBtn.X)-1, y), pixel(int(termBtn.X)-3, y)
	if !colorNear(nearBtn, headerBg, 2) {
		t.Fatalf("辅助按钮外侧仍存在胶囊底色：按钮旁 %v 与头部底色 %v 不同", nearBtn, headerBg)
	}
}

// TestChatHeaderCommitBadgeFollowsSetting 验证设置页关掉「显示改动数角标」后右栏按钮不再叠改动小点。
func TestChatHeaderCommitBadgeFollowsSetting(t *testing.T) {
	s, _, _ := gitPaneTestState(t)
	on, off := true, false
	st := &SettingsState{cfg: config.Config{SourceControl: config.SourceControlConfig{ShowChangeBadge: &off}}}
	setChatSettings(s, st)
	t.Cleanup(func() { setChatSettings(s, nil) })

	tt := ui.NewTester(func() {
		renderChatHeaderInspectorButton(s, 27)
	}, 400, 100)
	if _, ok := tt.Find("27 个文件有改动"); ok {
		t.Fatal("关掉角标后仍渲染出改动小点")
	}

	st.cfgMu.Lock()
	st.cfg.SourceControl.ShowChangeBadge = &on
	st.cfgMu.Unlock()
	publishHeaderSettings(s)
	tt.Frame()
	if _, ok := tt.Find("27 个文件有改动"); !ok {
		t.Fatal("打开角标后没有渲染出改动小点")
	}
}

// TestChatHeaderCommitOpensUncommittedReview 验证顶栏不再渲染「提交与推送」按钮，
// 改动数角标迁移到右栏按钮，且 ⌘D 仍可打开改动面板。
func TestChatHeaderCommitOpensUncommittedReview(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)
	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(func() { closeTerminals(s) })
	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	if _, ok := tt.Find("提交与推送"); ok {
		t.Fatal("顶栏不应再显示「提交与推送」按钮")
	}
	if !hasText(tt, "2") {
		t.Fatal("右栏按钮缺少改动数角标")
	}

	tt.Key(ui.Cmd, ui.KeyD)
	waitFor(t, tt, func() bool { return inspectorPaneOpen(s, sidePaneGitID) })
	openReviewUncommitted(s, "")
	dp := getDiffPanelState(s)
	diffPanelMu.Lock()
	scope := dp.scope
	diffPanelMu.Unlock()
	if !inspectorPaneOpen(s, sidePaneGitID) || scope != "all" {
		t.Fatalf("应打开 Git Tab 的全部范围：open=%v scope=%q", inspectorPaneOpen(s, sidePaneGitID), scope)
	}
}

func TestChatHeaderNoUnmergedBeesMenu(t *testing.T) {
	s, root := buildRoot(newGitFakeClient())
	tt := ui.NewTester(root, 1000, 700)
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })
	ps := getGitPaneState(s)
	tt = ui.NewTester(func() {
		renderGitPaneToolbar(s, ps, ui.NewSignal[float32](600))
	}, 1000, 700)
	if err := tt.Click("Git 更多操作"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if hasText(tt, "合并子代理改动（PR）") {
		t.Fatal("没有待合并子代理时不应显示菜单项")
	}
}

type blockingRuntimeModeClient struct {
	*FakeClient
	started chan struct{}
	release chan struct{}
}

func (f *blockingRuntimeModeClient) SetThreadRuntimeMode(threadID, mode string) error {
	close(f.started)
	<-f.release
	return errors.New("保存失败")
}

func TestChatHeaderRuntimeModeOptimisticRollback(t *testing.T) {
	client := &blockingRuntimeModeClient{FakeClient: NewFakeClient(), started: make(chan struct{}), release: make(chan struct{})}
	s := newChatState(client)
	s.threads = []Thread{{ID: "t1", RuntimeMode: "auto"}}
	s.threadsByProj = map[string][]Thread{"p1": {{ID: "t1", RuntimeMode: "auto"}}}
	s.setHeaderRuntimeMode("t1", "supervised")
	<-client.started
	if got := s.threadRuntimeMode("t1"); got != "supervised" {
		t.Fatalf("RPC 返回前档位 = %q", got)
	}
	close(client.release)
	deadline := time.After(time.Second)
	for {
		s.mu.Lock()
		mode, cached, toast := s.threads[0].RuntimeMode, s.threadsByProj["p1"][0].RuntimeMode, s.toastMessage
		s.mu.Unlock()
		if toast != "" {
			if mode != "auto" || cached != "auto" || toast != "设置权限模式失败: 保存失败" {
				t.Fatalf("恢复状态 = %q, %q, %q", mode, cached, toast)
			}
			return
		}
		select {
		case <-deadline:
			t.Fatal("未收到失败提示")
		case <-time.After(time.Millisecond):
		}
	}
}

func TestOpenInFailureToast(t *testing.T) {
	origGOOS := openInGOOS
	defer func() { openInGOOS = origGOOS }()
	openInGOOS = "darwin"

	original := openInRunner
	defer func() { openInRunner = original }()
	openInRunner = func(...string) error { return errors.New("启动失败") }
	s := newChatState(NewFakeClient())
	s.openInWithApp(openInApp{}, "/tmp")
	if s.toastMessage != "打开失败: 启动失败" {
		t.Fatalf("toast = %q", s.toastMessage)
	}
}

func TestFileManagerPlatformLabels(t *testing.T) {
	old := openInGOOS
	t.Cleanup(func() { openInGOOS = old })
	for _, tc := range []struct{ goos, reveal, open, trash string }{
		{"darwin", "在访达中显示", "访达", "移到废纸篓"},
		{"windows", "在资源管理器中显示", "资源管理器", "移到回收站"},
	} {
		openInGOOS = tc.goos
		if got := revealInFileManagerLabel(); got != tc.reveal {
			t.Errorf("%s: %q", tc.goos, got)
		}
		if got := openInFileManagerName(); got != tc.open {
			t.Errorf("%s: %q", tc.goos, got)
		}
		if got := trashActionLabel(); got != tc.trash {
			t.Errorf("%s: %q", tc.goos, got)
		}
	}
}

func TestUIReview2BranchPopoverSingleCard(t *testing.T) {
	fake := newGitFakeClient()
	tt := ui.NewTesterWith(Root(fake), 1000, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatalf("click branch capsule failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("分支列表")
		return ok
	})
	card, ok := tt.Find("分支列表")
	if !ok {
		t.Fatal("找不到分支列表容器")
	}

	img := tt.Image()
	y := int(card.Y + card.H/2)
	borderEdge := img.At(int(card.X), y)
	cardBody := img.At(int(card.X)+2, y)
	outside := img.At(int(card.X)-20, y)
	if borderEdge == cardBody || cardBody == outside {
		t.Fatalf("分支浮层应为单层 popoverCard 边框与底色：edge=%v body=%v outside=%v", borderEdge, cardBody, outside)
	}

	// 单独通过 gitPaneBranchPopover 打开时仍应保留一层 popoverCard。
	s := newChatState(fake)
	defer s.close()
	open := ui.NewSignal(true)
	paneTT := ui.NewTesterWith(func() {
		ui.Box().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(24)).Children(func() {
			gitPaneBranchPopover(s, "t1", 320, open)
		})
	}, 600, 500, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	paneCard, ok := paneTT.Find("分支列表")
	if !ok {
		t.Fatal("gitPaneBranchPopover 未渲染分支列表")
	}
	paneImg := paneTT.Image()
	py := int(paneCard.Y + paneCard.H/2)
	if paneImg.At(int(paneCard.X), py) == paneImg.At(int(paneCard.X)+2, py) || paneImg.At(int(paneCard.X)+2, py) == paneImg.At(int(paneCard.X)-20, py) {
		t.Fatal("gitPaneBranchPopover 单独打开时应保留一层 popoverCard 边框与底色")
	}
}

func TestUIReview2NoRedundantHeadersOrWorktreeSuffix(t *testing.T) {
	origGOOS := openInGOOS
	defer func() { openInGOOS = origGOOS }()
	openInGOOS = "darwin"
	testenv.TempHome(t)

	fake := newGitFakeClient()
	s, root := buildRoot(fake)
	t.Cleanup(s.close)
	tt := ui.NewTesterWith(root, 1200, 700, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true, TextScale: 1}})
	waitFor(t, tt, func() bool { return hasText(tt, "feature/login") })

	if err := tt.Click("在其它应用中打开"); err != nil {
		t.Fatalf("click open-in button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "访达") })
	if hasText(tt, "打开方式") {
		t.Fatalf("打开方式菜单不应再渲染顶部标题，texts: %q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	waitFor(t, tt, func() bool { return !hasText(tt, "访达") })

	if err := tt.Click("运行项目脚本"); err != nil {
		t.Fatalf("click scripts button failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "添加脚本…") })
	if hasText(tt, "执行命令") {
		t.Fatalf("执行命令菜单不应再渲染顶部标题，texts: %q", tt.Texts())
	}

	aw := getAIWorktreeState(s)
	s.mu.Lock()
	rev := s.messagesRev
	s.mu.Unlock()
	aw.mu.Lock()
	aw.gens["t1"]++
	aw.found["t1"] = aiWorktreeInfo{Path: "/tmp/ai-wt", Branch: "feat/ai-wt"}
	aw.revs["t1"] = rev
	aw.mu.Unlock()
	publishHeaderGit(s)

	waitFor(t, tt, func() bool { return hasText(tt, "feat/ai-wt") })
	if hasText(tt, "AI Worktree") {
		t.Fatalf("分支胶囊不应包含「AI Worktree」后缀，texts: %q", tt.Texts())
	}
}

type headerPRFakeClient struct {
	*FakeClient
	prMu      sync.Mutex
	pr        *git.PRSummary
	prErr     error
	prs       []git.PRSummary
	detail    git.PRDetail
	prForHook func(ctx context.Context, threadID string) (*git.PRSummary, error)
}

func (f *headerPRFakeClient) GitPRForBranch(ctx context.Context, threadID string) (*git.PRSummary, error) {
	if f.prForHook != nil {
		return f.prForHook(ctx, threadID)
	}
	f.prMu.Lock()
	defer f.prMu.Unlock()
	return f.pr, f.prErr
}

func (f *headerPRFakeClient) GitPRList(ctx context.Context, threadID string, q git.PRListQuery) ([]git.PRSummary, error) {
	f.prMu.Lock()
	defer f.prMu.Unlock()
	return append([]git.PRSummary(nil), f.prs...), nil
}

func (f *headerPRFakeClient) GitPRDetail(ctx context.Context, threadID string, number int) (git.PRDetail, error) {
	f.prMu.Lock()
	defer f.prMu.Unlock()
	return f.detail, nil
}

func newHeaderPRTestEnv(t *testing.T, branch, remoteURL string, pr *git.PRSummary, prErr error, hook func(context.Context, string) (*git.PRSummary, error)) (*headerPRFakeClient, *chatState, *ui.Tester) {
	t.Helper()
	testenv.TempHome(t)
	stubTerminals(t)

	base := newGitFakeClient()
	base.gitState.Branch = branch
	base.gitState.RemoteURL = remoteURL
	base.gitState.Branches = []string{branch, "main"}
	base.gitState.Worktrees = []GitWorktree{{Path: "/repo", Branch: branch, Current: true}}

	fake := &headerPRFakeClient{
		FakeClient: base,
		pr:         pr,
		prErr:      prErr,
		prForHook:  hook,
	}
	if pr != nil {
		fake.prs = []git.PRSummary{*pr}
		fake.detail = git.PRDetail{PRSummary: *pr}
	}

	s := newChatState(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	setChatSettings(s, NewSettingsState(settingsTestDir(t), nil, s))
	s.mu.Lock()
	s.selectedThreadID = "t1"
	s.threads = []Thread{{
		ID:          "t1",
		ProjectID:   "p1",
		Title:       "头部 PR 验证会话",
		RuntimeMode: "auto",
	}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		renderChatHeader(s, "t1", ThreadUsage{}, 0)
	}, 1000, 320)
	return fake, s, tt
}

func TestChatHeaderPRChipOpenAndClick(t *testing.T) {
	pr := &git.PRSummary{
		Number:      128,
		Title:       "头部 PR 标签",
		State:       "open",
		ChecksState: "success",
		URL:         "https://github.com/org/repo/pull/128",
	}
	_, s, tt := newHeaderPRTestEnv(t, "feature/pr-chip", "https://github.com/org/repo", pr, nil, nil)

	waitFor(t, tt, func() bool { return hasText(tt, "#128") })
	tt.Advance(time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("PR chip 动画结束后不应再请求下一帧")
	}

	if err := tt.Click("PR #128"); err != nil {
		t.Fatalf("点击 PR chip 失败: %v", err)
	}
	st := getGitPRDialogState(s)
	st.mu.Lock()
	open, selected := st.open, st.selected
	st.mu.Unlock()
	if !open || selected != 128 {
		t.Fatalf("点击 open PR chip 后弹窗状态 = (open=%v, selected=%d)，期望 (true, 128)", open, selected)
	}
}

func TestChatHeaderPRChipNoPRCreateButton(t *testing.T) {
	_, s, tt := newHeaderPRTestEnv(t, "feature/new-work", "https://github.com/org/repo", nil, nil, nil)

	waitFor(t, tt, func() bool {
		_, loaded := s.headerGitPR("t1")
		return hasText(tt, "feature/new-work") && loaded
	})
	if hasText(tt, "创建 PR") {
		t.Fatalf("「创建 PR」不应直接出现在标题栏，texts=%q", tt.Texts())
	}
	if err := tt.Click("切换分支与同步"); err != nil {
		t.Fatalf("打开分支菜单失败: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "打开 Git 面板") })
	if hasText(tt, "创建 PR") {
		t.Fatalf("分支浮层不应再包含「创建 PR」，texts=%q", tt.Texts())
	}
	tt.Advance(time.Second)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("分支菜单动画结束后不应再请求下一帧")
	}
}

func TestChatHeaderPRChipHiddenOnMainNoRemoteAndError(t *testing.T) {
	t.Run("main_branch", func(t *testing.T) {
		_, s, tt := newHeaderPRTestEnv(t, "main", "https://github.com/org/repo", nil, nil, nil)
		waitFor(t, tt, func() bool {
			_, loaded := s.headerGitPR("t1")
			return hasText(tt, "main") && loaded
		})
		tt.Advance(time.Second)
		tt.Frame()
		if hasText(tt, "创建 PR") {
			t.Fatalf("main 分支不应显示「创建 PR」，texts=%q", tt.Texts())
		}
		if _, ok := tt.Find("PR #0"); ok {
			t.Fatalf("main 分支不应显示 PR chip")
		}
		if tt.FrameRequested() {
			t.Fatalf("main 分支静止后不应有待处理帧")
		}
	})

	t.Run("no_remote", func(t *testing.T) {
		_, s, tt := newHeaderPRTestEnv(t, "feature/no-remote", "", nil, nil, nil)
		waitFor(t, tt, func() bool { return hasText(tt, "feature/no-remote") })
		tt.Advance(time.Second)
		tt.Frame()
		if hasText(tt, "创建 PR") {
			t.Fatalf("无 remote 时不应显示「创建 PR」，texts=%q", tt.Texts())
		}
		if _, loaded := s.headerGitPR("t1"); loaded {
			t.Fatalf("无 remote 时不应缓存 PR 结果")
		}
		if tt.FrameRequested() {
			t.Fatalf("无 remote 静止后不应有待处理帧")
		}
	})

	t.Run("pr_error", func(t *testing.T) {
		done := make(chan struct{})
		var once sync.Once
		_, s, tt := newHeaderPRTestEnv(t, "feature/err", "https://github.com/org/repo", nil, nil, func(context.Context, string) (*git.PRSummary, error) {
			once.Do(func() { close(done) })
			return nil, errors.New("gh 未安装")
		})

		waitFor(t, tt, func() bool { return hasText(tt, "feature/err") })
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Fatal("GitPRForBranch 未被调用")
		}
		tt.Advance(time.Second)
		tt.Frame()
		if hasText(tt, "创建 PR") {
			t.Fatalf("GitPRForBranch 报错时不应显示「创建 PR」")
		}
		s.mu.Lock()
		toast := s.toastMessage
		s.mu.Unlock()
		if toast != "" {
			t.Fatalf("GitPRForBranch 报错不应弹 toast，got %q", toast)
		}
		if tt.FrameRequested() {
			t.Fatalf("报错后静止时不应有待处理帧")
		}
	})
}

func TestChatHeaderPRChipStaleBranchDiscarded(t *testing.T) {
	oldStarted := make(chan struct{})
	releaseOld := make(chan struct{})
	oldDone := make(chan struct{})
	var callNum atomic.Int32
	fake, s, tt := newHeaderPRTestEnv(t, "feature/old", "https://github.com/org/repo", nil, nil, func(context.Context, string) (*git.PRSummary, error) {
		if callNum.Add(1) == 1 {
			close(oldStarted)
			<-releaseOld
			defer close(oldDone)
			return &git.PRSummary{Number: 101, Title: "旧分支 PR", State: "open"}, nil
		}
		return &git.PRSummary{Number: 202, Title: "新分支 PR", State: "open"}, nil
	})

	select {
	case <-oldStarted:
	case <-time.After(time.Second):
		t.Fatal("首次 GitPRForBranch 未触发")
	}

	fake.mu.Lock()
	fake.gitState.Branch = "feature/new"
	fake.mu.Unlock()
	s.loadGitState("t1")

	waitFor(t, tt, func() bool { return hasText(tt, "feature/new") && hasText(tt, "#202") })

	close(releaseOld)
	select {
	case <-oldDone:
	case <-time.After(time.Second):
		t.Fatal("旧分支请求未返回")
	}

	tt.Advance(time.Second)
	tt.Frame()
	if hasText(tt, "#101") {
		t.Fatalf("分支变化后过期 PR 结果 #101 应被丢弃，texts=%q", tt.Texts())
	}
	if !hasText(tt, "#202") {
		t.Fatalf("新分支 PR #202 应保留显示，texts=%q", tt.Texts())
	}
	if tt.FrameRequested() {
		t.Fatalf("动画结束后不应再请求下一帧")
	}
}

// TestChatHeaderRedesign 覆盖标题栏重构后的核心约束：
// 侧栏展开隐藏新建、收起显示；无独立转发/权限/提交按钮；
// 标题右键菜单含「转发到新会话」并可触发转发；分支菜单含「创建 PR」；
// 右栏按钮带改动数角标；窄屏仅一个「…」按钮且弹层平铺不嵌套。
func TestChatHeaderRedesign(t *testing.T) {
	fake, s, _ := newHeaderPRTestEnv(t, "feature/redesign", "https://github.com/org/repo", nil, nil, nil)
	fake.FakeClient.mu.Lock()
	fake.FakeClient.gitState.Changes = 5
	fake.FakeClient.mu.Unlock()
	s.loadGitState("t1")
	s.mu.Lock()
	s.messages = []Message{{ID: "m1", Role: "user", Text: "hello"}}
	s.sidebarCollapsed = false
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		renderChatHeader(s, "t1", ThreadUsage{}, 0)
	}, 1200, 720)
	waitFor(t, tt, func() bool {
		_, loaded := s.headerGitPR("t1")
		return hasText(tt, "feature/redesign") && hasText(tt, "5") && loaded
	})

	newLabel := "新建会话 " + shortcutDisplay("⌘N")
	if _, ok := tt.Find(newLabel); ok {
		t.Fatal("侧栏展开时不应显示新建会话按钮")
	}
	s.toggleSidebar()
	waitFor(t, tt, func() bool {
		_, ok := tt.Find(newLabel)
		return ok
	})

	if _, ok := tt.Find("转发到新会话 " + shortcutKeysDisplay("forward-thread", "⇧⌘D")); ok {
		t.Fatal("标题栏不应显示独立转发按钮")
	}
	if _, ok := tt.Find("自动 · 改文件和只读命令不询问"); ok {
		t.Fatal("标题栏不应显示权限按钮")
	}
	if _, ok := tt.Find("提交与推送"); ok {
		t.Fatal("标题栏不应显示提交与推送按钮")
	}
	if hasText(tt, "创建 PR") {
		t.Fatal("标题栏不应直接显示创建 PR 按钮")
	}

	// 改动数只在分支胶囊里显示，右栏按钮不再叠角标。
	if _, ok := tt.Find("右栏"); !ok {
		t.Fatal("缺少右栏按钮")
	}
	if _, ok := tt.Find("5 个文件有改动"); ok {
		t.Fatal("分支胶囊可见时右栏按钮不应再叠改动小点")
	}

	// 标题右键菜单含「转发到新会话」并触发转发。
	if err := tt.RightClick("会话标题拖动区"); err != nil {
		t.Fatalf("右键标题失败: %v", err)
	}
	if !slices.Contains(tt.Menu(), "转发到新会话") {
		t.Fatalf("标题右键菜单缺少「转发到新会话」: %v", tt.Menu())
	}
	if err := tt.ChooseMenuItem("转发到新会话"); err != nil {
		t.Fatalf("选择「转发到新会话」失败: %v", err)
	}
	waitFor(t, tt, func() bool { return forwardCallsContain(fake.FakeClient, "t1") })
	tt.CloseMenu()
	tt.Frame()

	// 分支浮层不再包含「创建 PR」，保留「打开 Git 面板」。
	waitFor(t, tt, func() bool { return tt.Click("切换分支与同步") == nil })
	waitFor(t, tt, func() bool { return hasText(tt, "打开 Git 面板") })
	if hasText(tt, "创建 PR") {
		t.Fatalf("分支浮层不应包含「创建 PR」，texts=%q", tt.Texts())
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()

	// 窄屏（<760）只保留单一「…」，弹层平铺无第二个「…」。
	narrowTT := ui.NewTester(func() {
		renderChatHeader(s, "t1", ThreadUsage{}, 0)
	}, 640, 320)
	waitFor(t, narrowTT, func() bool {
		_, ok := narrowTT.Find("更多头部操作")
		return ok
	})
	if _, ok := narrowTT.Find("更多工具"); ok {
		t.Fatal("窄屏顶栏不应存在第二个「…」按钮")
	}
	moreRect, _ := narrowTT.Find("更多头部操作")
	if inspectorRect, ok := narrowTT.Find("右栏"); !ok || inspectorRect.X < moreRect.X+moreRect.W {
		t.Fatalf("窄屏右栏按钮应留在顶栏最右端: inspector=%+v more=%+v", inspectorRect, moreRect)
	}
	if err := narrowTT.Click("更多头部操作"); err != nil {
		t.Fatalf("打开窄屏「…」失败: %v", err)
	}
	waitFor(t, narrowTT, func() bool { return hasText(narrowTT, "外部打开") })
	for _, label := range []string{"外部打开", "运行", "终端", "项目文档", memoryEntryLabel(s.client)} {
		if _, ok := narrowTT.AccessByRole(ui.RoleButton, label); !ok {
			t.Fatalf("窄屏「…」弹层缺少平铺项 %q", label)
		}
	}
	if _, ok := narrowTT.Find("更多工具"); ok {
		t.Fatal("窄屏「…」弹层内不得嵌套第二个「…」按钮")
	}
}

func TestChatHeaderGitDirtyPill(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)

	fake := newGitFakeClient()
	fake.gitState.Changes = 3
	s, root := buildRoot(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})

	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool {
		_, hasBranch := tt.Find("切换分支与同步")
		_, hasInspector := tt.Find("右栏")
		return hasBranch && hasInspector && hasText(tt, "3")
	})

	capsule, _ := tt.Find("切换分支与同步")
	pill, found := tt.Find("3")
	if !found || !capsule.Contains(pill.Center()) {
		t.Fatalf("分支胶囊缺少未提交改动数小药丸: capsule=%+v pill=%+v", capsule, pill)
	}
	if _, ok := tt.Find("3 个文件有改动"); ok {
		t.Fatal("分支胶囊可见时右栏按钮不应再叠改动小点")
	}

	fake.mu.Lock()
	fake.gitState.Changes = 0
	fake.mu.Unlock()
	s.loadGitState("t1")
	waitFor(t, tt, func() bool { return !hasText(tt, "3") })
}

func TestChatHeaderGitInitConfirmCard(t *testing.T) {
	home := testenv.TempHome(t)
	stubTerminals(t)

	projectDir := filepath.Join(home, "projects", "notes-app")
	wantDisplayDir := filepath.Join("~", "projects", "notes-app")
	fake := NewFakeClient()
	fake.SetThreadWorkDir(projectDir)
	fake.mu.Lock()
	fake.gitErr = git.ErrNotRepo
	fake.mu.Unlock()

	s, root := buildRoot(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})

	tt := ui.NewTester(root, 1200, 700)
	waitFor(t, tt, func() bool {
		_, ok := tt.Find("初始化 Git")
		return ok
	})

	if err := tt.Click("初始化 Git"); err != nil {
		t.Fatalf("点击「初始化 Git」失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, hasCancel := tt.Find("取消")
		_, hasConfirm := tt.Find("确认初始化")
		return hasText(tt, "初始化 Git 仓库") && hasText(tt, wantDisplayDir) && hasCancel && hasConfirm
	})

	if err := tt.Click("取消"); err != nil {
		t.Fatalf("点击「取消」失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		return !hasText(tt, "初始化 Git 仓库")
	})
	if calls := fake.GitInitCalls(); len(calls) != 0 {
		t.Fatalf("点击「取消」后不应调用 GitInit: %v", calls)
	}
}

func TestChatHeaderNarrowMoreGitItems(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)

	fake := newGitFakeClient()
	fake.gitState.Branch = "main"
	fake.gitState.Branches = []string{"main"}
	fake.gitState.Worktrees = []GitWorktree{
		{Path: "/repo", Branch: "main", Current: true},
	}
	s := newChatState(fake)
	t.Cleanup(func() {
		closeTerminals(s)
		s.close()
	})
	setChatSettings(s, NewSettingsState(settingsTestDir(t), nil, s))

	s.mu.Lock()
	s.sidebarCollapsed = true
	s.selectedThreadID = "t1"
	s.threads = []Thread{{
		ID:          "t1",
		ProjectID:   "p1",
		Title:       "窄窗 Git 菜单测试",
		RuntimeMode: "auto",
	}}
	s.mu.Unlock()

	tt := ui.NewTester(func() {
		renderChatHeader(s, "t1", ThreadUsage{}, 0)
	}, 460, 320)
	waitFor(t, tt, func() bool {
		_, hasMore := tt.Find("更多头部操作")
		return hasMore
	})
	if err := tt.Click("更多头部操作"); err != nil {
		t.Fatalf("打开「更多头部操作」失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, hasPane := tt.Find("Git 面板 (main)")
		_, hasBranch := tt.Find("切换分支与同步")
		return hasPane && hasBranch
	})
	if _, ok := tt.AccessByRole(ui.RoleButton, "Git 面板 (main)"); !ok {
		t.Fatalf("窄窗更多菜单缺少「Git 面板 (main)」: %v", tt.Texts())
	}
	if _, ok := tt.AccessByRole(ui.RoleButton, "切换分支与同步"); !ok {
		t.Fatalf("窄窗更多菜单缺少「切换分支与同步」: %v", tt.Texts())
	}
	if !hasText(tt, shortcutDisplay("⇧⌘G")) {
		t.Fatalf("窄窗更多菜单「Git 面板 (main)」缺少快捷键说明 %q: %v", shortcutDisplay("⇧⌘G"), tt.Texts())
	}
}

func TestChatHeaderPopoverAboveSwarmFloats(t *testing.T) {
	testenv.TempHome(t)
	stubTerminals(t)

	fake := newGitFakeClient()
	fake.SetScripts([]Script{{Name: "script-overlap-check", Command: "npm run check", Runner: "npm"}})
	fake.SetSwarmState("t1", SwarmState{
		Available:    true,
		Enabled:      true,
		LeadThreadID: "t1",
		Bees: []SwarmBee{
			{ThreadID: "h-birch", Name: "Birch", Task: "实现浮窗卡片", Status: "running", Activity: "编写代码中"},
		},
	})

	s, root := buildRoot(fake)
	s.mu.Lock()
	s.sidebarCollapsed = true
	s.mu.Unlock()

	// 浮窗默认停在右侧并从底部向上堆叠；把偏好高度撑满可用高度、宽度收至最小，使顶栏与右侧标题栏脚本菜单重叠。
	st := NewSettingsState(settingsTestDir(t), nil, s)
	st.cfg.Orchestration.PanelWidth = panelMinWidth
	st.cfg.Orchestration.PanelHeight = 700
	setChatSettings(s, st)

	swarmFloatMu.Lock()
	swarmBeeSeenActive["t1"] = map[string]bool{"h-birch": true}
	swarmFloatMu.Unlock()
	t.Cleanup(func() {
		setChatSettings(s, nil)
		swarmFloatMu.Lock()
		delete(swarmFloatPanelDismissed, "t1")
		delete(swarmFloatDismissedBees, "t1")
		delete(swarmBeeDoneSince, "t1")
		delete(swarmBeeAutoHideHandled, "t1")
		delete(swarmBeeSeenActive, "t1")
		delete(swarmBeeKeptOpen, "t1")
		swarmFloatMu.Unlock()
		closeEmbeddedBees(s)
		closeTerminals(s)
		s.close()
	})

	tt := ui.NewTesterWith(root, 1000, 700, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	waitFor(t, tt, func() bool {
		_, hasScripts := tt.Find("运行项目脚本")
		_, hasFloat := tt.Find("子代理列表，共 1 个")
		return hasScripts && hasFloat && hasText(tt, "实现浮窗卡片")
	})

	if err := tt.Click("运行项目脚本"); err != nil {
		t.Fatalf("打开脚本菜单失败: %v", err)
	}
	waitFor(t, tt, func() bool {
		_, ok := tt.AccessByRole(ui.RoleButton, "script-overlap-check")
		return ok
	})

	itemInfo, ok := tt.AccessByRole(ui.RoleButton, "script-overlap-check")
	if !ok {
		t.Fatal("找不到脚本菜单项 script-overlap-check")
	}
	floatRect, ok := tt.Find("子代理列表，共 1 个")
	if !ok {
		t.Fatal("找不到子代理浮窗顶栏")
	}

	interLeft := max(itemInfo.Bounds.X, floatRect.X)
	interTop := max(itemInfo.Bounds.Y, floatRect.Y)
	interRight := min(itemInfo.Bounds.X+itemInfo.Bounds.W, floatRect.X+floatRect.W)
	interBottom := min(itemInfo.Bounds.Y+itemInfo.Bounds.H, floatRect.Y+floatRect.H)
	if interRight <= interLeft || interBottom <= interTop {
		t.Fatalf("脚本菜单项与子代理浮窗未重叠: item=%+v float=%+v", itemInfo.Bounds, floatRect)
	}

	hitX := (interLeft + interRight) / 2
	hitY := (interTop + interBottom) / 2
	tt.ClickAt(ui.Point{X: hitX, Y: hitY})
	tt.Frame()

	termSt := getTerminalState(s)
	terminalMu.Lock()
	termVisible := termSt != nil && termSt.visible
	terminalMu.Unlock()
	if !termVisible {
		t.Fatalf("点击重叠点 (%v, %v) 未命中脚本菜单项（仍被子代理浮窗遮挡）", hitX, hitY)
	}
}
