import { defineMessages } from '../index';

export const timelineMessages = defineMessages({
  'zh-Hans': {
    // 后台任务行
    commandFallback: '命令',
    backgroundPrefix: '后台',
    backgroundTaskCount: (n: number) => `${n} 项任务`,
    backgroundBeeCount: (n: number) => `${n} 个子智能体`,
    waitingBackgroundTasks: (n: number) => `等待 ${n} 个后台任务`,
    stop: '停止',
    collapseItemAria: (label: string) => `收起${label}`,
    expandItemAria: (label: string) => `展开${label}`,
    statusBackground: '后台',
    statusRunning: '运行中',
    stopping: '停止中…',
    stopFailed: '未能停止',
    openBeeAria: (name: string) => `打开子智能体 ${name}`,

    // 计划决策与提问卡片
    planPrefix: '计划',
    planApproved: '已批准',
    planRejected: '已驳回',
    planHandoff: '规划交接',
    planHandoffCopy: '复制',
    planHandoffCopied: '已复制',
    planHandoffCopyAria: '复制规划内容',
    planHandoffExpandAria: (title: string) => (title ? `展开规划交接：${title}` : '展开规划交接'),
    planHandoffCollapseAria: (title: string) => (title ? `收起规划交接：${title}` : '收起规划交接'),
    planReview: '规划复审',
    planReviewCopyAria: '复制复审内容',
    planReviewExpandAria: (title: string) => (title ? `展开规划复审：${title}` : '展开规划复审'),
    planReviewCollapseAria: (title: string) => (title ? `收起规划复审：${title}` : '收起规划复审'),
    skipped: '已跳过',
    questionTitle: '提问',
    questionLabel: '问',
    noQuestionText: '（无题目）',
    answerLabel: '答',
    unanswered: '未回答',

    // 运行图标
    running: '运行中',

    // 总管消息
    answerFailed: '回答失败',
    ignored: '已忽略',
    selectedAnswer: (selected: string, optionText?: string) =>
      `已选 ${selected}${optionText ? ` · ${optionText}` : ''}`,
    recommended: '推荐',
    ignore: '忽略',
    stewardResultLine: (title: string, status: 'done' | 'failed', summary: string) =>
      `${title}${status === 'failed' ? ' 没能完成：' : '：'}${summary}`,

    // 子代理完整汇报
    reportNotFound: '找不到这条子代理的完整汇报',
    reportLoadFailed: '读取汇报全文失败，请稍后重试',
    reportEmptyInArchive: '存档里没有这份汇报的全文',
    reportPartialNotice: '全文超过了单次返回上限，这里只显示前一部分',
    fullReportTitle: (name: string) => `${name} 的完整汇报`,
    collapseFullReport: '收起全文',
    expandFullReportTitle: '从宿主存档读取这份汇报的全文',
    loadingEllipsis: '读取中…',
    expandFullReport: '展开全文',
    reportTruncatedHint: (name: string) => `${name} 的汇报被截断，仅显示开头一段`,
    beeFallback: '子代理',

    // 工具内嵌 Diff
    missingFilePath: '（未提供文件路径）',
    editHunkLabel: (index: number, suffix: string) => `@@ 编辑 ${index}${suffix}`,
    collapse: '收起',
    expandDiffLines: (n: number) => `展开 ${n} 行`,
    tooManyDiffLines: (max: number) => `改动过多，仅显示前 ${max} 行`,

    // 回合步骤清单
    collapseChecklistAria: (done: number, total: number) => `收起步骤清单（已完成 ${done}/${total} 步）`,
    expandChecklistAria: (done: number, total: number) => `展开步骤清单（已完成 ${done}/${total} 步）`,
    checklistStepCount: (done: number, total: number) => `${done}/${total} 步`,
    inProgress: '进行中',
    turnChecklistAria: '回合步骤清单',

    // 回合改动文件卡
    editIterationHunk: (n: number) => `@@ 第 ${n} 次改动`,
    turnFilesChanged: (n: number) => `本回合改动 ${n} 个文件`,
    turnFilesTotalsTitle: (additions: number, deletions: number) =>
      `本回合共新增 ${additions} 行、删除 ${deletions} 行`,
    openChangedFileAria: (path: string) => `打开改动文件 ${path}`,
    moreFilesCount: (n: number) => `还有 ${n} 个`,

    // 回合完成统计条
    lessThanOneSecond: '不到 1 秒',
    durationSecondsDecimal: (seconds: string) => `${seconds} 秒`,
    durationSecondsInt: (seconds: number) => `${seconds} 秒`,
    durationMinutes: (minutes: number) => `${minutes} 分`,
    durationMinutesSeconds: (minutes: number, seconds: number) => `${minutes} 分 ${seconds} 秒`,
    turnDurationLabel: (duration: string) => `耗时 ${duration}`,
    turnToolsCount: (n: number) => `工具调用 ${n} 次`,
    turnFailedCount: (n: number) => `失败 ${n}`,
    turnEndedAt: (clock: string) => `结束 ${clock}`,

    // 时间线投影与摘要
    summaryThoughts: (n: number) => `思考 ${n} 次`,
    summaryCommands: (n: number) => `运行 ${n} 条命令`,
    summaryEdits: (n: number) => `编辑 ${n} 个文件`,
    summaryReads: (n: number) => `读取 ${n} 个文件`,
    summarySearches: (n: number) => `搜索 ${n} 次`,
    summaryOthers: (n: number) => `调用 ${n} 个工具`,
    summaryToolsFallback: (n: number) => `已运行 ${n} 个工具`,
    workRunningElapsed: (elapsed: string) => (elapsed === '' ? '已处理' : `已处理 ${elapsed}`),
    workCompletedElapsed: (elapsed: string) => (elapsed === '' ? '用时' : `用时 ${elapsed}`),
    segmentWorking: (summary: string) => `工作中 · ${summary}`,
    segmentRunningSuffix: (n: number) => ` 等 ${n} 条`,
    segmentRunning: (base: string, snippet: string, suffix: string) =>
      `${base} · 正在运行 ${snippet}${suffix}`,
    segmentTook: (duration: string, summary: string) => `用时 ${duration} · ${summary}`,
    roleUser: '你',
    roleAssistant: '助手',
    roleSystem: '系统',
    roleTool: '工具',
    roleFallback: '消息',
    kindAssistantFinal: '助手 · 答复',
    kindPlan: '📋 实施计划',
    kindTodo: '☑️ 待办事项',
    kindQuestionAnswer: '已答复的提问',
    kindWarning: '⚠️ 警告提示',
    kindError: '❌ 错误提示',
    kindInfo: '系统提示',
    kindSwarmReport: '子代理汇报',
    kindSwarmTask: '主代理下达的任务',
    kindHostEvent: '宿主转来',

    // 思考过程与工具段预览
    thinkingStreaming: '思考中',
    thinkingDone: '思考过程',
    toolCallFallback: '工具调用'
  },
  en: {
    // 后台任务行
    commandFallback: 'Command',
    backgroundPrefix: 'Background',
    backgroundTaskCount: (n: number) => (n === 1 ? '1 task' : `${n} tasks`),
    backgroundBeeCount: (n: number) => (n === 1 ? '1 bee' : `${n} bees`),
    waitingBackgroundTasks: (n: number) =>
      n === 1 ? 'Waiting for 1 background task' : `Waiting for ${n} background tasks`,
    stop: 'Stop',
    collapseItemAria: (label: string) => `Collapse ${label}`,
    expandItemAria: (label: string) => `Expand ${label}`,
    statusBackground: 'Background',
    statusRunning: 'Running',
    stopping: 'Stopping…',
    stopFailed: 'Failed to stop',
    openBeeAria: (name: string) => `Open bee ${name}`,

    // 计划决策与提问卡片
    planPrefix: 'Plan',
    planApproved: 'Approved',
    planRejected: 'Rejected',
    planHandoff: 'Plan Handoff',
    planHandoffCopy: 'Copy',
    planHandoffCopied: 'Copied',
    planHandoffCopyAria: 'Copy handoff plan',
    planHandoffExpandAria: (title: string) => (title ? `Expand plan handoff: ${title}` : 'Expand plan handoff'),
    planHandoffCollapseAria: (title: string) => (title ? `Collapse plan handoff: ${title}` : 'Collapse plan handoff'),
    planReview: 'Plan Review',
    planReviewCopyAria: 'Copy review report',
    planReviewExpandAria: (title: string) => (title ? `Expand plan review: ${title}` : 'Expand plan review'),
    planReviewCollapseAria: (title: string) => (title ? `Collapse plan review: ${title}` : 'Collapse plan review'),
    skipped: 'Skipped',
    questionTitle: 'Question',
    questionLabel: 'Q',
    noQuestionText: '(No question)',
    answerLabel: 'A',
    unanswered: 'Unanswered',

    // 运行图标
    running: 'Running',

    // 总管消息
    answerFailed: 'Failed to answer',
    ignored: 'Ignored',
    selectedAnswer: (selected: string, optionText?: string) =>
      `Selected ${selected}${optionText ? ` · ${optionText}` : ''}`,
    recommended: 'Recommended',
    ignore: 'Ignore',
    stewardResultLine: (title: string, status: 'done' | 'failed', summary: string) =>
      `${title}${status === 'failed' ? ' failed: ' : ': '}${summary}`,

    // 子代理完整汇报
    reportNotFound: 'Full report for this bee could not be found',
    reportLoadFailed: 'Failed to load full report. Please try again later.',
    reportEmptyInArchive: 'Full report text is not available in archive',
    reportPartialNotice: 'Report exceeds the single-response limit; showing the beginning only',
    fullReportTitle: (name: string) => `${name}'s Full Report`,
    collapseFullReport: 'Collapse',
    expandFullReportTitle: 'Load the full report from host archive',
    loadingEllipsis: 'Loading…',
    expandFullReport: 'Expand Full Report',
    reportTruncatedHint: (name: string) => `${name}'s report was truncated; showing opening summary only`,
    beeFallback: 'Bee',

    // 工具内嵌 Diff
    missingFilePath: '(No file path)',
    editHunkLabel: (index: number, suffix: string) => `@@ Edit ${index}${suffix}`,
    collapse: 'Collapse',
    expandDiffLines: (n: number) => (n === 1 ? 'Show 1 more line' : `Show ${n} more lines`),
    tooManyDiffLines: (max: number) => `Too many changes; showing first ${max} lines only`,

    // 回合步骤清单
    collapseChecklistAria: (done: number, total: number) =>
      `Collapse checklist (${done}/${total} ${total === 1 ? 'step' : 'steps'})`,
    expandChecklistAria: (done: number, total: number) =>
      `Expand checklist (${done}/${total} ${total === 1 ? 'step' : 'steps'})`,
    checklistStepCount: (done: number, total: number) =>
      `${done}/${total} ${total === 1 ? 'step' : 'steps'}`,
    inProgress: 'In progress',
    turnChecklistAria: 'Turn checklist',

    // 回合改动文件卡
    editIterationHunk: (n: number) => `@@ Edit ${n}`,
    turnFilesChanged: (n: number) =>
      n === 1 ? '1 file changed this turn' : `${n} files changed this turn`,
    turnFilesTotalsTitle: (additions: number, deletions: number) =>
      `${additions === 1 ? '1 addition' : `${additions} additions`}, ${deletions === 1 ? '1 deletion' : `${deletions} deletions`} this turn`,
    openChangedFileAria: (path: string) => `Open changed file ${path}`,
    moreFilesCount: (n: number) => `${n} more`,

    // 回合完成统计条
    lessThanOneSecond: 'Less than 1s',
    durationSecondsDecimal: (seconds: string) => `${seconds}s`,
    durationSecondsInt: (seconds: number) => `${seconds}s`,
    durationMinutes: (minutes: number) => `${minutes}m`,
    durationMinutesSeconds: (minutes: number, seconds: number) => `${minutes}m ${seconds}s`,
    turnDurationLabel: (duration: string) => `Duration ${duration}`,
    turnToolsCount: (n: number) => (n === 1 ? '1 tool call' : `${n} tool calls`),
    turnFailedCount: (n: number) => `Failed ${n}`,
    turnEndedAt: (clock: string) => `Ended ${clock}`,

    // 时间线投影与摘要
    summaryThoughts: (n: number) => (n === 1 ? '1 thought' : `${n} thoughts`),
    summaryCommands: (n: number) => (n === 1 ? '1 command' : `${n} commands`),
    summaryEdits: (n: number) => (n === 1 ? '1 file edited' : `${n} files edited`),
    summaryReads: (n: number) => (n === 1 ? '1 file read' : `${n} files read`),
    summarySearches: (n: number) => (n === 1 ? '1 search' : `${n} searches`),
    summaryOthers: (n: number) => (n === 1 ? '1 tool' : `${n} tools`),
    summaryToolsFallback: (n: number) => (n === 1 ? 'Ran 1 tool' : `Ran ${n} tools`),
    workRunningElapsed: (elapsed: string) => (elapsed === '' ? 'Working' : `Working ${elapsed}`),
    workCompletedElapsed: (elapsed: string) => (elapsed === '' ? 'Duration' : `Took ${elapsed}`),
    segmentWorking: (summary: string) => `Working · ${summary}`,
    segmentRunningSuffix: (n: number) => ` (${n} running)`,
    segmentRunning: (base: string, snippet: string, suffix: string) =>
      `${base} · Running ${snippet}${suffix}`,
    segmentTook: (duration: string, summary: string) => `Took ${duration} · ${summary}`,
    roleUser: 'You',
    roleAssistant: 'Assistant',
    roleSystem: 'System',
    roleTool: 'Tool',
    roleFallback: 'Message',
    kindAssistantFinal: 'Assistant · Reply',
    kindPlan: '📋 Implementation Plan',
    kindTodo: '☑️ Checklist',
    kindQuestionAnswer: 'Answered Question',
    kindWarning: '⚠️ Warning',
    kindError: '❌ Error',
    kindInfo: 'System Notice',
    kindSwarmReport: 'Bee Report',
    kindSwarmTask: 'Lead Task',
    kindHostEvent: 'From Host',

    // 思考过程与工具段预览
    thinkingStreaming: 'Thinking',
    thinkingDone: 'Thought Process',
    toolCallFallback: 'Tool call'
  }
});
