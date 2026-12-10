// @vitest-environment jsdom

import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { renderWithQueries } from '../test/renderWithQueries';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { mockFetch } from '../test/mockFetch';
import { App } from './App';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function openApp() {
  return renderWithQueries(
    <MemoryRouter initialEntries={['/gateways']}>
      <App />
    </MemoryRouter>,
  );
}

it('clears cached data and shows login after an expired-session logout', async () => {
  const fetch = mockFetch((url: string) => {
    if (url.endsWith('/accounts/me')) return Response.json({ account: { username: 'admin' } });
    if (url.endsWith('/auth/logout')) return new Response(null, { status: 401 });
    return Response.json({ namespaces: [] });
  });
  const { queryClient } = openApp();
  queryClient.setQueryData(['protected-data'], { private: true });

  fireEvent.click(await screen.findByRole('button', { name: '退出登录' }));

  expect(await screen.findByRole('heading', { name: '登录控制台' })).toBeTruthy();
  expect(screen.queryByText('无法连接管理服务')).toBeNull();
  expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
  expect(fetch.mock.calls.filter(([url]) => url.endsWith('/auth/logout'))).toHaveLength(1);
});

it('does not broadcast 401 while checking the initial session', async () => {
  const dispatch = vi.spyOn(window, 'dispatchEvent');
  mockFetch(() => new Response('expired', { status: 401 }));
  openApp();

  expect(await screen.findByRole('heading', { name: '登录控制台' })).toBeTruthy();
  expect(dispatch.mock.calls.some(([event]) => event.type === 'ingate:unauthorized')).toBe(false);
  dispatch.mockRestore();
});

it('clears the account error when a protected request signals expiry', async () => {
  mockFetch(() => new Response(null, { status: 503 }));
  const { queryClient } = openApp();
  await screen.findByText('无法连接管理服务');

  const pending = Promise.withResolvers<void>();
  let requestSignal: AbortSignal | undefined;
  const fetchResult = queryClient.fetchQuery({
    queryKey: ['pending-protected-request'],
    queryFn: ({ signal }) => {
      requestSignal = signal;
      return pending.promise;
    },
  });
  const cancelled = expect(fetchResult).rejects.toMatchObject({
    name: 'Error',
    message: 'CancelledError',
  });
  queryClient.setQueryData(['protected-data'], { private: true });

  act(() => {
    window.dispatchEvent(new Event('ingate:unauthorized'));
  });

  expect(screen.getByRole('heading', { name: '登录控制台' })).toBeTruthy();
  expect(requestSignal?.aborted).toBe(true);
  await cancelled;
  pending.resolve();
  expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
});
