import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../../context/RemoteContext';
import { TimelineEntry } from '../ThreadTimeline';
import { TodoProgressPill } from '../thread/TodoProgressPill';
import type { RemoteTodoPlan, RemoteToolView } from '../../types/generated';
import { turnChecklist, type ThreadMessage } from './projection';
import { TurnChecklistCard, TurnChecklistTrigger } from './TurnChecklist';

function assertEqual<T>(actual: T, expected: T, label: string): void {
  if (actual !== expected) {
    throw new Error(`${label}: expected ${String(expected)}, got ${String(actual)}`);
  }
}

function assert(condition: unknown, label: string): void {
  if (!condition) throw new Error(label);
}

const msg = (
  id: string,
  role: string,
  at: string,
  extra: Partial<ThreadMessage> = {}
): ThreadMessage => ({
  id,
  role,
  text: '',
  createdAt: at,
  turnIndex: 1,
  turnID: 'turn-1',
  ...extra
});

/** 待办清单由宿主解析好（见 internal/toolview），测试里直接给出。 */
const todoTool = (items: RemoteTodoPlan['items'], done: number, current = ''): RemoteToolView => ({
  category: 'other',
  todo: { items, done, current }
});

const t0 = '2026-11-24T10:00:00.000Z';
const t1 = '2026-11-24T10:00:05.000Z';
const t2 = '2026-11-24T10:00:10.000Z';
const t3 = '2026-11-24T10:00:15.000Z';
const t4 = '2026-11-24T10:00:20.000Z';

// 1. 无清单返回 null
assertEqual(turnChecklist([]), null, 'empty messages return null');
assertEqual(
  turnChecklist([
    msg('u1', 'user', t0, { kind: 'user', text: 'hello' }),
    msg('tool1', 'tool', t1, { kind: 'tool', toolName: 'Bash', toolInput: '{"command":"ls"}' }),
    msg('a1', 'assistant', t2, { kind: 'assistant', text: 'done' })
  ]),
  null,
  'messages without todo tool return null'
);

// 2. 取本回合最后一份清单并准确统计 done / total
const firstTodos = todoTool([
  { text: '第一步', status: 'in_progress' },
  { text: '第二步', status: 'pending' }
], 0);
const latestTodos = todoTool([
  { text: '第一步', status: 'completed' },
  { text: '第二步', status: 'completed' },
  { text: '第三步', status: 'in_progress' },
  { text: '第四步', status: 'pending' }
], 2);

const turnResult = turnChecklist([
  msg('u1', 'user', t0, { kind: 'user', text: 'start' }),
  msg('todo1', 'tool', t1, { kind: 'tool', toolName: 'TodoWrite', tool: firstTodos }),
  msg('read1', 'tool', t2, { kind: 'tool', toolName: 'Read', toolInput: '{"path":"a.ts"}' }),
  msg('todo2', 'tool', t3, { kind: 'tool', toolName: 'TodoWrite', tool: latestTodos }),
  msg('bash1', 'tool', t4, { kind: 'tool', toolName: 'Bash', toolInput: '{"command":"pwd"}' })
]);
if (!turnResult) throw new Error('expected checklist for turn');
assertEqual(turnResult.done, 2, 'done count matches completed items');
assertEqual(turnResult.items.length, 4, 'total count matches all items');
assertEqual(turnResult.items[2].text, '第三步', 'uses latest checklist items');
assertEqual(turnResult.items[2].status, 'in_progress', 'preserves in_progress status');

// 3. 全部完成的清单
const planResult = turnChecklist([
  msg('plan1', 'tool', t1, {
    kind: 'tool',
    tool: todoTool([
      { text: '检查类型', status: 'completed' },
      { text: '补充测试', status: 'completed' }
    ], 2)
  })
]);
if (!planResult) throw new Error('expected checklist for update_plan');
assertEqual(planResult.done, 2, 'plan done count');
assertEqual(planResult.items.length, 2, 'plan total count');

// 4. 跨回合不串：上一轮有清单，新一轮用户消息后无清单时返回 null
assertEqual(
  turnChecklist([
    msg('u1', 'user', t0, { kind: 'user', text: 'turn 1' }),
    msg('todo1', 'tool', t1, { kind: 'tool', toolName: 'TodoWrite', tool: latestTodos }),
    msg('u2', 'user', t2, { kind: 'user', text: 'turn 2', turnIndex: 2, turnID: 'turn-2' }),
    msg('bash2', 'tool', t3, { kind: 'tool', toolName: 'Bash', toolInput: '{"command":"ls"}', turnIndex: 2, turnID: 'turn-2' })
  ]),
  null,
  'previous turn checklist does not leak across user boundary'
);

assertEqual(
  turnChecklist([
    msg('u1', 'user', t0, { text: 'turn 1' }),
    msg('todo1', 'tool', t1, { kind: 'tool', toolName: 'TodoWrite', tool: latestTodos }),
    msg('u2', 'user', t2, { text: 'turn 2', turnIndex: 2, turnID: 'turn-2' })
  ]),
  null,
  'new turn with no tool messages yet returns null'
);

const secondTurnTodos = todoTool([{ text: '新回合任务', status: 'pending' }], 0);
const secondTurnResult = turnChecklist([
  msg('u1', 'user', t0, { kind: 'user', text: 'turn 1' }),
  msg('todo1', 'tool', t1, { kind: 'tool', toolName: 'TodoWrite', tool: latestTodos }),
  msg('u2', 'user', t2, { kind: 'user', text: 'turn 2', turnIndex: 2, turnID: 'turn-2' }),
  msg('todo2', 'tool', t3, { kind: 'tool', toolName: 'TodoWrite', tool: secondTurnTodos, turnIndex: 2, turnID: 'turn-2' })
]);
if (!secondTurnResult) throw new Error('expected checklist for second turn');
assertEqual(secondTurnResult.items.length, 1, 'second turn uses its own checklist');
assertEqual(secondTurnResult.items[0].text, '新回合任务', 'second turn item text');

// 5. UI 渲染：头部文案与图标、清单卡片图标与状态、默认开合、无清单保持原样
const incompleteTriggerHtml = renderToStaticMarkup(
  React.createElement(TurnChecklistTrigger, { checklist: turnResult, open: false, onToggle: () => {} })
);
assert(incompleteTriggerHtml.includes('2/4 步'), 'incomplete trigger renders done/total 步');
assert(!incompleteTriggerHtml.includes('--mc-success'), 'incomplete trigger uses hollow circle, not success');

const completeTriggerHtml = renderToStaticMarkup(
  React.createElement(TurnChecklistTrigger, { checklist: planResult, open: false, onToggle: () => {} })
);
assert(completeTriggerHtml.includes('2/2 步'), 'complete trigger renders done/total 步');
assert(completeTriggerHtml.includes('--mc-success'), 'complete trigger uses success color');

const runningCardHtml = renderToStaticMarkup(
  React.createElement(TurnChecklistCard, { checklist: turnResult, open: true, running: true })
);
assert(runningCardHtml.includes('is-open'), 'running card is open');
assert(runningCardHtml.includes('aria-label="进行中"'), 'in_progress while running uses RunningGlyph');
assert(runningCardHtml.includes('--mc-success'), 'completed step uses success color');
assert(runningCardHtml.includes('--mc-border'), 'pending step uses border color');
assert(!runningCardHtml.includes('line-through'), 'checklist items have no strikethrough');
assert(!runningCardHtml.includes('<progress'), 'checklist card has no progress bar');

const stoppedCardHtml = renderToStaticMarkup(
  React.createElement(TurnChecklistCard, { checklist: turnResult, open: true, running: false })
);
assert(!stoppedCardHtml.includes('aria-label="进行中"'), 'stopped in_progress does not use RunningGlyph');
assert(stoppedCardHtml.includes('--mc-accent'), 'stopped in_progress uses accent dot');

// TimelineEntry 接入：运行中与结束后都默认收起，即使「用时」折叠体收起也可见
const todoEntry = msg('todo-entry', 'tool', t1, {
  kind: 'tool',
  toolName: 'TodoWrite',
  tool: latestTodos,
  turnStartedAt: t0,
  turnCompletedAt: t2
});
const renderWorkEntry = (turnStatus: 'running' | 'completed', entries: ThreadMessage[]) =>
  renderToStaticMarkup(
    React.createElement(
      RemoteProvider,
      null,
      React.createElement(TimelineEntry, {
        activity: {},
        threadID: 'thread',
        item: {
          type: 'workRecord',
          turnID: 'turn-1',
          turnIndex: 1,
          turnStatus,
          turnStartedAt: t0,
          turnCompletedAt: turnStatus === 'running' ? undefined : t2,
          entries
        },
        expanded: false,
        copyState: null,
        minuteTick: 0,
        onToggleExpanded: () => {},
        onToggleWorkRecord: () => {},
        segmentOpenState: {},
        onToggleToolSegment: () => {},
        autoCollapse: false,
        onCopyMessage: () => {},
        canBranch: false,
        highlighted: false,
        decisionAnswers: {}
      })
    )
  );

const runningWorkHtml = renderWorkEntry('running', [todoEntry]);
assert(runningWorkHtml.includes('data-turn-checklist-trigger="true"'), 'running workRecord renders checklist trigger');
assert(runningWorkHtml.includes('data-checklist-open="false"'), 'running workRecord checklist defaults to collapsed');
assert(!runningWorkHtml.includes('data-expanded-work-record'), 'checklist card renders outside collapsed work body');

const completedWorkHtml = renderWorkEntry('completed', [todoEntry]);
assert(completedWorkHtml.includes('data-turn-checklist-trigger="true"'), 'completed workRecord renders checklist trigger');
assert(completedWorkHtml.includes('data-checklist-open="false"'), 'completed workRecord checklist defaults to collapsed');

const noChecklistHtml = renderWorkEntry('completed', [
  msg('bash-only', 'tool', t1, { kind: 'tool', toolName: 'Bash', toolInput: '{"command":"ls"}' })
]);
assert(!noChecklistHtml.includes('data-turn-checklist-trigger'), 'workRecord without checklist keeps original header');

// 6. update_steps 与 skipped/failed 五态在 TurnChecklistCard 和 TodoProgressPill 的渲染
const updateStepsEntry = msg('steps-entry', 'tool', t1, {
  kind: 'tool',
  toolName: 'update_steps',
  tool: todoTool([
    { text: '读取代码', status: 'completed' },
    { text: '跳过步骤', status: 'skipped' },
    { text: '失败检查', status: 'failed' },
    { text: '进行中项', status: 'in_progress' },
    { text: '待做项', status: 'pending' }
  ], 2, '进行中项')
});
const fiveStateChecklist = turnChecklist([updateStepsEntry]);
if (!fiveStateChecklist) throw new Error('expected checklist for update_steps');
assertEqual(fiveStateChecklist.done, 2, 'completed + skipped count as done in checklist');
assertEqual(fiveStateChecklist.items.length, 5, 'five-state checklist total');

const fiveStateCardHtml = renderToStaticMarkup(
  React.createElement(TurnChecklistCard, { checklist: fiveStateChecklist, open: true, running: true })
);
assert(fiveStateCardHtml.includes('data-checklist-status="skipped"'), 'renders skipped row');
assert(fiveStateCardHtml.includes('data-checklist-status="failed"'), 'renders failed row');
assert(fiveStateCardHtml.includes('text-[var(--danger-foreground)]'), 'failed row uses danger color');
assert(fiveStateCardHtml.includes('line-through'), 'skipped row uses line-through');

const pillHtml = renderToStaticMarkup(
  React.createElement(TodoProgressPill, {
    messages: [msg('u1', 'user', t0, { kind: 'user', text: 'start' }), updateStepsEntry],
    isRunning: true,
    expanded: false,
    onExpandedChange: () => {}
  })
);
assert(pillHtml.includes('2/5 · 进行中项'), 'pill shows done/total and current in_progress step');
