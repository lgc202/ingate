import { APIError, request } from './client';
import {
  mcpRouteAuthenticationSpec,
  mcpTargetsSpec,
  type Kind,
  type MCPRoute,
  type ModelRoute,
  type Resources,
  type Spec,
  type UpstreamServiceKind,
} from '../domain/resources';

export interface ListQuery {
  page: number;
  pageSize: number;
  q?: string;
  gateway?: string;
  backend?: string;
}

export interface Page<T> {
  items: T[];
  total: number;
  page: number;
  pageSize: number;
}

export interface DiscoveredModel {
  id: string;
  ownedBy?: string;
}

function collectionPath(namespace: string, kind: Kind): string {
  if (!namespace) throw new Error('必须指定 Namespace。');

  return `/namespaces/${encodeURIComponent(namespace)}/${kind}`;
}

export async function listResources<K extends Kind>(
  namespace: string,
  kind: K,
  query: ListQuery,
  signal?: AbortSignal,
): Promise<Page<Resources[K]>> {
  const params = new URLSearchParams({
    page: String(query.page),
    pageSize: String(query.pageSize),
  });
  if (query.q) params.set('q', query.q);
  if (query.gateway && kind.endsWith('-routes')) params.set('gateway', query.gateway);
  if (query.backend && kind.endsWith('-routes')) params.set('backend', query.backend);

  const reply = await request<Partial<Page<Resources[K]>>>(
    `${collectionPath(namespace, kind)}?${params}`,
    { signal },
  );
  const items = reply.items ?? [];
  const total = Number(reply.total ?? 0);
  if (!Number.isSafeInteger(total) || total < 0) throw new Error('管理 API 返回了无效的分页数据。');

  return {
    items,
    total,
    page: reply.page ?? query.page,
    pageSize: reply.pageSize ?? query.pageSize,
  };
}

async function listAllResources<K extends Kind>(
  namespace: string,
  kind: K,
  signal: AbortSignal,
): Promise<Resources[K][]> {
  const pageSize = 200;
  const first = await listResources(namespace, kind, { page: 1, pageSize }, signal);
  const items = [...first.items];

  for (let page = 2; (page - 1) * pageSize < first.total; page += 1) {
    const next = await listResources(namespace, kind, { page, pageSize }, signal);
    items.push(...next.items);
  }

  return items;
}

export function listUpstreamServices<K extends UpstreamServiceKind>(
  namespace: string,
  kind: K,
  signal: AbortSignal,
): Promise<Resources[K][]> {
  return listAllResources(namespace, kind, signal);
}

export function listModelRoutes(namespace: string, signal: AbortSignal): Promise<ModelRoute[]> {
  return listAllResources(namespace, 'model-routes', signal);
}

export function listMCPRoutes(namespace: string, signal: AbortSignal): Promise<MCPRoute[]> {
  return listAllResources(namespace, 'mcp-routes', signal);
}

export async function getResource<K extends Kind>(
  namespace: string,
  kind: K,
  name: string,
  signal?: AbortSignal,
): Promise<Resources[K]> {
  return request<Resources[K]>(`${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`, {
    signal,
  });
}

export async function saveResource<K extends Kind>(
  namespace: string,
  kind: K,
  spec: Spec<Resources[K]>,
  observed?: Resources[K],
): Promise<Resources[K]> {
  const path =
    collectionPath(namespace, kind) + (observed ? '/' + encodeURIComponent(observed.name) : '');
  const mcpRoute = kind === 'mcp-routes' ? (spec as Spec<MCPRoute>) : undefined;
  const body = {
    ...spec,
    ...(observed ? { version: observed.version } : {}),
    ...(mcpRoute
      ? {
          authentication: mcpRouteAuthenticationSpec(mcpRoute),
          targets: mcpTargetsSpec(mcpRoute.targets),
        }
      : {}),
  };
  return request<Resources[K]>(path, {
    method: observed ? 'PUT' : 'POST',
    body: JSON.stringify(body),
  });
}

export async function deleteResource(namespace: string, kind: Kind, name: string): Promise<void> {
  await request(`${collectionPath(namespace, kind)}/${encodeURIComponent(name)}`, {
    method: 'DELETE',
  });
}

export async function discoverAIBackendModels(
  namespace: string,
  name: string,
  signal?: AbortSignal,
): Promise<DiscoveredModel[]> {
  const reply = await request<{ models?: DiscoveredModel[] }>(
    `${collectionPath(namespace, 'ai-backends')}/${encodeURIComponent(name)}/discover-models`,
    {
      method: 'POST',
      body: '{}',
      mutating: false,
      signal,
    },
  );
  return reply.models ?? [];
}

export async function discoverMCPBackendTools(
  namespace: string,
  mcpBackendName: string,
  signal?: AbortSignal,
): Promise<string[]> {
  try {
    const reply = await request<{ toolNames?: string[] }>(
      `${collectionPath(namespace, 'mcp-backends')}/${encodeURIComponent(mcpBackendName)}/discover-tools`,
      { method: 'POST', body: '{}', mutating: false, signal },
    );

    return reply.toolNames ?? [];
  } catch (cause) {
    if (cause instanceof APIError && cause.status === 0) {
      throw new Error('无法加载工具目录，请重试。', { cause });
    }
    throw cause;
  }
}
