package mcodeui

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

const settingsRowTitleMinWidth float32 = 160

// settingsPage 是一个设置页的声明：标题、图标、检索词与按顺序排列的 section。
// 页面只声明，渲染、索引、重置、锁定全部由下面的渲染器与派生函数统一处理。
type settingsPage struct {
	ID       string
	Title    string
	TitleKey string
	Icon     *ui.SVG
	Keywords []string
	Sections []settingsSection
	Load     func(st *SettingsState)
}

func (p settingsPage) resolvedTitle() string {
	if p.TitleKey != "" {
		return locale.T(p.TitleKey)
	}
	return p.Title
}

// settingsSection 是页面或面板里的一组行；Visible 非空时由渲染器判断是否渲染。
// Module 为同页多模块时的模块分组名；相邻可见分节的 Module 变化时渲染模块分隔。
// Collapsed 为真时默认收起成可点击标题行，点击或搜索定位其中行时展开。
type settingsSection struct {
	ID           string
	Title        string
	TitleKey     string
	TitleFunc    func(st *SettingsState) string
	HeaderAction func(st *SettingsState)
	Module       string
	Collapsed    bool
	Rows         []setting
	Visible      func(st *SettingsState) bool
}

func (s settingsSection) resolvedTitle() string {
	if s.TitleKey != "" {
		return locale.T(s.TitleKey)
	}
	return s.Title
}

func settingsSectionTitle(st *SettingsState, section settingsSection) string {
	if section.TitleFunc != nil && st != nil {
		if title := section.TitleFunc(st); title != "" {
			return title
		}
	}
	return section.resolvedTitle()
}

// withSettingsModule 批量复制分节并设置模块分组名。
func withSettingsModule(module string, sections ...settingsSection) []settingsSection {
	out := make([]settingsSection, len(sections))
	for i, sec := range sections {
		sec.Module = module
		out[i] = sec
	}
	return out
}

// setting 是一行的唯一声明：标题、检索词、锁定键与控件。
// Status 只在运行时值需要写出来时给出（锁定原因、未知档位），返回空串就不渲染。
type setting struct {
	ID    string
	Title string
	// TitleKey 非空时标题取 locale.T(TitleKey)，随界面语言变化；Title 留空。
	TitleKey  string
	Aliases   []string
	AliasKeys []string
	Lock      string
	Control   settingControl
	Status    func(st *SettingsState, locked bool) string
	Enabled   func(st *SettingsState) bool
	Visible   func(st *SettingsState) bool
}

// resolved 返回标题已按当前界面语言取好的副本；包级声明在 init 时求值，只能记键，渲染与索引时才取文案。
func (s setting) resolved() setting {
	if s.TitleKey != "" {
		s.Title = locale.T(s.TitleKey)
	}
	return s
}

func settingVisible(st *SettingsState, s setting) bool {
	return s.Visible == nil || s.Visible(st)
}

func settingsSectionVisible(st *SettingsState, section settingsSection) bool {
	return section.Visible == nil || section.Visible(st)
}

func visibleSettingsRows(st *SettingsState, section settingsSection, inSheet bool) []setting {
	if !settingsSectionVisible(st, section) {
		return nil
	}
	var rows []setting
	for _, s := range section.Rows {
		if s.Control == nil || !settingVisible(st, s) {
			continue
		}
		if _, isLink := s.Control.(linkControl); inSheet && isLink {
			continue
		}
		rows = append(rows, s)
	}
	return rows
}

// settingControl 只负责在行内画出控件。
type settingControl interface {
	render(st *SettingsState, s setting)
}

// settingResettable 是控件的重置能力：只有带绑定的控件实现它。
type settingResettable interface {
	reset(cfg *config.Config)
}

// settingDisableable 是控件的禁用能力：锁定行由渲染器统一传 disabled，
// 控件自己不知道锁定键，也不调用 st.isLocked。
type settingDisableable interface {
	renderDisabled(st *SettingsState, s setting, disabled bool)
}

// settingsSheet 是二级面板的声明：结构同页面，但不进导航、不参与整页重置。
// Body 用于运行时才成形的整块内容（例如快捷键表），有 Body 时不再渲染 Sections。
type settingsSheet struct {
	Width    float32
	ID       string
	Title    string
	TitleKey string
	Sections []settingsSection
	Body     func(st *SettingsState)
	Load     func(st *SettingsState)

	// Header 非空时替换头部标题文本；关闭按钮仍由外壳画。
	Header func(st *SettingsState)
	// Footer 非空时在滚动区下方画固定操作栏（含发丝线）。
	Footer func(st *SettingsState)
	// FooterVisible 非空时仅在返回真时显示操作栏，为空时沿用 Footer 非空即显示的行为。
	FooterVisible func(st *SettingsState) bool
	// FitContent 为真且用户未调整高度时，按上一帧内容高度贴合，限制在 240 到 640 之间。
	FitContent bool
	// MinWidth 是最小宽度，0 表示沿用 settingsSheetMinWidth。
	MinWidth float32
	// BodyOwnsScroll 为真时 Body 自己负责滚动，外壳不再包 ui.Scroll。
	BodyOwnsScroll bool
}

func (sh settingsSheet) resolvedTitle() string {
	if sh.TitleKey != "" {
		return locale.T(sh.TitleKey)
	}
	return sh.Title
}

// settingsSheetMeasure 保存上一帧读取的布局高度与面板使用的高度。
type settingsSheetMeasure struct {
	head, content, footer float32
	height                float32
}

var (
	settingsSheetMeasureMu sync.Mutex
	settingsSheetMeasures  = make(map[string]*settingsSheetMeasure)
)

// reportSettingsSheetContentHeight 供自行滚动的正文上报上一帧内容高度。
func reportSettingsSheetContentHeight(sheetID string, h float32) {
	settingsSheetMeasureMu.Lock()
	defer settingsSheetMeasureMu.Unlock()
	measure := settingsSheetMeasures[sheetID]
	if measure == nil {
		measure = &settingsSheetMeasure{}
		settingsSheetMeasures[sheetID] = measure
	}
	measure.content = h
}

// settingsTreePageDefs 是全部页面的注册表。各页面和面板文件在自己的 init() 里追加注册；
// 包级变量不能写初始值，否则会和渲染链形成初始化循环。
var settingsTreePageDefs []settingsPage

// settingsTreeSheetDefs 是全部面板的注册表。同上，由面板文件自己的 init() 追加。
var settingsTreeSheetDefs []settingsSheet

// settingsTreePages 返回注册的全部页面。
func settingsTreePages() []settingsPage { return settingsTreePageDefs }

// settingsTreeSheets 返回注册的全部面板。
func settingsTreeSheets() []settingsSheet { return settingsTreeSheetDefs }

// settingsTreePageOf 按 ID 查找已迁到页面树的页面。
func settingsTreePageOf(id string) (settingsPage, bool) {
	for _, p := range settingsTreePageDefs {
		if p.ID == id {
			return p, true
		}
	}
	return settingsPage{}, false
}

// settingsTreeItemOf 按行 ID 查找树里的条目，页面行与面板行都算。
func settingsTreeItemOf(id string) (settingsTreeItem, bool) {
	for _, item := range settingsTreeItems() {
		if item.ID == id {
			return item, true
		}
	}
	return settingsTreeItem{}, false
}

// settingsTreeSheetOf 按 ID 查找面板。
func settingsTreeSheetOf(id string) (settingsSheet, bool) {
	for _, sh := range settingsTreeSheetDefs {
		if sh.ID == id {
			return sh, true
		}
	}
	return settingsSheet{}, false
}

// settingsTreeItem 是搜索索引与快照使用的一行派生条目。
type settingsTreeItem struct {
	ID        string
	Title     string
	TitleKey  string
	Aliases   []string
	AliasKeys []string
	Page      string
	Section   string
	Sheet     string
}

// settingsTreeItems 从注册表派生全部条目。
func settingsTreeItems() []settingsTreeItem {
	return deriveSettingsTreeItems(settingsTreePageDefs, settingsTreeSheetDefs)
}

// deriveSettingsTreeItems 遍历给定页面与面板生成条目：list 控件只产出前缀条目一条。
func deriveSettingsTreeItems(pages []settingsPage, sheets []settingsSheet) []settingsTreeItem {
	var items []settingsTreeItem
	for _, p := range pages {
		for _, section := range p.Sections {
			for _, s := range section.Rows {
				s = s.resolved()
				item := settingsTreeItem{
					ID:        s.ID,
					Title:     s.Title,
					TitleKey:  s.TitleKey,
					Aliases:   s.Aliases,
					AliasKeys: s.AliasKeys,
					Page:      p.ID,
					Section:   section.ID,
				}
				if lc, ok := s.Control.(listControl); ok {
					item.ID = lc.prefix
				}
				items = append(items, item)
			}
		}
	}
	for _, sh := range sheets {
		for _, section := range sh.Sections {
			for _, s := range section.Rows {
				s = s.resolved()
				item := settingsTreeItem{
					ID:        s.ID,
					Title:     s.Title,
					TitleKey:  s.TitleKey,
					Aliases:   s.Aliases,
					AliasKeys: s.AliasKeys,
					Section:   section.ID,
					Sheet:     sh.ID,
				}
				if lc, ok := s.Control.(listControl); ok {
					item.ID = lc.prefix
				}
				items = append(items, item)
			}
		}
	}
	return items
}

// renderSettingsTreePage 遍历页面树画出整页。
func renderSettingsTreePage(st *SettingsState, p settingsPage) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	ui.Column().Key("settings-tree-page-" + p.ID).Style(style.Gap(settingsSectionGap)).Children(func() {
		for _, section := range p.Sections {
			renderSettingsTreeSectionItem(st, section, false)
		}
	})
}

func settingsSectionHasDynamicVisibility(section settingsSection) bool {
	if section.Visible != nil {
		return true
	}
	for _, r := range section.Rows {
		if r.Visible != nil {
			return true
		}
	}
	return false
}

func visibleSettingsRowsKey(st *SettingsState, section settingsSection, inSheet bool) string {
	rows := visibleSettingsRows(st, section, inSheet)
	if len(rows) == 0 {
		return ""
	}
	var b strings.Builder
	for i, r := range rows {
		if i > 0 {
			b.WriteByte('\x00')
		}
		b.WriteString(r.ID)
	}
	return b.String()
}

func renderSettingsTreeSectionItem(st *SettingsState, section settingsSection, inSheet bool) {
	if settingsSectionHasDynamicVisibility(section) {
		ui.DynamicOn(func() string {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			return visibleSettingsRowsKey(st, section, inSheet)
		}, func(visKey string) {
			if visKey == "" {
				return
			}
			rows := ui.Untrack(func() []setting {
				return visibleSettingsRows(st, section, inSheet)
			})
			if len(rows) == 0 {
				return
			}
			renderSettingsTreeSectionRows(st, section, section.resolvedTitle(), rows)
		})
		return
	}
	rows := visibleSettingsRows(st, section, inSheet)
	if len(rows) == 0 {
		return
	}
	renderSettingsTreeSectionRows(st, section, section.resolvedTitle(), rows)
}

// renderSettingsTreeSheet 用 DialogBase 画面板：只允许从打开状态渲染，关闭时清空状态。
func renderSettingsTreeSheet(st *SettingsState, sh settingsSheet) {
	c := ui.Current()
	if c != nil {
		st.bindUI(c)
	}
	key := "settings-sheet-" + sh.ID
	openID, _ := settingsTreeSheetState(st)
	openSig := ui.NewSignal(openID == sh.ID)
	fitHeightSig := ui.NewSignal(float32(0))

	ui.Watch(func() bool {
		st.domainSignal(settingsDomainShell).Get()
		id, _ := settingsTreeSheetState(st)
		return id == sh.ID
	}, func(wantOpen, _ bool) {
		openSig.Set(wantOpen)
		if !wantOpen {
			modalDragReset(key)
		}
	})
	ui.Watch(openSig.Get, func(on, wasOn bool) {
		if wasOn && !on {
			curID, _ := settingsTreeSheetState(st)
			if curID != sh.ID {
				return
			}
			st.mu.Lock()
			confirmOpenBefore := st.sheetDiscardConfirmOpen
			st.mu.Unlock()
			if !confirmOpenBefore {
				requestCloseSettingsSheet(st)
			}
			// 若有未保存改动确认框或正在确认，保持面板打开。
			if nextID, _ := settingsTreeSheetState(st); nextID == sh.ID {
				openSig.Set(true)
			}
		}
	})

	size := c.Size()
	defaultWidth := sh.Width
	switch defaultWidth {
	case 0:
		defaultWidth = settingsSheetWidth
	case 720:
		defaultWidth = settingsSheetWideWidth
	}
	minWidth := sh.MinWidth
	if minWidth == 0 {
		minWidth = settingsSheetMinWidth
	}

	resolveDims := func() (float32, float32) {
		sz := size.Get()
		w, h := modalResizeSize(key, defaultWidth, 640, minWidth, 240, sz.Width, sz.Height)
		if sh.FitContent && !modalResizeUserHeight(key) {
			if fh := fitHeightSig.Get(); fh > 0 {
				h = min(h, fh)
			} else {
				settingsSheetMeasureMu.Lock()
				measure := settingsSheetMeasures[sh.ID]
				if measure == nil {
					measure = &settingsSheetMeasure{}
					settingsSheetMeasures[sh.ID] = measure
				}
				previous := *measure
				settingsSheetMeasureMu.Unlock()
				if previous.head > 0 && previous.content > 0 {
					h = max(float32(240), min(previous.head+previous.content+previous.footer, min(float32(640), sz.Height-modalDragPanelInset)))
				}
			}
		}
		return w, h
	}

	shTitle := sh.resolvedTitle()
	tr := settingsSheetTransition()

	ui.Show(openSig, func() {
		var headHeight, contentHeight, footerHeight float32
		updateMeasure := func() {
			height := ui.Untrack(func() float32 { _, h := resolveDims(); return h })
			settingsSheetMeasureMu.Lock()
			measure := settingsSheetMeasures[sh.ID]
			if measure == nil {
				measure = &settingsSheetMeasure{}
				settingsSheetMeasures[sh.ID] = measure
			}
			previous := *measure
			measure.head, measure.footer, measure.height = headHeight, footerHeight, height
			if !sh.BodyOwnsScroll {
				measure.content = contentHeight
			}
			changed := *measure != previous
			curContent := measure.content
			settingsSheetMeasureMu.Unlock()
			if sh.FitContent && changed && headHeight > 0 && curContent > 0 && !modalResizeUserHeightPeek(key) {
				sz := size.Peek()
				nextH := max(float32(240), min(headHeight+curContent+footerHeight, min(float32(640), sz.Height-modalDragPanelInset)))
				if nextH != height && c != nil {
					c.Post(func() {
						fitHeightSig.Set(nextH)
					})
				}
			}
		}

		card := Sheet(SheetProps{Key: key, CardKey: "settings-sheet-card-" + sh.ID, Label: locale.T("setCoreSheetLabel", "title", shTitle), Open: openSig, Transition: tr}, func() {
			ui.Column().Key("settings-sheet-clip-"+sh.ID).Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).Children(func() {
				head := modalDragHandle(key, ui.Row().Key("settings-sheet-head-"+sh.ID).
					Style(style.Padding(Space4, Space5), style.Align(style.Center), style.Gap(Space4), style.NoShrink(true), modalDragHandleStyle))
				head.Children(func() {
					if sh.Header != nil {
						sh.Header(st)
					} else {
						ui.Text(shTitle).
							Style(style.FontSize(uiFontBind(TypeTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Grow(1), style.SingleLine(true))
					}
					IconButton(IconButtonProps{
						Key: "settings-sheet-close-" + sh.ID, Icon: IconX(), Label: locale.T("setCoreSheetClose", "title", shTitle),
						Size: ControlSM, Variant: ButtonGhost, OnClick: func() { requestCloseSettingsSheet(st) },
					})
				})
				head.DrawOver(func(_ *ui.Painter, r ui.Rect) {
					h := r.H + Hairline
					if h != headHeight {
						headHeight = h
						updateMeasure()
					}
				})
				ui.Box().Key("settings-sheet-head-rule-"+sh.ID).
					Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.NoShrink(true))
				ui.Column().Key("settings-sheet-body-"+sh.ID).
					Style(style.Grow(1), style.MinHeight(0), style.Overflow(style.Clip)).
					Children(func() {
						// BodyOwnsScroll 时由正文提供滚动区。
						if sh.Body != nil && sh.BodyOwnsScroll {
							sh.Body(st)
							return
						}
						// 快捷键表这类内容比面板高，正文必须能滚动，否则下半截被裁掉。
						ui.ScrollView().Key("settings-sheet-scroll-"+sh.ID).
							Style(style.Width(style.Fill), style.Height(style.Fill)).
							Children(func() {
								content := ui.Column().Key("settings-sheet-content-"+sh.ID).Style(style.Width(style.Fill), style.Gap(settingsSectionGap), style.Padding(Space5))
								content.Children(func() {
									if sh.Body != nil {
										sh.Body(st)
										return
									}
									for _, section := range sh.Sections {
										section := section
										renderSettingsTreeSection(st, section, true)
									}
								})
								content.DrawOver(func(_ *ui.Painter, r ui.Rect) {
									if r.H != contentHeight {
										contentHeight = r.H
										updateMeasure()
									}
								})
							})
					})
				if sh.Footer != nil {
					showFooter := func() bool {
						if sh.FooterVisible == nil {
							return true
						}
						st.domainSignal(settingsDomainPage).Get()
						return sh.FooterVisible(st)
					}
					ui.Show(showFooter, func() {
						ui.Box().Key("settings-sheet-footer-rule-"+sh.ID).
							Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.NoShrink(true))
						footer := ui.Row().Key("settings-sheet-footer-"+sh.ID).
							Label(locale.T("setCoreSheetFooterLabel", "title", shTitle)).
							Style(style.Padding(Space4, Space5), style.Align(style.Center), style.Gap(Space4), style.NoShrink(true))
						footer.Children(func() { sh.Footer(st) })
						footer.DrawOver(func(_ *ui.Painter, r ui.Rect) {
							h := Hairline + r.H
							if h != footerHeight {
								footerHeight = h
								updateMeasure()
							}
						})
					})
				}
			})
			ui.Dynamic(func() {
				size.Get()
				fitHeightSig.Get()
				dims := ui.Untrack(func() [2]float32 {
					w, h := resolveDims()
					return [2]float32{w, h}
				})
				modalResizeGripsMin(key, dims[0], dims[1], minWidth, 240)
			})
		})
		card.Style(
			style.Width(func() float32 { w, _ := resolveDims(); return w }),
			style.Height(func() float32 { _, h := resolveDims(); return h }),
		)
	})
	renderSettingsSheetDiscardConfirm(st)
}

// renderSettingsSection 渲染设置页的分节：标题在卡片外，内容整体包进 SectionCard。
// 标题不做吸顶：详情区的行定位（ScrollIntoView）会把目标行对到滚动区顶边，
// 吸顶标题会盖住它对不齐的那一段，而 mygo 没有 scroll-padding 之类的避让机制。
func renderSettingsSection(key string, title string, content func()) {
	renderSettingsSectionWithAction(key, title, nil, nil, content)
}

func renderSettingsSectionHeading[V ui.StringValue](key any, title V) {
	el := ui.Text(title).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(600), style.TextColor(style.Palette.TextMuted), style.Margin(Space0, Space0, Space0, Space3))
	if key != nil {
		el.Key(key)
	}
}

func renderSettingsSectionWithAction(key, title string, titleFunc func() string, headerAction func(), content func()) {
	if titleFunc == nil {
		titleFunc = func() string { return title }
	}
	ui.Column().Key(key).Style(style.Gap(settingsSectionTitleGap)).Children(func() {
		if title != "" {
			if headerAction != nil {
				ui.Row().Key(key+"-head").
					Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).
					Children(func() {
						renderSettingsSectionHeading(nil, titleFunc)
						ui.Spacer()
						headerAction()
					})
			} else {
				renderSettingsSectionHeading(nil, titleFunc)
			}
		}
		SectionCard(key+"-card", "", content).Label(locale.T("setCoreSectionCard", "key", key))
	})
}

// renderSettingsDivider 渲染卡片内行之间的细线分隔。
func renderSettingsDivider(key string) {
	ui.Box().Key(key).
		Style(style.Height(Hairline), style.Background(style.Palette.Text.Alpha(0.10)), style.Margin(0, settingsDividerInset, 0, settingsDividerInset))
}

// settingsRowFocus 保存当前帧的行定位与高亮信息：jumpID 是要滚动到可视区的那一行，
// highlightID 是要高亮的那一行。它由 renderSettingsDetail 在每帧渲染详情区之前根据
// SettingsState 赋值，两个行渲染函数只读它，不改签名。
var settingsRowFocus struct {
	jumpID      string
	highlightID string
	dynamicJump bool
	// pulseSeq 是高亮脉冲的序号：每次高亮项变化都递增，拼进 Keyframes 的 key 让同一项
	// 再次命中时从头重播，而不是停在上一轮的末值。
	pulseSeq uint64
	// onJump 在完成一次性滚动后被调用，用来把 SettingsState.jumpToItemID 清空，避免每帧
	// 都把用户拉回那一行。
	onJump func(string)
}

const (
	// settingsSearchPulseStep 是一次「亮起 → 熄灭」的时长：整段脉冲播两次，正好覆盖
	// settingsItemHighlightDuration。
	settingsSearchPulseStep = settingsItemHighlightDuration / 4
	// settingsSearchPulseMaxAlpha 是描边脉冲的峰值透明度。
	settingsSearchPulseMaxAlpha = 0.7
	// settingsSearchPulseBorder 是搜索命中行的描边粗细。
	settingsSearchPulseBorder float32 = 2
	// settingsSearchPulseRadius 沿用设置卡的圆角。
	settingsSearchPulseRadius float32 = 10
)

// settingsRowHighlightPaint 是搜索命中行的一帧描边样式。
type settingsRowHighlightPaint struct {
	BorderWidth float32
	BorderAlpha float32
	// SelectedBackground 表示是否整行铺选中底色；搜索命中恒为 false（D-13）。
	SelectedBackground bool
}

// settingsRowHighlightPaintFor 计算搜索命中行的描边脉冲样式：命中只画 2pt accent 描边、
// 不铺选中底色，避免和真正的选中态撞在一起；pulse 的取值范围是 0…1。
func settingsRowHighlightPaintFor(key, highlightID string, pulse float32) settingsRowHighlightPaint {
	if key == "" || highlightID == "" || key != highlightID {
		return settingsRowHighlightPaint{}
	}
	pulse = max(0, min(pulse, 1))
	return settingsRowHighlightPaint{
		BorderWidth: settingsSearchPulseBorder,
		BorderAlpha: settingsSearchPulseMaxAlpha * pulse,
	}
}

// settingsSearchPulseKeyframes 是搜索命中行的描边透明度关键帧：0 → 1 → 0 播两次。
func settingsSearchPulseKeyframes() []ui.Keyframe {
	return []ui.Keyframe{
		{Value: 0},
		{At: settingsSearchPulseStep, Value: 1, Ease: motionEaseStandard},
		{At: 2 * settingsSearchPulseStep, Value: 0, Ease: motionEaseStandard},
		{At: 3 * settingsSearchPulseStep, Value: 1, Ease: motionEaseStandard},
		{At: 4 * settingsSearchPulseStep, Value: 0, Ease: motionEaseStandard},
	}
}

// applySettingsRowFocus 给一行套上定位与高亮：命中高亮 key 时画一圈脉冲描边（不改底色），
// 命中定位 key 时滚动到可视区一次并回调清空。
func applySettingsRowFocus(row ui.Element, key string) ui.Element {
	if key == "" {
		return row
	}
	jump := settingsRowFocus.jumpID != "" && (key == settingsRowFocus.jumpID || settingsRowFocus.dynamicJump && strings.HasPrefix(key, settingsRowFocus.jumpID))
	if jump && settingsRowFocus.dynamicJump && settingsRowFocus.highlightID == settingsRowFocus.jumpID {
		settingsRowFocus.highlightID = key
	}
	if settingsRowFocus.highlightID != "" && key == settingsRowFocus.highlightID {
		var accent style.Color
		if reduceMotionPeek() {
			ui.Effect(func() {
				accent = ThemeAccent()
				row.Repaint()
			})
			row.DrawOver(func(p *ui.Painter, r ui.Rect) {
				paint := settingsRowHighlightPaintFor(key, key, 1)
				p.Border(r, accent.Alpha(paint.BorderAlpha), paint.BorderWidth, settingsSearchPulseRadius)
			})
		} else {
			anim := motionKeyframes(settingsSearchPulseKeyframes())
			ui.Effect(func() {
				accent = ThemeAccent()
				anim.Get()
				row.Repaint()
			})
			row.DrawOver(func(p *ui.Painter, r ui.Rect) {
				paint := settingsRowHighlightPaintFor(key, key, anim.Peek())
				if paint.BorderAlpha > 0 {
					p.Border(r, accent.Alpha(paint.BorderAlpha), paint.BorderWidth, settingsSearchPulseRadius)
				}
			})
		}
	}
	if jump {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Start})
		settingsRowFocus.jumpID = ""
		if onJump := settingsRowFocus.onJump; onJump != nil {
			onJump(key)
		}
	}
	return row
}

// renderSettingRowState 渲染卡片内的标题与控件，支持禁用整行半透明。
func renderSettingRowState(key, title string, stacked, disabled bool, control func()) {
	if !disabled && settingsRowFocus.jumpID == "" && settingsRowFocus.highlightID == "" {
		if stacked {
			StackedSettingRow(key, title, control)
		} else {
			SettingRow(key, title, control)
		}
		return
	}
	settingRow(key, title, stacked, func(row ui.Element) ui.Element {
		if settingsRowFocus.jumpID != "" || settingsRowFocus.highlightID != "" {
			row = applySettingsRowFocus(row, key)
		}
		if disabled {
			rowStyle := style.Of(
				style.Padding(settingsRowPadY, settingsRowPadX),
				style.MinHeight(settingsRowMinHeight),
				style.Gap(Space4),
				style.Opacity(settingsRowDisabledOpacity),
			)
			if !stacked {
				rowStyle = style.Of(rowStyle, style.Align(style.Center))
			}
			row = row.Style(rowStyle)
		}
		return row
	}, control)
}

// renderSettingRow 渲染卡片内的标题与控件：树渲染器与统一控件共用的私有原语，不带说明句。
func renderSettingRow(key, title string, control func()) {
	renderSettingRowState(key, title, false, false, control)
}

// renderStackedSettingRow 渲染标题和控件上下堆叠的设置行。
func renderStackedSettingRow(key, title string, control func()) {
	renderSettingRowState(key, title, true, false, control)
}

var (
	settingsSectionExpandedMu sync.Mutex
	settingsSectionExpanded   = make(map[string]bool)
)

// isSettingsSectionExpanded 返回分节当前是否处于展开状态；非折叠分节恒为 true。
func isSettingsSectionExpanded(section settingsSection) bool {
	if !section.Collapsed {
		return true
	}
	settingsSectionExpandedMu.Lock()
	expanded := settingsSectionExpanded[section.ID]
	settingsSectionExpandedMu.Unlock()
	return expanded
}

// setSettingsSectionExpanded 更新折叠分节的展开状态（按分节 ID 存储）。
func setSettingsSectionExpanded(sectionID string, expanded bool) {
	if sectionID == "" {
		return
	}
	settingsSectionExpandedMu.Lock()
	if expanded {
		settingsSectionExpanded[sectionID] = true
	} else {
		delete(settingsSectionExpanded, sectionID)
	}
	settingsSectionExpandedMu.Unlock()
}

// settingsSectionContainsRow 判断一行 ID（含 list 前缀）是否属于给定行列表。
func settingsSectionContainsRow(rows []setting, id string) bool {
	if id == "" {
		return false
	}
	for _, s := range rows {
		if s.ID == id {
			return true
		}
		if lc, ok := s.Control.(listControl); ok && lc.prefix != "" && (lc.prefix == id || strings.HasPrefix(id, lc.prefix)) {
			return true
		}
	}
	return false
}

// settingsSectionTargetIDs 在锁内读取 SettingsState 的跳转或高亮目标行 ID。
func settingsSectionTargetIDs(st *SettingsState) (jumpID, highlightID string) {
	if st != nil {
		st.mu.Lock()
		jumpID = st.jumpToItemID
		highlightID = st.highlightItemID
		st.mu.Unlock()
	}
	if jumpID == "" {
		jumpID = settingsRowFocus.jumpID
	}
	if highlightID == "" {
		highlightID = settingsRowFocus.highlightID
	}
	return jumpID, highlightID
}

// renderCollapsedSettingsSection 渲染默认折叠的分节卡片：头部整行可点击展开/收起，
// 若搜索定位或高亮指向分节内某一行则自动强制展开。
func renderCollapsedSettingsSection(st *SettingsState, section settingsSection, title string, rows []setting) {
	initialExpanded := isSettingsSectionExpanded(section)
	if !initialExpanded {
		jumpID, highlightID := settingsSectionTargetIDs(st)
		if settingsSectionContainsRow(rows, jumpID) || settingsSectionContainsRow(rows, highlightID) {
			setSettingsSectionExpanded(section.ID, true)
			initialExpanded = true
		}
	}
	expanded := ui.NewSignal(initialExpanded)
	ui.Watch(func() bool {
		st.domainSignal(settingsDomainShell).Get()
		jumpID, highlightID := settingsSectionTargetIDs(st)
		return settingsSectionContainsRow(rows, jumpID) || settingsSectionContainsRow(rows, highlightID)
	}, func(targeted, _ bool) {
		if targeted {
			expanded.Set(true)
			setSettingsSectionExpanded(section.ID, true)
		}
	})

	ui.Column().Key(section.ID).Style(style.Width(style.Fill)).Children(func() {
		SectionCard(section.ID+"-card", "", func() {
			header := ui.ButtonBase().Key(section.ID+"-collapse-toggle").
				Style(
					style.Width(style.Fill),
					style.MinHeight(settingsRowMinHeight),
					style.Padding(settingsRowPadY, settingsRowPadX),
					style.Align(style.Center),
					style.Gap(Space4),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
					style.When(func() bool { return !expanded.Get() }, style.Radius(RadiusLG)),
				).Label(title).
				Expanded(expanded)

			focusRing(header)
			header.OnClick(func() {
				next := !expanded.Peek()
				expanded.Set(next)
				setSettingsSectionExpanded(section.ID, next)
				if !next && st != nil {
					st.mu.Lock()
					if settingsSectionContainsRow(rows, st.jumpToItemID) {
						st.jumpToItemID = ""
					}
					if settingsSectionContainsRow(rows, st.highlightItemID) {
						st.highlightItemID = ""
					}
					st.mu.Unlock()
				}
				if st != nil {
					st.invalidate()
				}
			})
			header.Children(func() {
				ui.Text(title).
					Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(400), style.TextColor(style.Palette.Text), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
				angle := motionAnimateTo(func() float32 {
					if expanded.Get() {
						return 90
					}
					return 0
				}, DurFast, EaseSnap)
				ui.Icon(IconChevronRight()).Key(section.ID+"-chevron").
					Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted), style.NoShrink(true), style.Rotate(func() float32 { return float32(angle.Get()) }))
			})

			ui.Show(expanded, func() {
				ui.Column().Key(section.ID+"-collapse-body").
					Style(style.Width(style.Fill), style.BorderColor(style.Palette.Text.Alpha(0.10)), style.BorderWidth(Hairline, 0, 0, 0), motionCollapse()).
					Children(func() {
						for i, s := range rows {
							if i > 0 {
								renderSettingsDivider(section.ID + "-divider-" + s.ID)
							}
							renderSettingsTreeSetting(st, s)
						}
					})
			})
		}).Label(locale.T("setCoreSectionCard", "key", section.ID)).Style(style.Overflow(style.Clip))
	})
}

func renderSettingsTreeSectionRows(st *SettingsState, section settingsSection, title string, rows []setting) {
	if section.Collapsed {
		renderCollapsedSettingsSection(st, section, title, rows)
		return
	}
	var headerAction func()
	if section.HeaderAction != nil && st != nil {
		headerAction = func() { section.HeaderAction(st) }
	} else if section.ID == "project.skills" && st != nil {
		headerAction = func() {
			viewInExt := locale.T("setCoreViewInExtensions")
			Button(ButtonOpts{
				Key:     "btn-project-skills-view-in-extensions",
				Text:    viewInExt,
				Label:   viewInExt,
				Variant: ButtonGhost,
				Size:    ControlXS,
				OnClick: func() {
					jumpProjectSkillsToExtensions(st)
				},
			})
		}
	}
	var titleFunc func() string
	if section.TitleFunc != nil && st != nil {
		titleFunc = func() string {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainSkills).Get()
			st.domainSignal(settingsDomainMCP).Get()
			return settingsSectionTitle(st, section)
		}
	}
	renderSettingsSectionWithAction(section.ID, title, titleFunc, headerAction, func() {
		for i, s := range rows {
			if i > 0 {
				renderSettingsDivider(section.ID + "-divider-" + s.ID)
			}
			renderSettingsTreeSetting(st, s)
		}
	})
}

// renderSettingsTreeSection 画一个 section：节标题、卡片与行之间的分隔线。
func renderSettingsTreeSection(st *SettingsState, section settingsSection, inSheet bool) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	renderSettingsTreeSectionItem(st, section, inSheet)
}

// settingRowLocked 判断一行是否被命令行参数锁定；st 为空时不锁定。
func settingRowLocked(st *SettingsState, s setting) bool {
	return st != nil && s.Lock != "" && st.isLocked(s.Lock)
}

// settingRowStacked 判断设置行控件是否采用标题与控件上下堆叠、控件全宽的布局。
func settingRowStacked(ctl settingControl) bool {
	switch ctl.(type) {
	case textControl, textFuncControl, gitPatternsControl, globalInstructionsControl:
		return true
	default:
		return false
	}
}

// renderSettingsTreeSetting 画一行：锁定或条件禁用时统一禁用并在行尾加「锁定」徽标，
// 运行时状态放在行下方，不当说明句写。
func renderSettingsTreeSetting(st *SettingsState, s setting) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	s = s.resolved()
	switch ctl := s.Control.(type) {
	case listControl:
		ctl.render(st, s)
		return
	case magpieAgentRouteControl:
		ctl.render(st, s)
		return
	case customControl:
		ctl.render(st, s)
		return
	case swarmProjectCommandControl:
		ctl.renderDisabled(st, s, settingRowLocked(st, s))
		return
	case swarmPolicyStyleControl:
		ctl.renderDisabled(st, s, settingRowLocked(st, s))
		return
	case projectMemorySpaceControl:
		ctl.render(st, s)
		return
	case projectScriptsControl:
		ctl.render(st, s)
		return
	}

	locked := settingRowLocked(st, s)
	isDisabled := func() bool {
		return locked || (s.Enabled != nil && !s.Enabled(st))
	}
	isStacked := settingRowStacked(s.Control)
	if link, isLink := s.Control.(linkControl); isLink {
		linkValMemo := ui.NewMemo(func() string {
			st.domainSignal(settingsDomainCfg).Get()
			st.domainSignal(settingsDomainPage).Get()
			return link.value(st)
		})
		control := func() {
			ctlRow := ui.Row().Key(s.ID+"-control").Style(style.Align(style.Center), style.Gap(Space3))
			ctlRow.Children(func() {
				link.renderValue(s, linkValMemo.Get)
				if locked {
					settingBadge(s.ID+"-locked", locale.T("setCoreLocked"))
				}
			})
		}
		rowEnabled := func() bool {
			st.domainSignal(settingsDomainPage).Get()
			return !isDisabled()
		}
		button := ui.ButtonBase().Key(s.ID+"-link").Label(func() string {
			return s.Title + " " + linkValMemo.Get()
		}).Style(
			style.Width(style.Fill),
			style.Padding(settingsRowPadY, settingsRowPadX),
			style.MinHeight(settingsRowMinHeight),
			style.Opacity(func() float32 {
				if !rowEnabled() {
					return settingsRowDisabledOpacity
				}
				return 1
			}),
			style.When(rowEnabled,
				style.Cursor(style.CursorPointer),
				style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
			),
		).Disabled(func() bool {
			st.domainSignal(settingsDomainPage).Get()
			return isDisabled()
		})
		focusRing(button)
		button.OnClick(func() {
			if !isDisabled() {
				openSettingsSheet(st, link.sheet, s.ID)
			}
		})
		applySettingsRowFocus(button, s.ID).Children(func() {
			ui.Row().Key(s.ID).Style(style.Width(style.Fill), style.Gap(Space4), style.Align(style.Center)).Children(func() {
				settingRowContent(s.ID, s.Title, control)
			})
		})
	} else {
		renderRow := func(disabled bool) {
			control := func() {
				ctlStyle := style.Of(style.Align(style.Center), style.Gap(Space3))
				if isStacked {
					ctlStyle = style.Of(ctlStyle, style.Width(style.Fill))
				} else {
					ctlStyle = style.Of(ctlStyle, style.MinWidth(0))
					ctlStyle = style.Of(ctlStyle, style.Wrap(true))
					ctlStyle = style.Of(ctlStyle, style.Justify(style.End))
				}
				ctlRow := ui.Row().Key(s.ID + "-control").Style(ctlStyle)
				ctlRow.Children(func() {
					if d, ok := s.Control.(settingDisableable); ok {
						d.renderDisabled(st, s, disabled)
					} else {
						s.Control.render(st, s)
					}
					if locked {
						settingBadge(s.ID+"-locked", locale.T("setCoreLocked"))
					}
				})
			}
			renderSettingRowState(s.ID, s.Title, isStacked, disabled, control)
		}
		if s.Enabled != nil {
			ui.DynamicOn(func() bool {
				st.domainSignal(settingsDomainPage).Get()
				st.domainSignal(settingsDomainCfg).Get()
				return isDisabled()
			}, renderRow)
		} else {
			renderRow(locked)
		}
	}

	if s.Status == nil {
		return
	}
	ui.Show(func() bool {
		st.domainSignal(settingsDomainPage).Get()
		return s.Status(st, locked) != ""
	}, func() {
		ui.Column().Key(s.ID + "-status").Style(style.Padding(0, settingsRowPadX, settingsRowPadY, settingsRowPadX)).Children(func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainPage).Get()
				return s.Status(st, locked)
			}).Key(s.ID+"-status-text").Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.MaxLines(1))
		})
	})
}

// settingsTreeSheetState 在锁内读取当前打开的面板与待跳转行。
func settingsTreeSheetState(st *SettingsState) (string, string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.openSheet, st.sheetJumpRow
}

// settingsTreeActiveSheetID 在信号追踪上下文内订阅壳层域信号并返回当前打开的面板 ID。
func settingsTreeActiveSheetID(st *SettingsState) string {
	if st == nil {
		return ""
	}
	st.domainSignal(settingsDomainShell).Get()
	id, _ := settingsTreeSheetState(st)
	return id
}

// renderActiveSettingsTreeSheet 按面板打开信号动态渲染当前二级面板，供单页设置测试复用。
func renderActiveSettingsTreeSheet(st *SettingsState) {
	if st == nil {
		return
	}
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	sheetID := ui.NewMemo(func() string {
		return settingsTreeActiveSheetID(st)
	})
	ui.DynamicOn(sheetID.Get, func(id string) {
		if id != "" {
			if sheet, ok := settingsTreeSheetOf(id); ok {
				renderSettingsTreeSheet(st, sheet)
			}
		}
	})
}

// settingsSheetOpenHook 仅供测试统计面板打开次数（生产为 nil）：面板正文渲染期间
// 再打开另一个面板会让层级超过 1，Esc 要连按多次才能回到页面。
var settingsSheetOpenHook func(sheet string)

// openSettingsSheet 打开面板并记下要跳转的行，下一次渲染生效。
func openSettingsSheet(st *SettingsState, sheet string, row string) {
	openSettingsSheetFrom(st, sheet, row, "")
}

// openSettingsSheetFrom 打开面板，并在关闭时把高亮交还给 sourceKey 那一行。
func openSettingsSheetFrom(st *SettingsState, sheet string, row string, sourceKey string) {
	if hook := settingsSheetOpenHook; hook != nil {
		hook(sheet)
	}
	st.mu.Lock()
	st.openSheet = sheet
	st.sheetJumpRow = row
	// sourceKey 为空也照写，用来清掉上一次打开残留的来源行。
	st.sheetSourceRow = sourceKey
	st.sheetDiscardConfirmOpen = false
	st.mu.Unlock()
	st.invalidate()
}

func magpieQuotaSelectionEqual(a, b map[string]bool) bool {
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	for k, v := range b {
		if a[k] != v {
			return false
		}
	}
	return true
}

// settingsSheetHasUnsavedChanges 判断当前打开的二级面板是否存在未保存的草稿修改。
func settingsSheetHasUnsavedChanges(st *SettingsState) bool {
	if st == nil {
		return false
	}
	st.mu.Lock()
	sheetID := st.openSheet
	mcpSt := st.mcpPage
	catSt := st.mcpCatalogPage
	openInSt := st.openInPage

	switch sheetID {
	case "provider":
		if st.presets.editingID != "" && !st.presets.saving {
			for _, item := range st.presets.items {
				if item.ID == st.presets.editingID {
					dirty := strings.TrimSpace(st.presets.apiKeyDraft) != "" ||
						strings.TrimSpace(st.presets.baseURLDraft) != strings.TrimSpace(item.BaseURL) ||
						strings.TrimSpace(st.presets.modelDraft) != strings.TrimSpace(item.Model)
					st.mu.Unlock()
					return dirty
				}
			}
		}
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeCustom && st.endpoints.editID != "" && !st.endpoints.saving {
			for _, ep := range st.endpoints.endpoints {
				if ep.ID == st.endpoints.editID {
					dirty := strings.TrimSpace(st.endpoints.editAPIKey) != "" ||
						strings.TrimSpace(st.endpoints.editName) != strings.TrimSpace(ep.Name) ||
						strings.TrimSpace(st.endpoints.editBaseURL) != strings.TrimSpace(ep.BaseURL) ||
						strings.TrimSpace(st.endpoints.editModel) != strings.TrimSpace(ep.Model)
					st.mu.Unlock()
					return dirty
				}
			}
		}
		st.mu.Unlock()
		return false

	case "provider-add":
		dirty := false
		if !st.presets.saving && !st.endpoints.saving {
			if strings.TrimSpace(st.presets.apiKeyDraft) != "" {
				dirty = true
			} else if st.presets.addPresetID != "" {
				for _, item := range st.presets.items {
					if item.ID == st.presets.addPresetID {
						dirty = strings.TrimSpace(st.presets.baseURLDraft) != strings.TrimSpace(item.BaseURL) ||
							strings.TrimSpace(st.presets.modelDraft) != strings.TrimSpace(item.Model)
						break
					}
				}
			}
			if !dirty && st.endpoints.editing && st.endpoints.editScope == endpointFormScopeCustom && st.endpoints.editID == "" {
				dirty = strings.TrimSpace(st.endpoints.editName) != "" ||
					strings.TrimSpace(st.endpoints.editBaseURL) != "" ||
					strings.TrimSpace(st.endpoints.editModel) != "" ||
					strings.TrimSpace(st.endpoints.editAPIKey) != ""
			}
		}
		st.mu.Unlock()
		return dirty

	case "magpie-gateway", "magpie-personas":
		dirty := false
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeMagpie && !st.endpoints.saving {
			if st.endpoints.editID == "" {
				dirty = strings.TrimSpace(st.endpoints.editName) != "Magpie" ||
					strings.TrimSpace(st.endpoints.editBaseURL) != magpieDefaultBaseURL ||
					strings.TrimSpace(st.endpoints.editModel) != "" ||
					strings.TrimSpace(st.endpoints.editAPIKey) != "" ||
					strings.TrimSpace(st.endpoints.editPersonaWebURL) != "" ||
					strings.TrimSpace(st.endpoints.editWebKey) != "" ||
					strings.TrimSpace(st.endpoints.editPersonasJSON) != "" ||
					st.endpoints.editPersonaRules ||
					len(st.endpoints.editQuotaProviders) > 0
			} else {
				for _, ep := range st.endpoints.endpoints {
					if ep.ID == st.endpoints.editID {
						baseQuota := resolveMagpieQuotaSelection(ep.QuotaProviders)
						dirty = strings.TrimSpace(st.endpoints.editName) != strings.TrimSpace(ep.Name) ||
							strings.TrimSpace(st.endpoints.editBaseURL) != strings.TrimSpace(ep.BaseURL) ||
							strings.TrimSpace(st.endpoints.editModel) != strings.TrimSpace(ep.Model) ||
							strings.TrimSpace(st.endpoints.editAPIKey) != "" ||
							strings.TrimSpace(st.endpoints.editPersonaWebURL) != strings.TrimSpace(ep.PersonaWebURL) ||
							strings.TrimSpace(st.endpoints.editWebKey) != "" ||
							strings.TrimSpace(st.endpoints.editPersonasJSON) != strings.TrimSpace(ep.PersonasJSON) ||
							st.endpoints.editPersonaRules != ep.PersonaRules ||
							!magpieQuotaSelectionEqual(st.endpoints.editQuotaProviders, baseQuota)
						break
					}
				}
			}
		}
		st.mu.Unlock()
		return dirty
	}
	st.mu.Unlock()

	switch sheetID {
	case "mcp-detail":
		if mcpSt != nil {
			mcpSt.mu.Lock()
			dirty := mcpSt.isFormOpen && mcpSt.editingServer != "" && (mcpSt.nameInput != mcpSt.editBaseName ||
				mcpSt.transportInput != mcpSt.editBaseTransport ||
				mcpSt.commandInput != mcpSt.editBaseCommand ||
				mcpSt.argsInput != mcpSt.editBaseArgs ||
				mcpSt.urlInput != mcpSt.editBaseURL ||
				mcpSt.envInput != mcpSt.editBaseEnv ||
				mcpSt.headersInput != mcpSt.editBaseHeaders)
			mcpSt.mu.Unlock()
			return dirty
		}
	case "mcp-add":
		if mcpSt != nil {
			mcpSt.mu.Lock()
			dirty := mcpSt.isFormOpen && mcpSt.editingServer == "" && (mcpSt.nameInput != "" ||
				mcpSt.commandInput != "" ||
				mcpSt.argsInput != "" ||
				mcpSt.urlInput != "" ||
				mcpSt.envInput != "" ||
				mcpSt.headersInput != "" ||
				(mcpSt.transportInput != "" && mcpSt.transportInput != "stdio"))
			mcpSt.mu.Unlock()
			if dirty {
				return true
			}
		}
		if catSt != nil {
			catSt.mu.Lock()
			dirty := catSt.dirty
			catSt.mu.Unlock()
			return dirty
		}
	case "open-in":
		if openInSt != nil && openInSt.adding {
			return strings.TrimSpace(openInSt.draftName) != "" || strings.TrimSpace(openInSt.draftPath) != ""
		}
	}
	return false
}

// requestCloseSettingsSheet 关闭面板前检查未保存草稿；无修改直接关闭，有修改弹窗确认放弃。
func requestCloseSettingsSheet(st *SettingsState) {
	if st == nil {
		return
	}
	if !settingsSheetHasUnsavedChanges(st) {
		closeSettingsSheet(st)
		return
	}
	st.mu.Lock()
	st.sheetDiscardConfirmOpen = true
	st.mu.Unlock()
	st.invalidate()
}

func discardSettingsSheetDrafts(st *SettingsState, sheetID string) {
	if st == nil || sheetID == "" {
		return
	}
	st.mu.Lock()
	switch sheetID {
	case "provider":
		st.presets.editingID = ""
		st.presets.baseURLDraft = ""
		st.presets.modelDraft = ""
		st.presets.apiKeyDraft = ""
		st.presets.saveErr = ""
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeCustom {
			closeCustomEndpointForm(st)
			st.endpoints.deleteConfirmID = ""
		}
	case "provider-add":
		st.presets.addType = 0
		st.presets.addPresetID = ""
		st.presets.baseURLDraft = ""
		st.presets.modelDraft = ""
		st.presets.apiKeyDraft = ""
		st.presets.saveErr = ""
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeCustom {
			closeCustomEndpointForm(st)
		}
	case "magpie-gateway", "magpie-personas":
		if st.endpoints.editing && st.endpoints.editScope == endpointFormScopeMagpie {
			closeCustomEndpointForm(st)
			st.endpoints.deleteConfirmID = ""
		}
	case "open-in":
		if st.openInPage != nil {
			st.openInPage.adding = false
			st.openInPage.draftName = ""
			st.openInPage.draftPath = ""
			st.openInPage.err = ""
		}
	}
	mcpSt := st.mcpPage
	catSt := st.mcpCatalogPage
	st.mu.Unlock()

	if (sheetID == "mcp-detail" || sheetID == "mcp-add") && mcpSt != nil {
		mcpSt.mu.Lock()
		mcpSt.isFormOpen = false
		mcpSt.formError = ""
		mcpSt.editingServer = ""
		mcpSt.editingScope = ""
		mcpSt.nameInput = ""
		mcpSt.transportInput = ""
		mcpSt.commandInput = ""
		mcpSt.argsInput = ""
		mcpSt.urlInput = ""
		mcpSt.envInput = ""
		mcpSt.headersInput = ""
		mcpSt.editBaseName = ""
		mcpSt.editBaseTransport = ""
		mcpSt.editBaseCommand = ""
		mcpSt.editBaseArgs = ""
		mcpSt.editBaseURL = ""
		mcpSt.editBaseEnv = ""
		mcpSt.editBaseHeaders = ""
		mcpSt.mu.Unlock()
	}
	if sheetID == "mcp-add" && catSt != nil {
		catSt.mu.Lock()
		catSt.dirty = false
		catSt.openEntry = ""
		clear(catSt.errs)
		clear(catSt.values)
		catSt.mu.Unlock()
	}
}

func renderSettingsSheetDiscardConfirm(st *SettingsState) {
	if st == nil {
		return
	}
	confirmOpen := ui.NewMemo(func() bool {
		st.domainSignal(settingsDomainShell).Get()
		st.mu.Lock()
		open := st.sheetDiscardConfirmOpen && st.openSheet != ""
		st.mu.Unlock()
		return open
	})
	confirmOpenSig := ui.NewSignal(confirmOpen.Peek())
	ui.Watch(confirmOpen.Get, func(open, _ bool) {
		confirmOpenSig.Set(open)
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          "modal-drag-settings-sheet-discard",
		Open:         confirmOpenSig,
		Tone:         ConfirmDanger,
		Title:        locale.T("setCoreDiscardChangesTitle"),
		Body:         locale.T("setCoreDiscardChangesBody"),
		ConfirmLabel: locale.T("setCoreDiscard"),
		CancelLabel:  locale.T("setCoreKeepEditing"),
		OnCancel: func() {
			confirmOpenSig.Set(false)
			st.mu.Lock()
			st.sheetDiscardConfirmOpen = false
			st.mu.Unlock()
			st.invalidate()
		},
		OnConfirm: func() {
			confirmOpenSig.Set(false)
			closeSettingsSheet(st)
		},
	})
}

// closeSettingsSheet 关闭面板，清空跳转行，并把高亮交还给打开面板的那一行。
func closeSettingsSheet(st *SettingsState) {
	st.mu.Lock()
	sourceKey := st.sheetSourceRow
	sheetID := st.openSheet
	changed := st.openSheet != "" || st.sheetJumpRow != "" || sourceKey != "" || st.sheetDiscardConfirmOpen
	st.openSheet = ""
	st.sheetJumpRow = ""
	st.sheetSourceRow = ""
	st.sheetDiscardConfirmOpen = false
	if sourceKey != "" {
		st.highlightItemID = sourceKey
		st.highlightStartedAt = time.Now()
	}
	st.mu.Unlock()
	if sheetID == "provider" {
		st.flushTextSave(true)
	}
	discardSettingsSheetDrafts(st, sheetID)
	if sheetID != "" {
		modalDragReset("settings-sheet-" + sheetID)
	}
	if !changed {
		return
	}
	if sourceKey != "" {
		// 同一行重复回焦时也要重播描边脉冲；到期后叫醒界面一次把高亮清掉。
		settingsRowFocus.pulseSeq++
		time.AfterFunc(settingsItemHighlightDuration, st.invalidateIfBound)
	}
	st.invalidate()
}

// resetSettingsTreePage 恢复本页默认值：跳过锁定行，写回一次盘。
func resetSettingsTreePage(st *SettingsState, p settingsPage) {
	var controls []settingResettable
	for _, section := range p.Sections {
		if !settingsSectionVisible(st, section) {
			continue
		}
		for _, s := range section.Rows {
			if !settingVisible(st, s) || settingRowLocked(st, s) {
				continue
			}
			if r, ok := s.Control.(settingResettable); ok {
				controls = append(controls, r)
			}
		}
	}
	if len(controls) == 0 {
		return
	}

	// 与现有页面一致：改 cfg 同时持 mu 与 cfgMu（顺序 mu → cfgMu），save 在锁外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	for _, r := range controls {
		r.reset(&st.cfg)
	}
	st.resyncTextDraftsLocked()
	var loadErr error
	if p.ID == "workbench" && !settingRowLocked(st, setting{ID: "row-global-instructions"}) {
		loadErr = st.loadGlobalInstructions()
	}
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.save()
	if loadErr != nil {
		st.noteError(loadErr.Error())
	}
	st.invalidate()
}

// serializeVisibleSettingsTree 序列化指定状态下可见的页面与面板行。
func serializeVisibleSettingsTree(st *SettingsState, pages []settingsPage, sheets []settingsSheet) string {
	if st == nil {
		panic("serializeVisibleSettingsTree requires a non-nil state")
	}
	filter := func(sections []settingsSection, inSheet bool) []settingsSection {
		var result []settingsSection
		for _, section := range sections {
			section.Rows = visibleSettingsRows(st, section, inSheet)
			if len(section.Rows) > 0 {
				result = append(result, section)
			}
		}
		return result
	}
	filteredPages := append([]settingsPage(nil), pages...)
	for i := range filteredPages {
		filteredPages[i].Sections = filter(filteredPages[i].Sections, false)
	}
	filteredSheets := append([]settingsSheet(nil), sheets...)
	for i := range filteredSheets {
		filteredSheets[i].Sections = filter(filteredSheets[i].Sections, true)
	}
	return serializeSettingsTree(filteredPages, filteredSheets)
}

// serializeSettingsTree 把页面树的完整声明序列化成文本，供快照测试比较。
func serializeSettingsTree(pages []settingsPage, sheets []settingsSheet) string {
	var b strings.Builder
	b.WriteString("# settings tree\n")
	for _, p := range pages {
		fmt.Fprintf(&b, "page %s\n", p.ID)
		for _, section := range p.Sections {
			fmt.Fprintf(&b, "section %s %s\n", section.ID, section.resolvedTitle())
			for _, s := range section.Rows {
				s = s.resolved()
				fmt.Fprintf(&b, "row %s %s\n", s.ID, s.Title)
			}
		}
	}
	for _, sh := range sheets {
		fmt.Fprintf(&b, "sheet %s %s\n", sh.ID, sh.resolvedTitle())
		for _, section := range sh.Sections {
			fmt.Fprintf(&b, "section %s %s\n", section.ID, section.resolvedTitle())
			for _, s := range section.Rows {
				s = s.resolved()
				fmt.Fprintf(&b, "row %s %s\n", s.ID, s.Title)
			}
		}
	}
	return b.String()
}
