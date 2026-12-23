// Web 版设置索引：分组、页面与设置项的登记表，外加逐项搜索的纯函数。
// Web 版只保留远程端需要的设置。
// 这里只放纯数据与纯函数，不依赖 SettingsForm，保证设置表单仍然可以懒加载。

import type { Lang } from '../../i18n';
import { settingsMessages } from '../../i18n/messages/settings';

export type SettingsGroupID = 'ai' | 'app';

export interface SettingsGroupDef {
  id: SettingsGroupID;
  title: string;
}

// 导航图标：这里只存语义名，真实图标在 SettingsShell 里按名字映射到 Icons.tsx，
// 保证本文件仍然只有纯数据与纯函数（不引入 React 组件）。
export type SettingsPageIcon =
  | 'message'
  | 'layout'
  | 'document'
  | 'sun'
  | 'desktop'
  | 'star';

export interface SettingsPageDef {
  id: string;
  title: string;
  group: SettingsGroupID;
  // 导航项左侧图标；缺省时不显示图标。
  icon?: SettingsPageIcon;
  keywords: string[];
}

export interface SettingsItemDef {
  id: string;
  page: string;
  section: string;
  title: string;
  aliases?: string[];
  // 对应宿主 settings.set 的键；宿主没给这个键时该项隐藏。
  settingsKey?: string;
  // Web 独有的设置项（桌面版索引里没有对应行）。
  webOnly?: boolean;
}

type SettingsMsg = (typeof settingsMessages)['zh-Hans'];
type StringKey = {
  [K in keyof SettingsMsg]: SettingsMsg[K] extends string ? K : never;
}[keyof SettingsMsg];

function otherLang(lang: Lang): Lang {
  return lang === 'zh-Hans' ? 'en' : 'zh-Hans';
}

function uniqueStrings(values: readonly string[]): string[] {
  return Array.from(new Set(values));
}

function bilingualKeywords(titleKey: StringKey, extra: readonly string[]): string[] {
  return uniqueStrings([
    settingsMessages['zh-Hans'][titleKey],
    settingsMessages.en[titleKey],
    ...extra
  ]);
}

export function getSettingsGroups(lang: Lang = 'zh-Hans'): SettingsGroupDef[] {
  const m = settingsMessages[lang];
  return [
    { id: 'ai', title: m.groupAgent },
    { id: 'app', title: m.groupApp }
  ];
}

export function getSettingsPages(lang: Lang = 'zh-Hans'): SettingsPageDef[] {
  const m = settingsMessages[lang];
  return [
    {
      id: 'conversation',
      title: m.pageConversation,
      group: 'ai',
      icon: 'message',
      keywords: bilingualKeywords('pageConversation', [
        'conversation', 'session', 'chat', 'thread', 'reasoning', 'thinking',
        'compact', 'concise', 'concise-replies', 'verbose', 'comments', 'replies',
        'queue', 'insert', 'finish', 'finished', 'done', 'dormant',
        'permissions', 'permission', 'mode', 'approval', 'archived', 'restore',
        '对话', '思考', '排队', '压缩', '限额', '完成',
        '权限', '档位', '审批', '归档', '恢复', '休眠'
      ])
    },
    {
      id: 'swarm',
      title: m.pageSwarm,
      group: 'ai',
      icon: 'layout',
      keywords: bilingualKeywords('pageSwarm', [
        'swarm', 'hydra', 'bees', 'heads', 'subagents', 'sub-agents', 'agents', 'team',
        'orchestrator', 'worker', 'pair', 'pairs', 'parallel', 'delegate', 'queue',
        '规划', '并行', '编排', '主代理', '子代理'
      ])
    },
    {
      id: 'steward',
      title: m.pageSteward,
      group: 'ai',
      icon: 'star',
      keywords: bilingualKeywords('pageSteward', [
        'steward', 'watchdog', 'triage', 'escalate', 'dispatcher', 'follow-up',
        'stalled', 'pending', 'quiet',
        '默默', '总管', '值守', '待处理', '分诊', '跟进者', '总调度', '安静时段', '免打扰'
      ])
    },
    {
      id: 'nowledge',
      title: m.pageMemory,
      group: 'ai',
      icon: 'document',
      keywords: bilingualKeywords('pageMemory', [
        'nowledge', 'nmem', 'memory', 'working memory', 'threads', 'sync', '上下文'
      ])
    },
    {
      id: 'skills',
      title: m.pageSkills,
      group: 'ai',
      icon: 'document',
      keywords: bilingualKeywords('pageSkills', ['skills', 'agent', '扩展'])
    },
    {
      id: 'appearance',
      title: m.pageAppearance,
      group: 'app',
      icon: 'sun',
      keywords: bilingualKeywords('pageAppearance', [
        'appearance', 'theme', 'language', 'transparency', 'transparent', 'opacity', 'glass',
        'dark', 'light', 'accent', 'tint', 'catppuccin', 'dracula', 'tokyo', 'nord',
        'gruvbox', 'solarized', 'github', 'claude', 'codex', 'cursor', 'matrix',
        'text', 'size', 'font', 'zoom', 'wallpaper', 'sidebar', 'performance', 'gpu',
        '主题', '语言', '深色', '浅色', '文字大小', '字号'
      ])
    },
    {
      id: 'device',
      title: m.pageDevice,
      group: 'app',
      icon: 'desktop',
      keywords: bilingualKeywords('pageDevice', [
        'device', 'devices', 'pair', 'pairing', 'remote', 'entry', 'lan',
        '设备', '配对', '连接', '入口', '二维码', '重命名', '撤销'
      ])
    },
    {
      id: 'about',
      title: m.pageAbout,
      group: 'app',
      icon: 'document',
      keywords: bilingualKeywords('pageAbout', [
        'about', 'version', 'build', 'schema', 'appversion', 'webbuildid',
        '版本', '版本号', '构建', '构建号', '协议', '协议版本'
      ])
    }
  ];
}

interface SettingsItemSpec {
  id: string;
  page: string;
  sectionKey: StringKey;
  titleKey: StringKey;
  aliases?: string[];
  settingsKey?: string;
  webOnly?: boolean;
}

const SETTINGS_ITEM_SPECS: readonly SettingsItemSpec[] = [
  { id: 'row-compact-suggest-percent', page: 'conversation', sectionKey: 'sectionContextCompact', titleKey: 'compactSuggestPercent', settingsKey: 'session.compact_suggest_percent' },
  { id: 'row-compact-suggest-max', page: 'conversation', sectionKey: 'sectionContextCompact', titleKey: 'compactSuggestMax', settingsKey: 'session.compact_suggest_max_k' },
  { id: 'row-git-auto-fetch', page: 'conversation', sectionKey: 'sectionSourceControl', titleKey: 'gitAutoFetch', aliases: ['git', 'fetch'], settingsKey: 'source_control.auto_fetch' },
  { id: 'row-webhook-url', page: 'device', sectionKey: 'sectionNotifications', titleKey: 'webhookUrl', settingsKey: 'notifications.webhook_url' },
  { id: 'skills-list', page: 'skills', sectionKey: 'sectionSkills', titleKey: 'installedSkills', aliases: ['Agent', '摘要', '扩展', 'summary', 'extensions'], webOnly: true },
  // ---- 会话：回复 ----
  {
    id: 'row-auto-collapse-reasoning',
    page: 'conversation',
    sectionKey: 'sectionReply',
    titleKey: 'autoCollapseReasoning',
    aliases: ['折叠', '思考', 'collapse', 'thinking'],
    settingsKey: 'session.auto_collapse_reasoning'
  },
  {
    id: 'row-pin-sent-message',
    page: 'conversation',
    sectionKey: 'sectionReply',
    titleKey: 'pinSentMessage',
    aliases: ['置顶', '锚定', '滚动', 'pin', 'scroll'],
    settingsKey: 'session.pin_sent_message'
  },
  {
    id: 'row-concise-replies',
    page: 'conversation',
    sectionKey: 'sectionReply',
    titleKey: 'conciseReplies',
    settingsKey: 'session.concise_replies_enabled'
  },
  {
    id: 'row-readable-plan',
    page: 'conversation',
    sectionKey: 'sectionReply',
    titleKey: 'readablePlan',
    aliases: ['计划', '格式', '易读', '原生', 'plan', 'format'],
    settingsKey: 'session.readable_plan_enabled'
  },
  {
    id: 'row-reply-language',
    page: 'conversation',
    sectionKey: 'sectionReply',
    titleKey: 'replyLanguage',
    aliases: ['语言', '中文', '英文', 'language', 'English'],
    settingsKey: 'session.reply_language'
  },
  // ---- 会话：权限 ----
  {
    id: 'row-mode',
    page: 'conversation',
    sectionKey: 'sectionPermissions',
    titleKey: 'defaultPermissionMode',
    aliases: ['权限', '只读', '审批', 'permission', 'readonly', 'approval'],
    settingsKey: 'permissions.mode'
  },
  {
    id: 'block-always-allowed',
    page: 'conversation',
    sectionKey: 'sectionPermissions',
    titleKey: 'alwaysAllowed',
    aliases: ['权限', '允许', 'permission', 'allow'],
    webOnly: true
  },
  // ---- 会话：归档 ----
  {
    id: 'row-auto-dormant-days',
    page: 'conversation',
    sectionKey: 'sectionArchive',
    titleKey: 'autoDormantDays',
    aliases: ['休眠', '归档', 'dormant', 'archive'],
    settingsKey: 'archive.sidebar_auto_dormant_days'
  },

  // ---- 编排：编排 ----
  {
    id: 'row-swarm-enabled',
    page: 'swarm',
    sectionKey: 'sectionSwarm',
    titleKey: 'swarmEnabled',
    aliases: ['子代理', 'swarm', '编排', 'bee'],
    settingsKey: 'orchestration.enabled'
  },
  {
    id: 'row-swarm-max-bees',
    page: 'swarm',
    sectionKey: 'sectionSwarm',
    titleKey: 'swarmMaxBees',
    aliases: ['子代理', '并发', 'bee', 'concurrency'],
    settingsKey: 'orchestration.max_bees'
  },
  {
    id: 'row-swarm-auto-delegate',
    page: 'swarm',
    sectionKey: 'sectionSwarm',
    titleKey: 'swarmAutoDelegate',
    aliases: ['委托', '分派', 'delegate'],
    settingsKey: 'orchestration.auto_delegate'
  },
  {
    id: 'row-swarm-lead-plans-only',
    page: 'swarm',
    sectionKey: 'sectionSwarm',
    titleKey: 'swarmLeadPlansOnly',
    aliases: ['主代理', 'lead', 'plans'],
    settingsKey: 'orchestration.lead_plans_only'
  },
  {
    id: 'block-swarm-tiers',
    page: 'swarm',
    sectionKey: 'sectionSwarm',
    titleKey: 'swarmTiers',
    aliases: ['档位', '只读模式', '白名单', 'tier', 'readonly'],
    webOnly: true
  },
  // ---- 编排：完成后 ----
  {
    id: 'row-swarm-review-bees',
    page: 'swarm',
    sectionKey: 'sectionAfterCompletion',
    titleKey: 'swarmReviewBees',
    aliases: ['审查', 'AI 审查', 'review'],
    settingsKey: 'orchestration.review_mode'
  },
  {
    id: 'row-swarm-auto-merge',
    page: 'swarm',
    sectionKey: 'sectionAfterCompletion',
    titleKey: 'swarmAutoMerge',
    aliases: ['合并', 'merge'],
    settingsKey: 'orchestration.auto_merge'
  },
  {
    id: 'row-swarm-auto-push',
    page: 'swarm',
    sectionKey: 'sectionAfterCompletion',
    titleKey: 'swarmAutoPush',
    aliases: ['推送', 'push'],
    settingsKey: 'orchestration.auto_push'
  },

  // ---- 总管 ----
  {
    id: 'row-steward-enabled',
    page: 'steward',
    sectionKey: 'sectionSteward',
    titleKey: 'stewardEnabled',
    aliases: ['总管', '默默', 'steward'],
    settingsKey: 'steward.enabled'
  },
  // ---- 总管：安静时段 ----
  {
    id: 'web-steward-quiet-start',
    page: 'steward',
    sectionKey: 'sectionQuietHours',
    titleKey: 'stewardQuietStart',
    aliases: ['总管', '免打扰', 'steward', 'quiet'],
    settingsKey: 'steward.quiet_start',
    webOnly: true
  },
  {
    id: 'web-steward-quiet-end',
    page: 'steward',
    sectionKey: 'sectionQuietHours',
    titleKey: 'stewardQuietEnd',
    aliases: ['总管', '免打扰', 'steward', 'quiet'],
    settingsKey: 'steward.quiet_end',
    webOnly: true
  },
  // ---- 总管：待处理入口（Web 独有） ----
  {
    id: 'web-attention-inbox',
    page: 'steward',
    sectionKey: 'sectionAttention',
    titleKey: 'attentionInbox',
    aliases: ['待处理', '介入', 'attention'],
    webOnly: true
  },

  // ---- 外观：主题、语言、反馈 ----
  {
    id: 'row-theme',
    page: 'appearance',
    sectionKey: 'sectionTheme',
    titleKey: 'theme',
    aliases: ['深色', '浅色', 'dark', 'light']
  },
  {
    id: 'row-appearance-language',
    page: 'appearance',
    sectionKey: 'sectionAppearance',
    titleKey: 'language',
    aliases: ['语言', 'language', '简体中文', 'English'],
    settingsKey: 'appearance.language'
  },
  {
    id: 'row-web-haptics',
    page: 'appearance',
    sectionKey: 'sectionFeedback',
    titleKey: 'webHaptics',
    aliases: ['振动', '触感', 'haptic'],
    webOnly: true
  },

  // ---- 记忆：记忆提议入口（Web 独有） ----
  {
    id: 'web-memory-proposals',
    page: 'nowledge',
    sectionKey: 'sectionMemory',
    titleKey: 'memoryProposals',
    aliases: ['记忆', '提案', 'Nowledge', 'memory', 'proposals'],
    webOnly: true
  },

  // ---- 此设备：连接 ----
  {
    id: 'web-connection-refresh',
    page: 'device',
    sectionKey: 'sectionConnection',
    titleKey: 'webConnectionRefresh',
    aliases: ['刷新', '连接', 'refresh', 'connection'],
    webOnly: true
  },
  {
    id: 'web-connection-entry',
    page: 'device',
    sectionKey: 'sectionConnection',
    titleKey: 'webConnectionEntry',
    aliases: ['入口', '连接', 'https', 'entry'],
    webOnly: true
  },
  {
    id: 'web-home-pairing',
    page: 'device',
    sectionKey: 'sectionConnection',
    titleKey: 'webHomePairing',
    aliases: ['配对', '主屏幕', 'pairing', 'home screen'],
    webOnly: true
  },
  // ---- 此设备：主屏幕与通知（Web 独有，常驻入口） ----
  {
    id: 'row-web-install',
    page: 'device',
    sectionKey: 'sectionHomeScreenPush',
    titleKey: 'webInstall',
    aliases: ['安装', '主屏幕', 'PWA', 'install'],
    webOnly: true
  },
  {
    id: 'row-web-push',
    page: 'device',
    sectionKey: 'sectionHomeScreenPush',
    titleKey: 'webPush',
    aliases: ['通知', '推送', 'push', 'notification'],
    webOnly: true
  },
  // ---- 此设备：此设备 ----
  {
    id: 'web-device-name',
    page: 'device',
    sectionKey: 'sectionThisDevice',
    titleKey: 'webDeviceName',
    aliases: ['设备', '改名', 'device', 'rename'],
    webOnly: true
  },
  {
    id: 'web-device-remember',
    page: 'device',
    sectionKey: 'sectionThisDevice',
    titleKey: 'webDeviceRemember',
    aliases: ['设备', '配对', 'device', 'remember'],
    webOnly: true
  },
  {
    id: 'web-device-forget',
    page: 'device',
    sectionKey: 'sectionThisDevice',
    titleKey: 'webDeviceForget',
    aliases: ['设备', '撤销', 'device', 'forget'],
    webOnly: true
  },

  // ---- 关于：版本信息 ----
  {
    id: 'web-about-app-version',
    page: 'about',
    sectionKey: 'sectionAboutMcode',
    titleKey: 'aboutAppVersion',
    aliases: ['版本', '版本号', 'version', '关于', 'about'],
    webOnly: true
  },
  {
    id: 'web-about-web-build',
    page: 'about',
    sectionKey: 'sectionAboutMcode',
    titleKey: 'aboutWebBuild',
    aliases: ['构建', '构建号', 'build', 'web'],
    webOnly: true
  },
  {
    id: 'web-about-schema-version',
    page: 'about',
    sectionKey: 'sectionAboutMcode',
    titleKey: 'aboutSchemaVersion',
    aliases: ['协议', '协议版本', 'schema', 'version'],
    webOnly: true
  }
];

export function getSettingsItems(lang: Lang = 'zh-Hans'): SettingsItemDef[] {
  const m = settingsMessages[lang];
  const alt = settingsMessages[otherLang(lang)];
  return SETTINGS_ITEM_SPECS.map((spec) => {
    // 把另一语言的小节与标题也并入 aliases，保证任一语言下都能用中英文搜索命中。
    const aliases = uniqueStrings([
      alt[spec.titleKey],
      alt[spec.sectionKey],
      ...(spec.aliases ?? [])
    ]);
    const item: SettingsItemDef = {
      id: spec.id,
      page: spec.page,
      section: m[spec.sectionKey],
      title: m[spec.titleKey],
      aliases
    };
    if (spec.settingsKey !== undefined) item.settingsKey = spec.settingsKey;
    if (spec.webOnly !== undefined) item.webOnly = spec.webOnly;
    return item;
  });
}

export const SETTINGS_GROUPS: SettingsGroupDef[] = getSettingsGroups('zh-Hans');
export const SETTINGS_PAGES: SettingsPageDef[] = getSettingsPages('zh-Hans');
export const SETTINGS_ITEMS: SettingsItemDef[] = getSettingsItems('zh-Hans');

export interface SettingsItemHit {
  item: SettingsItemDef;
  rank: number;
}

export function findSettingsPage(pageID: string, lang: Lang = 'zh-Hans'): SettingsPageDef | undefined {
  const pages = lang === 'zh-Hans' ? SETTINGS_PAGES : getSettingsPages(lang);
  return pages.find((page) => page.id === pageID);
}

// 匹配一条设置项，rank 越小越靠前：标题前缀 0、标题包含 1、别名 2、小节/页名/页关键词 3。
function matchRank(item: SettingsItemDef, query: string, lang: Lang): number | null {
  const title = item.title.toLowerCase();
  if (title.startsWith(query)) return 0;
  if (title.includes(query)) return 1;
  if ((item.aliases ?? []).some((alias) => alias.toLowerCase().includes(query))) return 2;
  const page = findSettingsPage(item.page, lang);
  const rest: Array<string | undefined> = [item.section, page?.title, ...(page?.keywords ?? [])];
  if (rest.some((value) => typeof value === 'string' && value.toLowerCase().includes(query))) return 3;
  return null;
}

// matchSettingsItems 按桌面版 matchSettingsItems 的规则做不区分大小写的包含匹配，
// 同分按页顺序、再按登记表顺序排列（稳定排序）。
export function matchSettingsItems(
  query: string,
  items: readonly SettingsItemDef[] = SETTINGS_ITEMS,
  lang: Lang = 'zh-Hans'
): SettingsItemHit[] {
  const q = query.trim().toLowerCase();
  if (!q) return [];
  const pages = lang === 'zh-Hans' ? SETTINGS_PAGES : getSettingsPages(lang);
  const pageOrder = new Map(pages.map((page, index) => [page.id, index]));
  const ranked: Array<{ hit: SettingsItemHit; order: number }> = [];
  items.forEach((item, order) => {
    const rank = matchRank(item, q, lang);
    if (rank === null) return;
    ranked.push({ hit: { item, rank }, order });
  });
  ranked.sort((a, b) => {
    if (a.hit.rank !== b.hit.rank) return a.hit.rank - b.hit.rank;
    const pageA = pageOrder.get(a.hit.item.page) ?? Number.MAX_SAFE_INTEGER;
    const pageB = pageOrder.get(b.hit.item.page) ?? Number.MAX_SAFE_INTEGER;
    if (pageA !== pageB) return pageA - pageB;
    return a.order - b.order;
  });
  return ranked.map((entry) => entry.hit);
}
