import { APIError, request } from './client';

export interface NamespaceItem {
  name: string;
  phase?: string;
  createTime?: string;
  version?: string;
}

interface ListNamespacesReply {
  namespaces?: Partial<NamespaceItem>[];
  nextPageToken?: string;
}

interface CreateNamespaceReply {
  namespace?: Partial<NamespaceItem>;
}

interface NamespacePage {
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

  const reply = await request<ListNamespacesReply>(`/namespaces?${params}`, { signal });
  const items = (reply.namespaces ?? []).filter((item): item is NamespaceItem =>
    Boolean(item.name),
  );

  return { items, nextPageToken: reply.nextPageToken ?? '' };
}

export async function listAllNamespaces(signal?: AbortSignal): Promise<NamespaceItem[]> {
  const items: NamespaceItem[] = [];
  const seenTokens = new Set<string>();
  let pageToken = '';
  for (let page = 0; page < 20; page++) {
    const reply = await listNamespaces(200, pageToken, signal);
    items.push(...reply.items);
    if (!reply.nextPageToken || seenTokens.has(reply.nextPageToken)) break;
    seenTokens.add(reply.nextPageToken);
    pageToken = reply.nextPageToken;
  }
  return items;
}

export async function createNamespace(name: string): Promise<NamespaceItem> {
  const trimmed = name.trim();
  if (!trimmed) throw new Error('请输入命名空间名称。');

  const reply = await request<CreateNamespaceReply>('/namespaces', {
    method: 'POST',
    body: JSON.stringify({ name: trimmed }),
  });

  if (!reply.namespace?.name) {
    throw new APIError(200, 'INVALID_RESPONSE', '管理 API 未返回已创建的命名空间。');
  }

  return reply.namespace as NamespaceItem;
}
