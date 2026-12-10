import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  formatUpstreamAuthHeader,
  resourceSpec,
  newSpec,
  title,
  type HTTPRoute,
  type MCPRoute,
  type ModelRoute,
  type Backend,
  type UpstreamSecurityPolicy,
} from './resources';

const identity = {
  name: 'stable-id',
  namespace: 'team-a',
  displayName: '展示名',
  version: '9007199254740993',
  createTime: '2026-10-24T00:00:00Z',
};

test('完整 PUT 保留全部规则、OR 匹配和父引用，不提交只读元数据', () => {
  const route: HTTPRoute = {
    ...identity,
    parentRefs: [{ name: 'g1' }, { name: 'g2', sectionName: 'tools' }],
    rules: [
      {
        name: 'first',
        matches: [
          { path: { type: 'PATH_MATCH_TYPE_EXACT', value: '/a' } },
          { path: { type: 'PATH_MATCH_TYPE_PREFIX', value: '/b' } },
        ],
        backendRefs: [{ name: 'b1' }],
      },
      { name: 'second', matches: [], backendRefs: [{ name: 'b2' }] },
    ],
  };

  const spec = resourceSpec('http-routes', route);

  assert.deepEqual(spec.rules, route.rules);
  assert.deepEqual(spec.parentRefs, route.parentRefs);
  assert.equal('version' in spec, false);
  assert.equal('createTime' in spec, false);
  assert.equal('name' in spec, false);
  spec.rules![0].name = 'changed';
  assert.equal(route.rules![0].name, 'first');
});

test('模型精确匹配和覆盖值不自动修剪或改变大小写', () => {
  const route: ModelRoute = {
    ...identity,
    parentRefs: [{ name: 'g' }],
    rules: [
      {
        matches: [
          {
            headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: ' Coding ' }],
          },
        ],
        backendRefs: [{ name: 'ai', modelNameOverride: ' Code-V2 ' }],
      },
    ],
  };

  const spec = resourceSpec('model-routes', route);

  assert.equal(spec.rules![0].matches![0].headers![0].value, ' Coding ');
  assert.equal(spec.rules![0].backendRefs![0].modelNameOverride, ' Code-V2 ');
});

test('完整 PUT 保留 MCP 路由的访问权限和调用方授权', () => {
  const route: MCPRoute = {
    ...identity,
    authentication: { mode: 'CLIENT_AUTH_MODE_REQUIRED', grants: [{ consumerName: 'caller' }] },
  };

  const spec = resourceSpec('mcp-routes', route);

  assert.deepEqual(spec.authentication, route.authentication);
  assert.deepEqual(resourceSpec('mcp-routes', identity).authentication, {
    mode: 'CLIENT_AUTH_MODE_NONE',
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

const apiKey = { secretRef: { name: 'upstream-key' } };
const securityPolicy: UpstreamSecurityPolicy = {
  type: 'APIKey',
  apiKey: { ...apiKey, header: 'Authorization', prefix: '' },
};

test('模型和 MCP 服务只提交可写配置，保留显式空前缀和 MCP 尾斜杠', () => {
  const service = {
    ...identity,
    backendRef: { name: 'network' },
    backend: { ...identity, name: 'network' },
    credentialSummary: { credentialName: 'upstream-key', status: 'RESOLVED' as const },
    securityPolicy,
  };
  const common = {
    displayName: service.displayName,
    backendRef: service.backendRef,
    securityPolicy,
  };
  const schema = { name: 'OpenAI' as const, prefix: '/openai' };
  const ai = resourceSpec('ai-backends', { ...service, schema });
  const mcp = resourceSpec('mcp-backends', { ...service, path: '/mcp/%2F/' });

  assert.deepEqual(ai, { ...common, schema });
  assert.deepEqual(mcp, { ...common, path: '/mcp/%2F/' });
  mcp.securityPolicy!.apiKey.secretRef.name = 'changed';
  assert.equal(service.securityPolicy.apiKey.secretRef.name, 'upstream-key');
  assert.equal(resourceSpec('mcp-backends', service).path, '/mcp');
  assert.deepEqual(newSpec('mcp-backends'), {
    displayName: '',
    backendRef: { name: '' },
    path: '/mcp',
  });
});

test('MCP 路由保留服务前缀和工具白名单，忽略旧版服务路径字段', () => {
  const backendRefs = [
    { name: 'docs', toolPrefix: 'docs', path: '/old', tools: ['search'] },
    { name: 'github', toolPrefix: 'git', tools: [] },
  ];
  const spec = resourceSpec('mcp-routes', { ...identity, path: '/entry', backendRefs });

  assert.deepEqual(spec.backendRefs, [
    { name: 'docs', toolPrefix: 'docs', tools: ['search'] },
    { name: 'github', toolPrefix: 'git' },
  ]);
  assert.equal(spec.path, '/entry');
  spec.backendRefs![0].tools!.push('read');
  assert.deepEqual(backendRefs[0].tools, ['search']);
});

test('请求头预览使用占位符，区分省略前缀和显式空前缀', () => {
  const preview = (header?: string, prefix?: string) =>
    formatUpstreamAuthHeader({ type: 'APIKey', apiKey: { ...apiKey, header, prefix } });

  assert.equal(formatUpstreamAuthHeader(), '');
  assert.equal(formatUpstreamAuthHeader(null), '');
  assert.equal(preview(), 'Authorization: Bearer <key>');
  assert.equal(preview('authorization'), 'Authorization: Bearer <key>');
  assert.equal(preview('Authorization', ''), 'Authorization: <key>');
  assert.equal(preview('X-API-Key'), 'X-API-Key: <key>');
  assert.equal(preview('X-API-Key', 'Token '), 'X-API-Key: Token <key>');
  assert.equal(preview('X-API-Key', 'Token-'), 'X-API-Key: Token-<key>');
});
