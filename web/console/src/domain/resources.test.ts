import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  formatUpstreamAuthHeader,
  resourceSpec,
  newSpec,
  title,
  type AIBackend,
  type Backend,
  type HTTPRoute,
  type MCPBackend,
  type MCPRoute,
  type ModelRoute,
  type UpstreamAuth,
} from './resources';

const identity = {
  name: 'stable-id',
  namespace: 'team-a',
  displayName: '展示名',
  version: 7,
  createdAt: '2026-10-24T00:00:00Z',
};

test('完整 PUT 保留全部规则、OR 匹配、插件和网关引用，不提交只读元数据', () => {
  const route: HTTPRoute = {
    ...identity,
    gatewayRefs: [{ gateway: 'g1' }, { gateway: 'g2', listener: 'tools' }],
    plugins: [{ name: 'ip-blocklist', runtime: 'ext_proc', enabled: true }],
    rules: [
      {
        name: 'first',
        matches: [
          { path: { type: 'exact', value: '/a' } },
          { path: { type: 'prefix', value: '/b' } },
        ],
        targets: [{ backend: 'b1', weight: 1 }],
      },
      { name: 'second', matches: [], targets: [{ backend: 'b2', weight: 1 }] },
    ],
  };

  const spec = resourceSpec('http-routes', route);

  assert.deepEqual(spec.rules, route.rules);
  assert.deepEqual(spec.gatewayRefs, route.gatewayRefs);
  assert.deepEqual(spec.plugins, route.plugins);
  assert.equal('version' in spec, false);
  assert.equal('createdAt' in spec, false);
  assert.equal('name' in spec, false);
  spec.rules![0].name = 'changed';
  assert.equal(route.rules![0].name, 'first');
});

test('模型精确匹配和覆盖值不自动修剪或改变大小写', () => {
  const route: ModelRoute = {
    ...identity,
    gatewayRefs: [{ gateway: 'g' }],
    rules: [
      {
        models: [' Coding '],
        targets: [{ backend: 'ai', modelOverride: ' Code-V2 ' }],
      },
    ],
  };

  const spec = resourceSpec('model-routes', route);

  assert.equal(spec.rules![0].models![0], ' Coding ');
  assert.equal(spec.rules![0].targets![0].modelOverride, ' Code-V2 ');
});

test('完整 PUT 保留 MCP 路由的访问权限和调用方授权', () => {
  const route: MCPRoute = {
    ...identity,
    authentication: { mode: 'required', grants: [{ consumer: 'caller' }] },
  };

  const spec = resourceSpec('mcp-routes', route);

  assert.deepEqual(spec.authentication, route.authentication);
  assert.deepEqual(resourceSpec('mcp-routes', identity).authentication, {
    mode: 'none',
    grants: [],
  });
});

test('网络服务保留多端点权重；无 TLS 时显式提交 null 清除', () => {
  const backend: Backend = {
    ...identity,
    endpoints: [
      { address: 'a.example.com', port: 8080, weight: 3 },
      { address: 'b.example.com', port: 8081, weight: 2 },
    ],
  };

  const spec = resourceSpec('backends', backend);

  assert.deepEqual(spec.endpoints, backend.endpoints);
  assert.equal(spec.tls, null);
});

test('默认配置不分配资源稳定名称，展示名为空时可辨认', () => {
  for (const kind of [
    'gateways',
    'backends',
    'ai-backends',
    'mcp-backends',
    'http-routes',
    'model-routes',
    'mcp-routes',
  ] as const) {
    assert.equal('name' in newSpec(kind), false);
  }
  assert.equal(title({ ...identity, displayName: '' }), identity.name);
});

const auth: UpstreamAuth = {
  type: 'api_key',
  credential: 'upstream-key',
  header: 'Authorization',
  prefix: '',
};

test('自包含模型和 MCP 服务只提交可写配置，保留显式空前缀和 MCP 尾斜杠', () => {
  const endpoints = [{ address: 'api.example.com', port: 443, weight: 1 }];
  const tls = { sni: 'api.example.com' };
  const aiInput: AIBackend = {
    ...identity,
    provider: 'openai',
    basePath: '/openai',
    endpoints,
    tls,
    auth,
  };
  const mcpInput: MCPBackend = {
    ...identity,
    path: '/mcp/%2F/',
    endpoints,
    tls,
    auth,
  };

  const ai = resourceSpec('ai-backends', aiInput);
  const mcp = resourceSpec('mcp-backends', mcpInput);

  assert.deepEqual(ai, {
    displayName: identity.displayName,
    provider: 'openai',
    basePath: '/openai',
    endpoints,
    tls,
    auth,
  });
  assert.deepEqual(mcp, {
    displayName: identity.displayName,
    path: '/mcp/%2F/',
    endpoints,
    tls,
    auth,
  });
  mcp.auth!.credential = 'changed';
  assert.equal(mcpInput.auth!.credential, 'upstream-key');
});

test('MCP 路由保留服务前缀和工具白名单', () => {
  const targets = [
    { backend: 'docs', toolPrefix: 'docs', tools: ['search'] },
    { backend: 'github', toolPrefix: 'git', tools: [] },
  ];
  const spec = resourceSpec('mcp-routes', { ...identity, path: '/entry', targets });

  assert.deepEqual(spec.targets, [
    { backend: 'docs', toolPrefix: 'docs', tools: ['search'] },
    { backend: 'github', toolPrefix: 'git' },
  ]);
  assert.equal(spec.path, '/entry');
  spec.targets![0].tools!.push('read');
  assert.deepEqual(targets[0].tools, ['search']);
});

test('请求头预览使用占位符，区分省略前缀和显式空前缀', () => {
  const preview = (header?: string, prefix?: string) =>
    formatUpstreamAuthHeader({ type: 'api_key', credential: 'upstream-key', header, prefix });

  assert.equal(formatUpstreamAuthHeader(), '');
  assert.equal(formatUpstreamAuthHeader(null), '');
  assert.equal(preview(), 'Authorization: Bearer <key>');
  assert.equal(preview('authorization'), 'Authorization: Bearer <key>');
  assert.equal(preview('Authorization', ''), 'Authorization: <key>');
  assert.equal(preview('X-API-Key'), 'X-API-Key: <key>');
  assert.equal(preview('X-API-Key', 'Token '), 'X-API-Key: Token <key>');
  assert.equal(preview('X-API-Key', 'Token-'), 'X-API-Key: Token-<key>');
});
