import { test } from 'vitest';
import assert from 'node:assert/strict';
import {
  findModelRouteConflicts,
  modelRowsToRules,
  rulesToModelRows,
  tierWeightPercent,
} from './modelRows';
import type { ModelRoute } from './resources';

test('rulesToModelRows 与 modelRowsToRules 往返保留同名透传、别名映射、多上游分流与通配符', () => {
  const rows = [
    {
      clientModel: 'deepseek-flash',
      targets: [{ backendName: 'ai-ds', upstreamModel: 'deepseek-flash', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'deepseek-v4-pro',
      targets: [{ backendName: 'ai-ds', upstreamModel: 'deepseek-v4-pro', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'deepseek-test',
      targets: [{ backendName: 'ai-ds', upstreamModel: 'deepseek-flash', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'coding-best',
      targets: [
        { backendName: 'ai-claude-a', upstreamModel: 'claude-opus-4-1', weight: 70, priority: 0 },
        { backendName: 'ai-claude-b', upstreamModel: 'claude-opus-4-1', weight: 30, priority: 0 },
        { backendName: 'ai-ds', upstreamModel: 'deepseek-reasoner', weight: 1, priority: 1 },
      ],
    },
    {
      clientModel: '*',
      targets: [{ backendName: 'ai-fallback', upstreamModel: '', weight: 1, priority: 0 }],
    },
  ];

  const rules = modelRowsToRules(rows);
  assert.equal(rules.length, 4);
  // 两条单上游同名透传合并为一条规则且不写多余的 modelNameOverride
  assert.deepEqual(rules[0], {
    matches: [
      { headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-flash' }] },
      { headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-v4-pro' }] },
    ],
    backendRefs: [{ name: 'ai-ds', modelNameOverride: '' }],
  });
  // 别名映射保留 modelNameOverride
  assert.deepEqual(rules[1], {
    matches: [{ headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'deepseek-test' }] }],
    backendRefs: [{ name: 'ai-ds', modelNameOverride: 'deepseek-flash' }],
  });
  // 多上游规则完整保留权重与主备优先级
  assert.deepEqual(rules[2], {
    matches: [{ headers: [{ name: 'x-ai-eg-model', type: 'Exact', value: 'coding-best' }] }],
    backendRefs: [
      { name: 'ai-claude-a', modelNameOverride: 'claude-opus-4-1', weight: 70, priority: 0 },
      { name: 'ai-claude-b', modelNameOverride: 'claude-opus-4-1', weight: 30, priority: 0 },
      { name: 'ai-ds', modelNameOverride: 'deepseek-reasoner', weight: 1, priority: 1 },
    ],
  });
  // 通配符转换为空 matches
  assert.deepEqual(rules[3], {
    matches: [],
    backendRefs: [{ name: 'ai-fallback', modelNameOverride: '' }],
  });

  // 反向还原为完全等价的扁平表格行
  assert.deepEqual(rulesToModelRows(rules), rows);
});

test('tierWeightPercent 仅对同优先级多目标计算百分比占比', () => {
  const targets = [
    { weight: 70, priority: 0 },
    { weight: 30, priority: 0 },
    { weight: 100, priority: 1 },
  ];
  assert.equal(tierWeightPercent(targets, 0), 70);
  assert.equal(tierWeightPercent(targets, 1), 30);
  assert.equal(tierWeightPercent(targets, 2), undefined);
});

test('空 headers 匹配项按通配符模型行还原，不退化为空字符串', () => {
  const rows = rulesToModelRows([
    { matches: [{}], backendRefs: [{ name: 'ai-fallback', modelNameOverride: '' }] },
  ]);
  assert.deepEqual(rows, [
    {
      clientModel: '*',
      targets: [{ backendName: 'ai-fallback', upstreamModel: '', weight: 1, priority: 0 }],
    },
  ]);
});

test('同名提示只匹配共享网关监听入口的其他路由', () => {
  const draft: ModelRoute = {
    name: 'editing',
    namespace: 'dev',
    displayName: '编辑中的路由',
    version: '1',
    parentRefs: [{ name: 'edge', sectionName: 'http' }],
    rules: modelRowsToRules([
      {
        clientModel: 'coding',
        targets: [{ backendName: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
      },
    ]),
  };
  const sharedEntrance = { ...draft, name: 'covers-all', parentRefs: [{ name: 'edge' }] };
  const routes = [
    { ...draft, name: 'same-entrance' },
    sharedEntrance,
    draft,
    { ...draft, name: 'other-listener', parentRefs: [{ name: 'edge', sectionName: 'other' }] },
    { ...draft, name: 'other-namespace', namespace: 'other' },
    { ...draft, name: 'other-gateway', parentRefs: [{ name: 'other' }] },
    {
      ...draft,
      name: 'same-upstream',
      rules: modelRowsToRules([
        {
          clientModel: 'review',
          targets: [{ backendName: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
        },
      ]),
    },
    {
      ...draft,
      name: 'fallback',
      rules: modelRowsToRules([
        {
          clientModel: '*',
          targets: [{ backendName: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
        },
      ]),
    },
  ];

  const conflicts = findModelRouteConflicts(draft, routes);

  assert.deepEqual(
    conflicts.map(({ route, models }) => [route.name, models]),
    [
      ['same-entrance', ['coding']],
      ['covers-all', ['coding']],
    ],
  );
});
