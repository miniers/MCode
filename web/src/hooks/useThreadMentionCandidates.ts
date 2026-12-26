/** @ 会话引用的候选列表，来自 RemoteContext 已同步的会话列表。 */
import { useMemo } from 'react';
import { useRemote } from '../context/RemoteContext';
import { recentThreadMentionItems, type ThreadMentionCandidate } from '../utils/threadMention';

export interface UseThreadMentionCandidatesOptions {
  /** 用户输入的触发词（补全面板里 @ 之后的文本）。 */
  query: string;
  /** 候选条数上限，默认 5（桌面端 recentThreadMentionItems 的默认值）。 */
  limit?: number;
  /** 要排除的会话（当前会话）；不传时用 currentThread.id。 */
  excludeThreadID?: string | null;
  /** 所属项目；不传时依次回退 currentThread.projectID、selectedProjectID。 */
  projectID?: string | null;
  /** 相对时间的基准时刻，便于测试；默认取当前时间。 */
  now?: number;
}

/** 输入框 @ 补全用的会话候选。 */
export function useThreadMentionCandidates({
  query,
  limit,
  excludeThreadID,
  projectID,
  now
}: UseThreadMentionCandidatesOptions): ThreadMentionCandidate[] {
  const { threads, currentThread, selectedProjectID } = useRemote();
  const resolvedProjectID = projectID ?? currentThread?.projectID ?? selectedProjectID ?? '';
  const resolvedExcludeID = excludeThreadID ?? currentThread?.id ?? '';

  return useMemo(
    () =>
      recentThreadMentionItems(
        threads,
        resolvedProjectID,
        resolvedExcludeID,
        query,
        now ?? Date.now(),
        limit
      ),
    [threads, resolvedProjectID, resolvedExcludeID, query, now, limit]
  );
}
