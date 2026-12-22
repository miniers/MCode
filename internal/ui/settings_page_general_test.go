package mcodeui

import (
	"errors"
	"runtime"
	"sync"
	"testing"

	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
)

type generalAboutClient struct{ *fakeUpdateClient }

func (generalAboutClient) ExportDiagnosticsTo(string) error { return nil }

func TestSettingsTrayPlatform(t *testing.T) {
	if got := trayIconTitle("windows"); got != "托盘图标" {
		t.Errorf("Windows 托盘标题: %q", got)
	}
	if got := trayIconTitle("darwin"); got != "菜单栏图标" {
		t.Errorf("macOS 托盘标题: %q", got)
	}
	for _, section := range pageGeneral.Sections {
		for _, row := range section.Rows {
			if row.ID == "row-tray-quota" {
				if got := settingVisible(nil, row); got != (runtime.GOOS == "darwin") {
					t.Errorf("额度开关可见性: %v", got)
				}
				return
			}
		}
	}
	t.Fatal("缺少额度开关")
}

func TestUIReview14_GeneralGlobalShortcutStackedLayout(t *testing.T) {
	var found bool
	for _, section := range pageGeneral.Sections {
		for _, row := range section.Rows {
			if row.ID != "row-global-shortcut" {
				continue
			}
			found = true
			cc, ok := row.Control.(customControl)
			if !ok || !cc.fullWidth {
				t.Fatalf("全局快捷键行应使用 customFullWidth 走堆叠布局，实际: %T %+v", row.Control, row.Control)
			}
		}
	}
	if !found {
		t.Fatal("缺少全局快捷键行声明")
	}

	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.open = true
	st.currentPage = "general"
	tt := ui.NewTester(func() { renderSettingsWindow(st) }, 640, 1400)
	tt.Frame()

	titleRect, ok := tt.Find("全局快捷键")
	if !ok {
		t.Fatalf("找不到全局快捷键标题: %v", tt.Texts())
	}
	swRect, ok := tt.Find("切换全局快捷键")
	if !ok {
		t.Fatal("找不到切换全局快捷键开关")
	}
	inputRect, ok := tt.Find("全局快捷键输入")
	if !ok {
		t.Fatal("找不到全局快捷键输入框")
	}
	cardRect, ok := tt.Find("设置卡片 general.shortcuts")
	if !ok {
		t.Fatal("找不到快捷键设置卡片")
	}

	if swRect.Y <= titleRect.Y || inputRect.Y <= titleRect.Y {
		t.Fatalf("全局快捷键行应上下堆叠: title=%+v sw=%+v input=%+v", titleRect, swRect, inputRect)
	}
	wantInputW := settingsTextFieldWidth - 2*Space3 - 2
	if inputRect.W != wantInputW {
		t.Fatalf("全局快捷键输入框宽度 = %v，期望 %v", inputRect.W, wantInputW)
	}
	if inputRect.X+inputRect.W > cardRect.X+cardRect.W || inputRect.X+inputRect.W > 640 {
		t.Fatalf("640pt 窄窗下全局快捷键输入框溢出: input=%+v card=%+v", inputRect, cardRect)
	}
}

func TestSettings_PermissionModeDisplayFollowsEditWhenNotLocked(t *testing.T) {
	fake := NewFakeClient()
	dataDir := settingsTestDir(t)
	tt := ui.NewTester(Root(fake, WithSettings(dataDir, nil), WithLaunchMode(config.ModeFullAccess)), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "设置")
	})
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click '设置' failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "默认权限") && hasText(tt, "完全访问")
	})

	if err := tt.Click("完全访问"); err != nil {
		t.Fatalf("open permission picker failed: %v", err)
	}
	waitFor(t, tt, func() bool { return hasText(tt, "监督") })
	if err := tt.Click("监督"); err != nil {
		t.Fatalf("click option '监督' failed: %v", err)
	}

	waitFor(t, tt, func() bool {
		return hasText(tt, "监督") && !hasText(tt, "完全访问")
	})
}

func TestSettings_PermissionModeDisplayUsesLaunchModeWhenLocked(t *testing.T) {
	fake := NewFakeClient()
	dataDir := settingsTestDir(t)
	locked := map[string]bool{"mode": true}
	tt := ui.NewTester(Root(fake, WithSettings(dataDir, locked), WithLaunchMode(config.ModeReadOnly)), 1000, 700)

	waitFor(t, tt, func() bool {
		return hasText(tt, "设置")
	})
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click '设置' failed: %v", err)
	}
	waitFor(t, tt, func() bool {
		return hasText(tt, "默认权限") && hasText(tt, "只读") && hasText(tt, "由启动参数指定（当前："+config.ModeReadOnly+"）")
	})
	if hasText(tt, "完全访问") {
		t.Fatalf("锁定时不应显示磁盘默认的完全访问: %v", tt.Texts())
	}
}

// stubOpenAtLogin 用内存里的假系统状态替换登录项调用，测试绝不碰真实登录项。
func stubOpenAtLogin(t *testing.T, packaged bool) (system func() bool, setSystem func(open bool, writeErr error)) {
	t.Helper()
	var mu sync.Mutex
	var open bool
	var fail error
	oldPackaged, oldRead, oldWrite := openAtLoginPackaged, readOpenAtLogin, writeOpenAtLogin
	t.Cleanup(func() { openAtLoginPackaged, readOpenAtLogin, writeOpenAtLogin = oldPackaged, oldRead, oldWrite })
	openAtLoginPackaged = func() bool { return packaged }
	readOpenAtLogin = func() bool {
		mu.Lock()
		defer mu.Unlock()
		return open
	}
	writeOpenAtLogin = func(v bool) error {
		mu.Lock()
		defer mu.Unlock()
		if fail == nil {
			open = v
		}
		return fail
	}
	return readOpenAtLogin, func(v bool, err error) {
		mu.Lock()
		defer mu.Unlock()
		open, fail = v, err
	}
}

func newOpenAtLoginTester(t *testing.T) (*SettingsState, *ui.Tester) {
	t.Helper()
	st := NewSettingsState(settingsTestDir(t), nil, newChatState(NewFakeClient()))
	st.open = true
	st.currentPage = "general"
	return st, ui.NewTester(func() { renderSettingsWindow(st) }, 960, 1400)
}

func TestOpenAtLogin_Toggle(t *testing.T) {
	system, setSystem := stubOpenAtLogin(t, true)
	setSystem(true, nil) // 系统里已开启：打开设置页应读到它
	st, tt := newOpenAtLoginTester(t)
	waitFor(t, tt, func() bool { return st.openAtLogin.Peek() })

	for _, want := range []bool{false, true} {
		if err := tt.Click("切换登录时启动"); err != nil {
			t.Fatal(err)
		}
		waitFor(t, tt, func() bool { return system() == want && st.openAtLogin.Peek() == want })
	}
	assertReactiveClean(t, tt, "settings_page_general")
}

func TestOpenAtLogin_WriteFailureRestoresAndToasts(t *testing.T) {
	system, setSystem := stubOpenAtLogin(t, true)
	setSystem(false, errors.New("登录项写入失败"))
	st, tt := newOpenAtLoginTester(t)
	tt.Frame()
	if err := tt.Click("切换登录时启动"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, tt, func() bool { return tt.HasText("登录项写入失败") && !st.openAtLogin.Peek() })
	if system() {
		t.Fatal("写入失败后系统状态不应改变")
	}
}

func TestOpenAtLogin_HiddenWhenNotPackaged(t *testing.T) {
	stubOpenAtLogin(t, false)
	_, tt := newOpenAtLoginTester(t)
	tt.Frame()
	if tt.HasText("登录时启动") {
		t.Fatal("未打包时不应显示「登录时启动」")
	}
}
