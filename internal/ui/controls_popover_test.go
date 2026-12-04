package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestPopoverCardDismissedAfterOutsideClick(t *testing.T) {
	open, dismissed := ui.NewSignal(true), 0
	tt := ui.NewTester(func() {
		ui.Box().Style(ui.Style{Width: s.Fill, Height: s.Fill}).Children(func() {
			anchor := ui.Box().Style(ui.Style{Position: s.Absolute, Left: 20, Top: 20, Width: 80, Height: 24})
			PopoverCard(anchor, PopoverProps{Open: open, Width: 120, OnDismiss: func() { dismissed++ }}, func() {
				ui.Text("浮层内容")
			})
		})
	}, 400, 300)
	tt.Frame()
	tt.Frame()
	tt.ClickAt(ui.Point{X: 350, Y: 250})
	tt.Frame()
	if open.Peek() || dismissed != 1 {
		t.Fatalf("点击外部后 open=%v，回调次数=%d", open.Peek(), dismissed)
	}
}

func TestPopoverCardClosedDoesNotRender(t *testing.T) {
	open, rendered := ui.NewSignal(false), 0
	tt := ui.NewTester(func() {
		anchor := ui.Box().Style(ui.Style{Width: 80, Height: 24})
		PopoverCard(anchor, PopoverProps{Open: open}, func() { rendered++ })
		PopoverCard(anchor, PopoverProps{}, func() { rendered++ })
	}, 400, 300)
	tt.Frame()
	if rendered != 0 {
		t.Fatalf("关闭的浮层渲染了 %d 次", rendered)
	}
}
