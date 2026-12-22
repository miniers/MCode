package mcodeui

import (
	"runtime"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

func stalledAlertVisible(st *SettingsState) bool {
	if st == nil {
		return true
	}
	st.domainSignal(settingsDomainCfg).Get()
	return st.cfg.Notifications.StalledAlertEnabled()
}

func trayEnabledVisible(st *SettingsState) bool {
	if st == nil {
		return true
	}
	st.domainSignal(settingsDomainCfg).Get()
	return st.cfg.Startup.ShowTrayIcon
}

// permissionModeChoices 返回默认权限档位的选项，包含只读档位。
func permissionModeChoices() []choiceOption {
	return []choiceOption{
		{Value: config.ModeReadOnly, LabelKey: "setPageGenModeReadOnly"},
		{Value: config.ModeSupervised, LabelKey: "setPageGenModeSupervised"},
		{Value: config.ModeAuto, LabelKey: "setPageGenModeAuto"},
		{Value: config.ModeFullAccess, LabelKey: "setPageGenModeFullAccess"},
	}
}

// permissionModeKnown 判断权限档位在界面上是否有对应选项。
func permissionModeKnown(mode string) bool {
	if mode == config.ModeAutoAcceptEdits {
		return true
	}
	for _, opt := range permissionModeChoices() {
		if opt.Value == mode {
			return true
		}
	}
	return false
}

func trayIconTitleKey(goos string) string {
	if goos == "windows" {
		return "setPageGenTrayIcon"
	}
	return "setPageGenMenubarIcon"
}

func trayIconTitle(goos string) string {
	return locale.T(trayIconTitleKey(goos))
}

// pageGeneral 是「通用」页：常规、通知与提示音、窗口与托盘、快捷键、外部应用与终端及高级设置。
var pageGeneral = settingsPage{
	ID:       "general",
	Title:    "通用",
	TitleKey: "setCoreNavGeneral",
	Icon:     IconSettings(),
	Keywords: []string{"语言", "权限", "通知", "提示音", "启动", "托盘", "快捷键", "终端", "打开方式", "端口"},
	Sections: []settingsSection{
		{
			ID:       "general.basic",
			Title:    "常规",
			TitleKey: "setPageGenSecBasic",
			Rows: []setting{
				{
					ID:       "row-language",
					TitleKey: "settingsLanguageTitle",
					Aliases:  []string{"语言", "界面语言", "Language"},
					Control: choice(
						val(func(c *config.Config) *string { return &c.Appearance.Language }, config.LanguageSystem),
						[]choiceOption{
							{Value: config.LanguageSystem, LabelKey: "commonSystem"},
							{Value: config.LanguageZhHans, Label: i18n.Autonym("zh-Hans")},
							{Value: config.LanguageEn, Label: i18n.Autonym("en")},
						},
					),
				},
				{
					ID:       "row-mode",
					TitleKey: "setPageGenDefaultPermission",
					Aliases: []string{
						"新会话默认权限档位", "权限档位", "权限模式", "重启", "只读", "监督",
						"自动", "完全访问", "审批",
					},
					Lock: "mode",
					// 仅在被启动参数锁定时才显示启动档位；Open() 会重读磁盘，直接看配置会把锁定态显示成旧档（E-03）。
					Control: choice(
						val(func(c *config.Config) *string { return &c.Permissions.Mode }, config.ModeFullAccess),
						permissionModeChoices(),
					).withDisplay(func(st *SettingsState) string {
						mode := st.launchPermissionMode()
						if mode == "" {
							mode = st.cfg.Permissions.Mode
						}
						if mode == config.ModeAutoAcceptEdits {
							return config.ModeAuto
						}
						return mode
					}),
					Status: func(st *SettingsState, locked bool) string {
						if locked {
							if launch := st.launchPermissionMode(); launch != "" {
								return locale.T("setPageGenModeLaunchCurrent", "mode", launch)
							}
							return locale.T("setPageGenModeLaunch")
						}
						// 配置里是界面不认识的档位时没有一个选项能高亮，这里把当前值写出来。
						if mode := st.cfg.Permissions.Mode; !permissionModeKnown(mode) {
							return locale.T("setPageGenModeUnknown", "mode", mode)
						}
						return ""
					},
				},
			},
		},
		{
			ID:       "general.notifications",
			Title:    "通知与提示音",
			TitleKey: "setPageGenSecNotifications",
			Rows: []setting{
				{
					ID:       "row-notify",
					TitleKey: "setPageGenNotifyFinished",
					Aliases:  []string{"完成", "轮次结束", "系统通知"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Notifications.NotifyWhenFinished }, true)),
				},
				{
					ID:       "row-notify-approval",
					TitleKey: "setPageGenNotifyApproval",
					Aliases:  []string{"审批", "请求", "系统通知"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Notifications.NotifyOnApproval }, true)),
				},
				{
					ID:       "row-notify-stalled",
					TitleKey: "setPageGenNotifyStalled",
					Aliases:  []string{"卡住", "无进展", "提醒", "系统通知"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Notifications.NotifyWhenStalled }, true)),
				},
				{
					ID:       "row-stalled-minutes",
					TitleKey: "setPageGenStalledMinutes",
					Aliases:  []string{"无进展多久算卡住", "卡住判定", "分钟", "默认", "阈值"},
					Visible:  stalledAlertVisible,
					Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Notifications.StalledAlertMinutes }, config.DefaultStalledAlertMinutes), func() string { return locale.T("setPageUnitMinutes") }, 1, 120),
				},
				{
					ID:       "row-finish-sound",
					TitleKey: "setPageGenFinishSound",
					Aliases:  []string{"提示音", "声音", "结束"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Notifications.PlayFinishSound }, true)),
				},
				{
					ID:       "row-chime-attention",
					TitleKey: "setPageGenChimeAttention",
					Aliases:  []string{"提示音", "声音", "提问", "决策", "介入"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Notifications.ChimeWhenAttentionNeeded }, true)),
				},
			},
		},
		{
			ID:       "general.startup",
			Title:    "窗口与托盘",
			TitleKey: "setPageGenSecStartup",
			Rows: []setting{
				{
					ID:       "row-open-at-login",
					TitleKey: "setPageGenOpenAtLogin",
					Aliases:  []string{"登录", "开机启动", "自启动", "Open at Login"},
					Visible:  func(*SettingsState) bool { return openAtLoginPackaged() },
					Control:  custom(renderOpenAtLogin),
				},
				{
					ID:       "row-tray",
					TitleKey: trayIconTitleKey(runtime.GOOS),
					Aliases:  []string{"菜单栏", "托盘", "图标", "重启", "会话数"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Startup.ShowTrayIcon }, true)),
				},
				{
					ID:       "row-tray-quota",
					Visible:  func(st *SettingsState) bool { return runtime.GOOS == "darwin" && trayEnabledVisible(st) },
					TitleKey: "setPageGenTrayQuota",
					Aliases:  []string{"菜单栏", "额度", "百分比", "账号"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Startup.TrayShowQuota }, false)),
				},
				{
					ID:       "row-quit-action",
					Visible:  trayEnabledVisible,
					TitleKey: "setPageGenQuitAction",
					Aliases:  []string{"关闭窗口", "退出", "托盘", "最小化"},
					Control: choice(
						val(func(c *config.Config) *string { return &c.Startup.QuitAction }, config.QuitActionQuit),
						[]choiceOption{
							{Value: config.QuitActionQuit, LabelKey: "setPageGenQuitApp"},
							{Value: config.QuitActionMinimizeToTray, LabelKey: "setPageGenMinimizeTray"},
						},
					).withDisplay(func(st *SettingsState) string {
						if v := st.cfg.Startup.QuitAction; v != "" {
							return v
						}
						return config.QuitActionQuit
					}),
				},
			},
		},
		{
			ID:       "general.shortcuts",
			Title:    "快捷键",
			TitleKey: "setPageGenSecShortcuts",
			Rows: []setting{
				{
					ID:       "row-global-shortcut",
					TitleKey: "setPageGenGlobalShortcut",
					Aliases:  []string{"快捷键组合", "唤起窗口", "全局热键", "重启"},
					// 开关与组合输入框是一个整体，输入框的防抖草稿在 settings_extra.go 里维护。
					Control: customFullWidth(renderGlobalShortcutControl),
				},
				{
					ID:       "row-shortcuts-all",
					TitleKey: "setPageGenAllShortcuts",
					Aliases:  []string{"快捷键表", "快捷键分组"},
					Control: link(func(st *SettingsState) string {
						return locale.T("setPageCountItems", "count", len(shortcutDefaults()))
					}, "shortcuts"),
				},
			},
		},
		{
			ID:       "general.external",
			Title:    "外部应用与终端",
			TitleKey: "setPageGenSecExternal",
			Rows: []setting{
				{
					ID:       "row-terminal-shell",
					TitleKey: "setPageWbDefaultTerminal",
					Aliases:  []string{"终端", "shell", "zsh", "bash", "fish", "iterm"},
					Control:  terminalShellControl{},
				},
				{
					ID:       "row-command-shell",
					TitleKey: "setPageWbCommandShell",
					Aliases:  []string{"命令", "shell", "bash", "Git Bash", "PowerShell", "pwsh"},
					Visible:  func(*SettingsState) bool { return runtime.GOOS == "windows" },
					Control:  commandShellControl{},
				},
				{
					ID:       "row-workbench-open-in",
					TitleKey: "setPageWbOpenIn",
					Aliases:  []string{"打开方式", "编辑器", "应用", "open in", "finder", "vscode", "cursor", "zed"},
					Control: link(func(st *SettingsState) string {
						return locale.T("setPageWbOpenInAppsCount", "count", len(st.openInAppsDraft()))
					}, "open-in"),
				},
			},
		},
		{
			ID:        "advanced.general",
			Title:     "高级",
			TitleKey:  "setPageAdvanced",
			Collapsed: true,
			Rows: []setting{
				{
					ID:       "row-notify-foreground",
					TitleKey: "setPageGenNotifyForeground",
					Aliases:  []string{"前台", "系统通知"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Notifications.NotifyWhenForeground }, false)),
				},
				{
					ID:      "row-notify-webhook",
					Title:   "Webhook",
					Aliases: []string{"webhook", "飞书", "钉钉", "推送", "通知"},
					Control: text(val(func(c *config.Config) *string { return &c.Notifications.WebhookURL }, ""), "https://open.feishu.cn/open-apis/bot/v2/hook/...").withKeyboard(ui.KeyboardURL),
				},
				{
					ID:       "row-terminal-scrollback-lines",
					TitleKey: "setPageWbScrollbackLines",
					Aliases:  []string{"终端", "缓冲区", "行数", "scrollback", "历史"},
					Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Workbench.TerminalScrollbackLines }, config.DefaultTerminalScrollback), func() string { return locale.T("setPageWbUnitLines") }, config.MinTerminalScrollback, 100000),
				},
				{
					ID:       "row-browser-quick-ports",
					TitleKey: "setPageWbQuickPorts",
					Aliases:  []string{"浏览器", "端口", "预览", "port", "localhost", "逗号"},
					Control:  text(val(func(c *config.Config) *string { return &c.Workbench.BrowserQuickPorts }, ""), "3000, 5173, 8080, 4321").withKeyboard(ui.KeyboardASCII),
				},
			},
		},
	},
}

// 注册到页面树放在 init 里：包级变量不能引用页面的初始值，否则会和渲染链形成初始化循环。
func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageGeneral)
}

// renderPageGeneral 渲染通用页；渲染器只认页面树，保留这个入口给既有调用方。
func renderPageGeneral(st *SettingsState) {
	renderSettingsTreePage(st, pageGeneral)
}
