import { request } from './client.ts';
import {
  type BackendSecurityPolicy,
  type BackendSecurityPolicySpec,
  type Consumer,
  type ConsumerKey,
  type Credential,
  type CredentialType,
  type TLSCertificate,
  type SecurityKind,
  type SecurityResources,
} from '../domain/security.ts';

export interface CursorPage<T> {
  items: T[];
  nextPageToken: string;
}

export interface ConsumerKeySpec {
  displayName: string;
  disabled: boolean;
  expiresAt: string | null;
}

export interface CreatedConsumerKey {
  consumerKey: ConsumerKey;
  plaintextKey: string;
}

const replyKeys: Record<SecurityKind, { item: string; list: string }> = {
  credentials: { item: 'credential', list: 'credentials' },
  consumers: { item: 'consumer', list: 'consumers' },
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
  consumerName?: string,
  credentialType?: CredentialType,
): Promise<CursorPage<SecurityResources[K]>> {
  const params = new URLSearchParams({ pageSize: String(pageSize) });
  if (pageToken) params.set('pageToken', pageToken);
  if (kind === 'consumer-keys' && consumerName) params.set('consumerName', consumerName);
  if (kind === 'credentials' && credentialType) params.set('type', credentialType);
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

export async function listConsumers(namespace: string, signal: AbortSignal): Promise<Consumer[]> {
  const consumers: Consumer[] = [];
  let token = '';
  do {
    const page = await listSecurityResources(namespace, 'consumers', 200, token, signal);
    consumers.push(...page.items);
    token = page.nextPageToken;
  } while (token);

  return consumers;
}

export async function saveConsumer(
  namespace: string,
  displayName: string,
  observed?: Consumer,
): Promise<Consumer> {
  const path = collectionPath(namespace, 'consumers');
  const reply = await request<Record<string, unknown>>(
    observed ? path + '/' + encodeURIComponent(observed.name) : path,
    {
      method: observed ? 'PUT' : 'POST',
      body: JSON.stringify({ displayName, ...(observed ? { version: observed.version } : {}) }),
    },
  );

  return unwrap('consumers', reply);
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
  material: string | TLSCertificate | undefined,
  observed?: Credential,
): Promise<Credential> {
  const path = collectionPath(namespace, 'credentials');
  const reply = await request<Record<string, unknown>>(
    path + (observed ? '/' + encodeURIComponent(observed.name) : ''),
    {
      method: observed ? 'PUT' : 'POST',
      body: JSON.stringify({
        displayName,
        ...(typeof material === 'string' ? { apiKey: material } : { tlsCertificate: material }),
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
  consumerName: string,
  spec: ConsumerKeySpec,
): Promise<CreatedConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<Record<string, unknown>>(path, {
    method: 'POST',
    body: JSON.stringify({
      displayName: spec.displayName,
      disabled: spec.disabled,
      consumerName,
      expiresAt: spec.expiresAt,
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
  spec: ConsumerKeySpec,
): Promise<ConsumerKey> {
  const path = collectionPath(namespace, 'consumer-keys');
  const reply = await request<Record<string, unknown>>(
    `${path}/${encodeURIComponent(observed.name)}`,
    {
      method: 'PUT',
      body: JSON.stringify({
        version: observed.version,
        displayName: spec.displayName,
        disabled: spec.disabled,
        expiresAt: spec.expiresAt,
      }),
    },
  );

  return unwrap('consumer-keys', reply);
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
