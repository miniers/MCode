// 改动统计的刷新规则：会话结束超过 6 小时后空闲不再重拉；数字未变不更新订阅对象。
//
// 被测 hook 依赖 React 的 hook 与 RemoteContext 的 useRemoteStatic，测试运行器不提供模块替换，
// 这里覆盖导出的时间常量与 ThreadViewHeader 里的最后一轮完成时间计算。

import { threadLastTurnEndedAtMs } from '../components/thread/ThreadViewHeader';
import { THREAD_CHANGE_STATS_IDLE_STOP_MS, THREAD_CHANGE_STATS_TTL_MS } from './useThreadChangeStats';

function assert(condition: unknown, message: string) {
  if (!condition) throw new Error(message);
}

assert(THREAD_CHANGE_STATS_IDLE_STOP_MS === 6 * 60 * 60 * 1000, '结束超过 6 小时后停止空闲刷新');
assert(THREAD_CHANGE_STATS_TTL_MS === 15_000, '空闲刷新间隔仍是 15 秒');

const msg = (turnIndex: number, extra: Record<string, unknown> = {}) =>
  ({
    id: `m${turnIndex}-${String(extra.turnCompletedAt ?? '')}`,
    role: 'assistant',
    text: '',
    createdAt: '',
    turnIndex,
    ...extra
  }) as never;

assert(threadLastTurnEndedAtMs([]) === null, '无消息应为 null');
assert(
  threadLastTurnEndedAtMs([msg(0, { turnStatus: 'completed', turnCompletedAt: '2026-01-01T00:00:02Z' })]) ===
    Date.parse('2026-01-01T00:00:02Z'),
  '单轮应取其完成时间'
);
assert(
  threadLastTurnEndedAtMs([
    msg(0, { turnStatus: 'completed', turnCompletedAt: '2026-01-01T00:00:02Z' }),
    msg(1, { turnStatus: 'completed', turnCompletedAt: '2026-01-01T00:10:02Z' }),
    msg(1, { turnStatus: 'completed', turnCompletedAt: '2026-01-01T00:10:05Z' }),
    msg(1, { turnStatus: 'completed' })
  ]) === Date.parse('2026-01-01T00:10:05Z'),
  '应取最大 turnIndex 那一轮完成时间的最大值'
);
assert(
  threadLastTurnEndedAtMs([
    msg(0, { turnStatus: 'completed', turnCompletedAt: '2026-01-01T00:00:02Z' }),
    msg(1, { turnStatus: 'running' })
  ]) === null,
  '最后一轮运行中应为 null'
);
assert(
  threadLastTurnEndedAtMs([msg(0, { turnStatus: 'failed', turnCompletedAt: '2026-01-01T00:00:02Z' })]) ===
    Date.parse('2026-01-01T00:00:02Z'),
  '失败轮也有完成时间'
);
assert(
  threadLastTurnEndedAtMs([msg(0, { turnStatus: 'completed', turnCompletedAt: 'not-a-date' })]) === null,
  '无有效完成时间应为 null'
);
assert(threadLastTurnEndedAtMs([msg(0, { turnStatus: 'completed' })]) === null, '缺 turnCompletedAt 应为 null');

console.log('useThreadChangeStats: ok');