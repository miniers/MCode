// 安全凭据存储与配对令牌提取服务
// 会话令牌仅写入用户选择的浏览器存储，严禁进入日志、URL 或 Service Worker Cache。

import { clearPushSession, savePushSession } from './pushSession';
import { msg } from '../i18n';
import { logicMessages } from '../i18n/messages/logic';

const SESSION_TOKEN_KEY = 'mcode_remote_session_token';
const DEVICE_ID_KEY = 'mcode_remote_device_id';
const DEVICE_LABEL_KEY = 'mcode_remote_device_label';
const THEME_KEY = 'mcode_remote_theme_preference';
const HAPTICS_KEY = 'mcode_remote_haptics';
const AUTO_COLLAPSE_KEY = 'mcode_remote_auto_collapse_reasoning';
const PLAN_DETAILS_KEY = 'mcode_remote_plan_details';
const ENVIRONMENT_STATE_KEY = 'mcode_remote_environment_state_v1';
const PAIR_TOKEN_PATTERN = /^(?:[0-9a-fA-F]{64}|[0-9]{6})$/;

export interface PairingInputResult {
  token: string | null;
  error: string | null;
}

export interface DeviceIdentity {
  deviceID: string;
  label: string;
}

export interface SessionCredentials {
  token: string;
  deviceIdentity: DeviceIdentity | null;
  rememberDevice: boolean;
}

export interface EnvironmentUIState {
  selectedProjectID: string | null;
  recentProjectIDs: string[];
  pinnedProjectIDs: string[];
}

const pairingError = (error: string): PairingInputResult => ({ token: null, error });

const validPairing = (token: string): PairingInputResult => ({
  token: token.toLowerCase(),
  error: null
});

function parsePairingURL(url: URL): PairingInputResult {
  if (typeof window === 'undefined') {
    return pairingError(msg(logicMessages).cannotVerifyPairingLink);
  }

  if (url.origin !== window.location.origin) {
    return pairingError(msg(logicMessages).pairingLinkWrongOrigin);
  }

  if (url.username || url.password || url.search) {
    return pairingError(msg(logicMessages).pairingLinkTokenInFragmentOnly);
  }

  if (!url.hash.startsWith('#pair=')) {
    return pairingError(msg(logicMessages).pairingLinkMissingFragment);
  }

  const params = new URLSearchParams(url.hash.slice(1));
  const entries = Array.from(params.entries());
  if (entries.length !== 1 || entries[0][0] !== 'pair') {
    return pairingError(msg(logicMessages).pairingLinkOnlyPairSupported);
  }

  const token = entries[0][1]?.trim() ?? '';
  if (!PAIR_TOKEN_PATTERN.test(token)) {
    return pairingError(msg(logicMessages).pairingCodeInvalid);
  }

  return validPairing(token);
}

/**
 * 解析用户输入的原始配对码或完整配对链接，不把链接本身交给 RPC 服务端。
 */
export function parsePairingInput(value: string): PairingInputResult {
  const input = value.trim();
  if (!input) {
    return pairingError(msg(logicMessages).enterPairingCodeOrLink);
  }

  if (PAIR_TOKEN_PATTERN.test(input)) {
    return validPairing(input);
  }

  let url: URL;
  try {
    url = new URL(input);
  } catch {
    return pairingError(msg(logicMessages).enterValidPairingCodeOrLink);
  }

  return parsePairingURL(url);
}

/**
 * 从 URL Hash 中提取一次性配对令牌并立即从地址栏抹除。
 * 普通路由 hash 必须原样保留，只清除配对凭据。
 */
export function extractPairingTokenFromURL(): PairingInputResult {
  if (typeof window === 'undefined') return { token: null, error: null };

  try {
    const rawHash = window.location.hash;
    const rawSearch = window.location.search;
    const hasHashCredential = /^#(?:pair|token|session)=/.test(rawHash);

    let cleanSearch = rawSearch;
    let queryCredentialError: string | null = null;
    if (rawSearch) {
      const searchParams = new URLSearchParams(rawSearch);
      if (searchParams.has('pair') || searchParams.has('token') || searchParams.has('session')) {
        searchParams.delete('pair');
        searchParams.delete('token');
        searchParams.delete('session');
        const remaining = searchParams.toString();
        cleanSearch = remaining ? `?${remaining}` : '';
        queryCredentialError = msg(logicMessages).pairingTokenNotInQuery;
      }
    }

    const pairingResult = hasHashCredential
      ? parsePairingInput(window.location.href)
      : null;

    // 只抹除配对凭据；普通路由 hash（例如 #/t/<id>）必须留在地址栏和历史记录中。
    if (hasHashCredential || cleanSearch !== rawSearch) {
      const cleanHash = hasHashCredential ? '' : rawHash;
      const cleanUrl = window.location.pathname + cleanSearch + cleanHash;
      window.history.replaceState(null, '', cleanUrl);
    }

    if (queryCredentialError) {
      return pairingError(queryCredentialError);
    }

    return pairingResult ?? { token: null, error: null };
  } catch {
    return pairingError(msg(logicMessages).invalidPairingLinkFormat);
  }
}

// 旧调用方保留原名称；新入口名明确表达只清除配对凭据。
export const extractAndClearPairToken = extractPairingTokenFromURL;

export function getEnvironmentID(): string {
  if (typeof window === 'undefined') return 'default';
  return window.location.origin;
}

export function readEnvironmentUIState(environmentID: string): EnvironmentUIState {
  const fallback: EnvironmentUIState = { selectedProjectID: null, recentProjectIDs: [], pinnedProjectIDs: [] };
  if (typeof window === 'undefined') return fallback;
  try {
    const raw = window.localStorage.getItem(ENVIRONMENT_STATE_KEY);
    if (!raw) return fallback;
    const all = JSON.parse(raw) as Record<string, Partial<EnvironmentUIState>>;
    const state = all[environmentID];
    return {
      selectedProjectID: typeof state?.selectedProjectID === 'string' ? state.selectedProjectID : null,
      recentProjectIDs: Array.isArray(state?.recentProjectIDs) && state.recentProjectIDs.every((id) => typeof id === 'string')
        ? state.recentProjectIDs.slice(0, 20) : [],
      pinnedProjectIDs: Array.isArray(state?.pinnedProjectIDs) && state.pinnedProjectIDs.every((id) => typeof id === 'string')
        ? [...new Set(state.pinnedProjectIDs)].slice(0, 50) : []
    };
  } catch {
    return fallback;
  }
}

export function writeEnvironmentUIState(environmentID: string, state: Partial<EnvironmentUIState>): void {
  if (typeof window === 'undefined') return;
  try {
    const raw = window.localStorage.getItem(ENVIRONMENT_STATE_KEY);
    const all = raw ? (JSON.parse(raw) as Record<string, EnvironmentUIState>) : {};
    all[environmentID] = { ...all[environmentID], ...state };
    window.localStorage.setItem(ENVIRONMENT_STATE_KEY, JSON.stringify(all));
  } catch {
    // UI 状态不是连接凭据，存储失败不应阻断页面。
  }
}

export function readSessionCredentials(): { credentials: SessionCredentials | null; notice: string | null } {
  if (typeof window === 'undefined') return { credentials: null, notice: null };
  let readFailed = false;
  const read = (rememberDevice: boolean): SessionCredentials | null => {
    let storage: Storage;
    let token: string | null;
    try {
      storage = rememberDevice ? window.localStorage : window.sessionStorage;
      token = storage.getItem(SESSION_TOKEN_KEY);
    } catch {
      readFailed = true;
      return null;
    }
    if (!token) return null;
    let deviceIdentity: DeviceIdentity | null = null;
    try {
      const deviceID = storage.getItem(DEVICE_ID_KEY);
      const label = storage.getItem(DEVICE_LABEL_KEY);
      if (deviceID && label) deviceIdentity = { deviceID, label };
    } catch {
      readFailed = true;
    }
    return { token, deviceIdentity, rememberDevice };
  };
  // 旧版 sessionStorage 凭据继续按临时设备恢复，不自动改成持久保存。
  const temporary = read(false);
  const remembered = read(true);
  return {
    credentials: temporary ?? remembered,
    notice: readFailed ? msg(logicMessages).storageReadNotice : null
  };
}

function removeCredentials(rememberDevice: boolean): boolean {
  let storage: Storage;
  try {
    storage = rememberDevice ? window.localStorage : window.sessionStorage;
  } catch {
    return false;
  }
  let removed = true;
  for (const key of [SESSION_TOKEN_KEY, DEVICE_ID_KEY, DEVICE_LABEL_KEY]) {
    try {
      storage.removeItem(key);
    } catch {
      removed = false;
    }
  }
  return removed;
}

export function saveSessionCredentials(credentials: SessionCredentials): string | null {
  if (typeof window === 'undefined') return msg(logicMessages).cannotSaveCredentialsOnPage;
  let saved = true;
  try {
    const storage = credentials.rememberDevice ? window.localStorage : window.sessionStorage;
    if (credentials.deviceIdentity) {
      storage.setItem(DEVICE_ID_KEY, credentials.deviceIdentity.deviceID);
      storage.setItem(DEVICE_LABEL_KEY, credentials.deviceIdentity.label);
    } else {
      storage.removeItem(DEVICE_ID_KEY);
      storage.removeItem(DEVICE_LABEL_KEY);
    }
    storage.setItem(SESSION_TOKEN_KEY, credentials.token);
  } catch {
    saved = false;
    removeCredentials(credentials.rememberDevice);
  }
  const otherRemoved = removeCredentials(!credentials.rememberDevice);
  // Service Worker 只能从 IndexedDB 取令牌：仅「记住此设备」且凭据写入成功时才复制，其余情况一律清除。
  if (saved && credentials.rememberDevice) {
    void savePushSession({
      origin: window.location.origin,
      token: credentials.token,
      deviceID: credentials.deviceIdentity?.deviceID ?? '',
      updatedAt: Date.now()
    });
  } else {
    void clearPushSession();
  }
  const notices: string[] = [];
  if (!saved) notices.push(msg(logicMessages).storageSaveNotice);
  if (!otherRemoved) notices.push(msg(logicMessages).storageCleanupOtherNotice);
  return notices.length ? notices.join(' ') : null;
}

export function clearSessionCredentials(): string | null {
  if (typeof window === 'undefined') return null;
  void clearPushSession();
  const temporaryRemoved = removeCredentials(false);
  const rememberedRemoved = removeCredentials(true);
  return temporaryRemoved && rememberedRemoved
    ? null
    : msg(logicMessages).storageClearFailedNotice;
}

/**
 * 主题设置存取 (普通用户界面偏好)
 */
export function getStoredTheme(): 'system' | 'light' | 'dark' {
  if (typeof window === 'undefined') return 'system';
  try {
    const val = window.localStorage.getItem(THEME_KEY);
    if (val === 'light' || val === 'dark' || val === 'system') return val;
  } catch {
    // 忽略
  }
  return 'system';
}

export function setStoredTheme(theme: 'system' | 'light' | 'dark'): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(THEME_KEY, theme);
  } catch {
    // 忽略
  }
}

/**
 * 触感反馈开关（W-18）：默认开启，只对支持 Vibration API 的 Android 生效。
 */
export function getStoredHapticsEnabled(): boolean {
  if (typeof window === 'undefined') return true;
  try {
    const val = window.localStorage.getItem(HAPTICS_KEY);
    if (val === 'true') return true;
    if (val === 'false') return false;
  } catch {
    // 忽略
  }
  return true;
}

export function setStoredHapticsEnabled(enabled: boolean): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(HAPTICS_KEY, enabled ? 'true' : 'false');
  } catch {
    // 忽略
  }
}

/**
 * 「自动折叠思考过程」偏好：默认开启（已结束回合默认收起思考过程）。
 * 写入后用 window 自定义事件通知订阅方，时间线无需重载页面即可刷新。
 */
export const AUTO_COLLAPSE_CHANGED_EVENT = 'mcode:auto-collapse-changed';

export function getStoredAutoCollapse(): boolean {
  if (typeof window === 'undefined') return true;
  try {
    const val = window.localStorage.getItem(AUTO_COLLAPSE_KEY);
    if (val === 'true') return true;
    if (val === 'false') return false;
  } catch {
    // 忽略
  }
  return true;
}

export function setStoredAutoCollapse(enabled: boolean): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(AUTO_COLLAPSE_KEY, enabled ? 'true' : 'false');
  } catch {
    // 忽略
  }
  window.dispatchEvent(new CustomEvent<boolean>(AUTO_COLLAPSE_CHANGED_EVENT, { detail: enabled }));
}

/** 计划上次选的读法：true 为细节（全文），默认概要。写入后通知同页其他计划卡。 */
export const PLAN_DETAILS_CHANGED_EVENT = 'mcode:plan-details-changed';

export function getStoredPlanDetails(): boolean {
  if (typeof window === 'undefined') return false;
  try {
    return window.localStorage.getItem(PLAN_DETAILS_KEY) === 'true';
  } catch {
    return false;
  }
}

export function setStoredPlanDetails(shown: boolean): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(PLAN_DETAILS_KEY, shown ? 'true' : 'false');
  } catch {
    // 忽略
  }
  window.dispatchEvent(new CustomEvent<boolean>(PLAN_DETAILS_CHANGED_EVENT, { detail: shown }));
}
