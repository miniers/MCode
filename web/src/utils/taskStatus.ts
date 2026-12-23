// Web 端统一状态字典与来源标识：看板列、任务态、目标态、总管任务态、自动化运行态与收件箱事件类型的单点真相。

import type { GoalStatus, KanbanDisplayColumn, TaskItem, TaskStatus } from '../types/contract';
import { msg } from '../i18n';
import { logicUtilsMessages } from '../i18n/messages/logicUtils';

export const KANBAN_COLUMN_LABELS: Record<KanbanDisplayColumn, string> = {
  todo: '待办',
  in_progress: '进行中',
  needs_you: '待你处理',
  review: '待审阅',
  done: '已完成'
};

export function kanbanColumnLabel(col: string): string {
  const m = msg(logicUtilsMessages);
  switch (col as KanbanDisplayColumn) {
    case 'todo':
      return m.colTodo;
    case 'in_progress':
      return m.colInProgress;
    case 'needs_you':
      return m.colNeedsYou;
    case 'review':
      return m.colReview;
    case 'done':
      return m.colDone;
    default:
      return m.unknownStatus;
  }
}

export const TASK_STATUS_LABELS: Record<TaskStatus, string> = {
  todo: '待办',
  in_progress: '进行中',
  needs_approval: '待审批',
  waiting: '等待中',
  review: '待审阅',
  done: '已完成',
  rejected: '已驳回',
  failed: '失败',
  cancelled: '已取消'
};

export function taskStatusLabel(status: string): string {
  const m = msg(logicUtilsMessages);
  switch (status as TaskStatus) {
    case 'todo':
      return m.colTodo;
    case 'in_progress':
      return m.colInProgress;
    case 'needs_approval':
      return m.taskNeedsApproval;
    case 'waiting':
      return m.taskWaiting;
    case 'review':
      return m.colReview;
    case 'done':
      return m.colDone;
    case 'rejected':
      return m.taskRejected;
    case 'failed':
      return m.taskFailed;
    case 'cancelled':
      return m.taskCancelled;
    default:
      return m.unknownStatus;
  }
}

export function canCancelTask(status: TaskStatus): boolean {
  return status === 'todo' || status === 'in_progress' || status === 'needs_approval' || status === 'waiting';
}

export type TaskStatusToneInput = Pick<TaskItem, 'status'> &
  Partial<Pick<TaskItem, 'waitKind' | 'blocked' | 'displayColumn'>>;

export function taskStatusToneClass(task: TaskStatusToneInput): string {
  if (task.status === 'failed') return 'thread-status--danger';
  const waitingOnHuman = task.status === 'waiting' && task.waitKind === 'human';
  if (
    task.status === 'needs_approval' ||
    task.status === 'rejected' ||
    waitingOnHuman ||
    task.blocked ||
    task.displayColumn === 'needs_you'
  ) {
    return 'thread-status--warning';
  }
  if (task.status === 'review' || task.displayColumn === 'review') return 'thread-status--primary';
  if (task.status === 'in_progress' || task.displayColumn === 'in_progress') return 'thread-status--running';
  if (task.status === 'done') return '!text-[var(--mc-success)]';
  return '';
}

export function stewardTaskStatusInfo(task: TaskStatusToneInput): { label: string; color: string } {
  const m = msg(logicUtilsMessages);
  if (task.status === 'waiting' && task.waitKind === 'human') {
    return { label: m.colNeedsYou, color: 'thread-status--warning' };
  }
  if (task.status === 'needs_approval') {
    return { label: m.taskNeedsApproval, color: 'thread-status--warning' };
  }
  return {
    label: taskStatusLabel(task.status),
    color: taskStatusToneClass(task)
  };
}

export const GOAL_STATUS_LABELS: Record<GoalStatus, string> = {
  planning: '规划中',
  plan_failed: '规划失败',
  plan_review: '方案待审',
  running: '进行中',
  paused: '已暂停',
  completed: '已完成',
  cancelled: '已取消'
};

export function goalStatusLabel(status: string): string {
  const m = msg(logicUtilsMessages);
  switch (status as GoalStatus) {
    case 'planning':
      return m.goalPlanning;
    case 'plan_failed':
      return m.goalPlanFailed;
    case 'plan_review':
      return m.goalPlanReview;
    case 'running':
      return m.colInProgress;
    case 'paused':
      return m.goalPaused;
    case 'completed':
      return m.colDone;
    case 'cancelled':
      return m.taskCancelled;
    default:
      return m.unknownStatus;
  }
}

export function goalStatusClass(status: string): string {
  switch (status) {
    case 'plan_failed':
      return 'thread-status--danger';
    case 'plan_review':
      return 'thread-status--warning';
    case 'planning':
    case 'running':
      return 'thread-status--running';
    case 'completed':
      return '!text-[var(--mc-success)]';
    case 'paused':
    case 'cancelled':
    default:
      return 'text-[var(--foreground-muted)]';
  }
}

export function automationRunStatusInfo(status: string): { label: string; className: string } {
  const m = msg(logicUtilsMessages);
  switch (status) {
    case 'running':
      return { label: m.runRunning, className: 'text-[var(--status-running)]' };
    case 'succeeded':
    case 'success':
    case 'completed':
      return { label: m.runSuccess, className: 'text-[var(--mc-success)]' };
    case 'failed':
    case 'error':
      return { label: m.taskFailed, className: 'text-[var(--mc-danger)]' };
    case 'stopped':
    case 'canceled':
    case 'cancelled':
      return { label: m.runStopped, className: 'text-[var(--foreground-muted)]' };
    case 'skipped':
      return { label: m.runSkipped, className: 'text-[var(--foreground-muted)]' };
    case '':
      return { label: m.runUnknown, className: 'text-[var(--foreground-muted)]' };
    default:
      return { label: status, className: 'text-[var(--foreground-muted)]' };
  }
}

export const ATTENTION_KIND_GROUPS: readonly { kind: string; label: string }[] = [
  { kind: 'thread_stalled', get label() { return msg(logicUtilsMessages).attThreadStalled; } },
  { kind: 'thread_failed', get label() { return msg(logicUtilsMessages).attThreadFailed; } },
  { kind: 'thread_quota', get label() { return msg(logicUtilsMessages).attThreadQuota; } },
  { kind: 'thread_approval', get label() { return msg(logicUtilsMessages).attThreadApproval; } },
  { kind: 'thread_land_conflict', get label() { return msg(logicUtilsMessages).attThreadLandConflict; } },
  { kind: 'kanban_failed', get label() { return msg(logicUtilsMessages).attKanbanFailed; } },
  { kind: 'kanban_needs_approval', get label() { return msg(logicUtilsMessages).attKanbanNeedsApproval; } },
  { kind: 'kanban_review', get label() { return msg(logicUtilsMessages).attKanbanReview; } },
  { kind: 'kanban_plan_failed', get label() { return msg(logicUtilsMessages).attKanbanPlanFailed; } },
  { kind: 'automation_failed', get label() { return msg(logicUtilsMessages).attAutomationFailed; } },
  { kind: 'automation_finished', get label() { return msg(logicUtilsMessages).attAutomationFinished; } },
  { kind: 'bee_failed', get label() { return msg(logicUtilsMessages).attBeeFailed; } },
  { kind: 'merge_review_pending', get label() { return msg(logicUtilsMessages).attMergeReviewPending; } },
  { kind: 'thread_no_progress', get label() { return msg(logicUtilsMessages).attThreadNoProgress; } }
];

const ATTENTION_KIND_MAP = new Map<string, () => string>([
  ['thread_stalled', () => msg(logicUtilsMessages).attThreadStalled],
  ['thread_failed', () => msg(logicUtilsMessages).attThreadFailed],
  ['thread_quota', () => msg(logicUtilsMessages).attThreadQuota],
  ['thread_approval', () => msg(logicUtilsMessages).attThreadApproval],
  ['thread_land_conflict', () => msg(logicUtilsMessages).attThreadLandConflict],
  ['kanban_failed', () => msg(logicUtilsMessages).attKanbanFailed],
  ['kanban_needs_approval', () => msg(logicUtilsMessages).attKanbanNeedsApproval],
  ['kanban_review', () => msg(logicUtilsMessages).attKanbanReview],
  ['kanban_plan_failed', () => msg(logicUtilsMessages).attKanbanPlanFailed],
  ['automation_failed', () => msg(logicUtilsMessages).attAutomationFailed],
  ['automation_finished', () => msg(logicUtilsMessages).attAutomationFinished],
  ['bee_failed', () => msg(logicUtilsMessages).attBeeFailed],
  ['merge_review_pending', () => msg(logicUtilsMessages).attMergeReviewPending],
  ['thread_no_progress', () => msg(logicUtilsMessages).attThreadNoProgress]
]);

export function attentionKindLabel(kind: string): string {
  const getter = ATTENTION_KIND_MAP.get(kind);
  return getter ? getter() : msg(logicUtilsMessages).attOther;
}

export function isStewardOrigin(origin?: string): boolean {
  const normalized = origin?.trim().toLowerCase();
  return normalized === 'owner' || normalized === 'steward';
}
