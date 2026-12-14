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

afterEach(() => vi.unstubAllGlobals());

const credential = {
  namespace: 'team-a',
  name: 'key',
  displayName: '模型密钥',
  version: '9007199254740993',
};
test('服务凭据按 API Key 类型和原生游标读取', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/credentials');
    assert.equal(parsed.searchParams.get('pageSize'), '20');
    assert.equal(parsed.searchParams.get('pageToken'), 'snapshot+/=');
    assert.equal(parsed.searchParams.get('type'), 'CREDENTIAL_TYPE_API_KEY');
    assert.equal(parsed.searchParams.has('pageNum'), false);
    assert.equal(options.credentials, 'same-origin');
    assert.equal(new Headers(options.headers).get('Authorization'), null);
    return Response.json({ credentials: [credential], nextPageToken: 'next' });
  });

  const page = await listSecurityResources(
    'team-a',
    'credentials',
    20,
    'snapshot+/=',
    undefined,
    undefined,
    'CREDENTIAL_TYPE_API_KEY',
  );
  assert.deepEqual(page, { items: [credential], nextPageToken: 'next' });
  assert.equal('total' in page, false);
});

test('重命名省略密钥字段，显式替换原样提交密钥并保留字符串版本', async () => {
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (url: string, options: RequestInit) => {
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

test('创建凭据只提交写入参数，稳定名称由后台生成', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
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

test('详情和删除使用资源稳定标识，版本冲突保留一次失败结果', async () => {
  let calls = 0;
  mockFetch(async (url: string, options: RequestInit) => {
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

test('调用密钥签发绑定调用方，更新提交密钥状态与版本', async () => {
  const consumerKey = {
    namespace: 'team-a',
    name: 'consumerkey-abc',
    displayName: '研发测试',
    keyPrefix: 'sk-ig-123456',
    disabled: false,
    consumerName: 'client-a',
    expiresAt: '2027-01-01T00:00:00Z',
    version: '4',
  };
  mockFetch(async (url: string, options: RequestInit) => {
    if (options.method === 'POST') {
      assert.equal(url, '/api/admin/v1/namespaces/team-a/consumer-keys');
      assert.deepEqual(JSON.parse(options.body as string), {
        displayName: '研发测试',
        disabled: false,
        consumerName: 'client-a',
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
      expiresAt: null,
    });
    return Response.json({
      consumerKey: { ...consumerKey, displayName: '研发测试-停用', disabled: true, version: '5' },
    });
  });

  const created = await createConsumerKey('team-a', 'client-a', {
    displayName: '研发测试',
    disabled: false,
    expiresAt: '2027-01-01T00:00:00Z',
  });
  assert.equal(created.plaintextKey, 'sk-ig-123456secret');
  assert.equal(created.consumerKey.keyPrefix, 'sk-ig-123456');

  const updated = await updateConsumerKey('team-a', created.consumerKey, {
    displayName: '研发测试-停用',
    disabled: true,
    expiresAt: null,
  });
  assert.equal(updated.disabled, true);
  assert.equal(updated.version, '5');
});

test('调用方支持独立创建，密钥列表只传调用方和分页条件', async () => {
  const consumer = { ...credential, name: 'client-a', displayName: '研发客户端' };
  mockFetch(async (url: string, options: RequestInit) => {
    if (options.method === 'POST') {
      assert.equal(url, '/api/admin/v1/namespaces/team-a/consumers');
      assert.deepEqual(JSON.parse(options.body as string), { displayName: consumer.displayName });

      return Response.json({ consumer });
    }

    const parsed = new URL(url, 'http://test.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces/team-a/consumer-keys');
    assert.deepEqual(Object.fromEntries(parsed.searchParams), {
      pageSize: '20',
      pageToken: 'next',
      consumerName: consumer.name,
    });

    return Response.json({ consumerKeys: [] });
  });

  const created = await saveConsumer('team-a', consumer.displayName);
  const page = await listSecurityResources(
    'team-a',
    'consumer-keys',
    20,
    'next',
    undefined,
    created.name,
  );

  assert.deepEqual(created, consumer);
  assert.deepEqual(page, { items: [], nextPageToken: '' });
});

test('调用方保存携带限流配置并在关闭时省略字段', async () => {
  const rateLimit = {
    failureMode: 'RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED' as const,
    rules: [
      {
        name: 'rpm',
        metric: 'RATE_LIMIT_METRIC_REQUESTS' as const,
        window: 'RATE_LIMIT_WINDOW_MINUTE' as const,
        limit: '120',
      },
    ],
  };
  const observed = {
    name: 'consumer-1',
    namespace: 'team-a',
    displayName: '研发测试客户端',
    version: '12',
    rateLimit,
  };
  const bodies: Record<string, unknown>[] = [];
  mockFetch(async (_url, options) => {
    bodies.push(JSON.parse(String(options.body)));
    return Response.json({ consumer: observed });
  });

  await saveConsumer('team-a', observed.displayName, undefined, rateLimit);
  await saveConsumer('team-a', observed.displayName, observed, undefined);

  assert.deepEqual(bodies[0], { displayName: observed.displayName, rateLimit });
  assert.deepEqual(bodies[1], { displayName: observed.displayName, version: observed.version });
  assert.equal('rateLimit' in bodies[1], false);
});
