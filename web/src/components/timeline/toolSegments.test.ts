import type { ThreadMessage } from './projection';
import { buildToolSegments } from './toolSegments';

function assertEqual<T>(actual: T, expected: T, label: string): void {
  if (actual !== expected) throw new Error(`${label}: 期望 ${String(expected)}，实际为 ${String(actual)}`);
}

const message = (id: string, role: string, at: string, extra: Partial<ThreadMessage> = {}): ThreadMessage => ({
  id, role, text: '', createdAt: at, turnIndex: 1, turnID: 'turn', ...extra
});

const tool = (id: string, at: string): ThreadMessage =>
  message(id, 'tool', at, { kind: 'tool', toolName: 'bash', toolStatus: 'completed' });
const thinking = (id: string, at: string): ThreadMessage => message(id, 'thinking', at, { kind: 'thinking' });
const assistant = (id: string, at: string): ThreadMessage => message(id, 'assistant', at, { kind: 'assistant', text: '正文' });

// (a) 只有一段连续活动行：不再折叠
const single = buildToolSegments([
  thinking('t1', '2026-11-06T08:00:01.000Z'),
  tool('c1', '2026-11-06T08:00:02.000Z'),
  tool('c2', '2026-11-06T08:00:03.000Z'),
]);
assertEqual(single.length, 1, '单段回合只返回一段');
assertEqual(single[0].collapsible, false, '单段回合不折叠');
assertEqual(single[0].entries.length, 3, '单段回合保留全部条目');
assertEqual(single[0].key, 't1', '单段回合的 key 不变');

// (b) 两段活动行中间夹一条非活动条目：两段都保持可折叠
const multi = buildToolSegments([
  tool('c1', '2026-11-06T08:00:01.000Z'),
  tool('c2', '2026-11-06T08:00:02.000Z'),
  assistant('a1', '2026-11-06T08:00:03.000Z'),
  tool('c3', '2026-11-06T08:00:04.000Z'),
  tool('c4', '2026-11-06T08:00:05.000Z'),
]);
assertEqual(multi.length, 3, '多段回合按连续活动行切分');
assertEqual(multi[0].collapsible, true, '第一段仍可折叠');
assertEqual(multi[1].collapsible, false, '中间正文条目单独展示');
assertEqual(multi[2].collapsible, true, '第二段仍可折叠');

// (c) 只有一条工具调用：原行为不变
const lone = buildToolSegments([tool('c1', '2026-11-06T08:00:01.000Z')]);
assertEqual(lone.length, 1, '单条工具调用只返回一段');
assertEqual(lone[0].collapsible, false, '单条工具调用不折叠');

// (d) 裸名 exit_plan_mode 拆出前后活动段生成 planHandoff 段
const handoff = message('h1', 'tool', '2026-11-06T08:00:03.500Z', {
  kind: 'tool',
  toolName: 'exit_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ plan: '# 实施计划\n- 第一步' })
});
const splitByHandoff = buildToolSegments([
  tool('c1', '2026-11-06T08:00:01.000Z'),
  tool('c2', '2026-11-06T08:00:02.000Z'),
  handoff,
  tool('c3', '2026-11-06T08:00:04.000Z'),
  tool('c4', '2026-11-06T08:00:05.000Z')
]);
assertEqual(splitByHandoff.length, 3, 'exit_plan_mode 应把前后工具拆成三段');
assertEqual(splitByHandoff[0].collapsible, true, '前置规划工具组可折叠');
assertEqual(splitByHandoff[1].collapsible, false, '规划交接段不包裹工具组头');
assertEqual(splitByHandoff[1].planHandoff, '# 实施计划\n- 第一步', '规划交接段携带 Markdown 正文');
assertEqual(splitByHandoff[2].collapsible, true, '后续执行工具组可折叠');

// (e) 同回合有 plan_decision 审批卡、非裸名或失败时不拆出规划交接段
const suppressedByDecision = buildToolSegments(
  [
    tool('c1', '2026-11-06T08:00:01.000Z'),
    handoff,
    tool('c2', '2026-11-06T08:00:04.000Z')
  ],
  { hasPlanDecision: true }
);
assertEqual(suppressedByDecision.length, 1, '同回合已有 plan_decision 时保持连续活动段');
assertEqual(suppressedByDecision[0].planHandoff, undefined, '同回合已有 plan_decision 时不生成 planHandoff');

const mcpHandoff = message('h2', 'tool', '2026-11-06T08:00:03.500Z', {
  kind: 'tool',
  toolName: 'mcp_mcode__exit_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ plan: '# 外部' })
});
const failedHandoff = message('h3', 'tool', '2026-11-06T08:00:03.500Z', {
  kind: 'tool',
  toolName: 'exit_plan_mode',
  toolStatus: 'failed',
  toolInput: JSON.stringify({ plan: '# 失败' })
});
const emptyHandoff = message('h4', 'tool', '2026-11-06T08:00:03.500Z', {
  kind: 'tool',
  toolName: 'exit_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ plan: '   ' })
});
const nonHandoffSegs = buildToolSegments([
  tool('c1', '2026-11-06T08:00:01.000Z'),
  mcpHandoff,
  failedHandoff,
  emptyHandoff
]);
assertEqual(nonHandoffSegs.length, 1, '排除项不打断连续工具组');
assertEqual(nonHandoffSegs[0].planHandoff, undefined, '排除项不产生 planHandoff');

// (f) 裸名 enter_plan_mode 同样拆出前后活动段且不受 hasPlanDecision 抑制
const reviewEntry = message('e1', 'tool', '2026-11-06T08:00:03.500Z', {
  kind: 'tool',
  toolName: 'enter_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ reason: '状态汇报：已完成修复' })
});
const splitByReview = buildToolSegments(
  [
    tool('c1', '2026-11-06T08:00:01.000Z'),
    tool('c2', '2026-11-06T08:00:02.000Z'),
    reviewEntry,
    tool('c3', '2026-11-06T08:00:04.000Z'),
    tool('c4', '2026-11-06T08:00:05.000Z')
  ],
  { hasPlanDecision: true }
);
assertEqual(splitByReview.length, 3, 'enter_plan_mode 在有 plan_decision 时仍应切分前后工具组');
assertEqual(splitByReview[1].planHandoffKind, 'enter', '规划复审段标记为 enter');
assertEqual(splitByReview[1].planHandoff, '状态汇报：已完成修复', '规划复审段携带 reason 正文');
