package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestReviewContentForNilPanel(t *testing.T) {
	s := newChatState(NewFakeClient())
	t.Cleanup(s.close)

	key := reviewDiffKey{threadID: "t1", path: "main.go"}
	entry := reviewContentFor(s, nil, key)
	if entry != (reviewContentEntry{}) {
		t.Fatalf("dp 为 nil 时应返回零值，实际为 %+v", entry)
	}
	if !diffPanelMu.TryLock() {
		t.Fatal("reviewContentFor(nil) 返回后 diffPanelMu 未释放")
	}
	diffPanelMu.Unlock()

	tt := ui.NewTester(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			renderReviewFile(s, nil, "t1", ReviewSnapshot{}, ReviewFile{Path: "main.go"}, false, 0, "m1")
		})
	}, 800, 400)
	tt.Frame()
	if !diffPanelMu.TryLock() {
		t.Fatal("renderReviewFile(nil) 渲染后 diffPanelMu 未释放")
	}
	diffPanelMu.Unlock()
}
