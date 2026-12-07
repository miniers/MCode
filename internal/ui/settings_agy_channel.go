package mcodeui

import (
	"fmt"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
	"mcode/internal/providers/agy"
)

func renderAgyChannelRow(st *SettingsState, locked bool) {
	st.bindUI(ui.Current())
	stateKey := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		setting := st.providerRows.settings["agy"]
		_, loaded := st.providerRows.settings["agy"]
		saving := st.providerRows.saving["agy"]
		version := st.providerRows.versions["agy"].Installed
		saveErr := st.providerRows.saveErr["agy"]
		st.mu.Unlock()
		return fmt.Sprintf("%t|%t|%t|%s|%t|%s", locked, saving, loaded, version, setting.AgyPrintModeConfirmed, saveErr)
	})
	ui.DynamicOn(stateKey.Get, func(_ string) {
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
			if acpSupported {
				ui.Text("ACP").Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
				return
			}
			if setting.AgyPrintModeConfirmed {
				ui.Row().Key("agy-channel-confirmed").
					Style(style.Align(style.Center), style.Gap(Space3)).
					Children(func() {
						ui.Text(locale.T("setExtAgyPrintMode")).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.TextMuted))
						Button(ButtonOpts{
							Key:      "btn-agy-printmode-revoke",
							Text:     locale.T("setExtRevoke"),
							Variant:  ButtonSecondary,
							Size:     ControlSM,
							Disabled: func() bool { return disabled },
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
				Disabled: func() bool { return disabled },
				OnClick: func() {
					st.mu.Lock()
					st.providerRows.agyPrintModeConfirmOpen = true
					st.mu.Unlock()
					st.publish(settingsDomainProviders)
				},
			})
		})
		if !acpSupported {
			renderSettingRow("row-agy-channel-update", locale.T("setExtAgyRequiresVersion"), func() {
				_, available := providerTerminalCommand(st, "agy", "update")
				updateLabel := locale.T("setExtUpdate")
				btn := ui.ButtonBase().Key("btn-agy-channel-update").Label(updateLabel).Disabled(!available).Style(style.Radius(RadiusSM), style.Padding(settingsPillPadX, Space4), style.Background(style.Palette.Text.Alpha(0.08)))
				if available {
					btn.OnClick(func() {
						launchProviderTerminalAction(st, "agy", "update")
					})
				}
				btn.Children(func() {
					ui.Text(updateLabel).Style(style.FontSize(uiFontBind(TypeBody)), style.TextColor(style.Palette.Accent))
				})
			})
		}
		if saveErr != "" {
			ui.Text(saveErr).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
		}
	})
}

// renderAgyPrintModeConfirm 把低版本 agy 启用单次输出的封号风险确认框放在设置卡片及二级面板之上。
func renderAgyPrintModeConfirm(st *SettingsState) {
	st.bindUI(ui.Current())
	if st == nil {
		return
	}
	readOpen := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		open := st.providerRows.agyPrintModeConfirmOpen
		st.mu.Unlock()
		return open
	}
	openSig := ui.NewSignal(ui.Untrack(readOpen))
	ui.Watch(readOpen, func(open, _ bool) {
		openSig.Set(open)
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:             "agy-printmode-confirm",
		Open:            openSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("setExtAgyPrintModeConfirmTitle"),
		Body:            locale.T("setExtAgyPrintModeConfirmBody"),
		ConfirmLabel:    locale.T("setExtAgyPrintModeConfirmBtn"),
		CancelLabel:     locale.T("commonCancel"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			openSig.Set(false)
			st.mu.Lock()
			st.providerRows.agyPrintModeConfirmOpen = false
			st.mu.Unlock()
			saveProviderRowSetting(st, "agy", func(s *ProviderSetting) { s.AgyPrintModeConfirmed = true })
			st.publish(settingsDomainProviders)
		},
		OnCancel: func() {
			openSig.Set(false)
			st.mu.Lock()
			st.providerRows.agyPrintModeConfirmOpen = false
			st.mu.Unlock()
			st.publish(settingsDomainProviders)
		},
	})
}
