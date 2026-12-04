package mcodeui

import (
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/locale"
)

func renderAutomationEditor(s *chatState, as *automationState, isNew bool, selectedID, formErr string, saving, confirmDelete bool, runningIDs, busyIDs map[string]bool, selectedUnread int, includeArchived, runsLoading bool, runsErr string, runs []AutomationRun, runRead map[string]time.Time, runArchived map[string]bool, openRunID string) {
	c := ui.Current()
	// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
	if c.Shortcut(ui.Cmd, ui.KeyS) && !saving {
		s.saveAutomation()
	}
	// 标题与操作栏
	ui.Row().Key("automation-detail-header").
		Style(ui.Style{Width: style.Fill, Wrap: true, Align: style.Center}).
		Children(func() {
			title := as.name
			if isNew {
				title = locale.T("swmAutoNew")
			}
			ui.Text(title).
				Style(ui.Style{FontSize: uiFont(TypePageTitle), FontWeight: 600, TextColor: ThemePrimaryText(), Grow: 1})
		})
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if as.confirmRun {
		ui.Row().Key("automation-confirm-run").Style(ui.Style{Gap: Space2, Wrap: true}).Children(func() {
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("swmAutoSaveAndRun"), Label: "automation-save-run", Disabled: saving, OnClick: func() { as.confirmRun = false; as.runAfterSave = true; s.saveAutomation() }, Variant: ButtonPrimary})
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("swmAutoRunSavedConfig"), Label: "automation-saved-run", Disabled: saving, OnClick: func() {
				as.confirmRun = false
				as.editorOpen = false
				as.stopSchedulePreview()
				s.runAutomationNow(selectedID)
			}, Variant: ButtonSecondary})
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("commonCancel"), Label: "automation-cancel-run", OnClick: func() { as.confirmRun = false; s.invalidate() }, Variant: ButtonGhost})
		})
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if as.conflict {
		ui.Row().Key("automation-conflict-banner").Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
			ui.Text(locale.T("swmAutoConflictModified")).Style(ui.Style{TextColor: ThemeWarning(), Grow: 1})
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("swmRefresh"), Label: "automation-conflict-refresh", Variant: ButtonPrimary, OnClick: func() {
				automationMu.Lock()
				as.conflict = false
				as.draftBaseline = as.draft()
				projectID := as.projectID
				automationMu.Unlock()
				s.loadAutomations(projectID)
			}})
		})
	}

	// 表单校验错误提示
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if formErr != "" {
		ui.Row().Key("automation-form-err-banner").
			Style(ui.Style{Width: style.Fill, Padding: style.Pad(
				Space2, Space3), Radius: RadiusSM, Background: ThemeDanger().Alpha(0.12), Gap: Space2, Align: style.Center}).
			Children(func() {
				ui.Icon(IconOctagonAlert()).
					Style(ui.Style{Width: style.Px(IconSM), Height: style.Px(IconSM), TextColor: ThemeDanger()})
				ui.Text(formErr).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeDanger()})
			})
	}

	// 滚动表单主体与运行记录
	ui.ScrollView().Key("automation-form-scroll").
		Style(ui.Style{Grow: 1, Width: style.Fill}).
		Children(func() {
			ui.Column().Key("automation-form-fields").
				Style(ui.Style{Width: style.Fill, Gap: Space4}).
				Children(func() {
					// 名称输入
					ui.Column().Key("form-name-group").
						Style(ui.Style{Width: style.Fill, Gap: Space1}).
						Children(func() {
							ui.Text(locale.T("swmAutoFieldName")).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeSecondaryText()})
							// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.name in a *ui.Signal and pass it
							ui.TextInput(&as.name).Key("automation-name-input").
								Label("automation-name-input").
								Style(ui.Style{Width: style.Fill}).AutoFocus()
						})

					// Prompt 多行输入
					ui.Column().Key("form-prompt-group").
						Style(ui.Style{Width: style.Fill, Gap: Space1}).
						Children(func() {
							ui.Text(locale.T("swmAutoFieldTask")).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeSecondaryText()})
							// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep as.prompt in a *ui.Signal and pass it
							ui.TextArea(&as.prompt).Key("automation-prompt-input").
								Label("automation-prompt-input").
								Style(ui.Style{Height: style.Px(automationPromptMinHeight), Width: style.Fill})
						})

					ui.Text(locale.T("swmAutoSectionSchedule")).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText()})
					renderAutomationScheduleFields(s, as)
					ui.Text(locale.T("swmAutoSectionExecution")).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText()})

					// 模型与权限：只在每次运行新建会话时生效，心跳模式沿用原会话设置
					heartbeat := as.runMode == "heartbeat"
					catalog := modelPickerCatalogFor(s)
					providers := catalog.Providers
					ui.Row().Key("form-run-settings-row").
						Style(ui.Style{Width: style.Fill, Wrap: true, Align: style.Center, Gap: Space5}).
						Children(func() {
							// 模型：复用公共模型选择组件，未选时显示「跟随默认」
							ui.Row().Key("form-model-row").
								Style(ui.Style{Gap: Space2, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("swmAutoFieldModel")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
									followsDefault := strings.TrimSpace(as.provider) == "" && strings.TrimSpace(as.model) == ""
									resolved := resolveModelPickerSelection(providers, ModelSelection{
										Provider: as.provider,
										Model:    as.model,
										Effort:   as.effort,
									}, s.invalidate)
									capsule := locale.T("swmAutoPermDefault")
									if !followsDefault {
										capsule = modelShortDisplayName(providers, resolved.Provider, resolved.Model)
									}
									// 胶囊只显示短名，悬停提示补上模型全名与强度；跟随默认时只保留用途说明
									tooltip := locale.T("swmAutoModelTooltip")
									if !followsDefault {
										tooltip = modelCapsuleFullNameTip(tooltip, providers, resolved)
									}
									renderModelPicker(catalog.apply(ModelPickerProps{
										Mode:           ModelPickerSimple,
										KeyPrefix:      "automation-model-",
										ScopeKey:       "automation-model-" + as.selectedID,
										Selection:      resolved,
										CapsuleLabel:   capsule,
										NoEffortSignal: followsDefault,
										Tooltip:        tooltip,
										TriggerLabel:   locale.T("swmAutoSelectModelA11y"),
										Disabled:       heartbeat,
										OnPickModel: func(_ ModelPickerSide, prov ProviderInfo, m ModelInfo) {
											automationMu.Lock()
											as.provider = prov.ID
											as.model = m.ID
											as.formErr = ""
											automationMu.Unlock()
											s.invalidate()
										},
										OnEffort: func(_ ModelPickerSide, effort string) {
											automationMu.Lock()
											as.effort = effort
											automationMu.Unlock()
											s.invalidate()
										},
										OnReset: func(ModelPickerSide) {
											automationMu.Lock()
											as.provider = ""
											as.model = ""
											as.effort = ""
											automationMu.Unlock()
											s.invalidate()
										},
										Invalidate: s.invalidate,
									}))
								})

							// 权限：空值表示跟随默认
							ui.Row().Key("form-runtime-mode-row").
								Style(ui.Style{Gap: Space2, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("swmAutoFieldPermission")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
									curLabel := automationRuntimeModeLabel(as.runtimeMode)
									labels := make([]string, 0, len(automationRuntimeModeOptions))
									for _, opt := range automationRuntimeModeOptions {
										labels = append(labels, locale.T(opt.LabelKey))
									}
									// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep curLabel in a *ui.Signal and pass it
									modeSel := ui.Select(&curLabel, labels).Key("automation-runtime-mode-select").
										Label(locale.T("swmAutoPermModeA11y")).
										Style(ui.Style{MinWidth: 150}).
										Disabled(heartbeat)
									// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
									if modeSel.Changed() {
										next := ""
										for _, opt := range automationRuntimeModeOptions {
											if locale.T(opt.LabelKey) == curLabel {
												next = opt.Value
												break
											}
										}
										automationMu.Lock()
										as.runtimeMode = next
										as.formErr = ""
										automationMu.Unlock()
										s.invalidate()
									}
								})
						})

					ui.Text(locale.T("swmAutoSectionLimits")).Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 500, TextColor: ThemePrimaryText()})
					ui.Column().Key("form-stop-when-group").Style(ui.Style{Width: style.Fill, Gap: Space1}).Children(func() {
						ui.Text(locale.T("swmAutoStopWhenField")).Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeSecondaryText()})
						// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.stopWhen in a *ui.Signal and pass it
						ui.TextInput(&as.stopWhen).Key("automation-stop-when-input").Label("automation-stop-when-input").Style(ui.Style{Width: style.Fill})
					})
					ui.Row().Key("form-limits-row").
						Style(ui.Style{Width: style.Fill, Wrap: true, Align: style.Center, Gap: Space5}).
						Children(func() {
							// 最多连续失败次数：1–10 步进器
							ui.Row().Key("form-max-failures-row").
								Style(ui.Style{Gap: Space2, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("swmAutoMaxConsecutiveFailures")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
									maxFailuresVal := 3.0
									if v, err := strconv.Atoi(strings.TrimSpace(as.maxFailuresInput)); err == nil {
										maxFailuresVal = float64(v)
									}
									if maxFailuresVal < 1 {
										maxFailuresVal = 1
									} else if maxFailuresVal > 10 {
										maxFailuresVal = 10
									}
									// TODO(mygo 1.0): ui.Stepper takes a signal in 1.0, not a pointer: keep maxFailuresVal in a *ui.Signal and pass it
									failuresStepper := ui.Stepper(&maxFailuresVal, 1, 10, 1).Key("automation-max-failures-stepper").
										Label(locale.T("swmAutoMaxConsecutiveFailuresA11y"))
									// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
									if failuresStepper.Changed() {
										next := strconv.Itoa(int(maxFailuresVal))
										automationMu.Lock()
										as.maxFailuresInput = next
										as.formErr = ""
										automationMu.Unlock()
										s.invalidate()
									}
									ui.Text(strconv.Itoa(int(maxFailuresVal))).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
								})

							// 最大运行次数
							ui.Row().Key("form-max-runs-row").
								Style(ui.Style{Gap: Space2, Align: style.Center}).
								Children(func() {
									ui.Text(locale.T("swmAutoMaxRunsField")).
										Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
									// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep as.maxRunsInput in a *ui.Signal and pass it
									ui.TextInput(&as.maxRunsInput).Key("automation-max-runs-input").
										Style(ui.Style{Width: 110}).
										Label("automation-max-runs-input")
								})
						})

					// 错过触发时补跑
					ui.Row().Key("form-catch-up-row").
						Style(ui.Style{Gap: Space2, Align: style.Center}).
						Children(func() {
							catchUpVal := as.catchUp
							// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep catchUpVal in a *ui.Signal and pass it
							ui.Switch(&catchUpVal).Key("automation-catch-up-check").
								Label("automation-catch-up-checkbox")
							if catchUpVal != as.catchUp {
								automationMu.Lock()
								as.catchUp = catchUpVal
								as.formErr = ""
								automationMu.Unlock()
								s.invalidate()
							}
							ui.Text(locale.T("swmAutoCatchUpOnce")).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						})
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if isNew {
						createEnable := locale.T("swmAutoCreateEnable")
						createPaused := locale.T("swmAutoCreatePaused")
						choice := createEnable
						if !as.enabled {
							choice = createPaused
						}
						ui.Row().Key("automation-create-mode-row").Style(ui.Style{Gap: Space2, Align: style.Center}).Children(func() {
							// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep choice in a *ui.Signal and pass it
							// TODO(mygo 1.0): Changed() is gone: the widget writes its signal; follow it with ui.Effect, ui.Watch or a binding
							if ui.Select(&choice, []string{createEnable, createPaused}).Key("automation-create-mode").Label(locale.T("swmAutoCreateStatusA11y")).Style(ui.Style{MinWidth: 140}).Changed() {
								as.enabled = choice != createPaused
							}
						})
					}

				})
		})
	ui.Row().Key("automation-editor-footer").Style(ui.Style{Width: style.Fill, Gap: Space2, Align: style.Center}).Children(func() {
		if !isNew {
			// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
			Button(ButtonOpts{Text: locale.T("swmAutoRunNow"), Disabled: saving || runningIDs[selectedID], OnClick: func() { s.requestAutomationRun(selectedID) }, Variant: ButtonSecondary})
		}
		ui.Box().Key("automation-editor-footer-spacer").Style(ui.Style{Grow: 1})
		// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
		Button(ButtonOpts{Text: locale.T("commonCancel"), Label: locale.T("swmAutoCancelEditA11y"), OnClick: func() {
			automationMu.Lock()
			if as.dirty() {
				as.confirmDiscard = true
			} else {
				as.closeEditor()
			}
			automationMu.Unlock()
			s.invalidate()
		}, Variant: ButtonSecondary})
		label := locale.T("commonSave")
		if isNew {
			label = locale.T("swmAutoCreateEnable")
			if !as.enabled {
				label = locale.T("swmAutoCreatePaused")
			}
		}
		// TODO(mygo 1.0): Button no longer takes a context: give the key to the element it makes with .Key
		Button(ButtonOpts{Text: label, Label: "automation-save", Disabled: saving || strings.TrimSpace(as.name) == "" || strings.TrimSpace(as.prompt) == "", OnClick: func() { s.saveAutomation() }, Variant: ButtonPrimary})
	})
}
