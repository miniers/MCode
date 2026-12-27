// 同 DiffViewer.test.tsx：替换 React.useContext 后渲染成字符串，直接断言。
// 覆盖收起态只留胶囊、展开态每条的操作，以及同组与系统条目的差别。
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import type { RemoteFollowUp } from '../../types/contract';
import { QueuedFollowUpSection } from './QueuedFollowUpSection';

function assert(condition: boolean, message: string): void {
  if (!condition) throw new Error(message);
}

const item = (id: string, extra: Partial<RemoteFollowUp> = {}) =>
  ({ id, text: `内容 ${id}`, attachments: [], ...extra }) as RemoteFollowUp;

const remote = {
  capabilities: {
    features: ['threads.queue'],
    methods: ['threads.queue.list', 'threads.queue.edit', 'threads.queue.move']
  },
  connectionState: 'connected'
};

function render(followUps: RemoteFollowUp[], expanded: boolean): string {
  return renderToStaticMarkup(
    <QueuedFollowUpSection
      threadID="t-1"
      followUps={followUps}
      isRunning
      provider="claude"
      composerDraft={{ text: '', attachmentIDs: [] }}
      expanded={expanded}
      onExpandedChange={() => {}}
    />
  );
}

const originalUseContext = React.useContext;
// 只补上缺省为 null 的宿主上下文，语言等有缺省值的上下文照常读取。
Object.assign(React, { useContext: (context: React.Context<unknown>) => originalUseContext(context) ?? remote });
try {
  assert(render([], false) === '', '队列为空时不渲染');

  const collapsed = render([item('a'), item('b')], false);
  assert(collapsed.includes('跟进队列 · 2'), '收起时显示条数');
  assert(!collapsed.includes('内容 a'), '收起时不显示内容');

  const single = render([item('a'), item('b')], true);
  for (const text of ['内容 a', '内容 b', '立即发送', '插入', '>编辑<', '>撤回<', '上移', '下移']) {
    assert(single.includes(text), `展开后应包含 ${text}`);
  }
  assert(!single.includes('编辑组'), '单条不使用「组」的说法');

  const grouped = render([item('a', { bundleID: 'g' }), item('b', { bundleID: 'g' })], true);
  assert(grouped.split('编辑组').length === 2 && grouped.split('撤回组').length === 2, '同组只有一套编辑与撤回');
  assert(!grouped.includes('>撤回<'), '同组不提供单条撤回');

  const system = render([item('a', { system: true })], true);
  assert(system.includes('系统消息') && system.includes('立即发送'), '系统条目可立即发送');
  assert(!system.includes('撤回') && !system.includes('编辑'), '系统条目不能编辑与撤回');
} finally {
  Object.assign(React, { useContext: originalUseContext });
}
