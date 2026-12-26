// mcode 远程控制输入框额度条的 composer.quota 契约类型

export type {
  RemoteComposerQuotaResult,
  RemoteQuotaBudget,
  RemoteQuotaStatus,
  RemoteQuotaWindow
} from './generated';

export interface ComposerQuotaScope {
  threadID?: string;
  projectID?: string;
}
