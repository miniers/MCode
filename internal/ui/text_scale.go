package mcodeui

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"mcode/internal/config"
)

type themeFonts struct {
	sidebar, conversation, inter, code, terminal, editor int
}

func resolveThemeFonts(cfg config.AppearanceConfig, id string) themeFonts {
	fonts := cfg.ThemeFonts(id)
	for key, value := range fonts {
		if value <= 0 {
			_, _, fonts[key], _ = config.ThemeFontRange(key)
		} else {
			fonts[key], _ = config.NormalizeThemeFont(key, value)
		}
	}
	return themeFonts{fonts["sidebar"], fonts["conversation"], fonts["interface"], fonts["code"], fonts["terminal"], fonts["editor"]}
}

// currentThemeFonts 的读取随 activeTheme 追踪：在 Style 函数、Effect、Watch 里调用，切换主题才会更新。
func currentThemeFonts() themeFonts {
	return themeFontsFor(activeTheme())
}

// currentThemeFontsPeek 读取字号配置但不订阅 activeTheme，可在后台 goroutine 安全调用。
func currentThemeFontsPeek() themeFonts {
	return themeFontsForPeek(activeThemePeek())
}

func themeFontsFor(theme *resolvedTheme) themeFonts {
	if theme.fixedFonts != nil {
		return *theme.fixedFonts
	}
	if isDark() {
		return theme.darkFonts
	}
	return theme.lightFonts
}

func themeFontsForPeek(theme *resolvedTheme) themeFonts {
	if theme.fixedFonts != nil {
		return *theme.fixedFonts
	}
	if isDarkPeek() {
		return theme.darkFonts
	}
	return theme.lightFonts
}

func sidebarScaleFactor() float32      { return float32(currentThemeFonts().sidebar) / 100 }
func chatScaleFactor() float32         { return float32(currentThemeFonts().conversation) / 100 }
func uiScaleFactor() float32           { return float32(currentThemeFonts().inter) / 100 }
func uiScaleFactorPeek() float32       { return float32(currentThemeFontsPeek().inter) / 100 }
func uiSize(size float32) float32      { return size * uiScaleFactor() }
func sidebarFont(size float32) float32 { return size * sidebarScaleFactor() }
func chatFont(size float32) float32    { return size * chatScaleFactor() }
func uiFont(size float32) float32      { return size * uiScaleFactor() }
func uiFontPeek(size float32) float32  { return size * uiScaleFactorPeek() }
func scaledFont(size float32) float32  { return chatFont(size) }
func scaledFontPeek(size float32) float32 {
	return size * (float32(currentThemeFontsPeek().conversation) / 100)
}
func textScaleFactor() float32  { return chatScaleFactor() }
func codeFontSize() float32     { return float32(currentThemeFonts().code) }
func codeFontSizePeek() float32 { return float32(currentThemeFontsPeek().code) }
func terminalFontSize() int     { return currentThemeFonts().terminal }
func editorFontSize() float32   { return float32(currentThemeFonts().editor) }

var (
	fontBindMu       sync.Mutex
	uiFontBinds      = make(map[float32]func() float32)
	sidebarFontBinds = make(map[float32]func() float32)
	scaledFontBinds  = make(map[float32]func() float32)
	uiSizeBinds      = make(map[float32]func() float32)
	uiSizeLenBinds   = make(map[float32]func() s.Length)
)

func cachedFloatBind(m map[float32]func() float32, size float32, fn func(float32) float32) func() float32 {
	fontBindMu.Lock()
	defer fontBindMu.Unlock()
	if b := m[size]; b != nil {
		return b
	}
	b := func() float32 { return fn(size) }
	m[size] = b
	return b
}

func uiFontBind(size float32) func() float32 { return cachedFloatBind(uiFontBinds, size, uiFont) }
func sidebarFontBind(size float32) func() float32 {
	return cachedFloatBind(sidebarFontBinds, size, sidebarFont)
}
func scaledFontBind(size float32) func() float32 {
	return cachedFloatBind(scaledFontBinds, size, scaledFont)
}
func uiSizeBind(size float32) func() float32 { return cachedFloatBind(uiSizeBinds, size, uiSize) }
func uiCodeFontBind() float32                { return uiFont(codeFontSize()) }
func scaledCodeFontBind() float32            { return scaledFont(codeFontSize()) }

func uiSizeLen(size float32) func() s.Length {
	fontBindMu.Lock()
	defer fontBindMu.Unlock()
	if b := uiSizeLenBinds[size]; b != nil {
		return b
	}
	b := func() s.Length { return s.Px(uiSize(size)) }
	uiSizeLenBinds[size] = b
	return b
}
