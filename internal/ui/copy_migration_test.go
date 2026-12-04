package mcodeui

import (
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestCodeBlockCopyStreamingAndToast(t *testing.T) {
	state := &chatState{}
	source := ui.NewSignal("```go\nprintln(1)\n")
	open := false
	opts := &markdown.Options{CodeBlock: func(block *markdown.CodeBlockView) {
		open = block.Open()
		renderCodeBlockContainer(state, block)
	}}
	tester := ui.NewTester(func() {
		markdown.View(source, opts)
	}, 500, 300)
	if !open {
		t.Fatal("未闭合的代码块应处于流式状态")
	}
	if err := tester.Click("复制代码"); err != nil {
		t.Fatal(err)
	}
	if state.toastMessage != "" {
		t.Fatalf("流式代码块显示了提示：%q", state.toastMessage)
	}
	source.Set(source.Peek() + "```\n")
	tester.Frame()
	if open {
		t.Fatal("闭合后的代码块仍处于流式状态")
	}
	if err := tester.Click("复制代码"); err != nil {
		t.Fatal(err)
	}
	if state.toastMessage != "已复制" {
		t.Fatalf("复制提示 = %q", state.toastMessage)
	}
}
