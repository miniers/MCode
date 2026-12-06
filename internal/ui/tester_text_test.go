package mcodeui

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// shortcut: 反射读取 mygo Tester 私有渲染树（对应 mygo 内部 shownTexts，AccessAll 不含按钮内文字），mygo 提供只含可见文字的公开 API 或内部字段改名时改用公开 API
func visibleTexts(tt *ui.Tester) []string {
	const (
		kindText    = 2
		flagHidden  = 1 << 2
		flagExiting = 1 << 11
	)
	e := reflect.ValueOf(tt).Elem().FieldByName("e").Elem()
	nodes, texts := e.FieldByName("nodes"), e.FieldByName("texts")
	var out []string
	var walk func(uint64)
	walk = func(id uint64) {
		n := nodes.Index(int(id))
		if n.FieldByName("flags").Uint()&(flagHidden|flagExiting) != 0 {
			return
		}
		if n.FieldByName("kind").Uint() == kindText {
			out = append(out, texts.Index(int(id)).String())
		}
		for child := n.FieldByName("first").Uint(); child != 0; child = nodes.Index(int(child)).FieldByName("next").Uint() {
			walk(child)
		}
	}
	walk(e.FieldByName("root").Uint())
	layers := e.FieldByName("layers")
	for i := 0; i < layers.Len(); i++ {
		walk(layers.Index(i).Elem().FieldByName("root").Uint())
	}
	return out
}

func countVisibleTextContaining(texts []string, want string) int {
	n := 0
	for _, text := range texts {
		if strings.Contains(text, want) {
			n++
		}
	}
	return n
}

func TestVisibleTextsKeepsButtonTextAndDuplicates(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.ButtonBase().Label("操作名称").Children(func() { ui.Text("可见文字") })
		ui.Text("可见文字")
		ui.Box().Label("仅无障碍标签")
		ui.Column().Hidden(true).Children(func() { ui.Text("隐藏文字") })
	}, 200, 100)
	if got, want := visibleTexts(tt), []string{"可见文字", "可见文字"}; !slices.Equal(got, want) {
		t.Fatalf("可见文字 = %q，预期 %q", got, want)
	}
}

// hasText 恢复 1.0 之前 HasText 的语义：在文本与无障碍标签里做子串匹配。
func hasText(tt *ui.Tester, s string) bool {
	if _, ok := tt.Find(s); ok {
		return true
	}
	for _, x := range tt.Texts() {
		if strings.Contains(x, s) {
			return true
		}
	}
	if tree := tt.Access(); tree != nil {
		for i := range tree.Nodes {
			n := &tree.Nodes[i]
			if strings.Contains(n.Label, s) || strings.Contains(n.Value, s) {
				return true
			}
		}
	}
	return false
}
