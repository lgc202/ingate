// @vitest-environment jsdom

import { cleanup, screen } from '@testing-library/react';
import { renderWithQueries } from '../../test/renderWithQueries';
import { afterEach, expect, it } from 'vitest';
import { safeFormatDate } from '../../domain/datetime';
import { safeBigInt } from '../../domain/numbers';
import { RequestTrend } from './ObservabilityMetrics';

afterEach(cleanup);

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
