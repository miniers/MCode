package mcodeui

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

func init() {
	sheetOpenIn.Footer = renderOpenInSheetFooter
}

// settingsPageOpenIn 是设置面板里「打开方式」所在页的导航 id；打开方式已并入「工作台」页，
// 页面注册与渲染分支见 settings.go。
const settingsPageOpenIn = "workbench"

// openInPageState 维护「打开方式」页的表单状态，只在 UI 线程读写。
type openInPageState struct {
	adding            bool
	draftName         string
	draftPath         string
	err               string
	pendingDelete     bool
	pendingDeleteIdx  int
	pendingDeleteName string
}

// getOpenInPageState 取该设置面板的「打开方式」表单状态；第一次访问时在 st.mu 下懒初始化。
func getOpenInPageState(st *SettingsState) *openInPageState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.openInPage == nil {
		st.openInPage = &openInPageState{}
	}
	return st.openInPage
}

// openInAppsDraft 返回配置里的打开方式列表；尚未配置时基于默认列表做一份草稿，方便直接编辑。
func (st *SettingsState) openInAppsDraft() []config.OpenInAppConfig {
	if len(st.cfg.Workbench.OpenInApps) == 0 {
		return config.DefaultOpenInApps()
	}
	apps := make([]config.OpenInAppConfig, len(st.cfg.Workbench.OpenInApps))
	copy(apps, st.cfg.Workbench.OpenInApps)
	return apps
}

// saveOpenInApps 写回打开方式列表并保存配置；列表清空时保存为空，恢复“未配置即默认”的行为。
// 保存失败时回滚内存中的列表并返回 false。
func (st *SettingsState) saveOpenInApps(apps []config.OpenInAppConfig) bool {
	// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 在两把锁之外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	oldApps := st.cfg.Workbench.OpenInApps
	st.cfg.Workbench.OpenInApps = apps
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !st.save() {
		st.mu.Lock()
		st.cfgMu.Lock()
		st.cfg.Workbench.OpenInApps = oldApps
		st.cfgMu.Unlock()
		st.mu.Unlock()
		return false
	}
	return true
}

// pickOpenInAppDialog 唤起系统原生选择器挑一个应用；测试中可替换。
var pickOpenInAppDialog = func() (string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:    locale.T("setExtOpenInChooseApp"),
		Multiple: false,
	})
	if err != nil || len(paths) == 0 {
		return "", false, err
	}
	return paths[0], true, nil
}

// openInAppPathSuffix 返回当前平台应用路径应有的后缀：macOS 是 .app，Windows 是 .exe。
func openInAppPathSuffix() string {
	if runtime.GOOS == "windows" {
		return ".exe"
	}
	return ".app"
}

// openInAppNameFromPath 从应用路径推断应用名：去掉平台对应的可执行文件后缀。
func openInAppNameFromPath(path string) string {
	return strings.TrimSuffix(filepath.Base(path), openInAppPathSuffix())
}

// openInAppPathPlaceholder 返回「应用路径」输入框的示例占位符。
func openInAppPathPlaceholder() string {
	if runtime.GOOS == "windows" {
		return `%LOCALAPPDATA%\Programs\cursor\Cursor.exe`
	}
	return "/Applications/Cursor.app"
}

// openInDefaultBundleID 为常见应用补一个默认的 Bundle ID，仅作记录，打开时仍以 AppPath 为准。
func openInDefaultBundleID(name, path string) string {
	lower := strings.ToLower(name + " " + path)
	switch {
	case strings.Contains(lower, "visual studio code"):
		return "com.microsoft.VSCode"
	case strings.Contains(lower, "cursor"):
		return "com.todesktop.230313mzl4w4u92"
	case strings.Contains(lower, "zed"):
		return "dev.zed.Zed"
	case strings.Contains(lower, "xcode"):
		return "com.apple.dt.Xcode"
	case strings.Contains(lower, "iterm"):
		return "com.googlecode.iterm2"
	case strings.Contains(lower, "qspace"):
		return "com.jinghaoshe.qspace.pro"
	}
	return ""
}

// openInIconButton 渲染打开方式行内的图标按钮：hover 时出现底色，danger 为 true 时用危险色。
func openInIconButton(key, label, tooltip string, icon *ui.SVG, danger bool, onClick func()) {
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(tooltip).
		Style(ui.Style{Width: s.Px(ControlSM), Height: s.Px(ControlSM), Radius: RadiusSM, Align: s.Center, Justify: s.Center, Cursor: s.CursorPointer})
	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		btn.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if btn.Hovered() {
		if danger {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeDanger().Alpha(0.12))
		} else {
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			btn.Background(ThemeHover())
		}
	}
	focusRing(btn)
	btn.OnClick(onClick)
	color := ThemePrimaryText().Alpha(0.70)
	if danger {
		color = ThemeDanger()
	}
	btn.Children(func() {
		ui.Icon(icon).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: color})
	})
}

func renderOpenInSheetFooter(st *SettingsState) {
	ui.Spacer()
	Button(ButtonOpts{
		Key:     "btn-openin-done",
		Text:    locale.T("commonDone"),
		Variant: ButtonPrimary,
		OnClick: func() { requestCloseSettingsSheet(st) },
	})
}

func renderPageOpenIn(st *SettingsState) {
	ps := getOpenInPageState(st)
	apps := st.openInAppsDraft()
	defaultIdx := -1
	for i := range apps {
		if apps[i].Enabled {
			defaultIdx = i
			break
		}
	}
	ui.Column().Key("openin-sections-container").Style(ui.Style{Gap: Space5}).Children(func() {
		renderSettingsSection("sec-openin-apps", "", func() {
			for i := range apps {
				renderOpenInAppRow(st, ps, apps, i, i == defaultIdx)
			}
			renderOpenInAddApp(st, ps)
		})
	})

	if ps.pendingDelete && (ps.pendingDeleteIdx < 0 || ps.pendingDeleteIdx >= len(apps)) {
		ps.pendingDelete = false
	}
	targetName := ""
	if ps.pendingDelete {
		targetName = apps[ps.pendingDeleteIdx].Name
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             "openin-delete",
		Open:            ps.pendingDelete,
		Tone:            ConfirmDanger,
		CancelAutoFocus: true,
		Title:           locale.T("setExtDeleteQuotedConfirm", "name", targetName),
		Body:            locale.T("setExtOpenInDeleteBody"),
		ConfirmLabel:    locale.T("commonDelete"),
		ConfirmA11y:     locale.T("setExtConfirmDeleteItem", "name", targetName),
		CancelLabel:     locale.T("commonCancel"),
		OnConfirm: func() {
			idx := ps.pendingDeleteIdx
			ps.pendingDelete = false
			ps.pendingDeleteIdx = 0
			ps.pendingDeleteName = ""
			if idx >= 0 && idx < len(apps) {
				next := append([]config.OpenInAppConfig(nil), apps[:idx]...)
				next = append(next, apps[idx+1:]...)
				st.saveOpenInApps(next)
			}
			st.invalidate()
		},
		OnCancel: func() {
			ps.pendingDelete = false
			ps.pendingDeleteIdx = 0
			ps.pendingDeleteName = ""
			st.invalidate()
		},
	})
}

// renderOpenInAppRow 渲染打开方式列表中的一项：名称（默认应用附带强调色「默认」徽标）、开关、上移/下移、删除。
func renderOpenInAppRow(st *SettingsState, ps *openInPageState, apps []config.OpenInAppConfig, i int, isDefault bool) {
	app := apps[i]
	if i > 0 {
		renderSettingsDivider("div-openin-" + app.Name)
	}
	controls := func() {
		toggleFunc(
			func(*SettingsState) (bool, bool) { return app.Enabled, false },
			func(st *SettingsState, on bool) {
				next := append([]config.OpenInAppConfig(nil), apps...)
				next[i].Enabled = on
				st.saveOpenInApps(next)
				st.invalidate()
			},
		).render(st, setting{ID: "openin-" + app.Name, Title: app.Name})

		moveUpLabel := locale.T("setExtMoveUp")
		openInIconButton("btn-openin-up-"+app.Name, locale.T("setExtActionNamed", "action", moveUpLabel, "name", app.Name), moveUpLabel, IconArrowUp(), false, func() {
			if i == 0 {
				return
			}
			next := append([]config.OpenInAppConfig(nil), apps...)
			next[i-1], next[i] = next[i], next[i-1]
			st.saveOpenInApps(next)
			st.invalidate()
		})

		moveDownLabel := locale.T("setExtMoveDown")
		openInIconButton("btn-openin-down-"+app.Name, locale.T("setExtActionNamed", "action", moveDownLabel, "name", app.Name), moveDownLabel, IconMoveDown(), false, func() {
			if i >= len(apps)-1 {
				return
			}
			next := append([]config.OpenInAppConfig(nil), apps...)
			next[i+1], next[i] = next[i], next[i+1]
			st.saveOpenInApps(next)
			st.invalidate()
		})

		delLabel := locale.T("commonDelete")
		openInIconButton("btn-openin-delete-"+app.Name, locale.T("setExtActionNamed", "action", delLabel, "name", app.Name), delLabel, IconTrash2(), true, func() {
			ps.pendingDelete = true
			ps.pendingDeleteIdx = i
			ps.pendingDeleteName = app.Name
			st.invalidate()
		})
	}
	if !isDefault {
		renderSettingRow("row-openin-"+app.Name, app.Name, controls)
		return
	}
	rowKey := "row-openin-" + app.Name
	row := applySettingsRowFocus(ui.Row().Key(rowKey).
		Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), MinHeight: s.Px(
			settingsRowMinHeight), Gap: Space4, Align: s.Center}), rowKey)
	row.Children(func() {
		ui.Row().Key(rowKey + "-left").Style(ui.Style{MinWidth: s.Px(0), Grow: 1, Gap: Space2, Align: s.Center}).Children(func() {
			ui.Text(app.Name).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 400, TextColor: ThemePrimaryText()})
			Badge("badge-openin-default-"+app.Name, locale.T("setExtDefault"), ToneAccent)
		})
		// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		ui.Row().Key(rowKey + "-right").Style(ui.Style{MinWidth: s.Px(0), Align: s.Center, Gap: Space3}).Shrink(1).Children(controls)
	})
}

// renderOpenInAddApp 渲染「添加应用…」：展开后填写名称与 .app 路径，也可以从系统选择器挑选应用。
func renderOpenInAddApp(st *SettingsState, ps *openInPageState) {
	ui.Column().Key("openin-add").Style(ui.Style{Padding: s.Pad(settingsCardPad, Space5), Gap: Space3}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !ps.adding {
			addAppLabel := locale.T("setExtOpenInAddApp")
			addBtn := ui.ButtonBase().Key("btn-openin-add").
				Label(addAppLabel).
				Style(ui.Style{Padding: s.Pad(Space2, Space4), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeBorder(), Cursor: s.CursorPointer})
			{
				// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
				scale := motionPressScale(addBtn, "button-press-scale", addBtn.Pressed())
				// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
				addBtn.Scale(scale, scale)
			}
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if addBtn.Hovered() {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				addBtn.Background(ThemeHover())
			}
			focusRing(addBtn)
			// TODO(mygo 1.0): this handler changes ps.adding, ps.err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			addBtn.OnClick(func() {
				st.mu.Lock()
				ps.adding = true
				ps.err = ""
				st.mu.Unlock()
				st.invalidate()
			})
			addBtn.Children(func() {
				ui.Row().Key("btn-openin-add-row").Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
					ui.Icon(IconPlus()).Style(ui.Style{Width: s.Px(IconSM), Height: s.Px(IconSM), TextColor: ThemePrimaryText()})
					ui.Text(addAppLabel).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemePrimaryText()})
				})
			})
		}

		motionUnfoldBody("openin-add-body", ps.adding, func() {
			ui.Column().Key("openin-add-form").Style(ui.Style{Width: s.Fill, Gap: Space3}).Children(func() {
				appNameLabel := locale.T("setExtOpenInAppName")
				ui.Column().Key("field-openin-name").Style(ui.Style{Gap: Space1}).Children(func() {
					ui.Text(appNameLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					textFunc(
						func(st *SettingsState) (string, bool) {
							st.mu.Lock()
							v := ps.draftName
							st.mu.Unlock()
							return v, false
						},
						func(st *SettingsState, v string) {
							st.mu.Lock()
							ps.draftName = v
							st.mu.Unlock()
						},
						locale.T("setExtOpenInAppNamePlaceholder"),
					).render(st, setting{ID: "input-openin-name", Title: appNameLabel})
				})
				appPathLabel := locale.T("setExtOpenInAppPath")
				ui.Column().Key("field-openin-path").Style(ui.Style{Gap: Space1}).Children(func() {
					ui.Text(appPathLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					ui.Row().Key("row-openin-path").Style(ui.Style{Gap: Space2, Align: s.Center}).Children(func() {
						textFunc(
							func(st *SettingsState) (string, bool) {
								st.mu.Lock()
								v := ps.draftPath
								st.mu.Unlock()
								return v, false
							},
							func(st *SettingsState, v string) {
								st.mu.Lock()
								ps.draftPath = v
								st.mu.Unlock()
							},
							openInAppPathPlaceholder(),
						).withWidth(settingsTextFieldWidth).render(st, setting{ID: "input-openin-path", Title: appPathLabel})

						// 复用系统的 mygo.Dialog.Open 选择 .app；对话框阻塞，放到后台，选完再由 UI 更新草稿。
						chooseLabel := locale.T("setExtChooseEllipsis")
						chooseBtn := ui.ButtonBase().Key("btn-openin-choose").
							Label(chooseLabel).
							Style(ui.Style{Padding: s.Pad(Space2, settingsCompactPadX), Radius: RadiusSM, BorderWidth: Hairline, BorderColor: ThemeBorder(), Cursor: s.CursorPointer})
						{
							// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
							scale := motionPressScale(chooseBtn, "button-press-scale", chooseBtn.Pressed())
							chooseBtn.Scale(scale, scale)
						}
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if chooseBtn.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							chooseBtn.Background(ThemeHover())
						}
						focusRing(chooseBtn)
						chooseBtn.OnClick(func() {
							go func() {
								path, ok, err := pickOpenInAppDialog()
								if err != nil {
									st.mu.Lock()
									ps.err = err.Error()
									st.mu.Unlock()
									st.invalidate()
									return
								}
								if !ok || strings.TrimSpace(path) == "" {
									return
								}
								st.mu.Lock()
								ps.draftPath = path
								if strings.TrimSpace(ps.draftName) == "" {
									ps.draftName = openInAppNameFromPath(path)
								}
								ps.err = ""
								st.mu.Unlock()
								st.invalidate()
							}()
						})
						chooseBtn.Children(func() {
							ui.Text(chooseLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
						})
					})
				})

				st.mu.Lock()
				errMsg := ps.err
				st.mu.Unlock()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if errMsg != "" {
					ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
				}

				ui.Row().Key("row-openin-add-actions").Style(ui.Style{Gap: Space3, Align: s.Center}).Children(func() {
					addLabel := locale.T("commonAdd")
					add := ui.ButtonBase().Key("btn-openin-add-confirm").
						Label(addLabel).
						Style(ui.Style{Padding: s.Pad(Space2, Space4), Radius: RadiusSM, Background: ThemeAccent(), Cursor: s.CursorPointer})
					{
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(add, "button-press-scale", add.Pressed())
						add.Scale(scale, scale)
					}
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if add.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						add.Background(ThemeAccent().Alpha(0.85))
					}
					focusRing(add)
					// TODO(mygo 1.0): this handler changes ps.draftName, ps.draftPath, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					add.OnClick(func() {
						st.mu.Lock()
						name := strings.TrimSpace(ps.draftName)
						path := strings.TrimSpace(ps.draftPath)
						st.mu.Unlock()
						if path == "" || !strings.HasSuffix(strings.ToLower(path), openInAppPathSuffix()) {
							st.mu.Lock()
							ps.err = locale.T("setExtOpenInPathErr", "ext", openInAppPathSuffix())
							st.mu.Unlock()
						} else {
							if name == "" {
								name = openInAppNameFromPath(path)
							}
							app := config.OpenInAppConfig{
								Name:     name,
								BundleID: openInDefaultBundleID(name, path),
								AppPath:  path,
								Enabled:  true,
							}
							next := append(st.openInAppsDraft(), app)
							if st.saveOpenInApps(next) {
								st.mu.Lock()
								ps.adding = false
								ps.draftName = ""
								ps.draftPath = ""
								ps.err = ""
								st.mu.Unlock()
							} else {
								st.cfgMu.Lock()
								saveErr := st.errorMessage
								st.cfgMu.Unlock()
								st.mu.Lock()
								ps.err = saveErr
								st.mu.Unlock()
							}
							st.invalidate()
						}
					})
					add.Children(func() {
						ui.Text(addLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemeOnAccent()})
					})

					cancelLabel := locale.T("commonCancel")
					cancel := ui.ButtonBase().Key("btn-openin-add-cancel").
						Label(cancelLabel).
						Style(ui.Style{Padding: s.Pad(Space2, Space4), Radius: RadiusSM, Cursor: s.CursorPointer})
					{
						// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
						scale := motionPressScale(cancel, "button-press-scale", cancel.Pressed())
						cancel.Scale(scale, scale)
					}
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if cancel.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						cancel.Background(ThemeHover())
					}
					focusRing(cancel)
					cancel.OnClick(func() {
						st.mu.Lock()
						ps.adding = false
						ps.err = ""
						st.mu.Unlock()
						st.invalidate()
					})
					cancel.Children(func() {
						ui.Text(cancelLabel).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					})
				})
			})
		})
	})
}
