package mcodeui

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestSectionCardContent(t *testing.T) {
	tt := ui.NewTester(func() {
		SectionCard("section", "设置分组", func() { ui.Text("分组内容") })
	}, 400, 200)
	if !hasText(tt, "设置分组") || !hasText(tt, "分组内容") {
		t.Fatal("分组标题或内容未显示")
	}
}

func TestBannerTonesAndAction(t *testing.T) {
	clicked := 0
	var colors []s.Color
	tt := ui.NewTester(func() {
		palette := ui.Untrack(func() bannerPalette {
			return bannerPalette{ThemeAccent(), ThemeWarning(), ThemeDanger(), ThemeSuccess()}
		})
		colors = nil
		ui.Column().Children(func() {
			for _, tone := range []Tone{ToneAccent, ToneWarning, ToneDanger, ToneSuccess} {
				colors = append(colors, bannerToneColor(tone, palette))
				Banner(BannerProps{Tone: tone, Text: "提示", Action: "执行操作", OnAction: func() { clicked++ }})
			}
		})
	}, 400, 400)
	for i, color := range colors {
		for j := 0; j < i; j++ {
			if color == colors[j] {
				t.Errorf("语气 %d 与 %d 颜色相同", i, j)
			}
		}
	}
	if err := tt.Click("执行操作"); err != nil {
		t.Fatal(err)
	}
	if clicked != 1 {
		t.Fatalf("操作回调次数=%d", clicked)
	}
}
