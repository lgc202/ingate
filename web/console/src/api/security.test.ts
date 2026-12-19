import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import { APIError } from './client';
import {
  createConsumerKey,
  deleteSecurityResource,
  getSecurityResource,
  listSecurityResources,
  saveCredential,
  saveConsumer,
  updateConsumerKey,
} from './security';
import type { Credential } from '../domain/security';

afterEach(() => vi.unstubAllGlobals());

const credential: Credential = {
  namespace: 'team-a',
  name: 'key',
  displayName: '模型密钥',
  type: 'api_key',
  keyPrefix: 'sk-1234',
  version: 7,
};

test('服务凭据按类型与统一页码分页读取', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/credentials');
    assert.equal(parsed.searchParams.get('page'), '2');
    assert.equal(parsed.searchParams.get('pageSize'), '20');
    assert.equal(parsed.searchParams.get('type'), 'api_key');
    assert.equal(options.credentials, 'same-origin');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    return Response.json({ items: [credential], total: 21, page: 2, pageSize: 20 });
  });

  const page = await listSecurityResources('team-a', 'credentials', 2, 20, undefined, {
    credentialType: 'api_key',
  });
  assert.deepEqual(page, { items: [credential], total: 21, page: 2, pageSize: 20 });
});

test('重命名省略密钥字段，显式替换提交 apiKey 并保留数字版本', async () => {
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials/key');
    assert.equal(options.method, 'PUT');
    assert.equal(new Headers(options.headers).get('X-Ingate-Browser'), '1');
    bodies.push(JSON.parse(options.body as string));
    return Response.json(credential);
  });

  await saveCredential('team-a', { displayName: '改名', type: 'api_key' }, credential);
  await saveCredential(
    'team-a',
    { displayName: '轮转', type: 'api_key', apiKey: 'ui-only-key' },
    credential,
  );

  assert.deepEqual(bodies[0], { displayName: '改名', version: 7 });
  assert.deepEqual(bodies[1], {
    displayName: '轮转',
    version: 7,
    apiKey: 'ui-only-key',
  });
});

test('创建凭据提交 type 与对应载荷字段', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials');
    assert.equal(options.method, 'POST');
    assert.deepEqual(JSON.parse(options.body as string), {
      displayName: '新凭据',
      type: 'api_key',
      apiKey: 'ui-only-key',
    });
    return Response.json(credential);
  });

  assert.deepEqual(
    await saveCredential('team-a', {
      displayName: '新凭据',
      type: 'api_key',
      apiKey: 'ui-only-key',
    }),
    credential,
  );
});

test('详情和删除使用稳定标识，版本冲突保留失败结果', async () => {
  let calls = 0;
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces/team-a/credentials/key');
    calls++;
    if (options.method === 'DELETE') {
      assert.equal(options.body, undefined);
      return new Response(null, { status: 204 });
    }
    if (options.method === 'PUT')
      return Response.json({ reason: 'CONFLICT', message: '资源已变化' }, { status: 409 });
    return Response.json(credential);
  });

  assert.deepEqual(await getSecurityResource('team-a', 'credentials', 'key'), credential);
  await deleteSecurityResource('team-a', 'credentials', 'key');
  await assert.rejects(
    saveCredential('team-a', { displayName: '改名', type: 'api_key' }, credential),
    (cause) => cause instanceof APIError && cause.status === 409,
  );
  assert.equal(calls, 3);
});

test('调用密钥使用正逻辑 enabled 和扁平创建响应', async () => {
  const consumerKey = {
    namespace: 'team-a',
    name: 'consumerkey-abc',
    displayName: '研发测试',
    keyPrefix: 'sk-ig-123456',
    enabled: true,
    consumer: 'client-a',
    expiresAt: '2027-01-01T00:00:00Z',
    version: 4,
  };
  mockFetch(async (url: string, options: RequestInit) => {
    if (options.method === 'POST') {
      assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys');
      assert.deepEqual(JSON.parse(options.body as string), {
        displayName: '研发测试',
        enabled: true,
        consumer: 'client-a',
        expiresAt: '2027-01-01T00:00:00Z',
      });
      return Response.json({ ...consumerKey, plaintextKey: 'sk-ig-123456secret' });
    }

    assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys/consumerkey-abc');
    assert.equal(options.method, 'PUT');
    assert.deepEqual(JSON.parse(options.body as string), {
      version: 4,
      displayName: '研发测试-停用',
      enabled: false,
      expiresAt: null,
    });
    return Response.json({
      ...consumerKey,
      displayName: '研发测试-停用',
      enabled: false,
      version: 5,
    });
  });

  const created = await createConsumerKey('team-a', 'client-a', {
    displayName: '研发测试',
    enabled: true,
    expiresAt: '2027-01-01T00:00:00Z',
  });
  assert.equal(created.plaintextKey, 'sk-ig-123456secret');
  assert.equal(created.keyPrefix, 'sk-ig-123456');

  const updated = await updateConsumerKey('team-a', created, {
    displayName: '研发测试-停用',
    enabled: false,
    expiresAt: null,
  });
  assert.equal(updated.enabled, false);
  assert.equal(updated.version, 5);
});

test('调用方支持独立创建，密钥列表只传 consumer 和分页条件', async () => {
  const consumer = {
    namespace: 'team-a',
    name: 'client-a',
    displayName: '研发客户端',
    version: 1,
  };
  mockFetch(async (url: string, options: RequestInit) => {
    if (options.method === 'POST') {
      assert.equal(url, '/api/admin/v1/namespaces/team-a/consumers');
      assert.deepEqual(JSON.parse(options.body as string), { displayName: consumer.displayName });

      return Response.json(consumer);
    }

    const parsed = new URL(url, 'http://test.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/consumer-keys');
    assert.deepEqual(Object.fromEntries(parsed.searchParams), {
      page: '1',
      pageSize: '20',
      consumer: consumer.name,
    });

    return Response.json({ items: [], total: 0, page: 1, pageSize: 20 });
  });

  const created = await saveConsumer('team-a', consumer.displayName);
  const page = await listSecurityResources('team-a', 'consumer-keys', 1, 20, undefined, {
    consumer: created.name,
  });

  assert.deepEqual(created, consumer);
  assert.deepEqual(page, { items: [], total: 0, page: 1, pageSize: 20 });
});

test('调用方保存携带限流配置并在关闭时省略字段', async () => {
  const rateLimit = {
    failureMode: 'fail_closed' as const,
    rules: [
      {
        name: 'rpm',
        metric: 'requests' as const,
        window: 'minute' as const,
        limit: 120,
      },
    ],
  };
  const observed = {
    name: 'consumer-1',
    namespace: 'team-a',
    displayName: '研发测试客户端',
    version: 12,
    rateLimit,
  };
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (_url, options) => {
    bodies.push(JSON.parse(String(options.body)));
    return Response.json(observed);
  });

  await saveConsumer('team-a', observed.displayName, undefined, rateLimit);
  await saveConsumer('team-a', observed.displayName, observed, undefined);

  assert.deepEqual(bodies[0], { displayName: observed.displayName, rateLimit });
  assert.deepEqual(bodies[1], { displayName: observed.displayName, version: observed.version });
  assert.equal('rateLimit' in bodies[1], false);
});
