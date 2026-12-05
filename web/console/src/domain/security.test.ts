import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  consumerKeyState,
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
