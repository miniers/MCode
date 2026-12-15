import { useCallback, useEffect, useRef, useState } from 'react';
import { useRemoteStatic } from '../context/RemoteContext';
import type { ThreadsGetDiffResult } from '../types/contract';
import { parseUnifiedDiffStats, type UnifiedDiffStats } from '../utils/diffStats';

/** 空闲状态下改动统计的刷新间隔，对应桌面端 threadChangeStatsTTL。 */
export const THREAD_CHANGE_STATS_TTL_MS = 15_000;

/** 定时器额外让出的一小段，避免与上一轮加载时间戳相等而空转。 */
const IDLE_REFRESH_SLACK_MS = 500;

/** 会话结束超过这么久后，空闲刷新停止，对应桌面端同样的判断。 */
export const THREAD_CHANGE_STATS_IDLE_STOP_MS = 6 * 60 * 60 * 1000;

export interface ThreadChangeStats {
  additions: number;
  deletions: number;
  files: number;
  loading: boolean;
}

const EMPTY_CHANGE_STATS: ThreadChangeStats = { additions: 0, deletions: 0, files: 0, loading: false };

/**
 * 从 threads.getDiff 响应提取改动数字：
 * 优先读取服务端 statOnly 返回的 additions / deletions / filesChanged；
 * 未返回数字字段时回退解析 unified diff 正文。
 */
export function extractThreadChangeStats(result: ThreadsGetDiffResult | null | undefined): UnifiedDiffStats {
  if (!result || result.failureReason) {
    return { additions: 0, deletions: 0, files: 0 };
  }
  if (typeof result.additions === 'number' && typeof result.deletions === 'number') {
    return {
      additions: result.additions,
      deletions: result.deletions,
      files: Array.isArray(result.filesChanged) ? result.filesChanged.length : 0
    };
  }
  return parseUnifiedDiffStats(result.diff ?? '');
}

/** 结束时间未知（null 或非有限数）或距今未超阈值时继续空闲刷新。 */
export function shouldScheduleIdleChangeStatsRefresh(endedAtMs: number | null, nowMs = Date.now()): boolean {
  if (typeof endedAtMs !== 'number' || !Number.isFinite(endedAtMs)) {
    return true;
  }
  return nowMs - endedAtMs <= THREAD_CHANGE_STATS_IDLE_STOP_MS;
}

/**
 * 当前会话的改动统计（+N −M）。
 *
 * 刷新规则对齐 internal/ui/composer_changes_tab.go 的 ensureThreadChangeStats：
 * - 切换会话：清零后立即重新拉取（即使正在运行）；
 * - 运行刚结束（isRunning 由 true 变 false）：强制刷新一次；
 * - 运行中：不刷新；
 * - 空闲超过 15 秒：重新拉取；会话结束超过 THREAD_CHANGE_STATS_IDLE_STOP_MS 后不再挂空闲定时器；
 * - 已有请求在途时不重复请求；切会话或卸载后丢弃过期响应；
 * - 后台刷新结果与上一次相同时不更新订阅状态，避免胶囊重渲染；
 * - 宿主未声明 threads.getDiff 时返回全 0 且不发请求。
 *
 * endedAtMs 为最后一轮的完成时间；null 或非有限数表示不知道何时结束，仍按 15 秒循环刷新。
 */
export function useThreadChangeStats(
  threadID: string | null,
  isRunning: boolean,
  endedAtMs: number | null
): ThreadChangeStats {
  const { getThreadDiff, supportsMethod } = useRemoteStatic();
  const supported = supportsMethod('threads.getDiff');

  const [stats, setStats] = useState<ThreadChangeStats>(EMPTY_CHANGE_STATS);

  const activeThreadRef = useRef<string | null>(null);
  const runningRef = useRef(false);
  const inflightRef = useRef(false);
  const loadedAtRef = useRef(0);
  const requestIDRef = useRef(0);
  const timerRef = useRef<number | null>(null);
  const endedAtMsRef = useRef<number | null>(endedAtMs);
  const supportedRef = useRef(supported);
  const mountedRef = useRef(true);
  const scheduleIdleRefreshRef = useRef<(tid: string) => void>(() => {});

  endedAtMsRef.current = endedAtMs;
  supportedRef.current = supported;

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      window.clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const load = useCallback(
    async (tid: string) => {
      if (inflightRef.current) return;
      clearTimer();
      requestIDRef.current += 1;
      const requestID = requestIDRef.current;
      inflightRef.current = true;
      // 只有首次加载才显示 loading；已有数字的后台刷新不先闪一下。
      if (loadedAtRef.current === 0) {
        setStats((prev) => (prev.loading ? prev : { ...prev, loading: true }));
      }
      try {
        const result = await getThreadDiff(tid, undefined, { statOnly: true });
        if (requestIDRef.current !== requestID || activeThreadRef.current !== tid) return;
        const parsed = extractThreadChangeStats(result);
        loadedAtRef.current = Date.now();
        setStats((prev) => {
          const unchanged =
            !prev.loading &&
            prev.additions === parsed.additions &&
            prev.deletions === parsed.deletions &&
            prev.files === parsed.files;
          // 数字没变时返回同一个对象，React 跳过重渲染；由 timerRef 直接调度下一轮。
          return unchanged ? prev : { ...parsed, loading: false };
        });
      } catch {
        // 出错时清零且不提示，与桌面端一致；仍记录时间，避免失败请求被反复重试。
        if (requestIDRef.current !== requestID || activeThreadRef.current !== tid) return;
        loadedAtRef.current = Date.now();
        setStats((prev) => {
          const alreadyEmpty =
            !prev.loading &&
            prev.additions === EMPTY_CHANGE_STATS.additions &&
            prev.deletions === EMPTY_CHANGE_STATS.deletions &&
            prev.files === EMPTY_CHANGE_STATS.files;
          return alreadyEmpty ? prev : EMPTY_CHANGE_STATS;
        });
      } finally {
        if (requestIDRef.current === requestID) {
          inflightRef.current = false;
          if (mountedRef.current && activeThreadRef.current === tid) {
            scheduleIdleRefreshRef.current(tid);
          }
        }
      }
    },
    [clearTimer, getThreadDiff]
  );

  const scheduleIdleRefresh = useCallback(
    (tid: string) => {
      clearTimer();
      if (!mountedRef.current || !supportedRef.current) return;
      if (activeThreadRef.current !== tid || runningRef.current || inflightRef.current) return;
      if (loadedAtRef.current === 0) return;
      if (!shouldScheduleIdleChangeStatsRefresh(endedAtMsRef.current)) return;

      const elapsed = Date.now() - loadedAtRef.current;
      const delay = Math.max(THREAD_CHANGE_STATS_TTL_MS - elapsed, 0) + IDLE_REFRESH_SLACK_MS;
      timerRef.current = window.setTimeout(() => {
        timerRef.current = null;
        if (!mountedRef.current || !supportedRef.current) return;
        if (activeThreadRef.current !== tid || runningRef.current || inflightRef.current) return;
        if (!shouldScheduleIdleChangeStatsRefresh(endedAtMsRef.current)) return;
        void load(tid);
      }, delay);
    },
    [clearTimer, load]
  );
  scheduleIdleRefreshRef.current = scheduleIdleRefresh;

  // 卸载时清理定时器并让在途请求的响应失效，避免对已卸载组件 setState。
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      requestIDRef.current += 1;
      inflightRef.current = false;
      clearTimer();
    };
  }, [clearTimer]);

  useEffect(() => {
    const wasRunning = runningRef.current;
    runningRef.current = isRunning;
    const tid = threadID && threadID.length > 0 ? threadID : null;
    const switched = activeThreadRef.current !== tid;
    activeThreadRef.current = tid;
    supportedRef.current = supported;
    endedAtMsRef.current = endedAtMs;

    if (!tid || !supported) {
      // 无会话或宿主不支持 threads.getDiff：停定时器并保持全 0。
      clearTimer();
      requestIDRef.current += 1;
      inflightRef.current = false;
      loadedAtRef.current = 0;
      setStats((prev) => (prev === EMPTY_CHANGE_STATS ? prev : EMPTY_CHANGE_STATS));
      return;
    }

    if (switched) {
      // 切会话：清掉旧定时器与旧统计，再立即重拉。
      clearTimer();
      requestIDRef.current += 1;
      inflightRef.current = false;
      loadedAtRef.current = 0;
      setStats(EMPTY_CHANGE_STATS);
      void load(tid);
      return;
    }

    if (wasRunning && !isRunning) {
      // 运行刚结束，改动可能已经变化，强制刷新一次。
      clearTimer();
      void load(tid);
      return;
    }
    if (isRunning) {
      clearTimer();
      return;
    }

    // 首次加载仍要拉一次，不跳过。
    if (loadedAtRef.current === 0) {
      void load(tid);
      return;
    }

    scheduleIdleRefresh(tid);
    return () => clearTimer();
  }, [threadID, isRunning, supported, endedAtMs, clearTimer, load, scheduleIdleRefresh]);

  return stats;
}
