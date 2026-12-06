package mcodeui

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/reviewcheck"
)

var iconArrowRight = parseLucideSVG(`<path d="M5 12h14"/><path d="m12 5 7 7-7 7"/>`)

const swarmPairResetIconSize float32 = 12

// swarmPairsUIState 维护模型配对弹层与编辑草稿的临时状态。
type swarmPairsUIState struct {
	openPopoverKey string // "" 表示关闭，"add" 表示新增配对，"edit-<id>" 表示编辑指定配对
	isNew          bool
	draft          config.SwarmPair
	presetOpen     bool
}

// getSwarmUIState 返回编排页的弹层状态：第一次访问时在 st.mu 锁内创建，
// 页面关闭后由 SettingsState.Close 清空。
func getSwarmUIState(st *SettingsState) *swarmPairsUIState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.swarmPage == nil {
		st.swarmPage = &swarmPairsUIState{}
	}
	return st.swarmPage
}

// cloneSwarmPair 深拷贝草稿配对：BeeTiers 是 map、两个 Effort 是指针，
// 浅拷贝会让编辑器的改动直接写进运行态配置，点「取消」也已经在 cfg 里改了档位映射（S-094）。
func cloneSwarmPair(p config.SwarmPair) config.SwarmPair {
	copyPtr := func(s *string) *string {
		if s == nil {
			return nil
		}
		v := *s
		return &v
	}
	p.LeadEffort = copyPtr(p.LeadEffort)
	p.WorkerEffort = copyPtr(p.WorkerEffort)
	if p.BeeTiers != nil {
		tiers := make(map[string]config.SwarmTierOverride, len(p.BeeTiers))
		for id, ov := range p.BeeTiers {
			if ov.FastMode != nil {
				f := *ov.FastMode
				ov.FastMode = &f
			}
			tiers[id] = ov
		}
		p.BeeTiers = tiers
	}
	return p
}

func cloneSwarmPairsSlice(pairs []config.SwarmPair) []config.SwarmPair {
	if pairs == nil {
		return nil
	}
	cloned := make([]config.SwarmPair, len(pairs))
	for i, p := range pairs {
		cloned[i] = cloneSwarmPair(p)
	}
	return cloned
}

// saveSwarmPair 保存草稿配对。新建时保存调用 AddPair，编辑时保存调用 UpdatePair，然后持久化；
// 保存失败时回滚 st.cfg.Orchestration.Pairs 并返回 false。
func saveSwarmPair(st *SettingsState, draft config.SwarmPair, isNew bool) (config.SwarmPair, bool) {
	if st == nil {
		return draft, false
	}
	var res config.SwarmPair
	st.mu.Lock()
	st.cfgMu.Lock()
	oldPairs := cloneSwarmPairsSlice(st.cfg.Orchestration.Pairs)
	if isNew {
		res = st.cfg.Orchestration.AddPair(draft)
	} else {
		if st.cfg.Orchestration.UpdatePair(draft) {
			res = draft
		} else {
			res = st.cfg.Orchestration.AddPair(draft)
		}
	}
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !st.save() {
		st.mu.Lock()
		st.cfgMu.Lock()
		st.cfg.Orchestration.Pairs = oldPairs
		st.cfgMu.Unlock()
		st.mu.Unlock()
		st.publish(settingsDomainSwarm, settingsDomainCfg)
		return draft, false
	}
	st.publish(settingsDomainSwarm, settingsDomainCfg)
	return res, true
}

// swarmPairSave 保存草稿配对。新建时保存调用 AddPair，编辑时保存调用 UpdatePair，然后 st.save() 并返回配对项。
func swarmPairSave(st *SettingsState, draft config.SwarmPair, isNew bool) config.SwarmPair {
	res, _ := saveSwarmPair(st, draft, isNew)
	return res
}

// swarmPairDelete 按 ID 删除配对项并持久化保存；保存失败时回滚并返回 false。
func swarmPairDelete(st *SettingsState, id string) bool {
	if st == nil {
		return false
	}
	st.mu.Lock()
	st.cfgMu.Lock()
	oldPairs := cloneSwarmPairsSlice(st.cfg.Orchestration.Pairs)
	ok := st.cfg.Orchestration.RemovePair(id)
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !ok {
		return false
	}
	if !st.save() {
		st.mu.Lock()
		st.cfgMu.Lock()
		st.cfg.Orchestration.Pairs = oldPairs
		st.cfgMu.Unlock()
		st.mu.Unlock()
		st.publish(settingsDomainSwarm, settingsDomainCfg)
		return false
	}
	st.publish(settingsDomainSwarm, settingsDomainCfg)
	return true
}

// swarmPairTitle 计算配对标题。未指定自定义名称时显示“主导模型短名 + 执行模型短名”；
// Name 是旧版自动生成的名字（全名标题或全名快速保存名）时也按未命名处理，直接显示短名。
func swarmPairTitle(p config.SwarmPair, providers []ProviderInfo) string {
	if p.Name != "" && !swarmPairIsAutoName(p, providers) {
		return p.Name
	}
	leadModel := swarmPairModelShortLabel(providers, p.LeadProvider, p.LeadModel, locale.T("setPageSwarmAnyModel"))
	workerModel := swarmPairModelShortLabel(providers, swarmWorkerProvider(p), p.WorkerModel, locale.T("setPageSwarmFollowLead"))
	return leadModel + " + " + workerModel
}

// swarmPairFullTitle 按旧版规则用模型全名拼出配对标题，用于识别历史保存的自动名称。
func swarmPairFullTitle(p config.SwarmPair, providers []ProviderInfo) string {
	lead := swarmPairModelLabel(providers, p.LeadProvider, p.LeadModel, locale.T("setPageSwarmAnyModel"))
	worker := swarmPairModelLabel(providers, swarmWorkerProvider(p), p.WorkerModel, locale.T("setPageSwarmFollowLead"))
	return lead + " + " + worker
}

// swarmPairIsAutoName 判断配对名是否为自动生成：旧版全名标题，或旧版桌面快速保存用全名拼出的默认名。
// 两种情况都按未命名处理，标题显示短名；自定义名一律保留。
func swarmPairIsAutoName(p config.SwarmPair, providers []ProviderInfo) bool {
	if p.Name == "" {
		return false
	}
	if p.Name == swarmPairFullTitle(p, providers) {
		return true
	}
	zhFull := swarmPairModelLabel(providers, p.LeadProvider, p.LeadModel, locale.In("zh-Hans").T("setPageSwarmAnyModel")) +
		" + " +
		swarmPairModelLabel(providers, swarmWorkerProvider(p), p.WorkerModel, locale.In("zh-Hans").T("setPageSwarmFollowLead"))
	if p.Name == zhFull {
		return true
	}
	return p.Name == swarmPairLegacyQuickSaveName(p, providers)
}

// swarmPairLegacyQuickSaveName 按旧版快速保存的规则用模型全名拼出默认名，用于识别历史自动名。
// 执行侧 WorkerModel 为空表示跟随主导，这一侧不参与拼接。
func swarmPairLegacyQuickSaveName(p config.SwarmPair, providers []ProviderInfo) string {
	leadName := strings.TrimSpace(modelPickerDisplayName(providers, p.LeadProvider, p.LeadModel))
	workerName := ""
	if p.WorkerModel != "" {
		workerName = strings.TrimSpace(modelPickerDisplayName(providers, strings.TrimSpace(swarmWorkerProvider(p)), p.WorkerModel))
	}
	switch {
	case leadName == "" && workerName == "":
		return "模型配对"
	case workerName == "":
		return leadName
	case leadName == "":
		return workerName
	}
	return leadName + " + " + workerName
}

// swarmPairSummary 生成配对项的摘要文本（显示推理强度及快速模式标签）。
func swarmPairSummary(p config.SwarmPair) string {
	var parts []string
	var leadDesc string
	if p.LeadEffort != nil && *p.LeadEffort != "" {
		leadDesc = effortLabel(*p.LeadEffort)
	}
	if p.LeadFastMode {
		if leadDesc != "" {
			leadDesc += " · " + locale.T("setPageSwarmFast")
		} else {
			leadDesc = locale.T("setPageSwarmFast")
		}
	}
	if leadDesc != "" {
		parts = append(parts, locale.T("setPageSwarmLeadSummary", "desc", leadDesc))
	}

	var workerDesc string
	if p.WorkerEffort != nil && *p.WorkerEffort != "" {
		workerDesc = effortLabel(*p.WorkerEffort)
	}
	if p.WorkerFastMode {
		if workerDesc != "" {
			workerDesc += " · " + locale.T("setPageSwarmFast")
		} else {
			workerDesc = locale.T("setPageSwarmFast")
		}
	}
	if workerDesc != "" {
		parts = append(parts, locale.T("setPageSwarmBeeSummary", "desc", workerDesc))
	}

	if len(parts) == 0 {
		return locale.T("setPageSwarmDefaultEffort")
	}
	return strings.Join(parts, " · ")
}

// findSwarmModelInfo 查找指定提供方与模型的 ModelInfo，未指定模型时聚合该提供方的推理档位。
func findSwarmModelInfo(providers []ProviderInfo, providerID, modelID string) ModelInfo {
	var targetProv *ProviderInfo
	for i := range providers {
		if providers[i].ID == providerID {
			targetProv = &providers[i]
			break
		}
	}
	if targetProv == nil {
		return ModelInfo{}
	}
	if modelID != "" {
		if m, ok := findModelInfo(targetProv.Models, modelID); ok {
			return m
		}
	}
	effortsMap := make(map[string]bool)
	var efforts []string
	var defEffort string
	supportsFast := false
	for _, m := range targetProv.Models {
		if defEffort == "" && m.DefaultEffort != "" {
			defEffort = m.DefaultEffort
		}
		if m.SupportsFast {
			supportsFast = true
		}
		for _, eff := range m.Efforts {
			if !effortsMap[eff] {
				effortsMap[eff] = true
				efforts = append(efforts, eff)
			}
		}
	}
	return ModelInfo{
		ID:            modelID,
		Name:          modelID,
		Efforts:       efforts,
		DefaultEffort: defEffort,
		SupportsFast:  supportsFast,
	}
}

const swarmPairEditorWidth float32 = 380

func renderSwarmPairGroupCard(key string, children func()) {
	ui.Column().Key(key).
		Style(style.Width(style.Fill), style.Background(ThemeOverlay(OverlayFaint)), style.BorderWidth(Hairline), style.BorderColor(ThemeDivider()), style.Radius(RadiusMD)).
		Children(children)
}

func renderSwarmPairGroupDivider(key string) {
	ui.Box().Key(key).
		Style(style.Width(style.Fill), style.Padding(Space0, Space3, Space0, Space3)).
		Children(func() {
			ui.Box().Key(key+"-line").
				Style(style.Height(Hairline), style.Width(style.Fill), style.Background(ThemeDivider()))
		})
}

func renderSwarmPairResetSlot(key, label string, visible bool, onClick func()) {
	if !visible {
		ui.Box().Key(key+"-spacer").Style(style.Width(ControlSM), style.Height(ControlSM), style.NoShrink(true))
		return
	}
	hovered := ui.NewSignal(false)
	pressed := ui.NewSignal(false)
	b := ui.ButtonBase().Key(key).
		Style(style.Dynamic(func() style.Attr {
			return style.Of(
				style.Width(ControlSM),
				style.Height(ControlSM),
				style.Radius(RadiusSM),
				style.Align(style.Center),
				style.Justify(style.Center),
				style.NoShrink(true),
				style.Cursor(style.CursorPointer),
				style.Background(style.Transparent),
				style.Hover(style.Background(ThemeOverlayHover())),
				style.Pressed(style.Background(ThemeOverlayPressed()), style.Scale(buttonPressScale)), motionPressScale(false),
			)
		})).
		Label(label).
		Tooltip(label).
		OnHover(hovered.Set).
		OnPress(pressed.Set)

	focusRing(b)
	if onClick != nil {
		b.OnClick(onClick)
	}
	b.Children(func() {
		ui.Icon(iconRotateCcw).
			Style(style.Dynamic(func() style.Attr {
				iconColor := ThemeSecondaryText()
				if hovered.Get() || pressed.Get() {
					iconColor = ThemePrimaryText()
				}
				return style.Of(style.Width(swarmPairResetIconSize), style.Height(swarmPairResetIconSize), style.TextColor(iconColor))
			}))
	})
}

// renderSwarmPairEditorPopover 渲染添加与编辑模型配对的 Popover 弹层。
func renderSwarmPairEditorPopover(st *SettingsState, uiSt *swarmPairsUIState, popKey string, providers []ProviderInfo) {
	providers = append([]ProviderInfo(nil), providers...)
	for _, id := range []string{uiSt.draft.LeadProvider, uiSt.draft.WorkerProvider} {
		if id != "" {
			if _, found := findProviderInfo(providers, id); !found {
				providers = append(providers, ProviderInfo{ID: id, Name: id})
			}
		}
	}
	nameSig := ui.NewSignal(uiSt.draft.Name)
	ui.Watch(st.domainSignal(settingsDomainSwarm).Get, func(_, _ uint64) {
		if nameSig.Peek() != uiSt.draft.Name {
			nameSig.Set(uiSt.draft.Name)
		}
	})
	ui.ScrollView().Key("swarm-editor-scroll-"+popKey).Style(style.Width(swarmPairEditorWidth), style.MaxHeight(settingsEditorPopoverMaxHeight)).Children(func() {
		popoverCardStyle(ui.Column().Key("swarm-editor-card-"+popKey).
			Style(style.Width(swarmPairEditorWidth), style.Padding(Space5, Space5), style.Gap(Space4))).
			Children(func() {
				formTitle := locale.T("setPageSwarmEditPair")
				if uiSt.isNew {
					formTitle = locale.T("setPageSwarmAddPair")
				}
				ui.Text(formTitle).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeProse)), style.FontWeight(600), style.TextColor(ThemePrimaryText()))
					}))

				// 1. 配对名称输入框
				ui.Column().Key("field-name-"+popKey).
					Style(style.Width(style.Fill), style.Gap(Space1)).
					Children(func() {
						ui.Text(locale.T("setPageSwarmPairName")).
							Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeSecondaryText()))
							}))
						TextField(TextFieldProps{
							Key:         "swarm-pair-name-" + popKey + "-input",
							Value:       nameSig,
							Label:       locale.T("setPageSwarmEditPairName"),
							Placeholder: locale.T("setPageSwarmPairNamePlaceholder"),
							FillWidth:   true,
							OnChange:    func(text string) { uiSt.draft.Name = text },
						})
					})

				ui.Dynamic(func() {
					st.domainSignal(settingsDomainSwarm).Get()
					st.domainSignal(settingsDomainCfg).Get()
					st.domainSignal(settingsDomainProviders).Get()
					// 2. 主代理模型 / 子代理模型分组卡片
					renderSwarmPairGroupCard("group-pair-models-"+popKey, func() {
						ui.Row().Key("sec-lead-"+popKey).
							Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Align(style.Center), style.Justify(style.SpaceBetween)).
							Children(func() {
								ui.Text(locale.T("setPageSwarmLeadModel")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText())).
									Tooltip(settingHint("swarm-pair-lead-model"))

								leadEffort := ""
								if uiSt.draft.LeadEffort != nil {
									leadEffort = *uiSt.draft.LeadEffort
								}
								leadSel := ModelSelection{
									Provider: uiSt.draft.LeadProvider,
									Model:    uiSt.draft.LeadModel,
									Effort:   leadEffort,
									Fast:     uiSt.draft.LeadFastMode,
								}
								ui.Row().Key("wrap-lead-capsule-"+popKey).
									Style(style.Align(style.Center), style.Gap(Space1)).
									Children(func() {
										renderSwarmModelCapsuleEx(st, "swarm-pair-lead-capsule", "swarm-draft-lead-"+popKey, leadSel, locale.T("setPageSwarmSelectModel"), locale.T("setPageSwarmSelectLeadModel"), func(next ModelSelection) {
											uiSt.draft.LeadProvider = next.Provider
											uiSt.draft.LeadModel = next.Model
											if next.Effort != "" {
												v := next.Effort
												uiSt.draft.LeadEffort = &v
											} else {
												uiSt.draft.LeadEffort = nil
											}
											uiSt.draft.LeadFastMode = next.Fast
											st.publish(settingsDomainSwarm)
										})
										renderSwarmPairResetSlot("btn-reset-lead-"+popKey, "", false, nil)
									})
							})

						renderSwarmPairGroupDivider("div-pair-models-" + popKey)

						ui.Row().Key("sec-worker-"+popKey).
							Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Align(style.Center), style.Justify(style.SpaceBetween)).
							Children(func() {
								ui.Text(locale.T("setPageSwarmBeeModel")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemePrimaryText())).
									Tooltip(settingHint("swarm-pair-bee-model"))

								workerEffort := ""
								if uiSt.draft.WorkerEffort != nil {
									workerEffort = *uiSt.draft.WorkerEffort
								}
								workerSel := ModelSelection{
									Provider: uiSt.draft.WorkerProvider,
									Model:    uiSt.draft.WorkerModel,
									Effort:   workerEffort,
									Fast:     uiSt.draft.WorkerFastMode,
								}
								ui.Row().Key("wrap-worker-capsule-"+popKey).
									Style(style.Align(style.Center), style.Gap(Space1)).
									Children(func() {
										renderSwarmModelCapsuleEx(st, "swarm-pair-worker-capsule", "swarm-draft-worker-"+popKey, workerSel, locale.T("setPageSwarmSameAsLead"), locale.T("setPageSwarmSelectBeeModel"), func(next ModelSelection) {
											uiSt.draft.WorkerProvider = next.Provider
											uiSt.draft.WorkerModel = next.Model
											if next.Effort != "" {
												v := next.Effort
												uiSt.draft.WorkerEffort = &v
											} else {
												uiSt.draft.WorkerEffort = nil
											}
											uiSt.draft.WorkerFastMode = next.Fast
											st.publish(settingsDomainSwarm)
										})
										renderSwarmPairResetSlot("btn-clear-worker-"+popKey, locale.T("setPageSwarmResetSameAsLead"), !swarmEmptySelection(workerSel), func() {
											uiSt.draft.WorkerProvider = ""
											uiSt.draft.WorkerModel = ""
											uiSt.draft.WorkerEffort = nil
											uiSt.draft.WorkerFastMode = false
											st.publish(settingsDomainSwarm)
										})
									})
							})
					})

					// 3. 档位映射区
					if len(st.cfg.Orchestration.Tiers) > 0 {
						ui.Column().Key("sec-tier-mappings-"+popKey).
							Style(style.Width(style.Fill), style.Gap(Space2)).
							Children(func() {
								ui.Text(locale.T("setPageSwarmTierMappings")).
									Style(style.FontSize(uiFont(TypeFootnote)), style.FontWeight(500), style.TextColor(ThemeSecondaryText()))

								renderSwarmPairGroupCard("group-tier-mappings-"+popKey, func() {
									for i, t := range st.cfg.Orchestration.Tiers {
										if i > 0 {
											renderSwarmPairGroupDivider(fmt.Sprintf("div-tier-map-%d-%s", i, popKey))
										}
										tier := t
										var override config.SwarmTierOverride
										var hasOverride bool
										if uiSt.draft.BeeTiers != nil {
											override, hasOverride = uiSt.draft.BeeTiers[tier.ID]
										}

										fastVal := false
										if override.FastMode != nil {
											fastVal = *override.FastMode
										}
										tierSel := ModelSelection{
											Provider: override.Provider,
											Model:    override.Model,
											Effort:   override.Effort,
											Fast:     fastVal,
										}
										emptyLabel := locale.T("setPageSwarmFollowBee")
										if strings.TrimSpace(tier.Model) != "" {
											emptyLabel = locale.T("setPageSwarmInheritModel", "model", swarmModelCapsuleText(providers, tier.Provider, tier.Model, tier.Effort, tier.FastMode))
										}
										tierName := tier.Name
										if tierName == "" {
											tierName = tier.ID
										}

										ui.Row().Key("tier-map-row-"+tier.ID+"-"+popKey).
											Style(style.Width(style.Fill), style.Padding(Space2, Space3), style.Align(style.Center), style.Justify(style.SpaceBetween)).
											Children(func() {
												renderSwarmTierChip("tier-map-chip-"+tier.ID+"-"+popKey, tier.Name, tier.ID, tier.ReadOnly)

												ui.Row().Key("tier-map-right-"+tier.ID+"-"+popKey).
													Label("tier-map-capsule-"+tier.ID).
													Style(style.Align(style.Center), style.Gap(Space1)).
													Children(func() {
														renderSwarmModelCapsuleEx(st, "swarm-pair-tier-capsule-"+tier.ID, "tier-map-"+tier.ID+"-"+popKey, tierSel, emptyLabel, locale.T("setPageSwarmSelectTierNamedModel", "tier", tierName), func(next ModelSelection) {
															f := next.Fast
															if uiSt.draft.BeeTiers == nil {
																uiSt.draft.BeeTiers = make(map[string]config.SwarmTierOverride)
															}
															uiSt.draft.BeeTiers[tier.ID] = config.SwarmTierOverride{
																Provider: next.Provider,
																Model:    next.Model,
																Effort:   next.Effort,
																FastMode: &f,
															}
															st.publish(settingsDomainSwarm)
														})

														renderSwarmPairResetSlot("btn-reset-tier-map-"+tier.ID+"-"+popKey, locale.T("setPageSwarmRestoreInherit"), hasOverride, func() {
															delete(uiSt.draft.BeeTiers, tier.ID)
															if len(uiSt.draft.BeeTiers) == 0 {
																uiSt.draft.BeeTiers = nil
															}
															st.publish(settingsDomainSwarm)
														})
													})
											})
									}
								})
							})
					}
				})

				// 4. 底部按钮（取消、保存）
				ui.Row().Key("actions-"+popKey).
					Style(style.Width(style.Fill), style.Justify(style.End), style.Gap(Space2)).
					Children(func() {
						cancelText := locale.T("commonCancel")
						Button(ButtonOpts{
							Key:     "btn-cancel-" + popKey,
							Text:    cancelText,
							Label:   cancelText,
							Variant: ButtonSecondary,
							Size:    ControlMD,
							OnClick: func() {
								uiSt.openPopoverKey = ""
								st.publish(settingsDomainSwarm)
							},
						})
						saveText := locale.T("commonSave")
						Button(ButtonOpts{
							Key:     "btn-save-" + popKey,
							Text:    saveText,
							Label:   saveText,
							Variant: ButtonPrimary,
							Size:    ControlMD,
							OnClick: func() {
								uiSt.draft.Name = nameSig.Peek()
								if _, ok := saveSwarmPair(st, uiSt.draft, uiSt.isNew); ok {
									uiSt.openPopoverKey = ""
								}
								st.publish(settingsDomainSwarm)
							},
						})
					})
			})
	})
}

func resetSwarmPairCapabilities(pair *config.SwarmPair, lead bool) {
	if lead {
		pair.LeadEffort, pair.LeadFastMode = nil, false
	}
	if !lead || (swarmWorkerProvider(*pair) == pair.LeadProvider && pair.WorkerModel == "") {
		pair.WorkerEffort, pair.WorkerFastMode = nil, false
	}
}

// renderSwarmPairRow 渲染单条模型配对行。
func renderSwarmPairRow(st *SettingsState, uiSt *swarmPairsUIState, p config.SwarmPair, providers []ProviderInfo) {
	findPair := func() config.SwarmPair {
		for _, cur := range st.cfg.Orchestration.Pairs {
			if cur.ID == p.ID {
				return cur
			}
		}
		return p
	}
	pairName := swarmPairTitle(p, providers)
	ui.Row().Key("row-swarm-pair-"+p.ID).
		Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Row().Key("content-swarm-pair-"+p.ID).
				Style(style.Gap(Space4), style.Align(style.Center), style.Grow(1)).
				Children(func() {
					ui.DynamicOn(func() [2]string {
						st.domainSignal(settingsDomainCfg).Get()
						st.domainSignal(settingsDomainProviders).Get()
						cur := findPair()
						workerProv := cur.WorkerProvider
						if workerProv == "" {
							workerProv = cur.LeadProvider
						}
						return [2]string{cur.LeadProvider, workerProv}
					}, func(provs [2]string) {
						ui.Row().Key("icons-swarm-pair-"+p.ID).
							Style(style.Gap(Space1), style.Align(style.Center)).
							Children(func() {
								renderProviderIcon(provs[0], 16)
								ui.Icon(iconArrowRight).Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeSecondaryText()))
								renderProviderIcon(provs[1], 12)
							})
					})

					ui.Column().Key("texts-swarm-pair-" + p.ID).
						Style(style.Gap(Space0)).
						Children(func() {
							ui.Text(func() string {
								st.domainSignal(settingsDomainCfg).Get()
								st.domainSignal(settingsDomainProviders).Get()
								return swarmPairTitle(findPair(), providers)
							}).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeBody)), style.FontWeight(500), style.TextColor(ThemePrimaryText()))
							}))
							ui.Text(func() string {
								st.domainSignal(settingsDomainCfg).Get()
								st.domainSignal(settingsDomainProviders).Get()
								return swarmPairSummary(findPair())
							}).Style(style.Dynamic(func() style.Attr {
								return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
							}))
						})
				})

			ui.Row().Key("actions-swarm-pair-"+p.ID).
				Style(style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					popKey := "edit-" + p.ID
					btnEdit := ui.ButtonBase().Key("btn-swarm-pair-edit-" + p.ID).
						Label(locale.T("setPageSwarmEditPairNamed", "name", pairName)).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Padding(settingsBadgePadY, settingsCompactPadX),
								style.Radius(RadiusSM),
								style.Background(ThemeHover()),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(ThemeOverlay(0.15))),
								style.Pressed(style.Scale(buttonPressScale)), motionPressScale(false),
							)
						}))
					focusRing(btnEdit)
					// 只在编辑器尚未打开时初始化草稿：弹层打开期间再次点“编辑”不能把
					// 已修改的草稿重置回配对原值。
					btnEdit.OnClick(func() {
						if uiSt.openPopoverKey != popKey {
							uiSt.openPopoverKey = popKey
							uiSt.isNew = false
							// 必须深拷贝：BeeTiers 是 map，直接赋值会让草稿写穿到运行态配置，
							// 点「取消」也已经在 cfg 里改了档位映射，下一次 save() 就落盘（S-094）。
							uiSt.draft = cloneSwarmPair(findPair())
							st.publish(settingsDomainSwarm)
						}
					})
					btnEdit.Children(func() {
						ui.Text(locale.T("commonEdit")).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
						}))
					})

					isPopOpen := ui.NewSignal(uiSt.openPopoverKey == popKey)
					ui.Watch(func() bool {
						st.domainSignal(settingsDomainSwarm).Get()
						return uiSt.openPopoverKey == popKey
					}, func(want, _ bool) {
						isPopOpen.Set(want)
					})
					ui.Watch(isPopOpen.Get, func(on, wasOn bool) {
						// 草稿弹层只能通过取消/保存关闭；外部点击（含嵌套模型选择器）不能丢弃草稿。
						if wasOn && !on && uiSt.openPopoverKey == popKey {
							isPopOpen.Set(true)
						}
					})
					appPopover(btnEdit, isPopOpen, nil, func() {
						renderSwarmPairEditorPopover(st, uiSt, popKey, providers)
					})

					btnDelete := ui.ButtonBase().Key("btn-swarm-pair-delete-" + p.ID).
						Label(locale.T("setPageSwarmDeletePairNamed", "name", pairName)).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Padding(settingsBadgePadY, settingsCompactPadX),
								style.Radius(RadiusSM),
								style.Background(style.Transparent),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(ThemeDanger().Alpha(0.12))),
								style.Pressed(style.Scale(buttonPressScale)), motionPressScale(false),
							)
						}))
					focusRing(btnDelete)
					btnDelete.OnClick(func() {
						swarmPairDelete(st, p.ID)
						st.publish(settingsDomainSwarm)
					})
					btnDelete.Children(func() {
						ui.Text(locale.T("commonDelete")).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeDanger()))
						}))
					})
				})
		})
}

// truncateReviewCheckCommand 把检查命令裁到 config.MaxReviewCheckCommandLen 字节以内，
// 并避免切断多字节字符，与配置归一化的截断规则一致。
func truncateReviewCheckCommand(s string) string {
	if len(s) <= config.MaxReviewCheckCommandLen {
		return s
	}
	cut := config.MaxReviewCheckCommandLen
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

var pageSwarm = settingsPage{
	ID: "swarm", Title: "编排", TitleKey: "setCoreNavSwarm", Icon: IconSwarm(),
	Sections: []settingsSection{
		{ID: "swarm.main", Title: "开关", TitleKey: "setPageSwarmSecMain", Rows: []setting{
			{
				ID: "row-swarm-enabled", TitleKey: "setPageSwarmEnabled", Lock: "swarm-enabled",
				Aliases: []string{"由主代理拆分任务，派给多个子代理并行执行，完成后统一审查合并", "编排", "子代理"},
				Control: toggle(ptr(func(c *config.Config) **bool { return &c.Orchestration.Enabled }, true)),
			},
		}},
		{ID: "swarm.pairs", Title: "模型配对", TitleKey: "setPageSwarmSecPairs", Rows: []setting{
			{ID: "block-swarm-pairs", Aliases: []string{"模型配对", "编排", "子代理"}, Control: customFullWidth(func(st *SettingsState) { renderSwarmPairsBody(st) })},
		}},
		{ID: "swarm.tiers", Title: "子代理档位", TitleKey: "setPageSwarmSecTiers", Rows: []setting{
			{ID: "block-swarm-tiers", Aliases: []string{"子代理档位", "编排", "子代理"}, Control: customFullWidth(func(st *SettingsState) { renderSwarmTiersBody(st) })},
		}},
		{ID: "swarm.bees", Title: "子代理", TitleKey: "setPageSwarmSecBees", Rows: []setting{
			{
				ID: "row-swarm-workspace-mode", TitleKey: "setPageSwarmWorkspaceMode", Lock: "swarm-workspace-mode",
				Aliases: []string{"每个子代理在独立工作树里改代码，互不干扰"},
				Control: swarmPickerControl{
					key: "picker-swarm-workspace-mode",
					optionsFn: func() []visualPickerOption {
						return []visualPickerOption{
							{value: config.WorkspaceModeWorktree, label: locale.T("setPageSwarmModeWorktree"), icon: IconGitBranch()},
							{value: config.WorkspaceModeShared, label: locale.T("setPageSwarmModeShared"), icon: IconFolder()},
						}
					},
					value: func(st *SettingsState) string {
						mode := st.cfg.Orchestration.WorkspaceMode
						if mode == "" {
							mode = config.WorkspaceModeWorktree
						}
						return mode
					},
					set: func(st *SettingsState, mode string) {
						commitSettingsControl(st, func(cfg *config.Config) { cfg.Orchestration.WorkspaceMode = mode })
					},
				},
			},
			{
				ID: "row-swarm-retry-failed", TitleKey: "setPageSwarmRetryFailed", Lock: "swarm-retry-failed",
				Aliases: []string{"子代理遇到异常失败时自动重试一次"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.RetryFailed }, true)),
			},
			{
				ID: "row-swarm-auto-clear-finished", TitleKey: "setPageSwarmAutoClearFinished", Lock: "swarm-auto-clear-finished",
				Aliases: []string{"面板只留进行中的子代理"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AutoClearFinished }, true)),
			},
			{
				ID: "row-swarm-auto-hides-idle-bees", TitleKey: "setPageSwarmAutoHideIdle", Lock: "swarm-auto-hides-idle-bees",
				Aliases: []string{"空闲子代理收起，点开侧边栏可展开"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AutoHidesIdleBees }, true)),
			},
			{
				ID: "row-swarm-auto-pops-bees", TitleKey: "setPageSwarmAutoPopBees",
				Aliases: []string{"关闭时集中显示，开启时为空间允许的子代理分别显示面板"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AutoPopsBees }, true)),
			},
			{
				ID: "row-swarm-block-compaction", TitleKey: "setPageSwarmBlockCompaction",
				Aliases: []string{"子代理上下文较大时分段压缩并复用缓存，关闭时接近上限才整段压缩"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Providers.Mcode.McodeBlockCompaction }, false)),
			},
			{
				ID: "row-swarm-archives-codex-bees", TitleKey: "setPageSwarmCodexHistory", Lock: "swarm-archives-codex-bees",
				Aliases: []string{"只归档成功完成的 Codex 子会话，可后续恢复"},
				Control: swarmPickerControl{
					key: "picker-swarm-archives-codex-bees",
					optionsFn: func() []visualPickerOption {
						return []visualPickerOption{
							{value: "keep", label: locale.T("setPageSwarmCodexKeep"), icon: IconArchive()},
							{value: "archive", label: locale.T("setPageSwarmCodexArchive"), icon: IconArchive()},
						}
					},
					value: func(st *SettingsState) string {
						if st.cfg.Orchestration.ArchivesCodexBees {
							return "archive"
						}
						return "keep"
					},
					set: func(st *SettingsState, value string) {
						commitSettingsControl(st, func(cfg *config.Config) { cfg.Orchestration.ArchivesCodexBees = value == "archive" })
					},
				},
			},
		}},
		{ID: "swarm.messages", Title: "消息流向", TitleKey: "setPageSwarmSecMessages", Rows: []setting{
			{
				ID: "row-swarm-auto-delegate", TitleKey: "setPageSwarmAutoDelegate", Lock: "swarm-auto-delegate",
				Aliases: []string{"需要拆分任务时由主代理自动派给子代理"},
				Control: toggle(ptr(func(c *config.Config) **bool { return &c.Orchestration.AutoDelegate }, true)),
			},
			{
				ID: "row-swarm-lead-plans-only", TitleKey: "setPageSwarmLeadPlansOnly", Lock: "swarm-lead-plans-only",
				Aliases: []string{"开启后主代理只负责规划和审查，所有改动都派给子代理（每个线程可单独切换）"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.LeadPlansOnly }, true)),
				Enabled: func(st *SettingsState) bool {
					return !(st.cfg.Orchestration.AlwaysBees && !st.cfg.Orchestration.LeadPlansOnly)
				},
			},
			{
				ID: "row-swarm-send-to-bees", TitleKey: "setPageSwarmSendToBees", Lock: "swarm-send-to-bees",
				Aliases: []string{"开启后发送的消息直接交给子代理处理"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AlwaysBees }, false)),
				Enabled: func(st *SettingsState) bool {
					return !(st.cfg.Orchestration.LeadPlansOnly && !st.cfg.Orchestration.AlwaysBees)
				},
			},
			swarmForwardQuestionSetting(),
		}},
		{ID: "swarm.models", Title: "子代理默认模型", TitleKey: "setPageSwarmSecModels", Rows: []setting{
			swarmDefaultModelSetting(),
		}},
		{ID: "swarm.done", Title: "子代理完成时", TitleKey: "setPageSwarmSecDone", Rows: []setting{
			{
				ID: "block-swarm-review",
				Aliases: []string{
					"AI 审查依次走确定性检查、规则放行、单次模型审查，必要时才起审查会话；人工审查等你批准；两种都在有结论后才汇报给主代理",
					"留空自动选择最便宜的可用审查模型",
					"子代理完成时", "编排", "子代理",
				},
				Control: customFullWidth(func(st *SettingsState) { renderSwarmReviewBody(st) }),
			},
			{
				ID: "row-swarm-auto-merge", TitleKey: "setPageSwarmAutoMerge", Lock: "swarm-auto-merge",
				Aliases: []string{"默认开启；子代理完成后提交到当前分支，同一请求合为一个提交，并清理副本"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AutoMerge }, true)),
			},
			{
				ID: "row-swarm-auto-push", TitleKey: "setPageSwarmAutoPush", Lock: "swarm-auto-push",
				Aliases: []string{"默认关闭；开启后自动推送分支并创建 PR"},
				Control: toggle(val(func(c *config.Config) *bool { return &c.Orchestration.AutoPush }, false)),
			},
		}},
		advancedOrchestration,
	},
}

func swarmForwardQuestionSetting() setting {
	return setting{
		ID: "row-swarm-auto-forward-question", TitleKey: "setPageSwarmForwardQuestion", Lock: "swarm-auto-forward-question",
		Aliases: []string{"超时后由主代理先答，拿不准再交给你"},
		Control: swarmPickerControl{
			key: "picker-swarm-auto-forward-question",
			optionsFn: func() []visualPickerOption {
				return []visualPickerOption{
					{value: "0", label: locale.T("setPageOff"), icon: IconPower()},
					{value: "60", label: locale.T("setPageMinutesCount", "count", 1), icon: IconTimer()},
					{value: "180", label: locale.T("setPageMinutesCount", "count", 3), icon: IconTimer()},
					{value: "300", label: locale.T("setPageMinutesCount", "count", 5), icon: IconTimer()},
					{value: "600", label: locale.T("setPageMinutesCount", "count", 10), icon: IconTimer()},
				}
			},
			value: func(st *SettingsState) string {
				return fmt.Sprintf("%d", st.cfg.Orchestration.AutoForwardQuestionSeconds)
			},
			set: func(st *SettingsState, value string) {
				seconds := 0
				fmt.Sscanf(value, "%d", &seconds)
				if seconds == st.cfg.Orchestration.AutoForwardQuestionSeconds {
					return
				}
				commitSettingsControl(st, func(cfg *config.Config) { cfg.Orchestration.AutoForwardQuestionSeconds = seconds })
			},
		},
	}
}

func init() {
	settingsTreePageDefs = append(settingsTreePageDefs, pageSwarm)
}

// renderPageSwarm 渲染 Swarm 设置页：多代理编排总开关、模型配对、并发与工作区、消息流向、默认模型及完成策略。
func renderPageSwarm(st *SettingsState) { renderSettingsTreePage(st, pageSwarm) }

func renderSwarmPairsBody(st *SettingsState) {
	st.bindUI(ui.Current())
	providers := settingsModelPickerCatalog(st).Providers
	uiSt := getSwarmUIState(st)

	// 顶部说明文字与操作按钮
	ui.Row().Key("row-swarm-pairs-header").
		Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainCfg).Get()
				return locale.T("setPageSwarmPairsCount", "count", len(st.cfg.Orchestration.Pairs))
			}).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()))
			}))
			ui.Row().Key("row-swarm-pairs-header-actions").
				Style(style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					btnAdd := ui.ButtonBase().Key("btn-swarm-pair-add").
						Label(locale.T("setPageSwarmAddPairBtn")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Padding(settingsBadgePadY, settingsCompactPadX),
								style.Radius(RadiusSM),
								style.Background(ThemeHover()),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(ThemeOverlay(0.15))),
								style.Pressed(style.Scale(buttonPressScale)), motionPressScale(false),
							)
						}))
					focusRing(btnAdd)
					// 只在编辑器尚未打开时初始化草稿：弹层打开期间再次点触发按钮（含落在
					// 嵌套模型选择器背后、穿透到按钮的点击）不能丢弃已选模型。
					btnAdd.OnClick(func() {
						if uiSt.openPopoverKey != "add" {
							uiSt.openPopoverKey = "add"
							uiSt.isNew = true
							leadProv := config.ProviderClaude
							if len(providers) > 0 {
								leadProv = providers[0].ID
							}
							uiSt.draft = config.SwarmPair{
								LeadProvider: leadProv,
							}
							st.publish(settingsDomainSwarm)
						}
					})
					btnAdd.Children(func() {
						ui.Text(locale.T("setPageSwarmAddPairBtn")).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
						}))
					})

					popKey := "add"
					isAddOpen := ui.NewSignal(uiSt.openPopoverKey == popKey)
					ui.Watch(func() bool {
						st.domainSignal(settingsDomainSwarm).Get()
						return uiSt.openPopoverKey == popKey
					}, func(want, _ bool) {
						isAddOpen.Set(want)
					})
					ui.Watch(isAddOpen.Get, func(on, wasOn bool) {
						// 草稿弹层只能通过取消/保存关闭；外部点击（含嵌套模型选择器）不能丢弃草稿。
						if wasOn && !on && uiSt.openPopoverKey == popKey {
							isAddOpen.Set(true)
						}
					})
					appPopover(btnAdd, isAddOpen, nil, func() {
						renderSwarmPairEditorPopover(st, uiSt, popKey, providers)
					})

					renderSwarmPresetsPanel(st, providers)
				})
		})

	renderSettingsDivider("div-swarm-pairs-header-sep")

	// 逐行列出配对（使用 ui.For 按 ID 维持行元素稳定，避免编辑弹层打开时被 st.invalidate 重建）
	ui.Show(func() bool {
		st.domainSignal(settingsDomainCfg).Get()
		return len(st.cfg.Orchestration.Pairs) == 0
	}, func() {
		ui.Row().Key("swarm-pairs-empty").
			Style(style.Padding(settingsRowPadY, settingsRowPadX)).
			Children(func() {
				ui.Text(locale.T("setPageSwarmNoPairs")).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
					}))
			})
	}, func() {
		pairIDs := func() []string {
			st.domainSignal(settingsDomainCfg).Get()
			ids := make([]string, len(st.cfg.Orchestration.Pairs))
			for i, p := range st.cfg.Orchestration.Pairs {
				ids[i] = p.ID
			}
			return ids
		}
		ui.For(pairIDs, func(id string) string { return id }, func(id string) {
			var pair config.SwarmPair
			for _, p := range st.cfg.Orchestration.Pairs {
				if p.ID == id {
					pair = p
					break
				}
			}
			ui.Show(func() bool {
				ids := pairIDs()
				return len(ids) > 0 && ids[0] != id
			}, func() {
				renderSettingsDivider("div-swarm-pair-" + id)
			})
			renderSwarmPairRow(st, uiSt, pair, providers)
		})
	})
}

func renderSwarmTiersBody(st *SettingsState) {
	st.bindUI(ui.Current())
	providers := settingsModelPickerCatalog(st).Providers
	uiSt := getSwarmTiersUIState(st)
	ui.Effect(func() {
		st.domainSignal(settingsDomainSwarm).Get()
		st.domainSignal(settingsDomainCfg).Get()
		if uiSt.editor != nil && !uiSt.isNew {
			found := false
			for _, tier := range st.cfg.Orchestration.Tiers {
				if tier.ID == uiSt.draft.ID {
					found = true
					break
				}
			}
			if !found {
				disposeSwarmTierEditor(st)
			}
		}
	})

	computeTierOptions := func() ([]string, map[string]string, map[string]string) {
		var tierOptions []string
		tierIDToName := make(map[string]string)
		tierNameToID := make(map[string]string)
		for _, t := range st.cfg.Orchestration.Tiers {
			if !config.IsLandingTier(t) {
				continue
			}
			name := t.Name
			if name == "" {
				name = t.ID
			}
			tierOptions = append(tierOptions, name)
			tierIDToName[t.ID] = name
			tierNameToID[name] = t.ID
		}
		return tierOptions, tierIDToName, tierNameToID
	}

	initOpts, initIDToName, _ := computeTierOptions()
	initDefaultName := initIDToName[st.cfg.Orchestration.DefaultTier]
	if initDefaultName == "" && len(initOpts) > 0 {
		initDefaultName = initOpts[0]
	}
	defaultNameSig := ui.NewSignal(initDefaultName)
	programmaticDefaultName := ""
	ui.Watch(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		opts, idToName, _ := computeTierOptions()
		cur := idToName[st.cfg.Orchestration.DefaultTier]
		if cur == "" && len(opts) > 0 {
			cur = opts[0]
		}
		return cur
	}, func(cur, _ string) {
		if defaultNameSig.Peek() != cur {
			programmaticDefaultName = cur
			defaultNameSig.Set(cur)
		}
	})
	watchDefaultMounted := false
	ui.Watch(defaultNameSig.Get, func(name, _ string) {
		if !watchDefaultMounted {
			watchDefaultMounted = true
			return
		}
		if name == programmaticDefaultName {
			programmaticDefaultName = ""
			return
		}
		_, _, nameToID := computeTierOptions()
		newID := nameToID[name]
		if newID != "" && newID != st.cfg.Orchestration.DefaultTier {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Orchestration.DefaultTier = newID
			})
		}
	})

	// 顶部说明行与操作
	ui.Row().Key("row-swarm-tiers-header").
		Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Align(style.Center), style.Justify(style.SpaceBetween)).
		Children(func() {
			ui.Text(locale.T("setPageSwarmDefaultTier")).
				Style(style.Dynamic(func() style.Attr {
					return style.Of(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemePrimaryText()))
				})).
				Tooltip(settingHint("swarm-tiers-default"))
			ui.Row().Key("row-swarm-tiers-header-actions").
				Style(style.Gap(Space3), style.Align(style.Center)).
				Children(func() {
					ui.Select(defaultNameSig, func() []string {
						st.domainSignal(settingsDomainCfg).Get()
						opts, _, _ := computeTierOptions()
						return opts
					}).Key("sel-swarm-default-tier").
						Label(locale.T("setPageSwarmDefaultTier")).Style(style.MinWidth(90), style.MaxWidth(180))

					btnAdd := ui.ButtonBase().Key("btn-swarm-tier-add").
						Label(locale.T("setPageSwarmAddTierBtn")).
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Padding(settingsBadgePadY, settingsCompactPadX),
								style.Radius(RadiusSM),
								style.Background(ThemeHover()),
								style.Cursor(style.CursorPointer),
								style.Hover(style.Background(ThemeOverlay(0.15))),
								style.Pressed(style.Scale(buttonPressScale)), motionPressScale(false),
							)
						}))
					focusRing(btnAdd)
					btnAdd.OnClick(func() {
						openSwarmTierEditor(st, uiSt, btnAdd, "add", config.SwarmTier{})
					})
					btnAdd.DrawOver(func(*ui.Painter, ui.Rect) {
						updateSwarmTierEditorAnchor(st, btnAdd, "add")
					})
					btnAdd.Children(func() {
						ui.Text(locale.T("setPageSwarmAddTierBtn")).Style(style.Dynamic(func() style.Attr {
							return style.Of(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemePrimaryText()))
						}))
					})
				})
		})

	renderSettingsDivider("div-swarm-tiers-header-sep")

	// 档位行列表与警示
	tiersMemo := ui.NewMemoFunc(func() []config.SwarmTier {
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		tiers := st.cfg.Orchestration.Tiers
		out := make([]config.SwarmTier, len(tiers))
		copy(out, tiers)
		return out
	}, nil)

	ui.Show(func() bool {
		return len(tiersMemo.Get()) == 0
	}, func() {
		ui.Row().Key("swarm-tiers-empty").
			Style(style.Padding(settingsRowPadY, settingsRowPadX)).
			Children(func() {
				ui.Text(locale.T("setPageSwarmNoTiers")).
					Style(style.FontSize(uiFont(TypeBody)), style.TextColor(ThemeSecondaryText()))
			})
	})

	ui.For(tiersMemo, func(t config.SwarmTier) string {
		return t.ID
	}, func(tier config.SwarmTier) {
		ui.Show(func() bool {
			tiers := tiersMemo.Get()
			return len(tiers) > 0 && tiers[0].ID != tier.ID
		}, func() {
			renderSettingsDivider("div-swarm-tier-" + tier.ID)
		})
		renderSwarmTierRow(st, uiSt, tier, providers)
	})

	// 超过建议档位数上限时显示警示
	ui.Show(func() bool {
		return len(tiersMemo.Get()) > config.MaxSuggestedSwarmTiers
	}, func() {
		renderSettingsDivider("div-swarm-tiers-warning-sep")
		ui.Row().Key("row-swarm-tiers-warning").
			Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space2), style.Align(style.Center)).
			Tooltip(locale.T("setPageSwarmTooManyTiersTip")).
			Children(func() {
				ui.Icon(IconOctagonAlert()).
					Style(style.Width(IconSM), style.Height(IconSM), style.TextColor(ThemeWarning()))
				ui.Text(locale.T("setPageSwarmTooManyTiers")).
					Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeWarning()))
			})
	})
}

// swarmPickerControl 把图标选项接入设置行：锁定与条件禁用由页面树渲染器统一传入。
type swarmPickerControl struct {
	key       string
	options   []visualPickerOption
	optionsFn func() []visualPickerOption
	value     func(st *SettingsState) string
	set       func(st *SettingsState, value string)
}

func (p swarmPickerControl) render(st *SettingsState, s setting) {
	p.renderDisabled(st, s, false)
}

func (p swarmPickerControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	current := p.value(st)
	key := p.key
	if key == "" {
		key = "picker-" + s.ID
	}
	options := p.options
	if p.optionsFn != nil {
		options = p.optionsFn()
	}
	renderVisualPicker(key, &current, options, disabled, func(value string) {
		if disabled || p.set == nil {
			return
		}
		p.set(st, value)
	})
}

// swarmModelControl 把模型胶囊接入设置行：禁用时不接受选择，也不显示清除按钮。
type swarmModelControl struct {
	key          string
	value        func(st *SettingsState) ModelSelection
	set          func(st *SettingsState, sel ModelSelection)
	clear        func(st *SettingsState)
	emptyLabel   string
	emptyLabelFn func() string
	trigger      string
	triggerFn    func() string
	clearLabel   string
	clearLabelFn func() string
}

func (m swarmModelControl) render(st *SettingsState, s setting) {
	m.renderDisabled(st, s, false)
}

func (m swarmModelControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	key := m.key
	if key == "" {
		key = s.ID
	}
	emptyLabel := m.emptyLabel
	if m.emptyLabelFn != nil {
		emptyLabel = m.emptyLabelFn()
	}
	trigger := m.trigger
	if m.triggerFn != nil {
		trigger = m.triggerFn()
	}
	clearLabel := m.clearLabel
	if m.clearLabelFn != nil {
		clearLabel = m.clearLabelFn()
	}
	propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		sel := m.value(st)
		catalog := settingsModelPickerCatalog(st)
		props := swarmModelCapsuleProps(st, key, key, sel, emptyLabel, trigger, func(next ModelSelection) {
			if disabled || m.set == nil {
				return
			}
			m.set(st, next)
		}, catalog, false)
		return catalog.apply(props)
	}, nil)

	canClear := func() bool {
		if m.clear == nil || clearLabel == "" || disabled {
			return false
		}
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainProviders).Get()
		return !swarmEmptySelection(m.value(st))
	}

	ui.Row().Key(s.ID+"-model").Style(style.Align(style.Center), style.Gap(Space1)).Children(func() {
		renderModelPickerReactive(propsMemo.Peek(), propsMemo)
		ui.Show(canClear, func() {
			btnClear := ui.ButtonBase().Key(s.ID+"-clear").
				Label(clearLabel).
				Style(
					style.Padding(settingsBadgePadY, Space3),
					style.Radius(RadiusSM),
					style.Background(style.Transparent),
					style.Cursor(style.CursorPointer),
					style.Hover(style.Background(ThemeHover())),
					style.Pressed(style.Scale(buttonPressScale)), motionPressScale(false),
				)
			focusRing(btnClear)
			btnClear.OnClick(func() {
				m.clear(st)
			})
			btnClear.Children(func() {
				ui.Text(clearLabel).Style(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeSecondaryText()))
			})
		})
	})
}

type projectCommandSpec struct {
	placeholder      func() string
	requiresAIReview bool
	state            func(*SettingsState) (cmd *string, dirty *bool, errStr *string, saved *bool)
	cfgField         func(*reviewcheck.ProjectConfig) *string
}

var (
	reviewCheckProjectSpec = projectCommandSpec{
		placeholder:      func() string { return locale.T("setPageSwarmReviewCmdPlaceholder") },
		requiresAIReview: true,
		state: func(s *SettingsState) (*string, *bool, *string, *bool) {
			return &s.reviewCheckCommand, &s.reviewCheckDirty, &s.reviewCheckErr, &s.reviewCheckSaved
		},
		cfgField: func(cfg *reviewcheck.ProjectConfig) *string { return &cfg.Command },
	}
	leadCheckProjectSpec = projectCommandSpec{
		placeholder: func() string { return locale.T("setPageSwarmLeadCmdPlaceholder") },
		state: func(s *SettingsState) (*string, *bool, *string, *bool) {
			return &s.leadCheckCommand, &s.leadCheckDirty, &s.leadCheckErr, &s.leadCheckSaved
		},
		cfgField: func(cfg *reviewcheck.ProjectConfig) *string { return &cfg.LeadCheckCommand },
	}
	formatProjectSpec = projectCommandSpec{
		placeholder: func() string { return locale.T("setPageSwarmFormatCmdPlaceholder") },
		state: func(s *SettingsState) (*string, *bool, *string, *bool) {
			return &s.formatCommand, &s.formatDirty, &s.formatErr, &s.formatSaved
		},
		cfgField: func(cfg *reviewcheck.ProjectConfig) *string { return &cfg.FormatCommand },
	}
)

var allProjectCommandSpecs = []projectCommandSpec{
	reviewCheckProjectSpec,
	leadCheckProjectSpec,
	formatProjectSpec,
}

func (s *SettingsState) resetProjectCommandsLocked() {
	s.reviewCheckLoaded = false
	s.reviewCheckProjectDir = ""
	for _, spec := range allProjectCommandSpecs {
		cmdPtr, dirtyPtr, errPtr, savedPtr := spec.state(s)
		*cmdPtr = ""
		*dirtyPtr = false
		*errPtr = ""
		*savedPtr = false
	}
}

func (s *SettingsState) ensureProjectCommandsLoaded(checkDir string) {
	s.mu.Lock()
	if checkDir == "" {
		s.resetProjectCommandsLocked()
		s.mu.Unlock()
		return
	}
	if s.reviewCheckLoaded && s.reviewCheckProjectDir == checkDir {
		s.mu.Unlock()
		return
	}
	dataDir := s.dataDir
	s.mu.Unlock()

	checkCfg, checkErr := reviewcheck.LoadProjectConfig(dataDir, checkDir)

	s.mu.Lock()
	s.reviewCheckLoaded = true
	s.reviewCheckProjectDir = checkDir
	for _, spec := range allProjectCommandSpecs {
		cmdPtr, dirtyPtr, errPtr, savedPtr := spec.state(s)
		*dirtyPtr = false
		*savedPtr = false
		if checkErr != nil {
			*errPtr = checkErr.Error()
			*cmdPtr = ""
		} else {
			*errPtr = ""
			*cmdPtr = *spec.cfgField(&checkCfg)
		}
	}
	s.mu.Unlock()
}

// swarmProjectCommandControl 渲染按项目保存的命令输入行：输入修改草稿后走统一防抖落盘。
type swarmProjectCommandControl struct {
	spec projectCommandSpec
}

func (ctrl swarmProjectCommandControl) render(st *SettingsState, s setting) {
	ctrl.renderDisabled(st, s, false)
}

func (ctrl swarmProjectCommandControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	readState := func() (string, string, string, bool, bool) {
		checkDir := st.currentProjectDir()
		st.ensureProjectCommandsLoaded(checkDir)
		st.mu.Lock()
		cmdPtr, _, errPtr, _ := ctrl.spec.state(st)
		val := *cmdPtr
		errText := *errPtr
		st.mu.Unlock()
		aiEnabled := !ctrl.spec.requiresAIReview || st.cfg.Orchestration.ReviewModeValue() == config.ReviewModeAI
		inputDisabled := disabled || checkDir == "" || !aiEnabled
		placeholder := ctrl.spec.placeholder()
		if ctrl.spec.requiresAIReview && !aiEnabled {
			placeholder = locale.T("setPageSwarmRequiresAIReview")
		}
		return val, errText, placeholder, aiEnabled, inputDisabled
	}

	initVal, _, initPlaceholder, _, _ := readState()
	cmdSig := ui.NewSignal(initVal)
	ui.Watch(func() string {
		st.domainSignal(settingsDomainCfg).Get()
		st.domainSignal(settingsDomainPage).Get()
		val, _, _, _, _ := readState()
		return val
	}, func(val, _ string) {
		if cmdSig.Peek() != val {
			cmdSig.Set(val)
		}
	})

	row := ui.Column().Key(s.ID).
		Style(style.Dynamic(func() style.Attr {
			st.domainSignal(settingsDomainCfg).Get()
			st.domainSignal(settingsDomainPage).Get()
			_, _, _, aiEnabled, _ := readState()
			rowStyle := style.Of(
				style.Width(style.Fill),
				style.Padding(settingsRowPadY, settingsRowPadX),
				style.MinHeight(settingsRowMinHeight),
				style.Gap(Space2),
			)
			if disabled || !aiEnabled {
				rowStyle = style.Of(rowStyle, style.Opacity(settingsRowDisabledOpacity))
			}
			return rowStyle
		}))
	applySettingsRowFocus(row, s.ID).Children(func() {
		ui.Row().Key(s.ID+"-header").
			Style(style.Width(style.Fill), style.Align(style.Center), style.Justify(style.SpaceBetween), style.Gap(Space2)).
			Children(func() {
				titleEl := ui.Text(s.Title).
					Style(style.Dynamic(func() style.Attr {
						return style.Of(style.FontSize(uiFont(TypeBody)), style.FontWeight(400), style.TextColor(ThemePrimaryText()), style.SingleLine(true))
					}))
				if h := settingHint(s.ID); h != "" {
					titleEl.Tooltip(h)
				}

				ui.Show(func() bool {
					if disabled {
						return true
					}
					if !ctrl.spec.requiresAIReview {
						return false
					}
					st.domainSignal(settingsDomainCfg).Get()
					st.domainSignal(settingsDomainPage).Get()
					_, _, _, aiEnabled, _ := readState()
					return !aiEnabled
				}, func() {
					ui.Row().Key(s.ID+"-header-right").Style(style.Align(style.Center), style.Gap(Space2)).Children(func() {
						ui.Show(func() bool {
							if !ctrl.spec.requiresAIReview {
								return false
							}
							st.domainSignal(settingsDomainCfg).Get()
							st.domainSignal(settingsDomainPage).Get()
							_, _, _, aiEnabled, _ := readState()
							return !aiEnabled
						}, func() {
							settingBadge(s.ID+"-ai-off", locale.T("setPageSwarmAIReviewOff"))
							goEnable := locale.T("setPageSwarmGoEnable")
							Button(ButtonOpts{
								Key:     s.ID + "-goto-swarm",
								Text:    goEnable,
								Label:   goEnable,
								Variant: ButtonGhost,
								Size:    ControlXS,
								OnClick: func() {
									st.selectSettingsPage("swarm")
								},
							})
						})
						if disabled {
							settingBadge(s.ID+"-locked", locale.T("setPageLocked"))
						}
					})
				})
			})

		TextField(TextFieldProps{
			Key:         s.ID + "-input",
			Value:       cmdSig,
			Placeholder: initPlaceholder,
			FillWidth:   true,
			Label:       locale.T("setPageEditNamed", "name", s.Title),
			Disabled: func() bool {
				st.domainSignal(settingsDomainCfg).Get()
				st.domainSignal(settingsDomainPage).Get()
				_, _, _, _, inputDisabled := readState()
				return inputDisabled
			},
			OnChange: func(text string) {
				st.mu.Lock()
				cmdPtr, dirtyPtr, errPtr, savedPtr := ctrl.spec.state(st)
				*cmdPtr = truncateReviewCheckCommand(text)
				*dirtyPtr = true
				*savedPtr = false
				*errPtr = ""
				st.mu.Unlock()
				st.noteTextEdit()
			},
			OnSubmit: func(string) {
				st.flushTextSave(true)
			},
		})
		ui.Show(func() bool {
			st.domainSignal(settingsDomainCfg).Get()
			st.domainSignal(settingsDomainPage).Get()
			_, errText, _, _, _ := readState()
			return errText != ""
		}, func() {
			ui.Text(func() string {
				st.domainSignal(settingsDomainCfg).Get()
				st.domainSignal(settingsDomainPage).Get()
				_, errText, _, _, _ := readState()
				return errText
			}).Style(style.Dynamic(func() style.Attr {
				return style.Of(style.FontSize(uiFont(TypeCaption)), style.TextColor(ThemeDanger()))
			}))
		})
	})
}

func (s *SettingsState) saveProjectCommand(spec projectCommandSpec) bool {
	if s == nil {
		return true
	}
	s.mu.Lock()
	cmdPtr, dirtyPtr, errPtr, savedPtr := spec.state(s)
	dirty := *dirtyPtr
	checkDir := s.reviewCheckProjectDir
	cmd := *cmdPtr
	dataDir := s.dataDir
	s.mu.Unlock()
	if !dirty || checkDir == "" {
		return true
	}

	savedCfg, loadErr := reviewcheck.LoadProjectConfig(dataDir, checkDir)
	if loadErr != nil {
		s.mu.Lock()
		_, _, errPtr, savedPtr := spec.state(s)
		*errPtr = loadErr.Error()
		*savedPtr = false
		s.mu.Unlock()
		return false
	}
	*spec.cfgField(&savedCfg) = strings.TrimSpace(cmd)
	if saveErr := reviewcheck.SaveProjectConfig(dataDir, checkDir, savedCfg); saveErr != nil {
		s.mu.Lock()
		_, _, errPtr, savedPtr := spec.state(s)
		*errPtr = saveErr.Error()
		*savedPtr = false
		s.mu.Unlock()
		return false
	}

	s.mu.Lock()
	cmdPtr, dirtyPtr, errPtr, savedPtr = spec.state(s)
	*errPtr = ""
	*savedPtr = true
	if *cmdPtr == cmd {
		*dirtyPtr = false
		*cmdPtr = *spec.cfgField(&savedCfg)
	}
	s.mu.Unlock()
	s.markSaved()
	return true
}

func (s *SettingsState) saveReviewCheckCommand() bool {
	return s.saveProjectCommand(reviewCheckProjectSpec)
}

func (s *SettingsState) saveLeadCheckCommand() bool {
	return s.saveProjectCommand(leadCheckProjectSpec)
}

func (s *SettingsState) saveFormatCommand() bool {
	return s.saveProjectCommand(formatProjectSpec)
}

// swarmDefaultModelSetting 是子代理默认模型行：派发指令未指定模型时使用。
func swarmDefaultModelSetting() setting {
	return setting{
		ID: "row-swarm-default-model", TitleKey: "setPageSwarmDefaultModel", Lock: "swarm-default-model",
		Aliases: []string{"派发指令没有指定 provider 或 model 时使用的默认值；跟随主代理表示继承主代理设置", "子代理默认模型", "编排", "子代理"},
		Control: swarmModelControl{
			key:          "swarm-default-model",
			emptyLabelFn: func() string { return locale.T("setPageSwarmFollowLead") },
			triggerFn:    func() string { return locale.T("setPageSwarmSelectBeeDefaultModel") },
			clearLabelFn: func() string { return locale.T("setPageSwarmFollowLead") },
			value: func(st *SettingsState) ModelSelection {
				return ModelSelection{
					Provider: st.cfg.Orchestration.DefaultProvider,
					Model:    st.cfg.Orchestration.DefaultModel,
					Effort:   st.cfg.Orchestration.DefaultEffort,
				}
			},
			set: func(st *SettingsState, next ModelSelection) {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.DefaultProvider = next.Provider
					cfg.Orchestration.DefaultModel = next.Model
					cfg.Orchestration.DefaultEffort = next.Effort
				})
			},
			clear: func(st *SettingsState) {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.DefaultProvider = ""
					cfg.Orchestration.DefaultModel = ""
					cfg.Orchestration.DefaultEffort = ""
				})
			},
		},
	}
}

// swarmReviewModeSetting 是合并前审查的档位选择行。
func swarmReviewModeSetting() setting {
	return setting{
		ID: "row-swarm-review-bees", TitleKey: "setPageSwarmReviewBeforeMerge", Lock: "swarm-review-bees",
		Aliases: []string{"AI 审查依次走确定性检查、规则放行、单次模型审查，必要时才起审查会话；人工审查等你批准；两种都在有结论后才汇报给主代理"},
		Control: swarmPickerControl{
			key: "picker-swarm-review-mode",
			optionsFn: func() []visualPickerOption {
				return []visualPickerOption{
					{value: config.ReviewModeOff, label: locale.T("setPageOff"), icon: IconX()},
					{value: config.ReviewModeAI, label: locale.T("setPageSwarmReviewAI"), icon: IconSparkles()},
					{value: config.ReviewModeHuman, label: locale.T("setPageSwarmReviewHuman"), icon: IconEye()},
				}
			},
			value: func(st *SettingsState) string { return st.cfg.Orchestration.ReviewModeValue() },
			set: func(st *SettingsState, value string) {
				commitSettingsControl(st, func(cfg *config.Config) { cfg.Orchestration.ReviewMode = value })
			},
		},
	}
}

// swarmReviewModelSetting 是 AI 审查使用的模型行，仅在 AI 审查档出现。
func swarmReviewModelSetting() setting {
	return setting{
		ID: "row-swarm-review-model", TitleKey: "setPageSwarmReviewModel", Lock: "swarm-review-bees",
		Aliases: []string{"留空自动选择最便宜的可用审查模型"},
		Control: swarmModelControl{
			key:          "swarm-review-model",
			emptyLabelFn: func() string { return locale.T("setPageSwarmAutoSelect") },
			triggerFn:    func() string { return locale.T("setPageSwarmSelectReviewModel") },
			clearLabelFn: func() string { return locale.T("setPageSwarmRestoreDefault") },
			value: func(st *SettingsState) ModelSelection {
				return ModelSelection{
					Provider: st.cfg.Orchestration.ReviewProvider,
					Model:    st.cfg.Orchestration.ReviewModel,
					Effort:   st.cfg.Orchestration.ReviewEffort,
				}
			},
			set: func(st *SettingsState, next ModelSelection) {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.ReviewProvider = next.Provider
					cfg.Orchestration.ReviewModel = next.Model
					cfg.Orchestration.ReviewEffort = next.Effort
				})
			},
			clear: func(st *SettingsState) {
				commitSettingsControl(st, func(cfg *config.Config) {
					cfg.Orchestration.ReviewProvider = ""
					cfg.Orchestration.ReviewModel = ""
					cfg.Orchestration.ReviewEffort = ""
				})
			},
		},
	}
}

// renderSwarmReviewBody 渲染审查区块：合并前审查固定显示，AI 审查档再追加审查模型。
func renderSwarmReviewBody(st *SettingsState) {
	renderSettingsTreeSetting(st, swarmReviewModeSetting())
	ui.Show(func() bool {
		st.domainSignal(settingsDomainCfg).Get()
		return st.cfg.Orchestration.ReviewModeValue() == config.ReviewModeAI
	}, func() {
		renderSettingsTreeSetting(st, swarmReviewModelSetting())
	})
}
