// 改动统计的刷新规则：会话结束超过 6 小时后空闲不再重拉；优先读 statOnly 返回的数字。
//
// 被测 hook 依赖 React 的 hook 与 RemoteContext 的 useRemoteStatic，测试运行器不提供模块替换，
// 这里覆盖导出的纯函数、时间常量与 ThreadViewHeader 里的最后一轮完成时间计算。

import { threadLastTurnEndedAtMs } from '../components/thread/ThreadViewHeader';
import {
  extractThreadChangeStats,
  shouldScheduleIdleChangeStatsRefresh,
  THREAD_CHANGE_STATS_IDLE_STOP_MS,
  THREAD_CHANGE_STATS_TTL_MS
} from './useThreadChangeStats';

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

// extractThreadChangeStats 测试
const statOnlyZero = extractThreadChangeStats({
  threadID: 't1',
  diff: '',
  truncated: false,
  filesChanged: [],
  additions: 0,
  deletions: 0,
  turns: []
});
assert(
  statOnlyZero.additions === 0 && statOnlyZero.deletions === 0 && statOnlyZero.files === 0,
  'statOnly 零改动应返回 0/0/0'
);

const statOnlyNonZero = extractThreadChangeStats({
  threadID: 't1',
  diff: '',
  truncated: false,
  filesChanged: ['a.ts', 'b.ts'],
  additions: 12,
  deletions: 3,
  turns: []
});
assert(
  statOnlyNonZero.additions === 12 && statOnlyNonZero.deletions === 3 && statOnlyNonZero.files === 2,
  'statOnly 应优先读取 additions/deletions/filesChanged.length'
);

const statOnlyFailed = extractThreadChangeStats({
  threadID: 't1',
  diff: 'diff --git a/a.ts b/a.ts\n@@ -1 +1 @@\n-a\n+b\n',
  truncated: false,
  filesChanged: ['a.ts'],
  additions: 1,
  deletions: 1,
  turns: [],
  failureReason: 'git failed'
});
assert(
  statOnlyFailed.additions === 0 && statOnlyFailed.deletions === 0 && statOnlyFailed.files === 0,
  'failureReason 非空时应归零'
);

const fallbackParsed = extractThreadChangeStats({
  threadID: 't1',
  diff: 'diff --git a/a.ts b/a.ts\n@@ -1 +1,2 @@\n-old\n+new1\n+new2\n',
  truncated: false,
  filesChanged: ['a.ts'],
  turns: []
});
assert(
  fallbackParsed.additions === 2 && fallbackParsed.deletions === 1 && fallbackParsed.files === 1,
  '无 additions/deletions 字段时应回退解析 diff'
);

const nullResult = extractThreadChangeStats(null);
assert(nullResult.additions === 0 && nullResult.deletions === 0 && nullResult.files === 0, 'null 响应应归零');
const undefResult = extractThreadChangeStats(undefined);
assert(undefResult.additions === 0 && undefResult.deletions === 0 && undefResult.files === 0, 'undefined 响应应归零');

// shouldScheduleIdleChangeStatsRefresh 测试
const nowMs = 1_700_000_000_000;
assert(shouldScheduleIdleChangeStatsRefresh(null, nowMs) === true, 'endedAtMs 为 null 时应允许挂定时器');
assert(shouldScheduleIdleChangeStatsRefresh(Number.NaN, nowMs) === true, 'endedAtMs 为 NaN 时应允许挂定时器');
assert(
  shouldScheduleIdleChangeStatsRefresh(nowMs - 5 * 60 * 60 * 1000, nowMs) === true,
  '结束 5 小时时应继续空闲刷新'
);
assert(
  shouldScheduleIdleChangeStatsRefresh(nowMs - THREAD_CHANGE_STATS_IDLE_STOP_MS, nowMs) === true,
  '结束恰好满 6 小时时仍允许最后一次边界检查'
);
assert(
  shouldScheduleIdleChangeStatsRefresh(nowMs - THREAD_CHANGE_STATS_IDLE_STOP_MS - 1, nowMs) === false,
  '结束超过 6 小时 1ms 后应停止空闲刷新'
);

console.log('useThreadChangeStats: ok');