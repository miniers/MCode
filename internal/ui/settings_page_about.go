package mcodeui

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"mcode/internal/config"
	"mcode/internal/datadir"
	"mcode/internal/locale"
)

// AppUpdateStatus 描述一次更新检查的结果。
type AppUpdateStatus struct {
	Current     string
	Latest      string
	URL         string
	Available   bool
	Installable bool
}

// appUpdateClient 由 internal/app 的 Client 实现；未实现时关于页隐藏检查更新入口，
// 版本号回退显示 dev。
type appUpdateClient interface {
	CheckForUpdate(ctx context.Context) (AppUpdateStatus, error)
	AppVersion() string
}

// appUpdateLatestClient 提供后台最近一次更新检查结果。
type appUpdateLatestClient interface {
	LatestUpdate() AppUpdateStatus
}

func updateAvailable(client any) bool {
	latest, ok := client.(appUpdateLatestClient)
	return ok && latest.LatestUpdate().Available
}

func renderUpdateDot(key string, appearing bool) ui.Element {
	if reduceMotionPeek() || !appearing {
		return renderUnreadDot(key).Label(locale.T("setExtUpdateAvailableLabel"))
	}
	anim := motionKeyframes([]ui.Keyframe{{Value: 0}, {At: DurFast, Value: 1, Ease: motionEaseStandard}})
	return ui.Box().Key(key).
		Style(
			style.Width(Space2),
			style.Height(Space2),
			style.Radius(RadiusXS),
			style.Background(style.Palette.Accent),
			ui.LiveOpacity(anim.Get),
			ui.LivePose(func() style.Transform {
				p := anim.Get()
				return style.Transform{Scale: p}
			}),
		).
		Label(locale.T("setExtUpdateAvailableLabel"))
}

// appDiagnosticsClient 由 internal/app 的 Client 实现；未实现时关于页隐藏诊断导出入口。
type appDiagnosticsClient interface {
	ExportDiagnosticsTo(dst string) error
}

// aboutPageState 维护关于页的运行时状态：一次性加载的版本与能力快照，
// 以及「检查更新」「导出诊断日志」的交互状态。
type aboutPageState struct {
	mu sync.Mutex

	// loaded/version/hasUpdate/hasDiag/hasCLI 是数据入口取好的快照，渲染只读这些字段。
	loaded    bool
	version   string
	hasUpdate bool
	hasDiag   bool
	hasCLI    bool

	checking   bool
	done       bool
	status     AppUpdateStatus
	errMsg     string
	installing bool
	progress   float64

	// 诊断日志导出状态。
	exporting bool
	diagMsg   string
	diagErr   string

	// 命令行工具安装状态。
	installingCLI bool
	cliMsg        string
	cliErr        string

	dataDirTarget  string
	dataDirConfirm bool
	dataDirErr     string
	updateConfirm  appUpdateConfirmState
}

var globalAboutState aboutPageState

// resetAboutPageStateForTest 重置关于页状态，供单元测试隔离使用。
func resetAboutPageStateForTest() {
	globalAboutState.mu.Lock()
	defer globalAboutState.mu.Unlock()
	globalAboutState.loaded = false
	globalAboutState.version = ""
	globalAboutState.hasUpdate = false
	globalAboutState.hasDiag = false
	globalAboutState.hasCLI = false
	globalAboutState.checking = false
	globalAboutState.done = false
	globalAboutState.status = AppUpdateStatus{}
	globalAboutState.errMsg = ""
	globalAboutState.installing = false
	globalAboutState.progress = 0
	globalAboutState.exporting = false
	globalAboutState.diagMsg = ""
	globalAboutState.diagErr = ""
	globalAboutState.installingCLI = false
	globalAboutState.cliMsg = ""
	globalAboutState.cliErr = ""
	globalAboutState.dataDirTarget = ""
	globalAboutState.dataDirConfirm = false
	globalAboutState.dataDirErr = ""
	globalAboutState.updateConfirm = appUpdateConfirmState{}
}

// aboutUpdateClient 取设置面板关联的 Client，并在其支持更新检查时返回对应接口。
func aboutUpdateClient(st *SettingsState) appUpdateClient {
	client, ok := archiveClient(st).(appUpdateClient)
	if !ok {
		return nil
	}
	return client
}

// aboutDiagnosticsClient 取设置面板关联的 Client，并在其支持诊断导出时返回对应接口。
func aboutDiagnosticsClient(st *SettingsState) appDiagnosticsClient {
	client, ok := archiveClient(st).(appDiagnosticsClient)
	if !ok {
		return nil
	}
	return client
}

// aboutVersionLoader 读取客户端版本号；测试替换它来统计外部调用次数。
var aboutVersionLoader = func(client appUpdateClient) string { return client.AppVersion() }

// loadAboutPageData 是关于页唯一的数据入口：第一帧取一次版本号与可用能力，
// 之后渲染只读快照，重复渲染不会再调用客户端。
func loadAboutPageData(st *SettingsState) {
	if status, ok := latestUpdateStatus(archiveClient(st)); ok && status.Available {
		globalAboutState.mu.Lock()
		if !globalAboutState.checking && !globalAboutState.done {
			globalAboutState.status = status
			globalAboutState.done = true
		}
		globalAboutState.mu.Unlock()
	}
	globalAboutState.mu.Lock()
	if globalAboutState.loaded {
		globalAboutState.mu.Unlock()
		return
	}
	globalAboutState.mu.Unlock()

	updater := aboutUpdateClient(st)
	diagnostics := aboutDiagnosticsClient(st)
	version := "dev"
	if updater != nil {
		if v := aboutVersionLoader(updater); v != "" {
			version = v
		}
	}

	globalAboutState.mu.Lock()
	globalAboutState.loaded = true
	globalAboutState.version = version
	globalAboutState.hasUpdate = updater != nil
	globalAboutState.hasDiag = diagnostics != nil
	globalAboutState.hasCLI = aboutCLIExecutable() != ""
	globalAboutState.mu.Unlock()
}

// aboutVersion 返回关于页展示的版本号快照；客户端不支持更新检查时回退为 dev。
func aboutVersion(st *SettingsState) string {
	loadAboutPageData(st)
	globalAboutState.mu.Lock()
	defer globalAboutState.mu.Unlock()
	if globalAboutState.version == "" {
		return "dev"
	}
	return globalAboutState.version
}

// runAppUpdateCheck 同步执行一次更新检查并写入页面状态；拆出便于单元测试直接驱动。
func runAppUpdateCheck(st *SettingsState, client appUpdateClient) {
	status, err := client.CheckForUpdate(context.Background())

	globalAboutState.mu.Lock()
	globalAboutState.checking = false
	globalAboutState.done = true
	if err != nil {
		globalAboutState.errMsg = err.Error()
		globalAboutState.status = AppUpdateStatus{}
	} else {
		globalAboutState.status = status
		globalAboutState.errMsg = ""
	}
	globalAboutState.mu.Unlock()

	if st != nil {
		st.publish(settingsDomainPage)
	}
}

// startUpdateCheck 在后台发起更新检查，结果写入页面状态并触发重绘。
func startUpdateCheck(st *SettingsState) {
	client := aboutUpdateClient(st)
	if client == nil {
		return
	}

	globalAboutState.mu.Lock()
	if globalAboutState.checking {
		globalAboutState.mu.Unlock()
		return
	}
	globalAboutState.checking = true
	globalAboutState.done = false
	globalAboutState.errMsg = ""
	globalAboutState.mu.Unlock()

	st.publish(settingsDomainPage)

	go runAppUpdateCheck(st, client)
}

// openExternalURL 用系统默认应用（浏览器）打开外链。
func openExternalURL(url string) {
	if url == "" {
		return
	}
	_ = mygo.Shell.OpenExternal(url)
}

var pageAbout = settingsPage{
	ID: "about", Title: "关于", TitleKey: "setCoreNavAbout", Icon: IconInfo(),
	Sections: []settingsSection{
		{ID: "about.app", Title: "关于 MCode", TitleKey: "setExtAboutSecApp", Rows: []setting{{ID: "row-about-app", Control: customFullWidth(renderAboutFooter)}}},
		{ID: "about.changelog", Title: "更新日志", TitleKey: "setExtAboutSecChangelog", Rows: []setting{{ID: "row-about-changelog", Control: customFullWidth(renderAboutChangelog)}}},
	},
}

func init() { settingsTreePageDefs = append(settingsTreePageDefs, pageAbout) }

func renderPageAbout(st *SettingsState) { renderSettingsTreePage(st, pageAbout) }

var aboutChangelogExpanded = map[string]bool{}

func renderAboutChangelog(st *SettingsState) {
	ui.Column().Key("about-changelog-content").Style(style.Width(style.Fill)).Children(func() {
		for _, version := range changelogVersions() {
			ver := version
			expSig := ui.NewSignal(aboutChangelogExpanded[ver.Version])
			header := ui.ButtonBase().Key("about-changelog-header-"+ver.Version).
				Label(locale.T("setExtAboutVersionA11y", "version", ver.Version)).
				Expanded(expSig.Get).
				Style(
					style.Padding(settingsRowPadY, settingsRowPadX),
					style.Radius(RadiusLG),
					style.Background(style.Transparent),
					style.Hover(style.Background(style.Palette.Text.Alpha(0.08))),
				)
			focusRing(header)
			header.OnClick(func() {
				next := !expSig.Get()
				aboutChangelogExpanded[ver.Version] = next
				expSig.Set(next)
			})
			header.Children(func() {
				ui.Row().Key("about-changelog-row-"+ver.Version).
					Style(style.Grow(1), style.Align(style.Center), style.Justify(style.SpaceBetween)).
					Children(func() {
						ui.Text(ver.Version).Style(style.FontSize(uiFontBind(TypeProse)), style.TextColor(style.Palette.Text))
						ui.Show(expSig, func() {
							ui.Icon(IconChevronDown()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
						}, func() {
							ui.Icon(IconChevronRight()).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.TextMuted))
						})
					})
			})
			motionUnfoldBody("about-changelog-unfold-"+ver.Version, expSig.Get, func() {
				ui.Column().Key("about-changelog-body-"+ver.Version).Style(style.Width(style.Fill), style.Padding(settingsRowPadY, settingsRowPadX)).Children(func() {
					themedMarkdownBlock(func() {
						markdown.View(ver.Body, swarmReportMarkdownOptions(st.chat, TypeBody)).Key("about-changelog-markdown-" + ver.Version)
					})
				})
			})
		}
	})
}

// aboutFooterRows 是关于页底部的六行声明：版本号与数据目录常驻，
// 其余项只在客户端或运行环境支持对应能力时出现。
var aboutFooterRows = []setting{
	{ID: "row-about-version", TitleKey: "setExtAboutVersion", Control: custom(renderAboutVersionValue)},
	{ID: "row-about-update", TitleKey: "setExtAboutCheckUpdate", Control: custom(renderAboutUpdateControls)},
	{ID: "row-about-auto-update", TitleKey: "setExtAboutAutoUpdate", Control: toggle(ptr(func(c *config.Config) **bool { return &c.AutoCheckUpdate }, true))},
	{ID: "row-about-diag", TitleKey: "setExtAboutExportDiag", Control: custom(renderAboutDiagnosticsControls)},
	{ID: "row-about-cli", TitleKey: "setExtAboutCLI", Aliases: []string{"mcode", "cli", "PATH"}, AliasKeys: []string{"setExtCLI", "setCoreThemeFontTerminal"}, Control: custom(renderAboutCLIControls)},
	{ID: "row-about-datadir", TitleKey: "setExtAboutDataDir", Control: custom(renderAboutDataDirValue)},
}

// aboutFooterRowVisible 报告一行在当前能力快照下是否出现。
func aboutFooterRowVisible(id string, hasUpdate, hasDiag, hasCLI bool) bool {
	switch id {
	case "row-about-update", "row-about-auto-update":
		return hasUpdate
	case "row-about-diag":
		return hasDiag
	case "row-about-cli":
		return hasCLI
	}
	return true
}

// aboutRowDivider 返回一行上方的分隔线 key，沿用原有 key 以免索引与快照变动。
func aboutRowDivider(id string) string {
	switch id {
	case "row-about-update":
		return "div-about-update"
	case "row-about-auto-update":
		return "div-about-auto-update"
	case "row-about-diag":
		return "div-about-diag"
	case "row-about-cli":
		return "div-about-cli"
	case "row-about-datadir":
		return "div-about-1"
	}
	return ""
}

func renderAboutFooter(st *SettingsState) {
	type aboutFooterKey struct {
		hasUpdate bool
		hasDiag   bool
		hasCLI    bool
	}
	footerKey := func() aboutFooterKey {
		st.domainSignal(settingsDomainPage).Get()
		loadAboutPageData(st)
		globalAboutState.mu.Lock()
		k := aboutFooterKey{
			hasUpdate: globalAboutState.hasUpdate,
			hasDiag:   globalAboutState.hasDiag,
			hasCLI:    globalAboutState.hasCLI,
		}
		globalAboutState.mu.Unlock()
		return k
	}
	ui.DynamicOn(footerKey, func(k aboutFooterKey) {
		for _, s := range aboutFooterRows {
			if !aboutFooterRowVisible(s.ID, k.hasUpdate, k.hasDiag, k.hasCLI) {
				continue
			}
			if key := aboutRowDivider(s.ID); key != "" {
				renderSettingsDivider(key)
			}
			renderSettingsTreeSetting(st, s)
		}
	})
}

func renderAboutVersionValue(st *SettingsState) {
	ui.Text(func() string {
		st.domainSignal(settingsDomainPage).Get()
		return aboutVersion(st)
	}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
}

func renderAboutDataDirValue(st *SettingsState) {
	st.bindUI(ui.Current())
	ui.Row().Key("about-data-dir-value").Style(style.Align(style.Center), style.Gap(Space3)).Children(func() {
		ui.Show(func() bool {
			st.domainSignal(settingsDomainPage).Get()
			return datadir.MigrationError() != nil
		}, func() {
			ui.Column().Key("about-data-dir-path").Style(style.Grow(1), style.Gap(Space1)).Children(func() {
				ui.Text(st.dataDir).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				ui.Text(func() string {
					st.domainSignal(settingsDomainPage).Get()
					if err := datadir.MigrationError(); err != nil {
						return locale.T("setExtMigrationFailed", "err", err.Error())
					}
					return ""
				}).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger), style.Width(style.Fill))
			})
		}, func() {
			ui.Text(st.dataDir).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1), style.MinWidth(0)).Tooltip(st.dataDir)
		})
		ui.Show(func() bool {
			st.domainSignal(settingsDomainPage).Get()
			return !datadir.Pinned()
		}, func() {
			Button(ButtonOpts{
				Key:     "btn-about-change-data-dir",
				Text:    locale.T("setExtChangeEllipsis"),
				Variant: ButtonSecondary,
				OnClick: func() { startAboutDataDirChange(st) },
			})
		})
	})

	type dataDirModalKey struct {
		open   bool
		target string
		errMsg string
	}
	modalKey := func() dataDirModalKey {
		st.domainSignal(settingsDomainPage).Get()
		globalAboutState.mu.Lock()
		k := dataDirModalKey{
			open:   globalAboutState.dataDirConfirm,
			target: globalAboutState.dataDirTarget,
			errMsg: globalAboutState.dataDirErr,
		}
		globalAboutState.mu.Unlock()
		return k
	}
	ui.DynamicOn(modalKey, func(k dataDirModalKey) {
		if !k.open {
			modalDragReset("about-data-dir-move")
			return
		}
		openSig := ui.NewSignal(true)
		RenderConfirmDialog(ConfirmDialog{
			Key:          "about-data-dir-move",
			Open:         openSig,
			Tone:         ConfirmSafe,
			Title:        locale.T("setExtSheetDataDirMove"),
			Body:         k.target,
			ConfirmLabel: locale.T("setExtSheetDataDirMoveBtn"),
			Footer: func() {
				if k.errMsg != "" {
					ui.Text(k.errMsg).Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				}
			},
			OnCancel: func() {
				openSig.Set(false)
				clearAboutDataDirChange()
				st.publish(settingsDomainPage)
			},
			OnConfirm: func() {
				confirmAboutDataDirMove(st, k.target)
			},
		})
	})
}

func confirmAboutDataDirMove(st *SettingsState, target string) {
	if err := datadir.SetPending(st.dataDir, target); err != nil {
		globalAboutState.mu.Lock()
		globalAboutState.dataDirErr = err.Error()
		globalAboutState.mu.Unlock()
		st.publish(settingsDomainPage)
		return
	}
	clearAboutDataDirChange()
	datadir.PrepareRelaunch()
	appRelaunch()
}

func startAboutDataDirChange(st *SettingsState) {
	time.AfterFunc(0, func() {
		picker := pickFolderDialog
		if picker == nil {
			picker = defaultPickFolder
		}
		path, ok, err := picker()
		if err != nil || !ok || strings.TrimSpace(path) == "" {
			return
		}
		globalAboutState.mu.Lock()
		globalAboutState.dataDirTarget = aboutDataDirTarget(path)
		globalAboutState.dataDirErr = ""
		globalAboutState.dataDirConfirm = true
		globalAboutState.mu.Unlock()
		st.publishIfBound(settingsDomainPage)
	})
}

func clearAboutDataDirChange() {
	globalAboutState.mu.Lock()
	globalAboutState.dataDirTarget = ""
	globalAboutState.dataDirErr = ""
	globalAboutState.dataDirConfirm = false
	globalAboutState.mu.Unlock()
}

// renderAboutUpdateControls 渲染「检查更新」行的状态文本与按钮，只读快照。
func renderAboutUpdateControls(st *SettingsState) {
	type aboutUpdateSnap struct {
		checking    bool
		done        bool
		available   bool
		installable bool
		latest      string
		url         string
		errMsg      string
		installing  bool
		progress    float64
	}
	readUpdate := func() aboutUpdateSnap {
		st.domainSignal(settingsDomainPage).Get()
		globalAboutState.mu.Lock()
		snap := aboutUpdateSnap{
			checking:    globalAboutState.checking,
			done:        globalAboutState.done,
			available:   globalAboutState.status.Available,
			installable: globalAboutState.status.Installable,
			latest:      globalAboutState.status.Latest,
			url:         globalAboutState.status.URL,
			errMsg:      globalAboutState.errMsg,
			installing:  globalAboutState.installing,
			progress:    globalAboutState.progress,
		}
		globalAboutState.mu.Unlock()
		return snap
	}
	updateStatusText := func() (string, int) {
		s := readUpdate()
		switch {
		case s.installing:
			return locale.T("setExtDownloadingPct", "pct", fmt.Sprintf("%.0f", s.progress*100)), 0
		case s.checking:
			return locale.T("setExtChecking"), 0
		case s.errMsg != "":
			return s.errMsg, 1
		case s.done && s.available:
			return locale.T("setExtNewVersionFound", "version", s.latest), 2
		case s.done:
			return locale.T("setExtUpToDate"), 0
		default:
			return "", 0
		}
	}
	isChecking := func() bool {
		return readUpdate().checking
	}

	ui.Row().Key("row-about-update-controls").
		Style(style.Align(style.Center), style.Gap(Space3)).
		Children(func() {
			ui.Show(func() bool {
				msg, _ := updateStatusText()
				return msg != ""
			}, func() {
				ui.Text(func() string {
					msg, _ := updateStatusText()
					return msg
				}).Style(
					style.FontSize(uiFontBind(TypeFootnote)),
					style.TextColor(func() style.Color {
						_, tone := updateStatusText()
						switch tone {
						case 1:
							return ThemeDanger()
						case 2:
							return ThemePrimaryText()
						default:
							return ThemeSecondaryText()
						}
					}),
				)
			})

			ui.Show(func() bool {
				return !readUpdate().installing
			}, func() {
				ui.Show(func() bool {
					s := readUpdate()
					_, canInstall := archiveClient(st).(appUpdateInstallClient)
					return s.done && s.available && s.installable && canInstall
				}, func() {
					Button(ButtonOpts{
						Key:      "btn-about-install-update",
						Text:     locale.T("setExtUpdateAndRelaunch"),
						Variant:  ButtonPrimary,
						Disabled: isChecking,
						OnClick: func() {
							if installer, ok := archiveClient(st).(appUpdateInstallClient); ok {
								requestAppUpdateInstallFromAbout(st, installer)
							}
						},
					})
				}, func() {
					ui.Show(func() bool {
						s := readUpdate()
						return s.done && s.available && s.url != ""
					}, func() {
						Button(ButtonOpts{
							Key:     "btn-about-download",
							Text:    locale.T("setExtOpenDownloadPage"),
							Variant: ButtonSecondary,
							OnClick: func() {
								globalAboutState.mu.Lock()
								u := globalAboutState.status.URL
								globalAboutState.mu.Unlock()
								if u != "" {
									openExternalURL(u)
								}
							},
						})
					})
				})

				Button(ButtonOpts{
					Key:      "btn-about-check-update",
					Text:     locale.T("setExtCheckUpdate"),
					Variant:  ButtonSecondary,
					Disabled: isChecking,
					Loading:  isChecking,
					OnClick:  func() { startUpdateCheck(st) },
				})
			})
		})
	renderAboutUpdateConfirmDialog(st)
}

// renderAboutDiagnosticsControls 渲染「导出诊断日志」行的状态文本与按钮，只读快照。
func renderAboutDiagnosticsControls(st *SettingsState) {
	readDiag := func() (exporting bool, diagMsg, diagErr string) {
		st.domainSignal(settingsDomainPage).Get()
		globalAboutState.mu.Lock()
		exporting = globalAboutState.exporting
		diagMsg = globalAboutState.diagMsg
		diagErr = globalAboutState.diagErr
		globalAboutState.mu.Unlock()
		return
	}
	isExporting := func() bool {
		exporting, _, _ := readDiag()
		return exporting
	}
	diagText := func() (string, bool, bool) {
		exporting, diagMsg, diagErr := readDiag()
		switch {
		case exporting:
			return locale.T("setExtExporting"), false, false
		case diagErr != "":
			return diagErr, true, false
		case diagMsg != "":
			return diagMsg, false, true
		default:
			return "", false, false
		}
	}

	ui.Row().Key("row-about-diag-controls").
		Style(style.Align(style.Center), style.Gap(Space3)).
		Children(func() {
			ui.Show(func() bool {
				msg, _, _ := diagText()
				return msg != ""
			}, func() {
				diagSingle := func() bool {
					_, isErr, single := diagText()
					return !isErr && single
				}
				ui.Text(func() string {
					msg, _, _ := diagText()
					return msg
				}).Style(
					style.FontSize(uiFontBind(TypeFootnote)),
					style.TextColor(func() style.Color {
						_, isErr, _ := diagText()
						if isErr {
							return ThemeDanger()
						}
						return ThemeSecondaryText()
					}),
					style.When(diagSingle, style.Of(style.SingleLine(true), style.MinWidth(0))),
				).Tooltip(func() string {
					msg, isErr, single := diagText()
					if single && !isErr {
						return msg
					}
					return ""
				})
			})

			Button(ButtonOpts{
				Key:      "btn-about-export-diag",
				Text:     locale.T("setExtExportEllipsis"),
				Variant:  ButtonSecondary,
				Disabled: isExporting,
				Loading:  isExporting,
				OnClick:  func() { startDiagnosticsExport(st, aboutDiagnosticsClient(st)) },
			})
		})
}

// diagnosticsExportFileName 生成诊断日志的默认文件名：mcode-diagnostics-<yyyyMMdd-HHmmss>.log。
func diagnosticsExportFileName(now time.Time) string {
	return "mcode-diagnostics-" + now.Format("20060102-150405") + ".log"
}

// diagnosticsSaveDialog 是可注入的保存对话框，测试时替换以避免弹出真实窗口。
var diagnosticsSaveDialog = defaultDiagnosticsSaveDialog

// defaultDiagnosticsSaveDialog 唤起系统原生保存对话框，返回用户选择的路径；取消时路径为空。
func defaultDiagnosticsSaveDialog(defaultPath string) (string, error) {
	return mygo.Dialog.Save(mygo.SaveDialogOptions{
		Title:       locale.T("setExtAboutExportDiag"),
		DefaultPath: defaultPath,
		ButtonLabel: locale.T("setExtExport"),
		Filters: []mygo.FileFilter{
			{Name: locale.T("setExtExportFileFilter"), Extensions: []string{"log"}},
		},
		CreateDirectories: true,
	})
}

// startDiagnosticsExport 弹保存对话框并后台导出诊断日志，结果写入关于页状态。
func startDiagnosticsExport(st *SettingsState, client appDiagnosticsClient) {
	if client == nil {
		return
	}

	globalAboutState.mu.Lock()
	if globalAboutState.exporting {
		globalAboutState.mu.Unlock()
		return
	}
	globalAboutState.exporting = true
	globalAboutState.diagMsg = ""
	globalAboutState.diagErr = ""
	globalAboutState.mu.Unlock()

	if st != nil {
		st.publish(settingsDomainPage)
	}

	go runDiagnosticsExport(st, client)
}

// runDiagnosticsExport 同步执行一次诊断日志导出并写入页面状态；拆出便于单元测试直接驱动。
func runDiagnosticsExport(st *SettingsState, client appDiagnosticsClient) {
	defaultPath := filepath.Join(downloadsDir(), diagnosticsExportFileName(time.Now()))
	path, err := diagnosticsSaveDialog(defaultPath)
	if err == nil && path != "" {
		err = client.ExportDiagnosticsTo(path)
	}

	globalAboutState.mu.Lock()
	globalAboutState.exporting = false
	if err != nil {
		globalAboutState.diagErr = err.Error()
		globalAboutState.diagMsg = ""
	} else if path != "" {
		globalAboutState.diagMsg = locale.T("setExtExportedTo", "path", path)
		globalAboutState.diagErr = ""
	}
	globalAboutState.mu.Unlock()

	if st != nil {
		st.publish(settingsDomainPage)
	}
}

// renderAboutCLIControls 渲染「命令行工具」行的状态文本与安装按钮，只读快照。
func renderAboutCLIControls(st *SettingsState) {
	readCLI := func() (installing bool, cliMsg, cliErr string) {
		st.domainSignal(settingsDomainPage).Get()
		globalAboutState.mu.Lock()
		installing = globalAboutState.installingCLI
		cliMsg = globalAboutState.cliMsg
		cliErr = globalAboutState.cliErr
		globalAboutState.mu.Unlock()
		return
	}
	isInstalling := func() bool {
		installing, _, _ := readCLI()
		return installing
	}
	cliText := func() (string, bool) {
		_, cliMsg, cliErr := readCLI()
		if cliErr != "" {
			return cliErr, true
		}
		if cliMsg != "" {
			return cliMsg, false
		}
		return "", false
	}

	ui.Row().Key("row-about-cli-controls").
		Style(style.Align(style.Center), style.Gap(Space3)).
		Children(func() {
			ui.Show(func() bool {
				msg, _ := cliText()
				return msg != ""
			}, func() {
				cliOK := func() bool {
					_, isErr := cliText()
					return !isErr
				}
				ui.Text(func() string {
					msg, _ := cliText()
					return msg
				}).Style(
					style.FontSize(uiFontBind(TypeFootnote)),
					style.TextColor(func() style.Color {
						_, isErr := cliText()
						if isErr {
							return ThemeDanger()
						}
						return ThemeSecondaryText()
					}),
					style.When(cliOK, style.Of(style.SingleLine(true), style.MinWidth(0))),
				).Tooltip(func() string {
					msg, isErr := cliText()
					if !isErr {
						return msg
					}
					return ""
				})
			})

			Button(ButtonOpts{
				Key:      "btn-about-install-cli",
				Text:     locale.T("setExtAboutInstallCLI"),
				Variant:  ButtonSecondary,
				Disabled: isInstalling,
				Loading:  isInstalling,
				OnClick:  func() { startAboutCLIInstall(st) },
			})
		})
}
