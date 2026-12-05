package mcodeui

import (
	"sync"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	textMeasureCacheMaxEntries = 1024
	textMeasureCacheMaxTextLen = 8192
)

// shapeTextCacheKey 只含 ui.ShapeText 实际读取的样式字段：字体、字号、字重、斜体与行高。
type shapeTextCacheKey struct {
	text       string
	maxWidth   float32
	family     string
	size       float32
	weight     int
	italic     bool
	lineHeight float32
}

type measureTextCacheKey struct {
	shape         shapeTextCacheKey
	themeFont     string
	themeFontSize float32
	locale        string
}

type measureTextCacheValue struct {
	w float32
	h float32
}

// textMeasureCache 的 shape 表存 ui.ShapeText 的结果：它的返回类型在 mygo 的 internal 包里，
// 这里无法写出类型名，所以按 any 存放，由 newShapeTextCache 的类型参数还原。
type textMeasureCache struct {
	mu      sync.RWMutex
	shape   map[shapeTextCacheKey]any
	measure map[measureTextCacheKey]measureTextCacheValue

	shapeHits     atomic.Uint64
	shapeMisses   atomic.Uint64
	measureHits   atomic.Uint64
	measureMisses atomic.Uint64
}

var textMeasureCacheStore = &textMeasureCache{
	shape:   make(map[shapeTextCacheKey]any, 256),
	measure: make(map[measureTextCacheKey]measureTextCacheValue, 256),
}

func newShapeTextCacheKey(text string, st s.Attr, maxWidth float32) shapeTextCacheKey {
	return shapeTextCacheKey{
		text:       text,
		maxWidth:   maxWidth,
		family:     s.Resolve(st).Font(),
		size:       s.Resolve(st).FontSize(),
		weight:     int(s.Resolve(st).FontWeight()),
		italic:     s.Resolve(st).Italic(),
		lineHeight: s.Resolve(st).LineHeight(),
	}
}

func newMeasureTextCacheKey(maxWidth float32, themeFont string, themeFontSize float32, locale string, text string, st s.Attr) measureTextCacheKey {
	return measureTextCacheKey{
		shape:         newShapeTextCacheKey(text, st, maxWidth),
		themeFont:     themeFont,
		themeFontSize: themeFontSize,
		locale:        locale,
	}
}

func evictHalfMap[K comparable, V any](m map[K]V) {
	evict := len(m) / 2
	for k := range m {
		delete(m, k)
		evict--
		if evict <= 0 {
			break
		}
	}
}

// newShapeTextCache 返回缓存 shape 结果的函数：避免悬停跑马灯与列表重绘时重复做文本整形。
// shape 的返回类型 L（*text.Layout）在 mygo 的 internal 包里，只能靠类型推断拿到，所以缓存函数是包级变量而不是普通函数。
func newShapeTextCache[L any](shape func(string, s.Attr, float32) L) func(string, s.Attr, float32) L {
	return func(text string, st s.Attr, maxWidth float32) L {
		if len(text) > textMeasureCacheMaxTextLen {
			textMeasureCacheStore.shapeMisses.Add(1)
			return shape(text, st, maxWidth)
		}
		key := newShapeTextCacheKey(text, st, maxWidth)

		textMeasureCacheStore.mu.RLock()
		cached, ok := textMeasureCacheStore.shape[key]
		textMeasureCacheStore.mu.RUnlock()
		if ok {
			textMeasureCacheStore.shapeHits.Add(1)
			return cached.(L)
		}

		layout := shape(text, st, maxWidth)
		textMeasureCacheStore.mu.Lock()
		if existing, exists := textMeasureCacheStore.shape[key]; exists {
			textMeasureCacheStore.mu.Unlock()
			textMeasureCacheStore.shapeHits.Add(1)
			return existing.(L)
		}
		if len(textMeasureCacheStore.shape) >= textMeasureCacheMaxEntries {
			evictHalfMap(textMeasureCacheStore.shape)
		}
		textMeasureCacheStore.shape[key] = layout
		textMeasureCacheStore.mu.Unlock()
		textMeasureCacheStore.shapeMisses.Add(1)
		return layout
	}
}

// cachedShapeText 缓存 ui.ShapeText 的有界结果。
var cachedShapeText = newShapeTextCache(ui.ShapeText)

// cachedMeasureText 缓存单 span 的测量结果，按上下文主题字体、语言与 Span 的字体样式隔离键。
// 用 ui.ShapeText 量：字体与字号缺省取主题的；只认 Span.Style 的 Font、FontSize、FontWeight、Italic、LineHeight，
// FontFeatures、LetterSpacing 与行内对象、内边距不参与测量。
func cachedMeasureText(maxWidth float32, span ui.Span) (float32, float32) {
	return cachedMeasureTextWith(ui.Current(), maxWidth, span)
}

func cachedMeasureTextWith(c *ui.Context, maxWidth float32, span ui.Span) (float32, float32) {
	if c == nil {
		return 0, 0
	}
	t := c.Theme()
	if t == nil {
		return 0, 0
	}
	st := span.Style
	if s.Resolve(st).Font() == "" {
		st = s.Of(st, s.Font(t.Font))
	}
	if s.Resolve(st).FontSize() == 0 {
		st = s.Of(st, s.FontSize(t.FontSize))
	}
	if len(span.Text) > textMeasureCacheMaxTextLen {
		textMeasureCacheStore.measureMisses.Add(1)
		layout := ui.ShapeText(span.Text, st, maxWidth)
		return layout.Width, layout.Height
	}
	key := newMeasureTextCacheKey(maxWidth, t.Font, t.FontSize, c.Locale(), span.Text, st)

	textMeasureCacheStore.mu.RLock()
	size, ok := textMeasureCacheStore.measure[key]
	textMeasureCacheStore.mu.RUnlock()
	if ok {
		textMeasureCacheStore.measureHits.Add(1)
		return size.w, size.h
	}

	layout := ui.ShapeText(span.Text, st, maxWidth)
	w, h := layout.Width, layout.Height
	textMeasureCacheStore.mu.Lock()
	if existing, exists := textMeasureCacheStore.measure[key]; exists {
		textMeasureCacheStore.mu.Unlock()
		textMeasureCacheStore.measureHits.Add(1)
		return existing.w, existing.h
	}
	if len(textMeasureCacheStore.measure) >= textMeasureCacheMaxEntries {
		evictHalfMap(textMeasureCacheStore.measure)
	}
	textMeasureCacheStore.measure[key] = measureTextCacheValue{w: w, h: h}
	textMeasureCacheStore.mu.Unlock()
	textMeasureCacheStore.measureMisses.Add(1)
	return w, h
}

func resetTextMeasureCache() {
	textMeasureCacheStore.mu.Lock()
	clear(textMeasureCacheStore.shape)
	clear(textMeasureCacheStore.measure)
	textMeasureCacheStore.mu.Unlock()
	textMeasureCacheStore.shapeHits.Store(0)
	textMeasureCacheStore.shapeMisses.Store(0)
	textMeasureCacheStore.measureHits.Store(0)
	textMeasureCacheStore.measureMisses.Store(0)
}

func textMeasureCacheStats() (shapeHits, shapeMisses, measureHits, measureMisses uint64) {
	return textMeasureCacheStore.shapeHits.Load(),
		textMeasureCacheStore.shapeMisses.Load(),
		textMeasureCacheStore.measureHits.Load(),
		textMeasureCacheStore.measureMisses.Load()
}

func textMeasureCacheLens() (shapeLen, measureLen int) {
	textMeasureCacheStore.mu.RLock()
	shapeLen = len(textMeasureCacheStore.shape)
	measureLen = len(textMeasureCacheStore.measure)
	textMeasureCacheStore.mu.RUnlock()
	return shapeLen, measureLen
}
