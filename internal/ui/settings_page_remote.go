package mcodeui

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

// remoteServiceRunning 判断远程控制服务是否真的在跑：页面与各 section 共用这一处判定，
// 免得两边的“运行中”理解不一，出现只在运行时可用的控件在停服时被点。
func remoteServiceRunning(status RemoteStatus) bool {
	return status.State == RemoteStateRunning
}

// pageRemote 是「远程控制」页：服务、配对、局域网入口、Tailscale、HTTPS 与手机推送。
// 停服后服务状态、设备、网络与 Tailscale 节点配置常驻，运行态区块与行由各自的 Visible 收起。
var pageRemote = settingsPage{
	ID:       "remote",
	Title:    "远程控制",
	TitleKey: "setCoreNavRemote",
	Icon:     IconSmartphone(),
	Keywords: []string{"remote", "mobile", "phone", "kanban", "pair", "qr", "qrcode", "lan", "device", "tls", "https", "cert", "domain", "token", "tailscale", "push", "远程", "手机", "看板", "移动端", "配对", "二维码", "局域网", "设备", "撤销", "重启", "端口", "入口", "证书", "域名", "令牌", "推送", "通知"},
	Load:     remotePageLoad,
	Sections: []settingsSection{
		{ID: "remote.status", Title: "服务状态", TitleKey: "setPageRemoteSecStatus", Rows: append(append([]setting{}, remoteStatusSection.Rows...), remoteErrorSection.Rows...)},
		{ID: "remote.devices", Title: "设备", TitleKey: "setPageRemoteSecDevices", Rows: append(append(append([]setting{}, remotePairSection.Rows...), remotePairingSection.Rows...), remoteDeviceListSection.Rows...)},
		{ID: "remote.network", Title: "网络", TitleKey: "setPageRemoteSecNetwork", Rows: append(append([]setting{}, remoteLANSettingsSection.Rows...), remotePortsSection.Rows...)},
		remoteTailscaleSection,
		remoteTLSSection,
		remotePushSection,
	},
}

func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageRemote)
}

// remoteStatusSection 是服务开关与运行状态；重启服务放在状态行里，只在运行中可用。
var remoteStatusSection = settingsSection{
	ID:       "remote.status",
	Title:    "服务状态",
	TitleKey: "setPageRemoteSecStatus",
	Rows: []setting{
		{
			ID:       "row-remote-enabled",
			TitleKey: "setPageRemoteEnabled",
			Aliases:  []string{"开关", "启动", "关闭", "服务", "手机连接"},
			Control:  remoteEnabledControl{},
		},
		{
			ID:       "row-remote-status",
			TitleKey: "setPageRemoteStatus",
			Aliases:  []string{"端口", "已连接", "运行中", "已停止", "重启"},
			Control:  remoteStatusControl{},
			Status:   remoteStatusValue,
		},
	},
}

// remoteErrorSection 只在服务启动失败时出现：错误原文是运行时值，不是常态说明。
var remoteErrorSection = settingsSection{
	ID:    "remote.status-error",
	Title: "",
	Rows: []setting{{
		Visible:  remoteErrorVisible,
		ID:       "row-remote-error",
		TitleKey: "setPageRemoteError",
		Aliases:  []string{"错误", "失败", "原因", "启动失败"},
		Control:  remoteValueControl{},
		Status: func(st *SettingsState, _ bool) string {
			st.domainSignal(settingsDomainRemote).Get()
			st.mu.Lock()
			defer st.mu.Unlock()
			msg := st.remote.status.Error
			if msg == "" {
				msg = st.remote.err
			}
			if msg == "" {
				msg = locale.T("setPageRemoteUnknownErr")
			}
			return msg
		},
	}},
}

// remotePairSection 是配对新设备的入口。
var remotePairSection = settingsSection{
	ID:       "remote.devices",
	Title:    "连接设备",
	TitleKey: "setPageRemoteSecConnect",
	Rows: []setting{{
		ID:       "row-remote-pair",
		TitleKey: "setPageRemoteAddDevice",
		Aliases:  []string{"配对", "新设备", "二维码", "授权码", "添加"},
		Control:  remotePairControl{},
		// 配对失败时卡片不会打开，错误只能挂在按钮行右侧，否则用户看不到原因。
		Status: remotePairStatus,
	}},
}

// remotePairStatus 在配对卡没打开时显示配对失败原因。
func remotePairStatus(st *SettingsState, _ bool) string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.remote.pairingOpen && remoteServiceRunning(st.remote.status) {
		return ""
	}
	return st.remote.pairingErr
}

// remotePairingSection 是配对进行中的卡片：二维码、配对码、入口切换与操作按钮。
var remotePairingSection = settingsSection{
	ID:       "remote.pairing",
	Title:    "配对码",
	TitleKey: "setPageRemoteSecPairing",
	Rows: []setting{{
		Visible: remotePairingVisible,
		ID:      "row-remote-pairing",
		Title:   "",
		Aliases: []string{"配对码", "配对", "二维码", "授权", "设备"},
		Control: custom(func(st *SettingsState) { renderRemotePairingBlock(st) }),
	}},
}

// remoteDeviceListSection 是已授权设备列表，空态与错误态也画在同一行里。
var remoteDeviceListSection = settingsSection{
	ID:       "remote.device-list",
	Title:    "已授权设备",
	TitleKey: "setPageRemoteSecAuthDevices",
	Rows: []setting{{
		ID:      "row-remote-devices",
		Title:   "",
		Aliases: []string{"已授权设备", "设备", "撤销", "重命名", "授权"},
		Control: custom(func(st *SettingsState) { renderRemoteDevicesBlock(st) }),
	}},
}

// remoteLANSettingsSection 是局域网入口地址，只在服务运行时出现。
var remoteLANSettingsSection = settingsSection{
	ID:       "remote.network",
	Title:    "局域网访问",
	TitleKey: "setPageRemoteSecLAN",
	Rows: []setting{{
		Visible:  remoteRunningState,
		ID:       "row-remote-entry",
		TitleKey: "setPageRemoteEntryAddr",
		Aliases:  []string{"地址", "局域网", "IP", "复制", "入口"},
		Control:  remoteEntryControl{},
		Status:   remoteEntryStatus,
	}},
}

// remotePushSection 是手机推送开关与订阅数，只在服务运行时出现。
var remotePushSection = settingsSection{
	ID:       "remote.push",
	Title:    "手机推送",
	TitleKey: "setPageRemoteSecPush",
	Visible:  func(st *SettingsState) bool { return remoteRunningState(st) },
	Rows: []setting{
		{
			ID:       "row-remote-push-enabled",
			TitleKey: "setPageRemotePushEnabled",
			Aliases:  []string{"应用关闭时也推送", "推送", "通知", "Web Push", "离线推送"},
			Control:  remotePushToggleControl{},
		},
		{
			ID:       "row-remote-push-subscriptions",
			TitleKey: "setPageRemotePushSubs",
			Aliases:  []string{"订阅", "测试推送", "设备", "推送"},
			Control:  remotePushTestControl{},
			Status:   remotePushStatus,
		},
	},
}

// remotePortsSection 是监听端口与额外允许的访问域名；改动后要重启服务才生效。
var remotePortsSection = settingsSection{
	ID:       "remote.ports",
	Title:    "网络端口与域名",
	TitleKey: "setPageRemoteSecPorts",
	Rows: []setting{
		{
			ID:       "row-remote-port",
			TitleKey: "setPageRemotePort",
			Aliases:  []string{"端口", "43117", "监听", "重启"},
			Control:  remotePortControl{},
			Status:   remotePortStatus,
		},
		{
			ID:       "row-remote-hosts",
			TitleKey: "setPageRemoteHosts",
			Aliases:  []string{"域名", "hosts", "访问", "自定义域名", "重启"},
			Control:  remoteHostsControl{},
			Status:   remotePortStatus,
		},
	},
}

// remotePageLoad 拉取远程页的运行时数据，并在服务停止时清掉只属于运行态的确认标记。
func remotePageLoad(st *SettingsState) {
	st.mu.Lock()
	running := remoteServiceRunning(st.remote.status)
	if !running {
		// 重置确认框只由 Tailscale 区块渲染，服务停了还留着标记会在下次启动时突然弹窗。
		st.remote.tailscaleResetConfirm = false
	}
	if !st.remote.portInit {
		st.remote.portText = fmt.Sprintf("%d", remoteListenPort(st.cfg.Remote.Listen))
		st.remote.portInit = true
	}
	if !st.remote.tlsFieldsInit {
		st.remote.tlsDomainText = st.cfg.Remote.TLSDomain
		st.remote.tlsPortText = fmt.Sprintf("%d", remoteTLSListenPort(st.cfg.Remote.TLSListen))
		st.remote.tlsFieldsInit = true
	}
	statusLoaded := st.remote.statusLoaded
	devicesLoaded := st.remote.devicesLoaded
	busy := st.remote.busy
	tlsLoaded, tlsBusy := st.remote.tlsLoaded, st.remote.tlsBusy
	tlsConfigured := strings.TrimSpace(st.cfg.Remote.TLSListen) != "" ||
		strings.TrimSpace(st.cfg.Remote.TLSDomain) != "" || st.remote.tls.StartedURL != ""
	tsLoaded, tsBusy := st.remote.tailscaleLoaded, st.remote.tailscaleBusy
	st.mu.Unlock()

	if !statusLoaded && !busy {
		loadRemoteStatus(st)
	}
	if !devicesLoaded {
		loadRemoteDevices(st)
	}
	// TLS 与 Tailscale 的状态只在对应区块可能显示时才拉，停服时不必打后端。
	if (running || tlsConfigured) && !tlsLoaded && !tlsBusy {
		loadRemoteTLSStatus(st)
	}
	if running && !tsLoaded && !tsBusy {
		loadRemoteTailscaleStatus(st)
	}
}

// renderPageRemote 渲染远程控制页；结构与运行时区块都在 pageRemote 里声明。
// 三个确认框由触发的行自己渲染，页面这里不再兜底。
func renderPageRemote(st *SettingsState) {
	renderSettingsTreePage(st, pageRemote)
}

// remoteRunningState 是“服务运行中”的可见性判断，供各 section 共用。
func remoteRunningState(st *SettingsState) bool {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	return remoteServiceRunning(st.remote.status)
}

// remoteErrorVisible 判断是否要显示启动失败区块。
func remoteErrorVisible(st *SettingsState) bool {
	st.domainSignal(settingsDomainRemote).Get()
	st.domainSignal(settingsDomainCfg).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.remote.status.State == RemoteStateError {
		return true
	}
	return st.remote.err != "" && !remoteServiceRunning(st.remote.status) && st.cfg.Remote.Enabled
}

// remotePairingVisible 判断配对卡片是否要出现：只有配对进行中且服务在跑时才有码可扫。
func remotePairingVisible(st *SettingsState) bool {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.remote.pairingOpen && remoteServiceRunning(st.remote.status)
}

// remoteStatusValue 把服务状态写成一行值；停服时运行态信息没有意义，只写「已停止」。
func remoteStatusValue(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.domainSignal(settingsDomainCfg).Get()
	hasClient := st.remoteClient() != nil
	st.mu.Lock()
	defer st.mu.Unlock()
	if hasClient && !st.remote.statusLoaded {
		return ""
	}
	status := st.remote.status
	switch status.State {
	case RemoteStateRunning:
		port := status.Port
		if status.StartedListen != "" {
			port = remoteListenPort(status.StartedListen)
		}
		if port <= 0 {
			port = remoteListenPort(st.cfg.Remote.Listen)
		}
		return locale.T("setPageRemoteStatusRunning", "port", port, "count", status.ConnectedClients)
	case RemoteStateError:
		return locale.T("setPageRemoteStatusFailed")
	default:
		return locale.T("setPageRemoteStatusStopped")
	}
}

// remoteEntryStatus 给出入口地址行下方需要补的一句运行时提示：没有局域网地址，或地址变了。
func remoteEntryStatus(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	status := st.remote.status
	running := remoteServiceRunning(status)
	st.mu.Unlock()
	if !running {
		return ""
	}
	ip := remoteCachedLANIP(st)
	if ip == "" {
		st.mu.Lock()
		firstProbePending := st.remote.lanIPFetchedAt.IsZero()
		ip = st.remote.lanIP
		st.mu.Unlock()
		if ip == "" {
			if firstProbePending {
				return ""
			}
			return locale.T("setPageRemoteNoLANIPv4")
		}
	}
	if remoteAddressChanged(status, ip) {
		served := remoteServingIPv4(status)
		if served == "" {
			served = remoteServingHost(status)
		}
		return locale.T("setPageRemoteLANChanged", "old", served, "new", ip)
	}
	return ""
}

// remotePortStatus 提示端口或访问域名的改动还没生效。
func remotePortStatus(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.domainSignal(settingsDomainCfg).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	status := st.remote.status
	if !remoteServiceRunning(status) {
		return ""
	}
	configured := remoteListenPort(st.cfg.Remote.Listen)
	started := status.Port
	if status.StartedListen != "" {
		started = remoteListenPort(status.StartedListen)
	}
	portChanged := started > 0 && started != configured
	hostsChanged := !sameRemoteHosts(status.StartedExtraHosts, st.cfg.Remote.ExtraHosts)
	if portChanged || hostsChanged {
		return locale.T("setPageRestartRequired")
	}
	return ""
}

// remotePushStatus 写出订阅数与最近一次测试推送的回执。
func remotePushStatus(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	text := ""
	if subs := st.remote.status.PushSubscriptions; subs > 0 {
		text = locale.T("setPageRemotePushSubsCount", "count", subs)
	}
	if st.remote.pushErr != "" {
		return st.remote.pushErr
	}
	if st.remote.pushResult != "" {
		if text != "" {
			text += " · "
		}
		text += st.remote.pushResult
	}
	return text
}

// renderRemotePairingBlock 渲染配对进行中的卡片：二维码、配对码、入口切换与操作按钮。
func renderRemotePairingBlock(st *SettingsState) {
	c := ui.Current()
	ui.Dynamic(func() {
		st.domainSignal(settingsDomainRemote).Get()
		st.mu.Lock()
		pairing := st.remote.pairing
		pairingErr := st.remote.pairingErr
		pairingPolledAt := st.remote.pairingPolledAt
		pairingTarget := st.remote.pairingTarget
		tailscaleFQDN := ""
		// MagicDNS 域名只在开关打开时展示：关掉 Tailscale 后状态里的旧域名没有意义。
		if st.cfg.Remote.TailscaleEnabled() {
			tailscaleFQDN = st.remote.tailscaleStatus.FQDN
		}
		copiedKey := st.remote.copiedKey
		copiedAt := st.remote.copiedAt
		qr := st.remote.qr
		busy := st.remote.busy
		st.mu.Unlock()

		pairingState := remotePairingState(pairing, c.Now())
		if pairingState == "active" && !pairing.ExpiresAt.IsZero() && !pairing.ExpiresAt.After(c.Now()) {
			pairingState = "expired"
		}

		renderPairNewButton := func() {
			btn := ui.ButtonBase().Key("btn-remote-pair-new").
				Label(locale.T("setPageRemotePairNew")).
				Disabled(busy).
				Style(remotePairingBtnStyle(s.Of(
					s.Radius(RadiusSM),
					s.Padding(Space1, Space4),
					s.Background(s.Palette.Accent.Alpha(0.12)),
				), busy))
			focusRing(btn)
			btn.OnClick(func() {
				if !busy {
					loadRemotePairing(st, false, false)
				}
			})
			btn.Children(func() {
				label := locale.T("setPageRemotePairNew")
				if busy {
					label = locale.T("setPageRemotePairingBusy")
				}
				ui.Text(label).Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.Accent))
			})
		}

		switch pairingState {
		case "active":
			// 每 2 秒静默确认一次配对状态：手机扫码授权后无需手动刷新即可看到结果。
			if c.Now().Sub(pairingPolledAt) >= 2*time.Second {
				st.mu.Lock()
				st.remote.pairingPolledAt = c.Now()
				st.mu.Unlock()
				pollRemotePairing(st)
			}
			ui.OnCleanup(c.After(2*time.Second, st.invalidate))

			// 先算出实际生效的入口：所选入口的链接没就绪时二维码会回退到别的入口，
			// 高亮要跟着落在真正生效的那个上，否则会出现“已禁用却高亮”的按钮。
			selectedTarget := remotePairingEffectiveTarget(pairing, remotePairingTargetValue(pairingTarget))
			targetURL := remotePairingTargetURL(pairing, selectedTarget)
			targetOptions := remotePairingTargetOptions(pairing)
			availableTargets := 0
			for _, opt := range targetOptions {
				if opt.URL != "" {
					availableTargets++
				}
			}

			ui.Column().Key("card-remote-pairing").
				Style(s.Padding(Space1, 0), s.Gap(Space4), s.Align(s.Center)).
				Children(func() {
					if qr != nil {
						ui.Image(qr).Style(s.Width(settingsQRCodeSize), s.Height(settingsQRCodeSize))
					}

					ui.Row().Key("row-remote-shortcode").
						Style(s.Gap(Space4), s.Align(s.Center)).
						Children(func() {
							ui.Text(formatShortCode(pairing.ShortCode)).
								Style(s.Font("monospace"), s.FontSize(settingsRemoteHeadlineFont), s.FontWeight(600), s.TextColor(s.Palette.Text))

							copyCode := locale.T("setPageRemoteCopyCode")
							renderRemoteCopyButton(st, "btn-remote-copy-code", copyCode, locale.T("setPageRemoteCopiedCode"), copyCode, pairing.ShortCode, copiedKey, copiedAt)
						})

					if !pairing.ExpiresAt.IsZero() {
						remaining := pairing.ExpiresAt.Sub(c.Now())
						if remaining > 0 {
							ui.OnCleanup(c.After(time.Second, st.invalidate))
						}
						countdownText := locale.T("setPageRemoteExpiresIn", "time", formatCountdown(remaining))
						if remaining <= 0 {
							countdownText = locale.T("setPageRemoteExpiredRefresh")
						}
						ui.Text(countdownText).
							Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted))
					}

					if availableTargets >= 2 {
						ui.Row().Key("row-remote-pairing-target").
							Style(s.Gap(Space3), s.Align(s.Center)).
							Children(func() {
								ui.Text(locale.T("setPageRemoteQRTarget")).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted)).Tooltip(settingHint("row-remote-pairing-target"))
								for _, opt := range targetOptions {
									optVal := opt
									selected := optVal.Value == selectedTarget
									disabled := optVal.URL == ""
									btnAttrs := []s.Attr{s.Padding(Space1, settingsCompactPadX), s.Radius(RadiusSM)}
									if selected {
										btnAttrs = append(btnAttrs, s.Background(func() s.Color { return buttonOverlay(ThemeSurface(), ThemeAccent().Alpha(0.14)) }))
									} else {
										btnAttrs = append(btnAttrs, s.Background(ThemeHover))
									}
									if !disabled {
										btnAttrs = append(btnAttrs, s.Cursor(s.CursorPointer))
										if !selected {
											btnAttrs = append(btnAttrs, s.Hover(s.Background(s.Palette.Text.Alpha(0.12))))
										}
									}
									btn := ui.ButtonBase().Key("btn-remote-pairing-target-" + optVal.Value).
										Label(optVal.Label).
										Tooltip(locale.T("setPageRemoteQRTargetTip", "target", optVal.Label)).
										Disabled(disabled).
										Style(btnAttrs...)
									focusRing(btn)
									btn.OnClick(func() {
										if !disabled && !selected {
											setRemotePairingTarget(st, pairing, optVal.Value)
										}
									})
									btn.Children(func() {
										color := ThemeSecondaryText()
										if selected {
											color = ThemeAccent()
										}
										ui.Text(optVal.Label).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(color))
									})
								}
							})
					}

					// 只要有域名就单独给一行，不管二维码入口有多少个。
					// 按钮文字要足够独特：UI 测试按文字定位，和其它复制按钮重名会命中别的按钮。
					if tailscaleFQDN != "" {
						fqdn := tailscaleFQDN
						ui.Row().Key("row-remote-pairing-magicdns").
							Style(s.Gap(Space3), s.Align(s.Center)).
							Children(func() {
								ui.Text(locale.T("setPageRemoteMagicDNSDomain")).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted))
								ui.Text(fqdn).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
								copyFQDN := locale.T("setPageRemoteCopyFQDN")
								renderRemoteCopyButton(st, "btn-remote-pairing-copy-fqdn", copyFQDN, locale.T("setPageRemoteCopiedFQDN"), copyFQDN, fqdn, copiedKey, copiedAt)
							})
					}

					ui.Row().Key("row-remote-pairing-actions").
						Style(s.Gap(Space3), s.Align(s.Center)).
						Children(func() {
							btnRefresh := ui.ButtonBase().Key("btn-remote-pair-refresh").
								Label(locale.T("setPageRemoteRefreshCode")).
								Tooltip(locale.T("setPageRemoteRefreshTip")).
								Disabled(busy).
								Style(remotePairingBtnStyle(s.Of(
									s.Padding(Space1, settingsCompactPadX),
									s.Radius(RadiusSM),
									s.Background(s.Palette.Text.Alpha(0.08)),
								), busy))
							focusRing(btnRefresh)
							btnRefresh.OnClick(func() {
								if !busy {
									st.mu.Lock()
									st.remote.pairingConfirm = true
									st.mu.Unlock()
									st.publish(settingsDomainRemote)
								}
							})
							btnRefresh.Children(func() {
								label := locale.T("setPageRemoteRefreshCode")
								if busy {
									label = locale.T("setPageRemoteRefreshing")
								}
								ui.Text(label).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Accent))
							})

							copyLink := locale.T("setPageRemoteCopyLink")
							if targetURL != "" {
								renderRemoteCopyButton(st, "btn-remote-copy-link", copyLink, locale.T("setPageRemoteCopiedLink"), copyLink, targetURL, copiedKey, copiedAt)
							} else {
								disabledCopyButton("btn-remote-copy-link", copyLink)
							}

							copyLANLink := locale.T("setPageRemoteCopyLANLink")
							if pairing.LANPairingURL != "" {
								renderRemoteCopyButton(st, "btn-remote-copy-lan-link", copyLANLink, locale.T("setPageRemoteCopiedLANLink"), locale.T("setPageRemoteCopyLANLinkTip"), pairing.LANPairingURL, copiedKey, copiedAt)
							} else {
								disabledCopyButton("btn-remote-copy-lan-link", copyLANLink)
							}
						})

					if pairingErr != "" {
						ui.Text(pairingErr).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger))
					}
				})

		case "expired":
			renderPairingNotice(locale.T("setPageRemoteNoticeExpired"), renderPairNewButton, pairingErr, false)
		case "used":
			renderPairingNotice(locale.T("setPageRemoteNoticeSuccess"), renderPairNewButton, pairingErr, true)
		default:
			renderPairingNotice(locale.T("setPageRemoteNoticeDone"), renderPairNewButton, pairingErr, false)
		}
	})
}

// renderRemoteDevicesBlock 渲染已授权设备列表：错误、加载中、空态与逐台设备复用原有行结构。
func renderRemoteDevicesBlock(st *SettingsState) {
	st.bindUI(ui.Current())
	readDevices := func() ([]RemoteDevice, bool, string, string) {
		st.mu.Lock()
		devices := append([]RemoteDevice(nil), st.remote.devices...)
		devicesLoaded := st.remote.devicesLoaded
		devicesErr := st.remote.devicesErr
		deviceActionErr := st.remote.deviceActionErr
		st.mu.Unlock()
		return devices, devicesLoaded, devicesErr, deviceActionErr
	}

	ui.Show(func() bool {
		st.domainSignal(settingsDomainRemote).Get()
		_, _, err, _ := readDevices()
		return err != ""
	}, func() {
		ui.Row().Key("row-remote-devices-err").
			Style(s.Padding(settingsRowPadY, settingsRowPadX)).
			Children(func() {
				ui.Text(func() string {
					st.domainSignal(settingsDomainRemote).Get()
					_, _, err, _ := readDevices()
					return locale.T("setPageRemoteDevicesLoadErr", "err", err)
				}).Style(s.FontSize(uiFontBind(TypeBody)), s.TextColor(s.Palette.TextMuted))
			})
	}, func() {
		ui.Show(func() bool {
			st.domainSignal(settingsDomainRemote).Get()
			_, loaded, _, _ := readDevices()
			return !loaded
		}, func() {
			ui.Row().Key("row-remote-devices-loading").
				Style(s.Padding(settingsRowPadY, settingsRowPadX)).
				Children(func() {
					LoadingIndicator("remote-devices-loading-indicator", locale.T("setPageRemoteLoadingDevices"), IconSM)
				})
		}, func() {
			ui.Show(func() bool {
				st.domainSignal(settingsDomainRemote).Get()
				devices, _, _, _ := readDevices()
				return len(devices) == 0
			}, func() {
				ui.Column().Key("remote-devices-empty").Style(s.Padding(settingsRowPadY, settingsRowPadX)).Children(func() {
					settingStatus("row-remote-devices-empty-status", locale.T("setPageRemoteNoDevices"))
				})
			}, func() {
				ui.Show(func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					_, _, _, actionErr := readDevices()
					return actionErr != ""
				}, func() {
					ui.Row().Key("row-remote-device-action-err").
						Style(s.Padding(settingsRowPadY, settingsRowPadX)).
						Children(func() {
							ui.Text(func() string {
								st.domainSignal(settingsDomainRemote).Get()
								_, _, _, actionErr := readDevices()
								return actionErr
							}).Style(s.FontSize(uiFontBind(TypeFootnote)), s.TextColor(s.Palette.Danger))
						})
				})

				deviceIDs := func() []string {
					st.domainSignal(settingsDomainRemote).Get()
					devices, _, _, _ := readDevices()
					ids := make([]string, len(devices))
					for i, d := range devices {
						ids[i] = d.ID
					}
					return ids
				}
				ui.Column().Key("remote-device-list").Children(func() {
					ui.For(deviceIDs, func(id string) string { return id }, func(id string) {
						devices, _, _, _ := readDevices()
						var dev RemoteDevice
						for _, d := range devices {
							if d.ID == id {
								dev = d
								break
							}
						}
						ui.Show(func() bool {
							ids := deviceIDs()
							return len(ids) > 0 && ids[0] != id
						}, func() {
							renderSettingsDivider("remote-device-divider-" + id)
						})
						ui.Column().Key("remote-device-wrapper-" + id).Style(s.Padding(settingsRowPadY, settingsRowPadX)).Children(func() {
							renderRemoteDeviceRow(st, dev, "", "", "", "")
						})
					})
				})
			})
		})
	})
}
