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
    if (url.endsWith('/accounts/me')) return Response.json({ username: 'admin' });
    if (url.endsWith('/auth/logout')) return new Response(null, { status: 401 });
    return Response.json({ items: [], total: 0, page: 1, pageSize: 200 });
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

function stubDialog() {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value() {
        this.setAttribute('open', '');
      },
    },
    close: {
      configurable: true,
      value() {
        this.removeAttribute('open');
      },
    },
  });
  return () => {
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
    Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
  };
}

it('clears the session and returns to login after changing password', async () => {
  const restoreDialog = stubDialog();
  try {
    mockFetch((url: string, options: RequestInit) => {
      if (url.endsWith('/accounts/me')) return Response.json({ username: 'admin' });
      if (url.endsWith('/accounts/me/password') && options.method === 'POST') {
        return new Response(null, { status: 204 });
      }
      return Response.json({ items: [], total: 0, page: 1, pageSize: 200 });
    });
    const { queryClient } = openApp();
    queryClient.setQueryData(['protected-data'], { private: true });

    fireEvent.click(await screen.findByRole('button', { name: '修改密码' }));
    fireEvent.change(screen.getByLabelText('当前密码'), { target: { value: 'old-password' } });
    fireEvent.change(screen.getByLabelText('新密码'), { target: { value: 'new-password-123' } });
    fireEvent.change(screen.getByLabelText('确认新密码'), {
      target: { value: 'new-password-123' },
    });
    fireEvent.click(screen.getByRole('button', { name: '确认修改' }));

    expect(await screen.findByRole('heading', { name: '登录控制台' })).toBeTruthy();
    expect(screen.getByRole('status').textContent).toContain('密码已修改');
    expect(queryClient.getQueryCache().getAll()).toHaveLength(0);
  } finally {
    cleanup();
    restoreDialog();
  }
});

it('closes the password modal when session expires before re-login', async () => {
  const restoreDialog = stubDialog();
  try {
    mockFetch((url: string) => {
      if (url.endsWith('/accounts/me')) return Response.json({ username: 'admin' });
      if (url.endsWith('/auth/login')) return Response.json({ account: { username: 'admin' } });
      return Response.json({ items: [], total: 0, page: 1, pageSize: 200 });
    });
    openApp();

    fireEvent.click(await screen.findByRole('button', { name: '修改密码' }));
    expect(screen.getByLabelText('当前密码')).toBeTruthy();

    act(() => {
      window.dispatchEvent(new Event('ingate:unauthorized'));
    });
    expect(await screen.findByRole('heading', { name: '登录控制台' })).toBeTruthy();

    fireEvent.change(screen.getByLabelText('用户名'), { target: { value: 'admin' } });
    fireEvent.change(screen.getByLabelText('密码'), { target: { value: 'secret' } });
    fireEvent.click(screen.getByRole('button', { name: '登录' }));

    expect(await screen.findByRole('button', { name: '退出登录' })).toBeTruthy();
    expect(screen.queryByLabelText('当前密码')).toBeNull();
  } finally {
    cleanup();
    restoreDialog();
  }
});
