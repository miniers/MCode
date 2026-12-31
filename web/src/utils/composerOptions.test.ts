import type { RemoteComposerOptions } from '../types/contract';
import { changedComposerOptions, runningThreadUpdateChanges } from './composerOptions';

const cases: Array<{
  name: string;
  previous: RemoteComposerOptions;
  next: RemoteComposerOptions;
  expected: { model?: string; effort?: string } | null;
}> = [
  { name: '只改模型', previous: { model: 'a', effort: 'low' }, next: { model: 'b', effort: 'low' }, expected: { model: 'b', effort: 'low' } },
  { name: '只改强度', previous: { model: 'a', effort: 'low' }, next: { model: 'a', effort: 'high' }, expected: { effort: 'high' } },
  { name: '同时改模型和强度', previous: { model: 'a', effort: 'low' }, next: { model: 'b', effort: 'high' }, expected: { model: 'b', effort: 'high' } },
  { name: '换模型且强度为空时发默认档', previous: { model: 'a', effort: 'low' }, next: { model: 'b' }, expected: { model: 'b', effort: '' } },
  { name: '清除强度', previous: { model: 'a', effort: 'low' }, next: { model: 'a' }, expected: { effort: '' } },
  { name: '没有变化', previous: { model: 'a', effort: 'low' }, next: { model: 'a', effort: 'low' }, expected: null }
];

for (const { name, previous, next, expected } of cases) {
  const actual = runningThreadUpdateChanges(previous, next);
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(`${name}：期望 ${JSON.stringify(expected)}，实际 ${JSON.stringify(actual)}`);
  }
}

const base: RemoteComposerOptions = { provider: 'agy', model: 'gemini-4-neon', effort: 'high' };
const claude = { provider: 'claude', model: 'auto/claude-opus-5-6' };
const bees: RemoteComposerOptions = { swarmBeesProvider: 'claude', swarmBeesModel: 'm', swarmBeesEffort: 'low' };

const changedCases: Array<{
  name: string;
  options: RemoteComposerOptions;
  base: RemoteComposerOptions;
  expected: RemoteComposerOptions;
}> = [
  {
    name: '切换模型时总是带上档位',
    options: { ...claude, effort: 'high' },
    base,
    expected: { ...claude, effort: 'high', fastMode: false }
  },
  { name: '换模型且档位为空', options: claude, base, expected: { ...claude, effort: '', fastMode: false } },
  {
    name: '退出组合',
    options: base,
    base: { ...base, swarmPairID: 'p' },
    expected: { provider: 'agy', model: 'gemini-4-neon', effort: 'high', fastMode: false }
  },
  { name: '模型不变时清除档位', options: { ...base, effort: undefined }, base, expected: { effort: '' } },
  {
    name: '子代理改回跟随主代理',
    options: base,
    base: { ...base, ...bees },
    expected: { swarmBeesProvider: '', swarmBeesModel: '', swarmBeesEffort: '' }
  },
  {
    name: '选新组合时不发子代理字段',
    options: { ...base, ...bees, swarmPairID: 'p' },
    base,
    expected: { swarmPairID: 'p' }
  },
  { name: '没有变化', options: base, base, expected: {} }
];

for (const { name, options, base: baseline, expected } of changedCases) {
  const actual = changedComposerOptions(options, baseline);
  if (JSON.stringify(actual) !== JSON.stringify(expected)) {
    throw new Error(`${name}：期望 ${JSON.stringify(expected)}，实际 ${JSON.stringify(actual)}`);
  }
}
