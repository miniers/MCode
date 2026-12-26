import { SheetFrame } from './sheet/SheetFrame';
// 移动端输入框额度详情底部弹层组件（点击额度条中某个 provider 组打开）

import React, { useEffect, useState } from 'react';
import { msg } from '../i18n';
import { useSafeMessages } from './useSafeMessages';
import { commonMessages } from '../i18n/messages/common';
import { componentsMessages } from '../i18n/messages/components';
import type { RemoteProvider } from '../types/generated';
import type { RemoteQuotaBudget, RemoteQuotaStatus, RemoteQuotaWindow } from '../types/quota';
import { providerDisplayName } from '../utils/modelLabel';
import { ProviderIcon } from './ProviderIcon';
import { ArrowPathIcon, ChevronRightIcon, XMarkIcon } from './Icons';

export interface AgyAccountChoice {
  accountID: string;
  account: string;
  disabled: boolean;
  anyWindowFull?: boolean;
}

export interface ComposerQuotaSheetProps {
  isOpen: boolean;
  onClose: () => void;
  /** 当前查看的 provider；为空时弹层关闭 */
  provider: string | null;
  /** 可选 provider 列表，用于在无 providerName 时映射显示名称 */
  providers?: RemoteProvider[];
  /** 当前查看的角色：主代理或子代理 */
  role?: 'lead' | 'bees' | null;
  /** 该 provider 的全部 budget（含 loading / attention 等不可渲染状态） */
  budgets: RemoteQuotaBudget[];
  /** 额度条当前选中的账号，命中时标记为「在用」 */
  activeAccount?: string | null;
  /** 是否处于已有会话（草稿页无 threadID 时为 false，保持只读） */
  hasThread?: boolean;
  /** 当前线程显式选中的 agy 账号 ID（lead 取 account，bees 取 swarmBeesAccount；空表示自动） */
  selectedAccountID?: string;
  /** 主会话是否运行中（lead 锁定判定用） */
  isRunning?: boolean;
  /** 主会话是否已有消息（lead 锁定判定用） */
  hasMessages?: boolean;
  /** 选中某个账号（空串表示自动） */
  onSelectAccount?: (accountID: string) => void;
  /** 刷新请求进行中 */
  refreshing?: boolean;
  onRefresh: () => void;
}

/** 已用百分比对应的配色，额度条与弹层共用。 */
export function usageColor(usedPercent: number): string {
  if (usedPercent < 50) return 'var(--quota-low)';
  if (usedPercent < 80) return 'var(--quota-mid)';
  if (usedPercent < 95) return 'var(--quota-high)';
  return 'var(--quota-critical)';
}

/** 百分比文字配色：用量不高时用弱化文字色，其余跟进度条同色。 */
export function usagePercentColor(usedPercent: number): string {
  if (usedPercent < 50) return 'var(--foreground-muted)';
  return usageColor(usedPercent);
}

function clampPercent(value: number): number {
  if (!Number.isFinite(value)) return 0;
  return Math.max(0, Math.min(100, value));
}

/**
 * 百分比文案：整数不带小数，非整数保留一位（usedPercent 现在可能是小数）。
 * 桌面端托盘按整数四舍五入，这里多留一位小数，避免 0.5% 的变化被抹平。
 */
export function formatQuotaPercent(value: number): string {
  const clamped = clampPercent(value);
  const fixed = clamped.toFixed(1);
  return fixed.endsWith('.0') ? fixed.slice(0, -2) : fixed;
}

/** 按周期从短到长排序用；认不出周期的排最后。 */
export function quotaWindowOrder(quotaWindow: RemoteQuotaWindow): number {
  return quotaWindow.view.periodMinutes || Number.MAX_SAFE_INTEGER;
}

function isFull(quotaWindow: RemoteQuotaWindow): boolean {
  return !quotaWindow.view.valueText && quotaWindow.usedPercent >= 100;
}

/** 账号组里第一个非空套餐名（照桌面 quotaGroupPlan）。 */
export function quotaGroupPlan(budgets: RemoteQuotaBudget[]): string {
  for (const budget of budgets) {
    for (const quotaWindow of budget.windows) {
      const plan = (quotaWindow.plan ?? '').trim();
      if (plan) return plan;
    }
  }
  return '';
}

interface AgyAccountEntry {
  accountID: string;
  account: string;
  allWindowsDisabled: boolean;
  fiveHourFull: boolean;
  anyWindowFull: boolean;
}

function collectAgyAccounts(budgets: RemoteQuotaBudget[]): AgyAccountEntry[] {
  const order: string[] = [];
  const grouped = new Map<string, RemoteQuotaBudget[]>();
  for (const budget of budgets) {
    if (budget.provider !== 'agy') continue;
    const accountID = (budget.accountID ?? '').trim();
    if (!accountID) continue;
    const existing = grouped.get(accountID);
    if (existing) {
      existing.push(budget);
      continue;
    }
    grouped.set(accountID, [budget]);
    order.push(accountID);
  }
  return order.map((accountID) => {
    const accountBudgets = grouped.get(accountID) ?? [];
    const windows = accountBudgets.flatMap((budget) => budget.windows);
    let account = '';
    for (const budget of accountBudgets) {
      const name = (budget.account ?? '').trim();
      if (name) {
        account = name;
        break;
      }
    }
    if (!account) {
      for (const quotaWindow of windows) {
        const name = (quotaWindow.account ?? '').trim();
        if (name) {
          account = name;
          break;
        }
      }
    }
    const allWindowsDisabled = !windows.some((quotaWindow) => quotaWindow.disabled !== true);
    const fiveHourFull = windows.some((quotaWindow) => quotaWindow.view.periodMinutes === 300 && isFull(quotaWindow));
    const anyWindowFull = windows.some(isFull);
    return {
      accountID,
      account: account || accountID,
      allWindowsDisabled,
      fiveHourFull,
      anyWindowFull
    };
  });
}

/** 提取 agy 可选账号列表（按 accountID 去重保序）：窗口全停用或任一 5h 窗口已满则禁用。 */
export function agyAccountChoices(budgets: RemoteQuotaBudget[]): AgyAccountChoice[] {
  return collectAgyAccounts(budgets).map((entry) => ({
    accountID: entry.accountID,
    account: entry.account,
    disabled: entry.allWindowsDisabled || entry.fiveHourFull,
    anyWindowFull: entry.anyWindowFull
  }));
}

/** 仅在已有会话且存在至少 2 个窗口未全部停用的不同 agy 账号时允许切换账号。 */
export function agyAccountSelectable(budgets: RemoteQuotaBudget[], hasThread: boolean): boolean {
  if (!hasThread) return false;
  return collectAgyAccounts(budgets).filter((entry) => !entry.allWindowsDisabled).length >= 2;
}

/**
 * 判断主代理 agy 账号选择器是否锁定：
 * 运行中锁定；无消息解锁；有消息时默认锁定，
 * 例外是线程显式指定的账号不在 choices 里、已禁用（全停用/5h 满额）或任一窗口满额时解锁允许换号。
 */
export function agyLeadAccountLocked(opts: {
  isRunning: boolean;
  hasMessages: boolean;
  currentAccountID: string;
  choices: readonly Pick<AgyAccountChoice, 'accountID' | 'disabled' | 'anyWindowFull'>[];
}): boolean {
  if (opts.isRunning) return true;
  if (!opts.hasMessages) return false;
  const currentID = opts.currentAccountID.trim();
  if (!currentID) return true;
  const matched = opts.choices.find((choice) => choice.accountID === currentID);
  if (!matched || matched.disabled || matched.anyWindowFull) return false;
  return true;
}

interface SheetNoReadingItem {
  account: string;
  label: string;
  value: string;
}

interface SheetAccountModel {
  key: string;
  accountID: string;
  displayName: string;
  plan: string;
  isActive: boolean;
  allDisabled: boolean;
  windows: RemoteQuotaWindow[];
  status: RemoteQuotaStatus;
}

interface SheetColumn {
  shortLabel: string;
  order: number;
}

interface AllocatedColumnCell {
  win: RemoteQuotaWindow | null;
  inlineTag: boolean;
}

function stripProviderPrefix(name: string, provider: string, providerName: string): string {
  const trimmed = name.trim();
  const idx = trimmed.indexOf(' · ');
  if (idx > 0) {
    const prefix = trimmed.slice(0, idx).trim().toLowerCase();
    if (
      prefix &&
      (prefix === provider.toLowerCase() || prefix === providerName.toLowerCase())
    ) {
      const rest = trimmed.slice(idx + 3).trim();
      if (rest) return rest;
    }
  }
  return trimmed;
}

/** 提取表头列（最多 2 列，按出现频次降序、周期短优先排序，最终按周期从短到长排列）。 */
function deriveQuotaColumns(accounts: readonly SheetAccountModel[]): SheetColumn[] {
  const byLabel = new Map<string, SheetColumn & { count: number }>();
  for (const acc of accounts) {
    const seen = new Set<string>();
    for (const win of acc.windows) {
      const { shortLabel, valueText } = win.view;
      if (valueText || !shortLabel) continue;
      const stat = byLabel.get(shortLabel) ?? { shortLabel, order: quotaWindowOrder(win), count: 0 };
      stat.order = Math.min(stat.order, quotaWindowOrder(win));
      if (!seen.has(shortLabel)) stat.count += 1;
      seen.add(shortLabel);
      byLabel.set(shortLabel, stat);
    }
  }
  return Array.from(byLabel.values())
    .sort((a, b) => b.count - a.count || a.order - b.order)
    .slice(0, 2)
    .sort((a, b) => a.order - b.order);
}

function allocateQuotaColumns(
  windows: readonly RemoteQuotaWindow[],
  cols: readonly SheetColumn[]
): { cells: AllocatedColumnCell[]; extra: RemoteQuotaWindow[] } {
  const cells: AllocatedColumnCell[] = cols.map((col) => ({
    win: windows.find((win) => !win.view.valueText && win.view.shortLabel === col.shortLabel) ?? null,
    inlineTag: false
  }));
  const used = new Set(cells.map((cell) => cell.win));
  const extra: RemoteQuotaWindow[] = [];
  for (const win of windows) {
    if (used.has(win)) continue;
    const empty = win.view.valueText ? undefined : cells.find((cell) => cell.win === null);
    if (empty) {
      empty.win = win;
      empty.inlineTag = true;
    } else {
      extra.push(win);
    }
  }
  return { cells, extra };
}

type QuotaStatusTone = RemoteQuotaStatus['tone'];

function statusToneClass(tone: QuotaStatusTone): string {
  if (tone === 'danger') return 'text-[var(--mc-danger)] font-medium';
  if (tone === 'warn') return 'text-[var(--mc-warning)] font-medium';
  return 'text-[var(--mc-text-tertiary)]';
}

function detailRightToneClass(tone: QuotaStatusTone): string {
  if (tone === 'danger') return 'text-[var(--mc-danger)] font-medium';
  if (tone === 'warn') return 'text-[var(--mc-warning)] font-medium';
  return 'text-[var(--mc-text-secondary)]';
}

function renderQuotaBar(quotaWindow: RemoteQuotaWindow, t = msg(componentsMessages)) {
  const elapsed = quotaWindow.view.elapsedPercent;
  return (
    <span
      aria-hidden="true"
      className="relative h-1 flex-1 min-w-[20px] overflow-hidden rounded-full bg-[var(--mc-overlay-selected)]"
    >
      <span
        className="absolute left-0 top-0 bottom-0 rounded-full transition-[width,background-color] duration-mc-base motion-reduce:transition-none"
        style={{ width: `${clampPercent(quotaWindow.usedPercent)}%`, backgroundColor: usageColor(quotaWindow.usedPercent) }}
      />
      {elapsed !== undefined && (
        <span
          data-testid="quota-pace-marker"
          title={t.timeElapsedTitle(Math.round(elapsed))}
          className="absolute top-0 bottom-0 w-[1.5px] -translate-x-1/2 bg-[var(--mc-text-primary)] opacity-75"
          style={{
            left: `calc(min(max(${elapsed}%, 0.75px), 100% - 0.75px))`
          }}
        />
      )}
    </span>
  );
}

function renderInlineDetailBox(expanded: boolean, status: RemoteQuotaStatus) {
  const { detailLeft: left, detailRight: right, detail: full, detailTone: tone } = status;
  const hasPair = left !== '' && right !== '';
  const bodyText = full || left || right;
  if (!bodyText) return null;
  return (
    <div
      aria-hidden={!expanded}
      className={`grid transition-[grid-template-rows,opacity] duration-mc-snap ease-out motion-reduce:transition-none ${
        expanded ? 'grid-rows-[1fr] opacity-100' : 'grid-rows-[0fr] opacity-0 pointer-events-none'
      }`}
    >
      <div className="overflow-hidden">
        <div className="mx-1 mb-1 mt-0.5 flex flex-wrap items-center justify-between gap-x-3 gap-y-0.5 rounded-mc-md border border-[var(--mc-hairline)] bg-[var(--mc-surface-raised)] px-2.5 py-1.5 text-mc-caption tabular-nums">
          {hasPair ? (
            <>
              <span className="min-w-0 text-[var(--mc-text-secondary)]">{left}</span>
              <span className={`shrink-0 ${detailRightToneClass(tone)}`}>{right}</span>
            </>
          ) : (
            <span className={detailRightToneClass(tone)}>{bodyText}</span>
          )}
        </div>
      </div>
    </div>
  );
}

export interface ComposerQuotaSheetContentProps extends Omit<ComposerQuotaSheetProps, 'isOpen'> {
  expandedRowKey: string | null;
  onToggleRow: (rowKey: string) => void;
  noReadingsOpen: boolean;
  onToggleNoReadings: () => void;
}

export const ComposerQuotaSheetContent: React.FC<ComposerQuotaSheetContentProps> = ({
  onClose,
  provider,
  providers,
  role = null,
  budgets,
  activeAccount = null,
  hasThread = false,
  selectedAccountID = '',
  isRunning = false,
  hasMessages = false,
  onSelectAccount,
  refreshing = false,
  onRefresh,
  expandedRowKey,
  onToggleRow,
  noReadingsOpen,
  onToggleNoReadings
}) => {
  const t = useSafeMessages(componentsMessages);
  const tc = useSafeMessages(commonMessages);
  if (!provider) return null;

  const providerBudgets = budgets.filter(
    (budget) => budget.provider === provider && (!role || budget.role === role)
  );
  const providerName = providerBudgets[0]?.providerName || providerDisplayName(providers, provider);
  const credits = providerBudgets.find((budget) => budget.amount !== null) ?? null;
  const anyWindows = providerBudgets.some((budget) => budget.windows.length > 0);
  const loading = providerBudgets.some((budget) => budget.state === 'loading');
  const unavailable = providerBudgets.some((budget) => budget.state === 'attention' || budget.state === 'unknown');

  const canSelectAccount = provider === 'agy' && agyAccountSelectable(providerBudgets, hasThread);
  const choices = canSelectAccount ? agyAccountChoices(providerBudgets) : [];
  const choiceMap = new Map(choices.map((choice) => [choice.accountID, choice]));
  const currentAccountID = selectedAccountID.trim();
  const locked = canSelectAccount
    ? role === 'bees'
      ? false
      : agyLeadAccountLocked({ isRunning, hasMessages, currentAccountID, choices })
    : false;

  const handleSelectAccount = (accountID: string) => {
    if (locked) return;
    onClose();
    onSelectAccount?.(accountID);
  };

  // 按账号分组（有 accountID 时以它为键避免同名合并），保持接口返回顺序
  const groupOrder: string[] = [];
  const accountGroupMap = new Map<string, RemoteQuotaBudget[]>();
  for (const budget of providerBudgets) {
    const groupKey = (budget.accountID ?? '').trim() || (budget.account ?? '').trim();
    const existing = accountGroupMap.get(groupKey);
    if (existing) {
      existing.push(budget);
      continue;
    }
    accountGroupMap.set(groupKey, [budget]);
    groupOrder.push(groupKey);
  }

  const groupNoReadings: SheetNoReadingItem[] = [];
  const accounts: SheetAccountModel[] = [];

  for (let idx = 0; idx < groupOrder.length; idx += 1) {
    const groupKey = groupOrder[idx];
    const groupBudgets = accountGroupMap.get(groupKey) ?? [];
    const rawWindows = groupBudgets.flatMap((b) => b.windows);
    const groupAccountID = (groupBudgets.find((b) => (b.accountID ?? '').trim())?.accountID ?? '').trim();
    const rawAccountName =
      (groupBudgets.find((b) => (b.account ?? '').trim())?.account ?? '').trim() ||
      (rawWindows.find((w) => (w.account ?? '').trim())?.account ?? '').trim() ||
      groupAccountID;
    const displayName = stripProviderPrefix(rawAccountName, provider, providerName) || (groupOrder.length > 1 ? t.defaultAccount : '');
    const isActive =
      groupBudgets.some((b) => b.active === true) ||
      (Boolean(activeAccount) && (rawAccountName === activeAccount || displayName === activeAccount));
    const plan = quotaGroupPlan(groupBudgets);
    const allDisabled = rawWindows.length === 0 || !rawWindows.some((w) => w.disabled !== true);

    const listed = rawWindows.filter((w) => !w.view.auxiliary);
    for (const w of listed) {
      if (!w.view.noReading) continue;
      groupNoReadings.push({
        account: displayName,
        label: (w.label ?? '').trim() || w.title.trim(),
        value: (w.display ?? '').trim() || 'Unknown'
      });
    }
    const windows = listed
      .filter((w) => !w.view.noReading)
      .sort((a, b) => quotaWindowOrder(a) - quotaWindowOrder(b));
    accounts.push({
      key: groupKey || `__acc_${idx}`,
      accountID: groupAccountID,
      displayName,
      plan,
      isActive,
      allDisabled,
      windows,
      status: (groupBudgets.find((b) => b.status.compact) ?? groupBudgets[0]).status
    });
  }

  const pickManualAccountID = (): string => {
    const activeChoice = choices.find((choice) => {
      if (choice.disabled) return false;
      return accounts.some((acc) => acc.accountID === choice.accountID && acc.isActive);
    });
    if (activeChoice) return activeChoice.accountID;
    return choices.find((choice) => !choice.disabled)?.accountID ?? '';
  };

  const multiAccount = accounts.length > 1;
  const tableMode = canSelectAccount || multiAccount;
  const singleAccount = !tableMode && accounts.length === 1 ? accounts[0] : null;
  const headerPlan = singleAccount ? singleAccount.plan || quotaGroupPlan(providerBudgets) : '';

  const cols = tableMode ? deriveQuotaColumns(accounts) : [];
  const hasAnyStatus = tableMode && accounts.some((acc) => acc.status.compact !== '');
  const hasWarnOrDanger = tableMode && accounts.some((acc) => acc.status.tone !== 'normal');
  const statusColHead = hasWarnOrDanger ? t.statusHeader : t.resetHeader;
  const showStatusCol = hasAnyStatus || cols.length > 0;

  const tableGridClass =
    cols.length >= 2
      ? showStatusCol
        ? 'grid-cols-[minmax(0,1fr)_68px_68px_58px] gap-1.5 sm:grid-cols-[minmax(120px,1fr)_92px_92px_72px] sm:gap-2.5'
        : 'grid-cols-[minmax(0,1fr)_76px_76px] gap-1.5 sm:grid-cols-[minmax(120px,1fr)_92px_92px] sm:gap-2.5'
      : cols.length === 1
        ? showStatusCol
          ? 'grid-cols-[minmax(0,1fr)_92px_62px] gap-1.5 sm:grid-cols-[minmax(120px,1fr)_116px_72px] sm:gap-2.5'
          : 'grid-cols-[minmax(0,1fr)_104px] gap-1.5 sm:grid-cols-[minmax(120px,1fr)_128px] sm:gap-2.5'
        : 'grid-cols-[minmax(0,1fr)_auto] gap-2';

  const singleRowHasStatus = singleAccount ? singleAccount.windows.some((w) => w.view.compact !== '') : false;
  const singleRowGridClass = singleRowHasStatus
    ? 'grid-cols-[44px_minmax(0,1fr)_38px_64px] gap-2 sm:grid-cols-[48px_minmax(0,1fr)_42px_72px] sm:gap-2.5'
    : 'grid-cols-[44px_minmax(0,1fr)_38px] gap-2 sm:grid-cols-[48px_minmax(0,1fr)_42px] sm:gap-2.5';

  const manualPickAvailable = Boolean(pickManualAccountID());

  return (
    <>
      <div className="sheet-handle shrink-0" aria-hidden="true" />

      {/* 顶栏：图标 + 供应商名 + 单账号套餐 + [分段路由] + 图标刷新 + 关闭 */}
      <div className="mb-3 flex w-full min-w-0 shrink-0 items-center gap-2">
        <div className="flex min-w-0 flex-1 items-center gap-2">
          <ProviderIcon provider={provider} colored className="h-4 w-4 shrink-0" title={providerName} />
          <h2 className="min-w-0 truncate text-mc-title font-semibold text-[var(--mc-text-primary)]">
            {providerName}
          </h2>
          {headerPlan && (
            <span className="shrink-0 whitespace-nowrap text-mc-footnote text-[var(--mc-text-tertiary)]">
              · {headerPlan}
            </span>
          )}
        </div>
        <div className="flex shrink-0 items-center gap-1.5">
          {canSelectAccount && (
            <div
              role="group"
              aria-label={t.accountRoutingModeAria}
              className={`inline-flex h-mc-control-sm shrink-0 items-center gap-[1px] rounded-mc-pill bg-[var(--mc-overlay-hover)] p-[2px]${
                locked ? ' opacity-55' : ''
              }`}
            >
              <button
                type="button"
                disabled={locked}
                aria-pressed={currentAccountID === ''}
                onClick={() => {
                  if (locked || currentAccountID === '') return;
                  handleSelectAccount('');
                }}
                className={`inline-flex h-mc-control-xs items-center justify-center whitespace-nowrap rounded-mc-pill px-2 text-mc-caption font-medium transition-[background-color,color,box-shadow] duration-mc-snap motion-reduce:transition-none ${
                  currentAccountID === ''
                    ? 'bg-[var(--mc-surface-raised)] text-[var(--mc-text-primary)] ring-1 ring-[var(--mc-hairline)]'
                    : 'text-[var(--mc-text-tertiary)] enabled:hover:text-[var(--mc-text-secondary)]'
                }`}
              >
                {t.autoRouteAccount}
              </button>
              <button
                type="button"
                disabled={locked || (currentAccountID === '' && !manualPickAvailable)}
                aria-pressed={currentAccountID !== ''}
                onClick={() => {
                  if (locked || currentAccountID !== '') return;
                  const targetID = pickManualAccountID();
                  if (targetID) handleSelectAccount(targetID);
                }}
                className={`inline-flex h-mc-control-xs items-center justify-center whitespace-nowrap rounded-mc-pill px-2 text-mc-caption font-medium transition-[background-color,color,box-shadow] duration-mc-snap motion-reduce:transition-none ${
                  currentAccountID !== ''
                    ? 'bg-[var(--mc-surface-raised)] text-[var(--mc-text-primary)] ring-1 ring-[var(--mc-hairline)]'
                    : 'text-[var(--mc-text-tertiary)] enabled:hover:text-[var(--mc-text-secondary)]'
                }`}
              >
                {t.manualAccount}
              </button>
            </div>
          )}
          <button
            type="button"
            onClick={onRefresh}
            disabled={refreshing}
            aria-label={t.refreshQuotaAria}
            title={t.refreshQuotaAria}
            className="inline-flex h-mc-control-sm w-mc-control-sm shrink-0 items-center justify-center rounded-mc-sm text-[var(--mc-text-secondary)] transition-colors duration-mc-fast motion-reduce:transition-none enabled:hover:bg-[var(--mc-overlay-hover)] enabled:hover:text-[var(--mc-text-primary)] disabled:opacity-50"
          >
            <ArrowPathIcon
              className={`h-mc-icon-sm w-mc-icon-sm ${
                refreshing ? 'animate-spin motion-reduce:animate-none text-[var(--mc-accent)]' : ''
              }`}
            />
          </button>
          <button
            type="button"
            onClick={onClose}
            aria-label={tc.close}
            title={tc.close}
            className="icon-button shrink-0"
          >
            <XMarkIcon className="h-4 w-4" />
          </button>
        </div>
      </div>

      <div className="no-scrollbar w-full min-w-0 max-w-full flex-1 min-h-0 overflow-y-auto overflow-x-hidden">
        <div className="space-y-3">
          {/* 预付费余额 */}
          {credits && (
            <div className="flex items-center justify-between gap-2 px-1 text-mc-footnote">
              <span className="shrink-0 text-[var(--mc-text-secondary)]">{t.creditsBalance}</span>
              <span className="min-w-0 truncate tabular-nums font-medium text-[var(--mc-text-primary)]">
                {credits.amount}
              </span>
            </div>
          )}

          {anyWindows ? (
            <>
              {unavailable && (
                <p className="rounded-mc-md bg-[color-mix(in_srgb,var(--mc-warning)_10%,transparent)] px-3 py-1.5 text-mc-footnote text-[var(--mc-warning)]">
                  {t.partialAccountsUnavailable}
                </p>
              )}

              {/* 单账号模式：省略账号行，每个窗口一行 */}
              {singleAccount && (
                <div className="flex flex-col gap-0.5">
                  {singleAccount.windows.map((win, winIdx) => {
                    const rowKey = `single-${winIdx}-${win.view.shortLabel}`;
                    const isExpanded = expandedRowKey === rowKey;
                    return (
                      <div key={rowKey} className="flex flex-col">
                        <button
                          type="button"
                          aria-expanded={isExpanded}
                          title={win.view.detail || undefined}
                          onClick={() => onToggleRow(rowKey)}
                          className={`grid w-full min-h-[32px] items-center rounded-mc-sm px-2 text-left transition-colors duration-mc-fast motion-reduce:transition-none hover:bg-[var(--mc-overlay-hover)] ${singleRowGridClass}`}
                        >
                          <span className="truncate text-mc-footnote text-[var(--mc-text-secondary)]">
                            {win.view.shortLabel}
                          </span>
                          {win.view.valueText ? (
                            <span className="col-span-2 truncate text-right text-mc-footnote font-medium text-[var(--mc-text-primary)]">
                              {win.view.valueText}
                            </span>
                          ) : (
                            <>
                              {renderQuotaBar(win)}
                              <span
                                className="text-right text-mc-footnote font-semibold tabular-nums"
                                style={{ color: usagePercentColor(win.usedPercent) }}
                              >
                                {formatQuotaPercent(win.usedPercent)}%
                              </span>
                            </>
                          )}
                          {singleRowHasStatus && (
                            <span
                              className={`truncate text-right text-mc-caption tabular-nums ${statusToneClass(
                                win.view.tone
                              )}`}
                            >
                              {win.view.compact}
                            </span>
                          )}
                        </button>
                        {renderInlineDetailBox(isExpanded, win.view)}
                      </div>
                    );
                  })}
                </div>
              )}

              {/* 多账号 / 可选账号模式：表头 + 每账号紧凑单行 */}
              {tableMode && (
                <div
                  role={canSelectAccount ? 'radiogroup' : undefined}
                  aria-label={canSelectAccount ? (role === 'bees' ? t.beeAccountsAria : t.accountsAria) : undefined}
                  className="flex flex-col gap-0.5"
                >
                  {cols.length > 0 && (
                    <div className="flex h-5 items-center px-2 text-mc-caption font-medium text-[var(--mc-text-tertiary)] select-none">
                      {canSelectAccount && <span className="w-6 shrink-0" aria-hidden="true" />}
                      <div className={`grid min-w-0 flex-1 items-center ${tableGridClass}`}>
                        <span className="truncate">{t.accountColHead}</span>
                        {cols.map((col) => (
                          <span key={col.shortLabel} className="truncate">
                            {col.shortLabel}
                          </span>
                        ))}
                        {showStatusCol && <span className="text-right">{statusColHead}</span>}
                      </div>
                    </div>
                  )}

                  {accounts.map((acc) => {
                    const isRadio = canSelectAccount && acc.accountID !== '';
                    const isSelected = isRadio && currentAccountID === acc.accountID;
                    const choice = isRadio ? choiceMap.get(acc.accountID) : undefined;
                    const optionDisabled =
                      isRadio && (locked || (choice ? choice.disabled : acc.allDisabled));
                    const rowDimmed = isRadio ? optionDisabled : acc.allDisabled;
                    const isExpanded = expandedRowKey === acc.key;
                    const { cells, extra } = allocateQuotaColumns(acc.windows, cols);

                    const dotColorClass = acc.isActive
                      ? 'bg-[var(--mc-accent)]'
                      : acc.status.tone === 'danger'
                        ? 'bg-[var(--mc-danger)]'
                        : 'bg-[var(--mc-overlay-pressed)]';

                    return (
                      <div key={acc.key} className="flex flex-col">
                        <div
                          className={`flex min-h-[34px] items-center rounded-mc-sm border px-2 transition-colors duration-mc-fast motion-reduce:transition-none ${
                            isSelected
                              ? 'border-[color-mix(in_srgb,var(--mc-accent)_32%,transparent)] bg-[color-mix(in_srgb,var(--mc-accent-subtle)_75%,transparent)]'
                              : 'border-transparent hover:bg-[var(--mc-overlay-hover)]'
                          }${rowDimmed ? ' opacity-55' : ''}`}
                        >
                          {isRadio && (
                            <button
                              type="button"
                              role="radio"
                              aria-checked={isSelected}
                              disabled={optionDisabled}
                              aria-label={t.selectAccountAria(acc.displayName)}
                              onClick={() => handleSelectAccount(acc.accountID)}
                              className="flex h-7 w-6 shrink-0 items-center justify-start bg-transparent disabled:cursor-not-allowed"
                            >
                              <span
                                aria-hidden="true"
                                className={`relative inline-flex h-3.5 w-3.5 items-center justify-center rounded-full border-[1.5px] transition-colors duration-mc-fast motion-reduce:transition-none ${
                                  optionDisabled && !isSelected
                                    ? 'border-[var(--mc-hairline)] bg-[var(--mc-overlay-hover)]'
                                    : isSelected
                                      ? 'border-[var(--mc-accent)] bg-[var(--mc-accent)]'
                                      : 'border-[var(--mc-border-strong)]'
                                }`}
                              >
                                {isSelected && (
                                  <span className="h-1.5 w-1.5 rounded-full bg-[var(--mc-on-accent)]" />
                                )}
                              </span>
                            </button>
                          )}

                          <button
                            type="button"
                            aria-expanded={isExpanded}
                            title={acc.status.detail || undefined}
                            onClick={() => onToggleRow(acc.key)}
                            className={`grid min-w-0 flex-1 items-center py-1 text-left ${tableGridClass}`}
                          >
                            <span className="flex min-w-0 items-center gap-1.5">
                              {!isRadio && (
                                <span
                                  aria-hidden="true"
                                  className={`h-1.5 w-1.5 shrink-0 rounded-full ${dotColorClass}`}
                                />
                              )}
                              <span className="min-w-0 truncate text-mc-footnote text-[var(--mc-text-primary)]">
                                {acc.displayName}
                              </span>
                              {isRadio && currentAccountID === '' && acc.isActive && (
                                <span className="inline-flex h-4 shrink-0 items-center gap-1 whitespace-nowrap rounded-mc-pill bg-[var(--mc-accent-subtle)] px-1.5 text-[10px] font-medium text-[var(--mc-accent)]">
                                  <span aria-hidden="true" className="h-1 w-1 rounded-full bg-current" />
                                  {t.activeAccountBadge}
                                </span>
                              )}
                              {!isRadio && multiAccount && acc.plan && (
                                <span className="shrink-0 whitespace-nowrap text-mc-caption text-[var(--mc-text-tertiary)]">
                                  {acc.plan}
                                </span>
                              )}
                            </span>

                            {cells.map((cell, ci) => {
                              const cellWin = cell.win;
                              if (!cellWin) {
                                return (
                                  <span
                                    key={`empty-${ci}`}
                                    className="text-center text-mc-caption text-[var(--mc-text-tertiary)]"
                                  >
                                    —
                                  </span>
                                );
                              }
                              return (
                                <span key={`win-${ci}-${cellWin.view.shortLabel}`} className="flex min-w-0 items-center gap-1">
                                  {cell.inlineTag && (
                                    <span className="shrink-0 text-mc-caption text-[var(--mc-text-tertiary)]">
                                      {cellWin.view.shortLabel}
                                    </span>
                                  )}
                                  {renderQuotaBar(cellWin)}
                                  <span
                                    className="w-[34px] shrink-0 text-right text-mc-footnote font-semibold tabular-nums"
                                    style={{ color: usagePercentColor(cellWin.usedPercent) }}
                                  >
                                    {formatQuotaPercent(cellWin.usedPercent)}%
                                  </span>
                                </span>
                              );
                            })}

                            {showStatusCol && (
                              <span
                                className={`truncate text-right text-mc-caption tabular-nums ${statusToneClass(
                                  acc.status.tone
                                )}`}
                              >
                                {acc.status.compact}
                              </span>
                            )}
                          </button>
                        </div>

                        {extra.map((ex, exIdx) => (
                          <div
                            key={`${acc.key}-ex-${exIdx}`}
                            className="flex min-h-[24px] items-center gap-2 pl-7 pr-2 text-mc-caption"
                          >
                            {ex.view.shortLabel && (
                              <span className="shrink-0 text-[var(--mc-text-tertiary)]">{ex.view.shortLabel}</span>
                            )}
                            {ex.view.valueText ? (
                              <span className="ml-auto truncate font-medium text-[var(--mc-text-secondary)]">
                                {ex.view.valueText}
                              </span>
                            ) : (
                              <>
                                {renderQuotaBar(ex)}
                                <span
                                  className="w-[34px] shrink-0 text-right font-semibold tabular-nums"
                                  style={{ color: usagePercentColor(ex.usedPercent) }}
                                >
                                  {formatQuotaPercent(ex.usedPercent)}%
                                </span>
                              </>
                            )}
                          </div>
                        ))}

                        {renderInlineDetailBox(isExpanded, acc.status)}
                      </div>
                    );
                  })}
                </div>
              )}

              {/* 无有效读数的次要项（如 Image generation: Unknown） */}
              {groupNoReadings.length > 0 && (
                <div className="flex flex-col gap-1 px-1 pt-0.5">
                  <button
                    type="button"
                    aria-expanded={noReadingsOpen}
                    onClick={onToggleNoReadings}
                    className="inline-flex items-center gap-1 self-start rounded-mc-xs px-1.5 py-0.5 text-mc-caption text-[var(--mc-text-tertiary)] transition-colors duration-mc-fast motion-reduce:transition-none hover:bg-[var(--mc-overlay-hover)] hover:text-[var(--mc-text-secondary)]"
                  >
                    <ChevronRightIcon
                      className={`h-3 w-3 shrink-0 transition-transform duration-mc-snap motion-reduce:transition-none ${
                        noReadingsOpen ? 'rotate-90' : ''
                      }`}
                    />
                    <span>{t.noReadingsCount(groupNoReadings.length)}</span>
                  </button>
                  <div
                    aria-hidden={!noReadingsOpen}
                    className={`grid transition-[grid-template-rows,opacity] duration-mc-snap ease-out motion-reduce:transition-none ${
                      noReadingsOpen
                        ? 'grid-rows-[1fr] opacity-100'
                        : 'grid-rows-[0fr] opacity-0 pointer-events-none'
                    }`}
                  >
                    <div className="overflow-hidden">
                      <div className="flex flex-col gap-0.5 rounded-mc-sm bg-[var(--mc-overlay-hover)] px-2 py-1">
                        {groupNoReadings.map((item, idx) => {
                          const leftText =
                            multiAccount && item.account
                              ? item.label
                                ? `${item.account} · ${item.label}`
                                : item.account
                              : item.label;
                          return (
                            <div
                              key={`${item.account}-${item.label}-${idx}`}
                              className="flex min-h-[20px] items-center justify-between gap-2 text-mc-caption text-[var(--mc-text-tertiary)]"
                            >
                              <span className="min-w-0 truncate">{leftText}</span>
                              <span className="shrink-0">{item.value}</span>
                            </div>
                          );
                        })}
                      </div>
                    </div>
                  </div>
                </div>
              )}
            </>
          ) : loading ? (
            <div className="flex items-center gap-1.5 text-mc-footnote text-[var(--mc-text-secondary)]">
              <span className="h-3 w-3 shrink-0 animate-spin rounded-full border-2 border-[var(--mc-text-secondary)] border-t-transparent motion-reduce:animate-none" />
              <span>{t.loadingQuota}</span>
            </div>
          ) : unavailable ? (
            <p className="text-mc-footnote text-[var(--mc-warning)]">{t.quotaUnavailable}</p>
          ) : (
            <p className="text-mc-footnote text-[var(--mc-text-tertiary)]">{t.noQuotaData}</p>
          )}
        </div>
      </div>
    </>
  );
};

export const ComposerQuotaSheet: React.FC<ComposerQuotaSheetProps> = ({
  isOpen,
  onClose,
  provider,
  providers,
  role = null,
  budgets,
  activeAccount = null,
  hasThread = false,
  selectedAccountID = '',
  isRunning = false,
  hasMessages = false,
  onSelectAccount,
  refreshing = false,
  onRefresh
}) => {
  const t = useSafeMessages(componentsMessages);
  const [expandedRowKey, setExpandedRowKey] = useState<string | null>(null);
  const [noReadingsOpen, setNoReadingsOpen] = useState(false);

  useEffect(() => {
    setExpandedRowKey(null);
    setNoReadingsOpen(false);
  }, [isOpen, provider]);

  if (!isOpen || !provider) return null;

  const providerBudgets = budgets.filter(
    (budget) => budget.provider === provider && (!role || budget.role === role)
  );
  const providerName = providerBudgets[0]?.providerName || providerDisplayName(providers, provider);

  const handleToggleRow = (rowKey: string) => {
    setExpandedRowKey((prev) => (prev === rowKey ? null : rowKey));
  };

  return (
    <SheetFrame
      onRequestClose={onClose}
      size="bare"
      cardClassName="settings-sheet flex flex-col max-h-[calc(var(--app-height,100dvh)*0.92)] outline-none w-full max-w-full min-w-0 overflow-x-hidden"
      ariaLabel={t.providerQuotaAria(providerName)}
    >
      <ComposerQuotaSheetContent
        onClose={onClose}
        provider={provider}
        providers={providers}
        role={role}
        budgets={budgets}
        activeAccount={activeAccount}
        hasThread={hasThread}
        selectedAccountID={selectedAccountID}
        isRunning={isRunning}
        hasMessages={hasMessages}
        onSelectAccount={onSelectAccount}
        refreshing={refreshing}
        onRefresh={onRefresh}
        expandedRowKey={expandedRowKey}
        onToggleRow={handleToggleRow}
        noReadingsOpen={noReadingsOpen}
        onToggleNoReadings={() => setNoReadingsOpen((prev) => !prev)}
      />
    </SheetFrame>
  );
};

export default ComposerQuotaSheet;
