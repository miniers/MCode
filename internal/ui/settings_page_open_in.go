package mcodeui

import (
	"fmt"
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
	sheetOpenIn.Footer = func(st *SettingsState) { renderOpenInSheetFooter(st) }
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
		st.publish(settingsDomainCfg)
		return false
	}
	st.publish(settingsDomainCfg)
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
	hoverBg := s.Palette.Text.Alpha(0.08)
	color := s.Palette.Text.Alpha(0.70)
	if danger {
		hoverBg = s.Palette.Danger.Alpha(0.12)
		color = s.Palette.Danger
	}
	pressed := motionPressScale(true)
	btn := ui.ButtonBase().Key(key).
		Label(label).
		Tooltip(tooltip).
		Style(
			s.Width(ControlSM),
			s.Height(ControlSM),
			s.Radius(RadiusSM),
			s.Align(s.Center),
			s.Justify(s.Center),
			s.Cursor(s.CursorPointer),
			s.Hover(s.Background(hoverBg)),
			s.Pressed(pressed), motionPressScale(false),
		)
	focusRing(btn)
	btn.OnClick(onClick)
	btn.Children(func() {
		ui.Icon(icon).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(color))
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
	st.bindUI(ui.Current())
	ps := getOpenInPageState(st)
	appsMemo := ui.NewMemoFunc(func() []config.OpenInAppConfig {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		return st.openInAppsDraft()
	}, nil)

	type openInRowItem struct {
		app       config.OpenInAppConfig
		idx       int
		isDefault bool
		apps      []config.OpenInAppConfig
	}
	rowsMemo := ui.NewMemoFunc(func() []openInRowItem {
		apps := appsMemo.Get()
		defaultIdx := -1
		for i := range apps {
			if apps[i].Enabled {
				defaultIdx = i
				break
			}
		}
		out := make([]openInRowItem, len(apps))
		for i := range apps {
			out[i] = openInRowItem{app: apps[i], idx: i, isDefault: i == defaultIdx, apps: apps}
		}
		return out
	}, nil)

	ui.Column().Key("openin-sections-container").Style(s.Gap(Space5)).Children(func() {
		renderSettingsSection("sec-openin-apps", "", func() {
			ui.For(rowsMemo, func(it openInRowItem) string { return it.app.Name }, func(it openInRowItem) {
				renderOpenInAppRow(st, ps, it.apps, it.idx, it.isDefault)
			})
			renderOpenInAddApp(st, ps)
		})
	})

	pendingDeleteTarget := ui.NewMemo(func() string {
		apps := appsMemo.Get()
		if ps.pendingDelete && (ps.pendingDeleteIdx < 0 || ps.pendingDeleteIdx >= len(apps)) {
			ps.pendingDelete = false
		}
		if !ps.pendingDelete {
			modalDragReset("openin-delete")
			return ""
		}
		return fmt.Sprintf("%d:%s", ps.pendingDeleteIdx, apps[ps.pendingDeleteIdx].Name)
	})
	ui.Show(func() bool { return pendingDeleteTarget.Get() != "" }, func() {
		apps := appsMemo.Peek()
		openSig := ui.NewSignal(true)
		targetName := apps[ps.pendingDeleteIdx].Name
		RenderConfirmDialog(ConfirmDialog{
			Key:             "openin-delete",
			Open:            openSig,
			Tone:            ConfirmDanger,
			CancelAutoFocus: true,
			Title:           locale.T("setExtDeleteQuotedConfirm", "name", targetName),
			Body:            locale.T("setExtOpenInDeleteBody"),
			ConfirmLabel:    locale.T("commonDelete"),
			ConfirmA11y:     locale.T("setExtConfirmDeleteItem", "name", targetName),
			CancelLabel:     locale.T("commonCancel"),
			OnConfirm: func() {
				openSig.Set(false)
				idx := ps.pendingDeleteIdx
				ps.pendingDelete = false
				ps.pendingDeleteIdx = 0
				ps.pendingDeleteName = ""
				if idx >= 0 && idx < len(apps) {
					next := append([]config.OpenInAppConfig(nil), apps[:idx]...)
					next = append(next, apps[idx+1:]...)
					st.saveOpenInApps(next)
				}
				st.publish(settingsDomainPage)
			},
			OnCancel: func() {
				openSig.Set(false)
				ps.pendingDelete = false
				ps.pendingDeleteIdx = 0
				ps.pendingDeleteName = ""
				st.publish(settingsDomainPage)
			},
		})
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
				st.publish(settingsDomainPage)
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
			st.publish(settingsDomainPage)
		})

		moveDownLabel := locale.T("setExtMoveDown")
		openInIconButton("btn-openin-down-"+app.Name, locale.T("setExtActionNamed", "action", moveDownLabel, "name", app.Name), moveDownLabel, IconMoveDown(), false, func() {
			if i >= len(apps)-1 {
				return
			}
			next := append([]config.OpenInAppConfig(nil), apps...)
			next[i+1], next[i] = next[i], next[i+1]
			st.saveOpenInApps(next)
			st.publish(settingsDomainPage)
		})

		delLabel := locale.T("commonDelete")
		openInIconButton("btn-openin-delete-"+app.Name, locale.T("setExtActionNamed", "action", delLabel, "name", app.Name), delLabel, IconTrash2(), true, func() {
			ps.pendingDelete = true
			ps.pendingDeleteIdx = i
			ps.pendingDeleteName = app.Name
			st.publish(settingsDomainPage)
		})
	}
	if !isDefault {
		renderSettingRow("row-openin-"+app.Name, app.Name, controls)
		return
	}
	rowKey := "row-openin-" + app.Name
	row := applySettingsRowFocus(ui.Row().Key(rowKey).
		Style(s.Padding(settingsRowPadY, settingsRowPadX), s.MinHeight(settingsRowMinHeight), s.Gap(Space4), s.Align(s.Center)), rowKey)
	row.Children(func() {
		ui.Row().Key(rowKey+"-left").Style(s.MinWidth(0), s.Grow(1), s.Gap(Space2), s.Align(s.Center)).Children(func() {
			ui.Text(app.Name).Style(s.FontSize(uiFontBind(TypeBody)), s.FontWeight(400), s.TextColor(s.Palette.Text))
			Badge("badge-openin-default-"+app.Name, locale.T("setExtDefault"), ToneAccent)
		})
		ui.Row().Key(rowKey+"-right").Style(s.MinWidth(0), s.Align(s.Center), s.Gap(Space3)).Children(controls)
	})
}

// renderOpenInAddApp 渲染「添加应用…」：展开后填写名称与 .app 路径，也可以从系统选择器挑选应用。
func renderOpenInAddApp(st *SettingsState, ps *openInPageState) {
	isAdding := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.mu.Lock()
		v := ps.adding
		st.mu.Unlock()
		return v
	}
	hasErr := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		st.mu.Lock()
		v := ps.err
		st.mu.Unlock()
		return v != ""
	}
	ui.Column().Key("openin-add").Style(s.Padding(settingsCardPad, Space5), s.Gap(Space3)).Children(func() {
		ui.Show(func() bool { return !isAdding() }, func() {
			addAppLabel := locale.T("setExtOpenInAddApp")
			pressed := motionPressScale(true)
			addBtn := ui.ButtonBase().Key("btn-openin-add").
				Label(addAppLabel).
				Style(
					s.Padding(Space2, Space4),
					s.Radius(RadiusSM),
					s.BorderWidth(Hairline),
					s.BorderColor(s.Palette.Border),
					s.Cursor(s.CursorPointer),
					s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
					s.Pressed(pressed), motionPressScale(false),
				)
			focusRing(addBtn)
			addBtn.OnClick(func() {
				st.mu.Lock()
				ps.adding = true
				ps.err = ""
				st.mu.Unlock()
				st.publish(settingsDomainPage)
			})
			addBtn.Children(func() {
				ui.Row().Key("btn-openin-add-row").Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
					ui.Icon(IconPlus()).Style(s.Width(IconSM), s.Height(IconSM), s.TextColor(s.Palette.Text))
					ui.Text(addAppLabel).Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.Text))
				})
			})
		})

		motionUnfoldBody("openin-add-body", isAdding, func() {
			ui.Column().Key("openin-add-form").Style(s.Width(s.Fill), s.Gap(Space3)).Children(func() {
				appNameLabel := locale.T("setExtOpenInAppName")
				ui.Column().Key("field-openin-name").Style(s.Gap(Space1)).Children(func() {
					ui.Text(appNameLabel).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
					textFunc(
						func(st *SettingsState) (string, bool) {
							st.domainSignal(settingsDomainPage).Get()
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
				ui.Column().Key("field-openin-path").Style(s.Gap(Space1)).Children(func() {
					ui.Text(appPathLabel).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
					ui.Row().Key("row-openin-path").Style(s.Gap(Space2), s.Align(s.Center)).Children(func() {
						textFunc(
							func(st *SettingsState) (string, bool) {
								st.domainSignal(settingsDomainPage).Get()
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
						pressed := motionPressScale(true)
						chooseBtn := ui.ButtonBase().Key("btn-openin-choose").
							Label(chooseLabel).
							Style(
								s.Padding(Space2, settingsCompactPadX),
								s.Radius(RadiusSM),
								s.BorderWidth(Hairline),
								s.BorderColor(s.Palette.Border),
								s.Cursor(s.CursorPointer),
								s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
								s.Pressed(pressed), motionPressScale(false),
							)
						focusRing(chooseBtn)
						chooseBtn.OnClick(func() {
							go func() {
								path, ok, err := pickOpenInAppDialog()
								if err != nil {
									st.mu.Lock()
									ps.err = err.Error()
									st.mu.Unlock()
									st.publish(settingsDomainPage)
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
								st.publish(settingsDomainPage)
							}()
						})
						chooseBtn.Children(func() {
							ui.Text(chooseLabel).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Text))
						})
					})
				})

				ui.Show(hasErr, func() {
					ui.Text(func() string {
						st.domainSignal(settingsDomainPage).Get()
						st.mu.Lock()
						v := ps.err
						st.mu.Unlock()
						return v
					}).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger))
				})

				ui.Row().Key("row-openin-add-actions").Style(s.Gap(Space3), s.Align(s.Center)).Children(func() {
					addLabel := locale.T("commonAdd")
					pressedAdd := motionPressScale(true)
					add := ui.ButtonBase().Key("btn-openin-add-confirm").
						Label(addLabel).
						Style(
							s.Padding(Space2, Space4),
							s.Radius(RadiusSM),
							s.Background(s.Palette.Accent),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.Palette.Accent.Alpha(0.85))),
							s.Pressed(pressedAdd), motionPressScale(false),
						)
					focusRing(add)
					add.OnClick(func() {
						st.mu.Lock()
						name := strings.TrimSpace(ps.draftName)
						path := strings.TrimSpace(ps.draftPath)
						st.mu.Unlock()
						if path == "" || !strings.HasSuffix(strings.ToLower(path), openInAppPathSuffix()) {
							st.mu.Lock()
							ps.err = locale.T("setExtOpenInPathErr", "ext", openInAppPathSuffix())
							st.mu.Unlock()
							st.publish(settingsDomainPage)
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
							st.publish(settingsDomainPage)
						}
					})
					add.Children(func() {
						ui.Text(addLabel).Style(s.FontSize(uiFontBind(TypeFootnote)), s.FontWeight(600), s.TextColor(s.Palette.AccentText))
					})

					cancelLabel := locale.T("commonCancel")
					pressedCancel := motionPressScale(true)
					cancel := ui.ButtonBase().Key("btn-openin-add-cancel").
						Label(cancelLabel).
						Style(
							s.Padding(Space2, Space4),
							s.Radius(RadiusSM),
							s.Cursor(s.CursorPointer),
							s.Hover(s.Background(s.Palette.Text.Alpha(0.08))),
							s.Pressed(pressedCancel), motionPressScale(false),
						)
					focusRing(cancel)
					cancel.OnClick(func() {
						st.mu.Lock()
						ps.adding = false
						ps.err = ""
						st.mu.Unlock()
						st.publish(settingsDomainPage)
					})
					cancel.Children(func() {
						ui.Text(cancelLabel).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
					})
				})
			})
		})
	})
}
