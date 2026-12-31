const assert = {
  equal: (a: unknown, b: unknown) => {
    if (a !== b) throw new Error(`${a} !== ${b}`);
  },
  deepEqual: (a: unknown, b: unknown) => {
    if (JSON.stringify(a) !== JSON.stringify(b)) {
      throw new Error(`结果不匹配: ${JSON.stringify(a)} !== ${JSON.stringify(b)}`);
    }
  }
};
import {
  fuzzyMatchText,
  groupProjectsForPicker,
  matchProjectQuery,
  orderProjectsByHostAndRecent,
  orderProjectsByRecent,
  pushRecentProject,
  shortProjectPath,
  togglePinnedProject
} from './projectOrder';

assert.deepEqual(pushRecentProject(['a', 'b', 'a', 'b'], 'a'), ['a', 'b']);
assert.deepEqual(pushRecentProject(['a', 'b', 'c'], 'd', 2), ['d', 'a']);
assert.equal(pushRecentProject(Array.from({ length: 20 }, (_, i) => String(i)), 'new').length, 20);

assert.deepEqual(togglePinnedProject(['a', 'b'], 'c'), ['c', 'a', 'b']);
assert.deepEqual(togglePinnedProject(['a', 'b'], 'a'), ['b']);

const projects = ['a', 'b', 'c', 'd'].map((id) => ({ id }));
assert.deepEqual(orderProjectsByRecent(projects, ['missing', 'c', 'a']).map((project) => project.id), ['c', 'a', 'b', 'd']);
assert.deepEqual(projects.map((project) => project.id), ['a', 'b', 'c', 'd']);

// 新宿主带活跃信号时保持宿主序；旧宿主无活跃信号时回退本地 recent 序
const hostOrdered = [
  { id: 'host-top', lastActivityAt: '2026-12-31T10:00:00Z' },
  { id: 'local-recent' }
];
assert.deepEqual(
  orderProjectsByHostAndRecent(hostOrdered, ['local-recent']).map((p) => p.id),
  ['host-top', 'local-recent']
);
assert.deepEqual(
  orderProjectsByHostAndRecent([{ id: 'a' }, { id: 'b' }], ['b']).map((p) => p.id),
  ['b', 'a']
);

// 短路径提取兼容 POSIX 与 Windows 分隔符
assert.equal(shortProjectPath('/Users/liukai/code/github/mcode/'), 'github/mcode');
assert.equal(shortProjectPath('C:\\work\\payment-gateway\\'), 'work/payment-gateway');
assert.equal(shortProjectPath('/solo'), 'solo');

// 模糊匹配：子串、缩写、驼峰、路径分段
assert.equal(fuzzyMatchText('mcode', 'mc').matched, true);
assert.equal(fuzzyMatchText('payment-gateway', 'pg').matched, true);
assert.deepEqual(fuzzyMatchText('payment-gateway', 'pg').indices, [0, 8]);
assert.equal(fuzzyMatchText('myApp', 'ma').matched, true);
assert.equal(fuzzyMatchText('mcode', 'xyz').matched, false);

const ghApi = matchProjectQuery({ name: 'api', path: '/Users/u/code/github/api' }, 'gh/api');
const workApi = matchProjectQuery({ name: 'api', path: '/Users/u/code/work/api' }, 'gh/api');
assert.equal(ghApi.matched, true);
assert.equal(workApi.matched, false);

// 分组逻辑：未置顶 <= 5 不拆 recent；> 5 时拆出 pinned / recent / others(字母序)
const small = ['a', 'b', 'c', 'd'].map((id) => ({ id, name: id, lastActivityAt: '2026-12-31T10:00:00Z' }));
const smallGrouped = groupProjectsForPicker(small, ['b'], []);
assert.deepEqual(smallGrouped.pinned.map((p) => p.id), ['b']);
assert.deepEqual(smallGrouped.recent.map((p) => p.id), []);
assert.deepEqual(smallGrouped.others.map((p) => p.id), ['a', 'c', 'd']);

const large = [
  { id: 'p1', name: 'zeta', attentionCount: 1 },
  { id: 'p2', name: 'yankee', runningCount: 1 },
  { id: 'p3', name: 'xray', lastActivityAt: '2026-12-31T09:00:00Z' },
  { id: 'p4', name: 'whiskey', lastActivityAt: '2026-12-31T08:00:00Z' },
  { id: 'p5', name: 'victor', lastActivityAt: '2026-12-31T07:00:00Z' },
  { id: 'p6', name: 'alpha' },
  { id: 'p7', name: 'beta' },
  { id: 'p8', name: 'charlie' }
];
const largeGrouped = groupProjectsForPicker(large, ['p8'], [], 3);
assert.deepEqual(largeGrouped.pinned.map((p) => p.id), ['p8']);
assert.deepEqual(largeGrouped.recent.map((p) => p.id), ['p1', 'p2', 'p3']);
assert.deepEqual(largeGrouped.others.map((p) => p.id), ['p6', 'p7', 'p5', 'p4']);
