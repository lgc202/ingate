import { request } from './client.ts';
import {
  maxConsumerKeyModels,
  type BackendSecurityPolicy,
  type BackendSecurityPolicySpec,
  type ConsumerKey,
  type Credential,
  type SecurityKind,
  type SecurityResources,
} from '../domain/security.ts';

export interface CursorPage<T> {
  items: T[];
  nextPageToken: string;
}

export interface ConsumerKeyInput {
  displayName: string;
  disabled: boolean;
  allowedModels: string[];
  expiresAt: string | null;
}

export interface CreatedConsumerKey {
  consumerKey: ConsumerKey;
  plaintextKey: string;
}

const replyKeys: Record<SecurityKind, { item: string; list: string }> = {
  credentials: { item: 'credential', list: 'credentials' },
  'consumer-keys': { item: 'consumerKey', list: 'consumerKeys' },
  'backend-security-policies': { item: 'policy', list: 'policies' },
};

function collectionPath(namespace: string, kind: SecurityKind): string {
  if (!namespace) throw new Error('必须指定 Namespace。');

  return `/namespaces/${encodeURIComponent(namespace)}/${kind}`;
}

function unwrap<K extends SecurityKind>(
  kind: K,
  reply: Record<string, unknown>,
): SecurityResources[K] {
  const resource = reply[replyKeys[kind].item] as SecurityResources[K] | undefined;
  if (!resource?.namespace || !resource.name || !resource.version) {
    throw new Error('管理 API 返回的资源缺少身份或版本。');
  }

  return resource;
}

export async function listSecurityResources<K extends SecurityKind>(
  namespace: string,
  kind: K,
  pageSize: number,
  pageToken: string,
  signal?: AbortSignal,
): Promise<CursorPage<SecurityResources[K]>> {
  const params = new URLSearchParams({ pageSize: String(pageSize) });
  if (pageToken) params.set('pageToken', pageToken);
  const reply = await request<Record<string, unknown>>(
    `${collectionPath(namespace, kind)}?${params}`,
    {
      signal,
    },
  );
  const items = reply[replyKeys[kind].list] ?? [];
  const nextPageToken = reply.nextPageToken ?? '';
  if (!Array.isArray(items) || typeof nextPageToken !== 'string') {
    throw new Error('管理 API 返回了无效的游标分页数据。');
  }

  return { items: items as SecurityResources[K][], nextPageToken };
}

export async function listConsumerKeys(
  namespace: string,
  signal: AbortSignal,
): Promise<ConsumerKey[]> {
  const keys: ConsumerKey[] = [];
  let token = '';
  do {
    const page = await listSecurityResources(namespace, 'consumer-keys', 200, token, signal);
    keys.push(...page.items);
    token = page.nextPageToken;
  } while (token);

  return keys;
}

export async function getSecurityResource<K extends SecurityKind>(
  namespace: string,
  kind: K,
  name: string,
  signal?: AbortSignal,
): Promise<SecurityResources[K]> {
  const reply = await request<Record<string, unknown>>(
    `${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`,
    { signal },
  );

  return unwrap(kind, reply);
}

export async function saveCredential(
  namespace: string,
  displayName: string,
  apiKey: string | undefined,
  observed?: Credential,
): Promise<Credential> {
  const path = collectionPath(namespace, 'credentials');
  const reply = await request<Record<string, unknown>>(
    path + (observed ? '/' + encodeURIComponent(observed.name) : ''),
    {
      method: observed ? 'PUT' : 'POST',
      body: JSON.stringify({
        displayName,
        apiKey,
        ...(observed ? { version: observed.version } : {}),
      }),
    },
  );

  return unwrap('credentials', reply);
}

export async function saveBackendSecurityPolicy(
  namespace: string,
  spec: BackendSecurityPolicySpec,
  observed?: BackendSecurityPolicy,
): Promise<BackendSecurityPolicy> {
  const path = collectionPath(namespace, 'backend-security-policies');
  const reply = await request<Record<string, unknown>>(
    path + (observed ? '/' + encodeURIComponent(observed.name) : ''),
    {
      method: observed ? 'PUT' : 'POST',
      body: JSON.stringify({ spec, ...(observed ? { version: observed.version } : {}) }),
    },
  );

  return unwrap('backend-security-policies', reply);
}

export async function createConsumerKey(
  namespace: string,
  input: ConsumerKeyInput,
): Promise<CreatedConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<Record<string, unknown>>(path, {
    method: 'POST',
    body: JSON.stringify({
      displayName: input.displayName,
      disabled: input.disabled,
      allowedModels: input.allowedModels,
      expiresAt: input.expiresAt,
    }),
  });
  const consumerKey = unwrap('consumer-keys', reply);
  const plaintextKey = reply.plaintextKey;
  if (typeof plaintextKey !== 'string' || !plaintextKey) {
    throw new Error('管理 API 未返回一次性调用密钥明文。');
  }

  return { consumerKey, plaintextKey };
}

export async function updateConsumerKey(
  namespace: string,
  observed: ConsumerKey,
  input: ConsumerKeyInput,
): Promise<ConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<Record<string, unknown>>(
    `${path}/${encodeURIComponent(observed.name)}`,
    {
      method: 'PUT',
      body: JSON.stringify({
        version: observed.version,
        displayName: input.displayName,
        disabled: input.disabled,
        allowedModels: input.allowedModels,
        expiresAt: input.expiresAt,
      }),
    },
  );

  return unwrap('consumer-keys', reply);
}

export async function grantConsumerKeyModels(
  namespace: string,
  name: string,
  models: string[],
): Promise<ConsumerKey> {
  const current = await getSecurityResource(namespace, 'consumer-keys', name);
  const existing = current.allowedModels;
  // 空列表表示全量授权，追加时保留全量语义。
  if (!existing?.length) return current;

  const allowedModels = [...new Set([...existing, ...models])];
  if (allowedModels.length === existing.length) return current;
  if (allowedModels.length > maxConsumerKeyModels) {
    throw new Error(`每把密钥最多授权 ${maxConsumerKeyModels} 个模型。`);
  }

  return updateConsumerKey(namespace, current, {
    displayName: current.displayName,
    disabled: Boolean(current.disabled),
    expiresAt: current.expiresAt ?? null,
    allowedModels,
  });
}

export async function deleteSecurityResource(
  namespace: string,
  kind: SecurityKind,
  name: string,
): Promise<void> {
  await request(`${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}
