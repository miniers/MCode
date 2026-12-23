import React from 'react';
import { useMessages } from '../i18n/LanguageProvider';
import { componentsMessages } from '../i18n/messages/components';
import { getStoredPlanDetails, PLAN_DETAILS_CHANGED_EVENT, setStoredPlanDetails } from '../services/storage';
import { planChecklist, planTaskText, splitPlanDetails } from '../utils/planDetails';
import { MarkdownView, type MarkdownHighlight } from './MarkdownView';

export interface PlanMarkdownProps {
  text: string;
  highlight?: MarkdownHighlight;
  /** 用户去掉的改动项，显示为未勾选 */
  excluded?: readonly string[];
  /** 传入后改动项可以勾选 */
  onToggleItem?: (item: string, checked: boolean) => void;
}

function usePlanDetailsShown(): boolean {
  const [shown, setShown] = React.useState(getStoredPlanDetails);
  React.useEffect(() => {
    const update = (): void => setShown(getStoredPlanDetails());
    window.addEventListener(PLAN_DETAILS_CHANGED_EVENT, update);
    return () => window.removeEventListener(PLAN_DETAILS_CHANGED_EVENT, update);
  }, []);
  return shown;
}

export const PlanMarkdown: React.FC<PlanMarkdownProps> = ({ text, highlight, excluded, onToggleItem }) => {
  const t = useMessages(componentsMessages);
  const detailsShown = usePlanDetailsShown();
  const plan = React.useMemo(() => (excluded ? planChecklist(text, excluded).text : text), [text, excluded]);
  const { summary, details } = React.useMemo(() => splitPlanDetails(plan), [plan]);
  const switchable = Boolean(summary && details);
  const body = switchable && !detailsShown ? summary : plan;
  const onToggleRef = React.useRef(onToggleItem);
  onToggleRef.current = onToggleItem;
  const onTask = React.useCallback(
    (line: number, checked: boolean) => onToggleRef.current?.(planTaskText(body.split('\n')[line - 1] ?? ''), checked),
    [body]
  );
  return (
    <div className="space-y-2">
      {switchable && (
        <div role="group" aria-label={t.planViewAria} className="ml-auto flex w-fit rounded-mc-lg bg-[var(--user-bubble)] p-0.5">
          {[false, true].map((details) => (
            <button
              key={String(details)}
              type="button"
              aria-pressed={detailsShown === details}
              onClick={() => setStoredPlanDetails(details)}
              className={`min-h-[32px] rounded-mc-lg px-3 text-xs font-medium ${
                detailsShown === details ? 'bg-[var(--card)] text-[var(--foreground)] shadow-sm' : 'text-[var(--foreground-muted)]'
              }`}
            >
              {details ? t.planViewDetails : t.planViewSummary}
            </button>
          ))}
        </div>
      )}
      <MarkdownView text={body} highlight={highlight} onTask={onToggleItem ? onTask : undefined} />
    </div>
  );
};
