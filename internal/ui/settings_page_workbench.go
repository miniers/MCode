package mcodeui

import (
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
	"mcode/internal/projctx"
	"mcode/internal/providers/loginenv"
)

// localizedNumberControl 包装 numberControl，在渲染时按当前语言读取单位文案。
type localizedNumberControl struct {
	build func() numberControl
}

func localizedNumber(b bind[int], unit func() string, minV, maxV int) localizedNumberControl {
	return localizedNumberControl{
		build: func() numberControl { return number(b, unit(), minV, maxV) },
	}
}

func localizedNumberFn(build func() numberControl) localizedNumberControl {
	return localizedNumberControl{build: build}
}

func (l localizedNumberControl) render(st *SettingsState, s setting) {
	l.build().render(st, s)
}

func (l localizedNumberControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	l.build().renderDisabled(st, s, disabled)
}

func (l localizedNumberControl) reset(cfg *config.Config) {
	l.build().reset(cfg)
}

// advancedWorkbench 是工作台页的高级设置。
var advancedWorkbench = settingsSection{
	ID:       "advanced.workbench",
	Title:    "高级",
	TitleKey: "setPageAdvanced",
	Rows: []setting{
		{
			ID:       "row-context-inject-budget",
			TitleKey: "setPageWbInjectMaxChars",
			Aliases:  []string{"项目文档", "注入", "字符", "上限", "context", "最大"},
			Enabled:  func(st *SettingsState) bool { return st.cfg.Workbench.ContextGuidanceEnabled() },
			Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Workbench.ContextInjectMaxCharacters }, config.DefaultContextInjectMaxCharacters), func() string { return locale.T("setPageWbUnitChars") }, config.MinContextInjectMaxCharacters, config.MaxContextInjectMaxCharacters),
		},
		{
			ID:       "row-terminal-scrollback-lines",
			TitleKey: "setPageWbScrollbackLines",
			Aliases:  []string{"终端", "缓冲区", "行数", "scrollback", "历史"},
			Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Workbench.TerminalScrollbackLines }, config.DefaultTerminalScrollback), func() string { return locale.T("setPageWbUnitLines") }, config.MinTerminalScrollback, 100000),
		},
		{
			ID:       "row-browser-quick-ports",
			TitleKey: "setPageWbQuickPorts",
			Aliases:  []string{"浏览器", "端口", "预览", "port", "localhost", "逗号"},
			Control:  text(val(func(c *config.Config) *string { return &c.Workbench.BrowserQuickPorts }, ""), "3000, 5173, 8080, 4321"),
		},
	},
}

var pageWorkbench = settingsPage{
	ID:       "workbench",
	Title:    "工作台",
	TitleKey: "setCoreNavWorkbench",
	Icon:     IconLayoutDashboard(),
	Keywords: []string{
		"workbench", "kanban", "board", "task", "tasks", "editor", "browser",
		"preview", "console", "context", "knowledge", "inject", "injection",
		"font", "size", "工作台", "看板", "任务",
		"open in", "editors", "apps", "applications", "finder", "vscode",
		"cursor", "zed", "xcode", "iterm", "terminal", "shell", "qspace", "打开方式", "编辑器", "应用",
		"文件树", "artifact", "open-artifact", "白板", "幻灯片", "交付物",
	},
	Sections: []settingsSection{
		{
			ID: "workbench.instructions", Title: "全局指令", TitleKey: "setPageWbSecInstructions",
			Rows: []setting{{ID: "row-global-instructions", Title: "AGENTS.md", Aliases: []string{"全局指令", "全局提示词", "系统提示词", "AGENTS.md", "instructions", "prompt"}, Control: globalInstructionsControl{}}},
		},
		{
			ID:       "workbench.context",
			Title:    "项目文档",
			TitleKey: "setPageWbSecContext",
			Rows: []setting{
				{
					ID:       "row-context-guidance",
					TitleKey: "setPageWbInjectGuidance",
					Aliases:  []string{"项目文档", "AGENTS.md", "首条消息", "说明", "概览"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.ContextInjectsGuidance }, true)),
				},
				{
					ID:       "row-context-doc-",
					TitleKey: "setPageWbInjectDocs",
					Aliases:  []string{"项目文档", "文档", "注入", "context", "自定义", "额外", "四篇"},
					Enabled:  func(st *SettingsState) bool { return st.cfg.Workbench.ContextGuidanceEnabled() },
					Control:  workbenchDocsControl{},
				},
			},
		},
		{
			ID:       "workbench.kanban",
			Title:    "看板",
			TitleKey: "setPageWbSecKanban",
			Rows: []setting{
				{
					ID:       "row-kanban-default-view",
					TitleKey: "setPageWbDefaultView",
					Aliases:  []string{"看板", "视图", "kanban", "list", "任务", "工作区"},
					Control: choice(val(func(c *config.Config) *string { return &c.Workbench.KanbanDefaultView }, config.KanbanViewKanban), []choiceOption{
						{Value: config.KanbanViewKanban, LabelKey: "setPageWbViewKanban"},
						{Value: config.KanbanViewList, LabelKey: "setPageWbViewList"},
					}),
				},
			},
		},
		{
			ID:       "workbench.execution",
			Title:    "任务执行",
			TitleKey: "setPageWbSecExecution",
			Rows: []setting{
				{
					ID:       "row-tasks-auto-merge-worktree",
					TitleKey: "setPageWbAutoMergeWorktree",
					Aliases:  []string{"看板", "任务", "验收", "合并", "worktree"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.TasksAutoMergeWorktree }, true)),
				},
				{
					ID:       "row-kanban-auto-review",
					TitleKey: "setPageWbAutoReview",
					Aliases:  []string{"看板", "任务", "完成", "验收", "review", "审查", "子代理"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.KanbanAutoReview }, true)),
				},
				{
					ID:       "row-kanban-run-in-worktree",
					TitleKey: "setPageWbRunInWorktree",
					Aliases:  []string{"看板", "任务", "工作树", "worktree"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.KanbanRunInWorktree }, true)),
				},
				{
					ID:       "row-kanban-auto-start-on-create",
					TitleKey: "setPageWbAutoStartOnCreate",
					Aliases:  []string{"看板", "任务", "创建", "启动"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Workbench.KanbanAutoStartOnCreate }, false)),
				},
				{
					ID:       "row-kanban-auto-rescue-stuck",
					TitleKey: "setPageWbAutoRescueStuck",
					Aliases:  []string{"看板", "任务", "卡死", "救援", "stuck"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.AutoRescueStuck }, true)),
				},
				{
					ID:       "row-kanban-stuck-nudge-timeout",
					TitleKey: "setPageWbNudgeTimeout",
					Aliases:  []string{"看板", "卡死", "提醒", "超时", "stuck", "分钟"},
					Control:  nudgeTimeoutControl{},
					Enabled:  func(st *SettingsState) bool { return st.cfg.Workbench.AutoRescueStuckEnabled() },
				},
				{
					ID:       "row-kanban-stuck-interrupt-timeout",
					TitleKey: "setPageWbInterruptTimeout",
					Aliases:  []string{"看板", "卡死", "中断", "超时", "stuck"},
					Control:  interruptTimeoutControl{},
					Enabled:  func(st *SettingsState) bool { return st.cfg.Workbench.AutoRescueStuckEnabled() },
				},
			},
		},
		{
			ID:       "workbench.mcp",
			Title:    "看板 MCP 工具",
			TitleKey: "setPageWbSecMCP",
			Rows: []setting{
				{
					ID:       "row-kanban-mcp-tools",
					TitleKey: "setPageWbRegisterMCP",
					Aliases:  []string{"看板", "MCP", "工具", "tool", "会话", "agent"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.KanbanMCPEnabled }, true)),
				},
				{
					ID:       "row-kanban-entry-ordinary",
					TitleKey: "setPageWbOrdinaryBoard",
					Aliases:  []string{"普通会话暴露单一入口", "看板", "会话", "入口", "kanban", "tool"},
					Enabled:  func(st *SettingsState) bool { return st.cfg.Workbench.KanbanMCPToolsEnabled() },
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.KanbanEntryOrdinary }, true)),
				},
			},
		},
		{
			ID:       "workbench.terminal",
			Title:    "终端与预览",
			TitleKey: "setPageWbSecTerminal",
			Rows: []setting{
				{
					ID:       "row-terminal-shell",
					TitleKey: "setPageWbDefaultTerminal",
					Aliases:  []string{"终端", "shell", "zsh", "bash", "fish", "iterm"},
					Control:  terminalShellControl{},
				},
				{
					ID:       "row-command-shell",
					TitleKey: "setPageWbCommandShell",
					Aliases:  []string{"命令", "shell", "bash", "Git Bash", "PowerShell", "pwsh"},
					Visible:  func(*SettingsState) bool { return runtime.GOOS == "windows" },
					Control:  commandShellControl{},
				},
				{
					ID:       "row-browser-console-capture",
					TitleKey: "setPageWbCaptureConsole",
					Aliases:  []string{"浏览器", "控制台", "console", "日志", "错误", "js"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Workbench.BrowserConsoleCapture }, true)),
				},
				{
					ID:       "row-workbench-open-in",
					TitleKey: "setPageWbOpenIn",
					Control: link(func(st *SettingsState) string {
						return locale.T("setPageWbOpenInAppsCount", "count", len(st.openInAppsDraft()))
					}, "open-in"),
				},
			},
		},
		{
			ID:    "workbench.artifact",
			Title: "Artifact",
			Visible: func(st *SettingsState) bool {
				_, ok := openArtifactClient(st)
				return ok
			},
			Rows: []setting{
				{
					ID:       "row-artifact-enabled",
					TitleKey: "setPageWbArtifactEnabled",
					Aliases:  []string{"artifact", "open-artifact", "白板", "幻灯片", "交付物"},
					Control:  openArtifactEnabledControl{},
				},
				{
					ID:       "row-artifact-prewarm",
					TitleKey: "setPageWbArtifactPrewarm",
					Aliases:  []string{"artifact", "open-artifact", "预热", "prewarm", "白板", "幻灯片", "交付物"},
					Control:  openArtifactPrewarmControl{},
				},
				{
					ID:      "row-artifact-node",
					Title:   "Node",
					Aliases: []string{"artifact", "open-artifact", "node", "白板", "幻灯片", "交付物"},
					Control: openArtifactNodeControl{},
				},
				{
					ID:       "row-artifact-version",
					TitleKey: "setPageWbArtifactVersion",
					Aliases:  []string{"artifact", "open-artifact", "更新", "检查更新", "version", "白板", "幻灯片", "交付物"},
					Control:  openArtifactVersionControl{},
				},
				{
					ID:       "row-artifact-handover-idle",
					TitleKey: "setPageWbHandoverIdle",
					Aliases:  []string{"artifact", "open-artifact", "转交", "新会话", "空闲", "handover", "白板", "幻灯片", "交付物"},
					Control:  localizedNumber(val(func(c *config.Config) *int { return &c.OpenArtifact.HandoverIdleMinutes }, config.DefaultOpenArtifactHandoverIdleMinutes), func() string { return locale.T("setPageUnitMinutes") }, 0, config.MaxOpenArtifactHandoverIdleMinutes),
					Enabled:  openArtifactFeatureEnabled,
				},
				{
					ID:       "row-artifact-handover-context",
					TitleKey: "setPageWbHandoverContext",
					Aliases:  []string{"artifact", "open-artifact", "转交", "新会话", "上下文", "handover", "白板", "幻灯片", "交付物"},
					Control:  localizedNumber(val(func(c *config.Config) *int { return &c.OpenArtifact.HandoverMinContextK }, config.DefaultOpenArtifactHandoverMinContextK), func() string { return locale.T("setPageWbUnitKToken") }, config.MinOpenArtifactHandoverMinContextK, config.MaxOpenArtifactHandoverMinContextK),
					Enabled:  openArtifactFeatureEnabled,
				},
			},
		},
	},
}

func init() {
	pageWorkbench.Sections = append(pageWorkbench.Sections, advancedWorkbench)
	settingsTreePageDefs = append(settingsTreePageDefs, pageWorkbench)
}

// renderPageWorkbench 渲染工作台设置页：项目文档注入、看板任务自动化、终端、Web 预览、编辑器参数，
// 随后是打开方式与高级设置。
func renderPageWorkbench(st *SettingsState) {
	if c := ui.Current(); c != nil {
		st.bindUI(c)
	}
	renderSettingsTreePage(st, pageWorkbench)
}

type globalInstructionsControl struct{}

func (g globalInstructionsControl) render(st *SettingsState, s setting) {
	g.renderDisabled(st, s, false)
}

func (globalInstructionsControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if st == nil {
		return
	}
	path := st.globalInstructions.path
	displayPath := formatDisplayPathHome(path)

	ui.Column().Key(s.ID+"-stack").Style(style.Width(style.Fill), style.Grow(1), style.Gap(Space2)).Children(func() {
		ui.Row().Key(s.ID+"-actions").Style(style.Width(style.Fill), style.Align(style.Center), style.Gap(Space2)).Children(func() {
			ui.Spacer()
			if displayPath != "" {
				Button(ButtonOpts{
					Key:     s.ID + "-path",
					Text:    displayPath,
					Icon:    IconFolderOpen(),
					Variant: ButtonGhost,
					Size:    ControlSM,
					Tooltip: displayPath,
					OnClick: func() { revealGlobalInstructionsPath(path) },
				})
			}
			Button(ButtonOpts{
				Key:      s.ID + "-expand",
				Text:     locale.T("setPageWbExpandEditor"),
				Icon:     IconSquareArrowOutUpRight(),
				Variant:  ButtonSecondary,
				Size:     ControlSM,
				Disabled: func() bool { return disabled },
				OnClick:  func() { openGlobalInstructionsEditor(st) },
			})
		})

		valSig := ui.NewSignal(st.globalInstructions.value)
		mounted := false
		ui.Watch(func() string {
			st.domainSignal(settingsDomainPage).Get()
			return st.globalInstructions.value
		}, func(v, _ string) {
			if !mounted {
				mounted = true
				return
			}
			if valSig.Peek() != v {
				valSig.Set(v)
			}
		})
		TextField(TextFieldProps{
			Key:       s.ID + "-area",
			Value:     valSig,
			Label:     s.Title,
			Multiline: true,
			MinLines:  6,
			MaxLines:  20,
			FillWidth: true,
			Disabled:  func() bool { return disabled },
			OnChange: func(text string) {
				st.globalInstructions.value = text
				st.globalInstructions.dirty = true
				st.noteTextEdit()
			},
		})
	})
}

func (globalInstructionsControl) reset(*config.Config) {}

// workbenchDocsControl 渲染项目文档的注入开关。文档清单随项目变化，无法静态声明成行，
// 因此在这里按清单动态绘制开关，并把结果写回 ContextInjectCustomDocs。
type workbenchDocsControl struct{}

func (d workbenchDocsControl) render(st *SettingsState, s setting) {
	d.renderDisabled(st, s, false)
}

var workbenchDocsRowRenderHook func()

func (d workbenchDocsControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	if st != nil {
		st.workbenchCtx.mu.Lock()
		if !st.workbenchCtx.guidanceInit {
			st.workbenchCtx.guidanceInit = true
			st.workbenchCtx.lastGuidance = !disabled
		} else if st.workbenchCtx.lastGuidance != !disabled {
			st.workbenchCtx.lastGuidance = !disabled
			st.workbenchCtx.loaded = false
		}
		st.workbenchCtx.mu.Unlock()
	}
	docsMemo := ui.NewMemoFunc(func() []workbenchInjectDoc {
		st.domainSignal(settingsDomainPage).Get()
		return workbenchContextInjectEntries(workbenchContextManifest(st))
	}, slices.Equal)
	ui.Show(func() bool { return len(docsMemo.Get()) == 0 }, func() {
		settingStatus(s.ID+"-empty", locale.T("setPageWbNoProjectDocs"))
	}, func() {
		ui.Column().Key(s.ID + "-list").Style(style.Gap(settingsCompactPadX)).Children(func() {
			ui.For(docsMemo, func(doc workbenchInjectDoc) string { return doc.refID }, func(doc workbenchInjectDoc) {
				if workbenchDocsRowRenderHook != nil {
					workbenchDocsRowRenderHook()
				}
				always := doc.refID == projctx.DocInstructions || doc.refID == projctx.DocOverview
				rowID := s.ID + doc.refID
				ctl := toggleFunc(
					func(*SettingsState) (bool, bool) {
						return always || contextInjectDocEnabled(st.cfg.Workbench.ContextInjectCustomDocs, doc.refID), false
					},
					func(_ *SettingsState, value bool) {
						if disabled || always {
							return
						}
						commitSettingsControl(st, func(cfg *config.Config) {
							cfg.Workbench.ContextInjectCustomDocs = setContextInjectDocEnabled(cfg.Workbench.ContextInjectCustomDocs, doc.refID, value)
						})
						invalidateWorkbenchContextCache(st)
					},
				)
				ui.Row().Key(rowID).Style(style.Gap(Space4), style.Align(style.Center)).Children(func() {
					ui.Text(doc.title).Style(style.FontSize(uiFontBind(TypeProse)), style.FontWeight(500), style.TextColor(style.Palette.Text), style.SingleLine(true), style.Grow(1))
					ctl.renderDisabled(st, setting{ID: rowID, Title: doc.title}, disabled || always)
					if always {
						settingBadge(rowID+"-always", locale.T("setPageWbAlwaysInject"))
					} else if doc.standard && !doc.exists {
						settingBadge(rowID+"-missing", locale.T("setPageWbNotCreated"))
					}
				})
			})
		})
	})
}

func (d workbenchDocsControl) reset(cfg *config.Config) {
	cfg.Workbench.ContextInjectCustomDocs = nil
}

// nudgeTimeoutControl 在提醒阈值变化后把中断阈值抬到提醒之后，避免出现提醒晚于中断的组合。
type nudgeTimeoutControl struct{}

func (n nudgeTimeoutControl) number() numberControl {
	return number(val(func(c *config.Config) *int { return &c.Workbench.StuckNudgeTimeout }, config.DefaultStuckNudgeTimeout), locale.T("setPageUnitSeconds"), 300, config.MaxStuckNudgeTimeout)
}

func (n nudgeTimeoutControl) render(st *SettingsState, s setting) {
	n.renderDisabled(st, s, false)
}

func (n nudgeTimeoutControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	old := st.cfg.Workbench.StuckNudgeTimeout
	n.number().renderDisabled(st, s, disabled)
	if disabled || st.cfg.Workbench.StuckNudgeTimeout == old {
		return
	}
	if st.cfg.Workbench.StuckInterruptTimeout > st.cfg.Workbench.StuckNudgeTimeout {
		return
	}
	commitSettingsControl(st, func(cfg *config.Config) {
		cfg.Workbench.StuckInterruptTimeout = cfg.Workbench.StuckNudgeTimeout + 60
	})
}

func (n nudgeTimeoutControl) reset(cfg *config.Config) {
	n.number().reset(cfg)
}

// interruptTimeoutControl 的下限跟随提醒阈值，保证中断总在提醒之后。
type interruptTimeoutControl struct{}

func (i interruptTimeoutControl) render(st *SettingsState, s setting) {
	i.renderDisabled(st, s, false)
}

func (i interruptTimeoutControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	nudge := st.cfg.Workbench.StuckNudgeTimeout
	if nudge <= 0 {
		nudge = config.DefaultStuckNudgeTimeout
	}
	lower := max(nudge+60, 360)
	lower = min(lower, config.MaxStuckInterruptTimeout)
	number(val(func(c *config.Config) *int { return &c.Workbench.StuckInterruptTimeout }, config.DefaultStuckInterruptTimeout), locale.T("setPageUnitSeconds"), lower, config.MaxStuckInterruptTimeout).
		renderDisabled(st, s, disabled)
}

func (i interruptTimeoutControl) reset(cfg *config.Config) {
	cfg.Workbench.StuckInterruptTimeout = config.DefaultStuckInterruptTimeout
}

// terminalShellControl 渲染默认终端选择；选项来自当前系统可用的终端列表。
type terminalShellControl struct{}

func (t terminalShellControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func (t terminalShellControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	options, current := terminalAppOptions(st.cfg.Workbench.TerminalShell)
	curSig := ui.NewSignal(current)
	ui.Select(curSig, options).Key(s.ID+"-select").
		Label(s.Title).
		Style(style.Width(settingsSidePanelWidth), style.MinWidth(96), style.MaxWidth(settingsSidePanelWidth)).
		Disabled(disabled)
	mounted := false
	ui.Watch(curSig.Get, func(next, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if disabled || next == current {
			return
		}
		commitSettingsControl(st, func(cfg *config.Config) { cfg.Workbench.TerminalShell = next })
	})
}

func (t terminalShellControl) reset(cfg *config.Config) {
	cfg.Workbench.TerminalShell = ""
}

type commandShellControl struct{}

func (t commandShellControl) render(st *SettingsState, s setting) {
	t.renderDisabled(st, s, false)
}

func (t commandShellControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	options, current := commandShellOptions(st.cfg.Workbench.CommandShell, loginenv.AvailableCommandShells())
	curSig := ui.NewSignal(current)
	ui.Select(curSig, options).Key(s.ID + "-select").
		Label(s.Title).
		Style(style.Width(settingsSidePanelWidth)).
		Disabled(disabled)
	mounted := false
	ui.Watch(curSig.Get, func(next, _ string) {
		if !mounted {
			mounted = true
			return
		}
		if disabled || next == current {
			return
		}
		pref := commandShellPreference(next)
		commitSettingsControl(st, func(cfg *config.Config) { cfg.Workbench.CommandShell = pref })
	})
}

func (t commandShellControl) reset(cfg *config.Config) {
	cfg.Workbench.CommandShell = ""
}

func commandShellOptions(current string, available []string) (options []string, selected string) {
	autoLabel := locale.T("setPageAuto")
	options, selected = []string{autoLabel}, autoLabel
	for _, pref := range available {
		var label string
		switch pref {
		case "git-bash":
			label = "Git Bash"
		case "pwsh":
			label = "PowerShell 7"
		case "powershell":
			label = "Windows PowerShell"
		default:
			continue
		}
		options = append(options, label)
		if pref == current {
			selected = label
		}
	}
	return options, selected
}

func commandShellPreference(label string) string {
	switch label {
	case "Git Bash":
		return "git-bash"
	case "PowerShell 7":
		return "pwsh"
	case "Windows PowerShell":
		return "powershell"
	}
	return ""
}

type workbenchInjectDoc struct {
	refID    string // 配置中保存的 key
	title    string // 展示标题
	standard bool
	exists   bool
}

// workbenchContextInjectEntries 把清单展开为注入开关列表：四篇标准文档在前（缺失也列出），自定义文档在后。
// refID 与注入侧 BuildGuidanceWithOptions 使用的 key 对齐：标准文档为名称，自定义文档为 docs/<file>。
func workbenchContextInjectEntries(manifest *projctx.Manifest) []workbenchInjectDoc {
	if manifest == nil {
		return nil
	}
	var docs []workbenchInjectDoc
	for _, info := range manifest.Standard() {
		docs = append(docs, workbenchInjectDoc{refID: info.RefID(), title: info.Title, standard: true, exists: info.Exists})
	}
	for _, info := range manifest.Custom() {
		docs = append(docs, workbenchInjectDoc{refID: info.RefID(), title: info.Title, exists: info.Exists})
	}
	return docs
}

// contextInjectDocKey 把配置中保存的注入 key 规整为文档 refID；无法识别时原样返回。
// 历史配置里自定义文档按文件名保存（notes.md），这里规整为 docs/notes.md 以兼容旧值。
func contextInjectDocKey(name string) string {
	// docs/ 下的自定义文档不能交给 ParseRef：它去掉前缀后会按标准名匹配，docs/notes.md 会被当成标准文档 notes。
	if strings.HasPrefix(name, projctx.DocsDir+"/") {
		return name
	}
	ref, err := projctx.ParseRef(name)
	if err != nil {
		return name
	}
	if ref.Standard {
		return ref.Info.Name
	}
	return projctx.DocsDir + "/" + ref.Name
}

// contextInjectDocEnabled 判断文档是否已被选入注入列表；name 可以是 refID 或历史保存的文件名。
func contextInjectDocEnabled(names []string, name string) bool {
	want := contextInjectDocKey(name)
	for _, n := range names {
		if n == name || contextInjectDocKey(n) == want {
			return true
		}
	}
	return false
}

// setContextInjectDocEnabled 按开关状态增删注入文档，保持其余顺序不变；name 以 refID 形式保存。
func setContextInjectDocEnabled(names []string, name string, enabled bool) []string {
	key := contextInjectDocKey(name)
	out := make([]string, 0, len(names)+1)
	for _, n := range names {
		if n == key || n == name || contextInjectDocKey(n) == key {
			continue
		}
		out = append(out, n)
	}
	if enabled {
		out = append(out, key)
	}
	return out
}
