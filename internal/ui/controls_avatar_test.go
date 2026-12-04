package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestAvatarContent(t *testing.T) {
	for _, tc := range []struct {
		name, text, want, absent string
		icon                     *ui.SVG
	}{
		{name: "  中文名 ", want: "中", absent: "中文名"},
		{name: "   ", absent: "中"},
		{name: "中文名", text: "👩‍💻", want: "👩‍💻", absent: "中"},
		{name: "中文名", text: "文字", icon: IconSearch(), absent: "文字"},
	} {
		t.Run(tc.name+tc.text, func(t *testing.T) {
			tester := ui.NewTester(func() {
				Avatar(AvatarProps{Name: tc.name, Text: tc.text, Icon: tc.icon, Size: 40, FontSize: 16}).Label("头像外框")
			}, 100, 100)
			if tc.want != "" && !hasText(tester, tc.want) {
				t.Errorf("头像没有显示 %q", tc.want)
			}
			if tc.absent != "" && hasText(tester, tc.absent) {
				t.Errorf("头像不应显示 %q", tc.absent)
			}
			if tc.icon != nil && hasText(tester, "中") {
				t.Error("图标存在时不应显示名字首字")
			}
			r, ok := tester.Find("头像外框")
			if !ok || r.W != 40 || r.H != 40 {
				t.Errorf("头像尺寸 = %v，存在 = %v", r, ok)
			}
		})
	}
}

func TestAvatarInsideButton(t *testing.T) {
	clicks := 0
	tester := ui.NewTester(func() {
		ui.ButtonBase().Style(ui.Style{Width: 40, Height: 40}).Label("头像按钮").OnClick(func() { clicks++ }).Children(func() {
			Avatar(AvatarProps{Name: "中文", Size: 30, FontSize: 14})
		})
	}, 100, 100)
	if err := tester.Click("头像按钮"); err != nil {
		t.Fatal(err)
	}
	if clicks != 1 {
		t.Fatalf("点击次数 = %d", clicks)
	}
}

func TestAvatarGradientAndIconScale(t *testing.T) {
	base := ThemeIdentity("aria")
	textTester := ui.NewTester(func() {
		Avatar(AvatarProps{
			Name:       "Aria",
			Size:       40,
			FontSize:   16,
			Foreground: s.Hex("#FFFFFF"),
			Background: base,
			Gradient:   true,
		}).Label("渐变文字头像")
	}, 100, 100)
	if !hasText(textTester, "A") {
		t.Error("渐变文字头像未显示首字 A")
	}
	if r, ok := textTester.Find("渐变文字头像"); !ok || r.W != 40 || r.H != 40 {
		t.Errorf("渐变文字头像尺寸 = %v，存在 = %v", r, ok)
	}
	if textTester.FrameRequested() {
		t.Error("渐变头像应为静态绘制，不应触发下一帧动画")
	}

	iconTester := ui.NewTester(func() {
		Avatar(AvatarProps{
			Name:       "Aria",
			Icon:       IconSearch(),
			Size:       36,
			FontSize:   14,
			Foreground: base,
			Background: base.Alpha(0.16),
			Border:     base.Alpha(0.32),
			Gradient:   true,
		}).Label("渐变图标头像")
	}, 100, 100)
	if hasText(iconTester, "A") {
		t.Error("渐变图标头像不应显示名字首字")
	}
	if r, ok := iconTester.Find("渐变图标头像"); !ok || r.W != 36 || r.H != 36 {
		t.Errorf("渐变图标头像尺寸 = %v，存在 = %v", r, ok)
	}
	if iconTester.FrameRequested() {
		t.Error("渐变图标头像应为静态绘制，不应触发下一帧动画")
	}
}
