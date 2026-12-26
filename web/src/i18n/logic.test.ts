// 逻辑层（context / hooks / services / utils）非 React 函数 i18n 文案切换测试。
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import { getLang, setLang } from './index';
import { formatHitCount } from '../context/remoteMessageSearchApi';
import { parsePairingInput } from '../services/storage';
import { formatRelativeTime } from '../utils/date';
import { formatChangeStatsFileCount } from '../utils/diffStats';
import { describePushRow } from '../utils/pushRow';
import { stewardLabel } from '../utils/stewardIdentity';
import { attentionKindLabel, taskStatusLabel } from '../utils/taskStatus';
import { formatUnreadCount } from '../utils/unreadCount';

const previousLang = getLang();

try {
  const twoMinutesAgo = new Date(Date.now() - 2 * 60_000).toISOString();

  // 1. 英文模式断言
  setLang('en');
  assert.equal(getLang(), 'en');
  assert.equal(formatRelativeTime(twoMinutesAgo), '2 mins ago');
  assert.equal(parsePairingInput('').error, 'Enter a pairing code or full pairing link');
  assert.equal(formatUnreadCount(1), '1 new message');
  assert.equal(formatUnreadCount(3), '3 new messages');
  assert.equal(formatChangeStatsFileCount(1), '1 file');
  assert.equal(formatChangeStatsFileCount(2), '2 files');
  assert.equal(taskStatusLabel('needs_approval'), 'Needs Approval');
  assert.equal(attentionKindLabel('bee_failed'), 'Bee failed');
  assert.equal(formatHitCount(1), '1 hit');
  assert.equal(formatHitCount(30), '30+ hits');
  assert.equal(stewardLabel(''), 'Steward');
  assert.equal(
    describePushRow({
      supported: false,
      secure: false,
      ios: false,
      standalone: false,
      subscribed: false,
      permission: 'default'
    }).desc,
    'Notifications require an HTTPS entry'
  );

  // 2. 切回中文模式断言原中文
  setLang('zh-Hans');
  assert.equal(getLang(), 'zh-Hans');
  assert.equal(formatRelativeTime(twoMinutesAgo), '2 分钟前');
  assert.equal(parsePairingInput('').error, '请输入配对码或完整配对链接');
  assert.equal(formatUnreadCount(1), '1 条新消息');
  assert.equal(formatUnreadCount(3), '3 条新消息');
  assert.equal(formatChangeStatsFileCount(1), '1 个文件');
  assert.equal(formatChangeStatsFileCount(2), '2 个文件');
  assert.equal(taskStatusLabel('needs_approval'), '待审批');
  assert.equal(attentionKindLabel('bee_failed'), '子代理失败');
  assert.equal(formatHitCount(1), '1 条');
  assert.equal(formatHitCount(30), '30+ 条');
  assert.equal(stewardLabel(''), '总管');
  assert.equal(
    describePushRow({
      supported: false,
      secure: false,
      ios: false,
      standalone: false,
      subscribed: false,
      permission: 'default'
    }).desc,
    '通知需要 HTTPS 入口'
  );
} finally {
  setLang(previousLang === 'en' ? 'zh-Hans' : previousLang);
}
