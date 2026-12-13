// @vitest-environment jsdom

import { act, cleanup, fireEvent, screen } from '@testing-library/react';
import { renderWithQueries } from '../../test/renderWithQueries';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { discoverMCPBackendTools } from '../../api/resources';
import { listConsumers } from '../../api/security';
import { MCPRouteAccess } from './MCPRouteAccess';

vi.mock('../../api/resources', () => ({ discoverMCPBackendTools: vi.fn() }));
vi.mock('../../api/security', () => ({ listConsumers: vi.fn() }));

beforeEach(() => {
  vi.resetAllMocks();
  vi.mocked(listConsumers).mockResolvedValue([]);
});
afterEach(cleanup);

it('直接展示白名单，并发发现其余服务，单个服务失败时仍能保存健康服务的工具', async () => {
  let resolveDocs!: (tools: string[]) => void;
  const docs = new Promise<string[]>((resolve) => {
    resolveDocs = resolve;
  });
  let rejectOffline!: (error: Error) => void;
  const offline = new Promise<string[]>((_, reject) => {
    rejectOffline = reject;
  });
  const discover = vi
    .mocked(discoverMCPBackendTools)
    .mockReturnValueOnce(docs)
    .mockReturnValueOnce(offline);
  const onSave = vi.fn(async () => true);
  renderWithQueries(
    <MCPRouteAccess
      namespace="team-a"
      backendRefs={[
        { name: 'github', toolPrefix: 'git', tools: ['search'] },
        { name: 'docs', toolPrefix: 'docs', tools: [] },
        { name: 'offline', toolPrefix: 'off' },
      ]}
      grants={[{ consumerName: 'caller', tools: ['git__search'] }]}
      onSave={onSave}
    />,
  );

  expect(discover).not.toHaveBeenCalled();
  fireEvent.click(screen.getByRole('button', { name: '编辑' }));
  expect(discover.mock.calls.map(([namespace, name]) => [namespace, name])).toEqual([
    ['team-a', 'docs'],
    ['team-a', 'offline'],
  ]);
  const github = screen.getByRole<HTMLInputElement>('checkbox', { name: 'git__search' });
  expect(github.checked).toBe(true);

  await act(async () => resolveDocs(['search', 'x'.repeat(123)]));
  const documentation = await screen.findByRole<HTMLInputElement>('checkbox', {
    name: 'docs__search',
  });
  expect(screen.getByRole('status').textContent).toContain('正在加载工具目录');
  expect(screen.queryByRole('checkbox', { name: /docs__x/ })).toBeNull();
  await act(async () => rejectOffline(new Error('上游超时')));

  expect((await screen.findByRole('alert')).textContent).toMatch(/offline.*上游超时/);
  expect(screen.queryByRole('status')).toBeNull();
  fireEvent.click(documentation);
  fireEvent.click(screen.getByRole('button', { name: '保存授权' }));
  expect(onSave).toHaveBeenCalledWith([
    { consumerName: 'caller', tools: ['git__search', 'docs__search'] },
  ]);
  expect(await screen.findByRole('button', { name: '添加授权' })).toBeTruthy();
});
