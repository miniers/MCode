package mcodeui

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/locale"
)

// pickRemoteTLSFileDialog 唤起系统文件选择对话框，测试时可替换。
var pickRemoteTLSFileDialog = func(title, message string) (string, bool, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Title:   title,
		Message: message,
	})
	if err != nil {
		return "", false, err
	}
	if len(paths) == 0 {
		return "", false, nil
	}
	return paths[0], true, nil
}

// modalDragRemoteTLSRemove 是「移除证书」确认框的拖拽 key（面板与标题行共用）。
const modalDragRemoteTLSRemove = "modal-drag-remote-tls-remove"

// remoteTLSSection 是「自定义域名 HTTPS」：开关、域名、端口、Token、入口、证书状态与操作。
// TLSListen 为空即后端约定的「不启用 HTTPS」，界面上必须有显式开关，
// 否则改端口会隐式开启监听，用户也没地方关闭。
var remoteTLSSection = settingsSection{
	ID:       "remote.tls",
	Title:    "自定义域名 HTTPS",
	TitleKey: "setPageRemoteTLSSec",
	Visible:  remoteTLSVisible,
	Rows: []setting{
		{
			ID:       "row-remote-tls-enabled",
			TitleKey: "setPageRemoteTLSEnabled",
			Aliases:  []string{"HTTPS", "TLS", "证书", "Cloudflare", "开关", "开启"},
			Control:  remoteTLSToggleControl{},
		},
		{
			ID:       "row-remote-tls-domain",
			TitleKey: "setPageRemoteTLSDomain",
			Aliases:  []string{"域名", "Cloudflare", "DNS", "托管", "例外"},
			Control:  text(val(func(c *config.Config) *string { return &c.Remote.TLSDomain }, ""), "mcode.example.com"),
			Enabled:  remoteTLSEnabled,
		},
		{
			ID:       "row-remote-tls-port",
			TitleKey: "setPageRemoteTLSPort",
			Aliases:  []string{"端口", "8443", "443"},
			Control:  remoteTLSPortControl{},
			Enabled:  remoteTLSEnabled,
			Status:   remoteTLSDisabledStatus,
		},
		{
			ID:       "row-remote-tls-token",
			TitleKey: "setPageRemoteTLSToken",
			Aliases:  []string{"Token", "令牌", "API", "钥匙串", "保存", "清除"},
			Control:  remoteTLSTokenControl{},
			Enabled:  remoteTLSEnabled,
		},
		{
			ID:       "row-remote-tls-entry",
			TitleKey: "setPageRemoteTLSEntry",
			Aliases:  []string{"入口", "地址", "复制"},
			Control:  remoteTLSEntryControl{},
			Status:   remoteTLSEntryStatus,
		},
		{
			ID:       "row-remote-tls-status",
			TitleKey: "setPageRemoteTLSStatus",
			Aliases:  []string{"证书", "到期", "颁发者", "域名"},
			Control:  remoteValueControl{},
			Status:   remoteTLSStatusValue,
		},
		{
			ID:       "row-remote-tls-actions",
			TitleKey: "setPageRemoteTLSActions",
			Aliases:  []string{"申请证书", "导入证书", "移除证书", "Let's Encrypt"},
			Control:  remoteTLSActionsControl{},
			Status:   remoteTLSFeedback,
		},
	},
}

// remoteTLSVisible 判断 HTTPS 区块是否出现：运行中或曾配置过证书相关项时才显示。
func remoteTLSVisible(st *SettingsState) bool {
	st.domainSignal(settingsDomainRemote).Get()
	st.domainSignal(settingsDomainCfg).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	return remoteServiceRunning(st.remote.status) ||
		strings.TrimSpace(st.cfg.Remote.TLSListen) != "" ||
		strings.TrimSpace(st.cfg.Remote.TLSDomain) != "" ||
		st.remote.tls.StartedURL != ""
}

// remoteTLSEnabled 判断 HTTPS 是否已启用，用来表达域名、端口与 Token 的条件可用。
func remoteTLSEnabled(st *SettingsState) bool {
	st.domainSignal(settingsDomainCfg).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	return strings.TrimSpace(st.cfg.Remote.TLSListen) != ""
}

// remoteTLSDisabledStatus 说明端口与 Token 为什么现在不可改。
func remoteTLSDisabledStatus(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainCfg).Get()
	if remoteTLSEnabled(st) {
		return ""
	}
	return locale.T("setPageRemoteTLSEnableFirst")
}

// remoteTLSToggleControl 是 HTTPS 开关：开启时按当前端口建立监听，关闭时清空监听地址。
type remoteTLSToggleControl struct{}

func (remoteTLSToggleControl) render(st *SettingsState, s setting) {
	toggleFunc(
		func(st *SettingsState) (bool, bool) {
			st.domainSignal(settingsDomainRemote).Get()
			st.mu.Lock()
			defer st.mu.Unlock()
			return strings.TrimSpace(st.cfg.Remote.TLSListen) != "", st.remote.tlsBusy
		},
		func(st *SettingsState, on bool) {
			// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 在两把锁之外调。
			st.mu.Lock()
			portText := st.remote.tlsPortText
			st.cfgMu.Lock()
			if on {
				st.cfg.Remote.TLSListen = remoteTLSListenWithPort("", remoteTLSTextPort(portText))
			} else {
				st.cfg.Remote.TLSListen = ""
			}
			st.cfgMu.Unlock()
			st.mu.Unlock()
			st.save()
			st.publish(settingsDomainRemote, settingsDomainCfg)
		},
	).render(st, s)
}

func (remoteTLSToggleControl) reset(cfg *config.Config) { cfg.Remote.TLSListen = "" }

// remoteTLSPortControl 是 HTTPS 端口：只在 HTTPS 已启用时写回监听地址。
type remoteTLSPortControl struct{}

func (remoteTLSPortControl) render(st *SettingsState, s setting) {
	remoteTLSPortControl{}.renderDisabled(st, s, false)
}

// remoteTLSPortErrorText 校验 HTTPS 端口文本是否为 1–65535 的整数；未初始化的空草稿不报错。
func remoteTLSPortErrorText(text string, initialized bool) string {
	if !initialized && text == "" {
		return ""
	}
	port, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil || port < 1 || port > 65535 {
		return locale.T("setPageRemoteTLSPortErr")
	}
	return ""
}

func (remoteTLSPortControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	st.mu.Lock()
	portText := st.remote.tlsPortText
	st.mu.Unlock()
	portSig := ui.NewSignal(portText)
	ui.Watch(func() string {
		st.domainSignal(settingsDomainRemote).Get()
		st.mu.Lock()
		v := st.remote.tlsPortText
		st.mu.Unlock()
		return v
	}, func(v, _ string) {
		if portSig.Peek() != v {
			portSig.Set(v)
		}
	})

	ui.Column().Key("col-remote-tls-port-control").Style(style.Gap(Space1)).Children(func() {
		TextField(TextFieldProps{
			Key:         s.ID + "-input",
			Value:       portSig,
			Placeholder: strconv.Itoa(config.DefaultRemoteTLSPort),
			Width:       settingsTextFieldWidth,
			Label:       locale.T("setCoreEditLabel", "title", s.Title),
			Disabled:    func() bool { return disabled },
			OnChange: func(text string) {
				st.mu.Lock()
				st.remote.tlsPortText = text
				st.remote.tlsFieldsInit = true
				enabled := strings.TrimSpace(st.cfg.Remote.TLSListen) != ""
				st.mu.Unlock()
				port, err := strconv.Atoi(strings.TrimSpace(text))
				if err != nil || port < 1 || port > 65535 {
					return
				}
				// 只在 HTTPS 已启用时写回：否则改端口会隐式开启 TLS 监听。
				if !enabled {
					return
				}
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Remote.TLSListen = remoteTLSListenWithPort(cfg.Remote.TLSListen, port)
				})
				st.publish(settingsDomainRemote, settingsDomainCfg)
			},
		})
		ui.Show(func() bool {
			st.domainSignal(settingsDomainRemote).Get()
			st.mu.Lock()
			pt, fi := st.remote.tlsPortText, st.remote.tlsFieldsInit
			st.mu.Unlock()
			return remoteTLSPortErrorText(pt, fi) != "" || remoteTLSPortErrorText(portSig.Get(), true) != ""
		}, func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainRemote).Get()
				return remoteTLSPortErrorText(portSig.Get(), true)
			}).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
		})
	})
}

func (remoteTLSPortControl) reset(cfg *config.Config) { cfg.Remote.TLSListen = "" }

// remoteTLSTokenControl 是 Cloudflare API 令牌：已保存只写「已保存」，输入框只收新值。
type remoteTLSTokenControl struct{}

func (remoteTLSTokenControl) render(st *SettingsState, s setting) {
	remoteTLSTokenControl{}.renderDisabled(st, s, false)
}

func (remoteTLSTokenControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	readState := func() (bool, bool, bool, string) {
		st.mu.Lock()
		hasToken := st.remote.tlsHasToken
		busy := st.remote.tlsBusy
		clearConfirm := st.remote.tlsTokenClearConfirm
		trimmed := strings.TrimSpace(st.remote.tlsTokenInput)
		st.mu.Unlock()
		return hasToken, busy, clearConfirm, trimmed
	}
	initHasToken, _, _, _ := readState()
	st.mu.Lock()
	initToken := st.remote.tlsTokenInput
	st.mu.Unlock()
	tokenSig := ui.NewSignal(initToken)
	ui.Watch(func() string {
		st.domainSignal(settingsDomainRemote).Get()
		st.mu.Lock()
		v := st.remote.tlsTokenInput
		st.mu.Unlock()
		return v
	}, func(v, _ string) {
		if tokenSig.Peek() != v {
			tokenSig.Set(v)
		}
	})

	placeholder := locale.T("setPageRemoteTLSTokenPlaceholder")
	if initHasToken {
		placeholder = locale.T("setPageRemoteTLSTokenReplacePlaceholder")
	}

	ui.Row().Key("row-remote-tls-token-controls").
		Style(style.Gap(Space3), style.Align(style.Center)).
		Children(func() {
			ui.Show(func() bool {
				st.domainSignal(settingsDomainRemote).Get()
				hasToken, _, _, _ := readState()
				return hasToken
			}, func() {
				ui.Text(locale.T("setPageSaved")).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
			})

			TextField(TextFieldProps{
				Key:         s.ID + "-input",
				Value:       tokenSig,
				Placeholder: placeholder,
				Width:       settingsTextFieldWidth,
				Password:    true,
				Label:       locale.T("setCoreEditLabel", "title", s.Title),
				Disabled: func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					_, busy, _, _ := readState()
					return disabled || busy
				},
				OnChange: func(text string) {
					st.mu.Lock()
					st.remote.tlsTokenInput = text
					st.mu.Unlock()
				},
			})

			Button(ButtonOpts{
				Key:     "btn-remote-tls-token-save",
				Text:    locale.T("commonSave"),
				Label:   locale.T("setPageRemoteTLSSaveToken"),
				Tooltip: locale.T("setPageRemoteTLSSaveTokenTip"),
				Variant: ButtonSecondary,
				Size:    ControlSM,
				Disabled: func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					_, busy, _, _ := readState()
					return disabled || busy || strings.TrimSpace(tokenSig.Get()) == ""
				},
				Loading: func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					_, busy, _, _ := readState()
					return busy
				},
				OnClick: func() {
					saveRemoteCloudflareToken(st, strings.TrimSpace(tokenSig.Peek()))
				},
			})

			ui.Show(func() bool {
				st.domainSignal(settingsDomainRemote).Get()
				hasToken, _, _, _ := readState()
				return hasToken
			}, func() {
				isClearOff := func() bool {
					_, busy, _, _ := readState()
					return disabled || busy
				}
				clearBtn := ui.ButtonBase().Key("btn-remote-tls-token-clear").
					Label(locale.T("setPageRemoteTLSClearToken")).
					Tooltip(locale.T("setPageRemoteTLSClearTokenTip")).
					Disabled(func() bool {
						st.domainSignal(settingsDomainRemote).Get()
						return isClearOff()
					}).
					Style(style.Dynamic(func() style.Attr {
						st.domainSignal(settingsDomainRemote).Get()
						off := isClearOff()
						st := style.Of(
							style.Radius(RadiusSM),
							style.Padding(Space1, settingsCompactPadX),
							style.Background(ThemeHover()),
						)
						if !off {
							st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
							st = style.Of(st, motionPressScale(false))
						}
						return st
					}))
				clearBtn.OnClick(func() {
					if !isClearOff() {
						st.mu.Lock()
						st.remote.tlsTokenClearConfirm = true
						st.mu.Unlock()
						st.publish(settingsDomainRemote)
					}
				})
				clearBtn.Children(func() {
					ui.Text(locale.T("setPageClear")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
				})
			})
		})

	readClearConfirm := func() bool {
		st.domainSignal(settingsDomainRemote).Get()
		_, _, clearConfirm, _ := readState()
		return clearConfirm
	}
	clearConfirmSig := ui.NewSignal(ui.Untrack(readClearConfirm))
	ui.Watch(readClearConfirm, func(v, _ bool) {
		clearConfirmSig.Set(v)
	})
	RenderConfirmDialog(ConfirmDialog{
		Key:             "modal-drag-remote-tls-token-clear",
		Open:            clearConfirmSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("setPageRemoteTLSClearTitle"),
		Body:            locale.T("setPageRemoteTLSClearBody"),
		ConfirmLabel:    locale.T("setPageClear"),
		ConfirmA11y:     locale.T("setPageRemoteTLSClearConfirmA11y"),
		CancelLabel:     locale.T("commonCancel"),
		CancelA11y:      locale.T("setPageRemoteTLSClearCancelA11y"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			clearConfirmSig.Set(false)
			st.mu.Lock()
			st.remote.tlsTokenClearConfirm = false
			st.mu.Unlock()
			saveRemoteCloudflareToken(st, "")
		},
		OnCancel: func() {
			clearConfirmSig.Set(false)
			st.mu.Lock()
			st.remote.tlsTokenClearConfirm = false
			st.mu.Unlock()
			st.publish(settingsDomainRemote)
		},
	})
}

// remoteTLSEntryControl 是 HTTPS 入口：没真正启动监听时不给可复制地址。
type remoteTLSEntryControl struct{}

func (remoteTLSEntryControl) render(st *SettingsState, s setting) {
	st.mu.Lock()
	startedURL := st.remote.tls.StartedURL
	st.mu.Unlock()
	if startedURL == "" {
		return
	}
	ui.Row().Key("row-remote-tls-entry-control").Style(style.Gap(Space3), style.Align(style.Center)).Children(func() {
		ui.Text(startedURL).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true))
		copyLabel := locale.T("setPageRemoteTLSCopyEntry")
		CopyButton(CopyButtonProps{Key: "btn-copy-tls-entry", Label: copyLabel, Tooltip: copyLabel, Text: locale.T("commonCopy"), Mode: CopyText, Value: func() string { return startedURL }})
	})
}

// remoteTLSEntryStatus 在监听没起来时写明入口不可用，而不是画一个空地址。
func remoteTLSEntryStatus(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.remote.tls.StartedURL != "" {
		return ""
	}
	return locale.T("setPageRemoteTLSInactive")
}

// remoteTLSStatusValue 汇总证书域名、颁发者、到期时间、来源与过期/不匹配提示。
func remoteTLSStatusValue(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.domainSignal(settingsDomainCfg).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	text := remoteTLSStatusDetail(st.remote.tls)
	if badge := remoteTLSStatusBadge(st.remote.tls, st.cfg.Remote.TLSDomain, time.Now()); badge != "" {
		text += " · " + badge
	}
	return text
}

// remoteTLSFeedback 写出证书操作的进行中、成功或失败结果。
func remoteTLSFeedback(st *SettingsState, _ bool) string {
	st.domainSignal(settingsDomainRemote).Get()
	st.mu.Lock()
	defer st.mu.Unlock()
	statusErr := st.remote.tls.Error
	if statusErr == "" {
		statusErr = st.remote.tlsErr
	}
	if st.remote.tlsBusy {
		if st.remote.tlsResult != "" {
			return st.remote.tlsResult
		}
		return locale.T("setPageRemoteTLSBusy")
	}
	if statusErr != "" {
		if st.remote.tlsResult != "" {
			return st.remote.tlsResult + " · " + statusErr
		}
		return statusErr
	}
	return st.remote.tlsResult
}

// remoteTLSActionsControl 是证书操作：申请、导入与移除，移除前弹确认框。
type remoteTLSActionsControl struct{}

func (remoteTLSActionsControl) render(st *SettingsState, s setting) {
	readActions := func() (tlsBusy, hasToken, certInstalled, tlsRemoveConfirm bool, cfgDomain string) {
		st.mu.Lock()
		tls := st.remote.tls
		tlsBusy = st.remote.tlsBusy
		tlsRemoveConfirm = st.remote.tlsRemoveConfirm
		hasToken = st.remote.tlsHasToken
		cfgDomain = st.cfg.Remote.TLSDomain
		st.mu.Unlock()
		certInstalled = remoteTLSCertInstalled(tls)
		return
	}

	ui.Row().Key("row-remote-tls-action-buttons").
		Style(style.Gap(Space3), style.Align(style.Center)).
		Children(func() {
			issueDisabled := func() bool {
				tlsBusy, hasToken, _, _, cfgDomain := readActions()
				return tlsBusy || cfgDomain == "" || !hasToken
			}
			issueBtn := ui.ButtonBase().Key("btn-remote-tls-issue").
				Label(locale.T("setPageRemoteTLSIssue")).
				Tooltip(locale.T("setPageRemoteTLSIssueTip")).
				Disabled(func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					st.domainSignal(settingsDomainCfg).Get()
					return issueDisabled()
				}).
				Style(style.Dynamic(func() style.Attr {
					st.domainSignal(settingsDomainRemote).Get()
					st.domainSignal(settingsDomainCfg).Get()
					off := issueDisabled()
					st := style.Of(
						style.Radius(RadiusSM),
						style.Padding(Space1, settingsCompactPadX),
						style.Background(ThemeHover()),
					)
					if !off {
						st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
						st = style.Of(st, motionPressScale(false))
					}
					return st
				}))
			issueBtn.OnClick(func() {
				if !issueDisabled() {
					issueRemoteTLSCertificate(st)
				}
			})
			issueBtn.Children(func() {
				ui.Text(locale.T("setPageRemoteTLSIssue")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
			})

			importDisabled := func() bool {
				tlsBusy, _, _, _, _ := readActions()
				return tlsBusy
			}
			importBtn := ui.ButtonBase().Key("btn-remote-tls-import").
				Label(locale.T("setPageRemoteTLSImport")).
				Tooltip(locale.T("setPageRemoteTLSImportTip")).
				Disabled(func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					return importDisabled()
				}).
				Style(style.Dynamic(func() style.Attr {
					st.domainSignal(settingsDomainRemote).Get()
					off := importDisabled()
					st := style.Of(
						style.Radius(RadiusSM),
						style.Padding(Space1, settingsCompactPadX),
						style.Background(ThemeHover()),
					)
					if !off {
						st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
						st = style.Of(st, motionPressScale(false))
					}
					return st
				}))
			importBtn.OnClick(func() {
				if !importDisabled() {
					importRemoteTLSCertificate(st)
				}
			})
			importBtn.Children(func() {
				ui.Text(locale.T("setPageRemoteTLSImport")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeAccent()))
			})

			removeDisabled := func() bool {
				tlsBusy, _, certInstalled, _, _ := readActions()
				return tlsBusy || !certInstalled
			}
			removeBtn := ui.ButtonBase().Key("btn-remote-tls-remove").
				Label(locale.T("setPageRemoteTLSRemove")).
				Tooltip(locale.T("setPageRemoteTLSRemoveTip")).
				Disabled(func() bool {
					st.domainSignal(settingsDomainRemote).Get()
					st.domainSignal(settingsDomainCfg).Get()
					return removeDisabled()
				}).
				Style(style.Dynamic(func() style.Attr {
					st.domainSignal(settingsDomainRemote).Get()
					off := removeDisabled()
					st := style.Of(
						style.Radius(RadiusSM),
						style.Padding(Space1, settingsCompactPadX),
						style.Background(ThemeHover()),
					)
					if !off {
						st = style.Of(st, style.Pressed(style.Scale(buttonPressScale)))
						st = style.Of(st, motionPressScale(false))
					}
					return st
				}))
			removeBtn.OnClick(func() {
				if !removeDisabled() {
					// 移除后 HTTPS 入口立即下线，与撤销设备一样先二次确认。
					st.mu.Lock()
					st.remote.tlsRemoveConfirm = true
					st.mu.Unlock()
					st.publish(settingsDomainRemote)
				}
			})
			removeBtn.Children(func() {
				ui.Text(locale.T("setPageRemoteTLSRemove")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
			})
		})

	ui.Show(func() bool {
		st.domainSignal(settingsDomainRemote).Get()
		_, _, _, tlsRemoveConfirm, _ := readActions()
		return tlsRemoveConfirm
	}, func() {
		renderRemoteTLSRemoveConfirmModal(st)
	})
}

// renderRemoteTLSRemoveConfirmModal 渲染移除证书前的确认框。
func renderRemoteTLSRemoveConfirmModal(st *SettingsState) {
	openSig := ui.NewSignal(true)
	closeModal := func() {
		openSig.Set(false)
		st.mu.Lock()
		st.remote.tlsRemoveConfirm = false
		st.mu.Unlock()
		st.publish(settingsDomainRemote)
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:             modalDragRemoteTLSRemove,
		Open:            openSig,
		Tone:            ConfirmDanger,
		Title:           locale.T("setPageRemoteTLSRemoveTitle"),
		Body:            locale.T("setPageRemoteTLSRemoveBody"),
		ConfirmLabel:    locale.T("setPageRemoteTLSRemove"),
		ConfirmA11y:     locale.T("setPageRemoteTLSRemoveConfirmA11y"),
		CancelLabel:     locale.T("commonCancel"),
		CancelA11y:      locale.T("setPageRemoteTLSRemoveCancelA11y"),
		CancelAutoFocus: true,
		OnConfirm: func() {
			openSig.Set(false)
			st.mu.Lock()
			st.remote.tlsRemoveConfirm = false
			st.mu.Unlock()
			removeRemoteTLSCertificate(st)
		},
		OnCancel: closeModal,
	})
}

// remoteTLSCertInstalled 判断证书是否真的已装好。Configured 只表示 TLSListen 非空，
// 证书自身的信息（域名/到期时间）才代表证书与私钥已经安装。
func remoteTLSCertInstalled(tls RemoteTLSStatus) bool {
	return len(tls.CertDomains) > 0 || !tls.NotAfter.IsZero()
}

// remoteTLSTextPort 解析 HTTPS 端口输入框；输入非法时回落到默认 TLS 端口。
func remoteTLSTextPort(text string) int {
	if port, err := strconv.Atoi(strings.TrimSpace(text)); err == nil && port >= 1 && port <= 65535 {
		return port
	}
	return remoteTLSListenPort("")
}

// remoteTLSStatusDetail 汇总证书域名、颁发者、到期时间与来源。
func remoteTLSStatusDetail(tls RemoteTLSStatus) string {
	if !remoteTLSCertInstalled(tls) {
		return locale.T("setPageRemoteTLSNotInstalled")
	}
	var parts []string
	domains := tls.CertDomains
	if len(domains) == 0 && tls.Domain != "" {
		domains = []string{tls.Domain}
	}
	if len(domains) > 0 {
		parts = append(parts, strings.Join(domains, ", "))
	}
	issuer := tls.Issuer
	if issuer == "" {
		issuer = locale.T("setPageRemoteTLSUnknownIssuer")
	}
	parts = append(parts, issuer)
	if !tls.NotAfter.IsZero() {
		parts = append(parts, locale.T("setPageRemoteTLSExpires", "date", tls.NotAfter.Format("2006-01-02")))
	}
	if source := remoteTLSSourceLabel(tls.Source); source != "" {
		parts = append(parts, source)
	}
	return strings.Join(parts, " · ")
}

func remoteTLSSourceLabel(source string) string {
	switch strings.ToLower(strings.TrimSpace(source)) {
	case "acme":
		return locale.T("setPageRemoteTLSSourceACME")
	case "import", "imported", "manual":
		return locale.T("setPageRemoteTLSSourceImport")
	default:
		return source
	}
}

// remoteTLSStatusBadge 在证书过期或与配置域名不匹配时返回警示文字。
func remoteTLSStatusBadge(tls RemoteTLSStatus, configuredDomain string, now time.Time) string {
	if !tls.NotAfter.IsZero() && tls.NotAfter.Before(now) {
		return locale.T("setPageRemoteTLSExpired")
	}
	if configuredDomain != "" {
		certDomains := tls.CertDomains
		if len(certDomains) == 0 && tls.Domain != "" {
			certDomains = []string{tls.Domain}
		}
		if len(certDomains) > 0 && !remoteCertCoversDomain(certDomains, configuredDomain) {
			return locale.T("setPageRemoteTLSMismatch")
		}
	}
	return ""
}

// remoteCertCoversDomain 判断证书域名列表是否覆盖指定主机，支持单层通配符。
func remoteCertCoversDomain(domains []string, host string) bool {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	if host == "" {
		return true
	}
	for _, raw := range domains {
		domain := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		if domain == "" {
			continue
		}
		if domain == host {
			return true
		}
		if strings.HasPrefix(domain, "*.") {
			suffix := domain[1:]
			if strings.HasSuffix(host, suffix) {
				label := strings.TrimSuffix(host, suffix)
				if label != "" && !strings.Contains(label, ".") {
					return true
				}
			}
		}
	}
	return false
}

// loadRemoteTLSStatus 异步获取远程 TLS 证书状态与 Token 保存情况。
func loadRemoteTLSStatus(st *SettingsState) {
	client := st.remoteClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.remote.tlsBusy {
		st.mu.Unlock()
		return
	}
	st.remote.tlsBusy = true
	st.remote.tlsErr = ""
	st.mu.Unlock()
	st.publishIfBound(settingsDomainRemote)

	go func() {
		status, err := client.RemoteTLSStatus(context.Background())
		hasToken := client.HasRemoteCloudflareToken()
		st.mu.Lock()
		st.remote.tlsBusy = false
		st.remote.tlsLoaded = true
		st.remote.tlsHasToken = hasToken || status.HasCloudflareToken
		if err != nil {
			st.remote.tlsErr = err.Error()
		} else {
			st.remote.tls = status
			st.remote.tlsErr = ""
		}
		st.mu.Unlock()
		st.publish(settingsDomainRemote)
	}()
}

// saveRemoteCloudflareToken 异步保存或清除 Cloudflare API Token。
func saveRemoteCloudflareToken(st *SettingsState, token string) {
	client := st.remoteClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.remote.tlsBusy {
		st.mu.Unlock()
		return
	}
	st.remote.tlsBusy = true
	st.remote.tlsResult = ""
	st.remote.tlsResultErr = false
	st.mu.Unlock()
	st.publish(settingsDomainRemote)

	go func() {
		err := client.SaveRemoteCloudflareToken(token)
		st.mu.Lock()
		st.remote.tlsBusy = false
		if err != nil {
			st.remote.tlsResult = err.Error()
			st.remote.tlsResultErr = true
		} else {
			st.remote.tlsHasToken = token != ""
			st.remote.tls.HasCloudflareToken = token != ""
			if token != "" {
				st.remote.tlsTokenInput = ""
				st.remote.tlsResult = locale.T("setPageRemoteTLSTokenSaved")
			} else {
				st.remote.tlsResult = locale.T("setPageRemoteTLSTokenCleared")
			}
			st.remote.tlsResultErr = false
		}
		st.mu.Unlock()
		if err == nil {
			st.markSaved()
		}
		st.publish(settingsDomainRemote)
	}()
}

// updateRemoteTLSStatus 把证书操作返回的状态写回页面。
func updateRemoteTLSStatus(st *SettingsState, status RemoteTLSStatus, err error, successMessage string, failureMessage string) {
	st.mu.Lock()
	st.remote.tlsBusy = false
	st.remote.tlsLoaded = true
	if err != nil {
		st.remote.tlsResult = locale.T("setPageErrDetail", "action", failureMessage, "err", err.Error())
		st.remote.tlsResultErr = true
	} else {
		st.remote.tls = status
		st.remote.tlsHasToken = status.HasCloudflareToken || st.remote.tlsHasToken
		st.remote.tlsResult = successMessage
		st.remote.tlsResultErr = false
	}
	st.mu.Unlock()
	st.publish(settingsDomainRemote)
}

func issueRemoteTLSCertificate(st *SettingsState) {
	client := st.remoteClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.remote.tlsBusy {
		st.mu.Unlock()
		return
	}
	st.remote.tlsBusy = true
	st.remote.tlsResult = locale.T("setPageRemoteTLSIssuing")
	st.remote.tlsResultErr = false
	st.mu.Unlock()
	st.publish(settingsDomainRemote)

	go func() {
		status, err := client.IssueRemoteTLSCertificate(context.Background())
		updateRemoteTLSStatus(st, status, err, locale.T("setPageRemoteTLSIssueOK"), locale.T("setPageRemoteTLSIssueFail"))
	}()
}

func importRemoteTLSCertificate(st *SettingsState) {
	client := st.remoteClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.remote.tlsBusy {
		st.mu.Unlock()
		return
	}
	st.remote.tlsBusy = true
	st.remote.tlsResult = locale.T("setPageRemoteTLSImporting")
	st.remote.tlsResultErr = false
	st.mu.Unlock()
	st.publish(settingsDomainRemote)

	go func() {
		chainPath, ok, err := pickRemoteTLSFileDialog(locale.T("setPageRemoteTLSPickChainTitle"), locale.T("setPageRemoteTLSPickChainMsg"))
		if err != nil {
			updateRemoteTLSStatus(st, RemoteTLSStatus{}, err, "", locale.T("setPageRemoteTLSPickChainFail"))
			return
		}
		if !ok {
			st.mu.Lock()
			st.remote.tlsBusy = false
			st.remote.tlsResult = ""
			st.mu.Unlock()
			st.publish(settingsDomainRemote)
			return
		}

		keyPath, ok, err := pickRemoteTLSFileDialog(locale.T("setPageRemoteTLSPickKeyTitle"), locale.T("setPageRemoteTLSPickKeyMsg"))
		if err != nil {
			updateRemoteTLSStatus(st, RemoteTLSStatus{}, err, "", locale.T("setPageRemoteTLSPickKeyFail"))
			return
		}
		if !ok {
			st.mu.Lock()
			st.remote.tlsBusy = false
			st.remote.tlsResult = ""
			st.mu.Unlock()
			st.publish(settingsDomainRemote)
			return
		}

		status, err := client.ImportRemoteTLSCertificate(context.Background(), chainPath, keyPath)
		updateRemoteTLSStatus(st, status, err, locale.T("setPageRemoteTLSImportOK"), locale.T("setPageRemoteTLSImportFail"))
	}()
}

func removeRemoteTLSCertificate(st *SettingsState) {
	client := st.remoteClient()
	if client == nil {
		return
	}

	st.mu.Lock()
	if st.remote.tlsBusy {
		st.mu.Unlock()
		return
	}
	st.remote.tlsBusy = true
	st.remote.tlsResult = locale.T("setPageRemoteTLSRemoving")
	st.remote.tlsResultErr = false
	st.mu.Unlock()
	st.publish(settingsDomainRemote)

	go func() {
		err := client.RemoveRemoteTLSCertificate(context.Background())
		st.mu.Lock()
		st.remote.tlsBusy = false
		if err != nil {
			st.remote.tlsResult = locale.T("setPageRemoteTLSRemoveFail", "err", err.Error())
			st.remote.tlsResultErr = true
		} else {
			// 就地清掉证书信息：只清 Configured 会让 NotAfter 残留，徽标仍报「证书已过期」。
			st.remote.tls.Configured = false
			st.remote.tls.CertDomains = nil
			st.remote.tls.NotAfter = time.Time{}
			st.remote.tls.StartedURL = ""
			st.remote.tlsResult = locale.T("setPageRemoteTLSRemoveOK")
			st.remote.tlsResultErr = false
		}
		st.mu.Unlock()
		st.publish(settingsDomainRemote)
	}()
}
