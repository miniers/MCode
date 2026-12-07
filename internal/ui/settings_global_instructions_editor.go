package mcodeui

import (
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	modalDragGlobalInstructionsEditor         = "modal-drag-global-instructions-editor"
	globalInstructionsEditorMaxW      float32 = 960
	globalInstructionsEditorMaxH      float32 = 720
	globalInstructionsEditorMinW      float32 = 360
	globalInstructionsEditorMinH      float32 = 240
)

func openGlobalInstructionsEditor(st *SettingsState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	var loadErr error
	if !st.globalInstructions.loaded {
		loadErr = st.loadGlobalInstructions()
	}
	path := st.globalInstructions.path
	content := st.globalInstructions.value
	st.cfgMu.Lock()
	appCfg := st.cfg.Appearance
	st.cfgMu.Unlock()

	langPath := path
	if langPath == "" {
		langPath = "AGENTS.md"
	}
	buf := editor.NewBuffer(content)
	buf.SetLanguage(editor.LanguageFor(langPath))
	edState := &editor.State{
		Buffer:      buf,
		Font:        editor.Font{Family: codeFontFamily(appCfg), Size: codeFontSize()},
		LineNumbers: editor.LineNumbersOn,
		ReadOnly:    false,
		SoftWrap:    true,
		Label:       locale.T("setExtGlobalInstrEditor"),
	}
	st.globalInstructionsEditor = globalInstructionsEditorState{
		open:  true,
		state: edState,
		base:  content,
	}
	st.mu.Unlock()

	if loadErr != nil {
		st.noteError(loadErr.Error())
	}
	st.publish(settingsDomainPage)
}

func saveGlobalInstructionsEditor(st *SettingsState) bool {
	if st == nil {
		return false
	}
	st.mu.Lock()
	ed := st.globalInstructionsEditor.state
	if !st.globalInstructionsEditor.open || ed == nil || ed.Buffer == nil {
		st.mu.Unlock()
		return false
	}
	content := ed.Buffer.String()
	if !st.globalInstructions.loaded {
		if err := st.loadGlobalInstructions(); err != nil {
			st.mu.Unlock()
			st.noteError(err.Error())
			st.publish(settingsDomainPage)
			return false
		}
	}
	st.globalInstructions.value = content
	st.globalInstructions.dirty = true
	st.mu.Unlock()

	st.noteTextEdit()
	if !st.flushTextSave(true) {
		st.publish(settingsDomainPage)
		return false
	}

	st.mu.Lock()
	if st.globalInstructionsEditor.open && st.globalInstructionsEditor.state == ed {
		st.globalInstructionsEditor.base = content
		ed.Buffer.MarkSaved()
	}
	st.mu.Unlock()
	st.publish(settingsDomainPage)
	return true
}

func requestCloseGlobalInstructionsEditor(st *SettingsState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	if !st.globalInstructionsEditor.open {
		st.mu.Unlock()
		return
	}
	ed := st.globalInstructionsEditor.state
	dirty := ed != nil && ed.Buffer != nil && ed.Buffer.String() != st.globalInstructionsEditor.base
	if !dirty {
		st.globalInstructionsEditor = globalInstructionsEditorState{}
		st.mu.Unlock()
		modalDragReset(modalDragGlobalInstructionsEditor)
		st.publish(settingsDomainPage)
		return
	}
	st.globalInstructionsEditor.confirm = true
	st.mu.Unlock()
	st.publish(settingsDomainPage)
}

func closeGlobalInstructionsEditor(st *SettingsState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.globalInstructionsEditor = globalInstructionsEditorState{}
	st.mu.Unlock()
	modalDragReset(modalDragGlobalInstructionsEditor)
	st.publish(settingsDomainPage)
}

func renderGlobalInstructionsEditor(st *SettingsState) {
	if st == nil {
		return
	}
	c := ui.Current()
	winSize := c.Size()

	snapshot := func() (open, confirmOpen bool, ed *editor.State, base, path string, inlineDirty bool) {
		st.mu.Lock()
		defer st.mu.Unlock()
		return st.globalInstructionsEditor.open,
			st.globalInstructionsEditor.confirm,
			st.globalInstructionsEditor.state,
			st.globalInstructionsEditor.base,
			st.globalInstructions.path,
			st.globalInstructions.dirty
	}
	syncOpen := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		open, _, ed, _, _, _ := snapshot()
		return open && ed != nil && ed.Buffer != nil
	}

	openSig := ui.NewSignal(ui.Untrack(syncOpen))
	ui.Watch(syncOpen, func(on, _ bool) {
		openSig.Set(on)
	})
	ui.Watch(openSig.Get, func(on, prev bool) {
		if prev && !on {
			open, confirmOpen, _, _, _, _ := snapshot()
			if open && !confirmOpen {
				requestCloseGlobalInstructionsEditor(st)
				stillOpen, _, _, _, _, _ := snapshot()
				if stillOpen {
					openSig.Set(true)
				}
			}
		}
	})

	modalDragModal(modalDragGlobalInstructionsEditor, openSig, func() {
		st.mu.Lock()
		current := &st.globalInstructionsEditor
		old := current.state
		if old == nil || old.Buffer == nil {
			st.mu.Unlock()
			return
		}
		ed := old
		if current.mounted {
			// 主题切换先挂载新视图，旧视图清理时会清空 Editor State 的挂载数据。
			ed = &editor.State{
				Buffer:      old.Buffer,
				Font:        old.Font,
				LineNumbers: old.LineNumbers,
				ReadOnly:    old.ReadOnly,
				SoftWrap:    old.SoftWrap,
				Label:       old.Label,
			}
			current.state = ed
		}
		current.mounted = true
		path := st.globalInstructions.path
		st.mu.Unlock()

		if ed != old {
			ui.Untrack(func() struct{} {
				ed.SetSelections(old.Selections()...)
				if y := old.ScrollY(); y != 0 {
					ed.SetScrollY(y)
				}
				if x := old.ScrollX(); x != 0 {
					ed.SetScrollX(x)
				}
				return struct{}{}
			})
		}
		ui.OnCleanup(func() {
			st.mu.Lock()
			defer st.mu.Unlock()
			if st.globalInstructionsEditor.state == ed {
				st.globalInstructionsEditor.mounted = false
			}
		})

		ui.Shortcut(ui.Cmd, ui.KeyS, func() {
			_, confirmOpen, _, _, _, _ := snapshot()
			if !confirmOpen {
				saveGlobalInstructionsEditor(st)
			}
		})

		displayPath := formatDisplayPathHome(path)
		cardMotion := settingsSheetTransition()
		card := ui.Column().Key("global-instructions-editor-card").Label(locale.T("setExtGlobalInstrEditor")).Style(s.Dynamic(func() s.Attr {
			sz := winSize.Get()
			w, h := modalResizeSize(
				modalDragGlobalInstructionsEditor,
				globalInstructionsEditorMaxW,
				globalInstructionsEditorMaxH,
				globalInstructionsEditorMinW,
				globalInstructionsEditorMinH,
				sz.Width,
				sz.Height,
			)
			return s.Of(
				s.Width(w), s.Height(h),
				s.Radius(RadiusLG), s.Background(ThemeWindowBg()), s.BorderWidth(Hairline), s.BorderColor(ThemeHairline()), s.Overflow(s.Clip),
				elevationShadowAttr(ElevDialog), cardMotion,
			)
		}))

		card.Children(func() {
			modalDragHandle(modalDragGlobalInstructionsEditor, ui.Row().Key("global-instructions-editor-head").
				Style(s.Padding(Space4, Space5), s.Align(s.Center), s.Gap(Space3), s.NoShrink(true), modalDragHandleStyle)).Children(func() {
				ui.Text("AGENTS.md").
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeTitle)), s.FontWeight(600), s.TextColor(ThemePrimaryText()), s.SingleLine(true))
					}))
				ui.Show(func() bool {
					st.domainSignal(settingsDomainPage).Get()
					_, _, curEd, base, _, inlineDirty := snapshot()
					if curEd == nil || curEd.Buffer == nil {
						return false
					}
					curEd.Version()
					return curEd.Buffer.String() != base || inlineDirty
				}, func() {
					dotStatus := StatusAttention
					Capsule(CapsuleProps{
						Key:        "global-instructions-editor-dirty",
						Text:       locale.T("setExtUnsaved"),
						LeadingDot: &dotStatus,
						Tone:       ToneWarning,
						Size:       ControlXS,
					})
				})
				if displayPath != "" {
					Button(ButtonOpts{
						Key:     "global-instructions-editor-path",
						Text:    displayPath,
						Icon:    IconFolderOpen(),
						Variant: ButtonGhost,
						Size:    ControlSM,
						Tooltip: displayPath,
						OnClick: func() { revealGlobalInstructionsPath(path) },
					})
				}
				ui.Spacer()
				IconButton(IconButtonProps{
					Key:     "global-instructions-editor-close",
					Icon:    IconX(),
					Label:   locale.T("setExtCloseEditor"),
					Size:    ControlSM,
					Variant: ButtonGhost,
					OnClick: func() { requestCloseGlobalInstructionsEditor(st) },
				}).Style(s.NoShrink(true), s.Cursor(s.CursorPointer))
			})

			ui.Box().Key("global-instructions-editor-head-rule").
				Style(s.Dynamic(func() s.Attr { return s.Of(s.Height(Hairline), s.Background(ThemeHairline()), s.NoShrink(true)) }))

			errMsgFn := func() string {
				st.domainSignal(settingsDomainPage).Get()
				st.domainSignal(settingsDomainCfg).Get()
				st.cfgMu.Lock()
				defer st.cfgMu.Unlock()
				return st.errorMessage
			}
			ui.Show(func() bool { return errMsgFn() != "" }, func() {
				ui.Row().Key("global-instructions-editor-error").
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.Width(s.Fill), s.Padding(Space2, Space5), s.Background(ThemeDanger().Alpha(0.15)), s.NoShrink(true))
					})).
					Children(func() {
						ui.Text(errMsgFn).
							Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger())) }))
					})
			})

			ui.Column().Key("global-instructions-editor-body").
				Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Grow(1), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Background(ThemeSurfaceCanvas()), s.Overflow(s.Clip))
				})).
				Children(func() {
					editor.View(ed).Key("global-instructions-editor-view").
						Style(s.Grow(1), s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0))
					type edFontKey struct {
						family string
						size   float32
					}
					ui.Watch(func() edFontKey {
						_ = activeTheme()
						var appCfg config.AppearanceConfig
						st.cfgMu.Lock()
						appCfg = st.cfg.Appearance
						st.cfgMu.Unlock()
						return edFontKey{family: codeFontFamily(appCfg), size: codeFontSize()}
					}, func(k, _ edFontKey) {
						if ed.Font.Family != k.family || ed.Font.Size != k.size {
							ed.Font.Family = k.family
							ed.Font.Size = k.size
							ed.Refresh()
						}
					})
				})

			ui.Box().Key("global-instructions-editor-foot-rule").
				Style(s.Dynamic(func() s.Attr { return s.Of(s.Height(Hairline), s.Background(ThemeHairline()), s.NoShrink(true)) }))

			ui.Row().Key("global-instructions-editor-footer").
				Style(s.Width(s.Fill), s.Padding(Space3, Space5), s.Align(s.Center), s.Gap(Space3), s.NoShrink(true)).
				Children(func() {
					ui.Spacer()
					Button(ButtonOpts{
						Key:     "global-instructions-editor-cancel",
						Text:    locale.T("commonCancel"),
						Variant: ButtonSecondary,
						OnClick: func() { requestCloseGlobalInstructionsEditor(st) },
					})
					Button(ButtonOpts{
						Key:     "global-instructions-editor-save",
						Text:    locale.T("commonSave"),
						Variant: ButtonPrimary,
						OnClick: func() { saveGlobalInstructionsEditor(st) },
					})
				})

			sz := winSize.Peek()
			initW, initH := modalResizeSize(
				modalDragGlobalInstructionsEditor,
				globalInstructionsEditorMaxW,
				globalInstructionsEditorMaxH,
				globalInstructionsEditorMinW,
				globalInstructionsEditorMinH,
				sz.Width,
				sz.Height,
			)
			modalResizeGripsMin(
				modalDragGlobalInstructionsEditor,
				initW,
				initH,
				globalInstructionsEditorMinW,
				globalInstructionsEditorMinH,
			)
		})
	})

	readConfirmOpen := func() bool {
		st.domainSignal(settingsDomainPage).Get()
		open, confirmOpen, ed, _, _, _ := snapshot()
		return open && ed != nil && ed.Buffer != nil && confirmOpen
	}
	confirmOpenSig := ui.NewSignal(ui.Untrack(readConfirmOpen))
	ui.Watch(readConfirmOpen, func(v, _ bool) {
		confirmOpenSig.Set(v)
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragGlobalInstructionsEditor + "-discard",
		Open:         confirmOpenSig,
		Tone:         ConfirmDanger,
		Title:        locale.T("setExtDiscardUnsavedTitle"),
		Body:         locale.T("setExtDiscardUnsavedBody"),
		ConfirmLabel: locale.T("setExtDiscard"),
		CancelLabel:  locale.T("setExtKeepEditing"),
		OnCancel: func() {
			confirmOpenSig.Set(false)
			st.mu.Lock()
			st.globalInstructionsEditor.confirm = false
			st.mu.Unlock()
			st.publish(settingsDomainPage)
		},
		OnConfirm: func() {
			confirmOpenSig.Set(false)
			closeGlobalInstructionsEditor(st)
		},
	})
}

// revealGlobalInstructionsPath 在系统文件管理器中定位全局指令文件；文件不存在时定位到父目录。
func revealGlobalInstructionsPath(path string) {
	if path == "" {
		return
	}
	target := path
	if _, err := os.Stat(target); os.IsNotExist(err) {
		target = filepath.Dir(target)
	}
	openItemInFinder(target)
}
