// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { validateMCPBackendRefs } from './mcpRoute';

describe('MCP 路由服务引用校验', () => {
  it('接受单后端和多后端的最大合法配置', () => {
    const prefix = 'a'.repeat(32);
    const tools = Array.from({ length: 128 }, (_, index) => `tool-${index}_v.1`);
    tools[0] = 'x'.repeat(94);
    const refs = Array.from({ length: 16 }, (_, index) => ({
      name: `backend-${index}.internal`,
      toolPrefix: index === 0 ? prefix : `b${index}`,
      tools: index === 0 ? tools : [],
    }));

    expect(
      validateMCPBackendRefs([{ name: 'docs', toolPrefix: prefix, tools: ['x'.repeat(94)] }]).refs,
    ).toEqual([{}]);
    expect(validateMCPBackendRefs([{ name: 'docs', toolPrefix: 'd' }]).refs).toEqual([{}]);
    expect(validateMCPBackendRefs(refs)).toEqual({ count: undefined, refs: refs.map(() => ({})) });
  });

  it('拒绝后端引用的空列表、超限、重复和无效名称', () => {
    const refs = [
      { name: 'docs', toolPrefix: 'a' },
      { name: 'docs', toolPrefix: 'b' },
      { name: '', toolPrefix: 'c' },
      { name: 'GitHub.', toolPrefix: 'd' },
    ];
    const errors = validateMCPBackendRefs(refs);

    expect(validateMCPBackendRefs([]).count).toContain('1 到 16');
    expect(validateMCPBackendRefs(Array.from({ length: 17 }, () => refs[0])).count).toContain(
      '1 到 16',
    );
    expect(errors.refs.map(({ name }) => name)).toEqual([
      'MCP 服务不能重复。',
      'MCP 服务不能重复。',
      '请选择 MCP 服务。',
      'MCP 服务名必须是有效的 DNS 子域名。',
    ]);
  });

  it.each([
    'Uppercase',
    '-leading',
    'trailing-',
    'under_score',
    'dot.prefix',
    'space x',
    'a'.repeat(33),
  ])('拒绝无效前缀 %s', (toolPrefix) => {
    expect(validateMCPBackendRefs([{ name: 'docs', toolPrefix }]).refs[0].toolPrefix).toContain(
      '小写',
    );
  });

  it('拒绝缺失前缀或重复前缀', () => {
    const refs = [
      { name: 'docs', toolPrefix: 'tools' },
      { name: 'github', toolPrefix: 'tools' },
      { name: 'gitlab', toolPrefix: '' },
    ];

    expect(validateMCPBackendRefs([{ name: 'gitlab', toolPrefix: '' }]).refs[0].toolPrefix).toBe(
      '必须填写工具前缀。',
    );
    expect(validateMCPBackendRefs(refs).refs.map(({ toolPrefix }) => toolPrefix)).toEqual([
      '工具前缀不能重复。',
      '工具前缀不能重复。',
      '必须填写工具前缀。',
    ]);
  });

  it.each([
    [Array.from({ length: 129 }, (_, index) => `tool-${index}`), '最多选择 128'],
    [['search', 'search'], '不能重复'],
    [['search docs'], '1 到 128'],
    [[''], '1 到 128'],
    [['a'.repeat(129)], '1 到 128'],
    [['a'.repeat(123)], '前缀和双下划线'],
  ])('拒绝无效白名单（%#）', (tools, message) => {
    expect(
      validateMCPBackendRefs([{ name: 'docs', toolPrefix: 'docs', tools }]).refs[0].tools,
    ).toContain(message);
  });
});
