import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import { projectionMatches, waitForProjection } from './projection';
import { APIError } from './client';
import type { Gateway, Backend, HTTPRoute, UpstreamSecurityPolicy } from '../domain/resources';

afterEach(() => vi.unstubAllGlobals());

const saved: Gateway = {
  name: 'edge',
  namespace: 'team-a',
  version: 'opaque-after-write',
  displayName: 'New',
  listeners: [{ name: 'http', port: 8080, protocol: 'LISTENER_PROTOCOL_HTTP', hostname: '' }],
};

test('投影比较保留路由规则的先后顺序', () => {
  const route: HTTPRoute = {
    ...saved,
    parentRefs: [{ name: 'edge' }],
    rules: [
      { name: 'first', backendRefs: [{ name: 'one' }] },
      { name: 'second', backendRefs: [{ name: 'two' }] },
    ],
  };

  assert.equal(
    projectionMatches('http-routes', { ...route, rules: [...route.rules!].reverse() }, route),
    false,
  );
});

test('查询投影尚未更新时继续查询，直到配置与保存结果一致', async () => {
  let reads = 0;
  mockFetch(async (_url: string, options: RequestInit) => {
    assert.equal(options.method, undefined, '只能重试读，不能重复写');
    reads++;
    return Response.json({
      gateway:
        reads < 3
          ? { ...saved, displayName: 'Old' }
          : { ...saved, version: 'opaque-status-update' },
    });
  });

  assert.equal(
    await waitForProjection('team-a', 'gateways', { saved }, new AbortController().signal),
    true,
  );
  assert.equal(reads, 3);
});

test('删除后必须等到查询返回 404，不能把一次旧查询当作刷新完成', async () => {
  let reads = 0;
  mockFetch(async () =>
    ++reads === 1
      ? Response.json({ gateway: saved })
      : Response.json({ reason: 'NOT_FOUND' }, { status: 404 }),
  );

  assert.equal(
    await waitForProjection(
      'team-a',
      'gateways',
      { deleted: saved.name },
      new AbortController().signal,
    ),
    true,
  );
  assert.equal(reads, 2);
});

test('认证或服务错误不伪装成删除收敛，也不无限重试', async () => {
  const fetch = mockFetch(async () => Response.json({ reason: 'UNAVAILABLE' }, { status: 503 }));

  await assert.rejects(
    waitForProjection('team-a', 'gateways', { deleted: saved.name }, new AbortController().signal),
    (cause) => cause instanceof APIError && cause.status === 503,
  );
  assert.equal(fetch.mock.calls.length, 1);
});

test('离开页面后取消同步，不继续发起后台请求', async () => {
  const fetch = mockFetch(async () => Response.json({ gateway: saved }));
  const controller = new AbortController();
  controller.abort();

  await assert.rejects(waitForProjection('team-a', 'gateways', { saved }, controller.signal));
  assert.equal(fetch.mock.calls.length, 0);
});

test('比较配置而不是解析版本，忽略投影的端点排序但不能忽略实际地址变化', () => {
  const backend: Backend = {
    ...saved,
    endpoints: [
      { address: 'b.example', port: 80, weight: 1 },
      { address: 'a.example', port: 80, weight: 2 },
    ],
  };
  const current = {
    ...backend,
    version: 'status-only',
    endpoints: [...backend.endpoints!].reverse(),
  };

  assert.equal(projectionMatches('backends', current, backend), true);
  assert.equal(projectionMatches('backends', { ...current, displayName: 'Old' }, backend), false);
  assert.equal(projectionMatches('backends', { ...current, name: 'different' }, backend), false);
  assert.equal(
    projectionMatches(
      'backends',
      { ...current, endpoints: [{ address: 'wrong.example', port: 80, weight: 1 }] },
      backend,
    ),
    false,
  );
  assert.equal(backend.endpoints![0].address, 'b.example', '不修改原始保存结果');
});

test('上游服务投影核对内联认证和 MCP 路径，忽略只读摘要', () => {
  const policy: UpstreamSecurityPolicy = {
    type: 'APIKey',
    apiKey: { secretRef: { name: 'key' }, header: 'Authorization', prefix: '' },
  };
  const { listeners: _, ...identity } = saved;
  const before = {
    ...identity,
    backendRef: { name: 'network' },
    securityPolicy: policy,
    path: '/mcp/',
    schema: { name: 'OpenAI' as const, prefix: '/v1' },
  };
  const current = {
    ...before,
    version: 'status-only',
    backend: { ...identity, name: 'network' },
    credentialSummary: { credentialName: 'key', status: 'INVALID_REF' as const },
  };

  for (const kind of ['ai-backends', 'mcp-backends'] as const) {
    assert.equal(projectionMatches(kind, current, before), true);
    assert.equal(projectionMatches(kind, { ...current, securityPolicy: null }, before), false);
    assert.equal(
      projectionMatches(
        kind,
        {
          ...current,
          securityPolicy: { ...policy, apiKey: { ...policy.apiKey, prefix: undefined } },
        },
        before,
      ),
      false,
    );
  }
  assert.equal(projectionMatches('mcp-backends', { ...current, path: '/mcp' }, before), false);
  assert.equal(
    projectionMatches('mcp-backends', { ...current, path: undefined }, { ...before, path: '/mcp' }),
    true,
  );
});

test('HTTPRoute projection must preserve rule order and confirm a clear', () => {
  const rateLimit = {
    failureMode: 'RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED',
    rules: [
      {
        name: 'minute',
        metric: 'RATE_LIMIT_METRIC_REQUESTS',
        window: 'RATE_LIMIT_WINDOW_MINUTE',
        limit: '600',
      },
      {
        name: 'burst',
        metric: 'RATE_LIMIT_METRIC_REQUESTS',
        window: 'RATE_LIMIT_WINDOW_SECOND',
        limit: '25',
      },
    ],
  } satisfies HTTPRoute['rateLimit'];
  const route: HTTPRoute = { ...saved, rateLimit };
  const reversed = { ...route, rateLimit: { ...rateLimit, rules: [...rateLimit.rules].reverse() } };
  const cleared = { ...route, rateLimit: undefined };

  assert.equal(projectionMatches('http-routes', reversed, route), false);
  assert.equal(projectionMatches('http-routes', route, cleared), false);
  assert.equal(projectionMatches('http-routes', cleared, route), false);
  assert.equal(projectionMatches('http-routes', { ...cleared, rateLimit: null }, cleared), true);
  assert.equal(projectionMatches('http-routes', { ...route, version: 'changed' }, route), true);
});
