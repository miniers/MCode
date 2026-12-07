package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestTimelineGutterFitsParent(t *testing.T) {
	for _, withFill := range []bool{false, true} {
		var parent, gutter ui.Element
		ui.NewTester(func() {
			parent = ui.Column().Style(style.Width(400))
			parent.Children(func() {
				el := ui.Column().Key("gutter-fit")
				if withFill {
					el = el.Style(style.Width(style.Fill))
				}
				gutter = timelineGutter(el, Space2).Children(func() {
					ui.Text("这是一段用于验证导引线容器宽度的长文本，用来触发换行并检查带竖线容器是否贴合父容器右边缘而不发生横向溢出。")
				})
			})
		}, 800, 300)

		pr := parent.Bounds()
		gr := gutter.Bounds()
		if pr.W != 400 {
			t.Fatalf("withFill=%v: parent 宽度 = %.1f，期望 400", withFill, pr.W)
		}
		if gr.X != pr.X+Space2 {
			t.Fatalf("withFill=%v: gutter 左边缘 = %.1f，期望 %.1f", withFill, gr.X, pr.X+Space2)
		}
		if gr.X+gr.W > pr.X+pr.W {
			t.Fatalf("withFill=%v: gutter 右边缘 = %.1f，超出父容器右边缘 %.1f", withFill, gr.X+gr.W, pr.X+pr.W)
		}
	}
}

func TestReasoningMarkdownWrapsCode(t *testing.T) {
	resetRuntimeTheme(t)
	setAppReduceMotion(t, true)
	s := newChatState(NewFakeClient())
	t.Cleanup(func() {
		reasoningMDOptsMu.Lock()
		for k := range reasoningMDOpts {
			if k.state == s {
				delete(reasoningMDOpts, k)
			}
		}
		reasoningMDOptsMu.Unlock()
		s.close()
	})

	var opts12, opts13 *markdown.Options
	ui.NewTesterWith(func() {
		ui.Effect(func() {
			opts12 = reasoningMarkdownOptionsAt(s, 12)
			opts13 = reasoningMarkdownOptionsAt(s, 13)
		})
	}, 400, 300, ui.TesterOptions{Preferences: ui.Preferences{ReduceMotion: true}})

	if opts12 == nil || !opts12.WrapCode {
		t.Fatalf("reasoningMarkdownOptionsAt(s, 12).WrapCode = %v，期望 true", opts12 != nil && opts12.WrapCode)
	}
	if opts13 == nil || !opts13.WrapCode {
		t.Fatalf("reasoningMarkdownOptionsAt(s, 13).WrapCode = %v，期望 true", opts13 != nil && opts13.WrapCode)
	}
	if s.mdOpts.WrapCode {
		t.Fatal("主助手正文 s.mdOpts.WrapCode 不应被设为 true")
	}
}
