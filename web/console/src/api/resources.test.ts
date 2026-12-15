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
  type UpstreamSecurityPolicy,
} from '../domain/resources';

afterEach(() => vi.unstubAllGlobals());

const gateway = {
  name: 'edge',
  namespace: 'team-a',
  displayName: '入口',
  version: '9007199254740993',
  listeners: [],
};

test('分页查询发送明确条件，不引入视觉稿中的未知筛选字段', async () => {
  const fetch = mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(options.credentials, 'same-origin');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    assert.equal(new Headers(options.headers).get('X-Ingate-Browser'), '1');
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/http-routes');
    assert.equal(parsed.searchParams.get('displayName'), '订单%');
    assert.equal(parsed.searchParams.get('gatewayName'), 'edge');
    assert.equal(parsed.searchParams.get('backendName'), 'orders-svc');
    assert.equal(parsed.searchParams.get('pageNum'), '2');
    assert.equal(parsed.searchParams.get('pageSize'), '20');
    assert.equal(parsed.searchParams.has('query'), false);
    return Response.json({ routes: [], totalCount: '32' });
  });

  const page = await listResources('team-a', 'http-routes', {
    pageNum: 2,
    pageSize: 20,
    displayName: '订单%',
    gatewayName: 'edge',
    backendName: 'orders-svc',
  });

  assert.equal(page.total, 32);
  assert.deepEqual(page.items, []);
  assert.equal(fetch.mock.calls.length, 1);
});

test('非路由资源不附加 gatewayName 或 backendName 筛选参数', async () => {
  mockFetch(async (url: string) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/gateways');
    assert.equal(parsed.searchParams.has('gatewayName'), false);
    assert.equal(parsed.searchParams.has('backendName'), false);
    return Response.json({ gateways: [], totalCount: '0' });
  });

  const page = await listResources('team-a', 'gateways', {
    pageNum: 1,
    pageSize: 20,
    gatewayName: 'edge',
    backendName: 'orders-svc',
    includeSummary: true,
  });
  assert.equal(page.total, 0);
});

const securityPolicy: UpstreamSecurityPolicy = {
  type: 'APIKey',
  apiKey: { secretRef: { name: 'c-1' }, header: 'X-API-Key', prefix: '' },
};

for (const kind of ['ai-backends', 'mcp-backends'] as const) {
  test(kind + ' 列表、详情和保存遵循上游服务契约', async () => {
    const configuration = {
      displayName: '上游服务',
      backendRef: { name: 'net-1' },
      ...(kind === 'ai-backends'
        ? { schema: { name: 'OpenAI' as const, prefix: '/v1' } }
        : { path: '/mcp/%2F/' }),
      securityPolicy,
    };
    const backend = {
      ...configuration,
      namespace: 'team-a',
      name: 'upstream-1',
      version: '3',
      backend: {
        namespace: 'team-a',
        name: 'net-1',
        displayName: 'Net',
        version: '2',
      },
      credentialSummary: { credentialName: 'c-1', status: 'RESOLVED' as const },
    };
    const collection = '/api/admin/v1/namespaces/team-a/' + kind;
    const path = collection + '/upstream-1';
    const fetch = mockFetch(async (url: string, options: RequestInit) => {
      if (options.method === 'PUT') {
        assert.equal(url, path);
        assert.deepEqual(JSON.parse(options.body as string), {
          ...configuration,
          version: '3',
        });
        return Response.json({ backend });
      }
      if (options.method === 'POST') {
        assert.equal(url, collection);
        assert.deepEqual(JSON.parse(options.body as string), configuration);
        return Response.json({ backend });
      }
      if (url === path + '?includeSummary=true') return Response.json({ backend });

      assert.equal(url, collection + '?pageNum=1&pageSize=20&includeSummary=true');
      return Response.json({ backends: [backend], totalCount: '1' });
    });

    const list = await listResources('team-a', kind, {
      pageNum: 1,
      pageSize: 20,
      includeSummary: true,
    });
    assert.deepEqual(list, { items: [backend], total: 1 });
    const detail = await getResource('team-a', kind, 'upstream-1', undefined, true);
    assert.deepEqual(detail, backend);
    const spec = resourceSpec(kind, detail);
    await saveResource('team-a', kind, spec, detail);
    await saveResource('team-a', kind, spec);
    assert.equal(fetch.mock.calls.length, 4);
  });
}

test('查询关联凭据时跨页读取 MCP 服务的可写配置', async () => {
  const pages: string[] = [];
  mockFetch(async (url: string) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/mcp-backends');
    assert.equal(parsed.searchParams.has('includeSummary'), false);
    const pageNum = parsed.searchParams.get('pageNum')!;
    pages.push(pageNum);
    return Response.json({
      backends: [{ name: 'mcp-' + pageNum, securityPolicy }],
      totalCount: '201',
    });
  });

  const backends = await listUpstreamServices(
    'team-a',
    'mcp-backends',
    new AbortController().signal,
  );
  assert.deepEqual(pages, ['1', '2']);
  assert.deepEqual(
    backends.map((backend) => [backend.name, backend.securityPolicy]),
    [
      ['mcp-1', securityPolicy],
      ['mcp-2', securityPolicy],
    ],
  );
});

test('更新使用字符串版本，创建不自己生成 name', async () => {
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    bodies.push(JSON.parse(options.body as string));
    return Response.json({ gateway });
  });

  await saveResource('team-a', 'gateways', { displayName: '新名称', listeners: [] }, gateway);
  await saveResource('team-a', 'gateways', {
    displayName: '新入口',
    listeners: [],
  });

  assert.equal(bodies[0].version, '9007199254740993');
  assert.equal(bodies[0].name, undefined);
  assert.equal(bodies[1].name, undefined);
  assert.equal(bodies[1].namespace, undefined);
});

test('MCP 路由整条路由授权提交省略 tools，指定工具授权保留 tools', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: '7',
    backendRefs: [{ name: 'docs', toolPrefix: 'docs' }],
    authentication: {
      mode: 'Required',
      grants: [
        { consumerName: 'whole-route-caller', tools: [] },
        { consumerName: 'scoped-caller', tools: ['docs__search'] },
      ],
    },
  };
  const payloads: MCPRoute['authentication'][] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json({ route });
  });

  await saveResource('team-a', 'mcp-routes', resourceSpec('mcp-routes', route), route);

  assert.deepEqual(payloads, [
    {
      mode: 'Required',
      grants: [
        { consumerName: 'whole-route-caller' },
        { consumerName: 'scoped-caller', tools: ['docs__search'] },
      ],
    },
  ]);
});

test('MCP 路由仅在提交公开访问时清空授权名单', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: '7',
    backendRefs: [{ name: 'docs', toolPrefix: 'docs' }],
    authentication: {
      mode: 'Required',
      grants: [{ consumerName: 'caller', tools: ['docs__search'] }],
    },
  };
  const draft = resourceSpec('mcp-routes', route);
  const payloads: MCPRoute['authentication'][] = [];
  mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json({ route });
  });

  assert.ok(draft.authentication);
  await saveResource('team-a', 'mcp-routes', draft, route);
  draft.authentication.mode = 'None';
  await saveResource('team-a', 'mcp-routes', draft, route);

  assert.deepEqual(payloads, [route.authentication, { mode: 'None', grants: [] }]);
  assert.deepEqual(draft.authentication.grants, [
    { consumerName: 'caller', tools: ['docs__search'] },
  ]);
});

test('创建和编辑 MCP 路由保留有序后端配置并省略空白名单', async () => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: '7',
    backendRefs: [
      { name: 'github', toolPrefix: 'git', tools: ['search', 'repo.list'] },
      { name: 'docs', toolPrefix: 'docs', tools: [] },
    ],
  };
  const payloads: MCPRoute[] = [];
  const fetch = mockFetch(async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string));
    return Response.json({ route });
  });

  await saveResource('team-a', 'mcp-routes', {
    displayName: '文档',
    backendRefs: [{ name: 'docs', toolPrefix: 'docs', tools: [] }],
  });
  await saveResource('team-a', 'mcp-routes', resourceSpec('mcp-routes', route), route);

  assert.equal(fetch.mock.calls.length, 2);
  assert.deepEqual(
    payloads.map(({ backendRefs }) => backendRefs),
    [
      [{ name: 'docs', toolPrefix: 'docs' }],
      [
        { name: 'github', toolPrefix: 'git', tools: ['search', 'repo.list'] },
        { name: 'docs', toolPrefix: 'docs' },
      ],
    ],
  );
  assert.equal(payloads[1].version, '7');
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

test('Delete 不附加契约不存在的 version 或请求体', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/gateways/edge');
    assert.equal(options.method, 'DELETE');
    assert.equal(options.body, undefined);
    return Response.json({});
  });

  await deleteResource('team-a', 'gateways', 'edge');
});

test('拒绝丢失精度的 totalCount，不展示错误总数', async () => {
  mockFetch(async () => Response.json({ gateways: [], totalCount: '9007199254740993' }));

  await assert.rejects(
    listResources('team-a', 'gateways', { pageNum: 1, pageSize: 20 }),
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

test('discoverAIBackendModels 调用自定义探测端点并过滤有效模型项', async () => {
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
    const pageNum = parsed.searchParams.get('pageNum')!;
    pages.push(pageNum);
    return Response.json({
      routes: [
        {
          name: `mcp-${pageNum}`,
          namespace: 'team-a',
          displayName: `MCP ${pageNum}`,
          version: '1',
        },
      ],
      totalCount: '201',
    });
  });

  const routes = await listMCPRoutes('team-a', new AbortController().signal);
  assert.deepEqual(pages, ['1', '2']);
  assert.deepEqual(
    routes.map((route) => route.name),
    ['mcp-1', 'mcp-2'],
  );
});

test('MCP 工具发现提交空请求体，由服务配置决定上游连接', async () => {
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

test('HTTPRoute PUT preserves ordered limits and omits a disabled configuration', async () => {
  const route: HTTPRoute = {
    ...gateway,
    rateLimit: {
      failureMode: 'FailClosed',
      rules: [
        {
          name: 'minute',
          metric: 'Requests',
          window: 'Minute',
          limit: 600,
        },
        {
          name: 'burst',
          metric: 'Requests',
          window: 'Second',
          limit: 25,
        },
      ],
    },
  };
  const fetch = mockFetch(() => Response.json({ route }));
  const spec = resourceSpec('http-routes', route);

  await saveResource('team-a', 'http-routes', spec, route);
  await saveResource('team-a', 'http-routes', { ...spec, rateLimit: undefined }, route);

  const [configured, disabled] = fetch.mock.calls.map(([, options]) => {
    assert.equal(options.method, 'PUT');
    return JSON.parse(String(options.body));
  });
  assert.deepEqual(configured.rateLimit, route.rateLimit);
  assert.equal('rateLimit' in disabled, false);
});

test('ModelRoute 与 MCPRoute PUT 保留限流配置并在禁用时省略字段', async () => {
  const rateLimit = {
    failureMode: 'FailClosed' as const,
    rules: [
      {
        name: 'rpm',
        metric: 'Requests' as const,
        window: 'Minute' as const,
        limit: 60,
      },
    ],
  };
  const modelRoute = { ...gateway, rateLimit };
  const mcpRoute = { ...gateway, path: '/mcp', rateLimit };
  const fetch = mockFetch(() => Response.json({ route: modelRoute }));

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
  assert.equal(
    errorMessage(
      new APIError(
        400,
        'MCP_BACKEND_DISCOVERY_CREDENTIAL_UNAVAILABLE',
        'MCP backend upstream credential is unavailable',
      ),
    ),
    'MCP 服务绑定的上游凭据不可用，无法加载工具目录。',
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
