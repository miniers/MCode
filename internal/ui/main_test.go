package mcodeui

import (
	"os"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// appLocaleCalls 记录测试期间 setAppLocale 收到的语言：测试绝不能调用真实的
// mygo.App.SetLocale，它会写入系统 defaults。
var (
	appLocaleCallsMu sync.Mutex
	appLocaleCalls   []string
)

func recordedAppLocaleCalls() []string {
	appLocaleCallsMu.Lock()
	defer appLocaleCallsMu.Unlock()
	return append([]string(nil), appLocaleCalls...)
}

// resetAppLanguageForTest 清空调用记录与已应用语言缓存，并在测试结束时再清一次。
func resetAppLanguageForTest(t *testing.T) {
	t.Helper()
	reset := func() {
		appLocaleCallsMu.Lock()
		appLocaleCalls = nil
		appLocaleCallsMu.Unlock()
		appLanguage.mu.Lock()
		appLanguage.set, appLanguage.tag = false, ""
		appLanguage.mu.Unlock()
	}
	reset()
	t.Cleanup(reset)
}

// testLocale 是测试里界面显示的语言。mygo 首次解析后会缓存语言，中途改 MYGO_LOCALE 不再生效，
// 所以用 i18n.SetLocaleFunc 固定；需要英文的测试用 useTestLocale 切换。
var testLocale atomic.Value

func init() { testLocale.Store("zh-Hans") }

// useTestLocale 把测试界面语言切到 tag，测试结束时恢复为 zh-Hans。
func useTestLocale(t *testing.T, tag string) {
	t.Helper()
	testLocale.Store(tag)
	t.Cleanup(func() { testLocale.Store("zh-Hans") })
}

func TestMain(m *testing.M) {
	i18n.SetLocaleFunc(func() string { return testLocale.Load().(string) })
	if got := locale.T("commonCancel"); got != "取消" {
		panic("测试语言未固定为 zh-Hans：" + got)
	}
	setAppLocale = func(tag string) {
		appLocaleCallsMu.Lock()
		appLocaleCalls = append(appLocaleCalls, tag)
		appLocaleCallsMu.Unlock()
	}
	applyThemeSource = func(mygo.ThemeSource) {}
	// 测试使用内存密钥存储，避免访问本机钥匙串。
	newStewardSecretStore = func() config.SecretStore { return config.NewMemorySecretStore() }
	// 休眠提示音在测试里静音，避免测试进程打开音频设备。
	playDormantChimeFn = func() {}
	// headless 测试没有主循环，mygo.RunOnMain 会永久阻塞；验证原生浮窗的测试自行替换（见 flyout_test.go）。
	flyoutRunOnMain = func(func()) {}

	// 自建 worktree 重新识别也有限频；测试需要每次 messagesRev 变化都立即重新识别，故置 0。
	aiWorktreeRedetectInterval = 0

	// 配置会从数据目录读取，开启界面状态持久化的测试会读写 ui-state.json；
	// 不论环境里是否已有 MCODE_DATA（比如从 MCode 内的终端继承），都隔离到临时目录，
	// 避免测试读写开发者真实数据。
	cleanup := func() {}
	_ = os.Unsetenv("MCODE_DATA_INHERITED")
	if dir, err := os.MkdirTemp("", "mcode-ui-test"); err == nil {
		_ = os.Setenv("MCODE_DATA", dir)
		cleanup = func() { _ = os.RemoveAll(dir) }
	}

	// 测试没有 mygo 主循环，RunOnMain 会阻塞。
	settingsWindowOpener = openSettingsWindowHeadless
	settingsWindowInline = true
	gitPRWindowOpener = func(*chatState) {}
	gitPRWindowCloser = func() {}
	code := m.Run()
	// 测试期间可能还有后台写 ui-state.json 的 goroutine 未结束，先等它们写完再删临时数据目录。
	waitUIStateWrites()
	cleanup()
	os.Exit(code)
}

// settingsTestDir 返回测试用数据目录：删除目录前先等设置页后台写缓存的 goroutine 结束，
// 否则它们可能在 RemoveAll 期间写入文件，导致 "directory not empty" 偶发失败。
func settingsTestDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// t.Cleanup 后进先出：此处注册的等待先于 TempDir 的删除执行。
	t.Cleanup(func() {
		settingsSaveWriters.Wait()
		providerStatusCacheWriters.Wait()
		waitUIStateWrites()
	})
	return dir
}
