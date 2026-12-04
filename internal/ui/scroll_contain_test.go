package mcodeui

import (
	"fmt"
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// TestContainScrollKeepsWheelInside 覆盖 containScroll：内层列表滚到顶或底后滚轮不再带动外层，
// 指针在内层外面时外层照常滚动，内层里的按钮仍可点击。
func TestContainScrollKeepsWheelInside(t *testing.T) {
	// TODO(mygo 1.0): a ui.ScrollState is made with ui.NewScrollState() and bound with .TrackScroll(state); read its X(), Y(), MaxX() and MaxY(), and scroll with state.ScrollTo(x, y) (math.MaxFloat32 is the end)
	var outer, inner ui.ScrollState
	clicks := 0
	tt := ui.NewTester(func() {
		ui.Column().Key("contain-page").
			Style(ui.Style{Width: s.Fill, Height: s.Fill, Padding: s.Pad(
				20)}).
			Children(func() {
				ui.ScrollView().Key("contain-outer").
					TrackScroll(&outer).
					Style(ui.Style{Width: 320, Height: 400}).
					Children(func() {
						ui.Column().Key("contain-outer-content").
							Style(ui.Style{Gap: 12}).
							Children(func() {
								ui.Text("外层空白").
									Style(ui.Style{FontSize: 12})
								scroll := ui.ScrollView().Key("contain-inner").
									Style(ui.Style{Width: 300, MaxHeight: 100})
								containScroll(scroll, &inner).Children(func() {
									ui.Column().Key("contain-inner-content").
										Style(ui.Style{Gap: 4}).
										Children(func() {
											// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
											for i := 0; i < 15; i++ {
												name := fmt.Sprintf("内层按钮 %d", i)
												ui.ButtonBase().Key(fmt.Sprintf("contain-item-%d", i)).
													Label(name).
													Style(ui.Style{Height: 20}).
													OnClick(func() { clicks++ }).
													Children(func() {
														ui.Text(name).Style(ui.Style{FontSize: 12})
													})
											}
										})
								})
								ui.Box().Key("contain-filler").
									Style(ui.Style{Width: 300, Height: 800, Background: ThemeSurface()})
							})
					})
			})
	}, 400, 600)

	// (c) 内层列表里的按钮仍可点击。
	if err := tt.Click("内层按钮 0"); err != nil {
		t.Fatalf("点击内层按钮失败: %v", err)
	}
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("内层按钮点击 %d 次，想要 1 次", clicks)
	}

	item, ok := tt.Find("内层按钮 0")
	if !ok {
		t.Fatalf("找不到内层按钮: %v", tt.Texts())
	}
	x, y := item.X+item.W/2, item.Y+item.H/2

	if inner.MaxY <= 0 {
		t.Fatalf("内层列表应可滚动，MaxY = %v", inner.MaxY)
	}

	// (a) 指针在内层列表上一直向下滚：内层到底后外层不再跟着滚。
	for i := 0; i < 20; i++ {
		tt.Scroll(x, y, 0, 100)
	}
	if math.Abs(float64(inner.Y-inner.MaxY)) > 0.5 {
		t.Fatalf("内层应滚到底 %v，实际 %v", inner.MaxY, inner.Y)
	}
	if outer.Y != 0 {
		t.Fatalf("内层到底后外层不应滚动，外层 Y = %v", outer.Y)
	}

	// 向上滚同样在内层顶部停住，不带动外层。
	for i := 0; i < 20; i++ {
		tt.Scroll(x, y, 0, -100)
	}
	if inner.Y != 0 {
		t.Fatalf("内层应回到顶部，实际 %v", inner.Y)
	}
	if outer.Y != 0 {
		t.Fatalf("内层到顶后外层不应滚动，外层 Y = %v", outer.Y)
	}

	// (b) 指针在内层列表外面滚动时，外层照常滚。
	blank, ok := tt.Find("外层空白")
	if !ok {
		t.Fatalf("找不到外层文字: %v", tt.Texts())
	}
	bx, by := blank.X+blank.W/2, blank.Y+blank.H/2
	tt.Scroll(bx, by, 0, 100)
	if outer.Y <= 0 {
		t.Fatalf("指针在内层外时应滚动外层，外层 Y = %v", outer.Y)
	}
}
