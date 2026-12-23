// 移动端设置表单：按页渲染，每页按小节分组；Web 版只保留远程端需要的设置。
// 对应宿主 internal/remote/settings_ext_methods.go（白名单与类型）与
// internal/app/remote_settings.go（取值校验）。
// 控件类型跟着校验走：布尔用开关、枚举用下拉、时刻用 HH:MM。
// 改一项就立刻 settings.set 只提交这一键；失败时回滚并显示服务端错误。

import React, { useCallback, useEffect, useState } from 'react';
import type { RemoteSettingsApi } from '../context/remoteSettingsApi';
import { useMessages } from '../i18n/LanguageProvider';
import { commonMessages } from '../i18n/messages/common';
import { settingsMessages } from '../i18n/messages/settings';
import type { RemoteSettingsValue, RemoteSettingsValues } from '../types/generated';
import {
  SettingsRow,
  SettingsSection,
  SettingsStackedRow,
  SettingsSwitch
} from './settings/SettingsLayout';

export type SettingsFormPage = 'conversation' | 'swarm' | 'steward' | 'appearance' | 'device';

interface SelectOption {
  value: string;
  label: string;
}

const MAX_BEES_DEFAULT = 8;

const asString = (value: RemoteSettingsValue | undefined, fallback = ''): string =>
  typeof value === 'string' ? value : fallback;

const asBool = (value: RemoteSettingsValue | undefined, fallback = false): boolean =>
  typeof value === 'boolean' ? value : fallback;

const asNumber = (value: RemoteSettingsValue | undefined, fallback = 0): number =>
  typeof value === 'number' && Number.isFinite(value) ? value : fallback;

function WebhookSettings({ save, busy }: { save: RemoteSettingsApi['setValue']; busy: boolean }) {
  const t = useMessages(settingsMessages);
  const c = useMessages(commonMessages);
  const [value, setValue] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [status, setStatus] = useState('');
  const secure = typeof window !== 'undefined' && window.location.protocol === 'https:';
  const commit = async (next: string) => {
    setStatus('');
    const result = await save('notifications.webhook_url', next);
    setError(result);
    if (!result) {
      setValue('');
      setStatus(next ? t.webhookSaved : t.webhookDisabled);
    }
  };
  return (
    <SettingsStackedRow itemID="row-webhook-url" title={t.webhookUrl} error={error}>
      {secure ? (
        <form className="flex flex-wrap items-center gap-2" onSubmit={(event) => { event.preventDefault(); if (value.trim()) void commit(value.trim()); }}>
          <input type="password" autoComplete="new-password" aria-label={t.webhookUrlLabel} className="settings-input min-w-0 flex-1" value={value} onChange={(event) => setValue(event.target.value)} disabled={busy} />
          <button type="submit" disabled={busy || !value.trim()} className="primary-button settings-inline-button">{c.save}</button>
          <button type="button" disabled={busy} className="secondary-button settings-inline-button" onClick={() => void commit('')}>{t.webhookDisable}</button>
          {status && <span role="status" className="basis-full text-mc-footnote text-[var(--foreground-muted)]">{status}</span>}
        </form>
      ) : <p className="text-mc-footnote text-[var(--foreground-muted)]">{t.webhookHttpsHint}</p>}
    </SettingsStackedRow>
  );
}

interface ToggleFieldProps {
  itemID?: string;
  label: string;
  checked: boolean;
  disabled?: boolean;
  error?: string | null;
  onChange: (next: boolean) => void;
}

const ToggleField: React.FC<ToggleFieldProps> = ({
  itemID,
  label,
  checked,
  disabled,
  error,
  onChange
}) => (
  <SettingsRow
    itemID={itemID}
    title={label}
    error={error}
    control={
      <SettingsSwitch
        checked={checked}
        disabled={disabled}
        label={label}
        onChange={onChange}
      />
    }
  />
);

interface ChoiceFieldProps {
  itemID?: string;
  label: string;
  value: string;
  options: SelectOption[];
  disabled?: boolean;
  error?: string | null;
  onChange: (next: string) => void;
}

const ChoiceField: React.FC<ChoiceFieldProps> = ({
  itemID,
  label,
  value,
  options,
  disabled,
  error,
  onChange
}) => {
  const t = useMessages(settingsMessages);
  // 当前值不在选项里时补一项，避免下拉静默显示成第一项。
  const merged = options.some((option) => option.value === value)
    ? options
    : [...options, { value, label: value || t.notSet }];
  return (
    <SettingsRow
      itemID={itemID}
      title={label}
      error={error}
      control={
        <select
          className="settings-select"
          value={value}
          disabled={disabled}
          aria-label={label}
          onChange={(event) => onChange(event.target.value)}
        >
          {merged.map((option) => (
            <option key={option.value || 'empty'} value={option.value}>
              {option.label}
            </option>
          ))}
        </select>
      }
    />
  );
};

interface DraftFieldProps {
  itemID?: string;
  label: string;
  value: string;
  type?: 'text' | 'time' | 'number';
  placeholder?: string;
  min?: number;
  max?: number;
  required?: boolean;
  disabled?: boolean;
  error?: string | null;
  onCommit: (next: string) => void;
}

// 文本/数字/时刻这类需要先编辑再提交的项：失焦或回车才写入，避免每敲一个字都打一次 RPC。
const DraftField: React.FC<DraftFieldProps> = ({
  itemID,
  label,
  value,
  type = 'text',
  placeholder,
  min,
  max,
  required,
  disabled,
  error,
  onCommit
}) => {
  const t = useMessages(settingsMessages);
  const [draft, setDraft] = useState(value);
  const [localError, setLocalError] = useState<string | null>(null);

  useEffect(() => {
    setDraft(value);
  }, [value]);

  const commit = () => {
    const trimmed = draft.trim();
    if (required && !trimmed) {
      setLocalError(t.required);
      return;
    }
    if (type === 'number' && trimmed) {
      if (!/^-?\d+$/.test(trimmed)) {
        setLocalError(t.enterInteger);
        return;
      }
      const number = Number(trimmed);
      if (min !== undefined && number < min) {
        setLocalError(t.minError(min));
        return;
      }
      if (max !== undefined && number > max) {
        setLocalError(t.maxError(max));
        return;
      }
    }
    setLocalError(null);
    if (trimmed !== value) onCommit(trimmed);
  };

  return (
    <SettingsStackedRow itemID={itemID} title={label} error={localError || error}>
      <input
        className="settings-input"
        type={type}
        value={draft}
        placeholder={placeholder}
        min={min}
        max={max}
        disabled={disabled}
        aria-label={label}
        onChange={(event) => setDraft(event.target.value)}
        onBlur={commit}
        onKeyDown={(event) => {
          if (event.key === 'Enter') {
            event.preventDefault();
            event.currentTarget.blur();
          }
        }}
      />
    </SettingsStackedRow>
  );
};

export interface SettingsFormProps {
  api: RemoteSettingsApi;
  page: SettingsFormPage;
  // 「子代理档位」入口由 Header 传入（它持有打开档位弹层的状态）。
  swarmTiersRow?: React.ReactNode;
}

export const SettingsForm: React.FC<SettingsFormProps> = ({
  api,
  page,
  swarmTiersRow
}) => {
  const t = useMessages(settingsMessages);
  const c = useMessages(commonMessages);
  const { snapshot, loading, loadError, savingKey, reload, setValue, connected } = api;
  // values 先跟着快照走，提交时先改本地再等结果，失败按服务端错误回滚。
  const [values, setValues] = useState<RemoteSettingsValues>({});
  const [errors, setErrors] = useState<Record<string, string | null>>({});

  useEffect(() => {
    if (!snapshot) return;
    setValues((current) => ({ ...current, ...snapshot.values }));
  }, [snapshot]);

  const commit = useCallback(
    async (key: string, next: RemoteSettingsValue) => {
      const previous = values[key];
      setValues((current) => ({ ...current, [key]: next }));
      setErrors((current) => ({ ...current, [key]: null }));
      const error = await setValue(key, next);
      if (!error) return;
      setValues((current) => ({ ...current, [key]: previous }));
      setErrors((current) => ({ ...current, [key]: error }));
    },
    [setValue, values]
  );

  if ((loading || connected === false) && !snapshot) {
    return (
      <SettingsSection title={t.sectionPreferences}>
        <div className="settings-row">
          <div className="settings-row-main">
            <div className="settings-row-desc">{t.loadingFromMac}</div>
          </div>
        </div>
      </SettingsSection>
    );
  }

  if (!snapshot) {
    return (
      <SettingsSection title={t.sectionPreferences}>
        <div className="settings-row">
          <div className="settings-row-main">
            <div className="settings-row-error" role="alert">
              {loadError || t.loadFailedFallback}
            </div>
            <button type="button" className="settings-action" onClick={reload}>
              <span>{t.reload}</span>
            </button>
          </div>
        </div>
      </SettingsSection>
    );
  }

  const busy = savingKey !== null;
  // 旧宿主没有这些键时 writableKeys 里也不包含，对应控件直接不渲染。
  const hasKey = (key: string) => snapshot.writableKeys.includes(key);

  const permissionModes: SelectOption[] = [
    { value: 'readonly', label: t.permissionReadonly },
    { value: 'supervised', label: t.permissionSupervised },
    { value: 'auto', label: t.permissionAuto },
    { value: 'fullAccess', label: t.permissionFullAccess }
  ];

  const autoDormantDaysOptions: SelectOption[] = [
    { value: '0', label: t.dormantOff },
    ...[1, 3, 7, 14, 30].map((days) => ({ value: String(days), label: t.dormantDays(days) }))
  ];

  const maxBeesOptions: SelectOption[] = [
    { value: '0', label: t.maxBeesAuto },
    ...[1, 2, 3, 4, 5, 6, 7, 8].map((count) => ({ value: String(count), label: String(count) }))
  ];

  // 合并前审查三档，与 config.ReviewMode* 一致。
  const reviewModeOptions: SelectOption[] = [
    { value: 'off', label: t.reviewOff },
    { value: 'ai', label: t.reviewAi },
    { value: 'human', label: t.reviewHuman }
  ];

  const replyLanguageOptions: SelectOption[] = [
    { value: 'ui', label: t.replyLangUI },
    { value: 'zh-CN', label: '简体中文' },
    { value: 'en', label: 'English' },
    { value: 'off', label: t.replyLangOff }
  ];

  const appearanceLanguageOptions: SelectOption[] = [
    { value: '', label: c.system },
    { value: 'zh-Hans', label: '简体中文' },
    { value: 'en', label: 'English' }
  ];

  const compactSettings = [
    { key: 'session.compact_suggest_percent', id: 'row-compact-suggest-percent', label: t.compactSuggestPercentForm, min: 10, max: 95 },
    { key: 'session.compact_suggest_max_k', id: 'row-compact-suggest-max', label: t.compactSuggestMaxForm, min: 10, max: 1000 }
  ] as const;

  const dormantDaysNumber = asNumber(values['archive.sidebar_auto_dormant_days'], 7);
  const dormantDaysValue = String(dormantDaysNumber);
  const dormantOptions = autoDormantDaysOptions.some((option) => option.value === dormantDaysValue)
    ? autoDormantDaysOptions
    : [...autoDormantDaysOptions, { value: dormantDaysValue, label: t.dormantDays(dormantDaysNumber) }];

  // ---- 会话页 ----
  const conversationPage = (
    <>
      <SettingsSection title={t.sectionReply}>
        <ToggleField
          itemID="row-auto-collapse-reasoning"
          label={t.autoCollapseReasoning}
          checked={asBool(values['session.auto_collapse_reasoning'], true)}
          disabled={busy}
          error={errors['session.auto_collapse_reasoning']}
          onChange={(next) => void commit('session.auto_collapse_reasoning', next)}
        />
        <ToggleField
          itemID="row-pin-sent-message"
          label={t.pinSentMessage}
          checked={asBool(values['session.pin_sent_message'], true)}
          disabled={busy}
          error={errors['session.pin_sent_message']}
          onChange={(next) => void commit('session.pin_sent_message', next)}
        />
        <ToggleField
          itemID="row-concise-replies"
          label={t.conciseReplies}
          checked={asBool(values['session.concise_replies_enabled'])}
          disabled={busy}
          error={errors['session.concise_replies_enabled']}
          onChange={(next) => void commit('session.concise_replies_enabled', next)}
        />
        {hasKey('session.readable_plan_enabled') && (
          <ToggleField
            itemID="row-readable-plan"
            label={t.readablePlan}
            checked={asBool(values['session.readable_plan_enabled'], true)}
            disabled={busy}
            error={errors['session.readable_plan_enabled']}
            onChange={(next) => void commit('session.readable_plan_enabled', next)}
          />
        )}
        {hasKey('session.reply_language') && (
          <ChoiceField
            itemID="row-reply-language"
            label={t.replyLanguage}
            value={asString(values['session.reply_language'], 'ui')}
            options={replyLanguageOptions}
            disabled={busy}
            error={errors['session.reply_language']}
            onChange={(next) => void commit('session.reply_language', next)}
          />
        )}
      </SettingsSection>
      {compactSettings.some(({ key }) => hasKey(key)) && (
        <SettingsSection title={t.sectionContextCompact}>
          {compactSettings.filter(({ key }) => hasKey(key)).map(({ key, id, label, min, max }) => (
            <DraftField key={key} itemID={id} label={label} min={min} max={max} required
              type="number" value={String(asNumber(values[key]))} disabled={busy} error={errors[key]}
              onCommit={(next) => void commit(key, Number(next))} />
          ))}
        </SettingsSection>
      )}
      {hasKey('source_control.auto_fetch') && (
        <SettingsSection title={t.sectionSourceControl}>
          <ToggleField itemID="row-git-auto-fetch" label={t.gitAutoFetch} checked={asBool(values['source_control.auto_fetch'], true)}
            disabled={busy} error={errors['source_control.auto_fetch']}
            onChange={(next) => void commit('source_control.auto_fetch', next)} />
        </SettingsSection>
      )}
      <SettingsSection title={t.sectionPermissions}>
        <ChoiceField
          itemID="row-mode"
          label={t.defaultPermissionMode}
          value={values['permissions.mode'] === 'autoAcceptEdits' ? 'auto' : asString(values['permissions.mode'], 'supervised')}
          options={permissionModes}
          disabled={busy}
          error={errors['permissions.mode']}
          onChange={(next) => void commit('permissions.mode', next)}
        />
      </SettingsSection>
      <SettingsSection title={t.sectionArchive}>
        <ChoiceField
          itemID="row-auto-dormant-days"
          label={t.autoDormantDays}
          value={dormantDaysValue}
          options={dormantOptions}
          disabled={busy}
          error={errors['archive.sidebar_auto_dormant_days']}
          onChange={(next) => void commit('archive.sidebar_auto_dormant_days', Number(next))}
        />
      </SettingsSection>
    </>
  );

  // ---- 编排页 ----
  const showAfterComplete =
    hasKey('orchestration.review_mode') ||
    hasKey('orchestration.auto_merge') ||
    hasKey('orchestration.auto_push');

  const swarmPage = (
    <>
      <SettingsSection title={t.sectionSwarm}>
        <ToggleField
          itemID="row-swarm-enabled"
          label={t.swarmEnabled}
          checked={asBool(values['orchestration.enabled'], true)}
          disabled={busy}
          error={errors['orchestration.enabled']}
          onChange={(next) => void commit('orchestration.enabled', next)}
        />
        <ChoiceField
          itemID="row-swarm-max-bees"
          label={t.swarmMaxBees}
          value={String(asNumber(values['orchestration.max_bees'], MAX_BEES_DEFAULT))}
          options={maxBeesOptions}
          disabled={busy}
          error={errors['orchestration.max_bees']}
          onChange={(next) => void commit('orchestration.max_bees', Number(next))}
        />
        <ToggleField
          itemID="row-swarm-auto-delegate"
          label={t.swarmAutoDelegate}
          checked={asBool(values['orchestration.auto_delegate'], true)}
          disabled={busy}
          error={errors['orchestration.auto_delegate']}
          onChange={(next) => void commit('orchestration.auto_delegate', next)}
        />
        <ToggleField
          itemID="row-swarm-lead-plans-only"
          label={t.swarmLeadPlansOnly}
          checked={asBool(values['orchestration.lead_plans_only'])}
          disabled={busy}
          error={errors['orchestration.lead_plans_only']}
          onChange={(next) => void commit('orchestration.lead_plans_only', next)}
        />
        {swarmTiersRow}
      </SettingsSection>
      {showAfterComplete && (
        <SettingsSection title={t.sectionAfterCompletion}>
          {hasKey('orchestration.review_mode') && (
            <ChoiceField
              itemID="row-swarm-review-bees"
              label={t.swarmReviewBees}
              value={asString(values['orchestration.review_mode'], 'off')}
              options={reviewModeOptions}
              disabled={busy}
              error={errors['orchestration.review_mode']}
              onChange={(next) => void commit('orchestration.review_mode', next)}
            />
          )}
          {hasKey('orchestration.auto_merge') && (
            <ToggleField
              itemID="row-swarm-auto-merge"
              label={t.swarmAutoMerge}
              checked={asBool(values['orchestration.auto_merge'])}
              disabled={busy}
              error={errors['orchestration.auto_merge']}
              onChange={(next) => void commit('orchestration.auto_merge', next)}
            />
          )}
          {hasKey('orchestration.auto_push') && (
            <ToggleField
              itemID="row-swarm-auto-push"
              label={t.swarmAutoPush}
              checked={asBool(values['orchestration.auto_push'])}
              disabled={busy}
              error={errors['orchestration.auto_push']}
              onChange={(next) => void commit('orchestration.auto_push', next)}
            />
          )}
        </SettingsSection>
      )}
    </>
  );

  // ---- 总管页 ----
  const stewardPage = (
    <>
      <SettingsSection title={t.sectionSteward}>
        <ToggleField
          itemID="row-steward-enabled"
          label={t.stewardEnabled}
          checked={asBool(values['steward.enabled'])}
          disabled={busy}
          error={errors['steward.enabled']}
          onChange={(next) => void commit('steward.enabled', next)}
        />
      </SettingsSection>
      <SettingsSection title={t.sectionQuietHours}>
        <DraftField
          itemID="web-steward-quiet-start"
          label={t.stewardQuietStart}
          value={asString(values['steward.quiet_start'])}
          type="time"
          disabled={busy}
          error={errors['steward.quiet_start']}
          onCommit={(next) => void commit('steward.quiet_start', next)}
        />
        <DraftField
          itemID="web-steward-quiet-end"
          label={t.stewardQuietEnd}
          value={asString(values['steward.quiet_end'])}
          type="time"
          disabled={busy}
          error={errors['steward.quiet_end']}
          onCommit={(next) => void commit('steward.quiet_end', next)}
        />
      </SettingsSection>
    </>
  );

  switch (page) {
    case 'conversation':
      return conversationPage;
    case 'swarm':
      return swarmPage;
    case 'steward':
      return stewardPage;
    case 'appearance':
      return hasKey('appearance.language') ? (
        <SettingsSection title={t.sectionAppearance}>
          <ChoiceField
            itemID="row-appearance-language"
            label={t.language}
            value={asString(values['appearance.language'], '')}
            options={appearanceLanguageOptions}
            disabled={busy}
            error={errors['appearance.language']}
            onChange={(next) => void commit('appearance.language', next)}
          />
        </SettingsSection>
      ) : null;
    case 'device':
      return hasKey('notifications.webhook_url') ? (
        <SettingsSection title={t.sectionNotifications}>
          <WebhookSettings save={setValue} busy={busy} />
        </SettingsSection>
      ) : null;
  }
};
