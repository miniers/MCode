package mcodeui

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
	"mcode/internal/modelname"
)

// modelBrandKey 按模型判断胶囊使用的品牌键：模型名/ID 命中已知品牌时返回品牌键，
// 否则退回 Provider 的图标键，让品牌图标与配色跟随模型本身而不是接入方。
func modelBrandKey(providerID, modelID, modelName string) string {
	if brand := modelname.Brand(modelID, modelName); brand != "" {
		return brand
	}
	return providerIconKey(providerID)
}

// modelBrandForModel 用模型选择组件的显示名推导品牌键，供调用方少写一次全名计算。
func modelBrandForModel(providers []ProviderInfo, providerID, modelID string) string {
	return modelBrandKey(providerID, modelID, modelPickerDisplayName(providers, providerID, modelID))
}

// modelShortDisplayName 返回胶囊使用的模型短名：先取完整显示名，再按品牌压短。
func modelShortDisplayName(providers []ProviderInfo, providerID, modelID string) string {
	full := modelPickerDisplayName(providers, providerID, modelID)
	return modelname.Short(full, modelBrandKey(providerID, modelID, full))
}

// modelCapsuleFullNameTip 把胶囊短名省略的信息补回用途说明：胶囊只显示短名时，
// 把模型全名和推理强度接在用途说明后面，供悬停提示使用。base 为空时不加开头换行。
func modelCapsuleFullNameTip(base string, providers []ProviderInfo, sel ModelSelection) string {
	full := modelPickerDisplayName(providers, sel.Provider, sel.Model)
	info := modelPickerModelInfo(providers, sel.Provider, sel.Model)
	tip := effortSignalTip(info.Efforts, sel.Effort, info.DefaultEffort)
	line := locale.T("cmpCapsuleCurrentModel", "name", full)
	if tip != "" {
		line += " · " + tip
	}
	if strings.TrimSpace(base) == "" {
		return line
	}
	return base + "\n" + line
}

// renderModelBrandIcon 按品牌绘制模型图标：品牌有彩色资源时用品牌图标，否则退回 Provider 图标。
func renderModelBrandIcon(providerID, brand string, size float32) {
	if _, ok := colorProviderIcons[brand]; ok {
		renderProviderIcon(brand, size)
		return
	}
	renderProviderIcon(providerID, size)
}

// renderModelPairIcons 并排绘制主代理与子代理的品牌图标（各一个完整图标）：
// 子代理未配置模型、或两侧 provider 与 model 完全相同时只画一个。
func renderModelPairIcons(key string, providers []ProviderInfo, leadProvider, leadModel, beesProvider, beesModel string, size float32) {
	beesProvider = strings.TrimSpace(beesProvider)
	beesModel = strings.TrimSpace(beesModel)
	row := ui.Row().Key(key).Style(style.Gap(Space0), style.Align(style.Center))
	row.Children(func() {
		renderModelBrandIcon(leadProvider, modelBrandForModel(providers, leadProvider, leadModel), size)
		if beesModel == "" {
			return
		}
		if providerIconKey(beesProvider) == providerIconKey(leadProvider) && beesModel == leadModel {
			return
		}
		renderModelBrandIcon(beesProvider, modelBrandForModel(providers, beesProvider, beesModel), size)
	})
}

// effortSignalHeights 返回 n 格信号棒的高度：从 4 线性升到 12，最后一格最高。
func effortSignalHeights(n int) []float32 {
	if n < 2 {
		return nil
	}
	heights := make([]float32, n)
	for i := 0; i < n; i++ {
		heights[i] = 4 + 8*float32(i)/float32(n-1)
	}
	return heights
}

// effortSignalFilled 返回信号格已点亮的格数：当前档位索引加一，未设置时按默认档回退。
func effortSignalFilled(efforts []string, current, def string) int {
	if len(efforts) == 0 {
		return 0
	}
	return effortIndex(efforts, current, def) + 1
}

// effortSignalSampleColor 在等距色标 colors 上按 i/(n-1) 线性插值取色；只有一个色时直接返回。
func effortSignalSampleColor(colors []style.Color, i, n int) style.Color {
	if len(colors) == 0 {
		return style.Transparent
	}
	if len(colors) == 1 || n < 2 {
		return colors[0]
	}
	t := float32(i) / float32(n-1)
	if t <= 0 {
		return colors[0]
	}
	if t >= 1 {
		return colors[len(colors)-1]
	}
	pos := t * float32(len(colors)-1)
	idx := min(int(pos), len(colors)-2)
	return colors[idx].Mix(colors[idx+1], pos-float32(idx))
}

// effortSignalThemeColor 把信号格颜色适配到当前主题：深色原样返回，
// 浅色下近白色改用主文字色、其余颜色压暗，保证在浅色底上可辨。
func effortSignalThemeColor(col style.Color) style.Color {
	if isDark() {
		return col
	}
	if col.R >= 200 && col.G >= 200 && col.B >= 200 {
		return ThemePrimaryText()
	}
	return col.Mix(ThemePrimaryText(), 0.25)
}

// effortSignalTip 返回信号格的悬停提示：当前档位与最高档，档位不足两档时为空串。
func effortSignalTip(efforts []string, current, def string) string {
	if len(efforts) < 2 {
		return ""
	}
	cur := effortLabel(efforts[effortIndex(efforts, current, def)])
	top := effortLabel(efforts[len(efforts)-1])
	return locale.T("cmpCapsuleEffortLine", "cur", cur, "top", top)
}

// effortSignalDuration 是信号格亮灭进度的动画时长，与逐格换色的过渡配合成从左到右依次变化。
const effortSignalDuration = 220 * time.Millisecond

// renderEffortSignal 渲染胶囊里的推理强度信号格：从低到高排列的细竖条，
// 已选到的档位实心（颜色取自 effortTitleGradient），未选到的空心。
func renderEffortSignal(key string, props EffortSliderCardProps) {
	n := len(props.Efforts)
	if n < 2 {
		return
	}
	filled := effortSignalFilled(props.Efforts, props.Current, props.DefaultEffort)
	heights := effortSignalHeights(n)
	colorsMemo := ui.NewMemoFunc(func() []style.Color {
		return effortTitleGradient(props)
	}, slices.Equal)

	row := ui.Row().Key(key).Style(style.Height(IconSM), style.Gap(Space0), style.Align(style.End))
	progress := motionAnimateTo(func() float32 { return float32(filled) }, effortSignalDuration, ui.EaseOut)
	row.Children(func() {
		for i := 0; i < n; i++ {
			idx := i
			on := func() bool { return progress.Get() >= float32(idx)+0.5 }
			colFn := func() style.Color {
				return effortSignalThemeColor(effortSignalSampleColor(colorsMemo.Get(), idx, n))
			}
			ui.Box().Key(fmt.Sprintf("%s/bar-%d", key, idx)).
				Style(
					style.Width(3),
					style.Height(heights[idx]),
					style.Radius(RadiusXS),
					style.BorderWidth(1),
					motionFeedback(),
					style.Background(func() style.Color {
						if on() {
							return colFn()
						}
						return style.Transparent
					}),
					style.BorderColor(func() style.Color {
						if on() {
							return colFn()
						}
						return ThemeSecondaryText().Alpha(0.4)
					}),
				)
		}
	})
}
