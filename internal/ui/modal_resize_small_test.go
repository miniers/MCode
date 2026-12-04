package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSmallDialogs_Resize(t *testing.T) {
	for _, tc := range []struct {
		name, key, card string
		open            func(*chatState)
		render          func(*chatState)
	}{
		{"context", modalDragContextCreate, "context-create-card", func(s *chatState) { getContextPanelState(s).creating = true }, renderContextCreateDialog},
		{"file-manager", modalDragFileManagerOp, "file-manager-ops-card", func(s *chatState) { s.openFileManagerOpsDialog(fileManagerOpsNewFile, "", "") }, renderFileManagerOpsDialog},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newChatState(NewFakeClient())
			t.Cleanup(s.close)
			t.Cleanup(func() { modalDragReset(tc.key) })
			visible := ui.NewSignal(true)
			tc.open(s)
			tt := ui.NewTester(func() {
				ui.Show(visible, func() {
					tc.render(s)
				})
			}, 1200, 1000)
			tt.Frame()
			initial, ok := tt.Find(tc.card)
			if !ok {
				t.Fatal("未找到弹窗")
			}
			if _, ok := tt.Find("调整弹窗大小"); !ok {
				t.Fatal("未找到缩放抓手")
			}
			x, y := initial.X+initial.W-4, initial.Y+initial.H-4
			tt.Press(ui.Point{X: x, Y: y}, 0)
			tt.MoveTo(ui.Point{X: x + 30, Y: y + 30})
			tt.Release(ui.Point{X: x + 30, Y: y + 30})
			tt.Frame()
			larger, ok := tt.Find(tc.card)
			if !ok || larger.W <= initial.W || larger.H <= initial.H {
				t.Fatalf("拖大前 %v，拖大后 %v", initial, larger)
			}
			if err := tt.Click("取消"); err != nil {
				t.Fatal(err)
			}
			visible.Set(false)
			tt.Frame()
			tc.open(s)
			s.invalidate()
			visible.Set(true)
			tt.Frame()
			reopened, ok := tt.Find(tc.card)
			if !ok || reopened.W != initial.W || reopened.H != initial.H {
				t.Fatalf("重新打开尺寸 = %v，初始 = %v", reopened, initial)
			}
		})
	}
}
