// 对应 internal/controlplane/api 的 V2 原生 JSON 契约。
export interface Resource {
  name: string;
  namespace: string;
  displayName: string;
  version: number;
  createdAt?: string;
  updatedAt?: string;
}

export type PluginRuntime = 'ext_proc' | 'wasm';

export interface PluginBinding {
  name: string;
  runtime?: PluginRuntime;
  enabled: boolean;
  config?: unknown;
}

export interface ListenerTLS {
  credential: string;
}

export interface Listener {
  name: string;
  protocol: 'http' | 'https';
  tls?: ListenerTLS | null;
  port: number;
  hostname?: string;
}

export interface Gateway extends Resource {
  listeners?: Listener[];
  plugins?: PluginBinding[];
}

export interface Endpoint {
  address: string;
  port: number;
  weight: number;
}

export interface UpstreamTLS {
  sni?: string;
  caCredential?: string;
  insecureSkipVerify?: boolean;
}

export interface UpstreamAuth {
  type?: 'api_key';
  credential?: string;
  inlineApiKey?: string;
  header?: string;
  prefix?: string;
}

export interface Backend extends Resource {
  endpoints?: Endpoint[];
  tls?: UpstreamTLS | null;
}

export type AIProvider = 'openai' | 'anthropic';

export interface AIBackend extends Resource {
  provider: AIProvider;
  basePath?: string;
  endpoints?: Endpoint[];
  tls?: UpstreamTLS | null;
  auth?: UpstreamAuth | null;
}

export interface MCPBackend extends Resource {
  path?: string;
  endpoints?: Endpoint[];
  tls?: UpstreamTLS | null;
  auth?: UpstreamAuth | null;
}

export interface GatewayRef {
  gateway: string;
  listener?: string;
}

export interface HTTPMatch {
  path?: {
    type?: 'exact' | 'prefix';
    value?: string;
  };
}

export interface HTTPTarget {
  backend: string;
  weight?: number;
}

export interface HTTPRule {
  name?: string;
  matches?: HTTPMatch[];
  targets?: HTTPTarget[];
}

export type FailureMode = 'fail_open' | 'fail_closed';
export type RateLimitMetric = 'requests' | 'tokens';
export type RateLimitWindow = 'second' | 'minute' | 'day';

export interface RateLimitRule {
  name: string;
  metric: RateLimitMetric;
  window: RateLimitWindow;
  limit: number;
}

export interface RateLimitConfig {
  failureMode?: FailureMode;
  rules: RateLimitRule[];
}

export const rateLimitFailureModes: Record<FailureMode, string> = {
  fail_open: 'fail_open · 放行',
  fail_closed: 'fail_closed · 拒绝',
};

export const rateLimitWindows: Record<RateLimitWindow, string> = {
  second: '秒',
  minute: '分钟',
  day: '天',
};

export function describeRateLimitRule(rule: RateLimitRule): { label: string; unit: string } {
  const windowLabel = rateLimitWindows[rule.window];
  if (rule.metric === 'tokens') {
    return {
      label: rule.window === 'day' ? '每日 Token 上限' : '每分钟 Token 上限',
      unit: `Token / ${windowLabel}`,
    };
  }

  return {
    label: rule.window === 'second' ? '每秒请求数（RPS）' : '每分钟请求数（RPM）',
    unit: `次 / ${windowLabel}`,
  };
}

export interface HTTPRoute extends Resource {
  gatewayRefs?: GatewayRef[];
  rules?: HTTPRule[];
  rateLimit?: RateLimitConfig | null;
  plugins?: PluginBinding[];
}

export interface ModelTarget {
  backend: string;
  modelOverride?: string;
  weight?: number;
  priority?: number;
}

export interface ModelRule {
  name?: string;
  models?: string[];
  targets?: ModelTarget[];
}

export type ClientAuthMode = 'none' | 'required';

export interface ModelRouteGrant {
  consumer: string;
  models?: string[];
}

export interface ModelRouteAuthentication {
  mode?: ClientAuthMode;
  grants?: ModelRouteGrant[];
}

export interface ModelRoute extends Resource {
  gatewayRefs?: GatewayRef[];
  rules?: ModelRule[];
  authentication?: ModelRouteAuthentication | null;
  rateLimit?: RateLimitConfig | null;
  plugins?: PluginBinding[];
}

export interface MCPTarget {
  backend: string;
  toolPrefix: string;
  tools?: string[];
}

export interface MCPRouteGrant {
  consumer: string;
  tools?: string[];
}

export interface MCPRouteAuthentication {
  mode?: ClientAuthMode;
  grants?: MCPRouteGrant[];
}

export interface MCPRoute extends Resource {
  gatewayRefs?: GatewayRef[];
  path?: string;
  targets?: MCPTarget[];
  authentication?: MCPRouteAuthentication | null;
  rateLimit?: RateLimitConfig | null;
  plugins?: PluginBinding[];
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
  ? Omit<T, keyof Resource> & { displayName: string; name?: string }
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
