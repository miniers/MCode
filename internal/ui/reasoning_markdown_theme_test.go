package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestReasoningMarkdownFollowsTheme(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	s := &chatState{}
	t.Cleanup(func() {
		reasoningMDOptsMu.Lock()
		for k := range reasoningMDOpts {
			if k.state == s {
				delete(reasoningMDOpts, k)
			}
		}
		reasoningMDOptsMu.Unlock()
	})

	var opts *markdown.Options
	var expected style.Color
	tester := ui.NewTesterWith(func() {
		ui.Effect(func() {
			opts = reasoningMarkdownOptionsAt(s, 12)
			expected = ThemeSecondaryText()
		})
	}, 100, 100, ui.TesterOptions{Dark: false, ReduceMotion: true, Preferences: ui.Preferences{ReduceMotion: true}})

	tester.Frame()
	if opts == nil || opts.Theme == nil {
		t.Fatal("浅色主题下应初始化思考 Markdown 主题")
	}
	lightTheme := opts.Theme
	lightText := lightTheme.Text
	if lightText != expected {
		t.Fatalf("浅色思考正文颜色 = %v，期望 %v", lightText, expected)
	}

	tester.SetDark(true)
	tester.Frame()
	darkTheme := opts.Theme
	if darkTheme == nil || darkTheme == lightTheme {
		t.Fatal("切到深色主题时应新建思考 Markdown 主题")
	}
	if darkTheme.Text != expected || darkTheme.Text == lightText {
		t.Fatalf("深色思考正文颜色 = %v，期望 %v 且不同于浅色 %v", darkTheme.Text, expected, lightText)
	}

	tester.Frame()
	if opts.Theme != darkTheme {
		t.Fatal("主题不变时应复用原 Theme 指针")
	}
}
