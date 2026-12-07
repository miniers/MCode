import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../../context/RemoteContext';
import { LanguageProvider } from '../../i18n/LanguageProvider';
import { TimelineEntry } from '../ThreadTimeline';
import { PlanHandoffCard } from './PlanHandoffCard';
import { extractPlanHandoff, planHandoffTitle } from './planHandoff';
import { buildTimelineItems, type ThreadMessage } from './projection';

function assert(condition: unknown, label: string): void {
  if (!condition) throw new Error(label);
}

function assertEqual<T>(actual: T, expected: T, label: string): void {
  if (actual !== expected) {
    throw new Error(`${label}: expected ${String(expected)}, got ${String(actual)}`);
  }
}

// 1. extractPlanHandoff 提取与排除边界
const handoffMsg: ThreadMessage = {
  id: 'h1',
  role: 'tool',
  kind: 'tool',
  toolName: 'exit_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ plan: '# 实施计划\n- 第一步' }),
  text: 'exit_plan_mode {}',
  createdAt: '2026-12-07T10:00:00Z',
  turnIndex: 1,
  turnID: 'turn-1'
};
assertEqual(extractPlanHandoff(handoffMsg), '# 实施计划\n- 第一步', 'extracts from toolInput');
assertEqual(
  extractPlanHandoff({
    ...handoffMsg,
    toolInput: '',
    text: 'exit_plan_mode {"plan":"## 回退标题\\n正文"}'
  }),
  '## 回退标题\n正文',
  'falls back to message.text'
);
assertEqual(
  extractPlanHandoff({ ...handoffMsg, toolName: 'mcp_mcode__exit_plan_mode' }),
  null,
  'excludes mcp prefixed exit_plan_mode'
);
assertEqual(
  extractPlanHandoff({ ...handoffMsg, toolName: 'ExitPlanMode' }),
  null,
  'excludes ExitPlanMode'
);
assertEqual(
  extractPlanHandoff({ ...handoffMsg, toolStatus: 'failed' }),
  null,
  'excludes failed tool'
);
assertEqual(
  extractPlanHandoff({ ...handoffMsg, toolInput: JSON.stringify({ plan: '  ' }) }),
  null,
  'excludes blank plan'
);

// 2. planHandoffTitle 标题提取
assertEqual(planHandoffTitle('# 修复刷新 #\n正文'), '修复刷新', 'ATX heading title');
assertEqual(
  planHandoffTitle('修复右栏 Git 提交后不刷新的缺陷。\n\n### 根因'),
  '修复右栏 Git 提交后不刷新的缺陷。',
  'plain first line fallback'
);
assertEqual(planHandoffTitle('- 检查调用点\n- 补测试'), '检查调用点', 'list prefix stripped');
assertEqual(planHandoffTitle('```ts\n# fence\n```\n> 引用标题'), '引用标题', 'skips fenced block');
assertEqual(planHandoffTitle('   \n```txt\n```\n'), '', 'empty plan returns empty string');

// 3. 中英文紧凑折叠卡渲染
const zhHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'zh-Hans' },
    React.createElement(PlanHandoffCard, { plan: '# 修复步骤面板\n\n- 补齐 steps 解析' })
  )
);
assert(zhHtml.includes('data-plan-handoff-card="true"'), 'renders handoff card');
assert(zhHtml.includes('规划交接'), 'renders zh-Hans label');
assert(zhHtml.includes('修复步骤面板'), 'renders plan title');
assert(zhHtml.includes('aria-expanded="false"'), 'defaults to collapsed');
assert(!zhHtml.includes('补齐 steps 解析'), 'collapsed card hides markdown body');

const enHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(PlanHandoffCard, { plan: '# Fix Step Panel\n\n- Support steps' })
  )
);
assert(enHtml.includes('Plan Handoff'), 'renders en label');
assert(enHtml.includes('Fix Step Panel'), 'renders en title');
assert(!enHtml.includes('规划交接'), 'en view does not render zh-Hans label');

// 4. projection + TimelineEntry 联动：默认展开 workRecord 时呈现交接卡；同回合有 plan_decision 时不升级
const t0 = '2026-12-07T10:00:00Z';
const t1 = '2026-12-07T10:00:05Z';
const baseMessages: ThreadMessage[] = [
  { id: 'u1', role: 'user', kind: 'user', text: '排查问题', createdAt: t0, turnIndex: 1, turnID: 'turn-1' },
  {
    id: 'r1',
    role: 'tool',
    kind: 'tool',
    toolName: 'read_file',
    toolStatus: 'completed',
    toolInput: '{"path":"a.ts"}',
    text: '',
    createdAt: t0,
    turnIndex: 1,
    turnID: 'turn-1'
  },
  handoffMsg,
  { id: 'a1', role: 'assistant', kind: 'assistant', text: '已修好', createdAt: t1, turnIndex: 1, turnID: 'turn-1', isFinalResponse: true }
];

const renderWork = (msgs: ThreadMessage[]) => {
  const items = buildTimelineItems(msgs);
  const work = items.find((item) => item.type === 'workRecord');
  if (!work || work.type !== 'workRecord') throw new Error('expected workRecord item');
  return renderToStaticMarkup(
    React.createElement(
      RemoteProvider,
      null,
      React.createElement(TimelineEntry, {
        activity: {},
        threadID: 'th1',
        item: work,
        expanded: true,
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
};

const expandedWorkHtml = renderWork(baseMessages);
assert(expandedWorkHtml.includes('data-plan-handoff-card="true"'), 'workRecord renders PlanHandoffCard');

const withDecisionHtml = renderWork([
  ...baseMessages,
  {
    id: 'pd1',
    role: 'system',
    kind: 'plan_decision' as ThreadMessage['kind'],
    text: JSON.stringify({ requestID: 'req-1', approved: true, plan: '# 实施计划', feedback: '' }),
    createdAt: t1,
    turnIndex: 1,
    turnID: 'turn-1'
  }
]);
assert(!withDecisionHtml.includes('data-plan-handoff-card="true"'), 'plan_decision suppresses PlanHandoffCard');
