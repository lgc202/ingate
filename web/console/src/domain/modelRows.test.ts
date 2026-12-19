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
      targets: [{ backend: 'ai-ds', upstreamModel: 'deepseek-flash', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'deepseek-v4-pro',
      targets: [{ backend: 'ai-ds', upstreamModel: 'deepseek-v4-pro', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'deepseek-test',
      targets: [{ backend: 'ai-ds', upstreamModel: 'deepseek-flash', weight: 1, priority: 0 }],
    },
    {
      clientModel: 'coding-best',
      targets: [
        { backend: 'ai-claude-a', upstreamModel: 'claude-opus-4-1', weight: 70, priority: 0 },
        { backend: 'ai-claude-b', upstreamModel: 'claude-opus-4-1', weight: 30, priority: 0 },
        { backend: 'ai-ds', upstreamModel: 'deepseek-reasoner', weight: 1, priority: 1 },
      ],
    },
    {
      clientModel: '*',
      targets: [{ backend: 'ai-fallback', upstreamModel: '', weight: 1, priority: 0 }],
    },
  ];

  const rules = modelRowsToRules(rows);
  assert.equal(rules.length, 4);
  assert.deepEqual(rules[0], {
    models: ['deepseek-flash', 'deepseek-v4-pro'],
    targets: [{ backend: 'ai-ds', weight: 1, priority: 0 }],
  });
  assert.deepEqual(rules[1], {
    models: ['deepseek-test'],
    targets: [{ backend: 'ai-ds', modelOverride: 'deepseek-flash', weight: 1, priority: 0 }],
  });
  assert.deepEqual(rules[2], {
    models: ['coding-best'],
    targets: [
      { backend: 'ai-claude-a', modelOverride: 'claude-opus-4-1', weight: 70, priority: 0 },
      { backend: 'ai-claude-b', modelOverride: 'claude-opus-4-1', weight: 30, priority: 0 },
      { backend: 'ai-ds', modelOverride: 'deepseek-reasoner', weight: 1, priority: 1 },
    ],
  });
  assert.deepEqual(rules[3], {
    models: ['*'],
    targets: [{ backend: 'ai-fallback', weight: 1, priority: 0 }],
  });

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

test('空 models 匹配项按通配符模型行还原', () => {
  const rows = rulesToModelRows([{ models: [], targets: [{ backend: 'ai-fallback' }] }]);
  assert.deepEqual(rows, [
    {
      clientModel: '*',
      targets: [{ backend: 'ai-fallback', upstreamModel: '', weight: 1, priority: 0 }],
    },
  ]);
});

test('同名提示只匹配共享网关监听入口的其他路由', () => {
  const draft: ModelRoute = {
    name: 'editing',
    namespace: 'dev',
    displayName: '编辑中的路由',
    version: 1,
    gatewayRefs: [{ gateway: 'edge', listener: 'http' }],
    rules: modelRowsToRules([
      {
        clientModel: 'coding',
        targets: [{ backend: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
      },
    ]),
  };
  const sharedEntrance = { ...draft, name: 'covers-all', gatewayRefs: [{ gateway: 'edge' }] };
  const routes = [
    { ...draft, name: 'same-entrance' },
    sharedEntrance,
    draft,
    { ...draft, name: 'other-listener', gatewayRefs: [{ gateway: 'edge', listener: 'other' }] },
    { ...draft, name: 'other-namespace', namespace: 'other' },
    { ...draft, name: 'other-gateway', gatewayRefs: [{ gateway: 'other' }] },
    {
      ...draft,
      name: 'same-upstream',
      rules: modelRowsToRules([
        {
          clientModel: 'review',
          targets: [{ backend: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
        },
      ]),
    },
    {
      ...draft,
      name: 'fallback',
      rules: modelRowsToRules([
        {
          clientModel: '*',
          targets: [{ backend: 'ai', upstreamModel: 'v4', weight: 1, priority: 0 }],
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
