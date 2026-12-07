package mcodeui

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

var renderCallbackNames = map[string]bool{
	"OnClick": true, "OnChange": true, "OnSubmit": true, "OnFocus": true,
	"OnBlur": true, "OnKeyDown": true, "OnKeyUp": true, "OnPointerDown": true,
	"OnPointerUp": true, "OnScroll": true, "After": true, "Post": true,
}

func renderImports(file *ast.File) map[string]string {
	imports := make(map[string]string, len(file.Imports))
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue
		}
		name := spec.Name
		if name == nil {
			name = ast.NewIdent(path[strings.LastIndex(path, "/")+1:])
		}
		imports[name.Name] = path
	}
	return imports
}

func renderClosureKind(call *ast.CallExpr, imports map[string]string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	if ident, ok := sel.X.(*ast.Ident); ok && imports[ident.Name] == "github.com/egoist/mygo/ui" && sel.Sel.Name == "Dynamic" {
		return true
	}
	return sel.Sel.Name == "Draw" || sel.Sel.Name == "Style" || sel.Sel.Name == "Text"
}

func renderClosures(file *ast.File, imports map[string]string) []*ast.FuncLit {
	var closures []*ast.FuncLit
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || !renderClosureKind(call, imports) {
			return true
		}
		for _, arg := range call.Args {
			if fn, ok := arg.(*ast.FuncLit); ok {
				closures = append(closures, fn)
			}
		}
		return true
	})
	return closures
}

func renderIOCall(call *ast.CallExpr, imports map[string]string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok {
		return false
	}
	switch imports[ident.Name] {
	case "os", "os/exec", "database/sql", "io/ioutil":
		return true
	default:
		return strings.HasSuffix(imports[ident.Name], "/internal/config") && strings.HasPrefix(sel.Sel.Name, "Load")
	}
}

type renderViolation struct {
	line int
	name string
}

func renderPurityViolations(file *ast.File, fset *token.FileSet) []renderViolation {
	imports := renderImports(file)
	var out []renderViolation
	for _, root := range renderClosures(file, imports) {
		callbacks := make(map[*ast.FuncLit]bool)
		ast.Inspect(root.Body, func(node ast.Node) bool {
			if _, ok := node.(*ast.GoStmt); ok {
				return false
			}
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || !renderCallbackNames[sel.Sel.Name] {
				return true
			}
			for _, arg := range call.Args {
				if fn, ok := arg.(*ast.FuncLit); ok {
					callbacks[fn] = true
				}
			}
			return true
		})
		ast.Inspect(root.Body, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.GoStmt:
				return false
			case *ast.FuncLit:
				return !callbacks[n]
			case *ast.CallExpr:
				if renderIOCall(n, imports) {
					out = append(out, renderViolation{line: fset.Position(n.Pos()).Line, name: "IO call"})
				}
			}
			return true
		})
	}
	return out
}

func renderDynamicCall(call *ast.CallExpr, imports map[string]string) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != "Dynamic" {
		return false
	}
	ident, ok := sel.X.(*ast.Ident)
	return ok && imports[ident.Name] == "github.com/egoist/mygo/ui"
}

var dynamicElementNames = map[string]bool{
	"TextInput": true, "TextInputBase": true, "TextInputBuffer": true, "TextArea": true,
	"TextInputBufferBase": true, "TextAreaBase": true, "TextAreaBuffer": true,
	"TextAreaBufferBase": true, "TextField": true, "SearchField": true,
	"renderTextField": true, "renderTextArea": true, "renderScriptsSheetTextInput": true,
	"ScrollView": true, "List": true, "For": true, "GridView": true,
	"WebView": true,
	"list":    true, "containScroll": true,
}

func dynamicRegionViolations(file *ast.File, fset *token.FileSet) []renderViolation {
	imports := renderImports(file)
	var out []renderViolation
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok || !renderDynamicCall(call, imports) {
			return true
		}
		for _, arg := range call.Args {
			root, ok := arg.(*ast.FuncLit)
			if !ok {
				continue
			}
			ast.Inspect(root.Body, func(child ast.Node) bool {
				if child != root.Body {
					if _, ok := child.(*ast.FuncLit); ok {
						return false
					}
				}
				c, ok := child.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := c.Fun.(*ast.SelectorExpr)
				if !ok {
					if fn, ok := c.Fun.(*ast.Ident); ok && dynamicElementNames[fn.Name] {
						out = append(out, renderViolation{line: fset.Position(c.Pos()).Line, name: fn.Name})
					}
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if ok && imports[ident.Name] == "github.com/egoist/mygo/ui" && dynamicElementNames[sel.Sel.Name] {
					out = append(out, renderViolation{line: fset.Position(c.Pos()).Line, name: sel.Sel.Name})
				}
				return true
			})
		}
		return true
	})
	return out
}

func checkRenderGuardBaseline(t *testing.T, label, hint string, got map[string][]renderViolation, allowed map[string]int) {
	t.Helper()
	var failures []string
	for name, violations := range got {
		if len(violations) > allowed[name] {
			for _, v := range violations[allowed[name]:] {
				failures = append(failures, name+":"+strconv.Itoa(v.line))
			}
		}
	}
	for name, count := range allowed {
		if len(got[name]) < count {
			t.Logf("%s: %s 当前 %d，基线 %d，可下调基线", label, name, len(got[name]), count)
		}
	}
	if len(failures) != 0 {
		t.Errorf("%s 超出基线: %s；%s", label, strings.Join(failures, ", "), hint)
	}
}

func parseRenderFixture(t *testing.T, src string) (*ast.File, *token.FileSet) {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "fixture.go", src, parser.AllErrors)
	if err != nil {
		t.Fatal(err)
	}
	return file, fset
}

func TestRenderPurityGuard(t *testing.T) {
	allowed := map[string]int{}
	got := make(map[string][]renderViolation)
	for _, pf := range uiProdFiles(t) {
		if violations := renderPurityViolations(pf.File, pf.Fset); len(violations) > 0 {
			got[pf.Name] = violations
		}
	}
	checkRenderGuardBaseline(t, "RenderPurity", "渲染闭包在 UI 线程执行，把 IO 移到 go 协程或点击回调里，结果先取 ui.Current()，再用 ui.Current().Post 写回信号", got, allowed)
	t.Run("fixture", func(t *testing.T) {
		file, fset := parseRenderFixture(t, `package fixture
import (
  "os"
  ui "github.com/egoist/mygo/ui"
)
func view() {
  ui.Dynamic(func() { os.ReadFile("bad") })
  ui.Dynamic(func() { go os.ReadFile("ok") })
}`)
		got := renderPurityViolations(file, fset)
		if len(got) != 1 || got[0].line != 7 {
			t.Fatalf("期望只报告同步 IO，得到 %#v", got)
		}
	})
}

func TestDynamicRegionGuard(t *testing.T) {
	allowed := map[string]int{
		"context_panel_views.go":  2,
		"diff_panel.go":           2,
		"file_manager_tree.go":    1,
		"git_pane_history.go":     2,
		"git_pr_create_dialog.go": 1,
		"git_pr_ui.go":            1,
		"memory_panel_views.go":   2,
		"palette.go":              1,
		"shortcut_help.go":        1,
		"sidebar.go":              1,
	}
	got := make(map[string][]renderViolation)
	for _, pf := range uiProdFiles(t) {
		if violations := dynamicRegionViolations(pf.File, pf.Fset); len(violations) > 0 {
			got[pf.Name] = violations
		}
	}
	checkRenderGuardBaseline(t, "DynamicRegion", "ui.Dynamic 重建会丢焦点、滚动位置和原生视图状态，把输入框、滚动容器、列表、终端、WebView 移到 Dynamic 外，只包住需要随状态变化的小区域", got, allowed)
	t.Run("fixture", func(t *testing.T) {
		file, fset := parseRenderFixture(t, `package fixture
import ui "github.com/egoist/mygo/ui"
func view() {
  ui.Dynamic(func() {
    ui.TextInput(nil)
    ui.Text("callback").OnClick(func() { ui.ScrollView() })
  })
  ui.Dynamic(func() { ui.Text("ok").OnClick(func() { ui.List(nil, nil, nil) }) })
}`)
		got := dynamicRegionViolations(file, fset)
		if len(got) != 1 || got[0].name != "TextInput" || got[0].line != 5 {
			t.Fatalf("期望只报告 Dynamic 主体内的 TextInput，得到 %#v", got)
		}
	})
}

func isStyleImportCall(call *ast.CallExpr, imports map[string]string) (string, bool) {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return "", false
	}
	ident, ok := sel.X.(*ast.Ident)
	if !ok || imports[ident.Name] != "github.com/egoist/mygo/style" {
		return "", false
	}
	return sel.Sel.Name, true
}

func styleDynamicViolations(file *ast.File, fset *token.FileSet) []renderViolation {
	imports := renderImports(file)
	var out []renderViolation
	ast.Inspect(file, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		if name, ok := isStyleImportCall(call, imports); ok && name == "Dynamic" {
			out = append(out, renderViolation{line: fset.Position(call.Pos()).Line, name: "style.Dynamic"})
		}
		return true
	})
	return out
}

func TestNoStyleDynamicGuard(t *testing.T) {
	allowed := map[string]int{}
	got := make(map[string][]renderViolation)
	for _, pf := range uiProdFiles(t) {
		if violations := styleDynamicViolations(pf.File, pf.Fset); len(violations) > 0 {
			got[pf.Name] = violations
		}
	}
	checkRenderGuardBaseline(t, "NoStyleDynamic", "禁止在生产代码使用 style.Dynamic，改为单属性绑定（func() / *Bind / uiSizeLen / style.Palette / style.When / GroupHover / LivePose / LiveOpacity）", got, allowed)
	t.Run("fixture", func(t *testing.T) {
		file, fset := parseRenderFixture(t, `package fixture
import (
  s "github.com/egoist/mygo/style"
  ui "github.com/egoist/mygo/ui"
)
func view() {
  ui.Box().Style(s.Dynamic(func() s.Attr { return s.Width(10) }))
  ui.Box().Style(s.Width(10), s.When(func() bool { return true }, s.Opacity(0.5)))
}`)
		got := styleDynamicViolations(file, fset)
		if len(got) != 1 || got[0].line != 7 {
			t.Fatalf("期望只报告 s.Dynamic，得到 %#v", got)
		}
	})
}

var staticFontSizeFuncs = map[string]bool{
	"uiFont": true, "sidebarFont": true, "scaledFont": true, "chatFont": true, "uiSize": true,
}

var styleMeasureHelperFuncs = map[string]bool{
	"cachedMeasureText": true, "cachedMeasureTextWith": true, "cachedShapeText": true,
}

func isStaticThemeOrFontRead(call *ast.CallExpr) (string, bool) {
	id, ok := call.Fun.(*ast.Ident)
	if !ok {
		return "", false
	}
	name := id.Name
	if staticFontSizeFuncs[name] {
		return name, true
	}
	if strings.HasPrefix(name, "Theme") && len(name) > len("Theme") {
		c := name[len("Theme")]
		if c >= 'A' && c <= 'Z' {
			return name, true
		}
	}
	return "", false
}

func isSpanCompositeLit(lit *ast.CompositeLit, imports map[string]string) bool {
	switch t := lit.Type.(type) {
	case *ast.Ident:
		return t.Name == "Span"
	case *ast.SelectorExpr:
		id, ok := t.X.(*ast.Ident)
		return ok && imports[id.Name] == "github.com/egoist/mygo/ui" && t.Sel.Name == "Span"
	default:
		return false
	}
}

func isAllowedStaticStyleSubtree(call *ast.CallExpr, imports map[string]string) bool {
	switch f := call.Fun.(type) {
	case *ast.Ident:
		return styleMeasureHelperFuncs[f.Name]
	case *ast.SelectorExpr:
		id, ok := f.X.(*ast.Ident)
		if !ok {
			return false
		}
		pkg := imports[id.Name]
		return (pkg == "github.com/egoist/mygo/ui" && f.Sel.Name == "ShapeText") ||
			(pkg == "github.com/egoist/mygo/style" && f.Sel.Name == "Resolve")
	default:
		return false
	}
}

func isStyleContextCall(call *ast.CallExpr, imports map[string]string) bool {
	if _, ok := isStyleImportCall(call, imports); ok {
		return true
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && (sel.Sel.Name == "Style" || sel.Sel.Name == "BaseStyle")
}

func staticThemeReadInStyleViolations(file *ast.File, fset *token.FileSet) []renderViolation {
	imports := renderImports(file)
	var out []renderViolation
	seen := make(map[token.Pos]bool)
	var walkStyleArgs func(ast.Node)
	walkStyleArgs = func(n ast.Node) {
		ast.Inspect(n, func(node ast.Node) bool {
			if node == nil {
				return false
			}
			switch x := node.(type) {
			case *ast.FuncLit:
				return false
			case *ast.CompositeLit:
				if isSpanCompositeLit(x, imports) {
					return false
				}
			case *ast.CallExpr:
				if isAllowedStaticStyleSubtree(x, imports) {
					return false
				}
				if name, ok := isStaticThemeOrFontRead(x); ok {
					pos := x.Pos()
					if !seen[pos] {
						seen[pos] = true
						out = append(out, renderViolation{line: fset.Position(pos).Line, name: name})
					}
					return false
				}
			}
			return true
		})
	}
	ast.Inspect(file, func(node ast.Node) bool {
		if node == nil {
			return false
		}
		switch x := node.(type) {
		case *ast.FuncLit:
			// Draw / DrawOver / Effect 等内部若有 style.* 调用仍需检查其参数（但其自身 FuncLit 闭包在 walkStyleArgs 内放行），
			// 因此继续向下找 Style / BaseStyle / style.* 调用；测量与 Span 子树除外。
			return true
		case *ast.CompositeLit:
			if isSpanCompositeLit(x, imports) {
				return false
			}
		case *ast.CallExpr:
			if isAllowedStaticStyleSubtree(x, imports) {
				return false
			}
			if isStyleContextCall(x, imports) {
				for _, arg := range x.Args {
					walkStyleArgs(arg)
				}
				return false
			}
		}
		return true
	})
	return out
}

func TestNoStaticThemeReadInStyleGuard(t *testing.T) {
	allowed := map[string]int{}
	got := make(map[string][]renderViolation)
	for _, pf := range uiProdFiles(t) {
		if pf.Name == "theme.go" || pf.Name == "text_scale.go" {
			continue
		}
		if violations := staticThemeReadInStyleViolations(pf.File, pf.Fset); len(violations) > 0 {
			got[pf.Name] = violations
		}
	}
	checkRenderGuardBaseline(t, "NoStaticThemeReadInStyle", "在样式表达式中不要静态调用 Theme*()/uiFont()/sidebarFont()/scaledFont()/chatFont()/uiSize()，改用 style.Palette.*/*Bind/uiSizeLen 或包装成 func() 闭包", got, allowed)
	t.Run("fixture", func(t *testing.T) {
		file, fset := parseRenderFixture(t, `package fixture
import (
  s "github.com/egoist/mygo/style"
  ui "github.com/egoist/mygo/ui"
)
func view() {
  ui.Box().Style(s.Background(ThemeWindowBg()), s.FontSize(uiFont(12)))
  ui.Box().Style(s.Background(s.Palette.Background), s.FontSize(uiFontBind(12)))
  ui.Box().Style(s.Background(func() s.Color { return ThemeHover() }))
  ui.ShapeText([]ui.Span{{Text: "ok", Style: s.FontSize(uiFont(12))}})
  _ = s.Resolve(s.FontSize(uiFont(12)))
}`)
		got := staticThemeReadInStyleViolations(file, fset)
		if len(got) != 2 || got[0].line != 7 || got[1].line != 7 {
			t.Fatalf("期望只报告第 7 行的两个静态读取，得到 %#v", got)
		}
	})
}
