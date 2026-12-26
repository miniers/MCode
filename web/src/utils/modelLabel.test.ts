import type { RemoteProvider } from '../types/generated';
import { modelShortDisplayName, providerDisplayName } from './modelLabel';

function assertEqual(actual: string, expected: string, what: string): void {
  if (actual !== expected) {
    throw new Error(`期望${what}为 ${JSON.stringify(expected)}，实际为 ${JSON.stringify(actual)}`);
  }
}

const providers = [
  {
    id: 'custom-432db46a',
    name: '我的网关',
    models: [{ id: 'claude-opus-5-5', name: 'Claude Opus 5.5', shortName: 'Opus 5.5' }]
  }
] as unknown as RemoteProvider[];

assertEqual(providerDisplayName(providers, 'custom-432db46a'), '我的网关', '命中自定义 provider 显示名');
assertEqual(providerDisplayName(providers, 'unknown-provider'), 'unknown-provider', '未命中时返回原 id');
assertEqual(providerDisplayName(providers, ''), '', '空字符串 id 返回空串');
assertEqual(providerDisplayName(providers, null), '', 'null id 返回空串');
assertEqual(providerDisplayName(providers, undefined), '', 'undefined id 返回空串');

assertEqual(modelShortDisplayName(providers, 'custom-432db46a', 'claude-opus-5-5'), 'Opus 5.5', '使用宿主下发的短名');
assertEqual(modelShortDisplayName(providers, 'custom-432db46a', 'gone-model'), 'gone-model', '目录里没有时返回模型 ID');
