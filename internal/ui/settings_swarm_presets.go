package mcodeui

// Swarm 预设组合（Swarm Preset）：预置的主代理 / 子代理模型搭配，用户一键添加为 Swarm 组合。
//
// 外部 Provider（DeepSeek、Z.ai、Cursor、Meta 等）已原生接入；
// 预设组合仍全部列出，当对应 Provider 未启用或未配置时判定为 Waiting。

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

// swarmPreset 表示单个 Swarm 协同配对预设组合。
type swarmPreset struct {
	ID          string
	Title       string
	SummaryFunc func() string
	Pair        config.SwarmPair // 模板配置，ID 必须为空
}

// swarmPresetState 表示预设组合在当前系统环境下的就绪状态。
type swarmPresetState struct {
	Preset  swarmPreset
	Ready   bool
	Missing []string
	Added   bool
}

func swarmStringPtr(s string) *string {
	return &s
}

// swarmPresets 包含所有推荐的 Swarm 协同预设组合列表。
var swarmPresets = []swarmPreset{
	{
		ID:          "claude-fable-opus",
		Title:       "Fable 5.2 leads Opus 5.5",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary01") },
		Pair: config.SwarmPair{
			Name:           "Fable 5.2 leads Opus 5.5",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Fable",
			WorkerProvider: config.ProviderClaude,
			WorkerModel:    "Opus",
		},
	},
	{
		ID:          "claude-opus-gemini-hydrogen",
		Title:       "Opus 5.5 leads Gemini 4 Hydrogen",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary02") },
		Pair: config.SwarmPair{
			Name:           "Opus 5.5 leads Gemini 4 Hydrogen",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Opus",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderAgy,
			WorkerModel:    "Hydrogen",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "claude-opus-haiku",
		Title:       "Opus 5.5 leads Haiku 5.5",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary03") },
		Pair: config.SwarmPair{
			Name:           "Opus 5.5 leads Haiku 5.5",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Opus",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderClaude,
			WorkerModel:    "Haiku",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "claude-opus-deepseek",
		Title:       "Opus 5.5 leads DeepSeek V4.1 Flash",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary04") },
		Pair: config.SwarmPair{
			Name:           "Opus 5.5 leads DeepSeek V4.1 Flash",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Opus",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: "deepseek",
			WorkerModel:    "deepseek-flash",
			WorkerEffort:   swarmStringPtr("high"),
		},
	},
	{
		ID:          "claude-opus-glm",
		Title:       "Opus 5.5 leads GLM-5.4",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary05") },
		Pair: config.SwarmPair{
			Name:           "Opus 5.5 leads GLM-5.4",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Opus",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: "zai",
			WorkerModel:    "GLM",
			WorkerEffort:   swarmStringPtr("high"),
		},
	},
	{
		ID:          "claude-fable-composer",
		Title:       "Fable 5.2 leads Composer 2.5",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary06") },
		Pair: config.SwarmPair{
			Name:           "Fable 5.2 leads Composer 2.5",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Fable",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: "cursor",
			WorkerModel:    "Composer",
		},
	},
	{
		ID:          "astra-spark",
		Title:       "Astra 6.2 leads Muse Spark 1.3 Contributor",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary07") },
		Pair: config.SwarmPair{
			Name:           "Astra 6.2 leads Muse Spark 1.3 Contributor",
			LeadProvider:   config.ProviderCodex,
			LeadModel:      "Astra",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: "meta",
			WorkerModel:    "Contributor",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "astra-terra",
		Title:       "Astra 6.2 leads Terra 6.1",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary08") },
		Pair: config.SwarmPair{
			Name:           "Astra 6.2 leads Terra 6.1",
			LeadProvider:   config.ProviderCodex,
			LeadModel:      "Astra",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderCodex,
			WorkerModel:    "Terra",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "astra-sol",
		Title:       "Astra 6.2 leads Sol 6.2",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary09") },
		Pair: config.SwarmPair{
			Name:           "Astra 6.2 leads Sol 6.2",
			LeadProvider:   config.ProviderCodex,
			LeadModel:      "Astra",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderCodex,
			WorkerModel:    "Sol",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "sol-luna",
		Title:       "Sol 6.2 leads Luna 6",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary10") },
		Pair: config.SwarmPair{
			Name:           "Sol 6.2 leads Luna 6",
			LeadProvider:   config.ProviderCodex,
			LeadModel:      "Sol",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderCodex,
			WorkerModel:    "Luna",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "astra-astra",
		Title:       "Astra 6.2 high, Astra 6.2 medium",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary11") },
		Pair: config.SwarmPair{
			Name:           "Astra 6.2 high, Astra 6.2 medium",
			LeadProvider:   config.ProviderCodex,
			LeadModel:      "Astra",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderCodex,
			WorkerModel:    "Astra",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "claude-opus-opus",
		Title:       "Opus 5.5 max, Opus 5.5 medium",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary12") },
		Pair: config.SwarmPair{
			Name:           "Opus 5.5 max, Opus 5.5 medium",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Opus",
			LeadEffort:     swarmStringPtr("max"),
			WorkerProvider: config.ProviderClaude,
			WorkerModel:    "Opus",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "claude-fable-fable",
		Title:       "Fable 5.2 high, Fable 5.2 medium",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary13") },
		Pair: config.SwarmPair{
			Name:           "Fable 5.2 high, Fable 5.2 medium",
			LeadProvider:   config.ProviderClaude,
			LeadModel:      "Fable",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderClaude,
			WorkerModel:    "Fable",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
	{
		ID:          "gemini-carbon-hydrogen",
		Title:       "Gemini 4 Carbon leads Gemini 4 Hydrogen",
		SummaryFunc: func() string { return locale.T("setPageSwarmPresetSummary14") },
		Pair: config.SwarmPair{
			Name:           "Gemini 4 Carbon leads Gemini 4 Hydrogen",
			LeadProvider:   config.ProviderAgy,
			LeadModel:      "Carbon",
			LeadEffort:     swarmStringPtr("high"),
			WorkerProvider: config.ProviderAgy,
			WorkerModel:    "Hydrogen",
			WorkerEffort:   swarmStringPtr("medium"),
		},
	},
}

// missingProviderDesc 根据 Provider ID 返回缺项说明文案。
func missingProviderDesc(providerID string) string {
	switch providerID {
	case config.ProviderCodex:
		return locale.T("setPageSwarmNeedCodex")
	case config.ProviderClaude:
		return locale.T("setPageSwarmNeedClaude")
	case config.ProviderAgy:
		return locale.T("setPageSwarmNeedAgy")
	case "deepseek":
		return locale.T("setPageSwarmNeedDeepSeek")
	case "zai":
		return locale.T("setPageSwarmNeedZai")
	case "cursor":
		return locale.T("setPageSwarmNeedCursor")
	case "meta":
		return locale.T("setPageSwarmNeedMeta")
	default:
		return locale.T("setPageSwarmUnsupportedProvider", "provider", providerID)
	}
}

// findProviderInfo 在列表中按 ID 查找提供方信息（大小写不敏感匹配）。
func findProviderInfo(providers []ProviderInfo, id string) (ProviderInfo, bool) {
	for _, p := range providers {
		if p.ID == id || strings.EqualFold(p.ID, id) {
			return p, true
		}
	}
	return ProviderInfo{}, false
}

var swarmModelVersion = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)?`)

// 预设组合按模型家族查找，优先名称片段，再取最新版本；同版本保留目录顺序。
func resolveSwarmPresetModel(models []ModelInfo, target string) (ModelInfo, bool) {
	var best ModelInfo
	bestVersion := -1.0
	found := false
	lowerTarget := strings.ToLower(target)
	for _, model := range models {
		if !strings.Contains(strings.ToLower(model.ID), lowerTarget) &&
			!strings.Contains(strings.ToLower(model.Name), lowerTarget) {
			continue
		}
		version := -1.0
		if raw := swarmModelVersion.FindString(model.Name); raw != "" {
			version, _ = strconv.ParseFloat(raw, 64)
		}
		if !found || version > bestVersion {
			best, bestVersion, found = model, version, true
		}
	}
	return best, found
}

func swarmPresetEffort(wanted *string, model ModelInfo) *string {
	if wanted != nil {
		for _, effort := range model.Efforts {
			if effort == *wanted {
				return swarmStringPtr(effort)
			}
		}
	}
	return nil
}

// appendMissingUnique 追加不重复的缺失说明条目。
func appendMissingUnique(list []string, item string) []string {
	for _, s := range list {
		if s == item {
			return list
		}
	}
	return append(list, item)
}

// isSwarmPairAdded 检查现有配对中是否已有相同的主导与工作方提供方与模型。
func isSwarmPairAdded(target config.SwarmPair, existing []config.SwarmPair) bool {
	for _, p := range existing {
		if p.LeadProvider == target.LeadProvider &&
			p.LeadModel == target.LeadModel &&
			swarmWorkerProvider(p) == swarmWorkerProvider(target) &&
			p.WorkerModel == target.WorkerModel {
			return true
		}
	}
	return false
}

func swarmWorkerProvider(pair config.SwarmPair) string {
	if pair.WorkerProvider == "" {
		return pair.LeadProvider
	}
	return pair.WorkerProvider
}

// evaluateSwarmPresets 根据当前已就绪的提供方列表与已有配对，评估所有预设组合的就绪与缺项状态。
func evaluateSwarmPresets(providers []ProviderInfo, existing []config.SwarmPair) []swarmPresetState {
	states := make([]swarmPresetState, 0, len(swarmPresets))

	for _, preset := range swarmPresets {
		var missing []string

		resolveSide := func(providerID string, modelID *string, effort **string) {
			provider, found := findProviderInfo(providers, providerID)
			if !found || !provider.Available {
				missing = appendMissingUnique(missing, missingProviderDesc(providerID))
				return
			}
			model, found := resolveSwarmPresetModel(provider.Models, *modelID)
			if !found {
				missing = appendMissingUnique(missing, locale.T("setPageSwarmMissingModel", "model", *modelID))
				return
			}
			*modelID = model.ID
			*effort = swarmPresetEffort(*effort, model)
		}
		resolveSide(preset.Pair.LeadProvider, &preset.Pair.LeadModel, &preset.Pair.LeadEffort)
		resolveSide(swarmWorkerProvider(preset.Pair), &preset.Pair.WorkerModel, &preset.Pair.WorkerEffort)

		ready := len(missing) == 0
		added := isSwarmPairAdded(preset.Pair, existing)

		states = append(states, swarmPresetState{
			Preset:  preset,
			Ready:   ready,
			Missing: missing,
			Added:   added,
		})
	}

	return states
}

// addSwarmPreset 复制预设组合模板并深拷贝 effort 指针后持久化追加到设置中。
func addSwarmPreset(st *SettingsState, r swarmPreset) config.SwarmPair {
	pair := r.Pair
	pair.ID = ""
	if r.Pair.LeadEffort != nil {
		v := *r.Pair.LeadEffort
		pair.LeadEffort = &v
	}
	if r.Pair.WorkerEffort != nil {
		v := *r.Pair.WorkerEffort
		pair.WorkerEffort = &v
	}

	st.mu.Lock()
	st.cfgMu.Lock()
	added := st.cfg.Orchestration.AddPair(pair)
	st.cfgMu.Unlock()
	st.save()
	st.mu.Unlock()

	return added
}

// renderPresetBadge 渲染预设组合项状态胶囊标签。
func renderPresetBadge(key string, text string, textColor style.Color, bgColor style.Color) {
	ui.Box().Key(key).
		Style(ui.Style{Padding: style.Pad(Space0, Space2), Radius: RadiusXS, Background: bgColor}).
		Children(func() {
			ui.Text(text).
				Style(ui.Style{FontSize: uiFont(TypeCaption), FontWeight: 500, TextColor: textColor})
		})
}

// renderSwarmPresetsPanel 渲染 Swarm 预设组合入口按钮及弹层面板。
func renderSwarmPresetsPanel(st *SettingsState, providers []ProviderInfo) {
	c := ui.Current()
	uiSt := getSwarmUIState(st)
	trigger := ui.ButtonBase().Key("swarm-preset-trigger-btn").
		Label(locale.T("setPageSwarmPresets")).
		Style(ui.Style{Padding: style.Pad(settingsBadgePadY, settingsCompactPadX), Radius: RadiusSM, Background: ThemeOverlay(0.08)})

	// TODO(mygo 1.0): this handler changes uiSt.presetOpen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	trigger.OnClick(func() {
		uiSt.presetOpen = !uiSt.presetOpen
	})

	trigger.Children(func() {
		ui.Row().Key("swarm-preset-trigger-row").Style(ui.Style{Gap: Space2, Align: style.Center}).Children(func() {
			ui.Text(locale.T("setPageSwarmPresets")).
				Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemePrimaryText()})
		})
	})

	// TODO(mygo 1.0): c.Services is not in 1.0's *ui.Context
	host := c.Services()
	native := flyoutHostWindow(host) != nil
	background := ThemeSurface()
	closePreset := func() {
		uiSt.presetOpen = false
		closeAppFlyoutPopover(host, "swarm-preset-popover")
		st.invalidate()
	}
	appFlyoutPopover("swarm-preset-popover", trigger, &uiSt.presetOpen, nil, appFlyoutProps{Width: int(settingsPresetPopoverWidth), Background: &background}, func() {
		panel := ui.Column().Key("swarm-preset-panel").
			Style(ui.Style{Width: style.Px(settingsPresetPopoverWidth), Padding: style.Pad(
				Space5), Gap: Space4})
		if !native {
			// TODO(mygo 1.0): .Shadow is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Border is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Background is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			// TODO(mygo 1.0): .Radius is a field of ui.Style now: put it in the element's Style where it is made, or give Style a function of the state
			panel = panel.Radius(RadiusMD).Background(ThemeSurface()).Border(Hairline, ThemeBorder()).Shadow(0, 6, 20, 0, ThemeOverlay(0.18))
		}
		panel.
			Children(func() {
				// 头部：标题与关闭按钮
				ui.Row().Key("swarm-preset-header").
					Style(ui.Style{Align: style.Center}).
					Children(func() {
						ui.Column().Key("swarm-preset-header-text").
							Style(ui.Style{Gap: Space0, Grow: 1}).
							Children(func() {
								ui.Text(locale.T("setPageSwarmPresetsTitle")).
									Style(ui.Style{FontSize: uiFont(TypeTitle), FontWeight: 600, TextColor: ThemePrimaryText()})
							})

						closeBtn := ui.ButtonBase().Key("swarm-preset-close-btn").
							Label(locale.T("commonClose")).
							Style(ui.Style{Padding: style.Pad(settingsBadgePadY, settingsCompactPadX), Radius: RadiusXS, Background: ThemeOverlay(0.05)}).
							Children(func() {
								ui.Text(locale.T("commonClose")).
									Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
							})
						closeBtn.OnClick(func() {
							closePreset()
						})
					})

				// 分隔线
				ui.Box().Key("swarm-preset-header-div").
					Style(ui.Style{Height: style.Px(Hairline), Background: ThemeDivider()})

				// 获取已有配对快照进行状态对比
				st.mu.Lock()
				existingPairs := make([]config.SwarmPair, len(st.cfg.Orchestration.Pairs))
				copy(existingPairs, st.cfg.Orchestration.Pairs)
				st.mu.Unlock()

				presets := evaluateSwarmPresets(providers, existingPairs)

				ui.Column().Key("swarm-preset-list").
					Style(ui.Style{Gap: Space3}).
					Children(func() {
						// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						for i, item := range presets {
							preset := item.Preset
							rowKey := fmt.Sprintf("swarm-preset-row-%d-%s", i, preset.ID)

							ui.Box().Key(rowKey).
								Style(ui.Style{Padding: style.Pad(settingsCompactPadX, Space4), Radius: RadiusSM, Background: ThemeOverlay(0.03)}).
								Children(func() {
									ui.Row().Key(rowKey + "-content").
										Style(ui.Style{Align: style.Start}).
										Children(func() {
											ui.Column().Key(rowKey + "-info").
												Style(ui.Style{Grow: 1, Gap: Space1}).
												Children(func() {
													ui.Row().Key(rowKey + "-title-row").
														Style(ui.Style{Align: style.Center, Gap: Space3}).
														Children(func() {
															ui.Text(preset.Title).
																Style(ui.Style{FontSize: uiFont(TypeBody), FontWeight: 600, TextColor: ThemePrimaryText()})

															if !item.Added {
																if item.Ready {
																	renderPresetBadge(rowKey+"-badge-ready", locale.T("setPageSwarmPresetReady"), ThemeSuccess(), ThemeOverlay(0.12))
																} else {
																	renderPresetBadge(rowKey+"-badge-waiting", locale.T("setPageSwarmPresetWaiting"), ThemeSecondaryText(), ThemeOverlay(0.08))
																}
															}
														})

													ui.Text(preset.SummaryFunc()).
														Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})

													if !item.Ready && len(item.Missing) > 0 {
														ui.Column().Key(rowKey + "-missing-list").
															Style(ui.Style{Gap: Space0}).
															Children(func() {
																for mIdx, msg := range item.Missing {
																	missKey := fmt.Sprintf("%s-missing-%d", rowKey, mIdx)
																	ui.Text("• " + msg).Key(missKey).
																		Style(ui.Style{FontSize: uiFont(TypeCaption), TextColor: ThemeSecondaryText()})
																}
															})
													}
												})

											if item.Added {
												ui.ButtonBase().Key(rowKey + "-btn-added").
													Label(locale.T("setPageSwarmPresetAdded")).
													Style(ui.Style{Padding: style.Pad(settingsBadgePadY, settingsCompactPadX), Radius: RadiusSM, Background: ThemeOverlay(0.04)}).Disabled(true).
													Children(func() {
														ui.Text(locale.T("setPageSwarmPresetAdded")).
															Style(ui.Style{FontSize: uiFont(TypeFootnote), TextColor: ThemeSecondaryText()})
													})
											} else if item.Ready {
												addBtn := ui.ButtonBase().Key(rowKey + "-btn-add").
													Label(locale.T("setPageSwarmAddPairBtn")).
													Style(ui.Style{Padding: style.Pad(settingsBadgePadY, settingsCompactPadX), Radius: RadiusSM, Background: ThemeAccent()}).
													Children(func() {
														ui.Text(locale.T("setPageSwarmAddPairBtn")).
															Style(ui.Style{FontSize: uiFont(TypeFootnote), FontWeight: 500, TextColor: ThemeOnAccent()})
													})
												addBtn.OnClick(func() {
													addSwarmPreset(st, preset)
													closePreset()
												})
											}
										})
								})
						}
					})
			})
	})
}
