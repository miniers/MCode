import { SheetFrame, SHEET_LAYER_CLASS } from './sheet/SheetFrame';
import { ProjectPickerSheet } from './ProjectPickerSheet';
import React, { useCallback, useEffect, useId, useImperativeHandle, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import type {
  RemoteAttachmentUploadResult,
  RemoteComposerOptions,
  RemoteSwarmPair,
  RemoteProjectSummary,
  RemoteProvider
} from '../types/contract';
import { useRemoteStatic, useRemote } from '../context/RemoteContext';
import { makeActionID } from '../context/remoteGuards';
import type { RemoteProviderListWithCatalog } from '../context/remoteTypes';
import type { ComposerQuotaScope } from '../types/quota';
import type { RemotePersona, RemoteSwarmTier } from '../types/generated';
import { PERSONA_NONE_VALUE, useThreadPersonas } from '../context/remotePersonaApi';
import { CommandSuggestions } from './CommandSuggestions';
import { ComposerQuotaBar } from './ComposerQuotaBar';
import { QuickReplyBar } from './QuickReplyBar';
import { ThreadMentionChips } from './composer/ThreadMentionChips';
import { useComposerCompletions } from './composer/useComposerCompletions';
import { fileDragIntent, useComposerAttachments } from './composer/useComposerAttachments';
import { ComposerAttachButton, ComposerAttachmentStrip } from './composer/ComposerAttachments';
export { composerAttachmentLimit, fileDragIntent } from './composer/useComposerAttachments';
export { AttachmentPreviewOverlay, ComposerAttachButton, ComposerAttachmentStrip } from './composer/ComposerAttachments';
export type { ComposerAttachButtonProps, ComposerAttachmentStripProps } from './composer/ComposerAttachments';
import { linkDraftThreadMentions, type DraftThreadMention } from '../utils/threadMention';
import { artifactDraft, commandScopeKey, localCommandName, OPEN_ARTIFACT } from '../utils/slashCommands';
import type { CommandScope } from '../utils/slashCommands';
import { modelDisplayName, modelShortDisplayName, providerDisplayName } from '../utils/modelLabel';
import { isImeComposing } from '../utils/ime';
import { nextStopPress } from './thread/stopSequence';
import {
  caretOnFirstLine,
  caretOnLastLine,
  composerHistoryNext,
  composerHistoryPrev,
  composerHistoryReset,
  composerHistoryRestore,
  emptyComposerHistoryState
} from '../utils/composerHistory';
import type { ComposerHistoryState } from '../utils/composerHistory';
import { overrideCount, parseBeeTiers, serializeBeeTiers } from '../utils/beeTiers';
import type { TierOverrideDraft } from '../utils/beeTiers';
import { pickableProjects } from '../utils/builtinProjects';
import {
  expandPastedText,
  insertPlaceholderAt,
  isLongPastedText,
  nextPastedPlaceholder
} from '../utils/pastedText';
import {
  buildPickerSections,
  isMissingSelection,
  pairUnavailableReason
} from '../utils/modelIndex';
import { useSheetDrag } from '../hooks/useSheetDrag';
import { useOverflowFade } from '../hooks/useOverflowFade';
import {
  EffortTrack,
  ModelPickerPanel,
  ModelRosterCard,
  formatEffortShortLabel
} from './ModelPicker';
import type { ModelRosterSlot } from './ModelPicker';
import { useRemoteMethodSupport } from './thread/useThreadMetaActions';
import {
  ArrowUpIcon,
  BoltIcon,
  CheckCircleIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  SwarmIcon,
  XMarkIcon
} from './Icons';
import '../styles/overflow-fade.css';
import '../styles/send-morph.css';
import { msg } from '../i18n/index';
import { useMessages } from '../i18n/LanguageProvider';
import { commonMessages } from '../i18n/messages/common';
import { composerMessages } from '../i18n/messages/composer';

// 按下时保持输入框焦点，避免键盘收起引起布局移位导致点击落空。
function keepComposerFocus(event: React.MouseEvent): void {
  event.preventDefault();
}

/** 模型浮层的两级页面：一级是摘要，二级是主代理 / 子代理的模型列表。 */
export type ModelSheetPage = 'summary' | 'lead' | 'bees';

/** Esc：二级页先退回摘要页（返回 'summary'），已在摘要页才关整个浮层（返回 null）。 */
export function modelSheetPageOnEscape(page: ModelSheetPage): ModelSheetPage | null {
  return page === 'summary' ? null : 'summary';
}

/**
 * 主操作按钮的图标形变（W-16）：发送箭头与停止方块同时渲染、叠放在同一格子里，
 * 由 data-state 决定谁可见，切换时用透明度 + 45° 旋转交叉过渡。
 * 停止态不转圈：旋转只用于进场/退场的 45°，不是持续旋转。
 */
function PrimaryActionIcon({ state }: { state: 'send' | 'stop' }) {
  return (
    <span className="send-morph" data-state={state} aria-hidden="true">
      <ArrowUpIcon className="send-morph__icon send-morph__icon--send w-4 h-4" />
      <span className="send-morph__icon send-morph__icon--stop w-2.5 h-2.5 bg-white rounded-xs" />
    </span>
  );
}

/** 引用到回复：按桌面 quoteForReply 的格式（去尾部换行、每行加 `> `）生成引用块，空白返回空串 */
function quoteForDraft(text: string): string {
  const trimmed = text.replace(/\n+$/, '');
  if (!trimmed.trim()) return '';
  return trimmed
    .split('\n')
    .map((line) => `> ${line}`)
    .join('\n');
}

/** 输入区对外的命令式入口：时间线「引用到回复」用它把引用块写进草稿 */
export interface ThreadComposerHandle {
  focus: () => void;
  /** 把引用块追加到草稿末尾并聚焦输入框（对应 internal/ui/timeline_menu.go:35 的 quoteIntoDraft） */
  insertDraft: (text: string) => void;
}

export interface ThreadComposerProps {
  draft: string;
  isSending: boolean;
  sendError: string | null;
  sendBlockedReason: string | null;
  isPolling: boolean;
  sendDisabled: boolean;
  attachments: RemoteAttachmentUploadResult[];
  /** 草稿阶段图片附件的本地 object URL（按 attachmentID）：有则显示缩略图，缺失时只显示文件名 */
  attachmentPreviews?: Record<string, string>;
  isUploadingAttachment: boolean;
  submitLabel: string;
  composerOptions?: RemoteComposerOptions;
  providers?: RemoteProviderListWithCatalog;
  composerOptionsDisabled?: boolean;
  modelOptionsDisabled?: boolean;
  runningProviderID?: string;
  composerOptionsMessage?: string | null;
  attachmentsSupported?: boolean;
  /** 单条消息附件数量上限；省略时按旧宿主行为使用 4 */
  attachmentLimit?: number;
  onComposerOptionsChange?: (options: RemoteComposerOptions) => void;
  onInterruptAndSend?: () => void;
  interruptAndSendDisabled?: boolean;
  isInterrupting?: boolean;
  onDraftChange: (value: string) => void;
  onAddAttachments: (files: FileList | null) => void;
  onRemoveAttachment: (attachmentID: string) => void;
  /**
   * 发送回调。带 `@会话引用` 时传入展开后的最终文本（overrideText），此时草稿保持用户可见的原文；
   * 返回 `false` 表示宿主没有受理（发送失败/被拦截），输入框里的引用胶囊会保留。
   */
  onSend: (overrideText?: string) => void | Promise<boolean | void>;
  /** 输入框占位文字：会话空闲但仍在等后台任务时由调用方换成等待提示 */
  placeholder?: string;
  isRunning?: boolean;
  quotaAccountRunning?: boolean;
  quotaHasMessages?: boolean;
  isSteward?: boolean;
  onStop?: () => void;
  /** 子代理页：停止按钮走子代理停止确认流程时的可用条件 */
  stopDisabled?: boolean;
  /** 子代理页：模型已固定，传入时模型胶囊变为不可点击的静态标签 */
  lockedModelLabel?: string;
  projects?: RemoteProjectSummary[];
  selectedProjectID?: string;
  onSelectProject?: (projectID: string) => void;
  threadID?: string;
  /** 草稿阶段本地保存的人设 ID；有 threadID 时忽略，仍以会话摘要为准。 */
  draftPersona?: string;
  onDraftPersonaChange?: (persona: string) => void;
  /**
   * `/` 命令清单的取数范围：已有会话传 `{ threadID }`，草稿页传 `{ projectID, provider }`。
   * 不传则没有 `/` 补全；`#模型` 委派只在已有会话范围里提供。
   */
  commandScope?: CommandScope;
  /** 会话级编排开关：已有会话立即生效，草稿只写入 options。 */
  swarmEnabled?: boolean;
  swarmToggleDisabled?: boolean;
  onToggleSwarm?: (on: boolean) => void;
  /** 已开始的会话没有编排组合入口时置 false（子代理会话等）。 */
  swarmPairsAllowed?: boolean;
  /** 输入框下方的账户额度条范围；不传则不显示。 */
  quotaScope?: ComposerQuotaScope;
  /** 会话摘要里的主代理显式 agy 账号 ID */
  account?: string | null;
  /** 会话摘要里的子代理显式 agy 账号 ID */
  swarmBeesAccount?: string | null;
  /** 切换额度账号失败时的错误提示回调 */
  onQuotaAccountError?: (message: string | null) => void;
  /** 会话摘要里的子代理档位覆盖（JSON 字符串）：整表覆盖保存，所以需要显式传入基线 */
  swarmBeeTiers?: string;
  /**
   * 会话里是否已有消息：快捷回复只在有消息的会话里显示（桌面端 quickRepliesVisible 同义）。
   * 不传按「已有消息」处理；ThreadView 还没接线，接线时传「消息列表非空」。
   */
  hasMessages?: boolean;
  /**
   * 本会话按时间顺序排列的用户消息文本（来自会话消息，过滤交给调用方或 composerHistoryEntries）。
   * 不传或为空时不启用方向键历史导航；ThreadView 还没接线，接线时传当前会话历史。
   */
  historyEntries?: string[];
}

type ActiveSheetType = 'model-effort' | 'mode' | 'permission' | 'project' | null;

const TIER_INPUT_CLASS =
  'w-full min-h-[32px] px-2 rounded-lg border border-[var(--input-border)] bg-[var(--screen)] text-mc-caption font-mono text-[var(--foreground)] outline-none focus:border-[var(--primary)] disabled:opacity-50';

// 档位下拉沿用同一套输入框外观，直接复用原生下拉箭头
const TIER_SELECT_CLASS = `${TIER_INPUT_CLASS} cursor-pointer`;

// 人设下拉同样用原生下拉箭头，但收在分区行右侧，所以限宽、不再撑满整行
const PERSONA_SELECT_CLASS =
  'min-h-[32px] max-w-[160px] shrink-0 rounded-lg border border-[var(--input-border)] bg-[var(--screen)] px-2 text-mc-caption text-[var(--foreground)] outline-none focus:border-[var(--primary)] disabled:opacity-50 cursor-pointer';

function permissionLabel(mode?: RemoteComposerOptions['runtimeMode'], t = msg(composerMessages)): string {
  if (mode === 'supervised') return t.permissionSupervised;
  if ((mode as string | undefined) === 'autoAcceptEdits' || mode === 'auto') return t.permissionAuto;
  if (mode === 'fullAccess') return t.permissionFullAccess;
  return t.permissionDefaultPill;
}

function modeLabel(mode?: RemoteComposerOptions['interactionMode'], t = msg(composerMessages)): string {
  if (mode === 'plan') return t.modePlan;
  if (mode === 'build') return t.modeBuild;
  return t.modeDefault;
}

/** 上下文 token 数：小数值按 k/M 缩写，避免徽标被撑宽 */
function formatTokenCount(value: number): string {
  if (!Number.isFinite(value) || value <= 0) return '0';
  if (value < 1000) return String(Math.round(value));
  if (value < 10000) return `${(value / 1000).toFixed(1)}k`;
  if (value < 1000000) return `${Math.round(value / 1000)}k`;
  return `${(value / 1000000).toFixed(1)}M`;
}

/** 与桌面端一致：小额保留三位，避免高价模型也被四舍五入成 $0.00 */
function formatCostUSD(value: number): string {
  return value >= 1 ? value.toFixed(2) : value.toFixed(3);
}

const CONTEXT_RING_RADIUS = 6;
const CONTEXT_RING_LENGTH = 2 * Math.PI * CONTEXT_RING_RADIUS;

const CONTEXT_POPOVER_MAX_WIDTH = 260;
const CONTEXT_POPOVER_MARGIN = 8;

/**
 * 上下文占用与费用入口：只订阅会话摘要（useRemote），摘要不变时不会拖着整个输入区重渲染。
 * 宿主既没上报窗口（contextWindow 为 0）也没上报费用时整块不渲染，旧宿主完全看不到变化。
 * 详情浮层用 portal 挂到 body：胶囊行是横向滚动容器，挂在行内的浮层会被裁掉、也会被输入框压住。
 */
const ContextUsageBadge: React.FC<{ threadID?: string }> = ({ threadID }) => {
  const t = useMessages(composerMessages);
  const { threads, currentThread } = useRemote();
  const [open, setOpen] = useState(false);
  const [anchor, setAnchor] = useState<{ left: number; bottom: number; width: number } | null>(null);
  const buttonRef = useRef<HTMLButtonElement | null>(null);
  const popoverRef = useRef<HTMLDivElement | null>(null);
  const summary = useMemo(() => {
    if (!threadID) return null;
    if (currentThread && currentThread.id === threadID) return currentThread;
    return threads.find((item) => item.id === threadID) ?? null;
  }, [threadID, currentThread, threads]);

  // 左对齐到按钮；右侧越界时左移，窄屏始终留出 8px 边距
  const updateAnchor = useCallback(() => {
    const button = buttonRef.current;
    if (!button) return;
    const rect = button.getBoundingClientRect();
    const viewportWidth = document.documentElement.clientWidth || window.innerWidth;
    const width = Math.min(CONTEXT_POPOVER_MAX_WIDTH, viewportWidth - CONTEXT_POPOVER_MARGIN * 2);
    const left = Math.max(
      CONTEXT_POPOVER_MARGIN,
      Math.min(rect.left, viewportWidth - width - CONTEXT_POPOVER_MARGIN)
    );
    const bottom = Math.max(CONTEXT_POPOVER_MARGIN, window.innerHeight - rect.top + 6);
    setAnchor({ left, bottom, width });
  }, []);

  // 点击外部、按 Esc、滚动或窗口尺寸变化都重新收起/重新贴合按钮
  useEffect(() => {
    if (!open) return;
    updateAnchor();
    const handlePointerDown = (event: Event) => {
      const target = event.target as Node | null;
      if (!target) return;
      if (popoverRef.current?.contains(target) || buttonRef.current?.contains(target)) return;
      setOpen(false);
    };
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.stopPropagation();
      setOpen(false);
    };
    window.addEventListener('pointerdown', handlePointerDown, true);
    window.addEventListener('keydown', handleKeyDown, true);
    window.addEventListener('resize', updateAnchor);
    window.addEventListener('scroll', updateAnchor, true);
    return () => {
      window.removeEventListener('pointerdown', handlePointerDown, true);
      window.removeEventListener('keydown', handleKeyDown, true);
      window.removeEventListener('resize', updateAnchor);
      window.removeEventListener('scroll', updateAnchor, true);
    };
  }, [open, updateAnchor]);

  if (!summary) return null;
  const used = Math.max(0, Math.round(summary.contextUsedTokens ?? 0));
  const limit = Math.max(0, Math.round(summary.contextWindow ?? 0));
  const cost = summary.lastTurnCostUSD ?? 0;
  const input = summary.usageInputTokens ?? 0;
  const cached = summary.usageCachedTokens ?? 0;
  const cacheRate = input > 0 ? Math.max(0, Math.min(100, Math.round(cached * 100 / input))) : null;
  if (limit <= 0 && cost <= 0 && cacheRate === null) return null;
  const percent = limit > 0 ? Math.min(100, Math.round((used / limit) * 100)) : 0;
  const remaining = Math.max(0, limit - used);
  const costLabel = cost > 0 ? `$${formatCostUSD(cost)}` : '-';
  // 有窗口信息时按钮只留进度圆环（方形图标按钮）；没有窗口信息时退化成费用文字入口，仍然可点开看详情
  const ariaLabel =
    limit > 0
      ? t.contextAriaWithLimit(formatTokenCount(used), formatTokenCount(limit), costLabel)
      : t.contextAriaCostOnly(costLabel);

  return (
    <>
      <button
        ref={buttonRef}
        type="button"
        onClick={() => {
          updateAnchor();
          setOpen((value) => !value);
        }}
        title={ariaLabel}
        aria-label={ariaLabel}
        aria-haspopup="dialog"
        aria-expanded={open}
        className={`h-[30px] rounded-full text-mc-body font-medium inline-flex items-center gap-1.5 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground-muted)] hover:text-[var(--foreground)] active:scale-95 transition ${
          limit > 0 ? 'w-[30px] justify-center' : 'px-2'
        }`}
      >
        {limit > 0 ? (
          <svg viewBox="0 0 16 16" className="h-4 w-4 -rotate-90" aria-hidden="true">
            <circle cx="8" cy="8" r={CONTEXT_RING_RADIUS} fill="none" stroke="var(--border)" strokeWidth="2" />
            <circle
              cx="8"
              cy="8"
              r={CONTEXT_RING_RADIUS}
              fill="none"
              stroke="var(--primary)"
              strokeWidth="2"
              strokeLinecap="round"
              strokeDasharray={`${((CONTEXT_RING_LENGTH * percent) / 100).toFixed(2)} ${CONTEXT_RING_LENGTH.toFixed(2)}`}
            />
          </svg>
        ) : (
          <span>{costLabel}</span>
        )}
      </button>
      {open &&
        anchor &&
        createPortal(
          <div
            ref={popoverRef}
            role="dialog"
            aria-label={t.contextPopoverAria}
            style={{ left: anchor.left, bottom: anchor.bottom, width: anchor.width }}
            className="fixed z-[60] rounded-xl border border-[var(--border)] bg-[var(--card)] p-3 text-mc-footnote leading-4 text-[var(--foreground)] shadow-lg"
          >
            {limit > 0 && (
              <div className="space-y-1.5">
                <div className="flex items-baseline justify-between gap-3">
                  <span className="shrink-0 text-[var(--foreground-muted)]">{t.contextUsedLimit}</span>
                  <span className="font-mono">{`${formatTokenCount(used)} / ${formatTokenCount(limit)} tokens`}</span>
                </div>
                <div className="flex items-baseline justify-between gap-3">
                  <span className="shrink-0 text-[var(--foreground-muted)]">{t.contextRatio}</span>
                  <span className="font-mono">{`${percent}%`}</span>
                </div>
                <div className="flex items-baseline justify-between gap-3">
                  <span className="shrink-0 text-[var(--foreground-muted)]">{t.contextRemaining}</span>
                  <span className="font-mono">{`${formatTokenCount(remaining)} tokens`}</span>
                </div>
              </div>
            )}
            {cacheRate !== null && (
              <div className="flex items-baseline justify-between gap-3 py-1">
                <span className="shrink-0 text-[var(--foreground-muted)]">{t.contextCacheHitRate}</span>
                <span className="font-mono">{cacheRate}%</span>
              </div>
            )}
            <div
              className={`flex items-baseline justify-between gap-3 ${
                limit > 0 ? 'mt-2 border-t border-[var(--border)] pt-2' : ''
              }`}
            >
              <span className="shrink-0 text-[var(--foreground-muted)]">{t.contextTurnCost}</span>
              <span className="font-mono">{costLabel}</span>
            </div>
          </div>,
          document.body
        )}
    </>
  );
};

/** 会话当前人设值：空串表示从未设置，none 表示显式无人设，两者都按「默认」处理。 */
const useThreadPersonaValue = (threadID?: string): string => {
  const { threads, currentThread } = useRemote();
  return useMemo(() => {
    if (!threadID) return '';
    const summary =
      currentThread && currentThread.id === threadID
        ? currentThread
        : threads.find((item) => item.id === threadID);
    return summary?.persona ?? '';
  }, [threadID, currentThread, threads]);
};

export interface ApplyPersonaSelectionOptions {
  threadID?: string;
  persona: string;
  personaSupported: boolean;
  onDraftPersonaChange?: (persona: string) => void;
  setThreadPersona: (persona: string) => Promise<void>;
}

/**
 * 切换人设：草稿阶段（无 threadID）只更新本地 draftPersona，不调用 threads.setPersona；
 * 已有会话则下发 RPC。
 */
export async function applyPersonaSelection({
  threadID,
  persona,
  personaSupported,
  onDraftPersonaChange,
  setThreadPersona
}: ApplyPersonaSelectionOptions): Promise<void> {
  if (!personaSupported) return;
  if (!threadID) {
    onDraftPersonaChange?.(persona);
    return;
  }
  await setThreadPersona(persona);
}

/**
 * 人设标签：与桌面端同口径，人设已被删或列表还没拉回来时退回显示 id。
 * 单独做成小组件，免得整个输入区为了摘要里的 persona 去订阅 useRemote。
 */
export const PersonaBadge: React.FC<{
  threadID?: string;
  draftPersona?: string;
  personas: RemotePersona[];
}> = ({ threadID, draftPersona, personas }) => {
  const t = useMessages(composerMessages);
  const threadPersona = useThreadPersonaValue(threadID);
  const persona = threadID ? threadPersona : (draftPersona ?? '');
  const label = useMemo(() => {
    if (!persona || persona === PERSONA_NONE_VALUE) return '';
    return personas.find((item) => item.id === persona)?.name || persona;
  }, [persona, personas]);
  if (!label) return null;
  return (
    <span
      title={t.currentPersonaTitle(label)}
      className="h-[30px] max-w-[120px] truncate rounded-full text-mc-footnote font-medium px-2 inline-flex items-center shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground-muted)]"
    >
      {label}
    </span>
  );
};

/**
 * 模型弹窗里的人设分区：列表与桌面端 renderHeaderPersonaSection 同源，但收成一行下拉，
 * 写法照同一弹窗里的「子代理档位」行：左侧标题与说明，右侧当前值加下拉箭头（原生 select）。
 * 当前人设已不在列表里时选中「默认」（与桌面端 personaMenuChecked 一致），列表为空时整块不渲染。
 */
export const PersonaSection: React.FC<{
  threadID?: string;
  draftPersona?: string;
  personas: RemotePersona[];
  saving: boolean;
  message: string | null;
  onSelect: (persona: string) => void;
}> = ({ threadID, draftPersona, personas, saving, message, onSelect }) => {
  const t = useMessages(composerMessages);
  const threadPersona = useThreadPersonaValue(threadID);
  const persona = threadID ? threadPersona : (draftPersona ?? '');
  // 当前人设已不在列表里时选中「默认」，与原平铺列表的勾选口径一致。
  const current = persona === PERSONA_NONE_VALUE ? '' : persona;
  const selected = current !== '' && personas.some((item) => item.id === current) ? current : '';
  if (personas.length === 0) return null;
  return (
    <div className="py-3">
      <div className="flex items-center justify-between gap-2">
        <span className="min-w-0">
          <span className="block text-sm font-semibold text-[var(--foreground)]">{t.personaLabel}</span>
          <span className="block text-xs text-[var(--foreground-muted)]">
            {t.personaDesc}
          </span>
        </span>
        <select
          value={selected}
          onChange={(event) => onSelect(event.target.value)}
          disabled={saving}
          aria-label={t.personaLabel}
          className={PERSONA_SELECT_CLASS}
        >
          <option value="">{t.personaDefaultOption}</option>
          {personas.map((item) => (
            <option key={item.id} value={item.id} title={item.description || undefined}>
              {item.name || item.id}
            </option>
          ))}
        </select>
      </div>
      {message && (
        <p role="alert" className="mt-2 text-mc-footnote leading-4 text-[var(--danger-foreground)]">
          {message}
        </p>
      )}
    </div>
  );
};

// React.memo：props 已在 ThreadView 稳定化，流式增量到来时输入区不再重渲染（draft 变化仍会重渲染，符合预期）。
const ThreadComposerInner = React.forwardRef<ThreadComposerHandle, ThreadComposerProps>(function ThreadComposer({
  draft,
  isSending,
  sendBlockedReason,
  isPolling,
  sendDisabled,
  attachments,
  attachmentPreviews,
  isUploadingAttachment,
  submitLabel,
  composerOptions,
  providers = [] as RemoteProviderListWithCatalog,
  composerOptionsDisabled = false,
  modelOptionsDisabled = composerOptionsDisabled,
  runningProviderID,
  composerOptionsMessage,
  attachmentsSupported = false,
  attachmentLimit,
  onComposerOptionsChange,
  onInterruptAndSend,
  interruptAndSendDisabled = false,
  isInterrupting = false,
  onDraftChange,
  onSend,
  onAddAttachments,
  onRemoveAttachment,
  placeholder,
  isRunning = false,
  quotaAccountRunning,
  quotaHasMessages,
  isSteward = false,
  onStop,
  stopDisabled = false,
  lockedModelLabel,
  projects,
  selectedProjectID,
  onSelectProject,
  threadID,
  draftPersona,
  onDraftPersonaChange,
  commandScope,
  swarmEnabled,
  swarmToggleDisabled = false,
  onToggleSwarm,
  swarmPairsAllowed = true,
  quotaScope,
  account,
  swarmBeesAccount,
  onQuotaAccountError,
  swarmBeeTiers,
  hasMessages = true,
  historyEntries
}: ThreadComposerProps, ref) {
  const t = useMessages(composerMessages);
  const c = useMessages(commonMessages);
  const {
    swarm,
    commandSnapshots,
    pinnedProjectIDs,
    recentProjectIDs,
    toggleProjectPin,
    getSwarmTiers,
    setThreadSwarmBeeTiers: setBeeTiersRpc
  } = useRemoteStatic();
  const commands = commandScope ? commandSnapshots[commandScopeKey(commandScope)]?.commands : undefined;
  const artifactTypes = commands?.find((command) => command.name === OPEN_ARTIFACT)?.artifactTypes;
  const artifact = artifactTypes?.length ? artifactDraft(draft, artifactTypes) : null;
  const prefix = artifact?.prefix ?? '';
  const visibleDraft = draft.slice(prefix.length);
  const changeVisibleDraft = useCallback((text: string) => onDraftChange(prefix + text), [onDraftChange, prefix]);
  const [activeSheet, setActiveSheet] = useState<ActiveSheetType>(null);
  const [modelSheetPage, setModelSheetPage] = useState<ModelSheetPage>('summary');
  const [activeModelSide, setActiveModelSide] = useState<'lead' | 'bees'>('lead');
  const [moreSettingsOpen, setMoreSettingsOpen] = useState(false);
  const [modelQuery, setModelQuery] = useState('');
  const [popoverAnchor, setPopoverAnchor] = useState<{
    left: number;
    bottom: number;
    maxHeight: number;
  } | null>(null);
  const modelPillRef = useRef<HTMLButtonElement | null>(null);
  const modelSheetRef = useRef<HTMLElement | null>(null);
  const modelSheetHandleRef = useRef<HTMLDivElement | null>(null);
  const closeActiveSheet = useCallback(() => setActiveSheet(null), []);
  useSheetDrag(
    modelSheetRef,
    modelSheetHandleRef,
    closeActiveSheet,
    activeSheet !== null && activeSheet !== 'project' && !(activeSheet === 'model-effort' && popoverAnchor)
  );
  const supportsMethod = useRemoteMethodSupport();
  const beeTiersSupported = supportsMethod('threads.swarm.setBeeTiers');

  // 子代理档位覆盖：草稿按档位 ID 索引，保存时整表序列化下发；基线用来判断是否有未保存改动
  const [tierPanelOpen, setTierPanelOpen] = useState(false);
  const [tiers, setTiers] = useState<RemoteSwarmTier[] | null>(null);
  const [tierDraft, setTierDraft] = useState<TierOverrideDraft>(() => parseBeeTiers(swarmBeeTiers));
  const [tierBaseline, setTierBaseline] = useState<string>(() =>
    serializeBeeTiers(parseBeeTiers(swarmBeeTiers))
  );
  const [isLoadingTiers, setIsLoadingTiers] = useState(false);
  const [isSavingTiers, setIsSavingTiers] = useState(false);
  const [tierError, setTierError] = useState<string | null>(null);
  const [tierNotice, setTierNotice] = useState<string | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement | null>(null);
  const suggestionListID = useId();
  const toolbarRef = useRef<HTMLDivElement | null>(null);
  useOverflowFade(toolbarRef);

  useEffect(() => {
    let last: number | null = null;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || event.defaultPrevented || event.ctrlKey || event.metaKey ||
          event.altKey || event.shiftKey || isImeComposing(event) || !isRunning || isSteward ||
          !onStop || stopDisabled || document.querySelector('[role="dialog"]') ||
          !textareaRef.current || textareaRef.current.offsetParent === null) {
        last = null;
        return;
      }
      const next = nextStopPress(last, Date.now());
      last = next.last;
      if (next.fire) onStop();
    };
    document.addEventListener('keydown', handleKeyDown);
    return () => document.removeEventListener('keydown', handleKeyDown);
  }, [isRunning, isSteward, onStop, stopDisabled]);

  // 方向键历史导航状态（对应 internal/ui/composer_history.go:7 的 composerHistoryState）
  const [historyState, setHistoryState] = useState<ComposerHistoryState>(emptyComposerHistoryState);
  // 长文本粘贴：占位符 -> 原文，序号从 1 自增（对应 internal/ui/composer_paste.go:34）
  const [pastedPlaceholders, setPastedPlaceholders] = useState<Record<string, string>>({});
  const pastedSeqRef = useRef(0);
  // 草稿上方的会话引用胶囊（对应 internal/ui/composer.go:520 的 draftThreadMentions）
  const [draftThreadMentions, setDraftThreadMentions] = useState<DraftThreadMention[]>([]);
  // 回填历史后要把光标移到文末：用请求计数器触发，避免 draft 未变（回填同一段文本）时光标不动
  const pendingCaretRef = useRef<number | null>(null);
  const [caretRequestID, setCaretRequestID] = useState(0);

  const requestCaret = useCallback((caret: number) => {
    pendingCaretRef.current = caret;
    setCaretRequestID((id) => id + 1);
  }, []);

  useEffect(() => {
    if (pendingCaretRef.current === null) return;
    const caret = pendingCaretRef.current;
    pendingCaretRef.current = null;
    const element = textareaRef.current;
    if (!element) return;
    element.setSelectionRange(caret, caret);
  }, [caretRequestID]);

  // 切换会话时退出历史导航、清空粘贴映射与会话引用（对应 internal/ui/composer.go:510：不把上一个会话的输入带过来）
  useEffect(() => {
    setHistoryState(emptyComposerHistoryState);
    setPastedPlaceholders({});
    setDraftThreadMentions([]);
    pastedSeqRef.current = 0;
  }, [threadID]);

  // 草稿随发送清空时一并丢弃粘贴映射（对应 internal/ui/composer.go:429 清空草稿时重置输入区状态）
  useEffect(() => {
    if (draft !== '') return;
    setPastedPlaceholders((previous) => (Object.keys(previous).length === 0 ? previous : {}));
  }, [draft]);

  // 发送前把占位符展开成原文：先写回草稿，让调用方的 draftRef 立刻拿到全文，再走原有发送回调。
  // 提交表单、⌘/Ctrl+Enter、中断并发送这三条发送路径都经过这里（对应 internal/ui/model.go:1920 等处的展开）。
  // 会话引用链接只作为 overrideText 传给发送回调、不写回草稿：发送失败时输入框里仍是原文。
  const sendWithExpandedPaste = useCallback(
    (send: (overrideText?: string) => void | Promise<boolean | void>) => {
      const expanded = expandPastedText(draft, pastedPlaceholders);
      if (expanded !== draft) onDraftChange(expanded);
      const mentions = draftThreadMentions;
      if (mentions.length === 0) {
        void send();
        return;
      }
      void (async () => {
        try {
          const accepted = await send(linkDraftThreadMentions(expanded, mentions));
          // 发送被受理后才消费引用胶囊（与桌面端一致）：失败时保留，方便重发
          if (accepted !== false) setDraftThreadMentions([]);
        } catch {
          // 发送回调自身已负责错误提示，这里只避免未捕获的 Promise 拒绝
        }
      })();
    },
    [draft, draftThreadMentions, onDraftChange, pastedPlaceholders]
  );

  // 点胶囊上的 ✕ 移除对应会话引用
  const handleRemoveDraftThreadMention = useCallback((mentionThreadID: string) => {
    setDraftThreadMentions((previous) => previous.filter((mention) => mention.threadID !== mentionThreadID));
  }, []);

  // 宿主推送的会话摘要变了就以它为准（整表覆盖，不能只合并本地的改动）
  useEffect(() => {
    const parsed = parseBeeTiers(swarmBeeTiers);
    setTierDraft(parsed);
    setTierBaseline(serializeBeeTiers(parsed));
  }, [swarmBeeTiers, threadID]);

  const loadSwarmTiers = useCallback(async () => {
    setIsLoadingTiers(true);
    setTierError(null);
    try {
      const result = await getSwarmTiers();
      setTiers(result.tiers);
    } catch (err) {
      setTiers([]);
      setTierError(err instanceof Error ? err.message : t.loadTiersFailed);
    } finally {
      setIsLoadingTiers(false);
    }
  }, [getSwarmTiers, t.loadTiersFailed]);

  useEffect(() => {
    if (tierPanelOpen && tiers === null) void loadSwarmTiers();
  }, [loadSwarmTiers, tierPanelOpen, tiers]);

  const updateTierDraft = useCallback((tierIDKey: string, field: 'provider' | 'model', value: string) => {
    setTierDraft((previous) => {
      const nextEntry: Record<string, unknown> = { ...(previous[tierIDKey] ?? {}), [field]: value };
      // 清空输入等于取消该字段的覆盖
      if (!value.trim()) delete nextEntry[field];
      const next: TierOverrideDraft = { ...previous };
      if (Object.keys(nextEntry).length > 0) next[tierIDKey] = nextEntry;
      else delete next[tierIDKey];
      return next;
    });
    setTierNotice(null);
  }, []);

  // 切换 provider 时顺带清掉不属于新 provider 的 model 覆盖，避免留下无效组合
  const applyTierProvider = useCallback(
    (tierIDKey: string, providerID: string) => {
      setTierDraft((previous) => {
        const nextEntry: Record<string, unknown> = { ...(previous[tierIDKey] ?? {}) };
        if (providerID.trim()) nextEntry.provider = providerID;
        else delete nextEntry.provider;
        const nextModels = providers.find((candidate) => candidate.id === providerID)?.models ?? [];
        const currentModel = typeof nextEntry.model === 'string' ? nextEntry.model : '';
        if (currentModel && !nextModels.some((candidate) => candidate.id === currentModel)) {
          delete nextEntry.model;
        }
        const next: TierOverrideDraft = { ...previous };
        if (Object.keys(nextEntry).length > 0) next[tierIDKey] = nextEntry;
        else delete next[tierIDKey];
        return next;
      });
      setTierNotice(null);
    },
    [providers]
  );

  const resetTierDraft = useCallback((tierIDKey: string) => {
    setTierDraft((previous) => {
      if (!previous[tierIDKey]) return previous;
      const next = { ...previous };
      delete next[tierIDKey];
      return next;
    });
    setTierNotice(null);
  }, []);

  const handleSaveTiers = useCallback(async () => {
    if (isSavingTiers || !threadID) return;
    setIsSavingTiers(true);
    setTierError(null);
    setTierNotice(null);
    try {
      const payload = serializeBeeTiers(tierDraft);
      await setBeeTiersRpc({ threadID, beeTiers: payload, actionID: makeActionID() });
      setTierBaseline(payload);
      setTierNotice(payload ? t.savedTierOverrides : t.restoredDefaultTiers);
    } catch (err) {
      setTierError(err instanceof Error ? err.message : t.saveTierOverridesFailed);
    } finally {
      setIsSavingTiers(false);
    }
  }, [isSavingTiers, setBeeTiersRpc, t, threadID, tierDraft]);

  const tierDirty = serializeBeeTiers(tierDraft) !== tierBaseline;

  const { triggerInfo, artifactPicker, deleteToken, suggestionItems, suggestionIndex, showSuggestions, suggestionFootnote, commandTriggerLoading,
    isLoadingSuggestions, handleSelectSuggestion, resetTrigger, checkTrigger, setSelectedSuggestionIndex, commandsSupported } =
    useComposerCompletions({ draft: visibleDraft, threadID, selectedProjectID, commandScope, providers, isRunning,
      artifactSelected: Boolean(artifact), textareaRef, onDraftChange: changeVisibleDraft, setDraftThreadMentions });

  // Auto-grow textarea height
  useEffect(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.style.height = 'auto';
    el.style.height = `${Math.min(el.scrollHeight, 140)}px`;
  }, [draft]);

  // 快捷回复点击后聚焦输入框并定位到末尾（桌面端 applyQuickReply 同义：只填草稿、不发送）
  const focusComposer = useCallback(() => {
    const el = textareaRef.current;
    if (!el) return;
    el.focus();
    const end = el.value.length;
    el.setSelectionRange(end, end);
  }, []);

  // 引用到回复：空草稿直接置为引用块，否则去掉草稿尾部换行后用空行分隔追加，然后聚焦输入框。
  // 与桌面 quoteIntoDraft 一致：引用文本不改写，只加前缀（对应 internal/ui/timeline_menu.go:35）。
  const insertDraft = useCallback(
    (text: string) => {
      const quoted = quoteForDraft(text);
      if (!quoted) return;
      const base = visibleDraft.replace(/\n+$/, '');
      changeVisibleDraft(base ? `${base}\n\n${quoted}` : quoted);
      requestAnimationFrame(focusComposer);
    },
    [visibleDraft, changeVisibleDraft, focusComposer]
  );

  useImperativeHandle(ref, () => ({ insertDraft, focus: focusComposer }), [insertDraft, focusComposer]);

  const provider = providers.find((candidate) => candidate.id === composerOptions?.provider) ??
    providers.find((candidate) => candidate.models.some((model) => model.isDefault)) ??
    providers[0];
  const model = provider?.models.find((candidate) => candidate.id === composerOptions?.model) ??
    provider?.models.find((candidate) => candidate.isDefault) ??
    provider?.models[0];
  // 档位为空表示 CLI 默认，不是最低档；没有显式选择时宿主发送空档位，不显示成偏好档位
  const effort = composerOptions?.effort ?? '';
  const fastMode = composerOptions?.fastMode ?? false;

  const imagesUnsupported = provider?.supportsImages === false;
  const swarmPairs = swarmPairsAllowed && swarm?.enabled ? swarm.pairs : [];
  const activePair = swarmPairs.find((pair) => pair.id === composerOptions?.swarmPairID);
  // 组合标题与桌面 swarmPairTitle 一致：主导显示名 + 执行显示名，未指定时写占位词
  const pairName = (pair: RemoteSwarmPair) => {
    if (pair.name) return pair.name;
    return `${modelShortDisplayName(providers, pair.provider, pair.leadModel) || t.anyModel} + ${
      modelShortDisplayName(providers, pair.workerProvider ?? pair.provider, pair.workerModel) || t.followLead
    }`;
  };
  // 组合的全名：胶囊 title 用，可见文字只放短名
  const pairFullName = (pair: RemoteSwarmPair) =>
    pair.name ||
    `${modelDisplayName(providers, pair.provider, pair.leadModel) || t.anyModel} + ${
      modelDisplayName(providers, pair.workerProvider ?? pair.provider, pair.workerModel) || t.followLead
    }`;
  const pairDetail = (pair: RemoteSwarmPair) => {
    const leadModelLabel = modelShortDisplayName(providers, pair.provider, pair.leadModel);
    const lead = [leadModelLabel || providers.find((p) => p.id === pair.provider)?.name, pair.leadEffort]
      .filter(Boolean)
      .join(' · ');
    const worker = modelShortDisplayName(providers, pair.workerProvider ?? pair.provider, pair.workerModel) ||
      (pair.workerProvider ? providers.find((p) => p.id === pair.workerProvider)?.name : null);
    return worker ? `${lead} → ${worker}` : lead;
  };

  // 编排开关的唯一真值：草稿页由 composerOptions 承载，已开始的会话则以宿主下发的 swarmEnabled 为准（
  // 来自 swarmState / 会话摘要）。开关、子代理 tab、档位入口、模型胶囊必须读同一个值，否则会出现
  // 打开开关 tab 不出现、关闭后 tab 也不消失。
  const swarmOn = swarmEnabled ?? (composerOptions?.swarmEnabled === true);
  const beesAllowed = swarmPairsAllowed && Boolean(swarm?.enabled) && swarmOn;
  const effectiveSide = modelSheetPage === 'bees' && beesAllowed ? 'bees' : 'lead';
  // 编排关掉后，激活侧退回主代理，停在子代理页则退回摘要页
  useEffect(() => {
    if (beesAllowed) return;
    setActiveModelSide('lead');
    if (modelSheetPage === 'bees') setModelSheetPage('summary');
  }, [beesAllowed, modelSheetPage]);
  // 档位覆盖按会话存：没有会话、编排未开启或宿主不支持时不显示入口
  const tiersSectionVisible = beesAllowed && Boolean(threadID) && beeTiersSupported;

  // 宽屏浮层锚点：贴在模型胶囊上方；窄屏返回 null，继续走底部 sheet。
  const computePopoverAnchor = useCallback(() => {
    if (!window.matchMedia('(min-width: 900px)').matches) return null;
    const button = modelPillRef.current;
    if (!button) return null;
    const rect = button.getBoundingClientRect();
    const width = Math.min(440, window.innerWidth - 32);
    const left = Math.min(Math.max(rect.left, 16), window.innerWidth - width - 16);
    return {
      left,
      bottom: window.innerHeight - rect.top + 8,
      maxHeight: rect.top - 16
    };
  }, []);

  // 窗口尺寸变化时重新贴合胶囊，收起后不再监听。
  useEffect(() => {
    if (activeSheet !== 'model-effort') return;
    const handleResize = () => setPopoverAnchor(computePopoverAnchor());
    window.addEventListener('resize', handleResize);
    return () => window.removeEventListener('resize', handleResize);
  }, [activeSheet, computePopoverAnchor]);

  // 所有 sheet 都支持 Esc 关闭；模型浮层的二级页先退回摘要页。中文输入法组字时不拦截。
  useEffect(() => {
    if (activeSheet === null) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape' || isImeComposing(event)) return;
      if (activeSheet === 'model-effort') {
        const next = modelSheetPageOnEscape(modelSheetPage);
        if (next !== null) {
          setModelSheetPage(next);
          setModelQuery('');
          return;
        }
      }
      setActiveSheet(null);
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [activeSheet, modelSheetPage]);

  const beesProvider = composerOptions?.swarmBeesProvider
    ? providers.find((candidate) => candidate.id === composerOptions.swarmBeesProvider)
    : undefined;
  const beesModel = beesProvider?.models.find((candidate) => candidate.id === composerOptions?.swarmBeesModel)
    ?? (composerOptions?.swarmBeesModel
      ? providers.flatMap((candidate) => candidate.models).find((candidate) => candidate.id === composerOptions?.swarmBeesModel)
      : undefined);

  const beesModelName = useMemo(() => {
    if (!composerOptions?.swarmBeesModel) return null;
    return beesModel?.name ??
      modelDisplayName(
        providers,
        composerOptions.swarmBeesProvider ?? composerOptions.provider,
        composerOptions.swarmBeesModel
      );
  }, [composerOptions?.swarmBeesModel, composerOptions?.swarmBeesProvider, composerOptions?.provider, beesModel, providers]);

  const selectBees = (providerID: string, modelID: string) => {
    if (!onComposerOptionsChange) return;
    onComposerOptionsChange({
      ...composerOptions,
      swarmBeesProvider: providerID,
      swarmBeesModel: modelID,
      swarmBeesEffort: providers.find((candidate) => candidate.id === providerID)?.models
        .find((candidate) => candidate.id === modelID)?.preferredEffort ?? undefined,
      swarmPairID: undefined,
      swarmEnabled: true
    });
    setModelQuery('');
  };

  const selectBeesEffort = (nextEffort: string) => {
    if (!onComposerOptionsChange) return;
    onComposerOptionsChange({
      ...composerOptions,
      swarmBeesEffort: nextEffort || undefined,
      swarmPairID: undefined
    });
  };

  const selectProviderAndModel = (providerID: string, modelID: string) => {
    if (!onComposerOptionsChange) return;
    const nextProvider = providers.find((candidate) => candidate.id === providerID);
    const nextModel = nextProvider?.models.find((candidate) => candidate.id === modelID) ??
      nextProvider?.models.find((candidate) => candidate.isDefault) ??
      nextProvider?.models[0];
    onComposerOptionsChange({
      ...composerOptions,
      provider: providerID,
      model: nextModel?.id,
      // 换模型时取该模型的偏好档位，胶囊显示的就是实际发送的档位；普通模型即退出编排组合
      effort: nextModel?.preferredEffort ?? undefined,
      fastMode: undefined,
      swarmPairID: undefined
    });
    // 选择后清空搜索，sheet 保持打开。
    setModelQuery('');
  };

  const selectPair = (pair: RemoteSwarmPair) => {
    if (!onComposerOptionsChange) return;
    const leadModel = providers.find((candidate) => candidate.id === pair.provider)?.models
      .find((candidate) => candidate.id === pair.leadModel);
    onComposerOptionsChange({
      ...composerOptions,
      provider: pair.provider,
      model: pair.leadModel ?? undefined,
      effort: pair.leadEffort ?? leadModel?.preferredEffort ?? undefined,
      fastMode: undefined,
      swarmPairID: pair.id,
      swarmEnabled: true,
      swarmBeesProvider: pair.workerProvider ?? (pair.workerModel ? pair.provider : undefined),
      swarmBeesModel: pair.workerModel ?? undefined,
      swarmBeesEffort: undefined
    });
  };

  const selectEffort = (nextEffort: string) => {
    if (!onComposerOptionsChange) return;
    onComposerOptionsChange({
      ...composerOptions,
      effort: nextEffort || undefined
    });
  };

  const selectInteractionMode = (mode: RemoteComposerOptions['interactionMode']) => {
    if (!onComposerOptionsChange) return;
    onComposerOptionsChange({
      ...composerOptions,
      interactionMode: mode || undefined
    });
    setActiveSheet(null);
  };

  const selectRuntimeMode = (mode: RemoteComposerOptions['runtimeMode']) => {
    if (!onComposerOptionsChange) return;
    onComposerOptionsChange({
      ...composerOptions,
      runtimeMode: mode || undefined
    });
    setActiveSheet(null);
  };

  // 人设：宿主同时声明 providers.personas 与 threads.setPersona 才有入口，旧宿主整块隐藏。
  const {
    personas: personaOptions,
    loading: personaLoading,
    setPersona: setThreadPersona,
    supported: personaSupported
  } = useThreadPersonas(threadID, composerOptions?.provider, composerOptions?.model);
  const [personaMessage, setPersonaMessage] = useState<string | null>(null);
  // 切换中禁用下拉，避免连点重复下发写入
  const [personaSwitching, setPersonaSwitching] = useState(false);

  // 草稿阶段换模型后，若原先选中的人设不在新模型列表里则清空，避免带无效人设去创建会话
  useEffect(() => {
    if (threadID || !draftPersona || personaLoading || !onDraftPersonaChange) return;
    if (personaOptions.some((item) => item.id === draftPersona)) return;
    onDraftPersonaChange('');
  }, [draftPersona, onDraftPersonaChange, personaLoading, personaOptions, threadID]);

  const selectPersona = async (persona: string) => {
    if (!personaSupported) return;
    setPersonaMessage(null);
    if (!threadID) {
      if (composerOptionsDisabled) return;
      await applyPersonaSelection({
        threadID,
        persona,
        personaSupported,
        onDraftPersonaChange,
        setThreadPersona
      });
      return;
    }
    setPersonaSwitching(true);
    try {
      await applyPersonaSelection({
        threadID,
        persona,
        personaSupported,
        onDraftPersonaChange,
        setThreadPersona
      });
      // 人设入口就在模型弹窗里，切换后不关闭弹窗，让下拉里的当前值留在原地可见。
    } catch (err) {
      // 失败时留在菜单里提示，别让用户以为已经切好了。
      setPersonaMessage(
        err instanceof Error && err.message
          ? t.switchPersonaFailedWithReason(err.message)
          : t.switchPersonaFailed
      );
    } finally {
      setPersonaSwitching(false);
    }
  };

  // 运行中发精确的本地命令（/plan、/compact）走排队，本轮结束后由宿主执行；不能用“中断并发送”。
  const queuesLocalCommand = commandsSupported && isRunning && localCommandName(draft) !== null;
  const queueSendLabel = queuesLocalCommand ? t.queueLocalCommand : t.queueSend;

  // 主代理与子代理的短名：胶囊和摘要行只放短名，全名走 title 供悬停查看
  const leadModelShortName = provider
    ? modelShortDisplayName(providers, provider.id, model?.id) || model?.name || provider.name
    : '';
  const beesModelShortName = composerOptions?.swarmBeesModel
    ? modelShortDisplayName(
        providers,
        composerOptions.swarmBeesProvider ?? composerOptions.provider,
        composerOptions.swarmBeesModel
      ) || beesModelName
    : null;
  // 胶囊按钮的可见文字，同时给 aria-label 拼后缀用
  const modelPillLabel = activePair
    ? t.swarmPairPrefix(pairName(activePair))
    : `${leadModelShortName}${beesAllowed && beesModelShortName ? ` → ${beesModelShortName}` : ''}`;
  // 悬停提示用全名，胶囊里的短名省略了品牌与附加说明
  const modelPillFullName = activePair
    ? t.swarmPairPrefix(pairFullName(activePair))
    : `${model?.name || provider?.name || ''}${beesAllowed && beesModelName ? ` → ${beesModelName}` : ''}`;
  const modelPillSuffix = `${effort ? ` · ${effort}` : ''}${fastMode ? ' · ⚡' : ''}`;
  const modePillLabel = modeLabel(composerOptions?.interactionMode, t);
  const permissionPillLabel = permissionLabel(composerOptions?.runtimeMode, t);

  // 当前会话正在用的 provider：桌面设置里关掉了也要留在列表里显示
  const currentProviderID = composerOptions?.provider ?? provider?.id;
  const providerVisible = useCallback(
    (candidate: RemoteProvider, keepID?: string) =>
      candidate.enabled !== false || candidate.id === currentProviderID || candidate.id === keepID,
    [currentProviderID]
  );

  // 选择器分区：同一套纯函数产出「当前 / 收藏 / 按 Agent 分组」。
  const pickerSections = useMemo(() => {
    // 子代理侧：当前已选的 provider 即使被禁用也要留在列表里可见
    const pinnedProviderID = effectiveSide === 'bees' ? composerOptions?.swarmBeesProvider : undefined;
    const current = effectiveSide === 'bees'
      ? composerOptions?.swarmBeesProvider && composerOptions?.swarmBeesModel
        ? { provider: composerOptions.swarmBeesProvider, model: composerOptions.swarmBeesModel }
        : null
      : provider && model
        ? { provider: provider.id, model: model.id }
        : null;
    return buildPickerSections({
      providers,
      query: modelQuery,
      isProviderVisible: (candidate) => providerVisible(candidate, pinnedProviderID),
      current
    });
  }, [
    composerOptions?.swarmBeesProvider,
    composerOptions?.swarmBeesModel,
    effectiveSide,
    model,
    modelQuery,
    provider,
    providerVisible,
    providers
  ]);

  const pickableProjectList = useMemo(() => (projects ? pickableProjects(projects) : []), [projects]);
  const currentProject = projects?.find((p) => p.id === selectedProjectID);

  // 编排模板区块：摘要页里模型入口行上方
  const swarmTemplateHeader = swarmPairs.length > 0 ? (
    <div className="space-y-1">
      <div className="text-mc-caption font-semibold text-[var(--foreground-muted)] px-1 uppercase tracking-wide">
        {t.swarmPairsTitle}
      </div>
      <div className="sheet-actions !mt-1">
        {swarmPairs.map((pair) => {
          const unavailableReason = pairUnavailableReason(pair, providers);
          const unavailable = unavailableReason !== null;
          return (
            <button
              key={pair.id}
              type="button"
              disabled={unavailable}
              title={pairFullName(pair)}
              className="sheet-action justify-between disabled:opacity-40"
              onClick={() => selectPair(pair)}
            >
              <div className="min-w-0 text-left">
                <div className="font-semibold text-sm text-[var(--foreground)] truncate">{pairName(pair)}</div>
                <div className="text-xs text-[var(--foreground-muted)] truncate">
                  {unavailable
                    ? unavailableReason
                    : `${pairDetail(pair)}${pair.maxBees !== null ? t.swarmPairMaxBees(pair.maxBees) : ''}`}
                </div>
              </div>
              {activePair?.id === pair.id && <CheckCircleIcon className="w-4 h-4 text-[var(--primary)] shrink-0" />}
            </button>
          );
        })}
      </div>
    </div>
  ) : null;

  // 子代理侧模型列表顶部：跟随主代理模型
  const followLeadHeader = (
    <div className="sheet-actions !mt-0">
      <button
        type="button"
        className="sheet-action justify-between"
        onClick={() => {
          // 选完自动回到摘要页，让当前值在一级页立即可见。
          setModelSheetPage('summary');
          setModelQuery('');
          if (!onComposerOptionsChange) return;
          onComposerOptionsChange({
            ...composerOptions,
            swarmBeesProvider: undefined,
            swarmBeesModel: undefined,
            swarmBeesEffort: undefined,
            swarmPairID: undefined
          });
        }}
      >
        <div className="font-semibold text-sm text-[var(--foreground)]">{t.followLeadModel}</div>
        {!composerOptions?.swarmBeesProvider && (
          <CheckCircleIcon className="w-4 h-4 text-[var(--primary)] shrink-0" />
        )}
      </button>
    </div>
  );

  // 运行中且没有草稿/附件时，「主按钮」本身就是停止键；否则主按钮是发送键，
  // 运行中再在旁边显示一个独立的停止键（与改版前的布局一致）。
  const primaryActionStops = Boolean(isRunning && !isSteward && !draft.trim() && attachments.length === 0);
  const { attachmentsAvailable, attachNotice, isDraggingFiles, dragDepthRef, setIsDraggingFiles, handlePickedAttachments } =
    useComposerAttachments({ attachmentsSupported, isUploadingAttachment, attachments, attachmentLimit, imagesUnsupported, onAddAttachments });

  return (
    <div
      className="shrink-0 px-3 sm:px-4 pt-1"
      style={{ paddingBottom: 'var(--composer-bottom-inset, max(16px, env(safe-area-inset-bottom, 0px)))' }}
    >
      <QuickReplyBar
        draft={draft}
        isRunning={isRunning}
        attachmentCount={attachments.length}
        hasMessages={hasMessages}
        onDraftChange={onDraftChange}
        onFocusComposer={focusComposer}
      />
      {/* 提示行和额度条都悬浮在表单外，不占文档流。 */}
      <div className="relative">
      <form
        onSubmit={(event) => {
          event.preventDefault();
          if (primaryActionStops) {
            onStop?.();
          } else if (!sendDisabled) {
            sendWithExpandedPaste(onSend);
          }
        }}
        onDragEnter={(event) => {
          const intent = fileDragIntent(event.dataTransfer.types, attachmentsAvailable);
          if (!intent.preventDefault) return;
          event.preventDefault();
          if (!intent.acceptsFiles) return;
          dragDepthRef.current += 1;
          setIsDraggingFiles(true);
        }}
        onDragOver={(event) => {
          const intent = fileDragIntent(event.dataTransfer.types, attachmentsAvailable);
          if (!intent.preventDefault) return;
          event.preventDefault();
          if (!intent.acceptsFiles) return;
          event.dataTransfer.dropEffect = 'copy';
        }}
        onDragLeave={(event) => {
          if (!Array.from(event.dataTransfer.types).includes('Files')) return;
          dragDepthRef.current = Math.max(0, dragDepthRef.current - 1);
          if (dragDepthRef.current === 0) setIsDraggingFiles(false);
        }}
        onDrop={(event) => {
          const intent = fileDragIntent(event.dataTransfer.types, attachmentsAvailable);
          if (!intent.preventDefault) return;
          event.preventDefault();
          if (!intent.acceptsFiles) return;
          dragDepthRef.current = 0;
          setIsDraggingFiles(false);
          handlePickedAttachments(event.dataTransfer.files);
        }}
        className={`composer-card rounded-3xl bg-[var(--composer-surface)] border ${isDraggingFiles && attachmentsAvailable ? 'border-[var(--primary)]' : 'border-[var(--input-border)]'} backdrop-blur-md p-2.5 shadow-sm min-w-0 relative`}
      >
        {/* @ 文件 / 斜杠命令 / $ 技能 / # 模型 补全建议弹层 */}
        {showSuggestions && triggerInfo && (
          <CommandSuggestions
            listID={suggestionListID}
            trigger={triggerInfo.trigger}
            title={artifactPicker ? t.artifactTypeTitle : undefined}
            suggestions={suggestionItems}
            selectedIndex={suggestionIndex}
            onSelect={handleSelectSuggestion}
            onHighlight={setSelectedSuggestionIndex}
            onClose={resetTrigger}
            isLoading={triggerInfo.trigger === '@' ? isLoadingSuggestions : Boolean(commandTriggerLoading)}
            footnote={suggestionFootnote}
          />
        )}

        {/* 已添加的附件：图片显示缩略图，其余显示文件名与大小 */}
        <ComposerAttachmentStrip
          attachments={attachments}
          attachmentPreviews={attachmentPreviews}
          onRemoveAttachment={onRemoveAttachment}
        />

        {/* 已选中的会话引用：草稿上方一排「@标题」胶囊（对应 internal/ui/composer.go:302 的 renderDraftThreadMentions） */}
        <ThreadMentionChips
          mentions={draftThreadMentions}
          onRemove={handleRemoveDraftThreadMention}
          className="px-1 pb-2"
        />
        {artifact && (
          <button
            type="button"
            aria-label={t.removeArtifactTypeAria(artifact.label)}
            onClick={() => { onDraftChange(visibleDraft); focusComposer(); }}
            className="secondary-button ms-1 min-h-[36px] gap-1 rounded-full px-2.5 text-mc-footnote"
          >
            {artifact.label}
            <XMarkIcon className="h-3.5 w-3.5" aria-hidden="true" />
          </button>
        )}

        {/* Textarea */}
        <textarea
          ref={textareaRef}
          value={visibleDraft}
          onChange={(event) => {
            const value = event.target.value;
            const cursor = event.target.selectionStart ?? value.length;
            // 用户改动了回填的历史文本就退出导航，保留已输入的文本（对应 internal/ui/composer.go:804）
            if (historyState.index !== 0 && value !== historyState.recalled) {
              setHistoryState(composerHistoryReset());
            }
            changeVisibleDraft(value);
            checkTrigger(value, cursor);
          }}
          onPaste={(event) => {
            // 附件可用时将粘贴的文件交给上传入口。
            const clipboard = event.clipboardData;
            if (!clipboard) return;
            if (clipboard.files.length > 0) {
              if (attachmentsAvailable) {
                event.preventDefault();
                handlePickedAttachments(clipboard.files);
              }
              return;
            }
            const pasted = clipboard.getData('text/plain');
            if (!pasted || !isLongPastedText(pasted)) return;
            event.preventDefault();
            const target = event.currentTarget;
            const start = target.selectionStart ?? visibleDraft.length;
            const end = target.selectionEnd ?? start;
            const { seq, label } = nextPastedPlaceholder(pastedSeqRef.current, pasted);
            pastedSeqRef.current = seq;
            const inserted = insertPlaceholderAt(visibleDraft, start, end, label);
            setPastedPlaceholders((previous) => ({ ...previous, [label]: pasted }));
            setHistoryState(composerHistoryReset());
            requestCaret(inserted.caret);
            changeVisibleDraft(inserted.text);
          }}
          onSelect={(event) => {
            const value = event.currentTarget.value;
            const cursor = event.currentTarget.selectionStart ?? value.length;
            checkTrigger(value, cursor);
          }}
          onKeyUp={(event) => {
            if (
              event.key === 'ArrowLeft' ||
              event.key === 'ArrowRight' ||
              event.key === 'Home' ||
              event.key === 'End'
            ) {
              const value = event.currentTarget.value;
              const cursor = event.currentTarget.selectionStart ?? value.length;
              checkTrigger(value, cursor);
            }
          }}
          onClick={(event) => {
            const value = event.currentTarget.value;
            const cursor = event.currentTarget.selectionStart ?? value.length;
            checkTrigger(value, cursor);
          }}
          onKeyDown={(event) => {
            const { selectionStart, selectionEnd } = event.currentTarget;
            if (selectionStart === selectionEnd && !isImeComposing(event) && !event.altKey &&
                !event.ctrlKey && !event.metaKey && !event.shiftKey &&
                (event.key === 'Backspace' || event.key === 'Delete')) {
              if (event.key === 'Backspace' && selectionStart === 0 && artifact) {
                event.preventDefault();
                onDraftChange(visibleDraft);
                return;
              }
              const deletion = deleteToken(selectionStart, event.key);
              if (deletion) {
                event.preventDefault();
                changeVisibleDraft(deletion.text);
                requestCaret(deletion.caret);
                resetTrigger();
                return;
              }
            }
            if (showSuggestions && suggestionItems.length > 0 && !isImeComposing(event)) {
              if (event.key === 'ArrowDown') {
                event.preventDefault();
                setSelectedSuggestionIndex((suggestionIndex + 1) % suggestionItems.length);
                return;
              }
              if (event.key === 'ArrowUp') {
                event.preventDefault();
                setSelectedSuggestionIndex((suggestionIndex - 1 + suggestionItems.length) % suggestionItems.length);
                return;
              }
              if (event.key === 'Enter' || event.key === 'Tab') {
                event.preventDefault();
                handleSelectSuggestion(suggestionItems[suggestionIndex]);
                return;
              }
              if (event.key === 'Escape') {
                event.preventDefault();
                resetTrigger();
                return;
              }
            }
            // 方向键历史导航：首行 ↑ 翻更旧、末行 ↓ 翻更新（对应 internal/ui/composer.go:832）。
            // 补全菜单打开时方向键已在上面归菜单，这里只在无修饰键、无选区、有历史时生效。
            if (
              !isImeComposing(event) &&
              !event.shiftKey &&
              !event.altKey &&
              !event.metaKey &&
              !event.ctrlKey &&
              (event.key === 'ArrowUp' || event.key === 'ArrowDown') &&
              event.currentTarget.selectionStart === event.currentTarget.selectionEnd &&
              (!artifact || historyState.index !== 0) && (historyEntries?.length ?? 0) > 0
            ) {
              const entries = historyEntries ?? [];
              const text = event.currentTarget.value;
              const caret = event.currentTarget.selectionStart ?? 0;
              const move =
                event.key === 'ArrowUp'
                  ? caretOnFirstLine(text, caret)
                    ? composerHistoryPrev(historyState, entries, prefix + text)
                    : null
                  : caretOnLastLine(text, caret) && historyState.index !== 0
                  ? composerHistoryNext(historyState, entries)
                  : null;
              if (move) {
                event.preventDefault();
                setHistoryState(move.state);
                requestCaret(move.text.length);
                onDraftChange(move.text);
                return;
              }
            }
            // Esc 退出历史导航并恢复进入导航前的草稿（对应 internal/ui/composer.go:857）
            if (event.key === 'Escape' && !isImeComposing(event) && historyState.index !== 0) {
              const restored = composerHistoryRestore(historyState);
              if (restored) {
                event.preventDefault();
                setHistoryState(restored.state);
                requestCaret(restored.text.length);
                onDraftChange(restored.text);
                return;
              }
            }
            if (event.key === 'Enter' && (event.metaKey || event.ctrlKey) && !isImeComposing(event)) {
              event.preventDefault();
              if (!sendDisabled) sendWithExpandedPaste(onSend);
            }
          }}
          rows={1}
          aria-label={t.composerInputAria}
          aria-autocomplete="list"
          aria-controls={showSuggestions ? suggestionListID : undefined}
          aria-activedescendant={showSuggestions && suggestionItems.length ? `${suggestionListID}-${suggestionIndex}` : undefined}
          placeholder={placeholder ?? t.composerPlaceholder}
          className="composer-input w-full bg-transparent border-0 outline-none resize-none text-[16px] leading-[22px] text-[var(--foreground)] placeholder:text-[var(--foreground-muted)] px-1.5 py-1 max-h-36 min-h-[44px]"
        />

        {/* Controls row */}
        <div className="flex items-center justify-between gap-1.5 pt-1.5 min-w-0">
          {/* Horizontally scrollable row of compact pills */}
          <div
            ref={toolbarRef}
            className="overflow-fade flex items-center gap-1.5 flex-nowrap overflow-x-auto no-scrollbar flex-1 min-w-0 py-0.5"
          >
            {/* Attach File Pill：任意文件都可添加，图片由宿主压缩后上传 */}
            {attachmentsSupported && (
              <ComposerAttachButton
                disabled={!attachmentsAvailable}
                title={imagesUnsupported ? t.addAttachmentNoImages : t.addAttachment}
                onPicked={handlePickedAttachments}
              />
            )}

            {/* Project Picker Pill (when projects available in DraftView) */}
            {pickableProjectList.length > 0 && onSelectProject && (
              <button
                type="button"
                onClick={() => setActiveSheet('project')}
                className="h-[30px] rounded-full text-mc-body font-medium px-2.5 inline-flex items-center gap-1 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground)] hover:bg-[var(--card-alt,var(--card))] active:scale-95 transition"
              >
                <span className="truncate max-w-[120px]">{currentProject?.name || t.selectProject}</span>
                <ChevronDownIcon className="w-3 h-3 text-[var(--foreground-muted)]" />
              </button>
            )}

            {/* Unified Model · Effort Pill（子代理页模型固定，只做静态展示） */}
            {lockedModelLabel && (
              <span className="h-[30px] rounded-full text-mc-body font-medium px-2.5 inline-flex items-center gap-1 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground-muted)] max-w-[160px] sm:max-w-[200px]">
                <span className="truncate min-w-0">
                  {lockedModelLabel}
                  {effort ? ` · ${effort}` : ''}
                </span>
              </span>
            )}

            {/* Unified Model · Effort Pill */}
            {!lockedModelLabel && provider && onComposerOptionsChange && (
              <button
                type="button"
                ref={modelPillRef}
                disabled={modelOptionsDisabled}
                onClick={() => {
                  setModelQuery('');
                  setModelSheetPage('summary');
                  setActiveModelSide('lead');
                  setPopoverAnchor(computePopoverAnchor());
                  setActiveSheet('model-effort');
                }}
                aria-haspopup="dialog"
                title={modelPillFullName}
                aria-label={t.modelAndEffortAria(`${modelPillLabel}${modelPillSuffix}`)}
                className="h-[30px] rounded-full text-mc-body font-medium px-2.5 inline-flex items-center gap-1 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground)] hover:bg-[var(--card-alt,var(--card))] disabled:opacity-40 active:scale-95 transition max-w-[160px] sm:max-w-[200px]"
              >
                <span className="truncate min-w-0">
                  {modelPillLabel}
                  {modelPillSuffix}
                </span>
                <ChevronDownIcon className="w-3 h-3 text-[var(--foreground-muted)] shrink-0" />
              </button>
            )}

            {/* 上下文占用与累计费用（宿主没上报时不渲染） */}
            <ContextUsageBadge threadID={threadID} />
            {/* Mode Pill (默认 / 计划) */}
            {onComposerOptionsChange && (
              <button
                type="button"
                disabled={composerOptionsDisabled}
                onClick={() => setActiveSheet('mode')}
                aria-haspopup="dialog"
                aria-label={t.executionModeAria(modePillLabel)}
                className="h-[30px] rounded-full text-mc-body font-medium px-2.5 inline-flex items-center gap-1 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground)] hover:bg-[var(--card-alt,var(--card))] disabled:opacity-40 active:scale-95 transition"
              >
                <span>{modePillLabel}</span>
                <ChevronDownIcon className="w-3 h-3 text-[var(--foreground-muted)]" />
              </button>
            )}

            {/* Permission Pill */}
            {onComposerOptionsChange && (
              <button
                type="button"
                disabled={composerOptionsDisabled}
                onClick={() => setActiveSheet('permission')}
                aria-haspopup="dialog"
                aria-label={t.permissionModeAria(permissionPillLabel)}
                className="h-[30px] rounded-full text-mc-body font-medium px-2.5 inline-flex items-center gap-1 shrink-0 border border-[var(--border)] bg-[var(--card)] text-[var(--foreground)] hover:bg-[var(--card-alt,var(--card))] disabled:opacity-40 active:scale-95 transition"
              >
                <span>{permissionPillLabel}</span>
                <ChevronDownIcon className="w-3 h-3 text-[var(--foreground-muted)]" />
              </button>
            )}

            {personaSupported && (
              <PersonaBadge threadID={threadID} draftPersona={draftPersona} personas={personaOptions} />
            )}
          </div>

          {/* Right side actions: Interrupt & Send or Stop / Send button */}
          <div className="flex items-center gap-1.5 shrink-0">
            {onInterruptAndSend && draft.trim().length > 0 && isRunning && !isSteward && !queuesLocalCommand && (
              <button
                type="button"
                onMouseDown={keepComposerFocus}
                onClick={() => {
                  if (onInterruptAndSend) sendWithExpandedPaste(onInterruptAndSend);
                }}
                disabled={interruptAndSendDisabled}
                className="h-[30px] rounded-full px-2.5 text-mc-caption font-medium border border-[var(--border)] bg-[var(--card)] text-[var(--warning-foreground)] hover:bg-[var(--card-alt,var(--card))] transition active:scale-95"
              >
                {isInterrupting ? t.interrupting : t.interruptAndSend}
              </button>
            )}

            {/* Primary / Stop Button：同一颗按钮在停止与发送之间做图标形变（W-16），
                运行中已有草稿/附件时，主按钮变成发送（排队），旁边再显示独立停止键。 */}
            <div className="flex items-center gap-1.5">
              {/* 始终挂载、用 hidden 控制显隐：主按钮在兄弟节点中的位置不随状态变化，
                  否则 React 会重建 DOM，形变过渡就会丢。 */}
              <button
                type="button"
                onMouseDown={keepComposerFocus}
                onClick={onStop}
                disabled={stopDisabled}
                aria-label={t.stop}
                title={t.stopRunningTitle}
                className={`w-8 h-8 rounded-full bg-[var(--danger-foreground)] text-white flex items-center justify-center shrink-0 shadow-sm active:scale-95 transition disabled:opacity-40 ${
                  isRunning && !isSteward && !primaryActionStops ? '' : 'hidden'
                }`}
              >
                <PrimaryActionIcon state="stop" />
              </button>
              <button
                type={primaryActionStops ? 'button' : 'submit'}
                onMouseDown={keepComposerFocus}
                onClick={primaryActionStops ? onStop : undefined}
                disabled={primaryActionStops ? stopDisabled : sendDisabled}
                aria-label={primaryActionStops ? t.stop : isRunning && !isSteward ? queueSendLabel : submitLabel}
                title={primaryActionStops ? t.stopRunningTitle : isRunning && !isSteward ? queueSendLabel : submitLabel}
                aria-busy={!primaryActionStops && isSending ? true : undefined}
                className={`w-8 h-8 rounded-full text-white flex items-center justify-center shrink-0 shadow-sm disabled:opacity-40 active:scale-95 transition ${
                  primaryActionStops ? 'bg-[var(--danger-foreground)]' : 'bg-[var(--primary)]'
                }`}
              >
                <PrimaryActionIcon state={primaryActionStops ? 'stop' : 'send'} />
              </button>
            </div>
          </div>
        </div>
      </form>
      {(sendBlockedReason || isPolling || composerOptionsMessage || queuesLocalCommand || attachNotice) && (
        <div className="absolute left-0 right-0 bottom-full mb-2 z-20 flex justify-center pointer-events-none" aria-live="polite">
          <div className="floating-status__pill flex-col">
            {attachNotice && <p>{attachNotice}</p>}
            {queuesLocalCommand && !sendBlockedReason && (
              <p>{t.localCommandQueueNotice}</p>
            )}
            {sendBlockedReason && <p>{sendBlockedReason}</p>}
            {!sendBlockedReason && isPolling && (
              <p>{t.syncingThreadNotice}</p>
            )}
            {composerOptionsMessage && <p>{composerOptionsMessage}</p>}
          </div>
        </div>
      )}
      {/* 额度条悬浮在输入区底部留白里，提示行悬浮在输入卡片上方，均不占文档流。 */}
      {quotaScope && (
        <ComposerQuotaBar
          scope={quotaScope}
          isRunning={quotaAccountRunning ?? (isRunning || isSending)}
          hasMessages={quotaHasMessages ?? hasMessages}
          account={account}
          swarmBeesAccount={swarmBeesAccount}
          onAccountError={onQuotaAccountError}
          floating
        />
      )}
      </div>

      {/* Unified Project Picker Bottom Sheet */}
      {activeSheet === 'project' && (
        <ProjectPickerSheet
          open
          onClose={() => setActiveSheet(null)}
          projects={pickableProjectList}
          selectedProjectID={selectedProjectID ?? null}
          onSelect={(projectID) => {
            if (projectID) onSelectProject?.(projectID);
          }}
          pinnedProjectIDs={pinnedProjectIDs}
          recentProjectIDs={recentProjectIDs}
          onTogglePin={toggleProjectPin}
          title={t.selectProject}
        />
      )}

      {/* Pill selection bottom sheets */}
      {activeSheet && activeSheet !== 'project' && (
        <SheetFrame
            onRequestClose={() => setActiveSheet(null)}
            closeOnEscape={false}
            size="bare"
            cardRef={modelSheetRef}
            layerClassName={activeSheet === 'model-effort' && popoverAnchor ? `${SHEET_LAYER_CLASS}--popover` : undefined}
            cardClassName={`settings-sheet${activeSheet === 'model-effort' ? ' model-sheet' : ''}${
              activeSheet === 'model-effort' && popoverAnchor ? ' model-popover' : ''
            }`}
            cardStyle={
              activeSheet === 'model-effort' && popoverAnchor
                ? {
                    left: popoverAnchor.left,
                    bottom: popoverAnchor.bottom,
                    maxHeight: popoverAnchor.maxHeight,
                    top: 'auto'
                  }
                : undefined
            }
          >
            <div ref={modelSheetHandleRef} className="sheet-handle" aria-hidden="true" />
            {activeSheet === 'model-effort' && modelSheetPage === 'summary' ? (
              <div className="flex items-center justify-between gap-2 mb-3">
                {onToggleSwarm ? (
                  <button
                    type="button"
                    role="switch"
                    aria-checked={swarmOn}
                    aria-label={t.enableSwarmAria}
                    title={swarm && !swarm.enabled ? t.swarmDisabledInMacSettings : t.swarmToggleHint}
                    disabled={swarmToggleDisabled || (swarm ? !swarm.enabled : false)}
                    onClick={() => onToggleSwarm(!swarmOn)}
                    className={`touch-hit-44 touch-manipulation inline-flex min-h-[34px] items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-semibold transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--primary)] disabled:opacity-45 ${
                      swarmOn
                        ? 'border-[var(--primary)]/35 bg-[var(--primary)]/10 text-[var(--foreground)]'
                        : 'border-[var(--border)] bg-[var(--user-bubble)]/60 text-[var(--foreground-muted)] hover:text-[var(--foreground)]'
                    }`}
                  >
                    {swarmOn ? (
                      <span className="swarm-mini-ring" aria-hidden="true">
                        <span className="swarm-mini-ring-inner">
                          <SwarmIcon className="w-3 h-3" />
                        </span>
                      </span>
                    ) : (
                      <SwarmIcon className="w-3.5 h-3.5 shrink-0" />
                    )}
                    <span>{t.swarmLabel}</span>
                  </button>
                ) : (
                  <h3 className="sheet-title text-base font-bold text-[var(--foreground)]">{t.modelAndThinking}</h3>
                )}
                <div className="flex items-center gap-2">
                  {(activeModelSide === 'lead' || !beesAllowed) && model?.supportsFast && (
                    <button
                      type="button"
                      role="switch"
                      aria-checked={fastMode}
                      aria-label={t.fastModeAria}
                      title={t.fastModeTitle}
                      onClick={() => onComposerOptionsChange?.({ ...composerOptions, fastMode: !fastMode })}
                      className={`inline-flex h-9 w-9 items-center justify-center rounded-xl border touch-hit-44 touch-manipulation transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--primary)] ${
                        fastMode
                          ? 'border-amber-500/40 bg-amber-500/15 text-amber-500'
                          : 'border-[var(--border)] bg-[var(--user-bubble)]/50 text-[var(--foreground-muted)] hover:text-[var(--foreground)]'
                      }`}
                    >
                      <BoltIcon className="w-4 h-4" />
                    </button>
                  )}
                  <button
                    type="button"
                    className="icon-button"
                    onClick={() => setActiveSheet(null)}
                    aria-label={c.close}
                  >
                    <XMarkIcon className="h-5 w-5" />
                  </button>
                </div>
              </div>
            ) : (
              <div className="flex items-center justify-between gap-3 mb-3">
                <h3 className="sheet-title text-base font-bold text-[var(--foreground)]">
                  {activeSheet === 'model-effort'
                    ? t.modelAndThinkingSettings
                    : activeSheet === 'mode'
                    ? t.selectModeTitle
                    : activeSheet === 'permission'
                    ? t.selectPermissionTitle
                    : t.selectProject}
                </h3>
                <button
                  type="button"
                  className="icon-button"
                  onClick={() => setActiveSheet(null)}
                  aria-label={c.close}
                >
                  <XMarkIcon className="h-5 w-5" />
                </button>
              </div>
            )}

            {activeSheet === 'model-effort' && (
              <>
                {modelSheetPage === 'summary' ? (
                  <div className="space-y-3">
                    {isMissingSelection(providers, composerOptions?.provider, composerOptions?.model) && (
                      <p className="text-xs text-[var(--danger-foreground)]">
                        {t.missingModelNotice(`${providerDisplayName(providers, composerOptions?.provider)}/${composerOptions?.model}`)}
                      </p>
                    )}
                    {beesAllowed &&
                      isMissingSelection(providers, composerOptions?.swarmBeesProvider, composerOptions?.swarmBeesModel) && (
                        <p className="text-xs text-[var(--danger-foreground)]">
                          {t.missingModelNotice(`${providerDisplayName(providers, composerOptions?.swarmBeesProvider)}/${composerOptions?.swarmBeesModel}`)}
                        </p>
                      )}
                    {onToggleSwarm && swarm && !swarm.enabled && (
                      <p className="text-xs text-[var(--foreground-muted)]">
                        {t.swarmDisabledInMacSettings}
                      </p>
                    )}

                    {swarmTemplateHeader}

                    <ModelRosterCard
                      slots={(() => {
                        const slots: ModelRosterSlot[] = [
                          {
                            key: 'lead',
                            role: t.leadRole,
                            modelName: leadModelShortName || t.unselected,
                            title: model?.name,
                            effortLabel: composerOptions?.effort
                              ? formatEffortShortLabel(composerOptions.effort)
                              : t.defaultTag,
                            active: activeModelSide === 'lead' || !beesAllowed,
                            onSelect: () => setActiveModelSide('lead'),
                            onOpenList: () => {
                              setActiveModelSide('lead');
                              setModelSheetPage('lead');
                              setModelQuery('');
                            }
                          }
                        ];
                        if (beesAllowed) {
                          slots.push({
                            key: 'bees',
                            role: t.beesRole,
                            modelName: beesModelShortName || t.followLead,
                            muted: !beesModelShortName,
                            title: beesModelName ?? undefined,
                            effortLabel:
                              beesModel && beesModel.efforts.length > 0
                                ? composerOptions?.swarmBeesEffort
                                  ? formatEffortShortLabel(composerOptions.swarmBeesEffort)
                                  : t.defaultTag
                                : undefined,
                            active: activeModelSide === 'bees',
                            onSelect: () => setActiveModelSide('bees'),
                            onOpenList: () => {
                              setActiveModelSide('bees');
                              setModelSheetPage('bees');
                              setModelQuery('');
                            }
                          });
                        }
                        return slots;
                      })()}
                    />

                    {(personaSupported || tiersSectionVisible) && (
                      <div className="rounded-2xl border border-[var(--border)] bg-[var(--card)] overflow-hidden">
                        <button
                          type="button"
                          aria-expanded={moreSettingsOpen}
                          onClick={() => setMoreSettingsOpen((previous) => !previous)}
                          className="min-h-[44px] w-full flex items-center justify-between gap-2 px-3 py-2 text-left touch-manipulation transition-colors hover:bg-[var(--user-bubble)]/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-[var(--primary)]"
                        >
                          <span className="text-sm font-semibold text-[var(--foreground)]">{t.moreSettings}</span>
                          <span className="flex shrink-0 items-center gap-1.5 text-xs text-[var(--foreground-muted)]">
                            <span>
                              {[
                                personaSupported ? t.personaLabel : null,
                                tiersSectionVisible
                                  ? overrideCount(tierDraft) > 0
                                    ? t.tierOverrideCount(overrideCount(tierDraft))
                                    : t.beeTiersTitle
                                  : null
                              ]
                                .filter(Boolean)
                                .join(' · ')}
                            </span>
                            <ChevronDownIcon
                              className={`h-4 w-4 transition-transform ${moreSettingsOpen ? 'rotate-180' : ''}`}
                            />
                          </span>
                        </button>

                        {moreSettingsOpen && (
                          <div className="border-t border-[var(--border)] px-3 divide-y divide-[var(--border)]">
                            {personaSupported && (
                              <PersonaSection
                                threadID={threadID}
                                draftPersona={draftPersona}
                                personas={personaOptions}
                                saving={personaSwitching || (!threadID && (!onDraftPersonaChange || composerOptionsDisabled))}
                                message={personaMessage}
                                onSelect={selectPersona}
                              />
                            )}

                            {tiersSectionVisible && (
                              <div>
                                <button
                                  type="button"
                                  aria-expanded={tierPanelOpen}
                                  onClick={() => setTierPanelOpen((previous) => !previous)}
                                  className="w-full min-h-[44px] flex items-center justify-between gap-2 py-3 text-left"
                                >
                                  <span className="min-w-0">
                                    <span className="block text-sm font-semibold text-[var(--foreground)]">{t.beeTiersTitle}</span>
                                    <span className="block text-xs text-[var(--foreground-muted)]">
                                      {t.beeTiersDesc}
                                    </span>
                                  </span>
                                  <span className="flex shrink-0 items-center gap-1 text-mc-caption text-[var(--foreground-muted)]">
                                    {overrideCount(tierDraft) > 0
                                      ? t.tierOverrideCountDone(overrideCount(tierDraft))
                                      : t.followGlobal}
                                    <ChevronDownIcon
                                      className={`h-3.5 w-3.5 transition-transform ${tierPanelOpen ? 'rotate-180' : ''}`}
                                    />
                                  </span>
                                </button>

                                {tierPanelOpen && (
                                  <div className="pb-3 pl-3 space-y-2">
                                    {isLoadingTiers && (
                                      <p className="text-mc-caption text-[var(--foreground-muted)]">{t.loadingTiers}</p>
                                    )}
                                    {!isLoadingTiers && tiers && tiers.length === 0 && (
                                      <p className="text-mc-caption text-[var(--foreground-muted)]">
                                        {t.noTiersAvailable}
                                      </p>
                                    )}
                                    {tiers && tiers.length > 0 && (
                                      <div className="space-y-2 max-h-[46dvh] overflow-y-auto overflow-x-hidden pr-0.5">
                                        {tiers.map((tier) => {
                                          const override = tierDraft[tier.id];
                                          const tierLabel = tier.name || tier.id;
                                          const providerValue =
                                            override && typeof override.provider === 'string' ? override.provider : '';
                                          const modelValue =
                                            override && typeof override.model === 'string' ? override.model : '';
                                          // 只列设置里没关掉的 provider，但当前覆盖里的那一个必须留在列表顶部可见
                                          const providerOptions = providers.filter((candidate) =>
                                            providerVisible(candidate, providerValue)
                                          );
                                          const providerInList = providerOptions.some(
                                            (candidate) => candidate.id === providerValue
                                          );
                                          const selectedProvider = providers.find(
                                            (candidate) => candidate.id === providerValue
                                          );
                                          const modelOptions = selectedProvider?.models ?? [];
                                          const modelInList = modelOptions.some((candidate) => candidate.id === modelValue);
                                          return (
                                            <div
                                              key={tier.id}
                                              className="p-2.5 rounded-xl border border-[var(--border)] bg-[var(--card)] space-y-1.5"
                                            >
                                              <div className="flex items-center justify-between gap-2">
                                                <span className="min-w-0 truncate text-mc-caption font-semibold text-[var(--foreground)]">
                                                  {tierLabel}
                                                </span>
                                                {override ? (
                                                  <button
                                                    type="button"
                                                    disabled={isSavingTiers}
                                                    onClick={() => resetTierDraft(tier.id)}
                                                    className="shrink-0 text-mc-caption font-medium text-[var(--primary)] disabled:opacity-50"
                                                  >
                                                    {t.restoreDefault}
                                                  </button>
                                                ) : (
                                                  <span className="shrink-0 text-mc-caption text-[var(--foreground-muted)]">
                                                    {t.defaultTag}
                                                  </span>
                                                )}
                                              </div>
                                              <div className="grid grid-cols-2 gap-1.5">
                                                <select
                                                  value={providerValue}
                                                  onChange={(event) => applyTierProvider(tier.id, event.target.value)}
                                                  aria-label={t.tierProviderOverrideAria(tierLabel)}
                                                  disabled={isSavingTiers}
                                                  className={TIER_SELECT_CLASS}
                                                >
                                                  <option value="">{t.followDefault}</option>
                                                  {providerOptions.map((candidate) => (
                                                    <option
                                                      key={candidate.id}
                                                      value={candidate.id}
                                                      disabled={!candidate.available}
                                                    >
                                                      {candidate.available
                                                        ? candidate.name || candidate.id
                                                        : t.unavailableSuffix(candidate.name || candidate.id)}
                                                    </option>
                                                  ))}
                                                  {/* 旧数据或自定义 provider 不在列表里时保留原值，避免一打开面板就被改掉 */}
                                                  {providerValue && !providerInList && (
                                                    <option value={providerValue}>{t.notInListSuffix(providerDisplayName(providers, providerValue))}</option>
                                                  )}
                                                </select>
                                                <select
                                                  value={modelValue}
                                                  onChange={(event) =>
                                                    updateTierDraft(tier.id, 'model', event.target.value)
                                                  }
                                                  aria-label={t.tierModelOverrideAria(tierLabel)}
                                                  disabled={isSavingTiers}
                                                  className={TIER_SELECT_CLASS}
                                                >
                                                  <option value="">{t.providerDefault}</option>
                                                  {modelOptions.map((candidate) => (
                                                    <option key={candidate.id} value={candidate.id}>
                                                      {candidate.name || candidate.id}
                                                    </option>
                                                  ))}
                                                  {modelValue && !modelInList && (
                                                    <option value={modelValue}>{t.notInListSuffix(modelValue)}</option>
                                                  )}
                                                </select>
                                              </div>
                                            </div>
                                          );
                                        })}
                                      </div>
                                    )}

                                    <div className="flex items-center justify-between gap-2">
                                      <span className="min-w-0 text-mc-caption text-[var(--foreground-muted)]">
                                        {tierNotice ||
                                          (tierDirty ? t.unsavedChanges : t.blankTiersFollowGlobal)}
                                      </span>
                                      <button
                                        type="button"
                                        onClick={() => void handleSaveTiers()}
                                        disabled={isSavingTiers || !tierDirty}
                                        className="min-h-[36px] shrink-0 px-3 rounded-xl text-xs font-semibold bg-[var(--primary)] text-white disabled:opacity-40 transition"
                                      >
                                        {isSavingTiers ? t.saving : c.save}
                                      </button>
                                    </div>

                                    {tierError && (
                                      <p className="text-mc-caption text-[var(--danger-foreground)]" role="alert">
                                        {tierError}
                                      </p>
                                    )}
                                  </div>
                                )}
                              </div>
                            )}
                          </div>
                        )}
                      </div>
                    )}

                    <div className="model-picker-footer space-y-2.5">
                      {beesAllowed && activeModelSide === 'bees' ? (
                        beesModel && beesModel.efforts.length > 0 ? (
                          <EffortTrack
                            label={t.beesEffortLabel}
                            efforts={beesModel.efforts}
                            value={composerOptions?.swarmBeesEffort ?? ''}
                            defaultLabel={t.defaultTag}
                            displayValue={
                              composerOptions?.swarmBeesEffort
                                ? undefined
                                : t.defaultWithEffort('CLI')
                            }
                            onChange={selectBeesEffort}
                          />
                        ) : (
                          <p className="py-1 text-center text-xs text-[var(--foreground-muted)]">
                            {composerOptions?.swarmBeesProvider
                              ? t.noEffortOptionsForModel
                              : t.beesFollowLeadModelAndEffort}
                          </p>
                        )
                      ) : (
                        <>
                          <EffortTrack
                            label={beesAllowed ? t.leadEffortLabel : t.effortLabel}
                            efforts={model?.efforts ?? []}
                            value={composerOptions?.effort ?? ''}
                            defaultLabel={t.defaultTag}
                            displayValue={
                              composerOptions?.effort
                                ? undefined
                                : t.defaultWithEffort('CLI')
                            }
                            onChange={selectEffort}
                          />
                          {activePair?.leadEffort &&
                            composerOptions?.effort &&
                            activePair.leadEffort !== composerOptions.effort && (
                              <p className="text-xs text-[var(--foreground-muted)]">
                                {t.deviatedFromPairEffort(activePair.leadEffort)}
                              </p>
                            )}
                        </>
                      )}
                    </div>

                  </div>
                ) : (
                  <div className="space-y-3">
                    <button
                      type="button"
                      onClick={() => {
                        setModelSheetPage('summary');
                        setModelQuery('');
                      }}
                      className="flex min-h-[36px] items-center gap-1 rounded-lg px-1 text-sm font-semibold text-[var(--foreground)] hover:text-[var(--primary)]"
                    >
                      <ChevronRightIcon className="h-4 w-4 rotate-180 text-[var(--foreground-muted)]" />
                      {modelSheetPage === 'bees' ? t.beesRole : t.leadRole}
                    </button>

                    {modelSheetPage === 'bees' ? (
                      <ModelPickerPanel
                        sections={pickerSections}
                        query={modelQuery}
                        onQueryChange={setModelQuery}
                        selectedKey={
                          composerOptions?.swarmBeesProvider && composerOptions?.swarmBeesModel
                            ? `${composerOptions.swarmBeesProvider}/${composerOptions.swarmBeesModel}`
                            : null
                        }
                        onSelect={(providerID, modelID) => {
                          selectBees(providerID, modelID);
                          setModelSheetPage('summary');
                        }}
                        header={followLeadHeader}
                        notice={
                          isMissingSelection(providers, composerOptions?.swarmBeesProvider, composerOptions?.swarmBeesModel) ? (
                            <p className="text-xs text-[var(--danger-foreground)]">
                              {t.missingModelNotice(`${composerOptions?.swarmBeesProvider}/${composerOptions?.swarmBeesModel}`)}
                            </p>
                          ) : undefined
                        }
                        autoFocusSearch={popoverAnchor !== null}
                      />
                    ) : (
                      <ModelPickerPanel
                        sections={pickerSections}
                        query={modelQuery}
                        onQueryChange={setModelQuery}
                        selectedKey={
                          activePair || !provider || !model ? null : `${provider.id}/${model.id}`
                        }
                        allowedProviderID={runningProviderID}
                        onSelect={(providerID, modelID) => {
                          selectProviderAndModel(providerID, modelID);
                          setModelSheetPage('summary');
                        }}
                        notice={
                          isMissingSelection(providers, composerOptions?.provider, composerOptions?.model) ? (
                            <p className="text-xs text-[var(--danger-foreground)]">
                              {t.missingModelNotice(`${composerOptions?.provider}/${composerOptions?.model}`)}
                            </p>
                          ) : undefined
                        }
                        autoFocusSearch={popoverAnchor !== null}
                      />
                    )}
                  </div>
                )}
              </>
            )}

            {activeSheet !== 'model-effort' && (
            <div className="sheet-actions">
              {activeSheet === 'mode' && (
                <>
                  {!composerOptions?.interactionMode && (
                    <button
                      type="button"
                      className="sheet-action justify-between"
                      onClick={() => selectInteractionMode(undefined)}
                    >
                      <span className="text-sm text-[var(--foreground)]">{t.modeDefault}</span>
                      <CheckCircleIcon className="w-4 h-4 text-[var(--primary)]" />
                    </button>
                  )}
                  <button
                    type="button"
                    className="sheet-action justify-between"
                    onClick={() => selectInteractionMode('build')}
                  >
                    <span className="text-sm text-[var(--foreground)]">{t.modeBuildOption}</span>
                    {composerOptions?.interactionMode === 'build' && (
                      <CheckCircleIcon className="w-4 h-4 text-[var(--primary)]" />
                    )}
                  </button>
                  <button
                    type="button"
                    className="sheet-action justify-between disabled:opacity-40"
                    disabled={provider?.supportsPlanMode === false}
                    onClick={() => selectInteractionMode('plan')}
                  >
                    <span className="text-sm text-[var(--foreground)]">
                      {t.modePlanOption}{provider?.supportsPlanMode === false ? t.providerUnsupportedSuffix : ''}
                    </span>
                    {composerOptions?.interactionMode === 'plan' && (
                      <CheckCircleIcon className="w-4 h-4 text-[var(--primary)]" />
                    )}
                  </button>
                </>
              )}

              {activeSheet === 'permission' && (
                <>
                  {[
                    ...(composerOptions?.runtimeMode ? [] : [{ id: undefined, label: t.hostDefault }]),
                    { id: 'supervised' as const, label: t.permissionSupervised },
                    { id: 'auto' as const, label: t.permissionAuto },
                    { id: 'fullAccess' as const, label: t.permissionFullAccess }
                  ].map((item) => (
                    <button
                      key={item.label}
                      type="button"
                      className="sheet-action justify-between"
                      onClick={() => selectRuntimeMode(item.id)}
                    >
                      <span className="text-sm text-[var(--foreground)]">{item.label}</span>
                      {(composerOptions?.runtimeMode === item.id || ((composerOptions?.runtimeMode as string | undefined) === 'autoAcceptEdits' && item.id === 'auto')) && (
                        <CheckCircleIcon className="w-4 h-4 text-[var(--primary)]" />
                      )}
                    </button>
                  ))}
                </>
              )}
            </div>
            )}
        </SheetFrame>
      )}
    </div>
  );
});

// memo 包在 forwardRef 外层：时间线「引用到回复」通过 ref 的 insertDraft 写入草稿。
export const ThreadComposer = React.memo(ThreadComposerInner);
