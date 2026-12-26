// 主组件（ThreadList、ThreadComposer、ThreadView）i18n 渲染与复数校验测试。
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../context/RemoteContext';
import type { RemoteThreadSummary } from '../types/contract';
import { ThreadComposer } from '../components/ThreadComposer';
import { ThreadList } from '../components/ThreadList';
import { ThreadView } from '../components/ThreadView';
import { LanguageProvider } from './LanguageProvider';
import { composerMessages } from './messages/composer';
import { threadListMessages } from './messages/threadList';
import { threadViewMessages } from './messages/threadView';

// 1. 英文渲染 ThreadList
const enThreadListHtml = renderToStaticMarkup(
  React.createElement(
    RemoteProvider,
    null,
    React.createElement(
      LanguageProvider,
      { lang: 'en' },
      React.createElement(ThreadList, {
        projectID: null,
        onSelectThread: () => {},
        onCreateDraft: () => {}
      })
    )
  )
);
assert.ok(enThreadListHtml.includes('No chats yet'), '英文 ThreadList 空态应显示 No chats yet');
assert.ok(
  enThreadListHtml.includes('Start a chat on Mac and it will appear here in real time.'),
  '英文 ThreadList 空态引导应显示英文'
);
assert.ok(!enThreadListHtml.includes('还没有会话'), '英文 ThreadList 不应包含 还没有会话');
assert.ok(!enThreadListHtml.includes('会话筛选'), '英文 ThreadList 不应包含 会话筛选');

// 2. 英文渲染 ThreadComposer
const enComposerHtml = renderToStaticMarkup(
  React.createElement(
    RemoteProvider,
    null,
    React.createElement(
      LanguageProvider,
      { lang: 'en' },
      React.createElement(ThreadComposer, {
        draft: '',
        isSending: false,
        sendError: null,
        sendBlockedReason: null,
        isPolling: false,
        sendDisabled: false,
        attachments: [],
        isUploadingAttachment: false,
        submitLabel: 'Send',
        onComposerOptionsChange: () => {},
        onDraftChange: () => {},
        onAddAttachments: () => {},
        onRemoveAttachment: () => {},
        onSend: () => {}
      })
    )
  )
);
assert.ok(enComposerHtml.includes('Continue typing…'), '英文 ThreadComposer 应显示 Continue typing…');
assert.ok(enComposerHtml.includes('Default mode'), '英文 ThreadComposer 应显示 Default mode');
assert.ok(enComposerHtml.includes('Approval: Default'), '英文 ThreadComposer 应显示 Approval: Default');
assert.ok(!enComposerHtml.includes('继续输入消息…'), '英文 ThreadComposer 不应包含 继续输入消息…');
assert.ok(!enComposerHtml.includes('默认模式'), '英文 ThreadComposer 不应包含 默认模式');
assert.ok(!enComposerHtml.includes('权限: 默认'), '英文 ThreadComposer 不应包含 权限: 默认');

// 3. 英文渲染 ThreadView
const sampleThread: RemoteThreadSummary = {
  id: 'thread-1',
  projectID: 'proj-1',
  title: 'Test chat',
  provider: 'magpie',
  model: 'magpie-default',
  effort: null,
  isRunning: false,
  isArchived: false,
  isPinned: false,
  isDormant: false,
  hasUnread: false,
  attention: '',
  lastActivityText: null,
  section: '',
  orderKey: '',
  updatedAt: '2026-12-03T00:00:00Z',
  lastStatus: null,
  hasPendingRequest: false,
  taskID: null,
  goalID: null,
  runtimeMode: 'supervised',
  interactionMode: 'build',
  fastMode: false,
  worktreeRequested: false,
  swarmEnabled: false,
  swarmPairID: null,
  swarmBeesProvider: null,
  swarmBeesModel: null,
  swarmBeesEffort: null
};
const enThreadViewHtml = renderToStaticMarkup(
  React.createElement(
    RemoteProvider,
    null,
    React.createElement(
      LanguageProvider,
      { lang: 'en' },
      React.createElement(ThreadView, {
        thread: sampleThread
      })
    )
  )
);
assert.ok(
  enThreadViewHtml.includes('Loading chat history...'),
  '英文 ThreadView 应显示 Loading chat history...'
);
assert.ok(!enThreadViewHtml.includes('正在加载会话历史'), '英文 ThreadView 不应包含 正在加载会话历史');

// 4. 英文复数函数校验（n = 1 与 n = 2）
assert.equal(threadListMessages.en.openDecisionsAria(1), '1 open decision');
assert.equal(threadListMessages.en.openDecisionsAria(2), '2 open decisions');
assert.equal(composerMessages.en.tierOverrideCount(1), '1 tier override');
assert.equal(composerMessages.en.tierOverrideCount(2), '2 tier overrides');
assert.equal(
  threadViewMessages.en.attachmentLimitError(1),
  'You can add up to 1 attachment per message'
);
assert.equal(
  threadViewMessages.en.attachmentLimitError(2),
  'You can add up to 2 attachments per message'
);
