// @vitest-environment jsdom

import { act, cleanup, fireEvent, screen, within } from '@testing-library/react';
import { renderWithQueries } from '../../test/renderWithQueries';
import { useState, type ComponentProps } from 'react';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { discoverMCPBackendTools } from '../../api/resources';
import type { ResourcePicker } from '../../components/ResourcePicker';
import { newSpec, type MCPRoute, type Spec } from '../../domain/resources';
import { MCPRouteFields } from './MCPRouteFields';

vi.mock('../../api/resources', () => ({ discoverMCPBackendTools: vi.fn() }));
vi.mock('./ParentsFields', () => ({ ParentsFields: () => null }));
vi.mock('../../components/ResourcePicker', () => ({
  ResourcePicker({ label, value, onChange, kind }: ComponentProps<typeof ResourcePicker>) {
    return (
      <input
        aria-label={label}
        data-kind={kind}
        value={value}
        onChange={(event) => onChange(event.target.value)}
      />
    );
  },
}));

beforeEach(() => vi.resetAllMocks());
afterEach(cleanup);

function Form({
  initial = newSpec('mcp-routes'),
  onChange = vi.fn(),
}: {
  initial?: Spec<MCPRoute>;
  onChange?: (value: Spec<MCPRoute>) => void;
}) {
  const [value, setValue] = useState(initial);
  return (
    <MCPRouteFields
      namespace="team-a"
      value={value}
      onChange={(next) =>
        setValue((current) => {
          const resolved = typeof next === 'function' ? next(current) : next;
          onChange(resolved);
          return resolved;
        })
      }
    />
  );
}

function row(number: number) {
  return within(screen.getByRole('group', { name: `第 ${number} 个 MCP 服务` }));
}

it('添加和删除后端时保留原有前缀及工具名预览', () => {
  renderWithQueries(
    <Form initial={{ displayName: '工具', backendRefs: [{ name: 'github', toolPrefix: '' }] }} />,
  );
  const prefix = () => row(1).getByRole<HTMLInputElement>('textbox', { name: '工具前缀' });

  expect(row(1).getByText('<前缀>__<工具名>')).toBeTruthy();
  expect(prefix().hasAttribute('required')).toBe(true);
  expect(row(1).queryByRole('button', { name: '移除' })).toBeNull();
  expect(row(1).getByRole('textbox', { name: 'MCP 服务' }).getAttribute('data-kind')).toBe(
    'mcp-backends',
  );
  fireEvent.click(screen.getByRole('button', { name: '添加 MCP 服务' }));
  expect(row(2).getByRole('textbox', { name: '工具前缀' })).toBeTruthy();

  fireEvent.change(prefix(), { target: { value: 'Git_hub' } });
  expect(prefix().validity.patternMismatch).toBe(true);
  fireEvent.change(row(2).getByRole('textbox', { name: 'MCP 服务' }), {
    target: { value: 'docs' },
  });
  fireEvent.change(prefix(), { target: { value: 'git' } });
  expect(row(1).getByText('git__<工具名>')).toBeTruthy();

  fireEvent.click(row(2).getByRole('button', { name: '移除' }));
  expect(screen.queryByRole('group', { name: '第 2 个 MCP 服务' })).toBeNull();
  expect(prefix().checkValidity()).toBe(true);
  expect(prefix().value).toBe('git');
});

it('添加第 16 个后端后禁用添加，移除一项后重新启用', () => {
  const backendRefs = Array.from({ length: 15 }, (_, index) => ({
    name: `mcp-${index}`,
    toolPrefix: `p${index}`,
  }));
  renderWithQueries(<Form initial={{ displayName: '工具', backendRefs }} />);
  const addButton = screen.getByRole<HTMLButtonElement>('button', { name: '添加 MCP 服务' });

  fireEvent.click(addButton);
  expect(row(16).getByRole('textbox', { name: '工具前缀' })).toBeTruthy();
  expect(addButton.disabled).toBe(true);
  fireEvent.click(row(8).getByRole('button', { name: '移除' }));
  expect(screen.queryByRole('group', { name: '第 16 个 MCP 服务' })).toBeNull();
  expect(addButton.disabled).toBe(false);
});

it('只在指定工具模式发现目录，切换服务时清空勾选并丢弃旧请求', async () => {
  let resolvePrevious!: (tools: string[]) => void;
  const previous = new Promise<string[]>((resolve) => {
    resolvePrevious = resolve;
  });
  const discover = vi
    .mocked(discoverMCPBackendTools)
    .mockResolvedValueOnce(['search'])
    .mockReturnValueOnce(previous)
    .mockRejectedValueOnce(new Error('目录不可用'));
  const onChange = vi.fn();
  renderWithQueries(
    <Form
      initial={{ displayName: '工具', backendRefs: [{ name: 'github', toolPrefix: 'git' }] }}
      onChange={onChange}
    />,
  );
  const scope = screen.getByRole<HTMLSelectElement>('combobox', { name: '暴露工具范围' });

  expect(scope.value).toBe('all');
  expect(discover).not.toHaveBeenCalled();
  fireEvent.change(scope, { target: { value: 'tools' } });
  const search = await screen.findByRole<HTMLInputElement>('checkbox', { name: 'search' });
  fireEvent.click(search);
  expect(search.checked).toBe(true);
  expect(onChange).toHaveBeenLastCalledWith(
    expect.objectContaining({
      backendRefs: [{ name: 'github', toolPrefix: 'git', tools: ['search'] }],
    }),
  );
  fireEvent.click(screen.getByRole('button', { name: '刷新' }));
  const previousSignal = discover.mock.calls[1][2];
  fireEvent.change(row(1).getByRole('textbox', { name: 'MCP 服务' }), {
    target: { value: 'docs' },
  });

  expect(await screen.findByRole('alert')).toHaveProperty('textContent', '目录不可用');
  expect(discover.mock.calls.map(([namespace, name]) => [namespace, name])).toEqual([
    ['team-a', 'github'],
    ['team-a', 'github'],
    ['team-a', 'docs'],
  ]);
  expect(previousSignal?.aborted).toBe(true);
  await act(async () => resolvePrevious(['stale']));
  expect(screen.queryByRole('checkbox', { name: /search|stale/ })).toBeNull();
  fireEvent.click(screen.getByRole('button', { name: '手动添加工具名' }));
  fireEvent.change(screen.getByRole('textbox', { name: '手填工具名' }), {
    target: { value: 'read_doc' },
  });
  fireEvent.click(screen.getByRole('button', { name: '添加' }));
  expect(onChange).toHaveBeenLastCalledWith(
    expect.objectContaining({
      backendRefs: [{ name: 'docs', toolPrefix: 'git', tools: ['read_doc'] }],
    }),
  );

  fireEvent.change(scope, { target: { value: 'all' } });
  expect(
    within(screen.getByRole('group', { name: '第 1 个 MCP 服务' })).queryByRole('checkbox'),
  ).toBeNull();
  expect(onChange).toHaveBeenLastCalledWith(
    expect.objectContaining({
      backendRefs: [{ name: 'docs', toolPrefix: 'git', tools: undefined }],
    }),
  );
});
