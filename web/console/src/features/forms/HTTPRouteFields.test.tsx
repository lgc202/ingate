// @vitest-environment jsdom

import { cleanup, fireEvent, screen } from '@testing-library/react';
import { renderWithQueries } from '../../test/renderWithQueries';
import { useState, type ComponentProps } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { HTTPRouteFields } from './HTTPRouteFields';

vi.mock('./ParentsFields', () => ({ ParentsFields: () => null }));
vi.mock('../../components/ResourcePicker', () => ({ ResourcePicker: () => null }));
afterEach(cleanup);

type Draft = ComponentProps<typeof HTTPRouteFields>['value'];

function Form({ initial, onChange }: { initial: Draft; onChange: (draft: Draft) => void }) {
  const [draft, setDraft] = useState(initial);
  return (
    <HTTPRouteFields
      namespace="team-a"
      value={draft}
      onChange={(next) =>
        setDraft((current) => {
          const resolved = typeof next === 'function' ? next(current) : next;
          onChange(resolved);
          return resolved;
        })
      }
    />
  );
}

it('keeps path inputs attached to their rule when editing, reordering, and deleting', () => {
  renderWithQueries(
    <Form
      onChange={vi.fn()}
      initial={{
        displayName: 'Route',
        rules: [
          { name: 'first', matches: [{ path: { value: '/first' } }] },
          { name: 'second', matches: [{ path: { value: '/second' } }] },
        ],
      }}
    />,
  );
  const first = screen.getByRole('textbox', { name: '请求路径 1-1' });
  const second = screen.getByRole('textbox', { name: '请求路径 2-1' });

  fireEvent.change(second, { target: { value: '/updated' } });
  fireEvent.click(screen.getByRole('button', { name: '上移规则 2' }));

  expect(screen.getByRole('textbox', { name: '请求路径 1-1' })).toBe(second);
  expect(screen.getByRole('textbox', { name: '请求路径 2-1' })).toBe(first);
  expect((second as HTMLInputElement).value).toBe('/updated');

  fireEvent.click(screen.getByRole('button', { name: '删除规则 2' }));
  expect(screen.getByRole('textbox', { name: '请求路径 1-1' })).toBe(second);
});

it('edits ordered request limits and clears the setting when disabled', () => {
  const onChange = vi.fn<(draft: Draft) => void>();
  renderWithQueries(<Form onChange={onChange} initial={{ displayName: 'Route' }} />);

  fireEvent.click(screen.getByRole('checkbox', { name: '启用请求限流' }));
  fireEvent.change(screen.getByRole('combobox', { name: '限流服务不可用时' }), {
    target: { value: 'RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED' },
  });
  const first = screen.getByRole('textbox', { name: '限流规则名称 1' });
  fireEvent.change(first, { target: { value: 'burst' } });
  fireEvent.change(screen.getByRole('spinbutton', { name: '请求上限 1' }), {
    target: { value: '25' },
  });
  fireEvent.click(screen.getByRole('button', { name: '添加限流规则' }));
  fireEvent.change(screen.getByRole('textbox', { name: '限流规则名称 2' }), {
    target: { value: 'minute' },
  });
  fireEvent.click(screen.getByRole('button', { name: '上移限流规则 2' }));

  expect(screen.getByRole('textbox', { name: '限流规则名称 2' })).toBe(first);
  expect(onChange.mock.lastCall?.[0].rateLimit).toEqual({
    failureMode: 'RATE_LIMIT_FAILURE_MODE_FAIL_CLOSED',
    rules: [
      {
        name: 'minute',
        limit: '100',
        metric: 'RATE_LIMIT_METRIC_REQUESTS',
        window: 'RATE_LIMIT_WINDOW_MINUTE',
      },
      {
        name: 'burst',
        limit: '25',
        metric: 'RATE_LIMIT_METRIC_REQUESTS',
        window: 'RATE_LIMIT_WINDOW_SECOND',
      },
    ],
  });

  fireEvent.click(screen.getByRole('checkbox', { name: '启用请求限流' }));
  expect(onChange.mock.lastCall?.[0].rateLimit).toBeUndefined();
});
