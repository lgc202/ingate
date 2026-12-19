import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import {
  listResources,
  listMCPRoutes,
  listUpstreamServices,
  getResource,
  saveResource,
  deleteResource,
  discoverAIBackendModels,
  discoverMCPBackendTools,
} from './resources';
import { APIError, errorMessage } from './client';
import {
  resourceSpec,
  type HTTPRoute,
  type MCPRoute,
  type UpstreamAuth,
} from '../domain/resources';

afterEach(() => vi.unstubAllGlobals());

const gateway = {
  name: 'edge',
  namespace: 'team-a',
  displayName: '入口',
  version: 7,
  listeners: [],
};

test('分页查询发送统一 page/pageSize/q/gateway/backend 参数', async () => {
  const fetch = mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(options.credentials, 'same-origin');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    assert.equal(new Headers(options.headers).get('X-Ingate-Browser'), '1');
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/http-routes');
    assert.equal(parsed.searchParams.get('q'), '订单%');
    assert.equal(parsed.searchParams.get('gateway'), 'edge');
    assert.equal(parsed.searchParams.get('backend'), 'orders-svc');
    assert.equal(parsed.searchParams.get('page'), '2');
    assert.equal(parsed.searchParams.get('pageSize'), '20');
    return Response.json({ items: [], total: 32, page: 2, pageSize: 20 });
  });

  const page = await listResources('team-a', 'http-routes', {
    page: 2,
    pageSize: 20,
    q: '订单%',
    gateway: 'edge',
    backend: 'orders-svc',
  });

  assert.equal(page.total, 32);
  assert.deepEqual(page.items, []);
  assert.equal(fetch.mock.calls.length, 1);
});

test('非路由资源不附加 gateway 或 backend 筛选参数', async () => {
  mockFetch(async (url: string) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/gateways');
    assert.equal(parsed.searchParams.has('gateway'), false);
    assert.equal(parsed.searchParams.has('backend'), false);
    return Response.json({ items: [], total: 0, page: 1, pageSize: 20 });
  });

  const page = await listResources('team-a', 'gateways', {
    page: 1,
    pageSize: 20,
    gateway: 'edge',
    backend: 'orders-svc',
  });
  assert.equal(page.total, 0);
});

const auth: UpstreamAuth = {
  type: 'api_key',
  credential: 'c-1',
  header: 'x-api-key',
  prefix: '',
};

for (const kind of ['ai-backends', 'mcp-backends'] as const) {
  test(kind + ' 列表、详情和保存遵循自包含 V2 上游服务契约', async () => {
    const configuration = {
      displayName: '上游服务',
      endpoints: [{ address: 'api.example.com', port: 443, weight: 1 }],
      tls: { sni: 'api.example.com' },
      ...(kind === 'ai-backends'
        ? { provider: 'openai' as const, basePath: '/v1' }
        : { path: '/mcp/%2F/' }),
      auth,
    };
    const backend = {
      ...configuration,
      namespace: 'team-a',
      name: 'upstream-1',
      version: 3,
    };
    const collection = '/api/admin/v1/namespaces/team-a/' + kind;
    const path = collection + '/upstream-1';
    const fetch = mockFetch(async (url: string, options: RequestInit) => {
      if (options.method === 'PUT') {
        assert.equal(url, path);
        assert.deepEqual(JSON.parse(options.body as string), {
          ...configuration,
          version: 3,
        });
        return Response.json(backend);
      }
      if (options.method === 'POST') {
        assert.equal(url, collection);
        assert.deepEqual(JSON.parse(options.body as string), configuration);
        return Response.json(backend);
      }
      if (url === path) return Response.json(backend);

      assert.equal(url, collection + '?page=1&pageSize=20');
      return Response.json({ items: [backend], total: 1, page: 1, pageSize: 20 });
    });

    const list = await listResources('team-a', kind, {
      page: 1,
      pageSize: 20,
    });
    assert.deepEqual(list, { items: [backend], total: 1, page: 1, pageSize: 20 });
    const detail = await getResource('team-a', kind, 'upstream-1');
    assert.deepEqual(detail, backend);
    const spec = resourceSpec(kind, detail);
    await saveResource('team-a', kind, spec, detail);
    await saveResource('team-a', kind, spec);
    assert.equal(fetch.mock.calls.length, 4);
  });
}

test('listUpstreamServices 跨页读取 MCP 服务列表', async () => {
  const pages: string[] = [];
  mockFetch(async (url: string) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/mcp-backends');
    const page = parsed.searchParams.get('page')!;
    pages.push(page);
    return Response.json({
      items: [{ name: 'mcp-' + page, auth }],
      total: 201,
      page: Number(page),
      pageSize: 200,
    });
  });

  const backends = await listUpstreamServices(
    'team-a',
    'mcp-backends',
    new AbortController().signal,
  );
  assert.deepEqual(pages, ['1', '2']);
  assert.deepEqual(
    backends.map((backend) => [backend.name, backend.auth]),
    [
      ['mcp-1', auth],
      ['mcp-2', auth],
    ],
  );
});

test('更新使用数字版本，创建不强制传递 name', async () => {
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    bodies.push(JSON.parse(options.body as string));
    return Response.json(gateway);
  });

  await saveResource('team-a', 'gateways', { displayName: '新名称', listeners: [] }, gateway);
  await saveResource('team-a', 'gateways', {
    displayName: '新入口',
    listeners: [],
  });

  assert.equal(bodies[0].version, 7);
  assert.equal(bodies[0].name, undefined);
  assert.equal(bodies[1].name, undefined);
  assert.equal(bodies[1].namespace, undefined);
});

test('MCP 路由整条路由授权提交省略 tools，指定工具授权保留 tools', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: 7,
    targets: [{ backend: 'docs', toolPrefix: 'docs' }],
    authentication: {
      mode: 'required',
      grants: [
        { consumer: 'whole-route-caller', tools: [] },
        { consumer: 'scoped-caller', tools: ['docs__search'] },
      ],
    },
  };
  const payloads: MCPRoute['authentication'][] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json(route);
  });

  await saveResource('team-a', 'mcp-routes', resourceSpec('mcp-routes', route), route);

  assert.deepEqual(payloads, [
    {
      mode: 'required',
      grants: [
        { consumer: 'whole-route-caller' },
        { consumer: 'scoped-caller', tools: ['docs__search'] },
      ],
    },
  ]);
});

test('MCP 路由仅在提交公开访问时清空授权名单', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: 7,
    targets: [{ backend: 'docs', toolPrefix: 'docs' }],
    authentication: {
      mode: 'required',
      grants: [{ consumer: 'caller', tools: ['docs__search'] }],
    },
  };
  const draft = resourceSpec('mcp-routes', route);
  const payloads: MCPRoute['authentication'][] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json(route);
  });

  assert.ok(draft.authentication);
  await saveResource('team-a', 'mcp-routes', draft, route);
  draft.authentication.mode = 'none';
  await saveResource('team-a', 'mcp-routes', draft, route);

  assert.deepEqual(payloads, [route.authentication, { mode: 'none', grants: [] }]);
  assert.deepEqual(draft.authentication.grants, [{ consumer: 'caller', tools: ['docs__search'] }]);
});

test('创建和编辑 MCP 路由保留有序目标并省略空白名单', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: 7,
    targets: [
      { backend: 'github', toolPrefix: 'git', tools: ['search', 'repo.list'] },
      { backend: 'docs', toolPrefix: 'docs', tools: [] },
    ],
  };
  const payloads: MCPRoute[] = [];
  const fetch = mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string));
    return Response.json(route);
  });

  await saveResource('team-a', 'mcp-routes', {
    displayName: '文档',
    targets: [{ backend: 'docs', toolPrefix: 'docs', tools: [] }],
  });
  await saveResource('team-a', 'mcp-routes', resourceSpec('mcp-routes', route), route);

  assert.equal(fetch.mock.calls.length, 2);
  assert.deepEqual(
    payloads.map(({ targets }) => targets),
    [
      [{ backend: 'docs', toolPrefix: 'docs' }],
      [
        { backend: 'github', toolPrefix: 'git', tools: ['search', 'repo.list'] },
        { backend: 'docs', toolPrefix: 'docs' },
      ],
    ],
  );
  assert.equal(payloads[1].version, 7);
});

test('版本冲突只返回错误，不隐式覆盖或自动重试', async () => {
  const fetch = mockFetch(async () =>
    Response.json({ reason: 'CONFLICT', message: 'changed' }, { status: 409 }),
  );

  await assert.rejects(
    saveResource('team-a', 'gateways', { displayName: 'x', listeners: [] }, gateway),
    (error) => error instanceof APIError && error.status === 409,
  );

  assert.equal(fetch.mock.calls.length, 1);
});

test('Delete 处理 204 No Content 且不附加请求体', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/gateways/edge');
    assert.equal(options.method, 'DELETE');
    assert.equal(options.body, undefined);
    return new Response(null, { status: 204 });
  });

  await deleteResource('team-a', 'gateways', 'edge');
});

test('拒绝非法 total 值，不展示错误总数', async () => {
  mockFetch(async () => Response.json({ items: [], total: -1 }));

  await assert.rejects(
    listResources('team-a', 'gateways', { page: 1, pageSize: 20 }),
    /无效的分页数据/,
  );
});

test('传输中断不重试写入，并提示先确认结果', async () => {
  const fetch = mockFetch(async () => {
    throw new TypeError('network failed');
  });

  await assert.rejects(
    saveResource('team-a', 'gateways', { displayName: 'x', listeners: [] }),
    (error) =>
      error instanceof APIError &&
      error.reason === 'NETWORK_ERROR' &&
      error.message.includes('避免重复提交'),
  );

  assert.equal(fetch.mock.calls.length, 1);
});

test('discoverAIBackendModels 调用探测端点并返回模型项', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/ai-backends/ai-deepseek/discover-models');
    assert.equal(options.method, 'POST');
    assert.equal(new Headers(options.headers).get('X-Ingate-Browser'), '1');
    return Response.json({
      models: [
        { id: 'deepseek-chat', ownedBy: 'deepseek' },
        { id: 'deepseek-reasoner', ownedBy: 'deepseek' },
      ],
    });
  });

  const models = await discoverAIBackendModels('team-a', 'ai-deepseek');
  assert.deepEqual(models, [
    { id: 'deepseek-chat', ownedBy: 'deepseek' },
    { id: 'deepseek-reasoner', ownedBy: 'deepseek' },
  ]);
});

test('listMCPRoutes 跨页读取命名空间内全部 MCP 路由', async () => {
  const pages: string[] = [];
  mockFetch(async (url: string) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/mcp-routes');
    assert.equal(parsed.searchParams.get('pageSize'), '200');
    const page = parsed.searchParams.get('page')!;
    pages.push(page);
    return Response.json({
      items: [
        {
          name: `mcp-${page}`,
          namespace: 'team-a',
          displayName: `MCP ${page}`,
          version: 1,
        },
      ],
      total: 201,
      page: Number(page),
      pageSize: 200,
    });
  });

  const routes = await listMCPRoutes('team-a', new AbortController().signal);
  assert.deepEqual(pages, ['1', '2']);
  assert.deepEqual(
    routes.map((route) => route.name),
    ['mcp-1', 'mcp-2'],
  );
});

test('MCP 工具发现提交空请求体', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/mcp-backends/docs/discover-tools');
    assert.equal(options.method, 'POST');
    assert.equal(options.body, '{}');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    assert.ok(options.signal);
    return Response.json({ toolNames: ['search', 'read'] });
  });

  assert.deepEqual(await discoverMCPBackendTools('team-a', 'docs', new AbortController().signal), [
    'search',
    'read',
  ]);
});

test('MCP 工具发现将省略的目录解析为空列表', async () => {
  mockFetch(async () => Response.json({}));

  assert.deepEqual(await discoverMCPBackendTools('team-a', 'docs'), []);
});

test('HTTPRoute PUT 保留限流与插件配置并在禁用时省略限流字段', async () => {
  const route: HTTPRoute = {
    ...gateway,
    plugins: [{ name: 'ip-blocklist', runtime: 'ext_proc', enabled: true }],
    rateLimit: {
      failureMode: 'fail_closed',
      rules: [
        {
          name: 'minute',
          metric: 'requests',
          window: 'minute',
          limit: 600,
        },
        {
          name: 'burst',
          metric: 'requests',
          window: 'second',
          limit: 25,
        },
      ],
    },
  };
  const fetch = mockFetch(() => Response.json(route));
  const spec = resourceSpec('http-routes', route);

  await saveResource('team-a', 'http-routes', spec, route);
  await saveResource('team-a', 'http-routes', { ...spec, rateLimit: undefined }, route);

  const [configured, disabled] = fetch.mock.calls.map(([, options]) => {
    assert.equal(options.method, 'PUT');
    return JSON.parse(String(options.body));
  });
  assert.deepEqual(configured.rateLimit, route.rateLimit);
  assert.deepEqual(configured.plugins, route.plugins);
  assert.equal('rateLimit' in disabled, false);
});

test('ModelRoute 与 MCPRoute PUT 保留限流配置并在禁用时省略字段', async () => {
  const rateLimit = {
    failureMode: 'fail_closed' as const,
    rules: [
      {
        name: 'rpm',
        metric: 'requests' as const,
        window: 'minute' as const,
        limit: 60,
      },
    ],
  };
  const modelRoute = { ...gateway, rateLimit };
  const mcpRoute = { ...gateway, path: '/mcp', rateLimit };
  const fetch = mockFetch(() => Response.json(modelRoute));

  const modelSpec = resourceSpec('model-routes', modelRoute);
  await saveResource('team-a', 'model-routes', modelSpec, modelRoute);
  await saveResource('team-a', 'model-routes', { ...modelSpec, rateLimit: undefined }, modelRoute);

  const mcpSpec = resourceSpec('mcp-routes', mcpRoute);
  await saveResource('team-a', 'mcp-routes', mcpSpec, mcpRoute);
  await saveResource('team-a', 'mcp-routes', { ...mcpSpec, rateLimit: undefined }, mcpRoute);

  const payloads = fetch.mock.calls.map(([, options]) => JSON.parse(String(options.body)));
  assert.deepEqual(payloads[0].rateLimit, rateLimit);
  assert.equal('rateLimit' in payloads[1], false);
  assert.deepEqual(payloads[2].rateLimit, rateLimit);
  assert.equal('rateLimit' in payloads[3], false);
});

test('errorMessage 按 reason 与 metadata.resource 映射本地化文案', () => {
  assert.match(
    errorMessage(
      new APIError(409, 'CONFLICT', 'gateway version conflict', { resource: 'gateway' }),
    ),
    /网关版本已变化/,
  );
  assert.equal(
    errorMessage(new APIError(404, 'NOT_FOUND', 'gateway not found', { resource: 'gateway' })),
    '网关不存在。',
  );
  assert.equal(
    errorMessage(
      new APIError(409, 'ALREADY_EXISTS', 'namespace already exists', { resource: 'namespace' }),
    ),
    '命名空间已存在。',
  );
  assert.equal(
    errorMessage(new APIError(401, 'AUTH_INVALID_CREDENTIALS', 'invalid username or password')),
    '用户名或密码错误。',
  );
});

test('只读模型发现端点网络失败时不会误报为写入未确认', async () => {
  mockFetch(async () => {
    throw new TypeError('network failed');
  });

  await assert.rejects(
    discoverAIBackendModels('team-a', 'ai-deepseek'),
    (error) =>
      error instanceof APIError &&
      error.reason === 'NETWORK_ERROR' &&
      !error.message.includes('避免重复提交'),
  );
});
