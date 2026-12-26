package mcodeui

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// walkShown 按树序对每个可见节点调用 fn。
func walkShown(tt *ui.Tester, fn func(e reflect.Value, id uint64, n reflect.Value)) {
	const (
		flagHidden  = 1 << 2
		flagExiting = 1 << 11
	)
	e := reflect.ValueOf(tt).Elem().FieldByName("e").Elem()
	nodes := e.FieldByName("nodes")
	var walk func(uint64)
	walk = func(id uint64) {
		n := nodes.Index(int(id))
		if n.FieldByName("flags").Uint()&(flagHidden|flagExiting) != 0 {
			return
		}
		fn(e, id, n)
		for child := n.FieldByName("first").Uint(); child != 0; child = nodes.Index(int(child)).FieldByName("next").Uint() {
			walk(child)
		}
	}
	walk(e.FieldByName("root").Uint())
	layers := e.FieldByName("layers")
	for i := 0; i < layers.Len(); i++ {
		walk(layers.Index(i).Elem().FieldByName("root").Uint())
	}
}

// shortcut: 反射读取 mygo Tester 私有渲染树（对应 mygo 内部 shownTexts，AccessAll 不含按钮内文字），mygo 提供只含可见文字的公开 API 或内部字段改名时改用公开 API
func visibleTexts(tt *ui.Tester) []string {
	const kindText = 2
	var out []string
	walkShown(tt, func(e reflect.Value, id uint64, n reflect.Value) {
		if n.FieldByName("kind").Uint() == kindText {
			out = append(out, e.FieldByName("texts").Index(int(id)).String())
		}
	})
	return out
}

// shortcut: 反射读取首个带 label 的可见元素的 gen 与 id（找不到为 0），用于断言更新后没有重挂；AccessInfo.ID 不含 gen，重挂后可能复用同一值，mygo 提供带代次的公开标识时改用公开 API
func elementID(tt *ui.Tester, label string) uint64 {
	var out uint64
	walkShown(tt, func(e reflect.Value, id uint64, n reflect.Value) {
		if x := e.FieldByName("ext").Index(int(id)); out == 0 && !x.IsNil() && x.Elem().FieldByName("label").String() == label {
			out = n.FieldByName("gen").Uint()<<32 | id
		}
	})
	return out
}

// hoverTooltip 悬停名为 name 的元素并返回弹出的提示文字；提示与名称相同时 mygo 不设 Description，只能这样核对。
func hoverTooltip(t *testing.T, tt *ui.Tester, name string) string {
	t.Helper()
	if err := tt.Hover(name); err != nil {
		t.Fatalf("悬停 %q 失败: %v", name, err)
	}
	tt.Advance(time.Second)
	tip, ok := tt.AccessByRole(ui.RoleTooltip, "")
	if !ok {
		return ""
	}
	for _, node := range tt.AccessAll() {
		if node.ParentID == tip.ID && node.Role == ui.RoleText {
			return node.Name
		}
	}
	return tip.Name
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
	for _, a := range tt.AccessAll() {
		if strings.Contains(a.Name, s) || strings.Contains(a.Value, s) {
			return true
		}
	}
	return false
}
