package mcodeui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTextDialogs_Resize(t *testing.T) {
	setAppReduceMotion(t, true)
	for _, tc := range []struct {
		name, key, label string
		open             func(*chatState)
		render           func(*chatState)
	}{
		{"output", toolOutputDialogKey, "tool-output-dialog-card", func(s *chatState) {
			s.openToolOutputDialog(Message{ToolName: "Bash"}, strings.Repeat("长输出\n", 100))
		}, renderToolOutputDialog},
		{"shortcuts", shortcutHelpKey, "shortcut-help-card", func(s *chatState) { s.toggleShortcutHelp() }, renderShortcutHelp},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			t.Cleanup(s.close)
			t.Cleanup(func() { modalDragReset(tc.key) })
			tc.open(s)
			tt := ui.NewTester(func() { tc.render(s) }, 1200, 1000)
			tt.Frame()
			initial, ok := tt.Find(tc.label)
			if !ok {
				t.Fatal("未找到弹窗")
			}
			x, y := initial.X+initial.W-4, initial.Y+initial.H-4
			tt.Press(ui.Point{X: x, Y: y}, 0)
			tt.MoveTo(ui.Point{X: x + 30, Y: y + 30})
			tt.Release(ui.Point{X: x + 30, Y: y + 30})
			tt.Frame()
			larger, ok := tt.Find(tc.label)
			if !ok || larger.W <= initial.W || larger.H <= initial.H {
				t.Fatalf("拖大前 %v，拖大后 %v", initial, larger)
			}
			x, y = larger.X+larger.W-4, larger.Y+larger.H-4
			tt.Press(ui.Point{X: x, Y: y}, 0)
			tt.MoveTo(ui.Point{X: x - 1100, Y: y - 900})
			tt.Release(ui.Point{X: x - 1100, Y: y - 900})
			tt.Frame()
			small, ok := tt.Find(tc.label)
			if !ok || small.W != 360 || small.H != 240 {
				t.Fatalf("最小尺寸 = %v", small)
			}
			tt.Key(0, ui.KeyEscape)
			tt.Frame()
			tc.open(s)
			s.invalidate()
			tt.Frame()
			reopened, ok := tt.Find(tc.label)
			if !ok || reopened.W != initial.W || reopened.H != initial.H {
				t.Fatalf("重新打开尺寸 = %v，初始 = %v", reopened, initial)
			}
			if tc.key == shortcutHelpKey {
				tt.Resize(500, 400)
				tt.Frame()
				clamped, ok := tt.Find(tc.label)
				if !ok || clamped.W != 500-modalDragPanelInset || clamped.H != 400-modalDragPanelInset {
					t.Fatalf("窗口缩小后快捷键弹窗尺寸 = %v，找到 = %v", clamped, ok)
				}
			}
		})
	}
}
