// 跟进队列（输入区上方）：平时是一枚胶囊，与待办进度同一行；点开后按 bundleID 分组编辑、撤回、立即发送，
// 以及插入到当前轮次、上移、下移。
// 数据来自宿主的 threads.queue.* 快照与队列变更事件；RPC 由组件自己从 useRemote 取，接线只传少量 props。

import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { commonMessages } from '../../i18n/messages/common';
import { threadMessages } from '../../i18n/messages/thread';
import { useRemote } from '../../context/RemoteContext';
import { steerThreadQueue } from '../../context/remoteQueueApi';
import type { RemoteFollowUp } from '../../types/contract';
import { queueGroupID } from './threadHelpers';
import { followUpScrollTop } from './queuedFollowUpScroll';
import { COMPOSER_PILL_CLASS, COMPOSER_POPOVER_CLASS } from './TodoProgressPill';

/** 能在轮次执行中安全插话的 provider，取值与桌面端 internal/ui/composer_queue.go 的 steerableProviders 一致。 */
const STEERABLE_PROVIDERS = ['claude', 'codex', 'omp', 'pi'];

/** provider 是否支持把排队消息插进当前轮次；pi 线程的 provider 可能带 "pi:" 端点前缀，归一后再比对。 */
export function providerSupportsSteer(provider: string): boolean {
  const trimmed = provider.trim();
  if (!trimmed) return false;
  const base = trimmed.startsWith('pi:') && trimmed.length > 3 ? 'pi' : trimmed;
  return STEERABLE_PROVIDERS.includes(base);
}

export interface QueuedFollowUpSectionProps {
  threadID: string;
  /** 队列快照里的扁平顺序；分组与上移下移都以它为准。 */
  followUps: ReadonlyArray<RemoteFollowUp>;
  revealRequest?: { followUpID: string; nonce: number } | null;
  /** 会话是否正在运行：只有运行中才提供「插入到当前轮次」。 */
  isRunning: boolean;
  /** 会话 provider，用于判断是否支持中途插话。 */
  provider: string;
  /** 输入框当前草稿：编辑组借出（threads.queue.edit begin）时寄存给宿主。 */
  composerDraft: { text: string; attachmentIDs: string[] };
  /** 插话发送失败时把文本还回输入框，避免消息丢失。 */
  onRestoreDraft?: (text: string) => void;
  /** 清单是否展开：与待办清单互斥，由会话页统一管理。 */
  expanded: boolean;
  onExpandedChange: (expanded: boolean) => void;
}

const ACTION_CLASS = 'min-h-[44px] text-caption font-medium disabled:opacity-45';

export const QueuedFollowUpSection: React.FC<QueuedFollowUpSectionProps> = ({
  threadID,
  followUps,
  revealRequest,
  isRunning,
  provider,
  composerDraft,
  onRestoreDraft,
  expanded,
  onExpandedChange
}) => {
  const t = useMessages(threadMessages);
  const c = useMessages(commonMessages);
  const {
    capabilities,
    connectionState,
    listThreadQueue,
    updateThreadQueue,
    removeThreadQueue,
    sendThreadQueueNow,
    moveThreadQueue,
    editThreadQueueDraft,
    refreshThread,
    sendThreadMessage
  } = useRemote();
  const isConnected = connectionState === 'connected';

  const [queueError, setQueueError] = useState<string | null>(null);
  // 进行中的动作标识：send:/steer:/move:/edit:/edit-begin:/edit-cancel:/remove-group:，同一时刻只允许一个
  const [actionKey, setActionKey] = useState<string | null>(null);
  const [editDrafts, setEditDrafts] = useState<Record<string, string>>({});
  const [editingGroupID, setEditingGroupID] = useState<string | null>(null);
  // 已向宿主借出（begin）的队列条目：保存/取消要交给同一套租借协议收尾
  const [borrowedID, setBorrowedID] = useState<string | null>(null);

  const queueSupported = Boolean(
    capabilities?.features?.includes('threads.queue') &&
      capabilities?.methods.includes('threads.queue.list')
  );
  // 队列条目编辑租借（begin/save/cancel）；不声明时沿用 threads.queue.update
  const queueEditSupported = Boolean(capabilities?.methods.includes('threads.queue.edit'));
  const moveSupported = Boolean(capabilities?.methods.includes('threads.queue.move'));
  const scrollRef = useRef<HTMLUListElement | null>(null);
  const revealedNonceRef = useRef<number | null>(null);

  useLayoutEffect(() => {
    if (!revealRequest || revealedNonceRef.current === revealRequest.nonce) return;
    const container = scrollRef.current;
    if (!container) return;
    const item = Array.from(container.querySelectorAll<HTMLElement>('[data-follow-up-id]'))
      .find((node) => node.dataset.followUpId === revealRequest.followUpID);
    if (!item) return;
    const rect = item.getBoundingClientRect();
    const top = followUpScrollTop(container, {
      offsetTop: rect.top - container.getBoundingClientRect().top + container.scrollTop,
      height: rect.height
    });
    if (top !== null) container.scrollTop = top;
    revealedNonceRef.current = revealRequest.nonce;
  }, [expanded, revealRequest, followUps, queueSupported]);

  const groups = useMemo(() => {
    const grouped = new Map<string, RemoteFollowUp[]>();
    for (const followUp of followUps) {
      const key = queueGroupID(followUp);
      grouped.set(key, [...(grouped.get(key) ?? []), followUp]);
    }
    return [...grouped.entries()];
  }, [followUps]);

  // 扁平顺序索引：第一项不显示上移、最后一项不显示下移，上移下移的目标位置也按它算
  const orderIndex = useMemo(
    () => new Map(followUps.map((followUp, index) => [followUp.id, index] as const)),
    [followUps]
  );

  const handleSendNow = useCallback(async (followUpID: string) => {
    if (actionKey || !isConnected) return;
    setActionKey(`send:${followUpID}`);
    setQueueError(null);
    try {
      await sendThreadQueueNow(threadID, followUpID);
      void refreshThread(threadID);
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.sendFollowUpNowFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, isConnected, refreshThread, sendThreadQueueNow, t, threadID]);

  // 插入到当前轮次：先删队列项再普通发送，宿主在运行中会把它注入当前轮次
  const handleSteer = useCallback(async (followUp: RemoteFollowUp) => {
    if (actionKey || !isConnected) return;
    setActionKey(`steer:${followUp.id}`);
    setQueueError(null);
    try {
      await steerThreadQueue({
        threadID,
        followUp,
        removeFromQueue: removeThreadQueue,
        sendMessage: async (id, text) => {
          // sendThreadMessage 不抛 RPC 错误，失败会以 action.state 返回，这里统一转成异常
          const action = await sendThreadMessage(id, text);
          if (action.state !== 'accepted') {
            throw new Error(action.error || t.steerFallbackReturned);
          }
        },
        restoreDraft: onRestoreDraft
      });
      void refreshThread(threadID);
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.steerFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, isConnected, onRestoreDraft, refreshThread, removeThreadQueue, sendThreadMessage, t, threadID]);

  // 上移 = 放到前一项之前；下移 = 放到后一项之后，即放到再下一项之前，末尾则不带 beforeFollowUpID（移到队尾）
  const handleMove = useCallback(async (followUp: RemoteFollowUp, direction: 'up' | 'down') => {
    if (actionKey || !isConnected || !moveSupported) return;
    const index = orderIndex.get(followUp.id);
    if (index === undefined) return;
    const beforeFollowUpID =
      direction === 'up' ? followUps[index - 1]?.id : followUps[index + 2]?.id;
    if (direction === 'up' && !beforeFollowUpID) return;
    if (direction === 'down' && !followUps[index + 1]) return;
    setActionKey(`move:${followUp.id}`);
    setQueueError(null);
    try {
      // 不本地重排：等这次响应的队列快照回填，避免与服务端顺序打架
      await moveThreadQueue({ threadID, followUpID: followUp.id, beforeFollowUpID });
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.moveFollowUpFailed);
      // 失败后拉一次整队，保证界面与后端一致
      void listThreadQueue(threadID).catch(() => {});
    } finally {
      setActionKey(null);
    }
  }, [actionKey, followUps, isConnected, listThreadQueue, moveSupported, moveThreadQueue, orderIndex, t, threadID]);

  // 进入编辑：宿主声明 threads.queue.edit 时先 begin 借出第一条，其余组内条目仍就地编辑
  const handleBeginGroupEdit = useCallback(async (group: RemoteFollowUp[]) => {
    if (actionKey || group.length === 0) return;
    const groupID = queueGroupID(group[0]);
    setEditDrafts((previous) => ({
      ...previous,
      ...Object.fromEntries(group.map((followUp) => [followUp.id, followUp.text]))
    }));
    setEditingGroupID(groupID);
    if (!queueEditSupported) return;
    const target = group[0];
    setActionKey(`edit-begin:${groupID}`);
    setQueueError(null);
    try {
      const result = await editThreadQueueDraft({
        threadID,
        action: 'begin',
        followUpID: target.id,
        // 借出时把输入框现有草稿寄存给宿主，保存/取消时由宿主还原
        draft: { text: composerDraft.text, attachments: composerDraft.attachmentIDs }
      });
      setBorrowedID(result.followUpID ?? target.id);
      if (result.draft.text && result.draft.text !== target.text) {
        setEditDrafts((previous) => ({ ...previous, [target.id]: result.draft.text }));
      }
    } catch (err) {
      // 借出失败不拦用户：退回原有的就地编辑（threads.queue.update）
      setBorrowedID(null);
      setQueueError(err instanceof Error ? err.message : t.borrowFollowUpEditFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, composerDraft, editThreadQueueDraft, queueEditSupported, t, threadID]);

  const handleSaveGroup = useCallback(async (group: RemoteFollowUp[]) => {
    if (actionKey || group.length === 0) return;
    const groupID = queueGroupID(group[0]);
    setActionKey(`edit:${groupID}`);
    setQueueError(null);
    try {
      for (const followUp of group) {
        const nextText = editDrafts[followUp.id] ?? followUp.text;
        const attachments = followUp.attachments.map((attachment) => attachment.id);
        if (queueEditSupported && borrowedID === followUp.id) {
          // save 已覆盖 update 的效果：借出的那一条只发 save，并释放租借
          await editThreadQueueDraft({
            threadID,
            action: 'save',
            followUpID: followUp.id,
            draft: { text: nextText, attachments }
          });
          setBorrowedID(null);
          continue;
        }
        if (nextText === followUp.text) continue;
        await updateThreadQueue({ threadID, followUpID: followUp.id, text: nextText, attachments });
      }
      setEditingGroupID(null);
      setEditDrafts({});
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.editFollowUpFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, borrowedID, editDrafts, editThreadQueueDraft, queueEditSupported, t, threadID, updateThreadQueue]);

  const handleCancelGroupEdit = useCallback(async () => {
    if (actionKey) return;
    const borrowed = borrowedID;
    setEditDrafts({});
    setEditingGroupID(null);
    setBorrowedID(null);
    if (!borrowed || !queueEditSupported) return;
    setActionKey(`edit-cancel:${borrowed}`);
    setQueueError(null);
    try {
      const result = await editThreadQueueDraft({ threadID, action: 'cancel' });
      if (result.vanished) await listThreadQueue(threadID);
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.cancelFollowUpEditFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, borrowedID, editThreadQueueDraft, listThreadQueue, queueEditSupported, t, threadID]);

  const handleRemoveGroup = useCallback(async (group: RemoteFollowUp[]) => {
    if (actionKey || group.length === 0) return;
    const groupID = queueGroupID(group[0]);
    setActionKey(`remove-group:${groupID}`);
    setQueueError(null);
    try {
      for (const followUp of group) await removeThreadQueue(threadID, followUp.id);
      setEditingGroupID(null);
      setEditDrafts({});
      setBorrowedID(null);
    } catch (err) {
      setQueueError(err instanceof Error ? err.message : t.removeFollowUpGroupFailed);
    } finally {
      setActionKey(null);
    }
  }, [actionKey, removeThreadQueue, t, threadID]);

  const visible = queueSupported && groups.length > 0;
  // 队列清空时顺带收起，避免下次排队时突然弹开
  useEffect(() => {
    if (!visible && expanded) onExpandedChange(false);
  }, [expanded, onExpandedChange, visible]);

  if (!visible) return null;

  // 插话只在会话运行中、provider 支持、且这一条没有附件时提供（后端无法把附件注入当前轮）
  const steerAvailable = isRunning && providerSupportsSteer(provider);
  const actionDisabled = Boolean(actionKey) || !isConnected;

  return (
    <>
      <button
        type="button"
        onClick={() => onExpandedChange(!expanded)}
        aria-expanded={expanded}
        className={`${COMPOSER_PILL_CLASS} shrink-0 ${queueError ? 'text-[var(--danger-foreground)]' : 'text-foreground'}`}
      >
        {t.followUpQueueCount(followUps.length)}
      </button>

      {expanded && (
        <div role="dialog" aria-label={t.followUpQueueAria} className={COMPOSER_POPOVER_CLASS}>
          <div className="flex items-center justify-between gap-2 border-b border-border px-3 py-2 text-caption text-muted">
            <span className="shrink-0 font-medium">{t.followUpQueueAria}</span>
            {queueError ? (
              <span className="min-w-0 break-words text-[var(--danger-foreground)]" role="alert">{queueError}</span>
            ) : (
              <span>{followUps.length}</span>
            )}
          </div>
          <ul ref={scrollRef} className="max-h-[45dvh] divide-y divide-border-subtle overflow-y-auto overflow-x-hidden px-3">
            {groups.map(([groupID, group]) => {
              // 系统条目（priority：子代理汇报、提问转交与通知）整组只读，不提供编辑与撤回。
              const isSystem = group.some((followUp) => followUp.system);
              const editing = !isSystem && editingGroupID === groupID;
              const grouped = group.length > 1;
              const editActions = !isSystem && (
                <>
                  <button
                    type="button"
                    disabled={actionDisabled}
                    onClick={() => void (editing ? handleSaveGroup(group) : handleBeginGroupEdit(group))}
                    className={`${ACTION_CLASS} ${editing ? 'text-[var(--primary)]' : 'text-muted'}`}
                  >
                    {actionKey === `edit-begin:${groupID}`
                      ? t.preparing
                      : actionKey === `edit:${groupID}`
                      ? t.savingShort
                      : editing
                      ? grouped ? t.saveGroup : c.save
                      : grouped ? t.editGroup : t.editFollowUp}
                  </button>
                  {editing && (
                    <button
                      type="button"
                      disabled={actionDisabled}
                      onClick={() => void handleCancelGroupEdit()}
                      className={`${ACTION_CLASS} text-muted`}
                    >
                      {actionKey?.startsWith('edit-cancel:') ? t.cancelingShort : c.cancel}
                    </button>
                  )}
                </>
              );
              const removeAction = !isSystem && (
                <button
                  type="button"
                  disabled={actionDisabled}
                  onClick={() => void handleRemoveGroup(group)}
                  className={`${ACTION_CLASS} ml-auto text-[var(--danger-foreground)]`}
                >
                  {actionKey === `remove-group:${groupID}`
                    ? t.removingShort
                    : grouped ? t.removeGroup : t.removeFollowUp}
                </button>
              );
              return (
                <li key={groupID} className="pt-2.5">
                  {(grouped || isSystem) && (
                    <p className="pb-1 text-mc-caption text-muted">
                      {isSystem ? t.systemMessageBadge : t.followUpGroupCount(group.length)}
                    </p>
                  )}
                  {group.map((followUp) => {
                    const index = orderIndex.get(followUp.id);
                    const isFirst = index === 0;
                    const isLast = index !== undefined && index === followUps.length - 1;
                    return (
                      <div key={followUp.id} data-follow-up-id={followUp.id}>
                        {editing ? (
                          <input
                            value={editDrafts[followUp.id] ?? followUp.text}
                            onChange={(event) =>
                              setEditDrafts((previous) => ({ ...previous, [followUp.id]: event.target.value }))
                            }
                            aria-label={t.editFollowUpAria(followUp.id)}
                            className="mb-1 min-h-[44px] w-full rounded-lg border border-[var(--input-border)] bg-[var(--screen)] px-2 text-[16px] text-foreground outline-none focus:border-[var(--primary)]"
                          />
                        ) : (
                          <>
                            <p className="whitespace-pre-wrap break-words text-caption text-foreground">
                              {followUp.text || t.imageFollowUpFallback}
                            </p>
                            {followUp.attachments.length > 0 && (
                              <p className="mt-0.5 text-mc-caption text-muted">
                                {t.imageCount(followUp.attachments.length)}
                              </p>
                            )}
                          </>
                        )}
                        {(!editing || !grouped) && (
                          <div className="flex flex-wrap items-center gap-x-5">
                            {!editing && (
                              <button
                                type="button"
                                disabled={actionDisabled}
                                onClick={() => void handleSendNow(followUp.id)}
                                className={`${ACTION_CLASS} text-[var(--primary)]`}
                              >
                                {actionKey === `send:${followUp.id}` ? t.sendingShort : t.sendNow}
                              </button>
                            )}
                            {!editing && !isSystem && steerAvailable && followUp.attachments.length === 0 && (
                              <button
                                type="button"
                                disabled={actionDisabled}
                                onClick={() => void handleSteer(followUp)}
                                aria-label={t.steerFollowUpAria(followUp.text)}
                                className={`${ACTION_CLASS} text-[var(--primary)]`}
                              >
                                {actionKey === `steer:${followUp.id}` ? t.inserting : t.submitInsert}
                              </button>
                            )}
                            {!grouped && editActions}
                            {!editing && moveSupported && !isFirst && (
                              <button
                                type="button"
                                disabled={actionDisabled}
                                onClick={() => void handleMove(followUp, 'up')}
                                aria-label={t.moveUpAria(followUp.text)}
                                className={`${ACTION_CLASS} text-muted`}
                              >
                                {actionKey === `move:${followUp.id}` ? t.moving : t.moveUp}
                              </button>
                            )}
                            {!editing && moveSupported && !isLast && (
                              <button
                                type="button"
                                disabled={actionDisabled}
                                onClick={() => void handleMove(followUp, 'down')}
                                aria-label={t.moveDownAria(followUp.text)}
                                className={`${ACTION_CLASS} text-muted`}
                              >
                                {actionKey === `move:${followUp.id}` ? t.moving : t.moveDown}
                              </button>
                            )}
                            {!grouped && removeAction}
                          </div>
                        )}
                      </div>
                    );
                  })}
                  {grouped && !isSystem && (
                    <div className="flex flex-wrap items-center gap-x-5">
                      {editActions}
                      {removeAction}
                    </div>
                  )}
                </li>
              );
            })}
          </ul>
        </div>
      )}
    </>
  );
};
