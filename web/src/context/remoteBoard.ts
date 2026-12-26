import { useCallback } from 'react';
import { msg } from '../i18n';
import { logicContextMessages } from '../i18n/messages/logicContext';
import type { Dispatch, SetStateAction } from 'react';
import type { McodeRpcClient } from '../services/rpc';
import { RpcError } from '../services/rpc';
import type {
  ConnectionState,
  GetDiffResult,
  RemoteCapabilityDeclaration,
  ReviewDecision,
  TaskStatus
} from '../types/contract';
import { makeActionID } from './remoteGuards';

interface Ref<T> {
  current: T;
}
interface UseRemoteBoardActionsOptions {
  clientRef: Ref<McodeRpcClient | null>;
  connectionStateRef: Ref<ConnectionState>;
  isSyncingRef: Ref<boolean>;
  capabilities: RemoteCapabilityDeclaration | null;
  setActiveActionTaskID: Dispatch<SetStateAction<string | null>>;
  setActionLoadingText: Dispatch<SetStateAction<string | null>>;
}

export function useRemoteBoardActions({
  clientRef,
  connectionStateRef,
  isSyncingRef,
  capabilities,
  setActiveActionTaskID,
  setActionLoadingText
}: UseRemoteBoardActionsOptions) {
  const runAction = useCallback(
    async <T,>(resourceID: string, loadingText: string, operation: () => Promise<T>): Promise<T> => {
      const client = clientRef.current;
      if (!client || !client.isReady || connectionStateRef.current !== 'connected') {
        throw new Error(msg(logicContextMessages).noValidMacConnectionDisabled);
      }
      if (isSyncingRef.current) {
        throw new Error(msg(logicContextMessages).syncingBoardDisabled);
      }
      setActiveActionTaskID(resourceID);
      setActionLoadingText(loadingText);
      try {
        return await operation();
      } catch (error) {
        if (error instanceof RpcError && error.code === -32009) {
          await client.refreshBoard().catch(() => undefined);
        }
        throw error;
      } finally {
        setActiveActionTaskID(null);
        setActionLoadingText(null);
      }
    },
    [clientRef, connectionStateRef, isSyncingRef, setActionLoadingText, setActiveActionTaskID]
  );

  const requireFeature = useCallback((feature: string) => {
    if (capabilities && !capabilities.features.includes(feature)) {
      throw new Error(msg(logicContextMessages).hostMissingBoardFeature);
    }
  }, [capabilities]);

  const moveTask = useCallback(
    async (taskID: string, status: TaskStatus, expectedRevision?: number) => {
      await runAction(taskID, msg(logicContextMessages).movingTask, () => clientRef.current!.moveTask({
        taskID,
        status,
        expectedRevision,
        actionID: makeActionID()
      }));
    },
    [clientRef, runAction]
  );

  const startTask = useCallback(
    async (taskID: string, expectedRevision?: number) => {
      await runAction(taskID, msg(logicContextMessages).startingTask, () => clientRef.current!.startTask({
        taskID,
        expectedRevision,
        actionID: makeActionID()
      }));
    },
    [clientRef, runAction]
  );

  const reviewTask = useCallback(
    async (taskID: string, decision: ReviewDecision, feedback?: string, expectedRevision?: number) => {
      await runAction(
        taskID,
        decision === 'accept' ? msg(logicContextMessages).acceptingTask : decision === 'reject' ? msg(logicContextMessages).rejectingTask : msg(logicContextMessages).requestingReview,
        () => clientRef.current!.reviewTask({ taskID, decision, feedback, expectedRevision, actionID: makeActionID() })
      );
    },
    [clientRef, runAction]
  );

  const getDiff = useCallback(
    async (taskID: string): Promise<GetDiffResult> => {
      const client = clientRef.current;
      if (!client || !client.isReady || connectionStateRef.current !== 'connected') {
        throw new Error(msg(logicContextMessages).noValidMacConnectionDiff);
      }
      return client.getDiff({ taskID });
    },
    [clientRef, connectionStateRef]
  );

  const mutateGoal = useCallback(async (
    goalID: string,
    expectedRevision: number,
    method: 'goals.start' | 'goals.pause' | 'goals.cancel',
    loadingText: string
  ) => {
    requireFeature('kanban.goals');
    await runAction(goalID, loadingText, () => clientRef.current!.mutateGoal(method, {
      goalID,
      expectedRevision,
      actionID: makeActionID()
    }));
  }, [clientRef, requireFeature, runAction]);

  const startGoal = useCallback((goalID: string, expectedRevision: number) =>
    mutateGoal(goalID, expectedRevision, 'goals.start', msg(logicContextMessages).startingGoal), [mutateGoal]);
  const pauseGoal = useCallback((goalID: string, expectedRevision: number) =>
    mutateGoal(goalID, expectedRevision, 'goals.pause', msg(logicContextMessages).pausingGoal), [mutateGoal]);
  const cancelGoal = useCallback((goalID: string, expectedRevision: number) =>
    mutateGoal(goalID, expectedRevision, 'goals.cancel', msg(logicContextMessages).cancellingGoal), [mutateGoal]);

  const replanGoal = useCallback(async (goalID: string, feedback: string, expectedRevision: number) => {
    requireFeature('kanban.goals');
    await runAction(goalID, msg(logicContextMessages).replanningGoal, () => clientRef.current!.replanGoal({
      goalID,
      feedback,
      expectedRevision,
      actionID: makeActionID()
    }));
  }, [clientRef, requireFeature, runAction]);

  const mutateGoalTask = useCallback(async (
    taskID: string,
    expectedRevision: number,
    method: 'goals.retryTask' | 'goals.skipTask',
    loadingText: string
  ) => {
    requireFeature('kanban.goals');
    await runAction(taskID, loadingText, () => clientRef.current!.mutateGoalTask(method, {
      taskID,
      expectedRevision,
      actionID: makeActionID()
    }));
  }, [clientRef, requireFeature, runAction]);

  const retryGoalTask = useCallback((taskID: string, expectedRevision: number) =>
    mutateGoalTask(taskID, expectedRevision, 'goals.retryTask', msg(logicContextMessages).retryingTask), [mutateGoalTask]);
  const skipGoalTask = useCallback((taskID: string, expectedRevision: number) =>
    mutateGoalTask(taskID, expectedRevision, 'goals.skipTask', msg(logicContextMessages).skippingTask), [mutateGoalTask]);

  return {
    moveTask,
    startTask,
    reviewTask,
    getDiff,
    startGoal,
    pauseGoal,
    cancelGoal,
    replanGoal,
    retryGoalTask,
    skipGoalTask
  };
}
