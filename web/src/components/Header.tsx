// 移动首页顶栏：项目范围、连接胶囊与设置 sheet。

import React, { useEffect, useMemo, useRef, useState } from 'react';
import { useRemote, useRemoteActions, useRemoteMeta } from '../context/RemoteContext';
import { isThreadBusy } from '../context/remoteGuards';
import { AlwaysAllowedSection } from './AlwaysAllowedSection';
import { AttentionSheet } from './AttentionSheet';
import { ConfirmDialog } from './ConfirmDialog';
import {
  REMOTE_ATTENTION_LIST_METHOD,
  useAttentionInbox
} from '../context/remoteAttentionApi';
import { useRemoteCall } from '../context/useRemoteCall';
import { useRemoteSettingsApi } from '../context/remoteSettingsApi';
import {
  getStoredAutoCollapse,
  parsePairingInput,
  setStoredAutoCollapse
} from '../services/storage';
import type { RemoteThreadSummary } from '../types/contract';
import {
  ArrowPathIcon,
  BellIcon,
  ChevronDownIcon,
  ComputerDesktopIcon,
  MoonIcon,
  SettingsIcon,
  SunIcon
} from './Icons';
import { LazyBoundary } from './LazyFallback';
import { SettingsRow, SettingsSection, SettingsStackedRow, SettingsSwitch } from './settings/SettingsLayout';
import { SettingsShell } from './settings/SettingsShell';
import { DevicesSection } from './settings/DevicesSection';
import { DeviceAppSection } from './settings/DeviceAppSection';
import { AttentionSettingsRowView } from './settings/AttentionSettingsRowView';
import { SETTINGS_ITEMS } from './settings/settingsIndex';
import { CONNECTION_NOTICE_DELAY_MS, connectionNoticeText } from './connectionNotice';
import { pickableProjects } from '../utils/builtinProjects';
import { useLang, useMessages } from '../i18n/LanguageProvider';
import { commonMessages } from '../i18n/messages/common';
import { headerMessages } from '../i18n/messages/header';
import { settingsMessages } from '../i18n/messages/settings';

// 子代理档位抽屉只在设置里手动打开，体积不小，改为按需加载。
const SwarmTiersSheet = React.lazy(() =>
  import('./SwarmTiersSheet').then((module) => ({ default: module.SwarmTiersSheet }))
);

// 设置表单只在打开对应面板时才会渲染，首屏用不到，做成懒加载；
// 关闭状态下不渲染组件，也就不会去下载它们所在的 chunk。
const SettingsForm = React.lazy(() =>
  import('./SettingsForm').then((module) => ({ default: module.SettingsForm }))
);
const SkillsSettings = React.lazy(() =>
  import('./settings/SkillsSettings').then((module) => ({ default: module.SkillsSettings }))
);
// 「关于」页渲染更新日志 markdown，只在打开该设置页时才加载。
const AboutSection = React.lazy(() =>
  import('./settings/AboutSection').then((module) => ({ default: module.AboutSection }))
);
type HomePairingCode = { token: string; expiresAt: string };

function issuedPairingToken(value: string): string | null {
  try {
    const url = new URL(value);
    if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
    if (url.username || url.password || url.search || !url.hash.startsWith('#pair=')) return null;
    const entries = Array.from(new URLSearchParams(url.hash.slice(1)).entries());
    if (entries.length !== 1 || entries[0][0] !== 'pair') return null;
    const token = entries[0][1]?.trim() ?? '';
    return /^[0-9a-fA-F]{64}$/.test(token) ? token.toLowerCase() : null;
  } catch {
    return null;
  }
}

interface HeaderProps {
  actionsSlotRef?: (el: HTMLDivElement | null) => void;
  leadingSlotRef?: (el: HTMLDivElement | null) => void;
  settingsOpen: boolean;
  // 当前设置页（#/settings/<id>）；窄屏直接用它选中的 tab。
  settingsPageID?: string | null;
  onSettingsPageChange?: (pageID: string | null) => void;
  onOpenSettings: () => void;
  onCloseSettings: () => void;
}

const STATUS_SHOW_DELAY_MS = 800;

// 与会话列表 ThreadList 中 scopedThreads 的过滤条件保持一致（此处不按项目过滤），
// 这样顶栏「全部项目」的会话数与列表「全部」chip 的数字相同。
function isListedThread(thread: RemoteThreadSummary): boolean {
  return (
    !thread.isArchived &&
    !Boolean(
      (thread as { isHelper?: boolean }).isHelper ||
      (thread as { parentThreadID?: string | null }).parentThreadID
    )
  );
}

function useDelayedConnectionStatus(connectionState: string, isSyncing: boolean) {
  const isInterrupted = connectionState !== 'connected' || isSyncing;
  const [visible, setVisible] = useState(false);

  useEffect(() => {
    if (!isInterrupted) {
      setVisible(false);
      return;
    }
    const timer = window.setTimeout(() => setVisible(true), STATUS_SHOW_DELAY_MS);
    return () => window.clearTimeout(timer);
  }, [isInterrupted]);

  return visible ? { state: connectionState, isSyncing } : null;
}

interface AttentionSettingsRowProps {
  unresolvedCount: number;
  onOpen: () => void;
}

// 顶栏连接就绪后实时同步待处理计数，供顶栏角标与设置 → 总管页共同复用，避免打开设置时重复请求。
const AttentionHeaderMonitor: React.FC<{
  projectID: string | null;
  onCountChange: (count: number) => void;
}> = ({ projectID, onCountChange }) => {
  const { unresolvedCount } = useAttentionInbox(projectID);
  useEffect(() => {
    onCountChange(unresolvedCount);
  }, [onCountChange, unresolvedCount]);
  return null;
};

// 设置抽屉里的「待处理」入口：复用顶栏已拉取的未处理角标，点击打开待处理抽屉。
const AttentionSettingsRow: React.FC<AttentionSettingsRowProps> = ({ unresolvedCount, onOpen }) => {
  const { supportsMethod } = useRemoteCall();

  if (!supportsMethod(REMOTE_ATTENTION_LIST_METHOD)) return null;

  return <AttentionSettingsRowView unresolvedCount={unresolvedCount} onOpen={onOpen} />;
};

export const Header: React.FC<HeaderProps> = ({
  actionsSlotRef,
  leadingSlotRef,
  settingsOpen,
  settingsPageID,
  onSettingsPageChange,
  onOpenSettings,
  onCloseSettings
}) => {
  const t = useMessages(headerMessages);
  const s = useMessages(settingsMessages);
  const c = useMessages(commonMessages);
  const lang = useLang();
  const connectionCopy: Record<string, string> = {
    connected: t.connectionConnected,
    connecting: t.connectionConnecting,
    reconnecting: t.connectionReconnecting,
    auth_failed: t.connectionAuthFailed,
    unpaired: t.connectionUnpaired,
    disconnected: t.connectionDisconnected
  };
  const {
    projects,
    selectedProjectID,
    connectionState,
    isSyncing,
    theme,
    rememberDevice,
    deviceIdentity,
    forgetInProgress,
    capabilities
  } = useRemoteMeta();
  const {
    setSelectedProjectID,
    setTheme,
    refreshBoard,
    reconnect,
    clearAuth,
    setRememberDevice,
    renameDevice,
    forgetDevice,
    newPairingCode,
    loadProjects,
    loadThreads
  } = useRemoteActions();
  const { threads } = useRemote();

  // 「自动折叠思考过程」偏好与设置面板里的开关一一对应，默认开启
  const [autoCollapse, setAutoCollapse] = useState(() => getStoredAutoCollapse());
  // 宿主支持 settings.get 时，自动折叠交给 session.auto_collapse_reasoning 管，
  // 设置面板里由 SettingsForm 渲染，Header 这里只把远端值同步回本地偏好供时间线读取。
  const settingsApi = useRemoteSettingsApi();
  const { supportsMethod } = useRemoteCall();
  const remoteAutoCollapse = settingsApi.snapshot?.values['session.auto_collapse_reasoning'];
  useEffect(() => {
    if (typeof remoteAutoCollapse !== 'boolean') return;
    setStoredAutoCollapse(remoteAutoCollapse);
    setAutoCollapse(remoteAutoCollapse);
  }, [remoteAutoCollapse]);
  // 每次打开设置面板重拉一次，补上断线期间错过的 settings.changed。
  const reloadSettings = settingsApi.reload;
  useEffect(() => {
    if (!settingsOpen) return;
    reloadSettings();
  }, [reloadSettings, settingsOpen]);
  const [scopeOpen, setScopeOpen] = useState(false);
  const [scopeQuery, setScopeQuery] = useState('');
  const scopeSearchRef = useRef<HTMLInputElement>(null);
  const [showForgetConfirm, setShowForgetConfirm] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [refreshError, setRefreshError] = useState<string | null>(null);
  const [homePairingCode, setHomePairingCode] = useState<HomePairingCode | null>(null);
  const [homePairingBusy, setHomePairingBusy] = useState(false);
  const [homePairingCopied, setHomePairingCopied] = useState(false);
  const [homePairingError, setHomePairingError] = useState<string | null>(null);
  const [tiersOpen, setTiersOpen] = useState(false);
  const [attentionOpen, setAttentionOpen] = useState(false);
  const [attentionCount, setAttentionCount] = useState(0);
  const [renamingDevice, setRenamingDevice] = useState(false);
  const [deviceNameDraft, setDeviceNameDraft] = useState('');
  const [deviceRenameBusy, setDeviceRenameBusy] = useState(false);
  const [deviceRenameError, setDeviceRenameError] = useState<string | null>(null);

  const delayedStatus = useDelayedConnectionStatus(connectionState, isSyncing);
  const lastConnectedAt = useRef<number | null>(null);
  const previousConnectionState = useRef<string | null>(null);
  const [interruptedSince, setInterruptedSince] = useState<number | null>(null);
  const [online, setOnline] = useState(() => navigator.onLine);
  const [, setNoticeReady] = useState(false);

  useEffect(() => {
    const interrupted = connectionState === 'reconnecting' || connectionState === 'disconnected';
    const wasInterrupted = previousConnectionState.current === 'reconnecting' || previousConnectionState.current === 'disconnected';
    if (previousConnectionState.current === 'connected' && connectionState !== 'connected') {
      lastConnectedAt.current = Date.now();
    }
    previousConnectionState.current = connectionState;
    if (interrupted && !wasInterrupted) setInterruptedSince(Date.now());
    else if (!interrupted) setInterruptedSince(null);
  }, [connectionState]);

  useEffect(() => {
    if (interruptedSince === null) return;
    setNoticeReady(false);
    const timer = window.setTimeout(() => setNoticeReady(true), Math.max(0, interruptedSince + CONNECTION_NOTICE_DELAY_MS - Date.now()));
    return () => window.clearTimeout(timer);
  }, [interruptedSince]);

  useEffect(() => {
    const updateOnline = () => setOnline(navigator.onLine);
    window.addEventListener('online', updateOnline);
    window.addEventListener('offline', updateOnline);
    return () => {
      window.removeEventListener('online', updateOnline);
      window.removeEventListener('offline', updateOnline);
    };
  }, []);

  const noticeText = connectionNoticeText(connectionState, online, interruptedSince, lastConnectedAt.current, Date.now());

  const listedThreadCount = useMemo(() => threads.filter(isListedThread).length, [threads]);

  // 设置面板打开时收起项目范围菜单，避免两个浮层同时显示。
  useEffect(() => {
    if (settingsOpen) setScopeOpen(false);
  }, [settingsOpen]);

  useEffect(() => {
    if (!scopeOpen && !settingsOpen) return;
    const handleKeyDown = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      setScopeOpen(false);
      if (settingsOpen) onCloseSettings();
    };
    window.addEventListener('keydown', handleKeyDown);
    return () => window.removeEventListener('keydown', handleKeyDown);
  }, [onCloseSettings, scopeOpen, settingsOpen]);

  useEffect(() => {
    if (!scopeOpen) {
      setScopeQuery('');
    } else if (window.matchMedia('(hover: hover)').matches) {
      scopeSearchRef.current?.focus();
    }
  }, [scopeOpen]);

  const filteredProjects = pickableProjects(projects).filter((project) => {
    const query = scopeQuery.toLowerCase();
    return project.name.toLowerCase().includes(query) || project.path.toLowerCase().includes(query);
  });
  const projectName = projects.find((project) => project.id === selectedProjectID)?.name;
  const projectCounts = useMemo(() => {
    const counts = new Map<string, { attention: number; running: number }>();
    for (const thread of threads.filter(isListedThread)) {
      const current = counts.get(thread.projectID) ?? { attention: 0, running: 0 };
      if (thread.attention === 'approval' || thread.attention === 'input') current.attention += 1;
      if (isThreadBusy(thread)) current.running += 1;
      counts.set(thread.projectID, current);
    }
    return counts;
  }, [threads]);

  const selectProject = (projectID: string | null) => {
    setScopeOpen(false);
    setSelectedProjectID(projectID);
  };

  const handleRefresh = async () => {
    if (refreshing || connectionState !== 'connected') {
      if (connectionState !== 'connected') reconnect();
      return;
    }
    setRefreshing(true);
    setRefreshError(null);
    try {
      await Promise.all([
        refreshBoard(),
        loadProjects(),
        loadThreads(selectedProjectID)
      ]);
    } catch (error) {
      setRefreshError(error instanceof Error ? error.message : t.refreshFailed);
    } finally {
      setRefreshing(false);
    }
  };

  const handleForgetDevice = async () => {
    if (forgetInProgress) return;
    await forgetDevice();
    setShowForgetConfirm(false);
    onCloseSettings();
  };

  const handleGenerateHomePairingCode = async () => {
    if (homePairingBusy || connectionState !== 'connected') return;
    setHomePairingBusy(true);
    setHomePairingError(null);
    setHomePairingCopied(false);
    try {
      const result = await newPairingCode();
      const parsed = parsePairingInput(result.pairingURL);
      const token = parsed.token || issuedPairingToken(result.pairingURL);
      if (!token) throw new Error(parsed.error || t.invalidPairingLink);
      setHomePairingCode({ token, expiresAt: result.expiresAt });
    } catch (error) {
      setHomePairingError(error instanceof Error ? error.message : t.generatePairingFailed);
    } finally {
      setHomePairingBusy(false);
    }
  };

  const handleCopyHomePairingCode = async () => {
    if (!homePairingCode) return;
    if (!navigator.clipboard?.writeText) {
      setHomePairingError(t.copyUnsupported);
      return;
    }
    try {
      await navigator.clipboard.writeText(homePairingCode.token);
      setHomePairingCopied(true);
      setHomePairingError(null);
    } catch {
      setHomePairingError(t.copyFailed);
    }
  };

  const secureEntry = window.location.protocol === 'https:';
  const canGenerateHomePairing = capabilities?.methods.includes('session.newPairingCode') ?? true;
  // 离线时不可改名；宿主未声明 session.renameDevice 时也置灰，避免点了才报错
  const canRenameDevice =
    connectionState === 'connected' && (capabilities?.methods.includes('session.renameDevice') ?? true);

  const startRenameDevice = () => {
    if (!canRenameDevice) return;
    setDeviceNameDraft(deviceIdentity?.label || '');
    setDeviceRenameError(null);
    setRenamingDevice(true);
  };

  const cancelRenameDevice = () => {
    setRenamingDevice(false);
    setDeviceNameDraft('');
    setDeviceRenameError(null);
  };

  const handleRenameDevice = async () => {
    if (deviceRenameBusy || !canRenameDevice) return;
    const name = deviceNameDraft.trim();
    if (!name) {
      setDeviceRenameError(t.deviceNameEmpty);
      return;
    }
    if (Array.from(name).length > 64) {
      setDeviceRenameError(t.deviceNameTooLong);
      return;
    }
    setDeviceRenameBusy(true);
    setDeviceRenameError(null);
    try {
      await renameDevice(name);
      setRenamingDevice(false);
      setDeviceNameDraft('');
    } catch (error) {
      setDeviceRenameError(error instanceof Error ? error.message : t.deviceRenameFailed);
    } finally {
      setDeviceRenameBusy(false);
    }
  };

  // 宿主未声明 swarm.tiers.get 时整块入口不显示
  const canManageSwarmTiers = capabilities?.methods.includes('swarm.tiers.get') ?? false;

  const openSwarmTiers = () => {
    onCloseSettings();
    setTiersOpen(true);
  };

  const openAttention = () => {
    onCloseSettings();
    setAttentionOpen(true);
  };

  // 设置导航只列真正有内容的页：远程设置相关页在旧宿主（不支持 settings.get）时不出现。
  const isAttentionSupported = supportsMethod(REMOTE_ATTENTION_LIST_METHOD);

  useEffect(() => {
    if (connectionState !== 'connected' || !isAttentionSupported) {
      setAttentionCount(0);
    }
  }, [connectionState, isAttentionSupported]);
  const visibleSettingsPageIDs = settingsApi.supportsSettings
    ? [
        'conversation',
        'swarm',
        'steward',
        ...(capabilities?.methods.includes('skills.list') ? ['skills'] : []),
        'appearance',
        'device',
        'about'
      ]
    : ['conversation', 'appearance', 'device', 'about'];
  // 搜索与跳转只认当前可见的设置项：宿主缺键、能力不足的项不出现在结果里。
  const visibleSettingsItemIDs = SETTINGS_ITEMS.filter((item) => {
    if (!visibleSettingsPageIDs.includes(item.page)) return false;
    if (item.id === 'block-swarm-tiers') return canManageSwarmTiers;
    if (item.id === 'block-always-allowed') return settingsApi.supportsSettings;
    if (item.id === 'web-attention-inbox') return isAttentionSupported;
    if (item.settingsKey) {
      // 宿主不支持远程设置时只剩本地的「自动折叠思考过程」，它不写远程键，照常可见。
      if (!settingsApi.supportsSettings) return item.id === 'row-auto-collapse-reasoning';
      return settingsApi.snapshot?.writableKeys.includes(item.settingsKey) ?? false;
    }
    return true;
  }).map((item) => item.id);
  // 直接打开 #/settings/<不存在或不可见的 id> 时回到导航首页。
  const activeSettingsPageID =
    settingsPageID && visibleSettingsPageIDs.includes(settingsPageID) ? settingsPageID : null;

  return (
    <>
      <header
        className="app-header sticky top-0 z-20 shrink-0"
        style={{ paddingTop: 'calc(max(env(safe-area-inset-top), 0px) + 8px)' }}
      >
        <div className="app-header__inner">
          <div className="relative min-w-0 flex items-center justify-start">
            <button
              type="button"
              aria-haspopup="menu"
              aria-expanded={scopeOpen}
              onClick={() => setScopeOpen((open) => !open)}
              className="scope-button"
            >
              <span className="scope-button__label font-semibold">{projectName || t.allProjects}</span>
              <ChevronDownIcon className={`h-3.5 w-3.5 shrink-0 transition-transform text-muted ${scopeOpen ? 'rotate-180' : ''}`} />
            </button>

            {scopeOpen && (
              <div className="scope-menu" role="menu" aria-label={t.projectScope}>
                <div className="scope-menu__heading">{t.projectScope}</div>
                {projects.length > 8 && (
                  <div className="search-field">
                    <input ref={scopeSearchRef} type="search" placeholder={t.searchProjects} aria-label={t.searchProjects}
                      value={scopeQuery} onChange={(event) => setScopeQuery(event.target.value)}
                      onKeyDown={(event) => {
                        if (event.key === 'Enter' && filteredProjects[0]) {
                          event.preventDefault();
                          selectProject(filteredProjects[0].id);
                        }
                      }} />
                  </div>
                )}
                {!scopeQuery && <button
                  type="button"
                  role="menuitemradio"
                  aria-checked={selectedProjectID === null}
                  onClick={() => selectProject(null)}
                  className={`scope-menu__item ${selectedProjectID === null ? 'scope-menu__item--active' : ''}`}
                >
                  <span className="min-w-0">
                    <span className="scope-menu__title">{t.allProjects}</span>
                    <span className="scope-menu__meta">{t.chatCount(listedThreadCount)}</span>
                  </span>
                  <span className="scope-menu__check">{selectedProjectID === null ? '✓' : ''}</span>
                </button>}
                {filteredProjects.length === 0 && scopeQuery && <div className="scope-menu__heading">{t.noMatchingProjects}</div>}
                {filteredProjects.map((project) => {
                  const count = projectCounts.get(project.id) ?? { attention: 0, running: 0 };
                  const countsLoaded = selectedProjectID === null || selectedProjectID === project.id;
                  return (
                    <button
                      key={project.id}
                      type="button"
                      role="menuitemradio"
                      aria-checked={selectedProjectID === project.id}
                      onClick={() => selectProject(project.id)}
                      className={`scope-menu__item ${selectedProjectID === project.id ? 'scope-menu__item--active' : ''}`}
                    >
                      <span className="min-w-0">
                        <span className="scope-menu__title truncate">{project.name}</span>
                        {countsLoaded && (
                          <span className="scope-menu__meta">
                            {t.waitingCount(count.attention)}
                            <span aria-hidden="true"> · </span>
                            {t.runningCount(count.running)}
                          </span>
                        )}
                      </span>
                      <span className="scope-menu__check">{selectedProjectID === project.id ? '✓' : ''}</span>
                    </button>
                  );
                })}
              </div>
            )}
            <div ref={leadingSlotRef} className="ml-auto flex shrink-0 items-center" />
          </div>

          <div className="flex items-center justify-center min-w-0">
            <span className="text-base font-semibold text-foreground truncate">mcode</span>
          </div>

          <div className="app-header__actions flex items-center justify-end gap-1">
            {connectionState === 'connected' && isAttentionSupported && (
              <AttentionHeaderMonitor projectID={selectedProjectID} onCountChange={setAttentionCount} />
            )}
            {delayedStatus !== null && (
              <button
                type="button"
                onClick={delayedStatus.state === 'reconnecting' || delayedStatus.state === 'disconnected' ? reconnect : undefined}
                className={`${noticeText ? 'connection-capsule status-danger' : 'icon-button'} animate-fadeIn motion-reduce:animate-none`}
                aria-label={noticeText ?? (delayedStatus.isSyncing ? t.syncing : connectionCopy[delayedStatus.state] ?? t.connectionStatus)}
                title={noticeText ?? (delayedStatus.state === 'reconnecting' ? t.reconnectNow : (delayedStatus.isSyncing ? t.syncing : connectionCopy[delayedStatus.state]))}
              >
                {delayedStatus.isSyncing || delayedStatus.state === 'connecting' || delayedStatus.state === 'reconnecting' ? (
                  <span className="loading-spinner loading-spinner--small" />
                ) : (
                  <span className="h-2.5 w-2.5 rounded-full bg-danger shrink-0" />
                )}
                {noticeText && <span className="truncate">{noticeText}</span>}
              </button>
            )}
            <div ref={actionsSlotRef} className="contents" />
            {isAttentionSupported && (
              <button
                type="button"
                onClick={() => {
                  setScopeOpen(false);
                  setAttentionOpen(true);
                }}
                className="icon-button relative"
                aria-label={t.attentionItems}
                title={attentionCount > 0 ? t.attentionItemsWithCount(attentionCount) : t.attentionItems}
              >
                <span className="relative inline-flex">
                  <BellIcon className="h-4 w-4" />
                  {attentionCount > 0 && (
                    <span
                      aria-hidden="true"
                      className="absolute -right-2 -top-1.5 inline-flex h-4 min-w-4 items-center justify-center rounded-full bg-danger px-1 text-mc-caption font-bold leading-none text-white tabular-nums"
                    >
                      {attentionCount > 99 ? '99+' : attentionCount}
                    </span>
                  )}
                </span>
              </button>
            )}
            <button
              type="button"
              onClick={() => {
                setScopeOpen(false);
                onOpenSettings();
              }}
              className="icon-button"
              aria-label={t.openSettings}
              title={c.settings}
            >
              <SettingsIcon className="h-4 w-4" />
            </button>
          </div>
        </div>
      </header>

      {settingsOpen && (
        <SettingsShell
          onClose={onCloseSettings}
          pageID={activeSettingsPageID}
          onPageChange={onSettingsPageChange}
          visiblePageIDs={visibleSettingsPageIDs}
          visibleItemIDs={visibleSettingsItemIDs}
          renderPage={(pageID) => {
            switch (pageID) {
              case 'conversation':
                // 宿主不支持远程设置时，「会话」页只放本地的自动折叠开关。
                return settingsApi.supportsSettings ? (
                  <LazyBoundary label={t.loadingSettings}>
                    <SettingsForm
                      api={settingsApi}
                      page="conversation"
                    />
                    <AlwaysAllowedSection projectID={selectedProjectID} projectName={projectName} />
                  </LazyBoundary>
                ) : (
                  <SettingsSection title={s.sectionReply}>
                    <SettingsRow
                      itemID="row-auto-collapse-reasoning"
                      title={s.autoCollapseReasoning}
                      control={
                        <SettingsSwitch
                          checked={autoCollapse}
                          label={s.autoCollapseReasoning}
                          onChange={(next) => {
                            setAutoCollapse(next);
                            setStoredAutoCollapse(next);
                          }}
                        />
                      }
                    />
                  </SettingsSection>
                );
              case 'swarm':
                return (
                  <LazyBoundary label={t.loadingSettings}>
                    <SettingsForm
                      api={settingsApi}
                      page="swarm"
                      swarmTiersRow={
                        canManageSwarmTiers ? (
                          <SettingsRow
                            itemID="block-swarm-tiers"
                            title={s.swarmTiers}
                            control={
                              <button
                                type="button"
                                className="secondary-button settings-inline-button"
                                onClick={openSwarmTiers}
                              >
                                {t.manage}
                              </button>
                            }
                          />
                        ) : undefined
                      }
                    />
                  </LazyBoundary>
                );
              case 'steward':
                return (
                  <>
                    <LazyBoundary label={t.loadingSettings}>
                      <SettingsForm
                        api={settingsApi}
                        page="steward"
                      />
                    </LazyBoundary>
                    {isAttentionSupported && (
                      <AttentionSettingsRow unresolvedCount={attentionCount} onOpen={openAttention} />
                    )}
                  </>
                );
              case 'skills':
                return (
                  <LazyBoundary label={t.loadingSkills}>
                    <SkillsSettings projectID={selectedProjectID} />
                  </LazyBoundary>
                );
              case 'appearance':
                return (
                  <>
                    <SettingsSection title={s.sectionTheme}>
                      <SettingsStackedRow itemID="row-theme" title={s.theme}>
                        <div className="theme-switch" role="radiogroup" aria-label={s.theme}>
                          {([
                            ['system', c.system, <ComputerDesktopIcon className="h-4 w-4" />],
                            ['light', t.themeLight, <SunIcon className="h-4 w-4" />],
                            ['dark', t.themeDark, <MoonIcon className="h-4 w-4" />]
                          ] as const).map(([value, label, icon]) => (
                            <button
                              key={value}
                              type="button"
                              role="radio"
                              aria-checked={theme === value}
                              onClick={() => setTheme(value)}
                              className={`theme-switch__item ${theme === value ? 'theme-switch__item--active' : ''}`}
                            >
                              {icon}
                              <span>{label}</span>
                            </button>
                          ))}
                        </div>
                      </SettingsStackedRow>
                    </SettingsSection>
                    {settingsApi.snapshot?.writableKeys.includes('appearance.language') && (
                      <LazyBoundary label={t.loadingSettings}>
                        <SettingsForm api={settingsApi} page="appearance" />
                      </LazyBoundary>
                    )}
                  </>
                );
              case 'about':
                return (
                  <LazyBoundary label={t.loadingSettings}>
                    <AboutSection />
                  </LazyBoundary>
                );
              case 'device':
                return (
                  <>
                    {settingsApi.snapshot?.writableKeys.includes('notifications.webhook_url') && (
                      <LazyBoundary label={t.loadingNotificationSettings}>
                        <SettingsForm api={settingsApi} page="device" />
                      </LazyBoundary>
                    )}
                    <SettingsSection title={t.sectionConnection}>
                      <SettingsRow
                        itemID="web-connection-refresh"
                        title={s.webConnectionRefresh}
                        error={refreshError}
                        control={
                          <button
                            type="button"
                            className="secondary-button settings-inline-button"
                            onClick={() => void handleRefresh()}
                            disabled={refreshing}
                          >
                            <ArrowPathIcon className={`h-4 w-4 ${refreshing ? 'animate-spin' : ''}`} />
                            <span>{refreshing ? t.refreshing : t.refresh}</span>
                          </button>
                        }
                      />
                      <SettingsRow
                        itemID="web-connection-entry"
                        title={s.webConnectionEntry}
                        desc={`${secureEntry ? 'HTTPS' : t.lanHttp} · ${window.location.origin || t.local}`}
                      >
                        <p className="settings-row-note">
                          {secureEntry ? t.httpsEntryNote : t.httpEntryNote}
                        </p>
                      </SettingsRow>
                      {connectionState === 'connected' && canGenerateHomePairing && (
                        <SettingsRow
                          itemID="web-home-pairing"
                          title={s.webHomePairing}
                          error={homePairingError}
                          control={
                            <button
                              type="button"
                              className="secondary-button settings-inline-button"
                              onClick={() => void handleGenerateHomePairingCode()}
                              disabled={homePairingBusy}
                            >
                              {homePairingBusy ? t.generating : t.generate}
                            </button>
                          }
                        >
                          {homePairingCode && (
                            <div className="settings-pairing-code" role="status" aria-live="polite">
                              <p className="settings-note">{t.homePairingExpires((() => {
                                const date = new Date(homePairingCode.expiresAt);
                                return Number.isNaN(date.getTime())
                                  ? homePairingCode.expiresAt
                                  : date.toLocaleTimeString(lang === 'zh-Hans' ? 'zh-CN' : 'en-US', { hour: '2-digit', minute: '2-digit' });
                              })())}</p>
                              <code className="settings-pairing-code__value">{homePairingCode.token}</code>
                              <button type="button" className="secondary-button" onClick={() => void handleCopyHomePairingCode()}>
                                {homePairingCopied ? c.copied : t.copyPairingCode}
                              </button>
                            </div>
                          )}
                        </SettingsRow>
                      )}
                      {connectionState === 'connected' && !canGenerateHomePairing && (
                        <SettingsRow
                          itemID="web-home-pairing"
                          title={s.webHomePairing}
                          desc={t.homePairingUnsupported}
                        />
                      )}
                    </SettingsSection>
                    <SettingsSection title={s.sectionThisDevice}>
                      {renamingDevice ? (
                        <SettingsStackedRow
                          itemID="web-device-name"
                          title={s.webDeviceName}
                          error={deviceRenameError}
                        >
                          <form
                            className="settings-device-form"
                            onSubmit={(event) => {
                              event.preventDefault();
                              void handleRenameDevice();
                            }}
                          >
                            <input
                              className="settings-input"
                              type="text"
                              value={deviceNameDraft}
                              onChange={(event) => setDeviceNameDraft(event.target.value)}
                              maxLength={64}
                              autoFocus
                              disabled={deviceRenameBusy}
                              aria-label={s.webDeviceName}
                            />
                            <div className="settings-device-form__actions">
                              <button
                                type="submit"
                                className="primary-button"
                                disabled={deviceRenameBusy || !deviceNameDraft.trim()}
                              >
                                {deviceRenameBusy ? t.saving : c.save}
                              </button>
                              <button
                                type="button"
                                className="secondary-button"
                                onClick={cancelRenameDevice}
                                disabled={deviceRenameBusy}
                              >
                                {c.cancel}
                              </button>
                            </div>
                          </form>
                        </SettingsStackedRow>
                      ) : (
                        <SettingsRow
                          itemID="web-device-name"
                          title={s.webDeviceName}
                          desc={t.currentDeviceName(deviceIdentity?.label || t.thisDeviceDefaultName)}
                          error={deviceRenameError}
                          control={
                            <button
                              type="button"
                              className="settings-device-edit"
                              onClick={startRenameDevice}
                              disabled={!canRenameDevice}
                              title={canRenameDevice ? t.renameDeviceHint : t.renameDeviceDisabledHint}
                            >
                              {t.edit}
                            </button>
                          }
                        />
                      )}
                      {connectionState === 'connected' && !canRenameDevice && (
                        <SettingsRow desc={t.renameDeviceUnsupported} />
                      )}
                      {connectionState !== 'connected' && (
                        <SettingsRow desc={t.renameDeviceOffline} />
                      )}
                      <SettingsRow
                        itemID="web-device-remember"
                        title={s.webDeviceRemember}
                        desc={rememberDevice ? t.rememberDeviceOnDesc : t.rememberDeviceOffDesc}
                        control={
                          <SettingsSwitch
                            checked={rememberDevice}
                            label={s.webDeviceRemember}
                            onChange={setRememberDevice}
                          />
                        }
                      />
                      <SettingsRow
                        itemID="web-device-forget"
                        title={s.webDeviceForget}
                        control={
                          <button
                            type="button"
                            className="settings-action settings-action--danger settings-inline-button"
                            onClick={() => setShowForgetConfirm(true)}
                            disabled={forgetInProgress}
                          >
                            <span>{forgetInProgress ? t.forgetting : t.forget}</span>
                          </button>
                        }
                      />
                      {connectionState === 'auth_failed' && (
                        <SettingsRow
                          title={t.repairTitle}
                          desc={t.repairDesc}
                          control={
                            <button type="button" className="secondary-button settings-inline-button" onClick={clearAuth}>
                              {t.repairTitle}
                            </button>
                          }
                        />
                      )}
                    </SettingsSection>
                    <DeviceAppSection />
                    <DevicesSection />
                  </>
                );
              default:
                return null;
            }
          }}
        />
      )}

      {tiersOpen && (
        <LazyBoundary label={t.loadingTiers}>
          <SwarmTiersSheet isOpen onClose={() => setTiersOpen(false)} />
        </LazyBoundary>
      )}

      <AttentionSheet
        isOpen={attentionOpen}
        onClose={() => setAttentionOpen(false)}
        projectID={selectedProjectID}
        projectName={projectName}
      />

      <ConfirmDialog
        isOpen={showForgetConfirm}
        title={t.forgetConfirmTitle}
        message={connectionState === 'connected'
          ? t.forgetConfirmConnected
          : t.forgetConfirmDisconnected}
        confirmLabel={forgetInProgress ? t.forgetting : s.webDeviceForget}
        confirmVariant="danger"
        isLoading={forgetInProgress}
        onConfirm={() => { void handleForgetDevice(); }}
        onCancel={() => setShowForgetConfirm(false)}
      />
    </>
  );
};
