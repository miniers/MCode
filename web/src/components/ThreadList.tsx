import { SheetFrame } from './sheet/SheetFrame';
// 移动首页会话列表：按宿主 section/orderKey 投影，交互动作同时提供可见按钮。

import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal, flushSync } from 'react-dom';
import type { RemoteProvider, RemoteThreadSummary } from '../types/contract';
import { providerDisplayName } from '../utils/modelLabel';
import { useRemote } from '../context/RemoteContext';
import { useRemoteCall } from '../context/useRemoteCall';
import { formatHitCount, MESSAGE_SEARCH_LIMIT, searchMessages, type RemoteMessageSearchHit } from '../context/remoteMessageSearchApi';
import { isThreadBusy } from '../context/remoteGuards';
import { dampOffset, SWIPE_OPEN_THRESHOLD } from '../hooks/threadSwipe';
import { haptic, shouldHapticOnCross } from '../utils/haptic';
import '../styles/mobile-press.css';
import { useSheetDrag } from '../hooks/useSheetDrag';
import {
  ArchiveBoxIcon,
  CheckCircleIcon,
  ChevronDownIcon,
  ClockIcon,
  EllipsisHorizontalIcon,
  ExclamationTriangleIcon,
  MessageIcon,
  PinIcon,
  PlusIcon,
  SearchIcon,
  XMarkIcon
} from './Icons';
import { useAttentionInbox } from '../context/remoteAttentionApi';
import { useOpenDecisionCount } from '../hooks/useOpenDecisionCount';
import {
  stewardActionErrorText,
  useRemoteStewardApi
} from '../context/remoteStewardApi';
import {
  threadRowStatus,
  threadRowStatusAriaLabel,
  type ThreadRowStatus
} from '../utils/threadRowStatus';
import { stewardAvatarText, stewardLabel } from '../utils/stewardIdentity';
import { resolveStewardOpenProjectID, shouldShowStewardRow } from '../utils/stewardEntry';
import { chatsProject, pickableProjects } from '../utils/builtinProjects';
import { useRemoteSettingsApi } from '../context/remoteSettingsApi';
import { visibleFilterChips, type ThreadFilter } from '../utils/homeFilterChips';
import { readHomeQuery, shouldCollapseOnBlur, writeHomeQuery } from '../utils/homeSearch';
import { threadListTargetIndex } from './threadListKeys';
import { recallThreadListWindow, rememberThreadListWindow } from './threadListWindow';
import { msg } from '../i18n/index';
import { useMessages } from '../i18n/LanguageProvider';
import { commonMessages } from '../i18n/messages/common';
import { threadListMessages } from '../i18n/messages/threadList';

// 归档提示条的停留时间。
const ARCHIVE_NOTICE_TIMEOUT_MS = 8000;

// 活跃会话默认先显示 5 条；列表滚到接近底部时自动再追加 10 条，直到全部展开（不再提供「收起」）。
const ACTIVE_PAGE_STEP = 10;
// 已休眠会话的本地分页步长，与服务端分页互不干扰。
const DORMANT_PAGE_STEP = 25;

export function threadRowSurfaceClass(isSelected?: boolean): string {
  return isSelected
    ? 'bg-screen bg-[linear-gradient(var(--mc-overlay-selected),var(--mc-overlay-selected))]'
    : 'bg-screen';
}

interface ThreadListProps {
  selectedThreadID?: string | null;
  headerActionsSlot?: HTMLElement | null;
  headerLeadingSlot?: HTMLElement | null;
  projectID: string | null;
  onSelectThread: (thread: RemoteThreadSummary) => void;
  onCreateDraft: (projectID: string) => void;
}

interface ThreadRowProps {
  tabStop: boolean;
  isSelected?: boolean;
  thread: RemoteThreadSummary;
  providers?: RemoteProvider[];
  projectName?: string;
  projectScoped: boolean;
  onOpen: (thread: RemoteThreadSummary) => void;
  onMenu: (thread: RemoteThreadSummary) => void;
  onDormant: (thread: RemoteThreadSummary) => void;
  showTrailingDivider?: boolean;
  isOpen: boolean;
  onSwipeOpen: (threadID: string) => void;
  onClose: () => void;
}

interface DormantThreadRowProps {
  tabStop: boolean;
  isSelected?: boolean;
  thread: RemoteThreadSummary;
  projectName?: string;
  onOpen: (thread: RemoteThreadSummary) => void;
  onMenu: (thread: RemoteThreadSummary) => void;
  onDormant: (thread: RemoteThreadSummary) => void;
  showTrailingDivider?: boolean;
  isOpen: boolean;
  onSwipeOpen: (threadID: string) => void;
  onClose: () => void;
}

function getThreadStatus(
  thread: RemoteThreadSummary,
  t = msg(threadListMessages)
): { label: string; className: string } | null {
  if (thread.attention === 'approval') {
    return { label: t.statusApproval, className: 'text-warning font-medium' };
  }
  if (thread.attention === 'input') {
    return { label: t.statusInput, className: 'text-[#4f46e5] dark:text-[#a5b4fc] font-medium' };
  }
  if (thread.attention === 'failed') {
    return { label: t.statusFailed, className: 'text-danger font-medium' };
  }
  if (isThreadBusy(thread)) {
    return { label: t.statusRunning, className: 'text-[#0284c7] dark:text-[#38bdf8] font-medium' };
  }
  return null;
}

// 行尾单一状态位：外观照桌面端 renderSidebarStatusSlot（internal/ui/sidebar.go:1024）——
// 待审批=警示色圆点、等待后台任务=主色时钟加「后台 N」、未读=主色圆点、置顶=图钉、
// 最近活动=相对时间文本，同一时刻只出一个。
// 读屏文字由行的 aria-label 兜住（threadRowStatusAriaLabel 列出全部状态），这里对读屏隐藏。
function ThreadRowStatusSlot({ status }: { status: ThreadRowStatus }) {
  const t = useMessages(threadListMessages);
  if (status.kind === 'pending') {
    return <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-warning" aria-hidden="true" />;
  }
  if (status.kind === 'waiting') {
    return (
      <span
        className="inline-flex shrink-0 items-center gap-0.5 text-label tabular-nums text-[var(--primary)]"
        aria-hidden="true"
      >
        <ClockIcon className="h-3 w-3 shrink-0" />
        {status.count === 1 ? t.backgroundSingle : t.backgroundCount(status.count)}
      </span>
    );
  }
  if (status.kind === 'unread') {
    return <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-primary" aria-hidden="true" />;
  }
  if (status.kind === 'pinned') {
    return <PinIcon className="h-3 w-3 shrink-0 text-muted" aria-hidden="true" />;
  }
  if (status.kind === 'activity') {
    return <span className="shrink-0 text-label text-muted tabular-nums">{status.text}</span>;
  }
  return null;
}

function sameDay(first: Date, second: Date): boolean {
  return first.getFullYear() === second.getFullYear() &&
    first.getMonth() === second.getMonth() &&
    first.getDate() === second.getDate();
}

function activeDateLabel(value: string, t = msg(threadListMessages)): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return t.dateRecent;
  const now = new Date();
  if (sameDay(date, now)) return t.dateToday;
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (sameDay(date, yesterday)) return t.dateYesterday;
  return t.dateMonthDay(date.getMonth() + 1, date.getDate());
}

// threadActivityTime 返回会话行排序用的“用户活跃时间”时间戳：用户最后一次主动发消息的时间
// （lastUserMessageAt），缺失或无法解析时回退到 updatedAt。助手回复、改名等只动 updatedAt 的
// 操作不会把会话顶到前面。
function threadActivityTime(thread: RemoteThreadSummary): number {
  const raw = thread.lastUserMessageAt ?? thread.updatedAt;
  const at = raw ? Date.parse(raw) : Number.NaN;
  return Number.isNaN(at) ? 0 : at;
}

// sortByActivityDesc 按用户活跃时间倒序排列；时间相同保持传入顺序（稳定排序）。
function sortByActivityDesc(threads: RemoteThreadSummary[]): RemoteThreadSummary[] {
  return threads.sort((first, second) => threadActivityTime(second) - threadActivityTime(first));
}

function isAttention(thread: RemoteThreadSummary): boolean {
  return thread.attention === 'approval' || thread.attention === 'input';
}

function matchesFilter(thread: RemoteThreadSummary, filter: ThreadFilter): boolean {
  if (filter === 'attention') return isAttention(thread);
  if (filter === 'running') return isThreadBusy(thread);
  if (filter === 'failed') return thread.attention === 'failed';
  if (filter === 'dormant') return thread.isDormant;
  return true;
}

function handleThreadRowKey(event: React.KeyboardEvent<HTMLElement>, onMenu: () => void): boolean {
  if (event.target !== event.currentTarget || event.nativeEvent.isComposing || event.ctrlKey || event.metaKey || event.altKey) return false;
  if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
    event.preventDefault();
    onMenu();
    return true;
  }
  const list = event.currentTarget.closest('.thread-list');
  const rows = Array.from(list?.querySelectorAll<HTMLElement>('[data-thread-row]') ?? []);
  const target = threadListTargetIndex(event.key, rows.indexOf(event.currentTarget), rows.length);
  if (target === null) return false;
  event.preventDefault();
  rows[target]?.focus();
  return true;
}

function ThreadMenuButton({ onClick }: { onClick: () => void }) {
  const t = useMessages(threadListMessages);
  return (
    <button
      type="button"
      aria-label={t.chatActions}
      className="absolute right-0 top-0 z-10 grid h-11 w-11 place-items-center [@media(hover:hover)]:hidden"
      onPointerDown={(event) => event.stopPropagation()}
      onPointerMove={(event) => event.stopPropagation()}
      onPointerUp={(event) => event.stopPropagation()}
      onPointerCancel={(event) => event.stopPropagation()}
      onContextMenu={(event) => event.stopPropagation()}
      onKeyDown={(event) => event.stopPropagation()}
      onClick={(event) => { event.stopPropagation(); onClick(); }}
    >
      <EllipsisHorizontalIcon className="h-4 w-4" />
    </button>
  );
}

// 行组件加 React.memo：列表刷新时未变化的会话在 mergeThreadSummary 里保持原引用，行本身不必重渲染。
const ArchivedThreadRow = React.memo(function ArchivedThreadRow({
  tabStop,
  isSelected,
  thread,
  projectName,
  onOpen,
  onMenu,
  showTrailingDivider = true
}: {
  tabStop: boolean;
  isSelected?: boolean;
  thread: RemoteThreadSummary;
  projectName?: string;
  onOpen: (thread: RemoteThreadSummary) => void;
  onMenu: (thread: RemoteThreadSummary) => void;
  showTrailingDivider?: boolean;
}) {
  const t = useMessages(threadListMessages);
  const rowStatus = threadRowStatus(thread);
  const rowStatusLabel = threadRowStatusAriaLabel(thread);
  const displayTitle = thread.title || t.untitledChat;
  return (
    <div className="thread-row-wrap">
      <div className={`relative z-10 flex min-h-[52px] items-center gap-2 ${threadRowSurfaceClass(isSelected)} gutter-x`}>
        <button
          type="button"
          data-thread-row={thread.id}
          tabIndex={tabStop ? 0 : -1}
          onKeyDown={(event) => handleThreadRowKey(event, () => onMenu(thread))}
          aria-current={isSelected ? 'true' : undefined}
          aria-label={t.openArchivedChatAria(displayTitle, rowStatusLabel)}
          className="flex min-w-0 flex-1 items-center gap-2 py-2 text-left"
          onClick={() => onOpen(thread)}
        >
          {projectName && (
            <span className="truncate text-footnote text-muted opacity-40 shrink-0 max-w-[100px]">{projectName}</span>
          )}
          <span className="truncate text-footnote text-muted font-normal flex-1">{displayTitle}</span>
          <ThreadRowStatusSlot status={rowStatus} />
        </button>
        <button type="button" className="icon-button" onClick={() => onMenu(thread)} aria-label={t.moreActions} title={t.more}>
          <EllipsisHorizontalIcon className="h-4 w-4" />
        </button>
      </div>
      {showTrailingDivider && <div className="gutter-ml h-px bg-border-subtle" />}
    </div>
  );
});

function ThreadSectionHeading({ title }: { title: string }) {
  return (
    <div className="flex items-center gap-2.5 gutter-x pt-4 pb-1 text-label font-medium text-muted">
      <span className="shrink-0">{title}</span>
      <span className="h-px flex-1 bg-border-subtle" aria-hidden="true" />
    </div>
  );
}

// 跳转目标可能还没加载到列表里（搜索结果、自动化运行记录等，甚至属于其它项目）：
// App 只用 id 路由，这里补一份最小摘要占位，避免为了跳转先去拉全量列表。
function threadSummaryStub(
  threadID: string,
  projectID: string,
  title: string,
  updatedAt: string
): RemoteThreadSummary {
  return {
    id: threadID,
    projectID,
    title,
    provider: '',
    model: null,
    effort: null,
    isRunning: false,
    isArchived: false,
    isPinned: false,
    isDormant: false,
    hasUnread: false,
    attention: '',
    lastActivityText: null,
    section: '',
    orderKey: '',
    updatedAt,
    lastStatus: null,
    hasPendingRequest: false,
    taskID: null,
    goalID: null,
    runtimeMode: 'supervised',
    interactionMode: 'build',
    fastMode: false,
    worktreeRequested: false,
    swarmEnabled: false,
    swarmPairID: null,
    swarmBeesProvider: null,
    swarmBeesModel: null,
    swarmBeesEffort: null,
    isProvisional: true
  };
}

function messageHitThreadStub(hit: RemoteMessageSearchHit, projectID: string): RemoteThreadSummary {
  return threadSummaryStub(hit.threadID, projectID, hit.threadTitle, hit.createdAt);
}

// 总管固定行：放在列表最上面，点了打开总管主会话。
// 行上没有归档 / 置顶等会话操作（桌面端的总管行同样只是一行入口），徽标口径同 internal/ui/sidebar_steward.go：
// 显示未答决策与待处理事项数。只有在存在可用总管入口且宿主声明 steward.open 时才会挂载，不会多出轮询。
const StewardFixedRow = React.memo(function StewardFixedRow({
  projectID,
  label,
  avatar,
  opening,
  running,
  onOpen
}: {
  projectID: string | null;
  label: string;
  avatar: string;
  /** 正在打开总管会话：按钮禁用并转圈。 */
  opening: boolean;
  /** 总管会话正在回复：只转圈，仍允许点开。 */
  running: boolean;
  onOpen: () => void;
}) {
  const t = useMessages(threadListMessages);
  const busy = opening || running;
  const openLabel = opening
    ? t.openingSteward
    : running
      ? t.openStewardReplying
      : t.openSteward;
  const { unresolvedCount } = useAttentionInbox(projectID);
  const decisionCount = useOpenDecisionCount();
  return (
    <section className="gutter-x pt-2 pb-1" aria-label={t.stewardLabel}>
      <div className="flex min-h-[52px] w-full min-w-0 items-center gap-1">
        <button
          type="button"
          onClick={onOpen}
          disabled={opening}
          aria-label={openLabel}
          className="flex min-h-[44px] min-w-0 flex-1 items-center gap-2 rounded-lg py-1.5 text-left transition-colors hover:bg-row-hover disabled:opacity-50"
        >
          <span
            className="grid h-8 w-8 shrink-0 place-items-center rounded-full bg-primary text-micro font-bold text-white"
            aria-hidden="true"
          >
            {busy ? <span className="loading-spinner loading-spinner--small" /> : avatar}
          </span>
          <span className="min-w-0 flex-1 truncate text-footnote font-medium text-foreground">{label}</span>
          {decisionCount !== null && decisionCount > 0 && (
            <span
              className="shrink-0 rounded-full bg-danger px-1.5 text-mc-caption font-semibold leading-[18px] text-white"
              aria-label={t.openDecisionsAria(decisionCount)}
            >
              {decisionCount > 99 ? '99+' : decisionCount}
            </span>
          )}
          {unresolvedCount > 0 && (
            <span
              className="shrink-0 rounded-full bg-danger px-1.5 text-mc-caption font-semibold leading-[18px] text-white"
              aria-label={t.unresolvedAttentionAria(unresolvedCount)}
            >
              {unresolvedCount > 99 ? '99+' : unresolvedCount}
            </span>
          )}
        </button>
      </div>
    </section>
  );
});

// 消息正文片段里把命中的关键词标出来（不区分大小写，逐段拼接不重排原文）。
function MessageHitSnippet({ text, needle }: { text: string; needle: string }) {
  const target = needle.toLowerCase();
  const lower = text.toLowerCase();
  if (!target) return <>{text}</>;
  const parts: React.ReactNode[] = [];
  let cursor = 0;
  let index = lower.indexOf(target);
  while (index >= 0) {
    if (index > cursor) parts.push(text.slice(cursor, index));
    parts.push(
      <mark key={`m-${index}`} className="rounded bg-[var(--user-bubble)] px-0.5 text-[var(--foreground)]">
        {text.slice(index, index + target.length)}
      </mark>
    );
    cursor = index + target.length;
    index = lower.indexOf(target, cursor);
  }
  if (cursor < text.length) parts.push(text.slice(cursor));
  return <>{parts}</>;
}

const ThreadRow = React.memo(function ThreadRow({
  tabStop,
  isSelected,
  thread,
  providers,
  projectName,
  onOpen,
  onMenu,
  onDormant,
  showTrailingDivider = true,
  isOpen,
  onSwipeOpen,
  onClose
}: ThreadRowProps) {
  const [offset, setOffset] = useState(0);
  const [isDragging, setIsDragging] = useState(false);
  // offset 是渲染状态，pointermove 需要同步的上一帧值来判断是否刚越过吸附阈值。
  const offsetRef = useRef(0);
  const pointerStartRef = useRef<{ x: number; y: number } | null>(null);
  const longPressTimerRef = useRef<number | null>(null);
  const longPressTriggeredRef = useRef(false);
  const suppressNextClickRef = useRef(false);

  const clearLongPress = () => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  };

  useEffect(() => clearLongPress, []);

  useEffect(() => {
    offsetRef.current = offset;
  }, [offset]);

  useEffect(() => {
    if (!isOpen) {
      setOffset(0);
    } else {
      setOffset(-84);
    }
  }, [isOpen]);

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    suppressNextClickRef.current = false;
    pointerStartRef.current = { x: event.clientX, y: event.clientY };
    longPressTriggeredRef.current = false;
    setIsDragging(false);
    clearLongPress();
    longPressTimerRef.current = window.setTimeout(() => {
      longPressTriggeredRef.current = true;
      onMenu(thread);
    }, 520);
  };

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const start = pointerStartRef.current;
    if (!start) return;
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (Math.abs(dy) > 12 && Math.abs(dy) > Math.abs(dx)) {
      clearLongPress();
      return;
    }
    if (Math.abs(dx) > 6) {
      clearLongPress();
      setIsDragging(true);
      const baseOffset = isOpen ? -84 : 0;
      const nextOffset = dampOffset(baseOffset + dx);
      // 越过吸附阈值的那一下打一次触感；退回阈值内再越过才算新的一次。
      if (shouldHapticOnCross(offsetRef.current, nextOffset, -SWIPE_OPEN_THRESHOLD)) {
        haptic('light');
      }
      offsetRef.current = nextOffset;
      setOffset(nextOffset);
    }
  };

  const handlePointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    clearLongPress();
    const start = pointerStartRef.current;
    pointerStartRef.current = null;
    setIsDragging(false);

    if (!start) return;
    suppressNextClickRef.current = true;
    const dx = event.clientX - start.x;
    const wasDrag = Math.abs(dx) > 6;

    if (isOpen) {
      if (dx > 20) {
        setOffset(0);
        onClose();
      } else if (!wasDrag && !longPressTriggeredRef.current) {
        setOffset(0);
        onClose();
      } else {
        setOffset(-84);
      }
    } else {
      if (offset <= -SWIPE_OPEN_THRESHOLD) {
        setOffset(-84);
        onSwipeOpen(thread.id);
      } else {
        setOffset(0);
        onClose();
        if (!wasDrag && !longPressTriggeredRef.current) {
          onOpen(thread);
        }
      }
    }
  };

  const handlePointerCancel = () => {
    clearLongPress();
    pointerStartRef.current = null;
    setIsDragging(false);
    setOffset(isOpen ? -84 : 0);
  };

  const t = useMessages(threadListMessages);
  const status = getThreadStatus(thread, t);
  const rowStatus = threadRowStatus(thread);
  const rowStatusLabel = threadRowStatusAriaLabel(thread);
  const branch = (thread as { branch?: string }).branch;
  const modelOrProvider = thread.model || providerDisplayName(providers, thread.provider);
  const hasLine3 = Boolean(branch || modelOrProvider || thread.taskID || thread.goalID);
  const displayTitle = thread.title || t.untitledChat;

  return (
    <div className="thread-row-wrap">
      <button
        type="button"
        aria-label={thread.isDormant ? t.undormantAction : t.dormantAction}
        className={`absolute top-0 right-0 bottom-px z-0 flex w-[84px] items-center justify-center gap-1.5 text-xs font-semibold active:opacity-90 transition-opacity ${
          thread.isDormant
            ? 'bg-amber-500/20 text-amber-600 dark:text-amber-400 border-l border-amber-500/30'
            : 'bg-primary text-white'
        }`}
        onClick={(event) => {
          event.stopPropagation();
          onClose();
          onDormant(thread);
        }}
      >
        <CheckCircleIcon className="h-4 w-4" />
        <span>{thread.isDormant ? t.undormantAction : t.dormantAction}</span>
      </button>
      <div
        className={`relative z-10 min-h-[76px] ${threadRowSurfaceClass(isSelected)} transition-colors hover:bg-row-hover active:bg-row-hover touch-pan-y${isDragging ? ' thread-row--dragging' : ''}`}
        style={{
          transform: `translateX(${offset}px)`,
          transition: isDragging ? 'none' : 'transform 280ms cubic-bezier(.22,1,.36,1)'
        }}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onPointerCancel={handlePointerCancel}
        onContextMenu={(event) => {
          event.preventDefault();
          onMenu(thread);
        }}
      >
        <button
          type="button"
          data-thread-row={thread.id}
          tabIndex={tabStop ? 0 : -1}
          aria-label={t.openChatAria(displayTitle, rowStatusLabel)}
          aria-current={isSelected ? 'true' : undefined}
          className="block w-full min-h-[76px] bg-transparent gutter-x py-2.5 [@media(hover:none)]:pr-11 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--primary)]"
          onClick={() => {
            if (suppressNextClickRef.current) {
              suppressNextClickRef.current = false;
              return;
            }
            if (isOpen) {
              setOffset(0);
              onClose();
            } else {
              onOpen(thread);
            }
          }}
          onKeyDown={(event) => {
            if (event.target !== event.currentTarget || handleThreadRowKey(event, () => onMenu(thread))) return;
            if (event.nativeEvent.isComposing || event.ctrlKey || event.metaKey || event.altKey) return;
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              if (isOpen) {
                setOffset(0);
                onClose();
              } else {
                onOpen(thread);
              }
            }
          }}
        >
          {/* Line 1: 左侧项目名 + 行首状态（运行中/待授权/待回答/失败，对应桌面端的行首图标位）；
              行尾只保留 threadRowStatus 选出的一个状态位：待审批 > 未读 > 置顶 > 最近活动。 */}
          <span className="flex items-center justify-between gap-2 min-w-0">
            <span className="flex items-center gap-1.5 min-w-0 flex-1">
              <span className="truncate text-footnote text-muted font-normal">
                {projectName || t.chatFallback}
              </span>
              {status && (
                <span className={`shrink-0 text-label tabular-nums ${status.className}`}>
                  {status.label}
                </span>
              )}
            </span>
            <span className="flex shrink-0 items-center gap-1.5">
              <ThreadRowStatusSlot status={rowStatus} />
            </span>
          </span>

          {/* Line 2: title (16/23, medium, max 2 lines) */}
          <span className="mt-1 block text-body font-medium text-foreground line-clamp-2 text-left">
            {displayTitle}
          </span>

          {/* Line 3: model/provider and task/goal badges, branch in monospace */}
          {hasLine3 && (
            <span className="mt-1 flex flex-wrap items-center gap-2 text-label text-muted">
              {branch && (
                <span className="font-mono text-label text-muted">{branch}</span>
              )}
              {branch && modelOrProvider && <span aria-hidden="true">·</span>}
              {modelOrProvider && (
                <span>{modelOrProvider}</span>
              )}
              {thread.taskID && (
                <span className="rounded bg-subtle-strong px-1.5 py-0.5 text-micro font-medium text-muted">
                  {t.taskBadge}
                </span>
              )}
              {thread.goalID && (
                <span className="rounded bg-subtle-strong px-1.5 py-0.5 text-micro font-medium text-muted">
                  {t.goalBadge}
                </span>
              )}
            </span>
          )}
        </button>
        <ThreadMenuButton onClick={() => onMenu(thread)} />
      </div>
      {showTrailingDivider && (
        <div className="gutter-ml h-px bg-border-subtle" />
      )}
    </div>
  );
});

const DormantThreadRow = React.memo(function DormantThreadRow({
  tabStop,
  isSelected,
  thread,
  projectName,
  onOpen,
  onMenu,
  onDormant,
  showTrailingDivider = true,
  isOpen,
  onSwipeOpen,
  onClose
}: DormantThreadRowProps) {
  const [offset, setOffset] = useState(0);
  const [isDragging, setIsDragging] = useState(false);
  // offset 是渲染状态，pointermove 需要同步的上一帧值来判断是否刚越过吸附阈值。
  const offsetRef = useRef(0);
  const pointerStartRef = useRef<{ x: number; y: number } | null>(null);
  const longPressTimerRef = useRef<number | null>(null);
  const longPressTriggeredRef = useRef(false);
  const suppressNextClickRef = useRef(false);

  const clearLongPress = () => {
    if (longPressTimerRef.current !== null) {
      window.clearTimeout(longPressTimerRef.current);
      longPressTimerRef.current = null;
    }
  };

  useEffect(() => clearLongPress, []);

  useEffect(() => {
    offsetRef.current = offset;
  }, [offset]);

  useEffect(() => {
    if (!isOpen) {
      setOffset(0);
    } else {
      setOffset(-84);
    }
  }, [isOpen]);

  const handlePointerDown = (event: React.PointerEvent<HTMLDivElement>) => {
    if (event.pointerType === 'mouse' && event.button !== 0) return;
    suppressNextClickRef.current = false;
    pointerStartRef.current = { x: event.clientX, y: event.clientY };
    longPressTriggeredRef.current = false;
    setIsDragging(false);
    clearLongPress();
    longPressTimerRef.current = window.setTimeout(() => {
      longPressTriggeredRef.current = true;
      onMenu(thread);
    }, 520);
  };

  const handlePointerMove = (event: React.PointerEvent<HTMLDivElement>) => {
    const start = pointerStartRef.current;
    if (!start) return;
    const dx = event.clientX - start.x;
    const dy = event.clientY - start.y;
    if (Math.abs(dy) > 12 && Math.abs(dy) > Math.abs(dx)) {
      clearLongPress();
      return;
    }
    if (Math.abs(dx) > 6) {
      clearLongPress();
      setIsDragging(true);
      const baseOffset = isOpen ? -84 : 0;
      const nextOffset = dampOffset(baseOffset + dx);
      // 越过吸附阈值的那一下打一次触感；退回阈值内再越过才算新的一次。
      if (shouldHapticOnCross(offsetRef.current, nextOffset, -SWIPE_OPEN_THRESHOLD)) {
        haptic('light');
      }
      offsetRef.current = nextOffset;
      setOffset(nextOffset);
    }
  };

  const handlePointerUp = (event: React.PointerEvent<HTMLDivElement>) => {
    clearLongPress();
    const start = pointerStartRef.current;
    pointerStartRef.current = null;
    setIsDragging(false);

    if (!start) return;
    suppressNextClickRef.current = true;
    const dx = event.clientX - start.x;
    const wasDrag = Math.abs(dx) > 6;

    if (isOpen) {
      if (dx > 20) {
        setOffset(0);
        onClose();
      } else if (!wasDrag && !longPressTriggeredRef.current) {
        setOffset(0);
        onClose();
      } else {
        setOffset(-84);
      }
    } else {
      if (offset <= -SWIPE_OPEN_THRESHOLD) {
        setOffset(-84);
        onSwipeOpen(thread.id);
      } else {
        setOffset(0);
        onClose();
        if (!wasDrag && !longPressTriggeredRef.current) {
          onOpen(thread);
        }
      }
    }
  };

  const handlePointerCancel = () => {
    clearLongPress();
    pointerStartRef.current = null;
    setIsDragging(false);
    setOffset(isOpen ? -84 : 0);
  };

  const t = useMessages(threadListMessages);
  const rowStatus = threadRowStatus(thread);
  const rowStatusLabel = threadRowStatusAriaLabel(thread);
  const displayTitle = thread.title || t.untitledChat;

  return (
    <div className="thread-row-wrap">
      <button
        type="button"
        aria-label={t.undormantAction}
        className="absolute top-0 right-0 bottom-px z-0 flex w-[84px] items-center justify-center gap-1.5 bg-amber-500/20 text-amber-600 dark:text-amber-400 border-l border-amber-500/30 text-xs font-semibold active:opacity-90 transition-opacity"
        onClick={(event) => {
          event.stopPropagation();
          onClose();
          onDormant(thread);
        }}
      >
        <CheckCircleIcon className="h-4 w-4" />
        <span>{t.undormantAction}</span>
      </button>
      <div
        className={`relative z-10 h-[44px] min-h-[44px] ${threadRowSurfaceClass(isSelected)} transition-colors hover:bg-row-hover active:bg-row-hover touch-pan-y${isDragging ? ' thread-row--dragging' : ''}`}
        style={{
          transform: `translateX(${offset}px)`,
          transition: isDragging ? 'none' : 'transform 280ms cubic-bezier(.22,1,.36,1)'
        }}
        onPointerDown={handlePointerDown}
        onPointerMove={handlePointerMove}
        onPointerUp={handlePointerUp}
        onPointerCancel={handlePointerCancel}
        onContextMenu={(event) => {
          event.preventDefault();
          onMenu(thread);
        }}
      >
        <button
          type="button"
          data-thread-row={thread.id}
          tabIndex={tabStop ? 0 : -1}
          aria-label={t.openDormantChatAria(displayTitle, rowStatusLabel)}
          aria-current={isSelected ? 'true' : undefined}
          className="flex h-full w-full min-h-[44px] items-center justify-between gap-2 bg-transparent gutter-x [@media(hover:none)]:pr-11 text-left focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-[var(--primary)]"
          onClick={() => {
            if (suppressNextClickRef.current) {
              suppressNextClickRef.current = false;
              return;
            }
            if (isOpen) {
              setOffset(0);
              onClose();
            } else {
              onOpen(thread);
            }
          }}
          onKeyDown={(event) => {
            if (event.target !== event.currentTarget || handleThreadRowKey(event, () => onMenu(thread))) return;
            if (event.nativeEvent.isComposing || event.ctrlKey || event.metaKey || event.altKey) return;
            if (event.key === 'Enter' || event.key === ' ') {
              event.preventDefault();
              if (isOpen) {
                setOffset(0);
                onClose();
              } else {
                onOpen(thread);
              }
            }
          }}
        >
          <span className="flex min-w-0 flex-1 items-center gap-2">
            {projectName && (
              <span className="truncate text-footnote text-muted opacity-40 shrink-0 max-w-[100px]">
                {projectName}
              </span>
            )}
            <span className="truncate text-footnote text-muted font-normal flex-1">
              {displayTitle}
            </span>
          </span>
          <span className="ml-2 flex shrink-0 items-center gap-1.5">
            <ThreadRowStatusSlot status={rowStatus} />
          </span>
        </button>
        <ThreadMenuButton onClick={() => onMenu(thread)} />
      </div>
      {showTrailingDivider && (
        <div className="gutter-ml h-px bg-border-subtle" />
      )}
    </div>
  );
});

function FilterChip({
  label,
  count,
  selected,
  onClick,
  tone = ''
}: {
  label: string;
  count?: number;
  selected: boolean;
  onClick: () => void;
  tone?: string;
}) {
  return (
    <button
      type="button"
      aria-pressed={selected}
      onClick={onClick}
      className={`filter-chip ${selected ? 'filter-chip--active' : ''} ${tone}`}
    >
      <span>{label}</span>
      {count !== undefined && <span className="filter-chip__count">{count}</span>}
    </button>
  );
}

function HomeMoreMenu({
  filter,
  onFilterChange
}: {
  filter: ThreadFilter;
  onFilterChange: (filter: ThreadFilter) => void;
}) {
  const t = useMessages(threadListMessages);
  const [open, setOpen] = useState(false);
  const containerRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const handlePointerDown = (event: PointerEvent) => {
      if (!containerRef.current?.contains(event.target as Node)) setOpen(false);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key === 'Escape') setOpen(false);
    };
    document.addEventListener('pointerdown', handlePointerDown);
    document.addEventListener('keydown', handleKeyDown);
    return () => {
      document.removeEventListener('pointerdown', handlePointerDown);
      document.removeEventListener('keydown', handleKeyDown);
    };
  }, [open]);

  return (
    <div ref={containerRef} className="relative">
      <button type="button" className="icon-button relative" aria-label={t.more} title={t.more} aria-haspopup="menu" aria-expanded={open} onClick={() => setOpen((value) => !value)}>
        <EllipsisHorizontalIcon className="h-4 w-4" />
      </button>
      {open && (
        <div className="scope-menu scope-menu--end animate-fadeIn" role="menu">
          <button type="button" className="scope-menu__item" role="menuitemradio" aria-checked={filter === 'archived'} onClick={() => { setOpen(false); onFilterChange(filter === 'archived' ? 'all' : 'archived'); }}>
            <span className="scope-menu__title">{t.filterArchived}</span>
            {filter === 'archived' && <span className="scope-menu__check">✓</span>}
          </button>
        </div>
      )}
    </div>
  );
}

// 底部哨兵：滚到距列表底部约 200px 时自动加载下一页。
// 内容不够长、哨兵仍停在视口内时，revision 变化会重建观察器继续触发下一页；
// 若同一 revision 下反复触发（服务端没有返回新数据），最多重试 SENTINEL_MAX_RETRY 次后停手，避免空转。
const SENTINEL_ROOT_MARGIN = '0px 0px 200px 0px';
const SENTINEL_MAX_RETRY = 3;

interface LoadMoreSentinelProps {
  rootRef: React.RefObject<HTMLDivElement | null>;
  revision: number;
  loading?: boolean;
  onVisible: () => void;
}

const LoadMoreSentinel: React.FC<LoadMoreSentinelProps> = ({
  rootRef,
  revision,
  loading = false,
  onVisible
}) => {
  const t = useMessages(threadListMessages);
  const sentinelRef = useRef<HTMLDivElement | null>(null);
  const onVisibleRef = useRef(onVisible);
  onVisibleRef.current = onVisible;
  const retryRef = useRef(0);

  // 列表内容变长即视为一次有效加载，重置重试计数。
  useEffect(() => {
    retryRef.current = 0;
  }, [revision]);

  useEffect(() => {
    const element = sentinelRef.current;
    if (!element || loading || typeof IntersectionObserver === 'undefined') return;
    const observer = new IntersectionObserver(
      (entries) => {
        if (!entries.some((entry) => entry.isIntersecting)) return;
        if (retryRef.current >= SENTINEL_MAX_RETRY) return;
        retryRef.current += 1;
        onVisibleRef.current();
      },
      { root: rootRef.current ?? null, rootMargin: SENTINEL_ROOT_MARGIN }
    );
    observer.observe(element);
    return () => observer.disconnect();
  }, [loading, revision, rootRef]);

  return (
    <div
      ref={sentinelRef}
      className="gutter-x flex items-center justify-center gap-2 py-3 text-xs text-muted"
      aria-live="polite"
    >
      {loading && (
        <>
          <span className="loading-spinner loading-spinner--small" />
          <span>{t.loadingMore}</span>
        </>
      )}
    </div>
  );
};

const HomeSearch: React.FC<{
  query: string;
  onQueryChange: (query: string) => void;
  listScrollRef: React.RefObject<HTMLDivElement>;
  header: Element;
}> = ({ query, onQueryChange, listScrollRef, header }) => {
  const t = useMessages(threadListMessages);
  const [expanded, setExpanded] = useState(() => query.trim() !== '');
  const [position, setPosition] = useState({ left: 0, right: 0 });
  const buttonRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);

  useLayoutEffect(() => {
    if (!expanded) return;
    const updatePosition = () => {
      const button = buttonRef.current;
      if (!button) return;
      setPosition({
        left: button.getBoundingClientRect().left - header.getBoundingClientRect().left,
        right: parseFloat(window.getComputedStyle(header).paddingRight) || 0
      });
    };
    updatePosition();
    window.addEventListener('resize', updatePosition);
    // 顶栏宽度变化（侧栏拖拽、窗口分屏）时 resize 不一定触发，顶栏与锚点父容器的尺寸变化都要重算。
    const observer = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(updatePosition) : null;
    if (observer) {
      observer.observe(header);
      const anchor = buttonRef.current?.parentElement;
      if (anchor) observer.observe(anchor);
    }
    return () => {
      window.removeEventListener('resize', updatePosition);
      observer?.disconnect();
    };
  }, [expanded, header]);

  useEffect(() => {
    if (!expanded) return;
    const container = listScrollRef.current;
    const onScroll = () => {
      if (shouldCollapseOnBlur(query)) {
        setExpanded(false);
        inputRef.current?.blur();
      }
    };
    container?.addEventListener('scroll', onScroll);
    return () => container?.removeEventListener('scroll', onScroll);
  }, [expanded, listScrollRef, query]);

  const clear = () => {
    onQueryChange('');
    setExpanded(false);
    inputRef.current?.blur();
  };

  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        className="icon-button"
        aria-label={t.searchChats}
        aria-expanded={expanded}
        onClick={() => {
          flushSync(() => setExpanded(true));
          inputRef.current?.focus();
        }}
      >
        <SearchIcon className="h-4 w-4" />
      </button>
      {createPortal(
        <div className="header-search" data-open={expanded} aria-hidden={!expanded} style={position}>
          <SearchIcon className="h-4 w-4 shrink-0 text-muted" />
          <input
            ref={inputRef}
            type="search"
            value={query}
            onChange={(event) => onQueryChange(event.target.value)}
            onBlur={() => { if (shouldCollapseOnBlur(query)) setExpanded(false); }}
            onKeyDown={(event) => {
              if (event.key === 'Enter') event.currentTarget.blur();
              if (event.key === 'Escape') clear();
            }}
            placeholder={t.searchChats}
            aria-label={t.searchChatTitlesAria}
            enterKeyHint="search"
            autoComplete="off"
            tabIndex={expanded ? 0 : -1}
          />
          <button type="button" className="search-field__clear" aria-label={t.clearSearch} tabIndex={expanded ? 0 : -1} onMouseDown={(event) => event.preventDefault()} onClick={clear}>
            <XMarkIcon className="h-3.5 w-3.5" />
          </button>
        </div>,
        header
      )}
    </>
  );
};

export const ThreadList: React.FC<ThreadListProps> = ({
  selectedThreadID,
  headerActionsSlot,
  headerLeadingSlot,
  projectID,
  onSelectThread,
  onCreateDraft,
}) => {
  const t = useMessages(threadListMessages);
  const c = useMessages(commonMessages);
  const {
    threads,
    threadsLoading,
    threadsLoadingMore,
    threadsHasMore,
    threadsError,
    loadThreads,
    loadMoreThreads,
    listArchivedThreads,
    resyncThreads,
    projects,
    providers,
    capabilities,
    connectionState,
    isSyncing,
    updateThread,
    environmentID
  } = useRemote();
  const windowKey = `${environmentID}:${projectID ?? 'all'}`;

  const [query, setQuery] = useState(() => {
    try { return typeof window === 'undefined' ? '' : readHomeQuery(window.sessionStorage); } catch { return ''; }
  });
  useEffect(() => {
    try { writeHomeQuery(window.sessionStorage, query); } catch { /* 存储不可用时忽略。 */ }
  }, [query]);
  const [filter, setFilter] = useState<ThreadFilter>('all');
  const [openRowID, setOpenRowID] = useState<string | null>(null);
  const [focusedRowID, setFocusedRowID] = useState<string | null>(null);
  const [dormantExpanded, setDormantExpanded] = useState(() => recallThreadListWindow(windowKey).dormantExpanded);
  const [dormantLimit, setDormantLimit] = useState(() => recallThreadListWindow(windowKey).dormantLimit);
  // 活跃会话折叠：按项目 id（全部项目用 'all'）记住当前展示条数
  const [activeLimits, setActiveLimits] = useState<Record<string, number>>({});
  const [menuThread, setMenuThread] = useState<RemoteThreadSummary | null>(null);
  // 会话操作 sheet 支持拖把手关闭：只在把手起手，内容区滚动不参与。
  const actionSheetRef = useRef<HTMLElement | null>(null);
  const actionSheetHandleRef = useRef<HTMLDivElement | null>(null);
  const closeActionSheet = useCallback(() => setMenuThread(null), []);
  useSheetDrag(actionSheetRef, actionSheetHandleRef, closeActionSheet, menuThread !== null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [actionThreadID, setActionThreadID] = useState<string | null>(null);
  const [archivedThreads, setArchivedThreads] = useState<RemoteThreadSummary[]>([]);
  const [archivedLoading, setArchivedLoading] = useState(false);
  const [archivedError, setArchivedError] = useState<string | null>(null);
  // 归档列表至少成功加载过一次后，chip 计数就常驻显示（切换筛选也保留）。
  const [archivedLoaded, setArchivedLoaded] = useState(false);
  const archivedRequestRef = useRef(0);
  const [createSheetOpen, setCreateSheetOpen] = useState(false);
  const [createProjectID, setCreateProjectID] = useState(projectID ?? chatsProject(projects)?.id ?? '');
  const [archiveNotice, setArchiveNotice] = useState<{
    message: string;
    archivedThread?: RemoteThreadSummary;
  } | null>(null);
  const [archiveUndoing, setArchiveUndoing] = useState(false);
  const scrollRef = useRef<HTMLDivElement | null>(null);
  // 消息内容搜索：仅在宿主声明 messages.search 且输入超过 1 个字时启用
  const { call: remoteCall, supportsMethod } = useRemoteCall();
  const messageSearchSupported = supportsMethod('messages.search');
  const messageNeedle = query.trim();
  const [messageHits, setMessageHits] = useState<RemoteMessageSearchHit[]>([]);
  const [messageHitsLoading, setMessageHitsLoading] = useState(false);
  const [messageHitsError, setMessageHitsError] = useState<string | null>(null);
  // 宿主支持时显示总管入口。
  const stewardApi = useRemoteStewardApi();
  // 称呼与头像以设置为准：昵称留空显示「总管」，头像留空取昵称首字（无昵称时「总」）。
  // 宿主没声明 settings.get 时快照为空，自然落到默认称呼。
  const stewardSettings = useRemoteSettingsApi();
  const stewardNameValue = stewardSettings.snapshot?.values['steward.name'];
  const stewardAvatarValue = stewardSettings.snapshot?.values['steward.avatar'];
  const stewardNickname = typeof stewardNameValue === 'string' ? stewardNameValue : '';
  const stewardCustomAvatar = typeof stewardAvatarValue === 'string' ? stewardAvatarValue : '';
  const stewardDisplayLabel = stewardLabel(stewardNickname);
  const stewardDisplayAvatar = stewardAvatarText(stewardNickname, stewardCustomAvatar);
  const [stewardOpenBusy, setStewardOpenBusy] = useState(false);

  const projectName = projects.find((project) => project.id === projectID)?.name;
  const isConnected = connectionState === 'connected';
  const { supportsOpen } = stewardApi;
  const stewardOpenProjectID = useMemo(
    () => resolveStewardOpenProjectID(projectID, projects, threads),
    [projectID, projects, threads]
  );
  const showStewardRow = shouldShowStewardRow({
    openProjectID: stewardOpenProjectID,
    supportsOpen,
    isConnected,
    filter,
    messageNeedle
  });

  const handleOpen = useCallback((thread: RemoteThreadSummary) => {
    setOpenRowID(null);
    if (thread.hasUnread) {
      void updateThread(thread.id, { read: true }).catch(() => undefined);
    }
    onSelectThread(thread);
  }, [onSelectThread, updateThread]);

  // 总管固定行：打开总管主会话（没有就由宿主新建），再按会话 ID 跳到它。
  const handleOpenSteward = useCallback(async () => {
    if (!stewardOpenProjectID || !supportsOpen || stewardOpenBusy) return;
    setStewardOpenBusy(true);
    setActionError(null);
    try {
      const threadID = await stewardApi.openSteward(stewardOpenProjectID);
      if (!threadID) throw new Error(t.stewardEmptyThreadError);
      const known = threads.find((thread) => thread.id === threadID);
      handleOpen(
        known ?? { ...threadSummaryStub(threadID, stewardOpenProjectID, stewardDisplayLabel, new Date().toISOString()), hasUnread: true }
      );
    } catch (error) {
      setActionError(stewardActionErrorText(error, t.openStewardFailed));
    } finally {
      setStewardOpenBusy(false);
    }
  }, [stewardOpenProjectID, supportsOpen, stewardOpenBusy, stewardApi, handleOpen, threads, stewardDisplayLabel, t]);

  const canCreate = Boolean(
    capabilities?.methods.includes('threads.create') &&
    capabilities.methods.includes('threads.actionStatus')
  );

  const defaultCreateProjectID = projectID ?? chatsProject(projects)?.id ?? '';

  useEffect(() => {
    setCreateProjectID(defaultCreateProjectID);
    setDormantExpanded(recallThreadListWindow(windowKey).dormantExpanded);
    setDormantLimit(recallThreadListWindow(windowKey).dormantLimit);
    setOpenRowID(null);
    setArchivedLoaded(false);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [projectID]);

  useEffect(() => {
    setCreateProjectID((current) => current || defaultCreateProjectID);
  }, [defaultCreateProjectID]);

  // 归档提示条约 8 秒后自动消失，撤销后重新计时。
  useEffect(() => {
    if (!archiveNotice) return;
    const timer = setTimeout(() => setArchiveNotice(null), ARCHIVE_NOTICE_TIMEOUT_MS);
    return () => clearTimeout(timer);
  }, [archiveNotice]);

  useEffect(() => {
    setOpenRowID(null);
  }, [filter]);

  // 消息内容搜索：停止输入 300ms 后发起，旧请求的结果直接丢弃
  useEffect(() => {
    if (!messageSearchSupported || messageNeedle.length < 2) {
      setMessageHits([]);
      setMessageHitsLoading(false);
      setMessageHitsError(null);
      return;
    }
    let cancelled = false;
    setMessageHitsLoading(true);
    const timer = window.setTimeout(() => {
      void searchMessages(remoteCall, messageNeedle, MESSAGE_SEARCH_LIMIT)
        .then((hits) => {
          if (cancelled) return;
          setMessageHits(hits);
          setMessageHitsError(null);
        })
        .catch((error: unknown) => {
          if (cancelled) return;
          setMessageHits([]);
          setMessageHitsError(error instanceof Error ? error.message : t.searchMessagesFailed);
        })
        .finally(() => {
          if (!cancelled) setMessageHitsLoading(false);
        });
    }, 300);
    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [messageNeedle, messageSearchSupported, remoteCall, t]);

  // 已归档不进主列表：进入「已归档」或范围变化时单独拉取，每次进入都重新取。
  const loadArchived = useCallback(async () => {
    const requestId = ++archivedRequestRef.current;
    setArchivedLoading(true);
    setArchivedError(null);
    try {
      const list = await listArchivedThreads(projectID ?? undefined);
      if (requestId !== archivedRequestRef.current) return;
      setArchivedThreads(list);
      setArchivedLoaded(true);
    } catch (error) {
      if (requestId !== archivedRequestRef.current) return;
      setArchivedError(error instanceof Error ? error.message : t.loadArchivedFailed);
    } finally {
      if (requestId === archivedRequestRef.current) setArchivedLoading(false);
    }
  }, [listArchivedThreads, projectID, t]);

  const inArchivedView = filter === 'archived' && isConnected;
  useEffect(() => {
    if (!inArchivedView) {
      archivedRequestRef.current++;
      setArchivedLoading(false);
      return;
    }
    setArchivedThreads([]);
    void loadArchived();
    // 只在进入归档视图/范围变化时重取；loadArchived 随 capabilities 变化不应反复触发。
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [inArchivedView, projectID]);

  useEffect(() => {
    const key = `mcode_remote_scroll:${environmentID}:${projectID ?? 'all'}`;
    const element = scrollRef.current;
    if (!element) return;
    try {
      element.scrollTop = Number(window.sessionStorage.getItem(key) ?? 0);
    } catch {
      // 滚动位置是便利状态，存储失败不影响列表。
    }
    const save = () => {
      try {
        window.sessionStorage.setItem(key, String(element.scrollTop));
      } catch {
        // 忽略
      }
    };
    element.addEventListener('scroll', save, { passive: true });
    return () => element.removeEventListener('scroll', save);
  }, [environmentID, projectID]);

  const scopedThreads = useMemo(
    () =>
      threads.filter(
        (thread) =>
          !thread.isArchived &&
          !thread.isProvisional &&
          !Boolean(
            (thread as { isHelper?: boolean }).isHelper ||
            (thread as { parentThreadID?: string | null }).parentThreadID
          ) &&
          (!projectID || thread.projectID === projectID)
      ),
    [projectID, threads]
  );

  // 总管会话正在回复：靠宿主下发的 isSteward 标记认主会话，不再按标题匹配；
  // 运行态取会话摘要里与普通会话行同源的 isRunning。
  const stewardRunning = useMemo(
    () => scopedThreads.some((thread) => thread.isSteward === true && thread.isRunning),
    [scopedThreads]
  );

  const counts = useMemo(() => ({
    attention: scopedThreads.filter(isAttention).length,
    running: scopedThreads.filter(isThreadBusy).length,
    failed: scopedThreads.filter((thread) => thread.attention === 'failed').length,
    dormant: scopedThreads.filter((thread) => thread.isDormant).length
  }), [scopedThreads]);

  const filteredThreads = useMemo(() => {
    const normalizedQuery = query.trim().toLocaleLowerCase();
    const rows = scopedThreads
      .filter((thread) => !(showStewardRow && thread.isSteward === true))
      .filter((thread) => !normalizedQuery || thread.title.toLocaleLowerCase().includes(normalizedQuery))
      .filter((thread) => matchesFilter(thread, filter));
    // 全部项目范围下各项目的 orderKey 互不可比（都是各自项目内的序），改按用户最后一条消息时间倒序；
    // 单项目范围保留宿主 orderKey，手动排序仍然生效。
    if (!projectID) return sortByActivityDesc(rows);
    return rows.sort((first, second) => (first.orderKey < second.orderKey ? -1 : first.orderKey > second.orderKey ? 1 : 0));
  }, [filter, projectID, query, scopedThreads, showStewardRow]);

  const activeThreads = filteredThreads.filter((thread) => !thread.isDormant);
  const dormantThreads = filteredThreads.filter((thread) => thread.isDormant);
  const visibleDormantThreads = dormantThreads.slice(0, dormantLimit);

  // 活跃会话默认只露前几条；置顶与「等你」的行始终完整显示、不计入折叠。
  // 搜索时结果集本身很小，不折叠。
  const activeLimitKey = projectID ?? 'all';
  const activeLimit = activeLimits[activeLimitKey] ?? recallThreadListWindow(windowKey).activeLimit;
  const activeWindow = useMemo(() => {
    const pinned = activeThreads.filter((thread) => thread.section === 'pinned');
    const attention = activeThreads.filter((thread) => thread.section === 'attention');
    const rest = activeThreads.filter(
      (thread) => thread.section !== 'pinned' && thread.section !== 'attention'
    );
    if (query.trim() !== '' || rest.length <= activeLimit) {
      return { threads: activeThreads, hidden: 0 };
    }
    return {
      threads: [...pinned, ...attention, ...rest.slice(0, activeLimit)],
      hidden: rest.length - activeLimit
    };
  }, [activeThreads, activeLimit, query]);

  // 活跃会话：哨兵可见时再多显示 10 条，hidden 归零后哨兵不再渲染。
  const loadMoreActive = useCallback(() => {
    const nextLimit = activeLimit + ACTIVE_PAGE_STEP;
    setActiveLimits((limits) => ({
      ...limits,
      [activeLimitKey]: nextLimit
    }));
    rememberThreadListWindow(windowKey, { activeLimit: nextLimit });
  }, [activeLimit, activeLimitKey, windowKey]);

  // 已休眠会话：先展开本地已缓存的下一批，本地到底后再向服务端要下一页。
  const loadMoreDormant = useCallback(() => {
    if (threadsLoadingMore) return;
    if (dormantLimit < dormantThreads.length) {
      const nextLimit = dormantLimit + DORMANT_PAGE_STEP;
      setDormantLimit(nextLimit);
      rememberThreadListWindow(windowKey, { dormantLimit: nextLimit });
    } else if (threadsHasMore) {
      void loadMoreThreads();
    }
  }, [dormantLimit, dormantThreads.length, loadMoreThreads, threadsHasMore, threadsLoadingMore, windowKey]);

  const allActive = useMemo(() => {
    const visibleActive = activeWindow.threads;
    if (projectID) {
      return [
        { title: t.sectionPinned, rows: visibleActive.filter((thread) => thread.section === 'pinned') },
        { title: t.sectionActive, rows: visibleActive.filter((thread) => thread.section !== 'pinned') }
      ].filter((section) => section.rows.length > 0);
    }

    const sections: Array<{ title: string; rows: RemoteThreadSummary[] }> = [];
    const attention = visibleActive.filter((thread) => thread.section === 'attention');
    const pinned = visibleActive.filter((thread) => thread.section === 'pinned');
    if (attention.length > 0) sections.push({ title: t.sectionWaiting, rows: attention });
    if (pinned.length > 0) sections.push({ title: t.sectionPinned, rows: pinned });

    const byDate = new Map<string, RemoteThreadSummary[]>();
    for (const thread of visibleActive.filter(
      (candidate) => candidate.section !== 'attention' && candidate.section !== 'pinned'
    )) {
      const title = activeDateLabel(thread.lastUserMessageAt ?? thread.updatedAt, t);
      const rows = byDate.get(title) ?? [];
      rows.push(thread);
      byDate.set(title, rows);
    }
    for (const [title, rows] of byDate) sections.push({ title, rows });
    return sections;
  }, [activeWindow, projectID, t]);

  const archivedVisible = useMemo(() => {
    const normalizedQuery = query.trim().toLocaleLowerCase();
    const rows = archivedThreads.filter(
      (thread) => !normalizedQuery || thread.title.toLocaleLowerCase().includes(normalizedQuery)
    );
    // 与主列表一致：全部项目范围按用户最后一条消息时间倒序。
    return projectID ? rows : sortByActivityDesc(rows);
  }, [archivedThreads, projectID, query]);

  const visibleRowIDs = filter === 'archived'
    ? archivedVisible.map((thread) => thread.id)
    : filter === 'dormant'
      ? visibleDormantThreads.map((thread) => thread.id)
      : [...allActive.flatMap((section) => section.rows.map((thread) => thread.id)),
        ...(dormantExpanded ? visibleDormantThreads.map((thread) => thread.id) : [])];
  const tabStopID = visibleRowIDs.includes(focusedRowID ?? '') ? focusedRowID
    : visibleRowIDs.includes(selectedThreadID ?? '') ? selectedThreadID : visibleRowIDs[0];
  const handleListFocus = (event: React.FocusEvent<HTMLDivElement>) => {
    const row = (event.target as HTMLElement).closest<HTMLElement>('[data-thread-row]');
    if (row?.dataset.threadRow) setFocusedRowID(row.dataset.threadRow);
  };

  const handleOpenMessageHit = useCallback(
    (hit: RemoteMessageSearchHit) => {
      const known = [...threads, ...archivedThreads].find((item) => item.id === hit.threadID);
      if (known) {
        handleOpen(known);
        return;
      }
      onSelectThread(messageHitThreadStub(hit, projectID ?? ''));
    },
    [archivedThreads, handleOpen, onSelectThread, projectID, threads]
  );

  // 传给行的滑开/关闭回调稳定化：行组件是 React.memo，内联箭头会让 memo 失效。
  const handleRowSwipeOpen = useCallback((threadID: string) => {
    setOpenRowID(threadID);
  }, []);

  const handleRowClose = useCallback(() => {
    setOpenRowID(null);
  }, []);

  const handleDormant = useCallback(async (thread: RemoteThreadSummary) => {
    if (!isConnected || isSyncing || actionThreadID) return;
    setOpenRowID(null);
    setActionThreadID(thread.id);
    setActionError(null);
    try {
      await updateThread(thread.id, { dormant: !thread.isDormant });
    } catch (error) {
      setActionError(error instanceof Error ? error.message : t.dormantFailed);
    } finally {
      setActionThreadID(null);
    }
  }, [actionThreadID, isConnected, isSyncing, t, updateThread]);

  const handleThreadAction = async (
    thread: RemoteThreadSummary,
    action: 'pin' | 'dormant' | 'archive' | 'unarchive'
  ) => {
    if (!isConnected || isSyncing || actionThreadID) return;
    setOpenRowID(null);
    setActionThreadID(thread.id);
    setActionError(null);
    try {
      if (action === 'pin') await updateThread(thread.id, { pinned: !thread.isPinned });
      if (action === 'dormant') await updateThread(thread.id, { dormant: !thread.isDormant });
      if (action === 'archive') {
        await updateThread(thread.id, { archived: true });
        setArchiveNotice({ message: t.archivedNotice, archivedThread: thread });
      }
      if (action === 'unarchive') {
        await updateThread(thread.id, { archived: false });
        setArchivedThreads((rows) => rows.filter((row) => row.id !== thread.id));
        void resyncThreads();
      }
      setMenuThread(null);
    } catch (error) {
      setActionError(error instanceof Error ? error.message : action === 'unarchive' ? t.unarchiveFailed : t.chatActionFailed);
    } finally {
      setActionThreadID(null);
    }
  };

  const handleNoticeUndo = async () => {
    const thread = archiveNotice?.archivedThread;
    if (!thread || archiveUndoing) return;
    setArchiveUndoing(true);
    try {
      await updateThread(thread.id, { archived: false });
      setArchivedThreads((rows) => rows.filter((row) => row.id !== thread.id));
      void resyncThreads();
      setArchiveNotice({ message: t.undone });
    } catch (error) {
      setActionError(error instanceof Error ? error.message : t.undoFailed);
    } finally {
      setArchiveUndoing(false);
    }
  };

  return (
    <div className="home-list">
      {headerActionsSlot && createPortal(
        <HomeMoreMenu
          filter={filter}
          onFilterChange={setFilter}
        />,
        headerActionsSlot
      )}
      {headerLeadingSlot && headerLeadingSlot.closest('.app-header__inner') && createPortal(
        <HomeSearch query={query} onQueryChange={setQuery} listScrollRef={scrollRef} header={headerLeadingSlot.closest('.app-header__inner')!} />,
        headerLeadingSlot
      )}
      {(() => {
          const chips = visibleFilterChips(filter, counts);
          return chips.length > 0 && (
            <div className="home-toolbar"><div className="filter-row" role="toolbar" aria-label={t.chatFiltersAria}>
              {chips.includes('all') && <FilterChip label={t.filterAll} count={scopedThreads.length} selected={filter === 'all'} onClick={() => setFilter('all')} />}
              {chips.includes('attention') && <FilterChip label={t.filterAttention} count={counts.attention} selected={filter === 'attention'} onClick={() => setFilter('attention')} tone="filter-chip--warning" />}
              {chips.includes('running') && <FilterChip label={t.filterRunning} count={counts.running} selected={filter === 'running'} onClick={() => setFilter('running')} tone="filter-chip--running" />}
              {chips.includes('failed') && <FilterChip label={t.filterFailed} count={counts.failed} selected={filter === 'failed'} onClick={() => setFilter('failed')} tone="filter-chip--danger" />}
              {chips.includes('archived') && <FilterChip label={t.filterArchived} count={archivedLoaded ? archivedThreads.length : undefined} selected={filter === 'archived'} onClick={() => setFilter('archived')} />}
            </div></div>
          );
        })()}

      {archiveNotice && (
        <div className="inline-alert" role="status" aria-live="polite">
          <span className="min-w-0 select-text break-words">{archiveNotice.message}</span>
          {archiveNotice.archivedThread && (
            <button
              type="button"
              className="inline-alert__action"
              onClick={() => void handleNoticeUndo()}
              disabled={archiveUndoing}
            >
              {archiveUndoing ? t.undoing : t.undo}
            </button>
          )}
        </div>
      )}

      {threadsError && (
        <div className="inline-alert inline-alert--danger" role="alert">
          <span className="flex min-w-0 items-center gap-2"><ExclamationTriangleIcon className="h-4 w-4 shrink-0" />{threadsError}</span>
          <button type="button" className="inline-alert__action" onClick={() => void loadThreads(projectID)}>{c.retry}</button>
        </div>
      )}

      {actionError && (
        <div className="inline-alert inline-alert--danger" role="alert">
          <span className="min-w-0 break-words">{actionError}</span>
          <button type="button" className="inline-alert__action" onClick={() => setActionError(null)}>{c.close}</button>
        </div>
      )}

      <div ref={scrollRef} className="home-list__scroll">
        {showStewardRow && (
          <StewardFixedRow
            projectID={projectID}
            label={stewardDisplayLabel}
            avatar={stewardDisplayAvatar}
            opening={stewardOpenBusy}
            running={stewardRunning}
            onOpen={() => void handleOpenSteward()}
          />
        )}
        {messageSearchSupported && messageNeedle.length > 1 && (
          <section className="gutter-x pt-3 pb-1" aria-label={t.messageSearchResultsAria}>
            <div className="flex items-center gap-2 pb-1 text-label font-medium text-muted">
              <span className="shrink-0">{t.messageSearchSectionTitle}</span>
              <span className="shrink-0 text-mc-caption">
                {messageHitsLoading ? t.searching : formatHitCount(messageHits.length)}
              </span>
              <span className="h-px flex-1 bg-border-subtle" aria-hidden="true" />
            </div>
            {messageHitsError ? (
              <p role="alert" className="px-1 py-2 text-xs text-[var(--danger-foreground)]">
                {messageHitsError}
              </p>
            ) : !messageHitsLoading && messageHits.length === 0 ? (
              <p className="px-1 py-2 text-xs text-muted">{t.noMatchingMessages}</p>
            ) : (
              <ul className="space-y-1">
                {messageHits.map((hit) => (
                  <li key={`${hit.threadID}:${hit.messageID}`}>
                    <button
                      type="button"
                      onClick={() => handleOpenMessageHit(hit)}
                      className="w-full rounded-xl px-2 py-1.5 text-left transition hover:bg-[var(--user-bubble)] active:opacity-75"
                    >
                      <span className="flex items-center gap-1.5 text-mc-caption text-muted">
                        <span className="min-w-0 truncate text-[var(--foreground)]">
                          {hit.threadTitle || t.untitledChat}
                        </span>
                        <span className="shrink-0">{hit.role === 'user' ? t.roleUser : t.roleAssistant}</span>
                      </span>
                      <span className="mt-0.5 line-clamp-2 block text-xs text-muted">
                        <MessageHitSnippet text={hit.snippet} needle={messageNeedle} />
                      </span>
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </section>
        )}
        {filter === 'archived' ? (
          archivedLoading ? (
            <div className="empty-state" role="status" aria-live="polite">
              <span className="loading-spinner" />
              <span>{t.loadingArchived}</span>
            </div>
          ) : archivedError ? (
            <div className="inline-alert inline-alert--danger" role="alert">
              <span className="flex min-w-0 items-center gap-2"><ExclamationTriangleIcon className="h-4 w-4 shrink-0" />{archivedError}</span>
              <button type="button" className="inline-alert__action" onClick={() => void loadArchived()}>{c.retry}</button>
            </div>
          ) : archivedVisible.length === 0 ? (
            <div className="empty-state">
              <div className="empty-state__icon"><ArchiveBoxIcon className="h-6 w-6" /></div>
              <h2>{query ? t.noMatchingArchived : t.noArchivedChats}</h2>
              <p>{query ? t.tryOtherTitles : t.archivedChatsHint}</p>
            </div>
          ) : (
            <div className="thread-list" aria-live="polite" onFocus={handleListFocus}>
              <section className="dormant-section" aria-label={t.archivedChatsSectionAria}>
                {archivedVisible.map((thread) => (
                  <ArchivedThreadRow
                    key={thread.id}
                    thread={thread}
                    tabStop={thread.id === tabStopID}
                    isSelected={thread.id === selectedThreadID}
                    projectName={!projectID ? projects.find((project) => project.id === thread.projectID)?.name : undefined}
                    onOpen={handleOpen}
                    onMenu={setMenuThread}
                  />
                ))}
              </section>
            </div>
          )
        ) : threadsLoading && threads.length === 0 ? (
          <div className="empty-state" role="status" aria-live="polite">
            <span className="loading-spinner" />
            <span>{t.loadingChats}</span>
          </div>
        ) : filteredThreads.length === 0 ? (
          <div className="empty-state">
            <div className="empty-state__icon"><MessageIcon className="h-6 w-6" /></div>
            <h2>{query ? t.noMatchingChats : filter !== 'all' ? t.noFilteredChats(filter) : projectName ? t.noChatsInProject(projectName) : t.noChatsYet}</h2>
            <p>{query ? t.tryOtherTitlesOrFilters : filter !== 'all' ? t.switchToAllHint : t.startOnMacHint}</p>
            {canCreate && projects.length > 0 && filter === 'all' && (
              <button type="button" className="primary-button" onClick={() => setCreateSheetOpen(true)}>
                <PlusIcon className="h-4 w-4" />{t.newChat}
              </button>
            )}
          </div>
        ) : (
          <div className="thread-list" aria-live="polite" onFocus={handleListFocus}>
            {filter === 'dormant' ? (
              <section className="dormant-section" aria-label={t.dormantChatsSectionAria}>
                {visibleDormantThreads.map((thread) => (
                  <DormantThreadRow
                    key={thread.id}
                    thread={thread}
                    tabStop={thread.id === tabStopID}
                    isSelected={thread.id === selectedThreadID}
                    projectName={!projectID ? projects.find((project) => project.id === thread.projectID)?.name : undefined}
                    onOpen={handleOpen}
                    onMenu={setMenuThread}
                    onDormant={handleDormant}
                    isOpen={openRowID === thread.id}
                    onSwipeOpen={handleRowSwipeOpen}
                    onClose={handleRowClose}
                  />
                ))}
                {(dormantLimit < dormantThreads.length || threadsHasMore) && (
                  <LoadMoreSentinel
                    rootRef={scrollRef}
                    revision={visibleDormantThreads.length}
                    loading={threadsLoadingMore}
                    onVisible={loadMoreDormant}
                  />
                )}
              </section>
            ) : (
              <>
                {allActive.map((section) => (
                  <section key={section.title} aria-label={section.title}>
                    <ThreadSectionHeading title={section.title} />
                    {section.rows.map((thread) => (
                      <ThreadRow
                        key={thread.id}
                        thread={thread}
                        providers={providers}
                        tabStop={thread.id === tabStopID}
                        isSelected={thread.id === selectedThreadID}
                        projectName={!projectID ? projects.find((project) => project.id === thread.projectID)?.name : undefined}
                        projectScoped={Boolean(projectID)}
                        onOpen={handleOpen}
                        onMenu={setMenuThread}
                        onDormant={handleDormant}
                        isOpen={openRowID === thread.id}
                        onSwipeOpen={handleRowSwipeOpen}
                        onClose={handleRowClose}
                      />
                    ))}
                  </section>
                ))}

                {activeWindow.hidden > 0 && (
                  <LoadMoreSentinel
                    rootRef={scrollRef}
                    revision={activeWindow.hidden}
                    onVisible={loadMoreActive}
                  />
                )}

                {(dormantThreads.length > 0 || threadsHasMore) && (
                  <section className="dormant-section" aria-label={t.dormantSectionAria}>
                    <div className="gutter-x">
                      <button type="button" className="dormant-toggle" onClick={() => {
                        const expanded = !dormantExpanded;
                        setDormantExpanded(expanded);
                        rememberThreadListWindow(windowKey, { dormantExpanded: expanded });
                      }} aria-expanded={dormantExpanded}>
                        <span className="dormant-toggle__label"><ChevronDownIcon className={`h-3.5 w-3.5 transition-transform ${dormantExpanded ? 'rotate-180' : ''}`} />{t.dormantSectionAria}</span>
                        <span className="dormant-toggle__count">{dormantThreads.length}{threadsHasMore ? '+' : ''}</span>
                      </button>
                    </div>
                    {dormantExpanded && (
                      <>
                        {visibleDormantThreads.map((thread) => (
                          <DormantThreadRow
                            key={thread.id}
                            thread={thread}
                            tabStop={thread.id === tabStopID}
                            isSelected={thread.id === selectedThreadID}
                            projectName={!projectID ? projects.find((project) => project.id === thread.projectID)?.name : undefined}
                            onOpen={handleOpen}
                            onMenu={setMenuThread}
                            onDormant={handleDormant}
                            isOpen={openRowID === thread.id}
                            onSwipeOpen={handleRowSwipeOpen}
                            onClose={handleRowClose}
                          />
                        ))}
                        {(dormantLimit < dormantThreads.length || threadsHasMore) && (
                          <LoadMoreSentinel
                            rootRef={scrollRef}
                            revision={visibleDormantThreads.length}
                            loading={threadsLoadingMore}
                            onVisible={loadMoreDormant}
                          />
                        )}
                      </>
                    )}
                  </section>
                )}
              </>
            )}
          </div>
        )}
      </div>

      {menuThread && (
        <SheetFrame onRequestClose={() => setMenuThread(null)} size="menu" cardRef={actionSheetRef} labelledBy="thread-actions-title">
            <div ref={actionSheetHandleRef} className="sheet-handle" aria-hidden="true" />
            <div className="flex items-start justify-between gap-3">
              <div className="min-w-0">
                <p className="eyebrow">{t.chatActions}</p>
                <h2 id="thread-actions-title" className="sheet-title truncate">{menuThread.title || t.untitledChat}</h2>
              </div>
              <button type="button" className="icon-button" onClick={() => setMenuThread(null)} aria-label={t.closeMenu} title={c.close}><XMarkIcon className="h-4 w-4" /></button>
            </div>
            <div className="sheet-actions">
              {menuThread.isArchived ? (
                <button type="button" className="sheet-action" onClick={() => void handleThreadAction(menuThread, 'unarchive')} disabled={actionThreadID === menuThread.id}>
                  <ArchiveBoxIcon className="h-4 w-4" /><span>{t.unarchive}</span>
                </button>
              ) : (
                <>
                  <button type="button" className="sheet-action" onClick={() => void handleThreadAction(menuThread, 'pin')} disabled={actionThreadID === menuThread.id}>
                    <PinIcon className="h-4 w-4" /><span>{menuThread.isPinned ? t.unpin : t.pin}</span>
                  </button>
                  <button type="button" className="sheet-action" onClick={() => void handleThreadAction(menuThread, 'dormant')} disabled={actionThreadID === menuThread.id}>
                    <CheckCircleIcon className="h-4 w-4" /><span>{menuThread.isDormant ? t.undormantAction : t.dormantAction}</span>
                  </button>
                  <button type="button" className="sheet-action sheet-action--danger" onClick={() => void handleThreadAction(menuThread, 'archive')} disabled={actionThreadID === menuThread.id}>
                    <ArchiveBoxIcon className="h-4 w-4" /><span>{t.archive}</span>
                  </button>
                </>
              )}
            </div>
          </SheetFrame>
      )}

      {createSheetOpen && (
        <SheetFrame onRequestClose={() => setCreateSheetOpen(false)} size="bare" cardClassName="create-sheet" labelledBy="create-thread-title">
            <div className="sheet-handle" aria-hidden="true" />
            <div className="flex items-center justify-between gap-3">
              <div><p className="eyebrow">{t.createEyebrow}</p><h2 id="create-thread-title" className="sheet-title">{t.newChatTitle}</h2></div>
              <button type="button" className="icon-button" onClick={() => setCreateSheetOpen(false)} aria-label={t.closeNewChat} title={c.close}><XMarkIcon className="h-4 w-4" /></button>
            </div>
            <label className="settings-label" htmlFor="new-thread-project">{t.projectLabel}</label>
            <select id="new-thread-project" value={createProjectID} onChange={(event) => setCreateProjectID(event.target.value)} className="sheet-select">
              <option value="">{t.selectProjectPlaceholder}</option>
              {pickableProjects(projects).map((project) => <option key={project.id} value={project.id}>{project.name}</option>)}
            </select>
            <button type="button" className="primary-button primary-button--wide" onClick={() => { setCreateSheetOpen(false); onCreateDraft(createProjectID); }} disabled={!createProjectID || !canCreate || !isConnected || isSyncing}>
              {t.continueEditing}
            </button>
            {!canCreate && <p className="settings-note">{t.createChatUnsupported}</p>}
          </SheetFrame>
      )}

    </div>
  );
};
