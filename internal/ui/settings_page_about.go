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
	dot := renderUnreadDot(key).Label(locale.T("setExtUpdateAvailableLabel"))
	progress := float32(1)
	if !reduceMotion() {
		if appearing {
			// TODO(mygo 1.0): .Jump is not in 1.0: see docs/ui/migration.md
			dot.Jump("update-dot", 0)
		}
		// TODO(mygo 1.0): animations keyed on an element are gone: make an animated value once (ui.AnimateTo, ui.Spring) or set Style.Transition
		progress = dot.AnimateTo("update-dot", 1, ui.Animation{Duration: animateDuration(DurFast), Ease: motionEaseStandard})
	}
	// TODO(mygo 1.0): .Opacity is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
	return dot.Scale(progress, progress).Opacity(progress)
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
		st.invalidate()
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

	st.invalidate()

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
	c := ui.Current()
	ui.Column().Key("about-changelog-content").Style(ui.Style{Width: style.Fill}).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, version := range changelogVersions() {
			expanded := aboutChangelogExpanded[version.Version]
			header := ui.ButtonBase().Key("about-changelog-header-" + version.Version).
				Label(locale.T("setExtAboutVersionA11y", "version", version.Version)).
				Expanded(expanded).
				Style(ui.Style{Padding: style.Pad(settingsRowPadY, settingsRowPadX), Radius: RadiusLG})
			focusRing(header)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if header.Hovered() {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				header.Background(ThemeHover())
			} else {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				header.Background(style.Transparent)
			}
			header.OnClick(func() {
				aboutChangelogExpanded[version.Version] = !expanded
				st.invalidate()
			})
			header.Children(func() {
				ui.Row().Key("about-changelog-row-" + version.Version).
					Style(ui.Style{Grow: 1, Align: style.Center, Justify: style.SpaceBetween}).
					Children(func() {
						ui.Text(version.Version).Style(ui.Style{FontSize: uiFont(TypeProse), TextColor: ThemePrimaryText()})
						icon := IconChevronRight()
						if expanded {
							icon = IconChevronDown()
						}
						ui.Icon(icon).Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeSecondaryText()})
					})
			})
			motionUnfoldBody("about-changelog-unfold-"+version.Version, expanded, func() {
				ui.Column().Key("about-changelog-body-" + version.Version).Style(ui.Style{Width: style.Fill, Padding: style.Pad(settingsRowPadY, settingsRowPadX)}).Children(func() {
					// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
					markdown.View(c.Key("about-changelog-markdown-"+version.Version), version.Body, swarmReportMarkdownOptions(st.chat, TypeBody))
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
	loadAboutPageData(st)

	globalAboutState.mu.Lock()
	hasUpdate := globalAboutState.hasUpdate
	hasDiag := globalAboutState.hasDiag
	hasCLI := globalAboutState.hasCLI
	globalAboutState.mu.Unlock()

	for _, s := range aboutFooterRows {
		if !aboutFooterRowVisible(s.ID, hasUpdate, hasDiag, hasCLI) {
			continue
		}
		if key := aboutRowDivider(s.ID); key != "" {
			renderSettingsDivider(key)
		}
		renderSettingsTreeSetting(st, s)
	}
}

func renderAboutVersionValue(st *SettingsState) {
	ui.Text(aboutVersion(st)).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
}

func renderAboutDataDirValue(st *SettingsState) {
	migrationErr := datadir.MigrationError()
	ui.Row().Key("about-data-dir-value").Style(ui.Style{Align: style.Center, Gap: Space3}).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if migrationErr != nil {
			ui.Column().Key("about-data-dir-path").Style(ui.Style{Grow: 1, Gap: Space1}).Children(func() {
				ui.Text(st.dataDir).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
				ui.Text(locale.T("setExtMigrationFailed", "err", migrationErr.Error())).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger(), Width: style.Fill})
			})
		} else {
			// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			ui.Text(st.dataDir).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, Grow: 1, MinWidth: style.Px(0)}).Shrink(1).Tooltip(st.dataDir)
		}
		if datadir.Pinned() {
			return
		}
		Button(ButtonOpts{
			Key:     "btn-about-change-data-dir",
			Text:    locale.T("setExtChangeEllipsis"),
			Variant: ButtonSecondary,
			OnClick: func() { startAboutDataDirChange(st) },
		})
	})

	globalAboutState.mu.Lock()
	target := globalAboutState.dataDirTarget
	open := globalAboutState.dataDirConfirm
	errMsg := globalAboutState.dataDirErr
	globalAboutState.mu.Unlock()
	RenderConfirmDialog(ConfirmDialog{
		Key:          "about-data-dir-move",
		Open:         open,
		Tone:         ConfirmSafe,
		Title:        locale.T("setExtSheetDataDirMove"),
		Body:         target,
		ConfirmLabel: locale.T("setExtSheetDataDirMoveBtn"),
		Footer: func() {
			if errMsg != "" {
				ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			}
		},
		OnCancel: func() {
			clearAboutDataDirChange()
			st.invalidate()
		},
		OnConfirm: func() {
			confirmAboutDataDirMove(st, target)
		},
	})
}

func confirmAboutDataDirMove(st *SettingsState, target string) {
	if err := datadir.SetPending(st.dataDir, target); err != nil {
		globalAboutState.mu.Lock()
		globalAboutState.dataDirErr = err.Error()
		globalAboutState.mu.Unlock()
		st.invalidate()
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
		st.invalidate()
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
	globalAboutState.mu.Lock()
	checking := globalAboutState.checking
	done := globalAboutState.done
	status := globalAboutState.status
	errMsg := globalAboutState.errMsg
	installing := globalAboutState.installing
	progress := globalAboutState.progress
	globalAboutState.mu.Unlock()
	installer, canInstall := archiveClient(st).(appUpdateInstallClient)

	ui.Row().Key("row-about-update-controls").
		Style(ui.Style{Align: style.Center, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case installing:
				ui.Text(locale.T("setExtDownloadingPct", "pct", fmt.Sprintf("%.0f", progress*100))).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			case checking:
				ui.Text(locale.T("setExtChecking")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			case errMsg != "":
				ui.Text(errMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			case done && status.Available:
				ui.Text(locale.T("setExtNewVersionFound", "version", status.Latest)).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
			case done:
				ui.Text(locale.T("setExtUpToDate")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			}

			if installing {
				return
			}
			if done && status.Available && status.Installable && canInstall {
				Button(ButtonOpts{
					Key:      "btn-about-install-update",
					Text:     locale.T("setExtUpdateAndRelaunch"),
					Variant:  ButtonPrimary,
					Disabled: checking,
					OnClick:  func() { requestAppUpdateInstallFromAbout(st, installer) },
				})
			} else if done && status.Available && status.URL != "" {
				Button(ButtonOpts{
					Key:     "btn-about-download",
					Text:    locale.T("setExtOpenDownloadPage"),
					Variant: ButtonSecondary,
					OnClick: func() { openExternalURL(status.URL) },
				})
			}

			Button(ButtonOpts{
				Key:      "btn-about-check-update",
				Text:     locale.T("setExtCheckUpdate"),
				Variant:  ButtonSecondary,
				Disabled: checking,
				Loading:  checking,
				OnClick:  func() { startUpdateCheck(st) },
			})
		})
	renderAboutUpdateConfirmDialog(st)
}

// renderAboutDiagnosticsControls 渲染「导出诊断日志」行的状态文本与按钮，只读快照。
func renderAboutDiagnosticsControls(st *SettingsState) {
	globalAboutState.mu.Lock()
	exporting := globalAboutState.exporting
	diagMsg := globalAboutState.diagMsg
	diagErr := globalAboutState.diagErr
	globalAboutState.mu.Unlock()

	ui.Row().Key("row-about-diag-controls").
		Style(ui.Style{Align: style.Center, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case exporting:
				ui.Text(locale.T("setExtExporting")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			case diagErr != "":
				ui.Text(diagErr).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			case diagMsg != "":
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(diagMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1).Tooltip(diagMsg)
			}

			Button(ButtonOpts{
				Key:      "btn-about-export-diag",
				Text:     locale.T("setExtExportEllipsis"),
				Variant:  ButtonSecondary,
				Disabled: exporting,
				Loading:  exporting,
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
		st.invalidate()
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
		st.invalidate()
	}
}

// renderAboutCLIControls 渲染「命令行工具」行的状态文本与安装按钮，只读快照。
func renderAboutCLIControls(st *SettingsState) {
	globalAboutState.mu.Lock()
	installing := globalAboutState.installingCLI
	cliMsg := globalAboutState.cliMsg
	cliErr := globalAboutState.cliErr
	globalAboutState.mu.Unlock()

	ui.Row().Key("row-about-cli-controls").
		Style(ui.Style{Align: style.Center, Gap: Space3}).
		Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case cliErr != "":
				ui.Text(cliErr).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			case cliMsg != "":
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Text(cliMsg).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1, MinWidth: style.Px(0)}).Shrink(1).Tooltip(cliMsg)
			}

			Button(ButtonOpts{
				Key:      "btn-about-install-cli",
				Text:     locale.T("setExtAboutInstallCLI"),
				Variant:  ButtonSecondary,
				Disabled: installing,
				Loading:  installing,
				OnClick:  func() { startAboutCLIInstall(st) },
			})
		})
}
