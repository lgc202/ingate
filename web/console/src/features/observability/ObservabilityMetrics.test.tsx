// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { MemoryRouter } from 'react-router-dom';
import { renderWithQueries } from '../../test/renderWithQueries';
import { mockFetch } from '../../test/mockFetch';
import { afterEach, expect, it, vi } from 'vitest';
import { safeFormatDate } from '../../domain/datetime';
import { safeBigInt } from '../../domain/numbers';
import { ObservabilityMetrics, RequestTrend } from './ObservabilityMetrics';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it('preserves 64-bit counts and falls back for invalid data', () => {
  expect(safeBigInt('18446744073709551615')).toBe(18_446_744_073_709_551_615n);
  expect(safeBigInt('bad')).toBeUndefined();
  expect(safeBigInt(1.5)).toBeUndefined();
  expect(safeFormatDate(new Intl.DateTimeFormat('zh-CN'), 'bad')).toBe('—');
});

it('renders an empty trend when there are no buckets', () => {
  renderWithQueries(
    <RequestTrend buckets={[]} logsStart={0} namespace="team-a" view="traffic" daily={false} />,
  );

  expect(screen.getByText('这段时间暂无趋势数据')).toBeTruthy();
});

it('refetches usage breakdown on manual refresh and includes modelOnly in consumer drilldown', async () => {
  let usageCalls = 0;
  mockFetch((url: string) => {
    if (url.includes('/access-log-stats')) {
      return Response.json({
        totals: { requestCount: '1', inputTokens: '10', outputTokens: '20' },
        buckets: [],
      });
    }
    if (url.includes('/model-usage')) {
      usageCalls += 1;
      const parsed = new URL(url, 'https://example.test');
      const groupBy = parsed.searchParams.get('groupBy');
      return Response.json({
        groups: [
          {
            key: groupBy === 'consumer_name' ? 'caller-a' : 'gpt-4o',
            inputTokens: String(usageCalls * 123),
            outputTokens: '20',
          },
        ],
      });
    }
    if (url.includes('/consumers/caller-a')) {
      return Response.json({ consumer: { name: 'caller-a', displayName: '应用 A' } });
    }
    return Response.json({});
  });

  renderWithQueries(
    <MemoryRouter>
      <ObservabilityMetrics namespace="team-a" view="models" />
    </MemoryRouter>,
  );

  expect(await screen.findByText('gpt-4o')).toBeTruthy();
  expect(usageCalls).toBe(1);

  fireEvent.click(screen.getByRole('button', { name: '刷新模型用量' }));
  expect(await screen.findByText('246')).toBeTruthy();
  expect(usageCalls).toBe(2);

  fireEvent.click(screen.getByRole('button', { name: '调用方' }));
  const link = await screen.findByRole('link', { name: /查看 .* 的请求/ });
  const href = link.getAttribute('href') ?? '';
  const params = new URLSearchParams(href.split('?')[1]);
  expect(params.get('consumerName')).toBe('caller-a');
  expect(params.get('modelOnly')).toBe('true');
});
