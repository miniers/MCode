package mcodeui

import (
	"fmt"
	"strings"
	"sync"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/locale"
)

type appUpdateNotesClient interface {
	UpdateNotes() string
}

type appVersionClient interface {
	AppVersion() string
}

func shouldShowWhatsNew(current, lastSeen, section string) (show bool, persist bool) {
	if current == "" || current == "dev" || current == lastSeen {
		return false, false
	}
	return lastSeen != "" && strings.TrimSpace(section) != "", true
}

func updateButtonText(installable bool) string {
	if installable {
		return locale.T("miscUpdateAndRestart")
	}
	return locale.T("miscDownload")
}

var (
	whatsNewPersistMu sync.Mutex
	// whatsNewPersisted 记录每个数据目录已触发写盘的最新版本，避免渲染路径每帧重复起 goroutine。
	whatsNewPersisted = make(map[string]string)
)

// persistLastSeenVersion 在后台写入 LastSeenVersion。同一个版本只触发一次，
// 写盘不阻塞渲染线程；即使写盘失败也不在下一帧重试，避免渲染循环反复读盘。
func persistLastSeenVersion(st *SettingsState, version string) {
	if st == nil || version == "" {
		return
	}
	whatsNewPersistMu.Lock()
	if whatsNewPersisted[st.dataDir] == version {
		whatsNewPersistMu.Unlock()
		return
	}
	whatsNewPersisted[st.dataDir] = version
	whatsNewPersistMu.Unlock()
	go st.updateAndSave(func(cfg *config.Config) { cfg.LastSeenVersion = version })
}

func initWhatsNew(s *chatState, st *SettingsState, fs *sidebarFooterState) {
	if fs.whatsNewChecked {
		return
	}
	versionClient, ok := s.client.(appVersionClient)
	if !ok {
		return
	}
	fs.whatsNewChecked = true
	version := versionClient.AppVersion()
	st.cfgMu.Lock()
	lastSeen := st.cfg.LastSeenVersion
	st.cfgMu.Unlock()
	section := changelogSection(version)
	show, persist := shouldShowWhatsNew(version, lastSeen, section)
	if persist {
		persistLastSeenVersion(st, version)
	}
	if show {
		fs.whatsNewVersion = version
		fs.whatsNewSection = section
		fs.whatsNewOpen = true
	}
}

func renderUpdateCapsule(s *chatState, st *SettingsState, fs *sidebarFooterState, status AppUpdateStatus) {
	btn := ui.ButtonBase().Key("sidebar-update-capsule").
		Label(locale.T("miscNewVersionLabel", "version", status.Latest)).
		Style(ui.Style{Radius: RadiusSM, Padding: style.Pad(
			Space1, Space2), Background: ThemeAccentSubtle()})
	// TODO(mygo 1.0): this handler changes fs.updateOpen, fs.whatsNewOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	btn.OnClick(func() {
		fs.updateOpen = !fs.updateOpen
		fs.whatsNewOpen = false
		s.invalidate()
	})
	progress := float32(1)
	if !reduceMotion() {
		if !fs.updateVisible {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			btn.Jump("update-capsule-in", 0)
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		progress = btn.AnimateTo("update-capsule-in", 1, ui.Animation{Duration: animateDuration(DurBase), Ease: motionEaseStandard})
	}
	// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
	scale := motionPressScale(btn, "button-press-scale", btn.Pressed())
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	btn.Scale((0.95+0.05*progress)*scale, (0.95+0.05*progress)*scale).Translate(0, (1-progress)*motionRiseOffset).Opacity(progress).Children(func() {
		ui.Text(status.Latest).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
	})
	// TODO(mygo 1.0): appPopoverAbove no longer takes a context: give the key to the element it makes with .Key
	appPopoverAbove(btn, &fs.updateOpen, nil, func() {
		notes := ""
		if client, ok := s.client.(appUpdateNotesClient); ok {
			notes = client.UpdateNotes()
		}
		renderUpdatePopover(s, st, "MCode "+status.Latest, notes, &status)
	})
}

func renderUpdatePopover(s *chatState, st *SettingsState, title, notes string, status *AppUpdateStatus) {
	c := ui.Current()
	popoverCard(ui.Column().Key("update-popover-card")).
		Style(ui.Style{Width: 360, MaxWidth: 360, Padding: style.Pad(

			Space4), Gap: Space3}).
		Children(func() {
			ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if strings.TrimSpace(notes) != "" {
				ui.ScrollView().Key("update-popover-notes").Style(ui.Style{Width: style.Fill, MaxHeight: 320}).Children(func() {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					markdown.View(c.Key("update-popover-markdown"), notes, swarmReportMarkdownOptions(s, TypeBody))
				})
			}
			if status == nil {
				return
			}
			globalAboutState.mu.Lock()
			installing, progress, errMsg := globalAboutState.installing, globalAboutState.progress, globalAboutState.errMsg
			globalAboutState.mu.Unlock()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if errMsg != "" {
				ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			}
			text := updateButtonText(status.Installable)
			if installing {
				text = fmt.Sprintf("%.0f%%", progress*100)
			}
			Button(ButtonOpts{
				Key: "update-popover-action", Text: text, Variant: ButtonPrimary, Size: ControlSM, Disabled: installing,
				OnClick: func() {
					if status.Installable {
						if installer, ok := s.client.(appUpdateInstallClient); ok {
							requestAppUpdateInstallFromPopover(s, st, installer)
						}
					} else {
						openExternalURL(status.URL)
					}
				},
			})
		})
}
