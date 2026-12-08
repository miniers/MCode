package mcodeui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func TestTextMeasureCacheShapeAndMeasureHitInvalidation(t *testing.T) {
	t.Run("ShapeText命中、失效与超长文本透传", func(t *testing.T) {
		resetTextMeasureCache()
		baseFont := style.Of(style.FontSize(13), style.FontWeight(500))
		l1 := cachedShapeText("hello cache", baseFont, 0)
		l2 := cachedShapeText("hello cache", baseFont, 0)
		if l1 == nil || l2 == nil {
			t.Fatal("cachedShapeText returned nil layout")
		}
		w1, h1 := l1.Width, l1.Height
		w2, h2 := l2.Width, l2.Height
		wantL0 := ui.ShapeText("hello cache", baseFont, 0)
		wantW, wantH := wantL0.Width, wantL0.Height
		if w1 != wantW || h1 != wantH || w2 != wantW || h2 != wantH {
			t.Fatalf("cachedShapeText size mismatch: got (%v,%v) (%v,%v), want (%v,%v)", w1, h1, w2, h2, wantW, wantH)
		}
		shapeHits, shapeMisses, _, _ := textMeasureCacheStats()
		if shapeMisses != 1 || shapeHits < 1 {
			t.Fatalf("unexpected shape stats after hit: hits=%d misses=%d", shapeHits, shapeMisses)
		}

		variants := []struct {
			name     string
			text     string
			font     style.Attr
			maxWidth float32
		}{
			{"字号变化", "hello cache", style.Of(style.FontSize(16), style.FontWeight(500)), 0},
			{"字体变化", "hello cache", style.Of(style.Font("monospace"), style.FontSize(13), style.FontWeight(500)), 0},
			{"文本变化", "hello cache updated", baseFont, 0},
			{"字重变化", "hello cache", style.Of(style.FontSize(13), style.FontWeight(700)), 0},
			{"限宽变化", "hello cache", baseFont, 40},
		}
		prevMisses := shapeMisses
		for _, tc := range variants {
			got := cachedShapeText(tc.text, tc.font, tc.maxWidth)
			gw, gh := got.Width, got.Height
			wantL := ui.ShapeText(tc.text, tc.font, tc.maxWidth)
			ww, wh := wantL.Width, wantL.Height
			if gw != ww || gh != wh {
				t.Fatalf("%s: size mismatch got (%v,%v), want (%v,%v)", tc.name, gw, gh, ww, wh)
			}
			_, curMisses, _, _ := textMeasureCacheStats()
			if curMisses != prevMisses+1 {
				t.Fatalf("%s: expected miss increment %d -> %d, got %d", tc.name, prevMisses, prevMisses+1, curMisses)
			}
			prevMisses = curMisses
		}

		shapeLenBefore, _ := textMeasureCacheLens()
		longText := strings.Repeat("a", textMeasureCacheMaxTextLen+1)
		longLayout := cachedShapeText(longText, baseFont, 0)
		lw, lh := longLayout.Width, longLayout.Height
		wantLong := ui.ShapeText(longText, baseFont, 0)
		ww, wh := wantLong.Width, wantLong.Height
		if lw != ww || lh != wh {
			t.Fatalf("long text passthrough size mismatch: got (%v,%v), want (%v,%v)", lw, lh, ww, wh)
		}
		shapeLenAfter, _ := textMeasureCacheLens()
		if shapeLenAfter != shapeLenBefore {
			t.Fatalf("long text should not enter cache: len %d -> %d", shapeLenBefore, shapeLenAfter)
		}
	})

	t.Run("MeasureText重复帧命中、参数失效与nil上下文回退", func(t *testing.T) {
		resetTextMeasureCache()
		if w, h := cachedMeasureTextWith(nil, 0, ui.Span{Text: "nil"}); w != 0 || h != 0 {
			t.Fatalf("expected (0,0) for nil context, got (%v,%v)", w, h)
		}

		type step struct {
			maxWidth float32
			span     ui.Span
		}
		cur := ui.NewSignal(&step{
			maxWidth: 0,
			span:     ui.Span{Text: "100% 文本测量", Style: style.FontSize(13)},
		})
		tick := ui.NewSignal(0)
		var gotW, gotH, wantW, wantH float32
		tt := ui.NewTester(func() {
			ui.Dynamic(func() {
				_ = tick.Get()
				s := cur.Get()
				c := ui.Current()
				gotW, gotH = cachedMeasureText(s.maxWidth, s.span)
				th := c.Theme()
				st := s.span.Style
				if style.Resolve(st).Font() == "" {
					st = style.Of(st, style.Font(th.Font))
				}
				if style.Resolve(st).FontSize() == 0 {
					st = style.Of(st, style.FontSize(th.FontSize))
				}
				l := ui.ShapeText(s.span.Text, st, s.maxWidth)
				wantW, wantH = l.Width, l.Height
			})
		}, 400, 120)
		tt.Frame()

		if gotW != wantW || gotH != wantH {
			t.Fatalf("frame 1 mismatch: got (%v,%v), want (%v,%v)", gotW, gotH, wantW, wantH)
		}
		_, _, hits1, misses1 := textMeasureCacheStats()
		if misses1 != 1 {
			t.Fatalf("expected 1 miss after initial frame, got hits=%d misses=%d", hits1, misses1)
		}

		tick.Set(tick.Get() + 1)
		tt.Frame()
		tick.Set(tick.Get() + 1)
		tt.Frame()
		_, _, hits3, misses3 := textMeasureCacheStats()
		if misses3 != 1 || hits3 < hits1+2 {
			t.Fatalf("expected repeated frames to hit cache: hits %d -> %d, misses=%d", hits1, hits3, misses3)
		}

		invalidations := []struct {
			name string
			next step
		}{
			{"宽度变化", step{maxWidth: 36, span: ui.Span{Text: "100% 文本测量", Style: style.FontSize(13)}}},
			{"字号变化", step{maxWidth: 36, span: ui.Span{Text: "100% 文本测量", Style: style.FontSize(17)}}},
			{"文本变化", step{maxWidth: 36, span: ui.Span{Text: "100% 新文本", Style: style.FontSize(17)}}},
			{"斜体变化", step{maxWidth: 0, span: ui.Span{Text: "100%", Style: style.Of(style.FontSize(13), style.Italic(true))}}},
		}
		prevMisses := misses3
		for _, tc := range invalidations {
			cur.Set(&tc.next)
			tt.Frame()
			if gotW != wantW || gotH != wantH {
				t.Fatalf("%s: got (%v,%v), want (%v,%v)", tc.name, gotW, gotH, wantW, wantH)
			}
			_, _, _, curMisses := textMeasureCacheStats()
			if curMisses != prevMisses+1 {
				t.Fatalf("%s: expected miss increment %d -> %d, got %d", tc.name, prevMisses, prevMisses+1, curMisses)
			}
			prevMisses = curMisses
		}
	})

	t.Run("容量上限约束", func(t *testing.T) {
		resetTextMeasureCache()
		font := style.FontSize(13)
		var ctx *ui.Context
		tt := ui.NewTester(func() {
			c := ui.Current()
			ctx = c
			ui.Untrack(func() struct{} {
				for i := 0; i < textMeasureCacheMaxEntries+200; i++ {
					text := fmt.Sprintf("row-%d", i)
					cachedShapeText(text, font, 0)
					cachedMeasureText(0, ui.Span{Text: text, Style: style.FontSize(13)})
				}
				return struct{}{}
			})
		}, 200, 80)
		tt.Frame()
		if ctx == nil {
			t.Fatal("tester context was nil")
		}
		shapeLen, measureLen := textMeasureCacheLens()
		if shapeLen == 0 || shapeLen > textMeasureCacheMaxEntries {
			t.Fatalf("shape cache len out of bounds: %d (max %d)", shapeLen, textMeasureCacheMaxEntries)
		}
		if measureLen == 0 || measureLen > textMeasureCacheMaxEntries {
			t.Fatalf("measure cache len out of bounds: %d (max %d)", measureLen, textMeasureCacheMaxEntries)
		}
	})

	t.Run("renderSidebarScrollingTitle悬停多帧重绘命中ShapeText缓存", func(t *testing.T) {
		resetSidebarHoverCardForTest()
		setAppReduceMotion(t, false)
		resetTextMeasureCache()
		longTitle := strings.Repeat("侧栏跑马灯缓存命中测试标题", 4)
		tick := ui.NewSignal(0)
		tt := ui.NewTester(func() {
			ui.Dynamic(func() {
				_ = tick.Get()
				ui.Row().Style(style.Width(100)).Children(func() {
					renderSidebarScrollingTitle("cache-marquee", longTitle, true, 0, FontSizeThreadTitle, 0, ThemePrimaryText())
				})
			})
		}, 120, 40)
		tt.Frame()

		hits1, misses1, _, _ := textMeasureCacheStats()
		if misses1 != 1 {
			t.Fatalf("expected 1 ShapeText miss on initial frame, got %d", misses1)
		}

		for i := 0; i < 4; i++ {
			tick.Set(tick.Get() + 1)
			tt.Frame()
		}
		hitsAfter, missesAfter, _, _ := textMeasureCacheStats()
		if missesAfter != misses1 {
			t.Fatalf("ShapeText misses should not grow across hover frames: %d -> %d", misses1, missesAfter)
		}
		if hitsAfter < hits1+4 {
			t.Fatalf("expected ShapeText hits to grow by at least 4: %d -> %d", hits1, hitsAfter)
		}
	})
}
