package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPassThroughOverlayKeepsUnderlyingClick(t *testing.T) {
	clicked := false
	tt := ui.NewTester(func() {
		ui.Box().Style(style.Width(200), style.Height(100)).Children(func() {
			ui.Button("under").
				Style(style.Position(style.Absolute), style.Width(100), style.Height(40)).
				OnClick(func() { clicked = true })
			ui.Box().Style(style.Position(style.Absolute), style.Width(100), style.Height(40)).PassThrough(true)
		})
	}, 200, 100)

	tt.ClickAt(ui.Point{X: 50, Y: 20})
	if !clicked {
		t.Fatal("PassThrough(true) should keep the underlying button clickable")
	}
}
