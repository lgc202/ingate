import { APIError, request } from './client';
import type { Page } from './resources';

export interface NamespaceItem {
  name: string;
  version?: number;
  createdAt?: string;
  updatedAt?: string;
}

export async function listNamespaces(
  page = 1,
  pageSize = 200,
  signal?: AbortSignal,
): Promise<Page<NamespaceItem>> {
  const params = new URLSearchParams({
    page: String(page),
    pageSize: String(pageSize),
  });

  const reply = await request<Partial<Page<NamespaceItem>>>(`/namespaces?${params}`, { signal });
  const items = (reply.items ?? []).filter((item): item is NamespaceItem => Boolean(item.name));
  const total = Number(reply.total ?? items.length);

  return {
    items,
    total: Number.isSafeInteger(total) && total >= 0 ? total : items.length,
    page: reply.page ?? page,
    pageSize: reply.pageSize ?? pageSize,
  };
}

export async function listAllNamespaces(signal?: AbortSignal): Promise<NamespaceItem[]> {
  const pageSize = 200;
  const first = await listNamespaces(1, pageSize, signal);
  const items = [...first.items];

  for (let page = 2; (page - 1) * pageSize < first.total && page <= 20; page += 1) {
    const next = await listNamespaces(page, pageSize, signal);
    items.push(...next.items);
  }

  return items;
}

export async function createNamespace(name: string): Promise<NamespaceItem> {
  const trimmed = name.trim();
  if (!trimmed) throw new Error('请输入命名空间名称。');

  const created = await request<Partial<NamespaceItem>>('/namespaces', {
    method: 'POST',
    body: JSON.stringify({ name: trimmed }),
  });

  if (!created?.name) {
    throw new APIError(200, 'INVALID_RESPONSE', '管理 API 未返回已创建的命名空间。');
  }

  return created as NamespaceItem;
}
