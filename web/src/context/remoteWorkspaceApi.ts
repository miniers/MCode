import { useCallback } from 'react';
import type { McodeRpcClient } from '../services/rpc';
import type {
  RemoteCapabilityDeclaration,
  RemoteFilesListResult,
  RemoteFilesReadResult,
  RemoteFilesSearchResult,
  RemoteThreadsMediaReadParams,
  RemoteThreadsMediaReadResult
} from '../types/contract';
import { msg } from '../i18n';
import { logicContextMessages } from '../i18n/messages/logicContext';

interface Ref<T> {
  current: T;
}

interface UseRemoteWorkspaceApiOptions {
  clientRef: Ref<McodeRpcClient | null>;
  capabilities: RemoteCapabilityDeclaration | null;
}

/**
 * 工作区只读接口：目录浏览、文件读取与搜索、消息图片读取。
 */
export function useRemoteWorkspaceApi({ clientRef, capabilities }: UseRemoteWorkspaceApiOptions) {

  const listThreadFiles = useCallback(async (
    target: string | { threadID?: string; projectID?: string },
    subpath?: string
  ): Promise<RemoteFilesListResult> => {
    const client = clientRef.current;
    if (!client) throw new Error(msg(logicContextMessages).notConnectedWorkspaceDir);
    if (capabilities && (
      !capabilities.methods.includes('files.list') ||
      !capabilities.features?.includes('files.read')
    )) {
      throw new Error(msg(logicContextMessages).hostMissingWorkspaceBrowse);
    }
    const result = await client.listThreadFiles(target, subpath);
    if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedReloadWorkspaceDir);
    return result;
  }, [capabilities, clientRef]);

  const readThreadFile = useCallback(async (
    threadID: string,
    path: string,
    offset?: number,
    length?: number
  ): Promise<RemoteFilesReadResult> => {
    const client = clientRef.current;
    if (!client) throw new Error(msg(logicContextMessages).notConnectedReadFile);
    if (capabilities && (
      !capabilities.methods.includes('files.read') ||
      !capabilities.features?.includes('files.read')
    )) {
      throw new Error(msg(logicContextMessages).hostMissingWorkspaceBrowse);
    }
    const result = await client.readThreadFile(threadID, path, offset, length);
    if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedReloadFile);
    return result;
  }, [capabilities, clientRef]);

  const searchThreadFiles = useCallback(async (
    target: string | { threadID?: string; projectID?: string },
    query: string,
    path?: string
  ): Promise<RemoteFilesSearchResult> => {
    const client = clientRef.current;
    if (!client) throw new Error(msg(logicContextMessages).notConnectedSearchWorkspace);
    if (capabilities && (
      !capabilities.methods.includes('files.search') ||
      !capabilities.features?.includes('files.read')
    )) {
      throw new Error(msg(logicContextMessages).hostMissingWorkspaceBrowse);
    }
    const result = await client.searchThreadFiles(target, query, path);
    if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedResearchWorkspace);
    return result;
  }, [capabilities, clientRef]);

  const readThreadMedia = useCallback(async (
    params: RemoteThreadsMediaReadParams
  ): Promise<RemoteThreadsMediaReadResult> => {
    const client = clientRef.current;
    if (!client) throw new Error(msg(logicContextMessages).notConnectedReadImage);
    if (capabilities && (
      !capabilities.methods.includes('threads.media.read') ||
      !capabilities.features?.includes('threads.media')
    )) {
      throw new Error(msg(logicContextMessages).hostMissingMediaRead);
    }
    const result = await client.readThreadMedia(params);
    if (clientRef.current !== client) throw new Error(msg(logicContextMessages).connChangedReloadImage);
    return result;
  }, [capabilities, clientRef]);

  return {
    listThreadFiles,
    readThreadFile,
    searchThreadFiles,
    readThreadMedia
  };
}
