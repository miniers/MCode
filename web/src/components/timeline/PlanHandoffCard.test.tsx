import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../../context/RemoteContext';
import { LanguageProvider } from '../../i18n/LanguageProvider';
import { TimelineEntry } from '../ThreadTimeline';
import { PlanHandoffCard } from './PlanHandoffCard';
import { extractPlanHandoff, extractPlanHandoffData, planHandoffTitle, planHandoffTitleForKind } from './planHandoff';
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

// 5. enter_plan_mode 规划复审卡提取、前缀剥离、渲染及不被 plan_decision 抑制
const reviewMsg: ThreadMessage = {
  id: 'e1',
  role: 'tool',
  kind: 'tool',
  toolName: 'enter_plan_mode',
  toolStatus: 'completed',
  toolInput: JSON.stringify({ reason: '状态汇报：\n已完成：\n1. 清理剩余生产侧未追踪读取：\n- turn_files_card.go' }),
  text: 'enter_plan_mode {}',
  createdAt: '2026-12-07T10:00:00Z',
  turnIndex: 1,
  turnID: 'turn-1'
};
const extractedReview = extractPlanHandoffData(reviewMsg);
assertEqual(extractedReview?.kind, 'enter', 'extracts enter_plan_mode kind');
assert(extractedReview?.text.includes('turn_files_card.go'), 'extracts enter_plan_mode reason');
assertEqual(extractPlanHandoff(reviewMsg), null, 'extractPlanHandoff remains exit-only');
assertEqual(
  extractPlanHandoffData({ ...reviewMsg, toolName: 'mcp_mcode__enter_plan_mode' }),
  null,
  'excludes mcp prefixed enter_plan_mode'
);
assertEqual(
  extractPlanHandoffData({ ...reviewMsg, toolStatus: 'failed' }),
  null,
  'excludes failed enter_plan_mode'
);
assertEqual(
  extractPlanHandoffData({ ...reviewMsg, toolInput: JSON.stringify({ reason: '  ' }) }),
  null,
  'excludes blank enter_plan_mode reason'
);
assertEqual(
  planHandoffTitleForKind('enter', '状态汇报：\n已完成：\n1. 清理剩余生产侧未追踪读取：'),
  '已完成：清理剩余生产侧未追踪读取',
  'strips lead prefix and joins colon line'
);
assertEqual(
  planHandoffTitleForKind('enter', '状态汇报：已完成登录刷新'),
  '已完成登录刷新',
  'strips inline lead prefix'
);
assertEqual(
  planHandoffTitleForKind('enter', 'Status report:\nCompleted:\n- Fix parser'),
  'Completed: Fix parser',
  'strips English status report prefix'
);

const reviewZhHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'zh-Hans' },
    React.createElement(PlanHandoffCard, {
      kind: 'enter',
      plan: '状态汇报：\n已完成：\n- turn_files_card.go'
    })
  )
);
assert(reviewZhHtml.includes('data-plan-handoff-kind="enter"'), 'renders enter kind attribute');
assert(reviewZhHtml.includes('规划复审'), 'renders zh-Hans review label');
assert(reviewZhHtml.includes('已完成：turn_files_card.go'), 'renders stripped review title');
assert(!reviewZhHtml.includes('状态汇报'), 'hides stripped lead prefix when collapsed');

const reviewEnHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(PlanHandoffCard, {
      kind: 'enter',
      plan: 'Status report:\nCompleted:\n- Fix parser'
    })
  )
);
assert(reviewEnHtml.includes('Plan Review'), 'renders en review label');
assert(reviewEnHtml.includes('Completed: Fix parser'), 'renders en review title');

const reviewWithDecisionHtml = renderWork([
  baseMessages[0],
  baseMessages[1],
  reviewMsg,
  handoffMsg,
  baseMessages[3],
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
assert(reviewWithDecisionHtml.includes('data-plan-handoff-kind="enter"'), 'plan_decision keeps enter_plan_mode');
assert(!reviewWithDecisionHtml.includes('data-plan-handoff-kind="exit"'), 'plan_decision suppresses exit_plan_mode');
