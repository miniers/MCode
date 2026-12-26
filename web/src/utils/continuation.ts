// 「继续」相关的纯函数：续跑提示与继续胶囊的显示条件（对应桌面端 internal/ui/composer_continue.go）。
// 满载/限流的分类、退避计时与重发都在宿主（internal/remote/capacity_retry.go），这里不再判断。

import { msg } from '../i18n';
import { logicUtilsMessages } from '../i18n/messages/logicUtils';

/** 错误卡片「继续」发出的正文。 */
export const CONTINUATION_PROMPT = '继续从中断处往下做，不要从头重来。上一轮因为出错中断了。';

/** 模型满载/限流中断时用的正文。 */
export const CONTINUATION_PROMPT_CAPACITY = '继续从中断处往下做，不要从头重来。上一轮因为模型满载中断了。';

/**
 * 输入框上方继续胶囊发出的正文。桌面端胶囊走 continueLastTurn，
 * 发送的是 internal/ui/model.go:2538 的 continuePrompt，与错误卡片的续跑提示不是同一条。
 */
export const CONTINUE_PROMPT = 'Pick up from the point where you stopped and see the task through.';

/** 把剩余等待换算成界面上显示的正整数秒。 */
export function capacityRetrySeconds(remainingMs: number): number {
  if (!Number.isFinite(remainingMs) || remainingMs <= 0) return 0;
  return Math.max(1, Math.ceil(remainingMs / 1000));
}

/** 续跑提示只需要这几个字段；ThreadMessage 结构上满足它。 */
export interface ContinuationMessage {
  id: string;
  text?: string;
  role?: string;
  kind?: string;
  errKind?: string | null;
}

/** 按中断原因选续跑提示的文案：宿主标了限流才说是模型满载。 */
export function continuationPromptFor(message: ContinuationMessage | null | undefined): string {
  return message?.errKind === 'rate_limited' ? CONTINUATION_PROMPT_CAPACITY : CONTINUATION_PROMPT;
}

/** 错误卡片里的「继续」只在最新一条且没在跑时出现（internal/ui/timeline_error_row.go:54）。 */
export function errorRetryVisible(isLast: boolean, isRunning: boolean): boolean {
  return isLast && !isRunning;
}

/** 消息是不是时间线里的错误卡片（internal/ui/composer_continue.go:103）。 */
export function isErrorMessage(message: ContinuationMessage | null | undefined): boolean {
  if (!message) return false;
  const role = message.role ?? '';
  return role === 'error' || message.kind === 'error' || role.startsWith('error');
}

/** 继续胶囊的文案种类（internal/ui/composer_continue.go:6）。 */
export type ContinuePillKind = 'none' | 'interrupted' | 'failed';

/** 判定继续胶囊所需的纯数据快照（internal/ui/composer_continue.go:19）。 */
export interface ContinuePillState {
  /** 本次运行中用户主动停止过 */
  locallyInterrupted: boolean;
  /** 后端给出的线程最近一轮结束状态 */
  lastStatus?: string | null;
  /** 线程本体或名下子线程还在运行 */
  isRunning: boolean;
  /** 这一次异常结束已经被用户忽略过 */
  dismissed: boolean;
  /** 最后一条消息的 ID */
  lastMessageID?: string;
  /** 最后一条消息是错误卡片 */
  lastMessageIsError: boolean;
}

/** 把线程最近一轮终态映射成胶囊文案种类（internal/ui/composer_continue.go:35）。 */
export function continuePillStatusKind(lastStatus?: string | null): ContinuePillKind {
  switch ((lastStatus ?? '').trim().toLowerCase()) {
    case 'interrupted':
    case 'cancelled':
    case 'canceled':
    case 'stopped':
      return 'interrupted';
    case 'failed':
      return 'failed';
    default:
      return 'none';
  }
}

/** 纯函数：是否显示继续胶囊，以及显示哪一种文案（internal/ui/composer_continue.go:47）。 */
export function shouldShowContinuePill(state: ContinuePillState): {
  show: boolean;
  kind: ContinuePillKind;
} {
  if (state.isRunning) return { show: false, kind: 'none' };
  if (state.locallyInterrupted) return { show: true, kind: 'interrupted' };
  const kind = continuePillStatusKind(state.lastStatus);
  if (kind === 'none') return { show: false, kind: 'none' };
  // 失败且时间线末尾就是错误卡片时不再提供胶囊：错误卡片自己已经带「继续」入口。
  if (kind === 'failed' && state.lastMessageIsError) return { show: false, kind: 'none' };
  // 这一次异常结束被忽略过就不再显示；出现新一轮（最后一条消息 ID 变化）后自动恢复。
  if (state.dismissed) return { show: false, kind: 'none' };
  return { show: true, kind };
}

/** 胶囊的状态文案与操作提示；按钮文字统一为「继续」（internal/ui/composer_continue.go:72）。 */
export function continuePillLabels(kind: ContinuePillKind): { status: string; tooltip: string } {
  const m = msg(logicUtilsMessages);
  if (kind === 'failed') return { status: m.lastTurnFailedStatus, tooltip: m.lastTurnFailedTooltip };
  return { status: m.lastTurnInterruptedStatus, tooltip: m.lastTurnInterruptedTooltip };
}

// 忽略记录按「线程 ID -> 当时最后一条消息 ID」保存：最后一条消息变了说明开了新一轮，记录自动失效。
const continueDismissed = new Map<string, string>();

/** 这一次异常结束是否已被忽略（internal/ui/composer_continue.go:121）。 */
export function isContinueDismissed(threadID: string, lastMessageID?: string): boolean {
  if (!threadID) return false;
  return continueDismissed.get(threadID) === (lastMessageID ?? '');
}

/** 收起继续胶囊：记下这一次异常结束已被忽略，直到最后一条消息变化（internal/ui/composer_continue.go:128）。 */
export function dismissContinuePill(threadID: string, lastMessageID?: string): void {
  if (!threadID) return;
  continueDismissed.set(threadID, lastMessageID ?? '');
}
