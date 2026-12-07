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
	Sections: []settingsSection{{ID: "themes.editor", Rows: []setting{{ID: "block-themes", Control: customFullWidth(func(st *SettingsState) { renderThemesSheet(st) })}}}},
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
	fonts            map[string]*ui.Signal[float64]
	// colorOpen 以「主题/颜色行序号」为地址：同一标题跨两组出现时各自有独立开关，面板 key 也随之唯一。
	colorOpen     map[string]*bool
	menuOpenSig   *ui.Signal[bool]
	piMenuOpenSig *ui.Signal[bool]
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
			names: make(map[string]*themeNameDraft), colors: make(map[string]*s.Color), fonts: make(map[string]*ui.Signal[float64]), colorOpen: make(map[string]*bool),
			menuOpenSig: ui.NewSignal(false), piMenuOpenSig: ui.NewSignal(false),
		}
	}
	if st.themesPage.menuOpenSig == nil {
		st.themesPage.menuOpenSig = ui.NewSignal(st.themesPage.menuOpen)
	}
	if st.themesPage.piMenuOpenSig == nil {
		st.themesPage.piMenuOpenSig = ui.NewSignal(st.themesPage.piMenuOpen)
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
	st.publish(settingsDomainPage, settingsDomainCfg)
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
			st.publish(settingsDomainPage)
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
		st.publish(settingsDomainPage)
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

func syncThemesPage(c *ui.Context, st *SettingsState, page *themesSheetState) {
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
}

func renderThemeTiles(st *SettingsState, page *themesSheetState) {
	c := ui.Current()
	ui.Watch(page.menuOpenSig.Get, func(v, _ bool) { page.menuOpen = v })
	ui.Watch(page.piMenuOpenSig.Get, func(v, _ bool) { page.piMenuOpen = v })
	type themeTileKey struct {
		id       string
		name     string
		selected bool
		colors   [5]s.Color
	}
	tileItems := func() []themeTileKey {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		ids := builtinThemeOrder()
		for _, theme := range st.cfg.Appearance.Themes {
			if !config.IsBuiltinTheme(theme.ID) {
				ids = append(ids, theme.ID)
			}
		}
		out := make([]themeTileKey, 0, len(ids))
		for _, id := range ids {
			p := resolvePalette(st.cfg.Appearance, id)
			out = append(out, themeTileKey{
				id:       id,
				name:     themeDisplayName(st.cfg.Appearance, id),
				selected: page.editingID == id,
				colors:   [5]s.Color{p.Canvas, p.Card, p.Accent, p.Text, p.TextSecondary},
			})
		}
		return out
	}
	ui.Row().Key("theme-list").Style(s.Width(s.Fill), s.Gap(Space3), s.Wrap(true), s.Align(s.Start)).Children(func() {
		ui.For(tileItems, func(it themeTileKey) themeTileKey { return it }, func(it themeTileKey) {
			renderThemeListItem(st, page, it.id)
		})
		// 两个菜单共用 trigger 作锚点，不能同时打开（mygo#2634）
		trigger := ui.ButtonBase().Key("theme-add-menu").
			Label(locale.T("setCoreThemeAddMenu")).
			Style(
				s.Radius(RadiusMD),
				s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
				s.Pressed(s.Scale(buttonPressScale)), motionPressScale(false),
			).
			OnClick(func() {
				page.menuOpen = true
				page.piMenuOpen = false
				page.menuOpenSig.Set(true)
				page.piMenuOpenSig.Set(false)
			})
		focusRing(trigger)
		trigger.Children(func() {
			ui.Box().Style(s.Width(settingsPreviewTileW), s.Height(settingsPreviewTileH), s.Radius(RadiusMD), s.BorderWidth(Hairline), s.BorderColor(s.Palette.Border), s.Align(s.Center), s.Justify(s.Center)).Children(func() { ui.Text("+").Style(s.FontSize(uiFontBind(TypeHeading)), s.TextColor(s.Palette.TextMuted)) })
		})
		PopoverCard(trigger, PopoverProps{Key: "theme-add-popover", Open: page.menuOpenSig}, func() {
			Button(ButtonOpts{Key: "theme-add", Text: locale.T("setCoreThemeAddNew"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				page.menuOpenSig.Set(false)
				addSheetTheme(st, page)
			}})
			Button(ButtonOpts{Key: "theme-import", Text: locale.T("setCoreThemeImportClipboard"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				page.menuOpenSig.Set(false)
				if !importSheetTheme(st, page, mygo.Clipboard.ReadText()) {
					page.message = locale.T("setCoreThemeImportFailed")
					page.messageUntil = c.Now().Add(2 * time.Second)
					c.After(2*time.Second, func() { st.publish(settingsDomainPage) })
					st.publish(settingsDomainPage)
				} else {
					page.message = ""
					st.publish(settingsDomainPage)
				}
			}})
			Button(ButtonOpts{Key: "theme-import-file", Text: locale.T("setCoreThemeImportFile"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				page.menuOpenSig.Set(false)
				importSheetThemeFromFile(st, page)
			}})
			Button(ButtonOpts{Key: "theme-import-pi", Text: locale.T("setCoreThemeImportPi"), Variant: ButtonGhost, OnClick: func() {
				page.menuOpen = false
				page.menuOpenSig.Set(false)
				page.piThemes = listPiThemeFiles()
				page.piMenuOpen = true
				page.piMenuOpenSig.Set(true)
				st.publish(settingsDomainPage)
			}})
		})
		PopoverCard(trigger, PopoverProps{Key: "theme-import-pi-popover", Open: page.piMenuOpenSig}, func() {
			piList := func() []piThemeFile {
				st.domainSignal(settingsDomainPage).Get()
				return append([]piThemeFile(nil), page.piThemes...)
			}
			ui.Show(func() bool { return len(piList()) == 0 }, func() {
				Button(ButtonOpts{Key: "theme-pi-empty", Text: locale.T("setCoreThemePiEmpty"), Variant: ButtonGhost, Disabled: func() bool { return true }})
			}, func() {
				ui.For(piList, func(it piThemeFile) string { return it.path }, func(item piThemeFile) {
					Button(ButtonOpts{Key: "theme-pi-file-" + item.path, Text: item.name, Variant: ButtonGhost, OnClick: func() {
						page.piMenuOpen = false
						page.piMenuOpenSig.Set(false)
						if !importPiThemeFile(st, page, item.path) {
							page.message = locale.T("setCoreThemeImportFailed")
							page.messageUntil = c.Now().Add(2 * time.Second)
							c.After(2*time.Second, func() { st.publish(settingsDomainPage) })
							st.publish(settingsDomainPage)
						} else {
							page.message = ""
							st.publish(settingsDomainPage)
						}
					}})
				})
			})
		})
	})
}

func renderThemesSheet(st *SettingsState) {
	c := ui.Current()
	st.bindUI(c)
	page := getThemesSheetState(st)
	editingID := ui.NewSignal(page.editingID)
	ui.Watch(func() [2]uint64 {
		return [2]uint64{st.domainSignal(settingsDomainPage).Get(), st.domainSignal(settingsDomainCfg).Get()}
	}, func(_, _ [2]uint64) {
		syncThemesPage(c, st, page)
		editingID.Set(page.editingID)
	})

	ui.Column().Key("themes-editor").Style(s.Width(s.Fill), s.Gap(settingsSectionGap)).Children(func() {
		renderThemeTiles(st, page)
		ui.DynamicOn(editingID.Get, func(id string) {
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
							followsSig := ui.NewSignal(theme.Colors["accent"] == config.ThemeAccentSystem)
							updatingFromCfg := false
							ui.Watch(func() bool {
								st.domainSignal(settingsDomainPage).Get()
								st.domainSignal(settingsDomainCfg).Get()
								t, _ := st.cfg.Appearance.ThemeByID(id)
								return t.Colors["accent"] == config.ThemeAccentSystem
							}, func(v, _ bool) {
								if followsSig.Peek() != v {
									updatingFromCfg = true
									followsSig.Set(v)
									updatingFromCfg = false
								}
							})
							Switch("theme-accent-system", followsSig, locale.T("setCoreThemeAccentSystemA11y"), func(on bool) {
								if updatingFromCfg {
									return
								}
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
	})
	ui.DynamicOn(func() string {
		st.domainSignal(settingsDomainPage).Get()
		return page.confirm
	}, func(_ string) {
		renderThemeConfirm(st, page)
	})
}

var themeFeedbackFadeStyle = s.Of(
	ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Duration: DurFast, Ease: EaseOut},
		Opacity:      true,
		ExitDuration: DurFast,
		ExitEase:     EaseOut,
	}),
	s.Enter(s.Opacity(0)),
	s.Exit(s.Opacity(0)),
)

func themeFeedbackFade() s.Attr {
	return motionStyle(themeFeedbackFadeStyle)
}

func renderThemeListItem(st *SettingsState, page *themesSheetState, id string) {
	name := themeDisplayName(st.cfg.Appearance, id)
	palette := resolvePalette(st.cfg.Appearance, id)
	selected := page.editingID == id
	button := ui.ButtonBase().Key("theme-list-"+id).Label(name).Checked(selected).
		Style(
			s.Radius(RadiusMD),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.Text.Alpha(0.08))), motionFeedback(),
		).
		OnClick(func() { page.editingID = id; st.publish(settingsDomainPage) })
	focusRing(button)
	button.Children(func() {
		ui.Column().Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
			tileStyle := s.Of(s.Width(settingsPreviewTileW), s.Height(settingsPreviewTileH), s.Radius(RadiusMD), s.Background(palette.Canvas), s.BorderWidth(Hairline), s.BorderColor(s.Palette.Border), s.Padding(Space2))
			if selected {
				tileStyle = s.Of(tileStyle, s.BorderWidth(settingsSelectedBorder))
				tileStyle = s.Of(tileStyle, s.BorderColor(s.Palette.Accent))
			}
			tile := ui.Box().Key("theme-preview-" + id).Style(tileStyle)
			tile.Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Radius(RadiusSM), s.Background(palette.Card), s.Padding(Space2), s.Gap(Space1)).Children(func() {
					ui.Row().Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill), s.Background(palette.Accent))
						ui.Box().Style(s.Width(Space7), s.Height(Space0), s.Background(palette.Text))
					})
					ui.Box().Style(s.Width(Space8), s.Height(Space0), s.Background(palette.TextSecondary))
				})
			})
			ui.Text(name).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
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
	nameSig := ui.NewSignal(draft.name)
	submit := func(string) {
		name := strings.TrimSpace(draft.name)
		if name == "" {
			draft.name = theme.Name
			nameSig.Set(theme.Name)
			return
		}
		if name != theme.Name {
			mutateTheme(st, func(a *config.AppearanceConfig) { a.RenameTheme(id, name) })
		}
	}
	TextField(TextFieldProps{Key: "theme-name-" + id, Value: nameSig, Label: locale.T("setCoreThemeNameLabel"), OnChange: func(v string) { draft.name = v }, OnSubmit: submit, OnFocusChange: func(focused bool) {
		if draft.focused && !focused {
			submit(draft.name)
		}
		draft.focused = focused
	}})
}

func renderThemeFont(st *SettingsState, page *themesSheetState, id, key, title string) {
	value := st.cfg.Appearance.ThemeFonts(id)[key]
	lower, upper, _, _ := config.ThemeFontRange(key)
	renderThemeReset("theme-reset-font-"+key, title, func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		theme, _ := st.cfg.Appearance.ThemeByID(id)
		_, changed := theme.Fonts[key]
		return changed
	}, func() { mutateTheme(st, func(a *config.AppearanceConfig) { a.ResetThemeFont(id, key) }) })

	valueKey := id + "/" + key
	valSig := page.fonts[valueKey]
	if valSig == nil {
		valSig = ui.NewSignal(float64(value))
		page.fonts[valueKey] = valSig
	}
	updatingFromCfg := false
	ui.Watch(func() float64 {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		return float64(st.cfg.Appearance.ThemeFonts(id)[key])
	}, func(v, _ float64) {
		if valSig.Peek() != v {
			updatingFromCfg = true
			valSig.Set(v)
			updatingFromCfg = false
		}
	})
	settingsSlider("theme-font-"+key, valSig, float64(lower), float64(upper), locale.T("setCoreThemeFontSliderLabel", "title", title), func(v float64) {
		if updatingFromCfg {
			return
		}
		next := int(math.Round(v))
		if next == st.cfg.Appearance.ThemeFonts(id)[key] {
			return
		}
		mutateTheme(st, func(a *config.AppearanceConfig) { _ = a.SetThemeFont(id, key, next) })
	})
	ui.Text(func() string {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		v := st.cfg.Appearance.ThemeFonts(id)[key]
		if config.IsThemeScaleFont(key) {
			return fmt.Sprintf("%d%%", v)
		}
		return fmt.Sprintf("%d pt", v)
	}).Style(s.MinWidth(settingsPreviewTileW), s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
}

func renderThemeReset(key, title string, changed func() bool, reset func()) {
	ui.Show(func() bool { return changed != nil && changed() }, func() {
		ui.Box().Key(key + "-wrap").Style(themeFeedbackFade()).Children(func() {
			IconButton(IconButtonProps{Key: key, Icon: IconRefreshCw(), Label: locale.T("setCoreThemeResetItem", "title", title), Tooltip: locale.T("setCoreThemeReset"), Size: Space6, Variant: ButtonGhost, OnClick: reset})
		})
	}, func() {
		ui.Box().Key(key+"-spacer").Style(s.Width(Space6), s.Height(Space6), s.NoShrink(true))
	})
}

func renderThemeActions(st *SettingsState, page *themesSheetState) {
	c := ui.Current()
	st.bindUI(c)
	hasError := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		return page.message != "" && c.Now().Before(page.messageUntil)
	}
	showDelete := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		return !config.IsBuiltinTheme(page.editingID)
	}
	isCopied := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		return c.Now().Before(page.copiedUntil)
	}
	ui.Row().Key("theme-actions").Style(s.Grow(1), s.Gap(Space2), s.Wrap(true)).Children(func() {
		ui.Show(hasError, func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainPage).Get()
				return page.message
			}).Key("theme-import-error").Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger), themeFeedbackFade())
		})
		ui.Show(showDelete, func() {
			Button(ButtonOpts{Key: "theme-delete", Text: locale.T("setCoreThemeDelete"), Variant: ButtonDanger, OnClick: func() {
				page.confirm = "delete"
				page.confirmID = page.editingID
				st.publish(settingsDomainPage)
			}})
		})
		ui.Spacer()
		ui.Show(isCopied, func() {
			Button(ButtonOpts{Key: "theme-export", Text: locale.T("commonCopied"), Variant: ButtonSecondary, OnClick: func() {
				id := page.editingID
				if data, err := st.cfg.Appearance.ExportTheme(id); err == nil {
					c.WriteClipboard(string(data))
					page.copiedUntil = c.Now().Add(2 * time.Second)
					c.After(2*time.Second, func() { st.publish(settingsDomainPage) })
					st.publish(settingsDomainPage)
				}
			}})
		}, func() {
			Button(ButtonOpts{Key: "theme-export", Text: locale.T("setCoreThemeExport"), Variant: ButtonSecondary, OnClick: func() {
				id := page.editingID
				if data, err := st.cfg.Appearance.ExportTheme(id); err == nil {
					c.WriteClipboard(string(data))
					page.copiedUntil = c.Now().Add(2 * time.Second)
					c.After(2*time.Second, func() { st.publish(settingsDomainPage) })
					st.publish(settingsDomainPage)
				}
			}})
		})
		Button(ButtonOpts{Key: "theme-reset", Text: locale.T("setCoreThemeResetAll"), Variant: ButtonSecondary, Disabled: func() bool {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			theme, _ := st.cfg.Appearance.ThemeByID(page.editingID)
			return len(theme.Colors) == 0 && len(theme.Fonts) == 0
		}, OnClick: func() {
			page.confirm = "reset"
			page.confirmID = page.editingID
			st.publish(settingsDomainPage)
		}})
	})
}

func renderThemeConfirm(st *SettingsState, page *themesSheetState) {
	if page.confirm == "" {
		modalDragReset("theme-confirm")
		return
	}
	openSig := ui.NewSignal(true)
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
	RenderConfirmDialog(ConfirmDialog{Key: "theme-confirm", Open: openSig, Tone: tone, CancelAutoFocus: cancelAutoFocus, Title: title, Body: body, ConfirmLabel: label, OnCancel: func() {
		openSig.Set(false)
		page.confirm = ""
		st.publish(settingsDomainPage)
	}, OnConfirm: func() {
		openSig.Set(false)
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
		st.publish(settingsDomainPage)
	}})
}
