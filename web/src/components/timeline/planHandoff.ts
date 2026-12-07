import type { ThreadMessage } from './projection';
import { isBlockedToolEntry, isFailedToolEntry } from './projection';

function isToolCallMessage(message: ThreadMessage): boolean {
  return message.kind === 'tool' || (!message.kind && message.role === 'tool');
}

function parsePlanFieldFromJSON(raw: string | undefined): string | null {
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
  const plan = (parsed as { plan?: unknown }).plan;
  if (typeof plan !== 'string') return null;
  const trimmed = plan.trim();
  return trimmed.length > 0 ? trimmed : null;
}

/**
 * 提取裸名 `exit_plan_mode` 工具调用中的内部交接 Markdown 计划正文。
 * 排除带命名空间前缀的调用、失败/拦截调用以及空 plan。
 */
export function extractPlanHandoff(message: ThreadMessage): string | null {
  if (!isToolCallMessage(message)) return null;
  if ((message.toolName ?? '').trim() !== 'exit_plan_mode') return null;
  if (isFailedToolEntry(message) || isBlockedToolEntry(message)) return null;

  const fromInput = parsePlanFieldFromJSON(message.toolInput);
  if (fromInput) return fromInput;

  const text = message.text ?? '';
  const start = text.indexOf('{');
  if (start < 0) return null;
  return parsePlanFieldFromJSON(text.slice(start));
}

/**
 * 从规划交接正文提取单行标题：跳过代码围栏，取第一条非空行，
 * 剥掉一至三级 ATX 标题标记或常见列表/引用前缀并规整空白。
 */
export function planHandoffTitle(plan: string): string {
  const lines = plan.replace(/\r\n/g, '\n').split('\n');
  let fence = '';
  let fenceLen = 0;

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
      if (cleaned) return cleaned;
      continue;
    }

    let stripped = line;
    while (/^(?:[-*>][ \t]+)/.test(stripped)) {
      stripped = stripped.replace(/^(?:[-*>][ \t]+)/, '').trim();
    }
    if (stripped === '-' || stripped === '*' || stripped === '>') continue;
    const cleaned = stripped.replace(/\s+/g, ' ').trim();
    if (cleaned) return cleaned;
  }

  return '';
}
