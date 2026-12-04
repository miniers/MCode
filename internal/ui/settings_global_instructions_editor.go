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
		Font:        ui.Font{Family: codeFontFamily(appCfg), Size: codeFontSize()},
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
	st.invalidate()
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
			st.invalidate()
			return false
		}
	}
	st.globalInstructions.value = content
	st.globalInstructions.dirty = true
	st.mu.Unlock()

	st.noteTextEdit()
	if !st.flushTextSave(true) {
		st.invalidate()
		return false
	}

	st.mu.Lock()
	if st.globalInstructionsEditor.open && st.globalInstructionsEditor.state == ed {
		st.globalInstructionsEditor.base = content
		ed.Buffer.MarkSaved()
	}
	st.mu.Unlock()
	st.invalidate()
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
		st.invalidate()
		return
	}
	st.globalInstructionsEditor.confirm = true
	st.mu.Unlock()
	st.invalidate()
}

func closeGlobalInstructionsEditor(st *SettingsState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	st.globalInstructionsEditor = globalInstructionsEditorState{}
	st.mu.Unlock()
	modalDragReset(modalDragGlobalInstructionsEditor)
	st.invalidate()
}

func renderGlobalInstructionsEditor(st *SettingsState) {
	c := ui.Current()
	if st == nil {
		return
	}
	st.mu.Lock()
	open := st.globalInstructionsEditor.open
	confirmOpenBefore := st.globalInstructionsEditor.confirm
	ed := st.globalInstructionsEditor.state
	base := st.globalInstructionsEditor.base
	path := st.globalInstructions.path
	inlineDirty := st.globalInstructions.dirty
	st.mu.Unlock()

	if !open || ed == nil || ed.Buffer == nil {
		modalDragReset(modalDragGlobalInstructionsEditor)
		RenderConfirmDialog(ConfirmDialog{
			Key:  modalDragGlobalInstructionsEditor + "-discard",
			Open: false,
		})
		return
	}

	st.cfgMu.Lock()
	errMsg := st.errorMessage
	st.cfgMu.Unlock()

	modified := ed.Buffer.String() != base || inlineDirty
	displayPath := formatDisplayPathHome(path)
	winW, winH := c.Size()
	width, height := modalResizeSize(
		modalDragGlobalInstructionsEditor,
		globalInstructionsEditorMaxW,
		globalInstructionsEditorMaxH,
		globalInstructionsEditorMinW,
		globalInstructionsEditorMinH,
		winW,
		winH,
	)

	dialogOpen := true
	Sheet(SheetProps{
		Key:     modalDragGlobalInstructionsEditor,
		CardKey: "global-instructions-editor-card",
		Label:   locale.T("setExtGlobalInstrEditor"),
		Open:    &dialogOpen,
		Width:   width,
		Height:  height,
	}, func() {
		modalDragHandle(modalDragGlobalInstructionsEditor, ui.Row().Key("global-instructions-editor-head").
			Style(ui.Style{Padding: s.Pad(Space4, Space5), Align: s.Center, Gap: Space3, NoShrink: true})).Children(func() {
			ui.Text("AGENTS.md").
				Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText(), MaxLines: 1})
			if modified {
				dotStatus := StatusAttention
				Capsule(CapsuleProps{
					Key:        "global-instructions-editor-dirty",
					Text:       locale.T("setExtUnsaved"),
					LeadingDot: &dotStatus,
					Tone:       ToneWarning,
					Size:       ControlXS,
				})
			}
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
			Style(ui.Style{Height: s.Px(Hairline), Background: ThemeHairline(), NoShrink: true})

		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if errMsg != "" {
			ui.Row().Key("global-instructions-editor-error").
				Style(ui.Style{Width: s.Fill, Padding: s.Pad(
					Space2, Space5), Background: ThemeDanger().Alpha(0.15), NoShrink: true}).
				Children(func() {
					ui.Text(errMsg).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
				})
		}

		ui.Column().Key("global-instructions-editor-body").
			Style(ui.Style{Grow: 1, Width: s.Fill, MinWidth: s.Px(

				0), MinHeight: s.Px(

				0), Background: ThemeSurfaceCanvas(), Overflow: s.Clip}).
			Children(func() {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				editor.View(c.Key("global-instructions-editor-view"), ed).
					Grow(1).
					FillWidth().
					MinWidth(0).
					MinHeight(0)
			})

		ui.Box().Key("global-instructions-editor-foot-rule").
			Style(ui.Style{Height: s.Px(Hairline), Background: ThemeHairline(), NoShrink: true})

		ui.Row().Key("global-instructions-editor-footer").
			Style(ui.Style{Width: s.Fill, Padding: s.Pad(
				Space3, Space5), Align: s.Center, Gap: Space3, NoShrink: true}).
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

		modalResizeGripsMin(

			modalDragGlobalInstructionsEditor,
			width,
			height,
			globalInstructionsEditorMinW,
			globalInstructionsEditorMinH,
		)
	}).Style(ui.Style{Overflow: s.Clip})

	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if !confirmOpenBefore && c.Shortcut(ui.Cmd, ui.KeyS) {
		saveGlobalInstructionsEditor(st)
	}
	if !dialogOpen && !confirmOpenBefore {
		requestCloseGlobalInstructionsEditor(st)
	}

	RenderConfirmDialog(ConfirmDialog{
		Key:          modalDragGlobalInstructionsEditor + "-discard",
		Open:         confirmOpenBefore,
		Tone:         ConfirmDanger,
		Title:        locale.T("setExtDiscardUnsavedTitle"),
		Body:         locale.T("setExtDiscardUnsavedBody"),
		ConfirmLabel: locale.T("setExtDiscard"),
		CancelLabel:  locale.T("setExtKeepEditing"),
		OnCancel: func() {
			st.mu.Lock()
			st.globalInstructionsEditor.confirm = false
			st.mu.Unlock()
			st.invalidate()
		},
		OnConfirm: func() {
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
