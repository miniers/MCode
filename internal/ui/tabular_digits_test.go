package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTabularDigits(t *testing.T) {
	for _, overlay := range []bool{false, true} {
		name := "window"
		if overlay {
			name = "popover"
		}
		t.Run(name, func(t *testing.T) {
			open := true
			tt := ui.NewTester(func() {
				applyAppTheme()
				ui.Column().Style(ui.Style{Align: s.Start}).Children(func() {
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if overlay {
						anchor := ui.Box().Style(ui.Style{Width: 20, Height: 20})
						appPopover(anchor, &open, nil, func() {
							ui.Column().Style(ui.Style{Align: s.Start}).Children(func() {
								ui.Text("111").Style(ui.Style{FontSize: 32})
								ui.Text("888").Style(ui.Style{FontSize: 32})
							})
						})
					} else {
						ui.Text("111").Style(ui.Style{FontSize: 32})
						ui.Text("888").Style(ui.Style{FontSize: 32})
					}
				})
			}, 400, 300)
			tt.Frame()
			one, ok := tt.Find("111")
			if !ok {
				t.Fatal("111 not found")
			}
			eight, ok := tt.Find("888")
			if !ok {
				t.Fatal("888 not found")
			}
			if one.W != eight.W {
				t.Errorf("digit widths differ: 111=%v, 888=%v", one.W, eight.W)
			}
		})
	}
}
