package mcodeui

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mcode/internal/clishim"
	"mcode/internal/datadir"
)

// fakeUpdateClient 同时实现 mcodeui.Client（内嵌 FakeClient）与 appUpdateClient，
// 用于在不访问网络的前提下驱动关于页的更新检查状态。
type fakeUpdateClient struct {
	*FakeClient
	version string
	status  AppUpdateStatus
	err     error
	calls   int
	latest  AppUpdateStatus
}

func TestAboutDataDirTargetAppendsMCode(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "existing"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := aboutDataDirTarget("  " + base + "  "); got != filepath.Join(base, "MCode") {
		t.Fatalf("目标目录 = %q", got)
	}
}

func TestAboutDataDirTargetKeepsEmptyDir(t *testing.T) {
	base := t.TempDir()
	if got := aboutDataDirTarget("  " + base + "  "); got != base {
		t.Fatalf("空目录目标 = %q", got)
	}
}

func TestAboutDataDirTargetKeepsMissingDir(t *testing.T) {
	base := filepath.Join(t.TempDir(), "missing")
	if got := aboutDataDirTarget("  " + base + "  "); got != base {
		t.Fatalf("不存在目录目标 = %q", got)
	}
}

func TestAboutDataDirPinnedHidesChange(t *testing.T) {
	resetAboutPageStateForTest()
	dir := t.TempDir()
	if err := datadir.Export(dir, true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = datadir.Export("", false) })
	st := NewSettingsState(dir, nil, nil)
	tt := ui.NewTester(func() { renderAboutDataDirValue(st) }, 800, 120)
	tt.Frame()
	if _, ok := tt.Find("更改…"); ok {
		t.Fatal("固定目录不应显示更改按钮")
	}
}

func TestAboutDataDirMoveFailureKeepsConfirm(t *testing.T) {
	resetAboutPageStateForTest()
	old := t.TempDir()
	st := NewSettingsState(old, nil, nil)
	globalAboutState.mu.Lock()
	globalAboutState.dataDirConfirm = true
	globalAboutState.mu.Unlock()
	confirmAboutDataDirMove(st, filepath.Join(old, "child", "MCode"))
	globalAboutState.mu.Lock()
	open, errMsg := globalAboutState.dataDirConfirm, globalAboutState.dataDirErr
	globalAboutState.mu.Unlock()
	if !open || errMsg == "" {
		t.Fatalf("失败后确认框状态错误: open=%v err=%q", open, errMsg)
	}
}

func TestAboutDataDirMigrationError(t *testing.T) {
	resetAboutPageStateForTest()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "config"))
	t.Setenv("MCODE_RELAUNCH_PARENT", "")
	t.Cleanup(func() {
		if _, err := datadir.ApplyPending(); err != nil {
			t.Error(err)
		}
	})
	old, next := t.TempDir(), t.TempDir()
	if err := datadir.SetPending(old, next); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(next, "occupied"), []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := datadir.ApplyPending(); err == nil {
		t.Fatal("目标目录非空时应迁移失败")
	}
	err := datadir.MigrationError()
	if err == nil {
		t.Fatal("应记录迁移错误")
	}
	st := NewSettingsState(old, nil, nil)
	tt := ui.NewTester(func() { renderAboutDataDirValue(st) }, 800, 200)
	tt.Frame()
	if !hasText(tt, old) || !hasText(tt, "迁移失败："+err.Error()) {
		t.Fatalf("应在数据目录下显示迁移错误: %v", tt.Texts())
	}
	if _, err := datadir.ApplyPending(); err != nil {
		t.Fatal(err)
	}
	st.publish(settingsDomainPage)
	tt.Frame()
	if hasText(tt, "迁移失败："+err.Error()) {
		t.Fatal("错误清除后不应显示迁移失败")
	}
	if _, ok := tt.Find(old); !ok {
		t.Fatal("错误清除后应继续显示当前数据目录")
	}
}

func TestAboutDataDirMoveSuccessPreparesRelaunch(t *testing.T) {
	resetAboutPageStateForTest()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("AppData", filepath.Join(home, "config"))
	t.Setenv("MCODE_RELAUNCH_PARENT", "")
	old := t.TempDir()
	parent := t.TempDir()
	t.Setenv("MCODE_DATA", old)
	if err := datadir.Export(old, false); err != nil {
		t.Fatal(err)
	}
	var relaunched bool
	oldRelaunch := appRelaunch
	appRelaunch = func() { relaunched = true }
	t.Cleanup(func() { appRelaunch = oldRelaunch })
	st := NewSettingsState(old, nil, nil)
	confirmAboutDataDirMove(st, filepath.Join(parent, "MCode"))
	if !relaunched {
		t.Fatal("成功迁移后应重启")
	}
	if got := os.Getenv("MCODE_DATA"); got != "" {
		t.Fatalf("非固定目录重启前应清理环境变量: %q", got)
	}
}

func (f *fakeUpdateClient) LatestUpdate() AppUpdateStatus { return f.latest }

func (f *fakeUpdateClient) CheckForUpdate(ctx context.Context) (AppUpdateStatus, error) {
	f.calls++
	return f.status, f.err
}

func (f *fakeUpdateClient) AppVersion() string { return f.version }

type fakeUpdateInstallClient struct {
	*fakeUpdateClient
	err error
}

func (f *fakeUpdateInstallClient) InstallUpdate(_ context.Context, progress func(float64)) error {
	progress(0.5)
	return f.err
}

func TestAboutInstallUpdate(t *testing.T) {
	resetAboutPageStateForTest()
	fc := &fakeUpdateInstallClient{fakeUpdateClient: &fakeUpdateClient{
		FakeClient: NewFakeClient(), version: "1.0.0",
		latest: AppUpdateStatus{Latest: "2.0.0", URL: "https://example.com", Available: true, Installable: true},
	}}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fc))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
	waitFor(t, tt, func() bool { return hasText(tt, "更新并重启") })
	if _, ok := tt.Find("更新并重启"); !ok || hasText(tt, "前往下载页") {
		t.Fatal("可安装更新应显示更新按钮而不是下载页")
	}
	globalAboutState.mu.Lock()
	globalAboutState.installing = true
	globalAboutState.mu.Unlock()
	runAppUpdateInstall(st, fc)
	globalAboutState.mu.Lock()
	installing, progress, errMsg := globalAboutState.installing, globalAboutState.progress, globalAboutState.errMsg
	globalAboutState.mu.Unlock()
	if installing || progress != 0.5 || errMsg != "" {
		t.Fatalf("安装成功状态错误: %v %v %q", installing, progress, errMsg)
	}
	fc.err = errors.New("安装失败")
	globalAboutState.mu.Lock()
	globalAboutState.installing = true
	globalAboutState.mu.Unlock()
	runAppUpdateInstall(st, fc)
	globalAboutState.mu.Lock()
	installing, errMsg = globalAboutState.installing, globalAboutState.errMsg
	globalAboutState.mu.Unlock()
	if installing || errMsg != "安装失败" {
		t.Fatalf("安装失败状态错误: %v %q", installing, errMsg)
	}
}

// readAboutState 读取关于页状态快照，避免测试中复制互斥锁。
func readAboutState() (checking, done bool, status AppUpdateStatus, errMsg string) {
	globalAboutState.mu.Lock()
	defer globalAboutState.mu.Unlock()
	return globalAboutState.checking, globalAboutState.done, globalAboutState.status, globalAboutState.errMsg
}

// TestAboutUpdateCheckStateTransitions 测试更新检查状态转换：有新版本、已是最新、出错。
func TestAboutUpdateCheckStateTransitions(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)

	// 有新版本
	resetAboutPageStateForTest()
	fc := &fakeUpdateClient{
		FakeClient: NewFakeClient(),
		version:    "1.2.3",
		status:     AppUpdateStatus{Current: "1.2.3", Latest: "1.2.4", URL: "https://example.com/dl", Available: true},
	}
	runAppUpdateCheck(st, fc)

	checking, done, status, errMsg := readAboutState()
	if checking || !done || errMsg != "" || !status.Available || status.Latest != "1.2.4" || status.URL != "https://example.com/dl" {
		t.Fatalf("unexpected available state: checking=%v done=%v status=%+v err=%q", checking, done, status, errMsg)
	}
	if fc.calls != 1 {
		t.Fatalf("expected 1 check call, got %d", fc.calls)
	}

	// 已是最新
	resetAboutPageStateForTest()
	fc = &fakeUpdateClient{
		FakeClient: NewFakeClient(),
		version:    "1.2.4",
		status:     AppUpdateStatus{Current: "1.2.4", Latest: "1.2.4"},
	}
	runAppUpdateCheck(st, fc)

	checking, done, status, errMsg = readAboutState()
	if checking || !done || errMsg != "" || status.Available {
		t.Fatalf("unexpected up-to-date state: checking=%v done=%v status=%+v err=%q", checking, done, status, errMsg)
	}

	// 检查出错
	resetAboutPageStateForTest()
	fc = &fakeUpdateClient{FakeClient: NewFakeClient(), err: errors.New("更新源不可用")}
	runAppUpdateCheck(st, fc)

	checking, done, status, errMsg = readAboutState()
	if checking || !done || errMsg != "更新源不可用" || status.Available {
		t.Fatalf("unexpected error state: checking=%v done=%v status=%+v err=%q", checking, done, status, errMsg)
	}
}

// TestAboutVersionAndClientDetection 测试版本号读取与更新检查入口的接口探测。
// 版本号在数据入口只取一次快照，所以每种客户端都先重置状态。
func TestAboutVersionAndClientDetection(t *testing.T) {
	st := NewSettingsState(settingsTestDir(t), nil, nil)

	// 未接入客户端：回退 dev，且无检查更新入口
	resetAboutPageStateForTest()
	if v := aboutVersion(st); v != "dev" {
		t.Fatalf("aboutVersion = %q, want dev", v)
	}
	if aboutUpdateClient(st) != nil {
		t.Fatal("expected no update client when chat state is nil")
	}

	// 客户端未实现 appUpdateClient：同样回退 dev
	resetAboutPageStateForTest()
	st.chat = &chatState{client: NewFakeClient()}
	if v := aboutVersion(st); v != "dev" {
		t.Fatalf("aboutVersion = %q, want dev for plain client", v)
	}
	if aboutUpdateClient(st) != nil {
		t.Fatal("expected no update client for plain client")
	}

	// 客户端实现 appUpdateClient：展示其版本号
	resetAboutPageStateForTest()
	st.chat = &chatState{client: &fakeUpdateClient{FakeClient: NewFakeClient(), version: "9.9.9"}}
	if v := aboutVersion(st); v != "9.9.9" {
		t.Fatalf("aboutVersion = %q, want 9.9.9", v)
	}
	if aboutUpdateClient(st) == nil {
		t.Fatal("expected update client to be detected")
	}

	// AppVersion() 返回空时回退 dev
	resetAboutPageStateForTest()
	st.chat = &chatState{client: &fakeUpdateClient{FakeClient: NewFakeClient()}}
	if v := aboutVersion(st); v != "dev" {
		t.Fatalf("aboutVersion = %q, want dev for empty version", v)
	}
}

// TestSettingsPageAbout_VersionRowLoadsOnce 测试版本号行可见，且多帧渲染只取一次版本快照。
func TestSettingsPageAbout_VersionRowLoadsOnce(t *testing.T) {
	resetAboutPageStateForTest()
	oldLoader := aboutVersionLoader
	var calls int
	aboutVersionLoader = func(client appUpdateClient) string {
		calls++
		return client.AppVersion()
	}
	t.Cleanup(func() { aboutVersionLoader = oldLoader })

	fc := &fakeUpdateClient{FakeClient: NewFakeClient(), version: "3.2.1"}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fc))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)

	waitFor(t, tt, func() bool { return hasText(tt, "版本号") && hasText(tt, "3.2.1") })
	for i := 0; i < 3; i++ {
		tt.Frame()
	}
	if !hasText(tt, "版本号") || !hasText(tt, "3.2.1") {
		t.Fatalf("版本号行应持续可见: %v", tt.Texts())
	}
	if calls != 1 {
		t.Fatalf("版本号只应在数据入口取一次，实际 %d 次", calls)
	}
}

func TestSettingsAbout_BackgroundUpdate(t *testing.T) {
	resetAboutPageStateForTest()
	fc := &fakeUpdateClient{FakeClient: NewFakeClient(), version: "1.0.0", latest: AppUpdateStatus{Latest: "1.1.0", URL: "https://example.com", Available: true}}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fc))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)
	waitFor(t, tt, func() bool {
		return hasText(tt, "发现新版本 v1.1.0") && hasText(tt, "前往下载页") && hasText(tt, "自动检查更新")
	})
	if fc.calls != 0 {
		t.Fatal("后台结果不应触发手动检查")
	}
	if !updateAvailable(fc) || updateAvailable(NewFakeClient()) {
		t.Fatal("更新提示状态不正确")
	}
	fc.latest.Available = false
	if updateAvailable(fc) {
		t.Fatal("没有新版本时不应显示提示")
	}
}

func TestSettingsNavUpdateDot(t *testing.T) {
	fc := &fakeUpdateClient{FakeClient: NewFakeClient()}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fc))
	tt := ui.NewTester(func() {
		renderSettingsNavItem(st, settingsNavDef{id: "about", title: "关于", icon: IconInfo()}, nil)
	}, 400, 100)
	tt.Frame()
	if _, ok := tt.Find("有新版本"); ok {
		t.Fatal("没有新版本时不应显示圆点")
	}
	fc.latest.Available = true
	st.handleConfigChanged()
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("有新版本"); !ok {
		t.Fatal("发现新版本时应显示圆点")
	}
	fc.latest.Available = false
	st.handleConfigChanged()
	tt.Frame()
	if _, ok := tt.Find("有新版本"); ok {
		t.Fatal("更新状态清除后应隐藏圆点")
	}
}

func TestSidebarUpdateCapsule(t *testing.T) {
	fc := &fakeUpdateClient{FakeClient: NewFakeClient()}
	chat := newChatState(fc)
	st := NewSettingsState(settingsTestDir(t), nil, chat)
	setChatSettings(chat, st)
	tt := ui.NewTester(func() { renderSidebarBottomBar(chat) }, 400, 100)

	tt.Frame()
	if _, ok := tt.Find("有新版本 9.9.9"); ok {
		t.Fatal("没有新版本时侧栏设置按钮不应显示版本胶囊")
	}
	fc.latest.Available = true
	fc.latest.Latest = "9.9.9"
	bumpSidebarSettingsSignal(chat)
	tt.Frame()
	tt.Advance(200 * time.Millisecond)
	if _, ok := tt.Find("有新版本 9.9.9"); !ok {
		t.Fatal("发现新版本时侧栏设置按钮应显示版本胶囊")
	}
}

// TestSettingsAbout_CheckUpdateRow 测试关于页检查更新行渲染并驱动状态切换。
func TestSettingsAbout_CheckUpdateRow(t *testing.T) {
	resetAboutPageStateForTest()
	fc := &fakeUpdateClient{
		FakeClient: NewFakeClient(),
		version:    "1.2.3",
		status:     AppUpdateStatus{Current: "1.2.3", Latest: "1.2.4", URL: "https://example.com/dl", Available: true},
	}
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(fc))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)

	waitFor(t, tt, func() bool {
		return hasText(tt, "1.2.3") && hasText(tt, "检查更新")
	})

	checkBtn, ok := tt.AccessByRole(ui.RoleButton, "检查更新")
	if !ok {
		t.Fatalf("找不到检查更新按钮: %v", tt.Texts())
	}
	tt.ClickAt(ui.Point{X: checkBtn.Bounds.X + checkBtn.Bounds.W/2, Y: checkBtn.Bounds.Y + checkBtn.Bounds.H/2})

	waitFor(t, tt, func() bool {
		return hasText(tt, "发现新版本 v1.2.4") && hasText(tt, "前往下载页")
	})
}

func TestUIReview14_AboutButtonsAndChangelogA11y(t *testing.T) {
	resetAboutPageStateForTest()
	t.Cleanup(resetAboutPageStateForTest)
	aboutChangelogExpanded = map[string]bool{}
	t.Cleanup(func() { aboutChangelogExpanded = map[string]bool{} })

	versions := changelogVersions()
	if len(versions) == 0 {
		t.Fatal("缺少更新日志版本")
	}
	firstVer := versions[0].Version

	fc := &generalAboutClient{&fakeUpdateClient{
		FakeClient: NewFakeClient(),
		version:    "1.2.3",
		status:     AppUpdateStatus{Current: "1.2.3", Latest: "1.2.4", URL: "https://example.com/dl", Available: true},
	}}
	st := NewSettingsState(filepath.Join(t.TempDir(), "very/long/data/directory/path/for/mcode/settings"), nil, newChatState(fc))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 640, 4000)

	label := "版本 " + firstVer
	waitFor(t, tt, func() bool {
		_, ok := tt.AccessNamed(label)
		return ok && hasText(tt, "检查更新") && hasText(tt, "导出…") && hasText(tt, "更改…")
	})
	if _, ok := tt.AccessNamed("about-changelog-header-" + firstVer); ok {
		t.Fatal("更新日志行无障碍标签不应暴露内部 key")
	}

	info, ok := tt.AccessNamed(label)
	if !ok || info.Expanded {
		t.Fatalf("初始版本行应为未展开状态: %+v ok=%v", info, ok)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	info, ok = tt.AccessNamed(label)
	if !ok || !info.Expanded {
		t.Fatalf("点击版本行后 Expanded 应为 true: %+v ok=%v", info, ok)
	}
	if err := tt.Click(label); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	info, ok = tt.AccessNamed(label)
	if !ok || info.Expanded {
		t.Fatalf("再次点击版本行后 Expanded 应恢复为 false: %+v ok=%v", info, ok)
	}

	globalAboutState.mu.Lock()
	globalAboutState.checking = true
	globalAboutState.exporting = true
	globalAboutState.mu.Unlock()
	st.publish(settingsDomainPage)
	tt.Frame()
	checkInfo, ok := tt.AccessByRole(ui.RoleButton, "检查更新")
	if !ok || !checkInfo.Disabled {
		t.Fatalf("检查更新进行中按钮应禁用: %+v ok=%v", checkInfo, ok)
	}
	exportInfo, ok := tt.AccessByRole(ui.RoleButton, "导出…")
	if !ok || !exportInfo.Disabled {
		t.Fatalf("导出诊断日志进行中按钮应禁用: %+v ok=%v", exportInfo, ok)
	}
}

func TestAboutCLIInstall(t *testing.T) {
	resetAboutPageStateForTest()
	t.Cleanup(resetAboutPageStateForTest)

	oldExe := aboutCLIExecutable
	oldInstall := aboutInstallCLI
	t.Cleanup(func() {
		aboutCLIExecutable = oldExe
		aboutInstallCLI = oldInstall
	})

	const fakeExe = "/Applications/MCode.app/Contents/MacOS/MCode"
	aboutCLIExecutable = func() string { return fakeExe }

	var (
		mu      sync.Mutex
		gotExe  string
		retPath string
		retErr  error
		gate    chan struct{}
		called  = make(chan struct{}, 4)
	)
	aboutInstallCLI = func(exe string) (string, error) {
		mu.Lock()
		gotExe = exe
		g := gate
		p, e := retPath, retErr
		mu.Unlock()
		if g != nil {
			<-g
		}
		called <- struct{}{}
		return p, e
	}

	st := NewSettingsState(settingsTestDir(t), nil, newChatState(&fakeUpdateClient{FakeClient: NewFakeClient(), version: "1.0.0"}))
	tt := ui.NewTester(func() { renderPageAbout(st) }, 1000, 4000)

	waitFor(t, tt, func() bool {
		return hasText(tt, "命令行工具") && hasText(tt, "安装 mcode 命令")
	})

	clickInstall := func() {
		btn, ok := tt.AccessByRole(ui.RoleButton, "安装 mcode 命令")
		if !ok {
			t.Fatalf("找不到安装 mcode 命令按钮: %v", tt.Texts())
		}
		tt.ClickAt(ui.Point{X: btn.Bounds.X + btn.Bounds.W/2, Y: btn.Bounds.Y + btn.Bounds.H/2})
	}

	// 1. 进行中禁用按钮，成功后显示安装路径。
	const installedPath = "/Users/alice/.local/bin/mcode"
	gateCh := make(chan struct{})
	mu.Lock()
	retPath, retErr, gate = installedPath, nil, gateCh
	mu.Unlock()

	clickInstall()
	waitFor(t, tt, func() bool {
		btn, ok := tt.AccessByRole(ui.RoleButton, "安装 mcode 命令")
		return ok && btn.Disabled
	})
	close(gateCh)
	<-called

	waitFor(t, tt, func() bool {
		btn, ok := tt.AccessByRole(ui.RoleButton, "安装 mcode 命令")
		return ok && !btn.Disabled && hasText(tt, "已安装到 "+installedPath)
	})
	mu.Lock()
	if gotExe != fakeExe {
		mu.Unlock()
		t.Fatalf("传入的 exe = %q, want %q", gotExe, fakeExe)
	}
	mu.Unlock()

	// 2. 取消授权时不显示错误文字，且清空上一次状态。
	mu.Lock()
	retPath, retErr, gate = "", clishim.ErrCanceled, nil
	mu.Unlock()

	clickInstall()
	<-called
	waitFor(t, tt, func() bool {
		globalAboutState.mu.Lock()
		installing := globalAboutState.installingCLI
		msg := globalAboutState.cliMsg
		errText := globalAboutState.cliErr
		globalAboutState.mu.Unlock()
		return !installing && msg == "" && errText == "" && !hasText(tt, "已安装到 "+installedPath)
	})
	if hasText(tt, clishim.ErrCanceled.Error()) {
		t.Fatalf("取消授权不应显示错误文本: %v", tt.Texts())
	}

	// 3. 其他错误时显示错误文字。
	mu.Lock()
	retPath, retErr, gate = "", errors.New("permission denied"), nil
	mu.Unlock()

	clickInstall()
	<-called
	waitFor(t, tt, func() bool {
		return hasText(tt, "permission denied")
	})

	if aboutFooterRowVisible("row-about-cli", true, true, false) {
		t.Fatal("hasCLI 为 false 时应隐藏命令行工具行")
	}
	if !aboutFooterRowVisible("row-about-cli", false, false, true) {
		t.Fatal("hasCLI 为 true 时应显示命令行工具行")
	}
}
