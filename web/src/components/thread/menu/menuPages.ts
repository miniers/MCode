// 会话菜单页面栈的页面模型：种类、路由映射、标题与尺寸分类。
// 路由覆盖三个详情页（agents/review/scripts），其余页面不改 hash。

export type ThreadMenuPageKind =
  | 'main' | 'swarm' | 'workspace'
  | 'agents' | 'review' | 'scripts'
  | 'forward';

export type ThreadSubview = 'agents' | 'review' | 'scripts';

export interface ThreadMenuPageSpec {
  kind: ThreadMenuPageKind;
}

export interface ThreadMenuPage extends ThreadMenuPageSpec {
  /** 自增，用于 React key 与动画定位 */
  id: string;
}

export interface ThreadMenuPageHandle {
  /** true 表示可以关闭/出栈；false 表示被页面守卫拦下 */
  requestClose: () => boolean;
}

/** 菜单形态的紧凑页：内容高度自适应；详情页则使用固定高度的面板。 */
const COMPACT_PAGE_KINDS: ReadonlySet<ThreadMenuPageKind> = new Set<ThreadMenuPageKind>([
  'main',
  'swarm',
  'workspace',
  'forward'
]);

export function isCompactPageKind(kind: ThreadMenuPageKind): boolean {
  return COMPACT_PAGE_KINDS.has(kind);
}

/** 页面尺寸：compact 页用 menu（内容高度），详情页用 panel（固定高度）。 */
export function pageSizeFor(kind: ThreadMenuPageKind): 'menu' | 'panel' {
  return isCompactPageKind(kind) ? 'menu' : 'panel';
}

export const MENU_PAGE_TITLES: Record<ThreadMenuPageKind, string> = {
  main: '会话菜单',
  swarm: '编排',
  workspace: '工作区',
  agents: '子代理进度与汇报',
  review: '代码变更与审阅',
  scripts: '运行脚本',
  forward: '转发到新会话'
};

/** 可路由页 → hash 后缀；不可路由页返回 null。 */
export function routeForPage(page: ThreadMenuPageSpec): string | null {
  switch (page.kind) {
    case 'agents':
      return '/agents';
    case 'review':
      return '/review';
    case 'scripts':
      return '/scripts';
    default:
      return null;
  }
}

/** 路由解析结果 → 栈底页；无 subview 时是菜单主页。 */
export function pageFromRoute(subview?: ThreadSubview | null): ThreadMenuPageSpec {
  if (!subview) return { kind: 'main' };
  return { kind: subview };
}

export function isRoutablePage(kind: ThreadMenuPageKind): boolean {
  return routeForPage({ kind }) !== null;
}
