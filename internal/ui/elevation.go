package mcodeui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	// ShadowLayer 描述一层阴影。
)

type ShadowLayer struct {
	Y     float32
	Blur  float32
	Alpha float32
}

type Elevation [2]ShadowLayer

var (
	ElevPopover = Elevation{{Y: 2, Blur: 6, Alpha: 0.08}, {Y: 8, Blur: 24, Alpha: 0.12}}
	ElevDialog  = Elevation{{Y: 2, Blur: 8, Alpha: 0.08}, {Y: 12, Blur: 32, Alpha: 0.16}}
	ElevFloat   = ElevDialog
	ElevNone    Elevation
)

const ScrimOpacity float32 = 0.35

func elevationAlpha(alpha float32, layer int, dark bool) float32 {
	if dark {
		if layer == 0 {
			return alpha * (20.0 / 8.0)
		}
		return alpha * (32.0 / 12.0)
	}
	return alpha
}

var (
	elevPopoverShadows = buildElevationShadows(ElevPopover)
	elevDialogShadows  = buildElevationShadows(ElevDialog)
)

func buildElevationShadows(e Elevation) *[]s.BoxShadow {
	if e == ElevNone {
		return nil
	}
	sh := make([]s.BoxShadow, len(e))
	for i, layer := range e {
		sh[i] = s.BoxShadow{
			Y:     layer.Y,
			Blur:  layer.Blur,
			Color: s.LightDark(s.RGBA(0, 0, 0, elevationAlpha(layer.Alpha, i, false)), s.RGBA(0, 0, 0, elevationAlpha(layer.Alpha, i, true))),
		}
	}
	return &sh
}

// elevationShadows 返回与层级对应的阴影列表，供 s.Shadow(...) 或 elevationShadowAttr(...) 使用。
func elevationShadows(e Elevation) *[]s.BoxShadow {
	switch e {
	case ElevNone:
		return nil
	case ElevPopover:
		return elevPopoverShadows
	case ElevDialog:
		return elevDialogShadows
	default:
		return buildElevationShadows(e)
	}
}

func elevationShadowAttr(e Elevation) s.Attr {
	shadows := elevationShadows(e)
	if shadows == nil || len(*shadows) == 0 {
		return s.Attr{}
	}
	return s.Shadow((*shadows)[0], (*shadows)[1:]...)
}

func applyElevation(el ui.Element, e Elevation) ui.Element {
	attr := elevationShadowAttr(e)
	if attr == (s.Attr{}) {
		return el
	}
	return el.Style(attr)
}
