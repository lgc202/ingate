// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { afterEach, expect, it, vi } from 'vitest';
import { mockFetch } from '../../test/mockFetch';
import { renderWithQueries } from '../../test/renderWithQueries';
import { FinOpsPage } from './FinOpsPage';
import { SecurityGovernancePage } from './SecurityGovernancePage';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'showModal');
  Reflect.deleteProperty(HTMLDialogElement.prototype, 'close');
});

function stubDialog() {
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
}

it('displays discovered login API asset and toggles account profile block state', async () => {
  stubDialog();
  let blocked = false;
  const fetch = mockFetch((url: string, options) => {
    if (url.includes('/api-assets')) {
      return Response.json({
        items: [
          {
            cluster: 'default',
            namespace: 'prod',
            host: 'portal.example.com',
            method: 'POST',
            pathTemplate: '/api/login',
            sampleCount: 42,
            errorCount: 1,
            suspectedLogin: true,
            suggestedRule: JSON.stringify({
              host: 'portal.example.com',
              loginPath: '/api/login',
              principalSource: 'session_cookie',
              extractorKey: 'SID',
            }),
            firstSeenAt: '2026-12-19T00:00:00Z',
            lastSeenAt: '2026-12-19T01:00:00Z',
          },
        ],
        total: 1,
        page: 1,
        pageSize: 200,
      });
    }
    if (url.includes('/account-profiles/alice/block') && options.method === 'POST') {
      blocked = true;
      return Response.json({
        cluster: 'default',
        namespace: 'prod',
        principal: 'alice',
        totalRequests: 100,
        errorRequests: 2,
        blocked: true,
        lastPath: '/api/orders',
        lastSeenAt: '2026-12-19T01:00:00Z',
      });
    }
    if (url.includes('/account-profiles')) {
      return Response.json({
        items: [
          {
            cluster: 'default',
            namespace: 'prod',
            principal: 'alice',
            totalRequests: 100,
            errorRequests: 2,
            blocked,
            lastPath: '/api/orders',
            lastSeenAt: '2026-12-19T01:00:00Z',
          },
        ],
        total: 1,
        page: 1,
        pageSize: 200,
      });
    }
    return Response.json({ items: [], total: 0, page: 1, pageSize: 100 });
  });

  renderWithQueries(
    <MemoryRouter initialEntries={['/security?namespace=prod&tab=assets']}>
      <SecurityGovernancePage namespace="prod" />
    </MemoryRouter>,
  );

  expect(await screen.findByText('疑似登录接口')).toBeTruthy();
  expect(screen.getByRole('button', { name: '转为账号规则' })).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: '账号画像与封禁' }));
  expect(await screen.findByText('alice')).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: '封禁' }));
  expect(await screen.findByRole('button', { name: '解封' })).toBeTruthy();
  expect(fetch.mock.calls.some(([url]) => url.includes('/account-profiles/alice/block'))).toBe(
    true,
  );
});

it('displays monthly FinOps budget spend and creates model pricing', async () => {
  stubDialog();
  const pricings: unknown[] = [];
  mockFetch((url: string, options) => {
    if (url.includes('/budgets/spend')) {
      return Response.json({
        periodYm: '2026-12',
        items: [
          {
            consumer: 'team-a',
            periodYm: '2026-12',
            spentMicros: 12_500_000,
            alerted: true,
          },
        ],
      });
    }
    if (url.includes('/model-pricings') && options.method === 'POST') {
      const body = JSON.parse(String(options.body));
      const created = { name: 'pricing-1', namespace: 'prod', version: 1, ...body };
      pricings.push(created);
      return Response.json(created);
    }
    if (url.includes('/model-pricings')) {
      return Response.json({ items: pricings, total: pricings.length, page: 1, pageSize: 100 });
    }
    return Response.json({ items: [], total: 0, page: 1, pageSize: 100 });
  });

  renderWithQueries(
    <MemoryRouter initialEntries={['/finops?namespace=prod&tab=spend']}>
      <FinOpsPage namespace="prod" />
    </MemoryRouter>,
  );

  expect(await screen.findByText('team-a')).toBeTruthy();
  expect(screen.getByText('$12.5000')).toBeTruthy();
  expect(screen.getByText('已达告警阈值')).toBeTruthy();

  fireEvent.click(screen.getByRole('button', { name: '新建模型定价' }));
  fireEvent.click(await screen.findByRole('button', { name: '保存' }));

  expect(await screen.findByText('gpt-4o')).toBeTruthy();
});
