package mcodeui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/providers/agy"
)

func renderAgyChannelRow(st *SettingsState, locked bool) {
	st.mu.Lock()
	setting := st.providerRows.settings["agy"]
	_, loaded := st.providerRows.settings["agy"]
	saving := st.providerRows.saving["agy"]
	version := st.providerRows.versions["agy"].Installed
	saveErr := st.providerRows.saveErr["agy"]
	st.mu.Unlock()
	disabled := locked || saving || !loaded
	acpSupported := agy.ACPSupported(version)
	renderSettingRow("row-agy-channel", locale.T("setExtAgyConnectionMethod"), func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if acpSupported {
			ui.Text("ACP").Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if setting.AgyPrintModeConfirmed {
			ui.Row().Key("agy-channel-confirmed").
				Style(ui.Style{Align: style.Center, Gap: Space3}).
				Children(func() {
					ui.Text(locale.T("setExtAgyPrintMode")).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
					Button(ButtonOpts{
						Key:      "btn-agy-printmode-revoke",
						Text:     locale.T("setExtRevoke"),
						Variant:  ButtonSecondary,
						Size:     ControlSM,
						Disabled: disabled,
						OnClick: func() {
							saveProviderRowSetting(st, "agy", func(s *ProviderSetting) { s.AgyPrintModeConfirmed = false })
						},
					})
				})
			return
		}
		Button(ButtonOpts{
			Key:      "btn-agy-printmode-enable",
			Text:     locale.T("setExtAgyUsePrintMode"),
			Variant:  ButtonDanger,
			Size:     ControlSM,
			Disabled: disabled,
			OnClick: func() {
				st.mu.Lock()
				st.providerRows.agyPrintModeConfirmOpen = true
				st.mu.Unlock()
				st.invalidate()
			},
		})
	})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !acpSupported {
		renderSettingRow("row-agy-channel-update", locale.T("setExtAgyRequiresVersion"), func() {
			_, available := providerTerminalCommand(st, "agy", "update")
			updateLabel := locale.T("setExtUpdate")
			btn := ui.ButtonBase().Key("btn-agy-channel-update").Label(updateLabel).Disabled(!available).Style(ui.Style{Radius: RadiusSM, Padding: style.Pad(settingsPillPadX, Space4), Background: ThemeHover()})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if btn.Clicked() && available {
				launchProviderTerminalAction(st, "agy", "update")
			}
			btn.Children(func() { ui.Text(updateLabel).Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeAccent()}) })
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if saveErr != "" {
		ui.Text(saveErr).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
	}
}

// renderAgyPrintModeConfirm 把低版本 agy 启用单次输出的封号风险确认框放在设置卡片及二级面板之上。
func renderAgyPrintModeConfirm(st *SettingsState) {
	if st == nil {
		return
	}
	st.mu.Lock()
	open := st.providerRows.agyPrintModeConfirmOpen
	st.mu.Unlock()
	RenderConfirmDialog(ConfirmDialog{
		Key:             "agy-printmode-confirm",
		Open:            open,
		Tone:            ConfirmDanger,
		Title:           locale.T("setExtAgyPrintModeConfirmTitle"),
		Body:            locale.T("setExtAgyPrintModeConfirmBody"),
		ConfirmLabel:    locale.T("setExtAgyPrintModeConfirmBtn"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			st.mu.Lock()
			st.providerRows.agyPrintModeConfirmOpen = false
			st.mu.Unlock()
			saveProviderRowSetting(st, "agy", func(s *ProviderSetting) { s.AgyPrintModeConfirmed = true })
			st.invalidate()
		},
		OnCancel: func() {
			st.mu.Lock()
			st.providerRows.agyPrintModeConfirmOpen = false
			st.mu.Unlock()
			st.invalidate()
		},
	})
}
