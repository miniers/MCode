import { parseRoute } from './route';

function assertEqual(actual: unknown, expected: unknown): void {
  if (JSON.stringify(actual) !== JSON.stringify(expected)) throw new Error(`Expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

assertEqual(parseRoute('#/'), { kind: 'home' });
// 已移除的顶层页回落到首页。
for (const hash of ['#/board', '#/automations', '#/automations/auto-1', '#/pr', '#/pr/12']) {
  assertEqual(parseRoute(hash), { kind: 'home' });
}
assertEqual(parseRoute('#/t/thread%201/review'), { kind: 'thread', threadID: 'thread 1', subview: 'review' });
assertEqual(parseRoute('#/t/thread%201/scripts'), { kind: 'thread', threadID: 'thread 1', subview: 'scripts' });
// 已移除的会话子页回落到对应会话。
for (const page of ['git', 'files', 'files/src%2Fa.ts', 'context', 'logs']) {
  assertEqual(parseRoute(`#/t/thread%201/${page}`), { kind: 'thread', threadID: 'thread 1' });
}
assertEqual(parseRoute('#/t/thread%201/scripts/extra'), { kind: 'home' });
assertEqual(parseRoute('#/task/task%201'), { kind: 'task', taskID: 'task 1' });
