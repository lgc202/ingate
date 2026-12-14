// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { mockFetch } from '../../../test/mockFetch';
import { renderWithQueries } from '../../../test/renderWithQueries';
import { AccessLogsPage } from './AccessLogsPage';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it('retries the selected cursor while preserving the applied request filters', async () => {
  const firstPage = { accessLogs: [{ requestId: 'first', path: '/first' }], nextPageToken: 'next' };
  const nextPage = { accessLogs: [{ requestId: 'second', path: '/second' }] };
  let failNext = true;
  const fetch = mockFetch((path: string) => {
    const { searchParams } = new URL(path, 'https://example.test');
    if (!searchParams.has('pageToken')) return Response.json(firstPage);
    if (failNext) {
      failNext = false;
      return new Response(null, { status: 503 });
    }
    return Response.json(nextPage);
  });
  renderWithQueries(
    <MemoryRouter initialEntries={['/observability/requests?namespace=demo&statusCode=200']}>
      <AccessLogsPage namespace="demo" />
    </MemoryRouter>,
  );

  await screen.findByText('/first');
  fireEvent.click(screen.getByRole('button', { name: '下一页' }));
  await screen.findByText('读取请求日志失败');
  fireEvent.click(screen.getByRole('button', { name: '重新加载' }));

  await screen.findByText('/second');
  expect(fetch.mock.calls.map(([path]) => new URL(path, 'https://example.test').search)).toEqual([
    '?pageSize=20&statusCode=200',
    '?pageSize=20&statusCode=200&pageToken=next',
    '?pageSize=20&statusCode=200&pageToken=next',
  ]);
});

it('refreshes when submitting unchanged filters even if URL params are in drilldown order', async () => {
  const fetch = mockFetch(() =>
    Response.json({ accessLogs: [{ requestId: 'req-1', path: '/v1/chat/completions' }] }),
  );
  renderWithQueries(
    <MemoryRouter
      initialEntries={[
        '/observability/requests?namespace=demo&modelOnly=true&consumerName=caller-a',
      ]}
    >
      <AccessLogsPage namespace="demo" />
    </MemoryRouter>,
  );

  await screen.findByText('/v1/chat/completions');
  expect(fetch.mock.calls.filter(([url]) => String(url).includes('/access-logs'))).toHaveLength(1);

  fireEvent.click(screen.getByRole('button', { name: '查询' }));
  await screen.findByText('/v1/chat/completions');
  expect(fetch.mock.calls.filter(([url]) => String(url).includes('/access-logs'))).toHaveLength(2);
});
