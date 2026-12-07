import React from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { timelineMessages } from '../../i18n/messages/timeline';
import { ArrowPathIcon, ChevronRightIcon, DocumentTextIcon } from '../Icons';
import type { MarkdownHighlight } from '../MarkdownView';
import { PlanMarkdown } from '../PlanMarkdown';
import { planHandoffTitleForKind, type PlanHandoffKind } from './planHandoff';

export interface PlanHandoffCardProps {
  plan: string;
  kind?: PlanHandoffKind;
  highlight?: MarkdownHighlight;
}

/** 内部规划交接或复审阶段卡：默认折叠为紧凑一行，点击整行展开完整 Markdown 正文。 */
export const PlanHandoffCard: React.FC<PlanHandoffCardProps> = ({ plan, kind = 'exit', highlight }) => {
  const t = useMessages(timelineMessages);
  const [open, setOpen] = React.useState(false);
  const [copied, setCopied] = React.useState(false);
  const timerRef = React.useRef<ReturnType<typeof setTimeout> | null>(null);
  const title = React.useMemo(() => planHandoffTitleForKind(kind, plan), [kind, plan]);
  const isEnter = kind === 'enter';
  const badge = isEnter ? t.planReview : t.planHandoff;
  const toggleAria = isEnter
    ? open
      ? t.planReviewCollapseAria(title)
      : t.planReviewExpandAria(title)
    : open
      ? t.planHandoffCollapseAria(title)
      : t.planHandoffExpandAria(title);
  const copyAria = isEnter ? t.planReviewCopyAria : t.planHandoffCopyAria;

  React.useEffect(() => {
    return () => {
      if (timerRef.current) clearTimeout(timerRef.current);
    };
  }, []);

  const handleCopy = (event: React.MouseEvent) => {
    event.stopPropagation();
    if (typeof navigator !== 'undefined' && navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(plan).catch(() => {});
    }
    setCopied(true);
    if (timerRef.current) clearTimeout(timerRef.current);
    timerRef.current = setTimeout(() => setCopied(false), 1500);
  };

  return (
    <div
      data-plan-handoff-card="true"
      data-plan-handoff-kind={kind}
      className="min-w-0 rounded-xl border border-[var(--border)] bg-[var(--card)] px-2.5 py-2 text-[var(--foreground)]"
    >
      <div className="flex items-center gap-2 min-w-0">
        <button
          type="button"
          onClick={() => setOpen((prev) => !prev)}
          aria-expanded={open}
          aria-label={toggleAria}
          title={title || undefined}
          className="flex flex-1 min-w-0 items-center gap-2 rounded-lg px-1 py-0.5 text-left hover:bg-[var(--card-alt,var(--card))] transition"
        >
          <ChevronRightIcon
            className={`w-3.5 h-3.5 shrink-0 text-[var(--foreground-muted)] transition-transform duration-200 ${
              open ? 'rotate-90' : ''
            }`}
          />
          {isEnter ? (
            <ArrowPathIcon className="w-3.5 h-3.5 shrink-0 text-[var(--primary)]" />
          ) : (
            <DocumentTextIcon className="w-3.5 h-3.5 shrink-0 text-[var(--primary)]" />
          )}
          <span className="shrink-0 text-mc-footnote font-medium text-[var(--foreground-muted)]">
            {badge}
          </span>
          {title && (
            <span className="min-w-0 truncate text-mc-footnote font-medium text-[var(--foreground)]">
              {title}
            </span>
          )}
        </button>
        <button
          type="button"
          onClick={handleCopy}
          aria-label={copyAria}
          className="shrink-0 rounded-md border border-[var(--border)] bg-[var(--card)] px-2 py-0.5 text-mc-caption text-[var(--foreground-muted)] hover:text-[var(--foreground)] transition"
        >
          {copied ? t.planHandoffCopied : t.planHandoffCopy}
        </button>
      </div>

      {open && (
        <div className="mt-2 pt-2 border-t border-[var(--border)] min-w-0">
          <PlanMarkdown text={plan} highlight={highlight} />
        </div>
      )}
    </div>
  );
};

PlanHandoffCard.displayName = 'PlanHandoffCard';
