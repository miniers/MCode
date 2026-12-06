package mcodeui

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"mcode/internal/config"
	"mcode/internal/git"
)

// advancedSourceControl 是版本控制的高级设置。
var advancedSourceControl = settingsSection{
	ID:       "advanced.sourceControl",
	Title:    "版本控制高级",
	TitleKey: "setExtScSecAdvanced",
	Rows: []setting{
		{
			ID:       "row-sc-init-submodules",
			TitleKey: "setExtScInitSubmodules",
			Aliases:  []string{"工作树", "子模块", "submodule", "worktree", "默认"},
			Lock:     "init-submodules",
			Control: gitToggleControl{
				b: ptr(func(c *config.Config) **bool { return &c.SourceControl.InitSubmodules }, true),
				sync: func(cfg *config.Config) {
					git.SetInitSubmodules(cfg.SourceControl.InitSubmodulesEnabled())
				},
			},
		},
		{
			ID:       "row-sc-clone-ignored",
			TitleKey: "setExtScCloneIgnored",
			Aliases:  []string{"工作树", "克隆", "依赖", "node_modules", "worktree", "APFS", "复制", "忽略"},
			Lock:     "clone-ignored-on-worktree",
			Enabled:  func(st *SettingsState) bool { return git.CloneIgnoredSupported() },
			Control: gitToggleControl{
				b: ptr(func(c *config.Config) **bool { return &c.SourceControl.CloneIgnoredOnWorktree }, true),
				sync: func(cfg *config.Config) {
					git.SetCloneIgnored(cfg.SourceControl.CloneIgnoredOnWorktreeEnabled(), cfg.SourceControl.CloneIgnoredPatternList())
				},
			},
		},
		{
			ID:       "row-sc-clone-ignored-patterns",
			TitleKey: "setExtScClonePatterns",
			Aliases:  []string{"工作树", "克隆", "目录", "glob", "node_modules", "逗号", "通配"},
			Lock:     "clone-ignored-on-worktree",
			Enabled: func(st *SettingsState) bool {
				return git.CloneIgnoredSupported() && st.cfg.SourceControl.CloneIgnoredOnWorktreeEnabled()
			},
			Control: gitPatternsControl{},
		},
	},
}

var pageSourceControl = settingsPage{
	ID:       "sourceControl",
	Title:    "版本与存储",
	TitleKey: "setCoreNavSourceControl",
	Icon:     IconGitBranch(),
	Keywords: []string{
		"git", "commit", "titles", "text generation", "clone",
		"repository", "repositories", "repo",
		"版本控制", "仓库", "分支", "worktree", "工作树",
		"存储", "清理", "空间", "storage", "cleanup", "trash", "废纸篓", "日志", "补丁", "会话残留",
	},
	Sections: []settingsSection{
		{
			ID:       "sourceControl.commit",
			Title:    "提交信息生成",
			TitleKey: "setExtScSecCommit",
			Rows: []setting{
				{
					ID:       "row-sc-generate-commit-msg",
					TitleKey: "setExtScGenerateCommitMsg",
					Aliases:  []string{"提交", "commit", "utility", "模型"},
					Lock:     "generate-commit-message",
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.SourceControl.GenerateCommitMessage }, true)),
				},
				{
					ID:       "row-sc-commit-instructions",
					TitleKey: "setExtScCommitInstructions",
					Aliases:  []string{"提交", "commit", "规范", "指令", "prompt"},
					Lock:     "commit-instructions",
					Control:  commitInstructionsControl{},
				},
				{
					ID:       "row-sc-commit-model",
					TitleKey: "setExtScCommitModel",
					Aliases:  []string{"模型", "model", "utility", "会话标题", "提交"},
					Control: resettableCustomControl{
						renderFn: func(st *SettingsState, s setting) {
							pickerKey := ui.NewMemo(func() string {
								st.domainSignal(settingsDomainPage).Get()
								st.domainSignal(settingsDomainCfg).Get()
								st.domainSignal(settingsDomainProviders).Get()
								catalog := settingsModelPickerCatalog(st)
								sel := modelSelectionFromConfig(st.cfg.SourceControl.CommitMessageModel)
								sel = resolveModelPickerSelection(catalog.Providers, sel, func() { st.publish(settingsDomainPage) })
								return fmt.Sprintf("%s|%s|%s|%t|%d", sel.Provider, sel.Model, sel.Effort, sel.Fast, len(catalog.Providers))
							})
							ui.DynamicOn(pickerKey.Get, func(_ string) {
								catalog := settingsModelPickerCatalog(st)
								providers := catalog.Providers
								sel := modelSelectionFromConfig(st.cfg.SourceControl.CommitMessageModel)
								sel = resolveModelPickerSelection(providers, sel, func() { st.publish(settingsDomainPage) })
								renderModelPicker(catalog.apply(ModelPickerProps{
									Mode:         ModelPickerSimple,
									KeyPrefix:    "sc-commit-",
									ScopeKey:     "sc-commit",
									Selection:    sel,
									CapsuleLabel: modelShortDisplayName(providers, sel.Provider, sel.Model),
									Tooltip:      modelCapsuleFullNameTip(s.resolved().Title, providers, sel),
									OnPickModel: func(_ ModelPickerSide, prov ProviderInfo, m ModelInfo) {
										saveCommitMessageModel(st, ModelSelection{Provider: prov.ID, Model: m.ID, Effort: sel.Effort, Fast: sel.Fast})
									},
									OnEffort: func(_ ModelPickerSide, effort string) {
										saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model, Effort: effort, Fast: sel.Fast})
									},
									OnToggleFast: func(ModelPickerSide) {
										saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model, Effort: sel.Effort, Fast: !sel.Fast})
									},
									OnReset: func(ModelPickerSide) {
										saveCommitMessageModel(st, ModelSelection{Provider: sel.Provider, Model: sel.Model})
									},
									Invalidate: func() { st.publish(settingsDomainPage) },
								}))
							})
						},
						resetFn: func(cfg *config.Config) {
							cfg.SourceControl.CommitMessageModel = config.ModelSelectionConfig{}
						},
					},
				},
			},
		},
		{
			ID:       "sourceControl.worktrees",
			Title:    "工作区与工作树",
			TitleKey: "setExtScSecWorktrees",
			Rows: []setting{
				{
					ID:       "row-sc-default-workspace-mode",
					TitleKey: "setExtScDefaultWorkspaceMode",
					Aliases:  []string{"工作区", "工作树", "worktree", "local", "本地", "独立", "新会话", "形态", "目录"},
					Lock:     "default-workspace-mode",
					Control: choice(val(func(c *config.Config) *string { return &c.SourceControl.DefaultWorkspaceMode }, config.WorkspaceModeLocal), []choiceOption{
						{Value: config.WorkspaceModeLocal, LabelKey: "setExtScModeLocal"},
						{Value: config.WorkspaceModeWorktree, LabelKey: "setExtScModeWorktree"},
					}),
				},
				{
					ID:       "row-sc-worktree-location",
					TitleKey: "setExtScWorktreeLocation",
					Aliases:  []string{"工作树", "worktree", "目录", "数据目录", "项目内"},
					Lock:     "worktree-location",
					Control: choice(val(func(c *config.Config) *string { return &c.SourceControl.WorktreeLocation }, config.WorktreeLocationCentral), []choiceOption{
						{Value: config.WorktreeLocationCentral, LabelKey: "setExtScLocCentral"},
						{Value: config.WorktreeLocationProject, LabelKey: "setExtScLocProject"},
					}),
				},
				{
					ID:       "row-sc-auto-cleanup-delete",
					TitleKey: "setExtScAutoCleanupDelete",
					Aliases:  []string{"工作树", "删除", "清理", "cleanup", "会话", "分支", "移除"},
					Lock:     "auto-cleanup-worktrees-on-delete",
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.SourceControl.AutoCleanupWorktreesOnDelete }, true)),
				},
				{
					ID:       "row-sc-auto-cleanup-merged",
					TitleKey: "setExtScAutoCleanupMerged",
					Aliases:  []string{"工作树", "合并", "清理", "merged", "cleanup", "分支", "任务"},
					Lock:     "auto-cleanup-merged-worktrees",
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.SourceControl.AutoCleanupMergedWorktrees }, true)),
				},
				{
					ID:       "row-sc-worktree-cleanup",
					TitleKey: "setExtScWorktreeCleanup",
					Aliases:  []string{"工作树", "清理", "worktree"},
					Control:  link(worktreeCleanupCount, "worktree"),
				},
			},
		},
		{
			ID:       "sourceControl.toolbar",
			Title:    "工具栏",
			TitleKey: "setExtScSecToolbar",
			Rows: []setting{
				{
					ID:       "row-sc-show-change-badge",
					TitleKey: "setExtScShowChangeBadge",
					Aliases:  []string{"角标", "徽标", "badge", "改动数", "Git 按钮", "数量"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.SourceControl.ShowChangeBadge }, true)),
				},
				{
					ID:       "row-sc-auto-fetch",
					TitleKey: "setExtScAutoFetch",
					Aliases:  []string{"fetch", "抓取", "远端", "同步", "git"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.SourceControl.AutoFetch }, true)),
				},
			},
		},
		advancedSourceControl,
	},
}

func init() {
	pageSourceControl.Sections = append(pageSourceControl.Sections, storageCleanupSection)
	settingsTreePageDefs = append(settingsTreePageDefs, pageSourceControl)
}

func renderPageSourceControl(st *SettingsState) {
	renderSettingsTreePage(st, pageSourceControl)
}

// commitInstructionsControl 保留多行输入：text 控件只有单行，附加说明需要整段编辑。
type commitInstructionsControl struct{}

func (commitInstructionsControl) render(st *SettingsState, s setting) {
	commitInstructionsControl{}.renderDisabled(st, s, false)
}

func (commitInstructionsControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	st.mu.Lock()
	st.cfgMu.Lock()
	draft := st.cfg.SourceControl.CommitInstructions
	st.cfgMu.Unlock()
	st.mu.Unlock()
	draftSig := ui.NewSignal(draft)
	TextField(TextFieldProps{
		Key:         s.ID + "-area",
		Value:       draftSig,
		Label:       s.resolved().Title,
		Placeholder: "Conventional Commits",
		Multiline:   true,
		MinLines:    3,
		MaxLines:    8,
		FillWidth:   true,
		Disabled:    func() bool { return disabled },
		OnChange: func(text string) {
			st.mu.Lock()
			st.cfgMu.Lock()
			st.cfg.SourceControl.CommitInstructions = text
			st.cfgMu.Unlock()
			st.mu.Unlock()
			st.noteTextEdit()
		},
	})
}

func (commitInstructionsControl) reset(cfg *config.Config) {
	cfg.SourceControl.CommitInstructions = ""
}

// resettableCustomControl 让复杂的现有控件也能参与页面树的重置。
type resettableCustomControl struct {
	renderFn func(st *SettingsState, s setting)
	resetFn  func(cfg *config.Config)
}

func (r resettableCustomControl) render(st *SettingsState, s setting) {
	r.renderFn(st, s)
}

func (r resettableCustomControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	r.renderFn(st, s)
}

func (r resettableCustomControl) reset(cfg *config.Config) {
	r.resetFn(cfg)
}

// gitToggleControl 在开关写入配置后同步 git 包的全局默认值。
type gitToggleControl struct {
	b    bind[bool]
	sync func(cfg *config.Config)
}

func (g gitToggleControl) render(st *SettingsState, s setting) {
	g.renderDisabled(st, s, false)
}

func (g gitToggleControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	old := g.b.value(&st.cfg)
	toggle(g.b).renderDisabled(st, s, disabled)
	if disabled || g.b.value(&st.cfg) == old {
		return
	}
	if g.sync != nil {
		g.sync(&st.cfg)
	}
}

func (g gitToggleControl) reset(cfg *config.Config) {
	g.b.reset(cfg)
	if g.sync != nil {
		g.sync(cfg)
	}
}

// gitPatternsControl 在文本写入配置后同步 git 包的忽略目录设置。
type gitPatternsControl struct{}

func (gitPatternsControl) bind() bind[string] {
	return bind[string]{
		field: func(c *config.Config) **string { return &c.SourceControl.CloneIgnoredPatterns },
		def:   config.DefaultCloneIgnoredPatterns,
	}
}

func (g gitPatternsControl) render(st *SettingsState, s setting) {
	g.renderDisabled(st, s, false)
}

func (g gitPatternsControl) renderDisabled(st *SettingsState, s setting, disabled bool) {
	old := st.cfg.SourceControl.CloneIgnoredPatternsText()
	text(g.bind(), config.DefaultCloneIgnoredPatterns).renderDisabled(st, s, disabled)
	if disabled || st.cfg.SourceControl.CloneIgnoredPatternsText() == old {
		return
	}
	git.SetCloneIgnored(st.cfg.SourceControl.CloneIgnoredOnWorktreeEnabled(), st.cfg.SourceControl.CloneIgnoredPatternList())
}

func (g gitPatternsControl) reset(cfg *config.Config) {
	// 目录名单是用户自己维护的列表数据，settingsResetKeepFields 也明确保留它；
	// 页面树重置不应把它改回默认值。
}

// modelSelectionFromConfig 把配置中的模型选择转换为组件使用的 ModelSelection。
func modelSelectionFromConfig(sel config.ModelSelectionConfig) ModelSelection {
	return ModelSelection{Provider: sel.Provider, Model: sel.Model, Effort: sel.Effort, Fast: sel.Fast}
}

// saveCommitMessageModel 持久化「提交信息 / 会话标题生成模型」的选择。
func saveCommitMessageModel(st *SettingsState, sel ModelSelection) {
	// 改 cfg 要同时持有 mu 与 cfgMu（顺序 mu → cfgMu），save 与 invalidate 在两把锁之外调。
	st.mu.Lock()
	st.cfgMu.Lock()
	st.cfg.SourceControl.CommitMessageModel = config.ModelSelectionConfig{
		Provider: sel.Provider,
		Model:    sel.Model,
		Effort:   sel.Effort,
		Fast:     sel.Fast,
	}
	st.cfgMu.Unlock()
	st.mu.Unlock()
	st.save()
	st.publish(settingsDomainPage, settingsDomainCfg)
}
