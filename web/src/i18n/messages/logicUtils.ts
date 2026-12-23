import { defineMessages } from '../index';

export const logicUtilsMessages = defineMessages({
  'zh-Hans': {
    // backgroundWait.ts
    backgroundWaitPlaceholder: '后台任务运行中，完成后自动继续；也可以直接输入',
    idleComposerPlaceholder: '继续输入消息…',
    waitingBackground: (count: number) => `等待后台 · ${count} 项`,

    // continuation.ts
    lastTurnFailedStatus: '上一轮失败',
    lastTurnFailedTooltip: '从失败处继续',
    lastTurnInterruptedStatus: '上一轮已中断',
    lastTurnInterruptedTooltip: '继续上一轮',

    // date.ts
    justNow: '刚刚',
    secondsAgo: (s: number) => `${s} 秒前`,
    minutesAgo: (m: number) => `${m} 分钟前`,
    hoursAgo: (h: number) => `${h} 小时前`,
    yesterdayTime: (hhmm: string) => `昨天 ${hhmm}`,

    // diffStats.ts
    changeStatsFiles: (files: number) => `${files} 个文件`,

    // installHint.ts
    installHintInsecureTitle: '当前为明文入口',
    installHintTitle: '添加到主屏幕',
    installHintInsecureBody:
      '安装到主屏幕和通知需要 HTTPS。可在 Mac 的 设置 › 远程控制 中开启 Tailscale，或在「自定义域名 HTTPS」中配置域名，然后用 https 地址重新打开。',
    installHintIosBody:
      '点 Safari 底部的分享按钮，选择“添加到主屏幕”。从主屏幕打开后才能接收通知，并需要在应用内重新配对一次。',
    installHintOtherBody:
      '在浏览器菜单里选择“安装应用”或“添加到主屏幕”，之后可像应用一样打开。',

    // lazyMermaid.ts
    mermaidNotReady: 'mermaid 全局对象未就绪',
    mermaidLoadFailed: '加载 mermaid.min.js 失败',

    // markdown.ts
    swarmFallbackTask: '子任务',

    // mediaChunks.ts
    mediaAborted: '已取消',
    mediaUnsupportedType: '浏览器不支持该图片格式',
    mediaOffsetInvalid: '图片读取偏移量异常',
    mediaChunkReadFailed: '读取图片分块失败',
    mediaChunkVerifyFailed: '图片分块校验失败',

    // modelIndex.ts
    providerUnavailable: 'Provider 不可用',

    // pastedText.ts
    pastedPlaceholder: (seq: number, lines: number) => `[粘贴文本 #${seq} · ${lines} 行]`,

    // pushRow.ts
    pushReadyDesc: '会话等待你处理或运行结束时，在这台设备上收到通知',
    pushNeedsHttpsDesc: '通知需要 HTTPS 入口',
    pushIosAddToHomeDesc: 'iOS 需先添加到主屏幕，并从主屏幕打开后才能开启通知',
    pushUnsupportedDesc: '当前浏览器或 Mac 端不支持推送通知',
    pushDeniedDesc: '通知权限已被浏览器拒绝，请在浏览器或系统设置里允许本站通知后重试',

    // quotaPace.ts
    weekdaySun: '周日',
    weekdayMon: '周一',
    weekdayTue: '周二',
    weekdayWed: '周三',
    weekdayThu: '周四',
    weekdayFri: '周五',
    weekdaySat: '周六',
    tomorrow: '明天',
    resettingSoon: '即将重置',
    compactResetDuration: (dur: string) => `${dur} 重置`,
    compactResetDay: (day: string) => (day.includes('/') ? `${day} 重置` : `${day}重置`),
    limitResetHoursMinutes: (hours: number, minutes: number) => `${hours} 小时 ${minutes} 分钟后重置`,
    limitResetMinutes: (minutes: number) => `${minutes} 分钟后重置`,
    limitResetWeekdayTime: (weekday: string, hhmm: string) => `${weekday} ${hhmm} 重置`,
    limitResetMonthDay: (month: number, day: number) => `${month}月${day}日 重置`,
    paceWithinOneMin: '1 分钟内',
    paceInMinutes: (minutes: number) => `约 ${minutes} 分钟后`,
    paceInHoursMinutes: (hours: number, minutes: number) => `约 ${hours} 时 ${minutes} 分后`,
    paceInHours: (hours: number) => `约 ${hours} 小时后`,
    paceInDays: (days: number) => `约 ${days} 天后`,
    paceRunOutRel: (rel: string) => `预计${rel}用尽`,
    paceRunOutEarly: '预计将提前用尽',
    paceRunOutWeek: (runOutDay: string, resetDay: string) => `${runOutDay}用尽 · ${resetDay}重置`,
    quotaBalanceWithUnit: (value: string, unit: string) => `剩余 ${value} ${unit}`,
    quotaBalance: (value: string) => `剩余 ${value}`,
    quotaExhausted: '已用尽',
    compactRunOutDay: (day: string) => (day.includes('/') ? `${day} 用尽` : `${day}用尽`),
    compactRunOutDuration: (dur: string) => `${dur} 用尽`,
    compactRunOutBeforeDay: (day: string) => `${day}前用尽`,
    compactRunningOut: '将用尽',
    quotaUnlimited: '不限量',
    periodWeekShort: '周',
    periodDayShort: '日',
    periodMonthShort: '月',
    quotaFallbackLabel: '额度',

    // slashCommands.ts
    artifactTypeData: '看板',
    artifactTypeDesign: '设计',
    artifactTypeDesignSystem: '设计系统',
    artifactTypeDocs: '文档',
    artifactTypeMotion: '动画',
    artifactTypePage: '网页',
    artifactTypeSheets: '表格',
    artifactTypeSlides: '幻灯片',
    artifactTypeWhiteboard: '白板',
    slashHintModel: '打开模型选择',
    slashHintEffort: 'low | medium | high',
    slashHintExport: '导出为 Markdown/JSON',
    slashHintCopy: '复制会话 Markdown',
    slashHintPlan: '<任务描述>',
    slashHintCompact: '[保留重点]',
    slashHintForward: '转发到新会话',
    slashHintOpenArtifact: '<类型> <制作内容>',
    fileMetaIgnored: '已忽略',
    slashGroupLocal: '本地操作',
    slashGroupChatAndProvider: '会话与 Provider',

    // stewardIdentity.ts
    stewardFallbackName: '总管',

    // taskFilter.ts
    filterEnabled: '已启用',
    filterPaused: '已暂停',

    // taskStatus.ts
    unknownStatus: '未知状态',
    colTodo: '待办',
    colInProgress: '进行中',
    colNeedsYou: '待你处理',
    colReview: '待审阅',
    colDone: '已完成',
    taskNeedsApproval: '待审批',
    taskWaiting: '等待中',
    taskRejected: '已驳回',
    taskFailed: '失败',
    taskCancelled: '已取消',
    goalPlanning: '规划中',
    goalPlanFailed: '规划失败',
    goalPlanReview: '方案待审',
    goalPaused: '已暂停',
    runRunning: '运行中',
    runSuccess: '成功',
    runStopped: '已停止',
    runSkipped: '已跳过',
    runUnknown: '未知',
    attThreadStalled: '会话卡住',
    attThreadFailed: '会话出错',
    attThreadQuota: '额度用尽',
    attThreadApproval: '等待审批',
    attKanbanFailed: '看板失败',
    attKanbanNeedsApproval: '看板待审批',
    attKanbanReview: '看板待验收',
    attKanbanPlanFailed: '规划失败',
    attAutomationFailed: '自动化失败',
    attAutomationFinished: '自动化完成',
    attBeeFailed: '子代理失败',
    attMergeReviewPending: '合并待审阅',
    attThreadNoProgress: '任务无进展',
    attThreadLandConflict: '合入受阻',
    attOther: '其他',

    // threadExport.ts
    exportDegradeNote:
      '> 本会话过长，导出已自动降级：工具输出截断 → 丢弃终端输出 → 工具调用折叠成计数 → 思考只保留头尾，较早回合先降级。\n',
    exportDefaultFileName: 'mcode-会话',
    exportRoleUser: '## 用户',
    exportRoleAssistant: '## 助手',
    exportDetailsSummary: '工具/推理',
    exportUnnamedMedia: '未命名附件',
    exportMediaLine: (label: string) => `- 附件：${label}`,
    exportTruncatedSuffix: '\n…（已截断）',
    exportOmittedMiddle: '\n…（已省略中间内容）…\n',
    exportMetaChatId: (id: string) => `- 会话 ID：${id}`,
    exportMetaUpdatedAt: (time: string) => `- 更新时间：${time}`,
    exportMetaExportedAt: (time: string) => `- 导出时间：${time}`,
    exportOmittedTools: (omitted: number) => `\n> 已省略 ${omitted} 条工具调用记录\n`,
    exportBudgetMarker: '\n…（已按长度预算截断）\n',
    exportHtmlLang: 'zh-CN',

    // threadMention.ts
    mentionJustNow: '刚刚',
    mentionMinutesAgo: (m: number) => `${m}分钟前`,
    mentionHoursAgo: (h: number) => `${h}小时前`,
    mentionDaysAgo: (d: number) => `${d}天前`,
    unnamedChat: '未命名会话',

    // threadRowStatus.ts
    rowStatusPendingApproval: '待审批',
    rowStatusNeedsInput: '待回答',
    rowStatusFailed: '失败',
    rowStatusRunning: '运行中',
    rowStatusWaitingBg: (count: number) => `等待 ${count} 个后台任务`,
    rowStatusUnread: '未读',
    rowStatusPinned: '置顶',
    rowStatusRecentActivity: (text: string) => `最近活动 ${text}`,
    rowStatusJoiner: '，',

    // unreadCount.ts
    unreadMaxPlus: (max: number) => `${max}+ 条新消息`,
    unreadCount: (n: number) => `${n} 条新消息`
  },
  en: {
    // backgroundWait.ts
    backgroundWaitPlaceholder: 'Background tasks running; will resume when done, or type to steer',
    idleComposerPlaceholder: 'Type a message…',
    waitingBackground: (count: number) => (count === 1 ? 'Waiting · 1 bg task' : `Waiting · ${count} bg tasks`),

    // continuation.ts
    lastTurnFailedStatus: 'Last turn failed',
    lastTurnFailedTooltip: 'Resume from failure',
    lastTurnInterruptedStatus: 'Last turn interrupted',
    lastTurnInterruptedTooltip: 'Resume last turn',

    // date.ts
    justNow: 'Just now',
    secondsAgo: (s: number) => (s === 1 ? '1s ago' : `${s}s ago`),
    minutesAgo: (m: number) => (m === 1 ? '1 min ago' : `${m} mins ago`),
    hoursAgo: (h: number) => (h === 1 ? '1 hour ago' : `${h} hours ago`),
    yesterdayTime: (hhmm: string) => `Yesterday ${hhmm}`,

    // diffStats.ts
    changeStatsFiles: (files: number) => (files === 1 ? '1 file' : `${files} files`),

    // installHint.ts
    installHintInsecureTitle: 'Unencrypted Entry',
    installHintTitle: 'Add to Home Screen',
    installHintInsecureBody:
      'HTTPS is required for Home Screen install and notifications. Enable Tailscale or configure a custom HTTPS domain in Mac Settings › Remote Control, then reopen via https.',
    installHintIosBody:
      'Tap the Share button at the bottom of Safari and choose "Add to Home Screen". Open from Home Screen to receive notifications, then pair again in the app.',
    installHintOtherBody:
      'Choose "Install app" or "Add to Home Screen" from your browser menu to use it like an app.',

    // lazyMermaid.ts
    mermaidNotReady: 'mermaid global object is not ready',
    mermaidLoadFailed: 'Failed to load mermaid.min.js',

    // markdown.ts
    swarmFallbackTask: 'Subtask',

    // mediaChunks.ts
    mediaAborted: 'Cancelled',
    mediaUnsupportedType: 'Unsupported image format in this browser',
    mediaOffsetInvalid: 'Invalid image read offset',
    mediaChunkReadFailed: 'Failed to read image chunk',
    mediaChunkVerifyFailed: 'Image chunk verification failed',

    // modelIndex.ts
    providerUnavailable: 'Provider unavailable',

    // pastedText.ts
    pastedPlaceholder: (seq: number, lines: number) =>
      lines === 1 ? `[Pasted text #${seq} · 1 line]` : `[Pasted text #${seq} · ${lines} lines]`,

    // pushRow.ts
    pushReadyDesc: 'Get notified on this device when a Chat needs your input or finishes running',
    pushNeedsHttpsDesc: 'Notifications require an HTTPS entry',
    pushIosAddToHomeDesc: 'On iOS, add to Home Screen first and open from there to enable notifications',
    pushUnsupportedDesc: 'Push notifications are not supported by this browser or Mac',
    pushDeniedDesc: 'Notification permission was denied. Allow notifications for this site in browser or system settings and retry.',

    // quotaPace.ts
    weekdaySun: 'Sun',
    weekdayMon: 'Mon',
    weekdayTue: 'Tue',
    weekdayWed: 'Wed',
    weekdayThu: 'Thu',
    weekdayFri: 'Fri',
    weekdaySat: 'Sat',
    tomorrow: 'Tomorrow',
    resettingSoon: 'Resetting soon',
    compactResetDuration: (dur: string) => `Resets in ${dur}`,
    compactResetDay: (day: string) => `Resets ${day}`,
    limitResetHoursMinutes: (hours: number, minutes: number) =>
      `Resets in ${hours}h ${minutes}m`,
    limitResetMinutes: (minutes: number) => (minutes === 1 ? 'Resets in 1 min' : `Resets in ${minutes} mins`),
    limitResetWeekdayTime: (weekday: string, hhmm: string) => `Resets ${weekday} ${hhmm}`,
    limitResetMonthDay: (month: number, day: number) => `Resets ${month}/${day}`,
    paceWithinOneMin: 'within 1 min',
    paceInMinutes: (minutes: number) => (minutes === 1 ? 'in ~1 min' : `in ~${minutes} mins`),
    paceInHoursMinutes: (hours: number, minutes: number) => `in ~${hours}h ${minutes}m`,
    paceInHours: (hours: number) => (hours === 1 ? 'in ~1 hour' : `in ~${hours} hours`),
    paceInDays: (days: number) => (days === 1 ? 'in ~1 day' : `in ~${days} days`),
    paceRunOutRel: (rel: string) => `Est. out ${rel}`,
    paceRunOutEarly: 'Est. to run out early',
    paceRunOutWeek: (runOutDay: string, resetDay: string) => `Out ${runOutDay} · Resets ${resetDay}`,
    quotaBalanceWithUnit: (value: string, unit: string) => `${value} ${unit} left`,
    quotaBalance: (value: string) => `${value} left`,
    quotaExhausted: 'Exhausted',
    compactRunOutDay: (day: string) => `Out ${day}`,
    compactRunOutDuration: (dur: string) => `Out in ${dur}`,
    compactRunOutBeforeDay: (day: string) => `Out before ${day}`,
    compactRunningOut: 'Low',
    quotaUnlimited: 'Unlimited',
    periodWeekShort: 'Wk',
    periodDayShort: 'Day',
    periodMonthShort: 'Mo',
    quotaFallbackLabel: 'Usage',

    // slashCommands.ts
    artifactTypeData: 'Data',
    artifactTypeDesign: 'Design',
    artifactTypeDesignSystem: 'Design System',
    artifactTypeDocs: 'Docs',
    artifactTypeMotion: 'Motion',
    artifactTypePage: 'Page',
    artifactTypeSheets: 'Sheets',
    artifactTypeSlides: 'Slides',
    artifactTypeWhiteboard: 'Whiteboard',
    slashHintModel: 'Open Model picker',
    slashHintEffort: 'low | medium | high',
    slashHintExport: 'Export as Markdown/JSON',
    slashHintCopy: 'Copy Chat Markdown',
    slashHintPlan: '<task description>',
    slashHintCompact: '[focus]',
    slashHintForward: 'Forward to new Chat',
    slashHintOpenArtifact: '<type> <what to make>',
    fileMetaIgnored: 'Ignored',
    slashGroupLocal: 'Local Actions',
    slashGroupChatAndProvider: 'Chat & Provider',

    // stewardIdentity.ts
    stewardFallbackName: 'Steward',

    // taskFilter.ts
    filterEnabled: 'Enabled',
    filterPaused: 'Paused',

    // taskStatus.ts
    unknownStatus: 'Unknown',
    colTodo: 'To Do',
    colInProgress: 'In Progress',
    colNeedsYou: 'Needs You',
    colReview: 'Review',
    colDone: 'Done',
    taskNeedsApproval: 'Needs Approval',
    taskWaiting: 'Waiting',
    taskRejected: 'Rejected',
    taskFailed: 'Failed',
    taskCancelled: 'Cancelled',
    goalPlanning: 'Planning',
    goalPlanFailed: 'Plan Failed',
    goalPlanReview: 'Plan Review',
    goalPaused: 'Paused',
    runRunning: 'Running',
    runSuccess: 'Succeeded',
    runStopped: 'Stopped',
    runSkipped: 'Skipped',
    runUnknown: 'Unknown',
    attThreadStalled: 'Chat stalled',
    attThreadFailed: 'Chat failed',
    attThreadQuota: 'Usage exhausted',
    attThreadApproval: 'Needs Approval',
    attKanbanFailed: 'Board failed',
    attKanbanNeedsApproval: 'Board needs approval',
    attKanbanReview: 'Board needs review',
    attKanbanPlanFailed: 'Plan failed',
    attAutomationFailed: 'Automation failed',
    attAutomationFinished: 'Automation finished',
    attBeeFailed: 'Bee failed',
    attMergeReviewPending: 'Merge review pending',
    attThreadNoProgress: 'No progress',
    attThreadLandConflict: 'Merge blocked',
    attOther: 'Other',

    // threadExport.ts
    exportDegradeNote:
      '> This Chat was too long and export was degraded automatically: tool output truncated -> terminal output dropped -> tool calls collapsed to counts -> thinking trimmed to head/tail, older turns degraded first.\n',
    exportDefaultFileName: 'mcode-chat',
    exportRoleUser: '## User',
    exportRoleAssistant: '## Assistant',
    exportDetailsSummary: 'Tool/Reasoning',
    exportUnnamedMedia: 'Untitled attachment',
    exportMediaLine: (label: string) => `- Attachment: ${label}`,
    exportTruncatedSuffix: '\n… (truncated)',
    exportOmittedMiddle: '\n… (middle omitted) …\n',
    exportMetaChatId: (id: string) => `- Chat ID: ${id}`,
    exportMetaUpdatedAt: (time: string) => `- Updated: ${time}`,
    exportMetaExportedAt: (time: string) => `- Exported: ${time}`,
    exportOmittedTools: (omitted: number) =>
      omitted === 1 ? '\n> Omitted 1 tool call\n' : `\n> Omitted ${omitted} tool calls\n`,
    exportBudgetMarker: '\n… (truncated to fit length budget)\n',
    exportHtmlLang: 'en',

    // threadMention.ts
    mentionJustNow: 'Just now',
    mentionMinutesAgo: (m: number) => `${m}m ago`,
    mentionHoursAgo: (h: number) => `${h}h ago`,
    mentionDaysAgo: (d: number) => `${d}d ago`,
    unnamedChat: 'Untitled Chat',

    // threadRowStatus.ts
    rowStatusPendingApproval: 'Needs Approval',
    rowStatusNeedsInput: 'Needs Input',
    rowStatusFailed: 'Failed',
    rowStatusRunning: 'Running',
    rowStatusWaitingBg: (count: number) =>
      count === 1 ? 'Waiting on 1 background task' : `Waiting on ${count} background tasks`,
    rowStatusUnread: 'Unread',
    rowStatusPinned: 'Pinned',
    rowStatusRecentActivity: (text: string) => `Last active ${text}`,
    rowStatusJoiner: ', ',

    // unreadCount.ts
    unreadMaxPlus: (max: number) => `${max}+ new messages`,
    unreadCount: (n: number) => (n === 1 ? '1 new message' : `${n} new messages`)
  }
});
