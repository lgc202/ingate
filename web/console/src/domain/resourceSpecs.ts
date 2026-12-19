import type {
  AIBackend,
  Backend,
  Gateway,
  HTTPRoute,
  Kind,
  MCPBackend,
  MCPRoute,
  MCPRouteAuthentication,
  MCPTarget,
  ModelRoute,
  RateLimitConfig,
  ResourceSpec,
  Resources,
  Spec,
} from './resourceTypes';

export function rateLimitSpec(rateLimit?: RateLimitConfig | null): RateLimitConfig | undefined {
  if (!rateLimit) return undefined;
  return {
    failureMode: rateLimit.failureMode || 'fail_open',
    rules: rateLimit.rules,
  };
}

export function mcpTargetsSpec(targets: MCPTarget[] = []): MCPTarget[] {
  return targets.map(({ backend, toolPrefix, tools }) => ({
    backend,
    toolPrefix: toolPrefix ?? '',
    ...(tools?.length ? { tools: [...tools] } : {}),
  }));
}

export function mcpRouteAuthenticationSpec(
  route: Pick<MCPRoute, 'authentication'>,
): MCPRouteAuthentication {
  const required = route.authentication?.mode === 'required';
  return {
    mode: required ? 'required' : 'none',
    grants: required
      ? (route.authentication?.grants ?? []).map(({ consumer, tools }) =>
          tools?.length ? { consumer, tools } : { consumer },
        )
      : [],
  };
}

// 完整 PUT 只提交协议允许的配置，保留所有规则、匹配、插件及引用。
export function resourceSpec<K extends Kind>(kind: K, resource: Resources[K]): Spec<Resources[K]> {
  const displayName = resource.displayName;
  let result: object;
  switch (kind) {
    case 'gateways': {
      const gateway = resource as Gateway;
      result = {
        displayName,
        listeners: gateway.listeners ?? [],
        ...(gateway.plugins?.length ? { plugins: gateway.plugins } : {}),
      };
      break;
    }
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
        provider: backend.provider || 'openai',
        basePath: backend.basePath ?? '',
        endpoints: backend.endpoints ?? [],
        tls: backend.tls ?? null,
        auth: backend.auth ?? undefined,
      };
      break;
    }
    case 'mcp-backends': {
      const backend = resource as MCPBackend;
      result = {
        displayName,
        path: backend.path ?? '/mcp',
        endpoints: backend.endpoints ?? [],
        tls: backend.tls ?? null,
        auth: backend.auth ?? undefined,
      };
      break;
    }
    case 'http-routes': {
      const route = resource as HTTPRoute;
      result = {
        displayName,
        gatewayRefs: route.gatewayRefs ?? [],
        rules: route.rules ?? [],
        rateLimit: rateLimitSpec(route.rateLimit),
        ...(route.plugins?.length ? { plugins: route.plugins } : {}),
      };
      break;
    }
    case 'model-routes': {
      const route = resource as ModelRoute;
      result = {
        displayName,
        gatewayRefs: route.gatewayRefs ?? [],
        rules: route.rules ?? [],
        authentication: {
          mode: route.authentication?.mode === 'required' ? 'required' : 'none',
          grants: (route.authentication?.grants ?? []).map((grant) => ({
            consumer: grant.consumer,
            models: grant.models ?? [],
          })),
        },
        rateLimit: rateLimitSpec(route.rateLimit),
        ...(route.plugins?.length ? { plugins: route.plugins } : {}),
      };
      break;
    }
    case 'mcp-routes': {
      const route = resource as MCPRoute;
      result = {
        displayName,
        gatewayRefs: route.gatewayRefs ?? [],
        path: route.path,
        targets: mcpTargetsSpec(route.targets),
        authentication: mcpRouteAuthenticationSpec(route),
        rateLimit: rateLimitSpec(route.rateLimit),
        ...(route.plugins?.length ? { plugins: route.plugins } : {}),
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
            protocol: 'http',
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
        provider: 'openai',
        basePath: '/v1',
        endpoints: [{ address: '', port: 443, weight: 1 }],
        tls: null,
      } as Spec<AIBackend>;
    case 'mcp-backends':
      return {
        displayName,
        path: '/mcp',
        endpoints: [{ address: '', port: 443, weight: 1 }],
        tls: null,
      } as Spec<MCPBackend>;
    case 'http-routes':
      return {
        displayName,
        gatewayRefs: [{ gateway: '' }],
        rules: [
          {
            matches: [{ path: { type: 'prefix', value: '/' } }],
            targets: [{ backend: '', weight: 1 }],
          },
        ],
      } as Spec<HTTPRoute>;
    case 'model-routes':
      return {
        displayName,
        authentication: { mode: 'none' },
        gatewayRefs: [{ gateway: '' }],
        rules: [
          {
            models: [''],
            targets: [{ backend: '', weight: 1, priority: 0 }],
          },
        ],
      } as Spec<ModelRoute>;
    case 'mcp-routes':
      return {
        displayName,
        gatewayRefs: [{ gateway: '' }],
        path: '/mcp',
        targets: [{ backend: '', toolPrefix: '' }],
        authentication: { mode: 'none', grants: [] },
      } as Spec<MCPRoute>;
  }
}
