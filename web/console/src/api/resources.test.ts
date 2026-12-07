import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  listResources,
  listMCPRoutes,
  getResource,
  saveResource,
  deleteResource,
  discoverAIBackendModels,
  discoverMCPTools,
} from './resources.ts';
import { APIError } from './client.ts';
import { resourceSpec, type MCPRoute } from '../domain/resources.ts';

const gateway = {
  name: 'edge',
  namespace: 'team-a',
  displayName: '入口',
  version: '9007199254740993',
  listeners: [],
};

test('分页查询发送明确条件，不引入视觉稿中的未知筛选字段', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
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
  assert.equal(fetch.mock.callCount(), 1);
});

test('非路由资源不附加 gatewayName 或 backendName 筛选参数', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string) => {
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

test('模型服务列表和详情按需携带 includeSummary，且保存不回写只读摘要字段', async (t) => {
  const urls: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string) => {
    urls.push(url);
    if (url.includes('/ai-backends/ai-1')) {
      return Response.json({
        backend: {
          namespace: 'team-a',
          name: 'ai-1',
          displayName: 'DeepSeek',
          version: '3',
          backendRef: { name: 'net-1' },
          schema: { name: 'OpenAI', prefix: '/' },
          backend: {
            namespace: 'team-a',
            name: 'net-1',
            displayName: 'Net',
            version: '2',
            endpoints: [{ address: 'api.deepseek.com', port: 443, weight: 1 }],
          },
          credentialSummary: {
            policyName: 'p-1',
            credentialName: 'c-1',
            credentialDisplayName: 'Key',
            status: 'RESOLVED',
          },
        },
      });
    }
    return Response.json({ backends: [], totalCount: '0' });
  });

  await listResources('team-a', 'ai-backends', { pageNum: 1, pageSize: 20, includeSummary: true });
  const detail = await getResource('team-a', 'ai-backends', 'ai-1', undefined, true);

  assert.match(urls[0], /\/ai-backends\?.*includeSummary=true/);
  assert.equal(urls[1], '/api/admin/v1/namespaces/team-a/ai-backends/ai-1?includeSummary=true');
  const spec = resourceSpec('ai-backends', detail) as Record<string, unknown>;
  assert.equal('backend' in spec, false);
  assert.equal('credentialSummary' in spec, false);
});

test('更新使用字符串版本，创建不自己生成 name', async (t) => {
  const bodies: Record<string, unknown>[] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, options: RequestInit) => {
    bodies.push(JSON.parse(options.body as string));
    return Response.json({ gateway });
  });

  await saveResource('team-a', 'gateways', { displayName: '新名称', listeners: [] }, gateway);
  await saveResource('team-a', 'gateways', {
    displayName: '新入口',
    listeners: [],
  });

  assert.equal(bodies[0].version, '9007199254740993');
  assert.equal(bodies[0].name, 'edge');
  assert.equal(bodies[1].name, undefined);
  assert.equal(bodies[1].namespace, 'team-a');
});

test('MCP 路由整条路由授权提交省略 tools，指定工具授权保留 tools', async (t) => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: '7',
    authentication: {
      mode: 'CLIENT_AUTH_MODE_REQUIRED',
      grants: [
        { consumerName: 'whole-route-caller', tools: [] },
        { consumerName: 'scoped-caller', tools: ['search'] },
      ],
    },
  };
  const payloads: MCPRoute['authentication'][] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json({ route });
  });

  await saveResource('team-a', 'mcp-routes', resourceSpec('mcp-routes', route), route);

  assert.deepEqual(payloads, [
    {
      mode: 'CLIENT_AUTH_MODE_REQUIRED',
      grants: [
        { consumerName: 'whole-route-caller' },
        { consumerName: 'scoped-caller', tools: ['search'] },
      ],
    },
  ]);
});

test('MCP 路由仅在提交公开访问时清空授权名单', async (t) => {
  const route: MCPRoute = {
    name: 'tools',
    namespace: 'team-a',
    displayName: '工具',
    version: '7',
    authentication: {
      mode: 'CLIENT_AUTH_MODE_REQUIRED',
      grants: [{ consumerName: 'caller', tools: ['search'] }],
    },
  };
  const draft = resourceSpec('mcp-routes', route);
  const payloads: MCPRoute['authentication'][] = [];
  t.mock.method(globalThis, 'fetch', async (_url: string, options: RequestInit) => {
    payloads.push(JSON.parse(options.body as string).authentication);
    return Response.json({ route });
  });

  assert.ok(draft.authentication);
  await saveResource('team-a', 'mcp-routes', draft, route);
  draft.authentication.mode = 'CLIENT_AUTH_MODE_NONE';
  await saveResource('team-a', 'mcp-routes', draft, route);

  assert.deepEqual(payloads, [route.authentication, { mode: 'CLIENT_AUTH_MODE_NONE', grants: [] }]);
  assert.deepEqual(draft.authentication.grants, [{ consumerName: 'caller', tools: ['search'] }]);
});

test('版本冲突只返回错误，不隐式覆盖或自动重试', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ reason: 'CONFLICT', message: 'changed' }, { status: 409 }),
  );

  await assert.rejects(
    saveResource('team-a', 'gateways', { displayName: 'x', listeners: [] }, gateway),
    (error) => error instanceof APIError && error.status === 409,
  );

  assert.equal(fetch.mock.callCount(), 1);
});

test('Delete 不附加契约不存在的 version 或请求体', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/gateways/edge');
    assert.equal(options.method, 'DELETE');
    assert.equal(options.body, undefined);
    return Response.json({});
  });

  await deleteResource('team-a', 'gateways', 'edge');
});

test('拒绝丢失精度的 totalCount，不展示错误总数', async (t) => {
  t.mock.method(globalThis, 'fetch', async () =>
    Response.json({ gateways: [], totalCount: '9007199254740993' }),
  );

  await assert.rejects(
    listResources('team-a', 'gateways', { pageNum: 1, pageSize: 20 }),
    /无效的分页数据/,
  );
});

test('传输中断不重试写入，并提示先确认结果', async (t) => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => {
    throw new TypeError('network failed');
  });

  await assert.rejects(
    saveResource('team-a', 'gateways', { displayName: 'x', listeners: [] }),
    (error) =>
      error instanceof APIError &&
      error.reason === 'NETWORK_ERROR' &&
      error.message.includes('避免重复提交'),
  );

  assert.equal(fetch.mock.callCount(), 1);
});

test('discoverAIBackendModels 调用自定义探测端点并过滤有效模型项', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/ai-backends/ai-deepseek:discoverModels');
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

test('listMCPRoutes 跨页读取命名空间内全部 MCP 路由', async (t) => {
  const pages: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string) => {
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

test('MCP 授权目录使用所选服务和原始上游路径', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/backends/docs:discoverMCPTools');
    assert.equal(options.method, 'POST');
    assert.equal(options.body, JSON.stringify({ path: '/mcp/%2F/' }));
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    return Response.json({ toolNames: ['search', 'read'] });
  });

  assert.deepEqual(await discoverMCPTools('team-a', 'docs', '/mcp/%2F/'), ['search', 'read']);
});
