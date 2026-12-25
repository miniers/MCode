import { lastCompactionAt, showCompactSuggestion } from './compactSuggestion';

function equal(got: unknown, want: unknown, message = ''): void {
  if (got !== want) throw new Error(`${message} got ${String(got)}, want ${String(want)}`);
}

const offer = (usedTokens: number, idleSince: string) => ({ threadID: 't1', usedTokens, idleSince });
const early = '2026-12-25T01:00:00Z';
const late = '2026-12-25T02:00:00Z';

equal(showCompactSuggestion(null, null, ''), false);
equal(showCompactSuggestion(offer(240_000, early), null, ''), true);
equal(showCompactSuggestion(offer(299_999, early), offer(240_000, early), ''), false);
equal(showCompactSuggestion(offer(300_000, early), offer(240_000, early), ''), true);
equal(showCompactSuggestion(offer(240_000, early), null, late), false, '建议之后已压缩');
equal(showCompactSuggestion(offer(240_000, late), offer(240_000, early), late), true, '压缩后忽略记录失效');

equal(lastCompactionAt([]), '');
equal(lastCompactionAt([{ kind: 'context_compacted', createdAt: early }, { kind: 'user', createdAt: late }]), early);
