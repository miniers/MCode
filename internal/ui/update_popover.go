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

var sidebarUpdateCapsuleRenderHook func()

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

func renderUpdateCapsule(s *chatState, st *SettingsState, fs *sidebarFooterState, status *ui.Memo[AppUpdateStatus]) {
	if sidebarUpdateCapsuleRenderHook != nil {
		sidebarUpdateCapsuleRenderHook()
	}
	openSig := fs.updateOpen
	watchChange(openSig.Get, func(open, _ bool) {
		if open && fs.whatsNewOpen != nil {
			fs.whatsNewOpen.Set(false)
		}
	})

	btnStyle := style.Of(composerPressStyle(true),
		style.Radius(RadiusSM), style.Padding(Space1, Space2), style.Background(ThemeAccentSubtle()))
	if !fs.updateVisible {
		btnStyle = style.Of(btnStyle, motionTransition(
			ui.Transition{Animation: ui.Animation{Duration: animateDuration(DurBase), Ease: motionEaseStandard}, Opacity: true, Pose: true},
			style.Of(style.Y(motionRiseOffset), style.Scale(0.95), style.Opacity(0)),
			style.Attr{},
		))
	}
	btn := ui.ButtonBase().Key("sidebar-update-capsule").
		Label(func() string { return locale.T("miscNewVersionLabel", "version", status.Get().Latest) }).
		Style(btnStyle).
		OnClick(func() { openSig.Set(!openSig.Peek()) })
	btn.Children(func() {
		ui.Text(func() string { return status.Get().Latest }).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeAccent()))
	})
	appPopoverAbove(btn, openSig, nil, func() {
		settingsSig := sidebarSettingsSignal(s)
		notes := ui.NewMemo(func() string {
			_ = settingsSig.Get()
			if client, ok := s.client.(appUpdateNotesClient); ok {
				return client.UpdateNotes()
			}
			return ""
		})
		renderUpdatePopoverContent(s, st, func() string { return "MCode " + status.Get().Latest }, notes.Get, status.Get)
	})
}

func renderUpdatePopover(s *chatState, st *SettingsState, title, notes string, status *AppUpdateStatus) {
	var readStatus func() AppUpdateStatus
	if status != nil {
		readStatus = func() AppUpdateStatus { return *status }
	}
	renderUpdatePopoverContent(s, st, func() string { return title }, func() string { return notes }, readStatus)
}

func renderUpdatePopoverContent(s *chatState, st *SettingsState, title, notes func() string, status func() AppUpdateStatus) {
	popoverCard(ui.Column().Key("update-popover-card")).
		Style(style.Width(360), style.MaxWidth(360), style.Padding(Space4), style.Gap(Space3)).
		Children(func() {
			ui.Text(title).Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
			ui.Show(func() bool { return strings.TrimSpace(notes()) != "" }, func() {
				ui.ScrollView().Key("update-popover-notes").Style(style.Width(style.Fill), style.MaxHeight(320)).Children(func() {
					themedMarkdownBlock(func() {
						markdown.View(notes, swarmReportMarkdownOptions(s, TypeBody)).Key("update-popover-markdown")
					})
				})
			})
			if status == nil {
				return
			}
			settingsSig := sidebarSettingsSignal(s)
			type installView struct {
				installing bool
				progress   float64
				err        string
			}
			install := ui.NewMemo(func() installView {
				_ = settingsSig.Get()
				globalAboutState.mu.Lock()
				defer globalAboutState.mu.Unlock()
				return installView{globalAboutState.installing, globalAboutState.progress, globalAboutState.errMsg}
			})
			ui.Show(func() bool { return install.Get().err != "" }, func() {
				ui.Text(func() string { return install.Get().err }).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
			})
			actionText := ui.NewMemo(func() string {
				if v := install.Get(); v.installing {
					return fmt.Sprintf("%.0f%%", v.progress*100)
				}
				return updateButtonText(status().Installable)
			})
			Button(ButtonOpts{
				Key: "update-popover-action", Variant: ButtonPrimary, Size: ControlSM,
				Disabled: func() bool { return install.Get().installing },
				OnClick: func() {
					current := status()
					if current.Installable {
						if installer, ok := s.client.(appUpdateInstallClient); ok {
							requestAppUpdateInstallFromPopover(s, st, installer)
						}
					} else {
						openExternalURL(current.URL)
					}
				},
			}).Label(actionText.Get).Children(func() {
				ui.Text(actionText.Get).Style(style.Dynamic(func() style.Attr { return style.FontSize(uiFont(TypeFootnote)) }))
			})
		})
}
