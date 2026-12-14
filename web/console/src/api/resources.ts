import { APIError, request } from './client';
import {
  isUpstreamServiceKind,
  mcpBackendRefsSpec,
  mcpRouteAuthenticationSpec,
  type Kind,
  type MCPRoute,
  type ModelRoute,
  type Resources,
  type Spec,
  type UpstreamServiceKind,
} from '../domain/resources';

export interface ListQuery {
  pageNum: number;
  pageSize: number;
  displayName?: string;
  gatewayName?: string;
  backendName?: string;
  includeSummary?: boolean;
}
export interface Page<T> {
  items: T[];
  total: number;
}
export interface DiscoveredModel {
  id: string;
  ownedBy?: string;
}

const replyKeys: Record<Kind, { item: string; list: string }> = {
  gateways: { item: 'gateway', list: 'gateways' },
  backends: { item: 'backend', list: 'backends' },
  'ai-backends': { item: 'backend', list: 'backends' },
  'mcp-backends': { item: 'backend', list: 'backends' },
  'http-routes': { item: 'route', list: 'routes' },
  'model-routes': { item: 'route', list: 'routes' },
  'mcp-routes': { item: 'route', list: 'routes' },
};

function collectionPath(namespace: string, kind: Kind): string {
  if (!namespace) throw new Error('必须指定 Namespace。');

  return `/namespaces/${encodeURIComponent(namespace)}/${kind}`;
}

function unwrap<K extends Kind>(kind: K, reply: Record<string, unknown>): Resources[K] {
  return reply[replyKeys[kind].item] as Resources[K];
}

export async function listResources<K extends Kind>(
  namespace: string,
  kind: K,
  query: ListQuery,
  signal?: AbortSignal,
): Promise<Page<Resources[K]>> {
  const params = new URLSearchParams({
    pageNum: String(query.pageNum),
    pageSize: String(query.pageSize),
  });
  if (query.displayName) params.set('displayName', query.displayName);
  if (query.gatewayName && kind.endsWith('-routes')) params.set('gatewayName', query.gatewayName);
  if (query.backendName && kind.endsWith('-routes')) params.set('backendName', query.backendName);
  if (query.includeSummary && isUpstreamServiceKind(kind)) params.set('includeSummary', 'true');
  const reply = await request<Record<string, unknown>>(
    `${collectionPath(namespace, kind)}?${params}`,
    { signal },
  );
  const items = reply[replyKeys[kind].list] ?? [];
  const total = Number(reply.totalCount ?? '0');
  if (!Number.isSafeInteger(total) || total < 0) throw new Error('管理 API 返回了无效的分页数据。');

  return { items: items as Resources[K][], total };
}

async function listAllResources<K extends Kind>(
  namespace: string,
  kind: K,
  signal: AbortSignal,
): Promise<Resources[K][]> {
  const pageSize = 200;
  const first = await listResources(namespace, kind, { pageNum: 1, pageSize }, signal);
  const items = [...first.items];

  for (let pageNum = 2; (pageNum - 1) * pageSize < first.total; pageNum += 1) {
    const page = await listResources(namespace, kind, { pageNum, pageSize }, signal);
    items.push(...page.items);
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
  includeSummary = false,
): Promise<Resources[K]> {
  const suffix = includeSummary && isUpstreamServiceKind(kind) ? '?includeSummary=true' : '';
  const reply = await request<Record<string, unknown>>(
    `${collectionPath(namespace, kind)}/${encodeURIComponent(name)}${suffix}`,
    { signal },
  );

  return unwrap(kind, reply);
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
    namespace,
    ...(observed ? { name: observed.name, version: observed.version } : {}),
    ...(mcpRoute
      ? {
          authentication: mcpRouteAuthenticationSpec(mcpRoute),
          backendRefs: mcpBackendRefsSpec(mcpRoute.backendRefs),
        }
      : {}),
  };
  const reply = await request<Record<string, unknown>>(path, {
    method: observed ? 'PUT' : 'POST',
    body: JSON.stringify(body),
  });

  return unwrap(kind, reply);
}

export async function deleteResource(namespace: string, kind: Kind, name: string): Promise<void> {
  // 当前 Delete 契约不接受 version，不能凭空附加并发删除条件。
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
    `${collectionPath(namespace, 'ai-backends')}/${encodeURIComponent(name)}:discoverModels`,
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
      `${collectionPath(namespace, 'mcp-backends')}/${encodeURIComponent(mcpBackendName)}:discoverTools`,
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
