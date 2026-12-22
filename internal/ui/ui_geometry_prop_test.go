package mcodeui

import (
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	"mcode/internal/locale"
	"pgregory.net/rapid"
)

// TestUIGeometryAndTruncationInvariantsProp 验证 F10 布局夹取、视口几何与文本截断不变量：
// 1. 侧边栏/详情栏/终端/弹窗尺寸夹取始终落在合法上下界且幂等；
// 2. 负窗口宽度、NaN/Inf 详情宽度与极限容器窗口绝不产生负尺寸或 NaN；
// 3. truncateRunes 与 truncateExpandedToolOutput 按合法 UTF-8 码点边界截断，绝不拆坏多字节字符。
// 注意：internal/ui 测试严禁使用 t.Parallel()。
func TestUIGeometryAndTruncationInvariantsProp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		rawW := rapid.Float32Range(-200, 3000).Draw(rt, "rawW")
		winW := rapid.Float32Range(0, 2500).Draw(rt, "winW")
		winH := rapid.Float32Range(0, 2000).Draw(rt, "winH")

		sw := clampSidebarWidth(rawW)
		if sw < SidebarMinWidth || sw > SidebarMaxWidth || math.IsNaN(float64(sw)) {
			rt.Fatalf("clampSidebarWidth(%v) = %v out of [%v, %v]", rawW, sw, SidebarMinWidth, SidebarMaxWidth)
		}
		if clampSidebarWidth(sw) != sw {
			rt.Fatalf("clampSidebarWidth not idempotent on %v", sw)
		}

		sww := clampSidebarWidthForWindow(winW, rawW)
		if sww < SidebarMinWidth || sww > SidebarMaxWidth {
			rt.Fatalf("clampSidebarWidthForWindow(%v, %v) = %v out of bounds", winW, rawW, sww)
		}
		if clampSidebarWidthForWindow(winW, sww) != sww {
			rt.Fatalf("clampSidebarWidthForWindow not idempotent")
		}

		dw := clampTasksDetailWidth(rawW)
		if dw < KanbanDetailMinWidth || dw > KanbanDetailMaxWidth {
			rt.Fatalf("clampTasksDetailWidth(%v) = %v out of [%v, %v]", rawW, dw, KanbanDetailMinWidth, KanbanDetailMaxWidth)
		}
		if clampTasksDetailWidth(float32(math.NaN())) != KanbanDetailDefaultWidth {
			rt.Fatalf("clampTasksDetailWidth(NaN) did not return default")
		}

		dh := clampTerminalDockHeight(rawW, winH)
		if dh < TerminalDockMinHeight {
			rt.Fatalf("clampTerminalDockHeight(%v, %v) = %v < min %v", rawW, winH, dh, TerminalDockMinHeight)
		}
		if clampTerminalDockHeight(dh, winH) != dh {
			rt.Fatalf("clampTerminalDockHeight not idempotent")
		}

		if winW > 0 && winH > 0 {
			off := clampModalDrag(rawW, 100, 300, winW)
			if math.IsNaN(float64(off)) || math.IsInf(float64(off), 0) {
				rt.Fatalf("clampModalDrag returned non-finite: %v", off)
			}
			sx, sy := clampSwarmPanelPos(rawW, rawW, 200, 150, winW, winH)
			if sx < swarmPanelMargin || sy < swarmPanelMargin {
				rt.Fatalf("clampSwarmPanelPos below margin: (%v, %v)", sx, sy)
			}
			tw, th := clampTablePopupSize(rawW, rawW, winW, winH)
			if tw < 1 || th < 1 {
				rt.Fatalf("clampTablePopupSize < 1: (%v, %v)", tw, th)
			}
		}

		// UTF-8 截断不变量
		sample := rapid.String().Draw(rt, "sample")
		if utf8.ValidString(sample) {
			n := rapid.IntRange(0, 64).Draw(rt, "maxRunes")
			tr := truncateRunes(sample, n)
			if !utf8.ValidString(tr) {
				rt.Fatalf("truncateRunes produced invalid UTF-8: %q", tr)
			}
			if n == 0 && len([]rune(sample)) > 0 && tr != "…" {
				rt.Fatalf("truncateRunes(nonempty, 0) = %q, want ellipsis", tr)
			}

			noticeLen := len(locale.T("tlToolOutputTruncated")) + 1
			maxB := noticeLen + rapid.IntRange(10, 200).Draw(rt, "extraBytes")
			maxL := rapid.IntRange(2, 20).Draw(rt, "maxLines")
			out, truncated := truncateExpandedToolOutput(sample, maxB, maxL)
			if !utf8.ValidString(out) {
				rt.Fatalf("truncateExpandedToolOutput produced invalid UTF-8")
			}
			if truncated && (len(out) > maxB || strings.Count(out, "\n")+1 > maxL) {
				rt.Fatalf("truncated output exceeded budget: bytes=%d/%d lines=%d/%d",
					len(out), maxB, strings.Count(out, "\n")+1, maxL)
			}
		}
	})
}
