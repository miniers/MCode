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
		if fs.whatsNewOpen == nil {
			fs.whatsNewOpen = ui.NewSignal(true)
			return
		}
		ui.Watch(func() bool { return true }, func(open, _ bool) {
			fs.whatsNewOpen.Set(open)
		})
	}
}

func renderUpdateCapsule(s *chatState, st *SettingsState, fs *sidebarFooterState, status AppUpdateStatus) {
	openSig := ui.NewSignal(fs.updateOpen)
	ui.Watch(openSig.Get, func(v, prev bool) {
		if v == prev {
			return
		}
		fs.updateOpen = v
		if v && fs.whatsNewOpen != nil {
			fs.whatsNewOpen.Set(false)
		}
		s.invalidate()
	})
	ui.Watch(func() bool {
		s.track()
		return fs.updateOpen
	}, func(open, _ bool) {
		if openSig.Peek() != open {
			openSig.Set(open)
		}
	})

	btnStyle := composerPressStyle(true).With(ui.Style{
		Radius: RadiusSM, Padding: style.Pad(Space1, Space2), Background: ThemeAccentSubtle(),
	})
	if !fs.updateVisible {
		btnStyle = btnStyle.With(motionTransition(
			ui.Transition{Animation: ui.Animation{Duration: animateDuration(DurBase), Ease: motionEaseStandard}, Opacity: true, Pose: true},
			&ui.Style{Pose: style.Pose{Y: motionRiseOffset, Scale: 0.95}, Opacity: style.Frac(0)},
			nil,
		))
	}
	btn := ui.ButtonBase().Key("sidebar-update-capsule").
		Label(locale.T("miscNewVersionLabel", "version", status.Latest)).
		Style(btnStyle).
		OnClick(func() {
			next := !openSig.Peek()
			fs.updateOpen = next
			if next && fs.whatsNewOpen != nil {
				fs.whatsNewOpen.Set(false)
			}
			openSig.Set(next)
			s.invalidate()
		})
	btn.Children(func() {
		ui.Text(status.Latest).Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeAccent()})
	})
	appPopoverAbove(btn, openSig, nil, func() {
		ui.Dynamic(func() {
			s.track()
			notes := ""
			if client, ok := s.client.(appUpdateNotesClient); ok {
				notes = client.UpdateNotes()
			}
			renderUpdatePopover(s, st, "MCode "+status.Latest, notes, &status)
		})
	})
}

func renderUpdatePopover(s *chatState, st *SettingsState, title, notes string, status *AppUpdateStatus) {
	popoverCard(ui.Column().Key("update-popover-card")).
		Style(ui.Style{Width: 360, MaxWidth: 360, Padding: style.Pad(

			Space4), Gap: Space3}).
		Children(func() {
			ui.Text(title).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})
			if strings.TrimSpace(notes) != "" {
				ui.ScrollView().Key("update-popover-notes").Style(ui.Style{Width: style.Fill, MaxHeight: 320}).Children(func() {
					markdown.View(notes, swarmReportMarkdownOptions(s, TypeBody)).Key("update-popover-markdown")
				})
			}
			if status == nil {
				return
			}
			globalAboutState.mu.Lock()
			installing, progress, errMsg := globalAboutState.installing, globalAboutState.progress, globalAboutState.errMsg
			globalAboutState.mu.Unlock()
			if errMsg != "" {
				ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			}
			text := updateButtonText(status.Installable)
			if installing {
				text = fmt.Sprintf("%.0f%%", progress*100)
			}
			Button(ButtonOpts{
				Key: "update-popover-action", Text: text, Variant: ButtonPrimary, Size: ControlSM,
				Disabled: func() bool {
					s.track()
					globalAboutState.mu.Lock()
					inst := globalAboutState.installing
					globalAboutState.mu.Unlock()
					return inst
				},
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
