import { request } from './client.ts';
import type {
  BackendSecurityPolicy,
  BackendSecurityPolicySpec,
  Credential,
  SecurityKind,
  SecurityResources,
} from '../domain/security.ts';

export interface CursorPage<T> {
  items: T[];
  nextPageToken: string;
}

const replyKeys: Record<SecurityKind, { item: string; list: string }> = {
  credentials: { item: 'credential', list: 'credentials' },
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

export async function deleteSecurityResource(
  namespace: string,
  kind: SecurityKind,
  name: string,
): Promise<void> {
  await request(`${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}
