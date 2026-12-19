import { request } from './client';
import type { Page } from './resources';
import type { FailureMode, RateLimitConfig } from '../domain/resources';

export type PrincipalSource = 'header' | 'jwt_claim' | 'session_cookie' | 'session_header';

export interface AccountRuleSpec {
  displayName?: string;
  host: string;
  loginPath?: string;
  principalSource: PrincipalSource;
  extractorKey: string;
  loginAccountField?: string;
  sessionCookieName?: string;
  sessionHeaderName?: string;
  sessionJsonField?: string;
  sessionTtlSeconds?: number;
  failureMode?: FailureMode;
  rateLimit?: RateLimitConfig | null;
  enabled: boolean;
}

export interface AccountRule extends AccountRuleSpec {
  name: string;
  namespace: string;
  version: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface APIAsset {
  cluster: string;
  namespace: string;
  host: string;
  method: string;
  pathTemplate: string;
  sampleCount: number;
  errorCount: number;
  suspectedLogin: boolean;
  suggestedRule?: string;
  firstSeenAt: string;
  lastSeenAt: string;
}

export interface AccountProfile {
  cluster: string;
  namespace: string;
  principal: string;
  totalRequests: number;
  errorRequests: number;
  blocked: boolean;
  lastPath?: string;
  lastSeenAt: string;
}

export interface ModelPricingSpec {
  displayName?: string;
  provider: string;
  model: string;
  inputPerMillionMicros: number;
  cachedInputPerMillionMicros?: number;
  outputPerMillionMicros: number;
  currency?: string;
}

export interface ModelPricing extends ModelPricingSpec {
  name: string;
  namespace: string;
  cachedInputPerMillionMicros: number;
  version: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface BudgetPolicySpec {
  displayName?: string;
  consumer: string;
  monthlyLimitMicros: number;
  hardLimit: boolean;
  alertThresholdPct?: number;
  enabled: boolean;
}

export interface BudgetPolicy extends BudgetPolicySpec {
  name: string;
  namespace: string;
  version: number;
  createdAt?: string;
  updatedAt?: string;
}

export interface BudgetSpendItem {
  consumer: string;
  periodYm: string;
  spentMicros: number;
  alerted: boolean;
  updatedAt?: string;
}

function nsPath(namespace: string, suffix: string): string {
  return `/namespaces/${encodeURIComponent(namespace)}${suffix}`;
}

export async function listAPIAssets(namespace: string, signal?: AbortSignal): Promise<APIAsset[]> {
  const data = await request<Partial<Page<APIAsset>>>(
    nsPath(namespace, '/api-assets?page=1&pageSize=200'),
    { signal },
  );
  return data.items ?? [];
}

export async function listAccountProfiles(
  namespace: string,
  signal?: AbortSignal,
): Promise<AccountProfile[]> {
  const data = await request<Partial<Page<AccountProfile>>>(
    nsPath(namespace, '/account-profiles?page=1&pageSize=200'),
    { signal },
  );
  return data.items ?? [];
}

export async function setAccountBlocked(
  namespace: string,
  principal: string,
  blocked: boolean,
  reason?: string,
): Promise<AccountProfile> {
  const action = blocked ? 'block' : 'unblock';
  return request<AccountProfile>(
    nsPath(namespace, `/account-profiles/${encodeURIComponent(principal)}/${action}`),
    {
      method: 'POST',
      body: blocked && reason ? JSON.stringify({ reason }) : JSON.stringify({}),
      mutating: true,
    },
  );
}

export async function listAccountRules(
  namespace: string,
  signal?: AbortSignal,
): Promise<AccountRule[]> {
  const data = await request<Partial<Page<AccountRule>>>(
    nsPath(namespace, '/account-rules?page=1&pageSize=100'),
    { signal },
  );
  return data.items ?? [];
}

export async function createAccountRule(
  namespace: string,
  spec: AccountRuleSpec,
): Promise<AccountRule> {
  return request<AccountRule>(nsPath(namespace, '/account-rules'), {
    method: 'POST',
    body: JSON.stringify(spec),
    mutating: true,
  });
}

export async function updateAccountRule(
  namespace: string,
  observed: AccountRule,
  spec: AccountRuleSpec,
): Promise<AccountRule> {
  return request<AccountRule>(
    nsPath(namespace, `/account-rules/${encodeURIComponent(observed.name)}`),
    {
      method: 'PUT',
      body: JSON.stringify({
        ...spec,
        rateLimit: spec.rateLimit ?? observed.rateLimit ?? undefined,
        version: observed.version,
      }),
      mutating: true,
    },
  );
}

export async function deleteAccountRule(namespace: string, name: string): Promise<void> {
  await request<unknown>(nsPath(namespace, `/account-rules/${encodeURIComponent(name)}`), {
    method: 'DELETE',
    mutating: true,
  });
}

export async function listModelPricings(
  namespace: string,
  signal?: AbortSignal,
): Promise<ModelPricing[]> {
  const data = await request<Partial<Page<ModelPricing>>>(
    nsPath(namespace, '/model-pricings?page=1&pageSize=100'),
    { signal },
  );
  return data.items ?? [];
}

export async function createModelPricing(
  namespace: string,
  spec: ModelPricingSpec,
): Promise<ModelPricing> {
  return request<ModelPricing>(nsPath(namespace, '/model-pricings'), {
    method: 'POST',
    body: JSON.stringify(spec),
    mutating: true,
  });
}

export async function updateModelPricing(
  namespace: string,
  observed: ModelPricing,
  spec: ModelPricingSpec,
): Promise<ModelPricing> {
  return request<ModelPricing>(
    nsPath(namespace, `/model-pricings/${encodeURIComponent(observed.name)}`),
    {
      method: 'PUT',
      body: JSON.stringify({ ...spec, version: observed.version }),
      mutating: true,
    },
  );
}

export async function deleteModelPricing(namespace: string, name: string): Promise<void> {
  await request<unknown>(nsPath(namespace, `/model-pricings/${encodeURIComponent(name)}`), {
    method: 'DELETE',
    mutating: true,
  });
}

export async function listBudgetPolicies(
  namespace: string,
  signal?: AbortSignal,
): Promise<BudgetPolicy[]> {
  const data = await request<Partial<Page<BudgetPolicy>>>(
    nsPath(namespace, '/budgets?page=1&pageSize=100'),
    { signal },
  );
  return data.items ?? [];
}

export async function createBudgetPolicy(
  namespace: string,
  spec: BudgetPolicySpec,
): Promise<BudgetPolicy> {
  return request<BudgetPolicy>(nsPath(namespace, '/budgets'), {
    method: 'POST',
    body: JSON.stringify(spec),
    mutating: true,
  });
}

export async function updateBudgetPolicy(
  namespace: string,
  observed: BudgetPolicy,
  spec: BudgetPolicySpec,
): Promise<BudgetPolicy> {
  return request<BudgetPolicy>(nsPath(namespace, `/budgets/${encodeURIComponent(observed.name)}`), {
    method: 'PUT',
    body: JSON.stringify({ ...spec, version: observed.version }),
    mutating: true,
  });
}

export async function deleteBudgetPolicy(namespace: string, name: string): Promise<void> {
  await request<unknown>(nsPath(namespace, `/budgets/${encodeURIComponent(name)}`), {
    method: 'DELETE',
    mutating: true,
  });
}

export async function listBudgetSpend(
  namespace: string,
  periodYm?: string,
  signal?: AbortSignal,
): Promise<{ periodYm: string; items: BudgetSpendItem[] }> {
  const query = periodYm ? `?periodYm=${encodeURIComponent(periodYm)}` : '';
  const data = await request<{ periodYm?: string; items?: BudgetSpendItem[] }>(
    nsPath(namespace, `/budgets/spend${query}`),
    { signal },
  );
  return { periodYm: data.periodYm ?? '', items: data.items ?? [] };
}

export function formatMicrosUSD(micros: number): string {
  return `$${(micros / 1_000_000).toFixed(4)}`;
}
