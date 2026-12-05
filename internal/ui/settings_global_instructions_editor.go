package mcodeui

import (
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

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
		_, _, ed, _, path, _ := snapshot()
		if ed == nil || ed.Buffer == nil {
			return
		}
		ui.Shortcut(ui.Cmd, ui.KeyS, func() {
			_, confirmOpen, _, _, _, _ := snapshot()
			if !confirmOpen {
				saveGlobalInstructionsEditor(st)
			}
		})

		displayPath := formatDisplayPathHome(path)
		cardMotion := settingsSheetTransition()
		card := ui.Column().Key("global-instructions-editor-card").Label(locale.T("setExtGlobalInstrEditor")).Style(func() ui.Style {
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
			return ui.Style{
				Width: s.Px(w), Height: s.Px(h),
				Radius: RadiusLG, Background: ThemeWindowBg(), BorderWidth: Hairline, BorderColor: ThemeHairline(),
				Shadows: elevationShadows(ElevDialog), Overflow: s.Clip,
			}.With(cardMotion)
		})

		card.Children(func() {
			modalDragHandle(modalDragGlobalInstructionsEditor, ui.Row().Key("global-instructions-editor-head").
				Style(ui.Style{Padding: s.Pad(Space4, Space5), Align: s.Center, Gap: Space3, NoShrink: true}.With(modalDragHandleStyle))).Children(func() {
				ui.Text("AGENTS.md").
					Style(func() ui.Style {
						return ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1}
					})
				ui.Show(func() bool {
					st.domainSignal(settingsDomainPage).Get()
					_, _, curEd, base, _, inlineDirty := snapshot()
					if curEd == nil || curEd.Buffer == nil {
						return false
					}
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
				}).Style(ui.Style{NoShrink: true, Cursor: s.CursorPointer})
			})

			ui.Box().Key("global-instructions-editor-head-rule").
				Style(func() ui.Style { return ui.Style{Height: s.Px(Hairline), Background: ThemeHairline(), NoShrink: true} })

			errMsgFn := func() string {
				st.domainSignal(settingsDomainPage).Get()
				st.domainSignal(settingsDomainCfg).Get()
				st.cfgMu.Lock()
				defer st.cfgMu.Unlock()
				return st.errorMessage
			}
			ui.Show(func() bool { return errMsgFn() != "" }, func() {
				ui.Row().Key("global-instructions-editor-error").
					Style(func() ui.Style {
						return ui.Style{Width: s.Fill, Padding: s.Pad(Space2, Space5), Background: ThemeDanger().Alpha(0.15), NoShrink: true}
					}).
					Children(func() {
						ui.Text(errMsgFn).
							Style(func() ui.Style { return ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()} })
					})
			})

			ui.Column().Key("global-instructions-editor-body").
				Style(func() ui.Style {
					return ui.Style{Grow: 1, Width: s.Fill, MinWidth: s.Px(0), MinHeight: s.Px(0), Background: ThemeSurfaceCanvas(), Overflow: s.Clip}
				}).
				Children(func() {
					editor.View(ed).Key("global-instructions-editor-view").
						Style(ui.Style{Grow: 1, Width: s.Fill, MinWidth: s.Px(0), MinHeight: s.Px(0)})
				})

			ui.Box().Key("global-instructions-editor-foot-rule").
				Style(func() ui.Style { return ui.Style{Height: s.Px(Hairline), Background: ThemeHairline(), NoShrink: true} })

			ui.Row().Key("global-instructions-editor-footer").
				Style(ui.Style{Width: s.Fill, Padding: s.Pad(Space3, Space5), Align: s.Center, Gap: Space3, NoShrink: true}).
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
