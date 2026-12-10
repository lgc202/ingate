import { safeFormatDate } from './datetime';

import type { AssertWire, WireContract } from '../api/wireContract';
import type {
  GatewayJson,
  CreateGatewayRequestJson,
  UpdateGatewayRequestJson,
} from '../api/generated/admin/v1/gateway_pb';
import type {
  BackendJson,
  CreateBackendRequestJson,
  UpdateBackendRequestJson,
} from '../api/generated/admin/v1/backend_pb';
import type {
  AIBackendJson,
  CreateAIBackendRequestJson,
  UpdateAIBackendRequestJson,
} from '../api/generated/admin/v1/aibackend_pb';
import type {
  MCPBackendJson,
  CreateMCPBackendRequestJson,
  UpdateMCPBackendRequestJson,
} from '../api/generated/admin/v1/mcpbackend_pb';
import type {
  HTTPRouteJson,
  CreateHTTPRouteRequestJson,
  UpdateHTTPRouteRequestJson,
} from '../api/generated/admin/v1/httproute_pb';
import type {
  ModelRouteJson,
  CreateModelRouteRequestJson,
  UpdateModelRouteRequestJson,
} from '../api/generated/admin/v1/modelroute_pb';
import type {
  MCPRouteJson,
  CreateMCPRouteRequestJson,
  UpdateMCPRouteRequestJson,
} from '../api/generated/admin/v1/mcproute_pb';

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
export type RateLimitFailureMode =
  | 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN'
  | 'RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED';
export type RateLimitWindow = 'RATE_LIMIT_WINDOW_SECOND' | 'RATE_LIMIT_WINDOW_MINUTE';
export interface HTTPRateLimitRule {
  name: string;
  metric: 'RATE_LIMIT_METRIC_REQUESTS';
  window: RateLimitWindow;
  limit: string;
}
export interface HTTPRouteRateLimit {
  failureMode?: RateLimitFailureMode;
  rules: HTTPRateLimitRule[];
}
export const rateLimitFailureModes: Record<RateLimitFailureMode, string> = {
  RATE_LIMIT_FAILURE_MODE_FAIL_OPEN: 'FailOpen · 放行',
  RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED: 'FailClosed · 拒绝',
};
export const rateLimitWindows: Record<RateLimitWindow, string> = {
  RATE_LIMIT_WINDOW_SECOND: '秒',
  RATE_LIMIT_WINDOW_MINUTE: '分钟',
};
export interface HTTPRoute extends Resource {
  parentRefs?: ParentRef[];
  rules?: HTTPRule[];
  rateLimit?: HTTPRouteRateLimit | null;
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
export type ResourceWireContract = [
  AssertWire<WireContract<Gateway, GatewayJson>>,
  AssertWire<WireContract<Backend, BackendJson>>,
  AssertWire<WireContract<AIBackend, AIBackendJson>>,
  AssertWire<WireContract<MCPBackend, MCPBackendJson>>,
  AssertWire<WireContract<HTTPRoute, HTTPRouteJson>>,
  AssertWire<WireContract<ModelRoute, ModelRouteJson>>,
  AssertWire<WireContract<MCPRoute, MCPRouteJson>>,
];

export type Kind = keyof Resources;
export type AnyResource = Resources[Kind];
export type RouteKind = 'http-routes' | 'model-routes' | 'mcp-routes';
export type ServiceKind = 'backends' | 'ai-backends' | 'mcp-backends';
export type UpstreamServiceKind = 'ai-backends' | 'mcp-backends';
export type Spec<T extends Resource> = T extends Resource
  ? Omit<T, keyof Resource | 'backend' | 'credentialSummary'> & { displayName: string }
  : never;
// Resource edits must account for every mutable field in both write requests.
type WriteWireKeys<ResourceType extends Resource, Create, Update> =
  WireContract<Spec<ResourceType> & { namespace: string }, Create> extends true
    ? WireContract<
        Spec<ResourceType> & { namespace: string; name: string; version: string },
        Update
      >
    : false;

export type ResourceWriteWireContract = [
  AssertWire<WriteWireKeys<Gateway, CreateGatewayRequestJson, UpdateGatewayRequestJson>>,
  AssertWire<WriteWireKeys<Backend, CreateBackendRequestJson, UpdateBackendRequestJson>>,
  AssertWire<WriteWireKeys<AIBackend, CreateAIBackendRequestJson, UpdateAIBackendRequestJson>>,
  AssertWire<WriteWireKeys<MCPBackend, CreateMCPBackendRequestJson, UpdateMCPBackendRequestJson>>,
  AssertWire<WriteWireKeys<HTTPRoute, CreateHTTPRouteRequestJson, UpdateHTTPRouteRequestJson>>,
  AssertWire<WriteWireKeys<ModelRoute, CreateModelRouteRequestJson, UpdateModelRouteRequestJson>>,
  AssertWire<WriteWireKeys<MCPRoute, CreateMCPRouteRequestJson, UpdateMCPRouteRequestJson>>,
];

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

export function title(resource: Resource): string {
  return resource.displayName || resource.name;
}

const resourceTime = new Intl.DateTimeFormat('zh-CN', {
  dateStyle: 'short',
  timeStyle: 'short',
  hour12: false,
});

export function timestamp(value?: string): string {
  return safeFormatDate(resourceTime, value);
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
        rateLimit: route.rateLimit
          ? {
              failureMode: route.rateLimit.failureMode || 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN',
              rules: route.rateLimit.rules,
            }
          : undefined,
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
