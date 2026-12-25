import type { RuntimeCompactSuggestionParams } from '../types/generated';

/** 返回最近一条「上下文已压缩」边界消息的时间；没有时为空串。 */
export function lastCompactionAt(messages: ReadonlyArray<{ kind?: string; createdAt: string }>): string {
  for (let i = messages.length - 1; i >= 0; i--) {
    if (messages[i].kind === 'context_compacted') return messages[i].createdAt;
  }
  return '';
}

/** 建议之后已压缩过则不显示；忽略后占用再涨四分之一才重新显示，压缩过一次则重新计算。 */
export function showCompactSuggestion(
  offer: RuntimeCompactSuggestionParams | null,
  ignored: RuntimeCompactSuggestionParams | null,
  compactedAt: string
): boolean {
  if (!offer) return false;
  const compactedAfter = (suggestion: RuntimeCompactSuggestionParams) =>
    Date.parse(compactedAt) > Date.parse(suggestion.idleSince);
  if (compactedAfter(offer)) return false;
  return !ignored || compactedAfter(ignored) || offer.usedTokens >= ignored.usedTokens * 1.25;
}
