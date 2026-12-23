import React from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { timelineMessages } from '../../i18n/messages/timeline';
import { PlanMarkdown } from '../PlanMarkdown';

export interface PlanDecision { requestID: string; approved: boolean; plan: string; feedback: string; excluded?: string[] }

export function parsePlanDecision(text: string): PlanDecision | null {
  try {
    const decision = JSON.parse(text) as { requestID?: unknown; approved?: unknown; plan?: unknown; feedback?: unknown; excluded?: unknown };
    if (!decision || typeof decision.requestID !== 'string' || !decision.requestID.trim() || typeof decision.approved !== 'boolean') return null;
    if (decision.plan != null && typeof decision.plan !== 'string') return null;
    if (decision.feedback != null && typeof decision.feedback !== 'string') return null;
    const excluded = Array.isArray(decision.excluded) ? decision.excluded.filter((item): item is string => typeof item === 'string') : [];
    return { ...(excluded.length > 0 ? { excluded } : {}), requestID: decision.requestID, approved: decision.approved, plan: typeof decision.plan === 'string' ? decision.plan : '', feedback: typeof decision.feedback === 'string' ? decision.feedback : '' };
  } catch { return null; }
}

export const PlanDecisionMessage: React.FC<{ text: string }> = ({ text }) => {
  const t = useMessages(timelineMessages);
  const decision = parsePlanDecision(text);
  if (!decision) return null;
  return (
    <article className="mb-4 rounded-2xl border border-[var(--border)] bg-[var(--card)] p-3.5 text-[var(--foreground)]">
      <details>
        <summary className="cursor-pointer font-semibold">{t.planPrefix} · {decision.approved ? t.planApproved : t.planRejected}</summary>
        <div className="mt-3"><PlanMarkdown text={decision.plan} excluded={decision.excluded} /></div>
      </details>
      {!decision.approved && decision.feedback && <p className="mt-2 whitespace-pre-wrap text-[var(--foreground-muted)]">{decision.feedback}</p>}
    </article>
  );
};
