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
	automationMu.Lock()
	initName, initPrompt, initStopWhen, initMaxRuns := as.name, as.prompt, as.stopWhen, as.maxRunsInput
	initRuntimeMode, initMaxFailures, initCatchUp, initEnabled := as.runtimeMode, as.maxFailuresInput, as.catchUp, as.enabled
	automationMu.Unlock()

	nameSig := ui.NewSignal(initName)
	promptSig := ui.NewSignal(initPrompt)
	stopWhenSig := ui.NewSignal(initStopWhen)
	maxRunsSig := ui.NewSignal(initMaxRuns)
	modeSig := ui.NewSignal(automationRuntimeModeLabel(initRuntimeMode))

	maxFailuresVal := 3.0
	if v, err := strconv.Atoi(strings.TrimSpace(initMaxFailures)); err == nil {
		maxFailuresVal = float64(v)
	}
	if maxFailuresVal < 1 {
		maxFailuresVal = 1
	} else if maxFailuresVal > 10 {
		maxFailuresVal = 10
	}
	maxFailuresSig := ui.NewSignal(maxFailuresVal)
	catchUpSig := ui.NewSignal(initCatchUp)

	createEnable := locale.T("swmAutoCreateEnable")
	createPaused := locale.T("swmAutoCreatePaused")
	initChoice := createEnable
	if !initEnabled {
		initChoice = createPaused
	}
	choiceSig := ui.NewSignal(initChoice)
	enabledSig := ui.NewSignal(initEnabled)

	var nameEl, stopWhenEl, maxRunsEl *ui.TextInputElement
	var promptArea *ui.TextAreaElement
	_ = nameEl
	_ = stopWhenEl
	_ = maxRunsEl

	bindDraftText := func(sig *ui.Signal[string], field *string) {
		ready := false
		ui.Watch(sig.Get, func(v, _ string) {
			if !ready {
				ready = true
				return
			}
			automationMu.Lock()
			if *field != v {
				*field = v
			}
			automationMu.Unlock()
		})
	}
	bindDraftText(nameSig, &as.name)
	bindDraftText(promptSig, &as.prompt)
	bindDraftText(stopWhenSig, &as.stopWhen)
	bindDraftText(maxRunsSig, &as.maxRunsInput)

	modeReady := false
	ui.Watch(modeSig.Get, func(v, _ string) {
		if !modeReady {
			modeReady = true
			return
		}
		next := ""
		for _, opt := range automationRuntimeModeOptions {
			if locale.T(opt.LabelKey) == v {
				next = opt.Value
				break
			}
		}
		automationMu.Lock()
		changed := as.runtimeMode != next
		if changed {
			as.runtimeMode = next
			as.formErr = ""
		}
		automationMu.Unlock()
		if changed {
			s.invalidateKanban()
		}
	})
	maxFailuresReady := false
	ui.Watch(maxFailuresSig.Get, func(v, _ float64) {
		if !maxFailuresReady {
			maxFailuresReady = true
			return
		}
		next := strconv.Itoa(int(v))
		automationMu.Lock()
		changed := as.maxFailuresInput != next
		if changed {
			as.maxFailuresInput = next
			as.formErr = ""
		}
		automationMu.Unlock()
		if changed {
			s.invalidateKanban()
		}
	})
	catchUpReady := false
	ui.Watch(catchUpSig.Get, func(v, _ bool) {
		if !catchUpReady {
			catchUpReady = true
			return
		}
		automationMu.Lock()
		changed := as.catchUp != v
		if changed {
			as.catchUp = v
			as.formErr = ""
		}
		automationMu.Unlock()
		if changed {
			s.invalidateKanban()
		}
	})
	choiceReady := false
	ui.Watch(choiceSig.Get, func(v, _ string) {
		if !choiceReady {
			choiceReady = true
			return
		}
		en := v != createPaused
		automationMu.Lock()
		if as.enabled != en {
			as.enabled = en
		}
		automationMu.Unlock()
		if enabledSig.Peek() != en {
			enabledSig.Set(en)
		}
	})

	type editorDraftView struct {
		name, prompt, stopWhen, maxRuns, runtimeMode string
		catchUp, enabled                             bool
		nameFocused, promptFocused                   bool
		stopWhenFocused, maxRunsFocused              bool
	}
	ui.Watch(func() editorDraftView {
		kanbanStateSignal(s).Get()
		nf := nameEl != nil && nameEl.Focused()
		pf := promptArea != nil && promptArea.Focused()
		sf := stopWhenEl != nil && stopWhenEl.Focused()
		mf := maxRunsEl != nil && maxRunsEl.Focused()
		automationMu.Lock()
		v := editorDraftView{
			name:            as.name,
			prompt:          as.prompt,
			stopWhen:        as.stopWhen,
			maxRuns:         as.maxRunsInput,
			runtimeMode:     as.runtimeMode,
			catchUp:         as.catchUp,
			enabled:         as.enabled,
			nameFocused:     nf,
			promptFocused:   pf,
			stopWhenFocused: sf,
			maxRunsFocused:  mf,
		}
		automationMu.Unlock()
		return v
	}, func(v, _ editorDraftView) {
		if !v.nameFocused && nameSig.Peek() != v.name {
			nameSig.Set(v.name)
		}
		if !v.promptFocused && promptSig.Peek() != v.prompt {
			promptSig.Set(v.prompt)
		}
		if !v.stopWhenFocused && stopWhenSig.Peek() != v.stopWhen {
			stopWhenSig.Set(v.stopWhen)
		}
		if !v.maxRunsFocused && maxRunsSig.Peek() != v.maxRuns {
			maxRunsSig.Set(v.maxRuns)
		}
		if want := automationRuntimeModeLabel(v.runtimeMode); modeSig.Peek() != want {
			modeSig.Set(want)
		}
		if catchUpSig.Peek() != v.catchUp {
			catchUpSig.Set(v.catchUp)
		}
		wantChoice := createEnable
		if !v.enabled {
			wantChoice = createPaused
		}
		if choiceSig.Peek() != wantChoice {
			choiceSig.Set(wantChoice)
		}
		if enabledSig.Peek() != v.enabled {
			enabledSig.Set(v.enabled)
		}
	})

	ui.Shortcut(ui.Cmd, ui.KeyS, func() {
		automationMu.Lock()
		curSaving := as.saving
		automationMu.Unlock()
		if !curSaving {
			s.saveAutomation()
		}
	})

	isSaving := func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		sv := as.saving
		automationMu.Unlock()
		return sv
	}

	// 标题与操作栏
	ui.Row().Key("automation-detail-header").
		Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center)).
		Children(func() {
			ui.Dynamic(func() {
				title := nameSig.Get()
				if isNew {
					title = locale.T("swmAutoNew")
				}
				ui.Text(title).
					Style(style.FontSize(uiFontBind(TypePageTitle)), style.FontWeight(600), style.TextColor(style.Palette.Text), style.Grow(1))
			})
		})
	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		cr := as.confirmRun
		automationMu.Unlock()
		return cr
	}, func() {
		ui.Row().Key("automation-confirm-run").Style(style.Gap(Space2), style.Wrap(true)).Children(func() {
			Button(ButtonOpts{Text: locale.T("swmAutoSaveAndRun"), Label: "automation-save-run", Disabled: isSaving, OnClick: func() { as.confirmRun = false; as.runAfterSave = true; s.saveAutomation() }, Variant: ButtonPrimary})
			Button(ButtonOpts{Text: locale.T("swmAutoRunSavedConfig"), Label: "automation-saved-run", Disabled: isSaving, OnClick: func() {
				as.confirmRun = false
				as.editorOpen = false
				as.stopSchedulePreview()
				s.runAutomationNow(selectedID)
			}, Variant: ButtonSecondary})
			Button(ButtonOpts{Text: locale.T("commonCancel"), Label: "automation-cancel-run", OnClick: func() { as.confirmRun = false; s.invalidateKanban() }, Variant: ButtonGhost})
		})
	})
	ui.Show(func() bool {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		cf := as.conflict
		automationMu.Unlock()
		return cf
	}, func() {
		ui.Row().Key("automation-conflict-banner").Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
			ui.Text(locale.T("swmAutoConflictModified")).Style(style.TextColor(style.Palette.Warning), style.Grow(1))
			Button(ButtonOpts{Text: locale.T("swmRefresh"), Label: "automation-conflict-refresh", Variant: ButtonPrimary, OnClick: func() {
				automationMu.Lock()
				as.conflict = false
				as.draftBaseline = as.draft()
				projectID := as.projectID
				automationMu.Unlock()
				s.loadAutomations(projectID)
			}})
		})
	})

	// 表单校验错误提示
	ui.Dynamic(func() {
		kanbanStateSignal(s).Get()
		automationMu.Lock()
		curErr := as.formErr
		automationMu.Unlock()
		if curErr == "" {
			curErr = formErr
		}
		if curErr != "" {
			ui.Row().Key("automation-form-err-banner").
				Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Radius(RadiusSM), style.Background(style.Palette.Danger.Alpha(0.12)), style.Gap(Space2), style.Align(style.Center)).
				Children(func() {
					ui.Icon(IconOctagonAlert()).
						Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(style.Palette.Danger))
					ui.Text(curErr).
						Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Danger))
				})
		}
	})

	// 滚动表单主体与运行记录
	ui.ScrollView().Key("automation-form-scroll").
		Style(style.Grow(1), style.Width(style.Fill)).
		Children(func() {
			ui.Column().Key("automation-form-fields").
				Style(style.Width(style.Fill), style.Gap(Space4)).
				Children(func() {
					// 名称输入
					ui.Column().Key("form-name-group").
						Style(style.Width(style.Fill), style.Gap(Space1)).
						Children(func() {
							ui.Text(locale.T("swmAutoFieldName")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
							nameEl = ui.TextInput(nameSig)
							nameEl.Key("automation-name-input").
								Label("automation-name-input").
								Style(style.Width(style.Fill)).AutoFocus()
						})

					// Prompt 多行输入
					ui.Column().Key("form-prompt-group").
						Style(style.Width(style.Fill), style.Gap(Space1)).
						Children(func() {
							ui.Text(locale.T("swmAutoFieldTask")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
							promptArea = ui.TextArea(promptSig)
							promptArea.Key("automation-prompt-input").
								Label("automation-prompt-input").
								Style(style.Height(automationPromptMinHeight), style.Width(style.Fill))
						})

					ui.Text(locale.T("swmAutoSectionSchedule")).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))
					renderAutomationScheduleFields(s, as)
					ui.Text(locale.T("swmAutoSectionExecution")).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))

					// 模型与权限：只在每次运行新建会话时生效，心跳模式沿用原会话设置
					catalog := modelPickerCatalogFor(s)
					providers := catalog.Providers
					isHeartbeat := func() bool {
						kanbanStateSignal(s).Get()
						automationMu.Lock()
						hb := as.runMode == "heartbeat"
						automationMu.Unlock()
						return hb
					}
					ui.Row().Key("form-run-settings-row").
						Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(Space5)).
						Children(func() {
							// 模型：复用公共模型选择组件，未选时显示「跟随默认」
							ui.Row().Key("form-model-row").
								Style(style.Gap(Space2), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("swmAutoFieldModel")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
									ui.Dynamic(func() {
										kanbanStateSignal(s).Get()
										automationMu.Lock()
										provID, modelID, effortVal, selID, rm := as.provider, as.model, as.effort, as.selectedID, as.runMode
										automationMu.Unlock()
										heartbeat := rm == "heartbeat"
										followsDefault := strings.TrimSpace(provID) == "" && strings.TrimSpace(modelID) == ""
										resolved := resolveModelPickerSelection(providers, ModelSelection{
											Provider: provID,
											Model:    modelID,
											Effort:   effortVal,
										}, s.invalidateKanban)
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
											ScopeKey:       "automation-model-" + selID,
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
												s.invalidateKanban()
											},
											OnEffort: func(_ ModelPickerSide, effort string) {
												automationMu.Lock()
												as.effort = effort
												automationMu.Unlock()
												s.invalidateKanban()
											},
											OnReset: func(ModelPickerSide) {
												automationMu.Lock()
												as.provider = ""
												as.model = ""
												as.effort = ""
												automationMu.Unlock()
												s.invalidateKanban()
											},
											Invalidate: s.invalidateKanban,
										}))
									})
								})

							// 权限：空值表示跟随默认
							ui.Row().Key("form-runtime-mode-row").
								Style(style.Gap(Space2), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("swmAutoFieldPermission")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
									labels := make([]string, 0, len(automationRuntimeModeOptions))
									for _, opt := range automationRuntimeModeOptions {
										labels = append(labels, locale.T(opt.LabelKey))
									}
									ui.Select(modeSig, labels).Key("automation-runtime-mode-select").
										Label(locale.T("swmAutoPermModeA11y")).
										Style(style.MinWidth(150)).
										Disabled(isHeartbeat)
								})
						})

					ui.Text(locale.T("swmAutoSectionLimits")).Style(style.FontSize(uiFontBind(TypeBody)), style.FontWeight(500), style.TextColor(style.Palette.Text))
					ui.Column().Key("form-stop-when-group").Style(style.Width(style.Fill), style.Gap(Space1)).Children(func() {
						ui.Text(locale.T("swmAutoStopWhenField")).Style(style.FontSize(uiFontBind(TypeFootnote)), style.FontWeight(500), style.TextColor(style.Palette.TextMuted))
						stopWhenEl = ui.TextInput(stopWhenSig)
						stopWhenEl.Key("automation-stop-when-input").Label("automation-stop-when-input").Style(style.Width(style.Fill))
					})
					ui.Row().Key("form-limits-row").
						Style(style.Width(style.Fill), style.Wrap(true), style.Align(style.Center), style.Gap(Space5)).
						Children(func() {
							// 最多连续失败次数：1–10 步进器
							ui.Row().Key("form-max-failures-row").
								Style(style.Gap(Space2), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("swmAutoMaxConsecutiveFailures")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
									ui.Stepper(maxFailuresSig, 1, 10, 1).Key("automation-max-failures-stepper").
										Label(locale.T("swmAutoMaxConsecutiveFailuresA11y"))
									ui.Dynamic(func() {
										ui.Text(strconv.Itoa(int(maxFailuresSig.Get()))).
											Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.Text))
									})
								})

							// 最大运行次数
							ui.Row().Key("form-max-runs-row").
								Style(style.Gap(Space2), style.Align(style.Center)).
								Children(func() {
									ui.Text(locale.T("swmAutoMaxRunsField")).
										Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
									maxRunsEl = ui.TextInput(maxRunsSig)
									maxRunsEl.Key("automation-max-runs-input").
										Style(style.Width(110)).
										Label("automation-max-runs-input")
								})
						})

					// 错过触发时补跑
					ui.Row().Key("form-catch-up-row").
						Style(style.Gap(Space2), style.Align(style.Center)).
						Children(func() {
							ui.Switch(catchUpSig, locale.T("swmAutoCatchUpOnce")).Key("automation-catch-up-check")
							ui.Text(locale.T("swmAutoCatchUpOnce")).
								Style(style.FontSize(uiFontBind(TypeFootnote)), style.TextColor(style.Palette.TextMuted))
						})
					if isNew {
						ui.Row().Key("automation-create-mode-row").Style(style.Gap(Space2), style.Align(style.Center)).Children(func() {
							ui.Select(choiceSig, []string{createEnable, createPaused}).Key("automation-create-mode").Label(locale.T("swmAutoCreateStatusA11y")).Style(style.MinWidth(140))
						})
					}

				})
		})
	ui.Row().Key("automation-editor-footer").Style(style.Width(style.Fill), style.Gap(Space2), style.Align(style.Center)).Children(func() {
		if !isNew {
			Button(ButtonOpts{
				Text: locale.T("swmAutoRunNow"),
				Disabled: func() bool {
					kanbanStateSignal(s).Get()
					automationMu.Lock()
					sv := as.saving
					run := as.runningIDs[selectedID]
					automationMu.Unlock()
					return sv || saving || run || runningIDs[selectedID]
				},
				OnClick: func() { s.requestAutomationRun(selectedID) },
				Variant: ButtonSecondary,
			})
		}
		ui.Box().Key("automation-editor-footer-spacer").Style(style.Grow(1))
		Button(ButtonOpts{Text: locale.T("commonCancel"), Label: locale.T("swmAutoCancelEditA11y"), OnClick: func() {
			automationMu.Lock()
			if as.dirty() {
				as.confirmDiscard = true
			} else {
				as.closeEditor()
			}
			automationMu.Unlock()
			s.invalidateKanban()
		}, Variant: ButtonSecondary})
		saveDisabled := func() bool {
			return isSaving() || saving || strings.TrimSpace(nameSig.Get()) == "" || strings.TrimSpace(promptSig.Get()) == ""
		}
		if isNew {
			ui.Dynamic(func() {
				label := createEnable
				if !enabledSig.Get() {
					label = createPaused
				}
				Button(ButtonOpts{Text: label, Label: "automation-save", Disabled: saveDisabled, OnClick: func() { s.saveAutomation() }, Variant: ButtonPrimary}).Key("automation-save")
			})
		} else {
			Button(ButtonOpts{Text: locale.T("commonSave"), Label: "automation-save", Disabled: saveDisabled, OnClick: func() { s.saveAutomation() }, Variant: ButtonPrimary}).Key("automation-save")
		}
	})
}
