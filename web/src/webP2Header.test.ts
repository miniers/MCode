// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:fs / node:assert
import assert from 'node:assert/strict';
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:fs
import { readFileSync } from 'node:fs';
import { headerMessages } from './i18n/messages/header';

function readText(relativePath: string): string {
  return readFileSync(new URL(relativePath, import.meta.url), 'utf8');
}

// Header.tsx：顶栏一级「待处理」直达按钮（连接就绪挂载 useAttentionInbox、计数角标 99+）
const headerTsx = readText('./components/Header.tsx');
assert.ok(
  headerTsx.includes('aria-label={t.attentionItems}') && headerMessages['zh-Hans'].attentionItems === '待处理事项',
  'Header 顶栏应包含 attentionItems 一级按钮'
);
assert.ok(headerTsx.includes('setAttentionOpen(true)'), 'Header 顶栏「待处理」按钮应直接打开 AttentionSheet');
assert.ok(headerTsx.includes('useAttentionInbox(projectID)'), 'Header 应在连接就绪监测组件里挂载 useAttentionInbox');
assert.ok(headerTsx.includes("connectionState === 'connected' && isAttentionSupported"), 'Header 应在连接就绪时挂载待处理计数同步');
assert.ok(headerTsx.includes("attentionCount > 99 ? '99+' : attentionCount"), 'Header 顶栏待处理角标超过 99 应显示 99+');
assert.ok(headerTsx.includes('<AttentionSettingsRow unresolvedCount={attentionCount}'), '设置 → 总管页应复用顶栏已拉取的待处理计数');
const indexCss = readText('./index.css');
assert.ok(indexCss.includes('--surface-subtle:'), 'index.css 应定义 --surface-subtle 语义变量');
assert.ok(indexCss.includes('@media (max-width: 640px)') && indexCss.includes('minmax(0, 1fr) auto auto'), 'index.css 顶栏窄屏应使用 minmax(0, 1fr) auto auto 防止挤压');
