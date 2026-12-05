import { test } from 'node:test';
import assert from 'node:assert/strict';
import { APIError } from './client.ts';
import {
  createConsumerKey,
  deleteSecurityResource,
  getSecurityResource,
  grantConsumerKeyModels,
  listSecurityResources,
  saveBackendSecurityPolicy,
  saveCredential,
  updateConsumerKey,
} from './security.ts';

const credential = {
  namespace: 'team-a',
  name: 'key',
  displayName: '模型密钥',
  version: '9007199254740993',
};
const spec = {
  type: 'APIKey' as const,
  targetRefs: ['model-a', 'model-b'].map((name) => ({
    group: 'gateway.ingate.io' as const,
    kind: 'AIBackend' as const,
    name,
  })),
  apiKey: { secretRef: { name: 'key' } },
};

test('凭据与策略使用原生游标并限定 Namespace，不伪造总数', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/credentials');
    assert.equal(parsed.searchParams.get('pageSize'), '20');
    assert.equal(parsed.searchParams.get('pageToken'), 'snapshot+/=');
    assert.equal(parsed.searchParams.has('pageNum'), false);
    assert.equal(options.credentials, 'same-origin');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    return Response.json({ credentials: [credential], nextPageToken: 'next' });
  });

  const page = await listSecurityResources('team-a', 'credentials', 20, 'snapshot+/=');
  assert.deepEqual(page, { items: [credential], nextPageToken: 'next' });
  assert.equal('total' in page, false);
});

test('重命名省略密钥字段，显式替换原样提交密钥并保留字符串版本', async (t) => {
  const bodies: Record<string, unknown>[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials/key');
    assert.equal(options.method, 'PUT');
    assert.equal(new Headers(options.headers).get('X-Ingate-Browser'), '1');
    bodies.push(JSON.parse(options.body as string));
    return Response.json({ credential });
  });

  await saveCredential('team-a', '改名', undefined, credential);
  await saveCredential('team-a', '轮转', 'ui-only-key', credential);

  assert.deepEqual(bodies[0], { displayName: '改名', version: '9007199254740993' });
  assert.deepEqual(bodies[1], {
    displayName: '轮转',
    version: '9007199254740993',
    apiKey: 'ui-only-key',
  });
});

test('创建凭据只提交写入参数，稳定名称由后台生成', async (t) => {
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials');
    assert.equal(options.method, 'POST');
    assert.deepEqual(JSON.parse(options.body as string), {
      displayName: '新凭据',
      apiKey: 'ui-only-key',
    });
    return Response.json({ credential });
  });

  assert.deepEqual(await saveCredential('team-a', '新凭据', 'ui-only-key'), credential);
});

test('策略更新提交完整多目标 Spec 和版本，保持只读状态边界', async (t) => {
  const policy = {
    namespace: 'team-a',
    name: 'policy',
    version: '9007199254740995',
    generation: '2',
    spec,
    conditions: [],
  };
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/backend-security-policies/policy');
    assert.equal(options.method, 'PUT');
    assert.deepEqual(JSON.parse(options.body as string), { version: policy.version, spec });
    return Response.json({ policy });
  });

  assert.deepEqual(await saveBackendSecurityPolicy('team-a', spec, policy), policy);
});

test('详情和删除使用资源稳定标识，版本冲突保留一次失败结果', async (t) => {
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials/key');
    calls++;
    if (options.method === 'DELETE') {
      assert.equal(options.body, undefined);
      return Response.json({});
    }
    if (options.method === 'PUT')
      return Response.json(
        { reason: 'CREDENTIAL_CONFLICT', message: '资源已变化' },
        { status: 409 },
      );
    return Response.json({ credential });
  });

  assert.deepEqual(await getSecurityResource('team-a', 'credentials', 'key'), credential);
  await deleteSecurityResource('team-a', 'credentials', 'key');
  await assert.rejects(
    saveCredential('team-a', '改名', undefined, credential),
    (cause) => cause instanceof APIError && cause.status === 409,
  );
  assert.equal(calls, 3);
});

test('调用密钥创建返回一次性明文，更新提交完整策略与版本', async (t) => {
  const consumerKey = {
    namespace: 'team-a',
    name: 'consumerkey-abc',
    displayName: '研发测试',
    keyPrefix: 'sk-ig-123456',
    disabled: false,
    allowedModels: ['deepseek-chat'],
    expiresAt: '2027-01-01T00:00:00Z',
    version: '4',
  };
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    if (options.method === 'POST') {
      assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys');
      assert.deepEqual(JSON.parse(options.body as string), {
        displayName: '研发测试',
        disabled: false,
        allowedModels: ['deepseek-chat'],
        expiresAt: '2027-01-01T00:00:00Z',
      });
      return Response.json({ consumerKey, plaintextKey: 'sk-ig-123456secret' });
    }

    assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys/consumerkey-abc');
    assert.equal(options.method, 'PUT');
    assert.deepEqual(JSON.parse(options.body as string), {
      version: '4',
      displayName: '研发测试-停用',
      disabled: true,
      allowedModels: [],
      expiresAt: null,
    });
    return Response.json({
      consumerKey: { ...consumerKey, displayName: '研发测试-停用', disabled: true, version: '5' },
    });
  });

  const created = await createConsumerKey('team-a', {
    displayName: '研发测试',
    disabled: false,
    allowedModels: ['deepseek-chat'],
    expiresAt: '2027-01-01T00:00:00Z',
  });
  assert.equal(created.plaintextKey, 'sk-ig-123456secret');
  assert.equal(created.consumerKey.keyPrefix, 'sk-ig-123456');

  const updated = await updateConsumerKey('team-a', created.consumerKey, {
    displayName: '研发测试-停用',
    disabled: true,
    allowedModels: [],
    expiresAt: null,
  });
  assert.equal(updated.disabled, true);
  assert.equal(updated.version, '5');
});

test('追加对外模型时使用最新版本并保留其他模型、启停和有效期', async (t) => {
  const current = {
    ...credential,
    keyPrefix: 'test-prefix',
    allowedModels: ['chat', 'rerank'],
    disabled: true,
    expiresAt: '2027-01-01T00:00:00Z',
  };
  const calls: string[] = [];
  t.mock.method(globalThis, 'fetch', async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys/key');
    calls.push(options.method ?? 'GET');
    if (options.method !== 'PUT') return Response.json({ consumerKey: current });

    assert.deepEqual(JSON.parse(options.body as string), {
      version: current.version,
      displayName: current.displayName,
      disabled: current.disabled,
      expiresAt: current.expiresAt,
      allowedModels: ['chat', 'rerank', 'embedding'],
    });
    return Response.json({
      consumerKey: { ...current, allowedModels: ['chat', 'rerank', 'embedding'] },
    });
  });

  const result = await grantConsumerKeyModels('team-a', 'key', ['chat', 'embedding']);

  assert.deepEqual(calls, ['GET', 'PUT']);
  assert.deepEqual(result.allowedModels, ['chat', 'rerank', 'embedding']);
});

test('已有全量授权或已包含所选模型时跳过写入', async (t) => {
  const versions = [[], ['embedding']];
  let calls = 0;
  t.mock.method(globalThis, 'fetch', async (_url: string, options: RequestInit) => {
    assert.equal(options.method, undefined);
    return Response.json({
      consumerKey: { ...credential, keyPrefix: 'test-prefix', allowedModels: versions[calls++] },
    });
  });

  const unrestricted = await grantConsumerKeyModels('team-a', 'key', ['embedding']);
  const covered = await grantConsumerKeyModels('team-a', 'key', ['embedding']);

  assert.equal(calls, 2);
  assert.deepEqual(unrestricted.allowedModels, []);
  assert.deepEqual(covered.allowedModels, ['embedding']);
});
