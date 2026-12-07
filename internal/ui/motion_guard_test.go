package mcodeui

import (
	"go/ast"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

var motionDirectCalls = map[string]bool{
	"Animate":    true,
	"Transition": true,
	"AnimateTo":  true,
	"Loop":       true,
	"Keyframes":  true,
}

// TestMotionDirectCallGuard 禁止业务代码直接调用 mygo 的动效构造函数，或引用 RepeatForever。
func TestMotionDirectCallGuard(t *testing.T) {
	for _, pf := range uiProdFiles(t) {
		if pf.Name == "motion_presets.go" || pf.Name == "motion.go" {
			continue
		}
		uiNames := mygoUIImportNames(pf.File)
		if len(uiNames) == 0 {
			continue
		}
		ast.Inspect(pf.File, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.SelectorExpr:
				ident, ok := node.X.(*ast.Ident)
				if ok && uiNames[ident.Name] && node.Sel.Name == "RepeatForever" {
					t.Errorf("%s: 禁止引用 ui.RepeatForever；改用 motion_presets.go 中的封装", pf.Fset.Position(node.Pos()))
				}
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok {
					return true
				}
				ident, ok := sel.X.(*ast.Ident)
				if ok && uiNames[ident.Name] && motionDirectCalls[sel.Sel.Name] {
					t.Errorf("%s: 禁止直接调用 ui.%s；改用 motion_presets.go 中的封装", pf.Fset.Position(node.Pos()), sel.Sel.Name)
				}
			}
			return true
		})
	}
}

// mygoUIImportNames 返回当前文件中 mygo/ui 导入对应的本地名称。
func mygoUIImportNames(file *ast.File) map[string]bool {
	got := make(map[string]bool)
	for _, spec := range file.Imports {
		path, err := strconv.Unquote(spec.Path.Value)
		if err != nil || path != "github.com/egoist/mygo/ui" {
			continue
		}
		if spec.Name != nil {
			if spec.Name.Name != "_" && spec.Name.Name != "." {
				got[spec.Name.Name] = true
			}
			continue
		}
		got["ui"] = true
		parts := strings.Split(path, "/")
		got[parts[len(parts)-1]] = true
	}
	return got
}

func TestMotionKeyframes(t *testing.T) {
	frames := []struct {
		name    string
		reduced bool
		want    float32
	}{
		{name: "减少动效", reduced: true, want: 1},
		{name: "正常动效", reduced: false, want: 0},
	}
	for _, tc := range frames {
		t.Run(tc.name, func(t *testing.T) {
			setAppReduceMotion(t, tc.reduced)
			var anim *ui.Animated
			var got float32
			ui.NewTester(func() {
				anim = motionKeyframes([]ui.Keyframe{{Value: 0}, {At: DurBase, Value: 1, Ease: EaseSnap}})
				got = anim.Get()
			}, 100, 100)
			if got != tc.want {
				t.Fatalf("初始值 = %v，want %v", got, tc.want)
			}
		})
	}
}
