// thread 与 timeline i18n 迁移测试。
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { ForwardedContextSection } from '../components/thread/ForwardedContextSection';
import { SwarmDesignBanner } from '../components/thread/SwarmDesignBanner';
import { BackgroundTasksRow } from '../components/timeline/BackgroundTasksRow';
import { PlanDecisionMessage } from '../components/timeline/PlanDecisionMessage';
import { TurnFilesCard, type TurnEditedFile } from '../components/timeline/TurnFilesCard';
import { TurnFinishedBar } from '../components/timeline/TurnFinishedBar';
import { LanguageProvider } from './LanguageProvider';
import { threadMessages } from './messages/thread';
import { timelineMessages } from './messages/timeline';

// 1. 英文渲染 SwarmDesignBanner
const enDesignHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(SwarmDesignBanner, {
      bees: [
        {
          threadID: 'bee-1',
          index: 0,
          name: 'Luna',
          task: 'Design settings page',
          kind: 'native',
          origin: 'delegated',
          status: 'completed',
          toolCalls: 2,
          tokens: 500,
          startedAt: '2026-01-01T00:00:00Z',
          canOpen: true,
          canStop: false,
          awaitingFinalize: true,
          designFiles: ['docs/design/settings.html']
        }
      ],
      onOpenDesign: () => {}
    })
  )
);
assert.ok(enDesignHtml.includes('Mockups awaiting your confirmation'), '英文设计横幅应显示 Mockups awaiting your confirmation');
assert.ok(enDesignHtml.includes('View'), '英文设计横幅应显示 View');
assert.ok(!enDesignHtml.includes('设计稿待你确认'), '英文设计横幅不应包含 设计稿待你确认');
assert.ok(!enDesignHtml.includes('看稿'), '英文设计横幅不应包含 看稿');

// 2. 英文渲染 ForwardedContextSection
const enForwardedHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(ForwardedContextSection, {
      threadID: 'th-en-1',
      forwardedContext: {
        sourceTitle: 'Origin Chat',
        content: 'User:\nEarlier question\n\nAssistant:\nEarlier answer\n\nUser:\nLatest question\n\nAssistant:\nLatest answer',
        truncated: false
      },
      forkedFromThreadID: 'th-origin',
      forkedFromTitle: 'Origin Chat',
      isContinuation: true,
      showHistory: true
    })
  )
);
assert.ok(enForwardedHtml.includes('2 earlier messages'), '英文转发上下文应显示 2 earlier messages');
assert.ok(enForwardedHtml.includes('Continued from &quot;Origin Chat&quot;'), '英文转发上下文应显示 Continued from "Origin Chat"');
assert.ok(!enForwardedHtml.includes('更早'), '英文转发上下文不应包含 更早');
assert.ok(!enForwardedHtml.includes('继续自'), '英文转发上下文不应包含 继续自');

// 3. 英文渲染 TurnFilesCard、TurnFinishedBar、BackgroundTasksRow、PlanDecisionMessage
const sampleFile: TurnEditedFile = {
  path: 'src/app.ts',
  name: 'app.ts',
  dir: 'src',
  additions: 5,
  deletions: 2,
  diff: null
};
const enFilesHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(TurnFilesCard, { files: [sampleFile] })
  )
);
assert.ok(enFilesHtml.includes('1 file changed this turn'), '英文文件卡片单数应显示 1 file changed this turn');
assert.ok(!enFilesHtml.includes('本回合改动'), '英文文件卡片不应包含 本回合改动');

const enFinishedHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(TurnFinishedBar, {
      stats: { durationMs: 12_500, toolCount: 4, failedCount: 0, endedAt: '2026-11-29T13:00:00Z' }
    })
  )
);
assert.ok(enFinishedHtml.includes('Duration 13s'), '英文完成条应显示 Duration 13s');
assert.ok(enFinishedHtml.includes('4 tool calls'), '英文完成条应显示 4 tool calls');
assert.ok(enFinishedHtml.includes('Ended '), '英文完成条应显示 Ended');
assert.ok(!enFinishedHtml.includes('耗时'), '英文完成条不应包含 耗时');
assert.ok(!enFinishedHtml.includes('工具调用'), '英文完成条不应包含 工具调用');

const enBackgroundHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(BackgroundTasksRow, {
      commands: [{ id: 'cmd-1', snippet: 'npm run dev', status: 'background' }],
      bees: [],
      waiting: true
    })
  )
);
assert.ok(enBackgroundHtml.includes('Waiting for 1 background task'), '英文后台等待行应显示 Waiting for 1 background task');
assert.ok(!enBackgroundHtml.includes('等待 1 个后台任务'), '英文后台等待行不应包含中文');

const enPlanHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(PlanDecisionMessage, {
      text: JSON.stringify({ requestID: 'req-1', approved: true, plan: '# Plan', feedback: '' })
    })
  )
);
assert.ok(enPlanHtml.includes('Plan · Approved'), '英文计划决策应显示 Plan · Approved');
assert.ok(!enPlanHtml.includes('已批准'), '英文计划决策不应包含 已批准');

// 4. 英文复数函数在 1 和 2 时的输出断言
assert.equal(threadMessages.en.earlierMessages(1), '1 earlier message');
assert.equal(threadMessages.en.earlierMessages(2), '2 earlier messages');
assert.equal(timelineMessages.en.turnFilesChanged(1), '1 file changed this turn');
assert.equal(timelineMessages.en.turnFilesChanged(2), '2 files changed this turn');
assert.equal(timelineMessages.en.backgroundTaskCount(1), '1 task');
assert.equal(timelineMessages.en.backgroundTaskCount(2), '2 tasks');
