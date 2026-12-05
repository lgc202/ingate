import { test } from 'node:test';
import assert from 'node:assert/strict';
import type { ModelRoute } from './resources.ts';
import {
  consumerKeyCoversRoute,
  consumerKeyState,
  modelRouteKeyGrants,
  policyState,
  type BackendSecurityPolicy,
  type ConsumerKey,
} from './security.ts';

const policy: BackendSecurityPolicy = {
  namespace: 'team-a',
  name: 'policy',
  version: '17',
  generation: '9007199254740993',
  spec: {
    type: 'APIKey',
    targetRefs: [{ group: 'gateway.ingate.io', kind: 'AIBackend', name: 'model' }],
    apiKey: { secretRef: { name: 'credential' } },
  },
};

test('两个当前代数的 Condition 都成功时显示引用已解析', () => {
  const observed = {
    ...policy,
    conditions: ['Accepted', 'ResolvedRefs'].map((type) => ({
      type,
      status: 'True' as const,
      observedGeneration: policy.generation,
      reason: 'Resolved',
      message: '',
    })),
  };
  assert.deepEqual(policyState(observed), { label: '引用已解析', tone: 'success' });
});

test('旧代数或缺失的观测状态显示待协调，int64 字符串保留精度', () => {
  const old = {
    ...policy,
    conditions: ['Accepted', 'ResolvedRefs'].map((type) => ({
      type,
      status: 'True' as const,
      observedGeneration: '9007199254740992',
      reason: 'Resolved',
      message: '',
    })),
  };
  assert.equal(policyState(old).label, '待协调');
  assert.equal(policyState(policy).label, '待协调');
});

test('当前策略冲突及引用缺失分别显示错误', () => {
  const conflicted = {
    ...policy,
    conditions: [
      {
        type: 'Accepted',
        status: 'False' as const,
        observedGeneration: policy.generation,
        reason: 'Conflicted',
        message: '',
      },
    ],
  };
  const missing = {
    ...policy,
    conditions: [
      {
        type: 'ResolvedRefs',
        status: 'False' as const,
        observedGeneration: policy.generation,
        reason: 'SecretNotFound',
        message: '',
      },
    ],
  };
  assert.deepEqual(policyState(conflicted), { label: '策略冲突', tone: 'error' });
  assert.deepEqual(policyState(missing), { label: '引用异常', tone: 'error' });
});

test('调用密钥按停用与过期时间区分状态', () => {
  const now = new Date('2026-06-01T12:00:00Z');
  const base: ConsumerKey = {
    namespace: 'team-a',
    name: 'ck-1',
    displayName: '测试密钥',
    keyPrefix: 'sk-ig-123456',
    version: '1',
  };
  assert.deepEqual(consumerKeyState(base, now), { label: '启用中', tone: 'success' });
  assert.deepEqual(consumerKeyState({ ...base, disabled: true }, now), {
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
  version: '1',
  displayName: '研发模型',
  authentication: { mode: 'CLIENT_AUTH_MODE_REQUIRED' },
  rules: [
    {
      matches: [{ headers: [{ name: 'x-ai-eg-model', value: 'coding' }] }],
      backendRefs: [{ name: 'backend', modelNameOverride: 'upstream-model' }],
    },
  ],
};

function makeKey(name: string, fields: Partial<ConsumerKey> = {}): ConsumerKey {
  return {
    name,
    namespace: 'dev',
    version: '1',
    displayName: name,
    keyPrefix: 'key-prefix',
    ...fields,
  };
}

test('路由只展示同空间有效密钥，并按原始对外模型名分组', () => {
  const now = new Date('2026-12-05T00:00:00Z');
  const global = makeKey('global');
  const coding = makeKey('coding', { allowedModels: ['coding'] });
  const keys = [
    global,
    coding,
    makeKey('upstream', { allowedModels: ['upstream-model'] }),
    makeKey('case-mismatch', { allowedModels: ['Coding'] }),
    makeKey('expired', { expiresAt: now.toISOString() }),
    makeKey('disabled', { disabled: true }),
    makeKey('other-namespace', { namespace: 'other' }),
  ];

  const grants = modelRouteKeyGrants(route, keys, now);

  assert.equal(grants.matchesAll, false);
  assert.deepEqual(grants.all, [global]);
  assert.deepEqual([...grants.byModel], [['coding', [coding]]]);
});

test('同名受保护路由都匹配授权，通配路由展示密钥指定的模型名', () => {
  const key = makeKey('limited', { allowedModels: ['coding', 'embedding'] });
  const wildcard: ModelRoute = {
    ...route,
    rules: [{ matches: [{ headers: [] }], backendRefs: [{ name: 'backend' }] }],
  };

  assert.equal(consumerKeyCoversRoute(key, route), true);
  assert.equal(consumerKeyCoversRoute(key, { ...route, name: 'same-alias' }), true);
  assert.equal(consumerKeyCoversRoute(key, { ...route, authentication: null }), false);
  assert.equal(consumerKeyCoversRoute(key, { ...route, namespace: 'other' }), false);
  assert.equal(
    consumerKeyCoversRoute(makeKey('unknown', { allowedModels: ['Coding'] }), route),
    false,
  );
  assert.equal(consumerKeyCoversRoute(key, wildcard), true);
  assert.deepEqual(
    [...modelRouteKeyGrants(wildcard, [key]).byModel],
    [
      ['coding', [key]],
      ['embedding', [key]],
    ],
  );
});
