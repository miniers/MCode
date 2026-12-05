package mcodeui

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"mcode/internal/testenv"
)

const testProjectIconSVG = `<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" viewBox="0 0 16 16"><rect width="16" height="16" fill="#ff0000"/></svg>`

// testProjectIconPNG 生成 16×16 纯红 PNG。
func testProjectIconPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func writeProjectIconTestFile(t *testing.T, root, rel string, data []byte) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func useProjectIconDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	SetUIStateDataDir(dir)
	t.Cleanup(func() { SetUIStateDataDir("") })
	return dir
}

func TestProjectIconFindsWebPublicFavicon(t *testing.T) {
	root := t.TempDir()
	want := writeProjectIconTestFile(t, root, "web/public/favicon.svg", []byte(testProjectIconSVG))
	if got := findProjectIconFile(root); got != want {
		t.Fatalf("findProjectIconFile = %q, want %q", got, want)
	}
}

func TestProjectIconOrderPrefersFaviconPng(t *testing.T) {
	root := t.TempDir()
	want := writeProjectIconTestFile(t, root, "favicon.png", testProjectIconPNG(t))
	writeProjectIconTestFile(t, root, "logo.svg", []byte(testProjectIconSVG))
	if got := findProjectIconFile(root); got != want {
		t.Fatalf("findProjectIconFile = %q, want %q", got, want)
	}
}

func TestProjectIconIgnoresIcoAndDirectories(t *testing.T) {
	root := t.TempDir()
	writeProjectIconTestFile(t, root, "favicon.ico", []byte("ico"))
	if err := os.MkdirAll(filepath.Join(root, "logo.png"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := findProjectIconFile(root); got != "" {
		t.Fatalf("findProjectIconFile = %q, want empty", got)
	}
	if got := findProjectIconFile(""); got != "" {
		t.Fatalf("空根目录应返回空，got %q", got)
	}
}

func TestProjectIconManualOverridesAutoAndClearRestores(t *testing.T) {
	dataDir := useProjectIconDataDir(t)
	root := t.TempDir()
	auto := writeProjectIconTestFile(t, root, "favicon.png", testProjectIconPNG(t))
	picked := writeProjectIconTestFile(t, t.TempDir(), "mine.svg", []byte(testProjectIconSVG))

	if got := resolveProjectIconFile("p1", root); got != auto {
		t.Fatalf("没有手动图标时 resolve = %q, want %q", got, auto)
	}
	if err := setProjectIcon("p1", picked); err != nil {
		t.Fatal(err)
	}
	manual := filepath.Join(dataDir, "project-icons", "p1.svg")
	if got := resolveProjectIconFile("p1", root); got != manual {
		t.Fatalf("手动图标应优先，resolve = %q, want %q", got, manual)
	}
	if err := clearProjectIcon("p1"); err != nil {
		t.Fatal(err)
	}
	if got := resolveProjectIconFile("p1", root); got != auto {
		t.Fatalf("清除后应回到自动结果，resolve = %q, want %q", got, auto)
	}
	if err := clearProjectIcon("p1"); err != nil {
		t.Fatalf("重复清除不应报错: %v", err)
	}
}

func TestProjectIconSetReplacesOldExtensionAndValidates(t *testing.T) {
	dataDir := useProjectIconDataDir(t)
	src := t.TempDir()
	pngFile := writeProjectIconTestFile(t, src, "a.PNG", testProjectIconPNG(t))
	svgFile := writeProjectIconTestFile(t, src, "b.svg", []byte(testProjectIconSVG))
	iconDir := filepath.Join(dataDir, "project-icons")

	if err := setProjectIcon("p1", pngFile); err != nil {
		t.Fatal(err)
	}
	if err := setProjectIcon("p1", svgFile); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(iconDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "p1.svg" {
		t.Fatalf("扩展名变化后只应留下 p1.svg，got %v", entries)
	}

	bad := writeProjectIconTestFile(t, src, "bad.png", []byte("not an image"))
	if err := setProjectIcon("p1", bad); err == nil {
		t.Fatal("无法解码的图片应返回错误")
	}
	ico := writeProjectIconTestFile(t, src, "x.ico", []byte("ico"))
	if err := setProjectIcon("p1", ico); err == nil {
		t.Fatal("不支持的扩展名应返回错误")
	}
	for _, id := range []string{"", "..", "../x", `a\b`} {
		if err := setProjectIcon(id, pngFile); err == nil {
			t.Fatalf("项目 ID %q 不合法，应返回错误", id)
		}
	}
	if manualProjectIconFile("p1") == "" {
		t.Fatal("失败的设置不应删掉已有的手动图标")
	}
}

func TestProjectIconDecode(t *testing.T) {
	dir := t.TempDir()
	pngPath := writeProjectIconTestFile(t, dir, "i.png", testProjectIconPNG(t))
	svgPath := writeProjectIconTestFile(t, dir, "i.svg", []byte(testProjectIconSVG))
	badPath := writeProjectIconTestFile(t, dir, "bad.png", []byte("nope"))

	if _, ok := loadProjectIcon(pngPath).(*ui.Bitmap); !ok {
		t.Fatal("PNG 应解码为 *ui.Bitmap")
	}
	if _, ok := loadProjectIcon(svgPath).(*ui.SVG); !ok {
		t.Fatal("SVG 应解码为 *ui.SVG")
	}
	if loadProjectIcon(badPath) != nil {
		t.Fatal("损坏的图片应返回 nil")
	}
	if loadProjectIcon(filepath.Join(dir, "missing.png")) != nil || loadProjectIcon("") != nil {
		t.Fatal("不存在的文件应返回 nil")
	}
}

func TestProjectIconSkipsOversizedFile(t *testing.T) {
	useProjectIconDataDir(t)
	dir := t.TempDir()
	// PNG 解码器忽略尾部多余字节：不设大小上限的话，这个文件能正常解码。
	big := append(testProjectIconPNG(t), make([]byte, projectIconMaxBytes)...)
	p := writeProjectIconTestFile(t, dir, "big.png", big)
	if loadProjectIcon(p) != nil {
		t.Fatal("超过 2 MB 的文件应被跳过")
	}
	if err := setProjectIcon("p1", p); err == nil {
		t.Fatal("超过 2 MB 的文件不应被设为手动图标")
	}
}

// 整体刷新期间手动改过的项目，刷新结果不能覆盖它的缓存。
func TestProjectIconRefreshKeepsEditedProject(t *testing.T) {
	useProjectIconDataDir(t)
	old := projectPathMissing
	t.Cleanup(func() { projectPathMissing = old })
	entered := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	projectPathMissing = func(string) bool {
		if calls.Add(1) == 1 {
			close(entered)
			<-release
		}
		return false
	}

	s := newChatState(nil)
	t.Cleanup(s.close)
	s.projects = []Project{{ID: "p", Path: t.TempDir()}}
	refreshProjectPathStatus(s)
	<-entered

	sentinel := loadProjectIcon(writeProjectIconTestFile(t, t.TempDir(), "i.png", testProjectIconPNG(t)))
	s.mu.Lock()
	s.projectIconEdit = map[string]uint64{"p": 1}
	s.projectIcons = map[string]ui.ImageSource{"p": sentinel}
	s.projectIconManual = map[string]bool{"p": true}
	s.mu.Unlock()
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		done := s.projectPathsMissing != nil
		got := s.projectIcons["p"]
		manual := s.projectIconManual["p"]
		s.mu.Unlock()
		if done {
			if got != sentinel || !manual {
				t.Fatalf("刷新覆盖了手动改动: icon=%v manual=%v", got, manual)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("项目路径状态未更新")
}

func TestProjectIconReloadUpdatesCache(t *testing.T) {
	useProjectIconDataDir(t)
	old := projectPathMissing
	t.Cleanup(func() { projectPathMissing = old })
	projectPathMissing = func(string) bool { return false }

	s := newChatState(nil)
	t.Cleanup(s.close)
	s.projects = []Project{{ID: "p", Path: t.TempDir()}}
	waitIcon := func(wantIcon, wantManual bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			s.mu.Lock()
			icon, manual := s.projectIcons["p"] != nil, s.projectIconManual["p"]
			s.mu.Unlock()
			if icon == wantIcon && manual == wantManual {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatalf("缓存未达到 icon=%v manual=%v", wantIcon, wantManual)
	}

	picked := writeProjectIconTestFile(t, t.TempDir(), "mine.png", testProjectIconPNG(t))
	if err := setProjectIcon("p", picked); err != nil {
		t.Fatal(err)
	}
	s.reloadProjectIcon("p")
	waitIcon(true, true)

	s.resetProjectIcon("p")
	waitIcon(false, false)
}

// 项目行：缓存有图标且开关开启时画图片，关闭时画文件夹图标。
func TestProjectIconSidebarRowDrawsImage(t *testing.T) {
	testenv.TempHome(t)
	useProjectIconDataDir(t)
	root := t.TempDir()
	writeProjectIconTestFile(t, root, "favicon.png", testProjectIconPNG(t))

	fake := NewFakeClient()
	now := time.Now()
	fake.SetProjectsAndThreads(
		[]Project{{ID: "p1", Name: "项目一", Path: root}},
		map[string][]Thread{"p1": {{ID: "t1", ProjectID: "p1", Title: "会话一", UpdatedAt: now}}},
	)
	state, view := buildRoot(fake, WithSettings(t.TempDir(), nil))
	t.Cleanup(state.close)
	tt := ui.NewTester(view, 1000, 700)

	hasIcon := func() bool {
		tt.Frame()
		name, ok := tt.Find("项目一")
		if !ok {
			return false
		}
		img := tt.Image()
		for y := int(name.Y); y < int(name.Y+name.H); y++ {
			for x := int(name.X) - 24; x < int(name.X); x++ {
				if x < 0 {
					continue
				}
				if r, g, b, _ := img.At(x, y).RGBA(); r>>8 > 200 && g>>8 < 60 && b>>8 < 60 {
					return true
				}
			}
		}
		return false
	}
	setEnabled := func(on bool) {
		st := getChatSettings(state)
		st.cfgMu.Lock()
		st.cfg.Appearance.ProjectIcons = on
		st.cfgMu.Unlock()
		st.notifySettingsDependents()
	}

	waitFor(t, tt, hasIcon)
	setEnabled(false)
	// 缓存由后台 goroutine 异步清空，因此与图标消失一起等待。
	waitFor(t, tt, func() bool {
		if hasIcon() {
			return false
		}
		state.mu.Lock()
		cached := len(state.projectIcons)
		state.mu.Unlock()
		return cached == 0
	})
	setEnabled(true)
	waitFor(t, tt, hasIcon)
}
