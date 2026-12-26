// 会话操作菜单 sheet：一个页面栈容器——快捷操作与分组是栈底主页，
// 子代理、审阅、脚本、转发，以及「编排」「工作区」都是栈内页面。
// 整个栈只有一层遮罩：窄屏是底部抽屉，宽屏主页是锚定在 ⋯ 按钮下的 popover、详情页是右侧栏。

import React, { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { commonMessages } from '../../i18n/messages/common';
import { threadMessages } from '../../i18n/messages/thread';
import type { RemoteComposerOptions, RemoteThreadSummary } from '../../types/contract';
import type { RemoteSwarmState } from '../../types/swarm';
import { useRemoteStatic } from '../../context/RemoteContext';
import { makeActionID } from '../../context/remoteGuards';
import type { ThreadSwarmMode } from './useThreadMetaActions';
import { useRegenerateThreadTitle, useRemoteMethodSupport } from './useThreadMetaActions';
import { SheetFrame, nextFocusIndex } from '../sheet/SheetFrame';
import { MenuGroup, MenuRow } from './menu/MenuRow';
import { MenuSheetHeader } from './menu/MenuSheetHeader';
import { MenuStackView } from './menu/MenuStackView';
import { MenuPageChromeContext } from './menu/menuPageChrome';
import type { MenuPageChrome } from './menu/menuPageChrome';
import {
  isRoutablePage,
  pageSizeFor,
  routeForPage
} from './menu/menuPages';
import type {
  ThreadMenuPage,
  ThreadMenuPageHandle,
  ThreadMenuPageKind,
  ThreadMenuPageSpec
} from './menu/menuPages';
import { sheetSurfaceFor, useIsWideSheet } from './menu/useIsWideSheet';
import { useMenuPageStack } from './menu/useMenuPageStack';
import { routeAfterPop, shouldIgnoreMenuEscape } from './menu/menuStackActions';
import { ThreadMenuSwarmPanel } from './menu/ThreadMenuSwarmPanel';
import { ThreadMenuWorkspacePanel } from './menu/ThreadMenuWorkspacePanel';
import { chatsProject } from '../../utils/builtinProjects';
import {
  ArchiveBoxIcon, ArrowPathIcon, ArrowUturnRightIcon, CodeBracketIcon, EyeIcon,
  ListBulletIcon, MoonIcon, PencilIcon, PinIcon, PlayIcon, SparklesIcon
} from '../Icons';

function menuPageTitle(kind: ThreadMenuPageKind, t: (typeof threadMessages)['zh-Hans']): string {
  switch (kind) {
    case 'main':
      return t.pageTitleMain;
    case 'swarm':
      return t.pageTitleSwarm;
    case 'workspace':
      return t.pageTitleWorkspace;
    case 'agents':
      return t.pageTitleAgents;
    case 'review':
      return t.pageTitleReview;
    case 'scripts':
      return t.pageTitleScripts;
    case 'forward':
      return t.pageTitleForward;
  }
}

// 快捷操作按钮：等宽方格，按下时轻微缩放；开关型操作按下后换成主色描边
const QUICK_ACTION_CLASS =
  'flex flex-col items-center justify-center gap-1 min-h-[64px] rounded-xl border border-[var(--border)] bg-[var(--card)] text-mc-caption text-[var(--foreground)] transition active:scale-95 disabled:opacity-40';
const QUICK_ACTION_ACTIVE_CLASS = 'border-[var(--primary)] bg-[var(--user-bubble)] text-[var(--primary)]';

const NOTICE_CLASS = 'mt-1.5 text-mc-caption text-[var(--danger-foreground)]';

const MENU_FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

/**
 * 窄屏抽屉卡片的尺寸与附加 class：size 固定为 panel，与栈顶页面种类无关。
 * 卡片 class 必须稳定，否则切页时 slide-up 入场动画会重播；高度仍由 MenuStackView 按页面的 size 处理。
 */
export function threadMenuDrawerFrameProps(_topKind: ThreadMenuPageKind): {
  size: 'panel';
  cardClassName: string;
} {
  return { size: 'panel', cardClassName: 'menu-stack-card' };
}

export interface ThreadMenuSheetProps {
  latestSummary: RemoteThreadSummary;
  branchOrWorkspace?: string;
  isRenaming: boolean;
  setIsRenaming: React.Dispatch<React.SetStateAction<boolean>>;
  renameDraft: string;
  setRenameDraft: React.Dispatch<React.SetStateAction<string>>;
  isUpdatingThread: boolean;
  handleRename: () => Promise<void>;
  composerOptions: RemoteComposerOptions;
  composerOptionsSupported: boolean;
  updateComposerOptions: (
    next: RemoteComposerOptions | ((previous: RemoteComposerOptions) => RemoteComposerOptions)
  ) => void;
  swarmSupported: boolean;
  /** 工作区入口的能力开关：原头部「工作区」下拉菜单已并入本 sheet */
  reviewSupported: boolean;
  scriptsSupported: boolean;
  swarmState: RemoteSwarmState | null;
  swarmAvailable: boolean;
  swarmEnabled: boolean;
  isTogglingSwarm: boolean;
  swarmInlineError: string | null;
  handleToggleSwarm: (nextEnabled: boolean) => Promise<void>;
  handleTogglePin: () => Promise<void>;
  handleToggleDormant: () => Promise<void>;
  handleArchive: () => Promise<void>;
  handleUnarchive: () => Promise<void>;
  forwardSupported: boolean;
  shareActionsBlocked: boolean;
  unarchiveError: string | null;
  setForwardError: React.Dispatch<React.SetStateAction<string | null>>;
  /** 栈底页：只在挂载时和 threadID 变化时使用，由 ThreadView 按路由 subview 计算 */
  initialPage: ThreadMenuPageSpec;
  /** suffix 为 null 表示回到会话根路由 */
  onNavigateRoute: (suffix: string | null) => void;
  /** 关闭整个菜单：由 ThreadView 负责清路由并收起重命名 */
  onCloseMenu: () => void;
  menuButtonRef?: React.RefObject<HTMLButtonElement>;
  /** agents/review/scripts/forward 的内容体由 ThreadView 提供 */
  renderExternalPage: (args: {
    page: ThreadMenuPage;
    ref: React.Ref<ThreadMenuPageHandle>;
    onClose: () => void;
  }) => React.ReactNode;
}

export const ThreadMenuSheet = React.memo(function ThreadMenuSheet({
  latestSummary,
  branchOrWorkspace,
  isRenaming,
  setIsRenaming,
  renameDraft,
  setRenameDraft,
  isUpdatingThread,
  handleRename,
  composerOptions,
  composerOptionsSupported,
  updateComposerOptions,
  swarmSupported,
  reviewSupported,
  scriptsSupported,
  swarmState,
  swarmAvailable,
  swarmEnabled,
  isTogglingSwarm,
  swarmInlineError,
  handleToggleSwarm,
  handleTogglePin,
  handleToggleDormant,
  handleArchive,
  handleUnarchive,
  forwardSupported,
  shareActionsBlocked,
  unarchiveError,
  setForwardError,
  initialPage,
  onNavigateRoute,
  onCloseMenu,
  menuButtonRef,
  renderExternalPage
}: ThreadMenuSheetProps) {
  const t = useMessages(threadMessages);
  const c = useMessages(commonMessages);
  const { projects, setThreadSwarmMode: setSwarmModeRpc } = useRemoteStatic();
  const supportsMethod = useRemoteMethodSupport();
  const threadID = latestSummary.id;
  // 排队中的子代理也算未结束，与头部 ⋯ 上的角标口径一致
  const activeBeeCount =
    (swarmState?.bees?.filter((h) => h.status === 'running').length ?? 0) + (swarmState?.queued ?? 0);

  // 页面栈：栈底由路由决定；切换会话由 resetKey 重置回栈底
  const { stack, isAtBase, push, pop } = useMenuPageStack({ base: initialPage, resetKey: threadID });
  const topPage = stack[stack.length - 1];
  // 每个页面的命令式句柄与头部 trailing 节点都按 page.id 登记
  const handlesRef = useRef(new Map<string, ThreadMenuPageHandle>());
  const handleRefCallbacks = useRef(new Map<string, (handle: ThreadMenuPageHandle | null) => void>());
  const [trailingByPage, setTrailingByPage] = useState<Record<string, React.ReactNode>>({});
  const trailingSetterCallbacks = useRef(new Map<string, (node: React.ReactNode) => void>());

  /** 每页稳定的回调 ref：页面重新挂载时刷新句柄，卸载时清掉。 */
  const handleRefFor = useCallback((pageId: string): ((handle: ThreadMenuPageHandle | null) => void) => {
    const cached = handleRefCallbacks.current.get(pageId);
    if (cached) return cached;
    const callback = (handle: ThreadMenuPageHandle | null) => {
      if (handle) handlesRef.current.set(pageId, handle);
      else handlesRef.current.delete(pageId);
    };
    handleRefCallbacks.current.set(pageId, callback);
    return callback;
  }, []);

  /** 每页稳定的 setTrailing：节点只写进该 page.id 的槽位。 */
  const trailingSetterFor = useCallback((pageId: string) => {
    const cached = trailingSetterCallbacks.current.get(pageId);
    if (cached) return cached;
    const setter = (node: React.ReactNode) => {
      setTrailingByPage((previous) => (previous[pageId] === node ? previous : { ...previous, [pageId]: node }));
    };
    trailingSetterCallbacks.current.set(pageId, setter);
    return setter;
  }, []);

  /** 不经守卫的出栈：栈底时关闭整个菜单。 */
  const dismissTop = useCallback(() => {
    if (isAtBase) {
      onCloseMenu();
      return;
    }
    pop();
    onNavigateRoute(routeAfterPop(stack));
  }, [isAtBase, onCloseMenu, onNavigateRoute, pop, stack]);

  /** 先问栈顶页的 requestClose，被拦下就放弃本次返回/关闭/Esc。 */
  const closeTop = useCallback(() => {
    const top = stack[stack.length - 1];
    const handle = top ? handlesRef.current.get(top.id) : undefined;
    if (handle && !handle.requestClose()) return;
    dismissTop();
  }, [dismissTop, stack]);

  /** 入栈；可路由页同步 hash，菜单本身不卸载。 */
  const pushPage = useCallback(
    (spec: ThreadMenuPageSpec) => {
      push(spec);
      const route = routeForPage(spec);
      if (isRoutablePage(spec.kind) && route) onNavigateRoute(route);
    },
    [onNavigateRoute, push]
  );

  // Esc 只出栈一层：嵌套确认框是第二层 aria-modal dialog，或已 preventDefault 时交给它
  useEffect(() => {
    const handleKeyDown = (event: KeyboardEvent) => {
      const openModalCount = document.querySelectorAll('[role="dialog"][aria-modal="true"]').length;
      if (shouldIgnoreMenuEscape({ key: event.key, defaultPrevented: event.defaultPrevented }, openModalCount)) {
        return;
      }
      closeTop();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [closeTop]);

  // 宽屏外壳：compact 页是 popover，详情页是右侧栏；外壳形态按栈顶种类判定
  const wide = useIsWideSheet();
  const surface = sheetSurfaceFor(wide, topPage.kind);
  const size = pageSizeFor(topPage.kind);

  // 桌面端 .menu-popover / .menu-side-panel 的焦点管理：挂载聚焦首元素或面板、Tab 循环、关闭恢复原焦点
  const desktopPanelRef = useRef<HTMLDivElement | null>(null);
  const previousFocusRef = useRef<HTMLElement | null>(null);
  useEffect(() => {
    previousFocusRef.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    return () => {
      const target =
        (previousFocusRef.current?.isConnected ? previousFocusRef.current : null) ??
        (menuButtonRef?.current?.isConnected ? menuButtonRef.current : null);
      if (target && !document.activeElement?.closest('[role="dialog"][aria-modal="true"]')) {
        target.focus();
      }
    };
  }, [menuButtonRef]);

  useEffect(() => {
    if (surface !== 'popover' && surface !== 'side-panel') return;
    const panel = desktopPanelRef.current;
    if (!panel) return;
    const focusable = () => {
      const scope = panel.querySelector<HTMLElement>("[data-relation='active']") ?? panel;
      return Array.from(scope.querySelectorAll<HTMLElement>(MENU_FOCUSABLE_SELECTOR)).filter(
        (element) => element.getClientRects().length > 0 && !element.closest('.menu-page:not([data-relation="active"])')
      );
    };
    if (!panel.contains(document.activeElement)) {
      (focusable()[0] ?? panel).focus();
    }
    const handleTab = (event: KeyboardEvent) => {
      if (event.key !== 'Tab') return;
      if (document.querySelectorAll('[role="dialog"][aria-modal="true"]').length > 1) return;
      const elements = focusable();
      const next = nextFocusIndex(elements.indexOf(document.activeElement as HTMLElement), elements.length, event.shiftKey);
      event.preventDefault();
      (elements[next] ?? panel).focus();
    };
    window.addEventListener('keydown', handleTab);
    return () => window.removeEventListener('keydown', handleTab);
  }, [surface]);

  // popover 锚点：⋯ 按钮下方 8px、右边缘对齐；拿不到按钮时交给 CSS 兜底
  const [popoverOffset, setPopoverOffset] = useState<{ top: number; right: number } | null>(null);
  useLayoutEffect(() => {
    if (surface !== 'popover') return;
    const update = () => {
      const button = menuButtonRef?.current;
      if (!button) {
        setPopoverOffset(null);
        return;
      }
      const rect = button.getBoundingClientRect();
      setPopoverOffset({ top: rect.bottom + 8, right: window.innerWidth - rect.right });
    };
    update();
    window.addEventListener('resize', update);
    window.addEventListener('scroll', update, true);
    return () => {
      window.removeEventListener('resize', update);
      window.removeEventListener('scroll', update, true);
    };
  }, [menuButtonRef, surface]);

  const popoverStyle =
    popoverOffset === null
      ? undefined
      : ({
          '--menu-popover-top': `${Math.round(popoverOffset.top)}px`,
          '--menu-popover-right': `${Math.round(popoverOffset.right)}px`
        } as React.CSSProperties);

  // 会话级编排模式：状态留在本组件，主页那一行的取值与编排子页的单选共用同一份
  const swarmModeSupported = supportsMethod('threads.swarm.setMode');
  const [swarmModeOverride, setSwarmModeOverride] = useState<ThreadSwarmMode | null>(null);
  const swarmMode = swarmModeOverride ?? latestSummary.swarmMode ?? 'inherited';
  const [isSettingSwarmMode, setIsSettingSwarmMode] = useState(false);
  const [swarmModeError, setSwarmModeError] = useState<string | null>(null);

  useEffect(() => {
    setSwarmModeOverride(null);
    setSwarmModeError(null);
  }, [latestSummary.swarmMode, threadID]);

  const handleSelectSwarmMode = useCallback(
    async (mode: ThreadSwarmMode) => {
      if (isSettingSwarmMode || mode === swarmMode) return;
      setIsSettingSwarmMode(true);
      setSwarmModeError(null);
      try {
        const updated = await setSwarmModeRpc({ threadID, mode, actionID: makeActionID() });
        setSwarmModeOverride(updated.swarmMode ?? mode);
      } catch (err) {
        setSwarmModeError(err instanceof Error ? err.message : t.setSwarmModeFailed);
      } finally {
        setIsSettingSwarmMode(false);
      }
    },
    [swarmMode, isSettingSwarmMode, setSwarmModeRpc, t, threadID]
  );

  // 重新生成标题：菜单标题就地生效，列表与订阅推送随后覆盖
  const [titleOverride, setTitleOverride] = useState<string | null>(null);
  const displayTitle = titleOverride ?? latestSummary.title;
  useEffect(() => {
    setTitleOverride(null);
  }, [latestSummary.title, threadID]);
  const { isRegeneratingTitle, regenerateTitleError, regenerateTitle } = useRegenerateThreadTitle({
    threadID,
    onUpdated: setTitleOverride
  });
  const regenerateTitleSupported = supportsMethod('threads.title.regenerate');

  // 分组可见性：分组内没有任何条目时整组不渲染
  const workspaceLabel =
    (composerOptions.workspaceMode ?? (latestSummary.worktreeRequested ? 'worktree' : 'local')) === 'worktree'
      ? t.workspaceWorktree
      : t.workspaceLocal;
  const chatsProjectID = chatsProject(projects)?.id;
  const isChatsThread = Boolean(chatsProjectID && latestSummary.projectID === chatsProjectID);
  const showWorkspaceRow = !isChatsThread;
  const showOpenGroup = swarmSupported || reviewSupported || scriptsSupported;
  const showSwarmRow = swarmSupported && !swarmState?.isBee;
  const showForwardRow = forwardSupported && !latestSummary.isArchived && (!swarmSupported || swarmState);
  const swarmModeShortLabel: Record<ThreadSwarmMode, string> = {
    inherited: t.swarmModeShortInherited,
    collaborative: t.swarmModeShortCollaborative,
    leadPlansOnly: t.swarmModeShortLeadPlansOnly,
    alwaysBees: t.swarmModeShortAlwaysBees
  };
  const swarmModeLabel = !swarmAvailable ? t.unavailable : !swarmEnabled ? t.disabled : swarmModeShortLabel[swarmMode];

  /** 栈内每页：注入页头上下文，渲染共享标题栏 + 页面内容。 */
  const renderPageNode = (page: ThreadMenuPage): React.ReactNode => {
    const isMain = page.kind === 'main';
    // 栈底左上角是关闭，深层是返回；两者都经 closeTop 走页面守卫
    const chrome: MenuPageChrome = {
      leading: isAtBase ? 'close' : 'back',
      onLeading: closeTop,
      onClose: closeTop,
      setTrailing: trailingSetterFor(page.id)
    };

    let body: React.ReactNode;
    switch (page.kind) {
      case 'main':
        body = (
          <div className="flex-1 min-h-0 overflow-y-auto overflow-x-hidden">
            {isRenaming ? (
              <div className="mt-4 space-y-2">
                <input
                  type="text"
                  value={renameDraft}
                  onChange={(e) => setRenameDraft(e.target.value)}
                  placeholder={t.newTitlePlaceholder}
                  autoFocus
                  className="w-full min-h-[42px] px-3 rounded-xl border border-[var(--input-border)] bg-[var(--card)] text-sm text-[var(--foreground)] outline-none focus:border-[var(--primary)]"
                  onKeyDown={(e) => {
                    if (e.key === 'Enter') void handleRename();
                    if (e.key === 'Escape') {
                      // Esc 只收起内联重命名，不再冒泡去关整个菜单
                      e.preventDefault();
                      setIsRenaming(false);
                    }
                  }}
                />
                <div className="flex gap-2">
                  <button
                    type="button"
                    onClick={() => void handleRename()}
                    disabled={isUpdatingThread || !renameDraft.trim()}
                    className="flex-1 min-h-[40px] rounded-xl bg-[var(--primary)] text-white text-xs font-semibold disabled:opacity-40 transition active:scale-95"
                  >
                    {isUpdatingThread ? t.saving : c.save}
                  </button>
                  <button
                    type="button"
                    onClick={() => setIsRenaming(false)}
                    className="min-h-[40px] px-4 rounded-xl border border-[var(--border)] text-xs text-[var(--foreground-muted)] hover:bg-[var(--user-bubble)] transition active:scale-95"
                  >
                    {c.cancel}
                  </button>
                </div>
              </div>
            ) : (
              <>
                {/* 快捷操作：会话自身最常用的四个动作 */}
                <div className={`mt-4 grid gap-2 ${regenerateTitleSupported ? 'grid-cols-4' : 'grid-cols-3'}`}>
                  <button
                    type="button"
                    className={QUICK_ACTION_CLASS}
                    onClick={() => {
                      setRenameDraft(latestSummary.title || '');
                      setIsRenaming(true);
                    }}
                    disabled={isUpdatingThread}
                  >
                    <PencilIcon className="h-5 w-5" />
                    <span>{t.rename}</span>
                  </button>
                  {regenerateTitleSupported && (
                    <button
                      type="button"
                      className={QUICK_ACTION_CLASS}
                      onClick={() => void regenerateTitle()}
                      disabled={isUpdatingThread || isRegeneratingTitle}
                      aria-label={t.regenerateTitleAria}
                      title={t.regenerateTitleAria}
                    >
                      <ArrowPathIcon className="h-5 w-5" />
                      <span>{isRegeneratingTitle ? t.generating : t.regenerateShort}</span>
                    </button>
                  )}
                  <button
                    type="button"
                    className={`${QUICK_ACTION_CLASS} ${latestSummary.isPinned ? QUICK_ACTION_ACTIVE_CLASS : ''}`}
                    onClick={() => void handleTogglePin()}
                    disabled={isUpdatingThread}
                    aria-pressed={latestSummary.isPinned}
                  >
                    <PinIcon className="h-5 w-5" />
                    <span>{latestSummary.isPinned ? t.unpin : t.pin}</span>
                  </button>
                  <button
                    type="button"
                    className={`${QUICK_ACTION_CLASS} ${latestSummary.isDormant ? QUICK_ACTION_ACTIVE_CLASS : ''}`}
                    onClick={() => void handleToggleDormant()}
                    disabled={isUpdatingThread}
                    aria-pressed={latestSummary.isDormant}
                  >
                    <MoonIcon className="h-5 w-5" />
                    <span>{latestSummary.isDormant ? t.wakeUp : t.dormant}</span>
                  </button>
                </div>
                {regenerateTitleError && (
                  <p className={NOTICE_CLASS} role="alert">
                    {regenerateTitleError}
                  </p>
                )}

                {/* 打开：工作区内的各个面板入口，全部入栈 */}
                {showOpenGroup && (
                  <MenuGroup title={t.groupOpen}>
                    {swarmSupported && (
                      <MenuRow icon={<ListBulletIcon className="h-4 w-4" />} label={t.menuBees} badge={activeBeeCount} chevron onClick={() => pushPage({ kind: 'agents' })} />
                    )}
                    {reviewSupported && (
                      <MenuRow icon={<EyeIcon className="h-4 w-4" />} label={t.menuReview} chevron onClick={() => pushPage({ kind: 'review' })} />
                    )}
                    {scriptsSupported && (
                      <MenuRow icon={<PlayIcon className="h-4 w-4" />} label={t.menuScripts} chevron onClick={() => pushPage({ kind: 'scripts' })} />
                    )}
                  </MenuGroup>
                )}

                {/* 本会话设置：编排与工作区各占一个子页 */}
                {(showSwarmRow || showWorkspaceRow) && (
                <MenuGroup title={t.groupChatSettings}>
                  {showSwarmRow && (
                    <MenuRow icon={<SparklesIcon className="h-4 w-4" />} label={t.menuSwarm} value={swarmModeLabel} chevron onClick={() => pushPage({ kind: 'swarm' })} />
                  )}
                  {showWorkspaceRow && (
                    <MenuRow icon={<CodeBracketIcon className="h-4 w-4" />} label={t.menuWorkspace} value={workspaceLabel} chevron onClick={() => pushPage({ kind: 'workspace' })} />
                  )}
                </MenuGroup>
                )}

                {/* 分享：把会话转发到新会话 */}
                {showForwardRow && (
                  <MenuGroup title={t.groupShare}>
                    <MenuRow
                      icon={<ArrowUturnRightIcon className="h-4 w-4" />}
                      label={t.menuForwardToNewChat}
                      disabled={isUpdatingThread || shareActionsBlocked}
                      onClick={() => {
                        setForwardError(null);
                        pushPage({ kind: 'forward' });
                      }}
                    />
                  </MenuGroup>
                )}

                {/* 归档：归档后会话离开列表，取消归档在同一行切换 */}
                <MenuGroup
                  footer={
                    unarchiveError ? (
                      <p className={NOTICE_CLASS} role="alert">
                        {unarchiveError}
                      </p>
                    ) : null
                  }
                >
                  {latestSummary.isArchived ? (
                    <MenuRow icon={<ArchiveBoxIcon className="h-4 w-4" />} label={t.unarchive} disabled={isUpdatingThread} onClick={() => void handleUnarchive()} />
                  ) : (
                    <MenuRow icon={<ArchiveBoxIcon className="h-4 w-4" />} label={t.archive} danger disabled={isUpdatingThread} onClick={() => void handleArchive()} />
                  )}
                </MenuGroup>
              </>
            )}
          </div>
        );
        break;
      case 'swarm':
        body = (
          <div className="flex-1 min-h-0 overflow-y-auto overflow-x-hidden">
            <ThreadMenuSwarmPanel
              threadID={threadID}
              latestSummary={latestSummary}
              swarmState={swarmState}
              swarmAvailable={swarmAvailable}
              swarmEnabled={swarmEnabled}
              isTogglingSwarm={isTogglingSwarm}
              swarmInlineError={swarmInlineError}
              handleToggleSwarm={handleToggleSwarm}
              swarmModeSupported={swarmModeSupported}
              swarmMode={swarmMode}
              isSettingSwarmMode={isSettingSwarmMode}
              swarmModeError={swarmModeError}
              onSelectSwarmMode={handleSelectSwarmMode}
            />
          </div>
        );
        break;
      case 'workspace':
        body = (
          <div className="flex-1 min-h-0 overflow-y-auto overflow-x-hidden">
            <ThreadMenuWorkspacePanel
              latestSummary={latestSummary}
              composerOptions={composerOptions}
              composerOptionsSupported={composerOptionsSupported}
              updateComposerOptions={updateComposerOptions}
            />
          </div>
        );
        break;
      default:
        body = renderExternalPage({ page, ref: handleRefFor(page.id), onClose: dismissTop });
        break;
    }

    return (
      <MenuPageChromeContext.Provider key={page.id} value={chrome}>
        <div className="flex flex-1 flex-col min-h-0 min-w-0">
            <MenuSheetHeader
              eyebrow={
                isMain
                  ? `${branchOrWorkspace || t.currentWorkspaceFallback} · ${workspaceLabel}`
                  : displayTitle || t.unnamedChat
              }
              title={isMain ? displayTitle || t.unnamedChat : menuPageTitle(page.kind, t)}
              labelledBy={`thread-menu-title-${page.id}`}
              leading={chrome.leading}
              onLeading={closeTop}
              onClose={closeTop}
              trailing={trailingByPage[page.id] ?? null}
              showHandle={!wide}
            />
          {body}
        </div>
      </MenuPageChromeContext.Provider>
    );
  };

  const pages = stack.map((page) => ({ id: page.id, node: renderPageNode(page) }));
  const labelledBy = `thread-menu-title-${topPage.id}`;

  return (
    <>
      {surface === 'drawer' && (
        // 卡片 class 必须稳定（固定 panel），否则切页时 slide-up 入场动画会重播
        <SheetFrame
          onRequestClose={closeTop}
          labelledBy={labelledBy}
          {...threadMenuDrawerFrameProps(topPage.kind)}
          closeOnEscape={false}
        >
          <MenuStackView pages={pages} activeId={topPage.id} size={size} />
        </SheetFrame>
      )}

      {surface === 'popover' && (
        <div className="menu-popover-layer" role="presentation" onMouseDown={closeTop}>
          <div
            ref={desktopPanelRef}
            className="menu-popover"
            role="dialog"
            aria-modal="true"
            aria-labelledby={labelledBy}
            tabIndex={-1}
            style={popoverStyle}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <MenuStackView pages={pages} activeId={topPage.id} size="menu" />
          </div>
        </div>
      )}

      {surface === 'side-panel' && (
        <div className="menu-side-layer" role="presentation" onMouseDown={closeTop}>
          <div
            ref={desktopPanelRef}
            className="menu-side-panel"
            role="dialog"
            aria-modal="true"
            aria-labelledby={labelledBy}
            tabIndex={-1}
            onMouseDown={(event) => event.stopPropagation()}
          >
            <MenuStackView pages={pages} activeId={topPage.id} size="panel" fillParent />
          </div>
        </div>
      )}
    </>
  );
});
