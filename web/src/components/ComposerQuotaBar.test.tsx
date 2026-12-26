// 同 LazyFallback.test.tsx：web/ 没有测试运行器，顶层直接断言，失败时 throw。
// 这里只校验额度条的 class 字符串：真实排版（是否占文档流、是否被裁切）由浏览器负责。
// 额度数据来自远端，组件本体依赖 RemoteContext，因此不渲染，直接断言导出的常量。
import type { RemoteQuotaBudget, RemoteQuotaStatus, RemoteQuotaWindow } from '../types/quota';
import {
  QUOTA_STRIP_CLASS,
  QUOTA_STRIP_FLOATING_CLASS,
  groupByProvider,
  quotaStripClass,
  stripReadouts
} from './ComposerQuotaBar';

function assertIncludes(haystack: string, needle: string): void {
  if (!haystack.includes(needle)) {
    throw new Error(`期望 “${haystack}” 包含 “${needle}”`);
  }
}

function assertExcludes(haystack: string, needle: string): void {
  if (haystack.includes(needle)) {
    throw new Error(`期望 “${haystack}” 不包含 “${needle}”`);
  }
}

// 悬浮态：脱离文档流贴在容器下边缘，因此不能带文档流的 mt-1 间距。
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'absolute');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'left-0');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'right-0');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'top-full');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'pt-0.5');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'z-10');
assertExcludes(QUOTA_STRIP_FLOATING_CLASS, 'mt-1');
// 悬浮后仍要能横向滚动，交互样式不能丢。
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'overflow-x-auto');
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'no-scrollbar');
// 键盘弹起时靠这个标记 class 隐藏悬浮额度条。
assertIncludes(QUOTA_STRIP_FLOATING_CLASS, 'composer-quota-floating');

// 非悬浮态（默认）：与改动前的文档流行为一致。
assertIncludes(QUOTA_STRIP_CLASS, 'mt-1');
assertExcludes(QUOTA_STRIP_CLASS, 'absolute');
assertExcludes(QUOTA_STRIP_CLASS, 'top-full');
assertIncludes(QUOTA_STRIP_CLASS, 'overflow-x-auto');
assertIncludes(QUOTA_STRIP_CLASS, 'no-scrollbar');
assertExcludes(QUOTA_STRIP_CLASS, 'composer-quota-floating');

// 函数入口与常量必须一致，避免两处各说各话。
if (quotaStripClass(true) !== QUOTA_STRIP_FLOATING_CLASS) {
  throw new Error(`quotaStripClass(true) 应等于 QUOTA_STRIP_FLOATING_CLASS，实际为：${quotaStripClass(true)}`);
}
if (quotaStripClass(false) !== QUOTA_STRIP_CLASS) {
  throw new Error(`quotaStripClass(false) 应等于 QUOTA_STRIP_CLASS，实际为：${quotaStripClass(false)}`);
}

const status: RemoteQuotaStatus = { compact: '', tone: 'normal', detailLeft: '', detailRight: '', detail: '', detailTone: 'normal' };
const win = (
  shortLabel: string,
  periodMinutes: number,
  usedPercent: number,
  view: Partial<RemoteQuotaWindow['view']> = {},
  title = shortLabel
): RemoteQuotaWindow => ({
  period: null,
  title,
  usedPercent,
  resetsAt: null,
  view: { shortLabel, periodMinutes, ...status, ...view }
});

// 同为 agy 的 lead 与 bees budget 必须分成两组，且 lead 组排在前面（即便 bees 先出现且为 active）。
const mixedRoleBudgets: RemoteQuotaBudget[] = [
  {
    provider: 'agy',
    providerName: 'Antigravity',
    role: 'bees',
    profile: null,
    state: 'used',
    windows: [win('5h', 300, 12)],
    amount: null,
    readAt: null,
    account: '子代理账号',
    accountID: 'acc-bee',
    active: true,
    status
  },
  {
    provider: 'agy',
    providerName: 'Antigravity',
    role: 'lead',
    profile: null,
    state: 'used',
    windows: [win('5h', 300, 40)],
    amount: null,
    readAt: null,
    account: '主代理账号',
    accountID: 'acc-lead',
    active: false,
    status
  }
];
const grouped = groupByProvider(mixedRoleBudgets);
if (grouped.length !== 2) {
  throw new Error(`期望 lead 与 bees agy 分成 2 组，实际为 ${grouped.length} 组`);
}
if (grouped[0].key !== 'lead:agy' || grouped[1].key !== 'bees:agy') {
  throw new Error(`期望分组顺序为 ['lead:agy', 'bees:agy']，实际为 [${grouped.map((g) => g.key).join(', ')}]`);
}

// 额度条读数：按周期从短到长、全模型窗口优先，附加用量与认不出周期的百分比窗口不进额度条，文字窗口排最后。
const readouts = stripReadouts({
  ...mixedRoleBudgets[1],
  windows: [
    win('额度', 0, 0, { valueText: '剩余 5' }),
    win('周', 10080, 70, {}, 'Weekly · Opus'),
    win('周', 10080, 30, {}, 'Weekly'),
    win('5h', 300, 10),
    win('MCP tools', 300, 90, { auxiliary: true }),
    win('其它', 0, 50)
  ]
});
const summary = readouts.map((r) => `${r.label}=${r.text ?? r.usedPercent}`).join(' ');
if (summary !== '5h=10 周=30 额度=剩余 5') {
  throw new Error(`额度条读数不对：${summary}`);
}
