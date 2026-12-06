package mcodeui

import (
	"reflect"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// swarmTiersUIState 维护 Bee 档位编辑弹层与草稿状态。
type swarmTiersUIState struct {
	editor         *swarmTierEditorSession
	openPopoverKey string // "" 表示关闭，"add" 表示新增，"edit-<id>" 表示编辑指定档位
	isNew          bool
	draft          config.SwarmTier
	// writePathsText 是写入白名单的多行文本缓冲，保存时解析回 draft.WritePaths。
	writePathsText  string
	saveError       string
	deleteConfirmID string
}

// formatWritePaths 把写入白名单按行拼接，供多行输入框展示。
func formatWritePaths(paths []string) string {
	return strings.Join(paths, "\n")
}

// parseWritePaths 把多行文本拆成写入白名单：去掉首尾空白、丢弃空行与重复项并保持顺序；
// 全部为空时返回 nil（表示不限制写入路径）。
func parseWritePaths(text string) []string {
	var out []string
	seen := make(map[string]bool)
	for _, line := range strings.Split(text, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	return out
}

// getSwarmTiersUIState 返回档位编辑器的弹层状态：第一次访问时在 st.mu 锁内创建，
// 页面关闭后由 SettingsState.Close 清空。
func getSwarmTiersUIState(st *SettingsState) *swarmTiersUIState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.swarmTiersPage == nil {
		st.swarmTiersPage = &swarmTiersUIState{}
	}
	return st.swarmTiersPage
}

// saveTier 保存档位。先在副本上调用 config.Validate，若校验失败返回错误并不落盘；
// 合法则写入 st.cfg.Orchestration.Tiers 并持久化保存。
func saveTier(st *SettingsState, draft config.SwarmTier, isNew bool, errStr *string) bool {
	if st == nil {
		return false
	}
	// 读改写整段用同一组锁包住：读 st.cfg 和写回要看到同一份快照，顺序固定 mu → cfgMu。
	// save 在两把锁之外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	cfgCopy := st.cfg
	oldTiers := st.cfg.Orchestration.Tiers
	newTiers := make([]config.SwarmTier, len(st.cfg.Orchestration.Tiers))
	copy(newTiers, st.cfg.Orchestration.Tiers)
	if isNew {
		newTiers = append(newTiers, draft)
	} else {
		found := false
		for i, t := range newTiers {
			if t.ID == draft.ID {
				newTiers[i] = draft
				found = true
				break
			}
		}
		if !found {
			newTiers = append(newTiers, draft)
		}
	}
	cfgCopy.Orchestration.Tiers = newTiers
	if err := config.Validate(cfgCopy); err != nil {
		if errStr != nil {
			*errStr = err.Error()
		}
		st.cfgMu.Unlock()
		st.mu.Unlock()
		return false
	}
	st.cfg.Orchestration.Tiers = newTiers
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !st.save() {
		st.mu.Lock()
		st.cfgMu.Lock()
		if reflect.DeepEqual(st.cfg.Orchestration.Tiers, newTiers) {
			st.cfg.Orchestration.Tiers = oldTiers
		}
		if errStr != nil {
			*errStr = st.errorMessage
		}
		st.cfgMu.Unlock()
		st.mu.Unlock()
		st.publish(settingsDomainSwarm, settingsDomainCfg)
		return false
	}
	st.publish(settingsDomainSwarm, settingsDomainCfg)
	return true
}

// defaultSwarmTier 按 ID 查找内置档位的默认配置。
func defaultSwarmTier(id string) (config.SwarmTier, bool) {
	for _, tier := range config.DefaultSwarmTiers() {
		if tier.ID == id {
			return tier, true
		}
	}
	return config.SwarmTier{}, false
}

func swarmTierDraftIsDefault(draft config.SwarmTier, writePathsText string) bool {
	defaultTier, ok := defaultSwarmTier(draft.ID)
	if !ok {
		return false
	}
	if draft.ReadOnly {
		draft.WritePaths = nil
		draft.SharedWorkspace = false
		draft.Interactive = false
	} else {
		draft.WritePaths = parseWritePaths(writePathsText)
	}
	if len(defaultTier.WritePaths) == 0 {
		defaultTier.WritePaths = nil
	}
	return reflect.DeepEqual(draft, defaultTier)
}

// deleteTier 按 ID 删除档位，并级联从所有模型配对的 BeeTiers 中移除该档位映射。
// 删除会让配置非法（如只剩只读档）时不改内存并返回 false，避免界面上已经删掉、落盘却失败（S-095）。
func deleteTier(st *SettingsState, id string) bool {
	if st == nil {
		return false
	}
	// 读改写整段用同一组锁包住：读 st.cfg 和写回要看到同一份快照，顺序固定 mu → cfgMu。
	// save 与后面的回滚都放在锁外单独加锁，持锁时不调 save。
	st.mu.Lock()
	st.cfgMu.Lock()
	idx := -1
	for i, t := range st.cfg.Orchestration.Tiers {
		if t.ID == id {
			idx = i
			break
		}
	}
	if idx == -1 {
		st.cfgMu.Unlock()
		st.mu.Unlock()
		return false
	}
	newTiers := make([]config.SwarmTier, 0, len(st.cfg.Orchestration.Tiers)-1)
	newTiers = append(newTiers, st.cfg.Orchestration.Tiers[:idx]...)
	newTiers = append(newTiers, st.cfg.Orchestration.Tiers[idx+1:]...)
	newPairs := make([]config.SwarmPair, len(st.cfg.Orchestration.Pairs))
	for i, p := range st.cfg.Orchestration.Pairs {
		p = cloneSwarmPair(p)
		delete(p.BeeTiers, id)
		if len(p.BeeTiers) == 0 {
			p.BeeTiers = nil
		}
		newPairs[i] = p
	}

	cfgCopy := st.cfg
	cfgCopy.Orchestration.Tiers = newTiers
	cfgCopy.Orchestration.Pairs = newPairs
	if err := config.Validate(cfgCopy); err != nil {
		st.cfgMu.Unlock()
		st.mu.Unlock()
		return false
	}

	oldTiers, oldPairs := st.cfg.Orchestration.Tiers, st.cfg.Orchestration.Pairs
	st.cfg.Orchestration.Tiers = newTiers
	st.cfg.Orchestration.Pairs = newPairs
	st.cfgMu.Unlock()
	st.mu.Unlock()
	if !st.save() {
		// 落盘失败时回滚，内存里不留「已经删掉」的档位列表。
		st.mu.Lock()
		st.cfgMu.Lock()
		st.cfg.Orchestration.Tiers = oldTiers
		st.cfg.Orchestration.Pairs = oldPairs
		st.cfgMu.Unlock()
		st.mu.Unlock()
		st.publish(settingsDomainSwarm, settingsDomainCfg)
		return false
	}
	disposeSwarmTierEditorIfEditing(st, id)
	st.publish(settingsDomainSwarm, settingsDomainCfg)
	return true
}

// swarmTierDeleteGuard 判断档位能否删除：默认档不可删，最后一个可写档也不可删。
// 只读位取运行态配置里的实际值，忽略草稿里刚勾上的只读，
// 否则先勾只读再点删除就能删掉唯一的可写档位（S-095）。
func swarmTierDeleteGuard(st *SettingsState, id string, draftReadOnly bool) (disabled bool, tooltip string) {
	actualReadOnly := draftReadOnly
	nonReadOnlyCount := 0
	for _, t := range st.cfg.Orchestration.Tiers {
		if t.ID == id {
			actualReadOnly = t.ReadOnly
		}
		if !t.ReadOnly {
			nonReadOnlyCount++
		}
	}
	switch {
	case id == st.cfg.Orchestration.DefaultTier:
		return true, locale.T("setPageTierCantDeleteDefault")
	case !actualReadOnly && nonReadOnlyCount <= 1:
		return true, locale.T("setPageTierKeepOneWritable")
	}
	return false, locale.T("setPageTierDeleteTooltip")
}

// renderSwarmTierEditorForm 渲染共享草稿。
func renderSwarmTierEditorForm(st *SettingsState, uiSt *swarmTiersUIState, popKey string) {
	if c := ui.Current(); c != nil && st != nil {
		st.bindUI(c)
	}
	idSig := ui.NewSignal(uiSt.draft.ID)
	nameSig := ui.NewSignal(uiSt.draft.Name)
	descSig := ui.NewSignal(uiSt.draft.Description)
	writePathsSig := ui.NewSignal(uiSt.writePathsText)
	promptSig := ui.NewSignal(uiSt.draft.SystemPrompt)
	readOnlySig := ui.NewSignal(uiSt.draft.ReadOnly)
	sharedSig := ui.NewSignal(uiSt.draft.SharedWorkspace)
	interactiveSig := ui.NewSignal(uiSt.draft.Interactive)

	syncFromDraft := func() {
		if idSig.Peek() != uiSt.draft.ID {
			idSig.Set(uiSt.draft.ID)
		}
		if nameSig.Peek() != uiSt.draft.Name {
			nameSig.Set(uiSt.draft.Name)
		}
		if descSig.Peek() != uiSt.draft.Description {
			descSig.Set(uiSt.draft.Description)
		}
		if writePathsSig.Peek() != uiSt.writePathsText {
			writePathsSig.Set(uiSt.writePathsText)
		}
		if promptSig.Peek() != uiSt.draft.SystemPrompt {
			promptSig.Set(uiSt.draft.SystemPrompt)
		}
		if readOnlySig.Peek() != uiSt.draft.ReadOnly {
			readOnlySig.Set(uiSt.draft.ReadOnly)
		}
		if sharedSig.Peek() != uiSt.draft.SharedWorkspace {
			sharedSig.Set(uiSt.draft.SharedWorkspace)
		}
		if interactiveSig.Peek() != uiSt.draft.Interactive {
			interactiveSig.Set(uiSt.draft.Interactive)
		}
	}
	if st != nil {
		ui.Watch(st.domainSignal(settingsDomainSwarm).Get, func(_, _ uint64) {
			syncFromDraft()
		})
	}

	card := ui.Column().Key("swarm-tier-editor-card-" + popKey).
		Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Width(s.Fill), s.Padding(Space4, Space5), s.Gap(Space4), s.Background(ThemeSurface()), s.Radius(RadiusMD))
		}))
	card.Children(func() {
		formTitle := locale.T("setPageTierEditTitle")
		if uiSt.isNew {
			formTitle = locale.T("setPageTierAddTitle")
		}
		// 标题按顶边对齐：按文本查找时取到的是单个字形行高的矩形，胶囊定位与滚动
		// 都要求它从弹层顶边开始。
		ui.Row().Key("swarm-tier-editor-bee-" + popKey).
			Style(s.Align(s.Start)).
			Children(func() {
				ui.Text(formTitle).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeProse)), s.FontWeight(600), s.TextColor(ThemePrimaryText()))
					}))
			})

		// 1. ID 字段（新建时可编辑，仅支持小写字母与数字）
		ui.Column().Key("field-tier-id-" + popKey).
			Style(s.Gap(Space1)).
			Children(func() {
				ui.Text(locale.T("setPageTierID")).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) }))
				TextField(TextFieldProps{
					Key: "swarm-tier-id-" + popKey + "-input", Value: idSig,
					Label: locale.T("setPageTierEditID"), Placeholder: locale.T("setPageTierIDPlaceholder"),
					Disabled: func() bool { return !uiSt.isNew }, FillWidth: true,
					OnChange: func(text string) { uiSt.draft.ID = strings.ToLower(strings.TrimSpace(text)) },
				})
			})

		// 2. 名称
		ui.Column().Key("field-tier-name-" + popKey).
			Style(s.Gap(Space1)).
			Children(func() {
				ui.Text(locale.T("setPageTierName")).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) }))
				TextField(TextFieldProps{
					Key: "swarm-tier-name-" + popKey + "-input", Value: nameSig,
					Label: locale.T("setPageTierEditName"), Placeholder: locale.T("setPageTierNamePlaceholder"), FillWidth: true,
					OnChange: func(text string) { uiSt.draft.Name = text },
				})
			})

		// 3. 用途说明（多行，此文本用于指引 Lead 决策）
		ui.Column().Key("field-tier-desc-" + popKey).
			Style(s.Gap(Space1)).
			Children(func() {
				ui.Text(locale.T("setPageTierPurpose")).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) })).
					Tooltip(settingHint("swarm-tier-purpose"))
				TextField(TextFieldProps{
					Key:         "area-swarm-tier-desc-" + popKey,
					Value:       descSig,
					Label:       locale.T("setPageTierPurpose"),
					Placeholder: locale.T("setPageTierPurposePlaceholder"),
					Multiline:   true,
					MinLines:    2,
					MaxLines:    5,
					FillWidth:   true,
					OnChange:    func(text string) { uiSt.draft.Description = text },
				})
			})

		// 4. 只读 switch
		ui.Row().Key("row-swarm-tier-readonly-"+popKey).
			Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).
			Children(func() {
				readOnlyTitle := locale.T("setPageTierReadOnly")
				ui.Text(readOnlyTitle).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(500), s.TextColor(ThemePrimaryText()))
					})).
					Tooltip(locale.T("setPageTierReadOnlyTip"))
				Switch("swarm-tier-readonly-"+popKey+"-switch", readOnlySig, locale.T("setCoreToggleLabel", "title", readOnlyTitle), func(on bool) {
					uiSt.draft.ReadOnly = on
				})
			})

		// 4.1 共享工作区与写入白名单（只读档没有写权限，不渲染）
		ui.Show(func() bool { return !readOnlySig.Get() }, func() {
			ui.Row().Key("row-swarm-tier-shared-workspace-"+popKey).
				Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).
				Children(func() {
					sharedTitle := locale.T("setPageTierSharedWorkspace")
					ui.Text(sharedTitle).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(500), s.TextColor(ThemePrimaryText()))
						})).
						Tooltip(locale.T("setPageTierSharedWorkspaceTip"))
					Switch("swarm-tier-shared-workspace-"+popKey+"-switch", sharedSig, locale.T("setCoreToggleLabel", "title", sharedTitle), func(on bool) {
						uiSt.draft.SharedWorkspace = on
					})
				})

			ui.Row().Key("row-swarm-tier-interactive-"+popKey).
				Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).
				Children(func() {
					interactiveTitle := locale.T("setPageTierInteractive")
					ui.Text(interactiveTitle).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(500), s.TextColor(ThemePrimaryText()))
						})).
						Tooltip(locale.T("setPageTierInteractiveTip"))
					Switch("swarm-tier-interactive-"+popKey+"-switch", interactiveSig, locale.T("setCoreToggleLabel", "title", interactiveTitle), func(on bool) {
						uiSt.draft.Interactive = on
					})
				})

			ui.Column().Key("sec-tier-writepaths-" + popKey).
				Style(s.Gap(Space1)).
				Children(func() {
					writePathsTitle := locale.T("setPageTierWritePaths")
					ui.Text(writePathsTitle).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(500), s.TextColor(ThemePrimaryText()))
						})).
						Tooltip(settingHint("swarm-tier-write-allow"))
					TextField(TextFieldProps{
						Key:         "area-swarm-tier-writepaths-" + popKey,
						Value:       writePathsSig,
						Label:       writePathsTitle,
						Placeholder: locale.T("setPageTierWritePathsPlaceholder"),
						Multiline:   true,
						MinLines:    2,
						MaxLines:    5,
						Disabled:    sharedSig.Get,
						FillWidth:   true,
						OnChange:    func(text string) { uiSt.writePathsText = text },
					})
				})
		})

		// 5. 模型配置
		ui.Column().Key("sec-tier-model-" + popKey).
			Style(s.Gap(Space2)).
			Children(func() {
				ui.Text(locale.T("setPageTierModelConfig")).
					Style(s.Dynamic(func() s.Attr {
						return s.Of(s.FontSize(uiFont(TypeFootnote)), s.FontWeight(600), s.TextColor(ThemePrimaryText()))
					})).
					Tooltip(settingHint("swarm-tier-model"))

				ui.Row().Key("row-tier-capsule-"+popKey).
					Label("tier-model-capsule").
					Style(s.Align(s.Center), s.Gap(Space3)).
					Children(func() {
						pickerAnchor := ui.Row().Key("tier-model-anchor-" + popKey).Style(s.Align(s.Center))
						pickerAnchor.Children(func() {
							session := uiSt.editor
							propsMemo := ui.NewMemoFunc(func() ModelPickerProps {
								st.domainSignal(settingsDomainSwarm).Get()
								st.domainSignal(settingsDomainCfg).Get()
								st.domainSignal(settingsDomainProviders).Get()
								catalog := settingsModelPickerCatalog(st)
								props := swarmTierModelProps(st, uiSt, popKey, catalog)
								if session != nil {
									props.NativeMenu = func(ui.Rect, float32, bool) {}
								}
								return catalog.apply(props)
							}, nil)
							props := propsMemo.Peek()
							if session != nil {
								c := ui.Current()
								open := props.State.menuOpenSignal()
								update := func() {
									updateSwarmTierModelFlyout(st, uiSt, session, pickerAnchor.Bounds(), c.Zoom(), open.Peek())
								}
								ui.Watch(open.Get, func(bool, bool) { c.Post(update) })
								pickerAnchor.DrawOver(func(*ui.Painter, ui.Rect) { update() })
							}
							renderModelPickerReactive(props, propsMemo)
						})
						ui.Show(func() bool {
							st.domainSignal(settingsDomainSwarm).Get()
							return uiSt.draft.Model != ""
						}, func() {
							followChat := locale.T("setPageTierFollowChat")
							btnClear := ui.ButtonBase().Key("btn-clear-tier-model-" + popKey).
								Label(followChat).
								Style(s.Dynamic(func() s.Attr {
									st := s.Of(
										s.Padding(Space1, Space4),
										s.Radius(RadiusSM),
										s.Background(s.Transparent),
										s.Hover(s.Background(ThemeHover())),
										s.Pressed(s.Scale(buttonPressScale)),
									)
									return s.Of(st, motionPressScale(false))
								}))
							btnClear.OnClick(func() {
								uiSt.draft.Provider = ""
								uiSt.draft.Model = ""
								uiSt.draft.Effort = ""
								uiSt.draft.FastMode = false
								st.publish(settingsDomainSwarm)
							})
							btnClear.Children(func() {
								ui.Text(followChat).
									Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) }))
							})
						})
					})
			})

		// 7. 档位要求多行输入（可选）
		ui.Column().Key("field-system-prompt-" + popKey).
			Style(s.Gap(Space1)).
			Children(func() {
				ui.Text(locale.T("setPageTierRequirementsOpt")).
					Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText())) })).
					Tooltip(settingHint("swarm-tier-requirements"))
				TextField(TextFieldProps{
					Key:         "area-swarm-tier-prompt-" + popKey,
					Value:       promptSig,
					Label:       locale.T("setPageTierRequirements"),
					Placeholder: locale.T("setPageTierRequirementsPlaceholder"),
					Multiline:   true,
					MinLines:    2,
					MaxLines:    5,
					FillWidth:   true,
					OnChange:    func(text string) { uiSt.draft.SystemPrompt = text },
				})
			})

		// 保存校验错误提示
		ui.Show(func() bool {
			st.domainSignal(settingsDomainSwarm).Get()
			return uiSt.saveError != ""
		}, func() {
			ui.Row().Key("row-tier-save-error-"+popKey).
				Style(s.Gap(Space1), s.Align(s.Center)).
				Children(func() {
					ui.Icon(IconOctagonAlert()).
						Style(s.Dynamic(func() s.Attr {
							return s.Of(s.Width(Space4), s.Height(Space4), s.TextColor(ThemeDanger()))
						}))
					ui.Text(func() string {
						st.domainSignal(settingsDomainSwarm).Get()
						return uiSt.saveError
					}).
						Style(s.Dynamic(func() s.Attr { return s.Of(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeDanger()), s.Grow(1)) }))
				})
		})

		// 8. 底部操作区：删除、重置、取消、保存
		ui.Row().Key("actions-tier-"+popKey).
			Style(s.Align(s.Center), s.Justify(s.SpaceBetween)).
			Children(func() {
				if !uiSt.isNew {
					ui.Row().Key("actions-left-"+popKey).Style(s.Gap(Space3), s.Align(s.Center)).Children(func() {
						isDeleteDisabled := func() bool {
							disabled, _ := swarmTierDeleteGuard(st, uiSt.draft.ID, readOnlySig.Get())
							return disabled
						}
						deleteTooltip := func() string {
							_, tip := swarmTierDeleteGuard(st, uiSt.draft.ID, readOnlySig.Get())
							return tip
						}

						btnDelete := ui.ButtonBase().Key("btn-tier-delete-" + popKey).
							Label(locale.T("commonDelete")).
							Tooltip(deleteTooltip).
							Disabled(isDeleteDisabled).
							Style(s.Dynamic(func() s.Attr {
								st.domainSignal(settingsDomainSwarm).Get()
								st.domainSignal(settingsDomainCfg).Get()
								off := isDeleteDisabled()
								st := s.Of(
									s.Padding(Space1, Space4),
									s.Radius(RadiusSM),
									s.Background(s.Transparent),
								)
								if !off {
									st = s.Of(st, s.Hover(s.Background(ThemeDanger().Alpha(0.12))))
									st = s.Of(st, s.Pressed(s.Scale(buttonPressScale)))
									st = s.Of(st, motionPressScale(false))
								}
								return st
							}))
						btnDelete.OnClick(func() {
							if !isDeleteDisabled() {
								uiSt.deleteConfirmID = uiSt.draft.ID
								st.publish(settingsDomainSwarm)
							}
						})
						btnDelete.Children(func() {
							ui.Text(locale.T("commonDelete")).Style(s.Dynamic(func() s.Attr {
								st.domainSignal(settingsDomainSwarm).Get()
								st.domainSignal(settingsDomainCfg).Get()
								textColor := ThemeDanger()
								if isDeleteDisabled() {
									textColor = ThemeSecondaryText().Alpha(0.5)
								}
								return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(textColor))
							}))
						})

						if defaultTier, ok := defaultSwarmTier(uiSt.draft.ID); ok {
							isResetDisabled := func() bool {
								draft := uiSt.draft
								draft.ID = idSig.Get()
								draft.Name = nameSig.Get()
								draft.Description = descSig.Get()
								draft.SystemPrompt = promptSig.Get()
								draft.ReadOnly = readOnlySig.Get()
								draft.SharedWorkspace = sharedSig.Get()
								draft.Interactive = interactiveSig.Get()
								return swarmTierDraftIsDefault(draft, writePathsSig.Get())
							}
							btnReset := ui.ButtonBase().Key("btn-tier-reset-" + popKey).
								Label(locale.T("setPageReset")).
								Tooltip(locale.T("setPageTierRestoreDefaultTip")).
								Disabled(isResetDisabled).
								Style(s.Dynamic(func() s.Attr {
									st.domainSignal(settingsDomainSwarm).Get()
									st.domainSignal(settingsDomainCfg).Get()
									off := isResetDisabled()
									st := s.Of(
										s.Padding(Space1, Space4),
										s.Radius(RadiusSM),
										s.Background(s.Transparent),
									)
									if !off {
										st = s.Of(st, s.Hover(s.Background(ThemeHover())))
										st = s.Of(st, s.Pressed(s.Scale(buttonPressScale)))
										st = s.Of(st, motionPressScale(false))
									}
									return st
								}))
							btnReset.OnClick(func() {
								if !isResetDisabled() {
									uiSt.draft = defaultTier
									uiSt.writePathsText = formatWritePaths(defaultTier.WritePaths)
									uiSt.saveError = ""
									syncFromDraft()
									st.publish(settingsDomainSwarm)
								}
							})
							btnReset.Children(func() {
								ui.Text(locale.T("setPageReset")).Style(s.Dynamic(func() s.Attr {
									st.domainSignal(settingsDomainSwarm).Get()
									st.domainSignal(settingsDomainCfg).Get()
									textColor := ThemeSecondaryText()
									if isResetDisabled() {
										textColor = textColor.Alpha(0.5)
									}
									return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(textColor))
								}))
							})
						}
					})
				} else {
					ui.Box().Key("spacer-delete-" + popKey)
				}

				ui.Row().Key("actions-right-"+popKey).
					Style(s.Gap(Space3), s.Align(s.Center)).
					Children(func() {
						btnCancel := ui.ButtonBase().Key("btn-tier-cancel-" + popKey).
							Label(locale.T("commonCancel")).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(
									s.Padding(Space1, Space4),
									s.Radius(RadiusSM),
									s.Background(ThemeHover()),
									s.Pressed(s.Scale(buttonPressScale)), motionPressScale(false),
								)
							}))
						btnCancel.OnClick(func() {
							disposeSwarmTierEditor(st)
							st.publish(settingsDomainSwarm)
						})
						btnCancel.Children(func() {
							ui.Text(locale.T("commonCancel")).Style(s.Dynamic(func() s.Attr {
								return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()))
							}))
						})

						btnSave := ui.ButtonBase().Key("btn-tier-save-" + popKey).
							Label(locale.T("commonSave")).
							Style(s.Dynamic(func() s.Attr {
								return s.Of(
									s.Padding(Space1, Space4),
									s.Radius(RadiusSM),
									s.Background(ThemeAccent()),
									s.Pressed(s.Scale(buttonPressScale)), motionPressScale(false),
								)
							}))
						btnSave.OnClick(func() {
							uiSt.draft.ID = strings.ToLower(strings.TrimSpace(idSig.Peek()))
							uiSt.draft.Name = nameSig.Peek()
							uiSt.draft.Description = descSig.Peek()
							uiSt.draft.SystemPrompt = promptSig.Peek()
							uiSt.draft.ReadOnly = readOnlySig.Peek()
							uiSt.draft.SharedWorkspace = sharedSig.Peek()
							uiSt.draft.Interactive = interactiveSig.Peek()
							uiSt.writePathsText = writePathsSig.Peek()
							if uiSt.draft.ReadOnly {
								uiSt.draft.WritePaths = nil
								uiSt.draft.SharedWorkspace = false
								uiSt.draft.Interactive = false
							} else {
								uiSt.draft.WritePaths = parseWritePaths(uiSt.writePathsText)
							}
							if saveTier(st, uiSt.draft, uiSt.isNew, &uiSt.saveError) {
								disposeSwarmTierEditor(st)
							}
							st.publish(settingsDomainSwarm)
						})
						btnSave.Children(func() {
							ui.Text(locale.T("commonSave")).Style(s.Dynamic(func() s.Attr {
								return s.Of(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeOnAccent()))
							}))
						})
					})
			})
	})

	ui.DynamicOn(func() string {
		st.domainSignal(settingsDomainSwarm).Get()
		if !uiSt.isNew && uiSt.deleteConfirmID != "" && uiSt.deleteConfirmID == uiSt.draft.ID {
			return uiSt.deleteConfirmID
		}
		return ""
	}, func(confirmID string) {
		if confirmID == "" {
			modalDragReset("modal-drag-swarm-tier-delete")
			return
		}
		openSig := ui.NewSignal(true)
		tierLabel := strings.TrimSpace(uiSt.draft.Name)
		if tierLabel == "" {
			tierLabel = uiSt.draft.ID
		}
		RenderConfirmDialog(ConfirmDialog{
			Key:          "modal-drag-swarm-tier-delete",
			Open:         openSig,
			Tone:         ConfirmDanger,
			Title:        locale.T("setPageTierDeleteConfirmTitle", "tier", tierLabel),
			Body:         locale.T("setPageTierDeleteConfirmBody"),
			ConfirmLabel: locale.T("commonDelete"),
			ConfirmA11y:  locale.T("setPageTierConfirmDeleteA11y"),
			CancelLabel:  locale.T("commonCancel"),
			CancelA11y:   locale.T("setPageTierCancelDeleteA11y"),
			OnConfirm: func() {
				openSig.Set(false)
				id := uiSt.deleteConfirmID
				uiSt.deleteConfirmID = ""
				if !deleteTier(st, id) {
					uiSt.saveError = locale.T("setPageTierDeleteErrKeepWritable")
				}
				st.publish(settingsDomainSwarm)
			},
			OnCancel: func() {
				openSig.Set(false)
				uiSt.deleteConfirmID = ""
				st.publish(settingsDomainSwarm)
			},
		})
	})
}

// renderSwarmTierRow 渲染单个 Bee 档位条目。
func renderSwarmTierRow(st *SettingsState, uiSt *swarmTiersUIState, tier config.SwarmTier, providers []ProviderInfo) {
	st.bindUI(ui.Current())
	popKey := "edit-" + tier.ID
	rowBtn := ui.ButtonBase().Key("row-swarm-tier-" + tier.ID).
		Label(tier.Name).
		Style(s.Dynamic(func() s.Attr {
			return s.Of(
				s.Padding(settingsRowPadY, settingsRowPadX),
				s.Radius(RadiusSM),
				s.Grow(1),
				s.Background(s.Transparent),
				s.Hover(s.Background(ThemeHover())),
			)
		}))
	rowBtn.OnClick(func() {
		openSwarmTierEditor(st, uiSt, rowBtn, popKey, tier)
	})
	rowBtn.DrawOver(func(*ui.Painter, ui.Rect) {
		updateSwarmTierEditorAnchor(st, rowBtn, popKey)
	})

	rowBtn.Children(func() {
		ui.Row().Key("row-swarm-tier-content-"+tier.ID).
			Style(s.Gap(Space4), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Grow(1)).
			Children(func() {
				// 左侧列：Chip + ID + 只读标签，下方为用途说明
				ui.Column().Key("col-swarm-tier-left-"+tier.ID).
					Style(s.Gap(Space1), s.Grow(1), s.MinWidth(0)).
					Children(func() {
						ui.Row().Key("row-swarm-tier-top-"+tier.ID).
							Style(s.Gap(Space3), s.Align(s.Center)).
							Children(func() {
								renderSwarmTierChip("chip-"+tier.ID, tier.Name, tier.ID, tier.ReadOnly)
								ui.Text(tier.ID).
									Style(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeSecondaryText()))
								if config.BuiltinTierCustomized(tier) {
									cust := locale.T("setPageTierCustomized")
									ui.Box().Key("tier-customized-"+tier.ID).
										Style(s.Width(Space2), s.Height(Space2), s.Radius(RadiusPill), s.Background(ThemeAccent()), s.NoShrink(true)).Label(cust).Tooltip(cust)
								}
								if tier.ReadOnly {
									ui.Text(locale.T("setPageTierReadOnlyBadge")).
										Style(s.FontSize(uiFont(TypeCaption)), s.TextColor(ThemeSecondaryText()), s.Padding(Hairline, Space1), s.Radius(RadiusXS), s.Background(ThemeOverlay(0.08)))
								}
							})
						if tier.Description != "" {
							ui.Text(tier.Description).
								Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemeSecondaryText()), s.SingleLine(true))
						}
					})

				// 右侧列：模型胶囊
				if tier.Provider == "" && tier.Model == "" {
					ui.Row().Key("tier-capsule-"+tier.ID).
						Style(s.Padding(Space1, Space3), s.Radius(RadiusMD), s.BorderWidth(Hairline), s.BorderColor(ThemeBorder().Alpha(0.4)), s.Align(s.Center), s.NoShrink(true)).
						Children(func() {
							ui.Text(locale.T("setPageTierFollowChatBee")).
								Style(s.FontSize(uiFont(TypeFootnote)), s.Italic(true), s.TextColor(ThemeSecondaryText()))
						})
				} else {
					ui.Row().Key("tier-capsule-"+tier.ID).
						Style(s.Padding(Space1, Space3), s.Radius(RadiusMD), s.BorderWidth(Hairline), s.BorderColor(ThemeBorder()), s.Align(s.Center), s.Gap(Space2), s.NoShrink(true)).
						Children(func() {
							renderProviderIcon(tier.Provider, 14)
							txt := swarmModelCapsuleText(providers, tier.Provider, tier.Model, tier.Effort, tier.FastMode)
							ui.Text(txt).
								Style(s.FontSize(uiFont(TypeFootnote)), s.TextColor(ThemePrimaryText()))
						})
				}
			})
	})
}
