import { test } from 'vitest';
import assert from 'node:assert/strict';
import { resourceSpec, type MCPRoute, type ModelRoute } from './resources';
import { consumerHasRouteGrant, consumerKeyState, type ConsumerKey } from './security';

test('调用密钥按正逻辑 enabled 与过期时间区分状态', () => {
  const now = new Date('2026-06-01T12:00:00Z');
  const base: ConsumerKey = {
    namespace: 'team-a',
    name: 'ck-1',
    consumer: 'client-a',
    displayName: '测试密钥',
    keyPrefix: 'sk-ig-123456',
    enabled: true,
    version: 1,
  };
  assert.deepEqual(consumerKeyState(base, now), { label: '启用中', tone: 'success' });
  assert.deepEqual(consumerKeyState({ ...base, enabled: false }, now), {
    label: '已停用',
    tone: 'warning',
  });
  assert.deepEqual(consumerKeyState({ ...base, expiresAt: '2026-06-01T12:00:00Z' }, now), {
    label: '已过期',
    tone: 'error',
  });
  assert.deepEqual(consumerKeyState({ ...base, expiresAt: '2026-06-02T00:00:00Z' }, now), {
    label: '启用中',
    tone: 'success',
  });
});

const route: ModelRoute = {
  name: 'model-route',
  namespace: 'dev',
  version: 1,
  displayName: '研发模型',
  authentication: {
    mode: 'required',
    grants: [{ consumer: 'client-a', models: ['coding'] }],
  },
  rules: [
    {
      models: ['coding'],
      targets: [{ backend: 'backend', modelOverride: 'upstream-model' }],
    },
  ],
};

test('授权按调用方和显式路由配置显示，同名模型不会自动获得授权', () => {
  const consumer = { name: 'client-a', namespace: 'dev', version: 1, displayName: '研发客户端' };

  assert.equal(consumerHasRouteGrant(consumer, route), true);
  assert.equal(consumerHasRouteGrant(consumer, { ...route, namespace: 'other' }), false);
  assert.equal(consumerHasRouteGrant(consumer, { ...route, authentication: null }), false);
  assert.equal(consumerHasRouteGrant({ ...consumer, name: 'client-b' }, route), false);
  assert.equal(
    consumerHasRouteGrant(consumer, {
      ...route,
      name: 'same-model',
      authentication: { mode: 'required' },
    }),
    false,
  );
});

test('MCP 路由授权按调用方、命名空间和鉴权模式匹配', () => {
  const consumer = { name: 'client-a', namespace: 'dev', version: 1, displayName: '研发客户端' };
  const mcpRoute: MCPRoute = {
    name: 'docs',
    namespace: 'dev',
    version: 1,
    displayName: '文档搜索',
    targets: [{ backend: 'docs', toolPrefix: 'docs' }],
    authentication: {
      mode: 'required',
      grants: [{ consumer: 'client-a', tools: ['docs__search_docs'] }],
    },
  };

  assert.equal(consumerHasRouteGrant(consumer, mcpRoute), true);
  assert.equal(consumerHasRouteGrant(consumer, { ...mcpRoute, namespace: 'other' }), false);
  assert.equal(
    consumerHasRouteGrant(consumer, {
      ...mcpRoute,
      authentication: { mode: 'none', grants: [] },
    }),
    false,
  );
  assert.equal(consumerHasRouteGrant({ ...consumer, name: 'client-b' }, mcpRoute), false);
});

test('编辑模型路由保留已有授权并将省略的模型范围规范为空数组', () => {
  const authentication = {
    ...route.authentication!,
    grants: [...route.authentication!.grants!, { consumer: 'client-b' }],
  };
  const editable = resourceSpec('model-routes', { ...route, authentication });

  assert.deepEqual(editable.authentication?.grants, [
    { consumer: 'client-a', models: ['coding'] },
    { consumer: 'client-b', models: [] },
  ]);
});
