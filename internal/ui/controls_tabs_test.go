package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestTabButtonLabels(t *testing.T) {
	tester := ui.NewTester(func() {
		ui.Row().Children(func() {
			TabButton(TabButtonProps{Key: "active", Label: "已选标签", Active: func() bool { return true }}, nil)
			TabButton(TabButtonProps{Key: "inactive", Label: "其他标签"}, nil)
			TabButton(TabButtonProps{Key: "custom", Label: "自定义标签"}, func() {
				ui.Text("自定义内容")
			})
		})
	}, 500, 100)
	for _, label := range []string{"已选标签", "其他标签", "自定义标签", "自定义内容"} {
		if _, ok := tester.Find(label); !ok {
			t.Fatalf("找不到 %q", label)
		}
	}
}
