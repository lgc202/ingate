import type {
  AIBackend,
  Backend,
  Gateway,
  HTTPRoute,
  Kind,
  MCPBackend,
  MCPBackendReference,
  MCPRoute,
  MCPRouteAuthentication,
  ModelRoute,
  RateLimitConfig,
  ResourceSpec,
  Resources,
  Spec,
} from './resourceTypes';

export function rateLimitSpec(rateLimit?: RateLimitConfig | null): RateLimitConfig | undefined {
  if (!rateLimit) return undefined;
  return {
    failureMode: rateLimit.failureMode || 'RATE_LIMIT_FAILURE_MODE_FAIL_OPEN',
    rules: rateLimit.rules,
  };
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
  const required = route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED';
  return {
    mode: required ? 'CLIENT_AUTH_MODE_REQUIRED' : 'CLIENT_AUTH_MODE_NONE',
    grants: required
      ? (route.authentication?.grants ?? []).map(({ consumerName, tools }) =>
          tools?.length ? { consumerName, tools } : { consumerName },
        )
      : [],
  };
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
        rateLimit: rateLimitSpec(route.rateLimit),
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
          mode:
            route.authentication?.mode === 'CLIENT_AUTH_MODE_REQUIRED'
              ? 'CLIENT_AUTH_MODE_REQUIRED'
              : 'CLIENT_AUTH_MODE_NONE',
          grants: (route.authentication?.grants ?? []).map((grant) => ({
            consumerName: grant.consumerName,
            models: grant.models ?? [],
          })),
        },
        rateLimit: rateLimitSpec(route.rateLimit),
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
        rateLimit: rateLimitSpec(route.rateLimit),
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
