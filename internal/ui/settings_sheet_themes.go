package mcodeui

import (
	"errors"
	"fmt"
	"math"
	"os"

	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

var sheetThemes = settingsSheet{
	ID: "themes", Title: "主题", TitleKey: "setCoreSheetThemes", Body: renderThemesSheet, Footer: func(st *SettingsState) { renderThemeActions(st, getThemesSheetState(st)) },
	Sections: []settingsSection{{ID: "themes.editor", Rows: []setting{{ID: "block-themes", Control: customFullWidth(renderThemesSheet)}}}},
}

var themeFontTitleKeys = []string{
	"setCoreThemeFontSidebar",
	"setCoreThemeFontConversation",
	"setCoreThemeFontInterface",
	"setCoreThemeFontCode",
	"setCoreThemeFontTerminal",
	"setCoreThemeFontEditor",
}

func init() { settingsTreeSheetDefs = append(settingsTreeSheetDefs, sheetThemes) }

type themesSheetState struct {
	editingID    string
	menuOpen     bool
	piMenuOpen   bool
	piThemes     []piThemeFile
	confirm      string
	confirmID    string
	message      string
	messageUntil time.Time
	copiedUntil  time.Time
	// fileImportFailed 由后台 goroutine 置位，渲染时消费并显示失败提示。
	fileImportFailed int32
	// pendingFileTheme 只跨线程传递已解析的主题。
	pendingFileTheme atomic.Value
	names            map[string]*themeNameDraft
	colors           map[string]*s.Color
	fonts            map[string]*float64
	// colorOpen 以「主题/颜色行序号」为地址：同一标题跨两组出现时各自有独立开关，面板 key 也随之唯一。
	colorOpen map[string]*bool
}

type themeNameDraft struct {
	name, synced string
	focused      bool
}

func getThemesSheetState(st *SettingsState) *themesSheetState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.themesPage == nil {
		st.themesPage = &themesSheetState{
			names: make(map[string]*themeNameDraft), colors: make(map[string]*s.Color), fonts: make(map[string]*float64), colorOpen: make(map[string]*bool),
		}
	}
	return st.themesPage
}

// mutateTheme 保持与设置页相同的锁顺序；连续颜色改动共用文本防抖与关闭时强制保存。
func mutateTheme(st *SettingsState, write func(*config.AppearanceConfig)) {
	st.mu.Lock()
	st.cfgMu.Lock()
	write(&st.cfg.Appearance)
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.noteTextEdit()
	st.invalidate()
}

func formatThemeColor(color s.Color) string {
	if color.A == 255 {
		return fmt.Sprintf("#%02X%02X%02X", color.R, color.G, color.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", color.R, color.G, color.B, color.A)
}

// themeFileSizeLimit 是“从文件导入”允许的最大文件大小，避免误选二进制或超大文件。
const themeFileSizeLimit = 1 << 20

// pickThemeFileDialog 唤起系统文件选择器并返回所选主题文件路径；取消时 ok 为 false。测试可替换。
var pickThemeFileDialog = func() (string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: locale.T("setCoreThemePickFileTitle")})
	if err != nil {
		return "", false, err
	}
	if len(paths) == 0 {
		return "", false, nil
	}
	return paths[0], true, nil
}

// importSheetThemeFromFile 在后台 goroutine 里选文件、读取并解析；不写 Appearance，主题只在主线程写入。取消不提示。
func importSheetThemeFromFile(st *SettingsState, page *themesSheetState) {
	picker := pickThemeFileDialog
	if picker == nil {
		picker = func() (string, bool, error) {
			return "", false, errors.New(locale.T("setCoreThemeFilePickerUnavailable"))
		}
	}
	go func() {
		fail := func() {
			atomic.StoreInt32(&page.fileImportFailed, 1)
			st.invalidate()
		}
		path, ok, err := picker()
		if !ok && err == nil {
			return
		}
		if err != nil {
			fail()
			return
		}
		info, err := os.Stat(path)
		if err != nil || info.Size() > themeFileSizeLimit {
			fail()
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			fail()
			return
		}

		theme, err := config.ParseThemeTransfer(data)
		if err != nil {
			fail()
			return
		}
		page.pendingFileTheme.Store(&theme)
		st.invalidate()
	}()
}

func addSheetTheme(st *SettingsState, page *themesSheetState) {
	mutateTheme(st, func(a *config.AppearanceConfig) {
		if theme, ok := a.AddTheme(page.editingID); ok {
			page.editingID = theme.ID
		}
	})
}

func importSheetTheme(st *SettingsState, page *themesSheetState, data string) bool {
	var id string
	mutateTheme(st, func(a *config.AppearanceConfig) {
		id, _ = applyImportedTheme(a, data)
	})
	ok := id != ""
	if ok {
		page.editingID = id
	}
	return ok
}

func applyImportedTheme(a *config.AppearanceConfig, data string) (string, bool) {
	theme, err := a.ImportTheme([]byte(data))
	if err != nil {
		return "", false
	}
	return theme.ID, true
}

func themesPage(st *SettingsState) *themesSheetState {
	c := ui.Current()
	page := getThemesSheetState(st)
	// 文件导入的 atomic 标记与待应用主题在主线程消费。
	if atomic.CompareAndSwapInt32(&page.fileImportFailed, 1, 0) {
		page.message = locale.T("setCoreThemeImportFailed")
		page.messageUntil = c.Now().Add(2 * time.Second)
	}
	if pending, _ := page.pendingFileTheme.Load().(*config.ThemeDef); pending != nil {
		page.pendingFileTheme.Store((*config.ThemeDef)(nil))
		mutateTheme(st, func(a *config.AppearanceConfig) {
			theme := a.AddThemeTransfer(*pending)
			page.editingID = theme.ID
		})
	}
	if _, ok := st.cfg.Appearance.ThemeByID(page.editingID); !ok {
		page.editingID = st.cfg.Appearance.ActiveThemeID(isDark())
	}
	return page
}

func renderThemeTiles(st *SettingsState, page *themesSheetState) {
	c := ui.Current()
	ui.Row().Key("theme-list").Style(ui.Style{Width: s.Fill, Gap: Space3, Wrap: true, Align: s.Start}).Children(func() {
		ids := builtinThemeOrder()
		for _, theme := range st.cfg.Appearance.Themes {
			if !config.IsBuiltinTheme(theme.ID) {
				ids = append(ids, theme.ID)
			}
		}
		for _, id := range ids {
			renderThemeListItem(st, page, id)
		}
		// 两个菜单共用 trigger 作锚点，不能同时打开（mygo#2634）
		trigger := ui.ButtonBase().Key("theme-add-menu").Label(locale.T("setCoreThemeAddMenu")).Style(ui.Style{Radius: RadiusMD, Cursor: s.CursorPointer}).OnClick(func() { page.menuOpen = true; page.piMenuOpen = false })
		// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
		if trigger.Hovered() {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			trigger.Background(ThemeHover())
		}
		focusRing(trigger)
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(trigger, "button-press-scale", trigger.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		trigger.Scale(scale, scale)
		trigger.Children(func() {
			ui.Box().Style(ui.Style{Width: s.Px(settingsPreviewTileW), Height: s.Px(settingsPreviewTileH), Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder(), Align: s.Center, Justify: s.Center}).Children(func() { ui.Text("+").Style(ui.Style{FontSize: uiFont(TypeHeading), TextColor: ThemeSecondaryText()}) })
		})
		PopoverCard(trigger, PopoverProps{Key: "theme-add-popover", Open: &page.menuOpen}, func() {
			Button(ButtonOpts{Key: "theme-add", Text: locale.T("setCoreThemeAddNew"), Variant: ButtonGhost, OnClick: func() { page.menuOpen = false; addSheetTheme(st, page) }})
			Button(ButtonOpts{Key: "theme-import", Text: locale.T("setCoreThemeImportClipboard"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				if !importSheetTheme(st, page, mygo.Clipboard.ReadText()) {
					page.message = locale.T("setCoreThemeImportFailed")
					page.messageUntil = c.Now().Add(2 * time.Second)
				} else {
					page.message = ""
				}
			}})
			Button(ButtonOpts{Key: "theme-import-file", Text: locale.T("setCoreThemeImportFile"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				importSheetThemeFromFile(st, page)
			}})
			Button(ButtonOpts{Key: "theme-import-pi", Text: locale.T("setCoreThemeImportPi"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				page.piThemes = listPiThemeFiles()
				page.piMenuOpen = true
			}})
		})
		PopoverCard(trigger, PopoverProps{Key: "theme-import-pi-popover", Open: &page.piMenuOpen}, func() {
			if len(page.piThemes) == 0 {
				Button(ButtonOpts{Key: "theme-pi-empty", Text: locale.T("setCoreThemePiEmpty"), Variant: ButtonGhost, Disabled: true})
				return
			}
			for _, item := range page.piThemes {
				item := item
				Button(ButtonOpts{Key: "theme-pi-file-" + item.path, Text: item.name, Variant: ButtonGhost, OnClick: func() {
					page.piMenuOpen = false
					if !importPiThemeFile(st, page, item.path) {
						page.message = locale.T("setCoreThemeImportFailed")
						page.messageUntil = c.Now().Add(2 * time.Second)
					} else {
						page.message = ""
					}
				}})
			}
		})
	})
}

func renderThemesSheet(st *SettingsState) {
	page := themesPage(st)
	id := page.editingID

	ui.Column().Key("themes-editor").Style(ui.Style{Width: s.Fill, Gap: settingsSectionGap}).Children(func() {
		renderThemeTiles(st, page)
		if !config.IsBuiltinTheme(id) {
			renderSettingsSection("theme-name-section", "", func() {
				renderSettingRow("row-theme-name", locale.T("setCoreThemeRowName"), func() { renderThemeName(st, page, id) })
			})
		}
		for _, section := range colorSections {
			renderSettingsSection("theme-section-"+section.title, locale.T(section.titleKey), func() {
				renderColorSectionRows(st, page, id, section)
				if section.title == "强调" {
					renderSettingsDivider("theme-divider-system")
					renderSettingRow("row-theme-accent-system", locale.T("commonSystem"), func() {
						theme, _ := st.cfg.Appearance.ThemeByID(id)
						follows := theme.Colors["accent"] == config.ThemeAccentSystem
						Switch("theme-accent-system", &follows, locale.T("setCoreThemeAccentSystemA11y"), func(on bool) {
							mutateTheme(st, func(a *config.AppearanceConfig) {
								if on {
									_ = a.SetThemeColor(id, "accent", config.ThemeAccentSystem)
								} else {
									a.ResetThemeColor(id, "accent")
								}
							})
						})
					})
				}
			})
		}
		renderSettingsSection("theme-fonts", locale.T("setCoreThemeSecFontSize"), func() {
			for i, key := range config.ThemeFontKeys {
				if i > 0 {
					renderSettingsDivider("theme-font-divider-" + key)
				}
				title := locale.T(themeFontTitleKeys[i])
				renderSettingRow("row-theme-font-"+key, title, func() { renderThemeFont(st, page, id, key, title) })
			}
		})
	})
	renderThemeConfirm(st, page)
}

// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
func themeFeedbackFade() ui.ElementTransition {
	// TODO(mygo 1.0): ui.Motion is not in 1.0: see docs/ui/migration.md
	return motionTransition(ui.ElementTransition{Duration: DurFast, ExitDuration: DurFast, Enter: &ui.Motion{Opacity: 0}, Exit: &ui.Motion{Opacity: 0}})
}

func renderThemeListItem(st *SettingsState, page *themesSheetState, id string) {
	name := themeDisplayName(st.cfg.Appearance, id)
	palette := resolvePalette(st.cfg.Appearance, id)
	selected := page.editingID == id
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	button := ui.ButtonBase().Key("theme-list-" + id).Label(name).AccessSelected(selected).Style(ui.Style{Radius: RadiusMD, Cursor: s.CursorPointer}).OnClick(func() { page.editingID = id; st.invalidate() }).Transition(motionFeedback())
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if button.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		button.Background(ThemeHover())
	}
	focusRing(button)
	button.Children(func() {
		ui.Column().Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
			tile := ui.Box().Key("theme-preview-" + id).Style(ui.Style{Width: s.Px(settingsPreviewTileW), Height: s.Px(settingsPreviewTileH), Radius: RadiusMD, Background: palette.Canvas, BorderWidth: Hairline, BorderColor: ThemeBorder(), Padding: s.Pad(Space2)})
			if selected {
				// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				tile.Border(settingsSelectedBorder, ThemeAccent())
			}
			tile.Children(func() {
				ui.Column().Style(ui.Style{Width: s.Fill, Height: s.Fill, Radius: RadiusSM, Background: palette.Card, Padding: s.Pad(Space2), Gap: Space1}).Children(func() {
					ui.Row().Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
						ui.Box().Style(ui.Style{Width: s.Px(Space2), Height: s.Px(Space2), Radius: RadiusPill, Background: palette.Accent})
						ui.Box().Style(ui.Style{Width: s.Px(Space7), Height: s.Px(Space0), Background: palette.Text})
					})
					ui.Box().Style(ui.Style{Width: s.Px(Space8), Height: s.Px(Space0), Background: palette.TextSecondary})
				})
			})
			ui.Text(name).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
		})
	})
}

func renderThemeName(st *SettingsState, page *themesSheetState, id string) {
	theme, _ := st.cfg.Appearance.ThemeByID(id)
	draft := page.names[id]
	if draft == nil {
		draft = &themeNameDraft{name: theme.Name, synced: theme.Name}
		page.names[id] = draft
	}
	if draft.synced != theme.Name {
		draft.name = theme.Name
		draft.synced = theme.Name
	}
	submit := func(string) {
		name := strings.TrimSpace(draft.name)
		if name == "" {
			draft.name = theme.Name
			return
		}
		if name != theme.Name {
			mutateTheme(st, func(a *config.AppearanceConfig) { a.RenameTheme(id, name) })
		}
	}
	TextField(TextFieldProps{Key: "theme-name-" + id, Value: &draft.name, Label: locale.T("setCoreThemeNameLabel"), OnChange: func(v string) { draft.name = v }, OnSubmit: submit, OnFocusChange: func(focused bool) {
		if draft.focused && !focused {
			submit(draft.name)
		}
		draft.focused = focused
	}})
}

func renderThemeFont(st *SettingsState, page *themesSheetState, id, key, title string) {
	value := st.cfg.Appearance.ThemeFonts(id)[key]
	lower, upper, _, _ := config.ThemeFontRange(key)
	theme, _ := st.cfg.Appearance.ThemeByID(id)
	_, changed := theme.Fonts[key]
	renderThemeReset("theme-reset-font-"+key, title, changed, func() { mutateTheme(st, func(a *config.AppearanceConfig) { a.ResetThemeFont(id, key) }) })

	valueKey := id + "/" + key
	input := page.fonts[valueKey]
	if input == nil {
		input = new(float64)
		page.fonts[valueKey] = input
	}
	*input = float64(value)
	if settingsSlider("theme-font-"+key, input, float64(lower), float64(upper), locale.T("setCoreThemeFontSliderLabel", "title", title)) {
		next := int(math.Round(*input))
		mutateTheme(st, func(a *config.AppearanceConfig) { _ = a.SetThemeFont(id, key, next) })
	}
	label := fmt.Sprintf("%d pt", value)
	if config.IsThemeScaleFont(key) {
		label = fmt.Sprintf("%d%%", value)
	}
	ui.Text(label).Style(ui.Style{MinWidth: s.Px(settingsPreviewTileW), FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
}

func renderThemeReset(key, title string, changed bool, reset func()) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !changed {
		ui.Box().Key(key + "-spacer").Style(ui.Style{Width: s.Px(Space6), Height: s.Px(Space6), NoShrink: true})
		return
	}
	// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
	IconButton(IconButtonProps{Key: key, Icon: IconRefreshCw(), Label: locale.T("setCoreThemeResetItem", "title", title), Tooltip: locale.T("setCoreThemeReset"), Size: Space6, Variant: ButtonGhost, OnClick: reset}).Transition(themeFeedbackFade())
}

func renderThemeActions(st *SettingsState, page *themesSheetState) {
	c := ui.Current()
	id := page.editingID
	theme, _ := st.cfg.Appearance.ThemeByID(id)
	ui.Row().Key("theme-actions").Style(ui.Style{Grow: 1, Gap: Space2, Wrap: true}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if page.message != "" && c.Now().Before(page.messageUntil) {
			// TODO(mygo 1.0): transitions are Style's Transition (a *ui.Transition), Enter and Exit in 1.0
			ui.Text(page.message).Key("theme-import-error").Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()}).Transition(themeFeedbackFade())
			c.After(page.messageUntil.Sub(c.Now()))
		}
		if !config.IsBuiltinTheme(id) {
			Button(ButtonOpts{Key: "theme-delete", Text: locale.T("setCoreThemeDelete"), Variant: ButtonDanger, OnClick: func() { page.confirm = "delete"; page.confirmID = id }})
		}
		ui.Spacer()
		exportLabel := locale.T("setCoreThemeExport")
		if c.Now().Before(page.copiedUntil) {
			exportLabel = locale.T("commonCopied")
			c.After(page.copiedUntil.Sub(c.Now()))
		}
		Button(ButtonOpts{Key: "theme-export", Text: exportLabel, Variant: ButtonSecondary, OnClick: func() {
			if data, err := st.cfg.Appearance.ExportTheme(id); err == nil {
				c.WriteClipboard(string(data))
				page.copiedUntil = c.Now().Add(2 * time.Second)
			}
		}})
		Button(ButtonOpts{Key: "theme-reset", Text: locale.T("setCoreThemeResetAll"), Variant: ButtonSecondary, Disabled: len(theme.Colors) == 0 && len(theme.Fonts) == 0, OnClick: func() { page.confirm = "reset"; page.confirmID = id }})

	})
}

func renderThemeConfirm(st *SettingsState, page *themesSheetState) {
	deleting := page.confirm == "delete"
	tone := ConfirmDanger
	cancelAutoFocus := false
	title := locale.T("setCoreThemeResetAll")
	body := locale.T("setCoreThemeResetConfirmBody")
	label := locale.T("setCoreThemeReset")
	if deleting {
		title = locale.T("setCoreThemeDelete")
		body = locale.T("setCoreThemeDeleteConfirmBody")
		label = locale.T("commonDelete")
		cancelAutoFocus = true
	}
	RenderConfirmDialog(ConfirmDialog{Key: "theme-confirm", Open: page.confirm != "", Tone: tone, CancelAutoFocus: cancelAutoFocus, Title: title, Body: body, ConfirmLabel: label, OnCancel: func() { page.confirm = "" }, OnConfirm: func() {
		id := page.confirmID
		mutateTheme(st, func(a *config.AppearanceConfig) {
			if deleting {
				a.RemoveTheme(id)
				page.editingID = a.ActiveThemeID(isDark())
			} else {
				a.ResetTheme(id)
			}
		})
		page.confirm = ""
	}})
}
