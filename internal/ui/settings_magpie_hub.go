package mcodeui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"mcode/internal/locale"
)

// magpieDefaultBaseURL 与 config.DefaultMagpieBaseURL 保持一致；UI 层不 import config，
// 这里保留一份字面量，改默认地址时两处要一起改。
const magpieDefaultBaseURL = "http://127.0.0.1:3425/v1"

// magpieHubState 记录网关弹窗的当前网关和保存状态，以及模型矩阵的构建缓存。
type magpieHubState struct {
	sheetGatewayID string
	sheetSaving    bool
	matrixCache    *magpieMatrixCacheEntry
}

// magpieGatewayStatusKind 决定网关状态胶囊的语义颜色。
type magpieGatewayStatusKind int

const (
	magpieGatewayStatusUnknown magpieGatewayStatusKind = iota
	magpieGatewayStatusOK
	magpieGatewayStatusDanger
)

// magpieGatewayStatus 是网关头部状态胶囊的内容：文字加语义类型。
type magpieGatewayStatus struct {
	Text string
	Kind magpieGatewayStatusKind
}

// magpieGatewayStatusOf 汇总一个网关的当前状态：未启用 / 未设置 API Key / 检测中 / 连接失败 / 已连接。
func magpieGatewayStatusOf(ep CustomEndpoint, pi []PiMagpieEndpoint) magpieGatewayStatus {
	if !ep.Enabled {
		return magpieGatewayStatus{Text: locale.T("setExtNotEnabled")}
	}
	if !ep.HasAPIKey {
		return magpieGatewayStatus{Text: locale.T("setExtNoAPIKey")}
	}
	var match *PiMagpieEndpoint
	for i := range pi {
		if pi[i].ID == ep.ID {
			match = &pi[i]
			break
		}
	}
	if match == nil {
		return magpieGatewayStatus{Text: locale.T("setExtDetecting")}
	}
	if match.Err != "" {
		return magpieGatewayStatus{Text: locale.T("setExtConnectFailedErr", "err", match.Err), Kind: magpieGatewayStatusDanger}
	}
	return magpieGatewayStatus{
		Text: locale.T("setExtConnectedModels", "count", len(match.Models)),
		Kind: magpieGatewayStatusOK,
	}
}

// renderMagpieHubStatusPill 渲染网关状态徽标。
func renderMagpieHubStatusPill(key string, status magpieGatewayStatus) {
	if strings.TrimSpace(status.Text) == "" {
		return
	}
	tone := ToneNeutral
	switch status.Kind {
	case magpieGatewayStatusOK:
		tone = ToneSuccess
	case magpieGatewayStatusDanger:
		tone = ToneDanger
	}
	Badge(key, status.Text, tone)
}

func magpieKeyPlaceholder(hasSavedKey bool) string {
	if hasSavedKey {
		return locale.T("setExtKeepSavedKeyPlaceholder")
	}
	return locale.T("setExtEnterGatewayAPIKeyPlaceholder")
}

func magpieFormStateSnapshot(st *SettingsState) (name, baseURL, model, keyDraft, webKeyDraft, personaURL, personasJSON string, personaRules, editHasWebKey, editHasAPIKey, personaTestBusy, personaTestShown bool, personaTestErr string, personaTestResult PersonaSourceTestResult, quotaLoading bool, quotaErr string, quotaList []string, editQuotaMap map[string]bool, busy, testing, saving bool, editErr, testErr string, testResult *CustomEndpointTestResult) {
	st.mu.Lock()
	defer st.mu.Unlock()
	e := st.endpoints
	quota := make(map[string]bool, len(e.editQuotaProviders))
	for k, v := range e.editQuotaProviders {
		quota[k] = v
	}
	list := append([]string(nil), e.quotaProviderList...)
	var res *CustomEndpointTestResult
	if e.testResult != nil {
		cp := *e.testResult
		res = &cp
	}
	isBusy := e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	return e.editName, e.editBaseURL, e.editModel, e.editAPIKey, e.editWebKey, e.editPersonaWebURL, e.editPersonasJSON,
		e.editPersonaRules, e.editHasWebKey, e.editHasAPIKey, e.personaTestBusy, e.personaTestShown, e.personaTestErr, e.personaTestResult,
		e.quotaProviderLoading, e.quotaProviderErr, list, quota, isBusy, e.testing, e.saving, e.editErr, e.testErr, res
}

// renderMagpieGatewayForm 渲染 Magpie 网关的行内编辑表单（复用自定义端点的草稿状态）。
func renderMagpieGatewayForm(st *SettingsState, id, keyDraft, webKeyDraft, personaURLDraft, personasJSONDraft string,
	editHasWebKey, editHasAPIKey, personaTestBusy, personaTestShown bool, personaTestErr string, personaTestResult PersonaSourceTestResult,
	quotaLoading bool, quotaErr string, quotaList []string, editQuotaMap map[string]bool,
	busy bool, testing, saving bool, editErr string, testErr string, testResult *CustomEndpointTestResult, modes ...string) {
	st.bindUI(ui.Current())
	mode := "hub"
	if len(modes) > 0 {
		mode = modes[0]
	}
	st.mu.Lock()
	nameDraft := st.endpoints.editName
	baseURLDraft := st.endpoints.editBaseURL
	modelDraft := st.endpoints.editModel
	personaRulesDraft := st.endpoints.editPersonaRules
	editing := st.endpoints.editing
	st.mu.Unlock()

	nameSig := ui.NewSignal(nameDraft)
	baseURLSig := ui.NewSignal(baseURLDraft)
	modelSig := ui.NewSignal(modelDraft)
	apiKeySig := ui.NewSignal(keyDraft)
	personaURLSig := ui.NewSignal(personaURLDraft)
	webKeySig := ui.NewSignal(webKeyDraft)
	personasJSONSig := ui.NewSignal(personasJSONDraft)
	personaRulesSig := ui.NewSignal(personaRulesDraft)
	curID := ui.NewSignal(id)

	ui.Watch(func() uint64 {
		return st.domainSignal(settingsDomainProviders).Get()
	}, func(_, _ uint64) {
		st.mu.Lock()
		e := st.endpoints
		isEditing := e.editing
		n, b, m, k, wk, pu, pj, pr, eid := e.editName, e.editBaseURL, e.editModel, e.editAPIKey, e.editWebKey, e.editPersonaWebURL, e.editPersonasJSON, e.editPersonaRules, e.editID
		st.mu.Unlock()
		if !isEditing {
			return
		}
		curID.Set(eid)
		nameSig.Set(n)
		baseURLSig.Set(b)
		modelSig.Set(m)
		apiKeySig.Set(k)
		webKeySig.Set(wk)
		personaURLSig.Set(pu)
		personasJSONSig.Set(pj)
		personaRulesSig.Set(pr)
	})

	isBusy := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		if editing {
			_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, b, _, _, _, _, _ := magpieFormStateSnapshot(st)
			return b
		}
		return busy
	}

	if mode == "hub" {
		renderSettingsDivider("div-hub-form")

		title := locale.T("setExtMagpieAddGatewayTitle")
		if id != "" {
			title = locale.T("setExtMagpieEditGatewayTitle")
		}
		ui.Row().Key("row-hub-form-title").
			Style(s.Padding(Space4, Space5, Space1, Space5)).
			Children(func() {
				ui.Text(title).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeProse)), s.FontWeight(600), s.TextColor(ThemePrimaryText()))
					}))
			})
	}
	renderFields := func() {
		if mode == "hub" || mode == "gateway" {
			renderSettingRow("row-magpie-gateway-name", locale.T("setExtName"), func() {
				TextField(TextFieldProps{
					Key:         "input-hub-name",
					Value:       nameSig,
					Label:       locale.T("setExtGatewayName"),
					Placeholder: "Magpie",
					Width:       settingsTextFieldWidth,
					OnChange: func(text string) {
						st.mu.Lock()
						st.endpoints.editName = text
						st.mu.Unlock()
					},
				})
			})

			renderSettingsDivider("div-hub-form-1")
		}
		if mode != "persona" {
			renderSettingRow("row-magpie-gateway-baseurl", locale.T("setExtBaseURL"), func() {
				TextField(TextFieldProps{
					Key:         "hub-baseurl-input",
					Value:       baseURLSig,
					Label:       locale.T("setExtEditItem", "name", locale.T("setExtGatewayBaseURL")),
					Placeholder: magpieDefaultBaseURL,
					Width:       settingsTextFieldWidth,
					OnChange: func(v string) {
						st.mu.Lock()
						st.endpoints.editBaseURL = v
						st.mu.Unlock()
					},
				})
			})

			renderSettingsDivider("div-hub-form-2")

			if mode != "connect" {
				renderSettingRow("row-magpie-gateway-model", locale.T("setExtDefaultModel"), func() {
					TextField(TextFieldProps{
						Key:         "hub-model-input",
						Value:       modelSig,
						Label:       locale.T("setExtEditItem", "name", locale.T("setExtGatewayDefaultModel")),
						Placeholder: locale.T("setExtAuto"),
						Width:       settingsTextFieldWidth,
						OnChange: func(v string) {
							st.mu.Lock()
							st.endpoints.editModel = v
							st.mu.Unlock()
						},
					})
				})

				renderSettingsDivider("div-hub-form-3")
			}
			keyPlaceholder := magpieKeyPlaceholder(editHasAPIKey)
			renderSettingRow("row-magpie-gateway-apikey", locale.T("setExtAPIKey"), func() {
				TextField(TextFieldProps{
					Key:         "hub-apikey-input",
					Value:       apiKeySig,
					Label:       locale.T("setExtEditItem", "name", locale.T("setExtGatewayAPIKey")),
					Placeholder: keyPlaceholder,
					Width:       settingsTextFieldWidth,
					Password:    true,
					OnChange: func(v string) {
						st.mu.Lock()
						st.endpoints.editAPIKey = v
						st.mu.Unlock()
					},
				})
			})
		}
		if mode == "hub" || mode == "persona" {
			// 人设来源
			if mode == "hub" {
				renderSettingsDivider("div-hub-persona")

				ui.Column().Key("row-hub-persona-header").
					Style(s.Padding(Space4, Space5, Space4, Space5), s.Gap(Space1)).
					Children(func() {
						ui.Text(locale.T("setExtMagpiePersonaSourceOptional")).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(s.FontSize(uiFont(TypeProse)), s.FontWeight(600), s.TextColor(ThemePrimaryText()))
							}))
					})
			}
			renderSettingRow("row-magpie-persona-weburl", locale.T("setExtMagpiePersonaWebURL"), func() {
				TextField(TextFieldProps{
					Key:         "hub-persona-weburl-input",
					Value:       personaURLSig,
					Label:       locale.T("setExtEditItem", "name", locale.T("setExtMagpiePersonaWebURLA11y")),
					Placeholder: locale.T("setExtMagpiePersonaWebURLPlaceholder"),
					Width:       settingsTextFieldWidth,
					OnChange: func(v string) {
						st.mu.Lock()
						st.endpoints.editPersonaWebURL = v
						st.mu.Unlock()
					},
				})
			})

			ui.Show(func() bool { return personaWebURLNeedsHTTPSWarning(personaURLSig.Get()) }, func() {
				ui.Row().Key("row-hub-persona-weburl-warn").
					Style(s.Padding(0, Space5, Space4, Space5)).
					Tooltip(locale.T("setExtMagpieHTTPWarningTooltip")).
					Children(func() {
						ui.Text(locale.T("setExtMagpieHTTPWarning")).
							Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeWarning())) }))
					})
			})

			renderSettingsDivider("div-hub-persona-webkey")
			renderSettingRow("row-magpie-persona-webkey", locale.T("setExtMagpiePersonaWebKey"), func() {
				placeholder := locale.T("setExtMagpiePersonaWebKeyPlaceholder")
				if editHasWebKey {
					placeholder = locale.T("setExtSavedLeaveBlankPlaceholder")
				}
				TextField(TextFieldProps{
					Key:         "hub-persona-webkey-input",
					Value:       webKeySig,
					Label:       locale.T("setExtEditItem", "name", locale.T("setExtMagpiePersonaWebKeyA11y")),
					Placeholder: placeholder,
					Width:       settingsTextFieldWidth,
					Password:    true,
					OnChange: func(v string) {
						st.mu.Lock()
						st.endpoints.editWebKey = v
						st.mu.Unlock()
					},
				})
			})

			renderSettingsDivider("div-hub-persona-rules")
			renderStackedSettingRow("row-magpie-persona-rules", locale.T("setExtMagpiePersonaRules"), func() {
				ui.Checkbox(personaRulesSig, locale.T("setExtMagpiePersonaRulesCheck")).Key("input-hub-persona-rules").Tooltip(locale.T("setExtMagpiePersonaRulesTip"))
				mounted := false
				ui.Watch(personaRulesSig.Get, func(on, _ bool) {
					if !mounted {
						mounted = true
						return
					}
					st.mu.Lock()
					st.endpoints.editPersonaRules = on
					st.mu.Unlock()
				})
			})

			renderSettingsDivider("div-hub-persona-json")
			renderStackedSettingRow("row-magpie-persona-json", locale.T("setExtMagpieManualPersonas"), func() {
				TextField(TextFieldProps{
					Key:         "area-hub-persona-json",
					Value:       personasJSONSig,
					Label:       locale.T("setExtMagpieManualPersonasA11y"),
					Placeholder: locale.T("setExtMagpieManualPersonasPlaceholder"),
					FillWidth:   true,
					Multiline:   true,
					MinLines:    3,
					MaxLines:    8,
					OnChange: func(text string) {
						st.mu.Lock()
						st.endpoints.editPersonasJSON = text
						st.mu.Unlock()
					},
				})
			})

			if mode == "hub" {
				renderSettingsDivider("div-hub-persona-test")
				renderSettingRow("row-magpie-persona-test", locale.T("setExtMagpieTestPersonas"), func() {
					testLabel := func() string {
						st.domainSignal(settingsDomainProviders).Get()
						ptBusy := personaTestBusy
						if editing {
							_, _, _, _, _, _, _, _, _, _, ptBusy, _, _, _, _, _, _, _, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
						}
						if ptBusy {
							return locale.T("setExtTesting")
						}
						return locale.T("setExtTestAndRefresh")
					}
					pressed := motionPressScale(true)
					personaTestBtn := ui.ButtonBase().Key("btn-hub-persona-test").
						Label(testLabel).
						Style(s.Dynamic(func() s.Attr {
							off := isBusy()
							st := s.Of(s.Radius(RadiusSM), s.Padding(Space1, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
							if !off {
								st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
								st = s.Of(st, s.Pressed(pressed))
							}
							return s.Of(st, motionPressScale(false))
						})).Disabled(isBusy)

					focusRing(personaTestBtn)
					personaTestBtn.OnClick(func() {
						if !isBusy() {
							testMagpiePersonas(st)
						}
					})
					personaTestBtn.Children(func() {
						ui.Text(testLabel).
							Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeAccent())) }))
					})
				})
			}

			type personaTestStatus struct {
				shown bool
				err   string
				msg   string
			}
			personaTestMemo := ui.NewMemo(func() personaTestStatus {
				st.domainSignal(settingsDomainProviders).Get()
				ptShown, ptErr, ptRes := personaTestShown, personaTestErr, personaTestResult
				if editing {
					_, _, _, _, _, _, _, _, _, _, _, ptShown, ptErr, ptRes, _, _, _, _, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
				}
				return personaTestStatus{shown: ptShown, err: ptErr, msg: ptRes.Message}
			})
			ui.Show(func() bool { return personaTestMemo.Get().err != "" }, func() {
				ui.Row().Key("row-hub-persona-test-err").
					Style(s.Padding(Space1, Space5)).
					Children(func() {
						ui.Text(func() string { return personaTestMemo.Get().err }).
							Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger())) }))
					})
			})
			ui.Show(func() bool {
				ps := personaTestMemo.Get()
				return ps.err == "" && ps.shown
			}, func() {
				ui.Row().Key("row-hub-persona-test-res").
					Style(s.Padding(Space1, Space5)).
					Children(func() {
						ui.Text(func() string {
							text := personaTestMemo.Get().msg
							if text == "" {
								return locale.T("setExtMagpiePersonaTestOK")
							}
							return text
						}).Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
						}))
					})
			})
		}
		if (mode == "hub" || mode == "gateway") && id != "" {
			// 菜单栏额度
			renderSettingsDivider("div-hub-quota")

			renderSettingRow("row-magpie-gateway-quota", locale.T("setExtMenuBarQuota"), func() {
				refreshProvidersLabel := locale.T("setExtRefreshProviders")
				refreshBtn := ui.ButtonBase().Key("btn-hub-quota-refresh").
					Label(refreshProvidersLabel).
					Disabled(isBusy).
					Style(s.Dynamic(func() s.Attr {
						st := s.Of(s.Radius(RadiusSM), s.Padding(Space1, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
						if !isBusy() {
							st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
						}
						return st
					}))
				focusRing(refreshBtn)
				refreshBtn.OnClick(func() {
					if !isBusy() {
						loadMagpieQuotaProviders(st, curID.Peek())
					}
				})
				refreshBtn.Children(func() {
					ui.Text(refreshProvidersLabel).
						Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) }))
				})
			})

			quotaPhaseMemo := ui.NewMemo(func() string {
				st.domainSignal(settingsDomainProviders).Get()
				qLoading, qErr, qList, _ := quotaLoading, quotaErr, quotaList, editQuotaMap
				if editing {
					_, _, _, _, _, _, _, _, _, _, _, _, _, _, qLoading, qErr, qList, _, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
				}
				switch {
				case qLoading:
					return "loading"
				case qErr != "":
					return "err"
				case len(qList) == 0:
					return "empty"
				default:
					return "list"
				}
			})
			quotaErrMemo := ui.NewMemo(func() string {
				st.domainSignal(settingsDomainProviders).Get()
				qErr := quotaErr
				if editing {
					_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, qErr, _, _, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
				}
				return qErr
			})
			ui.DynamicOn(quotaPhaseMemo.Get, func(phase string) {
				switch phase {
				case "loading":
					ui.Row().Key("row-hub-quota-loading").
						Style(s.Padding(Space2, Space5, Space4, Space5)).
						Children(func() {
							ui.Text(locale.T("setExtLoadingGatewayProviders")).
								Style(s.Dynamic(func() s.Attr {
									return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
								}))
						})
				case "err":
					ui.Row().Key("row-hub-quota-err").
						Style(s.Padding(Space2, Space5, Space4, Space5)).
						Children(func() {
							ui.Text(func() string { return locale.T("setExtLoadQuotaProvidersErr", "err", quotaErrMemo.Get()) }).
								Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger())) }))
						})
				case "empty":
					ui.Row().Key("row-hub-quota-empty").
						Style(s.Padding(Space2, Space5, Space4, Space5)).
						Children(func() {
							ui.Text(locale.T("setExtMagpieNoQuotaCards")).
								Style(s.Dynamic(func() s.Attr {
									return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
								}))
						})
				case "list":
					ui.Column().Key("col-hub-quota-list").
						Style(s.Padding(Space2, Space5), s.Gap(Space2)).
						Children(func() {
							ui.For(func() []string {
								st.domainSignal(settingsDomainProviders).Get()
								qList := quotaList
								if editing {
									_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, qList, _, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
								}
								return qList
							}, func(qID string) string { return qID }, func(idCapture string) {
								qMap := editQuotaMap
								if editing {
									_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, qMap, _, _, _, _, _, _ = magpieFormStateSnapshot(st)
								}
								checkedSig := ui.NewSignal(qMap[idCapture])
								ui.Checkbox(checkedSig, trayQuotaProviderLabel(idCapture)).Key("input-hub-quota-" + idCapture)
								mounted := false
								ui.Watch(checkedSig.Get, func(on, _ bool) {
									if !mounted {
										mounted = true
										return
									}
									st.mu.Lock()
									if st.endpoints.editQuotaProviders == nil {
										st.endpoints.editQuotaProviders = make(map[string]bool)
									}
									st.endpoints.editQuotaProviders[idCapture] = on
									st.mu.Unlock()
								})
							})
						})
				}
			})
		}
	}
	if mode == "persona" || mode == "gateway" {
		renderSettingsSection("sec-magpie-form-"+mode, "", renderFields)
	} else {
		renderFields()
	}
	// 测试结果
	type formTestStatus struct {
		kind string // "", "err", "res"
		text string
	}
	formTestMemo := ui.NewMemo(func() formTestStatus {
		st.domainSignal(settingsDomainProviders).Get()
		if mode == "persona" || mode == "connect" {
			return formTestStatus{}
		}
		tErr, tRes := testErr, testResult
		if editing {
			_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, tErr, tRes = magpieFormStateSnapshot(st)
		}
		if tErr != "" {
			return formTestStatus{kind: "err", text: tErr}
		}
		if tRes != nil {
			text := locale.T("setExtConnectSuccessModels", "ms", tRes.Latency.Milliseconds(), "count", len(tRes.Models))
			if !tRes.OK {
				text = tRes.Message
				if text == "" {
					text = locale.T("setExtConnectFailed")
				}
			}
			return formTestStatus{kind: "res", text: text}
		}
		return formTestStatus{}
	})
	editErrMemo := ui.NewMemo(func() string {
		st.domainSignal(settingsDomainProviders).Get()
		eErr := editErr
		if editing {
			_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, eErr, _, _ = magpieFormStateSnapshot(st)
		}
		return eErr
	})
	ui.Show(func() bool { return formTestMemo.Get().kind == "err" }, func() {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-test-err")
		}
		ui.Row().Key("row-hub-form-test-err").
			Style(s.Padding(Space3, Space5)).
			Children(func() {
				ui.Text(func() string { return formTestMemo.Get().text }).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger())) }))
			})
	})
	ui.Show(func() bool { return formTestMemo.Get().kind == "res" }, func() {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-test-res")
		}
		ui.Row().Key("row-hub-form-test-res").
			Style(s.Padding(Space3, Space5)).
			Children(func() {
				ui.Text(func() string { return formTestMemo.Get().text }).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
					}))
			})
	})
	ui.Show(func() bool { return editErrMemo.Get() != "" }, func() {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-edit-err")
		}
		ui.Row().Key("row-hub-form-edit-err").
			Style(s.Padding(Space3, Space5)).
			Children(func() {
				ui.Text(editErrMemo.Get).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeDanger())) }))
			})
	})

	if mode == "gateway" || mode == "persona" {
		return
	}
	if mode == "hub" {
		renderSettingsDivider("div-hub-form-actions")
	}

	buttonsStyle := s.Gap(Space4)
	// 行内表单（未连接时的「连接」表单）没有行内边距，按钮自己留白，
	// 让左边与上面的表单项对齐、下边与卡片底边留出间距。
	if mode == "connect" || mode == "hub" {
		buttonsStyle = s.Of(buttonsStyle, s.Padding(Space3, Space5))
	}
	ui.Row().Key("row-hub-form-buttons").Style(buttonsStyle).
		Children(func() {
			pressed := motionPressScale(true)
			if mode == "hub" {
				testLabel := func() string {
					st.domainSignal(settingsDomainProviders).Get()
					t := testing
					if editing {
						_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, t, _, _, _, _ = magpieFormStateSnapshot(st)
					}
					if t {
						return locale.T("setExtTesting")
					}
					return locale.T("setExtTestConnection")
				}
				testBtn := ui.ButtonBase().Key("btn-hub-test").
					Label(testLabel).
					Style(s.Dynamic(func() s.Attr {
						st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
						if !isBusy() {
							st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
							st = s.Of(st, s.Pressed(pressed))
						}
						return s.Of(st, motionPressScale(false))
					})).Disabled(isBusy)

				focusRing(testBtn)
				testBtn.OnClick(func() {
					if !isBusy() {
						testCustomEndpoint(st)
					}
				})
				testBtn.Children(func() {
					ui.Text(testLabel).
						Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeSecondaryText())) }))
				})
			}
			saveLabel := func() string {
				st.domainSignal(settingsDomainProviders).Get()
				sv := saving
				if editing {
					_, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, _, sv, _, _, _ = magpieFormStateSnapshot(st)
				}
				if sv {
					return locale.T("setExtSaving")
				}
				if mode == "connect" {
					return locale.T("setExtConnect")
				}
				return locale.T("commonSave")
			}
			saveBtn := ui.ButtonBase().Key("btn-hub-save").
				Label(saveLabel).
				Style(s.Dynamic(func() s.Attr {
					st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeAccent()), s.Cursor(s.CursorPointer))
					if !isBusy() {
						st = s.Of(st, s.Hover(s.Background(ThemeAccent().Alpha(0.85))))
						st = s.Of(st, s.Pressed(pressed))
					}
					return s.Of(st, motionPressScale(false))
				})).Disabled(isBusy)

			focusRing(saveBtn)
			saveBtn.OnClick(func() {
				if !isBusy() {
					saveCustomEndpoint(st)
				}
			})
			saveBtn.Children(func() {
				ui.Text(saveLabel).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeOnAccent())) }))
			})

			if mode != "connect" {
				cancelLabel := locale.T("commonCancel")
				cancelBtn := ui.ButtonBase().Key("btn-hub-cancel").
					Label(cancelLabel).
					Style(s.Dynamic(func() s.Attr {
						st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
						if !isBusy() {
							st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
							st = s.Of(st, s.Pressed(pressed))
						}
						return s.Of(st, motionPressScale(false))
					})).Disabled(isBusy)

				focusRing(cancelBtn)
				cancelBtn.OnClick(func() {
					if !isBusy() {
						st.mu.Lock()
						closeCustomEndpointForm(st)
						st.mu.Unlock()
						st.publish(settingsDomainProviders)
					}
				})
				cancelBtn.Children(func() {
					ui.Text(cancelLabel).
						Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeSecondaryText())) }))
				})
			}
		})
}

func renderMagpieSheetFooter(st *SettingsState, testKey string, testLabel func() string, isBusy func() bool, isSaving func() bool, onTest, onSave func()) {
	pressed := motionPressScale(true)
	testBtn := ui.ButtonBase().Key(testKey).
		Label(testLabel).
		Style(s.Dynamic(func() s.Attr {
			st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
			if !isBusy() {
				st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
				st = s.Of(st, s.Pressed(pressed))
			}
			return s.Of(st, motionPressScale(false))
		})).Disabled(isBusy)

	focusRing(testBtn)
	testBtn.OnClick(func() {
		if !isBusy() && onTest != nil {
			onTest()
		}
	})
	testBtn.Children(func() {
		ui.Text(testLabel).
			Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeSecondaryText())) }))
	})

	ui.Spacer()

	cancelLabel := locale.T("commonCancel")
	cancelBtn := ui.ButtonBase().Key("btn-hub-cancel").
		Label(cancelLabel).
		Style(s.Dynamic(func() s.Attr {
			st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeHover()), s.Cursor(s.CursorPointer))
			if !isBusy() {
				st = s.Of(st, s.Hover(s.Background(ThemeOverlay(0.15))))
				st = s.Of(st, s.Pressed(pressed))
			}
			return s.Of(st, motionPressScale(false))
		})).Disabled(isBusy)

	focusRing(cancelBtn)
	cancelBtn.OnClick(func() {
		if !isBusy() {
			st.mu.Lock()
			closeCustomEndpointForm(st)
			st.mu.Unlock()
			closeSettingsSheet(st)
			st.publish(settingsDomainProviders)
		}
	})
	cancelBtn.Children(func() {
		ui.Text(cancelLabel).
			Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeSecondaryText())) }))
	})

	saveLabel := func() string {
		if isSaving() {
			return locale.T("setExtSaving")
		}
		return locale.T("commonSave")
	}
	saveBtn := ui.ButtonBase().Key("btn-hub-save").
		Label(saveLabel).
		Style(s.Dynamic(func() s.Attr {
			st := s.Of(s.Radius(RadiusSM), s.Padding(Space2, Space4), s.Background(ThemeAccent()), s.Cursor(s.CursorPointer))
			if !isBusy() {
				st = s.Of(st, s.Hover(s.Background(ThemeAccent().Alpha(0.85))))
				st = s.Of(st, s.Pressed(pressed))
			}
			return s.Of(st, motionPressScale(false))
		})).Disabled(isBusy)

	focusRing(saveBtn)
	saveBtn.OnClick(func() {
		if !isBusy() && onSave != nil {
			onSave()
		}
	})
	saveBtn.Children(func() {
		ui.Text(saveLabel).
			Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeBody)), s.TextColor(ThemeOnAccent())) }))
	})
}

func renderMagpieGatewaySheetFooter(st *SettingsState) {
	st.bindUI(ui.Current())
	isBusy := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		e := st.endpoints
		st.mu.Unlock()
		return e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	}
	isSaving := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		saving := st.endpoints.saving
		st.mu.Unlock()
		return saving
	}
	testLabel := func() string {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		testing := st.endpoints.testing
		st.mu.Unlock()
		if testing {
			return locale.T("setExtTesting")
		}
		return locale.T("setExtTestConnection")
	}
	renderMagpieSheetFooter(st, "btn-hub-test", testLabel, isBusy, isSaving, func() {
		testCustomEndpoint(st)
	}, func() {
		st.mu.Lock()
		st.magpieHub.sheetSaving = true
		st.mu.Unlock()
		saveCustomEndpoint(st)
	})
}

func renderMagpiePersonasSheetFooter(st *SettingsState) {
	st.bindUI(ui.Current())
	isBusy := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		e := st.endpoints
		st.mu.Unlock()
		return e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	}
	isSaving := func() bool {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		saving := st.endpoints.saving
		st.mu.Unlock()
		return saving
	}
	testLabel := func() string {
		st.domainSignal(settingsDomainProviders).Get()
		st.mu.Lock()
		ptBusy := st.endpoints.personaTestBusy
		st.mu.Unlock()
		if ptBusy {
			return locale.T("setExtTesting")
		}
		return locale.T("setExtMagpieTestPersonas")
	}
	renderMagpieSheetFooter(st, "btn-hub-persona-test", testLabel, isBusy, isSaving, func() {
		testMagpiePersonas(st)
	}, func() {
		saveCustomEndpoint(st)
	})
}
