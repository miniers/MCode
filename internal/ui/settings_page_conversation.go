package mcodeui

import (
	"slices"
	"strconv"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"mcode/internal/config"
	"mcode/internal/locale"
)

func askCompactOnResumeVisible(st *SettingsState) bool {
	if st == nil {
		return true
	}
	st.domainSignal(settingsDomainCfg).Get()
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.Session.AskCompactOnResume()
}

func showReasoningVisible(st *SettingsState) bool {
	if st == nil {
		return true
	}
	st.domainSignal(settingsDomainCfg).Get()
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.Session.ShowReasoningEnabled()
}

func contextGuidanceVisible(st *SettingsState) bool {
	if st == nil {
		return true
	}
	st.domainSignal(settingsDomainCfg).Get()
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.Workbench.ContextGuidanceEnabled()
}

// advancedConversation 是会话与指令页的高级设置。
var advancedConversation = settingsSection{
	ID:        "advanced.conversation",
	Title:     "高级",
	TitleKey:  "setPageAdvanced",
	Collapsed: true,
	Rows: []setting{
		{
			ID:       "row-ask-compact-before-resume",
			TitleKey: "setPageConvAskCompactResume",
			Aliases:  []string{"压缩", "上下文", "旧会话", "继续", "恢复", "长时间未活动"},
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.AskCompactBeforeResume }, true)),
		},
		{
			ID:       "row-compact-suggest-percent",
			TitleKey: "setPageConvCompactPercent",
			Aliases:  []string{"压缩", "上下文", "阈值", "比例", "上限", "tokens", "compact"},
			Visible:  askCompactOnResumeVisible,
			Control:  number(val(func(c *config.Config) *int { return &c.Session.CompactSuggestPercent }, config.DefaultCompactSuggestPercent), "%", config.MinCompactSuggestPercent, config.MaxCompactSuggestPercent),
		},
		{
			ID:       "row-compact-suggest-max",
			TitleKey: "setPageConvCompactMax",
			Aliases:  []string{"压缩", "上下文", "阈值", "比例", "上限", "tokens", "compact"},
			Visible:  askCompactOnResumeVisible,
			Control:  number(val(func(c *config.Config) *int { return &c.Session.CompactSuggestMaxK }, config.DefaultCompactSuggestMaxK), "k tokens", config.MinCompactSuggestMaxK, config.MaxCompactSuggestMaxK),
		},
		{
			ID:       "row-context-inject-budget",
			TitleKey: "setPageWbInjectMaxChars",
			Aliases:  []string{"项目文档", "注入", "字符", "上限", "context", "最大"},
			Visible:  contextGuidanceVisible,
			Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Workbench.ContextInjectMaxCharacters }, config.DefaultContextInjectMaxCharacters), func() string { return locale.T("setPageWbUnitChars") }, config.MinContextInjectMaxCharacters, config.MaxContextInjectMaxCharacters),
		},
		{
			ID:       "row-pin-sent-message",
			TitleKey: "setPageConvPinSent",
			Aliases:  []string{"置顶", "滚动", "发送", "时间线", "跟随", "pin"},
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.PinSentMessage }, false)),
		},
		{
			ID:       "row-confirm-delete",
			TitleKey: "setPageConvConfirmDelete",
			Aliases:  []string{"删除", "确认", "弹窗", "删除会话"},
			Control:  toggle(val(func(c *config.Config) *bool { return &c.Archive.ConfirmBeforeDeleting }, true)),
		},
	},
}

// pageConversation 是「会话与指令」页：回复与思考、输入与发送、指令与上下文、保留与归档、高级。
var pageConversation = settingsPage{
	ID:       "conversation",
	Title:    "会话与指令",
	TitleKey: "setCoreNavConversation",
	Icon:     IconMessageSquarePlus(),
	Keywords: []string{
		"conversation", "session", "chat", "thread", "reasoning", "thinking",
		"compact", "concise", "concise-replies", "verbose", "comments", "replies",
		"queue", "insert", "finish", "finished", "done", "dormant",
		"confirm", "会话", "对话", "思考", "排队", "压缩", "限额", "完成", "删除",
		"instructions", "agents.md", "guidance", "context", "inject", "全局指令", "提示词", "项目文档", "注入",
	},
	Sections: []settingsSection{
		{
			ID:       "conversation.reply",
			Title:    "回复与思考",
			TitleKey: "setPageConvSecReply",
			Rows: []setting{
				{
					ID:       "row-show-reasoning",
					TitleKey: "setPageConvShowReasoning",
					Aliases:  []string{"思考", "思考过程", "步骤", "展开", "推理", "thinking"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.ShowReasoning }, true)),
				},
				{
					ID:       "row-auto-collapse-reasoning",
					TitleKey: "setPageConvAutoCollapseReasoning",
					Aliases:  []string{"折叠", "思考", "收起", "展开", "自动", "thinking"},
					Visible:  showReasoningVisible,
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.AutoCollapseReasoning }, true)),
				},
				{
					ID:       "row-concise-replies",
					TitleKey: "setPageConvConciseReplies",
					Aliases:  []string{"简洁", "精简", "回复", "提示词", "注释", "concise", "verbose"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.ConciseRepliesEnabled }, false)),
				},
				{
					ID:       "row-readable-plan",
					TitleKey: "setPageConvReadablePlan",
					Aliases:  []string{"计划", "格式", "易读", "原生", "plan", "format"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.ReadablePlanEnabled }, true)),
				},
				{
					ID:       "row-reply-language",
					TitleKey: "setPageConvReplyLanguage",
					Aliases:  []string{"语言", "中文", "英文", "language", "English"},
					Control: choice(
						ptr(func(c *config.Config) **string { return &c.Session.ReplyLanguage }, config.ReplyLanguageUI),
						[]choiceOption{
							{Value: config.ReplyLanguageUI, LabelKey: "setPageConvReplyLangUI"},
							{Value: config.ReplyLanguageZhCN, Label: i18n.Autonym("zh-Hans")},
							{Value: config.ReplyLanguageEn, Label: "English"},
							{Value: config.ReplyLanguageOff, LabelKey: "setPageConvReplyLangOff"},
						},
					),
				},
			},
		},
		{
			ID:       "conversation.messages",
			Title:    "输入与发送",
			TitleKey: "setPageConvSecMessages",
			Rows: []setting{
				{
					ID:       "row-composer-send-key",
					TitleKey: "setPageConvSendKey",
					Aliases:  []string{"回车", "换行", "快捷键", "Shift", "Enter", "发送"},
					Control: choice(
						val(func(c *config.Config) *string { return &c.Session.ComposerSendKey }, config.ComposerSendKeyEnter),
						[]choiceOption{
							{Value: config.ComposerSendKeyEnter, Label: "Enter"},
							{Value: config.ComposerSendKeyShiftEnter, Label: "Shift+Enter"},
						},
					),
				},
				{
					ID:       "row-running-send-mode",
					TitleKey: "setPageConvRunningSendMode",
					Aliases:  []string{"排队", "队列", "回车", "中断", "轮次", "插入", "回合", "注入", "queue", "insert", "interrupt"},
					Control: choice(
						bindCustom("insert",
							func(c *config.Config) string {
								if c.Session.InsertIntoRunningTurn {
									return "insert"
								}
								if c.Session.QueueWhileRunning {
									return "queue"
								}
								return "interrupt"
							},
							func(c *config.Config, mode string) {
								switch mode {
								case "insert":
									c.Session.InsertIntoRunningTurn = true
									c.Session.QueueWhileRunning = true
								case "queue":
									c.Session.InsertIntoRunningTurn = false
									c.Session.QueueWhileRunning = true
								case "interrupt":
									c.Session.InsertIntoRunningTurn = false
									c.Session.QueueWhileRunning = false
								}
							},
							func(c *config.Config) {
								c.Session.InsertIntoRunningTurn = true
								c.Session.QueueWhileRunning = true
							},
						),
						[]choiceOption{
							{Value: "insert", LabelKey: "setPageConvRunningSendInsert"},
							{Value: "queue", LabelKey: "setPageConvRunningSendQueue"},
							{Value: "interrupt", LabelKey: "setPageConvRunningSendInterrupt"},
						},
					),
				},
				{
					ID:       "row-auto-continue-after-limit",
					TitleKey: "setPageConvAutoContinue",
					Aliases:  []string{"额度", "限额", "配额", "续跑", "自动", "limit"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Session.AutoContinueAfterLimit }, false)),
				},
				{
					ID:       "row-quick-replies",
					Title:    "快捷回复",
					TitleKey: "setPageConvQuickReplies",
					Aliases:  []string{"快捷回复", "常用回复", "常用语", "短语", "quick", "reply", "replies", "canned", "snippet", "template"},
					Control: link(func(st *SettingsState) string {
						return locale.T("setPageCountItems", "count", len(st.cfg.QuickReplies))
					}, "quick-replies"),
				},
			},
		},
		{
			ID:       "conversation.instructions",
			Title:    "指令与上下文",
			TitleKey: "setPageConvSecInstructions",
			Rows: []setting{
				{
					ID:      "row-global-instructions",
					Title:   "AGENTS.md",
					Aliases: []string{"全局指令", "全局提示词", "系统提示词", "AGENTS.md", "instructions", "prompt"},
					Control: globalInstructionsControl{},
				},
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
					Visible:  contextGuidanceVisible,
					Control:  workbenchDocsControl{},
				},
			},
		},
		{
			ID:       "conversation.retention",
			Title:    "保留与归档",
			TitleKey: "setPageConvSecRetention",
			Rows: []setting{
				{
					ID:       "row-auto-dormant-days",
					TitleKey: "setPageConvAutoDormantDays",
					Aliases:  []string{"自动休眠", "天数", "归档"},
					Control:  autoDormantControl{},
				},
				{
					ID:       "row-archive",
					TitleKey: "setPageConvArchivedChats",
					Aliases:  []string{"归档", "恢复", "删除"},
					Control:  link(archiveCountLabel, "archive"),
				},
			},
		},
		advancedConversation,
	},
}

// 注册到页面树放在 init 里：包级变量不能引用页面的初始值，否则会和渲染链形成初始化循环。
func init() { settingsTreePageDefs = append(settingsTreePageDefs, pageConversation) }

// renderPageConversation 渲染会话页；渲染器只认页面树，保留这个入口给既有调用方。
func renderPageConversation(st *SettingsState) {
	renderSettingsTreePage(st, pageConversation)
}

type logRetentionControl struct{}

func (logRetentionControl) render(st *SettingsState, _ setting) {
	renderLogRetentionControl(st)
}

func (logRetentionControl) reset(cfg *config.Config) {
	cfg.Retention.LogDays = nil
}

func renderLogRetentionControl(st *SettingsState) {
	// 下拉存天数（"0" 表示关闭），显示名交给 SelectNamed，不再从文案里解析数字。
	options := []string{"0", "30", "90", "180", "365"}
	readOpt := func() string {
		st.domainSignal(settingsDomainCfg).Get()
		st.cfgMu.Lock()
		days := st.cfg.Retention.LogRetentionDays()
		st.cfgMu.Unlock()
		return strconv.Itoa(max(days, 0))
	}
	curOpt := ui.Untrack(readOpt)
	if !slices.Contains(options, curOpt) {
		options = append(options, curOpt)
	}
	curSig := ui.NewSignal(curOpt)
	ui.Watch(readOpt, func(next, _ string) {
		curSig.Set(next)
	})
	ui.SelectNamed(curSig, options, func(v string) string {
		days, _ := strconv.Atoi(v)
		if days <= 0 {
			return locale.T("setPageOff")
		}
		return locale.T("setPageDaysCount", "count", days)
	}).Key("sel-log-retention-days").
		Label(locale.T("setPageConvLogRetention")).Style(s.MinWidth(settingsFieldWidth), s.MaxWidth(180))
	ui.Watch(curSig.Get, func(next, _ string) {
		val, _ := strconv.Atoi(next)
		st.cfgMu.Lock()
		curDays := st.cfg.Retention.LogRetentionDays()
		st.cfgMu.Unlock()
		if val != curDays {
			commitSettingsControl(st, func(cfg *config.Config) {
				cfg.Retention.LogDays = &val
			})
		}
	})
}
