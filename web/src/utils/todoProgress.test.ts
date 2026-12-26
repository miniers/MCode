import type { RemoteTodoPlan } from '../types/generated';
import { shouldShowTodoProgress, todoProgressText } from './todoProgress';

function assertEqual<T>(actual: T, expected: T, label: string): void {
  if (actual !== expected) {
    throw new Error(`${label}：期望 ${String(expected)}，实际为 ${String(actual)}`);
  }
}

const plan = (done: number, total: number, current = ''): RemoteTodoPlan => ({
  items: Array.from({ length: total }, (_, i) => ({ text: `第${i + 1}步`, status: i < done ? 'completed' : 'pending' })),
  done,
  current
});
const user = { role: 'user' };
const todo = (value: RemoteTodoPlan) => ({ role: 'tool', tool: { category: 'other' as const, todo: value } });
const open = plan(1, 3, '第2步');
const finished = plan(2, 2);

assertEqual(shouldShowTodoProgress([], true), null, '没有消息');
assertEqual(shouldShowTodoProgress([user], true), null, '没有待办');
assertEqual(shouldShowTodoProgress([user, todo(open)], true), open, '运行中且未完成');
assertEqual(shouldShowTodoProgress([todo(open), user], true), open, '运行中沿用上一轮未完成的清单');
assertEqual(shouldShowTodoProgress([user, todo(open)], false), open, '本轮结束后仍显示未完成的清单');
assertEqual(shouldShowTodoProgress([todo(open), user, { role: 'assistant' }], false), null, '结束后不显示上一轮的旧清单');
assertEqual(shouldShowTodoProgress([user, todo(open), todo(finished)], true), null, '最新清单已全部完成');

assertEqual(todoProgressText(plan(1, 3, '正在   处理\n任务')), '1/3 · 正在 处理 任务', '空白折叠');
assertEqual(todoProgressText(plan(1, 2, '1234567890'), 4), '1/2 · 1234', '按 maxRunes 截断');
assertEqual(todoProgressText(finished), '2/2', '没有当前项时不带分隔符');
