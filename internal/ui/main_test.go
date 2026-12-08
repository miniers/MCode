package mcodeui

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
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
	reportPath := os.Getenv("MCODE_UI_REACTIVITY_REPORT")
	probe := ui.NewTester(func() {}, 1, 1)
	code := m.Run()
	// 测试期间可能还有后台写 ui-state.json 的 goroutine 未结束，先等它们写完再删临时数据目录。
	waitUIStateWrites()
	cleanup()
	if reportPath != "" {
		if err := writeReactivityReport(reactivityReportPath(reportPath), probe); err != nil {
			fmt.Fprintf(os.Stderr, "reactivity report: %v\n", err)
		}
	}
	if code == 0 {
		if violations := productionReactivityViolations(probe.Untracked(), probe.StaticEffects(), probe.OwnedWrites(), probe.StoreWrites()); len(violations) > 0 {
			fmt.Fprintln(os.Stderr, "production reactivity violations detected:")
			for _, v := range violations {
				fmt.Fprintln(os.Stderr, v)
			}
			code = 1
		}
	}
	os.Exit(code)
}

func reactivityReportPath(p string) string {
	if info, err := os.Stat(p); err == nil && info.IsDir() {
		return filepath.Join(p, strconv.Itoa(os.Getpid())+".txt")
	}
	return p
}

func writeReactivityReport(path string, probe *ui.Tester) error {
	content := formatReactivityReport(probe.Untracked(), probe.StaticEffects(), probe.OwnedWrites(), probe.StoreWrites())
	return os.WriteFile(path, []byte(content), 0o644)
}

type reactivityEntryCount struct {
	entry string
	count int
}

func countSortedEntries(entries []string) []reactivityEntryCount {
	counts := make(map[string]int, len(entries))
	for _, entry := range entries {
		counts[entry]++
	}
	items := make([]reactivityEntryCount, 0, len(counts))
	for entry, count := range counts {
		items = append(items, reactivityEntryCount{entry: entry, count: count})
	}
	slices.SortFunc(items, func(a, b reactivityEntryCount) int {
		if c := cmp.Compare(b.count, a.count); c != 0 {
			return c
		}
		return cmp.Compare(a.entry, b.entry)
	})
	return items
}

func isProductionReactivityEntry(kind, entry string) bool {
	file := entry
	if i := strings.LastIndexByte(entry, ':'); i >= 0 {
		file = entry[:i]
	}
	file = strings.ReplaceAll(file, "\\", "/")
	if (strings.Contains(file, "/internal/ui/") || strings.HasPrefix(file, "internal/ui/")) && !strings.HasSuffix(file, "_test.go") {
		return true
	}
	return kind == "untracked" && strings.Contains(file, "/ui/markdown/")
}

func productionReactivityViolations(untracked, staticEffects, ownedWrites, storeWrites []string) []string {
	sections := []struct {
		kind    string
		entries []string
	}{
		{"untracked", untracked},
		{"static-effects", staticEffects},
		{"owned-writes", ownedWrites},
		{"store-writes", storeWrites},
	}
	var out []string
	for _, s := range sections {
		var matched []string
		for _, entry := range s.entries {
			if isProductionReactivityEntry(s.kind, entry) {
				matched = append(matched, entry)
			}
		}
		for _, it := range countSortedEntries(matched) {
			out = append(out, fmt.Sprintf("%s\t%d\t%s", s.kind, it.count, it.entry))
		}
	}
	return out
}

func formatReactivityReport(untracked, staticEffects, ownedWrites, storeWrites []string) string {
	var b strings.Builder
	sections := []struct {
		title   string
		entries []string
	}{
		{"## untracked", untracked},
		{"## static-effects", staticEffects},
		{"## owned-writes", ownedWrites},
		{"## store-writes", storeWrites},
	}
	for _, s := range sections {
		b.WriteString(s.title)
		b.WriteByte('\n')
		for _, it := range countSortedEntries(s.entries) {
			fmt.Fprintf(&b, "%d\t%s\n", it.count, it.entry)
		}
	}
	return b.String()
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

func TestReactivityReportFormat(t *testing.T) {
	got := formatReactivityReport(
		[]string{"b.go:2", "a.go:1", "b.go:2", "c.go:3", "b.go:2"},
		[]string{"s.go:9"},
		nil,
		[]string{"m.go:7"},
	)
	want := "## untracked\n3\tb.go:2\n1\ta.go:1\n1\tc.go:3\n## static-effects\n1\ts.go:9\n## owned-writes\n## store-writes\n1\tm.go:7\n"
	if got != want {
		t.Fatalf("formatReactivityReport = %q, want %q", got, want)
	}

	probe := ui.NewTester(func() {}, 1, 1)
	out := filepath.Join(t.TempDir(), "report.txt")
	if err := writeReactivityReport(out, probe); err != nil {
		t.Fatalf("writeReactivityReport unexpected error: %v", err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read report: %v", err)
	}
	for _, heading := range []string{"## untracked\n", "## static-effects\n", "## owned-writes\n", "## store-writes\n"} {
		if !strings.Contains(string(data), heading) {
			t.Fatalf("report missing heading %q:\n%s", heading, data)
		}
	}

	badPath := filepath.Join(t.TempDir(), "missing", "report.txt")
	if err := writeReactivityReport(badPath, probe); err == nil {
		t.Fatal("expected error writing to missing parent dir, got nil")
	}
}

func TestProductionReactivityViolations(t *testing.T) {
	got := productionReactivityViolations(
		[]string{
			"/repo/internal/ui/composer.go:12",
			"/repo/internal/ui/composer.go:12",
			"/repo/internal/ui/composer_test.go:88",
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/markdown/render.go:34",
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/editor/mount.go:56",
		},
		[]string{
			"internal/ui/theme.go:99",
			"/repo/internal/ui/theme_test.go:10",
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/markdown/render.go:40",
		},
		[]string{
			"/repo/internal/ui/settings.go:200",
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/markdown/render.go:41",
		},
		[]string{
			`/repo\internal\ui\chat.go:55`,
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/markdown/render.go:42",
			"/gomod/github.com/egoist/mygo@v1.0.0/ui/editor/mount.go:70",
		},
	)
	want := []string{
		"untracked\t2\t/repo/internal/ui/composer.go:12",
		"untracked\t1\t/gomod/github.com/egoist/mygo@v1.0.0/ui/markdown/render.go:34",
		"static-effects\t1\tinternal/ui/theme.go:99",
		"owned-writes\t1\t/repo/internal/ui/settings.go:200",
		"store-writes\t1\t/repo\\internal\\ui\\chat.go:55",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("productionReactivityViolations =\n%v\nwant:\n%v", got, want)
	}
}

func TestReactivityReportPath(t *testing.T) {
	dir := t.TempDir()
	wantInDir := filepath.Join(dir, strconv.Itoa(os.Getpid())+".txt")
	if got := reactivityReportPath(dir); got != wantInDir {
		t.Fatalf("reactivityReportPath(%q) = %q, want %q", dir, got, wantInDir)
	}

	missingFile := filepath.Join(dir, "report.txt")
	if got := reactivityReportPath(missingFile); got != missingFile {
		t.Fatalf("reactivityReportPath(%q) = %q, want %q", missingFile, got, missingFile)
	}
}
