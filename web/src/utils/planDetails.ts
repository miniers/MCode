// 计划执行细节拆分：独占一行的「## 执行细节」或「## Implementation details」从该行到文末默认收起，仅展示上半部分。

const PLAN_DETAILS_HEADINGS = new Set(['## 执行细节', '## Implementation details']);

/** 代码块围栏行的标记（``` 或 ~~~），不是围栏行时返回空串。 */
function fenceMarker(trimmed: string): string {
  for (const marker of ['```', '~~~']) {
    if (trimmed.startsWith(marker)) return marker;
  }
  return '';
}

export interface PlanDetailsSplit {
  summary: string;
  details: string;
}

/**
 * 将计划正文按首个围栏外的「## 执行细节」或「## Implementation details」标题行拆分为 summary 和 details。
 * 找不到该标题行时原样返回 `{ summary: plan, details: '' }`。
 */
export function splitPlanDetails(plan: string): PlanDetailsSplit {
  const normalized = plan.replace(/\r\n/g, '\n');
  const lines = normalized.split('\n');
  let fence = '';
  for (let i = 0; i < lines.length; i += 1) {
    const trimmed = lines[i].trim();
    const marker = fenceMarker(trimmed);
    if (marker) {
      if (!fence) fence = marker;
      else if (fence === marker) fence = '';
      continue;
    }
    if (fence) continue;
    if (PLAN_DETAILS_HEADINGS.has(trimmed)) {
      return {
        summary: lines.slice(0, i).join('\n').trim(),
        details: lines.slice(i + 1).join('\n').trim()
      };
    }
  }
  return { summary: plan, details: '' };
}

/** 任务列表项的标记部分，第一组是列表符号。 */
const PLAN_TASK_PATTERN = /^(\s*(?:[-*+]|\d+[.)])\s+)\[[ xX]\]\s+/;

/** 去掉任务列表标记，返回改动项原文。 */
export function planTaskText(line: string): string {
  return line.replace(PLAN_TASK_PATTERN, '').trim();
}

/**
 * 取出计划里可以单独去掉的改动项（执行细节之前、围栏之外、顶格的「- [x] 」），
 * 并返回按 excluded 去掉勾选的正文。规则与桌面端 planChecklist 一致。
 */
export function planChecklist(plan: string, excluded: readonly string[]): { text: string; items: string[] } {
  const items: string[] = [];
  let fence = '';
  let inDetails = false;
  const lines = plan.split('\n').map((raw) => {
    const trimmed = raw.trim();
    const marker = fenceMarker(trimmed);
    if (marker) {
      if (!fence) fence = marker;
      else if (fence === marker) fence = '';
      return raw;
    }
    if (fence) return raw;
    inDetails = inDetails || PLAN_DETAILS_HEADINGS.has(trimmed);
    const item = raw.startsWith('- [x] ') && !inDetails ? raw.slice('- [x] '.length).trim() : '';
    if (item) {
      items.push(item);
      return excluded.includes(item) ? `- [ ] ${item}` : raw;
    }
    return raw.replace(PLAN_TASK_PATTERN, '$1');
  });
  return items.length > 0 ? { text: lines.join('\n'), items } : { text: plan, items };
}
