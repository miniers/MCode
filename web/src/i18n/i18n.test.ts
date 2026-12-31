// i18n 基础与三文件迁移测试。
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:assert
import assert from 'node:assert/strict';
// @ts-expect-error web/ 未安装 @types/node，测试运行时由 node 提供 node:fs
import { readdirSync } from 'node:fs';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import { RemoteProvider } from '../context/RemoteContext';
import {
  REMOTE_SETTINGS_CHANGED_METHOD,
  REMOTE_SETTINGS_GET_METHOD,
  type RemoteSettingsApi,
  type RemoteSettingsSnapshot
} from '../context/remoteSettingsApi';
import type { ConnectionState } from '../types/contract';
import { Header } from '../components/Header';
import { SettingsForm } from '../components/SettingsForm';
import { getSettingsItems, matchSettingsItems } from '../components/settings/settingsIndex';
import { getLang, msg, resolveLang, setLang } from './index';
import { LanguageContext, LanguageProvider, useMessages } from './LanguageProvider';
import { automationMessages } from './messages/automation';
import { commonMessages } from './messages/common';
import { componentsMessages } from './messages/components';
import { composerMessages } from './messages/composer';
import { composerPartsMessages } from './messages/composerParts';
import { filesMessages } from './messages/files';
import { gitPanelsMessages } from './messages/gitPanels';
import { headerMessages } from './messages/header';
import { logicMessages } from './messages/logic';
import { logicContextMessages } from './messages/logicContext';
import { logicUtilsMessages } from './messages/logicUtils';
import { projectPickerMessages } from './messages/projectPicker';
import { settingsMessages } from './messages/settings';
import { settingsSectionsMessages } from './messages/settingsSections';
import { swarmMessages } from './messages/swarm';
import { threadMessages } from './messages/thread';
import { threadListMessages } from './messages/threadList';
import { threadViewMessages } from './messages/threadView';
import { timelineMessages } from './messages/timeline';

// 1. resolveLang 分支覆盖
assert.equal(resolveLang('', 'en-US'), 'en');
assert.equal(resolveLang(undefined, 'zh-TW'), 'zh-Hans');
assert.equal(resolveLang('en', 'zh-CN'), 'en');
assert.equal(resolveLang('zh-Hans', 'en'), 'zh-Hans');
assert.equal(resolveLang('fr', 'zh-CN'), 'zh-Hans');
assert.equal(resolveLang('', undefined), 'en');

// 2. getLang / setLang / msg
const previousLang = getLang();
try {
  setLang('en');
  assert.equal(getLang(), 'en');
  assert.equal(msg(commonMessages).cancel, 'Cancel');

  setLang('zh-Hans');
  assert.equal(getLang(), 'zh-Hans');
  assert.equal(msg(commonMessages).cancel, '取消');
} finally {
  setLang(previousLang);
}

// 3. 运行时遍历 messages 下所有模块，断言两种语言的键集合与值类型完全相同
const messageModules = {
  'automation.ts': automationMessages,
  'common.ts': commonMessages,
  'components.ts': componentsMessages,
  'composer.ts': composerMessages,
  'composerParts.ts': composerPartsMessages,
  'files.ts': filesMessages,
  'gitPanels.ts': gitPanelsMessages,
  'header.ts': headerMessages,
  'logic.ts': logicMessages,
  'logicContext.ts': logicContextMessages,
  'logicUtils.ts': logicUtilsMessages,
  'projectPicker.ts': projectPickerMessages,
  'settings.ts': settingsMessages,
  'settingsSections.ts': settingsSectionsMessages,
  'swarm.ts': swarmMessages,
  'thread.ts': threadMessages,
  'threadList.ts': threadListMessages,
  'threadView.ts': threadViewMessages,
  'timeline.ts': timelineMessages
} as const;

const messageFiles = readdirSync(new URL('./messages', import.meta.url))
  .filter((name: string) => name.endsWith('.ts'))
  .sort();

assert.deepEqual(
  messageFiles,
  Object.keys(messageModules).sort(),
  'messages/ 目录下的所有模块都应纳入键一致性校验'
);

for (const [file, mod] of Object.entries(messageModules)) {
  const zhKeys = Object.keys(mod['zh-Hans']).sort();
  const enKeys = Object.keys(mod.en).sort();
  assert.deepEqual(enKeys, zhKeys, `${file} 的 zh-Hans 与 en 键集合不一致`);

  const zhRecord = mod['zh-Hans'] as Record<string, unknown>;
  const enRecord = mod.en as Record<string, unknown>;
  for (const key of zhKeys) {
    assert.equal(
      typeof enRecord[key],
      typeof zhRecord[key],
      `${file}.${key} 的值类型在 zh-Hans 与 en 之间不一致`
    );
  }
}

// 4. 英文文案取值断言
assert.equal(settingsMessages.en.language, 'Language');

// 5. 英文渲染 Header
const enHeaderHtml = renderToStaticMarkup(
  React.createElement(
    RemoteProvider,
    null,
    React.createElement(
      LanguageProvider,
      { lang: 'en' },
      React.createElement(Header, {
        settingsOpen: false,
        onOpenSettings: () => {},
        onCloseSettings: () => {}
      })
    )
  )
);
assert.ok(enHeaderHtml.includes('All Projects'), '英文 Header 应显示 All Projects');
assert.ok(enHeaderHtml.includes('Settings'), '英文 Header 应显示 Settings');
assert.ok(!enHeaderHtml.includes('全部项目'), '英文 Header 不应包含 全部项目');
assert.ok(!enHeaderHtml.includes('role="tablist"'), 'Header 不应再有视图切换');

// 6. 英文渲染 SettingsForm（appearance 页语言设置项 & writableKeys 控制）
const baseSettingsApi: RemoteSettingsApi = {
  supportsSettings: true,
  snapshot: {
    values: { 'appearance.language': '' },
    writableKeys: ['appearance.language'],
    quickReplies: []
  },
  loading: false,
  loadError: null,
  savingKey: null,
  reload: () => {},
  setValue: async () => null
};

const enAppearanceHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(SettingsForm, {
      api: baseSettingsApi,
      page: 'appearance'
    })
  )
);
assert.ok(enAppearanceHtml.includes('Language'), '英文外观设置应显示 Language');
assert.ok(enAppearanceHtml.includes('System'), '英文外观设置应显示 System');
assert.ok(enAppearanceHtml.includes('简体中文'), '语言选项应保留 简体中文');
assert.ok(enAppearanceHtml.includes('English'), '语言选项应保留 English');

const oldHostAppearanceHtml = renderToStaticMarkup(
  React.createElement(
    LanguageProvider,
    { lang: 'en' },
    React.createElement(SettingsForm, {
      api: {
        ...baseSettingsApi,
        snapshot: { values: {}, writableKeys: [], quickReplies: [] }
      },
      page: 'appearance'
    })
  )
);
assert.equal(oldHostAppearanceHtml, '', '旧桌面端 writableKeys 无 appearance.language 时不应渲染语言设置');

// 7. settingsIndex 双语搜索
const enItems = getSettingsItems('en');
const zhItems = getSettingsItems('zh-Hans');
assert.ok(
  matchSettingsItems('语言', enItems, 'en').some((hit) => hit.item.id === 'row-appearance-language'),
  '英文界面下用中文 "语言" 应搜到 row-appearance-language'
);
assert.ok(
  matchSettingsItems('Language', zhItems, 'zh-Hans').some((hit) => hit.item.id === 'row-appearance-language'),
  '中文界面下用英文 "Language" 应搜到 row-appearance-language'
);

// 8. 连接就绪后读取 settings.get、断线重连重读、snapshot 为 null 时收到 settings.changed 触发重读
{
  const originalUseState = React.useState;
  const originalUseRef = React.useRef;
  const originalUseCallback = React.useCallback;
  const originalUseEffect = React.useEffect;
  const originalUseContext = React.useContext;
  const originalNavigatorDescriptor = Object.getOwnPropertyDescriptor(globalThis, 'navigator');
  const savedLang = getLang();

  let stateSlots: unknown[] = [];
  let refSlots: { current: unknown }[] = [];
  let callbackSlots: { fn: unknown; deps?: readonly unknown[] }[] = [];
  let effectSlots: { deps?: readonly unknown[]; cleanup?: () => void }[] = [];
  let stateIndex = 0;
  let refIndex = 0;
  let callbackIndex = 0;
  let effectIndex = 0;
  const pendingEffects: Array<() => void> = [];

  let connectionState: ConnectionState = 'connecting';
  let getCalls: string[] = [];
  let shouldRejectGet = false;
  let nextSnapshot: RemoteSettingsSnapshot = {
    values: { 'appearance.language': 'en' },
    writableKeys: ['appearance.language'],
    quickReplies: []
  };
  const notificationHandlers = new Map<string, Set<(params: unknown) => void>>();

  const depsChanged = (prev: readonly unknown[], next: readonly unknown[]) =>
    prev.length !== next.length || prev.some((value, idx) => !Object.is(value, next[idx]));

  Object.defineProperty(globalThis, 'navigator', {
    value: { language: 'zh-CN' },
    configurable: true,
    writable: true
  });

  const supportsMethod = (method: string) =>
    method === REMOTE_SETTINGS_GET_METHOD || method === REMOTE_SETTINGS_CHANGED_METHOD;

  const callRemote = async <T,>(method: string): Promise<T> => {
    getCalls.push(method);
    if (shouldRejectGet) {
      throw new Error('temporary failure');
    }
    return nextSnapshot as T;
  };

  const onRemoteNotification = (method: string, handler: (params: unknown) => void) => {
    let set = notificationHandlers.get(method);
    if (!set) {
      set = new Set();
      notificationHandlers.set(method, set);
    }
    set.add(handler);
    return () => {
      set?.delete(handler);
    };
  };

  Object.assign(React, {
    useState: <T,>(initial: T | (() => T)) => {
      const idx = stateIndex++;
      if (!(idx in stateSlots)) {
        stateSlots[idx] = typeof initial === 'function' ? (initial as () => T)() : initial;
      }
      const setState = (next: T | ((prev: T) => T)) => {
        const prev = stateSlots[idx] as T;
        stateSlots[idx] = typeof next === 'function' ? (next as (p: T) => T)(prev) : next;
      };
      return [stateSlots[idx] as T, setState];
    },
    useRef: <T,>(initial: T) => {
      const idx = refIndex++;
      if (!(idx in refSlots)) {
        refSlots[idx] = { current: initial };
      }
      return refSlots[idx] as { current: T };
    },
    useCallback: <T,>(fn: T, deps?: readonly unknown[]) => {
      const idx = callbackIndex++;
      const slot = callbackSlots[idx];
      if (slot && deps && slot.deps && !depsChanged(slot.deps, deps)) {
        return slot.fn as T;
      }
      callbackSlots[idx] = { fn, deps };
      return fn;
    },
    useEffect: (callback: () => void | (() => void), deps?: readonly unknown[]) => {
      const idx = effectIndex++;
      const slot = effectSlots[idx] ?? (effectSlots[idx] = {});
      if (deps && slot.deps && !depsChanged(slot.deps, deps)) return;
      pendingEffects.push(() => {
        slot.cleanup?.();
        const cleanup = callback();
        slot.cleanup = typeof cleanup === 'function' ? cleanup : undefined;
        slot.deps = deps;
      });
    },
    useContext: (context: React.Context<unknown>) => {
      if (context === (LanguageContext as unknown as React.Context<unknown>)) {
        return originalUseContext(context);
      }
      return {
        connectionState,
        supportsMethod,
        callRemote,
        onRemoteNotification
      };
    }
  });

  function LangProbe(): React.ReactElement {
    const ctxMessages = useMessages(commonMessages);
    const syncMessages = msg(commonMessages);
    return React.createElement('span', null, `${ctxMessages.cancel}|${syncMessages.cancel}`);
  }

  function renderProbe(): string {
    stateIndex = 0;
    refIndex = 0;
    callbackIndex = 0;
    effectIndex = 0;
    const html = renderToStaticMarkup(
      React.createElement(LanguageProvider, null, React.createElement(LangProbe))
    );
    while (pendingEffects.length > 0) {
      pendingEffects.shift()?.();
    }
    return html;
  }

  function resetHarness(): void {
    for (const slot of effectSlots) slot.cleanup?.();
    pendingEffects.length = 0;
    stateSlots = [];
    refSlots = [];
    callbackSlots = [];
    effectSlots = [];
    notificationHandlers.clear();
    getCalls = [];
  }

  async function flushMicrotasks(): Promise<void> {
    for (let i = 0; i < 6; i += 1) await Promise.resolve();
  }

  try {
    // (a) 先未连接，后连接；再断线重连
    connectionState = 'connecting';
    assert.equal(renderProbe(), '<span>取消|取消</span>', '未连接时应按浏览器中文回退渲染');
    assert.equal(getCalls.length, 0, '未连接时不应调用 settings.get');

    connectionState = 'connected';
    renderProbe();
    await flushMicrotasks();
    assert.deepEqual(getCalls, [REMOTE_SETTINGS_GET_METHOD], '连接就绪后应调用一次 settings.get');
    assert.equal(renderProbe(), '<span>Cancel|Cancel</span>', '读取到 appearance.language=en 后当次渲染应同时更新上下文与 msg()');
    assert.equal(getCalls.length, 1, '已读取后重复渲染不应再次调用 settings.get');

    connectionState = 'reconnecting';
    assert.equal(renderProbe(), '<span>Cancel|Cancel</span>', '断线时不应清空已有语言快照');
    assert.equal(getCalls.length, 1, '断线时不应发起 settings.get');

    connectionState = 'connected';
    renderProbe();
    await flushMicrotasks();
    assert.equal(getCalls.length, 2, '重新连接就绪后应再次读取 settings.get');

    // (b) snapshot 为 null 时收到 settings.changed 应触发重新读取
    resetHarness();
    connectionState = 'connected';
    shouldRejectGet = true;
    renderProbe();
    await flushMicrotasks();
    assert.equal(getCalls.length, 1, '首次失败时已发起过一次 settings.get');
    assert.equal(renderProbe(), '<span>取消|取消</span>', '首次读取失败后 snapshot 仍为 null');

    shouldRejectGet = false;
    nextSnapshot = {
      values: { 'appearance.language': 'en' },
      writableKeys: ['appearance.language'],
      quickReplies: []
    };
    for (const handler of notificationHandlers.get(REMOTE_SETTINGS_CHANGED_METHOD) ?? []) {
      handler({ values: { 'appearance.language': 'en' } });
    }
    renderProbe();
    await flushMicrotasks();
    assert.equal(getCalls.length, 2, 'snapshot 为 null 时收到 settings.changed 应触发重新读取');
    assert.equal(renderProbe(), '<span>Cancel|Cancel</span>', '重新读取成功后界面应切换为英文');

    // snapshot 非 null 时收到 settings.changed 直接合并，不重拉全量
    for (const handler of notificationHandlers.get(REMOTE_SETTINGS_CHANGED_METHOD) ?? []) {
      handler({ values: { 'appearance.language': 'zh-Hans' } });
    }
    assert.equal(renderProbe(), '<span>取消|取消</span>', 'snapshot 非 null 时收到 settings.changed 应就地合并并切换语言');
    assert.equal(getCalls.length, 2, 'snapshot 非 null 时收到 settings.changed 不应重复调用 settings.get');
  } finally {
    for (const slot of effectSlots) slot.cleanup?.();
    Object.assign(React, {
      useState: originalUseState,
      useRef: originalUseRef,
      useCallback: originalUseCallback,
      useEffect: originalUseEffect,
      useContext: originalUseContext
    });
    if (originalNavigatorDescriptor) {
      Object.defineProperty(globalThis, 'navigator', originalNavigatorDescriptor);
    } else {
      delete (globalThis as { navigator?: unknown }).navigator;
    }
    setLang(savedLang);
  }
}
