// 会话菜单扩展 RPC：会话级编排模式/只规划/子代理档位、标题重生成。
// 与 remoteSwarmApi 同构：连接更换后立即作废在途结果，宿主未声明能力时给中文报错。

import { useCallback } from 'react';
import type { McodeRpcClient } from '../services/rpc';
import type { RemoteCapabilityDeclaration, RemoteThreadSummary } from '../types/contract';
import type { RemoteSwarmState } from '../types/swarm';
import type {
  RemoteThreadsTitleRegenerateResult,
  RuntimeLimitTextResult
} from '../types/generated';
import { msg } from '../i18n';
import { logicContextMessages } from '../i18n/messages/logicContext';

interface Ref<T> {
  current: T;
}

/** 与宿主 threads.swarm.setMode 一致的工作模式取值 */
export type RemoteSwarmThreadMode = NonNullable<RemoteThreadSummary['swarmMode']>;

interface UseRemoteThreadMenuApiOptions {
  clientRef: Ref<McodeRpcClient | null>;
  capabilities: RemoteCapabilityDeclaration | null;
}

function assertMethod(capabilities: RemoteCapabilityDeclaration | null, method: string): void {
  if (capabilities && !capabilities.methods.includes(method)) {
    throw new Error(msg(logicContextMessages).hostMissingMethod(method));
  }
}

/**
 * 会话菜单（编排模式、只规划覆盖、子代理档位覆盖、标题重生成）的 RPC 集合。
 */
export function useRemoteThreadMenuApi({ clientRef, capabilities }: UseRemoteThreadMenuApiOptions) {
  const setThreadSwarmMode = useCallback(
    async (params: {
      threadID: string;
      mode: RemoteSwarmThreadMode;
      actionID: string;
    }): Promise<RemoteThreadSummary> => {
      const client = clientRef.current;
      if (!client) throw new Error(msg(logicContextMessages).notConnectedSetMode);
      assertMethod(capabilities, 'threads.swarm.setMode');
      const result = await client.setThreadSwarmMode(params);
      if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedConfirmMode);
      return result;
    },
    [capabilities, clientRef]
  );

  const setThreadSwarmPlansOnly = useCallback(
    async (params: {
      threadID: string;
      plansOnly: boolean | null;
      actionID: string;
    }): Promise<RemoteSwarmState> => {
      const client = clientRef.current;
      if (!client) throw new Error(msg(logicContextMessages).notConnectedSetLeadPlansOnly);
      assertMethod(capabilities, 'threads.swarm.setPlansOnly');
      const result = await client.setThreadSwarmPlansOnly(params);
      if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedConfirmLeadPlansOnly);
      return result;
    },
    [capabilities, clientRef]
  );

  const setThreadSwarmBeeTiers = useCallback(
    async (params: {
      threadID: string;
      beeTiers: string;
      actionID?: string;
    }): Promise<RemoteSwarmState> => {
      const client = clientRef.current;
      if (!client) throw new Error(msg(logicContextMessages).notConnectedSaveBeeTiersOverride);
      assertMethod(capabilities, 'threads.swarm.setBeeTiers');
      const result = await client.setThreadSwarmBeeTiers(params);
      if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedConfirmBeeTiersOverride);
      return result;
    },
    [capabilities, clientRef]
  );

  const regenerateThreadTitle = useCallback(
    async (threadID: string): Promise<RemoteThreadsTitleRegenerateResult> => {
      const client = clientRef.current;
      if (!client) throw new Error(msg(logicContextMessages).notConnectedRegenerateTitle);
      assertMethod(capabilities, 'threads.title.regenerate');
      const result = await client.regenerateThreadTitle(threadID);
      if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedConfirmTitle);
      return result;
    },
    [capabilities, clientRef]
  );

  const limitProviderText = useCallback(
    async (threadID: string): Promise<RuntimeLimitTextResult> => {
      const client = clientRef.current;
      if (!client) throw new Error(msg(logicContextMessages).notConnectedGenerateHandoff);
      assertMethod(capabilities, 'threads.provider.limitText');
      const result = await client.limitProviderText(threadID);
      if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedConfirmHandoff);
      return result;
    },
    [capabilities, clientRef]
  );

  return {
    setThreadSwarmMode,
    setThreadSwarmPlansOnly,
    setThreadSwarmBeeTiers,
    regenerateThreadTitle,
    limitProviderText
  };
}
