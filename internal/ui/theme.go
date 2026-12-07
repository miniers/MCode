package mcodeui

import (
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"mcode/internal/config"
)

// 基础颜色令牌 (Hex / RGBA)
var (
	// 主文本色 (85% labelColor)
	ColorTextPrimaryLight = s.RGBA(0, 0, 0, 0.85)       // 近似 #000000
	ColorTextPrimaryDark  = s.RGBA(255, 255, 255, 0.85) // 近似 #FFFFFF

	// 次要文本色 (60% secondaryText)
	ColorTextSecondaryLight = s.RGBA(0, 0, 0, 0.60)       // 近似 #4D4D4D
	ColorTextSecondaryDark  = s.RGBA(255, 255, 255, 0.60) // 近似 #B3B3B3

	// 三级文本色 (58% 浅色 / 38% 深色)：读数、次要辅助信息
	ColorTextTertiaryLight = s.RGBA(0, 0, 0, 0.58)
	ColorTextTertiaryDark  = s.RGBA(255, 255, 255, 0.38)

	// 强调色 (accent)
	ColorAccentLight = s.Hex("#0062CC") // 系统强调色 (浅色默认，WCAG AA >= 4.5:1)
	ColorAccentDark  = s.Hex("#0A84FF") // 系统强调色 (深色默认)

	// 状态语义色
	ColorDangerLight  = s.Hex("#C82333") // 危险/失败/删除 (浅色，WCAG AA >= 4.5:1)
	ColorDangerDark   = s.Hex("#FF453A") // 危险/失败/删除 (深色)
	ColorWarningLight = s.Hex("#A85500") // 警告/审批等待 (#A85500，WCAG AA >= 4.5:1)
	ColorWarningDark  = s.Hex("#FF9F0A") // 警告/审批等待 (#FF9F0A)
	ColorSuccessLight = s.Hex("#167936") // 成功/已完成归档 (浅色，WCAG AA >= 4.5:1)
	ColorSuccessDark  = s.Hex("#30D158") // 成功/已完成归档 (深色)
	ColorCautionLight = s.Hex("#8A6700") // 配额黄色档 (配额使用过半, 浅色，WCAG AA >= 4.5:1)
	ColorCautionDark  = s.Hex("#E8C15A") // 配额黄色档 (配额使用过半, 深色)
	ColorPlanLight    = s.Hex("#8A2BB8") // Plan 模式高亮 (系统紫，浅色，WCAG AA >= 4.5:1)
	ColorPlanDark     = s.Hex("#BF5AF2") // Plan 模式高亮 (系统紫，深色)

	// 交互叠加态 (8% hover, 12% selected)
	ColorHoverLight = s.RGBA(0, 0, 0, 0.08)
	ColorHoverDark  = s.RGBA(255, 255, 255, 0.08)
	// 深色面板里与选中态并存的列表行悬停底色
	ColorHoverSubtleDark = s.RGBA(255, 255, 255, 0.04)
	ColorSelectedLight   = s.RGBA(0, 0, 0, 0.12)
	ColorSelectedDark    = s.RGBA(255, 255, 255, 0.12)

	// 分隔线与边框 (Divider 22%, Border 14%)
	ColorDividerLight = s.RGBA(0, 0, 0, 0.22)
	ColorDividerDark  = s.RGBA(255, 255, 255, 0.22)
	ColorBorderLight  = s.RGBA(0, 0, 0, 0.14)
	ColorBorderDark   = s.RGBA(255, 255, 255, 0.14)
)

// 字号与字重常量
const (
	FontSizeTitle3       float32 = 15.0 // 大标题 / 面板标题
	FontSizeCallout      float32 = 12.0 // 胶囊图标字体
	FontSizeSubheadline  float32 = 11.0 // 行内小图标字体
	FontSizeCapsuleText  float32 = 12.5 // 胶囊文字按钮
	FontSizeThreadTitle  float32 = 13.0 // 活跃会话行标题
	FontSizeDormantTitle float32 = 12.0 // Dormant 会话行标题
	FontSizeProjectName  float32 = 11.0 // 项目名称 / 分支副标
	FontSizeRelativeTime float32 = 11.0 // 相对时间标签
)

// 尺寸与间距常量
const (
	// 窗口尺寸
	WindowDefaultWidth  = 1320
	WindowDefaultHeight = 860
	// WindowMinWidth 固定窗口最小宽度，避免随侧边栏默认宽度变化。
	WindowMinWidth  = 948
	WindowMinHeight = 560

	// 侧边栏布局
	SidebarDefaultWidth      = 288
	SidebarMinWidth          = 240
	SidebarMaxWidth          = 420
	SidebarCollapseThreshold = 110

	// 间距与尺寸
	ChromeHorizontalPadding  = 14
	ChromeTopPadding         = 12
	CapsuleContentHeight     = 28
	CapsuleVerticalPadding   = 2
	CapsuleHorizontalPadding = 12
	CapsuleInnerPadding      = 3 // 胶囊左右内边距，对齐 Chrome.iconCapsuleInnerPadding
	CapsuleHeight            = 32
	ContentBreathBelowChrome = 28
	RowHorizontalPadding     = 8
	ListInset                = 10
	GroupGap                 = 10
	FolderIndent             = 12
	DormantGap               = 4

	// 行高
	HeightProjectRow        = 32
	HeightProjectRowCompact = 26
	HeightThreadRow         = 28
	HeightThreadRowCompact  = 24
	HeightDormantRow        = 24
	HeightDormantRowCompact = 20
	HeightBottomBar         = 28
	TrafficLightTopOffset   = 30 // 14 + 16 pt 占位高度

	// 圆角
	SheetCornerRadius = 16
	CardCornerRadius  = 16
	RowCornerRadius   = 7  // 行高亮背景圆角
	CapsuleRadius     = 14 // 胶囊标准圆角 (28/2)
	DividerWidth      = 1  // 分隔线宽度
)

// 表面颜色令牌。
var (
	ColorSurfaceCanvasLight  = s.Hex("#F5F5F3")
	ColorSurfaceCanvasDark   = s.Hex("#141414")
	ColorSurfaceMainLight    = s.Hex("#FAFAF9")
	ColorSurfaceMainDark     = s.Hex("#1C1C1C")
	ColorSurfaceCardLight    = s.Hex("#FFFFFF")
	ColorSurfaceCardDark     = s.Hex("#1F1F1F")
	ColorSurfaceRaisedLight  = s.Hex("#FFFFFF")
	ColorSurfaceRaisedDark   = s.Hex("#242424")
	ColorSurfacePopoverLight = s.Hex("#FFFFFF")
	ColorSurfacePopoverDark  = s.Hex("#2B2B2B")
)

// 力度滑块的模型品牌色：档位标题、滑轨填充与融合色的取色表。
// 这些颜色固定画在模型选择浮层的深色面板上（见 visual_style_guard_test.go 的 fixedDarkSurfaceFiles），
// 是 Provider 品牌色，不随主题变化；数值与原实现逐一对齐。
var (
	effortBoltYellow = s.Hex("#FFD60A") // 快速模式系统黄
	effortFastTitle  = s.Hex("#FFD65C") // 快速模式标题金
	effortFastFill   = s.Hex("#EDA821") // 快速模式填充金

	// Gemini 扫色：蓝 → 紫 → 珊瑚。
	effortGeminiColors = []s.Color{s.Hex("#4285F5"), s.Hex("#9C73CC"), s.Hex("#D96670")}

	effortClaudeTitle   = s.Hex("#ED9470")
	effortClaudeFill    = s.Hex("#CC6B47")
	effortDeepseekTitle = s.Hex("#7D94FF")
	effortDeepseekFill  = s.Hex("#3D5CFA")
	effortMetaTitle     = s.Hex("#4FA3FF")
	effortMetaFill      = s.Hex("#0063E0")
	effortMetaFillLight = s.Hex("#0082FA")
	effortMetaFillDeep  = s.Hex("#0073ED")
	effortGeminiFill    = s.Hex("#8F73CC")
	effortSilverTitle   = s.Hex("#EBEBF0")
	effortSilverFill    = s.Hex("#E0E0E8")
	effortSilverPair    = s.Hex("#CCCCCC")
	effortSilverPairHi  = s.Hex("#F2F2F2")
	effortPurpleTitle   = s.Hex("#BD8CFF")
	effortPurpleFill    = s.Hex("#8C57F7")
)

// 看图遮罩固定为深色，不随主题变化；下列具名颜色是浮层专用色：
// 全窗口遮罩、遮罩上的白字（主/次/弱）与半透明白色按钮底。
var (
	imagePreviewScrimColor     = s.RGBA(0, 0, 0, 0.78)
	imagePreviewMutedTextColor = s.RGBA(255, 255, 255, 0.72)
	imagePreviewWeakTextColor  = s.RGBA(255, 255, 255, 0.8)
	imagePreviewTextColor      = s.RGB(255, 255, 255)
	imagePreviewNavBgColor     = s.RGBA(255, 255, 255, 0.16)
	imagePreviewNavHoverBg     = s.RGBA(255, 255, 255, 0.28)
	imagePreviewBtnBgColor     = s.RGBA(255, 255, 255, 0.12)
	imagePreviewBtnHoverBg     = s.RGBA(255, 255, 255, 0.22)
)

// Swarm 档位色：与主题无关的固定档位强调色。
var (
	// swarmTierTealColor 是 read 档位的蓝绿色 (48, 176, 199)。
	swarmTierTealColor = s.RGBA(48, 176, 199, 1.0)
	// swarmTierPurpleColor 是 deep 档位的紫色 (175, 82, 222)。
	swarmTierPurpleColor = s.RGBA(175, 82, 222, 1.0)
)

// identityPalette 是人设色：Swarm 名册（小写名字）与外部代理各一色。
// 名册色由 ThemeIdentity 取用，浮卡外发光与头像、名字因此始终同色。
var identityPalette = map[string]s.Color{
	"aria": s.Hex("#3B82F6"), "bram": s.Hex("#E05A47"),
	"cora": s.Hex("#10B981"), "dean": s.Hex("#8B5CF6"),
	"eva": s.Hex("#F59E0B"), "finn": s.Hex("#06B6D4"),
	"gwen": s.Hex("#EC4899"), "hugo": s.Hex("#6366F1"),
	"iris": s.Hex("#14B8A6"), "jude": s.Hex("#F97316"),
	"kai": s.Hex("#0EA5E9"), "leo": s.Hex("#22C55E"),
	"milo": s.Hex("#A855F7"), "nora": s.Hex("#E11D48"),
	"owen": s.Hex("#D97706"), "pia": s.Hex("#2563EB"),
	"quinn": s.Hex("#059669"), "remy": s.Hex("#7C3AED"),
	"sora": s.Hex("#0891B2"), "theo": s.Hex("#DB2777"),
	"uma": s.Hex("#CA8A04"), "vera": s.Hex("#4F46E5"),
	"wynn": s.Hex("#0D9488"), "yuki": s.Hex("#EA580C"),
	"zoe":    s.Hex("#9333EA"),
	"claude": s.Hex("#D97757"), "codex": s.Hex("#10A37F"),
	"gemini": s.Hex("#4285F4"), "deepseek": s.Hex("#4D6BFE"),
	"meta": s.Hex("#0082FB"),
}

func ThemeIdentity(key string) s.Color {
	if color, ok := identityPalette[strings.ToLower(key)]; ok {
		return color
	}
	return ColorTextSecondaryLight
}

type themePalette struct {
	Canvas, Main, Card, Raised, Popover, Text, TextSecondary, TextTertiary, Accent, Danger, Warning, Success, Caution, Plan, Border, Divider s.Color
	CodeText, CodeBackground                                                                                                                 s.Color
	CodeHeading, CodeMuted, CodeLink, CodeStrong                                                                                             s.Color
	QuoteText, QuoteBar                                                                                                                      s.Color
	TableHeader                                                                                                                              s.Color
	// ComposerBackground 是输入卡片底色；未设置时为 Card。
	ComposerBackground s.Color
	// UserMessageBackground 是用户消息气泡底色；未设置时为 Card。
	UserMessageBackground s.Color
	AccentSystem          bool
}

func paletteFields(p *themePalette) map[string]*s.Color {
	return map[string]*s.Color{
		"canvas": &p.Canvas, "main": &p.Main, "card": &p.Card, "raised": &p.Raised, "popover": &p.Popover,
		"text": &p.Text, "text_secondary": &p.TextSecondary, "text_tertiary": &p.TextTertiary,
		"code_text": &p.CodeText, "code_background": &p.CodeBackground, "code_heading": &p.CodeHeading,
		"code_muted": &p.CodeMuted, "code_link": &p.CodeLink, "code_strong": &p.CodeStrong,
		"quote_text": &p.QuoteText, "quote_bar": &p.QuoteBar, "composer_background": &p.ComposerBackground,
		"user_message_background": &p.UserMessageBackground, "table_header": &p.TableHeader,
		"accent": &p.Accent, "danger": &p.Danger, "warning": &p.Warning, "success": &p.Success,
		"caution": &p.Caution, "plan": &p.Plan, "border": &p.Border, "divider": &p.Divider,
	}
}

func paletteFromColors(colors map[string]string) themePalette {
	var p themePalette
	// 循环内 p 的地址不变，预先构造字段映射表避免每个 key 重复分配 map。
	fields := paletteFields(&p)
	for key, value := range colors {
		if key == "accent" && value == config.ThemeAccentSystem {
			p.AccentSystem = true
			continue
		}
		if field := fields[key]; field != nil {
			if color, ok := parseThemeColor(value); ok {
				*field = color
			}
		}
	}
	return p
}

func derivePalette(p *themePalette) {
	if p.CodeText == (s.Color{}) {
		p.CodeText = p.Text
	}
	if p.CodeBackground == (s.Color{}) {
		p.CodeBackground = p.Text.Alpha(0.07)
	}
	if p.CodeHeading == (s.Color{}) {
		p.CodeHeading = p.Text
	}
	if p.CodeMuted == (s.Color{}) {
		p.CodeMuted = p.TextSecondary
	}
	if p.CodeLink == (s.Color{}) && !p.AccentSystem {
		p.CodeLink = p.Accent
	}
	if p.CodeStrong == (s.Color{}) {
		p.CodeStrong = p.Text
	}
	if p.QuoteText == (s.Color{}) {
		p.QuoteText = p.TextSecondary
	}
	if p.QuoteBar == (s.Color{}) {
		p.QuoteBar = p.Border
	}
	if p.ComposerBackground == (s.Color{}) {
		p.ComposerBackground = p.Card
	}
	if p.UserMessageBackground == (s.Color{}) {
		p.UserMessageBackground = p.Card
	}
	if p.TableHeader == (s.Color{}) {
		p.TableHeader = p.Text.Alpha(0.04)
	}
}

type resolvedTheme struct {
	light, dark           themePalette
	fixed                 *themePalette
	fixedDark             bool
	lightFonts, darkFonts themeFonts
	fixedFonts            *themeFonts
}

// 发布后不再修改调色板或字号，渲染与配置回调可并发读取。
var (
	defaultResolvedTheme = resolveTheme(config.AppearanceConfig{})
	// activeThemeSig 在 UI 线程通知主题变化。
	activeThemeSig = ui.NewSignal(defaultResolvedTheme)
	// activeThemeNow 保存最新主题，窗口尚未挂载时也可读取。
	activeThemeNow atomic.Pointer[resolvedTheme]
	// themeHost 是最近一个窗口的上下文，供窗口外读取系统偏好与 Tester 投递主题。
	themeHost atomic.Pointer[ui.Context]
)
var themeDark atomic.Bool

// activeTheme 在 Style 函数、Effect、Watch 里读取并被追踪，切换主题会触发更新；
// 视图体里不要直接读，Draw 回调和后台线程用 activeThemePeek。
func activeTheme() *resolvedTheme {
	activeThemeSig.Get()
	return activeThemePeek()
}

// shortcut: 主题切换时整窗重建，会丢失滚动位置等瞬时状态；把视图里的静态主题读取迁到 style.Dynamic 后去掉
func themedRoot(render func()) {
	c := ui.Current()
	type rootThemeKey struct {
		theme *resolvedTheme
		dark  bool
	}
	// 静态主题色在构建时取值，跟随系统时窗口明暗变化也要重建。
	ui.DynamicOn(func() rootThemeKey {
		key := rootThemeKey{theme: activeTheme()}
		if key.theme.fixed == nil {
			t := c.Theme()
			key.dark = t != nil && t.Dark
		}
		return key
	}, func(rootThemeKey) { render() })
}

// activeThemePeek 读取当前主题但不追踪，任何线程都可调用。
func activeThemePeek() *resolvedTheme { return activeThemeNow.Load() }

func init() { activeThemeNow.Store(defaultResolvedTheme) }

func builtinThemeOrder() []string {
	return []string{config.ThemeLight, config.ThemeDark, config.ThemeColorfulLight, config.ThemeColorfulDark}
}

func parseThemeColor(value string) (s.Color, bool) {
	if (len(value) != 7 && len(value) != 9) || value[0] != '#' {
		return s.Color{}, false
	}
	c, err := s.ParseHex(value)
	if err != nil {
		return s.Color{}, false
	}
	return c, true
}

func resolvePalette(cfg config.AppearanceConfig, id string) themePalette {
	def, _ := cfg.ThemeByID(id)
	base := def.Base
	if !config.IsBuiltinTheme(base) {
		base = config.ThemeDark
	}
	paletteID := base
	if config.IsBuiltinTheme(id) {
		paletteID = id
	}
	colors, _ := config.BuiltinThemeColors(paletteID)
	p := paletteFromColors(colors)
	// 循环内 p 的地址不变，预先构造字段映射表避免每个 key 重复分配 map。
	fields := paletteFields(&p)
	for key, value := range def.Colors {
		if key == "accent" && value == config.ThemeAccentSystem {
			p.AccentSystem = true
			continue
		}
		if field := fields[key]; field != nil {
			if color, ok := parseThemeColor(value); ok {
				*field = color
			}
		}
	}
	derivePalette(&p)
	return p
}

func publishActiveAppearance() {
	appReduceMotion.Set(reduceMotionPeek())
	activeThemeSig.Set(activeThemePeek())
}

// setActiveTheme 应用配置中的主题与动效设置。
func setActiveTheme(cfg config.AppearanceConfig) {
	setActiveThemeWithMotion(cfg, true, nil)
}

func resolveTheme(cfg config.AppearanceConfig) *resolvedTheme {
	next := &resolvedTheme{
		light: resolvePalette(cfg, config.ThemeLight), dark: resolvePalette(cfg, config.ThemeDark),
		lightFonts: resolveThemeFonts(cfg, config.ThemeLight), darkFonts: resolveThemeFonts(cfg, config.ThemeDark),
	}
	if cfg.Theme != config.ThemeSystem && cfg.Theme != "" {
		if def, ok := cfg.ThemeByID(cfg.Theme); ok {
			palette, fonts := resolvePalette(cfg, cfg.Theme), resolveThemeFonts(cfg, cfg.Theme)
			base := def.Base
			if !config.IsBuiltinTheme(base) {
				base = config.ThemeDark
			}
			next.fixed, next.fixedFonts = &palette, &fonts
			next.fixedDark = base != config.ThemeLight && base != config.ThemeColorfulLight
		}
	}
	return next
}

// setActiveThemeWithMotion 可在任何线程调用：原子镜像立即更新，信号在主线程发布。
func setActiveThemeWithMotion(cfg config.AppearanceConfig, syncMotion bool, c *ui.Context) {
	next := resolveTheme(cfg)
	if cur := activeThemeNow.Load(); cur != nil && reflect.DeepEqual(*cur, *next) {
		next = cur
	} else {
		activeThemeNow.Store(next)
	}
	if syncMotion {
		appReduceMotionNow.Store(cfg.ReduceMotion)
	}
	if mygo.App != nil && mygo.App.IsReady() {
		// 窗口关闭后，它的 Post 会丢弃回调。主题发布由应用的主线程队列处理。
		mygo.App.WhenReady(publishActiveAppearance)
	} else {
		if c == nil {
			c = themeHost.Load()
		}
		if c != nil {
			c.Post(publishActiveAppearance)
		}
	}
	syncOpenArtifactThemeFromResolved(next)
}

var openArtifactThemeSync struct {
	mu        sync.Mutex
	client    OpenArtifactClient
	sysAccent s.Color
	hasSys    bool
	sent      bool
	lastDark  bool
	lastHex   string
}

func resetOpenArtifactThemeSyncForTest() {
	openArtifactThemeSync.mu.Lock()
	openArtifactThemeSync.client = nil
	openArtifactThemeSync.sysAccent = s.Color{}
	openArtifactThemeSync.hasSys = false
	openArtifactThemeSync.sent = false
	openArtifactThemeSync.lastDark = false
	openArtifactThemeSync.lastHex = ""
	openArtifactThemeSync.mu.Unlock()
}

func openArtifactAccentHex(color s.Color) string {
	if color.A == 0 {
		return ""
	}
	return fmt.Sprintf("#%02x%02x%02x", color.R, color.G, color.B)
}

func registerOpenArtifactThemeClient(client OpenArtifactClient) {
	c := themeHost.Load()
	openArtifactThemeSync.mu.Lock()
	if !sameOpenArtifactClient(openArtifactThemeSync.client, client) {
		openArtifactThemeSync.client = client
		openArtifactThemeSync.sent = false
	}
	openArtifactThemeSync.mu.Unlock()
	if c != nil && c.Theme() != nil {
		syncOpenArtifactThemeFromContext(c, c.Theme().Dark)
		return
	}
	syncOpenArtifactThemeFromResolved(activeThemePeek())
}

func syncOpenArtifactThemeValues(dark bool, accentHex string) {
	openArtifactThemeSync.mu.Lock()
	client := openArtifactThemeSync.client
	if client == nil || (openArtifactThemeSync.sent && openArtifactThemeSync.lastDark == dark && openArtifactThemeSync.lastHex == accentHex) {
		openArtifactThemeSync.mu.Unlock()
		return
	}
	openArtifactThemeSync.sent = true
	openArtifactThemeSync.lastDark = dark
	openArtifactThemeSync.lastHex = accentHex
	openArtifactThemeSync.mu.Unlock()
	client.SetOpenArtifactTheme(dark, accentHex)
}

func syncOpenArtifactThemeFromResolved(theme *resolvedTheme) {
	if theme == nil {
		return
	}
	dark := themeDark.Load()
	var p themePalette
	if theme.fixed != nil {
		dark = theme.fixedDark
		p = *theme.fixed
	} else if dark {
		p = theme.dark
	} else {
		p = theme.light
	}
	accent := p.Accent
	if p.AccentSystem {
		openArtifactThemeSync.mu.Lock()
		if openArtifactThemeSync.hasSys && openArtifactThemeSync.sysAccent.A != 0 {
			accent = openArtifactThemeSync.sysAccent
		}
		openArtifactThemeSync.mu.Unlock()
	}
	syncOpenArtifactThemeValues(dark, openArtifactAccentHex(accent))
}

func syncOpenArtifactThemeFromContext(c *ui.Context, baseDark bool) {
	theme := activeThemePeek()
	if theme == nil {
		return
	}
	dark := baseDark
	var p themePalette
	if theme.fixed != nil {
		dark = theme.fixedDark
		p = *theme.fixed
	} else if dark {
		p = theme.dark
	} else {
		p = theme.light
	}
	accent := p.Accent
	if c != nil {
		sysAccent := c.Preferences().Accent
		openArtifactThemeSync.mu.Lock()
		openArtifactThemeSync.sysAccent = sysAccent
		openArtifactThemeSync.hasSys = true
		openArtifactThemeSync.mu.Unlock()
		if p.AccentSystem && sysAccent.A != 0 {
			accent = sysAccent
		}
	}
	syncOpenArtifactThemeValues(dark, openArtifactAccentHex(accent))
}

func paletteOf() themePalette {
	theme := activeTheme()
	if theme.fixed != nil {
		return *theme.fixed
	}
	if isDark() {
		return theme.dark
	}
	return theme.light
}

// 1.0 没有按 key 的颜色动画：切换主题时的颜色过渡由使用方 Style 的 Transition 负责，这里只返回目标色。
// key 保留给现有调用点。
func themeColor(_ any, target s.Color) s.Color { return target }

func ThemeSurfaceCanvas() s.Color {
	return themeColor("app-theme/Canvas", paletteOf().Canvas)
}
func ThemeSurfaceMain() s.Color {
	return themeColor("app-theme/Main", paletteOf().Main)
}
func ThemeSurfaceCard() s.Color {
	return themeColor("app-theme/Card", paletteOf().Card)
}
func ThemeSurfaceRaised() s.Color {
	return themeColor("app-theme/Raised", paletteOf().Raised)
}
func ThemeSurfacePopover() s.Color {
	return themeColor("app-theme/Popover", paletteOf().Popover)
}
func ThemeOverlayHover() s.Color    { return ThemeOverlay(0.05) }
func ThemeOverlaySelected() s.Color { return ThemeOverlay(0.10) }
func ThemeOverlayPressed() s.Color  { return ThemeOverlay(0.14) }
func ThemeAccentHover() s.Color     { return ThemeAccent().Mix(ThemePrimaryText(), 0.10) }
func ThemeAccentPressed() s.Color   { return ThemeAccent().Mix(ThemePrimaryText(), 0.18) }
func ThemeAccentSubtle() s.Color    { return ThemeAccent().Alpha(0.12) }
func ThemeOnAccent() s.Color        { return s.Hex("#FFFFFF") }
func ThemeHairline() s.Color        { return ThemeOverlay(0.10) }

// nativeTheme 保留基础主题的系统偏好，并覆盖应用颜色。
func nativeTheme(base ui.Theme, colors ui.Theme, highContrast bool) ui.Theme {
	accent := colors.Accent
	accent.A = 255
	base.Background, base.Surface = colors.Background, colors.Surface
	base.SurfaceHover, base.SurfacePressed = colors.SurfaceHover, colors.SurfacePressed
	base.Border, base.BorderStrong, base.Text, base.TextMuted = colors.Border, colors.BorderStrong, colors.Text, colors.TextMuted
	base.Accent = accent
	base.AccentHover, base.AccentPressed = accent.Mix(colors.Text, 0.10), accent.Mix(colors.Text, 0.18)
	base.AccentText = colors.AccentText
	base.Danger, base.Warning, base.Success = colors.Danger, colors.Warning, colors.Success
	base.Selection, base.Focus = colors.Selection, colors.Focus
	base.Inverse, base.InverseText = colors.Inverse, colors.InverseText
	base.Scrollbar, base.ScrollbarWidth = colors.Scrollbar, 8
	base.ScrollbarStyle = ui.ScrollbarStyle{
		Thumb:  colors.Scrollbar,
		Hover:  colors.Scrollbar.Alpha(1.5),
		Active: colors.Scrollbar.Alpha(2),
	}
	base.Radius, base.Spacing = RadiusSM, Space1
	if highContrast {
		base.Focus.A = 255
	}
	return base
}

func nativeThemeColors() ui.Theme {
	var sysAccent s.Color
	if c := themeContext(); c != nil {
		sysAccent = c.Preferences().Accent
	}
	return nativeThemeColorsFor(paletteOf(), sysAccent)
}

func nativeThemeColorsFor(p themePalette, sysAccent s.Color) ui.Theme {
	accent := p.Accent
	if p.AccentSystem && sysAccent.A != 0 {
		accent = sysAccent
	}
	return ui.Theme{
		Background: p.Canvas, Surface: p.Card,
		SurfaceHover: s.RGBA(p.Text.R, p.Text.G, p.Text.B, 0.05), SurfacePressed: s.RGBA(p.Text.R, p.Text.G, p.Text.B, 0.14),
		Border: p.Border, BorderStrong: p.Divider, Text: p.Text, TextMuted: p.TextSecondary,
		Accent: accent, AccentText: ThemeOnAccent(),
		Danger: p.Danger, Warning: p.Warning, Success: p.Success,
		Selection: accent.Alpha(0.12), Focus: accent,
		Inverse: p.Popover, InverseText: p.Text,
		Scrollbar: s.RGBA(p.Text.R, p.Text.G, p.Text.B, 0.28),
	}
}

type cachedNativeThemeEntry struct {
	base         ui.Theme
	colors       ui.Theme
	highContrast bool
	theme        *ui.Theme
}

var appThemeCache struct {
	light cachedNativeThemeEntry
	dark  cachedNativeThemeEntry
	fixed cachedNativeThemeEntry
}

func cachedNativeTheme(entry *cachedNativeThemeEntry, base, colors ui.Theme, highContrast bool) *ui.Theme {
	if entry.theme == nil || entry.base != base || entry.colors != colors || entry.highContrast != highContrast {
		theme := nativeTheme(base, colors, highContrast)
		entry.base, entry.colors, entry.highContrast, entry.theme = base, colors, highContrast, &theme
	}
	return entry.theme
}

type appThemeWatchKey struct {
	dark         bool
	highContrast bool
	accent       s.Color
	textScale    float32
	resolved     *resolvedTheme
}

func applyAppTheme() {
	c := ui.Current()
	themeHost.Store(c)
	// 窗口挂载前的外观设置只更新原子镜像。
	c.Post(publishActiveAppearance)
	c.Root().Style(s.FontFeatures("tnum"))
	ui.Watch(reduceMotion, func(on, _ bool) {
		if on {
			c.SetTooltipStyle(s.Of(s.Enter(), s.Exit()))
			return
		}
		c.SetTooltipStyle(s.Attr{})
	})
	ui.Watch(func() appThemeWatchKey {
		t := c.Theme()
		prefs := c.Preferences()
		return appThemeWatchKey{
			dark:         t != nil && t.Dark,
			highContrast: prefs.HighContrast,
			accent:       prefs.Accent,
			textScale:    prefs.TextScale,
			resolved:     activeTheme(),
		}
	}, func(key, _ appThemeWatchKey) {
		if key.resolved == nil {
			return
		}
		baseLight, baseDark := *ui.LightTheme(), *ui.DarkTheme()
		if key.textScale > 0 && key.textScale != 1 {
			baseLight.FontSize *= key.textScale
			baseDark.FontSize *= key.textScale
		}
		if key.resolved.fixed != nil {
			base := baseLight
			if key.resolved.fixedDark {
				base = baseDark
			}
			colors := nativeThemeColorsFor(*key.resolved.fixed, key.accent)
			theme := cachedNativeTheme(&appThemeCache.fixed, base, colors, key.highContrast)
			themeDark.Store(key.resolved.fixedDark)
			syncOpenArtifactThemeFromContext(c, key.resolved.fixedDark)
			c.SetTheme(theme)
			return
		}
		lightColors := nativeThemeColorsFor(key.resolved.light, key.accent)
		darkColors := nativeThemeColorsFor(key.resolved.dark, key.accent)
		lightTheme := cachedNativeTheme(&appThemeCache.light, baseLight, lightColors, key.highContrast)
		darkTheme := cachedNativeTheme(&appThemeCache.dark, baseDark, darkColors, key.highContrast)
		themeDark.Store(key.dark)
		syncOpenArtifactThemeFromContext(c, key.dark)
		// 使用 SetThemes 保持 mygo themeSet=false，系统明暗变化和 Tester.SetDark 才能继续触发切换。
		c.SetThemes(lightTheme, darkTheme)
	})
}

// shortcut: 窗口外取当前上下文靠 recover，若热路径出现窗口外大量调用再改为显式传入上下文
func currentUIContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

func themeContext() *ui.Context {
	if c := currentUIContext(); c != nil {
		return c
	}
	return themeHost.Load()
}

type markdownThemeKey struct {
	theme        *resolvedTheme
	dark         bool
	highContrast bool
	accent       s.Color
	textScale    float32
	reduceMotion bool
}

func markdownThemeKeyFor(c *ui.Context) markdownThemeKey {
	var t *ui.Theme
	var prefs ui.Preferences
	if c != nil {
		t = c.Theme()
		prefs = c.Preferences()
	}
	return markdownThemeKey{
		theme:        activeTheme(),
		dark:         t != nil && t.Dark,
		highContrast: prefs.HighContrast,
		accent:       prefs.Accent,
		textScale:    prefs.TextScale,
		reduceMotion: reduceMotion(),
	}
}

// themedMarkdownBlock 在主题、明暗、字号或减少动效切换时仅重建内部的单个 markdown.View，
// 避免整窗重建并保持外层滚动容器位置。
func themedMarkdownBlock(fn func()) {
	c := ui.Current()
	ui.DynamicOn(func() markdownThemeKey {
		return markdownThemeKeyFor(c)
	}, func(_ markdownThemeKey) {
		ui.Untrack(func() struct{} {
			fn()
			return struct{}{}
		})
	})
}

func watchChatMarkdownTheme(s *chatState) {
	if s == nil {
		return
	}
	c := ui.Current()
	ui.Watch(func() markdownThemeKey {
		return markdownThemeKeyFor(c)
	}, func(_, _ markdownThemeKey) {
		ensureChatMarkdown(s)
	})
}

func watchEditorStateAppearance(st *editor.State, fontSizeFn func() float32) {
	if st == nil || fontSizeFn == nil {
		return
	}
	ui.Watch(fontSizeFn, func(sz, _ float32) {
		if st.Font.Size != sz {
			st.Font.Size = sz
			st.Refresh()
		}
	})
}

func watchDiffStateAppearance(d *editor.DiffState, fontSizeFn func() float32) {
	if d == nil || fontSizeFn == nil {
		return
	}
	ui.Watch(fontSizeFn, func(sz, _ float32) {
		if d.Font.Size != sz {
			d.Font.Size = sz
			d.Refresh()
		}
	})
}

// isDark 辅助判断当前上下文是否处于深色模式。
func isDark() bool {
	c := themeContext()
	if c == nil || c.Theme() == nil {
		return false // 未应用应用主题时跟随 mygo 默认浅色主题
	}
	return c.Theme().Dark
}

// ThemeOverlay 返回指定不透明度的主文本遮罩色 (浅色黑色遮罩，深色白色遮罩)。
func ThemeOverlay(opacity float32) s.Color {
	color := ThemePrimaryText()
	return s.RGBA(color.R, color.G, color.B, opacity)
}

// ThemePrimaryText 返回当前模式的主文本色。
func ThemePrimaryText() s.Color {
	return themeColor("app-theme/Text", paletteOf().Text)
}

// ThemeCodeText 返回 Markdown 行内代码的文字色。
// 不走主题过渡：这两个值被 Markdown 主题缓存（mdOpts.Theme）逐帧比较，
// 过渡中间色会让缓存每帧重建。
func ThemeCodeText() s.Color { return paletteOf().CodeText }

// ThemeCodeBackground 返回 Markdown 行内代码的底色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeCodeBackground() s.Color { return paletteOf().CodeBackground }

// ThemeCodeHeading 返回 Markdown 标题色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeCodeHeading() s.Color { return paletteOf().CodeHeading }

// ThemeCodeMuted 返回 Markdown 次要标记色（列表圆点、序号、引用、语言标签、脚注）。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeCodeMuted() s.Color { return paletteOf().CodeMuted }

// ThemeCodeLink 返回 Markdown 链接色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeCodeLink() s.Color {
	if codeLink := paletteOf().CodeLink; codeLink != (s.Color{}) {
		return codeLink
	}
	return ThemeAccent()
}

// ThemeCodeStrong 返回 Markdown 粗体色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeCodeStrong() s.Color { return paletteOf().CodeStrong }

// ThemeQuoteText 返回 Markdown 引用块的文字色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeQuoteText() s.Color { return paletteOf().QuoteText }

// ThemeQuoteBar 返回 Markdown 引用块左侧竖线色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeQuoteBar() s.Color { return paletteOf().QuoteBar }

// ThemeComposerBackground 返回输入卡片底色。
// 不走主题过渡，原因同 ThemeCodeText：它被输入卡片元素逐帧比较。
func ThemeComposerBackground() s.Color { return paletteOf().ComposerBackground }

// ThemeUserMessageBackground 返回用户消息气泡底色。
// 不走主题过渡，原因同 ThemeCodeText：气泡与渐隐终点逐帧比较该色。
func ThemeUserMessageBackground() s.Color { return paletteOf().UserMessageBackground }

// ThemeTableHeader 返回 Markdown 表格表头底色。
// 不走主题过渡，原因同 ThemeCodeText。
func ThemeTableHeader() s.Color { return paletteOf().TableHeader }

// newCodeEditorTheme 返回代码块的语法高亮配色：以 mygo 的 DefaultTheme 为底，
// 把 mcode 的语义色映射进各类 token，换主题时代码块随之变色。
// mcode 没有独立的语法色槽，token 色一律由语义色派生；取调色板终值而不是
// 过渡中的当前色，保证 Markdown 主题缓存逐帧比较不会因过渡中间值每帧重建。
// 可变色的 token 都落在 text_secondary/success/accent/plan 四个覆盖项上，
// markdownThemeChanged 按同样的源色判断是否重建。
func newCodeEditorTheme() *editor.Theme {
	c := ui.Current()
	ct := editor.DefaultTheme(c.Theme())
	p := paletteOf()
	ct.Background = ThemeCodeBackground()
	ct.Text = ThemeCodeText()
	secondary := p.TextSecondary // 声明、注释、标点等低饱和结构色
	set := func(k editor.TokenKind, color s.Color) {
		style := ct.Tokens[k]
		style.Color = color
		ct.Tokens[k] = style
	}
	// 关键字、运算符与 mcode 的强调色同源，控制流因此与界面主色一致。
	set(editor.TokenKeyword, p.Accent)
	set(editor.TokenOperator, p.Accent)
	// 字符串与正则/标签用成功色，表示“可读的字面量”。
	set(editor.TokenString, p.Success)
	set(editor.TokenEscape, p.Success)
	set(editor.TokenRegexp, p.Success)
	set(editor.TokenTag, p.Success)
	// 类型、函数、常量与数字用 Plan 紫，把它们和关键字区分开。
	set(editor.TokenType, p.Plan)
	set(editor.TokenFunction, p.Plan)
	set(editor.TokenConstant, p.Plan)
	set(editor.TokenNumber, p.Plan)
	// 注释弱化到次要文本色，保持与正文同色系。
	set(editor.TokenComment, p.TextSecondary)
	// 变量、属性与特性名用次要文本色，避免整块代码只剩两三种颜色。
	set(editor.TokenVariable, secondary)
	set(editor.TokenProperty, secondary)
	set(editor.TokenAttribute, secondary)
	set(editor.TokenMeta, secondary)
	set(editor.TokenPunctuation, secondary)
	return ct
}

// ThemeSecondaryText 返回当前模式的次要文本色。
func ThemeSecondaryText() s.Color {
	return themeColor("app-theme/TextSecondary", paletteOf().TextSecondary)
}

// ThemeAccent 返回当前模式的强调色 (#0A84FF 深色 / #0062CC 浅色)。
func ThemeAccent() s.Color {
	c := themeContext()
	p := paletteOf()
	if p.AccentSystem && c != nil {
		if accent := c.Preferences().Accent; accent.A != 0 {
			return themeColor("app-theme/Accent", accent)
		}
	}
	return themeColor("app-theme/Accent", p.Accent)
}

// ThemeDanger 返回当前模式的危险色。
func ThemeDanger() s.Color {
	return themeColor("app-theme/Danger", paletteOf().Danger)
}

// ThemeWarning 返回当前模式的警告/审批等待色 (#A85500 / #FF9F0A)。
func ThemeWarning() s.Color {
	return themeColor("app-theme/Warning", paletteOf().Warning)
}

// ThemeSuccess 返回当前模式的成功/完成色。
func ThemeSuccess() s.Color {
	return themeColor("app-theme/Success", paletteOf().Success)
}

// ThemeCaution 返回当前模式的配额黄色档色 (#8A6700 / #E8C15A)：配额使用过半但尚未进入警告。
func ThemeCaution() s.Color {
	return themeColor("app-theme/Caution", paletteOf().Caution)
}

// ThemeTertiaryText 返回当前模式的三级文本色 (58% 浅色 / 38% 深色)，用于低优先级的辅助读数。
func ThemeTertiaryText() s.Color {
	return themeColor("app-theme/TextTertiary", paletteOf().TextTertiary)
}

// ThemePlan 返回当前模式的 Plan 模式高亮紫色 (#8A2BB8 / #BF5AF2)。
func ThemePlan() s.Color { return themeColor("app-theme/Plan", paletteOf().Plan) }

// ThemeWindowBg 返回当前模式的窗口底色。
func ThemeWindowBg() s.Color {
	return ThemeSurfaceCanvas()
}

// ThemeSidebarBg 返回当前模式的侧边栏底色（不透明实心，不再依赖毛玻璃）。
func ThemeSidebarBg() s.Color {
	return ThemeSurfaceCanvas()
}

// ThemeSurface 返回当前模式的卡片/浮层底色。
func ThemeSurface() s.Color {
	return ThemeSurfaceCard()
}

// ThemeHover 返回当前模式的悬停态叠加色 (8%)。
func ThemeHover() s.Color { return ThemeOverlay(0.08) }

// ThemeSelected 返回当前模式的选中态叠加色 (12%)。
func ThemeSelected() s.Color { return ThemeOverlay(0.12) }

// ThemeDivider 返回当前模式的分隔线颜色 (22%)。
func ThemeDivider() s.Color {
	return themeColor("app-theme/Divider", paletteOf().Divider)
}

// ThemeBorder 返回当前模式的边框颜色 (14%)。
func ThemeBorder() s.Color {
	return themeColor("app-theme/Border", paletteOf().Border)
}

// effortBrandColor 返回推理强度最高档使用的 Provider 品牌色（集中原先散落在
// effort_slider.go 的硬编码映射）：
//   - claude → Anthropic 赤陶 #D97757，codex → OpenAI 绿 #10A37F（沿用既有映射）；
//   - gemini/antigravity/agy → Gemini 蓝 #4285F4（Gemini 扫色首色）；
//   - deepseek → DeepSeek 蓝 #4D6BFE，meta → Meta 蓝 #0082FB；
//   - cursor/opencode/copilot/commandcode/pi/omp/zai 等黑白标识品牌统一白色；
//   - 未知 provider 返回当前主题 accent。
func effortBrandColor(provider string) s.Color {
	switch strings.ToLower(provider) {
	case "claude":
		return s.Hex("#D97757")
	case "codex":
		return s.Hex("#10A37F")
	case "gemini", "antigravity", "agy":
		return s.Hex("#4285F4")
	case "deepseek":
		return s.Hex("#4D6BFE")
	case "meta":
		return s.Hex("#0082FB")
	case "cursor", "opencode", "opencode go", "opencodego", "opencode zen", "zen",
		"copilot", "github", "commandcode", "command code", "cmd",
		"mcode", "pi", "mu", "omp", "zai", "z.ai", "glm", "grok", "devin", "vibe", "cline", "droid":
		return s.RGB(255, 255, 255)
	default:
		return ThemeAccent()
	}
}

// effortFastColor 返回快速模式的金色（与快速模式按钮、标题快速态取同一色）。
func effortFastColor() s.Color {
	return s.Hex("#FACC15")
}

// codeFontFamily 返回配置的代码等宽字体，未配置时回退到系统等宽字体 "monospace"。
func codeFontFamily(cfg config.AppearanceConfig) string {
	f := strings.TrimSpace(cfg.CodeFont)
	if f == "" || f == "系统默认" {
		return "monospace"
	}
	return f
}
