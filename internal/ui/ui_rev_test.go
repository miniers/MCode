package mcodeui

import (
	"strconv"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestUIRevAutoBindsOnTrack(t *testing.T) {
	var r uiRev
	tt := ui.NewTester(func() {
		ui.Text(func() string {
			r.subscribe()
			return strconv.FormatUint(r.n.Load(), 10)
		})
	}, 200, 100)
	if !hasText(tt, "0") {
		t.Fatalf("初始文本应为 0：%q", tt.Texts())
	}

	r.bump()
	tt.Frame()
	if !hasText(tt, "1") {
		t.Fatalf("bump 后文本应更新为 1：%q", tt.Texts())
	}
}
