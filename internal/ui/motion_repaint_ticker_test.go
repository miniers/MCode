package mcodeui

import (
	"go/ast"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

// TestNoAnimationFrameRateInUIProdGuard 禁止生产代码直接调用 Painter.AnimationFrameRate，
// 避免在 mygo 修复 e.pace 前触发 DisplayLink 全局降帧。
func TestNoAnimationFrameRateInUIProdGuard(t *testing.T) {
	for _, pf := range uiProdFiles(t) {
		ast.Inspect(pf.File, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if ok && sel.Sel.Name == "AnimationFrameRate" {
				t.Errorf("%s: 禁止直接调用 AnimationFrameRate；改用 requestMotionRepaint", pf.Fset.Position(call.Pos()))
			}
			return true
		})
	}
}

func TestMotionRepaintCoalescesAndCleansUp(t *testing.T) {
	setAppReduceMotion(t, false)
	var ctx *ui.Context
	visible := ui.NewSignal(true)
	view := func() {
		ctx = ui.Current()
		ui.Show(visible, func() {
			ui.Column().Children(func() {
				renderRunningGlyph("g1", IconMD, ui.Untrack(ThemeAccent))
				renderRunningGlyph("g2", IconMD, ui.Untrack(ThemeAccent))
				renderShimmerTitle("shimmer", "扫光", true, func() ui.Element {
					return ui.Text("运行中")
				})
			})
		})
	}
	tt := ui.NewTesterWith(view, 300, 120, ui.TesterOptions{
		Now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	tt.Frame()
	if ctx == nil {
		t.Fatal("Tester 上下文未就绪")
	}

	countBucketsForCtx := func() int {
		motionRepaintMu.Lock()
		defer motionRepaintMu.Unlock()
		n := 0
		for k := range motionRepaintBuckets {
			if k.ctx == ctx {
				n++
			}
		}
		return n
	}

	if got := countBucketsForCtx(); got != 2 {
		t.Fatalf("同帧 2 个 5fps 图标与 1 个 30fps 扫光应合并为 2 个桶: got=%d", got)
	}
	if tt.FrameRequested() {
		t.Fatal("定时重绘不应在帧末请求整窗连续刷新")
	}

	before := cloneImage(tt.Image())
	tt.Advance(200 * time.Millisecond)
	if !bandDiffers(before, tt.Image(), tt.Image().Bounds()) {
		t.Fatal("推进 200ms 后忙碌动效未触发局部重绘")
	}
	if tt.FrameRequested() {
		t.Fatal("触发局部重绘后不应请求连续整窗帧")
	}

	setAppReduceMotion(t, true)
	tt.SetReduceMotion(true)
	tt.Frame()
	if got := countBucketsForCtx(); got != 0 {
		t.Fatalf("开启减少动效后应立即清空定时重绘桶: got=%d", got)
	}
	tt.Advance(2 * time.Second)
	if tt.FrameRequested() {
		t.Fatal("减少动效开启后仍持续请求帧")
	}

	setAppReduceMotion(t, false)
	tt.SetReduceMotion(false)
	tt.Frame()
	if got := countBucketsForCtx(); got == 0 {
		t.Fatal("关闭减少动效后应恢复定时重绘桶")
	}

	visible.Set(false)
	tt.Frame()
	if got := countBucketsForCtx(); got != 0 {
		t.Fatalf("元素卸载后定时重绘桶应完全回收: got=%d", got)
	}
	assertReactiveClean(t, tt, "motion_repaint.go")
}
