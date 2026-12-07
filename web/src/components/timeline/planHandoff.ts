import type { ThreadMessage } from './projection';
import { isBlockedToolEntry, isFailedToolEntry } from './projection';

export type PlanHandoffKind = 'exit' | 'enter';

export interface PlanHandoffData {
  kind: PlanHandoffKind;
  text: string;
}

function isToolCallMessage(message: ThreadMessage): boolean {
  return message.kind === 'tool' || (!message.kind && message.role === 'tool');
}

function parseStringFieldFromJSON(raw: string | undefined, field: 'plan' | 'reason'): string | null {
  if (!raw || !raw.trim()) return null;
  let parsed: unknown;
  try {
    parsed = JSON.parse(raw);
  } catch {
    const end = raw.lastIndexOf('}');
    if (end <= 0) return null;
    try {
      parsed = JSON.parse(raw.slice(0, end + 1));
    } catch {
      return null;
    }
  }
  if (!parsed || typeof parsed !== 'object') return null;
  const value = (parsed as Record<string, unknown>)[field];
  if (typeof value !== 'string') return null;
  const trimmed = value.trim();
  return trimmed.length > 0 ? trimmed : null;
}

/**
 * 提取裸名 `exit_plan_mode`（plan）或 `enter_plan_mode`（reason）的 Markdown 正文。
 * 排除带命名空间前缀的调用、失败/拦截调用以及空内容。
 */
export function extractPlanHandoffData(message: ThreadMessage): PlanHandoffData | null {
  if (!isToolCallMessage(message)) return null;
  if (isFailedToolEntry(message) || isBlockedToolEntry(message)) return null;

  const toolName = (message.toolName ?? '').trim();
  let kind: PlanHandoffKind;
  let field: 'plan' | 'reason';
  if (toolName === 'exit_plan_mode') {
    kind = 'exit';
    field = 'plan';
  } else if (toolName === 'enter_plan_mode') {
    kind = 'enter';
    field = 'reason';
  } else {
    return null;
  }

  const fromInput = parseStringFieldFromJSON(message.toolInput, field);
  if (fromInput) return { kind, text: fromInput };

  const text = message.text ?? '';
  const start = text.indexOf('{');
  if (start < 0) return null;
  const fromText = parseStringFieldFromJSON(text.slice(start), field);
  return fromText ? { kind, text: fromText } : null;
}

/**
 * 提取裸名 `exit_plan_mode` 工具调用中的内部交接 Markdown 计划正文。
 * 排除带命名空间前缀的调用、失败/拦截调用以及空 plan。
 */
export function extractPlanHandoff(message: ThreadMessage): string | null {
  const data = extractPlanHandoffData(message);
  return data?.kind === 'exit' ? data.text : null;
}

function cleanPlanLines(text: string, stripOrdered: boolean): string[] {
  const lines = text.replace(/\r\n/g, '\n').split('\n');
  let fence = '';
  let fenceLen = 0;
  const result: string[] = [];

  for (const raw of lines) {
    const line = raw.trim();
    if (line.startsWith('```') || line.startsWith('~~~')) {
      const marker = line[0];
      let count = 0;
      while (count < line.length && line[count] === marker) count += 1;
      if (!fence) {
        fence = marker;
        fenceLen = count;
        continue;
      }
      if (marker === fence && count >= fenceLen && line.slice(count).trim() === '') {
        fence = '';
        fenceLen = 0;
        continue;
      }
      continue;
    }
    if (fence || !line) continue;

    const heading = /^(#{1,3})[ \t]+(.+?)(?:[ \t]+#+)?$/.exec(line);
    if (heading) {
      const cleaned = heading[2].replace(/\s+/g, ' ').trim();
      if (cleaned) result.push(cleaned);
      continue;
    }

    let stripped = line;
    const prefixRe = stripOrdered ? /^(?:[-*>][ \t]+|\d+\.[ \t]+)/ : /^(?:[-*>][ \t]+)/;
    while (prefixRe.test(stripped)) {
      stripped = stripped.replace(prefixRe, '').trim();
    }
    if (stripped === '-' || stripped === '*' || stripped === '>') continue;
    const cleaned = stripped.replace(/\s+/g, ' ').trim();
    if (cleaned) result.push(cleaned);
  }

  return result;
}

function stripPlanReviewLeadPrefix(line: string): { rest: string; matched: boolean } {
  const match = /^(状态汇报|status report|progress report)(?=[ \t:：]|$)[ \t]*[:：]?[ \t]*(.*)$/i.exec(line);
  if (!match) return { rest: line, matched: false };
  return { rest: match[2].trim(), matched: true };
}

/**
 * 为规划阶段卡生成单行摘要：规划交接取第一条非空行，
 * 规划复审剥离「状态汇报：」引导前缀并合并短小节冒号行。
 */
export function planHandoffTitleForKind(kind: PlanHandoffKind, text: string): string {
  if (kind !== 'enter') {
    return planHandoffTitle(text);
  }
  let lines = cleanPlanLines(text, true);
  if (lines.length === 0) return '';

  const lead = stripPlanReviewLeadPrefix(lines[0]);
  if (lead.matched) {
    if (lead.rest) {
      lines = [lead.rest, ...lines.slice(1)];
    } else if (lines.length > 1) {
      lines = lines.slice(1);
    } else {
      return lines[0].replace(/[:：]+$/, '').trim();
    }
  }

  let head = lines[0];
  if (lines.length > 1 && Array.from(head).length <= 12 && (head.endsWith(':') || head.endsWith('：'))) {
    const next = lines[1].replace(/[:：]+$/, '').trim();
    if (next) {
      head = head.endsWith(':') ? `${head} ${next}` : `${head}${next}`;
    }
  }
  return head.replace(/[:：]+$/, '').trim();
}

/**
 * 从规划交接正文提取单行标题：跳过代码围栏，取第一条非空行，
 * 剥掉一至三级 ATX 标题标记或常见列表/引用前缀并规整空白。
 */
export function planHandoffTitle(plan: string): string {
  return cleanPlanLines(plan, false)[0] ?? '';
}
