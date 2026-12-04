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

// renderMagpieGatewayForm 渲染 Magpie 网关的行内编辑表单（复用自定义端点的草稿状态）。
func renderMagpieGatewayForm(st *SettingsState, id, keyDraft, webKeyDraft, personaURLDraft, personasJSONDraft string,
	editHasWebKey, editHasAPIKey, personaTestBusy, personaTestShown bool, personaTestErr string, personaTestResult PersonaSourceTestResult,
	quotaLoading bool, quotaErr string, quotaList []string, editQuotaMap map[string]bool,
	busy bool, testing, saving bool, editErr string, testErr string, testResult *CustomEndpointTestResult, modes ...string) {
	mode := "hub"
	if len(modes) > 0 {
		mode = modes[0]
	}
	st.mu.Lock()
	nameDraft := st.endpoints.editName
	baseURLDraft := st.endpoints.editBaseURL
	modelDraft := st.endpoints.editModel
	personaRulesDraft := st.endpoints.editPersonaRules
	st.mu.Unlock()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if mode == "hub" {
		renderSettingsDivider("div-hub-form")

		title := locale.T("setExtMagpieAddGatewayTitle")
		if id != "" {
			title = locale.T("setExtMagpieEditGatewayTitle")
		}
		ui.Row().Key("row-hub-form-title").
			Style(ui.Style{Padding: s.Pad(Space4, Space5, Space1, Space5)}).
			Children(func() {
				ui.Text(title).
					Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
			})

	}
	renderFields := func() {
		if mode == "hub" || mode == "gateway" {
			renderSettingRow("row-magpie-gateway-name", locale.T("setExtName"), func() {
				TextField(TextFieldProps{
					Key:         "input-hub-name",
					Value:       &nameDraft,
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
				textFunc(
					func(*SettingsState) (string, bool) { return baseURLDraft, false },
					func(st *SettingsState, v string) {
						st.mu.Lock()
						st.endpoints.editBaseURL = v
						st.mu.Unlock()
					},
					magpieDefaultBaseURL,
				).withWidth(settingsTextFieldWidth).render(st, setting{ID: "hub-baseurl", Title: locale.T("setExtGatewayBaseURL")})
			})

			renderSettingsDivider("div-hub-form-2")

			if mode != "connect" {
				renderSettingRow("row-magpie-gateway-model", locale.T("setExtDefaultModel"), func() {
					textFunc(
						func(*SettingsState) (string, bool) { return modelDraft, false },
						func(st *SettingsState, v string) {
							st.mu.Lock()
							st.endpoints.editModel = v
							st.mu.Unlock()
						},
						locale.T("setExtAuto"),
					).withWidth(settingsTextFieldWidth).render(st, setting{ID: "hub-model", Title: locale.T("setExtGatewayDefaultModel")})
				})

				renderSettingsDivider("div-hub-form-3")

			}
			keyPlaceholder := magpieKeyPlaceholder(editHasAPIKey)
			renderSettingRow("row-magpie-gateway-apikey", locale.T("setExtAPIKey"), func() {
				textFunc(
					func(*SettingsState) (string, bool) { return keyDraft, false },
					func(st *SettingsState, v string) {
						st.mu.Lock()
						st.endpoints.editAPIKey = v
						st.mu.Unlock()
					},
					keyPlaceholder,
				).withWidth(settingsTextFieldWidth).withSecret().render(st, setting{ID: "hub-apikey", Title: locale.T("setExtGatewayAPIKey")})
			})

		}
		if mode == "hub" || mode == "persona" {
			// 人设来源
			if mode == "hub" {
				renderSettingsDivider("div-hub-persona")

				ui.Column().Key("row-hub-persona-header").
					Style(ui.Style{Padding: s.Pad(Space4, Space5, Space4, Space5), Gap: Space1}).
					Children(func() {
						ui.Text(locale.T("setExtMagpiePersonaSourceOptional")).
							Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
					})

			}
			renderSettingRow("row-magpie-persona-weburl", locale.T("setExtMagpiePersonaWebURL"), func() {
				textFunc(
					func(*SettingsState) (string, bool) { return personaURLDraft, false },
					func(st *SettingsState, v string) {
						st.mu.Lock()
						st.endpoints.editPersonaWebURL = v
						st.mu.Unlock()
					},
					locale.T("setExtMagpiePersonaWebURLPlaceholder"),
				).withWidth(settingsTextFieldWidth).render(st, setting{ID: "hub-persona-weburl", Title: locale.T("setExtMagpiePersonaWebURLA11y")})
			})

			if personaWebURLNeedsHTTPSWarning(personaURLDraft) {
				ui.Row().Key("row-hub-persona-weburl-warn").
					Style(ui.Style{Padding: s.Pad(0, Space5, Space4, Space5)}).
					Tooltip(locale.T("setExtMagpieHTTPWarningTooltip")).
					Children(func() {
						ui.Text(locale.T("setExtMagpieHTTPWarning")).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeWarning()})
					})
			}

			renderSettingsDivider("div-hub-persona-webkey")
			renderSettingRow("row-magpie-persona-webkey", locale.T("setExtMagpiePersonaWebKey"), func() {
				placeholder := locale.T("setExtMagpiePersonaWebKeyPlaceholder")
				if editHasWebKey {
					placeholder = locale.T("setExtSavedLeaveBlankPlaceholder")
				}
				textFunc(
					func(*SettingsState) (string, bool) { return webKeyDraft, false },
					func(st *SettingsState, v string) {
						st.mu.Lock()
						st.endpoints.editWebKey = v
						st.mu.Unlock()
					},
					placeholder,
				).withWidth(settingsTextFieldWidth).withSecret().render(st, setting{ID: "hub-persona-webkey", Title: locale.T("setExtMagpiePersonaWebKeyA11y")})
			})

			renderSettingsDivider("div-hub-persona-rules")
			renderStackedSettingRow("row-magpie-persona-rules", locale.T("setExtMagpiePersonaRules"), func() {
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep personaRulesDraft in a *ui.Signal and pass it
				cb := ui.Checkbox(&personaRulesDraft, locale.T("setExtMagpiePersonaRulesCheck")).Key("input-hub-persona-rules").Tooltip(locale.T("setExtMagpiePersonaRulesTip"))
				// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
				if cb.Changed() {
					st.mu.Lock()
					st.endpoints.editPersonaRules = personaRulesDraft
					st.mu.Unlock()
				}
			})

			renderSettingsDivider("div-hub-persona-json")
			renderStackedSettingRow("row-magpie-persona-json", locale.T("setExtMagpieManualPersonas"), func() {
				TextField(TextFieldProps{
					Key:         "area-hub-persona-json",
					Value:       &personasJSONDraft,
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
					testLabel := locale.T("setExtTestAndRefresh")
					if personaTestBusy {
						testLabel = locale.T("setExtTesting")
					}
					personaTestBtn := ui.ButtonBase().Key("btn-hub-persona-test").
						Label(testLabel).
						Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
							Space1, Space4), Background: ThemeHover(), Cursor: s.CursorPointer}).Disabled(busy)

					// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
					scale := motionPressScale(personaTestBtn, "button-press-scale", !busy && personaTestBtn.Pressed())
					// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
					personaTestBtn.Scale(scale, scale)
					// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
					if !busy && personaTestBtn.Hovered() {
						// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
						personaTestBtn.Background(ThemeOverlay(0.15))
					}
					focusRing(personaTestBtn)
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					if !busy && personaTestBtn.Clicked() {
						testMagpiePersonas(st)
					}
					personaTestBtn.Children(func() {
						ui.Text(testLabel).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeAccent()})
					})
				})
			}

			if personaTestErr != "" {
				ui.Row().Key("row-hub-persona-test-err").
					Style(ui.Style{Padding: s.Pad(Space1, Space5)}).
					Children(func() {
						ui.Text(personaTestErr).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
					})
			} else if personaTestShown {
				text := personaTestResult.Message
				if text == "" {
					text = locale.T("setExtMagpiePersonaTestOK")
				}
				ui.Row().Key("row-hub-persona-test-res").
					Style(ui.Style{Padding: s.Pad(Space1, Space5)}).
					Children(func() {
						ui.Text(text).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					})
			}

		}
		if (mode == "hub" || mode == "gateway") && id != "" {
			// 菜单栏额度
			renderSettingsDivider("div-hub-quota")

			renderSettingRow("row-magpie-gateway-quota", locale.T("setExtMenuBarQuota"), func() {
				refreshProvidersLabel := locale.T("setExtRefreshProviders")
				refreshBtn := ui.ButtonBase().Key("btn-hub-quota-refresh").
					Label(refreshProvidersLabel).
					Disabled(busy).
					Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
						Space1, Space4), Background: ThemeHover(), Cursor: s.CursorPointer})
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if !busy && refreshBtn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					refreshBtn.Background(ThemeOverlay(0.15))
				}
				focusRing(refreshBtn)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if !busy && refreshBtn.Clicked() {
					loadMagpieQuotaProviders(st, id)
				}
				refreshBtn.Children(func() {
					ui.Text(refreshProvidersLabel).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				})
			})

			if quotaLoading {
				ui.Row().Key("row-hub-quota-loading").
					Style(ui.Style{Padding: s.Pad(Space2, Space5, Space4, Space5)}).
					Children(func() {
						ui.Text(locale.T("setExtLoadingGatewayProviders")).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					})
			} else if quotaErr != "" {
				ui.Row().Key("row-hub-quota-err").
					Style(ui.Style{Padding: s.Pad(Space2, Space5, Space4, Space5)}).
					Children(func() {
						ui.Text(locale.T("setExtLoadQuotaProvidersErr", "err", quotaErr)).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
					})
			} else if len(quotaList) == 0 {
				ui.Row().Key("row-hub-quota-empty").
					Style(ui.Style{Padding: s.Pad(Space2, Space5, Space4, Space5)}).
					Children(func() {
						ui.Text(locale.T("setExtMagpieNoQuotaCards")).
							Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
					})
			} else {
				ui.Column().Key("col-hub-quota-list").
					Style(ui.Style{Padding: s.Pad(Space2, Space5), Gap: Space2}).
					Children(func() {
						for _, qID := range quotaList {
							idCapture := qID
							checked := editQuotaMap[idCapture]
							// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep checked in a *ui.Signal and pass it
							cb := ui.Checkbox(&checked, trayQuotaProviderLabel(idCapture)).Key("input-hub-quota-" + idCapture)
							// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
							if cb.Changed() {
								st.mu.Lock()
								if st.endpoints.editQuotaProviders == nil {
									st.endpoints.editQuotaProviders = make(map[string]bool)
								}
								st.endpoints.editQuotaProviders[idCapture] = checked
								st.mu.Unlock()
							}
						}
					})
			}

		}
	}
	if mode == "persona" || mode == "gateway" {
		renderSettingsSection("sec-magpie-form-"+mode, "", renderFields)
	} else {
		renderFields()
	}
	// 测试结果
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if mode != "persona" && mode != "connect" && testErr != "" {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-test-err")
		}
		ui.Row().Key("row-hub-form-test-err").
			Style(ui.Style{Padding: s.Pad(Space3, Space5)}).
			Children(func() {
				ui.Text(testErr).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			})
	} else if mode != "persona" && mode != "connect" && testResult != nil {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-test-res")
		}
		text := locale.T("setExtConnectSuccessModels", "ms", testResult.Latency.Milliseconds(), "count", len(testResult.Models))
		if !testResult.OK {
			text = testResult.Message
			if text == "" {
				text = locale.T("setExtConnectFailed")
			}
		}
		ui.Row().Key("row-hub-form-test-res").
			Style(ui.Style{Padding: s.Pad(Space3, Space5)}).
			Children(func() {
				ui.Text(text).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
			})
	}

	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if editErr != "" {
		if mode == "hub" {
			renderSettingsDivider("div-hub-form-edit-err")
		}
		ui.Row().Key("row-hub-form-edit-err").
			Style(ui.Style{Padding: s.Pad(Space3, Space5)}).
			Children(func() {
				ui.Text(editErr).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			})
	}

	if mode == "gateway" || mode == "persona" {
		return
	}
	if mode == "hub" {
		renderSettingsDivider("div-hub-form-actions")
	}

	buttonsRow := ui.Row().Key("row-hub-form-buttons")
	// 行内表单（未连接时的「连接」表单）没有行内边距，按钮自己留白，
	// 让左边与上面的表单项对齐、下边与卡片底边留出间距。
	if mode == "connect" || mode == "hub" {
		// TODO(mygo 1.0): .Padding is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		buttonsRow = buttonsRow.Padding(Space3, Space5)
	}
	// TODO(mygo 1.0): .Gap is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
	buttonsRow.Gap(Space4).
		Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mode == "hub" {
				testLabel := locale.T("setExtTestConnection")
				if testing {
					testLabel = locale.T("setExtTesting")
				}
				testBtn := ui.ButtonBase().Key("btn-hub-test").
					Label(testLabel).
					Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
						Space2, Space4), Background: ThemeHover(), Cursor: s.CursorPointer}).Disabled(busy)

				// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
				scale := motionPressScale(testBtn, "button-press-scale", !busy && testBtn.Pressed())
				testBtn.Scale(scale, scale)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if !busy && testBtn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					testBtn.Background(ThemeOverlay(0.15))
				}
				focusRing(testBtn)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if !busy && testBtn.Clicked() {
					testCustomEndpoint(st)
				}
				testBtn.Children(func() {
					ui.Text(testLabel).
						Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
				})

			}
			saveLabel := locale.T("commonSave")
			if mode == "connect" {
				saveLabel = locale.T("setExtConnect")
			}
			if saving {
				saveLabel = locale.T("setExtSaving")
			}
			saveBtn := ui.ButtonBase().Key("btn-hub-save").
				Label(saveLabel).
				Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
					Space2, Space4), Background: ThemeAccent(), Cursor: s.CursorPointer}).Disabled(busy)

			// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
			scale := motionPressScale(saveBtn, "button-press-scale", !busy && saveBtn.Pressed())
			saveBtn.Scale(scale, scale)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
			if !busy && saveBtn.Hovered() {
				// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				saveBtn.Background(ThemeAccent().Alpha(0.85))
			}
			focusRing(saveBtn)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			if !busy && saveBtn.Clicked() {
				saveCustomEndpoint(st)
			}
			saveBtn.Children(func() {
				ui.Text(saveLabel).
					Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeOnAccent()})
			})

			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mode != "connect" {
				cancelLabel := locale.T("commonCancel")
				cancelBtn := ui.ButtonBase().Key("btn-hub-cancel").
					Label(cancelLabel).
					Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
						Space2, Space4), Background: ThemeHover(), Cursor: s.CursorPointer}).Disabled(busy)

				// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
				scale := motionPressScale(cancelBtn, "button-press-scale", !busy && cancelBtn.Pressed())
				cancelBtn.Scale(scale, scale)
				// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
				if !busy && cancelBtn.Hovered() {
					// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
					cancelBtn.Background(ThemeOverlay(0.15))
				}
				focusRing(cancelBtn)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if !busy && cancelBtn.Clicked() {
					st.mu.Lock()
					closeCustomEndpointForm(st)
					st.mu.Unlock()
					st.invalidate()
				}
				cancelBtn.Children(func() {
					ui.Text(cancelLabel).
						Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
				})
			}
		})
}

func renderMagpieSheetFooter(st *SettingsState, testKey, testLabel string, busy, saving bool, onTest, onSave func()) {
	testBtn := ui.ButtonBase().Key(testKey).
		Label(testLabel).
		Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
			Space2, Space4), Background: ThemeHover(), Cursor: s.CursorPointer}).Disabled(busy)

	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(testBtn, "button-press-scale", !busy && testBtn.Pressed())
		// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
		testBtn.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if !busy && testBtn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		testBtn.Background(ThemeOverlay(0.15))
	}
	focusRing(testBtn)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if !busy && testBtn.Clicked() && onTest != nil {
		onTest()
	}
	testBtn.Children(func() {
		ui.Text(testLabel).
			Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
	})

	ui.Spacer()

	cancelLabel := locale.T("commonCancel")
	cancelBtn := ui.ButtonBase().Key("btn-hub-cancel").
		Label(cancelLabel).
		Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
			Space2, Space4), Background: ThemeHover(), Cursor: s.CursorPointer}).Disabled(busy)

	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(cancelBtn, "button-press-scale", !busy && cancelBtn.Pressed())
		cancelBtn.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if !busy && cancelBtn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		cancelBtn.Background(ThemeOverlay(0.15))
	}
	focusRing(cancelBtn)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if !busy && cancelBtn.Clicked() {
		st.mu.Lock()
		closeCustomEndpointForm(st)
		st.mu.Unlock()
		closeSettingsSheet(st)
		st.invalidate()
	}
	cancelBtn.Children(func() {
		ui.Text(cancelLabel).
			Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeSecondaryText()})
	})

	saveLabel := locale.T("commonSave")
	if saving {
		saveLabel = locale.T("setExtSaving")
	}
	saveBtn := ui.ButtonBase().Key("btn-hub-save").
		Label(saveLabel).
		Style(ui.Style{Radius: RadiusSM, Padding: s.Pad(
			Space2, Space4), Background: ThemeAccent(), Cursor: s.CursorPointer}).Disabled(busy)

	{
		// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
		scale := motionPressScale(saveBtn, "button-press-scale", !busy && saveBtn.Pressed())
		saveBtn.Scale(scale, scale)
	}
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if !busy && saveBtn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		saveBtn.Background(ThemeAccent().Alpha(0.85))
	}
	focusRing(saveBtn)
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if !busy && saveBtn.Clicked() && onSave != nil {
		onSave()
	}
	saveBtn.Children(func() {
		ui.Text(saveLabel).
			Style(ui.Style{FontSize: uiFont(TypeBody), TextColor: ThemeOnAccent()})
	})
}

func renderMagpieGatewaySheetFooter(st *SettingsState) {
	st.mu.Lock()
	e := st.endpoints
	busy := e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	testing := e.testing
	saving := e.saving
	st.mu.Unlock()

	testLabel := locale.T("setExtTestConnection")
	if testing {
		testLabel = locale.T("setExtTesting")
	}
	renderMagpieSheetFooter(st, "btn-hub-test", testLabel, busy, saving, func() {
		testCustomEndpoint(st)
	}, func() {
		st.mu.Lock()
		st.magpieHub.sheetSaving = true
		st.mu.Unlock()
		saveCustomEndpoint(st)
	})
}

func renderMagpiePersonasSheetFooter(st *SettingsState) {
	st.mu.Lock()
	e := st.endpoints
	busy := e.saving || e.testing || e.personaTestBusy || e.toggling || e.deletingID != ""
	personaTestBusy := e.personaTestBusy
	saving := e.saving
	st.mu.Unlock()

	testLabel := locale.T("setExtMagpieTestPersonas")
	if personaTestBusy {
		testLabel = locale.T("setExtTesting")
	}
	renderMagpieSheetFooter(st, "btn-hub-persona-test", testLabel, busy, saving, func() {
		testMagpiePersonas(st)
	}, func() {
		saveCustomEndpoint(st)
	})
}
