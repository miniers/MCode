package mcodeui

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

var (
	// effortOnDark 是白色叠加的基色：ThemeOnAccent 恒为 #FFFFFF，与主题无关。
	effortOnDark = ThemeOnAccent()
	// effortKnobOnLight 与 effortTickOnLight 用于滑轨填充本身是浅色的品牌：滑块描边与已越过刻度改深色。
	effortKnobOnLight = ColorBorderLight
	effortTickOnLight = ColorTextTertiaryLight
)

const (
	effortCardMiniIconSize float32 = 12
	effortResetIconSize    float32 = 13
)

// EffortRosterSlot 定义双槽配对卡片中单侧（主代理或子代理）的行配置。
type EffortRosterSlot struct {
	Key         string
	Role        string // 如 "主代理" / "子代理"，单代理可为空
	BrandID     string
	ProviderID  string
	ModelTitle  string
	Placeholder string // 如 "跟随主代理"
	EffortLabel string // 英文短档位名如 "High" / "Med"，无档位为空
	Active      bool
	Disabled    bool
	LockedTip   string
	Accessory   func() // 可选右侧配件（如子代理并发上限胶囊）
	OnSelect    func() // 点击未激活行切换激活侧
	OnOpenList  func() // 点击激活行或行尾箭头打开该侧模型列表
}

// EffortSliderCardProps 定义推理强度调节卡片的入参属性。
type EffortSliderCardProps struct {
	KeyPrefix         string
	ProviderID        string
	BrandID           string // 模型品牌键，用于配色；为空时回退 ProviderID
	PairProviderID    string
	PairBrandID       string // 子代理模型品牌键，用于配色；为空时回退 PairProviderID
	Paired            bool
	IsBees            bool          // 是否为执行侧 (Bees)
	SwarmOn           bool          // Swarm 是否开启
	ModelTitle        string        // 当前侧模型名称；为空时回退 Subtitle
	Subtitle          string        // 说明行文案
	SubtitlePair      string        // 配对时主导侧说明行“+”后面的子代理模型名，图标取 PairBrandID / PairProviderID
	SubtitleAccessory func()        // 说明行右侧自定义小部件（如并发 Bee 上限胶囊）
	PairFav           *pairFavProps // 说明行左侧的配对收藏按钮；nil 时配对卡片退回 Swarm 标记
	TrailingAccessory func()        // 卡片右侧自定义小部件（默认渲染 Swarm 开关）
	LockedReason      string        // 卡片被禁用时各禁用控件 Tooltip 的说明原因；为空时用通用文案
	Efforts           []string
	Current           string // 当前档位，空表示用 DefaultEffort
	DefaultEffort     string
	SupportsFast      bool
	FastMode          bool
	Disabled          bool
	Roster            []EffortRosterSlot // 非空时按双槽同屏配对卡渲染
	OnEffort          func(string)
	OnToggleFast      func()
	OnReset           func()
	OnOpenModelList   func() // 为 nil 时不显示 chevron
	OnToggleSwarm     func() // 切换 Swarm 状态；为 nil 时卡片右侧不放 Swarm 开关
	Personas          []MagpiePersona
	Persona           string
	OnPersona         func(id string)
	PersonaOpen       *bool  // 可选：由外层持有子菜单开合状态；nil 时使用控件本地状态
	Invalidate        func() // 可选：人设子菜单开关或选中后触发宿主重绘
}

// 逆时针旋转箭头图标（Lucide rotate-ccw）。
var iconRotateCcw = parseLucideSVG(`<path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/><path d="M3 3v5h5"/>`)

// effortSliderSnapIndex 将指定 x 坐标吸附到最近的刻度索引；n<=1 时返回 0，结果限制在 [0, n-1]。
func effortSliderSnapIndex(x, width float32, n int) int {
	if n <= 1 || width <= 0 || x <= 0 {
		return 0
	}
	if x >= width {
		return n - 1
	}
	step := width / float32(n-1)
	idx := int(float32(x)/step + 0.5)
	if idx < 0 {
		idx = 0
	}
	if idx >= n {
		idx = n - 1
	}
	return idx
}

// effortTickPositions 返回 n 个刻度点在宽度 width 内的等距分布横坐标，首尾在两端。
func effortTickPositions(n int, width float32) []float32 {
	if n <= 0 {
		return nil
	}
	if n == 1 {
		return []float32{0}
	}
	pos := make([]float32, n)
	step := width / float32(n-1)
	for i := 0; i < n; i++ {
		pos[i] = float32(i) * step
	}
	pos[n-1] = width
	return pos
}

// effortIndex 依次取：当前值、默认值、中档、首档。
func effortIndex(efforts []string, current, def string) int {
	if len(efforts) == 0 {
		return 0
	}
	if current != "" {
		for i, e := range efforts {
			if e == current {
				return i
			}
		}
	}
	if def != "" {
		for i, e := range efforts {
			if e == def {
				return i
			}
		}
	}
	for i, e := range efforts {
		if e == "medium" {
			return i
		}
	}
	return 0
}

// effortLabel 将推理强度内部英文名转换为中文标签；off→关闭，minimal→最低，none→无，low→低，medium→中，high→高，xhigh→超高，max→最大，其他原样返回。
func effortLabel(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "off":
		return locale.T("cmpEffortOff")
	case "minimal":
		return locale.T("cmpEffortMinimal")
	case "none":
		return locale.T("cmpEffortNone")
	case "low":
		return locale.T("cmpEffortLow")
	case "medium":
		return locale.T("cmpEffortMedium")
	case "high":
		return locale.T("cmpEffortHigh")
	case "xhigh", "extra-high", "extra_high", "extra high":
		return locale.T("cmpEffortXHigh")
	case "max", "ultra":
		return locale.T("cmpEffortMax")
	default:
		return e
	}
}

// effortThumbLabel 将推理强度档位转换为滑块胶囊上展示的英文短标签：
// minimal→Min，off/none→Off，low→Low，medium→Med，high→High，xhigh→XHigh，max/ultra→Max；
// 其他非空值回退 modelEffortTitle，空串返回 ""。
func effortThumbLabel(e string) string {
	trimmed := strings.TrimSpace(e)
	if trimmed == "" {
		return ""
	}
	switch strings.ToLower(trimmed) {
	case "minimal":
		return "Min"
	case "off", "none":
		return "Off"
	case "low":
		return "Low"
	case "medium":
		return "Med"
	case "high":
		return "High"
	case "xhigh", "extra-high", "extra_high", "extra high":
		return "XHigh"
	case "max", "ultra":
		return "Max"
	default:
		return modelEffortTitle(trimmed)
	}
}

// swarmSideTabLabel 生成分段标签展示文案：
// “<角色> · <档位英文名>”，例如“主导 · Medium”“执行 · Max”，档位名与 modelEffortTitle 一致。
// role 取 "lead" 或 "bees"；调用方应传入已回退到模型默认档位的 effort，
// effort 仍为空时只显示角色名；bees 在 off 时返回“执行 · 关闭”。
func swarmSideTabLabel(role string, effort string, off bool) string {
	name := locale.T("cmpRoleBee")
	if role == "lead" {
		name = locale.T("cmpRoleLead")
	}
	effText := ""
	if strings.TrimSpace(effort) != "" {
		effText = modelEffortTitle(effort)
	}
	if role == "lead" {
		if off || effText == "" {
			return name
		}
		return name + " · " + effText
	}
	if off {
		return locale.T("cmpEffortRoleOff", "role", name)
	}
	if effText == "" {
		return name
	}
	return name + " · " + effText
}

// effortLockedTip 返回禁用控件的 Tooltip 文案：优先使用卡片给出的禁用原因。
func effortLockedTip(p EffortSliderCardProps, fallback string) string {
	if tip := strings.TrimSpace(p.LockedReason); tip != "" {
		return tip
	}
	return fallback
}

// effortResetButtonSize 是标题右侧紧凑重置按钮的直径。
const effortResetButtonSize = float32(24)

// renderEffortResetButton 渲染标题右侧的圆形重置按钮：
// 24x24、静止透明，悬停时白 10% 圆底，图标为次要色。
func renderEffortResetButton(p EffortSliderCardProps) {
	st := style.Of(
		style.Width(effortResetButtonSize),
		style.Height(effortResetButtonSize),
		style.Radius(RadiusPill),
		style.Align(style.Center),
		style.Justify(style.Center),
	)
	if !p.Disabled {
		st = style.Of(st, motionPressScale(false),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.10))),
			style.Pressed(style.Scale(0.975)))
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "effort-reset-btn").
		Label(locale.T("cmpEffortResetLabel")).
		Tooltip(effortLockedTip(p, locale.T("cmpEffortReset"))).
		Disabled(p.Disabled).
		Style(st)

	if p.OnReset != nil {
		btn.OnClick(p.OnReset)
	}

	btn.Children(func() {
		ui.Icon(iconRotateCcw).
			Style(style.Width(effortResetIconSize), style.Height(effortResetIconSize), style.TextColor(style.Palette.TextMuted))
	})
}

// pairFavProps 描述说明行左侧配对收藏按钮的状态与行为。
type pairFavProps struct {
	Matched  bool   // 当前主/子模型组合与某个已存配对完全一致
	Name     string // 已匹配配对的显示名，仅 Matched 时用于 Tooltip
	OnToggle func() // 点击切换：未匹配则按默认名保存，已匹配则删除该配对
}

// renderPairFavButton 渲染说明行左侧的配对收藏按钮：已存为配对时是主题色实心星，
// 未存时是次要色半透明线框星；点击在保存与取消之间切换。没有收藏状态时退回 Swarm 标记，
// 保证说明行左侧始终有图标。
func renderPairFavButton(p EffortSliderCardProps) {
	fav := p.PairFav
	if fav == nil || fav.OnToggle == nil {
		ui.Icon(IconSwarm()).Style(style.Width(effortCardMiniIconSize), style.Height(effortCardMiniIconSize), style.TextColor(style.Palette.Text.Alpha(0.75)))
		return
	}
	icon := IconStar()
	label := locale.T("cmpPairSave")
	tip := locale.T("cmpPairSave")
	color := ThemeSecondaryText().Alpha(0.65)
	if fav.Matched {
		icon = IconStarFilled()
		label = locale.T("cmpPairSaved")
		tip = locale.T("cmpPairUnpair")
		color = ThemeAccent()
	}

	st := style.Of(
		style.Width(effortPairFavSize),
		style.Height(effortPairFavSize),
		style.Radius(RadiusPill),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Hover(style.Background(style.Palette.Text.Alpha(0.10))),
		style.Pressed(style.Scale(0.975)), motionPressScale(false),
	)
	btn := ui.ButtonBase().Key(p.KeyPrefix + "effort-pair-fav-btn").
		Label(label).
		Value(map[bool]string{true: locale.T("cmpModelPinned"), false: locale.T("cmpModelUnpinned")}[fav.Matched]).
		Tooltip(tip).
		Checked(fav.Matched).
		Style(st)
	btn.OnClick(fav.OnToggle)
	btn.Children(func() {
		ui.Icon(icon).Style(style.Width(effortCardMiniIconSize), style.Height(effortCardMiniIconSize), style.TextColor(color))
	})
}

// renderEffortBrandIconSize 渲染指定尺寸的 Provider/Brand 图标：
// 若 brandID 非空且在 colorProviderIcons 中存在则优先使用，否则在 providerID 非空时回退 providerID。
func renderEffortBrandIconSize(brandID, providerID string, size float32) {
	brand := strings.TrimSpace(brandID)
	prov := strings.TrimSpace(providerID)
	if brand != "" && colorProviderIcons[brand] != nil {
		renderProviderIcon(brand, size)
	} else if prov != "" {
		renderProviderIcon(prov, size)
	} else if brand != "" {
		renderProviderIcon(brand, size)
	}
}

// renderEffortBrandIcon 渲染 12 号 Provider/Brand 图标。
func renderEffortBrandIcon(brandID, providerID string) {
	renderEffortBrandIconSize(brandID, providerID, 12)
}

// renderEffortSubtitleRow 渲染标题下方的副标题行：
// 配对模式只渲染配对收藏按钮、“+”、子代理 12 号图标与子代理模型名，不再重复主模型名；
// 非配对时仅在存在独立说明（如“跟随主代理”）或 SubtitleAccessory（如并发上限胶囊）时才渲染。
func renderEffortSubtitleRow(p EffortSliderCardProps) {
	hasPair := effortCardPaired(p) && strings.TrimSpace(p.SubtitlePair) != ""
	sub := strings.TrimSpace(p.Subtitle)
	hasNote := !hasPair && sub != "" && sub != effortCardTitle(p)
	hasAcc := p.SubtitleAccessory != nil
	if !hasPair && !hasNote && !hasAcc {
		return
	}

	ui.Row().Key(p.KeyPrefix+"effort-subtitle-row").
		Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space1), style.MinWidth(0)).
		Children(func() {
			if hasPair {
				renderPairFavButton(p)
				ui.Text("+").
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text.Alpha(0.70)), style.NoShrink(true))
				renderEffortBrandIcon(p.PairBrandID, p.PairProviderID)
				ui.Text(p.SubtitlePair).
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text.Alpha(0.70)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				if hasAcc {
					p.SubtitleAccessory()
				}
				return
			}
			if hasNote {
				ui.Text(sub).
					Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Text.Alpha(0.70)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			}
			if hasAcc {
				p.SubtitleAccessory()
			}
		})
}

// iconFastBoltFilled 实心闪电（对齐 SF Symbols 的 bolt.fill）：沿用 Lucide zap 的轮廓路径，仅改为填充绘制。
var iconFastBoltFilled = parseLucideSVG(`<polygon points="13 2 3 14 12 14 11 22 21 10 12 10 13 2" fill="currentColor" stroke="none"/>`)

// effortCardButtonSize 是卡片左右两枚圆形按钮（快速模式、Swarm 开关）的直径。
const effortCardButtonSize = float32(30)

// effortPairFavSize 是说明行配对收藏按钮的直径，比左右两枚圆形按钮小一号。
const effortPairFavSize = float32(15)

// effortFastModeDuration 是快速模式开关开/关切换的过渡时长，取全局展开 token，与模型选择弹层的短促过渡保持一致。
const effortFastModeDuration = motionUnfold

// effortFastModeIconKey 是闪电图标开关进度的动画通道名（同元素上的其他动画需另用键名）。
const effortFastModeIconKey = "fast-mode-icon"

// renderFastModeButton 渲染快速模式开关：30x30 圆形，
// 关闭时白 6%（悬停 10%）底、次要色闪电轮廓；开启时系统黄 18% 底、实心黄色闪电。
func renderFastModeButton(p EffortSliderCardProps) {
	if !p.SupportsFast {
		return
	}
	state := locale.T("cmpEffortOff")
	if p.FastMode {
		state = locale.T("cmpStateOn")
	}
	bg := style.Palette.Text.Alpha(0.06)
	if p.FastMode {
		bg = effortBoltYellow.Alpha(0.18)
	}
	st := style.Of(
		style.Width(effortCardButtonSize),
		style.Height(effortCardButtonSize),
		style.Radius(effortCardButtonSize/2),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
	)
	if !p.FastMode && !p.Disabled {
		st = style.Of(st, style.Hover(style.Background(style.Palette.Text.Alpha(0.10))))
	}
	if !p.Disabled {
		st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
		st = style.Of(st, style.Pressed(style.Scale(0.975)))
		// Colors 与 Pose 同步过渡：开/关切换时底色在系统黄与白色微光之间渐变，按下时弹性微缩。
		st = style.Of(st, motionTransition(ui.Transition{Animation: springSnappy, Colors: true, Pose: true}, style.Attr{}, style.Attr{}))
	} else {
		st = style.Of(st, motionFeedback())
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "fast-mode-btn").
		Label(locale.T("cmpFastMode")).
		Value(state).
		Tooltip(effortLockedTip(p, locale.T("cmpFastMode"))).
		Disabled(p.Disabled).
		Checked(p.FastMode).
		Style(st)

	if p.OnToggleFast != nil {
		btn.OnClick(p.OnToggleFast)
	}

	btn.Children(func() {
		iconOn := float32(0)
		icon := IconByName("zap")
		if p.FastMode {
			iconOn = 1
			icon = iconFastBoltFilled
		}
		ui.Icon(icon).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(func() style.Color { return ThemeSecondaryText().Mix(effortBoltYellow, iconOn) }))
	})
}

// swarmRosterColors 是 Swarm 名册前六位的代表色（Aria、Finn、Cora、Eva、Bram、Dean），
// 按色环顺滑排列使编排开关角向渐变环自然闭合；色值统一由 theme.go 的 identityPalette 提供。
var swarmRosterColors = []style.Color{
	ThemeIdentity("aria"), ThemeIdentity("finn"), ThemeIdentity("cora"),
	ThemeIdentity("eva"), ThemeIdentity("bram"), ThemeIdentity("dean"),
}

// renderProviderRainbowAvatar 渲染卡片右侧的 Swarm 开关：
// 30x30，中间是 16 号 Swarm 标记；开启时外圈 2px 名册色角向渐变环、内衬 accent 微光，
// 标记为主文字色；关闭时只是白 6%（悬停 10%）圆底，标记 60% 不透明。
func renderProviderRainbowAvatar(p EffortSliderCardProps) {
	interactive := p.OnToggleSwarm != nil && !p.Disabled
	st := style.Of(
		style.Width(effortCardButtonSize),
		style.Height(effortCardButtonSize),
		style.Radius(effortCardButtonSize/2),
		style.Align(style.Center),
		style.Justify(style.Center),
	)
	if !p.SwarmOn {
		st = style.Of(st, style.Background(style.Palette.Text.Alpha(0.06)))
		if interactive {
			st = style.Of(st, style.Hover(style.Background(style.Palette.Text.Alpha(0.10))))
		}
	}
	if interactive {
		st = style.Of(st, motionPressScale(false),
			style.Pressed(style.Scale(0.975)))
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "avatar-btn").
		Label(locale.T("cmpSwarmToggle")).
		Value(map[bool]string{true: locale.T("cmpStateOn"), false: locale.T("cmpEffortOff")}[p.SwarmOn]).
		Tooltip(effortLockedTip(p, locale.T("cmpSwarm"))).
		Disabled(p.Disabled).
		Checked(p.SwarmOn).
		Style(st)
	if interactive {
		btn.Group().OnClick(p.OnToggleSwarm)
	}

	if p.SwarmOn {
		btn.Draw(func(painter *ui.Painter, r ui.Rect) {
			stops := make([]ui.GradientStop, 0, len(swarmRosterColors)+1)
			for i, col := range swarmRosterColors {
				stops = append(stops, ui.GradientStop{Color: col, At: float32(i) / float32(len(swarmRosterColors))})
			}
			stops = append(stops, ui.GradientStop{Color: swarmRosterColors[0], At: 1})
			painter.FillConicGradient(r, ui.ConicGradient{Stops: stops}, r.W/2)
			// 镂空环内侧：先用面板底色盖住，再叠一层 accent 微光。
			inner := ui.Rect{X: r.X + 2, Y: r.Y + 2, W: r.W - 4, H: r.H - 4}
			painter.Fill(inner, modelPickerPanelBg(), inner.W/2)
			painter.Fill(inner, ThemeAccent().Alpha(0.16), inner.W/2)
		})
	}

	btn.Children(func() {
		if p.SwarmOn {
			ui.Icon(IconSwarm()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Text))
			return
		}
		if interactive {
			ui.Icon(IconSwarm()).Style(
				style.Width(IconMD),
				style.Height(IconMD),
				style.TextColor(style.Palette.Text.Alpha(0.6)),
				style.GroupHover(style.TextColor(style.Palette.Text)),
			)
			return
		}
		ui.Icon(IconSwarm()).Style(style.Width(IconMD), style.Height(IconMD), style.TextColor(style.Palette.Text.Alpha(0.6)))
	})
}

// effortTrackEffect 归类轨道填充效果：
// 配对 "pair" 优先；否则最高档+快速 "fusion"、快速 "fast"、最高档 "supercharged"、普通 "plain"。
func effortTrackEffect(isMax, isFast, isPair bool) string {
	switch {
	case isPair:
		return "pair"
	case isMax && isFast:
		return "fusion"
	case isMax:
		return "supercharged"
	case isFast:
		return "fast"
	default:
		return "plain"
	}
}

// effortIsMax 判断当前档位是否停在最高档（最后一档，且需多于一个档位）。
func effortIsMax(p EffortSliderCardProps) bool {
	return len(p.Efforts) > 1 && effortIndex(p.Efforts, p.Current, p.DefaultEffort) == len(p.Efforts)-1
}

// effortCardBrand 返回卡片取色用的品牌键：调用方给了 BrandID 就用它，否则回退 ProviderID。
func effortCardBrand(p EffortSliderCardProps) string {
	if brand := strings.TrimSpace(p.BrandID); brand != "" {
		return brand
	}
	return p.ProviderID
}

// effortCardPairBrand 返回执行侧取色用的品牌键：为空时回退 PairProviderID。
func effortCardPairBrand(p EffortSliderCardProps) string {
	if brand := strings.TrimSpace(p.PairBrandID); brand != "" {
		return brand
	}
	return p.PairProviderID
}

// effortPairBeesProvider 返回配对时执行侧（Bees）的品牌；
// 未配置（Bees 跟随主导）时回退主导品牌，使融合渐变退化为品牌色实色。
func effortPairBeesProvider(p EffortSliderCardProps) string {
	if bees := strings.TrimSpace(effortCardPairBrand(p)); bees != "" {
		return bees
	}
	return effortCardBrand(p)
}

// effortTitleColor 返回档位标题的主色：
// 普通档为 accent 提亮 22%，最高档为品牌色，快速为金色（最高档 + 快速时品牌色渐入金色由调用方处理），
// 配对的近端为 Lead 品牌色。滑块暖光取该色。
func effortTitleColor(p EffortSliderCardProps) style.Color {
	switch effortTrackEffect(effortIsMax(p), p.SupportsFast && p.FastMode, p.Paired) {
	case "pair":
		return effortBrandColor(effortCardBrand(p))
	case "fusion", "supercharged":
		return effortBrandColor(effortCardBrand(p))
	case "fast":
		return effortFastColor()
	default:
		return ThemeAccent().Mix(effortOnDark, 0.22)
	}
}

// effortCardPaired 报告卡片是否按配对呈现：只有主导侧卡片承载配对
// （Swarm 标记说明行、Lead→Bees 融合的标题与滑轨），执行侧始终是单模型卡片。
func effortCardPaired(p EffortSliderCardProps) bool {
	return p.Paired && !p.IsBees
}

// effortBrandKind 是最高档滑轨与标题使用的 Provider 品牌配色。
type effortBrandKind int

const (
	effortBrandPurple effortBrandKind = iota // 无 Provider 时的默认紫
	effortBrandClaude
	effortBrandDeepseek
	effortBrandMeta
	effortBrandAntigravity
	effortBrandSilver // 黑白标识的品牌：白色填充、深色刻度
)

// effortBrandOf 把 provider 归入品牌配色；未单列的 Provider 都是黑白标识，归为 silver。
func effortBrandOf(provider string) effortBrandKind {
	switch strings.ToLower(strings.TrimSpace(provider)) {
	case "":
		return effortBrandPurple
	case "claude":
		return effortBrandClaude
	case "deepseek":
		return effortBrandDeepseek
	case "meta":
		return effortBrandMeta
	case "antigravity", "agy", "gemini":
		return effortBrandAntigravity
	default:
		return effortBrandSilver
	}
}

// titleColor 是最高档时档位名的颜色，也是快速融合的近端色。
func (b effortBrandKind) titleColor() style.Color {
	switch b {
	case effortBrandClaude:
		return effortClaudeTitle
	case effortBrandDeepseek:
		return effortDeepseekTitle
	case effortBrandMeta:
		return effortMetaTitle
	case effortBrandAntigravity:
		return effortGeminiColors[1]
	case effortBrandSilver:
		return effortSilverTitle
	default:
		return effortPurpleTitle
	}
}

// fillColors 是最高档滑轨填充（自左向右）；单色时只有一项。
func (b effortBrandKind) fillColors() []style.Color {
	switch b {
	case effortBrandClaude:
		return []style.Color{effortClaudeFill}
	case effortBrandDeepseek:
		return []style.Color{effortDeepseekFill}
	case effortBrandMeta:
		return []style.Color{effortMetaFill, effortMetaFillLight}
	case effortBrandAntigravity:
		return effortGeminiColors
	case effortBrandSilver:
		return []style.Color{effortOnDark, effortSilverFill}
	default:
		return []style.Color{effortPurpleFill}
	}
}

// fillColor 是填充里最深的一色：快速融合的近端与滑块光晕取它。
func (b effortBrandKind) fillColor() style.Color {
	switch b {
	case effortBrandMeta:
		return effortMetaFillDeep
	case effortBrandAntigravity:
		return effortGeminiFill
	case effortBrandSilver:
		// silver 的填充是白→灰，取标题白作为最深色。
		return effortSilverTitle
	default:
		return b.fillColors()[0]
	}
}

// effortPairColors 返回配对配色：Bees 在别的 Provider 上时取其品牌色
// （Gemini 扫色、silver 的浅灰、其余为填充色→标题色），否则取名册前四色；light 表示远端为浅色。
func effortPairColors(p EffortSliderCardProps) (colors []style.Color, light bool) {
	bees := strings.TrimSpace(effortCardPairBrand(p))
	if bees == "" || strings.EqualFold(bees, effortCardBrand(p)) {
		return swarmRosterColors[:4], false
	}
	switch b := effortBrandOf(bees); b {
	case effortBrandAntigravity:
		return effortGeminiColors, false
	case effortBrandSilver:
		return []style.Color{effortSilverPair, effortSilverPairHi}, true
	default:
		return []style.Color{b.fillColor(), b.titleColor()}, false
	}
}

// effortTitleGradient 返回档位名自左向右的颜色：
// 配对为 Lead 品牌标题色接 Bees 色（提亮 18%），快速时尾端加金；否则最高档 + 快速为品牌→金，
// 最高档为品牌标题色（Antigravity 为 Gemini 扫色），快速为金，普通档为 accent 提亮 22%。
func effortTitleGradient(p EffortSliderCardProps) []style.Color {
	brand := effortBrandOf(effortCardBrand(p))
	isFast := p.SupportsFast && p.FastMode
	if effortCardPaired(p) {
		bees, _ := effortPairColors(p)
		colors := []style.Color{brand.titleColor()}
		for _, col := range bees {
			colors = append(colors, col.Mix(effortOnDark, 0.18))
		}
		if isFast {
			colors = append(colors, effortFastTitle)
		}
		return colors
	}
	switch isMax := effortIsMax(p); {
	case isMax && isFast:
		return []style.Color{brand.titleColor(), effortFastTitle}
	case isMax && brand == effortBrandAntigravity:
		return effortGeminiColors
	case isMax:
		return []style.Color{brand.titleColor()}
	case isFast:
		return []style.Color{effortFastTitle}
	default:
		return []style.Color{ThemeAccent().Mix(effortOnDark, 0.22)}
	}
}

// effortTrackLook 返回滑轨已选部分的填充与刻度色。
type effortTrackLook struct {
	fill  []style.Color
	light bool // 滑块下的填充为浅色：刻度与滑块描边改用深色
}

func effortTrackLookFor(p EffortSliderCardProps) effortTrackLook {
	brand := effortBrandOf(effortCardBrand(p))
	isFast := p.SupportsFast && p.FastMode
	if effortCardPaired(p) {
		bees, light := effortPairColors(p)
		return effortTrackLook{fill: append([]style.Color{brand.fillColor()}, bees...), light: light}
	}
	switch effortTrackEffect(effortIsMax(p), isFast, false) {
	case "supercharged":
		return effortTrackLook{fill: brand.fillColors(), light: brand == effortBrandSilver}
	case "fusion":
		return effortTrackLook{fill: []style.Color{brand.fillColor(), brand.fillColor(), effortFastFill}}
	case "fast":
		return effortTrackLook{fill: []style.Color{effortFastFill}}
	default:
		return effortTrackLook{fill: []style.Color{ThemeAccent()}}
	}
}

// effortGradientStops 把等距颜色列表转成线性渐变色标。
func effortGradientStops(colors []style.Color) []ui.GradientStop {
	if len(colors) == 1 {
		return []ui.GradientStop{{Color: colors[0], At: 0}, {Color: colors[0], At: 1}}
	}
	stops := make([]ui.GradientStop, len(colors))
	for i, col := range colors {
		stops[i] = ui.GradientStop{Color: col, At: float32(i) / float32(len(colors)-1)}
	}
	return stops
}

// effortSampleColors 在等距颜色列表上按 t∈[0,1] 取插值色。
func effortSampleColors(colors []style.Color, t float32) style.Color {
	if len(colors) == 1 {
		return colors[0]
	}
	pos := min(max(t, 0), 1) * float32(len(colors)-1)
	i := min(int(pos), len(colors)-2)
	return colors[i].Mix(colors[i+1], pos-float32(i))
}

const (
	effortTrackH   = float32(34) // 轨道高度，全圆角
	effortThumbD   = float32(42) // 滑轨整体高度，留足点击热区与按下微缩放空间
	effortThumbW   = float32(64) // 固定毛玻璃胶囊手柄宽度，避免切换档位时刻度点左右抖动
	effortThumbH   = float32(36) // 毛玻璃胶囊手柄高度
	effortDotD     = float32(5)  // 档位刻度圆点直径
	effortTitleSz  = float32(16) // 标题模型名字号
	effortTitleWgt = 500         // 标题模型名字重（.medium）
)

// renderEffortSlider 渲染推理强度滑轨：42 高的区域里居中一条 34 高的
// 胶囊轨道，已选部分按 TrackLook 填色并一直填到胶囊右缘，每档一个 5px 圆点，上覆 64x36 的毛玻璃胶囊手柄。
// 首尾档位的圆点内缩半个胶囊宽度（32px），使胶囊在两端也严丝合缝落在轨道内。
func renderEffortSlider(p EffortSliderCardProps) {
	n := len(p.Efforts)
	if n == 0 {
		return
	}
	curIdx := effortIndex(p.Efforts, p.Current, p.DefaultEffort)
	const inset = effortThumbW / 2

	value := ui.NewSignal(float64(curIdx))
	pressed := ui.NewSignal(false)
	idxMemo := ui.NewMemo(func() int {
		return effortSliderSnapIndex(float32(value.Get()), float32(n-1), n)
	})

	slider := ui.SliderBase(value, 0, float64(n-1), ui.SliderOptions{Step: 1}).Key(p.KeyPrefix+"effort-slider").
		Label(locale.T("cmpReasoningEffort")).
		Value(func() string { return effortThumbLabel(p.Efforts[idxMemo.Get()]) }).
		Disabled(p.Disabled).
		Style(
			style.Height(effortThumbD),
			style.Padding(0, inset, 0, inset),
			style.AlignSelf(style.Stretch),
		)

	slider.OnPointer(func(ev ui.PointerEvent) {
		if p.Disabled {
			return
		}
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button == 0 {
				pressed.Set(true)
			}
		case ui.PointerRelease, ui.PointerCancel:
			pressed.Set(false)
		}
		if (ev.Kind == ui.PointerPress || ev.Kind == ui.PointerMove) && ev.Button == 0 {
			w := slider.LayoutBounds().W
			slideW := max(float32(0), w-effortThumbW)
			idx := effortSliderSnapIndex(ev.X-inset, slideW, n)
			value.Set(float64(idx))
		}
	})
	slider.OnKey(func(k ui.KeyEvent) bool {
		if p.Disabled || k.Mods != 0 {
			return false
		}
		cur := idxMemo.Peek()
		next := cur
		switch k.Key {
		case ui.KeyLeft, ui.KeyDown:
			next = max(0, cur-1)
		case ui.KeyRight, ui.KeyUp:
			next = min(n-1, cur+1)
		case ui.KeyPageDown:
			next = max(0, cur-1)
		case ui.KeyPageUp:
			next = min(n-1, cur+1)
		case ui.KeyHome:
			next = 0
		case ui.KeyEnd:
			next = n - 1
		default:
			return false
		}
		value.Set(float64(next))
		return true
	})

	first := true
	ui.Watch(idxMemo.Get, func(idx, _ int) {
		if first {
			first = false
			return
		}
		if p.OnEffort != nil {
			p.OnEffort(p.Efforts[idx])
		}
	})

	var tickLabels []string
	if len(p.Roster) == 0 {
		tickLabels = make([]string, n)
		for i, eff := range p.Efforts {
			tickLabels[i] = effortThumbLabel(eff)
		}
	}

	ui.Effect(func() {
		idxMemo.Get()
		pressed.Get()
		reduceMotion()
		_ = activeTheme()
		slider.Repaint()
	})
	slider.Draw(func(painter *ui.Painter, r ui.Rect) {
		idx := idxMemo.Peek()
		look := effortTrackLookFor(p)
		drawEffortTrack(painter, r, n, idx, look, pressed.Peek(), reduceMotionPeek(), effortThumbLabel(p.Efforts[idx]), tickLabels)
	})
}

// drawEffortTrack 绘制滑轨：白 10% 轨道、TrackLook 填充、刻度点或短档位名（已越过的用 TrackLook 刻度色，
// 其余白 32% 或至少 60% 不透明度的短名），最后绘制带当前英文短档位名的毛玻璃胶囊手柄，保证在任意轨道填充色上文字对比度清晰。
func drawEffortTrack(painter *ui.Painter, r ui.Rect, n, curIdx int, look effortTrackLook, pressed, reduced bool, thumbText string, tickLabels []string) {
	const inset = effortThumbW / 2

	slideW := max(float32(0), r.W-effortThumbW)
	frac := float32(0)
	if n > 1 {
		frac = float32(curIdx) / float32(n-1)
	}
	curX := r.X + inset + slideW*frac
	midY := r.Y + r.H/2
	trackRect := ui.Rect{X: r.X, Y: midY - effortTrackH/2, W: r.W, H: effortTrackH}

	painter.Fill(trackRect, ThemeOverlay(0.10), effortTrackH/2)

	fillRect := ui.Rect{X: r.X, Y: trackRect.Y, W: curX - r.X + inset, H: effortTrackH}
	painter.FillGradient(fillRect, ui.LinearGradient{Angle: 90, Stops: effortGradientStops(look.fill)}, effortTrackH/2)

	showLabels := len(tickLabels) == n && n > 1 && slideW/float32(n-1) >= 36
	passed := ThemeSecondaryText()
	if look.light {
		passed = effortTickOnLight
	}
	for i, stop := range effortTickPositions(n, slideW) {
		stopX := r.X + inset + stop
		if showLabels {
			if i == curIdx {
				continue
			}
			if label := strings.TrimSpace(tickLabels[i]); label != "" {
				col := ThemeOverlay(0.60)
				if stopX <= curX+0.5 {
					col = passed
				}
				layout := ui.ShapeText(label, style.Of(style.FontSize(uiFont(TypeCaption)), style.FontWeight(500)), 0)
				tw, th := layout.Width, layout.Height
				painter.Text(layout, stopX-tw/2, midY-th/2, col)
				continue
			}
		}
		dot := ThemeOverlay(0.32)
		if stopX <= curX+0.5 {
			dot = passed
		}
		painter.Fill(ui.Rect{X: stopX - effortDotD/2, Y: midY - effortDotD/2, W: effortDotD, H: effortDotD}, dot, effortDotD/2)
	}

	w, h := effortThumbW, effortThumbH
	if pressed && !reduced {
		w *= 1.04
		h *= 1.04
	}
	knob := ui.Rect{X: curX - w/2, Y: midY - h/2, W: w, H: h}
	radius := h / 2

	if look.light {
		painter.Fill(knob, ThemeOverlay(0.86), radius)
		painter.FillGradient(knob, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ThemeOverlay(0.96), At: 0},
				{Color: ThemeOverlay(0.74), At: 1},
			},
		}, radius)
		painter.Border(knob, effortKnobOnLight, 1, radius)
	} else {
		// 深色/彩色填充轨道用半透明深雾毛玻璃底叠柔白高光，确保纯白短档位文字对比度充足。
		painter.Fill(knob, ThemeSurfaceMain().Alpha(0.78), radius)
		painter.FillGradient(knob, ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: ThemeOverlay(0.22), At: 0},
				{Color: ThemeOverlay(0.06), At: 1},
			},
		}, radius)
		painter.Border(knob, ThemeTertiaryText(), 1, radius)
	}

	if thumbText != "" {
		textColor := effortOnDark
		if look.light {
			textColor = ColorTextPrimaryLight
		}
		layout := ui.ShapeText(thumbText, style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(600)), 0)
		tw, th := layout.Width, layout.Height
		painter.Text(layout, knob.X+(knob.W-tw)/2, knob.Y+(knob.H-th)/2, textColor)
	}
}

// effortCardTitle 返回卡片大标题：优先返回 ModelTitle，为空时回退 Subtitle，两者均为空时回退“标准”。
func effortCardTitle(p EffortSliderCardProps) string {
	if title := strings.TrimSpace(p.ModelTitle); title != "" {
		return title
	}
	if sub := strings.TrimSpace(p.Subtitle); sub != "" {
		return sub
	}
	return locale.T("cmpEffortStandard")
}

// effortTitleColors 返回标题文字水平渐变起始与终止颜色：
// 普通档为 accent 提亮色（即 effortTitleColor）；快速模式金色；最高档 Provider 品牌色；
// 最高档 + 快速为品牌色 → 金色；配对时为 Lead 品牌色 → Bees 品牌色融合，
// 配对 + 快速时尾端收在金色（两色返回无法再容纳 Bees 色，快速时以金色收尾）。
func effortTitleColors(p EffortSliderCardProps) (style.Color, style.Color) {
	isFast := p.SupportsFast && p.FastMode
	switch effortTrackEffect(effortIsMax(p), isFast, p.Paired) {
	case "pair":
		from := effortBrandColor(effortCardBrand(p))
		to := effortBrandColor(effortPairBeesProvider(p))
		if isFast {
			to = effortFastColor()
		}
		return from, to
	case "fusion":
		return effortBrandColor(effortCardBrand(p)), effortFastColor()
	case "fast":
		gold := effortFastColor()
		return gold, gold
	case "supercharged":
		brand := effortBrandColor(effortCardBrand(p))
		return brand, brand
	default:
		return effortTitleColor(p), effortTitleColor(p)
	}
}

// fitEffortGradientText 将多色渐变标题裁剪到 maxW 以内（超出时末尾加省略号），
// 保持与 SingleLine().Ellipsis("…") 一致的截断行为。
func fitEffortGradientText(s string, st style.Attr, maxW float32) string {
	if maxW <= 0 {
		return s
	}
	w := ui.ShapeText(s, st, 0).Width
	if w <= maxW+0.5 {
		return s
	}
	runes := []rune(s)
	lo, hi := 0, len(runes)
	for lo < hi {
		mid := (lo + hi + 1) / 2
		cand := string(runes[:mid]) + "…"
		cw := ui.ShapeText(cand, st, 0).Width
		if cw <= maxW+0.5 {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	if lo <= 0 {
		return "…"
	}
	return string(runes[:lo]) + "…"
}

// renderEffortTitle 渲染模型名标题（16 号、medium）：普通态用高对比主文字色，
// 配对/快速/最高档时用柔和提亮的品牌或金色渐变，保证在深色面板上对比度 ≥ 4.5:1。
func renderEffortTitle(p EffortSliderCardProps) {
	renderEffortTitleWithStyle(p, effortCardTitle(p), func() float32 { return effortTitleSz }, effortTitleWgt)
}

// renderEffortTitleWithStyle 按指定字号与字重渲染渐变或高对比模型名。
func renderEffortTitleWithStyle(p EffortSliderCardProps, title string, fontSizeFn func() float32, fontWeight int) {
	if strings.TrimSpace(title) == "" {
		title = locale.T("cmpEffortStandard")
	}
	textStyle := style.Of(
		style.FontSize(fontSizeFn),
		style.FontWeight(style.Weight(fontWeight)),
		style.SingleLine(true),
		style.Ellipsis("…"),
		style.MinWidth(0),
	)
	if effortTrackEffect(effortIsMax(p), p.SupportsFast && p.FastMode, effortCardPaired(p)) == "plain" {
		ui.Text(title).Style(style.Of(textStyle, style.TextColor(style.Palette.Text)))
		return
	}
	colors := effortTitleGradient(p)
	if len(colors) == 1 {
		col := colors[0].Mix(effortOnDark, 0.20)
		textStyle = style.Of(textStyle, style.TextColor(col))
		ui.Text(title).Style(textStyle)
		return
	}
	soft := make([]style.Color, len(colors))
	for i, col := range colors {
		soft[i] = col.Mix(effortOnDark, 0.20)
	}
	textStyle = style.Of(textStyle, style.TextColor(style.Transparent))
	titleEl := ui.Text(title).Style(textStyle)
	ui.Effect(func() {
		_ = activeTheme()
		_ = fontSizeFn()
		titleEl.Repaint()
	})
	titleEl.Draw(func(painter *ui.Painter, r ui.Rect) {
		st := style.Of(style.FontSize(fontSizeFn()), style.FontWeight(style.Weight(fontWeight)))
		display := fitEffortGradientText(title, st, r.W)
		// MyGo 无原生渐变文本 API：按 rune 序号着色绘制渐变文本。
		runes := []rune(display)
		layout := ui.ShapeText(display, st, 0)
		th := layout.Height
		painter.TextColored(layout, r.X, r.Y+(r.H-th)/2, soft[0], func(i int) (style.Color, bool) {
			if i < 0 || i >= len(runes) {
				return style.Color{}, false
			}
			t := float32(0)
			if len(runes) > 1 {
				t = float32(i) / float32(len(runes)-1)
			}
			return effortSampleColors(soft, t), true
		})
	})
}

// effortTitleCaption 返回标题按钮的悬停提示：不可进入模型列表时为空串。
func effortTitleCaption(p EffortSliderCardProps) string {
	if p.OnOpenModelList == nil {
		return ""
	}
	if p.Disabled {
		return effortLockedTip(p, locale.T("cmpSelectModel"))
	}
	return locale.T("cmpSelectModel")
}

// renderEffortTitleRow 渲染模型名标题行：14px 品牌图标 + 模型名 + 次要色“›”组成的标题按钮
// （点击进入模型列表），OnReset 非空时右侧紧跟 24x24 重置按钮。
func renderEffortTitleRow(p EffortSliderCardProps) {
	ui.Row().Key(p.KeyPrefix+"title-row").
		Style(style.Align(style.Center), style.Justify(style.Center), style.Gap(Space1), style.MinWidth(0)).
		Children(func() {
			canOpen := p.OnOpenModelList != nil
			titleStyle := style.Of(
				style.Padding(Space0, Space2),
				style.Radius(RadiusSM),
				style.MinWidth(0),
			)
			if canOpen && !p.Disabled {
				titleStyle = style.Of(titleStyle, motionPressScale(false),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					style.Pressed(style.Scale(0.975)))
			}
			titleBtn := ui.ButtonBase().Key(p.KeyPrefix + "title-btn").
				Label(locale.T("cmpSelectOtherModel")).
				Tooltip(effortTitleCaption(p)).
				Disabled(p.Disabled || !canOpen).
				Style(titleStyle)

			if canOpen && !p.Disabled {
				titleBtn.OnClick(p.OnOpenModelList)
			}

			titleBtn.Children(func() {
				ui.Row().Key(p.KeyPrefix+"title-content").
					Style(style.Align(style.Center), style.Gap(Space1), style.MinWidth(0)).
					Children(func() {
						if strings.TrimSpace(p.BrandID) != "" || strings.TrimSpace(p.ProviderID) != "" {
							renderEffortBrandIconSize(p.BrandID, p.ProviderID, 14)
						}
						renderEffortTitle(p)
						if canOpen {
							ui.Icon(IconChevronRight()).
								Style(style.Width(effortCardMiniIconSize), style.Height(effortCardMiniIconSize), style.TextColor(style.Palette.TextMuted))
						}
					})
			})

			if p.OnReset != nil {
				renderEffortResetButton(p)
			}
		})
}

// renderEffortSliderCard 渲染推理强度卡片：
// 当 Roster 非空时按方案 B 渲染（顶部工具栏 + 双槽同屏配对卡 + 底部滑轨）；
// 否则保留单卡布局以兼容设置页 Inline 模式与独立单测。
func renderEffortSliderCard(p EffortSliderCardProps) {
	if len(p.Roster) > 0 {
		renderEffortRosterCard(p)
		return
	}
	ui.Column().Key(p.KeyPrefix+"effort-slider-card").
		Style(style.Gap(Space3), style.Padding(Space3, Space4, Space4, Space4)).
		Children(func() {
			ui.Row().Key(p.KeyPrefix+"card-head-row").
				Style(style.Align(style.Center), style.Gap(Space4), style.AlignSelf(style.Stretch)).
				Children(func() {
					if p.SupportsFast {
						renderFastModeButton(p)
					} else {
						ui.Box().Key(p.KeyPrefix+"fast-spacer").Style(style.Width(effortCardButtonSize), style.Height(effortCardButtonSize))
					}

					ui.Column().Key(p.KeyPrefix+"card-head-center").
						Style(style.Align(style.Center), style.Grow(1), style.MinWidth(0), style.Gap(Space0)).
						Children(func() {
							renderEffortTitleRow(p)
							renderEffortSubtitleRow(p)
						})

					switch {
					case p.TrailingAccessory != nil:
						p.TrailingAccessory()
					case p.OnToggleSwarm != nil:
						renderProviderRainbowAvatar(p)
					default:
						ui.Box().Key(p.KeyPrefix+"swarm-spacer").Style(style.Width(effortCardButtonSize), style.Height(effortCardButtonSize))
					}
				})

			renderEffortSliderSection(p)
		})
}

const (
	effortToolbarBtnSize  = float32(26)
	effortToolbarIconSize = float32(13)
	effortSwarmBadgeSize  = float32(20)
	effortSwarmRingWidth  = float32(1.5)
	effortSwarmIconSize   = float32(11)
	effortRosterRowMinH   = float32(40)
	effortRosterBarW      = float32(3)
	effortRosterBarInsetY = float32(8)
	effortRosterBarRadius = float32(1.5)
)

func renderEffortSliderSection(p EffortSliderCardProps) {
	if len(p.Efforts) <= 1 {
		return
	}
	renderEffortSlider(p)
}

func renderEffortRosterCard(p EffortSliderCardProps) {
	ui.Column().Key(p.KeyPrefix+"effort-slider-card").
		Style(style.Padding(Space3, Space4, Space4, Space4), style.Gap(Space3)).
		Children(func() {
			hasPersona := p.OnPersona != nil && len(p.Personas) > 0
			if p.OnToggleSwarm != nil || p.PairFav != nil || p.SupportsFast || p.OnReset != nil || p.TrailingAccessory != nil || hasPersona {
				renderEffortRosterToolbar(p)
			}
			renderEffortRosterSlots(p)
			renderEffortSliderSection(p)
		})
}

func renderEffortRosterToolbar(p EffortSliderCardProps) {
	ui.Row().Key(p.KeyPrefix+"card-toolbar").
		Style(style.MinHeight(ControlMD), style.Align(style.Center), style.Justify(style.SpaceBetween), style.AlignSelf(style.Stretch)).
		Children(func() {
			switch {
			case p.OnToggleSwarm != nil:
				renderEffortSwarmCapsule(p)
			case p.TrailingAccessory != nil:
				p.TrailingAccessory()
			default:
				ui.Box().Key(p.KeyPrefix + "toolbar-spacer")
			}

			ui.Row().Key(p.KeyPrefix+"toolbar-actions").
				Style(style.Align(style.Center), style.Gap(Space2)).
				Children(func() {
					if p.OnPersona != nil && len(p.Personas) > 0 {
						renderToolbarPersonaButton(p)
					}
					if p.PairFav != nil {
						renderToolbarPairFavButton(p)
					}
					if p.SupportsFast {
						renderToolbarFastModeButton(p)
					}
					if p.OnReset != nil {
						renderToolbarResetButton(p)
					}
				})
		})
}

func personaDisplayTitle(current string, personas []MagpiePersona) string {
	if current == "" || current == personaNoneValue {
		return locale.T("cmpNoPersona")
	}
	for _, item := range personas {
		if item.ID == current {
			if item.Name != "" {
				return item.Name
			}
			return item.ID
		}
	}
	return locale.T("cmpNoPersona")
}

func renderToolbarPersonaButton(p EffortSliderCardProps) {
	personaActive := strings.TrimSpace(p.Persona) != "" && p.Persona != personaNoneValue && p.Persona != "无人设" && p.Persona != locale.T("cmpNoPersona")
	displayTitle := personaDisplayTitle(p.Persona, p.Personas)

	personaOpen := p.PersonaOpen
	if personaOpen == nil {
		b := false
		personaOpen = &b
	}
	openSig := ui.NewSignal(*personaOpen)

	iconColor := func() style.Color {
		if personaActive {
			return ThemeAccent().Mix(effortOnDark, 0.22)
		}
		return style.Palette.TextMuted
	}

	baseBg := style.Palette.Text.Alpha(0.05)
	borderColor := style.Palette.Text.Alpha(0.06)
	hoverBg := style.Palette.Text.Alpha(0.10)
	if personaActive {
		baseBg = style.Palette.Accent.Alpha(0.18)
		borderColor = style.Palette.Accent.Alpha(0.36)
		hoverBg = style.Palette.Accent.Alpha(0.26)
	}
	btnStyle := style.Of(
		style.Width(effortToolbarBtnSize),
		style.Height(effortToolbarBtnSize),
		style.Radius(RadiusMD),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(baseBg),
		style.BorderWidth(1),
		style.BorderColor(borderColor),
	)
	if !p.Disabled {
		btnStyle = style.Of(
			btnStyle,
			style.When(func() bool { return !reduceMotion() }, style.Of(motionPressStyle, style.Pose(style.Transform{Scale: 1}))),
			style.Hover(style.Background(hoverBg)),
			style.Pressed(style.Scale(0.975)),
		)
	}
	btnStyle = style.Of(btnStyle, style.When(openSig.Get, style.Background(hoverBg)))

	btn := ui.ButtonBase().Key(p.KeyPrefix + "persona-btn").
		Label(locale.T("cmpPersona")).
		Value(displayTitle).
		Tooltip(effortLockedTip(p, locale.T("cmpPersonaTooltip", "title", displayTitle))).
		Disabled(p.Disabled).
		Checked(personaActive).
		Style(btnStyle)

	if !p.Disabled {
		btn.OnClick(func() {
			togglePopoverOpen(openSig)
			*personaOpen = openSig.Peek()
			if p.Invalidate != nil {
				p.Invalidate()
			}
		})
	}
	btn.Children(func() {
		ui.Icon(IconUserRoundCheck()).Style(style.Width(effortToolbarIconSize), style.Height(effortToolbarIconSize), style.TextColor(iconColor))
	})

	popoverBg := style.Palette.Inverse
	appFlyoutPopover(p.KeyPrefix+"persona-popover", btn, openSig, func() {
		*personaOpen = false
	}, appFlyoutProps{Width: 156, Background: &popoverBg}, func() {
		optionsCol := ui.Column().Key(p.KeyPrefix+"persona-options").
			Style(
				style.Width(156),
				style.Padding(Space1),
				style.Gap(Space0),
				style.Radius(RadiusMD),
				style.Background(style.Palette.Inverse),
				style.BorderWidth(1),
				style.BorderColor(style.Palette.Border),
			).
			FocusGroup(ui.Vertical)
		optionsCol = applyElevation(optionsCol, ElevPopover)
		optionsCol.Children(func() {
			renderEffortPersonaOption(p, personaOpen, openSig, personaNoneValue, locale.T("cmpNoPersona"))
			for _, item := range p.Personas {
				if item.ID == "" || item.ID == personaNoneValue {
					continue
				}
				name := item.Name
				if name == "" {
					name = item.ID
				}
				renderEffortPersonaOption(p, personaOpen, openSig, item.ID, name)
			}
		})
	})
}

func renderEffortPersonaOption(p EffortSliderCardProps, personaOpen *bool, openSig *ui.Signal[bool], id, title string) {
	checked := personaMenuChecked(p.Persona, id, p.Personas)
	bg := style.Transparent
	if checked {
		bg = style.Palette.Text.Alpha(0.05)
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix+"persona-opt-"+id).
		Label(title).
		Checked(checked).
		Style(
			style.Height(RowHeightCompact),
			style.Padding(0, Space2),
			style.Radius(RadiusXS),
			style.Width(style.Fill),
			style.Justify(style.Start),
			style.Background(bg),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
		)

	btn.OnClick(func() {
		*personaOpen = false
		openSig.Set(false)
		if p.OnPersona != nil {
			p.OnPersona(id)
		}
		if p.Invalidate != nil {
			p.Invalidate()
		}
	})
	btn.Children(func() {
		ui.Row().Key(p.KeyPrefix+"persona-opt-row-"+id).
			Style(style.Align(style.Center), style.Gap(Space2), style.Grow(1)).
			Children(func() {
				ui.Text(title).
					Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"))

				if checked {
					ui.Icon(IconCheck()).Style(style.Width(effortCardMiniIconSize), style.Height(effortCardMiniIconSize), style.TextColor(func() style.Color { return ThemeAccent().Mix(effortOnDark, 0.22) }))
				}
			})
	})
}

func renderEffortSwarmCapsule(p EffortSliderCardProps) {
	interactive := p.OnToggleSwarm != nil && !p.Disabled
	tip := locale.T("cmpSwarm")
	bg := style.Palette.Text.Alpha(0.04)
	hoverBg := style.Palette.Text.Alpha(0.09)
	borderColor := style.Palette.Text.Alpha(0.07)
	if p.SwarmOn {
		bg = style.Palette.Text.Alpha(0.06)
		hoverBg = style.Palette.Text.Alpha(0.11)
		borderColor = style.Palette.Text.Alpha(0.10)
	}
	st := style.Of(
		style.Height(effortToolbarBtnSize),
		style.Radius(RadiusXL),
		style.Padding(0, Space3, 0, Space1),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(borderColor),
	)
	if interactive {
		st = style.Of(st, motionPressScale(false),
			style.Hover(style.Background(hoverBg)),
			style.Pressed(style.Scale(0.975)))
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "avatar-btn").
		Label(locale.T("cmpSwarmToggle")).
		Value(map[bool]string{true: locale.T("cmpStateOn"), false: locale.T("cmpEffortOff")}[p.SwarmOn]).
		Tooltip(effortLockedTip(p, tip)).
		Disabled(p.Disabled).
		Checked(p.SwarmOn).
		Style(st)

	if interactive {
		btn.OnClick(p.OnToggleSwarm)
	}

	btn.Children(func() {
		ui.Row().Key(p.KeyPrefix+"swarm-capsule-row").
			Style(style.Align(style.Center), style.Gap(Space2)).
			Children(func() {
				badgeStyle := style.Of(
					style.Width(effortSwarmBadgeSize),
					style.Height(effortSwarmBadgeSize),
					style.Radius(effortSwarmBadgeSize/2),
					style.Align(style.Center),
					style.Justify(style.Center),
				)
				if p.SwarmOn {
					badge := ui.Box().Key(p.KeyPrefix + "swarm-badge").Style(badgeStyle)
					badge.Draw(func(painter *ui.Painter, r ui.Rect) {
						stops := make([]ui.GradientStop, 0, len(swarmRosterColors)+1)
						for i, col := range swarmRosterColors {
							stops = append(stops, ui.GradientStop{Color: col, At: float32(i) / float32(len(swarmRosterColors))})
						}
						stops = append(stops, ui.GradientStop{Color: swarmRosterColors[0], At: 1})
						painter.FillConicGradient(r, ui.ConicGradient{Stops: stops}, r.W/2)
						inner := ui.Rect{
							X: r.X + effortSwarmRingWidth,
							Y: r.Y + effortSwarmRingWidth,
							W: r.W - effortSwarmRingWidth*2,
							H: r.H - effortSwarmRingWidth*2,
						}
						painter.Fill(inner, modelPickerPanelBg(), inner.W/2)
					})
					badge.Children(func() {
						ui.Icon(IconSwarm()).Style(style.Width(effortSwarmIconSize), style.Height(effortSwarmIconSize), style.TextColor(effortOnDark))
					})
					ui.Text(locale.T("cmpSwarm")).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.Text))
				} else {
					badgeStyle = style.Of(badgeStyle, style.Background(style.Palette.Text.Alpha(0.08)))
					badge := ui.Box().Key(p.KeyPrefix + "swarm-badge").Style(badgeStyle)
					badge.Children(func() {
						ui.Icon(IconSwarm()).Style(style.Width(effortSwarmIconSize), style.Height(effortSwarmIconSize), style.TextColor(style.Palette.Text.Alpha(0.55)))
					})
					ui.Text(locale.T("cmpSwarm")).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
				}
			})
	})
}

func renderToolbarPairFavButton(p EffortSliderCardProps) {
	fav := p.PairFav
	if fav == nil {
		return
	}
	canToggle := !p.Disabled && fav.OnToggle != nil
	icon := IconStar()
	label := locale.T("cmpPairSave")
	tip := locale.T("cmpPairSave")
	iconColor := style.Palette.TextMuted
	bg := style.Palette.Text.Alpha(0.05)
	hoverBg := style.Palette.Text.Alpha(0.10)
	borderColor := style.Palette.Text.Alpha(0.06)
	if fav.Matched {
		icon = IconStarFilled()
		label = locale.T("cmpPairSaved")
		tip = locale.T("cmpPairUnpair")
		iconColor = effortBoltYellow
		bg = effortBoltYellow.Alpha(0.14)
		hoverBg = effortBoltYellow.Alpha(0.22)
		borderColor = effortBoltYellow.Alpha(0.28)
	}

	st := style.Of(
		style.Width(effortToolbarBtnSize),
		style.Height(effortToolbarBtnSize),
		style.Radius(RadiusMD),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(borderColor),
	)
	if canToggle {
		st = style.Of(st, motionPressScale(false),
			style.Hover(style.Background(hoverBg)),
			style.Pressed(style.Scale(0.975)))
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "effort-pair-fav-btn").
		Label(label).
		Value(map[bool]string{true: locale.T("cmpModelPinned"), false: locale.T("cmpModelUnpinned")}[fav.Matched]).
		Tooltip(effortLockedTip(p, tip)).
		Disabled(p.Disabled || fav.OnToggle == nil).
		Checked(fav.Matched).
		Style(st)

	if canToggle {
		btn.OnClick(fav.OnToggle)
	}
	btn.Children(func() {
		ui.Icon(icon).Style(style.Width(effortToolbarIconSize), style.Height(effortToolbarIconSize), style.TextColor(iconColor))
	})
}

func renderToolbarFastModeButton(p EffortSliderCardProps) {
	state := locale.T("cmpEffortOff")
	if p.FastMode {
		state = locale.T("cmpStateOn")
	}
	bg := style.Palette.Text.Alpha(0.05)
	borderColor := style.Palette.Text.Alpha(0.06)
	if p.FastMode {
		bg = effortBoltYellow.Alpha(0.18)
		borderColor = effortBoltYellow.Alpha(0.32)
	}
	st := style.Of(
		style.Width(effortToolbarBtnSize),
		style.Height(effortToolbarBtnSize),
		style.Radius(RadiusMD),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(bg),
		style.BorderWidth(1),
		style.BorderColor(borderColor),
	)
	if !p.FastMode && !p.Disabled {
		st = style.Of(st, style.Hover(style.Background(style.Palette.Text.Alpha(0.10))))
	}
	if !p.Disabled {
		st = style.Of(st, style.Pose(style.Transform{Scale: 1}))
		st = style.Of(st, style.Pressed(style.Scale(0.975)))
		st = style.Of(st, motionTransition(ui.Transition{Animation: springSnappy, Colors: true, Pose: true}, style.Attr{}, style.Attr{}))
	} else {
		st = style.Of(st, motionFeedback())
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "fast-mode-btn").
		Label(locale.T("cmpFastMode")).
		Value(state).
		Tooltip(effortLockedTip(p, locale.T("cmpFastMode"))).
		Disabled(p.Disabled).
		Checked(p.FastMode).
		Style(st)

	if p.OnToggleFast != nil && !p.Disabled {
		btn.OnClick(p.OnToggleFast)
	}
	btn.Children(func() {
		iconOn := float32(0)
		icon := IconByName("zap")
		if p.FastMode {
			iconOn = 1
			icon = iconFastBoltFilled
		}
		ui.Icon(icon).Style(style.Width(effortToolbarIconSize), style.Height(effortToolbarIconSize), style.TextColor(func() style.Color { return ThemeSecondaryText().Mix(effortBoltYellow, iconOn) }))
	})
}

func renderToolbarResetButton(p EffortSliderCardProps) {
	st := style.Of(
		style.Width(effortToolbarBtnSize),
		style.Height(effortToolbarBtnSize),
		style.Radius(RadiusMD),
		style.Align(style.Center),
		style.Justify(style.Center),
		style.Background(style.Palette.Text.Alpha(0.05)),
		style.BorderWidth(1),
		style.BorderColor(style.Palette.Text.Alpha(0.06)),
	)
	if !p.Disabled {
		st = style.Of(st, motionPressScale(false),
			style.Hover(style.Background(style.Palette.Text.Alpha(0.10))),
			style.Pressed(style.Scale(0.975)))
	}
	btn := ui.ButtonBase().Key(p.KeyPrefix + "effort-reset-btn").
		Label(locale.T("cmpEffortResetLabel")).
		Tooltip(effortLockedTip(p, locale.T("cmpEffortReset"))).
		Disabled(p.Disabled).
		Style(st)

	if p.OnReset != nil && !p.Disabled {
		btn.OnClick(p.OnReset)
	}
	btn.Children(func() {
		ui.Icon(iconRotateCcw).
			Style(style.Width(effortToolbarIconSize), style.Height(effortToolbarIconSize), style.TextColor(style.Palette.Text.Alpha(0.70)))
	})
}

func renderEffortRosterSlots(p EffortSliderCardProps) {
	ui.Column().Key(p.KeyPrefix+"roster-card").
		Style(style.Radius(RadiusLG), style.Background(style.Palette.Text.Alpha(0.035)), style.BorderWidth(1), style.BorderColor(style.Palette.Text.Alpha(0.08)), style.Overflow(style.Clip), style.AlignSelf(style.Stretch)).
		Children(func() {
			for i, slot := range p.Roster {
				if i > 0 {
					ui.Box().Key(p.KeyPrefix+"roster-div-"+strconv.Itoa(i)).
						Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.065)), style.Width(style.Fill))
				}
				renderEffortRosterSlot(p, i, slot)
			}
		})
}

func renderEffortRosterSlot(p EffortSliderCardProps, index int, slot EffortRosterSlot) {
	rowKey := strings.TrimSpace(slot.Key)
	if rowKey == "" {
		rowKey = strconv.Itoa(index)
	}

	rowStyle := style.Of(
		style.MinHeight(effortRosterRowMinH),
		style.Padding(Space2, Space2, Space2, Space3),
		style.Align(style.Center),
		style.Gap(Space2),
		style.AlignSelf(style.Stretch),
	)
	if slot.Active {
		rowStyle = style.Of(rowStyle, style.Background(style.Palette.Accent.Alpha(0.11)))
	}
	row := ui.Row().Key(p.KeyPrefix + "roster-row-" + rowKey).Style(rowStyle)
	if slot.Active {
		row.Draw(func(painter *ui.Painter, r ui.Rect) {
			if r.H <= effortRosterBarInsetY*2 {
				return
			}
			painter.Fill(ui.Rect{
				X: r.X,
				Y: r.Y + effortRosterBarInsetY,
				W: effortRosterBarW,
				H: r.H - effortRosterBarInsetY*2,
			}, ThemeAccent(), effortRosterBarRadius)
		})
	}

	row.Children(func() {
		// 主体按钮与并发上限胶囊、行尾档位箭头按钮保持兄弟关系，禁止嵌套 ButtonBase。
		mainLabel := slot.ModelTitle
		var onMainClick func()
		var mainTip string
		if slot.Active {
			if slot.OnOpenList != nil {
				mainLabel = locale.T("cmpSelectOtherModel")
				if slot.Disabled {
					mainTip = strings.TrimSpace(slot.LockedTip)
					if mainTip == "" {
						mainTip = effortLockedTip(p, locale.T("cmpSelectModel"))
					}
				} else {
					onMainClick = slot.OnOpenList
					mainTip = locale.T("cmpSelectModel")
				}
			}
		} else {
			if strings.TrimSpace(slot.Role) != "" {
				mainLabel = slot.Role
			}
			if slot.OnSelect != nil {
				onMainClick = slot.OnSelect
			}
		}
		canClickMain := onMainClick != nil
		mainStyle := style.Of(
			style.Padding(Space0, Space1),
			style.Radius(RadiusSM),
			style.Grow(1),
			style.MinWidth(0),
			style.Justify(style.Start),
		)
		if canClickMain {
			mainStyle = style.Of(mainStyle, motionPressScale(false),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.05))),
				style.Pressed(style.Scale(0.975)))
		}
		mainBtn := ui.ButtonBase().Key(p.KeyPrefix + "roster-main-" + rowKey).
			Label(mainLabel).
			Tooltip(mainTip).
			Disabled(!canClickMain).
			Style(mainStyle)

		if canClickMain {
			mainBtn.OnClick(onMainClick)
		}

		mainBtn.Children(func() {
			ui.Row().Key(p.KeyPrefix+"roster-main-row-"+rowKey).
				Style(style.Align(style.Center), style.Gap(Space2), style.MinWidth(0)).
				Children(func() {
					if strings.TrimSpace(slot.Role) != "" {
						badgeBg := style.Palette.Text.Alpha(0.06)
						badgeFg := func() style.Color {
							if slot.Active {
								return ThemeAccent().Mix(effortOnDark, 0.22)
							}
							return style.Palette.TextMuted
						}
						badgeWeight := 500
						if slot.Active {
							badgeBg = style.Palette.Accent.Alpha(0.22)
							badgeWeight = 600
						}
						ui.Box().Key(p.KeyPrefix+"roster-role-"+rowKey).
							Style(style.Padding(Space0, Space2), style.Radius(RadiusXS), style.Background(badgeBg), style.NoShrink(true)).
							Children(func() {
								ui.Text(slot.Role).
									Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(badgeWeight)), style.SingleLine(true), style.TextColor(badgeFg))
							})
					}

					hasBrand := strings.TrimSpace(slot.BrandID) != "" || strings.TrimSpace(slot.ProviderID) != ""
					if strings.TrimSpace(slot.Placeholder) == "" && hasBrand {
						iconStyle := style.NoShrink(true)
						if !slot.Active {
							iconStyle = style.Of(iconStyle, style.Opacity(0.80))
						}
						ui.Box().Key(p.KeyPrefix + "roster-icon-" + rowKey).Style(iconStyle).Children(func() {
							renderEffortBrandIconSize(slot.BrandID, slot.ProviderID, 14)
						})
					}

					switch {
					case strings.TrimSpace(slot.Placeholder) != "":
						ui.Text(slot.Placeholder).
							Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(style.Palette.TextMuted))

					case slot.Active:
						renderEffortTitleWithStyle(p, slot.ModelTitle, uiFontBind(TypeProse), 600)
					default:
						title := strings.TrimSpace(slot.ModelTitle)
						if title == "" {
							title = locale.T("cmpEffortStandard")
						}
						ui.Text(title).
							Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(500), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.TextColor(style.Palette.Text.Alpha(0.76)))
					}
				})
		})

		if slot.Accessory != nil {
			slot.Accessory()
		}

		if strings.TrimSpace(slot.EffortLabel) != "" || slot.OnOpenList != nil {
			canOpen := slot.OnOpenList != nil && !slot.Disabled
			trailLabel := locale.T("cmpOpenModelList")
			if strings.TrimSpace(slot.Role) != "" {
				trailLabel = locale.T("cmpSelectRoleModel", "role", slot.Role)
			} else if strings.TrimSpace(slot.EffortLabel) != "" {
				trailLabel = slot.EffortLabel
			}
			var trailTip string
			if slot.OnOpenList != nil {
				if slot.Disabled {
					trailTip = strings.TrimSpace(slot.LockedTip)
					if trailTip == "" {
						trailTip = effortLockedTip(p, locale.T("cmpSelectModel"))
					}
				} else {
					trailTip = locale.T("cmpSelectModel")
				}
			}
			trailStyle := style.Of(
				style.Padding(Space0, Space1),
				style.Radius(RadiusSM),
				style.NoShrink(true),
				style.Align(style.Center),
				style.Justify(style.Center),
			)
			if canOpen {
				trailStyle = style.Of(trailStyle, motionPressScale(false),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.06))),
					style.Pressed(style.Scale(0.975)))
			}
			trailBtn := ui.ButtonBase().Key(p.KeyPrefix + "roster-trail-" + rowKey).
				Label(trailLabel).
				Tooltip(trailTip).
				Disabled(!canOpen).
				Style(trailStyle)

			if canOpen {
				trailBtn.OnClick(slot.OnOpenList)
			}
			trailBtn.Children(func() {
				ui.Row().Key(p.KeyPrefix+"roster-trail-row-"+rowKey).
					Style(style.Align(style.Center), style.Gap(Space1)).
					Children(func() {
						if strings.TrimSpace(slot.EffortLabel) != "" {
							effColor := style.Palette.TextMuted
							effWeight := 500
							if slot.Active {
								effColor = style.Palette.Text.Alpha(0.90)
								effWeight = 600
							}
							ui.Text(slot.EffortLabel).
								Style(style.FontSize(uiFontBind(TypeCaption)), style.FontWeight(style.Weight(effWeight)), style.SingleLine(true), style.TextColor(effColor))
						}
						if slot.OnOpenList != nil {
							ui.Icon(IconChevronRight()).
								Style(style.Width(effortCardMiniIconSize), style.Height(effortCardMiniIconSize), style.TextColor(style.Palette.TextMuted))
						}
					})
			})
		}
	})
}
