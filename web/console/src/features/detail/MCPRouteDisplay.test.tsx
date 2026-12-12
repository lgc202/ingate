// @vitest-environment jsdom

import { cleanup, screen, within } from '@testing-library/react';
import { renderWithQueries } from '../../test/renderWithQueries';
import { afterEach, expect, it, vi } from 'vitest';
import type { MCPRoute } from '../../domain/resources';
import { ResourceCells } from '../resources/ResourceCells';
import { ResourceDetailDrawer } from './ResourceDetailDrawer';

vi.mock('../../components/ResourceName', () => ({
  ResourceName: ({ name }: { name: string }) => <span>{name}</span>,
}));

afterEach(cleanup);

const route: MCPRoute = {
  namespace: 'team-a',
  name: 'tools',
  displayName: '工具集',
  version: '7',
  path: '/tools',
  backendRefs: [
    { name: 'github', toolPrefix: 'git', tools: ['search', 'repo.list'] },
    { name: 'documentation', toolPrefix: 'doc' },
  ],
};

it('路由列表按顺序展示全部关联服务及其前缀', () => {
  renderWithQueries(
    <table>
      <tbody>
        <tr>
          <ResourceCells
            kind="mcp-routes"
            resource={route}
            onDetail={vi.fn()}
            onViewServiceRoutes={vi.fn()}
          />
        </tr>
      </tbody>
    </table>,
  );
  const cell = screen.getByText('github').closest('td')!;

  expect(cell.textContent).toBe('githubgit__documentationdoc__');
});

it.each([
  [
    '聚合',
    route.backendRefs,
    [
      ['github', 'git', 'git__search、git__repo.list'],
      ['documentation', 'doc', 'doc__<工具名>'],
    ],
  ],
  [
    '单后端',
    [{ name: 'documentation', toolPrefix: 'doc' }],
    [['documentation', 'doc', 'doc__<工具名>']],
  ],
] as const)('路由详情展示%s配置', (_mode, backendRefs, expected) => {
  renderWithQueries(
    <ResourceDetailDrawer
      namespace="team-a"
      kind="mcp-routes"
      resource={{ ...route, backendRefs: backendRefs && [...backendRefs] }}
      initialTab="overview"
      onClose={vi.fn()}
      onEdit={vi.fn()}
      onPermissionsSaved={vi.fn()}
      onViewServiceRoutes={vi.fn()}
    />,
  );
  const panel = within(screen.getByRole('tabpanel'));
  const rows = panel.getAllByRole('listitem');

  expect(rows).toHaveLength(expected.length);
  for (const [index, [name, prefix, tools]] of expected.entries()) {
    const item = within(rows[index]);
    expect(item.getByText(name)).toBeTruthy();
    expect(item.getByText(prefix)).toBeTruthy();
    expect(item.getByText(tools)).toBeTruthy();
  }
});
