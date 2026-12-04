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
		return false
	}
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
		return false
	}
	disposeSwarmTierEditorIfEditing(st, id)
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
	card := ui.Column().Key("swarm-tier-editor-card-" + popKey).
		Style(ui.Style{Width: s.Fill, Padding: s.Pad(
			Space4, Space5), Gap: Space4, Background: ThemeSurface(), Radius: RadiusMD})
	card.Children(func() {
		formTitle := locale.T("setPageTierEditTitle")
		if uiSt.isNew {
			formTitle = locale.T("setPageTierAddTitle")
		}
		// 标题按顶边对齐：按文本查找时取到的是单个字形行高的矩形，胶囊定位与滚动
		// 都要求它从弹层顶边开始。
		ui.Row().Key("swarm-tier-editor-bee-" + popKey).
			Style(ui.Style{Align: s.Start}).
			Children(func() {
				ui.Text(formTitle).
					Style(ui.Style{FontSize: uiFont(TypeProse), FontWeight: 600, TextColor: ThemePrimaryText()})
			})

		// 1. ID 字段（新建时可编辑，仅支持小写字母与数字）
		ui.Column().Key("field-tier-id-" + popKey).
			Style(ui.Style{Gap: Space1}).
			Children(func() {
				ui.Text(locale.T("setPageTierID")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				TextField(TextFieldProps{
					Key: "swarm-tier-id-" + popKey + "-input", Value: &uiSt.draft.ID,
					Label: locale.T("setPageTierEditID"), Placeholder: locale.T("setPageTierIDPlaceholder"),
					Disabled: !uiSt.isNew, FillWidth: true,
					OnChange: func(text string) { uiSt.draft.ID = strings.ToLower(strings.TrimSpace(text)) },
				})
			})

		// 2. 名称
		ui.Column().Key("field-tier-name-" + popKey).
			Style(ui.Style{Gap: Space1}).
			Children(func() {
				ui.Text(locale.T("setPageTierName")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
				TextField(TextFieldProps{
					Key: "swarm-tier-name-" + popKey + "-input", Value: &uiSt.draft.Name,
					Label: locale.T("setPageTierEditName"), Placeholder: locale.T("setPageTierNamePlaceholder"), FillWidth: true,
				})
			})

		// 3. 用途说明（多行，此文本用于指引 Lead 决策）
		ui.Column().Key("field-tier-desc-" + popKey).
			Style(ui.Style{Gap: Space1}).
			Children(func() {
				ui.Text(locale.T("setPageTierPurpose")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()}).
					Tooltip(settingHint("swarm-tier-purpose"))
				TextField(TextFieldProps{
					Key:         "area-swarm-tier-desc-" + popKey,
					Value:       &uiSt.draft.Description,
					Label:       locale.T("setPageTierPurpose"),
					Placeholder: locale.T("setPageTierPurposePlaceholder"),
					Multiline:   true,
					MinLines:    2,
					MaxLines:    5,
					FillWidth:   true,
				})
			})

		// 4. 只读 switch
		ui.Row().Key("row-swarm-tier-readonly-" + popKey).
			Style(ui.Style{Align: s.Center, Justify: s.SpaceBetween}).
			Children(func() {
				readOnlyTitle := locale.T("setPageTierReadOnly")
				ui.Text(readOnlyTitle).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()}).
					Tooltip(locale.T("setPageTierReadOnlyTip"))
				toggleFunc(func(*SettingsState) (bool, bool) {
					return uiSt.draft.ReadOnly, false
				}, func(_ *SettingsState, on bool) {
					uiSt.draft.ReadOnly = on
				}).render(st, setting{ID: "swarm-tier-readonly-" + popKey, Title: readOnlyTitle})
			})

		// 4.1 共享工作区与写入白名单（只读档没有写权限，不渲染）
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if !uiSt.draft.ReadOnly {
			ui.Row().Key("row-swarm-tier-shared-workspace-" + popKey).
				Style(ui.Style{Align: s.Center, Justify: s.SpaceBetween}).
				Children(func() {
					sharedTitle := locale.T("setPageTierSharedWorkspace")
					ui.Text(sharedTitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()}).
						Tooltip(locale.T("setPageTierSharedWorkspaceTip"))
					toggleFunc(func(*SettingsState) (bool, bool) {
						return uiSt.draft.SharedWorkspace, false
					}, func(_ *SettingsState, on bool) {
						uiSt.draft.SharedWorkspace = on
					}).render(st, setting{ID: "swarm-tier-shared-workspace-" + popKey, Title: sharedTitle})
				})

			ui.Row().Key("row-swarm-tier-interactive-" + popKey).
				Style(ui.Style{Align: s.Center, Justify: s.SpaceBetween}).
				Children(func() {
					interactiveTitle := locale.T("setPageTierInteractive")
					ui.Text(interactiveTitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()}).
						Tooltip(locale.T("setPageTierInteractiveTip"))
					toggleFunc(func(*SettingsState) (bool, bool) {
						return uiSt.draft.Interactive, false
					}, func(_ *SettingsState, on bool) {
						uiSt.draft.Interactive = on
					}).render(st, setting{ID: "swarm-tier-interactive-" + popKey, Title: interactiveTitle})
				})

			ui.Column().Key("sec-tier-writepaths-" + popKey).
				Style(ui.Style{Gap: Space1}).
				Children(func() {
					writePathsTitle := locale.T("setPageTierWritePaths")
					ui.Text(writePathsTitle).
						Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()}).
						Tooltip(settingHint("swarm-tier-write-allow"))
					TextField(TextFieldProps{
						Key:         "area-swarm-tier-writepaths-" + popKey,
						Value:       &uiSt.writePathsText,
						Label:       writePathsTitle,
						Placeholder: locale.T("setPageTierWritePathsPlaceholder"),
						Multiline:   true,
						MinLines:    2,
						MaxLines:    5,
						Disabled:    uiSt.draft.SharedWorkspace,
						FillWidth:   true,
					})
				})
		}

		// 5. 模型配置
		ui.Column().Key("sec-tier-model-" + popKey).
			Style(ui.Style{Gap: Space2}).
			Children(func() {
				ui.Text(locale.T("setPageTierModelConfig")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 600, TextColor: ThemePrimaryText()}).
					Tooltip(settingHint("swarm-tier-model"))

				tierSel := ModelSelection{
					Provider: uiSt.draft.Provider,
					Model:    uiSt.draft.Model,
					Effort:   uiSt.draft.Effort,
					Fast:     uiSt.draft.FastMode,
				}
				ui.Row().Key("row-tier-capsule-" + popKey).
					Label("tier-model-capsule").
					Style(ui.Style{Align: s.Center, Gap: Space3}).
					Children(func() {
						catalog := settingsModelPickerCatalog(st)
						props := swarmTierModelProps(st, uiSt, popKey, catalog)
						if uiSt.editor != nil {
							session := uiSt.editor
							props.NativeMenu = func(bounds ui.Rect, zoom float32, open bool) {
								updateSwarmTierModelFlyout(st, uiSt, session, bounds, zoom, open)
							}
						}
						renderModelPicker(catalog.apply(props))

						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if !swarmEmptySelection(tierSel) {
							followChat := locale.T("setPageTierFollowChat")
							btnClear := ui.ButtonBase().Key("btn-clear-tier-model-" + popKey).
								Label(followChat).
								Style(ui.Style{Padding: s.Pad(Space1, Space4), Radius: RadiusSM, Background: s.Transparent})
							{
								// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
								scale := motionPressScale(btnClear, "button-press-scale", btnClear.Pressed())
								// TODO(mygo 1.0): transforms are Style's Pose in 1.0 (s.Pose{…}), animated with Style.Transition
								btnClear.Scale(scale, scale)
							}
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if btnClear.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								btnClear.Background(ThemeHover())
							}
							// TODO(mygo 1.0): this handler changes uiSt.draft.Provider, uiSt.draft.Model, uiSt.draft.Effort, uiSt.draft.FastMode, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
							btnClear.OnClick(func() {
								uiSt.draft.Provider = ""
								uiSt.draft.Model = ""
								uiSt.draft.Effort = ""
								uiSt.draft.FastMode = false
								st.invalidate()
							})
							btnClear.Children(func() {
								ui.Text(followChat).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
							})
						}
					})
			})

		// 7. 档位要求多行输入（可选）
		ui.Column().Key("field-system-prompt-" + popKey).
			Style(ui.Style{Gap: Space1}).
			Children(func() {
				ui.Text(locale.T("setPageTierRequirementsOpt")).
					Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()}).
					Tooltip(settingHint("swarm-tier-requirements"))
				TextField(TextFieldProps{
					Key:         "area-swarm-tier-prompt-" + popKey,
					Value:       &uiSt.draft.SystemPrompt,
					Label:       locale.T("setPageTierRequirements"),
					Placeholder: locale.T("setPageTierRequirementsPlaceholder"),
					Multiline:   true,
					MinLines:    2,
					MaxLines:    5,
					FillWidth:   true,
				})
			})

		// 保存校验错误提示
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if uiSt.saveError != "" {
			ui.Row().Key("row-tier-save-error-" + popKey).
				Style(ui.Style{Gap: Space1, Align: s.Center}).
				Children(func() {
					ui.Icon(IconOctagonAlert()).
						Style(ui.Style{Width: s.Px(Space4), Height: s.Px(Space4), TextColor: ThemeDanger()})
					ui.Text(uiSt.saveError).
						Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeDanger(), Grow: 1})
				})
		}

		// 8. 底部操作区：删除、重置、取消、保存
		ui.Row().Key("actions-tier-" + popKey).
			Style(ui.Style{Align: s.Center, Justify: s.SpaceBetween}).
			Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !uiSt.isNew {
					ui.Row().Key("actions-left-" + popKey).Style(ui.Style{Gap: Space3, Align: s.Center}).Children(func() {
						deleteDisabled, deleteTooltip := swarmTierDeleteGuard(st, uiSt.draft.ID, uiSt.draft.ReadOnly)

						btnDelete := ui.ButtonBase().Key("btn-tier-delete-" + popKey).
							Label(locale.T("commonDelete")).
							Tooltip(deleteTooltip).
							Disabled(deleteDisabled).
							Style(ui.Style{Padding: s.Pad(Space1, Space4), Radius: RadiusSM, Background: s.Transparent})
						{
							// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
							scale := motionPressScale(btnDelete, "button-press-scale", !deleteDisabled && btnDelete.Pressed())
							btnDelete.Scale(scale, scale)
						}
						// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
						if !deleteDisabled && btnDelete.Hovered() {
							// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
							btnDelete.Background(ThemeDanger().Alpha(0.12))
						}
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						if (!deleteDisabled) && btnDelete.Clicked() {
							uiSt.deleteConfirmID = uiSt.draft.ID
							st.invalidate()
						}
						btnDelete.Children(func() {
							textColor := ThemeDanger()
							if deleteDisabled {
								textColor = ThemeSecondaryText().Alpha(0.5)
							}
							ui.Text(locale.T("commonDelete")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: textColor})
						})

						if defaultTier, ok := defaultSwarmTier(uiSt.draft.ID); ok {
							resetDisabled := swarmTierDraftIsDefault(uiSt.draft, uiSt.writePathsText)
							btnReset := ui.ButtonBase().Key("btn-tier-reset-" + popKey).
								Label(locale.T("setPageReset")).
								Tooltip(locale.T("setPageTierRestoreDefaultTip")).
								Disabled(resetDisabled).
								Style(ui.Style{Padding: s.Pad(Space1, Space4), Radius: RadiusSM, Background: s.Transparent})
							{
								// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
								scale := motionPressScale(btnReset, "button-press-scale", !resetDisabled && btnReset.Pressed())
								btnReset.Scale(scale, scale)
							}
							// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
							if !resetDisabled && btnReset.Hovered() {
								// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
								btnReset.Background(ThemeHover())
							}
							// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
							if !resetDisabled && btnReset.Clicked() {
								uiSt.draft = defaultTier
								uiSt.writePathsText = formatWritePaths(defaultTier.WritePaths)
								uiSt.saveError = ""
								st.invalidate()
							}
							btnReset.Children(func() {
								textColor := ThemeSecondaryText()
								if resetDisabled {
									textColor = textColor.Alpha(0.5)
								}
								ui.Text(locale.T("setPageReset")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: textColor})
							})
						}
					})
				} else {
					ui.Box().Key("spacer-delete-" + popKey)
				}

				ui.Row().Key("actions-right-" + popKey).
					Style(ui.Style{Gap: Space3, Align: s.Center}).
					Children(func() {
						btnCancel := ui.ButtonBase().Key("btn-tier-cancel-" + popKey).
							Label(locale.T("commonCancel")).
							Style(ui.Style{Padding: s.Pad(Space1, Space4), Radius: RadiusSM, Background: ThemeHover()})
						{
							// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
							scale := motionPressScale(btnCancel, "button-press-scale", btnCancel.Pressed())
							btnCancel.Scale(scale, scale)
						}
						btnCancel.OnClick(func() {
							disposeSwarmTierEditor(st)
							st.invalidate()
						})
						btnCancel.Children(func() {
							ui.Text(locale.T("commonCancel")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
						})

						btnSave := ui.ButtonBase().Key("btn-tier-save-" + popKey).
							Label(locale.T("commonSave")).
							Style(ui.Style{Padding: s.Pad(Space1, Space4), Radius: RadiusSM, Background: ThemeAccent()})
						{
							// TODO(mygo 1.0): Pressed() is gone: style the press with Style's Pressed, or use .OnPointer
							scale := motionPressScale(btnSave, "button-press-scale", btnSave.Pressed())
							btnSave.Scale(scale, scale)
						}
						// TODO(mygo 1.0): this handler changes uiSt.draft.ID, uiSt.draft.WritePaths, uiSt.draft.SharedWorkspace, uiSt.draft.Interactive, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
						btnSave.OnClick(func() {
							uiSt.draft.ID = strings.ToLower(strings.TrimSpace(uiSt.draft.ID))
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
							st.invalidate()
						})
						btnSave.Children(func() {
							ui.Text(locale.T("commonSave")).Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeOnAccent()})
						})
					})
			})
	})

	confirmOpen := !uiSt.isNew && uiSt.deleteConfirmID != "" && uiSt.deleteConfirmID == uiSt.draft.ID
	tierLabel := strings.TrimSpace(uiSt.draft.Name)
	if tierLabel == "" {
		tierLabel = uiSt.draft.ID
	}
	RenderConfirmDialog(ConfirmDialog{
		Key:          "modal-drag-swarm-tier-delete",
		Open:         confirmOpen,
		Tone:         ConfirmDanger,
		Title:        locale.T("setPageTierDeleteConfirmTitle", "tier", tierLabel),
		Body:         locale.T("setPageTierDeleteConfirmBody"),
		ConfirmLabel: locale.T("commonDelete"),
		ConfirmA11y:  locale.T("setPageTierConfirmDeleteA11y"),
		CancelLabel:  locale.T("commonCancel"),
		CancelA11y:   locale.T("setPageTierCancelDeleteA11y"),
		OnConfirm: func() {
			id := uiSt.deleteConfirmID
			uiSt.deleteConfirmID = ""
			if !deleteTier(st, id) {
				uiSt.saveError = locale.T("setPageTierDeleteErrKeepWritable")
			}
			st.invalidate()
		},
		OnCancel: func() {
			uiSt.deleteConfirmID = ""
			st.invalidate()
		},
	})
}

// renderSwarmTierRow 渲染单个 Bee 档位条目。
func renderSwarmTierRow(st *SettingsState, uiSt *swarmTiersUIState, tier config.SwarmTier, providers []ProviderInfo) {
	popKey := "edit-" + tier.ID
	rowBtn := ui.ButtonBase().Key("row-swarm-tier-" + tier.ID).
		Label(tier.Name).
		Style(ui.Style{Padding: s.Pad(settingsRowPadY, settingsRowPadX), Radius: RadiusSM, Grow: 1})
	// TODO(mygo 1.0): Hovered() is gone: style the hover with Style's Hover, or follow it with .OnHover(func(in bool) { … })
	if rowBtn.Hovered() {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		rowBtn.Background(ThemeHover())
	} else {
		// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
		rowBtn.Background(s.Transparent)
	}
	rowBtn.OnClick(func() {
		openSwarmTierEditor(st, uiSt, rowBtn, popKey, tier)
	})
	updateSwarmTierEditorAnchor(st, rowBtn, popKey)

	rowBtn.Children(func() {
		ui.Row().Key("row-swarm-tier-content-" + tier.ID).
			Style(ui.Style{Gap: Space4, Align: s.Center, Justify: s.SpaceBetween, Grow: 1}).
			Children(func() {
				// 左侧列：Chip + ID + 只读标签，下方为用途说明
				// TODO(mygo 1.0): .Shrink is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
				ui.Column().Key("col-swarm-tier-left-" + tier.ID).
					Style(ui.Style{Gap: Space1, Grow: 1, MinWidth: s.Px(

						0)}).
					Shrink(1).
					Children(func() {
						ui.Row().Key("row-swarm-tier-top-" + tier.ID).
							Style(ui.Style{Gap: Space3, Align: s.Center}).
							Children(func() {
								renderSwarmTierChip("chip-"+tier.ID, tier.Name, tier.ID, tier.ReadOnly)
								ui.Text(tier.ID).
									Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if config.BuiltinTierCustomized(tier) {
									cust := locale.T("setPageTierCustomized")
									ui.Box().Key("tier-customized-" + tier.ID).
										Style(ui.Style{Width: s.Px(Space2), Height: s.Px(Space2), Radius: RadiusPill, Background: ThemeAccent(), NoShrink: true}).Label(cust).Tooltip(cust)
								}
								// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
								if tier.ReadOnly {
									ui.Text(locale.T("setPageTierReadOnlyBadge")).
										Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText(), Padding: s.Pad(

											Hairline, Space1), Radius: RadiusXS, Background: ThemeOverlay(0.08)})
								}
							})
						// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						if tier.Description != "" {
							ui.Text(tier.Description).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText(), MaxLines: 1})
						}
					})

				// 右侧列：模型胶囊
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if tier.Provider == "" && tier.Model == "" {
					ui.Row().Key("tier-capsule-" + tier.ID).
						Style(ui.Style{Padding: s.Pad(Space1, Space3), Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder().Alpha(0.4), Align: s.Center, NoShrink: true}).
						Children(func() {
							ui.Text(locale.T("setPageTierFollowChatBee")).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), Italic: true, TextColor: ThemeSecondaryText()})
						})
				} else {
					ui.Row().Key("tier-capsule-" + tier.ID).
						Style(ui.Style{Padding: s.Pad(Space1, Space3), Radius: RadiusMD, BorderWidth: Hairline, BorderColor: ThemeBorder(), Align: s.Center, Gap: Space2, NoShrink: true}).
						Children(func() {
							renderProviderIcon(tier.Provider, 14)
							txt := swarmModelCapsuleText(providers, tier.Provider, tier.Model, tier.Effort, tier.FastMode)
							ui.Text(txt).
								Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemePrimaryText()})
						})
				}
			})
	})
}
