// 对应 internal/adminapi/httpapi 的 JSON 契约；版本、int64 和稳定名称保持字符串。
export interface Resource {
  name: string;
  namespace: string;
  displayName: string;
  version: string;
  createTime?: string;
}

export interface Listener {
  name: string;
  protocol: 'HTTP' | 'HTTPS';
  tls?: { certificateRefs: { name: string }[] };
  port: number;
  hostname?: string;
}

export interface Gateway extends Resource {
  listeners?: Listener[];
}

export interface Endpoint {
  address: string;
  port: number;
  weight: number;
}

interface BackendTLS {
  sni: string;
  wellKnownCaCertificates: 'System';
}

export interface Backend extends Resource {
  endpoints?: Endpoint[];
  tls?: BackendTLS | null;
}

interface BackendRef {
  name: string;
}

interface APISchema {
  name?: string;
  prefix?: string;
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

export interface AIBackend extends Resource {
  backendRef?: BackendRef;
  schema?: APISchema;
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

export interface ParentRef {
  name: string;
  sectionName?: string;
}

export interface HTTPMatch {
  path?: {
    type?: 'Exact' | 'PathPrefix';
    value?: string;
  };
}

export interface HTTPRule {
  name?: string;
  matches?: HTTPMatch[];
  backendRefs?: BackendRef[];
}

export type RateLimitFailureMode = 'FailOpen' | 'FailClosed';
export type RateLimitMetric = 'Requests' | 'Tokens';
export type RateLimitWindow = 'Second' | 'Minute' | 'Day';

export interface RateLimitRule {
  name: string;
  metric: RateLimitMetric;
  window: RateLimitWindow;
  limit: number;
}

export interface RateLimitConfig {
  failureMode?: RateLimitFailureMode;
  rules: RateLimitRule[];
}

export const rateLimitFailureModes: Record<RateLimitFailureMode, string> = {
  FailOpen: 'FailOpen · 放行',
  FailClosed: 'FailClosed · 拒绝',
};

export const rateLimitWindows: Record<RateLimitWindow, string> = {
  Second: '秒',
  Minute: '分钟',
  Day: '天',
};

export function describeRateLimitRule(rule: RateLimitRule): { label: string; unit: string } {
  const windowLabel = rateLimitWindows[rule.window];
  if (rule.metric === 'Tokens') {
    return {
      label: rule.window === 'Day' ? '每日 Token 上限' : '每分钟 Token 上限',
      unit: `Token / ${windowLabel}`,
    };
  }

  return {
    label: rule.window === 'Second' ? '每秒请求数（RPS）' : '每分钟请求数（RPM）',
    unit: `次 / ${windowLabel}`,
  };
}

export interface HTTPRoute extends Resource {
  parentRefs?: ParentRef[];
  rules?: HTTPRule[];
  rateLimit?: RateLimitConfig | null;
}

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

type ClientAuthMode = 'None' | 'Required';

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
  rateLimit?: RateLimitConfig | null;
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
  rateLimit?: RateLimitConfig | null;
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
