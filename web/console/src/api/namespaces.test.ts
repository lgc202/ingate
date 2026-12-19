import { afterEach, test, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import assert from 'node:assert/strict';
import { createNamespace, listNamespaces } from './namespaces';
import { APIError } from './client';

afterEach(() => vi.unstubAllGlobals());

test('listNamespaces 发送统一页码分页参数并解析返回列表', async () => {
  const fetch = mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(options.credentials, 'same-origin');
    const parsed = new URL(url, 'https://ingate.example');
    assert.equal(parsed.pathname, '/api/admin/v1/namespaces');
    assert.equal(parsed.searchParams.get('page'), '2');
    assert.equal(parsed.searchParams.get('pageSize'), '50');
    return Response.json({
      items: [{ name: 'dev', version: 7 }],
      total: 51,
      page: 2,
      pageSize: 50,
    });
  });

  const page = await listNamespaces(2, 50);
  assert.equal(fetch.mock.calls.length, 1);
  assert.equal(page.total, 51);
  assert.equal(page.page, 2);
  assert.deepEqual(page.items, [{ name: 'dev', version: 7 }]);
});

test('createNamespace 提交 POST 返回扁平资源并透传冲突错误', async () => {
  mockFetch(async (url: string, options: RequestInit) => {
    assert.equal(url, '/api/admin/v1/namespaces');
    assert.equal(options.method, 'POST');
    const body = JSON.parse(options.body as string);
    if (body.name === 'existing') {
      return Response.json(
        { reason: 'ALREADY_EXISTS', message: '命名空间已存在' },
        { status: 409 },
      );
    }

    return Response.json({ name: body.name, version: 9 });
  });

  const created = await createNamespace('  staging  ');
  assert.equal(created.name, 'staging');
  assert.equal(created.version, 9);

  await assert.rejects(
    createNamespace('existing'),
    (error) => error instanceof APIError && error.status === 409,
  );
});
