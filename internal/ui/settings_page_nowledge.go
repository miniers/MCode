package mcodeui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

const (
	// nowledgeSpaceLoadTimeout 是「项目记忆空间」区块单次请求的上限：超时后显示错误并可重试。
	nowledgeSpaceLoadTimeout = 15 * time.Second
	// memorySpaceAutoChoice 是下拉框里「自动匹配」这一项的文案，也是它的取值。
	memorySpaceAutoChoice = "自动匹配"
)

func memorySpaceAutoLabel() string {
	return locale.T("setExtMemorySpaceAuto")
}

func settingsMemoryBackend(st *SettingsState) string {
	st.mu.Lock()
	chat := st.chat
	st.mu.Unlock()
	if chat != nil && chat.client != nil {
		return chat.client.MemoryBackend()
	}
	return config.MemoryBackendNmem
}

// memoryBackendNmem 判断当前是否使用 Nowledge Mem 后端。本地文档后端下，nmem 专属的行仍然
// 渲染但禁用：逐项搜索照样能命中，点进去不会落到一个不存在的行上。
func memoryBackendNmem(st *SettingsState) bool {
	return settingsMemoryBackend(st) != config.MemoryBackendLocal
}

// 记忆设置供记忆页和扩展页组装。
var nowledgeSections = []settingsSection{
	{
		ID:       "nowledge.memory",
		Title:    "记忆",
		TitleKey: "setExtTabMemory",
		Rows: []setting{
			{
				ID:       "row-memory-backend",
				TitleKey: "setExtMemoryBackend",
				Aliases:  []string{"后端", "本地", "Nowledge", "自动", "重启"},
				Control: choice(
					val(func(c *config.Config) *string { return &c.Memory.Backend }, config.MemoryBackendAuto),
					[]choiceOption{
						{Value: config.MemoryBackendAuto, LabelKey: "setExtAuto"},
						{Value: config.MemoryBackendNmem, Label: "Nowledge Mem"},
						{Value: config.MemoryBackendLocal, LabelKey: "setExtMemoryBackendLocal"},
					},
				),
				// 选的是配置值，生效值要等重启；两者不同时把当前生效的后端写出来。
				Status: func(st *SettingsState, locked bool) string {
					active := "Nowledge Mem"
					if !memoryBackendNmem(st) {
						active = locale.T("setExtMemoryBackendLocal")
					}
					return locale.T("setExtMemoryBackendActive", "backend", active)
				},
			},
			{
				ID:       "row-nowledge-inject-working-memory",
				TitleKey: "setExtMemoryInjectWorking",
				Aliases:  []string{"Working Memory", "记忆摘要", "首轮", "提示词"},
				Enabled:  memoryBackendNmem,
				Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.InjectWorkingMemory }, true)),
			},
			{
				ID:       "row-nowledge-bee-recall",
				TitleKey: "setExtMemoryBeeRecall",
				Aliases:  []string{"bee", "子代理", "召回", "记忆检索"},
				Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.BeeRecall }, true)),
			},
			{
				ID:       "row-nowledge-sync-threads",
				TitleKey: "setExtMemorySyncThreads",
				Aliases:  []string{"同步", "归档", "空闲", "自动同步", "记忆"},
				Enabled:  memoryBackendNmem,
				Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.SyncThreads }, true)),
			},
		},
	},
	{
		// 列表是运行时长出来的数据，只能用 custom 整块画。标题只写在节上，行里不再重复；
		// 没有行标题的 custom 行由控件铺满整行。
		ID:       "nowledge.spaces",
		Title:    "项目记忆空间",
		TitleKey: "setExtMemorySecSpaces",
		Visible:  memoryBackendNmem,
		Rows: []setting{{
			ID:      "row-nowledge-project-spaces",
			Aliases: []string{"记忆空间", "项目", "项目记忆空间"},
			Control: custom(renderNowledgeSpaceList),
		}},
	},
}

var pageNowledge = settingsPage{
	ID:       "nowledge",
	Title:    "记忆",
	TitleKey: "setExtTabMemory",
	Icon:     IconBrain(),
	Keywords: []string{"nowledge", "nmem", "memory", "working memory", "threads", "sync", "记忆", "上下文", "记忆高级", "高级设置"},
}

func init() {
	pageNowledge.Sections = append(append([]settingsSection{}, nowledgeSections...), advancedMemory)
}

func renderPageNowledge(st *SettingsState) {
	renderSettingsTreePage(st, pageNowledge)
}

// renderExtensionsMemoryTab 渲染扩展页「记忆」页签：范围筛选工具栏、全局记忆设置、项目记忆空间与高级设置。
func renderExtensionsMemoryTab(st *SettingsState) {
	st.bindUI(ui.Current())
	type memoryTabKey struct {
		filter     string
		showGlobal bool
		showSpaces bool
		projCount  int
		scopes     string
	}
	ui.Column().Key("extensions-memory-content").Style(style.Width(style.Fill), style.Gap(settingsSectionGap)).Children(func() {
		ui.DynamicOn(func() memoryTabKey {
			st.domainSignal(settingsDomainPage).Get()
			st.domainSignal(settingsDomainCfg).Get()
			currentFilter, showGlobal, projsToShow, scopeLabels, _, _ := extensionsScopeState(st)
			return memoryTabKey{
				filter:     currentFilter,
				showGlobal: showGlobal,
				showSpaces: memoryBackendNmem(st) && currentFilter != extensionsScopeGlobal,
				projCount:  len(projsToShow),
				scopes:     strings.Join(scopeLabels, "\x00"),
			}
		}, func(memoryTabKey) {
			type memoryScopeSnap struct {
				currentFilter                string
				showGlobal                   bool
				projsToShow                  []Project
				scopeLabels                  []string
				labelToFilter, filterToLabel map[string]string
			}
			snap := ui.Untrack(func() memoryScopeSnap {
				cf, sg, ps, sl, ltf, ftl := extensionsScopeState(st)
				return memoryScopeSnap{cf, sg, ps, sl, ltf, ftl}
			})
			currentFilter, showGlobal, projsToShow, scopeLabels, labelToFilter, filterToLabel := snap.currentFilter, snap.showGlobal, snap.projsToShow, snap.scopeLabels, snap.labelToFilter, snap.filterToLabel
			ui.Row().Key("memory-toolbar-row").
				Style(style.Width(style.Fill), style.Align(style.Center)).
				Children(func() {
					renderExtensionsScopeSelect(st, "sel-memory-scope", currentFilter, scopeLabels, labelToFilter, filterToLabel)
				})
			if showGlobal {
				if rows := visibleSettingsRows(st, nowledgeSections[0], false); len(rows) > 0 {
					renderSettingsTreeSectionRows(st, nowledgeSections[0], locale.T("setExtGlobalMemorySettings"), rows)
				}
			}
			if memoryBackendNmem(st) && currentFilter != extensionsScopeGlobal {
				if rows := visibleSettingsRows(st, nowledgeSections[1], false); len(rows) > 0 {
					title := locale.T("setExtMemorySpacesCount", "count", len(projsToShow))
					renderSettingsTreeSectionRows(st, nowledgeSections[1], title, rows)
				}
			}
		})
		renderSettingsTreeSection(st, advancedMemory, false)
	})
}

type nowledgeBudgetControl struct{}

func (nowledgeBudgetControl) control() numberControl {
	return number(
		val(func(c *config.Config) *int { return &c.Memory.WorkingMemoryMaxCharacters }, config.DefaultWorkingMemoryMaxCharacters),
		locale.T("setExtCharsUnit"),
		config.MinWorkingMemoryMaxCharacters,
		config.MaxWorkingMemoryMaxCharacters,
	)
}

func (n nowledgeBudgetControl) render(st *SettingsState, s setting) {
	n.control().render(st, s)
}

func (n nowledgeBudgetControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	n.control().renderDisabled(st, s, disabled)
}

func (n nowledgeBudgetControl) reset(cfg *config.Config) {
	n.control().reset(cfg)
}

// advancedMemory 是记忆页的高级设置。
var advancedMemory = settingsSection{
	ID:        "advanced.memory",
	Title:     "高级设置",
	TitleKey:  "setExtMemorySecAdvanced",
	Collapsed: true,
	Rows: []setting{
		{
			ID:       "row-nowledge-inject-memory-tools-note",
			TitleKey: "setExtMemoryInjectNote",
			Aliases:  []string{"记忆工具", "工具用法", "提示词", "首轮", "记忆高级"},
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.InjectMemoryToolsNote }, true)),
		},
		{
			ID:       "row-nowledge-working-memory-budget",
			TitleKey: "setExtMemoryBudget",
			Aliases:  []string{"工作记忆预算", "字符上限", "上限", "记忆预算", "截断", "8000", "记忆高级"},
			Control:  nowledgeBudgetControl{},
		},
		{
			ID:       "row-nowledge-sync-helper-threads",
			TitleKey: "setExtMemorySyncBees",
			Aliases:  []string{"子代理", "bee", "辅助线程", "同步", "记忆高级"},
			Enabled:  memoryBackendNmem,
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.SyncHelperThreads }, false)),
		},
		{
			ID:       "row-nowledge-sync-automation-threads",
			TitleKey: "setExtMemorySyncAutomation",
			Aliases:  []string{"自动化", "运行会话", "同步", "记忆高级"},
			Enabled:  memoryBackendNmem,
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Memory.SyncAutomationThreads }, false)),
		},
	},
}

// nowledgeSpaceLoadResult 是一次后台加载的结果：空间列表与各项目的解析结果。
type nowledgeSpaceLoadResult struct {
	spaces      []MemorySpace
	resolutions map[string]MemorySpaceResolution
	resolveErrs map[string]string
	err         error
}

// nowledgeSpacePageState 是「项目记忆空间」区块的页面状态，只在 UI 线程读写；
// 后台 goroutine 只往 load 通道写结果。
type nowledgeSpacePageState struct {
	spaces       []MemorySpace
	resolutions  map[string]MemorySpaceResolution
	resolveErrs  map[string]string
	loaded       bool
	load         chan nowledgeSpaceLoadResult
	loadSince    time.Time
	loadErr      string
	autoExpanded bool
}

func newNowledgeSpacePageState() nowledgeSpacePageState {
	return nowledgeSpacePageState{
		resolutions: map[string]MemorySpaceResolution{},
		resolveErrs: map[string]string{},
	}
}

// memorySpaceSubtitle 返回一行项目的记忆空间解析结果文案。
func memorySpaceSubtitle(res MemorySpaceResolution) string {
	switch {
	case res.FromOverride:
		return locale.T("setExtMemorySpaceManual", "space", res.Space)
	case res.Hit:
		return locale.T("setExtMemorySpaceAutoMatched", "space", res.Space)
	default:
		return locale.T("setExtMemorySpaceDefault")
	}
}

// applySpaceOverride 把下拉框的选择写回 space_overrides：选「自动匹配」删除该项目的键，
// 选具体空间名时写入该名字（map 为 nil 时先建）。返回写好的 map（可能新建）。
func applySpaceOverride(overrides map[string]string, path, choice string) map[string]string {
	if strings.TrimSpace(choice) == "" || choice == memorySpaceAutoChoice || choice == memorySpaceAutoLabel() {
		// nil map 上 delete 是安全的，保持「没配置过」的原样。
		delete(overrides, path)
		return overrides
	}
	if overrides == nil {
		overrides = map[string]string{}
	}
	overrides[path] = choice
	return overrides
}

// getNowledgeSpacePageState 返回「项目记忆空间」区块的页面状态：首次访问时在 st.mu 锁内创建，
// SettingsState.Close 收尾时清空。后台协程只写自己拿到的 load 通道，不回头读 st.nowledgePage，
// 所以关面板时字段被清空也不会 panic。调用方不要持有 st.mu。
func getNowledgeSpacePageState(st *SettingsState) *nowledgeSpacePageState {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.nowledgePage == nil {
		ps := newNowledgeSpacePageState()
		st.nowledgePage = &ps
	}
	return st.nowledgePage
}

// renderNowledgeSpaceList 画「项目记忆空间」行的内容：每个项目一行，显示解析到的空间并可改。
// 首次渲染触发一次加载，加载结果通过通道回到 UI 线程；失败时只显示一行灰字，不弹窗。
func renderNowledgeSpaceList(st *SettingsState) {
	ps := getNowledgeSpacePageState(st)

	ui.Dynamic(func() {
		st.domainSignal(settingsDomainPage).Get()
		st.domainSignal(settingsDomainCfg).Get()
		ui.Untrack(func() struct{} {
			st.mu.Lock()
			chat := st.chat
			overrides := make(map[string]string, len(st.cfg.Memory.SpaceOverrides))
			for path, space := range st.cfg.Memory.SpaceOverrides {
				overrides[path] = space
			}
			st.mu.Unlock()

			var projects []Project
			var client Client
			if chat != nil {
				chat.mu.Lock()
				projects = append([]Project(nil), chat.projects...)
				client = chat.client
				chat.mu.Unlock()
			}

			syncNowledgeSpaceState(st, ps, client, projects, overrides)

			currentFilter, _, filteredProjects, _, _, _ := extensionsScopeState(st)
			if len(projects) > 0 {
				projects = filteredProjects
			}

			ui.Column().Key("nowledge-space-list").Children(func() {
				if ps.loadErr != "" {
					ui.Row().Key("row-nowledge-space-error").
						Style(style.Padding(settingsRowPadY, settingsRowPadX), style.Gap(Space3), style.Align(style.Center)).
						Children(func() {
							ui.Text(ps.loadErr).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Grow(1))
							Button(ButtonOpts{
								Key:     "btn-nowledge-space-retry",
								Text:    locale.T("commonRetry"),
								Variant: ButtonGhost,
								Size:    ControlSM,
								OnClick: func() {
									ps.loaded = false
									ps.loadErr = ""
									ps.load = nil
									st.publish(settingsDomainPage)
								},
							})
						})
					return
				}
				if !ps.loaded {
					// 加载中用转圈代替说明句；结果回来前不列项目行，免得先闪出错的解析结果。
					ui.Box().Style(style.Margin(settingsRowPadY, settingsRowPadX)).Children(func() {
						LoadingIndicator(nil, "", IconSM, ThemeSecondaryText())
					})
					return
				}
				if len(projects) == 0 {
					ui.Text(locale.T("setExtNoProjectsYet")).Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.Margin(settingsRowPadY, settingsRowPadX))
					return
				}
				if currentFilter != extensionsScopeAll {
					for i, p := range projects {
						renderNowledgeSpaceRow(st, ps, i, p, overrides)
						if i != len(projects)-1 {
							renderSettingsDivider(fmt.Sprintf("div-rgfwhs-tmoxl-%d", i))
						}
					}
					return
				}
				type indexedProject struct {
					origIndex int
					proj      Project
				}
				var manual, auto []indexedProject
				for i, p := range projects {
					if strings.TrimSpace(overrides[p.Path]) != "" {
						manual = append(manual, indexedProject{origIndex: i, proj: p})
					} else {
						auto = append(auto, indexedProject{origIndex: i, proj: p})
					}
				}
				for idx, item := range manual {
					renderNowledgeSpaceRow(st, ps, item.origIndex, item.proj, overrides)
					if idx != len(manual)-1 || len(auto) > 0 {
						renderSettingsDivider(fmt.Sprintf("div-rgfwhs-tmoxl-%d", item.origIndex))
					}
				}
				if len(auto) == 0 {
					return
				}
				autoTitle := locale.T("setExtMemoryAutoCount", "count", len(auto))
				autoSig := ui.NewSignal(ps.autoExpanded)
				header := ui.ButtonBase().Key("row-memory-space-auto-toggle").
					Style(style.Dynamic(func() style.Attr {
						st := style.Of(
							style.Width(style.Fill),
							style.MinHeight(settingsRowMinHeight),
							style.Padding(settingsRowPadY, settingsRowPadX),
							style.Align(style.Center),
							style.Gap(Space4),
							style.Cursor(style.CursorPointer),
							style.Hover(style.Background(ThemeHover())),
						)
						if len(manual) == 0 && !autoSig.Get() {
							st = style.Of(st, style.Radius(RadiusLG))
						}
						return st
					})).Label(autoTitle).
					Expanded(autoSig.Get)

				focusRing(header)
				header.OnClick(func() {
					next := !autoSig.Get()
					ps.autoExpanded = next
					autoSig.Set(next)
				})
				arrowAngle := motionAnimateTo(func() float32 {
					if autoSig.Get() {
						return 90
					}
					return 0
				}, DurFast, EaseSnap)
				header.Children(func() {
					ui.Text(autoTitle).
						Style(style.FontSize(uiFont(TypeBody)), style.FontWeight(400), style.TextColor(ThemePrimaryText()), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
					ui.Icon(IconChevronRight()).Key("row-memory-space-auto-chevron").
						Style(style.Dynamic(func() style.Attr {
							return style.Of(
								style.Width(IconSM),
								style.Height(IconSM),
								style.TextColor(ThemeSecondaryText()),
								style.NoShrink(true),
								style.Rotate(arrowAngle.Get()),
							)
						}))
				})
				motionUnfoldBody("row-memory-space-auto-body", autoSig.Get, func() {
					ui.Column().Style(style.Width(style.Fill), style.BorderColor(ThemeHairline()), style.BorderWidth(Hairline, 0, 0, 0)).Children(func() {
						for idx, item := range auto {
							if idx > 0 {
								renderSettingsDivider(fmt.Sprintf("div-rgfwhs-tmoxl-%d", item.origIndex))
							}
							renderNowledgeSpaceRow(st, ps, item.origIndex, item.proj, overrides)
						}
					})
				})
			})
			return struct{}{}
		})
	})
}

// renderNowledgeSpaceRow 渲染一个项目一行：左侧项目名与解析结果，右侧空间下拉框。
func renderNowledgeSpaceRow(st *SettingsState, ps *nowledgeSpacePageState, index int, p Project, overrides map[string]string) {
	key := fmt.Sprintf("row-memory-space-%d", index)
	override := strings.TrimSpace(overrides[p.Path])

	res, ok := ps.resolutions[p.Path]
	if !ok {
		res = MemorySpaceResolution{Space: override, FromOverride: override != ""}
	}
	subtitle := memorySpaceSubtitle(res)
	if msg := ps.resolveErrs[p.Path]; msg != "" {
		subtitle = locale.T("setExtResolveFailed", "err", msg)
	}

	current := memorySpaceAutoLabel()
	if override != "" {
		current = override
	}
	options := make([]string, 0, len(ps.spaces)+1)
	options = append(options, memorySpaceAutoLabel())
	for _, s := range ps.spaces {
		options = append(options, s.Name)
	}
	// 手动指定的空间已被删除时仍要能显示当前值，否则下拉框会悄悄跳回「自动匹配」。
	if override != "" && !containsString(options, override) {
		options = append(options, override)
	}

	ui.Row().Key(key).
		Style(style.Width(style.Fill), style.Padding(settingsRowPadY, settingsRowPadX), style.MinHeight(settingsRowMinHeight), style.Gap(Space5), style.Align(style.Center)).Label(key).
		Children(func() {
			ui.Column().Key(key+"-left").
				Style(style.Grow(1), style.MinWidth(0), style.Gap(settingsBadgePadY)).
				Children(func() {
					ui.Text(p.Name).
						Style(style.FontSize(uiFont(TypeProse)), style.FontWeight(500), style.TextColor(ThemePrimaryText()), style.SingleLine(true), style.Ellipsis("…")).
						Tooltip(settingHint("row-nowledge-project-spaces"))
					ui.Text(subtitle).
						Style(style.FontSize(uiFont(TypeFootnote)), style.TextColor(ThemeSecondaryText()), style.SingleLine(true), style.Ellipsis("…"))
				})
			ui.Row().Key(key+"-right").
				Style(style.MinWidth(0), style.Align(style.Center)).
				Children(func() {
					initial := current
					curSig := ui.NewSignal(current)
					ui.Select(curSig, options).Key(fmt.Sprintf("sel-rgfwhs-tmoxl-%d", index)).
						Label(locale.T("setExtMemorySpaceA11y", "name", p.Name)).
						Style(style.Width(settingsFieldMediumWidth), style.MinWidth(96), style.MaxWidth(settingsFieldMediumWidth))
					ui.Watch(curSig.Get, func(next, _ string) {
						if next != initial {
							st.setProjectSpaceOverride(p.Path, next)
							// 解析结果要按新的覆盖重算：清掉加载标记，下一帧重新拉空间与解析结果。
							ps.loaded = false
							ps.load = nil
							st.publish(settingsDomainPage)
						}
					})
				})
		})
}

// syncNowledgeSpaceState 触发一次记忆空间后台加载，并在 UI 线程轮询结果或处理超时。
func syncNowledgeSpaceState(st *SettingsState, ps *nowledgeSpacePageState, client Client, projects []Project, overrides map[string]string) {
	if !ps.loaded && ps.load == nil {
		startNowledgeSpaceLoad(st, ps, client, projects, overrides)
	}
	// 请求迟迟不回时放弃等待，转成可重试的错误，避免区块一直空着等加载。
	if ps.load != nil && time.Since(ps.loadSince) > nowledgeSpaceLoadTimeout {
		ps.load = nil
		ps.loaded = true
		ps.loadErr = locale.T("setExtMemorySpacesTimeout")
	}
	if ps.load != nil {
		select {
		case r := <-ps.load:
			ps.load = nil
			ps.loaded = true
			if r.err != nil {
				ps.loadErr = locale.T("setExtMemorySpacesLoadErr", "err", r.err.Error())
			} else {
				ps.loadErr = ""
				ps.spaces = r.spaces
				ps.resolutions = r.resolutions
				ps.resolveErrs = r.resolveErrs
			}
		default:
		}
	}
}

// setProjectSpaceOverride 把某个项目的记忆空间选择写回配置并落盘；choice 为「自动匹配」时
// 删除该项，选具体空间名时写入该名字。
func (st *SettingsState) setProjectSpaceOverride(path, choice string) {
	// 统一走 updateAndSave：在 mu → cfgMu 内改配置、锁外落盘，不由调用方拼锁。
	st.updateAndSave(func(cfg *config.Config) {
		cfg.Memory.SpaceOverrides = applySpaceOverride(cfg.Memory.SpaceOverrides, path, choice)
	})
}

// startNowledgeSpaceLoad 在后台拉空间列表并逐个解析项目；只写结果通道，页面状态由 UI 线程更新。
func startNowledgeSpaceLoad(st *SettingsState, ps *nowledgeSpacePageState, client Client, projects []Project, overrides map[string]string) {
	ps.load = make(chan nowledgeSpaceLoadResult, 1)
	ps.loadSince = time.Now()
	results := ps.load
	go func() {
		r := nowledgeSpaceLoadResult{
			resolutions: make(map[string]MemorySpaceResolution, len(projects)),
			resolveErrs: make(map[string]string),
		}
		if client != nil {
			ctx, cancel := context.WithTimeout(context.Background(), nowledgeSpaceLoadTimeout)
			spaces, err := client.MemorySpaces(ctx)
			cancel()
			if err != nil {
				r.err = err
			} else {
				r.spaces = spaces
				for _, p := range projects {
					callCtx, cancelCall := context.WithTimeout(context.Background(), nowledgeSpaceLoadTimeout)
					res, err := client.ResolveMemorySpace(callCtx, p.Path, overrides[p.Path])
					cancelCall()
					if err != nil {
						r.resolveErrs[p.Path] = err.Error()
						continue
					}
					r.resolutions[p.Path] = res
				}
			}
		}
		results <- r
		st.publish(settingsDomainPage)
	}()
}

// containsString 判断列表里是否已有该值。
func containsString(list []string, want string) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
