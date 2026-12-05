package mcodeui

import (
	"fmt"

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
	st.cfgMu.Lock()
	defer st.cfgMu.Unlock()
	return st.cfg.Session.AskCompactOnResume()
}

// advancedConversation 是会话页的高级设置。
var advancedConversation = settingsSection{
	ID:       "advanced.conversation",
	Title:    "高级",
	TitleKey: "setPageAdvanced",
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
			ID:       "row-bee-message-retention",
			TitleKey: "setPageConvBeeRetention",
			Aliases:  []string{"压缩 30 天前的子代理消息", "保留", "压缩", "子代理", "bee", "30 天", "工具输出", "思考", "不可恢复", "主会话"},
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Retention.BeeMessages }, true)),
		},
		{
			ID:       "row-archived-bee-cleanup",
			TitleKey: "setPageConvArchivedBeeCleanup",
			Aliases:  []string{"子代理", "bee", "归档", "删除", "30 天", "空间"},
			Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Retention.ArchivedBees }, true)),
		},
		{
			ID:       "row-log-retention",
			TitleKey: "setPageConvLogRetention",
			Aliases:  []string{"日志", "汇报", "自动化", "决策", "保留", "删除", "空间", "90 天"},
			Control:  logRetentionControl{},
		},
	},
}

// pageConversation 是「会话」页：回复与思考、消息与排队、保留与归档。
var pageConversation = settingsPage{
	ID:       "conversation",
	Title:    "会话",
	TitleKey: "setCoreNavConversation",
	Icon:     IconMessageSquarePlus(),
	Keywords: []string{
		"conversation", "session", "chat", "thread", "reasoning", "thinking",
		"compact", "concise", "concise-replies", "verbose", "comments", "replies",
		"queue", "insert", "finish", "finished", "done", "dormant",
		"confirm", "会话", "对话", "思考", "排队", "压缩", "限额", "完成", "删除",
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
					// 字段是 *bool，choice 只绑定字符串；不新增控件能力前保留开关。
					Control: toggle(ptr(func(c *config.Config) **bool { return &c.Session.AutoCollapseReasoning }, true)),
				},
				{
					ID:       "row-concise-replies",
					TitleKey: "setPageConvConciseReplies",
					Aliases:  []string{"简洁", "精简", "回复", "提示词", "注释", "concise", "verbose"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.ConciseRepliesEnabled }, false)),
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
			Title:    "消息与排队",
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
					ID:       "row-queue-while-running",
					TitleKey: "setPageConvQueueWhileRunning",
					Aliases:  []string{"排队", "队列", "回车", "中断", "轮次", "queue"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Session.QueueWhileRunning }, true)),
				},
				{
					ID:       "row-insert-into-running-turn",
					TitleKey: "setPageConvInsertTurn",
					Aliases:  []string{"排队", "插入", "回合", "注入", "服务商", "insert", "turn"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Session.InsertIntoRunningTurn }, true)),
				},
				{
					ID:       "row-pin-sent-message",
					TitleKey: "setPageConvPinSent",
					Aliases:  []string{"置顶", "滚动", "发送", "时间线", "跟随", "pin"},
					Control:  toggle(ptr(func(c *config.Config) **bool { return &c.Session.PinSentMessage }, false)),
				},
				{
					ID:       "row-auto-continue-after-limit",
					TitleKey: "setPageConvAutoContinue",
					Aliases:  []string{"额度", "限额", "配额", "续跑", "自动", "limit"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Session.AutoContinueAfterLimit }, false)),
				},
				{
					ID:       "row-composer-attachment-limit",
					TitleKey: "setPageConvAttachmentLimit",
					Aliases:  []string{"附件", "图片", "文件", "数量", "上限", "attachment"},
					Control:  localizedNumber(val(func(c *config.Config) *int { return &c.Session.ComposerAttachmentLimit }, config.DefaultComposerAttachmentLimit), func() string { return locale.T("setPageConvUnitItems") }, 1, config.MaxComposerAttachmentLimit),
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
				{
					ID:       "row-confirm-delete",
					TitleKey: "setPageConvConfirmDelete",
					Aliases:  []string{"删除", "确认", "弹窗", "删除会话"},
					Control:  toggle(val(func(c *config.Config) *bool { return &c.Archive.ConfirmBeforeDeleting }, true)),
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
	offLabel := locale.T("setPageOff")
	options := []string{
		offLabel,
		locale.T("setPageDaysCount", "count", 30),
		locale.T("setPageDaysCount", "count", 90),
		locale.T("setPageDaysCount", "count", 180),
		locale.T("setPageDaysCount", "count", 365),
	}
	readOpt := func() (int, string) {
		st.domainSignal(settingsDomainCfg).Get()
		st.cfgMu.Lock()
		days := st.cfg.Retention.LogRetentionDays()
		st.cfgMu.Unlock()
		if days > 0 {
			return days, locale.T("setPageDaysCount", "count", days)
		}
		return 0, offLabel
	}
	var days int
	var curOpt string
	ui.Untrack(func() struct{} {
		days, curOpt = readOpt()
		return struct{}{}
	})
	if days > 0 {
		known := false
		for _, opt := range options {
			if opt == curOpt {
				known = true
				break
			}
		}
		if !known {
			options = append(options, curOpt)
		}
	}
	curSig := ui.NewSignal(curOpt)
	ui.Watch(func() string {
		_, opt := readOpt()
		return opt
	}, func(next, _ string) {
		curSig.Set(next)
	})
	ui.Select(curSig, options).Key("sel-log-retention-days").
		Label(locale.T("setPageConvLogRetention")).Style(ui.Style{MinWidth: s.Px(settingsFieldWidth), MaxWidth: 180})
	ui.Watch(curSig.Get, func(next, _ string) {
		val := 0
		if next != offLabel {
			fmt.Sscanf(next, "%d", &val)
		}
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
