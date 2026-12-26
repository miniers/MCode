// 输入框上方待办进度胶囊的显示条件与文案；清单本身由宿主解析好，放在工具消息的 tool.todo 里。
import type { RemoteThreadMessage, RemoteTodoPlan } from '../types/generated';

type TodoSourceMessage = Pick<RemoteThreadMessage, 'role' | 'tool'>;

/**
 * 有待办、未全部完成，而且会话正在运行，或最新待办出现在最后一条用户消息之后（这一轮的新进度）时
 * 返回最新一份清单；否则返回 null（不显示）。
 */
export function shouldShowTodoProgress(
  messages: readonly TodoSourceMessage[],
  isRunning: boolean
): RemoteTodoPlan | null {
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const plan = messages[i].tool?.todo;
    if (plan) return plan.done < plan.items.length ? plan : null;
    if (messages[i].role === 'user' && !isRunning) return null;
  }
  return null;
}

/** 胶囊正文：「完成数/总数 · 进行中那一项」（正文按 maxRunes 截断）。 */
export function todoProgressText(plan: RemoteTodoPlan, maxRunes = 60): string {
  const head = `${plan.done}/${plan.items.length}`;
  const current = [...plan.current].slice(0, maxRunes).join('').replace(/\s+/g, ' ').trim();
  return current ? `${head} · ${current}` : head;
}
