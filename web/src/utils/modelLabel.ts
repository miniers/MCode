import type { RemoteProvider, RemoteProviderModel } from '../types/generated';

// Provider ID → 显示名：在 providers 中按 id 精确查找，有非空 name 就返回 name，否则原样返回 ID。
export function providerDisplayName(
  providers: RemoteProvider[] | undefined | null,
  providerID: string | null | undefined
): string {
  if (!providerID) return '';
  const found = (providers ?? []).find((provider) => provider.id === providerID);
  return found?.name || providerID;
}

// 按 provider + 模型 ID 查目录：先在同一 provider 内精确匹配（对应桌面 swarmPairModelLabel），
// 再放宽到不区分大小写、所有 provider 内精确匹配。已关闭（enabled === false）的 provider 也参与查找。
function findModel(
  providers: RemoteProvider[] | undefined | null,
  providerID: string | null | undefined,
  modelID: string
): RemoteProviderModel | undefined {
  const list = providers ?? [];
  const own = list.find((provider) => provider.id === providerID)?.models ?? [];
  const needle = modelID.toLowerCase();
  return own.find((model) => model.id === modelID && model.name)
    ?? own.find((model) => model.id.toLowerCase() === needle && model.name)
    ?? list.flatMap((provider) => provider.models).find((model) => model.id === modelID && model.name);
}

// 模型 ID → 显示名；目录里没有时原样返回 ID。
export function modelDisplayName(
  providers: RemoteProvider[] | undefined | null,
  providerID: string | null | undefined,
  modelID: string | null | undefined
): string {
  return modelID ? findModel(providers, providerID, modelID)?.name ?? modelID : '';
}

// 模型 ID → 胶囊短名（宿主算好的 shortName）；目录里没有时原样返回 ID。
export function modelShortDisplayName(
  providers: RemoteProvider[] | undefined | null,
  providerID: string | null | undefined,
  modelID: string | null | undefined
): string {
  if (!modelID) return '';
  const model = findModel(providers, providerID, modelID);
  return model?.shortName || model?.name || modelID;
}
