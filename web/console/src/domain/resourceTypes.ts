import type { AIBackendJson } from '../api/generated/admin/v1/aibackend_pb';
import type { BackendJson } from '../api/generated/admin/v1/backend_pb';
import type { GatewayJson } from '../api/generated/admin/v1/gateway_pb';
import type { HTTPRouteJson } from '../api/generated/admin/v1/httproute_pb';
import type { MCPBackendJson } from '../api/generated/admin/v1/mcpbackend_pb';
import type { MCPRouteJson } from '../api/generated/admin/v1/mcproute_pb';
import type { ModelRouteJson } from '../api/generated/admin/v1/modelroute_pb';

// 对应 api/admin/v1 的 ProtoJSON 契约；版本、int64 和稳定名称不转为数字。
export type Resource = Required<
  Pick<GatewayJson, 'name' | 'namespace' | 'displayName' | 'version'>
> &
  Pick<GatewayJson, 'createTime'>;

export interface Listener {
  name: string;
  protocol: 'LISTENER_PROTOCOL_HTTP' | 'LISTENER_PROTOCOL_HTTPS';
  tls?: { certificateRefs: { name: string }[] };
  port: number;
  hostname?: string;
}

export type Gateway = Resource &
  Omit<GatewayJson, keyof Resource | 'listeners'> & {
    listeners?: Listener[];
  };

export interface Endpoint {
  address: string;
  port: number;
  weight: number;
}

interface BackendTLS {
  sni: string;
  wellKnownCaCertificates: 'System';
}

export type Backend = Resource &
  Omit<BackendJson, keyof Resource | 'endpoints' | 'tls'> & {
    endpoints?: Endpoint[];
    tls?: BackendTLS | null;
  };

interface BackendRef {
  name: string;
}

interface UpstreamAPIKeyAuth {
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

export type AIBackend = Resource &
  Omit<AIBackendJson, keyof Resource | 'backend' | 'credentialSummary' | 'securityPolicy'> & {
    securityPolicy?: UpstreamSecurityPolicy | null;
    backend?: Backend | null;
    credentialSummary?: UpstreamCredentialSummary | null;
  };

export type MCPBackend = Resource &
  Omit<MCPBackendJson, keyof Resource | 'backend' | 'credentialSummary' | 'securityPolicy'> & {
    securityPolicy?: UpstreamSecurityPolicy | null;
    backend?: Backend | null;
    credentialSummary?: UpstreamCredentialSummary | null;
  };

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
export type RateLimitMetric = 'RATE_LIMIT_METRIC_REQUESTS' | 'RATE_LIMIT_METRIC_TOKENS';
export type RateLimitWindow =
  | 'RATE_LIMIT_WINDOW_SECOND'
  | 'RATE_LIMIT_WINDOW_MINUTE'
  | 'RATE_LIMIT_WINDOW_DAY';

export interface RateLimitRule {
  name: string;
  metric: RateLimitMetric;
  window: RateLimitWindow;
  limit: string;
}

export interface RateLimitConfig {
  failureMode?: RateLimitFailureMode;
  rules: RateLimitRule[];
}

export const rateLimitFailureModes: Record<RateLimitFailureMode, string> = {
  RATE_LIMIT_FAILURE_MODE_FAIL_OPEN: 'FailOpen · 放行',
  RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED: 'FailClosed · 拒绝',
};

export const rateLimitWindows: Record<RateLimitWindow, string> = {
  RATE_LIMIT_WINDOW_SECOND: '秒',
  RATE_LIMIT_WINDOW_MINUTE: '分钟',
  RATE_LIMIT_WINDOW_DAY: '天',
};

export function describeRateLimitRule(rule: RateLimitRule): { label: string; unit: string } {
  const windowLabel = rateLimitWindows[rule.window];
  if (rule.metric === 'RATE_LIMIT_METRIC_TOKENS') {
    return {
      label: rule.window === 'RATE_LIMIT_WINDOW_DAY' ? '每日 Token 上限' : '每分钟 Token 上限',
      unit: `Token / ${windowLabel}`,
    };
  }

  return {
    label: rule.window === 'RATE_LIMIT_WINDOW_SECOND' ? '每秒请求数（RPS）' : '每分钟请求数（RPM）',
    unit: `次 / ${windowLabel}`,
  };
}

export type HTTPRoute = Resource &
  Omit<HTTPRouteJson, keyof Resource | 'parentRefs' | 'rules' | 'rateLimit'> & {
    parentRefs?: ParentRef[];
    rules?: HTTPRule[];
    rateLimit?: RateLimitConfig | null;
  };

interface ModelMatch {
  headers?: { name: string; type?: string; value: string }[];
}

export interface AIBackendRef {
  name: string;
  modelNameOverride?: string;
  weight?: number;
  priority?: number;
}

export interface ModelRule {
  name?: string;
  matches?: ModelMatch[];
  backendRefs?: AIBackendRef[];
}

type ClientAuthMode =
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

export type ModelRoute = Resource &
  Omit<ModelRouteJson, keyof Resource | 'parentRefs' | 'rules' | 'authentication' | 'rateLimit'> & {
    parentRefs?: ParentRef[];
    rules?: ModelRule[];
    authentication?: ModelRouteAuthentication | null;
    rateLimit?: RateLimitConfig | null;
  };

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

export type MCPRoute = Resource &
  Omit<
    MCPRouteJson,
    keyof Resource | 'parentRefs' | 'backendRefs' | 'authentication' | 'rateLimit'
  > & {
    parentRefs?: ParentRef[];
    backendRefs?: MCPBackendReference[];
    authentication?: MCPRouteAuthentication | null;
    rateLimit?: RateLimitConfig | null;
  };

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

export function isUpstreamServiceKind(kind: string): kind is UpstreamServiceKind {
  return kind === 'ai-backends' || kind === 'mcp-backends';
}
