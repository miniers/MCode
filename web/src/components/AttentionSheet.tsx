import { SheetFrame } from './sheet/SheetFrame';
// 待处理收件箱抽屉：把会话卡住、出错、额度用尽、等待审批、看板与自动化失败等
// 需要用户处理的事项汇总成一张清单，按类型分组，逐条可跳转会话或标记已处理。
// 外层结构：遮罩和 settings-sheet，点击遮罩关闭。

import React, { useState } from 'react';
import {
  useAttentionInbox,
  type RemoteAttentionItem,
  type RemoteAttentionSuggestion
} from '../context/remoteAttentionApi';
import { formatRelativeTime } from '../utils/date';
import { ATTENTION_KIND_GROUPS } from '../utils/taskStatus';
import { useMessages } from '../i18n/LanguageProvider';
import { commonMessages } from '../i18n/messages/common';
import { componentsMessages } from '../i18n/messages/components';
import { XMarkIcon } from './Icons';

export interface AttentionSheetProps {
  isOpen: boolean;
  onClose: () => void;
  /** 当前选中项目；为空（全部项目）时列全部项目的待处理事项。 */
  projectID: string | null;
  /** 项目名，仅用于说明当前列的是哪个项目。 */
  projectName?: string;
}

const ACTION_BASE =
  'shrink-0 min-h-[30px] px-2.5 rounded-xl text-mc-caption font-medium border disabled:opacity-45 transition';

export function resolveAttentionTargetHash(
  item: Pick<RemoteAttentionItem, 'subjectType' | 'subjectID' | 'threadID'> &
    Partial<Pick<RemoteAttentionItem, 'kind'>>
): string | null {
  if (item.kind === 'merge_review_pending' && item.threadID) {
    return `#/t/${encodeURIComponent(item.threadID)}/agents`;
  }
  if (item.subjectType === 'kanban_task' && item.subjectID) {
    return `#/task/${encodeURIComponent(item.subjectID)}`;
  }
  if (item.subjectType === 'kanban_goal' && item.subjectID) {
    return `#/goal/${encodeURIComponent(item.subjectID)}`;
  }
  if (item.subjectType === 'steward_decision') {
    return item.threadID ? `#/t/${encodeURIComponent(item.threadID)}` : null;
  }
  return item.threadID ? `#/t/${encodeURIComponent(item.threadID)}` : null;
}

/** 按 kind 分组，保持 ATTENTION_KIND_GROUPS 的顺序，未知 kind 落到「其他」。 */
function groupItems(
  items: RemoteAttentionItem[],
  otherLabel: string
): { label: string; items: RemoteAttentionItem[] }[] {
  const buckets = new Map<string, RemoteAttentionItem[]>();
  ATTENTION_KIND_GROUPS.forEach((group) => buckets.set(group.kind, []));
  const others: RemoteAttentionItem[] = [];
  items.forEach((item) => {
    const bucket = buckets.get(item.kind);
    if (bucket) bucket.push(item);
    else others.push(item);
  });
  const groups = ATTENTION_KIND_GROUPS.map((group) => ({
    label: group.label,
    items: buckets.get(group.kind) ?? []
  })).filter((group) => group.items.length > 0);
  if (others.length > 0) groups.push({ label: otherLabel, items: others });
  return groups;
}

export const AttentionSheet: React.FC<AttentionSheetProps> = ({
  isOpen,
  onClose,
  projectID,
  projectName
}) => {
  // 关闭时不渲染正文，避免抽屉收起后仍在拉取待处理列表。
  if (!isOpen) return null;
  return (
    <AttentionSheetBody
      isOpen={isOpen}
      onClose={onClose}
      projectID={projectID}
      projectName={projectName}
    />
  );
};

const AttentionSheetBody: React.FC<AttentionSheetProps> = ({ onClose, projectID, projectName }) => {
  const t = useMessages(componentsMessages);
  const tc = useMessages(commonMessages);
  const { supported, items, unresolvedCount, loading, error, resolve, canConfirmSuggestion, confirmSuggestion } =
    useAttentionInbox(projectID);
  const [busyID, setBusyID] = useState<string | null>(null);
  const [actionError, setActionError] = useState('');

  if (!supported) return null;

  const scopeText = projectName ? t.currentProjectLabel(projectName) : t.allProjects;
  const shownError = actionError || error;
  const groups = groupItems(items, t.otherGroup);

  const openTarget = (targetHash: string) => {
    onClose();
    window.location.hash = targetHash;
  };

  const handleResolve = async (item: RemoteAttentionItem) => {
    if (busyID) return;
    setBusyID(item.id);
    setActionError('');
    try {
      await resolve(item.id);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t.resolveAttentionFailed);
    } finally {
      setBusyID(null);
    }
  };

  // 确认总管的建议：optionID 原样传回宿主，宿主发现建议已变更会报错，交给调用方提示。
  const handleConfirmSuggestion = async (
    item: RemoteAttentionItem,
    suggestion: RemoteAttentionSuggestion
  ) => {
    if (busyID) return;
    setBusyID(`${item.id}:${suggestion.requestID}`);
    setActionError('');
    try {
      await confirmSuggestion(item.threadID, suggestion);
    } catch (err) {
      setActionError(err instanceof Error ? err.message : t.confirmSuggestionFailed);
    } finally {
      setBusyID(null);
    }
  };

  return (
    <SheetFrame onRequestClose={onClose} size="bare" cardClassName="settings-sheet max-h-[calc(var(--app-height,100dvh)-32px)] overflow-y-auto overflow-x-hidden" labelledBy="attention-sheet-title">
        <div className="sheet-handle" aria-hidden="true" />

        {/* 标题栏 */}
        <div className="flex items-center justify-between gap-3 mb-4">
          <div>
            <p className="eyebrow">{t.inboxEyebrow}</p>
            <h2 id="attention-sheet-title" className="sheet-title">
              {t.pendingAttentionTitle}
            </h2>
          </div>
          <button type="button" className="icon-button" onClick={onClose} aria-label={tc.close} title={tc.close}>
            <XMarkIcon className="h-4 w-4" />
          </button>
        </div>

        <p className="text-xs text-[var(--foreground-muted)]">
          {t.pendingAttentionSummary(scopeText, unresolvedCount)}
        </p>

        {shownError && (
          <p className="settings-error" role="alert">
            {shownError}
          </p>
        )}

        {loading && items.length === 0 && <p className="settings-note">{t.loadingEllipsis}</p>}

        {!loading && !shownError && items.length === 0 && (
          <div className="py-12 text-center text-xs text-slate-400 dark:text-zinc-500">
            <p>{t.noPendingAttention}</p>
          </div>
        )}

        <div className="mt-3 space-y-3 pb-2">
          {groups.map((group) => (
            <div key={group.label} className="space-y-2">
              <p className="settings-label">{t.groupCountTitle(group.label, group.items.length)}</p>
              {group.items.map((item) => {
                const targetHash = resolveAttentionTargetHash(item);
                const canOpen = Boolean(targetHash);
                const isBusy = busyID === item.id;
                const openHint = !targetHash
                  ? t.noTargetHint
                  : targetHash.startsWith('#/task/')
                    ? t.viewTaskHint
                    : targetHash.startsWith('#/goal/')
                      ? t.viewGoalHint
                      : targetHash.endsWith('/agents')
                        ? t.viewMergeReviewHint
                        : t.openChatHint;
                return (
                  <article
                    key={item.id}
                    className={`p-3 rounded-2xl border border-slate-200/80 dark:border-zinc-800 bg-white/60 dark:bg-zinc-900/40 space-y-2 ${
                      canOpen ? 'cursor-pointer hover:border-slate-300 dark:hover:border-zinc-700' : ''
                    }`}
                    onClick={targetHash ? () => openTarget(targetHash) : undefined}
                    role={canOpen ? 'button' : undefined}
                    tabIndex={canOpen ? 0 : undefined}
                    onKeyDown={
                      targetHash
                        ? (event) => {
                            if (event.key === 'Enter' || event.key === ' ') {
                              event.preventDefault();
                              openTarget(targetHash);
                            }
                          }
                        : undefined
                    }
                  >
                    <div className="flex items-start justify-between gap-2">
                      <h3 className="min-w-0 text-sm font-semibold text-slate-800 dark:text-slate-100 break-words">
                        {item.title || t.untitledItem}
                      </h3>
                      <span className="shrink-0 text-mc-caption text-slate-500 dark:text-zinc-400">
                        {formatRelativeTime(item.enteredAt)}
                      </span>
                    </div>

                    {item.detail && (
                      <p
                        className="truncate text-xs text-slate-600 dark:text-slate-300"
                        title={item.detail}
                      >
                        {item.detail}
                      </p>
                    )}

                    {/* 总管的审批建议：详情完整展示，滚动区域不截断。 */}
                    {item.suggestions && item.suggestions.length > 0 && (
                      <div className="space-y-2">
                        {item.suggestions.map((suggestion) => {
                          // 除 allow 以外一律按拒绝展示，避免未知取值被误认为允许。
                          const isAllow = suggestion.optionID === 'allow';
                          const suggestionBusy = busyID === `${item.id}:${suggestion.requestID}`;
                          return (
                            <div
                              key={suggestion.requestID}
                              className="space-y-1.5 rounded-xl border border-slate-200 dark:border-zinc-800 bg-slate-50/70 dark:bg-zinc-900/60 p-2.5"
                            >
                              <p className="text-mc-caption font-medium text-slate-700 dark:text-slate-200 break-words">
                                {t.stewardSuggestionHeading(isAllow ? t.stewardSuggestsAllow : t.stewardSuggestsReject, suggestion.title)}
                              </p>
                              {suggestion.detail && (
                                <p
                                  className="max-h-40 overflow-y-auto overflow-x-hidden whitespace-pre-wrap break-words text-mc-caption text-slate-600 dark:text-slate-300"
                                  onClick={(event) => event.stopPropagation()}
                                >
                                  {suggestion.detail}
                                </p>
                              )}
                              {suggestion.reason && (
                                <p className="text-mc-caption text-slate-500 dark:text-zinc-400 break-words">
                                  {t.reasonPrefix(suggestion.reason)}
                                </p>
                              )}
                              {canConfirmSuggestion ? (
                                <div className="flex justify-end">
                                  <button
                                    type="button"
                                    onClick={(event) => {
                                      event.stopPropagation();
                                      void handleConfirmSuggestion(item, suggestion);
                                    }}
                                    disabled={busyID !== null}
                                    className={
                                      isAllow
                                        ? `${ACTION_BASE} border-emerald-200 dark:border-emerald-900/40 bg-emerald-50 dark:bg-emerald-950/20 hover:bg-emerald-100 text-emerald-700 dark:text-emerald-400`
                                        : `${ACTION_BASE} border-rose-200 dark:border-rose-900/40 bg-rose-50 dark:bg-rose-950/20 hover:bg-rose-100 text-rose-700 dark:text-rose-400`
                                    }
                                  >
                                    {suggestionBusy ? t.processingEllipsis : isAllow ? t.confirmAllow : t.confirmReject}
                                  </button>
                                </div>
                              ) : (
                                <p className="text-mc-caption text-slate-400 dark:text-zinc-500">
                                  {t.hostConfirmUnsupportedHint}
                                </p>
                              )}
                            </div>
                          );
                        })}
                      </div>
                    )}

                    <div className="flex flex-wrap items-center justify-between gap-2 text-mc-caption text-slate-500 dark:text-zinc-400">
                      <span className="min-w-0 break-words">{openHint}</span>
                      <button
                        type="button"
                        onClick={(event) => {
                          event.stopPropagation();
                          void handleResolve(item);
                        }}
                        disabled={busyID !== null}
                        className={`${ACTION_BASE} border-emerald-200 dark:border-emerald-900/40 bg-emerald-50 dark:bg-emerald-950/20 hover:bg-emerald-100 text-emerald-700 dark:text-emerald-400`}
                      >
                        {isBusy ? t.processingEllipsis : t.markResolved}
                      </button>
                    </div>
                  </article>
                );
              })}
            </div>
          ))}
        </div>
      </SheetFrame>
  );
};
