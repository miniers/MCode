// 分享动作：从回复分支、转发到新会话。

import { useCallback, useRef, useState } from 'react';
import { useMessages } from '../../i18n/LanguageProvider';
import { threadMessages } from '../../i18n/messages/thread';
import { RpcError } from '../../services/rpc';
import { makeActionID } from '../../context/remoteGuards';
import type { RemoteContextType } from '../../context/remoteTypes';

interface UseThreadShareActionsParams {
  threadID: string;
  projectID: string;
  shareActionsBlocked: boolean;
  branchThread: RemoteContextType['branchThread'];
  forwardThread: RemoteContextType['forwardThread'];
  loadThreads: RemoteContextType['loadThreads'];
}

export function useThreadShareActions({
  threadID,
  projectID,
  shareActionsBlocked,
  branchThread,
  forwardThread,
  loadThreads
}: UseThreadShareActionsParams) {
  const t = useMessages(threadMessages);
  // 分支到新会话确认弹窗状态
  const [branchConfirmMessageID, setBranchConfirmMessageID] = useState<string | null>(null);
  const [isBranching, setIsBranching] = useState(false);
  const [branchError, setBranchError] = useState<string | null>(null);
  // 转发到新会话
  const [forwardConfirmOpen, setForwardConfirmOpen] = useState(false);
  const [isForwarding, setIsForwarding] = useState(false);
  const [forwardError, setForwardError] = useState<string | null>(null);
  const forwardActionRef = useRef<string | null>(null);
  const handleConfirmBranch = useCallback(async () => {
    if (!branchConfirmMessageID || isBranching) return;
    setIsBranching(true);
    setBranchError(null);
    try {
      const actionID = makeActionID();
      const res = await branchThread({
        threadID,
        messageID: branchConfirmMessageID,
        actionID
      });
      if (res?.threadID) {
        setBranchConfirmMessageID(null);
        void loadThreads(projectID || null);
        window.location.hash = `#/t/${encodeURIComponent(res.threadID)}`;
      } else {
        throw new Error(t.macNoNewChatID);
      }
    } catch (err) {
      setBranchError(err instanceof Error ? err.message : t.branchFailed);
    } finally {
      setIsBranching(false);
    }
  }, [branchConfirmMessageID, isBranching, branchThread, threadID, projectID, loadThreads, t]);

  // 转发到新会话：把整段对话上下文带入新会话。同一份确认超时后沿用原 actionID，宿主按 actionID 幂等。
  const handleConfirmForward = useCallback(async () => {
    if (isForwarding || shareActionsBlocked) return;
    setIsForwarding(true);
    setForwardError(null);
    const actionID = forwardActionRef.current ?? makeActionID();
    forwardActionRef.current = actionID;
    try {
      const res = await forwardThread({ threadID, actionID });
      if (!res?.threadID) throw new Error(t.macNoNewChatID);
      forwardActionRef.current = null;
      setForwardConfirmOpen(false);
      void loadThreads(projectID || null);
      window.location.hash = `#/t/${encodeURIComponent(res.threadID)}`;
    } catch (err) {
      if (err instanceof RpcError) {
        forwardActionRef.current = null;
        setForwardError(err.message || t.forwardFailed);
      } else {
        setForwardError(
          t.forwardUnconfirmed(err instanceof Error ? err.message : t.networkError)
        );
      }
    } finally {
      setIsForwarding(false);
    }
  }, [forwardThread, isForwarding, projectID, loadThreads, shareActionsBlocked, t, threadID]);

  const handleBranchMessage = useCallback((messageID: string) => {
    setBranchError(null);
    setBranchConfirmMessageID(messageID);
  }, []);

  return {
    branchConfirmMessageID,
    setBranchConfirmMessageID,
    isBranching,
    branchError,
    setBranchError,
    handleConfirmBranch,
    forwardConfirmOpen,
    setForwardConfirmOpen,
    isForwarding,
    forwardError,
    setForwardError,
    forwardActionRef,
    handleConfirmForward,
    handleBranchMessage
  };
}
