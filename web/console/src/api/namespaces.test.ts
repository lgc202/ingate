import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import { createNamespace, listNamespaces } from './namespaces';
import { APIError } from './client';

afterEach(() => vi.unstubAllGlobals());

test('listNamespaces 发送游标分页参数并解析返回列表', async () => {
  const fetch = mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(options.credentials, 'same-origin');
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces');
    assert.equal(parsed.searchParams.get('pageSize'), '50');
    assert.equal(parsed.searchParams.get('pageToken'), 'cursor-1');
    return Response.json({
      namespaces: [{ name: 'dev', phase: 'Active', version: '7' }],
      nextPageToken: 'cursor-2',
    });
  });

  const page = await listNamespaces(50, 'cursor-1');
  assert.equal(fetch.mock.calls.length, 1);
  assert.equal(page.nextPageToken, 'cursor-2');
  assert.deepEqual(page.items, [{ name: 'dev', phase: 'Active', version: '7' }]);
});

test('createNamespace 提交 POST 并透传冲突错误', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces');
    assert.equal(options.method, 'POST');
    const body = JSON.parse(options.body as string);
    if (body.name === 'existing') {
      return Response.json(
        { reason: 'NAMESPACE_ALREADY_EXISTS', message: '命名空间已存在' },
        { status: 409 },
      );
    }

    return Response.json({ namespace: { name: body.name, phase: 'Active', version: '9' } });
  });

  const created = await createNamespace('  staging  ');
  assert.equal(created.name, 'staging');
  assert.equal(created.phase, 'Active');

  await assert.rejects(
    createNamespace('existing'),
    (error) => error instanceof APIError && error.status === 409,
  );
});
