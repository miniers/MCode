import { defineMessages } from '../index';

export const gitPanelsMessages = defineMessages({
  'zh-Hans': {
    // GitBranchPanel
    actionFailed: (label: string, reason: string) => `${label}失败：${reason}`,
    unknownError: '未知错误',
    back: '返回',
    createBranch: '创建分支',

    // GitCommitPanel
    statusAdded: '新增',
    statusDeleted: '删除',
    statusRenamed: '重命名',
    committing: '提交中...',
    commitSelected: '提交所选',

    aiReview: 'AI 审查',
    loadingShort: '正在读取...',
    filterAll: '全部',
    refresh: '刷新',
    statusLabel: '状态',
    done: '完成',

    // GitStashPanel
    apply: '应用',

    mergeFailed: '合并失败',
    inProgress: '进行中',
    newChat: '新建会话',

    // PRReviewCard
    verdictMerge: '可以合并',
    verdictFix: '修复后合并',
    verdictComment: '需作者修改',
    verdictClose: '不建议合并',
    reviewCommentFallbackHeadline: '审查意见',
    zeroIssues: '0 个问题',
    blockingAndSuggestions: (blocking: number, suggestions: number) =>
      `${blocking} 阻塞 · ${suggestions} 建议`,
    blockingCount: (n: number) => `${n} 个阻塞问题`,
    suggestionsCount: (n: number) => `${n} 条建议`,
    impactLabel: '影响',
    suggestionLabel: '建议',
    referencePatch: '参考改动片段',
    collapse: '收起',
    expand: '展开',
    noBlockingOrSuggestions: '无阻塞项与修改建议',
    blockingMergeGroup: '阻塞合并',
    suggestedFixesGroup: '建议修复'
  },
  en: {
    // GitBranchPanel
    actionFailed: (label: string, reason: string) => `${label} failed: ${reason}`,
    unknownError: 'Unknown error',
    back: 'Back',
    createBranch: 'Create branch',

    // GitCommitPanel
    statusAdded: 'Added',
    statusDeleted: 'Deleted',
    statusRenamed: 'Renamed',
    committing: 'Committing...',
    commitSelected: 'Commit selected',

    aiReview: 'AI Review',
    loadingShort: 'Loading...',
    filterAll: 'All',
    refresh: 'Refresh',
    statusLabel: 'Status',
    done: 'Done',

    // GitStashPanel
    apply: 'Apply',

    mergeFailed: 'Merge failed',
    inProgress: 'In progress',
    newChat: 'New Chat',

    // PRReviewCard
    verdictMerge: 'Ready to merge',
    verdictFix: 'Fix before merging',
    verdictComment: 'Changes requested',
    verdictClose: 'Do not merge',
    reviewCommentFallbackHeadline: 'Review comment',
    zeroIssues: '0 issues',
    blockingAndSuggestions: (blocking: number, suggestions: number) =>
      `${blocking} blocking · ${suggestions} suggestions`,
    blockingCount: (n: number) => `${n} blocking ${n === 1 ? 'issue' : 'issues'}`,
    suggestionsCount: (n: number) => `${n} ${n === 1 ? 'suggestion' : 'suggestions'}`,
    impactLabel: 'Impact',
    suggestionLabel: 'Fix',
    referencePatch: 'Reference patch',
    collapse: 'Collapse',
    expand: 'Expand',
    noBlockingOrSuggestions: 'No blocking issues or suggestions',
    blockingMergeGroup: 'Blocking',
    suggestedFixesGroup: 'Suggestions'
  }
});
