// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { PairingScreen } from '../app/PairingScreen';
import { ConfirmDialog } from '../components/ConfirmDialog';
import { ThreadMentionChips } from '../components/composer/ThreadMentionChips';
import { AttentionSettingsRowView } from '../components/settings/AttentionSettingsRowView';
import { RemoteProvider } from '../context/RemoteContext';
import { getLang, setLang } from './index';
import { LanguageProvider } from './LanguageProvider';

function renderEn(node: React.ReactElement): string {
  return renderToStaticMarkup(
    React.createElement(LanguageProvider, { lang: 'en' }, node)
  );
}

// 1. settings/AttentionSettingsRowView
const attentionHtml = renderEn(
  React.createElement(AttentionSettingsRowView, {
    unresolvedCount: 12,
    onOpen: () => {}
  })
);
assert.ok(attentionHtml.includes('Attention'), '英文 AttentionSettingsRowView 应显示 Attention');
assert.ok(attentionHtml.includes('Attention items'), '英文 AttentionSettingsRowView 应显示 Attention items');
assert.ok(attentionHtml.includes('Open'), '英文 AttentionSettingsRowView 应显示 Open');
assert.ok(!/[\u4e00-\u9fff]/.test(attentionHtml), '英文 AttentionSettingsRowView 不应包含中文');

// 2. ConfirmDialog
const confirmHtml = renderEn(
  React.createElement(ConfirmDialog, {
    isOpen: true,
    title: 'Delete item',
    message: 'Continue?',
    withFeedbackInput: true,
    onConfirm: () => {},
    onCancel: () => {}
  })
);
assert.ok(confirmHtml.includes('Confirm'), '英文 ConfirmDialog 应显示默认确认文案 Confirm');
assert.ok(confirmHtml.includes('Cancel'), '英文 ConfirmDialog 应显示默认取消文案 Cancel');
assert.ok(confirmHtml.includes('Revision feedback:'), '英文 ConfirmDialog 应显示反馈标签');
assert.ok(!/[\u4e00-\u9fff]/.test(confirmHtml), '英文 ConfirmDialog 不应包含中文');

// 3. composer/ThreadMentionChips
const mentionsHtml = renderEn(
  React.createElement(ThreadMentionChips, {
    mentions: [{ threadID: 't-1', title: '' }],
    onRemove: () => {}
  })
);
assert.ok(mentionsHtml.includes('Untitled Chat'), '英文 ThreadMentionChips 应显示 Untitled Chat');
assert.ok(
  mentionsHtml.includes('Remove mention Untitled Chat'),
  '英文 ThreadMentionChips 应显示 Remove mention Untitled Chat'
);
assert.ok(!/[\u4e00-\u9fff]/.test(mentionsHtml), '英文 ThreadMentionChips 不应包含中文');

// 4. PairingScreen
// RemoteProvider 在挂载前从模块级语言读取初始凭据提示（Node 测试桩只有 window 无 localStorage），需同步设置模块语言。
const previousLang = getLang();
let pairingHtml = '';
try {
  setLang('en');
  pairingHtml = renderToStaticMarkup(
    React.createElement(
      RemoteProvider,
      null,
      React.createElement(LanguageProvider, { lang: 'en' }, React.createElement(PairingScreen))
    )
  );
} finally {
  setLang(previousLang);
}
assert.ok(pairingHtml.includes('Connect your Mac'), '英文 PairingScreen 应显示 Connect your Mac');
assert.ok(pairingHtml.includes('Pairing code or link'), '英文 PairingScreen 应显示 Pairing code or link');
assert.ok(pairingHtml.includes('Remember this device'), '英文 PairingScreen 应显示 Remember this device');
assert.ok(!/[\u4e00-\u9fff]/.test(pairingHtml), '英文 PairingScreen 不应包含中文');
