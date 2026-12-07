package mcodeui

import (
	s "github.com/egoist/mygo/style"
)

// 桌面配额进度条共用尺寸：高度、圆角、时间进度竖线宽度（像素）与底槽遮罩不透明度。
const (
	quotaBarHeight       float32 = 4
	quotaBarRadius       float32 = 2
	quotaMarkerWidth     float32 = 1.5
	quotaBarTrackOpacity float32 = 0.10
)

// quotaLevel 按已用百分比分档：<50 为 low，<80 为 mid，<95 为 high，其余为 critical。
func quotaLevel(percent float64) string {
	if percent < 50 {
		return "low"
	}
	if percent < 80 {
		return "mid"
	}
	if percent < 95 {
		return "high"
	}
	return "critical"
}

// quotaLevelColor 把百分比分档映射为填充色：low→成功色，mid→黄色档，high→警告色，critical→危险色。
func quotaLevelColor(percent float64) s.Color {
	switch quotaLevel(percent) {
	case "low":
		return ThemeSuccess()
	case "mid":
		return ThemeCaution()
	case "high":
		return ThemeWarning()
	default:
		return ThemeDanger()
	}
}

// quotaPercentColor 返回百分比文字的读数色：low 档保持次要文本色，其余跟随分档色。
func quotaPercentColor(percent float64) s.Color {
	if quotaLevel(percent) == "low" {
		return ThemeSecondaryText()
	}
	return quotaLevelColor(percent)
}

// quotaBarTrackColor 返回配额进度条的底槽颜色（10% 遮罩叠层）。
func quotaBarTrackColor() s.Color {
	return s.Palette.Text.Alpha(quotaBarTrackOpacity)
}
