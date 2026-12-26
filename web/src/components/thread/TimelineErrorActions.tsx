import React, { useCallback, useEffect, useRef, useState } from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { threadMessages } from '../../i18n/messages/thread';
import type { ThreadMessage } from '../ThreadTimeline';
import type { RemoteThreadSummary } from '../../types/contract';
import { useRemoteCall } from '../../context/useRemoteCall';
import { capacityRetrySeconds, continuationPromptFor, errorRetryVisible } from '../../utils/continuation';

/**
 * 时间线错误消息下方的「继续」：点击发一条从中断处继续的提示，不重发上一条用户消息。
 * 满载/限流类错误由宿主计时并自动重发，这里只显示倒计时与取消。
 */
export interface TimelineErrorActionsProps {
  message: ThreadMessage;
  isLast: boolean;
  isRunning: boolean;
  onContinue: (prompt: string) => Promise<void> | void;
  threadID?: string;
  /** 宿主下发的自动重试进度，只在它属于这条消息时传入。 */
  autoRetry?: RemoteThreadSummary['autoRetry'];
}

export const TimelineErrorActions: React.FC<TimelineErrorActionsProps> = ({
  message,
  isLast,
  isRunning,
  onContinue,
  threadID,
  autoRetry
}) => {
  const t = useMessages(threadMessages);
  const { call } = useRemoteCall();
  const [sending, setSending] = useState(false);
  const [canceling, setCanceling] = useState(false);
  const [now, setNow] = useState(() => Date.now());
  const onContinueRef = useRef(onContinue);
  onContinueRef.current = onContinue;
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  const nextAt = autoRetry?.nextAt ? Date.parse(autoRetry.nextAt) : 0;
  useEffect(() => {
    if (!nextAt) return;
    setNow(Date.now());
    const timer = setInterval(() => setNow(Date.now()), 500);
    return () => clearInterval(timer);
  }, [nextAt]);

  const send = useCallback((prompt: string) => {
    setSending(true);
    void Promise.resolve(onContinueRef.current(prompt)).finally(() => {
      if (mountedRef.current) setSending(false);
    });
  }, []);

  // 发送会让宿主作废等待中的自动重试，不必先取消。
  const handleContinue = () => send(continuationPromptFor(message));

  const handleCancelRetry = () => {
    if (!threadID) return;
    setCanceling(true);
    // 失败时保留按钮，让用户能再点；成功后宿主推送的摘要会去掉倒计时。
    void call('threads.autoRetry.cancel', { threadID, messageID: message.id })
      .catch(() => undefined)
      .finally(() => {
        if (mountedRef.current) setCanceling(false);
      });
  };

  const armed = nextAt > 0;
  if (!armed && !errorRetryVisible(isLast, isRunning)) return null;

  return (
    <div className="mt-2 flex flex-wrap items-center gap-2">
      {armed && (
        <span className="text-mc-caption text-[var(--foreground-muted)]">
          {t.autoRetryCountdown(capacityRetrySeconds(nextAt - now), autoRetry?.attempt ?? 1, autoRetry?.maxAttempts ?? 1)}
        </span>
      )}
      <button
        type="button"
        onClick={handleContinue}
        disabled={sending}
        title={t.continueFromInterruptTitle}
        className="inline-flex min-h-[28px] shrink-0 items-center gap-1.5 rounded-full border border-[var(--border)] bg-[var(--card)] px-2.5 text-mc-caption font-semibold text-[var(--foreground)] transition hover:bg-[var(--user-bubble)] active:scale-95 disabled:opacity-40"
      >
        {sending ? t.continuing : t.continueAction}
      </button>
      {armed && (
        <button
          type="button"
          onClick={handleCancelRetry}
          disabled={canceling}
          className="inline-flex min-h-[28px] shrink-0 items-center rounded-full px-2 text-mc-caption text-[var(--foreground-muted)] transition hover:text-[var(--foreground)] active:scale-95"
        >
          {t.cancelAutoRetry}
        </button>
      )}
    </div>
  );
};
