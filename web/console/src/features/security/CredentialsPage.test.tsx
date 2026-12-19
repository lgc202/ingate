// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { consumerNameQuery } from '../../api/securityQueries';
import { mockFetch } from '../../test/mockFetch';
import { renderWithQueries } from '../../test/renderWithQueries';
import { CredentialsPage } from './CredentialsPage';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
});

it('refreshes the collection and invalidates cached names after saving a consumer', async () => {
  Object.defineProperties(HTMLDialogElement.prototype, {
    showModal: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = true;
      },
    },
    close: {
      configurable: true,
      value(this: HTMLDialogElement) {
        this.open = false;
      },
    },
  });
  let displayName = 'Original';
  const consumer = () => ({
    namespace: 'demo',
    name: 'caller',
    version: 1,
    displayName,
    enabled: true,
  });
  const fetch = mockFetch((url: string, options) => {
    if (options.method === 'PUT') {
      displayName = JSON.parse(String(options.body)).displayName;
      return Response.json(consumer());
    }
    if (url.endsWith('/caller')) return Response.json(consumer());
    return Response.json({ items: [consumer()], total: 1, page: 1, pageSize: 50 });
  });
  const { queryClient } = renderWithQueries(
    <MemoryRouter initialEntries={['/credentials?namespace=demo&view=consumers']}>
      <CredentialsPage namespace="demo" />
    </MemoryRouter>,
  );
  const name = consumerNameQuery('demo', 'caller');
  await expect(queryClient.fetchQuery(name)).resolves.toBe('Original');
  await screen.findByRole('button', { name: 'Original' });

  fireEvent.click(screen.getByRole('button', { name: '编辑' }));
  fireEvent.change(await screen.findByRole('textbox', { name: '调用方名称' }), {
    target: { value: 'Renamed' },
  });
  fireEvent.click(screen.getByRole('button', { name: '保存' }));

  await screen.findByRole('button', { name: 'Renamed' });
  await expect(queryClient.fetchQuery(name)).resolves.toBe('Renamed');
  expect(fetch.mock.calls.filter(([, options]) => options.method === 'PUT')).toHaveLength(1);
});
