// 对应 api/admin/v1 的 ProtoJSON 契约；版本、int64 和稳定名称不转为数字。
export interface Resource {
  name: string;
  namespace: string;
  displayName: string;
  version: string;
  createTime?: string;
}

export interface Listener {
  name: string;
  protocol: 'LISTENER_PROTOCOL_HTTP' | 'LISTENER_PROTOCOL_HTTPS';
  tls?: { certificateRefs: { name: string }[] };
  port: number;
  hostname?: string;
}

export function listenerProtocol(listener: Listener): 'HTTP' | 'HTTPS' {
  return listener.protocol === 'LISTENER_PROTOCOL_HTTPS' ? 'HTTPS' : 'HTTP';
}

export interface Gateway extends Resource {
  listeners?: Listener[];
}
export interface Endpoint {
  address: string;
  port: number;
  weight: number;
}
export interface BackendTLS {
  sni: string;
  wellKnownCaCertificates: 'System';
}
export interface Backend extends Resource {
  endpoints?: Endpoint[];
  tls?: BackendTLS | null;
}
export interface BackendRef {
  name: string;
}
export interface UpstreamAPIKeyAuth {
  secretRef: { name: string };
  header?: string;
  prefix?: string;
}

export interface UpstreamSecurityPolicy {
  type: 'APIKey';
  apiKey: UpstreamAPIKeyAuth;
}

export interface UpstreamCredentialSummary {
  credentialName: string;
  credentialDisplayName?: string;
  status?: 'RESOLVED' | 'INVALID_REF' | 'PENDING';
}

export interface AIBackend extends Resource {
  backendRef?: BackendRef;
  schema?: { name: 'OpenAI'; prefix?: string };
  securityPolicy?: UpstreamSecurityPolicy | null;
  backend?: Backend | null;
  credentialSummary?: UpstreamCredentialSummary | null;
}

export interface MCPBackend extends Resource {
  backendRef?: BackendRef;
  path?: string;
  securityPolicy?: UpstreamSecurityPolicy | null;
  backend?: Backend | null;
  credentialSummary?: UpstreamCredentialSummary | null;
}

export function formatUpstreamAuthHeader(policy?: UpstreamSecurityPolicy | null): string {
  if (!policy) return '';

  const auth = policy.apiKey;
  const authorization = !auth.header || auth.header.toLowerCase() === 'authorization';
  const header = authorization ? 'Authorization' : auth.header;
  const prefix = auth.prefix ?? (authorization ? 'Bearer ' : '');
  return `${header}: ${prefix}<key>`;
}

export interface ParentRef {
  name: string;
  sectionName?: string;
}
export interface HTTPMatch {
  path?: {
    type?: 'PATH_MATCH_TYPE_EXACT' | 'PATH_MATCH_TYPE_PREFIX' | 'PATH_MATCH_TYPE_UNSPECIFIED';
    value?: string;
  };
}
export interface HTTPRule {
  name?: string;
  matches?: HTTPMatch[];
  backendRefs?: BackendRef[];
}
export interface HTTPRoute extends Resource {
  parentRefs?: ParentRef[];
  rules?: HTTPRule[];
}
export interface ModelMatch {
  headers?: { name: string; type?: string; value: string }[];
}
export interface AIBackendRef {
  name: string;
  modelNameOverride?: string;
}
export interface ModelRule {
  name?: string;
  matches?: ModelMatch[];
  backendRefs?: AIBackendRef[];
}
export type ClientAuthMode =
  | 'CLIENT_AUTH_MODE_UNSPECIFIED'
  | 'CLIENT_AUTH_MODE_NONE'
  | 'CLIENT_AUTH_MODE_REQUIRED';

export interface ModelRouteGrant {
  consumerName: string;
  models?: string[];
}

export interface ModelRouteAuthentication {
  mode?: ClientAuthMode;
  grants?: ModelRouteGrant[];
}

export interface ModelRoute extends Resource {
  parentRefs?: ParentRef[];
  rules?: ModelRule[];
  authentication?: ModelRouteAuthentication | null;
}

export function isModelRouteAuthRequired(route?: {
  authentication?: ModelRouteAuthentication | null;
}): boolean {
  return route?.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
}

export function modelRouteMatchesAll(route: Pick<ModelRoute, 'rules'>): boolean {
  return (route.rules ?? []).some(
    (rule) => !rule.matches?.length || rule.matches.some((match) => !match.headers?.length),
  );
}

export function extractRouteModels(route: Pick<ModelRoute, 'rules'>): string[] {
  const models = new Set<string>();
  for (const rule of route.rules ?? []) {
    for (const match of rule.matches ?? []) {
      for (const header of match.headers ?? []) {
        if (
          header.value.trim() &&
          (!header.name || header.name.toLowerCase() === 'x-ai-eg-model')
        ) {
          models.add(header.value);
        }
      }
    }
  }

  return [...models];
}

export interface MCPBackendReference {
  name: string;
  toolPrefix: string;
  tools?: string[];
}

export interface MCPRouteGrant {
  consumerName: string;
  tools?: string[];
}

export interface MCPRouteAuthentication {
  mode?: ClientAuthMode;
  grants?: MCPRouteGrant[];
}

export interface MCPRoute extends Resource {
  parentRefs?: ParentRef[];
  path?: string;
  backendRefs?: MCPBackendReference[];
  authentication?: MCPRouteAuthentication | null;
}

export function isMCPRouteAuthRequired(route: Pick<MCPRoute, 'authentication'>): boolean {
  return route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
}

export function mcpBackendRefsSpec(refs: MCPBackendReference[] = []): MCPBackendReference[] {
  return refs.map(({ name, toolPrefix, tools }) => ({
    name,
    toolPrefix: toolPrefix ?? '',
    ...(tools?.length ? { tools: [...tools] } : {}),
  }));
}

export function mcpRouteAuthenticationSpec(
  route: Pick<MCPRoute, 'authentication'>,
): MCPRouteAuthentication {
  const required = isMCPRouteAuthRequired(route);
  return {
    mode: required ? 'CLIENT_AUTH_MODE_REQUIRED' : 'CLIENT_AUTH_MODE_NONE',
    grants: required
      ? (route.authentication?.grants ?? []).map(({ consumerName, tools }) =>
          tools?.length ? { consumerName, tools } : { consumerName },
        )
      : [],
  };
}

export interface Resources {
  gateways: Gateway;
  backends: Backend;
  'ai-backends': AIBackend;
  'mcp-backends': MCPBackend;
  'http-routes': HTTPRoute;
  'model-routes': ModelRoute;
  'mcp-routes': MCPRoute;
}
export type Kind = keyof Resources;
export type AnyResource = Resources[Kind];
export type RouteKind = 'http-routes' | 'model-routes' | 'mcp-routes';
export type ServiceKind = 'backends' | 'ai-backends' | 'mcp-backends';
export type UpstreamServiceKind = 'ai-backends' | 'mcp-backends';
export type Spec<T extends Resource> = T extends Resource
  ? Omit<T, keyof Resource | 'backend' | 'credentialSummary'> & { displayName: string }
  : never;
export type ResourceSpec = Spec<AnyResource>;

export const labels: Record<Kind, string> = {
  gateways: '网关',
  backends: '后端服务',
  'ai-backends': '模型服务',
  'mcp-backends': 'MCP 服务',
  'http-routes': 'API 路由',
  'model-routes': '模型路由',
  'mcp-routes': 'MCP 路由',
};

export const shortTabLabels: Record<Kind, string> = {
  gateways: '网关',
  backends: '后端服务',
  'ai-backends': '模型服务',
  'mcp-backends': 'MCP 服务',
  'http-routes': 'API',
  'model-routes': '模型',
  'mcp-routes': 'MCP',
};

export function isRouteKind(kind: string): kind is RouteKind {
  return kind === 'http-routes' || kind === 'model-routes' || kind === 'mcp-routes';
}

export function isServiceKind(kind: string): kind is ServiceKind {
  return kind === 'backends' || isUpstreamServiceKind(kind);
}

export function isUpstreamServiceKind(kind: string): kind is UpstreamServiceKind {
  return kind === 'ai-backends' || kind === 'mcp-backends';
}

export function isResourceKind(kind: string): kind is Kind {
  return kind === 'gateways' || isRouteKind(kind) || isServiceKind(kind);
}

export function namespaceSearch(namespace: string, extra?: Record<string, string | undefined>) {
  const params = new URLSearchParams();
  if (namespace) params.set('namespace', namespace);
  if (extra) {
    for (const [key, value] of Object.entries(extra)) {
      if (value) params.set(key, value);
    }
  }
  const query = params.toString();
  return query ? '?' + query : '';
}

export function collectionRoute(namespace: string, kind: Kind): string {
  if (kind === 'gateways') return '/gateways' + namespaceSearch(namespace);
  if (isRouteKind(kind)) return '/routes' + namespaceSearch(namespace, { kind });
  return '/services' + namespaceSearch(namespace, { kind });
}

export function detailRoute(namespace: string, kind: Kind, name: string): string {
  const encoded = encodeURIComponent(name);
  if (kind === 'gateways') return `/gateways/${encoded}` + namespaceSearch(namespace);
  if (isRouteKind(kind)) return `/routes/${kind}/${encoded}` + namespaceSearch(namespace);
  return `/services/${kind}/${encoded}` + namespaceSearch(namespace);
}

export function editRoute(namespace: string, kind: Kind, name?: string): string {
  const suffix = name ? `${encodeURIComponent(name)}/edit` : 'new';
  if (kind === 'gateways') return `/gateways/${suffix}` + namespaceSearch(namespace);
  if (isRouteKind(kind)) return `/routes/${kind}/${suffix}` + namespaceSearch(namespace);
  return `/services/${kind}/${suffix}` + namespaceSearch(namespace);
}

export function title(resource: Resource): string {
  return resource.displayName || resource.name;
}

export function timestamp(value?: string): string {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return '—';

  return new Intl.DateTimeFormat('zh-CN', {
    dateStyle: 'short',
    timeStyle: 'short',
    hour12: false,
  }).format(date);
}

// 完整 PUT 只提交协议允许的配置，保留所有规则、匹配及引用，绝不降为列表摘要。
export function resourceSpec<K extends Kind>(kind: K, resource: Resources[K]): Spec<Resources[K]> {
  const displayName = resource.displayName;
  let result: object;
  switch (kind) {
    case 'gateways':
      result = {
        displayName,
        listeners: (resource as Gateway).listeners ?? [],
      };
      break;
    case 'backends': {
      const backend = resource as Backend;
      result = {
        displayName,
        endpoints: backend.endpoints ?? [],
        tls: backend.tls ?? null,
      };
      break;
    }
    case 'ai-backends': {
      const backend = resource as AIBackend;
      result = {
        displayName,
        backendRef: backend.backendRef,
        schema: backend.schema,
        securityPolicy: backend.securityPolicy ?? undefined,
      };
      break;
    }
    case 'mcp-backends': {
      const backend = resource as MCPBackend;
      result = {
        displayName,
        backendRef: backend.backendRef,
        path: backend.path ?? '/mcp',
        securityPolicy: backend.securityPolicy ?? undefined,
      };
      break;
    }
    case 'http-routes': {
      const route = resource as HTTPRoute;
      result = {
        displayName,
        parentRefs: route.parentRefs ?? [],
        rules: route.rules ?? [],
      };
      break;
    }
    case 'model-routes': {
      const route = resource as ModelRoute;
      result = {
        displayName,
        parentRefs: route.parentRefs ?? [],
        rules: route.rules ?? [],
        authentication: {
          mode: isModelRouteAuthRequired(route)
            ? 'CLIENT_AUTH_MODE_REQUIRED'
            : 'CLIENT_AUTH_MODE_NONE',
          grants: (route.authentication?.grants ?? []).map((grant) => ({
            consumerName: grant.consumerName,
            models: grant.models ?? [],
          })),
        },
      };
      break;
    }
    case 'mcp-routes': {
      const route = resource as MCPRoute;
      result = {
        displayName,
        parentRefs: route.parentRefs ?? [],
        path: route.path,
        backendRefs: mcpBackendRefsSpec(route.backendRefs),
        authentication: mcpRouteAuthenticationSpec(route),
      };
      break;
    }
  }

  return structuredClone(result) as Spec<Resources[K]>;
}

export function newSpec(kind: Kind): ResourceSpec {
  const displayName = '';
  switch (kind) {
    case 'gateways':
      return {
        displayName,
        listeners: [
          {
            name: 'http',
            protocol: 'LISTENER_PROTOCOL_HTTP',
            port: 8080,
            hostname: '',
          },
        ],
      } as Spec<Gateway>;
    case 'backends':
      return {
        displayName,
        endpoints: [{ address: '', port: 8080, weight: 1 }],
        tls: null,
      } as Spec<Backend>;
    case 'ai-backends':
      return {
        displayName,
        backendRef: { name: '' },
        schema: { name: 'OpenAI', prefix: '/v1' },
      } as Spec<AIBackend>;
    case 'mcp-backends':
      return {
        displayName,
        backendRef: { name: '' },
        path: '/mcp',
      } as Spec<MCPBackend>;
    case 'http-routes':
      return {
        displayName,
        parentRefs: [{ name: '' }],
        rules: [
          {
            matches: [{ path: { type: 'PATH_MATCH_TYPE_PREFIX', value: '/' } }],
            backendRefs: [{ name: '' }],
          },
        ],
      } as Spec<HTTPRoute>;
    case 'model-routes':
      return {
        displayName,
        authentication: { mode: 'CLIENT_AUTH_MODE_NONE' },
        parentRefs: [{ name: '' }],
        rules: [
          {
            matches: [
              {
                headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: '' }],
              },
            ],
            backendRefs: [{ name: '' }],
          },
        ],
      } as Spec<ModelRoute>;
    case 'mcp-routes':
      return {
        displayName,
        parentRefs: [{ name: '' }],
        path: '/mcp',
        backendRefs: [{ name: '', toolPrefix: '' }],
        authentication: { mode: 'CLIENT_AUTH_MODE_NONE', grants: [] },
      } as Spec<MCPRoute>;
  }
}
