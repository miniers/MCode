// 会话更多操作面板的「工作区」子页：本地/Worktree 模式切换。

import { useMessages } from '../../../i18n/LanguageProvider';
import { threadMessages } from '../../../i18n/messages/thread';
import type { RemoteComposerOptions, RemoteThreadSummary } from '../../../types/contract';

export interface ThreadMenuWorkspacePanelProps {
  latestSummary: RemoteThreadSummary;
  composerOptions: RemoteComposerOptions;
  composerOptionsSupported: boolean;
  updateComposerOptions: (
    next: RemoteComposerOptions | ((previous: RemoteComposerOptions) => RemoteComposerOptions)
  ) => void;
}

export function ThreadMenuWorkspacePanel({
  latestSummary,
  composerOptions,
  composerOptionsSupported,
  updateComposerOptions
}: ThreadMenuWorkspacePanelProps) {
  const t = useMessages(threadMessages);
  // 工作区模式只在首条消息发出前可改，已开始的会话只能看当前模式
  const currentMode =
    composerOptions.workspaceMode ?? (latestSummary.worktreeRequested ? 'worktree' : 'local');

  return (
    <div className="mt-4">
      {latestSummary.lastUserMessageAt ? (
        <p className="text-mc-caption text-[var(--foreground-muted)]">
          {t.workspaceLockedStarted(latestSummary.worktreeRequested ? t.workspaceWorktree : t.workspaceLocal)}
        </p>
      ) : (
        <div className="grid grid-cols-2 gap-1.5 p-1 rounded-xl bg-[var(--user-bubble)] border border-[var(--border)]">
          {(['local', 'worktree'] as const).map((mode) => {
            const active = currentMode === mode;
            return (
              <button
                key={mode}
                type="button"
                disabled={!composerOptionsSupported}
                onClick={() => updateComposerOptions((prev) => ({ ...prev, workspaceMode: mode }))}
                className={`min-h-[34px] rounded-lg text-xs font-medium transition ${
                  active
                    ? 'bg-[var(--card)] text-[var(--foreground)] shadow-sm font-semibold'
                    : 'text-[var(--foreground-muted)] hover:text-[var(--foreground)]'
                }`}
              >
                {mode === 'local' ? t.workspaceLocal : t.workspaceWorktree}
              </button>
            );
          })}
        </div>
      )}
    </div>
  );
}
