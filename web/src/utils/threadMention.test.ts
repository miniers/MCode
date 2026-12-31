import type { RemoteThreadSummary } from '../types/generated';
import {
  linkDraftThreadMentions,
  recentThreadMentionItems,
  remoteMentionThreadToCandidate
} from './threadMention';

function assertEqual<T>(actual: T, expected: T, label: string): void {
  if (actual !== expected) {
    throw new Error(`${label}: expected ${String(expected)}, got ${String(actual)}`);
  }
}

function assertTrue(condition: boolean, message: string): void {
  if (!condition) {
    throw new Error(message);
  }
}

const now = Date.parse('2026-12-31T12:00:00Z');

// 跨项目候选展示项目名与相对时间，同项目仅展示相对时间
const crossCandidate = remoteMentionThreadToCandidate(
  {
    id: 't-cross',
    projectID: 'p-other',
    projectName: 'magpie',
    title: '登录排查',
    updatedAt: '2026-12-31T11:55:00Z',
    isCurrentProject: false
  },
  now
);
assertEqual(crossCandidate.threadID, 't-cross', 'crossCandidate.threadID');
assertEqual(crossCandidate.insert, '@登录排查', 'crossCandidate.insert');
assertTrue(crossCandidate.detail.startsWith('magpie · '), `跨项目 detail 应带项目名，实际: ${crossCandidate.detail}`);

const localCandidate = remoteMentionThreadToCandidate(
  {
    id: 't-local',
    projectID: 'p-cur',
    projectName: 'mcode',
    title: '本地会话',
    updatedAt: '2026-12-31T11:55:00Z',
    isCurrentProject: true
  },
  now
);
assertTrue(!localCandidate.detail.includes('mcode'), `同项目 detail 不应重复项目名，实际: ${localCandidate.detail}`);

// 本地回退过滤临时空白、子代理、归档与总管会话
const makeThread = (overrides: Partial<RemoteThreadSummary>): RemoteThreadSummary => ({
  id: 't-1',
  projectID: 'p1',
  title: '正常会话',
  provider: 'claude',
  model: null,
  effort: null,
  isRunning: false,
  isArchived: false,
  isPinned: false,
  isDormant: false,
  hasUnread: false,
  attention: 'none',
  lastActivityText: null,
  section: 'recent',
  orderKey: '0',
  updatedAt: '2026-12-31T11:50:00Z',
  lastStatus: null,
  hasPendingRequest: false,
  taskID: null,
  goalID: null,
  runtimeMode: 'auto',
  interactionMode: 'build',
  fastMode: false,
  worktreeRequested: false,
  swarmEnabled: false,
  swarmPairID: null,
  swarmBeesProvider: null,
  swarmBeesModel: null,
  swarmBeesEffort: null,
  ...overrides
});

const localItems = recentThreadMentionItems(
  [
    makeThread({ id: 'cur', title: '当前' }),
    makeThread({ id: 'ok', title: '有效会话' }),
    makeThread({ id: 'prov', title: '临时', isProvisional: true }),
    makeThread({ id: 'helper', title: '子代理', isHelper: true }),
    makeThread({ id: 'child', title: '带父', parentThreadID: 'cur' }),
    makeThread({ id: 'arch', title: '归档', isArchived: true })
  ],
  'p1',
  'cur',
  '',
  now,
  10
);
assertEqual(localItems.map((i) => i.threadID).join(','), 'ok', 'localItems filter');

// 同名不同 ID 胶囊转链接全部保留
const linked = linkDraftThreadMentions('参考', [
  { threadID: 't-1', title: '同名会话' },
  { threadID: 't-2', title: '同名会话' }
]);
assertEqual(linked, '参考 [@同名会话](mcode://thread/t-1) [@同名会话](mcode://thread/t-2)', 'linkDraftThreadMentions');
