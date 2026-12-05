import { request } from './client.ts';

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
  if (!Array.isArray(items)) throw new Error('管理 API 返回了无效的命名空间列表。');

  return { items, nextPageToken: reply.nextPageToken ?? '' };
}

export async function createNamespace(name: string): Promise<NamespaceItem> {
  const trimmed = name.trim();
  if (!trimmed) throw new Error('请输入命名空间名称。');

  const reply = await request<{ namespace?: NamespaceItem }>('/namespaces', {
    method: 'POST',
    body: JSON.stringify({ name: trimmed }),
  });
  if (!reply.namespace?.name) throw new Error('管理 API 返回的命名空间缺少名称。');

  return reply.namespace;
}
