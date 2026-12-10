import { request } from './client';

export interface NamespaceItem {
  name: string;
  phase?: string;
  createTime?: string;
  version?: string;
}

export interface NamespacePage {
  items: NamespaceItem[];
  nextPageToken: string;
}

export async function listNamespaces(
  pageSize = 200,
  pageToken = '',
  signal?: AbortSignal,
): Promise<NamespacePage> {
  const params = new URLSearchParams({ pageSize: String(pageSize) });
  if (pageToken) params.set('pageToken', pageToken);

  const reply = await request<{ namespaces?: NamespaceItem[]; nextPageToken?: string }>(
    `/namespaces?${params}`,
    { signal },
  );
  const items = reply.namespaces ?? [];

  return { items, nextPageToken: reply.nextPageToken ?? '' };
}

export async function createNamespace(name: string): Promise<NamespaceItem> {
  const trimmed = name.trim();
  if (!trimmed) throw new Error('请输入命名空间名称。');

  const reply = await request<{ namespace: NamespaceItem }>('/namespaces', {
    method: 'POST',
    body: JSON.stringify({ name: trimmed }),
  });

  return reply.namespace;
}
